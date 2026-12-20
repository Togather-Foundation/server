package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/api/middleware"
	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/places"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

type stubEventsRepo struct {
	listFn      func(filters events.Filters, pagination events.Pagination) (events.ListResult, error)
	getFn       func(ulid string) (*events.Event, error)
	tombstoneFn func(ulid string) (*events.Tombstone, error)
	idemKeyFn   func(key string) (*events.IdempotencyKey, error)
	idemInsert  func(params events.IdempotencyKeyCreateParams) (*events.IdempotencyKey, error)
	idemUpdate  func(key string, eventID string, eventULID string) error
}

func (s stubEventsRepo) List(_ context.Context, filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
	return s.listFn(filters, pagination)
}

func (s stubEventsRepo) GetByULID(_ context.Context, ulid string) (*events.Event, error) {
	return s.getFn(ulid)
}

func (s stubEventsRepo) GetPublicByULID(_ context.Context, ulid string) (*events.Event, error) {
	return s.getFn(ulid)
}

func (s stubEventsRepo) GetTombstoneByEventID(_ context.Context, _ string) (*events.Tombstone, error) {
	return nil, events.ErrNotFound
}

func (s stubEventsRepo) GetTombstoneByEventULID(_ context.Context, ulid string) (*events.Tombstone, error) {
	if s.tombstoneFn == nil {
		return nil, events.ErrNotFound
	}
	return s.tombstoneFn(ulid)
}

func (s stubEventsRepo) GetPublicTombstoneByEventULID(ctx context.Context, ulid string) (*events.Tombstone, error) {
	return s.GetTombstoneByEventULID(ctx, ulid)
}

func (s stubEventsRepo) GetPlaceByID(_ context.Context, _ string) (*events.PlaceRecord, error) {
	return nil, events.ErrNotFound
}

func (s stubEventsRepo) GetOrganizationByID(_ context.Context, _ string) (*events.OrganizationRecord, error) {
	return nil, events.ErrNotFound
}

func (s stubEventsRepo) CreatePlaceTombstone(_ context.Context, _ events.PlaceTombstoneCreateParams) error {
	return nil
}

func (s stubEventsRepo) CreateOrganizationTombstone(_ context.Context, _ events.OrganizationTombstoneCreateParams) error {
	return nil
}

func (s stubEventsRepo) Create(_ context.Context, _ events.EventCreateParams) (*events.Event, error) {
	return nil, errors.New("not implemented")
}

func (s stubEventsRepo) CreateOccurrence(_ context.Context, _ events.OccurrenceCreateParams) error {
	return errors.New("not implemented")
}

func (s stubEventsRepo) CreateSource(_ context.Context, _ events.EventSourceCreateParams) error {
	return errors.New("not implemented")
}

func (s stubEventsRepo) FindByFeedEventID(_ context.Context, _ string, _ string, _ bool) (*events.Event, error) {
	return nil, events.ErrNotFound
}

func (s stubEventsRepo) FindByDedupHash(_ context.Context, _ string, _ bool) (*events.Event, error) {
	return nil, events.ErrNotFound
}

func (s stubEventsRepo) GetOrCreateSource(_ context.Context, _ events.SourceLookupParams) (string, error) {
	return "", errors.New("not implemented")
}

func (s stubEventsRepo) GetIdempotencyKey(_ context.Context, key string) (*events.IdempotencyKey, error) {
	if s.idemKeyFn == nil {
		return nil, events.ErrNotFound
	}
	return s.idemKeyFn(key)
}

func (s stubEventsRepo) InsertIdempotencyKey(_ context.Context, params events.IdempotencyKeyCreateParams) (*events.IdempotencyKey, error) {
	if s.idemInsert == nil {
		return nil, errors.New("not implemented")
	}
	return s.idemInsert(params)
}

func (s stubEventsRepo) UpdateIdempotencyKeyEvent(_ context.Context, key string, eventID string, eventULID string) error {
	if s.idemUpdate == nil {
		return nil
	}
	return s.idemUpdate(key, eventID, eventULID)
}

func (s stubEventsRepo) UpsertPlace(_ context.Context, _ events.PlaceCreateParams) (*events.PlaceRecord, error) {
	return &events.PlaceRecord{ID: "place-id", ULID: "place-ulid"}, nil
}

func (s stubEventsRepo) GetPlaceByULID(_ context.Context, _ string) (*events.PlaceRecord, error) {
	return nil, events.ErrNotFound
}

func (s stubEventsRepo) UpsertOrganization(_ context.Context, _ events.OrganizationCreateParams) (*events.OrganizationRecord, error) {
	return &events.OrganizationRecord{ID: "org-id", ULID: "org-ulid"}, nil
}

func (s stubEventsRepo) UpsertEventSeries(_ context.Context, _ events.UpsertEventSeriesParams) (*events.UpsertEventSeriesResult, error) {
	return &events.UpsertEventSeriesResult{SeriesID: "series-id"}, nil
}

func (s stubEventsRepo) UpdateEvent(_ context.Context, _ string, _ events.UpdateEventParams) (*events.Event, error) {
	return nil, errors.New("not implemented")
}

func (s stubEventsRepo) DeleteOccurrencesByEventULID(_ context.Context, _ string) error {
	return nil
}
func (s stubEventsRepo) UpdateOccurrenceDates(_ context.Context, _ string, _ time.Time, _ *time.Time, _ bool) error {
	return errors.New("not implemented")
}

func (s stubEventsRepo) UpdateOccurrenceDatesByOccurrenceID(_ context.Context, _ string, _ string, _ time.Time, _ *time.Time, _ bool) error {
	return errors.New("not implemented")
}

func (s stubEventsRepo) SoftDeleteEvent(_ context.Context, _ string, _ string) error {
	return errors.New("not implemented")
}

func (s stubEventsRepo) MergeEvents(_ context.Context, _ string, _ string) error {
	return errors.New("not implemented")
}

func (s stubEventsRepo) CreateTombstone(_ context.Context, _ events.TombstoneCreateParams) error {
	return errors.New("not implemented")
}

func (s stubEventsRepo) AnchorAllDayOccurrence(_ context.Context, start time.Time, end *time.Time, timezone string) (time.Time, *time.Time, error) {
	return anchorAllDayForHandlerTest(start, end, timezone)
}

func (s stubEventsRepo) BeginTx(_ context.Context) (events.Repository, events.TxCommitter, error) {
	return nil, nil, errors.New("not implemented")
}

// Review Queue methods
func (s stubEventsRepo) FindReviewByDedup(_ context.Context, _ *string, _ *string, _ *string, _ bool) (*events.ReviewQueueEntry, error) {
	return nil, events.ErrNotFound
}

func (s stubEventsRepo) CreateReviewQueueEntry(_ context.Context, _ events.ReviewQueueCreateParams) (*events.ReviewQueueEntry, error) {
	return nil, errors.New("not implemented")
}

func (s stubEventsRepo) UpdateReviewQueueEntry(_ context.Context, _ int, _ events.ReviewQueueUpdateParams) (*events.ReviewQueueEntry, error) {
	return nil, errors.New("not implemented")
}

