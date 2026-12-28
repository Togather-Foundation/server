package events

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/ids"
)

const (
	maxNameLength        = 500
	maxDescriptionLength = 10000
)

type ValidationError struct {
	Field   string
	Message string
}

func (e ValidationError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return fmt.Sprintf("invalid %s: %s", e.Field, e.Message)
}

type ValidationWarning struct {
	Field   string         `json:"field"`
	Message string         `json:"message"`
	Code    string         `json:"code"`              // Machine-readable code (e.g., "reversed_dates", "suspicious_duration")
	Details map[string]any `json:"details,omitempty"` // Optional structured metadata (e.g., duplicate candidate info)
}

type ValidationResult struct {
	Input    EventInput
	Warnings []ValidationWarning
}

type EventInput struct {
	Synthetic                     bool                  `json:"sel:synthetic,omitempty"`
	Context                       json.RawMessage       `json:"@context,omitempty"` // Accepted but ignored (schema.org compatibility)
	ID                            string                `json:"@id,omitempty"`
	Type                          string                `json:"@type,omitempty"`
	Name                          string                `json:"name,omitempty"`
	Description                   string                `json:"description,omitempty"`
	StartDate                     string                `json:"startDate,omitempty"`
	EndDate                       string                `json:"endDate,omitempty"`
	DoorTime                      string                `json:"doorTime,omitempty"`
	AllDay                        bool                  `json:"allDay,omitempty"`
	EventDomain                   string                `json:"eventDomain,omitempty"`
	AttendanceMode                string                `json:"eventAttendanceMode,omitempty"`
	VirtualLocationDisclosure     string                `json:"virtualLocationDisclosure,omitempty"`
	VenueDisclosure               string                `json:"venueDisclosure,omitempty"`
	PublicLocality                *PublicLocality       `json:"publicLocality,omitempty"`
	Location                      *PlaceInput           `json:"location,omitempty"`
	VirtualLocation               *VirtualLocationInput `json:"virtualLocation,omitempty"`
	Organizer                     *OrganizationInput    `json:"organizer,omitempty"`
	Image                         string                `json:"image,omitempty"`
	URL                           string                `json:"url,omitempty"`
	Keywords                      []string              `json:"keywords,omitempty"`
	InLanguage                    []string              `json:"inLanguage,omitempty"`
	IsAccessibleForFree           *bool                 `json:"isAccessibleForFree,omitempty"`
	Offers                        *OfferInput           `json:"offers,omitempty"`
	SameAs                        []string              `json:"sameAs,omitempty"`
	AttributionText               string                `json:"attributionText,omitempty"`
	AttributionURL                string                `json:"attributionURL,omitempty"`
	License                       string                `json:"license,omitempty"`
	Source                        *SourceInput          `json:"source,omitempty"`
	Occurrences                   []OccurrenceInput     `json:"occurrences,omitempty"`
	Recurrence                    *RecurrenceInput      `json:"recurrence,omitempty"`                       // ICS ingest: series metadata; propagated through batch API
	LifecycleState                string                `json:"lifecycle_state,omitempty"`                  // Scraper hint: "review" forces pending_review
	SkipMultiSessionCheck         bool                  `json:"skip_multi_session_check,omitempty"`         // Disables multi-session heuristic for this event
	MultiSessionDurationThreshold time.Duration         `json:"multi_session_duration_threshold,omitempty"` // Custom duration threshold for multi-session detection; 0 means use default (168h)
	// SuppressReviewWarnings lists review-warning codes that must not push this
	// event into pending_review. Warnings are still generated, stored and
	// returned — only the review gate ignores them. Populated from the scraper
	// source config field `suppress_review_warnings`.
	SuppressReviewWarnings []string `json:"suppress_review_warnings,omitempty"`
	YearWasInferred        bool     `json:"yearWasInferred,omitempty"` // True when the source date lacked an explicit year and the parser inferred it
}

