package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/tests/testhelpers/clock"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestRegistrationGatedOnlineEventResponses(t *testing.T) {
	const (
		eventID            = "01J0KXMQZ8RPXJPN8J9Q6TK0WP"
		registration       = "https://guild.host/register/session-one"
		secondRegistration = "https://guild.host/register/session-two"
	)
	event := events.Event{
		ULID: eventID, Name: "Online workshop", LifecycleState: "published",
		AttendanceMode:            events.AttendanceModeOnline,
		VirtualLocationDisclosure: events.VirtualLocationDisclosureRegistrationRequired,
		Occurrences: []events.Occurrence{
			{StartTime: clock.FutureTime(1), TicketURL: registration},
			{StartTime: clock.FutureTime(2), TicketURL: secondRegistration},
		},
	}
	service := events.NewService(stubEventsRepo{
		listFn: func(events.Filters, events.Pagination) (events.ListResult, error) {
			return events.ListResult{Events: []events.Event{event}}, nil
		},
		getFn: func(string) (*events.Event, error) { return &event, nil },
	})
	api := NewEventsHandler(service, nil, nil, nil, nil, "test", "https://catalogue.example", zerolog.Nop())
	canonical := NewPublicPagesHandler(service, nil, nil, "test", "https://catalogue.example")

	assertGated := func(item map[string]any, ticketURL string) {
		t.Helper()
		require.Equal(t, events.AttendanceModeOnline, item["eventAttendanceMode"])
		require.Equal(t, events.VirtualLocationDisclosureRegistrationRequired, item["sel:virtualLocationDisclosure"])
		require.Equal(t, []any{map[string]any{"@type": "Offer", "url": ticketURL}}, item["offers"])
		require.NotContains(t, item, "location")
		require.NotContains(t, item, "sel:venueDisclosure")
		require.NotContains(t, item, "sel:publicLocality")
	}
	for _, tc := range []struct {
		name, path, accept string
		handler            http.HandlerFunc
	}{
		{"API list", "/api/v1/events", "application/ld+json", api.List},
		{"API detail", "/api/v1/events/" + eventID, "application/ld+json", api.Get},
		{"canonical JSON-LD", "/events/" + eventID, "application/ld+json", canonical.GetEvent},
		{"canonical Turtle", "/events/" + eventID, "text/turtle", canonical.GetEvent},
		{"canonical HTML", "/events/" + eventID, "text/html", canonical.GetEvent},
		{"list HTML", "/events", "text/html", api.ListPage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.SetPathValue("id", eventID)
			req.Header.Set("Accept", tc.accept)
			res := httptest.NewRecorder()
			tc.handler.ServeHTTP(res, req)
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			switch tc.accept {
			case "text/html":
				require.Contains(t, res.Body.String(), "Online access available after registration")
				require.Contains(t, res.Body.String(), `href="`+registration+`">Register</a>`)
				require.NotContains(t, res.Body.String(), "Address available after registration")
			case "text/turtle":
				require.Contains(t, res.Body.String(), `sel:virtualLocationDisclosure "registration_required"`)
				require.Contains(t, res.Body.String(), "schema:eventAttendanceMode <"+events.AttendanceModeOnline+">")
				require.Contains(t, res.Body.String(), "schema:url <"+registration+">")
				require.NotContains(t, res.Body.String(), "schema:location")
			default:
				var item map[string]any
				require.NoError(t, json.NewDecoder(res.Body).Decode(&item))
				if tc.name == "API list" {
					items := item["items"].([]any)
					require.Len(t, items, 1)
					item = items[0].(map[string]any)
				}
				assertGated(item, registration)
				if tc.name == "API detail" {
					occurrences := item["subEvent"].([]any)
					require.Len(t, occurrences, 2)
					assertGated(occurrences[0].(map[string]any), registration)
					assertGated(occurrences[1].(map[string]any), secondRegistration)
				}
			}
		})
	}
}
