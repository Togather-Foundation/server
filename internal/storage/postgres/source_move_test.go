package postgres

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/Togather-Foundation/server/tests/testhelpers/clock"
)

func TestSourceMove_PreviewApplyAndRetry(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	const (
		origin      = "https://luma.com/1rg-calendar"
		destination = "https://luma.com/1rg"
		deadLink    = "https://luma.com/old-event"
		newLink     = "https://luma.com/new-event"
		workingLink = "https://luma.com/another-event"
		noIDLink    = "https://luma.com/without-id"
	)
	id := insertSourceMoveRegistry(t, ctx, pool, "1rg", origin)
	org := insertOrganization(t, ctx, pool, "1RG")
	place := insertPlace(t, ctx, pool, "1RG Venue", "Toronto", "ON")
	repairULID := insertEvent(t, ctx, pool, "Needs link repair", "", org, place, "community", "published", nil, clock.FutureTime(2))
	workingULID := insertEvent(t, ctx, pool, "Working link", "", org, place, "community", "published", nil, clock.FutureTime(2))
	noIDULID := insertEvent(t, ctx, pool, "Missing upstream ID", "", org, place, "community", "published", nil, clock.FutureTime(2))
	insertFeedAttribution(t, ctx, pool, noIDULID, id, origin, "")
	insertFeedAttribution(t, ctx, pool, repairULID, id, origin+"/?view=1", "evt-old")
	insertFeedAttribution(t, ctx, pool, workingULID, id, origin, "evt-working")
	_, err := pool.Exec(ctx, "UPDATE events SET public_url = $1 WHERE ulid = $2", deadLink, repairULID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, "UPDATE events SET public_url = $1 WHERE ulid = $2", workingLink, workingULID)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, "UPDATE events SET public_url = $1 WHERE ulid = $2", noIDLink, noIDULID)
	require.NoError(t, err)

	input := SourceMoveOptions{
		SourceID: id, FromURL: origin, ToURL: destination,
		ObservedUpstreamIDs: []string{"evt-old", "evt-old", "evt-new"},
		Repairs: []SourceMoveLinkRepair{{
			EventULID: repairULID, SourceEventID: "evt-old", OldURL: deadLink, NewURL: newLink,
			OldHTTPStatus: 410, ReplacementVerified: true,
		}},
	}
	preview, err := MoveSource(ctx, pool, input)
	require.NoError(t, err)
	require.False(t, preview.Applied)
	require.Equal(t, origin, preview.CanonicalURL)
	require.Equal(t, 2, preview.ContinuitySamples)
	require.EqualValues(t, 1, preview.ContinuityMatches)
	require.Len(t, preview.ProposedRepairs, 1)
	require.ElementsMatch(t, []SourceMoveLinkResult{
		{EventULID: workingULID, OldURL: workingLink},
		{EventULID: noIDULID, OldURL: noIDLink},
	}, preview.ActiveLinksUnassessed)

	var canonical, visibleLink string
	require.NoError(t, pool.QueryRow(ctx, "SELECT feed_url FROM sources WHERE id = $1", id).Scan(&canonical))
	require.Equal(t, origin, canonical)
	require.NoError(t, pool.QueryRow(ctx, "SELECT public_url FROM events WHERE ulid = $1", repairULID).Scan(&visibleLink))
	require.Equal(t, deadLink, visibleLink)

	input.Apply = true
	applied, err := MoveSource(ctx, pool, input)
	require.NoError(t, err)
	require.True(t, applied.Applied)
	require.Equal(t, id, applied.DestinationOwner)
	require.Equal(t, destination, applied.CanonicalURL)
	require.Len(t, applied.AppliedLinkRepairs, 1)
	require.NoError(t, pool.QueryRow(ctx, "SELECT public_url FROM events WHERE ulid = $1", repairULID).Scan(&visibleLink))
	require.Equal(t, newLink, visibleLink)
	require.NoError(t, pool.QueryRow(ctx, "SELECT public_url FROM events WHERE ulid = $1", workingULID).Scan(&visibleLink))
	require.Equal(t, workingLink, visibleLink)

	var base, license string
	var trust, mappings int
	require.NoError(t, pool.QueryRow(ctx, "SELECT feed_url, base_url, trust_level, license_type FROM sources WHERE id = $1", id).Scan(&canonical, &base, &trust, &license))
	require.Equal(t, destination, canonical)
	require.Equal(t, destination, base)
	require.Equal(t, 8, trust)
	require.Equal(t, "CC-BY", license)
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM source_feed_urls WHERE source_id = $1 AND retired_at IS NULL", id).Scan(&mappings))
	require.Equal(t, 2, mappings)

	var observedFeed, recordedOldLink string
	require.NoError(t, pool.QueryRow(ctx, "SELECT source_url FROM event_sources WHERE source_id = $1 AND source_event_id = 'evt-old'", id).Scan(&observedFeed))
	require.Equal(t, origin+"/?view=1", observedFeed)
	require.NoError(t, pool.QueryRow(ctx, "SELECT old_url FROM source_feed_event_link_repairs WHERE source_id = $1 AND old_http_status = 410", id).Scan(&recordedOldLink))
	require.Equal(t, deadLink, recordedOldLink)

	retry, err := MoveSource(ctx, pool, input)
	require.NoError(t, err)
	require.True(t, retry.MoveAlreadyApplied)
	require.False(t, retry.Applied)
	require.Len(t, retry.PreviouslyAppliedLinks, 1)
	var moves, repairs int
	require.NoError(t, pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM source_feed_moves), (SELECT count(*) FROM source_feed_event_link_repairs)").Scan(&moves, &repairs))
	require.Equal(t, 1, moves)
	require.Equal(t, 1, repairs)
}

