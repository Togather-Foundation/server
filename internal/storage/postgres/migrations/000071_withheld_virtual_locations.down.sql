DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM events WHERE virtual_location_disclosure <> '')
     OR EXISTS (SELECT 1 FROM event_occurrences WHERE virtual_location_withheld) THEN
    RAISE EXCEPTION 'Cannot roll back while registration-gated online access exists';
  END IF;
END
$$;

ALTER TABLE event_occurrences
  DROP CONSTRAINT occurrence_location_required,
  DROP COLUMN virtual_location_withheld,
  ADD CONSTRAINT occurrence_location_required CHECK (
    (NOT venue_withheld AND (venue_id IS NOT NULL OR virtual_url IS NOT NULL))
    OR (venue_withheld AND venue_id IS NULL AND NULLIF(btrim(ticket_url), '') IS NOT NULL
        AND virtual_url IS DISTINCT FROM ticket_url)
  );

ALTER TABLE events
  DROP CONSTRAINT event_location_required,
  DROP COLUMN virtual_location_disclosure,
  ADD CONSTRAINT event_location_required CHECK (
    (public_locality IS NULL AND (primary_venue_id IS NOT NULL OR virtual_url IS NOT NULL))
    OR (primary_venue_id IS NULL
        AND jsonb_typeof(public_locality->'addressLocality') IS NOT DISTINCT FROM 'string'
        AND NULLIF(btrim(public_locality->>'addressLocality'), '') IS NOT NULL
        AND COALESCE(attendance_mode IN (
          'https://schema.org/OfflineEventAttendanceMode',
          'https://schema.org/MixedEventAttendanceMode'
        ), false))
  );
