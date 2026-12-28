package scraper

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/andybalholm/cascadia"
	"github.com/rs/zerolog"
)

// EnrichPageConfig reads explicitly selected metadata on the matched event's public page.
type EnrichPageConfig struct {
	URLPathPattern string                `yaml:"url_path_pattern" json:"url_path_pattern"`
	VenueGate      *EnrichPageGate       `yaml:"venue_gate,omitempty" json:"venue_gate,omitempty"`
	VirtualGate    *EnrichPageGate       `yaml:"virtual_gate,omitempty" json:"virtual_gate,omitempty"`
	PublicLocality *EnrichPublicLocality `yaml:"public_locality,omitempty" json:"public_locality,omitempty"`
}

// EnrichPageGate recognizes an explicit public address or online access disclosure.
type EnrichPageGate struct {
	Selector string `yaml:"selector" json:"selector"`
	Text     string `yaml:"text" json:"text"`
}

type EnrichPublicLocality struct {
	AddressLocality string `yaml:"address_locality" json:"address_locality"`
	AddressRegion   string `yaml:"address_region,omitempty" json:"address_region,omitempty"`
	AddressCountry  string `yaml:"address_country,omitempty" json:"address_country,omitempty"`
}

func validateEnrichPage(cfg *EnrichConfig) []string {
	page := cfg.EventPage
	if page == nil {
		return nil
	}
	var errs []string
	if page.URLPathPattern == "" {
		errs = append(errs, "enrich.event_page.url_path_pattern: required")
	} else if _, err := regexp.Compile(page.URLPathPattern); err != nil {
		errs = append(errs, fmt.Sprintf("enrich.event_page.url_path_pattern: %s", err))
	}
	if slices.Contains(cfg.Fields, "venue_disclosure") &&
		(page.VenueGate == nil || page.PublicLocality == nil || strings.TrimSpace(page.PublicLocality.AddressLocality) == "") {
		errs = append(errs, "enrich.event_page: venue_disclosure requires venue_gate and public_locality.address_locality")
	}
	for _, item := range []struct {
		key  string
		gate *EnrichPageGate
	}{{"venue_gate", page.VenueGate}, {"virtual_gate", page.VirtualGate}} {
		if item.gate == nil {
			continue
		}
		if _, err := compileEnrichGate(item.gate); err != nil {
			errs = append(errs, fmt.Sprintf("enrich.event_page.%s: %s", item.key, err))
		}
	}
	return errs
}

type enrichGateMatcher struct {
	selector cascadia.Selector
	text     string
}

func compileEnrichGate(input *EnrichPageGate) (*enrichGateMatcher, error) {
	if input == nil {
		return nil, nil
	}
	if strings.TrimSpace(input.Selector) == "" || strings.TrimSpace(input.Text) == "" {
		return nil, fmt.Errorf("selector and text are required")
	}
	selector, err := cascadia.Compile(input.Selector)
	if err != nil {
		return nil, fmt.Errorf("invalid CSS selector: %w", err)
	}
	return &enrichGateMatcher{selector: selector, text: strings.Join(strings.Fields(input.Text), " ")}, nil
}

func (g *enrichGateMatcher) matches(doc *goquery.Document) bool {
	if g == nil {
		return false
	}
	return doc.FindMatcher(g.selector).FilterFunction(func(_ int, node *goquery.Selection) bool {
		return strings.Join(strings.Fields(node.Text()), " ") == g.text
	}).Length() > 0
}

type enrichPageLoader func(ctx context.Context, row *RawEvent, source SourceConfig, matchedURL string) error

type enrichPageRecord struct {
	attendanceMode string
	venueGated     bool
	virtual        *events.VirtualLocationInput
}

func newEnrichPageLoader(client *http.Client, cfg *EnrichConfig, log zerolog.Logger) (enrichPageLoader, error) {
	page := cfg.EventPage
	if page == nil {
		return nil, nil
	}
	origin, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("parse event-page origin: %w", err)
	}
	allowedPath, err := regexp.Compile(page.URLPathPattern)
	if err != nil {
		return nil, fmt.Errorf("compile event-page path pattern: %w", err)
	}
	venueGate, err := compileEnrichGate(page.VenueGate)
	if err != nil {
		return nil, fmt.Errorf("compile venue gate: %w", err)
	}
	virtualGate, err := compileEnrichGate(page.VirtualGate)
	if err != nil {
		return nil, fmt.Errorf("compile virtual gate: %w", err)
	}
	cache := map[string]enrichPageRecord{}
	return func(ctx context.Context, row *RawEvent, source SourceConfig, matchedURL string) error {
		record, ok := cache[matchedURL]
		if !ok {
			parsed, err := url.Parse(matchedURL)
			if err != nil || !sameOrigin(origin, parsed) || !allowedPath.MatchString(parsed.Path) {
				return fmt.Errorf("matched event page doesn't meet the configured origin and path policy")
			}
			doc, err := fetchLinkedDetailPage(ctx, client, origin, matchedURL, log)
			if err != nil {
				return fmt.Errorf("fetch matched event page: %w", err)
			}
			record, err = readEnrichPageRecord(doc, parsed, matchedURL, allowedPath, venueGate, virtualGate)
			if err != nil {
				return err
			}
			cache[matchedURL] = record
		}
		return applyEnrichPageRecord(row, source, cfg, record)
	}, nil
}

