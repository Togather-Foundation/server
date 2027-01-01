<!-- AGENT:NAV
purpose:node;discovery;maintenance;repair;inventory;ledger;platform;draft
lines:209
nav[6]{s,n,name,about}:
13,197,#Discover and maintain source feeds,~node;sources;state;dir;source
26,74,##Inventory,admin;api;sources;latest;failures
100,48,##Save and resume a batch,ledger;record;feed;priority;revisit
148,31,##Reuse a platform recipe,bibliocommons;wordpress;tockify;ics;validate
179,24,##Validate draft quality,dry-run;headless;times;venues;coverage;caps
203,7,##Test the helper,unittest;python;validation
-->

# Discover and maintain source feeds

Run `$discover-sources discover <city, timezone, node>` in Codex or
`/discover-sources discover <city, timezone, node>` in OpenCode. Use `repair` to
investigate existing sources or `maintain` for a daily pass that does both.
Keep the same ledger path between runs. Each node keeps its own history.
[Discovery skill](../../skills/discover-sources/SKILL.md)

The helper uses Python 3.9+, PyYAML, and system IANA timezone data (or Python's
`tzdata` package). The skill uses the session's search tools and existing
Togather scraper CLI. Discovery itself can run with a local inventory. Repair
needs admin access to the target node.

## Inventory

Run from the checkout with the configurations for the target node. For a
connected node, capture the response from `GET /api/v1/admin/scraper/sources`.
It includes enabled and disabled sources and each source's latest run. The
general diagnostics endpoint returns recent runs across sources, so a recent
failure can still appear after the source recovers. Use the per-source
diagnostics to investigate selected failures. The report queues enabled sources
whose latest run failed or had ingest failures. Investigate repeated empty
successful runs using recent history and knowledge of the publisher's schedule. [Scraper diagnostics](scraper.md#server-scrape-failures)

For Toronto staging, use the ignored credentials file from the staging deployment.
Set `deployed_ref` to the revision running on that node. When it is unknown,
use the local revision as the baseline and state that the config snapshot may
drift from the deployed node.

```bash
umask 077
source .agent-keys/staging
state_dir=tmp/source-discovery/toronto-staging
mkdir -p "$state_dir"
mkdir -p "$state_dir/snapshot"
git archive "$deployed_ref" configs/sources | tar -x -C "$state_dir/snapshot"
admin_token=$(curl --fail --silent --show-error -X POST \
  -H "Authorization: Bearer $TOGATHER_ADMIN_API_KEY" \
  "$TOGATHER_BASE_URL/api/v1/auth/token" | jq -er '.token')
curl --fail --silent --show-error -H "Authorization: Bearer $admin_token" \
  "$TOGATHER_BASE_URL/api/v1/admin/scraper/sources" > "$state_dir/sources.json"
```

The source list has summary fields and run status. Use node YAML for secondary
URLs, sitemaps, and selector settings. With access to the node database, use
`server scrape export --sources <empty-directory>` in that node’s environment
to export the active database configs. Keep exports private because they can
contain request headers. The export writes by source name, so duplicate names
can overwrite earlier files. Compare the export with the source list before
choosing a baseline. When working from checkout YAML, record it as a local
baseline and flag any differences you can verify.
Use the JSON source list to override matching YAML feed statuses. Omit
`--node-inventory` when working offline, or omit both inventory flags for an
empty node.

```bash
helper=skills/discover-sources/scripts/discovery.py
python3 "$helper" report "$state_dir/ledger.json" \
  --inventory "$state_dir/snapshot/configs/sources" \
  --node-inventory "$state_dir/sources.json" \
  > "$state_dir/report.json"
```

Generate a compact repair brief with the report, config snapshot, and diagnostics
directory. The helper exchanges the admin key for a node JWT, fetches diagnostics
for selected sources, and saves each response as
`<source-name>.diagnostics.json` in the state directory. Keep these files private;
they can contain source URLs and failure details. A later brief can reuse saved
evidence without another fetch by omitting `--fetch`.

```bash
python3 "$helper" brief "$state_dir/report.json" \
  --configs "$state_dir/snapshot/configs/sources" \
  --diagnostics-dir "$state_dir" --fetch --count 5 --no-tickets
```

