package scraper

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/andybalholm/cascadia"
	"github.com/rs/zerolog"
	"gopkg.in/yaml.v3"
)

const (
	msgDescriptionDeprecatedBoth = "selectors.description: deprecated; both description and description_selectors are set — description takes precedence (description_selectors will be ignored). Use description_selectors only; description will be removed in a future version."
	msgDescriptionDeprecated     = "selectors.description: deprecated — use description_selectors (array) instead. description will be removed in a future version."
)

// emitDescriptionDeprecationWarnings logs deprecation warnings for the
// deprecated selectors.description field via zerolog. The key parameter
// should be "file" when loading from YAML or "source" when loading from DB.
// The identifier is the file path or source name respectively.
func emitDescriptionDeprecationWarnings(logger zerolog.Logger, key string, identifier string, hadDescription bool, hadDescriptionSelectors bool) {
	if !hadDescription {
		return
	}
	if hadDescriptionSelectors {
		logger.Warn().Str(key, identifier).Str("warning", msgDescriptionDeprecatedBoth).Msg("source config warning")
	} else {
		logger.Warn().Str(key, identifier).Str("warning", msgDescriptionDeprecated).Msg("source config warning")
	}
}

// SourceConfig defines a scrape source loaded from a YAML config file.
type SourceConfig struct {
	// ExcludeURLPattern and ExcludeTitlePattern drop matching events in every tier.
	// Empty patterns disable exclusion; either pattern matching is sufficient.
	ExcludeURLPattern   string `yaml:"exclude_url_pattern,omitempty" json:"exclude_url_pattern,omitempty"`
	ExcludeTitlePattern string `yaml:"exclude_title_pattern,omitempty" json:"exclude_title_pattern,omitempty"`
	Name                string `yaml:"name"            json:"name"`
	// URL is the primary entry-point URL for this source. When URLs is also
	// set, URL is not validated and not used for fetching — GetURLs() returns
	// URLs instead, and URL is stored only as human-readable metadata (e.g. in
	// scraper_run records). See also: ValidateConfig for the url-skip behaviour.
	URL             string   `yaml:"url"               json:"url"`
	URLs            []string `yaml:"urls,omitempty"    json:"urls,omitempty"`
	Tier            int      `yaml:"tier"              json:"tier"`
	Schedule        string   `yaml:"schedule"          json:"schedule"`
	TrustLevel      int      `yaml:"trust_level"       json:"trust_level"`
	License         string   `yaml:"license"           json:"license"`
	AttributionText string   `yaml:"attribution_text" json:"attribution_text,omitempty"`
	AttributionURL  string   `yaml:"attribution_url" json:"attribution_url,omitempty"`
	// Domain is the default event_domain for events scraped from this source. Valid values: arts, music, culture, sports, community, education, general. Empty means no override; events fall back to schema.org @type-to-domain mapping (defaulting to 'arts').
	Domain string `yaml:"domain,omitempty"   json:"domain,omitempty"`
	// TLSFingerprint enables TLS fingerprint spoofing for this source.
	// Valid values: "" (disabled, default), "chrome_auto" (uTLS Chrome fingerprint, tracked automatically).
	// When set, all HTTP requests for this source will mimic the specified browser's
	// TLS handshake to bypass WAF detection (e.g. Akamai, Cloudflare).
	// Not used by Tier 2 (Rod headless browser).
	TLSFingerprint  string         `yaml:"tls_fingerprint,omitempty" json:"tls_fingerprint,omitempty"`
	Enabled         bool           `yaml:"enabled"           json:"enabled"`
	EventURLPattern string         `yaml:"event_url_pattern" json:"event_url_pattern"`
	MaxPages        int            `yaml:"max_pages"         json:"max_pages"`
	Notes           string         `yaml:"notes,omitempty"   json:"notes,omitempty"`
	Selectors       SelectorConfig `yaml:"selectors"         json:"selectors"`
	// FollowEventURLs instructs the Tier 0 scraper to fetch each event's detail
	// page to retrieve the full description when the JSON-LD description appears
	// truncated (e.g. Tribe Events WordPress sources always truncate).
	FollowEventURLs bool `yaml:"follow_event_urls" json:"follow_event_urls"`
	// SkipMultiSessionCheck disables the multi-session event heuristic for this
	// source. Use for sources that legitimately emit long-duration single events
	// (e.g., festivals, art installations).
	SkipMultiSessionCheck bool `yaml:"skip_multi_session_check" json:"skip_multi_session_check"`
	// MultiSessionDurationThreshold overrides the default 168h (1 week) duration
	// threshold used by the multi-session heuristic. Use for sources that
	// legitimately publish events longer than 1 week but shorter than 30 days
	// (e.g., festivals spanning multiple weeks). Value is a Go duration string
	// like "720h" (30 days). Zero value means use the default (168h).
	MultiSessionDurationThreshold string `yaml:"multi_session_duration_threshold,omitempty" json:"multi_session_duration_threshold,omitempty"`
	// SuppressReviewWarnings lists review-warning codes that must not push
	// events from this source into the review queue. Warnings are still
	// generated, stored and returned to reviewers — only the review gate
	// ignores them. Use for sources that legitimately trip a heuristic on
	// every event (e.g. a public-library calendar that publishes recurring
	// programmes, which trips cross_week_series_companion constantly).
	// Accepted values are the review warning codes listed in
	// docs/integration/scraper.md ("Per-source review-warning suppression");
	// unknown codes fail config validation.
	SuppressReviewWarnings []string `yaml:"suppress_review_warnings,omitempty" json:"suppress_review_warnings,omitempty"`

	// HorizonDays overrides ICS horizons. Nil uses the defaults and zero disables the horizon.
	HorizonDays *int32 `yaml:"horizon_days,omitempty" json:"horizon_days,omitempty"`
	// Headless holds Tier 2 headless-browser options. Ignored for tier 0/1.
	Headless HeadlessConfig `yaml:"headless,omitempty" json:"headless,omitempty"`
	// GraphQL holds Tier 3 GraphQL API options. Ignored for tier 0/1/2.
	GraphQL *GraphQLConfig `yaml:"graphql,omitempty" json:"graphql,omitempty"`
	// REST holds Tier 3 REST JSON feed options. Ignored for tier 0/1/2.
	// Exactly one of GraphQL or REST must be set for tier 3.
	REST *RestConfig `yaml:"rest,omitempty" json:"rest,omitempty"`
	// Feed configures direct RSS or Atom event extraction.
	Feed *EventFeedConfig `yaml:"feed,omitempty" json:"feed,omitempty"`

	// Enrich optionally adds fields from one secondary feed to a Tier 1 source.
	Enrich *EnrichConfig `yaml:"enrich,omitempty" json:"enrich,omitempty"`
	// Sitemap holds sitemap-based URL discovery options. When set, the scraper
	// fetches the sitemap XML and scrapes each matching URL individually using
	// the source's configured tier. Mutually exclusive with urls (but url is
	// kept as human-readable metadata). Ignored for tier 3.
	Sitemap *SitemapConfig `yaml:"sitemap,omitempty" json:"sitemap,omitempty"`
	// Timezone is an IANA timezone name (e.g. "America/Toronto") used when
	// parsing human-readable dates that lack timezone information (common in
	// Tier 1/2 CSS selector scraping). When empty, falls back to the
	// DEFAULT_TIMEZONE environment variable (server-wide setting — each SEL
	// node serves one geographic location). If that is also unset, defaults
	// to "America/Toronto".
	Timezone string `yaml:"timezone,omitempty" json:"timezone,omitempty"`
	// DefaultLocation is a fallback venue used when the scraper extracts no
	// location for an event. This is useful for single-venue sources (e.g. a
	// concert hall or museum) where every event is at the same place and the
	// site does not include structured location data in the event listing.
	// When the scraper produces a location (via CSS selector, JSON-LD, or
	// field_map), this default is ignored.
	DefaultLocation *DefaultLocationConfig `yaml:"default_location,omitempty" json:"default_location,omitempty"`
	// LastScrapedAt is populated from the DB when loading configs via the
	// source repository. It is NOT read from YAML. Used by sitemap scraping
	// to filter URLs by lastmod date.
	LastScrapedAt *time.Time `yaml:"-" json:"-"`

	// ExtractionMethod selects the extraction pipeline for this source.
	// Values: "" or "scraper" (default tier-based dispatch), "ics" (ICS feed),
	// "bibliocommons_rss" (BiblioCommons library events RSS feed).
	// When "ics", the scraper fetches the URL as an ICS feed and uses the
	// ical package for parsing and mapping. When "bibliocommons_rss", it pages
	// through the RSS feed (?page=N, up to max_pages). Tier and selector fields
	// are ignored for both.
	ExtractionMethod string `yaml:"extraction_method,omitempty" json:"extraction_method,omitempty"`

	// Headers are extra HTTP headers sent with every ICS / BiblioCommons RSS feed request.
	// Use to override the default User-Agent or add auth headers for sources
	// that block generic bot UAs (e.g. Meetup.com).
	// Example:
	//   headers:
	//     User-Agent: "Mozilla/5.0 (compatible; MyBot/1.0)"
	// Only applies when extraction_method is "ics" or "bibliocommons_rss". For Tier 2 (headless)
	// use headless.headers; for Tier 3 (REST) use rest.headers.
	Headers map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`

	// InsecureSkipVerify disables TLS certificate verification for ICS feed
	// requests. Use for sources with self-signed or expired certificates.
	// WARNING: This should only be used for development/testing. Never enable
	// in production as it disables certificate validation.
	InsecureSkipVerify bool `yaml:"insecure_skip_verify,omitempty" json:"insecure_skip_verify,omitempty"`

	// JobTimeoutSeconds overrides the global deadline for a queued source scrape and ingest.
	JobTimeoutSeconds int32 `yaml:"job_timeout_seconds,omitempty" json:"job_timeout_seconds,omitempty"`

	// RequestTimeoutSeconds overrides the default HTTP client timeout for this source.
	// Value is in seconds (e.g. 120). When 0, uses the global default (30s).
	// Use for slow sources that need longer timeouts.
	// Applies to ICS and enrichment feed requests.
	RequestTimeoutSeconds int `yaml:"request_timeout_seconds,omitempty" json:"request_timeout_seconds,omitempty"`

	// MaxBodyBytes overrides the default max body size for ICS feeds.
	// Value is an integer (e.g. 15000000 for 15MB). When 0, uses the global
	// default (10MB). Use for large feeds that exceed the default limit.
	// Only applies when extraction_method is "ics".
	MaxBodyBytes int64 `yaml:"max_body_bytes,omitempty" json:"max_body_bytes,omitempty"`

	// normalized is true after normalizeDescriptionSelectors has been applied.
	// Used to avoid emitting inaccurate deprecation warnings in ValidateConfigWithWarnings
	// when the config has already been normalized (warning already emitted accurately in loadFile).
	normalized bool `yaml:"-" json:"-"`
}

type DetailPagesConfig struct {
	RenderBrowser       bool                   `yaml:"render_browser,omitempty" json:"render_browser,omitempty"`
	OccurrenceList      string                 `yaml:"occurrence_list,omitempty" json:"occurrence_list,omitempty"`
	RecoverMissingDates bool                   `yaml:"recover_missing_dates,omitempty" json:"recover_missing_dates,omitempty"`
	Calendar            *DetailCalendarConfig  `yaml:"calendar,omitempty" json:"calendar,omitempty"`
	Name                string                 `yaml:"name,omitempty" json:"name,omitempty"`
	MaxPages            int                    `yaml:"max_pages" json:"max_pages"`
	FetchOrigin         string                 `yaml:"fetch_origin,omitempty" json:"fetch_origin,omitempty"`
	Selectors           *SelectorConfig        `yaml:"selectors,omitempty" json:"selectors,omitempty"`
	EventIDPattern      string                 `yaml:"event_id_pattern,omitempty" json:"event_id_pattern,omitempty"`
	Venue               *LinkedVenueConfig     `yaml:"venue,omitempty" json:"venue,omitempty"`
	Organizer           *DetailOrganizerConfig `yaml:"organizer,omitempty" json:"organizer,omitempty"`
}

// canFillListingName identifies calendar candidates whose title can be read from the detail page.
func (c *DetailPagesConfig) canFillListingName(eventURL string) bool {
	return c != nil && c.Calendar != nil && c.Name != "" && eventURL != ""
}

// SitemapConfig holds sitemap-based URL discovery options. When set on a
// SourceConfig, the scraper fetches the sitemap XML, filters URLs by
// FilterPattern (and optionally ExcludePattern), and scrapes each matching
// URL individually using the source's configured tier (0, 1, or 2). This
// replaces the static url/urls fields as the URL source for the scrape run.
type SitemapConfig struct {
	// URL is the sitemap XML URL to fetch (e.g. https://example.com/sitemap.xml).
	URL string `yaml:"url" json:"url"`
	// FilterPattern is a Go regular expression matched against each URL in the
	// sitemap. Only URLs matching this pattern are scraped. Required.
	// Example: "/events/.+" to match event detail pages.
	FilterPattern string `yaml:"filter_pattern" json:"filter_pattern"`
	// ExcludePattern is an optional Go regular expression. URLs matching this
	// pattern are excluded even if they match FilterPattern. Useful for large
	// sitemaps where it's easier to exclude non-event pages (e.g. artist bios,
	// about pages) than to enumerate all event URL patterns.
	// Example: "/(artist|about|terms|contact)" to exclude non-event pages.
	ExcludePattern string `yaml:"exclude_pattern,omitempty" json:"exclude_pattern,omitempty"`
	// MaxURLs caps the number of URLs scraped per run. 0 means use the default (200).
	// This is a safety net to prevent runaway scrapes on large sitemaps.
	MaxURLs int `yaml:"max_urls" json:"max_urls"`
	// RateLimitMs is the delay in milliseconds between fetching individual detail
	// pages. 0 does NOT mean no delay — it means use the default (500 ms).
	// Set to 1 for minimal delay. A warning is emitted at load time when 0 is
	// set explicitly, to avoid silent misconfigurations.
	RateLimitMs int `yaml:"rate_limit_ms" json:"rate_limit_ms"`
}

// DefaultLocationConfig holds a fallback venue for sources where every event
// occurs at the same physical location and the site does not emit structured
// location data. All fields map directly to PlaceInput and are optional
// individually, but at minimum Name should be set so that the ingest
// validation (which requires location.name) passes.
type DefaultLocationConfig struct {
	Name            string  `yaml:"name"             json:"name"`
	StreetAddress   string  `yaml:"street_address,omitempty" json:"street_address,omitempty"`
	AddressLocality string  `yaml:"address_locality,omitempty" json:"address_locality,omitempty"`
	AddressRegion   string  `yaml:"address_region,omitempty" json:"address_region,omitempty"`
	PostalCode      string  `yaml:"postal_code,omitempty" json:"postal_code,omitempty"`
	AddressCountry  string  `yaml:"address_country,omitempty" json:"address_country,omitempty"`
	Latitude        float64 `yaml:"latitude,omitempty"  json:"latitude,omitempty"`
	Longitude       float64 `yaml:"longitude,omitempty" json:"longitude,omitempty"`
}

// ToPlaceInput converts a DefaultLocationConfig to a PlaceInput suitable for
// use as an event location. Returns nil if the receiver is nil.
func (d *DefaultLocationConfig) ToPlaceInput() *events.PlaceInput {
	if d == nil {
		return nil
	}
	return &events.PlaceInput{
		Name:            d.Name,
		StreetAddress:   d.StreetAddress,
		AddressLocality: d.AddressLocality,
		AddressRegion:   d.AddressRegion,
		PostalCode:      d.PostalCode,
		AddressCountry:  d.AddressCountry,
		Latitude:        d.Latitude,
		Longitude:       d.Longitude,
	}
}

// EventIDOriginConfig preserves URL-based source event IDs across an origin change.
type EventIDOriginConfig struct {
	From string `yaml:"from" json:"from"`
	To   string `yaml:"to" json:"to"`
}

func parseEventIDOrigin(value string) (*url.URL, error) {
	origin, err := url.Parse(value)
	if err != nil || origin.Hostname() == "" ||
		(origin.Scheme != "http" && origin.Scheme != "https") ||
		value != origin.Scheme+"://"+origin.Host {
		return nil, errors.New("must be an HTTP(S) origin without credentials, path, query, or fragment")
	}
	return origin, nil
}

// SelectorConfig holds extraction selectors for Tiers 1 and 2 and optional
// detail selectors for Tier 0. The tags map fields to YAML and the selectors
// JSONB column.
type SelectorConfig struct {
	// EventIDOrigin maps only the origin of URL-derived IDs. Event URLs and fetches are unaffected.
	EventIDOrigin *EventIDOriginConfig `yaml:"event_id_origin,omitempty" json:"event_id_origin,omitempty"`

	JSONLDDetails *JSONLDDetailConfig `yaml:"jsonld_details,omitempty" json:"jsonld_details,omitempty"`
	// DetailPages fetches dates and configured facts from same-origin event pages.
	DetailPages *DetailPagesConfig `yaml:"detail_pages,omitempty" json:"detail_pages,omitempty"`
	// OccurrenceIDFromStart derives an ID from the event URL and published start.
	OccurrenceIDFromStart bool            `yaml:"occurrence_id_from_start,omitempty" json:"occurrence_id_from_start,omitempty"`
	LoadMore              *LoadMoreConfig `yaml:"load_more,omitempty" json:"load_more,omitempty"`
	// OccurrenceID extracts a publisher's stable occurrence identifier from
	// each event card. When configured, an empty value rejects that event.
	OccurrenceID    string              `yaml:"occurrence_id,omitempty" json:"occurrence_id,omitempty"`
	ExplicitDate    *ExplicitDateConfig `yaml:"explicit_date,omitempty" json:"explicit_date,omitempty"`
	EventList       string              `yaml:"event_list" json:"event_list"`
	Name            string              `yaml:"name" json:"name"`
	StartDate       string              `yaml:"start_date" json:"start_date"`
	EndDate         string              `yaml:"end_date" json:"end_date"`
	Location        string              `yaml:"location" json:"location"`
	Description     string              `yaml:"description" json:"description"`
	URL             string              `yaml:"url" json:"url"`
	RegistrationURL string              `yaml:"registration_url,omitempty" json:"registration_url,omitempty"`
	Image           string              `yaml:"image" json:"image"`
	Pagination      string              `yaml:"pagination" json:"pagination"`
	// LocationPattern extracts one capture from the primary CSS location selector.
	LocationPattern string `yaml:"location_pattern,omitempty" json:"location_pattern,omitempty"`

	// DateSelectors is a list of CSS selectors that each extract a text
	// fragment containing part of the event date/time information (e.g.
	// one selector for the date, another for the time). The scraper
	// extracts text from each selector and passes all fragments to the
	// smart date assembler, which infers start and end datetimes.
	//
	// When set, DateSelectors takes priority over StartDate/EndDate for
	// date extraction. StartDate/EndDate are still used as fallback if
	// DateSelectors produces no result.
	//
	// Example:
	//   date_selectors:
	//     - ".first [class^='time-container-']"     # "Thu 5th March"
	//     - "[style*='display: flex'] [class^='time-container-']"  # "9:30 PM"
	DateSelectors []string `yaml:"date_selectors,omitempty" json:"date_selectors,omitempty"`
	// DateSelectorsRepeatSingletons reuses a fragment matched once on the
	// card for every row in Tier 1 composite date extraction.
	DateSelectorsRepeatSingletons bool `yaml:"date_selectors_repeat_singletons,omitempty" json:"date_selectors_repeat_singletons,omitempty"`
	// DescriptionSelectors is a list of CSS selectors that each extract a
	// fragment of the event description. The scraper concatenates all matched
	// text fragments in order, separated by a space, to produce the full
	// description. This is useful when a site's description is split across
	// multiple elements (e.g., a summary paragraph + expanded content).
	//
	// Note: the legacy single Description field takes precedence — during config
	// loading, normalizeDescriptionSelectors promotes Description to
	// DescriptionSelectors when Description is set. This ensures a single
	// extraction code path in Tier 1/Tier 2. Use DescriptionSelectors for new
	// configs; Description is deprecated.
	//
	// Example:
	//   description_selectors:
	//     - ".summary"           # Lead paragraph
	//     - ".full-description"  # Expanded content
	//     - ".more-info"         # Additional details
	DescriptionSelectors []string `yaml:"description_selectors,omitempty" json:"description_selectors,omitempty"`
}

// LoadMoreConfig enables in-place pagination in a Tier 2 listing.
type LoadMoreConfig struct {
	MaxEvents          int    `yaml:"max_events" json:"max_events"`
	ExpandButton       string `yaml:"expand_button,omitempty" json:"expand_button,omitempty"`
	ExpandWaitSelector string `yaml:"expand_wait_selector,omitempty" json:"expand_wait_selector,omitempty"`
	ExpandCloseButton  string `yaml:"expand_close_button,omitempty" json:"expand_close_button,omitempty"`
}

// HeadlessConfig holds Tier 2 headless-browser-specific options.
type HeadlessConfig struct {
	// WaitSelector is a CSS selector to wait for before extracting events.
	// Required for tier 2. Defaults to "body" if empty after validation.
	WaitSelector string `yaml:"wait_selector" json:"wait_selector"`
	// WaitTimeoutMs is the maximum time (ms) to wait for WaitSelector.
	// 0 means use the RodExtractor default (10 000 ms).
	WaitTimeoutMs int `yaml:"wait_timeout_ms" json:"wait_timeout_ms"`
	// WaitNetworkIdle instructs the scraper to additionally wait for all
	// in-flight network requests to settle (500 ms idle window) after
	// WaitSelector resolves. Useful for pages whose content is loaded via
	// async XHR/fetch requests that fire after the initial DOM is ready (e.g.
	// third-party event widget embeds). Adds up to WaitTimeoutMs of extra wait.
	WaitNetworkIdle bool `yaml:"wait_network_idle" json:"wait_network_idle"`
	// Undetected launches the browser page with stealth evasions
	// (patches navigator.webdriver, fake plugins, etc.) to reduce the chance
	// of bot-detection by sites that check for headless Chrome fingerprints.
	Undetected bool `yaml:"undetected" json:"undetected"`
	// PaginationBtn is a CSS selector for a "load more" / "next" button to click
	// for JS-rendered pagination. Empty means no pagination.
	PaginationBtn string `yaml:"pagination_button" json:"pagination_button"`
	// Headers are extra HTTP headers injected into every browser request.
	Headers map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	// RateLimitMs overrides the per-domain delay between page loads (ms).
	// 0 means use the RodExtractor default.
	RateLimitMs int `yaml:"rate_limit_ms" json:"rate_limit_ms"`
	// Iframe configures extraction from a cross-origin iframe. When set,
	// the scraper navigates into the matched iframe's execution context
	// and extracts HTML from the frame instead of the parent page.
	Iframe *IframeConfig `yaml:"iframe,omitempty" json:"iframe,omitempty"`
	// Intercept configures network request interception to capture JSON API
	// responses made by JS widgets on the page. When set, the scraper installs
	// a request router before navigation that captures responses matching
	// URLPattern, then extracts events from the captured JSON using ResultsPath
	// and FieldMap. Intercepted events are merged with any DOM-extracted events.
	Intercept *InterceptConfig `yaml:"intercept,omitempty" json:"intercept,omitempty"`
}

// IframeConfig holds options for extracting content from a cross-origin
// iframe inside a headless-rendered page. When set, the scraper enters
// the iframe's execution context via Rod's CDP frame navigation and
// extracts HTML from the frame instead of the parent page. CSS selectors
// in SourceConfig.Selectors then apply to the iframe DOM.
type IframeConfig struct {
	// Selector is a CSS selector that matches the target <iframe> element
	// in the parent page (e.g. "iframe[title='Ticket Spot']").
	Selector string `yaml:"selector" json:"selector"`
	// WaitSelector is a CSS selector to wait for inside the iframe before
	// extracting its HTML (e.g. ".events-container").
	WaitSelector string `yaml:"wait_selector" json:"wait_selector"`
	// WaitTimeoutMs is the maximum time (ms) to wait for WaitSelector
	// inside the iframe. 0 means use the default (10 000 ms).
	WaitTimeoutMs int `yaml:"wait_timeout_ms" json:"wait_timeout_ms"`
}

// InterceptConfig configures network request interception for headless scraping.
// When set on HeadlessConfig.Intercept, the scraper installs a request router
// before page navigation that captures JSON API responses matching URLPattern.
// Captured responses are parsed using ResultsPath and mapped to RawEvents via
// FieldMap (same dot-notation as RestConfig.FieldMap). Useful for JS widgets
// that fetch events from a backend API (AWS CloudSearch, Algolia, custom REST)
// rather than rendering them directly in the DOM.
type InterceptConfig struct {
	// URLPattern is a Go regular expression matched against the full request URL.
	// Required. Only responses whose URL matches this pattern are captured.
	// Example: "cloudsearch|algolia" or "api/events".
	URLPattern string `yaml:"url_pattern" json:"url_pattern"`
	// ResponseFormat is the format of the captured response. Only "json" is
	// currently supported. Defaults to "json" when empty.
	ResponseFormat string `yaml:"response_format" json:"response_format"`
	// ResultsPath is a dot-notation path into the JSON response object that
	// resolves to the array of event items. Required.
	// Example: "hits.hit" resolves response["hits"]["hit"].
	ResultsPath string `yaml:"results_path" json:"results_path"`
	// CacheEndpoint, when true, logs the intercepted request URL at Info level.
	// Useful for discovering the exact API endpoint so it can be moved to a
	// Tier 3 REST config.
	CacheEndpoint bool `yaml:"cache_endpoint" json:"cache_endpoint"`
	// FieldMap maps RawEvent field names to JSON response field names using
	// dot-notation (same as RestConfig.FieldMap). Supported keys: name,
	// start_date, end_date, url, image, location, description.
	FieldMap map[string]string `yaml:"field_map,omitempty" json:"field_map,omitempty"`
}

// GraphQLConfig holds Tier 3 GraphQL API options.
//
// Note on URL fields: the url/urls fields on SourceConfig are NOT used for
// fetching by Tier 3 — only Endpoint is used to make the GraphQL request.
// source.URL is persisted as human-readable metadata in scraper_run records
// (SourceURL column) so operators can identify the source in dashboards and
// logs, but it is never passed to the HTTP client.
type GraphQLConfig struct {
	// Endpoint is the GraphQL API URL (e.g. https://graphql.datocms.com/).
	Endpoint string `yaml:"endpoint" json:"endpoint"`
	// Token is the Bearer auth token. Optional — omit for public APIs that
	// don't require authentication.
	//
	// Only commit public/read-only tokens (e.g. DatoCMS public API tokens
	// that are embedded in the site's JavaScript). Never commit tokens with
	// write access or private data access. If a token must stay out of version
	// control, use an env-var reference: set token to the empty string and
	// pass the value via environment variable in the deploy config instead.
	Token string `yaml:"token" json:"token"`
	// Query is the full GraphQL query string.
	Query string `yaml:"query" json:"query"`
	// EventField is the top-level key in data{} that holds the events array
	// (e.g. "allEvents").
	EventField string `yaml:"event_field" json:"event_field"`
	// TimeoutMs is the HTTP request timeout in milliseconds. 0 = use default (30s).
	TimeoutMs int `yaml:"timeout_ms" json:"timeout_ms"`
	// URLTemplate is an optional Go text/template string used to construct the
	// canonical URL for each event. The template receives the raw event map as
	// its data (e.g. "https://tranzac.org/events/{{.slug}}").
	// If empty, no URL is constructed from the API response.
	URLTemplate string `yaml:"url_template" json:"url_template"`
	// FieldMap maps RawEvent field names (keys) to source GraphQL response
	// field names (values). Supported keys: name, start_date, end_date, url,
	// image, location, description. Values support dot-notation for nested
	// fields (e.g. "photo.url" to extract a nested image URL).
	//
	// When FieldMap is nil or empty, the legacy DatoCMS-convention mapping is
	// used: title→Name, startDate→StartDate, endDate→EndDate,
	// description→Description, photo.url→Image, rooms[0].name→Location.
	// Set FieldMap to opt into explicit mapping for non-DatoCMS GraphQL APIs.
	FieldMap map[string]string `yaml:"field_map,omitempty" json:"field_map,omitempty"`
}

// RestConfig holds Tier 3 REST JSON feed options.
//
// Note on URL fields: the url/urls fields on SourceConfig are NOT used for
// fetching by Tier 3 REST — only Endpoint is used to make the HTTP request.
// source.URL is persisted as human-readable metadata in scraper_run records
// (SourceURL column) so operators can identify the source in dashboards and
// logs, but it is never passed to the HTTP client.
type RestConfig struct {
	// Endpoint is the first page URL for the REST API (e.g.
	// https://www.showpass.com/api/public/events/?venue=17330).
	Endpoint string `yaml:"endpoint" json:"endpoint"`
	// ResultsField is the key in the JSON response that holds the array of
	// event objects. Use "." when the response is a bare JSON array (e.g.
	// [{...}, {...}]) with no envelope object. When ".", pagination is not
	// supported (bare arrays have no envelope to carry a next-page URL).
	// An empty string will fail to find any key (treated as empty page).
	ResultsField string `yaml:"results_field" json:"results_field"`
	// NextField is the key in the JSON response that holds the URL of the
	// next page (null or absent = no more pages). Defaults to "next" when
	// empty.
	NextField string `yaml:"next_field" json:"next_field"`
	// URLTemplate is an optional Go text/template string used to construct the
	// canonical URL for each event. The template receives the raw item map as
	// its data (e.g. "https://www.showpass.com/{{.slug}}").
	// If empty, no URL is constructed from the field_map url key.
	URLTemplate string `yaml:"url_template" json:"url_template"`
	// TimeoutMs is the HTTP request timeout in milliseconds. 0 = use default.
	TimeoutMs int `yaml:"timeout_ms" json:"timeout_ms"`
	// Method is the HTTP method for the request. Supported values: "GET"
	// (default) and "POST". Only used by the REST extractor.
	Method string `yaml:"method,omitempty" json:"method,omitempty"`
	// Body is the raw request body string. Only sent when Method is "POST"
	// (typically a JSON object describing the query window). Ignored for GET.
	Body string `yaml:"body,omitempty" json:"body,omitempty"`
	// ContentType is the value of the Content-Type request header. Defaults to
	// "application/json" when empty. Only relevant when a body is sent. Note:
	// a Content-Type set in Headers takes precedence over this field (headers
	// are applied after the injected Content-Type).
	ContentType string `yaml:"content_type,omitempty" json:"content_type,omitempty"`
	// Headers are extra HTTP headers sent with every request.
	Headers map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	// FieldMap maps RawEvent field names (keys) to source JSON field names
	// (values). Supported keys: name, start_date, end_date, url, image,
	// location, description. When empty, field names are used directly as-is
	// (identity mapping using the RawEvent Go field names).
	FieldMap map[string]string `yaml:"field_map,omitempty" json:"field_map,omitempty"`
	// Flatten enables nested-result flattening for object-mode responses. When
	// true and results_field resolves to a JSON object (rather than a flat
	// array), the extractor walks the subtree depth-first and collects every
	// array-of-objects leaf (e.g. Leap/Showclix
	// events_by_month.<month>.dates.<day>[]). Key iteration is sorted for
	// deterministic ordering. When false (default), results_field must resolve
	// to a flat array or the page errors.
	Flatten bool `yaml:"flatten,omitempty" json:"flatten,omitempty"`
}

// GetURLs returns the list of entry-point URLs for this source.
// When URLs is non-empty it is returned directly and URL is ignored (URLs
// takes precedence). When URLs is empty and URL is set, URL is wrapped in a
// single-element slice for backwards compatibility. Returns nil when neither
// field is set (should not happen after validation).
func (c SourceConfig) GetURLs() []string {
	if len(c.URLs) > 0 {
		return c.URLs
	}
	if c.URL != "" {
		return []string{c.URL}
	}
	return nil
}

// ExtractionMethodBiblioCommonsRSS selects the BiblioCommons events RSS extractor.
const ExtractionMethodBiblioCommonsRSS = "bibliocommons_rss"

// GetTimezone returns the effective IANA timezone name for this source.
// Priority: per-source Timezone field → DEFAULT_TIMEZONE env var →
// "America/Toronto" fallback. Each SEL node runs for one geographic
// location, so the env var covers all sources on that node.
func (c SourceConfig) GetTimezone() string {
	if c.Timezone != "" {
		return c.Timezone
	}
	if tz := os.Getenv("DEFAULT_TIMEZONE"); tz != "" {
		return tz
	}
	return "America/Toronto"
}

// DefaultSourceConfig returns a SourceConfig with sensible defaults applied.
func DefaultSourceConfig() SourceConfig {
	return SourceConfig{
		Enabled:    true,
		Tier:       0,
		TrustLevel: 5,
		MaxPages:   10,
		Schedule:   "manual",
	}
}

// knownFieldMapKeys is the set of valid keys for FieldMap (used by both
// RestConfig.FieldMap and GraphQLConfig.FieldMap). Only these 7 keys are
// consumed by the event-mapping functions; any other key
// is silently ignored at runtime, so operators should be warned of typos.
var knownFieldMapKeys = map[string]struct{}{
	"name":        {},
	"start_date":  {},
	"end_date":    {},
	"url":         {},
	"image":       {},
	"location":    {},
	"description": {},
}

// ValidateConfig validates a SourceConfig and returns an error describing all
// problems found, or nil if the config is valid.
//
// URL-skip behaviour: when the URLs field is non-empty the URL field is not
// validated and not used for fetching (GetURLs returns URLs). A malformed URL
// field will not block an otherwise valid config in that case. This is
// intentional — URL is treated as human-readable metadata when URLs is set.
// Callers relying on URL for display or logging should be aware that it may
// not be a valid http/https URL when URLs is also present. See SourceConfig.URL
// godoc for details.
//
// To also retrieve non-fatal warnings (e.g. unrecognised FieldMap keys), use
// ValidateConfigWithWarnings instead.
func ValidateConfig(cfg SourceConfig) error {
	_, err := ValidateConfigWithWarnings(cfg)
	return err
}

// ValidateConfigWithWarnings validates a SourceConfig and returns an error for
// hard failures and a slice of human-readable warning strings for non-fatal
// issues (e.g. unrecognised keys in RestConfig.FieldMap). Either return value
// may be nil/empty when there are no issues of that severity.
func ValidateConfigWithWarnings(cfg SourceConfig) ([]string, error) {
	var errs []string
	var warnings []string

	// Dedicated extractors do not use tier-based selectors or APIs.
	directExtraction := cfg.ExtractionMethod == "ics" || isEventFeedMethod(cfg.ExtractionMethod)

	if strings.TrimSpace(cfg.Name) == "" {
		errs = append(errs, "name: required")
	}

	if cfg.JobTimeoutSeconds < 0 {
		errs = append(errs, "job_timeout_seconds: must be non-negative")
	}

	hasURL := strings.TrimSpace(cfg.URL) != ""
	hasURLs := len(cfg.URLs) > 0

	hasSitemap := cfg.Sitemap != nil
	if !hasURL && !hasURLs && !hasSitemap {
		errs = append(errs, "url: required (set url, urls, or sitemap)")
	}
	// Validate url only when it will actually be used (i.e. urls is not set).
	// When urls is present, url is ignored by GetURLs(), so a malformed url
	// should not block a valid config.
	if hasURL && !hasURLs {
		u, err := url.Parse(cfg.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, fmt.Sprintf("url: must be a valid http/https URL, got %q", cfg.URL))
		}
	}
	for i, u := range cfg.URLs {
		parsed, err := url.Parse(u)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			errs = append(errs, fmt.Sprintf("urls[%d]: must be a valid http/https URL, got %q", i, u))
		}
	}

	if hasSitemap && !hasURL {
		warnings = append(warnings, "url: recommended for sitemap sources (used as display/tracking identifier in scraper_run records)")
	}

	if cfg.Tier < 0 || cfg.Tier > 3 {
		errs = append(errs, fmt.Sprintf("tier: must be 0, 1, 2, or 3, got %d", cfg.Tier))
	}
	errs = append(errs, validateJSONLDDetails(cfg, directExtraction)...)
	errs = append(errs, validateExplicitDate(cfg.Selectors.ExplicitDate)...)
	if cfg.Selectors.DateSelectorsRepeatSingletons &&
		(cfg.Tier != 1 || directExtraction || len(cfg.Selectors.DateSelectors) < 2 || cfg.Selectors.ExplicitDate != nil) {
		errs = append(errs, "selectors.date_selectors_repeat_singletons: requires tier 1 composite date extraction with at least two date_selectors")
	}
	if cfg.Selectors.LocationPattern != "" {
		if directExtraction || (cfg.Tier != 1 && cfg.Tier != 2) {
			errs = append(errs, "selectors.location_pattern: only supported for tier 1 or 2 CSS extraction")
		}
		if _, err := compileLocationPattern(cfg.Selectors); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if cfg.Selectors.DetailPages != nil {
		d := cfg.Selectors.DetailPages
		if cfg.Tier != 1 && cfg.Tier != 2 {
			errs = append(errs, "detail_pages: only supported for tier 1 or 2")
		}
		if cfg.Sitemap != nil {
			errs = append(errs, "detail_pages: cannot be combined with sitemap")
		}
		if d.MaxPages < 1 || d.MaxPages > 1000 {
			errs = append(errs, "detail_pages.max_pages: must be between 1 and 1000")
		}
		if strings.TrimSpace(cfg.Selectors.URL) == "" {
			errs = append(errs, "detail_pages: selectors.url is required")
		}
		if d.RecoverMissingDates {
			if d.Selectors == nil || d.Calendar != nil {
				errs = append(errs, "detail_pages.recover_missing_dates: requires detail CSS selectors without a calendar")
			}
			if d.EventIDPattern != "" || cfg.Selectors.OccurrenceID != "" || cfg.Selectors.OccurrenceIDFromStart {
				errs = append(errs, "detail_pages.recover_missing_dates: requires listing URL and name identity without event_id_pattern or occurrence IDs")
			}
			if d.Venue != nil || d.Organizer != nil {
				errs = append(errs, "detail_pages.recover_missing_dates: cannot be combined with venue or organizer enrichment")
			}
		}
		if d.RenderBrowser && (cfg.Tier != 2 || !d.RecoverMissingDates) {
			errs = append(errs, "detail_pages.render_browser: requires tier 2 and recover_missing_dates")
		}
		if d.OccurrenceList != "" {
			if !d.RecoverMissingDates || d.Selectors == nil || d.Selectors.ExplicitDate == nil {
				errs = append(errs, "detail_pages.occurrence_list: requires recover_missing_dates and detail explicit_date selectors")
			}
			if _, err := cascadia.Compile(d.OccurrenceList); err != nil {
				errs = append(errs, "detail_pages.occurrence_list: valid CSS selector required")
			}
		}
		if d.Selectors == nil {
			if d.Calendar == nil && !d.Venue.inline() {
				errs = append(errs, "detail_pages.selectors: event_list and name are required")
			}
		} else {
			if strings.TrimSpace(d.Selectors.EventList) == "" || strings.TrimSpace(d.Selectors.Name) == "" {
				errs = append(errs, "detail_pages.selectors: event_list and name are required")
			}
			if d.Selectors.Pagination != "" {
				errs = append(errs, "detail_pages.selectors.pagination: not supported")
			}
			errs = append(errs, validateExplicitDate(d.Selectors.ExplicitDate)...)
			if d.Selectors.DateSelectorsRepeatSingletons && (!d.RecoverMissingDates ||
				d.Selectors.ExplicitDate != nil || len(d.Selectors.DateSelectors) < 2) {
				errs = append(errs, "detail_pages.selectors.date_selectors_repeat_singletons: requires recover_missing_dates and at least two composite date selectors")
			}
			if d.Selectors.LocationPattern != "" {
				errs = append(errs, "detail_pages.selectors.location_pattern: use detail_pages.venue for detail-page venues")
			}
		}
		if d.Name != "" {
			if d.Calendar == nil {
				errs = append(errs, "detail_pages.name: requires a detail calendar")
			}
			if _, err := cascadia.Compile(d.Name); err != nil {
				errs = append(errs, "detail_pages.name: valid CSS selector required")
			}
		}
		if d.Calendar != nil {
			errs = append(errs, validateDetailCalendar(cfg)...)
		}
		errs = append(errs, validateLinkedDetails(cfg.Selectors)...)
		if _, err := detailFetchOrigin(cfg); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if mapping := cfg.Selectors.EventIDOrigin; mapping != nil {
		if directExtraction || (cfg.Tier != 1 && cfg.Tier != 2) {
			errs = append(errs, "selectors.event_id_origin: requires tier 1 or tier 2 CSS extraction")
		}
		if strings.TrimSpace(cfg.Selectors.URL) == "" {
			errs = append(errs, "selectors.event_id_origin: requires selectors.url")
		}
		if _, err := parseEventIDOrigin(mapping.From); err != nil {
			errs = append(errs, fmt.Sprintf("selectors.event_id_origin.from: %v", err))
		}
		if _, err := parseEventIDOrigin(mapping.To); err != nil {
			errs = append(errs, fmt.Sprintf("selectors.event_id_origin.to: %v", err))
		}
	}
	if cfg.Selectors.OccurrenceIDFromStart && cfg.Selectors.OccurrenceID != "" {
		errs = append(errs, "selectors.occurrence_id_from_start and selectors.occurrence_id cannot both be set")
	}
	if cfg.Selectors.OccurrenceIDFromStart && strings.TrimSpace(cfg.Selectors.URL) == "" {
		errs = append(errs, "selectors.url: required when occurrence_id_from_start is set")
	}

	if cfg.TrustLevel != 0 && (cfg.TrustLevel < 1 || cfg.TrustLevel > 10) {
		errs = append(errs, fmt.Sprintf("trust_level: must be 1-10, got %d", cfg.TrustLevel))
	}
	if err := events.ValidateLicenseAttribution(cfg.License, cfg.AttributionText, cfg.AttributionURL); err != nil {
		errs = append(errs, fmt.Sprintf("license attribution: %v", err))
	}

	if cfg.Tier == 1 && !directExtraction && strings.TrimSpace(cfg.Selectors.EventList) == "" {
		errs = append(errs, "selectors.event_list: required for tier 1")
	}

	if cfg.Tier == 2 && !directExtraction && strings.TrimSpace(cfg.Selectors.EventList) == "" {
		errs = append(errs, "selectors.event_list: required for tier 2")
	}
	if cfg.Selectors.LoadMore != nil {
		if cfg.Tier != 2 {
			errs = append(errs, "selectors.load_more requires tier 2")
		}
		if strings.TrimSpace(cfg.Headless.PaginationBtn) == "" {
			errs = append(errs, "selectors.load_more requires headless.pagination_button")
		}
		if cfg.Selectors.LoadMore.MaxEvents <= 0 {
			errs = append(errs, "selectors.load_more.max_events must be positive")
		}
		if (cfg.Selectors.LoadMore.ExpandButton == "") != (cfg.Selectors.LoadMore.ExpandWaitSelector == "") {
			errs = append(errs, "selectors.load_more.expand_button and expand_wait_selector must be set together")
		}
		if cfg.Selectors.LoadMore.ExpandCloseButton != "" && cfg.Selectors.LoadMore.ExpandButton == "" {
			errs = append(errs, "selectors.load_more.expand_close_button requires expand_button")
		}
		if cfg.Headless.Iframe != nil || cfg.Headless.Intercept != nil {
			errs = append(errs, "selectors.load_more cannot be combined with headless iframe or intercept")
		}
	}

	if cfg.Headless.Iframe != nil {
		if cfg.Tier != 2 {
			warnings = append(warnings, fmt.Sprintf("iframe config is only used by tier 2 (headless) sources; it will be ignored for tier %d", cfg.Tier))
		}
		if strings.TrimSpace(cfg.Headless.Iframe.Selector) == "" {
			errs = append(errs, "headless.iframe.selector is required when iframe block is set")
		}
		if strings.TrimSpace(cfg.Headless.Iframe.WaitSelector) == "" {
			errs = append(errs, "headless.iframe.wait_selector is required when iframe block is set")
		}
	}

	if cfg.Headless.Intercept != nil {
		if cfg.Tier != 2 {
			warnings = append(warnings, fmt.Sprintf("intercept config is only used by tier 2 (headless) sources; it will be ignored for tier %d", cfg.Tier))
		}
		ic := cfg.Headless.Intercept
		if strings.TrimSpace(ic.URLPattern) == "" {
			errs = append(errs, "headless.intercept.url_pattern: required when intercept block is set")
		} else if _, err := regexp.Compile(ic.URLPattern); err != nil {
			errs = append(errs, fmt.Sprintf("headless.intercept.url_pattern: invalid Go regex: %v", err))
		}
		if ic.ResponseFormat != "" && ic.ResponseFormat != "json" {
			errs = append(errs, fmt.Sprintf("headless.intercept.response_format: only \"json\" is supported, got %q", ic.ResponseFormat))
		}
		if strings.TrimSpace(ic.ResultsPath) == "" {
			errs = append(errs, "headless.intercept.results_path: required when intercept block is set")
		}
		for k := range ic.FieldMap {
			if _, ok := knownFieldMapKeys[k]; !ok {
				warnings = append(warnings, fmt.Sprintf("headless.intercept.field_map: unrecognised key %q (known keys: name, start_date, end_date, url, image, location, description)", k))
			}
		}
	}

	if cfg.Tier == 3 && !directExtraction {
		if cfg.GraphQL != nil && cfg.REST != nil {
			errs = append(errs, "tier 3: graphql and rest are mutually exclusive; set exactly one")
		} else if cfg.GraphQL == nil && cfg.REST == nil {
			errs = append(errs, "tier 3 requires a graphql or rest config block")
		} else if cfg.GraphQL != nil {
			if strings.TrimSpace(cfg.GraphQL.Endpoint) == "" {
				errs = append(errs, "graphql.endpoint: required for tier 3")
			} else {
				u, err := url.Parse(cfg.GraphQL.Endpoint)
				if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
					errs = append(errs, fmt.Sprintf("graphql.endpoint: must be a valid http/https URL, got %q", cfg.GraphQL.Endpoint))
				}
			}
			if strings.TrimSpace(cfg.GraphQL.Query) == "" {
				errs = append(errs, "graphql.query: required for tier 3")
			}
			if strings.TrimSpace(cfg.GraphQL.EventField) == "" {
				errs = append(errs, "graphql.event_field: required for tier 3")
			}
			if t := strings.TrimSpace(cfg.GraphQL.URLTemplate); t != "" {
				if _, err := template.New("url").Option("missingkey=error").Parse(t); err != nil {
					errs = append(errs, fmt.Sprintf("graphql.url_template: invalid Go template: %v", err))
				}
			}
			for k := range cfg.GraphQL.FieldMap {
				if _, ok := knownFieldMapKeys[k]; !ok {
					warnings = append(warnings, fmt.Sprintf("graphql.field_map: unrecognised key %q (known keys: name, start_date, end_date, url, image, location, description)", k))
				}
			}
		} else { // cfg.REST != nil
			if strings.TrimSpace(cfg.REST.Endpoint) == "" {
				errs = append(errs, "rest.endpoint: required for tier 3")
			} else {
				u, err := url.Parse(cfg.REST.Endpoint)
				if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
					errs = append(errs, fmt.Sprintf("rest.endpoint: must be a valid http/https URL, got %q", cfg.REST.Endpoint))
				}
			}
			if t := strings.TrimSpace(cfg.REST.URLTemplate); t != "" {
				if _, err := template.New("url").Option("missingkey=error").Parse(t); err != nil {
					errs = append(errs, fmt.Sprintf("rest.url_template: invalid Go template: %v", err))
				}
			}
			if m := cfg.REST.Method; m != "" && m != http.MethodGet && m != http.MethodPost {
				errs = append(errs, fmt.Sprintf("rest.method: unsupported method %q (supported: GET, POST)", m))
			}
			if cfg.REST.Body != "" && cfg.REST.Method != http.MethodPost {
				warnings = append(warnings, "rest.body: body is ignored unless rest.method is POST")
			}
			if cfg.REST.Flatten && cfg.REST.ResultsField == "." {
				warnings = append(warnings, `rest.flatten: flatten is ignored when rest.results_field is "." (bare-array mode)`)
			}
		}
	}

	for _, rule := range []struct{ name, pattern string }{
		{"exclude_url_pattern", cfg.ExcludeURLPattern},
		{"exclude_title_pattern", cfg.ExcludeTitlePattern},
	} {
		if rule.pattern != "" {
			if _, err := regexp.Compile(rule.pattern); err != nil {
				errs = append(errs, fmt.Sprintf("%s: invalid Go regex: %v", rule.name, err))
			}
		}
	}

	if cfg.Sitemap != nil {
		if len(cfg.URLs) > 0 {
			errs = append(errs, "sitemap: mutually exclusive with urls (set one or the other)")
		}
		if cfg.Tier == 3 {
			errs = append(errs, "sitemap: not supported for tier 3 sources (use graphql/rest config instead)")
		}
		if strings.TrimSpace(cfg.Sitemap.URL) == "" {
			errs = append(errs, "sitemap.url: required when sitemap block is set")
		} else {
			u, err := url.Parse(cfg.Sitemap.URL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				errs = append(errs, fmt.Sprintf("sitemap.url: must be a valid http/https URL, got %q", cfg.Sitemap.URL))
			}
		}
		if strings.TrimSpace(cfg.Sitemap.FilterPattern) == "" {
			errs = append(errs, "sitemap.filter_pattern: required when sitemap block is set")
		} else if _, err := regexp.Compile(cfg.Sitemap.FilterPattern); err != nil {
			errs = append(errs, fmt.Sprintf("sitemap.filter_pattern: invalid Go regex: %v", err))
		}
		if cfg.Sitemap.ExcludePattern != "" {
			if _, err := regexp.Compile(cfg.Sitemap.ExcludePattern); err != nil {
				errs = append(errs, fmt.Sprintf("sitemap.exclude_pattern: invalid Go regex: %v", err))
			}
		}
		if cfg.Sitemap.MaxURLs < 0 {
			errs = append(errs, fmt.Sprintf("sitemap.max_urls: must be >= 0, got %d", cfg.Sitemap.MaxURLs))
		} else if cfg.Sitemap.MaxURLs > maxSitemapMaxURLs {
			warnings = append(warnings, fmt.Sprintf("sitemap.max_urls: %d is very high; consider a lower value to avoid overwhelming the target site", cfg.Sitemap.MaxURLs))
		}
		if cfg.Sitemap.RateLimitMs < 0 {
			errs = append(errs, fmt.Sprintf("sitemap.rate_limit_ms: must be >= 0, got %d", cfg.Sitemap.RateLimitMs))
		} else if cfg.Sitemap.RateLimitMs == 0 {
			warnings = append(warnings, "sitemap.rate_limit_ms: 0 means use default (500 ms), not no delay; set to 1 for minimal delay")
		}
	}

	if cfg.Schedule != "" {
		switch cfg.Schedule {
		case "daily", "weekly", "manual":
			// valid
		default:
			errs = append(errs, fmt.Sprintf("schedule: must be daily, weekly, or manual, got %q", cfg.Schedule))
		}
	}

	// Validate extraction_method.
	switch cfg.ExtractionMethod {
	case "", "scraper":
		// default tier-based dispatch — no special handling
	case "ics":
		// ICS sources: warn if selectors are provided (they'll be ignored)
		if strings.TrimSpace(cfg.Selectors.EventList) != "" ||
			strings.TrimSpace(cfg.Selectors.Name) != "" ||
			strings.TrimSpace(cfg.Selectors.StartDate) != "" {
			warnings = append(warnings, "extraction_method is \"ics\": CSS selectors will be ignored (ICS feed is parsed directly)")
		}
		// ICS sources: warn if tier is explicitly set to non-zero (it's ignored)
		if cfg.Tier != 0 {
			warnings = append(warnings, fmt.Sprintf("extraction_method is \"ics\": tier %d will be ignored (ICS extraction does not use tier-based dispatch)", cfg.Tier))
		}
	case ExtractionMethodEventFeed, ExtractionMethodBiblioCommonsRSS:
		// Event feeds are parsed directly, bypassing tiers and selectors.
		if strings.TrimSpace(cfg.Selectors.EventList) != "" ||
			strings.TrimSpace(cfg.Selectors.Name) != "" ||
			strings.TrimSpace(cfg.Selectors.StartDate) != "" {
			warnings = append(warnings, fmt.Sprintf("extraction_method is %q: CSS selectors will be ignored (the feed is parsed directly)", cfg.ExtractionMethod))
		}
		if cfg.Tier != 0 {
			warnings = append(warnings, fmt.Sprintf("extraction_method is %q: tier %d will be ignored (feed extraction does not use tier-based dispatch)", cfg.ExtractionMethod, cfg.Tier))
		}
	default:
		errs = append(errs, fmt.Sprintf("extraction_method: must be \"\" (default), \"scraper\", \"ics\", \"event_feed\", or \"bibliocommons_rss\", got %q", cfg.ExtractionMethod))
	}
	errs = append(errs, validateEnrichConfig(cfg)...)
	errs = append(errs, validateEventFeed(cfg)...)

	if cfg.Domain != "" {
		switch cfg.Domain {
		case "arts", "music", "culture", "sports", "community", "education", "general":
			// valid
		default:
			errs = append(errs, fmt.Sprintf("domain: invalid event_domain %q (valid: arts, music, culture, sports, community, education, general)", cfg.Domain))
		}
	}

	if cfg.TLSFingerprint != "" && cfg.TLSFingerprint != "chrome_auto" {
		errs = append(errs, fmt.Sprintf("tls_fingerprint: invalid value %q (valid: \"\" (disabled), \"chrome_auto\")", cfg.TLSFingerprint))
	}

	// Validate against the same payload-suppressible allowlist the ingest API
	// enforces, so YAML cannot request something the server silently ignores.
	if cfg.HorizonDays != nil && *cfg.HorizonDays < 0 {
		errs = append(errs, "horizon_days: must be non-negative")
	}

	if err := events.ValidateSuppressReviewWarnings(cfg.SuppressReviewWarnings); err != nil {
		errs = append(errs, "suppress_review_warnings: "+err.Error())
	}

	if cfg.MaxPages < 0 {
		errs = append(errs, fmt.Sprintf("max_pages: must be > 0, got %d", cfg.MaxPages))
	}

	// Warn about deprecated selectors.description usage.
	// Skip this warning if the config has already been normalized (loadFile/SourceConfigFromDomain
	// already emitted accurate warnings based on the original input state).
	if !cfg.normalized && cfg.Selectors.Description != "" {
		if len(cfg.Selectors.DescriptionSelectors) > 0 {
			warnings = append(warnings, msgDescriptionDeprecatedBoth)
		} else {
			warnings = append(warnings, msgDescriptionDeprecated)
		}
	}

	// Warn about unrecognised FieldMap keys. These are non-fatal: the scraper
	// silently ignores unknown keys, but a typo (e.g. "strat_date") would
	// produce an empty field with no other indication to the operator.
	if cfg.REST != nil {
		for k := range cfg.REST.FieldMap {
			if _, ok := knownFieldMapKeys[k]; !ok {
				warnings = append(warnings, fmt.Sprintf("rest.field_map: unrecognised key %q (known keys: name, start_date, end_date, url, image, location, description)", k))
			}
		}
	}

	if len(errs) > 0 {
		return warnings, errors.New(strings.Join(errs, "; "))
	}
	return warnings, nil
}

// LoadSourceConfigs reads all *.yaml files from dir (skipping files starting
// with "_"), parses each into a SourceConfig with defaults applied, validates
// each config, and returns the slice of valid configs. If any config is
// invalid an error is returned that includes the file path and field errors.
// A non-existent directory returns an empty slice with no error.
func LoadSourceConfigs(dir string, logger zerolog.Logger) ([]SourceConfig, error) {
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return []SourceConfig{}, nil
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("reading source config dir %s: %w", dir, err)
	}

	var configs []SourceConfig
	var validationErrors []string
	seen := make(map[string]string) // name → file path of first occurrence

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, "_") {
			continue
		}
		if filepath.Ext(name) != ".yaml" {
			continue
		}

		filePath := filepath.Join(dir, name)
		cfg, err := loadFile(filePath, logger)
		if err != nil {
			return nil, fmt.Errorf("loading %s: %w", filePath, err)
		}

		warnings, err := ValidateConfigWithWarnings(cfg)
		for _, w := range warnings {
			logger.Warn().Str("file", filePath).Str("warning", w).Msg("source config warning")
		}
		if err != nil {
			validationErrors = append(validationErrors, fmt.Sprintf("%s: %s", filePath, err.Error()))
			continue
		}

		if first, dup := seen[cfg.Name]; dup {
			validationErrors = append(validationErrors,
				fmt.Sprintf("%s: duplicate source name %q (already defined in %s)", filePath, cfg.Name, first))
			continue
		}
		// Validate the raw list first (an empty entry must fail, matching the
		// HTTP boundary), then store the normalized form.
		cfg.SuppressReviewWarnings = events.NormalizeReviewWarningCodes(cfg.SuppressReviewWarnings)
		seen[cfg.Name] = filePath
		configs = append(configs, cfg)
	}

	if len(validationErrors) > 0 {
		return configs, fmt.Errorf("invalid source configs:\n  %s", strings.Join(validationErrors, "\n  "))
	}
	return configs, nil
}

// LoadSourceConfig reads a single YAML source config file, applies defaults,
// and validates it. It is the public counterpart of the internal loadFile,
// intended for use by CLI commands that accept an explicit config path.
func LoadSourceConfig(path string, logger zerolog.Logger) (SourceConfig, error) {
	cfg, err := loadFile(path, logger)
	if err != nil {
		return SourceConfig{}, fmt.Errorf("loading %s: %w", path, err)
	}
	if err := ValidateConfig(cfg); err != nil {
		return SourceConfig{}, fmt.Errorf("%s: %w", path, err)
	}
	// Validate the raw list first (see LoadSourceConfigs), then normalize.
	cfg.SuppressReviewWarnings = events.NormalizeReviewWarningCodes(cfg.SuppressReviewWarnings)
	return cfg, nil
}

// normalizeDescriptionSelectors applies the precedence rule: when Description
// (single selector) is set, it takes precedence over DescriptionSelectors.
// The Description value becomes the single element in DescriptionSelectors.
// This ensures a single extraction code path in Tier 1/Tier 2.
//
// Returns true if the original Description field was non-empty (before
// normalization), allowing callers to emit accurate deprecation warnings
// that reflect the actual input rather than the post-normalization state.
func normalizeDescriptionSelectors(cfg *SourceConfig) bool {
	hadDescription := cfg.Selectors.Description != ""
	if cfg.Selectors.Description != "" {
		cfg.Selectors.DescriptionSelectors = []string{cfg.Selectors.Description}
	} else if len(cfg.Selectors.DescriptionSelectors) > 0 {
		// Already populated from input, keep as-is
	} else {
		// Neither set — leave empty (no description extraction)
		cfg.Selectors.DescriptionSelectors = nil
	}
	return hadDescription
}

// loadFile reads a single YAML source config file and applies defaults.
func loadFile(path string, logger zerolog.Logger) (SourceConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return SourceConfig{}, err
	}

	// Start from defaults so zero-value booleans and ints are set properly.
	cfg := DefaultSourceConfig()
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return SourceConfig{}, fmt.Errorf("parsing YAML: %w", err)
	}

	// Apply conditional defaults that depend on parsed values.
	if cfg.TrustLevel == 0 {
		cfg.TrustLevel = 5
	}
	if cfg.MaxPages == 0 {
		cfg.MaxPages = 10
	}
	if cfg.REST != nil {
		if cfg.REST.ResultsField == "" {
			cfg.REST.ResultsField = "results"
		}
		if cfg.REST.NextField == "" {
			cfg.REST.NextField = "next"
		}
	}
	if cfg.Headless.Iframe != nil && cfg.Headless.Iframe.WaitTimeoutMs == 0 {
		cfg.Headless.Iframe.WaitTimeoutMs = 10000
	}

	// Track original DescriptionSelectors presence before normalization for accurate warning.
	hadDescriptionSelectors := len(cfg.Selectors.DescriptionSelectors) > 0
	hadDescription := normalizeDescriptionSelectors(&cfg)
	cfg.normalized = true

	emitDescriptionDeprecationWarnings(logger, "file", path, hadDescription, hadDescriptionSelectors)

	return cfg, nil
}
