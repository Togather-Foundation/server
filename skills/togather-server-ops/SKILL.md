---
name: togather-server-ops
description: Operate a Togather SEL server — authentication, REST API, MCP connectivity, admin endpoints, and data quality patterns. Use when configuring server access, debugging API issues, or understanding the architecture.
license: MIT
metadata:
  author: togather-foundation
  version: "2.0"
  hermes:
    tags: [togather, server, admin, api, mcp, data-quality, scraper, coverage-caps, provenance]
    category: devops
    related_skills: [togather-review]
---
<!-- AGENT:NAV
purpose:~togather;api;server;docs;foundation;https;com;github
lines:85
nav[4]{s,n,name,about}:
23,63,#Operate a Togather node,~togather;api;server;docs;https
33,14,##Select access,~key;api;review;admin;credential
47,20,##Diagnose REST and MCP,~api;mcp;rest;server;togather
67,19,##Choose the operational runbook,~https;blob;com;docs;foundation
-->

# Operate a Togather node

Use the configured node URL as `TOGATHER_BASE_URL`. On that node, open
`/llms.txt` for the docs index, `/api/docs` for the script-free quickstart,
and `/.well-known/api-catalog` for service links. The served OpenAPI at
`/api/v1/openapi.json` or `/api/v1/openapi.yaml` advertises the configured URL.

Toronto staging is public early alpha with real event data of unverified
accuracy. It is currently Togather's only deployment.

## Select access

| Task | Credential |
|---|---|
| Public REST events and change feed, read-only MCP tools | Anonymous |
| REST submissions and MCP write or account tools | API key for that node. Use its portal at `/dev/login` → `/dev/api-keys`, or ask the operator. |
| Admin REST and review queue | JWT from `POST /api/v1/auth/token` with an admin-role API key as the bearer credential. |

Send the key or JWT as `Authorization: Bearer <credential>` only to its node.
Operators can create keys with `./server api-key create <name>`. The review CLI
exchanges an admin key automatically when given `--key`. See the
[authentication guide](https://github.com/Togather-Foundation/server/blob/main/docs/integration/authentication.md)
and the [review skill](https://github.com/Togather-Foundation/server/tree/main/skills/togather-review).

## Diagnose REST and MCP

- Start with `curl -sS -i "$TOGATHER_BASE_URL/api/v1/events?limit=1"`.
  Unknown REST routes return `404 application/problem+json`. On `429`,
  wait `Retry-After` seconds. Metered responses report
  `X-RateLimit-Limit`, `X-RateLimit-Remaining`, and `X-RateLimit-Reset`
  (Unix time when the bucket would be full). See the
  [REST guide](https://github.com/Togather-Foundation/server/blob/main/docs/integration/api-guide.md).
- For `GET /api/v1/feeds/changes`, start with an RFC 3339 `since` timestamp,
  then use opaque `next_cursor` values. An empty cursor ends the walk.
  Keep the last nonempty cursor and deduplicate replays by change `id`.
  `include_snapshot=true` requests available reduced event projections
  or delete tombstones. See the
  [change-feed contract](https://github.com/Togather-Foundation/server/blob/main/docs/interop/api-contract-v1.md#5-change-feed).
- Connect via Streamable HTTP to `/mcp` when enabled. Check `tools/list`
  for each public tool's `outputSchema`. Read `result.structuredContent`
  or parse the JSON text in `result.content` for older servers. Use an
  event `id` or REST detail when you need more than the compact list.
  See the [MCP guide](https://github.com/Togather-Foundation/server/blob/main/docs/integration/mcp-server.md).

## Choose the operational runbook

- **Proxy or quota issue:** Verify both app slots are loopback-only before
  trusting the observed Caddy peer. Verify HTTPS and distinct client
  quotas after rollout. See [staging proxy trust](https://github.com/Togather-Foundation/server/blob/main/docs/deploy/env-management.md#staging-proxy-trust).
- **Database or source repair:** Verify a private, fully readable backup
  of the repair target before applying. If the app image lacks `pg_dump`,
  use matching clients in the database container. For source reconciliation,
  drain writers first and verify a no-op preview after cutover. See
  [backup tooling](https://github.com/Togather-Foundation/server/blob/main/docs/deploy/remote-deployment.md#snapshot-tooling-and-database-container-fallback)
  and [source reconciliation](https://github.com/Togather-Foundation/server/blob/main/docs/integration/scraper.md#reconciling-historical-source-rows).
- **Scraper coverage or review floods:** Check global caps and compare
  dry-run counts because several fetchers truncate silently. Confirm
  per-feed identity before changing provenance. Suppress only documented
  benign warnings and deploy the baked configs before syncing remote nodes.
  See the [scraper guide](https://github.com/Togather-Foundation/server/blob/main/docs/integration/scraper.md).
- **Post-deploy load probe:** Use public reads by default. For writes, use a
  fresh private manifest and confirm that it owns the records before cleanup.
  See the [load-testing runbook](https://github.com/Togather-Foundation/server/blob/main/docs/operations/load-testing.md).
