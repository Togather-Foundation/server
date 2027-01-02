package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/organizations"
	"github.com/Togather-Foundation/server/internal/domain/places"
	domainScraper "github.com/Togather-Foundation/server/internal/domain/scraper"
	"github.com/Togather-Foundation/server/internal/geocoding"
	"github.com/Togather-Foundation/server/internal/geoloc"
	"github.com/Togather-Foundation/server/internal/identity"
	"github.com/Togather-Foundation/server/internal/kg"
	"github.com/Togather-Foundation/server/internal/kg/artsdata"
	"github.com/Togather-Foundation/server/internal/metrics"
	"github.com/Togather-Foundation/server/internal/storage/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
)

type DeduplicationArgs struct {
	EventID string `json:"event_id"`
}

func (DeduplicationArgs) Kind() string { return JobKindDeduplication }

type ReconciliationArgs struct {
	EntityType string `json:"entity_type"` // "place" or "organization"
	EntityID   string `json:"entity_id"`   // ULID
}

func (ReconciliationArgs) Kind() string { return JobKindReconciliation }

type EnrichmentArgs struct {
	EntityType    string `json:"entity_type"`    // "place" or "organization"
	EntityID      string `json:"entity_id"`      // ULID
	IdentifierURI string `json:"identifier_uri"` // Artsdata URI to dereference
}

func (EnrichmentArgs) Kind() string { return JobKindEnrichment }

type DeduplicationWorker struct {
	river.WorkerDefaults[DeduplicationArgs]
}

func (DeduplicationWorker) Kind() string { return JobKindDeduplication }

func (DeduplicationWorker) Work(ctx context.Context, job *river.Job[DeduplicationArgs]) error {
	if job == nil {
		return fmt.Errorf("deduplication job missing")
	}
	return nil
}

type ReconciliationWorker struct {
	river.WorkerDefaults[ReconciliationArgs]
	Pool                  *pgxpool.Pool
	ReconciliationService EntityReconciler
	Logger                *slog.Logger
}

func (ReconciliationWorker) Kind() string { return JobKindReconciliation }

func (w ReconciliationWorker) Work(ctx context.Context, job *river.Job[ReconciliationArgs]) error {
	// Validate dependencies
	if w.Pool == nil {
		return fmt.Errorf("database pool not configured")
	}
	if w.ReconciliationService == nil {
		return fmt.Errorf("reconciliation service not configured")
	}
	if job == nil {
		return fmt.Errorf("reconciliation job missing")
	}

	logger := w.Logger
	if logger == nil {
		logger = slog.Default()
	}

	args := job.Args
	if args.EntityType == "" || args.EntityID == "" {
		return fmt.Errorf("entity_type and entity_id are required")
	}

	logger.Info("starting reconciliation job",
		"entity_type", args.EntityType,
		"entity_id", args.EntityID,
		"attempt", job.Attempt,
	)

	// Query entity from database based on type
	var name string
	var properties map[string]string
	var url string

	switch args.EntityType {
	case "place":
		const getPlaceQuery = `
			SELECT ulid, name, street_address, address_locality, address_region, postal_code, address_country
			FROM places
			WHERE ulid = $1 AND deleted_at IS NULL
		`

		var (
			ulid          string
			streetAddress *string
			city          *string
			region        *string
			postalCode    *string
			country       *string
		)

		err := w.Pool.QueryRow(ctx, getPlaceQuery, args.EntityID).Scan(
			&ulid, &name, &streetAddress, &city, &region, &postalCode, &country,
		)
		if err != nil {
			logger.Warn("failed to query place",
				"entity_id", args.EntityID,
				"error", err,
			)
			return fmt.Errorf("query place %s: %w", args.EntityID, err)
		}

		// Build properties map for reconciliation
		properties = make(map[string]string)
		if city != nil {
			properties["addressLocality"] = *city
		}
		if postalCode != nil {
			properties["postalCode"] = *postalCode
		}

	case "organization":
		const getOrgQuery = `
			SELECT ulid, name, url
			FROM organizations
			WHERE ulid = $1 AND deleted_at IS NULL
		`

		var ulid string
		var urlPtr *string

		err := w.Pool.QueryRow(ctx, getOrgQuery, args.EntityID).Scan(
			&ulid, &name, &urlPtr,
		)
		if err != nil {
			logger.Warn("failed to query organization",
				"entity_id", args.EntityID,
				"error", err,
			)
			return fmt.Errorf("query organization %s: %w", args.EntityID, err)
		}

		if urlPtr != nil {
			url = *urlPtr
		}
		properties = make(map[string]string)

	default:
		return fmt.Errorf("unsupported entity type: %s", args.EntityType)
	}

	// Build reconciliation request
	req := kg.ReconcileRequest{
		EntityType: args.EntityType,
		EntityID:   args.EntityID,
		Name:       name,
		Properties: properties,
		URL:        url,
	}

	// Call reconciliation service
	matches, err := w.ReconciliationService.ReconcileEntity(ctx, req)
	if err != nil {
		logger.Error("reconciliation failed",
			"entity_type", args.EntityType,
			"entity_id", args.EntityID,
			"error", err,
		)
		return fmt.Errorf("reconcile entity: %w", err)
	}

	logger.Info("reconciliation completed",
		"entity_type", args.EntityType,
		"entity_id", args.EntityID,
		"match_count", len(matches),
	)

	// If high-confidence matches found, enqueue enrichment jobs
	for _, match := range matches {
		if match.Method == "auto_high" {
			// Get River client from context
			riverClient, err := river.ClientFromContextSafely[pgx.Tx](ctx)
			if err != nil {
				logger.Warn("river client not available for enrichment enqueue",
					"entity_id", args.EntityID,
					"identifier_uri", match.IdentifierURI,
					"error", err,
				)
				continue
			}

			// Enqueue enrichment job on reconciliation queue
			_, err = riverClient.Insert(ctx, EnrichmentArgs{
				EntityType:    args.EntityType,
				EntityID:      args.EntityID,
				IdentifierURI: match.IdentifierURI,
			}, &river.InsertOpts{
				Queue:       "reconciliation",
				MaxAttempts: EnrichmentMaxAttempts,
			})

			if err != nil {
				logger.Warn("failed to enqueue enrichment job",
					"entity_id", args.EntityID,
					"identifier_uri", match.IdentifierURI,
					"error", err,
				)
			} else {
				logger.Info("enrichment job enqueued",
					"entity_id", args.EntityID,
					"identifier_uri", match.IdentifierURI,
				)
			}
		}
	}

	// Log top match details if available
	if len(matches) > 0 {
		topMatch := matches[0]
		logger.Info("top reconciliation match",
			"entity_type", args.EntityType,
			"entity_id", args.EntityID,
			"identifier_uri", topMatch.IdentifierURI,
			"confidence", topMatch.Confidence,
			"method", topMatch.Method,
		)
	}

	return nil
}

