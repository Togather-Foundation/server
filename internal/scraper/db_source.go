package scraper

import (
	"encoding/json"
	"fmt"

	"github.com/rs/zerolog"

	"github.com/Togather-Foundation/server/internal/domain/events"
	domainScraper "github.com/Togather-Foundation/server/internal/domain/scraper"
)

// unmarshalJSON is a generic helper that unmarshals JSON data into the target type.
// Returns a zero value of T if data is empty/nil or unmarshal fails.
func unmarshalJSON[T any](data json.RawMessage) T {
	var zero T
	if len(data) == 0 {
		return zero
	}
	if err := json.Unmarshal(data, &zero); err != nil {
		return zero
	}
	return zero
}

// SourceConfigFromDomain converts a domain/scraper.Source (read from the DB)
// into a SourceConfig suitable for scraping. Selectors are JSON-decoded from
// the JSONB column; an empty/nil Selectors field is valid for Tier 0 sources.
// GraphQLConfig is JSON-decoded for Tier 3 sources; nil for all other tiers.
//
// Emits deprecation warnings for deprecated selector fields (e.g. Description)
// via slog at the Warning level, consistent with YAML config loading.
func SourceConfigFromDomain(src domainScraper.Source, logger zerolog.Logger) (SourceConfig, error) {
	cfg := SourceConfig{
		Name:            src.Name,
		URL:             src.URL,
		URLs:            src.URLs,
		Tier:            src.Tier,
		Schedule:        src.Schedule,
		TrustLevel:      src.TrustLevel,
		License:         src.License,
		AttributionText: src.AttributionText,
		AttributionURL:  src.AttributionURL,
		Domain:          src.Domain,
		TLSFingerprint:  src.TLSFingerprint,
		Enabled:         src.Enabled,
		MaxPages:        src.MaxPages,
		Notes:           src.Notes,
		HorizonDays:     src.HorizonDays,
	}

	if len(src.Selectors) > 0 {
		if err := json.Unmarshal(src.Selectors, &cfg.Selectors); err != nil {
			return SourceConfig{}, fmt.Errorf("decode selectors for %q: %w", src.Name, err)
		}
	}

	// Track original Description presence before normalization for accurate warning.
	hadDescription := cfg.Selectors.Description != ""
	hadDescriptionSelectors := len(cfg.Selectors.DescriptionSelectors) > 0
	normalizeDescriptionSelectors(&cfg)
	cfg.normalized = true

	emitDescriptionDeprecationWarnings(logger, "source", src.Name, hadDescription, hadDescriptionSelectors)

	cfg.ExcludeURLPattern = src.ExcludeURLPattern
	cfg.ExcludeTitlePattern = src.ExcludeTitlePattern
	cfg.EventURLPattern = src.EventURLPattern
	cfg.SkipMultiSessionCheck = src.SkipMultiSessionCheck
	cfg.MultiSessionDurationThreshold = src.MultiSessionDurationThreshold
	cfg.SuppressReviewWarnings = events.NormalizeReviewWarningCodes(src.SuppressReviewWarnings)
	cfg.FollowEventURLs = src.FollowEventURLs
	cfg.Timezone = src.Timezone

	cfg.Headless.WaitSelector = src.HeadlessWaitSelector
	cfg.Headless.WaitTimeoutMs = src.HeadlessWaitTimeoutMs
	cfg.Headless.PaginationBtn = src.HeadlessPaginationBtn
	cfg.Headless.RateLimitMs = src.HeadlessRateLimitMs
	cfg.Headless.WaitNetworkIdle = src.HeadlessWaitNetworkIdle
	cfg.Headless.Undetected = src.HeadlessUndetected
	cfg.Headless.Iframe = unmarshalJSON[*IframeConfig](src.HeadlessIframe)
	cfg.Headless.Intercept = unmarshalJSON[*InterceptConfig](src.HeadlessIntercept)

	if len(src.HeadlessHeaders) > 0 {
		if err := json.Unmarshal(src.HeadlessHeaders, &cfg.Headless.Headers); err != nil {
			return SourceConfig{}, fmt.Errorf("decode headless headers for %q: %w", src.Name, err)
		}
	}

	if len(src.GraphQLConfig) > 0 {
		var gql GraphQLConfig
		if err := json.Unmarshal(src.GraphQLConfig, &gql); err != nil {
			return SourceConfig{}, fmt.Errorf("decode graphql config for %q: %w", src.Name, err)
		}
		cfg.GraphQL = &gql
	}

	if len(src.RestConfig) > 0 {
		var rest RestConfig
		if err := json.Unmarshal(src.RestConfig, &rest); err != nil {
			return SourceConfig{}, fmt.Errorf("decode rest config for %q: %w", src.Name, err)
		}
		cfg.REST = &rest
	}

	if len(src.FeedConfig) > 0 {
		if err := json.Unmarshal(src.FeedConfig, &cfg.Feed); err != nil {
			return SourceConfig{}, fmt.Errorf("decode event feed config for %q: %w", src.Name, err)
		}
	}

	if len(src.EnrichConfig) > 0 {
		if err := json.Unmarshal(src.EnrichConfig, &cfg.Enrich); err != nil {
			return SourceConfig{}, fmt.Errorf("decode enrichment config for %q: %w", src.Name, err)
		}
	}

	if len(src.SitemapConfig) > 0 {
		var sitemap SitemapConfig
		if err := json.Unmarshal(src.SitemapConfig, &sitemap); err != nil {
			return SourceConfig{}, fmt.Errorf("decode sitemap config for %q: %w", src.Name, err)
		}
		cfg.Sitemap = &sitemap
	}

	if len(src.DefaultLocation) > 0 && string(src.DefaultLocation) != "null" {
		var dl DefaultLocationConfig
		if err := json.Unmarshal(src.DefaultLocation, &dl); err != nil {
			return SourceConfig{}, fmt.Errorf("decode default location for %q: %w", src.Name, err)
		}
		cfg.DefaultLocation = &dl
	}

	if src.LastScrapedAt != nil {
		cfg.LastScrapedAt = src.LastScrapedAt
	}

	cfg.ExtractionMethod = src.ExtractionMethod
	cfg.InsecureSkipVerify = src.InsecureSkipVerify
	cfg.JobTimeoutSeconds = src.JobTimeoutSeconds
	cfg.RequestTimeoutSeconds = src.RequestTimeoutSeconds
	cfg.MaxBodyBytes = src.MaxBodyBytes

	return cfg, nil
}
