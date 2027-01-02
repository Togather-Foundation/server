package events

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/rs/zerolog"
)

// Feed-scoped event identity: (feed URL, sourceEventID).
//
// The `sources` row is not the identity scope. A feed used to acquire two
// source rows (the sources upsert key is the host-only base_url plus the config
// name), and before this rule the same feed event looked new under the second
// row.
//
// The URL is stored in its normalised form (validation strips the query and
// fragment) and compared with trailing slashes ignored on both sides; the stored
// value itself is never rewritten after that.

func TestIngest_FeedIdentity_LookupFailureAbortsIngest(t *testing.T) {
	repo := NewMockRepository()
	repo.shouldFailFindByFeedEventID = true
	service := newTestService(repo)
	input := completeEventInputWithSource("Gathering", "https://example.com/events", "evt-1", "Calendar")
	input.StartDate = validFutureDate()

	result, err := service.Ingest(t.Context(), input)
	if err == nil || result != nil {
		t.Fatalf("Ingest() = (%v, %v), want an upstream identity lookup error", result, err)
	}
	if len(repo.events) != 0 {
		t.Fatalf("created %d events despite a failed identity lookup", len(repo.events))
	}
}

// TestIngest_FeedIdentity_LegacyTrailingSlash is the regression guard for the
// pre-existing corpus: thousands of event_sources rows were written with a
// trailing slash, while the live feed URLs are entered without one (and vice
// versa). Either form must resolve to the same event.
//
// The second observation also renames the event, so a missed identity match
// cannot be masked by the dedup-hash fallback (a same-name re-scrape would merge
// by hash and hide the defect).
func TestIngest_FeedIdentity_LegacyTrailingSlash(t *testing.T) {
	cases := []struct {
		name   string
		stored string
		live   string
	}{
		{
			name:   "stored with slash, incoming without",
			stored: "https://example.com/eventslist/",
			live:   "https://example.com/eventslist",
		},
		{
			name:   "stored without slash, incoming with",
			stored: "https://example.com/eventslist",
			live:   "https://example.com/eventslist/",
		},
		{
			name:   "root-only difference",
			stored: "https://example.com/",
			live:   "https://example.com",
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			repo := NewMockRepository()
			service := newTestService(repo)
			startDate := validFutureDate()

			first := completeEventInputWithSource("Gravitational Waves", tt.stored, "evt-1", "Example Source")
			first.StartDate = startDate
			firstResult, err := service.Ingest(context.Background(), first)
			if err != nil {
				t.Fatalf("first Ingest() unexpected error = %v", err)
			}

			second := completeEventInputWithSource("GW Focus Group", tt.live, "evt-1", "Example Source")
			second.StartDate = startDate
			secondResult, err := service.Ingest(context.Background(), second)
			if err != nil {
				t.Fatalf("second Ingest() unexpected error = %v", err)
			}

			if !secondResult.IsDuplicate {
				t.Error("a trailing slash must not make the feed event look new")
			}
			if secondResult.Event.ULID != firstResult.Event.ULID {
				t.Fatalf("second Ingest() created event %s, want the existing %s",
					secondResult.Event.ULID, firstResult.Event.ULID)
			}
			if got := len(repo.events); got != 1 {
				t.Fatalf("expected 1 event, got %d", got)
			}
		})
	}
}

