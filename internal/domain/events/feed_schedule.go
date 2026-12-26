package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/ids"
)

const feedScheduleChanged = "feed_schedule_changed"
const feedScheduleDeclinedBy = "declinedBy"

var ErrDeclineFeedScheduleRequired = errors.New("decline the feed schedule change before rejecting the review")

// feedScheduleWarning compares the slots reported by the feed with the stored
// event. A rolling feed can omit old slots without proposing their removal.
func (s *IngestService) feedScheduleWarning(ctx context.Context, event *Event, input EventInput) (*ValidationWarning, error) {
	// A registration-gated venue becoming public has a dedicated update path.
	// Timing differences still go through review before that path can run.
	disclosingVenue := event.PublicLocality != nil && input.Location != nil
	var proposedVenue string
	if !disclosingVenue && input.Location != nil {
		// Match the same available identity that the place resolver uses. A
		// canonical reference wins over a display name.
		if id := locationID(input.Location); id != "" && s.nodeDomain != "" {
			parsed, err := ids.ParseEntityURI(s.nodeDomain, "places", id, "")
			if err != nil {
				return nil, fmt.Errorf("parse feed venue reference: %w", err)
			}
			if parsed.ULID != stringOrEmpty(event.PrimaryVenueULID) {
				proposedVenue = id
			}
		} else {
			location := input.Location
			place, err := s.repo.FindPlaceByNameAndLocality(ctx, location.Name, location.AddressLocality, normalizeRegion(location.AddressRegion))
			if err != nil && !errors.Is(err, ErrNotFound) {
				return nil, fmt.Errorf("look up proposed feed venue: %w", err)
			}
			// Some feeds omit locality for an already known venue. With
			// only a name and no exact lookup hit, keep a matching stored name.
			sameNamedVenue := place == nil && location.AddressLocality == "" &&
				event.PrimaryVenueID != nil && placeNamesMatch(location.Name, stringOrEmpty(event.PrimaryVenueName))
			if !sameNamedVenue && (place == nil || place.ID != stringOrEmpty(event.PrimaryVenueID)) {
				proposedVenue = location.Name
				if location.AddressLocality != "" {
					proposedVenue += ", " + location.AddressLocality
				}
			}
		}
	} else if input.Location == nil && event.PrimaryVenueID != nil {
		proposedVenue = NormalizeVenueKey(input)
		if proposedVenue == "" {
			proposedVenue = "no physical venue"
		}
	}

	proposedVirtual := ""
	if incoming := virtualURL(input); !disclosingVenue && incoming != "" && incoming != event.VirtualURL {
		proposedVirtual = incoming
	}

	var unmatched []string
	count := max(1, len(input.Occurrences))
	for i := 0; i < count; i++ {
		var occurrence *OccurrenceInput
		date, endDate := input.StartDate, input.EndDate
		if len(input.Occurrences) > 0 {
			occurrence = &input.Occurrences[i]
			date, endDate = occurrence.StartDate, occurrence.EndDate
		}
		timing, err := s.createOccurrenceTiming(ctx, s.repo, input, occurrence)
		if err != nil {
			return nil, err
		}
		if timing == nil {
			continue
		}

		var venueULID, virtual string
		if occurrence != nil {
			virtual = occurrence.VirtualURL
			if occurrence.VenueID != "" {
				parsed, err := ids.ParseEntityURI(s.nodeDomain, "places", occurrence.VenueID, "")
				if err != nil {
					return nil, fmt.Errorf("parse feed occurrence venue reference: %w", err)
				}
				venueULID = parsed.ULID
			}
		}
		matched := slices.ContainsFunc(event.Occurrences, func(stored Occurrence) bool {
			return sameFeedSlot(stored, *timing) &&
				(venueULID == "" || venueULID == stringOrEmpty(stored.VenueULID)) &&
				(virtual == "" || virtual == stringOrEmpty(stored.VirtualURL))
		})
		if !matched {
			label := date
			if endDate != "" {
				label += " to " + endDate
			}
			if timing.Timezone != "" {
				label += " (" + timing.Timezone + ")"
			}
			if venueULID != "" {
				label += " at place " + venueULID
			}
			if virtual != "" {
				label += " at " + virtual
			}
			unmatched = append(unmatched, label)
		}
	}
	if proposedVenue == "" && proposedVirtual == "" && len(unmatched) == 0 {
		return nil, nil
	}

	slices.Sort(unmatched)
	unmatched = slices.Compact(unmatched)
	message := "The feed reported a venue or schedule change for this event."
	proposedName := ""
	if input.Name != event.Name {
		proposedName = input.Name
		message += " Proposed name: " + proposedName + "."
	}
	if proposedVenue != "" {
		message += " Proposed venue: " + proposedVenue + "."
	}
	if proposedVirtual != "" && proposedVirtual != proposedVenue {
		message += " Proposed virtual location: " + proposedVirtual + "."
	}
	if len(unmatched) > 0 {
		message += " Proposed slots: " + strings.Join(unmatched[:min(3, len(unmatched))], "; ") + "."
		if len(unmatched) > 3 {
			message += fmt.Sprintf(" The feed reported %d more unmatched slots.", len(unmatched)-3)
		}
	}
	return &ValidationWarning{
		Field:   "occurrences",
		Code:    feedScheduleChanged,
		Message: message,
		Details: map[string]any{
			"proposedName": proposedName, "proposedVenue": proposedVenue, "proposedSlots": unmatched,
			"proposedVirtualLocation": proposedVirtual,
			"sourceUrl":               input.Source.URL, "sourceEventId": input.Source.EventID,
		},
	}, nil
}

