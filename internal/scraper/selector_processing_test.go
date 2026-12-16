package scraper

import (
	"context"
	"fmt"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestProcessSelectorRowsParity(t *testing.T) {
	const feed = "https://theatre.example/shows"
	const show = feed + "/performance"
	const outside = "https://elsewhere.example/other"

	for _, tier := range []int{1, 2} {
		for _, details := range []bool{false, true} {
			t.Run(fmt.Sprintf("tier_%d/details_%t", tier, details), func(t *testing.T) {
				source := SourceConfig{Name: "Fixture theatre", URL: feed, Tier: tier,
					Timezone: "America/Toronto", License: "CC0-1.0",
					Selectors: SelectorConfig{DateSelectors: []string{".date"}},
				}
				fixture := countingDetailFixture{calls: make(map[string]int), pages: linkedDetailFixture{
					show: `<h2 class="venue">Main Theatre</h2><p class="address">345 Carlaw Ave, Toronto, ON M4M 2T1</p>`,
				}}
				if details {
					source.Selectors.DetailPages = &DetailPagesConfig{
						MaxPages: 1,
						Venue: &LinkedVenueConfig{Name: ".venue", Address: ".address", AddressCountry: "CA",
							AddressPattern: `^(?P<street_address>[0-9]+ [^,]+), (?P<address_locality>[^,]+), (?P<address_region>[A-Z]{2}) (?P<postal_code>.*)$`},
					}
				}

				rows := []RawEvent{
					{URL: show, Name: "Performance", StartDate: "2026-12-18T19:00:00-05:00", SourceEventID: "performance"},
					{URL: show, Name: "Performance", StartDate: "2026-12-19T19:00:00-05:00", SourceEventID: "performance"},
					{URL: outside, Name: "Other", StartDate: "2026-12-20T19:00:00-05:00", DateParts: []string{"December 20"}},
				}
				s := Scraper{logger: zerolog.Nop()}
				found, inputs, warnings, err := s.processSelectorRows(context.Background(), source,
					ScrapeOptions{Transport: fixture, Limit: 1}, rows, nil, tier)
				require.NoError(t, err)
				require.Len(t, inputs, 1)
				require.Equal(t, show, inputs[0].URL)
				require.Equal(t, feed, inputs[0].Source.URL)
				require.Equal(t, "performance", inputs[0].Source.EventID)
				require.Len(t, inputs[0].Occurrences, 2)
				require.Equal(t, "2026-12-18T19:00:00-05:00", inputs[0].Occurrences[0].StartDate)
				require.Equal(t, "2026-12-19T19:00:00-05:00", inputs[0].Occurrences[1].StartDate)
				require.NotEmpty(t, warnings)
				require.Equal(t, `date_selector_partial_match: selector #1 (".date") matched 1/3 events`, warnings[0])

				if details {
					require.Equal(t, 2, found)
					require.Len(t, warnings, 2)
					require.Contains(t, warnings[1], "detail_pages_incomplete: 1 listing(s)")
					require.NotNil(t, inputs[0].Location)
					require.Equal(t, "345 Carlaw Ave", inputs[0].Location.StreetAddress)
					require.Equal(t, 1, fixture.calls[show])
					require.Zero(t, fixture.calls[outside])
				} else {
					require.Equal(t, 3, found)
					require.Len(t, warnings, 1)
					require.Empty(t, fixture.calls)
				}
			})
		}
	}
}
