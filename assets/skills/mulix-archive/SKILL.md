---
name: mulix-archive
description: Use when the active change is in the archive phase, after verification has passed, to open its PR, have it merged and archive the change.
---

# Archive phase

Read the report at `report_path` with its final run and constitution gates; if any is
missing, drifted or blocked, return to its phase. Follow the [shared rules](../mulix-using/references/shared-rules.md).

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
5. When `integration prepare` names `mulix queue add`, go on [through the
   queue](references/queue.md). Otherwise give the human the PR: merging it is their
   decision. The PRs of a request over two repositories go to them together, once
   both are ready. Until the merge, stay in archive and keep the verified checkout.

When the PR conflicts, merge its target into the change's branch and resolve it,
also after the human said to merge: that stands, except in a queue. `mulix handoff`
then lists the files to re-review: do so as in `mulix-verify`, run `mulix verify` and
repeat from step 2. A merge without conflicts or edits keeps the review and final run.

A local Markdown tracker names no project, so ask once, before step 3: merge
locally (`mulix integration target local BASE`), open a PR or keep the work?

## Write the PR body

**REQUIRED SUB-SKILL:** `pr` for a PR or MR body, in the glossary's terms.
- **Provisional rulings**, first of all: every `Provisional:` line of the change's
  commits. Merging accepts them; change what the human overrules before the merge.
- **Summary:** the smallest view that shows the change.
- **Acceptance** (single task): every AC verbatim, its final result and its tests.
- **Evidence:** from `report_path`, the final run, each suite's scope, each
  waived failure's full line and every line that `integration prepare` prints for
  whoever merges, `Not run before the merge` and `Unstable` among them; the review's
  `deferred` findings, and every `Ruling:` line of the change's commits. No more.
- **Merge Danger:** one-way or two-way door, and the blast radius.
- **Closes:** the lines `integration prepare` prints, or a single task's origin Issue.

## Merge and close in one go

Without a queue, once the human says to merge, do all of this without another
question. A PR they merge on the platform is closed, from step 2 on, by the
project's next session: `mulix status`, like its start, lists every worktree's.

1. Merge the PR (`gh pr merge`, `glab mr merge`); over two repositories, first the one
   the other depends on. A local merge is recorded as the human's choice first:
   `mulix state set archive_confirmation confirmed`.
2. Start the [full backstop](references/regression.md) in the background, unless
   the final run ran every suite whole on exactly what merged.
3. [Pay each owed suite](../mulix-verify/references/owed.md#pay-it-after-the-merge).
4. `mulix state transition archived`. Stay unarchived if any evidence is missing,
   stale or names another target; there is no forced archive.
5. GitHub/GitLab: `mulix tracker close --change ID` writes a `needs-triage` Issue
   for the `deferred` findings, then a `Landed in <sha> (PR #X)` comment and
   closure for each open Issue, the spec's last. After a failure run it again.
6. From the main checkout, `mulix cleanup --change ID` removes its worktree and
   local branch. If it lists files or commits, ask the human.

Then suggest `/retro`, and propose a static check for each standard deferred for
the second time, as earlier `needs-triage` Issues (a local tracker: reports) show.

## Feedback before integration

A correction that fits the current spec: `mulix state transition archive-feedback
--reason "<feedback>"`, then review, verify and prepare again. A same-goal change
to approved inputs is an amendment; a merged change or a new goal needs a new one.
