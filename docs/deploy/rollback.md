# Rollback Guide

Use this when a deployment fails or health checks stay unhealthy.

## Quick Reference

From your local checkout, use the Make targets to run rollback over SSH.

```bash
make rollback-staging EXTRA_ARGS=--dry-run
make rollback-staging
make rollback-production EXTRA_ARGS=--dry-run
make rollback-production
```

Staging keeps its deployment state in `/opt/togather/src`. The production target
expects the same checkout layout on the provisioned host and prompts for `y` or
`Y` followed by Enter, including for a preview.

From the deployment host, run the script in the checkout that holds the state.

```bash
deploy/scripts/deploy.sh rollback <environment> --dry-run   # show the plan
deploy/scripts/deploy.sh rollback <environment>             # do the rollback
```

That one command resolves the retired slot from deployment state, checks the
image for its version is still on the host, starts the container, waits for
health on its direct port (8081 blue, 8082 green), switches Caddy traffic,
flips deployment state, and stops the outgoing slot.

The version to restore comes from `.previous_deployment` in the deployment state
file, the same source the slot comes from. The history directory is only used to
fill in the exact `docker_image` and the snapshot path; a `previous.json` link
that names a different version is reported and ignored.

`server deploy rollback <environment>` is **not** the same thing: it only
re-points the state file and never starts a container or touches Caddy. Use it
only when you want the state file moved and nothing else.

## Rollback Workflow

1. Preview the plan (read-only, changes nothing):
   ```bash
   deploy/scripts/deploy.sh rollback <environment> --dry-run
   ```
   The plan shows the HTTPS `/version` URL used to verify traffic after the switch.
   Rollback loads `NODE_DOMAIN` from the repository's `.deploy.conf.<environment>`.
   If the file is missing, rollback logs a warning and keeps the current `NODE_DOMAIN`.
   When `NODE_DOMAIN` is unset or empty, the URL defaults to
   `https://<environment>.toronto.togather.foundation/version`.
2. Roll back:
   ```bash
   deploy/scripts/deploy.sh rollback <environment>
   ```
   If deployment state changed during preflight, rollback stops. Preview the
   updated plan before retrying. Rollback rechecks the target image and container
   under the deployment lock because a failed deploy can change either one
   before recording deployment state.
3. Verify health:
   ```bash
   server healthcheck --slot blue --format json
   server healthcheck --slot green --format table
   curl http://localhost:8081/health
   curl http://localhost:8082/health
   ```
4. If health fails, continue with troubleshooting below.

**What rollback changes:**

- ✅ Application code/image and active slot
- ✅ Deployment state metadata
- ❌ Database schema (manual restore if needed)
- ❌ Environment variables
- ❌ External dependencies

If the image for the target version is gone, the rollback refuses and prints the
exact rebuild command instead of starting a slot on the wrong build.

If the container on the target slot was created from a different image than the
version being restored (a deploy that died after recreating the container but
before recording itself), the rollback refuses too. Remove that container and
run the rollback again, which recreates it on the recorded image:

```bash
docker rm -f togather-server-<slot>
deploy/scripts/deploy.sh rollback <environment>
```

## Database Considerations

Restore a snapshot if migrations ran after the target deployment.

Current deployments record a private custom-format `.dump` backup path and adjacent
`.dump.json` evidence in `$HOME/.togather/snapshots`. Verify its checksum and target,
quiesce writers, and plan the restore before executing it. `server snapshot list`
only lists legacy `.sql.gz` backups. To restore a current custom archive using
compatible clients in the target database's network environment:

```bash
# Destructive recovery: DATABASE_URL must identify the intended recovery database.
pg_restore --exit-on-error --clean --if-exists --dbname "$DATABASE_URL" < /path/to/verified-backup.dump
```

The following gzip/psql example applies only to legacy `.sql.gz` CLI snapshots:

```bash
cd /opt/togather/src/deploy/docker
docker compose -f /opt/togather/src/deploy/docker/docker-compose.blue-green.yml down

gunzip -c /var/lib/togather/db-snapshots/<snapshot-file>.sql.gz | psql "$DATABASE_URL"

deploy/scripts/deploy.sh rollback <environment>
```

### Per-feed source identity (migration 000056)

Migration `000056_per_feed_source_provenance` replaces `sources_base_url_unique` with
`sources_base_url_name_unique (base_url, name)`. The per-feed build **requires** that index:
`GetOrCreateSource` uses `ON CONFLICT (base_url, name)`, so rolling the migration back while
the new binary is running makes every ingest fail with

```
no unique or exclusion constraint matching the ON CONFLICT specification
```

Correct order: roll the **application** back first, then run the migration down. The down
migration also fails while multiple sources share a `base_url` (the per-feed state); merge or
delete the extra rows before reverting, and expect historical `event_sources` attribution for
the removed rows to be lost.

### Canonical feed registry (migration 000060)

Migration `000060` adds nullable `sources.feed_url` and its unique index while retaining
`sources_base_url_name_unique` for the previous binary during blue/green cutover and
application rollback. Historical rows are not automatically merged. Canonical
registration uses the new feed key; the older base/name index remains a compatibility
constraint. A conflicting legacy row must be reviewed rather than silently overwritten.