// RecurrenceInput carries series-level recurrence metadata populated by the ICS mapper.
// It is set on every occurrence EventInput that belongs to a recurring RRULE master VEVENT.
// All occurrences from the same master share an identical RecurrenceInput — the
// createEventCore pipeline uses it to upsert exactly one event_series row per master.
//
// ExternalKey is the upsert key: "<source_name>:<master_uid>" (stable across re-ingests).
// SeriesName is taken from the master VEVENT SUMMARY (shared across all occurrences).
// SeriesStart is the master DTSTART truncated to local date (using TZID, not UTC).
// SeriesEnd is derived from UNTIL in the RRULE if present; nil for COUNT-only or infinite.
// RRule is the raw RRULE value string (no "RRULE:" prefix).
// ExDates/RDates are copied from the master VEVENT.
// TZID is the IANA timezone from DTSTART's TZID parameter.
type RecurrenceInput struct {
	ExternalKey string      `json:"external_key"` // "<source_name>:<master_uid>"
	SeriesName  string      `json:"series_name"`  // Master VEVENT SUMMARY
	SeriesStart time.Time   `json:"series_start"` // DTSTART truncated to local date (TZID-aware)
	SeriesEnd   *time.Time  `json:"series_end"`   // UNTIL date if present; nil otherwise
	RRule       string      `json:"rrule"`        // RFC 5545 RRULE value (no "RRULE:" prefix)
	ExDates     []time.Time `json:"exdates"`      // EXDATE UTC timestamps
	RDates      []time.Time `json:"rdates"`       // RDATE UTC timestamps
	TZID        string      `json:"tzid"`         // IANA timezone ID
}

// PlaceInput represents a venue/location attached to an event during ingest.
// It intentionally omits contact fields (URL, telephone, email) — those belong
// to a full Place record, not to a location stub provided at ingest time.
type PlaceInput struct {
	ID              string  `json:"@id,omitempty"`
	Name            string  `json:"name,omitempty"`
	StreetAddress   string  `json:"streetAddress,omitempty"`
	AddressLocality string  `json:"addressLocality,omitempty"`
	AddressRegion   string  `json:"addressRegion,omitempty"`
	PostalCode      string  `json:"postalCode,omitempty"`
	AddressCountry  string  `json:"addressCountry,omitempty"`
	Latitude        float64 `json:"latitude,omitempty"`
	Longitude       float64 `json:"longitude,omitempty"`
}

type VirtualLocationInput struct {
	Type string `json:"@type,omitempty"`
	URL  string `json:"url,omitempty"`
	Name string `json:"name,omitempty"`
}

type OrganizationInput struct {
	ID        string `json:"@id,omitempty"`
	Name      string `json:"name,omitempty"`
	URL       string `json:"url,omitempty"`
	Email     string `json:"email,omitempty"`
	Telephone string `json:"telephone,omitempty"`
}

type OfferInput struct {
	URL           string `json:"url,omitempty"`
	Price         string `json:"price,omitempty"`
	PriceCurrency string `json:"priceCurrency,omitempty"`
}

type SourceInput struct {
	AttributionText string `json:"attributionText,omitempty"`
	AttributionURL  string `json:"attributionURL,omitempty"`
	URL             string `json:"url,omitempty"`
	EventID         string `json:"eventId,omitempty"`
	Name            string `json:"name,omitempty"`
	License         string `json:"license,omitempty"`
}

type OccurrenceInput struct {
	StartDate       string `json:"startDate,omitempty"`
	EndDate         string `json:"endDate,omitempty"`
	Timezone        string `json:"timezone,omitempty"`
	DoorTime        string `json:"doorTime,omitempty"`
	AllDay          bool   `json:"allDay,omitempty"`
	VenueID         string `json:"venueId,omitempty"`
	VirtualURL      string `json:"virtualUrl,omitempty"`
	YearWasInferred bool   `json:"yearWasInferred,omitempty"` // True when the occurrence date lacked an explicit year
}

