package events

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// Valid 26-char ULIDs for consolidate tests (generated, not sequential).
const (
	consolidateCanonULID  = "01KM1B4HXHZ7G8RZW4WDYCXRW9"
	consolidateRetireULID = "01KM1B4HXHKDJMETBS0D5C9HK2"
	consolidateRetire2    = "01KM1B4HXHMYFBVJ2X94RSA8RV"
	consolidateThirdULID  = "01KM1B4HXHPYAFEGKW7K3BJNTQ"
)

const consolidateBaseURL = "https://toronto.togather.foundation"

// newConsolidateSvc returns an AdminService with a NearDuplicateThreshold set
// via DedupConfig on the embedded IngestService — the single source of truth
// for the post-consolidation near-dup check.
func newConsolidateSvc(repo Repository, nearDupThreshold float64) *AdminService {
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{AllowTestDomains: true}, consolidateBaseURL, zerolog.Nop())
	ingest := NewIngestService(repo, "", "America/Toronto", config.ValidationConfig{AllowTestDomains: true}, zerolog.Nop()).
		WithDedupConfig(config.DedupConfig{NearDuplicateThreshold: nearDupThreshold})
	svc.WithIngestService(ingest)
	return svc
}

// makeConsolidateRepo builds a minimal mockTransactionalRepo for Consolidate tests.
func makeConsolidateRepo(knownEvents map[string]*Event) *mockTransactionalRepo {
	return &mockTransactionalRepo{
		getByULIDFunc: func(_ context.Context, ulid string) (*Event, error) {
			if ev, ok := knownEvents[ulid]; ok {
				return ev, nil
			}
			return nil, ErrNotFound
		},
		lockEventForUpdateFunc: func(_ context.Context, _ string) error {
			return nil
		},
		softDeleteEventFunc: func(_ context.Context, _, _ string) error {
			return nil
		},
		createTombstoneFunc: func(_ context.Context, _ TombstoneCreateParams) error {
			return nil
		},
		dismissPendingReviewsByEventULIDsFunc: func(_ context.Context, _ []string, _ string) ([]int, error) {
			return nil, nil
		},
	}
}

// makePublishedEvent returns a minimal Event in "published" state.
func makePublishedEvent(id, ulid, name string) *Event {
	venueID := "venue-uuid-1"
	venueName := "The Tranzac"
	return &Event{
		ID:               id,
		ULID:             ulid,
		Name:             name,
		LifecycleState:   "published",
		PrimaryVenueID:   &venueID,
		PrimaryVenueName: &venueName,
		Occurrences:      []Occurrence{{StartTime: time.Date(2026, 3, 31, 10, 0, 0, 0, time.UTC)}},
	}
}

// ── Validation error tests ────────────────────────────────────────────────────

// TestConsolidate_NeitherEventField_Error verifies that omitting both event and
// event_ulid returns ErrConsolidateNoEventField.
func TestConsolidate_NeitherEventField_Error(t *testing.T) {
	ctx := context.Background()
	repo := makeConsolidateRepo(nil)
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	_, err := svc.Consolidate(ctx, ConsolidateParams{
		Retire: []string{consolidateRetireULID},
	})
	if !errors.Is(err, ErrConsolidateNoEventField) {
		t.Errorf("expected ErrConsolidateNoEventField, got: %v", err)
	}
}

func TestConsolidate_EmptyRetire_Error(t *testing.T) {
	ctx := context.Background()
	repo := makeConsolidateRepo(nil)
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	_, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{},
	})
	if !errors.Is(err, ErrConsolidateNoRetire) {
		t.Errorf("expected ErrConsolidateNoRetire, got: %v", err)
	}
}

func TestConsolidate_CanonicalInRetire_Error(t *testing.T) {
	ctx := context.Background()
	repo := makeConsolidateRepo(nil)
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	_, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{consolidateCanonULID},
	})
	if !errors.Is(err, ErrConsolidateCanonicalInRetire) {
		t.Errorf("expected ErrConsolidateCanonicalInRetire, got: %v", err)
	}
}

// ── Promote path (existing event as canonical) ────────────────────────────────

func TestConsolidate_PromotePath_HappyPath(t *testing.T) {
	ctx := context.Background()

	known := map[string]*Event{
		consolidateCanonULID:  makePublishedEvent("uuid-canon", consolidateCanonULID, "Canon Event"),
		consolidateRetireULID: makePublishedEvent("uuid-retire", consolidateRetireULID, "Old Event"),
	}
	repo := makeConsolidateRepo(known)
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{consolidateRetireULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
		return
	}
	if result.Event == nil || result.Event.ULID != consolidateCanonULID {
		t.Errorf("expected canonical event ULID %s, got: %+v", consolidateCanonULID, result.Event)
	}
	if len(result.Retired) != 1 || result.Retired[0] != consolidateRetireULID {
		t.Errorf("expected retired=[%s], got: %v", consolidateRetireULID, result.Retired)
	}
	if !repo.commitCalled {
		t.Error("Commit must be called on success")
	}
}

// ── Create path (new canonical event) ────────────────────────────────────────

// consolidateCreateRepo wraps mockTransactionalRepo and overrides Create so
// the create path in Consolidate can succeed.
type consolidateCreateRepo struct {
	*mockTransactionalRepo
	createFunc func(ctx context.Context, params EventCreateParams) (*Event, error)
}

func (r *consolidateCreateRepo) Create(ctx context.Context, params EventCreateParams) (*Event, error) {
	if r.createFunc != nil {
		return r.createFunc(ctx, params)
	}
	return nil, errors.New("not implemented")
}

func (r *consolidateCreateRepo) BeginTx(ctx context.Context) (Repository, TxCommitter, error) {
	return r, &consolidateTxCommitter{repo: r.mockTransactionalRepo}, nil
}

type consolidateTxCommitter struct {
	repo *mockTransactionalRepo
}

func (c *consolidateTxCommitter) Commit(ctx context.Context) error {
	c.repo.commitCalled = true
	return nil
}

func (c *consolidateTxCommitter) Rollback(ctx context.Context) error {
	c.repo.rollbackCalled = true
	return nil
}

func TestConsolidate_CreatePath_HappyPath(t *testing.T) {
	ctx := context.Background()

	now := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)

	knownByULID := map[string]*Event{
		consolidateRetireULID: makePublishedEvent("uuid-retire", consolidateRetireULID, "Old Event"),
	}

	base := makeConsolidateRepo(knownByULID)
	// After Create, GetByULID for any unknown ULID returns a fresh event (the newly created one).
	base.getByULIDFunc = func(_ context.Context, ulid string) (*Event, error) {
		if ev, ok := knownByULID[ulid]; ok {
			return ev, nil
		}
		return makePublishedEvent("uuid-new", ulid, "New Canon Event"), nil
	}
	base.createOccurrenceFunc = func(_ context.Context, _ OccurrenceCreateParams) error {
		return nil
	}

	custom := &consolidateCreateRepo{
		mockTransactionalRepo: base,
		createFunc: func(_ context.Context, params EventCreateParams) (*Event, error) {
			return &Event{
				ID:             "uuid-new",
				ULID:           params.ULID,
				Name:           params.Name,
				LifecycleState: params.LifecycleState,
			}, nil
		},
	}

	svc := NewAdminService(custom, false, "America/Toronto", config.ValidationConfig{
		AllowTestDomains: true,
	}, consolidateBaseURL, zerolog.Nop())

	input := EventInput{
		Name:      "New Canon Event",
		StartDate: now.Format(time.RFC3339),
		EndDate:   now.Add(2 * time.Hour).Format(time.RFC3339),
		VirtualLocation: &VirtualLocationInput{
			URL:  "https://example-stream.togather.foundation/new-event",
			Name: "Online Stream",
		},
	}
	result, err := svc.Consolidate(ctx, ConsolidateParams{
		Event:  &input,
		Retire: []string{consolidateRetireULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if len(result.Retired) != 1 || result.Retired[0] != consolidateRetireULID {
		t.Errorf("expected retired=[%s], got: %v", consolidateRetireULID, result.Retired)
	}
	if !custom.commitCalled {
		t.Error("Commit must be called on success")
	}
}

// ── Error cases ───────────────────────────────────────────────────────────────

func TestConsolidate_RetiredNotFound_Error(t *testing.T) {
	ctx := context.Background()

	repo := makeConsolidateRepo(map[string]*Event{
		consolidateCanonULID: makePublishedEvent("uuid-canon", consolidateCanonULID, "Canon Event"),
		// retire ULID intentionally absent → ErrNotFound
	})
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	_, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{consolidateRetireULID},
	})
	if err == nil {
		t.Fatal("expected error for missing retire ULID, got nil")
	}
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound wrapped, got: %v", err)
	}
}

func TestConsolidate_RetiredAlreadyDeleted_Error(t *testing.T) {
	ctx := context.Background()

	deleted := &Event{
		ID:             "uuid-deleted",
		ULID:           consolidateRetireULID,
		Name:           "Deleted Event",
		LifecycleState: "deleted",
	}
	repo := makeConsolidateRepo(map[string]*Event{
		consolidateCanonULID:  makePublishedEvent("uuid-canon", consolidateCanonULID, "Canon Event"),
		consolidateRetireULID: deleted,
	})
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	_, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{consolidateRetireULID},
	})
	if !errors.Is(err, ErrConsolidateRetiredAlreadyDeleted) {
		t.Errorf("expected ErrConsolidateRetiredAlreadyDeleted, got: %v", err)
	}
}

func TestConsolidate_TransactionRollbackOnRetireFailure(t *testing.T) {
	ctx := context.Background()

	known := map[string]*Event{
		consolidateCanonULID:  makePublishedEvent("uuid-canon", consolidateCanonULID, "Canon Event"),
		consolidateRetireULID: makePublishedEvent("uuid-retire", consolidateRetireULID, "Old Event"),
	}
	repo := makeConsolidateRepo(known)
	repo.softDeleteEventFunc = func(_ context.Context, _, _ string) error {
		return fmt.Errorf("soft-delete DB error")
	}
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	_, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{consolidateRetireULID},
	})
	if err == nil {
		t.Fatal("expected error from soft-delete failure, got nil")
	}
	if repo.commitCalled {
		t.Error("Commit must not be called after soft-delete error")
	}
}

// ── Multi-retire ordering ─────────────────────────────────────────────────────

// TestConsolidate_MultiRetire verifies that all events in the retire list are
// soft-deleted and their ULIDs appear in the result, regardless of input order.
func TestConsolidate_MultiRetire(t *testing.T) {
	ctx := context.Background()

	known := map[string]*Event{
		consolidateCanonULID:  makePublishedEvent("uuid-canon", consolidateCanonULID, "Canon Event"),
		consolidateRetireULID: makePublishedEvent("uuid-r1", consolidateRetireULID, "Old Event 1"),
		consolidateRetire2:    makePublishedEvent("uuid-r2", consolidateRetire2, "Old Event 2"),
	}
	repo := makeConsolidateRepo(known)

	var deletedULIDs []string
	repo.softDeleteEventFunc = func(_ context.Context, ulid, _ string) error {
		deletedULIDs = append(deletedULIDs, ulid)
		return nil
	}

	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{consolidateRetireULID, consolidateRetire2}, // intentionally unsorted
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if len(result.Retired) != 2 {
		t.Errorf("expected 2 retired ULIDs, got %d: %v", len(result.Retired), result.Retired)
	}
	if len(deletedULIDs) != 2 {
		t.Errorf("expected 2 soft-delete calls, got %d", len(deletedULIDs))
	}
}

// ── Near-dup / dedup checks ───────────────────────────────────────────────────

// consolidateNearDupULID is a ULID for a third-party event used in near-dup tests.
const consolidateNearDupULID = "01KM1B4HXHP3WQVX2AZNS7YKG5"

// makeVenueCanonEvent returns a published Event with a venue and a single occurrence,
// required for Step 7 (near-dup check) to trigger.
func makeVenueCanonEvent(id, ulid, name string, startTime time.Time) *Event {
	venueID := "venue-uuid-1"
	return &Event{
		ID:             id,
		ULID:           ulid,
		Name:           name,
		LifecycleState: "published",
		PrimaryVenueID: &venueID,
		Occurrences:    []Occurrence{{StartTime: startTime}},
	}
}

// TestConsolidate_PromotePath_SelfExcludedFromNearDup verifies that the canonical
// event itself is never returned as a near-duplicate (self-match filter, Issue 1).
func TestConsolidate_PromotePath_SelfExcludedFromNearDup(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)

	canon := makeVenueCanonEvent("uuid-canon", consolidateCanonULID, "Canon Event", now)
	known := map[string]*Event{
		consolidateCanonULID:     canon,
		consolidateRetireULID:    makePublishedEvent("uuid-retire", consolidateRetireULID, "Old Event"),
		consolidateCompanionULID: makePublishedEvent("uuid-companion", consolidateCompanionULID, "Weekly Yoga"),
	}
	repo := makeConsolidateRepo(known)

	// FindNearDuplicates returns the canonical itself (self-match, similarity 1.0)
	// plus one genuine near-dup. After filtering, only the genuine near-dup should
	// trigger IsDuplicate / NeedsReview.
	repo.findNearDuplicatesFunc = func(_ context.Context, _ string, _ time.Time, _ string, _ float64) ([]NearDuplicateCandidate, error) {
		return []NearDuplicateCandidate{
			{ULID: consolidateCanonULID, Name: "Canon Event", Similarity: 1.0},        // self — must be filtered
			{ULID: consolidateNearDupULID, Name: "Canon Event Copy", Similarity: 0.9}, // genuine dup
		}, nil
	}

	svc := newConsolidateSvc(repo, 0.8)

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{consolidateRetireULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if !result.IsDuplicate {
		t.Error("expected IsDuplicate=true for genuine near-dup")
	}
	if !result.NeedsReview {
		t.Error("expected NeedsReview=true for genuine near-dup")
	}
	// Exactly one warning: the genuine near-dup. Self-match must not appear.
	// Warning format matches createEventCore (shared via runDedupWarningChecks).
	dupWarnings := 0
	for _, w := range result.Warnings {
		if w.Code == "potential_duplicate" {
			dupWarnings++
			if w.Message != "Potential duplicate: found 1 similar event(s) at the same venue on the same date" {
				t.Errorf("unexpected warning message: %s", w.Message)
			}
			matches, ok := w.Details["matches"].([]map[string]any)
			if !ok {
				t.Error("potential_duplicate warning missing matches array in Details")
				continue
			}
			if len(matches) != 1 {
				t.Errorf("expected 1 match, got %d: %+v", len(matches), matches)
			} else if matches[0]["ulid"] != consolidateNearDupULID {
				t.Errorf("match[0].ulid = %v, want %s", matches[0]["ulid"], consolidateNearDupULID)
			}
		}
	}
	if dupWarnings != 1 {
		t.Errorf("expected exactly 1 potential_duplicate warning (not %d); warnings: %+v", dupWarnings, result.Warnings)
	}
}

