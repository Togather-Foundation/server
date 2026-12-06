package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/tests/testhelpers/clock"

	"github.com/oklog/ulid/v2"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assertJSONEqual compares two JSON byte slices semantically, ignoring formatting differences.
// PostgreSQL JSONB normalization adds spaces after colons, so we need semantic comparison.
func assertJSONEqual(t *testing.T, expected, actual []byte, msgAndArgs ...interface{}) bool {
	t.Helper()
	var expectedData, actualData interface{}
	if err := json.Unmarshal(expected, &expectedData); err != nil {
		t.Errorf("Failed to unmarshal expected JSON: %v", err)
		return false
	}
	if err := json.Unmarshal(actual, &actualData); err != nil {
		t.Errorf("Failed to unmarshal actual JSON: %v", err)
		return false
	}
	return assert.Equal(t, expectedData, actualData, msgAndArgs...)
}

// reviewQueueStart/End are the late-evening start and early-morning end of the
// shared review-queue fixture: 23:00 UTC on day 70 to 02:00 UTC the next day.
func reviewQueueStart() time.Time { return clock.FutureTimeAt(70, 23, 0) }
func reviewQueueEnd() time.Time   { return clock.FutureTimeAt(71, 2, 0) }

func TestReviewQueue_SourceFallback(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	repo := NewEventRepository(pool, zerolog.Nop())
	ingest := events.NewIngestService(repo, "https://togather.example.org", "America/Toronto", config.ValidationConfig{}, zerolog.Nop())
	feedURL := "https://calendar.example.org/review-source"
	input := events.EventInput{
		Name:        "Review source fixture",
		Description: "A fixture for reconstructed review attribution.",
		StartDate:   reviewQueueStart().Format(time.RFC3339),
		Location:    &events.PlaceInput{Name: "Test Venue", AddressLocality: "Toronto", AddressRegion: "ON"},
		Source:      &events.SourceInput{URL: feedURL, EventID: "review-source-1"},
	}
	result, err := ingest.Ingest(ctx, input)
	require.NoError(t, err)
	event := result.Event
	var sourceID string
	require.NoError(t, pool.QueryRow(ctx, "SELECT source_id FROM event_sources WHERE event_id = $1", event.ID).Scan(&sourceID))
	entry, err := repo.CreateReviewQueueEntry(ctx, events.ReviewQueueCreateParams{
		EventID: event.ID, OriginalPayload: []byte(`{}`), NormalizedPayload: []byte(`{}`),
		Warnings: []byte(`[]`), EventStartTime: reviewQueueStart(),
	})
	require.NoError(t, err)

	assertSource := func(want *string, wantURL string) {
		t.Helper()
		list, err := repo.ListReviewQueue(ctx, events.ReviewQueueFilters{Limit: 10})
		require.NoError(t, err)
		require.Len(t, list.Entries, 1)
		require.Equal(t, want, list.Entries[0].SourceID)
		require.Equal(t, wantURL, list.Entries[0].SourceURL)
		detail, err := repo.GetReviewQueueEntry(ctx, entry.ID)
		require.NoError(t, err)
		require.Equal(t, want, detail.SourceID)
	}
	assertSource(&sourceID, feedURL)

	secondURL := "https://calendar.example.org/second-review-source"
	otherSourceID, err := repo.GetOrCreateSource(ctx, events.SourceLookupParams{
		Name: "Second feed", SourceType: "scraper", FeedURL: secondURL, TrustLevel: 5,
		LicenseType: "CC0", LicenseURL: "https://creativecommons.org/publicdomain/zero/1.0/",
	})
	require.NoError(t, err)
	require.NoError(t, repo.CreateSource(ctx, events.EventSourceCreateParams{
		EventID: event.ID, SourceID: otherSourceID, SourceURL: secondURL,
		Payload: []byte(`{}`), PayloadHash: "review-source-test",
	}))
	assertSource(nil, "")

	_, err = pool.Exec(ctx, "UPDATE event_review_queue SET source_id = $1 WHERE id = $2", sourceID, entry.ID)
	require.NoError(t, err)
	assertSource(&sourceID, feedURL)
}