// ValidateEventInput validates event input using production defaults (blocklist active).
// example.com / images.example.com URLs will be rejected as hard errors.
// Use ValidateEventInputWithWarnings with AllowTestDomains:true in test code that needs
// fixture URLs from those domains.
func ValidateEventInput(input EventInput, nodeDomain string) (EventInput, error) {
	result, err := ValidateEventInputWithWarnings(input, nodeDomain, nil, config.ValidationConfig{})
	if err != nil {
		return input, err
	}
	return result.Input, nil
}

// ValidateEventInputWithWarnings validates event input and returns warnings for suspicious data
// that should trigger admin review rather than outright rejection.
//
// If original is provided (non-nil), it compares original dates with normalized dates to detect
// auto-corrections (like correctEndDateTimezoneError) and generates appropriate warnings.
//
// cfg controls optional validation behaviour (e.g. AllowTestDomains).  Pass the zero value for
// production defaults (all guards active).
func ValidateEventInputWithWarnings(input EventInput, nodeDomain string, original *EventInput, cfg config.ValidationConfig) (*ValidationResult, error) {
	var warnings []ValidationWarning

	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, ValidationError{Field: "name", Message: "required"}
	}
	if utf8.RuneCountInString(name) > maxNameLength {
		return nil, ValidationError{Field: "name", Message: "too long"}
	}

	if utf8.RuneCountInString(strings.TrimSpace(input.Description)) > maxDescriptionLength {
		return nil, ValidationError{Field: "description", Message: "too long"}
	}

	// Reject unknown or non-suppressible review-warning codes at the ingest
	// boundary. This is also the batch path's validation: the batch worker calls
	// the same ingest pipeline per event.
	if err := ValidateSuppressReviewWarnings(input.SuppressReviewWarnings); err != nil {
		return nil, ValidationError{Field: "suppress_review_warnings", Message: err.Error()}
	}
	// Normalize (trim, dedupe, sort) so direct callers get a stable value too.
	input.SuppressReviewWarnings = NormalizeReviewWarningCodes(input.SuppressReviewWarnings)

	// All-day detection: an explicit allDay flag, or a bare YYYY-MM-DD
	// startDate, marks the event as date-only.
	//
	// The event-level marker and the per-occurrence marker are inferred
	// independently. Only the CLIENT's explicit event-level allDay flag is
	// propagated to occurrences — the event marker inferred from a date-only
	// startDate is NOT. For an occurrence list, the event startDate is just the
	// first occurrence's date; propagating that inferred marker to every
	// occurrence would wrongly mark later timed occurrences (e.g. a date-only
	// first show followed by a 19:00 second show) as all-day and re-anchor
	// their time to local midnight.
	explicitEventAllDay := input.AllDay
	if explicitEventAllDay || isDateOnly(input.StartDate) {
		input.AllDay = true
	}
	for i := range input.Occurrences {
		if explicitEventAllDay || input.Occurrences[i].AllDay || isDateOnly(input.Occurrences[i].StartDate) {
			input.Occurrences[i].AllDay = true
		}
	}

	// Validate top-level dates if provided (optional if occurrences exist)
	var startTime *time.Time
	var endTime *time.Time
	var err error

	if input.StartDate != "" {
		startTime, err = parseStartDate("startDate", input.StartDate)
		if err != nil {
			return nil, err
		}
	}

	if input.EndDate != "" {
		endTime, err = parseEndDate("endDate", input.EndDate)
		if err != nil {
			return nil, err
		}
	}

	// Detect if normalization auto-corrected reversed dates (only relevant if top-level dates exist)
	// This happens when original had reversed dates but normalized input has corrected dates
	if startTime != nil && original != nil && original.EndDate != "" && input.EndDate != "" && original.EndDate != input.EndDate {
		// Parse original dates to check if they were reversed
		origStart, origStartErr := time.Parse(time.RFC3339, strings.TrimSpace(original.StartDate))
		origEnd, origEndErr := time.Parse(time.RFC3339, strings.TrimSpace(original.EndDate))

		if origStartErr == nil && origEndErr == nil && origEnd.Before(origStart) {
			// Original dates were reversed, normalization corrected them
			// Generate appropriate warning based on the pattern
			gap := origStart.Sub(origEnd)
			origEndHour := origEnd.Hour() // 0-23 in UTC

			// Check if this matches the timezone error pattern:
			// - Early morning end (0-4 AM)
			// - Corrected duration < 7h
			if origEndHour <= 4 && endTime != nil {
				correctedDuration := endTime.Sub(*startTime)
				if correctedDuration > 0 && correctedDuration < 7*time.Hour {
					// High-confidence timezone error correction
					warnings = append(warnings, ValidationWarning{
						Field:   "endDate",
						Message: fmt.Sprintf("endDate was %v before startDate (ending at %02d:00) - auto-corrected as likely timezone error", gap, origEndHour),
						Code:    "reversed_dates_timezone_likely",
					})
				} else {
					// Early morning but unreasonable duration - needs review
					warnings = append(warnings, ValidationWarning{
						Field:   "endDate",
						Message: fmt.Sprintf("endDate was %v before startDate - auto-corrected but needs review", gap),
						Code:    "reversed_dates_corrected_needs_review",
					})
				}
			} else {
				// Not early morning - needs review
				warnings = append(warnings, ValidationWarning{
					Field:   "endDate",
					Message: fmt.Sprintf("endDate was %v before startDate - auto-corrected but needs review", gap),
					Code:    "reversed_dates_corrected_needs_review",
				})
			}
		}
	}

	// Check for reversed dates - this triggers admin review instead of rejection
	if startTime != nil && endTime != nil && endTime.Before(*startTime) {
		gap := startTime.Sub(*endTime)
		endHour := endTime.Hour() // 0-23 in UTC

		// Two categories: timezone_likely (auto-fixed) or needs review
		if endHour <= 4 {
			// Early morning end suggests overnight event
			// Check if corrected event (adding 24h) would be reasonable duration
			correctedEnd := endTime.Add(24 * time.Hour)
			correctedDuration := correctedEnd.Sub(*startTime)

			if correctedDuration > 0 && correctedDuration < 7*time.Hour {
				// Very likely a timezone error on an overnight event
				// (normalization should have fixed this, but if not, flag it)
				warnings = append(warnings, ValidationWarning{
					Field:   "endDate",
					Message: fmt.Sprintf("endDate is %v before startDate and ends at %02d:00 - likely timezone conversion error", gap, endHour),
					Code:    "reversed_dates_timezone_likely",
				})
			} else {
				// Early morning but corrected duration is unreasonable - needs review
				warnings = append(warnings, ValidationWarning{
					Field:   "endDate",
					Message: fmt.Sprintf("endDate is %v before startDate - needs review", gap),
					Code:    "reversed_dates_corrected_needs_review",
				})
			}
		} else {
			// Not early morning - needs review
			warnings = append(warnings, ValidationWarning{
				Field:   "endDate",
				Message: fmt.Sprintf("endDate is %v before startDate - needs review", gap),
				Code:    "reversed_dates_corrected_needs_review",
			})
		}
	}

	if _, err := parseRFC3339Optional("doorTime", input.DoorTime); err != nil {
		return nil, err
	}

	if err := validateVenueDisclosure(&input, cfg.AllowTestDomains); err != nil {
		return nil, err
	}
	if err := validateVirtualLocationDisclosure(input, cfg.AllowTestDomains); err != nil {
		return nil, err
	}
	if input.Location == nil && input.VirtualLocation == nil && input.VenueDisclosure == "" && input.VirtualLocationDisclosure == "" {
		return nil, ValidationError{Field: "location", Message: "location or virtualLocation required"}
	}
	if input.Location != nil {
		if err := validatePlaceInput(*input.Location, nodeDomain); err != nil {
			return nil, err
		}
	}
	if input.VirtualLocation != nil {
		if err := validateVirtualLocationInput(*input.VirtualLocation); err != nil {
			return nil, err
		}
	}
	if input.Organizer != nil {
		if err := validateOrganizationInput(*input.Organizer, nodeDomain); err != nil {
			return nil, err
		}
	}

	if input.Image != "" {
		if err := validateURL(input.Image); err != nil {
			return nil, ValidationError{Field: "image", Message: "invalid URI"}
		}
	}
	if input.URL != "" {
		if err := validateURL(input.URL); err != nil {
			return nil, ValidationError{Field: "url", Message: "invalid URI"}
		}
	}

	// Blocklist: reject example.com / images.example.com test-domain URLs in production.
	// AllowTestDomains bypasses this check (test-only; never set via env var).
	if !cfg.AllowTestDomains {
		if input.URL != "" {
			if host := urlHost(input.URL); isReservedTestDomain(host) {
				return nil, ValidationError{Field: "url", Message: fmt.Sprintf("event URL uses reserved test domain %q; use a real source URL", host)}
			}
		}
		if input.Image != "" {
			if host := urlHost(input.Image); isReservedTestDomain(host) {
				return nil, ValidationError{Field: "image", Message: fmt.Sprintf("event image uses reserved test domain %q; use a real image URL", host)}
			}
		}
	}

	if input.ID != "" {
		if err := validateCanonicalURI(nodeDomain, "events", input.ID); err != nil {
			return nil, ValidationError{Field: "@id", Message: "invalid canonical URI"}
		}
	}

	if err := validateEventLicenses(&input); err != nil {
		return nil, err
	}

	if len(input.SameAs) > 0 {
		normalized, err := normalizeSameAs(nodeDomain, "events", input.SameAs)
		if err != nil {
			return nil, fmt.Errorf("normalize sameAs: %w", err)
		}
		input.SameAs = normalized
	}

	if input.Source != nil && input.Source.URL != "" {
		if err := validateURL(input.Source.URL); err != nil {
			return nil, ValidationError{Field: "source.url", Message: "invalid URI"}
		}
		if strings.TrimSpace(input.Source.EventID) == "" {
			return nil, ValidationError{Field: "source.eventId", Message: "required"}
		}
	}

	// For single-occurrence events (no Occurrences array, but StartDate provided), the
	// parent location must be resolvable at ingest time. A Location must supply either
	// a canonical @id (resolved via GetPlaceByULID) or a name (resolved via UpsertPlace).
	// A Location with neither @id nor name would leave PrimaryVenueID nil, causing the
	// occurrence to violate the occurrence_location_required DB constraint at insert time.
	if len(input.Occurrences) == 0 && input.StartDate != "" {
		if !parentEventProvidesInheritableVenue(input) {
			return nil, ValidationError{
				Field:   "location",
				Message: "single-occurrence event has no resolvable location: provide location.name or a valid location.@id",
			}
		}
	}

	occurrenceWarnings, err := validateOccurrences(input, nodeDomain, original)
	if err != nil {
		return nil, err
	}
	warnings = append(warnings, occurrenceWarnings...)

	input.Name = name
	return &ValidationResult{Input: input, Warnings: warnings}, nil
}

