package middleware

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestNegotiatedContentType_Defaults(t *testing.T) {
	if got := NegotiatedContentType(nil); got != contentJSON {
		t.Fatalf("expected %s, got %s", contentJSON, got)
	}

	req := httptest.NewRequest(http.MethodGet, "http://example.com/resource", nil)
	if got := NegotiatedContentType(req); got != contentJSON {
		t.Fatalf("expected %s, got %s", contentJSON, got)
	}
}

func TestContentNegotiation_FormatOverride(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://example.com/resource?format=html", nil)
	if got := negotiateContentType(req); got != contentHTML {
		t.Fatalf("expected %s, got %s", contentHTML, got)
	}
}

func TestContentNegotiation_AcceptHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://example.com/resource", nil)
	req.Header.Set("Accept", "text/html;q=0.5, application/ld+json;q=0.9")
	if got := negotiateContentType(req); got != contentJSONLD {
		t.Fatalf("expected %s, got %s", contentJSONLD, got)
	}
}

func TestContentNegotiation_Wildcard(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://example.com/resource", nil)
	req.Header.Set("Accept", "*/*")
	if got := negotiateContentType(req); got != contentJSON {
		t.Fatalf("expected %s, got %s", contentJSON, got)
	}
}

func TestContentNegotiation_MiddlewareSetsContext(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://example.com/resource", nil)
	req.Header.Set("Accept", "text/turtle")
	res := httptest.NewRecorder()
	res.Header().Set("Vary", "Origin")

	handler := ContentNegotiation(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := NegotiatedContentType(r); got != contentTurtle {
			t.Fatalf("expected %s, got %s", contentTurtle, got)
		}
		w.WriteHeader(http.StatusOK)
	}))

	handler.ServeHTTP(res, req)
	if vary := res.Result().Header.Values("Vary"); !slices.Equal(vary, []string{"Origin", "Accept"}) {
		t.Fatalf("expected Vary to include Origin and Accept, got %q", vary)
	}
}

func TestContentNegotiation_CalendarAcceptHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://example.com/resource", nil)
	req.Header.Set("Accept", "text/calendar")
	if got := negotiateContentType(req); got != contentCalendar {
		t.Fatalf("expected %s, got %s", contentCalendar, got)
	}
}

func TestContentNegotiation_CalendarWithCharset(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://example.com/resource", nil)
	req.Header.Set("Accept", "text/calendar; charset=utf-8")
	if got := negotiateContentType(req); got != contentCalendar {
		t.Fatalf("expected %s, got %s", contentCalendar, got)
	}
}

func TestContentNegotiation_CalendarWinsOverJSON(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://example.com/resource", nil)
	req.Header.Set("Accept", "text/calendar, application/json;q=0.9")
	if got := negotiateContentType(req); got != contentCalendar {
		t.Fatalf("expected %s, got %s", contentCalendar, got)
	}
}

func TestContentNegotiation_JSONWinsOverLowerQCalendar(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://example.com/resource", nil)
	req.Header.Set("Accept", "application/json, text/calendar;q=0.5")
	if got := negotiateContentType(req); got != contentJSONLD {
		t.Fatalf("expected %s, got %s", contentJSONLD, got)
	}
}
