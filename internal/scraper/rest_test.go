package scraper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"text/template"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// showpassPage builds a JSON response resembling the Showpass API shape.
// nextURL may be "" to signal the last page.
func showpassPage(t *testing.T, events []map[string]any, nextURL string) []byte {
	t.Helper()
	m := map[string]any{
		"count":   len(events),
		"results": events,
	}
	if nextURL != "" {
		m["next"] = nextURL
	} else {
		m["next"] = nil
	}
	b, err := json.Marshal(m)
	require.NoError(t, err)
	return b
}

// sampleEvent returns a realistic Showpass-like event map.
func sampleEvent(slug, name, startsOn, endsOn string) map[string]any {
	return map[string]any{
		"slug":      slug,
		"name":      name,
		"starts_on": startsOn,
		"ends_on":   endsOn,
		"image":     "https://cdn.example.com/" + slug + ".jpg",
	}
}

func restSource(endpoint string, fieldMap map[string]string, urlTemplate string, maxPages int) SourceConfig {
	return SourceConfig{
		Name:     "test-rest-source",
		URL:      "https://example.com",
		Tier:     3,
		MaxPages: maxPages,
		REST: &RestConfig{
			Endpoint:     endpoint,
			ResultsField: "results",
			NextField:    "next",
			URLTemplate:  urlTemplate,
			FieldMap:     fieldMap,
		},
	}
}

// --------------------------------------------------------------------------
// Extract tests
// --------------------------------------------------------------------------

func TestRestExtract_SinglePage(t *testing.T) {
	t.Parallel()

	events := []map[string]any{
		sampleEvent("event-one", "Event One", "2026-04-01T19:00:00Z", "2026-04-01T22:00:00Z"),
		sampleEvent("event-two", "Event Two", "2026-04-02T19:00:00Z", "2026-04-02T22:00:00Z"),
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, events, ""))
	}))
	defer srv.Close()

	fieldMap := map[string]string{
		"name":       "name",
		"start_date": "starts_on",
		"end_date":   "ends_on",
		"image":      "image",
	}
	source := restSource(srv.URL, fieldMap, "", 10)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 2)

	assert.Equal(t, "Event One", got[0].Name)
	assert.Equal(t, "2026-04-01T19:00:00Z", got[0].StartDate)
	assert.Equal(t, "2026-04-01T22:00:00Z", got[0].EndDate)
	assert.Equal(t, "https://cdn.example.com/event-one.jpg", got[0].Image)

	assert.Equal(t, "Event Two", got[1].Name)
}

func TestRestExtract_Pagination(t *testing.T) {
	t.Parallel()

	page1Events := []map[string]any{sampleEvent("slug-1", "Event 1", "2026-04-01T19:00:00Z", "")}
	page2Events := []map[string]any{sampleEvent("slug-2", "Event 2", "2026-04-02T19:00:00Z", "")}

	requestCount := int32(0)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		n := atomic.AddInt32(&requestCount, 1)
		switch n {
		case 1:
			_, _ = w.Write(showpassPage(t, page1Events, srv.URL+"?page=2"))
		default:
			_, _ = w.Write(showpassPage(t, page2Events, ""))
		}
	}))
	defer srv.Close()

	source := restSource(srv.URL, map[string]string{"name": "name", "start_date": "starts_on"}, "", 10)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 2, "both pages must be fetched")

	assert.Equal(t, "Event 1", got[0].Name)
	assert.Equal(t, "Event 2", got[1].Name)
	assert.Equal(t, int32(2), atomic.LoadInt32(&requestCount), "must have fetched exactly 2 pages")
}

func TestRestExtract_MaxPagesRespected(t *testing.T) {
	t.Parallel()

	requestCount := int32(0)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		atomic.AddInt32(&requestCount, 1)
		events := []map[string]any{sampleEvent("slug", "Event", "2026-04-01T19:00:00Z", "")}
		// Always return a next page — max_pages should stop us.
		_, _ = w.Write(showpassPage(t, events, srv.URL+"?page=next"))
	}))
	defer srv.Close()

	// max_pages = 2 — should fetch exactly 2 pages then stop.
	source := restSource(srv.URL, map[string]string{"name": "name"}, "", 2)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	assert.Len(t, got, 2, "must return 2 events (1 per page, 2 pages)")
	assert.Equal(t, int32(2), atomic.LoadInt32(&requestCount), "must stop at max_pages=2")
}

func TestRestExtract_FieldMapMapping(t *testing.T) {
	t.Parallel()

	events := []map[string]any{
		{
			"title":      "Mapped Event",
			"date_start": "2026-05-01T20:00:00Z",
			"date_end":   "2026-05-01T23:00:00Z",
			"link":       "https://example.com/mapped",
			"thumbnail":  "https://cdn.example.com/img.jpg",
			"venue":      "The Venue",
			"about":      "A description",
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, events, ""))
	}))
	defer srv.Close()

	fieldMap := map[string]string{
		"name":        "title",
		"start_date":  "date_start",
		"end_date":    "date_end",
		"url":         "link",
		"image":       "thumbnail",
		"location":    "venue",
		"description": "about",
	}
	source := restSource(srv.URL, fieldMap, "", 10)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 1)

	e := got[0]
	assert.Equal(t, "Mapped Event", e.Name)
	assert.Equal(t, "2026-05-01T20:00:00Z", e.StartDate)
	assert.Equal(t, "2026-05-01T23:00:00Z", e.EndDate)
	assert.Equal(t, "https://example.com/mapped", e.URL)
	assert.Equal(t, "https://cdn.example.com/img.jpg", e.Image)
	assert.Equal(t, "The Venue", e.Location)
	assert.Equal(t, "A description", e.Description)
}

