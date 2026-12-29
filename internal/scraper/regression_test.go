package scraper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

const regressionCorpusDir = "testdata/regression"

type regressionRequest struct {
	Method       string              `json:"method"`
	URL          string              `json:"url"`
	BodyFile     string              `json:"body_file"`
	Status       int                 `json:"status"`
	Headers      map[string][]string `json:"headers"`
	ResponseFile string              `json:"response_file"`
}

type regressionRequestKey struct {
	method string
	url    string
	body   string
}

func (k regressionRequestKey) String() string {
	if k.body == "" {
		return fmt.Sprintf("%s %s", k.method, k.url)
	}
	return fmt.Sprintf("%s %s with body %q", k.method, k.url, k.body)
}

type regressionResponse struct {
	key    regressionRequestKey
	status int
	header http.Header
	body   []byte
	used   bool
}

// regressionTransport serves every request from the case directory. A mismatch
// is saved even if the scraper treats that request's error as non-fatal.
type regressionTransport struct {
	mu         sync.Mutex
	responses  []regressionResponse
	unexpected []string
}

func loadRegressionTransport(t *testing.T, root *os.Root) *regressionTransport {
	t.Helper()

	manifest, err := root.ReadFile("requests.json")
	require.NoError(t, err)
	var requests []regressionRequest
	decoder := json.NewDecoder(bytes.NewReader(manifest))
	decoder.DisallowUnknownFields()
	require.NoError(t, decoder.Decode(&requests))
	require.ErrorIs(t, decoder.Decode(new(any)), io.EOF, "requests.json must contain exactly one array")
	require.NotEmpty(t, requests, "requests.json must contain at least one request")

	transport := &regressionTransport{}
	for index, request := range requests {
		label := fmt.Sprintf("requests.json entry %d", index+1)
		require.NotEmpty(t, request.Method, label)
		parsed, err := url.Parse(request.URL)
		require.NoError(t, err, label)
		require.Contains(t, []string{"http", "https"}, parsed.Scheme, label)
		require.NotEmpty(t, parsed.Host, label)
		require.NotEmpty(t, request.ResponseFile, label)

		var requestBody []byte
		if request.BodyFile != "" {
			requestBody, err = root.ReadFile(request.BodyFile)
			require.NoError(t, err, label)
		}
		body, err := root.ReadFile(request.ResponseFile)
		require.NoError(t, err, label)

		status := request.Status
		if status == 0 {
			status = http.StatusOK
		}
		require.GreaterOrEqual(t, status, 200, label)
		require.Less(t, status, 600, label)

		header := make(http.Header)
		for name, values := range request.Headers {
			for _, value := range values {
				header.Add(name, value)
			}
		}
		transport.responses = append(transport.responses, regressionResponse{
			key:    regressionRequestKey{request.Method, request.URL, string(requestBody)},
			status: status,
			header: header,
			body:   body,
		})
	}
	return transport
}

func (tr *regressionTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		defer func() { _ = req.Body.Close() }()
		var err error
		body, err = io.ReadAll(req.Body)
		if err != nil {
			tr.mu.Lock()
			tr.unexpected = append(tr.unexpected, fmt.Sprintf("%s %s: read request body: %v", req.Method, req.URL, err))
			tr.mu.Unlock()
			return nil, fmt.Errorf("reading regression request body: %w", err)
		}
	}

	key := regressionRequestKey{req.Method, req.URL.String(), string(body)}
	tr.mu.Lock()
	defer tr.mu.Unlock()

	for index := range tr.responses {
		fixture := &tr.responses[index]
		if fixture.used || fixture.key != key {
			continue
		}
		fixture.used = true
		return &http.Response{
			Status:        fmt.Sprintf("%d %s", fixture.status, http.StatusText(fixture.status)),
			StatusCode:    fixture.status,
			Header:        fixture.header.Clone(),
			Body:          io.NopCloser(bytes.NewReader(fixture.body)),
			ContentLength: int64(len(fixture.body)),
			Request:       req,
		}, nil
	}
	tr.unexpected = append(tr.unexpected, key.String())
	return nil, fmt.Errorf("no remaining regression response for %s", key)
}

func (tr *regressionTransport) mismatches() (unexpected, unused []string) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for index, response := range tr.responses {
		if !response.used {
			unused = append(unused, fmt.Sprintf("entry %d: %s", index+1, response.key))
		}
	}
	return append([]string(nil), tr.unexpected...), unused
}

type regressionSnapshot struct {
	Tier            int                 `json:"tier"`
	EventsFound     int                 `json:"events_found"`
	EventsSubmitted int                 `json:"events_submitted"`
	QualityWarnings []string            `json:"quality_warnings"`
	Events          []events.EventInput `json:"events"`
}

func TestScraperRegressionCorpus(t *testing.T) {
	t.Setenv("DEFAULT_TIMEZONE", "America/Toronto")
	entries, err := os.ReadDir(regressionCorpusDir)
	require.NoError(t, err)
	cases := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		cases++
		t.Run(entry.Name(), func(t *testing.T) {
			runRegressionCase(t, filepath.Join(regressionCorpusDir, entry.Name()))
		})
	}
	require.Positive(t, cases, "regression corpus is empty")
}

