package events

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/ids"
	"github.com/Togather-Foundation/server/internal/geoloc"
	"github.com/rs/zerolog"
)

type IngestResult struct {
	Event         *Event
	IsDuplicate   bool
	IsMerged      bool // true when auto-merged with existing event
	NeedsReview   bool
	Warnings      []ValidationWarning
	PlaceULID     string // ULID of created/matched place (for reconciliation)
	OrganizerULID string // ULID of created/matched organization (for reconciliation)
}

// IngestOptions holds optional parameters for Ingest and IngestWithIdempotency.
// Build via the WithSourceID functional option; zero value is safe for all callers
// that do not need these overrides.
type IngestOptions struct {
	// SourceID overrides source resolution when input.Source is nil.
	// The value must be a valid UUID referencing an existing sources row.
	SourceID string
}

// IngestOption is a functional option for Ingest / IngestWithIdempotency.
type IngestOption func(*IngestOptions)

// WithSourceID sets a pre-resolved source ID on the ingest options.
// It is used only when the event input has no Source.URL — if input.Source.URL
// is present, GetOrCreateSource is called instead and this option is ignored.
// An empty id is a no-op.
func WithSourceID(id string) IngestOption {
	return func(o *IngestOptions) {
		o.SourceID = id
	}
}

type IngestService struct {
	repo              Repository
	nodeDomain        string
	defaultTZ         string
	validationConfig  config.ValidationConfig
	dedupConfig       config.DedupConfig
	geoBoundaryConfig config.GeographicBoundaryConfig
	// locationResolver re-derives an address when the offline parse cannot be
	// placed inside the node's boundary (see resolveLocationOnBoundaryFailure).
	// nil disables the fallback: behaviour is then exactly as before.
	locationResolver geoloc.Resolver
	// locationConflictKm is the distance beyond which a resolution's
	// coordinates contradict coordinates already supplied (see
	// locationEvidenceConflict). Zero uses the package default.
	locationConflictKm float64
	logger             zerolog.Logger
}

func NewIngestService(repo Repository, nodeDomain string, defaultTimezone string, validationConfig config.ValidationConfig, logger zerolog.Logger) *IngestService {
	return &IngestService{
		repo:             repo,
		nodeDomain:       nodeDomain,
		defaultTZ:        defaultTimezone,
		validationConfig: validationConfig.WithDefaults(),
		logger:           logger,
	}
}

// WithDedupConfig sets the deduplication configuration and returns the service for chaining.
func (s *IngestService) WithDedupConfig(cfg config.DedupConfig) *IngestService {
	s.dedupConfig = cfg
	return s
}

// WithLocationResolver enables the geocoder fallback for locations the offline
// parser cannot place. Passing nil (the default) keeps the pure-offline path.
func (s *IngestService) WithLocationResolver(resolver geoloc.Resolver) *IngestService {
	s.locationResolver = resolver
	return s
}

// WithLocationConflictRadiusKM sets how far a resolution's coordinates may be
// from supplied coordinates before the two count as contradictory. Zero keeps
// the package default (50 km).
func (s *IngestService) WithLocationConflictRadiusKM(km float64) *IngestService {
	s.locationConflictKm = km
	return s
}

// WithGeographicBoundaryConfig sets the geographic boundary configuration and returns the service for chaining.
func (s *IngestService) WithGeographicBoundaryConfig(cfg config.GeographicBoundaryConfig) *IngestService {
	s.geoBoundaryConfig = cfg.WithDefaults()
	return s
}

func (s *IngestService) Ingest(ctx context.Context, input EventInput, opts ...IngestOption) (*IngestResult, error) {
	return s.IngestWithIdempotency(ctx, input, "", opts...)
}

