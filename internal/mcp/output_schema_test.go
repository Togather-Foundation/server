package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/organizations"
	"github.com/Togather-Foundation/server/internal/domain/places"
	"github.com/Togather-Foundation/server/internal/domain/tombstones"
	"github.com/Togather-Foundation/server/internal/geocoding"
	"github.com/Togather-Foundation/server/internal/mcp/tools"
	"github.com/rs/zerolog"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/require"
)

const (
	schemaTestID         = "01HYX3KQW7ERTV9XNBM2P8QJZF"
	schemaTestDeletedID  = "01HYX3KQW7ERTV9XNBM2P8QJZG"
	schemaTestFallbackID = "01HYX3KQW7ERTV9XNBM2P8QJZH"
	schemaTestGatedID    = "01HYX3KQW7ERTV9XNBM2P8QJZJ"
	schemaTestStreamID   = "01HYX3KQW7ERTV9XNBM2P8QJZK"
	schemaTestOnlineID   = "01HYX3KQW7ERTV9XNBM2P8QJZM"
	schemaTestBase       = "https://test.example"
	schemaRegistration   = "https://test.example/workshop/register"
	schemaStream         = "https://test.example/watch/live"
)

func TestPublicToolOutputSchemas(t *testing.T) {
	eventsService := events.NewService(schemaEventsRepo{t: t})
	placesService := places.NewService(schemaPlacesRepo{t: t})
	orgService := organizations.NewService(schemaOrganizationsRepo{t: t})
	srv := NewServer(Config{Name: "schema-test", Version: "1.0.0"},
		eventsService, nil, placesService, orgService, nil, &geocoding.GeocodingService{}, time.UTC, schemaTestBase, zerolog.Nop()).MCPServer()

	// Replace only the geocoding backend with deterministic results. Check that
	// the real registrations advertise the same schemas before replacing them.
	handler := NewStreamableHTTPHandler(srv)
	discovery := postTransportRequest(handler, "tools/list", `{}`, "", "")
	require.Equal(t, http.StatusOK, discovery.Code)
	var listed struct {
		Result struct {
			Tools []struct {
				Name         string          `json:"name"`
				OutputSchema json.RawMessage `json:"outputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(discovery.Body.Bytes(), &listed))
	schemas := make(map[string]*jsonschema.Schema)
	for _, tool := range listed.Result.Tools {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(tool.OutputSchema))
		require.NoError(t, err, "tools/list schema for %s", tool.Name)
		require.Equal(t, "object", doc.(map[string]any)["type"], "tools/list schema for %s", tool.Name)
		compiler := jsonschema.NewCompiler()
		compiler.DefaultDraft(jsonschema.Draft2020)
		const schemaURL = "https://test.example/output-schema"
		require.NoError(t, compiler.AddResource(schemaURL, doc))
		schemas[tool.Name], err = compiler.Compile(schemaURL)
		require.NoError(t, err, "compile schema for %s", tool.Name)
	}
	require.Len(t, schemas, 6)

	geocodingTools := tools.NewGeocodingTools(schemaGeocoding{address: geocoding.AddressComponents{City: "Toronto"}})
	srv.AddTool(geocodingTools.GeocodeAddressTool(), geocodingTools.GeocodeAddressHandler)
	srv.AddTool(geocodingTools.ReverseGeocodeTool(), geocodingTools.ReverseGeocodeHandler)

	get := map[string]any{"id": schemaTestID}
	deleted := map[string]any{"id": schemaTestDeletedID}
	fallback := map[string]any{"id": schemaTestFallbackID}
	empty := map[string]any{"query": "empty"}
	for _, tc := range []struct {
		name, tool string
		args       map[string]any
		verify     func(t *testing.T, payload map[string]any)
	}{
		{"event detail", "events", get, func(t *testing.T, payload map[string]any) {
			require.Equal(t, "Public event", payload["name"])
			require.Equal(t, "https://test.example/concert.jpg", payload["image"])
			require.Equal(t, "", payload["endDate"]) // all-day event with no end
			require.Contains(t, payload["location"], "geo")
			require.Contains(t, payload["organizer"], "address")
			require.NotContains(t, payload, "sel:venueDisclosure")
			require.NotContains(t, payload, "sel:virtualLocationDisclosure")
			require.NotContains(t, payload, "sel:publicLocality")
			require.NotContains(t, payload, "offers")
		}},
		{"event list with item context", "events", nil, func(t *testing.T, payload map[string]any) {
			require.NotContains(t, payload, "@context")
			require.Contains(t, payload["items"].([]any)[0], "@context")
			require.Equal(t, "more", payload["next_cursor"])
			require.Equal(t, "UTC", payload["timeZone"])
		}},
		{"event list with document context", "events", map[string]any{"context": "document"}, func(t *testing.T, payload map[string]any) {
			require.Contains(t, payload, "@context")
			require.NotContains(t, payload["items"].([]any)[0], "@context")
		}},
		{"gated event detail", "events", map[string]any{"id": schemaTestGatedID}, func(t *testing.T, payload map[string]any) {
			assertGatedEvent(t, payload)
			require.NotContains(t, payload, "location")
		}},
		{"gated event list", "events", map[string]any{"query": "gated", "city": "Toronto", "context": "document"}, func(t *testing.T, payload map[string]any) {
			items := payload["items"].([]any)
			require.Len(t, items, 1)
			item := items[0].(map[string]any)
			assertGatedEvent(t, item)
			require.NotContains(t, item, "location")
		}},
		{"gated event public stream", "events", map[string]any{"id": schemaTestStreamID}, func(t *testing.T, payload map[string]any) {
			assertGatedEvent(t, payload)
			require.Equal(t, map[string]any{"@type": "VirtualLocation", "url": schemaStream}, payload["location"])
		}},
		{"registration-gated online event detail", "events", map[string]any{"id": schemaTestOnlineID}, assertGatedOnlineEvent},
		{"registration-gated online event list", "events", map[string]any{"query": "gated online"}, func(t *testing.T, payload map[string]any) {
			items := payload["items"].([]any)
			require.Len(t, items, 1)
			assertGatedOnlineEvent(t, items[0].(map[string]any))
		}},
		{"event empty", "events", empty, assertEmptyPage},
		{"event persisted tombstone", "events", deleted, assertTombstone},
		{"event fallback tombstone", "events", fallback, assertTombstone},
		{"place detail", "places", get, func(t *testing.T, payload map[string]any) {
			require.Contains(t, payload, "address")
			require.Contains(t, payload, "geo")
		}},
		{"place list", "places", nil, func(t *testing.T, payload map[string]any) {
			require.Contains(t, payload["items"].([]any)[0], "sel:distanceKm")
			require.Equal(t, "more", payload["next_cursor"])
		}},
		{"place empty", "places", empty, assertEmptyPage},
		{"place persisted tombstone", "places", deleted, assertTombstone},
		{"place fallback tombstone", "places", fallback, assertTombstone},
		{"organization detail", "organizations", get, func(t *testing.T, payload map[string]any) {
			require.Contains(t, payload, "description")
			require.Contains(t, payload, "legalName")
		}},
		{"organization list", "organizations", nil, func(t *testing.T, payload map[string]any) {
			require.NotContains(t, payload["items"].([]any)[0], "description")
			require.Equal(t, "more", payload["next_cursor"])
		}},
		{"organization empty", "organizations", empty, assertEmptyPage},
		{"organization persisted tombstone", "organizations", deleted, assertTombstone},
		{"organization fallback tombstone", "organizations", fallback, assertTombstone},
		{"search all entity types", "search", map[string]any{"query": "test"}, func(t *testing.T, payload map[string]any) {
			items := payload["items"].([]any)
			require.Len(t, items, 3)
			for i, kind := range []string{"event", "place", "organization"} {
				require.Equal(t, kind, items[i].(map[string]any)["type"])
			}
		}},
		{"search gated event", "search", map[string]any{"query": "gated", "types": []string{"event"}}, func(t *testing.T, payload map[string]any) {
			items := payload["items"].([]any)
			require.Len(t, items, 1)
			item := items[0].(map[string]any)
			require.Equal(t, "event", item["type"])
			assertGatedEvent(t, item)
			require.NotContains(t, item, "location")
		}},
		{"search registration-gated online event", "search", map[string]any{"query": "gated online", "types": []string{"event"}}, func(t *testing.T, payload map[string]any) {
			items := payload["items"].([]any)
			require.Len(t, items, 1)
			assertGatedOnlineEvent(t, items[0].(map[string]any))
		}},
		{"search empty", "search", empty, func(t *testing.T, payload map[string]any) {
			require.Empty(t, payload["items"])
			require.Equal(t, float64(0), payload["count"])
		}},
		{"forward geocoding", "geocode_address", map[string]any{"address": "City Hall"}, func(t *testing.T, payload map[string]any) {
			require.Equal(t, "cache", payload["source"])
			require.Equal(t, true, payload["cached"])
		}},
		{"reverse geocoding", "reverse_geocode", map[string]any{"latitude": 43.65, "longitude": -79.38}, func(t *testing.T, payload map[string]any) {
			require.Equal(t, "Toronto", payload["address"].(map[string]any)["city"])
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params, err := json.Marshal(map[string]any{"name": tc.tool, "arguments": tc.args})
			require.NoError(t, err)
			response := postTransportRequest(handler, "tools/call", string(params), "", "")
			require.Equal(t, http.StatusOK, response.Code)
			var call struct {
				Result struct {
					IsError bool `json:"isError"`
					Content []struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"content"`
					Structured json.RawMessage `json:"structuredContent"`
				} `json:"result"`
			}
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &call))
			require.False(t, call.Result.IsError, "%s", response.Body)
			require.Len(t, call.Result.Content, 1)
			require.Equal(t, "text", call.Result.Content[0].Type)
			require.JSONEq(t, string(call.Result.Structured), call.Result.Content[0].Text)
			var payload map[string]any
			require.NoError(t, json.Unmarshal(call.Result.Structured, &payload))
			require.NotNil(t, schemas[tc.tool])
			require.NoError(t, schemas[tc.tool].Validate(payload))
			tc.verify(t, payload)
		})
	}

	for name, schema := range schemas {
		require.Error(t, schema.Validate(map[string]any{"unexpected": true}), name)
	}

	response := postTransportRequest(handler, "tools/call", `{"name":"events","arguments":{"id":"invalid"}}`, "", "")
	require.Equal(t, http.StatusOK, response.Code)
	require.Contains(t, response.Body.String(), `"isError":true`)
	require.Contains(t, response.Body.String(), "invalid ULID format")
	require.NotContains(t, response.Body.String(), `"structuredContent"`)
}