// EntityReconciler is the subset of kg.ReconciliationService used by ReconciliationWorker.
// Defined here by the consumer to allow mock injection in tests.
type EntityReconciler interface {
	ReconcileEntity(ctx context.Context, req kg.ReconcileRequest) ([]kg.MatchResult, error)
}

// compile-time assertion: *kg.ReconciliationService must satisfy EntityReconciler.
var _ EntityReconciler = (*kg.ReconciliationService)(nil)

// EntityDereferencer is the subset of kg.ReconciliationService used by EnrichmentWorker.
// Defined here by the consumer to allow mock injection in tests.
type EntityDereferencer interface {
	DereferenceEntity(ctx context.Context, uri string) (*artsdata.EntityData, error)
}

// compile-time assertion: *kg.ReconciliationService must satisfy EntityDereferencer.
var _ EntityDereferencer = (*kg.ReconciliationService)(nil)

// KGService combines EntityReconciler and EntityDereferencer for use in NewWorkersWithPool.
// *kg.ReconciliationService satisfies this interface.
type KGService interface {
	EntityReconciler
	EntityDereferencer
}

// compile-time assertion: *kg.ReconciliationService must satisfy KGService.
var _ KGService = (*kg.ReconciliationService)(nil)

// IdentityRecorder records identifier observations via the atomic primary election.
// Defined here by the consumer to allow mock injection in tests.
type IdentityRecorder interface {
	RecordObservation(ctx context.Context, ref identity.IdentityRef, obs identity.IdentifierObservation) (identity.IdentifierObservation, error)
}

// compile-time assertion: *identity.Store must satisfy IdentityRecorder.
var _ IdentityRecorder = (*identity.Store)(nil)

// PlaceUpdater is the subset of places.Service used by EnrichmentWorker.
// Defined here by the consumer to allow mock injection in tests.
type PlaceUpdater interface {
	GetByULID(ctx context.Context, ulid string) (*places.Place, error)
	Update(ctx context.Context, ulid string, params places.UpdatePlaceParams) (*places.Place, error)
	ValidateAddress(city, region string) error
	MarkEnriched(ctx context.Context, ulid string) error
}

// OrgUpdater is the subset of organizations.Service used by EnrichmentWorker.
// Defined here by the consumer to allow mock injection in tests.
type OrgUpdater interface {
	GetByULID(ctx context.Context, ulid string) (*organizations.Organization, error)
	Update(ctx context.Context, ulid string, params organizations.UpdateOrganizationParams) (*organizations.Organization, error)
	MarkEnriched(ctx context.Context, ulid string) error
}

// compile-time assertions: the concrete services must satisfy the interfaces.
var _ PlaceUpdater = (*places.Service)(nil)
var _ OrgUpdater = (*organizations.Service)(nil)

type EnrichmentWorker struct {
	river.WorkerDefaults[EnrichmentArgs]
	Pool                  *pgxpool.Pool
	ReconciliationService EntityDereferencer
	IdentifierStore       IdentityRecorder // optional: defaults to identity.NewStore(Pool) if nil
	PlaceService          PlaceUpdater
	OrgService            OrgUpdater
	Logger                *slog.Logger
	// EnrichmentRefreshDays is the freshness TTL (in days) for dereferenced entities.
	// An entity whose enriched_at is within this many days is skipped (no repeat
	// dereference GET). 0 means enrich only when enriched_at is NULL. Negative values
	// are treated as 0.
	EnrichmentRefreshDays int
}

func (EnrichmentWorker) Kind() string { return JobKindEnrichment }