func validateOccurrences(input EventInput, nodeDomain string, original *EventInput) ([]ValidationWarning, error) {
	var warnings []ValidationWarning

	if len(input.Occurrences) == 0 {
		if input.StartDate == "" {
			return nil, ValidationError{Field: "startDate", Message: "required unless occurrences are provided"}
		}
		return nil, nil
	}

	for i, occ := range input.Occurrences {
		fieldPrefix := fmt.Sprintf("occurrences[%d]", i)
		startTime, err := parseStartDate(fieldPrefix+".startDate", occ.StartDate)
		if err != nil {
			return nil, fmt.Errorf("parse occurrence start date: %w", err)
		}
		endTime, err := parseEndDate(fieldPrefix+".endDate", occ.EndDate)
		if err != nil {
			return nil, fmt.Errorf("parse occurrence end date: %w", err)
		}

		// Detect if normalization auto-corrected this occurrence's reversed dates
		if original != nil && i < len(original.Occurrences) {
			origOcc := original.Occurrences[i]
			if origOcc.EndDate != "" && occ.EndDate != "" && origOcc.EndDate != occ.EndDate {
				// Parse original occurrence dates to check if they were reversed
				origStart, origStartErr := time.Parse(time.RFC3339, strings.TrimSpace(origOcc.StartDate))
				origEnd, origEndErr := time.Parse(time.RFC3339, strings.TrimSpace(origOcc.EndDate))

				if origStartErr == nil && origEndErr == nil && origEnd.Before(origStart) {
					// Original dates were reversed, normalization corrected them
					gap := origStart.Sub(origEnd)
					origEndHour := origEnd.Hour()

					if origEndHour <= 4 && endTime != nil {
						correctedDuration := endTime.Sub(*startTime)
						if correctedDuration > 0 && correctedDuration < 7*time.Hour {
							// High-confidence timezone error correction
							warnings = append(warnings, ValidationWarning{
								Field:   fieldPrefix + ".endDate",
								Message: fmt.Sprintf("endDate was %v before startDate (ending at %02d:00) - auto-corrected as likely timezone error", gap, origEndHour),
								Code:    "reversed_dates_timezone_likely",
							})
						} else {
							// Early morning but unreasonable duration - needs review
							warnings = append(warnings, ValidationWarning{
								Field:   fieldPrefix + ".endDate",
								Message: fmt.Sprintf("endDate was %v before startDate - auto-corrected but needs review", gap),
								Code:    "reversed_dates_corrected_needs_review",
							})
						}
					} else {
						// Not early morning - needs review
						warnings = append(warnings, ValidationWarning{
							Field:   fieldPrefix + ".endDate",
							Message: fmt.Sprintf("endDate was %v before startDate - auto-corrected but needs review", gap),
							Code:    "reversed_dates_corrected_needs_review",
						})
					}
				}
			}
		}

		// Check for reversed dates that weren't corrected - generate warnings instead of errors
		if endTime != nil && endTime.Before(*startTime) {
			gap := startTime.Sub(*endTime)
			endHour := endTime.Hour()

			if endHour <= 4 {
				correctedEnd := endTime.Add(24 * time.Hour)
				correctedDuration := correctedEnd.Sub(*startTime)

				if correctedDuration > 0 && correctedDuration < 7*time.Hour {
					warnings = append(warnings, ValidationWarning{
						Field:   fieldPrefix + ".endDate",
						Message: fmt.Sprintf("endDate is %v before startDate and ends at %02d:00 - likely timezone conversion error", gap, endHour),
						Code:    "reversed_dates_timezone_likely",
					})
				} else {
					warnings = append(warnings, ValidationWarning{
						Field:   fieldPrefix + ".endDate",
						Message: fmt.Sprintf("endDate is %v before startDate - needs review", gap),
						Code:    "reversed_dates_corrected_needs_review",
					})
				}
			} else {
				warnings = append(warnings, ValidationWarning{
					Field:   fieldPrefix + ".endDate",
					Message: fmt.Sprintf("endDate is %v before startDate - needs review", gap),
					Code:    "reversed_dates_corrected_needs_review",
				})
			}
		}

		// Check for zero-duration occurrence (endDate equals startDate)
		if endTime != nil && endTime.Equal(*startTime) {
			warnings = append(warnings, ValidationWarning{
				Field:   fieldPrefix + ".endDate",
				Message: "endDate equals startDate — zero-duration occurrence",
				Code:    "zero_duration_occurrence",
			})
		}

		if _, err := parseRFC3339Optional(fieldPrefix+".doorTime", occ.DoorTime); err != nil {
			return nil, fmt.Errorf("parse occurrence door time: %w", err)
		}
		if occ.Timezone != "" {
			if _, err := time.LoadLocation(strings.TrimSpace(occ.Timezone)); err != nil {
				return nil, ValidationError{Field: fieldPrefix + ".timezone", Message: "invalid timezone"}
			}
		}
		if input.VenueDisclosure == VenueDisclosureRegistrationRequired {
			if occ.VenueID != "" {
				return nil, ValidationError{Field: fieldPrefix + ".venueId", Message: "must be omitted when the venue requires registration"}
			}
			if err := validateWithheldVirtualURL(fieldPrefix+".virtualUrl", occ.VirtualURL, input); err != nil {
				return nil, err
			}
		}
		if occ.VirtualURL != "" {
			if err := validateURL(occ.VirtualURL); err != nil {
				return nil, ValidationError{Field: fieldPrefix + ".virtualUrl", Message: "invalid URI"}
			}
		}
		if occ.VenueID != "" {
			if err := validateCanonicalURI(nodeDomain, "places", occ.VenueID); err != nil {
				return nil, ValidationError{Field: fieldPrefix + ".venueId", Message: "invalid canonical URI"}
			}
		}

		// Reject hybrid occurrences: an occurrence must be either physical (venueId)
		// or virtual (virtualUrl), not both.  Persisting both violates the location
		// contract and makes it ambiguous which channel the attendee should use.
		if occ.VenueID != "" && strings.TrimSpace(occ.VirtualURL) != "" {
			return nil, ValidationError{
				Field:   fieldPrefix + ".venueId",
				Message: "occurrence must specify either venueId or virtualUrl, not both",
			}
		}

		// Each occurrence must resolve to a location at create time.
		// An occurrence without its own venueId or virtualUrl inherits from the parent event.
		// Reject explicitly if the occurrence has no venueId/virtualUrl and the parent cannot
		// supply a venue at ingest time (no @id, no name, and no virtual URL).
		if occ.VenueID == "" && strings.TrimSpace(occ.VirtualURL) == "" {
			if !parentEventProvidesInheritableVenue(input) {
				return nil, ValidationError{
					Field:   fieldPrefix + ".venueId",
					Message: "occurrence has no venueId or virtualUrl and parent event has no resolvable location to inherit",
				}
			}
		}
	}

	return warnings, nil
}