func assertEmptyPage(t *testing.T, payload map[string]any) {
	t.Helper()
	require.Empty(t, payload["items"])
	require.Equal(t, "", payload["next_cursor"])
}

func assertTombstone(t *testing.T, payload map[string]any) {
	t.Helper()
	require.Equal(t, true, payload["sel:tombstone"])
}

func assertGatedEvent(t *testing.T, payload map[string]any) {
	t.Helper()
	require.Equal(t, events.VenueDisclosureRegistrationRequired, payload["sel:venueDisclosure"])
	require.Equal(t, events.AttendanceModeMixed, payload["eventAttendanceMode"])
	require.Equal(t, map[string]any{
		"@type": "PostalAddress", "addressLocality": "Toronto", "addressRegion": "ON", "addressCountry": "CA",
	}, payload["sel:publicLocality"])
	require.Equal(t, []any{map[string]any{"@type": "Offer", "url": schemaRegistration}}, payload["offers"])
}

func assertGatedOnlineEvent(t *testing.T, payload map[string]any) {
	t.Helper()
	require.Equal(t, events.VirtualLocationDisclosureRegistrationRequired, payload["sel:virtualLocationDisclosure"])
	require.Equal(t, events.AttendanceModeOnline, payload["eventAttendanceMode"])
	require.Equal(t, []any{map[string]any{"@type": "Offer", "url": schemaRegistration}}, payload["offers"])
	require.NotContains(t, payload, "location")
	require.NotContains(t, payload, "sel:venueDisclosure")
	require.NotContains(t, payload, "sel:publicLocality")
}

