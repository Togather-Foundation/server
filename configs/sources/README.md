<!-- AGENT:NAV
purpose:~events;enabled;event;page;tier;url;disabled;selectors
lines:520
nav[20]{s,n,name,about}:
27,494,#GTA Event Source Configs,~events;event;enabled;page;tier
34,40,##Tiers,~source;extraction;ics;scrape;selectors
74,27,##Headless Config Fields,~wait;headless;selector;button;card
101,7,##Top-Level Fields,~review;arts;companion;cross;source
108,156,##Status Summary,~enabled;events;disabled;page;url
110,11,###Tier 0,~json;enabled;auto;event;extracted
121,42,###Tier 1,~enabled;page;disabled;events;tpl
163,32,###Tier 2,~enabled;disabled;url;events;containers
195,69,###Tier 3,~org;eventbrite;events;date;start
264,113,##Selector Syntax,~event;selectors;url;attribute;description>Standard CSS selectors
266,19,###Publisher occurrence IDs,~occurrence;url;ids;stable;changes
285,23,###URL-based event IDs after an origin change,~event;identity;origin;publisher;provenance
308,19,###Explicit calendar and clock fields,~detail;pages;date;docs;integration
332,21,###Attribute extraction with `::attribute` syntax,~data;attribute;event;attributes;text
353,24,###Multi-Element Description Selectors,~description;selectors;warning;event;content
377,134,##Individual Source Notes,~events;yaml;tier;listing;event>thepowerplant;workman-arts.yaml;inside-out.yaml;glad-day-bookshop.yaml;ago;crows-theatre.yaml;rcmusic;toronto-reference-library.yaml;gardiner-museum.yaml;soulpepper.yaml;heritage-toronto.yaml;factory-theatre.yaml;st-lawrence-market.yaml;coc.yaml;national-ballet.yaml;theatre-passe-muraille.yaml;east-end-arts.yaml;roy-thomson-massey-hall.yaml;imagine-native.yaml;four-oh-one-richmond.yaml;harbourfront-centre.yaml;tarragon-theatre.yaml;dance-immersion.yaml;lula-lounge.yaml;hot-docs.yaml;moca.yaml;toronto-symphony-orchestra.yaml
417,5,###rom.yaml,~events;whats;rom;url;120
493,8,###xtsc.yaml,~event;events;zuluru;data;dates
501,10,###york-university.yaml,~mec;ics;feed;tier;events
511,10,##Research Archive: Unverified Candidates,~https;events;tiff;toronto;animerevolution
-->

# GTA Event Source Configs

This directory contains YAML configuration files for each scrape source.
Scraper sources are config-only. Keep source URLs and extraction rules in YAML
and extend the shared scraper when a new reusable capability is needed. See the
[source configuration guide](../../docs/integration/scraper.md#source-configuration).

## Tiers

| Tier | Description | Method | Tool |
|------|-------------|--------|------|
| 0 | Static feeds: JSON-LD in HTML or ICS calendar feed | No selectors (auto-extraction) | `scrape url` |
| 1 | CSS selectors on static HTML | CSS selectors | `scrape url` / `scrape source` |
| 2 | CSS selectors on JS-rendered HTML (headless Chromium via go-rod) | CSS selectors + headless | `scrape url --headless` / `scrape source` with `SCRAPER_HEADLESS_ENABLED=true` |

**Tier 0 notes:** JSON-LD extraction happens automatically from `<script type="application/ld+json">` tags in the page
source. ICS feed extraction (via `extraction_method: ics`) bypasses CSS selectors and parses calendar events
directly. For detailed ICS configuration, see [ics-feeds.md](ics-feeds.md).

**BiblioCommons RSS notes** (`extraction_method: bibliocommons_rss`): the events feed paginates at
**25 items per page**, so `max_pages` must be large enough to cover the source's full upcoming
inventory — e.g. `max_pages: 260` is page capacity for ~6,500 events, which covers Toronto Public
Library's ~6,111 measured upcoming events (2026-11-07). Paging stops at the first empty page (or a
page that repeats what was already seen), so generous headroom is cheap.