The brief shows latest run counts, grouped failures with example URLs, quality
warnings, recent history, config digest, prior ledger notes, and ticket matches.
Use it to decide what is covered, deferred, or needs a repair ticket. See the
[repair pass instructions](../../skills/discover-sources/SKILL.md#cron-repair-pass)
for the full handoff workflow.

If a source fix is underway in another branch or session, skip it
and report who owns it. Validate changes against a temporary copy of its config.
Review and deploy the resulting config through the usual workflow and verify the
next scrape on that node. [Config validation and deployment](scraper.md#agentic-scraping-workflow)

## Save and resume a batch

`record` merges JSON from stdin. Use `searched` for completed queries or
directory lookups and `candidates` for feed observations, and `repairs` for per-source outcomes. Omit collections with no updates. Unknown collection names fail the batch.
Candidate URLs should be the resolved feed URLs once known. Keep listing URLs,
directory URLs, or other supporting observations in `evidence`. For an update,
use the same URL key. The helper matches scheme, host, and path with trailing
slashes ignored and strips query and fragment for comparisons, while keeping the
fetch URL. A fresh observation can refine a listing URL into a feed URL with
the same key. For a validated feed, include an explicit status to update the
fetch URL after testing it. [Feed identity](scraper.md#per-feed-provenance-and-source-identity)

```bash
python3 "$helper" record "$state_dir/ledger.json" <<'JSON'
{
  "searched": ["west district community calendars"],
  "candidates": [
    {
      "url": "https://example.org/calendar/?ical=1",
      "evidence": ["https://example.org/calendar/"],
      "priority": 3,
      "status": "candidate",
      "notes": "Public calendar for an underrepresented district"
    }
  ]
}
JSON
```

Set `priority` from 0 to 3. The usual progression is `candidate` to
`validated` once publisher comparison passes, or `blocked`, `seasonal`, or
`dismissed` with a reason. A `seasonal` candidate needs a `revisit` date
(`YYYY-MM-DD`). Give a `blocked` candidate a date when a retry makes sense.
Record a repair as an entry in `repairs` with the existing config `name`,
`status` (`drafted`, `deferred`, or `verified`), and evidence in `notes`.
Copy the row’s `last_run_started_at` and `evidence` into the entry, and add a
`revisit` date if needed. Evidence includes the URL, run status, error message,
and rejection count. Legacy entries compare run timestamps until re-recorded.
The report retains history by config name. Use `repairs` for the repair budget.
It orders outright failures first, then other failures by descending rejection
count, with names breaking ties. Check individual diagnostics before dispatch
to group shared or transient failures. Unchanged drafts and deferrals stay in
`pending_repairs` until due or until the inventory evidence changes. The report
also ranks discovery candidates by priority and marks configured feeds,
disabled feeds needing triage, and due revisits.
A failed checkpoint write leaves the preceding file available. Run one writer
per ledger.

## Reuse a platform recipe

The same recipe can be rendered for many publishers across nodes. The renderer
writes draft YAML to stdout with `enabled: false`. Set the local source name,
event domain, and IANA timezone for each calendar.

| Recipe | Target |
| --- | --- |
| `ics` | Public iCalendar feed URL |
| `wordpress-tribe` | Confirmed The Events Calendar listing URL |
| `wordpress-mec` | Confirmed Modern Events Calendar listing URL |
| `tockify` | Calendar name from the publisher's embed |
| `bibliocommons` | Library's `/v2/events` URL and a positive `--max-pages` budget |

```bash
python3 "$helper" recipe bibliocommons \
  https://vpl.bibliocommons.com/v2/events \
  --name vancouver-library-calendar --domain education \
  --timezone America/Vancouver --max-pages 4 > "$state_dir/library-draft.yaml"
python3 "$helper" validate "$state_dir/library-draft.yaml" --limit 5
```

Validation invokes the existing scraper in a scratch directory without node
database settings. Use `--server` if the binary lives somewhere other than
`./server`. The page count and sample limit in this example bound the trial. Choose the live cap using the
verified inventory and node timeout. Review publisher terms and permission for
the feed and intended use. For BiblioCommons, use the RSS feed for extraction.
Use [platform profiles](event-platforms.md) to identify extraction patterns,
fallbacks, and per-platform caveats. Keep filters, local policy, credentials,
and the candidate ledger outside shared recipes.

## Validate draft quality

The helper’s exit status reports whether the scraper command ran successfully.
An isolated run can warn that `DATABASE_URL` is missing because run tracking
is disabled. For Tier 2, enable headless extraction explicitly.

```bash
SCRAPER_HEADLESS_ENABLED=true python3 "$helper" validate "$state_dir/draft.yaml"
```

Compare the verbose output against the publisher’s upcoming calendar before
marking a draft validated. Check midnight values for missing times, confirm
venue names and addresses, and compare upcoming coverage and repeated sessions.
A sparse calendar can pass when it matches what the publisher lists. Record
the sample size, expected coverage, and any unresolved quality issues. Compare
the found count with the sample and production caps, including page or URL
limits and truncation warnings. Increase the dry-run limit when a bounded
sample leaves coverage uncertain. [Coverage caps](scraper.md#coverage-caps-and-truncation-warnings)

For each new or repaired draft, run the full
[offline scraper regression corpus](../contributors/agent-guides/verification.md#offline-scraper-regression-corpus).
Add or update a fixture for replayable sources and include the case path,
corpus result, and any coverage gaps in the draft handoff.

## Test the helper

```bash
make test-skill-briefs
```

The target runs both helper suites with Python 3 and PyYAML installed.
