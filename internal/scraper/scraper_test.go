package scraper

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/rs/zerolog"
)

func TestSourceURLFailures(t *testing.T) {
	for _, tier := range []int{0, 1} {
		for _, tc := range []struct {
			name      string
			urls      []string
			wantError bool
		}{
			{"all fail", []string{"https://example.com/fail", "https://example.com/fail2"}, true},
			{"empty success", []string{"https://example.com/empty"}, false},
			{"partial success", []string{"https://example.com/fail", "https://example.com/empty"}, false},
		} {
			t.Run(fmt.Sprintf("tier%d/%s", tier, tc.name), func(t *testing.T) {
				transport := icsTestTransport(func(r *http.Request) (*http.Response, error) {
					if strings.Contains(r.URL.Path, "fail") {
						return nil, errors.New("fixture fetch failure")
					}
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/html"}}, Body: io.NopCloser(strings.NewReader("<html><body></body></html>")), Request: r}, nil
				})
				s := NewScraper(nil, nil, zerolog.Nop())
				cfg := SourceConfig{Name: "fixture", URLs: tc.urls, Tier: tier, Selectors: SelectorConfig{EventList: ".event", Name: ".name"}}
				opts := ScrapeOptions{DryRun: true, Transport: transport, RateLimitMs: 1}
				var result ScrapeResult
				var err error
				if tier == 0 {
					result, err = s.scrapeTier0(t.Context(), cfg, opts)
				} else {
					result, err = s.scrapeTier1(t.Context(), cfg, opts)
				}
				if err != nil {
					t.Fatal(err)
				}
				if (result.Error != nil) != tc.wantError {
					t.Fatalf("result.Error = %v, want error %v", result.Error, tc.wantError)
				}
			})
		}
	}
}

// testPastEventGrace disables the past-event guard for legacy fixtures whose
// dates are fixed in the past. Guard behaviour is covered by past_event_test.go.
const testPastEventGrace = 100 * 365 * 24 * time.Hour

func TestApplyBoundaryLocationResult(t *testing.T) {
	t.Run("copies counts and appends an unresolved warning", func(t *testing.T) {
		result := &ScrapeResult{SourceName: "feed"}
		applyBoundaryLocationResult(result, IngestResult{
			LocationResolved:   2,
			LocationUnresolved: 3,
			LocationSkipped:    1,
		})

		if result.LocationResolved != 2 || result.LocationUnresolved != 3 || result.LocationSkipped != 1 {
			t.Errorf("counts = %d/%d/%d, want 2/3/1",
				result.LocationResolved, result.LocationUnresolved, result.LocationSkipped)
		}
		if len(result.QualityWarnings) != 1 {
			t.Fatalf("QualityWarnings = %v, want one entry", result.QualityWarnings)
		}
		want := "location_unresolved: 3 event(s) could not be placed by the boundary geocoder"
		if result.QualityWarnings[0] != want {
			t.Errorf("warning = %q, want %q", result.QualityWarnings[0], want)
		}
	})

	t.Run("no warning when nothing is unresolved", func(t *testing.T) {
		result := &ScrapeResult{SourceName: "feed"}
		applyBoundaryLocationResult(result, IngestResult{LocationResolved: 4})
		if len(result.QualityWarnings) != 0 {
			t.Errorf("QualityWarnings = %v, want none", result.QualityWarnings)
		}
	})

	t.Run("nil result is safe", func(t *testing.T) {
		applyBoundaryLocationResult(nil, IngestResult{LocationUnresolved: 1})
	})
}

func TestLocationRunMetadata(t *testing.T) {
	if got := locationRunMetadata(ScrapeResult{}); got != nil {
		t.Errorf("locationRunMetadata(zero) = %v, want nil", got)
	}

	got := locationRunMetadata(ScrapeResult{LocationResolved: 1, LocationUnresolved: 2, LocationSkipped: 3})
	want := map[string]int{
		"location_resolved":   1,
		"location_unresolved": 2,
		"location_skipped":    3,
	}
	if len(got) != len(want) {
		t.Fatalf("metadata = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("metadata[%q] = %d, want %d", k, got[k], v)
		}
	}
}

// newTestScraper builds a Scraper with a real IngestClient pointing at
// baseURL. queries is nil — DB tracking is skipped.
func newTestScraper(t *testing.T, ingestBaseURL string) *Scraper {
	t.Helper()
	client := NewIngestClient(ingestBaseURL, "test-api-key")
	logger := zerolog.Nop()
	s := NewScraper(client, nil, logger)
	s.SetPastEventGrace(testPastEventGrace)
	return s
}