func TestRestExtract_URLTemplate(t *testing.T) {
	t.Parallel()

	events := []map[string]any{
		{"slug": "jazz-night", "name": "Jazz Night", "starts_on": "2026-04-10T20:00:00Z"},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, events, ""))
	}))
	defer srv.Close()

	source := restSource(srv.URL,
		map[string]string{"name": "name", "start_date": "starts_on"},
		"https://www.showpass.com/{{.slug}}",
		10,
	)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "https://www.showpass.com/jazz-night", got[0].URL)
}

func TestRestExtract_URLTemplate_MissingField(t *testing.T) {
	t.Parallel()

	// Event with no "slug" field — template.Option("missingkey=error") causes
	// Execute() to return an error; URL must be cleared rather than set to a
	// malformed value that would cause all such events to share the same dedup key.
	events := []map[string]any{
		{"name": "No Slug Event", "starts_on": "2026-04-10T20:00:00Z"},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, events, ""))
	}))
	defer srv.Close()

	source := restSource(srv.URL,
		map[string]string{"name": "name", "start_date": "starts_on"},
		"https://www.showpass.com/{{.slug}}",
		10,
	)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "", got[0].URL, "URL must be empty when template key is missing")
}

func TestRestExtract_NullNextFieldStopsPagination(t *testing.T) {
	t.Parallel()

	events := []map[string]any{sampleEvent("only-event", "Only Event", "2026-04-01T19:00:00Z", "")}

	requestCount := int32(0)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		atomic.AddInt32(&requestCount, 1)
		// Explicit null next field.
		_, _ = w.Write(showpassPage(t, events, ""))
	}))
	defer srv.Close()

	source := restSource(srv.URL, map[string]string{"name": "name", "start_date": "starts_on"}, "", 10)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	assert.Len(t, got, 1)
	assert.Equal(t, int32(1), atomic.LoadInt32(&requestCount), "must stop after one page when next is null")
}

func TestRestExtract_EmptyResultsField(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, []map[string]any{}, ""))
	}))
	defer srv.Close()

	source := restSource(srv.URL, nil, "", 10)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	assert.Empty(t, got, "empty results must return empty slice, not error")
}

func TestRestExtract_CustomHeaders(t *testing.T) {
	t.Parallel()

	var receivedAuthHeader atomic.Pointer[string]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := r.Header.Get("Authorization")
		receivedAuthHeader.Store(&v)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, []map[string]any{}, ""))
	}))
	defer srv.Close()

	source := SourceConfig{
		Name:     "headers-source",
		URL:      "https://example.com",
		Tier:     3,
		MaxPages: 10,
		REST: &RestConfig{
			Endpoint:     srv.URL,
			ResultsField: "results",
			NextField:    "next",
			Headers: map[string]string{
				"Authorization": "Bearer test-token",
			},
		},
	}

	extractor := NewRestExtractor(zerolog.Nop())
	_, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	gotHeader := ""
	if p := receivedAuthHeader.Load(); p != nil {
		gotHeader = *p
	}
	assert.Equal(t, "Bearer test-token", gotHeader, "custom Authorization header must be sent")
}

func TestRestExtract_IdentityMapping(t *testing.T) {
	t.Parallel()

	// No field_map: identity mapping uses RawEvent field names as JSON keys.
	events := []map[string]any{
		{
			"Name":        "Identity Event",
			"StartDate":   "2026-05-01T20:00:00Z",
			"EndDate":     "2026-05-01T23:00:00Z",
			"URL":         "https://example.com/event",
			"Image":       "https://cdn.example.com/img.jpg",
			"Location":    "Somewhere",
			"Description": "Details",
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, events, ""))
	}))
	defer srv.Close()

	source := restSource(srv.URL, nil, "", 10) // nil field_map = identity

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 1)

	e := got[0]
	assert.Equal(t, "Identity Event", e.Name)
	assert.Equal(t, "2026-05-01T20:00:00Z", e.StartDate)
	assert.Equal(t, "2026-05-01T23:00:00Z", e.EndDate)
	assert.Equal(t, "https://example.com/event", e.URL)
	assert.Equal(t, "https://cdn.example.com/img.jpg", e.Image)
	assert.Equal(t, "Somewhere", e.Location)
	assert.Equal(t, "Details", e.Description)
}

func TestRestExtract_MaxPagesZeroNoLimit(t *testing.T) {
	t.Parallel()

	requestCount := int32(0)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		n := atomic.AddInt32(&requestCount, 1)
		events := []map[string]any{sampleEvent("slug", "Event", "2026-04-01T19:00:00Z", "")}
		// Return a next page for exactly 3 pages, then stop.
		next := ""
		if n < 3 {
			next = srv.URL + "?page=" + string(rune('0'+n+1))
		}
		_, _ = w.Write(showpassPage(t, events, next))
	}))
	defer srv.Close()

	// max_pages = 0 means no limit — should fetch all 3 pages.
	source := restSource(srv.URL, map[string]string{"name": "name"}, "", 0)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	assert.Len(t, got, 3, "must return all events when max_pages=0")
	assert.Equal(t, int32(3), atomic.LoadInt32(&requestCount))
}

