# Unified Duplicate Detection & Review Workflow

## Design Principles

- **Err on the side of review** — flag uncertain cases for human/LLM review rather than auto-deciding
- **Minimize human labor** — auto-merge when confidence is high; nodes are volunteer-run
- **Trust-based data merging** — sources have trust levels (1-10); higher-trust data wins, but any source can fill gaps
- **Configurable thresholds** — similarity thresholds are config values, not hardcoded
- **LLM-ready API** — review queue API is consumable by an automated LLM reviewer

## Ingestion Flow

```
Event arrives →
  1. Feed event identity check → (feed URL, sourceEventId) match, trailing slashes
     ignored: update the existing event in place (the feed is authoritative for the
     name; other fields go through trust-based auto-merge, and dates are not moved)
  2. Exact dedup hash match →
     a. Auto-merge: fill gaps, overwrite if new source has higher trust
     b. Record provenance (new event_source)
     c. Return IsMerged: true (no review needed)
  3. Near-duplicate check (same venue + same venue-local date + fuzzy name) →
     a. Add "potential_duplicate" warning with candidate event ULID(s)
     b. Route to review queue
  4. Place/Org similarity check →
     a. If fuzzy match found, add "place_possible_duplicate" or "org_possible_duplicate" warning
     b. Route to review queue (for the event)
  5. Quality checks → accumulate warnings
  6. If ANY warnings → review queue
  7. If clean → publish
```

## Feed Event Identity

Step 1 identifies an already-ingested event by **`(feed URL, sourceEventId)`** — the
source's own id for the event, scoped to the feed that published it
(`Repository.FindByFeedEventID`). The feed URL is the `source_url` stored on each
`event_sources` attribution row; `source.sourceEventId` is `event_sources.source_event_id`.

URL comparison rule: **the validated form, except that trailing slashes are ignored on
both sides** (`rtrim(es.source_url, '/') = rtrim($1, '/')`). Validation strips the query
string and fragment from `source.url` before it is stored, so two configs that differ only
by query are the **same** feed and the events they share dedupe together; the path remains
significant. Nothing else is canonicalised, and the stored URL is never rewritten after
validation. Trailing-slash tolerance is load-bearing: thousands of rows written before
this rule carry a trailing slash and must keep matching the live configs without a
backfill. Because the stored value is
unchanged, a re-scrape still hits the `UNIQUE (event_id, source_id, source_url)` upsert
target and refreshes the attribution in place.

The registry now resolves by normalized feed URL, but event identity remains independent
of source-row ids. Historical rows may still be fragmented; scoping identity to a row
would make an already-ingested feed event appear new under another attribution row.

Conflict rule: **the feed that owns the id is authoritative for the name.** Every other
field keeps the existing trust-based auto-merge (`description`, `image_url`, `public_url`,
`event_domain`, `keywords`), and ingest does not move dates at all — the occurrence rows
are untouched on this path. A rename in the feed therefore renames our event (and
recomputes its `dedup_hash` when the rest of the identity is unchanged); it does not create
a second event. Conversely the same `sourceEventId` from a different feed URL is a different
event — two feeds may reuse one id namespace on the same host.

A rename overwrites an admin-edited name. That is a known, temporary conflict with
[curator protection](../../specs/006-curator-protection/plan.md), which routes source
updates to review for curated events; until it lands, the feed name wins.

When several events already carry the same key (historical duplicate pairs), the lookup
prefers a live twin over a soft-deleted one and a published event over any other lifecycle
state, then the oldest row (id breaks ties). That only helps when both rows match: the
lookup does not resolve `merged_into_id`, so after a consolidation the tombstone can be the
only match and the next scrape updates a deleted event. Tombstone resolution is the open
gap tracked by [specs/006-curator-protection/plan.md](../../specs/006-curator-protection/plan.md);
filtering deleted events here is not the fix, because the retired event still owns the
attributions and skipping it would re-create the occurrences consolidation retired.

`AutoMergeFields` still never merges `Name` on its own (the dedup hash was built from it);
the feed-identity path applies the rename explicitly and rebuilds the hash. Without a
`sourceEventId` there is no feed identity, so ingest falls through to the dedup-hash path.

