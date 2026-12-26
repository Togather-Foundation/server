package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/rs/zerolog"
	"net/http"
	"strconv"
	"time"

	"github.com/Togather-Foundation/server/internal/api/middleware"
	"github.com/Togather-Foundation/server/internal/api/problem"
	"github.com/Togather-Foundation/server/internal/audit"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/organizations"
	"github.com/Togather-Foundation/server/internal/domain/places"
)

// AdminReviewQueueHandler handles admin review queue operations
type AdminReviewQueueHandler struct {
	Repository             events.Repository
	AdminService           *events.AdminService
	PlaceRepository        places.Repository
	OrganizationRepository organizations.Repository
	AuditLogger            *audit.Logger
	Env                    string
	BaseURL                string
	Logger                 zerolog.Logger
}

// NewAdminReviewQueueHandler creates a new review queue handler
func NewAdminReviewQueueHandler(repo events.Repository, adminService *events.AdminService, placeRepo places.Repository, orgRepo organizations.Repository, auditLogger *audit.Logger, env string, baseURL string, logger zerolog.Logger) *AdminReviewQueueHandler {
	return &AdminReviewQueueHandler{
		Repository:             repo,
		AdminService:           adminService,
		PlaceRepository:        placeRepo,
		OrganizationRepository: orgRepo,
		AuditLogger:            auditLogger,
		Env:                    env,
		BaseURL:                baseURL,
		Logger:                 logger,
	}
}

// reviewQueueBase contains fields shared by both list (reviewQueueItem) and detail
// (reviewQueueDetail) API responses. Embedded via struct embedding — do not add fields
// here that duplicate field names in either outer struct, as this causes silent JSON
// serialization issues (both fields get dropped by encoding/json).
type reviewQueueBase struct {
	ID                 int                        `json:"id"`
	EventID            string                     `json:"eventId"`
	SourceID           *string                    `json:"sourceId,omitempty"`
	Status             string                     `json:"status"`
	Warnings           []events.ValidationWarning `json:"warnings"`
	CreatedAt          time.Time                  `json:"createdAt"`
	ReviewedBy         *string                    `json:"reviewedBy,omitempty"`
	ReviewedAt         *time.Time                 `json:"reviewedAt,omitempty"`
	RejectionReason    *string                    `json:"rejectionReason,omitempty"`
	DuplicateOfEventID *string                    `json:"duplicateOfEventUlid,omitempty"`
}

// reviewQueueItem represents a single item in the review queue list.
// Embeds reviewQueueBase for shared fields.
type reviewQueueItem struct {
	reviewQueueBase
	EventName       string     `json:"eventName,omitempty"`
	EventURL        string     `json:"eventUrl,omitempty"`
	SourceURL       string     `json:"sourceUrl,omitempty"`
	EventStartTime  *time.Time `json:"eventStartTime,omitempty"`
	EventEndTime    *time.Time `json:"eventEndTime,omitempty"`
	OccurrenceCount int        `json:"occurrenceCount,omitempty"`
}

// reviewQueueDetail represents detailed review information.
// Embeds reviewQueueBase for shared fields.
type reviewQueueDetail struct {
	reviewQueueBase
	Original      map[string]any       `json:"original"`
	Normalized    map[string]any       `json:"normalized"`
	Changes       []changeDetail       `json:"changes"`
	ReviewNotes   *string              `json:"reviewNotes,omitempty"`
	Occurrences   []occurrenceDetail   `json:"occurrences,omitempty"`
	RelatedEvents []relatedEventDetail `json:"relatedEvents,omitempty"`
}

// occurrenceDetail represents an occurrence in the API response
type occurrenceDetail struct {
	ID            string     `json:"id"`
	StartTime     time.Time  `json:"startTime"`
	EndTime       *time.Time `json:"endTime,omitempty"`
	Timezone      string     `json:"timezone"`
	DoorTime      *time.Time `json:"doorTime,omitempty"`
	VenueULID     *string    `json:"venueUlid,omitempty"`
	VirtualURL    *string    `json:"virtualUrl,omitempty"`
	TicketURL     string     `json:"ticketUrl,omitempty"`
	PriceMin      *float64   `json:"priceMin,omitempty"`
	PriceMax      *float64   `json:"priceMax,omitempty"`
	PriceCurrency string     `json:"priceCurrency,omitempty"`
	Availability  string     `json:"availability,omitempty"`
}

// relatedEventDetail represents a related event in the API response, including full event data.
type relatedEventDetail struct {
	ULID               string             `json:"ulid"`
	Name               string             `json:"name,omitempty"`
	Description        string             `json:"description,omitempty"`
	URL                string             `json:"url,omitempty"`
	ImageURL           string             `json:"imageUrl,omitempty"`
	VenueName          string             `json:"venueName,omitempty"`
	VenueULID          string             `json:"venueUlid,omitempty"`
	VenueStreetAddress string             `json:"venueStreetAddress,omitempty"`
	VenueCity          string             `json:"venueCity,omitempty"`
	VenueRegion        string             `json:"venueRegion,omitempty"`
	VenuePostalCode    string             `json:"venuePostalCode,omitempty"`
	OrganizerName      string             `json:"organizerName,omitempty"`
	OrganizerURL       string             `json:"organizerUrl,omitempty"`
	Occurrences        []occurrenceDetail `json:"occurrences,omitempty"`
	Similarity         *float64           `json:"similarity,omitempty"`
}

// relatedEventSummary carries a ULID and its associated similarity score (if any)
// extracted from duplicate-warning details.
type relatedEventSummary struct {
	ULID       string
	Similarity *float64
}

// changeDetail describes a specific change made during normalization
type changeDetail struct {
	Field     string `json:"field"`
	Original  any    `json:"original"`
	Corrected any    `json:"corrected"`
	Reason    string `json:"reason"`
}

