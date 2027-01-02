-- SQLc queries for sources registry.

-- name: CountAllSources :one
SELECT COUNT(*) FROM sources;

-- name: LockSourceRegistry :exec
SELECT pg_advisory_xact_lock_shared(hashtextextended('togather:sources:registry', 0));

-- name: LockSourceFeed :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(feed_url)::text, 0));

-- name: GetCanonicalSourcePolicy :one
SELECT s.id::text AS id, s.trust_level, s.license_url, s.license_type
FROM source_feed_urls f JOIN sources s ON s.id = f.source_id
WHERE f.feed_url = sqlc.arg(feed_url)::text AND f.retired_at IS NULL;

-- name: HasRetiredFeedURL :one
SELECT EXISTS (
    SELECT 1 FROM source_feed_urls WHERE feed_url = sqlc.arg(feed_url)::text AND retired_at IS NOT NULL
)::boolean;

-- name: PreserveMovedFeedEventLink :one
SELECT EXISTS (
    SELECT 1 FROM source_feed_moves m
    WHERE m.source_id = sqlc.arg(source_id)::text::uuid
      AND (
          EXISTS (
              SELECT 1 FROM source_feed_event_identities i
              WHERE i.source_id = m.source_id AND i.event_id = sqlc.arg(event_id)::text::uuid
          )
          OR EXISTS (
              SELECT 1 FROM event_sources es
              JOIN source_feed_urls f ON f.feed_url = normalized_source_feed_url(es.source_url)
              WHERE es.event_id = sqlc.arg(event_id)::text::uuid
                AND f.source_id = m.source_id AND f.retired_at IS NULL
          )
      )
)::boolean;

-- name: ListLegacyFeedSources :many
SELECT s.id::text, s.trust_level, s.license_url, s.license_type,
 EXISTS (
   SELECT 1 FROM scraper_sources ss,
   LATERAL unnest(CASE WHEN cardinality(ss.urls)>0 THEN ss.urls ELSE ARRAY[ss.url] END) u(url)
   WHERE ss.name=s.name
     AND rtrim(split_part(split_part(u.url, '#', 1), '?', 1), '/') = sqlc.arg(feed_url)::text
 )::boolean AS configured
FROM sources s
WHERE s.feed_url IS NULL
 AND rtrim(split_part(split_part(s.base_url, '#', 1), '?', 1), '/') = sqlc.arg(feed_url)::text
 AND NOT EXISTS (
   SELECT 1 FROM event_sources es WHERE es.source_id=s.id
    AND rtrim(split_part(split_part(es.source_url, '#', 1), '?', 1), '/') <> sqlc.arg(feed_url)::text
 )
ORDER BY configured DESC, s.created_at, s.id;

-- name: AdoptLegacyFeedSource :one
UPDATE sources SET feed_url = sqlc.arg(feed_url)::text,
                   base_url = sqlc.arg(feed_url)::text
WHERE id = sqlc.arg(id)::uuid AND feed_url IS NULL
RETURNING id::text;

-- name: RelabelCanonicalSource :exec
UPDATE sources SET name = sqlc.arg(name)::text
WHERE id = sqlc.arg(source_id)::text::uuid AND name <> sqlc.arg(name)::text;

-- name: InsertCanonicalSource :one
INSERT INTO sources (name, source_type, base_url, feed_url, license_url, license_type, trust_level)
VALUES (sqlc.arg(name), sqlc.arg(source_type), sqlc.arg(feed_url)::text, sqlc.arg(feed_url)::text,
        sqlc.arg(license_url), sqlc.arg(license_type), sqlc.arg(trust_level))
ON CONFLICT (feed_url) WHERE feed_url IS NOT NULL DO UPDATE SET name = sources.name
RETURNING id::text;

-- name: UpsertSourceWithoutURL :one
INSERT INTO sources (name, source_type, base_url, license_url, license_type, trust_level)
VALUES (sqlc.arg(name), sqlc.arg(source_type), NULL, sqlc.arg(license_url), sqlc.arg(license_type), sqlc.arg(trust_level))
ON CONFLICT (name) WHERE base_url IS NULL DO UPDATE SET name = EXCLUDED.name
RETURNING id::text;
