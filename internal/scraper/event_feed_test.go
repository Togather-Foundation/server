package scraper

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	domainScraper "github.com/Togather-Foundation/server/internal/domain/scraper"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestEventFeedConfigDBRoundTrip(t *testing.T) {
	source := bcTestSource("https://example.org/events")
	source.ExtractionMethod = ExtractionMethodEventFeed
	source.Schedule = "daily"
	source.Feed = &EventFeedConfig{
		Namespaces: map[string]string{"event": "urn:example:events"},
		StartDate:  "event:timing/event:start", EndDate: "event:timing/event:end",
		DateLayout: "2006-01-02 15:04", PageParam: "p",
	}
	_, err := ValidateConfigWithWarnings(source)
	require.NoError(t, err)
	params, err := SourceConfigToUpsertParams(source)
	require.NoError(t, err)
	loaded, err := SourceConfigFromDomain(domainScraper.Source{
		Name: params.Name, URL: params.URL, Schedule: params.Schedule,
		ExtractionMethod: params.ExtractionMethod, FeedConfig: params.FeedConfig,
	}, zerolog.Nop())
	require.NoError(t, err)
	require.Equal(t, source.Feed, loaded.Feed)
	require.Equal(t, source.ExtractionMethod, loaded.ExtractionMethod)

	source.Feed.StartDate = "unknown:start"
	_, err = ValidateConfigWithWarnings(source)
	require.ErrorContains(t, err, "unknown namespace prefix")

	source.Feed.Profile = "bibliocommons"
	_, err = ValidateConfigWithWarnings(source)
	require.ErrorContains(t, err, "defines its own mappings")
}

func TestEventFeedBiblioCommonsProfileParity(t *testing.T) {
	srv, _ := bcFeedServer(t)
	source := bcTestSource(srv.URL + "/rss/events?types=abc")
	source.ExcludeTitlePattern = "^Finding a Job"
	source.ExtractionMethod = ExtractionMethodBiblioCommonsRSS
	s := NewScraper(NewIngestClient("http://unused", "test-key"), nil, zerolog.Nop())
	s.eventNow = func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
	noDelay := time.Duration(0)
	s.bcPageDelay = &noDelay
	opts := ScrapeOptions{DryRun: true}

	legacy, err := s.scrapeConfiguredSource(t.Context(), source, opts)
	require.NoError(t, err)
	require.NoError(t, legacy.Error)
	require.Equal(t, 3, legacy.EventsFound)
	require.Len(t, legacy.DryRunEvents, 2)

	source.ExtractionMethod = ExtractionMethodEventFeed
	source.Feed = &EventFeedConfig{Profile: "bibliocommons"}
	profile, err := s.scrapeConfiguredSource(t.Context(), source, opts)
	require.NoError(t, err)
	require.NoError(t, profile.Error)
	require.Equal(t, legacy.DryRunEvents, profile.DryRunEvents)
	require.Equal(t, legacy.QualityWarnings, profile.QualityWarnings)
	require.Equal(t, legacy.EventsFound, profile.EventsFound)
}

func TestEventFeedLimitsAfterPastEventFiltering(t *testing.T) {
	dir := filepath.Join(regressionCorpusDir, "rss-event-feed")
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, root.Close()) })
	transport := loadRegressionTransport(t, root)

	logger := zerolog.Nop()
	s := NewScraper(NewIngestClient("https://regression.invalid", ""), nil, logger)
	now := loadRegressionClock(t, root)
	s.eventNow = func() time.Time { return now }
	noDelay := time.Duration(0)
	s.bcPageDelay = &noDelay
	result, err := s.ScrapeSource(t.Context(), "", ScrapeOptions{
		SourceFile: filepath.Join(dir, "source.yaml"),
		DryRun:     true, Limit: 1, Transport: transport,
	})
	require.NoError(t, err)
	require.NoError(t, result.Error)
	unexpected, unused := transport.mismatches()
	require.Empty(t, unexpected)
	require.Empty(t, unused)
	require.Equal(t, 4, result.EventsFound)
	require.Equal(t, 1, result.EventsSubmitted)
	require.Equal(t, "Upcoming workshop", result.DryRunEvents[0].Name)
	require.Contains(t, bcWarningsText(result.QualityWarnings), "result_truncated_by_limit")
}

func TestEventFeedBiblioCommonsWarnsAtShortPageCap(t *testing.T) {
	srv, requests := bcPagedServer(t, 0, 2)
	source := bcTestSource(srv.URL + "/rss/events")
	source.ExtractionMethod = ExtractionMethodEventFeed
	source.Feed = &EventFeedConfig{Profile: "bibliocommons"}
	source.MaxPages = 1

	inputs, warnings, err := newBCTestExtractor().Extract(t.Context(), source)
	require.NoError(t, err)
	require.Len(t, inputs, 2)
	require.Equal(t, 1, requests())
	require.Contains(t, bcWarningsText(warnings), "max_pages_reached")
}