// serveFile starts an httptest server that serves the given testdata file at
// every path and also responds 404 to /robots.txt so the robots check passes.
func serveFile(t *testing.T, filename string) *httptest.Server {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", filename))
	if err != nil {
		t.Fatalf("reading testdata/%s: %v", filename, err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// newMockIngestServer starts an httptest server that simulates the async
// batch ingest API: POST /api/v1/events:batch returns 202 with a status_url,
// and GET /api/v1/batch-status/test-batch returns the completed result.
// It records whether the batch POST was called.
func newMockIngestServer(t *testing.T, called *bool) *httptest.Server {
	t.Helper()
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/events:batch":
			if called != nil {
				*called = true
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"batch_id":   "test-batch",
				"status":     "processing",
				"status_url": srvURL + "/api/v1/batch-status/test-batch",
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/batch-status/test-batch":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"batch_id":   "test-batch",
				"status":     "completed",
				"created":    1,
				"duplicates": 0,
				"failed":     0,
			})

		default:
			t.Errorf("mock ingest: unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	// Capture the URL after the server is created.
	srvURL = srv.URL
	t.Cleanup(srv.Close)
	return srv
}

// TestScrapeURL_SingleEvent verifies that a page with one JSON-LD event is
// found and dry-run submitted.
func TestScrapeURL_SingleEvent(t *testing.T) {
	pageSrv := serveFile(t, "single_event.html")
	scraper := newTestScraper(t, "http://unused")

	result, err := scraper.ScrapeURL(t.Context(), pageSrv.URL+"/events", ScrapeOptions{DryRun: true})
	if err != nil {
		t.Fatalf("ScrapeURL returned error: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("result.Error = %v, want nil", result.Error)
	}
	if result.EventsFound != 1 {
		t.Errorf("EventsFound = %d, want 1", result.EventsFound)
	}
	if result.EventsSubmitted != 1 {
		t.Errorf("EventsSubmitted = %d, want 1", result.EventsSubmitted)
	}
}

// TestScrapeURL_NoJSONLD verifies that a page with no JSON-LD yields zero events
// and no error.
func TestScrapeURL_NoJSONLD(t *testing.T) {
	pageSrv := serveFile(t, "no_jsonld.html")
	scraper := newTestScraper(t, "http://unused")

	result, err := scraper.ScrapeURL(t.Context(), pageSrv.URL+"/events", ScrapeOptions{DryRun: true})
	if err != nil {
		t.Fatalf("ScrapeURL returned error: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("result.Error = %v, want nil", result.Error)
	}
	if result.EventsFound != 0 {
		t.Errorf("EventsFound = %d, want 0", result.EventsFound)
	}
}

// TestScrapeURL_WithLimit verifies that Limit caps the number of events
// submitted while EventsFound still reflects all events on the page.
func TestScrapeURL_WithLimit(t *testing.T) {
	// graph_events.html contains 2 valid events.
	pageSrv := serveFile(t, "graph_events.html")
	scraper := newTestScraper(t, "http://unused")

	result, err := scraper.ScrapeURL(t.Context(), pageSrv.URL+"/events", ScrapeOptions{
		DryRun: true,
		Limit:  1,
	})
	if err != nil {
		t.Fatalf("ScrapeURL returned error: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("result.Error = %v, want nil", result.Error)
	}
	if result.EventsFound != 2 {
		t.Errorf("EventsFound = %d, want 2", result.EventsFound)
	}
	if result.EventsSubmitted != 1 {
		t.Errorf("EventsSubmitted = %d, want 1 (limit applied)", result.EventsSubmitted)
	}
}

// TestScrapeURL_IngestSubmits verifies that a non-dry-run scrape actually POSTs
// to the ingest endpoint.
func TestScrapeURL_IngestSubmits(t *testing.T) {
	pageSrv := serveFile(t, "single_event.html")

	var ingestCalled bool
	ingestSrv := newMockIngestServer(t, &ingestCalled)

	scraper := newTestScraper(t, ingestSrv.URL)

	result, err := scraper.ScrapeURL(t.Context(), pageSrv.URL+"/events", ScrapeOptions{DryRun: false})
	if err != nil {
		t.Fatalf("ScrapeURL returned error: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("result.Error = %v, want nil", result.Error)
	}
	if !ingestCalled {
		t.Error("expected ingest endpoint to be called, but it was not")
	}
	if result.EventsCreated != 1 {
		t.Errorf("EventsCreated = %d, want 1", result.EventsCreated)
	}
}

// TestScrapeTier0_FollowEventURLs verifies that when FollowEventURLs is true the
// scraper fetches individual event detail pages to replace truncated descriptions.
func TestScrapeTier0_FollowEventURLs(t *testing.T) {
	// Serve a detail page that contains a full description in .tribe-events-content p
	const fullDescription = "This is the full and complete event description from the Tribe Events content area, definitely more than fifty characters."

	detailSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<html><body><div class="tribe-events-content"><p>%s</p></div></body></html>`, fullDescription)
	}))
	t.Cleanup(detailSrv.Close)

	// Build a listing page with one JSON-LD event whose description is truncated
	// and whose url points to the detail server.
	listingHTML := fmt.Sprintf(`<!DOCTYPE html>
<html><head><script type="application/ld+json">
{
  "@context": "https://schema.org",
  "@type": "Event",
  "name": "Botany Workshop",
  "startDate": "2026-06-15T10:00:00-04:00",
  "endDate": "2026-06-15T12:00:00-04:00",
  "description": "Join us for a hands-on botany workshop\u2026",
  "url": "%s/event/botany-workshop",
  "location": {
    "@type": "Place",
    "name": "Toronto Botanical Garden",
    "address": {
      "@type": "PostalAddress",
      "addressLocality": "Toronto",
      "addressRegion": "ON",
      "addressCountry": "CA"
    }
  }
}
</script></head><body></body></html>`, detailSrv.URL)

	listingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(listingHTML))
	}))
	t.Cleanup(listingSrv.Close)

	var ingestBody []byte
	var ingestSrvURL string
	ingestSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/events:batch":
			var err error
			ingestBody, err = io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("reading ingest body: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"batch_id":   "test-batch",
				"status":     "processing",
				"status_url": ingestSrvURL + "/api/v1/batch-status/test-batch",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/batch-status/test-batch":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"batch_id": "test-batch", "status": "completed",
				"created": 1, "duplicates": 0, "failed": 0,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	ingestSrvURL = ingestSrv.URL
	t.Cleanup(ingestSrv.Close)

	dir := t.TempDir()
	cfg := fmt.Sprintf(`name: test-tbg
url: %s
tier: 0
enabled: true
trust_level: 7
schedule: manual
follow_event_urls: true
`, listingSrv.URL)
	if err := os.WriteFile(filepath.Join(dir, "test-tbg.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatalf("writing config: %v", err)
	}

	scraper := newTestScraper(t, ingestSrv.URL)

	results, err := scraper.ScrapeAll(t.Context(), ScrapeOptions{
		DryRun:     false,
		SourcesDir: dir,
	})
	if err != nil {
		t.Fatalf("ScrapeAll error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	res := results[0]
	if res.Error != nil {
		t.Fatalf("result.Error = %v, want nil", res.Error)
	}
	if res.EventsFound != 1 {
		t.Errorf("EventsFound = %d, want 1", res.EventsFound)
	}
	if res.EventsSubmitted != 1 {
		t.Errorf("EventsSubmitted = %d, want 1", res.EventsSubmitted)
	}

	// Verify the full description was sent to the ingest endpoint
	if !bytes.Contains(ingestBody, []byte(fullDescription)) {
		t.Errorf("ingest body does not contain full description\nbody: %s", ingestBody)
	}
}
func TestScrapeOptions_HTTPClient_RequestTimeout(t *testing.T) {
	fallback := 30 * time.Second

	tests := []struct {
		name        string
		opts        ScrapeOptions
		wantTimeout time.Duration
	}{
		{
			name:        "zero RequestTimeout uses fallback",
			opts:        ScrapeOptions{},
			wantTimeout: fallback,
		},
		{
			name:        "non-zero RequestTimeout overrides fallback",
			opts:        ScrapeOptions{RequestTimeout: 60 * time.Second},
			wantTimeout: 60 * time.Second,
		},
		{
			name:        "non-zero RequestTimeout smaller than fallback",
			opts:        ScrapeOptions{RequestTimeout: 5 * time.Second},
			wantTimeout: 5 * time.Second,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := tt.opts.HTTPClient(fallback)
			if client.Timeout != tt.wantTimeout {
				t.Errorf("HTTPClient timeout = %v, want %v", client.Timeout, tt.wantTimeout)
			}
		})
	}
}

// TestScrapeAll_AllURLsFail verifies that when every URL for a multi-URL
// source fails to fetch, the result has EventsFound==0, result.Error==nil
// (the source result is not an error — it's a silent empty result), and the
// scraper continues past the source. This is the srv-68jdf scenario.
func TestScrapeAll_AllURLsFail(t *testing.T) {
	t.Parallel()

	// A server that always returns 503 to simulate all URLs failing.
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
	}))
	t.Cleanup(failSrv.Close)

	dir := t.TempDir()
	cfg := fmt.Sprintf(`name: failing-source
urls:
  - %s/events/a
  - %s/events/b
tier: 0
enabled: true
trust_level: 5
schedule: manual
`, failSrv.URL, failSrv.URL)
	if err := os.WriteFile(filepath.Join(dir, "failing.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatalf("writing config: %v", err)
	}

	scraper := newTestScraper(t, "http://unused")
	results, err := scraper.ScrapeAll(t.Context(), ScrapeOptions{
		DryRun:     true,
		SourcesDir: dir,
	})
	if err != nil {
		t.Fatalf("ScrapeAll returned error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	res := results[0]
	if res.Error == nil {
		t.Error("result.Error = nil, want an error when all URLs fail")
	}
	if res.EventsFound != 0 {
		t.Errorf("EventsFound = %d, want 0", res.EventsFound)
	}
}

func TestScrapeAll(t *testing.T) {
	pageSrv := serveFile(t, "single_event.html")

	// Build a temporary sources directory with one valid Tier 0 config.
	dir := t.TempDir()
	cfg := fmt.Sprintf(`name: test-venue
url: %s
tier: 0
enabled: true
trust_level: 5
schedule: manual
`, pageSrv.URL)
	if err := os.WriteFile(filepath.Join(dir, "test-venue.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatalf("writing config: %v", err)
	}

	scraper := newTestScraper(t, "http://unused")

	results, err := scraper.ScrapeAll(t.Context(), ScrapeOptions{
		DryRun:     true,
		SourcesDir: dir,
	})
	if err != nil {
		t.Fatalf("ScrapeAll returned error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("len(results) = %d, want 1", len(results))
	}
	if results[0].SourceName != "test-venue" {
		t.Errorf("SourceName = %q, want %q", results[0].SourceName, "test-venue")
	}
	if results[0].EventsFound != 1 {
		t.Errorf("EventsFound = %d, want 1", results[0].EventsFound)
	}
}

// ---------------------------------------------------------------------------
// buildRunMetadata tests (srv-b5pdv)
// ---------------------------------------------------------------------------

// makeTestEvents returns n EventInput values with sequential URLs like
// https://example.com/event/0, https://example.com/event/1, ...
func makeTestEvents(n int) []events.EventInput {
	out := make([]events.EventInput, n)
	for i := range out {
		out[i] = events.EventInput{
			URL: fmt.Sprintf("https://example.com/event/%d", i),
		}
	}
	return out
}

func TestBuildRunMetadata_NoFailures(t *testing.T) {
	data, err := buildRunMetadata(nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if data != nil {
		t.Errorf("expected nil for empty failures, got %s", data)
	}
}

func TestBuildRunMetadata_WithURLs(t *testing.T) {
	failures := []IngestError{
		{Index: 0, Message: "missing start date"},
		{Index: 2, Message: "invalid location"},
	}
	validEvents := makeTestEvents(3)

	data, err := buildRunMetadata(failures, validEvents)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if data == nil {
		t.Fatal("expected non-nil metadata")
	}

	var meta struct {
		EventFailures []eventFailureRecord `json:"event_failures"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(meta.EventFailures) != 2 {
		t.Fatalf("len(event_failures) = %d, want 2", len(meta.EventFailures))
	}

	got0 := meta.EventFailures[0]
	if got0.Index != 0 || got0.URL != "https://example.com/event/0" || got0.Message != "missing start date" {
		t.Errorf("failure[0] = %+v", got0)
	}
	got1 := meta.EventFailures[1]
	if got1.Index != 2 || got1.URL != "https://example.com/event/2" || got1.Message != "invalid location" {
		t.Errorf("failure[1] = %+v", got1)
	}
}

func TestBuildRunMetadata_OutOfBoundsIndex(t *testing.T) {
	failures := []IngestError{
		{Index: 99, Message: "out of range"},
		{Index: -1, Message: "negative index"},
	}
	validEvents := makeTestEvents(3)

	data, err := buildRunMetadata(failures, validEvents)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if data == nil {
		t.Fatal("expected non-nil metadata")
	}

	var meta struct {
		EventFailures []eventFailureRecord `json:"event_failures"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, f := range meta.EventFailures {
		if f.URL != "" {
			t.Errorf("expected empty URL for out-of-bounds index %d, got %q", f.Index, f.URL)
		}
	}
}

func TestBuildRunMetadata_EmptyURLInEvent(t *testing.T) {
	failures := []IngestError{{Index: 0, Message: "bad event"}}
	validEvents := makeTestEvents(1)
	validEvents[0].URL = "" // explicitly no URL

	data, err := buildRunMetadata(failures, validEvents)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var meta struct {
		EventFailures []eventFailureRecord `json:"event_failures"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(meta.EventFailures) != 1 {
		t.Fatalf("expected 1 failure, got %d", len(meta.EventFailures))
	}
	if meta.EventFailures[0].URL != "" {
		t.Errorf("expected empty URL, got %q", meta.EventFailures[0].URL)
	}
}
