# Feed URL changes

Compare the old and proposed URLs using the scraper's
[feed identity rules](../../../docs/integration/scraper.md#per-feed-provenance-and-source-identity).
A trailing slash alone is identity-equivalent. For that kind of change, verify
that the new URL serves the expected events and use the usual config workflow.

When the normalized feed URL changes, collect the old and new URLs, redirect
destination, evidence of publisher and calendar continuity, and sample
scraper-emitted `source.eventId` values. Compare the IDs against existing
attributions for the same events when available. Verify active event links separately from the calendar URL. A link
that redirects to the same event still works. Report confirmed broken links
with verified replacements, and list ambiguous links separately.

A confirmed same-feed move should retain the source UUID and existing event
IDs. An independent calendar gets its own source UUID. The
[feed move spec](../../../specs/003-scraper/source-feed-moves.md) defines the
defaults for splits, merges, and URL reuse, and the requirements for a
previewable move.

Once the feed URL migration is installed and all sync, ingest, and rollback
binaries support aliases, use the read-only operator preview:

```sh
server source move --source-id "$source_id" --from "$old_url" --to "$new_url"
```

Pass `--upstream-id` for each verified destination ID you want compared with
historical observations. The command compares supplied IDs against stored
observations and lists unassessed active links. Verify destination content and
link health separately with the approved scraper checks. Check the preview for
destination ownership, identity conflicts, and unresolved links. After an authorized operator confirms the
publisher and ID namespace, rerun with `--confirm`, update the fetch URL in
the source config, and sync. Verify that the old and new URLs resolve to the
same source and that a previously ingested event keeps its Togather ID. The
old fetch URL remains usable as an alias for a config rollback.

Repairs are opt-in. Leave working links in place. For confirmed broken active
links, pass `--repairs FILE` to preview and apply the same JSON array. Each
entry needs `eventUlid`, `sourceEventId`, `oldUrl`, `newUrl`, `oldStatus`
(404 or 410), and `replacementVerified: true` after a same-event check. Use
distinct HTTP(S) URLs without credentials, query parameters, or fragments.
Resolve stale or otherwise blocked repairs before apply, or omit those entries
from the manifest and preview again.
If the environment has older binaries, keep the normalized URL change in a
draft until the mapping-aware rollout is complete.

Keep migration 74 installed after applying a move. If an attempted downgrade
is refused and reports dirty version 73, follow the
[migration 74 recovery procedure](../../../docs/deploy/migrations.md#recover-after-migration-74-refuses-a-downgrade).