func (s *IngestService) IngestWithIdempotency(ctx context.Context, input EventInput, idempotencyKey string, opts ...IngestOption) (*IngestResult, error) {
	var options IngestOptions
	for _, o := range opts {
		o(&options)
	}

	if s == nil || s.repo == nil {
		return nil, fmt.Errorf("ingest: repository not configured")
	}

	if strings.TrimSpace(idempotencyKey) != "" {
		keyEntry, err := s.repo.GetIdempotencyKey(ctx, idempotencyKey)
		if err == nil && keyEntry != nil {
			if keyEntry.EventULID == nil || *keyEntry.EventULID == "" {
				return nil, ErrConflict
			}
			item, err := s.repo.GetByULID(ctx, *keyEntry.EventULID)
			if err != nil {
				return nil, err
			}
			payloadHash, err := hashInput(normalizedInputForHash(input))
			if err != nil {
				return nil, err
			}
			if payloadHash != keyEntry.RequestHash {
				return nil, ErrConflict
			}
			return &IngestResult{Event: item, IsDuplicate: true}, nil
		}
		if err != nil && err != ErrNotFound {
			return nil, err
		}
		payloadHash, err := hashInput(normalizedInputForHash(input))
		if err != nil {
			return nil, err
		}
		_, err = s.repo.InsertIdempotencyKey(ctx, IdempotencyKeyCreateParams{
			Key:         idempotencyKey,
			RequestHash: payloadHash,
			EventID:     "",
			EventULID:   "",
		})
		if err != nil {
			return nil, err
		}
	}

	// Delegate to the shared creation pipeline.
	coreResult, err := s.createEventCore(ctx, input, CreateEventCoreOptions{
		SourceID:       options.SourceID,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		return nil, err
	}

	return coreResult.IngestResult, nil
}

// createOccurrenceTiming applies the persisted occurrence timing rules without
// writing rows. A nil result means the invalid date range is left for review.
func (s *IngestService) createOccurrenceTiming(ctx context.Context, repo Repository, input EventInput, occ *OccurrenceInput) (*OccurrenceCreateParams, error) {
	startDate, endDate, timezone, allDay := input.StartDate, input.EndDate, s.defaultTZ, input.AllDay
	fieldPrefix := ""
	if occ != nil {
		startDate, endDate = occ.StartDate, occ.EndDate
		if tz := strings.TrimSpace(occ.Timezone); tz != "" {
			timezone = tz
		}
		// The event marker describes its first occurrence. Later timed
		// occurrences must retain their own times.
		allDay = occ.AllDay || isDateOnly(occ.StartDate)
		fieldPrefix = "occurrence "
	}

	var start time.Time
	var end *time.Time
	var err error
	if allDay {
		date, err := parseAllDayCivilDate(startDate)
		if err != nil {
			return nil, fmt.Errorf("parse %sstartDate: %w", fieldPrefix, err)
		}
		endDate, err := parseAllDayEndCivilDate(endDate)
		if err != nil {
			return nil, fmt.Errorf("parse %send date: %w", fieldPrefix, err)
		}
		start, end, err = NormalizeOccurrenceAllDay(ctx, repo, date, endDate, true, occurrenceZoneName(timezone, "", s.defaultTZ))
		if err != nil {
			return nil, fmt.Errorf("anchor %sstartDate: %w", fieldPrefix, err)
		}
	} else {
		loc := locationOrUTC(timezone)
		start, err = parseEventStartDate(startDate, loc)
		if err != nil {
			return nil, fmt.Errorf("parse %sstartDate: %w", fieldPrefix, err)
		}
		end, err = parseEventEndDate(endDate, loc)
		if err != nil {
			return nil, fmt.Errorf("parse %send date: %w", fieldPrefix, err)
		}
	}
	if end != nil && end.Before(start) {
		return nil, nil
	}
	return &OccurrenceCreateParams{StartTime: start, EndTime: end, Timezone: timezone, IsAllDay: allDay}, nil
}

// createOccurrencesWithRepo creates occurrences using the provided repository (supports transactions).
func (s *IngestService) createOccurrencesWithRepo(ctx context.Context, repo Repository, event *Event, input EventInput) error {
	if event == nil {
		return fmt.Errorf("create occurrences: missing event")
	}

	if len(input.Occurrences) == 0 {
		timing, err := s.createOccurrenceTiming(ctx, repo, input, nil)
		if err != nil {
			return err
		}
		if timing == nil {
			return nil
		}

		venueID := event.PrimaryVenueID
		// Only set a virtual URL when the occurrence has no physical venue.
		// If both a physical location and a virtualLocation were supplied on the
		// parent event, using the physical venue takes priority — setting virtual
		// here too would create a hybrid occurrence (venue_id AND virtual_url set),
		// violating the location contract (an occurrence is either physical or virtual).
		var virtual *string
		if venueID == nil {
			virtual = nullableString(virtualURL(input))
			if virtual == nil && event.VirtualURL != "" {
				virtual = nullableString(event.VirtualURL)
			}
		}
		occurrence := OccurrenceCreateParams{
			EventID:                 event.ID,
			StartTime:               timing.StartTime,
			EndTime:                 timing.EndTime,
			Timezone:                timing.Timezone,
			IsAllDay:                timing.IsAllDay,
			VenueID:                 venueID,
			VenueWithheld:           input.VenueDisclosure == VenueDisclosureRegistrationRequired,
			VirtualLocationWithheld: input.VirtualLocationDisclosure == VirtualLocationDisclosureRegistrationRequired,
			VirtualURL:              virtual,
		}
		if input.Offers != nil {
			occurrence.TicketURL = nullableString(input.Offers.URL)
			occurrence.PriceCurrency = input.Offers.PriceCurrency
			if price, err := parsePrice(input.Offers.Price); err == nil && price != nil {
				occurrence.PriceMin = price
				occurrence.PriceMax = price
			}
		}
		return repo.CreateOccurrence(ctx, occurrence)
	}

	for i, occ := range input.Occurrences {
		timing, err := s.createOccurrenceTiming(ctx, repo, input, &occ)
		if err != nil {
			return err
		}
		if timing == nil {
			continue
		}

		var door *time.Time
		if occ.DoorTime != "" {
			value, err := time.Parse(time.RFC3339, strings.TrimSpace(occ.DoorTime))
			if err != nil {
				return fmt.Errorf("parse occurrence doorTime: %w", err)
			}
			door = &value
		}
		// Inherit venue/virtual from the parent event when the occurrence
		// doesn't specify its own — mirrors the single-occurrence path above.
		//
		// occ.VenueID is a canonical place URI (e.g. https://host/places/<ULID>).
		// The DB column event_occurrences.venue_id is a UUID.
		// Resolve: parse ULID from URI → look up place row UUID via GetPlaceByULID.
		var venueID *string
		if occ.VenueID != "" {
			parsed, parseErr := ids.ParseEntityURI(s.nodeDomain, "places", occ.VenueID, "")
			if parseErr != nil {
				return fmt.Errorf("create occurrence[%d]: invalid venueId canonical URI %q: %w", i, occ.VenueID, parseErr)
			}
			placeRecord, lookupErr := repo.GetPlaceByULID(ctx, parsed.ULID)
			if lookupErr != nil {
				return fmt.Errorf("create occurrence[%d]: venueId %q not found (place ULID %s): %w", i, occ.VenueID, parsed.ULID, lookupErr)
			}
			venueID = &placeRecord.ID
		}
		if venueID == nil {
			venueID = event.PrimaryVenueID
		}
		virtual := nullableString(occ.VirtualURL)
		// Only inherit the parent's virtualURL when the occurrence has no physical
		// venue of its own. Inheriting it unconditionally creates hybrid occurrences
		// that carry both a physical venue_id and a virtual_url, violating the
		// location contract (an occurrence is either physical or virtual, not both).
		// This mirrors the single-occurrence path where virtualURL is only set when
		// venueID is nil.
		if virtual == nil && venueID == nil && event.VirtualURL != "" {
			virtual = nullableString(event.VirtualURL)
		}
		// Guard: DB requires venue_id OR virtual_url on every occurrence row.
		// Validation should have caught this already, but defend here so a
		// programming error or race doesn't produce a cryptic DB constraint failure.
		if venueID == nil && virtual == nil && input.VenueDisclosure != VenueDisclosureRegistrationRequired && input.VirtualLocationDisclosure != VirtualLocationDisclosureRegistrationRequired {
			return fmt.Errorf("create occurrence[%d]: no venue or virtual URL resolved (occurrence has no venueId/virtualUrl and parent event has no location)", i)
		}
		occurrence := OccurrenceCreateParams{
			EventID:                 event.ID,
			StartTime:               timing.StartTime,
			EndTime:                 timing.EndTime,
			Timezone:                timing.Timezone,
			IsAllDay:                timing.IsAllDay,
			DoorTime:                door,
			VenueID:                 venueID,
			VenueWithheld:           input.VenueDisclosure == VenueDisclosureRegistrationRequired,
			VirtualLocationWithheld: input.VirtualLocationDisclosure == VirtualLocationDisclosureRegistrationRequired,
			VirtualURL:              virtual,
		}
		// Apply event-level offers to each occurrence as defaults
		if input.Offers != nil {
			occurrence.TicketURL = nullableString(input.Offers.URL)
			occurrence.PriceCurrency = input.Offers.PriceCurrency
			if price, err := parsePrice(input.Offers.Price); err == nil && price != nil {
				occurrence.PriceMin = price
				occurrence.PriceMax = price
			}
		}
		if err := repo.CreateOccurrence(ctx, occurrence); err != nil {
			return fmt.Errorf("create occurrence: %w", err)
		}
	}

	return nil
}

// mergeIngestFields keeps a recorded link for a moved feed's existing events
// unless an operator explicitly repairs it. Cross-source merges retain the
// normal trust rules.
func (s *IngestService) mergeIngestFields(ctx context.Context, existing *Event, input EventInput, sourceID string, existingTrust, newTrust int) (UpdateEventParams, bool, error) {
	if sourceID != "" && existing.PublicURL != "" && input.URL != "" && newTrust > existingTrust {
		if registry, ok := s.repo.(interface {
			PreserveMovedFeedEventLink(context.Context, string, string) (bool, error)
		}); ok {
			preserve, err := registry.PreserveMovedFeedEventLink(ctx, sourceID, existing.ID)
			if err != nil {
				return UpdateEventParams{}, false, fmt.Errorf("check feed link replacement policy: %w", err)
			}
			if preserve {
				input.URL = ""
			}
		}
	}
	updates, changed := AutoMergeFields(existing, input, existingTrust, newTrust)
	return updates, changed, nil
}

// recordSourceWithRepo records the source using the provided repository (supports transactions)
func (s *IngestService) recordSourceWithRepo(ctx context.Context, repo Repository, event *Event, input EventInput, sourceID string) error {
	if input.Source == nil || input.Source.URL == "" || sourceID == "" {
		return nil
	}

	payload, err := json.Marshal(input)
	if err != nil {
		return fmt.Errorf("source payload: %w", err)
	}
	payloadHash := sha256.Sum256(payload)

	params := EventSourceCreateParams{
		EventID:       event.ID,
		SourceURL:     input.Source.URL,
		SourceEventID: input.Source.EventID,
		SourceID:      sourceID,
		Payload:       payload,
		PayloadHash:   hex.EncodeToString(payloadHash[:]),
	}

	return repo.CreateSource(ctx, params)
}

// recordSourceForExisting records a new source against an existing event during auto-merge.
// Unlike recordSourceWithRepo, this works outside a transaction and does not fail the
// ingest if source recording fails (the merge already succeeded).
func (s *IngestService) recordSourceForExisting(ctx context.Context, event *Event, input EventInput, sourceID string) error {
	if input.Source == nil || input.Source.URL == "" {
		return nil
	}

	payload, err := json.Marshal(input)
	if err != nil {
		return fmt.Errorf("marshal payload: %w", err)
	}
	payloadHash := sha256.Sum256(payload)

	return s.repo.CreateSource(ctx, EventSourceCreateParams{
		EventID:       event.ID,
		SourceID:      sourceID,
		SourceURL:     input.Source.URL,
		SourceEventID: input.Source.EventID,
		Payload:       payload,
		PayloadHash:   hex.EncodeToString(payloadHash[:]),
	})
}

// logSourceAttributionError reports a failed attribution write against an
// existing event. The merge already succeeded, so this must not fail the
// ingest. A duplicate attribution is expected when the repository predates the
// CreateSource upsert (or a race slips past it) and is only logged at debug;
// any other error is a real provenance gap and is logged as a warning.
func (s *IngestService) logSourceAttributionError(event *Event, sourceID string, err error) {
	if errors.Is(err, ErrDuplicateSourceAttribution) {
		s.logger.Debug().
			Err(err).
			Str("event_ulid", event.ULID).
			Str("source_id", sourceID).
			Msg("source attribution already recorded")
		return
	}
	s.logger.Warn().
		Err(err).
		Str("event_ulid", event.ULID).
		Str("source_id", sourceID).
		Msg("failed to record source attribution for existing event")
}

// primaryVenueKey returns the raw venue key from the input without normalization.
// Deprecated: Use NormalizeVenueKey for dedup hashing. This function is kept for
// backward compatibility in non-dedup contexts.
func primaryVenueKey(input EventInput) string {
	if input.Location != nil {
		if input.Location.ID != "" {
			return input.Location.ID
		}
		return input.Location.Name
	}
	if input.VirtualLocation != nil {
		return input.VirtualLocation.URL
	}
	return ""
}

func locationID(place *PlaceInput) string {
	if place == nil {
		return ""
	}
	return strings.TrimSpace(place.ID)
}

func virtualURL(input EventInput) string {
	if input.VirtualLocation == nil {
		return ""
	}
	return strings.TrimSpace(input.VirtualLocation.URL)
}

func (s *IngestService) resolveCanonicalEventPlace(ctx context.Context, repo Repository, location PlaceInput) (*PlaceRecord, error) {
	locID := locationID(&location)
	parsed, err := ids.ParseEntityURI(s.nodeDomain, "places", locID, "")
	if err != nil {
		return nil, fmt.Errorf("invalid parent location.@id %q: %w", locID, err)
	}
	place, err := repo.GetPlaceByULID(ctx, parsed.ULID)
	if errors.Is(err, ErrNotFound) {
		return nil, ValidationError{
			Field:   "location.@id",
			Message: fmt.Sprintf("canonical place %q not found; ensure the place exists before referencing it by @id", locID),
		}
	}
	if err != nil {
		return nil, fmt.Errorf("resolve parent location.@id %q: %w", locID, err)
	}
	if name := strings.TrimSpace(location.Name); name != "" && !placeNamesMatch(name, place.Name) {
		return nil, ValidationError{
			Field: "location.name",
			Message: fmt.Sprintf(
				"location.name %q does not match the canonical place name %q for @id %s; "+
					"either omit name or correct it to match the referenced place",
				name, place.Name, locID,
			),
		}
	}
	return place, nil
}

// resolvePrimaryEventPlace resolves explicit IDs on the read repository. Named
// places use the existing upsert when a write repository is supplied; preflight
// uses its matching normalized-name lookup without creating any rows.
func (s *IngestService) resolvePrimaryEventPlace(ctx context.Context, readRepo, writeRepo Repository, location PlaceInput) (*PlaceRecord, string, error) {
	if locationID(&location) != "" && s.nodeDomain != "" {
		place, err := s.resolveCanonicalEventPlace(ctx, readRepo, location)
		return place, "", err
	}
	if strings.TrimSpace(location.Name) == "" {
		return nil, "", nil
	}
	if writeRepo != nil {
		return upsertEventPlace(ctx, writeRepo, location)
	}
	place, err := readRepo.FindPlaceByNameAndLocality(ctx, location.Name, location.AddressLocality, normalizeRegion(location.AddressRegion))
	return place, "", err
}

func (s *IngestService) findSimilarEventPlaces(ctx context.Context, repo Repository, location PlaceInput, excludeID string) ([]SimilarPlaceCandidate, error) {
	candidates, err := repo.FindSimilarPlaces(ctx, location.Name, location.AddressLocality, location.AddressRegion, s.dedupConfig.PlaceReviewThreshold)
	if err != nil {
		return nil, err
	}
	var filtered []SimilarPlaceCandidate
	for _, candidate := range candidates {
		if excludeID == "" || candidate.ID != excludeID {
			filtered = append(filtered, candidate)
		}
	}
	return filtered, nil
}

func upsertEventPlace(ctx context.Context, repo Repository, location PlaceInput) (*PlaceRecord, string, error) {
	generatedULID, err := ids.NewULID()
	if err != nil {
		return nil, "", fmt.Errorf("generate place ulid: %w", err)
	}
	place, err := repo.UpsertPlace(ctx, PlaceCreateParams{
		EntityCreateFields: EntityCreateFields{
			ULID: generatedULID, Name: location.Name, StreetAddress: location.StreetAddress,
			PostalCode: location.PostalCode, AddressLocality: location.AddressLocality,
			AddressRegion: normalizeRegion(location.AddressRegion), AddressCountry: location.AddressCountry,
		},
		Latitude: float64PtrNonZero(location.Latitude), Longitude: float64PtrNonZero(location.Longitude),
	})
	return place, generatedULID, err
}

// sourceName returns the human-readable source label.
//
// Only an explicitly supplied name (the scraper's YAML `name:`) is used.
// Names do not participate in URL-based source identity. Unnamed submissions
// use the neutral "unknown" label.
func sourceName(source *SourceInput, fallback string) string {
	if source == nil {
		return fallbackOrUnknown(fallback)
	}
	if name := strings.TrimSpace(source.Name); name != "" {
		return name
	}
	return "unknown"
}

func sourceLicense(input EventInput) string {
	if input.Source != nil {
		if strings.TrimSpace(input.Source.License) != "" {
			return input.Source.License
		}
	}
	return input.License
}

// SourceParamsForFeed builds source registry metadata consistently for ingest,
// config sync, and reconciliation. Existing rows retain their stored policy.
func SourceParamsForFeed(name, feed, license string, trust int) SourceLookupParams {
	input := EventInput{Source: &SourceInput{License: license}}
	return SourceLookupParams{
		Name: name, SourceType: "api", BaseURL: NormalizeFeedURL(feed), FeedURL: feed,
		LicenseURL: sourceLicenseURL(license), LicenseType: sourceLicenseType(input), TrustLevel: trust,
	}
}

func sourceLicenseType(input EventInput) string {
	license := strings.TrimSpace(strings.ToLower(sourceLicense(input)))
	if license == "" {
		return "unknown"
	}
	if resolved, ok := ResolveLicense(license); ok {
		switch resolved.License {
		case LicenseCC0:
			return "CC0"
		case LicenseCCBY:
			return "CC-BY"
		case LicenseToronto:
			return LicenseToronto
		}
	}
	return "unknown"
}

func sourceLicenseURL(value string) string {
	if resolved, ok := ResolveLicense(value); ok {
		return resolved.LicenseURL
	}
	return strings.TrimSpace(value)
}

func fallbackOrUnknown(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "unknown"
	}
	return trimmed
}