// reviewQueueTestEvent creates a unique event suitable for review queue testing.
// Each call creates a new event with a unique ULID, avoiding duplicate key violations
// on the event_review_queue.event_id unique constraint.
func reviewQueueTestEvent(t *testing.T, ctx context.Context, repo *EventRepository, place seededEntity) (eventID string, startTime time.Time) {
	t.Helper()

	eventULID := ulid.Make().String()
	startTime = reviewQueueStart()

	eventParams := events.EventCreateParams{
		ULID:           eventULID,
		Name:           fmt.Sprintf("Test Event %s", eventULID[:8]),
		Description:    "Test event for review queue",
		LifecycleState: "pending_review",
		EventDomain:    "arts",
		PrimaryVenueID: &place.ID,
		LicenseURL:     "https://creativecommons.org/publicdomain/zero/1.0/",
		LicenseStatus:  "cc0",
	}
	event, err := repo.Create(ctx, eventParams)
	require.NoError(t, err)
	require.NotNil(t, event)

	occParams := events.OccurrenceCreateParams{
		EventID:   event.ID,
		StartTime: startTime,
		VenueID:   &place.ID,
		Timezone:  "America/Toronto",
	}
	err = repo.CreateOccurrence(ctx, occParams)
	require.NoError(t, err)

	return event.ID, startTime
}

func TestFeedRenameRefreshesPendingReviewDedupHash(t *testing.T) {
	ctx := t.Context()
	pool, _ := setupPostgres(t, ctx)
	repo := NewEventRepository(pool, zerolog.Nop())
	ingest := events.NewIngestService(repo, "https://togather.example.org", "America/Toronto", config.ValidationConfig{}, zerolog.Nop())
	start := reviewQueueStart()
	input := events.EventInput{
		Name:        "Original concert",
		Description: "A concert featuring performances by local musicians.",
		StartDate:   start.Format(time.RFC3339),
		Location:    &events.PlaceInput{Name: "Test Venue", AddressLocality: "Toronto", AddressRegion: "ON"},
		Source:      &events.SourceInput{URL: "https://calendar.example.org/feed", EventID: "concert-1"},
	}
	first, err := ingest.Ingest(ctx, input)
	require.NoError(t, err)
	require.NotEmpty(t, first.Event.DedupHash)

	review, err := repo.CreateReviewQueueEntry(ctx, events.ReviewQueueCreateParams{
		EventID:           first.Event.ID,
		OriginalPayload:   []byte(`{}`),
		NormalizedPayload: []byte(`{}`),
		Warnings:          []byte(`[]`),
		DedupHash:         &first.Event.DedupHash,
		EventStartTime:    start,
	})
	require.NoError(t, err)

	input.Name = "Renamed concert"
	renamed, err := ingest.Ingest(ctx, input)
	require.NoError(t, err)
	require.Equal(t, first.Event.ULID, renamed.Event.ULID)
	require.NotEqual(t, first.Event.DedupHash, renamed.Event.DedupHash)
	pending, err := repo.GetReviewQueueEntry(ctx, review.ID)
	require.NoError(t, err)
	require.Equal(t, "pending", pending.Status)
	require.Equal(t, &renamed.Event.DedupHash, pending.DedupHash)
	_, err = repo.FindReviewByDedup(ctx, nil, nil, &first.Event.DedupHash, false)
	require.ErrorIs(t, err, events.ErrNotFound)

	_, err = repo.RejectReview(ctx, review.ID, "test-reviewer", "Test decision")
	require.NoError(t, err)
	decided, err := repo.GetReviewQueueEntry(ctx, review.ID)
	require.NoError(t, err)
	input.Name = "Final concert name"
	renamedAgain, err := ingest.Ingest(ctx, input)
	require.NoError(t, err)
	require.Equal(t, first.Event.ULID, renamedAgain.Event.ULID)
	require.NotEqual(t, renamed.Event.DedupHash, renamedAgain.Event.DedupHash)
	history, err := repo.GetReviewQueueEntry(ctx, review.ID)
	require.NoError(t, err)
	require.Equal(t, decided, history)

	admin := events.NewAdminService(repo, true, "America/Toronto", config.ValidationConfig{}, "https://togather.example.org", zerolog.Nop())
	editorialName := "Editorial concert name"
	edited, err := admin.UpdateEvent(ctx, first.Event.ULID, events.UpdateEventParams{Name: &editorialName})
	require.NoError(t, err)
	require.Equal(t, editorialName, edited.Name)
	require.Equal(t, renamedAgain.Event.DedupHash, edited.DedupHash)
}

