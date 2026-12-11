-- The older schema and server cannot enforce attribution obligations.
DO $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM events e
    WHERE e.license_status IN ('attribution_required', 'mixed')
       OR EXISTS (
         SELECT 1 FROM jsonb_array_elements(e.license_attributions) AS entries(entry)
         WHERE entry->>'license' IS DISTINCT FROM 'CC0-1.0'
            OR entry ? 'attributionText' OR entry ? 'attributionURL'
       )
  ) OR EXISTS (
    SELECT 1 FROM scraper_sources
    WHERE lower(trim(license)) NOT IN ('', 'cc0', 'cc0-1.0', 'https://creativecommons.org/publicdomain/zero/1.0/')
       OR attribution_text <> '' OR attribution_url <> ''
  ) OR EXISTS (SELECT 1 FROM sources WHERE license_type = 'OGL-Toronto') THEN
    RAISE EXCEPTION 'Cannot roll back event licensing while attribution obligations are present';
  END IF;
END
$$;
DROP TRIGGER carry_merged_event_license_after_write ON events;
DROP TRIGGER project_event_license_before_write ON events;
DROP FUNCTION carry_merged_event_license();
DROP FUNCTION project_event_license();
DROP FUNCTION combine_event_license_attributions(JSONB, JSONB);

ALTER TABLE events DROP COLUMN license_attributions;
ALTER TABLE events DROP CONSTRAINT events_license_status_check;
ALTER TABLE events ADD CONSTRAINT events_license_status_check CHECK (
  license_status IN ('cc0', 'cc-by', 'proprietary', 'unknown')
);

ALTER TABLE sources DROP CONSTRAINT sources_license_type_check;
ALTER TABLE sources ADD CONSTRAINT sources_license_type_check CHECK (
  license_type IN ('CC0', 'CC-BY', 'CC-BY-SA', 'proprietary', 'unknown')
);

ALTER TABLE scraper_sources DROP COLUMN attribution_text, DROP COLUMN attribution_url;