func (s stubEventsRepo) GetReviewQueueEntry(_ context.Context, _ int) (*events.ReviewQueueEntry, error) {
	return nil, events.ErrNotFound
}

func (s stubEventsRepo) LockReviewQueueEntryForUpdate(_ context.Context, _ int) (*events.ReviewQueueEntry, error) {
	return nil, events.ErrNotFound
}

func (s stubEventsRepo) ListReviewQueue(_ context.Context, _ events.ReviewQueueFilters) (*events.ReviewQueueListResult, error) {
	return &events.ReviewQueueListResult{Entries: []events.ReviewQueueEntry{}, NextCursor: nil}, nil
}

func (s stubEventsRepo) ApproveReview(_ context.Context, _ int, _ string, _ *string) (*events.ReviewQueueEntry, error) {
	return nil, errors.New("not implemented")
}

func (s stubEventsRepo) RejectReview(_ context.Context, _ int, _ string, _ string) (*events.ReviewQueueEntry, error) {
	return nil, errors.New("not implemented")
}
func (s stubEventsRepo) MergeReview(_ context.Context, _ int, _ string, _ string) (*events.ReviewQueueEntry, error) {
	return nil, errors.New("not implemented")
}

func (s stubEventsRepo) CleanupExpiredReviews(_ context.Context) error {
	return nil
}

func (s stubEventsRepo) GetSourceTrustLevel(_ context.Context, _ string) (int, error) {
	return 5, nil
}

func (s stubEventsRepo) GetSourceTrustLevelBySourceID(_ context.Context, _ string) (int, error) {
	return 5, nil
}

func (s stubEventsRepo) FindNearDuplicates(_ context.Context, _ string, _ time.Time, _ string, _ float64, _ bool) ([]events.NearDuplicateCandidate, error) {
	return nil, nil
}
func (s stubEventsRepo) FindSimilarPlaces(_ context.Context, _ string, _ string, _ string, _ float64) ([]events.SimilarPlaceCandidate, error) {
	return nil, nil
}
func (s stubEventsRepo) FindSimilarOrganizations(_ context.Context, _ string, _ string, _ string, _ float64) ([]events.SimilarOrgCandidate, error) {
	return nil, nil
}
func (s stubEventsRepo) MergePlaces(_ context.Context, _ string, primaryID string) (*events.MergeResult, error) {
	return &events.MergeResult{CanonicalID: primaryID}, nil
}
func (s stubEventsRepo) MergeOrganizations(_ context.Context, _ string, primaryID string) (*events.MergeResult, error) {
	return &events.MergeResult{CanonicalID: primaryID}, nil
}
func (s stubEventsRepo) InsertNotDuplicate(_ context.Context, _ string, _ string, _ string) error {
	return nil
}
func (s stubEventsRepo) IsNotDuplicate(_ context.Context, _ string, _ string) (bool, error) {
	return false, nil
}
func (s stubEventsRepo) GetPendingReviewByEventUlid(_ context.Context, _ string) (*events.ReviewQueueEntry, error) {
	return nil, nil
}
func (s stubEventsRepo) GetReviewByEventUlid(_ context.Context, _ string) (*events.ReviewQueueEntry, error) {
	return nil, nil
}
func (s stubEventsRepo) GetPendingReviewByEventUlidAndDuplicateUlid(_ context.Context, _ string, _ string) (*events.ReviewQueueEntry, error) {
	return nil, nil
}
func (s stubEventsRepo) UpdateReviewWarnings(_ context.Context, _ int, _ []byte) error {
	return nil
}
func (s stubEventsRepo) UpsertReviewRow(_ context.Context, _ events.ReviewQueueUpsertParams) (*events.ReviewQueueUpsertResult, error) {
	return &events.ReviewQueueUpsertResult{Entry: &events.ReviewQueueEntry{}}, nil
}
func (s stubEventsRepo) DismissCompanionWarningMatch(_ context.Context, _ string, _ string) error {
	return nil
}

func (s stubEventsRepo) DismissWarningMatchByReviewID(_ context.Context, _ int, _ string) error {
	return nil
}

func (s stubEventsRepo) DismissAllCompanionWarnings(_ context.Context, _ int, _ string) (bool, error) {
	return false, nil
}

func (s stubEventsRepo) StripRetiredDupWarnings(_ context.Context, _ int, _ []string) (bool, error) {
	return false, nil
}

func (s stubEventsRepo) FindCrossWeekCompanionTargets(_ context.Context, _ []string) ([]events.CrossWeekCompanionTarget, error) {
	return nil, nil
}

func (s stubEventsRepo) CheckOccurrenceOverlap(_ context.Context, _ string, _ time.Time, _ *time.Time) (bool, error) {
	return false, nil
}

func (s stubEventsRepo) LockEventForUpdate(_ context.Context, _ string) error {
	return nil
}

func (s stubEventsRepo) InsertOccurrence(_ context.Context, params events.OccurrenceCreateParams) (*events.Occurrence, error) {
	return &events.Occurrence{StartTime: params.StartTime}, nil
}

func (s stubEventsRepo) GetOccurrenceByID(_ context.Context, _, _ string) (*events.Occurrence, error) {
	return nil, events.ErrNotFound
}

func (s stubEventsRepo) UpdateOccurrence(_ context.Context, _, occurrenceID string, _ events.OccurrenceUpdateParams) (*events.Occurrence, error) {
	return &events.Occurrence{ID: occurrenceID}, nil
}

func (s stubEventsRepo) DeleteOccurrenceByID(_ context.Context, _, _ string) error {
	return nil
}

func (s stubEventsRepo) CountOccurrences(_ context.Context, _ string) (int64, error) {
	return 2, nil
}

func (s stubEventsRepo) CheckOccurrenceOverlapExcluding(_ context.Context, _ string, _ time.Time, _ *time.Time, _ string) (bool, error) {
	return false, nil
}

func (s stubEventsRepo) DismissPendingReviewsByEventULIDs(_ context.Context, _ []string, _ string) ([]int, error) {
	return nil, nil
}

func (s stubEventsRepo) FindSeriesCompanion(_ context.Context, _ events.SeriesCompanionQuery) (*events.CrossWeekCompanion, error) {
	return nil, nil
}

func (s stubEventsRepo) ListSeriesCandidatePairs(_ context.Context, _ events.SeriesCandidatesQuery) ([]events.SeriesCandidatePair, error) {
	return nil, nil
}

func (s stubEventsRepo) ResolveSourceIdentifier(_ context.Context, _ string) (string, error) {
	return "", nil
}

func (s stubEventsRepo) Rollback(ctx context.Context) error {
	return nil
}