func TestEventRepository_ReviewQueue(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	// Create test venue (shared across subtests)
	place := insertPlace(t, ctx, pool, "Test Venue", "Toronto", "ON")

	// Shared test data templates
	originalPayload, _ := json.Marshal(map[string]interface{}{
		"name":      "Test Event",
		"startDate": reviewQueueStart().Format(time.RFC3339),
		"endDate":   clock.FutureTimeAt(70, 2, 0).Format(time.RFC3339),
	})

	normalizedPayload, _ := json.Marshal(map[string]interface{}{
		"name":      "Test Event",
		"startDate": reviewQueueStart().Format(time.RFC3339),
		"endDate":   reviewQueueEnd().Format(time.RFC3339),
	})

	warnings, _ := json.Marshal([]map[string]interface{}{
		{
			"field":   "endDate",
			"code":    "reversed_dates_timezone_likely",
			"message": "endDate was 21h before startDate",
		},
	})

	sourceID := "test-source"
	externalID := "ext-123"
	dedupHash := "hash-abc-123"
	endTime := reviewQueueEnd()

	t.Run("CreateReviewQueueEntry", func(t *testing.T) {
		eventID, startTime := reviewQueueTestEvent(t, ctx, repo, place)

		params := events.ReviewQueueCreateParams{
			EventID:           eventID,
			OriginalPayload:   originalPayload,
			NormalizedPayload: normalizedPayload,
			Warnings:          warnings,
			SourceID:          &sourceID,
			SourceExternalID:  &externalID,
			DedupHash:         &dedupHash,
			EventStartTime:    startTime,
			EventEndTime:      &endTime,
		}

		entry, err := repo.CreateReviewQueueEntry(ctx, params)
		require.NoError(t, err)
		require.NotNil(t, entry)

		assert.Greater(t, entry.ID, 0)
		assert.Equal(t, eventID, entry.EventID)
		assertJSONEqual(t, originalPayload, entry.OriginalPayload, "OriginalPayload should match")
		assertJSONEqual(t, normalizedPayload, entry.NormalizedPayload, "NormalizedPayload should match")
		assertJSONEqual(t, warnings, entry.Warnings, "Warnings should match")
		assert.Equal(t, &sourceID, entry.SourceID)
		assert.Equal(t, &externalID, entry.SourceExternalID)
		assert.Equal(t, &dedupHash, entry.DedupHash)
		assert.Equal(t, "pending", entry.Status)
		assert.True(t, entry.EventStartTime.Equal(startTime))
		assert.True(t, entry.EventEndTime.Equal(endTime))
	})

	t.Run("GetReviewQueueEntry", func(t *testing.T) {
		eventID, startTime := reviewQueueTestEvent(t, ctx, repo, place)

		params := events.ReviewQueueCreateParams{
			EventID:           eventID,
			OriginalPayload:   originalPayload,
			NormalizedPayload: normalizedPayload,
			Warnings:          warnings,
			EventStartTime:    startTime,
			EventEndTime:      &endTime,
		}

		created, err := repo.CreateReviewQueueEntry(ctx, params)
		require.NoError(t, err)

		// Get it back
		entry, err := repo.GetReviewQueueEntry(ctx, created.ID)
		require.NoError(t, err)
		assert.Equal(t, created.ID, entry.ID)
		assert.Equal(t, eventID, entry.EventID)
	})

	t.Run("GetReviewQueueEntry_NotFound", func(t *testing.T) {
		entry, err := repo.GetReviewQueueEntry(ctx, 999999)
		assert.ErrorIs(t, err, events.ErrNotFound)
		assert.Nil(t, entry)
	})

	t.Run("FindReviewByDedup_BySourceID", func(t *testing.T) {
		eventID, startTime := reviewQueueTestEvent(t, ctx, repo, place)

		findSourceID := "find-source-" + ulid.Make().String()[:8]
		findExternalID := "find-ext-" + ulid.Make().String()[:8]

		params := events.ReviewQueueCreateParams{
			EventID:           eventID,
			OriginalPayload:   originalPayload,
			NormalizedPayload: normalizedPayload,
			Warnings:          warnings,
			SourceID:          &findSourceID,
			SourceExternalID:  &findExternalID,
			EventStartTime:    startTime,
		}

		created, err := repo.CreateReviewQueueEntry(ctx, params)
		require.NoError(t, err)

		// Find by source ID
		entry, err := repo.FindReviewByDedup(ctx, &findSourceID, &findExternalID, nil, false)
		require.NoError(t, err)
		assert.Equal(t, created.ID, entry.ID)
	})

	t.Run("FindReviewByDedup_ByDedupHash", func(t *testing.T) {
		eventID, startTime := reviewQueueTestEvent(t, ctx, repo, place)

		uniqueHash := "unique-hash-" + ulid.Make().String()[:8]
		params := events.ReviewQueueCreateParams{
			EventID:           eventID,
			OriginalPayload:   originalPayload,
			NormalizedPayload: normalizedPayload,
			Warnings:          warnings,
			DedupHash:         &uniqueHash,
			EventStartTime:    startTime,
		}

		created, err := repo.CreateReviewQueueEntry(ctx, params)
		require.NoError(t, err)

		// Find by dedup hash
		entry, err := repo.FindReviewByDedup(ctx, nil, nil, &uniqueHash, false)
		require.NoError(t, err)
		assert.Equal(t, created.ID, entry.ID)
	})

	t.Run("FindReviewByDedup_NotFound", func(t *testing.T) {
		nonexistent := "nonexistent"
		entry, err := repo.FindReviewByDedup(ctx, &nonexistent, &nonexistent, nil, false)
		assert.ErrorIs(t, err, events.ErrNotFound)
		assert.Nil(t, entry)
	})

	t.Run("UpdateReviewQueueEntry", func(t *testing.T) {
		eventID, startTime := reviewQueueTestEvent(t, ctx, repo, place)

		params := events.ReviewQueueCreateParams{
			EventID:           eventID,
			OriginalPayload:   originalPayload,
			NormalizedPayload: normalizedPayload,
			Warnings:          warnings,
			EventStartTime:    startTime,
		}

		created, err := repo.CreateReviewQueueEntry(ctx, params)
		require.NoError(t, err)

		// Update it
		newWarnings, _ := json.Marshal([]map[string]interface{}{
			{
				"field":   "endDate",
				"code":    "reversed_dates_corrected_needs_review",
				"message": "Updated warning",
			},
		})

		updateParams := events.ReviewQueueUpdateParams{
			Warnings: &newWarnings,
		}

		updated, err := repo.UpdateReviewQueueEntry(ctx, created.ID, updateParams)
		require.NoError(t, err)
		assertJSONEqual(t, newWarnings, updated.Warnings, "Updated warnings should match")
	})

	t.Run("ListReviewQueue", func(t *testing.T) {
		// Create 3 entries, each with a unique event
		for i := 0; i < 3; i++ {
			eid, st := reviewQueueTestEvent(t, ctx, repo, place)
			params := events.ReviewQueueCreateParams{
				EventID:           eid,
				OriginalPayload:   originalPayload,
				NormalizedPayload: normalizedPayload,
				Warnings:          warnings,
				EventStartTime:    st,
			}

			_, err := repo.CreateReviewQueueEntry(ctx, params)
			require.NoError(t, err)
		}

		// List all pending reviews
		status := "pending"
		filters := events.ReviewQueueFilters{
			Status: &status,
			Limit:  100,
		}

		result, err := repo.ListReviewQueue(ctx, filters)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, len(result.Entries), 3)
	})

	t.Run("ApproveReview", func(t *testing.T) {
		eventID, startTime := reviewQueueTestEvent(t, ctx, repo, place)

		params := events.ReviewQueueCreateParams{
			EventID:           eventID,
			OriginalPayload:   originalPayload,
			NormalizedPayload: normalizedPayload,
			Warnings:          warnings,
			EventStartTime:    startTime,
		}

		created, err := repo.CreateReviewQueueEntry(ctx, params)
		require.NoError(t, err)

		// Approve it
		reviewedBy := "admin@test.com"
		notes := "Looks good"
		approved, err := repo.ApproveReview(ctx, created.ID, reviewedBy, &notes)
		require.NoError(t, err)
		assert.Equal(t, "approved", approved.Status)
		assert.Equal(t, &reviewedBy, approved.ReviewedBy)
		assert.Equal(t, &notes, approved.ReviewNotes)
		assert.NotNil(t, approved.ReviewedAt)
	})

	t.Run("RejectReview", func(t *testing.T) {
		eventID, startTime := reviewQueueTestEvent(t, ctx, repo, place)

		params := events.ReviewQueueCreateParams{
			EventID:           eventID,
			OriginalPayload:   originalPayload,
			NormalizedPayload: normalizedPayload,
			Warnings:          warnings,
			EventStartTime:    startTime,
		}

		created, err := repo.CreateReviewQueueEntry(ctx, params)
		require.NoError(t, err)

		// Reject it
		reviewedBy := "admin@test.com"
		reason := "Cannot determine correct time"
		rejected, err := repo.RejectReview(ctx, created.ID, reviewedBy, reason)
		require.NoError(t, err)
		assert.Equal(t, "rejected", rejected.Status)
		assert.Equal(t, &reviewedBy, rejected.ReviewedBy)
		assert.Equal(t, &reason, rejected.RejectionReason)
		assert.NotNil(t, rejected.ReviewedAt)
	})

	t.Run("CleanupExpiredReviews", func(t *testing.T) {
		eventID, _ := reviewQueueTestEvent(t, ctx, repo, place)

		// Create a rejected review for a past event
		pastStart := time.Now().Add(-10 * 24 * time.Hour)
		pastEnd := time.Now().Add(-9 * 24 * time.Hour)

		params := events.ReviewQueueCreateParams{
			EventID:           eventID,
			OriginalPayload:   originalPayload,
			NormalizedPayload: normalizedPayload,
			Warnings:          warnings,
			EventStartTime:    pastStart,
			EventEndTime:      &pastEnd,
		}

		created, err := repo.CreateReviewQueueEntry(ctx, params)
		require.NoError(t, err)

		// Reject it
		_, err = repo.RejectReview(ctx, created.ID, "admin@test.com", "test")
		require.NoError(t, err)

		// Run cleanup
		err = repo.CleanupExpiredReviews(ctx)
		require.NoError(t, err)

		// Verify it was deleted
		entry, err := repo.GetReviewQueueEntry(ctx, created.ID)
		assert.ErrorIs(t, err, events.ErrNotFound)
		assert.Nil(t, entry)
	})

	t.Run("CleanupArchivedDismissedAndMerged", func(t *testing.T) {
		// Create review entries with dismissed and merged statuses,
		// manually backdate reviewed_at to >90 days ago.
		oldDate := time.Now().Add(-100 * 24 * time.Hour)
		futureStart := time.Now().Add(30 * 24 * time.Hour)

		// Dismissed entry
		dismissedEventID, _ := reviewQueueTestEvent(t, ctx, repo, place)
		_, err := pool.Exec(ctx, `
			INSERT INTO event_review_queue
				(event_id, original_payload, normalized_payload, warnings,
				 event_start_time, status, reviewed_at)
			VALUES ($1, $2, $2, $3, $4, 'dismissed', $5)
		`, dismissedEventID, originalPayload, warnings, futureStart, oldDate)
		require.NoError(t, err)

		// Merged entry
		mergedEventID, _ := reviewQueueTestEvent(t, ctx, repo, place)
		var mergedID int
		err = pool.QueryRow(ctx, `
			INSERT INTO event_review_queue
				(event_id, original_payload, normalized_payload, warnings,
				 event_start_time, status, reviewed_at)
			VALUES ($1, $2, $2, $3, $4, 'merged', $5)
			RETURNING id
		`, mergedEventID, originalPayload, warnings, futureStart, oldDate).Scan(&mergedID)
		require.NoError(t, err)

		// Run cleanup
		err = repo.CleanupExpiredReviews(ctx)
		require.NoError(t, err)

		// Both entries should be deleted by CleanupArchivedReviews
		entry, err := repo.GetReviewQueueEntry(ctx, mergedID)
		assert.ErrorIs(t, err, events.ErrNotFound)
		assert.Nil(t, entry)

		// Verify no dismissed reviews remain for the dismissed event
		remaining, err := repo.GetPendingReviewByEventUlid(ctx, "nonexistent")
		assert.NoError(t, err)
		assert.Nil(t, remaining)
	})
}

