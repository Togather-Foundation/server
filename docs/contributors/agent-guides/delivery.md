<!-- AGENT:NAV
purpose:~review;work;git;branch;handoff;merge;report;scope
lines:77
nav[3]{s,n,name,about}:
10,68,#Task tracking review and delivery,~review;work;git;branch;handoff
12,39,##Task Tracking and Review,~review;work;handoff;report;branch
51,27,##Session Close Protocol,~git;agent;branch;cleanup;commit
-->

# Task tracking, review, and delivery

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
  [land-reviewed-work](../../../skills/land-reviewed-work/SKILL.md). Give it the ticket,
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

See [review handoff and waiting](../../integration/kanban-review.md) for generic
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