// TestIngest_FeedIdentity_ProvenanceURLIsVerbatim pins the other half of the
// rule: attribution writes store the feed URL exactly as the feed reported it.
// Rewriting it would stop matching the UNIQUE (event_id, source_id, source_url)
// upsert target and accrue a second provenance row per event.
func TestIngest_FeedIdentity_ProvenanceURLIsVerbatim(t *testing.T) {
	repo := NewMockRepository()
	service := newTestService(repo)
	startDate := validFutureDate()

	const (
		feedURL     = "https://example.com/eventslist/"
		sourceEvent = "evt-1"
	)

	first := completeEventInputWithSource("Gravitational Waves", feedURL, sourceEvent, "Example Source")
	first.StartDate = startDate
	if _, err := service.Ingest(context.Background(), first); err != nil {
		t.Fatalf("first Ingest() unexpected error = %v", err)
	}

	// Same feed event, same URL, renamed: the identity path must record the
	// identical URL so the repository's upsert collapses it onto the existing
	// attribution row.
	second := completeEventInputWithSource("GW Focus Group", feedURL, sourceEvent, "Example Source")
	second.StartDate = startDate
	if _, err := service.Ingest(context.Background(), second); err != nil {
		t.Fatalf("second Ingest() unexpected error = %v", err)
	}

	if got := len(repo.createdSources); got != 2 {
		t.Fatalf("expected 2 attribution writes, got %d", got)
	}
	for i, attribution := range repo.createdSources {
		if attribution.SourceURL != feedURL {
			t.Errorf("attribution %d stored source_url = %q, want the verbatim %q",
				i, attribution.SourceURL, feedURL)
		}
	}
}

// TestIngest_FeedIdentity_RenameUpdatesOneEvent is the reported case: the same
// Google Calendar occurrence, attributed by two source rows (`Google Calendar`
// and `cita-local-events`), with the feed having renamed the event.
func TestIngest_FeedIdentity_RenameUpdatesOneEvent(t *testing.T) {
	repo := NewMockRepository()
	service := newTestService(repo)

	const (
		feedURL      = "https://calendar.google.com/calendar/ical/qfg129/public/basic.ics"
		sourceEvent  = "h144f2ve4hp5q7nj4pc63sk6ff_R20250311T190000@google.com:2026-11-10T15:00:00-05:00"
		oldName      = "Gravitational Waves"
		newName      = "GW Focus Group"
		firstSource  = "Google Calendar"
		secondSource = "cita-local-events"
	)
	startDate := validFutureDate()

	first := completeEventInputWithSource(oldName, feedURL, sourceEvent, firstSource)
	first.StartDate = startDate

	firstResult, err := service.Ingest(context.Background(), first)
	if err != nil {
		t.Fatalf("first Ingest() unexpected error = %v", err)
	}
	if firstResult.IsDuplicate {
		t.Fatal("first Ingest() should not be a duplicate")
	}
	eventULID := firstResult.Event.ULID
	hydrateFeedIdentityEvent(t, repo, firstResult.Event, first.Location.Name)
	// Copy, not a reference: the mock mutates the stored event in place.
	firstHash := firstResult.Event.DedupHash

	// Simulate reconciliation switching resolution from a historical catch-all
	// to the canonical per-feed row. Event identity must remain independent of
	// whichever registry row resolves, including when the feed renames the event.
	repo.sources[NormalizeFeedURL(feedURL)] = "canonical-after-repair"
	second := completeEventInputWithSource(newName, feedURL, sourceEvent, secondSource)
	second.StartDate = startDate
	second.Description = first.Description
	second.Image = first.Image

	secondResult, err := service.Ingest(context.Background(), second)
	if err != nil {
		t.Fatalf("second Ingest() unexpected error = %v", err)
	}

	if !secondResult.IsDuplicate {
		t.Error("second Ingest() should be a duplicate (same feed event id)")
	}
	if !secondResult.IsMerged {
		t.Error("second Ingest() should report a merge (name changed)")
	}
	if secondResult.Event.ULID != eventULID {
		t.Fatalf("second Ingest() returned event %s, want the renamed event %s", secondResult.Event.ULID, eventULID)
	}
	if got := len(repo.events); got != 1 {
		t.Fatalf("expected exactly one event after the rename, got %d", got)
	}

	stored := repo.events[eventULID]
	if stored.Name != newName {
		t.Errorf("stored name = %q, want the feed's new name %q", stored.Name, newName)
	}

	// Pure rename: the rest of the identity is unchanged, so the hash must be
	// rewritten to the new name.
	wantHash := BuildDedupHash(DedupCandidate{
		Name:      newName,
		VenueID:   NormalizeVenueKey(second),
		StartDate: startDate,
	})
	if stored.DedupHash != wantHash {
		t.Errorf("dedup_hash = %q, want recomputed hash %q", stored.DedupHash, wantHash)
	}
	if stored.DedupHash == firstHash {
		t.Error("dedup_hash was not rewritten by the rename")
	}
	if _, ok := repo.eventsByDedupHash[dedupIdentity{wantHash, stored.Synthetic}]; !ok {
		t.Error("recomputed dedup hash is not indexed for Layer-1 dedupe")
	}

	if secondResult.NeedsReview || len(repo.GetReviewQueueByEventID(stored.ID)) != 0 {
		t.Error("a rename in place should not create a schedule review")
	}

	// Both source rows must be recorded against the one event.
	if got := len(repo.createdSources); got != 2 {
		t.Fatalf("expected 2 source attributions, got %d", got)
	}
	for _, attribution := range repo.createdSources {
		if attribution.SourceEventID != sourceEvent {
			t.Errorf("attribution source_event_id = %q, want %q", attribution.SourceEventID, sourceEvent)
		}
		if attribution.SourceURL != feedURL {
			t.Errorf("attribution source_url = %q, want %q", attribution.SourceURL, feedURL)
		}
		if attribution.EventID != stored.ID {
			t.Errorf("attribution event_id = %q, want %q", attribution.EventID, stored.ID)
		}
	}
	if repo.createdSources[0].SourceID == repo.createdSources[1].SourceID {
		t.Error("expected two distinct source rows for the same feed")
	}
}

