<!-- AGENT:NAV
purpose:~event;json;type;events;api;string;https;name
lines:708
nav[21]{s,n,name,about}:
28,681,#SEL API Contract v1.0-DRAFT,~event;events;json;type;api
40,14,##Executive Summary,~api;core;federation;data;formats
54,11,##Table of Contents,~export;api;bulk;change;contracts
65,138,##1. Public Read API,~events;sel;event;search;string>1.2 Error Envelope;1.3 Query Parameters;1.1 Response Envelope
203,55,##2. OpenAPI Specification,~api;json;openapi;catalog;document
258,51,##3. Export Formats,~json;planned;application;https;triples>3.2 Format-Specific Rules;3.1 Content Negotiation
309,50,##4. Bulk Dataset Export,~events;event;planned;2025;date>4.1 Query Parameters;4.2 NDJSON Structure;4.3 Compressed Dumps
359,209,##5. Change Feed,~event;cursor;snapshot;string;action
369,23,###5.1 Response Envelope,~cursor;next;page;changes;empty
392,23,###5.2 Change Entry,~event;string;uri;change;optional
415,18,###5.3 `changed_fields` by action,~json;changed;fields;action;array
433,33,###5.4 `snapshot` by action,~event;sel;snapshot;https;action
466,19,###5.5 Snapshot projection,~snapshot;detail;occurrence;dates;endpoint
485,14,###5.6 Query parameters,~snapshot;string;none;value;200
499,9,###5.7 Cursor rules,~cursor;opaque;per;400;4648
508,8,###5.8 Known deviations tracked,~known;tracked;acceptable;changed;creation
516,45,###5.9 Usage example,~https;2026;foundation;togather;changes
561,7,###5.10 Federation sync,~federation;sync;algorithm;consumes;feed
568,122,##6. Reconciliation Contracts,~type;candidates;match;name;auto>6.4 Minting Rule;6.3 Confidence Thresholds;6.5 Reconciliation Cache Rules;6.6 Endpoint Location;6.1 Request Contract;6.2 Response Contract
690,10,##7. Version History,~draft;2026;version;2025;api
700,9,##8. Related Documents,~core;federation;knowledge;profile;graphs
-->

# SEL API Contract v1.0-DRAFT

**Status:** Proposed for Community Review  
**Version:** 1.0-DRAFT  
**Authors:** SEL Architecture Working Group (Ryan Kelln, Gemini 3 Pro, Claude Opus 4.5, OpenAI ChatGPT 5.2)

**Note:** Split from the SEL interoperability profile for clarity. The profile is now
[core-profile-v0.2.md](./core-profile-v0.2.md); this document owns the wire format and
the profile owns the normative semantics.

---

## Executive Summary

This document defines the **HTTP API contract** for Shared Events Library (SEL) nodes. It specifies:
- Public read API endpoints and response formats
- Export formats and bulk data access
- Change feed wire format for synchronization
- Reconciliation API contracts for knowledge graph integration

For core data models, URI schemes, and provenance rules, see [core-profile-v0.2.md](./core-profile-v0.2.md).

For federation sync protocols, see [federation-v1.md](./federation-v1.md).

---

## Table of Contents

