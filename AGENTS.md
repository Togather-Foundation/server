# Agent Instructions

Go 1.24+ SEL backend (Togather server). PostgreSQL 16+/PostGIS, SQLc, River, net/http ServeMux.

## Defaults

- Spec driven red/green TDD.
- Use parallel tools whenever applicable.
- Track work in the contributor’s configured issue tracker or task system. No particular tracker, board, or tracking MCP service is required by this repository.
- Use `context7` MCP server for external library docs.
- Act without confirmation unless blocked by missing info or irreversibility.
- When stuck (cryptic errors, multiple failed approaches): escalate via Task tool with `subagent_type: "diagnose"`.
- **Logging:** Use `zerolog` for HTTP handlers, services, and domain code (inject via constructors, never use global `zerolog/log`). `internal/config/logging.go` is the sole intentional exception — it sets the global `log.Logger` during server initialization. Use `log/slog` for River job queue workers only (injected, with `slog.Default()` as nil-guard fallback). See `docs/contributors/development.md` for full conventions.

## Documentation First

Before planning or writing code, search the project docs:

- `docs/` — architecture, API design, interop profile, operations, deployment
- `specs/` — Spec artifacts (constitution → spec → tasks); source of intent for every feature
- `@specs/AGENTS.md` — read before writing or reviewing any plan, spec, or task document
- `@internal/storage/postgres/AGENTS.md`, `@web/AGENTS.md`, `@tests/AGENTS.md`, `@tests/e2e/AGENTS.md` — read before touching files in those directories

When a change affects public behavior or operator workflows, update the relevant docs,
examples, and skills in the same branch. Before handoff, give the base/head or working
diff to the read-only `docs-reviewer` subagent and address its findings. If delegation
is unavailable, use the [review checklist](agents/agents/docs-reviewer.md) yourself.
Run `scripts/agent-run.sh make lint-docs` for affected docs or examples. Internal-only
changes need docs edits only when they invalidate existing guidance.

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
the root `.env`, copies generated embedded web assets, and creates local output
directories. For a fresh clone, run `scripts/agent-run.sh make webfiles-bootstrap`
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

## Repo-Specific Constraints

**API changes — update the spec:**
- Any new or modified HTTP endpoint **must** be reflected in `docs/api/openapi.yaml` before the work is closed.
- `make lint-openapi` enforces this — CI will fail if the spec is invalid.
- OAS 3.1 note: use `type: [string, 'null']` instead of `nullable: true`.

**Generated files — never edit directly:**
- `internal/storage/postgres/*.sql.go`, `querier.go` and `models.go` — run `make sqlc` after changing `.sql` files
- `make sqlc-check` regenerates and fails if committed output drifts; `ci` and `ci-fast` both run it
- `web/` static assets are Go-embedded; changes require rebuild

**Migrations — use `make` targets only:**
```bash
make migrate-up        # never: direct `migrate` binary (not in PATH)
make migrate-down      # rolls back ONE migration
make migrate-river     # River job queue schema
```
Create new migration: `migrate create -ext sql -dir internal/storage/postgres/migrations -seq <name>`

**Configuration — keep values DRY:**
- Runtime tunables (limits, thresholds, timeouts) belong in `internal/config/config.go` — add a typed field to the relevant struct (e.g. `RateLimitConfig`) and wire it via `getEnvInt`/`getEnvFloat`/`getEnv` with a sensible default.
- Pass the value into constructors (`NewFooService(repo, cfg.X)`) rather than hardcoding constants inside domain packages.
- If you find a magic number in domain code that an operator might reasonably want to change, move it to config in the same PR.
- **OpenAPI spec must reflect config-tunable defaults:** if an endpoint behaviour (rate limit, batch size, threshold) or schema constraint (minLength, maxLength) is controlled by an env var, the relevant `description` in `docs/api/openapi.yaml` must mention the env var name and its default (e.g. `configurable via RATE_LIMIT_SUBMISSIONS_PER_IP_PER_24H, default 20`). This applies to both endpoint descriptions and individual schema property descriptions. The lint test in `internal/config/openapi_lint_test.go` enforces a manifest of known tunables — add new entries there whenever you add a new guard.


