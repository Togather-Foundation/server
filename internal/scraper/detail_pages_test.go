package scraper

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

type detailFixtureTransport struct{ calls []string }

func (t *detailFixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.calls = append(t.calls, req.URL.String())
	body := `<html><body><article><h1>TORRE</h1><p class="date">December 17, 2026 / stale 2pm</p><p class="time">7pm</p></article></body></html>`
	if req.URL.Path == "/robots.txt" {
		body = "User-agent: *\nAllow: /\n"
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), Request: req}, nil
}
func TestDetailPagesUsesPublishedDateAndTime(t *testing.T) {
	transport := &detailFixtureTransport{}
	source := SourceConfig{URL: "https://venue.example/events", Timezone: "America/Toronto", Selectors: SelectorConfig{URL: "a", DetailPages: &DetailPagesConfig{MaxPages: 1, Selectors: SelectorConfig{EventList: "article", Name: "h1", ExplicitDate: &ExplicitDateConfig{Date: DateFieldSelector{Selector: ".date", Pattern: `(December \d+, \d{4})`}, StartTime: DateFieldSelector{Selector: ".time"}}}}}}
	listing := []RawEvent{{Name: "TORRE", URL: "https://venue.example/event/torre", StartDate: "2026-12-17T14:00:00-05:00"}, {Name: "Other", URL: "https://venue.example/event/other"}, {Name: "Outside", URL: "https://other.example/event"}}
	result, warnings, err := fetchDetailDates(context.Background(), source, listing, ScrapeOptions{Transport: transport, RateLimitMs: 1}, zerolog.Nop())
	require.NoError(t, err)
	require.Len(t, result, 1)
	require.Len(t, warnings, 1)
	event, err := NormalizeRawEvent(result[0], source, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Equal(t, "2026-12-17T19:00:00-05:00", event.StartDate)
	require.Empty(t, event.EndDate)
	require.Equal(t, listing[0].URL, event.URL)
	require.Equal(t, source.URL, event.Source.URL)
	for _, called := range transport.calls {
		require.NotContains(t, called, "other.example")
	}
}
func TestDetailPagesRejectCrossOriginRedirect(t *testing.T) {
	// The transport checks every request, including redirect hops.
	origin, _ := url.Parse("https://venue.example")
	guard := sameOriginTransport{origin: origin, base: &detailFixtureTransport{}}
	req, _ := http.NewRequest("GET", "https://other.example/event", nil)
	_, err := guard.RoundTrip(req)
	require.Error(t, err)
}

func TestDetailPagesMissingShowTimeDoesNotUseMidnight(t *testing.T) {
	v := &ExplicitDateValues{Date: "December 17, 2026", StartTimeRequired: true}
	start, _, _ := normalizeExplicitDate(v, "America/Toronto", time.Now())
	require.Empty(t, start)
}

func TestDetailPagesCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	transport := &detailFixtureTransport{}
	source := SourceConfig{URL: "https://venue.example/events", Selectors: SelectorConfig{DetailPages: &DetailPagesConfig{MaxPages: 1}}}
	result, _, err := fetchDetailDates(ctx, source, []RawEvent{{URL: "https://venue.example/event"}}, ScrapeOptions{Transport: transport}, zerolog.Nop())
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, result)
	require.Empty(t, transport.calls)
}

func TestDetailListingAnchorIsEventContainer(t *testing.T) {
	html := `<html><body><a class="event" href="/event/torre"><span class="title">TORRE</span></a></body></html>`
	cfg := SourceConfig{URL: "https://venue.example/events", Selectors: SelectorConfig{EventList: "a.event", Name: ".title", URL: "a.event"}}
	extractor := newTestExtractor()
	extractor.transport = explicitFixtureTransport(html)
	tier1, _, err := extractor.ScrapeWithSelectors(context.Background(), cfg)
	require.NoError(t, err)
	tier2, _, err := extractEventsFromHTML(html, cfg, cfg.URL)
	require.NoError(t, err)
	for _, got := range [][]RawEvent{tier1, tier2} {
		require.Len(t, got, 1)
		require.Equal(t, "https://venue.example/event/torre", got[0].URL)
	}
}
