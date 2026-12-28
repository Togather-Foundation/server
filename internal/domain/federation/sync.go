package federation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/ids"
	"github.com/Togather-Foundation/server/internal/jsonld"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/rs/zerolog"
)

var (
	ErrInvalidJSONLD        = errors.New("invalid JSON-LD payload")
	ErrMissingID            = errors.New("missing @id field in JSON-LD")
	ErrMissingType          = errors.New("missing @type field in JSON-LD")
	ErrUnsupportedType      = errors.New("unsupported @type")
	ErrMissingRequiredField = errors.New("missing required field")
	ErrInvalidDateFormat    = errors.New("invalid date format (must be RFC3339)")

	// Authorization failures for inbound federation sync. All fail closed
	// before any database write.

	// ErrFederationNodeNotBound means the authenticated API key is not bound to
	// a federation node (or its binding is malformed).
	ErrFederationNodeNotBound = errors.New("api key is not bound to a federation node")
	// ErrFederationNodeMismatch means the payload @id host does not resolve to
	// the federation node bound to the authenticated API key.
	ErrFederationNodeMismatch = errors.New("payload origin does not match the authenticated federation node")
	// ErrFederationNodeInactive means the bound node is not permitted to push
	// events to this node (status, sync_enabled, or sync_direction).
	ErrFederationNodeInactive = errors.New("federation node may not push events to this node")
	// ErrForeignEntityURI means a nested location/organizer @id belongs to a
	// different federation node than the event.
	ErrForeignEntityURI = errors.New("nested entity URI belongs to a different federation node")
)

// SyncRepository defines the data access interface for federation sync operations.
type SyncRepository interface {
	GetEventByFederationURI(ctx context.Context, federationUri string) (Event, error)
	UpsertFederatedEvent(ctx context.Context, arg UpsertFederatedEventParams) (Event, error)
	GetFederationNodeByDomain(ctx context.Context, nodeDomain string) (FederationNode, error)
	CreateOccurrence(ctx context.Context, params OccurrenceCreateParams) error
	UpsertPlace(ctx context.Context, params PlaceCreateParams) (*PlaceRecord, error)
	UpsertOrganization(ctx context.Context, params OrganizationCreateParams) (*OrganizationRecord, error)
	WithTransaction(ctx context.Context, fn func(txRepo SyncRepository) error) error
	GetIdempotencyKey(ctx context.Context, key string) (*IdempotencyKey, error)
	InsertIdempotencyKey(ctx context.Context, params IdempotencyKeyParams) error
}

// IdempotencyKey represents a stored idempotency key entry.
type IdempotencyKey struct {
	Key         string
	RequestHash string
	EventULID   *string
	CreatedAt   time.Time
}

// IdempotencyKeyParams holds parameters for creating an idempotency key.
type IdempotencyKeyParams struct {
	Key         string
	RequestHash string
	EventULID   string
}

// OccurrenceCreateParams holds parameters for creating an event occurrence.
type OccurrenceCreateParams struct {
	EventID    pgtype.UUID
	StartTime  time.Time
	EndTime    *time.Time
	Timezone   string
	VirtualURL *string
}

// PlaceCreateParams holds parameters for creating or upserting a place.
type PlaceCreateParams struct {
	ULID            string
	Name            string
	AddressLocality string
	AddressRegion   string
	AddressCountry  string
	FederationURI   *string
	StreetAddress   string
	PostalCode      string
	Latitude        *float64
	Longitude       *float64
	Telephone       string
	Email           string
	URL             string
	Description     string
}

// PlaceRecord represents a place record returned from database operations.
type PlaceRecord struct {
	ID   string
	ULID string
}

// OrganizationCreateParams holds parameters for creating or upserting an organization.
type OrganizationCreateParams struct {
	ULID            string
	Name            string
	AddressLocality string
	AddressRegion   string
	AddressCountry  string
	FederationURI   *string
	Description     string
	Email           string
	Telephone       string
	URL             string
	StreetAddress   string
	PostalCode      string
}

// OrganizationRecord represents an organization record returned from database operations.
type OrganizationRecord struct {
	ID   string
	ULID string
}

// Event represents a minimal event structure (matching database model).
type Event struct {
	ID            pgtype.UUID
	ULID          string
	Name          string
	FederationURI pgtype.Text
	OriginNodeID  pgtype.UUID
}

// FederationNode represents a minimal federation node structure.
type FederationNode struct {
	ID         pgtype.UUID
	NodeDomain string

	FederationStatus string
	SyncEnabled      bool
	SyncDirection    string

	// TrustLevel is populated for observability only. Inbound sync deliberately
	// does not gate on trust level (a low-trust active node may still push);
	// see the low-trust acceptance test.
	TrustLevel int
}

