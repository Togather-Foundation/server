-- SQLc queries for places domain.

-- name: ListPlacesByCreatedAt :many
SELECT sqlc.embed(p)
  FROM places p
 WHERE p.deleted_at IS NULL
   AND (sqlc.narg('city')::text IS NULL OR p.address_locality ILIKE '%' || sqlc.narg('city') || '%')
   AND (sqlc.narg('query')::text IS NULL OR p.name ILIKE '%' || sqlc.narg('query') || '%' OR p.description ILIKE '%' || sqlc.narg('query') || '%')
   AND (
     sqlc.narg('cursor_timestamp')::timestamptz IS NULL OR
     p.created_at > sqlc.narg('cursor_timestamp')::timestamptz OR
     (p.created_at = sqlc.narg('cursor_timestamp')::timestamptz AND p.ulid > sqlc.narg('cursor_ulid'))
   )
 ORDER BY p.created_at ASC, p.ulid ASC
 LIMIT sqlc.arg('limit');

-- name: ListPlacesByCreatedAtDesc :many
SELECT sqlc.embed(p)
  FROM places p
 WHERE p.deleted_at IS NULL
   AND (sqlc.narg('city')::text IS NULL OR p.address_locality ILIKE '%' || sqlc.narg('city') || '%')
   AND (sqlc.narg('query')::text IS NULL OR p.name ILIKE '%' || sqlc.narg('query') || '%' OR p.description ILIKE '%' || sqlc.narg('query') || '%')
   AND (
     sqlc.narg('cursor_timestamp')::timestamptz IS NULL OR
     p.created_at < sqlc.narg('cursor_timestamp')::timestamptz OR
     (p.created_at = sqlc.narg('cursor_timestamp')::timestamptz AND p.ulid > sqlc.narg('cursor_ulid'))
   )
 ORDER BY p.created_at DESC, p.ulid ASC
 LIMIT sqlc.arg('limit');

-- name: ListPlacesByName :many
SELECT sqlc.embed(p)
  FROM places p
 WHERE p.deleted_at IS NULL
   AND (sqlc.narg('city')::text IS NULL OR p.address_locality ILIKE '%' || sqlc.narg('city') || '%')
   AND (sqlc.narg('query')::text IS NULL OR p.name ILIKE '%' || sqlc.narg('query') || '%' OR p.description ILIKE '%' || sqlc.narg('query') || '%')
   AND (
     sqlc.narg('cursor_name')::text IS NULL OR
     p.name > sqlc.narg('cursor_name') OR
     (p.name = sqlc.narg('cursor_name') AND p.ulid > sqlc.narg('cursor_ulid'))
   )
 ORDER BY p.name ASC, p.ulid ASC
 LIMIT sqlc.arg('limit');

-- name: ListPlacesByNameDesc :many
SELECT sqlc.embed(p)
  FROM places p
 WHERE p.deleted_at IS NULL
   AND (sqlc.narg('city')::text IS NULL OR p.address_locality ILIKE '%' || sqlc.narg('city') || '%')
   AND (sqlc.narg('query')::text IS NULL OR p.name ILIKE '%' || sqlc.narg('query') || '%' OR p.description ILIKE '%' || sqlc.narg('query') || '%')
   AND (
     sqlc.narg('cursor_name')::text IS NULL OR
     p.name < sqlc.narg('cursor_name') OR
     (p.name = sqlc.narg('cursor_name') AND p.ulid > sqlc.narg('cursor_ulid'))
   )
 ORDER BY p.name DESC, p.ulid ASC
 LIMIT sqlc.arg('limit');

-- name: GetPlaceByULID :one
SELECT sqlc.embed(p)
  FROM places p
 WHERE p.ulid = $1;

-- name: SoftDeletePlace :exec
UPDATE places
   SET deleted_at = now(),
       deletion_reason = $2,
       updated_at = now()
 WHERE ulid = $1
   AND deleted_at IS NULL;

-- name: CreatePlaceTombstone :exec
INSERT INTO place_tombstones (place_id, place_uri, deleted_at, deletion_reason, superseded_by_uri, payload)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: GetPlaceTombstoneByULID :one
SELECT t.id,
       t.place_id,
       t.place_uri,
       t.deleted_at,
       t.deletion_reason,
       t.superseded_by_uri,
       t.payload
  FROM place_tombstones t
  JOIN places p ON p.id = t.place_id
 WHERE p.ulid = $1
 ORDER BY t.deleted_at DESC
 LIMIT 1;

-- name: UpdatePlace :one
UPDATE places
   SET name = COALESCE(sqlc.narg('name'), name),
       description = COALESCE(sqlc.narg('description'), description),
       street_address = COALESCE(sqlc.narg('street_address'), street_address),
       address_locality = COALESCE(sqlc.narg('address_locality'), address_locality),
       address_region = COALESCE(sqlc.narg('address_region'), address_region),
       postal_code = COALESCE(sqlc.narg('postal_code'), postal_code),
       address_country = COALESCE(sqlc.narg('address_country'), address_country),
       telephone = COALESCE(sqlc.narg('telephone'), telephone),
       email = COALESCE(sqlc.narg('email'), email),
       url = COALESCE(sqlc.narg('url'), url),
       updated_at = now()
 WHERE ulid = $1
   AND deleted_at IS NULL
RETURNING sqlc.embed(places);

-- name: MarkPlaceEnriched :exec
UPDATE places
   SET enriched_at = now()
 WHERE ulid = $1
   AND deleted_at IS NULL;

-- name: CountAllPlaces :one
SELECT COUNT(*) FROM places WHERE deleted_at IS NULL;

-- name: CountPlaces :one
SELECT count(*)
  FROM places p
 WHERE p.deleted_at IS NULL
   AND (sqlc.narg('city')::text IS NULL OR p.address_locality ILIKE '%' || sqlc.narg('city') || '%')
   AND (sqlc.narg('query')::text IS NULL OR p.name ILIKE '%' || sqlc.narg('query') || '%' OR p.description ILIKE '%' || sqlc.narg('query') || '%');

-- name: FindEventPlaceByNameAndLocality :one
-- Retain the exact reconciliation key, following only recorded merge redirects.
-- UNION deduplicates visited rows so corrupt merge cycles terminate.
-- Prefer a live direct match; redirect retired aliases only to a unique live destination.
WITH RECURSIVE resolved_places AS (
    SELECT p.id AS matched_id, p.id, p.ulid, p.merged_into_id, p.deleted_at
      FROM places p
     WHERE p.normalized_name = normalize_name(sqlc.arg('name'))
       AND COALESCE(p.address_locality, '') = sqlc.arg('locality')
       AND COALESCE(p.address_region, '') = sqlc.arg('region')
       AND (p.deleted_at IS NULL OR p.merged_into_id IS NOT NULL)
    UNION
    SELECT r.matched_id, p.id, p.ulid, p.merged_into_id, p.deleted_at
      FROM resolved_places r
      JOIN places p ON p.id = r.merged_into_id
), live_matches AS (
    SELECT id, ulid, bool_or(matched_id = id) AS direct_match
      FROM resolved_places
     WHERE deleted_at IS NULL AND merged_into_id IS NULL
     GROUP BY id, ulid
)
SELECT p.id, p.ulid, p.name, p.address_locality, p.address_region
  FROM live_matches m
  JOIN places p ON p.id = m.id
 WHERE m.direct_match OR (SELECT count(*) FROM live_matches) = 1
 ORDER BY m.direct_match DESC, m.ulid
 LIMIT 1;