// TestMapRESTItemToRawEvent_URLTemplate tests the url_template rendering path
// inside mapRESTItemToRawEvent, including the missingkey=error behaviour.
func TestMapRESTItemToRawEvent_URLTemplate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		item        map[string]any
		fieldMap    map[string]string
		urlTemplate string
		wantURL     string
	}{
		{
			name:        "template renders correctly when key present",
			item:        map[string]any{"slug": "jazz-night"},
			fieldMap:    map[string]string{},
			urlTemplate: "https://example.com/{{.slug}}",
			wantURL:     "https://example.com/jazz-night",
		},
		{
			// missingkey=error: Execute() returns an error for a missing key;
			// URL must be cleared rather than containing "<no value>" or any
			// other sentinel string.
			name:        "template missing key — URL cleared, no error propagated",
			item:        map[string]any{"name": "No Slug Event"},
			fieldMap:    map[string]string{},
			urlTemplate: "https://example.com/{{.slug}}",
			wantURL:     "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tmpl, err := template.New("url").Option("missingkey=error").Parse(tt.urlTemplate)
			require.NoError(t, err)

			resolver, err := newFieldMapResolver(tt.fieldMap)
			require.NoError(t, err)

			got := mapRESTItemToRawEvent(tt.item, resolver, tmpl, zerolog.Nop())
			assert.Equal(t, tt.wantURL, got.URL)
		})
	}
}

// --------------------------------------------------------------------------
// Error-path tests
// --------------------------------------------------------------------------

func TestRestExtract_NonOKStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
	}{
		{"internal server error", http.StatusInternalServerError},
		{"not found", http.StatusNotFound},
		{"service unavailable", http.StatusServiceUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "server error", tt.statusCode)
			}))
			t.Cleanup(srv.Close)

			source := restSource(srv.URL, nil, "", 10)
			extractor := NewRestExtractor(zerolog.Nop())
			_, err := extractor.Extract(t.Context(), source, &http.Client{})
			require.Error(t, err)
			assert.Contains(t, err.Error(), strconv.Itoa(tt.statusCode))
		})
	}
}

