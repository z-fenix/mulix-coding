---
name: mulix-build
description: Use when the active change is in the build phase, before writing any production code or test for it.
---

# Build phase

Run `mulix state show`. If it reports `workflow: v1`, follow
[the v1 build phase](references/v1.md) instead. The rest of this skill is v2.

## Start from a fresh context

Begin build after `/clear` or in a new session, then run `mulix handoff`. It
names the spec, approved task files, owning ledger, recorded receipts and the
first unfinished task in `task_order`. Read those inputs before acting. Pass
stable task IDs, not positions, to task and Issue commands. A task with a
current receipt and ledger closure is done: record it, don't rerun it.

## Authorize local commits once

The task confirmation, or an autonomous change's registration, may already
have recorded it. If state shows `commit_authorized: false`, ask the human
once whether you may commit each completed task on this change's branch. On
a clear yes run `mulix state set commit_authorized true`; otherwise leave work
uncommitted. It never covers pushing, opening a PR or merging: Archive
previews and authorizes those separately. Use a worktree only with the
human's permission; commands and hook context must refer to the same checkout.

## Choose the executor

Keep a recorded `execution_method`. Otherwise record `inline` for a bounded
change; for an architectural change recommend one and record the human's
choice with `mulix state set execution_method <method>`.

- **inline:** `executing-plans` implements the tasks in this session.
- **subagent-driven:** `subagent-driven-development` gives each task a fresh
  implementer and a task review.
- **parallel:** needs commit authorization; [parallel](references/parallel.md)
  builds ready tasks at once in worktrees and integrates them one at a time.

If implementation would exceed the approved scope or acceptance, stop for a
new decision; the existing approval does not stretch.

## Execute each task

**REQUIRED SUB-SKILL:** invoke the executor and `tdd` before the first code
task. Test only at the seams the spec's Testing Decisions or the confirmed
task card name; a new seam needs the human's confirmation first.

1. Run `sdd-workspace` with the plan path from state and the current session
   identity; initialize with `progress-init` and keep its ledger format.
2. Code task: write the mapped behavior test, run
   `mulix test run --task N --stage red` and observe the mapped failure,
   implement, then `mulix test run --task N --stage green`. Keep inputs,
   policy and test stable across the pair; an infrastructure failure is not
   RED. A reasoned documentation or verification task runs
   `mulix test run --task N --stage check`.
   Reusing prototype source follows [promotion](references/promotion.md).
3. Record verified step outcomes and command results in the task's
   `### Task N` ledger section. Task files are inputs, not progress files.
4. Check the current GREEN/CHECK with `mulix test receipt --task N` (inline:
   pass it to `task-done`) and close with `- Task N: complete (receipt <id>)`;
   a missing or stale receipt is not completion.
5. With commit authorization, commit the task's changes on the change's
   branch in the same step as its ledger line.

Run tasks at once only through the parallel executor. After an amendment,
resume from current receipts; old ledger entries stay history. Fix a
blocked review that `mulix handoff` lists as one batch:
[review fix](references/review-fix.md).

## Advance

Keep ad-hoc logs and build output in the context's scratch `verification/`
directory (see `mulix-using`). Report the task reviews' rulings and deferred
findings; the whole change gets one two-axis review in verify, and
integration waits for Archive. Then run `mulix guard build-complete` and
`mulix state transition build-complete`: the guard checks the owning ledger
and runner receipts, not rulings or checkboxes. Raise a substantive plan
change with the human instead of editing approved inputs or forcing drift.
