package scraper

import (
	"testing"

	domainScraper "github.com/Togather-Foundation/server/internal/domain/scraper"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestEnrichmentConfigDatabaseRoundTrip(t *testing.T) {
	t.Parallel()

	config := SourceConfig{
		Name: "enriched-source",
		Tier: 1,
		Enrich: &EnrichConfig{
			URL:              "https://calendar.example.org/events.ics",
			ExtractionMethod: "ics",
			PrimaryKey:       "registration_url",
			SecondaryKey:     "url",
			Fields:           []string{"start_date", "end_date"},
			RequiredFields:   []string{"timed_start"},
			SameLocalDate:    true,
		},
	}
	params, err := SourceConfigToUpsertParams(config)
	require.NoError(t, err)
	require.NotEmpty(t, params.EnrichConfig)
	restored, err := SourceConfigFromDomain(domainScraper.Source{
		Name: params.Name, Tier: params.Tier, EnrichConfig: params.EnrichConfig,
	}, zerolog.Nop())
	require.NoError(t, err)
	require.Equal(t, config.Enrich, restored.Enrich)
}