// TestConsolidate_PromotePath_SelfOnlyNearDup verifies that when FindNearDuplicates
// returns only the canonical event (pure self-match), no duplicate flag is set.
func TestConsolidate_PromotePath_SelfOnlyNearDup(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)

	canon := makeVenueCanonEvent("uuid-canon", consolidateCanonULID, "Canon Event", now)
	known := map[string]*Event{
		consolidateCanonULID:  canon,
		consolidateRetireULID: makePublishedEvent("uuid-retire", consolidateRetireULID, "Old Event"),
	}
	repo := makeConsolidateRepo(known)

	// Only the canonical itself is returned — after filtering, zero candidates remain.
	repo.findNearDuplicatesFunc = func(_ context.Context, _ string, _ time.Time, _ string, _ float64) ([]NearDuplicateCandidate, error) {
		return []NearDuplicateCandidate{
			{ULID: consolidateCanonULID, Name: "Canon Event", Similarity: 1.0},
		}, nil
	}

	svc := newConsolidateSvc(repo, 0.8)

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{consolidateRetireULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if result.IsDuplicate {
		t.Error("expected IsDuplicate=false when only self returned by FindNearDuplicates")
	}
	if result.NeedsReview {
		t.Error("expected NeedsReview=false when only self returned by FindNearDuplicates")
	}
}

