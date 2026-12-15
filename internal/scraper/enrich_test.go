package scraper

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/ical"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnrichTier1JoinsExactURLsAndKeepsValidPrimaryRecords(t *testing.T) {
	const primary = "https://arts.example.net/program"
	const secondary = "https://schedule.example.net/calendar.ics"
	const listing = `<main><ul id="schedule">
	<li><a href="https://arts.example.net/shows/exact?ticket=12">Exact</a><time>2028-02-01</time><span>Makers Hall</span></li>
	<li><a href="https://arts.example.net/shows/missing">Missing</a><time>2028-02-01</time><span>Makers Hall</span></li>
	<li><a href="https://arts.example.net/shows/ambiguous">Ambiguous</a><time>2028-02-01T19:30:00-05:00</time><span>Makers Hall</span></li>
	<li><a href="https://arts.example.net/shows/invalid">No valid location</a><time>2028-02-01T19:30:00-05:00</time></li>
	</ul></main>`

	calendar := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" +
		enrichCalendarEvent("unrelated-title", "https://arts.example.net/shows/exact?ticket=12", "20280202T000000Z") +
		enrichCalendarEvent("similar-url", "https://arts.example.net/shows/missing/", "20280202T000000Z") +
		enrichCalendarEvent("repeated-uid", "https://arts.example.net/shows/ambiguous", "20280202T000000Z") +
		enrichCalendarEvent("repeated-uid", "https://arts.example.net/shows/ambiguous", "20280202T003000Z") +
		"END:VCALENDAR\r\n"
	transport := icsTestTransport(func(req *http.Request) (*http.Response, error) {
		var body, contentType string
		switch req.URL.String() {
		case primary:
			body, contentType = listing, "text/html"
		case secondary:
			body, contentType = calendar, "text/calendar"
		case "https://arts.example.net/robots.txt":
			return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
		default:
			t.Fatalf("unexpected fetch %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	path := filepath.Join(t.TempDir(), "arts.yaml")
	require.NoError(t, os.WriteFile(path, []byte(`
name: arts-program
url: https://arts.example.net/program
tier: 1
license: CC0-1.0
timezone: America/Toronto
selectors:
  event_list: '#schedule > li'
  name: a
  url: a
  start_date: time
  location: span
enrich:
  url: https://schedule.example.net/calendar.ics
  extraction_method: ics
  primary_key: url
  secondary_key: url
  fields: [start_date, end_date]
  required_fields: [timed_start]
  same_local_date: true
`), 0o600))
	s := NewScraper(NewIngestClient("https://node.example.net", ""), nil, zerolog.Nop())
	s.SetPastEventGrace(50 * 365 * 24 * time.Hour)
	result, err := s.ScrapeSource(t.Context(), "", ScrapeOptions{SourceFile: path, DryRun: true, Transport: transport})
	require.NoError(t, err)
	require.NoError(t, result.Error)
	require.Len(t, result.DryRunEvents, 2)
	matched, fallback := result.DryRunEvents[0], result.DryRunEvents[1]
	assert.Equal(t, "Exact", matched.Name)
	assert.Equal(t, "2028-02-01T19:00:00-05:00", matched.StartDate)
	assert.Equal(t, "2028-02-01T21:00:00-05:00", matched.EndDate)
	assert.Equal(t, primary, matched.Source.URL)
	assert.Equal(t, "https://arts.example.net/shows/exact?ticket=12", matched.Source.EventID)
	assert.Equal(t, "Makers Hall", matched.Location.Name)
	assert.Equal(t, "2028-02-01T19:30:00-05:00", fallback.StartDate)
	assert.Empty(t, fallback.EndDate)
	warnings := strings.Join(result.QualityWarnings, "\n")
	assert.Contains(t, warnings, "enrich_no_match")
	assert.Contains(t, warnings, "enrich_ambiguous_match")
	assert.Contains(t, warnings, "enrich_invalid_record")
}

func TestEnrichSelectionKeepsPrimaryFieldsAndChecksDates(t *testing.T) {
	source := SourceConfig{Timezone: "America/Toronto"}
	future := time.Date(2028, 2, 1, 0, 0, 0, 0, time.UTC)
	primary := RawEvent{StartDate: "2028-02-01T17:30:00-05:00", EndDate: "2028-02-01T22:00:00-05:00"}
	timing, err := extractEnrichTiming(primary, &EnrichConfig{Fields: []string{"start_date"}, SameLocalDate: true}, source,
		ical.ParsedEvent{Start: future.Add(24 * time.Hour), End: future.Add(26 * time.Hour)}, future)
	require.NoError(t, err)
	assert.Equal(t, "2028-02-01T19:00:00-05:00", timing.startDate)
	assert.Empty(t, timing.endDate)
	_, err = extractEnrichTiming(primary, &EnrichConfig{Fields: []string{"start_date"}, SameLocalDate: true}, source,
		ical.ParsedEvent{Start: future.Add(48 * time.Hour), End: future.Add(50 * time.Hour)}, future)
	require.ErrorContains(t, err, "local dates differ")
}

func TestEnrichCalendarDateKeepsCivilDayAndInclusiveEnd(t *testing.T) {
	start := time.Date(2028, 2, 1, 0, 0, 0, 0, time.UTC)
	timing, err := extractEnrichTiming(RawEvent{StartDate: "2028-02-01"},
		&EnrichConfig{Fields: []string{"start_date", "end_date"}, SameLocalDate: true}, SourceConfig{Timezone: "America/Toronto"},
		ical.ParsedEvent{Start: start, End: start.AddDate(0, 0, 1), AllDay: true}, start)
	require.NoError(t, err)
	assert.Equal(t, "2028-02-01", timing.startDate)
	assert.Equal(t, "2028-02-01", timing.endDate)
}

func enrichCalendarEvent(uid, url, start string) string {
	return fmt.Sprintf("BEGIN:VEVENT\r\nUID:%s\r\nSUMMARY:Supplementary feed entry\r\nDTSTART:%s\r\nDURATION:PT2H\r\nURL:%s\r\nEND:VEVENT\r\n", uid, start, url)
}
