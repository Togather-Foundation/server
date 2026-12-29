package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/ids"
	"github.com/Togather-Foundation/server/internal/domain/organizations"
	"github.com/Togather-Foundation/server/internal/domain/places"
	"github.com/Togather-Foundation/server/internal/jsonld/schema"
	"github.com/Togather-Foundation/server/internal/timeutil"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/rs/zerolog"
)

// PlaceResolver looks up a place by ULID for embedding in event responses.
type PlaceResolver interface {
	GetByULID(ctx context.Context, ulid string) (*places.Place, error)
}

// OrgResolver looks up an organization by ULID for embedding in event responses.
type OrgResolver interface {
	GetByULID(ctx context.Context, ulid string) (*organizations.Organization, error)
}

// EventTools provides MCP tools for querying and managing events.
type EventTools struct {
	eventsService *events.Service
	ingestService *events.IngestService
	placeResolver PlaceResolver
	orgResolver   OrgResolver
	loc           *time.Location
	baseURL       string
	logger        zerolog.Logger
}

// NewEventTools creates a new EventTools instance.
func NewEventTools(eventsService *events.Service, ingestService *events.IngestService, baseURL string) *EventTools {
	return &EventTools{
		eventsService: eventsService,
		ingestService: ingestService,
		baseURL:       strings.TrimSpace(baseURL),
		logger:        zerolog.Nop(),
	}
}

// WithPlaceResolver adds place resolution for embedding location in event responses.
func (t *EventTools) WithPlaceResolver(resolver PlaceResolver) *EventTools {
	t.placeResolver = resolver
	return t
}

// WithOrgResolver adds organization resolution for embedding organizer in event responses.
func (t *EventTools) WithOrgResolver(resolver OrgResolver) *EventTools {
	t.orgResolver = resolver
	return t
}

// WithLoc sets the server timezone used for the default startDate filter.
func (t *EventTools) WithLoc(loc *time.Location) *EventTools {
	t.loc = loc
	return t
}

// WithLogger sets the logger for event tools.
func (t *EventTools) WithLogger(logger zerolog.Logger) *EventTools {
	t.logger = logger
	return t
}