// CanAcceptInboundSync reports whether this node may push events to us.
//
// A node accepts inbound sync only when it is active, sync is enabled, and its
// direction allows inbound traffic (bidirectional or pull_only).
//
// NULL semantics: federation_nodes.sync_enabled is nullable with a column
// default of true, and sync_direction is nullable with a default of
// 'bidirectional'. The repository normalises a NULL/empty value to the default
// before this method is called, so a zero-value struct is NOT considered
// inbound-capable — callers must populate SyncEnabled/SyncDirection from the
// database row.
func (n FederationNode) CanAcceptInboundSync() bool {
	if n.FederationStatus != FederationStatusActive || !n.SyncEnabled {
		return false
	}
	return n.SyncDirection == SyncDirectionBidirectional ||
		n.SyncDirection == SyncDirectionPullOnly
}

// UpsertFederatedEventParams matches the generated SQLc params.
type UpsertFederatedEventParams struct {
	Ulid                  string
	Name                  string
	Synthetic             bool
	Description           pgtype.Text
	LifecycleState        string
	EventStatus           pgtype.Text
	AttendanceMode        pgtype.Text
	OrganizerID           pgtype.UUID
	PrimaryVenueID        pgtype.UUID
	SeriesID              pgtype.UUID
	ImageUrl              pgtype.Text
	PublicUrl             pgtype.Text
	VirtualUrl            pgtype.Text
	Keywords              []string
	InLanguage            []string
	DefaultLanguage       pgtype.Text
	IsAccessibleForFree   pgtype.Bool
	AccessibilityFeatures []string
	EventDomain           pgtype.Text
	OriginNodeID          pgtype.UUID
	FederationUri         pgtype.Text
	LicenseUrl            string
	LicenseStatus         string
	Confidence            pgtype.Numeric
	QualityScore          pgtype.Int4
	Version               int32
	CreatedAt             pgtype.Timestamptz
	UpdatedAt             pgtype.Timestamptz
	PublishedAt           pgtype.Timestamptz
}

// SyncService handles federation sync operations.
type SyncService struct {
	repo      SyncRepository
	validator *jsonld.Validator
	logger    zerolog.Logger
}

// NewSyncService creates a new sync service.
// validator can be nil to disable SHACL validation.
func NewSyncService(repo SyncRepository, validator *jsonld.Validator, logger zerolog.Logger) *SyncService {
	return &SyncService{
		repo:      repo,
		validator: validator,
		logger:    logger,
	}
}

// SyncEventParams holds the input for syncing an event.
type SyncEventParams struct {
	Payload        map[string]any // JSON-LD payload
	IdempotencyKey string         // Optional idempotency key from header

	// CallerNodeID is the federation node bound to the authenticated API key.
	// It is the only trusted origin identity for the request: the payload @id
	// host must resolve to this node. An empty value means the calling key is
	// unbound and the sync is rejected.
	CallerNodeID string
}

// SyncEventResult holds the result of syncing an event.
type SyncEventResult struct {
	EventULID     string
	FederationURI string
	IsNew         bool
	IsDuplicate   bool // True if request was deduplicated via idempotency key
}

