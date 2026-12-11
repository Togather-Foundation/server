package contracts_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/scraper"
	"github.com/Togather-Foundation/server/tests/testhelpers"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestEventAttributionPublication(t *testing.T) {
	env := setupTestEnv(t)
	key := insertAPIKey(t, env, "attribution-contract")
	for _, tt := range []struct {
		name, venue, license, licenseURL, credit string
	}{
		{
			// Name and venue adapted from the City's Festivals & Events dataset.
			// Use a future fixture date to exercise the upcoming listing.
			"Winter Crafts & Cozy Treats: Holiday Season at Scarborough Museum", "Scarborough Museum", "OGL-Toronto",
			"https://open.toronto.ca/open-data-licence/",
			"Contains information licensed under the Open Government Licence – Toronto.",
		},
		{
			"Creative Commons Arts Exhibition", "Community Arts Centre", "CC-BY-4.0",
			"https://creativecommons.org/licenses/by/4.0/",
			"Event listing by Community Arts. Date adapted for this fixture.",
		},
	} {
		t.Run(tt.license, func(t *testing.T) {
			source := scraper.SourceConfig{
				Name:            "Creative Commons sample",
				URL:             "https://source.testevent.invalid/arts-exhibition",
				License:         tt.license,
				AttributionText: tt.credit,
				AttributionURL:  "https://source.testevent.invalid/arts-exhibition",
			}
			if tt.license == "OGL-Toronto" {
				var err error
				source, err = scraper.LoadSourceConfig(filepath.Join(testhelpers.ProjectRoot(t), "configs", "sources", "city-of-toronto-events.yaml"), zerolog.Nop())
				require.NoError(t, err)
			}
			payload, err := scraper.NormalizeRawEvent(scraper.RawEvent{
				Name:         tt.name,
				Location:     tt.venue,
				Description:  "Complete event information for the attribution publication contract test.",
				Image:        "https://img.testevent.invalid/arts-exhibition.jpg",
				StartDate:    testhelpers.FutureTime(45).Format(time.RFC3339),
				OccurrenceID: "licensing-contract-sample",
			}, source, time.Now())
			require.NoError(t, err)
			payload.Location.AddressLocality = "Toronto"
			payload.Location.AddressRegion = "ON"
			payload.Organizer = &events.OrganizationInput{Name: "Community Arts"}
			body, err := json.Marshal(payload)
			require.NoError(t, err)
			req, err := http.NewRequest(http.MethodPost, env.Server.URL+"/api/v1/events", bytes.NewReader(body))
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer "+key)
			req.Header.Set("Content-Type", "application/ld+json")
			resp, err := env.Server.Client().Do(req)
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			require.Equal(t, http.StatusCreated, resp.StatusCode)
			var created map[string]any
			require.NoError(t, json.NewDecoder(resp.Body).Decode(&created))
			eventID := eventIDFromPayload(created)
			require.NotEmpty(t, eventID)

			req, err = http.NewRequest(http.MethodGet, env.Server.URL+"/api/v1/events/"+eventID, nil)
			require.NoError(t, err)
			req.Header.Set("Accept", "application/ld+json")
			resp, err = env.Server.Client().Do(req)
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			require.Equal(t, http.StatusOK, resp.StatusCode)
			var event map[string]any
			require.NoError(t, json.NewDecoder(resp.Body).Decode(&event))
			require.Equal(t, tt.licenseURL, event["license"])
			require.Equal(t, "attribution_required", event["sel:licenseStatus"])
			credits, ok := event["sel:attributions"].([]any)
			require.True(t, ok)
			require.Len(t, credits, 1)
			credit, ok := credits[0].(map[string]any)
			require.True(t, ok)
			require.Equal(t, tt.credit, credit["sel:attributionText"])
			require.Equal(t, source.AttributionURL, credit["sel:attributionURL"])

			for _, path := range []string{"/events", "/events/" + eventID} {
				resp, err := env.Server.Client().Get(env.Server.URL + path)
				require.NoError(t, err)
				html, err := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, resp.StatusCode, path)
				require.Contains(t, string(html), tt.credit, path)
				require.Contains(t, string(html), tt.licenseURL, path)
			}
		})
	}
}