// EventsTool returns the MCP tool definition for listing or getting events.
// If id parameter is provided, returns a single event. Otherwise, returns a list of events.
func (t *EventTools) EventsTool() mcp.Tool {
	return mcp.Tool{
		Name:            "events",
		RawOutputSchema: eventsOutput().json(),
		Description:     "List events with optional filters, or get a specific event by ULID. If 'id' is provided, returns a single JSON-LD formatted event. Otherwise, returns an object containing matching events and a pagination cursor.",
		Annotations: mcp.ToolAnnotation{
			Title:           "List or get events",
			ReadOnlyHint:    mcp.ToBoolPtr(true),
			DestructiveHint: mcp.ToBoolPtr(false),
		},
		InputSchema: mcp.ToolInputSchema{
			Type: "object",
			Properties: map[string]interface{}{
				"id": map[string]interface{}{
					"type":        "string",
					"description": "Optional ULID of a specific event to retrieve. If provided, other parameters are ignored.",
				},
				"query": map[string]interface{}{
					"type":        "string",
					"description": "Match all terms as whole words across name and description, in any order, with English stemming (alias: q)",
				},
				"start_date": map[string]interface{}{
					"type":        "string",
					"description": "Filter events starting on or after this date (ISO8601 format: YYYY-MM-DD). Alias: startDate",
				},
				"end_date": map[string]interface{}{
					"type":        "string",
					"description": "Filter events starting on or before this date (ISO8601 format: YYYY-MM-DD). Alias: endDate",
				},
				"location": map[string]interface{}{
					"type":        "string",
					"description": "Requested location (city or region name). This node is single-scope: a location within the node's configured geographic boundary matches the whole node, one outside it matches nothing; dimensions the node does not configure are not filtered.",
				},
				"city": map[string]interface{}{
					"type":        "string",
					"description": "Requested city name. Interpreted against the node's configured localities: within them matches the whole node, outside them matches nothing. Ignored when the node configures no localities.",
				},
				"region": map[string]interface{}{
					"type":        "string",
					"description": "Requested region name. Interpreted against the node's configured regions: within them matches the whole node, outside them matches nothing. Ignored when the node configures no regions.",
				},
				"near_lat": map[string]interface{}{
					"type":        "number",
					"description": "Latitude for proximity search. Requires near_lon; finite and between -90 and 90. Alias: nearLat",
				},
				"near_lon": map[string]interface{}{
					"type":        "number",
					"description": "Longitude for proximity search. Requires near_lat; finite and between -180 and 180. Alias: nearLon",
				},
				"radius": map[string]interface{}{
					"type":        "number",
					"description": "Proximity radius in kilometres. Requires both coordinates; finite and positive. Default 10 (EVENTS_DEFAULT_RADIUS_KM), maximum 100 (EVENTS_MAX_RADIUS_KM). Alias: radiusKm. Results remain chronological.",
				},
				"include_total": map[string]interface{}{
					"type":        "boolean",
					"default":     false,
					"description": "For lists, include the exact count matching the filters before pagination. Adds database work.",
				},
				"limit": map[string]interface{}{
					"type":        "integer",
					"description": "Maximum number of events to return (default: 50, max: 200)",
					"default":     50,
				},
				"cursor": map[string]interface{}{
					"type":        "string",
					"description": "Pagination cursor from a previous response (alias: after)",
				},
				"context": map[string]interface{}{
					"type":        "string",
					"description": "JSON-LD @context emission mode for list results. 'item' (default) emits a full @context block on every event so items stay standalone; 'document' emits a single top-level @context scoping all events, roughly halving result size for output-budget constrained clients.",
					"enum":        []string{"document", "item"},
					"default":     "item",
				},
			},
		},
	}
}

// EventsHandler handles the events tool call.
// If id is provided, delegates to get event logic. Otherwise, delegates to list events logic.
func (t *EventTools) EventsHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if t == nil || t.eventsService == nil {
		return mcp.NewToolResultError("events service not configured"), nil
	}

	// Decode the argument object first so id dispatch ignores list-only filters.
	var rawArgs map[string]any
	if err := unmarshalArgs(request, &rawArgs); err != nil {
		return mcp.NewToolResultErrorFromErr("invalid arguments", err), nil
	}

	if id, ok := rawArgs["id"].(string); ok && strings.TrimSpace(id) != "" {
		return t.getEventByID(ctx, strings.TrimSpace(id))
	}

	// Explicit null must not silently disable proximity. Validate aliases too,
	// even when a canonical value was also supplied.
	for _, key := range []string{"near_lat", "near_lon", "radius", "nearLat", "nearLon", "radiusKm"} {
		if value, present := rawArgs[key]; present {
			if _, numeric := value.(float64); !numeric {
				return mcp.NewToolResultErrorf("invalid filters: %s must be a number", key), nil
			}
		}
	}

	// Decode list arguments, preserving zero-valued coordinates.
	args := struct {
		ID           string   `json:"id"`
		Query        string   `json:"query"`
		StartDate    string   `json:"start_date"`
		EndDate      string   `json:"end_date"`
		Location     string   `json:"location"`
		City         string   `json:"city"`
		Region       string   `json:"region"`
		Limit        int      `json:"limit"`
		IncludeTotal bool     `json:"include_total"`
		Cursor       string   `json:"cursor"`
		Context      string   `json:"context"`
		NearLat      *float64 `json:"near_lat"`
		NearLon      *float64 `json:"near_lon"`
		Radius       *float64 `json:"radius"`
	}{
		Limit: 50,
	}

	if err := unmarshalArgs(request, &args); err != nil {
		return mcp.NewToolResultErrorFromErr("invalid arguments", err), nil
	}

	// Otherwise, list events with filters
	return t.listEvents(ctx, args.Query, args.StartDate, args.EndDate, args.Location, args.City, args.Region, args.Limit, args.Cursor, args.Context, args.NearLat, args.NearLon, args.Radius, args.IncludeTotal)
}

