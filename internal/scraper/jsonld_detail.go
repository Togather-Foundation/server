package scraper

import (
	"context"
	"encoding/json"
	"net/url"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/andybalholm/cascadia"
)

// JSONLDDetailConfig selects supplemental fields from an event's linked page.
type JSONLDDetailConfig struct {
	MaxPages        int    `yaml:"max_pages" json:"max_pages"`
	RegistrationURL string `yaml:"registration_url" json:"registration_url"`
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
	return errs
}

type jsonldDetailCandidate struct {
	name      string
	origin    *url.URL
	ambiguous bool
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
		if record.Offers != nil || candidate.origin == nil || candidate.ambiguous {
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
		if !matchesJSONLDDetail(doc, record.URL) {
			continue
		}
		applyJSONLDRegistration(record, doc, registrationSelector)
	}
}

// matchesJSONLDDetail requires a single Event on the page with an explicit,
// matching publisher URL. The page title, request URL alone, or the presence of a link are not
// evidence that the detail page is for the same event.
func matchesJSONLDDetail(doc *goquery.Document, primaryURL string) bool {
	candidates, err := readLinkedEventRecords(doc)
	if err != nil || len(candidates) != 1 {
		return false
	}
	reference := extractStringValue(candidates[0].URL)
	return reference != "" && resolveURL(doc.Url.String(), reference) == primaryURL
}

func applyJSONLDRegistration(record *events.EventInput, doc *goquery.Document, selector cascadia.Selector) {
	link := doc.FindMatcher(selector)
	if link.Length() != 1 || goquery.NodeName(link) != "a" {
		return
	}
	registration := registrationHref(link, doc.Url.String())
	if registration != "" {
		record.Offers = &events.OfferInput{URL: registration}
	}
}
