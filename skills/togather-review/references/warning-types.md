# Warning Types

Reference for each warning code the review queue can generate. Load this
file when an unfamiliar warning appears in queue output.

## Source-level suppression

A source can stop selected benign warnings from gating review by listing them in
`suppress_review_warnings` in its YAML config (then `server scrape sync`). The
warning is still generated and passed through ingest — it just does not push that
event into `pending_review` (it is stored on any review entry that is created for
another reason). Canonical allowlist:
[Per-source review-warning suppression](https://github.com/Togather-Foundation/server/blob/main/docs/integration/scraper.md#per-source-review-warning-suppression)
— `cross_week_series_companion`, `low_confidence`, `missing_description`,
`missing_image`, `multi_session_likely`; the doc wins if copies differ. Everything
else is never suppressible — including `exact_duplicate`, `potential_duplicate`,
`near_duplicate_of_new_event`, `outside_geo_boundary`, `place_possible_duplicate`,
`org_possible_duplicate`, `reversed_dates_*`, `zero_duration_occurrence`,
`too_far_future`, `ambiguous_year_far_future` and the inert `link_check_failed` —
because an agent key must not be able to switch off duplicate, boundary or
date-plausibility safety checks.

Prefer suppression over repeated batch approval when a confirmed-legitimate source
trips the same benign warning on nearly every event. Future ingest honors suppression.
Consolidation honors `cross_week_series_companion` suppression independently for each
event when every attributed source suppresses the code. Clear items already queued
for that source through the normal review actions.

## `too_far_future` and `ambiguous_year_far_future`

Ingest checks every explicit occurrence start, or the top-level start
for a standalone event. A warning may identify a later occurrence in a series.
Check that occurrence's date and year against the source. An all-day start uses
calendar days in the occurrence or node time zone. See [Warning Codes](https://github.com/Togather-Foundation/server/blob/main/docs/architecture/event-review-workflow.md#warning-codes)
for the configured horizons.

## `missing_description`

**Suppressible** (benign content heuristic).

Most common. Two cases:
- **Real event, scraper couldn't extract description** → approve. Check the URL
  in a browser; if the event is clearly real, publish it.
- **Junk event** → reject (caught by other patterns).

Before approving by warning or source, inspect every title in the batch
dry-run for a closure-only listing; see [Closure notices and
placeholders](#closure-notices-and-placeholders). Check description or URL
only when the title or URL clue is suspicious or that evidence is needed.

## `cross_week_series_companion`

**Suppressible** (benign shape heuristic). Suppressing it skips ingest companion
cross-linking for that source. During consolidation, fully suppressed review owners
receive no companion upsert or third-party rewrite.

Recurring event where each occurrence was scraped as a separate event.
Weekly seminars, regular meetups, recurring shows. Companion dates and times
are compared and reported in the occurrence timezone.

**The `companion_ulid` in the warning is the nearest neighbor, not the
surviving canonical primary.** The warning says "this event matches existing
event X on date Y" — but X may have already been retired.

When events are consolidated, the system refreshes eligible unsuppressed review
items whose `companion_ulid` pointed to a retired event, updating them with the
canonical's data. The canonical ULID propagates through the chain automatically.

If `merge <companion-ulid> <new-event-ulid> --transfer-occurrences` fails with
422 "Event has been deleted" (pre-fix orphaned companion row), that is unrelated
to weekly-series detection: skip that item and report it, or batch-approve it by
name if the event is otherwise fine. For a published weekly series from a
suppressed source, use `server review series` to find the cluster and
`server review consolidate ... --transfer-occurrences` to keep one occurrence
per distinct slot on the canonical event. Batch approval only applies to entries already in the queue.

Before approving a batch, inspect every title in its dry-run for closure-only
listings; see [Closure notices and placeholders](#closure-notices-and-placeholders).
Inspect description or URL only when a title or URL clue is suspicious or that
evidence is needed.

## `place_possible_duplicate`

**Never suppressible** (place safety).

Same venue with slightly different name strings. Usually safe to approve — the
venue resolver deduplicates later. Only reject if the place is clearly wrong
(wrong city, wrong type).

Decide whether the event itself is real before rejecting on place evidence.
For example, a hotel can be a valid venue for a real event even when the place
record is junk (such as a duplicate whose name is just its address): approve
the event when the hotel is correct and report the junk place record for
cleanup. Do not reject a real event just because its place needs cleanup.

## `potential_duplicate` / `near_duplicate_of_new_event`

**Never suppressible** (duplicate safety).

Event might be a duplicate of an existing event on the same venue-local date.
- Truly identical → `consolidate`
- Different dates of same series → `merge` into primary
- Different events, similar names → approve with `record_not_duplicates`

## `feed_schedule_changed`

**Never suppressible** (feed schedule changes require manual review).

The feed proposed a new venue or occurrence for an existing event. Compare
**Latest feed proposal** with the stored schedule and the organizer's listing.
The submission snapshot records what opened the review. For API review, read the
latest proposal from the warning's `details`. Make confirmed changes in the
event editor, then approve the review. Approval alone does not apply the feed
proposal. If the current schedule is correct, select **Decline Feed Change**
in the admin UI or make an authenticated `POST /api/v1/admin/review-queue/{id}/decline-feed-change`.
Send the exact `feed_schedule_changed` warning object from the review detail
as the JSON request body. Other warnings remain pending. Single and batch
rejection return a conflict while the feed proposal is pending.

During the cron review pass, use the brief's warning message to prioritize,
then verify the latest proposal against current stored occurrences and the
organizer listing. For one focused item, inspect only the needed fields, for
example:

```bash
source .env && ./server review check 123 --json | jq '{warnings: [.warnings[]? | select(.code == "feed_schedule_changed") | {code, message, details}], occurrences: [.occurrences[]? | {startTime, endTime, timezone, venueUlid}], normalized: {name: .normalized.name, location: .normalized.location, organizer: .normalized.organizer}}'
```

Do not print the `original` payload wholesale or bulk-load review JSON. If the
stored schedule is right, use the admin UI or make the authenticated
`POST /api/v1/admin/review-queue/{id}/decline-feed-change` with the exact
warning object from review detail; do not reject the item. Then handle other
warnings on that event separately. If the proposal is correct, update the event
in the editor and approve by a safe name or source batch after inspecting every
title in the dry-run. Cap these detail checks at the 30-call pass budget; defer
and report items still needing evidence. Do not batch-approve a
`feed_schedule_changed` item before resolving the proposal.

## `multi_session_likely`

**Suppressible** (benign shape heuristic).

Event spans multiple dates/sessions. Usually legitimate for festivals,
conferences, multi-day workshops. Check the URL; if real → approve.

## Closure notices and placeholders

Closure-only titles or descriptions do not describe gatherings. Reject notices
such as `Closed`, `CLOSED FOR NEW YEAR’S DAY`, `Closed for holidays`, and
`Temporarily closed`. The queue brief may flag title variants and `/closed-`
URL paths as clues, but `--name` filters event names rather than URLs. Inspect
every title in the reject batch dry-run as a backstop. Rejection deletes the
associated event, so inspect description or URL only when a title or URL clue
is suspicious or that evidence is needed. An actual event that says it is sold out,
cancelled, or closed for the day is still a real event; decide it on its event
merits rather than treating those words as a closure-only listing.

## `zero_duration_occurrence`

**Never suppressible** (date plausibility).

Start and end time are identical. Often a data entry error or the scraper
couldn't find an end time. If the event is otherwise real → approve.