**Historical source reconciliation:** `server source reconcile` previews safe moves
from legacy rows to canonical feed rows. It archives complete attribution/source
snapshots before consolidating duplicate live attributions, and reports policy conflicts. Trust/license belong to the source registry; warning suppression
belongs to scraper config. See [source identity](../integration/scraper.md#per-feed-provenance-and-source-identity).

## Auto-Merge Strategy (exact dedup hash match)

The exact lookup matches the dedup hash and the stored synthetic marker. Existing
ordinary hashes retain their format. An exact match from another source applies
the following rules:

```
For each field on the existing event:
  1. Existing has value AND new source trust <= existing trust → keep existing
  2. Existing is empty → fill from new source (regardless of trust)
  3. Both have value AND new source trust > existing trust → overwrite with new
```

Fields subject to merge: `description`, `image_url`, `public_url`, `keywords`, `in_language`, `is_accessible_for_free`, `event_status`, `attendance_mode`.

Occurrences are not duplicated — the existing occurrence set is kept. The new source is recorded via a new `event_source` provenance entry linking the source to the existing event.

## Near-Duplicate Detection

After the exact hash check fails, query for potential duplicates:

```sql
SELECT e.ulid, e.name, e.dedup_hash
FROM events e
JOIN event_occurrences o ON o.event_id = e.id
WHERE e.lifecycle_state NOT IN ('deleted')
  AND e.primary_venue_id = $venue_id
  AND o.local_date = $start_date
  AND similarity(e.name, $name) >= $threshold
ORDER BY similarity(e.name, $name) DESC
LIMIT 5;
```

The input date is computed in the occurrence timezone. Candidate timestamps in review warnings include their local UTC offset. Uses `pg_trgm`'s `similarity()` function. Threshold is configurable (default: 0.4).

When candidates are found, the event enters the review queue with a `potential_duplicate` warning containing:
- `duplicate_of_ulid` — the candidate event's ULID
- `similarity_score` — the trigram similarity score
- `candidate_name` — the candidate event's name (for display)

## Place & Organization Dedup

During ingestion, before upserting a place/org, check for fuzzy matches:

```sql
SELECT id, name, similarity(name, $1) AS sim
FROM places
WHERE similarity(name, $1) > $threshold
  AND name != $1
  AND deleted_at IS NULL
ORDER BY sim DESC
LIMIT 3;
```

**Behavior by similarity score (configurable):**
- `>= auto_merge_threshold` (default 0.95): Auto-merge — use the existing place/org, fill gaps
- `>= review_threshold` (default 0.6): Flag event for review with warning
- `< review_threshold`: No match — create new place/org

**Merge operations:**
- `MergePlaces(duplicate_id, primary_id)`: Reassign all events referencing the duplicate to the primary. Fill gaps on primary from duplicate fields. Soft-delete duplicate.
- `MergeOrganizations(duplicate_id, primary_id)`: Same pattern.

Both operations use `SELECT ... FOR UPDATE SKIP LOCKED` to handle concurrent ingestion races. `MergeEvents` includes transitive chain resolution via a recursive CTE (max depth 10) to flatten merge chains.

## Review Queue Integration

### New warning codes

- `potential_duplicate` — event may be a duplicate of another event
- `place_possible_duplicate` — event's venue may be a duplicate of an existing place
- `org_possible_duplicate` — event's organizer may be a duplicate of an existing org

### Merge action (removed)

The `/api/v1/admin/review-queue/{id}/merge` endpoint has been removed; use `POST /api/v1/admin/events/consolidate` instead.

### Keep Separate action

`POST /api/v1/admin/review-queue/{id}/approve` — approves the event as non-duplicate and records the pair in `event_not_duplicates` to prevent re-flagging on future ingestion.

### New review queue fields

- `duplicate_of_event_id UUID` — references the candidate event for duplicate reviews (nullable)
- `merged` status — added to allowed review statuses

### Duplicates admin page

`/admin/duplicates` redirects to `/admin/review-queue?warning=potential_duplicate`.

### Review Queue API (LLM-ready)

`GET /api/v1/admin/review-queue/{id}` includes both original and normalized payloads, all warnings with details (including duplicate candidate info), and the candidate event's full data when `potential_duplicate` is present. An LLM agent can: list pending reviews → pick one → read details → call approve/reject/consolidate.

## Configuration

```go
type DedupConfig struct {
    // Trigram similarity threshold for flagging potential duplicate events.
    // Range: 0.0-1.0. Default: 0.4
    NearDuplicateThreshold float64

    // Similarity threshold for flagging potential place duplicate for review. Default: 0.6
    PlaceReviewThreshold float64

    // Similarity threshold above which places are auto-merged. Default: 0.95
    PlaceAutoMergeThreshold float64

    // Similarity threshold for flagging potential org duplicate for review. Default: 0.6
    OrgReviewThreshold float64

    // Similarity threshold above which orgs are auto-merged. Default: 0.95
    OrgAutoMergeThreshold float64
}
```

Environment variables:
- `DEDUP_NEAR_DUPLICATE_THRESHOLD` (default: 0.4)
- `DEDUP_PLACE_REVIEW_THRESHOLD` (default: 0.6)
- `DEDUP_PLACE_AUTO_MERGE_THRESHOLD` (default: 0.95)
- `DEDUP_ORG_REVIEW_THRESHOLD` (default: 0.6)
- `DEDUP_ORG_AUTO_MERGE_THRESHOLD` (default: 0.95)

## Database Schema

### Dedup hash

`events.dedup_hash` is a regular stored column (not a `GENERATED ALWAYS` expression). The application computes SHA256 of the normalized `name|venue_key|start_date`. `NormalizeVenueKey()` in `dedup.go` canonicalizes venue keys (uses place ID if available, otherwise normalizes name: lowercase, trim, collapse whitespace).

### Review queue additions

```sql
ALTER TABLE event_review_queue
  ADD COLUMN duplicate_of_event_id UUID REFERENCES events(id);
```

### pg_trgm indexes

```sql
CREATE INDEX idx_places_name_trgm ON places USING gin (name gin_trgm_ops)
  WHERE deleted_at IS NULL;
CREATE INDEX idx_organizations_name_trgm ON organizations USING gin (name gin_trgm_ops)
  WHERE deleted_at IS NULL;
CREATE INDEX idx_events_name_trgm ON events USING gin (name gin_trgm_ops)
  WHERE lifecycle_state NOT IN ('deleted');
```

### Merge tracking

```sql
ALTER TABLE places ADD COLUMN merged_into_id UUID REFERENCES places(id);
ALTER TABLE organizations ADD COLUMN merged_into_id UUID REFERENCES organizations(id);
```

### Not-duplicate tracking

```sql
-- event_not_duplicates (migration 000027)
-- Composite PK (event_id_a, event_id_b) with canonical ULID ordering
-- Prevents re-flagging known non-duplicate pairs on future ingestion
```

## Consolidation & the Dedup Pipeline

`POST /api/v1/admin/events/consolidate` (bead srv-won8q) is the primary resolution path for confirmed duplicates. After creating or promoting the canonical event and retiring the others, the consolidation pipeline mirrors ingest exactly:

**Layer 1 — exact dedup-hash check (create path only):**
The new canonical's dedup hash is computed and checked against existing non-retired events. If a match is found that is not in the retire list, the canonical is flagged with an `exact_duplicate` warning and routed to `pending_review`.

**Layer 2 — near-duplicate check (both paths, venue-gated):**
`FindNearDuplicates` runs against the canonical's venue and start time. Retired events and the canonical itself are excluded from results. Any remaining matches add `potential_duplicate` warnings and set the canonical to `pending_review`.

**Why no auto-merge for consolidated events:**
When the canonical is flagged by either layer, it enters the review queue rather than being auto-merged. See the [Why No Auto-Merge for Consolidated Events?](../architecture/event-review-workflow.md#why-no-auto-merge-for-consolidated-events) rationale in the event review workflow doc.

**Retired events and dedup:**
Retired events are soft-deleted (`lifecycle_state = 'deleted'`) before the post-consolidation dedup checks run. The near-duplicate SQL query filters `lifecycle_state NOT IN ('deleted')`, so retired events are naturally excluded and cannot be matched again.

**Review queue entries:**
Pending review entries for retired events are dismissed atomically inside the consolidation transaction (before commit). If the canonical itself is flagged, a new review queue entry is created for it in the same transaction. The admin can resolve that new entry with another consolidation if needed.