// ListReviewQueue returns a paginated list of events pending review with quality warnings.
// It handles GET /api/v1/admin/review-queue and supports filtering by status (pending, approved, rejected, merged).
// Query parameters: status (default: pending), limit (1-100, default: 50), cursor (pagination).
func (h *AdminReviewQueueHandler) ListReviewQueue(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Repository == nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", nil, h.Env)
		return
	}

	// Parse query parameters
	statusParam := r.URL.Query().Get("status")
	var status *string
	if statusParam != "" {
		status = &statusParam
	} else {
		defaultStatus := "pending"
		status = &defaultStatus
	}

	// Parse and validate limit parameter (default: 50, min: 1, max: 100)
	limit := 50
	limitStr := r.URL.Query().Get("limit")
	if limitStr != "" {
		parsedLimit, err := strconv.Atoi(limitStr)
		if err != nil || parsedLimit < 1 || parsedLimit > 100 {
			// Invalid limit: use default
			limit = 50
		} else {
			limit = parsedLimit
		}
	}

	cursor := r.URL.Query().Get("cursor")
	var cursorID *int
	if cursor != "" {
		if parsedCursor, err := strconv.Atoi(cursor); err == nil && parsedCursor > 0 {
			cursorID = &parsedCursor
		}
	}

	// Build filters
	filters := events.ReviewQueueFilters{
		Status:     status,
		Limit:      limit,
		NextCursor: cursorID,
	}

	// Fetch review queue entries
	result, err := h.Repository.ListReviewQueue(r.Context(), filters)
	if err != nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to list review queue", fmt.Errorf("list review queue with status=%v limit=%d: %w", status, limit, err), h.Env)
		return
	}

	// Build response items
	items := make([]reviewQueueItem, 0, len(result.Entries))
	for _, review := range result.Entries {
		item, err := buildReviewQueueItem(r.Context(), h.Repository, review, h.Logger)
		if err != nil {
			h.Logger.Error().Int("review_id", review.ID).Err(err).Msg("ListReviewQueue: skipping review item due to build error")
			continue
		}
		items = append(items, item)
	}

	// Calculate next cursor
	nextCursor := ""
	if result.NextCursor != nil {
		nextCursor = strconv.Itoa(*result.NextCursor)
	}

	response := listResponse{Items: items, NextCursor: nextCursor}
	if result.TotalCount != 0 {
		response.Total = &result.TotalCount
	}
	writeJSON(w, http.StatusOK, response, "application/json")
}

// GetReviewQueueEntry returns detailed review information for a specific queue entry.
// It handles GET /api/v1/admin/review-queue/:id and includes original payload, normalized payload,
// validation warnings, and a diff of changes made during normalization.
func (h *AdminReviewQueueHandler) GetReviewQueueEntry(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Repository == nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", nil, h.Env)
		return
	}

	// Extract and validate ID
	idStr := r.PathValue("id")
	if idStr == "" {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Missing review ID", nil, h.Env)
		return
	}

	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid review ID", nil, h.Env)
		return
	}

	// Fetch review entry
	review, err := h.Repository.GetReviewQueueEntry(r.Context(), id)
	if err != nil {
		if errors.Is(err, events.ErrNotFound) {
			problem.Write(w, r, http.StatusNotFound, "https://sel.events/problems/not-found", "Review entry not found", fmt.Errorf("get review queue entry id=%d: %w", id, err), h.Env)
			return
		}
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to fetch review entry", fmt.Errorf("get review queue entry id=%d: %w", id, err), h.Env)
		return
	}

	// Build detailed response
	detail, err := buildReviewQueueDetail(r.Context(), h.Repository, h.PlaceRepository, h.OrganizationRepository, *review, h.Logger)
	if err != nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to build review detail", fmt.Errorf("build review queue detail for id=%d: %w", id, err), h.Env)
		return
	}

	writeJSON(w, http.StatusOK, detail, "application/json")
}