func TestEventsHandlerListSuccess(t *testing.T) {
	repo := stubEventsRepo{
		listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
			require.Equal(t, 2, pagination.Limit)
			return events.ListResult{
				Events:     []events.Event{{Name: "Jazz Fest"}},
				NextCursor: "next",
			}, nil
		},
		getFn: func(_ string) (*events.Event, error) {
			return nil, nil
		},
		tombstoneFn: func(_ string) (*events.Tombstone, error) {
			return nil, events.ErrNotFound
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events?limit=2", nil)
	req.Header.Set("Accept", "application/ld+json")
	res := httptest.NewRecorder()

	h.List(res, req)

	require.Equal(t, http.StatusOK, res.Code)
	require.Equal(t, "application/ld+json", res.Header().Get("Content-Type"))

	var payload listResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))
	items, ok := payload.Items.([]any)
	require.True(t, ok, "Items should be a slice")
	require.Len(t, items, 1)
	item0, ok := items[0].(map[string]any)
	require.True(t, ok, "Item should be a map")
	require.Equal(t, "Jazz Fest", item0["name"])
	require.Equal(t, "Event", item0["@type"])
	require.Equal(t, "next", payload.NextCursor)

	link := res.Header().Get("Link")
	require.Contains(t, link, `rel="alternate"`)
	require.Contains(t, link, `type="text/calendar"`)
	require.Contains(t, link, ".ics")
}

// TestEventsHandlerListContextDocumentMode verifies that ?context=document emits
// a single document-level @context (scoping all items) and omits the per-item
// @context blocks — the compact form for MCP/agent clients with fixed output
// budgets.
func TestEventsHandlerListContextDocumentMode(t *testing.T) {
	repo := stubEventsRepo{
		listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
			return events.ListResult{
				Events:     []events.Event{{Name: "Jazz Fest"}, {Name: "Art Show"}},
				NextCursor: "next",
			}, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events?context=document", nil)
	res := httptest.NewRecorder()

	h.List(res, req)

	require.Equal(t, http.StatusOK, res.Code)
	link := res.Header().Get("Link")
	require.Contains(t, link, `rel="alternate"`)
	require.Contains(t, link, `type="text/calendar"`)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))

	ctxVal, ok := payload["@context"]
	require.True(t, ok, "document mode must emit a top-level @context")
	require.NotEmpty(t, ctxVal, "top-level @context must be non-empty")

	items, ok := payload["items"].([]any)
	require.True(t, ok, "items must be an array")
	require.Len(t, items, 2)
	for i, raw := range items {
		m, ok := raw.(map[string]any)
		require.True(t, ok, "items[%d] must be an object", i)
		_, hasCtx := m["@context"]
		require.False(t, hasCtx, "document mode must omit per-item @context on items[%d]", i)
	}
	require.Equal(t, "next", payload["next_cursor"])
}

// TestEventsHandlerListContextDocumentModeCaseInsensitive verifies the context
// param is matched case-insensitively (e.g. ?context=Document).
func TestEventsHandlerListContextDocumentModeCaseInsensitive(t *testing.T) {
	repo := stubEventsRepo{
		listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
			return events.ListResult{Events: []events.Event{{Name: "Jazz Fest"}}}, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events?context=Document", nil)
	res := httptest.NewRecorder()

	h.List(res, req)

	require.Equal(t, http.StatusOK, res.Code)
	var payload map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))
	_, hasTopCtx := payload["@context"]
	require.True(t, hasTopCtx, "case-insensitive document mode must emit top-level @context")
}

// TestEventsHandlerListContextItemModeIsBackwardCompatible pins the default and
// explicit ?context=item behaviour: each item carries its own @context and no
// document-level @context is emitted, so consumers that slice items out of the
// array keep working exactly as before.
func TestEventsHandlerListContextItemModeIsBackwardCompatible(t *testing.T) {
	repo := stubEventsRepo{
		listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
			return events.ListResult{
				Events:     []events.Event{{Name: "Jazz Fest"}, {Name: "Art Show"}},
				NextCursor: "next",
			}, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())

	for _, tc := range []struct {
		name  string
		query string
	}{
		{name: "no param", query: "/api/v1/events"},
		{name: "explicit item", query: "/api/v1/events?context=item"},
		{name: "garbage value", query: "/api/v1/events?context=bogus"},
		{name: "blank value", query: "/api/v1/events?context=%20"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.query, nil)
			res := httptest.NewRecorder()
			h.List(res, req)

			require.Equal(t, http.StatusOK, res.Code)

			var payload map[string]any
			require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))

			_, hasTopCtx := payload["@context"]
			require.False(t, hasTopCtx, "item mode must not emit a top-level @context")

			items, ok := payload["items"].([]any)
			require.True(t, ok, "items must be an array")
			require.Len(t, items, 2)
			for i, raw := range items {
				m, ok := raw.(map[string]any)
				require.True(t, ok, "items[%d] must be an object", i)
				require.NotEmpty(t, m["@context"], "item mode must keep per-item @context on items[%d]", i)
			}
		})
	}
}

// TestEventsHandlerListDocumentModeIsSmaller verifies that ?context=document
// actually shrinks the response by emitting the ~1KB @context block once instead
// of once per item — the regression this ticket exists for.
func TestEventsHandlerListDocumentModeIsSmaller(t *testing.T) {
	repo := stubEventsRepo{
		listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
			eventsList := make([]events.Event, 10)
			for i := range eventsList {
				eventsList[i] = events.Event{Name: "Event"}
			}
			return events.ListResult{Events: eventsList}, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())

	fetch := func(query string) []byte {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, query, nil)
		res := httptest.NewRecorder()
		h.List(res, req)
		require.Equal(t, http.StatusOK, res.Code)
		return res.Body.Bytes()
	}

	itemMode := fetch("/api/v1/events")
	documentMode := fetch("/api/v1/events?context=document")

	require.Lessf(t, len(documentMode), len(itemMode),
		"document mode (%d bytes) should be smaller than item mode (%d bytes)", len(documentMode), len(itemMode))
}

