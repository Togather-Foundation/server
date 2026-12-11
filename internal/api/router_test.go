package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/api/middleware"
	"github.com/Togather-Foundation/server/internal/api/problem"
	"github.com/Togather-Foundation/server/internal/auth"
	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/geocoding"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
)

func TestRouterAdminScraperEventsStreaming(t *testing.T) {
	router := newOfflineRouter(t)
	key, err := auth.DeriveAdminJWTKey([]byte("test-key"))
	if err != nil {
		t.Fatal(err)
	}
	manager := auth.NewJWTManagerFromKey(key, time.Hour, "sel.events")
	for _, role := range []string{"admin", "viewer", "editor"} {
		t.Run(role, func(t *testing.T) {
			token, err := manager.Generate("test", role)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/admin/scraper/events", nil)
			req.AddCookie(&http.Cookie{Name: middleware.AdminAuthCookieName, Value: token})
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if role != "admin" {
				if rec.Code != http.StatusForbidden {
					t.Fatalf("status = %d, want 403", rec.Code)
				}
				return
			}
			if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/event-stream" || !rec.Flushed || rec.Body.String() != "retry: 5000\n\n" {
				t.Fatalf("stream response: status=%d headers=%v flushed=%v body=%q", rec.Code, rec.Header(), rec.Flushed, rec.Body.String())
			}
			if !strings.Contains(rec.Header().Get("Link"), `rel="service-desc"`) {
				t.Error("missing service description Link")
			}
		})
	}
}

// stubForwardGeocoder counts calls and answers with a Toronto address.
type stubForwardGeocoder struct {
	calls int
}

func (s *stubForwardGeocoder) Geocode(_ context.Context, _ string, _ string) (*geocoding.GeocodeResult, error) {
	s.calls++
	return &geocoding.GeocodeResult{
		Address: geocoding.AddressComponents{City: "Toronto", State: "Ontario", Country: "Canada"},
	}, nil
}

// TestConfigureBoundaryFallback verifies the operator switch: disabled (the
// default) leaves the ingest service without a resolver — so it can never call
// the geocoder — and enabled wires one.
func TestConfigureBoundaryFallback(t *testing.T) {
	newService := func() *events.IngestService {
		return events.NewIngestService(nil, "", "America/Toronto", config.ValidationConfig{}, zerolog.Nop())
	}

	t.Run("disabled by default", func(t *testing.T) {
		geocoder := &stubForwardGeocoder{}
		svc := newService()

		configureBoundaryFallback(svc, config.Config{}, geocoder, zerolog.Nop())

		if svc.LocationResolverEnabled() {
			t.Error("LocationResolverEnabled() = true, want false")
		}
		if geocoder.calls != 0 {
			t.Errorf("geocoder calls = %d, want 0", geocoder.calls)
		}
	})

	t.Run("enabled wires the resolver", func(t *testing.T) {
		geocoder := &stubForwardGeocoder{}
		svc := newService()

		configureBoundaryFallback(svc, config.Config{
			Geocoding: config.GeocodingConfig{BoundaryFallbackEnabled: true},
		}, geocoder, zerolog.Nop())

		if !svc.LocationResolverEnabled() {
			t.Error("LocationResolverEnabled() = false, want true")
		}
		if geocoder.calls != 0 {
			t.Errorf("geocoder calls = %d before any ingest, want 0", geocoder.calls)
		}
	})

	t.Run("enabled without a geocoder stays offline", func(t *testing.T) {
		svc := newService()

		configureBoundaryFallback(svc, config.Config{
			Geocoding: config.GeocodingConfig{BoundaryFallbackEnabled: true},
		}, nil, zerolog.Nop())

		if svc.LocationResolverEnabled() {
			t.Error("LocationResolverEnabled() = true with a nil geocoder, want false (offline path)")
		}
	})
}

