<!-- AGENT:NAV
purpose:~run;agent;scripts;local;test;race;scraper;worktree
lines:90
nav[4]{s,n,name,about}:
11,80,#Verification and worktree setup,~run;agent;scripts;local;test
13,78,##Fast Path,~run;agent;scripts;local;test
51,16,###Scraper-only verification,~run;scraper;affected;changes;full
67,24,###Testing from temporary worktrees,~deploy;worktree;env;docker;local
-->

# Verification and worktree setup

## Fast Path

```bash
# start a background server for local API testing (survives across shell invocations)
make serve          # builds, starts, waits until ready — PID in tmp/serve.pid, log in tmp/serve.log
make serve-stop     # graceful shutdown via PID file

# test locally (foreground, logs to tmp/server.log)
make run

# Pre-commit CI (fast, ~90s)
scripts/agent-run.sh make ci-fast

# Default pre-push CI gate (see scraper-only exception below)
scripts/agent-run.sh make ci

# Default pre-merge race gate (see scraper-only exception below)
scripts/agent-run.sh make test-ci-race

# Targeted tests
scripts/agent-run.sh make test-ci

# Lint
scripts/agent-run.sh make lint

# Workflow/config YAML (same strict gate as CI's "Validate YAML" job;
# needs docker, or a local yamllint/uvx — no longer silently skipped)
scripts/agent-run.sh make lint-yaml

# Format
make fmt

# Rebuild after code changes
make build
```

**Always wrap build/test/lint/long output commands with `scripts/agent-run.sh`** — captures verbose output to `.agent-output/`, shows only summary. Alternatively: `AGENT=1 make test`.

### Scraper-only verification

For changes limited to source configuration or scraper-local extraction and
normalization, run `scripts/agent-run.sh go test ./internal/scraper/...` and
focused tests for affected CLI paths. For source config changes, validate YAML
through the scraper config loader, dry-run the affected sources to check coverage
and event details, and run
`scripts/agent-run.sh go test ./internal/domain/events -run '^TestSourceConfigs_FeedIdentityCollisions$'`.
Run docs lint for affected documentation.

These checks can replace the local fast, full CI and full race gates for an
isolated scraper change. Run race tests for affected packages when the change
touches scraper-local concurrency. Keep the full CI and race gates for changes
to shared code, scheduling, persistence, ingest, or other cross-component
behavior. Required repository checks and branch protections still apply.

### Testing from temporary worktrees

Git worktrees do not include ignored per-checkout files. After adding a worktree,
run `scripts/worktree-setup.sh <worktree-path>` from the main checkout. It links
the root `.env` and `deploy/docker/.env` when present, copies generated embedded
web assets, and creates local output directories. For a fresh clone, run
`scripts/agent-run.sh make webfiles-bootstrap`
before Go checks to generate `web/robots.txt` and `web/sitemap.xml` from tracked
templates. Before `make ci`, ensure both repo-root `.env` (used by Compose
`env_file`) and `deploy/docker/.env` (used for Compose interpolation) are present;
keep these ignored local files out of Git. A staging deploy from a worktree also needs the local
`.deploy.conf.staging` file. After a successful deploy, `deploy.sh` writes
`.agent-keys/staging`; make it available in the worktree for authenticated checks
and operations. Keep credentials in local ignored files, not in Git.

Use a dedicated writable `GOCACHE` if the shared Go cache reports missing entries.
If Go cannot read linked-worktree metadata for VCS stamping, set
`GOFLAGS=-buildvcs=false` for test commands. `make ci` needs network access when
`govulncheck` must fetch an uncached Go vulnerability database.

The race suite includes tests that bind loopback HTTP listeners and use Docker.
Run it in an environment that permits those operations. `operation not permitted`
from a listener or Docker socket is a test-environment failure; inspect the log
for `WARNING: DATA RACE` to identify an actual race-detector report.
