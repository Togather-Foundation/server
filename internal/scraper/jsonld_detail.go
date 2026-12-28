package scraper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/andybalholm/cascadia"
)

// JSONLDDetailConfig selects supplemental fields from an event's linked page.
type JSONLDDetailConfig struct {
	MaxPages                  int                   `yaml:"max_pages" json:"max_pages"`
	RegistrationURL           string                `yaml:"registration_url" json:"registration_url"`
	OnlineOnly                *JSONLDOnlineEvidence `yaml:"online_only,omitempty" json:"online_only,omitempty"`
	OnlineLocationPlaceholder string                `yaml:"online_location_placeholder,omitempty" json:"online_location_placeholder,omitempty"`
}

// JSONLDOnlineEvidence matches an explicit online-only declaration on a single event page element.
type JSONLDOnlineEvidence struct {
	Selector    string `yaml:"selector" json:"selector"`
	Text        string `yaml:"text,omitempty" json:"text,omitempty"`
	TextPattern string `yaml:"text_pattern,omitempty" json:"text_pattern,omitempty"`
}

type jsonldOnlineMatcher struct {
	selector cascadia.Selector
	text     string
	pattern  *regexp.Regexp
}

func compileJSONLDOnlineEvidence(cfg *JSONLDOnlineEvidence) (*jsonldOnlineMatcher, error) {
	if cfg == nil {
		return nil, nil
	}
	selector, err := cascadia.Compile(cfg.Selector)
	if err != nil {
		return nil, fmt.Errorf("invalid CSS selector: %w", err)
	}
	text := strings.Join(strings.Fields(cfg.Text), " ")
	if (text == "") == (strings.TrimSpace(cfg.TextPattern) == "") {
		return nil, fmt.Errorf("configure exactly one of text and text_pattern")
	}
	matcher := &jsonldOnlineMatcher{selector: selector, text: text}
	if strings.TrimSpace(cfg.TextPattern) != "" {
		matcher.pattern, err = regexp.Compile(cfg.TextPattern)
		if err != nil {
			return nil, fmt.Errorf("invalid text_pattern: %w", err)
		}
		if matcher.pattern.MatchString("") {
			return nil, fmt.Errorf("text_pattern must not match empty text")
		}
	}
	return matcher, nil
}

func (m *jsonldOnlineMatcher) matches(doc *goquery.Document) bool {
	if m == nil {
		return false
	}
	nodes := doc.FindMatcher(m.selector)
	if nodes.Length() != 1 {
		return false
	}
	text := strings.Join(strings.Fields(nodes.Text()), " ")
	if m.pattern != nil {
		return m.pattern.MatchString(text)
	}
	return m.text == text
}

func validateJSONLDDetails(source SourceConfig, directExtraction bool) []string {
	cfg := source.Selectors.JSONLDDetails
	if cfg == nil {
		return nil
	}
	var errs []string
	if source.Tier != 0 || directExtraction || source.Sitemap != nil {
		errs = append(errs, "selectors.jsonld_details: only supported for tier 0 listing sources")
	}
	if cfg.MaxPages < 1 || cfg.MaxPages > 1000 {
		errs = append(errs, "selectors.jsonld_details.max_pages: must be between 1 and 1000")
	}
	if _, err := cascadia.Compile(cfg.RegistrationURL); err != nil {
		errs = append(errs, "selectors.jsonld_details.registration_url: must be a valid CSS selector")
	}
	if _, err := compileJSONLDOnlineEvidence(cfg.OnlineOnly); err != nil {
		errs = append(errs, fmt.Sprintf("selectors.jsonld_details.online_only: %s", err))
	}
	if cfg.OnlineOnly == nil && cfg.OnlineLocationPlaceholder != "" {
		errs = append(errs, "selectors.jsonld_details.online_location_placeholder: requires online_only")
	}
	return errs
}

type jsonldDetailCandidate struct {
	name            string
	origin          *url.URL
	ambiguous       bool
	onlineAmbiguous bool
	attendanceMode  string
	location        json.RawMessage
}

