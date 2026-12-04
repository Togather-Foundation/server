# Troubleshooting Guide

Concise guide for diagnosing common issues in Togather server deployments.

## Installation Issues

### Automated Installation Failed

If `sudo ./install.sh` fails:

1. **Check the installation log:**
   ```bash
   cat /var/log/togather-install.log
   ```

2. **Follow manual installation steps:**
   See [manual-install.md](./manual-install.md) for step-by-step instructions to identify where the process failed.

3. **Common installation failures:**
   - **Docker permission denied**: User not in docker group
     ```bash
     sudo usermod -aG docker $USER
     newgrp docker
     ```
   - **Port already in use**: Check ports 8080, 5433
     ```bash
     sudo lsof -i :8080
     sudo lsof -i :5433
     ```
   - **Disk full**: Need 2GB+ free space
     ```bash
     df -h /opt
     ```

## Quick Diagnosis

### Health Check Status

```bash
# Check overall health
curl http://localhost:8080/health | jq .

# Expected healthy response:
{
  "status": "healthy",
  "version": "0.1.0",
  "git_commit": "abc123",
  "slot": "blue",
  "checks": {
    "database": {"status": "pass", "message": "PostgreSQL connection successful"},
    "migrations": {"status": "pass", "message": "Migrations applied successfully (version 5)"},
    "http_endpoint": {"status": "pass", "message": "HTTP endpoint responding"},
    "job_queue": {"status": "pass", "message": "River job queue operational"}
  },
  "timestamp": "2026-01-30T18:00:00Z"
}
```

### Common Health Statuses

- **healthy** - All checks passed
- **degraded** - Some checks returned warnings
- **unhealthy** - At least one check failed

### Quick Checks

```bash
# Check deployment state (on server)
cat /opt/togather/src/deploy/config/deployment-state.json | jq .

# Check running containers
docker ps -a | grep togather

# View deployment logs
tail -f ~/.togather/logs/deployments/<env>_<timestamp>.log

# Check application logs
docker logs togather-server-<slot>
```

---

## Deployment Issues

### Issue: Deployment Fails to Start

**Symptom:**
```
[ERROR] Deployment failed to start
[ERROR] Container exited with code 1
```

**Diagnosis:**
```bash
# Check deployment logs
tail -100 ~/.togather/logs/deployments/<env>_*.log

# Check Docker logs
docker logs togather-server-blue

# Check environment config (on server)
cat /opt/togather/.env.production
```

**Common Causes:**

1. **Missing required environment variables**
   ```bash
   # Verify all required vars are set
   grep CHANGE_ME /opt/togather/.env.production
   
   # If any CHANGE_ME placeholders exist, deployment will fail
   # Edit .env.production and set real values
   nano /opt/togather/.env.production
   ```

2. **Database connection failure**
   ```bash
   # Test database connectivity
   psql "$DATABASE_URL" -c "SELECT 1"
   
   # Common fixes:
   # - Verify PostgreSQL is running: docker ps | grep togather-db
   # - Check POSTGRES_HOST/PORT/DB/USER/PASSWORD in .env
   # - For production, ensure POSTGRES_SSLMODE=require or verify-full
   ```

3. **Port already in use**
   ```bash
   # Check what's using port 8080
   sudo lsof -i :8080
   
   # Kill conflicting process or change port in .env
   ```

---

### Issue: Deployment Lock Exists

**Symptom:**
```
[ERROR] Another deployment is in progress
[ERROR] Lock file: /tmp/togather-deploy-production.lock
```

**Diagnosis:**
```bash
# Check lock directory
ls -la /tmp/togather-deploy-production.lock

# Check if deployment process is running
ps aux | grep deploy.sh
```

**Resolution:**

**If deployment is still running:**
```bash
# Wait for deployment to complete
# Monitor progress
tail -f ~/.togather/logs/deployments/<env>_<timestamp>.log
```

**If deployment crashed (stale lock):**
```bash
# Verify no deployment running
ps aux | grep deploy.sh

# Remove stale lock
rm -rf /tmp/togather-deploy-production.lock

# Retry deployment
cd /opt/togather/src
./deploy/scripts/deploy.sh production
```

