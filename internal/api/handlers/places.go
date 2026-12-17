package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Togather-Foundation/server/internal/api/problem"
	"github.com/Togather-Foundation/server/internal/domain/ids"
	"github.com/Togather-Foundation/server/internal/domain/places"
	domainScraper "github.com/Togather-Foundation/server/internal/domain/scraper"
	"github.com/Togather-Foundation/server/internal/geocoding"
	"github.com/Togather-Foundation/server/internal/jsonld/schema"
)

// PlacesGeocodingService defines the minimal interface needed for place geocoding.
// This follows the idiomatic Go principle: consumers define interfaces.
type PlacesGeocodingService interface {
	Geocode(ctx context.Context, query string, countryCodes string) (*geocoding.GeocodeResult, error)
}

type PlacesHandler struct {
	Service          *places.Service
	GeocodingService PlacesGeocodingService
	scraperRepo      domainScraper.Repository // optional; nil = omit sel:scraperSource
	Env              string
	BaseURL          string
	Loc              *time.Location // configured timezone (reserved for future use)
}

func NewPlacesHandler(service *places.Service, env string, baseURL string) *PlacesHandler {
	return &PlacesHandler{Service: service, Env: env, BaseURL: baseURL}
}

// WithGeocodingService adds geocoding capability to the handler (optional dependency).
func (h *PlacesHandler) WithGeocodingService(service PlacesGeocodingService) *PlacesHandler {
	h.GeocodingService = service
	return h
}

// WithScraperSourceRepo adds scraper source linkage to the handler (optional).
// When set, the Get handler includes linked scraper sources as sel:scraperSource.
func (h *PlacesHandler) WithScraperSourceRepo(repo domainScraper.Repository) *PlacesHandler {
	h.scraperRepo = repo
	return h
}

func (h *PlacesHandler) List(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", nil, h.Env)
		return
	}

	query := r.URL.Query()
	includeTotal, err := parseCollectionTotal(query)
	if err != nil {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid request", err, h.Env)
		return
	}

	filters, pagination, warnings, err := places.ParseFilters(query, h.Loc)
	if err != nil {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid request", err, h.Env)
		return
	}
	pagination.IncludeTotal = includeTotal

	// If near_place is provided, geocode it to coordinates
	var geocodingMeta map[string]interface{}
	if filters.NearPlace != nil {
		if h.GeocodingService == nil {
			problem.Write(w, r, http.StatusServiceUnavailable,
				"https://sel.events/problems/service-unavailable",
				"Geocoding service unavailable",
				errors.New("geocoding service not configured"),
				h.Env)
			return
		}

		// Get country codes from query param (optional, defaults to service's configured default)
		countryCodes := strings.TrimSpace(r.URL.Query().Get("countrycodes"))

		geocodeResult, err := h.GeocodingService.Geocode(r.Context(), *filters.NearPlace, countryCodes)
		if err != nil {
			// Return 422 with helpful error suggesting near_lat/near_lon
			detail := "Could not geocode the place name. Try using near_lat and near_lon with explicit coordinates instead."
			if errors.Is(err, geocoding.ErrNoResults) {
				detail = "No results found for the place name. Try a different query or use near_lat and near_lon with explicit coordinates."
			}
			problem.Write(w, r, http.StatusUnprocessableEntity,
				"https://sel.events/problems/geocoding-failed",
				"Geocoding failed",
				err,
				h.Env,
				problem.WithDetail(detail))
			return
		}

		// Set the geocoded coordinates on filters
		filters.Latitude = &geocodeResult.Latitude
		filters.Longitude = &geocodeResult.Longitude

		// Apply default radius if not explicitly provided
		if filters.RadiusKm == nil {
			defaultRadius := 10.0
			filters.RadiusKm = &defaultRadius
		}

		// Build geocoding metadata for response
		geocodingMeta = map[string]interface{}{
			"query":              *filters.NearPlace,
			"resolved_latitude":  geocodeResult.Latitude,
			"resolved_longitude": geocodeResult.Longitude,
			"display_name":       geocodeResult.DisplayName,
			"source":             geocodeResult.Source,
		}
	}

	result, err := h.Service.List(r.Context(), filters, pagination)
	if err != nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", err, h.Env)
		return
	}

	contextValue := loadDefaultContext()
	items := make([]*schema.Place, 0, len(result.Places))
	for _, place := range result.Places {
		item := schema.NewPlace(place.Name)
		item.Context = contextValue
		item.ID = schema.BuildPlaceURI(h.BaseURL, place.ULID)
		item.Address = schema.NewPostalAddress(place.StreetAddress, place.City, place.Region, place.PostalCode, place.Country)
		if place.Latitude != nil && place.Longitude != nil {
			item.Geo = schema.NewGeoCoordinates(*place.Latitude, *place.Longitude)
		}
		if place.DistanceKm != nil {
			item.DistanceKm = place.DistanceKm
		}
		items = append(items, item)
	}

	// Build response with optional geocoding metadata
	response := map[string]interface{}{
		"items":       items,
		"next_cursor": result.NextCursor,
	}
	if result.Total != nil {
		response["total"] = *result.Total
	}
	if geocodingMeta != nil {
		response["geocoding"] = geocodingMeta
	}
	// Warnings are injected into the raw map rather than via the typed listResponse
	// struct (used by events.go and organizations.go) because this handler includes
	// an extra "geocoding" metadata field that doesn't fit listResponse. The raw map
	// is intentional, not an oversight.
	if len(warnings) > 0 {
		response["warnings"] = warnings
	}

	writeJSON(w, http.StatusOK, response, contentTypeFromRequest(r))
}