// TestIngest_FeedIdentity_DifferentFeedKeepsTwoEvents is the negative control:
// the same sourceEventID from two feeds on the SAME host and under the SAME
// source-row name must stay two events. Row-scoped identity would have merged
// them (same source row + same id).
func TestIngest_FeedIdentity_DifferentFeedKeepsTwoEvents(t *testing.T) {
	repo := NewMockRepository()
	service := newTestService(repo)

	const (
		sourceEvent = "shared-event-id"
		sourceName  = "Google Calendar"
		feedA       = "https://calendar.google.com/calendar/ical/alpha/public/basic.ics"
		feedB       = "https://calendar.google.com/calendar/ical/beta/public/basic.ics"
	)
	startDate := validFutureDate()

	first := completeEventInputWithSource("Alpha Meetup", feedA, sourceEvent, sourceName)
	first.StartDate = startDate
	firstResult, err := service.Ingest(context.Background(), first)
	if err != nil {
		t.Fatalf("first Ingest() unexpected error = %v", err)
	}

	second := completeEventInputWithSource("Beta Meetup", feedB, sourceEvent, sourceName)
	second.StartDate = startDate
	secondResult, err := service.Ingest(context.Background(), second)
	if err != nil {
		t.Fatalf("second Ingest() unexpected error = %v", err)
	}

	if secondResult.IsDuplicate {
		t.Error("a different feed with the same source event id must not be a duplicate")
	}
	if secondResult.Event.ULID == firstResult.Event.ULID {
		t.Fatal("different feeds sharing an id were merged into one event")
	}
	if got := len(repo.events); got != 2 {
		t.Fatalf("expected 2 events (one per feed), got %d", got)
	}
}

