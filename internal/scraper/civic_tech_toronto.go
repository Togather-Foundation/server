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
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/rs/zerolog"
	"gopkg.in/yaml.v3"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/ical"
)

const (
	civicTorontoIndex         = "https://civictech.ca/events/"
	civicTorontoArchive       = "https://raw.githubusercontent.com/CivicTechTO/archives/main"
	civicTorontoGuildCalendar = "https://guild.host/civic-tech-toronto/calendar"
	civicTorontoGuildIndex    = "https://guild.host/civic-tech-toronto/events"
	civicTorontoTimeZone      = "America/Toronto"
	// The organizer's list-meetups.md template renders up to three upcoming cards.
	civicTorontoIndexCardLimit = 3
)

var (
	civicTorontoMeetupPath = regexp.MustCompile(`^/events/([1-9][0-9]*)/?$`)
	civicTorontoAddressEnd = regexp.MustCompile(`(?i)^(ON|Ontario)(?:\s+([A-Z][0-9][A-Z]\s?[0-9][A-Z][0-9]))?$`)
)

type civicTorontoRecord struct {
	Number   string `yaml:"number"`
	Date     string `yaml:"date"`
	Topic    string `yaml:"topic"`
	Title    string `yaml:"title"`
	Venue    string `yaml:"venue"`
	EventURL string `yaml:"eventUrl"`
}

type civicTorontoGuildDetails struct {
	attendanceMode string
	venueGated     bool
	virtual        *events.VirtualLocationInput
}

func (s *Scraper) scrapeCivicTechToronto(ctx context.Context, source SourceConfig, opts ScrapeOptions) (ScrapeResult, error) {
	result := ScrapeResult{SourceName: source.Name, SourceURL: source.URL, Tier: source.Tier, DryRun: opts.DryRun}
	return s.runWithTracking(ctx, &result, func(ctx context.Context) (int, []events.EventInput, []string, error) {
		if source.RequestTimeoutSeconds > 0 {
			opts.RequestTimeout = time.Duration(source.RequestTimeoutSeconds) * time.Second
		}
		opts.TLSFingerprint = source.TLSFingerprint
		now := time.Now()
		rows, warnings, err := extractCivicTechToronto(ctx, opts.HTTPClient(fetchTimeout), source, now)
		if err != nil {
			return 0, nil, warnings, err
		}
		found := len(rows)
		if opts.Limit > 0 {
			rows = rows[:min(len(rows), opts.Limit)]
		}
		return found, rows, warnings, nil
	}, source), nil
}

func extractCivicTechToronto(ctx context.Context, client *http.Client, source SourceConfig, now time.Time) ([]events.EventInput, []string, error) {
	if source.URL != civicTorontoIndex {
		return nil, nil, fmt.Errorf("expected Civic Tech Toronto index %s", civicTorontoIndex)
	}
	loc, err := time.LoadLocation(civicTorontoTimeZone)
	if err != nil {
		return nil, nil, fmt.Errorf("load Civic Tech Toronto timezone: %w", err)
	}

	client = safeClient(client, blockRedirects)
	indexURL, err := url.Parse(source.URL)
	if err != nil {
		return nil, nil, fmt.Errorf("parse Civic Tech Toronto index URL: %w", err)
	}
	index, err := fetchCivicTorontoPage(ctx, client, source.URL)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch Civic Tech Toronto meetup index: %w", err)
	}
	ids, err := civicTorontoUpcomingIDs(index, indexURL)
	if err != nil || len(ids) == 0 {
		return nil, nil, err
	}
	calendarBody, err := fetchCivicTorontoBody(ctx, client, civicTorontoGuildCalendar)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch Civic Tech Toronto Guild calendar: %w", err)
	}
	calendar, err := ical.Parse(calendarBody)
	if err != nil {
		return nil, nil, fmt.Errorf("parse Civic Tech Toronto Guild calendar: %w", err)
	}

	byGuildURL := make(map[string][]ical.ParsedEvent, len(calendar.Events))
	for _, event := range calendar.Events {
		byGuildURL[event.URL] = append(byGuildURL[event.URL], event)
	}
	warnings := calendar.Warnings
	if len(ids) == civicTorontoIndexCardLimit {
		warnings = append(warnings, "Civic Tech Toronto's upcoming index shows at most three records; Guild may list later meetups")
	}
	var firstError error
	claimedRegistration := map[string]string{}
	var rows []events.EventInput
	failed := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, warnings, err
		}
		row, err := civicTorontoEvent(ctx, client, source, indexURL.ResolveReference(&url.URL{Path: "/events/" + id + "/"}).String(), id, byGuildURL, loc, now)
		if err != nil {
			if firstError == nil {
				firstError = fmt.Errorf("meetup #%s: %w", id, err)
			}
			failed++
			warnings = append(warnings, fmt.Sprintf("Civic Tech Toronto meetup #%s: %s", id, err))
			continue
		}
		if row != nil {
			registration := row.Offers.URL
			if linkedID := claimedRegistration[registration]; linkedID != "" {
				warnings = append(warnings, fmt.Sprintf("Civic Tech Toronto meetup #%s uses the same Guild event URL as #%s", id, linkedID))
				continue
			}
			claimedRegistration[registration] = id
			rows = append(rows, *row)
		}
	}
	if failed == len(ids) {
		return nil, warnings, fmt.Errorf("no upcoming Civic Tech Toronto meetup could be mapped: %w", firstError)
	}
	return rows, warnings, ctx.Err()
}

