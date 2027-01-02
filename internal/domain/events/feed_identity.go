package events

// Feed-scoped event identity.
//
// Exact matching identifies an upstream event by (canonical source UUID,
// upstream ID, synthetic). The normalized feed URL resolves to that UUID. A
// source move makes the destination canonical and retains the origin as an
// alias, allowing both URLs to resolve the same key. The URL an observation
// actually used remains in event_sources.source_url. Historical attribution
// source rows can be fragmented, so backfill uses those observed URLs and the
// feed registry to recover the canonical namespace.
//
// Unregistered URLs and disputed historical keys on unmoved feeds retain the
// legacy URL comparison. Lookups continue to prefer a live event, then a
// published event, then the earliest record when there are multiple claims.
//
// Feed URL form: the feed is `scheme://host/path`. `source.url` goes through the
// same validation normalisation as every other URL (`normalize.go`), which strips
// the query string and fragment before anything is stored or compared. So:
//
//   - `.../rss/events?types=A` and `.../rss/events?programs=B` are the SAME feed.
//     Filter-scoped configs over one catalogue collapse to one identity, and an
//     event returned by several of them becomes one event with several
//     attributions. That is deliberate: the five TPL BiblioCommons configs are
//     views over one library catalogue, and separating them would duplicate
//     thousands of events (5,981 of 6,188 TPL events on staging, 2026-11-09, are seen by more
//     than one TPL config). The risk this accepts is an upstream that reuses its
//     event ids per query-scoped feed; no current source does, and
//     TestSourceConfigs_FeedIdentityCollisions makes any collapse explicit.
//   - the path is significant: two different paths on one host are two feeds;
//   - an uppercase host only matches the same spelling (this field is not
//     lowercased by validation);
//
// Comparison rule: trailing slashes are ignored when resolving an identity.
// A stored https://example.com/eventslist/ observation and an incoming
// https://example.com/eventslist URL belong to the same feed.
//
// Conflict rule: the feed that owns the id is authoritative for the NAME. Every
// other field keeps the trust-based auto-merge in AutoMergeFields, and ingest
// does not move dates at all (the occurrence rows are untouched on this path).
// A nonempty public link from a moved feed needs an explicit replacement.
// A rename in the feed renames the event — including over an admin edit,
// which is a known temporary conflict tracked by
// specs/006-curator-protection/plan.md — but it does not push any other field
// past what trust allows.
//
// Tombstones: the repository lookup prefers a live twin when one exists, but it
// does not resolve events.merged_into_id. MergeEvents soft-deletes a duplicate
// without moving its event_sources rows, so after a consolidation the tombstone
// can be the only row matching a key. That is the open gap also tracked by
// specs/006-curator-protection/plan.md; filtering deleted events is not the fix,
// because it would re-create occurrences that were deliberately retired.
//
// Legacy rows: the query never reached storage, so it cannot be backfilled — not
// from source_url, and not from the attribution payload (which stores the
// normalised input). For rows ingested before this rule the only surviving
// per-config distinction is the historical attribution source_id.
//
// Negative control: the same sourceEventID from a genuinely different feed is a
// different event. "Different feed" here means a different host or path — a
// different query string is NOT a different feed (see the URL form above).
// Two feeds may legitimately reuse the same id namespace
// (e.g. every Google Calendar event id embeds its calendar's domain).