type schemaEventsRepo struct {
	events.Repository
	t *testing.T
}

func schemaEvent() events.Event {
	return events.Event{
		ULID: schemaTestID, Name: "Public event", LifecycleState: "published",
		Occurrences: []events.Occurrence{{StartTime: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), IsAllDay: true}},
		Description: "Concert", PublicURL: "https://test.example/concert", Synthetic: true,
		ImageURL:         "https://test.example/concert.jpg",
		PrimaryVenueULID: newString(schemaTestID), OrganizerID: newString(schemaTestID),
	}
}

func (r schemaEventsRepo) List(_ context.Context, filters events.Filters, _ events.Pagination) (events.ListResult, error) {
	require.True(r.t, filters.PublicOnly)
	if filters.Query == "empty" {
		return events.ListResult{}, nil
	}
	if filters.Query == "gated" {
		return events.ListResult{Events: []events.Event{schemaGatedEvent(schemaTestGatedID)}}, nil
	}
	if filters.Query == "gated online" {
		return events.ListResult{Events: []events.Event{schemaGatedOnlineEvent()}}, nil
	}
	return events.ListResult{Events: []events.Event{schemaEvent()}, NextCursor: "more"}, nil
}

func (schemaEventsRepo) GetPublicByULID(_ context.Context, id string) (*events.Event, error) {
	if id == schemaTestDeletedID {
		return nil, events.ErrNotFound
	}
	if id == schemaTestOnlineID {
		event := schemaGatedOnlineEvent()
		return &event, nil
	}
	if id == schemaTestGatedID || id == schemaTestStreamID {
		event := schemaGatedEvent(id)
		return &event, nil
	}
	event := schemaEvent()
	if id == schemaTestFallbackID {
		event.ULID = id
		event.LifecycleState = "deleted"
	}
	return &event, nil
}

