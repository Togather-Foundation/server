-- The canonical source UUID owns the upstream ID namespace. Keep the URL
-- mappings separate from the source row so a previous URL remains resolvable.
CREATE TABLE source_feed_urls (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    source_id uuid NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    feed_url text NOT NULL CHECK (feed_url <> ''),
    is_canonical boolean NOT NULL DEFAULT false,
    retired_at timestamptz,
    CHECK (NOT is_canonical OR retired_at IS NULL)
);

CREATE UNIQUE INDEX source_feed_urls_active_url
    ON source_feed_urls (feed_url) WHERE retired_at IS NULL;
CREATE UNIQUE INDEX source_feed_urls_canonical_source
    ON source_feed_urls (source_id) WHERE is_canonical;
CREATE INDEX source_feed_urls_source ON source_feed_urls (source_id);
CREATE INDEX source_feed_urls_retired_url ON source_feed_urls (feed_url)
    WHERE retired_at IS NOT NULL;

-- Retain every different event claiming a key, so conflicting historical
-- claims remain visible to operators and exact lookup can prefer live events.
CREATE TABLE source_feed_event_identities (
    source_id uuid NOT NULL REFERENCES sources(id) ON DELETE RESTRICT,
    source_event_id text NOT NULL,
    synthetic boolean NOT NULL,
    event_id uuid NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    PRIMARY KEY (source_id, source_event_id, synthetic, event_id)
);
CREATE INDEX source_feed_event_identities_event ON source_feed_event_identities (event_id);

CREATE TABLE source_feed_moves (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    source_id uuid NOT NULL REFERENCES sources(id) ON DELETE RESTRICT,
    from_url text NOT NULL,
    to_url text NOT NULL,
    applied_at timestamptz NOT NULL DEFAULT now(),
    continuity_samples integer NOT NULL DEFAULT 0,
    continuity_matches integer NOT NULL DEFAULT 0,
    operator_subject text
);
CREATE INDEX source_feed_moves_source ON source_feed_moves (source_id);

CREATE TABLE source_feed_event_link_repairs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    source_id uuid NOT NULL REFERENCES sources(id) ON DELETE RESTRICT,
    event_id uuid NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    old_url text NOT NULL,
    new_url text NOT NULL,
    old_http_status smallint NOT NULL CHECK (old_http_status IN (404, 410)),
    repaired_at timestamptz NOT NULL DEFAULT now(),
    operator_subject text
);
CREATE INDEX source_feed_event_link_repairs_source ON source_feed_event_link_repairs (source_id);
CREATE INDEX source_feed_event_link_repairs_event ON source_feed_event_link_repairs (event_id);

CREATE FUNCTION normalized_source_feed_url(value text) RETURNS text
    LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
    RETURN rtrim(split_part(split_part(btrim(value), '#', 1), '?', 1), '/');

CREATE INDEX event_sources_normalized_feed
    ON event_sources (normalized_source_feed_url(source_url))
    WHERE source_event_id IS NOT NULL;

INSERT INTO source_feed_urls (source_id, feed_url, is_canonical)
SELECT id, feed_url, true FROM sources WHERE feed_url IS NOT NULL;

INSERT INTO source_feed_event_identities (source_id, source_event_id, synthetic, event_id)
SELECT f.source_id, es.source_event_id, e.synthetic, es.event_id
FROM source_feed_urls f
JOIN event_sources es ON normalized_source_feed_url(es.source_url) = f.feed_url
JOIN events e ON e.id = es.event_id
WHERE es.source_event_id IS NOT NULL AND es.source_event_id <> ''
ON CONFLICT DO NOTHING;

-- Reconciliation may already have archived one of several observations.
INSERT INTO source_feed_event_identities (source_id, source_event_id, synthetic, event_id)
SELECT f.source_id, a.original_attribution->>'source_event_id', e.synthetic, e.id
FROM source_repair_attribution_archive a
JOIN source_feed_urls f ON f.feed_url = normalized_source_feed_url(a.original_attribution->>'source_url')
JOIN events e ON e.id = (a.original_attribution->>'event_id')::uuid
WHERE a.original_attribution->>'source_event_id' <> ''
ON CONFLICT DO NOTHING;

-- Keep a previous binary's canonical registrations visible during rollout.
-- Only the move operation may change a canonical URL, by demoting the old
-- mapping before it updates the source projection.
CREATE FUNCTION sync_canonical_source_feed_url() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.feed_url IS NULL THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.feed_url IS NOT DISTINCT FROM OLD.feed_url THEN
        RETURN NEW;
    END IF;
    IF EXISTS (
        SELECT 1 FROM source_feed_urls WHERE feed_url = NEW.feed_url AND retired_at IS NOT NULL
    ) THEN
        RAISE unique_violation USING MESSAGE = 'feed URL has a retired source owner',
            CONSTRAINT = 'source_feed_urls_active_url';
    END IF;
    INSERT INTO source_feed_urls (source_id, feed_url, is_canonical)
    VALUES (NEW.id, NEW.feed_url, true)
    ON CONFLICT (feed_url) WHERE retired_at IS NULL DO UPDATE SET is_canonical = true
    WHERE source_feed_urls.source_id = NEW.id;
    IF NOT FOUND THEN
        RAISE unique_violation USING MESSAGE = 'feed URL has another active source owner',
            CONSTRAINT = 'source_feed_urls_active_url';
    END IF;
    INSERT INTO source_feed_event_identities (source_id, source_event_id, synthetic, event_id)
    SELECT NEW.id, es.source_event_id, e.synthetic, es.event_id
    FROM event_sources es JOIN events e ON e.id = es.event_id
    WHERE normalized_source_feed_url(es.source_url) = NEW.feed_url
      AND es.source_event_id IS NOT NULL AND es.source_event_id <> ''
    ON CONFLICT DO NOTHING;
    RETURN NEW;
END;
$$;

CREATE TRIGGER sync_canonical_source_feed_url
    AFTER INSERT OR UPDATE OF feed_url ON sources
    FOR EACH ROW EXECUTE FUNCTION sync_canonical_source_feed_url();

-- Identity is learned from the feed URL in the observation, even if historical
-- registration assigned its provenance to a different source row. Preserve the
-- learned key if an attribution is later archived or consolidated.
CREATE FUNCTION record_source_feed_event_identity() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.source_event_id IS NOT NULL AND NEW.source_event_id <> '' THEN
        INSERT INTO source_feed_event_identities (source_id, source_event_id, synthetic, event_id)
        SELECT f.source_id, NEW.source_event_id, e.synthetic, NEW.event_id
        FROM source_feed_urls f CROSS JOIN events e
        WHERE f.feed_url = normalized_source_feed_url(NEW.source_url)
          AND f.retired_at IS NULL AND e.id = NEW.event_id
        ON CONFLICT DO NOTHING;
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER record_source_feed_event_identity
    AFTER INSERT OR UPDATE OF source_url, source_event_id, event_id ON event_sources
    FOR EACH ROW EXECUTE FUNCTION record_source_feed_event_identity();


CREATE FUNCTION reclassify_source_feed_event_identity() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE source_feed_event_identities SET synthetic = NEW.synthetic WHERE event_id = NEW.id;
    RETURN NEW;
END;
$$;

CREATE TRIGGER reclassify_source_feed_event_identity
    AFTER UPDATE OF synthetic ON events
    FOR EACH ROW WHEN (OLD.synthetic IS DISTINCT FROM NEW.synthetic)
    EXECUTE FUNCTION reclassify_source_feed_event_identity();