func (w EnrichmentWorker) Work(ctx context.Context, job *river.Job[EnrichmentArgs]) error {
	// Validate dependencies
	if w.Pool == nil {
		return fmt.Errorf("database pool not configured")
	}
	if w.ReconciliationService == nil {
		return fmt.Errorf("reconciliation service not configured")
	}
	if job == nil {
		return fmt.Errorf("enrichment job missing")
	}

	logger := w.Logger
	if logger == nil {
		logger = slog.Default()
	}

	args := job.Args
	if args.EntityType == "" || args.EntityID == "" || args.IdentifierURI == "" {
		return fmt.Errorf("entity_type, entity_id, and identifier_uri are required")
	}

	logger.Info("enrichment started",
		"entity_type", args.EntityType,
		"entity_id", args.EntityID,
		"identifier_uri", args.IdentifierURI,
		"attempt", job.Attempt,
	)

	// 0. Freshness skip: if the entity has been enriched recently (enriched_at NOT
	// NULL and younger than the refresh TTL), skip the dereference entirely — no
	// repeat Artsdata GET, no sameAs re-upsert. Entities with enriched_at NULL always
	// enrich (backfills never-enriched venues on their next ingest). A failed read is
	// treated as "not fresh" so we proceed rather than block enrichment on a read error.
	//
	// This lives here (not in ReconciliationWorker) because EnrichmentWorker already
	// holds PlaceService/OrgService and already calls GetByULID; adding the check
	// before dereferencing is the smallest correct change.
	if fresh, err := w.isRecentlyEnriched(ctx, args.EntityType, args.EntityID); err == nil && fresh {
		logger.Info("enrichment skipped (enriched_at fresh)",
			"entity_type", args.EntityType,
			"entity_id", args.EntityID,
			"identifier_uri", args.IdentifierURI,
		)
		return nil
	}

	// 1. Dereference the identifier URI via the Artsdata client.
	entity, err := w.ReconciliationService.DereferenceEntity(ctx, args.IdentifierURI)
	if err != nil {
		// Non-retryable: 404 / entity not found at URI.
		var se *artsdata.StatusError
		if errors.As(err, &se) && se.Code == http.StatusNotFound {
			logger.Warn("entity not found at URI, skipping enrichment",
				"entity_type", args.EntityType,
				"entity_id", args.EntityID,
				"identifier_uri", args.IdentifierURI,
				"error", err,
			)
			return nil // Non-retryable – drop the job.
		}
		return fmt.Errorf("dereference %s: %w", args.IdentifierURI, err)
	}

	// 1b. Record a successful dereference. This is the enriched_at freshness marker
	// the skip above relies on. It is set on every successful dereference (including
	// the conservative "nothing to fill" no-op path), but NOT on 404 (left NULL so it
	// can be retried later) or on retryable errors (job fails, left NULL).
	w.markEnriched(ctx, args.EntityType, args.EntityID, logger)

	// 2. Extract and store additional sameAs identifiers.
	sameAsURIs := artsdata.ExtractSameAsURIs(entity)

	// Resolve identifier store: prefer injected stub (for tests), fall back to pool.
	var identifierStore IdentityRecorder
	if w.IdentifierStore != nil {
		identifierStore = w.IdentifierStore
	} else {
		identifierStore = identity.NewStore(w.Pool)
	}

	storedSameAs := 0
	for _, uri := range sameAsURIs {
		authCode := kg.InferAuthorityCode(uri)
		if authCode == "" {
			continue // Unknown authority – skip.
		}
		_, err := identifierStore.RecordObservation(ctx, identity.IdentityRef{
			Type: identity.EntityType(args.EntityType),
			ULID: args.EntityID,
		}, identity.IdentifierObservation{
			Authority:  authCode,
			URI:        uri,
			Method:     "enrichment_sameas",
			Confidence: 1.0,
			Source:     "enrichment_sameas",
		})
		if err != nil {
			logger.Warn("failed to store sameAs identifier",
				"entity_id", args.EntityID,
				"uri", uri,
				"error", err,
			)
			continue
		}
		storedSameAs++
	}

	// 3. Build metadata update from Artsdata fields (conservative: only fill empty fields).
	description := kg.ExtractStringValue(entity.Description)
	urlValue := kg.ExtractStringValue(entity.URL)

	// Validate URL format before storing (reject relative, mailto:, or malformed values).
	if urlValue != "" {
		if _, err := url.ParseRequestURI(urlValue); err != nil {
			logger.Warn("ignoring malformed URL from Artsdata",
				"entity_id", args.EntityID,
				"url", urlValue,
				"error", err,
			)
			urlValue = ""
		}
	}

	var streetAddress, city, region, postalCode, country string
	if entity.Address != nil {
		streetAddress = entity.Address.StreetAddress
		city = entity.Address.AddressLocality
		region = entity.Address.AddressRegion
		postalCode = entity.Address.PostalCode
		country = entity.Address.AddressCountry
	}

	// Check whether there is anything to update at all before querying the entity.
	hasArtsdataFields := description != "" || urlValue != "" ||
		streetAddress != "" || city != "" || region != "" || postalCode != "" || country != ""

	if !hasArtsdataFields {
		logger.Info("enrichment completed – no metadata fields to update",
			"entity_type", args.EntityType,
			"entity_id", args.EntityID,
			"identifier_uri", args.IdentifierURI,
			"same_as_stored", storedSameAs,
		)
		return nil
	}

	// setIfEmpty returns a pointer to candidate only when current is empty and candidate is not.
	// Extracted once to avoid duplication across place/org cases.
	setIfEmpty := func(current, candidate string) *string {
		if current == "" && candidate != "" {
			return &candidate
		}
		return nil
	}

	// 4. Apply metadata update conservatively (only set pointer where Artsdata has a
	// value AND the current entity field is empty).
	switch args.EntityType {
	case "place":
		if w.PlaceService == nil {
			logger.Warn("place service not configured, skipping metadata update",
				"entity_id", args.EntityID,
			)
			break
		}
		current, err := w.PlaceService.GetByULID(ctx, args.EntityID)
		if err != nil {
			logger.Warn("failed to fetch current place for enrichment",
				"entity_id", args.EntityID,
				"error", err,
			)
			break
		}

		params := places.UpdatePlaceParams{}

		params.Description = setIfEmpty(current.Description, description)
		params.URL = setIfEmpty(current.URL, urlValue)
		params.StreetAddress = setIfEmpty(current.StreetAddress, streetAddress)
		params.City = setIfEmpty(current.City, city)
		params.Region = setIfEmpty(current.Region, region)
		params.PostalCode = setIfEmpty(current.PostalCode, postalCode)
		params.Country = setIfEmpty(current.Country, country)
		if city != "" || region != "" {
			if err := w.PlaceService.ValidateAddress(city, region); err != nil {
				logger.Warn("skipping out-of-boundary place address from enrichment",
					"entity_id", args.EntityID,
					"identifier_uri", args.IdentifierURI,
					"error", err,
				)
				params.StreetAddress, params.City, params.Region = nil, nil, nil
				params.PostalCode, params.Country = nil, nil
			}
		}

		if params.Description == nil && params.URL == nil && params.StreetAddress == nil &&
			params.City == nil && params.Region == nil && params.PostalCode == nil && params.Country == nil {
			logger.Info("no eligible place fields to update",
				"entity_id", args.EntityID,
				"identifier_uri", args.IdentifierURI,
			)
			break
		}

		_, err = w.PlaceService.Update(ctx, args.EntityID, params)
		updated := err == nil
		var outside *events.ErrOutsideGeographicBoundary
		if errors.As(err, &outside) {
			// Artsdata may describe an out-of-scope venue. Keep independent
			// description and URL enrichment while refusing its address.
			logger.Warn("skipping out-of-boundary place address from enrichment",
				"entity_id", args.EntityID,
				"identifier_uri", args.IdentifierURI,
				"error", err,
			)
			params.StreetAddress, params.City, params.Region = nil, nil, nil
			params.PostalCode, params.Country = nil, nil
			if params.Description != nil || params.URL != nil {
				_, err = w.PlaceService.Update(ctx, args.EntityID, params)
				updated = err == nil
			} else {
				err = nil
				updated = false
			}
		}
		if err != nil {
			logger.Warn("failed to update place from enrichment",
				"entity_id", args.EntityID,
				"error", err,
			)
		} else if updated {
			logger.Info("place updated from enrichment",
				"entity_id", args.EntityID,
			)
		}

	case "organization":
		if w.OrgService == nil {
			logger.Warn("organization service not configured, skipping metadata update",
				"entity_id", args.EntityID,
			)
			break
		}
		current, err := w.OrgService.GetByULID(ctx, args.EntityID)
		if err != nil {
			logger.Warn("failed to fetch current organization for enrichment",
				"entity_id", args.EntityID,
				"error", err,
			)
			break
		}

		params := organizations.UpdateOrganizationParams{}

		params.Description = setIfEmpty(current.Description, description)
		params.URL = setIfEmpty(current.URL, urlValue)
		params.StreetAddress = setIfEmpty(current.StreetAddress, streetAddress)
		params.AddressLocality = setIfEmpty(current.AddressLocality, city)
		params.AddressRegion = setIfEmpty(current.AddressRegion, region)
		params.PostalCode = setIfEmpty(current.PostalCode, postalCode)
		params.AddressCountry = setIfEmpty(current.AddressCountry, country)

		if params.Description == nil && params.URL == nil && params.StreetAddress == nil &&
			params.AddressLocality == nil && params.AddressRegion == nil &&
			params.PostalCode == nil && params.AddressCountry == nil {
			logger.Info("no new organization fields to update (all already populated)",
				"entity_id", args.EntityID,
				"identifier_uri", args.IdentifierURI,
			)
			break
		}

		if _, err := w.OrgService.Update(ctx, args.EntityID, params); err != nil {
			logger.Warn("failed to update organization from enrichment",
				"entity_id", args.EntityID,
				"error", err,
			)
		} else {
			logger.Info("organization updated from enrichment",
				"entity_id", args.EntityID,
			)
		}

	default:
		logger.Warn("unsupported entity type for enrichment metadata update",
			"entity_type", args.EntityType,
			"entity_id", args.EntityID,
		)
	}

	logger.Info("enrichment completed",
		"entity_type", args.EntityType,
		"entity_id", args.EntityID,
		"identifier_uri", args.IdentifierURI,
		"same_as_stored", storedSameAs,
	)

	return nil
}