// SyncEvent processes an incoming federated event and upserts it.
func (s *SyncService) SyncEvent(ctx context.Context, params SyncEventParams) (*SyncEventResult, error) {
	start := time.Now()

	// Check for context cancellation
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Validate JSON-LD structure
	if err := s.validateJSONLD(params.Payload); err != nil {
		s.logger.Error().
			Err(err).
			Str("idempotency_key", params.IdempotencyKey).
			Msg("federation sync: invalid JSON-LD payload")
		return nil, err
	}

	// Validate against SHACL shapes (if validator is configured)
	if s.validator != nil {
		if err := s.validator.ValidateEvent(ctx, params.Payload); err != nil {
			s.logger.Error().
				Err(err).
				Str("idempotency_key", params.IdempotencyKey).
				Msg("federation sync: SHACL validation failed")
			return nil, fmt.Errorf("%w: %v", ErrInvalidJSONLD, err)
		}
	}

	// Extract @id (federation URI)
	federationURI, err := s.extractID(params.Payload)
	if err != nil {
		s.logger.Error().
			Err(err).
			Str("idempotency_key", params.IdempotencyKey).
			Msg("federation sync: failed to extract @id")
		return nil, err
	}

	// Extract and validate @type
	eventType, err := s.extractType(params.Payload)
	if err != nil {
		s.logger.Error().
			Err(err).
			Str("federation_uri", federationURI).
			Str("idempotency_key", params.IdempotencyKey).
			Msg("federation sync: failed to extract @type")
		return nil, err
	}
	if eventType != "Event" {
		s.logger.Error().
			Str("federation_uri", federationURI).
			Str("type", eventType).
			Str("idempotency_key", params.IdempotencyKey).
			Msg("federation sync: unsupported @type")
		return nil, fmt.Errorf("%w: expected Event, got %s", ErrUnsupportedType, eventType)
	}

	s.logger.Info().
		Str("federation_uri", federationURI).
		Str("idempotency_key", params.IdempotencyKey).
		Msg("federation sync: starting event sync")

	// Authorize the caller BEFORE any read/write that could leak or mutate
	// state. The authenticated API key's node binding is the only trusted
	// origin identity; the payload @id host is untrusted input.
	originNode, err := s.authorizeSync(ctx, params.CallerNodeID, federationURI)
	if err != nil {
		s.logger.Warn().
			Err(err).
			Str("federation_uri", federationURI).
			Str("caller_node_id", params.CallerNodeID).
			Str("idempotency_key", params.IdempotencyKey).
			Msg("federation sync: authorization failed")
		return nil, err
	}

	// Compute payload hash for idempotency checks
	payloadHash, err := computePayloadHash(params.Payload)
	if err != nil {
		s.logger.Error().
			Err(err).
			Str("federation_uri", federationURI).
			Msg("federation sync: failed to compute payload hash")
		return nil, fmt.Errorf("failed to compute payload hash: %w", err)
	}

	// Check idempotency key if provided
	if params.IdempotencyKey != "" {
		keyEntry, err := s.repo.GetIdempotencyKey(ctx, params.IdempotencyKey)
		if err == nil && keyEntry != nil {
			// Idempotency key exists
			if keyEntry.RequestHash == payloadHash && keyEntry.EventULID != nil {
				// Same payload, return existing event
				existing, err := s.repo.GetEventByFederationURI(ctx, federationURI)
				if err == nil {
					s.logger.Info().
						Str("federation_uri", federationURI).
						Str("event_ulid", existing.ULID).
						Str("idempotency_key", params.IdempotencyKey).
						Dur("duration_ms", time.Since(start)).
						Msg("federation sync: deduplicated via idempotency key")
					return &SyncEventResult{
						EventULID:     existing.ULID,
						FederationURI: federationURI,
						IsNew:         false,
						IsDuplicate:   true,
					}, nil
				}
			}
			// Different payload with same key - conflict
			s.logger.Warn().
				Str("federation_uri", federationURI).
				Str("idempotency_key", params.IdempotencyKey).
				Msg("federation sync: idempotency key conflict")
			return nil, fmt.Errorf("idempotency key conflict: different payload for same key")
		}
	}

	// Execute all database operations in a transaction
	var result *SyncEventResult
	err = s.repo.WithTransaction(ctx, func(txRepo SyncRepository) error {
		// Check for context cancellation before database operations
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("context cancelled: %w", err)
		}

		// Check if event already exists
		existing, err := txRepo.GetEventByFederationURI(ctx, federationURI)
		isNew := err != nil // If error, event doesn't exist

		// Check for context cancellation before upsert
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("context cancelled: %w", err)
		}

		// Generate local ULID (or reuse existing one)
		var localULID string
		if isNew {
			ulid, err := ids.NewULID()
			if err != nil {
				return fmt.Errorf("failed to generate ULID: %w", err)
			}
			localULID = ulid
		} else {
			localULID = existing.ULID
		}

		// Map JSON-LD to database params. originNode was authorized above; its
		// ID is the only node this payload may be attributed to.
		dbParams, occurrenceData, err := s.mapJSONLDToEvent(params.Payload, localULID, federationURI, originNode.ID)
		if err != nil {
			return fmt.Errorf("map JSON-LD to event: %w", err)
		}

		// Extract nested entities and authorize their @id hosts BEFORE any
		// write. A payload that references another node's place/organization
		// must not upsert (and therefore overwrite) that peer row.
		placeParams, err := extractPlaceFromPayload(params.Payload)
		if err != nil {
			return fmt.Errorf("extract place: %w", err)
		}
		if placeParams != nil {
			if err := validateNestedEntityURI(placeParams.FederationURI, originNode.NodeDomain); err != nil {
				return fmt.Errorf("place: %w", err)
			}
		}

		orgParams, err := extractOrganizationFromPayload(params.Payload)
		if err != nil {
			return fmt.Errorf("extract organization: %w", err)
		}
		if orgParams != nil {
			if err := validateNestedEntityURI(orgParams.FederationURI, originNode.NodeDomain); err != nil {
				return fmt.Errorf("organization: %w", err)
			}
		}

		// Upsert place/location if present
		if placeParams != nil {
			place, err := txRepo.UpsertPlace(ctx, *placeParams)
			if err != nil {
				return fmt.Errorf("upsert place: %w", err)
			}
			// Link place to event
			var placeUUID pgtype.UUID
			if err := placeUUID.Scan(place.ID); err != nil {
				return fmt.Errorf("parse place UUID: %w", err)
			}
			dbParams.PrimaryVenueID = placeUUID
		}

		// Upsert organization if present
		if orgParams != nil {
			org, err := txRepo.UpsertOrganization(ctx, *orgParams)
			if err != nil {
				return fmt.Errorf("upsert organization: %w", err)
			}
			// Link organization to event
			var orgUUID pgtype.UUID
			if err := orgUUID.Scan(org.ID); err != nil {
				return fmt.Errorf("parse organization UUID: %w", err)
			}
			dbParams.OrganizerID = orgUUID
		}

		// Upsert event
		event, err := txRepo.UpsertFederatedEvent(ctx, dbParams)
		if err != nil {
			return fmt.Errorf("failed to upsert event: %w", err)
		}

		// Create occurrence if we have occurrence data
		if occurrenceData != nil {
			occurrenceData.EventID = event.ID
			if err := txRepo.CreateOccurrence(ctx, *occurrenceData); err != nil {
				return fmt.Errorf("failed to create occurrence: %w", err)
			}
		}

		// Store idempotency key if provided
		if params.IdempotencyKey != "" {
			_ = txRepo.InsertIdempotencyKey(ctx, IdempotencyKeyParams{
				Key:         params.IdempotencyKey,
				RequestHash: payloadHash,
				EventULID:   localULID,
			})
			// Explicitly ignore error: idempotency is best-effort
			// This could fail if key already exists, which is fine
		}

		result = &SyncEventResult{
			EventULID:     localULID,
			FederationURI: federationURI,
			IsNew:         isNew,
			IsDuplicate:   false,
		}

		// Log successful sync within transaction
		parsedURL, _ := url.Parse(federationURI)
		nodeDomain := ""
		if parsedURL != nil {
			nodeDomain = parsedURL.Host
		}
		s.logger.Info().
			Str("federation_uri", federationURI).
			Str("event_ulid", localULID).
			Str("node_domain", nodeDomain).
			Bool("is_new", isNew).
			Msg("federation sync: event upserted")

		return nil
	})

	if err != nil {
		s.logger.Error().
			Err(err).
			Str("federation_uri", federationURI).
			Dur("duration_ms", time.Since(start)).
			Msg("federation sync: transaction failed")
		return nil, err
	}

	s.logger.Info().
		Str("federation_uri", federationURI).
		Str("event_ulid", result.EventULID).
		Bool("is_new", result.IsNew).
		Dur("duration_ms", time.Since(start)).
		Msg("federation sync: completed successfully")

	return result, nil
}

