package api

import (
	"net/http"
	"strings"

	"github.com/Togather-Foundation/server/internal/api/problem"
	"github.com/Togather-Foundation/server/web"
)

// withRouteNotFound replaces only the mux's own 404. Installing a catch-all
// pattern would intercept wrong-method requests before the mux can send its
// 405 and Allow header.
func withRouteNotFound(mux *http.ServeMux, env string) http.Handler {
	webNotFound := web.NotFoundHandler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler, pattern := mux.Handler(r)
		if pattern != "" || r.RequestURI == "*" {
			// ServeHTTP populates named path values and handles canonical redirects.
			mux.ServeHTTP(w, r)
			return
		}
		response := &routeNotFoundWriter{
			ResponseWriter: w,
			replace: func() {
				if r.URL.Path == "/api/v1" || strings.HasPrefix(r.URL.Path, "/api/v1/") {
					problem.Write(w, r, http.StatusNotFound, "https://sel.events/problems/not-found", "Not found", nil, env,
						problem.WithDetail("No API endpoint matches this path."))
					return
				}
				webNotFound.ServeHTTP(w, r)
			},
		}
		// For an empty pattern, the mux supplies a 404, a method error, or a
		// redirect to a cleaned path. Keep the latter two responses as-is.
		handler.ServeHTTP(response, r)
	})
}

type routeNotFoundWriter struct {
	http.ResponseWriter
	replace  func()
	replaced bool
}

func (w *routeNotFoundWriter) WriteHeader(status int) {
	if status == http.StatusNotFound {
		w.replaced = true
		w.replace()
		return
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *routeNotFoundWriter) Write(body []byte) (int, error) {
	if w.replaced {
		// The replacement has already written its own response.
		return len(body), nil
	}
	return w.ResponseWriter.Write(body)
}