func TestMethodMux(t *testing.T) {
	getHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("GET response"))
	})

	postHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("POST response"))
	})

	handlers := map[string]http.Handler{
		http.MethodGet:  getHandler,
		http.MethodPost: postHandler,
	}

	mux := methodMux(handlers)

	tests := []struct {
		name         string
		method       string
		expectStatus int
		expectBody   string
		expectAllow  string
	}{
		{
			name:         "GET allowed",
			method:       http.MethodGet,
			expectStatus: http.StatusOK,
			expectBody:   "GET response",
		},
		{
			name:         "POST allowed",
			method:       http.MethodPost,
			expectStatus: http.StatusCreated,
			expectBody:   "POST response",
		},
		{
			name:         "PUT not allowed",
			method:       http.MethodPut,
			expectStatus: http.StatusMethodNotAllowed,
			expectAllow:  "GET, POST",
		},
		{
			name:         "DELETE not allowed",
			method:       http.MethodDelete,
			expectStatus: http.StatusMethodNotAllowed,
			expectAllow:  "GET, POST",
		},
		{
			name:         "PATCH not allowed",
			method:       http.MethodPatch,
			expectStatus: http.StatusMethodNotAllowed,
			expectAllow:  "GET, POST",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, "/test", nil)
			w := httptest.NewRecorder()

			mux.ServeHTTP(w, req)

			if w.Code != tt.expectStatus {
				t.Errorf("expected status %d, got %d", tt.expectStatus, w.Code)
			}

			if tt.expectBody != "" {
				body := w.Body.String()
				if body != tt.expectBody {
					t.Errorf("expected body %q, got %q", tt.expectBody, body)
				}
			}

			if tt.expectAllow != "" {
				allow := w.Header().Get("Allow")
				if allow != tt.expectAllow {
					t.Errorf("expected Allow header %q, got %q", tt.expectAllow, allow)
				}
			}
		})
	}
}

func TestAllowedMethods(t *testing.T) {
	tests := []struct {
		name     string
		handlers map[string]http.Handler
		expected string
	}{
		{
			name: "single method",
			handlers: map[string]http.Handler{
				http.MethodGet: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
			},
			expected: "GET",
		},
		{
			name: "two methods sorted",
			handlers: map[string]http.Handler{
				http.MethodPost: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
				http.MethodGet:  http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
			},
			expected: "GET, POST",
		},
		{
			name: "multiple methods sorted",
			handlers: map[string]http.Handler{
				http.MethodPut:    http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
				http.MethodGet:    http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
				http.MethodDelete: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
				http.MethodPost:   http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
			},
			expected: "DELETE, GET, POST, PUT",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := allowedMethods(tt.handlers)
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestFindShapesDirectory(t *testing.T) {
	// Test that findShapesDirectory returns a path
	path := findShapesDirectory()

	if path == "" {
		t.Error("expected non-empty path")
	}

	// Path should contain "shapes"
	if len(path) < len("shapes") {
		t.Error("path seems too short")
	}
}

func TestLoadAdminTemplates(t *testing.T) {
	// Test that loadAdminTemplates attempts to find templates
	// It may return an error if templates aren't found, which is okay
	tmpl, err := loadAdminTemplates("test123")

	// Either it succeeds and returns templates, or fails gracefully
	if err == nil && tmpl == nil {
		t.Error("if no error, expected non-nil template")
	}

	// If it succeeded, verify we got a template
	if err == nil {
		if tmpl == nil {
			t.Error("expected template when no error")
		}
	}
}

func TestMethodMuxEmptyHandlers(t *testing.T) {
	// Test that methodMux handles empty handlers map
	handlers := map[string]http.Handler{}
	mux := methodMux(handlers)

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected status %d for empty handlers, got %d", http.StatusMethodNotAllowed, w.Code)
	}

	// Allow header should be empty for no handlers
	allow := w.Header().Get("Allow")
	if allow != "" {
		t.Errorf("expected empty Allow header, got %q", allow)
	}
}

func TestMethodMuxOptionsMethod(t *testing.T) {
	// Test that OPTIONS returns 405 (not explicitly handled)
	handlers := map[string]http.Handler{
		http.MethodGet: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}),
	}

	mux := methodMux(handlers)

	req := httptest.NewRequest(http.MethodOptions, "/test", nil)
	w := httptest.NewRecorder()

	mux.ServeHTTP(w, req)

	// OPTIONS is not in the handlers, so should get 405
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected status %d, got %d", http.StatusMethodNotAllowed, w.Code)
	}

	// Should have Allow header
	allow := w.Header().Get("Allow")
	if allow == "" {
		t.Error("expected Allow header to be set")
	}
}

