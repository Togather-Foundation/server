<!-- AGENT:NAV
purpose:~federation;event;sync;node;api;events;uri;key
lines:646
nav[20]{s,n,name,about}:
27,620,#Federation Architecture - Phase 8 Implementation,~federation;event;sync;node;api
35,4,##Overview,~nodes;sel;backend;changes;data
39,78,##Change Feed Architecture,~event;snapshot;change;cursor;sequence>Action Filtering;Cursor Format Separation;Sequence-Based Cursors;Snapshot Inclusion
70,32,###Tombstone Integration,~tombstone;event;https;sel;snapshot
117,150,##Federation Sync Protocol,~federation;node;sync;uri;api
121,19,###URI Preservation,~node;events;federation;nodea;org
140,9,###Origin Tracking,~node;origin;tracking;across;attribution
149,19,###Idempotency by URI,~uri;federation;synthetic;name;classification
168,58,###Authentication,~federation;node;key;api;sync
226,30,###JSON-LD Validation,~json;validation;error;field;400
256,11,###Trust-Based Conflict Resolution,~trust;desc;level;sources;confidence
267,44,##Implementation Patterns,~federation;internal;repository;cursor;domain
311,171,##API Endpoints,~event;public;events;api;delete
313,112,###Change Feed,~event;public;delete;license;withheld;timestamp
425,57,###Federation Sync,~event;federation;json;org;sync;venue
482,28,##Testing Strategy,~tests;test;integration;federation;auth
510,47,##Key Design Decisions,~federation;node;sequence;events;local
557,62,##Future Enhancements,~sync;federation;https;per;toronto>Partial Sync;Webhook Delivery;Conflict UI;Sync Metrics;Well-Known Discovery
619,7,##Related Documentation,~architecture;contributors;core;database;design
626,21,##Implementation Status,~change;federation;feed;status;tests
-->

# Federation Architecture - Phase 8 Implementation

**Version:** 1.0  
**Date:** 2026-01-26  
**Status:** Implemented (Phase 8, User Story 6)

---

## Overview

This document describes the federation infrastructure implemented in Phase 8 of the SEL Backend Server project. The implementation enables SEL nodes to discover and synchronize changes with peer nodes while preserving data provenance and origin.

## Change Feed Architecture

The change feed provides an ordered, cursor-based stream of changes to public events eligible for federation. This enables downstream consumers (federation partners, caching layers, analytics systems) to stay synchronized with minimal overhead.

### Sequence-Based Cursors

Change feed uses monotonically increasing sequence numbers (BIGSERIAL) stored in the `event_changes` table. Cursors are base64url-encoded (RFC 4648 §5, no padding) to provide opaque, stable pagination tokens that survive database restarts and don't reveal internal state.

**Cursor Format:** `base64url("seq_<sequence_number>")`

**Example:** Sequence 1048576 → Internal format `seq_1048576` → Encoded cursor `c2VxXzEwNDg1NzY`

**Important:** Cursors MUST be treated as opaque strings. Clients should never parse or construct cursors manually—always use values returned by `next_cursor`.

### Cursor Format Separation

The change feed deliberately uses a different cursor format than event list pagination:

- **Event lists:** `timestamp:ULID` cursors for time-ordered browsing
- **Change feeds:** Sequence numbers for guaranteed ordering and no-skip guarantees during sync

This separation ensures that federation sync operations have strict ordering guarantees that general-purpose event browsing doesn't require.

### Action Filtering

Consumers can filter by action type (`create`, `update`, `delete`) to optimize bandwidth. For example, a read-only mirror might only need `create` and `update` actions.

```http
GET /api/v1/feeds/changes?action=create&limit=100
```

### Tombstone Integration

When requested and available, a delete entry’s snapshot includes tombstone metadata (`deletion_reason`, `superseded_by`) to help consumers handle merged or cancelled events correctly. Tombstones return HTTP 410 Gone when dereferenced.

Example tombstone in change feed:

```json
{
  "id": "6f1c2b0e-...",
  "event_id": "0b7f4a52-...",
  "event_ulid": "01HYX3KQW7...",
  "action": "delete",
  "changed_at": "2025-01-20T15:00:00Z",
  "sequence_number": 1048577,
  "snapshot": {
    "@context": "https://schema.org",
    "@type": "Event",
    "@id": "https://toronto.togather.foundation/events/01HYX3KQW7...",
    "name": "Jazz Night",
    "eventStatus": "https://schema.org/EventCancelled",
    "sel:tombstone": true,
    "sel:deletedAt": "2025-01-20T15:00:00Z",
    "sel:deletionReason": "duplicate_merged",
    "sel:supersededBy": "https://toronto.togather.foundation/events/01HYX4MERGED..."
  }
}
```