// NormalizeFeedURL is the shared source-registry identity form. It follows
// ingest URL normalization (query and fragment removed), and ignores trailing
// slashes for compatibility with the feed-scoped event identity comparison.
// Host spelling and significant path components remain unchanged.
func NormalizeFeedURL(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return trimmed
	}
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	parsed.RawFragment = ""
	return strings.TrimRight(parsed.String(), "/")
}

func licenseURL(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "https://creativecommons.org/publicdomain/zero/1.0/"
	}
	return trimmed
}

func nullableString(value string) *string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

// placeNamesMatch reports whether the submitted name agrees with the canonical
// place name.  The comparison is case-insensitive and trims leading/trailing
// whitespace so minor casing differences don't produce false mismatches.
// This is intentionally lenient — callers should only reject on a mismatch, not
// require an exact byte-for-byte match.
func placeNamesMatch(submitted, canonical string) bool {
	return strings.EqualFold(strings.TrimSpace(submitted), strings.TrimSpace(canonical))
}

// parsePrice parses a user-provided price string into a float64.
// Handles: empty → nil, "Free"/"free" → 0.0, "0" → 0.0, "25.00" → 25.0, "$25" → 25.0
func parsePrice(s string) (*float64, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil, nil
	}
	lower := strings.ToLower(trimmed)
	if lower == "free" {
		zero := 0.0
		return &zero, nil
	}
	// Strip common currency symbols
	trimmed = strings.TrimLeft(trimmed, "$€£¥")
	trimmed = strings.TrimSpace(trimmed)
	if trimmed == "" {
		return nil, nil
	}
	v, err := strconv.ParseFloat(trimmed, 64)
	if err != nil {
		return nil, fmt.Errorf("parse price %q: %w", s, err)
	}
	return &v, nil
}