func TestRestExtract_MalformedJSON(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{not valid json`))
	}))
	t.Cleanup(srv.Close)

	source := restSource(srv.URL, nil, "", 10)
	extractor := NewRestExtractor(zerolog.Nop())
	_, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.Error(t, err)
}

func TestRestExtract_ContextCancellation(t *testing.T) {
	t.Parallel()

	// Server blocks until the request context is cancelled.
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithCancel(context.Background())

	source := restSource(srv.URL, nil, "", 10)
	extractor := NewRestExtractor(zerolog.Nop())

	done := make(chan error, 1)
	go func() {
		_, err := extractor.Extract(ctx, source, &http.Client{})
		done <- err
	}()

	// Wait until the handler is reached before cancelling.
	<-started
	cancel()

	err := <-done
	require.Error(t, err)
}

func TestRestExtract_MissingResultsField(t *testing.T) {
	t.Parallel()

	// Server returns valid JSON but the key configured as results_field ("results")
	// is absent — fetchPage treats this as an empty page (not an error).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Respond with a different key, not "results".
		_, _ = w.Write([]byte(`{"items":[],"next":null}`))
	}))
	t.Cleanup(srv.Close)

	source := restSource(srv.URL, nil, "", 10)
	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	assert.Empty(t, got, "missing results_field should return empty slice, not error")
}

// --------------------------------------------------------------------------
// resolveNestedString tests
// --------------------------------------------------------------------------

func TestResolveNestedString(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		item map[string]any
		path string
		want string
	}{
		{
			name: "flat key returns string value",
			item: map[string]any{"name": "Event Name"},
			path: "name",
			want: "Event Name",
		},
		{
			name: "single dot traverses one level",
			item: map[string]any{
				"logo": map[string]any{"url": "https://img.example.com/pic.jpg"},
			},
			path: "logo.url",
			want: "https://img.example.com/pic.jpg",
		},
		{
			name: "double dot traverses two levels",
			item: map[string]any{
				"venue": map[string]any{
					"address": map[string]any{"city": "Calgary"},
				},
			},
			path: "venue.address.city",
			want: "Calgary",
		},
		{
			name: "missing intermediate key returns empty string",
			item: map[string]any{
				"logo": map[string]any{"url": "https://img.example.com/pic.jpg"},
			},
			path: "missing.url",
			want: "",
		},
		{
			name: "non-map intermediate returns empty string",
			item: map[string]any{"name": "plain string"},
			path: "name.url",
			want: "",
		},
		{
			name: "final value is non-string returns empty string",
			item: map[string]any{
				"count": map[string]any{"value": 42},
			},
			path: "count.value",
			want: "",
		},
		{
			name: "empty path returns empty string",
			item: map[string]any{"name": "Event Name"},
			path: "",
			want: "",
		},
		{
			name: "missing flat key returns empty string",
			item: map[string]any{"name": "Event Name"},
			path: "other",
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := resolveNestedString(tt.item, tt.path)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestRestExtract_NestedFieldMap tests dot-notation field_map values
// through the full Extract path (Eventbrite-style nested JSON).
func TestRestExtract_NestedFieldMap(t *testing.T) {
	t.Parallel()

	events := []map[string]any{
		{
			"title":      map[string]any{"text": "My Event"},
			"logo":       map[string]any{"url": "https://img.com/pic.jpg"},
			"date_start": "2026-05-01T20:00:00Z",
			"venue_name": "The Hall",
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, events, ""))
	}))
	defer srv.Close()

	fieldMap := map[string]string{
		"name":       "title.text",
		"image":      "logo.url",
		"start_date": "date_start",
		"location":   "venue_name",
	}
	source := restSource(srv.URL, fieldMap, "", 10)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 1)

	e := got[0]
	assert.Equal(t, "My Event", e.Name, "nested title.text must be resolved")
	assert.Equal(t, "https://img.com/pic.jpg", e.Image, "nested logo.url must be resolved")
	assert.Equal(t, "2026-05-01T20:00:00Z", e.StartDate, "flat date_start must still work")
	assert.Equal(t, "The Hall", e.Location, "flat venue_name must still work")
}

// --------------------------------------------------------------------------
// Redirect-limiting tests
// --------------------------------------------------------------------------

func TestRestExtract_RedirectLimited(t *testing.T) {
	t.Parallel()

	var requestCount atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requestCount.Add(1)
		// Always redirect back to ourselves (with an incrementing counter) to
		// create an infinite redirect chain.
		next := fmt.Sprintf("%s?n=%d", srv.URL, n)
		http.Redirect(w, r, next, http.StatusFound)
	}))
	t.Cleanup(srv.Close)

	source := restSource(srv.URL, nil, "", 10)
	extractor := NewRestExtractor(zerolog.Nop())
	_, err := extractor.Extract(t.Context(), source, &http.Client{})
	// The request must fail (we never get a 200), but the critical assertion is
	// that the server received at most maxRESTRedirects+1 requests (not infinite).
	require.Error(t, err)
	got := int(requestCount.Load())
	assert.LessOrEqual(t, got, maxRESTRedirects+1,
		"redirect chain must be stopped at maxRESTRedirects; got %d requests", got)
}

func TestRestExtract_RedirectFollowed(t *testing.T) {
	t.Parallel()

	events := []map[string]any{
		sampleEvent("redir-event", "Redirect Event", "2026-06-01T19:00:00Z", "2026-06-01T22:00:00Z"),
	}

	var requestCount atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requestCount.Add(1)
		if n == 1 {
			// First request: permanent redirect to canonical URL.
			http.Redirect(w, r, srv.URL+"/canonical", http.StatusMovedPermanently)
			return
		}
		// Second request: serve valid JSON.
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, events, ""))
	}))
	t.Cleanup(srv.Close)

	fieldMap := map[string]string{
		"name":       "name",
		"start_date": "starts_on",
		"end_date":   "ends_on",
		"image":      "image",
	}
	source := restSource(srv.URL, fieldMap, "", 10)
	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 1, "redirect must be followed and events returned")
	assert.Equal(t, "Redirect Event", got[0].Name)
}

// --------------------------------------------------------------------------
// Bare JSON array tests (results_field: ".")
// --------------------------------------------------------------------------

func bareArrayRestSource(endpoint string, fieldMap map[string]string, urlTemplate string, maxPages int) SourceConfig {
	return SourceConfig{
		Name:     "test-bare-array-source",
		URL:      "https://example.com",
		Tier:     3,
		MaxPages: maxPages,
		REST: &RestConfig{
			Endpoint:     endpoint,
			ResultsField: ".",
			URLTemplate:  urlTemplate,
			FieldMap:     fieldMap,
		},
	}
}

func TestRestExtract_BareArray(t *testing.T) {
	t.Parallel()

	requestCount := int32(0)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requestCount, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"name":"Event 1","starts_on":"2026-04-01T19:00:00Z"},{"name":"Event 2","starts_on":"2026-04-02T19:00:00Z"}]`))
	}))
	defer srv.Close()

	fieldMap := map[string]string{
		"name":       "name",
		"start_date": "starts_on",
	}
	source := bareArrayRestSource(srv.URL, fieldMap, "", 10)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 2)

	assert.Equal(t, "Event 1", got[0].Name)
	assert.Equal(t, "2026-04-01T19:00:00Z", got[0].StartDate)
	assert.Equal(t, "Event 2", got[1].Name)
	assert.Equal(t, "2026-04-02T19:00:00Z", got[1].StartDate)

	assert.Equal(t, int32(1), atomic.LoadInt32(&requestCount), "bare array must make exactly 1 request (no pagination)")
}

func TestRestExtract_BareArrayEmpty(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	source := bareArrayRestSource(srv.URL, nil, "", 10)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	assert.Empty(t, got, "empty bare array must return empty slice, not error")
}