func runRegressionCase(t *testing.T, dir string) {
	t.Helper()
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, root.Close()) })

	sourcePath := filepath.Join(dir, "source.yaml")
	logger := zerolog.Nop()
	source, err := LoadSourceConfig(sourcePath, logger)
	require.NoError(t, err)
	if source.Tier == 2 && (source.ExtractionMethod == "" || source.ExtractionMethod == "scraper") {
		t.Fatal("the HTTP regression corpus cannot run sources using the headless browser")
	}
	if source.ExtractionMethod == "ics" && source.InsecureSkipVerify {
		t.Fatal("ICS insecure_skip_verify requires a network transport and is unsupported in the regression corpus")
	}

	transport := loadRegressionTransport(t, root)
	now := loadRegressionClock(t, root)
	ingest := NewIngestClient("https://regression.invalid", "")
	ingest.httpClient.Transport = transport
	s := NewScraper(ingest, nil, logger)
	s.eventNow = func() time.Time { return now }
	s.SetDefaultLocation(time.UTC)

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	result, err := s.ScrapeSource(ctx, "", ScrapeOptions{
		SourceFile:  sourcePath,
		DryRun:      true,
		RateLimitMs: 1,
		Transport:   transport,
	})
	unexpected, unused := transport.mismatches()
	if len(unexpected) > 0 {
		t.Errorf("unexpected HTTP requests:\n%s", strings.Join(unexpected, "\n"))
	}
	if len(unused) > 0 {
		t.Errorf("unused HTTP responses:\n%s", strings.Join(unused, "\n"))
	}
	require.NoError(t, err)
	require.NoError(t, result.Error)
	require.NoError(t, ctx.Err())
	if t.Failed() {
		return
	}

	snapshot := regressionSnapshot{
		Tier:            result.Tier,
		EventsFound:     result.EventsFound,
		EventsSubmitted: result.EventsSubmitted,
		QualityWarnings: append([]string{}, result.QualityWarnings...),
		Events:          append([]events.EventInput{}, result.DryRunEvents...),
	}
	actual, err := json.MarshalIndent(snapshot, "", "  ")
	require.NoError(t, err)
	actual = append(actual, '\n')

	const goldenFile = "expected.json"
	if os.Getenv("UPDATE_SCRAPER_REGRESSION") == "1" {
		require.NoError(t, root.WriteFile(goldenFile, actual, 0o644))
		return
	}
	expected, err := root.ReadFile(goldenFile)
	require.NoError(t, err)
	require.Equal(t, string(expected), string(actual), "normalized scrape result changed")
}

func loadRegressionClock(t *testing.T, root *os.Root) time.Time {
	t.Helper()
	data, err := root.ReadFile("clock.txt")
	if errors.Is(err, os.ErrNotExist) {
		return time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	}
	require.NoError(t, err)
	now, err := time.Parse(time.RFC3339, strings.TrimSpace(string(data)))
	require.NoError(t, err, "clock.txt must contain an RFC3339 instant")
	return now.UTC()
}

func TestRegressionTransport(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, root.Close()) })

	const endpoint = "https://calendar.example.org/graphql?page=2"
	const requestBody = `{"query":"{ events { title } }"}`
	require.NoError(t, root.WriteFile("requests.json", []byte(`[
		{"method":"POST","url":"`+endpoint+`","body_file":"query.json","response_file":"data.json","status":201,
		 "headers":{"x-result":["first","second"]}},
		{"method":"POST","url":"`+endpoint+`","body_file":"query.json","response_file":"data.json"},
		{"method":"GET","url":"`+endpoint+`","response_file":"empty.json"}
	]`), 0o644))
	require.NoError(t, root.WriteFile("query.json", []byte(requestBody), 0o644))
	require.NoError(t, root.WriteFile("data.json", []byte("{}"), 0o644))
	require.NoError(t, root.WriteFile("empty.json", nil, 0o644))
	tr := loadRegressionTransport(t, root)

	post := func(body string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint, strings.NewReader(body))
		require.NoError(t, err)
		return tr.RoundTrip(req)
	}
	first, err := post(requestBody)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, first.Body.Close()) })
	require.Equal(t, http.StatusCreated, first.StatusCode)
	require.Equal(t, []string{"first", "second"}, first.Header.Values("X-Result"))
	body, err := io.ReadAll(first.Body)
	require.NoError(t, err)
	require.JSONEq(t, "{}", string(body))

	_, err = post(`{"query":"{ other }"}`)
	require.ErrorContains(t, err, "no remaining regression response")
	second, err := post(requestBody)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, second.Body.Close()) })
	require.Equal(t, http.StatusOK, second.StatusCode)
	_, err = post(requestBody)
	require.ErrorContains(t, err, "no remaining regression response")

	unexpected, unused := tr.mismatches()
	require.Len(t, unexpected, 2)
	require.Contains(t, unexpected[0], "{ other }")
	require.Contains(t, unexpected[1], "{ events { title } }")
	require.Equal(t, []string{"entry 3: GET " + endpoint}, unused)
}
