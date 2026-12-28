package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/ids"
	"github.com/Togather-Foundation/server/internal/domain/tombstones"
	"github.com/Togather-Foundation/server/internal/validation"
	"github.com/rs/zerolog"
)

// AdminService provides admin operations for event management
type AdminService struct {
	repo             Repository
	requireHTTPS     bool
	defaultTZ        string
	validationConfig config.ValidationConfig
	baseURL          string // canonical base URL for tombstone/superseded_by URIs (e.g. "https://toronto.togather.foundation")
	ingestService    *IngestService
	logger           zerolog.Logger
}

func NewAdminService(repo Repository, requireHTTPS bool, defaultTimezone string, validationConfig config.ValidationConfig, baseURL string, logger zerolog.Logger) *AdminService {
	if baseURL == "" {
		panic("NewAdminService: baseURL must not be empty — set SERVER_BASE_URL (default: http://localhost:8080)")
	}
	svc := &AdminService{
		repo:             repo,
		requireHTTPS:     requireHTTPS,
		defaultTZ:        defaultTimezone,
		validationConfig: validationConfig.WithDefaults(),
		baseURL:          baseURL,
		logger:           logger,
	}
	// Auto-create an internal IngestService so that existing tests that never
	// call WithIngestService still work.  Router.go will call WithIngestService
	// after both services are created to share the same configured instance.
	svc.ingestService = NewIngestService(repo, "", defaultTimezone, validationConfig, logger)
	return svc
}

// WithIngestService wires a pre-configured IngestService into AdminService so
// that the Consolidate create path can share the full ingest pipeline.
// Returns the receiver for convenience.
func (s *AdminService) WithIngestService(svc *IngestService) *AdminService {
	s.ingestService = svc
	return s
}

// eventURI returns the canonical URI for an event ULID.
// baseURL is guaranteed non-empty by NewAdminService; if URI construction
// fails the error is returned rather than silently emitting a bare ULID into a
// tombstone or superseded_by field — either would violate the SEL spec.
func (s *AdminService) eventURI(ulid string) (string, error) {
	if ulid == "" {
		return "", fmt.Errorf("eventURI: ulid must not be empty")
	}
	uri, err := ids.BuildCanonicalURI(s.baseURL, "events", ulid)
	if err != nil {
		return "", fmt.Errorf("build canonical URI for event %s: %w", ulid, err)
	}
	return uri, nil
}

// UpdateEventParams contains fields that can be updated by admins
type UpdateEventParams struct {
	Attributions   []LicenseAttribution
	Name           *string
	Description    *string
	LifecycleState *string
	ImageURL       *string
	PublicURL      *string
	EventDomain    *string
	Keywords       []string
	// DedupHash rewrites the Layer-1 identity hash. Set when a feed rename
	// changes the name (and therefore the hash) of an event it owns.
	DedupHash *string
	// PublishedVenueID resolves the event-level place after its last gated occurrence is published.
	PublishedVenueID *string
}

// MergeEventsParams contains IDs for merging duplicate events
type MergeEventsParams struct {
	PrimaryULID   string
	DuplicateULID string
}

// ConsolidateParams defines the request for atomic event consolidation.
//
// Exactly one of the following must hold:
//   - EventULID only: promote an existing event as canonical with no field changes.
//   - EventULID + Event: promote an existing event as canonical AND apply field edits
//     atomically inside the same transaction. Patchable fields: name, description, url,
//     image, eventDomain, keywords, inLanguage, isAccessibleForFree, offers, organizer,
//     virtualLocation, sameAs, license. Ignored on the patch path: startDate, endDate,
//     doorTime, occurrences, source, lifecycle_state, and scraper-only hints.
//   - Event only: create a new canonical event (full ingest pipeline).
//
// Retire must have at least one ULID in all cases.
type ConsolidateParams struct {
	// Event creates a new canonical event (EventULID absent), or patches the fields
	// of the promoted canonical event (EventULID present). See doc above for which
	// fields are applied vs ignored on the patch path.
	Event *EventInput
	// EventULID promotes an existing event as canonical. When Event is also set,
	// its patchable fields are applied to the canonical event inside the transaction.
	EventULID string
	// Retire lists event ULIDs to soft-delete with tombstones. Required, min 1.
	Retire []string
	// TransferOccurrences copies occurrences from each retired event to the canonical
	// event before retirement, reusing exact slots. Other overlaps cause
	// ErrOccurrenceOverlap (409) and roll back consolidation. Default false.
	TransferOccurrences bool
}

// ConsolidateResult contains the outcome of an atomic consolidation operation.
type ConsolidateResult struct {
	Event                  *Event
	LifecycleState         string
	IsDuplicate            bool
	IsMerged               bool
	NeedsReview            bool
	Warnings               []ValidationWarning
	Retired                []string
	ReviewEntriesDismissed []int
}

var (
	ErrInvalidUpdateParams            = errors.New("invalid update parameters")
	ErrCannotMergeSameEvent           = errors.New("cannot merge event with itself")
	ErrEventDeleted                   = errors.New("event has been deleted")
	ErrEventAlreadyMerged             = errors.New("event has already been merged")
	ErrAmbiguousOccurrenceSource      = errors.New("source event has multiple occurrences: cannot absorb ambiguously")
	ErrZeroOccurrenceSource           = errors.New("source event has no occurrences: cannot determine which occurrence to absorb")
	ErrAmbiguousOccurrenceDispatch    = errors.New("review entry has both potential_duplicate and near_duplicate_of_new_event warnings: cannot determine add-occurrence path unambiguously")
	ErrWrongOccurrencePath            = errors.New("review entry warnings do not match the requested add-occurrence path")
	ErrUnsupportedReviewForOccurrence = errors.New("review entry has no potential_duplicate or near_duplicate_of_new_event warning: add-occurrence requires a supported duplicate warning")
	// ErrMalformedWarnings is returned by occurrenceDispatchPath when the persisted
	// warnings column cannot be parsed as JSON.  This is a data-integrity fault —
	// the DB row was written with invalid JSON — and must surface as an internal
	// server error (500) rather than silently degrading to the "unsupported" path.
	ErrMalformedWarnings = errors.New("review entry warnings column contains malformed JSON: data integrity fault")
)

// OccurrenceDispatchPath classifies a raw warnings JSON blob into one of three
// outcomes for the add-as-occurrence dispatch:
//
//   - "forward"      — the review has at least one potential_duplicate warning and no
//     near_duplicate_of_new_event warning → use AddOccurrenceFromReview.
//   - "neardup"      — the review has at least one near_duplicate_of_new_event warning
//     and no potential_duplicate warning → use AddOccurrenceFromReviewNearDup.
//   - "unsupported"  — neither warning type is present (e.g. no warnings or only
//     quality/completeness warnings) → reject with ErrUnsupportedReviewForOccurrence.
//
// Returns ErrAmbiguousOccurrenceDispatch if BOTH warning types are present.
// Returns ErrMalformedWarnings if the warnings column cannot be parsed as JSON —
// this is a data-integrity fault and must surface as an internal server error.
func OccurrenceDispatchPath(warningsJSON []byte) (string, error) {
	return occurrenceDispatchPath(warningsJSON)
}

// occurrenceDispatchPath is the unexported implementation shared between the exported
// OccurrenceDispatchPath wrapper (handler pre-check) and internal service TX paths.
func occurrenceDispatchPath(warningsJSON []byte) (string, error) {
	if len(warningsJSON) == 0 {
		return "unsupported", nil
	}
	var warnings []ValidationWarning
	if err := json.Unmarshal(warningsJSON, &warnings); err != nil {
		// Malformed warnings JSON is a data-integrity fault: the DB row was written
		// with invalid JSON.  Do NOT silently degrade to "unsupported" — that would
		// produce a misleading unsupported-review 422.  Return ErrMalformedWarnings
		// so callers can surface this as an internal server error (500).
		return "", fmt.Errorf("parse warnings JSON: %w", ErrMalformedWarnings)
	}
	var hasNearDup, hasPotDup bool
	for _, w := range warnings {
		switch w.Code {
		case "near_duplicate_of_new_event":
			hasNearDup = true
		case "potential_duplicate":
			hasPotDup = true
		}
	}
	if hasNearDup && hasPotDup {
		return "", ErrAmbiguousOccurrenceDispatch
	}
	if hasNearDup {
		return "neardup", nil
	}
	if hasPotDup {
		return "forward", nil
	}
	return "unsupported", nil
}

const ReviewedBySystem = "system"

// recomputeLifecycleAfterReview checks whether the given event (which must be in
// pending_review state) still has unresolved pending review rows. If none remain,
// the lifecycle is promoted to "published". Must be called inside an active transaction.
//
// GetPendingReviewByEventUlid returns (nil, nil) when no pending review exists —
// it does NOT return ErrNotFound. The nil/nil check below is the correct signal.
func (s *AdminService) recomputeLifecycleAfterReview(ctx context.Context, txRepo Repository, eventULID string, event *Event) error {
	if event.LifecycleState != "pending_review" {
		return nil
	}
	remaining, err := txRepo.GetPendingReviewByEventUlid(ctx, eventULID)
	if err != nil {
		return fmt.Errorf("check remaining reviews for %s: %w", eventULID, err)
	}
	if remaining == nil {
		published := "published"
		if _, err := txRepo.UpdateEvent(ctx, eventULID, UpdateEventParams{
			LifecycleState: &published,
		}); err != nil {
			return fmt.Errorf("publish event %s after review recompute: %w", eventULID, err)
		}
	}
	return nil
}

// AddOccurrenceFromReview atomically adds the review entry's event occurrence to a target
// recurring-series event, soft-deletes the review's own event, and marks the review
// as "merged" — all in a single database transaction.
//
// The targetEventULID identifies the existing recurring-series event.  The new
// occurrence is constructed from the **locked source event's sole occurrence** —
// not from the review entry's snapshot EventStartTime / EventEndTime, which may be
// stale if the source event was edited after ingest.  The source event is fetched and
// re-read under a row-level lock inside the transaction to prevent TOCTOU races.
//
// Pre-conditions checked under the transaction lock:
//   - The review entry must be in "pending" status (else ErrConflict).
//   - The locked review warnings must indicate the "forward" (potential_duplicate) path
//     (else ErrWrongOccurrencePath or ErrUnsupportedReviewForOccurrence or
//     ErrAmbiguousOccurrenceDispatch).
//   - The source event must have exactly one occurrence (else ErrZeroOccurrenceSource
//     or ErrAmbiguousOccurrenceSource).
//   - The target event must not be deleted (else ErrEventDeleted).
//
// If the new time range overlaps any existing occurrence on the target event,
// ErrOccurrenceOverlap is returned and the transaction is rolled back.
func (s *AdminService) AddOccurrenceFromReview(ctx context.Context, reviewID int, targetEventULID string, reviewedBy string) (*ReviewQueueEntry, error) {
	if targetEventULID == "" {
		return nil, ErrInvalidUpdateParams
	}

	// Begin transaction
	txRepo, txCommitter, err := s.repo.BeginTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = txCommitter.Rollback(ctx) }()

	// Lock the review queue row before inspecting its status.  This ensures that
	// two concurrent admin requests for the same review entry are serialised: the
	// second request will block on the lock, then re-read the already-updated
	// status and return ErrConflict — instead of both proceeding past the pending
	// check and producing a confusing downstream error.
	review, err := txRepo.LockReviewQueueEntryForUpdate(ctx, reviewID)
	if err != nil {
		return nil, fmt.Errorf("lock review entry: %w", err)
	}
	if review.Status != "pending" {
		return nil, fmt.Errorf("review entry %d has already been %s: %w", reviewID, review.Status, ErrConflict)
	}

	// Re-validate the dispatch path from the locked warnings to prevent a stale
	// pre-read in the handler from routing to the wrong path.  If the warnings
	// changed since the handler's advisory read, the locked row is authoritative.
	lockedPath, pathErr := occurrenceDispatchPath(review.Warnings)
	if pathErr != nil {
		// Both warning types present — ambiguous dispatch.
		return nil, fmt.Errorf("review entry %d: %w", reviewID, pathErr)
	}
	if lockedPath == "neardup" {
		// The locked warnings indicate the near-dup path; the caller chose the wrong method.
		return nil, fmt.Errorf("review entry %d warnings indicate near_duplicate_of_new_event path: %w", reviewID, ErrWrongOccurrencePath)
	}
	if lockedPath == "unsupported" {
		// No supported duplicate warning present — forward path requires potential_duplicate.
		return nil, fmt.Errorf("review entry %d: %w", reviewID, ErrUnsupportedReviewForOccurrence)
	}

	// Look up the companion review for the target event and lock it BEFORE locking
	// any event row.  This preserves the review-first lock ordering used by all admin
	// methods (review → companion review → target event → source event) and prevents
	// deadlocks.  The companion review is created by near-dup ingest on the target
	// event and cross-links to the source event (review.EventULID) via duplicate_of_event_id.
	// We narrow the lookup to the exact counterpart using both the target ULID and the
	// source (review) event ULID — preventing the wrong unrelated pending review from
	// being dismissed when the target has multiple pending review rows.
	companionReview, compErr := txRepo.GetPendingReviewByEventUlidAndDuplicateUlid(ctx, targetEventULID, review.EventULID)
	if compErr != nil && !errors.Is(compErr, ErrNotFound) {
		return nil, fmt.Errorf("lookup companion review for target %s: %w", targetEventULID, compErr)
	}
	// companionReview == nil when ErrNotFound or no pending entry exists — both are fine.

	var lockedCompanion *ReviewQueueEntry
	if companionReview != nil {
		lc, lockErr := txRepo.LockReviewQueueEntryForUpdate(ctx, companionReview.ID)
		if lockErr != nil {
			if !errors.Is(lockErr, ErrNotFound) {
				return nil, fmt.Errorf("lock companion review id=%d: %w", companionReview.ID, lockErr)
			}
			// Companion was deleted concurrently — not fatal.
		} else {
			lockedCompanion = lc
		}
	}

	target, err := txRepo.GetByULID(ctx, targetEventULID)
	if err != nil {
		return nil, fmt.Errorf("get target event %s: %w", targetEventULID, err)
	}

	// Acquire a row-level lock on the target event BEFORE the eligibility recheck so
	// that two concurrent add-occurrence requests for the same target cannot both pass
	// the read-then-write gap (TOCTOU).  The lock is held until the transaction commits
	// or rolls back.
	if err := txRepo.LockEventForUpdate(ctx, target.ID); err != nil {
		return nil, fmt.Errorf("lock target event %s: %w", targetEventULID, err)
	}

	// Re-read under lock and validate eligibility.  Any lifecycle state other than
	// "deleted" is acceptable — admins may add occurrences to draft, pending_review,
	// cancelled, or published series events.
	target, err = txRepo.GetByULID(ctx, targetEventULID)
	if err != nil {
		return nil, fmt.Errorf("get target event %s (post-lock): %w", targetEventULID, err)
	}
	if target.LifecycleState == "deleted" {
		return nil, fmt.Errorf("target event %s: %w", targetEventULID, ErrEventDeleted)
	}

	// Ensure the review's own event is not the same as the target
	if review.EventULID == targetEventULID {
		return nil, fmt.Errorf("review event and target event are the same (%s): %w", targetEventULID, ErrCannotMergeSameEvent)
	}

	// Fetch the review (source) event to get its internal ID for locking.
	// We lock the source AFTER the target lock, preserving the lock ordering:
	// review → target event → source event.  This prevents a TOCTOU race where a
	// concurrent request modifies the source event's occurrences between the fetch
	// and the soft-delete.
	reviewEvent, err := txRepo.GetByULID(ctx, review.EventULID)
	if err != nil {
		return nil, fmt.Errorf("get review event %s: %w", review.EventULID, err)
	}

	// Acquire a row-level lock on the source event so that its occurrence timestamps
	// cannot be mutated between our read and the soft-delete commit.
	if err := txRepo.LockEventForUpdate(ctx, reviewEvent.ID); err != nil {
		return nil, fmt.Errorf("lock source event %s: %w", review.EventULID, err)
	}

	// Re-read the source event under lock to get authoritative occurrence timestamps.
	// The review row's EventStartTime / EventEndTime are a snapshot taken at ingest
	// time and may diverge from the actual occurrence if the event was edited after
	// ingest.  Using stale snapshot timestamps would add the wrong time slot to the
	// target series and then soft-delete the source — data corruption.
	reviewEvent, err = txRepo.GetByULID(ctx, review.EventULID)
	if err != nil {
		return nil, fmt.Errorf("get review event %s (post-lock): %w", review.EventULID, err)
	}

	// Reject source events that were deleted (soft-deleted via any reason) between
	// the time the review was created and now.  The most common causes are a
	// concurrent admin absorbing the same event or a duplicate-merge that ran in
	// parallel.  Returning ErrEventDeleted here surfaces the same sentinel that the
	// target-deleted guard already uses, keeping error handling uniform in the handler.
	if reviewEvent.LifecycleState == "deleted" {
		return nil, fmt.Errorf("source event %s is deleted: %w", review.EventULID, ErrEventDeleted)
	}

	// Reject multi-occurrence and zero-occurrence sources.
	//
	// Multiple occurrences: only one occurrence can be absorbed (the one matching
	// the review entry's EventStartTime), so soft-deleting the entire source event
	// would silently lose the remaining occurrences — data loss.
	//
	// Zero occurrences: there is nothing to absorb; the review start/end timestamps
	// belong to the review entry, not to a real occurrence on the source event.
	//
	// In both cases the admin must resolve the source event before retrying.
	if len(reviewEvent.Occurrences) > 1 {
		return nil, fmt.Errorf("source event %s has %d occurrences: %w",
			review.EventULID, len(reviewEvent.Occurrences), ErrAmbiguousOccurrenceSource)
	}
	if len(reviewEvent.Occurrences) == 0 {
		return nil, fmt.Errorf("source event %s has no occurrences: %w",
			review.EventULID, ErrZeroOccurrenceSource)
	}

	// Find the sole occurrence and extract its locked timestamps together with all
	// occurrence-level metadata.  We always have exactly one occurrence at this point
	// (the multi/zero cases above already returned).  The matched occurrence is the
	// source of truth for start/end times — do NOT use review.EventStartTime /
	// review.EventEndTime (snapshot values that may be stale).
	matchedOcc := &reviewEvent.Occurrences[0]
	if reviewEvent.VirtualLocationDisclosure != target.VirtualLocationDisclosure {
		return nil, ValidationError{Field: "virtualLocationDisclosure", Message: "source and target events must have matching virtual location disclosure"}
	}

	// Occurrence timestamps — from the source event, not the review snapshot.
	occStartTime := matchedOcc.StartTime
	occEndTime := matchedOcc.EndTime

	// The all-day marker travels with the source occurrence so absorbing an
	// all-day occurrence into a reviewed series does not silently drop it.
	occIsAllDay := matchedOcc.IsAllDay

	// Occurrence-level metadata defaults seeded from the target series.
	occTimezone := s.defaultTZ
	occVenueID := target.PrimaryVenueID
	var occVirtualURL *string
	var occDoorTime *time.Time
	var occTicketURL *string
	var occPriceMin *float64
	var occPriceMax *float64
	var occPriceCurrency string
	var occAvailability string

	// Override with occurrence-level values from the source event so that pricing,
	// door time, ticket URL, timezone, venue, and virtual URL survive absorption.
	if matchedOcc.Timezone != "" {
		occTimezone = matchedOcc.Timezone
	}
	if matchedOcc.VenueID != nil {
		occVenueID = matchedOcc.VenueID
	}
	if matchedOcc.VirtualURL != nil && *matchedOcc.VirtualURL != "" {
		occVirtualURL = matchedOcc.VirtualURL
	}
	if matchedOcc.DoorTime != nil {
		occDoorTime = matchedOcc.DoorTime
	}
	if matchedOcc.TicketURL != "" {
		occTicketURL = &matchedOcc.TicketURL
	}
	if matchedOcc.PriceMin != nil {
		occPriceMin = matchedOcc.PriceMin
	}
	if matchedOcc.PriceMax != nil {
		occPriceMax = matchedOcc.PriceMax
	}
	if matchedOcc.PriceCurrency != "" {
		occPriceCurrency = matchedOcc.PriceCurrency
	}
	if matchedOcc.Availability != "" {
		occAvailability = matchedOcc.Availability
	}

	// Overlap check uses the locked occurrence timestamps (not the review snapshot).
	overlaps, err := txRepo.CheckOccurrenceOverlap(ctx, target.ID, occStartTime, occEndTime)
	if err != nil {
		return nil, fmt.Errorf("check overlap: %w", err)
	}
	if overlaps {
		return nil, fmt.Errorf("new occurrence [%s, %v] on event %s: %w",
			occStartTime.Format(time.RFC3339),
			occEndTime,
			targetEventULID,
			ErrOccurrenceOverlap,
		)
	}

	err = txRepo.CreateOccurrence(ctx, OccurrenceCreateParams{
		EventID:                 target.ID,
		VirtualLocationWithheld: target.VirtualLocationDisclosure == VirtualLocationDisclosureRegistrationRequired,
		StartTime:               occStartTime,
		EndTime:                 occEndTime,
		Timezone:                occTimezone,
		IsAllDay:                occIsAllDay,
		DoorTime:                occDoorTime,
		VenueID:                 occVenueID,
		VirtualURL:              occVirtualURL,
		TicketURL:               occTicketURL,
		PriceMin:                occPriceMin,
		PriceMax:                occPriceMax,
		PriceCurrency:           occPriceCurrency,
		Availability:            occAvailability,
	})
	if err != nil {
		return nil, fmt.Errorf("create occurrence: %w", err)
	}

	err = txRepo.SoftDeleteEvent(ctx, review.EventULID, "absorbed_as_occurrence")
	if err != nil {
		return nil, fmt.Errorf("soft-delete review event: %w", err)
	}

	// Clean up the source event's occurrence rows.  Soft-delete (UPDATE) does not
	// trigger ON DELETE CASCADE, so orphaned occurrence rows would remain without
	// explicit cleanup.
	if err := txRepo.DeleteOccurrencesByEventULID(ctx, review.EventULID); err != nil {
		return nil, fmt.Errorf("delete source occurrences: %w", err)
	}

	// Tombstone for the absorbed event
	targetURI, err := s.eventURI(targetEventULID)
	if err != nil {
		return nil, fmt.Errorf("canonical URI for target: %w", err)
	}
	reviewEventURI, err := s.eventURI(reviewEvent.ULID)
	if err != nil {
		return nil, fmt.Errorf("canonical URI for review event: %w", err)
	}
	tombstonePayload, err := buildTombstonePayload(reviewEventURI, reviewEvent.Name, &targetURI, "absorbed_as_occurrence")
	if err != nil {
		return nil, fmt.Errorf("build tombstone: %w", err)
	}
	err = txRepo.CreateTombstone(ctx, TombstoneCreateParams{
		EventID:      reviewEvent.ID,
		EventURI:     reviewEventURI,
		DeletedAt:    time.Now(),
		Reason:       "absorbed_as_occurrence",
		SupersededBy: &targetURI,
		Payload:      tombstonePayload,
	})
	if err != nil {
		return nil, fmt.Errorf("create tombstone: %w", err)
	}

	// Mark the review as merged (re-using the MergeReview status path with the target ULID)
	reviewEntry, err := txRepo.MergeReview(ctx, reviewID, reviewedBy, targetEventULID)
	if err != nil {
		return nil, fmt.Errorf("update review status: %w", err)
	}

	// Dismiss the companion review entry on the target event (if present and still
	// pending).  This mirrors the companion handling in AddOccurrenceFromReviewNearDup.
	// Without this, the target event retains an orphaned pending review row that
	// references the now-deleted source event, polluting the review queue and
	// blocking retry attempts.
	if lockedCompanion != nil && lockedCompanion.Status == "pending" {
		if _, mergeErr := txRepo.MergeReview(ctx, lockedCompanion.ID, reviewedBy, targetEventULID); mergeErr != nil {
			if errors.Is(mergeErr, ErrNotFound) || errors.Is(mergeErr, ErrConflict) {
				// Race outcome: companion was already dismissed by a concurrent request.
				// Log-worthy but non-fatal — continue so the primary review is resolved.
				_ = mergeErr
			} else {
				return nil, fmt.Errorf("dismiss companion review id=%d: %w", lockedCompanion.ID, mergeErr)
			}
		}
	}

	// Recompute whether the target event should leave review.
	if err := s.recomputeLifecycleAfterReview(ctx, txRepo, targetEventULID, target); err != nil {
		return nil, err
	}

	if err := txCommitter.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit transaction: %w", err)
	}

	return reviewEntry, nil
}