Roll the application back before removing `feed_url`: the new binary requires it.
The down migration removes only the canonical index/column; provenance rows and repaired
references remain. Migration `000061` holds complete attribution/source snapshots
for duplicate attribution consolidation; do not drop that archive after repair. Restore
the pre-deployment snapshot if the data repair itself must be undone. Never delete provenance rows merely to make a rollback index succeed.

### Synthetic event provenance (migration 000064)

The previous server can still write ordinary recurrence series through the
existing unique `event_series.external_key`. Submit synthetic events only after
the previous server has stopped. During application rollback, the previous server
returns existing synthetic events without their marker and can match them during
ordinary ingest. Restore a pre-deployment snapshot if the rollback must exclude
those records.

Roll the application back before running the down migration. The down migration
removes the provenance marker and synthetic series keys while retaining the
events and recurrence schedules. It fails atomically if ordinary and synthetic
pending review entries still share a source and external ID. Resolve those
review entries or restore a pre-deployment snapshot before retrying.
After a failed down migration, inspect the intact schema and follow the
[dirty migration recovery procedure](migrations.md#issue-2-dirty-migration-state)
before retrying; the migration runner can mark its version dirty even though
the transaction rolled back.

### Event license attribution (migration 000066)

Keep an attribution-aware application version in service once the database
contains attribution-required or mixed events. Earlier versions cannot display
contributor notices and their federation feeds can share affected events without
the current license filter. For rollback to a pre-attribution version, restore
a pre-deployment database snapshot and account for event and provenance updates
since the snapshot. Keep the current database backup for recovery. Migration
`000066` refuses to migrate down while event or configured-source attribution
obligations remain. If an attempted down migration marks the version dirty,
inspect the schema and follow [dirty migration recovery](migrations.md#issue-2-dirty-migration-state).

If the licence transition fails before cutover, inspect the migration version
and deployment logs with the outgoing slot stopped. The ordinary deployment
preflight needs a running active slot, so a stopped outgoing slot cannot serve
as the basis for retrying the automated deployment.

For forward recovery, resolve any failed migration and confirm version
`000066` or later is clean. Use the reviewed checkout on the deployment host
and the built attribution-aware image. In a Bash subshell, source
`deploy/scripts/deploy.sh`, call `init_logging <environment>`, run
`validate_config <environment>` and `validate_git_commit`, then call
`acquire_lock <environment>`. Verify which slot is serving traffic and confirm
that the inactive slot is the intended candidate before using these helpers:

- Start or recreate the attribution-aware candidate with
  `deploy_to_slot <environment> <candidate-slot>`, then run
  `validate_health <environment> <candidate-slot>`.
- Run `docker exec togather-server-<candidate-slot> /app/server source preflight --sources /app/configs/sources --json`.
  Resolve any reported conflict before running `sync_sources <environment> <candidate-slot>`.
- On successful sync, run `switch_traffic <environment> <candidate-slot>` and
  `update_deployment_state <environment> active`. End the subshell to release
  the deployment lock. Verify the candidate is serving the migrated events.

If traffic already switched and state recording failed, verify the serving
candidate and repair deployment state under the lock before another rollout.
For recovery using the outgoing application version, keep both app slots and all
writers stopped, restore the verified pre-migration snapshot using the
[database restore procedure](migrations.md), and verify the recorded migration
version before restarting the outgoing slot. Under the deployment lock,
restore the recorded deployment state and Caddy routing to the outgoing slot
if traffic already switched. Verify the outgoing slot's local health and public
routing before reopening traffic. The restore returns data to the snapshot
point. Retain a separate copy of the migrated database if it contains writes
that need reconciliation.

## Troubleshooting

- **No previous deployment found**: first deployment or cleared state; redeploy target version.
- **Health checks fail**: code/schema mismatch or infra issue; check logs and DB connectivity.
- **Traffic does not switch**: Caddy not running or Caddyfile targets wrong port.
- **Container is a different build**: `docker rm -f togather-server-<slot>` then rerun the rollback.
- **`previous.json` names the wrong version**: harmless, the rollback reads the state file; the link advances on the next deployment.
- **Schema mismatch**: restore snapshot or roll back migrations.

```bash
cat /opt/togather/src/deploy/config/deployment-state.json | jq .
docker logs --tail 100 togather-server-blue
docker logs --tail 100 togather-server-green
sudo systemctl status caddy
```

## Recovery

If rollback fails and the service is down:

```bash
cd /opt/togather/src/deploy/docker
docker compose -f /opt/togather/src/deploy/docker/docker-compose.blue-green.yml down

git checkout <known-good-commit>
cd /opt/togather/src
./deploy/scripts/deploy.sh <environment> --force
```

Manual slot switch (only if you know which slot is healthy):

```bash
cat /opt/togather/src/deploy/config/deployment-state.json | jq -r '.current_deployment.active_slot'
sudo nano /etc/caddy/Caddyfile
sudo systemctl reload caddy
```

## Additional Resources

- `server deploy --help`
- `server healthcheck --help`
- `server snapshot --help`
- `deploy/scripts/deploy.sh --help`
- `migrations.md`

## Getting Help

1. Check deployment logs: `~/.togather/logs/deployments/<env>_*.log`
2. Review deployment state: `/opt/togather/src/deploy/config/deployment-state.json`
3. Contact the Togather infrastructure team

---

**Last Updated:** 2026-02-20
