-- SQLc queries for scraper_sources and linkage tables.

-- name: UpsertScraperSource :one
-- Insert or update a scraper source by name (used by 'server scrape sync').
INSERT INTO scraper_sources (
  name, url, urls, tier, schedule, trust_level, license, attribution_text, attribution_url, event_domain, tls_fingerprint, enabled,
  max_pages, selectors, notes, exclude_url_pattern, exclude_title_pattern, event_url_pattern, skip_multi_session_check,
  multi_session_duration_threshold, suppress_review_warnings, follow_event_urls, timezone,
  last_scraped_at,
  headless_wait_selector, headless_wait_timeout_ms, headless_pagination_btn,
  headless_headers, headless_rate_limit_ms,
  headless_wait_network_idle, headless_undetected, headless_iframe, headless_intercept,
  graphql_config,
  rest_config,
  sitemap_config,
  enrich_config,
  feed_config,
  default_location,
  extraction_method,
  insecure_skip_verify,
  job_timeout_seconds,
  request_timeout_seconds,
  max_body_bytes,
  horizon_days,
  updated_at
) VALUES (
  sqlc.arg('name'),
  sqlc.arg('url'),
  sqlc.arg('urls'),
  sqlc.arg('tier'),
  sqlc.arg('schedule'),
  sqlc.arg('trust_level'),
  sqlc.arg('license'),
  sqlc.arg('attribution_text'),
  sqlc.arg('attribution_url'),
  sqlc.arg('event_domain'),
  sqlc.arg('tls_fingerprint'),
  sqlc.arg('enabled'),
  sqlc.arg('max_pages'),
  sqlc.arg('selectors'),
  sqlc.arg('notes'),
  sqlc.arg('exclude_url_pattern'),
  sqlc.arg('exclude_title_pattern'),
  sqlc.arg('event_url_pattern'),
  sqlc.arg('skip_multi_session_check'),
  sqlc.arg('multi_session_duration_threshold'),
  sqlc.arg('suppress_review_warnings'),
  sqlc.arg('follow_event_urls'),
  sqlc.arg('timezone'),
  sqlc.arg('last_scraped_at'),
  sqlc.arg('headless_wait_selector'),
  sqlc.arg('headless_wait_timeout_ms'),
  sqlc.arg('headless_pagination_btn'),
  sqlc.arg('headless_headers'),
  sqlc.arg('headless_rate_limit_ms'),
  sqlc.arg('headless_wait_network_idle'),
  sqlc.arg('headless_undetected'),
  sqlc.arg('headless_iframe'),
  sqlc.arg('headless_intercept'),
  sqlc.arg('graphql_config'),
  sqlc.arg('rest_config'),
  sqlc.arg('sitemap_config'),
  sqlc.narg('enrich_config'),
  sqlc.narg('feed_config'),
  sqlc.arg('default_location'),
  sqlc.arg('extraction_method'),
  sqlc.arg('insecure_skip_verify'),
  sqlc.arg('job_timeout_seconds'),
  sqlc.arg('request_timeout_seconds'),
  sqlc.arg('max_body_bytes'),
  sqlc.narg('horizon_days'),
  NOW()
)
ON CONFLICT (name) DO UPDATE SET
  url                      = EXCLUDED.url,
  urls                     = EXCLUDED.urls,
  tier                     = EXCLUDED.tier,
  schedule                 = EXCLUDED.schedule,
  trust_level              = EXCLUDED.trust_level,
  license                  = EXCLUDED.license,
  attribution_text         = EXCLUDED.attribution_text,
  attribution_url          = EXCLUDED.attribution_url,
  event_domain             = EXCLUDED.event_domain,
  tls_fingerprint          = EXCLUDED.tls_fingerprint,
  max_pages                = EXCLUDED.max_pages,
  selectors                = EXCLUDED.selectors,
  notes                    = EXCLUDED.notes,
  exclude_url_pattern = EXCLUDED.exclude_url_pattern,
  exclude_title_pattern = EXCLUDED.exclude_title_pattern,
  event_url_pattern        = EXCLUDED.event_url_pattern,
  skip_multi_session_check = EXCLUDED.skip_multi_session_check,
  multi_session_duration_threshold = EXCLUDED.multi_session_duration_threshold,
  suppress_review_warnings = EXCLUDED.suppress_review_warnings,
  follow_event_urls        = EXCLUDED.follow_event_urls,
  timezone                 = EXCLUDED.timezone,
  last_scraped_at          = COALESCE(EXCLUDED.last_scraped_at, scraper_sources.last_scraped_at),
  headless_wait_selector   = EXCLUDED.headless_wait_selector,
  headless_wait_timeout_ms = EXCLUDED.headless_wait_timeout_ms,
  headless_pagination_btn  = EXCLUDED.headless_pagination_btn,
  headless_headers         = EXCLUDED.headless_headers,
  headless_rate_limit_ms   = EXCLUDED.headless_rate_limit_ms,
  headless_wait_network_idle = EXCLUDED.headless_wait_network_idle,
  headless_undetected      = EXCLUDED.headless_undetected,
  headless_iframe          = EXCLUDED.headless_iframe,
  headless_intercept       = EXCLUDED.headless_intercept,
  graphql_config           = EXCLUDED.graphql_config,
  rest_config              = EXCLUDED.rest_config,
  sitemap_config           = EXCLUDED.sitemap_config,
  enrich_config            = EXCLUDED.enrich_config,
  feed_config              = EXCLUDED.feed_config,
  default_location         = EXCLUDED.default_location,
  extraction_method        = EXCLUDED.extraction_method,
  insecure_skip_verify     = EXCLUDED.insecure_skip_verify,
  job_timeout_seconds      = EXCLUDED.job_timeout_seconds,
  request_timeout_seconds          = EXCLUDED.request_timeout_seconds,
  max_body_bytes           = EXCLUDED.max_body_bytes,
  horizon_days             = EXCLUDED.horizon_days,
  updated_at               = NOW()