// TestConsolidate_NearDupCheckFailure_NonFatal verifies that a FindNearDuplicates
// DB error does not abort the consolidation (Issue 2 — mirrors ingest.go behaviour).
func TestConsolidate_NearDupCheckFailure_NonFatal(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)

	canon := makeVenueCanonEvent("uuid-canon", consolidateCanonULID, "Canon Event", now)
	known := map[string]*Event{
		consolidateCanonULID:  canon,
		consolidateRetireULID: makePublishedEvent("uuid-retire", consolidateRetireULID, "Old Event"),
	}
	repo := makeConsolidateRepo(known)

	repo.findNearDuplicatesFunc = func(_ context.Context, _ string, _ time.Time, _ string, _ float64) ([]NearDuplicateCandidate, error) {
		return nil, errors.New("simulated DB failure")
	}

	svc := newConsolidateSvc(repo, 0.8)

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{consolidateRetireULID},
	})
	// Must succeed despite FindNearDuplicates error.
	if err != nil {
		t.Fatalf("expected non-fatal near-dup failure, got error: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	// No duplicate flag set because the check failed — benefit of the doubt.
	if result.IsDuplicate {
		t.Error("expected IsDuplicate=false when near-dup check errors")
	}
	if !repo.commitCalled {
		t.Error("Commit must be called on success")
	}
}

// consolidateCompanionULID is a ULID for an existing companion event used in
// cross-week series tests.
const consolidateCompanionULID = "01KM1B4HXHW4ZQVP3RT9DMSX82"

func TestConsolidate_LocksEventsByUUIDBeforeWriting(t *testing.T) {
	const (
		companionID = "00000000-0000-4000-8000-000000000001"
		retire2ID   = "00000000-0000-4000-8000-000000000002"
		canonicalID = "00000000-0000-4000-8000-000000000003"
		retireID    = "00000000-0000-4000-8000-000000000004"
		patchedName = "Weekly Yoga"
	)
	canonical := makePublishedEvent(canonicalID, consolidateCanonULID, "Yoga (March 31)")
	companion := makePublishedEvent(companionID, consolidateCompanionULID, patchedName)
	companion.Occurrences[0].StartTime = canonical.Occurrences[0].StartTime.AddDate(0, 0, 7)
	repo := makeConsolidateRepo(map[string]*Event{
		consolidateCanonULID:     canonical,
		consolidateCompanionULID: companion,
		consolidateRetireULID:    makePublishedEvent(retireID, consolidateRetireULID, "Old Event"),
		consolidateRetire2:       makePublishedEvent(retire2ID, consolidateRetire2, "Another Old Event"),
	})
	wantLocks := []string{companionID, retire2ID, canonicalID, retireID}
	var locks []string
	repo.lockEventForUpdateFunc = func(_ context.Context, id string) error {
		locks = append(locks, id)
		return nil
	}
	repo.findSeriesCompanionFunc = func(_ context.Context, query SeriesCompanionQuery) (*CrossWeekCompanion, error) {
		if query.NormalizedName != patchedName {
			return nil, nil
		}
		return &CrossWeekCompanion{
			ULID:      companion.ULID,
			Name:      companion.Name,
			StartDate: companion.Occurrences[0].StartTime.Format("2006-01-02"),
			StartTime: companion.Occurrences[0].StartTime.Format("15:04:05"),
			VenueName: *companion.PrimaryVenueName,
		}, nil
	}
	repo.updateEventFunc = func(_ context.Context, _ string, params UpdateEventParams) (*Event, error) {
		if !slices.Equal(locks, wantLocks) {
			t.Errorf("locks before canonical patch = %v, want %v", locks, wantLocks)
		}
		canonical.Name = *params.Name
		return canonical, nil
	}
	repo.softDeleteEventFunc = func(_ context.Context, ulid, _ string) error {
		if !slices.Equal(locks, wantLocks) {
			t.Errorf("locks before retiring %s = %v, want %v", ulid, locks, wantLocks)
		}
		return nil
	}
	companionUpserted := false
	repo.upsertReviewRowFunc = func(_ context.Context, params ReviewQueueUpsertParams) (*ReviewQueueUpsertResult, error) {
		if params.EventULID == companion.ULID {
			companionUpserted = true
		}
		return &ReviewQueueUpsertResult{}, nil
	}

	svc := newConsolidateSvc(repo, 0.8)
	_, err := svc.Consolidate(context.Background(), ConsolidateParams{
		EventULID: consolidateCanonULID,
		Event:     &EventInput{Name: patchedName},
		Retire:    []string{consolidateRetireULID, consolidateRetire2},
	})
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	if !slices.Equal(locks, wantLocks) {
		t.Errorf("event row locks = %v, want %v", locks, wantLocks)
	}
	if !companionUpserted {
		t.Error("expected the companion review to be upserted")
	}
}

// TestConsolidate_PromotePath_CrossWeekSeriesCompanion verifies that when a
// consolidated event (promote path) has a cross-week series companion, the
// result is flagged for review with a cross_week_series_companion warning.
// This mirrors Step 8b in createEventCore.
func TestConsolidate_PromotePath_CrossWeekSeriesCompanion(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)

	canon := makeVenueCanonEvent("uuid-canon", consolidateCanonULID, "Weekly Yoga", now)
	known := map[string]*Event{
		consolidateCanonULID:     canon,
		consolidateRetireULID:    makePublishedEvent("uuid-retire", consolidateRetireULID, "Old Event"),
		consolidateCompanionULID: makePublishedEvent("uuid-companion", consolidateCompanionULID, "Weekly Yoga"),
	}
	repo := makeConsolidateRepo(known)

	repo.findSeriesCompanionFunc = func(_ context.Context, params SeriesCompanionQuery) (*CrossWeekCompanion, error) {
		return &CrossWeekCompanion{
			ULID:      consolidateCompanionULID,
			Name:      "Weekly Yoga",
			StartDate: now.Add(14 * 24 * time.Hour).Format(time.RFC3339),
			StartTime: "10:00:00",
			VenueName: "Community Centre",
		}, nil
	}

	svc := newConsolidateSvc(repo, 0.8)

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{consolidateRetireULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if !result.IsDuplicate {
		t.Error("expected IsDuplicate=true when cross-week companion found")
	}
	if !result.NeedsReview {
		t.Error("expected NeedsReview=true when cross-week companion found")
	}

	found := false
	for _, w := range result.Warnings {
		if w.Code == "cross_week_series_companion" {
			found = true
			if w.Message == "" {
				t.Error("cross_week_series_companion warning must have a non-empty message")
			}
			if w.Details == nil {
				t.Error("cross_week_series_companion warning must have details")
			}
			if w.Details["companion_ulid"] != consolidateCompanionULID {
				t.Errorf("companion_ulid detail = %v, want %s", w.Details["companion_ulid"], consolidateCompanionULID)
			}
		}
	}
	if !found {
		t.Error("expected cross_week_series_companion warning in result.Warnings")
	}
}

// TestConsolidate_PromotePath_CrossWeekCompanionInRetireList_NotFlagged verifies
// that a companion event that is also being retired in this consolidation does
// NOT trigger a cross_week_series_companion warning.
func TestConsolidate_PromotePath_CrossWeekCompanionInRetireList_NotFlagged(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)

	canon := makeVenueCanonEvent("uuid-canon", consolidateCanonULID, "Weekly Yoga", now)
	known := map[string]*Event{
		consolidateCanonULID:  canon,
		consolidateRetireULID: makePublishedEvent("uuid-retire", consolidateRetireULID, "Old Event"),
	}
	repo := makeConsolidateRepo(known)

	repo.findSeriesCompanionFunc = func(_ context.Context, _ SeriesCompanionQuery) (*CrossWeekCompanion, error) {
		return &CrossWeekCompanion{
			ULID: consolidateRetireULID, // companion is in the retire list
		}, nil
	}

	svc := newConsolidateSvc(repo, 0.8)

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{consolidateRetireULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if result.IsDuplicate {
		t.Error("expected IsDuplicate=false when companion is in retire list")
	}
	if result.NeedsReview {
		t.Error("expected NeedsReview=false when companion is in retire list")
	}

	for _, w := range result.Warnings {
		if w.Code == "cross_week_series_companion" {
			t.Error("cross_week_series_companion warning must not appear for companion in retire list")
		}
	}
}

// TestConsolidate_CreatePath_DedupHashMatch_FlagsAsReview verifies that when a
// newly created canonical event has the same dedup hash as an existing non-retired
// event, the result is flagged for review with an "exact_duplicate" warning (Issue 3).
func TestConsolidate_CreatePath_DedupHashMatch_FlagsAsReview(t *testing.T) {
	ctx := context.Background()

	now := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	existingMatchULID := "01KM1B4HXHQ9VBRZ0CDMPWX8T3"

	knownByULID := map[string]*Event{
		consolidateRetireULID: makePublishedEvent("uuid-retire", consolidateRetireULID, "Old Event"),
	}

	base := makeConsolidateRepo(knownByULID)
	base.getByULIDFunc = func(_ context.Context, ulid string) (*Event, error) {
		if ev, ok := knownByULID[ulid]; ok {
			return ev, nil
		}
		return makePublishedEvent("uuid-new", ulid, "New Canon Event"), nil
	}
	base.createOccurrenceFunc = func(_ context.Context, _ OccurrenceCreateParams) error {
		return nil
	}
	// FindByDedupHash returns an existing event with a different ULID (not the new one,
	// not in the retire list) — should trigger the exact_duplicate warning.
	base.findByDedupHashFunc = func(_ context.Context, _ string, _ bool) (*Event, error) {
		return makePublishedEvent("uuid-existing", existingMatchULID, "New Canon Event"), nil
	}

	custom := &consolidateCreateRepo{
		mockTransactionalRepo: base,
		createFunc: func(_ context.Context, params EventCreateParams) (*Event, error) {
			return &Event{
				ID:             "uuid-new",
				ULID:           params.ULID,
				Name:           params.Name,
				LifecycleState: params.LifecycleState,
			}, nil
		},
	}

	svc := NewAdminService(custom, false, "America/Toronto", config.ValidationConfig{
		AllowTestDomains: true,
	}, consolidateBaseURL, zerolog.Nop())

	input := EventInput{
		Name:        "New Canon Event",
		Description: "A clear description to avoid quality warnings.",
		StartDate:   now.Format(time.RFC3339),
		EndDate:     now.Add(2 * time.Hour).Format(time.RFC3339),
		VirtualLocation: &VirtualLocationInput{
			URL:  "https://example-stream.togather.foundation/new-event",
			Name: "Online Stream",
		},
	}
	result, err := svc.Consolidate(ctx, ConsolidateParams{
		Event:  &input,
		Retire: []string{consolidateRetireULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if !result.IsDuplicate {
		t.Error("expected IsDuplicate=true for exact dedup hash match")
	}
	if !result.NeedsReview {
		t.Error("expected NeedsReview=true for exact dedup hash match")
	}
	exactDupWarnings := 0
	for _, w := range result.Warnings {
		if w.Code == "exact_duplicate" {
			exactDupWarnings++
		}
	}
	if exactDupWarnings != 1 {
		t.Errorf("expected exactly 1 exact_duplicate warning, got %d; warnings: %+v", exactDupWarnings, result.Warnings)
	}
}

// TestConsolidate_CreatePath_DedupHashMatch_RetiredExcluded verifies that when
// the dedup hash matches an event that is in the retire list, no duplicate warning
// is emitted (the admin is explicitly retiring the old event).
func TestConsolidate_CreatePath_DedupHashMatch_RetiredExcluded(t *testing.T) {
	ctx := context.Background()

	now := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)

	knownByULID := map[string]*Event{
		consolidateRetireULID: makePublishedEvent("uuid-retire", consolidateRetireULID, "Old Event"),
	}

	base := makeConsolidateRepo(knownByULID)
	base.getByULIDFunc = func(_ context.Context, ulid string) (*Event, error) {
		if ev, ok := knownByULID[ulid]; ok {
			return ev, nil
		}
		return makePublishedEvent("uuid-new", ulid, "New Canon Event"), nil
	}
	base.createOccurrenceFunc = func(_ context.Context, _ OccurrenceCreateParams) error {
		return nil
	}
	// FindByDedupHash returns the event being retired — should NOT trigger a warning.
	base.findByDedupHashFunc = func(_ context.Context, _ string, _ bool) (*Event, error) {
		return makePublishedEvent("uuid-retire", consolidateRetireULID, "Old Event"), nil
	}

	custom := &consolidateCreateRepo{
		mockTransactionalRepo: base,
		createFunc: func(_ context.Context, params EventCreateParams) (*Event, error) {
			return &Event{
				ID:             "uuid-new",
				ULID:           params.ULID,
				Name:           params.Name,
				LifecycleState: params.LifecycleState,
			}, nil
		},
	}

	svc := NewAdminService(custom, false, "America/Toronto", config.ValidationConfig{
		AllowTestDomains: true,
	}, consolidateBaseURL, zerolog.Nop())

	input := EventInput{
		Name:        "New Canon Event",
		Description: "A clear description to avoid quality warnings.",
		StartDate:   now.Format(time.RFC3339),
		EndDate:     now.Add(2 * time.Hour).Format(time.RFC3339),
		VirtualLocation: &VirtualLocationInput{
			URL:  "https://example-stream.togather.foundation/new-event",
			Name: "Online Stream",
		},
	}
	result, err := svc.Consolidate(ctx, ConsolidateParams{
		Event:  &input,
		Retire: []string{consolidateRetireULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	// No duplicate warning — the matching event is being retired.
	if result.IsDuplicate {
		t.Error("expected IsDuplicate=false when dedup match is in retire list")
	}
	for _, w := range result.Warnings {
		if w.Code == "exact_duplicate" {
			t.Errorf("unexpected exact_duplicate warning when match is being retired: %+v", w)
		}
	}
}

// TestConsolidate_CreatePath_QualityWarnings verifies that quality warnings from
// appendQualityWarnings are applied to the create path (Issue 4). An event without
// a description should always produce a missing_description warning.
func TestConsolidate_CreatePath_QualityWarnings(t *testing.T) {
	ctx := context.Background()

	now := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)

	knownByULID := map[string]*Event{
		consolidateRetireULID: makePublishedEvent("uuid-retire", consolidateRetireULID, "Old Event"),
	}

	base := makeConsolidateRepo(knownByULID)
	base.getByULIDFunc = func(_ context.Context, ulid string) (*Event, error) {
		if ev, ok := knownByULID[ulid]; ok {
			return ev, nil
		}
		return makePublishedEvent("uuid-new", ulid, "New Canon Event"), nil
	}
	base.createOccurrenceFunc = func(_ context.Context, _ OccurrenceCreateParams) error {
		return nil
	}

	custom := &consolidateCreateRepo{
		mockTransactionalRepo: base,
		createFunc: func(_ context.Context, params EventCreateParams) (*Event, error) {
			return &Event{
				ID:             "uuid-new",
				ULID:           params.ULID,
				Name:           params.Name,
				LifecycleState: params.LifecycleState,
			}, nil
		},
	}

	svc := NewAdminService(custom, false, "America/Toronto", config.ValidationConfig{
		AllowTestDomains: true,
	}, consolidateBaseURL, zerolog.Nop())

	// Event with no description — should trigger missing_description quality warning.
	input := EventInput{
		Name:      "New Canon Event",
		StartDate: now.Format(time.RFC3339),
		EndDate:   now.Add(2 * time.Hour).Format(time.RFC3339),
		VirtualLocation: &VirtualLocationInput{
			URL:  "https://example-stream.togather.foundation/new-event",
			Name: "Online Stream",
		},
	}
	result, err := svc.Consolidate(ctx, ConsolidateParams{
		Event:  &input,
		Retire: []string{consolidateRetireULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if !result.NeedsReview {
		t.Error("expected NeedsReview=true for event missing description")
	}
	found := false
	for _, w := range result.Warnings {
		if w.Code == "missing_description" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected missing_description warning; got: %+v", result.Warnings)
	}
}

// ── Bug srv-4hmsu: OriginalPayload / NormalizedPayload must not be nil ────────

// TestConsolidate_PromotePath_NearDup_ReviewEntryPayloadsNotNil verifies that
// when a consolidation triggers a near-duplicate re-check and the canonical
// event is sent to pending_review, CreateReviewQueueEntry is called with
// non-nil OriginalPayload and NormalizedPayload (NOT NULL columns — null values
// cause a 23502 DB error → 500).
func TestConsolidate_PromotePath_NearDup_ReviewEntryPayloadsNotNil(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)

	venueName := "Test Venue"
	canon := &Event{
		ID:               "uuid-canon",
		ULID:             consolidateCanonULID,
		Name:             "Canon Event Near Dup",
		Description:      "A canonical event description.",
		PublicURL:        "https://toronto.togather.foundation/events/" + consolidateCanonULID,
		LifecycleState:   "published",
		PrimaryVenueID:   func() *string { s := "venue-uuid-1"; return &s }(),
		PrimaryVenueName: &venueName,
		Occurrences:      []Occurrence{{StartTime: now}},
	}

	known := map[string]*Event{
		consolidateCanonULID:  canon,
		consolidateRetireULID: makePublishedEvent("uuid-retire", consolidateRetireULID, "Old Event"),
	}
	repo := makeConsolidateRepo(known)

	// FindNearDuplicates returns a genuine third-party near-dup (not the canon
	// itself, not any event in the retire list) above the threshold.
	repo.findNearDuplicatesFunc = func(_ context.Context, _ string, _ time.Time, _ string, _ float64) ([]NearDuplicateCandidate, error) {
		return []NearDuplicateCandidate{
			{ULID: consolidateNearDupULID, Name: "Canon Event Near Dup Copy", Similarity: 0.95},
		}, nil
	}

	// Capture the params passed to CreateReviewQueueEntry.
	var capturedParams ReviewQueueCreateParams
	repo.createReviewQueueEntryFunc = func(_ context.Context, params ReviewQueueCreateParams) (*ReviewQueueEntry, error) {
		capturedParams = params
		return &ReviewQueueEntry{ID: 1}, nil
	}

	svc := newConsolidateSvc(repo, 0.8)

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{consolidateRetireULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if !result.NeedsReview {
		t.Error("expected NeedsReview=true for genuine near-dup")
	}

	// The core assertion: payloads must be non-nil (NOT NULL columns).
	if len(capturedParams.OriginalPayload) == 0 {
		t.Error("CreateReviewQueueEntry called with nil/empty OriginalPayload — will hit DB NOT NULL constraint")
	}
	if len(capturedParams.NormalizedPayload) == 0 {
		t.Error("CreateReviewQueueEntry called with nil/empty NormalizedPayload — will hit DB NOT NULL constraint")
	}

	// Payload must be valid JSON containing at least the event name.
	var payload map[string]any
	if err := json.Unmarshal(capturedParams.OriginalPayload, &payload); err != nil {
		t.Errorf("OriginalPayload is not valid JSON: %v", err)
	}
	if payload["name"] != canon.Name {
		t.Errorf("OriginalPayload.name = %q, want %q", payload["name"], canon.Name)
	}

	// EventStartTime must reflect the canonical event's first occurrence.
	if !capturedParams.EventStartTime.Equal(now) {
		t.Errorf("EventStartTime = %v, want %v", capturedParams.EventStartTime, now)
	}
}

// ── Step 6b: consolidateStripRetiredDupWarnings ───────────────────────────────

// TestConsolidate_StripRetiredDupWarnings_ClearsNearDupWarning verifies that when
// the canonical event has a pending review entry containing a near_duplicate_of_new_event
// warning pointing to the retired event, the SQL atomically strips the warning but a
// non-dup warning (multi_session_likely) survives. The entry stays pending — no merge occurs.
func TestConsolidate_StripRetiredDupWarnings_ClearsNearDupWarning(t *testing.T) {
	ctx := context.Background()

	retiredULID := consolidateRetireULID
	canonULID := consolidateCanonULID

	initialWarnings, _ := json.Marshal([]ValidationWarning{
		{
			Field:   "near_duplicate",
			Code:    "near_duplicate_of_new_event",
			Message: "stale dup warning pointing to retired event",
		},
		{
			Field:   "multi_session",
			Code:    "multi_session_likely",
			Message: "this looks like a multi-session event",
		},
	})

	canonReview := &ReviewQueueEntry{
		ID:                   42,
		Status:               "pending",
		EventULID:            canonULID,
		DuplicateOfEventULID: &retiredULID,
		Warnings:             initialWarnings,
	}

	known := map[string]*Event{
		canonULID:   makePublishedEvent("uuid-canon", canonULID, "Canon Event"),
		retiredULID: makePublishedEvent("uuid-retire", retiredULID, "Old Event"),
	}
	repo := makeConsolidateRepo(known)

	repo.getPendingReviewByEventUlidFunc = func(_ context.Context, ulid string) (*ReviewQueueEntry, error) {
		if ulid == canonULID {
			return canonReview, nil
		}
		return nil, nil
	}

	var stripCalled bool
	repo.stripRetiredDupWarningsFunc = func(_ context.Context, reviewID int, retireULIDs []string) (bool, error) {
		stripCalled = true
		if reviewID != 42 {
			t.Errorf("StripRetiredDupWarnings called with reviewID=%d, want 42", reviewID)
		}
		if len(retireULIDs) != 1 || retireULIDs[0] != retiredULID {
			t.Errorf("StripRetiredDupWarnings called with retireULIDs=%v, want [%s]", retireULIDs, retiredULID)
		}
		return false, nil
	}

	repo.mergeReviewFunc = func(_ context.Context, id int, _ string, _ string) (*ReviewQueueEntry, error) {
		t.Errorf("MergeReview must NOT be called when non-dup warnings survive; called with id=%d", id)
		return nil, nil
	}

	repo.updateReviewQueueEntryFunc = func(_ context.Context, id int, _ ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		t.Errorf("UpdateReviewQueueEntry must NOT be called — SQL handles stripping; called with id=%d", id)
		return nil, nil
	}

	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: canonULID,
		Retire:    []string{retiredULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	if !stripCalled {
		t.Error("StripRetiredDupWarnings must have been called")
	}

	if result.Event != nil && result.Event.LifecycleState == "pending_review" {
		t.Error("canonical lifecycle must not be set to pending_review by the strip helper when non-dup warnings remain")
	}
}

// TestConsolidate_StripRetiredDupWarnings_DismissesIfNoWarningsRemain verifies that
// when the canonical has a pending review with ONLY a near_duplicate_of_new_event
// warning, the SQL strips it and returns warningsEmpty=true → the entry is dismissed
// and the canonical restored to "published".
func TestConsolidate_StripRetiredDupWarnings_DismissesIfNoWarningsRemain(t *testing.T) {
	ctx := context.Background()

	retiredULID := consolidateRetireULID
	canonULID := consolidateCanonULID

	onlyDupWarning, _ := json.Marshal([]ValidationWarning{
		{
			Field:   "near_duplicate",
			Code:    "near_duplicate_of_new_event",
			Message: "stale bare dup warning",
		},
	})

	canonReview := &ReviewQueueEntry{
		ID:                   99,
		Status:               "pending",
		EventULID:            canonULID,
		DuplicateOfEventULID: &retiredULID,
		Warnings:             onlyDupWarning,
	}

	known := map[string]*Event{
		canonULID:   makePublishedEvent("uuid-canon", canonULID, "Canon Event"),
		retiredULID: makePublishedEvent("uuid-retire", retiredULID, "Old Event"),
	}
	repo := makeConsolidateRepo(known)

	repo.getPendingReviewByEventUlidFunc = func(_ context.Context, ulid string) (*ReviewQueueEntry, error) {
		if ulid == canonULID {
			return canonReview, nil
		}
		return nil, nil
	}

	repo.stripRetiredDupWarningsFunc = func(_ context.Context, reviewID int, retireULIDs []string) (bool, error) {
		return true, nil
	}

	// Track ApproveReview calls (used to approve the canonical entry).
	var approveCallIDs []int
	repo.approveReviewFunc = func(_ context.Context, id int, _ string, _ *string) (*ReviewQueueEntry, error) {
		approveCallIDs = append(approveCallIDs, id)
		return &ReviewQueueEntry{ID: id, Status: "approved"}, nil
	}

	var updatedLifecycleState string
	repo.updateEventFunc = func(_ context.Context, _ string, params UpdateEventParams) (*Event, error) {
		if params.LifecycleState != nil {
			updatedLifecycleState = *params.LifecycleState
		}
		return &Event{}, nil
	}

	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: canonULID,
		Retire:    []string{retiredULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	// ApproveReview must have been called with the canonical review entry ID.
	dismissed := false
	for _, id := range approveCallIDs {
		if id == 99 {
			dismissed = true
		}
	}
	if !dismissed {
		t.Errorf("canonical review entry (id=99) must be approved via ApproveReview; calls: %v", approveCallIDs)
	}

	if updatedLifecycleState != "published" {
		t.Errorf("canonical lifecycle must be set to 'published' after full strip; got %q", updatedLifecycleState)
	}

	found := false
	for _, id := range result.ReviewEntriesDismissed {
		if id == 99 {
			found = true
		}
	}
	if !found {
		t.Errorf("review entry id=99 must appear in ReviewEntriesDismissed; got: %v", result.ReviewEntriesDismissed)
	}
}

// TestConsolidate_StripRetiredDupWarnings_NoEntryNoop verifies that when the canonical
// event has no pending review entry, consolidateStripRetiredDupWarnings is a no-op
// and returns no error.
func TestConsolidate_StripRetiredDupWarnings_NoEntryNoop(t *testing.T) {
	ctx := context.Background()

	canonULID := consolidateCanonULID
	retiredULID := consolidateRetireULID

	known := map[string]*Event{
		canonULID:   makePublishedEvent("uuid-canon", canonULID, "Canon Event"),
		retiredULID: makePublishedEvent("uuid-retire", retiredULID, "Old Event"),
	}
	repo := makeConsolidateRepo(known)

	repo.getPendingReviewByEventUlidFunc = func(_ context.Context, _ string) (*ReviewQueueEntry, error) {
		return nil, nil
	}

	repo.stripRetiredDupWarningsFunc = func(_ context.Context, _ int, _ []string) (bool, error) {
		t.Errorf("StripRetiredDupWarnings must NOT be called when canonical has no pending review")
		return false, nil
	}

	repo.mergeReviewFunc = func(_ context.Context, id int, _ string, _ string) (*ReviewQueueEntry, error) {
		t.Errorf("MergeReview must NOT be called when canonical has no pending review; called with id=%d", id)
		return nil, nil
	}

	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: canonULID,
		Retire:    []string{retiredULID},
	})
	if err != nil {
		t.Fatalf("expected success (no-op when no pending review), got: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	// Canonical lifecycle must be unchanged (published).
	if result.Event != nil && result.Event.LifecycleState == "pending_review" {
		t.Error("canonical lifecycle must not change to pending_review when it had no prior pending review entry")
	}
}

// TestConsolidate_StripRetiredDupWarnings_CrossWeekCompanionSurvivesWhenDupOfRetired
// verifies that cross_week_series_companion survives the SQL strip when its companion_ulid
// is NOT retired, while near_duplicate_of_new_event IS stripped. The entry stays pending.
func TestConsolidate_StripRetiredDupWarnings_CrossWeekCompanionSurvivesWhenDupOfRetired(t *testing.T) {
	ctx := context.Background()

	retiredULID := consolidateRetireULID
	canonULID := consolidateCanonULID
	week1ULID := "01TEST00000WEEK1COMPANION0"

	initialWarnings, _ := json.Marshal([]ValidationWarning{
		{
			Field:   "name",
			Code:    "cross_week_series_companion",
			Message: "part of a recurring series",
			Details: map[string]any{
				"companion_ulid": week1ULID,
				"companion_name": "Week 1 Morning Session",
				"companion_date": "2026-03-31",
				"venue_name":     "The Tranzac",
			},
		},
		{
			Field:   "near_duplicate",
			Code:    "near_duplicate_of_new_event",
			Message: "may be near-duplicate of retired event",
		},
	})

	dupULID := retiredULID
	canonReview := &ReviewQueueEntry{
		ID:                   99,
		Status:               "pending",
		EventULID:            canonULID,
		DuplicateOfEventULID: &dupULID,
		Warnings:             initialWarnings,
	}

	known := map[string]*Event{
		canonULID:   makePublishedEvent("uuid-canon", canonULID, "Week 2 Morning"),
		retiredULID: makePublishedEvent("uuid-retire", retiredULID, "Week 2 Afternoon"),
	}
	repo := makeConsolidateRepo(known)

	repo.getPendingReviewByEventUlidFunc = func(_ context.Context, ulid string) (*ReviewQueueEntry, error) {
		if ulid == canonULID {
			return canonReview, nil
		}
		return nil, nil
	}

	var stripCalled bool
	repo.stripRetiredDupWarningsFunc = func(_ context.Context, reviewID int, retireULIDs []string) (bool, error) {
		stripCalled = true
		if reviewID != 99 {
			t.Errorf("StripRetiredDupWarnings called with reviewID=%d, want 99", reviewID)
		}
		if len(retireULIDs) != 1 || retireULIDs[0] != retiredULID {
			t.Errorf("StripRetiredDupWarnings called with retireULIDs=%v, want [%s]", retireULIDs, retiredULID)
		}
		return false, nil
	}

	repo.mergeReviewFunc = func(_ context.Context, id int, _ string, _ string) (*ReviewQueueEntry, error) {
		t.Errorf("MergeReview must NOT be called: cross_week_series_companion warning should survive; id=%d", id)
		return nil, nil
	}

	repo.updateReviewQueueEntryFunc = func(_ context.Context, id int, _ ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		t.Errorf("UpdateReviewQueueEntry must NOT be called — SQL handles stripping; called with id=%d", id)
		return nil, nil
	}

	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: canonULID,
		Retire:    []string{retiredULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	if !stripCalled {
		t.Error("StripRetiredDupWarnings must have been called")
	}
}

// TestConsolidate_PostRetirementSeriesCheck_ReplacesStaleCanonicalCompanion verifies
// that after the retire list is applied, the canonical's cross_week_series_companion
// warning is recomputed against the surviving events instead of continuing to point at
// the just-retired same-day duplicate.
func TestConsolidate_PostRetirementSeriesCheck_ReplacesStaleCanonicalCompanion(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 3, 31, 10, 0, 0, 0, time.UTC)
	week2ULID := "01KM1B4HXH4WEEK2SURVIVOR001"
	staleRetiredULID := consolidateRetireULID

	venueID := "venue-uuid-1"
	venueName := "Pottery Studio"
	canon := &Event{
		ID:               "uuid-canon",
		ULID:             consolidateCanonULID,
		Name:             "RS-11 Pottery Studio",
		Description:      "Morning event",
		PublicURL:        "https://example.com/week1",
		LifecycleState:   "pending_review",
		PrimaryVenueID:   &venueID,
		PrimaryVenueName: &venueName,
		Occurrences:      []Occurrence{{StartTime: now}},
	}
	retired := &Event{
		ID:             "uuid-retire",
		ULID:           staleRetiredULID,
		Name:           "RS-11 Pottery Studio - Afternoon Session",
		LifecycleState: "pending_review",
	}

	staleWarnings, _ := json.Marshal([]ValidationWarning{{
		Field:   "name",
		Code:    "cross_week_series_companion",
		Message: "stale warning",
		Details: map[string]any{
			"companion_ulid": staleRetiredULID,
			"companion_name": retired.Name,
			"companion_date": "2026-04-07",
			"companion_time": "10:00:00",
			"venue_name":     venueName,
		},
	}})
	canonReview := &ReviewQueueEntry{
		ID:        41,
		Status:    "pending",
		EventULID: consolidateCanonULID,
		Warnings:  staleWarnings,
	}

	repo := makeConsolidateRepo(map[string]*Event{
		consolidateCanonULID: canon,
		staleRetiredULID:     retired,
		week2ULID:            makePublishedEvent("uuid-week2", week2ULID, "RS-11 Pottery Studio"),
	})
	repo.findSeriesCompanionFunc = func(_ context.Context, params SeriesCompanionQuery) (*CrossWeekCompanion, error) {
		if params.ExcludeULID != consolidateCanonULID {
			t.Fatalf("ExcludeULID = %q, want %q", params.ExcludeULID, consolidateCanonULID)
		}
		return &CrossWeekCompanion{
			ULID:      week2ULID,
			Name:      "RS-11 Pottery Studio",
			StartDate: "2026-04-07",
			StartTime: "06:00:00",
			VenueName: venueName,
		}, nil
	}
	repo.getPendingReviewByEventUlidFunc = func(_ context.Context, ulid string) (*ReviewQueueEntry, error) {
		if ulid == consolidateCanonULID {
			return canonReview, nil
		}
		return nil, nil
	}
	var stripReviewID int
	var stripRetireULIDs []string
	repo.stripRetiredDupWarningsFunc = func(_ context.Context, reviewID int, retireULIDs []string) (bool, error) {
		stripReviewID = reviewID
		stripRetireULIDs = retireULIDs
		return false, nil
	}

	var updatedWarningsJSON []byte
	repo.updateReviewQueueEntryFunc = func(_ context.Context, id int, params ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		if id == canonReview.ID && params.Warnings != nil {
			updatedWarningsJSON = *params.Warnings
		}
		return &ReviewQueueEntry{ID: id}, nil
	}

	svc := newConsolidateSvc(repo, 0.4)
	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{staleRetiredULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if !result.NeedsReview {
		t.Fatal("expected NeedsReview=true after surviving week companion found")
	}
	if stripReviewID != canonReview.ID {
		t.Errorf("StripRetiredDupWarnings called with reviewID=%d, want %d", stripReviewID, canonReview.ID)
	}
	if len(stripRetireULIDs) != 1 || stripRetireULIDs[0] != staleRetiredULID {
		t.Errorf("StripRetiredDupWarnings called with retireULIDs=%v, want [%s]", stripRetireULIDs, staleRetiredULID)
	}
	var found bool
	for _, w := range result.Warnings {
		if w.Code == "cross_week_series_companion" {
			found = true
			if got := w.Details["companion_ulid"]; got != week2ULID {
				t.Fatalf("companion_ulid = %v, want %s", got, week2ULID)
			}
		}
	}
	if !found {
		t.Fatal("expected recomputed cross_week_series_companion warning")
	}
	if updatedWarningsJSON == nil {
		t.Fatal("expected canonical review warnings to be updated")
	}
	var updated []ValidationWarning
	if err := json.Unmarshal(updatedWarningsJSON, &updated); err != nil {
		t.Fatalf("unmarshal updated warnings: %v", err)
	}
	if len(updated) != 1 || updated[0].Code != "cross_week_series_companion" {
		t.Fatalf("updated warnings = %+v, want one cross_week_series_companion", updated)
	}
	if got := updated[0].Details["companion_ulid"]; got != week2ULID {
		t.Fatalf("updated companion_ulid = %v, want %s", got, week2ULID)
	}
}

// TestConsolidate_PostRetirementSeriesCheck_UpsertsCompanionReview verifies that
// a second same-day consolidation backfills or refreshes the surviving companion's
// pending review entry so both week-level canonicals point at each other.
func TestConsolidate_PostRetirementSeriesCheck_UpsertsCompanionReview(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 4, 7, 6, 0, 0, 0, time.UTC)
	week1ULID := "01KM1B4HXH4WEEK1SURVIVOR001"
	week2RetiredULID := consolidateRetireULID
	venueID := "venue-uuid-1"
	venueName := "Pottery Studio"

	canon := &Event{
		ID:               "uuid-week2",
		ULID:             consolidateCanonULID,
		Name:             "RS-11 Pottery Studio",
		Description:      "Week 2 morning",
		PublicURL:        "https://example.com/week2",
		LifecycleState:   "published",
		PrimaryVenueID:   &venueID,
		PrimaryVenueName: &venueName,
		Occurrences:      []Occurrence{{StartTime: now}},
	}
	retired := &Event{ID: "uuid-retire", ULID: week2RetiredULID, Name: "Week 2 afternoon", LifecycleState: "pending_review"}
	week1 := &Event{
		ID:               "uuid-week1",
		ULID:             week1ULID,
		Name:             "RS-11 Pottery Studio",
		Description:      "Week 1 morning",
		PublicURL:        "https://example.com/week1",
		LifecycleState:   "pending_review",
		PrimaryVenueID:   &venueID,
		PrimaryVenueName: &venueName,
		Occurrences:      []Occurrence{{StartTime: now.Add(-7 * 24 * time.Hour)}},
	}

	week1ReviewWarnings, _ := json.Marshal([]ValidationWarning{{
		Field:   "name",
		Code:    "cross_week_series_companion",
		Message: "old weekly pairing",
		Details: map[string]any{
			"companion_ulid": "01KM1B4HXHOLDRETIRE000001",
			"companion_name": "Week 1 old same-day pair",
			"companion_date": "2026-03-31",
			"companion_time": "10:00:00",
			"venue_name":     venueName,
		},
	}})
	week1Review := &ReviewQueueEntry{ID: 52, Status: "pending", EventULID: week1ULID, Warnings: week1ReviewWarnings}

	repo := makeConsolidateRepo(map[string]*Event{
		consolidateCanonULID: canon,
		week2RetiredULID:     retired,
		week1ULID:            week1,
	})
	repo.findSeriesCompanionFunc = func(_ context.Context, params SeriesCompanionQuery) (*CrossWeekCompanion, error) {
		if params.ExcludeULID != consolidateCanonULID {
			return nil, nil
		}
		return &CrossWeekCompanion{
			ULID:      week1ULID,
			Name:      week1.Name,
			StartDate: "2026-03-31",
			StartTime: "06:00:00",
			VenueName: venueName,
		}, nil
	}
	repo.getPendingReviewByEventUlidFunc = func(_ context.Context, ulid string) (*ReviewQueueEntry, error) {
		switch ulid {
		case consolidateCanonULID:
			return nil, nil
		case week1ULID:
			return week1Review, nil
		default:
			return nil, nil
		}
	}
	repo.getReviewByEventUlidFunc = func(_ context.Context, ulid string) (*ReviewQueueEntry, error) {
		if ulid == week1ULID {
			return week1Review, nil
		}
		return nil, nil
	}
	var stripReviewID int
	var stripRetireULIDs []string
	repo.stripRetiredDupWarningsFunc = func(_ context.Context, reviewID int, retireULIDs []string) (bool, error) {
		stripReviewID = reviewID
		stripRetireULIDs = retireULIDs
		return false, nil
	}

	var companionUpdatedWarnings []byte
	repo.updateReviewQueueEntryFunc = func(_ context.Context, id int, params ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		if id == week1Review.ID && params.Warnings != nil {
			companionUpdatedWarnings = *params.Warnings
		}
		return &ReviewQueueEntry{ID: id}, nil
	}

	svc := newConsolidateSvc(repo, 0.4)
	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{week2RetiredULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if !result.NeedsReview {
		t.Fatal("expected week2 canonical to need review after finding week1 companion")
	}
	_ = stripReviewID
	_ = stripRetireULIDs
	if companionUpdatedWarnings == nil {
		t.Fatal("expected week1 companion review entry to be refreshed")
	}
	var updated []ValidationWarning
	if err := json.Unmarshal(companionUpdatedWarnings, &updated); err != nil {
		t.Fatalf("unmarshal week1 updated warnings: %v", err)
	}
	var found bool
	for _, w := range updated {
		if w.Code == "cross_week_series_companion" {
			found = true
			if got := w.Details["companion_ulid"]; got != consolidateCanonULID {
				t.Fatalf("week1 companion_ulid = %v, want %s", got, consolidateCanonULID)
			}
		}
	}
	if !found {
		t.Fatal("expected week1 review entry to contain cross_week_series_companion")
	}
}

// ── Companion review idempotency (event_review_queue.event_id UNIQUE) ─────────

// consolidateCompanionReviewedULID is the ULID of a companion event that already
// has a non-pending review row in the tests below.
const consolidateCompanionReviewedULID = "01KM1B4HXH4WEEK1APPROVED01"

// TestConsolidate_PostRetirementSeriesCheck_MergesIntoApprovedCompanionReview
// verifies that a companion whose review row is already approved does not get a
// second row inserted (which would violate the UNIQUE constraint on
// event_review_queue.event_id and fail the whole consolidation with 23505).
// The cross-week warning must be merged into the existing row, its status must
// stay approved, and the companion's lifecycle must not be flipped to
// pending_review.
func TestConsolidate_PostRetirementSeriesCheck_MergesIntoApprovedCompanionReview(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 4, 7, 6, 0, 0, 0, time.UTC)
	companionULID := consolidateCompanionReviewedULID
	retiredULID := consolidateRetireULID
	venueID := "venue-uuid-1"
	venueName := "Pottery Studio"

	canon := &Event{
		ID:               "uuid-canon",
		ULID:             consolidateCanonULID,
		Name:             "RS-11 Pottery Studio",
		Description:      "Week 2 morning",
		PublicURL:        "https://example.com/week2",
		LifecycleState:   "published",
		PrimaryVenueID:   &venueID,
		PrimaryVenueName: &venueName,
		Occurrences:      []Occurrence{{StartTime: now}},
	}
	companion := &Event{
		ID:             "uuid-companion",
		ULID:           companionULID,
		Name:           "RS-11 Pottery Studio",
		Description:    "Week 1 morning",
		LifecycleState: "published",
		PrimaryVenueID: &venueID,
		Occurrences:    []Occurrence{{StartTime: now.Add(-7 * 24 * time.Hour)}},
	}

	approvedReview := &ReviewQueueEntry{
		ID:        61,
		Status:    "approved",
		EventID:   companion.ID,
		EventULID: companionULID,
		Warnings:  []byte(`[{"field":"name","code":"potential_duplicate","message":"old dup"}]`),
	}

	repo := makeConsolidateRepo(map[string]*Event{
		consolidateCanonULID: canon,
		retiredULID:          makePublishedEvent("uuid-retire", retiredULID, "Week 2 afternoon"),
		companionULID:        companion,
	})
	repo.findSeriesCompanionFunc = func(_ context.Context, params SeriesCompanionQuery) (*CrossWeekCompanion, error) {
		if params.ExcludeULID != consolidateCanonULID {
			return nil, nil
		}
		return &CrossWeekCompanion{
			ULID:      companionULID,
			Name:      companion.Name,
			StartDate: "2026-03-31",
			StartTime: "06:00:00",
			VenueName: venueName,
		}, nil
	}
	repo.getPendingReviewByEventUlidFunc = func(_ context.Context, _ string) (*ReviewQueueEntry, error) {
		return nil, nil
	}
	repo.getReviewByEventUlidFunc = func(_ context.Context, ulid string) (*ReviewQueueEntry, error) {
		if ulid == companionULID {
			return approvedReview, nil
		}
		return nil, nil
	}

	repo.createReviewQueueEntryFunc = func(_ context.Context, params ReviewQueueCreateParams) (*ReviewQueueEntry, error) {
		if params.EventID == companion.ID {
			t.Errorf("CreateReviewQueueEntry must NOT be called for an already-reviewed companion (event_id=%s); got unique-constraint violation in production", params.EventID)
		}
		return &ReviewQueueEntry{}, nil
	}
	repo.updateEventFunc = func(_ context.Context, ulid string, params UpdateEventParams) (*Event, error) {
		if ulid == companionULID && params.LifecycleState != nil {
			t.Errorf("companion lifecycle must not change when merging into an already-reviewed row; got %q", *params.LifecycleState)
		}
		return &Event{ULID: ulid}, nil
	}

	var updatedReviewID int
	var updatedWarnings []byte
	repo.updateReviewQueueEntryFunc = func(_ context.Context, id int, params ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		if id == approvedReview.ID {
			updatedReviewID = id
			if params.Warnings != nil {
				updatedWarnings = *params.Warnings
			}
		}
		return &ReviewQueueEntry{ID: id}, nil
	}

	svc := newConsolidateSvc(repo, 0.4)
	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{retiredULID},
	})
	if err != nil {
		t.Fatalf("expected success merging into approved companion review, got: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if updatedReviewID != approvedReview.ID {
		t.Fatalf("UpdateReviewQueueEntry called with id=%d, want approved row id=%d", updatedReviewID, approvedReview.ID)
	}
	if updatedWarnings == nil {
		t.Fatal("expected cross-week warning to be merged into the approved review row")
	}
	var merged []ValidationWarning
	if err := json.Unmarshal(updatedWarnings, &merged); err != nil {
		t.Fatalf("unmarshal merged warnings: %v", err)
	}
	var foundCrossWeek, keptOld bool
	for _, w := range merged {
		switch w.Code {
		case "cross_week_series_companion":
			foundCrossWeek = true
			if got := w.Details["companion_ulid"]; got != consolidateCanonULID {
				t.Errorf("companion_ulid = %v, want %s", got, consolidateCanonULID)
			}
		case "potential_duplicate":
			keptOld = true
		}
	}
	if !foundCrossWeek {
		t.Error("merged warnings missing cross_week_series_companion")
	}
	if !keptOld {
		t.Error("merge must preserve the existing non-cross-week warnings on the approved row")
	}
}

// TestConsolidate_PostRetirementSeriesCheck_MergesIntoPendingCompanionReview
// verifies the pending-row path still merges the cross-week warning rather than
// inserting a second row.
func TestConsolidate_PostRetirementSeriesCheck_MergesIntoPendingCompanionReview(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 4, 7, 6, 0, 0, 0, time.UTC)
	companionULID := consolidateCompanionULID
	retiredULID := consolidateRetireULID
	venueID := "venue-uuid-1"
	venueName := "Pottery Studio"

	canon := &Event{
		ID:               "uuid-canon",
		ULID:             consolidateCanonULID,
		Name:             "RS-11 Pottery Studio",
		Description:      "Week 2 morning",
		LifecycleState:   "published",
		PrimaryVenueID:   &venueID,
		PrimaryVenueName: &venueName,
		Occurrences:      []Occurrence{{StartTime: now}},
	}
	pendingReview := &ReviewQueueEntry{
		ID:        62,
		Status:    "pending",
		EventULID: companionULID,
		Warnings:  []byte(`[]`),
	}

	repo := makeConsolidateRepo(map[string]*Event{
		consolidateCanonULID: canon,
		retiredULID:          makePublishedEvent("uuid-retire", retiredULID, "Week 2 afternoon"),
		companionULID:        makePublishedEvent("uuid-companion", companionULID, "RS-11 Pottery Studio"),
	})
	repo.findSeriesCompanionFunc = func(_ context.Context, _ SeriesCompanionQuery) (*CrossWeekCompanion, error) {
		return &CrossWeekCompanion{
			ULID:      companionULID,
			Name:      "RS-11 Pottery Studio",
			StartDate: "2026-03-31",
			StartTime: "06:00:00",
			VenueName: venueName,
		}, nil
	}
	repo.getPendingReviewByEventUlidFunc = func(_ context.Context, ulid string) (*ReviewQueueEntry, error) {
		// Real behaviour: a pending row is returned by both lookups.
		if ulid == companionULID {
			return pendingReview, nil
		}
		return nil, nil
	}
	repo.getReviewByEventUlidFunc = func(_ context.Context, ulid string) (*ReviewQueueEntry, error) {
		if ulid == companionULID {
			return pendingReview, nil
		}
		return nil, nil
	}
	repo.createReviewQueueEntryFunc = func(_ context.Context, params ReviewQueueCreateParams) (*ReviewQueueEntry, error) {
		if params.EventID == "uuid-companion" {
			t.Errorf("CreateReviewQueueEntry must NOT be called when a pending companion review exists (event_id=%s)", params.EventID)
		}
		return &ReviewQueueEntry{}, nil
	}

	var updatedReviewID int
	repo.updateReviewQueueEntryFunc = func(_ context.Context, id int, params ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		if id == pendingReview.ID {
			updatedReviewID = id
			if params.Warnings == nil {
				t.Error("expected warnings to be updated on the pending companion review")
			}
		}
		return &ReviewQueueEntry{ID: id}, nil
	}

	svc := newConsolidateSvc(repo, 0.4)
	if _, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{retiredULID},
	}); err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if updatedReviewID != pendingReview.ID {
		t.Errorf("UpdateReviewQueueEntry called with id=%d, want pending row id=%d", updatedReviewID, pendingReview.ID)
	}
}

// TestConsolidate_PostRetirementSeriesCheck_CreatesCompanionReviewWhenNone
// verifies the no-row path still creates a review entry and flips a published
// companion to pending_review.
func TestConsolidate_PostRetirementSeriesCheck_CreatesCompanionReviewWhenNone(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 4, 7, 6, 0, 0, 0, time.UTC)
	companionULID := consolidateCompanionULID
	retiredULID := consolidateRetireULID
	venueID := "venue-uuid-1"
	venueName := "Pottery Studio"

	canon := &Event{
		ID:               "uuid-canon",
		ULID:             consolidateCanonULID,
		Name:             "RS-11 Pottery Studio",
		Description:      "Week 2 morning",
		LifecycleState:   "published",
		PrimaryVenueID:   &venueID,
		PrimaryVenueName: &venueName,
		Occurrences:      []Occurrence{{StartTime: now}},
	}

	repo := makeConsolidateRepo(map[string]*Event{
		consolidateCanonULID: canon,
		retiredULID:          makePublishedEvent("uuid-retire", retiredULID, "Week 2 afternoon"),
		companionULID:        makePublishedEvent("uuid-companion", companionULID, "RS-11 Pottery Studio"),
	})
	repo.findSeriesCompanionFunc = func(_ context.Context, _ SeriesCompanionQuery) (*CrossWeekCompanion, error) {
		return &CrossWeekCompanion{
			ULID:      companionULID,
			Name:      "RS-11 Pottery Studio",
			StartDate: "2026-03-31",
			StartTime: "06:00:00",
			VenueName: venueName,
		}, nil
	}
	repo.getPendingReviewByEventUlidFunc = func(_ context.Context, _ string) (*ReviewQueueEntry, error) {
		return nil, nil
	}
	repo.getReviewByEventUlidFunc = func(_ context.Context, _ string) (*ReviewQueueEntry, error) {
		return nil, nil
	}

	var createdEventIDs []string
	repo.createReviewQueueEntryFunc = func(_ context.Context, params ReviewQueueCreateParams) (*ReviewQueueEntry, error) {
		createdEventIDs = append(createdEventIDs, params.EventID)
		return &ReviewQueueEntry{ID: 70, Status: "pending"}, nil
	}
	var lifecycleState string
	repo.updateEventFunc = func(_ context.Context, ulid string, params UpdateEventParams) (*Event, error) {
		if ulid == companionULID && params.LifecycleState != nil {
			lifecycleState = *params.LifecycleState
		}
		return &Event{ULID: ulid}, nil
	}

	svc := newConsolidateSvc(repo, 0.4)
	if _, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{retiredULID},
	}); err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if !slices.Contains(createdEventIDs, "uuid-companion") {
		t.Errorf("CreateReviewQueueEntry calls %v missing the companion event uuid-companion", createdEventIDs)
	}
	if lifecycleState != "pending_review" {
		t.Errorf("companion lifecycle = %q, want pending_review", lifecycleState)
	}
}

// ── TransferOccurrences ───────────────────────────────────────────────────────

// TestConsolidate_TransferOccurrences_CopiesOccurrenceToCanonical verifies that
// when TransferOccurrences=true, the retired event's occurrence is copied to the
// canonical and the retired event's occurrences are deleted.
func TestConsolidate_TransferOccurrences_CopiesOccurrenceToCanonical(t *testing.T) {
	ctx := context.Background()

	occStart := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second)
	retiredVenueID := "venue-uuid-retired"

	retiredEvent := &Event{
		ID:             "uuid-retire",
		ULID:           consolidateRetireULID,
		Name:           "Old Event",
		LifecycleState: "published",
		Occurrences: []Occurrence{
			{
				ID:        "occ-uuid-1",
				StartTime: occStart,
				Timezone:  "America/Vancouver",
				IsAllDay:  true,
				VenueID:   &retiredVenueID,
			},
		},
	}
	canonEvent := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canon Event")

	known := map[string]*Event{
		consolidateCanonULID:  canonEvent,
		consolidateRetireULID: retiredEvent,
	}
	repo := makeConsolidateRepo(known)

	// No overlap.
	repo.checkOccurrenceOverlapFunc = func(_ context.Context, _ string, _ time.Time, _ *time.Time) (bool, error) {
		return false, nil
	}

	var capturedCreateParams OccurrenceCreateParams
	repo.createOccurrenceFunc = func(_ context.Context, params OccurrenceCreateParams) error {
		capturedCreateParams = params
		return nil
	}

	var deletedEventULID string
	repo.deleteOccurrencesByEventULIDFunc = func(_ context.Context, ulid string) error {
		deletedEventULID = ulid
		return nil
	}

	svc := newConsolidateSvc(repo, 0.4)

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID:           consolidateCanonULID,
		Retire:              []string{consolidateRetireULID},
		TransferOccurrences: true,
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	// Occurrence must have been created on the canonical.
	if capturedCreateParams.EventID != canonEvent.ID {
		t.Errorf("CreateOccurrence must target canonical event ID %q, got %q", canonEvent.ID, capturedCreateParams.EventID)
	}
	if !capturedCreateParams.StartTime.Equal(occStart) {
		t.Errorf("CreateOccurrence start time mismatch: got %v, want %v", capturedCreateParams.StartTime, occStart)
	}
	if capturedCreateParams.Timezone != "America/Vancouver" {
		t.Errorf("CreateOccurrence timezone mismatch: got %q, want %q", capturedCreateParams.Timezone, "America/Vancouver")
	}
	if capturedCreateParams.VenueID == nil || *capturedCreateParams.VenueID != retiredVenueID {
		t.Errorf("CreateOccurrence venue ID mismatch: got %v, want %q", capturedCreateParams.VenueID, retiredVenueID)
	}
	// The all-day marker must survive the transfer, otherwise a date-only event
	// becomes a timed midnight row on the canonical.
	if !capturedCreateParams.IsAllDay {
		t.Error("CreateOccurrence must carry IsAllDay=true from the source occurrence")
	}

	// DeleteOccurrencesByEventULID must be called for the retired event.
	if deletedEventULID != consolidateRetireULID {
		t.Errorf("DeleteOccurrencesByEventULID must be called with retired ULID %q, got %q", consolidateRetireULID, deletedEventULID)
	}

	// Committed.
	if !repo.commitCalled {
		t.Error("Commit must be called on success")
	}
}

func TestConsolidate_TransferOccurrences_ReusesExactSlots(t *testing.T) {
	canonical := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canon Event")
	existing := canonical.Occurrences[0]
	newSlot := existing
	newSlot.StartTime = existing.StartTime.Add(7 * 24 * time.Hour)
	first := makePublishedEvent("uuid-retire", consolidateRetireULID, "First Event")
	first.Occurrences = []Occurrence{existing, newSlot}
	second := makePublishedEvent("uuid-retire-2", consolidateRetire2, "Second Event")
	second.Occurrences = []Occurrence{newSlot}
	repo := makeConsolidateRepo(map[string]*Event{
		canonical.ULID: canonical, first.ULID: first, second.ULID: second,
	})
	starts := []time.Time{existing.StartTime}
	repo.checkOccurrenceOverlapFunc = func(_ context.Context, _ string, start time.Time, _ *time.Time) (bool, error) {
		return slices.ContainsFunc(starts, start.Equal), nil
	}
	repo.createOccurrenceFunc = func(_ context.Context, occurrence OccurrenceCreateParams) error {
		starts = append(starts, occurrence.StartTime)
		return nil
	}

	result, err := newConsolidateSvc(repo, 0.4).Consolidate(t.Context(), ConsolidateParams{
		EventULID: canonical.ULID, Retire: []string{first.ULID, second.ULID}, TransferOccurrences: true,
	})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{first.ULID, second.ULID}, result.Retired)
	require.Equal(t, []time.Time{existing.StartTime, newSlot.StartTime}, starts)
}

// TestConsolidate_TransferOccurrences_409OnOverlap verifies that when
// TransferOccurrences=true and a retired event's occurrence overlaps an
// existing canonical occurrence, ErrOccurrenceOverlap is returned and the
// transaction is rolled back.
func TestConsolidate_TransferOccurrences_409OnOverlap(t *testing.T) {
	ctx := context.Background()

	occStart := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second)

	retiredEvent := &Event{
		ID:             "uuid-retire",
		ULID:           consolidateRetireULID,
		Name:           "Old Event",
		LifecycleState: "published",
		Occurrences: []Occurrence{
			{
				ID:        "occ-uuid-1",
				StartTime: occStart,
				Timezone:  "America/Toronto",
			},
		},
	}
	canonEvent := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canon Event")

	known := map[string]*Event{
		consolidateCanonULID:  canonEvent,
		consolidateRetireULID: retiredEvent,
	}
	repo := makeConsolidateRepo(known)

	// Overlap detected.
	repo.checkOccurrenceOverlapFunc = func(_ context.Context, _ string, _ time.Time, _ *time.Time) (bool, error) {
		return true, nil
	}

	svc := newConsolidateSvc(repo, 0.4)

	_, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID:           consolidateCanonULID,
		Retire:              []string{consolidateRetireULID},
		TransferOccurrences: true,
	})
	if err == nil {
		t.Fatal("expected ErrOccurrenceOverlap, got nil")
	}
	if !errors.Is(err, ErrOccurrenceOverlap) {
		t.Errorf("expected ErrOccurrenceOverlap, got: %v", err)
	}
	// Transaction must not be committed.
	if repo.commitCalled {
		t.Error("Commit must not be called when occurrence overlap is detected")
	}
}

