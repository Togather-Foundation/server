package events

import (
	"context"
	"errors"
	"time"
)

var ErrNotFound = errors.New("event not found")

var ErrSearchTimeout = errors.New("event text search timed out")

var ErrConflict = errors.New("event conflict")

// ErrRetryable indicates a transient database contention failure — a lock
// timeout, deadlock detection or serialisation failure — where the caller
// should retry the whole operation. The failed attempt rolls back, so no
// partial write is kept.
var ErrRetryable = errors.New("retryable database contention")

// ErrDuplicateSourceAttribution indicates the event_sources row for this
// (event, source, source_url) already exists. Repositories translate the
// underlying unique-violation into this sentinel so domain code can treat a
// repeated attribution write as non-fatal without importing a database driver.
var ErrDuplicateSourceAttribution = errors.New("duplicate event source attribution")

// ErrOccurrenceOverlap is returned when a new occurrence would overlap an existing one.
var ErrOccurrenceOverlap = errors.New("occurrence overlaps an existing occurrence")

// Consolidation error sentinels
var ErrConsolidateNoRetire = errors.New("consolidate: retire list is required and must contain at least one event ULID")
var ErrConsolidateBothEventFields = errors.New("consolidate: event and event_ulid are mutually exclusive — supply one or the other")
var ErrConsolidateNoEventField = errors.New("consolidate: one of event or event_ulid is required")
var ErrConsolidateCanonicalInRetire = errors.New("consolidate: canonical event ULID cannot be in the retire list")
var ErrConsolidateRetiredAlreadyDeleted = errors.New("consolidate: one or more retire targets are already deleted")

// ErrLastOccurrence is returned when an admin attempts to delete the last remaining
// occurrence on an event; doing so would leave the event in an invalid state.
var ErrLastOccurrence = errors.New("cannot delete the last occurrence of an event")

// ErrOccurrenceLocationRequired is returned when an occurrence has neither a venue_id
// nor a virtual_url, violating the occurrence_location_required DB constraint.
var ErrOccurrenceLocationRequired = errors.New("occurrence must have a venue or virtual URL")

// ErrAlreadyMerged is returned when attempting to merge an entity that has
// already been merged into another entity by a concurrent operation.
var ErrAlreadyMerged = errors.New("entity already merged")

// MergeResult is returned by MergePlaces/MergeOrganizations to communicate
// the canonical entity ID when a concurrent merge was detected.
type MergeResult struct {
	// CanonicalID is the UUID of the entity that should be used.
	// When the merge succeeds normally, this equals the primaryID passed in.
	// When the duplicate was already merged by another goroutine, this is
	// the ID at the end of the merge chain.
	CanonicalID string
	// AlreadyMerged is true when the duplicate had already been merged
	// by a concurrent operation, making this call a no-op.
	AlreadyMerged bool
}

// RecurrenceRule holds canonical recurrence data for an event series.
// RRule is stored and exposed WITHOUT the "RRULE:" prefix — value only
// (e.g. "FREQ=WEEKLY;BYDAY=MO,WE", not "RRULE:FREQ=WEEKLY;BYDAY=MO,WE").
// The serializer adds the "RRULE:" property prefix on wire output.
type RecurrenceRule struct {
	RRule       string      // RFC 5545 RRULE value string (no "RRULE:" prefix)
	ExDates     []time.Time // UTC timestamps excluded from recurrence set (EXDATE)
	RDates      []time.Time // UTC timestamps added to recurrence set (RDATE)
	TZID        string      // IANA timezone from event_series.schedule_timezone
	SeriesStart *time.Time  // series_start_date from event_series (nil if absent)
	SeriesEnd   *time.Time  // series_end_date from event_series (nil if absent)
}

type Event struct {
	Synthetic                 bool
	ID                        string
	ULID                      string
	Name                      string
	Description               string
	Attributions              []LicenseAttribution
	LicenseURL                string
	LicenseStatus             string
	DedupHash                 string
	LifecycleState            string
	EventStatus               string
	AttendanceMode            string
	VirtualLocationDisclosure string
	VenueDisclosure           string
	PublicLocality            *PublicLocality
	EventDomain               string
	OrganizerID               *string
	OrganizerULID             *string // ULID from organizations.ulid (for API)
	PrimaryVenueID            *string // UUID from events.primary_venue_id (for DB operations)
	PrimaryVenueULID          *string // ULID from places.ulid (for URI building)
	PrimaryVenueName          *string // Name from places.name (for display/payload reconstruction)
	VirtualURL                string
	ImageURL                  string
	PublicURL                 string
	Confidence                *float64
	QualityScore              *int
	Keywords                  []string
	InLanguage                []string
	IsAccessibleForFree       *bool
	FederationURI             *string
	SeriesID                  *string         // non-nil when event belongs to a series
	Recurrence                *RecurrenceRule // non-nil when series has a canonical RRULE
	Occurrences               []Occurrence
	CreatedAt                 time.Time
	UpdatedAt                 time.Time
	PublishedAt               *time.Time
}