1. [Public Read API](#1-public-read-api)
2. [OpenAPI Specification](#2-openapi-specification)
3. [Export Formats](#3-export-formats)
4. [Bulk Dataset Export](#4-bulk-dataset-export)
5. [Change Feed](#5-change-feed)
6. [Reconciliation Contracts](#6-reconciliation-contracts)

---

## 1. Public Read API

SEL nodes SHOULD expose a simple, public read API for open-data access:

- `GET /api/v1/events` (filtered list)
- `GET /api/v1/events/{id}` (single event)
- `GET /api/v1/events/search` (optional semantic search)

Responses MUST support content negotiation for JSON-LD (`Accept: application/ld+json`).
Write/ingestion endpoints are **implementation-specific** and out of scope for the interoperability profile.

### 1.1 Response Envelope (List)

```json
{
  "items": [
    {
      "@context": "https://togather.foundation/contexts/sel/v0.1.jsonld",
      "@id": "https://toronto.togather.foundation/events/01J...",
      "@type": "Event",
      "name": "Jazz Night",
      "description": "An evening of standards and originals.",
      "url": "https://example.org/jazz-night",
      "startDate": "2026-12-02T19:00:00-05:00",
      "endDate": "2026-12-02T22:00:00-05:00",
      "location": {
        "@type": "Place",
        "@id": "https://toronto.togather.foundation/places/01J9...",
        "name": "Centennial Park"
      }
    }
  ],
  "next_cursor": "c2VxXzEwNDg2MDI",
  "timeZone": "America/Toronto"
}
```

List responses use `items` (not `itemListElement`) as the JSON key for backward compatibility.
`next_cursor` is always present as a string and is empty on the final page.
`timeZone`, when present, is the node's IANA zone, stated **once per result set** rather
than repeated per item. This implementation returns `total` on the public events,
places, and organizations collections when requested with `include_total=true`.
The alternate `/events` URL supports the flag on its machine-readable responses.
The count includes every visible item matching the filters before pagination and
is zero when nothing matches. Events are counted once even when several
occurrences match. The page membership and count share a snapshot for one
request. A subsequent request can observe changes to the collection.
`warnings` appears when query-parameter parsing produces warnings.

Each item is an `EventSummary` — a **summary projection**, not the detail document.
Populated properties, each omitted when empty:

| Property | Notes |
|----------|-------|
| `@context` | Per item by default. Pass `?context=document` to hoist it to the envelope and shrink the payload for fixed-budget clients. |
| `@id`, `@type`, `name` | Always present. |
| `description` | Present when the event has one. |
| `url` | The event's public URL, when distinct from its `@id`. |
| `keywords` | Present when the event has keywords. |
| `startDate`, `endDate`, `allDay` | From the **first** occurrence. `allDay` appears only when true. |
| `eventSchedule` | Series events only; carries the recurrence window. |
| `location` | Embedded Place or VirtualLocation, when resolvable. |
| `sel:virtualLocationDisclosure` | `registration_required` when an online-only event shares its attendance details after registration. |
| `offers` | Public registration offer for events with registration-gated attendance details. |
| `sel:synthetic` | Present only on synthetic events. |
| `license` | Canonical URL when one known licence applies to every contribution. |
| `sel:licenseStatus` | `cc0`, `attribution_required` or `mixed` for supported terms. |
| `sel:attributions` | Per-contribution licence, credit and optional credit and source links. |

Fetch `GET /api/v1/events/{ulid}` for `subEvent`, `organizer`, `sameAs`,
occurrence-level `doorTime`, and offers for events with public attendance
details.

**Dates in a list are rendered in the node's local offset** (`...-05:00`), not UTC.
This differs from the change feed; see [§5.5](#55-snapshot-projection).

The same licence fields appear in individual event responses. A mixed event has
no top-level `license`. Read its `sel:attributions` and retain every applicable
notice, including `sel:attributionText` and links, when reusing contributions.
Each entry identifies its licence through `sel:licenseId` and `license`. The
public HTML views at `/events` and `/events/{ulid}` render the recorded credits
and available links alongside the events. When optional provenance is requested,
each feed's terms come from its recorded event contributions where available.
Older CC0 records without contribution snapshots may carry a matching CC0
registry declaration in their optional provenance. When a legacy record has
conflicting licence data, the response omits the unsupported licence URL.

The response properties `sel:licenseStatus` and `sel:attributions` describe
the published record. Submit `license`, `attributionText`, and
`attributionURL` at the event or source level when ingesting a contribution.
Submissions with a response status other than `cc0`, or a nonempty
projected contribution array, return a validation error.

**Pagination Defaults:**
- Default `limit`: 50
- Max `limit`: 200

### 1.2 Error Envelope (RFC 7807)

```json
{
  "type": "https://sel.events/problems/validation-error",
  "title": "Invalid request",
  "status": 400,
  "detail": "Missing required field: startDate",
  "instance": "/api/v1/events"
}
```

### 1.3 Query Parameters

| Parameter | Type | Description | Example |
|-----------|------|-------------|---------|
| `limit` | Integer | Max items per page (default 50, max 200) | `?limit=100` |
| `after` | String | Opaque pagination cursor | `?after=MTczODg5...` |
| `startDate` | Date | Filter events starting on or after this date | `?startDate=2025-07-01` |
| `endDate` | Date | Filter events starting on or before this date (inclusive of the entire endDate day) | `?endDate=2025-07-31` |
| `city` | String | Match a city served by this node | `?city=Toronto` |
| `region` | String | Match a region served by this node | `?region=ON` |
| `venueId` | ULID | Filter by venue ULID | `?venueId=01HYX4...` |
| `organizerId` | ULID | Filter by organizer ULID | `?organizerId=01HYX5...` |
| `state` | String | Filter by lifecycle state | `?state=published` |
| `domain` | String | Filter by event domain | `?domain=music` |
| `q` | String | Whole-word full-text search across name and description, requiring all terms in any order with English stemming | `?q=film+festival` |
| `keywords` | String | Comma-separated keywords | `?keywords=jazz,summer` |
| `near_lat`, `near_lon` | Number | WGS84 coordinates for occurrence proximity. Supply both together. | `?near_lat=43.65&near_lon=-79.38` |
| `radius` | Number | Radius in kilometres. Requires both coordinates. | `?near_lat=43.65&near_lon=-79.38&radius=5` |

For example, `q=knitting+crochet` matches “Knitting and Crochet Circle.”
Togather accepts `search` as an alias for `q` and ignores common English stop
words. A nonblank query with no searchable terms returns an empty page. Text search combines with the other
filters. Events are ordered by their earliest matching occurrence. If a text
search exceeds the database time limit, Togather returns HTTP 503 with problem
type `https://sel.events/problems/event-search-timeout`. The default limit is
5000 ms and can be configured with `EVENTS_SEARCH_TIMEOUT_MS`.

---

## 2. OpenAPI Specification

Implementations SHOULD publish an OpenAPI 3.1 document for these endpoints at:

**Endpoints:** `GET /api/v1/openapi.json` and `GET /api/v1/openapi.yaml`

Both variants serve the same document. The `servers[].url` MUST name the publishing node,
not a shared or example host, so that a generated client targets the node it fetched the
spec from.

**Discovery:** `GET /.well-known/api-catalog` (RFC 9727, `application/linkset+json`) links
to both variants under `service-desc`. Every response under `/api/` carries
`Link: <…/api/v1/openapi.json>; rel="service-desc"; type="application/json"` (RFC 8631), so
the spec is discoverable from any endpoint without reading the catalog first; the catalog
response itself advertises `rel="api-catalog"`.

**Minimum Requirements:**
- Document all public read endpoints
- Include request/response schemas using JSON Schema
- Provide example requests and responses
- Document error responses with RFC 7807 format

**Example Structure:**
```yaml
openapi: 3.1.0
info:
  title: Toronto SEL Node API
  version: 1.0.0
  description: Public API for Shared Events Library - Toronto Node

servers:
  - url: https://toronto.togather.foundation/api/v1

paths:
  /events:
    get:
      summary: List events
      parameters:
        - name: limit
          in: query
          schema:
            type: integer
            default: 50
            maximum: 200
      responses:
        '200':
          description: Successful response
          content:
            application/ld+json:
              schema:
                $ref: '#/components/schemas/EventList'
```

---

## 3. Export Formats

**Current implementation:** JSON-LD and JSON via `Accept` header negotiation.
Other formats listed below are **planned** but **not implemented** yet.

| Format | Content-Type | Status | Use Case |
|--------|--------------|--------|----------|
| JSON-LD | `application/ld+json` | Implemented | Semantic web consumption |
| JSON | `application/json` | Implemented | Non-LD convenience view |
| Turtle | `text/turtle` | Planned | RDF tooling |
| N-Triples | `application/n-triples` | Planned | RDF dumps |
| NDJSON | `application/x-ndjson` | Planned | Bulk streaming |

### 3.1 Content Negotiation

**Example Request:**
```bash
curl -H "Accept: application/ld+json" \
  https://toronto.togather.foundation/api/v1/events/01HYX3...
```

**Response:**
```json
{
  "@context": [
    "https://schema.org",
    "https://togather.foundation/contexts/sel/v0.1.jsonld"
  ],
  "@id": "https://toronto.togather.foundation/events/01HYX3...",
  "@type": "Event",
  "name": "Jazz in the Park"
}
```

### 3.2 Format-Specific Rules

**JSON-LD:**
- MUST include `@context` with schema.org and SEL context
- MUST include all required fields per CORE_PROFILE

**Turtle/N-Triples (planned):**
- MUST use valid RDF serialization
- MUST preserve all triples from JSON-LD representation

**NDJSON (planned):**
- One JSON-LD object per line
- No commas between lines
- Use for bulk streaming (see § 4)

---

## 4. Bulk Dataset Export

**Status:** Planned, not implemented.

**Planned Endpoints:**
- `GET /api/v1/exports/events.jsonld` (single JSON-LD graph)
- `GET /api/v1/exports/events.ndjson` (newline-delimited JSON-LD)
- `GET /datasets/events.jsonld.gz` (compressed nightly dump)

### 4.1 Query Parameters (Planned)

| Parameter | Type | Description | Example |
|-----------|------|-------------|---------|
| `changed_since` | RFC3339 | Only entities changed after timestamp | `?changed_since=2025-07-01T00:00:00Z` |
| `startDate` | Date | Event start date range (from) | `?startDate=2025-07-01` |
| `endDate` | Date | Event start date range (to) | `?endDate=2025-07-31` |
| `include_deleted` | Boolean | Include tombstones (default false) | `?include_deleted=true` |

### 4.2 NDJSON Structure (Planned)

Each line is a complete JSON-LD document:

```
{"@context":"...","@id":"https://toronto.togather.foundation/events/01J1...","@type":"Event","name":"Jazz Night",...}
{"@context":"...","@id":"https://toronto.togather.foundation/events/01J2...","@type":"Event","name":"Blues Evening",...}
{"@context":"...","@id":"https://toronto.togather.foundation/events/01J3...","@type":"Event","name":"Rock Concert",...}
```

**Processing Guidelines:**
- Each line can be parsed independently
- Parallel processing friendly
- Suitable for streaming ingestion

### 4.3 Compressed Dumps (Planned)

**Format:** Gzipped NDJSON  
**Update Frequency:** Nightly  
**Naming Convention:** `events-{YYYY-MM-DD}.jsonld.gz`

**Example:**
```bash
curl https://toronto.togather.foundation/datasets/events-2025-07-15.jsonld.gz | \
  gunzip | \
  while IFS= read -r line; do
    echo "$line" | jq '.name'
  done
```

---

## 5. Change Feed

**Endpoint:** `GET /api/v1/feeds/changes?since={cursor|timestamp}&limit={n}&action={action}&include_snapshot={bool}`

Returns an ordered list of change entries for synchronization and incremental updates.
This section is the authoritative description of the **wire format**. The behavioural
requirements that make the feed usable — total ordering, opaque cursors, deletes
represented — are stated in
[Core Profile §4.3](./core-profile-v0.2.md#43-change-feed-semantics).

### 5.1 Response Envelope

```json
{
  "cursor": "c2VxXzEwNDg1NzY",
  "changes": [],
  "next_cursor": "",
  "has_more": false
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `cursor` | String | MUST | The position this page started from. For a timestamp or an initial request, the reference node returns its starting sequence cursor. |
| `changes` | Array | MUST | Change entries, ordered by `sequence_number` ascending. May be empty. |
| `next_cursor` | String | MUST | The position after the last returned entry when another page exists. Empty on the final page. |
| `has_more` | Boolean | MUST | Whether another page exists. `true` accompanies a nonempty `next_cursor`. |

Pass a nonempty `next_cursor` as the next request's `since`. An empty
`next_cursor` ends the current walk. The reference node supplies no cursor
after the final page, so a polling client should keep its latest nonempty
cursor and deduplicate replayed changes by their `id`.

### 5.2 Change Entry

Every entry carries these fields. There is no `uri` field and no `tombstone` field;
both appeared in earlier drafts of this contract and were never implemented.

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `id` | String (UUID) | MUST | Identifier of the **change row**, not of the entity. Stable per change; use it to de-duplicate within a page. |
| `event_id` | String (UUID) | MUST | The event's internal UUID. Unique per event, never reused. |
| `event_ulid` | String (ULID) | MUST | The event's ULID. Combined with the node base URL, this is the entity URI: `{base}/events/{event_ulid}`. |
| `action` | String | MUST | `create`, `update`, or `delete`. |
| `changed_at` | String (RFC 3339) | MUST | When the change was recorded. For `create` this is the event row's creation time; for `update` the modification time; for `delete` the tombstone time. |
| `sequence_number` | Integer | MUST | Per-node monotonic sequence. Sole valid ordering key. |
| `changed_fields` | Object or Array | OPTIONAL | See §5.3. Advisory; type varies by action. |
| `snapshot` | Object | OPTIONAL | See §5.4 and §5.5. Only present when requested **and** available. |
| `federation_uri` | String (URI) | OPTIONAL | Origin URI for a federated event. Omitted when the event was minted locally. |
| `license_url` | String (URI) | MUST | Always present. May be an empty string when the event has no recorded licence. |
| `license_status` | String | MUST | Always present. The reference federation feed publishes only `cc0` events. |
| `source_timestamp` | String (RFC 3339) | OPTIONAL | Latest `retrieved_at` across the event's sources. Omitted when no source timestamp is available. |
| `received_timestamp` | String (RFC 3339) | MUST | The **event row's** `created_at`, not the time this change was received. See §5.7. |

Consumers MUST ignore unknown fields per JSON-LD extensibility.

### 5.3 `changed_fields` by action

The field is advisory and its representation is not uniform. Do not feed it to a JSON
Patch implementation.

| Action | Value | Example |
|--------|-------|---------|
| `create` | Empty JSON **object** | `{}` |
| `update` | JSON **array** of bare field names, snake_case, no leading slash | `["name","description"]` |
| `delete` | JSON object with tombstone metadata | `{"deleted_at":"2026-12-02T17:10:00Z","deletion_reason":"duplicate_merged"}` |

Updates track the fields `name`, `description`, `lifecycle_state`, and
`event_status`. An update to other columns produces an empty array. Nested
changes have no path representation.

To compute an exact diff, compare the two snapshots (`@id` plus the fields you care
about). To detect "anything changed", use `changed_at` or `sequence_number`.

### 5.4 `snapshot` by action

`snapshot` is **opt-in**. It is returned only when the request sets
`include_snapshot=true` (see §5.6) and the node has a snapshot recorded for that entry.

| Action | `snapshot` contents when present |
|--------|----------------------------------|
| `create`, `update` | A JSON-LD `Event` object. See §5.5 for which properties are populated. |
| `delete` | A JSON-LD **tombstone** object — not the final event state. |

The delete tombstone has this shape:

```json
{
  "@context": "https://schema.org",
  "@type": "Event",
  "@id": "https://toronto.togather.foundation/events/01HYX5...",
  "name": "Jazz Night",
  "eventStatus": "https://schema.org/EventCancelled",
  "sel:tombstone": true,
  "sel:deletedAt": "2026-12-02T12:10:00-05:00",
  "sel:deletionReason": "duplicate_merged",
  "sel:supersededBy": "https://toronto.togather.foundation/events/01HYX4..."
}
```

`sel:supersededBy` is present only when the deletion was a merge into another event.
`sel:synthetic` is added as `true` when the deleted event was synthetic.

A consumer that wants to handle deletes **does not need** the snapshot: `action` plus
`event_ulid` is sufficient to identify and retire the entity. A consumer that wants the
reason must request snapshots.

### 5.5 Snapshot projection

A snapshot is a **reduced projection** of the event, not the document returned by
`GET /api/v1/events/{ulid}`. The following properties are populated when data exists:

`@context`, `@type`, `@id`, `name`, `description`, `license`, `image`, `url`,
`eventStatus`, `eventAttendanceMode`, `keywords`, `inLanguage`, `isAccessibleForFree`,
`lifecycleState`, `eventDomain`, `sel:synthetic`, `startDate`, `endDate`, `location`.

Notably **absent**:

- `subEvent` — occurrence-level detail exists only on the detail endpoint.
- `organizer`, `offers`, `sameAs`, `eventSchedule` — never populated in a snapshot.
- Occurrence-level `doorTime`, `allDay`, per-occurrence `location` overrides.

**Dates in a snapshot are UTC** (`...Z`). Dates on the detail endpoint are rendered in
the node's local offset (`...-05:00`). Both are valid RFC 3339; a client that compares
or orders them MUST parse them, not compare strings.

### 5.6 Query parameters

| Parameter | Type | Default | Description |
|-----------|------|---------|-------------|
| `since` | String | none | Opaque cursor or RFC 3339 timestamp. A valid timestamp filters on `changed_at >= since`. Other values are interpreted as cursors. |
| `after` | String | none | Legacy alias used when `since` is empty or absent. Prefer `since`. |
| `limit` | Integer | 50 | Page size, 1–200. A value above 200 is a `400`. |
| `action` | String | none | Filter to `create`, `update`, or `delete`. Any other value is a `400`. |
| `include_snapshot` | Boolean | **false** | Attach `snapshot` to entries where one is available. The string `true` enables it; every other value disables it. |

The default of `include_snapshot` is `false`. A client that needs entity bodies MUST
send `include_snapshot=true` explicitly. This is the single most common cause of a
"synchronization succeeded but nothing arrived" report.

### 5.7 Cursor rules

- Cursor MUST be opaque (implementations SHOULD use base64url per RFC 4648 §5).
- Cursor MUST be stable: the same logical position yields the same cursor value.
- Ordering MUST be deterministic on a per-node monotonic sequence (append-only bigint).
- Delete MUST be represented even when tombstone-only.
- Clients MUST treat cursors as opaque strings and MUST NOT parse or construct them.
- An unparseable cursor is a `400`, not an empty page. Do not silently restart from zero.

### 5.8 Known deviations, tracked

One property is known to misbehave and is tracked as a defect rather than
documented as acceptable:

- `received_timestamp` reports the event row's creation time, so for an `update` it can
  precede `changed_at` substantially. Do not sort a feed by it.

### 5.9 Usage example

**Initial fetch, bodies requested:**

```bash
curl "https://toronto.togather.foundation/api/v1/feeds/changes?limit=100&include_snapshot=true"
```

```json
{
  "cursor": "c2VxXzA",
  "changes": [
    {
      "id": "6f1c2b0e-...",
      "event_id": "0b7f4a52-...",
      "event_ulid": "01HYX3KQW7...",
      "action": "create",
      "changed_fields": {},
      "snapshot": {
        "@context": "https://togather.foundation/contexts/sel/v0.1.jsonld",
        "@type": "Event",
        "@id": "https://toronto.togather.foundation/events/01HYX3KQW7...",
        "name": "Jazz Night",
        "startDate": "2026-12-02T00:00:00Z",
        "location": { "@type": "Place", "name": "The Drake Hotel" }
      },
      "changed_at": "2026-12-02T09:14:03Z",
      "sequence_number": 1048576,
      "license_url": "https://creativecommons.org/publicdomain/zero/1.0/",
      "license_status": "cc0",
      "source_timestamp": "2026-12-01T18:02:11Z",
      "received_timestamp": "2026-12-02T09:14:03Z"
    }
  ],
  "next_cursor": "c2VxXzEwNDg1NzY",
  "has_more": true
}
```

**Continue from the last cursor:**

```bash
curl "https://toronto.togather.foundation/api/v1/feeds/changes?since=c2VxXzEwNDg1NzY&limit=100&include_snapshot=true"
```

### 5.10 Federation sync

For the sync algorithm that consumes this feed, see
[federation-v1.md](./federation-v1.md).

---

## 6. Reconciliation Contracts

SEL nodes MAY provide reconciliation endpoints for matching entities to external knowledge graphs (Artsdata, Wikidata, etc.).

### 6.1 Request Contract

```json
{
  "type": "Place|Organization|Person",
  "name": "The Drake Hotel",
  "url": "https://thedrake.ca",
  "limit": 3,
  "properties": [
    { "pid": "schema:addressLocality", "v": "Toronto" },
    { "pid": "schema:postalCode", "v": "M6J" }
  ]
}
```

**Parameters:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `type` | String | MUST | Entity type: `Place`, `Organization`, `Person`, or `Event` |
| `name` | String | MUST | Primary name to match |
| `url` | URI | SHOULD | Official website |
| `limit` | Integer | OPTIONAL | Max candidates to return (default 3) |
| `properties` | Array | OPTIONAL | Additional properties for matching |

**Property Format:**
- `pid`: Property ID (schema.org term)
- `v`: Value

### 6.2 Response Contract

```json
{
  "candidates": [
    {
      "id": "http://kg.artsdata.ca/resource/K12-999",
      "name": "The Drake Hotel",
      "score": 98.5,
      "match": true,
      "type": "Place",
      "properties": {
        "schema:addressLocality": "Toronto",
        "schema:postalCode": "M6J 1M1"
      }
    }
  ],
  "decision": {
    "status": "auto_high",
    "selected_id": "http://kg.artsdata.ca/resource/K12-999",
    "confidence": 0.985
  }
}
```

**Response Fields:**

| Field | Type | Description |
|-------|------|-------------|
| `candidates` | Array | List of potential matches |
| `candidates[].id` | URI | External knowledge graph URI |
| `candidates[].name` | String | Matched entity name |
| `candidates[].score` | Float | Match score (0-100) |
| `candidates[].match` | Boolean | High-confidence match flag |
| `candidates[].type` | String | Entity type |
| `candidates[].properties` | Object | Additional matched properties |
| `decision.status` | String | `auto_high`, `auto_low`, or `reject` |
| `decision.selected_id` | URI | Recommended URI (if auto_high) |
| `decision.confidence` | Float | Confidence score (0-1) |

### 6.3 Confidence Thresholds (MVP Defaults)

| Threshold | Score Range | Action |
|-----------|-------------|--------|
| `auto_high` | >= 95 AND `match=true` | Accept automatically |
| `auto_low` | 80-94 | Store as candidate, require review |
| `reject` | < 80 | No match (cache negative for TTL) |

Thresholds MUST be configurable per entity type.

### 6.4 Minting Rule (Hard Constraint)

> **MUST:** SEL MUST NOT mint an Artsdata ID if reconciliation returns any candidate above `auto_low` unless explicitly overridden by admin with audit trail.

### 6.5 Reconciliation Cache Rules (MVP)

**Cache Key Normalization:**
- `type` lowercased
- `name` trimmed, lowercased, collapse whitespace
- `url` canonicalized (strip query + fragment)
- `addressLocality`, `postalCode` normalized (upper-case, trim)

**TTL Defaults:**
- Positive match: 30 days
- Negative match: 7 days

**Idempotency:** Cache lookups MUST be deterministic for the same normalized key.

### 6.6 Endpoint Location

Implementations SHOULD expose reconciliation at:

**Endpoint:** `POST /api/v1/reconcile/{entity_type}`

**Example:**
```bash
curl -X POST https://toronto.togather.foundation/api/v1/reconcile/places \
  -H "Content-Type: application/json" \
  -d '{
    "type": "Place",
    "name": "The Drake Hotel",
    "properties": [
      {"pid": "schema:addressLocality", "v": "Toronto"}
    ]
  }'
```

---

## 7. Version History

| Version | Date | Notes |
|---------|------|-------|
| 1.0-DRAFT | 2026-02-11 | Updated list response example with typed schema.org objects |
| 1.0-DRAFT | 2026-01-27 | Drafted API contract |
| 1.0-DRAFT | 2025-01-20 | Initial draft |

---

## 8. Related Documents

- **Core Profile:** [core-profile-v0.2.md](./core-profile-v0.2.md) - URI schemes, data models, validation
- **Federation Protocol:** [federation-v1.md](./federation-v1.md) - Sync protocols (§ 4.3-4.4)
- **Knowledge Graph Integration:** [knowledge-graphs.md](./knowledge-graphs.md)

---

**Last Updated:** 2026-01-27
