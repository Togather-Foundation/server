package scraper

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/ical"
	"github.com/rs/zerolog"
)

// ICSExtractor fetches and parses an ICS feed URL.
type ICSExtractor struct {
	client             *http.Client
	maxBodyBytes       int64 // Default: 10 * 1024 * 1024 (10 MB)
	insecureSkipVerify bool  // Skip TLS verification
	logger             zerolog.Logger
}

// defaultICSMaxBodyBytes is the default maximum ICS feed body size.
const defaultICSMaxBodyBytes int64 = 10 * 1024 * 1024 // 10 MB

// NewICSExtractor creates an ICS extractor with the given HTTP client.
// maxBodyBytes defaults to 10 MB if <= 0.
// insecureSkipVerify disables TLS certificate verification (use for dev/testing only).
func NewICSExtractor(client *http.Client, maxBodyBytes int64, insecureSkipVerify bool, logger zerolog.Logger) *ICSExtractor {
	if maxBodyBytes <= 0 {
		maxBodyBytes = defaultICSMaxBodyBytes
	}
	return &ICSExtractor{
		client:             client,
		maxBodyBytes:       maxBodyBytes,
		insecureSkipVerify: insecureSkipVerify,
		logger:             logger,
	}
}

// Extract fetches the ICS feed and returns EventInputs.
func (e *ICSExtractor) Extract(ctx context.Context, cfg SourceConfig, icsConfig config.ICSConfig) ([]events.EventInput, []string, error) {
	return e.extract(ctx, cfg, icsConfig, nil)
}

func (e *ICSExtractor) extract(ctx context.Context, cfg SourceConfig, icsConfig config.ICSConfig, eventNow func() time.Time) ([]events.EventInput, []string, error) {
	var allWarnings []string
	rules, err := compileExclusionRules(cfg)
	if err != nil {
		return nil, nil, err
	}

	// 1. Fetch the ICS feed.
	data, fetchWarnings, err := e.fetchFeed(ctx, cfg.URL, cfg.Headers)
	allWarnings = append(allWarnings, fetchWarnings...)
	if err != nil {
		return nil, allWarnings, fmt.Errorf("ics fetch %q: %w", cfg.URL, err)
	}

	// 2. Parse the ICS data.
	// Exclude before event validation/recurrence mapping, which can themselves
	// generate warnings for malformed or private VEVENTs.
	var candidates []events.EventInput
	var keep func(name, eventURL string) bool
	if len(rules) > 0 {
		keep = func(name, eventURL string) bool {
			candidate := events.EventInput{Name: name, URL: eventURL}
			candidates = append(candidates, candidate)
			for _, rule := range rules {
				value := eventURL
				if rule.field == "title_pattern" {
					value = name
				}
				if rule.re.MatchString(value) {
					return false
				}
			}
			return true
		}
	}
	cal, err := ical.ParseWithEventFilter(data, keep)
	if len(rules) > 0 {
		filterExcludedEvents(candidates, rules, cfg.Name, e.logger)
	}
	if err != nil {
		return nil, allWarnings, fmt.Errorf("ics parse: %w", err)
	}
	allWarnings = append(allWarnings, cal.Warnings...)

	// 3. Build mapper options from source config.
	opts := ical.MapperOptions{
		SourceURL:              cfg.URL,
		SourceName:             cfg.Name,
		TrustLevel:             cfg.TrustLevel,
		License:                cfg.License,
		AttributionText:        cfg.AttributionText,
		AttributionURL:         cfg.AttributionURL,
		Timezone:               cfg.Timezone,
		CountryCode:            "CA",
		SuppressReviewWarnings: cfg.SuppressReviewWarnings,
		SourceHorizonDays:      cfg.HorizonDays,
		Logger:                 e.logger,
	}

	if opts.License == "" {
		opts.License = "CC0-1.0"
	}

	if eventNow != nil {
		opts.Now = eventNow()
	}

	// Apply ICS config defaults.
	if icsConfig.HorizonDays > 0 {
		opts.HorizonDays = icsConfig.HorizonDays
	}
	if icsConfig.MaxOccurrences > 0 {
		opts.MaxOccurrences = icsConfig.MaxOccurrences
	}

	// Map default location.
	if cfg.DefaultLocation != nil {
		opts.DefaultLocation = cfg.DefaultLocation.ToPlaceInput()
	}

	// 4. Map parsed events to EventInputs.
	for i := range cal.Events {
		event := &cal.Events[i]
		event.Summary = protectUnknownEntities(event.Summary)
		event.Description = protectUnknownEntities(event.Description)
	}
	results, mapWarnings, err := ical.MapToEventInputs(ctx, cal, opts)
	if err != nil {
		return nil, append(allWarnings, mapWarnings...), fmt.Errorf("ics map: %w", err)
	}
	allWarnings = append(allWarnings, mapWarnings...)

	// The mapper strips tags and escapes the surviving text for HTML.
	// Restore plain text without interpreting any entity literals it escaped.
	for i := range results {
		event := &results[i]
		event.Name = decodeEventText(event.Name)
		event.Description = decodeEventText(event.Description)
		if event.Recurrence != nil {
			// Expanded occurrences share their mapper recurrence. Copy before
			// decoding so a literal entity never gets decoded by a second row.
			recurrence := *event.Recurrence
			recurrence.SeriesName = decodeEventText(recurrence.SeriesName)
			event.Recurrence = &recurrence
		}
	}

	return results, allWarnings, nil
}

