package api

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Togather-Foundation/server/tests/testhelpers"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"
)

func TestAPIDiscoveryUsesConfiguredNode(t *testing.T) {
	// Discovery does not query PostgreSQL. A lazy pool exercises the production
	// router wiring without a database or configured scraper startup.
	t.Setenv("SEL_API_KEY", "")
	t.Setenv("SEL_INGEST_KEY", "")
	t.Setenv("MCP_HTTP_ENABLED", "false")
	const dbURL = "postgres://user:pass@127.0.0.1:1/test"
	pool, err := pgxpool.New(t.Context(), dbURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	nodes := map[string]string{
		"staging":    "https://staging.toronto.togather.foundation/",
		"production": "https://toronto.togather.foundation",
		"custom":     "https://events.example.net:8443",
		"local":      "http://localhost:8080",
	}

	for name, baseURL := range nodes {
		t.Run(name, func(t *testing.T) {
			cfg := testhelpers.TestConfig(dbURL)
			cfg.Server.BaseURL = baseURL
			handler := NewRouter(cfg, testhelpers.TestLogger(), pool, "test", "", "", t.Context()).Handler
			node := strings.TrimRight(baseURL, "/")
			get := func(method, path string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(method, "http://untrusted.invalid"+path, nil)
				req.Header.Set("X-Forwarded-Host", "untrusted.invalid")
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				return rec
			}

			jsonSpec := get(http.MethodGet, "/api/v1/openapi.json")
			require.Equal(t, http.StatusOK, jsonSpec.Code)
			require.Equal(t, "application/json", jsonSpec.Header().Get("Content-Type"))
			require.Contains(t, jsonSpec.Header().Values("Link"), "<"+node+"/api/v1/openapi.json>; rel=\"service-desc\"; type=\"application/json\"")

			var spec struct {
				Servers []struct {
					URL       string
					Variables map[string]any
				}
				Paths map[string]json.RawMessage
			}
			require.NoError(t, json.Unmarshal(jsonSpec.Body.Bytes(), &spec))
			require.Len(t, spec.Servers, 1)
			require.Equal(t, node, spec.Servers[0].URL)
			require.Empty(t, spec.Servers[0].Variables)
			require.Contains(t, spec.Paths, "/api/v1/events")

			yamlSpec := get(http.MethodGet, "/api/v1/openapi.yaml")
			require.Equal(t, http.StatusOK, yamlSpec.Code)
			require.Equal(t, "application/x-yaml", yamlSpec.Header().Get("Content-Type"))
			asJSON, err := yaml.YAMLToJSON(yamlSpec.Body.Bytes())
			require.NoError(t, err)
			require.JSONEq(t, jsonSpec.Body.String(), string(asJSON))

			catalog := get(http.MethodGet, "/.well-known/api-catalog")
			require.Equal(t, http.StatusOK, catalog.Code)
			mediaType, params, err := mime.ParseMediaType(catalog.Header().Get("Content-Type"))
			require.NoError(t, err)
			require.Equal(t, "application/linkset+json", mediaType)
			require.Equal(t, "https://www.rfc-editor.org/info/rfc9727", params["profile"])
			const catalogJSON = `{"linkset":[{"anchor":%q,"item":[{"href":%q}]},{"anchor":%q,"service-desc":[{"href":%q,"type":"application/json"},{"href":%q,"type":"application/x-yaml"}],"service-doc":[{"href":%q,"type":"text/html"}]}]}`
			events := node + "/api/v1/events"
			require.JSONEq(t, fmt.Sprintf(catalogJSON,
				node+"/.well-known/api-catalog", events, events,
				node+"/api/v1/openapi.json", node+"/api/v1/openapi.yaml", node+"/api/docs"), catalog.Body.String())

			head := get(http.MethodHead, "/.well-known/api-catalog")
			require.Equal(t, catalog.Code, head.Code)
			require.Equal(t, "<"+node+"/.well-known/api-catalog>; rel=\"api-catalog\"", head.Header().Get("Link"))
			require.Equal(t, catalog.Header().Get("Link"), head.Header().Get("Link"))
			require.Equal(t, catalog.Header().Get("Content-Type"), head.Header().Get("Content-Type"))
			require.Equal(t, catalog.Header().Get("Content-Length"), head.Header().Get("Content-Length"))
			require.Empty(t, head.Body.String())

			post := get(http.MethodPost, "/.well-known/api-catalog")
			require.Equal(t, http.StatusMethodNotAllowed, post.Code)
			require.Equal(t, "GET, HEAD", post.Header().Get("Allow"))

			home := get(http.MethodGet, "/")
			require.Equal(t, http.StatusOK, home.Code)
			require.Contains(t, home.Body.String(), `rel="api-catalog" href="/.well-known/api-catalog"`)
		})
	}
}

func TestOpenAPIRenderingPreservesSourceDocument(t *testing.T) {
	source, err := os.ReadFile(resolveOpenAPIPath())
	require.NoError(t, err)
	sourceJSON, err := yaml.YAMLToJSON(source)
	require.NoError(t, err)

	rendered, err := loadOpenAPI("https://events.example.net")
	require.NoError(t, err)
	var before, after map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(sourceJSON, &before))
	require.NoError(t, json.Unmarshal(rendered[openAPIJSONType], &after))
	delete(before, "servers")
	delete(after, "servers")
	require.Equal(t, before, after)
}
