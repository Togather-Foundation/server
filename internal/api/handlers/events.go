package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Togather-Foundation/server/internal/api/middleware"
	"github.com/Togather-Foundation/server/internal/api/problem"
	"github.com/Togather-Foundation/server/internal/api/render"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/ids"
	"github.com/Togather-Foundation/server/internal/domain/organizations"
	"github.com/Togather-Foundation/server/internal/domain/places"
	"github.com/Togather-Foundation/server/internal/domain/provenance"
	"github.com/Togather-Foundation/server/internal/jobs"
	"github.com/Togather-Foundation/server/internal/jsonld/schema"
	"github.com/Togather-Foundation/server/internal/storage/postgres"
	"github.com/Togather-Foundation/server/internal/timeutil"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/rs/zerolog"
)

// EventPlaceResolver looks up a place by ULID for embedding in event responses.
type EventPlaceResolver interface {
	GetByULID(ctx context.Context, ulid string) (*places.Place, error)
}

// EventOrgResolver looks up an organization by ULID for embedding in event responses.
type EventOrgResolver interface {
	GetByULID(ctx context.Context, ulid string) (*organizations.Organization, error)
}

type EventsHandler struct {
	Service           *events.Service
	Ingest            *events.IngestService
	ProvenanceService *provenance.Service
	PlaceResolver     EventPlaceResolver
	OrgResolver       EventOrgResolver
	RiverClient       *river.Client[pgx.Tx]
	Queries           *postgres.Queries
	Env               string
	BaseURL           string
	Loc               *time.Location // configured timezone for default date filtering
	Logger            zerolog.Logger
}

func NewEventsHandler(service *events.Service, ingest *events.IngestService, provenanceService *provenance.Service, riverClient *river.Client[pgx.Tx], queries *postgres.Queries, env string, baseURL string, logger zerolog.Logger) *EventsHandler {
	return &EventsHandler{
		Service:           service,
		Ingest:            ingest,
		ProvenanceService: provenanceService,
		RiverClient:       riverClient,
		Queries:           queries,
		Env:               env,
		BaseURL:           baseURL,
		Logger:            logger,
	}
}

// WithPlaceResolver adds place resolution for embedding location in event responses.
func (h *EventsHandler) WithPlaceResolver(resolver EventPlaceResolver) *EventsHandler {
	h.PlaceResolver = resolver
	return h
}

// WithOrgResolver adds organization resolution for embedding organizer in event responses.
func (h *EventsHandler) WithOrgResolver(resolver EventOrgResolver) *EventsHandler {
	h.OrgResolver = resolver
	return h
}

type listResponse struct {
	Context    any      `json:"@context,omitempty"` // Document-level JSON-LD context (context=document mode)
	Items      any      `json:"items"`              // Accepts any slice type for JSON encoding
	NextCursor string   `json:"next_cursor"`
	Total      *int64   `json:"total,omitempty"`    // Optional: total count for filtered results
	Warnings   []string `json:"warnings,omitempty"` // Alias warnings from query param parsing
	TimeZone   string   `json:"timeZone,omitempty"` // Node IANA zone once per result set
}

// listContextMode controls where the JSON-LD @context is emitted in list responses.
type listContextMode int

const (
	// contextPerItem is the default: each item carries its own @context so that
	// consumers can slice items out of the array and still interpret them.
	contextPerItem listContextMode = iota
	// contextDocument emits a single document-level @context scoping all items,
	// shrinking collection responses for clients (e.g. MCP tools) with fixed
	// output budgets. Enabled via ?context=document.
	contextDocument
)

// parseListContextMode reads the ?context=document|item query parameter.
// Missing or unrecognized values fall back to the default per-item mode so
// existing clients see no change.
func parseListContextMode(r *http.Request) listContextMode {
	if r == nil {
		return contextPerItem
	}
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("context")), "document") {
		return contextDocument
	}
	return contextPerItem
}

func icsAlternateLink(baseURL, path string) string {
	if baseURL != "" {
		return "<" + baseURL + path + ">; rel=\"alternate\"; type=\"text/calendar\""
	}
	return "<" + path + ">; rel=\"alternate\"; type=\"text/calendar\""
}

func (h *EventsHandler) List(w http.ResponseWriter, r *http.Request) {
	h.list(w, r, false)
}

// ListPage serves the public event directory.
func (h *EventsHandler) ListPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Accept")
	accept := r.Header.Get("Accept")
	h.list(w, r, strings.Contains(accept, "text/html") ||
		(!strings.Contains(accept, "application/ld+json") && !strings.Contains(accept, "application/json")))
}