func civicTorontoUpcomingIDs(index *goquery.Document, indexURL *url.URL) ([]string, error) {
	var heading bool
	index.Find("h2").Each(func(_ int, h *goquery.Selection) {
		heading = heading || strings.TrimSpace(h.Text()) == "Upcoming Meetups"
	})
	if !heading {
		return nil, fmt.Errorf("missing Upcoming Meetups section in Civic Tech Toronto index")
	}
	grid := index.Find("#meetupsGrid")
	if grid.Length() == 0 {
		if index.Find(`a[href="`+civicTorontoGuildIndex+`"]`).Length() == 0 {
			return nil, fmt.Errorf("missing upcoming cards and Guild listing link in Civic Tech Toronto index")
		}
		return nil, nil
	}
	seen := map[string]bool{}
	var ids []string
	grid.Find("a[href]").Each(func(_ int, a *goquery.Selection) {
		href, _ := a.Attr("href")
		link, err := indexURL.Parse(href)
		if err != nil || link.Scheme != indexURL.Scheme || link.Host != indexURL.Host || link.User != nil {
			return
		}
		match := civicTorontoMeetupPath.FindStringSubmatch(link.Path)
		if len(match) == 0 || seen[match[1]] {
			return
		}
		seen[match[1]] = true
		ids = append(ids, match[1])
	})
	if len(ids) == 0 {
		return nil, fmt.Errorf("no numbered records in Civic Tech Toronto upcoming meetup cards")
	}
	return ids, nil
}

