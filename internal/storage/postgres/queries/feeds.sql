-- SQLc queries for change feeds.

-- name: ListEventChanges :many
SELECT ec.id,
       ec.event_id,
       ec.action,
       ec.changed_fields,
       -- Delete snapshots store the tombstone payload instead of the event row.
       CASE WHEN ec.action = 'delete' AND e.synthetic AND jsonb_typeof(ec.snapshot) = 'object'
            THEN ec.snapshot || '{"sel:synthetic":true}'::jsonb
            ELSE ec.snapshot
       END::jsonb AS snapshot,
       ec.changed_at,
       ec.sequence_number,
       e.ulid AS event_ulid,
       e.federation_uri,
       e.license_url,
       e.license_status,
       es.source_timestamp,
       e.created_at AS received_timestamp,
       eo.start_time AS occurrence_start_time,
       eo.end_time   AS occurrence_end_time,
       p.name        AS venue_name,
       p.street_address   AS venue_street_address,
       p.address_locality AS venue_address_locality,
       p.address_region   AS venue_address_region,
       p.address_country  AS venue_address_country
  FROM event_changes ec
  JOIN events e ON e.id = ec.event_id
  LEFT JOIN (
    SELECT event_id,
           MAX(retrieved_at)::timestamptz AS source_timestamp
      FROM event_sources
     GROUP BY event_id
  ) es ON es.event_id = ec.event_id
  LEFT JOIN LATERAL (
    SELECT start_time, end_time
      FROM event_occurrences
     WHERE event_id = ec.event_id
     ORDER BY start_time ASC
     LIMIT 1
  ) eo ON true
  LEFT JOIN places p ON p.id = e.primary_venue_id
  WHERE (sqlc.narg('after_sequence')::bigint IS NULL OR ec.sequence_number > sqlc.narg('after_sequence')::bigint)
    AND (sqlc.narg('after_timestamp')::timestamptz IS NULL OR ec.changed_at >= sqlc.narg('after_timestamp')::timestamptz)
    AND (sqlc.narg('action')::text IS NULL OR ec.action = sqlc.narg('action')::text)
    -- Federation v1 cannot represent registration-gated physical or online access.
    -- Once it is published, publish the new snapshot and keep gated history out.
    AND e.public_locality IS NULL
    AND (ec.snapshot->>'public_locality') IS NULL
    AND e.virtual_location_disclosure = ''
    AND COALESCE(ec.snapshot->>'virtual_location_disclosure', '') = ''
    -- Federation v1 consumers expect CC0 and cannot import contributor obligations.
    -- Apply eligibility before pagination and check historical snapshots as well.
    AND e.license_status = 'cc0'
    AND COALESCE(ec.snapshot->>'license_status', e.license_status) = 'cc0'
    -- Legacy imports can disagree with their status column. Check both URLs
    -- and allow an absent declaration to retain the historical CC0 default.
    AND NOT EXISTS (
      SELECT 1
      FROM unnest(ARRAY[e.license_url, ec.snapshot->>'license_url']) AS declarations(url)
      WHERE COALESCE(trim(url), '') <> ''
        AND lower(rtrim(trim(url), '/')) NOT IN (
          'cc0', 'cc0-1.0',
          'http://creativecommons.org/publicdomain/zero/1.0',
          'https://creativecommons.org/publicdomain/zero/1.0'
        )
    )
    AND NOT EXISTS (
      SELECT 1
      FROM jsonb_array_elements(
        e.license_attributions || COALESCE(ec.snapshot->'license_attributions', '[]'::jsonb)
      ) AS contribution(entry)
      WHERE (entry->>'license') IS DISTINCT FROM 'CC0-1.0'
         OR entry->>'licenseURL' IS DISTINCT FROM 'https://creativecommons.org/publicdomain/zero/1.0/'
         OR COALESCE(entry->>'attributionText', '') <> ''
         OR COALESCE(entry->>'attributionURL', '') <> ''
    )
    -- Public change feed visibility. Create/update rows are visible only when
    -- both the event and the recorded snapshot are in the public allowlist.
    -- Delete rows are visible only when the event was publicly visible before
    -- that deletion (events.first_published_at, maintained by the
    -- trg_events_first_published_at trigger). The <= bound keeps an earlier
    -- never-public delete row hidden if the event is later republished, so a
    -- rejected submission that never left draft/pending_review does not leak
    -- its tombstone @id/name/reason. Rows created before the change log existed
    -- have a NULL first_published_at and fail closed; create/update rows still
    -- fall back to the current event state. Mirrors events.PublicStates.
    AND (
      (
        ec.action <> 'delete'
        AND e.lifecycle_state = ANY(sqlc.arg('public_states')::text[])
        AND COALESCE(ec.snapshot->>'lifecycle_state', e.lifecycle_state) = ANY(sqlc.arg('public_states')::text[])
      )
      OR (
        ec.action = 'delete'
        AND e.first_published_at IS NOT NULL
        AND e.first_published_at <= ec.changed_at
      )
    )
 ORDER BY ec.sequence_number ASC
 LIMIT sqlc.arg('limit');

-- name: GetEventChangeByID :one
SELECT ec.id,
       ec.event_id,
       ec.action,
       ec.changed_fields,
       ec.snapshot,
       ec.changed_at,
       ec.sequence_number,
       e.ulid AS event_ulid,
       e.federation_uri,
       e.license_url,
       e.license_status,
       es.source_timestamp,
       e.created_at AS received_timestamp
  FROM event_changes ec
  JOIN events e ON e.id = ec.event_id
  LEFT JOIN (
    SELECT event_id,
           MAX(retrieved_at)::timestamptz AS source_timestamp
      FROM event_sources
     GROUP BY event_id
  ) es ON es.event_id = ec.event_id
 WHERE ec.id = $1
 LIMIT 1;

-- name: GetLatestEventChange :one
SELECT ec.sequence_number,
       ec.changed_at
  FROM event_changes ec
 ORDER BY ec.sequence_number DESC
 LIMIT 1;

-- name: ListEventTombstones :many
SELECT et.id,
       et.event_id,
       et.event_uri,
       et.deleted_at,
       et.deletion_reason,
       et.superseded_by_uri,
       et.payload
  FROM event_tombstones et
 WHERE (sqlc.narg('after_timestamp')::timestamptz IS NULL OR et.deleted_at >= sqlc.narg('after_timestamp')::timestamptz)
 ORDER BY et.deleted_at ASC
 LIMIT sqlc.arg('limit');

-- name: GetEventTombstoneByURI :one
SELECT et.id,
       et.event_id,
       et.event_uri,
       et.deleted_at,
       et.deletion_reason,
       et.superseded_by_uri,
       et.payload
  FROM event_tombstones et
 WHERE et.event_uri = $1
 LIMIT 1;