func TestIngest_FeedIdentity_ScheduleMoveNeedsReview(t *testing.T) {
	const (
		feedURL     = "https://calendar.google.com/calendar/ical/qfg129/public/basic.ics"
		sourceEvent = "gcal-event-1"
		eventName   = "Gravitational Waves"
		warningCode = "feed_schedule_changed"
	)
	start := time.Now().UTC().AddDate(0, 0, 3).Truncate(24 * time.Hour).Add(18 * time.Hour)
	newVenue := &PlaceInput{Name: "Bridge Lab", AddressLocality: "Toronto", AddressRegion: "ON"}
	cases := []struct {
		scenario string
		name     string
		start    time.Time
		venue    *PlaceInput
	}{
		{"venue and date move", eventName, start.AddDate(0, 0, 1), newVenue},
		{"time move on the same day", eventName, start.Add(time.Hour), nil},
		{"rename and venue move", "GW Focus Group", start, newVenue},
	}
	hasScheduleWarning := func(warnings []ValidationWarning) bool {
		return slices.ContainsFunc(warnings, func(w ValidationWarning) bool { return w.Code == warningCode })
	}

	for _, tt := range cases {
		t.Run(tt.scenario, func(t *testing.T) {
			ctx := context.Background()
			repo := NewMockRepository()
			service := newTestService(repo)
			first := completeEventInputWithSource(eventName, feedURL, sourceEvent, "Google Calendar")
			first.StartDate = start.Format(time.RFC3339)
			initial, err := service.Ingest(ctx, first)
			if err != nil {
				t.Fatalf("first Ingest() unexpected error = %v", err)
			}
			eventID, eventULID := initial.Event.ID, initial.Event.ULID
			if initial.Event.PrimaryVenueID == nil {
				t.Fatal("first ingest did not persist a primary venue")
			}
			firstVenueID := *initial.Event.PrimaryVenueID
			firstHash := BuildDedupHash(DedupCandidate{Name: eventName, VenueID: NormalizeVenueKey(first), StartDate: first.StartDate})
			if initial.Event.DedupHash != firstHash {
				t.Fatalf("first ingest hash = %q, want %q", initial.Event.DedupHash, firstHash)
			}

			hydrateFeedIdentityEvent(t, repo, initial.Event, first.Location.Name)

			second := first
			second.Name = tt.name
			second.StartDate = tt.start.Format(time.RFC3339)
			if tt.venue != nil {
				second.Location = tt.venue
			}
			move, err := service.Ingest(ctx, second)
			if err != nil {
				t.Fatalf("second Ingest() unexpected error = %v", err)
			}
			if !move.IsDuplicate || move.Event.ULID != eventULID || len(repo.events) != 1 {
				t.Fatalf("feed move did not match the original event: got %s and %d stored events", move.Event.ULID, len(repo.events))
			}
			if !move.NeedsReview || !hasScheduleWarning(move.Warnings) {
				t.Errorf("schedule move needs a %q review warning, got NeedsReview=%t, warnings=%+v", warningCode, move.NeedsReview, move.Warnings)
			}

			stored := repo.events[eventULID]
			if stored.Name != eventName || stored.DedupHash != firstHash {
				t.Errorf("stored name and hash = (%q, %q), want (%q, %q)", stored.Name, stored.DedupHash, eventName, firstHash)
			}
			if stored.PrimaryVenueID == nil || *stored.PrimaryVenueID != firstVenueID {
				t.Errorf("feed move changed the stored venue; want %q", firstVenueID)
			}
			if stored.LifecycleState != "published" {
				t.Errorf("stored lifecycle state = %q, want published during schedule review", stored.LifecycleState)
			}
			occurrences := repo.occurrences[eventID]
			if len(occurrences) != 1 || !occurrences[0].StartTime.Equal(start) {
				t.Errorf("feed move changed the stored occurrences: got %+v, want one at %s", occurrences, start)
			}

			entries := repo.GetReviewQueueByEventID(eventID)
			if len(entries) != 1 || entries[0].Status != "pending" {
				t.Fatalf("stored review entries = %+v, want one pending review", entries)
			}
			var warnings []ValidationWarning
			if err := json.Unmarshal(entries[0].Warnings, &warnings); err != nil {
				t.Fatalf("cannot decode review warnings: %v", err)
			}
			if !hasScheduleWarning(warnings) {
				t.Errorf("stored review warnings = %+v, want %q", warnings, warningCode)
			}
			var payload EventInput
			if err := json.Unmarshal(entries[0].OriginalPayload, &payload); err != nil {
				t.Fatalf("cannot decode review payload: %v", err)
			}
			if payload.Name != second.Name || payload.StartDate != second.StartDate || payload.Location == nil || payload.Location.Name != second.Location.Name {
				t.Errorf("review payload contains a different event than the feed proposal: %+v", payload)
			}
		})
	}
}

