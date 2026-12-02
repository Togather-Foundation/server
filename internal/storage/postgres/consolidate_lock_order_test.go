package postgres

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConsolidate_OverlappingRetireSetsRollBackOnContention(t *testing.T) {
	const baseURL = "https://toronto.togather.foundation"
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	repo := NewEventRepository(pool, zerolog.Nop())
	retireVenue := insertPlace(t, ctx, pool, "Retire Venue", "Toronto", "ON")
	sharedFirst := upsertTestEvent(t, ctx, repo, retireVenue, "pending_review")
	sharedSecond := upsertTestEvent(t, ctx, repo, retireVenue, "pending_review")
	if sharedSecond.ID < sharedFirst.ID {
		sharedFirst, sharedSecond = sharedSecond, sharedFirst
	}

	const originalPayload = `{"name":"original"}`
	const pendingWarning = `[{"field":"description","code":"missing_description","message":"review fixture"}]`
	const duplicateWarning = `[{"field":"name","code":"near_duplicate_of_new_event","message":"review fixture"}]`
	addReview := func(event *events.Event, warnings string, duplicateOf *string) int {
		t.Helper()
		entry, err := repo.CreateReviewQueueEntry(ctx, events.ReviewQueueCreateParams{
			EventID:            event.ID,
			OriginalPayload:    []byte(originalPayload),
			NormalizedPayload:  []byte(originalPayload),
			Warnings:           []byte(warnings),
			EventStartTime:     reviewQueueStart(),
			DuplicateOfEventID: duplicateOf,
		})
		require.NoError(t, err)
		return entry.ID
	}

	firstReview := addReview(sharedFirst, pendingWarning, nil)
	secondReview := addReview(sharedSecond, pendingWarning, nil)
	type attempt struct {
		canonical       *events.Event
		exclusive       *events.Event
		canonicalReview int
		exclusiveReview int
		params          events.ConsolidateParams
	}
	attempts := make([]attempt, 2)
	for i, name := range []string{"First Canonical", "Second Canonical"} {
		venue := insertPlace(t, ctx, pool, name+" Venue", "Toronto", "ON")
		canonical := upsertTestEvent(t, ctx, repo, venue, "pending_review")
		exclusive := upsertTestEvent(t, ctx, repo, retireVenue, "pending_review")
		retire := []string{sharedFirst.ULID, sharedSecond.ULID, exclusive.ULID}
		if i == 1 {
			retire[0], retire[2] = retire[2], retire[0]
		}
		attempts[i] = attempt{
			canonical:       canonical,
			exclusive:       exclusive,
			canonicalReview: addReview(canonical, duplicateWarning, &sharedFirst.ID),
			exclusiveReview: addReview(exclusive, pendingWarning, nil),
			params: events.ConsolidateParams{
				EventULID: canonical.ULID,
				Event:     &events.EventInput{Name: name},
				Retire:    retire,
			},
		}
	}

	// Block both requests on their shared events before either can retire them.
	// Releasing the lock lets one commit. The next request must reject its stale
	// plan when it reads the locked events again.
	blocker, blockerTx, err := repo.BeginTx(ctx)
	require.NoError(t, err)
	opCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	var workers sync.WaitGroup
	defer func() {
		cancel()
		_ = blockerTx.Rollback(ctx)
		workers.Wait()
	}()
	require.NoError(t, blocker.LockEventForUpdate(ctx, sharedFirst.ID))

	admin := events.NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{
		MaxEventNameLength: 500,
	}, baseURL, zerolog.Nop())
	type outcome struct {
		attempt
		result *events.ConsolidateResult
		err    error
	}
	outcomes := make(chan outcome, len(attempts))
	for _, request := range attempts {
		workers.Go(func() {
			result, err := admin.Consolidate(opCtx, request.params)
			outcomes <- outcome{attempt: request, result: result, err: err}
		})
	}
	require.EventuallyWithT(t, func(state *assert.CollectT) {
		var waiting int
		err := pool.QueryRow(opCtx, `
SELECT count(*)
  FROM pg_stat_activity
 WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting)
		if assert.NoError(state, err) {
			assert.Equal(state, len(attempts), waiting)
		}
	}, 5*time.Second, 10*time.Millisecond, "both consolidations must reach their shared event locks")
	require.NoError(t, blockerTx.Rollback(ctx))

	winner, loser := <-outcomes, <-outcomes
	if winner.err != nil {
		winner, loser = loser, winner
	}
	require.NoError(t, winner.err)
	require.NotNil(t, winner.result)
	require.ErrorIs(t, loser.err, events.ErrRetryable)
	require.ErrorContains(t, loser.err, "was deleted concurrently")
	require.Nil(t, loser.result)
	require.Equal(t, winner.canonical.ULID, winner.result.Event.ULID)
	require.ElementsMatch(t, winner.params.Retire, winner.result.Retired)
	require.ElementsMatch(t, []int{winner.canonicalReview, winner.exclusiveReview, firstReview, secondReview}, winner.result.ReviewEntriesDismissed)

	checkEvent := func(event *events.Event, name, lifecycle string, occurrences, reviewID int, reviewStatus string) *events.ReviewQueueEntry {
		t.Helper()
		stored, err := repo.GetByULID(ctx, event.ULID)
		require.NoError(t, err)
		require.Equal(t, name, stored.Name, event.ULID)
		require.Equal(t, lifecycle, stored.LifecycleState, event.ULID)
		require.Len(t, stored.Occurrences, occurrences, event.ULID)
		entry, err := repo.GetReviewByEventUlid(ctx, event.ULID)
		require.NoError(t, err)
		require.Equal(t, reviewID, entry.ID, event.ULID)
		require.Equal(t, reviewStatus, entry.Status, event.ULID)
		return entry
	}
	winningEntry := checkEvent(winner.canonical, winner.params.Event.Name, "published", 1, winner.canonicalReview, "approved")
	require.Nil(t, winningEntry.DuplicateOfEventID)
	require.JSONEq(t, `[]`, string(winningEntry.Warnings))

	losingEntry := checkEvent(loser.canonical, loser.canonical.Name, "pending_review", 1, loser.canonicalReview, "pending")
	require.JSONEq(t, originalPayload, string(losingEntry.NormalizedPayload))
	require.JSONEq(t, duplicateWarning, string(losingEntry.Warnings))
	require.Equal(t, &sharedFirst.ID, losingEntry.DuplicateOfEventID)
	checkEvent(loser.exclusive, loser.exclusive.Name, "pending_review", 1, loser.exclusiveReview, "pending")
	_, err = repo.GetTombstoneByEventID(ctx, loser.exclusive.ID)
	require.ErrorIs(t, err, events.ErrNotFound)

	checkEvent(sharedFirst, sharedFirst.Name, "deleted", 0, firstReview, "dismissed")
	checkEvent(sharedSecond, sharedSecond.Name, "deleted", 0, secondReview, "dismissed")
	checkEvent(winner.exclusive, winner.exclusive.Name, "deleted", 0, winner.exclusiveReview, "dismissed")
	for _, retired := range winner.result.Retired {
		tombstone, err := repo.GetTombstoneByEventULID(ctx, retired)
		require.NoError(t, err)
		require.Equal(t, "consolidated", tombstone.Reason)
		require.NotNil(t, tombstone.SupersededBy)
		require.Equal(t, baseURL+"/events/"+winner.canonical.ULID, *tombstone.SupersededBy)
	}
}
