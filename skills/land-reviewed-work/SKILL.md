---
name: land-reviewed-work
description: Wait for already-submitted reviews and land approved Togather work on behalf of an orchestrator. Use for ticket verdicts, exact-revision checks, merge gates, push, and cleanup after implementation handoff.
---
<!-- AGENT:NAV
purpose:~review;merge;ticket;landing;return;reviewed;push;target
lines:152
nav[5]{s,n,name,about}:
16,137,#Land reviewed work,~landing;review;merge;full;checkout
25,28,##Handoff,~checks;reviewed;authority;branch;group
53,27,##Wait for verdicts,~full;ticket;verdict;wake;events
80,27,##Prepare a landing worktree,bootstrap;embed;compose;cache;race
107,46,##Land and verify,~merge;landing;sha;target;deployment
-->

# Land reviewed work

The orchestrator owns implementation, local review, the push of the feature
revisions, and the review requests. The landing agent owns the wait and the
authorized routine Git and tracker work after approval. Base decisions on live
tracker and remote Git state. Read the repository's
[review handoff and waiting guide](../../docs/integration/kanban-review.md) for
its review rules and the configured tracker's current tool schemas.

## Handoff

The orchestrator delegates this to a lower-cost worker in a fresh context. In
Codex, start with Luna when available. Give one agent ownership per landing group.
A group is the set of tickets and
revisions that must land together. Independent groups can proceed independently
when repository checks and shared test resources permit.

```text
Use $land-reviewed-work.
Repository / checkout / remote / target: Togather-Foundation/server, <path>, origin, main
Landing group:
  - tracker board or project, ticket ID, review request or round, last event cursor if known
  - source branch or PR and full pushed SHA for each reviewed revision
Authority: wait and report | merge/push and clean up after approval
Authorized deployment: environment(s), or none
Reviewed base and completed checks: <base SHA, checks and evidence>
Special considerations: <dependencies, order, merge method, extra checks or explicitly authorized follow-up>
Return to: <parent agent or configured notification route>; <deadline if applicable>
```

Every ticket that gates a shared branch must be listed. Include the reviewed
commit range for a shared branch if different tickets own different slices.
Supply a routing destination supported by the host. The orchestrator can delegate
only authority it already has. Special considerations cannot expand that
authority. A missing merge grant means wait and report. Ask the orchestrator for
missing review details when the tracker cannot establish them unambiguously.

## Wait for verdicts

1. Read the ticket's full review record on entry or resume. Match the request,
   revision and round from the handoff. Read any new steering and complete
   verdict text. Resolve truncated or missing results before relying on them.
2. Subscribe to verdict notifications where available. Otherwise use cursored
   long polling. In Hermes use `ticket_events` with the board, ticket ID,
   `since_event_id` and verdict filtering, then `ticket_get(detail="full")`
   for the full decision. Check a changed ticket status even when the poll returns
   no events. Read truncated events in full before advancing the per-ticket cursor.
   Scope cursors to the request and round. Leave reviewer and implementer claims
   in place. A timeout or reviewer claim is ordinary waiting.
3. Continue when every required review in the group explicitly approves the
   pinned revision. A terminal status without a matching approval is insufficient.
   Return immediately on changes requested, an actionable blocker, an ambiguous
   verdict that cannot be resolved, or an applicable deadline. Include the full
   findings or a retrievable reference with the relevant details and remaining work.
4. Keep routine waiting quiet. In a live Codex collaboration, `send_message`
   can wake an active parent waiting in `wait_agent`. Return the full decision
   or a retrievable reference with the handoff state. A completed parent needs a
   separate route that starts a new turn. When setting up a durable wake route,
   test it with a harmless verdict while the parent is suspended. Confirm it
   resumes the orchestrator with the verdict and checkpoint before relying on
   it. Without a verified wake route, leave a resumable handoff through the
   authorized fallback and report wake unavailable. Preserve the review
   identities, full SHAs, event cursors and pending actions.

## Prepare a landing worktree