func TestEventsHandlerListValidationError(t *testing.T) {
	repo := stubEventsRepo{
		listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
			return events.ListResult{}, nil
		},
		getFn: func(_ string) (*events.Event, error) {
			return nil, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events?limit=abc", nil)
	res := httptest.NewRecorder()

	h.List(res, req)

	require.Equal(t, http.StatusBadRequest, res.Code)
	require.Equal(t, "application/problem+json", res.Header().Get("Content-Type"))
}

func TestEventsHandlerGetNotFound(t *testing.T) {
	repo := stubEventsRepo{
		listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
			return events.ListResult{}, nil
		},
		getFn: func(_ string) (*events.Event, error) {
			return nil, events.ErrNotFound
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP", nil)
	req.SetPathValue("id", "01J0KXMQZ8RPXJPN8J9Q6TK0WP")
	res := httptest.NewRecorder()

	h.Get(res, req)

	require.Equal(t, http.StatusNotFound, res.Code)
}

func TestEventsHandlerGetSuccess(t *testing.T) {
	repo := stubEventsRepo{
		listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
			return events.ListResult{}, nil
		},
		getFn: func(_ string) (*events.Event, error) {
			return &events.Event{Name: "Jazz Fest", LifecycleState: "published"}, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP", nil)
	req.SetPathValue("id", "01J0KXMQZ8RPXJPN8J9Q6TK0WP")
	res := httptest.NewRecorder()

	h.Get(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))
	require.Equal(t, "Jazz Fest", payload["name"])

	link := res.Header().Get("Link")
	require.Contains(t, link, `rel="alternate"`)
	require.Contains(t, link, `type="text/calendar"`)
	require.Contains(t, link, "01J0KXMQZ8RPXJPN8J9Q6TK0WP")
	require.Contains(t, link, "/ics")
}

func TestEventsHandlerGetInvalidID(t *testing.T) {
	repo := stubEventsRepo{
		listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
			return events.ListResult{}, nil
		},
		getFn: func(_ string) (*events.Event, error) {
			return nil, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events/bad", nil)
	req.SetPathValue("id", "bad")
	res := httptest.NewRecorder()

	h.Get(res, req)

	require.Equal(t, http.StatusBadRequest, res.Code)
}

// TestEventsHandlerAllDayRendering verifies that an all-day occurrence emits a
// date-only startDate (no time) with allDay=true, while a genuine midnight timed
// occurrence still emits a full RFC 3339 instant with no allDay marker.
func TestEventsHandlerAllDayRendering(t *testing.T) {
	toronto, err := time.LoadLocation("America/Toronto")
	require.NoError(t, err)
	paris, err := time.LoadLocation("Europe/Paris")
	require.NoError(t, err)

	midnight := time.Date(2026, 11, 1, 0, 0, 0, 0, toronto)

	tests := []struct {
		name       string
		occ        events.Occurrence
		wantStart  string
		wantAllDay bool
	}{
		{
			name: "all-day occurrence emits date-only",
			occ: events.Occurrence{
				StartTime: midnight,
				IsAllDay:  true,
				Timezone:  "America/Toronto",
			},
			wantStart:  "2026-11-01",
			wantAllDay: true,
		},
		{
			name: "all-day occurrence in source zone ahead of node zone",
			occ: events.Occurrence{
				StartTime: time.Date(2026, 11, 1, 0, 0, 0, 0, paris),
				IsAllDay:  true,
				Timezone:  "Europe/Paris",
			},
			wantStart:  "2026-11-01",
			wantAllDay: true,
		},
		{
			name: "timed midnight occurrence emits RFC 3339",
			occ: events.Occurrence{
				StartTime: midnight,
				Timezone:  "America/Toronto",
			},
			wantStart:  "2026-11-01T00:00:00-04:00",
			wantAllDay: false,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			repo := stubEventsRepo{
				listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
					return events.ListResult{}, nil
				},
				getFn: func(_ string) (*events.Event, error) {
					return &events.Event{
						ULID:           "01J0KXMQZ8RPXJPN8J9Q6TK0WP",
						Name:           "Art Show",
						LifecycleState: "published",
						Occurrences:    []events.Occurrence{tc.occ},
					}, nil
				},
			}

			h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
			h.Loc = toronto
			req := httptest.NewRequest(http.MethodGet, "/api/v1/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP", nil)
			req.SetPathValue("id", "01J0KXMQZ8RPXJPN8J9Q6TK0WP")
			res := httptest.NewRecorder()

			h.Get(res, req)

			require.Equal(t, http.StatusOK, res.Code)
			var payload map[string]any
			require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))
			require.Equal(t, tc.wantStart, payload["startDate"])

			if tc.wantAllDay {
				require.Equal(t, true, payload["allDay"])
			} else {
				require.NotContains(t, payload, "allDay", "timed occurrence must not emit allDay")
			}
		})
	}
}