// ApproveReview marks a review entry as approved and publishes the associated event.
// It handles POST /api/v1/admin/review-queue/:id/approve and transitions the event lifecycle
// state to published. Accepts optional review notes in the request body.
func (h *AdminReviewQueueHandler) ApproveReview(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Repository == nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", nil, h.Env)
		return
	}

	// Extract and validate ID
	idStr := r.PathValue("id")
	if idStr == "" {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Missing review ID", nil, h.Env)
		return
	}

	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid review ID", nil, h.Env)
		return
	}

	// Parse request body
	var req struct {
		Notes               string `json:"notes,omitempty"`
		RecordNotDuplicates bool   `json:"record_not_duplicates,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err.Error() != "EOF" {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid request body", err, h.Env)
		return
	}

	// Fetch the review entry to get event ID
	review, err := h.Repository.GetReviewQueueEntry(r.Context(), id)
	if err != nil {
		if errors.Is(err, events.ErrNotFound) {
			problem.Write(w, r, http.StatusNotFound, "https://sel.events/problems/not-found", "Review entry not found", fmt.Errorf("approve review: get review queue entry id=%d: %w", id, err), h.Env)
			return
		}
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to fetch review entry", fmt.Errorf("approve review: get review queue entry id=%d: %w", id, err), h.Env)
		return
	}

	// Only pending reviews can be approved
	if review.Status != "pending" {
		problem.Write(w, r, http.StatusConflict, "https://sel.events/problems/conflict", fmt.Sprintf("Review entry has already been %s", review.Status), nil, h.Env)
		return
	}

	// Update event lifecycle state to published
	eventULID := review.EventULID

	updatedReview, err := h.applyReviewApproval(r, review, req.Notes, req.RecordNotDuplicates)
	if err != nil {
		if errors.Is(err, events.ErrNotFound) {
			problem.Write(w, r, http.StatusNotFound, "https://sel.events/problems/not-found", "Event not found", fmt.Errorf("approve review id=%d: %w", id, err), h.Env)
			return
		}
		if errors.Is(err, events.ErrRetryable) {
			w.Header().Set("Retry-After", "1")
			problem.Write(w, r, http.StatusServiceUnavailable, "https://sel.events/problems/server-error", "Transient contention — retry the request", err, h.Env)
			return
		}
		if errors.Is(err, events.ErrConflict) {
			problem.Write(w, r, http.StatusConflict, "https://sel.events/problems/conflict", "Review entry has already been processed", fmt.Errorf("approve review id=%d: %w", id, err), h.Env)
			return
		}
		if errors.Is(err, events.ErrEventDeleted) {
			problem.Write(w, r, http.StatusGone, "https://sel.events/problems/event-deleted", "Event has been deleted", fmt.Errorf("approve review id=%d: %w", id, err), h.Env)
			return
		}
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to approve review", fmt.Errorf("approve review id=%d event=%s: %w", id, eventULID, err), h.Env)
		return
	}

	// Build response
	detail, err := buildReviewQueueDetail(r.Context(), h.Repository, h.PlaceRepository, h.OrganizationRepository, *updatedReview, h.Logger)
	if err != nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to build review detail", fmt.Errorf("approve review id=%d: build detail: %w", id, err), h.Env)
		return
	}

	writeJSON(w, http.StatusOK, detail, "application/json")
}

// DeclineFeedScheduleChange dismisses a feed proposal without modifying the event.
func (h *AdminReviewQueueHandler) DeclineFeedScheduleChange(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid review ID", nil, h.Env)
		return
	}
	var proposal events.ValidationWarning
	if err := json.NewDecoder(r.Body).Decode(&proposal); err != nil || proposal.Code == "" {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Expected the feed schedule warning from the review", err, h.Env)
		return
	}
	reviewedBy := getUserFromContext(r)
	err = h.AdminService.DeclineFeedScheduleChange(r.Context(), id, reviewedBy, proposal)
	switch {
	case err == nil:
		if h.AuditLogger != nil {
			h.AuditLogger.LogFromRequest(r, "admin.review.decline_feed_change", "review", strconv.Itoa(id), "success", map[string]string{"reviewed_by": reviewedBy})
		}
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, events.ErrNotFound):
		problem.Write(w, r, http.StatusNotFound, "https://sel.events/problems/not-found", "Review entry or event not found", err, h.Env)
	case errors.Is(err, events.ErrConflict):
		problem.Write(w, r, http.StatusConflict, "https://sel.events/problems/conflict", "No matching feed schedule change. Refresh the review before declining.", err, h.Env)
	case errors.Is(err, events.ErrEventDeleted):
		problem.Write(w, r, http.StatusGone, "https://sel.events/problems/event-deleted", "Event has been deleted", err, h.Env)
	case errors.Is(err, events.ErrRetryable):
		w.Header().Set("Retry-After", "1")
		problem.Write(w, r, http.StatusServiceUnavailable, "https://sel.events/problems/server-error", "Transient contention — retry the request", err, h.Env)
	default:
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to decline feed schedule change", err, h.Env)
	}
}

// RejectReview marks a review entry as rejected and deletes the associated event.
// It handles POST /api/v1/admin/review-queue/:id/reject and transitions the event lifecycle
// state to deleted. Requires a rejection reason in the request body.
func (h *AdminReviewQueueHandler) RejectReview(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Repository == nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", nil, h.Env)
		return
	}

	// Extract and validate ID
	idStr := r.PathValue("id")
	if idStr == "" {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Missing review ID", nil, h.Env)
		return
	}

	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid review ID", nil, h.Env)
		return
	}

	// Parse request body
	var req struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid request body", err, h.Env)
		return
	}

	if req.Reason == "" {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Rejection reason is required", nil, h.Env)
		return
	}

	// Fetch the review entry to get event ID
	review, err := h.Repository.GetReviewQueueEntry(r.Context(), id)
	if err != nil {
		if errors.Is(err, events.ErrNotFound) {
			problem.Write(w, r, http.StatusNotFound, "https://sel.events/problems/not-found", "Review entry not found", fmt.Errorf("reject review: get review queue entry id=%d: %w", id, err), h.Env)
			return
		}
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to fetch review entry", fmt.Errorf("reject review: get review queue entry id=%d: %w", id, err), h.Env)
		return
	}

	// Only pending reviews can be rejected
	if review.Status != "pending" {
		problem.Write(w, r, http.StatusConflict, "https://sel.events/problems/conflict", fmt.Sprintf("Review entry has already been %s", review.Status), nil, h.Env)
		return
	}

	// Update event lifecycle state to deleted
	eventULID := review.EventULID

	updatedReview, err := h.applyReviewRejection(r, review, req.Reason)
	if err != nil {
		if errors.Is(err, events.ErrNotFound) {
			problem.Write(w, r, http.StatusNotFound, "https://sel.events/problems/not-found", "Event not found", fmt.Errorf("reject review id=%d: %w", id, err), h.Env)
			return
		}
		if errors.Is(err, events.ErrRetryable) {
			w.Header().Set("Retry-After", "1")
			problem.Write(w, r, http.StatusServiceUnavailable, "https://sel.events/problems/server-error", "Transient contention — retry the request", err, h.Env)
			return
		}
		if errors.Is(err, events.ErrDeclineFeedScheduleRequired) {
			problem.Write(w, r, http.StatusConflict, "https://sel.events/problems/conflict", "Decline the feed schedule change before rejecting the review", err, h.Env)
			return
		}
		if errors.Is(err, events.ErrConflict) {
			problem.Write(w, r, http.StatusConflict, "https://sel.events/problems/conflict", "Review entry has already been processed", fmt.Errorf("reject review id=%d: %w", id, err), h.Env)
			return
		}
		if errors.Is(err, events.ErrEventDeleted) {
			problem.Write(w, r, http.StatusGone, "https://sel.events/problems/event-deleted", "Event has been deleted", fmt.Errorf("reject review id=%d: %w", id, err), h.Env)
			return
		}
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to reject review", fmt.Errorf("reject review id=%d event=%s: %w", id, eventULID, err), h.Env)
		return
	}

	// Build response
	detail, err := buildReviewQueueDetail(r.Context(), h.Repository, h.PlaceRepository, h.OrganizationRepository, *updatedReview, h.Logger)
	if err != nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to build review detail", fmt.Errorf("reject review id=%d: build detail: %w", id, err), h.Env)
		return
	}

	writeJSON(w, http.StatusOK, detail, "application/json")
}

// applyReviewApproval is shared by single and bulk review. The service locks
// the review and verifies it is still pending inside the event transaction.
func (h *AdminReviewQueueHandler) applyReviewApproval(r *http.Request, review *events.ReviewQueueEntry, notes string, recordNotDuplicates bool) (*events.ReviewQueueEntry, error) {
	reviewedBy := getUserFromContext(r)
	var reviewNotes *string
	if notes != "" {
		reviewNotes = &notes
	}

	updated, err := h.AdminService.ApproveEventWithReview(r.Context(), review.EventULID, review.ID, reviewedBy, reviewNotes)
	if err != nil {
		if h.AuditLogger != nil {
			h.AuditLogger.LogFromRequest(r, "admin.review.approve", "review", strconv.Itoa(review.ID), "failure", map[string]string{
				"error":    err.Error(),
				"event_id": review.EventULID,
			})
		}
		return nil, err
	}

	// The single-review "Not a Duplicate" action opts into recording these pairs.
	if recordNotDuplicates {
		h.recordNotDuplicatesFromWarnings(r.Context(), review, reviewedBy)
	}
	if h.AuditLogger != nil {
		h.AuditLogger.LogFromRequest(r, "admin.review.approve", "review", strconv.Itoa(review.ID), "success", map[string]string{
			"event_id":                review.EventULID,
			"reviewed_by":             reviewedBy,
			"not_duplicates_recorded": strconv.FormatBool(recordNotDuplicates),
		})
	}
	return updated, nil
}

func (h *AdminReviewQueueHandler) applyReviewRejection(r *http.Request, review *events.ReviewQueueEntry, reason string) (*events.ReviewQueueEntry, error) {
	reviewedBy := getUserFromContext(r)
	updated, err := h.AdminService.RejectEventWithReview(r.Context(), review.EventULID, review.ID, reviewedBy, reason)
	if err != nil {
		if h.AuditLogger != nil {
			h.AuditLogger.LogFromRequest(r, "admin.review.reject", "review", strconv.Itoa(review.ID), "failure", map[string]string{
				"error":    err.Error(),
				"event_id": review.EventULID,
				"reason":   reason,
			})
		}
		return nil, err
	}

	if h.AuditLogger != nil {
		h.AuditLogger.LogFromRequest(r, "admin.review.reject", "review", strconv.Itoa(review.ID), "success", map[string]string{
			"event_id":    review.EventULID,
			"reviewed_by": reviewedBy,
			"reason":      reason,
		})
	}
	h.recordNotDuplicatesFromWarnings(r.Context(), review, reviewedBy)
	return updated, nil
}

// FixReview applies manual corrections to a review entry and publishes the event.
// It handles POST /api/v1/admin/review-queue/:id/fix and accepts date corrections in the
// request body (startDate, endDate). After applying fixes, it approves the review and
// publishes the event. Note: Full correction workflow is planned for future implementation.
func (h *AdminReviewQueueHandler) FixReview(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Repository == nil || h.AdminService == nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", nil, h.Env)
		return
	}

	// Extract and validate ID
	idStr := r.PathValue("id")
	if idStr == "" {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Missing review ID", nil, h.Env)
		return
	}

	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid review ID", nil, h.Env)
		return
	}

	// Parse request body
	var req struct {
		Corrections struct {
			StartDate *time.Time `json:"startDate,omitempty"`
			EndDate   *time.Time `json:"endDate,omitempty"`
		} `json:"corrections"`
		Notes string `json:"notes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid request body", err, h.Env)
		return
	}

	if req.Corrections.StartDate == nil && req.Corrections.EndDate == nil {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "At least one correction is required", nil, h.Env)
		return
	}

	// Get reviewer identity from context
	reviewedBy := getUserFromContext(r)

	// Fetch the review entry to get event ID
	review, err := h.Repository.GetReviewQueueEntry(r.Context(), id)
	if err != nil {
		if errors.Is(err, events.ErrNotFound) {
			problem.Write(w, r, http.StatusNotFound, "https://sel.events/problems/not-found", "Review entry not found", fmt.Errorf("fix review: get review queue entry id=%d: %w", id, err), h.Env)
			return
		}
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to fetch review entry", fmt.Errorf("fix review: get review queue entry id=%d: %w", id, err), h.Env)
		return
	}

	// Only pending reviews can be fixed
	if review.Status != "pending" {
		problem.Write(w, r, http.StatusConflict, "https://sel.events/problems/conflict", fmt.Sprintf("Review entry has already been %s", review.Status), nil, h.Env)
		return
	}

	// Update event with corrected dates
	eventULID := review.EventULID

	// Build notes for the correction
	notes := req.Notes
	if notes == "" {
		notes = "Manually corrected dates"
	}
	if req.Corrections.StartDate != nil {
		notes += fmt.Sprintf(" (startDate: %s)", req.Corrections.StartDate.Format(time.RFC3339))
	}
	if req.Corrections.EndDate != nil {
		notes += fmt.Sprintf(" (endDate: %s)", req.Corrections.EndDate.Format(time.RFC3339))
	}
	notesPtr := &notes

	// Atomically fix dates, publish event, AND approve review in a single transaction
	updatedReview, err := h.AdminService.FixAndApproveEventWithReview(r.Context(), eventULID, id, reviewedBy, notesPtr, req.Corrections.StartDate, req.Corrections.EndDate)
	if err != nil {
		// Log failure
		if h.AuditLogger != nil {
			h.AuditLogger.LogFromRequest(r, "admin.review.fix", "review", strconv.Itoa(id), "failure", map[string]string{
				"error":    err.Error(),
				"event_id": eventULID,
			})
		}

		if errors.Is(err, events.ErrNotFound) {
			problem.Write(w, r, http.StatusNotFound, "https://sel.events/problems/not-found", "Event not found", fmt.Errorf("fix review id=%d: %w", id, err), h.Env)
			return
		}
		if errors.Is(err, events.ErrRetryable) {
			w.Header().Set("Retry-After", "1")
			problem.Write(w, r, http.StatusServiceUnavailable, "https://sel.events/problems/server-error", "Transient contention — retry the request", err, h.Env)
			return
		}
		if errors.Is(err, events.ErrConflict) {
			problem.Write(w, r, http.StatusConflict, "https://sel.events/problems/conflict", "Review entry has already been processed", fmt.Errorf("fix review id=%d: %w", id, err), h.Env)
			return
		}
		if errors.Is(err, events.ErrEventDeleted) {
			problem.Write(w, r, http.StatusGone, "https://sel.events/problems/event-deleted", "Event has been deleted", fmt.Errorf("fix review id=%d: %w", id, err), h.Env)
			return
		}
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to fix and approve review", fmt.Errorf("fix review id=%d event=%s: %w", id, eventULID, err), h.Env)
		return
	}

	// Log success
	if h.AuditLogger != nil {
		h.AuditLogger.LogFromRequest(r, "admin.review.fix", "review", strconv.Itoa(id), "success", map[string]string{
			"event_id":    eventULID,
			"reviewed_by": reviewedBy,
			"notes":       notes,
		})
	}

	// Build response
	detail, err := buildReviewQueueDetail(r.Context(), h.Repository, h.PlaceRepository, h.OrganizationRepository, *updatedReview, h.Logger)
	if err != nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to build review detail", fmt.Errorf("fix review id=%d: build detail: %w", id, err), h.Env)
		return
	}

	writeJSON(w, http.StatusOK, detail, "application/json")
}

