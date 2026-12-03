---
name: togather-events-search
description: Search events from a Togather SEL instance — query the public API with domain, keyword, node locality, date, or coordinate-radius filters. Use when looking for events in a specific area or when the user asks "what's happening" and has a Togather instance configured.
license: MIT
metadata:
  author: togather-foundation
  version: "2.0"
  hermes:
    tags: [togather, events, search, discovery, api]
    category: productivity
    related_skills: [togather-events-install]
---
<!-- AGENT:NAV
purpose:~events;togather;node;api;date;event;filters;radius
lines:63
nav[3]{s,n,name,about}:
22,42,#Search Togather events,~node;events;api;event;read
38,16,##Choose filters,~event;near;node;venue;check
54,10,##Get details and report results,~mcp;details;events;results;affect
-->

# Search Togather events

Use the configured `TOGATHER_BASE_URL` or ask for the user's node URL.
Public reads work anonymously. Start with the requested dates and filters.
When unspecified, use today, all domains, and a page size of 50.

```bash
curl -sS -i "$TOGATHER_BASE_URL/api/v1/events?startDate=$(date +%Y-%m-%d)&limit=50"
```

Read the HTTP status and headers first, then parse the JSON body. On success,
read `items` and pass `next_cursor` as `after` when another page is needed.
On `429`, wait the seconds in `Retry-After`. On other errors, read the
problem body. Check the response's `warnings` for filters the node ignored.
The node's `/api/docs` and `/api/v1/openapi.json` cover supported parameters.

## Choose filters

| Need | Parameters and behavior |
|---|---|
| Dates | `startDate`, `endDate` (inclusive), formatted as YYYY-MM-DD |
| Words in an event | `q` requires every term as a whole word across name and description, in any order. `keywords` matches exact tags from a comma-separated list. |
| Category | `domain` takes one value, such as `arts` or `community`. |
| Node locality | `city` and `region` check the node's configured boundary. For an individual municipality or neighborhood, inspect event addresses or use proximity. |
| Near coordinates | Send both `near_lat` and `near_lon` in WGS84 and optionally `radius` in km (default 10, maximum 100 on standard config). Check support in the node's spec before relying on this filter. |

For proximity, the same occurrence must match the date and radius. Use its
venue, falling back to the primary venue if no occurrence venue is set.
Missing coordinates can exclude events. Results are chronological and include no distance field.
For family picks, query broadly and verify age guidance against event
descriptions instead of relying solely on keyword matches.

## Get details and report results

Use `GET /api/v1/events/{ulid}` for event details. If MCP is enabled, connect a
Streamable HTTP client to `/mcp` and call `events` anonymously. Read
`structuredContent` or parse the JSON text in `content`. List entries are compact.
Pass `id` to MCP or use REST detail for the description when available.

Give the source and a few relevant picks with name, local date/time, venue,
link, and what matches the request. State any limits that affect the results,
such as missing location coverage for a radius query.
