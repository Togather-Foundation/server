---
name: land-reviewed-work
description: Wait for already-submitted reviews and land approved Togather work on behalf of an orchestrator. Use for ticket verdicts, exact-revision checks, merge gates, push, and cleanup after implementation handoff.
---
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

## After approval

For a wait-only handoff, return `approved` with the matching ticket, review
round, and pinned SHA. For an authorized landing, read the
[landing procedure](references/landing.md) for worktree preparation, merge
checks, verification, tracker updates, cleanup, and recovery.