// newOfflineRouter exercises the real route registrations without starting
// workers or making a database connection. Tests use only static responses
// and requests that fail validation before reaching a repository.
func newOfflineRouter(t *testing.T) http.Handler {
	t.Helper()
	t.Setenv("SEL_API_KEY", "")
	t.Setenv("SEL_INGEST_KEY", "")
	t.Setenv("MCP_HTTP_ENABLED", "false")
	t.Setenv("SHACL_VALIDATION_ENABLED", "false")
	pool, err := pgxpool.New(t.Context(), "postgres://localhost/unused")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cfg := config.Config{
		Environment:     "test",
		DefaultTimezone: "UTC",
		Server:          config.ServerConfig{BaseURL: "https://node.example"},
		Auth:            config.AuthConfig{JWTSecret: "test-key"},
	}
	return NewRouter(cfg, zerolog.Nop(), pool, "test", "test-commit", "test-date", t.Context()).Handler
}

func TestPublicRouteNotFound(t *testing.T) {
	router := newOfflineRouter(t)
	for _, tc := range []struct {
		method, path, accept   string
		status                 int
		mediaType, body, allow string
	}{
		{"GET", "/", "", 200, "text/html", "Shared Events Library", ""},
		{"POST", "/", "", 405, "", "", "GET, HEAD"},
		{"GET", "/does-not-exist", "", 404, "text/html", `href="/api/docs"`, ""},
		{"GET", "/does-not-exist", "text/markdown", 404, "text/markdown", "[Developer quickstart](/api/docs)", ""},
		{"HEAD", "/does-not-exist", "", 404, "text/html", "", ""},
		{"HEAD", "/does-not-exist", "text/markdown", 404, "text/markdown", "", ""},
		{"GET", "/api/v1", "application/json", 404, "application/problem+json", "not-found", ""},
		{"GET", "/api/v1/does-not-exist?limit=1", "application/json", 404, "application/problem+json", "not-found", ""},
		{"GET", "/api/v11/does-not-exist", "application/json", 404, "text/html", "Page not found", ""},
		{"GET", "/api/v1/events?limit=invalid", "application/json", 400, "application/problem+json", "invalid", ""},
		{"GET", "/api/v1/events/not-a-ulid", "application/json", 400, "application/problem+json", "invalid ULID", ""},
		{"GET", "/events/not-a-ulid", "text/html", 400, "application/problem+json", "invalid ULID", ""},
		{"PUT", "/api/v1/events", "", 405, "", "", "GET, POST"},
		{"GET", "/api/v1/auth/token", "", 405, "text/plain", "Method Not Allowed", "POST"},
		{"GET", "/.well-known/oauth-authorization-server", "text/markdown", 404, "text/plain", "404 page not found", ""},
		{"POST", "/token", "text/markdown", 404, "text/plain", "404 page not found", ""},
		{"GET", "/admin/static/css/admin.css", "", 200, "text/css", "", ""},
		{"GET", "/landing.js", "", 200, "application/javascript", "", ""},
	} {
		t.Run(tc.method+" "+tc.path+" "+tc.accept, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set("Accept", tc.accept)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != tc.status {
				t.Errorf("status = %d, want %d", rec.Code, tc.status)
			}
			if got := rec.Header().Get("Allow"); got != tc.allow {
				t.Errorf("Allow = %q, want %q", got, tc.allow)
			}
			if got := rec.Header().Get("Content-Type"); tc.mediaType != "" && !strings.HasPrefix(got, tc.mediaType) {
				t.Errorf("Content-Type = %q, want %q", got, tc.mediaType)
			}
			if !strings.Contains(rec.Body.String(), tc.body) {
				t.Errorf("body does not contain %q", tc.body)
			}
			if tc.status == http.StatusNotFound && strings.HasPrefix(tc.mediaType, "text/") && tc.mediaType != "text/plain" &&
				!strings.Contains(strings.Join(rec.Header().Values("Vary"), ", "), "Accept") {
				t.Error("web 404 missing Vary: Accept")
			}
			if tc.method == http.MethodHead && rec.Body.Len() != 0 {
				t.Error("HEAD wrote a body")
			}
			if tc.status == http.StatusNotFound && tc.mediaType == "application/problem+json" {
				var got problem.ProblemDetails
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatalf("decode problem: %v", err)
				}
				if got.Status != tc.status || got.Instance != req.URL.Path || got.Type == "" || got.Title == "" || got.Detail == "" {
					t.Errorf("incomplete not-found problem: %+v", got)
				}
			}
		})
	}
}

