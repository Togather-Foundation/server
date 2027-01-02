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

The feed move operation is proposed. This checkout has no identity-preserving
move command. Config sync can register a new source for a changed normalized URL,
and ingest can miss existing event matches. When continuity is required, keep
`url` and `urls` edits in a draft and report the missing capability as a blocker. A dry run verifies extraction. Include the redirect and matching
evidence in the handoff so an implementation worker can validate continuity.