// AddOccurrenceFromReviewNearDup handles the near_duplicate_of_new_event case:
// the review entry sits on the *existing* recurring-series event, and
// DuplicateOfEventULID points to the *newly ingested* event that should be
// absorbed as an occurrence.
//
// Semantics (reversed from AddOccurrenceFromReview):
//   - Target  = review.EventULID  (existing series — preserved)
//   - Source  = review.DuplicateOfEventULID (newly ingested event — absorbed)
//
// The source event must have exactly one occurrence.  If it has multiple
// occurrences the method returns ErrAmbiguousOccurrenceSource without making
// any changes — the admin must resolve the source event first.
//
// Lock ordering (review-first discipline, mirrors all other admin methods):
//  1. Lock the near-dup review entry.
//  2. Look up the companion review for the source event (read-only).
//  3. Lock the companion review (if found) — all review locks before any event locks.
//  4. Lock the target (existing series) event.
//  5. Fetch and lock the source event (after target lock to preserve ordering).
//
// The method atomically:
//  1. Locks the near-dup review entry and verifies it is still pending.
//  2. Looks up and locks the source event's companion review entry (if present).
//  3. Locks and re-reads the target (existing series) event.
//  4. Fetches and locks the source event; rejects if it has multiple occurrences.
//  5. Checks overlap for the source event's occurrence on the target.
//  6. Creates the occurrence on the target.
//  7. Soft-deletes the source event.
//  8. Creates a tombstone for the source event.
//  9. Marks the companion review as merged (if present and still pending).
//
// 10. Marks the near-dup review entry as merged.
func (s *AdminService) AddOccurrenceFromReviewNearDup(ctx context.Context, reviewID int, reviewedBy string) (*ReviewQueueEntry, *string, error) {
	// Begin transaction
	txRepo, txCommitter, err := s.repo.BeginTx(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = txCommitter.Rollback(ctx) }()

	// Step 1: Lock the near-dup review entry first.
	review, err := txRepo.LockReviewQueueEntryForUpdate(ctx, reviewID)
	if err != nil {
		return nil, nil, fmt.Errorf("lock near-dup review entry: %w", err)
	}
	if review.Status != "pending" {
		return nil, nil, fmt.Errorf("near-dup review entry %d has already been %s: %w", reviewID, review.Status, ErrConflict)
	}

	// Re-validate the dispatch path from the locked warnings to prevent a stale
	// pre-read in the handler from routing to the wrong path.
	lockedPath, pathErr := occurrenceDispatchPath(review.Warnings)
	if pathErr != nil {
		return nil, nil, fmt.Errorf("near-dup review entry %d: %w", reviewID, pathErr)
	}
	if lockedPath == "forward" {
		// The locked warnings indicate the forward path; the caller chose the wrong method.
		return nil, nil, fmt.Errorf("near-dup review entry %d warnings do not indicate near_duplicate_of_new_event path: %w", reviewID, ErrWrongOccurrencePath)
	}
	if lockedPath == "unsupported" {
		// No supported duplicate warning present — near-dup path requires near_duplicate_of_new_event.
		return nil, nil, fmt.Errorf("near-dup review entry %d: %w", reviewID, ErrUnsupportedReviewForOccurrence)
	}
	if review.DuplicateOfEventULID == nil || *review.DuplicateOfEventULID == "" {
		return nil, nil, fmt.Errorf("near-dup review entry %d has no duplicate event ULID: %w", reviewID, ErrInvalidUpdateParams)
	}
	sourceEventULID := *review.DuplicateOfEventULID // new event → to be absorbed
	targetEventULID := review.EventULID             // existing series → kept

	if sourceEventULID == targetEventULID {
		return nil, nil, fmt.Errorf("near-dup review source and target are the same (%s): %w", targetEventULID, ErrCannotMergeSameEvent)
	}

	// Step 2+3: Look up the companion review for the source event and lock it BEFORE
	// locking any event row.  This preserves the review-first lock ordering used by
	// all other admin methods and eliminates the deadlock risk that arises when a
	// companion review lock is acquired after an event lock (lock-order inversion).
	//
	// We narrow the lookup to the exact counterpart using both the source event ULID
	// and the target (existing series) ULID via duplicate_of_event_id — preventing the
	// wrong unrelated pending review from being dismissed when the source event has
	// multiple pending review rows.
	//
	// A concurrent admin action on the companion may have committed between our
	// GetPending read and the LockForUpdate; we re-read status under lock and skip
	// the merge if it is no longer pending.
	companionReview, err := txRepo.GetPendingReviewByEventUlidAndDuplicateUlid(ctx, sourceEventULID, targetEventULID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, nil, fmt.Errorf("lookup companion review for source %s: %w", sourceEventULID, err)
	}
	// companionReview == nil when ErrNotFound or no pending entry exists — both are fine.

	var lockedCompanion *ReviewQueueEntry
	if companionReview != nil {
		lc, lockErr := txRepo.LockReviewQueueEntryForUpdate(ctx, companionReview.ID)
		if lockErr != nil {
			if !errors.Is(lockErr, ErrNotFound) {
				// ErrNotFound means the companion was concurrently deleted — not fatal.
				return nil, nil, fmt.Errorf("lock companion review id=%d: %w", companionReview.ID, lockErr)
			}
			// Companion was deleted; treat as if there is no companion.
		} else {
			lockedCompanion = lc
		}
	}

	// Step 4: Fetch target (existing series) for locking.
	target, err := txRepo.GetByULID(ctx, targetEventULID)
	if err != nil {
		return nil, nil, fmt.Errorf("get target event %s: %w", targetEventULID, err)
	}

	// Lock target before eligibility recheck (TOCTOU guard).
	if err := txRepo.LockEventForUpdate(ctx, target.ID); err != nil {
		return nil, nil, fmt.Errorf("lock target event %s: %w", targetEventULID, err)
	}

	// Re-read target under lock.
	target, err = txRepo.GetByULID(ctx, targetEventULID)
	if err != nil {
		return nil, nil, fmt.Errorf("get target event %s (post-lock): %w", targetEventULID, err)
	}
	if target.LifecycleState == "deleted" {
		return nil, nil, fmt.Errorf("target event %s: %w", targetEventULID, ErrEventDeleted)
	}

	// Step 5: Fetch and lock the source (new) event.
	// Lock ordering: review rows → target event → source event.  The source is locked
	// AFTER the target event to avoid lock-order inversion.  Without this lock a
	// concurrent request that edits the source event's occurrence timestamps could
	// race between our GetByULID read and the eventual soft-delete, causing us to
	// absorb the wrong time slot (TOCTOU data corruption).
	sourceEvent, err := txRepo.GetByULID(ctx, sourceEventULID)
	if err != nil {
		return nil, nil, fmt.Errorf("get source event %s: %w", sourceEventULID, err)
	}

	if err := txRepo.LockEventForUpdate(ctx, sourceEvent.ID); err != nil {
		return nil, nil, fmt.Errorf("lock source event %s: %w", sourceEventULID, err)
	}

	// Re-read source event under lock to get authoritative occurrence timestamps.
	sourceEvent, err = txRepo.GetByULID(ctx, sourceEventULID)
	if err != nil {
		return nil, nil, fmt.Errorf("get source event %s (post-lock): %w", sourceEventULID, err)
	}

	// Reject source events that were deleted between review creation and now.
	// This mirrors the guard in AddOccurrenceFromReview and uses the same sentinel
	// so the handler can treat both paths uniformly.
	if sourceEvent.LifecycleState == "deleted" {
		return nil, nil, fmt.Errorf("source event %s is deleted: %w", sourceEventULID, ErrEventDeleted)
	}

	// Reject ambiguous multi-occurrence sources.  The near-dup ingest path always
	// creates single-occurrence events, so more than one occurrence indicates a
	// non-standard state that would silently drop occurrences if we absorbed only [0].
	if len(sourceEvent.Occurrences) > 1 {
		return nil, nil, fmt.Errorf("source event %s has %d occurrences: %w",
			sourceEventULID, len(sourceEvent.Occurrences), ErrAmbiguousOccurrenceSource)
	}

	// Reject zero-occurrence sources.  The review entry's EventStartTime belongs to
	// the *existing series* (target), not the newly-ingested source event — using it
	// as the occurrence start time would absorb the wrong date.  There is nothing safe
	// to absorb without a real occurrence on the source event.
	if len(sourceEvent.Occurrences) == 0 {
		return nil, nil, fmt.Errorf("source event %s has no occurrences: %w",
			sourceEventULID, ErrZeroOccurrenceSource)
	}

	// Derive start/end times for the new occurrence from the source event's sole occurrence.
	occStartTime := sourceEvent.Occurrences[0].StartTime
	occEndTime := sourceEvent.Occurrences[0].EndTime

	// Overlap check on the target.
	overlaps, err := txRepo.CheckOccurrenceOverlap(ctx, target.ID, occStartTime, occEndTime)
	if err != nil {
		return nil, nil, fmt.Errorf("check overlap: %w", err)
	}
	if overlaps {
		return nil, nil, fmt.Errorf("new occurrence [%s, %v] on event %s: %w",
			occStartTime.Format(time.RFC3339),
			occEndTime,
			targetEventULID,
			ErrOccurrenceOverlap,
		)
	}

	if sourceEvent.VirtualLocationDisclosure != target.VirtualLocationDisclosure {
		return nil, nil, ValidationError{Field: "virtualLocationDisclosure", Message: "source and target events must have matching virtual location disclosure"}
	}

	// Collect occurrence-level metadata from the source event's sole occurrence.
	occTimezone := s.defaultTZ
	occVenueID := target.PrimaryVenueID
	occIsAllDay := false
	var occVirtualURL *string
	var occDoorTime *time.Time
	var occTicketURL *string
	var occPriceMin *float64
	var occPriceMax *float64
	var occPriceCurrency string
	var occAvailability string

	if len(sourceEvent.Occurrences) > 0 {
		occ := &sourceEvent.Occurrences[0]
		// The all-day marker travels with the source occurrence so absorbing an
		// all-day occurrence into a reviewed series does not silently drop it.
		occIsAllDay = occ.IsAllDay
		if occ.Timezone != "" {
			occTimezone = occ.Timezone
		}
		if occ.VenueID != nil {
			occVenueID = occ.VenueID
		}
		if occ.VirtualURL != nil && *occ.VirtualURL != "" {
			occVirtualURL = occ.VirtualURL
		}
		if occ.DoorTime != nil {
			occDoorTime = occ.DoorTime
		}
		if occ.TicketURL != "" {
			occTicketURL = &occ.TicketURL
		}
		if occ.PriceMin != nil {
			occPriceMin = occ.PriceMin
		}
		if occ.PriceMax != nil {
			occPriceMax = occ.PriceMax
		}
		if occ.PriceCurrency != "" {
			occPriceCurrency = occ.PriceCurrency
		}
		if occ.Availability != "" {
			occAvailability = occ.Availability
		}
	}

	// Add the occurrence to the target series.
	if err = txRepo.CreateOccurrence(ctx, OccurrenceCreateParams{
		EventID:                 target.ID,
		VirtualLocationWithheld: target.VirtualLocationDisclosure == VirtualLocationDisclosureRegistrationRequired,
		StartTime:               occStartTime,
		EndTime:                 occEndTime,
		Timezone:                occTimezone,
		IsAllDay:                occIsAllDay,
		DoorTime:                occDoorTime,
		VenueID:                 occVenueID,
		VirtualURL:              occVirtualURL,
		TicketURL:               occTicketURL,
		PriceMin:                occPriceMin,
		PriceMax:                occPriceMax,
		PriceCurrency:           occPriceCurrency,
		Availability:            occAvailability,
	}); err != nil {
		return nil, nil, fmt.Errorf("create occurrence: %w", err)
	}

	// Soft-delete the source (new) event.
	if err = txRepo.SoftDeleteEvent(ctx, sourceEventULID, "absorbed_as_occurrence"); err != nil {
		return nil, nil, fmt.Errorf("soft-delete source event: %w", err)
	}

	// Clean up the source event's occurrence rows.  Soft-delete (UPDATE) does not
	// trigger ON DELETE CASCADE, so orphaned occurrence rows would remain without
	// explicit cleanup.
	if err := txRepo.DeleteOccurrencesByEventULID(ctx, sourceEventULID); err != nil {
		return nil, nil, fmt.Errorf("delete source occurrences: %w", err)
	}

	// Tombstone for the absorbed source event.
	targetURI, err := s.eventURI(targetEventULID)
	if err != nil {
		return nil, nil, fmt.Errorf("canonical URI for target: %w", err)
	}
	sourceEventURI, err := s.eventURI(sourceEvent.ULID)
	if err != nil {
		return nil, nil, fmt.Errorf("canonical URI for source event: %w", err)
	}
	tombstonePayload, err := buildTombstonePayload(sourceEventURI, sourceEvent.Name, &targetURI, "absorbed_as_occurrence")
	if err != nil {
		return nil, nil, fmt.Errorf("build tombstone: %w", err)
	}
	if err = txRepo.CreateTombstone(ctx, TombstoneCreateParams{
		EventID:      sourceEvent.ID,
		EventURI:     sourceEventURI,
		DeletedAt:    time.Now(),
		Reason:       "absorbed_as_occurrence",
		SupersededBy: &targetURI,
		Payload:      tombstonePayload,
	}); err != nil {
		return nil, nil, fmt.Errorf("create tombstone: %w", err)
	}

	// Step 9: Dismiss the companion review entry (if present and still pending).
	// The lock was already acquired in step 3 above, maintaining review-first order.
	if lockedCompanion != nil && lockedCompanion.Status == "pending" {
		if _, mergeErr := txRepo.MergeReview(ctx, lockedCompanion.ID, reviewedBy, targetEventULID); mergeErr != nil {
			if errors.Is(mergeErr, ErrNotFound) || errors.Is(mergeErr, ErrConflict) {
				// Race outcome: companion was already dismissed by a concurrent request.
				// Log-worthy but non-fatal — continue so the primary review is resolved.
				_ = mergeErr
			} else {
				return nil, nil, fmt.Errorf("dismiss companion review id=%d: %w", lockedCompanion.ID, mergeErr)
			}
		}
	}

	// Step 10: Mark the near-dup review entry as merged.
	// We call MergeReview with targetEventULID so that duplicateOfEventUlid is set to
	// the series ULID — giving the admin a direct navigation link after the action.
	reviewEntry, err := txRepo.MergeReview(ctx, reviewID, reviewedBy, targetEventULID)
	if err != nil {
		return nil, nil, fmt.Errorf("update near-dup review status: %w", err)
	}

	// Step 11: Recompute whether the target event should leave review.
	if err := s.recomputeLifecycleAfterReview(ctx, txRepo, targetEventULID, target); err != nil {
		return nil, nil, err
	}

	if err := txCommitter.Commit(ctx); err != nil {
		return nil, nil, fmt.Errorf("commit transaction: %w", err)
	}

	return reviewEntry, &targetEventULID, nil
}

