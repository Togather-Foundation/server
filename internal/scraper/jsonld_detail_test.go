package scraper

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Togather-Foundation/server/internal/domain/events"
	domainScraper "github.com/Togather-Foundation/server/internal/domain/scraper"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestTier0JSONLDDetailRegistration(t *testing.T) {
	const origin = "https://garden.example"
	const listing = origin + "/calendar"
	const selector = ".tribe-events-event-url a[href]"
	const href = "https://tickets.example/winter-sowing"
	const success = origin + "/events/sowing"
	const existing = origin + "/events/existing"
	const mismatch = origin + "/events/mismatch"
	const ambiguous = origin + "/events/ambiguous"
	const missing = origin + "/events/missing"
	const foreign = "https://another.example/events/foreign"
	const capped = origin + "/events/capped"

	event := func(name, eventURL, date, extra string) string {
		return fmt.Sprintf(`{"@context":"https://schema.org","@type":"Event","name":%q,"url":%q,"startDate":%q%s}`, name, eventURL, date, extra)
	}
	html := func(records ...string) string {
		return `<script type="application/ld+json">[` + strings.Join(records, ",") + `]</script>`
	}
	link := `<dd class="tribe-events-event-url"><a href="` + href + `">Visit Website</a></dd>`
	detailEvent := func(eventURL string) string {
		return event("Detail metadata", eventURL, "2040-04-02T10:00:00-04:00", `,"description":"unselected","image":"https://images.example/unselected"`)
	}

	transport := countingDetailFixture{calls: make(map[string]int), pages: linkedDetailFixture{
		listing: html(
			event("Winter sowing", success, "2040-01-05T10:00:00-05:00", ""),
			event("Winter sowing", success, "2040-01-12T10:00:00-05:00", ""),
			event("Already priced", existing, "2040-01-06T10:00:00-05:00", `,"offers":{"@type":"Offer","price":"25","priceCurrency":"CAD"}`),
			event("Other event page", mismatch, "2040-01-07T10:00:00-05:00", ""),
			event("Ambiguous records", ambiguous, "2040-01-08T10:00:00-05:00", ""),
			event("No publisher link", missing, "2040-01-09T10:00:00-05:00", ""),
			event("Foreign page", foreign, "2040-01-10T10:00:00-05:00", ""),
			event("Over detail cap", capped, "2040-01-11T10:00:00-05:00", ""),
		),
		success:   html(detailEvent("/events/sowing")) + link,
		mismatch:  html(detailEvent(existing)) + link,
		ambiguous: html(detailEvent(ambiguous), detailEvent(ambiguous)) + link,
		missing:   html(detailEvent(missing)),
	}}
	source := SourceConfig{Name: "Garden fixture", URL: listing, Tier: 0, License: "CC0-1.0"}
	opts := ScrapeOptions{DryRun: true, Verbose: true, Transport: transport, RateLimitMs: 1}
	s := NewScraper(NewIngestClient("https://ingest.example", ""), nil, zerolog.Nop())
	baseline, err := s.scrapeTier0(t.Context(), source, opts)
	require.NoError(t, err)
	require.NoError(t, baseline.Error)
	require.Equal(t, 8, baseline.EventsFound)
	require.Len(t, baseline.DryRunEvents, 7)
	require.Zero(t, transport.calls[success])

	source.Selectors.JSONLDDetails = &JSONLDDetailConfig{MaxPages: 4, RegistrationURL: selector}
	result, err := s.scrapeTier0(t.Context(), source, opts)
	require.NoError(t, err)
	require.NoError(t, result.Error)
	require.Equal(t, baseline.EventsFound, result.EventsFound)
	require.Len(t, result.DryRunEvents, 7)
	found := false
	for i, record := range result.DryRunEvents {
		if record.URL == success {
			found = true
			require.Equal(t, &events.OfferInput{URL: href}, record.Offers)
			require.Len(t, record.Occurrences, 2)
			record.Offers = nil
		}
		require.Equal(t, baseline.DryRunEvents[i], record)
	}
	require.True(t, found)
	for _, target := range []string{success, mismatch, ambiguous, missing} {
		require.Equal(t, 1, transport.calls[target], target)
	}
	for _, target := range []string{existing, foreign, capped, href} {
		require.Zero(t, transport.calls[target], target)
	}
}

