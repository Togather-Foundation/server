# Environment Variable Management

Single source of truth for managing environment variables across all Togather environments.

---

## File Locations

| Use Case | .env File | Template |
|----------|-----------|----------|
| Local dev (non-Docker) | `<repo>/.env` | `<repo>/.env.example` |
| Local dev (Docker) | `<repo>/deploy/docker/.env` | `<repo>/deploy/docker/.env.example` |
| Staging server | `/opt/togather/.env.staging` | `deploy/config/environments/.env.staging.example` |
| Production server | `/opt/togather/.env.production` | `deploy/config/environments/.env.production.example` |

**Rule**: Never create `deploy/config/environments/.env.staging` or `.env.production` locally. Secrets live on the servers where they are used.

---

## Architecture: .deploy.conf vs .env

These are two distinct file types with different purposes:

| File | Purpose | Contains | Secrets? | Gitignored? |
|------|---------|----------|----------|-------------|
| `.deploy.conf.<env>` | Deployment metadata | SSH hosts, domains, city/region | No | Yes |
| `.env.<env>` | Application runtime config | DATABASE_URL, JWT_SECRET, passwords | Yes | Yes |
| `.env.example` / `.deploy.conf.example` | Templates | Placeholder values | No | No (committed) |

`.deploy.conf` files are safe to share across the team. `.env` files must never leave the server they belong to. See [deploy-conf.md](deploy-conf.md) for `.deploy.conf` details.

---

## Required Variables

Deployment fails without these three:

| Variable | Description |
|----------|-------------|
| `DATABASE_URL` | PostgreSQL connection string |
| `JWT_SECRET` | JWT signing key (generate: `openssl rand -base64 32`) |
| `ADMIN_PASSWORD` | Admin account password |

## Optional Variables

