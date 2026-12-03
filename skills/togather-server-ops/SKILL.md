---
name: togather-server-ops
description: Operate a Togather SEL server — authentication, REST API, MCP connectivity, admin endpoints, and data quality patterns. Use when configuring server access, debugging API issues, or understanding the architecture.
license: MIT
metadata:
  author: togather-foundation
  version: "2.0"
  hermes:
    tags: [togather, server, admin, api, mcp, data-quality, scraper, coverage-caps, provenance]
    category: devops
    related_skills: [togather-review]
---
<!-- AGENT:NAV
purpose:~api;admin;togather;server;key;mcp;events;source
lines:347
nav[19]{s,n,name,about}:
38,310,#Togather Server Operations,~api;admin;key;server;togather
47,15,##Quick Context,~api;events;admin;queue;review
62,12,##Discover a Node,~api;node;openapi;url;configured
74,41,##Authentication,~api;key;admin;token;jwt
76,11,###Public reads and API keys,~api;key;anonymous;authorization;client
87,12,###Admin Auth,~admin;api;key;jwt;token
99,16,###Token Exchange,~key;api;token;server;togather
115,72,##REST API Reference,~api;admin;jwt;cursor;event
117,48,###Public Endpoints,~cursor;event;public;events;near
165,9,###REST errors and quotas,~ratelimit;limit;problem;rate;reset
174,13,###Admin Endpoints,~admin;api;jwt;queue;post
187,27,##MCP and REST Coverage,mcp;events;tools;structured;rest
201,13,###Connecting MCP to Hermes,~mcp;hermes;togather;tools;com
214,33,##Database backups before repair,~source;repair;run;container;docs
247,53,##Scraper Operations,~source;warnings;scraper;per;feed
300,25,##Data Quality Patterns,~check;event;location;name;duplicate
325,8,##Env Vars Reference,~api;key;env;togather;admin
333,10,##Pitfalls,~api;key;admin;instead;jwt
343,5,##Verification,~api;togather;base;curl;mcp
-->

# Togather Server Operations

Operate and maintain a Togather Shared Events Library (SEL) instance —
authentication, REST API reference, MCP connectivity, admin endpoints,
and data quality patterns.

Requires a running Togather SEL server, curl and jq. Admin operations require an
admin-role API key.

## Quick Context

Togather is a Go server (github.com/Togather-Foundation/server) that scrapes
event data from configured sources, normalizes it, and puts flagged events
into a review queue. The review queue holds events with quality warnings
(missing descriptions, date extraction failures, duplicate detection,
cross-week series companions). An admin (human or AI agent) reviews and
approves/rejects/fixes/merges them.

The server exposes:
- **Public REST API** (`/api/v1/events`) — query published events
- **Admin REST API** (`/api/v1/admin/*`) — manage review queue
- **MCP endpoint** (`/mcp`) — agent-native tool access
- **Change feed** (`/api/v1/feeds/changes`) — poll for new/modified events

## Discover a Node

Use the configured node URL as `TOGATHER_BASE_URL`. Open `/llms.txt` for
the agent documentation index and `/api/docs` for a JavaScript-free REST
and MCP quickstart. Use `/.well-known/api-catalog` to discover the event
collection, service docs, and OpenAPI descriptions. The served spec at
`/api/v1/openapi.json` or `/api/v1/openapi.yaml` advertises that node's
configured URL.

Toronto staging is a public early alpha with real event data whose accuracy
isn't guaranteed. Togather has no production server yet.

## Authentication

### Public reads and API keys

Public event reads, the REST change feed, and read-only MCP tools allow
anonymous access. Omit the Authorization header for anonymous requests.

For submissions and MCP account tools, send `Authorization: Bearer <api-key>`.
Obtain a key through the node's developer portal (`/dev/login`, then
`/dev/api-keys`) or ask the node operator. Operators can use
`./server api-key create <name>`. Store client credentials as
`TOGATHER_API_KEY` in the client's environment.

### Admin Auth (JWT)

Used for: Admin REST endpoints (`/api/v1/admin/*`), review queue operations

- Header: `Authorization: Bearer <jwt-token>`
- Obtained via token exchange: `POST /api/v1/auth/token` with an admin-role API key
- Admin keys stored in: `~/.hermes/.env` as `TOGATHER_ADMIN_API_KEY`
- Created via: `./server api-key create <name> --role admin --expires-in-days 30`

**The admin key itself does NOT work on admin endpoints** — you MUST exchange
it for a JWT first.

### Token Exchange (API Key → JWT)

