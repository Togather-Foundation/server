package postgres

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/Togather-Foundation/server/tests/testhelpers/clock"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/require"
)

func TestListReviewSources(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	queries := New(pool)
	venue := insertPlace(t, ctx, pool, "Library", "Toronto", "ON")

	legacyFeed := "https://library.example/legacy"
	legacy := insertSeriesTestSource(t, ctx, pool, "Library", &legacyFeed)
	baseURL := "https://library.example"
	canonicalFeed := "https://library.example/current"
	current := insertSeriesTestSource(t, ctx, pool, "Library", &baseURL)
	_, err := pool.Exec(ctx, "UPDATE sources SET feed_url = $1 WHERE id = $2", canonicalFeed, current)
	require.NoError(t, err)
	empty := insertSeriesTestSource(t, ctx, pool, "Unused", nil)
	outside := insertSeriesTestSource(t, ctx, pool, "Outside", nil)

	weekly := insertSeriesTestEventOnly(t, ctx, pool, "Weekly", venue)
	insertSeriesTestEventSource(t, ctx, pool, weekly.eventID, current)
	// A second provenance URL for the same event must not inflate the count.
	_, err = pool.Exec(ctx, `
		INSERT INTO event_sources (event_id, source_id, source_url, payload, payload_hash)
		VALUES ($1, $2, 'https://library.example/weekly-copy', '{}'::jsonb, 'fixture')
	`, weekly.eventID, current)
	require.NoError(t, err)
	insertSeriesTestEventSource(t, ctx, pool, weekly.eventID, legacy)
	insertSeriesTestOccurrence(t, ctx, pool, weekly.eventID, clock.FutureTimeAt(1, 12, 0), venue, nil)
	insertSeriesTestOccurrence(t, ctx, pool, weekly.eventID, clock.FutureTimeAt(8, 12, 0), venue, nil)
	insertSeriesTestOccurrence(t, ctx, pool, weekly.eventID, clock.FutureTimeAt(15, 12, 0), venue, nil)
	insertSeriesTestEventWithSource(t, ctx, pool, "Another published event", venue, clock.FutureTimeAt(3, 12, 0), current)
	insertSeriesTestEventWithSource(t, ctx, pool, "Outside the window", venue, clock.FutureTimeAt(9, 12, 0), outside)

	unpublished := insertSeriesTestEventOnly(t, ctx, pool, "Unpublished", venue)
	_, err = pool.Exec(ctx, "UPDATE events SET lifecycle_state = 'draft' WHERE id = $1", unpublished.eventID)
	require.NoError(t, err)
	insertSeriesTestEventSource(t, ctx, pool, unpublished.eventID, current)
	insertSeriesTestOccurrence(t, ctx, pool, unpublished.eventID, clock.FutureTimeAt(4, 12, 0), venue, nil)

	params := ListReviewSourcesParams{
		WindowStart: pgtype.Date{Time: clock.FutureTimeAt(1, 12, 0), Valid: true},
		WindowEnd:   pgtype.Date{Time: clock.FutureTimeAt(8, 12, 0), Valid: true},
		PageLimit:   200,
	}
	rows, err := queries.ListReviewSources(ctx, params)
	require.NoError(t, err)
	latest := clock.FutureDate(8)
	want := []ListReviewSourcesRow{
		{ID: legacy, Name: "Library", FeedUrl: legacyFeed, PublishedEventCount: 1, LatestEventDate: latest},
		{ID: current, Name: "Library", FeedUrl: canonicalFeed, PublishedEventCount: 2, LatestEventDate: latest},
	}
	slices.SortFunc(want, func(a, b ListReviewSourcesRow) int {
		return strings.Compare(a.ID, b.ID)
	})
	require.Equal(t, want, rows)

	params.IncludeEmpty = true
	rows, err = queries.ListReviewSources(ctx, params)
	require.NoError(t, err)
	want = append(want, ListReviewSourcesRow{ID: outside, Name: "Outside"}, ListReviewSourcesRow{ID: empty, Name: "Unused"})
	require.Equal(t, want, rows)

	params.PageLimit, params.PageOffset = 2, 1
	rows, err = queries.ListReviewSources(ctx, params)
	require.NoError(t, err)
	require.Equal(t, want[1:3], rows)
}
