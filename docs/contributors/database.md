<!-- AGENT:NAV
purpose:~event;events;name;sql;err;queries;create;time
lines:1286
nav[20]{s,n,name,about}:
27,1260,#Database Guide,~event;events;name;sql;err
39,16,##Table of Contents,~database;core;design;discovery;events
55,40,##Database Overview,~create;exists;extension;json;layer
95,48,##Schema Design Principles,~event;events;license;schema;uri
143,142,##Core Tables,~event;events;public;published;venue>Persons Table;Event Performers Table;Organizations Table;Places Table;Event Occurrences Table;Events Table
285,142,##Working with Events,~event;name;events;input;time>Handling Recurring Events;Querying Events
287,72,###Creating Events with SQLc,~input;event;err;name;nil
427,128,##Provenance and Trust,~source;value;field;name;feed>Sources Registry;Conflict Resolution;Field-Level Provenance
555,153,##Federation and Sync,~event;changes;changed;create;fields
557,16,###Federation Nodes Registry,~nodes;sync;text;federation;last
573,80,###Event Changes Outbox,~event;changed;create;changes;fields
653,55,###Sync Protocol Implementation,~changes;cursor;ctx;err;number
708,94,##Search and Discovery,~event;name;events;text;vector>Fuzzy Matching;Full-Text Search;Vector Search
802,109,##Migrations Workflow,~sql;migrations;series;event;migrate>Migration Tool;Migration Files;Migration Best Practices;Running Migrations;Creating Migrations
911,105,##Query Patterns,~err;event;ctx;queries;events>Transaction Patterns
913,54,###Common Queries with SQLc,~event;events;time;start;name
1016,84,##Performance Optimization,~index;events;lifecycle;queries;time>Prepared Statements;Connection Pooling;Query Performance Checks;Indexing Strategy
1100,144,##Testing with Database,~test;err;name;database;func>Test Fixtures;Table-Driven Tests
1102,69,###Integration Tests with Testcontainers,~test;postgres;err;cleanup;container
1244,43,##Best Practices Summary,~schema;index;indexes;test;always
-->

# Database Guide

**Version:** 0.1.0  
**Date:** 2026-01-27  
**Status:** Living Document

This document provides practical guidance for working with the Togather SEL database. It covers schema design, migrations workflow, query patterns, and database best practices for contributors.

For architectural context, see [architecture.md](architecture.md). For the complete DDL, see [../../docs/togather_schema_design.md](../../docs/togather_schema_design.md).

---

## Table of Contents

