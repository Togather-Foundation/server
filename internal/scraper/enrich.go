package scraper

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/ical"
)

// EnrichConfig joins each primary event to one record in a secondary feed.
type EnrichConfig struct {
	URL              string            `yaml:"url" json:"url"`
	ExtractionMethod string            `yaml:"extraction_method" json:"extraction_method"`
	PrimaryKey       string            `yaml:"primary_key" json:"primary_key"`
	SecondaryKey     string            `yaml:"secondary_key" json:"secondary_key"`
	Fields           []string          `yaml:"fields" json:"fields"`
	RequiredFields   []string          `yaml:"required_fields,omitempty" json:"required_fields,omitempty"`
	SameLocalDate    bool              `yaml:"same_local_date,omitempty" json:"same_local_date,omitempty"`
	EventPage        *EnrichPageConfig `yaml:"event_page,omitempty" json:"event_page,omitempty"`
}

// enrichTiming overlays secondary values after the usual primary date parsing.
// Preserve the raw primary fields for ID derivation and independent door times.
type enrichTiming struct {
	startDate string
	endDate   string
}

func validateEnrichConfig(source SourceConfig) []string {
	cfg := source.Enrich
	if cfg == nil {
		return nil
	}
	var errs []string
	if (source.ExtractionMethod != "" && source.ExtractionMethod != "scraper") || source.Tier != 1 || source.Sitemap != nil {
		errs = append(errs, "enrich: only supported with tier 1 selector sources without sitemap")
	}
	if source.Selectors.OccurrenceIDFromStart {
		errs = append(errs, "enrich: cannot derive the primary occurrence ID from an enriched start time")
	}
	if !absoluteEnrichURL(cfg.URL) {
		errs = append(errs, "enrich.url: must be an absolute HTTP(S) URL without credentials or a fragment")
	}
	if cfg.ExtractionMethod != "ics" {
		errs = append(errs, "enrich.extraction_method: must be ics")
	}
	if cfg.PrimaryKey != "url" && cfg.PrimaryKey != "registration_url" {
		errs = append(errs, "enrich.primary_key: must be url or registration_url")
	}
	if cfg.SecondaryKey != "url" {
		errs = append(errs, "enrich.secondary_key: must be url")
	}
	if len(cfg.Fields) == 0 {
		errs = append(errs, "enrich.fields: at least one field is required")
	}
	seen := map[string]bool{}
	pageFields := false
	for _, field := range cfg.Fields {
		if seen[field] {
			errs = append(errs, fmt.Sprintf("enrich.fields: duplicate field %q", field))
		}
		seen[field] = true
		switch field {
		case "start_date", "end_date":
		case "attendance_mode", "virtual_location", "venue_disclosure":
			pageFields = true
		default:
			errs = append(errs, fmt.Sprintf("enrich.fields: unsupported field %q", field))
		}
	}
	if pageFields != (cfg.EventPage != nil) {
		errs = append(errs, "enrich.event_page: configure a matched event page when requesting attendance_mode, virtual_location or venue_disclosure")
	}
	for _, field := range cfg.RequiredFields {
		switch field {
		case "timed_start", "end_date", "registration_url":
		default:
			errs = append(errs, fmt.Sprintf("enrich.required_fields: unsupported field %q", field))
		}
	}
	return append(errs, validateEnrichPage(cfg)...)
}

func absoluteEnrichURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

