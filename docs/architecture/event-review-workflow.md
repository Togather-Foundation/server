<!-- AGENT:NAV
purpose:~review;event;pending;admin;events;companion;duplicate;queue
lines:844
nav[21]{s,n,name,about}:
28,817,#Event Review Workflow,~review;event;pending;admin;events
30,4,##Overview,~review;admin;queue;approval;auditable
34,14,##Problem Statement,~local;event;events;venue;calendar
48,88,##Design Rationale,~event;review;decision;events;auto>Why No Auto-Merge for Consolidated Events?;Why Expire Reviews After Event Passes?;Why Two Warning Codes (Not Three)?;Why Hybrid Status (pending_review + queue)?;Why Compare Original vs Normalized in Validation?;Why Always Auto-Fix Reversed Dates?;Why Track Rejection History?;Why Store in Both `events` and `event_review_queue`?
136,18,##Architecture,~validation;domain;events;internal;normalization
154,92,##1. State Machine Diagram,~admin;service;event;delete;approved
246,44,##2. Decision Table,~review;event;via;companion;deleted
290,83,##3. Consolidation Decision Table,~event;review;row;canonical;pending>Dispatch Paths;When consolidateStripRetiredDupWarnings Triggers;Pending Resolution;Retire Processing;Series Companion Cross-Linking;Review-row atomicity and lock order
373,34,##4. Post-Action Recomputation,~admin;service;pending;recomputelifecycleafterreview;recompute
407,70,##5. Companion Dismissal Mechanisms,~companion;event;admin;duplicate;service>Mechanism 2: DismissWarningMatchByReviewID — Atomic JSONB Warning Removal;All Three Warning Types Now Handled by Atomic SQL;Which Actions Use Which Mechanism;Mechanism 1: MergeReview — Full Row Dismissal;Mechanism 3: approveStripCompanionDupWarning — Atomic SQL via DismissAllCompanionWarnings
477,63,##6. Known Gaps and Technical Debt,~companion;admin;event;status;service>G5: OpenAPI Spec Now Includes `dismissed`;G8: Reject Leaves Companion Reviews Orphaned;G2: Recompute Logic Centralised;G6: All Warning Types Now Handled by Atomic SQL;G7: Approve Companion Strip is Now Atomic;G4: Consolidate Now Recomputes;G1: `dismissed` Status Not Covered by CleanupArchivedReviews;G3: Companion Dismissal Duplicated 4+ Times;G9: Series-Candidate Clusters Use Unguarded Transitive Closure
540,39,##7. Lifecycle State Transitions,~pending;review;admin;deleted;cleanup
579,58,##Database Schema,review;queue;pending;decided;dedup_hash>`events` Lifecycle State;`event_review_queue` Table
637,23,##Warning Codes,~event;future;review;date;days
660,17,##Feed Schedule Changes,~feed;proposal;pending;review;event
677,13,##Near-Duplicate Cross-Linking,~event;duplicate;review;existing;row
690,24,##Ingestion Workflow,~review;boundary;insert;pending;reject
714,90,##Admin Review API,~review;events;admin;event;occurrence>POST /api/v1/admin/review-queue/:id/reject;GET /api/v1/admin/review-queue;POST /api/v1/admin/events/consolidate;GET /api/v1/admin/review-queue/:id;POST /api/v1/admin/review-queue/:id/fix;POST /api/v1/admin/review-queue/:id/approve;GET /api/v1/admin/events/series-candidates
804,16,##Cleanup & Maintenance,~event;review;delete;queue;cleanup
820,7,##Implementation Tasks,~implementation;work;change;completed;configured
827,18,##Related Documentation,~review;internal;events;queue;api
-->

# Event Review Workflow

## Overview

The Event Review Workflow handles events with data quality issues (e.g., reversed dates, near-duplicates) by storing them in a review queue for admin approval rather than rejecting them outright. This document is the **definitive, auditable state machine and decision table** for the admin review queue system. Every claim maps to a specific line number in the codebase.

## Problem Statement

Event providers sometimes submit events with data quality issues, most commonly:
- **Reversed dates**: `endDate` appears chronologically before `startDate`
- **Timezone errors**: Overnight events incorrectly converted from local time to UTC
- **Near-duplicates**: pg_trgm similarity match against an existing event at the same venue on the same venue-local calendar date
- **Cross-week series**: Event at same venue, same name, 7-21 local calendar days apart, same local time-of-day (within 30 min)

Rather than rejecting these events (400 error), the system:
1. Accepts them with warnings (202 Accepted)
2. Auto-corrects obvious errors (reversed dates)
3. Queues ambiguous cases for admin review
4. Allows sources to fix and resubmit

## Design Rationale

### Why Always Auto-Fix Reversed Dates?

**Decision:** Normalization always corrects reversed dates by adding 24 hours to `endDate`, regardless of confidence level.

**Rationale:**
1. **Database Constraint**: The `event_occurrences` table has a CHECK constraint `end_time >= start_time`. Without auto-fixing, we cannot store the event at all.
2. **Accept Don't Reject**: The requirement is to *accept* events with issues, not reject them. Auto-fixing allows storage while preserving the signal via warnings.
3. **Most Likely Cause**: The vast majority of reversed dates are timezone errors on overnight events. Adding 24 hours is almost always correct.
4. **Admin Can Override**: If the auto-fix is wrong, admins can manually correct during review.

---

### Why Store in Both `events` and `event_review_queue`?

**Decision:** Events needing review are stored in BOTH tables simultaneously with `lifecycle_state='pending_review'`.

**Rationale:**
1. **Deduplication Works**: Events get a real ID immediately, allowing deduplication to catch resubmissions.
2. **Idempotency Works**: Can track idempotency keys against real event IDs.
3. **Federation Ready**: Other nodes can reference the event ID even while under review.
4. **Simpler Rollback**: Approval is just updating `lifecycle_state`, not re-running full insert logic.
5. **Audit Trail**: Both tables form complete history.

---

### Why Track Rejection History?

