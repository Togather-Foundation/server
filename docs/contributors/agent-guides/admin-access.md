<!-- AGENT:NAV
purpose:~admin;api;key;togather;staging;token;jwt;remote
lines:78
nav[2]{s,n,name,about}:
9,70,#Admin API access,~admin;api;key;togather;staging
11,68,##Admin API Access,~admin;api;key;togather;staging
-->

# Admin API access

## Admin API Access

After every successful `deploy.sh staging` run, credentials are automatically written to `.agent-keys/staging` (gitignored, chmod 600). Source it to get all keys:

```bash
source .agent-keys/staging
# Provides:
#   TOGATHER_BASE_URL            - e.g. https://staging.toronto.togather.foundation
#   TOGATHER_ADMIN_API_KEY       - persistent admin API key (exchange for JWT via POST /api/v1/auth/token)
#   TOGATHER_AGENT_API_KEY       - same as ADMIN_API_KEY (admin key serves agent routes too)

# Admin API example — exchange for JWT first (POST required)
ADMIN_JWT=$(curl -s -X POST -H "Authorization: Bearer $TOGATHER_ADMIN_API_KEY" \
  "$TOGATHER_BASE_URL/api/v1/auth/token" | jq -r '.token')
curl -H "Authorization: Bearer $ADMIN_JWT" \
  "$TOGATHER_BASE_URL/api/v1/admin/scraper/diagnostics"

# Agent API example — use admin key directly (no JWT needed)
curl -H "Authorization: Bearer $TOGATHER_AGENT_API_KEY" \
  "$TOGATHER_BASE_URL/api/v1/events"
```

**Running server CLI commands on staging/production** (no need to know the active blue/green container):

`scripts/remote.sh` reads `SSH_HOST`/`SSH_USER` from `.deploy.conf.{env}`, auto-discovers the active container, and forwards the command via SSH + docker exec.

**Important:** `remote.sh` does NOT propagate local env vars into the container. Most commands (api-key create, review, etc.) need credentials passed explicitly via `--key` and `--server` flags. The `token-exchange` command is an exception — it runs locally over HTTPS when `TOGATHER_ADMIN_API_KEY` is sourced.

```bash
source .agent-keys/staging      # provides TOGATHER_ADMIN_API_KEY, TOGATHER_BASE_URL

# token-exchange: runs locally over HTTPS (no SSH, no --key/--server needed)
scripts/remote.sh staging token-exchange

# Other commands: need explicit --key and --server (runs inside container)
scripts/remote.sh staging "api-key create my-key --role admin --key $TOGATHER_ADMIN_API_KEY --server $TOGATHER_BASE_URL"
scripts/remote.sh staging scrape sync
scripts/remote.sh staging review queue
scripts/remote.sh staging review stats

# Via Makefile
make remote-staging CMD="token-exchange"
make remote-staging CMD="api-key create my-agent --role admin --key \$(TOGATHER_ADMIN_API_KEY) --server \$(TOGATHER_BASE_URL)"
```

**Getting an admin JWT for curl testing** — exchange the admin API key, capture the token:

```bash
source .agent-keys/staging

# Option A: via remote.sh (easiest — auto-discovers container, no SSH flags needed)
ADMIN_JWT=$(scripts/remote.sh staging token-exchange 2>&1 | tail -1)

# Option B: direct HTTPS curl (faster, no SSH needed; POST required)
ADMIN_JWT=$(curl -s -X POST -H "Authorization: Bearer $TOGATHER_ADMIN_API_KEY" \
  "$TOGATHER_BASE_URL/api/v1/auth/token" | jq -r '.token')

# Then use the JWT in subsequent curl calls:
curl -H "Authorization: Bearer $ADMIN_JWT" \
  "$TOGATHER_BASE_URL/api/v1/admin/scraper/diagnostics"
```

**Refreshing an admin token in emergencies** (when DB is down and API keys can't be validated):

```bash
# Requires JWT_SECRET (only works locally or via remote.sh)
JWT_SECRET=<value> server admin-token --duration 8h
```
