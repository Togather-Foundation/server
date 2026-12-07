package scraper

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fixtureServer starts a test HTTP server that serves files from testdata/.
// It returns the server and a helper that returns the full URL for a given fixture filename.
func fixtureServer(t *testing.T) (*httptest.Server, func(string) string) {
	t.Helper()
	srv := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	t.Cleanup(srv.Close)
	return srv, func(name string) string {
		return srv.URL + "/" + name
	}
}

// ---- FetchAndExtractJSONLD tests (via httptest) -----------------------------------------

func TestFetchAndExtractJSONLD_Fixtures(t *testing.T) {
	_, urlFor := fixtureServer(t)

	tests := []struct {
		name          string
		fixture       string
		wantCount     int
		wantErr       bool
		wantErrSubstr string
	}{
		{
			name:      "single event",
			fixture:   "single_event.html",
			wantCount: 1,
		},
		{
			name:      "graph with mixed types",
			fixture:   "graph_events.html",
			wantCount: 2,
		},
		{
			name:      "top-level array of events",
			fixture:   "array_events.html",
			wantCount: 2,
		},
		{
			name:      "itemlist wrapping events",
			fixture:   "itemlist_events.html",
			wantCount: 2,
		},
		{
			name:      "no json-ld at all",
			fixture:   "no_jsonld.html",
			wantCount: 0,
		},
		{
			// Malformed JSON-LD is skipped (logged) rather than aborting extraction.
			// A single bad script block should not discard all events on the page.
			name:      "malformed json-ld",
			fixture:   "malformed_jsonld.html",
			wantCount: 0,
		},
		{
			name:      "event with string location",
			fixture:   "string_location.html",
			wantCount: 1,
		},
		{
			name:      "multiple events same show (Pattern 1)",
			fixture:   "multiple_events_same_show.html",
			wantCount: 4, // 3 Hamlet + 1 Tempest (raw extraction, no grouping)
		},
		{
			name:      "eventseries with subevents (Pattern 2)",
			fixture:   "eventseries_subevents.html",
			wantCount: 1, // parent EventSeries only; subEvents are inline
		},
		{
			name:      "event with single subevent (Pattern 4)",
			fixture:   "subevent_single.html",
			wantCount: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			events, err := FetchAndExtractJSONLD(context.Background(), urlFor(tc.fixture), nil)
			if tc.wantErr {
				require.Error(t, err)
				if tc.wantErrSubstr != "" {
					assert.Contains(t, err.Error(), tc.wantErrSubstr)
				}
				return
			}
			require.NoError(t, err)
			assert.Len(t, events, tc.wantCount)
		})
	}
}

func TestJSONLDEventSubtypes(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("testdata", "event_subtypes.html"))
	require.NoError(t, err)

	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(fixture))
	require.NoError(t, err)
	rawEvents, err := extractFromDocument(doc)
	require.NoError(t, err)

	want := []struct {
		name       string
		typeName   string
		identifier string
	}{
		{"Evening Concert", "MusicEvent", "concert-1"},
		{"Winter Play", "TheaterEvent", "stage-1"},
		{"Winter Exhibition", "ExhibitionEvent", "gallery-1"},
		{"Weekly Jazz", "EventSeries", "series-1"},
		{"Winter Social", "Event", "general-1"},
		{"Winter Festival", "Festival", "festival-1"},
	}
	require.Equal(t, len(want), len(rawEvents), "extracted events")

	source := SourceConfig{Name: "local-calendar", URL: "https://example.org/calendar", License: "CC0-1.0"}
	eventInputs, skipped := groupJSONLDEvents(rawEvents, source, 0, zerolog.Nop())
	require.Zero(t, skipped)
	require.Len(t, eventInputs, len(want))

	for i, expected := range want {
		got := eventInputs[i]
		assert.Equal(t, expected.name, got.Name)
		assert.Equal(t, expected.typeName, got.Type)
		require.NotNil(t, got.Source)
		assert.Equal(t, expected.identifier, got.Source.EventID)
		assert.Equal(t, source.Name, got.Source.Name)
		assert.Equal(t, source.URL, got.Source.URL)
		assert.Equal(t, source.License, got.Source.License)
	}
}

// ---- extractEvents unit tests -----------------------------------------------------------