1. [Database Overview](#database-overview)
2. [Schema Design Principles](#schema-design-principles)
3. [Core Tables](#core-tables)
4. [Working with Events](#working-with-events)
5. [Provenance and Trust](#provenance-and-trust)
6. [Federation and Sync](#federation-and-sync)
7. [Search and Discovery](#search-and-discovery)
8. [Migrations Workflow](#migrations-workflow)
9. [Query Patterns](#query-patterns)
10. [Performance Optimization](#performance-optimization)
11. [Testing with Database](#testing-with-database)

---

## Database Overview

### Technology Stack

- **PostgreSQL**: 16+ (for latest JSON and vector features)
- **SQLc**: Type-safe Go code generation from SQL
- **golang-migrate**: Migration management
- **River**: Transactional job queue (built on Postgres)

### Required Extensions

The database uses several Postgres extensions for advanced functionality:

```sql
CREATE EXTENSION IF NOT EXISTS "uuid-ossp";     -- UUID generation
CREATE EXTENSION IF NOT EXISTS "pgcrypto";      -- Cryptographic functions
CREATE EXTENSION IF NOT EXISTS "pg_trgm";       -- Trigram similarity (fuzzy search)
CREATE EXTENSION IF NOT EXISTS "btree_gin";     -- Composite indexes
CREATE EXTENSION IF NOT EXISTS "btree_gist";    -- Composite indexes
CREATE EXTENSION IF NOT EXISTS "vector";        -- pgvector for embeddings
CREATE EXTENSION IF NOT EXISTS "postgis";       -- Geospatial support
```

**Installation**: These are installed automatically via migrations. For local dev, ensure your Postgres installation supports these extensions (standard in Postgres 16+).

### Three-Layer Architecture

The database implements a hybrid architecture:

1. **Document Truth Layer**: JSONB columns preserve original payloads with full provenance
2. **Relational Core Layer**: Normalized tables enable fast queries, filtering, and joins
3. **Semantic Export Layer**: JSON-LD generated on-demand (not stored)

**Why this approach?**
- JSONB preserves source data exactly as received (no information loss)
- Relational structure enables efficient queries without full JSON scans
- On-demand JSON-LD generation ensures correct schema.org output

---

## Schema Design Principles

### 1. Schema.org Aligned

All entities map directly to schema.org types with explicit field mappings. Example:

```go
// events.name → schema:name
// events.description → schema:description
// events.event_status → schema:eventStatus
```

This alignment ensures semantic correctness and enables knowledge graph integration.

### 2. Federated by Design

Every event tracks its origin:
- `origin_node_id`: Which SEL node created this event
- `federation_uri`: Original URI from peer node
- **Rule**: NEVER re-mint URIs for federated events (preserve origin URIs)

### 3. Provenance as First-Class

Every data modification is tracked:
- **Sources Registry**: Trust levels (1-10), license info, contact details
- **Field Provenance**: Which source provided each field value
- **Event History**: Bitemporal tracking for audit and rollback

### 4. Temporal Correctness

Events split into two tables:
- `events`: Identity and metadata (stable across reschedules)
- `event_occurrences`: Temporal instances (handles recurring events, reschedules)

**Why?** Postponing an event shouldn't change its URI. The event identity persists; only the occurrence changes.

### 5. License Clarity

Every event tracks its license:
- `license_url`: Canonical license URI for a uniform license (default: CC0)
- `license_status`: `cc0`, `attribution_required`, or `mixed`. Historical classifications `cc-by`, `proprietary`, and `unknown` can also exist.
- `license_attributions`: JSONB snapshot of contributor terms, credit and links. Merging an event adds its obligations to the canonical event.
- `takedown_requested`: Boolean flag for DMCA/takedown requests

Federation v1 filters to CC0 events. Public listings and the Events API carry contributor terms for supported attribution licenses.

---

## Core Tables

### Events Table

**Purpose**: Canonical identity and metadata for cultural events

**Key Fields**:
- `id` (UUID): Internal primary key
- `ulid` (TEXT): Time-sortable unique identifier (used in URIs)
- `name`, `description`: Core schema.org properties
- `lifecycle_state`: draft, published, pending_review, postponed, rescheduled, sold_out, cancelled, completed, deleted
- `event_status`: Schema.org status URIs (EventScheduled, EventCancelled, etc.)
- `first_published_at` (TIMESTAMPTZ): First time the event entered a public lifecycle state; `NULL` means it was never public. Maintained by the `trg_events_first_published_at` BEFORE INSERT/UPDATE trigger, never cleared on unpublish. Gates public tombstones (410 vs 404) and change-feed delete rows. Not the same as `published_at`, which federation sync writes from a federated occurrence `startDate`.
- `organizer_id`, `primary_venue_id`: Relationships to normalized entities
- `dedup_hash`: Generated column for duplicate detection

**Lifecycle States**:

```
draft → pending_review (validation warnings) → published → completed
                                                   ↓
                                            postponed → rescheduled
                                                   ↓
                                                cancelled
                                                   ↓
                                            deleted (merged/spam)
```

**Public visibility**: only `published`, `postponed`, `rescheduled`, `sold_out`,
`cancelled` and `completed` are served on anonymous surfaces. `draft`,
`pending_review` and `deleted` are system-only (see `docs/glossary.md` and
`internal/domain/events/visibility.go`). `internal/storage/postgres/visibility_drift_test.go`
fails CI if this allowlist and the database CHECK constraint diverge.

**Ever-public signal**: `events.first_published_at` is set by
`trg_events_first_published_at` (BEFORE INSERT OR UPDATE) whenever an event enters
a public state — on insert it copies `created_at`, on a transition it uses `now()`
and it is never cleared on unpublish. Leaving a public state with a NULL value
(legacy rows) seeds it from `OLD.created_at`. Migration `000055` backfills it once
from `MIN(changed_at)` over `event_changes` rows whose snapshot `lifecycle_state`
is public, with the change-log trigger disabled so the backfill does not emit
synthetic `update` rows. Public tombstones and change-feed delete rows require
`first_published_at IS NOT NULL`. Rows already deleted before the backfill with no
recorded public history keep `first_published_at` NULL and stay 404. A legacy row
still in a public state is stamped from `created_at` when it next leaves a public
state, so a legacy published-then-deleted event returns 410.

**Critical Constraint**: Event must have EITHER `primary_venue_id` OR `virtual_url` (not both null).

### Event Occurrences Table

**Purpose**: Temporal instances of events (handles reschedules and recurring events)

**Key Fields**:
- `event_id`: Foreign key to events table
- `start_time` (TIMESTAMPTZ): UTC timestamp
- `timezone` (TEXT): IANA timezone identifier (e.g., "America/Toronto")
- `local_start_date` (DATE): Computed field for calendar queries
- `local_start_time` (TIME): Computed field for "events at 7 PM" queries
- `venue_id`: Per-occurrence venue (can override event's primary_venue_id)
- `occurrence_status`: Per-occurrence status (scheduled, cancelled, sold_out)

**Why Split Tables?**

1. **Reschedules**: Update occurrence, keep event identity stable
2. **Recurring Events**: One event, many occurrences
3. **Venue Changes**: Touring events can have different venues per occurrence
4. **URI Stability**: Event URI doesn't change when dates shift

**Example: Concert Postponement**

```sql
-- Original event (identity preserved)
INSERT INTO events (ulid, name, lifecycle_state)
VALUES ('01HYX...', 'Jazz Night', 'published');

-- Original occurrence
INSERT INTO event_occurrences (event_id, start_time)
VALUES ('...', '2025-08-15 19:00:00-04');

-- Postponed: Update occurrence, event identity unchanged
UPDATE event_occurrences SET start_time = '2025-09-01 19:00:00-04';
UPDATE events SET lifecycle_state = 'rescheduled';
```

### Places Table

**Purpose**: Venues and locations (physical and virtual)

**Key Fields**:
- `name`: Venue name
- `address_*`: Structured address (street, city, region, postal_code, country)
- `latitude`, `longitude`: Geocoding (PostGIS support)
- `place_type`: Enum (venue, outdoor_space, virtual, other)

**PostGIS Integration**:

```sql
-- Spatial column for advanced queries
ALTER TABLE places ADD COLUMN location GEOGRAPHY(POINT, 4326);
UPDATE places SET location = ST_SetSRID(ST_MakePoint(longitude, latitude), 4326);

-- Query: Events within 5km of point
SELECT e.* FROM events e
JOIN event_occurrences eo ON e.id = eo.event_id
JOIN places p ON eo.venue_id = p.id
WHERE ST_DWithin(p.location, ST_SetSRID(ST_MakePoint(-79.3832, 43.6532), 4326), 5000);
```

### Organizations Table

**Purpose**: Event organizers, promoters, venues-as-organizations

**Key Fields**:
- `name`, `alternate_names`: Official name and known aliases
- `organization_type`: Enum (venue, promoter, arts_org, community_group, etc.)
- `founding_date`, `dissolution_date`: Lifecycle tracking
- `address_*`: Structured address

**Entity Identifiers**: Organizations link to external knowledge graphs via `entity_identifiers` table (Artsdata, Wikidata, ISNI).

### Persons Table

**Purpose**: Performers, artists, speakers

**Key Fields**:
- `name`, `alternate_names`
- `birth_date`, `death_date`
- `biography`: Short bio
- Links to external IDs (MusicBrainz, ISNI, Wikidata)

### Event Performers Table

**Purpose**: Many-to-many relationship between events and performers

**Key Fields**:
- `event_id`, `person_id`
- `role`: Enum (headliner, opening_act, speaker, host, etc.)
- `performance_order`: Integer for billing order

---

## Working with Events

### Creating Events with SQLc

**Step 1: Define Query in `queries/events.sql`**

```sql
-- name: CreateEvent :one
INSERT INTO events (
  ulid, name, description, lifecycle_state,
  organizer_id, primary_venue_id, license_url, license_status
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: CreateEventOccurrence :one
INSERT INTO event_occurrences (
  event_id, start_time, end_time, timezone,
  local_start_date, local_start_time, venue_id
)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;
```

**Step 2: Generate Go Code**

```bash
make sqlc
```

Never hand-edit the generated files (`*.sql.go`, `querier.go`, `models.go`).
`make sqlc-check` regenerates them and fails if the committed output differs
from the `.sql` sources; both `make ci` and `make ci-fast` run that check.

**Step 3: Use Generated Code**

```go
func (r *EventRepository) CreateEvent(ctx context.Context, input CreateEventInput) (*Event, error) {
    // Generate ULID
    eventULID := ulid.Make().String()
    
    // Create event (identity)
    event, err := r.queries.CreateEvent(ctx, CreateEventParams{
        Ulid:           eventULID,
        Name:           input.Name,
        Description:    input.Description,
        LifecycleState: "draft",
        OrganizerID:    input.OrganizerID,
        PrimaryVenueID: input.VenueID,
        LicenseUrl:     "https://creativecommons.org/publicdomain/zero/1.0/",
        LicenseStatus:  "cc0",
    })
    if err != nil {
        return nil, fmt.Errorf("create event: %w", err)
    }
    
    // Create occurrence (temporal instance)
    occurrence, err := r.queries.CreateEventOccurrence(ctx, CreateEventOccurrenceParams{
        EventID:        event.ID,
        StartTime:      input.StartTime,
        EndTime:        input.EndTime,
        Timezone:       input.Timezone,
        LocalStartDate: input.StartTime.In(tz).Format("2006-01-02"),
        LocalStartTime: input.StartTime.In(tz).Format("15:04:05"),
        VenueID:        input.VenueID,
    })
    if err != nil {
        return nil, fmt.Errorf("create occurrence: %w", err)
    }
    
    return event, nil
}
```

### Querying Events

**Query: Upcoming Events in City**

```sql
-- name: ListUpcomingEventsByCity :many
SELECT 
    e.id, e.ulid, e.name, e.description,
    eo.start_time, eo.end_time,
    p.name AS venue_name, p.city
FROM events e
JOIN event_occurrences eo ON e.id = eo.event_id
JOIN places p ON eo.venue_id = p.id
WHERE p.city = $1
  AND eo.start_time > NOW()
  AND e.lifecycle_state = 'published'
ORDER BY eo.start_time ASC
LIMIT $2;
```

**Query: Events by Date Range with Pagination**

```sql
-- name: ListEventsByDateRange :many
SELECT 
    e.id, e.ulid, e.name,
    eo.start_time, eo.sequence_number
FROM events e
JOIN event_occurrences eo ON e.id = eo.event_id
WHERE eo.start_time BETWEEN $1 AND $2
  AND eo.sequence_number > $3  -- cursor-based pagination
  AND e.lifecycle_state = 'published'
ORDER BY eo.sequence_number ASC
LIMIT $4;
```

### Handling Recurring Events

**Create Event Series**

```sql
INSERT INTO event_series (
    name, recurrence_rule, default_start_time,
    default_venue_id, organizer_id
)
VALUES (
    'Weekly Jazz Jam',
    'FREQ=WEEKLY;BYDAY=FR', -- RFC 5545 recurrence rule
    '19:00:00',
    '...venue_id...',
    '...organizer_id...'
);
```

**Expand Occurrences**

```go
// Background job to expand recurring events
func (j *OccurrenceExpansionJob) Work(ctx context.Context, args OccurrenceExpansionArgs) error {
    series, err := j.queries.GetEventSeries(ctx, args.SeriesID)
    // Parse recurrence rule using RFC 5545 library
    // Generate occurrence instances for next 6 months
    // Insert into event_occurrences table
}
```

---

## Provenance and Trust

### Sources Registry

Every data source is registered with:
- `name`: Human-readable name (e.g., "Massey Hall Official API")
- `trust_level`: Integer 1-10 (10 = official, 5 = community, 1 = unverified)
- `license`: License for data from this source (cc0, cc-by, proprietary)
- `contact_email`: Maintainer contact

**Source identity rules (per-feed provenance)**

A registered feed has a durable source UUID. `source_feed_urls` maps each
active normalized feed URL to its owner and marks one URL as canonical. A
move retains the old URL as an alias. `sources.feed_url` and `base_url`
store the canonical URL. Feed URLs drop queries, fragments, and trailing
slashes, preserving host spelling and paths. URL-less sources retain the
partial unique name index.

Ingest and scraper config sync use the same resolver. Advisory locks serialize
registration and moves. The resolver can adopt an unambiguous legacy row with
the full feed URL and preserve its trust and license.

The identity index keys publisher event IDs and synthetic classification by
canonical source UUID. Legacy URL-based matching remains available where the
registry has no unambiguous match. Event source attributions retain their
observed feed URLs and payloads. See
[per-feed provenance and source identity](../integration/scraper.md#per-feed-provenance-and-source-identity)
for reconciliation and pruning. Warning suppression belongs to `scraper_sources`.


**Creating a Source**

```sql
INSERT INTO sources (name, trust_level, license, source_type)
VALUES ('Massey Hall API', 9, 'cc-by', 'api');
```

### Field-Level Provenance

Track which source provided each field value:

```sql
CREATE TABLE field_provenance (
  id UUID PRIMARY KEY,
  event_id UUID NOT NULL REFERENCES events(id),
  field_name TEXT NOT NULL,  -- 'name', 'description', 'startDate', etc.
  value JSONB NOT NULL,      -- Field value at time of observation
  source_id UUID NOT NULL REFERENCES sources(id),
  confidence DECIMAL(3,2) CHECK (confidence BETWEEN 0 AND 1),
  observed_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

**Recording Provenance**

```go
func (r *EventRepository) UpdateFieldWithProvenance(
    ctx context.Context,
    eventID uuid.UUID,
    fieldName string,
    value interface{},
    sourceID uuid.UUID,
    confidence float64,
) error {
    tx, err := r.db.Begin(ctx)
    defer tx.Rollback()
    
    // Update event field
    err = r.queries.UpdateEventField(ctx, tx, UpdateEventFieldParams{
        ID:        eventID,
        FieldName: fieldName,
        Value:     value,
    })
    
    // Record provenance
    err = r.queries.CreateFieldProvenance(ctx, tx, FieldProvenanceParams{
        EventID:    eventID,
        FieldName:  fieldName,
        Value:      jsonb(value),
        SourceID:   sourceID,
        Confidence: confidence,
        ObservedAt: time.Now(),
    })
    
    return tx.Commit()
}
```

### Conflict Resolution

**View: Field Conflicts**

```sql
CREATE VIEW field_conflicts AS
SELECT 
    event_id,
    field_name,
    COUNT(DISTINCT value) AS value_count,
    jsonb_agg(
        jsonb_build_object(
            'value', value,
            'source', s.name,
            'trust', s.trust_level,
            'confidence', fp.confidence,
            'observed_at', fp.observed_at
        ) ORDER BY s.trust_level DESC, fp.confidence DESC, fp.observed_at DESC
    ) AS candidates
FROM field_provenance fp
JOIN sources s ON fp.source_id = s.id
GROUP BY event_id, field_name
HAVING COUNT(DISTINCT value) > 1;
```

**Query: Get Best Value for Field**

```sql
-- name: GetBestFieldValue :one
SELECT value, s.name AS source_name
FROM field_provenance fp
JOIN sources s ON fp.source_id = s.id
WHERE fp.event_id = $1 AND fp.field_name = $2
ORDER BY s.trust_level DESC, fp.confidence DESC, fp.observed_at DESC
LIMIT 1;
```

---

## Federation and Sync

### Federation Nodes Registry

Track peer SEL nodes:

```sql
CREATE TABLE federation_nodes (
  id UUID PRIMARY KEY,
  node_domain TEXT NOT NULL UNIQUE,  -- e.g., "toronto.togather.foundation"
  display_name TEXT NOT NULL,
  trust_level INTEGER CHECK (trust_level BETWEEN 1 AND 10),
  sync_enabled BOOLEAN DEFAULT true,
  last_sync_cursor TEXT,
  last_sync_at TIMESTAMPTZ
);
```

### Event Changes Outbox

Capture all event modifications for change feed:

```sql
CREATE TABLE event_changes (
  id BIGSERIAL PRIMARY KEY,
  sequence_number BIGINT NOT NULL UNIQUE,  -- Monotonic per-node
  event_id UUID NOT NULL REFERENCES events(id),
  action TEXT NOT NULL CHECK (action IN ('create', 'update', 'delete')),
  changed_fields TEXT[],  -- Array of JSON paths for updates
  snapshot JSONB,  -- Full event state after change
  changed_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_event_changes_seq ON event_changes (sequence_number);
CREATE INDEX idx_event_changes_time ON event_changes (changed_at);
```

**Trigger: Capture Changes** (migration `000013`)

```sql
-- Separate functions for INSERT and UPDATE.
CREATE OR REPLACE FUNCTION create_event_change_on_insert()
RETURNS TRIGGER AS $$
BEGIN
  INSERT INTO event_changes (event_id, action, changed_fields, snapshot, changed_at)
  VALUES (NEW.id, 'create', '{}'::jsonb, row_to_json(NEW)::jsonb, NEW.created_at);
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION create_event_change_on_update()
RETURNS TRIGGER AS $$
DECLARE
  changed_fields_json jsonb := '[]'::jsonb;
BEGIN
  IF OLD.name IS DISTINCT FROM NEW.name THEN
    changed_fields_json := changed_fields_json || '["name"]'::jsonb;
  END IF;
  IF OLD.description IS DISTINCT FROM NEW.description THEN
    changed_fields_json := changed_fields_json || '["description"]'::jsonb;
  END IF;
  IF OLD.lifecycle_state IS DISTINCT FROM NEW.lifecycle_state THEN
    changed_fields_json := changed_fields_json || '["lifecycle_state"]'::jsonb;
  END IF;
  IF OLD.event_status IS DISTINCT FROM NEW.event_status THEN
    changed_fields_json := changed_fields_json || '["event_status"]'::jsonb;
  END IF;

  INSERT INTO event_changes (event_id, action, changed_fields, snapshot, changed_at)
  VALUES (NEW.id, 'update', changed_fields_json, row_to_json(NEW)::jsonb, NEW.updated_at);
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_event_changes_insert
AFTER INSERT ON events
FOR EACH ROW EXECUTE FUNCTION create_event_change_on_insert();

CREATE TRIGGER trg_event_changes_update
AFTER UPDATE ON events
FOR EACH ROW
WHEN (OLD.* IS DISTINCT FROM NEW.*)
EXECUTE FUNCTION create_event_change_on_update();
```

Delete rows are written by a separate trigger on `event_tombstones`
(`trg_event_tombstone_to_changes` → `create_event_change_on_tombstone()`,
migration `000011`) with `action = 'delete'` and `changed_at = deleted_at`.

**Backfill source for `events.first_published_at`**: migration `000055` reads this
table once to seed the ever-public signal, taking `MIN(changed_at)` per event over
`snapshot->>'lifecycle_state'` values in `events.PublicStates`. Because the
`events` AFTER UPDATE change-log trigger fires on any column change (including a
BEFORE trigger's assignment), the migration wraps the backfill in
`ALTER TABLE events DISABLE TRIGGER trg_event_changes_update` /
`ENABLE TRIGGER` so it does not inject a synthetic `update` row per event into the
public feed. Rows with no public snapshot stay `NULL` and fail closed.

### Sync Protocol Implementation

**Query: Get Changes Since Cursor**

```sql
-- name: GetChangesSinceCursor :many
SELECT 
    sequence_number,
    event_id,
    action,
    changed_fields,
    snapshot,
    changed_at
FROM event_changes
WHERE sequence_number > $1
ORDER BY sequence_number ASC
LIMIT $2;
```

**Go Implementation**

```go
func (s *FederationService) SyncFromPeer(ctx context.Context, peerID uuid.UUID) error {
    peer, err := s.queries.GetFederationNode(ctx, peerID)
    cursor := peer.LastSyncCursor
    
    for {
        // Fetch batch of changes
        changes, err := s.fetchChangesFromPeer(ctx, peer.NodeDomain, cursor, 100)
        if len(changes) == 0 {
            break
        }
        
        // Apply changes in transaction
        tx, _ := s.db.Begin(ctx)
        for _, change := range changes {
            err = s.applyChange(ctx, tx, change)
            if err != nil {
                tx.Rollback()
                return err
            }
        }
        
        // Update cursor
        cursor = changes[len(changes)-1].Cursor
        err = s.queries.UpdateFederationNodeCursor(ctx, tx, peerID, cursor)
        tx.Commit()
    }
    
    return nil
}
```

---

## Search and Discovery

### Full-Text Search

**GIN Index on Text Fields**

```sql
CREATE INDEX idx_events_search_vector ON events USING GIN (
  to_tsvector('english', 
    COALESCE(name, '') || ' ' || 
    COALESCE(description, '')
  )
);
```

**Event Text Search Predicate**

The event list uses the indexed expression with a bound query string. Keep
the expression aligned with the index definition when changing the predicate.

```sql
to_tsvector('english', COALESCE(e.name, '') || ' ' || COALESCE(e.description, ''))
    @@ plainto_tsquery('english', $1::text)
```

`plainto_tsquery` requires each searchable term and uses English stemming.
The event list orders by the earliest matching occurrence. The text search
runs with a transaction-local PostgreSQL statement timeout.

### Fuzzy Matching (pg_trgm)

**Similarity Index**

```sql
CREATE INDEX idx_events_name_trgm ON events USING GIN (name gin_trgm_ops);
```

**Query: Find Similar Event Names**

```sql
-- name: FindSimilarEvents :many
SELECT id, name, similarity(name, $1) AS sim
FROM events
WHERE similarity(name, $1) > 0.3
ORDER BY sim DESC
LIMIT 10;
```

### Vector Search (pgvector)

**Embeddings Table**

```sql
CREATE TABLE event_embeddings (
  event_id UUID PRIMARY KEY REFERENCES events(id) ON DELETE CASCADE,
  embedding vector(384),  -- 384-dimensional vector (adjust based on model)
  model_version TEXT NOT NULL,
  source_text TEXT NOT NULL,  -- Preserve for reindexing
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_event_embeddings_vector ON event_embeddings
USING ivfflat (embedding vector_cosine_ops)
WITH (lists = 100);
```

**Query: Semantic Search**

```sql
-- name: SemanticSearch :many
SELECT 
    e.id, e.ulid, e.name,
    ee.embedding <=> $1::vector AS distance
FROM events e
JOIN event_embeddings ee ON e.id = ee.event_id
WHERE e.lifecycle_state = 'published'
ORDER BY ee.embedding <=> $1::vector
LIMIT $2;
```

**Go Implementation**

```go
func (r *EventRepository) SemanticSearch(ctx context.Context, queryEmbedding []float32, limit int) ([]*Event, error) {
    // Convert float32 slice to pgvector format
    vectorStr := fmt.Sprintf("[%s]", strings.Join(floatsToStrings(queryEmbedding), ","))
    
    events, err := r.queries.SemanticSearch(ctx, vectorStr, limit)
    return events, err
}
```

---

## Migrations Workflow

### Migration Tool

SEL uses **golang-migrate** for database migrations.

**Installation**:
```bash
go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest
```

### Migration Files

Migrations live in `internal/storage/postgres/migrations/` with numbered pairs:

```
001_initial_schema.up.sql
001_initial_schema.down.sql
002_add_federation.up.sql
002_add_federation.down.sql
```

**Naming Convention**: `{version}_{description}.{up|down}.sql`

### Creating Migrations

**Command**:
```bash
migrate create -ext sql -dir internal/storage/postgres/migrations -seq add_event_series
```

This creates:
```
internal/storage/postgres/migrations/003_add_event_series.up.sql
internal/storage/postgres/migrations/003_add_event_series.down.sql
```

**Write SQL**:

`003_add_event_series.up.sql`:
```sql
BEGIN;

CREATE TABLE event_series (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  name TEXT NOT NULL,
  recurrence_rule TEXT,
  default_start_time TIME,
  default_venue_id UUID REFERENCES places(id),
  organizer_id UUID REFERENCES organizations(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_event_series_organizer ON event_series(organizer_id);

ALTER TABLE events ADD COLUMN series_id UUID REFERENCES event_series(id);

COMMIT;
```

`003_add_event_series.down.sql`:
```sql
BEGIN;

ALTER TABLE events DROP COLUMN series_id;
DROP TABLE event_series;

COMMIT;
```

### Running Migrations

**Up (Apply)**:
```bash
make migrate-up
# Or manually:
migrate -path migrations -database "postgres://localhost/togather_sel" up
```

**Down (Rollback)**:
```bash
make migrate-down
# Rollback one migration:
migrate -path migrations -database "postgres://localhost/togather_sel" down 1
```

**Status**:
```bash
migrate -path migrations -database "postgres://localhost/togather_sel" version
```

### Migration Best Practices

1. **Transactional**: Wrap in `BEGIN; ... COMMIT;` for atomicity
2. **Idempotent**: Use `IF NOT EXISTS` where possible
3. **Rollback-Friendly**: Always write matching `.down.sql`
4. **Test Rollback**: Test both up and down migrations
5. **Data Migrations**: Use separate migration if backfilling data
6. **Index Creation**: Use `CONCURRENTLY` in production (outside transaction)

**Example: Adding Index Safely**

```sql
-- Don't use CONCURRENTLY in transaction
CREATE INDEX CONCURRENTLY idx_events_new_field ON events(new_field);
```

---

## Query Patterns

### Common Queries with SQLc

**Define in `queries/events.sql`**:

```sql
-- name: GetEventByULID :one
SELECT * FROM events WHERE ulid = $1;

-- name: GetEventWithOccurrences :many
SELECT 
    e.*, eo.start_time, eo.end_time, eo.timezone
FROM events e
JOIN event_occurrences eo ON e.id = eo.event_id
WHERE e.id = $1
ORDER BY eo.start_time;

-- name: ListUpcomingEvents :many
SELECT 
    e.id, e.ulid, e.name,
    eo.start_time, eo.local_start_date
FROM events e
JOIN event_occurrences eo ON e.id = eo.event_id
WHERE eo.start_time > $1
  AND e.lifecycle_state = 'published'
ORDER BY eo.start_time ASC
LIMIT $2;

-- name: GetEventsNeedingReconciliation :many
SELECT e.* FROM events e
WHERE NOT EXISTS (
    SELECT 1 FROM entity_identifiers ei
    WHERE ei.entity_id = e.id AND ei.entity_type = 'event'
)
AND e.lifecycle_state = 'published'
LIMIT $1;
```

**Generate Code**:
```bash
make sqlc
```

**Use in Go**:
```go
// Get single event
event, err := queries.GetEventByULID(ctx, "01HYX...")

// Get event with occurrences
rows, err := queries.GetEventWithOccurrences(ctx, eventID)

// List upcoming events
events, err := queries.ListUpcomingEvents(ctx, time.Now(), 50)
```

### Transaction Patterns

**Pattern 1: Simple Transaction**

```go
func (r *EventRepository) CreateEventWithOccurrence(ctx context.Context, input CreateEventInput) error {
    tx, err := r.db.Begin(ctx)
    if err != nil {
        return err
    }
    defer tx.Rollback() // Rollback if not committed
    
    queries := r.queries.WithTx(tx)
    
    event, err := queries.CreateEvent(ctx, ...)
    if err != nil {
        return err
    }
    
    _, err = queries.CreateEventOccurrence(ctx, ...)
    if err != nil {
        return err
    }
    
    return tx.Commit()
}
```

**Pattern 2: Transaction with Job Queue**

```go
func (r *EventRepository) CreateEventWithReconciliation(ctx context.Context, input CreateEventInput) error {
    tx, err := r.db.Begin(ctx)
    defer tx.Rollback()
    
    // Create event
    event, err := r.queries.WithTx(tx).CreateEvent(ctx, ...)
    
    // Enqueue reconciliation job (same transaction!)
    _, err = r.riverClient.InsertTx(ctx, tx, ReconcileEventArgs{
        EventID: event.ID,
    }, nil)
    
    return tx.Commit()
}
```

---

## Performance Optimization

### Indexing Strategy

**Always Index**:
- Primary keys (automatic)
- Foreign keys (for joins)
- Fields used in WHERE clauses frequently
- Fields used in ORDER BY

**Use GIN Indexes For**:
- Full-text search (`to_tsvector`)
- Array containment queries
- JSONB queries
- Trigram similarity

**Use GIST Indexes For**:
- Range queries (time ranges)
- Geospatial queries (PostGIS)

**Example: Query Optimization**

```sql
-- Slow: Sequential scan
EXPLAIN ANALYZE
SELECT * FROM events WHERE lifecycle_state = 'published';

-- Add index
CREATE INDEX idx_events_lifecycle ON events(lifecycle_state);

-- Fast: Index scan
EXPLAIN ANALYZE
SELECT * FROM events WHERE lifecycle_state = 'published';
```

### Query Performance Checks

**Use EXPLAIN ANALYZE**:

```sql
EXPLAIN (ANALYZE, BUFFERS) 
SELECT e.* FROM events e
JOIN event_occurrences eo ON e.id = eo.event_id
WHERE eo.start_time > NOW()
  AND e.lifecycle_state = 'published'
ORDER BY eo.start_time
LIMIT 50;
```

**Look For**:
- Sequential scans on large tables (bad)
- Index scans (good)
- High "Rows Removed by Filter" (needs better index)
- High execution time

### Connection Pooling

**Configure in Go**:

```go
db, err := sql.Open("postgres", databaseURL)
db.SetMaxOpenConns(25)
db.SetMaxIdleConns(5)
db.SetConnMaxLifetime(5 * time.Minute)
```

**Rationale**:
- 25 max connections (balance between concurrency and Postgres overhead)
- 5 idle connections (quick reuse without constant opening/closing)
- 5-minute lifetime (prevents stale connections)

### Prepared Statements

**SQLc generates prepared statements automatically**:

```go
// This query is prepared once and reused
event, err := queries.GetEventByULID(ctx, ulid)
```

**Benefit**: Postgres caches query plan, reducing parsing overhead.

---

## Testing with Database

### Integration Tests with Testcontainers

**Setup**:

```go
func setupTestDB(t *testing.T) (*sql.DB, func()) {
    ctx := context.Background()
    
    // Start Postgres container
    req := testcontainers.ContainerRequest{
        Image:        "postgres:16-alpine",
        ExposedPorts: []string{"5432/tcp"},
        Env: map[string]string{
            "POSTGRES_DB":       "test",
            "POSTGRES_USER":     "test",
            "POSTGRES_PASSWORD": "test",
        },
        WaitStrategy: wait.ForLog("database system is ready to accept connections"),
    }
    
    container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
        ContainerRequest: req,
        Started:          true,
    })
    require.NoError(t, err)
    
    // Get connection string
    host, _ := container.Host(ctx)
    port, _ := container.MappedPort(ctx, "5432")
    connStr := fmt.Sprintf("postgres://test:test@%s:%s/test?sslmode=disable", host, port.Port())
    
    // Connect and run migrations
    db, err := sql.Open("postgres", connStr)
    require.NoError(t, err)
    
    runMigrations(t, db)
    
    // Return cleanup function
    cleanup := func() {
        db.Close()
        container.Terminate(ctx)
    }
    
    return db, cleanup
}
```

**Test Pattern**:

```go
func TestEventRepository_CreateEvent(t *testing.T) {
    db, cleanup := setupTestDB(t)
    defer cleanup()
    
    queries := database.New(db)
    repo := NewEventRepository(queries)
    
    event, err := repo.CreateEvent(context.Background(), CreateEventInput{
        Name:        "Test Event",
        Description: "Test Description",
        VenueID:     testVenueID,
    })
    
    require.NoError(t, err)
    assert.NotEmpty(t, event.ULID)
    assert.Equal(t, "Test Event", event.Name)
}
```

### Test Fixtures

**Create Helper Functions**:

```go
func createTestVenue(t *testing.T, queries *database.Queries) uuid.UUID {
    venue, err := queries.CreatePlace(context.Background(), database.CreatePlaceParams{
        Name:        "Test Venue",
        City:        "Toronto",
        Region:      "ON",
        Country:     "CA",
        PlaceType:   "venue",
    })
    require.NoError(t, err)
    return venue.ID
}

func createTestOrganization(t *testing.T, queries *database.Queries) uuid.UUID {
    org, err := queries.CreateOrganization(context.Background(), database.CreateOrganizationParams{
        Name:             "Test Organization",
        OrganizationType: "promoter",
    })
    require.NoError(t, err)
    return org.ID
}
```

### Table-Driven Tests

```go
func TestEventRepository_QueryFilters(t *testing.T) {
    db, cleanup := setupTestDB(t)
    defer cleanup()
    
    // Setup test data
    setupTestEvents(t, db)
    
    tests := []struct {
        name    string
        filters EventFilters
        want    int
    }{
        {
            name:    "published events only",
            filters: EventFilters{LifecycleState: "published"},
            want:    5,
        },
        {
            name:    "events in Toronto",
            filters: EventFilters{City: "Toronto"},
            want:    3,
        },
        {
            name:    "upcoming events",
            filters: EventFilters{StartAfter: time.Now()},
            want:    4,
        },
    }
    
    repo := NewEventRepository(database.New(db))
    
    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            events, err := repo.ListEvents(context.Background(), tt.filters)
            require.NoError(t, err)
            assert.Len(t, events, tt.want)
        })
    }
}
```

---

## Best Practices Summary

### Schema Design
- Always use `TIMESTAMPTZ` (not `TIMESTAMP`) for time storage
- Use `CHECK` constraints for enums (easier to validate than DB enums)
- Use generated columns for computed values (e.g., `dedup_hash`)
- Always include `created_at` and `updated_at` timestamps

### Queries
- Use SQLc for type-safe SQL (no runtime query building)
- Always use parameterized queries (SQL injection prevention)
- Use transactions for multi-step operations
- Use cursor-based pagination for large result sets

### Indexes
- Index foreign keys (enables efficient joins)
- Index frequently filtered/sorted columns
- Use partial indexes with WHERE clause to reduce index size
- Monitor index usage with `pg_stat_user_indexes`

### Testing
- Use testcontainers for real Postgres in tests
- Test migrations (both up and down)
- Test transactions rollback on errors
- Test constraint violations

### Performance
- Use connection pooling (SetMaxOpenConns, SetMaxIdleConns)
- Use prepared statements (SQLc does this automatically)
- Use EXPLAIN ANALYZE to profile slow queries
- Add indexes based on actual query patterns (not guesses)

---

**Next Steps:**
- [testing.md](testing.md) - Test-driven development workflow
- [api-guide.md](../integration/api-guide.md) - API endpoints and usage
- [Complete Schema DDL](../../docs/togather_schema_design.md) - Full table definitions

**Document Version**: 0.1.0  
**Last Updated**: 2026-01-27  
**Source**: Consolidated from togather_schema_design.md (52KB, 1769 lines)  
**Maintenance**: Update when schema changes or new query patterns emerge
