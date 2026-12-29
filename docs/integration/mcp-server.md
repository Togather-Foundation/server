<!-- AGENT:NAV
purpose:~mcp;key;api;tools;json;server;event;http
lines:788
nav[23]{s,n,name,about}:
30,759,#MCP Server Integration,~mcp;key;api;event;tools
34,28,##Overview,~key;mcp;server;tools;api
62,22,##First read from a public node,~node;api;staging;togather;toronto
84,11,##Configuration,~mcp;configuration;http;8080;enabled
95,24,##Running the MCP Server,~mcp;server;http;port;transport
119,35,##Authentication and Rate Limiting,~key;api;tool;developer;tools
154,174,##Tools,~event;events;api;list;public
170,39,###Submitting events with `add_event`,~event;location;name;url;api
209,58,###Public tool results,~event;list;object;count;events
267,7,###Event text search,
274,35,###Event proximity filters,
309,19,###REST-style parameter aliases,
328,10,##Resources,~context;json;sel;openapi;server
338,8,##Prompts,~check;duplicate;event;venue;create
346,15,##Claude Desktop Configuration,~claude;desktop;json;add;application
361,71,##Troubleshooting,~key;api;developer;mcp;cause>Common Issues and Solutions
432,165,##Testing with curl,~mcp;http;json;content;curl
434,140,###HTTP Transport,~mcp;http;json;content;jsonrpc>List available tools;Read context resource;Get a specific event;Initialize MCP capabilities;Call the events tool
574,15,###SSE Transport,~sse;mcp;stream;transport;http
589,8,###stdio Transport,~echo;stdio;test;2024;bash
597,39,##Log Samples,~06t10;2026;error;info;30z
636,46,##Error Codes,~error;found;json;invalid;code
682,107,##Testing Tips,~mcp;method;tools;jsonrpc;params>Verify MCP Server is Running;Monitor Logs;Test Rate Limiting;Test Each Tool;Test Resources;Validate Authentication;Debugging stdio Transport
-->

# MCP Server Integration

This document describes how to connect AI clients to the Togather MCP server.

## Overview

The MCP server exposes the Togather SEL API via tools, resources, and prompts. It supports three transports:

- **stdio**: Claude Desktop or local agent processes
- **SSE**: simple web deployments
- **Streamable HTTP**: production web services (this is what `/mcp` uses on the main server)

The MCP server is available as:

- **Embedded endpoint**: `/mcp` on the main API server (this is the recommended and deployed path — see [Authentication](../interop/core-profile-v0.2.md) for node URLs)
- Standalone binary: `cmd/mcp-server` (for local/stdio setups)

> **Authentication model (read this first):** the server has **no OAuth**. Auth is a
> static API key in an `Authorization: Bearer <key>` header. **The read-only tools are
> public — no key needed.** The six read tools (`events`, `places`, `organizations`,
> `search`, `geocode_address`, `reverse_geocode`) work anonymously, exactly like the
> public REST read endpoints. The key is only required for the write/account tools
> (`add_event`, `api_keys`, `manage_api_key`) and it enables per-agent rate limits and
> usage stats. Account tools always act on the **developer bound to the Bearer key** —
> they cannot be pointed at another developer.
>
> **Register `/mcp` as a *local* MCP server** with a custom header. Do **not** use a
> claude.ai *remote connector* — remote connectors speak only OAuth and cannot send a
> static header, so they will fail with "still unauthorized" (that is expected, not a
> login problem). Get a free key at `/dev/login` (GitHub OAuth, instant) for the write
> tools.

## First read from a public node

Open `/api/docs` on your node for an anonymous read example. The Markdown
version is at `/api/docs.md`. The public Toronto staging node is available for
early alpha testing. It contains real event data whose accuracy is not
guaranteed. Togather has no production server yet.

For example, connect OpenCode to Toronto staging with a remote server entry:

```json
{
  "type": "remote",
  "url": "https://staging.toronto.togather.foundation/mcp",
  "enabled": true
}
```