---

### Issue: Blue-Green Switch Fails

**Symptom:**
```
[ERROR] Failed to switch traffic to green slot
[ERROR] Caddy reload failed
```

**Diagnosis:**
```bash
# Check Caddy configuration
sudo -u caddy caddy validate --config /etc/caddy/Caddyfile

# Check current traffic routing
curl -I https://<domain>/health | grep -i x-togather-slot

# Check deployment state
jq '.current_deployment.active_slot' /opt/togather/src/deploy/config/deployment-state.json

# Verify which version is actually live via HTTPS
curl -s https://<domain>/version | jq -r '.git_commit'
```

**Resolution:**

1. **Fix Caddy configuration syntax error**
   ```bash
   # Validate configuration
   sudo -u caddy caddy validate --config /etc/caddy/Caddyfile
   
   # If syntax error, edit Caddyfile
   sudo nano /etc/caddy/Caddyfile
   
   # Reload Caddy
   sudo systemctl reload caddy
   ```

2. **Manual traffic switch**
   ```bash
   # Update Caddyfile to point to the target slot (8081 or 8082)
   sudo nano /etc/caddy/Caddyfile
   sudo systemctl reload caddy
   
   # Verify traffic actually switched (important!)
   curl -s https://<domain>/version | jq -r '.git_commit'
   ```

3. **Verification failed (wrong version served)**
   ```
   [WARN] Verification attempt 1/10: Version mismatch
   [WARN]   Expected: abc123f
   [WARN]   Got: xyz789e
   ```
   
   **Root Cause:** Caddy reload succeeded but traffic not actually switched yet.
   
   **Fix (as of commit ba90b4e):** The deployment script now:
   - Checks actual HTTPS endpoint users hit (not just localhost)
   - Validates git_commit matches expected version
   - Retries up to 10 times with 2s delay for Caddy reload to propagate
   - Auto-rollback Caddyfile on persistent failure
   
   **If using older deploy.sh:** Manually reload Caddy again:
   ```bash
   sudo systemctl reload caddy
   sleep 3
   curl -s https://<domain>/version | jq -r '.git_commit'
   ```

---

## Health Check Issues

### Issue: Database Check Fails

**Symptom:**
```json
{
  "status": "unhealthy",
  "checks": {
    "database": {
      "status": "fail",
      "message": "Database query failed",
      "details": {"error": "connection refused"}
    }
  }
}
```

**Diagnosis:**
```bash
# Check PostgreSQL is running
docker ps | grep togather-db

# Test database connection
psql "$DATABASE_URL" -c "SELECT 1"

# Check connection pool stats
curl http://localhost:8080/health | jq '.checks.database.details'
```

**Common Causes:**

1. **PostgreSQL not running**
   ```bash
   # Start PostgreSQL
    docker compose -f /opt/togather/src/deploy/docker/docker-compose.yml up -d togather-db
   
   # Check logs
    docker logs togather-db
   ```

2. **Wrong credentials**
   ```bash
   # Verify credentials in .env file
    cat /opt/togather/.env | grep POSTGRES
   
   # Test connection with explicit credentials
    PGPASSWORD=your_password psql -h localhost -U togather -d togather -c "SELECT 1"
   ```

3. **Connection pool exhausted**
   ```bash
   # Check pool stats in health response
   curl http://localhost:8080/health | jq '.checks.database.details'
   
   # If acquired_connections == max_connections, increase pool size
   # Edit .env and set DB_MAX_CONNECTIONS=50 (default: 25)
   ```

---

### Issue: Migration Check Fails (Dirty State)

**Symptom:**
```json
{
  "checks": {
    "migrations": {
      "status": "fail",
      "message": "Database in dirty migration state",
      "details": {
        "version": 5,
        "dirty": true,
        "remediation": "See migrations.md for recovery steps"
      }
    }
  }
}
```

**Diagnosis:**
```bash
# Check migration status
migrate -path /opt/togather/src/internal/storage/postgres/migrations -database "$DATABASE_URL" version

# Query schema_migrations table
psql "$DATABASE_URL" -c "SELECT * FROM schema_migrations;"
```

