---
name: mulix-build
description: Use when the active change is in the build phase, before writing any production code or test for it.
---

# Build phase

Read `mulix state show`: `spec_path` and, for `runtime-issues-v1`, the
numbered files in `tasks_dir` are the approved inputs. A legacy change uses
its single `tasks_path` plan. If state shows `task_order`, schedule only
those IDs in that order. Pass each stable ID, not its position, to task and
Issue commands. Read the spec and active plan before implementation.

## Choose the executor

Keep a recorded `execution_method` on resume or after feedback unless
the human asks to change it. Record an explicit executor choice if already
provided. Otherwise default to `mulix state set execution_method inline` for a
bounded plan that passed self-review against its approved short design.
For an architectural change, or an older change without a recoverable
bounded handoff, recommend a method and record the human's choice. If
implementation would exceed the approved scope or acceptance criteria,
stop for a new decision rather than treating the existing approval as permission.

- **subagent-driven:** `subagent-driven-development` implements and reviews
  each task before a whole-change review.
- **inline:** `executing-plans` implements tasks in this session, followed
  by a fresh whole-change review.

**REQUIRED SUB-SKILL:** invoke the chosen executor and use
`test-driven-development` before the first code task. For reasoned non-code
tasks use CHECK as defined by their matrix. Use a worktree only with the
human's permission; commands and hook context must refer to the same checkout.

## Execute and record

On resume, use `mulix handoff` to locate the owning ledger, completed task
evidence and the first unfinished task in approved order. Read the referenced
plan and current notes. If a receipt is valid for closure, record it through
the executor rather than re-running the suite just to resume. A missing or
ambiguous dependency hint is not proof of independence; inspect the task.
Only parallelize tasks with verified independent prerequisites and disjoint
files, fixtures, services and other shared resources. Otherwise stay sequential.

After an amendment, use current task receipts rather than old completion
markers to choose what to resume. Keep the old ledger as history. Retake
retired or invalidated task evidence on the applicable baseline; request a
new scope decision if you cannot establish it safely.

1. Use `sdd-workspace` with the selected plan path from state, from the
   project root with the current session identity. Native work uses the
   owning `sdd/issues/` workspace; legacy uses its plan-file workspace.
   Keep its `plan-path`, `progress.md`, briefs, reports and review packages
   for recovery and guards. Use `progress-init` and the executor's ledger
   format, preserving existing history.
2. For code, write an executable behavior test. Run
   `mulix test run --task N --stage red` and observe the mapped failure.
   Make the implementation change, then run `mulix test run --task N --stage green`.
   Keep the approved inputs, policy and test stable across the RED/GREEN pair.
   An infrastructure failure is not RED. For a reasoned documentation or
   verification task run `mulix test run --task N --stage check`.

   **Promotion from a spike:** Start from the delivery baseline without the
   prototype implementation. Derive or review the mapped test against the
   approved spec and observe its behavioral RED there. Only then apply the
   prototype source needed for this task, run GREEN, and review the result.
   A separately built, throwaway prototype is not production code written
   ahead of its test: it can be reused *after* RED without rewriting it.
   This promotion rule applies to both executors, ahead of generic TDD
   cleanup guidance. When dispatching an implementer, pass the prototype
   location and the RED-before-import rule alongside the task brief.
   Keep the original prototype outside the delivery workspace; its logs,
   pass claims and approvals do not count toward closure. If early reuse
   already made the test pass, preserve the work and agree how to restore
   the pre-prototype baseline safely. RED and GREEN must run in the same
   delivery checkout and change. Stop if that baseline cannot be restored;
   a passing test, an artificial failure, or a CHECK cannot substitute for RED.

3. Record verified step outcomes and command/result evidence in the task's
   `### Task N` ledger section. **Native task files are not progress
   files:** preserve their prose and inputs, including all step markers.
   **Legacy only:** mark only verified step checkboxes `[X]` in `tasks.md`
   and refresh that task's brief via `task-brief`. Skipped/future steps and
   fenced examples stay unchanged. Commit only with authorization.
4. Check the actual current GREEN/CHECK with `mulix test receipt --task N`
   after execution and review. For inline pass that read-only command to
   `task-done`, rather than running GREEN/CHECK again. For native completion,
   the owning ledger must contain `- Task N: complete (receipt <id>)` with
   the exact current receipt ID. For legacy retain `- Task N: complete`
   (old plain lines remain valid). A missing or stale receipt is not
   completion. Use the runner summaries in the existing task report and
   record relevant evidence there without overwriting them.

### Optional task Issue closure (GitHub/GitLab only)

While still in Build with that task's current receipt and ledger entry,
run `mulix tracker close task-N --dry-run`. Show the identified Issue and
eligibility. Only with separate explicit authorization, run
`mulix tracker close task-N --expect TOKEN` for that view. Otherwise leave
it open. This changes tracker status only; it neither reruns tests nor
establishes review or integration. A later change can stale the receipt.

## Advance

Resolve ad-hoc logs and build output under the current context's scratch
`verification/`, not under the retained plan. See `mulix-using` for the
runtime artifact policy. Keep the task progress ledger and report summaries.

Finish the executor's review and report rulings and deferred findings, but
leave branch integration to Archive. Run `mulix guard build-complete`, then
`mulix state transition build-complete`. The gate checks the complete owning
ledger and runner evidence; a ruling, checkbox, or remote close is not proof
of execution. For GitHub/GitLab all bound snapshots must still be current.
If the plan needs a substantive change, stop and raise it with the human
instead of editing approved inputs or forcing past drift.