// parentEventProvidesInheritableVenue reports whether the event input supplies a location
// that the ingest layer can actually resolve to a PrimaryVenueID for occurrence inheritance.
//
// An explicitly withheld venue is independently inheritable. For public venues:
//  1. input.Location with a non-empty @id — resolved authoritatively via GetPlaceByULID.
//  2. input.Location with a non-empty Name — resolved via UpsertPlace.
//  3. input.VirtualLocation with a non-empty URL — passed through as VirtualURL on the event.
//
// All three are considered resolvable at this stage. The ingest layer performs the
// actual DB lookup for @id-based resolution and will surface a clear error if the
// referenced place does not exist.
func parentEventProvidesInheritableVenue(input EventInput) bool {
	if input.Location != nil {
		if strings.TrimSpace(input.Location.ID) != "" {
			return true // canonical @id — resolved by ingest via GetPlaceByULID
		}
		if strings.TrimSpace(input.Location.Name) != "" {
			return true // name — resolved by ingest via UpsertPlace
		}
	}
	return input.VenueDisclosure == VenueDisclosureRegistrationRequired ||
		input.VirtualLocationDisclosure == VirtualLocationDisclosureRegistrationRequired ||
		(input.VirtualLocation != nil && strings.TrimSpace(input.VirtualLocation.URL) != "")
}