func collectJSONLDDetailCandidates(candidates map[string]jsonldDetailCandidate, listing string, rows []json.RawMessage) {
	origin, err := url.Parse(listing)
	if err != nil {
		return
	}
	for _, raw := range rows {
		name, eventURL, err := jsonLDGroupingIdentity(raw)
		if err != nil || eventURL == "" {
			continue
		}
		candidate, seen := candidates[eventURL]
		if seen && candidate.name != name {
			candidate.ambiguous = true
		}
		var publisher linkedEventRecord
		if json.Unmarshal(raw, &publisher) == nil {
			mode := jsonLDAttendanceMode(publisher.AttendanceMode)
			if seen && (candidate.attendanceMode != mode || !bytes.Equal(candidate.location, publisher.Location)) {
				candidate.onlineAmbiguous = true
			}
			candidate.attendanceMode, candidate.location = mode, publisher.Location
		}
		candidate.name = name
		if target, err := url.Parse(eventURL); err == nil && sameOrigin(origin, target) {
			candidate.origin = origin
		}
		candidates[eventURL] = candidate
	}
}

func (s *Scraper) enrichJSONLDDetails(ctx context.Context, source SourceConfig, opts ScrapeOptions, records []events.EventInput, candidates map[string]jsonldDetailCandidate) {
	cfg := source.Selectors.JSONLDDetails
	registrationSelector, err := cascadia.Compile(cfg.RegistrationURL)
	if err != nil {
		s.logger.Warn().Err(err).Str("source", source.Name).Msg("scraper: invalid JSON-LD detail registration selector")
		return
	}

	online, err := compileJSONLDOnlineEvidence(cfg.OnlineOnly)
	if err != nil {
		s.logger.Warn().Err(err).Str("source", source.Name).Msg("scraper: invalid JSON-LD detail online evidence")
		return
	}

	client := opts.HTTPClient(fetchTimeout)
	delay := 500 * time.Millisecond
	if opts.RateLimitMs > 0 {
		delay = time.Duration(opts.RateLimitMs) * time.Millisecond
	}

	attempts := 0
	for i := range records {
		if ctx.Err() != nil || attempts >= cfg.MaxPages {
			return
		}
		record := &records[i]
		candidate := candidates[record.URL]
		if (record.Offers != nil && online == nil) || candidate.origin == nil || candidate.ambiguous {
			continue
		}
		if attempts > 0 && waitForDetailRequest(ctx, delay) != nil {
			return
		}
		attempts++
		doc, err := fetchLinkedDetailPage(ctx, client, candidate.origin, record.URL, s.logger)
		if err != nil {
			s.logger.Debug().Err(err).Str("url", record.URL).Msg("scraper: could not fetch JSON-LD event detail")
			continue
		}
		if ctx.Err() != nil {
			return
		}
		detail, ok := matchJSONLDDetail(doc, record.URL)
		if !ok {
			continue
		}
		registration := jsonLDRegistration(doc, registrationSelector)
		if online != nil {
			target, _ := url.Parse(registration)
			canonical, _ := url.Parse(record.URL)
			if !absoluteEnrichURL(registration) || sameEnrichPage(target, doc.Url) || sameEnrichPage(target, canonical) {
				registration = ""
			}
		}
		if !candidate.onlineAmbiguous && online.matches(doc) && applyJSONLDOnlineRegistration(record, candidate.location, detail, doc.Url, registration, cfg.OnlineLocationPlaceholder) {
			continue
		}
		if registration != "" && record.Offers == nil {
			record.Offers = &events.OfferInput{URL: registration}
		}
	}
}

