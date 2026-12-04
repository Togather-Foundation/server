-- name: ListReviewSources :many
WITH window_events AS (
    SELECT e.id, max(o.local_date) AS latest_event_date
      FROM event_occurrences o
      JOIN events e ON e.id = o.event_id
     WHERE e.lifecycle_state = 'published'
       AND e.deleted_at IS NULL
       AND o.local_date BETWEEN sqlc.arg('window_start')::date AND sqlc.arg('window_end')::date
     GROUP BY e.id
), activity AS (
    SELECT es.source_id,
           count(DISTINCT es.event_id) AS published_event_count,
           max(we.latest_event_date) AS latest_event_date
      FROM window_events we
      JOIN event_sources es ON es.event_id = we.id
     GROUP BY es.source_id
)
SELECT s.id::text AS id, s.name,
       coalesce(s.feed_url, s.base_url, '')::text AS feed_url,
       coalesce(a.published_event_count, 0)::bigint AS published_event_count,
       coalesce(to_char(a.latest_event_date, 'YYYY-MM-DD'), '')::text AS latest_event_date
  FROM sources s
  LEFT JOIN activity a ON a.source_id = s.id
 WHERE sqlc.arg('include_empty')::boolean OR a.source_id IS NOT NULL
 ORDER BY s.name, s.id
 LIMIT sqlc.arg('page_limit') OFFSET sqlc.arg('page_offset');
