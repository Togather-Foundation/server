package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Togather-Foundation/server/internal/audit"
	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func runBulkReview(t *testing.T, handler *AdminReviewQueueHandler, maxItems int, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/review-queue/batch", strings.NewReader(body))
	req = withAdminUser(req, "admin")
	rec := httptest.NewRecorder()
	handler.BulkReview(maxItems)(rec, req)
	return rec
}

func TestBulkReviewRejectsInvalidRequestBeforeFetchingItems(t *testing.T) {
	for name, body := range map[string]string{
		"missing ids":       `{"action":"approve"}`,
		"no ids":            `{"ids":[],"action":"approve"}`,
		"over limit":        `{"ids":[1,2,3],"action":"approve"}`,
		"repeated ID":       `{"ids":[1,1],"action":"approve"}`,
		"zero ID":           `{"ids":[1,0],"action":"approve"}`,
		"negative ID":       `{"ids":[1,-1],"action":"approve"}`,
		"overflow ID":       `{"ids":[1,4294967297],"action":"approve"}`,
		"unrecognized":      `{"ids":[1],"action":"fix"}`,
		"blank reason":      `{"ids":[1],"action":"reject","reason":"  "}`,
		"notes on reject":   `{"ids":[1],"action":"reject","reason":"Cancelled","notes":"Ignore"}`,
		"reason on approve": `{"ids":[1],"action":"approve","reason":"Cancelled"}`,
		"null dry run":      `{"ids":[1],"action":"approve","dry_run":null}`,
		"unknown field":     `{"ids":[1],"action":"approve","dryRun":true}`,
		"malformed":         `{"ids":[1],"action":"approve"`,
		"trailing object":   `{"ids":[1],"action":"approve"} {}`,
	} {
		t.Run(name, func(t *testing.T) {
			repo := new(MockRepository)
			handler := &AdminReviewQueueHandler{
				Repository:   repo,
				AdminService: events.NewAdminService(repo, true, "America/Toronto", config.ValidationConfig{}, "https://example.org", zerolog.Nop()),
				Env:          "test",
			}
			rec := runBulkReview(t, handler, 2, body)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
			require.Empty(t, repo.Calls)
		})
	}
}

