package postgres

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/tests/testhelpers/clock"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestConsolidateSeriesSourceSuppression(t *testing.T) {
	const code = "cross_week_series_companion"
	const name = "Library Craft Workshop"
	const baseURL = "https://toronto.togather.foundation"
	cases := []struct {
		name                string
		canonicalSources    []string
		companionSources    []string
		wantCanonicalReview bool
		wantCompanionReview bool
		create              bool
	}{
		{"canonical suppressed", []string{"suppressed"}, []string{"regular"}, false, true, false},
		{"companion suppressed", []string{"regular"}, []string{"suppressed"}, true, false, false},
		{"all sources suppress", []string{"suppressed", "also-suppressed"}, []string{"suppressed", "also-suppressed"}, false, false, false},
		{"secondary feed URL suppresses", []string{"secondary"}, []string{"secondary"}, false, false, false},
		{"mixed sources allow", []string{"suppressed", "regular"}, []string{"suppressed", "regular"}, true, true, false},
		{"unknown source allows", []string{"suppressed", "unknown"}, []string{"suppressed", "unknown"}, true, true, false},
		{"create canonical suppressed", []string{"suppressed"}, []string{"regular"}, false, true, true},
		{"create companion suppressed", []string{"regular"}, []string{"suppressed"}, true, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			pool, _ := setupPostgres(t, ctx)
			repo := NewEventRepository(pool, zerolog.Nop())
			venue := insertPlace(t, ctx, pool, "Craft Library Room", "Toronto", "ON")
			org := insertOrganization(t, ctx, pool, "Craft Library")
			start := clock.FutureTime(40)
			feeds := map[string]string{}
			sources := map[string]string{}
			for _, label := range []string{"suppressed", "also-suppressed", "regular", "unknown", "secondary"} {
				feed := "https://library.example.org/" + label
				feeds[label] = feed
				id, err := repo.GetOrCreateSource(ctx, events.SourceParamsForFeed(label, feed, "CC0", 5))
				require.NoError(t, err)
				sources[label] = id
				if label != "unknown" {
					suppression := []string{}
					if label != "regular" {
						suppression = []string{code}
					}
					primaryURL := feed
					urls := []string{}
					if label == "secondary" {
						primaryURL = "https://library.example.org/primary"
						urls = []string{primaryURL, feed + "/?view=calendar#events"}
					}
					_, err := pool.Exec(ctx, `INSERT INTO scraper_sources(name,url,urls,trust_level,license,suppress_review_warnings)
						VALUES ($1,$2,$3,5,'CC0',$4)`, label, primaryURL, urls, suppression)
					require.NoError(t, err)
				}
			}
			seed := func(eventName string, at time.Time, attributed []string) *events.Event {
				t.Helper()
				ulid := insertEvent(t, ctx, pool, eventName, "Make crafts together at the library.", org, venue, "arts", "published", nil, at)
				event, err := repo.GetByULID(ctx, ulid)
				require.NoError(t, err)
				for _, label := range attributed {
					insertSeriesTestEventSource(t, ctx, pool, event.ID, sources[label])
				}
				return event
			}
			companion := seed(name, start.AddDate(0, 0, 7), tc.companionSources)
			retired := seed("Retired Craft Workshop", start, nil)
			// A suppressed companion with an existing pending warning must not
			// have its row replaced as a side effect of consolidation.
			const existingWarnings = `[{"field":"description","code":"missing_description","message":"keep this warning"}]`
			if tc.name == "companion suppressed" {
				_, err := repo.CreateReviewQueueEntry(ctx, events.ReviewQueueCreateParams{
					EventID: companion.ID, OriginalPayload: []byte("{}"), NormalizedPayload: []byte("{}"),
					Warnings: []byte(existingWarnings), EventStartTime: companion.Occurrences[0].StartTime,
				})
				require.NoError(t, err)
				_, err = pool.Exec(ctx, "UPDATE events SET lifecycle_state='pending_review' WHERE id=$1", companion.ID)
				require.NoError(t, err)
			}
			// A stale third-party link owned by a suppressed source is likewise
			// left untouched, even when its former companion is retired.
			var thirdParty *events.Event
			var thirdPartyWarnings []byte
			var thirdPartyReviewID int
			if tc.name == "all sources suppress" {
				thirdParty = seed("Unrelated Library Workshop", start.AddDate(0, 0, 28), []string{"suppressed"})
				var err error
				thirdPartyWarnings, err = json.Marshal([]events.ValidationWarning{{
					Field: "name", Code: code, Message: "historical link",
					Details: map[string]any{"companion_ulid": retired.ULID},
				}})
				require.NoError(t, err)
				entry, err := repo.CreateReviewQueueEntry(ctx, events.ReviewQueueCreateParams{
					EventID: thirdParty.ID, OriginalPayload: []byte("{}"), NormalizedPayload: []byte("{}"),
					Warnings: thirdPartyWarnings, EventStartTime: thirdParty.Occurrences[0].StartTime,
				})
				require.NoError(t, err)
				thirdPartyReviewID = entry.ID
				_, err = pool.Exec(ctx, "UPDATE events SET lifecycle_state='pending_review' WHERE id=$1", thirdParty.ID)
				require.NoError(t, err)
			}
			params := events.ConsolidateParams{Retire: []string{retired.ULID}}
			if tc.create {
				label := tc.canonicalSources[0]
				params.Event = &events.EventInput{
					Name: name, Description: "Make crafts together at the library.", StartDate: start.Format(time.RFC3339),
					EndDate:  start.Add(time.Hour).Format(time.RFC3339),
					Location: &events.PlaceInput{Name: "Craft Library Room", AddressLocality: "Toronto", AddressRegion: "ON"},
					Source:   &events.SourceInput{Name: label, URL: feeds[label], EventID: "canonical", License: "CC0"},
				}
			} else {
				params.EventULID = seed(name, start, tc.canonicalSources).ULID
			}
			admin := events.NewAdminService(repo, false, "UTC", config.ValidationConfig{}, baseURL, zerolog.Nop())
			result, err := admin.Consolidate(ctx, params)
			require.NoError(t, err)
			checkConsolidatedSeriesWarning(t, result.Warnings, companion.ULID)
			require.Equal(t, tc.wantCanonicalReview, result.NeedsReview)
			check := func(ulid, other string, wantReview bool) {
				t.Helper()
				entry, err := repo.GetReviewByEventUlid(ctx, ulid)
				event, eventErr := repo.GetByULID(ctx, ulid)
				require.NoError(t, eventErr)
				if !wantReview {
					require.NoError(t, err)
					require.Nil(t, entry)
					require.Equal(t, "published", event.LifecycleState)
					return
				}
				require.NoError(t, err)
				require.Equal(t, "pending", entry.Status)
				require.Equal(t, "pending_review", event.LifecycleState)
				var warnings []events.ValidationWarning
				require.NoError(t, json.Unmarshal(entry.Warnings, &warnings))
				checkConsolidatedSeriesWarning(t, warnings, other)
			}
			check(result.Event.ULID, companion.ULID, tc.wantCanonicalReview)
			if thirdParty != nil {
				entry, err := repo.GetReviewByEventUlid(ctx, thirdParty.ULID)
				require.NoError(t, err)
				require.Equal(t, thirdPartyReviewID, entry.ID)
				require.Equal(t, "pending", entry.Status)
				require.JSONEq(t, string(thirdPartyWarnings), string(entry.Warnings))
			}
			if tc.name == "companion suppressed" {
				entry, err := repo.GetReviewByEventUlid(ctx, companion.ULID)
				require.NoError(t, err)
				require.Equal(t, "pending", entry.Status)
				require.JSONEq(t, existingWarnings, string(entry.Warnings))
				stored, err := repo.GetByULID(ctx, companion.ULID)
				require.NoError(t, err)
				require.Equal(t, "pending_review", stored.LifecycleState)
			} else {
				check(companion.ULID, result.Event.ULID, tc.wantCompanionReview)
			}
		})
	}
}