// getEventByID retrieves a single event by ULID.
// Returns tombstone data if the event is deleted.
func (t *EventTools) getEventByID(ctx context.Context, id string) (*mcp.CallToolResult, error) {
	// Validate ULID format
	if err := ids.ValidateULID(id); err != nil {
		return mcp.NewToolResultErrorFromErr("invalid ULID format", err), nil
	}

	// Get event by ULID
	event, err := t.eventsService.GetPublicByULID(ctx, id)
	if err != nil {
		if errors.Is(err, events.ErrNotFound) {
			tombstone, tombErr := t.eventsService.GetPublicTombstoneByEventULID(ctx, id)
			if tombErr != nil && !errors.Is(tombErr, events.ErrNotFound) {
				// Log tombstone fetch error for diagnostics (don't fail the request)
				t.logger.Warn().Err(tombErr).Str("event_id", id).Msg("MCP: failed to fetch tombstone for event")
			}
			if tombErr == nil && tombstone != nil {
				payload, payloadErr := decodeTombstonePayload(tombstone.Payload)
				if payloadErr != nil {
					return mcp.NewToolResultErrorFromErr("failed to decode tombstone payload", payloadErr), nil
				}
				resultJSON, resultErr := mcp.NewToolResultJSON(payload)
				if resultErr != nil {
					return mcp.NewToolResultErrorFromErr("failed to build response", resultErr), nil
				}
				return resultJSON, nil
			}
			return mcp.NewToolResultErrorf("event not found: %s", id), nil
		}
		return mcp.NewToolResultErrorFromErr("failed to get event", err), nil
	}

	// Add nil check before accessing event fields
	if event == nil {
		return mcp.NewToolResultErrorf("event not found: %s", id), nil
	}

	if strings.EqualFold(event.LifecycleState, "deleted") {
		tombstone, tombErr := t.eventsService.GetPublicTombstoneByEventULID(ctx, id)
		if tombErr != nil && !errors.Is(tombErr, events.ErrNotFound) {
			// Log tombstone fetch error for diagnostics (don't fail the request)
			t.logger.Warn().Err(tombErr).Str("event_id", id).Msg("MCP: failed to fetch tombstone for deleted event")
		}
		if tombErr == nil && tombstone != nil {
			payload, payloadErr := decodeTombstonePayload(tombstone.Payload)
			if payloadErr != nil {
				return mcp.NewToolResultErrorFromErr("failed to decode tombstone payload", payloadErr), nil
			}
			resultJSON, resultErr := mcp.NewToolResultJSON(payload)
			if resultErr != nil {
				return mcp.NewToolResultErrorFromErr("failed to build response", resultErr), nil
			}
			return resultJSON, nil
		}

		payload := map[string]any{
			"@context":      defaultContext(),
			"@type":         "Event",
			"sel:tombstone": true,
			"sel:deletedAt": time.Now().Format(time.RFC3339),
		}
		if uri := buildEventURI(t.baseURL, event.ULID); uri != "" {
			payload["@id"] = uri
		}
		resultJSON, resultErr := mcp.NewToolResultJSON(payload)
		if resultErr != nil {
			return mcp.NewToolResultErrorFromErr("failed to build response", resultErr), nil
		}
		return resultJSON, nil
	}

	payload := buildEventPayload(ctx, event, t.baseURL, t.placeResolver, t.orgResolver, t.loc, t.logger)
	resultJSON, err := mcp.NewToolResultJSON(payload)
	if err != nil {
		return mcp.NewToolResultErrorFromErr("failed to build response", err), nil
	}

	return resultJSON, nil
}

