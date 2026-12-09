package integration

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/scraper"
	"github.com/Togather-Foundation/server/tests/testhelpers"
	"github.com/stretchr/testify/require"
)

// Exercise extraction's identity policy through the HTTP ingest and Postgres
// attribution path, not just through the scraper's in-memory grouping.
func TestScraperOccurrenceRepeatIngest(t *testing.T) {
	env := setupTestEnv(t)
	key := insertAPIKey(t, env, "scraper-occurrence")
	now := time.Now()
	for _, tc := range []struct {
		name, feed string
		explicit   bool
	}{
		{name: "linsmore", feed: "https://www.linsmoretavern.com/tc-events/"},
		{name: "baby-g", feed: "https://thebabyg.com/", explicit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := scraper.SourceConfig{Name: tc.name, URL: tc.feed, Timezone: "America/Toronto", Selectors: scraper.SelectorConfig{OccurrenceIDFromStart: true}}
			start := testhelpers.FutureTimeAt(30, 19, 0)
			ids := make([]string, 0, 2)
			for i := 0; i < 2; i++ {
				date := start.Add(time.Duration(i) * 2 * time.Hour)
				raw := scraper.RawEvent{Name: fmt.Sprintf("Identity fixture %s", tc.name), URL: tc.feed + "recycled"}
				if tc.explicit {
					raw.ExplicitDate = &scraper.ExplicitDateValues{Date: date.Format("20060102"), DoorsTime: date.Format("3:04PM"), UseDoorsAsStart: true}
				} else {
					raw.StartDate = date.Format("January 2, 2006 3:04 pm")
				}
				input, err := scraper.NormalizeRawEvent(raw, cfg, now)
				require.NoError(t, err)
				payload := syntheticEventFixture(date)
				payload["name"] = input.Name
				payload["startDate"] = input.StartDate
				payload["url"] = input.URL
				payload["source"] = map[string]string{"url": input.Source.URL, "eventId": input.Source.EventID}
				first := postSyntheticEventFixture(t, env.Server, key, payload, http.StatusCreated)
				id := eventIDFromPayload(first)
				require.NotEmpty(t, id)
				replay := postSyntheticEventFixture(t, env.Server, key, payload, http.StatusConflict)
				require.Equal(t, id, eventIDFromPayload(replay))
				ids = append(ids, id)
			}
			require.NotEqual(t, ids[0], ids[1], "same URL with different start times must remain separate events")
		})
	}
}