func (h *EventsHandler) list(w http.ResponseWriter, r *http.Request, asHTML bool) {
	if h == nil || h.Service == nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", nil, h.Env)
		return
	}

	query := r.URL.Query()
	var includeTotal bool
	if !asHTML {
		var err error
		includeTotal, err = parseCollectionTotal(query)
		if err != nil {
			problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid request", err, h.Env)
			return
		}
	}

	filters, pagination, warnings, err := h.Service.ParseFilters(query, h.Loc)
	if err != nil {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid request", err, h.Env)
		return
	}
	pagination.IncludeTotal = includeTotal

	result, err := h.Service.ListPublic(r.Context(), filters, pagination)
	if err != nil {
		writeEventListError(w, r, err, h.Env)
		return
	}

	contextValue := loadDefaultContext()
	contextMode := parseListContextMode(r)
	items := make([]*schema.EventSummary, 0, len(result.Events))
	for _, event := range result.Events {
		item := schema.NewEventSummary(event.Name)
		if contextMode == contextPerItem {
			item.Context = contextValue
		}
		item.ID = schema.BuildEventURI(h.BaseURL, event.ULID)
		item.Description = event.Description
		item.Synthetic = event.Synthetic
		item.URL = event.PublicURL
		item.Keywords = event.Keywords
		item.EventLicensing = schema.EventLicensingFromEvent(&event)
		item.EventVenueDisclosure = schema.EventVenueDisclosureFromEvent(&event)
		item.EventAttendanceMode = event.AttendanceMode
		item.VirtualLocationDisclosure = event.VirtualLocationDisclosure

		// Add startDate (required per Interop Profile §3.1)
		if len(event.Occurrences) > 0 {
			occ := event.Occurrences[0]
			if item.VenueDisclosure != "" || item.VirtualLocationDisclosure != "" {
				item.Offers = schema.OffersFromOccurrence(occ)
			}
			if occ.IsAllDay {
				item.StartDate = timeutil.DateIn(occ.StartTime, timeutil.OccLoc(occ.Timezone, h.Loc))
				item.EndDate = timeutil.DateInPtr(occ.EndTime, timeutil.OccLoc(occ.Timezone, h.Loc))
				item.AllDay = true
			} else {
				item.StartDate = timeutil.RFC3339In(occ.StartTime, h.Loc)
				if occ.EndTime != nil {
					item.EndDate = timeutil.RFC3339InPtr(occ.EndTime, h.Loc)
				}
			}
		}

		// Populate eventSchedule from canonical recurrence data
		item.EventSchedule = schema.ScheduleFromRecurrence(event.Recurrence, h.Logger)
		if item.EventSchedule != nil && event.Recurrence != nil {
			// Resolve the series zone from the recurrence TZID when present so
			// all-day recurring series dates render in their own zone rather
			// than the node zone (which can shift the civil date).
			seriesLoc := h.Loc
			if event.Recurrence.TZID != "" {
				if l, err := time.LoadLocation(event.Recurrence.TZID); err == nil {
					seriesLoc = l
				}
			}
			if event.Recurrence.SeriesStart != nil {
				item.EventSchedule.StartDate = timeutil.DateIn(*event.Recurrence.SeriesStart, seriesLoc)
			} else if len(event.Occurrences) > 0 {
				item.EventSchedule.StartDate = timeutil.DateIn(event.Occurrences[0].StartTime, timeutil.OccLoc(event.Occurrences[0].Timezone, seriesLoc))
			}
			if event.Recurrence.SeriesEnd != nil {
				item.EventSchedule.EndDate = timeutil.DateIn(*event.Recurrence.SeriesEnd, seriesLoc)
			}
		}

		// Add location (required per Interop Profile §3.1)
		// Resolve to embedded Place object when possible
		item.Location = h.resolveEventLocation(r.Context(), h.BaseURL, &event, h.PlaceResolver)

		items = append(items, item)
	}

	w.Header().Set("Link", icsAlternateLink(h.BaseURL, "/api/v1/events.ics"))
	if asHTML {
		query := r.URL.Query()
		nextPage := ""
		if result.NextCursor != "" {
			query.Del("cursor")
			query.Set("after", result.NextCursor)
			nextPage = "?" + query.Encode()
		}
		page, err := render.RenderEventListHTML(items, nextPage)
		if err != nil {
			problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", err, h.Env)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
		return
	}
	resp := listResponse{Items: items, NextCursor: result.NextCursor, Total: result.Total, Warnings: warnings}
	if h.Loc != nil {
		resp.TimeZone = h.Loc.String()
	}
	if contextMode == contextDocument {
		resp.Context = contextValue
	}
	writeJSON(w, http.StatusOK, resp, contentTypeFromRequest(r))
}

func writeEventListError(w http.ResponseWriter, r *http.Request, err error, env string) {
	if errors.Is(err, events.ErrSearchTimeout) {
		problem.Write(w, r, http.StatusServiceUnavailable, "https://sel.events/problems/event-search-timeout",
			"Event search timed out", err, env, problem.WithDetail("Try a more specific search or a smaller date range."))
		return
	}
	problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", err, env)
}

