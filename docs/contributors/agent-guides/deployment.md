<!-- AGENT:NAV
purpose:~deploy;deployment;docs;scripts;staging;env;run;agent
lines:28
-->

# Deployment guidance

## Deployment

Environments: **local** → **staging** → **production**. Iterate locally until solid, then confirm on staging before closing work. Production is live.

**Never guess domain names or SSH hosts** — always read from `.deploy.conf.{environment}` (gitignored). `deploy.sh` auto-sources it.

```bash
scripts/agent-run.sh ./deploy/scripts/deploy.sh staging --version HEAD
scripts/agent-run.sh ./deploy/scripts/test-remote.sh staging all
```

- Feature branches: always use `--version HEAD`, never omit it
- New env vars: run `./deploy/scripts/env-audit.sh staging` before deploying
- Deployment evidence belongs in the current release/change handoff; a separate deployment task is not required.

Docs:
- `docs/deploy/remote-deployment.md` — how `deploy.sh` works, options, first-time setup
- `docs/deploy/deployment-testing.md` — post-deploy verification checklist
- `docs/deploy/env-management.md` — adding/changing env vars
- `docs/deploy/rollback.md` — when health checks fail
- `docs/deploy/troubleshooting.md` — diagnosing failures
