---
name: mulix-build
description: Use when the active change is in the build phase, before writing any production code or test for it.
---

# Build phase

The [shared rules](../mulix-using/references/shared-rules.md) apply throughout.

## Read the handoff

Run `mulix handoff`. It names the spec, the approved task cards (a
single-task change's card is the spec), each finished task with its commit,
the tasks that can start now in `task_order`, and a blocked review's
findings. Pass stable task IDs, not positions, to task and Issue commands.
`inspect` marks a task whose commit this branch lost: find the commit that
holds its work and record that one.

If state shows `commit_authorized: false`, ask the human once whether you may
commit each completed task on this change's branch: a task is finished by its
commit, so build cannot end without them. On a clear yes run
`mulix state set commit_authorized true`.
Use a worktree only with the human's permission; commands and hook context
must refer to the same checkout.

## Give each task a fresh context

- **One task:** run the loop below yourself, in this session.
- **Several tasks:** dispatch one fresh subagent per task with pointers, not
  copies: its card, the spec and the loop below. It runs the loop and reports
  DONE with its commit IDs and rulings, or what blocks it. Ready tasks that
  touch nothing in common can run at the same time, at most three:
  [in worktrees](references/parallel.md).

If a task would exceed the approved scope or acceptance, or the plan needs a
substantive change, stop for a new decision instead of editing approved inputs.

## The loop, per task

**REQUIRED SUB-SKILL:** `tdd`. Test only at the seams the spec's Testing
Decisions or the task card name. Build the task one slice, one behavior, at
a time.

1. Write the slice's test and run it with the project's own test command;
   a Karate scenario runs from the reviewed JAR, as
   `.mulix/templates/quality-template.md` shows. Watch it fail for the missing behavior: an infrastructure
   failure is not RED. Implement only that behavior and watch the test pass.
   Repeat for the next behavior.
2. Wrote code before its test? Delete it and start the slice from the test;
   never break code to get a RED. Reusing prototype source follows
   [promotion](references/promotion.md).
3. Commit the task's changes on the change's branch. The message carries one
   `Ruling: <decision>; if wrong: <cost>` line per decision you made on the
   human's behalf.
4. Record it: `mulix task done N` takes HEAD as the commit that finished the
   task, `--commit REV` another one, such as the commit that delivered the
   behavior before this change was registered.

Then run `mulix handoff` for the next task. Fix a blocked review that it lists
as one batch: [review fix](references/review-fix.md).

## Advance

1. **Update the documents.** Search the README, `docs/`, ADRs, glossary and help
   text for every command, field, default and term this change altered. Fix each
   document it made wrong or incomplete and commit it; with none to fix, say
   why in your report.
2. Report every ruling in the change's commits to the human, then run `mulix state transition
   build-complete`. The whole change gets one two-axis review in verify.