// validateJSONLD performs basic JSON-LD validation.
func (s *SyncService) validateJSONLD(payload map[string]any) error {
	if len(payload) == 0 {
		return ErrInvalidJSONLD
	}

	// v1 accepts a flat Event with known contexts. Arbitrary term aliases
	// could conceal explicit terms from this decoder.
	if !supportedFederationContext(payload["@context"]) {
		return fmt.Errorf("%w: federation requires a supported @context", ErrInvalidJSONLD)
	}
	if hasNestedFederationProperties(payload) {
		return fmt.Errorf("%w: federation requires a flat Event", ErrInvalidJSONLD)
	}
	if _, present := payload["sel:venueDisclosure"]; present {
		return fmt.Errorf("%w: federation v1 does not support registration-gated physical venues", ErrInvalidJSONLD)
	}
	for _, key := range []string{"virtualLocationDisclosure", "sel:virtualLocationDisclosure", "https://schema.togather.foundation/ns#virtualLocationDisclosure"} {
		if _, present := payload[key]; present {
			return fmt.Errorf("%w: federation v1 does not support registration-gated online access", ErrInvalidJSONLD)
		}
	}
	marker, present := payload["sel:synthetic"]
	if _, isBoolean := marker.(bool); present && !isBoolean {
		return fmt.Errorf("%w: sel:synthetic must be a boolean", ErrInvalidJSONLD)
	}

	// The v1 federation contract can represent CC0. Hold other terms at the
	// boundary so importing them cannot apply the CC0 default.
	if !federationLicenseDeclarationsAreCC0(payload) {
		return fmt.Errorf("%w: federation requires a CC0 license", ErrInvalidJSONLD)
	}
	if federationHasContributorNotice(payload) {
		return fmt.Errorf("%w: federation does not support contributor attribution", ErrInvalidJSONLD)
	}
	for _, key := range []string{"licenseStatus", "license_status", "sel:licenseStatus", "https://schema.togather.foundation/ns#licenseStatus"} {
		if value, present := payload[key]; present && value != "cc0" {
			return fmt.Errorf("%w: federation requires cc0 license status", ErrInvalidJSONLD)
		}
	}
	for _, key := range []string{"attributions", "sel:attributions", "https://schema.togather.foundation/ns#attributions"} {
		if value, present := payload[key]; present {
			entries, ok := value.([]any)
			if !ok {
				return fmt.Errorf("%w: invalid contributor attribution", ErrInvalidJSONLD)
			}
			for _, raw := range entries {
				entry, ok := raw.(map[string]any)
				if !ok || hasNestedFederationProperties(entry) || entry["@context"] != nil ||
					!federationCC0License(entry["sel:licenseId"]) || !federationCC0License(entry["license"]) ||
					!federationLicenseDeclarationsAreCC0(entry) {
					return fmt.Errorf("%w: federation requires CC0 contributions", ErrInvalidJSONLD)
				}
				if federationHasContributorNotice(entry) {
					return fmt.Errorf("%w: federation does not support contributor attribution", ErrInvalidJSONLD)
				}
			}
		}
	}

	return nil
}

func supportedFederationContext(raw any) bool {
	switch context := raw.(type) {
	case string:
		switch context {
		case "https://schema.org", "https://schema.org/", "http://schema.org", "http://schema.org/",
			"https://togather.foundation/contexts/sel/v0.1.jsonld", "https://sel.togather.foundation/contexts/sel/v0.1.jsonld":
			return true
		}
	case []any:
		for _, entry := range context {
			if !supportedFederationContext(entry) {
				return false
			}
		}
		return len(context) != 0
	case map[string]any:
		document, err := jsonld.LoadDefaultContext()
		if err != nil {
			return false
		}
		definitions, ok := document["@context"].(map[string]any)
		if !ok {
			return false
		}
		for key, value := range context {
			if key == "@vocab" && (value == "https://schema.org/" || value == "http://schema.org/") {
				continue
			}
			definition, present := definitions[key]
			if !present || !reflect.DeepEqual(value, definition) {
				return false
			}
		}
		return len(context) != 0
	}
	return false
}