type futureStart struct {
	field     string
	date      string
	daysAhead int
}

type eventDateReview struct {
	farFuture       *futureStart
	ambiguousFuture *futureStart
	inferredYear    bool
}

// reviewEventDates evaluates the schedule used for occurrence creation. When
// explicit occurrences are present, only their dates and inference flags
// describe the schedule. Each warning points to the first offending start.
func reviewEventDates(input EventInput, defaultTZ string, now time.Time, cfg config.ValidationConfig) eventDateReview {
	var result eventDateReview
	checkStart := func(field, date, timezone string, allDay, inferred bool) {
		result.inferredYear = result.inferredYear || inferred
		ahead, err := startDateLeadTime(date, timezone, allDay, now)
		if err != nil {
			return // Structural date errors are handled by validation.
		}
		if result.farFuture == nil && ahead > time.Duration(cfg.MaxFutureDays)*24*time.Hour {
			result.farFuture = &futureStart{field: field, date: date, daysAhead: int(ahead / (24 * time.Hour))}
		}
		if inferred && result.ambiguousFuture == nil && ahead > time.Duration(cfg.AmbiguousDateMaxFutureDays)*24*time.Hour {
			result.ambiguousFuture = &futureStart{field: field, date: date, daysAhead: int(ahead / (24 * time.Hour))}
		}
	}

	if len(input.Occurrences) == 0 {
		checkStart("startDate", input.StartDate, defaultTZ, input.AllDay, input.YearWasInferred)
		return result
	}
	for i, occ := range input.Occurrences {
		timezone := strings.TrimSpace(occ.Timezone)
		if timezone == "" {
			timezone = defaultTZ
		}
		checkStart(fmt.Sprintf("occurrences[%d].startDate", i), occ.StartDate, timezone, occ.AllDay, occ.YearWasInferred)
	}
	return result
}

