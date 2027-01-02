<!-- AGENT:NAV
purpose:~event;source;url;feed;keep;existing;new;uuid
lines:119
nav[7]{s,n,name,about}:
14,106,#Source feed moves,~event;source;url;feed;keep
18,12,##Context,~feed;source;event;exact;identity
30,18,##Defaults,~feed;event;keep;links;uuid
48,28,##Identity and storage,~source;url;canonical;event;feed
76,24,##Operator workflow and rollout,~conflicts;move;source;url;alias
100,9,##Security,~url;ownership;scraper;applied;authorize
109,11,##Acceptance scenarios,~event;source;link;move;url
-->

# Source feed moves

Status: Implementation specification

## Context

Before feed moves, [config sync](../../internal/storage/postgres/source_registry_sync.go)
registered normalized feed URLs, and
[event ingest](../../internal/domain/events/feed_identity.go) used the normalized
feed URL and upstream event ID for exact matching within the same synthetic
classification.
[Existing provenance rules](../../docs/integration/scraper.md#per-feed-provenance-and-source-identity)
explain URL normalization and historical source-row fragmentation. A path change
could create a second source and bypass exact matching even when the publisher
still supplied the same upstream IDs.

## Defaults

| Change | Source identity | Event links |
| --- | --- | --- |
| Same feed moves and old event links still work | Keep the source UUID. Make the destination canonical and retain the old feed URL as an alias. | Keep existing working links, including redirects to the same event. Newly discovered events use their current publisher URLs. |
| Same feed moves and some active event links are confirmed broken | Keep the source UUID and the feed alias. | Offer an explicit repair step for verified replacement links. Update each existing event in place and retain the old URL in provenance. |
| Old feed disappears but event detail pages still work | Keep the source UUID and the feed alias. | Keep working detail links. Check events that previously linked to the feed itself for a verified replacement. |
| Publisher adds an independent calendar | Allocate a new source UUID. | Keep attribution for both feeds. An upstream ID can occur in both namespaces. |
| Feed splits | Keep the original UUID for an unambiguous successor with the same ID namespace. Otherwise retire it and allocate new UUIDs. | Preserve event IDs through explicit, verified mappings. |
| Distinct feeds merge | Allocate a new UUID unless one feed clearly absorbs the other and keeps its upstream ID namespace. Record successor relationships and retain historical attribution. | Review cross-feed event matches separately. |
| Publisher repurposes an already registered URL | Close the prior mapping for future resolution and allocate a new UUID for the replacement feed. | Keep historical attribution attached to the original source. |

For link repair, a timeout, access restriction, or transient error calls for a
retry or review. A redirect to a generic page does not verify an event replacement.
An event missing from a rolling calendar is insufficient evidence of cancellation
or a link move. Leave ended events' links as recorded by default. Treat changed
upstream IDs as explicit mapping decisions, even when the publisher is the same.

## Identity and storage

- Use the existing canonical source UUID as the durable feed identity. Store
  canonical URLs and aliases in a shared PostgreSQL mapping (proposed
  `source_feed_urls`). Require one active owner per normalized URL and one
  canonical URL per movable source. Keep retired mappings for history. Use the
  mapping from config sync and ingest, including registration of new feeds.
  Keep `sources.feed_url` and `sources.base_url` synchronized with the canonical
  URL in the same transaction for readers that display those fields.
- Use `(source_id, source_event_id, synthetic)` for exact matching when a canonical source
  and upstream ID are known. Backfill the identity index from existing
  normalized feed URLs and attribution rows. Derive the canonical source from
  the feed mapping, since the UUID on a historical attribution can be fragmented.
  Multiple observations of the same event are compatible. Preserve existing
  live-event preference and retired-event matching so a feed move cannot revive
  a tombstone. Flag different Togather event records claiming the same key for
  review. Block moves for affected feeds until resolved and preserve their
  existing matching behavior during migration.
- Keep the original attribution source URL, retrieval context, payload, trust,
  and license. Store the URL actually reported by new observations. Keep these
  provenance fields separate from exact matching and avoid creating redundant
  attribution rows on repeated ingestion through the same URL. A verified
  public link repair keeps the event ULID and public Togather URL stable.
- Include mappings and the identity index in normal database backup and restore.
  Update source audit, reconciliation, and pruning to recognize active aliases
  and protect retained identity records. A URL reassignment must retain history
  even when its active lookup now resolves to another source.

## Operator workflow and rollout

1. Ship the shared resolver and backfill before changing production or staging
   feed URLs. Verify existing matches and report unresolved conflicts. Ensure all
   sync and ingest writers, including manual and rollback binaries, understand the
   new mapping before enabling moves. After applying a move, keep the migration
   installed during config or binary rollback so the aliases and move history
   remain available.
2. Add a `source move` operation with a read-only preview by default. Identify
   the intended source and origin and destination URLs. Report the source UUID,
   canonical URL change, destination ownership, exact identity conflicts, and
   available evidence of upstream ID continuity. Show proposed link repairs and
   unresolved links separately. Revalidate the current link before writing and
   route conflicts with curator edits for explicit review. Keep link repair opt-in.
3. Revalidate the preview assumptions on apply. Atomically switch the canonical
   URL and retain the old alias. Reject a claimed destination, stale input, or
   unresolved identity conflicts without partial writes. Serialize concurrent
   ownership changes and make reapplying the same completed move a no-op.
4. Sync the config with the new fetch URL. Both URLs resolve to the same source
   and exact matching scope. A config rollback on a mapping-aware binary may fetch the alias and must
   preserve the canonical mapping. Retain the alias if fetching is reverted.
5. Keep automated split, merge, and URL reassignment operations outside the first
   implementation. The defaults above describe how operators should decide those cases.

## Security

Only authorized operators can change URL ownership. Redirects, page contents,
and scraper input can supply evidence, but cannot authorize a move. Verify
publisher continuity and use the existing scraper URL and redirect restrictions
for network checks. Treat URL validation failures and conflicting ownership as
errors. Record applied changes and operator decisions without exposing secrets
in URL parameters or retrieved payloads.

## Acceptance scenarios

| Given | When | Then |
| --- | --- | --- |
| A known 1RG event was ingested under `https://luma.com/1rg-calendar`, which redirects to `https://luma.com/1rg` | Apply the move, sync the new URL, and ingest the known event and a new event from it | Exactly one source UUID serves both URLs with its existing trust and license policy. The known event retains its Togather event ID and working link. The new event uses the URL supplied by the new feed. |
| An active event link is confirmed dead and its replacement is verified | Apply the explicit link repair | The existing event gains the replacement link. Its source UUID, event ID, and historical provenance remain available. Unverified and ended events receive no link edits. |
| Historical attributions have fragmented source rows | Backfill and ingest through either registered URL | Identical observations of the same event resolve to its original Togather ID. Conflicting events are reported and the move is blocked. |
| Another source already owns the destination or claims it concurrently | Preview or apply a move | Reject the conflicting move and preserve ownership and event attribution. |
| A move already completed | Retry it, run a sync, or roll the fetch config back to the old URL | Repeated operations retain one source and its existing event identities without changing the canonical URL again. |
| Two independent feeds supply the same upstream event ID | Ingest observations from both | Exact source matching treats the observations as independent. Existing cross-source duplicate policies still apply. |
| A real event and a synthetic fixture share a feed and upstream ID | Backfill and ingest through the moved feed | Each observation resolves within its own classification. |