func TestSourceMove_RechecksDestinationAndCuratorEdits(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	const (
		origin = "https://example.org/calendar"
		target = "https://example.org/events"
	)
	id := insertSourceMoveRegistry(t, ctx, pool, "example", origin)
	input := SourceMoveOptions{SourceID: id, FromURL: origin, ToURL: target}
	_, err := MoveSource(ctx, pool, input)
	require.NoError(t, err)

	owner := insertSourceMoveRegistry(t, ctx, pool, "other feed", target)
	input.Apply = true
	report, err := MoveSource(ctx, pool, input)
	require.ErrorIs(t, err, ErrSourceMoveBlocked)
	require.Equal(t, owner, report.DestinationOwner)
	require.Equal(t, origin, report.CanonicalURL)
	require.False(t, report.Applied)

	input.ToURL = "https://example.org/replacement"
	org := insertOrganization(t, ctx, pool, "Publisher")
	place := insertPlace(t, ctx, pool, "Hall", "Toronto", "ON")
	ulid := insertEvent(t, ctx, pool, "Event", "", org, place, "community", "published", nil, clock.FutureTime(2))
	insertFeedAttribution(t, ctx, pool, ulid, id, origin, "evt-1")
	oldLink := "https://example.org/old"
	_, err = pool.Exec(ctx, "UPDATE events SET public_url = $1 WHERE ulid = $2", oldLink, ulid)
	require.NoError(t, err)
	input.Repairs = []SourceMoveLinkRepair{{
		EventULID: ulid, SourceEventID: "evt-1", OldURL: oldLink, NewURL: "https://example.org/new",
		OldHTTPStatus: 404, ReplacementVerified: true,
	}}
	input.Apply = false
	report, err = MoveSource(ctx, pool, input)
	require.NoError(t, err)
	require.Len(t, report.ProposedRepairs, 1)

	curatedLink := "https://example.org/edit"
	_, err = pool.Exec(ctx, "UPDATE events SET public_url = $1 WHERE ulid = $2", curatedLink, ulid)
	require.NoError(t, err)
	input.Apply = true
	report, err = MoveSource(ctx, pool, input)
	require.ErrorIs(t, err, ErrSourceMoveBlocked)
	require.Equal(t, origin, report.CanonicalURL)
	require.Len(t, report.UnresolvedLinkRepairs, 1)
	require.Contains(t, report.UnresolvedLinkRepairs[0].Reason, "differs")
	var visibleLink string
	require.NoError(t, pool.QueryRow(ctx, "SELECT public_url FROM events WHERE ulid = $1", ulid).Scan(&visibleLink))
	require.Equal(t, curatedLink, visibleLink)
	var length int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM source_feed_moves").Scan(&length))
	require.Zero(t, length)
}

func TestSourceMove_ConflictingHistoricalEventIdentitiesBlockApply(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	const origin = "https://example.org/calendar"
	id := insertSourceMoveRegistry(t, ctx, pool, "example", origin)
	org := insertOrganization(t, ctx, pool, "Publisher")
	place := insertPlace(t, ctx, pool, "Hall", "Toronto", "ON")
	eventA := insertEvent(t, ctx, pool, "First", "", org, place, "community", "published", nil, clock.FutureTime(2))
	eventB := insertEvent(t, ctx, pool, "Second", "", org, place, "community", "published", nil, clock.FutureTime(2))
	insertFeedAttribution(t, ctx, pool, eventA, id, origin, "evt-1")
	insertFeedAttribution(t, ctx, pool, eventB, id, origin, "evt-1")

	report, err := MoveSource(ctx, pool, SourceMoveOptions{SourceID: id, FromURL: origin, ToURL: "https://example.org/new", Apply: true})
	require.ErrorIs(t, err, ErrSourceMoveBlocked)
	require.Equal(t, origin, report.CanonicalURL)
	require.Len(t, report.IdentityConflicts, 1)
	require.ElementsMatch(t, []string{eventA, eventB}, report.IdentityConflicts[0].EventUlids)
}