func startDateLeadTime(raw, timezone string, allDay bool, now time.Time) (time.Duration, error) {
	if allDay || isDateOnly(raw) {
		// Compare calendar days in the occurrence's zone, independent of DST
		// or the time of day at which the submission was received.
		date, err := parseAllDayCivilDate(raw)
		if err != nil {
			return 0, err
		}
		today := civilDateUTC(now.In(locationOrUTC(timezone)))
		return date.Sub(today), nil
	}

	date, err := parseEventStartDate(raw, nil)
	if err != nil {
		return 0, err
	}
	return date.Sub(now), nil
}

func reviewConfidence(input EventInput, dates eventDateReview, flagged bool, validationConfig config.ValidationConfig) float64 {
	confidence := 0.9
	if strings.TrimSpace(input.Description) == "" {
		confidence -= 0.2
	}
	if validationConfig.RequireImage && strings.TrimSpace(input.Image) == "" {
		confidence -= 0.2
	}
	if dates.farFuture != nil {
		confidence -= 0.2
	}
	if dates.inferredYear {
		confidence -= 0.15
	}
	if flagged {
		confidence -= 0.1
	}
	if confidence < 0 {
		confidence = 0
	}
	return confidence
}

func floatPtr(value float64) *float64 {
	return &value
}

// float64PtrNonZero returns a pointer to the value if non-zero, nil otherwise.
// Used for coordinates where 0 from JSON omitempty means "not provided" rather
// than the actual coordinate 0,0 (Gulf of Guinea). Input PlaceInput uses plain
// float64 with omitempty, so zero genuinely means absent.
func float64PtrNonZero(value float64) *float64 {
	if value == 0 {
		return nil
	}
	return &value
}