func TestBulkReviewPreviewChecksEligibilityInInputOrder(t *testing.T) {
	const eventULID = "01HTEST0000000000000000001"
	repo := new(MockRepository)
	pending := testReviewQueueEntry(9, eventULID)
	stale := testReviewQueueEntry(2, eventULID)
	stale.Status = "approved"
	missingEvent := testReviewQueueEntry(5, "01HTEST0000000000000000005")
	repo.On("GetReviewQueueEntry", mock.Anything, 9).Return(pending, nil).Once()
	repo.On("GetByULID", mock.Anything, eventULID).Return(&events.Event{LifecycleState: "pending_review"}, nil).Once()
	repo.On("GetReviewQueueEntry", mock.Anything, 2).Return(stale, nil).Once()
	repo.On("GetReviewQueueEntry", mock.Anything, 4).Return(nil, events.ErrNotFound).Once()
	repo.On("GetReviewQueueEntry", mock.Anything, 5).Return(missingEvent, nil).Once()
	repo.On("GetByULID", mock.Anything, missingEvent.EventULID).Return(nil, events.ErrNotFound).Once()
	var auditLog bytes.Buffer
	handler := &AdminReviewQueueHandler{
		Repository:  repo,
		AuditLogger: audit.NewLoggerWithZerolog(zerolog.New(&auditLog)),
		Env:         "test",
	}

	rec := runBulkReview(t, handler, 4, `{"ids":[9,2,4,5],"action":"approve","dry_run":true}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var got bulkReviewResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.True(t, got.DryRun)
	require.Len(t, got.Results, 4)
	for i, want := range []bulkReviewResult{
		{ID: 9, Status: "eligible"},
		{ID: 2, Status: "skipped"},
		{ID: 4, Status: "not_found"},
		{ID: 5, Status: "not_found"},
	} {
		require.Equal(t, want.ID, got.Results[i].ID)
		require.Equal(t, want.Status, got.Results[i].Status)
	}
	require.Empty(t, auditLog.String())
	repo.AssertExpectations(t)
}

func TestBulkReviewUsesNormalApproveAndReject(t *testing.T) {
	for _, action := range []string{"approve", "reject"} {
		t.Run(action, func(t *testing.T) {
			const eventULID = "01HTEST0000000000000000001"
			entry := testReviewQueueEntry(1, eventULID)
			updated := *entry
			event := &events.Event{ID: "test-event-id", ULID: eventULID, Name: "Test Event", LifecycleState: "pending_review"}
			repo := new(MockRepository)
			setupTxMock(repo)
			repo.On("GetReviewQueueEntry", mock.Anything, 1).Return(entry, nil).Once()
			repo.On("LockReviewQueueEntryForUpdate", mock.Anything, 1).Return(entry, nil).Once()
			repo.On("LockEventForUpdate", mock.Anything, entry.EventID).Return(nil).Once()
			repo.On("GetByULID", mock.Anything, eventULID).Return(event, nil).Once()
			repo.On("GetReviewQueueEntry", mock.Anything, 2).Return(nil, events.ErrNotFound).Once()
			var auditLog bytes.Buffer
			handler := &AdminReviewQueueHandler{
				Repository:   repo,
				AdminService: events.NewAdminService(repo, true, "America/Toronto", config.ValidationConfig{}, "https://example.org", zerolog.Nop()),
				AuditLogger:  audit.NewLoggerWithZerolog(zerolog.New(&auditLog)),
				Env:          "test",
			}

			body := `{"ids":[2,1],"action":"approve","notes":"Checked"}`
			if action == "approve" {
				notes := "Checked"
				published := "published"
				updated.Status = "approved"
				repo.On("UpdateEvent", mock.Anything, eventULID, events.UpdateEventParams{LifecycleState: &published}).Return(event, nil).Once()
				repo.On("ApproveReview", mock.Anything, 1, "admin", &notes).Return(&updated, nil).Once()
			} else {
				body = `{"ids":[2,1],"action":"reject","reason":"Cancelled by organizer"}`
				updated.Status = "rejected"
				repo.On("SoftDeleteEvent", mock.Anything, eventULID, "Cancelled by organizer").Return(nil).Once()
				repo.On("CreateTombstone", mock.Anything, mock.MatchedBy(func(p events.TombstoneCreateParams) bool {
					return p.EventID == event.ID && p.Reason == "Cancelled by organizer"
				})).Return(nil).Once()
				repo.On("RejectReview", mock.Anything, 1, "admin", "Cancelled by organizer").Return(&updated, nil).Once()
			}

			rec := runBulkReview(t, handler, 2, body)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			var got bulkReviewResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
			require.False(t, got.DryRun)
			require.Len(t, got.Results, 2)
			require.Equal(t, 2, got.Results[0].ID)
			require.Equal(t, "not_found", got.Results[0].Status)
			require.Equal(t, bulkReviewResult{ID: 1, Status: updated.Status}, got.Results[1])
			repo.AssertExpectations(t)

			// Replaying the decision reads the current review status without making another write.
			repo.On("GetReviewQueueEntry", mock.Anything, 1).Return(&updated, nil).Once()
			repo.On("GetReviewQueueEntry", mock.Anything, 2).Return(nil, events.ErrNotFound).Once()
			rec = runBulkReview(t, handler, 2, body)
			require.Equal(t, http.StatusOK, rec.Code)
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
			require.Equal(t, "skipped", got.Results[1].Status)
			repo.AssertExpectations(t)

			var entryLog struct {
				Audit audit.Entry `json:"audit"`
			}
			// The one successful mutation emits the same resource audit as the
			// single action. Missing rows and the replay do not emit audit entries.
			require.NoError(t, json.Unmarshal(auditLog.Bytes(), &entryLog))
			require.Equal(t, "admin.review."+action, entryLog.Audit.Action)
			require.Equal(t, "1", entryLog.Audit.ResourceID)
			require.Equal(t, "success", entryLog.Audit.Status)
			require.Equal(t, "admin", entryLog.Audit.Details["reviewed_by"])
		})
	}
}

func TestBulkReviewDistinguishesConcurrentConflictAndInternalError(t *testing.T) {
	repo := new(MockRepository)
	setupTxMock(repo)
	entry := testReviewQueueEntry(1, "01HTEST0000000000000000001")
	repo.On("GetReviewQueueEntry", mock.Anything, 1).Return(entry, nil).Once()
	repo.On("LockReviewQueueEntryForUpdate", mock.Anything, 1).Return(nil, events.ErrConflict).Once()
	repo.On("GetReviewQueueEntry", mock.Anything, 2).Return(nil, errors.New("internal database details")).Once()
	handler := &AdminReviewQueueHandler{
		Repository:   repo,
		AdminService: events.NewAdminService(repo, true, "America/Toronto", config.ValidationConfig{}, "https://example.org", zerolog.Nop()),
		Env:          "production",
	}

	rec := runBulkReview(t, handler, 2, `{"ids":[1,2],"action":"approve"}`)
	require.Equal(t, http.StatusOK, rec.Code)
	var got bulkReviewResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Len(t, got.Results, 2)
	require.Equal(t, "conflict", got.Results[0].Status)
	require.Equal(t, "error", got.Results[1].Status)
	require.NotContains(t, rec.Body.String(), "internal database details")
	repo.AssertExpectations(t)
}

func TestBulkReviewRejectsOversizedRequestBeforeFetchingItems(t *testing.T) {
	repo := new(MockRepository)
	handler := &AdminReviewQueueHandler{Repository: repo, Env: "test"}
	for _, body := range []string{
		`{"ids":[1],"action":"approve","notes":"` + strings.Repeat("X", 100),
		`{"ids":[1],"action":"approve"}` + strings.Repeat(" ", 100),
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/review-queue/batch", strings.NewReader(body))
		rec := httptest.NewRecorder()
		req.Body = http.MaxBytesReader(rec, req.Body, 64)
		handler.BulkReview(2)(rec, req)
		require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
		require.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
	}
	require.Empty(t, repo.Calls)
}

func TestBulkReviewSkipsDeletedEvent(t *testing.T) {
	repo := new(MockRepository)
	setupTxMock(repo)
	entry := testReviewQueueEntry(1, "01HTEST0000000000000000001")
	repo.On("GetReviewQueueEntry", mock.Anything, 1).Return(entry, nil).Twice()
	repo.On("LockReviewQueueEntryForUpdate", mock.Anything, 1).Return(entry, nil).Once()
	repo.On("LockEventForUpdate", mock.Anything, entry.EventID).Return(nil).Once()
	repo.On("GetByULID", mock.Anything, entry.EventULID).Return(&events.Event{LifecycleState: "deleted"}, nil).Twice()
	handler := &AdminReviewQueueHandler{
		Repository:   repo,
		AdminService: events.NewAdminService(repo, true, "America/Toronto", config.ValidationConfig{}, "https://example.org", zerolog.Nop()),
		Env:          "test",
	}

	for _, body := range []string{
		`{"ids":[1],"action":"approve","dry_run":true}`,
		`{"ids":[1],"action":"approve"}`,
	} {
		rec := runBulkReview(t, handler, 2, body)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var got bulkReviewResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		require.Equal(t, []bulkReviewResult{{ID: 1, Status: "conflict", Detail: "Event has been deleted"}}, got.Results)
	}
	repo.AssertExpectations(t)
}

func TestBulkRejectProtectsPendingFeedScheduleProposal(t *testing.T) {
	for _, dryRun := range []bool{true, false} {
		entry := testReviewQueueEntry(1, "01HTEST0000000000000000001")
		entry.Warnings = []byte(`[{"code":"feed_schedule_changed"}]`)
		repo := new(MockRepository)
		repo.On("GetReviewQueueEntry", mock.Anything, 1).Return(entry, nil).Once()
		body := `{"ids":[1],"action":"reject","reason":"Bad proposal"}`
		if dryRun {
			body = `{"ids":[1],"action":"reject","reason":"Bad proposal","dry_run":true}`
			repo.On("GetByULID", mock.Anything, entry.EventULID).Return(&events.Event{LifecycleState: "published"}, nil).Once()
		} else {
			setupTxMock(repo)
			repo.On("LockReviewQueueEntryForUpdate", mock.Anything, 1).Return(entry, nil).Once()
		}
		handler := &AdminReviewQueueHandler{
			Repository:   repo,
			AdminService: events.NewAdminService(repo, true, "America/Toronto", config.ValidationConfig{}, "https://example.org", zerolog.Nop()),
		}
		rec := runBulkReview(t, handler, 2, body)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var got bulkReviewResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		require.Equal(t, dryRun, got.DryRun)
		require.Len(t, got.Results, 1)
		require.Equal(t, "conflict", got.Results[0].Status)
		require.Contains(t, got.Results[0].Detail, "Decline the feed schedule change")
		repo.AssertExpectations(t)
	}
}
