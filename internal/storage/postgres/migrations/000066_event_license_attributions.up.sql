ALTER TABLE scraper_sources
  ADD COLUMN attribution_text TEXT NOT NULL DEFAULT '',
  ADD COLUMN attribution_url TEXT NOT NULL DEFAULT '';

ALTER TABLE sources DROP CONSTRAINT sources_license_type_check;
ALTER TABLE sources ADD CONSTRAINT sources_license_type_check CHECK (
  license_type IN ('CC0', 'CC-BY', 'CC-BY-SA', 'OGL-Toronto', 'proprietary', 'unknown')
);

ALTER TABLE events DROP CONSTRAINT events_license_status_check;
ALTER TABLE events ADD CONSTRAINT events_license_status_check CHECK (
  license_status IN ('cc0', 'cc-by', 'proprietary', 'unknown', 'attribution_required', 'mixed')
);
ALTER TABLE events ADD COLUMN license_attributions JSONB NOT NULL DEFAULT '[]'::jsonb;

CREATE FUNCTION combine_event_license_attributions(existing JSONB, incoming JSONB)
RETURNS JSONB LANGUAGE sql IMMUTABLE AS $$
  SELECT COALESCE(jsonb_agg(DISTINCT entry ORDER BY entry), '[]'::jsonb)
  FROM jsonb_array_elements(COALESCE(existing, '[]'::jsonb) || COALESCE(incoming, '[]'::jsonb)) AS entries(entry)
$$;

CREATE FUNCTION project_event_license() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  licence_count integer;
  licence_url text;
  licence_id text;
BEGIN
  SELECT count(DISTINCT entry->>'license'), min(entry->>'licenseURL'), min(entry->>'license')
    INTO licence_count, licence_url, licence_id
  FROM jsonb_array_elements(NEW.license_attributions) AS entries(entry);

  IF licence_count > 1 THEN
    NEW.license_status := 'mixed';
    NEW.license_url := '';
  ELSIF licence_count = 1 THEN
    NEW.license_url := CASE WHEN licence_id IN ('CC0-1.0', 'CC-BY-4.0', 'OGL-Toronto')
      THEN COALESCE(licence_url, '') ELSE '' END;
    NEW.license_status := CASE licence_id
      WHEN 'CC0-1.0' THEN 'cc0'
      WHEN 'CC-BY-4.0' THEN 'attribution_required'
      WHEN 'OGL-Toronto' THEN 'attribution_required'
      ELSE 'unknown'
    END;
  END IF;
  RETURN NEW;
END
$$;

CREATE TRIGGER project_event_license_before_write
BEFORE INSERT OR UPDATE OF license_attributions ON events
FOR EACH ROW EXECUTE FUNCTION project_event_license();

-- Copy the obligations whenever a merge retires an event. The snapshot travels
-- with the canonical event even while event_sources stays on the tombstone.
CREATE FUNCTION carry_merged_event_license() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.merged_into_id IS NOT NULL AND NEW.merged_into_id <> NEW.id AND
    (NEW.merged_into_id IS DISTINCT FROM OLD.merged_into_id OR
     NEW.license_attributions IS DISTINCT FROM OLD.license_attributions) THEN
    UPDATE events
    SET license_attributions = combine_event_license_attributions(
      CASE WHEN license_attributions = '[]'::jsonb THEN
        jsonb_build_array(jsonb_build_object(
          'license', CASE WHEN license_status = 'cc0' THEN 'CC0-1.0' ELSE 'unknown' END,
          'licenseURL', license_url))
      ELSE license_attributions END,
      CASE WHEN NEW.license_attributions = '[]'::jsonb THEN
        jsonb_build_array(jsonb_build_object(
          'license', CASE WHEN NEW.license_status = 'cc0' THEN 'CC0-1.0' ELSE 'unknown' END,
          'licenseURL', NEW.license_url))
      ELSE NEW.license_attributions END
    ), updated_at = now()
    WHERE id = NEW.merged_into_id;
  END IF;
  RETURN NULL;
