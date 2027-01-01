package scraper

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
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

// detailFetchOrigin validates explicitly configured canonical host aliases. The
// selected host becomes the origin for the request and every redirect hop.
func detailFetchOrigin(source SourceConfig) (*url.URL, error) {
	cfg := source.Selectors.DetailPages
	if cfg.FetchOrigin == "" {
		return nil, nil
	}
	urls := source.GetURLs()
	if !cfg.Venue.inline() || len(urls) != 1 {
		return nil, fmt.Errorf("detail_pages.fetch_origin: requires an inline venue and a single listing URL")
	}
	canonical, err := url.Parse(cfg.FetchOrigin)
	if err != nil || canonical.User != nil || canonical.Hostname() == "" ||
		(canonical.Scheme != "https" && canonical.Scheme != "http") ||
		canonical.Path != "" || canonical.RawQuery != "" || canonical.ForceQuery ||
		strings.Contains(cfg.FetchOrigin, "#") {
		return nil, fmt.Errorf("detail_pages.fetch_origin: must be an absolute HTTP(S) origin without a path, query, fragment, or credentials")
	}
	listing, err := url.Parse(urls[0])
	if err != nil || listing.User != nil || listing.Hostname() == "" {
		return nil, fmt.Errorf("detail_pages.fetch_origin: invalid listing URL")
	}
	host, alias := strings.ToLower(listing.Hostname()), strings.ToLower(canonical.Hostname())
	apex, www := host, alias
	if strings.HasPrefix(host, "www.") {
		apex, www = alias, host
	}
	if canonical.Scheme != listing.Scheme || canonical.Port() != listing.Port() ||
		strings.HasPrefix(apex, "www.") || www != "www."+apex {
		return nil, fmt.Errorf("detail_pages.fetch_origin: must be the listing's www or apex alias on the same scheme and port")
	}
	return canonical, nil
}

// fetchDetailDates loads dates and configured facts from organizer detail pages.
// A failed or capped detail fetch drops the listing. The public event URL and
// feed URL always remain the listing values.
func fetchDetailDates(ctx context.Context, source SourceConfig, raw []RawEvent, opts ScrapeOptions, logger zerolog.Logger, now time.Time) ([]RawEvent, []string, error) {
	return fetchDetailDatesWithBrowser(ctx, source, raw, opts, logger, now, nil)
}

type detailPageRenderer func(context.Context, SourceConfig, string, *url.URL) (*goquery.Document, error)

func fetchDetailDatesWithBrowser(ctx context.Context, source SourceConfig, raw []RawEvent, opts ScrapeOptions, logger zerolog.Logger, now time.Time, render detailPageRenderer) ([]RawEvent, []string, error) {
	cfg := source.Selectors.DetailPages
	if cfg == nil {
		return raw, nil, nil
	}
	if cfg.RenderBrowser && render == nil {
		return nil, nil, fmt.Errorf("detail_pages.render_browser: browser renderer unavailable")
	}
	canonical, err := detailFetchOrigin(source)
	if err != nil {
		return nil, nil, err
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
	var recoveryGroups map[string]map[string]*detailRecoveryGroup
	if cfg.RecoverMissingDates {
		recoveryGroups = groupDetailRecoveryListings(raw, source.GetTimezone(), now)
	}

	var result []RawEvent
	var failures, attempted int
	cache := make(map[string][]RawEvent)
	venueCache := make(map[string]*events.PlaceInput)
	delay := time.Second
	if opts.RateLimitMs > 0 {
		delay = time.Duration(opts.RateLimitMs) * time.Millisecond
	}
	for _, listing := range raw {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if cfg.RecoverMissingDates {
			groups := recoveryGroups[listing.URL]
			group := groups[listing.sourceIdentityName()]
			if group != nil && group.hasStart {
				result = append(result, listing)
				continue
			}
			if listing.URL == "" {
				start, _, _ := normalizeStartDate(listing, source.GetTimezone(), now)
				if start != "" {
					result = append(result, listing)
					continue
				}
			}
			if group == nil || len(groups) > 1 {
				failures++
				continue
			}
			if group.attempted {
				continue
			}
			group.attempted = true
		}
		u, err := url.Parse(listing.URL)
		cacheKey := listing.URL
		if err == nil && cfg.canFillListingName(listing.URL) {
			cacheKey = programDetailKey(*u)
		}
		if previous, ok := cache[cacheKey]; ok {
			if cfg.Calendar != nil {
				continue
			}
			for _, detail := range previous {
				result = append(result, mergeDetailDate(listing, detail, cfg.Selectors != nil))
			}
			continue
		}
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
			cache[cacheKey] = nil
			continue
		}
		var sourceEventID string
		if idPattern != nil {
			match := idPattern.FindStringSubmatch(listing.URL)
			if len(match) != 2 || strings.TrimSpace(match[1]) == "" {
				failures++
				cache[cacheKey] = nil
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
		target := listing.URL
		if canonical != nil {
			u.Host = canonical.Host
			target, origin = u.String(), canonical
		}
		var details []RawEvent
		if cfg.RecoverMissingDates {
			var doc *goquery.Document
			if cfg.RenderBrowser {
				doc, err = render(requestCtx, source, target, origin)
			} else {
				client := &http.Client{Transport: base, Timeout: timeout, Jar: opts.CookieJar}
				doc, err = fetchLinkedDetailPage(requestCtx, client, origin, target, logger)
			}
			if err == nil {
				details, err = recoverDetailDateRows(doc, *cfg, source.GetTimezone(), now)
			}
		} else {
			details, err = fetchEventDetails(requestCtx, source, target, origin, base, timeout, delay, addressPattern, logger, now)
		}
		cancel()
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if err == nil && cfg.canFillListingName(listing.URL) && listing.Name == "" {
			listing.Name = details[0].Name
			if listing.Name == "" {
				err = fmt.Errorf("detail page has no name matching %q", cfg.Name)
			}
		}
		if err != nil {
			logger.Warn().Err(err).Str("url", listing.URL).Msg("scraper: could not extract event detail")
			failures++
			cache[cacheKey] = nil
			continue
		}
		detail := details[0]
		if cfg.Venue != nil && !cfg.Venue.inline() && detail.URL != "" {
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
					cache[cacheKey] = nil
					continue
				}
				venueCache[detail.URL] = place
			}
			detail.Place = place
		}
		for i := range details {
			details[i].SourceEventID = sourceEventID
			details[i].Place = detail.Place
			result = append(result, mergeDetailDate(listing, details[i], cfg.Selectors != nil || cfg.Calendar != nil))
		}
		cache[cacheKey] = details
	}
	if failures > 0 {
		if cfg.RecoverMissingDates {
			return result, []string{fmt.Sprintf("detail_pages_incomplete: %d listing(s) could not recover a published start date", failures)}, nil
		}
		return result, []string{fmt.Sprintf("detail_pages_incomplete: %d listing(s) could not be fetched or exceeded the detail cap", failures)}, nil
	}
	return result, nil, nil
}

