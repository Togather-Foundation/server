# Source Ingest Policy

**Status:** Draft, not yet implemented
**Date:** 2026-12-03
**Scope:** scraper ingest, review queue, ICS mapping

## Why

On 2026-12-03 the staging review queue held 1,055 warned events, the oldest three
weeks old. One Tockify calendar produced 234 of them in a single run: 20 recurring
shows, roughly 49 weekly dates each, with starts running to December 2027. The
queue reviews events one at a time; the source publishes programmes. That mismatch
is the cost.

Measured on the catch-up pass:

- 1,035 events approved; 185 start more than 120 days out, 124 more than 180, 7
  more than 365.
- 349 events came from the Tockify feed; 149 of those start more than 120 days
  out.
- 294 series candidates exist in the 90-day window after the approvals.
- One config (`absolute-comedy`) covers Toronto and Ottawa; 21 Ottawa events
  reached a Toronto queue.

Suppression of `cross_week_series_companion` removes the warning noise but not the
volume, the horizon, or the work of consolidating series later.

## Principles

1. Decide at the source run, not per event.
2. Ingest the horizon that is useful for a rolling feed; the next run re-supplies
   the rest.
3. Keep a series a series when the source provides one.
4. Suppress shape and quality noise, never integrity signals (duplicates,
   geography, date plausibility).
5. Every policy is per-source configuration with a conservative default.

## Mechanism 1: Per-source ingest horizon

Add `horizon_days` to the source config, default 120, `0` disables. Apply it to
every event start, not only RRULE expansion.

The current gap is precise: `ICS_HORIZON_DAYS` (default 90) gates RRULE expansion,
but a feed that lists each occurrence as a discrete `VEVENT` bypasses it entirely.
`VALIDATION_MAX_FUTURE_DAYS` is 730, so `too_far_future` does not fire either. The
13-month Tockify dump was therefore valid by every existing rule.

Truncation is lossless for rolling calendars: the next scrape re-publishes the
later dates. It is lossy for annual or festival sources whose only listing is a
date many months out, which is why the default is overridable per source and `0`
is available.

Where it lands:

- `internal/ical/mapper.go` — the discrete-event path and the RRULE-failure
  fallback, using the existing `MapperOptions.HorizonDays`.
- `internal/scraper/ics.go` — pass the source value, falling back to the global
  ICS default.
- `internal/domain/scraper/source.go` plus a `scraper_sources` migration and
  `scrape sync` plumbing.
- `docs/integration/scraper.md` and `docs/integration/ics-feeds.md`.

## Mechanism 2: Run gate

Judge the run, not the events. After a run completes, compare `events_new` with
the source's trailing median over its last ten completed runs (ignore zero and
failed runs). Quarantine the run when it exceeds `anomaly_factor` (default 4) times
the median, or an absolute `hard_cap` (default 200). A new source with fewer than
three baselines is held on probation.

A quarantined run publishes nothing. It appears as one operator card — sample the
events, accept the run, or reject it. Accept publishes with normal validation;
reject marks the run rejected. The decision and counts are recorded on the run.

`scraper_runs` already stores `source_name`, `events_found`, `events_new`,
`events_dup`, `events_failed`, status and metadata, so the baseline needs no new
event table. The status check needs a `quarantined` value, and the operator
surface needs the one-card view.

This is the same move as sender reputation in spam filtering: one bad run is one
decision, whether it came from a broken selector or a season dump.

## Mechanism 3: Series-preserving ingest

For feeds that provide an RRULE, stop expanding one master into N independent
events. The pipeline already builds `RecurrenceInput` and upserts an
`event_series` row; it then discards the series shape and inserts every
occurrence as its own event. Storing one series event with N occurrences is the
model the rest of the system already expects.

For feeds that list discrete occurrences (Tockify and similar), collapse only
when name, venue, weekday, start time and description are identical. Do not
collapse when the description names a different performer, film or topic — those
are genuinely different programmes, and merging them erases the reason to choose
a week.

This is the largest change and the one most likely to be wrong in edge cases.
Treat it as a design spike before implementation.

## Explicit non-goals

- Suppressing duplicate, geography or date-plausibility warnings. Those are
  integrity signals and remain non-suppressible.
- Auto-merging events on name similarity alone.
- Trusting an ingest payload to suppress its own integrity warnings.
- Turning the review pass off as a mitigation. The three-week pile-up happened
  because the pass was off, not because the queue was unmanageable.

## Rollout

1. Horizon (small, reversible, removes the far-future share).
2. Run gate (needs a quarantine state and one operator surface).
3. Series preservation (design spike, then implementation).
4. Hygiene: HTML-entity decoding in extracted names, and a per-source locality
   allowlist for configs that span cities.

## Open questions

- Does quarantine live on the run (`scraper_runs.status`) or on a review row?
  The run is the cheaper surface; the review row is where operators already look.
- Should probation be one run or N runs for a new source?
- Are policy presets (calendar, venue, festival, library) worth the extra
  concept, or is per-source configuration enough?