func insertSourceMoveRegistry(t *testing.T, ctx context.Context, pool *pgxpool.Pool, name, feedURL string) string {
	t.Helper()
	var id string
	require.NoError(t, pool.QueryRow(ctx, `
INSERT INTO sources (name, base_url, feed_url, source_type, trust_level, license_url, license_type)
VALUES ($1, $2, $2, 'scraper', 8, 'https://creativecommons.org/licenses/by/4.0/', 'CC-BY')
RETURNING id::text`, name, feedURL).Scan(&id))
	return id
}

func TestSourceMove_RejectsUnclaimedHistoricalDestinationAndStaleOrigin(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	const origin = "https://example.org/calendar"
	id := insertSourceMoveRegistry(t, ctx, pool, "example", origin)
	org := insertOrganization(t, ctx, pool, "Publisher")
	place := insertPlace(t, ctx, pool, "Hall", "Toronto", "ON")
	event := insertEvent(t, ctx, pool, "Historical event", "", org, place, "community", "published", nil, clock.FutureTime(2))
	insertFeedAttribution(t, ctx, pool, event, id, "https://example.org/history/?view=old", "evt-history")

	input := SourceMoveOptions{SourceID: id, FromURL: origin, ToURL: "https://example.org/history", Apply: true}
	report, err := MoveSource(ctx, pool, input)
	require.ErrorIs(t, err, ErrSourceMoveBlocked)
	require.Empty(t, report.DestinationOwner)
	require.Contains(t, report.Blockers, "unclaimed destination has historical attribution or registry rows")

	firstDestination := "https://example.org/first"
	input.ToURL = firstDestination
	report, err = MoveSource(ctx, pool, input)
	require.NoError(t, err)
	require.True(t, report.Applied)
	require.Zero(t, report.ContinuitySamples)
	require.Zero(t, report.ContinuityMatches)

	input.ToURL = "https://example.org/second"
	report, err = MoveSource(ctx, pool, input)
	require.ErrorIs(t, err, ErrSourceMoveBlocked)
	require.Equal(t, firstDestination, report.CanonicalURL)
	require.Contains(t, report.Blockers, "the canonical URL differs from the requested origin")
}

func TestSourceMove_OnlyOneConcurrentMoveClaimsDestination(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	const destination = "https://example.org/destination"
	start := make(chan struct{})
	finished := make(chan error, 2)
	for _, feed := range []string{"first", "second"} {
		origin := "https://example.org/" + feed
		id := insertSourceMoveRegistry(t, ctx, pool, feed, origin)
		go func() {
			<-start
			_, err := MoveSource(ctx, pool, SourceMoveOptions{SourceID: id, FromURL: origin, ToURL: destination, Apply: true})
			finished <- err
		}()
	}
	close(start)
	errs := []error{<-finished, <-finished}
	successes, blocked := 0, 0
	for _, err := range errs {
		if err == nil {
			successes++
			continue
		}
		require.ErrorIs(t, err, ErrSourceMoveBlocked)
		blocked++
	}
	require.Equal(t, 1, successes)
	require.Equal(t, 1, blocked)
	var claims int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM source_feed_moves WHERE to_url = $1", destination).Scan(&claims))
	require.Equal(t, 1, claims)
}

func TestSourceMove_RejectsEndedAndUnverifiedLinkRepairs(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	const origin = "https://example.org/calendar"
	id := insertSourceMoveRegistry(t, ctx, pool, "example", origin)
	org := insertOrganization(t, ctx, pool, "Publisher")
	place := insertPlace(t, ctx, pool, "Hall", "Toronto", "ON")
	event := insertEvent(t, ctx, pool, "Ended event", "", org, place, "community", "published", nil, clock.PastTime(2))
	insertFeedAttribution(t, ctx, pool, event, id, origin, "evt-ended")
	oldLink := "https://example.org/ended"
	_, err := pool.Exec(ctx, "UPDATE events SET public_url = $1 WHERE ulid = $2", oldLink, event)
	require.NoError(t, err)
	input := SourceMoveOptions{
		SourceID: id, FromURL: origin, ToURL: "https://example.org/new", Apply: true,
		Repairs: []SourceMoveLinkRepair{{
			EventULID: event, SourceEventID: "evt-ended", OldURL: oldLink, NewURL: "https://example.org/archive",
			OldHTTPStatus: 404, ReplacementVerified: true,
		}},
	}
	report, err := MoveSource(ctx, pool, input)
	require.ErrorIs(t, err, ErrSourceMoveBlocked)
	require.Equal(t, origin, report.CanonicalURL)
	require.Len(t, report.UnresolvedLinkRepairs, 1)
	require.Contains(t, report.UnresolvedLinkRepairs[0].Reason, "ended")

	input.Repairs[0].ReplacementVerified = false
	_, err = MoveSource(ctx, pool, input)
	require.ErrorContains(t, err, "requires a verified replacement")

	var moves, repairs int
	require.NoError(t, pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM source_feed_moves), (SELECT count(*) FROM source_feed_event_link_repairs)").Scan(&moves, &repairs))
	require.Zero(t, moves)
	require.Zero(t, repairs)
}