- HTTP handlers stay thin — business logic in `internal/domain/`
- Feature packages: `internal/domain/{events,places,organizations,...}`
- Storage: `internal/storage/postgres/` (SQLc queries + repositories + migrations)
- Auth: `internal/auth/` — JWT + API keys
- Scraper: `internal/scraper/` — three-tier (JSON-LD → Colly CSS → Rod headless)

**SEL requirements (non-negotiable):**
- CC0 license defaults on ingested events
- RFC 7807 error envelopes: `type`, `title`, `status`, `detail`, `instance`
- `Accept: application/ld+json` content negotiation on all event endpoints
- Preserve source provenance (JSONB payloads); avoid lossy conversions
- Error wrapping: `fmt.Errorf("...: %w", err)`

**Testing:** see `tests/AGENTS.md`.

## Task Tracking and Review

Use the task and review tools configured for the current contributor or session.
Keep personal board names, dispatch profiles and MCP settings in local configuration,
not in repository requirements. If no tracker is available, record the scope,
verification and remaining work in the change description or handoff.

- Work items should include the goal, acceptance criteria, affected files,
  constraints and source of the request. Preserve returned IDs when using a tracker.
- Work on a feature branch, never directly on `main` for implementation changes:
  `git checkout -b <type>/<short-description>` (include a ticket ID when available).
- Coordinate ownership before editing shared work. Do not take over another
  contributor's active task or review without authorization.
- Finish implementation, docs and relevant checks, then push before requesting
  review. Include repository, branch, full commit SHA, changed scope and evidence.
- Use the configured review process. A queued or running review is not approval.
  Read the complete verdict; resolve requested changes and submit the new revision.
  Merge only the approved revision after all reviews sharing the branch clear.
- After requesting review, delegate delivery to a lower-cost subagent using
  [land-reviewed-work](skills/land-reviewed-work/SKILL.md). Give it the ticket,
  exact pushed SHA, check evidence, and authorized landing and deployment scope.
  The subagent owns waiting, merge checks, Git operations, tracker updates,
  cleanup, and any authorized deployment and verification.
- Keep the parent responsible for requested changes and actionable blockers.
  If approval from the user is needed, ask once after all reviews pass with a
  consolidated report and the exact proposed actions. With authorization already
  given, finish delivery and report the verified result without another check-in.
- Announce review handoff once. Report actionable verdicts, blockers, meaningful
  evidence or requested status; avoid repeated unchanged-status updates. Use
  supported notifications or cursored polling, inspect truncation, and preserve
  review identity, pushed SHA and pending merge/cleanup work across suspension.
- Consult live tool documentation for state transitions, claim expiry, review
  routing and result limits. Report missing capabilities/configuration rather
  than guessing service-specific arguments or reviewer names.
- Never put credentials in work items or handoffs — write `***`.

See [review handoff and waiting](docs/integration/kanban-review.md) for generic
handoff guidance and optional Hermes integration notes.

## Session Close Protocol

Work is not complete until documentation is updated and `git push` succeeds.
Update any configured tracker after pushing so reviewers can inspect the commit.

```bash
scripts/agent-run.sh make ci-fast     # default for code changes (see scraper-only exception)
git pull --rebase
git push
git status                            # must show "up to date with origin"
# Request review through the configured process, with repo/branch/SHA and checks.
# Delegate the review wait and authorized delivery through land-reviewed-work.
scripts/agent-cleanup.sh              # remove agent output files
```

Report pending review or merge responsibilities honestly; a handoff is not a
completed delivery. Remove your work branch once it is merged to main.

**Commit messages** use Conventional Commits and must include a `Generated-by` trailer:

```
feat(scope): short description

Generated-by: <your-model-name>
```

