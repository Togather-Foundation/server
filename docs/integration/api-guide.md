<!-- AGENT:NAV
purpose:~event;api;events;url;https;json;name;source
lines:1418
nav[46]{s,n,name,about}:
53,1366,#SEL API Documentation,~event;api;events;url;json
63,17,##Table of Contents,~event;events;api;authentication;change
80,19,##Overview,~data;api;json;content;detection
84,9,###Key Features,
93,6,###Content Types,
99,52,##OpenAPI Specification,~api;url;node;openapi;catalog
151,39,##Authentication,~api;keys;key;admin;authentication
153,37,###API Keys,
190,45,##Rate Limiting,~bucket;ratelimit;limit;rate;requests
235,298,##Event Submission,~source;event;name;url;https
239,8,###Endpoint,~api;application;authorization;bearer;content
247,188,###Request Body,~https;name;2026;event;comedy
292,20,####Minimal Event,
312,45,####Recommended Event,
357,78,####Full Event Payload,
435,60,###Field Reference,~source;event;url;string;license>Understanding the `source` Field
495,38,###Response,~type;event;http;https;409
533,186,##Event Retrieval,~events;event;public;state;returns
535,101,###List Events,~events;state;date;returns;string>Response;Public visibility;Query Parameters
636,83,###Get Single Event,~events;event;deleted;public;https>Response;Deleted Events
719,200,##Developer Endpoints,~api;dev;developer;keys;key
723,92,###Developer Authentication,~dev;invitation;alice;api;developer>POST /api/v1/dev/logout;POST /api/v1/dev/accept-invitation;POST /api/v1/dev/login
815,91,###API Key Management,~api;keys;key;dev;json>DELETE /api/v1/dev/api-keys/{id};GET /api/v1/dev/api-keys;POST /api/v1/dev/api-keys
906,13,###Developer Portal Routes,~dev;developer;accept;api;dashboard
919,82,##Change Feed,~event;cursor;events;feed;public
928,7,###Why use the change feed instead of GET /api/v1/events?,
935,18,###Daily-sync pattern,
953,9,###Query parameters,
962,30,###Public visibility,
992,9,###Response shape,
1001,6,##Idempotency,~idempotency;creating;duplicates;header;key
1007,106,##Duplicate Detection,~source;name;event;events;night
1011,20,###1. Source URL Detection,
1031,15,###2. Source-Based Detection with External IDs,
1046,31,###3. Content Hash Detection,
1077,22,###4. Handling 409 Responses,
1099,14,###5. Disambiguation,
1113,87,##Error Handling,~events;error;json;api;detail
1122,12,###Error Response Format,
1134,66,###Common Errors,~events;conflict;detail;https;invalid>401 Unauthorized;429 Too Many Requests;409 Conflict;400 Bad Request
1200,197,##Examples,~event;response;url;2026;data
1202,48,###Example 1: Minimal Scraper,~response;event;json;api;await
1250,64,###Example 2: Scraper with Idempotency,~event;url;data;key;idempotency
1314,41,###Example 3: Batch Submission with Rate Limiting,~results;event;print;created;duplicates
1355,42,###Example 4: Recurring Event with Multiple Occurrences,~2026;startdate;toronto;america;enddate
1397,22,##See Also,~foundation;togather;contributors;issues;security
-->

# SEL API Documentation

**Version:** 0.1.0  
**Base URL:** Use the address of your Togather node. Toronto staging at
`https://staging.toronto.togather.foundation` is public for early alpha
testing. It contains real event data whose accuracy is not guaranteed.
Togather has no production server yet.

---

## Table of Contents

