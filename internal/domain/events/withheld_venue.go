package events

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	VenueDisclosureRegistrationRequired = "registration_required"

	AttendanceModeOffline = "https://schema.org/OfflineEventAttendanceMode"
	AttendanceModeOnline  = "https://schema.org/OnlineEventAttendanceMode"
	AttendanceModeMixed   = "https://schema.org/MixedEventAttendanceMode"
)

// PublicLocality identifies the public service area for a withheld physical venue.
type PublicLocality struct {
	AddressLocality string `json:"addressLocality"`
	AddressRegion   string `json:"addressRegion,omitempty"`
	AddressCountry  string `json:"addressCountry,omitempty"`
}

func validateVenueDisclosure(input *EventInput, allowTestDomains bool) error {
	switch input.AttendanceMode {
	case "", AttendanceModeOffline, AttendanceModeOnline, AttendanceModeMixed:
	default:
		return ValidationError{Field: "eventAttendanceMode", Message: "invalid attendance mode"}
	}
	switch input.VenueDisclosure {
	case "":
		if input.PublicLocality != nil {
			return ValidationError{Field: "publicLocality", Message: "requires venueDisclosure registration_required"}
		}
		return nil
	case VenueDisclosureRegistrationRequired:
	default:
		return ValidationError{Field: "venueDisclosure", Message: "invalid venue disclosure state"}
	}
	if input.Location != nil {
		return ValidationError{Field: "location", Message: "must be omitted when the venue requires registration"}
	}
	if input.PublicLocality == nil || normalizeLocationName(input.PublicLocality.AddressLocality) == "" {
		return ValidationError{Field: "publicLocality.addressLocality", Message: "required"}
	}
	locality := *input.PublicLocality
	locality.AddressLocality = strings.TrimSpace(locality.AddressLocality)
	locality.AddressRegion = normalizeRegion(locality.AddressRegion)
	locality.AddressCountry = strings.TrimSpace(locality.AddressCountry)
	input.PublicLocality = &locality

	registration := ""
	if input.Offers != nil {
		registration = input.Offers.URL
	}
	if err := validateRegistrationURL("offers.url", registration, allowTestDomains); err != nil {
		return err
	}
	if input.AttendanceMode == AttendanceModeOnline {
		return ValidationError{Field: "eventAttendanceMode", Message: "withheld physical venues require offline or mixed attendance"}
	}
	if input.AttendanceMode == "" {
		input.AttendanceMode = AttendanceModeOffline
		if virtualURL(*input) != "" {
			input.AttendanceMode = AttendanceModeMixed
		}
		for _, occ := range input.Occurrences {
			if strings.TrimSpace(occ.VirtualURL) != "" {
				input.AttendanceMode = AttendanceModeMixed
				break
			}
		}
	}
	return validateWithheldVirtualURL("virtualLocation.url", virtualURL(*input), *input)
}

func validateRegistrationURL(field, raw string, allowTestDomains bool) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ValidationError{Field: field, Message: "public registration URL is required"}
	}
	registration, err := url.Parse(raw)
	if err != nil || (registration.Scheme != "https" && registration.Scheme != "http") ||
		registration.Hostname() == "" || registration.User != nil ||
		(!allowTestDomains && isReservedTestDomain(registration.Hostname())) {
		return ValidationError{Field: field, Message: "invalid public registration URL"}
	}
	return nil
}

func validateWithheldVirtualURL(field, virtual string, input EventInput) error {
	if strings.TrimSpace(virtual) == "" {
		return nil
	}
	if input.AttendanceMode != AttendanceModeMixed {
		return ValidationError{Field: field, Message: "requires mixed attendance"}
	}
	if strings.TrimSpace(virtual) == strings.TrimSpace(input.Offers.URL) {
		return ValidationError{Field: field, Message: "must differ from the public registration URL"}
	}
	return nil
}

type withheldVenueReview struct {
	original        EventInput
	warnings        []ValidationWarning
	outsideBoundary bool
}

