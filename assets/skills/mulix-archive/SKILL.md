---
name: mulix-archive
description: Use when the active change is in the archive phase, after verification has passed, to integrate the work with an explicit human decision.
---

# Archive phase

Read the report at `report_path`, the current receipt and the evidence of each
constitution gate. If any is missing, drifted or blocked, return to its phase.
The [shared rules](../mulix-using/references/shared-rules.md) apply throughout.

## Ask once: push and open a PR

The route is a PR (GitLab: MR) into the default branch; with a local Markdown
tracker, ask whether to merge locally, open a PR or keep the work.

1. Preview the target recorded in state, or the tracker's host, project and
   default branch from `mulix state show` (likewise `gitlab`, `local main`):
   `mulix integration target github main --host H --project P --dry-run`
2. Draft the PR title and body (below), then ask one question: push the
   change's branch and open this PR into that target. Show the target, the
   branch, its commits and the draft.
3. On a clear yes, which covers that target, push and PR and nothing else, run
   the target with `--expect TOKEN`. Commit any remaining deliverable inputs if
   commits are authorized, and `mulix verify` that revision unless the receipt
   is current. Then commit the change's record, its runtime directory but
   `state.yaml`; the receipt stays current through that commit. Run `mulix
   integration prepare` for the body's lines, push, open the PR and record it
   with `mulix integration link <number>`. Stage nothing else.

## Write the PR body

**REQUIRED SUB-SKILL:** `pr` for a PR or MR body, in the glossary's terms. A
light change [lists its ACs too](../mulix-using/references/light.md#pull-request).
- **Summary:** the smallest view that shows the change.
- **Evidence:** from `report_path`, the final receipt, each suite's scope, each
  waived failure's full line and each `Not run before the merge` line of
  `integration prepare`; the review's `deferred` findings, the ledger's rulings
  and the task receipts that matter, as before and after runs. No more.
- **Merge Danger:** one-way or two-way door, and the blast radius.
- **Closes:** the `Closes #N` lines of `integration prepare`, if any.

A PR or kept work is not archival: stay in archive until it merges, keeping the
verified candidate checkout even after a squash. Review and verify a local merge
that differs from the tested revision. Older pending work may use `--adopt` on
prepare or link; it never invents approval or a merge.

## Archive

On a PR or MR route the human's merge is the archive choice: once the forge
reports it merged, run `mulix state transition archived`. A local merge needs
the human's explicit choice first: `mulix state set archive_confirmation
confirmed`. With `regression` in `quality.yaml`, archive also needs the
[full backstop](references/regression.md): every test passing after the merge.
[Pay each owed suite](../mulix-verify/references/owed.md#pay-it-after-the-merge)
before archive. Stay unarchived if any evidence is missing, stale or names
another target; there is no forced archive. Then suggest the human run `/retro`,
and propose a static check for each standard deferred for the second time, as
earlier `needs-triage` Issues (a local tracker: reports) show.

## Feedback before integration

A correction while the request is pending must fit the current spec: run `mulix
state transition archive-feedback --reason "<feedback>"`, then review the change
and take fresh verification and preparation. A same-goal change to approved
inputs is an amendment; a merged change or a new goal needs a new change.

## Close the Issues (GitHub/GitLab)

After `archived` succeeds, with the explicit change ID and authorization:

```sh
mulix tracker close all --change ID --dry-run
mulix tracker close all --change ID --expect TOKEN
```

It writes the timeline: a `needs-triage` Issue for the review's `deferred`
findings, with a textual `## Parent`; a `Landed in <sha> (PR #X)` comment and
closure for each open task Issue; then the spec Issue's summary and closure.
After a failure, a fresh dry run plans what is left.
