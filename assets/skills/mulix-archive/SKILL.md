---
name: mulix-archive
description: Use when the active change is in the archive phase, after verification has passed, to open its PR, have the human merge it and archive the change.
---

# Archive phase

Read the report at `report_path`, its current final run and the evidence of each
constitution gate. If any is missing, drifted or blocked, return to its phase.
The [shared rules](../mulix-using/references/shared-rules.md) apply throughout.

## Push and open the PR

The delivery confirmation covers pushing the change's branch and opening its PR
(GitLab: MR) into the tracker's project, so do both without asking.

1. Commit any remaining deliverable inputs, and `mulix verify` that revision
   unless its final run is current.
2. Commit the change's record, its runtime directory but `state.yaml`; the
   final run stays current through that commit. Stage nothing else.
3. Run `mulix integration prepare`. It pins the candidate and its target, the
   quality policy's `base` or else the project's default branch, and prints
   lines for the body. If the human named another project or branch, record it
   first: `mulix integration target github BASE --host H --project P`.
4. Push the branch, open the PR and record it with `mulix integration link
   <number>`.
5. Give the human the PR: merging it is their decision.

When the PR conflicts, merge its target into the change's branch and resolve it.
`mulix handoff` then lists the files to re-review: do so as in `mulix-verify`, run
`mulix verify` and repeat steps 2 to 4. A merge without conflicts or edits keeps
the review and the final run.

A local Markdown tracker names no project, so ask once, before step 3, whether to
merge locally (`mulix integration target local BASE`), open a PR or keep the work.

## Write the PR body

**REQUIRED SUB-SKILL:** `pr` for a PR or MR body, in the glossary's terms.
- **Summary:** the smallest view that shows the change.
- **Acceptance**, for a single-task change: every AC in the spec's words, its
  final result and the tests that prove it.
- **Evidence:** from `report_path`, the final run, each suite's scope, each
  waived failure's full line and each `Not run before the merge` line of
  `integration prepare`; the review's `deferred` findings, and every `Ruling:`
  line of the change's commits. No more.
- **Merge Danger:** one-way or two-way door, and the blast radius.
- **Closes:** the `Closes #N` lines of `integration prepare`, or the Issue a
  single-task change came from.

A PR or kept work is not archival: stay in archive until it merges, and keep the
verified checkout, even after a squash.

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

After `archived` succeeds, run `mulix tracker close --change ID`. It writes a
`needs-triage` Issue for the review's `deferred` findings, a `Landed in <sha>
(PR #X)` comment and closure for each open task Issue, then the spec Issue's.
After a failure run it again: it writes only what is missing. `--dry-run` shows
the plan.