// publishWithheldVenues applies an authoritative feed update to stored
// occurrences with matching dates. Venue publication and provenance commit together.
func (s *IngestService) publishWithheldVenues(ctx context.Context, existing *Event, input EventInput, updates UpdateEventParams, sourceID, idempotencyKey string, review withheldVenueReview) (*Event, string, error) {
	repo, tx, err := s.repo.BeginTx(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("begin venue publication: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := repo.LockEventForUpdate(ctx, existing.ID); err != nil {
		return nil, "", fmt.Errorf("lock event for venue publication: %w", err)
	}
	event, err := repo.GetByULID(ctx, existing.ULID)
	if err != nil {
		return nil, "", fmt.Errorf("load event for venue publication: %w", err)
	}
	if event.PublicLocality == nil || event.LifecycleState == "deleted" {
		return nil, "", nil
	}

	matches, remaining, err := s.withheldVenueOccurrences(event, input)
	if err != nil {
		return nil, "", err
	}
	if len(matches) == 0 {
		return nil, "", nil
	}

	var place *PlaceRecord
	if locationID(input.Location) != "" && s.nodeDomain != "" {
		place, err = s.resolveCanonicalEventPlace(ctx, repo, *input.Location)
	} else {
		place, _, err = upsertEventPlace(ctx, repo, *input.Location)
	}
	if err != nil {
		return nil, "", fmt.Errorf("resolve published venue: %w", err)
	}
	if boundaryErr := checkPlaceBoundary(place, s.geoBoundaryConfig); boundaryErr != nil {
		if s.geoBoundaryConfig.Mode != "review" {
			return nil, "", boundaryErr
		}
		if !review.outsideBoundary {
			review.warnings = append(review.warnings, boundaryWarning(boundaryErr, s.geoBoundaryConfig.Mode))
			review.outsideBoundary = true
		}
	}
	for _, occ := range matches {
		_, err := repo.UpdateOccurrence(ctx, event.ID, occ.ID, OccurrenceUpdateParams{
			VenueID: &place.ID, VenueIDSet: true, PublishVenue: true,
		})
		if err != nil {
			return nil, "", fmt.Errorf("publish occurrence venue: %w", err)
		}
	}
	if remaining == 0 {
		updates.PublishedVenueID = &place.ID
		if len(event.Occurrences) == 1 {
			venueHash := BuildDedupHash(DedupCandidate{
				Synthetic: input.Synthetic, Name: input.Name, VenueID: NormalizeVenueKey(input), StartDate: input.StartDate,
			})
			updates.DedupHash = &venueHash
		}
	}
	if review.outsideBoundary {
		updates.LifecycleState = stringPtr("pending_review")
	}
	updatedEvent, err := repo.UpdateEvent(ctx, event.ULID, updates)
	if err != nil {
		return nil, "", fmt.Errorf("update event after venue publication: %w", err)
	}
	if updatedEvent.LifecycleState == "pending_review" {
		if err := review.record(ctx, repo, updatedEvent, event.Occurrences[0], input, sourceID); err != nil {
			return nil, "", err
		}
	}
	if err := s.recordSourceWithRepo(ctx, repo, event, input, sourceID); err != nil {
		return nil, "", fmt.Errorf("record published venue source: %w", err)
	}
	if idempotencyKey != "" {
		if err := repo.UpdateIdempotencyKeyEvent(ctx, idempotencyKey, event.ID, event.ULID); err != nil {
			return nil, "", fmt.Errorf("record venue publication idempotency key: %w", err)
		}
	}
	updated, err := repo.GetByULID(ctx, event.ULID)
	if err != nil {
		return nil, "", fmt.Errorf("load event after venue publication: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, "", fmt.Errorf("commit venue publication: %w", err)
	}
	return updated, place.ULID, nil
}

func (review withheldVenueReview) record(ctx context.Context, repo Repository, event *Event, firstOccurrence Occurrence, input EventInput, sourceID string) error {
	original, err := toJSON(review.original)
	if err != nil {
		return fmt.Errorf("marshal initial venue publication payload: %w", err)
	}
	normalized, err := toJSON(input)
	if err != nil {
		return fmt.Errorf("marshal normalized venue publication payload: %w", err)
	}
	warnings, err := toJSON(append([]ValidationWarning{}, review.warnings...))
	if err != nil {
		return fmt.Errorf("marshal venue publication warnings: %w", err)
	}
	_, err = repo.UpsertReviewRow(ctx, ReviewQueueUpsertParams{
		EventULID: event.ULID, OriginalPayload: original, NormalizedPayload: normalized, Warnings: warnings,
		SourceID: nullableString(sourceID), SourceExternalID: nullableString(input.Source.EventID), DedupHash: nullableString(event.DedupHash),
		EventStartTime: firstOccurrence.StartTime, EventEndTime: firstOccurrence.EndTime, EventAllDay: firstOccurrence.IsAllDay,
		WarningMode: ReviewWarningReplaceCode, RefreshPayload: true, ReopenDecided: review.outsideBoundary,
	})
	if err != nil {
		return fmt.Errorf("record venue publication review: %w", err)
	}
	return nil
}

func (s *IngestService) withheldVenueOccurrences(event *Event, input EventInput) ([]Occurrence, int, error) {
	dates := input.Occurrences
	if len(dates) == 0 {
		dates = []OccurrenceInput{{StartDate: input.StartDate, AllDay: input.AllDay}}
	}
	type occurrenceStart struct {
		date   time.Time
		allDay bool
	}
	starts := make(map[occurrenceStart]struct{}, len(dates))
	for _, date := range dates {
		if date.AllDay || isDateOnly(date.StartDate) {
			localDate, err := parseAllDayCivilDate(date.StartDate)
			if err != nil {
				return nil, 0, fmt.Errorf("parse venue publication date: %w", err)
			}
			starts[occurrenceStart{date: localDate.UTC(), allDay: true}] = struct{}{}
		} else {
			zone := occurrenceZoneName(date.Timezone, "", s.defaultTZ)
			start, err := parseEventStartDate(date.StartDate, locationOrUTC(zone))
			if err != nil {
				return nil, 0, fmt.Errorf("parse venue publication start: %w", err)
			}
			starts[occurrenceStart{date: start.UTC().Truncate(time.Microsecond)}] = struct{}{}
		}
	}
	var matches []Occurrence
	remaining := 0
	for _, occ := range event.Occurrences {
		if !occ.VenueWithheld {
			continue
		}
		start := occ.StartTime
		if occ.IsAllDay {
			start = occ.LocalDate
		}
		if _, ok := starts[occurrenceStart{date: start.UTC(), allDay: occ.IsAllDay}]; ok {
			matches = append(matches, occ)
		} else {
			remaining++
		}
	}
	return matches, remaining, nil
}
