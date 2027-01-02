<!-- AGENT:NAV
purpose:~source;url;event;events;scrape;sources;server;scraper
lines:2967
nav[104]{s,n,name,about}:
111,2857,#Integrated Event Scraper,~source;url;event;events;scrape
126,19,##Table of Contents,~config;database;workflow;adding;agentic
145,69,##Config Storage: YAML + Database,~source;yaml;configs;file;scrape
154,10,###How the scraper resolves configs at runtime,~source;scraper;configs;database;file
164,32,###Sync commands,~yaml;source;configs;scrape;server
196,18,###Bypassing the database entirely,~source;file;config;test;database
214,44,##Quick Start,events;scrape;server;ingest;html;entities
258,310,##CLI Reference,~server;source;scrape;sources;json
262,15,###Persistent Flags,~run;key;sel;sources;events
277,10,###`server scrape inspect <URL>`,~event;inspect;scrape;server;url
287,23,###`server scrape test <URL>`,~event;events;test;config;json
310,57,###`server scrape capture <URL>`,~capture;screenshot;network;scrape;server
367,13,###`server scrape url <URL>`,~url;scrape;server;dry;events
380,11,###`server scrape list`,~list;scrape;server;sources;bash
391,26,###`server scrape source <name>`,~source;file;scrape;server;name
417,24,###`server scrape all`,~scrape;sources;tier;server;json
441,21,###`server scrape sync`,~sources;sync;database;enabled;yaml
462,12,###`server scrape export`,~database;export;sources;scrape;server
474,94,###`server scrape failures`,~source;server;json;admin;failed
568,216,##Tiered Extraction,json-ld;selectors;browser;api;enrichment
573,20,###Tier 0 — JSON-LD,~event;arrays;json;objects;url
593,16,###Tier 1 — Colly CSS Selectors,colly;css;pagination;noscript;selectors
609,13,###Tier 2 — Headless Browser,~headless;config;selectors;tier;block
622,54,###Tier 3 — API: GraphQL or REST JSON,~event;field;json;arrays;objects>GraphQL variant;REST JSON variant
676,66,###Shared scraper enrichment,html;matching;registration;json-ld>Registration links from Tier 0 event pages;Online attendance from Tier 0 event pages
742,42,###Shared selector enrichment stage,raw events;detail pages;ics join;identity;request budgets
784,1342,##Source Configuration,~event;url;source;date;events
795,27,###Event licence and attribution,~licence;attribution;toronto;event;credit
822,130,###Per-Feed Provenance and Source Identity,~source;feed;url;config;trust>Moving a feed to a new URL;Reconciling historical source rows
952,121,###Exact event identity,~event;feed;source;alias;matching
1073,10,###Minimal Tier 0 Config,~arts;tier;com;config;domain
1083,17,###Multiple Entry-Point URLs,~urls;events;com;https;multiple
1100,253,###Full Config with Tier 1 Selectors,~date;selectors;event;time;detail
1128,32,####Explicit date and time fields,date;time;doors;selectors
1160,59,####Dates from listing detail pages,detail;listing;date;timeout
1219,54,####Composite Date Selectors,~date;time;selectors;end;start
1273,28,####Multi-Occurrence Consolidation,~date;row;selectors;event;events
1301,52,####Multi-Element Description Selectors,~description;selectors;event;class;div
1353,40,###Quality Warnings,~selector;date;matched;events;container
1393,38,###Full Config with Tier 2 Headless,~iframe;wait;event;events;selector
1431,76,###RSS and Atom event feeds,feed;rss;atom;namespace;date;pagination;profile
1507,56,###BiblioCommons RSS,~events;run;bibliocommons;limit;rss>Coverage caps and truncation warnings
1563,232,###Reusable linked details and supplemental feeds,~event;url;venue;detail;pages
1565,19,####Venue names embedded in other text,~location;venue;text;capture;extracted
1584,42,####Linked event and venue details,detail;selector;venue;address;origin
1626,47,####Performance calendars on event detail pages,~month;calendar;detail;event;pages
1673,14,####Discovering programs from a linked index,~index;pages;listing;program;detail
1687,33,####Venues on event detail pages,inline;venue;address;fetch_origin;listing dates
1720,53,####Enriching a primary source from a supplemental feed,ics;join;identity;enrich
1773,22,####Civic Tech Toronto config migration,linked details;venue;source identity
1795,40,###Full Config with Tier 3 GraphQL,~url;template;graphql;field;allevents
1835,51,###Full Config with Tier 3 REST,~url;field;name;json;template
1886,8,###Required Fields,~string;name;scrape;url;api
1894,27,###Optional Fields,~source;event;tier;url;default
1921,24,###Per-source event exclusions,~pattern;event;private;exclude;url
1945,84,###Per-source review-warning suppression,~review;event;series;duplicate;api
2029,37,###Headless Config Fields,~wait;selector;button;iframe;string
2066,18,###Intercept Config Fields,~field;map;events;json;response
2084,17,###GraphQL Config Fields,~field;date;graphql;start;url
2101,25,###REST Config Fields,~field;json;url;string;array
2126,119,##Sitemap-Based URL Discovery,~sitemap;urls;url;pattern;detail
2143,9,###When to use sitemap vs urls,~sitemap;urls;listing;pages;url
2152,35,###Sitemap Config Example,~detail;event;sitemap;https;tier
2187,10,###Sitemap Config Fields,~sitemap;urls;pattern;delay;filter
2197,13,###Freshness Filtering,~lastmod;urls;scraped;last;max
2210,10,###Sitemap Index Support,~index;sitemaps;child;children;fail
2220,16,###Validation Rules,~sitemap;url;non;urls;valid
2236,9,###Database Storage,~config;export;scrape;server;sitemap
2245,25,##Periodic Scheduling,~sources;periodic;registered;schedule;scraper
2270,64,##Scraper Global Config,~admin;scraper;api;job;scrape
2284,9,###Admin API,~admin;api;config;key;scraper
2293,22,###Admin SSE Push,~admin;job;events;scraper;cookie
2315,19,###Admin UI Toggle,~scrape;admin;auto;scraper;source
2334,46,##Database Run Tracking,~default;events;int;scrape;completed
2340,21,###Schema,~default;int;events;text;completed
2361,19,###Lifecycle,~scrape;completed;events;runs;started
2380,61,##Environment Variables,~scraper;event;timeout;default;source
2389,20,###Polling Configuration,~scraper;timeout;source;job;chain
2409,32,###Past-Event Filtering,~event;day;2026;dates;enddate
2441,244,##Staging Scrape Workflow,~sources;staging;scrape;api;togather
2447,22,###Configuration: `.deploy.conf.staging`,~key;api;admin;perf;agent
2469,53,###Syncing Source Configs on Staging,~togather;configs;sources;sync;container
2522,24,###Staging Database Reset,~staging;reset;sources;scripts;wipe
2546,19,###Makefile Targets,~scrape;staging;sources;reset;add
2565,28,###Manual Commands,~key;run;server;scrape;source
2593,61,###Auditing a Full Dry-Run with `parse-scrape-log.py`,~scrape;sources;broken;headless;parse
2654,31,###Verifying Results,~api;admin;events;curl;domain
2685,76,##Adding New Sources,~source;events;sources;com;configure
2687,30,###Quickest path: AI-assisted generation,~source;configure;skill;urls;workflow
2717,17,###Manual path,~file;scrape;server;source;config
2734,15,###Currently Configured Sources,~whats;events;season;com;url
2749,12,###Currently Configured Sources,~sources;disabled;events;api;com
2761,28,##Observability,~label;scraper;source;tier;togather
2763,26,###Prometheus Metrics,~label;scraper;source;tier;togather
2789,82,##Public URL Submission,~url;status;urls;admin;api
2796,9,###Endpoint,~per;urls;api;authentication;days
2805,14,###Request,~https;another;api;application;calendar
2819,28,###Response,~url;status;accepted;days;duplicate
2847,24,###Admin Endpoints,~admin;status;patch;submissions;api
2871,90,##Agentic Scraping Workflow,~source;scraper;sources;yaml;configs
2877,11,###Tool comparison,~url;agent;configure;git;skill
2888,14,###How they relate,~worker;scraper;com;configs;https
2902,59,###Recommended workflow,~source;scrape;server;yaml;sync>After any config change;Adding new sources;Fixing or debugging a single source
2961,7,##Security Design,~api;checks;mib;redirect;responses
-->

# Integrated Event Scraper

**Version:** 0.6.0
**Date:** 2026-03-10
**Status:** Implemented (Tier 0–3, sitemap-based URL discovery, DB-backed source configs, periodic River scheduling, network capture + intercept)

The Togather SEL server includes a built-in four-tier event scraper for automatically
extracting events from Toronto-area arts and culture websites. This document covers
usage, configuration, and how to contribute new source configs.

For guidance on building your own scraper that submits events to the SEL API,
see [building-scrapers.md](building-scrapers.md).

---

## Table of Contents

