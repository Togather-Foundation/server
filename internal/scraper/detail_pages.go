package scraper

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/rs/zerolog"
)

// sameOriginTransport also checks redirects, not merely the URL on the card.
type sameOriginTransport struct {
	origin *url.URL
	base   http.RoundTripper
	ctx    context.Context
}

func (t sameOriginTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !sameOrigin(t.origin, req.URL) {
		return nil, fmt.Errorf("detail URL leaves listing origin")
	}
	if t.ctx != nil {
		req = req.WithContext(t.ctx)
	}
	return t.base.RoundTrip(req)
}
func sameOrigin(a, b *url.URL) bool {
	return a != nil && b != nil && (a.Scheme == "http" || a.Scheme == "https") && strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host) && b.User == nil
}

// fetchDetailDates loads dates and configured facts from organizer detail pages.
// A failed or capped detail fetch drops the listing. The public event URL and
// feed URL always remain the listing values.
func fetchDetailDates(ctx context.Context, source SourceConfig, raw []RawEvent, opts ScrapeOptions, logger zerolog.Logger) ([]RawEvent, []string, error) {
	cfg := source.Selectors.DetailPages
	if cfg == nil {
		return raw, nil, nil
	}
	var idPattern, addressPattern *regexp.Regexp
	if cfg.EventIDPattern != "" {
		var err error
		idPattern, err = regexp.Compile(cfg.EventIDPattern)
		if err != nil || idPattern.NumSubexp() != 1 {
			return nil, nil, fmt.Errorf("detail_pages.event_id_pattern must have one capture")
		}
	}
	if cfg.Venue != nil {
		var err error
		addressPattern, err = regexp.Compile(cfg.Venue.AddressPattern)
		if err != nil || addressPattern.SubexpIndex("street_address") < 0 {
			return nil, nil, fmt.Errorf("detail_pages.venue.address_pattern must have a street_address capture")
		}
	}
	base := resolveTransport(source.TLSFingerprint, opts.Transport, logger)
	if base == nil {
		base = http.DefaultTransport
	}
	origins := make([]*url.URL, 0, len(source.GetURLs()))
	for _, u := range source.GetURLs() {
		parsed, err := url.Parse(u)
		if err == nil {
			origins = append(origins, parsed)
		}
	}
	var result []RawEvent
	var failures, attempted int
	cache := make(map[string]*RawEvent)
	venueCache := make(map[string]*events.PlaceInput)
	delay := time.Second
	if opts.RateLimitMs > 0 {
		delay = time.Duration(opts.RateLimitMs) * time.Millisecond
	}
	for _, listing := range raw {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if previous, ok := cache[listing.URL]; ok {
			if previous != nil {
				result = append(result, mergeDetailDate(listing, *previous))
			}
			continue
		}
		u, err := url.Parse(listing.URL)
		var origin *url.URL
		if err == nil {
			for _, candidate := range origins {
				if sameOrigin(candidate, u) {
					origin = candidate
					break
				}
			}
		}
		if origin == nil || attempted >= cfg.MaxPages {
			failures++
			cache[listing.URL] = nil
			continue
		}
		var sourceEventID string
		if idPattern != nil {
			match := idPattern.FindStringSubmatch(listing.URL)
			if len(match) != 2 || strings.TrimSpace(match[1]) == "" {
				failures++
				cache[listing.URL] = nil
				continue
			}
			sourceEventID = match[1]
		}
		if attempted > 0 {
			if err := waitForDetailRequest(ctx, delay); err != nil {
				return nil, nil, err
			}
		}
		attempted++
		timeout := opts.RequestTimeout
		if timeout <= 0 {
			timeout = fetchTimeout
		}
		requestCtx, cancel := context.WithTimeout(ctx, timeout)
		extractor := NewCollyExtractor(logger)
		extractor.SetTransport(sameOriginTransport{origin: origin, base: base, ctx: requestCtx})
		extractor.SetRateLimit(delay)
		clone := source
		clone.URL = listing.URL
		clone.URLs = nil
		clone.Selectors = cfg.Selectors
		clone.MaxPages = 1
		clone.Selectors.DetailPages = nil
		if cfg.Venue != nil {
			// The detail's link is used only for fetching the venue. The
			// listing URL remains the public event URL and identity input.
			clone.Selectors.URL = cfg.Venue.Link
		}
		details, _, err := extractor.ScrapeWithSelectors(requestCtx, clone)
		cancel()
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if err != nil || len(details) != 1 {
			failures++
			cache[listing.URL] = nil
			continue
		}
		detail := details[0]
		// A detail without a parsable date must not silently inherit the index date.
		start, _, _ := normalizeStartDate(detail, source.GetTimezone(), time.Now())
		if start == "" {
			failures++
			cache[listing.URL] = nil
			continue
		}
		detail.SourceEventID = sourceEventID
		if cfg.Venue != nil && detail.URL != "" {
			place, exists := venueCache[detail.URL]
			if !exists {
				if err := waitForDetailRequest(ctx, delay); err != nil {
					return nil, nil, err
				}
				venueCtx, cancelVenue := context.WithTimeout(ctx, timeout)
				doc, venueErr := fetchLinkedDetailPage(venueCtx, &http.Client{Transport: base, Timeout: timeout}, origin, detail.URL, logger)
				cancelVenue()
				if ctx.Err() != nil {
					return nil, nil, ctx.Err()
				}
				if venueErr == nil {
					place, venueErr = extractLinkedVenue(doc, *cfg.Venue, addressPattern)
				}
				if venueErr != nil {
					logger.Warn().Err(venueErr).Str("url", listing.URL).Msg("scraper: could not extract linked venue")
					failures++
					cache[listing.URL] = nil
					continue
				}
				venueCache[detail.URL] = place
			}
			detail.Place = place
		}
		cache[listing.URL] = &detail
		result = append(result, mergeDetailDate(listing, detail))
	}
	if failures > 0 {
		return result, []string{fmt.Sprintf("detail_pages_incomplete: %d listing(s) could not be fetched or exceeded the detail cap", failures)}, nil
	}
	return result, nil, nil
}

func waitForDetailRequest(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
func mergeDetailDate(listing, detail RawEvent) RawEvent {
	listing.StartDate = detail.StartDate
	listing.EndDate = detail.EndDate
	listing.DateParts = detail.DateParts
	listing.ExplicitDate = detail.ExplicitDate
	if detail.RegistrationURL != "" {
		listing.RegistrationURL = detail.RegistrationURL
	}
	if detail.SourceEventID != "" {
		listing.SourceEventID = detail.SourceEventID
	}
	if detail.Place != nil {
		listing.Place = detail.Place
	}
	return listing
}
