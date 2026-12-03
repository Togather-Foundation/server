---
name: release
description: Cut and deploy a Togather SEL Server release after validating CI, changelog, tags, and staged rollout requirements.
---
<!-- AGENT:NAV
purpose:release;version;changelog;github;data;deploy;run;changes
lines:344
nav[15]{s,n,name,about}:
26,319,#Release Workflow,release;version;changelog;github;data
31,9,##Overview,~release;data;production;automated;changelog
40,8,##Prerequisites,~main;auth;authenticated;branch;changes
48,29,##Step 1: Pre-Release Validation,~run;main;branch;current;git
77,21,##Step 2: Gather Release Data,~data;release;gather;collects;git
98,74,##Step 3: Generate Changelog,~changelog;release;changes;data;breaking
172,13,##Step 4: Review and Edit,~breaking;changes;major;minor;patch
185,21,##Step 5: Execute the Release,~version;release;commit;script;tag
206,16,##Step 6: Watch the GitHub Release,~github;release;actions;binary;foundation
222,41,##Step 7: Deploy to Staging,~deploy;backup;database;deployment;staging
263,24,##Step 8: Staging Verification,~staging;deploy;proxy;version;database
287,17,##Step 9: Deploy to Production,~production;deploy;staging;version;release
304,14,##Step 10: Post-Release,~review;configured;evidence;handoff;merge
318,16,##Rollback,~rollback;production;staging;absolutely;bash
334,11,##Version Numbering Guide,~minor;patch;add;breaking;bump
-->

# Release Workflow

Tool-agnostic instructions for cutting a Togather SEL Server release.
Works with any AI coding agent (OpenCode, Claude Code, Cursor, etc.).

## Overview

Releases follow semantic versioning. The release process:
1. Validates all quality gates pass
2. Gathers structured data about changes since last release
3. Uses that data + a consistent prompt to generate a polished changelog
4. Tags the commit and pushes to trigger the automated GitHub release workflow
5. Deploys to staging and then production when a production target is configured

## Prerequisites

- You are on the `main` branch with a clean working tree
- `gh` CLI is authenticated (`gh auth status`)
- All intended changes are merged to `main`

---

## Step 1: Pre-Release Validation

Run these checks in order. All must pass before proceeding.

```bash
# 1. Verify branch and clean state
git status
git branch --show-current  # must be: main

# 2. Pull latest main
git pull --rebase origin main

# 3. Run full local CI pipeline
AGENT=1 make ci

# 4. Check GitHub Actions status for current HEAD
CURRENT_SHA=$(git rev-parse HEAD)
echo "Checking CI for commit: $CURRENT_SHA"
gh run list --branch main --limit 5
# All runs for HEAD should be green (✓) or in progress
# Get the latest run result:
gh run list --branch main --limit 1 --json status,conclusion,headSha \
  | jq '.[0] | {status, conclusion, sha: .headSha[:7]}'
```

**Stop if:** local CI fails OR the most recent GitHub Actions run for HEAD is failing.

---

## Step 2: Gather Release Data

Run the data-gathering script. It collects all structured git history and writes
it to `.release-data.md` for the subagent to read in the next step.

```bash
scripts/gather-release-data.sh <version>
# e.g. scripts/gather-release-data.sh 0.1.0
```

The script collects:
- All commits since the last tag, bucketed by Conventional Commit type
- Diff stats (files changed, insertions, deletions)
- Contributors (from `git shortlog`)
- The existing `[Unreleased]` section from `CHANGELOG.md`
- Metadata: version, date, GitHub compare URL

Output: `.release-data.md` (gitignored — only used during the release session).

---

## Step 3: Generate Changelog

Create a subagent to read `.release-data.md` and use the prompt below to generate the changelog content.

---

**Changelog Generation Prompt:**

```
You are writing the changelog for Togather SEL Server version $VERSION.

Read the file .release-data.md. It contains:
- All commits since the last release, bucketed by type
- Diff stats and contributors
- The existing [Unreleased] section from CHANGELOG.md (may be empty)

Generate two things:

## 1. CHANGELOG.md Entry

A new section to replace [Unreleased]:

## [$VERSION] - $DATE

Requirements:
- Use Keep a Changelog format (https://keepachangelog.com/en/1.0.0/)
- Sections: Added, Changed, Deprecated, Removed, Fixed, Security
- Only include sections that have content
- Each entry is a concise, user-focused description (not the raw commit message)
- Group related commits together under a single entry where appropriate
- For breaking changes: add a prominent "### Breaking Changes" subsection at the top
- Incorporate any content from the existing [Unreleased] section that adds context
  not already captured by the commit log

## 2. GitHub Release Notes

A richer document for the GitHub Release body:

## What's Changed

[2-4 sentence narrative overview of the most significant changes and why they matter]

### Highlights
- [Most important change with brief context]
- [Second most important]
- [Third most important]

### All Changes

#### Features
- ...

#### Bug Fixes
- ...

#### Performance
- ...

#### Other
- ...

### Breaking Changes
[Only if any — with detailed migration instructions]

### Contributors
[From the contributors section of .release-data.md]

**Full Changelog**: [use the GitHub compare URL from .release-data.md]

Keep tone: technical, precise, informative. Not marketing language.
```

---

## Step 4: Review and Edit

Before proceeding:
- [ ] Review the generated CHANGELOG.md entry for accuracy
- [ ] Verify breaking changes are documented with migration paths
- [ ] Check the GitHub Release notes narrative makes sense
- [ ] Confirm the version number follows semver (MAJOR.MINOR.PATCH)
  - PATCH: bug fixes only
  - MINOR: new features, backward compatible
  - MAJOR: breaking changes