func validatePlaceInput(place PlaceInput, nodeDomain string) error {
	if place.ID == "" && strings.TrimSpace(place.Name) == "" {
		return ValidationError{Field: "location.name", Message: "required"}
	}
	if place.ID != "" {
		if err := validateCanonicalURI(nodeDomain, "places", place.ID); err != nil {
			return ValidationError{Field: "location.@id", Message: "invalid canonical URI"}
		}
	}
	return nil
}

func validateOrganizationInput(org OrganizationInput, nodeDomain string) error {
	if org.ID == "" && strings.TrimSpace(org.Name) == "" {
		return ValidationError{Field: "organizer.name", Message: "required"}
	}
	if org.ID != "" {
		if err := validateCanonicalURI(nodeDomain, "organizations", org.ID); err != nil {
			return ValidationError{Field: "organizer.@id", Message: "invalid canonical URI"}
		}
	}
	if org.URL != "" {
		if err := validateURL(org.URL); err != nil {
			return ValidationError{Field: "organizer.url", Message: "invalid URI"}
		}
	}
	return nil
}

func validateVirtualLocationInput(location VirtualLocationInput) error {
	if strings.TrimSpace(location.URL) == "" {
		return ValidationError{Field: "virtualLocation.url", Message: "required"}
	}
	if err := validateURL(location.URL); err != nil {
		return ValidationError{Field: "virtualLocation.url", Message: "invalid URI"}
	}
	return nil
}

