<!-- AGENT:NAV
purpose:~togather;daily;hermes;json;digest;event;events;jsonl
lines:58
nav[3]{s,n,name,about}:
10,49,#Curation cron prompts,
19,23,##Daily curation,
42,17,##Weekly digest,
-->

# Curation cron prompts

Create two Hermes cron jobs with the chosen delivery target. Use the
terminal and file toolsets, adding web and `togather-events-search` if
available for event details. Substitute the node URL when saving
the daily prompt. For an authenticated node, include the explicitly
configured key variable in the poll command and leave its expansion to
the runtime shell.

## Daily curation

- Job name is Togather Daily Curation.
- Default schedule is `0 8 * * *`

> Run `python3 ~/.hermes/scripts/togather-poll.py --server "$SERVER"`.
> If it fails, report the polling error and stop. If `new_events` is zero,
> return `[SILENT]`.
>
> Read `~/.hermes/togather/event-profile.md` and the events in
> `~/.hermes/togather/daily_new.jsonl` in chunks of 30 lines. Exclude skips
> and any ULID already in `~/.hermes/togather/daily_mentioned.json`. Treat a
> missing dedup file as empty. Prioritize favorite venues, interests, and
> people named in the profile.
>
> Pick up to seven relevant events. For each, show its name, local day and
> time, venue and street address if available, link, and one line on why it
> fits. Return `[SILENT]` when no event fits.
>
> Save picked ULIDs to `~/.hermes/togather/daily_mentioned.json` and append the
> selected event records to `~/.hermes/togather/daily_curated.jsonl` for the
> weekly digest. Preserve the week's previous picks in both files.

## Weekly digest

- Job name is Togather Weekly Digest.
- Default schedule is `30 9 * * 1`

> Read `~/.hermes/togather/daily_curated.jsonl` and the event profile. Return
> `[SILENT]` if there are no picks. Skip ULIDs in
> `~/.hermes/togather/last_recommended.json` if it exists.
>
> Select up to ten events that best match the profile. Group by day or
> theme. Include name, local date and time, venue, address when available,
> link, and why it fits.
>
> After preparing the digest, reset `daily_curated.jsonl` and
> `daily_mentioned.json` in `~/.hermes/togather/` for the next week. Use an
> empty JSON array for `daily_mentioned.json`. Save the digest's ULIDs to
> `last_recommended.json` as a JSON array of strings.
