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

func TestDetailCalendarDiscoversProgramsWithMissingListingNames(t *testing.T) {
	t.Parallel()

	const feed = "https://venue.example/shows/"
	const umbrella = feed + "series/"
	const shared = feed + "shared/"
	const program = feed + "program/"
	const missingTitle = feed + "missing-title/"
	firstYear := time.Now().Year() + 1
	sourceFile := filepath.Join(t.TempDir(), "programs.yaml")
	require.NoError(t, os.WriteFile(sourceFile, []byte(`
name: winter-shows
url: https://venue.example/shows/
tier: 1
timezone: America/Toronto
max_pages: 2
default_location:
  name: Example Theatre
selectors:
  event_list: "a.show:not(.series), tr.program"
  name: "h3"
  url: "a.show, td > a"
  pagination: "a.series"
  detail_pages:
    max_pages: 3
    name: "article > h3"
    calendar:
      date_range: ".run"
      month: "#calendar table[id]"
      month_attr: id
      day: "td.public"
      time: ".showtime"
`), 0600))

	const calendar = `<div id="calendar"><table id="12"><tr><td class="public">20<br>
		<p class="showtime">1:00 pm</p><p class="showtime">4:00 pm</p>
		</td></tr></table></div>`
	page := func(title string) string {
		return fmt.Sprintf(`<article><h3>%s</h3><p class="run">Dec. 20, %d</p>%s</article>`, title, firstYear, calendar)
	}
	result, err := NewScraper(NewIngestClient("https://ingest.example", ""), nil, zerolog.Nop()).ScrapeSource(t.Context(), "", ScrapeOptions{
		SourceFile:  sourceFile,
		DryRun:      true,
		Verbose:     true,
		RateLimitMs: 1,
		Transport: linkedDetailFixture{
			feed: `<a class="show" href="/shows/shared/"><h3>Primary listing title</h3></a>
				<a class="show series" href="/shows/series/"><h3>Winter series</h3></a>`,
			umbrella: `<table>
				<tr class="program"><td><a href="/shows/shared#tickets"><img alt=""></a></td></tr>
				<tr class="program"><td><a href="/shows/program/"><img alt=""></a></td></tr>
				<tr class="program"><td><a href="/shows/missing-title/"><img alt=""></a></td></tr>
				</table>`,
			shared:       page("Alternate shared title"),
			program:      page("Friday program"),
			missingTitle: page(""),
		},
	})
	require.NoError(t, err)
	require.NoError(t, result.Error)
	require.Len(t, result.DryRunEvents, 2)
	assert.Equal(t, "Primary listing title", result.DryRunEvents[0].Name)
	assert.Equal(t, shared, result.DryRunEvents[0].Source.EventID)
	event := result.DryRunEvents[1]
	assert.Equal(t, "Friday program", event.Name)
	assert.Equal(t, program, event.URL)
	assert.Equal(t, program, event.Source.EventID)
	assert.Equal(t, feed, event.Source.URL)
	assert.Len(t, event.Occurrences, 2)
	assert.Contains(t, result.QualityWarnings, "detail_pages_incomplete: 1 listing(s) could not be fetched or exceeded the detail cap")
}
