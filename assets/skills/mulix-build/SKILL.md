---
name: mulix-build
description: Use when the active change is in the build phase, before writing any production code or test for it.
---

# Build phase

The [shared rules](../mulix-using/references/shared-rules.md) apply throughout.

## Read the handoff

Run `mulix handoff`. It names the spec, the approved task cards (a
single-task change's card is the spec), the ledger, recorded receipts and
the next ready task in `task_order`. Pass stable task IDs, not positions, to
task and Issue commands. A task with a current receipt and ledger closure is
done; one reported as `record` has a current receipt: just close it.

**Light change** (`light: true`): it has no tasks or ledger. Follow
[light changes](../mulix-using/references/light.md#build) in place of the next
two sections, and stop to [upgrade](../mulix-using/references/light.md#upgrade)
it as soon as it outgrows a condition.

If state shows `commit_authorized: false`, ask the human once whether you may
commit each completed task on this change's branch. On a clear yes run
`mulix state set commit_authorized true`; otherwise leave work uncommitted.
Use a worktree only with the human's permission; commands and hook context
must refer to the same checkout.

## Give each task a fresh context

`mulix state show` prints the executor the track picked:

- **subagent-driven** (architectural): dispatch one fresh subagent per task
  with pointers, not copies: its card, the spec and the loop below. It runs
  the loop and reports DONE with its receipt IDs and rulings, or what blocks
  it.
- **inline** (bounded): run the loop yourself, one task at a time.
- **parallel**, only when the human asks for it:
  [parallel](references/parallel.md) builds ready tasks at once in worktrees.

If a task would exceed the approved scope or acceptance, or the plan needs a
substantive change, stop for a new decision instead of editing approved inputs.

## The loop, per task

**REQUIRED SUB-SKILL:** `tdd`. Test only at the seams the spec's Testing
Decisions or the task card name. Build the task one slice, one behavior, at
a time.

1. Write the slice's test and run `mulix test run --task N --stage red
   --test <suite>:<file>:<identity>` (one `--test` per test). Every named
   test must fail for the missing behavior; an infrastructure failure is not
   RED. Implement only that behavior, then run `--stage green` naming this
   slice's tests and every test the task named before. Don't edit a test
   between its RED and GREEN. Repeat for the next behavior.
2. Wrote code before its test? Delete it and start the slice from the test;
   never break code to get a RED. Behavior delivered before this change was
   registered closes with `--stage check --reason "<where it was delivered>"`
   naming the tests that cover it, as does a documentation task. Reusing
   prototype source follows [promotion](references/promotion.md).
3. Close the task: append `- Task N: complete` to the ledger its first run
   wrote (`mulix handoff` names it), then one indented
   `- Ruling: <decision>; if wrong: <cost>` line per decision you made on
   the human's behalf. The guards take the task's latest receipt from state;
   a missing or stale receipt is not completion.
4. With commit authorization, commit the task's changes on the change's
   branch.

Then run `mulix handoff` for the next ready task. After an amendment, resume
from current receipts; old ledger lines stay history. Fix a blocked review
that `mulix handoff` lists as one batch: [review fix](references/review-fix.md).

## Advance

1. **Update the documents.** Search the README, `docs/`, ADRs, glossary and help
   text for every command, field, default and term this change altered. Fix each
   document it made wrong or incomplete, then append `- Docs: <files, or none
   and why>` to the ledger.
2. Report every ruling to the human, then run `mulix state transition
   build-complete`. The whole change gets one two-axis review in verify.