// isRecentlyEnriched reports whether the entity should be skipped based on its
// enriched_at marker. It returns true when enriched_at is NOT NULL and either
// EnrichmentRefreshDays <= 0 (no time-based refresh) or the marker is younger than
// the refresh TTL. A NULL enriched_at always returns false (backfill).
func (w EnrichmentWorker) isRecentlyEnriched(ctx context.Context, entityType, entityID string) (bool, error) {
	var enrichedAt *time.Time

	switch entityType {
	case "place":
		if w.PlaceService == nil {
			return false, nil
		}
		p, err := w.PlaceService.GetByULID(ctx, entityID)
		if err != nil {
			return false, err
		}
		enrichedAt = p.EnrichedAt
	case "organization":
		if w.OrgService == nil {
			return false, nil
		}
		o, err := w.OrgService.GetByULID(ctx, entityID)
		if err != nil {
			return false, err
		}
		enrichedAt = o.EnrichedAt
	default:
		return false, fmt.Errorf("unsupported entity type: %s", entityType)
	}

	if enrichedAt == nil {
		return false, nil // never enriched — always backfill
	}
	if w.EnrichmentRefreshDays <= 0 {
		return true, nil // no time-based refresh — enrich only when NULL
	}

	ttl := time.Duration(w.EnrichmentRefreshDays) * 24 * time.Hour
	return time.Since(*enrichedAt) < ttl, nil
}

