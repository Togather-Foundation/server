-- name: ListSourcePreflightRegistry :many
SELECT s.id, s.name, s.base_url, s.feed_url, s.trust_level, s.license_url, s.license_type,
       ARRAY(SELECT f.feed_url FROM source_feed_urls f
             WHERE f.source_id=s.id AND NOT f.is_canonical AND f.retired_at IS NULL ORDER BY f.feed_url)::text[] AS feed_aliases
FROM sources s ORDER BY s.created_at, s.id;

-- Source reconciliation uses the same snapshot for its dry run and apply.
-- Locks prevent concurrent ingest/config writes from invalidating that snapshot.
-- name: LockSourceRegistryExclusive :exec
SELECT pg_advisory_xact_lock(hashtextextended('togather:sources:registry', 0));

-- name: LockSourceRepairTables :exec
LOCK TABLE sources, event_sources, field_provenance, event_changes, api_keys, scraper_sources IN SHARE ROW EXCLUSIVE MODE;

-- name: ListSourceRepairRegistry :many
SELECT sqlc.embed(s),
       (SELECT count(*) FROM event_sources es WHERE es.source_id=s.id) AS event_references,
       ARRAY(SELECT f.feed_url FROM source_feed_urls f
             WHERE f.source_id=s.id AND NOT f.is_canonical AND f.retired_at IS NULL ORDER BY f.feed_url)::text[] AS feed_aliases,
       (EXISTS(SELECT 1 FROM source_feed_urls f WHERE f.source_id=s.id AND NOT f.is_canonical)
        OR EXISTS(SELECT 1 FROM source_feed_event_identities i WHERE i.source_id=s.id)
        OR EXISTS(SELECT 1 FROM source_feed_moves m WHERE m.source_id=s.id)
        OR EXISTS(SELECT 1 FROM source_feed_event_link_repairs r WHERE r.source_id=s.id)
        OR EXISTS(SELECT 1 FROM field_provenance fp WHERE fp.source_id=s.id)
        OR EXISTS(SELECT 1 FROM event_changes ec WHERE ec.source_id=s.id)
        OR EXISTS(SELECT 1 FROM api_keys ak WHERE ak.source_id=s.id))::boolean AS other_references,
       (s.trust_level <> 5 OR s.license_type <> 'CC0'
        OR s.license_url <> 'https://creativecommons.org/publicdomain/zero/1.0/'
        OR coalesce(s.config, '{}'::jsonb) <> '{}'::jsonb
        OR s.api_endpoint IS NOT NULL OR s.api_key_encrypted IS NOT NULL
        OR coalesce(s.requires_authentication,false)
        OR s.rate_limit_requests IS NOT NULL OR s.rate_limit_window_seconds IS NOT NULL
        OR s.contact_email IS NOT NULL OR s.contact_url IS NOT NULL
        OR s.notes IS NOT NULL OR NOT coalesce(s.is_active,true))::boolean AS metadata_protected
FROM sources s ORDER BY s.created_at, s.id;

-- name: ListSourceRepairConfigs :many
SELECT name, url, urls, trust_level, license, suppress_review_warnings
FROM scraper_sources ORDER BY name;

-- name: ListSourceRepairAttributions :many
SELECT sqlc.embed(es) FROM event_sources es ORDER BY es.id;

-- name: CountSourceRepairArchivedAttributions :one
SELECT count(*) FROM source_repair_attribution_archive;

-- name: ArchiveSourceRepairAttribution :execrows
INSERT INTO source_repair_attribution_archive (
  original_attribution_id, canonical_attribution_id, original_attribution, original_source
)
SELECT es.id, sqlc.arg('canonical_attribution_id')::uuid, to_jsonb(es), to_jsonb(s)
FROM event_sources es JOIN sources s ON s.id=es.source_id
WHERE es.id=sqlc.arg('original_attribution_id')
ON CONFLICT (original_attribution_id) DO NOTHING;

-- name: DeleteArchivedSourceRepairAttribution :execrows
DELETE FROM event_sources es
WHERE es.id=sqlc.arg('attribution_id')
AND EXISTS (
  SELECT 1 FROM source_repair_attribution_archive archived
  WHERE archived.original_attribution_id=es.id AND archived.original_attribution=to_jsonb(es)
);