func TestIngest_FeedIdentity_ReviewReopensOnlyForChangedProposal(t *testing.T) {
	ctx := context.Background()
	repo := NewMockRepository()
	service := newTestService(repo)
	start := time.Now().UTC().AddDate(0, 0, 3).Truncate(24 * time.Hour).Add(18 * time.Hour)
	first := completeEventInputWithSource("Astronomy Group", "https://example.com/eventslist", "event-1", "Example Source")
	first.StartDate = start.Format(time.RFC3339)
	initial, err := service.Ingest(ctx, first)
	if err != nil {
		t.Fatalf("first Ingest() unexpected error = %v", err)
	}
	hydrateFeedIdentityEvent(t, repo, initial.Event, first.Location.Name)

	proposal := first
	proposal.StartDate = start.Add(time.Hour).Format(time.RFC3339)
	if _, err := service.Ingest(ctx, proposal); err != nil {
		t.Fatalf("proposal Ingest() unexpected error = %v", err)
	}
	entries := repo.GetReviewQueueByEventID(initial.Event.ID)
	if len(entries) != 1 {
		t.Fatalf("proposal created %d review rows, want 1", len(entries))
	}
	review := entries[0]
	if _, err := repo.ApproveReview(ctx, review.ID, "curator", nil); err != nil {
		t.Fatalf("approve the review without applying the move: %v", err)
	}

	repeat, err := service.Ingest(ctx, proposal)
	if err != nil {
		t.Fatalf("repeated Ingest() unexpected error = %v", err)
	}
	if repeat.NeedsReview || review.Status != "approved" {
		t.Fatalf("repeat needs review = %t, status = %q, want the approval to stand", repeat.NeedsReview, review.Status)
	}

	proposal.StartDate = start.Add(2 * time.Hour).Format(time.RFC3339)
	changed, err := service.Ingest(ctx, proposal)
	if err != nil {
		t.Fatalf("changed proposal Ingest() unexpected error = %v", err)
	}
	if !changed.NeedsReview || review.Status != "pending" || review.ReviewedAt != nil {
		t.Errorf("changed proposal needs review = %t, status = %q, reviewed at = %v, want a fresh pending review", changed.NeedsReview, review.Status, review.ReviewedAt)
	}
	var payload EventInput
	if err := json.Unmarshal(review.OriginalPayload, &payload); err != nil {
		t.Fatalf("cannot decode changed proposal: %v", err)
	}
	if payload.StartDate != proposal.StartDate {
		t.Errorf("review proposal starts at %q, want updated %q", payload.StartDate, proposal.StartDate)
	}
}

func TestIngest_FeedIdentity_DeletedEventStaysRetired(t *testing.T) {
	ctx := context.Background()
	repo := NewMockRepository()
	service := newTestService(repo)
	first := completeEventInputWithSource("Astronomy Group", "https://example.com/eventslist", "event-1", "Example Source")
	initial, err := service.Ingest(ctx, first)
	if err != nil {
		t.Fatalf("first Ingest() unexpected error = %v", err)
	}
	initial.Event.LifecycleState = "deleted"

	move := first
	move.Name = "Astronomy Focus Group"
	move.Location = &PlaceInput{Name: "Bridge Lab", AddressLocality: "Toronto", AddressRegion: "ON"}
	result, err := service.Ingest(ctx, move)
	if err != nil {
		t.Fatalf("second Ingest() unexpected error = %v", err)
	}
	if !result.IsDuplicate || result.Event.ULID != initial.Event.ULID || len(repo.events) != 1 {
		t.Fatal("feed observation should match the retired identity")
	}
	if result.NeedsReview || len(repo.GetReviewQueueByEventID(initial.Event.ID)) != 0 {
		t.Error("feed observation created a review for the retired event")
	}
	if result.Event.LifecycleState != "deleted" || result.Event.Name != first.Name {
		t.Error("feed observation changed the retired event")
	}
}