func (h *EventsHandler) Create(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Ingest == nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", nil, h.Env)
		return
	}

	var input events.EventInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid request", err, h.Env)
		return
	}

	var (
		result *events.IngestResult
		err    error
	)

	// Build ingest options: if the API key has an associated source, propagate it
	// so the event is linked to that source even when the payload has no source.url.
	var ingestOpts []events.IngestOption
	if apiKey := middleware.AgentKey(r); apiKey != nil && apiKey.SourceID != "" {
		ingestOpts = append(ingestOpts, events.WithSourceID(apiKey.SourceID))
	}

	if key := idempotencyKey(r); key != "" {
		result, err = h.Ingest.IngestWithIdempotency(r.Context(), input, key, ingestOpts...)
	} else {
		result, err = h.Ingest.Ingest(r.Context(), input, ingestOpts...)
	}
	if err != nil {
		if errors.Is(err, events.ErrRetryable) {
			w.Header().Set("Retry-After", "1")
			problem.Write(w, r, http.StatusServiceUnavailable, "https://sel.events/problems/server-error", "Transient contention — retry the request", err, h.Env)
			return
		}
		if errors.Is(err, events.ErrConflict) {
			problem.Write(w, r, http.StatusConflict, "https://sel.events/problems/conflict", "Conflict", err, h.Env)
			return
		}

		// Check if event was previously rejected
		var rejErr events.ErrPreviouslyRejected
		if errors.As(err, &rejErr) {
			problem.Write(w, r, http.StatusBadRequest,
				"https://sel.events/problems/previously-rejected",
				"Previously Rejected",
				fmt.Errorf("this event was reviewed on %s and rejected: %s",
					rejErr.ReviewedAt.Format(time.RFC3339), rejErr.Reason),
				h.Env)
			return
		}

		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid request", err, h.Env)
		return
	}

	// Determine HTTP status code
	status := http.StatusCreated
	if result != nil && result.IsDuplicate {
		status = http.StatusConflict
	} else if result != nil && result.NeedsReview {
		// Event queued for admin review - return 202 Accepted
		status = http.StatusAccepted
	}

	// Enqueue geocoding only for a physical place. Virtual events have no venue
	// to enrich and must not leave retrying jobs after fixture cleanup.
	// Insert job synchronously - it's just a DB insert and should be fast.
	// This ensures we know immediately if job insertion fails and prevents losing jobs on shutdown.
	if result != nil && result.Event != nil && result.PlaceULID != "" && h.RiverClient != nil {
		var args river.JobArgs = jobs.GeocodeEventArgs{EventID: result.Event.ULID}
		if result.IsDuplicate {
			args = jobs.GeocodePlaceArgs{PlaceID: result.PlaceULID}
		}
		_, err := h.RiverClient.Insert(r.Context(), args, &river.InsertOpts{
			Queue:       "geocoding",
			MaxAttempts: jobs.GeocodingMaxAttempts,
		})
		if err != nil {
			// Log error but don't fail event creation - geocoding is not critical for event acceptance
			h.Logger.Warn().Err(err).Str("event_ulid", result.Event.ULID).Msg("failed to enqueue geocoding job")
		}
	}

	// Enqueue reconciliation jobs for places and organizations (srv-titkr)
	// This matches places/orgs against Artsdata's knowledge graph to establish sameAs links.
	// Like geocoding, reconciliation is non-critical — log failures but don't block event creation.
	if result != nil && result.Event != nil && h.RiverClient != nil {
		if result.PlaceULID != "" {
			_, err := h.RiverClient.Insert(r.Context(), jobs.ReconciliationArgs{
				EntityType: "place",
				EntityID:   result.PlaceULID,
			}, &river.InsertOpts{
				Queue:       "reconciliation",
				MaxAttempts: jobs.ReconciliationMaxAttempts,
			})
			if err != nil {
				h.Logger.Warn().Err(err).Str("place_ulid", result.PlaceULID).Msg("failed to enqueue place reconciliation job")
			}
		}
		if !result.IsDuplicate && result.OrganizerULID != "" {
			_, err := h.RiverClient.Insert(r.Context(), jobs.ReconciliationArgs{
				EntityType: "organization",
				EntityID:   result.OrganizerULID,
			}, &river.InsertOpts{
				Queue:       "reconciliation",
				MaxAttempts: jobs.ReconciliationMaxAttempts,
			})
			if err != nil {
				h.Logger.Warn().Err(err).Str("org_ulid", result.OrganizerULID).Msg("failed to enqueue org reconciliation job")
			}
		}
	}

	event := schema.NewEvent(input.Name)
	event.Context = loadDefaultContext()
	event.ID = eventURI(h.BaseURL, result)
	if result != nil && result.Event != nil {
		event.Synthetic = result.Event.Synthetic
		event.EventLicensing = schema.EventLicensingFromEvent(result.Event)
		event.EventAttendanceMode = result.Event.AttendanceMode
		event.EventVenueDisclosure = schema.EventVenueDisclosureFromEvent(result.Event)
		event.VirtualLocationDisclosure = result.Event.VirtualLocationDisclosure
		if event.VenueDisclosure != "" || event.VirtualLocationDisclosure != "" {
			if len(result.Event.Occurrences) > 0 {
				event.Offers = schema.OffersFromOccurrence(result.Event.Occurrences[0])
			} else if input.Offers != nil {
				event.Offers = schema.OffersFromOccurrence(events.Occurrence{TicketURL: strings.TrimSpace(input.Offers.URL)})
			}
		}
	}
	if event.VirtualLocationDisclosure == "" {
		event.Location = createEventLocation(input)
	}

	// Include lifecycle_state and warnings for events needing review
	if result != nil && result.NeedsReview {
		type createEventResponse struct {
			schema.Event
			LifecycleState string           `json:"lifecycle_state,omitempty"`
			Warnings       []map[string]any `json:"warnings,omitempty"`
		}
		resp := createEventResponse{
			Event:          *event,
			LifecycleState: "pending_review",
		}
		if result.IsDuplicate && result.Event != nil {
			resp.LifecycleState = result.Event.LifecycleState
		}
		if len(result.Warnings) > 0 {
			warnings := make([]map[string]any, len(result.Warnings))
			for i, w := range result.Warnings {
				warnings[i] = map[string]any{
					"field":   w.Field,
					"code":    w.Code,
					"message": w.Message,
				}
			}
			resp.Warnings = warnings
		}
		writeJSON(w, status, resp, contentTypeFromRequest(r))
		return
	}

	writeJSON(w, status, event, contentTypeFromRequest(r))
}

