# Remote Deployment Guide

This guide covers using `deploy.sh --remote` for zero-downtime deployments to staging and production servers.

## Overview

Remote deployment enables developers to deploy directly from their local machine to remote servers using SSH. The script automatically:

- Clones/updates the git repository on the server
- Builds Docker images for blue-green deployment
- Runs database migrations safely
- Performs health checks
- Switches traffic via Caddy
- Provides automatic rollback on failure

## Prerequisites

Before source-policy checks, cache pruning or image building, `deploy.sh` validates
the selected environment file with `docker compose config --quiet` and requires
exactly one running `togather-db` service in that same Compose context. With
migrations enabled, it also checks the resolved PostgreSQL target and availability
of the backup tools in the appropriate host/container context. These checks read
configuration and service state; they do not create a backup or modify the database.
Failures report the failed check without printing resolved configuration or secrets.

After the build, deployment resolves the database target and service again before
creating the fresh, fully verified backup. A changed target or container stops the
deployment. Early preflight success cannot substitute for backup verification.
`--skip-migrations` retains Compose/service validation while skipping backup-target
and backup-tool checks, the backup itself, and migrations.

Deployments check incoming source policy before cache pruning or image building.
The gate runs `source preflight --json` using the existing active image and database
network, with the current checkout's `configs/sources` mounted read-only. The gate
uses the active container's runtime `DATABASE_URL`, since Compose can override the
host-facing URL in the env file; a missing runtime URL stops deployment. The URL
is passed through the environment without logging its value. Any policy,
ownership, connection or command failure stops deployment before the build. Resolve
policy conflicts explicitly. The [one-time Toronto licence rollout](#one-time-toronto-licence-rollout)
handles the correction made by migration `000066`.

The active image must already support `source preflight`. **First rollout
limitation:** older images cannot run this automatic gate. Use the
[one-time manual rollout](#one-time-rollout-from-an-image-without-preflight) below
to run the real check with a current standalone CLI before replacing the old image.
There is no automatic binary bootstrap or silent skip. A missing active container
likewise requires the installation procedure first.

### On Local Machine
- Git repository cloned
- SSH access to target server
- Deploy user credentials (deploy keys configured)

### On Remote Server

**Quick Setup (Recommended):**
```bash
# One command to provision server and install application
./deploy/scripts/provision.sh deploy@server staging --with-app
```

**Manual Setup:**

The server must be prepared before first deployment. Either:

**Option A: Use provision.sh --with-app (Fastest)**
```bash
./deploy/scripts/provision.sh deploy@server staging --with-app
```
This provisions the server AND installs the application in one command.

**Option B: Use provision.sh + install.sh (Manual Control)**
```bash
# 1. Provision server infrastructure
./deploy/scripts/provision.sh deploy@server staging

# 2. Install application
make deploy-package
scp dist/togather-server-*.tar.gz deploy@server:~/
ssh deploy@server "cd togather-*/ && sudo ./install.sh"
```

**What must be in place:**
- Docker and Docker Compose installed
- Caddy reverse proxy configured (for blue-green traffic switching)
- SSH access for deploy user with sudo privileges
- `install.sh` run at least once (sets up directories, database, initial deployment)

**After prerequisites are met:**
- `deploy.sh --remote` can be used for all subsequent deployments
- Git repository will be auto-cloned to `/opt/togather/src/` on first deployment
- Blue-green deployments will work automatically

## Environment preparation for a manual rollout

Run host-side commands from the target checkout on the deployment host. Read the
SSH destination from the local `.deploy.conf.<environment>`; the examples below
use staging. Check capacity with `df -h / /opt/togather`, `df -i /`, and
`docker system df` before building. Measure available space before deciding on
cleanup; do not remove unrelated containers or volumes.

There are two database connection contexts: host migrations/backups use the
selected env file's `DATABASE_URL` (often `localhost:5433`). Compose publishes
PostgreSQL on the host's IPv4 loopback address, with host port `5433` by default.
The app and preflight
use the active container's runtime URL (normally `togather-db:5432`). Keep each URL
in its own network context. Do not rewrite the host env file to make preflight work.

Backup service discovery passes the selected environment file explicitly to
Compose with `--env-file`, so interpolation of `ADMIN_PASSWORD`, `JWT_SECRET`, and
`POSTGRES_PASSWORD` works without exporting those settings in the calling shell.
The backup target still comes from that same file's resolved migration URL. This
diagnostic checks the chosen file and service discovery without exposing credentials:

```bash
(
  cd /opt/togather/src
  rollout_env_file=deploy/config/environments/.env.staging
  docker compose --env-file "$rollout_env_file" \
    -f deploy/docker/docker-compose.yml ps -q togather-db
)
```

Do not enable shell tracing or print the env file/`docker compose config` output.
Compose configuration and initial service-discovery errors stop deployment before
the image build. If the fresh service check or backup verification fails after
building, deployment stops before migrations or a traffic switch. Keep traffic on
the old slot and resolve the failure before retrying. Build timestamps can cause a
retry to compile again even at the same commit; budget for another build.

## One-time rollout from an image without preflight

This is a manual transition for an already installed server, validated on staging
on 2026-11-14. Ordinary later rollouts use the updated active image directly.
A new installation still requires the installation procedure above.

Use the exact reviewed checkout on both machines. First run `make webfiles-bootstrap`
locally: a clean checkout lacks the gitignored web files required by Go embeds.
Then prepare a static CLI with
`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /tmp/togather-preflight ./cmd/server`
(wrap both commands with `scripts/agent-run.sh` for agents). Confirm `uname -m` on the target
first; the example architecture requires `x86_64`. Transfer the executable to an
operator-owned temporary path on that host. Keep its checksum with the target
commit in the handoff. Do not replace the running app's binary or install software
inside its container.

After checking out that reviewed commit on the host, run this block as a standalone
Bash command. Set `rollout_cli` to the absolute path of the transferred executable:

```bash
(
  cd /opt/togather/src
  source deploy/scripts/deploy.sh
  rollout_cli=/tmp/togather-preflight
  test -x "$rollout_cli"
  docker() {
    if [[ "$1" == run && "$*" == *' source preflight '* ]]; then
        shift
        command docker run \
          --mount "type=bind,src=${rollout_cli},dst=/app/server,readonly" "$@"
    else
        command docker "$@"
    fi
  }
  init_logging staging
  deploy staging false false
  # Verify the ordinary gate needs no temporary CLI after successful deployment.
  unset -f docker
  preflight_sources staging
)
```

The subshell confines `deploy.sh`'s `set -euo pipefail` and EXIT/INT/TERM traps.
Its exit releases the deployment lock on success or failure. After a failure,
resolve the cause and retry the whole block in a fresh subshell; do not retain a
sourced deployment shell or forcibly clear another deployment's lock.

The override adds only a read-only executable mount to the one-shot preflight
container. It retains the active network/runtime database URL, incoming config
mount, real policy check, and failure status. The rest of `deploy` still runs its
lock, build, verified backup, migrations, sync, health and traffic checks. Do not
replace the gate with a successful no-op or use `--force`/`--skip-migrations` to get
past a failure. Remove the temporary executable after the ordinary gate passes.

Finish with the [post-deployment checks and handoff](deployment-testing.md#quick-reference-for-agents).
For rare source reconciliation, follow the separate
[offline maintenance procedure](../../specs/003-scraper/source-repair-coordination.md):
all writers must stop/drain while PostgreSQL stays running. Deployment alone does
not require that repair outage.

## One-time Toronto licence rollout

For the first upgrade to migration `000066` on an existing node, schedule a
maintenance window and pause other database writers. Run the reviewed revision
with the transition flag:

```bash
./deploy/scripts/deploy.sh staging --version <reviewed-commit> --toronto-license-transition
```

The outgoing image runs its usual source policy preflight with the incoming
YAML. For that check only, a temporary copy presents the previous licence for
the exact Toronto feed. The gate still checks every other source and all
registry policy and ownership conflicts. This transition requires an outgoing
image with `source preflight` support. It also requires the deployment lock and
a verified snapshot.

After building the candidate image, deployment stops the outgoing slot, takes
and verifies the snapshot, and runs migration `000066`. The candidate checks
the complete incoming source configuration against the migrated database
before syncing sources or switching traffic. The maintenance window lasts
until cutover. Run subsequent deployments without the transition flag.

If the backup fails, the script tries to restart the outgoing slot against the
unchanged database. If migration has begun or the deployment is interrupted,
keep the outgoing slot stopped and follow the
[migration 000066 recovery procedure](rollback.md#event-license-attribution-migration-000066).

## Snapshot tooling and database-container fallback

Before migrations, `deploy.sh` now requires a successful verified backup. Missing
clients/container, dump failure, unreadable archive, missing evidence or a mismatched
artifact aborts before migrations and traffic switch. Neither `--force` nor
`VALIDATE_SNAPSHOT=false` bypasses this check. `--skip-migrations` deliberately skips
both migrations and this automatic backup; it does not authorize an unbacked data repair.

The supported `deploy/scripts/snapshot-db.sh` helper creates PostgreSQL custom-format
`.dump` files with private `.dump.json` evidence, using the exact resolved migration
`DATABASE_URL`. It selects host clients for loopback/socket/encoded/multi-host targets
and database-container clients for ordinary shared network hostnames. Host client
versions must support the server's dump format. Container selection comes from the
configured Compose database service, not the application image. An unavailable client
or unreachable target fails closed; localhost is never guessed or translated between
network namespaces. No host server CLI or software installation inside the app is needed.

Backups are written under the deployment user's `$HOME/.togather/snapshots`, outside
application containers, with files mode `0600` and new directories mode `0700`. The
JSON evidence contains path, byte count, SHA-256, format, client mode, deployment refs
and `verification: pg_restore_full_read`. The helper reads every archive entry with
`pg_restore --exit-on-error --file=/dev/null`; it does not execute a restore. A full
isolated restore rehearsal remains a separate recovery check.

`server snapshot list` and `cleanup` manage the older `.sql.gz` CLI snapshots, not
these custom archives. Inspect `.dump.json` evidence in the private host directory
and manage retention separately (the deployment policy is seven days; retain a
required recovery point longer). The previous deprecated `snapshot-db.sh` wrapper's
legacy arguments are no longer supported; use `server snapshot` for `.sql.gz` operations
or the helper's explicit `--container`, `--output-dir`, `--reason` arguments.

For a standalone data repair, source the same trusted database environment as the
mutation command and run the helper immediately before the repair. The repair CLI
itself does not enforce this gate. Retain the evidence and verify the target before
confirming the repair:

```bash
# Run on the deployment host after sourcing its trusted DATABASE_URL.
db_container_id=$(docker compose -f deploy/docker/docker-compose.yml ps -q togather-db)
bash deploy/scripts/snapshot-db.sh --container "$db_container_id" \
  --output-dir "$HOME/.togather/snapshots" --reason pre-repair
```

The manual database-container fallback below is also useful when debugging tooling;
it backs up that container's configured database, so independently verify that it is
the database the repair will mutate.

Connect to the deployment host using `SSH_HOST`/`SSH_USER` from the appropriate local
`.deploy.conf.<environment>`; do not guess a host. Run the following **on that host**
after verifying the database container name against the deployed Compose configuration
(`togather-db` in the standard deployment):

```bash
set -euo pipefail
umask 077
source_backup_dir="$HOME/.togather/snapshots"
mkdir -p "$source_backup_dir"
source_backup_path=$(mktemp "$source_backup_dir/pre-repair-XXXXXX.dump")

# Use the database container's configured user/database, without printing secrets.
docker exec togather-db sh -c \
  'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > "$source_backup_path"

# Inspect the catalog, then read the full archive into SQL output without executing it.
docker exec -i togather-db pg_restore --list < "$source_backup_path" > /dev/null
docker exec -i togather-db pg_restore --exit-on-error --file=/dev/null \
  < "$source_backup_path"
sha256sum "$source_backup_path"
wc -c "$source_backup_path"
```

A failed dump or validation is not a usable backup. The full read checks archive
readability; it does not replace a restore rehearsal. Record the host/path, byte count,
checksum, validation result and repair's before/after report in the operational handoff.
Keep the dump private and outside git. Do not install packages into a running app
container as a persistent fix: rebuilding/replacing it loses those changes. If the
application is intended to own snapshot execution, add its client dependency to the
image build and validate that workflow separately.

See [rollback](rollback.md#database-considerations) before restoring; restore is a
separate operation from validation and can replace current data.

## Basic Usage

### Deploy Current Commit

```bash
cd ~/togather/server
git pull origin main
./deploy/scripts/deploy.sh staging
```

### Deploy Specific Version

```bash
./deploy/scripts/deploy.sh production --version v1.2.3
```

### Deploy Specific Commit

```bash
./deploy/scripts/deploy.sh staging --version abc1234
```

## How It Works

### 1. Local Validation
- Validates local git repository state
- Detects git remote URL (`git remote get-url origin`)
- Resolves target commit/tag to full commit hash

### 2. SSH Connection
- Connects to remote server as specified user
- Checks for git repository at `/opt/togather/src/`

### 3. Repository Setup
- **If repository doesn't exist**: Clones from detected remote URL
- **If repository exists**: Fetches latest changes
- Checks out target commit

### 4. Deployment Execution
- Runs full `deploy.sh` on remote server
- Streams output back to local terminal
- Preserves exit codes

### 5. Blue-Green Deployment (on server)
- Determines inactive slot (blue or green)
- Builds Docker image for inactive slot
- Creates database snapshot
- Runs database migrations
- Deploys to inactive slot
- Runs health checks on new slot
- Syncs scraper source configs to database (before traffic switch)
- Switches Caddy traffic to new slot
- Updates deployment state

## Repository Location

Git repository on server: `/opt/togather/src/`

**First deployment** (auto-clone):
```bash
# deploy.sh will automatically run this on first deployment:
sudo mkdir -p /opt/togather/src
sudo chown deploy:deploy /opt/togather/src
git clone git@github.com:Togather-Foundation/server.git /opt/togather/src
```

**Subsequent deployments** (auto-update):
```bash
# deploy.sh will automatically run this before each deployment:
cd /opt/togather/src
git fetch origin
git checkout <target-commit>
```

## Deployment State

State file location: `/opt/togather/src/deploy/config/deployment-state.json`

Tracks:
- Current active slot (blue or green)
- Last deployment ID
- Last deployed commit
- Deployment timestamp
- Deployment history

## Traffic Switching

Caddy configuration: `/etc/caddy/Caddyfile`

**Blue slot active** (port 8081):
```caddyfile
reverse_proxy localhost:8081 {
    header_down X-Togather-Slot "blue"
}
```

**Green slot active** (port 8082):
```caddyfile
reverse_proxy localhost:8082 {
    header_down X-Togather-Slot "green"
}
```

Caddy automatically creates timestamped backups before each configuration change.

## Verification

### Check Active Slot

```bash
curl -I https://staging.toronto.togather.foundation/health | grep -i slot
# x-togather-slot: blue
```

### Check Running Containers

```bash
ssh deploy@server 'docker ps --filter name=togather-'
# togather-blue    Up 5 minutes   0.0.0.0:8081->8080/tcp
# togather-green   Up 30 minutes  0.0.0.0:8082->8080/tcp
```

### Check Deployment State

```bash
ssh deploy@server 'cat /opt/togather/src/deploy/config/deployment-state.json' | jq
```

## Troubleshooting

### SSH Connection Issues

```bash
# Test SSH connection
ssh deploy@server 'echo "Connection successful"'

# Check SSH key
ssh-add -l

# Test git clone
ssh deploy@server 'git ls-remote git@github.com:Togather-Foundation/server.git'
```

### Repository Issues

```bash
# Check repository state on server
ssh deploy@server 'cd /opt/togather/src && git status'

# Avoid force-resetting the repo. Prefer running deploy.sh again or re-cloning if needed.
```

### Deployment Failures

Check deployment logs:
```bash
ssh deploy@server 'ls -la ~/.togather/logs/deployments/'
ssh deploy@server 'tail -100 ~/.togather/logs/deployments/staging_*.log'
```

Check Docker logs:
```bash
ssh deploy@server 'docker logs togather-blue'
ssh deploy@server 'docker logs togather-green'
```

Check Caddy logs:
```bash
ssh deploy@server 'sudo journalctl -u caddy -n 100'
```

## Rollback

Preview or restore the previous slot from your local checkout.

```bash
make rollback-staging EXTRA_ARGS=--dry-run
make rollback-staging
```

The target reads `SSH_HOST` and `SSH_USER` from `.deploy.conf.staging` and runs
`./deploy/scripts/deploy.sh rollback staging` over SSH in `/opt/togather/src`.
That checkout contains staging's `deploy/config/deployment-state.json` and must
include the rollback subcommand. A production host provisioned with the same
layout uses `make rollback-production` and `.deploy.conf.production`.

See the [Rollback Guide](rollback.md) for verification and recovery steps.

Automated rollback is handled by `deploy.sh` when health checks fail.

## Best Practices

1. **Always test on staging first**
   ```bash
   ./deploy.sh staging --remote deploy@staging.server.com
   # Verify, test, then:
   ./deploy.sh production --remote deploy@prod.server.com
   ```

2. **Use version tags for production**
   ```bash
   git tag v1.2.3
   git push origin v1.2.3
   ./deploy.sh production --remote deploy@prod.server.com --version v1.2.3
   ```

3. **Monitor during deployment**
   - Keep terminal open to see deployment progress
   - Watch metrics/logs in another terminal
   - Have rollback plan ready

4. **Verify after deployment**
   ```bash
   curl https://prod.server.com/health
   curl -I https://prod.server.com/health | grep slot
   ```

## Security

- Uses SSH keys (no passwords)
- Deploy keys with read-only access to repository
- Deploy user has limited sudo permissions (only for Caddy operations)
- All secrets in environment files (never in git)
- Timestamped backups of all configuration changes

## Performance

- Typical deployment time: 2-4 minutes
- Zero downtime throughout deployment
- Database snapshot: ~10-30 seconds (depending on size)
- Docker build: ~1-2 minutes (cached layers speed this up)
- Health checks: ~30 seconds
- Traffic switch: <1 second

## Future Enhancements

- Automated rollback on deployment failure
- Parallel deployments to multiple servers
- Canary deployments (gradual traffic shifting)
- Deployment notifications (Slack, Discord, email)
- Deployment dashboard

## Example Deployment Flow

### Staging Deployment

```bash
# 1. Ensure you're on latest main
cd ~/togather/server
git pull origin main

# 2. Deploy to staging
./deploy/scripts/deploy.sh staging --remote deploy@staging.toronto.togather.foundation

# Output:
# ========================================
# Remote Deployment: staging
# ========================================
# Target server: deploy@staging.toronto.togather.foundation
# Git remote: git@github.com:Togather-Foundation/server.git
# Target commit: abc1234def567890...
# 
# Connecting to remote server...
# ✓ Connected successfully
# 
# Checking for git repository...
# ✓ Repository found at /opt/togather/src
# 
# Fetching latest changes...
# ✓ Repository updated
# 
# Checking out target commit...
# ✓ Checked out abc1234
# 
# Starting deployment on remote server...
# ========================================
# Deployment: staging
# ========================================
# Environment: staging
# Deployment ID: 20260202_174532_abc1234
# Target slot: green (blue is active)
# 
# [1/9] Building Docker image...
# ✓ Image built: togather-server:abc1234
# 
# [2/9] Creating database snapshot...
# ✓ Snapshot created: staging_20260202_174532.sql
# 
# [3/9] Running migrations...
# ✓ Migrations complete
# 
# [4/9] Deploying to green slot...
# ✓ Container started: togather-green
# 
# [5/9] Running health checks...
# ✓ Health check passed
# 
# [6/9] Syncing scraper source configs to database...
# ✓ Sync complete: N created, M updated (total X sources)
# 
# [7/9] Switching traffic to green...
# ✓ Caddy configuration updated
# ✓ Caddy reloaded
# 
# [8/9] Verifying active slot...
# ✓ Verified: green slot active
# 
# [9/9] Updating deployment state...
# ✓ State updated
# 
# ========================================
# Deployment Complete
# ========================================
# Active slot: green (port 8082)
# Previous slot: blue (port 8081)
# Deployment time: 2m 34s
# 
# Verify: curl -I https://staging.toronto.togather.foundation/health

# 3. Verify deployment
curl -I https://staging.toronto.togather.foundation/health | grep slot
# x-togather-slot: green

# 4. Test the deployment
curl https://staging.toronto.togather.foundation/api/v1/events | jq .
```

### Production Deployment

```bash
# 1. Create and push version tag
git tag v1.2.3
git push origin v1.2.3

# 2. Deploy to production
./deploy/scripts/deploy.sh production --remote deploy@prod.toronto.togather.foundation --version v1.2.3

# 3. Monitor deployment
# (keep this terminal open to watch progress)

# 4. In another terminal, monitor logs
ssh deploy@prod.toronto.togather.foundation 'docker logs -f togather-blue'

# 5. After deployment completes, verify
curl -I https://prod.toronto.togather.foundation/health | grep slot
curl https://prod.toronto.togather.foundation/api/v1/events | jq .

# 6. Monitor for any issues
ssh deploy@prod.toronto.togather.foundation 'docker logs -f togather-blue'
```

## Common Scenarios

### First Time Remote Deployment

```bash
# 1. Ensure install.sh was run on server
ssh deploy@server 'ls -la /opt/togather'

# 2. If not, run install.sh first
make deploy-package
scp dist/togather-server-*.tar.gz deploy@server:~/
ssh deploy@server 'cd ~ && tar -xzf togather-server-*.tar.gz && cd togather-server-* && sudo ./install.sh'

# 3. Then run remote deployment
./deploy/scripts/deploy.sh staging --remote deploy@server
```

### Emergency Rollback

```bash
# 1. Check current slot
curl -I https://prod.server.com/health | grep slot
# x-togather-slot: blue

# 2. Previous slot is green, switch back
ssh deploy@prod.server.com 'sudo sed -i "s/localhost:8081/localhost:8082/" /etc/caddy/Caddyfile && sudo systemctl reload caddy'

# 3. Verify
curl -I https://prod.server.com/health | grep slot
# x-togather-slot: green
```

### Deploy Hotfix

```bash
# 1. Create hotfix branch from production tag
git checkout v1.2.3
git checkout -b hotfix/urgent-fix

# 2. Make fix and commit
# ... make changes ...
git add .
git commit -m "fix: urgent hotfix"

# 3. Push hotfix branch
git push origin hotfix/urgent-fix

# 4. Deploy hotfix to staging
./deploy/scripts/deploy.sh staging --remote deploy@staging.server.com --version hotfix/urgent-fix

# 5. Test thoroughly

# 6. Deploy to production
./deploy/scripts/deploy.sh production --remote deploy@prod.server.com --version hotfix/urgent-fix

# 7. Create hotfix tag
git tag v1.2.4
git push origin v1.2.4

# 8. Merge back to main
git checkout main
git merge hotfix/urgent-fix
git push origin main
```

---

For additional help:
- [Deployment Guide](../../DEPLOY.md) - General deployment guide
- [Troubleshooting](troubleshooting.md) - Common issues
- [Rollback Guide](rollback.md) - Detailed rollback procedures
- [Best Practices](best-practices.md) - Deployment best practices

---

**Last Updated:** 2026-02-20