func TestIngest_FeedIdentity_RollingWindowKeepsStoredOccurrences(t *testing.T) {
	ctx := context.Background()
	repo := NewMockRepository()
	service := newTestService(repo)
	start := time.Now().UTC().AddDate(0, 0, 3).Truncate(24 * time.Hour).Add(18 * time.Hour)
	first := completeEventInputWithSource("Astronomy Group", "https://example.com/eventslist", "weekly-1", "Example Source")
	first.StartDate = start.Format(time.RFC3339)
	first.Occurrences = []OccurrenceInput{
		{StartDate: first.StartDate},
		{StartDate: start.AddDate(0, 0, 7).Format(time.RFC3339)},
	}
	initial, err := service.Ingest(ctx, first)
	if err != nil {
		t.Fatalf("first Ingest() unexpected error = %v", err)
	}
	hydrateFeedIdentityEvent(t, repo, initial.Event, first.Location.Name)
	eventID, firstHash := initial.Event.ID, initial.Event.DedupHash

	next := first
	next.Occurrences = first.Occurrences[1:]
	next.StartDate = next.Occurrences[0].StartDate
	result, err := service.Ingest(ctx, next)
	if err != nil {
		t.Fatalf("rolling Ingest() unexpected error = %v", err)
	}
	if result.Event.ID != eventID || !result.IsDuplicate {
		t.Fatalf("rolling Ingest() returned event %s, want existing event %s", result.Event.ID, eventID)
	}
	if result.NeedsReview || len(repo.GetReviewQueueByEventID(eventID)) != 0 {
		t.Errorf("omitting an old slot created a schedule review: %+v", result.Warnings)
	}
	if len(repo.occurrences[eventID]) != 2 || result.Event.DedupHash != firstHash {
		t.Error("omitting an old slot changed the stored occurrences or dedup hash")
	}
}

// hydrateFeedIdentityEvent mirrors GetByULID's populated read model for these
// fixtures. The mock persists occurrence creation separately from the event.
func hydrateFeedIdentityEvent(t *testing.T, repo *MockRepository, event *Event, venueName string) {
	t.Helper()
	if event.PrimaryVenueID == nil {
		t.Fatal("first ingest did not persist a primary venue")
	}
	place, err := repo.GetPlaceByID(context.Background(), *event.PrimaryVenueID)
	if err != nil {
		t.Fatalf("could not load original venue: %v", err)
	}
	event.PrimaryVenueULID = &place.ULID
	event.PrimaryVenueName = &venueName
	event.Occurrences = nil
	for _, stored := range repo.occurrences[event.ID] {
		event.Occurrences = append(event.Occurrences, Occurrence{
			StartTime: stored.StartTime,
			EndTime:   stored.EndTime,
			Timezone:  stored.Timezone,
			IsAllDay:  stored.IsAllDay,
			VenueID:   stored.VenueID,
			VenueULID: &place.ULID,
		})
	}
}

// TestFindByFeedEventID_EmptyArguments pins the guard: without either half of
// the identity pair there is nothing to match, so the caller falls through to
// the dedup-hash path exactly as before. (Ingest validation also rejects a
// source with a URL but no eventId, so an HTTP submission cannot reach the
// lookup with an empty eventId — this is the defensive repository contract.)
func TestFindByFeedEventID_EmptyArguments(t *testing.T) {
	repo := NewMockRepository()
	event := &Event{ID: "event-1", ULID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", Name: "Jazz Night"}
	repo.AddExistingEvent("https://example.com/feed", "ext-1", "source-1", event)

	tests := []struct {
		name          string
		feedURL       string
		sourceEventID string
	}{
		{"empty feed URL", "", "ext-1"},
		{"blank feed URL", "   ", "ext-1"},
		{"empty source event id", "https://example.com/feed", ""},
		{"blank source event id", "https://example.com/feed", "   "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := repo.FindByFeedEventID(context.Background(), tt.feedURL, tt.sourceEventID, false)
			if err != ErrNotFound {
				t.Errorf("FindByFeedEventID() error = %v, want ErrNotFound", err)
			}
			if got != nil {
				t.Errorf("FindByFeedEventID() = %v, want nil", got)
			}
		})
	}
}