// TestConsolidate_NoTransfer_DoesNotCopyOccurrences verifies that when
// TransferOccurrences=false (default), no CreateOccurrence call is made,
// even if the retired event has occurrences.
func TestConsolidate_NoTransfer_DoesNotCopyOccurrences(t *testing.T) {
	ctx := context.Background()

	occStart := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second)

	retiredEvent := &Event{
		ID:             "uuid-retire",
		ULID:           consolidateRetireULID,
		Name:           "Old Event",
		LifecycleState: "published",
		Occurrences: []Occurrence{
			{
				ID:        "occ-uuid-1",
				StartTime: occStart,
				Timezone:  "America/Toronto",
			},
		},
	}
	canonEvent := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canon Event")

	known := map[string]*Event{
		consolidateCanonULID:  canonEvent,
		consolidateRetireULID: retiredEvent,
	}
	repo := makeConsolidateRepo(known)

	createCalled := false
	repo.createOccurrenceFunc = func(_ context.Context, _ OccurrenceCreateParams) error {
		createCalled = true
		return nil
	}

	svc := newConsolidateSvc(repo, 0.4)

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID:           consolidateCanonULID,
		Retire:              []string{consolidateRetireULID},
		TransferOccurrences: false, // default — no occurrence transfer
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if createCalled {
		t.Error("CreateOccurrence must not be called when TransferOccurrences=false")
	}
	if !repo.commitCalled {
		t.Error("Commit must be called on success")
	}
}

