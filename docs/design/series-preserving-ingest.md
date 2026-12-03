# Series-preserving ingest for RRULE feeds

Design spike for `t_afce7587` · 2026-12-03

## Recommendation

Pilot one public event with materialized occurrences for RRULE masters whose
dates share the same programme. Keep the expanded path for discrete VEVENTs and
for masters whose date-specific content cannot survive grouping. Use the
existing event row as the public identity and the existing `event_series` row
for recurrence metadata. Deliver date selection and a reversible reconciliation
before enabling grouped writes for any existing feed.

## Current pipeline

| Stage | Current behavior and code |
| --- | --- |
| Extract and expand | `Scraper.scrapeICS` calls `ICSExtractor.Extract`. `ParseWithEventFilter` and `parseVEvent` parse the feed, applying source exclusions when configured. `MapToEventInputs` calls `ExpandRRule` with EXDATE and RDATE, applies RECURRENCE-ID overrides, and calls `mapSingleEvent` for each surviving date. The mapper attaches a shared `RecurrenceInput` with `ExternalKey = sourceName + ":" + masterUID` and assigns each input a `Source.EventID` of the master UID plus its output start time. A failed RRULE expansion falls back to the master as a single event. [Extraction](../../internal/scraper/ics.go#L45) · [Parse](../../internal/ical/parse.go#L87) · [Mapper](../../internal/ical/mapper.go#L83) · [Expansion](../../internal/ical/rrule.go#L39) |
| Submit and persist | `IngestClient.SubmitBatch` sends the expanded inputs through `EventsHandler.CreateBatch` and `BatchIngestionWorker.Work` to `IngestService.Ingest`. `EventInput.UnmarshalJSON` preserves `recurrence` on the wire. `createEventCore` checks `FindByFeedEventID` early, then on the create path calls `EventRepository.UpsertEventSeries`, sets `events.series_id`, and creates the event. `createOccurrencesWithRepo` calls `EventRepository.CreateOccurrence` for the input's root dates or explicit `Occurrences` array. Each expanded ICS input follows the root-date path. A feed-ID hit can return before both the series upsert and occurrence writes. [Batch](../../internal/api/handlers/events.go#L914) · [Worker](../../internal/jobs/workers.go#L865) · [Decode](../../internal/domain/events/unmarshal.go) · [Create](../../internal/domain/events/create_event_core.go#L78) · [Occurrences](../../internal/domain/events/ingest.go#L172) · [Series upsert](../../internal/storage/postgres/events_repository.go#L1538) |
| Read | `EventsHandler.List` renders one summary per event using the earliest occurrence that matched the list query. `EventsHandler.Get` renders the event and all its materialized occurrences as `subEvent`; their current IDs point to admin routes. Both use `schema.ScheduleFromRecurrence` for `eventSchedule`. The schedule is a projection of the rule and the sub-events are concrete dates. `ICSHandler.FeedHandler` uses the list projection, so the calendar feed can currently receive only one occurrence per event. `ICSHandler.SingleEventHandler` loads full detail. [List query](../../internal/storage/postgres/events_repository.go#L82) · [List handler](../../internal/api/handlers/events.go#L119) · [Detail handler](../../internal/api/handlers/events.go#L363) · [Schedule projection](../../internal/jsonld/schema/recurrence.go#L14) · [Calendar handlers](../../internal/api/handlers/ics.go#L28) |
| Consolidate | `AdminService.FindSeriesCandidates` calls `EventRepository.ListSeriesCandidatePairs` and `BuildSeriesCandidates` to find likely matches. `AdminHandler.ConsolidateEvents` calls `AdminService.Consolidate`. Its `consolidateRetireEvents` copies occurrence fields when requested, checks for overlaps, deletes the old occurrence rows, writes tombstones pointing to the canonical event and dismisses pending reviews. The code does not record a date-level legacy alias or a reversible migration journal. `FindByFeedEventID` can still match a retired event through its source attribution. [Candidates](../../internal/domain/events/series_candidates.go#L179) · [Consolidation](../../internal/domain/events/admin_service.go#L1604) · [Retirement](../../internal/domain/events/admin_service.go#L1877) · [Feed lookup](../../internal/storage/postgres/events_repository.go#L1018) |

## Proposed write model

Use one `events` row per eligible master, with a stable public ULID and a
foreign key to `event_series`. Store the RRULE, EXDATE, RDATE and timezone on
`event_series` as today, and retain the source DTSTART and value type for
faithful calendar export. Store the actual dates in `event_occurrences` so
filters, edits and exports can use the same dates without expanding rules at read
time. The existing `EventInput.Occurrences` path covers dates, zones, all-day
markers, doors and venue/virtual overrides. Date-specific offers are stored on
occurrence rows, but the ingest input currently takes those offers from the
event. [Input and validation](../../internal/domain/events/validation.go#L146) · [Occurrence storage](../../internal/storage/postgres/migrations/000001_core.up.sql#L244)

Use the normalized feed URL, master UID and synthetic scope as the stable
series identity. Use the original recurrence slot (RECURRENCE-ID for an
override), including its civil date/time semantics, as the child identity. A
reschedule updates the existing child and keeps its UUID. The existing
source-name key and emitted-start keys remain legacy identifiers for matching
during migration. Keep the incoming recurrence and date provenance in
PostgreSQL, including the evidence for added, moved and excluded slots.
`event_sources` allows only one attribution per event, source and URL, so
copying every legacy source row onto the canonical event would collide. Retain
those rows on the legacy events and record occurrence identity and payload
history separately. [Feed identity](../integration/scraper.md#event-identity-feed-url-sourceeventid) · [Source attribution schema](../../internal/storage/postgres/migrations/000002_provenance.up.sql#L44)

Add a dedicated authenticated scraper ingest operation to resolve master and
child keys, validate every proposed occurrence, and upsert the series metadata
and materialized dates in a transaction scoped to one master. The existing
feed-ID duplicate path cannot append dates, and the existing date-based event
dedup hash cannot identify a rolling series. Give matching logic enough context
to distinguish dates already represented by this master from collisions with
other events. Preserve geography, date-plausibility and duplicate checks, and
respect curator decisions. Explicit cancellations and exceptions can change a
stored date after validation. An incomplete, failed or capped scrape does not
establish that a missing date was cancelled. If a grouped master later diverges,
hold its proposed changes for operator review until it can be split safely.

## Selecting a date

Keep list and detail resources under `/api/v1/events`. A list result uses the
first date matching the query's time and location filters, and carries that
date's occurrence identifier so a client can preselect it. Detail lists
materialized dates in `subEvent`, with start, end, timezone, venue or virtual
location, status and booking information for the selected date. Give each date
a public link such as
`/api/v1/events/{seriesUlid}?occurrence={occurrenceId}`. The link returns the
series with that date selected, and rejects an identifier outside that event.
Clients can build a date picker from `subEvent`; they do not need to apply the
RRULE to find a date. Add the public link alongside the existing admin-oriented
`subEvent.@id` while the admin client still uses that ID to edit occurrences.

Retired public event URLs continue to return the existing tombstone response.
Keep `sel:supersededBy` pointing at the canonical event and add a date-selection
link from the alias when the original slot can be identified. The
default ICS feed must enumerate every matching occurrence for each returned
series while respecting the date/location filters and preserving exported UIDs
for migrated dates. The serializer derives UIDs from the event ULID and an
occurrence ID when one is available. The old list-based feed and single-event
export can therefore emit different UIDs for the same date. Journal both old
UIDs. Preserve the feed UID in the feed and the detail UID on date-specific
exports and legacy detail links. Compare exports before switching a source to
grouped writes so subscribers do not receive a second copy of a migrated date.
A date-specific ICS export lets a reader add one selected date. Emit an RRULE in opt-in exports only when the original DTSTART, rule
limits, exception semantics and timezone can be reproduced. The current
`serializeEventsCore` seeds the rule from the first available occurrence, which
can change a COUNT-limited schedule after the original start rolls out of the
window. [Public schema](../api/openapi.yaml#L6035) · [ICS serializer](../../internal/ical/serialize.go#L73)

## Reconciliation and rollback

1. Preview candidates by feed and master UID using existing recurrence links and
   source identities. Check the source evidence for each slot and run the same
   eligibility tests used for new masters. Require an unambiguous canonical
   event and a one-to-one mapping for dates, including any dates already
   consolidated. Skip conflicting claims and active reviews.
2. Prefer an existing public ULID as the canonical event and record the choice.
   Lock the write set, recheck eligibility and journal each legacy event ID,
   occurrence UUID, slot, provenance reference, prior state, version and legacy
   calendar UIDs. Reparent
   the existing occurrence wherever safe to preserve its identity. If an
   operator has already consolidated a date, only adopt an existing target
   after checking the original evidence. Write the old-link alias and
   tombstone, provenance mapping and change-feed updates in the same
   transaction. Preserve the original event and attribution rows. Update the
   canonical event revision when dates change so consumers of the event change
   feed learn about occurrence-only updates.
3. Uniquely key the reconciliation by feed/master and recurrence slot. On
   retry the same mapping is a no-op. Conflicting mappings, a changed version
   or a missing legacy row abort that master's transaction and surface the
   conflict. Resolve replayed legacy feed IDs through the alias before
   enabling grouped writes, so a later scrape cannot update a tombstone or
   recreate a retired date.
4. Roll back one master at a time. Disable its grouped writer, verify the
   journaled versions, restore the original occurrences, event states and
   routes, and withdraw the migration-owned aliases and tombstones in one
   transaction. Replay newly added slots through the expanded path with
   their stored provenance and emit compensating change-feed entries.
   Hold any intervening curator edits or conflicting merges for explicit
   reconciliation before restoration. Keep the journal in the server's
   backed-up PostgreSQL database through the rollback window.

## When to keep events expanded

| Case | Reason |
| --- | --- |
| Rotating performers, films, activities or topics, or meaningful per-date names, descriptions, artwork or organizers | Shared event fields would erase the information a reader uses to choose a date. |
| Multiple or overlapping venues, or physical/virtual changes across dates | Occurrence rows can store location overrides, but the list prefers the selected date's physical venue when present but can fall back to the parent venue for a virtual-only date. The ICS serializer can also use the parent venue name. Keep these expanded until date-specific display, filters and export agree. |
| Distinct booking URLs, prices or other offer terms | The current occurrence input only applies event-level offer defaults. |
| Unresolved or conflicting exceptions, unstable UIDs, or unsupported recurrence semantics | Keep expansion when dates can still be interpreted safely. EXDATE and RDATE alone are compatible with grouping if the resulting set and all overrides are unambiguous. Test exclusions, added dates, moved instances, duplicate slots, COUNT/UNTIL, date-only values and daylight-saving transitions. |
| Date-specific cancellations without end-to-end status support | Storage has status and cancellation fields for occurrences, but ingest and public rendering must carry them through. The current ICS mapper checks a master’s cancelled status and needs explicit handling for cancelled RECURRENCE-ID overrides. Keep such masters outside the pilot until cancelled overrides and EXDATE additions and removals reconcile with stored dates. |
| Independently curated, reviewed or attributed dates | A shared publication decision can bypass a date's existing restrictions. Keep separate events when provenance, publication state or protected edits cannot be preserved. |

For the pilot, key exceptions by both master UID and original slot. Today
`MapToEventInputs` indexes exceptions by timestamp alone, so two masters with
exceptions on the same instant can collide. Reject ambiguous input before
grouping and retain its source evidence. Enforce horizon and occurrence caps on
the server, and use the authenticated source's identity for grouping, to keep
untrusted calendars from expanding without bounds or modifying another feed's
series.

## Rollout

1. Add date selection and verify list filters, detail, calendar exports and
   change-feed consumers with existing multi-occurrence events.
2. Compare grouped and expanded inputs in preview for an opt-in feed. Require
   parity of published dates, venues, selected-date links, validation outcomes
   and provenance. Verify that concurrent replay writes one row per slot and
   that incomplete feeds cannot remove dates.
3. Migrate a small set of eligible masters after verifying clean preview
   results and a rollback rehearsal. Compare date coverage and legacy link
   behavior, then expand by source only when conflicts and curator edits
   surface correctly. Use programme and occurrence counts to measure review
   volume and detect unexpected date changes.
