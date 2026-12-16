package scraper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/rs/zerolog"
)

const maxHTMLBodyBytes = 10 << 20

// LinkedVenueConfig describes a venue on an event detail or linked venue page.
type LinkedVenueConfig struct {
	Link           string `yaml:"link,omitempty" json:"link,omitempty"`
	Name           string `yaml:"name" json:"name"`
	Address        string `yaml:"address" json:"address"`
	AddressPattern string `yaml:"address_pattern" json:"address_pattern"`
	AddressCountry string `yaml:"address_country,omitempty" json:"address_country,omitempty"`
}

func (v *LinkedVenueConfig) inline() bool {
	return v != nil && v.Link == ""
}

// DetailOrganizerConfig identifies the organizer shared by a listing's events.
type DetailOrganizerConfig struct {
	Name string `yaml:"name" json:"name"`
	URL  string `yaml:"url,omitempty" json:"url,omitempty"`
}

func registrationLink(container *goquery.Selection, selector, pageURL string) string {
	link := container.Find(selector).First()
	if container.Is(selector) {
		link = container
	}
	return registrationHref(link, pageURL)
}

func registrationHref(link *goquery.Selection, pageURL string) string {
	href, _ := link.Attr("href")
	href = strings.TrimSpace(href)
	if href == "" || strings.HasPrefix(href, "#") {
		return ""
	}
	candidate, err := url.Parse(href)
	if err != nil || candidate.User != nil {
		return ""
	}
	if candidate.IsAbs() {
		if (candidate.Scheme == "http" || candidate.Scheme == "https") && candidate.Hostname() != "" {
			return href
		}
		return ""
	}
	return resolveURL(pageURL, href)
}

func validateLinkedDetails(selectors SelectorConfig) []string {
	cfg := selectors.DetailPages
	var errs []string
	if organizer := cfg.Organizer; organizer != nil {
		if strings.TrimSpace(organizer.Name) == "" {
			errs = append(errs, "detail_pages.organizer.name is required")
		}
		if organizer.URL != "" {
			u, err := url.Parse(organizer.URL)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
				errs = append(errs, "detail_pages.organizer.url must be an absolute HTTP(S) URL")
			}
		}
	}
	if cfg.EventIDPattern != "" {
		if re, err := regexp.Compile(cfg.EventIDPattern); err != nil || re.NumSubexp() != 1 {
			errs = append(errs, "detail_pages.event_id_pattern: must be a regular expression with one capture")
		}
		if selectors.OccurrenceID != "" || selectors.OccurrenceIDFromStart {
			errs = append(errs, "detail_pages.event_id_pattern: cannot be combined with occurrence ID selectors")
		}
	}
	if venue := cfg.Venue; venue != nil {
		if venue.Link != "" && strings.TrimSpace(venue.Link) == "" {
			errs = append(errs, "detail_pages.venue.link: must be a nonblank selector when supplied")
		}
		if strings.TrimSpace(venue.Name) == "" || strings.TrimSpace(venue.Address) == "" {
			errs = append(errs, "detail_pages.venue: name and address selectors are required")
		}
		re, err := regexp.Compile(venue.AddressPattern)
		if err != nil || re.SubexpIndex("street_address") < 0 {
			errs = append(errs, "detail_pages.venue.address_pattern: must be a regular expression with a street_address named capture")
		} else {
			seen := make(map[string]bool)
			for _, name := range re.SubexpNames()[1:] {
				switch name {
				case "street_address", "address_locality", "address_region", "postal_code", "address_country":
					if !seen[name] {
						seen[name] = true
						continue
					}
				}
				errs = append(errs, fmt.Sprintf("detail_pages.venue.address_pattern: invalid or duplicate capture %q", name))
			}
		}
	}
	return errs
}