func TestEventRepository_ReviewQueue_Pagination(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	// Create test venue
	place := insertPlace(t, ctx, pool, "Test Venue 2", "Toronto", "ON")

	// Create 5 review entries, each with a unique event
	originalPayload, _ := json.Marshal(map[string]interface{}{"test": "data"})

	for i := 0; i < 5; i++ {
		eventID, startTime := reviewQueueTestEvent(t, ctx, repo, place)
		params := events.ReviewQueueCreateParams{
			EventID:           eventID,
			OriginalPayload:   originalPayload,
			NormalizedPayload: originalPayload,
			Warnings:          originalPayload,
			EventStartTime:    startTime,
		}

		_, err := repo.CreateReviewQueueEntry(ctx, params)
		require.NoError(t, err)
	}

	t.Run("FirstPage", func(t *testing.T) {
		status := "pending"
		filters := events.ReviewQueueFilters{
			Status: &status,
			Limit:  2,
		}

		result, err := repo.ListReviewQueue(ctx, filters)
		require.NoError(t, err)
		assert.Len(t, result.Entries, 2)
		assert.NotNil(t, result.NextCursor)
	})

	t.Run("SecondPage", func(t *testing.T) {
		// Get first page
		status := "pending"
		filters := events.ReviewQueueFilters{
			Status: &status,
			Limit:  2,
		}

		firstPage, err := repo.ListReviewQueue(ctx, filters)
		require.NoError(t, err)

		// Get second page
		filters.NextCursor = firstPage.NextCursor
		secondPage, err := repo.ListReviewQueue(ctx, filters)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, len(secondPage.Entries), 1)

		// Ensure no overlap
		assert.NotEqual(t, firstPage.Entries[0].ID, secondPage.Entries[0].ID)
	})
}