type Occurrence struct {
	ID        string
	StartTime time.Time
	EndTime   *time.Time
	Timezone  string
	IsAllDay  bool
	// LocalDate and LocalEndDate are the civil dates PostgreSQL derives from
	// the instants (start_time/end_time AT TIME ZONE timezone). They are the
	// authority for re-anchoring a stored date-only row: never re-derive a
	// stored date from the instant with the host's tzdata.
	LocalDate               time.Time
	LocalEndDate            *time.Time
	DoorTime                *time.Time
	VenueID                 *string // UUID from event_occurrences.venue_id (for DB operations)
	VenueULID               *string // ULID from places.ulid (for URI building)
	VenueWithheld           bool
	VirtualLocationWithheld bool
	VirtualURL              *string
	TicketURL               string
	PriceMin                *float64
	PriceMax                *float64
	PriceCurrency           string
	Availability            string
}

// UpsertEventSeriesParams are the parameters for creating or updating an event_series row.
// ExternalKey is the upsert key ("<source_name>:<master_uid>") within the synthetic or ordinary namespace.
// On conflict, series_start_date, series_end_date, rrule, exdates, rdates, and
// schedule_timezone are updated to reflect the latest feed state.
type UpsertEventSeriesParams struct {
	Synthetic   bool
	ExternalKey string
	Name        string
	SeriesStart time.Time  // truncated to local date via TZID
	SeriesEnd   *time.Time // nil when UNTIL is absent (COUNT-only or infinite)
	RRule       string     // RFC 5545 RRULE value (no "RRULE:" prefix)
	ExDates     []time.Time
	RDates      []time.Time
	TZID        string // IANA timezone; empty → "UTC"
}

// UpsertEventSeriesResult is returned by UpsertEventSeries.
// SeriesID is the UUID of the upserted event_series row.
type UpsertEventSeriesResult struct {
	SeriesID string
}

type EventCreateParams struct {
	Synthetic                 bool
	ULID                      string
	Name                      string
	Description               string
	LifecycleState            string
	EventDomain               string
	AttendanceMode            string
	VirtualLocationDisclosure string
	PublicLocality            *PublicLocality
	OrganizerID               *string
	PrimaryVenueID            *string
	VirtualURL                string
	ImageURL                  string
	PublicURL                 string
	Keywords                  []string
	InLanguage                []string
	IsAccessibleForFree       *bool
	Attributions              []LicenseAttribution
	LicenseURL                string
	LicenseStatus             string
	DedupHash                 string
	Confidence                *float64
	QualityScore              *int
	OriginNodeID              *string
	SeriesID                  *string // non-nil when this event belongs to a recurring series
}

type OccurrenceCreateParams struct {
	EventID                 string
	StartTime               time.Time
	EndTime                 *time.Time
	Timezone                string
	IsAllDay                bool
	DoorTime                *time.Time
	VenueID                 *string
	VenueWithheld           bool
	VirtualLocationWithheld bool
	VirtualURL              *string
	TicketURL               *string
	PriceMin                *float64
	PriceMax                *float64
	PriceCurrency           string
	Availability            string
}

// OccurrenceUpdateParams holds PATCH-semantic updates for a single occurrence.
// Pointer fields that are nil are left unchanged. Fields that can be explicitly
// cleared (end_time, door_time, venue_id, virtual_url, price_min, price_max)
// use a Set/Value pair: Set=true, Value=nil means "set to NULL".
type OccurrenceUpdateParams struct {
	StartTime     *time.Time
	EndTime       *time.Time
	EndTimeSet    bool
	Timezone      *string
	IsAllDay      *bool
	DoorTime      *time.Time
	DoorTimeSet   bool
	VenueID       *string
	VenueIDSet    bool
	PublishVenue  bool
	VirtualURL    *string
	VirtualURLSet bool
	TicketURL     *string
	TicketURLSet  bool
	PriceMin      *float64
	PriceMinSet   bool
	PriceMax      *float64
	PriceMaxSet   bool
	PriceCurrency *string
	Availability  *string
}

type EventSourceCreateParams struct {
	EventID       string
	SourceID      string
	SourceURL     string
	SourceEventID string
	Payload       []byte
	PayloadHash   string
	Confidence    *float64
}

