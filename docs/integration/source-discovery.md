<!-- AGENT:NAV
purpose:node;discovery;maintenance;repair;inventory;ledger;platform;draft
lines:146
nav[5]{s,n,name,about}:
12,135,#Discover and maintain source feeds,~node;sources;url;source;feed
25,44,##Inventory,admin;api;sources;latest;failures
69,42,##Save and resume a batch,ledger;record;feed;priority;revisit
111,31,##Reuse a platform recipe,bibliocommons;wordpress;tockify;ics;validate
142,5,##Test the helper,unittest;python;validation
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

For example, with node credentials already loaded into the environment:

```bash
umask 077
state_dir=tmp/source-discovery/toronto-staging
mkdir -p "$state_dir"
admin_token=$(curl --fail --silent --show-error -X POST \
  -H "Authorization: Bearer $TOGATHER_ADMIN_API_KEY" \
  "$TOGATHER_BASE_URL/api/v1/auth/token" | jq -er '.token')
curl --fail --silent --show-error -H "Authorization: Bearer $admin_token" \
  "$TOGATHER_BASE_URL/api/v1/admin/scraper/sources" > "$state_dir/sources.json"
unset admin_token
```

Use the local YAML for secondary URLs and sitemaps. If the deployed configuration
differs, supply a current YAML snapshot for that node. A DB export can write to
an empty temporary directory via `server scrape export --sources <directory>`.
Use the JSON source list to override matching YAML feed statuses. Omit
`--node-inventory` when working offline, or omit both inventory flags for an
empty node.

```bash
helper=skills/discover-sources/scripts/discovery.py
python3 "$helper" report "$state_dir/ledger.json" \
  --inventory configs/sources --node-inventory "$state_dir/sources.json"
```

For a repair, run `server scrape failures --source <name> --json` against the
same node. If a source fix is underway in another branch or session, skip it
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
`validated` once a dry run succeeds, or `blocked`, `seasonal`, or
`dismissed` with a reason. A `seasonal` candidate needs a `revisit` date
(`YYYY-MM-DD`). Give a `blocked` candidate a date when a retry makes sense.
Record a repair as an entry in `repairs` with the existing config `name`,
`status` (`drafted`, `deferred`, or `verified`), and evidence in `notes`.
Include `last_run_started_at` from the report and a `revisit` date if needed.
The report retains repair history by config name and attaches the previous
outcome to each current failure. It ranks candidates by priority and marks
configured feeds, disabled feeds needing triage, and due revisits.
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

## Test the helper

```bash
python3 -B -m unittest discover -s skills/discover-sources/scripts -v
```