// markEnriched records a successful dereference by setting the entity's enriched_at
// marker to now(). Failures are soft (logged, not returned) — a lost marker only
// means the entity is re-dereferenced on its next ingest, which is safe.
func (w EnrichmentWorker) markEnriched(ctx context.Context, entityType, entityID string, logger *slog.Logger) {
	var err error
	switch entityType {
	case "place":
		if w.PlaceService != nil {
			err = w.PlaceService.MarkEnriched(ctx, entityID)
		}
	case "organization":
		if w.OrgService != nil {
			err = w.OrgService.MarkEnriched(ctx, entityID)
		}
	}
	if err != nil {
		logger.Warn("failed to mark entity enriched",
			"entity_type", entityType,
			"entity_id", entityID,
			"error", err,
		)
	}
}

// IdempotencyCleanupArgs defines the job for cleaning expired idempotency keys.
type IdempotencyCleanupArgs struct{}

func (IdempotencyCleanupArgs) Kind() string { return JobKindIdempotencyCleanup }

// IdempotencyCleanupWorker removes expired idempotency keys (>24h old).
type IdempotencyCleanupWorker struct {
	river.WorkerDefaults[IdempotencyCleanupArgs]
	Pool   *pgxpool.Pool
	Logger *slog.Logger
	Slot   string // Deployment slot (blue/green) for metrics labeling
}

func (IdempotencyCleanupWorker) Kind() string { return JobKindIdempotencyCleanup }

func (w IdempotencyCleanupWorker) Work(ctx context.Context, job *river.Job[IdempotencyCleanupArgs]) error {
	if w.Pool == nil {
		return fmt.Errorf("database pool not configured")
	}

	logger := w.Logger
	if logger == nil {
		logger = slog.Default()
	}

	// Track cleanup duration for metrics
	start := time.Now()

	logger.Info("starting idempotency cleanup job",
		"slot", w.Slot,
		"attempt", job.Attempt,
	)

	// Delete expired idempotency keys
	const deleteQuery = `DELETE FROM idempotency_keys WHERE expires_at <= now()`
	result, err := w.Pool.Exec(ctx, deleteQuery)
	duration := time.Since(start).Seconds()

	// Record duration metric (even on error, to track failed attempts)
	if w.Slot != "" {
		metrics.IdempotencyCleanupDuration.WithLabelValues(w.Slot).Observe(duration)
	}

	if err != nil {
		logger.Error("idempotency cleanup job failed",
			"slot", w.Slot,
			"error", err,
			"duration_seconds", duration,
		)
		if w.Slot != "" {
			metrics.IdempotencyCleanupErrors.WithLabelValues(w.Slot, "database_error").Inc()
		}
		return fmt.Errorf("delete expired idempotency keys: %w", err)
	}

	rows := result.RowsAffected()

	// Record successful deletion count
	if w.Slot != "" && rows > 0 {
		metrics.IdempotencyKeysDeleted.WithLabelValues(w.Slot).Add(float64(rows))
	}

	logger.Info("idempotency cleanup job completed",
		"slot", w.Slot,
		"deleted_count", rows,
		"duration_seconds", duration,
	)

	// Optionally record table size (requires additional query)
	// This is useful for tracking table growth over time
	if w.Slot != "" {
		var tableSize int64
		const countQuery = `SELECT COUNT(*) FROM idempotency_keys`
		err := w.Pool.QueryRow(ctx, countQuery).Scan(&tableSize)
		if err != nil {
			logger.Warn("failed to get idempotency_keys table size",
				"slot", w.Slot,
				"error", err,
			)
			// Don't fail the job just because we couldn't get table size
		} else {
			metrics.IdempotencyKeysTableSize.WithLabelValues(w.Slot).Set(float64(tableSize))
			logger.Info("idempotency_keys table size",
				"slot", w.Slot,
				"current_size", tableSize,
			)
		}
	}

	return nil
}

// BatchResultsCleanupArgs defines the job for cleaning expired batch ingestion results.
type BatchResultsCleanupArgs struct{}

func (BatchResultsCleanupArgs) Kind() string { return JobKindBatchResultsCleanup }

// BatchResultsCleanupWorker removes old batch ingestion results (>7 days old).
// This prevents the batch_ingestion_results table from growing indefinitely.
// Clients should poll for results within 7 days of submission.
type BatchResultsCleanupWorker struct {
	river.WorkerDefaults[BatchResultsCleanupArgs]
	Pool   *pgxpool.Pool
	Logger *slog.Logger
}

func (BatchResultsCleanupWorker) Kind() string { return JobKindBatchResultsCleanup }

func (w BatchResultsCleanupWorker) Work(ctx context.Context, job *river.Job[BatchResultsCleanupArgs]) error {
	if w.Pool == nil {
		return fmt.Errorf("database pool not configured")
	}

	logger := w.Logger
	if logger == nil {
		logger = slog.Default()
	}

	// Delete batch results older than 7 days
	const deleteQuery = `DELETE FROM batch_ingestion_results WHERE completed_at < now() - INTERVAL '7 days'`
	result, err := w.Pool.Exec(ctx, deleteQuery)
	if err != nil {
		logger.Error("failed to delete expired batch results", "error", err)
		return fmt.Errorf("delete expired batch results: %w", err)
	}

	rows := result.RowsAffected()
	if rows > 0 {
		logger.Info("cleaned up expired batch results",
			"deleted_count", rows,
		)
	}

	return nil
}