Two operational prerequisites for full coverage:
- **`max_batch_size` must be at least the inventory size** (~6,500 for TPL). The scrape job copies
  `max_batch_size` into the per-run limit and the extractor truncates its result to it, so a smaller
  value keeps only the first N events. The run now reports this as a `result_truncated_by_limit`
  quality warning (persisted in `scraper_runs.metadata`), but the tail is still not submitted
  (the ingest client already chunks POSTs at 100 internally, so this is a per-run cap, not a batch
  size).
- **`SCRAPER_SOURCE_JOB_TIMEOUT_SECONDS` must accommodate extraction + submissions** — raising it to
  roughly 900-1800 s for a full TPL run; the 300 s default is not enough for ~235 s of extraction
  plus ~6,100 submissions.

Platform details: `docs/integration/event-platforms.md` § "BiblioCommons (public libraries)".

**Civic Tech Toronto** uses the organizer's meetup index as its primary source,
same-origin event and venue detail selectors, and a Guild ICS calendar as a
supplemental feed. The exact registration URL joins the two feeds. Its source
identity remains the organizer event URL and event ID. After deploying the
enrichment support, run `make migrate-up` and `server scrape sync` to update the
existing source config in the database; sync preserves its enabled status. See
the [linked detail and enrichment guide](../../docs/integration/scraper.md#reusable-linked-details-and-supplemental-feeds)
for the config contract and dry-run workflow.

## Headless Config Fields (Tier 2 YAML)

| Field | Type | Default | Notes |
|-------|------|---------|-------|
| `headless.wait_selector` | string | `body` | CSS selector to wait for before extracting. Use the most specific stable element on the page. |
| `headless.wait_timeout_ms` | int | 10000 | Max ms to wait for `wait_selector`. Increase for slow SPAs. |
| `headless.wait_network_idle` | bool | false | After `wait_selector` resolves, also wait for XHR/fetch requests to settle (500 ms idle window). Use for async widget embeds that populate the DOM after the initial selector appears. |
| `headless.undetected` | bool | false | Enable stealth evasions (patches `navigator.webdriver`, fake plugins) for sites that block headless Chrome. |
| `headless.pagination_button` | string | — | CSS selector for a JS "next page" button. If the site uses URL-based pagination, use `selectors.pagination` instead. |
| `selectors.load_more.max_events` | int | — | Opt into same-page Load More for Tier 2; positive cap on distinct extracted cards. Requires `headless.pagination_button`. |
| `selectors.load_more.expand_button` | string | — | Card-scoped selector to reveal details on each card after pagination. |
| `selectors.load_more.expand_wait_selector` | string | — | Card-scoped selector for the loaded details; required with `expand_button`. |
| `selectors.load_more.expand_close_button` | string | — | Optional card-scoped selector to close details before opening the next card. |
| `headless.rate_limit_ms` | int | 1000 | Delay between page loads in ms. |
| `headless.headers` | map[string]string | — | Extra HTTP headers to inject (e.g. `Accept-Language`). |

For same-page Load More, `max_pages` counts the initial listing plus clicks;
`headless.wait_timeout_ms` bounds the wait for new distinct cards after each
click. The scraper stops when the button is absent or disabled, no distinct card
appears before the timeout, or either cap is reached. Iframe and network
interception extraction cannot be combined with this mode. Compare the dry-run
count with both caps and the publisher's listings: reaching a cap can silently
omit later events. The scheduled job's `max_batch_size` is a separate cap.
When expansion is configured, extraction waits up to `wait_timeout_ms` for
each card and fails the scrape if its required details cannot be opened or
found. Select dates from the expanded content, and verify them on the live page.

## Top-Level Fields

| Field | Type | Default | Valid Values | Notes |
|-------|------|---------|--------------|-------|
| `domain` | string | `arts` | `arts`, `music`, `culture`, `sports`, `community`, `education`, `general` | Sets the default `event_domain` for all events from this source. Falls back to schema.org `@type` mapping (defaults to `arts`) when empty. |
| `suppress_review_warnings` | []string | `[]` | One of `cross_week_series_companion`, `low_confidence`, `missing_description`, `missing_image`, `multi_session_likely` | Benign heuristic codes that must not push events from this source into `pending_review`. Warnings are still generated and passed to the ingest pipeline, and are stored/returned when the event is review-flagged; duplicate, boundary and date-plausibility codes (`too_far_future`, `ambiguous_year_far_future`) cannot be suppressed. Any other code makes config validation fail (`server scrape sync` exits non-zero). Suppressing `cross_week_series_companion` also skips companion cross-linking. See `docs/integration/scraper.md` § "Per-source review-warning suppression". |

## Status Summary

### Tier 0 (ICS / JSON-LD extraction)

| Source | Status | Platform | Extraction Method | Notes |
|--------|--------|----------|-------------------|-------|
| akin-collective | **enabled** | Event JSON-LD | JSON-LD | Auto-extracted from HTML schema |
| bloor-yorkville-bia | **enabled** | WordPress Tribe | JSON-LD | Auto-extracted from HTML schema |
| buddies-in-bad-times | **enabled** | Generic JSON-LD | JSON-LD | Auto-extracted from HTML schema |
| york-university | **enabled** | WordPress MEC | ICS feed | `https://events.yorku.ca/?mec-ical-feed=1` |

For JSON-LD listings missing a public registration link, see [Registration links from Tier 0 event pages](../../docs/integration/scraper.md#registration-links-from-tier-0-event-pages) for the bounded `selectors.jsonld_details` option.

### Tier 1 (validated 2026-03-04)

| Source | Status | Events | Notes |
|--------|--------|--------|-------|
| harbourfront-centre | **enabled** | 106/page | CSS selectors on /whats-on/ |
| toronto-reference-library | disabled (superseded by tpl-* RSS sources) | 21/page | tpl.bibliocommons.com/v2/events |
| tpl-events | **enabled** | ~6,100 | BiblioCommons RSS, full feed (no filter); 25/page, `max_pages: 260` |
| tpl-career-job-search | **enabled** | 33 | BiblioCommons RSS `types=68b050d1…` |
| tpl-artificial-intelligence | **enabled** | 79 | BiblioCommons RSS `types=68caafcb…` |
| tpl-career-coaches-in-residence | **enabled** | 12 | BiblioCommons RSS `programs=68b0553a…` |
| tpl-innovator-in-residence | **enabled** | 44 | BiblioCommons RSS `programs=68b0559e…` |
| gardiner-museum | **enabled** | 7/page | gardinermuseum.on.ca/whats-on/ |
| soulpepper | **enabled** | 9/page | soulpepper.ca/performances |
| moca | **enabled** | 20/page | moca.ca/events; Elementor template ID hook — fragile |
| factory-theatre | **enabled** | 5/page | factorytheatre.ca/whats-on/ |
| tarragon-theatre | **enabled** | 13/page | tarragontheatre.com/whats-on/; no dates on listing page |
| coc | **enabled** | 7/page | coc.ca/tickets/2526-season; season URL — needs annual update |
| national-ballet | **enabled** | 9/page | national.ballet.ca/performances/202627-season/; season URL |
| rom | **enabled** | 120/page | rom.on.ca/whats-on/events; Drupal hidden-span duplication in names |
| the-danforth | **enabled** | 63 across 2 pages (62 future) | Live Nation official venue listing. The 2026-12-06 dry run verified UTC start times and excluded two titles marked `NOT A CONCERT TICKET`. The scraper follows the venue's `Next Page` link inside `<noscript>`. A live dry run matched the explicit two-page inventory. |
| dance-immersion | **enabled** | 10 | `/category/events/` WordPress archive; `article.post-entry` containers |
| heritage-toronto | disabled | 0 (seasonal) | Selectors ready (`li.wp-block-post`); off-season, re-enable in spring |
| east-end-arts | disabled | — | `article` containers present but no date elements in DOM |
| hot-docs | disabled | — | Agile box office widget (third-party JS); events never appear in DOM even headless |
| rcmusic | disabled | — | AWS CloudSearch JS widget into empty div — confirmed non-viable |
| ago | disabled | — | 403 Cloudflare bot protection |
| glad-day-bookshop | disabled | — | `robots.txt` has `Disallow: /*` — contact site owner |
| crows-theatre | disabled | — | Context deadline / Rod navigate timeout on both Tier 1 and Tier 2; likely Cloudflare |
| imagine-native | disabled | — | `/year-round/events/` returns 404; no replacement events listing found |
| inside-out | disabled | — | Eventive JS widget; DOM empty after headless render |
| theatre-passe-muraille | disabled | — | Elementor; dates in unstyled `<p>` tags with no consistent selector |
| workman-arts | disabled | — | AJAX filter + Showpass widget; events never in static or headless DOM |
| st-lawrence-market | disabled | — | Anti-bot skeleton response (all event slots empty); not viable |

The `the-danforth` config uses a new Live Nation feed URL after the original
`https://www.thedanforth.com/shows` returned HTTP 429. Sync updates the named
scraper and preserves its existing runtime enabled setting. The new URL gets
its own feed identity, and existing events keep their prior source attributions.
Staging applies the config during deployment through `scrape sync`. For a local
server, run `server scrape sync` against its database.
See [per-feed provenance and source identity](../../docs/integration/scraper.md#per-feed-provenance-and-source-identity).

### Tier 2 (validated 2026-03-04)

Requires `SCRAPER_HEADLESS_ENABLED=true`. All sources below were evaluated with
`server scrape capture <URL> --format inspect` against a headless Rod browser.

| Source | Status | Events | Platform | Notes |
|--------|--------|--------|----------|-------|
| 918-bathurst | **enabled** | 0 (seasonal) | WordPress | URL changed to `/ourevents/list/`; off-season at time of review |
| amici-ensemble | **enabled** | 4 | Elementor WP | `#concerts` section; column-based layout |
| beaches-jazz | **enabled** | 6 (seasonal) | WordPress | Seasonal festival; date headers used as name fallback |
| comedy-bar | **enabled** | 634 | Custom WP | URL changed to `/events/1` (Bloor venue); `div.card` containers |
| electric-island | **enabled** | 28 | Webflow | URL changed to `/artists` (Webflow CMS items); `/events` only has season headers |
| four-oh-one-richmond | **enabled** | 2 | Alpine.js/WordPress | `a.tiles__tile--event` containers; Alpine hydrates after load |
| history-toronto | **enabled** | 12 | Custom WP | Date from 3 child `<span>` elements concatenated |
| images-festival | **enabled** | 13 | Custom WP | Also fixed JSON tags bug (`SelectorConfig` — `srv-2db1q`) |
| mercer-union | **enabled** | 9 | Vue SPA | `div.grid-item` containers |
| roy-thomson-massey-hall | **enabled** | 12 | SPA | URL changed to masseyhall.mhrth.com/tickets/; `div.event-row` containers |
| toronto-holocaust-museum | **enabled** | 4 | Angular SPA | Requires 20s wait; Angular hydration on `app-root` |
| toronto-society-of-architects | **enabled** | 9 | Custom WP | `div.tsa-event` containers |
| toronto-symphony-orchestra | **enabled** | 189 | React SPA | tso.ca/concerts-and-events/calendar; `li.event-card` containers |
| west-queen-west-bia | **enabled** | 26 | WordPress + EventON | EventON AJAX; waits via `:has()` CSS selector |
| yohomo | **enabled** | 107 | Webflow | URL changed to homepage; date format "Tue . Feb 24" from `p.text-style-allcaps` |
| burdock-brewery | disabled | 0 | InLight Labs embed | Async embed times out; Showpass API has 31 events (`srv-71948` tracks future work) |
| church-wellesley-village-bia | disabled | 0 | Wix OOI | Widget never renders within Rod timeout; no extractable DOM |
| lula-lounge | disabled | — | Wix | `/events` URL returns 404; no replacement listing page found |
| mammalian-diving-reflex | disabled | 0 | Custom | `/shows/` returns 404; no events listing page found |
| obsidian-theatre | disabled | 0 | WordPress | Dates only on detail pages, not on listing |
| orpheus-choir-toronto | disabled | 0 | Gutenberg WP | No repeating container; `wp-block-columns` with `hr` separators — not selectable |
| reel-asian | disabled | 0 | WordPress + Elevent | Cross-origin Elevent iframe; same-origin policy blocks CSS access |
| tranzac | **enabled** | 20 (default API page) | DatoCMS GraphQL (Tier 3) | Public read-only token from `/calendar` runtime `public.datoCmsToken`; refreshed 2026-11-10. Private bookings excluded by URL/title rules. |
| xtsc | disabled | 102 names | Zuluru | Event titles in `data-event` attributes now extractable via `::attribute` syntax; dates not on listing page |

### Tier 3 (REST JSON — Eventbrite organizer pages)

**Eventbrite organizer-page pattern (discovered 2026-08-15, STRATEGIC ticket t_cdc42532):**
Eventbrite `/o/<org-slug>-<org-id>` pages embed all upcoming event data in
`__NEXT_DATA__` (pageProps.upcomingEvents[]) but contain ZERO
`application/ld+json` blocks, so Tier 0 cannot read them. The Next.js
organizer-profile frontend instead fetches the same data from a **public JSON
API requiring NO authentication**:

```
https://www.eventbrite.ca/organizer-profile/api/organizers/<ORG_ID>/events/?page=1&pageSize=200
```

Response: `{"events":[{...}], "hasMore": bool, "total": int}` — one page with
pageSize=200 covers even large orgs (Lula: 27 events, hasMore=false). Fields:
name, url, start_date ("2026-08-15"), start_time ("20:30:00"), end_date,
end_time, timezone, image.url, primary_venue.name, ticket_availability.
The scraper's own UA (Togather-SEL-Scraper/0.1) is accepted (verified HTTP 200);
no Cloudflare challenge, no cookies, no OAuth.

**Config template** (one config per org; org_id is the numeric suffix of the /o/ slug):

```yaml
name: "eventbrite-<org-slug>"
url: "https://www.eventbrite.ca/o/<org-slug>-<org-id>"
tier: 3
schedule: "daily"
trust_level: 5            # 8 for libraries/gov (TPL), 6 for established venues
license: "CC0-1.0"        # Also supports CC-BY-4.0 and OGL-Toronto.
# attribution_text: "Credit and applicable notices supplied by the publisher."
# attribution_url: "https://example.com/publisher-catalogue"
domain: <arts|music|culture|community|education>
timezone: "America/Toronto"
enabled: false            # flip true after dry-run shows >= 3 events
max_pages: 1
rest:
  endpoint: "https://www.eventbrite.ca/organizer-profile/api/organizers/<ORG_ID>/events/?page=1&pageSize=200"
  results_field: "events"
  field_map:
    name: "name"
    # field_map value templating (t_e07780ca) combines the split date/time fields:
    start_date: "{{.start_date}}T{{.start_time}}"
    end_date: "{{.end_date}}T{{.end_time}}"
    url: "url"
    location: "primary_venue.name"
    image: "image.url"
    description: "summary"
```

**Note (resolved):** the API splits start_date/start_time into separate fields.
Previously this lost start times (all events normalized to T00:00:00 / all_midnight
quality warning). `field_map` value templating (a value containing `{{.key}}` renders
as a Go `text/template` against the item map) now combines them into full RFC 3339
timestamps.

**Validated orgs (2026-08-15):**

| Source | Status | Events now | org_id |
|--------|--------|-----------|--------|
| eventbrite-lula-lounge | **enabled** | 27 | 19825205758 |
| eventbrite-socap-comedy | **enabled** | 8 | 6898984189 |
| eventbrite-tpl-programs | disabled (1 event now) | 1 | 72000428503 |

Other candidate org_ids (0 upcoming events as of 2026-08-15, mid-season lull —
re-check when orgs publish): Burdock 103809367271, Music Toronto 59613130173,
Toronto Bach Festival 18386248073, Toronto Concert Band 12016971059, The 519
11100867914, Jokers 65516133963, Dance Hub 72600811973, Goh Ballet 46515927053,
Tablao Flamenco 9902789664.

## Selector Syntax

### Publisher occurrence IDs

For CSS sources whose event URLs are recycled, `selectors.occurrence_id` can
extract a stable publisher occurrence ID as text or with `::attribute` syntax,
for example `.ticket::data-occurrence-id`. Confirm that the identifier is unique
per show, including separate sets on the same day, and remains stable when a
show is rescheduled. Missing IDs cause the event to be skipped. This option changes
source IDs, so enabling it for an existing source requires an ingest migration
plan to avoid duplicates.

If no stable occurrence ID is available for a confirmed recycled URL,
`selectors.occurrence_id_from_start: true` instead derives an ID from the
detail URL and the published start timestamp. A URL selector and an explicit year
and time are required. The URL must remain byte-stable: changing its scheme,
slash, query, or spelling changes the ID and requires reconciliation. Separate sets at
different times have different IDs, while sets sharing the same URL and start
cannot be distinguished. A reschedule changes the ID and creates a new event;
reconcile the old occurrence separately. Do not set both identity options.

### URL-based event IDs after an origin change

If a publisher moves a tier 1 or tier 2 CSS listing and its event pages to a new origin without
changing event paths, keep the original feed `url` and add the current listing
under `urls`. To preserve previously ingested URL-based event IDs, set the
publisher's current event origin as `from` and the historical origin as `to`.

```yaml
selectors:
  url: "a.event-link"
  event_id_origin:
    from: "https://current.example.org"
    to: "https://historical.example.org"
```

Use HTTP(S) origins without a trailing slash, credentials, path, query, or
fragment. The mapping applies only to URL-derived IDs whose event URL matches
the configured `from` origin. The scraper keeps
the published event URL, fetch targets, and explicit publisher and occurrence IDs.
Before enabling the mapping, compare the derived IDs with stored IDs for events
that still appear in the listing. Path or query changes require separate
reconciliation.

### Explicit calendar and clock fields

CSS tiers can opt into `selectors.explicit_date` for separate calendar date,
start, end, and doors fields. Each field has a `selector` and optional `pattern`
with exactly one capture group; attribute selectors use `::attribute`. Doors
are preserved separately and become the start only with `use_doors_as_start`.
See [Explicit date and time fields](../../docs/integration/scraper.md#explicit-date-and-time-fields)
for an example and precedence rules.

For listing pages with stale dates, see [Dates from listing detail pages](../../docs/integration/scraper.md#dates-from-listing-detail-pages) for the bounded `selectors.detail_pages` option. For detail pages with multiple showtimes, see [Performance calendars on event detail pages](../../docs/integration/scraper.md#performance-calendars-on-event-detail-pages). When the detail HTML publishes the venue and the listing dates are correct, see [Venues on event detail pages](../../docs/integration/scraper.md#venues-on-event-detail-pages).

When a Tier 1 card shares one date label across several showtimes, see
[Multi-occurrence consolidation](../../docs/integration/scraper.md#multi-occurrence-consolidation)
for `selectors.date_selectors_repeat_singletons`.

When a Tier 1 or Tier 2 listing embeds a venue name inside other text, see
[Venue names embedded in other text](../../docs/integration/scraper.md#venue-names-embedded-in-other-text)
for `selectors.location_pattern`.

### Standard CSS selectors

All selectors use standard CSS syntax (e.g. `.class-name`, `#id`, `tag`, `tag.class`).
Attribute selectors like `[href*='pattern']` are supported on Tier 1 and Tier 2.

### Attribute extraction with `::attribute` syntax
When event data is stored in HTML attributes (not visible in the DOM text), use the
`selector::attribute` syntax to extract the attribute value instead of text content.

**Example:**
```yaml
selectors:
  event_list: "span.prices"
  name: "span.prices::data-event"  # Extract from the data-event attribute
  url: "span.prices::data-link"    # Extract from the data-link attribute
```

This works on **Tier 1 (static CSS) and Tier 2 (headless)** for any selector field
that extracts text: `name`, `location`, `description`, `start_date`, `end_date`, etc.
Attribute extraction falls back to text content extraction if the selector contains no `::attribute` part.

The syntax is especially useful for:
- **Zuluru** sports league sites (e.g. XTSC) where event names live in `data-event` attributes
- **Calendar widgets** that store dates/times in data attributes and render them via JavaScript
- **Data-driven sites** that embed JSON or structured data in element attributes

### Multi-Element Description Selectors

When event descriptions are split across multiple HTML elements (e.g., a summary paragraph
plus expanded content), use `description_selectors` to extract and concatenate all fragments:

```yaml
selectors:
  event_list: "div.event-card"
  name: "h2.title"
  description_selectors:
    - ".summary"           # Lead paragraph
    - ".full-description"  # Expanded content
    - ".more-info"         # Additional details
```

This concatenates matched text with spaces. Non-matching selectors are skipped.
**This is the preferred approach.** The single `description` field is deprecated and
emits a validation warning when used. Migrate to `description_selectors` to silence the
warning. This feature solves truncated description issues (srv-nojwn).

**Precedence (deprecated):** When both `description` and `description_selectors` are set,
`description` takes priority and a warning is emitted. Migrate to `description_selectors`
only to resolve the warning.

## Individual Source Notes

### harbourfront-centre.yaml (Tier 1, enabled)
- Listing: `https://harbourfrontcentre.com/whats-on/` — 310KB static HTML.
- 106 events/page via `.wo-event` container.

### toronto-reference-library.yaml (Tier 1, enabled)
- Listing: `https://tpl.bibliocommons.com/v2/events` — 1.2MB static HTML, 21 events/page.
- Known: `cp-screen-reader-message` spans cause duplicated text in name/location fields. Acceptable — ingest normalization handles it.

### gardiner-museum.yaml (Tier 1, enabled)
- Listing: `https://gardinermuseum.on.ca/whats-on/` — 7 events/page via `article[role=item]`.
- Mix of exhibitions and events on one page; dates vary (ranges vs. specific times).

### soulpepper.yaml (Tier 1, enabled)
- Listing: `https://www.soulpepper.ca/performances` — 9 events/page via `article.listing-item`.
- Dates in `.run` div as ranges (e.g. "January 29 - March 1").

### moca.yaml (Tier 1, enabled)
- Listing: `https://moca.ca/events` — 20 events/page.
- Elementor/JetEngine site; uses template ID `div.elementor-20414 section` as stable hook — fragile if MOCA rebuilds its template.
- Dates concatenated from multiple `.jet-listing-dynamic-field__content` spans (includes cost + date + time).

### factory-theatre.yaml (Tier 1, enabled)
- Listing: `https://www.factorytheatre.ca/whats-on/` — 5 events/page via `.shows-block .column`.
- Dates in `<p>` with en-dash range format.

### tarragon-theatre.yaml (Tier 1, enabled)
- Listing: `https://tarragontheatre.com/whats-on/` — 13 productions/page.
- No dates on listing page — events will be dropped at normalisation without a start date.
- Dates only available on individual detail pages; needs Tier 2 depth scraping to unlock.

### coc.yaml (Tier 1, enabled)
- Listing: `https://www.coc.ca/tickets/2526-season` — 7 events via `div.events-grid__item`.
- Season-specific URL — needs annual update when COC publishes next season.

### national-ballet.yaml (Tier 1, enabled)
- Listing: `https://www.national.ballet.ca/performances/202627-season/` — 9 events via `li.upcoming-list-item`.
- Season-specific URL — needs annual update.

### rom.yaml (Tier 1, enabled)
- Listing: `https://www.rom.on.ca/whats-on/events` — 120 events across 3 pages with pagination.
- Drupal hidden-span pattern causes duplicated names (e.g. `"DinosaursDinosaurs"`). Ingest normalization handles it.
- Provided URL `/en/whats-on` returns 404; correct URL is `/whats-on/events`.

### toronto-symphony-orchestra.yaml (Tier 2, enabled)
- Fixed 2026-03-04. URL: `https://www.tso.ca/concerts-and-events/calendar`. 189 events.
- `li.event-card` containers; date in `div.event-card__date`; name in `h3.event-card__title`.
- Note: `:has(> child)` combinator is unsupported in goquery/cascadia — use plain `:has()` instead.

### roy-thomson-massey-hall.yaml (Tier 2, enabled)
- Fixed 2026-03-04. URL changed to `https://masseyhall.mhrth.com/tickets/`. 12 events.
- `div.event-row` containers; date in `div.event-date`; name in `div.event-title`.

### hot-docs.yaml (disabled)
- Events served via Agile Technologies box office widget (third-party domain). The widget JS
  loads event listings after page render; events never appear in DOM even with 25s headless wait.
  Not viable without API reverse-engineering.

### thepowerplant (not configured)
- Next.js SPA — only `jsx-` classes in static HTML, no event content. Needs Tier 2.

### rcmusic (not configured / disabled)
- Events loaded dynamically via AWS CloudSearch into an empty `<div id="tps-aws-results">`.
  Confirmed non-viable via headless inspection 2026-03-04. Needs API reverse-engineering.

### ago (not configured / disabled)
- `ago.ca/exhibitions-events` returns 403 — Cloudflare bot protection. Try different User-Agent or find public API.

### glad-day-bookshop.yaml (disabled)
- `robots.txt` has `Disallow: /*` — contact site owner for permission.

### dance-immersion.yaml (Tier 1, enabled)
- Fixed 2026-03-04. URL changed to `https://danceimmersion.ca/category/events/` (WordPress archive).
- `article.post-entry` containers; date in `time.date-container` (ISO 8601 datetime attr). 10 events.
- Note: dates are post-publication dates, not performance dates — acceptable for discovery.

### four-oh-one-richmond.yaml (Tier 2, enabled)
- Fixed 2026-03-04. `https://401richmond.com/events/`. 2 events.
- `a.tiles__tile--event` containers; Alpine.js hydrates after load; name in `h3`, date in `time`.

### lula-lounge.yaml (disabled)
- `lula.ca/events` returns 404 — Wix removed the events page 2026-03-04.
- Homepage links to Eventbrite and Fever; no dedicated events listing page.
- Eventbrite organizer page exists but scraping Eventbrite requires their API.

### imagine-native.yaml (disabled)
- `/year-round/events/` returns 404 as of 2026-03-04. No replacement events listing found.
- Homepage has `article.elementor-post` but these are news/blog posts, not structured events.

### crows-theatre.yaml (disabled)
- Consistently times out on both static fetch (context deadline exceeded) and headless Rod
  (navigate timeout) as of 2026-03-04. Likely behind Cloudflare bot protection or slow CDN.

### inside-out.yaml (disabled)
- Uses Eventive JS widget; DOM is empty after headless Rod render. Not viable without Eventive API.

### east-end-arts.yaml (disabled)
- `article` containers render in static HTML but no date elements appear in DOM.
  Events may be loaded via AJAX after the listing containers.

### theatre-passe-muraille.yaml (disabled)
- Elementor site; season listing has show names but dates are in unstyled `<p>` tags with no
  consistent CSS class or structure. Not selectable without structural change on the site.

### workman-arts.yaml (disabled)
- Events loaded via AJAX filter (Showpass widget). DOM is empty for event listings after headless render.

### st-lawrence-market.yaml (disabled)
- Returns an anti-bot skeleton response (all event content slots are empty spans).
  Not viable via CSS selectors.

### heritage-toronto.yaml (Tier 1, disabled — seasonal)
- Selectors ready: `li.wp-block-post` containers; date in `time.wp-element-button`.
- Currently off-season (0 events). Re-enable in spring when programming resumes.

### xtsc.yaml (Tier 1, disabled)
- Extreme Toronto Sports Club (trans/queer recreational sports league).
- Zuluru platform: event titles stored in `data-event` HTML attributes (e.g. "CoEd Turf Soccer 6s - Monday").
- 102 events found via `span.prices` containers with name extracted via `span.prices::data-event`.
- **Blocker:** Event dates/times not visible on listing page (`https://www.xtsc.ca/zuluru/events/`).
  Detail pages (`/zuluru/events/view?event=<id>`) contain dates but would require separate depth scrape.
  Not viable without detail-page scraping (Tier 2+ feature). Site respects `robots.txt` (Crawl-delay: 10).

### york-university.yaml (Tier 0 / ICS, enabled)
- **Migrated from Tier 2 to Tier 0 ICS on 2026-04-16.**
- Listing: `https://events.yorku.ca/?mec-ical-feed=1` — Modern Events Calendar (MEC) WordPress plugin with ICS feed export.
- Previous approach: Tier 2 headless scraping with `date_selectors` was ineffective because MEC stores dates in parent container attributes (`data-mec-cell`) rather than in text content of event articles.
- **Solution:** Use the ICS feed export endpoint (`?mec-ical-feed=1`), which MEC provides natively. ICS extraction is more efficient and reliable than DOM scraping.
- Trust level: 8 (university source).
- IANA timezone: `America/Toronto`.

---

## Research Archive: Unverified Candidates

The following sites from `docs/gta-events-report.md` have not yet been tested with
`server scrape inspect`. Run `/configure-source <url>` to evaluate:

- **Burlington PAC**: https://burlingtonpac.ca/events
- **TIFF**: https://www.tiff.net/events
- **The Rex Jazz Bar**: https://therex.ca/
- **Anirevo Toronto**: https://toronto.animerevolution.ca/home-2/
  - Has Event JSON-LD but with quality issues (bad dates, placeholder images) — try Tier 0 first
