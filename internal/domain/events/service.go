package events

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	paginationpkg "github.com/Togather-Foundation/server/internal/api/pagination"
	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain"
	"github.com/Togather-Foundation/server/internal/domain/ids"
)

type Service struct {
	repo              Repository
	geoBoundaryConfig config.GeographicBoundaryConfig
	eventSearchConfig config.EventSearchConfig
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

// WithEventSearchConfig sets the event proximity defaults and maximum radius.
func (s *Service) WithEventSearchConfig(cfg config.EventSearchConfig) *Service {
	s.eventSearchConfig = cfg.WithDefaults()
	return s
}

// ParseFilters parses event filters using the service's configured radius limits.
func (s *Service) ParseFilters(values url.Values, loc *time.Location) (Filters, Pagination, []string, error) {
	return parseFilters(values, loc, s.eventSearchConfig.WithDefaults())
}

// WithGeographicBoundaryConfig sets the node's configured geographic scope and
// returns the service for chaining. The boundary determines how city/region
// filters are interpreted: a requested city/region within the node's scope
// matches the whole node; one outside matches nothing.
func (s *Service) WithGeographicBoundaryConfig(cfg config.GeographicBoundaryConfig) *Service {
	s.geoBoundaryConfig = cfg.WithDefaults()
	return s
}

func (s *Service) List(ctx context.Context, filters Filters, pagination Pagination) (ListResult, error) {
	if !s.locationWithinNode(filters) {
		if pagination.IncludeTotal {
			var total int64
			return ListResult{Total: &total}, nil
		}
		return ListResult{}, nil
	}
	return s.repo.List(ctx, filters, pagination)
}

// ListPublic is the anonymous/public list path: it restricts results to
// publicly visible lifecycle states (see PubliclyVisible) and otherwise
// delegates to List, preserving the geographic-boundary short-circuit.
// Admin surfaces must keep calling List (unfiltered).
func (s *Service) ListPublic(ctx context.Context, filters Filters, pagination Pagination) (ListResult, error) {
	filters.PublicOnly = true
	return s.List(ctx, filters, pagination)
}

// locationWithinNode reports whether the requested city/region falls within the
// node's configured geographic boundary. City/region are NOT matched against
// address_locality data (frequently null or mis-parsed); instead the node is
// single-scope, so a requested location inside the configured boundary matches
// the whole node and one outside matches nothing. A dimension the node does not
// configure (no localities and/or no regions) is not filtered; with no boundary
// at all, any location request matches.
func (s *Service) locationWithinNode(filters Filters) bool {
	if len(s.geoBoundaryConfig.Regions) == 0 && len(s.geoBoundaryConfig.Localities) == 0 {
		return true
	}
	if filters.City != "" && !s.localityAllowed(filters.City) {
		return false
	}
	if filters.Region != "" && !s.regionAllowed(filters.Region) {
		return false
	}
	return true
}

func (s *Service) localityAllowed(city string) bool {
	if len(s.geoBoundaryConfig.Localities) == 0 {
		return true
	}
	norm := normalizeLocationName(city)
	for _, l := range s.geoBoundaryConfig.Localities {
		if normalizeLocationName(l) == norm {
			return true
		}
	}
	return false
}

func (s *Service) regionAllowed(region string) bool {
	if len(s.geoBoundaryConfig.Regions) == 0 {
		return true
	}
	norm := normalizeLocationName(region)
	for _, r := range s.geoBoundaryConfig.Regions {
		if normalizeLocationName(r) == norm {
			return true
		}
	}
	return false
}

func (s *Service) GetByULID(ctx context.Context, ulid string) (*Event, error) {
	return s.repo.GetByULID(ctx, ulid)
}

// GetPublicByULID is the anonymous/public detail path. It hides
// draft/pending_review events with ErrNotFound (so their existence is not
// leaked). The repository returns deleted events ONLY when
// events.first_published_at IS NOT NULL (the trigger-maintained "was ever
// public" signal) — that prior public visibility is what makes serving the 410
// tombstone safe. Never-public deleted events (including rejected submissions)
// return ErrNotFound. The state check here is defence in depth for repository
// implementations that do not apply the prior-visibility gate.
func (s *Service) GetPublicByULID(ctx context.Context, ulid string) (*Event, error) {
	event, err := s.repo.GetPublicByULID(ctx, ulid)
	if err != nil {
		return nil, err
	}
	if event == nil {
		return nil, ErrNotFound
	}
	if !PubliclyVisible(event.LifecycleState) && event.LifecycleState != "deleted" {
		return nil, ErrNotFound
	}
	return event, nil
}

// GetTombstoneByEventULID returns a tombstone regardless of whether the event
// was ever publicly visible. Admin/internal use only — anonymous handlers MUST
// use GetPublicTombstoneByEventULID (see t_34c3c597).
func (s *Service) GetTombstoneByEventULID(ctx context.Context, eventULID string) (*Tombstone, error) {
	return s.repo.GetTombstoneByEventULID(ctx, eventULID)
}

// GetPublicTombstoneByEventULID is the anonymous tombstone lookup. It returns a
// tombstone only when events.first_published_at IS NOT NULL (the
// trigger-maintained "was ever public" signal); never-public events
// (draft/pending_review, rejected submissions) yield ErrNotFound so callers
// respond 404 instead of leaking a 410 tombstone.
func (s *Service) GetPublicTombstoneByEventULID(ctx context.Context, eventULID string) (*Tombstone, error) {
	return s.repo.GetPublicTombstoneByEventULID(ctx, eventULID)
}

type FilterError struct {
	Field   string
	Message string
}

func (e FilterError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return fmt.Sprintf("invalid %s: %s", e.Field, e.Message)
}

// ParseFilters parses event filters with the default search configuration.
func ParseFilters(values url.Values, loc *time.Location) (Filters, Pagination, []string, error) {
	return parseFilters(values, loc, (config.EventSearchConfig{}).WithDefaults())
}

func parseFilters(values url.Values, loc *time.Location, searchConfig config.EventSearchConfig) (Filters, Pagination, []string, error) {
	if loc == nil {
		loc = time.UTC
	}

	filters := Filters{}
	pagination := Pagination{Limit: 50}
	var warnings []string

	// Resolve snake_case aliases before parsing.
	startDateRaw := domain.ResolveAlias(values, "startDate", "start_date", &warnings)
	endDateRaw := domain.ResolveAlias(values, "endDate", "end_date", &warnings)
	venueIDRaw := domain.ResolveAlias(values, "venueId", "venue_id", &warnings)
	organizerIDRaw := domain.ResolveAlias(values, "organizerId", "organizer_id", &warnings)
	stateRaw := domain.ResolveAlias(values, "state", "lifecycle_state", &warnings)
	domainRaw := domain.ResolveAlias(values, "domain", "event_domain", &warnings)

	startDate, err := parseDate("startDate", startDateRaw, loc)
	if err != nil {
		return filters, pagination, nil, err
	}
	endDate, err := parseDate("endDate", endDateRaw, loc)
	if err != nil {
		return filters, pagination, nil, err
	}
	if startDate != nil && endDate != nil && endDate.Before(*startDate) {
		return filters, pagination, nil, FilterError{Field: "endDate", Message: "must be on or after startDate"}
	}
	// endDate is inclusive of the entire endDate day (events starting any time
	// on that day). Advance to next-day midnight so the SQL bound
	// (start_time < endDate) covers the whole day as a half-open interval,
	// excluding events that start exactly at the following day's midnight.
	if endDate != nil {
		advanced := endDate.AddDate(0, 0, 1)
		endDate = &advanced
	}
	filters.StartDate = startDate
	filters.EndDate = endDate

	// Apply default: if caller provided no date constraint at all, default to startDate=today
	// so that past events are excluded unless explicitly requested.
	if filters.StartDate == nil && filters.EndDate == nil {
		now := time.Now().In(loc)
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		filters.StartDate = &today
	}

	filters.City = strings.TrimSpace(values.Get("city"))
	filters.Region = strings.TrimSpace(values.Get("region"))

	filters.VenueULID = strings.TrimSpace(venueIDRaw)
	if filters.VenueULID != "" {
		if err := ids.ValidateULID(filters.VenueULID); err != nil {
			return filters, pagination, nil, FilterError{Field: "venueId", Message: "invalid ULID"}
		}
	}

	filters.OrganizerULID = strings.TrimSpace(organizerIDRaw)
	if filters.OrganizerULID != "" {
		if err := ids.ValidateULID(filters.OrganizerULID); err != nil {
			return filters, pagination, nil, FilterError{Field: "organizerId", Message: "invalid ULID"}
		}
	}

	filters.LifecycleState = parseLifecycleStateFromString(stateRaw)
	if filters.LifecycleState == "" {
		if err := parseLifecycleStateErrFromString(stateRaw); err != nil {
			return filters, pagination, nil, err
		}
	}

	q := domain.ResolveAlias(values, "q", "search", &warnings)
	filters.Query = strings.TrimSpace(q)

	filters.Domain = parseDomainFromString(domainRaw)
	if filters.Domain == "" {
		if err := parseDomainErrFromString(domainRaw); err != nil {
			return filters, pagination, nil, err
		}
	}

	filters.Latitude, filters.Longitude, filters.RadiusKm, err = parseProximityFilters(values, searchConfig)
	if err != nil {
		return filters, pagination, nil, err
	}

	filters.Keywords = parseKeywords(values.Get("keywords"))

	limit, err := parseLimit(values)
	if err != nil {
		return filters, pagination, nil, err
	}
	pagination.Limit = limit

	after := strings.TrimSpace(domain.ResolveAlias(values, "after", "cursor", &warnings))
	if after != "" {
		// Validate cursor format by attempting to decode it
		_, err := paginationpkg.DecodeEventCursor(after)
		if err != nil {
			return filters, pagination, nil, FilterError{Field: "after", Message: "must be a valid cursor"}
		}
	}
	pagination.After = after

	appendUnknownParamWarnings(values, &warnings)

	return filters, pagination, warnings, nil
}

// knownFilterParams is the complete set of query parameters the events list
// endpoint accepts, including snake_case aliases. Any other parameter is
// silently ignored by the API; surface that so clients don't trust results
// that were never filtered by their intended param (e.g. a guessed geo param).
var knownFilterParams = map[string]bool{
	"startDate": true, "start_date": true,
	"endDate": true, "end_date": true,
	"venueId": true, "venue_id": true,
	"organizerId": true, "organizer_id": true,
	"state": true, "lifecycle_state": true,
	"domain": true, "event_domain": true,
	"city": true, "region": true,
	"near_lat": true, "near_lon": true, "radius": true,
	"q": true, "search": true,
	"keywords": true, "limit": true, "after": true, "cursor": true,
	// "context" is a pure serialization hint (list @context emission mode) consumed
	// by the HTTP handler, not a filter. It is allowlisted here so clients don't
	// get a spurious "unrecognised parameter" warning.
	"context": true,
}

// appendUnknownParamWarnings adds a warning for every query parameter that is
// not recognised by the events list endpoint. Recognised parameters are still
// processed as before; this only surfaces typos and unsupported params (like
// lat/lng) instead of silently dropping them.
func appendUnknownParamWarnings(values url.Values, warnings *[]string) {
	for key := range values {
		if knownFilterParams[key] {
			continue
		}
		*warnings = append(*warnings,
			fmt.Sprintf("Unrecognised query parameter %q — it was ignored. See /api/v1/openapi.json for supported parameters.", key))
	}
}

func parseProximityFilters(values url.Values, cfg config.EventSearchConfig) (*float64, *float64, *float64, error) {
	hasLat, hasLon, hasRadius := values.Has("near_lat"), values.Has("near_lon"), values.Has("radius")
	if !hasLat && !hasLon && !hasRadius {
		return nil, nil, nil, nil
	}
	if !hasLat || !hasLon {
		return nil, nil, nil, FilterError{Field: "near_lat/near_lon", Message: "both coordinates are required for proximity search"}
	}
	parseCoordinate := func(field string, minimum, maximum float64) (float64, error) {
		value, err := strconv.ParseFloat(strings.TrimSpace(values.Get(field)), 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < minimum || value > maximum {
			return 0, FilterError{Field: field, Message: fmt.Sprintf("must be a finite number between %g and %g", minimum, maximum)}
		}
		return value, nil
	}
	latitude, err := parseCoordinate("near_lat", -90, 90)
	if err != nil {
		return nil, nil, nil, err
	}
	longitude, err := parseCoordinate("near_lon", -180, 180)
	if err != nil {
		return nil, nil, nil, err
	}
	radius := cfg.DefaultRadiusKM
	if hasRadius {
		radius, err = strconv.ParseFloat(strings.TrimSpace(values.Get("radius")), 64)
		if err != nil || math.IsNaN(radius) || math.IsInf(radius, 0) || radius <= 0 || radius > cfg.MaxRadiusKM {
			return nil, nil, nil, FilterError{Field: "radius", Message: fmt.Sprintf("must be a finite positive number no greater than %g km", cfg.MaxRadiusKM)}
		}
	}
	return &latitude, &longitude, &radius, nil
}

func parseDate(field string, value string, loc *time.Location) (*time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	// Parse as a calendar date in the server's configured timezone so that
	// explicit date params (e.g. startDate=2026-01-01) are consistent with the
	// default startDate=today, both of which resolve to midnight in loc.
	parsed, err := time.ParseInLocation("2006-01-02", value, loc)
	if err != nil {
		return nil, FilterError{Field: field, Message: "must be ISO8601 date"}
	}
	return &parsed, nil
}

func parseKeywords(value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	keywords := make([]string, 0, len(parts))
	for _, part := range parts {
		item := strings.TrimSpace(part)
		if item != "" {
			keywords = append(keywords, item)
		}
	}
	return keywords
}

func parseLifecycleStateFromString(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	if isAllowedLifecycleState(value) {
		return value
	}
	return ""
}

func parseLifecycleStateErrFromString(raw string) error {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil
	}
	if !isAllowedLifecycleState(strings.ToLower(value)) {
		return FilterError{Field: "state", Message: "unsupported lifecycle state"}
	}
	return nil
}

func parseDomainFromString(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	if isAllowedDomain(value) {
		return value
	}
	return ""
}

func parseDomainErrFromString(raw string) error {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil
	}
	if !isAllowedDomain(strings.ToLower(value)) {
		return FilterError{Field: "domain", Message: "unsupported event domain"}
	}
	return nil
}

func parseLimit(values url.Values) (int, error) {
	limit := 50
	rawLimit := strings.TrimSpace(values.Get("limit"))
	if rawLimit == "" {
		return limit, nil
	}
	parsed, err := strconv.Atoi(rawLimit)
	if err != nil {
		return 0, FilterError{Field: "limit", Message: "must be a number"}
	}
	if parsed < 1 || parsed > 200 {
		return 0, FilterError{Field: "limit", Message: "must be between 1 and 200"}
	}
	return parsed, nil
}

// isAllowedLifecycleState validates the `state` query parameter. This is a
// separate concern from visibility: it lists the values a caller may filter by.
// Public visibility is governed by PublicStates in visibility.go.
func isAllowedLifecycleState(value string) bool {
	switch value {
	case "draft", "published", "postponed", "rescheduled", "sold_out", "cancelled", "completed":
		return true
	default:
		return false
	}
}

func isAllowedDomain(value string) bool {
	switch value {
	case "arts", "music", "culture", "sports", "community", "education", "general":
		return true
	default:
		return false
	}
}
