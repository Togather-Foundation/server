---
name: release
description: Cut and deploy a Togather SEL Server release after validating CI, changelog, tags, and staged rollout requirements.
---
<!-- AGENT:NAV
purpose:~deploy;release;version;docs;run;staging;rollout;deployment
lines:51
-->

# Release Togather SEL Server

## Validate and publish

1. Confirm a clean `main`, all intended changes merged, and `gh auth status` works.
   Run `git pull --rebase origin main` and `scripts/agent-run.sh make ci`.
   Check GitHub Actions for the exact HEAD and resolve any failures.
2. Choose a SemVer version without the `v` prefix. Run
   `scripts/gather-release-data.sh "$VERSION"` and read the ignored
   `.release-data.md`. Update `CHANGELOG.md` under `[Unreleased]` with
   grouped, user-facing entries. Document breaking changes and migration
   steps prominently. Use the compare URL and contributors when drafting
   fuller release notes. See [release versioning and changelog guidance](../../docs/deploy/releasing.md).
3. Run `scripts/release.sh "$VERSION"` to commit, tag, and push. Watch
   the tagged release workflow until CI, binary, GHCR image, and GitHub
   Release succeed. See [GitHub Actions](https://github.com/Togather-Foundation/server/actions).

## Deploy and verify

1. Read the [rollout preflight](../../docs/deploy/remote-deployment.md#environment-preparation-for-a-manual-rollout)
   for disk, Compose, and active-image checks. Migration runs require a
   private backup of the exact target with verified archive readability.
   Retain the path, checksum, and verification result. Standalone repairs
   need their own backup. See [snapshot tooling](../../docs/deploy/remote-deployment.md#snapshot-tooling-and-database-container-fallback).
2. Run `make deploy-staging VERSION="v$VERSION"` and `make test-staging`.
   Use the configured node URL. Verify health, the served commit, admin UI,
   API, source sync, and capacity. Record and remove temporary rollout
   files. See the [deployment checklist](../../docs/deploy/deployment-testing.md#quick-reference-for-agents).
3. If ingress changed, verify loopback bindings for both app slots and
   PostgreSQL on the host. Check that these ports are unreachable from
   another host while public HTTPS and the app's DB connection work.
   After proxy trust changes, also verify the trusted peer and distinct
   client quotas. See [staging proxy trust](../../docs/deploy/env-management.md#staging-proxy-trust).
4. Togather currently has one public early-alpha staging node with real
   event data of unverified accuracy. If a production target becomes
   available and is configured for the release, deploy the same tag
   with `make deploy-production VERSION="v$VERSION"` after staging passes
   and run `make test-production-smoke`.

Record the exact commit, checks, rollout evidence, and any pending review in
the existing release handoff. Announce externally only when authorized.
If health or post-deploy checks fail, follow the [rollback runbook](../../docs/deploy/rollback.md).
