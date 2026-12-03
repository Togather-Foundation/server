package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/tests/testhelpers/clock"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestEventRepositoryListSearchTerms(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	repo := NewEventRepository(pool, zerolog.Nop())
	org := insertOrganization(t, ctx, pool, "Search organizer")
	lat, lon, radius := 43.6532, -79.3832, 1.0
	near := insertPlaceWithCoords(t, ctx, pool, "Search venue", "", "", lat, lon)
	far := insertPlaceWithCoords(t, ctx, pool, "Far search venue", "", "", 45, lon)
	start := clock.FutureTime(10)
	add := func(name, description string, place seededEntity) string {
		return insertEvent(t, ctx, pool, name, description, org, place, "arts", "published", nil, start)
	}
	chess := add("Chess Club", "", near)
	knitting := add("Knitting and Crochet Circle", "", near)
	ai := add("AI Workshop", "Create art together", near)
	add("Wait and See", "She said to start here", near)
	art := add("Art Class", "", near)
	add("AI Art", "", far)

	for _, tc := range []struct {
		query string
		want  []string
	}{
		{query: "chess club", want: []string{chess}},
		{query: "club chess", want: []string{chess}},
		{query: "knitting crochet", want: []string{knitting}},
		{query: "knits, crochet", want: []string{knitting}},
		{query: "AI", want: []string{ai}},
		{query: "AI art", want: []string{ai}},
		{query: "art", want: []string{ai, art}},
		{query: "art workshop", want: []string{ai}},
		{query: "AI chess"},
		{query: "the and"},
		{query: "%_"},
		{query: "' OR 1=1 --"},
		{query: `"chess" -- club`, want: []string{chess}},
	} {
		t.Run(tc.query, func(t *testing.T) {
			for _, filters := range []events.Filters{
				{Query: tc.query, VenueULID: near.ULID, PublicOnly: true},
				{Query: tc.query, Latitude: &lat, Longitude: &lon, RadiusKm: &radius, PublicOnly: true},
			} {
				got, err := repo.List(ctx, filters, events.Pagination{})
				require.NoError(t, err)
				var ids []string
				for _, event := range got.Events {
					ids = append(ids, event.ULID)
				}
				require.Equal(t, tc.want, ids)
			}
		})
	}
}

func TestEventRepositoryListSearchTimeout(t *testing.T) {
	pool, _ := setupPostgres(t, t.Context())
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	lock, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = lock.Rollback(t.Context()) }()
	_, err = lock.Exec(ctx, "LOCK TABLE events IN ACCESS EXCLUSIVE MODE")
	require.NoError(t, err)

	cfg := pool.Config()
	cfg.MaxConns = 1
	searchPool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer searchPool.Close()
	repo := NewEventRepository(searchPool, zerolog.Nop())
	repo.searchTimeoutMillis = 50

	// A search in an existing transaction should recover from the cancellation
	// and restore the caller's timeout when the savepoint is rolled back.
	txRepo, tx, err := repo.BeginTx(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(t.Context()) }()
	_, err = txRepo.List(ctx, events.Filters{Query: "AI"}, events.Pagination{})
	require.ErrorIs(t, err, events.ErrSearchTimeout)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "57014", pgErr.Code)
	var timeout string
	require.NoError(t, txRepo.(*EventRepository).tx.QueryRow(ctx, "SHOW statement_timeout").Scan(&timeout))
	require.Equal(t, "0", timeout)
	require.NoError(t, tx.Commit(ctx))

	// Also check the ordinary pool path releases its only connection for reuse.
	_, err = repo.List(ctx, events.Filters{Query: "AI"}, events.Pagination{})
	require.ErrorIs(t, err, events.ErrSearchTimeout)
	require.NoError(t, searchPool.QueryRow(ctx, "SHOW statement_timeout").Scan(&timeout))
	require.Equal(t, "0", timeout)
}