func civicTorontoEvent(ctx context.Context, client *http.Client, source SourceConfig, recordURL, id string, byGuildURL map[string][]ical.ParsedEvent, loc *time.Location, now time.Time) (*events.EventInput, error) {
	var record civicTorontoRecord
	if err := fetchCivicTorontoArchive(ctx, client, "_meetups", id, &record); err != nil {
		return nil, fmt.Errorf("read organizer record: %w", err)
	}
	if record.Number != id {
		return nil, fmt.Errorf("organizer record number is %q", record.Number)
	}
	date, err := time.ParseInLocation(time.DateOnly, record.Date, loc)
	if err != nil {
		return nil, fmt.Errorf("invalid organizer date: %w", err)
	}
	if !date.AddDate(0, 0, 1).After(now) {
		return nil, nil
	}
	if !isDirectCivicTorontoGuildURL(record.EventURL) {
		return nil, fmt.Errorf("organizer record has no direct Guild event URL")
	}
	matches := byGuildURL[record.EventURL]
	if len(matches) != 1 {
		return nil, fmt.Errorf("expected one Guild calendar event for %s, found %d", record.EventURL, len(matches))
	}
	match := matches[0]
	if match.Status == "CANCELLED" {
		return nil, nil
	}
	start := match.Start.In(loc)
	if match.AllDay || start.Format(time.DateOnly) != record.Date {
		return nil, fmt.Errorf("missing timed start in Guild calendar for organizer date %s", record.Date)
	}
	name := strings.TrimSpace(record.Topic)
	if name == "" {
		name = strings.TrimSpace(record.Title)
	}
	if name == "" {
		return nil, fmt.Errorf("organizer record has no event title")
	}

	details, err := fetchCivicTorontoGuildDetails(ctx, client, record.EventURL)
	if err != nil {
		return nil, err
	}
	place, err := civicTorontoVenue(ctx, client, record.Venue)
	if err != nil {
		return nil, err
	}
	if details.attendanceMode == events.AttendanceModeOnline && place != nil {
		return nil, fmt.Errorf("attendance mode conflicts with the organizer venue: Guild reports online-only")
	}
	if place == nil && details.attendanceMode != events.AttendanceModeOnline && !details.venueGated {
		return nil, fmt.Errorf("no public venue or explicit registration-gated venue")
	}
	if details.attendanceMode == events.AttendanceModeOnline && details.virtual == nil {
		return nil, fmt.Errorf("online-only meetup has no public attendance URL")
	}
	license := source.License
	if license == "" {
		license = events.LicenseCC0
	}
	// The archive licence is CC BY-NC-SA. Carry the schedule facts and links.
	event := &events.EventInput{
		Name:                   name,
		StartDate:              start.Format(time.RFC3339),
		URL:                    recordURL,
		Location:               place,
		VirtualLocation:        details.virtual,
		AttendanceMode:         details.attendanceMode,
		EventDomain:            source.Domain,
		License:                license,
		AttributionText:        source.AttributionText,
		AttributionURL:         source.AttributionURL,
		Organizer:              &events.OrganizationInput{Name: "Civic Tech Toronto", URL: "https://civictech.ca/"},
		Offers:                 &events.OfferInput{URL: record.EventURL},
		SuppressReviewWarnings: source.SuppressReviewWarnings,
		Source: &events.SourceInput{
			URL:             source.URL,
			EventID:         id,
			Name:            source.Name,
			License:         license,
			AttributionText: source.AttributionText,
			AttributionURL:  source.AttributionURL,
		},
	}
	end := match.End
	if end.IsZero() && match.Duration > 0 {
		end = start.Add(match.Duration)
	}
	if !end.IsZero() {
		if end.Before(start) {
			return nil, fmt.Errorf("end precedes start in Guild calendar")
		}
		event.EndDate = end.In(loc).Format(time.RFC3339)
	}
	if place == nil && details.venueGated && details.attendanceMode != events.AttendanceModeOnline {
		event.VenueDisclosure = events.VenueDisclosureRegistrationRequired
		event.PublicLocality = &events.PublicLocality{AddressLocality: "Toronto", AddressRegion: "ON", AddressCountry: "CA"}
	}
	return event, nil
}

func isDirectCivicTorontoGuildURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host != "guild.host" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	slug, ok := strings.CutPrefix(strings.TrimSuffix(u.Path, "/"), "/events/")
	return ok && slug != "" && !strings.Contains(slug, "/")
}

func fetchCivicTorontoGuildDetails(ctx context.Context, client *http.Client, guildURL string) (civicTorontoGuildDetails, error) {
	details := civicTorontoGuildDetails{}
	doc, err := fetchCivicTorontoPage(ctx, client, guildURL)
	if err != nil {
		return details, fmt.Errorf("fetch Guild event: %w", err)
	}
	var virtualGated bool
	doc.Find("p").Each(func(_ int, p *goquery.Selection) {
		switch strings.TrimSpace(p.Text()) {
		case "Address available to attendees":
			details.venueGated = true
		case "Link available to attendees":
			virtualGated = true
		}
	})
	structured, err := extractFromDocument(doc)
	if err != nil {
		return details, fmt.Errorf("parse Guild event: %w", err)
	}
	for _, raw := range structured {
		var record struct {
			URL            string          `json:"url"`
			AttendanceMode string          `json:"eventAttendanceMode"`
			Location       json.RawMessage `json:"location"`
		}
		if json.Unmarshal(raw, &record) != nil || record.URL != guildURL {
			continue
		}
		switch record.AttendanceMode {
		case events.AttendanceModeOffline, events.AttendanceModeMixed, events.AttendanceModeOnline:
			details.attendanceMode = record.AttendanceMode
		default:
			return details, fmt.Errorf("missing recognized attendance mode on Guild event page")
		}
		if !virtualGated && details.attendanceMode != events.AttendanceModeOffline {
			details.virtual = virtualLocationFromGuild(record.Location, guildURL)
		}
		return details, nil
	}
	return details, fmt.Errorf("no matching public event metadata on Guild event page")
}