// appendQualityWarnings adds synthetic validation warnings for quality issues
// that trigger review but aren't structural validation errors.
// This ensures admins can see WHY an event was flagged for review.
func appendQualityWarnings(warnings []ValidationWarning, input EventInput, dates eventDateReview, linkStatuses map[string]int, validationConfig config.ValidationConfig, logger zerolog.Logger) []ValidationWarning {
	logger.Debug().
		Str("event_name", input.Name).
		Int("initial_warnings", len(warnings)).
		Str("has_description", fmt.Sprintf("%v", input.Description != "")).
		Str("has_image", fmt.Sprintf("%v", input.Image != "")).
		Msg("appendQualityWarnings: START")

	// Pre-allocate capacity for expected quality warnings to avoid reallocation:
	// - Up to 4 deterministic warnings (description, image, future date, confidence)
	// - Plus variable link check failures
	// Conservative estimate: assume max 2 link failures in typical case
	expectedCapacity := len(warnings) + 6
	result := make([]ValidationWarning, len(warnings), expectedCapacity)
	copy(result, warnings)

	// Check for missing description
	if strings.TrimSpace(input.Description) == "" {
		result = append(result, ValidationWarning{
			Field:   "description",
			Message: "Event is missing a description. A description helps users understand what the event is about.",
			Code:    "missing_description",
		})
	}

	// Check for missing image (only if configured to require it)
	if validationConfig.RequireImage && strings.TrimSpace(input.Image) == "" {
		result = append(result, ValidationWarning{
			Field:   "image",
			Message: "Event is missing an image. Images significantly improve event discoverability and appeal.",
			Code:    "missing_image",
		})
	}

	if future := dates.farFuture; future != nil {
		result = append(result, ValidationWarning{
			Field:   future.field,
			Message: fmt.Sprintf("Event start date %s is more than %d days in the future. This may indicate a data quality issue.", future.date, validationConfig.MaxFutureDays),
			Code:    "too_far_future",
		})
	}

	if future := dates.ambiguousFuture; future != nil {
		result = append(result, ValidationWarning{
			Field:   future.field,
			Message: fmt.Sprintf("Event date %s has an inferred year (no explicit year in source) and falls %d days in the future (threshold: %d days). Review needed to confirm correct year.", future.date, future.daysAhead, validationConfig.AmbiguousDateMaxFutureDays),
			Code:    "ambiguous_year_far_future",
			Details: map[string]any{
				"days_ahead":    future.daysAhead,
				"threshold":     validationConfig.AmbiguousDateMaxFutureDays,
				"inferred_date": future.date,
			},
		})
	}

	// Check for low confidence score
	confidence := reviewConfidence(input, dates, false, validationConfig)
	if confidence < validationConfig.ReviewConfidenceThreshold {
		result = append(result, ValidationWarning{
			Field:   "event",
			Message: fmt.Sprintf("Event has low data quality score (%.0f%%). Review recommended.", confidence*100),
			Code:    "low_confidence",
		})
	}

	// Check for multi-session / recurring events
	if !input.SkipMultiSessionCheck {
		if isMulti, reason := IsMultiSessionEvent(input); isMulti {
			result = append(result, ValidationWarning{
				Field:   "event",
				Message: fmt.Sprintf("Event appears to be a multi-session or recurring event: %s. Review recommended to split into individual occurrences or confirm as single event.", reason),
				Code:    "multi_session_likely",
			})
		}
	}

	// Check for failed link checks (if provided)
	for url, code := range linkStatuses {
		if code >= 400 {
			result = append(result, ValidationWarning{
				Field:   "url",
				Message: fmt.Sprintf("Link check failed for %s (HTTP %d)", url, code),
				Code:    "link_check_failed",
			})
		}
	}

	logger.Debug().
		Str("event_name", input.Name).
		Int("final_warnings", len(result)).
		Int("added_warnings", len(result)-len(warnings)).
		Msg("appendQualityWarnings: END")

	return result
}

func normalizedInputForHash(input EventInput) EventInput {
	normalized := NormalizeEventInput(input)
	// The suppression list is a policy hint, not event data. Excluding it keeps
	// the idempotency request hash stable when a source adds/removes a code
	// between submissions of the same event.
	normalized.SuppressReviewWarnings = nil
	return normalized
}