type IdempotencyKey struct {
	Key         string
	RequestHash string
	EventID     *string
	EventULID   *string
}

type IdempotencyKeyCreateParams struct {
	Key         string
	RequestHash string
	EventID     string
	EventULID   string
}

type SourceLookupParams struct {
	// AllowNameUpdate authorizes an explicit config sync to rename an existing
	// canonical or adopted source. Ingest only initializes labels on new rows.
	AllowNameUpdate bool
	// RequirePolicyMatch makes config sync refuse conflicting canonical policy.
	// Ingest leaves this false so new submissions cannot overwrite stored policy.
	RequirePolicyMatch bool
	Name               string
	SourceType         string
	BaseURL            string
	LicenseURL         string
	LicenseType        string
	TrustLevel         int
	// FeedURL is the concrete feed URL and the canonical source identity.
	// BaseURL is a legacy fallback for callers that have not supplied FeedURL.
	FeedURL string
}

type Filters struct {
	Latitude       *float64
	Longitude      *float64
	RadiusKm       *float64
	StartDate      *time.Time
	EndDate        *time.Time
	City           string
	Region         string
	VenueULID      string
	OrganizerULID  string
	LifecycleState string
	Query          string
	Keywords       []string
	Domain         string
	// PublicOnly restricts results to publicly visible lifecycle states
	// (see PubliclyVisible). Anonymous/public surfaces set this; admin
	// surfaces leave it false to see every state.
	PublicOnly bool
}

type Pagination struct {
	IncludeTotal bool
	Limit        int
	After        string
}

type ListResult struct {
	Total      *int64
	Events     []Event
	NextCursor string
}

