-- Old binaries cannot resolve retained aliases after the first move.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM source_feed_moves)
       OR EXISTS (SELECT 1 FROM source_feed_urls WHERE NOT is_canonical) THEN
        RAISE EXCEPTION 'source feed moves exist; restore a pre-move backup or retain mapping-aware schema and writers';
    END IF;
END;
$$;

DROP TRIGGER reclassify_source_feed_event_identity ON events;
DROP FUNCTION reclassify_source_feed_event_identity();
DROP TRIGGER record_source_feed_event_identity ON event_sources;
DROP FUNCTION record_source_feed_event_identity();
DROP TRIGGER sync_canonical_source_feed_url ON sources;
DROP FUNCTION sync_canonical_source_feed_url();
DROP INDEX event_sources_normalized_feed;
DROP FUNCTION normalized_source_feed_url(text);
DROP TABLE source_feed_event_link_repairs;
DROP TABLE source_feed_moves;
DROP TABLE source_feed_event_identities;
DROP TABLE source_feed_urls;