// listEvents retrieves a list of events with optional filters and pagination.
// Supports filtering by query text, date range, and location parameters.
func (t *EventTools) listEvents(ctx context.Context, query, startDate, endDate, location, city, region string, limit int, cursor string, contextMode string, nearLat, nearLon, radius *float64, includeTotal bool) (*mcp.CallToolResult, error) {
	const maxListLimit = 200

	// Enforce limit caps
	if limit <= 0 {
		limit = 50
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}

	// Document mode emits a single top-level @context; item mode (default)
	// keeps a full @context on every item so slices stay standalone.
	documentMode := strings.EqualFold(strings.TrimSpace(contextMode), "document")

	values := url.Values{}
	if strings.TrimSpace(query) != "" {
		values.Set("q", strings.TrimSpace(query))
	}
	if strings.TrimSpace(startDate) != "" {
		values.Set("startDate", strings.TrimSpace(startDate))
	}
	if strings.TrimSpace(endDate) != "" {
		values.Set("endDate", strings.TrimSpace(endDate))
	}
	cityValue := strings.TrimSpace(city)
	regionValue := strings.TrimSpace(region)
	if cityValue == "" && regionValue == "" {
		cityValue = strings.TrimSpace(location)
	}
	if cityValue != "" {
		values.Set("city", cityValue)
	}
	if regionValue != "" {
		values.Set("region", regionValue)
	}
	values.Set("limit", strconv.Itoa(limit))
	if strings.TrimSpace(cursor) != "" {
		values.Set("after", strings.TrimSpace(cursor))
	}

	for key, value := range map[string]*float64{"near_lat": nearLat, "near_lon": nearLon, "radius": radius} {
		if value != nil {
			values.Set(key, strconv.FormatFloat(*value, 'g', -1, 64))
		}
	}

	filters, pagination, _, err := t.eventsService.ParseFilters(values, t.loc)
	if err != nil {
		return mcp.NewToolResultErrorFromErr("invalid filters", err), nil
	}

	pagination.IncludeTotal = includeTotal
	result, err := t.eventsService.ListPublic(ctx, filters, pagination)
	if err != nil {
		return mcp.NewToolResultErrorFromErr("failed to list events", err), nil
	}

	items := make([]map[string]any, 0, len(result.Events))
	for _, event := range result.Events {
		items = append(items, buildListItem(event, t.baseURL, t.placeResolver, t.orgResolver, t.loc, t.logger, !documentMode))
	}

	response := map[string]any{
		"items":       items,
		"next_cursor": result.NextCursor,
	}
	if result.Total != nil {
		response["total"] = *result.Total
	}
	if t.loc != nil {
		response["timeZone"] = t.loc.String()
	}
	if documentMode {
		response["@context"] = defaultContext()
	}

	resultJSON, err := mcp.NewToolResultJSON(response)
	if err != nil {
		return mcp.NewToolResultErrorFromErr("failed to build response", err), nil
	}

	return resultJSON, nil
}