// UpdateEvent updates event fields with admin attribution
// Returns the updated event
func (s *AdminService) UpdateEvent(ctx context.Context, ulid string, params UpdateEventParams) (*Event, error) {
	if ulid == "" {
		return nil, ErrInvalidUpdateParams
	}

	// Validate parameters
	if err := s.validateUpdateParams(params); err != nil {
		return nil, err
	}

	// Get existing event
	existing, err := s.repo.GetByULID(ctx, ulid)
	if err != nil {
		return nil, err
	}

	// Apply updates
	updates := buildUpdateMap(existing, params)
	if len(updates) == 0 {
		// No changes, return existing
		return existing, nil
	}

	// Keep the ingest identity hash for editorial changes. A feed observation
	// can prove the original venue and start date used to build that hash.
	updated, err := s.repo.UpdateEvent(ctx, ulid, params)
	if err != nil {
		return nil, fmt.Errorf("update event: %w", err)
	}

	return updated, nil
}

// PublishEvent changes lifecycle_state from draft to published
func (s *AdminService) PublishEvent(ctx context.Context, ulid string) (*Event, error) {
	if ulid == "" {
		return nil, ErrInvalidUpdateParams
	}

	// Get existing event
	existing, err := s.repo.GetByULID(ctx, ulid)
	if err != nil {
		return nil, err
	}

	// Check if already published
	if existing.LifecycleState == "published" {
		return existing, nil
	}

	// Update lifecycle state to published
	published := "published"
	params := UpdateEventParams{
		LifecycleState: &published,
	}

	return s.UpdateEvent(ctx, ulid, params)
}

// UnpublishEvent changes lifecycle_state from published to draft
func (s *AdminService) UnpublishEvent(ctx context.Context, ulid string) (*Event, error) {
	if ulid == "" {
		return nil, ErrInvalidUpdateParams
	}

	// Get existing event
	existing, err := s.repo.GetByULID(ctx, ulid)
	if err != nil {
		return nil, err
	}

	// Check if already draft
	if existing.LifecycleState == "draft" {
		return existing, nil
	}

	// Update lifecycle state to draft
	draft := "draft"
	params := UpdateEventParams{
		LifecycleState: &draft,
	}

	return s.UpdateEvent(ctx, ulid, params)
}

// MergeEventsWithReview atomically merges a duplicate event into a primary event AND
// updates the review queue entry status to "merged" in a single database transaction.
// This prevents inconsistency where the merge could succeed but the review status update fails.
//
// Lock ordering: review row is locked first, then event rows are acquired by
// executeMerge.  This matches the ordering used by all other review-based
// admin methods and prevents deadlocks when concurrent admin actions touch
// the same review/event set.
func (s *AdminService) MergeEventsWithReview(ctx context.Context, params MergeEventsParams, reviewID int, reviewedBy string) (*ReviewQueueEntry, error) {
	if params.PrimaryULID == "" || params.DuplicateULID == "" {
		return nil, ErrInvalidUpdateParams
	}

	if params.PrimaryULID == params.DuplicateULID {
		return nil, ErrCannotMergeSameEvent
	}

	// Begin transaction
	txRepo, txCommitter, err := s.repo.BeginTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}

	// Ensure rollback on error (no-op after commit)
	defer func() {
		_ = txCommitter.Rollback(ctx)
	}()

	// Lock the review row FIRST so that concurrent requests on the same review
	// are serialised here.  The second request will block, then re-read the
	// already-processed status and return ErrConflict.
	review, err := txRepo.LockReviewQueueEntryForUpdate(ctx, reviewID)
	if err != nil {
		return nil, fmt.Errorf("lock review entry: %w", err)
	}
	if review.Status != "pending" {
		return nil, fmt.Errorf("review entry %d has already been %s: %w", reviewID, review.Status, ErrConflict)
	}

	// Look up the companion review on the primary event (the near_duplicate_of_new_event
	// row that points back to the duplicate) and lock it BEFORE any event locks.
	// This matches the review-first lock ordering used by add-occurrence and prevents
	// deadlocks when concurrent admin actions touch the same review/event set.
	companionReview, compErr := txRepo.GetPendingReviewByEventUlidAndDuplicateUlid(ctx, params.PrimaryULID, params.DuplicateULID)
	if compErr != nil && !errors.Is(compErr, ErrNotFound) {
		return nil, fmt.Errorf("lookup companion review for primary %s: %w", params.PrimaryULID, compErr)
	}
	// companionReview == nil when ErrNotFound or no pending entry — both are fine.

	var lockedCompanion *ReviewQueueEntry
	if companionReview != nil {
		lc, lockErr := txRepo.LockReviewQueueEntryForUpdate(ctx, companionReview.ID)
		if lockErr != nil {
			if errors.Is(lockErr, ErrNotFound) {
				// Companion was concurrently deleted — treat as absent.
				lockedCompanion = nil
			} else {
				return nil, fmt.Errorf("lock companion review id=%d: %w", companionReview.ID, lockErr)
			}
		} else {
			lockedCompanion = lc
		}
	}

	if err := s.executeMerge(ctx, txRepo, params); err != nil {
		return nil, err
	}

	// Dismiss the companion review entry on the primary event (if present and still
	// pending).  This mirrors the companion handling in AddOccurrenceFromReview.
	// IMPORTANT: pass params.PrimaryULID here — the duplicate has already been
	// soft-deleted by executeMerge, so MergeReview's live-event lookup
	// (WHERE ulid = $1 AND deleted_at IS NULL) would fail if given DuplicateULID.
	if lockedCompanion != nil && lockedCompanion.Status == "pending" {
		if _, mergeErr := txRepo.MergeReview(ctx, lockedCompanion.ID, reviewedBy, params.PrimaryULID); mergeErr != nil {
			if errors.Is(mergeErr, ErrNotFound) || errors.Is(mergeErr, ErrConflict) {
				// Race outcome: companion was already dismissed — non-fatal.
				_ = mergeErr
			} else {
				return nil, fmt.Errorf("dismiss companion review id=%d: %w", lockedCompanion.ID, mergeErr)
			}
		}
	}

	// Update the review queue entry to "merged" status — within the same transaction
	reviewEntry, err := txRepo.MergeReview(ctx, reviewID, reviewedBy, params.PrimaryULID)
	if err != nil {
		return nil, fmt.Errorf("update review status: %w", err)
	}

	// Recompute whether the primary event should leave pending_review.
	primary, primaryErr := txRepo.GetByULID(ctx, params.PrimaryULID)
	if primaryErr != nil {
		return nil, fmt.Errorf("get primary event post-merge: %w", primaryErr)
	}
	if err := s.recomputeLifecycleAfterReview(ctx, txRepo, params.PrimaryULID, primary); err != nil {
		return nil, err
	}

	// Commit transaction — all operations succeed or none do
	err = txCommitter.Commit(ctx)
	if err != nil {
		return nil, fmt.Errorf("commit transaction: %w", err)
	}

	return reviewEntry, nil
}

// executeMerge performs the core merge operations within an existing transaction:
// verify events, enrich primary, soft-delete duplicate, create tombstone.
func (s *AdminService) executeMerge(ctx context.Context, txRepo Repository, params MergeEventsParams) error {
	// Verify both events exist
	primary, err := txRepo.GetByULID(ctx, params.PrimaryULID)
	if err != nil {
		return fmt.Errorf("primary event not found: %w", err)
	}

	duplicate, err := txRepo.GetByULID(ctx, params.DuplicateULID)
	if err != nil {
		return fmt.Errorf("duplicate event not found: %w", err)
	}

	// Verify neither event is deleted or already merged
	if primary.LifecycleState == "deleted" {
		s.logger.Warn().
			Str("primary_ulid", params.PrimaryULID).
			Str("duplicate_ulid", params.DuplicateULID).
			Msg("merge rejected: primary event is deleted")
		return fmt.Errorf("primary event %s: %w", params.PrimaryULID, ErrEventDeleted)
	}
	if duplicate.LifecycleState == "deleted" {
		s.logger.Warn().
			Str("primary_ulid", params.PrimaryULID).
			Str("duplicate_ulid", params.DuplicateULID).
			Msg("merge rejected: duplicate event is already deleted or merged")
		return fmt.Errorf("duplicate event %s: %w", params.DuplicateULID, ErrEventDeleted)
	}

	// Enrich primary event with data from the duplicate before soft-deleting it.
	// Admin merges use equal trust (0, 0) so only gap-filling occurs — the
	// duplicate's data fills empty fields on the primary but never overwrites.
	dupInput := EventInputFromEvent(duplicate)
	enrichParams, enriched := AutoMergeFields(primary, dupInput, 0, 0)
	if enriched {
		_, err = txRepo.UpdateEvent(ctx, params.PrimaryULID, enrichParams)
		if err != nil {
			return fmt.Errorf("enrich primary event: %w", err)
		}
		s.logger.Info().
			Str("primary_ulid", params.PrimaryULID).
			Str("duplicate_ulid", params.DuplicateULID).
			Msg("enriched primary event with duplicate data during merge")
	}

	// Merge duplicate into primary (soft delete + set merged_into_id)
	err = txRepo.MergeEvents(ctx, params.DuplicateULID, params.PrimaryULID)
	if err != nil {
		return fmt.Errorf("merge events: %w", err)
	}

	// Generate tombstone for the duplicate event.
	//
	// Note the intentional granularity difference: the event row's deletion_reason is
	// 'merged' (set by MergeEventIntoDuplicate), while this tombstone records the more
	// descriptive 'duplicate_merged' so downstream consumers can distinguish it from a
	// place/organization merge. The two fields deliberately differ.
	primaryURI, err := s.eventURI(params.PrimaryULID)
	if err != nil {
		return fmt.Errorf("canonical URI for primary event: %w", err)
	}
	duplicateURI, err := s.eventURI(duplicate.ULID)
	if err != nil {
		return fmt.Errorf("canonical URI for duplicate event: %w", err)
	}
	tombstonePayload, err := buildTombstonePayload(duplicateURI, duplicate.Name, &primaryURI, "duplicate_merged")
	if err != nil {
		return fmt.Errorf("build tombstone: %w", err)
	}

	tombstoneParams := TombstoneCreateParams{
		EventID:      duplicate.ID,
		EventURI:     duplicateURI,
		DeletedAt:    time.Now(),
		Reason:       "duplicate_merged",
		SupersededBy: &primaryURI,
		Payload:      tombstonePayload,
	}

	err = txRepo.CreateTombstone(ctx, tombstoneParams)
	if err != nil {
		return fmt.Errorf("create tombstone: %w", err)
	}

	return nil
}

// lockLiveReviewedEvent serializes a review decision with direct event changes.
func lockLiveReviewedEvent(ctx context.Context, repo Repository, review *ReviewQueueEntry, eventULID string) (*Event, error) {
	if err := repo.LockEventForUpdate(ctx, review.EventID); err != nil {
		return nil, fmt.Errorf("lock reviewed event: %w", err)
	}
	event, err := repo.GetByULID(ctx, eventULID)
	if err != nil {
		return nil, fmt.Errorf("get reviewed event: %w", err)
	}
	if event.LifecycleState == "deleted" {
		return nil, fmt.Errorf("reviewed event %s: %w", eventULID, ErrEventDeleted)
	}
	return event, nil
}

