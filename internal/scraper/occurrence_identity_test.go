package scraper

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

type occurrenceTransport string

func (f occurrenceTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	body := string(f)
	if r.URL.Path == "/robots.txt" {
		body = "User-agent: *\nAllow: /"
	}
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func TestOccurrenceIdentityCSSTiers(t *testing.T) {
	const fixture = `<div class="event"><h2>Same show</h2><time datetime="2027-02-13T19:00:00-05:00"></time><a href="/reused">details</a><i data-id="set-1"></i></div><div class="event"><h2>Same show</h2><time datetime="2027-02-13T21:00:00-05:00"></time><a href="/reused">details</a><i data-id="set-2"></i></div><div class="event"><h2>Missing ID</h2><time datetime="2027-02-13T22:00:00-05:00"></time><a href="/reused">details</a></div>`
	cfg := SourceConfig{Name: "test", URL: "https://example.com", Selectors: SelectorConfig{EventList: ".event", Name: "h2", StartDate: "time", URL: "a", OccurrenceID: "i::data-id"}}
	extractor := newTestExtractor()
	extractor.SetTransport(occurrenceTransport(fixture))
	tier1, _, err := extractor.ScrapeWithSelectors(context.Background(), cfg)
	require.NoError(t, err)
	tier2, _, err := extractEventsFromHTML(fixture, cfg, cfg.URL)
	require.NoError(t, err)
	for _, raws := range [][]RawEvent{tier1, tier2} {
		require.Len(t, raws, 3)
		events, skipped := normalizeRawEvents(raws, cfg, 0, zerolog.Nop(), time.Now())
		require.Equal(t, 1, skipped)
		require.Len(t, events, 2)
		require.Equal(t, "occurrence:set-1", events[0].Source.EventID)
		require.Equal(t, "occurrence:set-2", events[1].Source.EventID)
		require.Equal(t, events[0].URL, events[1].URL)
		again, _ := normalizeRawEvents(raws, cfg, 0, zerolog.Nop(), time.Now())
		require.Equal(t, events[0].Source.EventID, again[0].Source.EventID)
		cfgLegacy := cfg
		cfgLegacy.Selectors.OccurrenceID = ""
		legacy, err := NormalizeRawEvent(raws[0], cfgLegacy, time.Now())
		require.NoError(t, err)
		require.Equal(t, raws[0].URL, legacy.Source.EventID)
	}
}

func TestOccurrenceIdentityFromPublishedStart(t *testing.T) {
	cfg := SourceConfig{Name: "test", URL: "https://example.com/feed", Selectors: SelectorConfig{OccurrenceIDFromStart: true}}
	raw := RawEvent{Name: "Same show", URL: "https://example.com/reused", StartDate: "2027-02-13T19:00:00-05:00"}
	later := raw
	later.StartDate = "2027-02-13T21:00:00-05:00"
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	first, skipped := normalizeRawEvents([]RawEvent{raw, later}, cfg, 0, zerolog.Nop(), now)
	require.Zero(t, skipped)
	require.Len(t, first, 2)
	require.NotEqual(t, first[0].Source.EventID, first[1].Source.EventID)
	repeat, _ := normalizeRawEvents([]RawEvent{raw, later}, cfg, 0, zerolog.Nop(), now.AddDate(0, 1, 0))
	require.Equal(t, first[0].Source.EventID, repeat[0].Source.EventID)
	rescheduled := raw
	rescheduled.StartDate = "2027-02-14T19:00:00-05:00"
	res, err := NormalizeRawEvent(rescheduled, cfg, now)
	require.NoError(t, err)
	require.NotEqual(t, first[0].Source.EventID, res.Source.EventID)
	for _, bad := range []RawEvent{{Name: "No date", URL: raw.URL}, {Name: "No time", URL: raw.URL, StartDate: "2027-02-13"}, {Name: "No URL", StartDate: raw.StartDate}, {Name: "No year", URL: raw.URL, StartDate: "February 13 7:00 PM"}} {
		_, err := NormalizeRawEvent(bad, cfg, now)
		require.Error(t, err, "%+v", bad)
	}
}

func TestBabyGPosterDoorsOccurrenceIdentity(t *testing.T) {
	const fixture = `<div id="calendar_wrap"><h2 id="calendar_info_headliner"><a href="https://thebabyg.com/">Show</a></h2><div id="calendar_image"><img src="/images/2027/20270108-show.jpg"></div><div class="calendar_info_doors_cover">Doors 7:PM</div></div>`
	cfg := SourceConfig{Name: "baby-g", URL: "https://thebabyg.com/", Timezone: "America/Toronto", Selectors: SelectorConfig{EventList: "#calendar_wrap", Name: "#calendar_info_headliner", URL: "#calendar_info_headliner a", OccurrenceIDFromStart: true, ExplicitDate: &ExplicitDateConfig{Date: DateFieldSelector{Selector: "#calendar_image img::src", Pattern: `/(\d{8})-`}, DoorsTime: DateFieldSelector{Selector: ".calendar_info_doors_cover", Pattern: `(?i)(\d{1,2}:\s*[ap]m)`}, UseDoorsAsStart: true}}}
	raws, _, err := extractEventsFromHTML(fixture, cfg, cfg.URL)
	require.NoError(t, err)
	require.Len(t, raws, 1)
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	got, err := NormalizeRawEvent(raws[0], cfg, now)
	require.NoError(t, err)
	require.Equal(t, "2027-01-08T19:00:00-05:00", got.StartDate)
	require.Equal(t, "https://thebabyg.com/", got.URL)
	require.Contains(t, got.Source.EventID, "occurrence:start:")
	repeated, err := NormalizeRawEvent(raws[0], cfg, now.AddDate(0, 0, 2))
	require.NoError(t, err)
	require.Equal(t, got.Source.EventID, repeated.Source.EventID)
}
