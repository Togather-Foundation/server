package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"

	"github.com/Togather-Foundation/server/internal/api/problem"
	"github.com/Togather-Foundation/server/internal/domain/events"
)

type bulkReviewRequest struct {
	IDs    []int            `json:"ids"`
	Action string           `json:"action"`
	DryRun bulkReviewDryRun `json:"dry_run"`
	Notes  string           `json:"notes"`
	Reason string           `json:"reason"`
}

// bulkReviewDryRun distinguishes an omitted flag from an explicit invalid
// flag. The standard bool decoder would silently treat JSON null as false.
type bulkReviewDryRun bool

func (flag *bulkReviewDryRun) UnmarshalJSON(data []byte) error {
	switch string(data) {
	case "true":
		*flag = true
	case "false":
		*flag = false
	default:
		return errors.New("dry_run must be a boolean")
	}
	return nil
}

type bulkReviewResult struct {
	ID     int    `json:"id"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type bulkReviewResponse struct {
	DryRun  bool               `json:"dry_run"`
	Results []bulkReviewResult `json:"results"`
}

// BulkReview previews or applies one decision to explicitly selected review
// IDs. Each decision uses the existing per-review transaction and audit.
func (h *AdminReviewQueueHandler) BulkReview(maxItems int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req, err := decodeBulkReviewRequest(r.Body, maxItems)
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				problem.Write(w, r, http.StatusRequestEntityTooLarge, "https://sel.events/problems/request-too-large", "Request body too large", err, h.Env)
				return
			}
			problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid bulk review request", nil, h.Env, problem.WithDetail(err.Error()))
			return
		}
		if h.Repository == nil || (!req.DryRun && h.AdminService == nil) {
			problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", nil, h.Env)
			return
		}

		out := bulkReviewResponse{DryRun: bool(req.DryRun), Results: make([]bulkReviewResult, 0, len(req.IDs))}
		for _, id := range req.IDs {
			out.Results = append(out.Results, h.processBulkReviewItem(r, id, req))
		}
		writeJSON(w, http.StatusOK, out, "application/json")
	}
}

func decodeBulkReviewRequest(body io.Reader, maxItems int) (bulkReviewRequest, error) {
	var req bulkReviewRequest
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, fmt.Errorf("invalid JSON object: %w", err)
	}
	if err := dec.Decode(new(json.RawMessage)); err == nil {
		return req, errors.New("request must contain exactly one JSON object")
	} else if !errors.Is(err, io.EOF) {
		return req, fmt.Errorf("invalid trailing data: %w", err)
	}
	switch req.Action {
	case "approve":
		if req.Reason != "" {
			return req, errors.New("reason can only be used when rejecting reviews")
		}
	case "reject":
		if strings.TrimSpace(req.Reason) == "" {
			return req, errors.New("reason is required when rejecting reviews")
		}
		if req.Notes != "" {
			return req, errors.New("notes can only be used when approving reviews")
		}
	default:
		return req, errors.New("action must be approve or reject")
	}
	if len(req.IDs) == 0 || len(req.IDs) > maxItems {
		return req, fmt.Errorf("ids must contain between 1 and %d review IDs", maxItems)
	}
	seen := make(map[int]struct{}, len(req.IDs))
	for _, id := range req.IDs {
		if id <= 0 || id > math.MaxInt32 {
			return req, errors.New("review IDs must be positive 32-bit integers")
		}
		if _, ok := seen[id]; ok {
			return req, fmt.Errorf("review ID %d appears more than once", id)
		}
		seen[id] = struct{}{}
	}
	return req, nil
}

func (h *AdminReviewQueueHandler) processBulkReviewItem(r *http.Request, id int, req bulkReviewRequest) bulkReviewResult {
	review, err := h.Repository.GetReviewQueueEntry(r.Context(), id)
	if err != nil {
		return h.bulkReviewItemError(id, "Review entry not found", err)
	}
	if review.Status != "pending" {
		return bulkReviewResult{ID: id, Status: "skipped", Detail: fmt.Sprintf("Review entry has already been %s", review.Status)}
	}
	if req.DryRun {
		event, err := h.Repository.GetByULID(r.Context(), review.EventULID)
		if err != nil {
			return h.bulkReviewItemError(id, "Event not found", err)
		}
		if event.LifecycleState == "deleted" {
			return h.bulkReviewItemError(id, "Event not found", events.ErrEventDeleted)
		}
		if req.Action == "reject" {
			if err := review.CheckRejectAllowed(); err != nil {
				return h.bulkReviewItemError(id, "Event not found", err)
			}
		}
		return bulkReviewResult{ID: id, Status: "eligible"}
	}

	var updated *events.ReviewQueueEntry
	if req.Action == "approve" {
		updated, err = h.applyReviewApproval(r, review, req.Notes, false)
	} else {
		updated, err = h.applyReviewRejection(r, review, req.Reason)
	}
	if err != nil {
		return h.bulkReviewItemError(id, "Event not found", err)
	}
	return bulkReviewResult{ID: id, Status: updated.Status}
}

func (h *AdminReviewQueueHandler) bulkReviewItemError(id int, notFoundDetail string, err error) bulkReviewResult {
	switch {
	case errors.Is(err, events.ErrNotFound):
		return bulkReviewResult{ID: id, Status: "not_found", Detail: notFoundDetail}
	case errors.Is(err, events.ErrDeclineFeedScheduleRequired):
		return bulkReviewResult{ID: id, Status: "conflict", Detail: "Decline the feed schedule change before rejecting the review"}
	case errors.Is(err, events.ErrConflict):
		return bulkReviewResult{ID: id, Status: "conflict", Detail: "Review entry has already been processed"}
	case errors.Is(err, events.ErrEventDeleted):
		return bulkReviewResult{ID: id, Status: "conflict", Detail: "Event has been deleted"}
	case errors.Is(err, events.ErrRetryable):
		return bulkReviewResult{ID: id, Status: "error", Detail: "Transient contention. Retry this item."}
	default:
		h.Logger.Error().Err(err).Int("review_id", id).Msg("bulk review item failed")
		return bulkReviewResult{ID: id, Status: "error", Detail: "Failed to process review entry"}
	}
}