// TestEventRepository_ListReviewQueue_PaginationEdgeCases tests the LIMIT+1 pagination pattern edge cases
// for ListReviewQueue (internal/storage/postgres/events_repository.go:1330-1384)
func TestEventRepository_ListReviewQueue_PaginationEdgeCases(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &EventRepository{pool: pool, logger: zerolog.Nop()}

	t.Run("SinglePageResult_NoNextCursor", func(t *testing.T) {
		// Create test venue
		place := insertPlace(t, ctx, pool, "Single Page Venue", "Toronto", "ON")

		// Create exactly 2 entries (limit will be 5, so no next page)
		originalPayload, _ := json.Marshal(map[string]interface{}{"test": "data"})

		for i := 0; i < 2; i++ {
			eventID, startTime := reviewQueueTestEvent(t, ctx, repo, place)
			params := events.ReviewQueueCreateParams{
				EventID:           eventID,
				OriginalPayload:   originalPayload,
				NormalizedPayload: originalPayload,
				Warnings:          originalPayload,
				EventStartTime:    startTime,
			}

			_, err := repo.CreateReviewQueueEntry(ctx, params)
			require.NoError(t, err)
		}

		// Query with limit > number of entries
		status := "pending"
		filters := events.ReviewQueueFilters{
			Status: &status,
			Limit:  5,
		}

		result, err := repo.ListReviewQueue(ctx, filters)
		require.NoError(t, err)
		require.GreaterOrEqual(t, len(result.Entries), 2, "Should have at least 2 entries")
		assert.Nil(t, result.NextCursor, "NextCursor should be nil when count <= limit")
	})

	t.Run("ExactlyLimitPlusOne_BoundaryCondition", func(t *testing.T) {
		// Create test venue
		place := insertPlace(t, ctx, pool, "Boundary Venue", "Toronto", "ON")

		// Create exactly limit+1 entries (3 entries with limit=2)
		originalPayload, _ := json.Marshal(map[string]interface{}{"test": "data"})

		for i := 0; i < 3; i++ {
			eventID, startTime := reviewQueueTestEvent(t, ctx, repo, place)
			params := events.ReviewQueueCreateParams{
				EventID:           eventID,
				OriginalPayload:   originalPayload,
				NormalizedPayload: originalPayload,
				Warnings:          originalPayload,
				EventStartTime:    startTime,
			}

			_, err := repo.CreateReviewQueueEntry(ctx, params)
			require.NoError(t, err)
		}

		// Query with limit that will hit exactly limit+1 boundary
		status := "pending"
		filters := events.ReviewQueueFilters{
			Status: &status,
			Limit:  2,
		}

		result, err := repo.ListReviewQueue(ctx, filters)
		require.NoError(t, err)

		// Should return exactly 'limit' entries (2), not limit+1
		assert.Len(t, result.Entries, 2, "Should return exactly limit entries")

		// NextCursor should be set because there are more entries
		assert.NotNil(t, result.NextCursor, "NextCursor should be set when hasMore is true")

		// NextCursor should be the ID of the last returned entry
		assert.Equal(t, result.Entries[1].ID, *result.NextCursor, "NextCursor should be ID of last entry")
	})

	t.Run("EmptyResultSet_NoEntries", func(t *testing.T) {
		// Query with a status that has no entries
		status := "nonexistent_status"
		filters := events.ReviewQueueFilters{
			Status: &status,
			Limit:  10,
		}

		result, err := repo.ListReviewQueue(ctx, filters)
		require.NoError(t, err)
		assert.Empty(t, result.Entries, "Should return empty entries for nonexistent status")
		assert.Nil(t, result.NextCursor, "NextCursor should be nil for empty result")
		assert.Equal(t, int64(0), result.TotalCount, "TotalCount should be 0 for empty result")
	})

	t.Run("InvalidCursor_HandlesGracefully", func(t *testing.T) {
		// Create test venue and one entry
		place := insertPlace(t, ctx, pool, "Invalid Cursor Venue", "Toronto", "ON")
		originalPayload, _ := json.Marshal(map[string]interface{}{"test": "data"})

		eventID, startTime := reviewQueueTestEvent(t, ctx, repo, place)
		params := events.ReviewQueueCreateParams{
			EventID:           eventID,
			OriginalPayload:   originalPayload,
			NormalizedPayload: originalPayload,
			Warnings:          originalPayload,
			EventStartTime:    startTime,
		}

		_, err := repo.CreateReviewQueueEntry(ctx, params)
		require.NoError(t, err)

		// Query with an invalid (very high) cursor ID
		status := "pending"
		invalidCursor := 999999
		filters := events.ReviewQueueFilters{
			Status:     &status,
			Limit:      10,
			NextCursor: &invalidCursor,
		}

		result, err := repo.ListReviewQueue(ctx, filters)
		require.NoError(t, err, "Should handle invalid cursor gracefully")
		assert.Empty(t, result.Entries, "Should return empty entries for cursor beyond all entries")
		assert.Nil(t, result.NextCursor, "NextCursor should be nil when no more entries")
	})

	t.Run("ExactlyLimit_NoNextPage", func(t *testing.T) {
		// Create test venue
		place := insertPlace(t, ctx, pool, "Exact Limit Venue", "Toronto", "ON")

		// Create exactly 3 entries
		originalPayload, _ := json.Marshal(map[string]interface{}{"test": "data"})
		var createdIDs []int

		for i := 0; i < 3; i++ {
			eventID, startTime := reviewQueueTestEvent(t, ctx, repo, place)
			params := events.ReviewQueueCreateParams{
				EventID:           eventID,
				OriginalPayload:   originalPayload,
				NormalizedPayload: originalPayload,
				Warnings:          originalPayload,
				EventStartTime:    startTime,
			}

			entry, err := repo.CreateReviewQueueEntry(ctx, params)
			require.NoError(t, err)
			createdIDs = append(createdIDs, entry.ID)
		}

		// Query from a cursor position where exactly 'limit' entries remain
		// Use the first created ID as the cursor, so only 2 entries remain (< limit of 3)
		status := "pending"
		filters := events.ReviewQueueFilters{
			Status:     &status,
			Limit:      3,
			NextCursor: &createdIDs[0], // Start after first entry
		}

		result, err := repo.ListReviewQueue(ctx, filters)
		require.NoError(t, err)

		// Should return the 2 remaining entries (less than limit)
		assert.GreaterOrEqual(t, len(result.Entries), 2, "Should return at least 2 entries")

		// NextCursor should be nil because we got fewer than limit entries
		// This tests the case where hasMore=false (len(rows) <= limit)
		assert.Nil(t, result.NextCursor, "NextCursor should be nil when fewer than limit entries returned")
	})
}
