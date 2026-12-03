package scraper

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

const (
	encodedEventName        = "Drinkin&#39; &amp; Thinkin&#8217; &quot;Tonight&quot;"
	decodedEventName        = "Drinkin' & Thinkin’ \"Tonight\""
	encodedEventDescription = "R&D meets &amp;amp; &bogus;"
	decodedEventDescription = "R&D meets &amp; &bogus;"
)

func TestEventTextJSONLD(t *testing.T) {
	t.Parallel()
	event := map[string]any{
		"@type": "Event", "@id": "pub-quiz", "startDate": testNow().AddDate(0, 0, 1).Format(time.RFC3339),
		"name": map[string]string{"@value": encodedEventName}, "description": encodedEventDescription + " &notreal;",
		"url": "https://example.org/pub-quiz",
	}
	raw, err := json.Marshal(event)
	require.NoError(t, err)
	source := SourceConfig{Name: "test-calendar", URL: "https://example.org/"}
	input, err := NormalizeJSONLDEvent(raw, source)
	require.NoError(t, err)
	require.Equal(t, decodedEventName, input.Name)
	require.Equal(t, decodedEventDescription+" &notreal;", input.Description)
	require.Equal(t, "pub-quiz", input.Source.EventID)

	event["name"] = decodedEventName
	event["@id"] = "pub-quiz-2"
	event["description"] = "Already plain & ready."
	event["startDate"] = testNow().AddDate(0, 0, 2).Format(time.RFC3339)
	decoded, err := json.Marshal(event)
	require.NoError(t, err)
	input, err = NormalizeJSONLDEvent(decoded, source)
	require.NoError(t, err)
	require.Equal(t, decodedEventName, input.Name)
	require.Equal(t, "Already plain & ready.", input.Description)

	grouped, skipped := groupJSONLDEvents([]json.RawMessage{raw, decoded}, source, 0, zerolog.Nop())
	require.Zero(t, skipped)
	require.Len(t, grouped, 2, "distinct source event IDs remain separate")
	require.Equal(t, "pub-quiz", grouped[0].Source.EventID)
	require.Equal(t, "pub-quiz-2", grouped[1].Source.EventID)
	require.Equal(t, decodedEventName, grouped[0].Name)
	require.Equal(t, decodedEventName, grouped[1].Name)
}

func TestEventTextHTMLSelectors(t *testing.T) {
	t.Parallel()
	html := fmt.Sprintf(`<!doctype html><article><h2>%s</h2><p>%s</p><time datetime="%s"></time></article>`,
		encodedEventName, encodedEventDescription+" &amp;notreal; &copy", testNow().AddDate(0, 0, 1).Format(time.RFC3339))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, html)
	}))
	t.Cleanup(server.Close)
	source := SourceConfig{Name: "test-calendar", URL: server.URL, Selectors: SelectorConfig{
		EventList: "article", Name: "h2", Description: "p", StartDate: "time",
	}}

	t.Run("Colly", func(t *testing.T) {
		rows, _, err := newTestExtractor().ScrapeWithSelectors(t.Context(), source)
		require.NoError(t, err)
		inputs, skipped := normalizeRawEvents(rows, source, 0, zerolog.Nop(), testNow())
		require.Zero(t, skipped)
		require.Len(t, inputs, 1)
		require.Equal(t, decodedEventName, inputs[0].Name)
		require.Equal(t, decodedEventDescription+" &notreal; ©", inputs[0].Description)
	})
	t.Run("headless DOM", func(t *testing.T) {
		rows, _, err := extractEventsFromHTML(html, source, server.URL)
		require.NoError(t, err)
		inputs, skipped := normalizeRawEvents(rows, source, 0, zerolog.Nop(), testNow())
		require.Zero(t, skipped)
		require.Len(t, inputs, 1)
		require.Equal(t, decodedEventName, inputs[0].Name)
		require.Equal(t, decodedEventDescription+" &notreal; ©", inputs[0].Description)
	})
}

func TestEventTextHeadlessIntercept(t *testing.T) {
	t.Parallel()
	data, err := json.Marshal(map[string]any{"events": []map[string]string{{
		"title": encodedEventName, "description": encodedEventDescription,
		"start": testNow().AddDate(0, 0, 1).Format(time.RFC3339), "url": "https://example.org/pub-quiz",
	}}})
	require.NoError(t, err)
	intercept := &InterceptConfig{ResultsPath: "events", FieldMap: map[string]string{
		"name": "title", "description": "description", "start_date": "start", "url": "url",
	}}
	extractor := &RodExtractor{logger: zerolog.Nop()}
	rows := extractor.parseInterceptedBody(string(data), intercept, "test-calendar")
	source := SourceConfig{Name: "test-calendar", URL: "https://example.org/"}
	inputs, skipped := normalizeRawEvents(rows, source, 0, zerolog.Nop(), testNow())
	require.Zero(t, skipped)
	require.Len(t, inputs, 1)
	require.Equal(t, decodedEventName, inputs[0].Name)
	require.Equal(t, decodedEventDescription, inputs[0].Description)
	require.Equal(t, "https://example.org/pub-quiz", inputs[0].Source.EventID)
}