// ApproveEventWithReview atomically publishes an event AND marks its review queue entry
// as approved in a single database transaction. This prevents inconsistency where the
// event is published but the review stays pending.
//
// Lock ordering: review row is locked first, then the event row is read/written.
// This matches the ordering used by all other review-based admin methods and
// prevents deadlocks when concurrent admin actions touch the same review/event set.
func (s *AdminService) ApproveEventWithReview(ctx context.Context, eventULID string, reviewID int, reviewedBy string, notes *string) (*ReviewQueueEntry, error) {
	if eventULID == "" {
		return nil, ErrInvalidUpdateParams
	}

	// Begin transaction
	txRepo, txCommitter, err := s.repo.BeginTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}

	// Ensure rollback on error (no-op after commit)
	defer func() {
		_ = txCommitter.Rollback(ctx)
	}()

	// Lock the review row FIRST so that concurrent requests on the same review
	// are serialised here.  The second request will block, then re-read the
	// already-processed status and return ErrConflict.
	review, err := txRepo.LockReviewQueueEntryForUpdate(ctx, reviewID)
	if err != nil {
		return nil, fmt.Errorf("lock review entry: %w", err)
	}
	if review.Status != "pending" {
		return nil, fmt.Errorf("review entry %d has already been %s: %w", reviewID, review.Status, ErrConflict)
	}

	// If the review entry references a companion event via duplicate_of_event_id
	// (i.e. this review has a near-dup warning pointing to another event), look up
	// and lock the companion event's pending review entry BEFORE locking any event
	// rows.  Lock ordering: review → companion review → event (consistent across all
	// admin methods to prevent deadlocks).
	//
	// When this review is for event A (potential_duplicate warning) and has
	// duplicate_of_event_id = B, event B may have a near_duplicate_of_new_event
	// companion review pointing back to A.  Approving A must dismiss that companion
	// entry so it doesn't remain orphaned in the queue.
	var lockedCompanion *ReviewQueueEntry
	if review.DuplicateOfEventULID != nil && *review.DuplicateOfEventULID != "" {
		companionULID := *review.DuplicateOfEventULID
		companionReview, compErr := txRepo.GetPendingReviewByEventUlidAndDuplicateUlid(ctx, companionULID, eventULID)
		if compErr != nil && !errors.Is(compErr, ErrNotFound) {
			return nil, fmt.Errorf("lookup companion review for %s: %w", companionULID, compErr)
		}
		if companionReview != nil {
			lc, lockErr := txRepo.LockReviewQueueEntryForUpdate(ctx, companionReview.ID)
			if lockErr != nil {
				if !errors.Is(lockErr, ErrNotFound) {
					return nil, fmt.Errorf("lock companion review id=%d: %w", companionReview.ID, lockErr)
				}
				// Companion was concurrently deleted — treat as if there is no companion.
			} else {
				lockedCompanion = lc
			}
		}
	}

	// Publish the event within the transaction
	existing, err := lockLiveReviewedEvent(ctx, txRepo, review, eventULID)
	if err != nil {
		return nil, err
	}

	if existing.LifecycleState != "published" {
		published := "published"
		_, err = txRepo.UpdateEvent(ctx, eventULID, UpdateEventParams{
			LifecycleState: &published,
		})
		if err != nil {
			return nil, fmt.Errorf("publish event: %w", err)
		}
	}

	// Mark review as approved within the same transaction
	reviewEntry, err := txRepo.ApproveReview(ctx, reviewID, reviewedBy, notes)
	if err != nil {
		return nil, fmt.Errorf("approve review: %w", err)
	}

	// Dismiss the companion review entry (if found and still pending).
	// The companion holds a near_duplicate_of_new_event warning pointing at the
	// event we just approved.  Since the event is now published, the warning is
	// resolved — strip it and dismiss the companion if no other warnings remain.
	if lockedCompanion != nil && lockedCompanion.Status == "pending" {
		if _, dismissErr := s.approveStripCompanionDupWarning(ctx, txRepo, lockedCompanion, eventULID, reviewedBy); dismissErr != nil {
			if errors.Is(dismissErr, ErrNotFound) || errors.Is(dismissErr, ErrConflict) {
				// Race: companion was already processed by a concurrent request.
				_ = dismissErr
			} else {
				return nil, fmt.Errorf("dismiss companion review id=%d: %w", lockedCompanion.ID, dismissErr)
			}
		}
	}

	// Commit transaction — all operations succeed or none do
	err = txCommitter.Commit(ctx)
	if err != nil {
		return nil, fmt.Errorf("commit transaction: %w", err)
	}

	return reviewEntry, nil
}

// approveStripCompanionDupWarning atomically removes all companion warning entries
// that reference approvedEventULID from the companion review entry. Uses a single
// SQL UPDATE with JSONB manipulation — no Go-level read-modify-write.
//
// If the resulting warnings array is empty, the companion review is approved and
// the companion event is published. Otherwise, the query already compacted the
// warnings and cleared duplicate_of_event_id, so the caller has nothing more to do.
//
// Must be called inside an active transaction. The companion review row must
// already be locked via LockReviewQueueEntryForUpdate.
func (s *AdminService) approveStripCompanionDupWarning(
	ctx context.Context,
	txRepo Repository,
	companion *ReviewQueueEntry,
	approvedEventULID string,
	reviewedBy string,
) (*ReviewQueueEntry, error) {
	warningsEmpty, err := txRepo.DismissAllCompanionWarnings(ctx, companion.ID, approvedEventULID)
	if err != nil {
		return nil, fmt.Errorf("dismiss companion warnings for review %d event %s: %w", companion.ID, approvedEventULID, err)
	}

	if warningsEmpty {
		entry, dismissErr := txRepo.ApproveReview(ctx, companion.ID, reviewedBy, nil)
		if dismissErr != nil {
			return nil, dismissErr
		}
		published := "published"
		if _, updateErr := txRepo.UpdateEvent(ctx, companion.EventULID, UpdateEventParams{
			LifecycleState: &published,
		}); updateErr != nil {
			return nil, fmt.Errorf("restore companion event %s to published: %w", companion.EventULID, updateErr)
		}
		return entry, nil
	}

	// Warnings remain — the atomic query already handled pruning the JSONB
	// warnings array and clearing duplicate_of_event_id.
	return nil, nil
}

// RejectEventWithReview atomically soft-deletes an event with a tombstone AND marks its
// review queue entry as rejected in a single database transaction. This prevents inconsistency
// where the event is deleted but the review stays pending.
//
// Lock ordering: review row is locked first, then the event row is read/written.
// This matches the ordering used by all other review-based admin methods and
// prevents deadlocks when concurrent admin actions touch the same review/event set.
func (s *AdminService) RejectEventWithReview(ctx context.Context, eventULID string, reviewID int, reviewedBy string, reason string) (*ReviewQueueEntry, error) {
	if eventULID == "" || reason == "" {
		return nil, ErrInvalidUpdateParams
	}

	// Begin transaction
	txRepo, txCommitter, err := s.repo.BeginTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}

	// Ensure rollback on error (no-op after commit)
	defer func() {
		_ = txCommitter.Rollback(ctx)
	}()

	// Lock the review row FIRST so that concurrent requests on the same review
	// are serialised here.  The second request will block, then re-read the
	// already-processed status and return ErrConflict.
	review, err := txRepo.LockReviewQueueEntryForUpdate(ctx, reviewID)
	if err != nil {
		return nil, fmt.Errorf("lock review entry: %w", err)
	}
	if review.Status != "pending" {
		return nil, fmt.Errorf("review entry %d has already been %s: %w", reviewID, review.Status, ErrConflict)
	}

	if err := review.CheckRejectAllowed(); err != nil {
		return nil, err
	}

	// Lock the event and get its data for tombstone generation.
	event, err := lockLiveReviewedEvent(ctx, txRepo, review, eventULID)
	if err != nil {
		return nil, err
	}

	// Soft delete the event
	err = txRepo.SoftDeleteEvent(ctx, eventULID, reason)
	if err != nil {
		return nil, fmt.Errorf("soft delete event: %w", err)
	}

	// Generate tombstone
	eventURI, err := s.eventURI(event.ULID)
	if err != nil {
		return nil, fmt.Errorf("canonical URI for event: %w", err)
	}
	tombstonePayload, err := buildTombstonePayload(eventURI, event.Name, nil, reason)
	if err != nil {
		return nil, fmt.Errorf("build tombstone: %w", err)
	}

	tombstoneParams := TombstoneCreateParams{
		EventID:      event.ID,
		EventURI:     eventURI,
		DeletedAt:    time.Now(),
		Reason:       reason,
		SupersededBy: nil,
		Payload:      tombstonePayload,
	}

	err = txRepo.CreateTombstone(ctx, tombstoneParams)
	if err != nil {
		return nil, fmt.Errorf("create tombstone: %w", err)
	}

	// Mark review as rejected within the same transaction
	reviewEntry, err := txRepo.RejectReview(ctx, reviewID, reviewedBy, reason)
	if err != nil {
		return nil, fmt.Errorf("reject review: %w", err)
	}

	// Commit transaction — all operations succeed or none do
	err = txCommitter.Commit(ctx)
	if err != nil {
		return nil, fmt.Errorf("commit transaction: %w", err)
	}

	return reviewEntry, nil
}

// FixAndApproveEventWithReview atomically fixes occurrence dates, publishes the event,
// AND marks the review queue entry as approved in a single database transaction.
//
// Lock ordering: review row is locked first, then the event row is read/written.
// This matches the ordering used by all other review-based admin methods and
// prevents deadlocks when concurrent admin actions touch the same review/event set.
func (s *AdminService) FixAndApproveEventWithReview(ctx context.Context, eventULID string, reviewID int, reviewedBy string, notes *string, startDate *time.Time, endDate *time.Time) (*ReviewQueueEntry, error) {
	if eventULID == "" {
		return nil, ErrInvalidUpdateParams
	}

	// Begin transaction
	txRepo, txCommitter, err := s.repo.BeginTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}

	// Ensure rollback on error (no-op after commit)
	defer func() {
		_ = txCommitter.Rollback(ctx)
	}()

	// Lock the review row FIRST so that concurrent requests on the same review
	// are serialised here.  The second request will block, then re-read the
	// already-processed status and return ErrConflict.
	review, err := txRepo.LockReviewQueueEntryForUpdate(ctx, reviewID)
	if err != nil {
		return nil, fmt.Errorf("lock review entry: %w", err)
	}
	if review.Status != "pending" {
		return nil, fmt.Errorf("review entry %d has already been %s: %w", reviewID, review.Status, ErrConflict)
	}

	// Get the event and its occurrences
	existing, err := txRepo.GetByULID(ctx, eventULID)
	if err != nil {
		return nil, fmt.Errorf("get event: %w", err)
	}

	// Determine effective start and end times
	var effectiveStart time.Time
	var effectiveEnd *time.Time

	if len(existing.Occurrences) == 0 {
		// Event was ingested with reversed dates — occurrence was intentionally
		// skipped during ingest (ingest.go:713-715). Create one now with corrected dates.
		// Both start and end dates MUST be provided when creating from scratch.
		if startDate == nil || endDate == nil {
			return nil, fmt.Errorf("both startDate and endDate are required to fix events without occurrences")
		}

		// Validate corrected dates. For a date-only row, compare the civil dates
		// the values carry, not their instants: an end at midnight in a
		// positive-offset zone is technically before a date-only start at
		// midnight UTC, yet it is the same civil date.
		if occurrenceEndBeforeStart(*startDate, *endDate, review.EventAllDay) {
			return nil, FilterError{Field: "endDate", Message: "end date cannot be before start date"}
		}

		effectiveStart = *startDate
		effectiveEnd = endDate

		// All-day invariant (see NormalizeOccurrenceAllDay): the marker and the
		// instant are written together. The row is created in the service
		// default zone, so that is the zone it is anchored in.
		createStart, createEnd, err := NormalizeOccurrenceAllDay(ctx, txRepo, effectiveStart, effectiveEnd, review.EventAllDay, occurrenceZoneName("", "", s.defaultTZ))
		if err != nil {
			return nil, fmt.Errorf("normalize all-day occurrence dates: %w", err)
		}

		// Create the missing occurrence using event metadata (venue, timezone, etc.)
		occurrence := OccurrenceCreateParams{
			EventID:   existing.ID,
			StartTime: createStart,
			EndTime:   createEnd,
			Timezone:  s.defaultTZ,
			IsAllDay:  review.EventAllDay,
			VenueID:   existing.PrimaryVenueID,
		}
		if existing.VirtualLocationDisclosure == VirtualLocationDisclosureRegistrationRequired {
			var payload struct {
				Offers OfferInput `json:"offers"`
			}
			if err := json.Unmarshal(review.NormalizedPayload, &payload); err != nil {
				return nil, fmt.Errorf("decode registration offer for occurrence repair: %w", err)
			}
			registration := strings.TrimSpace(payload.Offers.URL)
			if err := validateRegistrationURL("offers.url", registration, s.validationConfig.AllowTestDomains); err != nil {
				return nil, err
			}

			occurrence.VirtualLocationWithheld = true
			occurrence.TicketURL = &registration
			occurrence.PriceCurrency = payload.Offers.PriceCurrency
			if price, err := parsePrice(payload.Offers.Price); err == nil && price != nil {
				occurrence.PriceMin = price
				occurrence.PriceMax = price
			}
		}
		if err := txRepo.CreateOccurrence(ctx, occurrence); err != nil {
			return nil, fmt.Errorf("create missing occurrence: %w", err)
		}
	} else {
		// Existing occurrences. A correction addresses the EVENT's own dates,
		// which mirror occurrences[0] (see the event-level startDate/endDate in
		// docs/api/openapi.yaml), so only that row may move.
		first := existing.Occurrences[0]
		allDay := first.IsAllDay

		// Determine effective start and end for the corrected row. When the
		// request does not supply an edge, a date-only row takes the civil date
		// the DATABASE derived (LocalDate/LocalEndDate) — never a date re-derived
		// from the instant with the host's tzdata. A timed row keeps its stored
		// instant verbatim.
		if startDate != nil {
			effectiveStart = *startDate
		} else if allDay {
			effectiveStart = occurrenceCivilDate(first.LocalDate, first.StartTime)
		} else {
			effectiveStart = first.StartTime
		}

		if endDate != nil {
			effectiveEnd = endDate
		} else if first.EndTime != nil {
			if allDay {
				effectiveEnd = occurrenceCivilDatePtr(first.LocalEndDate, *first.EndTime)
			} else {
				value := *first.EndTime
				effectiveEnd = &value
			}
		}

		// Validate: end must not be before start.
		if effectiveEnd != nil && occurrenceEndBeforeStart(effectiveStart, *effectiveEnd, allDay) {
			return nil, FilterError{Field: "endDate", Message: "end date cannot be before start date"}
		}

		// All-day invariant (see NormalizeOccurrenceAllDay): the marker and the
		// instant are normalised together on whichever row is written.
		zone := occurrenceZoneName("", first.Timezone, s.defaultTZ)

		switch {
		case startDate == nil && endDate == nil:
			// Nothing was asked for: approve and publish only. The previous
			// behaviour rewrote EVERY occurrence row to occurrences[0]'s
			// start/end plus the event-level all-day flag, collapsing a
			// multi-date series into N identical rows and re-stamping timed
			// rows as date-only. Approving a review entry is not a request to
			// rewrite occurrence rows.
		case len(existing.Occurrences) == 1:
			// Single-occurrence event: the event's own dates ARE this row's
			// dates, so the whole-event update is exact. The marker comes from
			// this row's own is_all_day, never OR'd with the event-level flag:
			// a stale event-level marker (inferred from a bare listing date)
			// must not re-mark a genuinely timed row as date-only. For a
			// date-only event the row itself already carries is_all_day, so the
			// marker still survives the review path on its own.
			normalizedStart, normalizedEnd, err := NormalizeOccurrenceAllDay(ctx, txRepo, effectiveStart, effectiveEnd, allDay, zone)
			if err != nil {
				return nil, fmt.Errorf("normalize all-day occurrence dates: %w", err)
			}
			err = txRepo.UpdateOccurrenceDates(ctx, eventULID, normalizedStart, normalizedEnd, allDay)
			if err != nil {
				return nil, fmt.Errorf("fix occurrence dates: %w", err)
			}
		default:
			// Multi-occurrence series: one date correction cannot address N
			// rows. Correct only the row the event's own dates mirror and leave
			// every sibling row exactly as it was. The marker comes from that
			// row, never from the event-level flag: an event-level marker
			// inferred from a bare listing date (occurrences[0]) must not turn a
			// genuinely timed occurrence into a date-only one.
			normalizedStart, normalizedEnd, err := NormalizeOccurrenceAllDay(ctx, txRepo, effectiveStart, effectiveEnd, allDay, zone)
			if err != nil {
				return nil, fmt.Errorf("normalize all-day occurrence dates: %w", err)
			}
			err = txRepo.UpdateOccurrenceDatesByOccurrenceID(ctx, eventULID, first.ID, normalizedStart, normalizedEnd, allDay)
			if err != nil {
				return nil, fmt.Errorf("fix occurrence dates: %w", err)
			}
		}
	}

	// Publish the event within the transaction
	if existing.LifecycleState != "published" {
		published := "published"
		_, err = txRepo.UpdateEvent(ctx, eventULID, UpdateEventParams{
			LifecycleState: &published,
		})
		if err != nil {
			return nil, fmt.Errorf("publish event: %w", err)
		}
	}

	// Mark review as approved within the same transaction
	reviewEntry, err := txRepo.ApproveReview(ctx, reviewID, reviewedBy, notes)
	if err != nil {
		return nil, fmt.Errorf("approve review: %w", err)
	}

	// Commit transaction — all operations succeed or none do
	err = txCommitter.Commit(ctx)
	if err != nil {
		return nil, fmt.Errorf("commit transaction: %w", err)
	}

	return reviewEntry, nil
}