// AddEventTool returns the MCP tool definition for creating an event.
func (t *EventTools) AddEventTool() mcp.Tool {
	openAPIURL := "/api/v1/openapi.json"
	if t != nil && strings.TrimSpace(t.baseURL) != "" {
		openAPIURL = strings.TrimRight(strings.TrimSpace(t.baseURL), "/") + openAPIURL
	}
	return mcp.Tool{
		Name:        "add_event",
		Description: "Create an event from a JSON-LD EventInput. Include name and either startDate (YYYY-MM-DD or RFC3339 date-time) or a nonempty occurrences array. A single-occurrence event needs a physical venue, virtual URL, or explicit venue disclosure; occurrence-specific venues can be supplied on occurrences. The result includes its ID, duplicate and review status, and any warnings. source records provenance; lifecycle_state can request review. Full input contract: " + openAPIURL + ".",
		Annotations: mcp.ToolAnnotation{
			Title:           "Create a new event",
			ReadOnlyHint:    mcp.ToBoolPtr(false),
			DestructiveHint: mcp.ToBoolPtr(false),
		},
		InputSchema: mcp.ToolInputSchema{
			Type: "object",
			Properties: map[string]interface{}{
				"event": map[string]interface{}{
					"type":        "object",
					"description": "JSON-LD EventInput. See the node OpenAPI schema for the complete contract.",
					"properties": map[string]interface{}{
						"name":        map[string]interface{}{"type": "string", "description": "Event name."},
						"startDate":   map[string]interface{}{"type": "string", "description": "YYYY-MM-DD or RFC3339 date-time."},
						"endDate":     map[string]interface{}{"type": "string", "description": "YYYY-MM-DD or RFC3339 date-time."},
						"description": map[string]interface{}{"type": "string"},
						"location":    map[string]interface{}{"type": []string{"string", "object"}, "description": "Place name string, or Place object. Use object @id for a canonical local place URI."},
						"image": map[string]any{
							"description": "Image URL string or ImageObject with url or contentUrl.",
							"oneOf": []map[string]any{
								{"type": "string", "format": "uri"},
								{
									"type": "object",
									"properties": map[string]any{
										"url":        map[string]any{"type": "string", "format": "uri"},
										"contentUrl": map[string]any{"type": "string", "format": "uri"},
									},
									"anyOf": []map[string]any{
										{"required": []string{"url"}},
										{"required": []string{"contentUrl"}},
									},
								},
							},
						},
						"occurrences": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"startDate"},
								"properties": map[string]any{
									"startDate": map[string]any{"type": "string", "description": "YYYY-MM-DD or RFC3339 date-time."},
								},
							},
						},
					},
					"required": []string{"name"},
					"anyOf": []map[string]any{
						{"required": []string{"startDate"}},
						{
							"required": []string{"occurrences"},
							"properties": map[string]any{
								"occurrences": map[string]any{"type": "array", "minItems": 1},
							},
						},
					},
				},
			},
			Required: []string{"event"},
		},
	}
}

func ingestWarningSummaries(warnings []events.ValidationWarning) []map[string]string {
	if len(warnings) == 0 {
		return nil
	}
	summaries := make([]map[string]string, len(warnings))
	for i, warning := range warnings {
		summaries[i] = map[string]string{"field": warning.Field, "code": warning.Code, "message": warning.Message}
	}
	return summaries
}

// AddEventHandler handles the add_event tool call.
func (t *EventTools) AddEventHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if t == nil || t.ingestService == nil {
		return mcp.NewToolResultError("ingest service not configured"), nil
	}

	args := struct {
		Event json.RawMessage `json:"event"`
	}{}

	if request.Params.Arguments != nil {
		data, err := json.Marshal(request.Params.Arguments)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("invalid arguments", err), nil
		}
		if err := json.Unmarshal(data, &args); err != nil {
			return mcp.NewToolResultErrorFromErr("invalid arguments", err), nil
		}
	}

	if len(args.Event) == 0 {
		return mcp.NewToolResultError("event parameter is required"), nil
	}

	var raw map[string]any
	if err := json.Unmarshal(args.Event, &raw); err != nil {
		return mcp.NewToolResultErrorFromErr("invalid event payload", err), nil
	}
	payload, err := json.Marshal(raw)
	if err != nil {
		return mcp.NewToolResultErrorFromErr("invalid event payload", err), nil
	}

	var input events.EventInput
	if err := json.Unmarshal(payload, &input); err != nil {
		return mcp.NewToolResultErrorFromErr("failed to decode event payload", err), nil
	}

	input = addMCPProvenance(input, t.baseURL)

	result, err := t.ingestService.Ingest(ctx, input)
	if err != nil {
		if errors.Is(err, events.ErrConflict) {
			return mcp.NewToolResultErrorFromErr("event conflict", err), nil
		}
		return mcp.NewToolResultErrorFromErr("failed to ingest event", err), nil
	}

	response := map[string]any{
		"id":           result.Event.ULID,
		"event":        result.Event,
		"is_duplicate": result.IsDuplicate,
		"needs_review": result.NeedsReview,
	}
	if warnings := ingestWarningSummaries(result.Warnings); len(warnings) > 0 {
		response["warnings"] = warnings
	}
	if uri := buildEventURI(t.baseURL, result.Event.ULID); uri != "" {
		response["@id"] = uri
	}

	resultJSON, err := mcp.NewToolResultJSON(response)
	if err != nil {
		return mcp.NewToolResultErrorFromErr("failed to build response", err), nil
	}

	return resultJSON, nil
}