// Helper functions

// populateReviewQueueBase extracts the shared fields from a ReviewQueueEntry into
// a reviewQueueBase. Called by both buildReviewQueueItem and buildReviewQueueDetail.
func populateReviewQueueBase(review events.ReviewQueueEntry, warnings []events.ValidationWarning) reviewQueueBase {
	base := reviewQueueBase{
		ID:        review.ID,
		EventID:   review.EventULID,
		Status:    review.Status,
		Warnings:  warnings,
		CreatedAt: review.CreatedAt,
	}
	if review.ReviewedBy != nil {
		base.ReviewedBy = review.ReviewedBy
	}
	if review.ReviewedAt != nil {
		base.ReviewedAt = review.ReviewedAt
	}
	if review.RejectionReason != nil {
		base.RejectionReason = review.RejectionReason
	}
	if review.DuplicateOfEventULID != nil {
		base.DuplicateOfEventID = review.DuplicateOfEventULID
	}
	if review.SourceID != nil {
		base.SourceID = review.SourceID
	}
	return base
}

func buildReviewQueueItem(ctx context.Context, repo events.Repository, review events.ReviewQueueEntry, logger zerolog.Logger) (reviewQueueItem, error) {
	// Parse warnings from JSON
	var warnings []events.ValidationWarning
	if len(review.Warnings) > 0 {
		if err := json.Unmarshal(review.Warnings, &warnings); err != nil {
			return reviewQueueItem{}, fmt.Errorf("build review queue item id=%d: parse warnings: %w", review.ID, err)
		}
	}

	// Parse original payload to extract event name
	eventName := ""
	if len(review.OriginalPayload) > 0 {
		var original map[string]any
		if err := json.Unmarshal(review.OriginalPayload, &original); err != nil {
			logger.Warn().Int("review_id", review.ID).Err(err).Msg("failed to parse original payload")
		} else if name, ok := original["name"].(string); ok {
			eventName = name
		}
	}

	item := reviewQueueItem{
		reviewQueueBase: populateReviewQueueBase(review, warnings),
		EventName:       eventName,
		EventURL:        review.EventURL,
		SourceURL:       review.SourceURL,
	}

	if review.EventEndTime != nil {
		item.EventEndTime = review.EventEndTime
	}
	item.EventStartTime = &review.EventStartTime

	// Fetch occurrence count for the event
	occCount, err := repo.CountOccurrences(ctx, review.EventID)
	if err != nil {
		// Log but don't fail — occurrence count is optional
		logger.Warn().Str("event_id", review.EventID).Err(err).Msg("buildReviewQueueItem: failed to fetch occurrence count")
		item.OccurrenceCount = 0
	} else {
		item.OccurrenceCount = int(occCount)
	}

	return item, nil
}

