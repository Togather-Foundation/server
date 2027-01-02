# Slow ICS feeds

If an ICS fetch repeatedly times out while awaiting headers and prior runs or
publisher evidence suggest the feed is still viable, ask the worker to try a
higher `request_timeout_seconds` on the draft copy. Use a current server binary
and choose a bounded value based on observed response times, such as 60 seconds
for a feed that sometimes takes just over 30 seconds. Keep the request timeout
below the source job deadline, leaving time for parsing and ingest. That deadline
uses `job_timeout_seconds` when set and the node’s
`SCRAPER_SOURCE_JOB_TIMEOUT_SECONDS` (default 300 seconds) otherwise.

Dry-run the same feed with the draft, then report the previous and tested
timeouts, elapsed time, and whether events were returned. Check normal event
quality before recommending the override. If the feed still times out, record
it as unresolved and investigate publisher feed health. If scheduled runs stop
at the global deadline despite a higher source job timeout, check the running
revision and synced source config. See [ICS source settings](../../../docs/integration/ics-feeds.md#config-fields-for-ics-sources).
