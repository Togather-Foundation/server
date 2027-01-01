---
name: togather-review
description: Guidebook for triaging the Togather SEL event review queue — warning types, batch strategies, source patterns, and CLI reference. Use when operating a Togather server and items are piling up in the review queue.
license: MIT
compatibility: Requires a Togather server binary built from source (make build). Requires admin API access (admin-role API key for token exchange).
metadata:
  author: togather-foundation
  version: "3.2"
  hermes:
    tags: [togather, review, data-quality, scraping, operations]
    category: devops
---
# Togather Review Queue Guidebook

**THE RULE: Data janitor work, NOT curation.** The review queue fixes bad data
and bad scrapes. Taste, interest, and personal preference happen downstream.
Your ONLY job: is this event data correct and does it describe an actual gathering?

**Approve when:** A real gathering is happening (concert, class, meetup,
seminar, storytime, workshop). Data may be imperfect.

**Reject when:** Wrong geography (not the city your instance serves), not an
event (closure notice, job posting, catalog entry), garbage data (destroyed
name, wrong language).

## Cron pass (daily) — brief first, decide on the short list

Start with the briefs and decide on the short list. Run from the checkout with
`TOGATHER_ADMIN_API_KEY` and `TOGATHER_BASE_URL` already exported for the node.
The helper saves its plan in local state. To select a different directory,
pass `--state PATH` before the subcommand or set `TOGATHER_REVIEW_STATE`.
Use the same state directory throughout the pass.