---

## Step 5: Execute the Release

```bash
# Set the version (without 'v' prefix in variable, script adds it)
VERSION=0.1.0  # ← change this each release

# Run the release script (handles commit, tag, push)
scripts/release.sh $VERSION
```

The script will:
1. Validate you are on main with a clean tree
2. Update the CHANGELOG.md (move [Unreleased] → [$VERSION] with today's date)
3. Update the comparison URL at the bottom of CHANGELOG.md
4. Commit: `release: v$VERSION`
5. Create annotated tag: `v$VERSION`
6. Push commit and tag to origin
7. Report the GitHub Actions URL to watch

---

## Step 6: Watch the GitHub Release

After pushing the tag, GitHub Actions runs `.github/workflows/release.yml`:

1. **CI Gate** — full test suite with race detector (all tests must pass)
2. **Build** — binary compiled with version from the tag
3. **Docker** — image built and pushed to GHCR as `ghcr.io/togather-foundation/server:v$VERSION`
4. **GitHub Release** — created automatically with the changelog as the body, binary attached

Monitor at:
```
https://github.com/Togather-Foundation/server/actions
```

---

## Step 7: Deploy to Staging

Before building, check target disk capacity and active-image preflight support.
The deployment config preflight validates Compose with the selected env file and
checks the running database service before pruning/building. Resolve a failed
check before retrying; do not print resolved Compose configuration or credentials.
Read [manual rollout preparation](../../docs/deploy/remote-deployment.md#environment-preparation-for-a-manual-rollout)
if the old image lacks source preflight. That guide contains the bounded one-time
CLI mount; keep host/container database URLs in their own networks. Compose
discovery passes `--env-file` explicitly and needs no ambient credential export.

Deployments that run migrations require a verified private backup of the migration
target. Pre-build checks are not backup evidence: deployment rechecks the target
and service after building and stops if either changed. The helper uses
database-container clients for shared network targets and host clients for
host-local targets; missing tools or failed full archive reads stop
deployment. Verify the target and evidence as described in
[snapshot tooling](../../docs/deploy/remote-deployment.md#snapshot-tooling-and-database-container-fallback).
Keep the backup path/checksum and verification result in the handoff. Full archive
readability is not a restore rehearsal. `--skip-migrations` deliberately bypasses this
backup gate; it does not provide a backup for a separate data repair.


```bash
# Deploy the tagged version to staging
make deploy-staging VERSION=v$VERSION

# Run full test suite against staging
make test-staging
```

Watch the deploy output. It will:
- Require a verified database backup before migrations (retain its evidence)
- Run migrations
- Blue-green deploy to the inactive slot
- Health check
- Switch traffic
- Verify the version endpoint returns the new version

---

## Step 8: Staging Verification

Use the [agent checklist and evidence handoff](../../docs/deploy/deployment-testing.md#quick-reference-for-agents)
to verify the exact served commit, source sync/audit, backup evidence and remaining
capacity. Record any temporary manual workaround and remove its files after use.

Use the staging URL configured in `.deploy.conf.staging` for manual verification.

- [ ] `/health` returns `{"status":"healthy"}` with correct version
- [ ] `/version` returns `{"version":"v$VERSION",...}`
- [ ] Admin UI loads and functions correctly
- [ ] API endpoints respond correctly
- [ ] Check Grafana dashboard for any anomalies

---

If the release changes ingress or database port publishing, check from a
separate host that neither app slot nor the configured PostgreSQL host port
accepts direct connections. On the server, confirm loopback bindings and
verify public HTTPS and database connectivity from the active app. For
trusted proxy changes, also verify the proxy peer and client quota behavior.
See [staging proxy trust](../../docs/deploy/env-management.md#staging-proxy-trust)
and the [database deployment notes](../../docs/deploy/remote-deployment.md).

## Step 9: Deploy to Production

Proceed after staging verification when a production target exists and is
configured for the release. Togather currently has only its public early-alpha
staging node, which serves real event data whose accuracy isn't guaranteed.
Complete the release handoff after staging while it is the only target.

```bash
# Deploy the same tagged version to production
make deploy-production VERSION=v$VERSION

# Run production smoke tests (read-only)
make test-production-smoke
```

---

## Step 10: Post-Release

Record rollout evidence in the existing release/change handoff and update the
contributor's configured tracker, if any. No particular issue tracker, board or MCP
service is required, and deployment alone does not require a separate task.

Push changes before requesting review through the configured process. Include
repo/branch/SHA, checks and rollout evidence; if already merged/deleted, include the
merge commit and diff range. Read the full verdict and preserve any pending review
or merge obligations. See the [review handoff guide](../../docs/integration/kanban-review.md).
Only announce to stakeholders when explicitly authorized.

---

## Rollback

If a deployment fails or issues are found after release:

```bash
# Rollback staging
make rollback-staging

# Rollback production (only if absolutely necessary)
make rollback-production
```

See `docs/deploy/rollback.md` for detailed rollback procedures.

---

## Version Numbering Guide

| Change Type | Example | Version Bump |
|-------------|---------|--------------|
| Bug fix | Fix pagination cursor off-by-one | PATCH: 0.1.0 → 0.1.1 |
| New feature | Add event search by location | MINOR: 0.1.0 → 0.2.0 |
| Breaking API change | Remove deprecated v1 endpoints | MAJOR: 0.1.0 → 1.0.0 |
| Dependency update only | Bump Go 1.24 → 1.25 | PATCH: 0.1.0 → 0.1.1 |
| Performance improvement | Add database index | PATCH or MINOR depending on impact |

While in v0.x, MINOR bumps may contain breaking changes (pre-1.0 semver convention).