```bash
curl -s -X POST "$TOGATHER_BASE_URL/api/v1/auth/token" \
  -H "Authorization: Bearer $TOGATHER_ADMIN_API_KEY"
# → { "token": "<jwt>", "expires_at": "<ISO timestamp>" }
```

Or via CLI:
```bash
./server token-exchange --key "$TOGATHER_ADMIN_API_KEY" \
  --server https://your-instance.example.com
```

The `./server review` CLI does this automatically when given `--key`.

## REST API Reference

### Public Endpoints

| Endpoint | Method | Auth | Description |
|----------|--------|------|-------------|
| `/api/v1/events` | GET | Public | List published events with filters |
| `/api/v1/events/{ulid}` | GET | Public | Get single event (full JSON-LD) |
| `/api/v1/feeds/changes` | GET | Public | Poll change feed (cursor-based, for sync) |

**Event list parameters:**

| Parameter | Aliases | Values | Notes |
|-----------|---------|--------|-------|
| `startDate` | `start_date` | `2026-07-02` | Defaults to today |
| `endDate` | `end_date` | `2026-07-05` | Inclusive |
| `q` | `search` | free text | Matches every term as a whole word across name and description, in any order |
| `domain` | `event_domain` | arts, music, culture, community, education, sports, general | Single value |
| `keywords` | — | comma-separated | Exact tag match |
| `city` | — | city name | Checks locality against the node's configured boundary; a matching locality includes the whole node, not only events with that address locality; an unconfigured dimension is not filtered |
| `region` | — | region name | Same node-boundary behavior as city |
| `near_lat` | — | finite latitude [-90, 90] | Requires `near_lon`; zero is valid; narrows this node's inventory only |
| `near_lon` | — | finite longitude [-180, 180] | Requires `near_lat`; zero is valid |
| `radius` | — | positive finite kilometres | Optional; defaults to `EVENTS_DEFAULT_RADIUS_KM` (10), capped by `EVENTS_MAX_RADIUS_KM` (100) |
| `state` | `lifecycle_state` | public lifecycle state | Public endpoints return only the public-state allowlist; `draft` gives no results and `pending_review` is rejected |
| `limit` | — | 200 max | Results per page |
| `after` | — | cursor | Pagination |

Proximity results remain chronological by earliest matching occurrence and use
the existing cursor; date and radius conditions must match the same occurrence.
Occurrences without coordinates on their effective venue are excluded. Venue
coordinate coverage is incomplete. No distance field or distance sorting is
provided, and event proximity does not accept `near_place` or a combined
`near=` parameter. Check REST warnings and the node's OpenAPI document before
relying on proximity filters, especially on older nodes.

**Change feed parameters:**

| Parameter | Value | Notes |
|-----------|-------|-------|
| `since` | Opaque cursor or RFC 3339 timestamp | Pass the previous nonempty `next_cursor` to advance |
| `action` | `create`, `update`, or `delete` | Filter by action type |
| `include_snapshot` | `true` | Include available reduced event projections for creates and updates, or tombstones for deletes |
| `limit` | 200 max | Per-page limit |

