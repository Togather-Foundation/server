---
name: configure-source
description: Generate or repair Togather scraper source configs from one or more live URLs by coordinating scraper-worker agents.
---
# Configure Source

Scraper sources are config-only. If the current configuration cannot express
the source, report the missing reusable capability. Add source-specific URLs
and rules in YAML. Keep implementation code shared across sources.

Given one or more URLs, generate working scraper source configs (Tier 0–3) for the
SEL scraper by dispatching each URL to a `scraper-worker` subagent.

You are an **orchestrator**. Parse the input, build the URL list, then delegate each URL
to a parallel subagent via the Task tool. Collect results and print a summary.

## Input

The argument(s) to this command can be:
- A single URL: `/configure-source https://example.com/events`
- Space-separated URLs: `/configure-source https://a.com/events https://b.com/events`
- A plain-text file of URLs (one per line): `/configure-source urls.txt`

If a file path is given, read it and extract all non-empty, non-comment lines as URLs.

## Discovery and repair drafts

When invoked by `discover-sources` for a draft,
dispatch the same scraper-worker with the explicit URL, target node and
worktree path, candidate evidence, and draft path outside `configs/sources/`.
Give it the portable recipe draft when one matched. For a repair, give it the
existing config and latest diagnostic evidence, and have it work on a copy.
Use one owner per source. Check the resolved feed identity and existing
inventory before dispatching, including separate feeds on a shared domain.

