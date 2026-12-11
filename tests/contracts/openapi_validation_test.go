package contracts_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAPIEndpointAvailable(t *testing.T) {
	env := setupTestEnv(t)

	req, err := http.NewRequest(http.MethodGet, env.Server.URL+"/api/v1/openapi.json", nil)
	require.NoError(t, err)

	resp, err := env.Server.Client().Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&payload))
	require.Equal(t, "3.1.0", payload["openapi"])
	node := strings.TrimRight(sharedConfig.Server.BaseURL, "/")
	require.Contains(t, resp.Header.Values("Link"), "<"+node+"/api/v1/openapi.json>; rel=\"service-desc\"; type=\"application/json\"")

	servers, ok := payload["servers"].([]any)
	require.True(t, ok)
	require.Len(t, servers, 1)
	server, ok := servers[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, node, server["url"])

	paths, ok := payload["paths"].(map[string]any)
	require.True(t, ok)
	// API paths carry the full /api/v1 prefix. The node also advertises public pages.
	require.Contains(t, paths, "/api/v1/events")
	require.Contains(t, paths, "/api/v1/events/{id}")
	require.Contains(t, paths, "/events")
	require.Contains(t, paths, "/events/{id}")
}