| Variable | Default | Description |
|----------|---------|-------------|
| `BLUE_GREEN_BIND_IP` | Docker default | Host address for published blue/green app ports. Set to `127.0.0.1` for staging with host Caddy. |
| `TRUSTED_PROXY_CIDRS` | empty | Comma-separated CIDRs for immediate peers trusted to supply client IP headers. See [Staging proxy trust](#staging-proxy-trust). |
| `DAILY_REPORT_EXCLUDE_IPS` | `-` | Comma-separated list of IP addresses to exclude from the daily usage report endpoint (`GET /api/v1/admin/reports/daily-usage`). Typically set to the server owner's own IPs. |
| `GEOCODING_BOUNDARY_FALLBACK_ENABLED` | `false` | Enable the opt-in boundary geocoder fallback. When false no geocoding request is made from ingest. |
| `GEOCODING_BOUNDARY_FALLBACK_MAX_LOOKUPS_PER_BATCH` | `5` | Per-batch cap on boundary fallback lookups. |
| `GEOCODING_BOUNDARY_FALLBACK_BUDGET_MS` | half of `SCRAPER_POLL_TIMEOUT_MS` (`15000`) | Per-batch wall-clock budget for boundary fallback lookups; `0` inherits half the poll window (headroom for the rest of the batch), negative disables the window. |
| `GEOCODING_BOUNDARY_CONFLICT_RADIUS_KM` | `50` | Distance beyond which a geocoded coordinate pair is treated as contradicting coordinates already supplied. Loose by design; raise for multi-city nodes. |
| `EVENTS_DEFAULT_RADIUS_KM` | `10` | Default radius in kilometres for event-list proximity filtering when `radius` is omitted. Must be positive, finite, and remain finite when multiplied by 1000 to convert to metres. |
| `EVENTS_SEARCH_TIMEOUT_MS` | `5000` | PostgreSQL statement timeout in milliseconds for event text searches. Must be a positive integer up to 2147483647. |
| `EVENTS_MAX_RADIUS_KM` | `100` | Maximum radius in kilometres accepted by event-list proximity filtering. Must be positive, finite, at least `EVENTS_DEFAULT_RADIUS_KM`, and remain finite when multiplied by 1000 to convert to metres. |

---

## Variable Precedence

From highest to lowest:

1. CLI env vars (e.g., `DATABASE_URL=x ./server serve`)
2. Shell environment (`export DATABASE_URL=x`)
3. `.env` file (loaded by the server at startup)
4. `docker-compose.yml` `environment:` defaults (e.g., `${VAR:-default}`)

---

## How Container Recreation Works

`deploy.sh` uses `--force-recreate` on every deploy. This means:

- Update the `.env` file on the server
- Run `deploy.sh`
- The new values are automatically picked up

You do not need to manually restart containers after editing `.env`. A full deploy handles it.

## Staging Proxy Trust

Staging's host Caddy overwrites `X-Forwarded-For` and `X-Real-IP` with the client address it sees. The application uses those headers for per-client rate limits only when the connection comes from a trusted peer. With `TRUSTED_PROXY_CIDRS` empty, it keys requests on the immediate peer address.

1. Set `BLUE_GREEN_BIND_IP=127.0.0.1` in `/opt/togather/.env.staging`. Use a revision that supports this setting. After a rollout, check `docker port togather-server-<slot> 8080/tcp` and curl the active slot's `/health` over loopback. From a separate host, confirm neither port 8081 nor 8082 answers directly. Keep direct backend access on the staging host limited to trusted operators and services.
2. Check the immediate peer in each slot during successive rollouts. On the staging host, get the active container's PID with `docker inspect -f '{{.State.Pid}}' togather-server-<slot>`. Run `sudo timeout 15 nsenter -t "$pid" -n tcpdump -ni any -c 1 'tcp dst port 8080 and tcp[tcpflags] & tcp-syn != 0'` while making a request to `/health` through staging HTTPS. Read the source IP of the incoming connection. Recheck after Docker network or Caddy changes.
3. Add only the observed proxy address or addresses to `TRUSTED_PROXY_CIDRS` in `/opt/togather/.env.staging`, using `/32` for IPv4 and `/128` for IPv6. Audit the environment and roll out. Verify the active container's setting, HTTPS health, and independent quotas for requests from distinct clients. Client-supplied forwarding headers should have no effect on which quota is charged.

Clear `TRUSTED_PROXY_CIDRS` before deploying a revision that predates `BLUE_GREEN_BIND_IP`, or whenever the intended proxy peer cannot be verified.

---

## Symlink Mechanism (Remote Servers)

On remote servers, `deploy.sh` creates symlinks so Docker Compose resolves `env_file: ../../.env` correctly:

```
/opt/togather/src/.env                          -> /opt/togather/.env.staging  (for docker-compose ../../.env)
/opt/togather/src/deploy/config/environments/.env.staging -> /opt/togather/.env.staging  (for deploy.sh discovery)
```

The compose file at `deploy/docker/docker-compose.yml` uses `env_file: ../../.env`. The symlink makes this resolve to the correct environment file without modifying the compose file per environment.

---

## Audit Tool

`deploy/scripts/env-audit.sh` compares a template against the actual `.env` file and reports:

- **Errors** (exit 1): Required vars (`DATABASE_URL`, `JWT_SECRET`, `ADMIN_PASSWORD`) that are missing — deploy will fail
- **Warnings** (exit 2): Optional vars in template that are absent from the env file
- **Info** (exit 0): Vars in the env file not present in the template (may be stale)

```bash
# Audit an environment (auto-resolves file paths)
./deploy/scripts/env-audit.sh development
./deploy/scripts/env-audit.sh docker
./deploy/scripts/env-audit.sh staging
./deploy/scripts/env-audit.sh production

# Strict mode: treat warnings as errors
./deploy/scripts/env-audit.sh staging --strict

# JSON output for scripting
./deploy/scripts/env-audit.sh staging --json

# Override file paths
./deploy/scripts/env-audit.sh staging \
  --template deploy/config/environments/.env.staging.example \
  --env-file /opt/togather/.env.staging

# Run via deploy.sh
./deploy/scripts/deploy.sh staging --env-diff
```

File resolution for `env-audit.sh`:

| Environment | Template | Env file |
|-------------|----------|----------|
| `development` | `.env.example` | `.env` |
| `docker` | `deploy/docker/.env.example` | `deploy/docker/.env` |
| `staging` | `deploy/config/environments/.env.staging.example` | `/opt/togather/.env.staging` (server) or local fallback |
| `production` | `deploy/config/environments/.env.production.example` | `/opt/togather/.env.production` (server) or local fallback |

---

## Workflow: Adding a New Variable

When adding a new env var to the codebase:

1. **Add to all templates** (run in parallel or sequence):
   - `<repo>/.env.example`
   - `<repo>/deploy/docker/.env.example`
   - `deploy/config/environments/.env.staging.example`
   - `deploy/config/environments/.env.production.example`

2. **Add to `docker-compose.yml`** under the relevant service's `environment:` block:
   ```yaml
   # If a safe default exists:
   MY_VAR: ${MY_VAR:-default_value}

   # If no safe default (deploy will fail without it):
   MY_VAR: ${MY_VAR:?MY_VAR must be set in .env file}
   ```

3. **Audit each environment** to confirm nothing is missing:
   ```bash
   ./deploy/scripts/env-audit.sh development
   ./deploy/scripts/env-audit.sh docker
   ./deploy/scripts/env-audit.sh staging   # run on server, or SSH first
   ```

4. **On staging/production**: SSH to the server, add the var to the `.env` file, then deploy:
   ```bash
   ssh deploy@server
   echo "MY_VAR=value" >> /opt/togather/.env.staging
   chmod 600 /opt/togather/.env.staging
   exit

   ./deploy/scripts/deploy.sh staging --version HEAD
   ```

---

## Workflow: Debugging Env Issues

**Step 1**: Check what the running container actually sees:

```bash
docker exec togather-server-blue printenv | sort
docker exec togather-server-blue printenv | grep MY_VAR
```

**Step 2**: Check what the `.env` file contains on the server:

```bash
ssh deploy@server "grep MY_VAR /opt/togather/.env.staging"
```

**Step 3**: Run the audit:

```bash
./deploy/scripts/env-audit.sh staging
```

**Step 4**: Resolve based on findings:

| Finding | Cause | Fix |
|---------|-------|-----|
| Var in `.env` but not in container | Container not recreated since last `.env` edit | Run `deploy.sh` (it force-recreates) |
| Var missing from `.env` | Not added to server-side file | SSH to server, add var, deploy |
| Var missing from template | Template out of date | Add to `.env.example` and commit |
| Var in `docker-compose.yml` `environment:` with default | Container has it even if not in `.env` | This is expected behavior |

---

## Setting Up a New Server

1. SSH to the server:
   ```bash
   ssh deploy@server
   ```

2. Copy the template:
   ```bash
   cp /opt/togather/src/deploy/config/environments/.env.staging.example /opt/togather/.env.staging
   ```

3. Fill in required values:
   ```bash
   nano /opt/togather/.env.staging
   # Set DATABASE_URL, JWT_SECRET, ADMIN_PASSWORD at minimum
   ```

4. Secure the file:
   ```bash
   chmod 600 /opt/togather/.env.staging
   ```

5. Deploy from your local machine:
   ```bash
   ./deploy/scripts/deploy.sh staging --version HEAD
   ```

---

## Generating Secrets

```bash
# JWT secret
openssl rand -base64 32

# Admin password (readable characters)
openssl rand -base64 24

# PostgreSQL password
openssl rand -hex 32
```

---

## Related Documentation

- [deploy/config/environments/README.md](../../deploy/config/environments/README.md) — Environment file locations and setup detail
- [docs/deploy/deploy-conf.md](deploy-conf.md) — `.deploy.conf.*` deployment metadata files
- [docs/deploy/quickstart.md](quickstart.md) — Deployment quick start
- [docs/deploy/troubleshooting.md](troubleshooting.md) — Common deployment failures
- [docs/interop/artsdata.md](../interop/artsdata.md) §13 — Artsdata reconciliation enablement + rollback runbook (set `ARTSDATA_*` in the deployed env file, not just `.env.example`)