type detailRecoveryGroup struct {
	hasStart  bool
	attempted bool
}

func groupDetailRecoveryListings(rows []RawEvent, timezone string, now time.Time) map[string]map[string]*detailRecoveryGroup {
	byURL := make(map[string]map[string]*detailRecoveryGroup)
	for _, row := range rows {
		if row.URL == "" {
			continue
		}
		groups := byURL[row.URL]
		if groups == nil {
			groups = make(map[string]*detailRecoveryGroup)
			byURL[row.URL] = groups
		}
		name := row.sourceIdentityName()
		group := groups[name]
		if group == nil {
			group = &detailRecoveryGroup{}
			groups[name] = group
		}
		start, _, _ := normalizeStartDate(row, timezone, now)
		if start != "" {
			group.hasStart = true
		}
	}
	return byURL
}

// programDetailKey compares discovery links without changing their public URL or ID.
func programDetailKey(u url.URL) string {
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	if strings.HasSuffix(u.EscapedPath(), "/") {
		u.Path = strings.TrimSuffix(u.Path, "/")
		u.RawPath = strings.TrimSuffix(u.RawPath, "/")
	}
	u.Fragment = ""
	return u.String()
}

// fetchEventDetails adapts the single-row detail contract and calendar rows to the
// same origin, caching, fetch budget, and listing merge pipeline.
func fetchEventDetails(ctx context.Context, source SourceConfig, target string, origin *url.URL, base http.RoundTripper, timeout, delay time.Duration, addressPattern *regexp.Regexp, logger zerolog.Logger, now time.Time) ([]RawEvent, error) {
	cfg := source.Selectors.DetailPages
	if cfg.Calendar != nil {
		doc, err := fetchLinkedDetailPage(ctx, &http.Client{Transport: base, Timeout: timeout}, origin, target, logger)
		if err != nil {
			return nil, err
		}
		rows, err := extractDetailCalendar(doc, *cfg.Calendar, source.GetTimezone(), now)
		if err != nil {
			return nil, err
		}
		if cfg.Name != "" {
			rows[0].Name = normalizeWhitespace(doc.Find(cfg.Name).First().Text())
		}
		if cfg.Venue.inline() {
			rows[0].Place, err = extractLinkedVenue(doc, *cfg.Venue, addressPattern)
		} else if cfg.Venue != nil {
			href := registrationLink(doc.Selection, cfg.Venue.Link, doc.Url.String())
			rows[0].URL = href
		}
		return rows, err
	}
	row, err := fetchEventDetail(ctx, source, target, origin, base, timeout, delay, addressPattern, logger, now)
	return []RawEvent{row}, err
}

