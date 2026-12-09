package scraper

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestExplicitDatesBothTiers(t *testing.T) {
	html := `<div class="event"><h2>Baby G</h2><img src="/posters/20270103-show.jpg"><span>7:PM</span></div>`
	serverURL := "https://example.test"
	cfg := SourceConfig{URL: serverURL, Timezone: "America/Toronto", Selectors: SelectorConfig{EventList: ".event", Name: "h2", ExplicitDate: &ExplicitDateConfig{Date: DateFieldSelector{Selector: "img::src", Pattern: `(\d{8})`}, StartTime: DateFieldSelector{Selector: "span"}}}}
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	extractor := newTestExtractor()
	extractor.transport = explicitFixtureTransport(html)
	tier1, _, err := extractor.ScrapeWithSelectors(context.Background(), cfg)
	require.NoError(t, err)
	tier2, _, err := extractEventsFromHTML(html, cfg, serverURL)
	require.NoError(t, err)
	for _, raw := range [][]RawEvent{tier1, tier2} {
		require.Len(t, raw, 1)
		event, err := NormalizeRawEvent(raw[0], cfg, now)
		require.NoError(t, err)
		require.Equal(t, "2027-01-03T19:00:00-05:00", event.StartDate)
		require.Empty(t, event.EndDate)
		require.False(t, event.AllDay)
	}
}

func TestExplicitDateDoorsAndEnd(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	v := &ExplicitDateValues{Date: "January 3, 2027", DoorsTime: "7:00 PM", UseDoorsAsStart: true}
	start, end, _ := normalizeExplicitDate(v, "America/Toronto", now)
	require.Equal(t, "2027-01-03T19:00:00-05:00", start)
	require.Empty(t, end)
	raw := RawEvent{Name: "Phoenix", ExplicitDate: v}
	ev, err := NormalizeRawEvent(raw, SourceConfig{Timezone: "America/Toronto"}, now)
	require.NoError(t, err)
	require.Equal(t, start, ev.DoorTime)
	v.StartTime = "8:00 PM"
	v.EndTime = "1:00 AM"
	start, end, _ = normalizeExplicitDate(v, "America/Toronto", now)
	require.Equal(t, "2027-01-03T20:00:00-05:00", start)
	require.Equal(t, "2027-01-04T01:00:00-05:00", end)
}

func TestExplicitDateValidation(t *testing.T) {
	require.NotEmpty(t, validateExplicitDate(&ExplicitDateConfig{Date: DateFieldSelector{Selector: ".date", Pattern: "(a)(b)"}}))
	require.NotEmpty(t, validateExplicitDate(&ExplicitDateConfig{Date: DateFieldSelector{Selector: ".date", Pattern: "("}}))
	require.Empty(t, validateExplicitDate(&ExplicitDateConfig{Date: DateFieldSelector{Selector: ".date", Pattern: "(a)"}}))
}

func TestExplicitDateDottedClock(t *testing.T) {
	v := &ExplicitDateValues{Date: "December 12, 2026", StartTime: "6.30pm"}
	start, _, _ := normalizeExplicitDate(v, "America/Toronto", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	require.Equal(t, "2026-12-12T18:30:00-05:00", start)
}

func TestExplicitDateMissingRequiredDoorsDoesNotBecomeMidnight(t *testing.T) {
	v := &ExplicitDateValues{Date: "January 3, 2027", UseDoorsAsStart: true}
	start, _, _ := normalizeExplicitDate(v, "America/Toronto", time.Now())
	require.Empty(t, start)
}

type explicitFixtureTransport string

func (f explicitFixtureTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(f))), Header: make(http.Header)}, nil
}