func (h *EventsHandler) Get(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", nil, h.Env)
		return
	}

	ulidValue, ok := ValidateAndExtractULID(w, r, "id", h.Env)
	if !ok {
		return
	}

	item, err := h.Service.GetPublicByULID(r.Context(), ulidValue)
	if err != nil {
		if errors.Is(err, events.ErrNotFound) {
			// Check if there's a tombstone for this event
			tombstone, tombErr := h.Service.GetPublicTombstoneByEventULID(r.Context(), ulidValue)
			if tombErr == nil && tombstone != nil {
				WriteTombstoneResponse(w, r, tombstone.Payload, tombstone.DeletedAt, "Event")
				return
			}
			// No public tombstone found, return 404
			problem.Write(w, r, http.StatusNotFound, "https://sel.events/problems/not-found", "Not found", err, h.Env)
			return
		}
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", err, h.Env)
		return
	}

	if strings.EqualFold(item.LifecycleState, "deleted") {
		tombstone, tombErr := h.Service.GetPublicTombstoneByEventULID(r.Context(), ulidValue)
		if tombErr == nil && tombstone != nil {
			WriteTombstoneResponse(w, r, tombstone.Payload, tombstone.DeletedAt, "Event")
			return
		}

		payload := map[string]any{
			"@context":      loadDefaultContext(),
			"@type":         "Event",
			"sel:tombstone": true,
			"sel:deletedAt": time.Now().Format(time.RFC3339),
		}
		if uri, err := ids.BuildCanonicalURI(h.BaseURL, "events", ulidValue); err == nil {
			payload["@id"] = uri
		}
		writeJSON(w, http.StatusGone, payload, contentTypeFromRequest(r))
		return
	}

	// eventDetailResponse wraps schema.Event with provenance fields that don't
	// belong in the schema.org type.
	type eventDetailResponse struct {
		schema.Event
		Sources    any `json:"sources,omitempty"`
		Provenance any `json:"_provenance,omitempty"`
	}

	contextValue := loadDefaultContext()
	event := schema.NewEvent(item.Name)
	event.Context = contextValue
	event.ID = schema.BuildEventURI(h.BaseURL, item.ULID)
	event.Description = item.Description
	event.Image = item.ImageURL
	event.Synthetic = item.Synthetic
	event.URL = item.PublicURL
	event.Keywords = item.Keywords
	event.InLanguage = item.InLanguage
	event.IsAccessibleForFree = item.IsAccessibleForFree
	event.EventStatus = item.EventStatus
	event.EventAttendanceMode = item.AttendanceMode
	event.EventVenueDisclosure = schema.EventVenueDisclosureFromEvent(item)
	event.VirtualLocationDisclosure = item.VirtualLocationDisclosure

	// Add startDate/endDate/doorTime from first occurrence (required per Interop Profile §3.1)
	if len(item.Occurrences) > 0 {
		occ := item.Occurrences[0]
		if occ.IsAllDay {
			event.StartDate = timeutil.DateIn(occ.StartTime, timeutil.OccLoc(occ.Timezone, h.Loc))
			event.EndDate = timeutil.DateInPtr(occ.EndTime, timeutil.OccLoc(occ.Timezone, h.Loc))
			event.AllDay = true
		} else {
			event.StartDate = timeutil.RFC3339In(occ.StartTime, h.Loc)
			if occ.EndTime != nil {
				event.EndDate = timeutil.RFC3339InPtr(occ.EndTime, h.Loc)
			}
		}
		if occ.DoorTime != nil {
			event.DoorTime = timeutil.RFC3339InPtr(occ.DoorTime, h.Loc)
		}
		event.Offers = schema.OffersFromOccurrence(occ)
	}
	if h.Loc != nil {
		event.TimeZone = h.Loc.String()
	}

	// Populate subEvent array for all occurrences so the admin UI can display
	// and edit each one (Core Profile §2.2.3 — EventSeries serialisation).
	// Populated even for single-occurrence events so the admin detail page has
	// a consistent source of truth (it reads subEvent, not startDate).
	if len(item.Occurrences) > 0 {
		subEvents := make([]schema.EventSummary, 0, len(item.Occurrences))
		for _, occ := range item.Occurrences {
			// Resolve each occurrence's own zone and render every time field in
			// it, then label the subEvent with that same zone. This keeps the
			// `timezone` label truthful: the numeric offset in startDate (and
			// endDate/doorTime) always matches the label, even for a mixed-zone
			// occurrence whose stored per-occurrence zone differs from the node
			// zone. On a single-zone node this is a rendering no-op.
			//
			// OccLoc silently falls back to the node zone when the stored zone is
			// empty or unloadable. When a non-empty zone failed to load, emit a
			// debug log so operators can spot corrupt zone data — the label below
			// deliberately renders the fallback zone rather than the bad string.
			if tz := strings.TrimSpace(occ.Timezone); tz != "" {
				if _, err := time.LoadLocation(tz); err != nil {
					h.Logger.Debug().
						Str("event_ulid", item.ULID).
						Str("occurrence_id", occ.ID).
						Str("timezone", tz).
						Err(err).
						Msg("occurrence timezone unloadable; rendering subEvent in fallback zone")
				}
			}
			loc := timeutil.OccLoc(occ.Timezone, h.Loc)
			sub := schema.EventSummary{
				Synthetic: item.Synthetic,
				Type:      "Event",
				Name:      item.Name,
			}
			if loc != nil {
				sub.Timezone = loc.String()
			}
			if occ.IsAllDay {
				sub.StartDate = timeutil.DateIn(occ.StartTime, loc)
				sub.EndDate = timeutil.DateInPtr(occ.EndTime, loc)
				sub.AllDay = true
			} else {
				sub.StartDate = timeutil.RFC3339In(occ.StartTime, loc)
				if occ.EndTime != nil {
					sub.EndDate = timeutil.RFC3339InPtr(occ.EndTime, loc)
				}
			}
			// Populate @id so the admin UI can extract the occurrence UUID for
			// PUT/DELETE /api/v1/admin/events/{id}/occurrences/{occurrenceId}.
			if occ.ID != "" {
				sub.ID = h.BaseURL + "/api/v1/admin/events/" + item.ULID + "/occurrences/" + occ.ID
			}
			if occ.DoorTime != nil {
				sub.DoorTime = timeutil.RFC3339InPtr(occ.DoorTime, loc)
			}
			// Serialize per-occurrence location override:
			//   1. Physical venue (VenueULID) takes priority — resolve to embedded Place
			//      when a resolver is available; fall back to URI.
			//   2. Virtual URL is the fallback for virtual-only occurrences.
			// This ensures admin detail shows occurrence-specific venue data rather
			// than silently omitting it when it differs from the parent event location.
			if item.VirtualLocationDisclosure != "" {
				sub.VirtualLocationDisclosure = item.VirtualLocationDisclosure
			} else if occ.VenueULID != nil && *occ.VenueULID != "" {
				sub.Location = h.resolveOccurrenceVenueLocation(r.Context(), h.BaseURL, *occ.VenueULID, h.PlaceResolver)
			} else if occ.VirtualURL != nil && *occ.VirtualURL != "" {
				sub.Location = schema.NewVirtualLocation(*occ.VirtualURL)
			}
			sub.EventVenueDisclosure = schema.EventVenueDisclosureFromOccurrence(item, occ)
			if occ.VenueWithheld || sub.VirtualLocationDisclosure != "" {
				sub.EventAttendanceMode = item.AttendanceMode
				sub.Offers = schema.OffersFromOccurrence(occ)
			}
			subEvents = append(subEvents, sub)
		}
		event.SubEvents = subEvents
	}

	// Populate eventSchedule from canonical recurrence data (Phase 3 T3).
	// Only present for events that belong to a series with an RRULE.
	event.EventSchedule = schema.ScheduleFromRecurrence(item.Recurrence, h.Logger)
	if event.EventSchedule != nil && item.Recurrence != nil {
		// Resolve the series zone from the recurrence TZID when present so
		// all-day recurring series dates render in their own zone.
		seriesLoc := h.Loc
		if item.Recurrence.TZID != "" {
			if l, err := time.LoadLocation(item.Recurrence.TZID); err == nil {
				seriesLoc = l
			}
		}
		if item.Recurrence.SeriesStart != nil {
			event.EventSchedule.StartDate = timeutil.DateIn(*item.Recurrence.SeriesStart, seriesLoc)
		} else if len(item.Occurrences) > 0 {
			event.EventSchedule.StartDate = timeutil.DateIn(item.Occurrences[0].StartTime, timeutil.OccLoc(item.Occurrences[0].Timezone, seriesLoc))
		}
		if item.Recurrence.SeriesEnd != nil {
			event.EventSchedule.EndDate = timeutil.DateIn(*item.Recurrence.SeriesEnd, seriesLoc)
		}
	}

	// Add location (required per Interop Profile §3.1)
	// Resolve to embedded Place object when possible for richer consumer experience
	event.Location = h.resolveEventLocation(r.Context(), h.BaseURL, item, h.PlaceResolver)

	// Add organizer as embedded Organization when possible, URI reference as fallback
	event.Organizer = h.resolveEventOrganizer(r.Context(), h.BaseURL, item.OrganizerID, h.OrgResolver)

	event.EventLicensing = schema.EventLicensingFromEvent(item)

	// Add federation URI as sameAs if present (federated events)
	if item.FederationURI != nil && *item.FederationURI != "" {
		event.SameAs = []string{*item.FederationURI}
	}

	resp := eventDetailResponse{Event: *event}

	// Check if provenance is requested (FR-029, US5)
	includeProvenance := strings.EqualFold(r.URL.Query().Get("include_provenance"), "true")
	provenanceFields := parseProvenanceFields(r.URL.Query().Get("provenance_fields"))

	if includeProvenance && h.ProvenanceService != nil {
		// Get source attribution
		sources, err := h.ProvenanceService.GetEventSourceAttribution(r.Context(), item.ID)
		sourceCredits := sourceCreditsByURL(event.Attributions)
		legacyCC0 := len(event.Attributions) == 0 && event.LicenseStatus == "cc0"
		if err == nil && len(sources) > 0 {
			resp.Sources = buildSourcesPayload(sources, sourceCredits, legacyCC0)
		}

		// Get field-level provenance if requested
		var fieldProvenance []provenance.FieldProvenanceInfo
		if len(provenanceFields) > 0 {
			fieldProvenance, err = h.ProvenanceService.GetFieldProvenance(r.Context(), item.ID, provenanceFields)
		} else {
			fieldProvenance, err = h.ProvenanceService.GetFieldProvenance(r.Context(), item.ID, nil)
		}

		if err == nil && len(fieldProvenance) > 0 {
			resp.Provenance = buildFieldProvenancePayload(fieldProvenance, sourceCreditsByID(sources, sourceCredits), legacyCC0)
		}
	}

	w.Header().Set("Link", icsAlternateLink(h.BaseURL, "/api/v1/events/"+ulidValue+"/ics"))
	writeJSON(w, http.StatusOK, resp, contentTypeFromRequest(r))
}