func (h *PlacesHandler) Get(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", nil, h.Env)
		return
	}

	ulidValue, ok := ValidateAndExtractULID(w, r, "id", h.Env)
	if !ok {
		return
	}

	item, err := h.Service.GetByULID(r.Context(), ulidValue)
	if err != nil {
		if errors.Is(err, places.ErrNotFound) {
			// Check if there's a tombstone for this place
			tombstone, tombErr := h.Service.GetTombstoneByULID(r.Context(), ulidValue)
			if tombErr == nil && tombstone != nil {
				WriteTombstoneResponse(w, r, tombstone.Payload, tombstone.DeletedAt, "Place")
				return
			}
			problem.Write(w, r, http.StatusNotFound, "https://sel.events/problems/not-found", "Not found", err, h.Env)
			return
		}
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", err, h.Env)
		return
	}

	if strings.EqualFold(item.Lifecycle, "deleted") {
		tombstone, tombErr := h.Service.GetTombstoneByULID(r.Context(), ulidValue)
		if tombErr == nil && tombstone != nil {
			WriteTombstoneResponse(w, r, tombstone.Payload, tombstone.DeletedAt, "Place")
			return
		}

		payload := map[string]any{
			"@context":      loadDefaultContext(),
			"@type":         "Place",
			"sel:tombstone": true,
			"sel:deletedAt": time.Now().Format(time.RFC3339),
		}
		if uri, err := ids.BuildCanonicalURI(h.BaseURL, "places", ulidValue); err == nil {
			payload["@id"] = uri
		}
		writeJSON(w, http.StatusGone, payload, contentTypeFromRequest(r))
		return
	}

	place := schema.NewPlace(item.Name)
	place.Context = loadDefaultContext()
	place.ID = schema.BuildPlaceURI(h.BaseURL, item.ULID)
	place.Description = item.Description
	place.Address = schema.NewPostalAddress(item.StreetAddress, item.City, item.Region, item.PostalCode, item.Country)
	if item.Latitude != nil && item.Longitude != nil {
		place.Geo = schema.NewGeoCoordinates(*item.Latitude, *item.Longitude)
	}
	place.Telephone = item.Telephone
	place.Email = item.Email
	place.URL = item.URL
	if item.MaximumAttendeeCapacity != nil {
		place.MaximumAttendeeCapacity = *item.MaximumAttendeeCapacity
	}

	// Attach linked scraper sources (best-effort; omit on error).
	if h.scraperRepo != nil {
		if sources, srcErr := h.scraperRepo.ListByPlace(r.Context(), item.ULID); srcErr == nil && len(sources) > 0 {
			place.ScraperSources = make([]schema.ScraperSourceSummary, 0, len(sources))
			for _, src := range sources {
				place.ScraperSources = append(place.ScraperSources, schema.ScraperSourceSummary{
					Name:  src.Name,
					URL:   src.URL,
					Tier:  src.Tier,
					Notes: src.Notes,
				})
			}
		}
	}

	writeJSON(w, http.StatusOK, place, contentTypeFromRequest(r))
}
