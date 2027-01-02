# Scraper regression fixtures

The replay clock preserves the reference time for relative dates, calendar
horizons, and past-event filtering. The `example.org` cases use synthetic
responses. The source cases copy their repository source YAML and use the
response types listed below.

| Source | Response type | Path covered |
| --- | --- | --- |
| Art Museum at the University of Toronto | Reduced public capture | CSS dates and past-event filtering |
| BSMT254 | Synthetic HTML matching source layout | Strict detail start overrides stale listing time, with warning for missing start |
| Burdock Brewery | Reduced public capture | Showpass REST field mapping and pagination |
| Comedy Bar | Reduced public capture | CSS date extraction from a ticket URL and show time from the card |
| Gardiner Museum | Reduced public capture | CSS text and date selectors, including ongoing exhibitions |
| High Park Nature Centre | Reduced public capture | WordPress listing with JSON-LD events |
| Music Toronto | Synthetic HTML matching source layout | Tier 1 listing dates and inline detail venue, with canonical source provenance and URL identity |
| Repair Café Toronto | Reduced public capture | Published iCalendar feed and its configured horizon |
| The Rex | Reduced public capture | CSS date, start-time and end-time selectors across a year boundary |
| Toronto Public Library | Synthetic RSS matching source format | Retry a transient page failure and replay the complete feed through the empty terminating page |
| Toronto Railway Museum | Reduced public capture | JSON-LD listing with an event-detail request |
| Young People's Theatre | Synthetic HTML matching source layout | Public calendar performances across a year boundary, excluding school performances, with program title recovery and deduplication |

The `ago-detail-dates` case uses synthetic gallery pages based on the AGO date
repair. It replays the shared detail-page HTTP extraction using a Tier 1 listing
fixture. The live AGO listing uses Tier 2 and requires a separate browser dry run.
The request manifest verifies that already dated listings need no detail request.
The detail HTML models AGO's ticket rows, with a machine-readable date and
a displayed time range for each session. The snapshot covers one recovered
date, multiple timed sessions, and listings whose detail page has no complete
date, is unavailable, or contains multiple event containers. One session
omits its time to verify that a time from another row cannot fill the gap.
Recovered events retain the listing title and source identity.

The December 29, 2026 captures retain the HTML fragments, API fields, and
calendar entries needed by the cases. They omit full page chrome, scripts
unrelated to extraction, and unrelated response headers. Request manifests
record the public URLs. See the
[verification guide](../../../../docs/contributors/agent-guides/verification.md#offline-scraper-regression-corpus)
for replay and snapshot update commands.