func TestRestExtract_BareArrayWithURLTemplate(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"slug":"jazz-night","name":"Jazz Night","starts_on":"2026-04-10T20:00:00Z"}]`))
	}))
	defer srv.Close()

	source := bareArrayRestSource(
		srv.URL,
		map[string]string{"name": "name", "start_date": "starts_on"},
		"https://www.showpass.com/{{.slug}}",
		10,
	)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "Jazz Night", got[0].Name)
	assert.Equal(t, "https://www.showpass.com/jazz-night", got[0].URL, "url_template must be applied to bare array items")
}

func TestRestExtract_BareArrayWithFieldMap(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"title":"Mapped Event","date_start":"2026-05-01T20:00:00Z","date_end":"2026-05-01T23:00:00Z","link":"https://example.com/mapped","thumbnail":"https://cdn.example.com/img.jpg","venue":"The Venue","about":"A description"}]`))
	}))
	defer srv.Close()

	fieldMap := map[string]string{
		"name":        "title",
		"start_date":  "date_start",
		"end_date":    "date_end",
		"url":         "link",
		"image":       "thumbnail",
		"location":    "venue",
		"description": "about",
	}
	source := bareArrayRestSource(srv.URL, fieldMap, "", 10)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 1)

	e := got[0]
	assert.Equal(t, "Mapped Event", e.Name)
	assert.Equal(t, "2026-05-01T20:00:00Z", e.StartDate)
	assert.Equal(t, "2026-05-01T23:00:00Z", e.EndDate)
	assert.Equal(t, "https://example.com/mapped", e.URL)
	assert.Equal(t, "https://cdn.example.com/img.jpg", e.Image)
	assert.Equal(t, "The Venue", e.Location)
	assert.Equal(t, "A description", e.Description)
}

func TestRestExtract_BareArrayInvalidJSON(t *testing.T) {
	t.Parallel()

	// Server returns a JSON object, not a bare array.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data": [{"name": "Event"}]}`))
	}))
	defer srv.Close()

	source := bareArrayRestSource(srv.URL, nil, "", 10)

	extractor := NewRestExtractor(zerolog.Nop())
	_, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.Error(t, err, "a JSON object body in bare array mode must return an error")
	assert.Contains(t, err.Error(), "rest: decoding bare array from", "error must identify the bare array decode failure")
}

func TestRestExtract_TimeoutMs(t *testing.T) {
	t.Parallel()

	// Server sleeps longer than the configured timeout.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, nil, ""))
	}))
	t.Cleanup(srv.Close)

	source := SourceConfig{
		Name:     "timeout-source",
		URL:      "https://example.com",
		Tier:     3,
		MaxPages: 10,
		REST: &RestConfig{
			Endpoint:     srv.URL,
			ResultsField: "results",
			NextField:    "next",
			TimeoutMs:    50, // 50 ms — much shorter than 500 ms server delay
		},
	}

	extractor := NewRestExtractor(zerolog.Nop())
	_, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.Error(t, err, "request should time out before the slow server responds")
}

// --------------------------------------------------------------------------
// Flatten nested results tests (t_d2875da0)
// --------------------------------------------------------------------------

// leapNestedBody returns a Leap/Showclix-style nested response where
// results_field ("events_by_month") resolves to an object keyed by month whose
// leaves are date-keyed arrays of event objects.
func leapNestedBody() []byte {
	return []byte(`{
		"events_by_month": {
			"2026-08": {
				"dates": {
					"15": [{"title": "Event A", "start": "2026-08-15T20:00:00Z"}],
					"16": [{"title": "Event B", "start": "2026-08-16T20:00:00Z"}]
				}
			},
			"2026-09": {
				"dates": {
					"01": [{"title": "Event C", "start": "2026-09-01T20:00:00Z"}]
				}
			}
		}
	}`)
}

func TestRestExtract_FlattenNestedResults(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(leapNestedBody())
	}))
	defer srv.Close()

	source := SourceConfig{
		Name:     "leap-source",
		URL:      "https://example.com",
		Tier:     3,
		MaxPages: 10,
		REST: &RestConfig{
			Endpoint:     srv.URL,
			ResultsField: "events_by_month",
			NextField:    "next",
			Flatten:      true,
			FieldMap: map[string]string{
				"name":       "title",
				"start_date": "start",
			},
		},
	}

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 3, "all leaf arrays must be collected")

	// Stable key order: month "2026-08" before "2026-09"; day "15" before "16".
	assert.Equal(t, "Event A", got[0].Name)
	assert.Equal(t, "2026-08-15T20:00:00Z", got[0].StartDate)
	assert.Equal(t, "Event B", got[1].Name)
	assert.Equal(t, "2026-08-16T20:00:00Z", got[1].StartDate)
	assert.Equal(t, "Event C", got[2].Name)
	assert.Equal(t, "2026-09-01T20:00:00Z", got[2].StartDate)
}

func TestRestExtract_FlattenDisabledOnNestedShapeErrors(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(leapNestedBody())
	}))
	defer srv.Close()

	source := SourceConfig{
		Name:     "leap-source-no-flatten",
		URL:      "https://example.com",
		Tier:     3,
		MaxPages: 10,
		REST: &RestConfig{
			Endpoint:     srv.URL,
			ResultsField: "events_by_month",
			NextField:    "next",
			Flatten:      false, // default — strict direct-array decoding
			FieldMap: map[string]string{
				"name":       "title",
				"start_date": "start",
			},
		},
	}

	extractor := NewRestExtractor(zerolog.Nop())
	_, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.Error(t, err, "nested object with flatten: false must error, not silently flatten")
	assert.Contains(t, err.Error(), "rest: decoding \"events_by_month\" array from",
		"error must identify the strict array-decode failure")
}