func TestExtractEvents_SingleEvent(t *testing.T) {
	input := `{"@context":"https://schema.org","@type":"Event","name":"Solo Show","startDate":"2026-01-01"}`
	events, err := extractEvents([]byte(input))
	require.NoError(t, err)
	assert.Len(t, events, 1)
	assertEventName(t, events[0], "Solo Show")
}

func TestExtractEvents_EventSeries(t *testing.T) {
	input := `{"@context":"https://schema.org","@type":"EventSeries","name":"Weekly Jazz","startDate":"2026-01-01"}`
	events, err := extractEvents([]byte(input))
	require.NoError(t, err)
	assert.Len(t, events, 1)
	assertEventName(t, events[0], "Weekly Jazz")
}

func TestExtractEvents_NonEventSkipped(t *testing.T) {
	input := `{"@context":"https://schema.org","@type":"Organization","name":"ACME Corp"}`
	events, err := extractEvents([]byte(input))
	require.NoError(t, err)
	assert.Empty(t, events)
}

func TestExtractEvents_TopLevelArray(t *testing.T) {
	input := `[
		{"@context":"https://schema.org","@type":"Event","name":"Alpha"},
		{"@context":"https://schema.org","@type":"Event","name":"Beta"},
		{"@context":"https://schema.org","@type":"Organization","name":"Skip Me"}
	]`
	events, err := extractEvents([]byte(input))
	require.NoError(t, err)
	assert.Len(t, events, 2)
}

func TestExtractEvents_GraphContainer(t *testing.T) {
	input := `{
		"@context":"https://schema.org",
		"@graph":[
			{"@type":"Organization","name":"Org"},
			{"@type":"Event","name":"Graph Event A"},
			{"@type":"Event","name":"Graph Event B"}
		]
	}`
	events, err := extractEvents([]byte(input))
	require.NoError(t, err)
	assert.Len(t, events, 2)
}

func TestExtractEvents_ItemList(t *testing.T) {
	input := `{
		"@context":"https://schema.org",
		"@type":"ItemList",
		"itemListElement":[
			{"@type":"ListItem","position":1,"item":{"@type":"Event","name":"Workshop"}},
			{"@type":"ListItem","position":2,"item":{"@type":"Event","name":"Seminar"}},
			{"@type":"ListItem","position":3,"item":{"@type":"Organization","name":"Skip"}}
		]
	}`
	events, err := extractEvents([]byte(input))
	require.NoError(t, err)
	assert.Len(t, events, 2)
}

func TestExtractEvents_StringLocation(t *testing.T) {
	input := `{"@context":"https://schema.org","@type":"Event","name":"Reading","location":"Glad Day Bookshop"}`
	events, err := extractEvents([]byte(input))
	require.NoError(t, err)
	assert.Len(t, events, 1)
}

func TestExtractEvents_InvalidJSON(t *testing.T) {
	input := `{this is not valid json`
	_, err := extractEvents([]byte(input))
	require.Error(t, err)
}

func TestExtractEvents_EmptyInput(t *testing.T) {
	events, err := extractEvents([]byte(""))
	require.NoError(t, err)
	assert.Empty(t, events)
}

func TestExtractEvents_SchemaOrgPrefixedType(t *testing.T) {
	input := `{"@context":"https://schema.org","@type":"https://schema.org/Event","name":"Prefixed"}`
	events, err := extractEvents([]byte(input))
	require.NoError(t, err)
	assert.Len(t, events, 1)
}

// ---- RobotsAllowed tests ---------------------------------------------------------------

func TestRobotsAllowed_NoRobotsFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	allowed, err := RobotsAllowed(context.Background(), srv.URL+"/events", ScraperUserAgent, nil)
	require.NoError(t, err)
	assert.True(t, allowed, "missing robots.txt should allow all")
}