func hasNestedFederationProperties(payload map[string]any) bool {
	for _, key := range []string{"@nest", "@graph", "@included", "@reverse"} {
		if _, present := payload[key]; present {
			return true
		}
	}
	return false
}

func federationHasContributorNotice(document map[string]any) bool {
	for _, key := range []string{"attributionText", "attributionURL", "sel:attributionText", "sel:attributionURL",
		"https://schema.togather.foundation/ns#attributionText", "https://schema.togather.foundation/ns#attributionURL"} {
		if value, present := document[key]; present && value != "" {
			return true
		}
	}
	return false
}

func federationLicenseDeclarationsAreCC0(document map[string]any) bool {
	for _, key := range []string{"license", "schema:license", "https://schema.org/license", "http://schema.org/license",
		"dcterms:license", "http://purl.org/dc/terms/license"} {
		if value, present := document[key]; present && !federationCC0License(value) {
			return false
		}
	}
	return true
}

func federationCC0License(raw any) bool {
	value, ok := raw.(string)
	if !ok || strings.TrimSpace(value) == "" {
		return false
	}
	license, supported := events.ResolveLicense(value)
	return supported && license.License == events.LicenseCC0
}

// extractID extracts the @id field from JSON-LD.
func (s *SyncService) extractID(payload map[string]any) (string, error) {
	id, ok := payload["@id"]
	if !ok {
		return "", ErrMissingID
	}

	idStr, ok := id.(string)
	if !ok || idStr == "" {
		return "", ErrMissingID
	}

	// Validate it's a valid URL with http(s) scheme
	parsed, err := url.Parse(idStr)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("%w: invalid URL format", ErrMissingID)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		return idStr, nil
	default:
		return "", fmt.Errorf("%w: invalid URL scheme", ErrMissingID)
	}
}

// extractType extracts the @type field from JSON-LD.
func (s *SyncService) extractType(payload map[string]any) (string, error) {
	typeVal, ok := payload["@type"]
	if !ok {
		return "", ErrMissingType
	}

	typeStr, ok := typeVal.(string)
	if !ok || typeStr == "" {
		return "", ErrMissingType
	}

	return typeStr, nil
}

// authorizeSync verifies that the authenticated API key is bound to the
// federation node that minted the payload @id, and that the node may accept
// inbound sync. It fails closed and must run before any database write.
func (s *SyncService) authorizeSync(ctx context.Context, callerNodeID, federationURI string) (FederationNode, error) {
	if callerNodeID == "" {
		return FederationNode{}, ErrFederationNodeNotBound
	}

	var callerUUID pgtype.UUID
	if err := callerUUID.Scan(callerNodeID); err != nil {
		// A malformed binding is treated as unbound so the response does not
		// distinguish it from a key that was never bound.
		return FederationNode{}, ErrFederationNodeNotBound
	}

	node, err := s.extractOriginNode(ctx, s.repo, federationURI)
	if err != nil {
		return FederationNode{}, err
	}

	// Compare node identity only. The same response is used for an unknown
	// domain and for a known node bound to a different key, so callers cannot
	// probe the node registry.
	if !node.ID.Valid || node.ID != callerUUID {
		return FederationNode{}, ErrFederationNodeMismatch
	}

	if !node.CanAcceptInboundSync() {
		return FederationNode{}, ErrFederationNodeInactive
	}

	return node, nil
}

// extractOriginNode resolves the federation node that owns the payload @id.
func (s *SyncService) extractOriginNode(ctx context.Context, repo SyncRepository, federationURI string) (FederationNode, error) {
	parsedURL, err := url.Parse(federationURI)
	if err != nil || parsedURL.Scheme == "" || parsedURL.Host == "" {
		return FederationNode{}, fmt.Errorf("%w: invalid origin @id", ErrInvalidFederationURI)
	}

	host := normalizeNodeHost(parsedURL)
	if host == "" {
		return FederationNode{}, fmt.Errorf("%w: missing origin host", ErrInvalidFederationURI)
	}

	// Get federation node by domain. A missing node is surfaced as a mismatch
	// (not a 500 and not a distinct "not found") so the endpoint does not
	// reveal whether a domain is a registered node. Any other lookup failure
	// is an infrastructure error and must not be masked as a 403.
	node, err := repo.GetFederationNodeByDomain(ctx, host)
	if err != nil {
		if errors.Is(err, ErrNodeNotFound) {
			s.logger.Debug().
				Err(err).
				Str("node_domain", host).
				Msg("federation sync: origin node not found")
			return FederationNode{}, ErrFederationNodeMismatch
		}
		s.logger.Error().
			Err(err).
			Str("node_domain", host).
			Msg("federation sync: origin node lookup failed")
		return FederationNode{}, fmt.Errorf("lookup federation node %q: %w", host, err)
	}

	return node, nil
}

