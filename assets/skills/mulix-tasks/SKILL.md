---
name: mulix-tasks
description: Use when the active change is in the tasks phase, after its design was approved and before any code is written.
---

# Tasks phase

Read the confirmed spec at `spec_path` (its Implementation and Testing
Decisions are a bounded change's design), the approved `design_path` for an
architectural change, `.mulix/memory/constitution.md` and `.mulix/quality.yaml`.
Keep the plan inside the approved scope; executor choice belongs to build.

## Slice vertically

- Each task is a tracer bullet: a narrow but complete path through every layer
  it touches, demoable or verifiable on its own. Never split one untestable
  feature into separate "database", "service" and "UI" tasks.
- Size each task to fit in a single fresh context window.
- Put prefactoring first: make the change easy, then make the easy change. A
  wide mechanical refactor runs expand, migrate in batches, then contract.
- An enabling-only task names the behavior and the task it unlocks, plus its
  own executable check.
- Give every task one `**Blocked by:**` line: `none`, or active IDs such as
  `Task 2, Task 4`. Order blockers before dependents. Name shared files, ports,
  data and fixtures; a missing blocker is not proof tasks can run in parallel.

## Write each task card

Fill `.mulix/templates/issue-task-template.md` as one `NN-short-name.md` per
task in the pinned `tasks_dir`. Number the first plan `1..n`; after a
structural amendment follow `task_order` without renumbering. An empty
`tasks_dir` is a legacy change with no plan template: unless its `tasks_path`
plan is already written, ask the human to run `setup-mulix` and register it
again with `mulix new`.

- Stay at module level: behavior, seam, modules and interfaces. No file paths
  or code beyond the `mulix-tests` fence; the implementer derives them with `tdd`.
- Tests drive the seams the spec's Testing Decisions confirmed. A task that
  needs a new seam proposes it in the breakdown for the human to confirm and
  records it on the card; a change to acceptance goes back to specify.
- Each card's fence declares only its own cases, with unique TC IDs across the
  plan. Together the cards cover every AC with concrete Given/When/Then, an
  actual suite, emitted test identity and project-relative test file.
  Final-only Karate coverage goes in its owning card's `verify_cases`.
- Code tasks plan `--stage red` then `--stage green`; non-code tasks give a
  reason and an actual `--stage check`.

## Confirm once and advance

Self-review the whole plan for scope, coverage and executable checks, then
present the numbered breakdown: each task's title, what it delivers and what
blocks it.

- **Bounded and local Markdown, or bounded with one task and
  `autonomous: true`:** after the self-review, proceed; the confirmed spec
  already approved this scope, and one task has no granularity or blockers to
  confirm. An autonomous change publishes it without asking.
- **Otherwise** get one confirmation. On a remote tracker present the
  `mulix tracker publish tasks --dry-run` plan: confirming it also authorizes
  publishing the Issues and their links, as
  [remote tasks](references/remote.md) describes. In the same question, if
  state shows `commit_authorized: false`, ask whether build may commit each
  completed task locally on this change's branch; on a clear yes to that part
  run `mulix state set commit_authorized true`. It never covers pushing,
  opening a PR or merging.
- If the plan would change approved scope or acceptance, stop for a new
  decision before publishing or advancing.

```sh
mulix guard tasks-complete
mulix state transition tasks-complete
```

The guard checks every task section and the AC → TC matrix; on a remote
tracker every task must also be bound and current. Revising an existing plan
uses the amendment route in `mulix-using`.