// Consolidate atomically consolidates multiple events into one canonical event while
// retiring the others. The canonical event is either an existing event (promoted via
// EventULID) or a newly created event (supplied via Event). All events in the Retire
// list are soft-deleted with tombstones pointing to the canonical event, and any
// pending review queue entries for retired events are dismissed.
//
// Returns ConsolidateResult with the canonical event and summary of side effects.
func (s *AdminService) Consolidate(ctx context.Context, params ConsolidateParams) (*ConsolidateResult, error) {
	// Step 1: Validate params.
	if params.Event == nil && params.EventULID == "" {
		return nil, ErrConsolidateNoEventField
	}
	if len(params.Retire) == 0 {
		return nil, ErrConsolidateNoRetire
	}
	// Check canonical ULID not in retire list (only applicable for promote path).
	if params.EventULID != "" {
		for _, r := range params.Retire {
			if r == params.EventULID {
				return nil, ErrConsolidateCanonicalInRetire
			}
		}
	}

	// Step 2: Begin transaction.
	txRepo, txCommitter, err := s.repo.BeginTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = txCommitter.Rollback(ctx) }()

	// Step 3: Resolve and lock the existing events before any writes.
	retiredEvents, canonicalEvent, locked, err := s.consolidateLockEvents(ctx, txRepo, params)
	if err != nil {
		return nil, err
	}

	// Step 4: Patch an existing canonical or create a new one.
	var warnings []ValidationWarning
	createPathExactDuplicate := false
	var createSuppressedWarnings map[string]struct{}

	if canonicalEvent != nil {
		// Apply field patch atomically inside the transaction (promote path only).
		// When Event is supplied alongside EventULID, its patchable fields are mapped
		// to UpdateEventParams and applied before retiring events — ensuring the dedup
		// check and review queue payload both reflect the post-patch state, and the
		// patch is rolled back automatically if the overall consolidation fails.
		if params.Event != nil {
			patch := eventInputToUpdateParams(params.Event)
			if err := s.validateUpdateParams(patch); err != nil {
				return nil, fmt.Errorf("validate event patch: %w", err)
			}
			_, err := txRepo.UpdateEvent(ctx, canonicalEvent.ULID, patch)
			if err != nil {
				return nil, fmt.Errorf("apply event patch to canonical event %s: %w", canonicalEvent.ULID, err)
			}
			canonicalEvent, err = txRepo.GetByULID(ctx, canonicalEvent.ULID)
			if err != nil {
				return nil, fmt.Errorf("re-fetch canonical after patch: %w", err)
			}
		}

		if canonicalEvent.PrimaryVenueID != nil && len(canonicalEvent.Occurrences) > 0 {
			dedupWarnings, _, _, dedupErr := s.ingestService.runDedupWarningChecks(
				ctx, txRepo,
				canonicalEvent.Name,
				*canonicalEvent.PrimaryVenueID,
				localOccurrenceStart(canonicalEvent.Occurrences[0], s.defaultTZ),
				canonicalEvent.ULID,
				params.Retire,
				s.ingestService.dedupConfig.NearDuplicateThreshold, canonicalEvent.Synthetic, true,
			)
			if dedupErr != nil {
				s.logger.Warn().Err(dedupErr).
					Str("canonical_ulid", canonicalEvent.ULID).
					Msg("Consolidate: dedup warning checks failed, continuing")
			} else if len(dedupWarnings) > 0 {
				warnings = append(warnings, dedupWarnings...)
			}
		}
	} else {
		// Create path: delegate to the shared ingest pipeline.
		// SkipDedupAutoMerge=true: warn instead of auto-merging (admin has explicitly
		// chosen to create a new canonical event).
		// ExcludeFromNearDup=params.Retire: don't flag the events we are retiring as
		// near-duplicates of the new canonical.
		// TxRepo=txRepo: participate in the caller's transaction so that event
		// creation and retirement are atomic.
		coreResult, coreErr := s.ingestService.createEventCore(ctx, *params.Event, CreateEventCoreOptions{
			SkipDedupAutoMerge:   true,
			DeferSeriesCompanion: true,
			ExcludeFromNearDup:   params.Retire,
			TxRepo:               txRepo,
		})
		if coreErr != nil {
			return nil, fmt.Errorf("create canonical event: %w", coreErr)
		}
		canonicalEvent, err = txRepo.GetByULID(ctx, coreResult.Event.ULID)
		if err != nil {
			return nil, fmt.Errorf("load created canonical: %w", err)
		}
		warnings = append(warnings, coreResult.Warnings...)
		createSuppressedWarnings = suppressedWarningSet(params.Event.SuppressReviewWarnings)
		// The current provenance policy controls cross-week suppression for
		// consolidation, independently of other payload suppression options.
		delete(createSuppressedWarnings, "cross_week_series_companion")
		if coreResult.IsDuplicate {
			createPathExactDuplicate = true
		}
	}

	// Steps 5–6: Retire events — soft-delete + tombstone, then dismiss pending reviews.
	retiredULIDs, dismissedIDs, err := s.consolidateRetireEvents(ctx, txRepo, retiredEvents, canonicalEvent, params.Retire, params.TransferOccurrences)
	if err != nil {
		return nil, err
	}

	if params.TransferOccurrences {
		canonicalEvent, err = txRepo.GetByULID(ctx, canonicalEvent.ULID)
		if err != nil {
			return nil, fmt.Errorf("load canonical after transfer: %w", err)
		}
	}

	// Step 6c: Re-check cross-week series companions against the post-retirement
	// state and update the surviving companion's review entry. This mirrors ingest's
	// series cross-linking so that after consolidating same-day duplicates, the two
	// surviving week-level canonicals point at each other rather than stale retired
	// events.
	seriesCompanion, err := s.consolidateSyncSeriesCompanion(ctx, txRepo, canonicalEvent, params.Retire, locked)
	if err != nil {
		return nil, err
	}

	// Step 6c.5: Update third-party review entries whose cross_week_series_companion
	// warnings reference now-retired events, pointing them to the surviving canonical.
	if err := s.consolidateUpdateThirdPartyCompanionWarnings(ctx, txRepo, canonicalEvent, params.Retire, locked); err != nil {
		return nil, err
	}

	// Step 6b: Strip stale dup warnings from the canonical's existing review entry,
	// then replace any stale cross-week warning with the surviving companion found
	// above.
	reviewCompanion := seriesCompanion
	if seriesCompanion != nil {
		suppressed, known := locked.suppressed[canonicalEvent.ULID]
		if !known {
			suppressed, err = s.consolidateSuppressedCrossWeek(ctx, txRepo, canonicalEvent)
			if err != nil {
				return nil, err
			}
		} else if suppressed {
			s.logConsolidationSuppression(canonicalEvent)
		}
		if suppressed {
			reviewCompanion = nil
		}
	}
	dismissedIDs, err = s.consolidateStripRetiredDupWarnings(ctx, txRepo, canonicalEvent, params.Retire, reviewCompanion, dismissedIDs)
	if err != nil {
		return nil, err
	}

	warnings = replaceCrossWeekSeriesCompanionWarning(warnings, seriesCompanion)
	reviewWarnings := replaceCrossWeekSeriesCompanionWarning(warnings, reviewCompanion)
	needsReview := warningsRequireReview(reviewWarnings, createSuppressedWarnings)
	isDuplicate := createPathExactDuplicate || hasDuplicateWarning(warnings)

	// Step 7: If needs review, set lifecycle to pending_review and update review entry.
	// Also refresh the review queue payload when a patch was applied on the promote
	// path — even if needsReview is false the existing entry may have a stale payload.
	if needsReview {
		if err := s.consolidateResolvePending(ctx, txRepo, canonicalEvent, reviewWarnings); err != nil {
			return nil, err
		}
	} else if params.Event != nil && params.EventULID != "" {
		// Patch applied but no new warnings: refresh the existing review queue entry's
		// payload so it reflects the post-patch canonical state.
		if err := s.consolidateRefreshReviewPayload(ctx, txRepo, canonicalEvent); err != nil {
			return nil, err
		}
	}

	// Step 8: Recompute lifecycle — if the canonical was already pending_review
	// before consolidation, check whether any pre-existing pending reviews remain
	// after the consolidation work above. If none remain, publish.
	if err := s.recomputeLifecycleAfterReview(ctx, txRepo, canonicalEvent.ULID, canonicalEvent); err != nil {
		return nil, err
	}

	// Step 9: Commit transaction.
	if err := txCommitter.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit transaction: %w", err)
	}

	return &ConsolidateResult{
		Event:                  canonicalEvent,
		LifecycleState:         canonicalEvent.LifecycleState,
		IsDuplicate:            isDuplicate,
		IsMerged:               false,
		NeedsReview:            needsReview,
		Warnings:               warnings,
		Retired:                retiredULIDs,
		ReviewEntriesDismissed: dismissedIDs,
	}, nil
}

type consolidationLockSet struct {
	events     map[string]*Event
	suppressed map[string]bool
}

// consolidateLockEvents resolves the write set and returns the event snapshots read
// under lock. Keep the retire result in ULID order for callers.
func (s *AdminService) consolidateLockEvents(
	ctx context.Context, repo Repository, params ConsolidateParams,
) ([]*Event, *Event, *consolidationLockSet, error) {
	retireULIDs := slices.Clone(params.Retire)
	slices.Sort(retireULIDs)
	targets := make(map[string]*Event, len(retireULIDs)+2)
	retireSet := make(map[string]bool, len(retireULIDs))
	for _, ulid := range retireULIDs {
		event, err := repo.GetByULID(ctx, ulid)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("get retire target %s: %w", ulid, err)
		}
		if event.LifecycleState == "deleted" {
			return nil, nil, nil, fmt.Errorf("retire target %s is already deleted: %w", ulid, ErrConsolidateRetiredAlreadyDeleted)
		}
		retireSet[ulid] = true
		targets[ulid] = event
	}

	var projected *Event
	if params.EventULID != "" {
		canonical, err := repo.GetByULID(ctx, params.EventULID)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("get canonical event %s: %w", params.EventULID, err)
		}
		if canonical.LifecycleState == "deleted" {
			return nil, nil, nil, fmt.Errorf("canonical event %s is deleted: %w", params.EventULID, ErrEventDeleted)
		}
		targets[params.EventULID] = canonical
		copy := *canonical
		projected = &copy
		if params.Event != nil && params.Event.Name != "" {
			projected.Name = params.Event.Name
		}
	} else {
		var err error
		projected, err = s.consolidateProjectCreate(ctx, repo, *params.Event)
		if err != nil {
			return nil, nil, nil, err
		}
	}

	if params.TransferOccurrences {
		projected.Occurrences = slices.Clone(projected.Occurrences)
		for _, ulid := range retireULIDs {
			projected.Occurrences = append(projected.Occurrences, targets[ulid].Occurrences...)
		}
		slices.SortFunc(projected.Occurrences, func(a, b Occurrence) int { return a.StartTime.Compare(b.StartTime) })
	}

	companion := s.consolidateFindSeriesCompanion(ctx, repo, projected, retireULIDs)
	if companion != nil {
		event, err := repo.GetByULID(ctx, companion.ULID)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("get series companion %s: %w", companion.ULID, err)
		}
		targets[companion.ULID] = event
	}

	// Include owners whose reviews may be redirected using the projected
	// canonical's occurrences. Their reviews serialize on their existing event.
	if len(projected.Occurrences) > 0 {
		reviews, err := repo.FindCrossWeekCompanionTargets(ctx, params.Retire)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("find cross-week companion targets: %w", err)
		}
		for _, review := range reviews {
			if _, exists := targets[review.EventULID]; exists {
				continue
			}
			event, err := repo.GetByULID(ctx, review.EventULID)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("get review owner %s: %w", review.EventULID, err)
			}
			targets[review.EventULID] = event
		}
	}

	// A new canonical's row is private to this transaction.

	ordered := slices.Collect(maps.Values(targets))
	slices.SortFunc(ordered, func(a, b *Event) int { return strings.Compare(a.ID, b.ID) })

	// Anchor at the lowest events.id and acquire every existing event lock in
	// ascending UUID order. Consolidations that share events or their review
	// rows wait in the same order, so they cannot form a lock cycle.
	for _, event := range ordered {
		if err := repo.LockEventForUpdate(ctx, event.ID); err != nil {
			return nil, nil, nil, fmt.Errorf("lock consolidation event %s: %w", event.ULID, err)
		}
		current, err := repo.GetByULID(ctx, event.ULID)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("re-read consolidation event %s after lock: %w", event.ULID, err)
		}
		if current.LifecycleState == "deleted" {
			switch {
			case retireSet[event.ULID]:
				return nil, nil, nil, fmt.Errorf("retire target %s was deleted concurrently: %w", event.ULID, ErrRetryable)
			case event.ULID == params.EventULID:
				return nil, nil, nil, fmt.Errorf("canonical event %s was deleted concurrently: %w", event.ULID, ErrEventDeleted)
			}
		}
		targets[event.ULID] = current
	}

	retired := make([]*Event, 0, len(retireULIDs))
	for _, ulid := range retireULIDs {
		retired = append(retired, targets[ulid])
	}
	// Read policy once per locked owner before any writes. Retired events
	// receive no replacement reviews, but remain in the set for recheck guards.
	suppressed := make(map[string]bool, len(targets))
	for _, event := range ordered {
		if retireSet[event.ULID] {
			suppressed[event.ULID] = false
			continue
		}
		value, err := repo.EventSuppressesCrossWeekWarning(ctx, event.ID)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("read cross-week suppression for event %s: %w", event.ULID, err)
		}
		suppressed[event.ULID] = value
	}
	return retired, targets[params.EventULID], &consolidationLockSet{events: targets, suppressed: suppressed}, nil
}

// consolidateProjectCreate resolves the prospective name, venue and
// occurrences using read-only queries before any existing event is locked.
func (s *AdminService) consolidateProjectCreate(ctx context.Context, repo Repository, input EventInput) (*Event, error) {
	validation, err := s.ingestService.validateCreateInput(input)
	if err != nil {
		return nil, err
	}
	normalized := validation.Input
	projected := &Event{Name: normalized.Name, Synthetic: normalized.Synthetic}
	if normalized.Location != nil {
		location := *normalized.Location
		place, _, err := s.ingestService.resolvePrimaryEventPlace(ctx, repo, nil, location)
		if errors.Is(err, ErrNotFound) {
			err = nil
			if s.ingestService.dedupConfig.PlaceReviewThreshold > 0 {
				candidates, lookupErr := s.ingestService.findSimilarEventPlaces(ctx, repo, location, "")
				if lookupErr != nil {
					return nil, lookupErr
				}
				if len(candidates) > 0 && candidates[0].Similarity >= s.ingestService.dedupConfig.PlaceAutoMergeThreshold {
					place = &PlaceRecord{ID: candidates[0].ID}
				}
			}
		}
		if err != nil {
			return nil, fmt.Errorf("preflight canonical place: %w", err)
		}
		if place != nil {
			projected.PrimaryVenueID = &place.ID
		}
	}

	if len(normalized.Occurrences) > 0 {
		for _, occurrence := range normalized.Occurrences {
			timing, err := s.ingestService.createOccurrenceTiming(ctx, repo, normalized, &occurrence)
			if err != nil {
				return nil, err
			}
			if timing != nil {
				projected.Occurrences = append(projected.Occurrences, projectedOccurrence(timing, occurrence.StartDate))
			}
		}
	} else if normalized.StartDate != "" {
		timing, err := s.ingestService.createOccurrenceTiming(ctx, repo, normalized, nil)
		if err != nil {
			return nil, err
		}
		if timing != nil {
			projected.Occurrences = append(projected.Occurrences, projectedOccurrence(timing, normalized.StartDate))
		}
	}
	slices.SortFunc(projected.Occurrences, func(a, b Occurrence) int { return a.StartTime.Compare(b.StartTime) })
	return projected, nil
}

// projectedOccurrence retains the civil date and timezone needed by the
// preflight companion lookup before a row has been written.
func projectedOccurrence(timing *OccurrenceCreateParams, rawStart string) Occurrence {
	occurrence := Occurrence{StartTime: timing.StartTime, Timezone: timing.Timezone, IsAllDay: timing.IsAllDay}
	if timing.IsAllDay {
		// createOccurrenceTiming has already successfully parsed this date.
		occurrence.LocalDate, _ = parseAllDayCivilDate(rawStart)
	}
	return occurrence
}

// localOccurrenceStart is a civil date/time lookup value. For all-day rows
// prefer the database-derived date and literal local midnight.
func localOccurrenceStart(occurrence Occurrence, defaultTZ string) time.Time {
	if occurrence.IsAllDay && !occurrence.LocalDate.IsZero() {
		return civilDateUTC(occurrence.LocalDate)
	}
	return occurrence.StartTime.In(occurrenceZone("", occurrence.Timezone, defaultTZ))
}

