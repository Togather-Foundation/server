# CLI reference

Run from the checkout with `TOGATHER_ADMIN_API_KEY` and `TOGATHER_BASE_URL`
exported for the node.

| Task | Command |
|------|---------|
| Overview | `./server review stats` |
| List pending items | `./server review queue` |
| Summarize the queue | `./server review queue --group-by warning` (also accepts `name` or `source`) |
| Inspect one queue entry | `./server review check <review-id> --json` |
| Approve by source | `./server review batch --source <uuid> --action approve` |
| Approve by name | `./server review batch --name "<substring>" --action approve` |
| Approve by warning | `./server review batch --warning missing_description --action approve` |
| Reject by name substring | `./server review batch --name "Closed for holidays" --action reject --reason "closure-only listing"` |
| Reject one inspected review item | `./server review reject <review-id> --reason "closure-only listing"` |
| Preview a batch | Append `--dry-run` to the batch command |
| Find weekly series across the node | `./server review series --days 90 --limit 20` |
| Page series candidates | `./server review series --limit 20 --offset 20` |
| Investigate one source | `./server review series --source <source-uuid> --days 90` |
| List provenance sources and UUIDs | `./server review sources --days 90 --limit 50` |
| Page sources including empty ones | `./server review sources --offset 50 --limit 50 --include-empty --json` |
| Include recent past occurrences | `./server review series --days 90 --lookback-days 30` |
| Find series across season breaks | `./server review series --gap-days 35 --min-events 2` |
| Merge a single duplicate into a primary | `./server review merge <primary-ulid> <duplicate-ulid> --transfer-occurrences` |
| Consolidate a series | `./server review consolidate <canonical-ulid> <member-ulids...> --transfer-occurrences` |
| Fix a start date | `./server review fix <review-id> --start-date 2026-06-15T19:00:00-04:00` |

`merge` accepts exactly two event ULIDs. Use `consolidate` for series. It
accepts the canonical event ULID followed by one or more retiring member
ULIDs. Both commands retire the duplicate events and use the same
consolidation API. Always pass `--transfer-occurrences` to copy occurrences
before the retired rows are deleted. Both commands accept `--dry-run`.

`--gap-days` accepts 7–35 (default 7) and caps the number of days between
linked weekly occurrences. Clusters joined across a longer gap have
`gap_bridged: true` in JSON. Inspect each flagged candidate before deciding
whether to consolidate.

## Closure notices

See [the closure review steps](../SKILL.md#step-3-batch-approve-remaining-patterns-by-name)
for the batch rejection workflow. Both `review batch --action reject --reason
"<reason>"` and single-item rejection delete the associated event. Before rejecting a
closure notice or placeholder, inspect its title in the dry-run. For a
name-based reject, the name filter is a substring of the event name, not a URL:
run the batch with `--dry-run`, inspect every ID and title, and use
`review check <review-id> --json` with a narrow `jq` selection (or use the
admin UI) when the description or source URL is needed to decide. Repeat the
batch live only if every match is a closure-only listing. A single-item reject
also deletes the event; inspect only needed fields with `review check
<review-id> --json` before using `review reject <review-id>`. See the focused
JSON example in [the review guide](../SKILL.md#step-3-batch-approve-remaining-patterns-by-name).
Do not use a reject batch for
`feed_schedule_changed`; use the decline-feed-change endpoint described in
[`warning-types.md`](warning-types.md) when the stored schedule is correct.

## JSON shapes

Use the brief helper to consume the CLI output during scheduled passes. The
fields below describe the data for scripting.

- `review queue --json` emits the filtered items as a top-level array or
  `null` when empty. Items
  include numeric `id`, event ULID `eventId`, `status`, `warnings` with
  `code` and `message`, and when available `eventName`, `eventStartTime`,
  `sourceId`, `occurrenceCount`, and `duplicateOfEventUlid`. Match details,
  when present, are nested under `warnings[].details.matches`.
- `review check <review-id> --json` emits the review ID, event ID, status,
  warnings, `original`, `normalized`, `changes`, and optional `occurrences`
  and `relatedEvents`. Read the title and event URL from `normalized.name` and
  `normalized.url` or their `original` counterparts. The source URL is under
  `normalized.source.url` or `original.source.url`. Related events include `ulid`, `name`, `venueName`,
  `occurrences`, and optional `similarity`.
- `review series --json` emits an object with `items`, `total_clusters`, and
  `truncated`. Each cluster provides `suggested_canonical_ulid`, `name`,
  `venue`, `members`, `distinct_descriptions`, `content_varies`,
  `descriptions_truncated`, and `gap_bridged`. Members include `ulid`,
  `name`, `start_date`, and `occurrence_count`. Page with `--offset` until
  you have accumulated `total_clusters` items.

## Review briefs

Use `python3 skills/togather-review/scripts/review_brief.py [--repo PATH] [--state PATH]`
followed by a command from the table. Without `--repo`, the helper uses the
current Git checkout. State defaults to `TOGATHER_REVIEW_STATE` when set.
Otherwise the helper uses a checkout-specific directory under
`${XDG_STATE_HOME:-$HOME/.local/state}/togather-review`. Run `series` and
`apply` with the same state path so `apply` reads the matching plan and
series snapshot. For example, run
`python3 skills/togather-review/scripts/review_brief.py --state "$state_dir" apply --dry-run`.

| Command | Result |
|---------|--------|
| `queue` | Pending counts, batch commands, and evidence for duplicate judgments |
| `series [--days 90] [--min-events 3]` | Mechanical plan and clusters requiring judgment |
| `series --counts-only` | Summary counts |
| `series --cluster N` | Full description and member evidence for a cluster |
| `apply [--budget 60] [--dry-run]` | Execute or preview selected consolidations in rank order |
| `apply --only R`, `apply --skip R` | Select or exclude mechanical actions by rank |
| `apply --cluster N,M` | Consolidate clusters selected after review. Use separately from rank filters. |

The budget counts events selected for retirement, including attempted actions
that fail. Each live apply requires a plan generated against the same node.

Every consolidation generated by the helper passes `--transfer-occurrences`.