Call `events` with `{"limit": 1}`. For write and account tools, sign in to
`/dev/login` on that node and create a key. OpenCode can substitute an
environment variable in the `Authorization` header, for example
`Bearer {env:TOGATHER_MCP_API_KEY}`.

## Configuration

Environment variables are shared with the main server configuration, plus MCP-specific settings:

```
MCP_TRANSPORT=stdio|sse|http
PORT=8080
HOST=0.0.0.0
MCP_HTTP_ENABLED=false
```

## Running the MCP Server

### Embedded in the main server (recommended)

Set `MCP_HTTP_ENABLED=true` to expose `/mcp` on the main API server. Read-only tools
are public; write/account tools require an API key and are rate-limited at the agent tier:

```
MCP_HTTP_ENABLED=true
```

### Standalone binary

```
./mcp-server
```

For stdio, run it directly. For SSE/HTTP, set the transport and port:

```
MCP_TRANSPORT=sse PORT=8080 ./mcp-server
MCP_TRANSPORT=http PORT=8080 ./mcp-server
```

## Authentication and Rate Limiting

The **read-only tools are public** — anonymous sessions may call `events`, `places`,
`organizations`, `search`, `geocode_address`, and `reverse_geocode` without an Authorization header.
Anonymous requests are rate-limited at the public tier (IP-keyed).

The **write/account tools** (`add_event`, `api_keys`, `manage_api_key`) require an API
key in the `Authorization` header:

```
Authorization: Bearer <api-key>
```

They are rate-limited at the agent tier from `RateLimitConfig`. Get a key at `/dev/login`
(instant, GitHub OAuth) or by email invitation.

**Account-tool identity.** `api_keys` and `manage_api_key` derive the acting developer
from the Bearer key (`api_keys.developer_id`), never from tool arguments. `developer_id`
is still accepted for backwards compatibility but is optional; if supplied it must match
the key's developer or the call is rejected before anything is read or written. Keys with
no developer binding (CLI/admin keys) cannot use these tools — use the admin API for
admin key management instead. (`add_event` does not use a developer identity.)

Behavior on the wire:

- **Anonymous + read tool** → 200, results returned.
- **Anonymous + write tool** → the request is accepted (HTTP 200) but returns a JSON-RPC
  error: `tool "add_event" requires an API key (...)`. This is a per-tool denial, not an
  HTTP 401 — the server intentionally keeps one endpoint for both surfaces.
- **Invalid key** (present but wrong) → HTTP `401` with `WWW-Authenticate: Bearer`.
- **`tools/list`** shows 6 tools anonymously and all 9 with a valid key.

Every tool also carries MCP tool annotations (`title`, `readOnlyHint`/`destructiveHint`)
so conformant clients know which tools are safe to call without a confirmation prompt.

## Tools

The MCP server provides 9 tools:

| Tool | Auth | Description |
|------|------|-------------|
| `events` | public | List events with filters and pagination, OR get a single event by ULID (if `id` parameter provided). Hides `draft`/`pending_review` (get returns "event not found"). A deleted event that was publicly visible returns its tombstone; a deleted event that was never public also returns "event not found" (404-equivalent) with no tombstone. |
| `search` | public | Cross-entity search across events/places/orgs. Event results hide `draft`/`pending_review`. |
| `places` | public | List places with filters and pagination, OR get a single place by ULID (if `id` parameter provided) |
| `organizations` | public | List organizations with filters, OR get a single organization by ULID (if `id` parameter provided) |
| `geocode_address` | public | Geocode an address or place name to coordinates |
| `reverse_geocode` | public | Reverse geocode coordinates to a human-readable address |
| `add_event` | **API key** | Create an event from JSON-LD (requires API key) |
| `api_keys` | **API key** | List API keys and usage statistics for the developer bound to the Bearer key |
| `manage_api_key` | **API key** | Create or revoke API keys for the developer bound to the Bearer key |

### Submitting events with `add_event`

Pass a Schema.org event in the `event` argument. The node publishes the
[`EventInput` schema](../api/openapi.yaml) at `/api/v1/openapi.json` under
`components.schemas.EventInput`.