1. [Config Storage: YAML + Database](#config-storage-yaml--database)
2. [Quick Start](#quick-start)
3. [CLI Reference](#cli-reference)
4. [Tiered Extraction](#tiered-extraction)
5. [Source Configuration](#source-configuration)
6. [Sitemap-Based URL Discovery](#sitemap-based-url-discovery)
7. [Periodic Scheduling](#periodic-scheduling)
8. [Scraper Global Config](#scraper-global-config)
9. [Database Run Tracking](#database-run-tracking)
10. [Environment Variables](#environment-variables)
11. [Staging Scrape Workflow](#staging-scrape-workflow) — sync configs, reset DB, populate events
12. [Adding New Sources](#adding-new-sources)
13. [Agentic Scraping Workflow](#agentic-scraping-workflow)
14. [Security Design](#security-design)

---

## Config Storage: YAML + Database

Source configs exist in **two locations** that must be kept in sync:

| Location | Path / Table | Purpose |
|----------|-------------|---------|
| **YAML files** | `configs/sources/*.yaml` | Version-controlled source of truth for config authoring. Agents and humans edit these. |
| **Database table** | `scraper_sources` (PostgreSQL) | Runtime source of truth. The scraper reads from here by default when `DATABASE_URL` is set. |

### How the scraper resolves configs at runtime

The scraper uses this priority order when loading a source config:

1. **`--source-file <path>` flag** — loads directly from the specified YAML file, bypassing both the database and the `configs/sources/` directory. The source runs regardless of its `enabled` flag. **Use this for testing draft configs.**
2. **Database (`scraper_sources` table)** — if `DATABASE_URL` is set and the source exists in the DB, the scraper uses the DB row. This is the default for `scrape source <name>`, `scrape all`, and `scrape list`.
3. **YAML directory fallback** — if the DB is unavailable or the source is not found in the DB, falls back to loading from `configs/sources/`.

**This means:** if you edit a YAML file but don't sync it to the database, the scraper will still use the old DB version. This is the most common source of confusion.

### Sync commands

| Command | Direction | Description |
|---------|-----------|-------------|
| `server scrape sync` | YAML → DB | Reads all `configs/sources/*.yaml` files and upserts them into `scraper_sources`. Reports created/updated counts. **The `enabled` field is only applied on initial insert — existing DB rows retain their current `enabled` value.** This means an operator can disable a source via the admin UI or direct DB edit, and it will stay disabled across future syncs. |
| `server scrape export` | DB → YAML | Reads all `scraper_sources` rows and writes them as YAML files to `configs/sources/`. Overwrites existing files. |

**Typical workflow after editing a YAML config:**

```bash
# 1. Edit the YAML file
vim configs/sources/my-source.yaml

# 2. Test with --source-file (bypasses DB, uses the file directly)
server scrape source --source-file configs/sources/my-source.yaml --dry-run --verbose

# 3. Once happy, sync to database
server scrape sync

# 4. Verify the DB-backed scrape works
server scrape source my-source --dry-run
```

**When to sync:**
- After adding or modifying any YAML config file
- After deploying new configs (the deploy pipeline should run `server scrape sync`)
- After merging a PR that changes configs

**When to export:**
- To pull configs modified via the admin API back into version-controlled YAML
- To bootstrap YAML files from a database that was populated by another means

### Bypassing the database entirely

Use `--source-file` to test a config without syncing to the database:

```bash
# Test a draft config — DB is never consulted
server scrape source --source-file /tmp/my-draft.yaml --dry-run --verbose

# Test a disabled source (--source-file ignores the enabled flag)
SCRAPER_HEADLESS_ENABLED=true server scrape source \
  --source-file configs/sources/burdock-brewery.yaml --dry-run
```

This is the recommended approach during config development, and is what the agentic
tools (`/configure-source`, `scraper-worker`) use for validation.

---

## Quick Start

```bash
# Test whether a URL has extractable JSON-LD events (dry-run)
server scrape url https://example.com/events --dry-run

# Scrape a configured source and ingest into the running server
server scrape source harbourfront-centre

# Scrape all enabled sources
server scrape all

# List configured sources
server scrape list

# Inspect a new URL to discover CSS class structure for Tier 1 selectors
server scrape inspect https://example.com/events

# Test selectors against a live URL without writing a config
server scrape test https://example.com/events --event-list ".event-card" --name "h2"

# AI-assisted: generate a source config for a URL
# OpenCode: /configure-source https://example.com/events
# Codex:    $configure-source https://example.com/events
```

The scraper submits events to the SEL batch ingest API (`POST /api/v1/events:batch`),
so all middleware (auth, rate limiting, deduplication, reconciliation) runs automatically.
An API key is required unless `--dry-run` is used.

HTML character references in event names and descriptions are decoded once for
JSON-LD, CSS, headless and ICS extraction. For example, `&amp;amp;` becomes the
literal text `&amp;`. The batch submission preserves that text through ingest
normalization. CSS and headless selectors use the parsed HTML DOM, where legacy
entity prefixes follow HTML parsing rules. A page can publish a literal
`&notreal;` by writing `&amp;notreal;` in its markup.

No one-time re-deduplication is needed. On a later scrape, matching feed URLs
and source event IDs let ingest update names on existing events and refresh
matching dedup hashes through the normal rename path. See
[Event Identity](#exact-event-identity) for the exact conditions.

---

## CLI Reference

All subcommands are under `server scrape`. Persistent flags apply to all subcommands.

### Persistent Flags

| Flag | Env | Default | Description |
|------|-----|---------|-------------|
| `--server` | `SEL_SERVER_URL` | `http://localhost:8080` | SEL server base URL |
| `--key` | `SEL_API_KEY` or `SEL_INGEST_KEY` | — | API key for ingest |
| `--dry-run` | — | `false` | Display extracted events without submitting |
| `--verbose` | — | `false` | Show individual event details and quality warnings in dry-run output |
| `--limit N` | — | `0` (no limit) | Max events per source |
| `--sources` | — | `configs/sources` | Path to sources directory |

For Tier 0, Tier 1 and Tier 2 sources, a run fails if every configured listing URL
fails to fetch. A successful fetch with no events remains a successful empty run;
if only some URLs fail, the run continues and logs those failures as warnings.

### `server scrape inspect <URL>`

Fetch a URL and print a structured summary of the DOM: top CSS class frequencies,
`data-*` attributes, candidate event container elements with sample HTML, and event
link patterns. Used for Tier 1 selector research.

```bash
server scrape inspect https://example.com/events
```

### `server scrape test <URL>`

Run a live selector test against a URL without writing a config or ingesting events.
Pass selectors as flags or via a `--config` YAML file.

```bash
server scrape test https://example.com/events \
  --event-list ".event-card" \
  --name "h2.title" \
  --start-date "time[datetime]" \
  --url "a.event-link"

# Or load from a config file
server scrape test https://example.com/events --config my-source.yaml

# Output as JSON (full description, no truncation)
server scrape test https://example.com/events --event-list ".event-card" --json
```

**`--json` flag:** When set, outputs valid JSON array to stdout with full extracted
fields. Description is not truncated. If no events are extracted, outputs `[]`.
Use this for programmatic consumption by agents or scripts.

### `server scrape capture <URL>`

Render a page via headless browser and save the final HTML. Used for debugging
wait selectors — the captured HTML is exactly what `extractEventsFromHTML` would
receive, so you can inspect the DOM offline.

```bash
# Capture HTML from a bare URL
server scrape capture https://example.com/events

# Capture using full source config (respects headless settings, iframe, etc.)
server scrape capture --source-file configs/sources/my-venue.yaml

# Capture with network activity log (diagnostic mode)
server scrape capture https://example.com/events --network

# Network capture with JSON output (machine-readable for agents)
server scrape capture https://example.com/events --network --format json

# Save a screenshot for visual debugging (useful for agents)
server scrape capture https://example.com/events --screenshot /tmp/page.png
```

**`--network` flag:** Enables CDP network activity capture during rendering.
Shows all HTTP requests/responses the page made (XHR, Fetch, Script, Document,
etc.) with status codes, content types, body sizes, and timing. API-like
requests (XHR/Fetch returning JSON) are flagged with `[API]`. Use this to
diagnose why JS-rendered pages render empty — it reveals what API endpoints the
page calls and whether the data lives in DOM or in API responses.

When `--json` is combined with `--network`, output is a JSON object with `html`
and `network_requests` fields.

**`--screenshot` flag:** Saves a PNG screenshot of the page after rendering and
wait-selector resolution (or timeout). The screenshot captures exactly what the
headless browser sees — use it to diagnose empty containers, loading spinners,
or content that renders in a different tab/section than expected.

```bash
# Save a screenshot after rendering
server scrape capture https://example.com/events --screenshot /tmp/page.png

# Combine with wait selector and network capture
server scrape capture https://example.com/events \
  --wait-selector ".event-list" --wait-timeout 15000 \
  --screenshot /tmp/events.png --network

# Screenshot with source config
server scrape capture --source-file configs/sources/my-venue.yaml \
  --screenshot /tmp/venue.png
```

The screenshot is taken after `--wait-selector` resolves (or times out) and after
network-idle (if configured), but before HTML extraction. If the wait times out,
the screenshot still captures whatever the page looks like at that point — this is
the key diagnostic value for understanding what the headless browser actually sees.

### `server scrape url <URL>`

Fetch a single URL, extract JSON-LD events (Tier 0), normalize, and ingest.

```bash
server scrape url https://tso.ca/concerts
server scrape url https://example.com/events --dry-run --limit 5
```

Output columns: `Source`, `Found`, `New`, `Duplicate`, `Failed`.

Dry-run mode outputs a compact JSON summary with counts only.

### `server scrape list`

List all source configs found in the sources directory.

```bash
server scrape list
server scrape list --sources /custom/path
```

Output columns: `NAME`, `URL`, `TIER`, `ENABLED`, `SCHEDULE`.

### `server scrape source <name>`

Load and scrape a named source from the sources directory.

```bash
server scrape source toronto-symphony-orch
server scrape source glad-day-bookshop --dry-run
```

Source name matching is case-insensitive. Returns an error if the source is not
found or is disabled.

**`--source-file <path>`** — load a YAML config file directly, bypassing the DB
and sources directory lookup. The source runs regardless of its `enabled` flag,
making it easy to test draft or disabled configs without a DB sync. The `<name>`
argument is optional when `--source-file` is set (the name is read from the file).

```bash
# Test a draft config without adding it to the sources directory
server scrape source --source-file /tmp/my-draft.yaml --dry-run

# Test a disabled source with headless flags
SCRAPER_HEADLESS_ENABLED=true server scrape source \
  --source-file configs/sources/burdock-brewery.yaml --dry-run
```

### `server scrape all`

Scrape all enabled sources sequentially. Per-source errors are reported in the
output table but do not abort the run. Exits non-zero if any source failed.

```bash
server scrape all
server scrape all --dry-run --limit 10
server scrape all --tier 0          # JSON-LD sources only
server scrape all --tier 1          # CSS-selector sources only
```

**`--tier` flag** (applies to `scrape all` only):

| Value | Meaning |
|-------|---------|
| `-1` | All tiers (default) |
| `0` | Tier 0 — JSON-LD sources only |
| `1` | Tier 1 — CSS-selector sources only |
| `2` | Tier 2 — headless browser sources only |
| `3` | Tier 3 — API (GraphQL or REST JSON) sources only |

Output: per-source table with totals row.

### `server scrape sync`

Sync all YAML source configs from `configs/sources/` into the `scraper_sources`
database table. Upserts by source name — new sources are created, existing sources
are updated. Requires `DATABASE_URL`.

**`enabled` field preservation:** The upsert query deliberately excludes `enabled`
from the `ON CONFLICT DO UPDATE` clause. This means:

- New sources get their `enabled` value from the YAML config.
- Existing sources **keep their current DB `enabled` value** — a sync will not
  overwrite an admin UI toggle or manual DB change.
- To re-enable a disabled source, update the DB row directly (admin UI or SQL).

```bash
server scrape sync
server scrape sync --sources /custom/path
```

See [Config Storage: YAML + Database](#config-storage-yaml--database).

### `server scrape export`

Export all `scraper_sources` database rows back to YAML files in the sources
directory. Existing files are overwritten. Requires `DATABASE_URL`.

```bash
server scrape export
server scrape export --sources configs/sources
```

See [Config Storage: YAML + Database](#config-storage-yaml--database).

### `server scrape failures`

Query the admin scraper diagnostics API and present failing scraper sources in
table, JSON, or per-source deep-dive format.

This command requires admin authentication — it calls the
`GET /api/v1/admin/scraper/diagnostics` and
`GET /api/v1/admin/scraper/sources/{name}/diagnostics` endpoints. For staging
access, use the JWT exchange and diagnostics example in the
[source discovery guide](source-discovery.md#inventory).

**Auth resolution chain:**
`--key` flag → `TOGATHER_ADMIN_TOKEN` env var → `TOGATHER_ADMIN_API_KEY` env var → `SEL_API_KEY` env var.
The command sends the resolved value as a bearer token. Supply an exchanged
admin JWT for the scraper admin endpoints.

**Server URL resolution chain:**
`--server` flag → `TOGATHER_BASE_URL` env var → `SEL_SERVER_URL` env var → `http://localhost:8080`.

**Flags:**

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--source` | string | `""` | Source name for per-source diagnostics (deep-dive mode) |
| `--limit` | int | `0` | Maximum sources to return (0 = all) |
| `--status` | string | `""` | Filter by run status (e.g. `running`, `completed`, `failed`) |
| `--json` | bool | `false` | Output as JSON instead of table/deep-dive format |

The persistent flags `--server` and `--key` (see [Persistent Flags](#persistent-flags)) also apply.

**Output modes:**

| Mode | Trigger | Output |
|------|---------|--------|
| Table (default) | No `--json`, no `--source` | Tab-separated table: `SOURCE`, `TIER`, `STATUS`, `EVENTS`, `FAILED`, `ERROR`. Includes a status-count summary footer. |
| JSON | `--json` (no `--source`) | Raw JSON array from the diagnostics endpoint. |
| Deep dive | `--source <name>` (no `--json`) | Structured per-source view with latest run, last successful run, event failures, and ICS warnings. |
| Source JSON | `--json --source <name>` | Raw JSON object from the per-source diagnostics endpoint. |

**Examples:**

```bash
# Table of all failing sources (requires admin auth)
# Set TOGATHER_ADMIN_TOKEN and SEL_SERVER_URL using the staging procedure above.
server scrape failures

# Table, filtered by status
server scrape failures --status failed

# Table, limited to 10 sources
server scrape failures --limit 10

# JSON output for scripting/automation
server scrape failures --json | jq '.items[] | {source: .source_name, status: .status}'

# Deep dive into a single source
server scrape failures --source harbourfront-centre

# JSON for a single source
server scrape failures --json --source harbourfront-centre

# Explicit auth and server URL
server scrape failures --server "$SEL_SERVER_URL" --key "$TOGATHER_ADMIN_TOKEN"
```

**Table output example:**

```
SOURCE                          TIER  STATUS   EVENTS  FAILED  ERROR
harbourfront-centre              1     failed   0       0      connection refused
some-venue                       0     failed   12      3      HTTP 502

---
1 sources running
4 sources failed
```

**Deep-dive output example:**

```
Source: harbourfront-centre
URL: https://harbourfrontcentre.com/whats-on/
Tier: 1

Latest run (2026-06-01T14:30:00Z UTC) — failed
  Error: connection refused
  Events found: 0 | new: 0 | dup: 0 | failed: 0

Last successful run (2026-05-31T14:30:00Z UTC) — completed
  Events found: 106 | new: 5 | dup: 101 | failed: 0
```

---

## Tiered Extraction

The scraper uses a tiered strategy, starting with the easiest and most reliable
extraction method.

### Tier 0 — JSON-LD (zero per-site config)

1. Fetch the page via `net/http` (10 MiB body limit, no-redirect client)
2. Check `robots.txt` compliance
3. Parse HTML with `goquery`
4. Find all `<script type="application/ld+json">` blocks
5. Extract `Event`, `EventSeries`, and recognized Schema.org Event subtypes.
   Check both string and array `@type` values in these structures.
   - Top-level objects and arrays
   - `@graph` arrays
   - `ItemList` with event list items
6. Handle multi-occurrence patterns:
   - **URL+Name grouping**: Multiple separate Event objects sharing the same URL and Name (Google's recommended pattern for recurring events) are consolidated into a single EventInput with multiple Occurrences
   - **subEvent unfolding**: `EventSeries` or `Event` objects with inline `subEvent` arrays have their sub-events extracted as Occurrences (URL-only string references are skipped)
   - **eventSchedule**: `Schedule`-based recurrence patterns (RRULE) are deferred to a follow-up
7. Normalize each event (or group) to `EventInput` and submit via batch API

Most modern CMS platforms (WordPress, Drupal, Squarespace) inject schema.org JSON-LD
via SEO plugins. Tier 0 handles these automatically without per-site configuration.

### Tier 1 — Colly CSS Selectors (requires per-site config)

Used when a site lacks JSON-LD or has unreliable JSON-LD quality.

1. Create a Colly collector with rate limiting (1 req/s default) and robots.txt compliance
2. Visit the source URL
3. For each element matching `selectors.event_list`:
   - Extract fields with configured CSS selectors
   - Follow detail page links if `selectors.url` is configured
4. If `selectors.pagination` is configured, match the next link or a container whose first anchor has an `href`.
   When the selector finds no link in the standard HTML parse, Tier 1 also looks for it in `<noscript>` markup.
   The same allowed domains, duplicate URL checks, and `max_pages` limit apply.
5. Normalize extracted text to `EventInput` and submit

**User-Agent:** `Togather-SEL-Scraper/0.1 (+https://togather.foundation; events@togather.foundation)`

### Tier 2 — Headless Browser (requires per-site config)

Used when JavaScript rendering is required and CSS selectors are insufficient or
when the site requires browser-level interaction (e.g. lazy loading, shadow DOM).

1. Launch a Rod-controlled Chromium instance
2. Navigate to the source URL and wait for a configurable selector or fixed delay
3. Extract the rendered DOM with configured CSS selectors (same `selectors` block as Tier 1)
4. Normalize and submit

Headless config block (`headless:`) controls timeouts, wait selectors, and navigation
options. See [Full Config with Tier 2 Headless](#full-config-with-tier-2-headless) below.

### Tier 3 — API: GraphQL or REST JSON (requires per-site config)

Used when a site exposes a structured API. Two variants are supported — exactly one
must be configured per source:

#### GraphQL variant

Used when a site exposes a GraphQL API (e.g. DatoCMS-powered venues).

1. POST a configured GraphQL query to the endpoint (with optional Bearer token)
2. Decode the response envelope: `{"data": {"<event_field>": [...]}}`
3. Map each record to a `RawEvent` using known field names
4. If `url_template` is set, render the Go `text/template` with the raw record to
   produce each event's canonical URL
5. Normalize and submit

Response body is capped at 10 MiB. `User-Agent` header is set to the standard
scraper agent string. Timeout behaviour: `graphql.timeout_ms` applies only when it
exceeds the global request timeout; the larger of the two wins.

#### REST JSON variant

Used when a site exposes a paginated JSON REST API (e.g. Showpass).

1. Issue the configured request: GET by default, or POST with a JSON `body`
   (and `content_type`, default `application/json`) when `method: POST` is set.
   This supports POST-only endpoints such as Tessitura TNEW.
2. Decode the `results_field` array (default: `"results"`) from the JSON response.
   When `results_field` is `"."`, the entire response body is treated as a bare JSON
   array (`[{...}, {...}]`) — used for APIs that return arrays without an envelope object
   (e.g. Showclix S3 buckets). Bare array mode has no pagination support.
    When `flatten: true` is set, `results_field` may instead resolve to an *object*
    whose leaves are arrays of event objects (e.g. Leap's
    `events_by_month.<month>.dates.<day>[]`); the extractor walks the subtree
    depth-first and collects every array-of-objects leaf in sorted-key order.
    Wrapper arrays (e.g. Tessitura TNEW's `productions[]`, where each production
    carries a nested `performances[]` of objects) are descended into — the inner
    arrays, not the wrapper objects, become the events. Arrays of scalars inside
    an event object (e.g. Leap's `price_range` strings) are treated as event
    data, not nested event lists. Limitation: feeds whose *event* objects carry
    array-of-objects fields (e.g. `images[]`, `lineup[]`, `performers[]`) are not
    cleanly flattenable — the leaf heuristic may misclassify such arrays; prefer
    a flat `results_field` for those feeds.
3. Map each item to a `RawEvent` via `field_map` (or identity mapping if none)
4. If `url_template` is set, render the Go `text/template` with the raw item map to
   produce each event's canonical URL
5. Follow `next_field` (default: `"next"`) for pagination until null or `max_pages` reached
6. Normalize and submit

Response body is capped at 10 MiB per page. Timeout behaviour: `rest.timeout_ms`
applies only when it exceeds the global request timeout; the larger of the two wins.

---

### Shared scraper enrichment

Extractors keep the primary record, including its source identity and provenance.
Enrichment separates loading a supplemental document, matching it to the primary
record, and applying the configured fields. Event-page following and calendar
joins share the page loader when they need HTML. An exact calendar join and a
detail-page match still have their own matching and fallback rules.

Tiers 1 and 2 apply detail-page data before normalization because selected dates
and IDs can affect occurrence identity and grouping. Tier 0 can fill descriptive
fields and registration offers after its existing JSON-LD normalization,
grouping, and output limit. Its legacy description follow uses the shared loader
with its existing request policy. Tier 3 can reuse the row stage for enrichment
that needs to precede normalization, once a real source and fixture establish
the matching and field rules. Standalone ICS keeps its calendar recurrence and
identity handling and can use supplemental operations once a source needs them.

#### Registration links from Tier 0 event pages

For a direct Tier 0 listing that omits offers but publishes a registration link
on each detail page, opt in with these settings:

```yaml
selectors:
  jsonld_details:
    max_pages: 20
    registration_url: ".tribe-events-event-url a[href]"
```

This is the Toronto Botanical Garden pattern. Set `max_pages` from 1 to 1000.
The scraper attempts up to that many detail pages for output events without
offers. Before the output limit, it excludes URLs claimed by multiple listing
events. The page and its redirects must stay on the origin of a listing that
published the event. The page must contain one JSON-LD event with a matching URL,
and the CSS selector must match exactly one anchor with an HTTP(S) link.
The scraper stores the link as an offer URL, without retrieving the registration
page or inferring price or availability. Missing or ambiguous data leaves the
listing event intact. Existing offers, source identity, and occurrence identity
are preserved. The legacy `follow_event_urls` pass has its own request policy
and runs independently of this budget. A page eligible for both operations can
be fetched by each pass. Sitemap mode already reads event pages directly and
does not support this setting.

#### Online attendance from Tier 0 event pages

Use `selectors.jsonld_details.online_only` when individual event pages
explicitly identify online-only attendance and publish a registration link.
Configure a selector and matching text for the publisher's attendance notice,
and use `registration_url` to select the public sign-up link. For example,
Toronto Railway Museum identifies Second Tuesday talks as Zoom webinars in the
event description and links to public registration separately. The detail
page evidence can correct an Offline listing with missing location.

For feeds that represent an online marker as a Place, set
`online_location_placeholder` to the exact publisher name used for that marker.
Only use this for a name-only placeholder such as `Online`. A qualifying
event carries the public registration offer. When the publisher has withheld
the direct attendance URL, the scraper adds
`virtualLocationDisclosure: registration_required`. It preserves published
direct attendance URLs and preserves the attendance mode of physical and mixed
records. The registration link and attendance notice must both be present. The detail page is eligible for inspection even when the
listing already contains offers.

Playwrights Guild requires its relative-image extraction fix
(`t_2951f0f4`) before using this configuration on that feed.

### Shared selector enrichment stage

Tiers 1 and 2 share a processing stage at the `RawEvent` boundary. An extractor
provides primary rows and date-selector diagnostics. The stage runs in this
order:

1. Check date-selector quality against all listing rows and retain the warnings.
2. Follow configured detail links and apply selected dates and venues. Detail
   pages can supply a registration URL for the subsequent join and an explicit
   source ID when an event ID pattern is configured. The listing URL and name
   remain available for grouping and fallback identity. Incomplete detail data
   can drop the row with a warning. A fatal detail error returns the listing
   warnings and a zero found count.
3. Record the found count from the surviving rows. For Tier 1, run the optional
   ICS join using the same clock as the subsequent normalization. Fetch the
   calendar, match a unique exact event or registration URL, and apply only the
   configured fields. The optional same-local-date check compares dates in
   the source timezone before applying calendar times. Missing, ambiguous or
   invalid matches warn and may fall back to the listing when required fields
   are satisfied. Cancelled matches and conflicting primary claims are dropped.
   Fatal errors preserve the pre-join found count and accumulated warnings.
4. Normalize and validate the records, including occurrence identities that
   derive from the final start time. Consolidate matching rows by the configured
   occurrence identity or the existing URL and name grouping rules. Apply the
   event limit after grouping. Keep attribution to the primary source and its
   event identity, including for rows enriched from an ICS match.

Detail following and feed joins have separate request and failure policies.
The detail-page budget counts unique event page attempts, and repeat rows reuse
the result. Linked venue requests use their own URL cache, delay and request
timeout. Event and venue requests use the existing same-origin rules, including
redirect hops and the explicitly configured canonical fetch origin when present.
The ICS join follows the configured feed URL and its own client timeout and
body-size bounds. When the join loads an event page, it checks the configured
path pattern and uses the same linked-page fetch helper to guard the origin.
The final event limit is independent of these fetch budgets.

Before enabling another extractor with a supplemental feed, use a real source
and a local fixture. Civic Tech Toronto's listing and calendar fixtures provide
a reference for verifying primary keys and provenance at the `RawEvent`
boundary, followed by grouped occurrences, warnings, fallback, and fetch counts.

## Source Configuration

Scraper sources are config-only. Add or update a source by declaring its URLs,
selectors, field mappings, and settings in YAML. Keep Go extraction code
reusable across sources. If the current configuration cannot express a source,
extend the shared configuration and extraction pipeline before onboarding it.
Do not add Go adapters or dispatch methods dedicated to individual organizers.

Source configs live in `configs/sources/*.yaml`. The `_example.yaml` file is a
fully-documented template. Sources starting with `_` are ignored by the loader.

### Event licence and attribution

Declare the publisher's licence in the source YAML. Supply the publisher's required
credit and notices in `attribution_text` and link to the credited material or
catalogue in `attribution_url` if available. The scraper carries these fields
into event ingestion. Public event listings and details display the credit and
canonical licence link. Contributions remain individually attributed after merging.

Deploy the server and apply its database migrations before syncing a config that
uses attribution. Run `server scrape sync` on the upgraded server after changing
YAML so scheduled runs see the stored config. On staging and production this sync
is part of deployment. Review any reported feed licence conflict before scraping.
The Toronto migration corrects existing records identified by this feed's provenance.

For a staging smoke check, validate and dry-run the source with
`server scrape source --source-file <path> --dry-run --verbose`. Ingest a staging
sample and verify the credit and licence link on the event detail and its listing.
Request the public event as JSON and JSON-LD and verify that it carries the same
attribution. For mixed terms, verify that each contributor's credit is visible.

The [City of Toronto Festivals & Events catalogue](https://open.toronto.ca/dataset/festivals-events/)
uses `OGL-Toronto`. The catalogue's sample replay covers attribution even when
the configured C3 endpoint yields only past events. The December 2026 dry run
received 1,000 rows on one page and found no eligible events after filtering past
occurrences. Feed coverage and venue extraction require separate verification.
The required statement links to the [Open Government Licence – Toronto](https://open.toronto.ca/open-data-licence/).

### Per-Feed Provenance and Source Identity

A registered feed has a durable source UUID, a canonical normalized URL, and
any previously registered aliases retained by an explicit feed move. The
`sources.feed_url` and `sources.base_url` fields project the canonical URL,
including its path. The name is a human-readable label. Ingest and `server scrape
sync` use the same resolver, so a config rename reuses the row even before its first
event. Ingest initializes labels only when creating a row; subsequent submissions
preserve the existing label, including `unknown` and legacy labels. Only explicit
config sync authorizes a rename, after validating existing trust and license. An
initially unnamed feed therefore keeps `unknown` until config sync supplies its label.
When same-policy configs share a feed, the most recently synced config supplies the
label. Ordinary reconciliation preserves existing labels. Two paths on one host resolve
independently unless an operator registers a move. Query-filtered views of the
same path share a row. Normalization strips query strings, fragments and trailing slashes,
and preserves host spelling, matching the event identity rule below.

Migration `000060` adds the nullable unique `feed_url` key without rewriting old
attributions. The resolver can adopt a legacy row whose full `base_url` matches the
feed and which does not own another feed. A mixed-feed host catch-all is not adopted.
Existing trust and license values survive adoption; resolving a new name does not
replace operator policy. Warning suppression stays on `scraper_sources` and travels
with scraper input; it is not a column on `sources`.

#### Moving a feed to a new URL

Deploy the feed URL migration and switch all sync and ingest writers, including
manual commands and available rollback binaries, to the mapping-aware version.
Confirm the new location belongs to the same publisher and calendar, and compare
upstream IDs for known events. Then preview with `server source move`, apply the
verified move, change the scraper fetch URL, and sync the config. During a config
rollback, sync may fetch the old alias while retaining the new canonical URL.
See the [operator reference](../../skills/configure-source/references/feed-url-changes.md)
and [source feed moves](../../specs/003-scraper/source-feed-moves.md).

Existing event links remain in place across a move. Use explicit link repairs
for active events whose old link is confirmed broken and whose replacement is
verified. New events use the link supplied by the feed.

#### Reconciling historical source rows

These commands use `DATABASE_URL` directly and require the complete YAML inventory
(default `configs/sources`; override with `--sources`). The database config inventory
also protects configured sources. A missing or invalid YAML inventory fails closed.

Reconciliation is an offline maintenance operation. Stop new scraping/submission
work, drain in-flight jobs and requests, then stop all application slots and other
writer processes, including scheduled and manual CLI jobs. Keep PostgreSQL running.
Use an updated standalone or one-shot repair CLI with the complete config inventory;
`remote.sh` cannot exec into an application container that has been stopped.

Take the verified pre-repair backup, preview and apply the repair, then require a
second preview with no further moves and a clean audit **before** restarting updated
writers. If verification fails, keep writers stopped and investigate. Planned downtime
is acceptable for this rare operation; online repair is not supported. The repair's
transaction locks alone do not invalidate a previously resolved source ID, so merely
pausing the scheduler or leaving an old blue/green slot running is insufficient.
There is no automatic stop/drain flag. See the
[maintenance procedure](../../specs/003-scraper/source-repair-coordination.md) and
[cleanup retrospective](../operations/source-feed-reconciliation-retrospective.md).

```bash
server source audit --json
server source preflight --sources configs/sources --json
server source reconcile --json-report                  # preview; transaction rolled back
server source reconcile --json-report --confirm        # apply after inspecting preview
server source reconcile --json-report                  # verify no further moves
server source reconcile --json-report --use-config-trust # preview explicit trust-only repair
server source prune-empty --json-report                # preview safe orphan cleanup
server source prune-empty --json-report --confirm      # retire eligible orphans
```

`source preflight` is a read-only inventory of incoming YAML policy versus the
registry. Each entry reports the config label, normalized feed, resolved source
UUID (when present), stored/configured trust and license, and typed conflicts:
`trust_mismatch`, `license_mismatch`, `configured_policy_conflict`,
`canonical_ownership_conflict`, or `invalid_feed`. Equivalent CC0 aliases match;
license versions remain distinct. Different warning suppressions do not conflict.
Persisted scraper configs supply legacy ownership evidence but their old policy
does not override incoming YAML. New feeds without an existing owner are valid.
The command uses a read-only database transaction, exits nonzero on any conflict,
and changes no labels, registry rows, configs, keys or provenance. It has a
one-minute timeout and strips credentials/query tokens from report URLs and errors.
Resolve conflicts explicitly before sync; preflight never adopts configured trust
or licenses automatically. This check describes its snapshot, not a writer barrier;
sync still validates policy when it writes.

Reconciliation maps `event_sources.source_url` to the canonical feed row, retaining
attribution ids, URLs, source event ids and payloads. It reports before/after counts
and the SQL used. It registers configured feeds with their trust/license policy;
conflicting policies among configs sharing one normalized feed are reported and
left unchanged. Destination policy mismatches are also retained for operator review.
`scrape sync --json` includes per-config `error_details` when registration fails,
with URL credentials/query tokens redacted. A trust mismatch requires an explicit
operator decision: `source reconcile --use-config-trust` previews adoption of the
unambiguous configured trust value, and adding `--confirm` applies it. This option
records source id, feed, name and old/new trust in the report and changes only trust;
license disagreement remains unresolved. Take a verified full database snapshot and
retain the report before applying. Shared host catch-alls are not changed in place.

Scraper suppression settings are never rewritten. Field provenance and change records
move only when the event/old-source pair identifies one destination.

Sitemap attributions can identify individual detail-page feeds even when a config names
a listing URL. Reconciliation registers the stored detail URL itself, using unambiguous
configured ownership or exact legacy feed evidence. For unconfigured feeds, all
contributing rows must agree on the stored trust/license policy. It never infers feed
ownership from a shared host or copies catch-all credentials/config across feeds.
Ambiguous operational settings or conflicting policies leave a per-feed unresolved
report with attribution counts and a reason; original rows and metadata remain.

When moving an attribution would collide with an existing
`(event_id, source_id, source_url)` row, reconciliation archives the complete original
attribution and original source metadata before removing the duplicate live attribution.
The archive records the canonical attribution id, preserves both payload histories and
is included in before/after counts. The canonical live attribution is retained unchanged.
Migration `000061` creates this archive. Preview rolls archive writes back too.
Ambiguous or colliding field history stays on the original row and is reported.
A second repair makes no further moves or archives. No event identity, occurrence,
or event date is changed.

Cleanup classifies zero-event rows as configured-but-idle or orphaned and reports
protected metadata separately. It deletes only unreferenced orphan rows with default
policy and no operator metadata. Config names and feed URLs from both inventories
protect idle rows; event attribution, field provenance, change records and API keys
protect referenced rows. Trust, license, config, authentication, contact, rate-limit,
notes and inactive-state metadata prevent silent retirement.

<a id="event-identity-feed-url-sourceeventid"></a>

### Exact event identity

Exact matching uses the canonical source UUID, the publisher's event ID
(`source.eventId`, stored as `event_sources.source_event_id`), and the
synthetic classification. The source registry resolves the observed feed URL to
a UUID. A feed move retains the old URL as an alias of the same UUID.
Unregistered URLs and disputed identities on unmoved feeds use legacy feed-URL
matching. The source audit reports disputed keys.

CSS sources normally use the event URL as their source ID. If a publisher moves
to a new origin while keeping its event paths, preserve historical IDs with the
[URL-based event ID mapping](../../configs/sources/README.md#url-based-event-ids-after-an-origin-change).

For a publisher that recycles event URLs, `selectors.occurrence_id` can select a stable publisher
occurrence identifier as text or an attribute (such as `.ticket::data-id`).
The scraper prefixes it with `occurrence:` and retains the public URL separately.
Events missing the configured ID are skipped. Verify that IDs distinguish
same-day sets and remain stable across reschedules before enabling this option;
when publisher IDs are unavailable, `selectors.occurrence_id_from_start: true`
uses a hash of the detail URL and published start instant. It requires an
explicit year, time, and URL selector. The URL is hashed exactly as extracted:
changes to its scheme, slash, query, or spelling create a new ID and require
reconciliation. Different start times distinguish same-day sets, but
the same URL and instant cannot distinguish separate sets. Rescheduling changes
the ID and creates a new event, so the old occurrence requires reconciliation.
The two identity options are mutually exclusive. Enabling either changes source
IDs, so existing ingested events need a migration or reconciliation plan to
avoid duplicates.

**Feed URL form: the feed is `scheme://host/path`, and the compare ignores trailing
slashes on both sides. Query strings and fragments are dropped before the URL is stored.**
`source.url` goes through the same validation normalisation as every other URL
(`internal/domain/events/normalize.go` strips query and fragment), so
`event_sources.source_url` holds the normalized `scheme://host/path` form of
the observed URL. Trailing slashes are ignored for resolution and legacy exact
matching.

What follows from that:

- `https://example.com/eventslist/` and `https://example.com/eventslist` are the same
  feed, in either direction. This matters: thousands of `event_sources` rows predate the
  rule and store a trailing slash, while the live configs may not (or vice versa). The
  tolerant comparison matches them **without a backfill**.
- **Two configs whose URLs differ only by query string or fragment are the same feed.**
  `.../rss/events?types=A` and `.../rss/events?programs=B` both store `.../rss/events`,
  so an event returned by both is one event with two attributions. This is deliberate:
  the five TPL BiblioCommons configs are filtered views over one catalogue, and
  **5,981 of 6,188 TPL events are currently seen by more than one TPL config** (staging, 2026-11-09) — treating
  the views as separate feeds would duplicate every one of them. The accepted risk is an
  upstream that reuses its event ids per query-scoped feed; no current source does, and
  `TestSourceConfigs_FeedIdentityCollisions` fails when two configs collapse onto one feed
  identity unless the pair is explicitly allowlisted.
- Different paths have separate identities unless they are registered as URLs of
  the same source.
- An uppercase host only matches another URL spelled the same way (validation does not
  lowercase the host on this field).

Provenance is append-like and **the stored URL is never rewritten after validation**:
`event_sources.source_url` keeps the normalised form it was written with, so re-scraping
a feed refreshes the existing `(event_id, source_id, source_url)` row through the unique
index instead of adding a second one. Do not "clean up" stored feed URLs to match a new
lookup rule — the write path and the upsert key have to agree.

**Legacy rows cannot be given their query back.** Everything above describes rows written
from now on. For `event_sources` rows ingested before this rule the per-config query string
was never persisted — it is not in `source_url`, and the attribution payload stores the
*normalised* input, so it is not recoverable from `payload` either. There is no backfill;
the only surviving distinction for those rows is `source_id`, i.e. which config produced
the attribution. Treat early attributions as "this feed family", not "this filter".

Historical attributions can refer to fragmented source rows. Exact matching
resolves their observed feed URLs to the canonical source where possible. See
[per-feed provenance](#per-feed-provenance-and-source-identity) for explicit
reconciliation and [source feed moves](../../specs/003-scraper/source-feed-moves.md)
for URL changes.

Consequences:

- **A rename on its own renames our event.** The next observation of the same
  exact identity updates the existing event's name and keeps its ULID
  and URL. Ingest recomputes the dedup hash when the incoming venue and start date,
  combined with the previous name, reproduce the stored hash. That rewrite refreshes
  the pending review row's hash in the same transaction and preserves decided rows
  as review history. Admin name edits preserve the ingest hash because an editorial
  edit lacks the original venue key and date representation used for matching.
- **Venue or schedule changes go to review.** A different venue or a reported
  occurrence that differs from the stored schedule produces the
  `feed_schedule_changed` warning on the existing event. Its stored venue,
  occurrences, name, and dedup hash are preserved, even when the same submission
  also proposes a rename. A rolling feed may omit stored occurrences. Those
  omissions alone do not trigger review.
- **When the venue and schedule agree, other fields follow trust-based auto-merge.** This covers `description`,
  `image_url`, `public_url`, `event_domain`, and `keywords`. For moved feeds,
  ingest preserves existing public links. A lower-trust
  feed that owns the id can still rename an event when its venue and schedule agree.
- **A rename therefore overwrites an admin-edited name.** That is a known, temporary
  conflict with curator protection: [specs/006-curator-protection/plan.md](../../specs/006-curator-protection/plan.md)
  makes curated events route source updates to review; until it lands, the feed name wins.
- **A duplicate key prefers a live twin when one exists.** If a consolidation left the
  tombstone as the only match (see below), the lookup returns it.
- **The same `sourceEventId` from a genuinely different feed is a different event.** Two
  feeds may reuse one id namespace (every Google Calendar event id carries its calendar's
  domain), so the canonical source UUID keeps the two scopes separate. Two
  independent feeds on the same host have separate UUIDs.
- **Historical source rows can carry different policies.** Reconciliation preserves
  configured policy and reports conflicting or ambiguous records for operator review;
  suppression remains attached to scraper config.
- **Empty `sourceEventId`** has no feed identity to match, so ingest falls through to the
  dedup-hash path; ingest validation rejects a `source.url` without `source.eventId`
  anyway.

**Tombstone gap (open).** The lookup prefers a live twin when both rows match the key, but
it does not resolve `merged_into_id`. `MergeEvents` soft-deletes the duplicate without
moving its `event_sources` rows, so after a consolidation the tombstone can be the **only**
match and the next scrape updates a deleted event. Tombstone resolution is tracked by
[specs/006-curator-protection/plan.md](../../specs/006-curator-protection/plan.md).
Filtering deleted events in this lookup is not the fix: the retired event still owns the
attributions, so skipping it would re-create the occurrences that consolidation
deliberately retired. The fix is to follow `merged_into_id` to the canonical event (or move
the attributions), not to hide tombstones.

### Minimal Tier 0 Config

```yaml
name: "My Arts Venue"
url: "https://example.com/events"
tier: 0
domain: arts
enabled: true
```

### Multiple Entry-Point URLs (any tier)

Use `urls` instead of `url` when a source's events are spread across multiple pages:

```yaml
name: "Multi-page Venue"
urls:
  - "https://example.com/events/music"
  - "https://example.com/events/theatre"
tier: 0
domain: arts
enabled: true
```

`url` and `urls` are mutually exclusive. All listed URLs are scraped in sequence
during a single run.

### Full Config with Tier 1 Selectors

```yaml
name: "My Arts Venue"
url: "https://example.com/events"
tier: 1
schedule: "daily"         # daily | weekly | manual
trust_level: 5            # 1–10, maps to SEL source trust
license: "CC-BY-4.0"
attribution_text: "Events supplied by My Arts Venue. Event data normalized by Togather."
attribution_url: "https://example.com/events"
domain: arts
enabled: true
event_url_pattern: "/events/*"   # Colly URL filter
max_pages: 10                    # Pagination safety limit

selectors:
  event_list: "div.event-card"
  name: "h2.event-title"
  start_date: "time[datetime]"   # Prefers datetime attribute
  end_date: "time.end-time[datetime]"
  location: "span.venue-name"
  description: "p.event-description"
  url: "a.event-link"
  image: "img.event-image"
  pagination: "a.next-page"
```

#### Explicit date and time fields

For CSS sources whose publisher separates calendar dates and clocks, configure
`selectors.explicit_date` to assign each field a role instead of relying on the
`date_selectors` grab-bag. The `date` selector is required; `start_time`,
`end_time`, and `doors_time` are optional. Each field accepts a `selector` (the
usual `::attribute` syntax is supported) and an optional RE2 `pattern` with
exactly one capture group. Only that captured substring is parsed. For example:

```yaml
selectors:
  event_list: ".event"
  name: ".title"
  explicit_date:
    date:
      selector: "img::src"
      pattern: '(\d{4}-\d{2}-\d{2})'
    start_time:
      selector: ".time"
    doors_time:
      selector: ".doors"
      pattern: 'Doors: (\d{1,2}:\d{2} [AP]M)'
```

The date field must capture a calendar date; clock fields must capture only a
clock. The venue timezone applies, including daylight saving time. A missing end
clock produces no end date. Doors are stored as `doorTime`; they do not become
the show start unless `use_doors_as_start: true` is explicitly set. This option
is appropriate only where the source intentionally publishes doors as its event
time. Explicit fields take precedence over the legacy date selectors. Configure
and validate these fields against the actual publisher before enabling a source.

#### Dates from listing detail pages

When an index contains stale or incomplete dates, CSS sources can opt into
`selectors.detail_pages` to read dates from each linked event page. Tier 1 and Tier 2 default to HTTP CSS extraction for detail pages, which reads
server-rendered HTML. Tier 2 date recovery can render the detail page in Chromium. The listing's `selectors.url` is required. For example:

```yaml
selectors:
  event_list: ".event"
  name: ".title"
  url: "a"
  detail_pages:
    max_pages: 30
    selectors:
      event_list: "article"
      name: "h1"
      explicit_date:
        date:
          selector: ".published-date"
        start_time:
          selector: ".show-time"
```

`max_pages` is required (1–1000) and bounds distinct detail requests per run;
repeated links reuse their first result. Details and redirects must stay on the
same scheme, host, and port as a listing URL. Requests respect robots.txt,
rate limiting, cancellation, and the scrape request timeout. With standard detail event selectors, each detail must produce one event with a
parseable date. The recovery mode below can import multiple sessions. Failed, disallowed, or capped
listings are omitted with a `detail_pages_incomplete` warning; they never fall
back to the potentially stale listing clock. The public event URL and source
feed provenance remain those of the listing. Sitemap sources do not support
this option. Compare detail values and page caps with the live publisher before
enabling a source.

To recover missing listing dates, set `recover_missing_dates: true` under
`detail_pages` and configure its nested CSS selectors. The scraper keeps a
listing group as published when it already has a parseable start. For an
undated group, the detail page must match exactly one event container. Use
`date_selectors` inside that container when the publisher lists multiple
sessions. Only parseable sessions are imported, using the listing's title,
URL, and event identity. A detail that fails or supplies zero valid sessions
leaves the group omitted and adds a `detail_pages_incomplete` warning.
This mode uses grouped occurrences. It omits an undated group if its link is
shared by listings with different event names. Recovery requires CSS dates and
is incompatible with calendar, venue, or organizer detail extraction,
per-occurrence IDs, and a detail event ID pattern.

When the date and clocks are published in separate fields within each session,
set `detail_pages.occurrence_list` to the session selector and configure
`detail_pages.selectors.explicit_date` relative to each session. This keeps
each date paired with its own clocks and allows use of a publisher-supplied
year.

Tier 2 recovery can set `detail_pages.render_browser: true` when the linked
pages require Chromium. Browser detail pages use the source's browser
settings, the detail event container as the wait selector, and the same
request budget as HTTP details. Detail URLs must be on the listing origin
and resolve directly. Verify browser detail pages in a live dry run.

#### Composite Date Selectors (`date_selectors`)

When a site doesn't use `<time>` elements (common with CSS Modules frameworks
like Ticket Spot), use `date_selectors` to extract date and time text from
multiple DOM elements. The smart date assembler combines the fragments into
RFC 3339 start/end datetimes.

```yaml
selectors:
  event_list: "[class^='list-'] > div"
  name: "[class^='title-']"
  url: "a[href*='eventbrite']"
  # Extract date and time from separate elements:
  date_selectors:
    - ".first [class^='time-container-']"                    # e.g. "Thu 5th March"
    - "[style*='display: flex'] [class^='time-container-']"  # e.g. "9:30 PM"
```

**How it works:**

`date_selectors` uses a **grab-bag** model: you can list any number of date and
time selectors, and the smart date assembler figures out the correct data from
whatever matches. This is especially useful when a site has multiple possible
locations for date/time information.

1. Each selector in `date_selectors` extracts text from within the event card
   (selectors that don't match are recorded as empty — index `i` always
   corresponds to `date_selectors[i]`)
2. **Pipe-separated fragments** (`date|time`): If a selector's text contains a
   pipe character (`|`), the fragment is split on `|` and each part is parsed
   independently — useful when a single DOM element contains both a date and a
   time separated by a pipe (e.g. `<span>March 5, 2026 | 7:30 PM</span>`)
3. Text fragments are classified as date-only, time-only, or combined
4. **Time range detection**: The assembler detects time ranges using dash/en-dash
   separators with AM/PM propagation (e.g. `"7:00 - 9:00 PM"` → start time 7:00 PM,
   end time 9:00 PM). When a time range is found, both sides contribute to start/end
   assembly.
5. The assembler strips ordinal suffixes (`1st`, `2nd`, `3rd`, `th`), removes
   day-of-week prefixes, recognises month names, and handles 12h/24h time formats
6. First date + first time = `startDate`; second time or second date = `endDate`
7. Missing year is inferred (current year, or next year if >30 days in the past)
8. Timezone comes from `DEFAULT_TIMEZONE` env var (default: `America/Toronto`)
9. When selectors fail, quality warnings include first-container diagnostics
   showing exactly what each selector found (see [Quality Warnings](#quality-warnings))

When `date_selectors` is set, it takes priority over `start_date`/`end_date`.
If `date_selectors` produces no result, the scraper falls back to `start_date`/`end_date`.

JSON-LD and the `start_date`, `end_date`, and `date_selectors` fields accept
ISO 8601 timestamps with compact numeric UTC offsets. For example, the scraper
converts `2026-12-10T16:00:00-0500` to `2026-12-10T16:00:00-05:00` before ingest.
For selector-based timestamps without an offset, the scraper applies the source
timezone.

#### Multi-Occurrence Consolidation

When an event detail page (or listing card) contains a **table of performance dates**
(e.g. Luminato Festival, theatre run schedules), `date_selectors` extracts one
`RawEvent` per row. The scraper then groups these by `(URL, Name)` and consolidates
them into a single `EventInput` with multiple `Occurrences` — each occurrence carrying
its own start date, end date, and status.

This happens automatically across all code paths (Tier 1, Tier 2, sitemap-based
discovery). No special configuration is needed beyond a correctly-scoped
`date_selectors` config that matches per-row elements.

For Tier 1 cards that publish one date label followed by several showtimes on
that date, set `date_selectors_repeat_singletons: true` alongside at least two
`date_selectors` under the listing's `selectors`. A date selector that matches
exactly one element contributes that value to every row in the card. Selectors
with multiple matches still contribute their values in row order. Verify that
the singleton values apply to all rows in the dry run.

**Grouping rules:**

- Events with the same URL and name are grouped and consolidated into one event
  with multiple occurrences.
- Events with an **empty URL** are never grouped (each row becomes its own event)
  to avoid merging unrelated events that happen to share a name.
- Within a group, rows with unparseable dates are silently skipped from the
  occurrence list; the group succeeds as long as at least one row has a valid date.

#### Multi-Element Description Selectors (`description_selectors`)

When a site's event description is split across multiple elements (e.g., a summary
paragraph + full description + "more info" section), use `description_selectors` to
extract and concatenate text from all selectors. This solves the truncated description
problem where only preview text is captured (srv-nojwn).

**This is the preferred approach.** The single `description` field is deprecated
and will be removed in a future version. Configs using `description` will emit a
validation warning prompting migration to `description_selectors`.

```yaml
selectors:
  event_list: "div.event-card"
  name: "h2.event-title"
  # Extract description from multiple elements, concatenated in order:
  description_selectors:
    - ".summary"              # Lead paragraph
    - ".full-description"     # Expanded content
    - ".more-info"           # Additional details
```

**How it works:**

1. Each selector in `description_selectors` extracts text from within the event card
2. Non-matching selectors are skipped (no empty placeholders)
3. All matched text fragments are concatenated with spaces in selector order
4. If no selectors match, the description is empty (no crash)

**Precedence (deprecated):**

The single `description` field is kept for backward compatibility but is deprecated.
When both are set, `description` takes precedence (becomes the only element in
`DescriptionSelectors`), and a validation warning is emitted. This ensures a
single extraction code path in Tier 1 and Tier 2. Migrate to `description_selectors`
to silence the warning.

**Example:**

For HTML:
```html
<div class="event">
  <h2 class="title">Art Exhibition</h2>
  <p class="summary">Join us for an amazing exhibition.</p>
  <div class="full-description">This event features works from local artists.</div>
  <p class="more-info">Free admission.</p>
</div>
```

With `description_selectors: [".summary", ".full-description", ".more-info"]`:
→ Description = "Join us for an amazing exhibition. This event features works from local artists. Free admission."

### Quality Warnings

The scraper performs automatic quality checks during extraction and reports warnings
in the dry-run output. Use `--verbose` to see individual event details alongside
quality warnings.

```bash
# Verbose dry-run — the primary validation workflow
SCRAPER_HEADLESS_ENABLED=true ./server scrape source lula-lounge \
  --source-file configs/sources/lula-lounge.yaml --dry-run --verbose
```

#### Warning Types

| Warning Code | Trigger | Meaning |
|-------------|---------|---------|
| `date_selector_never_matched` | A `date_selectors` entry matched 0 events | The CSS selector is wrong — inspect the DOM and fix it |
| `date_selector_partial_match` | A `date_selectors` entry matched some but not all events | The selector may need to be more general, or some events genuinely lack that element |
| `all_midnight` | All extracted events have `T00:00:00` start times | Time extraction failed — the time selector is broken or missing |
| `max_pages_reached` | A paginated `event_feed` or `bibliocommons_rss` source reached its page cap with a possible successor | The feed may continue beyond the configured cap |
| `result_truncated_by_limit` | An `event_feed` or `bibliocommons_rss` source exceeded the per-run limit | Only the first N events were kept; raise `scraper_config.max_batch_size` or the CLI `--limit` if that is unintended |

When a `date_selector` fails, the warning includes **first-container diagnostic
detail** showing what the selector found (or didn't) in the first event container:

```
date_selector_never_matched: selector #2 (".time") matched 0/57 events — first container: no element found for this selector
date_selector_never_matched: selector #3 ("[data-time]") matched 0/57 events — first container: element found but text was empty
date_selector_partial_match: selector #1 (".date") matched 42/57 events — first container: "Thu 5th March"
```

This tells you whether the selector failed to match any DOM element, matched an
element with empty text content, or what text it extracted. This is especially
useful for debugging grab-bag `date_selectors` configs where multiple selectors
target different possible date/time elements.

Warnings are logged to stderr and also attached to the `ScrapeResult` as
`QualityWarnings []string` for programmatic consumption. They do **not** prevent
event ingestion — they are advisory signals for selector debugging.

### Full Config with Tier 2 Headless

```yaml
name: "JS-Rendered Venue"
url: "https://example.com/events"
tier: 2
domain: arts
enabled: true

headless:
  wait_selector: "div.event-card"   # Wait for this element before extracting
  wait_timeout_ms: 15000            # Max ms to wait for wait_selector (default: 10000)
  wait_network_idle: true           # Also wait for XHR/fetch requests to settle
  undetected: false                 # Enable stealth evasions for bot-detection bypass
  # iframe:                         # optional — extract content from a cross-origin iframe
  #   selector: "iframe[title='Ticket Spot']"  # CSS selector for the target iframe element
  #   wait_selector: ".events-container"         # wait for content inside iframe
  #   wait_timeout_ms: 10000                      # timeout for iframe content (default: 10000)
  # intercept:                        # optional — capture API responses instead of DOM scraping
  #   url_pattern: "api\\.example\\.com/events"  # Go regex matching intercepted URLs
  #   results_path: "data.events"                # dot-notation path to events array in JSON
  #   field_map:                                 # map RawEvent fields to source JSON keys
  #     name: "title"
  #     start_date: "dates.start"
  #     location: "venue.name"

selectors:
  event_list: "div.event-card"
  name: "h2.event-title"
  start_date: "time[datetime]"
  url: "a.event-link"
```

When `iframe:` is set, the scraper uses Chrome DevTools Protocol (CDP) frame navigation
to enter the iframe's execution context and extracts HTML from the iframe. CSS selectors
in `selectors:` then apply to the iframe DOM, not the parent page. This enables
extraction from cross-origin iframes such as Ticket Spot (Wix embed) and Elevent.

### RSS and Atom event feeds (`extraction_method: event_feed`)

Use this method with RSS 2.0 items or Atom 1.0 entries that publish the actual
event start. For example, an RSS item with
`<calendar:start xmlns:calendar="urn:example:events">2026-07-12T19:00</calendar:start>`
can use this configuration.

```yaml
name: example-community-calendar
url: https://example.org/calendar.xml
extraction_method: event_feed
schedule: daily
trust_level: 5
license: CC0-1.0
timezone: America/Toronto
default_location:
  name: Example Community Centre
  address_locality: Toronto
feed:
  namespaces:
    event: urn:example:events
  start_date: event:start
  end_date: event:end
enabled: false
```

The scraper maps RSS `title`, `description`, `guid` and `link`, or Atom
`title`, `summary` (falling back to `content`), `id` and the alternate link.
The resolved link is the event ID if the feed omits an ID. Relative links
resolve against the feed URL and any inherited `xml:base`. Use
`default_location` when all entries share a venue.

- `feed.start_date` is required. `feed.end_date` is optional. Paths match
  child elements relative to the entry. Slash-separated paths such as
  `event:timing/event:start` traverse nested elements. A prefix is a key in
  `feed.namespaces` and matches the namespace URI regardless of the spelling
  in the feed. Unprefixed paths match elements without a namespace. To map
  an Atom element, bind its namespace URI
  `http://www.w3.org/2005/Atom` to a prefix.
- Event dates accept RFC 3339 or local timestamps such as
  `2026-07-12T19:00`. Set `feed.date_layout` to a Go time layout when the
  feed uses another format. The source timezone supplies the offset for
  local times. The scraper reports and skips missing or invalid start dates.
  Invalid end dates produce a warning and are omitted. Publication and update
  timestamps never supply event dates by default.
- The default is a single request. Set `feed.page_param` to a numbered query
  parameter (for example, `page`) to request pages starting at 1. Existing
  query parameters are preserved. Pages are requested serially at least 500 ms
  apart, measured from request start to request start. Retries use separate
  backoff. An empty page or a page containing only
  previously extracted IDs ends the walk. A nonempty, non-repeating last page
  at `max_pages` (default 10) reports `max_pages_reached`. If a fetch fails
  after retry, the scrape fails with the page number and submits no partial
  output. Automatic traversal of next links and cursors is currently unsupported.
- Every fetched page is processed without a date cutoff. The downstream
  past-event guard filters already-ended events, and the per-run submission
  limit is applied to the remaining events.

Generic feeds use explicit date mappings so operators can add feeds without
code and configuration validation can catch unknown namespace prefixes. The
BiblioCommons profile packages its venue, registration, cancellation and
description rules in one tested mapping. Both paths share HTTP retry and
numbered traversal. Other scraper methods retain their own fetch policies.

To try the BiblioCommons profile, replace `extraction_method: bibliocommons_rss`
with `extraction_method: event_feed` and add `feed: {profile: bibliocommons}`.
The profile supplies all mappings and uses the existing `page` parameter.
Any nonempty, non-repeating page at the cap produces a coverage warning for
the profile. The submission limit follows past-event and exclusion filtering.
Keep the URL and other source settings, and compare a dry run with the legacy
configuration before syncing the replacement. For high-volume feeds, verify
a natural endpoint using a safety cap beyond the observed page count, and
check both job timeout and batch limits. Existing `bibliocommons_rss` configs
remain supported. Apply migration 000072 for event feed configuration and
migration 000073 for source job timeout overrides before syncing configs.

### BiblioCommons RSS (`extraction_method: bibliocommons_rss`)

For BiblioCommons library calendars (e.g. Toronto Public Library). Like `ics`, it is
orthogonal to tiers: the URL is a filtered events RSS feed and `tier`/`selectors` are ignored
(validation warns if set).

```yaml
name: "tpl-career-job-search"
url: "https://gateway.bibliocommons.com/v2/libraries/tpl/rss/events?types=68b050d1023ff32800756704"
extraction_method: bibliocommons_rss
schedule: "daily"
trust_level: 8
license: "CC0-1.0"
domain: education
timezone: "America/Toronto"
max_pages: 6        # 25 items/page; paging stops at the first empty (or repeated) page
enabled: false
```

Behaviour: sets `?page=N` (other query params are preserved), identifies as
`Togather-SEL-Scraper`, uses venue-local times, maps `bc:location` to a place with
address + coordinates, virtual events to a `VirtualLocation`, categories to keywords
(language categories to `inLanguage`), registration state + room into the description, and
skips cancelled events (reported as quality warnings). The channel title
(`Events | <Library>`) becomes the organizer. RSS configs with the same normalized
feed URL share one canonical provenance source; query filters do not identify separate
rows. Different feed paths on the same host remain distinct. See
[event-platforms.md §23](event-platforms.md#23-bibliocommons-public-libraries) for the feed
shape, filter ids and the terms/licence notes. `extraction_method` is constrained in the DB
(migration 000053), so run `make migrate-up` before `server scrape sync`.

#### Coverage caps and truncation warnings

Two independent caps can limit how many events a run collects. Both emit a quality
warning instead of dropping events silently:

- **`max_pages` is a hard cap per source.** The extractor requests numbered
  pages up to this cap. If the final page is nonempty and adds new items,
  `event_feed` emits `max_pages_reached` because the feed may continue.
  Legacy `bibliocommons_rss` emits this warning when the final page is full.

- **`scraper_config.max_batch_size` is a per-run cap.** The scheduled job passes it as
  `ScrapeOptions.Limit` (the CLI `--limit` flag sets the same cap), and the extracted
  list is truncated to that many events before submission. When `len(events) > limit`,
  the first `limit` events are kept (the truncation behaviour is deliberately unchanged)
  and a
  `result_truncated_by_limit: extracted X events but limit is Y; keeping the first Y`
  warning is emitted. It is recorded once through the run's quality warnings (see the
  persistence note below), not as a separate log line. Raise `max_batch_size` if a
  source routinely exceeds it.

Both warnings are part of the run's quality warnings and are persisted in
`scraper_runs.metadata` as `ics_warnings` (see
[Database Run Tracking](#database-run-tracking)), so a completed run record shows the
caps that were hit.

### Reusable linked details and supplemental feeds

#### Venue names embedded in other text

Tier 1 and Tier 2 listing selectors can use `location_pattern` when the published
venue occupies part of the text or attribute matched by the CSS `location`
selector. Supply a Go regular expression with exactly one capture group. The
scraper uses the trimmed capture from the first match. In text extraction,
`<br>` becomes a newline. A
missing match leaves the extracted location empty, so any configured default
venue can still apply.

```yaml
selectors:
  location: "h4.program-date"
  location_pattern: '^[^\r\n]*?\|[ \t]*([^\r\n]+)'
```

This example extracts the venue after `|` on the first line. Check that the
venue and the extracted start time describe the same performance.

#### Linked event and venue details

For a Tier 1 or Tier 2 listing where event URLs expose details missing from the
listing cards, configure `selectors.detail_pages`. By default, the scraper
follows the primary event URL on the same origin. It extracts detail fields with the
configured selectors, and merges the dates and other configured values into the
listing record. `selectors.detail_pages.max_pages` caps fetched detail pages;
`selectors.url` must extract the primary event URL. A detail fetch that fails,
exceeds the cap, or lacks a parseable date when detail event selectors are
configured drops that listing and adds a `detail_pages_incomplete` warning.
The detail URL remains the public event URL, and the listing remains the
canonical feed URL. This setting supports Tier 1
and Tier 2 sources without sitemap discovery.

```yaml
selectors:
  url: "a.event-link"
  detail_pages:
    max_pages: 100
    event_id_pattern: "/events/([0-9]+)/$" # one capture becomes source.eventId
    organizer:
      name: "Example Organizer"
      url: "https://example.org/"
    selectors:
      event_list: "article.event"
      name: "h1"
      start_date: "time"
      registration_url: "a.register"
```

Use `event_id_pattern` with exactly one capture to derive a stable source event
ID from the primary event URL. Do not combine it with the occurrence ID
selectors. `organizer.name` sets the listing-wide organizer (and `organizer.url`
is optional). For venues linked from the event page, `venue.link` selects the
venue link; `venue.name` and `venue.address` select fields on that venue page.
`venue.address_pattern` must use named captures, including `street_address`,
and may capture `address_locality`, `address_region`, `postal_code`, and
`address_country`. `venue.address_country` supplies a static fallback. Event
and venue detail requests stay on the listing origin, including redirects.
See the [Civic Tech Toronto source config](../../configs/sources/civic-tech-toronto.yaml)
for a complete linked venue example.

#### Performance calendars on event detail pages

Use `selectors.detail_pages.calendar` when each listing links to one production
and its detail page publishes several showtimes in month sections. The scraper
uses the listing's URL and event ID, and groups the showtimes as occurrences of
that event. Listing date selectors can be omitted when the detail calendar
supplies the schedule.

```yaml
selectors:
  event_list: "a.production"
  name: "h3"
  url: "a.production"
  detail_pages:
    max_pages: 12
    calendar:
      date_range: ".on-the > p:first-child"
      month: "#calendar table[id]"
      month_attr: id
      day: "td.public"
      time: "p.link-item"
```

`date_range` selects one element containing dates with an English month and
day (for example, `Dec. 12, 2026 – Jan. 6, 2027`). Include an explicit year on
the first or last date. The same element can list several dates or session
ranges within one season. Each calendar month must resolve to a single year.
`month` matches each month section. It reads a month number,
English name, or abbreviation from the section’s direct text or from the
attribute specified by `month_attr`. Within each month, `day` matches the
cells to include and reads the day number from their direct text. Within each
cell, `time` matches each showtime separately. Scope `day` to public cells if the
same markup includes school or private shows. When a season crosses January,
use a range with enough year information to resolve each calendar month.

Use `calendar` in place of `detail_pages.selectors`. Keep top-level `enrich`
and occurrence ID selectors unset so the calendar supplies the schedule and
the listing supplies the event identity. Compare the occurrence times in
`server scrape source --source-file <path> --dry-run --verbose` with the
publisher, including days with multiple performances and any year rollover.
`found` counts extracted showtimes and `would-submit` counts productions after
past-event filtering. A detail page with an invalid calendar is omitted and
reported in `detail_pages_incomplete`. This warning also covers fetch failures
and exhausted detail-page budgets. Check for `all_midnight` as well. See the
[Young People's Theatre source](../../configs/sources/young-peoples-theatre.yaml)
for a working configuration.

#### Discovering programs from a linked index

For a Tier 1 listing with a link to an index of separately scheduled programs,
use `selectors.pagination` to follow the index within the source's `max_pages`
budget. Include program links in `event_list` and exclude the index link from
that selector. If the program links lack titles, set `detail_pages.name` to
the title selector on their calendar pages. It fills missing names and
preserves names already published on the listing. If the same program appears
on both pages, the first matching detail URL supplies its identity and display
fields. The primary listing stays the feed URL.

See the [Young People's Theatre source](../../configs/sources/young-peoples-theatre.yaml)
for a two-page example.

#### Venues on event detail pages

Omit `venue.link` to run `venue.name` and `venue.address` against the event
detail HTML. This uses the same address captures and country fallback as a
linked venue. Omit the nested `selectors` block to keep the listing dates and
enrich only the venue. With nested event selectors, the page must also supply
a parseable date. Both sets of selectors use the same fetched document.

```yaml
selectors:
  url: "a.event-link"
  detail_pages:
    max_pages: 20
    venue:
      name: ".venue-name"
      address: ".venue-address"
      address_pattern: '^(?P<street_address>[^,]+), (?P<address_locality>[^,]+), (?P<address_region>[A-Z]{2}) (?P<postal_code>.+)$'
      address_country: CA
```

An inline venue requires a name and a nonempty street address matched by the
pattern. A listing whose page lacks either field is dropped with a
`detail_pages_incomplete` warning. Check coverage against the primary listing
and verify venues for both home and off-site events in a dry run.

If the publisher redirects its apex host to `www` or vice versa, set
`detail_pages.fetch_origin` to the canonical origin, such as
`https://www.example.org`. This option requires a single listing URL and an
inline venue. It changes only the host used for detail requests. The scheme
and port must match the listing, and detail redirects stay on the configured
fetch origin. The listing feed URL, public event URL, and source ID are
preserved.

#### Enriching a primary source from a supplemental feed

Use the top-level `enrich` block when a primary listing has the canonical event
records and identity but a secondary feed supplies selected fields such as
times. The primary source remains responsible for event name, public event URL,
source identity, and the other fields unless explicitly selected for enrichment.
The supplemental feed URL and extraction method live in the same YAML config;
they do not create a second source identity. Currently `enrich` supports Tier 1
selector sources without sitemap discovery and an ICS secondary feed.

```yaml
enrich:
  url: "https://example.org/calendar.ics"
  extraction_method: ics
  primary_key: registration_url
  secondary_key: url
  fields: [start_date, end_date]
  required_fields: [timed_start, registration_url]
  same_local_date: true
```

In the current implementation, `primary_key` is `url` or `registration_url`,
and `secondary_key` is `url`. The join is exact: case, query parameters, and
trailing slashes must match. Missing or multiple secondary matches produce
quality warnings and fall back to the primary record when it still satisfies
`required_fields` and normal ingest validation. If distinct primary records share
a matched key, the first valid event claims it. Cancelled events are skipped.
`start_date` and `end_date` take nonempty values
from the ICS event; `attendance_mode`, `virtual_location`, and
`venue_disclosure` are read from the matched event page and require
`event_page`.

Supported `required_fields` are `timed_start`, `end_date`, and
`registration_url`. They check the final candidate after enrichment or fallback:
`timed_start` requires a timed start, while the other fields require an end date
or a valid absolute HTTP(S) registration URL. `same_local_date: true` rejects a
secondary start whose local calendar date (in the source timezone) differs from
the primary record. In dry-run output, check the `enrich_missing_primary_key`,
`enrich_no_match`, `enrich_ambiguous_match`, `enrich_duplicate_primary_key`,
`enrich_cancelled_match`, `enrich_invalid_match`, and `enrich_invalid_record`
warnings alongside the resulting fields. A secondary feed fetch or parse error
fails the scrape.

An optional `event_page` block reads a matched public event page on the
secondary feed's origin. The page must match `url_path_pattern` and publish a
JSON-LD Event whose URL exactly matches the joined calendar URL. Its
`eventAttendanceMode` and `location` supply the structured attendance data;
`venue_gate` and `virtual_gate` can match explicit page text, and
a matching venue gate supplies `public_locality` when `venue_disclosure` is
selected and the primary has no public place. Configure gate selectors for
explicit notices that details are withheld until registration. Keep the RSVP
link separate from the online attendance URL.

#### Civic Tech Toronto config migration

For Civic Tech Toronto, the primary source is the organizer's upcoming meetup
index and the secondary source is its Guild ICS calendar. The exact Guild RSVP
URL joins the organizer's `registration_url` to the calendar `url`; the
organizer pages supply the venue. The calendar supplies start and end times, and
the matched Guild page supplies attendance details. The index lists up to three events,
so daily runs discover later entries as they appear. Its narrative descriptions
and images are excluded under the archive's
[CC BY-NC-SA licence](https://github.com/CivicTechTO/archives/blob/main/LICENSE).

Migration 000069 adds storage for the enrichment block. The standard deploy
runs migrations and syncs the bundled YAML. For a manual upgrade, apply the
migration before running the new scraper, then run `server scrape sync` with the
bundled YAML. Sync preserves the existing row and its enabled status. Test the
config directly before sync, then verify the DB-backed source:

```bash
server scrape source --source-file configs/sources/civic-tech-toronto.yaml --dry-run --verbose
server scrape source civic-tech-toronto --dry-run --verbose
```

### Full Config with Tier 3 GraphQL

```yaml
name: "DatoCMS Venue"
url: "https://example.com/events"   # Canonical source URL (informational)
tier: 3
domain: arts
enabled: true

graphql:
  endpoint: "https://graphql.datocms.com/"
  token: "abc123publictoken"          # Read-only public token — safe to commit
  event_field: "allEvents"            # Top-level key in the GraphQL data response
  timeout_ms: 30000                   # Optional; uses global timeout if not set or smaller
  url_template: "https://example.com/events/{{.slug}}"  # Go text/template; fields from event record
  # field_map:                        # Optional — override legacy DatoCMS-convention field mapping
  #   name: "title"                   # Logical key: source JSON path (dot-notation for nested)
  #   start_date: "startDate"
  #   end_date: "endDate"
  #   image: "image.url"
  #   location: "venue.name"
  query: |
    query AllEvents {
      allEvents(orderBy: startDate_ASC, first: 100) {
        title
        slug
        startDate
        endDate
        location
        description
        image { url }
      }
    }
```

`url_template` is a Go `text/template` string rendered with the raw GraphQL record as
data (field names are the query response keys). The template runs with
`missingkey=error`, so a missing key causes a template execution error; the error is
logged at debug level and the URL is left empty.

### Full Config with Tier 3 REST

```yaml
name: "showpass-venue"
url: "https://example.showpass.com"  # Canonical source URL (informational)
tier: 3
domain: arts
enabled: true

rest:
  endpoint: "https://www.showpass.com/api/public/events/?venue=12345"
  results_field: "results"           # JSON key containing the events array (default: "results")
  next_field: "next"                 # JSON key for the next-page URL (default: "next")
  url_template: "https://www.showpass.com/{{.slug}}"  # Go text/template; fields from raw item
  timeout_ms: 30000                  # Optional; uses global timeout if not set or smaller
  field_map:
    name: "name"                     # RawEvent field: source JSON key (dot-notation for nested: "title.text")
    start_date: "starts_on"
    end_date: "ends_on"
    image: "logo.url"                # Dot-notation traverses nested JSON: {"logo": {"url": "..."}}
    # url: omitted — populated by url_template above
```

**Bare array variant** (for APIs that return `[{...}, {...}]` without an envelope):

```yaml
- name: "Venue Name (Showclix)"
  url: "https://venuename.com/events"
  tier: 3
  domain: arts
  rest:
    endpoint: "https://venuenameeventsbucket.s3.amazonaws.com/events.json"
    results_field: "."                 # Bare array: entire response is the results array
    field_map:
      name: "name"
      start_date: "starts_on"
      end_date: "ends_on"
      image: "image"
    url_template: "https://www.showclix.com/event/{{.slug}}"
```

`field_map` maps RawEvent field names (`name`, `start_date`, `end_date`, `url`, `image`,
`location`, `description`) to source JSON keys. Values support dot-separated paths for
nested JSON traversal (e.g. `"logo.url"` extracts `response.logo.url`). Dots are always
treated as path separators — there is no escape mechanism. Omit `field_map` entirely for
identity mapping (source keys must match RawEvent Go field names: `Name`, `StartDate`, etc.).

`url_template` is a Go `text/template` rendered with the raw item map as data. A
missing key causes a template execution error (`missingkey=error`); the error is logged
at debug level and the URL is left empty.

### Required Fields

| Field | Type | Description |
|-------|------|-------------|
| `name` | string | Unique identifier (used in `server scrape source <name>`) |
| `url` or `urls` | string or []string | Entry-point URL(s) to scrape (mutually exclusive) |
| `tier` | int | `0` = JSON-LD, `1` = CSS selectors, `2` = headless browser, `3` = API (GraphQL or REST) |

### Optional Fields

| Field | Default | Description |
|-------|---------|-------------|
| `enabled` | `true` | Set `false` to disable without deleting |
| `schedule` | `"manual"` | Hint for future scheduling (`daily`, `weekly`, `manual`) |
| `trust_level` | `5` | SEL source trust score (1–10) |
| `license` | `CC0-1.0` | License applied to ingested events. Supported IDs are `CC0-1.0`, `CC-BY-4.0`, and `OGL-Toronto`. Unknown terms fail configuration validation. |
| `attribution_text` | Unset | Credit and notices supplied by the publisher. Required for CC BY 4.0. Toronto uses the licence's prescribed credit when the publisher supplies no specific statement. |
| `attribution_url` | Unset | Optional HTTP(S) link to the attribution or catalogue page. The licence ID supplies the canonical licence link. |
| `exclude_url_pattern` | `""` | Go regex rejecting extracted event-page URLs across every tier. See [Per-source event exclusions](#per-source-event-exclusions). |
| `exclude_title_pattern` | `""` | Go regex rejecting extracted event titles across every tier. Either exclusion pattern can reject an event. |
| `event_url_pattern` | `""` | Colly URL allow-list pattern |
| `max_pages` | `10` | Pagination limit |
| `job_timeout_seconds` | `0` | Runtime override for queued scrapes and ingestion. Zero inherits the global timeout. |
| `skip_multi_session_check` | `false` | Skip multi-session detection for this source. Use for sources that legitimately publish long-duration events (e.g. exhibitions, residencies, summer institutes). |
| `suppress_review_warnings` | `[]` | Review-warning codes that must not route events from this source into `pending_review` (warnings are still recorded and shown to reviewers). See [Per-source review-warning suppression](#per-source-review-warning-suppression). |
| `domain` | `""` | Default `event_domain` for events from this source. Valid values: `arts`, `music`, `culture`, `sports`, `community`, `education`, `general`. When empty, falls back to schema.org `@type`-to-domain mapping (defaulting to `arts`). |
| `horizon_days` | Unset | ICS only. Discrete starts default to 120 days. RRULE expansion uses `ICS_HORIZON_DAYS` (default 90 days) when omitted. A positive value sets both cutoffs and `0` disables the future cutoff. See [ICS source config](ics-feeds.md#config-fields-for-ics-sources). |
| `timezone` | `""` | IANA timezone for date parsing (e.g. `"America/Toronto"`). Overrides `DEFAULT_TIMEZONE` env var. Falls back to `America/Toronto` if neither is set. |
| `tls_fingerprint` | `""` | TLS fingerprint spoofing mode. `"chrome_auto"` mimics Chrome's TLS handshake using uTLS to bypass WAF detection (Akamai, Cloudflare). ALPN is restricted to `http/1.1` only — h2 is intentionally stripped to avoid HTTP/2 protocol mismatches on Cloudflare-protected sites. When set, browser-mimicking headers (User-Agent, Accept, Sec-Fetch-*, Cache-Control) are automatically applied. Not used by Tier 2 (headless browser). |
| `selectors` | — | Required when `tier: 1` or `tier: 2` |
| `headless` | — | Required fields for `tier: 2` (`wait_selector` or `selectors.event_list`) |
| `graphql` | — | Required for `tier: 3` GraphQL variant (mutually exclusive with `rest`) |
| `rest` | — | Required for `tier: 3` REST variant (mutually exclusive with `graphql`) |
| `sitemap` | — | Sitemap-based URL discovery (mutually exclusive with `urls`). See [Sitemap-Based URL Discovery](#sitemap-based-url-discovery). |

### Per-source event exclusions

Use optional top-level `exclude_url_pattern` and `exclude_title_pattern` to drop
non-public listings, such as private room bookings, from any extraction tier
(JSON-LD, CSS, headless HTML, GraphQL, REST, ICS, RSS, or sitemap). Both are Go
regular expressions; invalid patterns fail validation. An event is excluded if
**either** pattern matches its extracted event-page URL or title respectively.
Empty patterns disable filtering, preserving existing source behavior.

```yaml
exclude_url_pattern: '/events/private-booking-'
exclude_title_pattern: '(?i)^private booking$'
```

Exclusions run before event quality warnings and ingest, so excluded listings
create no event or review row. Every configured pattern logs its match count
and a sample match, for example `excluded: 9 by url_pattern=/events/private-booking-`.
An event matching both patterns is removed once but counted for each pattern.
Check these logs after changing a pattern to catch overly broad expressions.
Sync YAML changes using `server scrape sync`; on remote environments deploy the
new binary and config first, since extraction and database loading must support
the new keys. Existing events are not deleted retroactively; retire previously
ingested private bookings through the admin event delete endpoint.

### Per-source review-warning suppression

Some sources legitimately trip a review heuristic on nearly every event. A public-library
calendar, for example, is mostly recurring programmes, so `cross_week_series_companion`
fires on almost the whole feed and would send thousands of valid events to
`pending_review` — where the daily review-queue cleanup job soft-deletes them once they
start.

`suppress_review_warnings` lets a source name the benign warning codes that must **not**
gate review:

```yaml
suppress_review_warnings:
  - cross_week_series_companion
  - multi_session_likely
```

What suppression does and does not change:

- Warnings are **still generated** and passed through the ingest pipeline. They are
  stored in the review entry's warnings JSON whenever a review entry is created, and are
  returned to the HTTP caller on review-flagged responses (`needsReview` events). A
  published event has no review row, so its warnings are only visible to the ingest
  pipeline, not in the public API response.
- Duplicate detection is unchanged. `exact_duplicate`, `potential_duplicate` and
  `near_duplicate_of_new_event` are still produced and still gate review — they cannot be
  suppressed.
- Companion cross-linking happens **only when `cross_week_series_companion` is not
  suppressed**. Suppressing it also skips the post-commit cross-link, because otherwise a
  cleanly published week-2 event would give week-1's already-published event a fresh
  review row. Sources that do not suppress the code keep bidirectional companion linking.
- Ingest applies suppression **after** the config is synced. Existing queued
  entries still require normal review actions.

Only this allowlist may be suppressed (from YAML or from an API payload):

| Code | Source heuristic |
|------|------------------|
| `cross_week_series_companion` | Same named event at the same venue 7–21 days away (recurring series). |
| `low_confidence` | Data-quality score below the review threshold. |
| `missing_description` | No description. |
| `missing_image` | No image, when images are required by config. |
| `multi_session_likely` | Name/description looks like a recurring series or multi-session course. |

`missing_description`, `missing_image` and `low_confidence` are included because they
describe content the caller already controls and cannot hide duplicates or geographic
problems. Everything else — `exact_duplicate`, `potential_duplicate`,
`near_duplicate_of_new_event`, `outside_geo_boundary`, `place_possible_duplicate`,
`org_possible_duplicate`, `reversed_dates_*`, `zero_duration_occurrence`,
`too_far_future`, `ambiguous_year_far_future` and the inert `link_check_failed` — is
**rejected**, not silently ignored. This is deliberate: an agent API key must not be able
to switch off duplicate or boundary safety, and the date-plausibility codes are the only
guard against parser year errors (e.g. 2026 parsed as 2062), so mis-dated events must
always reach review.

`server scrape sync` validates the list (trim, dedupe, sort) and exits non-zero if any
config contains an unknown or non-suppressible code, while still syncing the valid
configs. The ingest API validates the same allowlist on every event, including each event
in a batch (`POST /api/v1/events:batch` rejects the whole batch with a 400 validation
error).

The value is stored on the `scraper_sources` row (`suppress_review_warnings TEXT[]`) and
propagated to every event submitted over the batch ingest API on
`EventInput.suppress_review_warnings`. `GET /api/v1/admin/scraper/sources` returns it on
each source summary. To change it: edit the YAML and run `server scrape sync`.

Suppressing `cross_week_series_companion` means weekly programmes publish without a review
row. To find them, run `server review series` (or call
`GET /api/v1/admin/events/series-candidates`); inspect each cluster and consolidate with
`server review consolidate ... --transfer-occurrences` as described in the review skill.
For programmes with holiday breaks, opt in to longer weekly gaps with
`server review series --gap-days 35 --min-events 2` and inspect the flagged
`gap_bridged` candidates before deciding whether to consolidate.

Consolidation also respects the current per-source cross-week suppression policy
for the canonical and each surviving review owner. An event attributed to multiple
sources is suppressed only when every attributed source suppresses this code.
An unknown or unsuppressed source keeps the event eligible for review. This prevents
consolidation from creating new pending series reviews for fully suppressed events.

When a suppression actually changes the outcome (a listed code was present and ignored for
gating), the server writes an INFO log with the event name, event ULID and the suppressed
codes.

### Headless Config Fields (`headless:`)

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `wait_selector` | string | `body` | CSS selector to wait for before extracting. Use the most specific stable element. |
| `wait_timeout_ms` | int | `10000` | Max ms to wait for `wait_selector`. Increase for slow SPAs. |
| `wait_network_idle` | bool | `false` | After `wait_selector` resolves, additionally wait for in-flight XHR/fetch requests to settle (500 ms idle window). Use for pages that load content via async requests after the DOM is ready (e.g. third-party event widget embeds). |
| `undetected` | bool | `false` | Launch page with stealth evasions (patches `navigator.webdriver`, fake plugins, etc.) to reduce bot-detection by sites that check for headless Chrome fingerprints. |
| `pagination_button` | string | — | CSS selector for a JS "next page" / "load more" button. For URL-based pagination use `selectors.pagination` instead. |
| `selectors.load_more.max_events` | int | — | Enable same-page Load More with a positive limit on distinct extracted cards; requires `pagination_button`. |
| `selectors.load_more.expand_button` | string | — | Card-scoped selector that reveals details after pagination. |
| `selectors.load_more.expand_wait_selector` | string | — | Card-scoped selector for the loaded details; required with `expand_button`. |
| `selectors.load_more.expand_close_button` | string | — | Optional card-scoped selector to close the expanded view before the next card. |
| `rate_limit_ms` | int | `0` | Delay between page loads in ms. |
| `headers` | map[string]string | — | Extra HTTP headers to inject (e.g. `Accept-Language`). |
| `iframe.selector` | string | — | CSS selector for the target cross-origin iframe element. When set, the scraper enters the iframe's execution context via CDP frame navigation and extracts HTML from inside the iframe. |
| `iframe.wait_selector` | string | — | CSS selector to wait for inside the iframe DOM before extracting. |
| `iframe.wait_timeout_ms` | int | `10000` | Timeout (ms) for `iframe.wait_selector`. |

To collect cards appended in place, set `selectors.load_more.max_events` and
`headless.pagination_button`. `max_pages` counts the initial page and each
click, and `wait_timeout_ms` limits the wait for distinct new cards after a
click. Extraction stops at either cap, an absent or disabled button, or a click
without growth. Exact repeated cards are discarded; cards with differing
extracted fields remain distinct. This mode cannot be combined with headless
iframe or network interception. Compare dry-run counts against the publisher's
inventory and both caps: truncation is silent. The scheduled job's
`max_batch_size` is a separate per-run event cap.

For listings where each card reveals its full date only after a click, set both
`expand_button` and `expand_wait_selector`, and select the date inside the
expanded card. The scraper opens and extracts cards individually (up to
`max_events`), waits up to `wait_timeout_ms` for each, and fails the scrape if
the details cannot be opened or found. Use `expand_close_button` when the page
requires closing the current card before opening the next. Validate the exact
timestamps against the publisher before enabling the source.

### Intercept Config Fields (`headless.intercept:`)

Network request interception for Tier 2 headless sources. When configured, the
scraper intercepts matching API requests during page rendering, parses the JSON
response bodies, and maps them to events using `field_map`. Intercepted events
are merged with DOM-extracted events. This is a fallback for sites where the DOM
never populates with event data but the underlying API response contains it.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `url_pattern` | string | yes | — | Go regex pattern to match intercepted request URLs. Rod uses a `"*"` glob to intercept all requests; the regex filters inside the callback. |
| `response_format` | string | no | `"json"` | Response body format. Only `"json"` is currently supported. |
| `results_path` | string | yes | — | Dot-notation path to the events array in the JSON response (e.g. `"hits.hit"`, `"data.events"`). |
| `cache_endpoint` | bool | no | `false` | Log captured endpoint URLs at info level (for diagnostic/caching purposes). |
| `field_map` | map | no | — | Map from RawEvent field names to source JSON keys; identical to `rest.field_map` (supports dot-notation). |

**`field_map` keys** (same as REST): `name`, `start_date`, `end_date`, `url`, `image`, `location`, `description`.

### GraphQL Config Fields (`graphql:`)

| Field | Required | Description |
|-------|----------|-------------|
| `endpoint` | yes | GraphQL API URL |
| `query` | yes | Full GraphQL query string |
| `event_field` | yes | Key in `data` response containing the events array |
| `token` | no | Bearer token for Authorization header |
| `url_template` | no | Go `text/template` string to construct each event's URL |
| `timeout_ms` | no | Request timeout; the larger of this and the global timeout applies |
| `field_map` | no | Map from logical keys to source JSON paths (see below). When omitted, legacy DatoCMS-convention mapping applies (`title`→`name`, `startDate`→`start_date`, etc.) |

**`field_map` keys** (all optional; omit for legacy DatoCMS-convention mapping):
`name`, `start_date`, `end_date`, `url`, `image`, `location`, `description`.
Values are source JSON keys from the GraphQL response record; use dot-separated paths for nested fields (e.g. `"photo.url"`, `"venue.name"`).
A value containing `{{` is rendered as a Go `text/template` against the item map (compiled once per extract run), allowing one target field to combine multiple source keys — e.g. `start_date: "{{.start_date}}T{{.start_time}}"`. Templates use `missingkey=error`; a missing key renders the field empty.

### REST Config Fields (`rest:`)

| Field | Required | Default | Description |
|-------|----------|---------|-------------|
| `endpoint` | yes | — | REST API URL (initial page URL) |
| `results_field` | no | `"results"` | JSON key containing the events array on each page. Use `"."` for bare JSON array responses (no envelope object; no pagination) |
| `next_field` | no | `"next"` | JSON key containing the next-page URL (string or null) |
| `url_template` | no | — | Go `text/template` string to construct each event's URL |
| `timeout_ms` | no | — | Request timeout; the larger of this and the global timeout applies |
| `headers` | no | — | Extra HTTP headers to inject (map[string]string). When `tls_fingerprint` is set, Chrome-mimicking headers are auto-merged; source headers take precedence. |
| `field_map` | no | — | Map from RawEvent field names to source JSON keys; values support dot-notation for nested fields (see below) |
| `flatten` | no | `false` | When true, `results_field` may resolve to a nested object (not a flat array); the extractor collects every array-of-objects leaf depth-first in sorted-key order. When false, `results_field` must resolve to a flat array or the page errors. |
| `method` | no | `GET` | HTTP method for the request. Supported: `GET` and `POST`. Other values are rejected at validation. |
| `body` | no | — | Raw request body string, sent only when `method: POST` (typically a JSON query payload). Ignored for GET. |
| `content_type` | no | `application/json` | Value of the `Content-Type` request header when a body is sent. |

**`field_map` keys** (all optional; omit for identity mapping):
`name`, `start_date`, `end_date`, `url`, `image`, `location`, `description`.
Values are source JSON keys; use dot-separated paths to traverse nested objects (e.g. `"logo.url"`, `"title.text"`).
A value containing `{{` is rendered as a Go `text/template` against the item map (compiled once per extract run), allowing one target field to combine multiple source keys — e.g. `start_date: "{{.start_date}}T{{.start_time}}"` to merge Eventbrite-style date/time pairs. Templates use `missingkey=error`; a missing key renders the field empty. Non-string source values (numbers, booleans) are rendered via `text/template` default formatting.

> **Redirect behaviour:** The REST HTTP client allows up to 10 redirects. This is intentionally explicit — it matches the Go default but is configurable for auditability. JSON-LD (Tier 0) blocks all redirects for SSRF hardening.

---

## Sitemap-Based URL Discovery

Use sitemap scraping when a site's listing page is unscrapeable (e.g. Wix Thunderbolt,
Duda builder, heavy JavaScript frameworks) but individual event **detail pages** contain
structured data (JSON-LD, CSS-selectable content, etc.).

Sitemap is a **URL discovery mechanism**, not a new tier. The scraper:

1. Fetches the sitemap XML (supports `<urlset>` and `<sitemapindex>` with recursive child sitemaps, max depth 3)
2. Filters URLs by the configured `filter_pattern` (Go regex) — only matching URLs are kept
3. Rejects URLs matching `exclude_pattern` (optional Go regex) — removes unwanted paths that slipped through the include filter
4. Applies freshness filtering: skips URLs whose `<lastmod>` is older than the source's `last_scraped_at` timestamp
4. Scrapes each matching URL individually using the source's configured tier (0, 1, or 2)

Each detail page URL goes through the same extraction pipeline as a regular single-URL
scrape. Events from all pages are aggregated into a single `ScrapeResult` per source.

### When to use sitemap vs urls

| Approach | Use when |
|----------|----------|
| `url` / `urls` | You know the exact listing page(s) and they're scrapeable |
| `sitemap` | Listing pages are broken/JS-heavy, but detail pages have structured data. Also useful for large sites where you want regex-based URL selection |

`sitemap` and `urls` are **mutually exclusive** — validation rejects configs that set both.

### Sitemap Config Example

```yaml
# Tier 0: detail pages have JSON-LD
name: "wix-venue"
url: "https://wix-venue.ca/events"        # metadata only (not scraped directly)
tier: 0
domain: arts
enabled: true
schedule: "daily"
sitemap:
  url: "https://wix-venue.ca/sitemap.xml"
  filter_pattern: "/events/.+"             # Go regex: match event detail URLs
  exclude_pattern: "/events/archive"       # Go regex: reject matched URLs (optional)
  max_urls: 100                            # cap per run (default: 200)
  rate_limit_ms: 500                       # ms between page fetches (default: 500)
```

```yaml
# Tier 1: detail pages need CSS selectors
name: "css-detail-venue"
url: "https://example.com"
tier: 1
domain: arts
enabled: true
sitemap:
  url: "https://example.com/sitemap.xml"
  filter_pattern: "/shows/[^/]+$"
selectors:
  event_list: "article.event-detail"       # applied to each detail page
  name: "h1.event-title"
  start_date: "time[datetime]"
  description: ".event-description"
```

### Sitemap Config Fields (`sitemap:`)

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `url` | string | yes | — | URL of the sitemap XML file (e.g. `https://example.com/sitemap.xml`). Supports both `<urlset>` and `<sitemapindex>` formats. |
| `filter_pattern` | string | yes | — | Go regular expression matched against each URL in the sitemap. Only matching URLs are scraped. Example: `/events/.+` |
| `exclude_pattern` | string | no | — | Go regular expression matched against URLs that passed `filter_pattern`. Matching URLs are **rejected**. Useful for large sitemaps where exclusion is easier than precise inclusion (e.g. exclude `/artists/` and `/info/` pages). Applied after `filter_pattern`. |
| `max_urls` | int | no | `200` | Maximum number of URLs to scrape per run. Safety cap to prevent runaway scrapes on large sitemaps. Values above 10,000 trigger a validation warning. |
| `rate_limit_ms` | int | no | `500` | Delay in milliseconds between fetching individual detail pages. A value of `0` means **use the default** (500 ms), not no delay — set to `1` for minimal delay. |

### Freshness Filtering

When a sitemap entry includes a `<lastmod>` element, the scraper compares it against
the source's `last_scraped_at` timestamp (set automatically after each successful run).
URLs whose `<lastmod>` is older than `last_scraped_at` are skipped, reducing
unnecessary re-scraping.

When `<lastmod>` is absent (common in simpler sitemaps), all filtered URLs are scraped
up to the `max_urls` cap. The `max_urls` default of 200 provides a safety net for
sitemaps without lastmod data.

Supported `<lastmod>` formats: RFC 3339, `YYYY-MM-DD`, `YYYY-MM`.

### Sitemap Index Support

The scraper handles both simple sitemaps (`<urlset>`) and sitemap indexes
(`<sitemapindex>`) that reference child sitemaps. Index recursion is capped at
depth 2 (allowing up to 3 levels of nesting) to prevent infinite loops.

When fetching child sitemaps from an index, partial failures are tolerated — if some
children fail but others succeed, the scraper proceeds with the successfully-fetched
entries. If **all** children fail, the error is propagated to the caller.

### Validation Rules

- `sitemap.url` must be a valid `http://` or `https://` URL
- `sitemap.filter_pattern` must be a valid Go regex
- `sitemap.exclude_pattern`, if set, must be a valid Go regex
- `sitemap` is not supported for tier 3 sources (use `graphql` or `rest` config instead)
- `sitemap` and `urls` are mutually exclusive
- `sitemap.max_urls` must be non-negative
- `sitemap.rate_limit_ms` must be non-negative

**Validation warnings** (non-fatal, logged at WARN level):

- `sitemap.rate_limit_ms` set to `0` — warns that 0 means use default (500 ms), not no delay; set to `1` for minimal delay
- `sitemap.max_urls` above 10,000 — warns that the value is very high and may overwhelm the target site
- `sitemap` block present without a `url` field — warns that the sitemap block has no effect without a URL

### Database Storage

`SitemapConfig` is stored as a JSONB column (`sitemap_config`) on the `scraper_sources`
table, following the same pattern as `rest_config` and `graphql_config`. The YAML → DB
sync (`server scrape sync`) and DB → YAML export (`server scrape export`) both handle
sitemap config round-tripping.

---

## Periodic Scheduling

Sources with `schedule: "daily"` or `schedule: "weekly"` are automatically scraped
by a River background worker (`ScrapeSourceWorker`) registered at server startup.

| `schedule` value | Behaviour |
|-----------------|-----------|
| `daily` | Runs once per UTC day, staggered across the first two hours |
| `weekly` | Runs once per seven-day period, staggered across the first four hours |
| `manual` | Never run automatically; CLI-only |

Periodic jobs are registered via `NewPeriodicJobsFromSources(sources)` during
`server serve` startup. The server loads the registered sources from the database,
with YAML as a fallback when the database is unavailable. An empty database result
is authoritative. The server registers enabled daily and weekly sources only.
If deployment syncs new sources after the worker starts, start a fresh worker
after sync so they are registered. Check scraper run history for a periodic
run after the source's first scheduled time.

Automatic scheduling is gated by the `auto_scrape` flag in the global scraper
config (see [Scraper Global Config](#scraper-global-config)). When `auto_scrape`
is `false`, no periodic jobs fire even if sources have a `schedule` set.

---

## Scraper Global Config

A single `scraper_config` row (migration `000034`) stores operator-level settings
that apply to all scrape runs.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `auto_scrape` | bool | `true` | Enable/disable periodic River job scheduling |
| `max_concurrent_sources` | int | `3` | Max sources scraped in parallel during `scrape all` |
| `request_timeout_seconds` | int | `30` | HTTP request timeout per page fetch. Scheduled ICS feeds use this value when they have no [source override](ics-feeds.md#config-fields-for-ics-sources). |
| `retry_max_attempts` | int | `3` | Retries on transient network errors |
| `max_batch_size` | int | `100` | Max events per ingest batch POST; also the per-run event cap for scheduled runs (truncation is reported as `result_truncated_by_limit`) |
| `rate_limit_ms` | int | `0` | Minimum ms between requests to the same domain |

### Admin API

```
GET  /api/v1/admin/scraper/config   — Read current config
PATCH /api/v1/admin/scraper/config  — Update one or more fields (partial JSON body)
```

Both endpoints require an admin API key (`Authorization: Bearer <key>`).

### Admin SSE Push (scraper job events)

```
GET /api/v1/admin/scraper/events   — SSE stream of River job progress events
```

Requires an active admin session (cookie auth — `auth_token` HttpOnly cookie). The
session must have the admin role; viewer and editor cookies receive HTTP 403. The
stream fans out River job lifecycle events (`job_update`) to all connected clients in
real time. The scraper admin UI uses this to update run status without polling.

```javascript
const es = new EventSource('/api/v1/admin/scraper/events');
es.addEventListener('job_update', e => {
    const data = JSON.parse(e.data); // { job_id, source, status, ... }
});
```

**Authentication note:** `EventSource` cannot set `Authorization` headers, so this
endpoint uses `adminCookieAuth` instead of Bearer JWT. The cookie is sent
automatically for same-origin requests.

### Admin UI Toggle

The `/admin/scraper` page includes an **Auto-scrape** toggle that sets `auto_scrape`
via `PATCH /api/v1/admin/scraper/config`. Enabling it activates periodic job scheduling
for all sources with a `daily` or `weekly` schedule.

The same page also includes a **Run All** control that triggers serial scraping
via `POST /api/v1/admin/scraper/trigger-all` with options:

- `respect_auto_scrape` (default `true`) - if `true`, run is skipped when global
  `auto_scrape` is disabled.
- `skip_up_to_date` (default `true`) - skips sources with fresh successful runs
  (`daily` < 24h, `weekly` < 7d).

Serial runs reuse `scrape_source` jobs and process one source at a time; failures
on one source do not stop later sources (best-effort chain).

---

## Database Run Tracking

Each scrape execution is recorded in the `scraper_runs` table when `DATABASE_URL`
is set. If the database is unavailable, tracking is skipped silently and the
scrape proceeds.

### Schema

```sql
CREATE TABLE scraper_runs (
  id            BIGSERIAL PRIMARY KEY,
  source_name   TEXT NOT NULL,
  source_url    TEXT NOT NULL,
  tier          INT NOT NULL DEFAULT 0,
  started_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  completed_at  TIMESTAMPTZ,
  status        TEXT NOT NULL DEFAULT 'running'
                  CHECK (status IN ('running', 'completed', 'failed')),
  events_found  INT DEFAULT 0,
  events_new    INT DEFAULT 0,
  events_dup    INT DEFAULT 0,
  events_failed INT DEFAULT 0,
  error_message TEXT,
  metadata      JSONB
);
```

### Lifecycle

| Status | When set |
|--------|----------|
| `running` | Row inserted when scrape starts |
| `completed` | Updated with event counts when scrape finishes |
| `failed` | Updated with `error_message` when scrape errors |

Query recent runs:

```sql
SELECT source_name, status, events_new, events_dup, started_at, completed_at
FROM scraper_runs
ORDER BY started_at DESC
LIMIT 20;
```

---

## Environment Variables

| Variable | Description |
|----------|-------------|
| `SEL_SERVER_URL` | Base URL of the SEL server (default: `http://localhost:8080`) |
| `SEL_API_KEY` | API key for ingest submissions |
| `SEL_INGEST_KEY` | Alternative API key env var (checked after `SEL_API_KEY`) |
| `DATABASE_URL` | PostgreSQL connection string for scraper run tracking |

### Polling Configuration

These variables control the batch status polling behavior during scrape ingestion:

| Variable | Default | Description |
|----------|---------|-------------|
| `SCRAPER_POLL_BACKOFF_START_MS` | 200 | Initial delay (ms) before the first status poll after receiving HTTP 202 |
| `SCRAPER_POLL_BACKOFF_MAX_MS` | 2000 | Maximum delay (ms) between status polls |
| `SCRAPER_POLL_TIMEOUT_MS` | 30000 | Total time (ms) spent polling for a single batch result |
| `SCRAPER_HTTP_CLIENT_TIMEOUT_MS` | 30000 | HTTP client timeout (ms) for scraper requests |
| `SCRAPER_SOURCE_JOB_TIMEOUT_SECONDS` | 300 | Default runtime limit (seconds) for a single `scrape_source` River job, including extraction and ingestion |
| `SCRAPER_CHAIN_ENQUEUE_TIMEOUT_MS` | 5000 | Timeout (ms) when enqueueing the next source in a serial run-all chain |
| `SCRAPER_CHAIN_ENQUEUE_RETRIES` | 3 | Retry attempts for enqueueing the next source in a serial run-all chain |

Set `job_timeout_seconds` in a source YAML and run `server scrape sync` to
override that source's job deadline. Omit it or set it to zero to inherit the
global default. The worker reads the current value at job execution for
scheduled, chained, and manually triggered jobs. The HTTP per-request timeout
and the per-run event cap are configured separately.

### Past-Event Filtering

By default the scraper drops events that have already ended before submitting
them to the ingest API. The cutoff (`now - grace`) is evaluated after extraction
and normalisation, immediately before submission, and runs on every extraction
path (Tiers 0–3, sitemap detail pages, ICS feeds, and BiblioCommons RSS), so a
source cannot flood the catalogue with historical events.

| Variable | Default | Description |
|----------|---------|-------------|
| `SCRAPER_PAST_EVENT_GRACE_HOURS` | 0 | Hours after an event's effective end during which it is still ingested (clock skew / late-night runs). `0` is strict: any event that ended before the scrape starts is skipped. Negative values are rejected by server config validation; the CLI clamps them to 0 |

Accepted date formats are RFC 3339 (`2026-03-15T20:00:00-04:00`), bare dates
(`2026-03-15`), and offset-less datetimes (`2026-03-15T20:00` or
`2026-03-15T20:00:00`). Bare dates and offset-less values are interpreted in
`DEFAULT_TIMEZONE`, which itself falls back to `America/Toronto` when unset.

A date-only or all-day `endDate` is inclusive of the whole day (the last instant
of the day, 23:59:59.999999999). Only a genuinely absent `endDate` makes the
guard fall back to the end of the start day, so a timed event is not dropped the
moment it starts. An `endDate` that is present but unparseable never causes a
drop — the event is kept and left for validation. Occurrence dates are
considered too: a multi-session series survives while any occurrence is still in
the future. If an `endDate` is earlier than its `startDate`, the guard widens it
to the end of the start day and leaves the mismatch for validation to report.
Missing or unparseable dates never cause an event to be dropped on their own.

The number skipped is recorded as a quality warning on the run
(`skipped N event(s) that already ended (grace …)`).

---

## Staging Scrape Workflow

Use these targets to populate the staging server with real event data. All
targets read connection details from `.deploy.conf.staging` — no manual
copy-pasting of URLs or keys is needed.

### Configuration: `.deploy.conf.staging`

`.deploy.conf.staging` (gitignored) stores per-environment deployment metadata:

```ini
NODE_DOMAIN=staging.toronto.togather.foundation
SSH_HOST=togather
SSH_USER=deploy
PERF_AGENT_API_KEY=<ulid-key-for-ingest>
PERF_ADMIN_API_KEY=<ulid-key-for-admin>
```

**API key roles:**

| Variable | Role |
|----------|------|
| `PERF_AGENT_API_KEY` | Agent / ingest operations — used for `scrape all` |
| `PERF_ADMIN_API_KEY` | Admin operations — used for managing users, keys, sources |

The scrape targets use `PERF_AGENT_API_KEY`. Use `PERF_ADMIN_API_KEY` only
when calling admin API endpoints directly.

### Syncing Source Configs on Staging

The source configs on staging live in the Docker container's database. The deployment
pipeline automatically syncs YAML configs to the database **before** switching traffic
to the new container. This ensures the new container serves requests with updated configs.

**Automatic sync during deployment:**
- Deployment flow: `deploy_to_slot` → `validate_health` → `sync_sources` → `switch_traffic`
- If sync fails, deployment aborts before traffic switches, preventing stale config issues
- Logs show sync output for debugging

**Manual sync** (rarely needed):
The deployed server binary runs inside a Docker container — the YAML files in
`/opt/togather/src/configs/sources/` on the host are not mounted into the container.
To sync manually, spin up a one-off container with the host config directory mounted:

```bash
# Determine the active container name and image
ssh togather "docker ps --format '{{.Names}}\t{{.Image}}' | grep togather-server"
# Example output: togather-server-green   togather-server:8c2b3c2

# Run sync via a one-off container (adjust image tag from above)
ssh togather "docker run --rm \
  --network togather-network \
  --entrypoint /app/server \
  -v /opt/togather/src/configs/sources:/configs/sources \
  -e DATABASE_URL='\$(grep DATABASE_URL /opt/togather/.env | cut -d= -f2-)' \
  togather-server:<tag> \
  scrape sync --sources /configs/sources"
```

Or, sourcing the env file directly on the host:

```bash
ssh togather "
  source /opt/togather/.env
  IMAGE=\$(docker inspect \$(docker ps -qf name=togather-server) --format '{{.Config.Image}}')
  docker run --rm \
    --network togather-network \
    --entrypoint /app/server \
    -v /opt/togather/src/configs/sources:/configs/sources \
    -e DATABASE_URL=\"\$DATABASE_URL\" \
    \$IMAGE \
    scrape sync --sources /configs/sources
"
```

Expected output: `Sync complete: N created, M updated (total X sources)`

**When manual sync is needed:**
- After a staging DB reset (see `scripts/staging-reset.sh`)
- After adding or modifying YAML configs in `configs/sources/` without redeploying

### Staging Database Reset

`scripts/staging-reset.sh` wipes all event data from staging while preserving users,
API keys, and sources. Run it before re-populating staging from scratch:

```bash
# Default: preserve sources, API keys, and users
./scripts/staging-reset.sh

# Full wipe: also clears sources and API keys (only users remain)
./scripts/staging-reset.sh --wipe-all

# Skip the confirmation prompt (for scripted use)
./scripts/staging-reset.sh --yes
```

After a reset, re-sync sources (sources table is preserved by default, but if you ran
`--wipe-all` you will need to sync again):

```bash
# Re-sync YAML configs into DB after a full wipe
ssh togather "..."  # see Syncing Source Configs on Staging above
```

### Makefile Targets

| Target | Description |
|--------|-------------|
| `make scrape-staging` | Scrape all enabled sources (all tiers) to staging |
| `make scrape-staging-t0` | Scrape only Tier 0 (JSON-LD) sources to staging |
| `make staging-reset-scrape` | Wipe staging event data then scrape T0 sources |

```bash
# Typical usage: reset staging and populate with T0 sources
make staging-reset-scrape

# Add more events from T1 sources after T0 is complete
make scrape-staging

# Scrape only T0 sources without resetting first
make scrape-staging-t0
```

### Manual Commands

Equivalent manual commands (useful when you need extra flags like `--dry-run`
or `--limit`):

```bash
# Source the config
source .deploy.conf.staging

# Dry-run all T0 sources against staging
go run ./cmd/server scrape all \
  --tier 0 \
  --server "https://$NODE_DOMAIN" \
  --key "$PERF_AGENT_API_KEY" \
  --dry-run

# Scrape a single source against staging
go run ./cmd/server scrape source harbourfront-centre \
  --server "https://$NODE_DOMAIN" \
  --key "$PERF_AGENT_API_KEY"

# Scrape all sources with a per-source event limit
go run ./cmd/server scrape all \
  --server "https://$NODE_DOMAIN" \
  --key "$PERF_AGENT_API_KEY" \
  --limit 20
```

### Auditing a Full Dry-Run with `parse-scrape-log.py`

After running `scrape all --dry-run` across all sources, use `scripts/parse-scrape-log.py`
to categorize results into BROKEN / WARNINGS / OK. This is the primary tool for
identifying which sources need config fixes before a live scrape.

**When to use it:**
- Before a staging scrape to know which sources are healthy
- After modifying multiple configs to verify regressions haven't been introduced
- When triaging broken sources to record work items or fix-source batches

```bash
# Capture both stdout (table) and stderr (JSON logs) into separate files
scripts/agent-run.sh ./server scrape all --dry-run --verbose \
  > /tmp/scrape-out.txt 2> /tmp/scrape-err.txt

# Parse and categorize
python3 scripts/parse-scrape-log.py /tmp/scrape-out.txt /tmp/scrape-err.txt
```

Or pipe directly (merges stdout+stderr into one stream):

```bash
./server scrape all --dry-run 2>&1 | python3 scripts/parse-scrape-log.py
```

**Output sections:**

| Section | Meaning |
|---------|---------|
| `BROKEN` | Sources with `no_startDate`, HTTP errors, or all URLs failed — need config fixes |
| `WARNINGS` | Sources with `all_midnight` times or `headless_required` locally (Tier 2 not running) — lower priority |
| `OK` | Sources producing submittable events |

**Example output:**
```
=== BROKEN — need config fixes (3 sources) ===
  SOURCE                               FOUND  SUBMIT  ISSUES
  ------------------------------------------------------------------------------------------
  charles-street-video                   144       0  no_startDate  (skipped=144)
  some-venue                               0       0  http_404: https://example.com/events

=== WARNINGS — all-midnight or headless-only (12 sources) ===
  SOURCE                               FOUND  SUBMIT  ISSUES
  ----------------------------------------------------------------------
  comedy-bar                             634     634  headless_required
  mercer-union                             9       9  headless_required

=== OK — 43 sources ===
  ...

Summary: 58 total | 3 broken | 12 warnings | 43 ok
```

**Interpretation notes:**
- `headless_required` in WARNINGS is expected locally — Tier 2 sources require
  `SCRAPER_HEADLESS_ENABLED=true` and work fine on staging. Not a bug.
- `all_midnight` means dates were extracted but all times are `T00:00:00` — either
  the site doesn't publish times (acceptable) or the time selector is missing/broken.
- Any source in BROKEN needs a config fix before it will produce events.

### Verifying Results

After a scrape run, verify results via the staging API:

```bash
source .deploy.conf.staging

# Check the API is serving events
curl -s "https://$NODE_DOMAIN/api/v1/events?limit=1" \
  | jq '.items | length'

# Check the review queue (events needing human review).
# Admin routes require a JWT — exchange the admin API key for one first.
ADMIN_JWT=$(curl -s -X POST -H "Authorization: Bearer $PERF_ADMIN_API_KEY" \
  "https://$NODE_DOMAIN/api/v1/auth/token" | jq -r '.token')
curl -s "https://$NODE_DOMAIN/api/v1/admin/review-queue?status=pending&limit=10" \
  -H "Authorization: Bearer $ADMIN_JWT" \
  | jq '[.items[] | {name: .eventName, start: .eventStartTime}]'

# List recent scraper runs (requires DB access)
source .env
psql "$DATABASE_URL" -c "
  SELECT source_name, status, events_new, events_dup, started_at
  FROM scraper_runs
  ORDER BY started_at DESC
  LIMIT 20;
"
```

---

## Adding New Sources

### Quickest path: AI-assisted generation (recommended)

Use the shared `configure-source` agent skill (canonical instructions in
`skills/configure-source/SKILL.md`):

```bash
# Single URL
/configure-source https://example.com/events

# File of URLs (one per line)
/configure-source urls.txt

# In Codex, invoke the same workflow as a skill
$configure-source https://example.com/events
```

The command inspects the URL, proposes CSS selectors, validates live, checks the
org database for a match, and writes `configs/sources/<name>.yaml`. It also infers
the source's primary domain (arts, music, culture, etc.) from the site content and
sets the `domain` field accordingly. It runs up to
5 URLs in parallel via subagents. See [Agentic Scraping Workflow](#agentic-scraping-workflow)
for a detailed comparison of `/configure-source` vs `scraper-worker` and when to
use each.

**After generating configs, sync to the database:**

```bash
server scrape sync
```

### Manual path

1. Check whether the site has JSON-LD:
   ```bash
   server scrape inspect https://example.com/events
   # Look for "Event hrefs" and top CSS classes in the output
   ```
2. If JSON-LD exists, create a minimal Tier 0 config.
3. If the site exposes a GraphQL API (e.g. DatoCMS), create a Tier 3 config with a `graphql:` block.
4. If no JSON-LD and no GraphQL, use `server scrape test` to iterate on selectors before writing the config. Use `tier: 2` if the site requires JavaScript rendering.
5. Test with `--source-file` (bypasses DB, uses the file directly):
   ```bash
   server scrape source --source-file configs/sources/my-new-source.yaml --dry-run --verbose
   ```
6. Sync to database: `server scrape sync`
7. Submit a PR with the new `configs/sources/<slug>.yaml` file.

### Currently Configured Sources (Tier 1)

| Name | URL | Events/page | Notes |
|------|-----|-------------|-------|
| harbourfront-centre | harbourfrontcentre.com/whats-on/ | 106 | |
| toronto-reference-library | tpl.bibliocommons.com/v2/events | 21 | Screen-reader span duplication |
| gardiner-museum | gardinermuseum.on.ca/whats-on/ | 7 | |
| soulpepper | soulpepper.ca/performances | 9 | |
| moca | moca.ca/events | 20 | Elementor template ID hook — fragile |
| factory-theatre | factorytheatre.ca/whats-on/ | 5 | |
| tarragon-theatre | tarragontheatre.com/whats-on/ | 13 | No dates on listing page |
| coc | coc.ca/tickets/2526-season | 7 | Season URL — annual update needed |
| national-ballet | national.ballet.ca/performances/202627-season/ | 9 | Season URL — annual update needed |
| rom | rom.on.ca/whats-on/events | 120 | 3 pages; Drupal span duplication |

### Currently Configured Sources (Tier 3)

| Name | Variant | Endpoint | Notes |
|------|---------|----------|-------|
| tranzac | GraphQL | graphql.datocms.com | DatoCMS public token; url_template constructs `/events/<slug>` |
| burdock-brewery | REST | showpass.com/api/public/events/?venue=17330 | Showpass venue API; paginated; 34 events across 2 pages |

See `configs/sources/README.md` for full status including disabled sources and unverified candidates.  
See `docs/integration/disabled-sources.md` for a detailed breakdown of every disabled source and its recommended fix path.

---

## Observability

### Prometheus Metrics

The scraper emits three metrics, all in the `togather_scraper_*` namespace:

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `togather_scraper_runs_total` | Counter | `source`, `tier`, `result`, `slot` | Completed scrape runs (result: `success` \| `error` \| `dry_run`) |
| `togather_scraper_run_duration_seconds` | Histogram | `source`, `tier`, `slot` | Wall-clock time per scrape run |
| `togather_scraper_events_total` | Counter | `source`, `tier`, `outcome`, `slot` | Events processed (outcome: `found` \| `submitted` \| `created` \| `duplicate` \| `failed`) |

The `source` label is set to the source config `name` for named sources, and to
`parsedURL.Hostname()` for ad-hoc `ScrapeURL` calls (i.e. `server scrape url <URL>`).
The `tier` label reflects the extraction tier used: `"0"` (JSON-LD), `"1"` (Colly CSS),
`"2"` (headless browser), or `"3"` (GraphQL API).

**Cardinality note:** The hostname-derived label is safe today because `ScrapeURL`
is only called from the CLI with a bounded set of operator-supplied URLs. Do NOT
call `ScrapeURL` from a user-facing HTTP endpoint — the label would become unbounded
and cause Prometheus memory growth. If that call-site is ever added, normalise the
label (e.g. strip subdomains, cap length) or use a fixed `"ad_hoc"` value.

For full metric documentation and dashboard guidance, see
[docs/deploy/monitoring.md](../deploy/monitoring.md).

---

## Public URL Submission

External contributors can suggest event source URLs without an API key via the
public URL submission endpoint. Submitted URLs are stored as `pending_validation`
and asynchronously checked (HEAD request + robots.txt) by a River background worker
before an admin reviews them.

### Endpoint

```
POST /api/v1/scraper/submissions
```

No authentication required. Rate-limited to **5 URLs per IP per 24 hours**.
Maximum 10 URLs per request. URLs submitted within 30 days are deduplicated.

### Request

```http
POST /api/v1/scraper/submissions
Content-Type: application/json

{
  "urls": [
    "https://example.com/events",
    "https://another-venue.ca/calendar"
  ]
}
```

### Response

```json
{
  "results": [
    {
      "url": "https://example.com/events",
      "status": "accepted",
      "message": "URL queued for review"
    },
    {
      "url": "https://another-venue.ca/calendar",
      "status": "duplicate",
      "message": "Already submitted within 30 days"
    }
  ]
}
```

Per-URL `status` values:

| Status | Meaning |
|--------|---------|
| `accepted` | URL queued for async validation |
| `duplicate` | Same normalized URL already submitted within 30 days |
| `rejected` | Invalid URL (bad scheme, no host, etc.) |
| `rate_limited` | IP quota exhausted; remaining URLs in batch not accepted |

### Admin Endpoints

Admins can list and review submissions with a JWT:

```
GET  /api/v1/admin/scraper/submissions?status=pending_validation&limit=50&offset=0
PATCH /api/v1/admin/scraper/submissions/{id}
```

**List query params:** `status` (optional filter), `limit` (1–200, default 50),
`offset` (default 0).

**PATCH body:**
```json
{
  "status": "processed",
  "notes": "Good source, added to configs/sources/example.yaml"
}
```

Valid `status` values for admin PATCH: `processed` | `rejected`.

---

## Agentic Scraping Workflow

Use [discover-sources](source-discovery.md) to find local calendars, prepare
drafts using portable recipes, or investigate failing sources on an existing
node. It hands off individual feed drafts to the configuration tools below.

### Tool comparison

| | `configure-source` skill | `scraper-worker` agent |
|---|---|---|
| **What it is** | A shared agent skill (orchestrator) | A shared custom subagent role |
| **When to use** | Adding new sources — one or many URLs at once | Single-URL deep investigation, fixing broken configs, manual config work |
| **Invocation** | OpenCode: `/configure-source URL`; Codex: `$configure-source URL` | Launched automatically by the skill, or requested by name for focused work |
| **Parallelism** | Dispatches up to 5 `scraper-worker` subagents in parallel | Runs as a single focused agent |
| **Handles** | URL parsing, conflict detection, batch dispatch, result summary, git instructions | Platform detection, DOM inspection, selector proposal, live validation, YAML writing |
| **Does NOT** | Run git commands (tells you what to commit) | Run git commands (orchestrator handles that) |

### How they relate

`configure-source` is the **orchestrator** and `scraper-worker` is the **worker**.
When you invoke the skill with `https://a.com https://b.com`, the orchestrator:

1. Checks for existing configs in `configs/sources/`
2. Launches one `scraper-worker` subagent per URL (up to 5 in parallel)
3. Collects results and prints a summary table
4. Tells you what to commit

You can also use `scraper-worker` directly when you need focused, interactive work
on a single source — e.g. debugging a broken config, iterating on selectors, or
handling a complex site that needs manual guidance.

### Recommended workflow

#### Adding new sources (batch)

```bash
# 1. Run the orchestrator with one or more URLs (use $configure-source in Codex)
/configure-source https://example.com/events https://another.ca/calendar

# 2. Review the generated YAML files
cat configs/sources/example.yaml

# 3. Test with --source-file (bypasses DB)
server scrape source --source-file configs/sources/example.yaml --dry-run --verbose

# 4. Sync to database
server scrape sync

# 5. Commit
git add configs/sources/ && git commit -m "feat(scraper): add selectors for example, another"
```

#### Fixing or debugging a single source

Use `scraper-worker` directly via the Task tool, or just work manually with
the CLI:

```bash
# Inspect what the scraper sees
server scrape inspect https://example.com/events

# Headless capture with screenshot for visual debugging
SCRAPER_HEADLESS_ENABLED=true server scrape capture https://example.com/events \
  --screenshot /tmp/page.png --network

# Test selectors live (Tier 1 only)
server scrape test https://example.com/events \
  --event-list ".event-card" --name "h2" --url "a.event-link"

# Validate full config via --source-file
server scrape source --source-file configs/sources/example.yaml --dry-run --verbose

# After fixing, sync to DB
server scrape sync
```

#### After any config change

Always sync to the database after modifying YAML configs. The scraper reads from
the database by default — unsync'd YAML changes will be ignored at runtime.

```bash
server scrape sync
```

See [Config Storage: YAML + Database](#config-storage-yaml--database) for the full
explanation of the dual storage model.

---

## Security Design

- **Body size limits**: HTML responses capped at 10 MiB; ingest API responses at 1 MiB
- **No-redirect HTTP client**: Prevents SSRF via open redirect chains
- **robots.txt compliance**: Tier 0 checks manually; Colly checks natively
- **Signal-aware context**: CLI commands respect `SIGINT`/`SIGTERM` for clean shutdown
- **No credentials in configs**: API key passed via flag or environment variable only