func fetchLinkedDetailPage(ctx context.Context, client *http.Client, origin *url.URL, targetURL string, logger zerolog.Logger) (*goquery.Document, error) {
	target, err := url.Parse(targetURL)
	if err != nil || !sameOrigin(origin, target) {
		return nil, fmt.Errorf("detail URL leaves listing origin")
	}
	client = safeClient(client, func(req *http.Request, via []*http.Request) error {
		if !sameOrigin(origin, req.URL) {
			return fmt.Errorf("detail redirect leaves listing origin")
		}
		return limitRedirects(3)(req, via)
	})
	allowed, err := RobotsAllowed(ctx, targetURL, ScraperUserAgent, robotsClientFrom(client))
	if err != nil {
		logger.Warn().Err(err).Str("url", targetURL).Msg("scraper: robots.txt check failed, proceeding as allowed")
	} else if !allowed {
		return nil, fmt.Errorf("scraping disallowed by robots.txt for %s", targetURL)
	}
	return loadHTMLDocument(ctx, client, targetURL, true)
}

// loadHTMLDocument uses the caller's redirect and robots policy. Strict callers
// reject oversized pages. Legacy description extraction parses the capped prefix.
func loadHTMLDocument(ctx context.Context, client *http.Client, targetURL string, rejectOversize bool) (*goquery.Document, error) {
	resp, err := fetchWithRetry(ctx, client, targetURL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var body io.Reader = io.LimitReader(resp.Body, maxHTMLBodyBytes)
	if rejectOversize {
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxHTMLBodyBytes+1))
		if err != nil {
			return nil, fmt.Errorf("read detail page: %w", err)
		}
		if len(data) > maxHTMLBodyBytes {
			return nil, fmt.Errorf("detail page exceeds the body limit")
		}
		body = bytes.NewReader(data)
	}
	doc, err := goquery.NewDocumentFromReader(body)
	if err != nil {
		return nil, err
	}
	// Some injected transports omit Response.Request. The requested URL is
	// still a usable base in that case when no redirect took place.
	if resp.Request != nil {
		doc.Url = resp.Request.URL
	}
	if doc.Url == nil {
		doc.Url, err = url.Parse(targetURL)
		if err != nil {
			return nil, fmt.Errorf("parse page URL: %w", err)
		}
	}
	return doc, nil
}

type linkedEventRecord struct {
	URL            json.RawMessage `json:"url"`
	AttendanceMode json.RawMessage `json:"eventAttendanceMode"`
	Location       json.RawMessage `json:"location"`
}

func readLinkedEventRecords(doc *goquery.Document) ([]linkedEventRecord, error) {
	rawEvents, err := extractFromDocument(doc)
	if err != nil {
		return nil, err
	}
	records := make([]linkedEventRecord, 0, len(rawEvents))
	for _, raw := range rawEvents {
		var record linkedEventRecord
		if json.Unmarshal(raw, &record) == nil {
			records = append(records, record)
		}
	}
	return records, nil
}

func extractLinkedVenue(doc *goquery.Document, cfg LinkedVenueConfig, pattern *regexp.Regexp) (*events.PlaceInput, error) {
	name := strings.TrimSpace(doc.Find(cfg.Name).First().Text())
	address := strings.TrimSpace(doc.Find(cfg.Address).First().Text())
	if name == "" {
		return nil, fmt.Errorf("linked venue has no name")
	}
	if address == "" {
		if cfg.inline() {
			return nil, fmt.Errorf("inline venue has no address")
		}
		return nil, nil
	}
	parts := pattern.FindStringSubmatch(address)
	if parts == nil {
		return nil, fmt.Errorf("linked venue address does not match the configured pattern")
	}
	get := func(field string) string {
		if i := pattern.SubexpIndex(field); i >= 0 {
			return strings.TrimSpace(parts[i])
		}
		return ""
	}
	place := &events.PlaceInput{
		Name: name, StreetAddress: get("street_address"),
		AddressLocality: get("address_locality"), AddressRegion: get("address_region"),
		PostalCode: get("postal_code"), AddressCountry: get("address_country"),
	}
	if place.StreetAddress == "" {
		return nil, fmt.Errorf("linked venue has no street address")
	}
	if place.AddressCountry == "" {
		place.AddressCountry = cfg.AddressCountry
	}
	return place, nil
}
