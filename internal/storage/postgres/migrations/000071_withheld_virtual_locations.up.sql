ALTER TABLE events
  ADD COLUMN virtual_location_disclosure TEXT NOT NULL DEFAULT '',
  DROP CONSTRAINT event_location_required,
  ADD CONSTRAINT event_location_required CHECK (
    (virtual_location_disclosure = '' AND (
      (public_locality IS NULL AND (primary_venue_id IS NOT NULL OR virtual_url IS NOT NULL))
      OR (primary_venue_id IS NULL
          AND jsonb_typeof(public_locality->'addressLocality') IS NOT DISTINCT FROM 'string'
          AND NULLIF(btrim(public_locality->>'addressLocality'), '') IS NOT NULL
          AND COALESCE(attendance_mode IN (
            'https://schema.org/OfflineEventAttendanceMode',
            'https://schema.org/MixedEventAttendanceMode'
          ), false))
    ))
    OR (virtual_location_disclosure = 'registration_required'
        AND attendance_mode IS NOT DISTINCT FROM 'https://schema.org/OnlineEventAttendanceMode'
        AND public_locality IS NULL AND primary_venue_id IS NULL AND virtual_url IS NULL)
  );

ALTER TABLE event_occurrences
  ADD COLUMN virtual_location_withheld BOOLEAN NOT NULL DEFAULT false,
  DROP CONSTRAINT occurrence_location_required,
  ADD CONSTRAINT occurrence_location_required CHECK (
    (NOT virtual_location_withheld AND (
      (NOT venue_withheld AND (venue_id IS NOT NULL OR virtual_url IS NOT NULL))
      OR (venue_withheld AND venue_id IS NULL AND NULLIF(btrim(ticket_url), '') IS NOT NULL
          AND virtual_url IS DISTINCT FROM ticket_url)
    ))
    OR (virtual_location_withheld AND NOT venue_withheld AND venue_id IS NULL
        AND virtual_url IS NULL AND NULLIF(btrim(ticket_url), '') IS NOT NULL)
  );