// BatchIngestionArgs defines the job arguments for processing batch event submissions.
// Each batch job processes multiple events asynchronously and stores results
// in the batch_ingestion_results table for status queries.
type BatchIngestionArgs struct {
	// BatchID is the unique identifier for this batch job (ULID format)
	BatchID string `json:"batch_id"`
	// Events is the list of event inputs to process (max 100 per batch)
	Events []events.EventInput `json:"events"`
}

func (BatchIngestionArgs) Kind() string { return JobKindBatchIngestion }

// BatchIngestionWorker processes batch event ingestion requests asynchronously.
// It ingests each event individually, tracks success/failure/duplicate status,
// and stores aggregate results in the database for client polling via GET /batch-status/{id}.
//
// The worker logs structured information about batch progress including counts of
// created, duplicate, and failed events. Individual event failures do not fail the
// entire batch - partial success is supported.
type BatchIngestionWorker struct {
	river.WorkerDefaults[BatchIngestionArgs]
	// IngestService handles individual event ingestion logic
	IngestService *events.IngestService
	// Pool provides database access for storing batch results
	Pool *pgxpool.Pool
	// Logger provides structured logging (defaults to slog.Default() if nil)
	Logger *slog.Logger
	// ReconciliationEnabled controls whether reconciliation jobs are enqueued
	// after successful event ingestion. Set to true only when a ReconciliationService
	// is configured and the ReconciliationWorker is registered.
	ReconciliationEnabled bool
	// BoundaryFallbackMaxLookups caps boundary-geocoder lookups for this batch.
	// Negative means unlimited (bounded only by the time window).
	BoundaryFallbackMaxLookups int
	// BoundaryFallbackBudget is the wall-clock budget for boundary-geocoder
	// lookups in this batch. Zero means no window.
	BoundaryFallbackBudget time.Duration
	storeResults           func(context.Context, postgres.CreateBatchIngestionResultParams) error
}

// BatchLocationBudget carries the boundary-geocoder budget into worker
// construction. Kept explicit (no globals) so each deployment's config reaches
// the worker that enforces it.
type BatchLocationBudget struct {
	// MaxLookups is the per-batch lookup cap; negative means unlimited.
	MaxLookups int
	// Window is the per-batch wall-clock budget; zero means no window.
	Window time.Duration
}

// resolutionOutcome names the single location-resolution outcome that changed
// between two budget snapshots. Resolved wins over unresolved over skipped: one
// Ingest call performs at most one boundary lookup, so exactly one counter can
// advance; this only disambiguates a corrupt or externally-mutated budget.
func resolutionOutcome(before, after geoloc.BatchStats) string {
	switch {
	case after.Resolved > before.Resolved:
		return "resolved"
	case after.Unresolved > before.Unresolved:
		return "unresolved"
	case after.Skipped > before.Skipped:
		return "skipped"
	default:
		return ""
	}
}

func (BatchIngestionWorker) Kind() string { return JobKindBatchIngestion }