```json
{
  "event": {
    "name": "Community repair workshop",
    "description": "Volunteers help neighbours repair common household items.",
    "startDate": "2027-02-20",
    "location": {
      "name": "Community Centre",
      "address": {"addressLocality": "Toronto", "addressRegion": "ON"}
    }
  }
}
```

For a single occurrence, supply `name`, `startDate` and a resolvable location.
Use RFC 3339 with an offset for a timed event or `YYYY-MM-DD` for an all-day
event. A nonempty `occurrences` array can provide the schedule instead. Give
each occurrence its own `startDate`. The optional `image` accepts a URL or an
ImageObject with `url` or `contentUrl`.

Use a place name or reference an existing local venue with
`location.@id` set to its canonical place URL. A valid virtual location or
registration-required venue can also satisfy the location requirement. When
submitting listings from a source, include its `source` metadata and applicable
licence and credit. See the [submission guide](api-guide.md#event-submission).

Read `needs_review` and any `warnings` in the result before treating a write
as published. Each warning includes `field`, `code` and `message`.
Missing descriptions, date problems and other quality checks can
send a submission to review. Events pending review are hidden from public
`events` calls. The assigned event identifier is returned as `id` and, when
the node URL is available, as `@id`.

### Public tool results

The six public tools advertise JSON Schema output contracts in
`tools/list.result.tools[].outputSchema`. A successful call sends the result
object in `result.structuredContent` and the same object serialized as JSON in
the first `result.content` text block. Older clients can continue reading the
text block. Failed calls keep their existing MCP error responses.

| Tool | Successful result |
|------|-------------------|
| `events`, `places`, `organizations` | A JSON-LD entity when called with an `id`, or a JSON-LD tombstone for an eligible deleted entity. List calls return `items` and `next_cursor`, plus `total` when `include_total` is `true`. |
| `search` | An object with an `items` array and a `count`. Each item is a JSON-LD summary with a `type` tag of `event`, `place`, or `organization`. |
| `geocode_address` | An object with `latitude`, `longitude`, `display_name`, `source`, and `cached`. |
| `reverse_geocode` | An object with `latitude`, `longitude`, `display_name`, and an `address` object. Address components are included when available. |

Lists and search return an empty `items` array when there are no matches.
For paginated tools, pass `next_cursor` as the next call's `cursor`. An empty
`next_cursor` marks the end of the list. The event list defaults to a JSON-LD
`@context` on each item. Set `context: "document"` to move that context to
the containing object. An emitted `@context` may be an embedded object or a URI.

Set `include_total` to `true` on a collection list call to get the exact count
of visible matches, including zero. The count ignores `cursor` and `limit`, and
each event counts once even when several occurrences match. The page and count
share one snapshot per call. Request the count only when needed to avoid extra
database work. The flag applies only to list calls. The cross-entity `search`
tool's `count` is the number of returned items.

Examples:

```javascript
// List events with the full count of matches
{"query": "tech conference", "city": "Toronto", "limit": 10, "include_total": true}

// Get specific event by ULID
{"id": "01KGSV7H8ZDHTYTV6QKFGMFFMZ"}
```

Event list items and individual events include the stored public listing URL as
`url` when available. The `@id` identifies the event on its Togather node. Events
marked as synthetic include `"sel:synthetic": true`. Unmarked events omit the
property, so clients can exclude fixtures by checking for `true`. Event results
include `sel:licenseStatus`, an event-level `license` when one set of terms
applies, and `sel:attributions` when contributor records are available. Keep the
required notices and links from every contribution when reusing event data.
Mixed-license events have contributor terms and no event-wide license URL.

When an organizer shares the physical venue after registration, event results
include `sel:venueDisclosure: "registration_required"`, the public city in
`sel:publicLocality.addressLocality`, and the registration link in `offers[].url`.
`eventAttendanceMode` preserves offline or mixed attendance even when access
details are available only after registration.

Online-only events whose attendance details are shared after registration
include `sel:virtualLocationDisclosure: "registration_required"`,
`eventAttendanceMode` set to OnlineEventAttendanceMode, and a registration
link in `offers[].url`. These results omit `location`.

### Event text search

The MCP `events` list tool accepts `query` or `q`. The `search` tool applies the
same semantics to events. Every searchable term must occur in the name or
description, in any order, with whole-word matching and English stemming. Text
searches that exceed the PostgreSQL time limit return a tool error.

### Event proximity filters

The MCP `events` list tool supports proximity filters with the same behavior as
`GET /api/v1/events`:

```json
{"near_lat":43.6532,"near_lon":-79.3832,"radius":5,"limit":20}
```

Supply both finite WGS84 coordinates (latitude [-90, 90], longitude [-180,
180]); zero is valid. `radius` is optional, finite, positive, and measured in
kilometres. It defaults to `EVENTS_DEFAULT_RADIUS_KM` (10) and is capped by
`EVENTS_MAX_RADIUS_KM` (100). Supplying radius without both coordinates is an
invalid filter. Event proximity does not accept `near_place` or a combined
`near` parameter. The camelCase aliases `nearLat`, `nearLon`, and `radiusKm`
are the only documented MCP aliases; the REST API uses the snake_case names.

Each Togather node serves its configured geographic scope. Proximity narrows
the inventory on that node; it does not search other nodes or provide
cross-node discovery. A `city`/`region` request is checked against the node's
configured boundary, which can span multiple municipalities, and does not
filter events by their individual venue locality. If the node has no configured
boundary for a requested dimension, that dimension is not filtered.

Results stay chronological by the earliest occurrence matching both the date
and proximity filters, and use the existing cursor. No distance field is added
or used for sorting. Only occurrences with coordinates on their effective
venue can match. An occurrence venue overrides the primary venue; when no
occurrence venue is set, the primary venue is used. A virtual URL does not
prevent a match when that effective venue has coordinates. Venue coordinate
coverage is incomplete, so nearby events without geocoded venues cannot be
found by this filter. REST clients should inspect response `warnings`
and verify the node's OpenAPI spec before relying on these filters against an
older server.

### REST-style parameter aliases

MCP tools use snake_case parameter names, while the REST API uses camelCase.
To avoid silent no-op filters when carrying names across interfaces, the MCP
tools **accept both conventions** — REST-style aliases are normalized to their
snake_case equivalents automatically:

| MCP (snake_case) | REST alias |
|---|---|
| `query` | `q` |
| `start_date` | `startDate` |
| `end_date` | `endDate` |
| `cursor` | `after` |
| `near_lat` | `nearLat` |
| `near_lon` | `nearLon` |
| `radius` | `radiusKm` |

When both spellings are supplied, the explicit snake_case value wins.

## Resources

| Resource | Description |
|----------|-------------|
| `context://sel-event` | JSON-LD context for events |
| `context://sel-place` | JSON-LD context for places |
| `context://sel-organization` | JSON-LD context for organizations |
| `schema://openapi` | OpenAPI spec in JSON |
| `info://server` | MCP server metadata |

## Prompts

| Prompt | Description |
|--------|-------------|
| `create_event_from_text` | Parse natural language into JSON-LD event payload |
| `find_venue` | Identify a venue based on requirements |
| `duplicate_check` | Check for potential duplicate events |

## Claude Desktop Configuration (macOS)

Add to `~/Library/Application Support/Claude/claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "togather": {
      "command": "/path/to/mcp-server",
      "args": []
    }
  }
}
```

## Troubleshooting

### Common Issues and Solutions

#### stdio transport hangs or no response
- **Cause**: Application writes to stdout, interfering with JSON-RPC protocol
- **Solution**: Set `LOG_OUTPUT=stderr` or redirect logs: `./mcp-server 2>mcp.log`
- **Verification**: Check Claude Desktop logs at `~/Library/Logs/Claude/mcp-server-togather.log`

#### Write tool denied with "requires an API key"
- **Cause**: Anonymous session tried to call a write/account tool (`add_event`,
  `api_keys`, `manage_api_key`). Read-only tools work without a key.
- **Solution**: Add the Bearer token to the Authorization header:
  ```bash
  # Set SEL_API_KEY to a valid key first.
  curl -X POST http://localhost:8080/mcp \
    -H "Content-Type: application/json" \
    -H "Authorization: Bearer ${SEL_API_KEY:?Set a valid API key}" \
    -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}'
  ```
- **Verification**: Check if API key exists: `psql $DATABASE_URL -c "SELECT key_prefix FROM api_keys LIMIT 1;"`

#### Account tool fails with "developer_id does not match the authenticated API key's developer"
- **Cause**: The `developer_id` argument named a different developer than the one bound to
  the Bearer key. Identity always comes from the key.
- **Solution**: Omit `developer_id` (preferred) or pass the key owner's developer UUID.
  To inspect or revoke any key regardless of owner, use
  `GET /api/v1/admin/api-keys` / `DELETE /api/v1/admin/api-keys/{id}`. Admin-created keys
  have no `developer_id` field, so they are unbound. A developer who needs account-tool
  access must mint their own developer-bound key via `/dev/login`.

#### Account tool fails with "this API key is not bound to a developer"
- **Cause**: The Bearer key has no `developer_id` (CLI/admin-created keys), so there is no
  developer identity to act as.
- **Solution**: Use a key created through the developer self-service flow (`/dev/login` or
  a developer invitation), or use the admin API for admin key management.

#### HTTP/SSE returns 401 Unauthorized
- **Cause**: An Authorization header was present but the key is missing or invalid.
  (Anonymous requests are allowed — a 401 here means you sent a bad credential, which
  is never silently downgraded.)
- **Solution**: Provide a valid key, or omit the header entirely to use the public
  read-only surface.

#### `/mcp` endpoint returns 404
- **Cause**: MCP HTTP endpoint not enabled
- **Solution**: Set `MCP_HTTP_ENABLED=true` in environment or `.env`
- **Verification**: Check startup logs for "MCP HTTP endpoint enabled at /mcp"

#### Rate limit exceeded (429 Too Many Requests)
- **Cause**: Exceeded agent tier rate limit
- **Solution**: Review `RateLimitConfig` settings or upgrade API key tier
- **Log example**:
  ```
  2026-02-06T10:30:15Z ERROR rate_limit_exceeded key_prefix=abc123 limit=100 window=60s
  ```

#### Tools return empty results
- **Cause**: Database contains no events/places/organizations, or filters are too restrictive
- **Solution**: 
  - Check database: `psql $DATABASE_URL -c "SELECT COUNT(*) FROM events;"`
  - Remove filters and retry: `{"limit": 10}` instead of complex filters
  - Verify data ingestion is working

#### Connection refused or timeout
- **Cause**: Server not running or wrong port
- **Solution**: 
  - Check process: `ps aux | grep mcp-server`
  - Verify port: `lsof -i :8080` or `netstat -an | grep 8080`
  - Check firewall rules

## Testing with curl

### HTTP Transport

The embedded `/mcp` endpoint and standalone HTTP transport are stateless. Each
request must send `Content-Type: application/json`. `Mcp-Session-Id` is optional
and ignored, including malformed values; `initialize` does not issue a session ID.
Normal MCP clients may still initialize to discover capabilities, but the manual
requests below can be sent independently, without a handshake. Authentication and
rate limits apply on every request.

These examples use a local server with `MCP_HTTP_ENABLED=true` (or standalone
`MCP_TRANSPORT=http`) and public tools/resources, so no API key is needed. Replace
the URL to use another node. For authenticated calls, set `SEL_API_KEY` to a
valid key and add `-H "Authorization: Bearer $SEL_API_KEY"`.

#### Initialize MCP capabilities
```bash
curl -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{
    "jsonrpc": "2.0",
    "id": 1,
    "method": "initialize",
    "params": {
      "protocolVersion": "2024-11-05",
      "capabilities": {},
      "clientInfo": {
        "name": "curl-test",
        "version": "1.0.0"
      }
    }
  }'
```

**Expected response:**
```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "result": {
    "protocolVersion": "2024-11-05",
    "capabilities": {
      "tools": {},
      "resources": {},
      "prompts": {}
    },
    "serverInfo": {
      "name": "Togather SEL MCP Server",
      "version": "1.0.0"
    }
  }
}
```

#### List available tools
```bash
curl -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{
    "jsonrpc": "2.0",
    "id": 2,
    "method": "tools/list",
    "params": {}
  }'
```

#### Call the events tool
```bash
curl -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{
    "jsonrpc": "2.0",
    "id": 3,
    "method": "tools/call",
    "params": {
      "name": "events",
      "arguments": {
        "limit": 5
      }
    }
  }'
```

**Example response:**
```json
{
  "jsonrpc": "2.0",
  "id": 3,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "{\"items\":[],\"next_cursor\":\"\",\"timeZone\":\"America/Toronto\"}"
      }
    ],
    "structuredContent": {
      "items": [],
      "next_cursor": "",
      "timeZone": "America/Toronto"
    }
  }
}
```

> **Output-budget tip:** the events tool can be passed `context: "document"`.
> That emits a single top-level `@context` scoping every item instead of a full
> `@context` block on each item, roughly halving the response — handy when a
> large page would otherwise exceed the MCP tool-output limit. Individual items
> can be re-standalized by merging the document-level `@context` back in.

#### Get a specific event
```bash
curl -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{
    "jsonrpc": "2.0",
    "id": 4,
    "method": "tools/call",
    "params": {
      "name": "events",
      "arguments": {
        "id": "01HZXY..."
      }
    }
  }'
```

#### Read context resource
```bash
curl -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{
    "jsonrpc": "2.0",
    "id": 5,
    "method": "resources/read",
    "params": {
      "uri": "context://sel-event"
    }
  }'
```

### SSE Transport

The standalone `MCP_TRANSPORT=sse` server uses the legacy SSE transport, distinct
from the main server's streamable HTTP `/mcp` endpoint. Open its event stream:

```bash
curl -N http://localhost:8080/sse
```

The stream emits an `endpoint` event containing a `/message?sessionId=...` URL.
Keep the stream open; an SSE-capable MCP client POSTs JSON-RPC messages with
`Content-Type: application/json` to that exact URL and reads replies on the stream.
Do not send method query parameters to `/mcp`. The stateless session behaviour
above applies to streamable HTTP, not this legacy SSE transport.

### stdio Transport

stdio uses JSON-RPC over stdin/stdout. Test with echo and pipes:

```bash
echo '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"1.0.0"}}}' | ./mcp-server
```

## Log Samples

### Normal Operation (HTTP transport)

```
2026-02-06T10:15:30Z INFO  server_starting transport=http port=8080 mcp_version=2024-11-05
2026-02-06T10:15:30Z INFO  database_connected pool_size=10 max_conns=25
2026-02-06T10:15:30Z INFO  mcp_initialized tools=9 resources=5 prompts=3
2026-02-06T10:15:45Z INFO  request method=initialize client=curl-test duration_ms=12
2026-02-06T10:15:50Z INFO  request method=tools/call tool=events duration_ms=45 results=5
```

### Error Cases

#### Invalid JSON-RPC format
```
2026-02-06T10:20:15Z ERROR invalid_request error="missing jsonrpc field" body_preview="{\"method\":..."
```

#### Missing API key
```
2026-02-06T10:21:00Z WARN  auth_failed reason="missing Authorization header" ip=192.168.1.100
```

#### Tool execution error
```
2026-02-06T10:22:30Z ERROR tool_call_failed tool=events id=01HZXY... error="event not found" duration_ms=8
```

#### Database connection error
```
2026-02-06T10:23:00Z ERROR db_connection_failed error="connection refused" host=localhost:5432 retry_in=5s
```

#### Rate limit exceeded
```
2026-02-06T10:24:15Z WARN  rate_limit_exceeded key_prefix=abc123 tier=agent limit=100 window=60s
```

## Error Codes

The MCP server returns JSON-RPC 2.0 error responses following the specification:

### Standard JSON-RPC Error Codes

| Code | Message | Description |
|------|---------|-------------|
| -32700 | Parse error | Invalid JSON received |
| -32600 | Invalid Request | Missing required JSON-RPC fields |
| -32601 | Method not found | Unknown method (e.g., typo in `tools/call`) |
| -32602 | Invalid params | Missing or malformed parameters |
| -32603 | Internal error | Server-side error during execution |

### MCP-Specific Error Codes

| Code | Message | Description |
|------|---------|-------------|
| -32001 | Unauthorized | Missing or invalid API key |
| -32002 | Rate limit exceeded | Too many requests in time window |
| -32003 | Resource not found | Requested event/place/org does not exist |
| -32004 | Validation error | Input failed schema/SHACL validation |
| -32005 | Database error | Failed to query or write to database |

### Error Response Format

```json
{
  "jsonrpc": "2.0",
  "id": 3,
  "error": {
    "code": -32003,
    "message": "Resource not found",
    "data": {
      "type": "https://togather.foundation/errors/not-found",
      "title": "Event Not Found",
      "status": 404,
      "detail": "No event with ID 01HZXY... exists",
      "instance": "/mcp/tools/call"
    }
  }
}
```

The `data` field follows RFC 7807 (Problem Details) for structured error information.

## Testing Tips

### Verify MCP Server is Running

1. **Check process**: `ps aux | grep mcp-server`
2. **Check port binding**: `lsof -i :8080` or `netstat -tuln | grep 8080`
3. **Test health endpoint** (if available): `curl http://localhost:8080/health`

### Validate Authentication

```bash
# Read-only tools work without a key (public)
curl -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}'

# Write tools need a key (JSON-RPC error, not 401, when anonymous)
curl -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"add_event","arguments":{}}}'

# Test with invalid key (present but wrong → HTTP 401)
curl -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer invalid" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}'
```

### Test Each Tool

Use the `tools/list` method first to get available tools and their schemas, then call each tool with minimal valid arguments:

```bash
# events with no filters
{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"events","arguments":{}}}

# get a single event (replace with valid ULID)
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"events","arguments":{"id":"01HZXY..."}}}

# search across all entities
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search","arguments":{"query":"meetup","limit":5}}}
```

### Test Resources

```bash
# List all resources
curl -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"resources/list","params":{}}'

# Read each resource
for uri in "context://sel-event" "context://sel-place" "schema://openapi"; do
  curl -X POST http://localhost:8080/mcp \
    -H "Content-Type: application/json" \
    -d "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"resources/read\",\"params\":{\"uri\":\"$uri\"}}"
done
```

### Monitor Logs

Run the server with verbose logging to see detailed request/response flow:

```bash
LOG_LEVEL=debug MCP_TRANSPORT=http PORT=8080 ./mcp-server 2>&1 | tee mcp-debug.log
```

### Test Rate Limiting

```bash
# Send 150 public requests rapidly (if the configured public limit is 100/minute)
for i in {1..150}; do
  curl -X POST http://localhost:8080/mcp \
    -H "Content-Type: application/json" \
    -d '{"jsonrpc":"2.0","id":'$i',"method":"tools/list","params":{}}' &
done
wait
# Should see 429 responses after threshold
```

### Debugging stdio Transport

If Claude Desktop integration isn't working:

1. **Check Claude Desktop logs**:
   ```bash
   tail -f ~/Library/Logs/Claude/mcp-server-togather.log
   ```

2. **Test stdio manually**:
   ```bash
   # Send initialize, then list tools
   (echo '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}'; \
    echo '{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}') | \
   ./mcp-server 2>mcp-stderr.log
   ```

3. **Verify no stdout pollution**:
   ```bash
   # Should only see JSON-RPC responses, no log messages
   echo '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}' | \
   ./mcp-server 2>/dev/null | jq .
   ```

---

**Last Updated:** 2026-11-16