Ask the worker to validate via
`python3 skills/discover-sources/scripts/discovery.py validate <draft>`. Keep new
drafts disabled. Set `SCRAPER_HEADLESS_ENABLED=true` for Tier 2. A successful
command confirms extraction ran. Use the
[quality checks](../../docs/integration/source-discovery.md#validate-draft-quality)
to decide whether the draft passes. Preserve the deployed settings on repair copies and report
any proposed identity or policy changes. Collect the worker's `drafted` or
`failed` result and report the draft path, event counts and sample quality,
cap or truncation evidence, and unresolved issues. The
draft workflow ends after reporting and leaves the live node untouched.

### Slow ICS feeds

If an ICS fetch repeatedly times out while awaiting headers and prior runs or
publisher evidence suggest the feed is still viable, ask the worker to try a
higher `request_timeout_seconds` on the draft copy. Use a current server binary
and choose a bounded value based on observed response times, such as 60 seconds
for a feed that sometimes takes just over 30 seconds. Keep the request timeout
below the node’s `SCRAPER_SOURCE_JOB_TIMEOUT_SECONDS` (default 300 seconds), leaving time for parsing and ingest.

Dry-run the same feed with the draft, then report the previous and tested
timeouts, elapsed time, and whether events were returned. Check normal event
quality before recommending the override. If the feed still times out, record
it as unresolved and investigate publisher feed health. If scheduled runs stop
at the global timeout despite a higher deployed override, check the running
revision and synced source config. See [ICS source settings](../../docs/integration/ics-feeds.md#config-fields-for-ics-sources).

## Orchestration

### Step 1 — Build the URL list

Parse the input into a flat list of URLs. Skip blank lines and lines starting with `#`.

### Step 2 — Pre-flight checks

For each URL, check whether a config already exists:

```bash
ls configs/sources/   # scan existing names
```

Derive the source name for each URL using these rules:
- Strip `www.`, `tpl.`, and similar common subdomains
- Strip TLD (`.com`, `.ca`, `.org`, `.net`)
- Convert to lowercase-hyphenated (e.g. `harbourfrontcentre.com` → `harbourfront-centre`)
- Keep it recognizable but concise (max ~4 words)

Flag any URLs where a config already exists. If more than one such URL exists, ask
the user once: "The following configs already exist: X, Y, Z. Overwrite all, skip all,
or decide per-URL?" Apply the answer to all subagents as their `conflict_policy`.

When two publisher feeds describe the same events, check whether the primary
listing has stable event records and identity while a supported secondary feed
supplies missing fields. Keep both in one primary source config with an `enrich`
block; do not create a second source config merely to obtain supplemental fields.
Choose stable, unique keys on both feeds and verify they match exactly (including
case, query strings and trailing slashes). Configure only fields whose values
the secondary feed authoritatively supplies. Set `required_fields` for data
needed to pass validation, and use `same_local_date: true` when both feeds must
refer to the same local event date. Dry-run and inspect match, ambiguous match,
fallback and invalid-record warnings, and confirm source URL/event ID still come
from the primary listing. See the [supplemental feed guide](../../docs/integration/scraper.md#enriching-a-primary-source-from-a-supplemental-feed)
for supported YAML fields and limits.

If primary event pages expose details absent from listing cards, use
`selectors.detail_pages` when its same-origin selectors can express the page.
Preserve existing source event IDs when repairing a source. For a new source,
extract a stable ID from the primary event URL when the publisher exposes one.
Verify that detail-page failures drop the affected listing in the dry run.
For a venue published in the event detail HTML, omit `venue.link` and apply the
venue selectors directly to that page. Omit the nested detail `selectors` to
keep the listing dates when the detail page supplies only the venue. For inline
and linked venues, verify the address fields and geographic boundary against
the publisher. Check listing coverage, including off-site events. See [venues on event detail pages](../../docs/integration/scraper.md#venues-on-event-detail-pages).

For detail pages that group public performances into month and day cells, use
[`selectors.detail_pages.calendar`](../../docs/integration/scraper.md#performance-calendars-on-event-detail-pages)
when the page gives enough date and year evidence. Compare occurrence counts
with the publisher, including days with multiple performances.
A linked program index can use existing Tier 1 pagination. See
[Discovering programs from a linked index](../../docs/integration/scraper.md#discovering-programs-from-a-linked-index)
for selecting program links and filling missing titles from their detail pages.

For direct Tier 0 JSON-LD listings with missing offers, use
`selectors.jsonld_details` when a same-origin detail page contains exactly one
matching JSON-LD event and a stable public registration link. Choose a
`max_pages` budget based on measured listing coverage. Verify the offer URL
and unchanged listing identity in the dry run. See
[registration links from Tier 0 event pages](../../docs/integration/scraper.md#registration-links-from-tier-0-event-pages).

For feeds that explicitly withhold a physical venue until registration, verify
the public city and registration link during dry-run review. The
[withheld-venue ingest guidance](../../docs/integration/building-scrapers.md#venues-available-after-registration)
describes the fields an extraction method must supply. Keep RSVP pages separate
from any public online attendance URL.

For Tier 0 events that explicitly advertise online-only attendance and require
registration for access details, check the matching detail page for both the
publisher's attendance notice and its public registration link. Use the
[online attendance settings](../../docs/integration/scraper.md#online-attendance-from-tier-0-event-pages).
In mixed feeds, inspect offline and hybrid events as controls. Verify that the
result retains the listing identity, publishes the registration offer, and omits
location while access details are withheld.

### Step 2b — Sitemap hint (optional)

If the user mentions "sitemap" or the URL points to a sitemap XML, or you have prior
knowledge that the site's listing page is unscrapeable (Wix, Duda, etc.), include a
**sitemap hint** in the worker dispatch prompt. This tells the worker to check for a
sitemap before attempting regular listing-page scraping.

The scraper-worker already knows how to discover and configure sitemaps — you just
need to trigger the path by adding to the prompt:

```
Sitemap hint: the listing page may be unscrapeable. Check for a sitemap at
<DOMAIN>/sitemap.xml and /robots.txt before attempting listing-page scraping.
If a sitemap with event URLs exists, use sitemap-based config (see Sitemap Config
section in your instructions).
```

### Step 3 — Dispatch subagents in parallel batches

Launch subagents in parallel batches of **up to 5** at a time.
Wait for all agents in a batch to complete before starting the next batch.

For each URL, launch one Task subagent with `subagent_type: "scraper-worker"`.

The worker agent already has full instructions for inspecting pages, identifying tiers,
validating selectors, and writing YAML configs. You only need to pass it a prompt
containing:

- **URL** — the target URL to process
- **Conflict policy** — `skip`, `overwrite`, or `ask` (resolved in Step 2)
- **Domain** — infer `event_domain` from the site content (music venue → "music", art gallery → "arts", etc.) and set `domain:` in the config
- **No-git reminder** — reinforce that the worker must not run git commands

Example dispatch prompt:

```
Process this URL for CSS selector generation:

URL: https://example.com/events
Conflict policy: skip

Do NOT run git add, git commit, or git push — the orchestrator handles git.
```

Do **not** duplicate the worker's instructions in the prompt. The `scraper-worker`
agent type already contains all platform detection, selector identification,
validation, and YAML template logic.

### Step 4 — Collect results

Each subagent returns a structured report including a result line in this format:

```
RESULT | <url> | <name> | <event_count> | <domain> | <status> | <notes>
```

Where:
- `status` is one of `written`, `failed`, `skipped`, `js-rendered`, `blocked`,
  `downgraded`, or `drafted` (validated temporary YAML)
- `event_count` is a number, or `-` if not applicable
- `domain` is the configured `event_domain`, or `-` if not applicable

Each written source must also report:
- the chosen `suppress_review_warnings` list — `none` for a new source (leave it
  unset), or the existing source's configured list when editing one
- the chosen `max_pages`
- `cap: none | max_pages_reached | result_truncated_by_limit | manual (found N vs cap/limit M)`
  from the dry run. Only `bibliocommons_rss` emits the two warnings;
  `result_truncated_by_limit` fires whenever `Limit > 0` (including an explicit
  `--limit`) but not on a default dry run. For non-BiblioCommons paths, report the
  manual comparison; for sitemap, use the `sitemap_total` / `scraping` discovery log.

The worker also returns an **Issues** section reporting any scraper bugs, UX problems,
or documentation gaps encountered. Collect these for the summary.

### Step 5 — Print summary

After all batches complete, print:

```
## Selector Generation Results

| URL | Name | Events | Domain | Suppression | max_pages | Cap | Status | Notes |
|-----|------|--------|--------|-------------|-----------|-----|--------|-------|
| ... | ...  | ...    | ...    | ...         | ...       | ... | <status> | ... |
```

`Suppression` is `none (new source)` or the existing source's list; `Cap` is
`none` / `max_pages_reached` / `result_truncated_by_limit` from the dry run, or
`manual (found N vs cap/limit M)` for paths that truncate silently.

If any workers reported issues, print them in a consolidated section:

```
## Issues Reported

- [severity] category: description (from <source-name>)
```

Then, if any configs were written:
> Review the generated files in `configs/sources/` and follow the [scraper-only checks](../../docs/contributors/agent-guides/verification.md#scraper-only-verification), including the source feed identity test.
> ```
> scripts/agent-run.sh go test ./internal/scraper/...
> git add configs/sources/ && git commit -m "feat(scraper): add selectors for <names>"
> ```
> After the config lands, sync it to the running server:
> ```
> ./server scrape sync
> ```
> On staging/production, deploy first — the YAML is baked into the image and
> `deploy.sh` runs `scrape sync --json` automatically in the new container. Only run
> `scripts/remote.sh staging "scrape sync"` manually when you are sure the running
> image already contains the intended YAML. Register and verify new daily or weekly
> sources after sync using [Periodic Scheduling](../../docs/integration/scraper.md#periodic-scheduling).
