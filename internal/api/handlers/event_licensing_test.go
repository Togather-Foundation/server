package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/provenance"
	"github.com/Togather-Foundation/server/internal/jsonld/schema"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestPublicEventAttributionRepresentations(t *testing.T) {
	const (
		ulid           = "01J0KXMQZ8RPXJPN8J9Q6TK0WP"
		torontoNotice  = "Contains information licensed under the Open Government Licence – Toronto."
		torontoLicence = "https://open.toronto.ca/open-data-licence/"
		ccbyLicence    = "https://creativecommons.org/licenses/by/4.0/"
		ccbyNotice     = "Credit to <publisher>"
	)
	event := events.Event{
		ULID: ulid, Name: "Community festival", LifecycleState: "published",
		LicenseStatus: "mixed",
		Attributions: []events.LicenseAttribution{
			{License: "OGL-Toronto", LicenseURL: torontoLicence, AttributionText: torontoNotice},
			{License: "CC-BY-4.0", LicenseURL: ccbyLicence, AttributionText: ccbyNotice,
				AttributionURL: "https://example.org/credits"},
		},
	}

	service := events.NewService(stubEventsRepo{
		listFn: func(events.Filters, events.Pagination) (events.ListResult, error) {
			return events.ListResult{Events: []events.Event{event}, NextCursor: "next"}, nil
		},
		getFn: func(string) (*events.Event, error) { return &event, nil },
	})
	api := NewEventsHandler(service, nil, nil, nil, nil, "test", "https://example.org", zerolog.Nop())
	canonical := NewPublicPagesHandler(service, nil, nil, "test", "https://example.org")

	for _, tc := range []struct {
		name, path, accept string
		handler            http.HandlerFunc
	}{
		{"API list", "/api/v1/events", "application/ld+json", api.List},
		{"API list JSON alias", "/api/v1/events", "application/json", api.List},
		{"API detail", "/api/v1/events/" + ulid, "application/ld+json", api.Get},
		{"API detail JSON alias", "/api/v1/events/" + ulid, "application/json", api.Get},
		{"canonical detail JSON-LD", "/events/" + ulid, "application/ld+json", canonical.GetEvent},
		{"canonical detail Turtle", "/events/" + ulid, "text/turtle", canonical.GetEvent},
		{"canonical detail HTML", "/events/" + ulid, "text/html", canonical.GetEvent},
		{"list HTML", "/events?q=festival", "text/html", api.ListPage},
		{"list JSON-LD", "/events", "application/ld+json", api.ListPage},
		{"list JSON alias", "/events", "application/json", api.ListPage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.SetPathValue("id", ulid)
			req.Header.Set("Accept", tc.accept)
			rec := httptest.NewRecorder()
			tc.handler.ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Contains(t, rec.Header().Get("Content-Type"), tc.accept)
			body := rec.Body.String()

			switch tc.accept {
			case "text/html":
				_, body, _ = strings.Cut(body, "<body>")
				require.Contains(t, body, torontoNotice)
				require.Contains(t, body, `href="https://open.toronto.ca/open-data-licence/"`)
				require.Contains(t, body, `href="https://creativecommons.org/licenses/by/4.0/"`)
				require.Contains(t, body, "Credit to &lt;publisher&gt;")
				require.Contains(t, body, `href="https://example.org/credits"`)
				if tc.name == "list HTML" {
					require.Contains(t, body, "?after=next&amp;q=festival")
				}
			case "text/turtle":
				require.Contains(t, body, `sel:attributions [`)
				require.Contains(t, body, `sel:attributionText "Contains information licensed under the Open Government Licence – Toronto."`)
				require.Contains(t, body, `sel:attributionText "Credit to <publisher>"`)
				require.NotContains(t, body, "publicdomain/zero")
			default:
				var payload map[string]any
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
				if items, ok := payload["items"].([]any); ok {
					require.Len(t, items, 1)
					payload = items[0].(map[string]any)
				}
				require.NotContains(t, payload, "license")
				require.Equal(t, "mixed", payload["sel:licenseStatus"])
				credits := payload["sel:attributions"].([]any)
				require.Len(t, credits, 2)
				require.Equal(t, map[string]any{"sel:licenseId": "OGL-Toronto", "license": torontoLicence,
					"sel:attributionText": torontoNotice}, credits[0])
				require.Equal(t, map[string]any{"sel:licenseId": "CC-BY-4.0", "license": ccbyLicence,
					"sel:attributionText": ccbyNotice, "sel:attributionURL": "https://example.org/credits"}, credits[1])
			}
		})
	}
}

func TestProvenanceUsesEventContributionTerms(t *testing.T) {
	const (
		feed    = "https://example.org/events"
		cc0     = "https://creativecommons.org/publicdomain/zero/1.0/"
		ccby    = "https://creativecommons.org/licenses/by/4.0/"
		toronto = "https://open.toronto.ca/open-data-licence/"
	)
	sources := []provenance.EventSourceAttribution{
		{SourceID: "feed", SourceName: "Feed", SourceURL: feed + "/", LicenseURL: cc0},
		{SourceID: "other", SourceName: "Other", SourceURL: "https://example.org/other", LicenseURL: cc0},
	}
	credits := []schema.EventAttribution{
		{SourceURL: feed, LicenseID: "CC-BY-4.0", LicenseURL: ccby, AttributionText: "Credit to publisher"},
	}
	fields := []provenance.FieldProvenanceInfo{
		{FieldPath: "/name", SourceID: "feed", LicenseURL: cc0},
	}
	byURL := sourceCreditsByURL(credits)
	projected := buildSourcesPayload(sources, byURL, false)
	require.Equal(t, ccby, projected[0]["license"])
	require.Equal(t, credits, projected[0]["sel:attributions"])
	require.NotContains(t, projected[1], "license")
	field := buildFieldProvenancePayload(fields, sourceCreditsByID(sources, byURL), false)["name"].(map[string]any)
	require.Equal(t, ccby, field["source"].(map[string]any)["license"])

	credits = append(credits, schema.EventAttribution{
		SourceURL: feed, LicenseID: "OGL-Toronto", LicenseURL: toronto, AttributionText: "Credit to Toronto",
	})
	projected = buildSourcesPayload(sources, sourceCreditsByURL(credits), false)
	require.NotContains(t, projected[0], "license")
	require.Equal(t, credits, projected[0]["sel:attributions"])
}