func TestSourceMoveReportRedactsURLSecrets(t *testing.T) {
	require.Equal(t, "https://example.org/calendar/", publicLinkForSourceMoveReport("https://operator:secret@example.org/calendar/?key=secret#private"))
	require.Empty(t, publicLinkForSourceMoveReport("https://broken.example/%"))
	input := SourceMoveOptions{
		SourceID: "f4ba4986-5805-418d-b469-b55fa5228374",
		FromURL:  "https://example.org/calendar?key=secret",
		ToURL:    "https://example.org/new/#private",
	}
	require.NoError(t, normalizeSourceMove(&input))
	require.Equal(t, "https://example.org/calendar", input.FromURL)
	require.Equal(t, "https://example.org/new", input.ToURL)
	input.ToURL = "https://operator:secret@example.org/new"
	err := normalizeSourceMove(&input)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "secret")
}

func TestSourceMove_AllDayLinkRepairStaysActiveThroughLocalEndDate(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	const origin = "https://example.org/calendar"
	id := insertSourceMoveRegistry(t, ctx, pool, "example", origin)
	org := insertOrganization(t, ctx, pool, "Publisher")
	place := insertPlace(t, ctx, pool, "Hall", "Toronto", "ON")

	repairs := make([]SourceMoveLinkRepair, 0, 2)
	for daysAgo, name := range []string{"ends today", "ended yesterday"} {
		event := insertEvent(t, ctx, pool, name, "", org, place, "community", "published", nil, clock.FutureTime(2))
		oldLink := "https://example.org/old/" + event
		_, err := pool.Exec(ctx, "UPDATE events SET public_url = $1 WHERE ulid = $2", oldLink, event)
		require.NoError(t, err)
		insertFeedAttribution(t, ctx, pool, event, id, origin, event)
		_, err = pool.Exec(ctx, `
UPDATE event_occurrences SET is_all_day = TRUE, timezone = 'America/Toronto',
  start_time = ((statement_timestamp() AT TIME ZONE 'America/Toronto')::date - ($1::integer + 1))::timestamp AT TIME ZONE 'America/Toronto',
  end_time = ((statement_timestamp() AT TIME ZONE 'America/Toronto')::date - $1::integer)::timestamp AT TIME ZONE 'America/Toronto'
WHERE event_id = (SELECT id FROM events WHERE ulid = $2)`, daysAgo, event)
		require.NoError(t, err)
		repairs = append(repairs, SourceMoveLinkRepair{
			EventULID: event, SourceEventID: event, OldURL: oldLink, NewURL: "https://example.org/new/" + event,
			OldHTTPStatus: 404, ReplacementVerified: true,
		})
	}
	input := SourceMoveOptions{SourceID: id, FromURL: origin, ToURL: "https://example.org/new"}
	report, err := MoveSource(ctx, pool, input)
	require.NoError(t, err)
	require.Len(t, report.ActiveLinksUnassessed, 1)
	require.Equal(t, repairs[0].EventULID, report.ActiveLinksUnassessed[0].EventULID)

	input.Repairs = repairs
	report, err = MoveSource(ctx, pool, input)
	require.ErrorIs(t, err, ErrSourceMoveBlocked)
	require.Len(t, report.ProposedRepairs, 1)
	require.Equal(t, repairs[0].EventULID, report.ProposedRepairs[0].EventULID)
	require.Len(t, report.UnresolvedLinkRepairs, 1)
	require.Equal(t, repairs[1].EventULID, report.UnresolvedLinkRepairs[0].EventULID)

	input.Repairs = repairs[:1]
	input.Apply = true
	report, err = MoveSource(ctx, pool, input)
	require.NoError(t, err)
	require.Len(t, report.AppliedLinkRepairs, 1)
	var visibleLink string
	require.NoError(t, pool.QueryRow(ctx, "SELECT public_url FROM events WHERE ulid = $1", repairs[0].EventULID).Scan(&visibleLink))
	require.Equal(t, repairs[0].NewURL, visibleLink)
	require.NoError(t, pool.QueryRow(ctx, "SELECT public_url FROM events WHERE ulid = $1", repairs[1].EventULID).Scan(&visibleLink))
	require.Equal(t, repairs[1].OldURL, visibleLink)
}