1. Run `python3 skills/togather-review/scripts/review_brief.py queue` once.
   Inspect every event title in each batch dry-run before acting on warnings,
   unknown sources, or whole-source approvals. The queue brief also flags
   closure-title variants and `/closed-` URL paths as clues. Treat a URL clue
   as a prompt to inspect, not a decision: `--name` matches event names only,
   and title scope in the dry-run is the backstop before any rejection. Reject
   closure-only listings such as `Closed`, `CLOSED FOR NEW YEAR’S DAY`, `Closed for
   holidays`, and `Temporarily closed`. These are
   not gatherings; rejection deletes the associated event. A real event that
   mentions being sold out, cancelled, or closed for the day remains a real
   event and should be decided on its event merits. For `place_possible_duplicate`,
   compare venue names, addresses, and similarity scores. A duplicate-place
   warning can still belong to a real event: for example, approve a hotel event
   when the hotel is the correct venue, and report the junk place record's
   ULID and name for cleanup. Reject only when the event or venue evidence is
   clearly wrong. The brief shows title and duplicate evidence; inspect the
   description or source URL only when a title or URL clue looks suspicious or
   the decision needs that evidence. For a focused single-item check, use
   `review check <id> --json` piped to `jq` for only the needed fields, or use
   the admin UI. Never load the original payload JSON for the whole queue.
   If a closure blocks a broad batch, reject the confirmed closure item(s)
   first, then regenerate the brief and dry-run the resulting approval batch.
   You can also choose a narrower, safe name selector. Dry-run every batch to
   check its scope, then run the same command live.

   The queue brief's `feed_schedule_changed` message is a triage clue; use it
   to prioritize, then verify the latest proposal against the current stored
   occurrences and organizer listing before acting. Use focused `review check
   <id> --json` output for that single item. If the proposal is correct, update
   the event in the editor, then dry-run and approve by name. If the stored
   schedule is correct, use **Decline Feed Change** in the admin UI or send
   the current warning object to
   `POST /api/v1/admin/review-queue/{id}/decline-feed-change`. Review other
   warnings separately. Cap detail checks at the pass's 30-call budget; defer
   and report remaining items that still need more evidence. See [Feed schedule
   changes](references/warning-types.md#feed_schedule_changed).
2. Run `python3 skills/togather-review/scripts/review_brief.py series` once.
   Inspect the clusters listed under NEEDS A DECISION and decide whether each cluster is one series or
   should be kept separate. Use `series --cluster N` for full descriptions and
   members when needed. If the scan times out, rerun with a smaller `--days`
   window or try again later. Record the reason for keeping a cluster separate.
3. Preview the mechanical plan with
   `python3 skills/togather-review/scripts/review_brief.py apply --dry-run`.
   Run `apply` to execute the selected actions within the default budget of
   60 events to retire. Actions that do not fit are skipped so smaller later
   actions can still use the remaining budget. Filter mechanical actions with
   `--only` or `--skip`.
   Use a separate `apply --cluster N,M` for clusters you decided to consolidate
   and pass `--budget` with the number of retirements left from the pass budget;
   each invocation has its own budget. The helper records each action in the
   plan state before sending it. Both live and dry-run apply skip checkpointed
   actions. A missing admin key or a CLI launch failure leaves the action
   available for retry. A nonzero exit or timeout after launch has an uncertain
   outcome because the server may have committed before the CLI failed.
   Verify those events on the node,
   then run `series` again to create a fresh plan before retrying.
4. Verify with the queue brief and `series --counts-only`. Report decisions,
   failures, and work left for the next pass.

Use at most 30 tool calls. Do not explore during the cron pass: skip command
help, repo docs and Go source, and scratch scripts. Inspect titles in each
batch dry-run. Use `review check <id> --json` with narrow `jq` output (or the
admin UI) only for suspicious or unclear items; do not expose the `original`
payload wholesale. Defer items whose evidence checks would exceed the remaining
budget and report them with their IDs.

## Workflow

The steps below are the routine path, not a checklist. You have the same
information an operator would; when the evidence disagrees with the guidance,
decide with your judgement and say what you saw. What matters is that every item
ends in a defensible decision — not that the commands ran in a fixed order.
Queue items are still handled in batches; see Hard Constraints.

Every terminal command must be prefixed with `source .env &&`:

### Step 1: Survey

```bash
source .env && ./server review stats --key "$TOGATHER_ADMIN_API_KEY" --server "$TOGATHER_BASE_URL"
source .env && ./server review queue --group-by source --key "$TOGATHER_ADMIN_API_KEY" --server "$TOGATHER_BASE_URL"
```

### Step 2: Batch approve by source (primary strategy)

For every source that produces real events, batch-approve the entire source
in one command only after inspecting every title in its dry-run for
closure-only listings, then individually assessing any judgment warnings in
that source. Check description or URL only when the title or URL clue is
suspicious or the decision needs it.
For example, do not let an unresolved `place_possible_duplicate` item ride in
a blanket approval; decide whether the event itself is valid first. Check the
batch scope with `--dry-run`, inspect its matches, then repeat without
`--dry-run` to apply it.
The `--source` filter works standalone (no `--name` required):

```bash
source .env && ./server review batch --source "<source-uuid>" --action approve \
  --notes "Real events, clean data" --key "$TOGATHER_ADMIN_API_KEY" \
  --server "$TOGATHER_BASE_URL" --limit 200
```

Combine `--source` + `--warning` for narrower targeting on mixed sources:

```bash
source .env && ./server review batch --source "<uuid>" --warning "missing_description" \
  --action approve --key "$TOGATHER_ADMIN_API_KEY" --server "$TOGATHER_BASE_URL"
```

**Recurring-flood exception.** If a source legitimately generates the same benign
warning on nearly every event (e.g. a public-library calendar where
`cross_week_series_companion` fires on each recurring programme), repeated batch
approval is the wrong fix. Configure per-source `suppress_review_warnings` in the
source YAML, run `server scrape sync`, and let future runs publish without a review
row. Consolidation respects cross-week suppression for each surviving event when
all its attributed sources suppress that code, leaving existing review decisions
intact. To clear items already queued for that source, use the normal review action
(`server review batch --source <source-uuid> --action approve`). Only the benign allowlist
can be suppressed (never duplicate, boundary or date-plausibility codes); warnings
are still generated, stored only if a review entry is created for another reason,
and a suppressed code that was present is audit-INFO-logged. See
[Per-source review-warning suppression](https://github.com/Togather-Foundation/server/blob/main/docs/integration/scraper.md#per-source-review-warning-suppression).

### Step 3: Batch approve remaining patterns by name

For any pending items not caught by Step 2, inspect titles in each dry-run
first, then assess judgment warnings in the matching group. Reject closure-only
listings by event-name substring: preview with `--dry-run`, inspect every
matched item, and repeat the same batch live only when all matches are closure
notices or placeholders. The `--name` filter is a substring match on event
names (not source URLs), so use a distinctive title fragment and inspect every
dry-run title to avoid catching real events. The queue brief's title-variant
and `/closed-` URL clues are leads; the dry-run title scope is still required.
When a description or URL is needed to settle a suspicious match, use focused
single-item JSON, for example:

```bash
source .env && ./server review check 123 --json | jq '
  def public_url:
    if type == "string" then
      split("#")[0] | split("?")[0] | sub("^(?<scheme>[^/:]+://|//)[^/]*@"; .scheme)
    else null end;
  {
    name: (.normalized.name // .original.name),
    eventUrl: ((.normalized.url // .original.url) | public_url),
    sourceUrl: ((.normalized.source.url // .original.source.url) | public_url),
    description: (.normalized.description // .original.description)
  }'
```

This selects only the fields needed for that item; do not read the `original`
payload as a whole or bulk-load review JSON. For example, if the exact name is
`Closed for holidays`:

```bash
source .env && ./server review batch --name "Closed for holidays" --action reject \
  --reason "Source page is a closure placeholder, not a gathering" --dry-run \
  --key "$TOGATHER_ADMIN_API_KEY" --server "$TOGATHER_BASE_URL"
source .env && ./server review batch --name "Closed for holidays" --action reject \
  --reason "Source page is a closure placeholder, not a gathering" \
  --key "$TOGATHER_ADMIN_API_KEY" --server "$TOGATHER_BASE_URL"
```

Rejection deletes each associated event. For an item without a safe name batch,
use the queue brief's exact review ID: inspect only the needed fields with
`./server review check <review-id> --json | jq ...` (or the admin UI), then
reject it with `./server review reject <review-id> --reason "<evidence-based
reason>"`. This also deletes the associated event.

For the remaining pending items, assess judgment warnings in the matching
group. Then batch-approve recurring series by name substring. Try the most prominent words first
(splitting on spaces). Handle unicode apostrophes with U+2019 character:

```bash
source .env && ./server review batch --name "substring" --action approve \
  --notes "Real recurring event" --key "$TOGATHER_ADMIN_API_KEY" \
  --server "$TOGATHER_BASE_URL"
```

### Step 4: Consolidate weekly series (including suppressed sources)

**A weekly programme scraped as N separate events is usually ONE event with N
occurrences.** The public API renders the occurrences as `subEvent`s. Whether a
cluster should become one event is a judgement call, and you have the evidence
to make it. Sources that set `suppress_review_warnings: [cross_week_series_companion]`
publish these events directly, so they never enter the queue and Steps 2–3 will
not see them. Run the unscoped series scan to include all published candidates:

```bash
source .env && ./server review series --days 90 --limit 20 \
  --key "$TOGATHER_ADMIN_API_KEY" --server "$TOGATHER_BASE_URL"
```

Use `--source` when investigating a single feed. Obtain its UUID with
`review sources` and distinguish similarly named rows by UUID and feed URL.

A scoped scan only returns members attributed to the requested source. An event
attributed to two sources appears in both scopes, so a scoped consolidation can
retire an event that also carries another source's provenance. Verify the member
list and consolidate only members shown by the scoped scan.

Page with `--offset`. When there are more clusters than fit in one page the header
prints `showing X-Y of N; next: --offset <N>`, for example:

```text
526 series candidate(s) (showing 201-220 of 526; next: --offset 220)
```

The detector covers **all published events** (unless `--source` scopes the run),
not only suppressed sources: it will also return series that Steps 2–3 just
approved. A series that appeared in the queue may already be partly consolidated,
so always inspect the member list before acting. `--json` emits the same cluster
data for scripting.

#### Gather the evidence

The detector only proposes clusters that meet these mechanical preconditions: one
primary venue, the same weekday, a 7-day step by default between linked members whose local
start times are within 30 minutes, and similar member names. Clusters are built
from pairwise links, so a long chain can drift more than 30 minutes end to end.
The header prints the suggested canonical member's earliest qualifying time.

For a holiday or season break, opt in with `--gap-days 35` (default 7, maximum
35). Longer links use weekly steps between 14 and 35 days, capped by the flag.
They require matching trimmed full descriptions and consecutive season blocks
with no intervening eligible occurrence at the same venue and synthetic flag
on that weekday within 30 minutes of either endpoint. The CLI marks these
clusters and JSON includes `gap_bridged: true`. Inspect the gap and decide each
cluster as usual. Use `--min-events 2` to find two already-consolidated season
blocks.

Each member needs at least one qualifying occurrence at the cluster's primary
venue. An occurrence with no venue override uses the primary venue. Occurrences
at other branches are excluded from the printed evidence and cluster occurrence
counts. `--transfer-occurrences` considers every occurrence on each retired
member, including those other branches, and keeps one occurrence per distinct
slot. If a member's schedule may cross branches, check its full `subEvent` list
before consolidating. Each entry represents one occurrence. If its `location`
is empty, check the event's top-level `location` for the primary venue.

```bash
source .env && curl -fsS "$TOGATHER_BASE_URL/api/v1/events/<event-ulid>" \
  | jq '.subEvent[] | {startDate, location}'
```

Use the evidence to decide whether the members are the same weekly programme
for the same audience.

For each cluster, **read every member name, date, and the description evidence**:

```text
1) Family Storytime — Main Branch — Wed 18:00 — 3 events — 2026-11-11..2026-11-25
   names differ: inspect carefully
   descriptions differ (2 distinct, 2/3 members described): decide, do not skip
     - Looking for something to do after school? Join us for stories, songs...
     - Family storytime with crafts and a snack. This event is full.
   undescribed: 1 of 3 members have no description; fetch their events before deciding
   [descriptions shortened to 200 chars for display; full text on the event]
   canonical: 01ABC...
   members:
     * 01ABC...  2026-11-11  Family Storytime
       01ABD...  2026-11-18  Family Storytime
       01ABE...  2026-11-25  Family Storytime (Toddler)
```

The evidence usually settles it. Typical cases:

- **One series** — same title, same audience, descriptions that differ only in
  logistics or wording: capacity notices (`N spots remaining`, `this event is
  full`), room or location suffixes, registration phrasing, restated dates,
  punctuation, casing, trimming. A recurring club, class, or storytime whose
  week-to-week variation is incidental belongs here.
- **Separate programmes** — titles that name different things (`Part 1`/`Part 2`,
  `Session 1`/`Session 3`, `I`/`II`/`III`, Beginners/Advanced); a different
  audience or participation mode (baby vs toddler vs teen, drop-in vs
  registered); or a description on each date that carries that date's content —
  a named film, guest, activity, or topic. Occurrences cannot carry per-date
  text, so merging those erases the detail a reader would use to choose a week.
- **Neither is automatic.** `descriptions differ (N distinct, ...)` is a reason to
  look, never a reason to skip: most of the time the difference is a capacity
  line. If the printed evidence is thin, truncated, or unclear, fetch each member
  event (`GET /api/v1/events/{ulid}` returns the full `description`, `url`,
  venue, and organizer) and open the source page when the payload still leaves
  you guessing.

Then preview and apply the merge:

```bash
source .env && ./server review consolidate <canonical> <member-ulids...> \
  --transfer-occurrences --dry-run --key "$TOGATHER_ADMIN_API_KEY" --server "$TOGATHER_BASE_URL"
source .env && ./server review consolidate <canonical> <member-ulids...> \
  --transfer-occurrences --key "$TOGATHER_ADMIN_API_KEY" --server "$TOGATHER_BASE_URL"
```

Occurrence transfer keeps existing matching slots and copies any additional
slots. A 409 overlap rolls back consolidation. Compare the times and locations
before retrying, and verify that the canonical already contains every intended
slot if you plan to retire the members without transferring occurrences.

Every cluster ends in a decision: **consolidated**, or **kept separate with a
one-line reason**. Both are resolutions. Escalate only when the details genuinely
cannot separate two programmes, and name the missing detail — that is a
data-quality report, not a third kind of resolution.

**Work budget:** at most 20 consolidations per pass. That bounds the work, not
the decisions: carry the remainder to the next batch and report it as
outstanding.

This step is the deliberate exception to the batch rule in Hard Constraints:
consolidation is per-cluster and must be chosen cluster by cluster. Queue items
themselves still follow the batch rules in Steps 2–3.

### Step 5: Verify and report

```bash
source .env && ./server review stats --key "$TOGATHER_ADMIN_API_KEY" --server "$TOGATHER_BASE_URL"
source .env && ./server review queue --group-by source --key "$TOGATHER_ADMIN_API_KEY" --server "$TOGATHER_BASE_URL"
```

Report the final stats. If items remain, report them with their decision state
(undecided, kept separate with its reason, or blocked by missing evidence) and
their source. A non-zero queue is not by itself a reason to hand work to a human.

## Hard Constraints

- **Check titles before approving warnings, unknown sources, or whole sources.**
  Inspect description or URL only when a title or URL clue is suspicious or
  that evidence is needed. Closure-only listings are not events and must be
  rejected.
- **Reject only verified bad items.** For closure notices, use a name batch
  only after a dry run and inspection of every match, or check an exact review
  ID before rejecting it. Rejection deletes the associated event. Preserve
  evidence-based batch rejection for other verified bad groups.
- **Never run individual approve commands.** Do not use `./server review approve
  <id>`. Approvals must use `batch` with `--source` or `--name`.
- **Never load raw JSON for the whole queue.** Use compact briefs; the only
  JSON exception is one focused `review check <id> --json` piped through a
  narrow `jq` field selection, as above.
- **Always pass `--transfer-occurrences` to `merge` and `consolidate`.** Retiring
  an event deletes its occurrence rows. The flag copies them to the canonical event.
- **NEVER use `read_file` on `.env` files.** It is blocked by the security
  scanner. Use `source .env &&` as a prefix to your terminal commands instead.
- **Batch approve unknown sources too.** When in doubt about a source, batch-approve
  it only after inspecting every title in the batch dry-run for closure-only
  listings; check descriptions or URLs only when a clue is suspicious or that
  evidence is needed. Individually assess any judgment warnings in the group.
  Wrong-geography
  events will be caught by the scraper config, not the review queue.
- **Missing description is NOT a reason to reject.** Real events with no
  description are better than no events at all.
- **409 "already approved" errors are harmless.** Overlapping batches may hit
  the same item twice. Continue processing.

## Guard allowlist

If the commands in this skill work in a plain shell but are blocked when you run
them from an agent gateway, a cron wrapper, or another sandboxed runner, the
runner's referenced-file guard is the likely cause. Some gateways inspect the
files a command references and fail closed when a referenced file is large. The
built `./server` binary is tens of megabytes, so every command here can trip that
guard.

To fix it, allowlist the repository or server path (or the built binary path) in
the gateway's referenced-file guard, or invoke the binary by an absolute path
that is already allowlisted. For example, an operator-managed guard entry for the
repository directory is enough for the `./server` form used throughout this
skill. If the gateway cannot be configured that way, run the workflow from a
plain shell instead — the review-pass logic is identical.

## Reference Files

Every path below is relative to **this skill's directory**, not to your working
directory or filesystem root. Load a file with whatever skill-file reader your
agent provides, rather than by resolving an absolute filesystem path.

Load on demand only when encountering an unfamiliar situation:

| File | When to load |
|------|-------------|
| `references/warning-types.md` | Unfamiliar warning code appears in queue output |
| `references/cli-reference.md` | Need the full CLI command table |
| `references/troubleshooting.md` | Batch commands fail, unicode issues, stale companions |
| `references/source-profiles.md` | Pattern-matching examples for recurring series |
| `references/high-volume-batch-strategies.md` | Queue is large and batch filtering needs a strategy (bulk approvals, mixed sources, caps) |

`scripts/review-pass.sh` is not a reference doc. It runs the standard pass:
survey (stats and source breakdown), then — with `--source <uuid>` — batch-approves
that one source (`--limit 200`, add `--dry-run` to preview) and reprints final
stats; without `--source` it reprints the remaining source breakdown and expects
you to batch per group. Its path is relative to the skill directory.

## Verification

After a review pass:
1. `./server review stats` — queue size should be 0 or near-zero
2. No items older than a week remain (on production)
3. Report any remaining items with names, sources, and their decision state