An empty `next_cursor` ends the current walk. Retain the latest nonempty
cursor between polls and deduplicate replayed changes by their `id`.
Read the event detail endpoint for the full event. See the
[change-feed contract](https://github.com/Togather-Foundation/server/blob/main/docs/interop/api-contract-v1.md#5-change-feed).

### REST errors and quotas

Unknown REST routes return a `404` with `application/problem+json`.
Read the problem body for details. Metered responses expose
`X-RateLimit-Limit`, `X-RateLimit-Remaining`, and `X-RateLimit-Reset`.
On a `429`, wait the number of seconds in `Retry-After` before retrying.
`X-RateLimit-Reset` is the Unix time when the bucket would be full.
See the [rate-limit contract](https://github.com/Togather-Foundation/server/blob/main/docs/integration/api-guide.md#rate-limiting).

### Admin Endpoints

| Endpoint | Method | Auth | Description |
|----------|--------|------|-------------|
| `/api/v1/admin/stats` | GET | JWT | Queue statistics |
| `/api/v1/admin/queue` | GET | JWT | List pending items |
| `/api/v1/admin/queue/{id}` | GET | JWT | Inspect one item |
| `/api/v1/admin/queue/{id}/approve` | POST | JWT | Approve item |
| `/api/v1/admin/queue/{id}/reject` | POST | JWT | Reject item |
| `/api/v1/admin/queue/batch` | POST | JWT | Batch approve/reject |
| `/api/v1/admin/events/{ulid}/merge` | POST | JWT | Merge into primary |
| `/api/v1/auth/token` | POST | Admin API key | Exchange key for JWT |

## MCP and REST Coverage

The MCP `events` list returns a compact summary with the name, dates and
venue where available. It can include a public URL and organizer. Pass an
`id` to get a single event with its description when available. Use the REST
admin API or `./server review` for lifecycle and quality-review data.

MCP is useful for:
- `events` — listing published events and fetching a single event by ID
- `add_event` — submitting new events
- `search` — full-text search across events/places/orgs
- `api_keys` / `manage_api_key` — managing your own API keys
- Geocoding tools

### Connecting MCP to Hermes

```bash
hermes mcp add togather --url https://your-instance.example.com/mcp
hermes mcp test togather
```

Connect with Streamable HTTP when the node enables MCP. Public tools advertise
`outputSchema` via `tools/list`. Read `result.structuredContent` when present
and fall back to parsing the JSON text in `result.content` for compatibility.
Use a bearer API key for authenticated tools. See the
[MCP integration guide](https://github.com/Togather-Foundation/server/blob/main/docs/integration/mcp-server.md).

## Database backups before repair

Check the actual backup result before a data repair. Deployment migrations now
require a verified backup of the migration target; this does not automatically back up
standalone repair commands. `server snapshot create` inside the application container
can still fail because `pg_dump` is absent there. Tools must exist where the command
runs, not merely on the agent's workstation.

When needed, use the database container's matching `pg_dump`/`pg_restore` tools via the
[documented fallback](../../docs/deploy/remote-deployment.md#snapshot-tooling-and-database-container-fallback).
Read that procedure for creation, full archive-read validation and private storage.
Retain backup path, size, checksum and the repair's before/after report; never put the
dump or credentials in git/tickets. A successful catalog listing alone does not prove
all data blocks are readable. Treat client installation as host/image provisioning,
not an interactive change to a running application container.

For source repairs, quiesce new work and drain in-flight writers before apply.
Transaction locks do not invalidate previously resolved source ids; old-slot code can
reintroduce host rows until stopped. Verify a no-op preview and audit after cutover.
Use the [source repair runbook](../../docs/integration/scraper.md#reconciling-historical-source-rows)
and [retrospective](../../docs/operations/source-feed-reconciliation-retrospective.md)
for the operating sequence and known limitations. Routine post-deploy load probes
default to public read-only traffic and fail on unexpected authorization, server or
transport errors. Inspect their structured endpoint/status results. Explicit writes
require a fresh private `--run-manifest` file. The runner verifies a published probe's
stored provenance for each credential before sustained traffic; authentication alone
does not establish ownership. Stop the run and drain requests before using
`server cleanup loadtest --env=staging --run-manifest FILE --dry-run --json`, then
`--confirm` after inspecting the exact IDs. Keep the manifest private and retain it
through cleanup. A refusal must not trigger fallback to broader source/legacy deletion.
Run cleanup retains source rows and refuses shared or modified events. See the
[load-testing workflow](../../docs/operations/load-testing.md).

## Scraper Operations

Operational rules that prevent silent data loss and provenance mistakes:

- **Per-run caps are global settings, not per-feed.** `scraper_config.max_batch_size`
  (default 100, one `scraper_config` row) is the per-run event cap the scheduled job
  passes as `ScrapeOptions.Limit` — it is **not** the ingest POST size, which is a
  separate hardcoded chunk of 100 events. `SCRAPER_SOURCE_JOB_TIMEOUT_SECONDS`
  (process-wide env, default 300) wraps scrape **and** ingest. Set both for large
  inventories. See
  [Coverage caps and truncation warnings](https://github.com/Togather-Foundation/server/blob/main/docs/integration/scraper.md#coverage-caps-and-truncation-warnings).
- **Coverage caps are not universally reported.** Only `bibliocommons_rss` emits
  `max_pages_reached` (stopped at `max_pages` with a full final page) and
  `result_truncated_by_limit` (run truncated to `Limit`). ICS, JSON-LD/CSS and sitemap
  (`max_urls`) truncate silently — for those paths compare a dry run's found count
  against `max_batch_size` / `--limit`; for sitemap, use the `sitemap_total` /
  `scraping` Info log from URL discovery. Warnings print on any run (CLI stderr; WARN
  `quality_warning=` in scheduled logs) and are persisted in
  `scraper_runs.metadata.ics_warnings`. That table is the durable record for scheduled
  runs — no CLI/admin endpoint exposes it. Query it directly (`ics_warnings` is the
  legacy key name and also holds BiblioCommons warnings):

  ```sql
  SELECT source_name, started_at, metadata->'ics_warnings'
  FROM scraper_runs
  WHERE source_name = $1
    AND metadata ? 'ics_warnings'
  ORDER BY started_at DESC
  LIMIT 5;
  ```

- **Per-feed provenance identity.** A canonical `sources` row is keyed by the
  normalized feed URL (`feed_url`); `base_url` contains the full feed URL including
  path, and names are labels. Config sync and ingest use the same resolver, so a
  rename does not create a row. Historical attribution repair is explicit and
  dry-run-first: `server source reconcile --json-report`, then `--confirm` after
  checking the report. `prune-empty` protects configured rows and operator metadata.
  See [Per-Feed Provenance and Source Identity](https://github.com/Togather-Foundation/server/blob/main/docs/integration/scraper.md#per-feed-provenance-and-source-identity).
- **Legitimate recurring floods.** If a confirmed source trips the same benign
  warning on nearly every event, set `suppress_review_warnings` in its YAML config
  and `server scrape sync` instead of repeatedly batch-approving. On staging/production
  deploy first — the YAML is baked into the image and `deploy.sh` syncs automatically;
  only run `scripts/remote.sh staging "scrape sync"` manually when you are sure the
  running image already contains the YAML you want. Canonical allowlist:
  [Per-source review-warning suppression](https://github.com/Togather-Foundation/server/blob/main/docs/integration/scraper.md#per-source-review-warning-suppression)
  — `cross_week_series_companion`, `low_confidence`, `missing_description`,
  `missing_image`, `multi_session_likely`; the doc wins if copies differ. Duplicate,
  boundary and date-plausibility codes are rejected. Warnings are still generated; they
  are stored only on review entries created for another reason, and a suppressed code
  that was present is audit-INFO-logged. Suppression is not retroactive: it only
  affects future ingest, so clear the items already queued for that source
  (`server review batch --source <name> --action approve`).

## Data Quality Patterns

Common warning types and their prevalence on a typical instance:

| Warning | Typical Cause | Action |
|---------|--------------|--------|
| `missing_description` | Source has no description field | Usually approve if name/location good |
| `cross_week_series_companion` | Weekly recurring event, each occurrence separate | merge-into-primary, approve as individual, or (for a confirmed recurring flood) per-source suppression — see [Scraper Operations](#scraper-operations) |
| `multi_session_likely` | Event spans multiple dates | Check if intentional, approve or fix |
| `zero_duration_occurrence` | Start date = end date | Check if date extraction failed |
| `near_duplicate_of_new_event` | Same event scraped from two sources | Check, consolidate or mark not-duplicate |
| `potential_duplicate` | Similar name/location to existing | Check, merge or mark not-duplicate |

**Address field patterns:** The `streetAddress` field availability varies by
source. Some sources populate it directly; others only have the full address
in `location.name`. When extracting venue info for display, check both:

```python3
loc = event.get('location', {})
venue = loc.get('name', '')
street = loc.get('address', {}).get('streetAddress', '')
# street is often empty — fall back to venue name
display_location = street if street else venue
```

## Env Vars Reference

| Variable | Purpose | Where |
|----------|---------|-------|
| `TOGATHER_API_KEY` | API key for authenticated REST and MCP operations | `~/.hermes/.env` |
| `TOGATHER_ADMIN_API_KEY` | Admin API key (token exchange → JWT) | `~/.hermes/.env` |
| `TOGATHER_BASE_URL` | Server base URL for CLI tools | optional, or use `--server` flag |

## Pitfalls

| Symptom | Cause | Fix |
|---------|-------|-----|
| Admin endpoint returns 401 | Using API key directly instead of JWT | Exchange admin key for JWT via `/api/v1/auth/token` |
| MCP `events` missing description | MCP returns sparse fields by design | Use REST API for rich queries |
| 422 on merge-into-primary | Companion ULID points to already-deleted event | Approve as individual instead |
| `curl` with env vars fails | API key contains special characters | Use double-quotes: `"Bearer $KEY"` |
| `streetAddress` always empty | Source doesn't populate structured address | Fall back to `location.name` |

## Verification

1. Public API works: `curl -fsS "$TOGATHER_BASE_URL/api/v1/events?limit=1"`
2. Token exchange works: `curl -s -X POST "$TOGATHER_BASE_URL/api/v1/auth/token" -H "Authorization: Bearer $TOGATHER_ADMIN_API_KEY"`
3. MCP connects: `hermes mcp test togather`
