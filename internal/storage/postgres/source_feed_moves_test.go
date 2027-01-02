package postgres

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/scraper"
	"github.com/Togather-Foundation/server/tests/testhelpers/clock"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// Test the same path as config sync and scraper ingest against a calendar
// whose old URL redirects to a new URL while retaining upstream IDs.
func TestSourceFeedMovePreservesIngestIdentity(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	const (
		origin        = "https://luma.com/1rg-calendar"
		destination   = "https://luma.com/1rg"
		oldLink       = "https://luma.com/evt-original"
		alternateLink = "https://luma.com/evt-alternate"
		newLink       = "https://luma.com/evt-new"
	)

	configs := NewScraperSourceRepository(pool)
	params := scraper.UpsertParams{Name: "1rg", URL: origin, Schedule: "manual", TrustLevel: 8, License: "CC0-1.0", Enabled: true}
	_, err := configs.SyncConfig(ctx, params)
	require.NoError(t, err)
	var canonicalID string
	require.NoError(t, pool.QueryRow(ctx, "SELECT id FROM sources WHERE feed_url=$1", origin).Scan(&canonicalID))

	start := clock.FutureTime(7)
	repo := NewEventRepository(pool, zerolog.Nop())
	service := events.NewIngestService(repo, "sel.togather.foundation", "America/Toronto", config.ValidationConfig{}, zerolog.Nop())
	ingest := func(feed, upstreamID, name, link string, start time.Time, synthetic bool) *events.IngestResult {
		t.Helper()
		result, err := service.Ingest(ctx, events.EventInput{
			Name: name, Description: "A community gathering in Toronto.",
			StartDate: start.Format(time.RFC3339), EndDate: start.Add(time.Hour).Format(time.RFC3339),
			Location: &events.PlaceInput{Name: "Gathering Hall", AddressLocality: "Toronto", AddressRegion: "ON"},
			Source:   &events.SourceInput{Name: "1rg", URL: feed, EventID: upstreamID, License: "CC0-1.0"},
			URL:      link, Synthetic: synthetic,
		})
		require.NoError(t, err)
		return result
	}

	known := ingest(origin, "evt-known", "Community Gathering", oldLink, start, false)
	fixture := ingest(origin, "evt-known", "Community Gathering", oldLink, start, true)
	renumbered := ingest(origin, "evt-number-before", "Renumbered Gathering", oldLink, start, false)
	crossSource := ingest("https://luma.com/independent-calendar", "evt-independent", "Independent Gathering", oldLink, start, false)
	require.NotEqual(t, known.Event.ULID, fixture.Event.ULID)
	// Simulate old attribution recorded on a lower-trust fragmented source.
	// This also verifies that ingest does not overwrite an existing public
	// link even when the moved source would win a trust-based field update.
	var historicalID string
	require.NoError(t, pool.QueryRow(ctx, `
INSERT INTO sources (name, source_type, base_url, trust_level, license_url, license_type)
VALUES ('Historical 1RG', 'scraper', 'https://luma.com', 2, 'CC0-1.0', 'CC0') RETURNING id
`).Scan(&historicalID))
	_, err = pool.Exec(ctx, "UPDATE event_sources SET source_id=$1 WHERE event_id=$2 OR event_id=$3", historicalID, known.Event.ID, renumbered.Event.ID)
	require.NoError(t, err)

	move := SourceMoveOptions{SourceID: canonicalID, FromURL: origin, ToURL: destination, ObservedUpstreamIDs: []string{"evt-known"}}
	preview, err := MoveSource(ctx, pool, move)
	require.NoError(t, err)
	require.False(t, preview.Applied)
	require.EqualValues(t, 1, preview.ContinuityMatches)
	move.Apply = true
	moved, err := MoveSource(ctx, pool, move)
	require.NoError(t, err)
	require.True(t, moved.Applied)

	params.URL = destination
	_, err = configs.SyncConfig(ctx, params)
	require.NoError(t, err)
	updated := ingest(destination, "evt-known", "Community Gathering Renamed", alternateLink, start, false)
	require.True(t, updated.IsDuplicate)
	require.Equal(t, known.Event.ULID, updated.Event.ULID)
	require.Equal(t, oldLink, updated.Event.PublicURL)
	updatedFixture := ingest(destination, "evt-known", "Community Gathering Fixture", alternateLink, start, true)
	require.Equal(t, fixture.Event.ULID, updatedFixture.Event.ULID)
	require.Equal(t, oldLink, updatedFixture.Event.PublicURL)
	updatedRenumbered := ingest(destination, "evt-number-after", "Renumbered Gathering", alternateLink, start, false)
	require.Equal(t, renumbered.Event.ULID, updatedRenumbered.Event.ULID)
	require.Equal(t, oldLink, updatedRenumbered.Event.PublicURL)
	updatedCrossSource := ingest(destination, "evt-independent-other-source", "Independent Gathering", alternateLink, start, false)
	require.Equal(t, crossSource.Event.ULID, updatedCrossSource.Event.ULID)
	require.Equal(t, alternateLink, updatedCrossSource.Event.PublicURL, "independent-source merges retain the standard trust policy")

	fresh := ingest(destination, "evt-new", "New Community Gathering", newLink, start.AddDate(0, 0, 1), false)
	require.False(t, fresh.IsDuplicate)
	require.Equal(t, newLink, fresh.Event.PublicURL)
	params.URL = origin
	_, err = configs.SyncConfig(ctx, params)
	require.NoError(t, err)
	throughAlias := ingest(origin, "evt-new", "New Community Gathering", newLink, start.AddDate(0, 0, 1), false)
	require.True(t, throughAlias.IsDuplicate)
	require.Equal(t, fresh.Event.ULID, throughAlias.Event.ULID)
	retried, err := MoveSource(ctx, pool, move)
	require.NoError(t, err)
	require.True(t, retried.MoveAlreadyApplied)
	require.False(t, retried.Applied)

	var canonical, base, license string
	var trust int
	var mappings int
	require.NoError(t, pool.QueryRow(ctx, `
SELECT s.feed_url, s.base_url, s.license_type, s.trust_level, count(f.id)
FROM sources s JOIN source_feed_urls f ON f.source_id=s.id AND f.retired_at IS NULL
WHERE s.id=$1 GROUP BY s.id
`, canonicalID).Scan(&canonical, &base, &license, &trust, &mappings))
	require.Equal(t, destination, canonical)
	require.Equal(t, destination, base)
	require.Equal(t, "CC0", license)
	require.Equal(t, 8, trust)
	require.Equal(t, 2, mappings)

	var retained, current int
	require.NoError(t, pool.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE source_id=$2 AND source_url=$3),
       count(*) FILTER (WHERE source_id=$4 AND source_url=$5)
FROM event_sources WHERE event_id=$1
`, known.Event.ID, historicalID, origin, canonicalID, destination).Scan(&retained, &current))
	require.Equal(t, 1, retained)
	require.Equal(t, 1, current)
}

func TestSourceFeedMoveMigrationBackfillsFragmentedIdentity(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	const feed = "https://luma.com/1rg-calendar"
	org := insertOrganization(t, ctx, pool, "Historical Calendar Org")
	place := insertPlace(t, ctx, pool, "Historical Calendar Hall", "Toronto", "ON")
	eventULID := insertEvent(t, ctx, pool, "Historical Calendar Event", "Backfill fixture", org, place, "community", "published", nil, clock.FutureTime(7))
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	migrate := func(direction string) {
		t.Helper()
		sql, err := os.ReadFile(filepath.Join(projectRoot(), DefaultMigrationsPath, "000074_source_feed_moves."+direction+".sql"))
		require.NoError(t, err)
		_, err = tx.Exec(ctx, string(sql))
		require.NoError(t, err)
	}
	migrate("down")
	var canonicalID, fragmentID string
	require.NoError(t, tx.QueryRow(ctx, `
INSERT INTO sources (name, source_type, base_url, feed_url, license_url, license_type)
VALUES ('Canonical Calendar', 'scraper', $1, $1, 'CC0-1.0', 'CC0') RETURNING id
`, feed).Scan(&canonicalID))
	require.NoError(t, tx.QueryRow(ctx, `
INSERT INTO sources (name, source_type, base_url, license_url, license_type)
VALUES ('Historical Calendar', 'scraper', 'https://luma.com', 'CC0-1.0', 'CC0') RETURNING id
`).Scan(&fragmentID))
	_, err = tx.Exec(ctx, `
INSERT INTO event_sources (event_id, source_id, source_url, source_event_id, payload, payload_hash)
SELECT id, $2, $3, 'evt-historical', '{}', 'fixture' FROM events WHERE ulid=$1
`, eventULID, fragmentID, feed+"/")
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `
INSERT INTO source_repair_attribution_archive
  (original_attribution_id, canonical_attribution_id, original_attribution, original_source)
SELECT gen_random_uuid(), es.id, to_jsonb(es) || '{"source_event_id":"evt-archived"}', to_jsonb(s)
FROM event_sources es JOIN sources s ON s.id=es.source_id
WHERE es.source_id=$1
`, fragmentID)
	require.NoError(t, err)
	migrate("up")

	var owner, attributedSource, observedURL, upstreamID, matchedULID string
	require.NoError(t, tx.QueryRow(ctx, `
SELECT i.source_id, es.source_id, es.source_url, i.source_event_id, e.ulid
FROM source_feed_event_identities i
JOIN events e ON e.id=i.event_id
JOIN event_sources es ON es.event_id=e.id
WHERE i.source_event_id='evt-historical'
`).Scan(&owner, &attributedSource, &observedURL, &upstreamID, &matchedULID))
	require.Equal(t, canonicalID, owner)
	require.Equal(t, fragmentID, attributedSource)
	require.Equal(t, feed+"/", observedURL)
	require.Equal(t, "evt-historical", upstreamID)
	require.Equal(t, eventULID, matchedULID)

	_, err = tx.Exec(ctx, "UPDATE events SET synthetic=true WHERE ulid=$1", eventULID)
	require.NoError(t, err)
	repo := &EventRepository{pool: pool, tx: tx, logger: zerolog.Nop()}
	_, err = repo.FindByFeedEventID(ctx, feed, upstreamID, false)
	require.ErrorIs(t, err, events.ErrNotFound)
	match, err := repo.FindByFeedEventID(ctx, feed, upstreamID, true)
	require.NoError(t, err)
	require.Equal(t, eventULID, match.ULID)
	archived, err := repo.FindByFeedEventID(ctx, feed, "evt-archived", true)
	require.NoError(t, err)
	require.Equal(t, eventULID, archived.ULID)
}

func TestSourceFeedRetiredURLRequiresExplicitReassignment(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	const retired = "https://luma.com/previous-calendar"
	repo := NewEventRepository(pool, zerolog.Nop())
	params := events.SourceParamsForFeed("Calendar", retired, "CC0-1.0", 5)
	sourceID, err := repo.GetOrCreateSource(ctx, params)
	require.NoError(t, err)

	// Seed a retired mapping directly because automatic retirement and reuse
	// are outside the move operation. Retain the source at another URL.
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "UPDATE source_feed_urls SET is_canonical=false, retired_at=now() WHERE source_id=$1", sourceID)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, "UPDATE sources SET feed_url='https://luma.com/successor-calendar', base_url='https://luma.com/successor-calendar' WHERE id=$1", sourceID)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))

	_, err = repo.GetOrCreateSource(ctx, params)
	require.ErrorContains(t, err, "requires explicit reassignment")
	// The rollout-compatible trigger also stops a previous binary from
	// registering and inheriting history for a retired URL.
	_, err = pool.Exec(ctx, `
INSERT INTO sources (name, source_type, base_url, feed_url, trust_level, license_url, license_type)
VALUES ('Prior binary', 'scraper', $1, $1, 5, 'CC0-1.0', 'CC0')
`, retired)
	require.ErrorContains(t, err, "feed URL has a retired source owner")

	report, err := PreflightSourcePolicies(ctx, pool, []SourceRepairConfig{{
		Name: "Calendar", URLs: []string{retired}, TrustLevel: 5, License: "CC0-1.0",
	}})
	require.NoError(t, err)
	require.Equal(t, 1, report.Conflicts)
	require.Equal(t, []string{"retired_feed_url"}, report.Entries[0].Conflicts)
}