Types: `feat`, `fix`, `docs`, `test`, `refactor`, `chore`. Scope is optional (e.g. `scraper`, `events`, `deploy`).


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

## Scraper Source Configuration

When asked to add, fix, or debug a scraper source config:

1. **Use the `configure-source` workflow** — `/configure-source <URL>` in OpenCode or
   `$configure-source <URL>` in Codex — to orchestrate platform detection, DOM inspection,
   selector validation, and YAML writing. It dispatches `scraper-worker` subagents in
   parallel for batch URLs.
2. **For single-source deep work**, delegate to the `scraper-worker` custom agent.
3. **After writing configs**, sync to DB: `server scrape sync` (YAML changes are ignored
   at runtime until synced — the scraper reads from the database by default).
4. **To inspect scraper health**, use `server scrape failures` — queries the admin
   diagnostics API and shows failing sources with full error messages. Use the
   [staging JWT example](docs/integration/source-discovery.md#inventory).

Key docs:
- `docs/integration/scraper.md` — full scraper guide including config storage model and CLI reference
- `docs/integration/event-platforms.md` — platform recognition cheatsheet (read before inspecting a new site)
- `configs/sources/README.md` — YAML config format and field reference

Do NOT manually write scraper configs from scratch — always use the `configure-source`
workflow or `scraper-worker`, which handle platform detection, tier selection, live
validation, and org database lookup.

The `domain` field sets the default `event_domain` (`arts`, `music`, `culture`, `sports`, `community`, `education`, `general`) for all events from a source.

- **Source registry identity is the normalized feed URL.** `sources.feed_url` is the unique canonical key and `base_url` contains the full normalized feed URL, including path. Names are labels; ingest and config sync share the resolver, so renaming a config reuses its row even before its first event. Legacy mixed-feed catch-alls are reconciled explicitly with `server source reconcile` (preview first; `--confirm` applies). Payload/history collisions and policy conflicts are retained and reported. `source prune-empty` protects configured rows, references and operator metadata. See [Per-Feed Provenance and Source Identity](docs/integration/scraper.md#per-feed-provenance-and-source-identity).
- **Event identity is `(feed URL, sourceEventId)`, where the feed URL is the validated `scheme://host/path` form (query and fragment are stripped before storage) compared with trailing slashes ignored on both sides.** Ingest matches an already-ingested event on `event_sources.source_url` + `source_event_id`, never on the `sources` row — a feed used to acquire two source rows, and row-scoped identity duplicated every event from that feed. Two configs that differ only by query are therefore the **same** feed (the five TPL BiblioCommons views, the two Lu.ma views) and shared events dedupe together; `TestSourceConfigs_FeedIdentityCollisions` fails if a new config collapses onto an existing feed identity without an allowlist entry and a reason. The stored URL is never rewritten after validation (many legacy rows carry a trailing slash and still match). The feed that owns the id is authoritative for the **name**, so a rename in a feed renames that event instead of creating a second one; every other field keeps the existing trust-based auto-merge and ingest never moves dates. A rename therefore overwrites an admin-edited name — a known temporary conflict with curator protection (`specs/006-curator-protection/plan.md`). The same id from a different feed is a different event. See [Event Identity](docs/integration/scraper.md#event-identity-feed-url-sourceeventid) and `internal/domain/events/feed_identity.go`.
- **Duplicate keys prefer a live twin when one exists.** Tombstone resolution (`events.merged_into_id`) is not checked on ingest yet — that is the open gap in `specs/006-curator-protection/plan.md`. Do not add a `deleted_at IS NULL` filter: after a consolidation the retired event keeps the `event_sources` rows, so filtering would re-create the occurrences that were deliberately retired.
- **Recurring-but-legitimate feeds:** use `suppress_review_warnings` when a benign warning fires on nearly every event (e.g. `cross_week_series_companion` on a public-library calendar) instead of repeated batch approval. Canonical allowlist: [Per-source review-warning suppression](docs/integration/scraper.md#per-source-review-warning-suppression) — `cross_week_series_companion`, `low_confidence`, `missing_description`, `missing_image`, `multi_session_likely`; the doc wins if copies differ. Duplicate, boundary and date-plausibility codes are rejected. Warnings are still generated; they are stored only on review entries created for another reason, and a suppressed code that was present is audit-INFO-logged. Suppression is not retroactive: it only affects future ingest, so clear the items already queued for that source (`server review batch --source <source-uuid> --action approve`).
- **Big feeds:** `scraper_config.max_batch_size` is the per-run event cap for scheduled scrapes (a global setting; ingest POST chunking is separate and fixed), and `SCRAPER_SOURCE_JOB_TIMEOUT_SECONDS` is a global env var that wraps scrape + ingest. Set both for large inventories. Only `bibliocommons_rss` emits `max_pages_reached` / `result_truncated_by_limit`; ICS, JSON-LD/CSS and sitemap (`max_urls`) truncate silently, so compare a dry run's found count against `max_batch_size` / `--limit` (for sitemap, use the `sitemap_total` / `scraping` discovery log). See [Coverage caps and truncation warnings](docs/integration/scraper.md#coverage-caps-and-truncation-warnings).

## Entry Points

- `cmd/` — binary entrypoint
- `internal/api/` — HTTP routing + handlers
- `internal/domain/` — business logic by feature
- `internal/storage/postgres/` — SQLc queries, repos, migrations
- `tests/` — integration, contract, e2e, performance
- `specs/` — Spec Kit artifacts (source of intent: constitution → spec → tasks)

<!-- AGENT:NAV
purpose:Index of markdown files with agentmap nav blocks:
files[24]{path,lines,about}:
SETUP.md,53,install;opencode;agent;env;https;kit;local;openskills
agents/agents/
docs-reviewer.md,34,behavior;changes;check;code;documentation;guide;review;agent
docs/
README.md,202,2026;api;admin;guide;living;interop;integration;sel
docs/admin/
admin-ui-overview.md,273,class;div;admin;page;api;nav;tabler;html
docs/architecture/
event-review-workflow.md,803,review;event;pending;admin;events;companion;duplicate;queue
docs/contributing/
commits.md,195,scope;change;changes;breaking;fix;add;commit;events
docs/contributors/
README.md,122,test;agents;development;tests;agent;guide;race;architecture
agent-tooling.md,116,codex;agents;repository;mcp;configuration;skills;configure;files
architecture.md,1480,event;events;api;json;data;sel;artsdata;https
development.md,552,validation;logger;server;pyshacl;ttl;log;shacl;event
security.md,583,security;admin;rate;server;api;key;data;agent
docs/contributors/meta/
agent_workflows.md,211,code;commits;test;beads;docs;lines;tests;feb
docs/deploy/
releasing.md,410,release;version;deploy;github;validation;staging;git;rollback
docs/integration/
ics-feeds.md,607,ics;event;feed;series;source;url;run;events
kanban-review.md,97,review;reviewer;branch;ticket;default;detail;handoff;revision
scraper.md,2419,source;url;event;events;scrape;sources;server;scraper
source-discovery.md,188,node;discovery;maintenance;repair;inventory;ledger;platform;draft
tg-review.md,581,review;server;batch;evt;name;queue;date;event
docs/operations/
source-feed-reconciliation-retrospective.md,174,source;rows;run;repair;backup;cleanup;separate;identity
skills/agentmap-maintain/
SKILL.md,38,nav;files;agentmap;block;read;agent;lines;markdown
skills/land-reviewed-work/
SKILL.md,118,review;merge;ticket;landing;return;reviewed;push;target
skills/release/
SKILL.md,333,release;version;changelog;github;data;deploy;run;changes
skills/togather-review/
SKILL.md,288,source;server;review;togather;key;batch;queue;api
skills/togather-review/references/
cli-reference.md,37,review;server;series;batch;queue;source;group;sources
-->
