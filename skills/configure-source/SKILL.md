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
inventory before dispatching, including separate feeds on a shared domain. Use the same
[reference triggers](#load-references-when-a-source-needs-them) for drafts.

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
Keep the associated [regression case](#regression-coverage) with the draft
handoff so it can land with the config if the operator applies the draft.

## Regression coverage

The orchestrator owns corpus edits. For each new or repaired source that the HTTP
replay harness supports, add a
representative case or update the existing case under
`internal/scraper/testdata/regression/`. The harness loads the case's own
`source.yaml`, so apply the relevant candidate YAML settings to that copy.
Use sanitized responses or small synthetic fixtures. For repairs, capture the
failure scenario when it can be replayed and verify the repaired config produces
the intended events and warnings. Review changes to `expected.json` against
the intended behavior. Follow the
[offline corpus guide](../../docs/contributors/agent-guides/verification.md#offline-scraper-regression-corpus)
for fixture format and commands.

Run the full offline corpus for every source change, including draft configs
and sources the harness cannot replay:

```bash
scripts/agent-run.sh go test ./internal/scraper -run '^TestScraperRegressionCorpus$' -count=1
```

Use browser tests for Rod navigation and rendering. For ICS sources with
`insecure_skip_verify: true`, report the replay limitation and verify the
affected feed with a live dry run. Keep the live dry run and event quality
checks for every source. Report case paths, test results, and any gaps in the
draft or written-source handoff.

## RSS and Atom event feeds

Use `event_feed` with explicit event date paths and namespace URIs. Set
`job_timeout_seconds` for sources that need more time for a queued scrape and
ingest. Omit it to inherit the global deadline. Verify the
event dates and traversal through the end of the feed. The `bibliocommons`
profile provides the library-specific mappings and numbering. See the
[RSS and Atom guide](../../docs/integration/scraper.md#rss-and-atom-event-feeds-extraction_method-event_feed).

## Orchestration

### Step 1 — Build the URL list

Parse the input into a flat list of URLs. Skip blank lines and lines starting with `#`.

### Step 2 — Pre-flight checks

Derive the source name for each URL using these rules:
- Strip `www.`, `tpl.`, and similar common subdomains
- Strip TLD (`.com`, `.ca`, `.org`, `.net`)
- Convert to lowercase-hyphenated (e.g. `harbourfrontcentre.com` → `harbourfront-centre`)
- Keep it recognizable but concise (max ~4 words)

For each URL, look up likely configs by filename and feed URL. Start with
`rg --files configs/sources -g "*${source_name}*.yaml"` and
`rg -l -F -g '*.yaml' -- "$source_url" configs/sources`.
If the exact URL search misses, search for a stable host or path fragment.
Inspect the candidate URL fields and compare normalized feed URLs, including
paths, before applying the conflict policy. A name match alone does not
establish identity.

Flag any URLs where a config already exists. If more than one such URL exists, ask
the user once: "The following configs already exist: X, Y, Z. Overwrite all, skip all,
or decide per-URL?" Apply the answer to all subagents as their `conflict_policy`.

### Load references when a source needs them

Use the matching reference when preflight evidence points to a case below.
Pass the evidence and reference path to the worker if it owns the investigation.

| Evidence | Reference |
|---|---|
| A viable ICS feed repeatedly times out awaiting headers | [Slow ICS feeds](../../skills/configure-source/references/slow-ics.md) |
| An existing source has a new feed URL, redirects, or appears to have moved | [Feed URL changes](../../skills/configure-source/references/feed-url-changes.md) |
| A second publisher feed supplies missing fields for the same events | [Supplemental feeds](../../skills/configure-source/references/supplemental-feeds.md) |
| Detail pages or a linked program index supply missing event fields, venues, or performance dates | [Event detail pages](../../skills/configure-source/references/detail-pages.md) |
| Tier 0 events lack registration offers, or access details are withheld until registration | [Registration and withheld access](../../skills/configure-source/references/registration.md) |
| A sitemap is supplied or the listing is known to be unsuitable for extraction | [Sitemap hints](../../skills/configure-source/references/sitemaps.md) |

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
- **Regression coverage** — ask for the proposed config, sanitized response samples, request details, and expected behavior using the [regression workflow](#regression-coverage)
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

After all worker edits, run the full offline corpus on the combined changes
before marking configs ready. Include the result and any coverage gaps in the
summary.

Each written source must also report:
- the chosen `suppress_review_warnings` list — `none` for a new source (leave it
  unset), or the existing source's configured list when editing one
- the chosen `max_pages`
- `cap: none | max_pages_reached | result_truncated_by_limit | manual (found N vs cap/limit M)`
  from the dry run. `event_feed` and `bibliocommons_rss` emit these warnings;
  `result_truncated_by_limit` fires whenever `Limit > 0` (including an explicit
  `--limit`) but not on a default dry run. For other methods, report the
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
> ```
> Commit the affected YAML and regression case files together before requesting
> review. Follow the [delivery guide](../../docs/contributors/agent-guides/delivery.md)
> for commit and review requirements.
> After the config lands, sync it to the running server:
> ```
> ./server scrape sync
> ```
> On staging/production, deploy first — the YAML is baked into the image and
> `deploy.sh` runs `scrape sync --json` automatically in the new container. Only run
> `scripts/remote.sh staging "scrape sync"` manually when you are sure the running
> image already contains the intended YAML. Register and verify new daily or weekly
> sources after sync using [Periodic Scheduling](../../docs/integration/scraper.md#periodic-scheduling).