RETURNING sqlc.embed(scraper_sources);

-- name: GetScraperSourceByName :one
-- Get a single scraper source by unique name.
SELECT sqlc.embed(scraper_sources) FROM scraper_sources
 WHERE name = sqlc.arg('name');

-- name: GetScraperSourceByID :one
-- Get a single scraper source by primary key.
SELECT sqlc.embed(scraper_sources) FROM scraper_sources
 WHERE id = sqlc.arg('id');

-- name: ListScraperSources :many
-- List all scraper sources, optionally filtered by enabled flag.
SELECT sqlc.embed(scraper_sources) FROM scraper_sources
 WHERE (sqlc.narg('enabled')::boolean IS NULL OR enabled = sqlc.narg('enabled'))
 ORDER BY name ASC;

-- name: UpdateScraperSourceLastScraped :exec
-- Update last_scraped_at timestamp after a successful scrape run.
UPDATE scraper_sources
   SET last_scraped_at = NOW(),
       updated_at      = NOW()
 WHERE name = sqlc.arg('name');

-- name: SetScraperSourceEnabled :one
-- Enable or disable a scraper source by name. Returns the updated row.
UPDATE scraper_sources
   SET enabled    = sqlc.arg('enabled'),
       updated_at = NOW()
 WHERE name = sqlc.arg('name')
RETURNING sqlc.embed(scraper_sources);

-- name: DeleteScraperSource :exec
-- Delete a scraper source by name.
DELETE FROM scraper_sources WHERE name = sqlc.arg('name');

-- name: LinkOrgScraperSource :exec
-- Associate an organization with a scraper source.
INSERT INTO org_scraper_sources (organization_id, scraper_source_id)
VALUES (sqlc.arg('organization_id'), sqlc.arg('scraper_source_id'))
ON CONFLICT DO NOTHING;

-- name: UnlinkOrgScraperSource :exec
-- Remove an organization↔scraper source association.
DELETE FROM org_scraper_sources
 WHERE organization_id   = sqlc.arg('organization_id')
   AND scraper_source_id = sqlc.arg('scraper_source_id');

-- name: ListScraperSourcesByOrg :many
-- List all scraper sources linked to a given organization.
SELECT sqlc.embed(s) FROM scraper_sources s
  JOIN org_scraper_sources l ON l.scraper_source_id = s.id
 WHERE l.organization_id = sqlc.arg('organization_id')
 ORDER BY s.name ASC;

-- name: LinkPlaceScraperSource :exec
-- Associate a place with a scraper source.
INSERT INTO place_scraper_sources (place_id, scraper_source_id)
VALUES (sqlc.arg('place_id'), sqlc.arg('scraper_source_id'))
ON CONFLICT DO NOTHING;

-- name: UnlinkPlaceScraperSource :exec
-- Remove a place↔scraper source association.
DELETE FROM place_scraper_sources
 WHERE place_id           = sqlc.arg('place_id')
   AND scraper_source_id  = sqlc.arg('scraper_source_id');

-- name: ListScraperSourcesByPlace :many
-- List all scraper sources linked to a given place.
SELECT sqlc.embed(s) FROM scraper_sources s
  JOIN place_scraper_sources l ON l.scraper_source_id = s.id
 WHERE l.place_id = sqlc.arg('place_id')
 ORDER BY s.name ASC;

-- name: ListScraperSourcesWithLatestRun :many
-- List all scraper sources with their most recent run stats embedded.
-- last_run_started_at/completed_at/error_message are nullable (NULL when a source
-- has never been run). status and event counts use COALESCE to return non-nullable
-- defaults so SQLc generates simple string/int32 types for those columns.
SELECT sqlc.embed(s),
  r.started_at                        AS last_run_started_at,
  r.completed_at                      AS last_run_completed_at,
  COALESCE(r.status, '')              AS last_run_status,
  COALESCE(r.events_found, 0)         AS last_run_events_found,
  COALESCE(r.events_new, 0)           AS last_run_events_new,
  COALESCE(r.events_dup, 0)          AS last_run_events_dup,
  COALESCE(r.events_failed, 0)       AS last_run_events_failed,
  r.error_message                     AS last_run_error_message
FROM scraper_sources s
LEFT JOIN LATERAL (
  SELECT started_at, completed_at, status,
         events_found, events_new, events_dup, events_failed, error_message
    FROM scraper_runs
   WHERE source_name = s.name
   ORDER BY started_at DESC
   LIMIT 1
) r ON true
WHERE (sqlc.narg('enabled')::boolean IS NULL OR s.enabled = sqlc.narg('enabled'))
ORDER BY s.name ASC;


-- name: GetScraperSourceJobTimeout :one
SELECT job_timeout_seconds FROM scraper_sources WHERE name = $1;