func (w BatchIngestionWorker) Work(ctx context.Context, job *river.Job[BatchIngestionArgs]) error {
	if w.IngestService == nil {
		return fmt.Errorf("ingest service not configured")
	}
	storeResults := w.storeResults
	if storeResults == nil {
		if w.Pool == nil {
			return fmt.Errorf("database pool not configured")
		}
		storeResults = postgres.New(w.Pool).CreateBatchIngestionResult
	}
	if job == nil {
		return fmt.Errorf("batch ingestion job missing")
	}

	batchID := job.Args.BatchID
	if batchID == "" {
		return fmt.Errorf("batch ID is required")
	}

	logger := w.Logger
	if logger == nil {
		logger = slog.Default()
	}

	logger.Info("starting batch ingestion",
		"batch_id", batchID,
		"event_count", len(job.Args.Events),
		"attempt", job.Attempt,
	)

	// The boundary geocoder fallback is bounded per batch: a budget carried in
	// the context caps both lookups and wall-clock time so one large feed cannot
	// outlive the scraper's poll window. Without a resolver there is nothing to
	// budget, so the context stays untouched (byte-identical pre-fallback path).
	var budget *geoloc.Budget
	if w.IngestService.LocationResolverEnabled() {
		budget = geoloc.NewBudget(w.BoundaryFallbackMaxLookups, w.BoundaryFallbackBudget)
		ctx = geoloc.WithBudget(ctx, budget)
	}

	// Process each event in the batch
	var successCount, duplicateCount, failureCount int
	results := make([]map[string]any, 0, len(job.Args.Events))
	for i, eventInput := range job.Args.Events {
		var statsBefore geoloc.BatchStats
		if budget != nil {
			statsBefore = budget.Stats()
		}

		result, err := w.IngestService.Ingest(ctx, eventInput)
		itemResult := map[string]any{
			"index": i,
		}

		// Report how the boundary geocoder treated this event, but only when it
		// actually ran (or was skipped for this event). Batches from nodes with
		// the fallback disabled keep their existing result shape.
		if budget != nil {
			if outcome := resolutionOutcome(statsBefore, budget.Stats()); outcome != "" {
				itemResult["location_resolution"] = outcome
			}
		}

		if err != nil {
			itemResult["status"] = "failed"
			itemResult["error"] = err.Error()
			failureCount++
			logger.Warn("batch event ingestion failed",
				"batch_id", batchID,
				"index", i,
				"error", err,
			)
		} else if result.IsDuplicate {
			itemResult["status"] = "duplicate"
			if result.Event != nil {
				itemResult["event_id"] = result.Event.ULID
			}
			duplicateCount++
		} else {
			itemResult["status"] = "created"
			if result.Event != nil {
				itemResult["event_id"] = result.Event.ULID

				// Log reconciliation-relevant result fields for debugging (srv-titkr)
				logger.Debug("batch event created with reconciliation fields",
					"batch_id", batchID,
					"event_ulid", result.Event.ULID,
					"place_ulid", result.PlaceULID,
					"org_ulid", result.OrganizerULID,
				)
			}
			successCount++
		}

		if err == nil && result.Event != nil && (result.PlaceULID != "" || result.OrganizerULID != "") {
			// A published venue can be an update to an existing occurrence.
			if riverClient, err := river.ClientFromContextSafely[pgx.Tx](ctx); err != nil {
				logger.Warn("river client not available for geocoding enqueue",
					"batch_id", batchID,
					"event_ulid", result.Event.ULID,
					"error", err,
				)
			} else {
				if result.PlaceULID != "" {
					var args river.JobArgs = GeocodeEventArgs{EventID: result.Event.ULID}
					if result.IsDuplicate {
						args = GeocodePlaceArgs{PlaceID: result.PlaceULID}
					}
					_, err := riverClient.Insert(ctx, args, &river.InsertOpts{
						Queue:       "geocoding",
						MaxAttempts: GeocodingMaxAttempts,
					})
					if err != nil {
						logger.Warn("failed to enqueue geocoding job for batch event",
							"batch_id", batchID,
							"event_ulid", result.Event.ULID,
							"error", err,
						)
					}
				}

				// Enqueue reconciliation jobs for place and org (srv-titkr)
				// Only enqueue when reconciliation is enabled and the worker is registered.
				if w.ReconciliationEnabled {
					if result.PlaceULID != "" {
						_, err := riverClient.Insert(ctx, ReconciliationArgs{
							EntityType: "place",
							EntityID:   result.PlaceULID,
						}, &river.InsertOpts{
							Queue:       "reconciliation",
							MaxAttempts: ReconciliationMaxAttempts,
						})
						if err != nil {
							logger.Warn("failed to enqueue place reconciliation for batch event",
								"batch_id", batchID,
								"place_ulid", result.PlaceULID,
								"error", err,
							)
						}
					}
					if result.OrganizerULID != "" {
						_, err := riverClient.Insert(ctx, ReconciliationArgs{
							EntityType: "organization",
							EntityID:   result.OrganizerULID,
						}, &river.InsertOpts{
							Queue:       "reconciliation",
							MaxAttempts: ReconciliationMaxAttempts,
						})
						if err != nil {
							logger.Warn("failed to enqueue org reconciliation for batch event",
								"batch_id", batchID,
								"org_ulid", result.OrganizerULID,
								"error", err,
							)
						}
					}
				}
			}
		}

		results = append(results, itemResult)
	}

	logger.Info("batch ingestion processing complete",
		"batch_id", batchID,
		"total", len(job.Args.Events),
		"created", successCount,
		"duplicates", duplicateCount,
		"failures", failureCount,
	)

	// Exactly one location-resolution summary per batch, and only when the
	// fallback is enabled — otherwise the batch never touched the geocoder.
	// Skip the line when nothing happened (batch inside the boundary), so an
	// enabled node does not log noise for every ordinary feed.
	if budget != nil {
		if s := budget.Stats(); s.Resolved+s.Unresolved+s.Skipped > 0 {
			logger.Info("batch location resolution summary",
				"batch_id", batchID,
				"resolved", s.Resolved,
				"unresolved", s.Unresolved,
				"skipped", s.Skipped,
			)
		}
	}

	// Store batch results in a table for status queries using SQLc
	resultsJSON, err := json.Marshal(results)
	if err != nil {
		logger.Error("failed to marshal batch results",
			"batch_id", batchID,
			"error", err,
		)
		return fmt.Errorf("marshal batch results: %w", err)
	}

	err = storeResults(ctx, postgres.CreateBatchIngestionResultParams{
		BatchID:     batchID,
		Results:     resultsJSON,
		CompletedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
	})
	if err != nil {
		logger.Error("failed to store batch results",
			"batch_id", batchID,
			"error", err,
		)
		return fmt.Errorf("store batch results: %w", err)
	}

	logger.Info("batch ingestion completed successfully",
		"batch_id", batchID,
	)

	return nil
}

func NewWorkers() *river.Workers {
	workers := river.NewWorkers()
	river.AddWorker[DeduplicationArgs](workers, DeduplicationWorker{})
	return workers
}

// NewWorkersWithPool creates workers including cleanup jobs that need DB access.
func NewWorkersWithPool(pool *pgxpool.Pool, ingestService *events.IngestService, eventsRepo events.Repository, geocodingService *geocoding.GeocodingService, reconciliationService KGService, placeService PlaceUpdater, orgService OrgUpdater, logger *slog.Logger, slot string, submissionRepo domainScraper.SubmissionRepository, enrichmentRefreshDays int, locationBudget BatchLocationBudget) *river.Workers {
	return NewWorkersWithScraper(pool, ingestService, eventsRepo, geocodingService, reconciliationService, placeService, orgService, logger, slot, nil, (*postgres.Queries)(nil), submissionRepo, 0, 0, 0, enrichmentRefreshDays, locationBudget)
}