func writeJSON(w http.ResponseWriter, status int, payload any, contentType string) {
	if contentType == "" {
		contentType = "application/json"
	}
	if !strings.HasPrefix(contentType, "application/") {
		contentType = "application/json"
	}

	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	// Note: We ignore encoding errors here because HTTP headers have already been sent
	// (WriteHeader was called above), so we cannot return an error response.
	// Encoding errors are extremely rare in practice for well-formed data structures.
	// If this becomes a concern, callers should validate payloads before calling writeJSON.
	_ = json.NewEncoder(w).Encode(payload)
}

func contentTypeFromRequest(r *http.Request) string {
	if r == nil {
		return "application/json"
	}
	accept := strings.TrimSpace(r.Header.Get("Accept"))
	if accept == "" || strings.HasPrefix(accept, "application/json") {
		return "application/json"
	}
	if strings.HasPrefix(accept, "application/ld+json") {
		return "application/ld+json"
	}
	return "application/json"
}

func pathParam(r *http.Request, key string) string {
	if r == nil {
		return ""
	}
	return r.PathValue(key)
}

func eventURI(baseURL string, result *events.IngestResult) string {
	if result == nil || result.Event == nil {
		return ""
	}
	return schema.BuildEventURI(baseURL, result.Event.ULID)
}