type Repository interface {
	List(ctx context.Context, filters Filters, pagination Pagination) (ListResult, error)
	GetByULID(ctx context.Context, ulid string) (*Event, error)
	// GetPublicByULID fetches an event only when it is publicly visible
	// (see PubliclyVisible). Deleted events are still returned so callers can
	// serve the 410 tombstone, but only when events.first_published_at IS NOT
	// NULL (the trigger-maintained "was ever public" signal); events that were
	// never public (draft/pending_review, including rejected submissions)
	// return ErrNotFound.
	GetPublicByULID(ctx context.Context, ulid string) (*Event, error)
	Create(ctx context.Context, params EventCreateParams) (*Event, error)
	CreateOccurrence(ctx context.Context, params OccurrenceCreateParams) error
	CreateSource(ctx context.Context, params EventSourceCreateParams) error
	// FindByFeedEventID looks up an event previously ingested from a feed,
	// identified by the pair (feedURL, sourceEventID). Identity is scoped to the
	// feed URL, not to a `sources` row: a feed used to acquire several source
	// rows without its events becoming duplicates. URLs are normalised before
	// storage (query and fragment stripped) and compared with trailing slashes
	// ignored on both sides (see feed_identity.go).
	FindByFeedEventID(ctx context.Context, feedURL string, sourceEventID string, synthetic bool) (*Event, error)
	// FindByDedupHash matches events with the same synthetic classification.
	FindByDedupHash(ctx context.Context, dedupHash string, synthetic bool) (*Event, error)
	GetOrCreateSource(ctx context.Context, params SourceLookupParams) (string, error)
	GetIdempotencyKey(ctx context.Context, key string) (*IdempotencyKey, error)
	InsertIdempotencyKey(ctx context.Context, params IdempotencyKeyCreateParams) (*IdempotencyKey, error)
	UpdateIdempotencyKeyEvent(ctx context.Context, key string, eventID string, eventULID string) error
	UpsertPlace(ctx context.Context, params PlaceCreateParams) (*PlaceRecord, error)
	FindPlaceByNameAndLocality(ctx context.Context, name, locality, region string) (*PlaceRecord, error)
	EventSuppressesCrossWeekWarning(ctx context.Context, eventID string) (bool, error)
	// UpsertEventSeries creates or updates an event_series row identified by ExternalKey and Synthetic.
	// On conflict, series_start_date, series_end_date, rrule, exdates,
	// rdates, and schedule_timezone are updated. Returns the UUID of the series row.
	// Must be called inside a transaction (uses the same db connection as the caller).
	UpsertEventSeries(ctx context.Context, params UpsertEventSeriesParams) (*UpsertEventSeriesResult, error)
	// GetPlaceByULID looks up a place row by its ULID and returns its UUID and ULID.
	// Used to resolve occurrence venueId canonical URIs (which carry the ULID) to the
	// underlying DB UUID required by event_occurrences.venue_id.
	// Returns ErrNotFound when no matching place row exists.
	GetPlaceByULID(ctx context.Context, ulid string) (*PlaceRecord, error)
	UpsertOrganization(ctx context.Context, params OrganizationCreateParams) (*OrganizationRecord, error)

	// GetPlaceByID resolves a place by its internal UUID, returning the ULID and name.
	// Used by the merge path to build tombstones from UUID-keyed merge parameters.
	GetPlaceByID(ctx context.Context, id string) (*PlaceRecord, error)
	// GetOrganizationByID resolves an organization by its internal UUID, returning the
	// ULID and name. Used by the merge path to build tombstones.
	GetOrganizationByID(ctx context.Context, id string) (*OrganizationRecord, error)

	// Trust level queries for auto-merge
	GetSourceTrustLevel(ctx context.Context, eventID string) (int, error)
	GetSourceTrustLevelBySourceID(ctx context.Context, sourceID string) (int, error)

	// Near-duplicate detection (Layer 2). startTime is in the occurrence timezone
	// for matching local civil dates.
	FindNearDuplicates(ctx context.Context, venueID string, startTime time.Time, eventName string, threshold float64, synthetic bool) ([]NearDuplicateCandidate, error)

	// Cross-week series detection: checks for an existing published/pending event
	// at the same venue with the same normalized name and a start date 7–21 days
	// away and the same time-of-day (±30 min).
	FindSeriesCompanion(ctx context.Context, params SeriesCompanionQuery) (*CrossWeekCompanion, error)

	// ListSeriesCandidatePairs returns qualifying 7-day edges between distinct
	// published events at the same venue with similar normalized names and the
	// same weekday/start time (±30 min). Read-only; used by the series-candidate
	// discovery surface. Connected components are built by the domain layer.
	ListSeriesCandidatePairs(ctx context.Context, params SeriesCandidatesQuery) ([]SeriesCandidatePair, error)

	// ResolveSourceIdentifier resolves an admin-supplied provenance source
	// identifier to its sources.id. Accepted forms are an exact source name or
	// a UUID (the actual sources.id). An existing UUID takes precedence over
	// a source name. Returns ErrSourceNotFound when nothing matches and
	// ErrSourceAmbiguous when multiple names match without a matching UUID.
	ResolveSourceIdentifier(ctx context.Context, identifier string) (string, error)

	// Rollback aborts the current transaction. Idempotent — safe to call even if
	// no transaction is active. Used by callers that run read-only queries inside a
	// transaction and need to recover from query errors without corrupting the
	// transaction state.
	Rollback(ctx context.Context) error

	// Place/Organization fuzzy dedup (Layer 3)
	FindSimilarPlaces(ctx context.Context, name string, locality string, region string, threshold float64) ([]SimilarPlaceCandidate, error)
	FindSimilarOrganizations(ctx context.Context, name string, locality string, region string, threshold float64) ([]SimilarOrgCandidate, error)
	MergePlaces(ctx context.Context, duplicateID string, primaryID string) (*MergeResult, error)
	MergeOrganizations(ctx context.Context, duplicateID string, primaryID string) (*MergeResult, error)

	// CreatePlaceTombstone writes a place_tombstones row (used by the merge path).
	CreatePlaceTombstone(ctx context.Context, params PlaceTombstoneCreateParams) error
	// CreateOrganizationTombstone writes an organization_tombstones row (merge path).
	CreateOrganizationTombstone(ctx context.Context, params OrganizationTombstoneCreateParams) error

	// Occurrence overlap check: returns true if [startTime, endTime) overlaps any
	// existing occurrence on the event identified by eventID (UUID).
	// endTime may be nil, in which case a point-in-time check is used (start < existing_end).
	CheckOccurrenceOverlap(ctx context.Context, eventID string, startTime time.Time, endTime *time.Time) (bool, error)

	// CheckOccurrenceOverlapExcluding is like CheckOccurrenceOverlap but excludes the
	// occurrence identified by excludeOccurrenceID (UUID) from the check. Used when
	// updating an existing occurrence so it doesn't conflict with itself.
	CheckOccurrenceOverlapExcluding(ctx context.Context, eventID string, startTime time.Time, endTime *time.Time, excludeOccurrenceID string) (bool, error)

	// LockEventForUpdate acquires a row-level lock on the event row identified by
	// eventID (UUID) using SELECT ... FOR NO KEY UPDATE. Must be called inside a transaction.
	// Use this to serialise concurrent operations that read-then-write the same event
	// (e.g. add-occurrence overlap check + insert).
	LockEventForUpdate(ctx context.Context, eventID string) error

	// AnchorAllDayOccurrence returns the instants PostgreSQL computes for the
	// civil dates carried by start/end (time-of-day is ignored) in the given
	// zone. This is the single all-day anchoring authority: the generated
	// local_date/local_start_time columns apply the inverse conversion with the
	// same tzdata, so Go and SQL cannot disagree about midnight.
	AnchorAllDayOccurrence(ctx context.Context, start time.Time, end *time.Time, timezone string) (time.Time, *time.Time, error)

	// InsertOccurrence inserts a new occurrence row and returns the created occurrence.
	// It differs from CreateOccurrence (which returns only an error) in that it returns
	// the full Occurrence domain object including the generated UUID.
	InsertOccurrence(ctx context.Context, params OccurrenceCreateParams) (*Occurrence, error)

	// GetOccurrenceByID fetches a single occurrence row by its UUID, scoped to the given event.
	// Returns ErrNotFound if no matching row exists or the occurrence belongs to a different event.
	GetOccurrenceByID(ctx context.Context, eventID string, occurrenceID string) (*Occurrence, error)

	// UpdateOccurrence applies a PATCH-semantic partial update to an occurrence, scoped to the given event.
	// Only fields with non-nil (or Set=true) values are written.
	// Returns the updated Occurrence, or ErrNotFound if the row does not exist or belongs to a different event.
	UpdateOccurrence(ctx context.Context, eventID string, occurrenceID string, params OccurrenceUpdateParams) (*Occurrence, error)

	// DeleteOccurrenceByID deletes a single occurrence row by its UUID, scoped to the given event.
	// Returns ErrNotFound if no matching row exists or the occurrence belongs to a different event.
	DeleteOccurrenceByID(ctx context.Context, eventID string, occurrenceID string) error

	// CountOccurrences returns the number of occurrences for the event identified
	// by eventID (UUID). Used to enforce the last-occurrence guard.
	CountOccurrences(ctx context.Context, eventID string) (int64, error)

	// Admin operations
	UpdateOccurrenceDates(ctx context.Context, eventULID string, startTime time.Time, endTime *time.Time, isAllDay bool) error
	// UpdateOccurrenceDatesByOccurrenceID is the per-row variant of
	// UpdateOccurrenceDates: it rewrites exactly one occurrence row (by UUID).
	// Use it whenever the correction is about a single row — the whole-event
	// form is only correct for events that have exactly one occurrence.
	UpdateOccurrenceDatesByOccurrenceID(ctx context.Context, eventULID string, occurrenceID string, startTime time.Time, endTime *time.Time, isAllDay bool) error
	DeleteOccurrencesByEventULID(ctx context.Context, eventULID string) error
	UpdateEvent(ctx context.Context, ulid string, params UpdateEventParams) (*Event, error)
	SoftDeleteEvent(ctx context.Context, ulid string, reason string) error
	MergeEvents(ctx context.Context, duplicateULID string, primaryULID string) error
	CreateTombstone(ctx context.Context, params TombstoneCreateParams) error
	GetTombstoneByEventID(ctx context.Context, eventID string) (*Tombstone, error)
	// GetTombstoneByEventULID returns a tombstone regardless of whether the
	// event was ever publicly visible. Admin/internal use only — anonymous
	// handlers MUST use GetPublicTombstoneByEventULID (see t_34c3c597), which
	// hides tombstones for never-public events.
	GetTombstoneByEventULID(ctx context.Context, eventULID string) (*Tombstone, error)
	// GetPublicTombstoneByEventULID returns the tombstone for a deleted event
	// only when events.first_published_at IS NOT NULL (the
	// trigger-maintained "was ever public" signal). Never-public events
	// (draft/pending_review, rejected submissions) return ErrNotFound so
	// anonymous callers cannot leak their existence through a 410.
	GetPublicTombstoneByEventULID(ctx context.Context, eventULID string) (*Tombstone, error)

	// Not-duplicate tracking (suppresses re-flagging during near-duplicate detection)
	InsertNotDuplicate(ctx context.Context, eventIDa string, eventIDb string, createdBy string) error
	IsNotDuplicate(ctx context.Context, eventIDa string, eventIDb string) (bool, error)

	// DismissPendingReviewsByEventULIDs batch-dismisses all pending review queue entries
	// for the given event ULIDs. Returns the IDs of dismissed entries.
	// Used by consolidation to clean up review entries for retired events.
	DismissPendingReviewsByEventULIDs(ctx context.Context, eventULIDs []string, reviewedBy string) ([]int, error)

	// Review Queue operations
	FindReviewByDedup(ctx context.Context, sourceID *string, externalID *string, dedupHash *string, synthetic bool) (*ReviewQueueEntry, error)
	// CreateReviewQueueEntry is the non-atomic insert primitive. Deprecated for
	// production callers: use UpsertReviewRow, which serialises on the events
	// row and merges into an existing UNIQUE row instead of returning 23505.
	CreateReviewQueueEntry(ctx context.Context, params ReviewQueueCreateParams) (*ReviewQueueEntry, error)
	UpdateReviewQueueEntry(ctx context.Context, id int, params ReviewQueueUpdateParams) (*ReviewQueueEntry, error)
	// UpsertReviewRow atomically creates or merges the event's review row and
	// applies the promotion policy. It must be called inside a transaction and
	// takes a row lock on the events row first (the serialisation point for
	// every UpsertReviewRow caller for that event; targeted warning/payload
	// updates use the review-row lock instead), then upserts the UNIQUE review
	// row. Warnings are merged in SQL, never as a Go read-modify-write, so
	// concurrent writers cannot lose a warning. A decided row keeps its status
	// and the event keeps its lifecycle. Lock timeout, deadlock detection and
	// serialisation failures are returned wrapped with ErrRetryable.
	UpsertReviewRow(ctx context.Context, params ReviewQueueUpsertParams) (*ReviewQueueUpsertResult, error)
	GetReviewQueueEntry(ctx context.Context, id int) (*ReviewQueueEntry, error)
	// LockReviewQueueEntryForUpdate acquires a row-level lock on the review queue
	// row identified by id using SELECT ... FOR UPDATE.  Must be called inside a
	// transaction.  Returns (nil, ErrNotFound) if the row no longer exists.
	// Use this to serialise concurrent admin actions on the same review entry so
	// that only the first request proceeds and the second sees the updated status.
	LockReviewQueueEntryForUpdate(ctx context.Context, id int) (*ReviewQueueEntry, error)
	GetPendingReviewByEventUlid(ctx context.Context, eventULID string) (*ReviewQueueEntry, error)
	// GetReviewByEventUlid returns the review queue entry for eventULID regardless
	// of status. event_review_queue.event_id is UNIQUE, so at most one row exists.
	// Returns nil (not ErrNotFound) when the event has no review row at all.
	GetReviewByEventUlid(ctx context.Context, eventULID string) (*ReviewQueueEntry, error)
	// GetPendingReviewByEventUlidAndDuplicateUlid looks up the pending review for
	// eventULID that is specifically linked to duplicateULID via duplicate_of_event_id.
	// This is the precise companion-review lookup needed during add-occurrence
	// consolidation: when an event has multiple pending reviews, only the one
	// corresponding to the counterpart of the current consolidation pair is returned.
	// Returns nil (not ErrNotFound) if no matching pending review exists.
	GetPendingReviewByEventUlidAndDuplicateUlid(ctx context.Context, eventULID string, duplicateULID string) (*ReviewQueueEntry, error)
	UpdateReviewWarnings(ctx context.Context, id int, warnings []byte) error
	DismissCompanionWarningMatch(ctx context.Context, companionULID string, eventULID string) error
	// DismissWarningMatchByReviewID removes any potential_duplicate match referencing
	// eventULID from the specific review row identified by id. Strictly narrower than
	// DismissCompanionWarningMatch: targets exactly one row to avoid affecting unrelated
	// pending reviews on the same companion event.
	DismissWarningMatchByReviewID(ctx context.Context, id int, eventULID string) error
	// DismissAllCompanionWarnings atomically strips all companion warning entries
	// (near_duplicate_of_new_event, potential_duplicate, cross_week_series_companion)
	// referencing the given eventULID from a specific review row. Also clears
	// duplicate_of_event_id if it points to the given event. Returns true when the
	// resulting warnings array is empty (all warnings stripped).
	DismissAllCompanionWarnings(ctx context.Context, reviewID int, eventULID string) (bool, error)

	// StripRetiredDupWarnings atomically strips all duplicate warning entries
	// (near_duplicate_of_new_event, potential_duplicate, cross_week_series_companion)
	// referencing any retired ULID from a specific review row. Also clears
	// duplicate_of_event_id if it points to a retired event. Returns true when the
	// resulting warnings array is empty (all warnings stripped).
	StripRetiredDupWarnings(ctx context.Context, reviewID int, retireULIDs []string) (bool, error)

	// FindCrossWeekCompanionTargets finds all pending review entries whose
	// cross_week_series_companion warnings reference any of the given retire ULIDs.
	FindCrossWeekCompanionTargets(ctx context.Context, retireULIDs []string) ([]CrossWeekCompanionTarget, error)
	ListReviewQueue(ctx context.Context, filters ReviewQueueFilters) (*ReviewQueueListResult, error)
	ApproveReview(ctx context.Context, id int, reviewedBy string, notes *string) (*ReviewQueueEntry, error)
	RejectReview(ctx context.Context, id int, reviewedBy string, reason string) (*ReviewQueueEntry, error)
	MergeReview(ctx context.Context, id int, reviewedBy string, primaryEventULID string) (*ReviewQueueEntry, error)
	CleanupExpiredReviews(ctx context.Context) error

	// Transaction support
	BeginTx(ctx context.Context) (Repository, TxCommitter, error)
}