func buildReviewQueueDetail(ctx context.Context, repo events.Repository, placeRepo places.Repository, orgRepo organizations.Repository, review events.ReviewQueueEntry, logger zerolog.Logger) (reviewQueueDetail, error) {
	// Parse warnings
	var warnings []events.ValidationWarning
	if len(review.Warnings) > 0 {
		if err := json.Unmarshal(review.Warnings, &warnings); err != nil {
			return reviewQueueDetail{}, fmt.Errorf("build review detail id=%d: parse warnings: %w", review.ID, err)
		}
	}

	// Parse original payload
	var original map[string]any
	if err := json.Unmarshal(review.OriginalPayload, &original); err != nil {
		return reviewQueueDetail{}, fmt.Errorf("build review detail id=%d: parse original payload: %w", review.ID, err)
	}

	// Parse normalized payload
	var normalized map[string]any
	if err := json.Unmarshal(review.NormalizedPayload, &normalized); err != nil {
		return reviewQueueDetail{}, fmt.Errorf("build review detail id=%d: parse normalized payload: %w", review.ID, err)
	}

	// Calculate changes
	changes := calculateChanges(original, normalized)

	// Fetch live event to get occurrences
	event, err := repo.GetByULID(ctx, review.EventULID)
	if err != nil {
		// Log but don't fail — occurrences are optional
		logger.Warn().Str("event_ulid", review.EventULID).Err(err).Msg("buildReviewQueueDetail: failed to fetch event for occurrences")
		event = nil
	}

	// Enrich normalized payload with full venue details from the event's primary venue
	if event != nil && event.PrimaryVenueULID != nil && placeRepo != nil {
		venue, err := placeRepo.GetByULID(ctx, *event.PrimaryVenueULID)
		if err == nil && venue != nil {
			// Get existing location from normalized or create new
			location := map[string]any{}
			if loc, ok := normalized["location"].(map[string]any); ok {
				for k, v := range loc {
					location[k] = v
				}
			}
			// Add full venue details
			if venue.Name != "" {
				location["name"] = venue.Name
			}
			if venue.StreetAddress != "" {
				location["streetAddress"] = venue.StreetAddress
			}
			if venue.City != "" {
				location["addressLocality"] = venue.City
			}
			if venue.Region != "" {
				location["addressRegion"] = venue.Region
			}
			if venue.PostalCode != "" {
				location["postalCode"] = venue.PostalCode
			}
			normalized["location"] = location
		}
	}

	// Enrich normalized payload with full organizer details
	if event != nil && event.OrganizerULID != nil && orgRepo != nil {
		org, err := orgRepo.GetByULID(ctx, *event.OrganizerULID)
		if err == nil && org != nil {
			// Get existing organizer from normalized or create new
			organizer := map[string]any{}
			if orgObj, ok := normalized["organizer"].(map[string]any); ok {
				for k, v := range orgObj {
					organizer[k] = v
				}
			}
			// Add full organizer details
			if org.Name != "" {
				organizer["name"] = org.Name
			}
			if org.URL != "" {
				organizer["url"] = org.URL
			}
			normalized["organizer"] = organizer
		}
	}

	// Extract and convert occurrences
	var occurrences []occurrenceDetail
	if event != nil && len(event.Occurrences) > 0 {
		occurrences = make([]occurrenceDetail, len(event.Occurrences))
		for i, occ := range event.Occurrences {
			occurrences[i] = occurrenceDetail{
				ID:            occ.ID,
				StartTime:     occ.StartTime,
				EndTime:       occ.EndTime,
				Timezone:      occ.Timezone,
				DoorTime:      occ.DoorTime,
				VenueULID:     occ.VenueULID,
				VirtualURL:    occ.VirtualURL,
				TicketURL:     occ.TicketURL,
				PriceMin:      occ.PriceMin,
				PriceMax:      occ.PriceMax,
				PriceCurrency: occ.PriceCurrency,
				Availability:  occ.Availability,
			}
		}
	}

	// Extract related event summaries (ULID + similarity) from warnings and DuplicateOfEventULID
	relatedSummaries := extractRelatedEventSummaries(warnings, review.DuplicateOfEventULID)
	relatedEvents := make([]relatedEventDetail, 0, len(relatedSummaries))
	for _, rs := range relatedSummaries {
		rd := relatedEventDetail{ULID: rs.ULID, Similarity: rs.Similarity}
		relEvent, err := repo.GetByULID(ctx, rs.ULID)
		if err != nil {
			// Log but don't fail — include ULID-only entry as fallback
			logger.Warn().Str("related_ulid", rs.ULID).Err(err).Msg("buildReviewQueueDetail: failed to fetch related event")
		} else if relEvent.LifecycleState == "deleted" {
			// Related event has been retired — skip it entirely so the UI
			// does not show a side-by-side panel for a deleted companion.
			continue
		} else {
			rd.Name = relEvent.Name
			rd.Description = relEvent.Description
			rd.URL = relEvent.PublicURL
			rd.ImageURL = relEvent.ImageURL
			if relEvent.PrimaryVenueName != nil {
				rd.VenueName = *relEvent.PrimaryVenueName
			}
			if relEvent.PrimaryVenueULID != nil {
				rd.VenueULID = *relEvent.PrimaryVenueULID
				if placeRepo != nil {
					venue, err := placeRepo.GetByULID(ctx, *relEvent.PrimaryVenueULID)
					if err == nil && venue != nil {
						rd.VenueStreetAddress = venue.StreetAddress
						rd.VenueCity = venue.City
						rd.VenueRegion = venue.Region
						rd.VenuePostalCode = venue.PostalCode
					}
				}
			}
			if len(relEvent.Occurrences) > 0 {
				occs := make([]occurrenceDetail, len(relEvent.Occurrences))
				for i, occ := range relEvent.Occurrences {
					occs[i] = occurrenceDetail{
						ID:            occ.ID,
						StartTime:     occ.StartTime,
						EndTime:       occ.EndTime,
						Timezone:      occ.Timezone,
						DoorTime:      occ.DoorTime,
						VenueULID:     occ.VenueULID,
						VirtualURL:    occ.VirtualURL,
						TicketURL:     occ.TicketURL,
						PriceMin:      occ.PriceMin,
						PriceMax:      occ.PriceMax,
						PriceCurrency: occ.PriceCurrency,
						Availability:  occ.Availability,
					}
				}
				rd.Occurrences = occs
			}
		}
		relatedEvents = append(relatedEvents, rd)
	}

	detail := reviewQueueDetail{
		reviewQueueBase: populateReviewQueueBase(review, warnings),
		Original:        original,
		Normalized:      normalized,
		Changes:         changes,
		Occurrences:     occurrences,
		RelatedEvents:   relatedEvents,
	}

	if review.ReviewNotes != nil {
		detail.ReviewNotes = review.ReviewNotes
	}

	return detail, nil
}