// ---------------------------------------------------------------------------
// Regression tests for srv-2snn7: FindSeriesCompanion must not poison tx
// ---------------------------------------------------------------------------

// TestConsolidate_FindSeriesCompanionErrorDoesNotPoisonTx is the direct
// regression test for the "tx is closed" bug (srv-2snn7).
//
// Before the fix, FindSeriesCompanion called r.Rollback on any scan error,
// poisoning the caller's transaction. Subsequent operations (e.g.
// SoftDeleteEvent) then returned "tx is closed".
//
// This test simulates the scan error and verifies:
// 1. Consolidate still succeeds (FindSeriesCompanion errors are non-fatal).
// 2. SoftDeleteEvent is reached — the transaction is NOT poisoned.
// 3. Commit is called.
func TestConsolidate_FindSeriesCompanionErrorDoesNotPoisonTx(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)

	canon := makeVenueCanonEvent("uuid-canon", consolidateCanonULID, "Jazz Jam Session", now)
	known := map[string]*Event{
		consolidateCanonULID:  canon,
		consolidateRetireULID: makePublishedEvent("uuid-retire", consolidateRetireULID, "Jazz Jam Session"),
	}
	repo := makeConsolidateRepo(known)

	// Simulate a pgx scan error (e.g. timestamptz scanned into string).
	repo.findSeriesCompanionFunc = func(_ context.Context, _ SeriesCompanionQuery) (*CrossWeekCompanion, error) {
		return nil, errors.New("simulated pgx scan error")
	}

	softDeleteCalled := false
	repo.softDeleteEventFunc = func(_ context.Context, _, _ string) error {
		softDeleteCalled = true
		return nil
	}

	svc := newConsolidateSvc(repo, 0.4)
	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{consolidateRetireULID},
	})

	if err != nil {
		t.Fatalf("expected success (FindSeriesCompanion error is non-fatal), got: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if !softDeleteCalled {
		t.Error("SoftDeleteEvent must be called — tx must not be poisoned by FindSeriesCompanion error")
	}
	if !repo.commitCalled {
		t.Error("Commit must be called on overall success")
	}
}