// resolveEventLocation resolves the venue ULID to an embedded Place object.
// Falls back to URI string if the resolver is nil or the lookup fails.
func (h *EventsHandler) resolveEventLocation(ctx context.Context, baseURL string, event *events.Event, resolver EventPlaceResolver) any {
	if event.VirtualLocationDisclosure != "" {
		return nil
	}
	if event.VenueDisclosure == events.VenueDisclosureRegistrationRequired {
		if len(event.Occurrences) > 0 {
			if url := event.Occurrences[0].VirtualURL; url != nil && *url != "" {
				return schema.NewVirtualLocation(*url)
			}
		}
		if event.VirtualURL != "" {
			return schema.NewVirtualLocation(event.VirtualURL)
		}
		return nil
	}
	// Determine the venue ULID (prefer occurrence-level, fall back to primary)
	var venueULID string
	if len(event.Occurrences) > 0 && event.Occurrences[0].VenueULID != nil {
		venueULID = *event.Occurrences[0].VenueULID
	} else if event.PrimaryVenueULID != nil {
		venueULID = *event.PrimaryVenueULID
	}

	if venueULID != "" {
		// Try to resolve to an embedded Place object
		if resolver != nil {
			place, err := resolver.GetByULID(ctx, venueULID)
			if err == nil && place != nil {
				p := schema.NewPlace(place.Name)
				p.ID = schema.BuildPlaceURI(baseURL, place.ULID)
				p.Address = schema.NewPostalAddress(place.StreetAddress, place.City, place.Region, place.PostalCode, place.Country)
				if place.Latitude != nil && place.Longitude != nil {
					p.Geo = schema.NewGeoCoordinates(*place.Latitude, *place.Longitude)
				}
				return p
			}
			// Lookup failed — fall back to URI
			h.Logger.Warn().Err(err).Str("venue_ulid", venueULID).Msg("failed to resolve venue for event, falling back to URI")
		}
		// No resolver or lookup failed — return URI
		if uri := schema.BuildPlaceURI(baseURL, venueULID); uri != "" {
			return uri
		}
	}

	// Virtual location fallback
	if len(event.Occurrences) > 0 && event.Occurrences[0].VirtualURL != nil && *event.Occurrences[0].VirtualURL != "" {
		return schema.NewVirtualLocation(*event.Occurrences[0].VirtualURL)
	}
	if event.VirtualURL != "" {
		return schema.NewVirtualLocation(event.VirtualURL)
	}
	return nil
}

// resolveOccurrenceVenueLocation resolves a single occurrence venue ULID to an
// embedded Place object (if a resolver is available) or a URI string fallback.
// It is the per-occurrence analogue of resolveEventLocation and is used when
// serialising subEvent entries that carry a physical venue override.
func (h *EventsHandler) resolveOccurrenceVenueLocation(ctx context.Context, baseURL string, venueULID string, resolver EventPlaceResolver) any {
	if resolver != nil {
		place, err := resolver.GetByULID(ctx, venueULID)
		if err == nil && place != nil {
			p := schema.NewPlace(place.Name)
			p.ID = schema.BuildPlaceURI(baseURL, place.ULID)
			p.Address = schema.NewPostalAddress(place.StreetAddress, place.City, place.Region, place.PostalCode, place.Country)
			if place.Latitude != nil && place.Longitude != nil {
				p.Geo = schema.NewGeoCoordinates(*place.Latitude, *place.Longitude)
			}
			return p
		}
		h.Logger.Warn().Err(err).Str("venue_ulid", venueULID).Msg("failed to resolve occurrence venue, falling back to URI")
	}
	if uri := schema.BuildPlaceURI(baseURL, venueULID); uri != "" {
		return uri
	}
	return nil
}

// resolveEventOrganizer resolves the organizer ULID to an embedded Organization object.
// Falls back to URI string if the resolver is nil or the lookup fails.
func (h *EventsHandler) resolveEventOrganizer(ctx context.Context, baseURL string, orgID *string, resolver EventOrgResolver) any {
	if orgID == nil || *orgID == "" {
		return nil
	}

	// Try to resolve to an embedded Organization object
	if resolver != nil {
		org, err := resolver.GetByULID(ctx, *orgID)
		if err == nil && org != nil {
			o := schema.NewOrganization(org.Name)
			o.ID = schema.BuildOrganizationURI(baseURL, org.ULID)
			o.URL = org.URL
			o.Address = schema.NewPostalAddress(org.StreetAddress, org.AddressLocality, org.AddressRegion, org.PostalCode, org.AddressCountry)
			return o
		}
		// Lookup failed — fall back to URI
		h.Logger.Warn().Err(err).Str("org_ulid", *orgID).Msg("failed to resolve organizer for event, falling back to URI")
	}

	// No resolver or lookup failed — return URI
	return schema.BuildOrganizationURI(baseURL, *orgID)
}

// createEventLocation builds a location value for event creation responses.
func createEventLocation(input events.EventInput) any {
	if input.Location != nil {
		p := schema.NewPlace(input.Location.Name)
		return p
	}
	if input.VirtualLocation != nil {
		vl := schema.NewVirtualLocation(input.VirtualLocation.URL)
		vl.Name = input.VirtualLocation.Name
		return vl
	}
	return nil
}

func idempotencyKey(r *http.Request) string {
	if r == nil {
		return ""
	}
	return strings.TrimSpace(r.Header.Get("Idempotency-Key"))
}