For a landing worktree made from the contributor's checkout, first run
`scripts/worktree-setup.sh <worktree-path>` from that checkout. It supplies the
ignored web assets and local configuration used by the checks. The helper does
not overwrite files already in the worktree. For a fresh clone, or when the
helper's source checkout lacks generated web assets, run
`scripts/agent-run.sh make webfiles-bootstrap` in the landing checkout before
the first compile, lint, full CI, or race gate. Full CI can compile before it
reaches the build target that normally runs the bootstrap.

For full CI, Compose validation requires both `deploy/docker/.env` for variable
interpolation and the repo-root `.env` referenced by Compose `env_file` entries.
The worktree helper links the repo-root `.env` when it exists. If either file is
missing, supply the approved local configuration and keep both files ignored.
Check that the environment permits Docker and loopback listeners for the tests, and network access if
`govulncheck` needs to fetch its database.
[Repository worktree checks](../../docs/contributors/agent-guides/verification.md#testing-from-temporary-worktrees)

If a gate stops on a missing embed file, Compose configuration, or another
checkout-specific prerequisite, correct that prerequisite and rerun the affected
gate on the same reviewed tree. A writable `GOCACHE` can fix local cache access;
use `GOFLAGS=-buildvcs=false` for a local check if Go cannot read worktree
metadata for VCS stamping. Keep the approved diff free of generated files or
credentials. Record the target and result SHAs and the successful gate runs
after the retry.

## Land and verify

1. Confirm merge authority, fetch the remote target and record its full tip SHA.
   Check for an earlier successful landing before requiring the source branches
   to exist. Accept remote ancestry
   or equivalent provider merge evidence tied to the exact approved revision.
   If still pending, fetch the reviewed refs.
   If a source ref moved, or if changes to the review base invalidate an
   approval under the repository or review rules, return to the orchestrator.
2. Start the landing checkout at the exact fetched target SHA. Use an isolated
   checkout if the contributor's checkout has local changes. Confirm the base
   before merging the approved revisions with the repository's merge method.
   [Prepare the checkout](#prepare-a-landing-worktree) before running its checks.
   A clean merge onto a newer target may proceed when its review is still valid.
   Return conflicts or proposed changes to the approved content to the orchestrator.
3. Run required merge gates on the resulting tree. Togather requires
   `scripts/agent-run.sh make ci` and `scripts/agent-run.sh make test-ci-race`
   before landing a branch on `main`. Run these sequentially where their integration
   databases share container names. Reuse evidence only when it covers the exact
   resulting tree and meets repository policy. Correct routine test environment
   failures within scope. Return code failures or missing required capabilities.
4. Before pushing, checkpoint the fetched target SHA, tested result SHA or equivalent
   provider evidence, checks, and pending tracker and cleanup actions. Keep it
   in resumable task state and refresh it if the merge result changes. Recheck the
   approvals and relevant remote refs immediately before mutation. Push the tested
   merge commit without forcing the target. If the provider performs the merge,
   use its expected-head guard and confirm its required checks cover the landing
   result. If the target moved, recheck approvals and run applicable gates on the
   new result before retrying.
   Verify all approved revisions landed using commit ancestry or provider merge
   evidence. After an uncertain push, inspect the remote before any retry.
5. Record the landing SHA and evidence on the existing tickets. Clean up only
   task-owned worktrees and merged branches that still point at the expected
   revisions. Use compare-and-delete where supported to preserve a moved ref.
   Preserve files updated by others. Run any explicitly authorized follow-up
   from the handoff. When the handoff authorizes deployment, deploy the verified
   landing SHA to the named environment and verify the live revision and health
   using the [deployment checklist](../../docs/deploy/deployment-testing.md#quick-reference-for-agents).
   Return deployment evidence or the specific blocker to the orchestrator.
   Deployment needs its own authorization.
6. Return `landed`, `approved` (wait-only), `changes requested`, `blocked`, or
   `waiting` with a checkpoint if the host suspends the watch before a verdict.
   Include ticket and review references, target and landing SHA if applicable,
   checks, any authorized deployment result, and incomplete actions. If the push succeeded and cleanup or a tracker
   update failed, say which actions remain and resume from the verified landing
   instead of attempting another merge.
