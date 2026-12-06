<!-- AGENT:NAV
purpose:staging;deploy;verification;cutover;checkpoint
lines:30
-->

# Deploy and verify staging

Use the landing skill's lower-cost worker selection for this explicitly
authorized staging handoff. For an already landed revision, pass the full
pushed SHA. For a landing follow-up, use the verified landing SHA.

1. Confirm the authorized SHA is available on the expected remote ref and use a
   clean checkout at that SHA with its local `.deploy.conf.staging`. Follow the
   [deployment checklist](../../../docs/deploy/deployment-testing.md#quick-reference-for-agents)
   and follow the [staging host env audit workflow](../../../docs/deploy/env-management.md#workflow-adding-a-new-variable)
   with the intended revision's template if the change introduces new env vars.
2. Check the live commit and whether a deployment is in progress. If the intended
   commit is already live, proceed to verification and report any cutover-only
   checks that lack evidence. Otherwise prepare any probes that need to be in
   place before cutover, then run
   `scripts/agent-run.sh ./deploy/scripts/deploy.sh staging --version HEAD`
   from the pinned checkout. Keep the execution handle and log location and
   monitor through exit. On resume or an uncertain exit, reconcile the running
   job, staging lock, deployed commit and deployment state before retrying.
   Return unresolved failures with the observed live commit and slot.
3. Run the checklist's verification script with `--expected-commit` set to the
   pinned full SHA and save its JSON report. Collect results from any targeted
   checks in the handoff. Report the outcome, commit,
   active slot, evidence paths and any failed or unverified checks. Keep a
   checkpoint with those details and any still-running job if suspended.
