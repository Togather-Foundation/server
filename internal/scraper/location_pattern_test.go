package scraper

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestLocationPattern_CSSExtractors(t *testing.T) {
	const listing = `<html><body>
		<article class="event">
			<h2 data-venue="Friday | Attribute Hall">Concert</h2>
			<h4 class="showtimes">January 22, 2027 • 7:30pm | First Hall<br>January 24, 2027 • 7:30pm | Second Hall<br></h4>
			<a class="tickets" href="/first">Tickets</a>
			<a class="tickets" href="/second">Tickets</a>
		</article>
	</body></html>`
	var config SourceConfig
	require.NoError(t, yaml.Unmarshal([]byte(`
name: location-pattern-test
url: https://publisher.example/events
tier: 1
selectors:
  event_list: .event
  name: h2
  start_date: .showtimes
  url: .tickets
  location: .showtimes
  location_pattern: '^[^\r\n]*?\|[ \t]*([^\r\n]+)'
`), &config))
	require.NoError(t, ValidateConfig(config))

	for _, test := range []struct {
		name     string
		selector string
		want     string
	}{
		{name: "first performance", selector: ".showtimes", want: "First Hall"},
		{name: "attribute extraction", selector: "h2::data-venue", want: "Attribute Hall"},
		{name: "selector miss", selector: ".missing", want: ""},
		{name: "pattern miss", selector: "h2", want: ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			config.Selectors.Location = test.selector
			extractor := newTestExtractor()
			extractor.SetTransport(explicitFixtureTransport(listing))
			collyEvents, _, err := extractor.ScrapeWithSelectors(context.Background(), config)
			require.NoError(t, err)
			rodEvents, _, err := extractEventsFromHTML(listing, config, config.URL)
			require.NoError(t, err)
			for _, got := range [][]RawEvent{collyEvents, rodEvents} {
				require.Len(t, got, 1)
				require.Equal(t, "https://publisher.example/first", got[0].URL)
				require.Equal(t, test.want, got[0].Location)
			}
		})
	}
}

func TestLocationPattern_ConfigValidation(t *testing.T) {
	for _, test := range []struct {
		name     string
		selector string
		pattern  string
		wantErr  string
	}{
		{name: "valid capture", selector: ".venue", pattern: "(Hall)"},
		{name: "missing selector", pattern: "(Hall)", wantErr: "selectors.location: required"},
		{name: "invalid expression", selector: ".venue", pattern: "(", wantErr: "selectors.location_pattern:"},
		{name: "missing capture", selector: ".venue", pattern: "Hall", wantErr: "exactly one capturing group"},
		{name: "extra capture", selector: ".venue", pattern: "(Hall)(.*)", wantErr: "exactly one capturing group"},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := SourceConfig{
				Name: "test", URL: "https://publisher.example/events", Tier: 1,
				Selectors: SelectorConfig{
					EventList: ".event", Name: "h2", StartDate: "time",
					Location: test.selector, LocationPattern: test.pattern,
				},
			}
			err := ValidateConfig(config)
			if test.wantErr != "" {
				require.ErrorContains(t, err, test.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
