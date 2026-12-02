package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Togather-Foundation/server/internal/api/middleware"
	"github.com/Togather-Foundation/server/internal/auth"
	"github.com/Togather-Foundation/server/internal/config"
	"github.com/rs/zerolog"
	"golang.org/x/crypto/bcrypt"
)

// A rate-limited (429) public read must still carry CORS headers, otherwise a
// cross-origin page (e.g. file:// with Origin: null) cannot read the status or
// Retry-After and just sees an opaque network error.
func TestGlobalMiddleware_RateLimited429CarriesCORSHeaders(t *testing.T) {
	cfg := config.Config{
		CORS:      config.CORSConfig{AllowedOrigins: []string{"https://sel.events"}, PublicReadsOpen: true},
		RateLimit: config.RateLimitConfig{PublicPerMinute: 2},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/events", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := applyGlobalMiddleware(mux, cfg, zerolog.Nop(), false)

	var last *httptest.ResponseRecorder
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/events", nil)
		req.RemoteAddr = "203.0.113.7:4444"
		req.Header.Set("Origin", "null")
		last = httptest.NewRecorder()
		handler.ServeHTTP(last, req)
	}

	if last.Code != http.StatusTooManyRequests {
		t.Fatalf("third request status = %d, want 429", last.Code)
	}
	if got := last.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("429 Allow-Origin = %q, want *", got)
	}
	assertQuotaHeadersExposed(t, last)
	if got := last.Header().Get("Retry-After"); got == "" {
		t.Error("429 missing Retry-After")
	}
}

func TestGlobalMiddleware_PreflightNotRateLimited(t *testing.T) {
	cfg := config.Config{
		CORS:      config.CORSConfig{PublicReadsOpen: true},
		RateLimit: config.RateLimitConfig{PublicPerMinute: 1},
	}
	handler := applyGlobalMiddleware(http.NewServeMux(), cfg, zerolog.Nop(), false)

	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodOptions, "/api/v1/events", nil)
		req.RemoteAddr = "203.0.113.7:4444"
		req.Header.Set("Origin", "null")
		req.Header.Set("Access-Control-Request-Method", "GET")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("preflight %d status = %d, want 204 (preflights must not burn the rate limit)", i, rec.Code)
		}
	}
}

func assertQuotaHeadersExposed(t *testing.T, res *httptest.ResponseRecorder) {
	t.Helper()
	exposed := strings.Split(res.Header().Get("Access-Control-Expose-Headers"), ", ")
	for _, header := range []string{"Retry-After", "X-RateLimit-Limit", "X-RateLimit-Remaining", "X-RateLimit-Reset"} {
		if !slices.Contains(exposed, header) {
			t.Errorf("CORS did not expose %s: %v", header, exposed)
		}
	}
}

type quotaTestKeyStore struct {
	key     *auth.APIKey
	lookups int
}

func (s *quotaTestKeyStore) LookupByPrefix(_ context.Context, prefix string) (*auth.APIKey, error) {
	s.lookups++
	if prefix == s.key.Prefix {
		return s.key, nil
	}
	return nil, nil
}

func (s *quotaTestKeyStore) UpdateLastUsed(context.Context, string) error { return nil }

func TestGlobalMiddleware_EnforcesIPBudgetBeforeRESTAuth(t *testing.T) {
	const testKey = "sel_test_example"
	hash, err := bcrypt.GenerateFromPassword([]byte(testKey), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	store := &quotaTestKeyStore{key: &auth.APIKey{
		Prefix:      testKey[:8],
		Hash:        string(hash),
		HashVersion: auth.HashVersionBcrypt,
		IsActive:    true,
	}}
	cfg := config.Config{
		CORS:      config.CORSConfig{AllowedOrigins: []string{"https://sel.events"}, PublicReadsOpen: true},
		RateLimit: config.RateLimitConfig{PublicPerMinute: 2, AgentPerMinute: 300},
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux := http.NewServeMux()
	mux.Handle("/api/v1/events", methodMux(map[string]http.Handler{
		http.MethodGet:  ok,
		http.MethodPost: middleware.AgentAuth(store)(middleware.WithRateLimitTierHandler(middleware.TierAgent)(ok)),
	}))
	handler := applyGlobalMiddleware(mux, cfg, zerolog.Nop(), false)

	for _, tt := range []struct {
		name      string
		method    string
		address   string
		token     string
		status    int
		remaining string
		lookups   int
	}{
		{"anonymous read", http.MethodGet, "203.0.113.1:1234", "", 200, "1", 0},
		{"authenticated write", http.MethodPost, "203.0.113.1:1234", testKey, 200, "0", 1},
		{"denied before invalid key lookup", http.MethodPost, "203.0.113.1:1234", "sel_test_invalid", 429, "0", 1},
		{"invalid key on another IP", http.MethodPost, "203.0.113.2:1234", "sel_test_invalid", 401, "1", 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, "/api/v1/events", nil)
			req.RemoteAddr = tt.address
			req.Header.Set("Origin", "https://sel.events")
			if tt.token != "" {
				req.Header.Set("Authorization", "Bearer "+tt.token)
			}
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != tt.status || store.lookups != tt.lookups {
				t.Fatalf("status/lookups = %d/%d, want %d/%d", res.Code, store.lookups, tt.status, tt.lookups)
			}
			if limit := res.Header().Get("X-RateLimit-Limit"); limit != "2" {
				t.Errorf("quota capacity = %q, want 2", limit)
			}
			if remaining := res.Header().Get("X-RateLimit-Remaining"); remaining != tt.remaining {
				t.Errorf("quota remaining = %q, want %q", remaining, tt.remaining)
			}
			assertQuotaHeadersExposed(t, res)
		})
	}
}