// matchJSONLDDetail requires a single Event on the page with an explicit,
// matching publisher URL. The page title, request URL alone, or the presence of a link are not
// evidence that the detail page is for the same event.
func matchJSONLDDetail(doc *goquery.Document, primaryURL string) (linkedEventRecord, bool) {
	candidates, err := readLinkedEventRecords(doc)
	if err != nil || len(candidates) != 1 {
		return linkedEventRecord{}, false
	}
	reference := extractStringValue(candidates[0].URL)
	return candidates[0], reference != "" && resolveURL(doc.Url.String(), reference) == primaryURL
}

func jsonLDRegistration(doc *goquery.Document, selector cascadia.Selector) string {
	link := doc.FindMatcher(selector)
	if link.Length() != 1 || goquery.NodeName(link) != "a" {
		return ""
	}
	return registrationHref(link, doc.Url.String())
}

func applyJSONLDOnlineRegistration(record *events.EventInput, listingLocation json.RawMessage, detail linkedEventRecord, pageURL *url.URL, registration, placeholder string) bool {
	if !absoluteEnrichURL(registration) || record.AttendanceMode == events.AttendanceModeMixed ||
		jsonLDAttendanceMode(detail.AttendanceMode) == events.AttendanceModeMixed {
		return false
	}
	if !canReplaceJSONLDPlace(jsonLDPhysicalLocation(listingLocation, placeholder), placeholder) ||
		!canReplaceJSONLDPlace(jsonLDPhysicalLocation(detail.Location, placeholder), placeholder) {
		return false
	}

	direct := record.VirtualLocation
	if direct == nil || sameRegistrationLink(direct.URL, registration) {
		direct = enrichPublicVirtualLocation(detail.Location, pageURL, nil, registration)
	}
	offer := events.OfferInput{}
	if record.Offers != nil {
		offer = *record.Offers
	}
	offer.URL = registration
	record.Offers = &offer
	record.Location = nil
	record.AttendanceMode = events.AttendanceModeOnline
	record.VirtualLocation = direct
	record.VirtualLocationDisclosure = ""
	if direct == nil {
		record.VirtualLocationDisclosure = events.VirtualLocationDisclosureRegistrationRequired
	}
	return true
}

func sameRegistrationLink(a, b string) bool {
	left, _ := url.Parse(a)
	right, _ := url.Parse(b)
	return sameEnrichPage(left, right) && left.RawQuery == right.RawQuery
}

func canReplaceJSONLDPlace(place *events.PlaceInput, placeholder string) bool {
	return place == nil || (placeholder != "" && *place == (events.PlaceInput{Name: placeholder}))
}

func jsonLDAttendanceMode(raw json.RawMessage) string {
	switch stripSchemaPrefix(extractStringValue(raw)) {
	case "OfflineEventAttendanceMode":
		return events.AttendanceModeOffline
	case "MixedEventAttendanceMode":
		return events.AttendanceModeMixed
	case "OnlineEventAttendanceMode":
		return events.AttendanceModeOnline
	default:
		return ""
	}
}

// jsonLDLocationEntries accepts both a single location and a list of locations.
func jsonLDLocationEntries(raw json.RawMessage) []json.RawMessage {
	var locations []json.RawMessage
	if json.Unmarshal(raw, &locations) != nil {
		return []json.RawMessage{raw}
	}
	return locations
}

func hasJSONLDLocationType(raw json.RawMessage, want string) bool {
	types, _ := jsonLDTypes(raw)
	return slices.ContainsFunc(types, func(kind string) bool {
		return stripSchemaPrefix(kind) == want
	})
}

func jsonLDPhysicalLocation(raw json.RawMessage, placeholder string) *events.PlaceInput {
	var fallback *events.PlaceInput
	for _, location := range jsonLDLocationEntries(raw) {
		var object struct {
			Type json.RawMessage `json:"@type"`
		}
		if json.Unmarshal(location, &object) == nil &&
			hasJSONLDLocationType(object.Type, "VirtualLocation") && !hasJSONLDLocationType(object.Type, "Place") {
			continue
		}
		if place := parseLocation(location); place != nil {
			if !canReplaceJSONLDPlace(place, placeholder) {
				return place
			}
			fallback = place
		}
	}
	return fallback
}