// ── EventPatch atomicity tests ────────────────────────────────────────────────

// TestConsolidate_PromotePath_WithEventPatch_AppliedInTransaction verifies that
// when event is supplied alongside event_ulid, UpdateEvent is called inside the
// transaction and the result reflects the patched name.
func TestConsolidate_PromotePath_WithEventPatch_AppliedInTransaction(t *testing.T) {
	ctx := context.Background()

	patchedName := "RS-11 Pottery Studio"
	known := map[string]*Event{
		consolidateCanonULID:  makePublishedEvent("uuid-canon", consolidateCanonULID, "RS-11 Pottery Studio — Morning Session"),
		consolidateRetireULID: makePublishedEvent("uuid-retire", consolidateRetireULID, "RS-11 Pottery Studio — Afternoon Session"),
	}
	repo := makeConsolidateRepo(known)

	updateEventCalled := false
	repo.updateEventFunc = func(_ context.Context, ulid string, params UpdateEventParams) (*Event, error) {
		if ulid != consolidateCanonULID {
			t.Errorf("UpdateEvent called with wrong ULID: got %s, want %s", ulid, consolidateCanonULID)
		}
		if params.Name == nil || *params.Name != patchedName {
			t.Errorf("UpdateEvent called with wrong Name: got %v, want %q", params.Name, patchedName)
		}
		updateEventCalled = true
		// Update the stored event so GetByULID returns the patched version.
		known[ulid].Name = patchedName
		return known[ulid], nil
	}
	// Also need to override GetByULID to return from known map.
	repo.getByULIDFunc = func(_ context.Context, ulid string) (*Event, error) {
		if ev, ok := known[ulid]; ok {
			return ev, nil
		}
		return nil, ErrNotFound
	}

	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Event:     &EventInput{Name: patchedName},
		Retire:    []string{consolidateRetireULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if !updateEventCalled {
		t.Error("expected UpdateEvent to be called for the event patch, but it was not")
	}
	if result.Event == nil || result.Event.Name != patchedName {
		t.Errorf("expected result.Event.Name=%q, got: %+v", patchedName, result.Event)
	}
	if !repo.commitCalled {
		t.Error("Commit must be called on success")
	}
}

// TestConsolidate_PromotePath_WithEventPatch_RefreshesReviewPayload verifies that
// when event is supplied alongside event_ulid and the canonical already has a pending
// review queue entry, UpdateReviewQueueEntry is called with a payload that contains
// the post-patch name (not the original stale name).
func TestConsolidate_PromotePath_WithEventPatch_RefreshesReviewPayload(t *testing.T) {
	ctx := context.Background()

	patchedName := "RS-11 Pottery Studio"
	originalName := "RS-11 Pottery Studio — Morning Session"

	known := map[string]*Event{
		consolidateCanonULID:  makePublishedEvent("uuid-canon", consolidateCanonULID, originalName),
		consolidateRetireULID: makePublishedEvent("uuid-retire", consolidateRetireULID, "RS-11 Pottery Studio — Afternoon Session"),
	}
	repo := makeConsolidateRepo(known)

	// UpdateEvent applies the patch and updates the stored event.
	repo.updateEventFunc = func(_ context.Context, ulid string, params UpdateEventParams) (*Event, error) {
		if params.Name != nil {
			known[ulid].Name = *params.Name
		}
		return known[ulid], nil
	}
	// Also need to override GetByULID to return from known map.
	repo.getByULIDFunc = func(_ context.Context, ulid string) (*Event, error) {
		if ev, ok := known[ulid]; ok {
			return ev, nil
		}
		return nil, ErrNotFound
	}

	// Canonical already has a pending review entry (the RS-11 morning session scenario).
	existingReviewID := 77
	repo.getPendingReviewByEventUlidFunc = func(_ context.Context, ulid string) (*ReviewQueueEntry, error) {
		if ulid == consolidateCanonULID {
			return &ReviewQueueEntry{ID: existingReviewID, EventULID: consolidateCanonULID}, nil
		}
		return nil, ErrNotFound
	}

	updateReviewCalled := false
	repo.updateReviewQueueEntryFunc = func(_ context.Context, id int, params ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		if id != existingReviewID {
			t.Errorf("UpdateReviewQueueEntry called with wrong id: got %d, want %d", id, existingReviewID)
		}
		// The payload must contain the post-patch name, not the original.
		if params.NormalizedPayload != nil {
			payload := string(*params.NormalizedPayload)
			if !containsString(payload, patchedName) {
				t.Errorf("NormalizedPayload does not contain patched name %q; got: %s", patchedName, payload)
			}
			if containsString(payload, originalName) {
				t.Errorf("NormalizedPayload still contains stale original name %q; got: %s", originalName, payload)
			}
		}
		updateReviewCalled = true
		return &ReviewQueueEntry{ID: id}, nil
	}

	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	_, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Event:     &EventInput{Name: patchedName},
		Retire:    []string{consolidateRetireULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if !updateReviewCalled {
		t.Error("expected UpdateReviewQueueEntry to be called to refresh stale payload, but it was not")
	}
	if !repo.commitCalled {
		t.Error("Commit must be called on success")
	}
}

func TestConsolidate_ResolvePending_WarningMode(t *testing.T) {
	for _, tc := range []struct {
		name     string
		warnings []ValidationWarning
		want     ReviewWarningMergeMode
	}{
		{
			name:     "without cross-week companion",
			warnings: []ValidationWarning{{Code: "potential_duplicate"}},
			want:     ReviewWarningReplace,
		},
		{
			name: "with cross-week companion",
			warnings: []ValidationWarning{
				{Code: "potential_duplicate"},
				{Code: "cross_week_series_companion"},
			},
			want: ReviewWarningReplaceCode,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			canonical := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canonical event")
			repo := makeConsolidateRepo(map[string]*Event{canonical.ULID: canonical})
			called := false
			repo.upsertReviewRowFunc = func(_ context.Context, params ReviewQueueUpsertParams) (*ReviewQueueUpsertResult, error) {
				called = true
				require.Equal(t, canonical.ULID, params.EventULID)
				require.Equal(t, tc.want, params.WarningMode)
				return &ReviewQueueUpsertResult{}, nil
			}
			svc := newConsolidateSvc(repo, 0.4)
			require.NoError(t, svc.consolidateResolvePending(t.Context(), repo, canonical, tc.warnings))
			require.True(t, called)
		})
	}
}

// TestConsolidate_ResolvePending_RefreshesEventAllDay verifies that the review
// UPDATE path in consolidateResolvePending refreshes EventAllDay on the existing
// review queue entry (matching the create path and the resubmission path). This
// guards against a stale all-day marker when the canonical's all-day state
// changed but the review snapshot still reflected the old value.
func TestConsolidate_ResolvePending_RefreshesEventAllDay(t *testing.T) {
	ctx := context.Background()

	canonical := makePublishedEvent("uuid-canon", consolidateCanonULID, "All-Day Fringe Show")
	canonical.Occurrences[0].IsAllDay = true

	repo := makeConsolidateRepo(map[string]*Event{consolidateCanonULID: canonical})

	repo.updateEventFunc = func(_ context.Context, _ string, _ UpdateEventParams) (*Event, error) {
		return canonical, nil
	}

	existingReviewID := 77
	repo.getPendingReviewByEventUlidFunc = func(_ context.Context, ulid string) (*ReviewQueueEntry, error) {
		if ulid == consolidateCanonULID {
			return &ReviewQueueEntry{ID: existingReviewID, Status: "pending", EventULID: consolidateCanonULID}, nil
		}
		return nil, ErrNotFound
	}
	repo.getReviewByEventUlidFunc = func(_ context.Context, ulid string) (*ReviewQueueEntry, error) {
		if ulid == consolidateCanonULID {
			return &ReviewQueueEntry{ID: existingReviewID, Status: "pending", EventULID: consolidateCanonULID}, nil
		}
		return nil, ErrNotFound
	}

	allDayRefreshed := false
	repo.updateReviewQueueEntryFunc = func(_ context.Context, id int, params ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		if id != existingReviewID {
			t.Errorf("UpdateReviewQueueEntry called with wrong id: got %d, want %d", id, existingReviewID)
		}
		if params.EventAllDay == nil {
			t.Error("expected EventAllDay to be set on the review update, but it was nil")
		} else if !*params.EventAllDay {
			t.Errorf("expected EventAllDay=true on the review update, got false")
		}
		allDayRefreshed = true
		return &ReviewQueueEntry{ID: id}, nil
	}

	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	warnings := []ValidationWarning{{Field: "name", Code: "x", Message: "y"}}
	if err := svc.consolidateResolvePending(ctx, repo, canonical, warnings); err != nil {
		t.Fatalf("consolidateResolvePending failed: %v", err)
	}
	if !allDayRefreshed {
		t.Error("expected UpdateReviewQueueEntry to be called with EventAllDay, but it was not")
	}
}

// TestConsolidate_ResolvePending_ApprovedCanonicalRowKeepsStatusAndLifecycle
// verifies that a canonical which already carries an approved review row does not
// hit the UNIQUE(event_id) INSERT. The consolidation must succeed, refresh the
// approved row's snapshot in place, keep its status, and leave the event
// published rather than resurrecting the decided review.
func TestConsolidate_ResolvePending_ApprovedCanonicalRowKeepsStatusAndLifecycle(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)

	canon := makeVenueCanonEvent("uuid-canon", consolidateCanonULID, "Canon Event Near Dup", now)
	canon.Description = "A canonical event description."

	repo := makeConsolidateRepo(map[string]*Event{
		consolidateCanonULID:  canon,
		consolidateRetireULID: makePublishedEvent("uuid-retire", consolidateRetireULID, "Old Event"),
	})
	repo.findNearDuplicatesFunc = func(_ context.Context, _ string, _ time.Time, _ string, _ float64) ([]NearDuplicateCandidate, error) {
		return []NearDuplicateCandidate{
			{ULID: consolidateNearDupULID, Name: "Canon Event Near Dup Copy", Similarity: 0.95},
		}, nil
	}

	approvedReview := &ReviewQueueEntry{
		ID:        78,
		Status:    "approved",
		EventID:   canon.ID,
		EventULID: consolidateCanonULID,
		Warnings:  []byte(`[{"field":"name","code":"potential_duplicate","message":"old dup"}]`),
	}
	// Real DB: a pending-only lookup misses the approved row.
	repo.getPendingReviewByEventUlidFunc = func(_ context.Context, _ string) (*ReviewQueueEntry, error) {
		return nil, nil
	}
	repo.getReviewByEventUlidFunc = func(_ context.Context, ulid string) (*ReviewQueueEntry, error) {
		if ulid == consolidateCanonULID {
			return approvedReview, nil
		}
		return nil, nil
	}

	var createdEventIDs []string
	repo.createReviewQueueEntryFunc = func(_ context.Context, params ReviewQueueCreateParams) (*ReviewQueueEntry, error) {
		createdEventIDs = append(createdEventIDs, params.EventID)
		return &ReviewQueueEntry{ID: 1}, nil
	}
	var lifecycleUpdates []string
	repo.updateEventFunc = func(_ context.Context, ulid string, params UpdateEventParams) (*Event, error) {
		if ulid == consolidateCanonULID && params.LifecycleState != nil {
			lifecycleUpdates = append(lifecycleUpdates, *params.LifecycleState)
		}
		return &Event{ULID: ulid}, nil
	}

	var updatedReviewID int
	var updatedWarnings []byte
	repo.updateReviewQueueEntryFunc = func(_ context.Context, id int, params ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		if id == approvedReview.ID && params.Warnings != nil {
			updatedReviewID = id
			updatedWarnings = *params.Warnings
		}
		return &ReviewQueueEntry{ID: id}, nil
	}

	svc := newConsolidateSvc(repo, 0.8)
	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: consolidateCanonULID,
		Retire:    []string{consolidateRetireULID},
	})
	if err != nil {
		t.Fatalf("expected success with an approved canonical review row, got: %v", err)
	}
	if result == nil || !result.NeedsReview {
		t.Fatalf("expected NeedsReview=true, got: %+v", result)
	}
	if slices.Contains(createdEventIDs, canon.ID) {
		t.Errorf("CreateReviewQueueEntry called for the canonical event %s; the approved row must be updated instead (23505 in production)", canon.ID)
	}
	if updatedReviewID != approvedReview.ID {
		t.Errorf("UpdateReviewQueueEntry called with id=%d, want approved row id=%d", updatedReviewID, approvedReview.ID)
	}
	if updatedWarnings == nil {
		t.Fatal("expected the approved row's warnings to be refreshed")
	}
	var merged []ValidationWarning
	if err := json.Unmarshal(updatedWarnings, &merged); err != nil {
		t.Fatalf("unmarshal refreshed warnings: %v", err)
	}
	var foundDup bool
	for _, w := range merged {
		// The promote path recomputes potential_duplicate for the near-dup match;
		// the row's old placeholder warning must have been replaced by the fresh one.
		if w.Code == "potential_duplicate" && w.Details["matches"] != nil {
			foundDup = true
		}
	}
	if !foundDup {
		t.Error("expected the refreshed approved row warnings to contain the recomputed potential_duplicate warning with matches")
	}
	if len(lifecycleUpdates) != 0 {
		t.Errorf("canonical lifecycle updated to %v; must stay published when the row is already decided", lifecycleUpdates)
	}
	if canon.LifecycleState != "published" {
		t.Errorf("canonical lifecycle = %q, want published", canon.LifecycleState)
	}
}