// ICSUserAgent is defined in useragent.go.

// fetchFeed fetches the ICS feed from the given URL with body size limits
// and redirect handling. extraHeaders are merged on top of the default
// headers (User-Agent, Accept); a User-Agent in extraHeaders overrides the default.
func (e *ICSExtractor) fetchFeed(ctx context.Context, feedURL string, extraHeaders map[string]string) ([]byte, []string, error) {
	var warnings []string

	// Create HTTP client with redirect limit (same as Tier 3 REST).
	client := *e.client
	client.CheckRedirect = limitRedirects(10)

	// Apply TLS config if insecure skip verify is enabled.
	if e.insecureSkipVerify {
		transport := client.Transport
		if transport == nil {
			transport = http.DefaultTransport
		}
		client.Transport = &http.Transport{
			Proxy:               transport.(*http.Transport).Proxy,
			TLSClientConfig:     &tls.Config{InsecureSkipVerify: true},
			DialContext:         transport.(*http.Transport).DialContext,
			TLSHandshakeTimeout: transport.(*http.Transport).TLSHandshakeTimeout,
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "text/calendar")
	req.Header.Set("User-Agent", ICSUserAgent)
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // best-effort close on HTTP response body

	// HTTP 204 No Content → empty calendar, not an error.
	if resp.StatusCode == http.StatusNoContent {
		return nil, nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	// Check Content-Type — warn if not text/calendar.
	ct := resp.Header.Get("Content-Type")
	if ct != "" && !isCalendarContentType(ct) {
		warnings = append(warnings,
			fmt.Sprintf("expected text/calendar, got %s — likely error page", ct))
	}

	// Read with body size limit. Read limit+1 bytes to detect overflow.
	limitReader := io.LimitReader(resp.Body, e.maxBodyBytes+1)
	data, err := io.ReadAll(limitReader)
	if err != nil {
		return nil, warnings, fmt.Errorf("read body: %w", err)
	}
	if int64(len(data)) > e.maxBodyBytes {
		return nil, warnings, fmt.Errorf("body exceeds %d bytes limit", e.maxBodyBytes)
	}

	return data, warnings, nil
}

// isCalendarContentType checks if the Content-Type is a calendar MIME type.
func isCalendarContentType(ct string) bool {
	// Normalize: truncate and lowercase before checking prefix.
	if len(ct) > 50 {
		ct = ct[:50]
	}
	ct = strings.ToLower(ct)
	return strings.HasPrefix(ct, "text/calendar") || strings.HasPrefix(ct, "application/ics")
}

// scrapeICS handles ICS extraction for a single source.
func (s *Scraper) scrapeICS(ctx context.Context, source SourceConfig, opts ScrapeOptions) (ScrapeResult, error) {
	result := ScrapeResult{
		SourceName: source.Name,
		SourceURL:  source.URL,
		Tier:       source.Tier,
		DryRun:     opts.DryRun,
	}

	return s.runWithTracking(ctx, &result, func(ctx context.Context) (int, []events.EventInput, []string, error) {
		// The ICS source timeout takes precedence over the global scrape option.
		if source.RequestTimeoutSeconds > 0 {
			opts.RequestTimeout = time.Duration(source.RequestTimeoutSeconds) * time.Second
		}
		opts.TLSFingerprint = source.TLSFingerprint
		httpClient := opts.HTTPClient(fetchTimeout)
		maxBody := s.icsConfig.MaxBodyBytes
		if maxBody <= 0 {
			maxBody = defaultICSMaxBodyBytes
		}
		// Override with source-specific max_body_bytes if set.
		if source.MaxBodyBytes > 0 {
			maxBody = source.MaxBodyBytes
		}
		extractor := NewICSExtractor(httpClient, maxBody, source.InsecureSkipVerify, s.logger)

		eventInputs, warnings, err := extractor.extract(ctx, source, s.icsConfig, s.eventNow)
		if err != nil {
			return 0, nil, warnings, err
		}

		// Apply limit if set.
		if opts.Limit > 0 && len(eventInputs) > opts.Limit {
			eventInputs = eventInputs[:opts.Limit]
		}

		return len(eventInputs), eventInputs, warnings, nil
	}, source), nil
}