func TestRobotsAllowed_AllowAll(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("User-agent: *\nAllow: /\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	allowed, err := RobotsAllowed(context.Background(), srv.URL+"/events", ScraperUserAgent, nil)
	require.NoError(t, err)
	assert.True(t, allowed)
}

func TestRobotsAllowed_DisallowAll(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("User-agent: *\nDisallow: /\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	allowed, err := RobotsAllowed(context.Background(), srv.URL+"/events", ScraperUserAgent, nil)
	require.NoError(t, err)
	assert.False(t, allowed)
}

func TestRobotsAllowed_DisallowSpecificAgent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("User-agent: Togather-SEL-Scraper\nDisallow: /\n\nUser-agent: *\nAllow: /\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	allowed, err := RobotsAllowed(context.Background(), srv.URL+"/events", ScraperUserAgent, nil)
	require.NoError(t, err)
	assert.False(t, allowed)
}

// ---- FetchFullDescription tests ---------------------------------------------------------

func TestFetchFullDescription(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		body     string
		wantSubs string // substring that must appear in result (empty = empty result expected)
	}{
		{
			name: "tribe-events-content selector",
			body: `<html><body>
				<div class="tribe-events-content">
					<p>This is the full event description from the tribe events content area.</p>
					<p>It has multiple paragraphs with enough content to exceed fifty characters.</p>
				</div>
			</body></html>`,
			wantSubs: "full event description",
		},
		{
			name: "fallback to entry-content selector",
			body: `<html><body>
				<div class="entry-content">
					<p>This fallback description comes from the generic WordPress entry-content div.</p>
				</div>
			</body></html>`,
			wantSubs: "fallback description",
		},
		{
			name: "fallback to article p selector",
			body: `<html><body>
				<article>
					<p>This is from an article paragraph and should be long enough to pass the fifty char threshold.</p>
				</article>
			</body></html>`,
			wantSubs: "from an article",
		},
		{
			name:     "no matching selector returns empty",
			body:     `<html><body><div class="unrelated"><span>Short</span></div></body></html>`,
			wantSubs: "",
		},
		{
			name: "content shorter than 50 runes falls through",
			body: `<html><body>
				<div class="tribe-events-content"><p>Too short</p></div>
				<div class="entry-content">
					<p>This entry-content paragraph is long enough to exceed fifty characters comfortably.</p>
				</div>
			</body></html>`,
			wantSubs: "entry-content paragraph",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			got := FetchFullDescription(context.Background(), srv.URL, nil)
			if tc.wantSubs == "" {
				if got != "" {
					t.Errorf("FetchFullDescription: expected empty, got %q", got)
				}
				return
			}
			if !strings.Contains(got, tc.wantSubs) {
				t.Errorf("FetchFullDescription: result %q does not contain %q", got, tc.wantSubs)
			}
		})
	}
}

func TestFetchFullDescription_HTTPError(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "internal server error", http.StatusInternalServerError)
	}))
	defer srv.Close()

	got := FetchFullDescription(context.Background(), srv.URL, nil)
	if got != "" {
		t.Errorf("FetchFullDescription on 500: expected empty, got %q", got)
	}
}

// ---- Fixture-file sanity tests ---------------------------------------------------------

func TestFixtureFilesExist(t *testing.T) {
	fixtures := []string{
		"single_event.html",
		"graph_events.html",
		"array_events.html",
		"itemlist_events.html",
		"no_jsonld.html",
		"malformed_jsonld.html",
		"string_location.html",
		"multiple_events_same_show.html",
		"eventseries_subevents.html",
		"subevent_single.html",
	}
	for _, f := range fixtures {
		path := filepath.Join("testdata", f)
		_, err := os.Stat(path)
		assert.NoError(t, err, "fixture file should exist: %s", path)
	}
}

// ---- CheckRedirect non-mutation tests --------------------------------------------------

