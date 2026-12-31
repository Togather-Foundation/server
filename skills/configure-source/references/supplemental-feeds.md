# Supplemental feeds

When two publisher feeds describe the same events, check whether the primary
listing has stable event records and identity while a supported secondary feed
supplies missing fields. Keep both in one primary source config with an `enrich`
block; do not create a second source config merely to obtain supplemental fields.
Choose stable, unique keys on both feeds and verify they match exactly (including
case, query strings and trailing slashes). Configure only fields whose values
the secondary feed authoritatively supplies. Set `required_fields` for data
needed to pass validation, and use `same_local_date: true` when both feeds must
refer to the same local event date. Dry-run and inspect match, ambiguous match,
fallback and invalid-record warnings, and confirm source URL/event ID still come
from the primary listing. See the [supplemental feed guide](../../../docs/integration/scraper.md#enriching-a-primary-source-from-a-supplemental-feed)
for supported YAML fields and limits.