// tnewProductionsBody returns a Tessitura TNEW-style response where
// results_field ("productions") resolves to an array of production objects,
// each carrying a nested performances[] array — the performances are the
// events, not the productions.
func tnewProductionsBody() []byte {
	return []byte(`{
		"productions": [
			{
				"productionTitle": "Production One",
				"performances": [
					{"performanceTitle": "Perf A", "iso8601DateString": "2026-08-15T20:00:00Z"},
					{"performanceTitle": "Perf B", "iso8601DateString": "2026-08-16T20:00:00Z"}
				]
			},
			{
				"productionTitle": "Production Two",
				"performances": [
					{"performanceTitle": "Perf C", "iso8601DateString": "2026-09-01T20:00:00Z"}
				]
			}
		]
	}`)
}

// TestRestExtract_FlattenWrapperArrayDescends tests the wrapper-array case: an
// array of objects (productions) whose elements carry a further performances[]
// array. Flatten must descend into productions and collect the performances
// (the event leaves), not the production wrappers.
func TestRestExtract_FlattenWrapperArrayDescends(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(tnewProductionsBody())
	}))
	defer srv.Close()

	source := SourceConfig{
		Name:     "tnew-source",
		URL:      "https://example.com",
		Tier:     3,
		MaxPages: 10,
		REST: &RestConfig{
			Endpoint:     srv.URL,
			ResultsField: "productions",
			NextField:    "next",
			Flatten:      true,
			FieldMap: map[string]string{
				"name":       "performanceTitle",
				"start_date": "iso8601DateString",
			},
		},
	}

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 3, "performances must be collected, not productions")

	assert.Equal(t, "Perf A", got[0].Name)
	assert.Equal(t, "2026-08-15T20:00:00Z", got[0].StartDate)
	assert.Equal(t, "Perf B", got[1].Name)
	assert.Equal(t, "Perf C", got[2].Name)
}

// TestRestExtract_FlattenFlatArrayIsGraceful verifies flatten: true on an
// ordinary flat array (results_field resolving directly to the array) collects
// the events unchanged — flatten is a superset, not a replacement.
func TestRestExtract_FlattenFlatArrayIsGraceful(t *testing.T) {
	t.Parallel()

	events := []map[string]any{
		sampleEvent("one", "Flat Event One", "2026-04-01T19:00:00Z", ""),
		sampleEvent("two", "Flat Event Two", "2026-04-02T19:00:00Z", ""),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, events, ""))
	}))
	defer srv.Close()

	source := SourceConfig{
		Name:     "flatten-flat-source",
		URL:      "https://example.com",
		Tier:     3,
		MaxPages: 10,
		REST: &RestConfig{
			Endpoint:     srv.URL,
			ResultsField: "results",
			NextField:    "next",
			Flatten:      true,
			FieldMap: map[string]string{
				"name": "name",
			},
		},
	}

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 2, "flat array under flatten must yield the same events")
	assert.Equal(t, "Flat Event One", got[0].Name)
	assert.Equal(t, "Flat Event Two", got[1].Name)
}

// TestRestExtract_FlattenEmptyLeafArray verifies an empty day/month array is a
// clean no-op — it contributes zero events and does not error.
func TestRestExtract_FlattenEmptyLeafArray(t *testing.T) {
	t.Parallel()

	body := []byte(`{
		"events_by_month": {
			"2026-08": {
				"dates": {
					"01": [],
					"02": [{"title": "Event B", "start": "2026-08-02T20:00:00Z"}]
				}
			}
		}
	}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	source := SourceConfig{
		Name:     "flatten-empty-leaf-source",
		URL:      "https://example.com",
		Tier:     3,
		MaxPages: 10,
		REST: &RestConfig{
			Endpoint:     srv.URL,
			ResultsField: "events_by_month",
			NextField:    "next",
			Flatten:      true,
			FieldMap: map[string]string{
				"name":       "title",
				"start_date": "start",
			},
		},
	}

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 1, "empty leaf array must contribute zero events")
	assert.Equal(t, "Event B", got[0].Name)
}

// TestRestExtract_FlattenPagination verifies flatten and next-field pagination
// compose: each page's nested object is flattened independently and pages are
// concatenated.
func TestRestExtract_FlattenPagination(t *testing.T) {
	t.Parallel()

	page1 := []byte(`{
		"events_by_month": {"2026-08": {"dates": {"15": [{"title": "Page1 Event", "start": "2026-08-15T20:00:00Z"}]}}},
		"next": "__NEXT__"
	}`)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/page1":
			b := bytes.ReplaceAll(page1, []byte("__NEXT__"), []byte(srv.URL+"/page2"))
			_, _ = w.Write(b)
		case "/page2":
			body := []byte(`{
				"events_by_month": {"2026-09": {"dates": {"01": [{"title": "Page2 Event", "start": "2026-09-01T20:00:00Z"}]}}}
			}`)
			_, _ = w.Write(body)
		}
	}))
	defer srv.Close()

	source := SourceConfig{
		Name:     "flatten-pagination-source",
		URL:      "https://example.com",
		Tier:     3,
		MaxPages: 10,
		REST: &RestConfig{
			Endpoint:     srv.URL + "/page1",
			ResultsField: "events_by_month",
			NextField:    "next",
			Flatten:      true,
			FieldMap: map[string]string{
				"name":       "title",
				"start_date": "start",
			},
		},
	}

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 2, "both pages' flattened events must be concatenated")
	assert.Equal(t, "Page1 Event", got[0].Name)
	assert.Equal(t, "Page2 Event", got[1].Name)
}

// TestRestExtract_FlattenScalarArrayFieldIsNotWrapper verifies that an array of
// scalars inside an event object (e.g. Leap's price_range: ["$30", "$40"]) does
// NOT make the enclosing leaf array a wrapper — the events are still collected
// (only array-of-objects fields trigger wrapper descent).
func TestRestExtract_FlattenScalarArrayFieldIsNotWrapper(t *testing.T) {
	t.Parallel()

	body := []byte(`{
		"events_by_month": {
			"2026-08": {
				"dates": {
					"14": [
						{"title": "Wrestling Night", "event_start": "2026-08-14 19:30:00", "price_range": ["$30", "$40"]},
						{"title": "Wrestling Night 2", "event_start": "2026-08-15 19:30:00", "price_range": ["$35"]}
					]
				}
			}
		}
	}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	source := SourceConfig{
		Name:     "leap-scalar-array-source",
		URL:      "https://example.com",
		Tier:     3,
		MaxPages: 10,
		REST: &RestConfig{
			Endpoint:     srv.URL,
			ResultsField: "events_by_month",
			NextField:    "next",
			Flatten:      true,
			FieldMap: map[string]string{
				"name":       "title",
				"start_date": "event_start",
			},
		},
	}

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 2, "event arrays with scalar-array fields must still be collected")
	assert.Equal(t, "Wrestling Night", got[0].Name)
	assert.Equal(t, "Wrestling Night 2", got[1].Name)
}

