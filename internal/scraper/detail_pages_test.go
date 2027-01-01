package scraper

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

type detailFixtureTransport struct{ calls []string }

func (t *detailFixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.calls = append(t.calls, req.URL.String())
	body := `<html><body><article><h1>TORRE</h1><p class="date">December 17, 2026 / stale 2pm</p><p class="time">7pm</p></article></body></html>`
	if req.URL.Path == "/robots.txt" {
		body = "User-agent: *\nAllow: /\n"
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), Request: req}, nil
}
func TestDetailPagesUsesPublishedDateAndTime(t *testing.T) {
	transport := &detailFixtureTransport{}
	source := SourceConfig{URL: "https://venue.example/events", Timezone: "America/Toronto", Selectors: SelectorConfig{URL: "a", DetailPages: &DetailPagesConfig{MaxPages: 1, Selectors: &SelectorConfig{EventList: "article", Name: "h1", ExplicitDate: &ExplicitDateConfig{Date: DateFieldSelector{Selector: ".date", Pattern: `(December \d+, \d{4})`}, StartTime: DateFieldSelector{Selector: ".time"}}}}}}
	listing := []RawEvent{{Name: "TORRE", URL: "https://venue.example/event/torre", StartDate: "2026-12-17T14:00:00-05:00"}, {Name: "Other", URL: "https://venue.example/event/other"}, {Name: "Outside", URL: "https://other.example/event"}}
	result, warnings, err := fetchDetailDates(context.Background(), source, listing, ScrapeOptions{Transport: transport, RateLimitMs: 1}, zerolog.Nop(), time.Now())
	require.NoError(t, err)
	require.Len(t, result, 1)
	require.Len(t, warnings, 1)
	event, err := NormalizeRawEvent(result[0], source, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Equal(t, "2026-12-17T19:00:00-05:00", event.StartDate)
	require.Empty(t, event.EndDate)
	require.Equal(t, listing[0].URL, event.URL)
	require.Equal(t, source.URL, event.Source.URL)
	for _, called := range transport.calls {
		require.NotContains(t, called, "other.example")
	}
}
func TestDetailPagesRejectCrossOriginRedirect(t *testing.T) {
	// The transport checks every request, including redirect hops.
	origin, _ := url.Parse("https://venue.example")
	guard := sameOriginTransport{origin: origin, base: &detailFixtureTransport{}}
	req, _ := http.NewRequest("GET", "https://other.example/event", nil)
	_, err := guard.RoundTrip(req)
	require.Error(t, err)
}

func TestDetailPagesMissingShowTimeDoesNotUseMidnight(t *testing.T) {
	v := &ExplicitDateValues{Date: "December 17, 2026", StartTimeRequired: true}
	start, _, _ := normalizeExplicitDate(v, "America/Toronto", time.Now())
	require.Empty(t, start)
}

func TestDetailPagesCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	transport := &detailFixtureTransport{}
	source := SourceConfig{URL: "https://venue.example/events", Selectors: SelectorConfig{DetailPages: &DetailPagesConfig{MaxPages: 1}}}
	result, _, err := fetchDetailDates(ctx, source, []RawEvent{{URL: "https://venue.example/event"}}, ScrapeOptions{Transport: transport}, zerolog.Nop(), time.Now())
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, result)
	require.Empty(t, transport.calls)
}

func TestDetailListingAnchorIsEventContainer(t *testing.T) {
	html := `<html><body><a class="event" href="/event/torre"><span class="title">TORRE</span></a></body></html>`
	cfg := SourceConfig{URL: "https://venue.example/events", Selectors: SelectorConfig{EventList: "a.event", Name: ".title", URL: "a.event"}}
	extractor := newTestExtractor()
	extractor.transport = explicitFixtureTransport(html)
	tier1, _, err := extractor.ScrapeWithSelectors(context.Background(), cfg)
	require.NoError(t, err)
	tier2, _, err := extractEventsFromHTML(html, cfg, cfg.URL)
	require.NoError(t, err)
	for _, got := range [][]RawEvent{tier1, tier2} {
		require.Len(t, got, 1)
		require.Equal(t, "https://venue.example/event/torre", got[0].URL)
	}
}

type linkedDetailFixture map[string]string

func (fixture linkedDetailFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	body, ok := fixture[req.URL.String()]
	if req.URL.Path == "/robots.txt" {
		body, ok = "User-agent: *\nAllow: /\n", true
	}
	if !ok {
		return nil, fmt.Errorf("unexpected fetch %s", req.URL)
	}
	contentType := "text/html"
	if strings.HasPrefix(body, "BEGIN:VCALENDAR") {
		contentType = "text/calendar"
	}
	return &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}},
		Body: io.NopCloser(strings.NewReader(body)), Request: req,
	}, nil
}