func TestEventsHandlerListServiceError(t *testing.T) {
	repo := stubEventsRepo{
		listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
			return events.ListResult{}, errors.New("boom")
		},
		getFn: func(_ string) (*events.Event, error) {
			return nil, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	params := url.Values{}
	params.Set("limit", "1")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events?"+params.Encode(), nil)
	res := httptest.NewRecorder()

	h.List(res, req)

	require.Equal(t, http.StatusInternalServerError, res.Code)
}

func TestEventsHandlerCreateUsesIdempotencyHeader(t *testing.T) {
	repo := stubEventsRepo{
		listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
			return events.ListResult{}, nil
		},
		getFn: func(_ string) (*events.Event, error) {
			return nil, nil
		},
		idemKeyFn: func(key string) (*events.IdempotencyKey, error) {
			require.Equal(t, "abc-123", key)
			return nil, events.ErrNotFound
		},
		idemInsert: func(params events.IdempotencyKeyCreateParams) (*events.IdempotencyKey, error) {
			require.Equal(t, "abc-123", params.Key)
			return &events.IdempotencyKey{Key: params.Key}, nil
		},
		idemUpdate: func(key string, eventID string, eventULID string) error {
			require.Equal(t, "abc-123", key)
			return nil
		},
	}

	service := events.NewService(repo)
	ingest := events.NewIngestService(repo, "example.org", "America/Toronto", config.ValidationConfig{RequireImage: true, AllowTestDomains: true}, zerolog.Nop())
	h := NewEventsHandler(service, ingest, nil, nil, nil, "test", "https://example.org", zerolog.Nop())

	body := `{"name":"Jazz","startDate":"2026-07-10T19:00:00Z"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/events", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(middleware.IdempotencyHeader, "abc-123")
	rec := httptest.NewRecorder()

	middleware.Idempotency(http.HandlerFunc(h.Create)).ServeHTTP(rec, req)

	require.Contains(t, []int{http.StatusCreated, http.StatusConflict, http.StatusBadRequest}, rec.Code)
}

func TestEventsHandlerListDefaultStartDate(t *testing.T) {
	// When no date params are provided, startDate should default to today so past events
	// are excluded.
	var capturedFilters events.Filters
	repo := stubEventsRepo{
		listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
			capturedFilters = filters
			return events.ListResult{}, nil
		},
		getFn: func(_ string) (*events.Event, error) {
			return nil, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	h.Loc = time.UTC
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events", nil)
	res := httptest.NewRecorder()

	h.List(res, req)

	require.Equal(t, http.StatusOK, res.Code)
	require.NotNil(t, capturedFilters.StartDate, "startDate should be defaulted to today")
	now := time.Now().In(time.UTC)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	require.Equal(t, today, *capturedFilters.StartDate)
}

// TestEventsHandlerGetMultipleOccurrencesSubEvent verifies that when an event
// has multiple occurrences, the Get handler populates the "subEvent" array in
// the JSON-LD response with one entry per occurrence — fixing the admin detail
// UI bug where only a single synthetic occurrence was shown.
// It also pins the full serialization of name, endDate, doorTime, and
// virtualLocation so regressions in those fields are caught immediately.
func TestEventsHandlerGetMultipleOccurrencesSubEvent(t *testing.T) {
	toronto, err := time.LoadLocation("America/Toronto")
	require.NoError(t, err)

	t0 := time.Date(2026, 7, 10, 19, 0, 0, 0, time.UTC)
	t0end := time.Date(2026, 7, 10, 22, 0, 0, 0, time.UTC)
	t0door := time.Date(2026, 7, 10, 18, 30, 0, 0, time.UTC)
	virtualURL := "https://stream.example.org/weekly-jazz"
	t1 := time.Date(2026, 7, 17, 19, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 7, 24, 19, 0, 0, 0, time.UTC)

	repo := stubEventsRepo{
		getFn: func(_ string) (*events.Event, error) {
			return &events.Event{
				Name:           "Weekly Jazz",
				LifecycleState: "published",
				Occurrences: []events.Occurrence{
					// First occurrence: full fields — endDate, doorTime, virtualURL
					{
						StartTime:  t0,
						EndTime:    &t0end,
						DoorTime:   &t0door,
						VirtualURL: &virtualURL,
						Timezone:   "America/Toronto",
					},
					// Second and third: minimal occurrences
					{StartTime: t1, Timezone: "America/Toronto"},
					{StartTime: t2, Timezone: "America/Toronto"},
				},
			}, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP", nil)
	req.SetPathValue("id", "01J0KXMQZ8RPXJPN8J9Q6TK0WP")
	res := httptest.NewRecorder()

	h.Get(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))

	subEvent, ok := payload["subEvent"]
	require.True(t, ok, "response must contain 'subEvent' key")

	subEvents, ok := subEvent.([]any)
	require.True(t, ok, "subEvent must be an array")
	require.Len(t, subEvents, 3, "subEvent should contain one entry per occurrence")

	// --- occurrence 0: full fields ---
	m0, ok := subEvents[0].(map[string]any)
	require.True(t, ok, "subEvent[0] must be an object")
	require.Equal(t, "Weekly Jazz", m0["name"], "subEvent[0].name must equal event name")
	require.Equal(t, t0.In(toronto).Format(time.RFC3339), m0["startDate"], "subEvent[0].startDate mismatch")
	require.Equal(t, t0end.In(toronto).Format(time.RFC3339), m0["endDate"], "subEvent[0].endDate mismatch")
	require.Equal(t, t0door.In(toronto).Format(time.RFC3339), m0["doorTime"], "subEvent[0].doorTime mismatch")
	require.Equal(t, "America/Toronto", m0["timezone"], "subEvent[0].timezone mismatch")
	loc0, ok := m0["location"].(map[string]any)
	require.True(t, ok, "subEvent[0].location must be an object (VirtualLocation)")
	require.Equal(t, "VirtualLocation", loc0["@type"], "subEvent[0].location.@type mismatch")
	require.Equal(t, virtualURL, loc0["url"], "subEvent[0].location.url mismatch")

	// --- occurrences 1 & 2: name + startDate present; optional fields absent ---
	for i, entry := range subEvents[1:] {
		idx := i + 1
		m, ok := entry.(map[string]any)
		require.True(t, ok, "subEvent[%d] must be an object", idx)
		require.Equal(t, "Weekly Jazz", m["name"], "subEvent[%d].name must equal event name", idx)
		require.Equal(t, []time.Time{t1, t2}[i].In(toronto).Format(time.RFC3339), m["startDate"], "subEvent[%d].startDate mismatch", idx)
		require.Equal(t, "America/Toronto", m["timezone"], "subEvent[%d].timezone mismatch", idx)
		require.Empty(t, m["endDate"], "subEvent[%d].endDate should be absent for minimal occurrence", idx)
		require.Empty(t, m["doorTime"], "subEvent[%d].doorTime should be absent for minimal occurrence", idx)
		require.Nil(t, m["location"], "subEvent[%d].location should be absent for non-virtual occurrence", idx)
	}
}

// TestEventsHandlerGetSubEventMixedZoneLabel verifies that each subEvent entry's
// timezone label matches the numeric offset in its startDate, even when an
// occurrence's stored per-occurrence zone differs from the node zone. This
// guards the fix where the subEvent timezone label used to be the stored
// per-occurrence zone while startDate was rendered in the node zone, so the
// offset and the label disagreed for mixed-zone occurrences.
func TestEventsHandlerGetSubEventMixedZoneLabel(t *testing.T) {
	toronto, err := time.LoadLocation("America/Toronto")
	require.NoError(t, err)

	start := time.Date(2026, 7, 10, 19, 0, 0, 0, time.UTC)

	repo := stubEventsRepo{
		getFn: func(_ string) (*events.Event, error) {
			return &events.Event{
				Name:           "Cross-Canada Series",
				LifecycleState: "published",
				Occurrences: []events.Occurrence{
					{StartTime: start, Timezone: "America/Toronto"},
					{StartTime: start, Timezone: "America/Vancouver"},
				},
			}, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	h.Loc = toronto
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP", nil)
	req.SetPathValue("id", "01J0KXMQZ8RPXJPN8J9Q6TK0WP")
	res := httptest.NewRecorder()

	h.Get(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))

	subEvent, ok := payload["subEvent"].([]any)
	require.True(t, ok, "response must contain a subEvent array")

	zones := []string{"America/Toronto", "America/Vancouver"}
	require.Len(t, subEvent, len(zones), "subEvent should contain one entry per occurrence")

	for i, zone := range zones {
		loc, err := time.LoadLocation(zone)
		require.NoError(t, err)

		m, ok := subEvent[i].(map[string]any)
		require.True(t, ok, "subEvent[%d] must be an object", i)

		// The label and the offset in startDate must agree.
		require.Equal(t, zone, m["timezone"], "subEvent[%d].timezone label mismatch", i)
		require.Equal(t, start.In(loc).Format(time.RFC3339), m["startDate"],
			"subEvent[%d].startDate must be rendered in the occurrence zone", i)
	}
}

// stubPlaceResolver is a minimal EventPlaceResolver for handler tests.
type stubPlaceResolver struct {
	getByULIDFn func(ctx context.Context, ulid string) (*places.Place, error)
}

func (s stubPlaceResolver) GetByULID(ctx context.Context, ulid string) (*places.Place, error) {
	if s.getByULIDFn != nil {
		return s.getByULIDFn(ctx, ulid)
	}
	return nil, places.ErrNotFound
}

// TestEventsHandlerGetSubEventPhysicalVenueOverride verifies that the Get handler
// includes per-occurrence physical venue data in the subEvent array.
//
// Previously the serialization only checked for VirtualURL and silently omitted
// occurrence-level venue overrides, so admin detail could hide which specific
// venue an occurrence was at when it differed from the event's primary venue.
//
// This test pins that a subEvent entry's location is an embedded Place object
// (or at minimum a URI string) when the occurrence carries a VenueULID, and that
// occurrences without a venue override emit no location.
func TestEventsHandlerGetSubEventPhysicalVenueOverride(t *testing.T) {
	const overrideULID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	const overrideName = "The Override Venue"
	const overrideCity = "Toronto"

	t0 := time.Date(2026, 8, 1, 19, 0, 0, 0, time.UTC)
	t1 := time.Date(2026, 8, 8, 19, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 8, 15, 19, 0, 0, 0, time.UTC)

	repo := stubEventsRepo{
		getFn: func(_ string) (*events.Event, error) {
			overrideULIDVal := overrideULID
			return &events.Event{
				Name:           "Touring Series",
				LifecycleState: "published",
				Occurrences: []events.Occurrence{
					// First occurrence: has a venue override (different from primary).
					{StartTime: t0, Timezone: "America/Toronto", VenueULID: &overrideULIDVal},
					// Second: no venue override — no location in subEvent.
					{StartTime: t1, Timezone: "America/Toronto"},
					// Third: also no venue override.
					{StartTime: t2, Timezone: "America/Toronto"},
				},
			}, nil
		},
	}

	resolver := stubPlaceResolver{
		getByULIDFn: func(_ context.Context, ulid string) (*places.Place, error) {
			if ulid == overrideULID {
				return &places.Place{
					ULID: overrideULID,
					Name: overrideName,
					City: overrideCity,
				}, nil
			}
			return nil, places.ErrNotFound
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	h.WithPlaceResolver(resolver)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP", nil)
	req.SetPathValue("id", "01J0KXMQZ8RPXJPN8J9Q6TK0WP")
	res := httptest.NewRecorder()

	h.Get(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))

	subEvent, ok := payload["subEvent"]
	require.True(t, ok, "response must contain 'subEvent' key")
	subEvents, ok := subEvent.([]any)
	require.True(t, ok, "subEvent must be an array")
	require.Len(t, subEvents, 3, "subEvent should contain one entry per occurrence")

	// --- occurrence 0: has venue override — subEvent[0].location must be a Place ---
	m0, ok := subEvents[0].(map[string]any)
	require.True(t, ok, "subEvent[0] must be an object")
	loc0, ok := m0["location"].(map[string]any)
	require.True(t, ok, "subEvent[0].location must be an object (Place)")
	require.Equal(t, "Place", loc0["@type"], "subEvent[0].location.@type must be Place")
	require.Equal(t, overrideName, loc0["name"], "subEvent[0].location.name must match override venue")

	// --- occurrences 1 & 2: no venue override — location must be absent ---
	for i, entry := range subEvents[1:] {
		idx := i + 1
		m, ok := entry.(map[string]any)
		require.True(t, ok, "subEvent[%d] must be an object", idx)
		require.Nil(t, m["location"], "subEvent[%d].location must be absent when no venue override", idx)
	}
}

func TestEventsHandlerListSnakeCaseAliasWarning(t *testing.T) {
	repo := stubEventsRepo{
		listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
			return events.ListResult{}, nil
		},
		getFn: func(_ string) (*events.Event, error) {
			return nil, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	h.Loc = time.UTC
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events?start_date=2026-06-01", nil)
	res := httptest.NewRecorder()

	h.List(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var payload listResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))
	require.NotEmpty(t, payload.Warnings, "response should include alias warning")
	require.Contains(t, payload.Warnings[0], "start_date")
}

// TestEventsHandlerGetSubEventVenueURIFallback verifies that when the place resolver
// fails for an occurrence venue, the subEvent entry's location falls back to a URI
// string (rather than being absent or panicking).
//
// This is a regression test for the resolveOccurrenceVenueLocation fallback path:
// an occurrence with a VenueULID whose resolver lookup errors must still emit a
// non-nil location using the canonical place URI as a stub.
func TestEventsHandlerGetSubEventVenueURIFallback(t *testing.T) {
	const venueULID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

	t0 := time.Date(2026, 9, 1, 19, 0, 0, 0, time.UTC)

	venueULIDVal := venueULID
	repo := stubEventsRepo{
		getFn: func(_ string) (*events.Event, error) {
			return &events.Event{
				Name:           "Fallback URI Event",
				LifecycleState: "published",
				Occurrences: []events.Occurrence{
					{StartTime: t0, Timezone: "America/Toronto", VenueULID: &venueULIDVal},
				},
			}, nil
		},
	}

	// Resolver always fails — must trigger URI fallback.
	resolver := stubPlaceResolver{
		getByULIDFn: func(_ context.Context, _ string) (*places.Place, error) {
			return nil, places.ErrNotFound
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	h.WithPlaceResolver(resolver)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP", nil)
	req.SetPathValue("id", "01J0KXMQZ8RPXJPN8J9Q6TK0WP")
	res := httptest.NewRecorder()

	h.Get(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))

	subEvent, ok := payload["subEvent"]
	require.True(t, ok, "response must contain 'subEvent' key")
	subEvents, ok := subEvent.([]any)
	require.True(t, ok, "subEvent must be an array")
	require.Len(t, subEvents, 1)

	m0, ok := subEvents[0].(map[string]any)
	require.True(t, ok, "subEvent[0] must be an object")

	// When the resolver fails, location must fall back to the place URI string —
	// not nil/absent, not a panic.
	loc := m0["location"]
	require.NotNil(t, loc, "subEvent[0].location must be a URI string (resolver-fallback), not nil")
	locStr, ok := loc.(string)
	require.True(t, ok, "subEvent[0].location must be a string URI when resolver fails, got %T", loc)
	require.Contains(t, locStr, venueULID, "URI fallback must contain the venue ULID")
}

func TestEventsHandlerGetRecurringEventHasEventSchedule(t *testing.T) {
	toronto, err := time.LoadLocation("America/Toronto")
	require.NoError(t, err)
	// SeriesStart/SeriesEnd are stored as local-midnight instants in the
	// recurrence TZID (see RecurrenceRule), so they are anchored to Toronto here.
	seriesStart := time.Date(2026, 7, 1, 0, 0, 0, 0, toronto)
	seriesEnd := time.Date(2026, 9, 30, 0, 0, 0, 0, toronto)

	repo := stubEventsRepo{
		getFn: func(_ string) (*events.Event, error) {
			return &events.Event{
				Name:           "Weekly Jazz Series",
				LifecycleState: "published",
				ULID:           "01J0KXMQZ8RPXJPN8J9Q6TK0WP",
				Recurrence: &events.RecurrenceRule{
					RRule:       "FREQ=WEEKLY;BYDAY=MO,WE",
					TZID:        "America/Toronto",
					SeriesStart: &seriesStart,
					SeriesEnd:   &seriesEnd,
				},
				Occurrences: []events.Occurrence{
					{StartTime: time.Date(2026, 7, 10, 19, 0, 0, 0, time.UTC), Timezone: "America/Toronto"},
				},
			}, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP", nil)
	req.SetPathValue("id", "01J0KXMQZ8RPXJPN8J9Q6TK0WP")
	res := httptest.NewRecorder()

	h.Get(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))

	es, ok := payload["eventSchedule"]
	require.True(t, ok, "response must contain 'eventSchedule' key for recurring event")

	sched, ok := es.(map[string]any)
	require.True(t, ok, "eventSchedule must be an object")
	require.Equal(t, "Schedule", sched["@type"], "eventSchedule.@type must be Schedule")
	require.Equal(t, "P1W", sched["repeatFrequency"], "repeatFrequency must be P1W for WEEKLY")

	byDay, ok := sched["byDay"].([]any)
	require.True(t, ok, "byDay must be an array")
	require.Len(t, byDay, 2)
	require.Equal(t, "Monday", byDay[0])
	require.Equal(t, "Wednesday", byDay[1])

	require.Equal(t, "America/Toronto", sched["scheduleTimezone"])
	require.Equal(t, "2026-07-01", sched["startDate"], "startDate must use date-only format from SeriesStart")
	require.Equal(t, "2026-09-30", sched["endDate"], "endDate must use date-only format from SeriesEnd")
}

func TestEventsHandlerGetRecurringEventScheduleFallbackToOccurrences(t *testing.T) {
	t0 := time.Date(2026, 7, 10, 19, 0, 0, 0, time.UTC)

	repo := stubEventsRepo{
		getFn: func(_ string) (*events.Event, error) {
			return &events.Event{
				Name:           "Weekly Jazz Series",
				ULID:           "01J0KXMQZ8RPXJPN8J9Q6TK0WP",
				LifecycleState: "published",
				Recurrence: &events.RecurrenceRule{
					RRule: "FREQ=WEEKLY;BYDAY=MO",
					TZID:  "America/Toronto",
				},
				Occurrences: []events.Occurrence{
					{StartTime: t0, Timezone: "America/Toronto"},
				},
			}, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP", nil)
	req.SetPathValue("id", "01J0KXMQZ8RPXJPN8J9Q6TK0WP")
	res := httptest.NewRecorder()

	h.Get(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))

	es, ok := payload["eventSchedule"]
	require.True(t, ok, "response must contain 'eventSchedule' key for recurring event")

	sched, ok := es.(map[string]any)
	require.True(t, ok, "eventSchedule must be an object")
	require.Equal(t, "2026-07-10", sched["startDate"], "startDate must fall back to first occurrence when SeriesStart is nil")
	_, hasEndDate := sched["endDate"]
	require.False(t, hasEndDate, "endDate must be absent when SeriesEnd is nil and no last occurrence EndTime")
}

func TestEventsHandlerGetNonRecurringEventNoEventSchedule(t *testing.T) {
	t0 := time.Date(2026, 7, 10, 19, 0, 0, 0, time.UTC)

	repo := stubEventsRepo{
		getFn: func(_ string) (*events.Event, error) {
			return &events.Event{
				Name:           "One-off Gig",
				LifecycleState: "published",
				ULID:           "01J0KXMQZ8RPXJPN8J9Q6TK0WP",
				Recurrence:     nil,
				Occurrences:    []events.Occurrence{{StartTime: t0}},
			}, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP", nil)
	req.SetPathValue("id", "01J0KXMQZ8RPXJPN8J9Q6TK0WP")
	res := httptest.NewRecorder()

	h.Get(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))

	_, hasSchedule := payload["eventSchedule"]
	require.False(t, hasSchedule, "non-recurring event must not contain 'eventSchedule' key")
}

func TestEventsHandlerGetEventScheduleWithInterval(t *testing.T) {
	t0 := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)

	repo := stubEventsRepo{
		getFn: func(_ string) (*events.Event, error) {
			return &events.Event{
				Name:           "Biweekly Meetup",
				LifecycleState: "published",
				ULID:           "01J0KXMQZ8RPXJPN8J9Q6TK0WP",
				Recurrence: &events.RecurrenceRule{
					RRule: "FREQ=WEEKLY;INTERVAL=2;BYDAY=FR",
					TZID:  "US/Eastern",
				},
				Occurrences: []events.Occurrence{
					{StartTime: t0, Timezone: "US/Eastern"},
				},
			}, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP", nil)
	req.SetPathValue("id", "01J0KXMQZ8RPXJPN8J9Q6TK0WP")
	res := httptest.NewRecorder()

	h.Get(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))

	es, ok := payload["eventSchedule"]
	require.True(t, ok, "response must contain 'eventSchedule' key")
	sched := es.(map[string]any)
	require.Equal(t, "P2W", sched["repeatFrequency"], "INTERVAL=2 WEEKLY should produce P2W")
}

func torontoLoc(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/Toronto")
	require.NoError(t, err, "America/Toronto must be loadable (tzdata required)")
	return loc
}

// TestEventsHandlerListEmitsNodeTimeZone verifies the list envelope advertises
// the node's IANA zone once and that item startDate is rendered in local civil
// time with a DST-correct offset (not the container's UTC "Z").
func TestEventsHandlerListEmitsNodeTimeZone(t *testing.T) {
	start := time.Date(2026, 7, 10, 23, 0, 0, 0, time.UTC)

	repo := stubEventsRepo{
		listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
			return events.ListResult{
				Events: []events.Event{{
					Name:        "Summer Concert",
					Occurrences: []events.Occurrence{{StartTime: start}},
				}},
			}, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	h.Loc = torontoLoc(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/events?limit=1", nil)
	res := httptest.NewRecorder()
	h.List(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var payload listResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))
	require.Equal(t, "America/Toronto", payload.TimeZone)

	items, ok := payload.Items.([]any)
	require.True(t, ok)
	require.Len(t, items, 1)
	item0, ok := items[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "2026-07-10T19:00:00-04:00", item0["startDate"])
}

// TestEventsHandlerListStartDateDSTBoundary verifies the local civil day and
// offset flip correctly across the DST transitions.
func TestEventsHandlerListStartDateDSTBoundary(t *testing.T) {
	cases := []struct {
		name     string
		instant  string
		expected string
	}{
		{"fall-back after transition", "2026-11-01T06:30:00Z", "2026-11-01T01:30:00-05:00"},
		{"spring-forward after transition", "2027-03-14T07:30:00Z", "2027-03-14T03:30:00-04:00"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start, err := time.Parse(time.RFC3339, tc.instant)
			require.NoError(t, err)

			repo := stubEventsRepo{
				listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
					return events.ListResult{
						Events: []events.Event{{
							Name:        "Boundary Event",
							Occurrences: []events.Occurrence{{StartTime: start}},
						}},
					}, nil
				},
			}
			h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
			h.Loc = torontoLoc(t)

			req := httptest.NewRequest(http.MethodGet, "/api/v1/events", nil)
			res := httptest.NewRecorder()
			h.List(res, req)

			require.Equal(t, http.StatusOK, res.Code)

			var payload map[string]any
			require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))
			items, ok := payload["items"].([]any)
			require.True(t, ok)
			require.Len(t, items, 1)
			item0, ok := items[0].(map[string]any)
			require.True(t, ok)
			require.Equal(t, tc.expected, item0["startDate"])
		})
	}
}

// TestEventsHandlerGetEmitsNodeTimeZone verifies single-event detail carries a
// timeZone field and a DST-correct startDate offset.
func TestEventsHandlerGetEmitsNodeTimeZone(t *testing.T) {
	start := time.Date(2026, 7, 10, 23, 0, 0, 0, time.UTC)

	repo := stubEventsRepo{
		getFn: func(_ string) (*events.Event, error) {
			return &events.Event{
				Name:           "Summer Concert",
				LifecycleState: "published",
				Occurrences:    []events.Occurrence{{StartTime: start}},
			}, nil
		},
	}

	h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	h.Loc = torontoLoc(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP", nil)
	req.SetPathValue("id", "01J0KXMQZ8RPXJPN8J9Q6TK0WP")
	res := httptest.NewRecorder()
	h.Get(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))
	require.Equal(t, "America/Toronto", payload["timeZone"])
	require.Equal(t, "2026-07-10T19:00:00-04:00", payload["startDate"])
}

// anchorAllDayForHandlerTest is the in-memory stand-in for the Postgres
// anchoring authority; handler tests that exercise all-day writes use zones
// where the host and database agree.
func anchorAllDayForHandlerTest(start time.Time, end *time.Time, timezone string) (time.Time, *time.Time, error) {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		loc = time.UTC
	}
	y, m, d := start.Date()
	startOut := time.Date(y, m, d, 0, 0, 0, 0, loc)
	var endOut *time.Time
	if end != nil {
		ey, em, ed := end.Date()
		e := time.Date(ey, em, ed, 0, 0, 0, 0, loc)
		endOut = &e
	}
	return startOut, endOut, nil
}

func TestEventsHandlerProximityInvalidInput(t *testing.T) {
	for _, query := range []string{"near_lat=0", "radius=5", "near_lat=NaN&near_lon=0", "near_lat=0&near_lon=0&radius=101"} {
		t.Run(query, func(t *testing.T) {
			repo := stubEventsRepo{listFn: func(events.Filters, events.Pagination) (events.ListResult, error) {
				t.Error("invalid proximity reached repository")
				return events.ListResult{}, nil
			}}
			h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
			req := httptest.NewRequest(http.MethodGet, "/api/v1/events?"+query, nil)
			res := httptest.NewRecorder()
			h.List(res, req)
			require.Equal(t, http.StatusBadRequest, res.Code)
			require.Equal(t, "application/problem+json", res.Header().Get("Content-Type"))
			var problem map[string]any
			require.NoError(t, json.Unmarshal(res.Body.Bytes(), &problem))
			for _, key := range []string{"type", "title", "status", "detail", "instance"} {
				require.Contains(t, problem, key)
			}
		})
	}
}

func TestEventsHandlerProximityConfiguration(t *testing.T) {
	for _, tc := range []struct {
		query  string
		status int
		radius float64
		max    float64
	}{
		{"near_lat=0&near_lon=0", http.StatusOK, 2.5, 7},
		{"near_lat=0&near_lon=0&radius=7", http.StatusOK, 7, 7},
		{"near_lat=0&near_lon=0&radius=7.01", http.StatusBadRequest, 0, 7},
		{"near_lat=0&near_lon=0&radius=200", http.StatusOK, 200, 250},
		{"near_lat=0&near_lon=0&radius=251", http.StatusBadRequest, 0, 250},
	} {
		t.Run(tc.query, func(t *testing.T) {
			called := false
			repo := stubEventsRepo{listFn: func(filters events.Filters, _ events.Pagination) (events.ListResult, error) {
				called = true
				require.True(t, filters.PublicOnly)
				require.NotNil(t, filters.Latitude)
				require.NotNil(t, filters.Longitude)
				require.Equal(t, 0.0, *filters.Latitude)
				require.Equal(t, 0.0, *filters.Longitude)
				require.Equal(t, tc.radius, *filters.RadiusKm)
				return events.ListResult{}, nil
			}}
			svc := events.NewService(repo).WithEventSearchConfig(config.EventSearchConfig{DefaultRadiusKM: 2.5, MaxRadiusKM: tc.max})
			h := NewEventsHandler(svc, nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
			req := httptest.NewRequest(http.MethodGet, "/api/v1/events?"+tc.query, nil)
			req.Header.Set("Accept", "application/ld+json")
			res := httptest.NewRecorder()
			h.List(res, req)
			require.Equal(t, tc.status, res.Code)
			require.Equal(t, tc.status == http.StatusOK, called)
			if tc.status == http.StatusBadRequest {
				require.Contains(t, res.Body.String(), strconv.FormatFloat(tc.max, 'g', -1, 64)+" km")
			} else {
				require.Contains(t, res.Header().Get("Content-Type"), "application/ld+json")
			}
		})
	}
}

func TestEventsHandlerListIncludeTotal(t *testing.T) {
	for _, tc := range []struct {
		name    string
		query   string
		include bool
		status  int
	}{
		{"omitted", "", false, http.StatusOK},
		{"false", "?include_total=false", false, http.StatusOK},
		{"true", "?include_total=true", true, http.StatusOK},
		{"invalid", "?include_total=yes", false, http.StatusBadRequest},
		{"duplicate", "?include_total=true&include_total=true", false, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := stubEventsRepo{
				listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
					require.Equal(t, tc.include, pagination.IncludeTotal)
					var result events.ListResult
					if pagination.IncludeTotal {
						var total int64
						result.Total = &total
					}
					return result, nil
				},
			}
			h := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
			req := httptest.NewRequest(http.MethodGet, "/api/v1/events"+tc.query, nil)
			req.Header.Set("Accept", "application/ld+json")
			res := httptest.NewRecorder()
			h.List(res, req)
			require.Equal(t, tc.status, res.Code)
			if tc.status == http.StatusOK {
				require.Equal(t, "application/ld+json", res.Header().Get("Content-Type"))
				var body map[string]any
				require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
				if tc.include {
					require.Equal(t, float64(0), body["total"])
				} else {
					require.NotContains(t, body, "total")
				}
				require.NotContains(t, body, "warnings")
			}
		})
	}
}

func TestEventsHandlerListPageIncludeTotal(t *testing.T) {
	for _, accept := range []string{"application/ld+json", "application/json", "text/html"} {
		t.Run(accept, func(t *testing.T) {
			include := accept != "text/html"
			repo := stubEventsRepo{
				listFn: func(_ events.Filters, pagination events.Pagination) (events.ListResult, error) {
					require.Equal(t, include, pagination.IncludeTotal)
					if include {
						total := int64(0)
						return events.ListResult{Total: &total}, nil
					}
					return events.ListResult{}, nil
				},
			}
			handler := NewEventsHandler(events.NewService(repo), nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
			request := httptest.NewRequest(http.MethodGet, "/events?include_total=true", nil)
			request.Header.Set("Accept", accept)
			response := httptest.NewRecorder()
			handler.ListPage(response, request)
			require.Equal(t, http.StatusOK, response.Code)
			if include {
				var body map[string]any
				require.NoError(t, json.NewDecoder(response.Body).Decode(&body))
				require.Equal(t, float64(0), body["total"])
			} else {
				require.Contains(t, response.Header().Get("Content-Type"), "text/html")
			}
		})
	}
}

func (m stubEventsRepo) FindPlaceByNameAndLocality(_ context.Context, name, locality, region string) (*events.PlaceRecord, error) {
	return nil, events.ErrNotFound
}
func (m stubEventsRepo) EventSuppressesCrossWeekWarning(_ context.Context, _ string) (bool, error) {
	return false, nil
}