**Decision:** Keep rejected reviews in the database (don't delete) and block resubmission of same bad data.

**Rationale:**
1. **Avoid Spam**: Prevents sources from repeatedly submitting known-bad data.
2. **Save Admin Time**: Don't re-review the exact same issue multiple times.
3. **Signal Data Quality**: Repeated rejections from a source indicate systemic issues.

**Expiry:** Rejections expire after the event passes (event can't happen anymore).

---

### Why Compare Original vs Normalized in Validation?

**Decision:** Pass both original and normalized input to validation to detect what changed.

**Rationale:**
1. **Transparency**: Admins need to see what was submitted vs what was auto-corrected.
2. **Confidence Levels**: Detection logic (early morning + duration check) runs on original dates.
3. **Warning Messages**: Can include specific details about corrections.

---

### Why Two Warning Codes (Not Three)?

**Decision:** Use two warning codes:
- `reversed_dates_timezone_likely` (high confidence: 0-4 AM, < 7h)
- `reversed_dates_corrected_needs_review` (low confidence: everything else)

**Rationale:** Two clear categories: "probably right" vs "needs human judgment". Early morning threshold (0-4 AM) minimizes false positives.

---

### Why No Auto-Merge for Consolidated Events?

**Decision:** When a consolidated canonical event is flagged as a near-duplicate, it is sent to the review queue rather than auto-merged.

**Rationale:** Admin explicitly chose this event as canonical — auto-merging would silently override that decision.

---

### Why Expire Reviews After Event Passes?

**Decision:** Delete rejected reviews 7 days after event ends. Delete pending reviews when event starts.

**Rationale:** No value in fixing past events. Database hygiene for *future* events only.

---

### Why Hybrid Status (pending_review + queue)?

**Decision:** Use `lifecycle_state='pending_review'` in events table, separate from `draft` and `published`.

- `draft` = intentionally unpublished (user choice)
- `pending_review` = system-flagged for quality issues
- `published` = live and approved
- `deleted` = tombstoned

---

## Architecture

### Data Flow

```
Submission → Normalization → Validation → Deduplication → Storage → Review (if needed)
```

### Components

1. **Normalization** (`internal/domain/events/normalize.go`) — Always corrects reversed dates by adding 24 hours.
2. **Validation** (`internal/domain/events/validation.go`) — Compares original vs normalized input, generates warnings.
3. **Ingestion** (`internal/domain/events/ingest.go`) — Coordinates normalization → validation → storage.
4. **Review Queue** (`event_review_queue` table) — Stores original payload for admin inspection.
5. **Admin API** — Approve/reject/fix/merge/add-occurrence/consolidate actions.

---

## 1. State Machine Diagram

```
                    ┌──────────────────────────────────────────────────────────┐
                    │                     INGESTION                            │
                    │  Normalize → Validate → Needs review? ───No──→ published │
                    │       │                                    │             │
                    │       Yes                                   │             │
                    │       ▼                                     │             │
                    │  ┌─────────┐                                │             │
                    │  │  PENDING │◄── resubmit (still broken) ───┘             │
                    │  └────┬─────┘                                              │
                    │       │                                                   │
                    └───────┼───────────────────────────────────────────────────┘
                            │
            ┌───────────────┼───────────────────────────────┐
            │               │           ADMIN ACTIONS       │
            │               │                               │
    ┌───────▼──────┐  ┌─────▼──────┐  ┌──────────────┐     │
    │              │  │            │  │              │      │
    │  APPROVED    │  │  REJECTED  │  │   MERGED     │      │
    │              │  │            │  │              │      │
    └──────┬───────┘  └─────┬──────┘  └──────┬───────┘      │
           │                 │                 │             │
           │  approve        │  reject         │  merge      │
           │  fix             │                 │  add-occ    │
           │  not-a-dup       │                 │             │
           │                 │                 │             │
    ┌──────▼──────┐         │          ┌──────▼───────┐      │
    │  event →    │         │          │  source      │      │
    │  published  │         │          │  event →     │      │
    │             │         │          │  soft-delete │      │
    └─────────────┘         │          │  (absorbed   │      │
                             │          │   or merged) │      │
    ┌─────────────┐         │          └──────────────┘      │
    │  companion  │         │                                │
    │  recheck    │         │   ┌──────────────────┐         │
    │  (not-a-dup │         │   │  DISMISSED        │        │
    │   path)     │         │   │  (consolidation   │        │
    └─────────────┘         │   │   retire list)    │        │
                             │   └──────────────────┘        │
                    ┌───────▼──────┐                         │
                    │  event →     │                         │
                    │  soft-delete │                         │
                    │  (deleted)   │                         │
                    └──────────────┘                         │

                    ┌──────────────────┐
                    │  CLEANUP JOB     │
                    │  Daily River job │
                    │                  │
                    │  rejected:       │
                    │    DELETE after  │
                    │    event end +7d │
                    │                  │
                    │  pending:        │
                    │    event →       │
                    │    deleted,      │
                    │    DELETE after  │
                    │    event start   │
                    │                  │
                    │  approved/       │
                    │  superseded:     │
                    │    DELETE after  │
                    │    90 days       │
                    └──────────────────┘
```

**5 Review Statuses:** `pending`, `approved`, `rejected`, `merged`, `dismissed`

- `pending` — initial state at ingest (`ReviewQueueCreateParams`; `admin_service.go:2170` for consolidate create-path)
- `approved` — set by `ApproveReview` (`events_repository.go:2838`), invoked by `ApproveEventWithReview` (`admin_service.go:1294`) and `FixAndApproveEventWithReview` (`admin_service.go:1616`)
- `rejected` — set by `RejectReview` (`events_repository.go:2862`), invoked by `RejectEventWithReview` (`admin_service.go:1493`)
- `merged` — set by `MergeReview` (`events_repository.go:2885`, line 2900), invoked by `MergeEventsWithReview` (`admin_service.go:1094`), `AddOccurrenceFromReview` (line 490), `AddOccurrenceFromReviewNearDup` (line 844)
- `dismissed` — set by `DismissPendingReviewsByEventULIDs` (`events_repository.go:1557`, line 1562), invoked by consolidation retire logic (`admin_service.go:1863`)

**Action Triggers:**

| Trigger | Method | admin_service.go |
|---------|--------|:---------------:|
| approve | `ApproveEventWithReview` | :1220 |
| approve (not-a-dup) | `ApproveEventWithReview` + `recordNotDuplicatesFromWarnings` | :1220 + handler :347 |
| reject | `RejectEventWithReview` | :1429 |
| fix | `FixAndApproveEventWithReview` | :1513 |
| merge | `MergeEventsWithReview` | :1017 |
| add-occurrence (forward) | `AddOccurrenceFromReview` | :216 |
| add-occurrence (near-dup) | `AddOccurrenceFromReviewNearDup` | :574 |
| consolidate | `Consolidate` | :1640 |
| cleanup (job) | `ReviewQueueCleanupWorker.Work` | `cleanup_review_queue.go:37` |

---

## 2. Decision Table

> **"Companion review"** = the cross-linked review row on the counterpart event created during near-duplicate ingest (the row linked via `duplicate_of_event_id`). Not all actions have a companion review row.

| Action | Source event effect | Target/canonical effect | Companion review handling | Review status set | Recompute? | Notes |
|--------|--------------------|-------------------------|---------------------------|-------------------|------------|-------|
| **approve** | `lifecycle_state` → `published` (if not already; `admin_service.go:1283-1291`) | N/A (same event) | Companion dismissed via `approveStripCompanionDupWarning` if `duplicate_of_event_id` is set (`:1299-1311`) | `approved` | No | Companion strip uses atomic SQL (`DismissAllCompanionWarnings`) covering all 3 warning types + `duplicate_of_event_id` clear. |
| **approve (not-a-dup)** | Same as approve | N/A | `recordNotDuplicatesFromWarnings` in handler (`admin_review_queue.go:347-349`) records not-duplicate pairs, then `recheckCompanionNotDuplicateReview` (`:1075`) strips dup warnings and auto-approves the companion if no other warnings remain | `approved` | No | Best-effort: errors logged not propagated. Key path: `filterPotentialDuplicateWarning` (`:1168`) strips specific ULID from matches array. |
| **reject** | Soft-deleted (`lifecycle_state='deleted'`, tombstone created; `admin_service.go:1463-1490`) | N/A | Handler calls `recordNotDuplicatesFromWarnings` (`admin_review_queue.go:468`) post-transaction — records not-duplicate pairs but does NOT dismiss companion reviews | `rejected` | No | Companion reviews left as-is. If the rejected event had a companion row linked via `duplicate_of_event_id`, that row persists with a stale reference to a now-deleted event. |
| **fix** | Occurrence dates corrected; then `lifecycle_state` → `published` (`admin_service.go:1598-1613`) | N/A | Not touched — no companion lookup | `approved` | No | Handles both events with no occurrences (creates one; `:1550-1577`) and events with existing occurrences (updates them; `:1579-1601`). |
| **merge** | Soft-deleted (`lifecycle_state='deleted'`, tombstone reason `duplicate_merged`, `superseded_by` → primary URI; `admin_service.go:1177-1201`) | Primary enriched with gap-filling data from duplicate (`:1163-1174`). Lifecycle state NOT modified. | Companion review on primary is looked up, locked, and dismissed via `MergeReview` if pending (`:1052-1091`) | `merged` | Yes (via `recomputeLifecycleAfterReview`) | Recompute on primary via shared helper. Companion dismissal passes `primaryULID` not `duplicateULID` to `MergeReview` (`:1083`). |
| **add-occurrence (forward — `potential_duplicate`)** | Soft-deleted (`lifecycle_state='deleted'`, tombstone reason `absorbed_as_occurrence`, `superseded_by` → target URI; `:452-487`). Occurrences deleted (`:460-462`). | New occurrence created on target from source event's sole occurrence (`:434-450`) | Companion review on target is located via `GetPendingReviewByEventUlidAndDuplicateUlid(targetULID, review.EventULID)`, locked, and dismissed via `MergeReview` if pending (`:266-510`) | `merged` | Yes (via `recomputeLifecycleAfterReview`) | Target lifecycle recomputed via shared helper. Source event must have exactly 1 occurrence (`:359-366`). Dispatch path validated from locked warnings (`:244-256`). |
| **add-occurrence (near-dup — `near_duplicate_of_new_event`)** | Source = `review.DuplicateOfEventULID` (new event), soft-deleted with `absorbed_as_occurrence` tombstone (`:792-825`). Target = `review.EventULID` (existing series event). | Occurrence added to target from source event's sole occurrence (`:774-789`) | Companion review on source event is located via `GetPendingReviewByEventUlidAndDuplicateUlid(sourceULID, targetULID)`, locked, and dismissed via `MergeReview` if pending (`:628-646`, `:829-838`) | `merged` | Yes (via `recomputeLifecycleAfterReview`) | Reversed semantics from forward path. Target lifecycle recomputed via shared helper. Source dispatched from `DuplicateOfEventULID` field (`:605-608`). |
| **consolidate** | Each retired event: soft-deleted (`lifecycle_state='deleted'`, tombstone reason `consolidated`, `superseded_by` → canonical URI) by `consolidateRetireEvents`. All pending reviews dismissed via `DismissPendingReviewsByEventULIDs` → `dismissed` | Canonical: promoted (`event_ulid`) or created (full ingest pipeline). Pending resolution via `consolidateResolvePending` (merges into an existing review row of any status). Cross-week series companion re-synced (`consolidateSyncSeriesCompanion`). Retired dup warnings stripped from canonical's existing review entry via atomic SQL (`StripRetiredDupWarnings`) then companion replacement in Go (`consolidateStripRetiredDupWarnings`) | Retired events' review entries batch-dismissed to `dismissed`. Canonical's companion reviews have retired-warning entries stripped via atomic SQL then companion replacement in Go | Retired entries → `dismissed`; Canonical → `pending`, unchanged, or `published` depending on warnings and prior review status | Yes (via `recomputeLifecycleAfterReview`) | See Consolidation Decision Table below. Retired events MUST not include the canonical ULID. If `transferOccurrences=true`, occurrences copied to canonical before retire (`consolidateRetireEvents`). Recompute now runs in Step 8, checking for any pre-existing pending reviews that were not dismissed. |
| **cleanup (job)** | Events with expired pending reviews: `lifecycle_state` → `deleted` (`cleanup_review_queue.go:142-148`) then review row deleted (`:162-164`) | N/A | N/A (rows are physically deleted) | Row deleted | No | Runs daily via River (`:17`; `JobKindReviewQueueCleanup`). Three phases: rejected (event end +7d → delete; `:119-135`), pending past start (event deleted + row deleted; `:140-168`), archived (`approved`/`superseded` → delete after 90d; `:171-184`). |

---

### Review several pending items in one request

List the pending review entries and collect their review IDs. Send the selected IDs
to `POST /api/v1/admin/review-queue/batch` with an admin JWT. To preview what is
currently eligible, send the request with `dry_run` enabled.

```json
{
  "ids": [41, 42],
  "action": "approve",
  "dry_run": true
}
```

Use the same IDs and action with `dry_run` set to `false` to apply the decision.
Approval accepts optional `notes`. Rejection requires a nonblank `reason` shared by
the selected entries. The request limit defaults to 250 IDs and can be changed
with `REVIEW_BULK_MAX_ITEMS`.

Check each outcome in the response. The endpoint returns outcomes in request
order and processes each decision with the same transaction and audit rules as
the single-item action. An eligible preview can become stale, including when an
earlier approval in the batch dismisses a companion review. Retrying the same
selection skips finalized items. Fixing dates, recording a non-duplicate pair,
and merging still use their existing review actions.

## 3. Consolidation Decision Table

The `Consolidate` method (`AdminService.Consolidate`) is the atomic resolution path for N duplicate events into a single canonical.

### Dispatch Paths

| Path | Condition | How | Canonical lifecycle |
|------|-----------|-----|---------------------|
| **Promote** | `event_ulid` provided, no `event` | Existing event locked, re-read, promoted as canonical. Post-promotion dedup checks run (Layer 2 near-dupes + cross-week series). | Unchanged unless warnings generated → `pending_review` (see [Pending Resolution](#pending-resolution-step-7)) |
| **Promote + Patch** | Both `event_ulid` and `event` provided | Existing event locked; patchable fields (`name`, `description`, `url`, `image`, `keywords`, `eventDomain`) applied atomically by `AdminService.Consolidate` before dedup. Canonical re-read post-patch, then dedup checks run. | Unchanged unless warnings generated → `pending_review` |
| **Create** | `event` provided, no `event_ulid` | Full ingest pipeline: normalize → validate → dedup via `createEventCore`. `SkipDedupAutoMerge=true`, `ExcludeFromNearDup=retire list`. | `published` unless warnings → `pending_review` |

### Retire Processing

With `transferOccurrences=true`, consolidation copies new slots before
retiring any event. A slot matches an existing occurrence when start, end,
venue, virtual URL, and all-day status match. All-day slots also require the
same timezone. The canonical keeps the existing occurrence and its metadata.
Any other overlap fails the request and rolls back the transaction.

Consolidation then soft-deletes the retired events, removes their occurrences,
writes tombstones pointing to the canonical URI, and dismisses their pending
review entries.

### Pending Resolution (step 7)

`consolidateResolvePending` delegates to `Repository.UpsertReviewRow`, the single atomic create-or-merge operation. It runs inside the consolidation transaction, reuses the canonical's `events` row lock (`SELECT ... FOR NO KEY UPDATE` by ULID), then upserts the review row with `ON CONFLICT (event_id) DO UPDATE`. The warning mode is `replace_code` when refreshing the cross-week series warning, preserving other warning codes, and `replace` for other canonical refreshes. The payload snapshot and all-day marker are refreshed on conflict; the review row's status, review metadata, provenance and the event times are never rewritten.

- **No row**: insert the review entry, then flip a non-deleted canonical to `pending_review`.
- **Pending row**: refresh the snapshot and warnings, then flip (or keep) the canonical at `pending_review`.
- **Decided row** (`approved`/`rejected`/`dismissed`/`superseded`): refresh the snapshot and warnings in place and leave the status and the lifecycle **untouched** — never resurrect a decided review, and never hide a live event by flipping it to `pending_review`.

The flip is a separate `UPDATE events` inside the same transaction, after the row exists or merges. It can no longer survive a failed insert.

### Review-row atomicity and lock order

`Repository.UpsertReviewRow` is the only create-or-merge path for review rows. It must be called inside a transaction and its lock order is:

1. `events` row, `SELECT id, lifecycle_state ... WHERE ulid = $1 FOR NO KEY UPDATE` — the serialisation point for every `UpsertReviewRow` caller for that event. Targeted warning/payload updates on an existing row use the review-row lock instead.
2. `event_review_queue` row, acquired by the `ON CONFLICT (event_id)` upsert on the UNIQUE `event_id`.

`lock_timeout` is set to 3s for the operation and restored before the caller continues. A lock wait, deadlock detection or serialisation failure is mapped to `events.ErrRetryable`; the caller's transaction rolls back whole, so a timeout writes nothing.

Warning merge modes:

- `merge` — append incoming warnings whose `(field, code, message)` is not already present. Mirrors the old Go `appendWarnings`; distinct warnings with the same code for different events are both kept.
- `replace_code` — drop existing warnings whose code appears in the incoming set, then append the incoming array. Used to replace a stale `cross_week_series_companion` warning. Mirrors the old Go `upsertCrossWeekSeriesWarning`.
- `replace` — overwrite the array. Used by consolidation's canonical refresh when the incoming warnings contain no cross-week series warning.

Promotion is explicit per caller:

- `none` — never change the lifecycle (ingest's series companion cross-link, the primary event-creation insert).
- `inserted` — flip `published` → `pending_review` only when the op **inserted** the row. An existing row (pending or decided) leaves the lifecycle untouched.
- `pending` — flip the event to `pending_review` whenever the resulting row is pending, unless the event is deleted. Used by consolidation's canonical resolution, which historically promoted any non-deleted state.

Two callers for the same event can only wait on each other's `events` lock. Two callers for different events never touch the same review row, although they can still collide on the partial unique indexes on `event_review_queue` (mapped to `ErrConflict`). Admin review actions retain their existing review-row-first order, so a cross-order cycle with this operation is possible; PostgreSQL detects it, the wait is bounded by `lock_timeout`, and the lock acquisitions and event writes that can participate map the failure to `ErrRetryable` with a full rollback (admin review actions, event update/publish/unpublish/delete, occurrence create/update/delete and consolidation return an RFC 7807 `https://sel.events/problems/server-error` response with status 503 and `Retry-After: 1`; handlers do not retry internally). `Consolidate` anchors at the lowest existing event UUID and locks the entire write set in ascending `events.id` order before any writes. This includes retire targets, an existing canonical, the surviving series companion, and owners of third-party reviews that will be rewritten. Consolidations therefore acquire overlapping event and review rows without forming a lock cycle. The new canonical on the create path is private until commit. The event locks permit foreign-key checks, including the duplicate-of reference on a newly created review. If a competing transaction retires a target during lock acquisition or a recheck finds an event outside the locked set, consolidation rolls back and returns `ErrRetryable`.

### When consolidateStripRetiredDupWarnings Triggers

`consolidateStripRetiredDupWarnings` runs on every consolidate. It:
1. Looks up the canonical's pending review entry via `GetPendingReviewByEventUlid`
2. Delegates to `StripRetiredDupWarnings` — atomic SQL that strips `near_duplicate_of_new_event`, `potential_duplicate`, and `cross_week_series_companion` warnings whose matches/companion ULIDs are in the retire set; also clears `duplicate_of_event_id` if it pointed to a retired event
3. If a replacement companion exists, re-reads the entry and replaces stale cross-week companion warnings in Go
4. If **all** warnings stripped → dismisses the review entry (`MergeReview`) and publishes the canonical
5. If **some** warnings remain → returns (the atomic SQL already persisted the pruned warnings)

### Series Companion Cross-Linking

Both consolidation paths resolve the surviving companion and owners of third-party reviews before writing, then acquire their event locks together with the retire targets and any existing canonical in ascending UUID order. The create path re-reads the newly persisted canonical with its occurrences inside the transaction. `consolidateSyncSeriesCompanion` re-runs cross-week companion detection against the post-retirement event graph:
- Finds a surviving companion (not in the retire list) via `FindSeriesCompanion`
- Calls `UpsertReviewRow` with `warnings_mode='replace_code'` and `promotion='inserted'` for the companion. Under the companion's `events` row lock the upsert replaces any stale `cross_week_series_companion` warning, keeps every other warning, and preserves a decided row's status
- An existing row (pending or decided) leaves the companion's lifecycle untouched
- Only when the companion has **no** review row at all does the op insert one; a `published` companion is flipped to `pending_review` in the same transaction. There is no pre-check and no 23505-after-flip window
- Eligible third-party reviews that reference a retired series member are redirected to the canonical, preserving unrelated warnings and review decisions.
- Cross-week review gating respects the event's current scraper-source policy. For events with multiple attributed sources, all must suppress `cross_week_series_companion` for suppression to apply. An event with unknown or unsuppressed provenance remains eligible for review. This conservative rule preserves review coverage for sources that have not opted in.
- Consolidation reads the policy for existing review owners under their event locks before writing and reads the newly created canonical's policy from its persisted provenance. A suppressed companion receives no review upsert, and a suppressed third-party owner receives no rewrite. The canonical's detected warning remains in the response and suppression is audit-logged. The suppressed cross-week code does not gate review or enter a new canonical review row.

The same rule applies to `IngestService.crossLinkSeriesCompanions` (post-commit ingest cross-link): each companion gets one short transaction and the same create-or-merge; there the failure is logged and skipped because the cross-link is best-effort. Ingest uses `promotion='none'` because a series companion is a legitimate live event, not a duplicate.

The ingest-side near-duplicate cross-link (`IngestService.crossLinkNearDuplicates`) also calls `UpsertReviewRow`, with `warnings_mode='merge'` and `promotion='inserted'`: any existing row (pending or decided) gets the `near_duplicate_of_new_event` warning and `duplicate_of_event_id` merged in with the lifecycle untouched, while a published candidate with no row is flipped to `pending_review` and inserted atomically. Previously the look-up and writes were separate, so a concurrent loser could 23505 after its flip and leave the event `pending_review` with no queue entry — hidden and unpublished.

---

## 4. Post-Action Recomputation

### Which Actions Trigger Recompute

| Action | Recomputes? | Location |
|--------|:-----------:|----------|
| **AddOccurrenceFromReview** (forward) | Yes | `admin_service.go` via `recomputeLifecycleAfterReview` |
| **AddOccurrenceFromReviewNearDup** (near-dup) | Yes | `admin_service.go` via `recomputeLifecycleAfterReview` |
| **MergeEventsWithReview** | Yes | `admin_service.go` via `recomputeLifecycleAfterReview` |
| **Consolidate** | Yes | `admin_service.go` via `recomputeLifecycleAfterReview` (Step 8) |
| **ApproveEventWithReview** | No (sets `published` directly) | `admin_service.go:1283-1291` |
| **RejectEventWithReview** | No (soft-deletes directly) | `admin_service.go:1463` |
| **FixAndApproveEventWithReview** | No (sets `published` directly) | `admin_service.go:1605-1613` |

### The Recompute Helper

The recompute logic is centralised in a single shared method:

```go
func (s *AdminService) recomputeLifecycleAfterReview(ctx, txRepo, eventULID, event) error
```

**Location:** `admin_service.go` (declared before `AddOccurrenceFromReview`).

Previously copy-pasted 3 times, now called from 4 locations (the 3 original sites plus Consolidate).

The helper checks `GetPendingReviewByEventUlid` — if it returns `nil` (no pending reviews remain for the event), lifecycle is promoted to `published`. If other pending reviews still exist, lifecycle stays `pending_review`.

### Consolidate Recompute (Added)

`Consolidate` (`admin_service.go:1560`) now calls `recomputeLifecycleAfterReview` in Step 8 (after `consolidateStripRetiredDupWarnings` and `consolidateSyncSeriesCompanion`). This closes the gap where the canonical could remain `pending_review` with stale pending reviews after consolidation. The recompute accounts for any pre-existing pending reviews that were not dismissed by the consolidation steps.

---

## 5. Companion Dismissal Mechanisms

Three different mechanisms handle companion review cleanup, each with different scope and guarantees:

### Mechanism 1: MergeReview — Full Row Dismissal

**SQL:** `UPDATE event_review_queue SET status = 'merged' ... WHERE id = $1 AND status = 'pending'` (`events_repository.go:2899-2912`)

**Scope:** Sets the entire review row to `merged` status in a single atomic UPDATE. Also sets `duplicate_of_event_id` and `review_notes`.

**Used by:**
- `AddOccurrenceFromReview` (forward) — dismisses companion on target (`admin_service.go:501`)
- `AddOccurrenceFromReviewNearDup` (near-dup) — dismisses companion on source (`admin_service.go:830`)
- `MergeEventsWithReview` (merge) — dismisses companion on primary (`admin_service.go:1083`)
- `consolidateStripRetiredDupWarnings` — dismisses canonical entry when all warnings stripped (`admin_service.go:1925`)

**Characteristics:** Full dismissal. Atomic. No race window. Handles all warning types (the whole row is resolved).

### Mechanism 2: DismissWarningMatchByReviewID — Atomic JSONB Warning Removal

**SQL:** JSONB manipulation within a single UPDATE (`event_review_queue.sql:306-329`). Removes `potential_duplicate` entries where `m->>'ulid' = eventULID` from the warnings array.

**Scope:** Target exactly one review row by primary key `id`. Only handles `potential_duplicate` warnings.

**Used by:** Ingest-level companion filtering (not directly by admin actions; used in `internal/domain/events/ingest.go`).

### Mechanism 3: approveStripCompanionDupWarning — Atomic SQL via DismissAllCompanionWarnings

**Location:** `admin_service.go` (method body delegates to `DismissAllCompanionWarnings`)

**SQL:** Atomic UPDATE in `event_review_queue.sql` (`DismissAllCompanionWarnings`). Handles all three warning types in a single statement:
- `near_duplicate_of_new_event` — stripped when `duplicate_of_event_id` matches
- `potential_duplicate` — specific match entries filtered; warning nullified when matches empty
- `cross_week_series_companion` — stripped when `details->>'companion_ulid'` matches

**Also clears `duplicate_of_event_id`** if it points at the just-approved event (within the same UPDATE).

**Returns** `warnings_empty` (bool) so the caller can decide whether to approve.

**Two outcomes:**
1. **All warnings stripped** → caller dismisses the companion entry via `ApproveReview` and publishes companion event
2. **Some warnings remain** → the atomic UPDATE already handled pruning and `duplicate_of_event_id` clear; caller returns

**Used by:** `ApproveEventWithReview` (`admin_service.go:1304`)

**Previously:** Go-level JSON unmarshal → filter → marshal → write cycle with silent-failure risk on Unmarshal error. Now: single atomic SQL UPDATE — no race window, no marshalling risk.

### Which Actions Use Which Mechanism

| Action | Mechanism | Location |
|--------|-----------|----------|
| approve (companion strip) | Mechanism 3 (approveStripCompanionDupWarning) | `admin_service.go:1304` |
| approve (not-a-dup, companion recheck) | Go-level filtering (`filteredCompanionWarnings` → `filterPotentialDuplicateWarning` → `UpdateReviewWarnings`) | `admin_review_queue.go:1094-1111` |
| merge (companion dismiss) | Mechanism 1 (MergeReview) | `admin_service.go:1083` |
| add-occurrence forward (companion dismiss) | Mechanism 1 (MergeReview) | `admin_service.go:501` |
| add-occurrence near-dup (companion dismiss) | Mechanism 1 (MergeReview) | `admin_service.go:830` |
| consolidate (retire-list reviews) | `DismissPendingReviewsByEventULIDs` → `dismissed` | `admin_service.go:1863` |
| consolidate (canonical strip) | Atomic SQL (`StripRetiredDupWarnings`) + Go companion replacement (`consolidateStripRetiredDupWarnings`) | `admin_service.go:1879` |

### All Three Warning Types Now Handled by Atomic SQL

`DismissAllCompanionWarnings` (`event_review_queue.sql`) handles all three warning types in a single atomic UPDATE:
1. **`near_duplicate_of_new_event`** — stripped when `duplicate_of_event_id` matches the target event
2. **`potential_duplicate`** — specific match entries with matching `ulid` are filtered from the matches array; warning nullified when no matches remain
3. **`cross_week_series_companion`** — stripped when `details->>'companion_ulid'` matches the target event

`DismissCompanionWarningMatch` and `DismissWarningMatchByReviewID` remain for lower-level `potential_duplicate`-only operations in ingest.

---

## 6. Known Gaps and Technical Debt

### G1: `dismissed` Status Not Covered by CleanupArchivedReviews

**Severity:** Low (eventual table bloat) — **FIXED**

Both the SQLc query `CleanupArchivedReviews` and the River job's raw SQL now include `dismissed` and `merged` in their status filters.

### G2: Recompute Logic Centralised

**Status:** FIXED. The recompute pattern has been extracted into a shared `recomputeLifecycleAfterReview` method on `AdminService`.

### G3: Companion Dismissal Duplicated 4+ Times

Companion review lookup + lock + dismiss logic is repeated across:
- `admin_service.go:266-283` + `:500-510` (AddOccurrenceFromReview)
- `admin_service.go:628-646` + `:829-838` (AddOccurrenceFromReviewNearDup)
- `admin_service.go:1052-1071` + `:1082-1091` (MergeEventsWithReview)
- `admin_service.go:1257-1275` + `:1299-1311` (ApproveEventWithReview)

Each copy follows the same pattern: `GetPendingReviewByEventUlidAndDuplicateUlid` → `LockReviewQueueEntryForUpdate` → `MergeReview` (or `approveStripCompanionDupWarning`). Should be extracted to a shared method.

### G4: Consolidate Now Recomputes

**Status:** FIXED. `Consolidate` (`admin_service.go:1560`) now calls `recomputeLifecycleAfterReview` in Step 8 after `consolidateStripRetiredDupWarnings` and `consolidateSyncSeriesCompanion`. This ensures the canonical event's lifecycle accounts for any pre-existing pending reviews that were not dismissed by the consolidation steps.

### G5: OpenAPI Spec Now Includes `dismissed`

**Status:** FIXED. The `event_review_queue.status` field in `docs/api/openapi.yaml` now includes `dismissed` in its enum.

### G6: All Warning Types Now Handled by Atomic SQL

`approveStripCompanionDupWarning` now delegates to `DismissAllCompanionWarnings` — a single atomic SQL UPDATE that handles all three warning types (`near_duplicate_of_new_event`, `potential_duplicate`, `cross_week_series_companion`) via JSONB manipulation. No Go-level read-modify-write.

### G7: Approve Companion Strip is Now Atomic

**Status:** FIXED. `approveStripCompanionDupWarning` no longer performs Go-level JSON parsing. It delegates to `DismissAllCompanionWarnings` which atomically strips warnings and clears `duplicate_of_event_id` in a single SQL UPDATE. Silent-failure risk from JSON unmarshal errors is eliminated.

### G8: Reject Leaves Companion Reviews Orphaned

`RejectEventWithReview` (`admin_service.go:1429`) does not look up or dismiss companion reviews. The handler's `recordNotDuplicatesFromWarnings` (`admin_review_queue.go:468`) records not-duplicate pairs but does not dismiss the companion review rows. If a rejected event had a companion cross-linked via `duplicate_of_event_id`, that companion persists with a stale reference.

### G9: Series-Candidate Clusters Use Unguarded Transitive Closure

The series-candidate detector builds edges pairwise (same venue, name similarity
`>= 0.80`, 7-day cadence, same weekday, start time within 30 minutes) and then
takes connected components. So A~B and B~C collapse A, B, and C into one cluster
even when A and C fail the name-similarity gate directly. This is intentional
(it lets a slightly renamed week bridge a series) but unguarded: a chain of
marginally similar names can pull unrelated programmes together. Agents must
inspect the member list and decide every cluster; the CLI flags clusters whose
member names differ. It also prints `descriptions differ (N distinct, D/M
members described)` when the cluster would lose description content on
consolidation — more than one distinct non-empty description, or only some
members described — because occurrences cannot carry a description and
consolidation keeps only the canonical event's text. The flag is a triage
signal, not a veto: logistics/boilerplate differences are safe to consolidate,
while per-occurrence content or title progressions mean keep separate. If this
proves noisy, the fix is to cap the number of transitive hops or require the
component to be pairwise connected.

---

## 7. Lifecycle State Transitions

### Event Lifecycle Transitions

| From | To | Trigger | Location |
|------|----|---------|----------|
| `pending_review` | `published` | approve | `admin_service.go:1283-1291` |
| `pending_review` | `published` | fix | `admin_service.go:1605-1613` |
| `pending_review` | `published` | recompute (no remaining reviews) | `admin_service.go` via `recomputeLifecycleAfterReview` |
| `pending_review` | `deleted` | reject | `admin_service.go:1463` |
| `pending_review` | `deleted` | merge (source event) | `admin_service.go:1177` |
| `pending_review` | `deleted` | add-occurrence (absorbed event) | `admin_service.go:452` |
| `pending_review` | `deleted` | consolidate (retired event) | `admin_service.go:1833` |
| `pending_review` | `deleted` | cleanup job (unreviewed past event) | `cleanup_review_queue.go:142-148` |
| `pending_review` | `pending_review` | fix (with remaining review issues — not applicable; fix always publishes) | — |
| `pending_review` | `pending_review` | consolidate with needsReview=true | `admin_service.go:1970` |
| `published` | `pending_review` | new review created (near-dup companion back-link, insert only) | `UpsertReviewRow` (`promotion='inserted'`) |
| `published` | `pending_review` | consolidate companion re-sync (cross-week series, insert only) | `UpsertReviewRow` (`promotion='inserted'`) |
| `any live state` | (unchanged) | decline feed schedule change | `feed_schedule.go` |
| `published` | `deleted` | delete (admin) | `admin_service.go:2411-2456` |
| `any` | `deleted` | consolidate retire list | `admin_service.go:1833` |

### Review Queue Status Transitions

| From | To | Trigger | Location |
|------|----|---------|----------|
| `pending` | `approved` | ApproveReview | `events_repository.go:2838` |
| `pending` | `rejected` | RejectReview | `events_repository.go:2862` |
| `pending` | `merged` | MergeReview | `events_repository.go:2900` |
| `pending` | `pending` | Decline feed schedule change when other warnings remain | `feed_schedule.go` |
| `pending` | `dismissed` | Decline feed schedule change when it is the only warning | `feed_schedule.go` |
| `pending` | `dismissed` | DismissPendingReviewsByEventULIDs | `events_repository.go:1562` |
| `pending` | (deleted) | cleanup job — pending past event start | `cleanup_review_queue.go:162-164` |
| `rejected` | (deleted) | cleanup job — event end + 7 days | `cleanup_review_queue.go:121-127` |
| `approved` | (deleted) | cleanup job — 90 days after reviewed_at | `cleanup_review_queue.go:175` |
| `superseded` | (deleted) | cleanup job — 90 days after reviewed_at | `cleanup_review_queue.go:175` |

---

## Database Schema

### `event_review_queue` Table

A feed rename that rewrites an event's dedup hash also refreshes the pending
review's dedup hash in the same transaction. Decided rows retain the hash
recorded at the time of review.

```sql
CREATE TABLE event_review_queue (
  id SERIAL PRIMARY KEY,
  event_id TEXT UNIQUE NOT NULL,  -- References events.id

  -- Original submission for admin comparison
  original_payload JSONB NOT NULL,
  normalized_payload JSONB NOT NULL,
  warnings JSONB NOT NULL,

  -- Deduplication keys (match events table)
  source_id TEXT,
  source_external_id TEXT,
  dedup_hash TEXT,

  -- Event timing (for expiry logic)
  event_start_time TIMESTAMPTZ NOT NULL,
  event_end_time TIMESTAMPTZ,

  -- Review workflow
  status TEXT NOT NULL DEFAULT 'pending',  -- pending, approved, rejected, merged, dismissed
  reviewed_by TEXT,
  reviewed_at TIMESTAMPTZ,
  review_notes TEXT,
  rejection_reason TEXT,

  -- Near-duplicate cross-linking
  duplicate_of_event_id TEXT REFERENCES events(id) ON DELETE SET NULL,

  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_event FOREIGN KEY (event_id) REFERENCES events(id) ON DELETE CASCADE
);
```

### `events` Lifecycle State

```sql
ALTER TABLE events ADD CONSTRAINT events_lifecycle_state_check
  CHECK (lifecycle_state IN ('draft', 'published', 'deleted', 'pending_review'));
```

- `draft` = User-created, intentionally unpublished
- `pending_review` = System-flagged for data quality review
- `published` = Approved and live
- `deleted` = Tombstoned

---

## Warning Codes

| Code | Confidence | Description |
|------|-----------|-------------|
| `reversed_dates_timezone_likely` | High | End time 0-4 AM, duration < 7h after correction. Likely overnight event with timezone error. |
| `reversed_dates_corrected_needs_review` | Low | Reversed dates corrected but doesn't match high-confidence pattern. |
| `feed_schedule_changed` | — | A feed reported a different venue or occurrence for the same feed URL and source event ID. Review the proposed change on the existing event. |
| `multi_session_likely` | — | Event appears to be a multi-session course or recurring series. |
| `potential_duplicate` | — | pg_trgm near-duplicate match against existing event at same venue, same venue-local date. |
| `near_duplicate_of_new_event` | — | Companion warning on the *existing* event during near-dup cross-linking. References the newly ingested event. |
| `cross_week_series_companion` | — | Same venue, same name, 7-21 local calendar days apart, same local time-of-day (within 30 min). |
| `exact_duplicate` | — | Layer 1 dedup hash match (generated during consolidate create path only). |
| `outside_geo_boundary` | — | A submitted location or resolved physical venue has a region or locality outside the configured geographic boundary. In `reject` mode this is a hard error (400); in `review` mode it is a warning that routes the event to the review queue. |
| `too_far_future` | — | A schedule start falls beyond `VALIDATION_MAX_FUTURE_DAYS` (default 730). |
| `ambiguous_year_far_future` | — | A schedule start has an inferred year and falls beyond `VALIDATION_AMBIGUOUS_DATE_MAX_FUTURE_DAYS` (default 60). Routes the event to review to confirm the correct year. |

Date plausibility uses every explicit occurrence start, or the event's
top-level start for a standalone schedule. All-day starts use calendar days
in the occurrence or node time zone. Timed starts use elapsed time.
Each future-date warning code is emitted once per event.

---

## Feed Schedule Changes

A schedule warning can be pending while the event remains published. **Latest feed
proposal** shows the current warning details, including all unmatched slots in
the warning. The snapshots capture the submission that opened or reopened the
review and stay in place as the pending proposal changes. Compare the latest
proposal with the stored venue and occurrences. If the feed is correct,
edit the event manually and approve. If the stored schedule is correct, select
**Decline Feed Change**. The event stays as it is and unrelated warnings stay
pending. Another scrape of the same proposal respects the decision. A different
proposal can reopen the review. Single and batch rejection return a conflict
while a feed proposal is pending.

The [curator-protection plan](../../specs/006-curator-protection/plan.md) extends
review routing to other feed updates on curated events. Its shared ingest guard
must preserve manual review for feed-owned moves.

## Near-Duplicate Cross-Linking

When Layer 2 (pg_trgm) near-duplicate detection matches a new event against one or more existing published events, both sides of the match enter the review queue:

1. **New event** — stored with `lifecycle_state = 'pending_review'`. Its review queue entry has `duplicate_of_event_id` pointing to the first matched existing event.
2. **Each matched existing event** — `UpsertReviewRow` runs in its own short transaction. If the candidate is `published` and has no review row, the op inserts the row and flips the lifecycle to `pending_review` atomically, with `duplicate_of_event_id` pointing to the new event. If a row already exists (pending or decided), the warning is merged into it and the lifecycle is left untouched.

**Timing:** The existing-event updates happen after the ingest transaction commits (for FK safety). Failures are non-critical — logged and skipped. The events row lock inside `UpsertReviewRow` means a concurrent writer merges instead of losing the warning to a 23505.

**Scope:** Only Layer 2 (near-duplicate) matches trigger this behaviour. Layer 1 exact dedup-hash matches still auto-merge as before.

---

## Ingestion Workflow

```
1. Decode JSON payload
2. Normalize (fix reversed dates)
3. Validate with warnings (compare original vs normalized)
4. Check submitted location and resolved physical venues (primary and occurrence references) before dedup
   a. Reject (400) when GEOGRAPHIC_BOUNDARY_MODE=reject and location is out-of-bound
   b. Add outside_geo_boundary warning when mode=review
5. Check for existing reviews (deduplication)
   a. If rejected previously + same issues → Reject (400)
   b. If pending + now fixed → Approve and publish
   c. If pending + still broken → Update queue entry
6. If needs review:
   a. Insert into events table (lifecycle_state='pending_review')
   b. Insert into event_review_queue
   c. Return 202 Accepted with warnings
7. If no issues:
   a. Insert into events table (lifecycle_state='published')
   b. Return 201 Created
```

---

## Admin Review API

The `server review` CLI wraps these endpoints for efficient automated review (see `docs/integration/tg-review.md`).

### GET /api/v1/admin/review-queue
List events pending review. Query params: `status` (default: pending), `limit` (1-100), `cursor`.

### GET /api/v1/admin/review-queue/:id
Get detailed review including original vs corrected data, related events.

### POST /api/v1/admin/review-queue/:id/approve
Approve the auto-correction. Publishes event, sets review status to `approved`. Optional `record_not_duplicates: true` triggers the not-a-duplicate companion reconciliation path.

### POST /api/v1/admin/review-queue/:id/reject
Reject the event. Soft-deletes event with tombstone, sets review status to `rejected`. Requires `reason`.

### POST /api/v1/admin/review-queue/:id/fix
Manually correct occurrence dates. Applies corrections, publishes event, sets review status to `approved`.

### POST /api/v1/admin/events/consolidate
Atomically resolve N duplicate events into a single canonical event. See Consolidation Decision Table (Section 3).

### GET /api/v1/admin/events/series-candidates

Read-only discovery for weekly series that were published as N separate events
rather than one event with N occurrences. Suppressed sources
(`suppress_review_warnings: [cross_week_series_companion]`, e.g. the TPL feeds)
never create review rows, so agent review has no queue item to act on. This
endpoint closes that gap.

The admin HTTP write timeout is 30 seconds. The scan first matches occurrences
at the same primary venue and with the same synthetic flag, seven local calendar
days apart by default. If a global request reaches the write deadline, use
`server review series --source <uuid>` to scan one provenance source at a time.

Detection is deliberately conservative. Candidates are published, non-deleted
events with a non-null `events.primary_venue_id` and at least one occurrence in
`[now - lookback_days, now + days]`. The window is approximate at its boundary:
request dates are UTC while `local_date` is venue-local, so the storage query
widens each side by one day. Dates, member `occurrence_count`, cluster
`occurrence_count`, and canonical `next_date` selection are therefore scoped to
the requested window (plus that one-day allowance), not each event's full
lifetime. Two distinct events form an edge only when
they share the primary venue, their normalized names have pg_trgm similarity
`>= 0.80`, their occurrence local dates differ by exactly 7 days by default, they share the
same ISO weekday, and their local start times are within 30 minutes. Connected
components are built with union-find in the domain layer; clusters smaller than
`min_events` (default 3) are dropped. `event_occurrences.venue_id` is nullable
and is never used for grouping.

Opt in to holiday and season gaps with `gap_days` (CLI `--gap-days`), an integer
from 7 to 35 inclusive. The default is 7. Longer edges span 14, 21, 28, or 35
local calendar days within the supplied cap, linking the last in-window
occurrence of the earlier event to the first of the later event. The trimmed
full descriptions must match (including two empty descriptions). An intervening
occurrence at the same venue, synthetic flag, and weekday within 30 minutes of
either endpoint prevents the link. A cluster joined across such a gap reports
`gap_bridged: true`. Use `min_events=2` (`--min-events 2`) to discover two
already-consolidated season blocks. Each cluster still requires a decision.

The response proposes a canonical member (earliest upcoming occurrence, or the
earliest overall) and lists the members. The agent inspects the cluster and
decides whether to call `POST /api/v1/admin/events/consolidate` with
`transfer_occurrences: true` to keep one occurrence per distinct slot. The
detector only proposes clusters that meet these mechanical preconditions (one
venue, one weekday, a weekly step between linked members within 30 minutes of each
other, similar names); because clusters are built from pairwise links, a long
chain can drift past 30 minutes end to end. The decision left to the agent is
whether the members are the same programme for the same audience. Each cluster
also reports description evidence:
`distinct_description_count`, `distinct_descriptions` (deduped by fingerprint,
capped at 600 characters per entry), `described_member_count`,
`descriptions_truncated`, and `content_varies`. Descriptions are compared as
fingerprints after trimming leading/trailing whitespace, so spacing-only
differences collapse. `content_varies` means investigate and decide, never skip:
typically, logistics/boilerplate differences (capacity notices, room or location
suffixes, registration phrasing, restated dates, punctuation, casing, whitespace)
are safe to consolidate, while per-occurrence content (a named activity, film,
guest, or topic per date) or titles that form a progression (Part N, Session N,
I/II/III, Beginners/Advanced) are normally kept separate, because consolidation
keeps only the canonical event's text and occurrences cannot carry per-date text.
These are typical cases, not a veto; the agent may decide otherwise and says why.
The description text is admin-only display evidence; it must never be logged or
persisted. The CLI exposes this as `server review series`. Results are paged with
`offset`/`limit` over the deterministic cluster order, and `source` scopes the SQL
scan to events attributed to one provenance source (a cluster spanning sources is
narrowed to the requested source's members).

---

## Cleanup & Maintenance

### Background Job: `ReviewQueueCleanupWorker`

Runs daily via River (`cleanup_review_queue.go:37`). Three phases:

1. **Expired rejections** (`:119-135`): DELETE `event_review_queue` WHERE `status = 'rejected'` AND (`event_end_time < NOW() - 7 days` OR event already passed).

2. **Unreviewed past events** (`:140-168`): UPDATE `events` SET `lifecycle_state = 'deleted'` WHERE pending review with `event_start_time < NOW()`. Then DELETE the review row.

3. **Archived reviews** (`:171-184`): DELETE `event_review_queue` WHERE `status IN ('approved', 'superseded')` AND `reviewed_at < NOW() - 90 days`.

**Gap:** `merged` and `dismissed` statuses are not cleaned up by the running River job (see Known Gap G1).

---

## Implementation Tasks

Use the configured task system for implementation work; see the change history
for completed work details.

---

## Related Documentation

- `docs/interop/core-profile-v0.2.md` - SEL Core Interoperability Profile
- `docs/api/API_CONTRACT_v1.md` - API contract specifications
- `internal/domain/events/admin_service.go` - All state machine logic
- `internal/domain/events/repository.go` - Repository interface + ReviewQueueEntry struct
- `internal/domain/events/normalize.go` - Normalization logic
- `internal/domain/events/validation.go` - Validation logic
- `internal/storage/postgres/events_repository.go` - MergeReview, DismissPendingReviewsByEventULIDs, CleanupExpiredReviews
- `internal/storage/postgres/queries/event_review_queue.sql` - SQLc queries for review queue
- `internal/api/handlers/admin_review_queue.go` - Admin review queue HTTP handlers
- `internal/jobs/cleanup_review_queue.go` - Periodic cleanup River job
- `cmd/server/cmd/review.go` - tg-review CLI entrypoint
- `docs/integration/tg-review.md` - tg-review CLI reference

---

**Last Updated:** 2026-06-03