// parseProvenanceFields parses comma-separated field paths from query parameter
// Validates field paths per JSON Pointer spec (RFC 6901)
func parseProvenanceFields(fieldsParam string) []string {
	if fieldsParam == "" {
		return nil
	}
	fields := strings.Split(fieldsParam, ",")
	result := make([]string, 0, len(fields))
	for _, f := range fields {
		field := strings.TrimSpace(f)
		if field == "" {
			continue
		}

		// Ensure field path starts with "/"
		if !strings.HasPrefix(field, "/") {
			field = "/" + field
		}

		// Validate field path format per JSON Pointer (RFC 6901)
		if !isValidFieldPath(field) {
			continue // Skip invalid paths
		}

		result = append(result, field)
	}
	return result
}

// isValidFieldPath validates field path per JSON Pointer spec (RFC 6901)
// and prevents common security issues
func isValidFieldPath(path string) bool {
	if path == "" || path == "/" {
		return false
	}

	// Must start with /
	if !strings.HasPrefix(path, "/") {
		return false
	}

	// Prevent directory traversal
	if strings.Contains(path, "..") {
		return false
	}

	// Limit path depth to prevent abuse
	const maxDepth = 5
	segments := strings.Split(path[1:], "/") // Skip leading /
	if len(segments) > maxDepth {
		return false
	}

	// Validate each segment
	for _, segment := range segments {
		if segment == "" {
			return false // No empty segments
		}
		// Allow alphanumeric, underscore, hyphen, and tilde (JSON Pointer escape char)
		for _, ch := range segment {
			if !isValidFieldChar(ch) {
				return false
			}
		}
	}

	return true
}

// isValidFieldChar checks if character is valid in field path
func isValidFieldChar(ch rune) bool {
	return (ch >= 'a' && ch <= 'z') ||
		(ch >= 'A' && ch <= 'Z') ||
		(ch >= '0' && ch <= '9') ||
		ch == '_' || ch == '-' || ch == '~'
}

// sourceCreditsByURL groups attribution snapshots by feed identity.
func sourceCreditsByURL(credits []schema.EventAttribution) map[string][]schema.EventAttribution {
	byURL := make(map[string][]schema.EventAttribution)
	for _, credit := range credits {
		if credit.SourceURL != "" {
			key := strings.TrimRight(credit.SourceURL, "/")
			byURL[key] = append(byURL[key], credit)
		}
	}
	return byURL
}

// Field provenance has a source ID but no feed URL. A legacy source registry
// row can represent multiple feeds, so retain the credit from each.
func sourceCreditsByID(sources []provenance.EventSourceAttribution, byURL map[string][]schema.EventAttribution) map[string][]schema.EventAttribution {
	byID := make(map[string][]schema.EventAttribution)
	seenFeeds := make(map[[2]string]bool)
	for _, source := range sources {
		url := strings.TrimRight(source.SourceURL, "/")
		key := [2]string{source.SourceID, url}
		if seenFeeds[key] {
			continue
		}
		seenFeeds[key] = true
		byID[source.SourceID] = append(byID[source.SourceID], byURL[url]...)
	}
	return byID
}

// addProvenanceLicensing uses the contribution snapshots when available. A
// live registry declaration can only back a legacy event already marked CC0.
func addProvenanceLicensing(source map[string]any, credits []schema.EventAttribution, legacyCC0 bool, registryLicence string) {
	if len(credits) == 0 {
		if legacyCC0 && registryLicence != "" {
			terms, supported := events.ResolveLicense(registryLicence)
			if supported && terms.License == events.LicenseCC0 {
				source["license"] = terms.LicenseURL
			}
		}
		return
	}

	source["sel:attributions"] = credits
	licence := credits[0].LicenseURL
	for _, credit := range credits {
		if credit.LicenseURL != licence || credit.LicenseID == "unknown" {
			return
		}
	}
	if licence != "" {
		source["license"] = licence
	}
}

// buildSourcesPayload constructs sources attribution array for JSON-LD response (FR-024)
func buildSourcesPayload(sources []provenance.EventSourceAttribution, credits map[string][]schema.EventAttribution, legacyCC0 bool) []map[string]any {
	result := make([]map[string]any, 0, len(sources))
	for _, src := range sources {
		source := map[string]any{
			"@type": "DataFeed",
			"name":  src.SourceName,
			"url":   schema.SafeEventAttributionURL(src.SourceURL),
			"provider": map[string]any{
				"@type": "Organization",
				"name":  src.SourceName,
			},
		}

		addProvenanceLicensing(source, credits[strings.TrimRight(src.SourceURL, "/")], legacyCC0, src.LicenseURL)

		// Add optional fields
		if src.Confidence != nil {
			source["sel:confidence"] = *src.Confidence
		}
		if src.SourceEventID != nil {
			source["sel:sourceEventId"] = *src.SourceEventID
		}

		// Add timestamps (FR-029 - dual timestamp tracking)
		source["sel:retrievedAt"] = src.RetrievedAt.Format(time.RFC3339)

		result = append(result, source)
	}
	return result
}

// buildFieldProvenancePayload constructs field-level provenance map for JSON-LD response
func buildFieldProvenancePayload(provenanceInfo []provenance.FieldProvenanceInfo, credits map[string][]schema.EventAttribution, legacyCC0 bool) map[string]any {
	// Group provenance by field path
	grouped := provenance.GroupProvenanceByField(provenanceInfo)

	result := make(map[string]any)
	for fieldPath, entries := range grouped {
		// Remove leading "/" for JSON key (e.g., "/name" becomes "name")
		key := strings.TrimPrefix(fieldPath, "/")

		fieldInfo := make([]map[string]any, 0, len(entries))
		for _, entry := range entries {
			source := map[string]any{
				"name":       entry.SourceName,
				"type":       entry.SourceType,
				"trustLevel": entry.TrustLevel,
			}
			addProvenanceLicensing(source, credits[entry.SourceID], legacyCC0, entry.LicenseURL)
			info := map[string]any{
				"source":     source,
				"confidence": entry.Confidence,
				"observedAt": entry.ObservedAt.Format(time.RFC3339),
			}

			if entry.ValuePreview != nil {
				info["valuePreview"] = *entry.ValuePreview
			}

			fieldInfo = append(fieldInfo, info)
		}

		// If only one entry, unwrap the array
		if len(fieldInfo) == 1 {
			result[key] = fieldInfo[0]
		} else {
			result[key] = fieldInfo
		}
	}

	return result
}