// TestCheckRedirect_FetchAndExtractJSONLD verifies that FetchAndExtractJSONLD
// does not mutate the caller's *http.Client by setting CheckRedirect on it.
func TestCheckRedirect_FetchAndExtractJSONLD(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html><html><head>
<script type="application/ld+json">
{"@context":"https://schema.org","@type":"Event","name":"Test Event","startDate":"2026-01-01"}
</script>
</head><body></body></html>`))
	}))
	t.Cleanup(srv.Close)

	// Sentinel: a CheckRedirect that is NOT the one jsonld.go installs.
	sentinel := func(req *http.Request, via []*http.Request) error { return nil }
	client := &http.Client{CheckRedirect: sentinel}

	_, err := FetchAndExtractJSONLD(context.Background(), srv.URL+"/", client)
	require.NoError(t, err)

	// The caller's CheckRedirect must still be the sentinel, not replaced.
	// reflect.ValueOf(fn) is not comparable for funcs, so we use a nil check +
	// a side-channel: set sentinel to nil on mutation (impossible since we just
	// called it). Instead we verify the field pointer identity is preserved by
	// checking it is not nil (which the fixed code guarantees by never touching
	// the original client).
	require.NotNil(t, client.CheckRedirect,
		"FetchAndExtractJSONLD must not nil-out caller's CheckRedirect")

	// Call the sentinel to confirm it is still the original function (it returns
	// nil, which is how we distinguish it from http.ErrUseLastResponse).
	gotErr := client.CheckRedirect(nil, nil)
	require.NoError(t, gotErr,
		"caller's CheckRedirect was replaced by the SSRF-guard (returns ErrUseLastResponse)")
}

// TestCheckRedirect_FetchFullDescription verifies that FetchFullDescription
// does not mutate the caller's *http.Client by setting CheckRedirect on it.
func TestCheckRedirect_FetchFullDescription(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html><html><body><p>Some page content.</p></body></html>`))
	}))
	t.Cleanup(srv.Close)

	sentinel := func(req *http.Request, via []*http.Request) error { return nil }
	client := &http.Client{CheckRedirect: sentinel}

	_ = FetchFullDescription(context.Background(), srv.URL+"/", client)

	require.NotNil(t, client.CheckRedirect,
		"FetchFullDescription must not nil-out caller's CheckRedirect")

	gotErr := client.CheckRedirect(nil, nil)
	require.NoError(t, gotErr,
		"caller's CheckRedirect was replaced by the SSRF-guard (returns ErrUseLastResponse)")
}

// ---- Multi-occurrence integration tests -------------------------------------------------
//
// These tests exercise the full Tier 0 pipeline for the three multi-occurrence
// patterns: FetchAndExtractJSONLD (extraction) → groupJSONLDEvents (grouping +
// NormalizeJSONLDEvent + subEvent parsing). This is the integration test for
// bead srv-03air.

func TestMultiOccurrenceFixtures_Integration(t *testing.T) {
	_, urlFor := fixtureServer(t)
	logger := zerolog.Nop()

	tests := []struct {
		name            string
		fixture         string
		wantEvents      int   // distinct EventInput objects after grouping
		wantOccurrences []int // len(Occurrences) per EventInput, in order
		wantFirstName   string
	}{
		{
			name:            "Pattern 1: separate events grouped by URL+Name",
			fixture:         "multiple_events_same_show.html",
			wantEvents:      2,           // Hamlet (grouped) + Tempest (standalone)
			wantOccurrences: []int{3, 0}, // 3 Hamlet occurrences, Tempest has 0 (single event)
			wantFirstName:   "Hamlet",
		},
		{
			name:            "Pattern 2: EventSeries with subEvent array",
			fixture:         "eventseries_subevents.html",
			wantEvents:      1,
			wantOccurrences: []int{3}, // 3 subEvents unfolded into Occurrences
			wantFirstName:   "Jazz Festival 2026",
		},
		{
			name:            "Pattern 4: Event with single subEvent object",
			fixture:         "subevent_single.html",
			wantEvents:      1,
			wantOccurrences: []int{1}, // 1 subEvent unfolded
			wantFirstName:   "Workshop Series",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Step 1: Extract raw JSON-LD events from the fixture HTML.
			rawEvents, err := FetchAndExtractJSONLD(context.Background(), urlFor(tc.fixture), nil)
			require.NoError(t, err, "extraction must succeed")

			// Step 2: Run grouping + normalisation pipeline.
			source := SourceConfig{Name: "integration-test"}
			eventInputs, skipped := groupJSONLDEvents(rawEvents, source, 0, logger)
			assert.Zero(t, skipped, "no events should be skipped")
			require.Len(t, eventInputs, tc.wantEvents, "wrong number of EventInputs")

			// Step 3: Verify occurrence counts per event.
			for i, wantOccs := range tc.wantOccurrences {
				got := len(eventInputs[i].Occurrences)
				assert.Equalf(t, wantOccs, got,
					"EventInput[%d] (%s): wrong occurrence count", i, eventInputs[i].Name)
			}

			// Step 4: Verify the first event's name.
			assert.Equal(t, tc.wantFirstName, eventInputs[0].Name,
				"first EventInput should have the expected name")
		})
	}
}

// ---- helpers ---------------------------------------------------------------------------

// assertEventName unmarshals a raw JSON event and checks its "name" field.
func assertEventName(t *testing.T, raw json.RawMessage, want string) {
	t.Helper()
	var obj struct {
		Name string `json:"name"`
	}
	require.NoError(t, json.Unmarshal(raw, &obj))
	assert.Equal(t, want, obj.Name)
}