func hashInput(input EventInput) (string, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return "", fmt.Errorf("hash input: %w", err)
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

// Helper functions for review queue workflow

// stillHasSameIssues checks if the new warnings match the previously rejected warnings
func stillHasSameIssues(oldWarningsJSON []byte, newWarnings []ValidationWarning) bool {
	if len(oldWarningsJSON) == 0 {
		return len(newWarnings) == 0
	}

	var oldWarnings []ValidationWarning
	if err := json.Unmarshal(oldWarningsJSON, &oldWarnings); err != nil {
		return false
	}

	// Build maps of warning codes for comparison
	oldCodes := make(map[string]bool)
	for _, w := range oldWarnings {
		oldCodes[w.Code] = true
	}
	newCodes := make(map[string]bool)
	for _, w := range newWarnings {
		newCodes[w.Code] = true
	}

	// Check if the sets of warning codes match
	if len(oldCodes) != len(newCodes) {
		return false
	}
	for code := range oldCodes {
		if !newCodes[code] {
			return false
		}
	}
	return true
}

// isEventPast checks if an event has already ended
func isEventPast(endTime *time.Time) bool {
	if endTime == nil {
		return false
	}
	return endTime.Before(time.Now())
}

// toJSON marshals a value to JSON
func toJSON(v any) ([]byte, error) {
	return json.Marshal(v)
}

// reconstructPayloadFromEvent builds a JSON representation of a stored event
// for use in review queue entries. This is NOT the original EventInput — it's
// a "reconstructed snapshot" containing the event's current stored data so
// reviewers can compare near-duplicate pairs side-by-side.
func reconstructPayloadFromEvent(event *Event) ([]byte, error) {
	if event == nil {
		return []byte("{}"), fmt.Errorf("reconstruct payload: nil event")
	}
	payload := map[string]any{
		"_reconstructed": true, // flag so UI knows this isn't an original submission
		"name":           event.Name,
	}

	if event.Synthetic {
		payload["sel:synthetic"] = true
	}
	if event.Description != "" {
		payload["description"] = event.Description
	}
	if event.ImageURL != "" {
		payload["image"] = event.ImageURL
	}
	if event.PublicURL != "" {
		payload["url"] = event.PublicURL
	}
	if event.VirtualURL != "" {
		payload["virtual_url"] = event.VirtualURL
	}
	if len(event.Keywords) > 0 {
		payload["keywords"] = event.Keywords
	}
	if len(event.InLanguage) > 0 {
		payload["in_language"] = event.InLanguage
	}
	if event.IsAccessibleForFree != nil {
		payload["is_accessible_for_free"] = *event.IsAccessibleForFree
	}
	if event.AttendanceMode != "" {
		payload["attendance_mode"] = event.AttendanceMode
	}
	if event.VirtualLocationDisclosure != "" {
		payload["virtual_location_disclosure"] = event.VirtualLocationDisclosure
	}
	if event.EventStatus != "" {
		payload["event_status"] = event.EventStatus
	}
	if event.EventDomain != "" {
		payload["event_domain"] = event.EventDomain
	}

	// Include occurrence data (schedule)
	if len(event.Occurrences) > 0 {
		occs := make([]map[string]any, 0, len(event.Occurrences))
		for _, occ := range event.Occurrences {
			o := map[string]any{
				"start_date": occ.StartTime.Format(time.RFC3339),
			}
			if occ.EndTime != nil {
				o["end_date"] = occ.EndTime.Format(time.RFC3339)
			}
			if occ.Timezone != "" {
				o["timezone"] = occ.Timezone
			}
			if occ.DoorTime != nil {
				o["door_time"] = occ.DoorTime.Format(time.RFC3339)
			}
			if occ.VirtualURL != nil && *occ.VirtualURL != "" {
				o["virtual_url"] = *occ.VirtualURL
			}
			if occ.TicketURL != "" {
				o["ticket_url"] = occ.TicketURL
			}
			if occ.PriceMin != nil {
				o["price_min"] = *occ.PriceMin
			}
			if occ.PriceMax != nil {
				o["price_max"] = *occ.PriceMax
			}
			if occ.PriceCurrency != "" {
				o["price_currency"] = occ.PriceCurrency
			}
			if occ.Availability != "" {
				o["availability"] = occ.Availability
			}
			occs = append(occs, o)
		}
		payload["occurrences"] = occs
	}

	// Include identifiers for cross-referencing
	payload["ulid"] = event.ULID
	payload["lifecycle_state"] = event.LifecycleState
	if event.DedupHash != "" {
		payload["dedup_hash"] = event.DedupHash
	}
	if event.PrimaryVenueID != nil {
		payload["primary_venue_id"] = *event.PrimaryVenueID
	}
	if event.PrimaryVenueULID != nil {
		payload["primary_venue_ulid"] = *event.PrimaryVenueULID
	}
	if event.OrganizerID != nil {
		payload["organizer_id"] = *event.OrganizerID
	}

	// Emit top-level startDate/endDate and location.name in camelCase so the review
	// queue frontend (extractMergeFields) can display date and venue without needing
	// to parse the occurrences array.
	// startDate = first occurrence start; endDate = last occurrence end (series span).
	if len(event.Occurrences) > 0 {
		first := event.Occurrences[0]
		last := event.Occurrences[len(event.Occurrences)-1]
		payload["startDate"] = first.StartTime.UTC().Format(time.RFC3339)
		if last.EndTime != nil {
			payload["endDate"] = last.EndTime.UTC().Format(time.RFC3339)
		} else if first.EndTime != nil {
			payload["endDate"] = first.EndTime.UTC().Format(time.RFC3339)
		}
	}
	if event.PrimaryVenueName != nil && *event.PrimaryVenueName != "" {
		payload["location"] = map[string]any{"name": *event.PrimaryVenueName}
	}

	return json.Marshal(payload)
}

// nearDupNewEventData holds the data to embed from the newly-ingested event
// so the review queue can render a side-by-side diff card.
type nearDupNewEventData struct {
	Name      string
	StartDate string // RFC3339, empty if unknown
	EndDate   string // RFC3339, empty if unknown
	VenueName string // empty if unknown
}

// nearDuplicateWarnings generates validation warnings for an existing event
// being flagged as a near-duplicate of a newly ingested event.
func nearDuplicateWarnings(existingEvent *Event, newEventULID string, newEvent nearDupNewEventData) ([]byte, error) {
	msg := fmt.Sprintf("This existing event may be a near-duplicate of newly ingested event %s", newEventULID)
	if existingEvent != nil && existingEvent.Name != "" {
		msg = fmt.Sprintf("Existing event %q may be a near-duplicate of newly ingested event %s", existingEvent.Name, newEventULID)
	}

	details := map[string]any{
		"new_event_name": newEvent.Name,
		"new_event_ulid": newEventULID,
	}
	if newEvent.StartDate != "" {
		details["new_event_startDate"] = newEvent.StartDate
	}
	if newEvent.EndDate != "" {
		details["new_event_endDate"] = newEvent.EndDate
	}
	if newEvent.VenueName != "" {
		details["new_event_venue"] = newEvent.VenueName
	}

	warnings := []ValidationWarning{
		{
			Field:   "near_duplicate",
			Code:    "near_duplicate_of_new_event",
			Message: msg,
			Details: details,
		},
	}
	return json.Marshal(warnings)
}

// locationOrUTC loads a time.Location from an IANA timezone name, falling back
// to UTC for empty or unloadable names.
func locationOrUTC(tz string) *time.Location {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}
	return loc
}