func TestIngest_FeedIdentity_DecliningProposalPreservesEvent(t *testing.T) {
	for _, keepPending := range []bool{false, true} {
		name := "schedule warning only"
		if keepPending {
			name = "with unrelated warning"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			repo := NewMockRepository()
			service := newTestService(repo)
			admin := NewAdminService(repo, false, "America/Toronto", config.ValidationConfig{}, "https://example.com", zerolog.Nop())
			start := time.Now().UTC().AddDate(0, 0, 3).Truncate(24 * time.Hour).Add(18 * time.Hour)
			first := completeEventInputWithSource("Astronomy Group", "https://example.com/eventslist", "event-1", "Example Source")
			first.StartDate = start.Format(time.RFC3339)
			initial, err := service.Ingest(ctx, first)
			if err != nil {
				t.Fatal(err)
			}
			hydrateFeedIdentityEvent(t, repo, initial.Event, first.Location.Name)
			before := *initial.Event

			proposal := first
			proposal.StartDate = start.Add(time.Hour).Format(time.RFC3339)
			if _, err := service.Ingest(ctx, proposal); err != nil {
				t.Fatal(err)
			}
			reviews := repo.GetReviewQueueByEventID(before.ID)
			if len(reviews) != 1 {
				t.Fatalf("want one review, got %d", len(reviews))
			}
			review := reviews[0]
			wantStatus := "dismissed"
			if keepPending {
				wantStatus = "pending"
				warnings, err := feedReviewWarnings(review.Warnings)
				if err != nil {
					t.Fatal(err)
				}
				warnings = append(warnings, ValidationWarning{Code: "missing_description"})
				review.Warnings, err = toJSON(warnings)
				if err != nil {
					t.Fatal(err)
				}
			}
			currentWarnings, err := feedReviewWarnings(review.Warnings)
			if err != nil {
				t.Fatal(err)
			}
			staleWarning := currentWarnings[0]
			staleWarning.Message = "Earlier proposal"
			if err := admin.DeclineFeedScheduleChange(ctx, review.ID, "curator", staleWarning); !errors.Is(err, ErrConflict) {
				t.Fatalf("stale proposal should return conflict, got %v", err)
			}
			if err := admin.DeclineFeedScheduleChange(ctx, review.ID, "curator", currentWarnings[0]); err != nil {
				t.Fatal(err)
			}
			warnings, err := feedReviewWarnings(review.Warnings)
			if err != nil || review.Status != wantStatus || !feedWarningDeclined(warnings[0]) {
				t.Fatalf("decline not recorded: status %s, warnings %s, err %v", review.Status, review.Warnings, err)
			}
			if keepPending && (len(warnings) != 2 || warnings[1].Code != "missing_description") {
				t.Fatalf("unrelated warning was modified: %s", review.Warnings)
			}
			stored, err := repo.GetByULID(ctx, before.ULID)
			if err != nil || !reflect.DeepEqual(&before, stored) {
				t.Fatalf("decline modified the event: %+v, err %v", stored, err)
			}
			repeat, err := service.Ingest(ctx, proposal)
			if err != nil || repeat.NeedsReview || review.Status != wantStatus {
				t.Fatalf("repeat should respect the decline: %+v, status %q, err %v", repeat, review.Status, err)
			}
			proposal.StartDate = start.Add(2 * time.Hour).Format(time.RFC3339)
			changed, err := service.Ingest(ctx, proposal)
			if err != nil || !changed.NeedsReview || review.Status != "pending" {
				t.Fatalf("changed proposal should go to review: %+v, status %q, err %v", changed, review.Status, err)
			}
			warnings, err = feedReviewWarnings(review.Warnings)
			if err != nil || !slices.ContainsFunc(warnings, func(w ValidationWarning) bool {
				return w.Code == feedScheduleChanged && !feedWarningDeclined(w)
			}) {
				t.Fatalf("missing active schedule warning: %s, err %v", review.Warnings, err)
			}
		})
	}
}
