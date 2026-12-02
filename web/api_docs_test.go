package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAPIDocsHandler(t *testing.T) {
	handler := APIDocsHandler("https://node.example/")

	tests := []struct {
		name           string
		method         string
		path           string
		expectedStatus int
		expectedType   string
	}{
		{
			name:           "GET root returns HTML quickstart",
			method:         http.MethodGet,
			path:           "/api/docs",
			expectedStatus: http.StatusOK,
			expectedType:   "text/html",
		},
		{
			name:           "GET with trailing slash returns HTML quickstart",
			method:         http.MethodGet,
			path:           "/api/docs/",
			expectedStatus: http.StatusOK,
			expectedType:   "text/html",
		},
		{
			name:           "GET JS file returns JavaScript",
			method:         http.MethodGet,
			path:           "/api/docs/scalar-standalone.js",
			expectedStatus: http.StatusOK,
			expectedType:   "text/javascript",
		},
		{
			name:           "POST not allowed",
			method:         http.MethodPost,
			path:           "/api/docs",
			expectedStatus: http.StatusMethodNotAllowed,
		},
		{
			name:           "PUT not allowed",
			method:         http.MethodPut,
			path:           "/api/docs",
			expectedStatus: http.StatusMethodNotAllowed,
		},
		{
			name:           "DELETE not allowed",
			method:         http.MethodDelete,
			path:           "/api/docs",
			expectedStatus: http.StatusMethodNotAllowed,
		},
		{
			name:           "HEAD allowed",
			method:         http.MethodHead,
			path:           "/api/docs",
			expectedStatus: http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, nil)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if rec.Code != tt.expectedStatus {
				t.Errorf("expected status %d, got %d", tt.expectedStatus, rec.Code)
			}

			if tt.expectedType != "" {
				contentType := rec.Header().Get("Content-Type")
				if !strings.HasPrefix(contentType, tt.expectedType) {
					t.Errorf("expected Content-Type to contain %q, got %q", tt.expectedType, contentType)
				}
			}

			if tt.method == http.MethodHead && rec.Body.Len() != 0 {
				t.Error("HEAD wrote a body")
			}

			// Verify cache headers for successful responses
			if rec.Code == http.StatusOK {
				cacheControl := rec.Header().Get("Cache-Control")
				if tt.path == "/api/docs/scalar-standalone.js" {
					// JS files should have long-term caching
					if cacheControl != "public, max-age=31536000, immutable" {
						t.Errorf("expected long-term cache for JS, got %q", cacheControl)
					}
				} else if tt.expectedType == "text/html" {
					// HTML should not be cached
					if cacheControl != "no-cache, must-revalidate" {
						t.Errorf("expected no-cache for HTML, got %q", cacheControl)
					}
					if csp := rec.Header().Get("Content-Security-Policy"); csp != "" {
						t.Errorf("quickstart should inherit the server's default CSP, got %q", csp)
					}
				}
			}
		})
	}
}

// TestAPIDocsHandlerContent verifies the embedded files are actually served
func TestAPIDocsHandlerContent(t *testing.T) {
	handler := APIDocsHandler("https://node.example/")

	t.Run("interactive reference contains Scalar initialization", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/docs/reference", nil)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d", rec.Code)
		}

		body := rec.Body.String()

		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "'unsafe-inline'") {
			t.Errorf("expected Scalar-specific CSP, got %q", csp)
		}

		// Verify key elements of the Scalar UI HTML
		requiredStrings := []string{
			"<!doctype html>",
			"Togather API Documentation",
			"Scalar",
			"/api/v1/openapi.json",
		}

		for _, required := range requiredStrings {
			if !strings.Contains(body, required) {
				t.Errorf("expected HTML to contain %q, but it was not found", required)
			}
		}
	})

	t.Run("scalar-standalone.js is non-empty", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/docs/scalar-standalone.js", nil)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d", rec.Code)
		}

		if rec.Body.Len() < 1000 {
			t.Errorf("expected JS file to be substantial (>1KB), got %d bytes", rec.Body.Len())
		}
	})
}

func TestQuickstartWithoutJavaScript(t *testing.T) {
	handler := APIDocsHandler("https://node.example/")
	for _, path := range []string{"/api/docs", "/api/docs.md"} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			body := rec.Body.String()
			if strings.Contains(body, "https://node.example//") || strings.Contains(body, "test data") {
				t.Error("quickstart contains an incorrect node URL or staging description")
			}
			if strings.Contains(body, "<script") || strings.Contains(body, "Scalar.createApiReference") {
				t.Error("the quickstart contains executable JavaScript")
			}
			for _, required := range []string{
				"https://staging.toronto.togather.foundation",
				"/api/v1/events?limit=1",
				"tools/call",
				"/dev/login",
				"/api/docs/reference",
				"docs/integration/mcp-server.md",
				"docs/integration/api-guide.md",
				"early alpha testing",
				"real event data",
				"accuracy is not guaranteed",
				"no production server yet",
				"https://node.example/mcp",
			} {
				if !strings.Contains(body, required) {
					t.Errorf("quickstart missing %q", required)
				}
			}
		})
	}
}