// consolidateRetireEvents encapsulates steps 5 and 6 of the Consolidate algorithm:
// soft-delete each retired event with a tombstone pointing to the canonical event,
// then dismiss any pending review queue entries for those events.
// If transferOccurrences is true, each retired event's occurrences are copied to
// the canonical event before retirement. Exact slots already on the canonical
// are reused; other overlapping slots return ErrOccurrenceOverlap.
func (s *AdminService) consolidateRetireEvents(
	ctx context.Context,
	txRepo Repository,
	retiredEvents []*Event,
	canonicalEvent *Event,
	retireULIDs []string,
	transferOccurrences bool,
) (retiredULIDs []string, dismissedIDs []int, err error) {
	// Step 5: Retire events — soft-delete + tombstone.
	canonicalURI, err := s.eventURI(canonicalEvent.ULID)
	if err != nil {
		return nil, nil, fmt.Errorf("canonical URI for consolidation target: %w", err)
	}

	if transferOccurrences {
		if err := s.consolidateTransferOccurrences(ctx, txRepo, canonicalEvent, retiredEvents); err != nil {
			return nil, nil, err
		}
	}

	retiredULIDs = make([]string, 0, len(retiredEvents))
	for _, ev := range retiredEvents {
		if err := txRepo.SoftDeleteEvent(ctx, ev.ULID, "consolidated"); err != nil {
			return nil, nil, fmt.Errorf("soft-delete retired event %s: %w", ev.ULID, err)
		}
		// Clean up orphaned occurrence rows for the retired event unconditionally —
		// occurrence rows must not remain after the event is soft-deleted.
		if err := txRepo.DeleteOccurrencesByEventULID(ctx, ev.ULID); err != nil {
			return nil, nil, fmt.Errorf("delete source occurrences after transfer for %s: %w", ev.ULID, err)
		}
		retiredURI, err := s.eventURI(ev.ULID)
		if err != nil {
			return nil, nil, fmt.Errorf("canonical URI for retired event %s: %w", ev.ULID, err)
		}
		tombstonePayload, err := buildTombstonePayload(retiredURI, ev.Name, &canonicalURI, "consolidated")
		if err != nil {
			return nil, nil, fmt.Errorf("build tombstone for %s: %w", ev.ULID, err)
		}
		if err := txRepo.CreateTombstone(ctx, TombstoneCreateParams{
			EventID:      ev.ID,
			EventURI:     retiredURI,
			DeletedAt:    time.Now(),
			Reason:       "consolidated",
			SupersededBy: &canonicalURI,
			Payload:      tombstonePayload,
		}); err != nil {
			return nil, nil, fmt.Errorf("create tombstone for %s: %w", ev.ULID, err)
		}
		retiredULIDs = append(retiredULIDs, ev.ULID)
	}

	// Step 6: Dismiss pending reviews for retired events.
	dismissedIDs, err = txRepo.DismissPendingReviewsByEventULIDs(ctx, retireULIDs, ReviewedBySystem)
	if err != nil {
		return nil, nil, fmt.Errorf("dismiss pending reviews for retired events: %w", err)
	}

	return retiredULIDs, dismissedIDs, nil
}

// consolidateTransferOccurrences resolves all occurrence conflicts before any event is retired.
func (s *AdminService) consolidateTransferOccurrences(ctx context.Context, repo Repository, canonical *Event, retired []*Event) error {
	// The create path returns an event without its stored occurrence rows.
	if len(canonical.Occurrences) == 0 {
		var err error
		canonical, err = repo.GetByULID(ctx, canonical.ULID)
		if err != nil {
			return fmt.Errorf("load canonical occurrences for transfer: %w", err)
		}
	}

	slots := slices.Clone(canonical.Occurrences)
	for _, event := range retired {
		if event.VirtualLocationDisclosure != canonical.VirtualLocationDisclosure {
			return ValidationError{Field: "virtualLocationDisclosure", Message: "consolidated events must have matching virtual location disclosure"}
		}
		for _, occurrence := range event.Occurrences {
			if occurrence.Timezone == "" {
				occurrence.Timezone = s.defaultTZ
			}
			if occurrence.VenueID == nil {
				occurrence.VenueID = canonical.PrimaryVenueID
			}
			if slices.ContainsFunc(slots, func(existing Occurrence) bool {
				if existing.VenueID == nil {
					existing.VenueID = canonical.PrimaryVenueID
				}
				return occurrence.StartTime.Equal(existing.StartTime) &&
					sameInstant(occurrence.EndTime, existing.EndTime) &&
					occurrence.IsAllDay == existing.IsAllDay &&
					(!occurrence.IsAllDay || occurrence.Timezone == existing.Timezone) &&
					derefString(occurrence.VenueID) == derefString(existing.VenueID) &&
					derefString(occurrence.VirtualURL) == derefString(existing.VirtualURL)
			}) {
				continue
			}

			overlaps, err := repo.CheckOccurrenceOverlap(ctx, canonical.ID, occurrence.StartTime, occurrence.EndTime)
			if err != nil {
				return fmt.Errorf("check overlap for occurrence transfer: %w", err)
			}
			if overlaps {
				return fmt.Errorf("occurrence [%s] from retired event %s overlaps existing occurrence on canonical %s: %w",
					occurrence.StartTime.Format(time.RFC3339), event.ULID, canonical.ULID, ErrOccurrenceOverlap)
			}
			var ticketURL *string
			if occurrence.TicketURL != "" {
				ticketURL = &occurrence.TicketURL
			}
			if err := repo.CreateOccurrence(ctx, OccurrenceCreateParams{
				EventID:                 canonical.ID,
				VirtualLocationWithheld: occurrence.VirtualLocationWithheld,
				StartTime:               occurrence.StartTime,
				EndTime:                 occurrence.EndTime,
				Timezone:                occurrence.Timezone,
				IsAllDay:                occurrence.IsAllDay,
				DoorTime:                occurrence.DoorTime,
				VenueID:                 occurrence.VenueID,
				VirtualURL:              occurrence.VirtualURL,
				TicketURL:               ticketURL,
				PriceMin:                occurrence.PriceMin,
				PriceMax:                occurrence.PriceMax,
				PriceCurrency:           occurrence.PriceCurrency,
				Availability:            occurrence.Availability,
			}); err != nil {
				return fmt.Errorf("transfer occurrence from %s to canonical: %w", event.ULID, err)
			}
			slots = append(slots, occurrence)
		}
	}
	return nil
}

// consolidateUpdateThirdPartyCompanionWarnings is Step 6c.5 of the Consolidate
// algorithm. It finds all review entries (other than the canonical's own) whose
// cross_week_series_companion warnings reference now-retired events and updates
// them to point to the surviving canonical's details instead.
func (s *AdminService) consolidateUpdateThirdPartyCompanionWarnings(
	ctx context.Context,
	txRepo Repository,
	canonicalEvent *Event,
	retireULIDs []string,
	locked *consolidationLockSet,
) error {
	if len(retireULIDs) == 0 || len(canonicalEvent.Occurrences) == 0 {
		return nil
	}

	targets, err := txRepo.FindCrossWeekCompanionTargets(ctx, retireULIDs)
	if err != nil {
		return fmt.Errorf("find cross-week companion targets: %w", err)
	}

	if len(targets) == 0 {
		return nil
	}

	var earliest Occurrence
	for _, occ := range canonicalEvent.Occurrences {
		if !occ.StartTime.IsZero() && (earliest.StartTime.IsZero() || occ.StartTime.Before(earliest.StartTime)) {
			earliest = occ
		}
	}
	if earliest.StartTime.IsZero() {
		return fmt.Errorf("canonical event %s has no valid start times in occurrences", canonicalEvent.ULID)
	}
	startTime := localOccurrenceStart(earliest, s.defaultTZ)
	canonicalDate := startTime.Format("2006-01-02")
	canonicalTime := startTime.Format("15:04:05")
	canonicalVenueName := ""
	if canonicalEvent.PrimaryVenueName != nil {
		canonicalVenueName = *canonicalEvent.PrimaryVenueName
	}

	for _, target := range targets {
		if target.EventULID == canonicalEvent.ULID {
			continue
		}

		suppressed, ok := locked.suppressed[target.EventULID]
		if !ok {
			return fmt.Errorf("cross-week review owner %s appeared during consolidation: %w", target.EventULID, ErrRetryable)
		}
		if suppressed {
			s.logConsolidationSuppression(locked.events[target.EventULID])
			continue
		}

		entry, err := txRepo.GetReviewQueueEntry(ctx, target.ReviewID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				s.logger.Warn().
					Int("review_id", target.ReviewID).
					Str("event_ulid", target.EventULID).
					Msg("cross-week companion target review entry not found (concurrently dismissed?), skipping")
				continue
			}
			return fmt.Errorf("get review entry %d: %w", target.ReviewID, err)
		}

		var warnings []ValidationWarning
		if len(entry.Warnings) > 0 {
			if err := json.Unmarshal(entry.Warnings, &warnings); err != nil {
				return fmt.Errorf("parse warnings for review %d: %w", target.ReviewID, err)
			}
		}

		updated := false
		for i, w := range warnings {
			if w.Code != "cross_week_series_companion" {
				continue
			}
			companionULID, _ := w.Details["companion_ulid"].(string)
			if companionULID == "" {
				continue
			}
			for _, retired := range retireULIDs {
				if companionULID == retired {
					w.Details["companion_ulid"] = canonicalEvent.ULID
					w.Details["companion_name"] = canonicalEvent.Name
					w.Details["companion_date"] = canonicalDate
					w.Details["companion_time"] = canonicalTime
					w.Details["venue_name"] = canonicalVenueName
					w.Message = fmt.Sprintf("Event appears to be part of a recurring series with existing event %q at the same venue on %s", canonicalEvent.Name, canonicalDate)
					warnings[i] = w
					updated = true
					break
				}
			}
		}

		if !updated {
			continue
		}

		updatedJSON, err := json.Marshal(warnings)
		if err != nil {
			return fmt.Errorf("marshal updated warnings for review %d: %w", target.ReviewID, err)
		}
		if _, err := txRepo.UpdateReviewQueueEntry(ctx, target.ReviewID, ReviewQueueUpdateParams{
			Warnings: &updatedJSON,
		}); err != nil {
			return fmt.Errorf("update review queue entry %d: %w", target.ReviewID, err)
		}
	}

	return nil
}

// consolidateStripRetiredDupWarnings is Step 6b of the Consolidate algorithm.
// It removes stale near-dup and potential-duplicate warnings from the canonical
// event's pending review entry — warnings that point to events that have just
// been retired. If stripping leaves zero warnings, the entry is dismissed and
// the canonical is published.
//
// The dismissedIDs slice is extended and returned (canonical entry ID appended
// if fully dismissed).
func (s *AdminService) consolidateStripRetiredDupWarnings(
	ctx context.Context,
	txRepo Repository,
	canonicalEvent *Event,
	retireULIDs []string,
	replacementCompanion *CrossWeekCompanion,
	dismissedIDs []int,
) (updatedDismissedIDs []int, err error) {
	entry, err := txRepo.GetPendingReviewByEventUlid(ctx, canonicalEvent.ULID)
	if err != nil {
		return dismissedIDs, fmt.Errorf("look up canonical pending review: %w", err)
	}
	if entry == nil {
		return dismissedIDs, nil
	}

	warningsEmpty, err := txRepo.StripRetiredDupWarnings(ctx, entry.ID, retireULIDs)
	if err != nil {
		return dismissedIDs, fmt.Errorf("strip retired dup warnings for review %d: %w", entry.ID, err)
	}

	if replacementCompanion != nil {
		updatedEntry, err := txRepo.GetPendingReviewByEventUlid(ctx, canonicalEvent.ULID)
		if err != nil {
			return dismissedIDs, fmt.Errorf("re-read canonical review entry after SQL strip: %w", err)
		}
		var remainingWarnings []ValidationWarning
		if updatedEntry != nil && len(updatedEntry.Warnings) > 0 {
			if err := json.Unmarshal(updatedEntry.Warnings, &remainingWarnings); err != nil {
				return dismissedIDs, fmt.Errorf("parse updated warnings: %w", ErrMalformedWarnings)
			}
		}
		filtered := replaceCrossWeekSeriesCompanionWarning(remainingWarnings, replacementCompanion)
		updatedJSON, err := json.Marshal(filtered)
		if err != nil {
			return dismissedIDs, fmt.Errorf("marshal warnings after companion replacement: %w", err)
		}
		if _, err := txRepo.UpdateReviewQueueEntry(ctx, entry.ID, ReviewQueueUpdateParams{
			Warnings: &updatedJSON,
		}); err != nil {
			return dismissedIDs, fmt.Errorf("update review entry %d with companion replacement: %w", entry.ID, err)
		}
		return dismissedIDs, nil
	}

	if warningsEmpty {
		// All warnings stripped — dismiss the entry and publish the canonical.
		if _, dismissErr := txRepo.ApproveReview(ctx, entry.ID, ReviewedBySystem, nil); dismissErr != nil {
			return dismissedIDs, fmt.Errorf("dismiss canonical review entry %d after stripping dup warnings: %w", entry.ID, dismissErr)
		}
		dismissedIDs = append(dismissedIDs, entry.ID)

		published := "published"
		if _, updateErr := txRepo.UpdateEvent(ctx, canonicalEvent.ULID, UpdateEventParams{
			LifecycleState: &published,
		}); updateErr != nil {
			return dismissedIDs, fmt.Errorf("restore canonical event %s to published after stripping dup warnings: %w", canonicalEvent.ULID, updateErr)
		}
		canonicalEvent.LifecycleState = "published"
		return dismissedIDs, nil
	}

	return dismissedIDs, nil
}

// buildReviewPayload constructs a display payload map from the event's fields,
// suitable for use as OriginalPayload/NormalizedPayload in review queue entries.
func buildReviewPayload(event *Event) map[string]any {
	m := map[string]any{
		"name": event.Name,
	}
	if event.Synthetic {
		m["sel:synthetic"] = true
	}
	if event.Description != "" {
		m["description"] = event.Description
	}
	if event.PublicURL != "" {
		m["url"] = event.PublicURL
	}
	if len(event.Occurrences) > 0 {
		m["startDate"] = event.Occurrences[0].StartTime.Format(time.RFC3339)
		if event.Occurrences[0].EndTime != nil {
			m["endDate"] = event.Occurrences[0].EndTime.Format(time.RFC3339)
		}
	}
	if event.PrimaryVenueName != nil {
		m["location"] = map[string]any{"name": *event.PrimaryVenueName}
	}
	return m
}

// consolidateResolvePending encapsulates step 7 of the Consolidate algorithm:
// if the canonical event needs review, make sure a review queue entry carries the
// supplied warnings and, when the canonical is actually going to review, set its
// lifecycle to pending_review.
func (s *AdminService) consolidateResolvePending(
	ctx context.Context,
	txRepo Repository,
	canonical *Event,
	warnings []ValidationWarning,
) error {
	// Create review queue entry for canonical event.
	warningsJSON, err := json.Marshal(warnings)
	if err != nil {
		return fmt.Errorf("marshal consolidation warnings: %w", err)
	}

	// Build a display payload from the canonical event's fields so that
	// OriginalPayload and NormalizedPayload are never nil (NOT NULL columns).
	payloadMap := buildReviewPayload(canonical)
	payloadJSON, err := json.Marshal(payloadMap)
	if err != nil {
		return fmt.Errorf("marshal canonical payload for review queue: %w", err)
	}

	var eventStartTime time.Time
	if len(canonical.Occurrences) > 0 {
		eventStartTime = canonical.Occurrences[0].StartTime
	}

	// event_review_queue.event_id is UNIQUE and a canonical may already carry a
	// review row (pending or decided) from an earlier cycle. The atomic upsert
	// under the events row lock keeps the status of a decided row, refreshes the
	// snapshot, and flips the canonical to pending_review only when the row is
	// still pending — never hiding a live event behind a decided review and
	// never leaving a flip behind when the write fails.
	//
	// EventAllDay is refreshed alongside the payload so the review snapshot's
	// all-day marker does not go stale (mirrors the resubmission path in
	// create_event_core.go).
	warningMode := ReviewWarningReplace
	if slices.ContainsFunc(warnings, func(w ValidationWarning) bool { return w.Code == "cross_week_series_companion" }) {
		warningMode = ReviewWarningReplaceCode
	}
	result, err := txRepo.UpsertReviewRow(ctx, ReviewQueueUpsertParams{
		EventULID:         canonical.ULID,
		OriginalPayload:   payloadJSON,
		NormalizedPayload: payloadJSON,
		Warnings:          warningsJSON,
		EventStartTime:    eventStartTime,
		EventAllDay:       eventAllDayFromEvent(canonical),
		WarningMode:       warningMode,
		RefreshPayload:    true,
		Promotion:         ReviewPromotionPending,
	})
	if err != nil {
		return fmt.Errorf("upsert review queue entry for canonical event: %w", err)
	}
	if result.Promoted {
		canonical.LifecycleState = "pending_review"
	}
	return nil
}

// consolidateFindSeriesCompanion excludes rows being retired, so discovery uses
// the same candidates before and after retirement.
func (s *AdminService) consolidateFindSeriesCompanion(
	ctx context.Context, repo Repository, canonical *Event, retireULIDs []string,
) *CrossWeekCompanion {
	if canonical.PrimaryVenueID == nil || len(canonical.Occurrences) == 0 {
		return nil
	}
	companion, err := repo.FindSeriesCompanion(ctx, SeriesCompanionQuery{
		Synthetic:      canonical.Synthetic,
		NormalizedName: canonical.Name,
		VenueID:        *canonical.PrimaryVenueID,
		StartTime:      localOccurrenceStart(canonical.Occurrences[0], s.defaultTZ),
		ExcludeULID:    canonical.ULID,
		ExcludeULIDs:   retireULIDs,
	})
	if err != nil {
		s.logger.Warn().Err(err).
			Str("canonical_ulid", canonical.ULID).
			Msg("Consolidate: cross-week series check failed, continuing")
		return nil
	}
	if companion == nil || companion.ULID == canonical.ULID || slices.Contains(retireULIDs, companion.ULID) {
		return nil
	}
	return companion
}