func validateCanonicalURI(nodeDomain, entityPath, value string) error {
	parsed, err := ids.ParseEntityURI(nodeDomain, entityPath, value, "")
	if err != nil {
		return err
	}
	if parsed.Role != ids.RoleCanonical {
		return ids.ErrInvalidURI
	}
	return nil
}

func normalizeSameAs(nodeDomain, entityPath string, values []string) ([]string, error) {
	result := make([]string, 0, len(values))
	for _, value := range values {
		normalized, err := ids.NormalizeSameAs(nodeDomain, entityPath, value)
		if err != nil {
			return nil, ValidationError{Field: "sameAs", Message: "invalid URI"}
		}
		result = append(result, normalized)
	}
	return result, nil
}

func parseRFC3339(field, value string) (*time.Time, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil, ValidationError{Field: field, Message: "required"}
	}
	parsed, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return nil, ValidationError{Field: field, Message: "invalid date-time"}
	}
	return &parsed, nil
}

// isDateOnly reports whether s is a bare calendar date in YYYY-MM-DD form
// (as opposed to an RFC 3339 date-time). Used to distinguish date-only/all-day
// inputs from genuine midnight instants.
func isDateOnly(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) != 10 {
		return false
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

// parseStartDate parses a startDate that may be RFC 3339 or a bare YYYY-MM-DD
// date. Bare dates are interpreted as UTC midnight for validation comparison
// purposes only — the ingest layer re-parses them in the occurrence/default
// timezone. The result is used solely for reversed-date and warning checks.
func parseStartDate(field, value string) (*time.Time, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil, ValidationError{Field: field, Message: "required"}
	}
	if parsed, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return &parsed, nil
	}
	if isDateOnly(trimmed) {
		parsed, err := time.Parse("2006-01-02", trimmed)
		if err != nil {
			return nil, ValidationError{Field: field, Message: "invalid date"}
		}
		return &parsed, nil
	}
	return nil, ValidationError{Field: field, Message: "invalid date-time"}
}