// CreateBatch handles batch event submission via POST /api/v1/events:batch
func (h *EventsHandler) CreateBatch(w http.ResponseWriter, r *http.Request) {
	if h == nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", nil, "")
		return
	}
	env := h.Env

	// Parse batch request
	var input struct {
		Events []events.EventInput `json:"events"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Invalid request", err, env)
		return
	}

	// Validate batch size
	if len(input.Events) == 0 {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Events array cannot be empty", nil, env)
		return
	}
	if len(input.Events) > 100 {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Batch size exceeds maximum of 100 events", nil, env)
		return
	}

	// Reject unknown or non-suppressible review-warning codes synchronously so
	// the batch returns a normal RFC 7807 validation error instead of surfacing
	// per-item failures later. The ingest pipeline validates again for callers
	// that bypass this handler.
	for i, ev := range input.Events {
		if err := events.ValidateSuppressReviewWarnings(ev.SuppressReviewWarnings); err != nil {
			problem.Write(w, r, http.StatusBadRequest,
				"https://sel.events/problems/validation-error",
				"Invalid request",
				fmt.Errorf("events[%d].suppress_review_warnings: %w", i, err),
				env)
			return
		}
	}

	// River is required to enqueue the job; check it only after request
	// validation so malformed requests stay 4xx regardless of server wiring.
	if h.RiverClient == nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", nil, env)
		return
	}

	// Generate batch ID
	batchID, err := ids.NewULID()
	if err != nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to generate batch ID", err, h.Env)
		return
	}

	// Enqueue batch ingestion job
	jobArgs := jobs.BatchIngestionArgs{
		BatchID: batchID,
		Events:  input.Events,
	}

	insertOpts := jobs.InsertOptsForKind(jobs.JobKindBatchIngestion)
	jobResult, err := h.RiverClient.Insert(r.Context(), jobArgs, &insertOpts)
	if err != nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to enqueue batch job", err, h.Env)
		return
	}

	// Return batch status URL pointing at the API endpoint.
	// BuildCanonicalURI is intentionally NOT used here: it produces
	// /batch-status/{id} (a semantic URI) rather than the API route
	// /api/v1/batch-status/{id}, which caused the "/" catch-all to
	// intercept the request and return HTML instead of JSON.
	statusURI := h.BaseURL + "/api/v1/batch-status/" + batchID

	response := map[string]any{
		"@context":   loadDefaultContext(),
		"@type":      "BatchSubmission",
		"batch_id":   batchID,
		"job_id":     jobResult.Job.ID,
		"status":     "processing",
		"status_url": statusURI,
		"submitted":  len(input.Events),
	}

	writeJSON(w, http.StatusAccepted, response, contentTypeFromRequest(r))
}

// GetBatchStatus retrieves the status of a batch ingestion job
func (h *EventsHandler) GetBatchStatus(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.RiverClient == nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Server error", nil, h.Env)
		return
	}

	batchID := pathParam(r, "id")
	if batchID == "" {
		problem.Write(w, r, http.StatusBadRequest, "https://sel.events/problems/validation-error", "Batch ID is required", nil, h.Env)
		return
	}

	// Query batch results from database using SQLc
	batchResult, err := h.Queries.GetBatchIngestionResult(r.Context(), batchID)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			// Batch not yet completed or doesn't exist
			problem.Write(w, r, http.StatusNotFound, "https://sel.events/problems/not-found", "Batch not found or still processing", nil, h.Env)
			return
		}
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to retrieve batch status", err, h.Env)
		return
	}

	var results []map[string]any
	if err := json.Unmarshal(batchResult.Results, &results); err != nil {
		problem.Write(w, r, http.StatusInternalServerError, "https://sel.events/problems/server-error", "Failed to parse batch results", err, h.Env)
		return
	}

	// Compute summary statistics
	created := 0
	failed := 0
	duplicates := 0
	// location_resolution is only present on results produced by a node with the
	// boundary geocoder fallback enabled, so the counts (and the keys) are
	// omitted entirely for batches from disabled nodes.
	locationResolved := 0
	locationUnresolved := 0
	locationSkipped := 0
	locationReported := false
	for _, result := range results {
		if status, ok := result["status"].(string); ok {
			switch status {
			case "created":
				created++
			case "failed":
				failed++
			case "duplicate":
				duplicates++
			}
		}
		if resolution, ok := result["location_resolution"].(string); ok {
			locationReported = true
			switch resolution {
			case "resolved":
				locationResolved++
			case "unresolved":
				locationUnresolved++
			case "skipped":
				locationSkipped++
			}
		}
	}

	response := map[string]any{
		"@context":     loadDefaultContext(),
		"@type":        "BatchSubmissionResult",
		"batch_id":     batchID,
		"status":       "completed",
		"completed_at": batchResult.CompletedAt.Time.Format(time.RFC3339),
		"total":        len(results),
		"created":      created,
		"failed":       failed,
		"duplicates":   duplicates,
		"results":      results,
	}
	if locationReported {
		response["location_resolved"] = locationResolved
		response["location_unresolved"] = locationUnresolved
		response["location_skipped"] = locationSkipped
	}

	writeJSON(w, http.StatusOK, response, contentTypeFromRequest(r))
}