// normalizeNodeHost returns the canonical federation node domain form for a URL
// authority: lowercase, no port, no trailing dot (node_domain is stored
// lowercase, without a port).
func normalizeNodeHost(u *url.URL) string {
	return strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
}

// validateNestedEntityURI rejects nested location/organizer @id values that
// point at a different federation node than the event's origin node. It must
// be called before the nested entity is upserted.
func validateNestedEntityURI(federationURI *string, nodeDomain string) error {
	if federationURI == nil || *federationURI == "" {
		return nil
	}

	parsed, err := url.Parse(*federationURI)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return fmt.Errorf("%w: invalid nested entity @id %q", ErrInvalidFederationURI, *federationURI)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		// ok
	default:
		return fmt.Errorf("%w: invalid nested entity @id scheme %q", ErrInvalidFederationURI, parsed.Scheme)
	}

	host := normalizeNodeHost(parsed)
	domain := strings.ToLower(strings.TrimSuffix(nodeDomain, "."))
	if !strings.EqualFold(host, domain) {
		return fmt.Errorf("%w: nested @id host %q does not match %q", ErrForeignEntityURI, host, domain)
	}

	return nil
}

// mapJSONLDToEvent maps JSON-LD payload to database event params and occurrence data.
func (s *SyncService) mapJSONLDToEvent(payload map[string]any, localULID, federationURI string, originNodeID pgtype.UUID) (UpsertFederatedEventParams, *OccurrenceCreateParams, error) {
	// Extract required fields first
	name, err := extractRequiredString(payload, "name", ErrMissingRequiredField)
	if err != nil {
		return UpsertFederatedEventParams{}, nil, err
	}

	// Initialize params with defaults
	params := createDefaultEventParams(localULID, federationURI, originNodeID, name)

	// Extract optional fields
	extractOptionalEventFields(payload, &params)

	// Extract occurrence data if startDate present
	occurrence, err := extractOccurrenceData(payload, federationURI)
	if err != nil {
		return params, nil, err
	}

	// Set published_at from startDate if present
	if occurrence != nil {
		params.PublishedAt = pgtype.Timestamptz{Time: occurrence.StartTime, Valid: true}
	}

	return params, occurrence, nil
}

// extractRequiredString extracts and validates a required string field from JSON-LD.
func extractRequiredString(payload map[string]any, field string, errType error) (string, error) {
	value, ok := payload[field].(string)
	if !ok || value == "" {
		return "", fmt.Errorf("%w: %s", errType, field)
	}
	return value, nil
}

// createDefaultEventParams initializes event params with default values.
func createDefaultEventParams(localULID, federationURI string, originNodeID pgtype.UUID, name string) UpsertFederatedEventParams {
	return UpsertFederatedEventParams{
		Ulid:            localULID,
		Name:            name,
		OriginNodeID:    originNodeID,
		FederationUri:   pgtype.Text{String: federationURI, Valid: true},
		LifecycleState:  DefaultLifecycleState,
		LicenseUrl:      "https://creativecommons.org/publicdomain/zero/1.0/",
		LicenseStatus:   "cc0",
		Version:         DefaultEventVersion,
		InLanguage:      []string{"en"},
		DefaultLanguage: pgtype.Text{String: "en", Valid: true},
		EventDomain:     pgtype.Text{String: "arts", Valid: true},
		CreatedAt:       pgtype.Timestamptz{Time: time.Now(), Valid: true},
		UpdatedAt:       pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}
}