**Resolution:**

See [migrations.md](./migrations.md#issue-2-dirty-migration-state) for detailed recovery steps.

See [rollback.md](./rollback.md) for snapshot restore steps.

---

### Issue: Job Queue Check Warns (Table Missing)

**Symptom:**
```json
{
  "status": "degraded",
  "checks": {
    "job_queue": {
      "status": "warn",
      "message": "River job queue table not found (migrations not yet applied)"
    }
  }
}
```

**Diagnosis:**
```bash
# Check if river_job table exists
psql "$DATABASE_URL" -c "\dt river_job"

# Check migration status
migrate -path /opt/togather/src/internal/storage/postgres/migrations -database "$DATABASE_URL" version
```

**Resolution:**

This is expected during early development or initial deployment.

```bash
# Run migrations to create River tables
cd /opt/togather/src
./deploy/scripts/deploy.sh <environment>

# Or run migrations manually
migrate -path /opt/togather/src/internal/storage/postgres/migrations -database "$DATABASE_URL" up

# Verify job queue health
curl http://localhost:8080/health | jq '.checks.job_queue'
```

---

### Issue: Health Check Returns 503 (Shutting Down)

**Symptom:**
```json
{
  "status": "shutting_down"
}
```

**Diagnosis:**
```bash
# Check if graceful shutdown is in progress
   docker logs togather-server-<slot> | grep -i shutdown

# Check deployment state
   jq . /opt/togather/src/deploy/config/deployment-state.json
```

**Resolution:**

This is **expected behavior** during:
- Blue-green deployment switch
- Container restart
- Manual shutdown

**What happens:**
1. Server receives SIGTERM
2. Health endpoint returns 503
3. Load balancer stops sending new traffic
4. Existing requests complete (up to 30s grace period)
5. Background workers (River, usage recorder) stop
6. Database pool closes with a timeout guard

**Pool close timeout:**

The database pool close (`pgxpool.Close`) is wrapped with a timeout to prevent the server from hanging indefinitely if connections are not returned. If `pool.Close()` does not return within `SHUTDOWN_POOL_CLOSE_TIMEOUT_SECONDS` (default: 10s), the server logs a warning and calls `os.Exit(1)` to force exit.

| Env var | Default | Description |
|---------|---------|-------------|
| `SHUTDOWN_POOL_CLOSE_TIMEOUT_SECONDS` | `10` | Max seconds to wait for pool.Close() before forced exit. Must be positive. Rejects zero/negative values at startup. |

**If stuck in shutdown:**
```bash
# Check for hung connections
    docker exec togather-server-<slot> netstat -an | grep :8080

# The server will self-exit after SHUTDOWN_POOL_CLOSE_TIMEOUT_SECONDS (default 10s).
# Force restart only if the container has not exited within that window (last resort):
   docker restart togather-server-<slot>
```

---

## Migration Issues

For comprehensive migration troubleshooting, see [migrations.md](./migrations.md).

### Quick Reference

| Issue | Quick Fix |
|-------|-----------|
| **Migration lock exists** | deploy.sh auto-removes stale locks (>30 min); for fresh locks wait or `rm -rf /tmp/togather-migration-{env}.lock` only if confirmed no migration is running |
| **Dirty migration state** | Restore from snapshot, fix migration, redeploy (see rollback.md) |
| **Migration failed** | Restore from snapshot, fix SQL syntax, test locally (see rollback.md) |
| **Version mismatch** | Check git branch, ensure codebase matches database state |
| **Connection timeout** | Increase migration timeout in deploy.sh |
| **Permission denied** | Grant necessary privileges to database user |

---

## Disk Space Management

`deploy.sh` performs automatic disk space checks and cleanup before every build
to prevent out-of-space failures during Docker image builds.

### Pre-build checks

1. **Available space warning** — If the build host has less than 5 GB free,
   deploy.sh logs a warning before proceeding. The build is not aborted, but
   you should investigate before the next deploy.
2. **Docker layer prune** — `docker system prune -f --filter "until=24h"` runs
   before each build, removing dangling images, stopped containers, unused
   networks, and build cache older than 24 hours.

### Diagnosis

```bash
# Check available disk space on the server
df -h /var/lib/docker
df -h /opt

# Check Docker disk usage
docker system df

# Manual cleanup (removes everything unused, including volumes)
docker system prune --volumes -f
```

### Common causes of disk pressure

| Cause | Fix |
|-------|-----|
| Accumulated Docker image layers | `docker image prune -a -f` |
| Unused Docker volumes | `docker volume prune -f` |
| Large deployment log files | `find ~/.togather/logs -mtime +30 -delete` |
| PostgreSQL WAL files | Review `wal_keep_size` in postgresql.conf |
| Prometheus WAL bloat (see below) | Clear WAL, verify retention config |
| Stale containerd exec PID files (see below) | Verify `containerd-pid-cleanup.timer` is active |

---

### Issue: Prometheus WAL Fills Disk (cascade outage)

**Symptom:**

The PostgreSQL container fails to start with:
```
FATAL: could not write lock file "postmaster.pid": No space left on device
```
`df -h /` shows the disk at 100%. `docker system df` shows the Prometheus data
volume consuming tens of gigabytes.

**Root cause:**

Prometheus writes incoming scrape data to a write-ahead log (WAL) and compacts
it into blocks roughly every two hours. The size/time retention flags
(`--storage.tsdb.retention.size`, `--storage.tsdb.retention.time`) apply only to
the compacted blocks — **not** to the WAL itself. If the disk fills up before
compaction can run, Prometheus cannot compact, the WAL grows unbounded, and the
disk stays full (a self-reinforcing loop). Once the disk is full, Docker cannot
write `/run` state files, so other containers (including PostgreSQL) cannot start.

**Diagnosis:**
```bash
# Confirm disk full
df -h /

# Identify Prometheus WAL as the culprit
sudo du -sh /var/lib/docker/volumes/togather-staging_prometheus-data/_data/wal/
```

**Recovery:**

1. Stop Prometheus so the WAL is no longer open:
   ```bash
   docker stop togather-prometheus
   ```

2. Clear the WAL and in-memory chunks (loses historical metrics — acceptable for
   staging):
   ```bash
   sudo find /var/lib/docker/volumes/togather-staging_prometheus-data/_data/wal \
     -mindepth 1 -delete
   sudo find /var/lib/docker/volumes/togather-staging_prometheus-data/_data/chunks_head \
     -mindepth 1 -delete
   ```

3. Also clear accumulated containerd exec PID files if `/run` is also full (see
   next section):
   ```bash
   sudo find /run/containerd/io.containerd.runtime.v2.task/moby \
     -name '*.pid' -not -name 'init.pid' -delete
   ```

4. Restart all containers:
   ```bash
   docker start togather-prometheus togather-db
   # Verify health
   curl -s http://localhost:8082/health | jq .status
   ```

**Verify retention config:**
```bash
docker inspect togather-prometheus | grep -A2 'retention'
# Should show: --storage.tsdb.retention.time=7d
#              --storage.tsdb.retention.size=5GB
```

If retention flags are missing from the container args, update
`deploy/docker/docker-compose.yml` and recreate the container.

---

### Issue: /run tmpfs Full — Docker Cannot Start Containers

**Symptom:**

`docker start <container>` fails with:
```
failed to create shim task: OCI runtime create failed: ... unable to store init
state: write /var/run/docker/runtime-runc/moby/<id>/state-...: no space left on device
```
`df -h /run` shows the 197 MB tmpfs at 100%, even though `/dev/sda` has space.

**Root cause (containerd exec PID leak):**

This is a known containerd v2.x bug. Every Docker `CMD`-style health check spawns
an exec process tracked by containerd, which creates a `.pid` file under:
```
/run/containerd/io.containerd.runtime.v2.task/moby/<container-id>/
```
Containerd does not delete these files when the exec process exits. The server
container's health check (`CMD /app/server healthcheck`) fires every 30 seconds,
producing ~2,880 new `.pid` files per day. At 4 KB each on the tmpfs, the 197 MB
`/run` fills in roughly 7–8 weeks.

**Diagnosis:**
```bash
# Check /run usage
df -h /run

# Count stale PID files for the running server container
CID=$(docker inspect --format '{{.Id}}' togather-server-green)
sudo find /run/containerd/io.containerd.runtime.v2.task/moby/$CID \
  -name '*.pid' | wc -l
```

**Immediate fix:**
```bash
# Delete all exec PID files (init.pid is the container's main process — keep it)
CID=$(docker inspect --format '{{.Id}}' togather-server-green)
sudo find /run/containerd/io.containerd.runtime.v2.task/moby/$CID \
  -name '*.pid' -not -name 'init.pid' -delete

df -h /run   # should drop to ~1%
```

**Permanent fix — systemd cleanup timer:**

The timer is installed automatically by `provision-server.sh` (see [server-maintenance.md](./server-maintenance.md)). Verify it is active:
```bash
systemctl status containerd-pid-cleanup.timer
# Should show: active (waiting)
```

If missing, install from the shipped unit files:
```bash
sudo cp deploy/config/containerd-pid-cleanup.service /etc/systemd/system/
sudo cp deploy/config/containerd-pid-cleanup.timer /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now containerd-pid-cleanup.timer
```

The `-mmin +5` guard ensures only files older than 5 minutes are deleted; health
checks complete in under 5 seconds so no active process is affected.

---

## Container Issues

### Issue: Container Keeps Restarting

**Symptom:**
```bash
$ docker ps -a | grep togather
togather-server-blue   Restarting (1) 2 seconds ago
```

**Diagnosis:**
```bash
# Check why container is restarting
docker logs togather-server-blue --tail 50

# Check exit code
docker inspect togather-server-blue | jq '.[0].State'

# Common exit codes:
# - 1: General error (check logs for panic/fatal)
# - 137: Killed by OOM (out of memory)
# - 139: Segmentation fault
```

**Resolution:**

1. **Out of Memory (exit 137)**
   ```bash
   # Increase memory limit in docker-compose.yml
   nano /opt/togather/src/deploy/docker/docker-compose.yml
   
   # Update limits:
   # deploy:
   #   resources:
   #     limits:
   #       memory: 1G  # Increase from 512M
   
   # Restart with new limits
    docker compose -f /opt/togather/src/deploy/docker/docker-compose.yml up -d --force-recreate
   ```

2. **Application panic/fatal error**
   ```bash
   # Check logs for panic stack trace
docker logs togather-server-blue 2>&1 | grep -A 20 "panic:"
   
   # Common causes:
   # - Database connection failure
   # - Missing environment variables
   # - Configuration parsing error
   
   # Fix configuration and redeploy
   ```

---

### Issue: Container Cannot Connect to Database

**Symptom:**
```
[ERROR] Failed to connect to database
dial tcp: lookup togather-db: no such host
```

**Diagnosis:**
```bash
# Check if PostgreSQL container is running
  docker ps | grep togather-db

# Check Docker network
docker network inspect togather-net

# Verify POSTGRES_HOST setting
cat /opt/togather/.env | grep POSTGRES_HOST
```

**Resolution:**

1. **Using Docker Compose (containers on same network)**
   ```bash
   # POSTGRES_HOST should be container name, not 'localhost'
   # Edit .env:
  POSTGRES_HOST=togather-db  # NOT localhost
   
   # Restart services
  docker compose -f /opt/togather/src/deploy/docker/docker-compose.yml restart
   ```

2. **Using external PostgreSQL**
   ```bash
   # Use actual hostname/IP
   POSTGRES_HOST=db.example.com
   # OR
   POSTGRES_HOST=10.0.1.100
   
   # Ensure PostgreSQL allows external connections
   # Edit postgresql.conf:
   listen_addresses = '*'
   
   # Edit pg_hba.conf to allow connections from Docker network
   ```

---

## Configuration Issues

### Issue: Environment Variables Not Set

**Symptom:**
```
[FATAL] Required environment variable not set: JWT_SECRET
```

**Diagnosis:**
```bash
# Check which variables are undefined
docker exec togather-server-blue env | sort

# Check .env file for CHANGE_ME placeholders
grep CHANGE_ME /opt/togather/.env.production
```

**Resolution:**

1. **Generate missing secrets**
   ```bash
   # Generate JWT secret
   openssl rand -base64 32
   
   # Generate API key
   openssl rand -hex 32
   
   # Edit .env file
nano /opt/togather/.env.production
   
   # Replace CHANGE_ME with generated values
   JWT_SECRET=<generated-value>
   API_KEY_SECRET=<generated-value>
   ```

2. **Verify all required variables**
   ```bash
   # Required for all environments:
   POSTGRES_HOST
   POSTGRES_PORT
   POSTGRES_DB
   POSTGRES_USER
   POSTGRES_PASSWORD
   JWT_SECRET
   
   # Required for production:
POSTGRES_SSLMODE=require
TLS_ENABLED=true
   ```

---

### Issue: Invalid Configuration Syntax

**Symptom:**
```
[ERROR] Failed to parse configuration
yaml: line 42: mapping values are not allowed in this context
```

**Diagnosis:**
```bash
# Validate YAML syntax
python3 -c "import yaml; yaml.safe_load(open('deploy/config/deployment.yml'))"

# Or use yamllint if installed
yamllint deploy/config/deployment.yml
```

**Resolution:**

Common YAML syntax errors:

```yaml
# ❌ Wrong (inconsistent indentation)
server:
  port: 8080
   host: 0.0.0.0  # Extra space

# ✅ Correct
server:
  port: 8080
  host: 0.0.0.0

# ❌ Wrong (missing quotes for special chars)
password: p@ssw0rd!

# ✅ Correct
password: "p@ssw0rd!"

# ❌ Wrong (tab characters instead of spaces)
database:
	host: localhost  # Tab character

# ✅ Correct (use spaces)
database:
  host: localhost  # Two spaces
```

---

## Network Issues

### Issue: Cannot Access Application

**Symptom:**
```bash
$ curl http://localhost:8080/health
curl: (7) Failed to connect to localhost port 8080: Connection refused
```

**Diagnosis:**
```bash
# Check if port is exposed
docker ps | grep togather

# Check if application is listening
docker exec togather-server-blue netstat -tlnp | grep 8080

# Check firewall rules (if applicable)
sudo ufw status
```

**Resolution:**

1. **Port not mapped**
   ```bash
   # Check docker-compose.yml port mapping
    cat /opt/togather/src/deploy/docker/docker-compose.yml | grep -A 5 "ports:"
   
   # Should have:
   # ports:
   #   - "8080:8080"  # host:container
   
   # Recreate container with port mapping
    docker compose -f /opt/togather/src/deploy/docker/docker-compose.yml up -d --force-recreate
   ```

2. **Application not binding to 0.0.0.0**
   ```bash
   # Check SERVER_HOST in .env
   # Should be:
   SERVER_HOST=0.0.0.0  # NOT 127.0.0.1
   
   # Edit and restart
nano /opt/togather/.env
docker compose -f /opt/togather/src/deploy/docker/docker-compose.yml restart
   ```

3. **Firewall blocking port**
   ```bash
   # Allow port 8080
   sudo ufw allow 8080/tcp
   
   # Or disable firewall temporarily for testing
   sudo ufw disable
   ```

---

### Issue: Caddy Returns 502 Bad Gateway

**Symptom:**
```bash
$ curl http://localhost/health
<html>
<head><title>502 Bad Gateway</title></head>
<body>
<center><h1>502 Bad Gateway</h1></center>
</body>
</html>
```

**Diagnosis:**
```bash
# Check Caddy logs
sudo journalctl -u caddy -n 100

# Check upstream containers
docker ps | grep togather-server

# Test direct connection to upstream
curl http://localhost:8081/health
```

**Common Causes:**

1. **Upstream container not running**
   ```bash
   # Check active slot
    jq '.current_deployment.active_slot' /opt/togather/src/deploy/config/deployment-state.json
   
   # Ensure that slot's container is running
    docker ps | grep togather-server-blue  # if active_slot is "blue"
   ```

2. **Nginx configuration error**
   ```bash
    # Validate Caddy config
    sudo -u caddy caddy validate --config /etc/caddy/Caddyfile
   ```

3. **Port mismatch**
   ```bash
    # Verify reverse_proxy target port (8081 or 8082)
    grep -n "reverse_proxy" /etc/caddy/Caddyfile
   ```

**Resolution:**

```bash
# Restart Caddy
sudo systemctl restart caddy
```

---

### Issue: Static Files (JS/CSS) Not Updating After Deployment

**Symptom:**
Container serves fresh JavaScript/CSS files, but requests through Caddy proxy serve stale versions.

**Root Cause:**
Caddy maintains persistent HTTP keep-alive connections to upstream backends for performance (connection pooling). When a new container replaces an old one on the same port, Caddy's existing connections may still be pointed at stale state. This causes:
- Direct container access (`curl localhost:8081/...`) returns NEW content ✅
- Through Caddy (`curl https://domain/...`) returns OLD content ❌

Technical details:
- Caddy's `keepalive_idle_conns_per_host` defaults to 32 connections per upstream
- These persistent connections survive container replacements
- `systemctl reload caddy` gracefully closes old connections and establishes fresh ones

**Diagnosis:**
```bash
# 1. Verify container has new content
docker exec togather-server-blue strings /app/server | grep "YOUR_NEW_STRING"

# 2. Verify direct container access works (bypasses Caddy)
curl -s http://localhost:8081/admin/static/js/FILE.js | grep "YOUR_NEW_STRING"

# 3. Test through Caddy proxy
curl -s "https://${NODE_DOMAIN}/admin/static/js/FILE.js" | grep "YOUR_NEW_STRING"

# If #3 fails but #1-2 pass: Caddy has stale upstream connections
```

**Resolution:**

**Automated (Recommended):**
As of deploy script T043 enhancement, Caddy is automatically reloaded:
1. After deploying new container (closes stale connections before traffic switch)
2. During traffic switching (closes stale connections again for safety)

No manual intervention needed with updated `deploy.sh`.

**Manual (if using older deploy.sh):**
```bash
# Reload Caddy to close stale upstream connections
sudo systemctl reload caddy

# Wait for reload to complete
sleep 2

# Verify new files are served
curl -s "https://${NODE_DOMAIN}/admin/static/js/FILE.js" | sha256sum
```

**Why This Happens:**
- Static files are embedded at Docker build time (`//go:embed` directive in Go code)
- New images contain updated files
- Containers serve fresh files correctly
- BUT Caddy's persistent connections don't automatically reset when upstream changes
- Reload forces Caddy to establish fresh connections to the new container

**Prevention:**
Always use the latest `deploy.sh` which includes T043 automatic Caddy reload.

**Testing Static Files Updated:**
```bash
# Compare checksums (should match after Caddy reload)
curl -s "https://${NODE_DOMAIN}/admin/static/js/FILE.js" | sha256sum
docker exec togather-server-blue sha256sum /app/web/admin/static/js/FILE.js
```

**Note:** This is NOT caching. Caddy does not cache responses by default. The `cache-handler` plugin must be explicitly installed and configured for caching behavior. This issue is purely connection pooling/keep-alive behavior.

---

## Performance Issues

### Issue: Slow Response Times

**Symptom:**
Health checks or API requests take >1 second to respond.

**Diagnosis:**
```bash
# Check database latency
curl http://localhost:8080/health | jq '.checks.database.latency_ms'

# Check database connection pool
curl http://localhost:8080/health | jq '.checks.database.details'

# Check system resources
docker stats togather-server-blue
```

**Common Causes:**

1. **Database connection pool exhausted**
   ```bash
   # Check pool utilization
   curl http://localhost:8080/health | jq '.checks.database.details'
   
   # If acquired_connections is near max_connections:
   # Increase pool size in .env
   DB_MAX_CONNECTIONS=50  # Default: 25
   
   # Restart to apply
    docker compose -f /opt/togather/src/deploy/docker/docker-compose.yml restart
   ```

2. **Database query slow**
   ```bash
   # Enable slow query logging in PostgreSQL
    docker exec togather-db psql -U togather -c \
     "ALTER SYSTEM SET log_min_duration_statement = 1000;"  # Log queries >1s
   
   # Reload PostgreSQL
    docker exec togather-db psql -U togather -c "SELECT pg_reload_conf();"
   
   # Check slow query log
    docker logs togather-db | grep "duration:"
   ```

3. **CPU/Memory constrained**
   ```bash
   # Check resource usage
docker stats togather-server-blue
   
   # If CPU near 100% or memory near limit:
   # Increase limits in docker-compose.yml
nano /opt/togather/src/deploy/docker/docker-compose.yml
   
   # Update:
   # deploy:
   #   resources:
   #     limits:
   #       cpus: '2.0'
   #       memory: 1G
   ```



See [rollback.md](./rollback.md) for rollback procedures and database recovery.

## Getting Help

### Collect Diagnostic Information

When reporting issues, include:

```bash
# 1. Health check output
curl http://localhost:8080/health | jq . > health.json

# 2. Deployment state
jq . /opt/togather/src/deploy/config/deployment-state.json > deployment-state.json

# 3. Recent deployment logs
tail -500 ~/.togather/logs/deployments/<env>_*.log > deployment.log

# 4. Application logs
docker logs togather-server-blue --tail 500 > application.log

# 5. Container status
docker ps -a > docker-ps.txt

# 6. Environment info
cat /opt/togather/.env.production | sed 's/=.*$/=REDACTED/' > env-redacted.txt

# 7. Database migration status
migrate -path /opt/togather/src/internal/storage/postgres/migrations -database "$DATABASE_URL" version > migration-status.txt
```

### Log Locations

- **Deployment logs**: `~/.togather/logs/deployments/<env>_<timestamp>.log`
- **Application logs**: `docker logs togather-server-<slot>`
- **Caddy logs**: `sudo journalctl -u caddy -n 100`
- **PostgreSQL logs**: `docker logs togather-db`
- **Snapshots**: `/var/lib/togather/db-snapshots/`

### Common Log Patterns

Search logs for these patterns:

```bash
# Errors
grep -i "error\|fatal\|panic" <log-file>

# Database issues
grep -i "database\|postgres\|migration" <log-file>

# Authentication issues
grep -i "auth\|jwt\|unauthorized" <log-file>

# Deployment progress
grep "\[INFO\]" <log-file>

# Performance issues
grep -i "slow\|timeout\|latency" <log-file>
```

---

## Additional Resources

- **Migration Troubleshooting**: [migrations.md](./migrations.md)
- **Rollback Procedures**: [rollback.md](./rollback.md)
- **CI/CD Setup**: [ci-cd.md](./ci-cd.md)
- **Quick Start Guide**: [quickstart.md](./quickstart.md)
- **Deployment README**: [deploy/README.md](../README.md)

For production incidents, follow the incident response process in your organization's runbook.

---

**Last Updated:** 2026-06-01

## Snapshot tooling unavailable

Current deployments abort if a verified backup cannot be created; they no longer
skip backup because the host server CLI is missing. If an older deployment logged
`server binary not found, skipping automated snapshot`, it has no automatic recovery
point from that step. Stop before any further mutation and create a verified backup.

Check that the Compose database service resolves to exactly one container and that
the resolved migration `DATABASE_URL` names the intended database. Loopback/socket
targets need compatible host `pg_dump` and `pg_restore`; shared network URLs use the
database container's clients. A host client installed on a workstation does not fix
a remote host. No application-container package installation is needed.

Use the [verified backup helper](remote-deployment.md#snapshot-tooling-and-database-container-fallback)
and retain the private `.dump` plus `.dump.json` evidence. Failed or partial dumps
are removed. `pg_restore_full_read` means full archive readability, not a completed
restore rehearsal. Use `pg_restore` for these custom archives; the old server snapshot
listing and gzip/psql instructions apply only to `.sql.gz` backups.