1. [Overview](#overview)
2. [OpenAPI Specification](#openapi-specification)
3. [Authentication](#authentication)
4. [Rate Limiting](#rate-limiting)
5. [Event Submission (POST /api/v1/events)](#event-submission)
6. [Event Retrieval (GET /api/v1/events)](#event-retrieval)
7. [Developer Endpoints](#developer-endpoints)
8. [Change Feed (Polling for New Events)](#change-feed-polling-for-new-events)
9. [Idempotency](#idempotency)
10. [Duplicate Detection](#duplicate-detection)
11. [Error Handling](#error-handling)
12. [Examples](#examples)

---

## Overview

The SEL API provides endpoints for submitting, retrieving, and managing cultural event data. The API follows RESTful principles and uses JSON-LD for all payloads, based on Schema.org vocabulary.

### Key Features

- **JSON-LD Native**: All data uses Schema.org vocabulary with linked data semantics
- **Duplicate Detection**: Automatic detection via source tracking and content hashing
- **Idempotency**: Safe retries using `Idempotency-Key` header
- **Provenance Tracking**: Full source attribution for all submitted data
- **Auto-Review**: Intelligent triage based on data completeness
- **Rate Limited**: A per-IP quota protects service availability

### Content Types

The API returns JSON or JSON-LD via the `Accept` header. Dereferenceable entity pages (under `/events/{id}`, `/places/{id}`, `/organizations/{id}`) support HTML (and may support Turtle) but those are **public pages**, not `/api/v1/*` endpoints.

---

## OpenAPI Specification

The node serves its complete OpenAPI 3.1 specification at `/api/v1/openapi.json`
(`application/json`) and `/api/v1/openapi.yaml` (`application/x-yaml`). Both set
`servers[0].url` to the node's configured `SERVER_BASE_URL` (default
`http://localhost:8080`). Operation paths already contain the `/api/v1`
prefix on versioned endpoints.

The homepage advertises `/.well-known/api-catalog` with `rel=api-catalog`.
The [RFC 9727](https://www.rfc-editor.org/info/rfc9727) catalog serves
`application/linkset+json` and its RFC 9727 profile. A HEAD request returns the
canonical catalog URL in a `Link` header with `rel=api-catalog`. Follow the `item` link
to the public event collection. That entry's `service-desc` links point to
both OpenAPI formats, and its `service-doc` link points to `/api/docs`.
API responses also advertise the JSON specification via a `service-desc`
Link header.

Use the URL of the node you want to query. This example uses a local node.

```bash
NODE_URL=http://localhost:8080
curl -fsS "$NODE_URL/.well-known/api-catalog" | jq .
curl -fsS "$NODE_URL/api/v1/openapi.json" | jq '.servers'
curl -fsS "$NODE_URL/api/v1/events?limit=1" | jq '.items'
```

The same node serves the JavaScript-free quickstart at `/api/docs` and the
interactive Scalar reference at `/api/docs/reference`. The homepage and
quickstart default to `text/html; charset=utf-8` and return
`text/markdown; charset=utf-8` with an explicit `Accept: text/markdown`.
Both emit `Vary: Accept` and advertise their Markdown URL in a `Link` header.
Request `/index.md` or `/api/docs.md` directly for Markdown. The agent
documentation index at `/llms.txt` is served as `text/plain; charset=utf-8`.

The OpenAPI spec provides:
- Complete endpoint documentation with request/response schemas
- Authentication requirements for each endpoint
- Rate limiting information
- Pagination patterns
- Error response formats
- Example requests and responses

**Using the Specification:**
- Import into **Postman** or **Insomnia** for API testing
- Generate client libraries with **OpenAPI Generator**
- Validate API contracts in CI/CD pipelines
- Auto-generate documentation with **ReDoc** or **Swagger UI**

**Source:** The canonical YAML at `docs/api/openapi.yaml` has a relative server URL. A running node supplies its configured URL when it serves the document.

---

## Authentication

### API Keys

Most write operations require authentication via API key.

**Header:**
```http
Authorization: Bearer your-api-key-here
```

**Obtaining an API Key:**

**For Developers (Self-Service):**

1. Request an invitation from an admin or contact [info@togather.foundation](mailto:info@togather.foundation)
2. Accept the invitation via email and set your password
3. Log in to the developer portal at `/dev/login` on your node
4. Navigate to API Keys and create a new key
5. Copy the key immediately (shown only once)

See [Developer Self-Service](authentication.md#developer-self-service) for complete details.

**For Administrators:**

API keys are created by administrators via the admin interface:

1. Login to admin dashboard: `POST /api/v1/admin/login`
2. Create API key: `POST /api/v1/admin/api-keys`
3. Keys are returned once at creation - store securely

**Security:**
- API keys are hashed with bcrypt before storage
- Keys should be treated as secrets (like passwords)
- Use environment variables, never commit to version control
- Rotate keys periodically

---

## Rate Limiting

The server checks a shared token bucket per client IP before authentication.
Anonymous reads, authenticated requests, and failed authentication attempts all
use the same IP's budget. By default the bucket holds 60 tokens and refills one
token per second. Operators can change the capacity and per-minute refill rate
with `RATE_LIMIT_PUBLIC` or set it to `0` to disable the bucket.

Metered REST responses include the quota snapshot.

| Header | Meaning |
|--------|---------|
| `X-RateLimit-Limit` | Maximum tokens the bucket holds |
| `X-RateLimit-Remaining` | Whole tokens available immediately after the request is admitted or denied |
| `X-RateLimit-Reset` | Unix seconds when the bucket would be full with no further requests, rounded up |

An exhausted bucket returns `429 Too Many Requests` with
`Content-Type: application/problem+json`. Use `Retry-After` to wait for the next
token. Its value is rounded up to whole seconds and assumes no intervening
requests use that token. Tokens refill continuously. `X-RateLimit-Reset` is the
time to a full bucket.

```http
HTTP/1.1 429 Too Many Requests
Content-Type: application/problem+json
X-RateLimit-Limit: 60
X-RateLimit-Remaining: 0
X-RateLimit-Reset: 1800000060
Retry-After: 1

{
  "type": "https://sel.events/problems/rate-limit-exceeded",
  "title": "Rate limit exceeded",
  "status": 429,
  "detail": "The request quota is exhausted. Retry after the delay in the Retry-After header.",
  "instance": "/api/v1/events"
}
```

Browser clients can read these headers where allowed by the node's CORS policy.
Browser preflights, health probes, and disabled buckets omit quota headers.
URL submissions also have a separate daily quota.

---

## Event Submission

Submit events to the SEL via `POST /api/v1/events`.

### Endpoint

```http
POST /api/v1/events
Content-Type: application/json
Authorization: Bearer your-api-key-here
```

### Request Body

The request body should be a JSON-LD object representing a Schema.org Event.

Timed dates use RFC 3339. A bare `YYYY-MM-DD` start date is an all-day
event in the event or node time zone. Historic events are accepted for
archival ingestion. A reversed end and start produces a warning. Ingest routes these submissions to review and can correct likely time-zone
mistakes beforehand.

A single-occurrence submission can reference an existing local venue with
`location.@id` set to its canonical place URL. When an address includes a
region, the boundary check accepts equivalent names and codes such as
`Ontario` and `ON`. Supply the event or source licence and credit when
applicable.

Submissions can be held for review. The low-confidence check considers missing
descriptions, missing images when images are required, far-future dates and
inferred years. The node can configure the review threshold with
`VALIDATION_REVIEW_CONFIDENCE_THRESHOLD` (default `0.6`). Warnings for missing
descriptions and reversed dates can also trigger review independently.

A start beyond `VALIDATION_MAX_FUTURE_DAYS` (default 730) triggers
`too_far_future`. Ingest checks every explicit occurrence start, or the
top-level start if there are no explicit occurrences. All-day starts use
local calendar days in the occurrence or node time zone. Timed starts use
elapsed time. If the source omits the year, set `yearWasInferred` on the
standalone event or on each applicable occurrence in an explicit schedule.
An inferred start beyond `VALIDATION_AMBIGUOUS_DATE_MAX_FUTURE_DAYS` (default
60) triggers `ambiguous_year_far_future`. Each warning code appears once per
event.

For example, these all-day sessions supply the entire schedule. The source
gave an explicit year for the first date and omitted the year for the second.

```json
{
  "name": "Open Studio Weekend",
  "location": {"name": "The Cameron House", "addressLocality": "Toronto"},
  "occurrences": [
    {"startDate": "2026-05-02", "timezone": "America/Toronto"},
    {"startDate": "2026-05-03", "timezone": "America/Toronto", "yearWasInferred": true}
  ]
}
```

#### Minimal Event (Simplest Scraper Submission)

A small scraper submission with source provenance:

```json
{
  "name": "Comedy Night at The Tranzac",
  "startDate": "2026-02-15T20:00:00-05:00",
  "location": {
    "name": "The Tranzac"
  },
  "source": {
    "url": "https://thetranzac.com/events/comedy-night",
    "eventId": "comedy-night-2026-02-15"
  }
}
```

Use the source URL and a stable external event ID together. Submitting the same pair again lets the server identify the existing event.

#### Recommended Event

For better data quality, include these additional fields:

```json
{
  "name": "Comedy Night at The Tranzac",
  "description": "Join us for an evening of stand-up comedy featuring local Toronto comedians.",
  "startDate": "2026-02-15T20:00:00-05:00",
  "endDate": "2026-02-15T23:00:00-05:00",
  "doorTime": "2026-02-15T19:30:00-05:00",
  
  "location": {
    "name": "The Tranzac",
    "streetAddress": "292 Brunswick Ave",
    "addressLocality": "Toronto",
    "addressRegion": "ON",
    "postalCode": "M5S 2M7",
    "addressCountry": "CA"
  },
  
  "organizer": {
    "name": "Toronto Comedy Collective"
  },
  
  "image": "https://example.com/comedy-night-poster.jpg",
  "url": "https://thetranzac.com/events/comedy-night",
  "keywords": ["comedy", "standup", "entertainment"],
  
  "isAccessibleForFree": false,
  "offers": {
    "price": "15.00",
    "priceCurrency": "CAD",
    "url": "https://thetranzac.com/tickets/comedy-night"
  },
  
  "license": "https://creativecommons.org/publicdomain/zero/1.0/",
  
  "source": {
    "url": "https://thetranzac.com/events/comedy-night",
    "name": "Tranzac Events Scraper"
  }
}
```

#### Full Event Payload

All supported fields:

```json
{
  "name": "Event Name",
  "description": "Full event description with HTML is preserved",
  "startDate": "2026-02-15T20:00:00-05:00",
  "endDate": "2026-02-15T23:00:00-05:00",
  "doorTime": "2026-02-15T19:30:00-05:00",
  
  "location": {
    "@id": "https://staging.toronto.togather.foundation/places/01ABC...",
    "name": "Venue Name",
    "streetAddress": "123 Main St",
    "addressLocality": "Toronto",
    "addressRegion": "ON",
    "postalCode": "M5A 1A1",
    "addressCountry": "CA",
    "latitude": 43.6532,
    "longitude": -79.3832
  },
  
  "virtualLocation": {
    "@type": "VirtualLocation",
    "url": "https://zoom.us/j/123456789",
    "name": "Zoom Meeting Room"
  },
  
  "organizer": {
    "@id": "https://staging.toronto.togather.foundation/organizations/01XYZ...",
    "name": "Organizer Name",
    "url": "https://organizer.com"
  },
  
  "image": "https://example.com/event-poster.jpg",
  "url": "https://example.com/events/123",
  "keywords": ["arts", "music", "jazz"],
  "inLanguage": ["en", "fr"],
  
  "isAccessibleForFree": false,
  "offers": {
    "url": "https://example.com/tickets",
    "price": "25.00",
    "priceCurrency": "CAD"
  },
  
  "sameAs": [
    "http://kg.artsdata.ca/resource/K12-345",
    "https://www.wikidata.org/wiki/Q123456"
  ],
  
  "license": "https://creativecommons.org/publicdomain/zero/1.0/",
  
  "source": {
    "url": "https://source-site.com/events/123",
    "eventId": "evt-123",
    "name": "Source Site Events Scraper",
    "license": "CC0"
  },
  
  "occurrences": [
    {
      "startDate": "2026-02-15T20:00:00-05:00",
      "endDate": "2026-02-15T23:00:00-05:00",
      "timezone": "America/Toronto",
      "doorTime": "2026-02-15T19:30:00-05:00"
    },
    {
      "startDate": "2026-02-22T20:00:00-05:00",
      "endDate": "2026-02-22T23:00:00-05:00",
      "timezone": "America/Toronto"
    }
  ]
}
```

### Field Reference

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `name` | string | **Yes** | Event name (max 500 chars) |
| `startDate` | string | Unless `occurrences` supplies the schedule | RFC 3339 date-time or all-day `YYYY-MM-DD` |
| `occurrences` | array | Unless `startDate` supplies the schedule | Explicit schedule entries, each with its own `startDate` |
| `location` or `virtualLocation` | object | Usually | Physical or virtual venue. Occurrences can supply their own venues, and a physical venue can be withheld until registration. |
| `description` | string | No | Event description (max 10,000 chars, HTML preserved) |
| `endDate` | string | No | RFC 3339 date-time or all-day `YYYY-MM-DD`. Reversed dates trigger a warning and review. |
| `doorTime` | ISO 8601 | No | Door opening time |
| `organizer` | object | No | Organizing entity |
| `image` | URL | No | Event poster/image (HTTPS recommended) |
| `url` | URL | No | Public event webpage |
| `keywords` | array | No | Descriptive keywords for search/discovery |
| `inLanguage` | array | No | Language codes (e.g., `["en", "fr"]`) |
| `isAccessibleForFree` | boolean | No | Whether event is free |
| `offers` | object | No | Ticket pricing information |
| `sameAs` | array | No | URIs to equivalent entities (Artsdata, Wikidata, etc.) |
| `license` | string | No | License ID or canonical URL. Supports CC0 1.0, CC BY 4.0, and the Open Government Licence – Toronto. Defaults to CC0 when the submission and registered source policy provide no applicable terms. |
| `attributionText` | string | No | Credit and applicable notices provided by the licensor. |
| `attributionURL` | string | No | HTTP(S) link to the credited source. |
| `source` | object | No | Provenance information (**recommended for scrapers**) |
| `source.url` | string | No | URL where event was found (used for duplicate detection) |
| `source.eventId` | string | Required with `source.url` | Stable event ID within the source |
| `source.name` | string | No | Human-readable scraper/source name |
| `source.license` | string | No | License for scraped content (if different from event license) |
| `occurrences` | array | No | Multiple date/time instances for recurring events |

The response properties `sel:licenseStatus` and `sel:attributions` describe
the published record. Submit `license`, `attributionText`, and
`attributionURL` at the event or source level when ingesting a contribution.
Submissions with a response status other than `cc0`, or a nonempty
projected contribution array, return a validation error.

Ingestion can inherit supported license and credit from the registered feed or
API-key source when the submission omits them. Conflicting explicit source
terms return a validation error. To change a feed policy, use the source
registry workflow described in the [scraper guide](scraper.md).

#### Understanding the `source` Field

The `source` object provides **provenance tracking** - it records where the event data came from:

- **`source.url`** (recommended): The URL you scraped. This is the most important field for scrapers:
  - Used with `source.eventId` to identify repeat submissions
  - Stored for provenance: users can see where data originated
  - Example: `"https://thetranzac.com/events/comedy-night"`

- **`source.eventId`** (required with `source.url`): Use the publisher's event ID
  if available. Otherwise derive an ID that stays the same when you scrape the
  same event again. The source URL and event ID together identify the event.

- **`source.name`** (optional): Human-readable identifier for your scraper
  - Example: `"Tranzac Events Scraper"` or `"Toronto Arts Crawler"`

- **`source.license`** (optional): License of the scraped content if different from the event license

For provenance and duplicate tracking, provide both `source.url` and `source.eventId`.

### Response

**Success (201 Created):**

```http
HTTP/1.1 201 Created
Content-Type: application/ld+json

{
  "@context": "https://schema.org",
  "@type": "Event",
  "@id": "https://staging.toronto.togather.foundation/events/01KG123ABC...",
  "name": "Comedy Night at The Tranzac",
  "location": {
    "@type": "Place",
    "name": "The Tranzac"
  }
}
```

**Duplicate Detected (409 Conflict):**

```http
HTTP/1.1 409 Conflict
Content-Type: application/ld+json

{
  "@context": "https://schema.org",
  "@type": "Event",
  "@id": "https://staging.toronto.togather.foundation/events/01KG123ABC...",
  "name": "Comedy Night at The Tranzac"
}
```

Note: A 409 response includes the existing event's details. This is NOT an error - it means the event was already in the system.

---

## Event Retrieval

### List Events

Get a paginated list of events.

```http
GET /api/v1/events
```

The public events, places, and organizations lists accept `include_total=true`.
For example, `GET /api/v1/events?city=Toronto&limit=10&include_total=true` returns
up to ten items alongside the exact number of matching public events. The count
includes zero and ignores the cursor and page size. The page membership and
count share a database snapshot. Counts may change between requests, so request
the count only on the pages where you need it to avoid extra database work.
The alternate `GET /events` URL also supports the flag with
`Accept: application/ld+json` or `Accept: application/json`.

#### Query Parameters

| Parameter | Type | Description |
|-----------|------|-------------|
| `limit` | integer | Number of results (default: 50, max: 200) |
| `include_total` | boolean | Set to `true` to include the exact count matching the filters before pagination (default `false`). |
| `after` | string | Cursor for pagination (`cursor` is accepted as an alias) |
| `startDate` | ISO 8601 date | Filter events starting on or after this date. Defaults to today when neither date is supplied. |
| `endDate` | ISO 8601 date | Filter events starting on or before this date (inclusive of the entire endDate day) |
| `city` | string | Selects the node's geographic scope. A city in `configs/boundary.yaml` matches the whole node, and a city outside it matches nothing. On the Toronto node, `city=Toronto` can include events in other configured municipalities such as Mississauga. The parameter is ignored if the node configures no localities. |
| `region` | string | Requested region/state, interpreted against the node's configured regions the same way as `city`; ignored when the node configures no regions. |
| `venueId` | ULID | Filter by specific venue |
| `organizerId` | ULID | Filter by specific organizer |
| `state` | string | Filter by lifecycle state: `draft`, `published`, `postponed`, `rescheduled`, `sold_out`, `cancelled`, `completed`. Public endpoints intersect this with the public allowlist, so `state=draft` returns an empty list. |
| `q` | string | All search terms must appear as whole words across the name and description, in any order. `search` is an alias. |
| `keywords` | string | Comma-separated keywords |
| `domain` | string | Event domain: `arts`, `music`, `culture`, `sports`, `community`, `education`, `general` |
| `near_lat` | number | Finite WGS84 latitude [-90, 90]; requires `near_lon`; zero is valid |
| `near_lon` | number | Finite WGS84 longitude [-180, 180]; requires `near_lat`; zero is valid |
| `radius` | number | Optional positive finite radius in kilometres; defaults to `EVENTS_DEFAULT_RADIUS_KM` (10), capped at `EVENTS_MAX_RADIUS_KM` (100) |
| `context` | string | JSON-LD context emission mode: `item` (default) or `document`. Use `context=document` to emit a single top-level `@context` scoping all items instead of a full `@context` block per item — roughly halves list response size for clients with fixed output budgets. |

Send a single query such as `q=knitting+crochet` to find “Knitting and Crochet
Circle,” or combine `q=AI+art` with `venueId` or a radius. English stemming
matches inflections such as `knit`, `knits`, and `knitting`. Common stop words
such as “the” are ignored. A nonblank query containing only stop words or
punctuation returns no results. PostgreSQL bounds text searches to 5000 ms by
default (`EVENTS_SEARCH_TIMEOUT_MS`). If a search times out, the API returns
HTTP 503 with problem type `https://sel.events/problems/event-search-timeout`.

Proximity narrows the event inventory of this node; it does not search other
nodes. Supply both coordinates; a radius without both coordinates is invalid.
Results remain chronological by the earliest occurrence matching both
date and proximity filters and use the existing cursor. An occurrence without
coordinates on its effective venue cannot match. An occurrence venue overrides
the primary venue; when none is set, the primary venue is used. Venue
coordinate coverage is incomplete. No distance is returned or used for sorting.

> Parameter names above are canonical. Most multiword names use camelCase,
> but proximity coordinates use `near_lat` and `near_lon`; REST does not accept
> `nearLat` or `nearLon` (those aliases are supported by the MCP events tool). Legacy aliases
> (`start_date`, `end_date`, `venue_id`, `organizer_id`, `lifecycle_state`,
> `event_domain`, `search`) are still accepted, but each one adds an entry to the
> response `warnings` array. Use the canonical names. Unknown parameters are
> also reported in `warnings` and do not filter the results.

#### Response

```json
{
  "items": [
    {
      "@context": "https://schema.org",
      "@type": "Event",
      "@id": "https://staging.toronto.togather.foundation/events/01KG...",
      "name": "Comedy Night at The Tranzac",
      "startDate": "2026-02-15T20:00:00-05:00",
      "location": "https://staging.toronto.togather.foundation/places/01KH..."
    }
  ],
  "next_cursor": "MTczODg5MTIwMDAwMDowMUtHMTIzQUJD"
}
```

#### Public visibility

Anonymous readers only ever see publicly visible events. The allowlist is every
lifecycle state except the system-only ones:

| Lifecycle state | Public list / detail / ICS / HTML / MCP | Notes |
|---|---|---|
| `published` | ✅ visible | Normal state |
| `postponed` | ✅ visible | Dates may be TBD |
| `rescheduled` | ✅ visible | |
| `sold_out` | ✅ visible | |
| `cancelled` | ✅ visible | Kept so consumers learn of cancellations |
| `completed` | ✅ visible | Kept for history |
| `draft` | ❌ hidden | Admin-only; detail returns `404` (no existence leak) |
| `pending_review` | ❌ hidden | Review queue / system state; detail returns `404` (no existence leak) |
| `deleted` | ❌ hidden | Returns `410 Gone` with a tombstone if the event was publicly visible before deletion; `404` if it never was |

`GET /api/v1/admin/events` (admin-authenticated) remains unfiltered by the
public allowlist and returns every non-deleted lifecycle state.

### Get Single Event

Retrieve a specific event by ULID.

```http
GET /api/v1/events/{ulid}
Accept: application/ld+json
```

`draft` and `pending_review` events return `404 Not Found` (their existence is
not disclosed). Deleted events that were publicly visible before deletion return
`410 Gone` with a tombstone. Deleted events that were never public — including
submissions rejected from the review queue — return `404 Not Found`, so a
non-public event's existence is never leaked (see below).

#### Response

```json
{
  "@context": "https://schema.org",
  "@type": "Event",
  "@id": "https://staging.toronto.togather.foundation/events/01KG...",
  "name": "Comedy Night at The Tranzac",
  "description": "Join us for an evening of stand-up comedy...",
  "startDate": "2026-02-15T20:00:00-05:00",
  "endDate": "2026-02-15T23:00:00-05:00",
  "location": {
    "@type": "Place",
    "@id": "https://staging.toronto.togather.foundation/places/01KH...",
    "name": "The Tranzac",
    "address": {
      "@type": "PostalAddress",
      "streetAddress": "292 Brunswick Ave",
      "addressLocality": "Toronto",
      "addressRegion": "ON",
      "postalCode": "M5S 2M7",
      "addressCountry": "CA"
    }
  }
}
```

#### Deleted Events

If an event was publicly visible and has since been deleted, the endpoint returns
a tombstone:

```http
HTTP/1.1 410 Gone
Content-Type: application/ld+json

{
  "@context": "https://schema.org",
  "@type": "Event",
  "@id": "https://staging.toronto.togather.foundation/events/01KG...",
  "sel:tombstone": true,
  "sel:deletedAt": "2026-01-15T10:30:00Z"
}
```

If the deleted event was **never** publicly visible (it stayed in `draft` or
`pending_review` and was rejected, retired by consolidation, or otherwise
soft-deleted), the endpoint returns `404 Not Found` with no tombstone body. This
applies to every anonymous surface — JSON detail, ICS, HTML/Turtle/JSON-LD pages,
and MCP `events{id}` — and matches the change feed, which only publishes delete
rows for previously-public events.

Prior visibility is the persisted `events.first_published_at` signal, maintained by
the `trg_events_first_published_at` trigger on every insert and lifecycle change
(NULL means the event was never public). It is written once, never cleared on
unpublish, and is what gates both the 410 tombstone and the change-feed delete
row. The one-time backfill in migration `000055` derives it from
`MIN(changed_at)` over `event_changes` snapshots whose `lifecycle_state` was
public. Rows already deleted before the backfill with no recorded public history
keep `first_published_at` NULL and stay 404 (and produce no change-feed delete
row). A legacy row still in a public state is stamped from `created_at` when it
next leaves a public state, so a legacy published-then-deleted event returns 410.

For bulk imports or direct SQL restores, see
[Bulk imports and restores](../operations/data-imports.md) to preserve this signal.

---

## Developer Endpoints

Developers can manage their own API keys through self-service endpoints. All developer endpoints require authentication via developer JWT (obtained through login or invitation acceptance).

### Developer Authentication

#### POST /api/v1/dev/login

Authenticate with email and password.

**Request:**
```bash
curl -X POST "$TOGATHER_URL/api/v1/dev/login" \
     -H "Content-Type: application/json" \
     -d '{
       "email": "alice@example.com",
       "password": "secure_password"
     }'
```

**Response (200):**
```json
{
  "token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...",
  "expires_at": "2026-02-13T12:00:00Z",
  "developer": {
    "id": "uuid",
    "email": "alice@example.com",
    "name": "Alice"
  }
}
```

Sets `dev_auth_token` HttpOnly cookie for browser sessions.

**Error (401):**
```json
{
  "type": "https://sel.events/problems/unauthorized",
  "title": "Unauthorized",
  "status": 401,
  "detail": "Invalid email or password"
}
```

**Rate Limit:** The [shared per-IP quota](#rate-limiting) applies before authentication.

#### POST /api/v1/dev/logout

Clear the developer session cookie.

**Request:**
```bash
curl -X POST "$TOGATHER_URL/api/v1/dev/logout" \
     -H "Authorization: Bearer $DEVELOPER_JWT"
```

**Response:** 204 No Content

#### POST /api/v1/dev/accept-invitation

Accept an invitation and create a developer account.

**Request:**
```bash
curl -X POST "$TOGATHER_URL/api/v1/dev/accept-invitation" \
     -H "Content-Type: application/json" \
     -d '{
       "token": "invitation-token-from-email",
       "name": "Alice",
       "password": "secure_password"
     }'
```

**Response (200):**
```json
{
  "token": "eyJhbGciOi...",
  "developer": {
    "id": "uuid",
    "email": "alice@example.com",
    "name": "Alice"
  }
}
```

**Error (400):**
```json
{
  "type": "https://sel.events/problems/invitation-invalid",
  "title": "Invalid invitation",
  "status": 400,
  "detail": "Invitation token has expired or is invalid"
}
```

### API Key Management

#### GET /api/v1/dev/api-keys

List all API keys owned by the authenticated developer.

**Request:**
```bash
curl "$TOGATHER_URL/api/v1/dev/api-keys" \
     -H "Authorization: Bearer $DEVELOPER_JWT"
```

**Response (200):**
```json
{
  "items": [
    {
      "id": "uuid",
      "name": "My Event Scraper",
      "prefix": "01KGJZ40",
      "role": "agent",
      "is_active": true,
      "created_at": "2026-02-12T12:00:00Z",
      "last_used_at": "2026-02-12T15:30:00Z"
    }
  ],
  "max_keys": 5,
  "key_count": 1
}
```

**Note:** Full API keys are never returned in list operations, only the prefix.

#### POST /api/v1/dev/api-keys

Create a new API key.

**Request:**
```bash
curl -X POST "$TOGATHER_URL/api/v1/dev/api-keys" \
     -H "Authorization: Bearer $DEVELOPER_JWT" \
     -H "Content-Type: application/json" \
     -d '{"name": "My Event Scraper"}'
```

**Response (201):**
```json
{
  "id": "uuid",
  "name": "My Event Scraper",
  "prefix": "01KGJZ40",
  "key": "01KGJZ40ZG0WQ5SQKCKA6VEH79wKp8mN3vL9xR2qT4yB6nC5dE8fG",
  "role": "agent",
  "created_at": "2026-02-12T12:00:00Z"
}
```

**⚠️ IMPORTANT:** The `key` field is returned only once. Store it securely.

**Error (409) - Max Keys Exceeded:**
```json
{
  "type": "https://sel.events/problems/max-keys-exceeded",
  "title": "Maximum API keys exceeded",
  "status": 409,
  "detail": "You have reached your maximum of 5 API keys. Revoke an existing key or contact an admin to increase your limit."
}
```

#### DELETE /api/v1/dev/api-keys/{id}

Revoke an API key.

**Request:**
```bash
curl -X DELETE "$TOGATHER_URL/api/v1/dev/api-keys/$KEY_ID" \
     -H "Authorization: Bearer $DEVELOPER_JWT"
```

**Response:** 204 No Content

**Error (404):**
```json
{
  "type": "https://sel.events/problems/key-not-found",
  "title": "API key not found",
  "status": 404,
  "detail": "API key not found or does not belong to you"
}
```

### Developer Portal Routes

The developer portal provides a web interface for key management:

| Route | Description | Auth Required |
|-------|-------------|---------------|
| `/dev/login` | Login page with email/password | No |
| `/dev/accept-invitation` | Accept invitation and set password | No (token in URL) |
| `/dev/dashboard` | Developer dashboard with usage overview | Yes |
| `/dev/api-keys` | Manage API keys (create, list, revoke) | Yes |

---

## Change Feed (Polling for New Events)

The change feed is the recommended way for curator agents and integrators to discover
events that have been added or updated since a previous check.

**Endpoint:** `GET /api/v1/feeds/changes`  
**Auth:** None required (public endpoint)  
**Ordered by:** Ingestion sequence number (stable, monotonic)

### Why use the change feed instead of GET /api/v1/events?

The events list is sorted by `startDate`, so new events can appear anywhere in the
list. Polling the events list requires maintaining a seen-set of ULIDs and paging
through the full result set on every check. The change feed is ordered by ingestion sequence, so a cursor can resume the
walk without rescanning the event list.

### Daily-sync pattern

**First run — bootstrap with a timestamp:**
```bash
curl 'https://<node>/api/v1/feeds/changes?since=2026-06-01T00:00:00Z&include_snapshot=true&limit=200'
```

**Store `next_cursor` from the response** (e.g. `"c2VxXzQyNDc"`).

**Subsequent runs — pass the cursor:**
```bash
curl 'https://<node>/api/v1/feeds/changes?since=<next_cursor>&include_snapshot=true&limit=200'
```

When `has_more` is false, the current walk is complete and `next_cursor` is
empty. Persist the last nonempty cursor for the next run and deduplicate
replayed changes by their `id`.

### Query parameters

| Parameter | Description |
|-----------|-------------|
| `since` | ISO 8601 timestamp (bootstrap) **or** opaque cursor from `next_cursor` (subsequent polls). Cursors are sequence-based and never expire. |
| `action` | Filter by `create`, `update`, or `delete`. Omit to receive all change types. |
| `include_snapshot` | `true` requests a JSON-LD event projection or a tombstone. Snapshots are only attached to create/update rows recorded while the event was publicly visible and whose event is still public (rows with no recorded lifecycle fall back to the current event state); delete rows carry a tombstone payload only for previously-public events. Safe for anonymous consumers. |
| `limit` | 1–200, default 50. |

### Public visibility

The change feed is an unconditional public feed. `draft` and `pending_review`
changes are omitted entirely. A delete row is exposed only if the event was
publicly visible before that deletion: `events.first_published_at` must be set and
must not be later than the delete row's `changed_at`. Tombstones for submissions
that never left `draft`/`pending_review` are not published, and an earlier
never-public delete row stays hidden if the event is republished later. A deleted
event's `create`/`update` rows are omitted, but its `delete` row is retained so
consumers observe tombstones (Core Profile v0.2 §4.3). Snapshots are only attached
to create/update rows that were recorded while the event was publicly visible and
whose event is still public (rows with no recorded lifecycle fall back to the
current event state); delete rows carry a tombstone payload only for
previously-public events.

An event first recorded while `draft`/`pending_review` may therefore first appear
as an `update` (or `delete`) rather than `create`; consumers that need a canonical
creation record should fetch `GET /api/v1/events/{ulid}`, or use
`include_snapshot=true`, which carries the published snapshot projection on the
approval `update`. A submission rejected before it was ever public has no public feed rows
at all, and its detail/ICS/HTML/MCP reads return `404` rather than `410`.

**Unpublishing is not a deletion.** Unpublishing (transitioning to `draft`)
withdraws the event's create/update rows from the feed and emits no delete row.
Consumers holding a copy must re-fetch `GET /api/v1/events/{ulid}` and treat
`404` as withdrawal.

Filtering happens before `ORDER BY sequence_number`, so cursor ordering and
`next_cursor` paging are unaffected — you simply skip hidden rows.

### Response shape

The feed envelope includes `cursor`, `changes`, `next_cursor`, and `has_more`.
The response fields and snapshot projection are documented in
[API Contract v1 §5](../interop/api-contract-v1.md#5-change-feed).
Fetch the event detail endpoint for the full resource.

---

## Idempotency

To safely retry requests without creating duplicates, use the optional `Idempotency-Key` header.

---

## Duplicate Detection

SEL automatically detects duplicate events using multiple strategies:

### 1. Source URL Detection (Simplest for Scrapers)

When you provide `source.url`, include a stable `source.eventId`. The server
uses the pair to identify repeat submissions.

```json
{
  "name": "Comedy Night",
  "startDate": "2026-02-15T20:00:00-05:00",
  "location": { "name": "The Tranzac" },
  "source": {
    "url": "https://thetranzac.com/events/comedy-night",
    "eventId": "comedy-night-2026-02-15"
  }
}
```

A repeat submission identified as a duplicate returns HTTP `409 Conflict`
with the existing event ID.

### 2. Source-Based Detection with External IDs (Advanced)

For a feed that publishes many events, use the same feed URL for the source and
each publisher-assigned event ID to distinguish its events.

```json
{
  "source": {
    "url": "https://example.org/calendar",
    "eventId": "evt-123",
    "name": "Community Calendar"
  }
}
```

### 3. Content Hash Detection (Cross-Source)

Even if sources differ, events with the same:
- Event name (normalized, case-insensitive)
- Venue name  
- Start date/time

...are detected as duplicates.

**Example:**

```json
// Scraper A submits:
{
  "name": "Jazz Night",
  "startDate": "2026-02-15T20:00:00-05:00",
  "location": { "name": "Massey Hall" },
  "source": { "url": "https://source-a.com/events/123" }
}

// Scraper B submits (different source):
{
  "name": "Jazz Night",  // Same name
  "startDate": "2026-02-15T20:00:00-05:00",  // Same time
  "location": { "name": "Massey Hall" },  // Same venue
  "source": { "url": "https://source-b.com/event/jazz-night" }  // Different URL!
}
```

**Result:** Second submission returns `409 Conflict` with existing event. Both sources are recorded as contributing to the same event.

### 4. Handling 409 Responses

When you get a `409 Conflict`, the response includes the existing event:

```http
HTTP/1.1 409 Conflict
Content-Type: application/ld+json

{
  "@context": "https://schema.org",
  "@type": "Event",
  "@id": "https://staging.toronto.togather.foundation/events/01KG123ABC...",
  "name": "Jazz Night",
  "startDate": "2026-02-15T20:00:00-05:00"
}
```

**For scrapers:**
- Extract the `@id` field - this is the canonical event ID
- Store this mapping: `source_url -> sel_event_id`
- Use this for tracking which events you've already submitted

### 5. Disambiguation (When You Need Separate Events)

To force separate events (e.g., two "Open Mic" shows on the same day at the same venue), make the names distinct:

```json
// First show
{ "name": "Open Mic Night - Early Show (6pm)" }

// Second show  
{ "name": "Open Mic Night - Late Show (10pm)" }
```

---

## Error Handling

Unknown paths under `/api/v1` return `404 Not Found` with an
`application/problem+json` response. Unknown web pages offer links to the
homepage and developer documentation in HTML or, with an explicit
`Accept: text/markdown`, in Markdown.

All errors follow RFC 7807 (Problem Details for HTTP APIs).

### Error Response Format

```json
{
  "type": "https://sel.events/problems/validation-error",
  "title": "Validation error",
  "status": 400,
  "detail": "invalid startDate: must be valid RFC3339",
  "instance": "/api/v1/events"
}
```

### Common Errors

#### 400 Bad Request

```json
{
  "type": "https://sel.events/problems/validation-error",
  "title": "Validation error",
  "status": 400,
  "detail": "missing required field: name"
}
```

**Common causes:**
- Missing required fields (`name`, `startDate`, `location`)
- Invalid date format (must be RFC3339 with timezone)
- `endDate` before `startDate`
- Invalid URLs
- Field length exceeded (name > 500 chars, description > 10,000 chars)

#### 401 Unauthorized

```json
{
  "type": "https://sel.events/problems/unauthorized",
  "title": "Unauthorized",
  "status": 401,
  "detail": "Missing or invalid API key"
}
```

**Cause:** Missing or invalid `Authorization: Bearer <api_key>` header

#### 409 Conflict

```json
{
  "type": "https://sel.events/problems/conflict",
  "title": "Conflict",
  "status": 409,
  "detail": "Event already exists"
}
```

**Causes:**
- Duplicate event detected (by source or content hash)
- Idempotency key conflict

**Note:** For duplicate events, the response body contains the existing event details. This is often NOT an error condition for scrapers.

#### 429 Too Many Requests

```json
{
  "type": "https://sel.events/problems/rate-limit-exceeded",
  "title": "Rate limit exceeded",
  "status": 429,
  "detail": "The request quota is exhausted. Retry after the delay in the Retry-After header.",
  "instance": "/api/v1/events"
}
```

**Solution:** Honor `Retry-After` and apply backoff if throttling continues.

---

## Examples

### Example 1: Minimal Scraper (Node.js)

```javascript
const fetch = require('node-fetch');

const API_KEY = process.env.SEL_API_KEY;
const BASE_URL = 'https://staging.toronto.togather.foundation';

async function submitEvent(event) {
  const response = await fetch(`${BASE_URL}/api/v1/events`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'Authorization': `Bearer ${API_KEY}`
    },
    body: JSON.stringify(event)
  });
  
  if (response.status === 201) {
    console.log('✓ Event created');
    return await response.json();
  } else if (response.status === 409) {
    console.log('ℹ Event already exists');
    return await response.json();
  } else {
    console.error('✗ Error:', response.status);
    console.error(await response.json());
    throw new Error('Failed to submit event');
  }
}

// Example usage
submitEvent({
  name: 'Comedy Night at The Tranzac',
  startDate: '2026-02-15T20:00:00-05:00',
  location: {
    name: 'The Tranzac',
    addressLocality: 'Toronto',
    addressRegion: 'ON'
  },
  source: {
    url: 'https://thetranzac.com/events/comedy-night',
    eventId: 'evt-123',
    name: 'Tranzac Scraper'
  }
});
```

### Example 2: Scraper with Idempotency (Python)

```python
import requests
import uuid
from datetime import datetime

API_KEY = os.environ['SEL_API_KEY']
BASE_URL = 'https://staging.toronto.togather.foundation'

def submit_event(event_data, source_url, event_id):
    # Generate idempotency key based on source + event ID
    idempotency_key = f"scraper-{datetime.now().strftime('%Y%m%d')}-{event_id}"
    
    response = requests.post(
        f'{BASE_URL}/api/v1/events',
        headers={
            'Content-Type': 'application/json',
            'Authorization': `Bearer ${API_KEY}`,
            'Idempotency-Key': idempotency_key
        },
        json={
            'name': event_data['title'],
            'description': event_data['description'],
            'startDate': event_data['start_date'],
            'endDate': event_data['end_date'],
            'location': {
                'name': event_data['venue_name'],
                'addressLocality': event_data['city']
            },
            'url': event_data['url'],
            'image': event_data['image_url'],
            'source': {
                'url': source_url,
                'eventId': event_id,
                'name': 'My Event Scraper'
            }
        }
    )
    
    if response.status_code in [201, 409]:
        print(f"✓ Event processed: {event_data['title']}")
        return response.json()
    else:
        print(f"✗ Error {response.status_code}: {response.json()}")
        raise Exception('Failed to submit event')

# Example usage
submit_event(
    {
        'title': 'Jazz Night',
        'description': 'Live jazz performance',
        'start_date': '2026-02-15T20:00:00-05:00',
        'end_date': '2026-02-15T23:00:00-05:00',
        'venue_name': 'The Rex Hotel',
        'city': 'Toronto',
        'url': 'https://therex.ca/events/jazz-night',
        'image_url': 'https://therex.ca/images/jazz-night.jpg'
    },
    source_url='https://therex.ca/events',
    event_id='evt-456'
)
```

### Example 3: Batch Submission with Rate Limiting

```python
import time
from ratelimit import limits, sleep_and_retry

# Default IP quota. Adjust this value for your node and other callers sharing the IP.
CALLS_PER_MINUTE = 60
ONE_MINUTE = 60

@sleep_and_retry
@limits(calls=CALLS_PER_MINUTE, period=ONE_MINUTE)
def submit_event_with_rate_limit(event):
    return submit_event(event)

def scrape_and_submit(events):
    results = {
        'created': 0,
        'duplicates': 0,
        'errors': 0
    }
    
    for event in events:
        try:
            response = submit_event_with_rate_limit(event)
            if response.status_code == 201:
                results['created'] += 1
            elif response.status_code == 409:
                results['duplicates'] += 1
        except Exception as e:
            results['errors'] += 1
            print(f"Error: {e}")
    
    print(f"\nResults:")
    print(f"  Created: {results['created']}")
    print(f"  Duplicates: {results['duplicates']}")
    print(f"  Errors: {results['errors']}")
    
    return results
```

### Example 4: Recurring Event with Multiple Occurrences

```javascript
{
  "name": "Weekly Open Mic Night",
  "description": "Join us every Friday for open mic performances",
  "location": {
    "name": "The Cameron House",
    "addressLocality": "Toronto"
  },
  "startDate": "2026-02-07T20:00:00-05:00",
  "occurrences": [
    {
      "startDate": "2026-02-07T20:00:00-05:00",
      "endDate": "2026-02-07T23:00:00-05:00",
      "timezone": "America/Toronto"
    },
    {
      "startDate": "2026-02-14T20:00:00-05:00",
      "endDate": "2026-02-14T23:00:00-05:00",
      "timezone": "America/Toronto"
    },
    {
      "startDate": "2026-02-21T20:00:00-05:00",
      "endDate": "2026-02-21T23:00:00-05:00",
      "timezone": "America/Toronto"
    },
    {
      "startDate": "2026-02-28T20:00:00-05:00",
      "endDate": "2026-02-28T23:00:00-05:00",
      "timezone": "America/Toronto"
    }
  ],
  "source": {
    "url": "https://thecameron.com/events",
    "eventId": "open-mic-feb-2026"
  }
}
```

---

## See Also

- [SEL Core Profile](../interop/core-profile-v0.2.md) - Detailed JSON-LD specifications
- [Security Model](../contributors/security.md) - Authentication and security practices
- [Development Guide](../contributors/development.md) - For contributors
- [Schema Design](../contributors/database.md) - Database schema and provenance model

---

**Questions or Issues?**

- GitHub Issues: https://github.com/Togather-Foundation/server/issues
- Email: [info@togather.foundation](mailto:info@togather.foundation)

---

**SEL API Documentation** — Part of the [Togather Foundation](https://togather.foundation)  
*Building shared infrastructure for event discovery as a public good.*

---

**Last Updated:** 2026-01-27
