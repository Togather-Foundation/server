-- name: LockSourceMoveAttributions :exec
LOCK TABLE sources, event_sources IN SHARE ROW EXCLUSIVE MODE;

-- name: GetSourceMoveURLs :many
SELECT source_id::text AS source_id, feed_url, is_canonical
FROM source_feed_urls
WHERE retired_at IS NULL AND (source_id = sqlc.arg(source_id)::text::uuid
   OR feed_url IN (sqlc.arg(from_url)::text, sqlc.arg(to_url)::text));

-- name: HasSourceMoveDestinationHistory :one
SELECT EXISTS (
  SELECT 1 FROM source_feed_urls WHERE feed_url = sqlc.arg(feed_url)::text
  UNION ALL
  SELECT 1 FROM event_sources
  WHERE normalized_source_feed_url(source_url) = sqlc.arg(feed_url)::text
  UNION ALL
  SELECT 1 FROM source_repair_attribution_archive
  WHERE normalized_source_feed_url(original_attribution->>'source_url') = sqlc.arg(feed_url)::text
  UNION ALL
  SELECT 1 FROM sources
  WHERE normalized_source_feed_url(base_url) = sqlc.arg(feed_url)::text
)::boolean;

-- name: ListSourceMoveIdentityConflicts :many
SELECT i.synthetic, array_agg(e.ulid ORDER BY e.ulid)::text[] AS event_ulids
FROM source_feed_event_identities i JOIN events e ON e.id = i.event_id
WHERE i.source_id = sqlc.arg(source_id)::text::uuid
GROUP BY i.source_event_id, i.synthetic
HAVING count(*) > 1
ORDER BY i.source_event_id, i.synthetic;

-- name: CountSourceMoveContinuityMatches :one
SELECT count(DISTINCT source_event_id)
FROM source_feed_event_identities
WHERE source_id = sqlc.arg(source_id)::text::uuid
  AND NOT synthetic
  AND source_event_id = ANY(sqlc.arg(upstream_ids)::text[]);

-- name: DemoteSourceMoveOrigin :execrows
UPDATE source_feed_urls SET is_canonical = FALSE
WHERE source_id = sqlc.arg(source_id)::text::uuid AND feed_url = sqlc.arg(from_url)::text
  AND retired_at IS NULL AND is_canonical;

-- name: UpdateSourceMoveProjection :execrows
UPDATE sources SET feed_url = sqlc.arg(to_url)::text, base_url = sqlc.arg(to_url)::text
WHERE id = sqlc.arg(source_id)::text::uuid AND feed_url = sqlc.arg(from_url)::text;

-- name: RecordSourceMove :exec
INSERT INTO source_feed_moves (source_id, from_url, to_url, operator_subject, continuity_samples, continuity_matches)
VALUES (sqlc.arg(source_id)::text::uuid, sqlc.arg(from_url)::text, sqlc.arg(to_url)::text, current_user, sqlc.arg(continuity_samples), sqlc.arg(continuity_matches));

-- name: HasAppliedSourceMove :one
SELECT EXISTS (
  SELECT 1 FROM source_feed_moves
  WHERE source_id = sqlc.arg(source_id)::text::uuid AND from_url = sqlc.arg(from_url)::text AND to_url = sqlc.arg(to_url)::text
)::boolean;

-- name: ListSourceMoveActiveLinks :many
SELECT e.ulid, e.public_url FROM events e
WHERE e.public_url IS NOT NULL AND e.public_url <> ''
  AND e.deleted_at IS NULL AND e.lifecycle_state NOT IN ('deleted', 'cancelled', 'completed')
  AND (EXISTS (
    SELECT 1 FROM source_feed_event_identities i
    WHERE i.source_id = sqlc.arg(source_id)::text::uuid AND i.event_id = e.id
  ) OR EXISTS (
    SELECT 1 FROM event_sources es JOIN source_feed_urls f
      ON f.feed_url = normalized_source_feed_url(es.source_url)
    WHERE es.event_id = e.id AND f.source_id = sqlc.arg(source_id)::text::uuid
      AND f.retired_at IS NULL
  ))
  AND EXISTS (
    SELECT 1 FROM event_occurrences o WHERE o.event_id = e.id
      AND CASE WHEN o.is_all_day THEN
        (COALESCE(o.end_time, o.start_time) AT TIME ZONE o.timezone)::date >= (statement_timestamp() AT TIME ZONE o.timezone)::date
      ELSE COALESCE(o.end_time, o.start_time) >= statement_timestamp() END
  )
ORDER BY e.ulid;

-- Lock URL edits while allowing foreign key checks from concurrent attribution writes.
-- name: LockSourceMoveRepairEvents :many
SELECT e.ulid FROM events e
WHERE e.ulid = ANY(sqlc.arg(event_ulids)::text[])
ORDER BY e.id FOR NO KEY UPDATE;

-- name: InspectSourceMoveLink :one
SELECT e.id,
       coalesce(e.public_url = sqlc.arg(old_url)::text, false)::boolean AS old_link_matches,
       coalesce(e.public_url = sqlc.arg(new_url)::text, false)::boolean AS new_link_matches,
       (e.deleted_at IS NULL AND e.lifecycle_state NOT IN ('deleted', 'cancelled', 'completed')
       AND EXISTS (SELECT 1 FROM event_occurrences o WHERE o.event_id = e.id
          AND CASE WHEN o.is_all_day THEN
            (COALESCE(o.end_time, o.start_time) AT TIME ZONE o.timezone)::date >= (statement_timestamp() AT TIME ZONE o.timezone)::date
          ELSE COALESCE(o.end_time, o.start_time) >= statement_timestamp() END))::boolean AS active,
       EXISTS (SELECT 1 FROM source_feed_event_identities i
         WHERE i.source_id = sqlc.arg(source_id)::text::uuid
           AND i.event_id = e.id AND i.source_event_id = sqlc.arg(source_event_id)::text
           AND i.synthetic = e.synthetic)::boolean AS attributed,
       EXISTS (SELECT 1 FROM source_feed_event_link_repairs r
         WHERE r.source_id = sqlc.arg(source_id)::text::uuid AND r.event_id = e.id
           AND r.old_url = sqlc.arg(old_url)::text AND r.new_url = sqlc.arg(new_url)::text)::boolean AS already_repaired
FROM events e WHERE e.ulid = sqlc.arg(event_ulid)::text;

-- name: ApplySourceMoveLinkRepair :execrows
WITH repaired AS (
  UPDATE events e SET public_url = sqlc.arg(new_url)::text, updated_at = now()
  WHERE e.id = sqlc.arg(event_id)::uuid
    AND e.public_url = sqlc.arg(old_url)::text
    AND e.deleted_at IS NULL AND e.lifecycle_state NOT IN ('deleted', 'cancelled', 'completed')
    AND EXISTS (SELECT 1 FROM event_occurrences o WHERE o.event_id = e.id
       AND CASE WHEN o.is_all_day THEN
         (COALESCE(o.end_time, o.start_time) AT TIME ZONE o.timezone)::date >= (statement_timestamp() AT TIME ZONE o.timezone)::date
       ELSE COALESCE(o.end_time, o.start_time) >= statement_timestamp() END)
  RETURNING e.id
)
INSERT INTO source_feed_event_link_repairs (source_id, event_id, old_url, new_url, operator_subject, old_http_status)
SELECT sqlc.arg(source_id)::text::uuid, repaired.id, sqlc.arg(old_url)::text, sqlc.arg(new_url)::text, current_user, sqlc.arg(old_http_status)
FROM repaired;