END
$$;

-- Correct the known mislabelled catalogue feed only. Existing source
-- provenance identifies events even if the feed is currently unreachable.
UPDATE sources
SET license_type = 'OGL-Toronto', license_url = 'https://open.toronto.ca/open-data-licence/'
WHERE rtrim(feed_url, '/') = 'https://www.toronto.ca/explore-enjoy/festivals-events/festivals-events-calendar'
  AND license_type IN ('CC0', 'unknown');

UPDATE scraper_sources
SET license = 'OGL-Toronto',
    attribution_text = 'Contains information licensed under the Open Government Licence – Toronto.',
    attribution_url = 'https://open.toronto.ca/dataset/festivals-events/',
    updated_at = now()
WHERE name = 'city-of-toronto-events'
  AND rtrim(url, '/') = 'https://www.toronto.ca/explore-enjoy/festivals-events/festivals-events-calendar'
  AND lower(trim(license)) IN ('cc0', 'cc0-1.0', 'https://creativecommons.org/publicdomain/zero/1.0/');

-- The prior ingest path accepted explicit source terms even while recording
-- CC0 on the event. Block redistribution where those historical obligations
-- cannot be reconstructed from the attribution metadata in the source payload.
WITH reported_terms AS (
  SELECT es.event_id, es.source_url,
    lower(rtrim(trim(COALESCE(NULLIF(trim(es.payload->'source'->>'license'), ''), es.payload->>'license', '')), '/')) AS payload_term,
    CASE
      WHEN s.id IS NULL THEN ''
      WHEN s.license_type = 'CC0'
       AND lower(rtrim(trim(s.license_url), '/')) IN ('', 'cc0', 'cc0-1.0',
         'http://creativecommons.org/publicdomain/zero/1.0', 'https://creativecommons.org/publicdomain/zero/1.0')
        THEN ''
      WHEN s.license_type = 'CC-BY'
       AND lower(rtrim(trim(s.license_url), '/')) IN ('cc-by-4.0',
         'http://creativecommons.org/licenses/by/4.0', 'https://creativecommons.org/licenses/by/4.0')
        THEN 'cc-by-4.0'
      WHEN s.license_type = 'OGL-Toronto'
       AND lower(rtrim(trim(s.license_url), '/')) IN ('ogl-toronto', 'https://open.toronto.ca/open-data-licence')
        THEN 'ogl-toronto'
      WHEN s.license_type = 'unknown' THEN lower(rtrim(trim(s.license_url), '/'))
      ELSE 'unknown'
    END AS registry_term,
    COALESCE(NULLIF(trim(es.payload->'source'->>'attributionText'), ''), NULLIF(trim(es.payload->>'attributionText'), '')) AS credit,
    COALESCE(es.payload->'source'->>'attributionURL', es.payload->>'attributionURL') AS credit_url,
    rtrim(es.source_url, '/') = 'https://www.toronto.ca/explore-enjoy/festivals-events/festivals-events-calendar' AS toronto
  FROM event_sources es
  LEFT JOIN sources s ON s.id = es.source_id AND rtrim(es.source_url, '/') = rtrim(s.feed_url, '/')
), source_terms AS (
  SELECT event_id, source_url, credit, credit_url, toronto, payload_term AS term
  FROM reported_terms
  WHERE registry_term IS NULL OR registry_term IN ('', 'cc0', 'cc0-1.0', 'http://creativecommons.org/publicdomain/zero/1.0', 'https://creativecommons.org/publicdomain/zero/1.0')
     OR payload_term NOT IN ('', 'cc0', 'cc0-1.0', 'http://creativecommons.org/publicdomain/zero/1.0', 'https://creativecommons.org/publicdomain/zero/1.0')
  UNION ALL
  SELECT event_id, source_url, credit, credit_url, toronto, registry_term AS term
  FROM reported_terms
  WHERE registry_term NOT IN ('', 'cc0', 'cc0-1.0', 'http://creativecommons.org/publicdomain/zero/1.0', 'https://creativecommons.org/publicdomain/zero/1.0')
), contributions AS (
  SELECT event_id,
    jsonb_agg(DISTINCT CASE
      WHEN toronto THEN jsonb_build_object(
        'license', 'OGL-Toronto',
        'licenseURL', 'https://open.toronto.ca/open-data-licence/',
        'attributionText', 'Contains information licensed under the Open Government Licence – Toronto.',
        'attributionURL', 'https://open.toronto.ca/dataset/festivals-events/',
        'sourceURL', source_url)
      WHEN term IN ('', 'cc0', 'cc0-1.0', 'http://creativecommons.org/publicdomain/zero/1.0', 'https://creativecommons.org/publicdomain/zero/1.0')
      THEN jsonb_build_object('license', 'CC0-1.0', 'licenseURL', 'https://creativecommons.org/publicdomain/zero/1.0/', 'sourceURL', source_url)
      WHEN term IN ('cc-by-4.0', 'http://creativecommons.org/licenses/by/4.0', 'https://creativecommons.org/licenses/by/4.0')
        AND credit IS NOT NULL
      THEN jsonb_strip_nulls(jsonb_build_object(
        'license', 'CC-BY-4.0', 'licenseURL', 'https://creativecommons.org/licenses/by/4.0/',
        'attributionText', credit,
        'attributionURL', CASE WHEN credit_url ~* '^https?://[^@/?#]+([/?#]|$)' THEN credit_url END,
        'sourceURL', source_url))
      ELSE jsonb_build_object('license', 'unknown', 'licenseURL', '', 'sourceURL', source_url)
    END) AS entries
  FROM source_terms
  GROUP BY event_id
  HAVING bool_or(toronto OR term NOT IN ('', 'cc0', 'cc0-1.0', 'http://creativecommons.org/publicdomain/zero/1.0', 'https://creativecommons.org/publicdomain/zero/1.0'))
)
UPDATE events e SET license_attributions = combine_event_license_attributions(e.license_attributions, c.entries),
                    updated_at = now()