// consolidateSyncSeriesCompanion re-runs discovery and writes only to a
// companion that was locked during preflight.
func (s *AdminService) consolidateSyncSeriesCompanion(
	ctx context.Context,
	txRepo Repository,
	canonical *Event,
	retireULIDs []string,
	locked *consolidationLockSet,
) (*CrossWeekCompanion, error) {
	companion := s.consolidateFindSeriesCompanion(ctx, txRepo, canonical, retireULIDs)
	if companion == nil {
		return nil, nil
	}
	companionEvent, ok := locked.events[companion.ULID]
	if !ok {
		return nil, fmt.Errorf("series companion %s appeared during consolidation: %w", companion.ULID, ErrRetryable)
	}

	if locked.suppressed[companion.ULID] {
		s.logConsolidationSuppression(companionEvent)
		return companion, nil
	}

	warning, err := crossWeekSeriesWarningForEvent(canonical, companion, s.defaultTZ)
	if err != nil {
		return nil, fmt.Errorf("build companion cross-week warning for canonical %s: %w", canonical.ULID, err)
	}
	warningJSON, err := json.Marshal([]ValidationWarning{warning})
	if err != nil {
		return nil, fmt.Errorf("marshal companion cross-week warning for canonical %s: %w", canonical.ULID, err)
	}

	// The companion may already have a review row (pending or decided). The
	// atomic upsert replaces any stale cross-week warning with this one, leaves
	// a decided row's status and the companion's lifecycle untouched, and only
	// flips a published companion to pending_review when it inserts a new row.
	// The events row lock inside UpsertReviewRow is the serialisation point, so
	// a concurrent writer cannot abort the whole consolidation with 23505.
	companionStart, companionEnd := parseEventTimesFromEvent(companionEvent)
	reconstructedPayload, err := reconstructPayloadFromEvent(companionEvent)
	if err != nil {
		return nil, fmt.Errorf("reconstruct payload for companion event %s: %w", companion.ULID, err)
	}
	if _, err := txRepo.UpsertReviewRow(ctx, ReviewQueueUpsertParams{
		EventULID:         companionEvent.ULID,
		OriginalPayload:   reconstructedPayload,
		NormalizedPayload: reconstructedPayload,
		EventStartTime:    companionStart,
		EventEndTime:      companionEnd,
		EventAllDay:       eventAllDayFromEvent(companionEvent),
		Warnings:          warningJSON,
		WarningMode:       ReviewWarningReplaceCode,
		Promotion:         ReviewPromotionInserted,
	}); err != nil {
		return nil, fmt.Errorf("upsert companion review entry for event %s: %w", companion.ULID, err)
	}

	return companion, nil
}

func (s *AdminService) consolidateSuppressedCrossWeek(ctx context.Context, repo Repository, event *Event) (bool, error) {
	suppressed, err := repo.EventSuppressesCrossWeekWarning(ctx, event.ID)
	if err != nil {
		return false, fmt.Errorf("read cross-week suppression for event %s: %w", event.ULID, err)
	}
	if suppressed {
		s.logConsolidationSuppression(event)
	}
	return suppressed, nil
}

func (s *AdminService) logConsolidationSuppression(event *Event) {
	s.logger.Info().
		Str("event_name", event.Name).
		Str("event_ulid", event.ULID).
		Strs("suppressed_warning_codes", []string{"cross_week_series_companion"}).
		Msg("review warnings ignored for gating by source suppression policy")
}

func replaceCrossWeekSeriesCompanionWarning(warnings []ValidationWarning, companion *CrossWeekCompanion) []ValidationWarning {
	filtered := make([]ValidationWarning, 0, len(warnings)+1)
	for _, w := range warnings {
		if w.Code == "cross_week_series_companion" {
			continue
		}
		filtered = append(filtered, w)
	}
	if companion != nil {
		filtered = append(filtered, crossWeekSeriesWarningForCompanion(companion))
	}
	return filtered
}

func hasDuplicateWarning(warnings []ValidationWarning) bool {
	for _, w := range warnings {
		switch w.Code {
		case "exact_duplicate", "potential_duplicate", "near_duplicate_of_new_event", "cross_week_series_companion":
			return true
		}
	}
	return false
}

func crossWeekSeriesWarningForCompanion(companion *CrossWeekCompanion) ValidationWarning {
	return ValidationWarning{
		Field:   "name",
		Message: fmt.Sprintf("Event appears to be part of a recurring series with existing event %q at the same venue on %s", companion.Name, companion.StartDate),
		Code:    "cross_week_series_companion",
		Details: map[string]any{
			"companion_ulid": companion.ULID,
			"companion_name": companion.Name,
			"companion_date": companion.StartDate,
			"companion_time": companion.StartTime,
			"venue_name":     companion.VenueName,
		},
	}
}

func crossWeekSeriesWarningForEvent(event *Event, companion *CrossWeekCompanion, defaultTZ string) (ValidationWarning, error) {
	startTime, _ := parseEventTimesFromEvent(event)
	if startTime.IsZero() {
		return ValidationWarning{}, fmt.Errorf("event %s has no start time", event.ULID)
	}
	startTime = localOccurrenceStart(event.Occurrences[0], defaultTZ)
	return crossWeekSeriesWarningForQueryEvent(event, companion, startTime), nil
}

// crossWeekSeriesWarningForQueryEvent builds the reverse companion warning.
// Use the same database-local date and clock as the companion query when
// available, with local startTime as a fallback for in-memory repositories.
func crossWeekSeriesWarningForQueryEvent(event *Event, companion *CrossWeekCompanion, startTime time.Time) ValidationWarning {
	date, clock := companion.QueryStartDate, companion.QueryStartTime
	if date == "" || clock == "" {
		date, clock = startTime.Format(time.DateOnly), startTime.Format("15:04:05")
	}
	return crossWeekSeriesWarningForCompanion(&CrossWeekCompanion{
		ULID:      event.ULID,
		Name:      event.Name,
		StartDate: date,
		StartTime: clock,
		VenueName: companion.VenueName,
	})
}

// consolidateRefreshReviewPayload refreshes the normalized_payload and original_payload
// of an existing pending review queue entry for the canonical event after a patch has
// been applied, without changing the lifecycle state or warnings. If no pending review
// entry exists for the canonical event, this is a no-op (the patched state is already
// reflected in the events table and will be picked up when the entry is next loaded).
func (s *AdminService) consolidateRefreshReviewPayload(
	ctx context.Context,
	txRepo Repository,
	canonical *Event,
) error {
	existingReview, err := txRepo.GetPendingReviewByEventUlid(ctx, canonical.ULID)
	if err != nil && err != ErrNotFound {
		return fmt.Errorf("check existing review for canonical event: %w", err)
	}
	if existingReview == nil {
		// No pending review entry — nothing to refresh.
		return nil
	}

	payloadMap := buildReviewPayload(canonical)
	payloadJSON, err := json.Marshal(payloadMap)
	if err != nil {
		return fmt.Errorf("marshal canonical payload for review queue refresh: %w", err)
	}

	if _, err := txRepo.UpdateReviewQueueEntry(ctx, existingReview.ID, ReviewQueueUpdateParams{
		OriginalPayload:   &payloadJSON,
		NormalizedPayload: &payloadJSON,
	}); err != nil {
		return fmt.Errorf("refresh review queue entry payload for canonical event: %w", err)
	}
	return nil
}

// DeleteEvent soft-deletes an event and generates a tombstone
// Returns the deleted event for tombstone generation
func (s *AdminService) DeleteEvent(ctx context.Context, ulid string, reason string) error {
	if ulid == "" {
		return ErrInvalidUpdateParams
	}

	// Get existing event before deletion
	event, err := s.repo.GetByULID(ctx, ulid)
	if err != nil {
		return fmt.Errorf("get event by ULID: %w", err)
	}

	// Soft delete the event
	err = s.repo.SoftDeleteEvent(ctx, ulid, reason)
	if err != nil {
		return fmt.Errorf("soft delete event: %w", err)
	}

	// Generate tombstone JSON-LD payload
	eventURI, err := s.eventURI(event.ULID)
	if err != nil {
		return fmt.Errorf("canonical URI for event: %w", err)
	}
	tombstonePayload, err := buildTombstonePayload(eventURI, event.Name, nil, reason)
	if err != nil {
		return fmt.Errorf("build tombstone: %w", err)
	}

	// Create tombstone record
	tombstoneParams := TombstoneCreateParams{
		EventID:      event.ID,
		EventURI:     eventURI,
		DeletedAt:    time.Now(),
		Reason:       reason,
		SupersededBy: nil,
		Payload:      tombstonePayload,
	}

	err = s.repo.CreateTombstone(ctx, tombstoneParams)
	if err != nil {
		return fmt.Errorf("create tombstone: %w", err)
	}

	return nil
}

// eventInputToUpdateParams maps the patchable fields of an EventInput to an
// UpdateEventParams. Fields that are ingest-only or occurrence-derived are
// intentionally omitted: startDate, endDate, doorTime, occurrences, source,
// lifecycle_state, SkipMultiSessionCheck, MultiSessionDurationThreshold,
// @context, @id, @type.
func eventInputToUpdateParams(e *EventInput) UpdateEventParams {
	var p UpdateEventParams
	if e.Name != "" {
		p.Name = &e.Name
	}
	if e.Description != "" {
		p.Description = &e.Description
	}
	if e.URL != "" {
		p.PublicURL = &e.URL
	}
	if e.Image != "" {
		p.ImageURL = &e.Image
	}
	if e.EventDomain != "" {
		p.EventDomain = &e.EventDomain
	}
	if len(e.Keywords) > 0 {
		p.Keywords = e.Keywords
	}
	return p
}

// validateUpdateParams validates update parameters
func (s *AdminService) validateUpdateParams(params UpdateEventParams) error {
	if params.Name != nil {
		name := strings.TrimSpace(*params.Name)
		if name == "" {
			return FilterError{Field: "name", Message: "cannot be empty"}
		}
		if len(name) > s.validationConfig.MaxEventNameLength {
			return FilterError{Field: "name", Message: fmt.Sprintf("exceeds maximum length of %d characters", s.validationConfig.MaxEventNameLength)}
		}
	}

	if params.LifecycleState != nil {
		state := strings.ToLower(strings.TrimSpace(*params.LifecycleState))
		validStates := map[string]bool{
			"draft":       true,
			"published":   true,
			"postponed":   true,
			"rescheduled": true,
			"sold_out":    true,
			"cancelled":   true,
			"completed":   true,
		}
		if !validStates[state] {
			return FilterError{Field: "lifecycle_state", Message: "invalid state"}
		}
	}

	if params.EventDomain != nil {
		domain := strings.ToLower(strings.TrimSpace(*params.EventDomain))
		validDomains := map[string]bool{
			"arts":      true,
			"music":     true,
			"culture":   true,
			"sports":    true,
			"community": true,
			"education": true,
			"general":   true,
		}
		if !validDomains[domain] {
			return FilterError{Field: "event_domain", Message: "invalid domain"}
		}
	}

	// Validate image_url
	if params.ImageURL != nil && *params.ImageURL != "" {
		if err := validation.ValidateURL(*params.ImageURL, "image_url", s.requireHTTPS); err != nil {
			return fmt.Errorf("validate image_url: %w", err)
		}
	}

	// Validate public_url
	if params.PublicURL != nil && *params.PublicURL != "" {
		if err := validation.ValidateURL(*params.PublicURL, "public_url", s.requireHTTPS); err != nil {
			return fmt.Errorf("validate public_url: %w", err)
		}
	}

	return nil
}

// buildUpdateMap creates a map of fields to update
func buildUpdateMap(existing *Event, params UpdateEventParams) map[string]any {
	updates := make(map[string]any)

	if params.Name != nil && *params.Name != existing.Name {
		updates["name"] = *params.Name
	}
	if params.Description != nil && *params.Description != existing.Description {
		updates["description"] = *params.Description
	}
	if params.LifecycleState != nil && *params.LifecycleState != existing.LifecycleState {
		updates["lifecycle_state"] = *params.LifecycleState
	}
	if params.ImageURL != nil && *params.ImageURL != existing.ImageURL {
		updates["image_url"] = *params.ImageURL
	}
	if params.PublicURL != nil && *params.PublicURL != existing.PublicURL {
		updates["public_url"] = *params.PublicURL
	}
	if params.EventDomain != nil && *params.EventDomain != existing.EventDomain {
		updates["event_domain"] = *params.EventDomain
	}
	if len(params.Keywords) > 0 {
		// Compare keywords
		if !equalKeywords(existing.Keywords, params.Keywords) {
			updates["keywords"] = params.Keywords
		}
	}

	return updates
}

// equalKeywords compares two keyword slices
func equalKeywords(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// buildTombstonePayload generates a JSON-LD tombstone payload according to SEL spec.
// eventURI must be the canonical URI for the deleted event (e.g. from AdminService.eventURI).
// See: docs/interop/core-profile-v0.2.md section 1.6
func buildTombstonePayload(eventURI, name string, supersededBy *string, reason string) ([]byte, error) {
	tombstone := map[string]interface{}{
		"@context":           "https://schema.org",
		"@type":              "Event",
		"@id":                eventURI,
		"name":               name,
		"eventStatus":        "https://schema.org/EventCancelled",
		"sel:tombstone":      true,
		"sel:deletedAt":      time.Now().Format(time.RFC3339),
		"sel:deletionReason": reason,
	}

	if supersededBy != nil {
		tombstone["sel:supersededBy"] = *supersededBy
	}

	payload, err := json.Marshal(tombstone)
	if err != nil {
		return nil, fmt.Errorf("marshal tombstone: %w", err)
	}

	return payload, nil
}

// FindSimilarPlaces returns places with similar names in the same locality/region.
func (s *AdminService) FindSimilarPlaces(ctx context.Context, name string, locality string, region string, threshold float64) ([]SimilarPlaceCandidate, error) {
	return s.repo.FindSimilarPlaces(ctx, name, locality, normalizeRegion(region), threshold)
}

// GetPlaceByULID looks up a place by its ULID, returning the PlaceRecord (ID + ULID).
func (s *AdminService) GetPlaceByULID(ctx context.Context, ulid string) (*PlaceRecord, error) {
	return s.repo.GetPlaceByULID(ctx, ulid)
}

// FindSimilarOrganizations returns organizations with similar names in the same locality/region.
func (s *AdminService) FindSimilarOrganizations(ctx context.Context, name string, locality string, region string, threshold float64) ([]SimilarOrgCandidate, error) {
	return s.repo.FindSimilarOrganizations(ctx, name, locality, normalizeRegion(region), threshold)
}

// MergePlaces merges a duplicate place into a primary place in a single transaction:
// the place merge (including identifier reassignment/dedup/re-election) and the
// duplicate's tombstone all commit or roll back together. Parameters are internal
// UUIDs (not ULIDs); the duplicate's (ULID, name) are resolved inside the transaction.
func (s *AdminService) MergePlaces(ctx context.Context, duplicateID string, primaryID string) (*MergeResult, error) {
	if duplicateID == primaryID {
		return nil, fmt.Errorf("cannot merge place with itself")
	}
	return mergePlacesTombstoned(ctx, s.repo, s.baseURL, duplicateID, primaryID)
}

// MergeOrganizations merges a duplicate organization into a primary organization in a
// single transaction: the merge (including identifier reassignment/dedup/re-election)
// and the duplicate's tombstone all commit or roll back together. Parameters are
// internal UUIDs (not ULIDs); the duplicate's (ULID, name) are resolved in the transaction.
func (s *AdminService) MergeOrganizations(ctx context.Context, duplicateID string, primaryID string) (*MergeResult, error) {
	if duplicateID == primaryID {
		return nil, fmt.Errorf("cannot merge organization with itself")
	}
	return mergeOrganizationsTombstoned(ctx, s.repo, s.baseURL, duplicateID, primaryID)
}

// mergePlacesTombstoned performs a place merge and writes the duplicate's tombstone in
// one transaction. It is shared by the admin merge endpoint and the ingest auto-merge
// path so every place merge is reversible + tombstoned. baseURL builds the tombstone URIs.
func mergePlacesTombstoned(ctx context.Context, repo Repository, baseURL, duplicateID, primaryID string) (*MergeResult, error) {
	txRepo, txCommitter, err := repo.BeginTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = txCommitter.Rollback(ctx) }()

	result, err := txRepo.MergePlaces(ctx, duplicateID, primaryID)
	if err != nil {
		return nil, err
	}
	if result.AlreadyMerged {
		return result, nil // no-op; deferred rollback releases the empty transaction
	}

	if err := writePlaceMergeTombstone(ctx, txRepo, baseURL, duplicateID, primaryID); err != nil {
		return nil, err
	}

	if err := txCommitter.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit transaction: %w", err)
	}
	return result, nil
}

// writePlaceMergeTombstone resolves the duplicate place's (ULID, name) and the survivor's
// URI and writes the duplicate's tombstone inside the caller's transaction.
func writePlaceMergeTombstone(ctx context.Context, txRepo Repository, baseURL, duplicateID, primaryID string) error {
	dup, err := txRepo.GetPlaceByID(ctx, duplicateID)
	if err != nil {
		return fmt.Errorf("resolve duplicate place for tombstone: %w", err)
	}
	primary, err := txRepo.GetPlaceByID(ctx, primaryID)
	if err != nil {
		return fmt.Errorf("resolve primary place for tombstone: %w", err)
	}

	payload, err := tombstones.BuildPlaceTombstonePayload(dup.ULID, dup.Name, "merged", baseURL)
	if err != nil {
		return fmt.Errorf("build place tombstone: %w", err)
	}

	supersededBy := tombstones.BuildPlaceURI(baseURL, primary.ULID)
	if err := txRepo.CreatePlaceTombstone(ctx, PlaceTombstoneCreateParams{
		PlaceID:      dup.ID,
		PlaceURI:     tombstones.BuildPlaceURI(baseURL, dup.ULID),
		DeletedAt:    time.Now(),
		Reason:       "merged",
		SupersededBy: &supersededBy,
		Payload:      payload,
	}); err != nil {
		return fmt.Errorf("create place tombstone: %w", err)
	}
	return nil
}

