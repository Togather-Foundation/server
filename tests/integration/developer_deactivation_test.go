package integration

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Togather-Foundation/server/internal/api/middleware"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestAdminDeveloperUpdateRevokesAuthority(t *testing.T) {
	env := setupTestEnv(t)
	const password = "test-password"
	insertAdminUser(t, env, "admin", password, "admin@example.com", "admin")
	adminToken := adminLogin(t, env, "admin", password)

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	var developerID string
	require.NoError(t, env.Pool.QueryRow(env.Context,
		`INSERT INTO developers (email, name, password_hash)
		VALUES ('developer@example.com', 'Developer', $1) RETURNING id`, string(hash)).Scan(&developerID))

	request := func(method, path, body, token string, cookie *http.Cookie, status int) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(env.Context, method, env.Server.URL+path, strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := env.Server.Client().Do(req)
		require.NoError(t, err)
		t.Cleanup(func() { _ = resp.Body.Close() })
		require.Equal(t, status, resp.StatusCode, "%s %s", method, path)
		return resp
	}

	signIn := func() *http.Cookie {
		t.Helper()
		resp := request(http.MethodPost, "/api/v1/dev/login",
			`{"email":"developer@example.com","password":"test-password"}`, "", nil, http.StatusOK)
		for _, cookie := range resp.Cookies() {
			if cookie.Name == middleware.DevAuthCookieName {
				return cookie
			}
		}
		t.Fatal("developer login did not issue a session cookie")
		return nil
	}

	const keysPath = "/api/v1/dev/api-keys"
	oldSession := signIn()
	resp := request(http.MethodPost, keysPath, `{"name":"Before deactivation"}`, "", oldSession, http.StatusCreated)
	var oldKey struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&oldKey))

	adminPath := "/api/v1/admin/developers/" + developerID
	request(http.MethodPut, adminPath, `{"is_active":false}`, adminToken, nil, http.StatusOK)
	var keyActive bool
	require.NoError(t, env.Pool.QueryRow(env.Context,
		`SELECT is_active FROM api_keys WHERE id = $1`, oldKey.ID).Scan(&keyActive))
	require.False(t, keyActive)
	request(http.MethodPost, keysPath, `{"name":"While inactive"}`, "", oldSession, http.StatusUnauthorized)

	request(http.MethodPut, adminPath, `{"is_active":true}`, adminToken, nil, http.StatusOK)
	request(http.MethodGet, keysPath, "", "", oldSession, http.StatusUnauthorized)
	request(http.MethodPost, keysPath, `{"name":"After reactivation"}`, "", signIn(), http.StatusCreated)

	var activeKeys, totalKeys int
	require.NoError(t, env.Pool.QueryRow(env.Context,
		`SELECT count(*) FILTER (WHERE is_active), count(*) FROM api_keys WHERE developer_id = $1`,
		developerID).Scan(&activeKeys, &totalKeys))
	require.Equal(t, 1, activeKeys)
	require.Equal(t, 2, totalKeys)
}
