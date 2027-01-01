# Registration links and withheld access details

For direct Tier 0 JSON-LD listings with missing offers, use
`selectors.jsonld_details` when a same-origin detail page contains exactly one
matching JSON-LD event and a stable public registration link. Choose a
`max_pages` budget based on measured listing coverage. Verify the offer URL
and unchanged listing identity in the dry run. See
[registration links from Tier 0 event pages](../../../docs/integration/scraper.md#registration-links-from-tier-0-event-pages).

For feeds that explicitly withhold a physical venue until registration, verify
the public city and registration link during dry-run review. The
[withheld-venue ingest guidance](../../../docs/integration/building-scrapers.md#venues-available-after-registration)
describes the fields an extraction method must supply. Keep RSVP pages separate
from any public online attendance URL.

For Tier 0 events that explicitly advertise online-only attendance and require
registration for access details, check the matching detail page for both the
publisher's attendance notice and its public registration link. Use the
[online attendance settings](../../../docs/integration/scraper.md#online-attendance-from-tier-0-event-pages).
In mixed feeds, inspect offline and hybrid events as controls. Verify that the
result retains the listing identity, publishes the registration offer, and omits
location while access details are withheld.