There is no top-level `tombstone` field: the tombstone payload occupies `snapshot`, and
only when `include_snapshot=true` was requested. A client can act on a delete without
it, using `action` + `event_ulid`.

### Snapshot Inclusion

Snapshots are **opt-in**: send `include_snapshot=true`. They exist so a consumer can
process a page without N+1 detail fetches.

A snapshot is a reduced JSON-LD projection, not the detail document: it carries the
identity and display fields (`@id`, `@type`, `name`, `description`, `startDate` from the
first occurrence, `location`, `license`, and similar) but **no `subEvent`**, no
`organizer`, no `offers`, and no occurrence-level detail. Snapshot dates are UTC;
detail-endpoint dates use the node's local offset. The exact property list is in
[API Contract v1 §5.5](./api-contract-v1.md#55-snapshot-projection).

Snapshots of synthetic events include `"sel:synthetic": true` for create,
update, and delete actions. Ordinary event snapshots omit the property.

## Federation Sync Protocol

The sync protocol allows trusted peer nodes to submit events while preserving their original URIs and origin metadata. This prevents URI collisions and maintains global identifier stability.

### URI Preservation

**CRITICAL RULE:** Federated events NEVER have their `@id` re-minted.

The original `federation_uri` is stored exactly as received and becomes the canonical identifier for that event in the local database. A separate local ULID is generated for internal indexing but does NOT replace the federation URI in outputs.

Example:

```
Node A mints: https://nodeA.example.org/events/01ABC
Node B receives via federation sync
Node B stores:
  - federation_uri: https://nodeA.example.org/events/01ABC  (preserved!)
  - id (local ULID): 01XYZ... (internal only)
  - origin_node_id: nodeA.example.org

Node B's API returns: @id = https://nodeA.example.org/events/01ABC
```

### Origin Tracking

Every federated event stores `origin_node_id` referencing the node that originally minted the URI. This enables:

- Trust-based conflict resolution
- Provenance tracking across the federation
- Proper attribution in outputs
- Routing updates back to authoritative source

### Idempotency by URI

The sync endpoint uses `ON CONFLICT (federation_uri)` upsert semantics:

```sql
INSERT INTO events (federation_uri, name, synthetic, ...)
VALUES ($1, $2, $3, ...)
ON CONFLICT (federation_uri) WHERE federation_uri IS NOT NULL
DO UPDATE SET
  name = EXCLUDED.name,
  ...
WHERE events.synthetic = EXCLUDED.synthetic
```

Submitting the same full URI and synthetic classification updates the existing
record. A different classification for an existing URI returns HTTP 400
`Invalid JSON-LD` and rolls back the transaction, including writes for the
event's location and organizer.

### Authentication

Federation sync requires API key authentication (`Authorization: Bearer <key>`) with agent-tier rate limiting (300 req/min default).

Inbound keys are **bound to a federation node**. The binding lives in the
`api_keys` table (`api_keys.federation_node_id`), not in the `federation_nodes`
registry. Each trusted peer node therefore receives a dedicated API key created
with that binding:

```sql
-- api_keys (one row per key; federation_node_id is NULL for unbound keys)
ALTER TABLE api_keys
  ADD COLUMN federation_node_id UUID REFERENCES federation_nodes(id) ON DELETE SET NULL;
```

The `federation_nodes` table stores node metadata (domain, trust level, status,
sync direction); it does **not** store an inbound key hash. The legacy
`api_key_encrypted` column is reserved and currently unused by inbound sync
(no hand-written code reads or writes it; the generated `SELECT *` queries
merely scan it into a struct field):

```sql
-- federation_nodes (abridged; no api_key_hash column)
CREATE TABLE federation_nodes (
  id UUID PRIMARY KEY,
  node_domain TEXT NOT NULL UNIQUE,
  trust_level INTEGER NOT NULL CHECK (trust_level BETWEEN 1 AND 10),
  federation_status TEXT NOT NULL DEFAULT 'pending',
  sync_enabled BOOLEAN DEFAULT true,
  sync_direction TEXT DEFAULT 'bidirectional',
  api_key_encrypted BYTEA, -- reserved; not used by inbound sync
  ...
);
```

Authorization is **fail closed** and is decided from the authenticated key, never
from the payload:

1. The key must carry a `federation_node_id`; an unbound key gets `403`.
2. The payload `@id` host must resolve to that same node; a different domain (or
   an unknown domain) gets `403`.
3. The node must be usable for inbound sync: `federation_status = 'active'`,
   `sync_enabled` true (the column default; `NULL` means true), and
   `sync_direction` in (`bidirectional`, `pull_only`) — `NULL` means
   bidirectional. Otherwise `403`.
4. Nested `location` / `organizer` objects with an `@id` must belong to the same
   node domain. A foreign nested `@id` gets `403` and is never upserted, so it
   cannot overwrite a peer's place or organization row.

A rejected request performs no writes. Responses use the RFC 7807 envelope with
`type: https://sel.events/problems/forbidden`.

> **Operator note (breaking change):** keys created before node binding was
> introduced have `federation_node_id = NULL` and are rejected by
> `POST /api/v1/federation/sync` with `403`. Rebind each peer key with
> `server api-key create <name> --federation-node-id <uuid>` (or the admin API
> `federation_node_id` field) before resuming sync.

### JSON-LD Validation

Incoming events are validated as proper JSON-LD with required schema.org properties:

**Required fields:**
- `@type: Event`
- `name` (string)
- `startDate` (ISO8601)
- `location` (Place or VirtualLocation)

The `@id` field is extracted and stored as `federation_uri`. Malformed JSON-LD returns HTTP 400 with RFC 7807 error details.

`sel:synthetic` is an optional JSON boolean. `true` marks the event as synthetic.
`false` and omission both classify it as an ordinary event. `null`, strings,
and other non-boolean values return HTTP 400 `Invalid JSON-LD`.

Example validation error:

```json
{
  "type": "https://sel.events/problems/validation-error",
  "title": "Invalid JSON-LD",
  "status": 400,
  "detail": "Missing required field: startDate",
  "instance": "/api/v1/federation/sync"
}
```

**Note:** All validation failures (including JSON-LD parsing, schema validation, and field validation) return the generic `validation-error` problem type with specific details in the `detail` field.

### Trust-Based Conflict Resolution

When multiple sources provide data about the same event (identified by URI), the system uses trust levels from the `federation_nodes` registry combined with field-level provenance to resolve conflicts.

Resolution algorithm:

1. Check `federation_nodes.trust_level` for each source
2. Query `field_provenance` for confidence scores
3. Apply priority: `trust_level DESC, confidence DESC, observed_at DESC`
4. Higher trust sources override lower trust sources for conflicting fields

## Implementation Patterns

### Import Cycle Avoidance

Repository implementations live in `internal/storage/postgres/*_repository.go` and implement interfaces defined in `internal/domain/federation/`. This keeps domain logic separate from storage while avoiding circular dependencies.

```
internal/domain/federation/
  ├── changefeed.go           (ChangeFeedService + ChangeFeedRepository interface)
  ├── sync.go                 (SyncService + SyncRepository interface)
  └── cursor_test.go          (Unit tests)

internal/storage/postgres/
  ├── changefeed_repository.go  (implements ChangeFeedRepository)
  └── sync_repository.go        (implements SyncRepository)
```

### Service Layer Architecture

`ChangeFeedService` and `SyncService` encapsulate all business logic (cursor encoding, URI extraction, validation) and expose clean interfaces to HTTP handlers. Services are stateless and testable in isolation.

### SQL Query Optimization

**Change feed queries:**
- Index on `(sequence_number, action)` for fast pagination and filtering
- LIMIT + cursor-based WHERE clause avoids OFFSET
- Single query fetches changes + snapshots (no N+1)

**Federation sync queries:**
- Unique index on `federation_uri` for fast conflict detection
- ON CONFLICT clause enables atomic upsert
- Foreign key to `federation_nodes` for trust resolution

### Handler Design

HTTP handlers are thin adapters that:

1. Parse request parameters (query strings, headers, body)
2. Call service methods
3. Serialize responses (JSON-LD, RFC 7807 errors)
4. Apply middleware (auth, rate limiting, logging)

All error handling uses RFC 7807 problem details with environment-aware detail levels (stack traces in dev, sanitized in production).

## API Endpoints

### Change Feed

```http
GET /api/v1/feeds/changes?since=<cursor>&limit=<n>&include_snapshot=true
```

**Query Parameters:**
- `since` (optional): Pass the `next_cursor` returned by the previous page **or**
  an RFC 3339 timestamp, which is applied as a `changed_at >= since` filter. A value
  that parses as a timestamp is used as a filter; anything else is decoded as a cursor.
  See [API Contract v1 §5.6](./api-contract-v1.md#56-query-parameters).
- `after` (optional): Legacy alias for `since` cursor parameter (deprecated, use `since`)
- `limit` (optional): Max changes to return (default: 50, max: 200)
- `action` (optional): Filter by action type (`create`, `update`, `delete`)
- `include_snapshot` (optional): Set to `true` to include an event projection or tombstone where available (default: `false`). Snapshots are only attached to create/update rows that were recorded while the event was publicly visible and whose event is still public (rows with no recorded lifecycle fall back to the current event state); delete rows carry a tombstone payload only for previously-public events.

**Public visibility:** The change feed is an unconditional public feed. `draft` and
`pending_review` changes are omitted entirely. A delete row is exposed only if the
event was publicly visible **before that deletion**: `events.first_published_at`
must be set and must not be later than the delete row's `changed_at`. Tombstones
for submissions that never left `draft`/`pending_review` are not published, and an
earlier never-public delete row stays hidden if the event is republished later. A
deleted event's `create`/`update` rows are omitted, but its `delete` row is
retained so consumers observe tombstones (Interop Profile §4.3). Snapshots are
only attached to create/update rows that were recorded while the event was
publicly visible and whose event is still public (rows with no recorded lifecycle
fall back to the current event state); delete rows carry a tombstone payload only
for previously-public events.

`first_published_at` is maintained by a database trigger on every event insert and
lifecycle change, and was backfilled once from `event_changes` public snapshots.
Rows already deleted before that backfill with no recorded public history stay
`NULL` and are not published; a legacy row that is still in a public state is
stamped from `created_at` when it next leaves a public state. Bulk import/restore
operators should follow [data imports](../operations/data-imports.md).

**Unpublishing is not a deletion.** Unpublishing (transitioning to `draft`)
withdraws the event's create/update rows from the feed and emits no delete row.
Consumers holding a copy must re-fetch `GET /api/v1/events/{ulid}` and treat `404`
as withdrawal. Filtering happens before `ORDER BY sequence_number`, so cursor
ordering is preserved.

**License eligibility.** Federation v1 distributes only CC0 data. The node
filters changes before pagination using the current and recorded license status,
license declarations and attribution notices. It excludes records carrying contributor notices. Attribution-required, mixed, unknown, and
other non-CC0 records remain available through the public event API when the
event is publicly visible.

Events with a registration-gated physical venue are available in public event
listings. The change feed starts distributing their snapshots once a physical
venue is published and the event meets the other eligibility rules.

A license correction can withdraw a previously shared event from the feed
without producing a deletion. Federation tombstones describe public event
deletion and return HTTP 410 when dereferenced. If a correction affects
previously distributed data, notify federation partners with the canonical
event URI and corrected terms. Partners must remove cached copies from
CC0-only channels and review the event's current license and contributor
notices before continuing to distribute any of its data.

**Note**: Both cursor and timestamp forms of `since` are supported. Cursors are opaque base64url-encoded strings; do not construct one.

**Response (200 OK):**

```json
{
  "cursor": "c2VxXzEwNDg1NzY",
  "changes": [
    {
      "id": "6f1c2b0e-...",
      "event_id": "0b7f4a52-...",
      "event_ulid": "01HYX3KQW7...",
      "action": "update",
      "changed_fields": ["name", "description"],
      "changed_at": "2025-07-10T12:05:00Z",
      "sequence_number": 1048577,
      "federation_uri": "https://nodeA.example.org/events/01ABC",
      "license_url": "https://creativecommons.org/publicdomain/zero/1.0/",
      "license_status": "cc0",
      "source_timestamp": "2025-07-10T12:00:00Z",
      "received_timestamp": "2025-07-10T12:04:30Z",
      "snapshot": { "@id": "...", "@type": "Event", "name": "Updated Event Name" }
    }
  ],
  "next_cursor": "c2VxXzEwNDg2MDI",
  "has_more": true
}
```

**Authentication:** Public (rate limited to 60 req/min)

**Change Entry Fields:**

The authoritative field table is
[API Contract v1 §5.2](./api-contract-v1.md#52-change-entry). In summary:

- `id` (string): Identifier of the change row, not of the entity
- `event_id` (string, UUID): The event's internal UUID
- `event_ulid` (string, ULID): The event's ULID; `{node}/events/{event_ulid}` is the entity URI
- `action` (string): `create`, `update`, or `delete`
- `changed_at` (timestamp): When the change was recorded
- `sequence_number` (integer): Monotonically increasing sequence, the only valid ordering key
- `changed_fields` (object or array, optional): `{}` on create, bare field names on update, and tombstone metadata on delete
- `snapshot` (object, optional): JSON-LD projection, or tombstone payload on delete — only when requested
- `license_url` (string): License URL (typically CC0), possibly empty
- `license_status` (string): `cc0` for events eligible for this feed
- `source_timestamp` (timestamp, optional): Latest `retrieved_at` across the event's sources; omitted when unavailable
- `received_timestamp` (timestamp): The event row's `created_at`, not the time this change was received
- `federation_uri` (string, optional): Origin URI, omitted for locally minted events

There is no `uri` field. Build the entity URI from `event_ulid` and the node base URL.

### Federation Sync

```http
POST /api/v1/federation/sync
Authorization: Bearer <api-key>
Content-Type: application/ld+json
```

**Request Body (JSON-LD):**

```json
{
  "@context": "https://schema.org",
  "@type": "Event",
  "@id": "https://nodeA.example.org/events/01ABC",
  "name": "Federated Event",
  "startDate": "2025-08-15T19:00:00-04:00",
  "location": {
    "@type": "Place",
    "name": "Example Venue",
    "address": {
      "@type": "PostalAddress",
      "addressLocality": "Toronto",
      "addressRegion": "ON"
    }
  }
}
```

**Response (201 Created - new event):**

```json
{
  "@id": "https://nodeA.example.org/events/01ABC",
  "message": "Event created via federation sync",
  "local_ulid": "01XYZ..."
}
```

**Response (200 OK - updated event):**

```json
{
  "@id": "https://nodeA.example.org/events/01ABC",
  "message": "Event updated via federation sync",
  "local_ulid": "01XYZ..."
}
```

**Authentication:** API key required (agent tier, 300 req/min). The key must be
bound to the federation node that minted the payload `@id`; unbound keys and
payloads from a different node receive `403` (see [Authentication](#authentication)).
Inbound sync accepts CC0. The license defaults to CC0 when omitted. Send a flat Event with the
Schema.org or SEL v0.1 context. Embedded SEL definitions must match the
registered terms. Explicit non-CC0 terms, custom context aliases, contributor
notices, and registration-gated physical venues return HTTP 400.

## Testing Strategy

All Phase 8 functionality was implemented following TDD:

### Test Files Created

1. **tests/integration/feeds_changes_test.go** - Change feed pagination, filtering, cursors
2. **tests/integration/feeds_tombstone_test.go** - Delete tombstones in feed
3. **tests/integration/federation_sync_auth_test.go** - API key auth, rate limiting
4. **tests/integration/federation_sync_idempotency_test.go** - Duplicate handling, upserts
5. **tests/integration/federation_sync_uri_preservation_test.go** - URI preservation, origin tracking
6. **internal/domain/federation/cursor_test.go** - Unit tests for cursor encoding/decoding

### Test Coverage

- **Integration tests:** 5 files covering all user-facing behavior
- **Unit tests:** 1 file for cursor logic
- **Total lines:** 3,187 lines of tested code
- **Known bugs:** 0 at completion

### TDD Workflow

1. ✅ **Integration tests written first** covering pagination, filtering, auth, idempotency, URI preservation
2. ✅ **Tests verified failing** before any implementation code
3. ✅ **Implementation added** incrementally until all tests passed
4. ✅ **Contract tests** ensure RFC 7807 errors and JSON-LD compliance
5. ✅ **Code review** for security, performance, maintainability

## Key Design Decisions

### Why Sequence Numbers?

**Problem:** Timestamp-based cursors can skip events during concurrent writes.

**Solution:** Sequence numbers (BIGSERIAL) guarantee no events are missed during sync, which is critical for federation correctness.

**Tradeoff:** Sequence numbers are node-local and don't work across distributed databases. For multi-node federation, each node maintains its own sequence space.

### Why Preserve federation_uri?

**Problem:** Re-minting URIs breaks the semantic web.

**Example:**
- Node A mints `https://nodeA.example.org/events/01ABC`
- Node B re-mints as `https://nodeB.example.org/events/01XYZ`
- Result: Global identifier is lost, sameAs links broken

**Solution:** Preserve the original URI as `federation_uri` and use it as the canonical `@id` in all outputs.

**Tradeoff:** Requires separate local ULID for internal indexing.

### Why Separate Local ULID?

**Problem:** Internal systems (full-text search, deduplication, admin UI) expect local IDs.

**Solution:** Generate a local ULID alongside `federation_uri` for internal indexing without polluting the semantic layer.

**Tradeoff:** Two identifiers per event (one external, one internal) adds slight complexity.

### Why API Key Auth?

**Problem:** Federation partners are long-lived, trusted relationships (unlike anonymous public consumers).

**Solution:** API keys provide simple, stateless authentication without session management overhead. Each key used for federation sync is bound to exactly one peer node via `api_keys.federation_node_id`, so the authenticated principal — not the payload `@id` — determines which origin is trusted.

**Tradeoff:** Key rotation requires manual coordination with federation partners.

### Why Sequence-Based, Not Timestamp-Based Cursors?

**Problem:** Timestamps can collide or be out of order due to clock skew.

**Solution:** Sequence numbers are guaranteed monotonic and ordered, which eliminates sync bugs where events are skipped or processed twice.

**Tradeoff:** Cannot reconstruct cursor from timestamp; must store last sync cursor.

## Future Enhancements (Post-MVP)

### Webhook Delivery

Push changes to subscribers instead of requiring polling.

**Design:**
- `webhook_subscriptions` table with URL + filters
- `webhook_deliveries` table with retry tracking
- Background job processes change feed and POSTs to subscribers
- Exponential backoff on failures

### Partial Sync

Filters by geographic region or event domain to reduce bandwidth.

**Example (not yet implemented — the change feed has no region/domain filters):**
```http check-doc-params:ignore
GET /api/v1/feeds/changes?region=Ontario&domain=music
```

### Conflict UI

Admin interface for reviewing and resolving federation conflicts.

**Features:**
- Show competing values with sources + trust levels
- Allow manual override
- Record resolution reason
- Apply resolution to future conflicts

### Sync Metrics

Dashboards showing sync lag, error rates, bandwidth per peer.

**Metrics:**
- `federation_sync_lag_seconds` (gauge per node)
- `federation_sync_errors_total` (counter per node + error type)
- `federation_sync_bytes_total` (counter per node)
- `federation_change_feed_cursor_position` (gauge)

### Well-Known Discovery

Advertise capabilities via `/.well-known/sel-profile`.

**Example:**
```json
{
  "@context": "https://sel.events/context/v1",
  "id": "https://toronto.togather.foundation",
  "type": "SELNode",
  "changeFeedEndpoint": "https://toronto.togather.foundation/api/v1/feeds/changes",
  "syncEndpoint": "https://toronto.togather.foundation/api/v1/federation/sync",
  "geographicScope": {
    "addressRegion": "ON",
    "addressLocality": "Toronto"
  },
  "supportedFormats": ["application/ld+json", "text/turtle"],
  "version": "1.0"
}
```

## Related Documentation

- [SEL Server Architecture](../contributors/architecture.md) - Overall system design
- [SEL Core Profile](./core-profile-v0.2.md) - Federation standards
- [Schema Design](../contributors/database.md) - Database schema and migrations
- [Security Architecture](../contributors/security.md) - Authentication and authorization

## Implementation Status

**Status:** ✅ **Completed** (2026-01-26)

**Commits:**
- `7217f68` - feat: implement Phase 8 US6 - Change Feed for Federation (T099-T111)

**Files Changed:** 19 files, 3,187 insertions, 21 deletions

**Beads Closed:**
- `server-mia` - US6: Change Feed for Federation
- `server-j3p` - Phase 8: US6 - Change Feed for Federation
- Tasks T099-T111 (all tests + implementation)

**Tests Passing:** ✅ All integration and unit tests pass

**Build Status:** ✅ `go build ./...` succeeds

---

**Last Updated:** 2026-02-20