func (s *Scraper) enrichRawEvents(ctx context.Context, source SourceConfig, primary []RawEvent, opts ScrapeOptions, now time.Time) ([]RawEvent, []string, error) {
	cfg := source.Enrich
	if cfg == nil || len(primary) == 0 {
		return primary, nil, nil
	}
	if source.RequestTimeoutSeconds > 0 {
		opts.RequestTimeout = time.Duration(source.RequestTimeoutSeconds) * time.Second
	}
	client := opts.HTTPClient(fetchTimeout)
	maxBody := s.icsConfig.MaxBodyBytes
	if source.MaxBodyBytes > 0 {
		maxBody = source.MaxBodyBytes
	}
	extractor := NewICSExtractor(client, maxBody, false, s.logger)
	data, warnings, err := extractor.fetchFeed(ctx, cfg.URL, nil)
	if err != nil {
		return nil, warnings, fmt.Errorf("fetch enrichment calendar: %w", err)
	}

	// Count URLs before the parser drops duplicate UIDs or invalid events.
	// A duplicate cannot silently become an apparently unique match.
	counts := map[string]int{}
	var calendar ical.ParsedCalendar
	if data != nil {
		parsed, err := ical.ParseWithEventFilter(data, func(_ string, eventURL string) bool {
			if eventURL != "" {
				counts[eventURL]++
			}
			return true
		})
		if err != nil {
			return nil, warnings, fmt.Errorf("parse enrichment calendar: %w", err)
		}
		calendar = *parsed
	}
	warnings = append(warnings, calendar.Warnings...)
	byURL := make(map[string]ical.ParsedEvent, len(calendar.Events))
	for _, entry := range calendar.Events {
		if counts[entry.URL] == 1 {
			byURL[entry.URL] = entry
		}
	}

	applyPage, err := newEnrichPageLoader(client, cfg, s.logger)
	if err != nil {
		return nil, warnings, err
	}
	claimed := map[string]string{}
	var out []RawEvent
	for _, row := range primary {
		if err := ctx.Err(); err != nil {
			return nil, warnings, err
		}
		key := row.URL
		if cfg.PrimaryKey == "registration_url" {
			key = row.RegistrationURL
		}
		entry, matched := byURL[key]
		candidate := row
		identity := eventIDFromRaw(row, source)
		matchedPrimary := false
		switch {
		case key == "":
			warnings = append(warnings, fmt.Sprintf("enrich_missing_primary_key: %q has no %s", row.Name, cfg.PrimaryKey))
		case counts[key] > 1:
			warnings = append(warnings, fmt.Sprintf("enrich_ambiguous_match: %q matches %d calendar records", row.Name, counts[key]))
		case !matched:
			warnings = append(warnings, fmt.Sprintf("enrich_no_match: %q has no usable calendar record for %q", row.Name, key))
		case entry.Status == "CANCELLED":
			warnings = append(warnings, fmt.Sprintf("enrich_cancelled_match: calendar marks %q cancelled", row.Name))
			continue
		case claimed[key] != "" && claimed[key] != identity:
			warnings = append(warnings, fmt.Sprintf("enrich_duplicate_primary_key: %q and %q match the same calendar record", claimed[key], identity))
			continue
		default:
			candidate, err = enrichMatchedRow(ctx, row, cfg, source, entry, applyPage, now)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("enrich_invalid_match: %q: %s", row.Name, err))
				candidate = row
			} else {
				matchedPrimary = true
			}
		}
		if err := validateEnrichedRow(candidate, source, now); err != nil {
			warnings = append(warnings, fmt.Sprintf("enrich_invalid_record: %q: %s", row.Name, err))
			continue
		}
		if matchedPrimary {
			claimed[key] = identity
		}
		out = append(out, candidate)
	}
	return out, warnings, ctx.Err()
}

func enrichMatchedRow(ctx context.Context, primary RawEvent, cfg *EnrichConfig, source SourceConfig, entry ical.ParsedEvent, applyPage enrichPageLoader, now time.Time) (RawEvent, error) {
	date, err := extractEnrichTiming(primary, cfg, source, entry, now)
	if err != nil {
		return primary, err
	}
	if applyPage != nil {
		if err := applyPage(ctx, &primary, source, entry.URL); err != nil {
			return primary, err
		}
	}
	primary.enrichment = date
	return primary, nil
}

func extractEnrichTiming(primary RawEvent, cfg *EnrichConfig, source SourceConfig, entry ical.ParsedEvent, now time.Time) (enrichTiming, error) {
	var timing enrichTiming
	loc := loadTimezone(source.GetTimezone())
	start := enrichCalendarTime(entry.Start, loc, entry.AllDay)
	if cfg.SameLocalDate {
		primaryStart, _, _ := normalizeStartDate(primary, source.GetTimezone(), now)
		primaryTime, ok := parseBound(primaryStart, false, loc)
		if !ok || primaryTime.In(loc).Format(time.DateOnly) != start.Format(time.DateOnly) {
			return timing, fmt.Errorf("primary and secondary local dates differ or the primary date is unavailable")
		}
	}
	if slices.Contains(cfg.Fields, "start_date") {
		timing.startDate = start.Format(time.RFC3339)
		if entry.AllDay {
			timing.startDate = start.Format(time.DateOnly)
		}
	}
	end := enrichCalendarTime(entry.End, loc, entry.AllDay)
	if slices.Contains(cfg.Fields, "end_date") && !entry.End.IsZero() && end.After(start) {
		timing.endDate = end.Format(time.RFC3339)
		if entry.AllDay {
			// iCalendar date-valued DTEND is exclusive; SEL end days are inclusive.
			timing.endDate = end.AddDate(0, 0, -1).Format(time.DateOnly)
		}
	}
	return timing, nil
}

func enrichCalendarTime(t time.Time, loc *time.Location, allDay bool) time.Time {
	if allDay || t.Location() == time.Local {
		// The iCalendar parser marks floating local clocks with time.Local.
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), loc)
	}
	return t.In(loc)
}

func validateEnrichedRow(row RawEvent, source SourceConfig, now time.Time) error {
	input, err := NormalizeRawEvent(row, source, now)
	if err != nil {
		return err
	}
	for _, field := range source.Enrich.RequiredFields {
		switch field {
		case "timed_start":
			if input.AllDay || input.StartDate == "" {
				return fmt.Errorf("a timed start is required")
			}
		case "end_date":
			if input.EndDate == "" {
				return fmt.Errorf("an end date is required")
			}
		case "registration_url":
			if input.Offers == nil || !absoluteEnrichURL(strings.TrimSpace(input.Offers.URL)) {
				return fmt.Errorf("a public registration URL is required")
			}
		}
	}
	_, err = events.ValidateEventInput(input, "")
	if err != nil {
		return fmt.Errorf("event input validation: %w", err)
	}
	return nil
}