// extractRelatedEventSummaries collects unique related event summaries (ULID + similarity) from:
//  1. review.DuplicateOfEventULID (companion review ULID, no similarity score)
//  2. warning.details.matches[].ulid (from potential_duplicate, near_duplicate_of_new_event)
//     with the associated similarity score when present.
//  3. warning.details.companion_ulid (from cross_week_series_companion)
//
// Deduplicates by ULID before returning.
func extractRelatedEventSummaries(warnings []events.ValidationWarning, duplicateOfEventULID *string) []relatedEventSummary {
	seen := make(map[string]bool)
	var summaries []relatedEventSummary

	// Add companion ULID if present (no similarity available here)
	if duplicateOfEventULID != nil && *duplicateOfEventULID != "" {
		summaries = append(summaries, relatedEventSummary{ULID: *duplicateOfEventULID})
		seen[*duplicateOfEventULID] = true
	}

	// Extract ULIDs and similarity from warning matches
	for _, w := range warnings {
		if w.Code == "cross_week_series_companion" {
			if w.Details == nil {
				continue
			}
			companionULID, ok := w.Details["companion_ulid"].(string)
			if !ok || companionULID == "" || seen[companionULID] {
				continue
			}
			seen[companionULID] = true
			summaries = append(summaries, relatedEventSummary{ULID: companionULID})
			continue
		}

		if w.Code != "potential_duplicate" && w.Code != "near_duplicate_of_new_event" {
			continue
		}
		if w.Details == nil {
			continue
		}

		// For near_duplicate_of_new_event, extract new_event_ulid directly from details
		if w.Code == "near_duplicate_of_new_event" {
			if newEventULID, ok := w.Details["new_event_ulid"].(string); ok && newEventULID != "" && !seen[newEventULID] {
				seen[newEventULID] = true
				summaries = append(summaries, relatedEventSummary{ULID: newEventULID})
			}
			continue
		}

		matches, ok := w.Details["matches"]
		if !ok {
			continue
		}

		matchesSlice, ok := matches.([]interface{})
		if !ok {
			continue
		}

		for _, m := range matchesSlice {
			matchMap, ok := m.(map[string]interface{})
			if !ok {
				continue
			}

			ulidVal, ok := matchMap["ulid"]
			if !ok {
				continue
			}

			ulidStr, ok := ulidVal.(string)
			if !ok || ulidStr == "" {
				continue
			}

			// Deduplicate
			if seen[ulidStr] {
				continue
			}
			seen[ulidStr] = true

			// Extract similarity if present
			var sim *float64
			if simVal, ok := matchMap["similarity"]; ok {
				if simFloat, ok := simVal.(float64); ok {
					sim = &simFloat
				}
			}

			summaries = append(summaries, relatedEventSummary{ULID: ulidStr, Similarity: sim})
		}
	}

	return summaries
}

