DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM events WHERE public_locality IS NOT NULL)
     OR EXISTS (SELECT 1 FROM event_occurrences WHERE venue_withheld) THEN
    RAISE EXCEPTION 'Cannot roll back while registration-gated venues exist';
  END IF;
END
$$;

ALTER TABLE event_occurrences
  DROP CONSTRAINT occurrence_location_required,
  DROP COLUMN venue_withheld,
  ADD CONSTRAINT occurrence_location_required CHECK (
    venue_id IS NOT NULL OR virtual_url IS NOT NULL
  );

ALTER TABLE events
  DROP CONSTRAINT event_location_required,
  DROP COLUMN public_locality,
  ADD CONSTRAINT event_location_required CHECK (
    primary_venue_id IS NOT NULL OR virtual_url IS NOT NULL
  );