func TestDetailPagesLoadsLinkedVenueAndPreservesPrimaryIdentity(t *testing.T) {
	t.Parallel()
	const (
		feed         = "https://publisher.example/calendar"
		eventURL     = "https://publisher.example/meetings/96/"
		registration = "https://registration.example/book/96?ticket=public#register"
	)
	source := SourceConfig{
		URL: feed, Timezone: "America/Toronto", Tier: 1,
		Selectors: SelectorConfig{
			URL: "a",
			DetailPages: &DetailPagesConfig{
				MaxPages: 1, EventIDPattern: `/meetings/([0-9]+)/$`,
				Organizer: &DetailOrganizerConfig{Name: "Public organizer", URL: "https://publisher.example/"},
				Selectors: &SelectorConfig{
					EventList: "article", Name: "h1", RegistrationURL: ".rsvp",
					ExplicitDate: &ExplicitDateConfig{Date: DateFieldSelector{Selector: "time::datetime"}},
				},
				Venue: &LinkedVenueConfig{
					Link: ".venue", Name: "h1", Address: ".address", AddressCountry: "CA",
					AddressPattern: `^(?P<street_address>[^,]+), (?P<address_locality>[^,]+), (?P<address_region>[A-Z]{2}) (?P<postal_code>.*)$`,
				},
			},
		},
	}
	transport := linkedDetailFixture{
		eventURL:                                `<article><h1>December meetup</h1><time datetime="2026-12-18"></time><a class="rsvp" href="` + registration + `">Register</a><a class="venue" href="/places/main">Public hall</a></article>`,
		"https://publisher.example/places/main": `<article><h1>Public Hall</h1><p class="address">55 Example St, Toronto, ON A1A 1A1</p></article>`,
	}
	rows, warnings, err := fetchDetailDates(context.Background(), source, []RawEvent{{URL: eventURL, Name: "December meetup"}}, ScrapeOptions{Transport: transport, RateLimitMs: 1}, zerolog.Nop(), time.Now())
	require.NoError(t, err)
	require.Empty(t, warnings)
	require.Len(t, rows, 1)
	got, err := NormalizeRawEvent(rows[0], source, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Equal(t, feed, got.Source.URL)
	require.Equal(t, "96", got.Source.EventID)
	require.Equal(t, eventURL, got.URL)
	require.NotNil(t, got.Offers)
	require.Equal(t, registration, got.Offers.URL)
	require.NotNil(t, got.Organizer)
	require.Equal(t, "Public organizer", got.Organizer.Name)
	require.Equal(t, "https://publisher.example/", got.Organizer.URL)
	require.Nil(t, got.VirtualLocation)
	require.True(t, got.AllDay)
	require.NotNil(t, got.Location)
	require.Equal(t, "Public Hall", got.Location.Name)
	require.Equal(t, "55 Example St", got.Location.StreetAddress)
	require.Equal(t, "Toronto", got.Location.AddressLocality)
	require.Equal(t, "ON", got.Location.AddressRegion)
	require.Equal(t, "A1A 1A1", got.Location.PostalCode)
	require.Equal(t, "CA", got.Location.AddressCountry)
}

type countingDetailFixture struct {
	pages     linkedDetailFixture
	calls     map[string]int
	redirects map[string]string
}

func (f countingDetailFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	f.calls[req.URL.String()]++
	if target := f.redirects[req.URL.String()]; target != "" {
		return &http.Response{
			StatusCode: http.StatusMovedPermanently, Header: http.Header{"Location": {target}},
			Body: http.NoBody, Request: req,
		}, nil
	}
	return f.pages.RoundTrip(req)
}

func TestDetailPagesInlineVenuePreservesListingFields(t *testing.T) {
	const (
		feed      = "https://theatre.example/shows"
		home      = feed + "/home"
		away      = feed + "/away"
		missing   = feed + "/missing"
		malformed = feed + "/malformed"
	)
	source := SourceConfig{Name: "Fixture theatre", URL: feed, Timezone: "America/Toronto", Tier: 1,
		Selectors: SelectorConfig{EventList: "article", Name: "h1", URL: "a", DetailPages: &DetailPagesConfig{
			MaxPages: 4,
			Venue: &LinkedVenueConfig{Name: ".venue", Address: ".address", AddressCountry: "CA",
				AddressPattern: `^(?P<street_address>[0-9]+ [^,]+), (?P<address_locality>[^,]+), (?P<address_region>[A-Z]{2}) (?P<postal_code>.*)$`},
		}},
	}
	require.NoError(t, ValidateConfig(source))
	fixture := countingDetailFixture{calls: make(map[string]int), pages: linkedDetailFixture{
		home:      `<h2 class="venue">Main Theatre</h2><p class="address">345 Carlaw Ave, Toronto, ON M4M 2T1</p>`,
		away:      `<h2 class="venue">Partner Theatre</h2><p class="address">26 Berkeley St, Toronto, ON M5A 2W3</p>`,
		missing:   `<h2 class="venue">Missing address</h2>`,
		malformed: `<h2 class="venue">Malformed address</h2><p class="address">Toronto</p>`,
	}}
	listings := []RawEvent{
		{URL: home, Name: "House show", StartDate: "2026-12-18", EndDate: "2026-12-20", SourceEventID: "home"},
		{URL: home, Name: "Another house performance", StartDate: "2026-12-21", RegistrationURL: "https://theatre.example/tickets", SourceEventID: "home-repeat"},
		{URL: away, Name: "Co-production", StartDate: "2026-12-22", SourceEventID: "away"},
		{URL: missing, Name: "Missing", StartDate: "2026-12-22"},
		{URL: malformed, Name: "Malformed", StartDate: "2026-12-22"},
	}
	rows, warnings, err := fetchDetailDates(context.Background(), source, listings, ScrapeOptions{Transport: fixture, RateLimitMs: 1}, zerolog.Nop(), time.Now())
	require.NoError(t, err)
	require.Len(t, rows, 3)
	require.Len(t, warnings, 1)
	require.Contains(t, warnings[0], "detail_pages_incomplete: 2 listing(s)")
	for i, want := range listings[:3] {
		place := rows[i].Place
		require.NotNil(t, place)
		require.Equal(t, "Toronto", place.AddressLocality)
		require.Equal(t, "ON", place.AddressRegion)
		require.Equal(t, "CA", place.AddressCountry)
		rows[i].Place = nil
		require.Equal(t, want, rows[i])
		if want.URL == home {
			require.Equal(t, "Main Theatre", place.Name)
			require.Equal(t, "345 Carlaw Ave", place.StreetAddress)
			require.Equal(t, "M4M 2T1", place.PostalCode)
		} else {
			require.Equal(t, "Partner Theatre", place.Name)
			require.Equal(t, "26 Berkeley St", place.StreetAddress)
			require.Equal(t, "M5A 2W3", place.PostalCode)
		}
	}
	for _, page := range []string{home, away, missing, malformed} {
		require.Equal(t, 1, fixture.calls[page], page)
	}
}

func TestDetailPagesInlineVenueWithDetailDates(t *testing.T) {
	const (
		feed        = "https://theatre.example/calendar"
		eventURL    = "https://theatre.example/shows/main"
		missingDate = "https://theatre.example/shows/no-date"
	)
	source := SourceConfig{URL: feed, Timezone: "America/Toronto", Tier: 1,
		Selectors: SelectorConfig{URL: "a", DetailPages: &DetailPagesConfig{
			MaxPages: 2, EventIDPattern: `/shows/([^/]+)$`,
			Selectors: &SelectorConfig{EventList: "article", Name: "h1",
				ExplicitDate: &ExplicitDateConfig{Date: DateFieldSelector{Selector: "time::datetime"}}},
			Venue: &LinkedVenueConfig{Name: ".venue", Address: ".address", AddressPattern: `^(?P<street_address>.+)$`},
		}},
	}
	const venue = `<aside><h2 class="venue">Main Theatre</h2><p class="address">345 Carlaw Ave</p></aside>`
	fixture := countingDetailFixture{calls: make(map[string]int), pages: linkedDetailFixture{
		eventURL:    `<article><h1>Show</h1><time datetime="2026-12-18"></time></article>` + venue,
		missingDate: `<article><h1>Second Show</h1></article>` + venue,
	}}
	listings := []RawEvent{
		{URL: eventURL, Name: "Show", StartDate: "2026-12-16"},
		{URL: missingDate, Name: "Second Show", StartDate: "2026-12-16"},
	}
	rows, warnings, err := fetchDetailDates(context.Background(), source, listings, ScrapeOptions{Transport: fixture, RateLimitMs: 1}, zerolog.Nop(), time.Now())
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Len(t, warnings, 1)
	require.Contains(t, warnings[0], "detail_pages_incomplete: 1 listing(s)")
	event, err := NormalizeRawEvent(rows[0], source, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Equal(t, "2026-12-18T00:00:00-05:00", event.StartDate)
	require.Equal(t, "main", event.Source.EventID)
	require.Equal(t, feed, event.Source.URL)
	require.Equal(t, eventURL, event.URL)
	require.NotNil(t, event.Location)
	require.Equal(t, "345 Carlaw Ave", event.Location.StreetAddress)
	require.Equal(t, 1, fixture.calls[eventURL])
}

func TestDetailPagesInlineVenueCanonicalFetchOrigin(t *testing.T) {
	const (
		feed        = "https://theatre.example/shows"
		canonical   = "https://www.theatre.example"
		eventURL    = feed + "/main"
		redirectURL = feed + "/moved"
		foreign     = "https://other.example/venue"
	)
	source := SourceConfig{Name: "Fixture theatre", URL: feed, Tier: 2,
		Selectors: SelectorConfig{EventList: "article", Name: "h1", URL: "a", DetailPages: &DetailPagesConfig{
			MaxPages: 2, FetchOrigin: canonical,
			Venue: &LinkedVenueConfig{Name: ".venue", Address: ".address", AddressPattern: `^(?P<street_address>.+)$`},
		}},
	}
	require.NoError(t, ValidateConfig(source))
	fixture := countingDetailFixture{calls: make(map[string]int), pages: linkedDetailFixture{
		canonical + "/shows/main": `<h2 class="venue">Main Theatre</h2><p class="address">345 Carlaw Ave</p>`,
	}, redirects: map[string]string{canonical + "/shows/moved": foreign}}
	listings := []RawEvent{
		{URL: eventURL, Name: "Show", StartDate: "2026-12-18", SourceEventID: "legacy-id"},
		{URL: redirectURL, Name: "Second Show", StartDate: "2026-12-19"},
	}
	rows, warnings, err := fetchDetailDates(context.Background(), source, listings, ScrapeOptions{Transport: fixture, RateLimitMs: 1, RequestTimeout: 100 * time.Millisecond}, zerolog.Nop(), time.Now())
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Len(t, warnings, 1)
	require.Contains(t, warnings[0], "detail_pages_incomplete: 1 listing(s)")
	require.Equal(t, eventURL, rows[0].URL)
	require.Equal(t, "legacy-id", rows[0].SourceEventID)
	require.Equal(t, "2026-12-18", rows[0].StartDate)
	require.NotNil(t, rows[0].Place)
	require.Equal(t, "345 Carlaw Ave", rows[0].Place.StreetAddress)
	require.Zero(t, fixture.calls[eventURL])
	require.Equal(t, 1, fixture.calls[canonical+"/shows/main"])
	require.Positive(t, fixture.calls[canonical+"/shows/moved"])
	require.Zero(t, fixture.calls[foreign])

	for _, invalid := range []string{"https://other.example", "https://www.theatre.example/", "https://www.theatre.example:444", "http://www.theatre.example", "https://name@www.theatre.example", "https://www.theatre.example?#"} {
		source.Selectors.DetailPages.FetchOrigin = invalid
		require.ErrorContains(t, ValidateConfig(source), "detail_pages.fetch_origin", invalid)
	}
}

// A page can publish several sessions within the same event, including rows
// without a published time. Recovery must scope each date and time to its row.
func TestDetailPagesRecoverBrowserOccurrences(t *testing.T) {
	t.Parallel()
	const (
		feed   = "https://venue.example/events"
		target = "https://venue.example/event/printmaking"
		good   = "https://venue.example/event/painting"
		shared = "https://venue.example/events/shared"
		capped = "https://venue.example/event/capped"
	)
	source := SourceConfig{
		Name: "gallery", URL: feed, Tier: 2, Timezone: "America/Toronto",
		Selectors: SelectorConfig{DetailPages: &DetailPagesConfig{
			RecoverMissingDates: true, RenderBrowser: true, OccurrenceList: "h3.session", MaxPages: 1,
			Selectors: &SelectorConfig{
				EventList: "article.event", Name: "h1",
				ExplicitDate: &ExplicitDateConfig{
					Date:      DateFieldSelector{Selector: "time::datetime", Pattern: `^(\d{4}-\d{2}-\d{2})T`},
					StartTime: DateFieldSelector{Selector: "h3.session", Pattern: `@ (\d{1,2}:\d{2} [ap]m)`},
					EndTime:   DateFieldSelector{Selector: "h3.session", Pattern: `- (\d{1,2}:\d{2} [ap]m)`},
				},
			},
		}},
	}
	listings := []RawEvent{
		{Name: "Painting", URL: good, Description: "Listing description", StartDate: "First Mondays"},
		{Name: "Painting", URL: good, StartDate: "2027-02-02T11:00:00-05:00"},
		{Name: "Printmaking Together", URL: target, SourceEventID: "publisher/printmaking", StartDate: "Dates vary"},
		{Name: "Printmaking Together", URL: target, SourceEventID: "publisher/printmaking", StartDate: "Several Wednesdays"},
		{Name: "Another event", URL: shared, StartDate: "Dates vary"},
		{Name: "Shared-page event", URL: shared, StartDate: "2027-02-03T11:00:00-05:00"},
		{Name: "Capped", URL: capped},
	}
	rendered := []string{}
	render := func(_ context.Context, _ SourceConfig, target string, origin *url.URL) (*goquery.Document, error) {
		require.Equal(t, "https://venue.example/events", origin.String())
		rendered = append(rendered, target)
		return goquery.NewDocumentFromReader(strings.NewReader(`<article class="event">
		  <h1>Detail headline</h1>
		  <h3 class="session"><time datetime="2027-02-03T12:00:00Z">Wednesday, February 3rd</time> @ 6:00 pm - 9:00 pm</h3>
		  <h3 class="session"><time datetime="2027-02-04T12:00:00Z">Thursday, February 4th</time> @ Time TBD</h3>
		  <h3 class="session"><time datetime="2027-07-08T12:00:00Z">Thursday, July 8th</time> @ 2:30 pm - 4:00 pm</h3>
		</article><aside>
		  <h3 class="session"><time datetime="2027-08-01T12:00:00Z">Sunday, August 1st</time> @ 3:00 pm - 6:00 pm</h3>
		</aside>`))
	}

	now := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)
	rows, warnings, err := fetchDetailDatesWithBrowser(context.Background(), source, listings, ScrapeOptions{}, zerolog.Nop(), now, render)
	require.NoError(t, err)
	require.Equal(t, []string{target}, rendered)
	require.Equal(t, []string{"detail_pages_incomplete: 2 listing(s) could not recover a published start date"}, warnings)
	require.Len(t, rows, 5)
	require.Equal(t, listings[:2], rows[:2])
	require.Equal(t, listings[5], rows[4])

	events, skipped := normalizeRawEvents(rows, source, 0, zerolog.Nop(), now)
	require.Zero(t, skipped)
	require.Len(t, events, 3)
	require.Equal(t, "Listing description", events[0].Description)
	recovered := events[1]
	require.Equal(t, "Printmaking Together", recovered.Name)
	require.Equal(t, target, recovered.URL)
	require.Equal(t, "publisher/printmaking", recovered.Source.EventID)
	require.Len(t, recovered.Occurrences, 2)
	require.Equal(t, "2027-02-03T18:00:00-05:00", recovered.Occurrences[0].StartDate)
	require.Equal(t, "2027-02-03T21:00:00-05:00", recovered.Occurrences[0].EndDate)
	require.Equal(t, "2027-07-08T14:30:00-04:00", recovered.Occurrences[1].StartDate)
	require.Equal(t, "2027-07-08T16:00:00-04:00", recovered.Occurrences[1].EndDate)
}

func TestDetailPagesValidateBrowserRecovery(t *testing.T) {
	t.Parallel()
	source := SourceConfig{
		Name: "gallery", URL: "https://venue.example/events", Tier: 2,
		Selectors: SelectorConfig{EventList: "li", URL: "a", Name: "span", DetailPages: &DetailPagesConfig{
			RecoverMissingDates: true, RenderBrowser: true, OccurrenceList: ".session", MaxPages: 1,
			Selectors: &SelectorConfig{
				EventList: "article", Name: "h1",
				ExplicitDate: &ExplicitDateConfig{Date: DateFieldSelector{Selector: "time::datetime"}},
			},
		}},
	}
	require.NoError(t, ValidateConfig(source))
	source.Tier = 1
	require.ErrorContains(t, ValidateConfig(source), "detail_pages.render_browser: requires tier 2")
	source.Tier = 2
	source.Selectors.DetailPages.RecoverMissingDates = false
	require.ErrorContains(t, ValidateConfig(source), "detail_pages.occurrence_list: requires recover_missing_dates")
}