func calculateChanges(original, normalized map[string]any) []changeDetail {
	changes := []changeDetail{}

	// Check for date changes
	if origEnd, ok := original["endDate"].(string); ok {
		if normEnd, ok := normalized["endDate"].(string); ok && origEnd != normEnd {
			changes = append(changes, changeDetail{
				Field:     "endDate",
				Original:  origEnd,
				Corrected: normEnd,
				Reason:    "Added 24 hours to fix reversed dates",
			})
		}
	}

	// Check for startDate changes (less common but possible)
	if origStart, ok := original["startDate"].(string); ok {
		if normStart, ok := normalized["startDate"].(string); ok && origStart != normStart {
			changes = append(changes, changeDetail{
				Field:     "startDate",
				Original:  origStart,
				Corrected: normStart,
				Reason:    "Date normalization",
			})
		}
	}

	return changes
}

func getUserFromContext(r *http.Request) string {
	// Get user identity from auth middleware claims (typed context key)
	if claims := middleware.AdminClaims(r); claims != nil && claims.Subject != "" {
		return claims.Subject
	}
	// Fallback for unauthenticated admin (e.g., dev mode)
	return "admin"
}

// recordNotDuplicatesFromWarnings extracts duplicate-related warnings from a review entry
// and records each matched pair as not-duplicates so future ingestion won't re-flag them.
// Handles both potential_duplicate and near_duplicate_of_new_event warning codes so that
// approving either side of a companion pair records the not-duplicate decision correctly.
// Errors are logged but not propagated — this is a best-effort enhancement.
func (h *AdminReviewQueueHandler) recordNotDuplicatesFromWarnings(ctx context.Context, review *events.ReviewQueueEntry, reviewedBy string) {
	if review == nil || len(review.Warnings) == 0 {
		return
	}

	var warnings []events.ValidationWarning
	if err := json.Unmarshal(review.Warnings, &warnings); err != nil {
		h.Logger.Warn().Int("review_id", review.ID).Err(err).Msg("recordNotDuplicates: failed to parse warnings")
		return
	}

	eventULID := review.EventULID
	for _, w := range warnings {
		switch w.Code {
		case "potential_duplicate":
			matchesRaw, ok := w.Details["matches"]
			if !ok {
				continue
			}
			// matches is []any where each element is map[string]any with "ulid", "name", "similarity"
			matches, ok := matchesRaw.([]any)
			if !ok {
				continue
			}
			for _, m := range matches {
				matchMap, ok := m.(map[string]any)
				if !ok {
					continue
				}
				candidateULID, ok := matchMap["ulid"].(string)
				if !ok || candidateULID == "" {
					continue
				}
				if err := h.Repository.InsertNotDuplicate(ctx, eventULID, candidateULID, reviewedBy); err != nil {
					h.Logger.Warn().Int("review_id", review.ID).Str("event_ulid", eventULID).Str("candidate_ulid", candidateULID).Err(err).Msg("recordNotDuplicates: failed to insert not-duplicate pair")
				}
				// Best-effort: refresh the companion review and auto-approve it if no
				// issues remain after the duplicate pair is removed.
				h.recheckCompanionNotDuplicateReview(ctx, candidateULID, eventULID, reviewedBy)
			}

		case "near_duplicate_of_new_event":
			// The companion (new) event ULID is stored in DuplicateOfEventULID on the
			// review entry — the warning details only contain display fields (name, dates)
			// and do not embed a ULID.  Use the FK directly.
			if review.DuplicateOfEventULID == nil || *review.DuplicateOfEventULID == "" {
				continue
			}
			companionULID := *review.DuplicateOfEventULID
			if err := h.Repository.InsertNotDuplicate(ctx, eventULID, companionULID, reviewedBy); err != nil {
				h.Logger.Warn().Int("review_id", review.ID).Str("event_ulid", eventULID).Str("companion_ulid", companionULID).Err(err).Msg("recordNotDuplicates: failed to insert not-duplicate pair (near-dup side)")
			}
			// Best-effort: refresh the companion review and auto-approve it if no
			// issues remain after the duplicate pair is removed.
			h.recheckCompanionNotDuplicateReview(ctx, companionULID, eventULID, reviewedBy)
		}
	}
}

