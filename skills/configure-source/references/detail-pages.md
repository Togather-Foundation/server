# Event detail pages

If primary event pages expose details absent from listing cards, use
`selectors.detail_pages` when its same-origin selectors can express the page.
Preserve existing source event IDs when repairing a source. For a new source,
extract a stable ID from the primary event URL when the publisher exposes one.
Verify that detail-page failures drop the affected listing in the dry run.
For a venue published in the event detail HTML, omit `venue.link` and apply the
venue selectors directly to that page. Omit the nested detail `selectors` to
keep the listing dates when the detail page supplies only the venue. For inline
and linked venues, verify the address fields and geographic boundary against
the publisher. Check listing coverage, including off-site events. See [venues on event detail pages](../../../docs/integration/scraper.md#venues-on-event-detail-pages).

Use [detail date recovery](../../../docs/integration/scraper.md#dates-from-listing-detail-pages) to recover dates only for
undated listing groups. Scope the detail selectors to one event container and
validate the recovered sessions against the publisher. For a Tier 2 source,
check the actual source with a browser dry run. An
[HTTP surrogate replay case](../../../internal/scraper/testdata/regression/ago-detail-dates)
can exercise the shared detail selection, merge, and failure handling.

For detail pages that group public performances into month and day cells, use
[`selectors.detail_pages.calendar`](../../../docs/integration/scraper.md#performance-calendars-on-event-detail-pages)
when the page gives enough date and year evidence. Compare occurrence counts
with the publisher, including days with multiple performances.
A linked program index can use existing Tier 1 pagination. See
[Discovering programs from a linked index](../../../docs/integration/scraper.md#discovering-programs-from-a-linked-index)
for selecting program links and filling missing titles from their detail pages.
