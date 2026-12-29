# Scraper regression fixtures

The five `example.org` scenarios use synthetic responses. The source-named
scenarios below use reduced slices of public responses captured on
December 29, 2026. Each copies the corresponding repository source YAML as
it existed at capture time. The request manifests record which public URLs
were fetched. The replay clock preserves the reference time for relative
dates, calendar horizons, and past-event filtering.

| Source | Path covered |
| --- | --- |
| Art Museum at the University of Toronto | CSS dates and past-event filtering |
| Burdock Brewery | Showpass REST field mapping and pagination |
| Comedy Bar | CSS date extraction from a ticket URL and show time from the card |
| Gardiner Museum | CSS text and date selectors, including ongoing exhibitions |
| High Park Nature Centre | WordPress listing with JSON-LD events |
| Repair Café Toronto | Published iCalendar feed and its configured horizon |
| The Rex | CSS date, start-time and end-time selectors across a year boundary |
| Toronto Railway Museum | JSON-LD listing with an event-detail request |

The live captures retain the HTML fragments, API fields, and calendar entries
needed by the cases. They omit full page chrome, scripts unrelated to
extraction, and unrelated response headers. See the
[verification guide](../../../../docs/contributors/agent-guides/verification.md#offline-scraper-regression-corpus)
for replay and snapshot update commands.