-- name: MoveSourceRepairAttribution :execrows
UPDATE event_sources SET source_id=sqlc.arg('target_source')
WHERE id=sqlc.arg('attribution_id');

-- name: UseConfiguredSourceTrust :execrows
UPDATE sources SET trust_level=sqlc.arg('new_trust')
WHERE id=sqlc.arg('source_id') AND feed_url=sqlc.arg('feed_url')::text
  AND trust_level=sqlc.arg('old_trust')
  AND license_url=sqlc.arg('license_url') AND license_type=sqlc.arg('license_type');

-- name: MoveSourceRepairFields :execrows
UPDATE field_provenance fp SET source_id=sqlc.arg('target_source')
WHERE fp.event_id=sqlc.arg('event_id') AND fp.source_id=sqlc.arg('old_source')
AND NOT EXISTS (
  SELECT 1 FROM field_provenance twin
  WHERE twin.event_id=fp.event_id AND twin.field_path=fp.field_path
    AND twin.source_id=sqlc.arg('target_source') AND twin.observed_at=fp.observed_at
);

-- name: MoveSourceRepairChanges :execrows
UPDATE event_changes SET source_id=sqlc.arg('target_source')
WHERE event_id=sqlc.arg('event_id') AND source_id=sqlc.arg('old_source');

-- name: CountSourceRepairRetainedFields :one
SELECT count(*) FROM field_provenance fp
WHERE fp.event_id=sqlc.arg('event_id') AND fp.source_id=sqlc.arg('old_source')
AND EXISTS (
  SELECT 1 FROM field_provenance twin
  WHERE twin.event_id=fp.event_id AND twin.field_path=fp.field_path
    AND twin.source_id=sqlc.arg('target_source') AND twin.observed_at=fp.observed_at
);

-- name: ListSourceIdentityConflictFeeds :many
SELECT s.feed_url, count(*) AS disputed_keys
FROM (
  SELECT source_id
  FROM source_feed_event_identities
  GROUP BY source_id, source_event_id, synthetic
  HAVING count(*) > 1
) i JOIN sources s ON s.id = i.source_id
GROUP BY s.feed_url
ORDER BY s.feed_url;

-- name: ListSourceAuditFragments :many
WITH attributions AS (
  SELECT es.source_id, es.event_id,
         coalesce(owner.feed_url, normalized_source_feed_url(es.source_url)) AS feed
  FROM event_sources es
  LEFT JOIN source_feed_urls f ON f.feed_url = normalized_source_feed_url(es.source_url) AND f.retired_at IS NULL
  LEFT JOIN sources owner ON owner.id=f.source_id
)
SELECT a.feed::text AS feed, count(DISTINCT a.source_id) AS source_rows,
       count(DISTINCT a.event_id) AS events,
       bool_and(EXISTS (SELECT 1 FROM scraper_sources ss WHERE ss.name=s.name))::boolean AS all_configured
FROM attributions a JOIN sources s ON s.id=a.source_id
GROUP BY a.feed HAVING count(DISTINCT a.source_id) > 1
ORDER BY events DESC, a.feed;

-- name: DeleteSourceRepairOrphan :execrows
DELETE FROM sources s WHERE s.id=sqlc.arg('source_id')
  AND NOT EXISTS (SELECT 1 FROM event_sources es WHERE es.source_id=s.id)
  AND NOT EXISTS (SELECT 1 FROM field_provenance fp WHERE fp.source_id=s.id)
  AND NOT EXISTS (SELECT 1 FROM event_changes ec WHERE ec.source_id=s.id)
  AND NOT EXISTS (SELECT 1 FROM api_keys ak WHERE ak.source_id=s.id)
  AND NOT EXISTS (SELECT 1 FROM source_feed_urls f WHERE f.source_id=s.id AND NOT f.is_canonical)
  AND NOT EXISTS (SELECT 1 FROM source_feed_event_identities i WHERE i.source_id=s.id)
  AND NOT EXISTS (SELECT 1 FROM source_feed_moves m WHERE m.source_id=s.id)
  AND NOT EXISTS (SELECT 1 FROM source_feed_event_link_repairs r WHERE r.source_id=s.id);
