package scraper

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDetailCalendarUsesPublishedPerformances(t *testing.T) {
	t.Parallel()

	const feed = "https://venue.example/shows/"
	const production = feed + "winter-show/"
	const missingYear = feed + "missing-year/"
	const missingTime = feed + "missing-time/"
	firstYear := time.Now().Year() + 1
	sourceFile := filepath.Join(t.TempDir(), "calendar.yaml")
	require.NoError(t, os.WriteFile(sourceFile, []byte(`
name: "winter-shows"
url: "https://venue.example/shows/"
tier: 1
timezone: "America/Toronto"
default_location:
  name: "Example Theatre"
selectors:
  event_list: "a.show"
  name: "h3"
  url: "a.show"
  start_date: ".range"
  detail_pages:
    max_pages: 3
    calendar:
      date_range: ".run"
      month: "#calendar table[id]"
      month_attr: "id"
      day: "td.public"
      time: "p.showtime"
`), 0600))

	const december = `<table id="12"><tr>
		<td class="public">19<br><p class="showtime"><a href="/preview">7:00 pm</a>Preview</p></td>
		<td class="public">20<br><p class="showtime">1:00 pm</p><p class="showtime">4:00 pm SOLD OUT</p>
			<p class="showtime">4:00 pm</p></td>
		<td class="school">21<br><p class="showtime">10:00 am</p></td>
	</tr></table>`
	const january = `<table id="1"><tr><td class="public">3<br><p class="showtime">1:00 pm</p></td></tr></table>`
	const untimed = `<table id="12"><tr><td class="public">20<br><p class="showtime">Coming soon</p></td></tr></table>`
	page := func(dateRange, tables string) string {
		return `<p class="run">` + dateRange + `</p><div id="calendar">` + tables + `</div>`
	}
	run := fmt.Sprintf("On the main stage Dec. 20, %d – Jan. 3, %d", firstYear, firstYear+1)
	card := func(path, title, date string) string {
		return fmt.Sprintf(`<a class="show" href="%s"><h3>%s</h3><p class="range">%s</p></a>`, path, title, date)
	}
	result, err := NewScraper(NewIngestClient("https://ingest.example", ""), nil, zerolog.Nop()).ScrapeSource(t.Context(), "", ScrapeOptions{
		SourceFile:  sourceFile,
		DryRun:      true,
		Verbose:     true,
		RateLimitMs: 1,
		Transport: linkedDetailFixture{
			feed: card(production, "Winter show", "Now playing!") +
				card(production, "Duplicate winter show card", "Now playing!") +
				card(missingYear, "Missing year", run) + card(missingTime, "Missing time", run),
			production:  page(run, january+december),
			missingYear: page("Dec. 20 – Jan. 3", december+january),
			missingTime: page(run, untimed),
		},
	})
	require.NoError(t, err)
	require.NoError(t, result.Error)
	require.Len(t, result.DryRunEvents, 1)
	event := result.DryRunEvents[0]
	assert.Equal(t, "Winter show", event.Name)
	assert.Equal(t, production, event.URL)
	require.NotNil(t, event.Source)
	assert.Equal(t, production, event.Source.EventID)
	assert.Equal(t, feed, event.Source.URL)
	require.NotNil(t, event.Location)
	assert.Equal(t, "Example Theatre", event.Location.Name)
	assert.False(t, event.AllDay)

	want := []string{
		fmt.Sprintf("%d-12-19T19:00:00-05:00", firstYear),
		fmt.Sprintf("%d-12-20T13:00:00-05:00", firstYear),
		fmt.Sprintf("%d-12-20T16:00:00-05:00", firstYear),
		fmt.Sprintf("%d-01-03T13:00:00-05:00", firstYear+1),
	}
	require.Len(t, event.Occurrences, len(want))
	assert.Equal(t, want[0], event.StartDate)
	for index, occurrence := range event.Occurrences {
		assert.Equal(t, want[index], occurrence.StartDate)
		assert.False(t, occurrence.YearWasInferred)
	}
	assert.Contains(t, result.QualityWarnings, "detail_pages_incomplete: 2 listing(s) could not be fetched or exceeded the detail cap")
	for _, warning := range result.QualityWarnings {
		assert.NotContains(t, warning, WarnAllMidnight)
	}
}