func TestJSONLDDetailConfigRoundTrip(t *testing.T) {
	var source SourceConfig
	require.NoError(t, yaml.Unmarshal([]byte(`
name: Garden fixture
url: https://garden.example/calendar
tier: 0
license: CC0-1.0
selectors:
  jsonld_details:
    max_pages: 20
    registration_url: '.tribe-events-event-url a[href]'
`), &source))
	require.NoError(t, ValidateConfig(source))
	params, err := SourceConfigToUpsertParams(source)
	require.NoError(t, err)
	restored, err := SourceConfigFromDomain(domainScraper.Source{
		Name: params.Name, URL: params.URL, Tier: params.Tier, License: params.License, Selectors: params.Selectors,
	}, zerolog.Nop())
	require.NoError(t, err)
	require.Equal(t, source.Selectors.JSONLDDetails, restored.Selectors.JSONLDDetails)

	source.ExtractionMethod = "ics"
	require.ErrorContains(t, ValidateConfig(source), "selectors.jsonld_details: only supported for tier 0 listing sources")
	source.ExtractionMethod = ""
	source.Sitemap = &SitemapConfig{}
	require.ErrorContains(t, ValidateConfig(source), "selectors.jsonld_details: only supported for tier 0 listing sources")
	source.Sitemap = nil
	source.Selectors.JSONLDDetails = &JSONLDDetailConfig{MaxPages: 0, RegistrationURL: "["}
	require.ErrorContains(t, ValidateConfig(source), "selectors.jsonld_details.max_pages")
	require.ErrorContains(t, ValidateConfig(source), "selectors.jsonld_details.registration_url")
}

func TestJSONLDDetailLimitDoesNotHideAmbiguousListingURL(t *testing.T) {
	const page = "https://garden.example/events/shared"
	const listing = "https://garden.example/calendar"
	transport := countingDetailFixture{calls: make(map[string]int), pages: linkedDetailFixture{
		listing: `<script type="application/ld+json">[
			{"@type":"Event","name":"First","url":"` + page + `","startDate":"2040-01-01T13:00:00-05:00"},
			{"@type":"Event","name":"Second","url":"` + page + `","startDate":"2040-01-02T13:00:00-05:00"}
		]</script>`,
		page: `<script type="application/ld+json">{"@type":"Event","url":"` + page + `"}</script><a class="registration" href="/register">Register</a>`,
	}}
	source := SourceConfig{Name: "Garden fixture", URL: listing, Tier: 0, License: "CC0-1.0",
		Selectors: SelectorConfig{JSONLDDetails: &JSONLDDetailConfig{MaxPages: 1, RegistrationURL: ".registration"}},
	}
	s := NewScraper(NewIngestClient("https://ingest.example", ""), nil, zerolog.Nop())
	result, err := s.scrapeTier0(t.Context(), source, ScrapeOptions{DryRun: true, Verbose: true, Transport: transport, Limit: 1})
	require.NoError(t, err)
	require.NoError(t, result.Error)
	require.Equal(t, 2, result.EventsFound)
	require.Len(t, result.DryRunEvents, 1)
	require.Nil(t, result.DryRunEvents[0].Offers)
	require.Zero(t, transport.calls[page])
}

func TestLegacyFullDescriptionUsesCappedPagePrefixWithoutRobots(t *testing.T) {
	const eventURL = "https://garden.example/events/sowing"
	const description = "This is the full winter sowing workshop description and it contains enough text to replace the excerpt."
	transport := countingDetailFixture{calls: make(map[string]int), pages: linkedDetailFixture{
		eventURL: `<article><p>` + description + `</p></article>` + strings.Repeat(" ", maxHTMLBodyBytes),
	}}
	opts := ScrapeOptions{Transport: transport}
	got := FetchFullDescription(t.Context(), eventURL, opts.HTTPClient(fetchTimeout))
	require.Equal(t, description, got)
	require.Equal(t, map[string]int{eventURL: 1}, transport.calls)
}