// scraperQueries combines both config and sources queries needed by scrape workers.
type scraperQueries interface {
	GetScraperConfig(ctx context.Context) (postgres.ScraperConfig, error)
	ListScraperSourcesWithLatestRun(ctx context.Context, enabled pgtype.Bool) ([]postgres.ListScraperSourcesWithLatestRunRow, error)
}

// NewWorkersWithScraper creates workers like NewWorkersWithPool but also
// registers ScrapeSourceWorker when a non-nil scraper is provided.
func NewWorkersWithScraper(pool *pgxpool.Pool, ingestService *events.IngestService, eventsRepo events.Repository, geocodingService *geocoding.GeocodingService, reconciliationService KGService, placeService PlaceUpdater, orgService OrgUpdater, logger *slog.Logger, slot string, scr scraperSourceScraper, cfgQueries scraperQueries, submissionRepo domainScraper.SubmissionRepository, scrapeSourceJobTimeout, chainEnqueueTimeout time.Duration, chainEnqueueRetries int, enrichmentRefreshDays int, locationBudget BatchLocationBudget) *river.Workers {
	workers := NewWorkers()
	river.AddWorker[IdempotencyCleanupArgs](workers, IdempotencyCleanupWorker{
		Pool:   pool,
		Logger: logger,
		Slot:   slot,
	})
	river.AddWorker[BatchResultsCleanupArgs](workers, BatchResultsCleanupWorker{
		Pool:   pool,
		Logger: logger,
	})
	river.AddWorker[BatchIngestionArgs](workers, BatchIngestionWorker{
		IngestService:              ingestService,
		Pool:                       pool,
		Logger:                     logger,
		ReconciliationEnabled:      reconciliationService != nil,
		BoundaryFallbackMaxLookups: locationBudget.MaxLookups,
		BoundaryFallbackBudget:     locationBudget.Window,
	})
	river.AddWorker[ReviewQueueCleanupArgs](workers, ReviewQueueCleanupWorker{
		Repo:   eventsRepo,
		Pool:   pool,
		Logger: logger,
		Slot:   slot,
	})
	river.AddWorker[UsageRollupArgs](workers, UsageRollupWorker{
		Pool:   pool,
		Logger: logger,
		Slot:   slot,
	})
	river.AddWorker[CleanupGeocodingCacheArgs](workers, CleanupGeocodingCacheWorker{
		Pool:             pool,
		Logger:           logger,
		Slot:             slot,
		PreserveTopCount: 10000, // TODO: Read from config
	})

	// Geocoding enrichment workers (srv-qq7o1)
	if geocodingService != nil {
		river.AddWorker[GeocodePlaceArgs](workers, GeocodePlaceWorker{
			Pool:             pool,
			GeocodingService: geocodingService,
			Logger:           logger,
		})
		river.AddWorker[GeocodeEventArgs](workers, GeocodeEventWorker{
			Pool:             pool,
			GeocodingService: geocodingService,
			Logger:           logger,
		})
	}

	// Knowledge graph reconciliation workers (srv-titkr)
	if reconciliationService != nil {
		river.AddWorker[ReconciliationArgs](workers, ReconciliationWorker{
			Pool:                  pool,
			ReconciliationService: reconciliationService,
			Logger:                logger,
		})
		river.AddWorker[EnrichmentArgs](workers, EnrichmentWorker{
			Pool:                  pool,
			ReconciliationService: reconciliationService,
			PlaceService:          placeService,
			OrgService:            orgService,
			Logger:                logger,
			EnrichmentRefreshDays: enrichmentRefreshDays,
		})
	}

	// Periodic scrape worker (srv-pfeud)
	if scr != nil {
		river.AddWorker[ScrapeSourceArgs](workers, ScrapeSourceWorker{
			Scraper:        scr,
			ConfigQueries:  cfgQueries,
			Logger:         logger,
			JobTimeout:     scrapeSourceJobTimeout,
			SourceTimeouts: postgres.New(pool),
			EnqueueTimeout: chainEnqueueTimeout,
			EnqueueRetries: chainEnqueueRetries,
			Slot:           slot,
		})
	}

	// Orchestrator worker (srv-x7oba)
	// cfgQueries is *postgres.Queries which implements both scraperConfigReader and
	// scrapeOrchestratorSourcesReader interfaces (GetScraperConfig and ListScraperSourcesWithLatestRun).
	// Only register if cfgQueries is non-nil to avoid nil pointer dereference.
	if cfgQueries != nil {
		river.AddWorker[ScrapeOrchestratorArgs](workers, &ScrapeOrchestratorWorker{
			ConfigQueries: cfgQueries,
			SourcesReader: cfgQueries,
			Logger:        logger,
			Slot:          slot,
		})
	}

	// URL submission validation workers (srv-m9bja)
	river.AddWorker[ValidateSubmissionsSchedulerArgs](workers, ValidateSubmissionsSchedulerWorker{
		Repo:   submissionRepo,
		Logger: logger,
	})
	river.AddWorker[ValidateSubmissionsBatchArgs](workers, ValidateSubmissionsBatchWorker{
		Repo:   submissionRepo,
		Logger: logger,
	})

	// Submissions cleanup worker (srv-3sac0)
	river.AddWorker[SubmissionsCleanupArgs](workers, SubmissionsCleanupWorker{
		Pool:   pool,
		Logger: logger,
	})

	return workers
}
