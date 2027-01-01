<!-- AGENT:NAV
purpose:~run;agent;scripts;local;test;race;scraper;worktree
lines:138
nav[5]{s,n,name,about}:
12,127,#Verification and worktree setup,~run;agent;scripts;local;test
14,125,##Fast Path,~run;agent;scripts;local;test
52,19,###Scraper-only verification,~run;scraper;affected;changes;full
71,25,###Testing from temporary worktrees,~deploy;worktree;env;docker;local
96,43,###Offline scraper regression corpus,~scraper;offline;fixtures;replay;golden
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
For each added or changed source, run the
[offline scraper regression corpus](#offline-scraper-regression-corpus).
Add or update a case when the affected source is replayable. Run docs lint for
affected documentation.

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

### Offline scraper regression corpus

The corpus replays saved HTTP responses through the configured-source dry run
and compares the normalized events, counts, and quality warnings against
checked-in expectations. It needs no database, API credentials, browser, or
live HTTP requests. Run it from the repository root:

```bash
scripts/agent-run.sh go test ./internal/scraper -run '^TestScraperRegressionCorpus$' -count=1
```

Add a directory under
[the regression corpus](../../../internal/scraper/testdata/regression) for
each scenario:

- `source.yaml` contains the scraper configuration under test. The harness
  loads this file directly. When editing production or draft YAML, carry the
  relevant changes into the case copy. Prefer small
  synthetic fixtures or sanitized captures. Remove credentials and private
  event details before saving files.
- `requests.json` is an array of responses keyed by `method` and full `url`,
  including its query string. Each entry names a `response_file` in the case
  directory and can set `status` (defaults to 200), response `headers` (arrays
  of strings), and a case-relative
  `body_file` for an exact request-body match. Omit `body_file` for requests
  with an empty body. Include every request, including redirects and detail
  pages. Repeat entries for repeated identical requests. Unexpected requests
  and unused responses fail the case.
- Optional `clock.txt` sets the event clock for the case to an RFC 3339
  timestamp. By default, replay uses January 1, 2026 at 00:00 UTC.
- `expected.json` contains the expected output. To add it or intentionally
  refresh it, review the resulting diff after running:

  ```bash
  UPDATE_SCRAPER_REGRESSION=1 scripts/agent-run.sh go test ./internal/scraper \
    -run '^TestScraperRegressionCorpus$/^case-name$' -count=1
  ```

Use HTTP-based sources in the corpus. It rejects Rod browser routes and ICS
configurations with
`insecure_skip_verify: true`. Exercise Rod navigation and rendering with
browser tests, and use live dry runs to verify current source markup and
reachability.
