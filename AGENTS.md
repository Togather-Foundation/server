<!-- AGENT:NAV
purpose:~docs;internal;contributors;agent;api;domain;spec;storage
lines:87
nav[5]{s,n,name,about}:
12,76,#Agent Instructions,~docs;internal;contributors;agent;api
16,11,##Defaults,~docs;read;work;agent;relevant
27,11,##Task-specific guidance,~contributors;docs;agent;guides;scraper
38,42,##Repo-Specific Constraints,~internal;config;migrate;openapi;api
80,8,##Entry Points,~internal;spec;api;artifacts;binary
-->

# Agent Instructions

Go SEL backend (Togather server). PostgreSQL 16+/PostGIS, SQLc, River, net/http ServeMux.

## Defaults

- Use injected `zerolog` in HTTP handlers, services, and domain code; use injected `log/slog` for River workers. See [logging conventions](docs/contributors/development.md).
- Spec driven red/green TDD. Search `docs/` and `specs/` before planning or coding.
- Read nested instructions before working in `specs/`, `internal/storage/postgres/`, `web/`, `tests/`, or `tests/e2e/`.
- After requesting review, delegate waiting and authorized delivery to a lower-cost agent using [land-reviewed-work](skills/land-reviewed-work/SKILL.md).
- Use a feature branch for implementation; preserve other contributors' work. Track work using the configured task system, or document scope and verification in the handoff.
- Search with `rg` before opening large files and read the relevant sections. Cap the combined output of batched reads.
- Wrap build, test, lint, and long-output commands with `scripts/agent-run.sh`. Read the summary first and retrieve relevant log lines as needed.
- For public behavior or operator workflow changes, update relevant docs, examples, and skills; request a read-only docs review before handoff (or use [the checklist](agents/agents/docs-reviewer.md) if delegation is unavailable). Run `scripts/agent-run.sh make lint-docs` for affected docs or examples.

## Task-specific guidance

Read the relevant guide when the task calls for it:

- [Verification and worktree setup](docs/contributors/agent-guides/verification.md): test gates, scraper-only checks, local server, and worktree setup.
- [Task tracking, review, and delivery](docs/contributors/agent-guides/delivery.md): branch, commit, push, review, and handoff requirements.
- [Deployment](docs/contributors/agent-guides/deployment.md): staging and production workflow.
- [Admin API access](docs/contributors/agent-guides/admin-access.md): credentials, remote commands, and tokens.
- [Scraper source configuration](docs/contributors/agent-guides/scraper-sources.md): required workflow, source identity, and operational constraints.
- [Development conventions](docs/contributors/development.md), [architecture](docs/contributors/architecture.md), and [testing](docs/contributors/testing.md).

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

## Entry Points

- `cmd/` — binary entrypoint
- `internal/api/` — HTTP routing + handlers
- `internal/domain/` — business logic by feature
- `internal/storage/postgres/` — SQLc queries, repos, migrations
- `tests/` — integration, contract, e2e, performance
- `specs/` — Spec Kit artifacts (source of intent: constitution → spec → tasks)