func buildListItem(event events.Event, baseURL string, placeRes PlaceResolver, orgRes OrgResolver, loc *time.Location, logger zerolog.Logger, includeContext bool) map[string]any {
	item := map[string]any{
		"@type": "Event",
		"name":  event.Name,
	}
	if includeContext {
		item["@context"] = defaultContext()
	}
	if uri := buildEventURI(baseURL, event.ULID); uri != "" {
		item["@id"] = uri
	}
	if event.PublicURL != "" {
		item["url"] = event.PublicURL
	}
	if event.Synthetic {
		item["sel:synthetic"] = true
	}

	if len(event.Occurrences) > 0 {
		occ := event.Occurrences[0]
		if occ.IsAllDay {
			item["startDate"] = timeutil.DateIn(occ.StartTime, timeutil.OccLoc(occ.Timezone, loc))
			item["endDate"] = timeutil.DateInPtr(occ.EndTime, timeutil.OccLoc(occ.Timezone, loc))
			item["allDay"] = true
		} else {
			item["startDate"] = timeutil.RFC3339In(occ.StartTime, loc)
			if occ.EndTime != nil {
				item["endDate"] = timeutil.RFC3339InPtr(occ.EndTime, loc)
			}
		}
	}

	location := resolveEventLocation(context.Background(), event, baseURL, placeRes, logger)
	if location != nil {
		item["location"] = location
	}

	organizer := resolveEventOrganizer(context.Background(), baseURL, event.OrganizerID, orgRes, logger)
	if organizer != nil {
		item["organizer"] = organizer
	}

	addEventLicensing(item, &event)
	addEventAttendance(item, &event)
	return item
}

func buildEventPayload(ctx context.Context, event *events.Event, baseURL string, placeRes PlaceResolver, orgRes OrgResolver, loc *time.Location, logger zerolog.Logger) map[string]any {
	if event == nil {
		return map[string]any{}
	}

	payload := map[string]any{
		"@context": defaultContext(),
		"@type":    "Event",
		"@id":      buildEventURI(baseURL, event.ULID),
		"name":     event.Name,
	}

	if len(event.Occurrences) > 0 {
		occ := event.Occurrences[0]
		if occ.IsAllDay {
			payload["startDate"] = timeutil.DateIn(occ.StartTime, timeutil.OccLoc(occ.Timezone, loc))
			payload["endDate"] = timeutil.DateInPtr(occ.EndTime, timeutil.OccLoc(occ.Timezone, loc))
			payload["allDay"] = true
		} else {
			payload["startDate"] = timeutil.RFC3339In(occ.StartTime, loc)
			if occ.EndTime != nil {
				payload["endDate"] = timeutil.RFC3339InPtr(occ.EndTime, loc)
			}
		}
	}
	if loc != nil {
		payload["timeZone"] = loc.String()
	}

	if event.Description != "" {
		payload["description"] = event.Description
	}

	if event.PublicURL != "" {
		payload["url"] = event.PublicURL
	}
	if event.ImageURL != "" {
		payload["image"] = event.ImageURL
	}
	if event.Synthetic {
		payload["sel:synthetic"] = true
	}

	location := resolveEventLocation(ctx, *event, baseURL, placeRes, logger)
	if location != nil {
		payload["location"] = location
	}

	organizer := resolveEventOrganizer(ctx, baseURL, event.OrganizerID, orgRes, logger)
	if organizer != nil {
		payload["organizer"] = organizer
	}

	addEventLicensing(payload, event)
	addEventAttendance(payload, event)

	if event.FederationURI != nil && *event.FederationURI != "" {
		payload["sameAs"] = *event.FederationURI
	}

	return payload
}