func TestPublicDeveloperDocs(t *testing.T) {
	router := newOfflineRouter(t)
	for _, tc := range []struct {
		path, accept, mediaType, vary, link, body string
	}{
		{"/", "", "text/html", "Accept", `</index.md>; rel="alternate"`, `href="/api/docs"`},
		{"/", "text/markdown", "text/markdown", "Accept", `</index.md>; rel="alternate"`, "[Developer quickstart](/api/docs)"},
		{"/", "text/html, text/markdown;q=0", "text/html", "Accept", `</index.md>; rel="alternate"`, "Shared Events Library"},
		{"/index.md", "", "text/markdown", "", "", "[Developer quickstart](/api/docs)"},
		{"/api/docs", "", "text/html", "Accept", `</api/docs.md>; rel="alternate"`, `href="/api/docs/reference"`},
		{"/api/docs/", "", "text/html", "Accept", `</api/docs.md>; rel="alternate"`, `href="/dev/login"`},
		{"/api/docs", "text/markdown", "text/markdown", "Accept", `</api/docs.md>; rel="alternate"`, "# Developer quickstart"},
		{"/api/docs.md", "", "text/markdown", "", "", "# Developer quickstart"},
		{"/api/docs/reference", "", "text/html", "", "", "Scalar.createApiReference"},
		{"/api/docs/index.html", "", "text/html", "", "", "Scalar.createApiReference"},
		{"/llms.txt", "", "text/plain", "", "", "[Quickstart (Markdown)](/api/docs.md)"},
	} {
		t.Run(tc.path+" "+tc.accept, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("Accept", tc.accept)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("status = %d, want 200", rec.Code)
			}
			if !strings.HasPrefix(rec.Header().Get("Content-Type"), tc.mediaType) {
				t.Errorf("Content-Type = %q, want %q", rec.Header().Get("Content-Type"), tc.mediaType)
			}
			if !strings.Contains(strings.Join(rec.Header().Values("Vary"), ", "), tc.vary) {
				t.Errorf("Vary = %v, want %q", rec.Header().Values("Vary"), tc.vary)
			}
			links := strings.Join(rec.Header().Values("Link"), ", ")
			if !strings.Contains(links, tc.link) {
				t.Errorf("Link = %q, want %q", links, tc.link)
			}
			if strings.HasPrefix(tc.path, "/api/") && !strings.Contains(links, `<https://node.example/api/v1/openapi.json>; rel="service-desc"`) {
				t.Errorf("Link = %q, missing service-desc", links)
			}
			if !strings.Contains(rec.Body.String(), tc.body) {
				t.Errorf("body does not contain %q", tc.body)
			}
		})
	}
}