// TxCommitter provides transaction commit/rollback functionality
type TxCommitter interface {
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error
}

// Tombstone represents a deleted event record
type Tombstone struct {
	ID           string
	EventID      string
	EventURI     string
	DeletedAt    time.Time
	Reason       string
	SupersededBy *string
	Payload      []byte
}

// TombstoneCreateParams contains data for creating a tombstone
type TombstoneCreateParams struct {
	EventID      string
	EventURI     string
	DeletedAt    time.Time
	Reason       string
	SupersededBy *string
	Payload      []byte
}

// EntityCreateFields contains common fields for creating places and organizations
type EntityCreateFields struct {
	ULID            string
	Name            string
	StreetAddress   string
	PostalCode      string
	AddressLocality string
	AddressRegion   string
	AddressCountry  string
	FederationURI   *string
}

type PlaceCreateParams struct {
	EntityCreateFields
	Latitude  *float64
	Longitude *float64
}

type PlaceRecord struct {
	ID              string
	ULID            string
	Name            string // canonical stored name; populated by GetPlaceByULID for mismatch detection
	AddressLocality string
	AddressRegion   string
}

type OrganizationCreateParams struct {
	EntityCreateFields
	Email     string
	Telephone string
	URL       string
}

type OrganizationRecord struct {
	ID   string
	ULID string
	Name string // canonical stored name; populated by GetOrganizationByID for tombstones
}