func addEventLicensing(payload map[string]any, event *events.Event) {
	licensing := schema.EventLicensingFromEvent(event)
	if licensing.License != "" {
		payload["license"] = licensing.License
	}
	if licensing.LicenseStatus != "" {
		payload["sel:licenseStatus"] = licensing.LicenseStatus
	}
	if len(licensing.Attributions) != 0 {
		payload["sel:attributions"] = licensing.Attributions
	}
}

func addEventAttendance(payload map[string]any, event *events.Event) {
	if event.AttendanceMode != "" {
		payload["eventAttendanceMode"] = event.AttendanceMode
	}
	disclosure := schema.EventVenueDisclosureFromEvent(event)
	if disclosure.VenueDisclosure != "" {
		payload["sel:venueDisclosure"] = disclosure.VenueDisclosure
		payload["sel:publicLocality"] = disclosure.PublicLocality
	}
	if event.VirtualLocationDisclosure != "" {
		payload["sel:virtualLocationDisclosure"] = event.VirtualLocationDisclosure
	}
	if (disclosure.VenueDisclosure != "" || event.VirtualLocationDisclosure != "") && len(event.Occurrences) > 0 {
		if offers := schema.OffersFromOccurrence(event.Occurrences[0]); len(offers) > 0 {
			payload["offers"] = offers
		}
	}
}

// resolveEventLocation resolves the event's venue to an embedded Place object.
// Falls back to URI string if the resolver is nil or the lookup fails.
// Falls back to VirtualLocation if no physical venue is set.
func resolveEventLocation(ctx context.Context, event events.Event, baseURL string, resolver PlaceResolver, logger zerolog.Logger) any {
	if event.VirtualLocationDisclosure != "" {
		return nil
	}
	// A withheld occurrence can share an event with a public venue for another occurrence.
	var venueULID string
	if event.VenueDisclosure != events.VenueDisclosureRegistrationRequired {
		if len(event.Occurrences) > 0 && event.Occurrences[0].VenueULID != nil {
			venueULID = *event.Occurrences[0].VenueULID
		} else if event.PrimaryVenueULID != nil {
			venueULID = *event.PrimaryVenueULID
		}
	}

	if venueULID != "" {
		// Try to resolve to an embedded Place object
		if resolver != nil {
			place, err := resolver.GetByULID(ctx, venueULID)
			if err == nil && place != nil {
				result := map[string]any{
					"@type": "Place",
					"name":  place.Name,
				}
				if uri, uriErr := ids.BuildCanonicalURI(baseURL, "places", place.ULID); uriErr == nil {
					result["@id"] = uri
				}
				address := map[string]any{"@type": "PostalAddress"}
				hasAddr := false
				if place.StreetAddress != "" {
					address["streetAddress"] = place.StreetAddress
					hasAddr = true
				}
				if place.City != "" {
					address["addressLocality"] = place.City
					hasAddr = true
				}
				if place.Region != "" {
					address["addressRegion"] = place.Region
					hasAddr = true
				}
				if place.PostalCode != "" {
					address["postalCode"] = place.PostalCode
					hasAddr = true
				}
				if place.Country != "" {
					address["addressCountry"] = place.Country
					hasAddr = true
				}
				if hasAddr {
					result["address"] = address
				}
				if place.Latitude != nil && place.Longitude != nil {
					result["geo"] = map[string]any{
						"@type":     "GeoCoordinates",
						"latitude":  *place.Latitude,
						"longitude": *place.Longitude,
					}
				}
				return result
			}
			// Lookup failed — fall back to URI
			logger.Warn().Err(err).Str("venue_ulid", venueULID).Msg("MCP: failed to resolve venue for event, falling back to URI")
		}
		// No resolver or lookup failed — return URI
		if placeURI, err := ids.BuildCanonicalURI(baseURL, "places", venueULID); err == nil {
			return placeURI
		}
	}

	// Virtual location fallback
	if len(event.Occurrences) > 0 && event.Occurrences[0].VirtualURL != nil && *event.Occurrences[0].VirtualURL != "" {
		return map[string]any{
			"@type": "VirtualLocation",
			"url":   *event.Occurrences[0].VirtualURL,
		}
	}
	if event.VirtualURL != "" {
		return map[string]any{
			"@type": "VirtualLocation",
			"url":   event.VirtualURL,
		}
	}
	return nil
}