// ── Step 6c.5: consolidateUpdateThirdPartyCompanionWarnings ────────────────────

// TestConsolidate_UpdateThirdPartyCompanionWarnings verifies that when a
// third-party review entry has a cross_week_series_companion warning whose
// companion_ulid references a now-retired event, the warning is updated to
// point to the surviving canonical instead.
func TestConsolidate_UpdateThirdPartyCompanionWarnings(t *testing.T) {
	ctx := context.Background()

	canonULID := consolidateCanonULID
	retiredULID := consolidateRetireULID
	thirdULID := consolidateThirdULID

	startTime := time.Date(2026, 4, 1, 2, 30, 0, 0, time.UTC)

	// Week3 (third-party) has a cross_week_series_companion warning pointing to week2 (retired).
	thirdWarnings := []ValidationWarning{
		{
			Field:   "name",
			Code:    "cross_week_series_companion",
			Message: "third-party companion warning",
			Details: map[string]any{
				"companion_ulid": retiredULID,
				"companion_name": "Old Retired Event",
				"companion_date": "2026-03-24",
				"companion_time": "10:30:00",
				"venue_name":     "Test Venue",
			},
		},
		{
			Field:   "other",
			Code:    "suspicious_duration",
			Message: "keeps this warning",
		},
	}
	thirdWarningsJSON, _ := json.Marshal(thirdWarnings)

	// Week2 (retired) has a cross_week_series_companion warning pointing to week3.
	retiredWarnings := []ValidationWarning{
		{
			Field:   "name",
			Code:    "cross_week_series_companion",
			Message: "retired companion warning",
			Details: map[string]any{
				"companion_ulid": thirdULID,
				"companion_name": "Third Party Event",
				"companion_date": "2026-03-31",
				"companion_time": "10:30:00",
				"venue_name":     "Test Venue",
			},
		},
	}
	retiredWarningsJSON, _ := json.Marshal(retiredWarnings)

	// In-memory review storage for test assertions.
	reviewEntries := map[int]*ReviewQueueEntry{
		1: {
			ID:        1,
			EventID:   "uuid-retired",
			EventULID: retiredULID,
			Status:    "pending",
			Warnings:  retiredWarningsJSON,
		},
		2: {
			ID:        2,
			EventID:   "uuid-third",
			EventULID: thirdULID,
			Status:    "pending",
			Warnings:  thirdWarningsJSON,
		},
	}

	known := map[string]*Event{
		canonULID:   makePublishedEvent("uuid-canon", canonULID, "Canonical Event"),
		retiredULID: makePublishedEvent("uuid-retire", retiredULID, "Retired Event"),
		thirdULID:   makePublishedEvent("uuid-third", thirdULID, "Third Party Event"),
	}
	repo := makeConsolidateRepo(known)

	// Canonical has no pending review (it's published).
	repo.getPendingReviewByEventUlidFunc = func(_ context.Context, ulid string) (*ReviewQueueEntry, error) {
		return nil, nil
	}
	repo.getReviewQueueEntryFunc = func(_ context.Context, id int) (*ReviewQueueEntry, error) {
		entry, ok := reviewEntries[id]
		if !ok {
			return nil, ErrNotFound
		}
		return entry, nil
	}

	var updatedReviewID int
	var updatedWarnings []byte
	repo.updateReviewQueueEntryFunc = func(_ context.Context, id int, params ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		if params.Warnings == nil {
			return nil, nil
		}
		updatedReviewID = id
		updatedWarnings = *params.Warnings
		return &ReviewQueueEntry{ID: id}, nil
	}

	repo.findCrossWeekCompanionTargetsFunc = func(_ context.Context, retireULIDs []string) ([]CrossWeekCompanionTarget, error) {
		if len(retireULIDs) != 1 || retireULIDs[0] != retiredULID {
			t.Errorf("FindCrossWeekCompanionTargets called with retireULIDs=%v, want [%s]", retireULIDs, retiredULID)
		}
		return []CrossWeekCompanionTarget{
			{ReviewID: 2, EventULID: thirdULID},
		}, nil
	}

	// The canonical has occurrences so the third-party update can compute dates.
	canonEvent := known[canonULID]
	canonEvent.Occurrences = []Occurrence{{StartTime: startTime, Timezone: "America/Toronto"}}

	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	result, err := svc.Consolidate(ctx, ConsolidateParams{
		EventULID: canonULID,
		Retire:    []string{retiredULID},
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	if updatedReviewID != 2 {
		t.Errorf("expected UpdateReviewQueueEntry to be called with reviewID=2 (third-party), got %d", updatedReviewID)
	}

	if len(updatedWarnings) == 0 {
		t.Fatal("expected updated warnings to be non-empty")
	}

	var finalWarnings []ValidationWarning
	if err := json.Unmarshal(updatedWarnings, &finalWarnings); err != nil {
		t.Fatalf("failed to unmarshal updated warnings: %v", err)
	}

	foundCompanion := false
	foundSuspicious := false
	for _, w := range finalWarnings {
		switch w.Code {
		case "cross_week_series_companion":
			foundCompanion = true
			companionULID, _ := w.Details["companion_ulid"].(string)
			if companionULID != canonULID {
				t.Errorf("cross_week_series_companion companion_ulid = %q, want %q (canonical)", companionULID, canonULID)
			}
			companionName, _ := w.Details["companion_name"].(string)
			require.Contains(t, w.Message, "2026-03-31")
			if companionName != "Canonical Event" {
				t.Errorf("cross_week_series_companion companion_name = %q, want %q", companionName, "Canonical Event")
			}
			companionDate, _ := w.Details["companion_date"].(string)
			if companionDate != "2026-03-31" {
				t.Errorf("cross_week_series_companion companion_date = %q, want %q", companionDate, "2026-03-31")
			}
			companionTime, _ := w.Details["companion_time"].(string)
			if companionTime != "22:30:00" {
				t.Errorf("cross_week_series_companion companion_time = %q, want %q", companionTime, "22:30:00")
			}
			venueName, _ := w.Details["venue_name"].(string)
			if venueName != "The Tranzac" {
				t.Errorf("cross_week_series_companion venue_name = %q, want %q", venueName, "The Tranzac")
			}
		case "suspicious_duration":
			foundSuspicious = true
		}
	}
	if !foundCompanion {
		t.Error("updated warnings must contain cross_week_series_companion")
	}
	if !foundSuspicious {
		t.Error("non-companion warning (suspicious_duration) must survive the update")
	}
}

// containsString is a trivial substring helper used in test assertions.
func containsString(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) == 0 ||
		func() bool {
			for i := 0; i <= len(s)-len(substr); i++ {
				if s[i:i+len(substr)] == substr {
					return true
				}
			}
			return false
		}())
}

// ── consolidateUpdateThirdPartyCompanionWarnings edge-case tests ─────────────

func TestConsolidate_UpdateThirdPartyCompanionWarnings_EmptyRetireULIDs(t *testing.T) {
	ctx := context.Background()
	repo := makeConsolidateRepo(nil)

	findCalled := false
	repo.findCrossWeekCompanionTargetsFunc = func(_ context.Context, _ []string) ([]CrossWeekCompanionTarget, error) {
		findCalled = true
		return nil, nil
	}

	canonical := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canonical Event")
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	err := svc.consolidateUpdateThirdPartyCompanionWarnings(ctx, repo, canonical, []string{}, nil)
	if err != nil {
		t.Fatalf("expected nil error for empty retireULIDs, got: %v", err)
	}
	if findCalled {
		t.Error("FindCrossWeekCompanionTargets must not be called when retireULIDs is empty")
	}
}

func TestConsolidate_UpdateThirdPartyCompanionWarnings_SuppressionAudit(t *testing.T) {
	ctx := context.Background()
	repo := makeConsolidateRepo(nil)
	canonical := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canonical Event")
	owner := makePublishedEvent("uuid-third", consolidateThirdULID, "Third-party Event")
	repo.findCrossWeekCompanionTargetsFunc = func(_ context.Context, _ []string) ([]CrossWeekCompanionTarget, error) {
		return []CrossWeekCompanionTarget{{ReviewID: 1, EventULID: owner.ULID}}, nil
	}
	repo.getReviewQueueEntryFunc = func(_ context.Context, _ int) (*ReviewQueueEntry, error) {
		t.Fatal("suppressed owner review must not be read")
		return nil, nil
	}
	repo.updateReviewQueueEntryFunc = func(_ context.Context, _ int, _ ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		t.Fatal("suppressed owner review must not be updated")
		return nil, nil
	}

	var log bytes.Buffer
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.New(&log))
	locked := &consolidationLockSet{
		events:     map[string]*Event{owner.ULID: owner},
		suppressed: map[string]bool{owner.ULID: true},
	}
	require.NoError(t, svc.consolidateUpdateThirdPartyCompanionWarnings(ctx, repo, canonical, []string{consolidateRetireULID}, locked))
	var entry map[string]any
	require.NoError(t, json.Unmarshal(log.Bytes(), &entry))
	require.Equal(t, owner.Name, entry["event_name"])
	require.Equal(t, owner.ULID, entry["event_ulid"])
	require.Equal(t, []any{"cross_week_series_companion"}, entry["suppressed_warning_codes"])
	require.Equal(t, "review warnings ignored for gating by source suppression policy", entry["message"])
}

func TestConsolidate_UpdateThirdPartyCompanionWarnings_NoOccurrences(t *testing.T) {
	ctx := context.Background()
	repo := makeConsolidateRepo(nil)

	findCalled := false
	repo.findCrossWeekCompanionTargetsFunc = func(_ context.Context, _ []string) ([]CrossWeekCompanionTarget, error) {
		findCalled = true
		return nil, nil
	}

	canonical := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canonical Event")
	canonical.Occurrences = nil
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	err := svc.consolidateUpdateThirdPartyCompanionWarnings(ctx, repo, canonical, []string{consolidateRetireULID}, &consolidationLockSet{suppressed: map[string]bool{consolidateThirdULID: false}})
	if err != nil {
		t.Fatalf("expected nil error for empty occurrences, got: %v", err)
	}
	if findCalled {
		t.Error("FindCrossWeekCompanionTargets must not be called when canonical has no occurrences")
	}
}

func TestConsolidate_UpdateThirdPartyCompanionWarnings_SelfReferenceGuard(t *testing.T) {
	ctx := context.Background()
	repo := makeConsolidateRepo(nil)

	repo.findCrossWeekCompanionTargetsFunc = func(_ context.Context, _ []string) ([]CrossWeekCompanionTarget, error) {
		return []CrossWeekCompanionTarget{
			{ReviewID: 1, EventULID: consolidateCanonULID},
			{ReviewID: 2, EventULID: consolidateThirdULID},
		}, nil
	}

	getReviewCalledForSelf := false
	reviewEntries := map[int]*ReviewQueueEntry{
		1: {ID: 1, EventULID: consolidateCanonULID, Warnings: []byte(`[{"field":"name","code":"cross_week_series_companion","message":"test","details":{"companion_ulid":"` + consolidateRetireULID + `"}}]`)},
		2: {ID: 2, EventULID: consolidateThirdULID, Warnings: []byte(`[{"field":"name","code":"cross_week_series_companion","message":"test","details":{"companion_ulid":"` + consolidateRetireULID + `"}}]`)},
	}
	repo.getReviewQueueEntryFunc = func(_ context.Context, id int) (*ReviewQueueEntry, error) {
		if id == 1 {
			getReviewCalledForSelf = true
		}
		entry, ok := reviewEntries[id]
		if !ok {
			return nil, ErrNotFound
		}
		return entry, nil
	}

	updatedIDs := make(map[int]bool)
	repo.updateReviewQueueEntryFunc = func(_ context.Context, id int, params ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		updatedIDs[id] = true
		return &ReviewQueueEntry{ID: id}, nil
	}

	canonical := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canonical Event")
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	err := svc.consolidateUpdateThirdPartyCompanionWarnings(ctx, repo, canonical, []string{consolidateRetireULID}, &consolidationLockSet{suppressed: map[string]bool{consolidateThirdULID: false}})
	if err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}
	if getReviewCalledForSelf {
		t.Error("GetReviewQueueEntry must not be called for self-referencing target (EventULID matches canonical)")
	}
	if !updatedIDs[2] {
		t.Error("UpdateReviewQueueEntry must be called for the non-self target (reviewID=2)")
	}
}

func TestConsolidate_UpdateThirdPartyCompanionWarnings_NoTargetsFound(t *testing.T) {
	ctx := context.Background()
	repo := makeConsolidateRepo(nil)

	repo.findCrossWeekCompanionTargetsFunc = func(_ context.Context, _ []string) ([]CrossWeekCompanionTarget, error) {
		return nil, nil
	}

	getCalled := false
	repo.getReviewQueueEntryFunc = func(_ context.Context, _ int) (*ReviewQueueEntry, error) {
		getCalled = true
		return nil, ErrNotFound
	}

	canonical := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canonical Event")
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	err := svc.consolidateUpdateThirdPartyCompanionWarnings(ctx, repo, canonical, []string{consolidateRetireULID}, &consolidationLockSet{suppressed: map[string]bool{consolidateThirdULID: false}})
	if err != nil {
		t.Fatalf("expected nil error when no targets found, got: %v", err)
	}
	if getCalled {
		t.Error("GetReviewQueueEntry must not be called when FindCrossWeekCompanionTargets returns empty")
	}
}