func schemaGatedOnlineEvent() events.Event {
	event := schemaEvent()
	event.ULID = schemaTestOnlineID
	event.AttendanceMode = events.AttendanceModeOnline
	event.VirtualLocationDisclosure = events.VirtualLocationDisclosureRegistrationRequired
	event.Occurrences[0].TicketURL = schemaRegistration
	return event
}

func schemaGatedEvent(id string) events.Event {
	start := time.Date(2026, 12, 15, 19, 0, 0, 0, time.UTC)
	event := events.Event{
		ULID: id, Name: "Gated hybrid workshop", LifecycleState: "published",
		AttendanceMode: events.AttendanceModeMixed, VenueDisclosure: events.VenueDisclosureRegistrationRequired,
		PublicLocality: &events.PublicLocality{AddressLocality: "Toronto", AddressRegion: "ON", AddressCountry: "CA"},
		// A different occurrence at a public venue must not provide the location of this one.
		PrimaryVenueULID: newString(schemaTestID),
		Occurrences: []events.Occurrence{
			{StartTime: start, VenueWithheld: true, TicketURL: schemaRegistration},
			{StartTime: start.AddDate(0, 0, 7), VenueULID: newString(schemaTestID)},
		},
	}
	if id == schemaTestStreamID {
		event.Occurrences[0].VirtualURL = newString(schemaStream)
	}
	return event
}

func (schemaEventsRepo) GetPublicTombstoneByEventULID(_ context.Context, id string) (*events.Tombstone, error) {
	if id != schemaTestDeletedID {
		return nil, events.ErrNotFound
	}
	return &events.Tombstone{Payload: []byte(`{"@context":"https://schema.org","@type":"Event","@id":"https://test.example/events/deleted","name":"Retired event","eventStatus":"https://schema.org/EventCancelled","sel:tombstone":true,"sel:deletedAt":"2026-12-02T19:00:00Z","sel:deletionReason":"merged","sel:supersededBy":"https://test.example/events/replacement"}`)}, nil
}