// resolveEventOrganizer resolves the organizer ULID to an embedded Organization object.
// Falls back to URI string if the resolver is nil or the lookup fails.
func resolveEventOrganizer(ctx context.Context, baseURL string, orgID *string, resolver OrgResolver, logger zerolog.Logger) any {
	if orgID == nil || *orgID == "" {
		return nil
	}

	// Try to resolve to an embedded Organization object
	if resolver != nil {
		org, err := resolver.GetByULID(ctx, *orgID)
		if err == nil && org != nil {
			result := map[string]any{
				"@type": "Organization",
				"name":  org.Name,
			}
			if uri, uriErr := ids.BuildCanonicalURI(baseURL, "organizations", org.ULID); uriErr == nil {
				result["@id"] = uri
			}
			if org.URL != "" {
				result["url"] = org.URL
			}
			address := map[string]any{"@type": "PostalAddress"}
			hasAddr := false
			if org.StreetAddress != "" {
				address["streetAddress"] = org.StreetAddress
				hasAddr = true
			}
			if org.AddressLocality != "" {
				address["addressLocality"] = org.AddressLocality
				hasAddr = true
			}
			if org.AddressRegion != "" {
				address["addressRegion"] = org.AddressRegion
				hasAddr = true
			}
			if org.PostalCode != "" {
				address["postalCode"] = org.PostalCode
				hasAddr = true
			}
			if org.AddressCountry != "" {
				address["addressCountry"] = org.AddressCountry
				hasAddr = true
			}
			if hasAddr {
				result["address"] = address
			}
			return result
		}
		// Lookup failed — fall back to URI
		logger.Warn().Err(err).Str("org_ulid", *orgID).Msg("MCP: failed to resolve organizer for event, falling back to URI")
	}

	// No resolver or lookup failed — return URI
	if uri, err := ids.BuildCanonicalURI(baseURL, "organizations", *orgID); err == nil {
		return uri
	}
	return nil
}

func buildEventURI(baseURL, ulid string) string {
	if baseURL == "" || ulid == "" {
		return ""
	}
	uri, err := ids.BuildCanonicalURI(baseURL, "events", ulid)
	if err != nil {
		return ""
	}
	return uri
}

func addMCPProvenance(input events.EventInput, baseURL string) events.EventInput {
	if input.Source == nil {
		input.Source = &events.SourceInput{}
	}
	if strings.TrimSpace(input.Source.Name) == "" {
		input.Source.Name = "mcp-agent"
	}
	if strings.TrimSpace(input.Source.URL) == "" {
		baseURL = strings.TrimSpace(baseURL)
		if baseURL == "" {
			baseURL = "https://mcp-agent"
		}
		input.Source.URL = baseURL
	}
	if strings.TrimSpace(input.Source.EventID) == "" {
		if ulidValue, err := ids.NewULID(); err == nil {
			input.Source.EventID = ulidValue
		}
	}
	return input
}