// extractOptionalEventFields extracts optional fields from JSON-LD payload.
func extractOptionalEventFields(payload map[string]any, params *UpsertFederatedEventParams) {
	// Text fields
	if desc, ok := payload["description"].(string); ok && desc != "" {
		params.Description = pgtype.Text{String: desc, Valid: true}
	}
	if status, ok := payload["eventStatus"].(string); ok && status != "" {
		params.EventStatus = pgtype.Text{String: status, Valid: true}
	}
	if mode, ok := payload["eventAttendanceMode"].(string); ok && mode != "" {
		params.AttendanceMode = pgtype.Text{String: mode, Valid: true}
	}
	if urlStr, ok := payload["url"].(string); ok && urlStr != "" {
		params.PublicUrl = pgtype.Text{String: urlStr, Valid: true}
	}
	// Handle image as either a string or an ImageObject with url key
	if image, ok := payload["image"].(string); ok && image != "" {
		params.ImageUrl = pgtype.Text{String: image, Valid: true}
	} else if imageObj, ok := payload["image"].(map[string]any); ok {
		if imgURL, ok := imageObj["url"].(string); ok && imgURL != "" {
			params.ImageUrl = pgtype.Text{String: imgURL, Valid: true}
		}
	}

	// Virtual URL - check for virtualLocation or URL field
	// Handle virtualLocation as either a string or a VirtualLocation object with url key
	// Required by event_location_required constraint if no primary_venue_id
	if virtualURL, ok := payload["virtualLocation"].(string); ok && virtualURL != "" {
		params.VirtualUrl = pgtype.Text{String: virtualURL, Valid: true}
	} else if vlObj, ok := payload["virtualLocation"].(map[string]any); ok {
		if vlURL, ok := vlObj["url"].(string); ok && vlURL != "" {
			params.VirtualUrl = pgtype.Text{String: vlURL, Valid: true}
		}
	} else if urlStr, ok := payload["url"].(string); ok && urlStr != "" {
		// Fallback to url field as virtual_url to satisfy constraint
		params.VirtualUrl = pgtype.Text{String: urlStr, Valid: true}
	} else {
		// Last resort: use federation_uri as virtual_url
		// This ensures the event_location_required constraint is satisfied
		if params.FederationUri.Valid {
			params.VirtualUrl = pgtype.Text{String: params.FederationUri.String, Valid: true}
		}
	}

	// Boolean fields
	params.Synthetic, _ = payload["sel:synthetic"].(bool)
	if accessible, ok := payload["isAccessibleForFree"].(bool); ok {
		params.IsAccessibleForFree = pgtype.Bool{Bool: accessible, Valid: true}
	}

	// Array fields
	if keywords, ok := payload["keywords"].([]any); ok {
		keywordStrs := make([]string, 0, len(keywords))
		for _, kw := range keywords {
			if kwStr, ok := kw.(string); ok {
				keywordStrs = append(keywordStrs, kwStr)
			}
		}
		params.Keywords = keywordStrs
	}

	// Language with override of default
	if lang, ok := payload["inLanguage"].(string); ok && lang != "" {
		params.InLanguage = []string{lang}
		params.DefaultLanguage = pgtype.Text{String: lang, Valid: true}
	}
}

// extractOccurrenceData extracts occurrence information from JSON-LD if startDate is present.
func extractOccurrenceData(payload map[string]any, federationURI string) (*OccurrenceCreateParams, error) {
	startDateStr, ok := payload["startDate"].(string)
	if !ok || startDateStr == "" {
		return nil, nil // No occurrence data
	}

	startTime, err := time.Parse(time.RFC3339, startDateStr)
	if err != nil {
		return nil, fmt.Errorf("%w: startDate", ErrInvalidDateFormat)
	}

	occurrence := &OccurrenceCreateParams{
		StartTime: startTime,
		Timezone:  "UTC",
	}

	// Optional: endDate
	if endDateStr, ok := payload["endDate"].(string); ok && endDateStr != "" {
		if endTime, err := time.Parse(time.RFC3339, endDateStr); err == nil {
			occurrence.EndTime = &endTime
		}
	}

	// Virtual URL (required by constraint, use federation URI as fallback)
	if urlStr, ok := payload["url"].(string); ok && urlStr != "" {
		occurrence.VirtualURL = &urlStr
	} else {
		occurrence.VirtualURL = &federationURI
	}

	return occurrence, nil
}

// extractPlaceFromPayload extracts place/location information from JSON-LD payload.
// Returns nil if no location is present.
func extractPlaceFromPayload(payload map[string]any) (*PlaceCreateParams, error) {
	location, ok := payload["location"].(map[string]any)
	if !ok || location == nil {
		return nil, nil // No location present
	}

	// Extract name (required for places)
	name, ok := location["name"].(string)
	if !ok || name == "" {
		return nil, nil // Skip invalid places
	}

	// Generate ULID for this place
	placeULID, err := ids.NewULID()
	if err != nil {
		return nil, fmt.Errorf("generate place ulid: %w", err)
	}

	params := &PlaceCreateParams{
		ULID: placeULID,
		Name: name,
	}

	// Extract address fields - check for nested PostalAddress object first
	if addrObj, ok := location["address"].(map[string]any); ok {
		if locality, ok := addrObj["addressLocality"].(string); ok {
			params.AddressLocality = locality
		}
		if region, ok := addrObj["addressRegion"].(string); ok {
			params.AddressRegion = region
		}
		if country, ok := addrObj["addressCountry"].(string); ok {
			params.AddressCountry = country
		}
		if street, ok := addrObj["streetAddress"].(string); ok {
			params.StreetAddress = street
		}
		if postal, ok := addrObj["postalCode"].(string); ok {
			params.PostalCode = postal
		}
	} else {
		// Fall back to flat address fields on the location object
		if locality, ok := location["addressLocality"].(string); ok {
			params.AddressLocality = locality
		}
		if region, ok := location["addressRegion"].(string); ok {
			params.AddressRegion = region
		}
		if country, ok := location["addressCountry"].(string); ok {
			params.AddressCountry = country
		}
		if street, ok := location["streetAddress"].(string); ok {
			params.StreetAddress = street
		}
		if postal, ok := location["postalCode"].(string); ok {
			params.PostalCode = postal
		}
	}

	// Extract geo coordinates from nested GeoCoordinates object
	if geoObj, ok := location["geo"].(map[string]any); ok {
		if lat := extractFloat64(geoObj, "latitude"); lat != nil {
			params.Latitude = lat
		}
		if lng := extractFloat64(geoObj, "longitude"); lng != nil {
			params.Longitude = lng
		}
	}

	// Extract flat fields
	if tel, ok := location["telephone"].(string); ok {
		params.Telephone = tel
	}
	if email, ok := location["email"].(string); ok {
		params.Email = email
	}
	if u, ok := location["url"].(string); ok {
		params.URL = u
	}
	if desc, ok := location["description"].(string); ok {
		params.Description = desc
	}

	// Extract federation URI from @id. When @id is present it must be a
	// non-empty string: silently ignoring other types would create a fresh,
	// unattributed place row on every sync.
	if rawID, exists := location["@id"]; exists && rawID != nil {
		id, ok := rawID.(string)
		if !ok || id == "" {
			return nil, fmt.Errorf("%w: location @id must be a non-empty string", ErrInvalidFederationURI)
		}
		params.FederationURI = &id
	}

	return params, nil
}