// parseEventStartDate parses a startDate value that may be RFC 3339 or a bare
// YYYY-MM-DD date. Bare dates are interpreted as midnight in loc (the
// occurrence/default timezone) so the stored instant renders to the correct
// local civil date for all-day events.
func parseEventStartDate(raw string, loc *time.Location) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if t, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return t, nil
	}
	if isDateOnly(trimmed) {
		if loc == nil {
			loc = time.UTC
		}
		return time.ParseInLocation("2006-01-02", trimmed, loc)
	}
	return time.Time{}, fmt.Errorf("invalid startDate %q", raw)
}

// parseEventEndDate parses an optional endDate value that may be RFC 3339 or a
// bare YYYY-MM-DD date (same semantics as parseEventStartDate, but optional).
func parseEventEndDate(raw string, loc *time.Location) (*time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return &t, nil
	}
	if isDateOnly(trimmed) {
		if loc == nil {
			loc = time.UTC
		}
		t, err := time.ParseInLocation("2006-01-02", trimmed, loc)
		if err != nil {
			return nil, fmt.Errorf("invalid endDate %q: %w", raw, err)
		}
		return &t, nil
	}
	return nil, fmt.Errorf("invalid endDate %q", raw)
}

// parseAllDayCivilDate extracts the civil date an all-day input value carries:
//   - a bare YYYY-MM-DD string is that calendar date; and
//   - an RFC 3339 value is its local date in the value's own offset/zone.
//
// It returns a date-only value at midnight UTC. It deliberately does not turn
// the date into an instant: the anchoring authority (the database, via
// AllDayAnchorer.AnchorAllDayOccurrence) applies the occurrence's zone with its
// own tzdata, the same data the generated local_date/local_start_time columns
// use.
func parseAllDayCivilDate(raw string) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if t, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return civilDateUTC(t), nil
	}
	if isDateOnly(trimmed) {
		t, err := time.Parse("2006-01-02", trimmed)
		if err != nil {
			return time.Time{}, fmt.Errorf("invalid startDate %q: %w", raw, err)
		}
		return civilDateUTC(t), nil
	}
	return time.Time{}, fmt.Errorf("invalid startDate %q", raw)
}

// parseAllDayEndCivilDate is the optional-end variant of parseAllDayCivilDate.
func parseAllDayEndCivilDate(raw string) (*time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	t, err := parseAllDayCivilDate(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid endDate %q: %w", raw, err)
	}
	return &t, nil
}

// reviewSnapshotSchedule uses the top-level dates when supplied and falls back
// to the first explicit occurrence when the schedule has no top-level start.
func reviewSnapshotSchedule(input EventInput) OccurrenceInput {
	if input.StartDate == "" && len(input.Occurrences) > 0 {
		return input.Occurrences[0]
	}
	return OccurrenceInput{StartDate: input.StartDate, EndDate: input.EndDate, AllDay: input.AllDay}
}

// parseEventTimes uses the same all-day anchoring authority as the occurrence writer.
func (s *IngestService) parseEventTimes(ctx context.Context, anchorer AllDayAnchorer, schedule OccurrenceInput) (time.Time, *time.Time, error) {
	loc := occurrenceZone(strings.TrimSpace(schedule.Timezone), "", s.defaultTZ)
	if schedule.AllDay {
		startDate, err := parseAllDayCivilDate(schedule.StartDate)
		if err != nil {
			return time.Time{}, nil, fmt.Errorf("parse all-day startDate for review queue: %w", err)
		}
		endDate, err := parseAllDayEndCivilDate(schedule.EndDate)
		if err != nil {
			return time.Time{}, nil, fmt.Errorf("parse all-day endDate for review queue: %w", err)
		}
		start, end, err := NormalizeOccurrenceAllDay(ctx, anchorer, startDate, endDate, true, loc.String())
		if err != nil {
			return time.Time{}, nil, fmt.Errorf("anchor all-day review queue dates: %w", err)
		}
		return start, end, nil
	}

	start, err := parseEventStartDate(schedule.StartDate, loc)
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("parse startDate for review queue: %w", err)
	}
	end, err := parseEventEndDate(schedule.EndDate, loc)
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("parse endDate for review queue: %w", err)
	}
	return start, end, nil
}

// parseEventTimesFromEvent extracts start/end times from an existing Event's first occurrence.
// Used when creating review queue entries for existing near-duplicate events.
func parseEventTimesFromEvent(event *Event) (time.Time, *time.Time) {
	if len(event.Occurrences) == 0 {
		return time.Time{}, nil
	}
	occ := event.Occurrences[0]
	return occ.StartTime, occ.EndTime
}

// eventAllDayFromEvent reports whether an existing Event's first occurrence is
// all-day, so the marker survives review-queue reconstruction paths.
func eventAllDayFromEvent(event *Event) bool {
	if event == nil {
		return false
	}
	return len(event.Occurrences) > 0 && event.Occurrences[0].IsAllDay
}

// stringOrEmpty safely extracts string from pointer or returns empty string
func stringOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// timeOrZero safely extracts time from pointer or returns zero time
func timeOrZero(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

// Helper functions shared with tests
func stringPtr(s string) *string {
	return &s
}