type schemaPlacesRepo struct {
	places.Repository
	t *testing.T
}

func (schemaPlacesRepo) List(_ context.Context, filters places.Filters, _ places.Pagination) (places.ListResult, error) {
	if filters.Query == "empty" {
		return places.ListResult{}, nil
	}
	return places.ListResult{Places: []places.Place{schemaPlace()}, NextCursor: "more"}, nil
}

func (schemaPlacesRepo) GetByULID(_ context.Context, id string) (*places.Place, error) {
	if id == schemaTestDeletedID {
		return nil, places.ErrNotFound
	}
	place := schemaPlace()
	if id == schemaTestFallbackID {
		place.ULID = id
		place.Lifecycle = "deleted"
	}
	return &place, nil
}

func (r schemaPlacesRepo) GetTombstoneByULID(_ context.Context, id string) (*places.Tombstone, error) {
	if id != schemaTestDeletedID {
		return nil, places.ErrNotFound
	}
	payload, err := tombstones.BuildPlaceTombstonePayload(id, "Retired venue", "merged", schemaTestBase)
	require.NoError(r.t, err)
	return &places.Tombstone{Payload: payload}, nil
}

func schemaPlace() places.Place {
	lat, lng, distance := 43.65, -79.38, 1.5
	return places.Place{ULID: schemaTestID, Name: "City Hall", City: "Toronto", Latitude: &lat, Longitude: &lng, DistanceKm: &distance}
}

type schemaOrganizationsRepo struct {
	organizations.Repository
	t *testing.T
}

func (schemaOrganizationsRepo) List(_ context.Context, filters organizations.Filters, _ organizations.Pagination) (organizations.ListResult, error) {
	if filters.Query == "empty" {
		return organizations.ListResult{}, nil
	}
	return organizations.ListResult{Organizations: []organizations.Organization{schemaOrganization()}, NextCursor: "more"}, nil
}

func (schemaOrganizationsRepo) GetByULID(_ context.Context, id string) (*organizations.Organization, error) {
	if id == schemaTestDeletedID {
		return nil, organizations.ErrNotFound
	}
	org := schemaOrganization()
	if id == schemaTestFallbackID {
		org.ULID = id
		org.Lifecycle = "deleted"
	}
	return &org, nil
}

func (r schemaOrganizationsRepo) GetTombstoneByULID(_ context.Context, id string) (*organizations.Tombstone, error) {
	if id != schemaTestDeletedID {
		return nil, organizations.ErrNotFound
	}
	payload, err := tombstones.BuildOrganizationTombstonePayload(id, "Retired organization", "merged", schemaTestBase)
	require.NoError(r.t, err)
	return &organizations.Tombstone{Payload: payload}, nil
}

func schemaOrganization() organizations.Organization {
	return organizations.Organization{ULID: schemaTestID, Name: "City", LegalName: "City of Toronto", Description: "Municipality", AddressLocality: "Toronto", URL: "https://test.example/city"}
}

type schemaGeocoding struct {
	address geocoding.AddressComponents
}

func (schemaGeocoding) DefaultCountry() string { return "ca" }

func (schemaGeocoding) Geocode(context.Context, string, string) (*geocoding.GeocodeResult, error) {
	return &geocoding.GeocodeResult{Latitude: 43.65, Longitude: -79.38, DisplayName: "City Hall", Source: "cache", Cached: true}, nil
}

func (s schemaGeocoding) ReverseGeocode(_ context.Context, lat, lon float64) (*geocoding.ReverseGeocodeResult, error) {
	return &geocoding.ReverseGeocodeResult{Latitude: lat, Longitude: lon, DisplayName: "City Hall", Address: s.address}, nil
}

func newString(value string) *string { return &value }
