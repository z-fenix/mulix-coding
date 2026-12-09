---
name: mulix-build
description: Use when the active change is in the build phase, before writing any production code or test for it.
---

# Build phase

## Start from a fresh context

Begin build after `/clear` or in a new session, then run `mulix handoff`. It
names the spec, approved task files (a single-task change's is the spec),
owning ledger, recorded receipts and the first unfinished task in `task_order`. Read those inputs before acting. Pass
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

The track picks the executor (`mulix state show` prints it): inline for a
bounded change, subagent-driven for an architectural one. Run parallel only
when the human asks for it; [parallel](references/parallel.md) records it.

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
2. Code task: write the behavior test, run `mulix test run --task N --stage
   red --test <suite>:<file>:<identity>` (one `--test` per test) and observe
   its failure, implement, then rerun it with `--stage green`. Keep inputs,
   policy and the named tests the same across the pair; an infrastructure
   failure is not RED. A documentation or verification task runs `--stage
   check --reason "<why>"` with the tests that check it.
   Reusing prototype source follows [promotion](references/promotion.md).
3. Record verified step outcomes and command results in the task's
   `### Task N` ledger section. Task files are inputs, not progress files.
4. Once its GREEN/CHECK passed, close it with `- Task N: complete` (inline:
   `task-done`). The guards take its latest receipt from state; a missing or
   stale receipt is not completion.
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
integration waits for Archive. Then run
`mulix state transition build-complete`: its guards check the owning ledger
and runner receipts, not rulings or checkboxes. Raise a substantive plan
change with the human instead of editing approved inputs or forcing drift.
