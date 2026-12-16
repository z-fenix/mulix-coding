---
name: mulix-tasks
description: Use when the active change is in the tasks phase, after its design was approved and before any code is written.
---

# Tasks phase

Read the confirmed spec at `spec_path` (its Implementation and Testing
Decisions are a bounded change's design), the approved `design_path` for an
architectural change, `.mulix/memory/constitution.md` and `.mulix/quality.yaml`
(with any `.mulix/quality.d/*.yaml`).
Keep the plan inside the approved scope; the
[shared rules](../mulix-using/references/shared-rules.md) apply throughout.

## Slice vertically

- Each task is a tracer bullet: a narrow but complete path through every layer
  it touches, demoable or verifiable on its own. Never split one untestable
  feature into separate "database", "service" and "UI" tasks.
- Size each task to fit in a single fresh context window.
- Put prefactoring first: make the change easy, then make the easy change. A
  wide mechanical refactor runs expand, migrate in batches, then contract.
- An enabling-only task names the behavior and the task it unlocks. No task
  only checks: a behavior's tests belong to the task that builds it, and the
  change's acceptance runs in verify.
- Order blockers before dependents. Name shared files, ports, data and
  fixtures; a missing blocker is not proof tasks can run in parallel.
- A bounded change one task delivers needs no card: the spec is Task 1 and its
  Issue the ticket. After the self-review run
  `mulix state transition tasks-complete --single-task`, with no confirmation.

## Write each task card

Copy `.mulix/templates/issue-task-template.md` to one `NN-short-name.md` per
task in the pinned `tasks_dir`; the file is the task Issue. The filename's
number is the task's identity: number the first plan `1..n`; after a
structural amendment follow `task_order` without renumbering.

- **Title:** the H1 `# <area>: <behavior>`, a statement of what holds once the
  task lands, unique in the plan. No task number or change ID.
- **What to build:** the end-to-end behavior from the user's view; add the seam
  the tests drive, module-level interfaces and shared resources when needed.
  No file paths, code, test cases or layered steps: the implementer derives
  them with `tdd`. Name in the breakdown any seam the spec's Testing
  Decisions lack.
- **Acceptance criteria:** `- [ ] AC-NNN <text>` lines quoting the spec's
  criteria exactly; together the tasks deliver every AC.
- **Blocked by:** one `- <title>` line per blocking task, its exact H1, or
  `None (can start immediately)`. Mulix adds `## Parent` when publishing.

## Confirm once and advance

Self-review the whole plan for scope, coverage and executable checks, then
present the numbered breakdown: each task's title, what it delivers and what
blocks it.

- **Bounded and local Markdown:** after the self-review, proceed; the
  confirmed spec already approved this scope.
- **Otherwise** get one confirmation. On a remote tracker present the
  `mulix tracker publish tasks --dry-run` plan: confirming it also authorizes
  publishing the Issues and their links, as
  [remote tasks](references/remote.md) describes. In the same question, if
  state shows `commit_authorized: false`, ask whether build may commit each
  completed task locally on this change's branch; on a clear yes to that part
  run `mulix state set commit_authorized true`.
- If the plan would change approved scope or acceptance, stop for a new
  decision before publishing or advancing.
- **More than six tasks:** say so with the breakdown and propose splitting
  off the tasks that can merge on their own as a later change: every extra
  task keeps the branch open longer and adds merges of the default branch
  and full verification runs. Splitting narrows the approved scope, so a yes
  returns to specify.

```sh
mulix state transition tasks-complete
```

The guard checks every card's title and sections, the quoted criteria and
their coverage, and the blocker titles; on a remote tracker every task must
also be bound and current. Revising a confirmed plan is an amendment.