func sameFeedSlot(stored Occurrence, incoming OccurrenceCreateParams) bool {
	if stored.IsAllDay != incoming.IsAllDay ||
		stored.Timezone != incoming.Timezone ||
		!stored.StartTime.Equal(incoming.StartTime.Truncate(time.Microsecond)) {
		return false
	}
	if stored.EndTime == nil || incoming.EndTime == nil {
		return stored.EndTime == nil && incoming.EndTime == nil
	}
	return stored.EndTime.Equal(incoming.EndTime.Truncate(time.Microsecond))
}

// recordFeedScheduleReview keeps an existing publication live and preserves
// other pending warnings and their snapshot. New evidence reopens a decided
// row with a fresh proposal, while repeats respect its prior decision.
func (s *IngestService) recordFeedScheduleReview(ctx context.Context, event *Event, original, validated EventInput, sourceID string, warning ValidationWarning) (bool, error) {
	warningJSON, err := toJSON([]ValidationWarning{warning})
	if err != nil {
		return false, fmt.Errorf("marshal feed schedule warning: %w", err)
	}
	raw, err := toJSON(original)
	if err != nil {
		return false, fmt.Errorf("marshal proposed feed payload: %w", err)
	}
	normalized, err := toJSON(validated)
	if err != nil {
		return false, fmt.Errorf("marshal normalized feed proposal: %w", err)
	}
	var pending bool
	err = s.withReviewWriteRetry(ctx, func(repo Repository) error {
		pending = false
		entry, err := repo.GetReviewByEventUlid(ctx, event.ULID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return fmt.Errorf("load feed schedule review: %w", err)
		}
		// If a review already exists, follow the admin review lock order.
		if entry != nil {
			entry, err = repo.LockReviewQueueEntryForUpdate(ctx, entry.ID)
			if err != nil {
				return fmt.Errorf("lock feed schedule review: %w", err)
			}
		}
		if err := repo.LockEventForUpdate(ctx, event.ID); err != nil {
			return fmt.Errorf("lock feed-owned event for review: %w", err)
		}
		current, err := repo.GetByULID(ctx, event.ULID)
		if err != nil {
			return fmt.Errorf("load locked feed-owned event: %w", err)
		}
		if current.LifecycleState == "deleted" {
			return nil
		}
		reopen := entry != nil && entry.Status != "pending"
		if entry != nil {
			previous, err := feedReviewWarnings(entry.Warnings)
			if err != nil {
				return err
			}
			for _, candidate := range previous {
				if candidate.Code != warning.Code || (!reopen && !feedWarningDeclined(candidate)) {
					continue
				}
				delete(candidate.Details, feedScheduleDeclinedBy)
				priorJSON, err := toJSON([]ValidationWarning{candidate})
				if err != nil {
					return fmt.Errorf("marshal prior feed schedule warning: %w", err)
				}
				if string(priorJSON) == string(warningJSON) {
					return nil
				}
			}
		}

		start, end := parseEventTimesFromEvent(current)
		warningMode := ReviewWarningReplaceCode
		if reopen {
			warningMode = ReviewWarningReplace
		}
		result, err := repo.UpsertReviewRow(ctx, ReviewQueueUpsertParams{
			EventULID: current.ULID, OriginalPayload: raw, NormalizedPayload: normalized, Warnings: warningJSON,
			SourceID: nullableString(sourceID), SourceExternalID: nullableString(validated.Source.EventID),
			DedupHash: nullableString(current.DedupHash), EventStartTime: start, EventEndTime: end, EventAllDay: eventAllDayFromEvent(current),
			WarningMode: warningMode, RefreshPayload: reopen, ReopenDecided: reopen,
			Promotion: ReviewPromotionNone,
		})
		if err != nil {
			return err
		}
		if reopen && result.Entry.DuplicateOfEventID != nil {
			if _, err := repo.UpdateReviewQueueEntry(ctx, entry.ID, ReviewQueueUpdateParams{ClearDuplicateOf: true}); err != nil {
				return fmt.Errorf("clear prior review's duplicate link: %w", err)
			}
		}
		pending = result.Entry.Status == "pending"
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("record feed schedule review: %w", err)
	}
	return pending, nil
}

func feedReviewWarnings(payload []byte) ([]ValidationWarning, error) {
	var warnings []ValidationWarning
	if len(payload) != 0 {
		if err := json.Unmarshal(payload, &warnings); err != nil {
			return nil, fmt.Errorf("read review warnings: %w", err)
		}
	}
	return warnings, nil
}

func feedWarningDeclined(warning ValidationWarning) bool {
	_, declined := warning.Details[feedScheduleDeclinedBy]
	return declined
}

// CheckRejectAllowed protects an event from rejection while its feed proposal is pending.
func (review *ReviewQueueEntry) CheckRejectAllowed() error {
	warnings, err := feedReviewWarnings(review.Warnings)
	if err != nil {
		return err
	}
	for _, warning := range warnings {
		if warning.Code == feedScheduleChanged && !feedWarningDeclined(warning) {
			return ErrDeclineFeedScheduleRequired
		}
	}
	return nil
}

func (s *AdminService) DeclineFeedScheduleChange(ctx context.Context, reviewID int, reviewedBy string, proposal ValidationWarning) error {
	repo, tx, err := s.repo.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("begin decline feed schedule change: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	review, err := repo.LockReviewQueueEntryForUpdate(ctx, reviewID)
	if err != nil {
		return fmt.Errorf("lock feed schedule review: %w", err)
	}
	if review.Status != "pending" {
		return fmt.Errorf("review entry %d is %s: %w", reviewID, review.Status, ErrConflict)
	}
	warnings, err := feedReviewWarnings(review.Warnings)
	if err != nil {
		return err
	}
	found, hasOtherWarnings := false, false
	for i := range warnings {
		warning := &warnings[i]
		if warning.Code != feedScheduleChanged {
			hasOtherWarnings = true
			continue
		}
		if feedWarningDeclined(*warning) || !reflect.DeepEqual(*warning, proposal) {
			continue
		}
		found = true
		if warning.Details == nil {
			warning.Details = make(map[string]any)
		}
		warning.Details[feedScheduleDeclinedBy] = reviewedBy
	}
	if !found {
		return fmt.Errorf("review entry %d has no matching pending feed schedule change: %w", reviewID, ErrConflict)
	}
	if _, err := lockLiveReviewedEvent(ctx, repo, review, review.EventULID); err != nil {
		return err
	}
	updated, err := toJSON(warnings)
	if err != nil {
		return fmt.Errorf("marshal declined feed schedule warning: %w", err)
	}
	if _, err := repo.UpdateReviewQueueEntry(ctx, reviewID, ReviewQueueUpdateParams{Warnings: &updated}); err != nil {
		return fmt.Errorf("record declined feed schedule warning: %w", err)
	}
	if !hasOtherWarnings {
		if _, err := repo.DismissPendingReviewsByEventULIDs(ctx, []string{review.EventULID}, reviewedBy); err != nil {
			return fmt.Errorf("dismiss feed schedule review: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit declined feed schedule change: %w", err)
	}
	return nil
}