// mergeOrganizationsTombstoned performs an organization merge and writes the duplicate's
// tombstone in one transaction. Shared by the admin merge endpoint and the ingest
// auto-merge path so every organization merge is reversible + tombstoned.
func mergeOrganizationsTombstoned(ctx context.Context, repo Repository, baseURL, duplicateID, primaryID string) (*MergeResult, error) {
	txRepo, txCommitter, err := repo.BeginTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = txCommitter.Rollback(ctx) }()

	result, err := txRepo.MergeOrganizations(ctx, duplicateID, primaryID)
	if err != nil {
		return nil, err
	}
	if result.AlreadyMerged {
		return result, nil // no-op; deferred rollback releases the empty transaction
	}

	if err := writeOrganizationMergeTombstone(ctx, txRepo, baseURL, duplicateID, primaryID); err != nil {
		return nil, err
	}

	if err := txCommitter.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit transaction: %w", err)
	}
	return result, nil
}

// writeOrganizationMergeTombstone resolves the duplicate organization's (ULID, name) and
// the survivor's URI and writes the duplicate's tombstone inside the caller's transaction.
func writeOrganizationMergeTombstone(ctx context.Context, txRepo Repository, baseURL, duplicateID, primaryID string) error {
	dup, err := txRepo.GetOrganizationByID(ctx, duplicateID)
	if err != nil {
		return fmt.Errorf("resolve duplicate organization for tombstone: %w", err)
	}
	primary, err := txRepo.GetOrganizationByID(ctx, primaryID)
	if err != nil {
		return fmt.Errorf("resolve primary organization for tombstone: %w", err)
	}

	payload, err := tombstones.BuildOrganizationTombstonePayload(dup.ULID, dup.Name, "merged", baseURL)
	if err != nil {
		return fmt.Errorf("build organization tombstone: %w", err)
	}

	supersededBy := tombstones.BuildOrganizationURI(baseURL, primary.ULID)
	if err := txRepo.CreateOrganizationTombstone(ctx, OrganizationTombstoneCreateParams{
		OrgID:        dup.ID,
		OrgURI:       tombstones.BuildOrganizationURI(baseURL, dup.ULID),
		DeletedAt:    time.Now(),
		Reason:       "merged",
		SupersededBy: &supersededBy,
		Payload:      payload,
	}); err != nil {
		return fmt.Errorf("create organization tombstone: %w", err)
	}
	return nil
}

// CreateOccurrenceOnEvent adds a new occurrence to an existing event.
// It enforces:
//   - The event must not be deleted.
//   - The new occurrence must not overlap any existing occurrence on the event.
//   - Overlap check and insert are atomic (transaction + lock).
//
// Returns the created Occurrence.
func (s *AdminService) CreateOccurrenceOnEvent(ctx context.Context, eventULID string, params OccurrenceCreateParams) (*Occurrence, error) {
	if eventULID == "" {
		return nil, ErrInvalidUpdateParams
	}

	txRepo, txCommitter, err := s.repo.BeginTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = txCommitter.Rollback(ctx) }()

	event, err := txRepo.GetByULID(ctx, eventULID)
	if err != nil {
		return nil, fmt.Errorf("get event %s: %w", eventULID, err)
	}
	if event.LifecycleState == "deleted" {
		return nil, ErrEventDeleted
	}

	if err := txRepo.LockEventForUpdate(ctx, event.ID); err != nil {
		return nil, fmt.Errorf("lock event %s: %w", eventULID, err)
	}

	// Re-read lifecycle_state after acquiring the lock to avoid TOCTOU race
	// with a concurrent delete/state-change between GetByULID and the lock.
	event, err = txRepo.GetByULID(ctx, eventULID)
	if err != nil {
		return nil, fmt.Errorf("re-read event %s after lock: %w", eventULID, err)
	}
	if event.LifecycleState == "deleted" {
		return nil, ErrEventDeleted
	}

	// Bind the occurrence to this event's internal UUID (required by InsertOccurrence).
	params.EventID = event.ID

	// Enforce the occurrence_location_required DB constraint before touching the DB.
	// If occurrence has no venue and no virtual URL, inherit from the event's defaults.
	if event.VirtualLocationDisclosure == VirtualLocationDisclosureRegistrationRequired {
		if params.TicketURL == nil && len(event.Occurrences) > 0 {
			params.TicketURL = nullableString(event.Occurrences[0].TicketURL)
		}
		if err := validateWithheldVirtualOccurrence(params.VenueID, params.VirtualURL, stringOrEmpty(params.TicketURL), s.validationConfig.AllowTestDomains); err != nil {
			return nil, err
		}
		params.VirtualLocationWithheld = true
	} else if params.VenueID == nil && params.VirtualURL == nil {
		if event.PrimaryVenueID != nil {
			params.VenueID = event.PrimaryVenueID
		} else if event.VirtualURL != "" {
			params.VirtualURL = &event.VirtualURL
		} else {
			return nil, ErrOccurrenceLocationRequired
		}
	}

	// All-day invariant (see NormalizeOccurrenceAllDay): normalise the marker
	// and the instants together BEFORE the overlap check, so the check sees the
	// instant that will actually be stored. A POST with all_day:true and a timed
	// start_time must store local midnight in the occurrence's zone, never a
	// timed instant carrying the marker.
	zone := occurrenceZoneName(params.Timezone, "", s.defaultTZ)
	normalizedStart, normalizedEnd, err := NormalizeOccurrenceAllDay(ctx, txRepo, params.StartTime, params.EndTime, params.IsAllDay, zone)
	if err != nil {
		return nil, fmt.Errorf("normalize all-day occurrence: %w", err)
	}
	params.StartTime = normalizedStart
	params.EndTime = normalizedEnd

	overlaps, err := txRepo.CheckOccurrenceOverlap(ctx, event.ID, params.StartTime, params.EndTime)
	if err != nil {
		return nil, fmt.Errorf("check overlap: %w", err)
	}
	if overlaps {
		return nil, ErrOccurrenceOverlap
	}

	occ, err := txRepo.InsertOccurrence(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("insert occurrence: %w", err)
	}

	if err := txCommitter.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return occ, nil
}

// UpdateOccurrenceOnEvent applies a PATCH-semantic partial update to a specific occurrence
// on an existing event.
// It enforces:
//   - The event must not be deleted.
//   - If start_time/end_time are changed, the updated window must not overlap any other
//     occurrence on the same event.
//   - Read-check-write is atomic (transaction + lock).
//
// Returns the updated Occurrence.
func (s *AdminService) UpdateOccurrenceOnEvent(ctx context.Context, eventULID string, occurrenceID string, params OccurrenceUpdateParams) (*Occurrence, error) {
	if eventULID == "" || occurrenceID == "" {
		return nil, ErrInvalidUpdateParams
	}

	txRepo, txCommitter, err := s.repo.BeginTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = txCommitter.Rollback(ctx) }()

	event, err := txRepo.GetByULID(ctx, eventULID)
	if err != nil {
		return nil, fmt.Errorf("get event %s: %w", eventULID, err)
	}
	if event.LifecycleState == "deleted" {
		return nil, ErrEventDeleted
	}

	if err := txRepo.LockEventForUpdate(ctx, event.ID); err != nil {
		return nil, fmt.Errorf("lock event %s: %w", eventULID, err)
	}

	// Re-read lifecycle_state after acquiring the lock to avoid TOCTOU race.
	event, err = txRepo.GetByULID(ctx, eventULID)
	if err != nil {
		return nil, fmt.Errorf("re-read event %s after lock: %w", eventULID, err)
	}
	if event.LifecycleState == "deleted" {
		return nil, ErrEventDeleted
	}

	// Fetch the current occurrence for overlap + location constraint checks.
	current, err := txRepo.GetOccurrenceByID(ctx, event.ID, occurrenceID)
	if err != nil {
		return nil, fmt.Errorf("get occurrence %s: %w", occurrenceID, err)
	}

	// All-day invariant (see NormalizeOccurrenceAllDay): normalise the marker
	// and the instants together BEFORE the overlap check, so the check sees the
	// instant that will actually be stored. Three rules make the pair impossible
	// to split:
	//
	//   - an explicit all_day in the request decides the marker, and a true
	//     marker re-anchors start/end to local midnight in the occurrence zone
	//     (so changing the timezone of a date-only row keeps its civil date);
	//   - a retime with no explicit all_day clears a stale true marker, because
	//     a row whose instant just moved off local midnight may not keep
	//     claiming to be date-only;
	//   - an unrelated PATCH writes neither the marker nor the instants.
	zone := occurrenceZoneName(stringOrEmpty(params.Timezone), current.Timezone, s.defaultTZ)

	// Client values keep their own offset: that is the date the client meant.
	// For an edge the request does not touch, take the civil date the DATABASE
	// derived (LocalDate/LocalEndDate) — never re-derive a stored date from the
	// instant with the host's tzdata.
	var effectiveStart time.Time
	if params.StartTime != nil {
		effectiveStart = *params.StartTime
	} else {
		effectiveStart = occurrenceCivilDate(current.LocalDate, current.StartTime)
	}
	var effectiveEnd *time.Time
	if params.EndTimeSet {
		effectiveEnd = params.EndTime
	} else if current.EndTime != nil {
		effectiveEnd = occurrenceCivilDatePtr(current.LocalEndDate, *current.EndTime)
	}

	effectiveAllDay := current.IsAllDay
	if params.IsAllDay != nil {
		effectiveAllDay = *params.IsAllDay
	} else if current.IsAllDay {
		// The row was date-only. Retiming EITHER edge off local midnight makes
		// it a timed row, so clear the marker — not just when the start moves.
		// A timed end alone makes the row timed too (the invariant requires
		// start and, when present, end to be local midnight). Classify with the
		// anchoring authority (Postgres), not the host's tzdata: a PATCH that
		// re-sends the DB-canonical midnight must not clear the marker.
		startTimed := false
		if params.StartTime != nil {
			midnight, err := isLocalMidnightByAuthority(ctx, txRepo, *params.StartTime, zone)
			if err != nil {
				return nil, fmt.Errorf("classify retimed start of occurrence %s: %w", occurrenceID, err)
			}
			startTimed = !midnight
		}
		endTimed := false
		if params.EndTimeSet && params.EndTime != nil {
			midnight, err := isLocalMidnightByAuthority(ctx, txRepo, *params.EndTime, zone)
			if err != nil {
				return nil, fmt.Errorf("classify retimed end of occurrence %s: %w", occurrenceID, err)
			}
			endTimed = !midnight
		}
		if startTimed || endTimed {
			effectiveAllDay = false
		}
	}

	normalizedStart, normalizedEnd, err := NormalizeOccurrenceAllDay(ctx, txRepo, effectiveStart, effectiveEnd, effectiveAllDay, zone)
	if err != nil {
		return nil, fmt.Errorf("normalize all-day occurrence %s: %w", occurrenceID, err)
	}

	if effectiveAllDay {
		// Write only what the canonical pair actually moves relative to the
		// STORED row; an unrelated PATCH must not drag an unchanged occurrence
		// through the overlap check. Comparing against current.StartTime (not
		// effectiveStart) also makes a timezone change write the re-anchored
		// instant: the civil date is preserved (above) but the instant still
		// moves to midnight in the new zone.
		if !normalizedStart.Equal(current.StartTime) {
			params.StartTime = &normalizedStart
		}
		if params.EndTimeSet || !sameInstant(normalizedEnd, current.EndTime) {
			params.EndTime = normalizedEnd
			params.EndTimeSet = true
		}
		if params.IsAllDay != nil || !current.IsAllDay {
			marker := true
			params.IsAllDay = &marker
		}
	} else if current.IsAllDay {
		// Marker clear: the client said all_day:false, or the row used to be
		// date-only and no longer is.
		cleared := false
		params.IsAllDay = &cleared
	}

	// Only check overlap if time fields are being updated.
	if params.StartTime != nil || params.EndTimeSet {
		proposedStart := current.StartTime
		if params.StartTime != nil {
			proposedStart = *params.StartTime
		}
		var proposedEnd *time.Time
		if params.EndTimeSet {
			proposedEnd = params.EndTime // may be nil (clearing end_time)
		} else {
			proposedEnd = current.EndTime
		}

		overlaps, err := txRepo.CheckOccurrenceOverlapExcluding(ctx, event.ID, proposedStart, proposedEnd, occurrenceID)
		if err != nil {
			return nil, fmt.Errorf("check overlap: %w", err)
		}
		if overlaps {
			return nil, ErrOccurrenceOverlap
		}
	}

	// Pre-check the occurrence_location_required DB constraint (venue_id OR virtual_url must be non-null).
	// Simulate the result of the update to catch violations before hitting the DB.
	// If occurrence has no venue and no virtual URL, inherit from the event's defaults.
	var proposedVenueID *string
	if params.VenueIDSet {
		proposedVenueID = params.VenueID // may be nil (clearing)
	} else {
		proposedVenueID = current.VenueID
	}
	var proposedVirtualURL *string
	if params.VirtualURLSet {
		proposedVirtualURL = params.VirtualURL // may be nil (clearing)
	} else {
		proposedVirtualURL = current.VirtualURL
	}
	if current.VirtualLocationWithheld {
		registration := current.TicketURL
		if params.TicketURLSet {
			registration = stringOrEmpty(params.TicketURL)
		}
		if err := validateWithheldVirtualOccurrence(proposedVenueID, proposedVirtualURL, registration, s.validationConfig.AllowTestDomains); err != nil {
			return nil, err
		}
	} else if !current.VenueWithheld && proposedVenueID == nil && proposedVirtualURL == nil {
		if event.PrimaryVenueID != nil {
			proposedVenueID = event.PrimaryVenueID
		} else if event.VirtualURL != "" {
			proposedVirtualURL = &event.VirtualURL
		} else {
			return nil, ErrOccurrenceLocationRequired
		}
		// Update the params so the DB gets the inherited value
		if !params.VenueIDSet {
			params.VenueID = proposedVenueID
			params.VenueIDSet = true
		}
		if !params.VirtualURLSet {
			params.VirtualURL = proposedVirtualURL
			params.VirtualURLSet = true
		}
	}

	params.PublishVenue = current.VenueWithheld && proposedVenueID != nil
	if current.VenueWithheld && !params.PublishVenue {
		registration := current.TicketURL
		if params.TicketURLSet {
			registration = stringOrEmpty(params.TicketURL)
		}
		if err := validateRegistrationURL("ticket_url", registration, s.validationConfig.AllowTestDomains); err != nil {
			return nil, err
		}
		virtual := event.VirtualURL
		if proposedVirtualURL != nil && strings.TrimSpace(*proposedVirtualURL) != "" {
			virtual = *proposedVirtualURL
		}
		if strings.TrimSpace(virtual) == strings.TrimSpace(registration) {
			return nil, ValidationError{Field: "ticket_url", Message: "must differ from the public virtual URL"}
		}
	}
	occ, err := txRepo.UpdateOccurrence(ctx, event.ID, occurrenceID, params)
	if err != nil {
		return nil, fmt.Errorf("update occurrence: %w", err)
	}

	if params.PublishVenue {
		hasWithheldSibling := slices.ContainsFunc(event.Occurrences, func(sibling Occurrence) bool {
			return sibling.ID != occurrenceID && sibling.VenueWithheld
		})
		if !hasWithheldSibling {
			if _, err := txRepo.UpdateEvent(ctx, event.ULID, UpdateEventParams{PublishedVenueID: proposedVenueID}); err != nil {
				return nil, fmt.Errorf("update event after admin venue publication: %w", err)
			}
		}
	}

	if err := txCommitter.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return occ, nil
}

// DeleteOccurrenceOnEvent deletes a specific occurrence from an event.
// Returns ErrLastOccurrence if this is the only occurrence (would leave event in invalid state).
func (s *AdminService) DeleteOccurrenceOnEvent(ctx context.Context, eventULID string, occurrenceID string) error {
	if eventULID == "" || occurrenceID == "" {
		return ErrInvalidUpdateParams
	}

	txRepo, txCommitter, err := s.repo.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = txCommitter.Rollback(ctx) }()

	event, err := txRepo.GetByULID(ctx, eventULID)
	if err != nil {
		return fmt.Errorf("get event %s: %w", eventULID, err)
	}
	if event.LifecycleState == "deleted" {
		return ErrEventDeleted
	}

	if err := txRepo.LockEventForUpdate(ctx, event.ID); err != nil {
		return fmt.Errorf("lock event %s: %w", eventULID, err)
	}

	// Re-read lifecycle_state after acquiring the lock to avoid TOCTOU race.
	event, err = txRepo.GetByULID(ctx, eventULID)
	if err != nil {
		return fmt.Errorf("re-read event %s after lock: %w", eventULID, err)
	}
	if event.LifecycleState == "deleted" {
		return ErrEventDeleted
	}

	count, err := txRepo.CountOccurrences(ctx, event.ID)
	if err != nil {
		return fmt.Errorf("count occurrences: %w", err)
	}
	if count <= 1 {
		return ErrLastOccurrence
	}

	if err := txRepo.DeleteOccurrenceByID(ctx, event.ID, occurrenceID); err != nil {
		return fmt.Errorf("delete occurrence: %w", err)
	}

	if err := txCommitter.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