// recheckCompanionNotDuplicateReview removes duplicate-pair warnings from the exact
// companion review row and then rechecks that pending event: if no warnings remain,
// the companion review is auto-approved; otherwise it stays pending with refreshed
// warnings.
//
// Errors are logged but not propagated — this is a best-effort companion cleanup.
func (h *AdminReviewQueueHandler) recheckCompanionNotDuplicateReview(ctx context.Context, companionULID, eventULID, reviewedBy string) {
	// Find the exact companion review that is cross-linked to eventULID.
	companion, err := h.Repository.GetPendingReviewByEventUlidAndDuplicateUlid(ctx, companionULID, eventULID)
	if err != nil {
		// ErrNotFound is normal (companion may have been already processed or never
		// existed).  Any other error is unexpected but still best-effort.
		if !errors.Is(err, events.ErrNotFound) {
			h.Logger.Warn().Str("companion_ulid", companionULID).Str("event_ulid", eventULID).Err(err).Msg("recheckCompanionNotDuplicateReview: failed to look up companion review")
		}
		return
	}
	if companion == nil {
		// No pending review for this companion/duplicate pair — nothing to do.
		return
	}

	updatedWarnings, err := filteredCompanionWarnings(companion, eventULID)
	if err != nil {
		h.Logger.Warn().Int("review_id", companion.ID).Str("companion_ulid", companionULID).Str("event_ulid", eventULID).Err(err).Msg("recheckCompanionNotDuplicateReview: failed to filter companion warnings")
		return
	}

	if err := h.Repository.UpdateReviewWarnings(ctx, companion.ID, updatedWarnings); err != nil {
		h.Logger.Warn().Int("review_id", companion.ID).Str("companion_ulid", companionULID).Str("event_ulid", eventULID).Err(err).Msg("recheckCompanionNotDuplicateReview: failed to update companion warnings")
		return
	}

	if string(updatedWarnings) == "[]" {
		if h.AdminService == nil {
			h.Logger.Warn().Int("review_id", companion.ID).Str("companion_ulid", companionULID).Str("event_ulid", eventULID).Msg("recheckCompanionNotDuplicateReview: admin service unavailable for auto-approval")
			return
		}
		note := "Auto-approved after companion not-duplicate recheck"
		if _, err := h.AdminService.ApproveEventWithReview(ctx, companionULID, companion.ID, reviewedBy, &note); err != nil {
			h.Logger.Warn().Int("review_id", companion.ID).Str("companion_ulid", companionULID).Str("event_ulid", eventULID).Err(err).Msg("recheckCompanionNotDuplicateReview: failed to auto-approve companion review")
		}
		return
	}
}

func filteredCompanionWarnings(companion *events.ReviewQueueEntry, eventULID string) ([]byte, error) {
	if companion == nil || len(companion.Warnings) == 0 {
		return []byte("[]"), nil
	}

	var warnings []events.ValidationWarning
	if err := json.Unmarshal(companion.Warnings, &warnings); err != nil {
		return nil, fmt.Errorf("parse companion warnings: %w", err)
	}

	filtered := make([]events.ValidationWarning, 0, len(warnings))
	for _, warning := range warnings {
		switch warning.Code {
		case "potential_duplicate":
			updatedWarning, keep := filterPotentialDuplicateWarning(warning, eventULID)
			if keep {
				filtered = append(filtered, updatedWarning)
			}
		case "near_duplicate_of_new_event":
			if companion.DuplicateOfEventULID != nil && *companion.DuplicateOfEventULID == eventULID {
				continue
			}
			filtered = append(filtered, warning)
		default:
			filtered = append(filtered, warning)
		}
	}

	encoded, err := json.Marshal(filtered)
	if err != nil {
		return nil, fmt.Errorf("marshal companion warnings: %w", err)
	}
	return encoded, nil
}

func filterPotentialDuplicateWarning(warning events.ValidationWarning, eventULID string) (events.ValidationWarning, bool) {
	matchesRaw, ok := warning.Details["matches"]
	if !ok {
		return warning, true
	}
	matches, ok := matchesRaw.([]any)
	if !ok {
		return warning, true
	}

	filteredMatches := make([]any, 0, len(matches))
	removed := false
	for _, match := range matches {
		matchMap, ok := match.(map[string]any)
		if !ok {
			filteredMatches = append(filteredMatches, match)
			continue
		}
		candidateULID, ok := matchMap["ulid"].(string)
		if ok && candidateULID == eventULID {
			removed = true
			continue
		}
		filteredMatches = append(filteredMatches, match)
	}

	if !removed {
		return warning, true
	}
	if len(filteredMatches) == 0 {
		return warning, false
	}

	updatedDetails := make(map[string]any, len(warning.Details))
	for key, value := range warning.Details {
		updatedDetails[key] = value
	}
	updatedDetails["matches"] = filteredMatches
	warning.Details = updatedDetails
	return warning, true
}