// extractOrganizationFromPayload extracts organizer information from JSON-LD payload.
// Returns nil if no organizer is present.
func extractOrganizationFromPayload(payload map[string]any) (*OrganizationCreateParams, error) {
	organizer, ok := payload["organizer"].(map[string]any)
	if !ok || organizer == nil {
		return nil, nil // No organizer present
	}

	// Extract name (required for organizations)
	name, ok := organizer["name"].(string)
	if !ok || name == "" {
		return nil, nil // Skip invalid organizers
	}

	// Generate ULID for this organization
	orgULID, err := ids.NewULID()
	if err != nil {
		return nil, fmt.Errorf("generate organization ulid: %w", err)
	}

	params := &OrganizationCreateParams{
		ULID: orgULID,
		Name: name,
	}

	// Extract address fields - check for nested PostalAddress object first
	if addrObj, ok := organizer["address"].(map[string]any); ok {
		if locality, ok := addrObj["addressLocality"].(string); ok {
			params.AddressLocality = locality
		}
		if region, ok := addrObj["addressRegion"].(string); ok {
			params.AddressRegion = region
		}
		if country, ok := addrObj["addressCountry"].(string); ok {
			params.AddressCountry = country
		}
		if street, ok := addrObj["streetAddress"].(string); ok {
			params.StreetAddress = street
		}
		if postal, ok := addrObj["postalCode"].(string); ok {
			params.PostalCode = postal
		}
	} else {
		// Fall back to flat address fields on the organizer object
		if locality, ok := organizer["addressLocality"].(string); ok {
			params.AddressLocality = locality
		}
		if region, ok := organizer["addressRegion"].(string); ok {
			params.AddressRegion = region
		}
		if country, ok := organizer["addressCountry"].(string); ok {
			params.AddressCountry = country
		}
		if street, ok := organizer["streetAddress"].(string); ok {
			params.StreetAddress = street
		}
		if postal, ok := organizer["postalCode"].(string); ok {
			params.PostalCode = postal
		}
	}

	// Extract flat fields
	if desc, ok := organizer["description"].(string); ok {
		params.Description = desc
	}
	if email, ok := organizer["email"].(string); ok {
		params.Email = email
	}
	if tel, ok := organizer["telephone"].(string); ok {
		params.Telephone = tel
	}
	if u, ok := organizer["url"].(string); ok {
		params.URL = u
	}

	// Extract federation URI from @id. When @id is present it must be a
	// non-empty string: silently ignoring other types would create a fresh,
	// unattributed organization row on every sync.
	if rawID, exists := organizer["@id"]; exists && rawID != nil {
		id, ok := rawID.(string)
		if !ok || id == "" {
			return nil, fmt.Errorf("%w: organizer @id must be a non-empty string", ErrInvalidFederationURI)
		}
		params.FederationURI = &id
	}

	return params, nil
}

// computePayloadHash generates a SHA-256 hash of the JSON-LD payload for idempotency checks.
// Uses canonical JSON encoding to ensure deterministic output regardless of map key order.
func computePayloadHash(payload map[string]any) (string, error) {
	// Normalize to canonical form (sorted keys recursively)
	canonical := normalizeToCanonical(payload)

	// Marshal to JSON
	data, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("failed to marshal payload: %w", err)
	}

	// Compute SHA-256 hash
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:]), nil
}

// normalizeToCanonical converts a map[string]any to a canonical form by recursively
// converting all maps to sorted key-value pairs. This ensures deterministic JSON marshaling.
func normalizeToCanonical(v any) any {
	switch val := v.(type) {
	case map[string]any:
		// Convert map to sorted representation
		normalized := make(map[string]any, len(val))
		for k, v := range val {
			normalized[k] = normalizeToCanonical(v)
		}
		return normalized
	case []any:
		// Recursively normalize array elements
		normalized := make([]any, len(val))
		for i, elem := range val {
			normalized[i] = normalizeToCanonical(elem)
		}
		return normalized
	default:
		// Primitives (string, number, bool, nil) are already deterministic
		return val
	}
}

// extractFloat64 extracts a float64 value from a map, handling both float64 and json.Number types.
func extractFloat64(m map[string]any, key string) *float64 {
	val, ok := m[key]
	if !ok {
		return nil
	}
	switch v := val.(type) {
	case float64:
		return &v
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return nil
		}
		return &f
	default:
		return nil
	}
}
