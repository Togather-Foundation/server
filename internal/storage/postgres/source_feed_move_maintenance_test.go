package postgres

import (
	"testing"

	"github.com/Togather-Foundation/server/tests/testhelpers/clock"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestSourceFeedMoveMaintenanceKeepsAliases(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	const (
		from    = "https://calendar.example.org/old"
		to      = "https://calendar.example.org/new"
		license = "https://creativecommons.org/publicdomain/zero/1.0/"
	)
	var ownerID string
	require.NoError(t, pool.QueryRow(ctx, `
INSERT INTO sources (name, source_type, feed_url, base_url, trust_level, license_url, license_type)
VALUES ('moving-calendar', 'scraper', $1, $1, 5, $2, 'CC0') RETURNING id
`, from, license).Scan(&ownerID))
	var idleID string
	require.NoError(t, pool.QueryRow(ctx, `
INSERT INTO sources (name, source_type, feed_url, base_url, trust_level, license_url, license_type)
VALUES ('idle-calendar', 'scraper', 'https://calendar.example.org/idle', 'https://calendar.example.org/idle', 5, $1, 'CC0') RETURNING id
`, license).Scan(&idleID))

	_, err := pool.Exec(ctx, `
INSERT INTO source_feed_urls (source_id, feed_url, is_canonical, retired_at)
VALUES ($1, 'https://calendar.example.org/retired-idle', false, now())
`, idleID)
	require.NoError(t, err)

	org := insertOrganization(t, ctx, pool, "Calendar Publisher")
	place := insertPlace(t, ctx, pool, "Calendar venue", "Toronto", "ON")
	eventULID := insertEvent(t, ctx, pool, "Calendar event", "", org, place, "community", "published", nil, clock.FutureTime(2))
	insertFeedAttribution(t, ctx, pool, eventULID, ownerID, from, "event-1")
	move, err := MoveSource(ctx, pool, SourceMoveOptions{
		SourceID: ownerID, FromURL: from, ToURL: to, ObservedUpstreamIDs: []string{"event-1"}, Apply: true,
	})
	require.NoError(t, err)
	require.True(t, move.Applied)

	for _, url := range []string{from, to} {
		cfg := SourceRepairConfig{Name: "moving-calendar", URLs: []string{url}, TrustLevel: 5, License: license}
		report, err := PreflightSourcePolicies(ctx, pool, []SourceRepairConfig{cfg})
		require.NoError(t, err)
		require.Zero(t, report.Conflicts)
		require.Len(t, report.Entries, 1)
		require.Equal(t, ownerID, report.Entries[0].SourceID)
	}
	reconciled, err := ReconcileSources(ctx, pool, SourceRepairOptions{
		Apply:   true,
		Configs: []SourceRepairConfig{{Name: "moving-calendar", URLs: []string{from}, TrustLevel: 5, License: license}},
	})
	require.NoError(t, err)
	require.Empty(t, reconciled.Issues)
	require.Zero(t, reconciled.AttributionsMoved)
	require.Zero(t, reconciled.After.UnregisteredAttributions)
	require.Zero(t, reconciled.After.NoncanonicalAttributions)

	_, err = pool.Exec(ctx, `
INSERT INTO sources (name, source_type, base_url, trust_level, license_url, license_type)
VALUES ('unregistered-orphan', 'scraper', 'https://calendar.example.org/orphan', 5, $1, 'CC0')
`, license)
	require.NoError(t, err)
	pruned, err := PruneEmptySources(ctx, pool, SourceRepairOptions{Apply: true})
	require.NoError(t, err)
	require.EqualValues(t, 1, pruned.Deleted, "empty sources with retained identity records are protected")
	var canonical string
	var activeMappings int
	require.NoError(t, pool.QueryRow(ctx, `
SELECT s.feed_url, count(f.id)
FROM sources s JOIN source_feed_urls f ON f.source_id = s.id AND f.retired_at IS NULL
WHERE s.id = $1 GROUP BY s.id
`, ownerID).Scan(&canonical, &activeMappings))
	require.Equal(t, to, canonical)
	require.Equal(t, 2, activeMappings)
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM source_feed_urls WHERE source_id = $1 AND retired_at IS NOT NULL", idleID).Scan(&activeMappings))
	require.Equal(t, 1, activeMappings)
	var observedURL string
	require.NoError(t, pool.QueryRow(ctx, "SELECT source_url FROM event_sources WHERE source_id = $1", ownerID).Scan(&observedURL))
	require.Equal(t, from, observedURL)
}

func TestSourceFeedMoveIndexedIdentityAndDisputedFallback(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	const (
		from        = "https://calendar.example.org/old-calendar"
		to          = "https://calendar.example.org/new-calendar"
		independent = "https://calendar.example.org/other-calendar"
		sharedID    = "shared"
		retiredID   = "retired"
	)
	ownerID := insertSourceMoveRegistry(t, ctx, pool, "moving-feed", from)
	independentID := insertSourceMoveRegistry(t, ctx, pool, "independent-feed", independent)
	org := insertOrganization(t, ctx, pool, "Calendar Publisher")
	place := insertPlace(t, ctx, pool, "Calendar venue", "Toronto", "ON")
	addEvent := func(name, source, feed, upstream string) string {
		t.Helper()
		id := insertEvent(t, ctx, pool, name, "", org, place, "community", "published", nil, clock.FutureTime(2))
		insertFeedAttribution(t, ctx, pool, id, source, feed, upstream)
		return id
	}
	live := addEvent("Live event", ownerID, from, sharedID)
	retired := addEvent("Retired event", ownerID, from, retiredID)
	other := addEvent("Independent event", independentID, independent, sharedID)
	markRetired := func(id string) {
		t.Helper()
		_, err := pool.Exec(ctx, "UPDATE events SET deleted_at = now(), lifecycle_state = 'deleted' WHERE ulid = $1", id)
		require.NoError(t, err)
	}
	markRetired(retired)
	report, err := MoveSource(ctx, pool, SourceMoveOptions{
		SourceID: ownerID, FromURL: from, ToURL: to, ObservedUpstreamIDs: []string{sharedID}, Apply: true,
	})
	require.NoError(t, err)
	require.True(t, report.Applied)

	repo := NewEventRepository(pool, zerolog.Nop())
	requireMatch := func(feed, upstreamID, want string) {
		t.Helper()
		found, err := repo.FindByFeedEventID(ctx, feed, upstreamID, false)
		require.NoError(t, err)
		require.Equal(t, want, found.ULID)
	}
	requireMatch(to, sharedID, live)
	requireMatch(independent, sharedID, other)
	requireMatch(to, retiredID, retired)

	twin := addEvent("Retired twin", ownerID, from, sharedID)
	markRetired(twin)
	requireMatch(from, sharedID, live)
	audit, err := InspectSourceRegistry(ctx, pool, SourceRepairOptions{})
	require.NoError(t, err)
	require.EqualValues(t, 1, audit.IdentityConflicts)
	require.Zero(t, audit.UnregisteredAttributions)
}
