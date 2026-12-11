package postgres

import (
	"context"
	"testing"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/federation"
	"github.com/Togather-Foundation/server/tests/testhelpers/clock"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/require"
)

func TestChangeFeedRepositoryListEventChanges(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	queries := New(pool)
	repo := NewChangeFeedRepository(queries)

	org := insertOrganization(t, ctx, pool, "Toronto Arts Org")
	place := insertPlace(t, ctx, pool, "Centennial Park", "Toronto", "ON")
	start := clock.FutureTime(1)
	ulidValue := insertEvent(t, ctx, pool, "Jazz in the Park", "Live jazz", org, place, "music", "published", []string{"jazz"}, start)

	var eventID string
	err := pool.QueryRow(ctx, `SELECT id FROM events WHERE ulid = $1`, ulidValue).Scan(&eventID)
	require.NoError(t, err)

	rows, err := repo.ListEventChanges(ctx, federation.ListEventChangesParams{
		AfterSequence: pgtype.Int8{Int64: 0, Valid: false},
		Limit:         10,
		PublicStates:  events.PublicStates[:],
	})
	require.NoError(t, err)
	require.NotEmpty(t, rows)
	require.Equal(t, ulidValue, rows[0].EventUlid)
}

func TestChangeFeedExcludesNonCC0CurrentEventsAndHistoricalSnapshots(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	repo := NewChangeFeedRepository(New(pool))
	org := insertOrganization(t, ctx, pool, "Arts Group")
	place := insertPlace(t, ctx, pool, "Park", "Toronto", "ON")
	start := clock.FutureTime(1)

	// A row with a previously CC0 snapshot must also be omitted after the
	// event gains a non-CC0 contribution.
	excluded := insertEvent(t, ctx, pool, "Restricted show", "Restricted", org, place, "music", "published", nil, start)
	_, err := pool.Exec(ctx, `UPDATE events SET license_status = 'cc-by' WHERE ulid = $1`, excluded)
	require.NoError(t, err)

	// Even with a CC0 declaration, a contribution carrying an attribution
	// notice cannot be forwarded through a profile that would drop it.
	credited := insertEvent(t, ctx, pool, "Credited show", "Credit required", org, place, "music", "published", nil, start)
	_, err = pool.Exec(ctx, `UPDATE events SET license_attributions = '[{"license":"CC0-1.0","licenseURL":"https://creativecommons.org/publicdomain/zero/1.0/","attributionText":"Local Arts"}]'::jsonb WHERE ulid = $1`, credited)
	require.NoError(t, err)

	// The status alone is insufficient where old rows carry contradictory terms.
	contradictory := insertEvent(t, ctx, pool, "Conflicting show", "Non-CC0 URL", org, place, "music", "published", nil, start)
	_, err = pool.Exec(ctx, `UPDATE events SET license_url = 'https://creativecommons.org/licenses/by/4.0/' WHERE ulid = $1`, contradictory)
	require.NoError(t, err)

	// Conversely, correcting the current license does not make an older
	// snapshot safe to distribute.
	corrected := insertEvent(t, ctx, pool, "Corrected show", "Corrected", org, place, "music", "published", nil, start)
	_, err = pool.Exec(ctx, `UPDATE events SET license_url = 'https://open.toronto.ca/open-data-licence/' WHERE ulid = $1`, corrected)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE events SET license_url = 'https://creativecommons.org/publicdomain/zero/1.0/' WHERE ulid = $1`, corrected)
	require.NoError(t, err)

	rows, err := repo.ListEventChanges(ctx, federation.ListEventChangesParams{
		Limit: 2, PublicStates: events.PublicStates[:],
	})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, corrected, rows[0].EventUlid)
	require.Equal(t, "create", rows[0].Action)
	require.Equal(t, corrected, rows[1].EventUlid)
	require.Equal(t, "update", rows[1].Action)
	require.Contains(t, string(rows[1].Snapshot), `"license_url": "https://creativecommons.org/publicdomain/zero/1.0/"`)
}
