<!-- AGENT:NAV
purpose:~source;feed;scraper;event;url;identity;config;ingest
lines:43
-->

# Scraper source configuration

## Scraper Source Configuration

**Scraper sources are config-only.** Express organizer-specific behavior in
YAML. When a source needs a new capability, add a reusable extractor or
configuration option that other sources can use. Do not add a Go adapter,
dispatch method, or database enum value for a single organizer.

When asked to add, fix, or debug a scraper source config:

1. **Use the `configure-source` workflow** — `/configure-source <URL>` in OpenCode or
   `$configure-source <URL>` in Codex — to orchestrate platform detection, DOM inspection,
   selector validation, and YAML writing. It dispatches `scraper-worker` subagents in
   parallel for batch URLs.
2. **For single-source deep work**, delegate to the `scraper-worker` custom agent.
3. **After writing configs**, sync to DB: `server scrape sync` (YAML changes are ignored
   at runtime until synced — the scraper reads from the database by default).
4. **To inspect scraper health**, use `server scrape failures` — queries the admin
   diagnostics API and shows failing sources with full error messages. Use the
   [staging JWT example](../../integration/source-discovery.md#inventory).

Key docs:
- `docs/integration/scraper.md` — full scraper guide including config storage model and CLI reference
- `docs/integration/event-platforms.md` — platform recognition cheatsheet (read before inspecting a new site)
- `configs/sources/README.md` — YAML config format and field reference

Do NOT manually write scraper configs from scratch — always use the `configure-source`
workflow or `scraper-worker`, which handle platform detection, tier selection, live
validation, and org database lookup.

The `domain` field sets the default `event_domain` (`arts`, `music`, `culture`, `sports`, `community`, `education`, `general`) for all events from a source.

- **Source registry identity is the normalized feed URL.** `sources.feed_url` is the unique canonical key and `base_url` contains the full normalized feed URL, including path. Names are labels; ingest and config sync share the resolver, so renaming a config reuses its row even before its first event. Legacy mixed-feed catch-alls are reconciled explicitly with `server source reconcile` (preview first; `--confirm` applies). Payload/history collisions and policy conflicts are retained and reported. `source prune-empty` protects configured rows, references and operator metadata. See [Per-Feed Provenance and Source Identity](../../integration/scraper.md#per-feed-provenance-and-source-identity).
- **Event identity is `(feed URL, sourceEventId)`, where the feed URL is the validated `scheme://host/path` form (query and fragment are stripped before storage) compared with trailing slashes ignored on both sides.** Ingest matches an already-ingested event on `event_sources.source_url` + `source_event_id`, never on the `sources` row — a feed used to acquire two source rows, and row-scoped identity duplicated every event from that feed. Two configs that differ only by query are therefore the **same** feed (the five TPL BiblioCommons views, the two Lu.ma views) and shared events dedupe together; `TestSourceConfigs_FeedIdentityCollisions` fails if a new config collapses onto an existing feed identity without an allowlist entry and a reason. The stored URL is never rewritten after validation (many legacy rows carry a trailing slash and still match). The feed that owns the id is authoritative for the **name**, so a rename in a feed renames that event instead of creating a second one; every other field keeps the existing trust-based auto-merge and ingest never moves dates. A rename therefore overwrites an admin-edited name — a known temporary conflict with curator protection (`specs/006-curator-protection/plan.md`). The same id from a different feed is a different event. See [Event Identity](../../integration/scraper.md#event-identity-feed-url-sourceeventid) and `internal/domain/events/feed_identity.go`.
- **Duplicate keys prefer a live twin when one exists.** Tombstone resolution (`events.merged_into_id`) is not checked on ingest yet — that is the open gap in `specs/006-curator-protection/plan.md`. Do not add a `deleted_at IS NULL` filter: after a consolidation the retired event keeps the `event_sources` rows, so filtering would re-create the occurrences that were deliberately retired.
- **Recurring-but-legitimate feeds:** use `suppress_review_warnings` when a benign warning fires on nearly every event (e.g. `cross_week_series_companion` on a public-library calendar) instead of repeated batch approval. Canonical allowlist: [Per-source review-warning suppression](../../integration/scraper.md#per-source-review-warning-suppression) — `cross_week_series_companion`, `low_confidence`, `missing_description`, `missing_image`, `multi_session_likely`; the doc wins if copies differ. Duplicate, boundary and date-plausibility codes are rejected. Ingest generates warnings even when suppression applies, storing them on review entries created for another reason and logging suppressed codes at INFO. Consolidation honors cross-week suppression when every attributed source suppresses the code. Clear items already queued for that source through normal review actions (`server review batch --source <source-uuid> --action approve`).
- **Big feeds:** `scraper_config.max_batch_size` is the per-run event cap for scheduled scrapes (a global setting; ingest POST chunking is separate and fixed), and `job_timeout_seconds` sets the deadline for scrape + ingest on a single source. It inherits `SCRAPER_SOURCE_JOB_TIMEOUT_SECONDS` when unset. Check both limits for large inventories. `event_feed` and `bibliocommons_rss` emit `max_pages_reached` / `result_truncated_by_limit`; ICS, JSON-LD/CSS and sitemap (`max_urls`) truncate silently, so compare a dry run's found count against `max_batch_size` / `--limit` (for sitemap, use the `sitemap_total` / `scraping` discovery log). See [Coverage caps and truncation warnings](../../integration/scraper.md#coverage-caps-and-truncation-warnings).