func TestTier0PublisherOnlineRegistration(t *testing.T) {
	const origin = "https://publisher.example"
	const listing = origin + "/events/list/"
	const zoom = "https://tickets.example/zoom-webinar"
	const teams = "https://events.teams.microsoft.com/event/register"
	const stream = "https://stream.example/public"
	const marker = `<p class="format">Online via Zoom Webinar</p>`
	const placeholder = `[{"@type":"Place","name":"Online"}]`
	const venue = `{"@type":"Place","name":"Community Centre","address":{"streetAddress":"100 Main St"}}`
	const typedVenue = `{"@type":["Place"],"name":"Railway Museum","address":{"streetAddress":"200 Main St"}}`

	type testCase struct {
		name, mode, location, detailMode, detailLocation, evidence, registration string
		wantMode, wantOffer, wantDirect, wantVenue                               string
		gated                                                                    bool
	}
	tests := []testCase{
		{name: "zoom", mode: events.AttendanceModeOffline, detailMode: events.AttendanceModeOffline, evidence: marker, registration: zoom, wantMode: events.AttendanceModeOnline, wantOffer: zoom, gated: true},
		{name: "teams", mode: events.AttendanceModeOffline, detailMode: events.AttendanceModeOffline, location: placeholder, detailLocation: placeholder, evidence: `<p class="format">Online via Teams</p>`, registration: teams, wantMode: events.AttendanceModeOnline, wantOffer: teams, gated: true},
		{name: "physical", mode: events.AttendanceModeOffline, location: venue, registration: zoom, wantMode: events.AttendanceModeOffline, wantOffer: zoom, wantVenue: "Community Centre"},
		{name: "contradictory real venue", mode: events.AttendanceModeOffline, location: venue, evidence: marker, registration: zoom, wantMode: events.AttendanceModeOffline, wantOffer: zoom, wantVenue: "Community Centre"},
		{name: "listing venue with type array", mode: events.AttendanceModeOffline, location: typedVenue, evidence: marker, registration: zoom, wantMode: events.AttendanceModeOffline, wantOffer: zoom, wantVenue: "Railway Museum"},
		{name: "detail venue with type array", mode: events.AttendanceModeOffline, detailLocation: typedVenue, evidence: marker, registration: zoom, wantMode: events.AttendanceModeOffline, wantOffer: zoom},
		{name: "hybrid", mode: events.AttendanceModeMixed, location: venue, evidence: marker, registration: zoom, wantMode: events.AttendanceModeMixed, wantOffer: zoom, wantVenue: "Community Centre"},
		{name: "public attendance", mode: events.AttendanceModeOnline, location: `{"@type":"VirtualLocation","url":"` + stream + `"}`, evidence: marker, registration: teams, wantMode: events.AttendanceModeOnline, wantOffer: teams, wantDirect: stream},
		{name: "detail public attendance with type array", mode: events.AttendanceModeOffline, detailMode: events.AttendanceModeOnline, detailLocation: `{"@type":["VirtualLocation"],"url":"` + stream + `"}`, evidence: marker, registration: teams, wantMode: events.AttendanceModeOnline, wantOffer: teams, wantDirect: stream},
		{name: "registration mislabelled as attendance", mode: events.AttendanceModeOnline, location: `{"@type":"VirtualLocation","url":"` + teams + `"}`, detailLocation: `{"@type":"VirtualLocation","url":"` + teams + `"}`, evidence: marker, registration: teams, wantMode: events.AttendanceModeOnline, wantOffer: teams, gated: true},
		{name: "missing registration", mode: events.AttendanceModeOffline, evidence: marker, wantMode: events.AttendanceModeOffline},
		{name: "registration only", mode: events.AttendanceModeOffline, registration: teams, wantMode: events.AttendanceModeOffline, wantOffer: teams},
		{name: "self link", mode: events.AttendanceModeOffline, evidence: marker, registration: "/events/self-link", wantMode: events.AttendanceModeOffline},
		{name: "ambiguous online marker", mode: events.AttendanceModeOffline, evidence: marker + `<p class="format">In person</p>`, registration: zoom, wantMode: events.AttendanceModeOffline, wantOffer: zoom},
	}

	var source SourceConfig
	require.NoError(t, yaml.Unmarshal([]byte(`
name: publisher
url: https://publisher.example/events/list/
tier: 0
license: CC0-1.0
selectors:
  jsonld_details:
    max_pages: 20
    registration_url: 'a.registration[href]'
    online_only:
      selector: '.format'
      text_pattern: '^Online via (Zoom Webinar|Teams)$'
    online_location_placeholder: 'Online'
`), &source))
	require.NoError(t, ValidateConfig(source))
	params, err := SourceConfigToUpsertParams(source)
	require.NoError(t, err)
	restored, err := SourceConfigFromDomain(domainScraper.Source{
		Name: params.Name, URL: params.URL, Tier: params.Tier, License: params.License, Selectors: params.Selectors,
	}, zerolog.Nop())
	require.NoError(t, err)
	require.Equal(t, source.Selectors.JSONLDDetails, restored.Selectors.JSONLDDetails)

	transport := linkedDetailFixture{}
	listingRecords := make([]string, 0, len(tests))
	eventJSON := func(name, eventURL, mode, location string) string {
		if location == "" {
			location = "null"
		}
		return fmt.Sprintf(`{"@type":"Event","url":%q,"name":%q,"startDate":"2040-01-01T19:00:00-05:00","eventAttendanceMode":%q,"location":%s}`, eventURL, name, mode, location)
	}
	for _, tc := range tests {
		eventURL := origin + "/events/" + strings.ReplaceAll(tc.name, " ", "-")
		listingRecords = append(listingRecords, eventJSON(tc.name, eventURL, tc.mode, tc.location))
		detail := `<script type="application/ld+json">` + eventJSON(tc.name, eventURL, tc.detailMode, tc.detailLocation) + `</script>` + tc.evidence
		if tc.registration != "" {
			detail += fmt.Sprintf(`<a class="registration" href=%q>Register</a>`, tc.registration)
		}
		transport[eventURL] = detail
	}
	transport[listing] = `<script type="application/ld+json">[` + strings.Join(listingRecords, ",") + `]</script>`

	s := NewScraper(NewIngestClient("https://ingest.example", ""), nil, zerolog.Nop())
	opts := ScrapeOptions{DryRun: true, Verbose: true, Transport: transport, RateLimitMs: 1}
	scrape := func() []events.EventInput {
		result, err := s.scrapeTier0(t.Context(), source, opts)
		require.NoError(t, err)
		require.NoError(t, result.Error)
		require.Len(t, result.DryRunEvents, len(tests))
		return result.DryRunEvents
	}
	rows := scrape()
	require.Equal(t, rows, scrape())
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := rows[i]
			require.Equal(t, listing, got.Source.URL)
			require.Equal(t, got.URL, got.Source.EventID)
			require.Equal(t, tc.wantMode, got.AttendanceMode)
			if tc.gated {
				require.Equal(t, "registration_required", got.VirtualLocationDisclosure)
			} else {
				require.Empty(t, got.VirtualLocationDisclosure)
			}
			if tc.wantOffer != "" {
				require.NotNil(t, got.Offers)
				require.Equal(t, tc.wantOffer, got.Offers.URL)
			} else {
				require.Nil(t, got.Offers)
			}
			if tc.wantDirect != "" {
				require.NotNil(t, got.VirtualLocation)
				require.Equal(t, tc.wantDirect, got.VirtualLocation.URL)
			} else {
				require.Nil(t, got.VirtualLocation)
			}
			if tc.wantVenue != "" {
				require.NotNil(t, got.Location)
				require.Equal(t, tc.wantVenue, got.Location.Name)
			} else {
				require.Nil(t, got.Location)
			}
		})
	}

	source.DefaultLocation = &DefaultLocationConfig{Name: "Default venue"}
	withFallback := scrape()
	require.Equal(t, rows[0], withFallback[0])
	for _, record := range withFallback {
		if record.Name == "missing registration" {
			require.NotNil(t, record.Location)
			require.Equal(t, "Default venue", record.Location.Name)
		}
	}
}