func virtualLocationFromGuild(data json.RawMessage, registrationURL string) *events.VirtualLocationInput {
	var locations []events.VirtualLocationInput
	if err := json.Unmarshal(data, &locations); err != nil {
		var location events.VirtualLocationInput
		if json.Unmarshal(data, &location) != nil {
			return nil
		}
		locations = append(locations, location)
	}
	for _, location := range locations {
		if location.Type != "VirtualLocation" || location.URL == registrationURL {
			continue
		}
		u, err := url.Parse(location.URL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			continue
		}
		if strings.EqualFold(u.Hostname(), "guild.host") && strings.HasPrefix(u.Path, "/events/") {
			continue
		}
		return &location
	}
	return nil
}

func civicTorontoVenue(ctx context.Context, client *http.Client, reference string) (*events.PlaceInput, error) {
	if reference == "" {
		return nil, nil
	}
	if !strings.HasPrefix(reference, "[[") || !strings.HasSuffix(reference, "]]") {
		return nil, fmt.Errorf("organizer venue is not a structured archive reference")
	}
	name, _, _ := strings.Cut(reference[2:len(reference)-2], "|")
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, `/\`) {
		return nil, fmt.Errorf("invalid organizer venue reference")
	}
	var venue struct {
		Title   string `yaml:"title"`
		Address string `yaml:"address"`
	}
	if err := fetchCivicTorontoArchive(ctx, client, "_venues", name, &venue); err != nil {
		return nil, fmt.Errorf("read organizer venue: %w", err)
	}
	if strings.TrimSpace(venue.Address) == "" {
		return nil, nil
	}
	parts := strings.Split(venue.Address, ",")
	if len(parts) > 3 && strings.EqualFold(strings.TrimSpace(parts[len(parts)-1]), "Canada") {
		parts = parts[:len(parts)-1]
	}
	if len(parts) < 3 {
		return nil, fmt.Errorf("organizer venue lacks a complete street address")
	}
	street := strings.TrimSpace(strings.Join(parts[:len(parts)-2], ","))
	city := strings.TrimSpace(parts[len(parts)-2])
	regionPostal := civicTorontoAddressEnd.FindStringSubmatch(strings.TrimSpace(parts[len(parts)-1]))
	if street == "" || city == "" || len(regionPostal) == 0 {
		return nil, fmt.Errorf("organizer venue lacks a complete Ontario street address")
	}
	if title := strings.TrimSpace(venue.Title); title != "" {
		name = title
	}
	return &events.PlaceInput{
		Name: name, StreetAddress: street, AddressLocality: city, AddressRegion: "ON",
		PostalCode: strings.ToUpper(regionPostal[2]), AddressCountry: "CA",
	}, nil
}

func fetchCivicTorontoArchive(ctx context.Context, client *http.Client, directory, name string, dest any) error {
	archiveURL := civicTorontoArchive + "/" + directory + "/" + url.PathEscape(name) + ".md"
	body, err := fetchCivicTorontoBody(ctx, client, archiveURL)
	if err != nil {
		return err
	}
	body = bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n"))
	frontmatter, ok := bytes.CutPrefix(body, []byte("---\n"))
	if !ok {
		return fmt.Errorf("archive record has no YAML frontmatter")
	}
	frontmatter, _, ok = bytes.Cut(frontmatter, []byte("\n---\n"))
	if !ok {
		return fmt.Errorf("archive record has unterminated YAML frontmatter")
	}
	if err := yaml.Unmarshal(frontmatter, dest); err != nil {
		return fmt.Errorf("parse archive record: %w", err)
	}
	return nil
}

func fetchCivicTorontoPage(ctx context.Context, client *http.Client, pageURL string) (*goquery.Document, error) {
	body, err := fetchCivicTorontoBody(ctx, client, pageURL)
	if err != nil {
		return nil, err
	}
	return goquery.NewDocumentFromReader(bytes.NewReader(body))
}

func fetchCivicTorontoBody(ctx context.Context, client *http.Client, rawURL string) ([]byte, error) {
	allowed, err := RobotsAllowed(ctx, rawURL, ScraperUserAgent, robotsClientFrom(client))
	if err != nil {
		zerolog.Ctx(ctx).Warn().Err(err).Str("url", rawURL).Msg("scraper: robots.txt check failed, proceeding as allowed")
	} else if !allowed {
		return nil, fmt.Errorf("scraping disallowed by robots.txt for %s", rawURL)
	}
	resp, err := fetchWithRetry(ctx, client, rawURL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, defaultICSMaxBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rawURL, err)
	}
	if int64(len(body)) > defaultICSMaxBodyBytes {
		return nil, fmt.Errorf("response from %s exceeds the body limit", rawURL)
	}
	return body, nil
}