// parseEndDate parses an optional endDate that may be RFC 3339 or a bare
// YYYY-MM-DD date (same semantics as parseStartDate, but optional).
func parseEndDate(field, value string) (*time.Time, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil, nil
	}
	if parsed, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return &parsed, nil
	}
	if isDateOnly(trimmed) {
		parsed, err := time.Parse("2006-01-02", trimmed)
		if err != nil {
			return nil, ValidationError{Field: field, Message: "invalid date"}
		}
		return &parsed, nil
	}
	return nil, ValidationError{Field: field, Message: "invalid date-time"}
}

func parseRFC3339Optional(field, value string) (*time.Time, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return nil, ValidationError{Field: field, Message: "invalid date-time"}
	}
	return &parsed, nil
}

func validateURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ids.ErrInvalidURI
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		return nil
	default:
		return ids.ErrInvalidURI
	}
}

func isCC0License(value string) bool {
	trimmed := strings.TrimSpace(strings.ToLower(value))
	switch trimmed {
	case "https://creativecommons.org/publicdomain/zero/1.0/",
		"http://creativecommons.org/publicdomain/zero/1.0/",
		"cc0",
		"cc0-1.0":
		return true
	default:
		return false
	}
}

// urlHost parses a raw URL and returns its hostname, or empty string on error.
func urlHost(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}

// isReservedTestDomain reports whether host is a reserved test domain that must
// not appear in real event data. This covers example.com and all subdomains
// (RFC 2606 reserves the entire example.com zone).
func isReservedTestDomain(host string) bool {
	return host == "example.com" || strings.HasSuffix(host, ".example.com")
}