// --------------------------------------------------------------------------
// POST method + body tests (t_e2df1749)
// --------------------------------------------------------------------------

func TestRestExtract_POSTBody(t *testing.T) {
	t.Parallel()

	var gotMethod, gotBody, gotContentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		gotContentType = r.Header.Get("Content-Type")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, []map[string]any{sampleEvent("slug", "Event", "2026-04-01T19:00:00Z", "")}, ""))
	}))
	defer srv.Close()

	const postBody = `{"startDate":"2026-01-01","endDate":"2027-12-31"}`
	source := SourceConfig{
		Name:     "post-source",
		URL:      "https://example.com",
		Tier:     3,
		MaxPages: 10,
		REST: &RestConfig{
			Endpoint:     srv.URL,
			ResultsField: "results",
			NextField:    "next",
			Method:       http.MethodPost,
			Body:         postBody,
			ContentType:  "application/json",
		},
	}

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 1)

	assert.Equal(t, http.MethodPost, gotMethod, "server must receive POST")
	assert.Equal(t, postBody, gotBody, "server must receive the configured body")
	assert.Equal(t, "application/json", gotContentType, "server must receive the configured Content-Type")
}

func TestRestExtract_GETDefaultNoBody(t *testing.T) {
	t.Parallel()

	var gotMethod, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, []map[string]any{sampleEvent("slug", "Event", "2026-04-01T19:00:00Z", "")}, ""))
	}))
	defer srv.Close()

	source := SourceConfig{
		Name:     "get-default-source",
		URL:      "https://example.com",
		Tier:     3,
		MaxPages: 10,
		REST: &RestConfig{
			Endpoint:     srv.URL,
			ResultsField: "results",
			NextField:    "next",
			// Method empty → defaults to GET with no body.
		},
	}

	extractor := NewRestExtractor(zerolog.Nop())
	_, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	assert.Equal(t, http.MethodGet, gotMethod, "empty method must default to GET")
	assert.Empty(t, gotBody, "GET request must send no body")
}

// TestRestExtract_POSTDefaultsContentType verifies Content-Type defaults to
// application/json when content_type is not configured.
func TestRestExtract_POSTDefaultsContentType(t *testing.T) {
	t.Parallel()

	var gotContentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotContentType = r.Header.Get("Content-Type")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, []map[string]any{sampleEvent("slug", "Event", "2026-04-01T19:00:00Z", "")}, ""))
	}))
	defer srv.Close()

	source := SourceConfig{
		Name:     "post-default-ct-source",
		URL:      "https://example.com",
		Tier:     3,
		MaxPages: 10,
		REST: &RestConfig{
			Endpoint:     srv.URL,
			ResultsField: "results",
			NextField:    "next",
			Method:       http.MethodPost,
			Body:         `{}`,
			// ContentType empty → defaults to application/json.
		},
	}

	extractor := NewRestExtractor(zerolog.Nop())
	_, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	assert.Equal(t, "application/json", gotContentType, "empty content_type must default to application/json")
}

// TestRestExtract_BodyIgnoredOnGET verifies a configured body is not sent when
// method is GET (body only attaches for POST).
func TestRestExtract_BodyIgnoredOnGET(t *testing.T) {
	t.Parallel()

	var gotMethod, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, []map[string]any{sampleEvent("slug", "Event", "2026-04-01T19:00:00Z", "")}, ""))
	}))
	defer srv.Close()

	source := SourceConfig{
		Name:     "get-with-body-source",
		URL:      "https://example.com",
		Tier:     3,
		MaxPages: 10,
		REST: &RestConfig{
			Endpoint:     srv.URL,
			ResultsField: "results",
			NextField:    "next",
			Method:       http.MethodGet,
			Body:         `{"should":"not be sent"}`,
		},
	}

	extractor := NewRestExtractor(zerolog.Nop())
	_, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	assert.Equal(t, http.MethodGet, gotMethod)
	assert.Empty(t, gotBody, "GET request must not attach the configured body")
}

// --------------------------------------------------------------------------
// field_map value templating tests (t_e07780ca)
// --------------------------------------------------------------------------