func readEnrichPageRecord(doc *goquery.Document, pageURL *url.URL, matchedURL string, allowedPath *regexp.Regexp, venueGate, virtualGate *enrichGateMatcher) (enrichPageRecord, error) {
	structured, err := readLinkedEventRecords(doc)
	if err != nil {
		return enrichPageRecord{}, fmt.Errorf("parse matched event page metadata: %w", err)
	}
	for _, entry := range structured {
		if extractStringValue(entry.URL) != matchedURL {
			continue
		}
		var attendanceMode string
		if len(entry.AttendanceMode) > 0 && json.Unmarshal(entry.AttendanceMode, &attendanceMode) != nil {
			continue
		}
		record := enrichPageRecord{attendanceMode: attendanceMode, venueGated: venueGate.matches(doc)}
		if !virtualGate.matches(doc) && attendanceMode != events.AttendanceModeOffline {
			record.virtual = enrichPublicVirtualLocation(entry.Location, pageURL, allowedPath, "")
		}
		return record, nil
	}
	return enrichPageRecord{}, fmt.Errorf("matched page contains no JSON-LD Event with the matching URL")
}

func applyEnrichPageRecord(row *RawEvent, source SourceConfig, cfg *EnrichConfig, record enrichPageRecord) error {
	hasPlace := row.Place != nil || row.Location != "" || source.DefaultLocation != nil
	if slices.Contains(cfg.Fields, "attendance_mode") {
		switch record.attendanceMode {
		case events.AttendanceModeOffline, events.AttendanceModeMixed:
			row.AttendanceMode = record.attendanceMode
		case events.AttendanceModeOnline:
			if hasPlace {
				return fmt.Errorf("secondary online-only attendance conflicts with the primary physical venue")
			}
			row.AttendanceMode = record.attendanceMode
		default:
			return fmt.Errorf("matched event page has no recognized attendance mode")
		}
	}
	if slices.Contains(cfg.Fields, "virtual_location") && record.virtual != nil {
		registration, _ := url.Parse(row.RegistrationURL)
		virtual, _ := url.Parse(record.virtual.URL)
		if !sameEnrichPage(virtual, registration) {
			row.VirtualLocation = record.virtual
		}
	}
	if slices.Contains(cfg.Fields, "venue_disclosure") && record.venueGated && !hasPlace && row.AttendanceMode != events.AttendanceModeOnline {
		locality := cfg.EventPage.PublicLocality
		row.VenueDisclosure = events.VenueDisclosureRegistrationRequired
		row.PublicLocality = &events.PublicLocality{
			AddressLocality: locality.AddressLocality, AddressRegion: locality.AddressRegion, AddressCountry: locality.AddressCountry,
		}
	}
	return nil
}

func enrichPublicVirtualLocation(data json.RawMessage, pageURL *url.URL, allowedPath *regexp.Regexp, registration string) *events.VirtualLocationInput {
	for _, raw := range jsonLDLocationEntries(data) {
		var location struct {
			Type json.RawMessage `json:"@type"`
			URL  string          `json:"url"`
			Name string          `json:"name"`
		}
		if json.Unmarshal(raw, &location) != nil || !hasJSONLDLocationType(location.Type, "VirtualLocation") ||
			!absoluteEnrichURL(location.URL) {
			continue
		}
		target, _ := url.Parse(location.URL)
		if sameEnrichPage(target, pageURL) || sameRegistrationLink(location.URL, registration) ||
			(allowedPath != nil && sameOrigin(pageURL, target) && allowedPath.MatchString(target.Path)) {
			continue
		}
		return &events.VirtualLocationInput{Type: "VirtualLocation", URL: location.URL, Name: location.Name}
	}
	return nil
}

func sameEnrichPage(a, b *url.URL) bool {
	return sameOrigin(a, b) && strings.TrimSuffix(a.Path, "/") == strings.TrimSuffix(b.Path, "/")
}