// fetchEventDetail either reads a venue from the event page alone or applies the
// configured event selectors and observes the same HTML for inline venues.
func fetchEventDetail(ctx context.Context, source SourceConfig, target string, origin *url.URL, base http.RoundTripper, timeout, delay time.Duration, addressPattern *regexp.Regexp, logger zerolog.Logger, now time.Time) (RawEvent, error) {
	cfg := source.Selectors.DetailPages
	if cfg.Selectors == nil {
		if !cfg.Venue.inline() {
			return RawEvent{}, fmt.Errorf("detail selectors are required without an inline venue")
		}
		doc, err := fetchLinkedDetailPage(ctx, &http.Client{Transport: base, Timeout: timeout}, origin, target, logger)
		if err != nil {
			return RawEvent{}, err
		}
		place, err := extractLinkedVenue(doc, *cfg.Venue, addressPattern)
		return RawEvent{Place: place}, err
	}

	extractor := NewCollyExtractor(logger)
	extractor.SetTransport(sameOriginTransport{origin: origin, base: base, ctx: ctx})
	extractor.SetRateLimit(delay)
	clone := source
	clone.URL = target
	clone.URLs = nil
	clone.Selectors = *cfg.Selectors
	clone.MaxPages = 1
	clone.Selectors.DetailPages = nil
	var doc *goquery.Document
	var observeDocument func(*goquery.Document)
	if cfg.Venue.inline() {
		observeDocument = func(page *goquery.Document) { doc = page }
	} else if cfg.Venue != nil {
		// This link is only used for the venue fetch. The listing URL remains
		// the public event URL and identity input.
		clone.Selectors.URL = cfg.Venue.Link
	}
	details, _, err := extractor.scrapeWithSelectors(ctx, clone, observeDocument)
	if err != nil {
		return RawEvent{}, err
	}
	if len(details) != 1 {
		return RawEvent{}, fmt.Errorf("expected one detail event, got %d", len(details))
	}
	detail := details[0]
	start, _, _ := normalizeStartDate(detail, source.GetTimezone(), now)
	if start == "" {
		return RawEvent{}, fmt.Errorf("detail event has no parseable date")
	}
	if cfg.Venue.inline() {
		if doc == nil {
			return RawEvent{}, fmt.Errorf("detail event has no HTML document")
		}
		detail.Place, err = extractLinkedVenue(doc, *cfg.Venue, addressPattern)
	}
	return detail, err
}

func recoverDetailDateRows(doc *goquery.Document, cfg DetailPagesConfig, timezone string, now time.Time) ([]RawEvent, error) {
	if doc == nil {
		return nil, fmt.Errorf("detail page has no HTML document")
	}
	selectors := cfg.Selectors
	parent := doc.Find(selectors.EventList)
	if parent.Length() != 1 {
		return nil, fmt.Errorf("date recovery requires one detail event container matching %q", selectors.EventList)
	}
	if extractTextOrAttrFromSelection(parent, selectors.Name) == "" {
		return nil, fmt.Errorf("detail page has no name matching %q", selectors.Name)
	}

	var rows []RawEvent
	switch {
	case cfg.OccurrenceList != "":
		parent.Find(cfg.OccurrenceList).Each(func(_ int, row *goquery.Selection) {
			rows = append(rows, RawEvent{ExplicitDate: extractExplicitDate(row, selectors.ExplicitDate)})
		})
	case selectors.ExplicitDate != nil:
		rows = append(rows, RawEvent{ExplicitDate: extractExplicitDate(parent, selectors.ExplicitDate)})
	case len(selectors.DateSelectors) > 0:
		for _, parts := range extractDateSelectorPartsPerRow(parent, selectors.DateSelectors, selectors.DateSelectorsRepeatSingletons) {
			rows = append(rows, RawEvent{DateParts: parts})
		}
	default:
		rows = append(rows, RawEvent{
			StartDate: extractDateFromSelection(parent, selectors.StartDate),
			EndDate:   extractDateFromSelection(parent, selectors.EndDate),
		})
	}

	dates := rows[:0]
	for _, row := range rows {
		start, _, _ := normalizeStartDate(row, timezone, now)
		if start != "" {
			dates = append(dates, row)
		}
	}
	if len(dates) == 0 {
		return nil, fmt.Errorf("detail event has no parseable date")
	}
	return dates, nil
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
func mergeDetailDate(listing, detail RawEvent, useDetailDates bool) RawEvent {
	if useDetailDates {
		listing.StartDate = detail.StartDate
		listing.EndDate = detail.EndDate
		listing.DateParts = detail.DateParts
		listing.ExplicitDate = detail.ExplicitDate
	}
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