// PlaceTombstoneCreateParams contains data for creating a place tombstone.
type PlaceTombstoneCreateParams struct {
	PlaceID      string
	PlaceURI     string
	DeletedAt    time.Time
	Reason       string
	SupersededBy *string
	Payload      []byte
}

// OrganizationTombstoneCreateParams contains data for creating an organization tombstone.
type OrganizationTombstoneCreateParams struct {
	OrgID        string
	OrgURI       string
	DeletedAt    time.Time
	Reason       string
	SupersededBy *string
	Payload      []byte
}

// ReviewQueueEntry represents an event in the review queue
type ReviewQueueEntry struct {
	ID                   int
	EventID              string // UUID (events.id)
	EventULID            string // ULID (events.ulid) - populated via JOIN
	EventURL             string
	OriginalPayload      []byte
	NormalizedPayload    []byte
	Warnings             []byte
	SourceID             *string
	SourceURL            string
	SourceExternalID     *string
	DedupHash            *string
	DuplicateOfEventID   *string // UUID of the event this is a duplicate of (for merge workflow)
	DuplicateOfEventULID *string // ULID of the duplicate event (from JOIN)
	EventStartTime       time.Time
	EventEndTime         *time.Time
	EventAllDay          bool
	Status               string
	ReviewedBy           *string
	ReviewedAt           *time.Time
	ReviewNotes          *string
	RejectionReason      *string
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// ReviewQueueCreateParams contains data for creating a review queue entry
type ReviewQueueCreateParams struct {
	EventID            string
	OriginalPayload    []byte
	NormalizedPayload  []byte
	Warnings           []byte
	SourceID           *string
	SourceExternalID   *string
	DedupHash          *string
	EventStartTime     time.Time
	EventEndTime       *time.Time
	EventAllDay        bool
	DuplicateOfEventID *string // UUID of the event this is a potential duplicate of (for merge workflow)
}

// ReviewQueueUpdateParams contains data for updating a review queue entry
type ReviewQueueUpdateParams struct {
	OriginalPayload    *[]byte
	NormalizedPayload  *[]byte
	Warnings           *[]byte
	EventAllDay        *bool   // nil = leave unchanged
	DuplicateOfEventID *string // UUID of the event this is a duplicate of (nil = no change)
	ClearDuplicateOf   bool    // if true, set duplicate_of_event_id = NULL (takes precedence over DuplicateOfEventID)
}

// ReviewWarningMergeMode selects how UpsertReviewRow combines the incoming
// warnings with the warnings already on the row.
type ReviewWarningMergeMode string

const (
	// ReviewWarningMerge appends incoming warnings whose (field, code, message)
	// is not already present, preserving array order and duplicates within the
	// incoming array. It mirrors the legacy appendWarnings semantics.
	ReviewWarningMerge ReviewWarningMergeMode = "merge"
	// ReviewWarningReplaceCode drops existing warnings whose code appears in
	// the incoming set, then appends the incoming array. It mirrors
	// upsertCrossWeekSeriesWarning.
	ReviewWarningReplaceCode ReviewWarningMergeMode = "replace_code"
	// ReviewWarningReplace overwrites the warnings array.
	ReviewWarningReplace ReviewWarningMergeMode = "replace"
)

// ReviewPromotion selects when UpsertReviewRow flips events.lifecycle_state to
// pending_review.
type ReviewPromotion string

const (
	// ReviewPromotionNone never changes the event lifecycle.
	ReviewPromotionNone ReviewPromotion = "none"
	// ReviewPromotionInserted flips a published event to pending_review only
	// when the review row was newly inserted. An existing row (pending or
	// decided) leaves the lifecycle untouched, matching the documented
	// "any row -> lifecycle untouched" rule.
	ReviewPromotionInserted ReviewPromotion = "inserted"
	// ReviewPromotionPending flips the event to pending_review whenever the
	// resulting row is pending (inserted or merged), unless the event is
	// deleted. A decided row leaves the lifecycle untouched.
	ReviewPromotionPending ReviewPromotion = "pending"
)

// ReviewQueueUpsertParams contains the create-or-merge input for
// Repository.UpsertReviewRow.
type ReviewQueueUpsertParams struct {
	EventULID          string
	OriginalPayload    []byte
	NormalizedPayload  []byte
	Warnings           []byte
	SourceID           *string
	SourceExternalID   *string
	DedupHash          *string
	EventStartTime     time.Time
	EventEndTime       *time.Time
	EventAllDay        bool
	DuplicateOfEventID *string
	// WarningMode defaults to ReviewWarningMerge when empty.
	WarningMode ReviewWarningMergeMode
	// RefreshPayload rewrites the review snapshot (payloads and all-day
	// marker) when the row already exists. Times and provenance are never
	// rewritten on conflict.
	RefreshPayload bool
	// ReopenDecided resets an existing decision when new evidence requires review.
	ReopenDecided bool
	Promotion     ReviewPromotion
}

// ReviewQueueUpsertResult is the outcome of Repository.UpsertReviewRow.
type ReviewQueueUpsertResult struct {
	Entry    *ReviewQueueEntry
	Inserted bool
	Promoted bool
}

// ReviewQueueFilters contains filters for listing review queue entries
type ReviewQueueFilters struct {
	Status     *string
	Limit      int
	NextCursor *int
}

// ReviewQueueListResult contains paginated review queue results
type ReviewQueueListResult struct {
	Entries    []ReviewQueueEntry
	NextCursor *int
	TotalCount int64 // Total count for current filter (for badge display)
}

// NearDuplicateCandidate represents an existing event that may be a near-duplicate
type NearDuplicateCandidate struct {
	ULID       string  // ULID of the candidate event
	Name       string  // Name of the candidate event
	Similarity float64 // Trigram similarity score (0.0 to 1.0)
	StartDate  string  // ISO-8601 from event_occurrences.start_time (may be empty)
	EndDate    string  // ISO-8601 from event_occurrences.end_time (may be empty)
	VenueName  string  // from places.name (may be empty)
}

// SimilarPlaceCandidate represents an existing place that may be a fuzzy duplicate
type SimilarPlaceCandidate struct {
	ID              string  // UUID of the candidate place
	ULID            string  // ULID of the candidate place
	Name            string  // Name of the candidate place
	Similarity      float64 // Trigram similarity score (0.0 to 1.0)
	AddressStreet   *string // street_address (may be nil)
	AddressLocality *string // address_locality (may be nil)
	AddressRegion   *string // address_region (may be nil)
	PostalCode      *string // postal_code (may be nil)
	URL             *string // url (may be nil)
	Telephone       *string // telephone (may be nil)
	Email           *string // email (may be nil)
}

// SimilarOrgCandidate represents an existing organization that may be a fuzzy duplicate
type SimilarOrgCandidate struct {
	ID              string  // UUID of the candidate organization
	ULID            string  // ULID of the candidate organization
	Name            string  // Name of the candidate organization
	Similarity      float64 // Trigram similarity score (0.0 to 1.0)
	AddressLocality *string // address_locality (may be nil)
	AddressRegion   *string // address_region (may be nil)
	URL             *string // url (may be nil)
	Telephone       *string // telephone (may be nil)
	Email           *string // email (may be nil)
}

// CrossWeekCompanionTarget identifies a review queue entry whose
// cross_week_series_companion warning references a now-retired event.
type CrossWeekCompanionTarget struct {
	ReviewID  int
	EventULID string
}