func TestConsolidate_UpdateThirdPartyCompanionWarnings_MultipleRetiringEvents(t *testing.T) {
	ctx := context.Background()
	repo := makeConsolidateRepo(nil)

	thirdULID := consolidateThirdULID
	retire1 := consolidateRetireULID
	retire2 := consolidateRetire2

	repo.findCrossWeekCompanionTargetsFunc = func(_ context.Context, _ []string) ([]CrossWeekCompanionTarget, error) {
		return []CrossWeekCompanionTarget{
			{ReviewID: 1, EventULID: thirdULID},
		}, nil
	}

	warningsJSON := []byte(`[{"field":"name","code":"cross_week_series_companion","message":"companion 1","details":{"companion_ulid":"` + retire1 + `","companion_name":"R1","companion_date":"2026-03-24","companion_time":"10:30:00","venue_name":"V"}},{"field":"name","code":"cross_week_series_companion","message":"companion 2","details":{"companion_ulid":"` + retire2 + `","companion_name":"R2","companion_date":"2026-03-25","companion_time":"11:00:00","venue_name":"W"}}]`)

	repo.getReviewQueueEntryFunc = func(_ context.Context, id int) (*ReviewQueueEntry, error) {
		return &ReviewQueueEntry{ID: id, EventULID: thirdULID, Warnings: warningsJSON}, nil
	}

	var updatedWarnings []byte
	repo.updateReviewQueueEntryFunc = func(_ context.Context, id int, params ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		if params.Warnings != nil {
			updatedWarnings = *params.Warnings
		}
		return &ReviewQueueEntry{ID: id}, nil
	}

	canonical := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canonical Event")
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	err := svc.consolidateUpdateThirdPartyCompanionWarnings(ctx, repo, canonical, []string{retire1, retire2}, &consolidationLockSet{suppressed: map[string]bool{thirdULID: false}})
	if err != nil {
		t.Fatalf("expected nil error for multiple retiring events, got: %v", err)
	}

	var warnings []ValidationWarning
	if err := json.Unmarshal(updatedWarnings, &warnings); err != nil {
		t.Fatalf("failed to unmarshal updated warnings: %v", err)
	}

	require.Len(t, warnings, 2)
	for _, w := range warnings {
		require.Equal(t, "cross_week_series_companion", w.Code)
		require.Equal(t, consolidateCanonULID, w.Details["companion_ulid"])
	}

}

func TestConsolidate_UpdateThirdPartyCompanionWarnings_NoWarnings(t *testing.T) {
	ctx := context.Background()
	repo := makeConsolidateRepo(nil)

	repo.findCrossWeekCompanionTargetsFunc = func(_ context.Context, _ []string) ([]CrossWeekCompanionTarget, error) {
		return []CrossWeekCompanionTarget{
			{ReviewID: 1, EventULID: consolidateThirdULID},
		}, nil
	}

	repo.getReviewQueueEntryFunc = func(_ context.Context, id int) (*ReviewQueueEntry, error) {
		return &ReviewQueueEntry{ID: id, EventULID: consolidateThirdULID, Warnings: []byte(`[]`)}, nil
	}

	updateCalled := false
	repo.updateReviewQueueEntryFunc = func(_ context.Context, _ int, _ ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		updateCalled = true
		return nil, nil
	}

	canonical := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canonical Event")
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	err := svc.consolidateUpdateThirdPartyCompanionWarnings(ctx, repo, canonical, []string{consolidateRetireULID}, &consolidationLockSet{suppressed: map[string]bool{consolidateThirdULID: false}})
	if err != nil {
		t.Fatalf("expected nil error for entry with no warnings, got: %v", err)
	}
	if updateCalled {
		t.Error("UpdateReviewQueueEntry must not be called when entry has no warnings to update")
	}
}

func TestConsolidate_UpdateThirdPartyCompanionWarnings_MultipleCompanionWarnings(t *testing.T) {
	ctx := context.Background()
	repo := makeConsolidateRepo(nil)

	retiredULID := consolidateRetireULID
	thirdULID := consolidateThirdULID

	warningsJSON := []byte(`[{"field":"name","code":"cross_week_series_companion","message":"first companion","details":{"companion_ulid":"` + retiredULID + `","companion_name":"Old Retired","companion_date":"2026-03-24","companion_time":"10:30:00","venue_name":"Venue A"}},{"field":"name","code":"cross_week_series_companion","message":"second companion","details":{"companion_ulid":"` + retiredULID + `","companion_name":"Old Retired 2","companion_date":"2026-03-25","companion_time":"11:00:00","venue_name":"Venue B"}},{"field":"other","code":"suspicious_duration","message":"keep me"}]`)

	repo.findCrossWeekCompanionTargetsFunc = func(_ context.Context, _ []string) ([]CrossWeekCompanionTarget, error) {
		return []CrossWeekCompanionTarget{
			{ReviewID: 1, EventULID: thirdULID},
		}, nil
	}

	repo.getReviewQueueEntryFunc = func(_ context.Context, id int) (*ReviewQueueEntry, error) {
		return &ReviewQueueEntry{ID: id, EventULID: thirdULID, Warnings: warningsJSON}, nil
	}

	var updatedWarnings []byte
	repo.updateReviewQueueEntryFunc = func(_ context.Context, id int, params ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		if params.Warnings != nil {
			updatedWarnings = *params.Warnings
		}
		return &ReviewQueueEntry{ID: id}, nil
	}

	canonical := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canonical Event")
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	err := svc.consolidateUpdateThirdPartyCompanionWarnings(ctx, repo, canonical, []string{consolidateRetireULID}, &consolidationLockSet{suppressed: map[string]bool{consolidateThirdULID: false}})
	if err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}

	var warnings []ValidationWarning
	if err := json.Unmarshal(updatedWarnings, &warnings); err != nil {
		t.Fatalf("failed to unmarshal updated warnings: %v", err)
	}

	companionCount := 0
	suspiciousFound := false
	for _, w := range warnings {
		switch w.Code {
		case "cross_week_series_companion":
			companionCount++
			ulid, _ := w.Details["companion_ulid"].(string)
			if ulid != consolidateCanonULID {
				t.Errorf("cross_week_series_companion companion_ulid = %q, want %q", ulid, consolidateCanonULID)
			}
		case "suspicious_duration":
			suspiciousFound = true
		}
	}
	if companionCount != 2 {
		t.Errorf("expected 2 cross_week_series_companion warnings, got %d", companionCount)
	}
	if !suspiciousFound {
		t.Error("non-companion warning (suspicious_duration) must survive the update")
	}
}

func TestConsolidate_UpdateThirdPartyCompanionWarnings_MalformedWarningsJSON(t *testing.T) {
	ctx := context.Background()
	repo := makeConsolidateRepo(nil)

	repo.findCrossWeekCompanionTargetsFunc = func(_ context.Context, _ []string) ([]CrossWeekCompanionTarget, error) {
		return []CrossWeekCompanionTarget{
			{ReviewID: 1, EventULID: consolidateThirdULID},
		}, nil
	}

	repo.getReviewQueueEntryFunc = func(_ context.Context, id int) (*ReviewQueueEntry, error) {
		return &ReviewQueueEntry{ID: id, EventULID: consolidateThirdULID, Warnings: []byte(`not-valid-json`)}, nil
	}

	repo.updateReviewQueueEntryFunc = func(_ context.Context, _ int, _ ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		return nil, nil
	}

	canonical := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canonical Event")
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	err := svc.consolidateUpdateThirdPartyCompanionWarnings(ctx, repo, canonical, []string{consolidateRetireULID}, &consolidationLockSet{suppressed: map[string]bool{consolidateThirdULID: false}})
	if err == nil {
		t.Fatal("expected error for malformed warnings JSON, got nil")
	}
}

func TestConsolidate_UpdateThirdPartyCompanionWarnings_GetReviewQueueEntry_ErrNotFound(t *testing.T) {
	ctx := context.Background()
	repo := makeConsolidateRepo(nil)

	repo.findCrossWeekCompanionTargetsFunc = func(_ context.Context, _ []string) ([]CrossWeekCompanionTarget, error) {
		return []CrossWeekCompanionTarget{
			{ReviewID: 1, EventULID: consolidateThirdULID},
			{ReviewID: 2, EventULID: consolidateRetireULID},
		}, nil
	}

	getCalls := make(map[int]bool)
	repo.getReviewQueueEntryFunc = func(_ context.Context, id int) (*ReviewQueueEntry, error) {
		getCalls[id] = true
		if id == 1 {
			return nil, ErrNotFound
		}
		return &ReviewQueueEntry{
			ID:        id,
			EventULID: consolidateRetireULID,
			Warnings:  []byte(`[{"field":"name","code":"cross_week_series_companion","message":"test","details":{"companion_ulid":"` + consolidateRetireULID + `"}}]`),
		}, nil
	}

	updatedID := 0
	repo.updateReviewQueueEntryFunc = func(_ context.Context, id int, params ReviewQueueUpdateParams) (*ReviewQueueEntry, error) {
		updatedID = id
		return &ReviewQueueEntry{ID: id}, nil
	}

	canonical := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canonical Event")
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	err := svc.consolidateUpdateThirdPartyCompanionWarnings(ctx, repo, canonical, []string{consolidateRetireULID}, &consolidationLockSet{suppressed: map[string]bool{consolidateThirdULID: false, consolidateRetireULID: false}})
	if err != nil {
		t.Fatalf("expected nil error (ErrNotFound should be skipped), got: %v", err)
	}
	if !getCalls[1] {
		t.Error("GetReviewQueueEntry should be called for the not-found target (reviewID=1)")
	}
	if !getCalls[2] {
		t.Error("GetReviewQueueEntry should be called for the second target (reviewID=2) after skipping not-found")
	}
	if updatedID != 2 {
		t.Errorf("UpdateReviewQueueEntry should be called for the surviving target (reviewID=2), got %d", updatedID)
	}
}

func TestConsolidate_UpdateThirdPartyCompanionWarnings_ZeroStartTime(t *testing.T) {
	ctx := context.Background()
	repo := makeConsolidateRepo(nil)

	repo.findCrossWeekCompanionTargetsFunc = func(_ context.Context, _ []string) ([]CrossWeekCompanionTarget, error) {
		return []CrossWeekCompanionTarget{
			{ReviewID: 1, EventULID: consolidateThirdULID},
		}, nil
	}

	repo.getReviewQueueEntryFunc = func(_ context.Context, id int) (*ReviewQueueEntry, error) {
		return &ReviewQueueEntry{ID: id, EventULID: consolidateThirdULID, Warnings: []byte(`[]`)}, nil
	}

	canonical := makePublishedEvent("uuid-canon", consolidateCanonULID, "Canonical Event")
	canonical.Occurrences = []Occurrence{
		{StartTime: time.Time{}},
		{StartTime: time.Time{}},
	}
	svc := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, consolidateBaseURL, zerolog.Nop())

	err := svc.consolidateUpdateThirdPartyCompanionWarnings(ctx, repo, canonical, []string{consolidateRetireULID}, &consolidationLockSet{suppressed: map[string]bool{consolidateThirdULID: false}})
	if err == nil {
		t.Fatal("expected error for zero-value StartTime occurrences, got nil")
	}
}

func TestCrossWeekSeriesWarningForEvent_LocalTime(t *testing.T) {
	start := time.Date(2026, 4, 1, 2, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, timezone, defaultTZ, date, clock string
	}{
		{"occurrence timezone", "America/Vancouver", "America/Toronto", "2026-03-31", "19:30:00"},
		{"service default", "", "America/Toronto", "2026-03-31", "22:30:00"},
		{"UTC fallback", "", "", "2026-04-01", "02:30:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := &Event{ULID: consolidateCanonULID, Name: "Evening Show", Occurrences: []Occurrence{{StartTime: start, Timezone: tc.timezone}}}
			warning, err := crossWeekSeriesWarningForEvent(event, &CrossWeekCompanion{VenueName: "Venue"}, tc.defaultTZ)
			require.NoError(t, err)
			require.Equal(t, tc.date, warning.Details["companion_date"])
			require.Equal(t, tc.clock, warning.Details["companion_time"])
			require.Contains(t, warning.Message, tc.date)
		})
	}
}

func TestConsolidate_ProjectCreateOccurrenceTimezone(t *testing.T) {
	repo := makeConsolidateRepo(nil)
	svc := newConsolidateSvc(repo, 0.8)
	input := EventInput{
		Name: "Evening Show", License: "CC0-1.0",
		VirtualLocation: &VirtualLocationInput{URL: "https://example.com/show"},
		Occurrences:     []OccurrenceInput{{StartDate: "2027-03-16T02:00:00Z", Timezone: "America/Vancouver", VirtualURL: "https://example.com/show"}},
	}
	projected, err := svc.consolidateProjectCreate(context.Background(), repo, input)
	require.NoError(t, err)
	require.Len(t, projected.Occurrences, 1)
	require.Equal(t, "America/Vancouver", projected.Occurrences[0].Timezone)
	require.Equal(t, "2027-03-15T19:00:00-07:00", localOccurrenceStart(projected.Occurrences[0], "America/Toronto").Format(time.RFC3339))

	input.Occurrences[0].StartDate = "2027-03-15"
	input.Occurrences[0].AllDay = true
	projected, err = svc.consolidateProjectCreate(context.Background(), repo, input)
	require.NoError(t, err)
	require.Len(t, projected.Occurrences, 1)
	require.True(t, projected.Occurrences[0].IsAllDay)
	require.Equal(t, "2027-03-15T00:00:00Z", localOccurrenceStart(projected.Occurrences[0], "America/Toronto").Format(time.RFC3339))
}

func TestCrossWeekSeriesWarningForEvent_AllDayUsesDatabaseDate(t *testing.T) {
	// Simulate differing host and database zone rules. The DB says the
	// occurrence is midnight March 15, even if the host's conversion disagrees.
	event := &Event{ULID: consolidateCanonULID, Name: "All-day Show", Occurrences: []Occurrence{{
		StartTime: time.Date(2027, 3, 15, 6, 0, 0, 0, time.UTC),
		LocalDate: time.Date(2027, 3, 15, 0, 0, 0, 0, time.UTC),
		Timezone:  "America/Vancouver", IsAllDay: true,
	}}}
	warning, err := crossWeekSeriesWarningForEvent(event, &CrossWeekCompanion{VenueName: "Venue"}, "America/Toronto")
	require.NoError(t, err)
	require.Equal(t, "2027-03-15", warning.Details["companion_date"])
	require.Equal(t, "00:00:00", warning.Details["companion_time"])
	require.Contains(t, warning.Message, "2027-03-15")
}

func TestCrossWeekSeriesWarningForEvent_UsesQueryCivilTime(t *testing.T) {
	event := &Event{ULID: consolidateCanonULID, Name: "Evening Show", Occurrences: []Occurrence{{
		StartTime: time.Date(2027, 3, 15, 6, 30, 0, 0, time.UTC),
		Timezone:  "America/Vancouver",
	}}}
	companion := &CrossWeekCompanion{VenueName: "Venue", QueryStartDate: "2027-03-15", QueryStartTime: "00:30:00"}
	warning, err := crossWeekSeriesWarningForEvent(event, companion, "America/Toronto")
	require.NoError(t, err)
	require.Equal(t, "2027-03-15", warning.Details["companion_date"])
	require.Equal(t, "00:30:00", warning.Details["companion_time"])
	require.Contains(t, warning.Message, "2027-03-15")
}