func TestRestExtract_FieldMapTemplating(t *testing.T) {
	t.Parallel()

	// Eventbrite-style: date and time are separate keys; combine via template.
	// name uses a plain key — unchanged behaviour alongside a templated value.
	events := []map[string]any{
		{
			"title":      "Templated Event",
			"start_date": "2026-08-15",
			"start_time": "20:30:00",
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, events, ""))
	}))
	defer srv.Close()

	fieldMap := map[string]string{
		"name":       "title",
		"start_date": "{{.start_date}}T{{.start_time}}",
	}
	source := restSource(srv.URL, fieldMap, "", 10)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 1)

	assert.Equal(t, "Templated Event", got[0].Name, "plain key must still resolve")
	assert.Equal(t, "2026-08-15T20:30:00", got[0].StartDate, "templated value must combine source keys")
}

func TestRestExtract_FieldMapTemplatingMissingKey(t *testing.T) {
	t.Parallel()

	// missingkey=error: a template referencing an absent key renders empty
	// without panicking or failing the whole extract.
	events := []map[string]any{
		{"title": "No Time Event", "start_date": "2026-08-15"},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, events, ""))
	}))
	defer srv.Close()

	fieldMap := map[string]string{
		"start_date": "{{.start_date}}T{{.start_time}}",
	}
	source := restSource(srv.URL, fieldMap, "", 10)

	extractor := NewRestExtractor(zerolog.Nop())
	got, err := extractor.Extract(t.Context(), source, &http.Client{})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "", got[0].StartDate, "missing template key must render empty, not panic")
}

// TestFieldMapResolver_InvalidTemplateErrors verifies a malformed template in
// field_map fails config resolution (Extract returns an error), rather than
// being silently accepted and mis-rendered at runtime.
func TestFieldMapResolver_InvalidTemplateErrors(t *testing.T) {
	t.Parallel()

	_, err := newFieldMapResolver(map[string]string{"start_date": "{{.bad"})
	require.Error(t, err, "malformed template must fail resolver construction")
	assert.Contains(t, err.Error(), "start_date", "error must identify the offending field_map key")

	// End-to-end: Extract fails fast with the same error.
	events := []map[string]any{
		{"title": "X", "start_date": "2026-08-15"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showpassPage(t, events, ""))
	}))
	defer srv.Close()

	source := restSource(srv.URL, map[string]string{"start_date": "{{.bad"}, "", 10)
	extractor := NewRestExtractor(zerolog.Nop())
	_, err = extractor.Extract(t.Context(), source, &http.Client{})
	require.Error(t, err, "invalid field_map template must fail the whole extract")
}

func TestFieldMapResolver_Templating(t *testing.T) {
	t.Parallel()

	t.Run("renders non-string JSON values via text/template", func(t *testing.T) {
		t.Parallel()
		resolver, err := newFieldMapResolver(map[string]string{"description": "Seats: {{.capacity}}"})
		require.NoError(t, err)
		item := map[string]any{"capacity": 150.0}
		got := resolver.resolve(item, "description", "", zerolog.Nop())
		assert.Equal(t, "Seats: 150", got, "numbers must be rendered by text/template")
	})

	t.Run("identity mapping bypasses templating", func(t *testing.T) {
		t.Parallel()
		resolver, err := newFieldMapResolver(nil)
		require.NoError(t, err)
		item := map[string]any{"Name": "Identity Event"}
		got := resolver.resolve(item, "name", "Name", zerolog.Nop())
		assert.Equal(t, "Identity Event", got)
	})
}

func TestTorontoCatalogueSampleKeepsAttribution(t *testing.T) {
	t.Parallel()

	// Selected fields from the City of Toronto Festivals & Events CKAN resource.
	// The configured OData feed uses the same field names inside its value array.
	const sample = `{"value":[{
		"id":"c8fc97dc-4b83-43cb-a197-ced64ba710f1",
		"event_name":"Winter Crafts & Cozy Treats: Holiday Season at Scarborough Museum",
		"calendar_date":"2026-12-19T11:00:00-05:00",
		"event_website":"https://www.toronto.ca/explore-enjoy/history-art-culture/museums/scarborough-museum/"
	}]}`
	client := &http.Client{Transport: occurrenceTransport(sample)}
	source, err := LoadSourceConfig(filepath.Join(findRepoRoot(t), "configs", "sources", "city-of-toronto-events.yaml"), zerolog.Nop())
	require.NoError(t, err)

	extractor := NewRestExtractor(zerolog.Nop())
	rows, err := extractor.Extract(t.Context(), source, client)
	require.NoError(t, err)
	require.Len(t, rows, 1)

	event, err := NormalizeRawEvent(rows[0], source, time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Equal(t, "Winter Crafts & Cozy Treats: Holiday Season at Scarborough Museum", event.Name)
	require.Equal(t, "OGL-Toronto", event.License)
	require.Equal(t, "Contains information licensed under the Open Government Licence – Toronto.", event.AttributionText)
	require.Equal(t, "https://open.toronto.ca/dataset/festivals-events/", event.AttributionURL)
	require.NotNil(t, event.Source)
	require.Equal(t, event.License, event.Source.License)
	require.Equal(t, event.AttributionText, event.Source.AttributionText)
	require.Equal(t, event.AttributionURL, event.Source.AttributionURL)
}