FROM contributions c
WHERE e.id = c.event_id;

-- Carry historical obligations through existing merge chains before enabling
-- the per-row trigger. This avoids writing a canonical row more than once in
-- the same statement when its tombstone also needs a correction.
WITH RECURSIVE attribution_chain AS (
  SELECT e.merged_into_id AS target_id, e.license_attributions AS entries, ARRAY[e.id] AS visited
  FROM events e
  WHERE e.merged_into_id IS NOT NULL AND e.license_attributions <> '[]'::jsonb
  UNION ALL
  SELECT e.merged_into_id, ac.entries, ac.visited || e.id
  FROM attribution_chain ac
  JOIN events e ON e.id = ac.target_id
  WHERE e.merged_into_id IS NOT NULL AND e.id <> ALL(ac.visited)
), inherited AS (
  SELECT target_id, jsonb_agg(DISTINCT entry ORDER BY entry) AS entries
  FROM attribution_chain CROSS JOIN LATERAL jsonb_array_elements(entries) AS attribution(entry)
  GROUP BY target_id
)
UPDATE events e SET license_attributions = combine_event_license_attributions(
                      CASE WHEN e.license_attributions = '[]'::jsonb THEN
                        jsonb_build_array(jsonb_build_object(
                          'license', CASE WHEN e.license_status = 'cc0' THEN 'CC0-1.0' ELSE 'unknown' END,
                          'licenseURL', CASE WHEN e.license_status = 'cc0' THEN 'https://creativecommons.org/publicdomain/zero/1.0/' ELSE '' END))
                      ELSE e.license_attributions END,
                      inherited.entries),
                    updated_at = now()
FROM inherited
WHERE e.id = inherited.target_id;

CREATE TRIGGER carry_merged_event_license_after_write
AFTER UPDATE OF merged_into_id, license_attributions ON events
FOR EACH ROW EXECUTE FUNCTION carry_merged_event_license();
