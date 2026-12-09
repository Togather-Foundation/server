package scraper

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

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

// fetchDetailDates is fail-closed: no listing clock is retained after a failed
// or capped detail fetch. It never changes the public URL or feed identity.
func fetchDetailDates(ctx context.Context, source SourceConfig, raw []RawEvent, opts ScrapeOptions, logger zerolog.Logger) ([]RawEvent, []string, error) {
	cfg := source.Selectors.DetailPages
	if cfg == nil {
		return raw, nil, nil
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
		if attempted > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, nil, ctx.Err()
			case <-timer.C:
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
		cache[listing.URL] = &detail
		result = append(result, mergeDetailDate(listing, detail))
	}
	if failures > 0 {
		return result, []string{fmt.Sprintf("detail_pages_incomplete: %d listing(s) could not be fetched or exceeded the detail cap", failures)}, nil
	}
	return result, nil, nil
}
func mergeDetailDate(listing, detail RawEvent) RawEvent {
	listing.StartDate = detail.StartDate
	listing.EndDate = detail.EndDate
	listing.DateParts = detail.DateParts
	listing.ExplicitDate = detail.ExplicitDate
	return listing
}