func TestEventTextPreservesURLLessSourceID(t *testing.T) {
	t.Parallel()
	start := testNow().AddDate(0, 0, 1).Format(time.RFC3339)
	data := fmt.Sprintf(`{"events":[{"name":%q,"start":%q}]}`, encodedEventName, start)
	intercept := &InterceptConfig{ResultsPath: "events", FieldMap: map[string]string{
		"name": "name", "start_date": "start",
	}}
	extractor := &RodExtractor{logger: zerolog.Nop()}
	rows := extractor.parseInterceptedBody(data, intercept, "test-calendar")
	source := SourceConfig{Name: "test-calendar", URL: "https://example.org/"}
	inputs, skipped := normalizeRawEvents(rows, source, 0, zerolog.Nop(), testNow())
	require.Zero(t, skipped)
	require.Len(t, inputs, 1)
	require.Equal(t, decodedEventName, inputs[0].Name)
	require.Equal(t, eventIDFromRaw(RawEvent{Name: encodedEventName, StartDate: start}, source), inputs[0].Source.EventID)
}

func TestEventTextICS(t *testing.T) {
	t.Parallel()
	start := time.Now().UTC().AddDate(0, 0, 2).Format("20060102T150405Z")
	data := strings.Join([]string{
		"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Togather//Tests//EN", "BEGIN:VEVENT",
		"UID:test-pub-quiz", "DTSTAMP:" + start, "DTSTART:" + start, "RRULE:FREQ=DAILY;COUNT=2",
		"SUMMARY:" + encodedEventName + " &amp;amp;",
		"DESCRIPTION:<b>" + encodedEventDescription + " &notreal;</b><script>discard me</script>",
		"END:VEVENT", "END:VCALENDAR", "",
	}, "\r\n")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/calendar")
		_, _ = fmt.Fprint(w, data)
	}))
	t.Cleanup(server.Close)
	extractor := NewICSExtractor(server.Client(), 0, false, zerolog.Nop())
	inputs, _, err := extractor.Extract(t.Context(), SourceConfig{Name: "test-calendar", URL: server.URL}, config.ICSConfig{})
	require.NoError(t, err)
	require.Len(t, inputs, 2)
	for _, input := range inputs {
		require.Equal(t, decodedEventName+" &amp;", input.Name)
		require.Equal(t, decodedEventDescription+" &notreal;", input.Description)
		require.NotNil(t, input.Recurrence)
		require.Equal(t, decodedEventName+" &amp;", input.Recurrence.SeriesName)
		require.Equal(t, "test-calendar:test-pub-quiz", input.Recurrence.ExternalKey)
	}
}

func TestEventTextBatchIngest(t *testing.T) {
	t.Parallel()
	start := time.Now().UTC().AddDate(0, 0, 2).Format(time.RFC3339)
	storedInput := make(chan events.EventInput, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/events:batch" {
			var body struct {
				Events []events.EventInput `json:"events"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Events) != 1 {
				t.Errorf("unexpected batch: %v, %v", body.Events, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			// The shared event-creation path normalizes this input before it
			// validates the text and computes any dedup hash.
			storedInput <- events.NormalizeEventInput(body.Events[0])
			_, _ = fmt.Fprint(w, `{"events_created":1}`)
			return
		}
		if r.URL.Path == "/robots.txt" {
			return
		}
		_, _ = fmt.Fprintf(w, `<!doctype html><script type="application/ld+json">
			{"@type":"Event","@id":"pub-quiz","name":%q,"description":%q,"startDate":%q}
		</script>`, encodedEventName, "<p>"+encodedEventDescription+" &notreal;</p>", start)
	}))
	t.Cleanup(server.Close)

	scraper := NewScraper(NewIngestClient(server.URL, "test-key"), nil, zerolog.Nop())
	result, err := scraper.ScrapeURL(t.Context(), server.URL, ScrapeOptions{})
	require.NoError(t, err)
	require.NoError(t, result.Error)
	require.Equal(t, 1, result.EventsCreated)
	stored := <-storedInput
	require.Equal(t, decodedEventName, stored.Name)
	require.Equal(t, decodedEventDescription+" &notreal;", stored.Description)
	require.Equal(t, "pub-quiz", stored.Source.EventID)
}
