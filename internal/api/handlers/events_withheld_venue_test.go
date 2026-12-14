package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/tests/testhelpers/clock"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestRegistrationGatedVenuePublicResponses(t *testing.T) {
	const (
		ulid         = "01J0KXMQZ8RPXJPN8J9Q6TK0WP"
		registration = "https://guild.host/register?event=7"
	)
	online := "https://video.example.org/watch?channel=3"
	for _, tc := range []struct {
		name       string
		attendance string
		online     *string
	}{
		{"in person", events.AttendanceModeOffline, nil},
		{"hybrid with both locations gated", events.AttendanceModeMixed, nil},
		{"hybrid with public online access", events.AttendanceModeMixed, &online},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := events.Event{
				ULID: ulid, Name: "Civic meetup", LifecycleState: "published",
				AttendanceMode: tc.attendance, VenueDisclosure: events.VenueDisclosureRegistrationRequired,
				PublicLocality: &events.PublicLocality{AddressLocality: "Toronto", AddressRegion: "ON", AddressCountry: "CA"},
				Occurrences: []events.Occurrence{
					{StartTime: clock.FutureTime(1), VenueWithheld: true, VirtualURL: tc.online, TicketURL: registration},
				},
			}
			repo := stubEventsRepo{
				listFn: func(filters events.Filters, _ events.Pagination) (events.ListResult, error) {
					require.True(t, filters.PublicOnly)
					require.Equal(t, "Toronto", filters.City)
					return events.ListResult{Events: []events.Event{event}}, nil
				},
				getFn: func(_ string) (*events.Event, error) { return &event, nil },
			}
			service := events.NewService(repo).WithGeographicBoundaryConfig(config.GeographicBoundaryConfig{Localities: []string{"Toronto"}})
			handler := NewEventsHandler(service, nil, nil, nil, nil, "test", "https://sel.example.org", zerolog.Nop())
			assertGated := func(item map[string]any) {
				t.Helper()
				require.Equal(t, tc.attendance, item["eventAttendanceMode"])
				require.Equal(t, events.VenueDisclosureRegistrationRequired, item["sel:venueDisclosure"])
				require.Equal(t, map[string]any{
					"@type": "PostalAddress", "addressLocality": "Toronto", "addressRegion": "ON", "addressCountry": "CA",
				}, item["sel:publicLocality"])
				require.Equal(t, []any{map[string]any{"@type": "Offer", "url": registration}}, item["offers"])
				if tc.online == nil {
					require.NotContains(t, item, "location")
				} else {
					require.Equal(t, map[string]any{"@type": "VirtualLocation", "url": *tc.online}, item["location"])
				}
			}

			list := httptest.NewRequest(http.MethodGet, "/api/v1/events?city=Toronto", nil)
			list.Header.Set("Accept", "application/ld+json")
			res := httptest.NewRecorder()
			handler.List(res, list)
			require.Equal(t, http.StatusOK, res.Code)
			require.Equal(t, "application/ld+json", res.Header().Get("Content-Type"))
			var response listResponse
			require.NoError(t, json.NewDecoder(res.Body).Decode(&response))
			items := response.Items.([]any)
			require.Len(t, items, 1)
			assertGated(items[0].(map[string]any))

			detail := httptest.NewRequest(http.MethodGet, "/api/v1/events/"+ulid, nil)
			detail.Header.Set("Accept", "application/ld+json")
			detail.SetPathValue("id", ulid)
			res = httptest.NewRecorder()
			handler.Get(res, detail)
			require.Equal(t, http.StatusOK, res.Code)
			var item map[string]any
			require.NoError(t, json.NewDecoder(res.Body).Decode(&item))
			assertGated(item)
			occurrences := item["subEvent"].([]any)
			require.Len(t, occurrences, 1)
			assertGated(occurrences[0].(map[string]any))
		})
	}
}
