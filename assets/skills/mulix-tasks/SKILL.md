---
name: mulix-tasks
description: Use when the active change is in the tasks phase, after its design was approved and before any code is written.
---

# Tasks phase

**REQUIRED SUB-SKILL:** use `writing-plans` for decomposition, executable
steps, and self-review. Use the destinations and phase exit below instead
of its default save path and handoff.

## Inputs

Run `mulix state show`. Read `spec_path`, the approved design at `design_path`,
and the project constitution. For an already-approved older bounded change
with no design file, recover its previous approval from the existing handoff;
do not require a new file or approval retroactively. Stop if the approved
bounds cannot be recovered. Keep the plan within the approved design and scope.

## Slice by behavior

Start with the smallest result a user or caller can exercise through an
approved seam. Each task card leads with the observable result, its first
mapped verification, and the prerequisites before listing files and steps.
Avoid separate “database”, “service” and “UI” tasks for one untestable
feature. For enabling-only work, name the behavior and owning task it unlocks
and its own executable check. Keep the full AC/TC coverage.

Write one `**Blocked by:**` line per task: `none` only if checked, otherwise
a comma-separated list of active IDs such as `Task 2, Task 4`. Keep blockers
before dependents in the approved order. Name shared files, ports, data,
schemas or fixture resources explicitly; no listed dependency alone does not
make concurrent work safe. This is advisory handoff metadata, not a new gate.

## Write the approved inputs

Keep bound snapshots read-only. For a bound task under amendment, draft
its proposed Issue body separately and synchronize only through the approved
route below.

- **Native (`runtime-issues-v1`):** Use `.mulix/templates/issue-task-template.md`
  to write one direct `NN-short-name.md` in the pinned `tasks_dir` per task.
  Number the first plan `1..n`; after structural revision follow `task_order`
  in state, without renumbering. Match the stable ID in the filename, single
  `## Task N:` heading, and the one task in its `mulix-tests` fence. Include the exact
  `spec_path`, requirement/AC IDs, design constraints, dependencies, interfaces
  and review cases that task owns. Use this per-task format instead of the
  combined plan header and checkbox tracking; native progress goes in the
  Build ledger, not these files.
- **Legacy:** Use `.mulix/templates/tasks-template.md` (or the project's
  `mulix preset resolve tasks-template` override), with the combined plan
  header, Spec/Design references, Global Constraints, Review Focus and
  ordered `## Task N:` sections. Use `tasks_path` or, if unset,
  `docs/changes/<change>/tasks.md`. Keep step checkboxes initially unchecked.

For either layout:

- The matrix covers every AC and every task with concrete Given/When/Then,
  an actual suite, emitted test identity and project-relative test file.
  Native task files declare only their own cases, with unique TC IDs across
  the plan. Put final-only Karate coverage in its owning file's `verify_cases`
  (`task: 0`). Check `.mulix/quality.yaml` against the installed
  `quality-template.md`; have the project owner resolve missing suite policy.
- Code tasks plan `mulix test run --task N --stage red`, an implementation
  change, then `--stage green`, with expected observations. Non-code tasks
  declare a reason and an actual `--stage check`. Name remaining gates and
  who owns integration evidence; a task GREEN alone is not that evidence.
- Self-review the complete plan for scope, coverage and executable steps.
  For a bounded change within the approved design, report the result and
  proceed without asking the human to approve the same scope again. For an
  architectural change, present the plan for human review and revise the
  drafts on feedback. If the plan changes approved scope or acceptance,
  stop before publishing or advancing and get a new decision. Executor
  selection and implementation belong to Build.

## Advance

**Existing plan under amendment:** keep every surviving task's ID, path and
Issue binding. Change membership or order only after a confirmed
[`--task-order` amendment](../mulix-using/references/amendment.md#structural-task-set-amendment).
Keep retired documents out of the executable plan without deleting them.
Review the changed plan before advancing. Preserve the
confirmed earlier tasks; if a change affects one of them or its inputs,
revise the amendment's scope rather than reusing its evidence. For an
already published task, show the exact proposed body and obtain separate
edit authorization for the original Issue. Then use `mulix tracker preview task-N`
and confirmed `mulix tracker apply task-N --expect TOKEN` for the local snapshot.
Do not republish a bound task.

For new task publication on `github` or `gitlab`, run `mulix tracker publish tasks --dry-run` in
this phase. Show the exact batch and target. Only after explicit publication
approval, run `mulix tracker publish tasks --expect TOKEN`. A pending intent
needs a fresh reviewed dry run for reconciliation, not another create or an
alternate exporter. Bound task snapshots are read-only: use the confirmed
sync workflow for authorized Issue edits. Markdown and legacy skip publication.

For legacy only, record the plan path with `mulix state set tasks_path <path>`.
Then run `mulix guard tasks-complete` and `mulix state transition tasks-complete`.
The remote gate requires a verified current spec and one exact current binding
per task. Stop on drift or missing mappings; do not force the gate.
