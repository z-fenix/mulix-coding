---
name: mulix-tasks
description: Use when the active change is in the tasks phase, to break its spec into tasks and have both confirmed before any code is written.
---

# Tasks phase

Read the spec at `spec_path` (its Implementation and Testing
Decisions are the design), `.mulix/memory/constitution.md` and
`.mulix/quality.yaml` (with any `.mulix/quality.d/*.yaml`).
Keep the plan inside its scope; the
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

## Confirm the delivery and advance

Self-review the whole plan for scope, coverage and executable checks. If
slicing shows the spec wrong or incomplete, correct `spec.md` now; an amendment
that returned here from a later phase goes back to specify for that instead.

Present the exact spec and the numbered breakdown together: each task's title,
what it delivers and what blocks it. Ask one question, the
[delivery confirmation](../mulix-using/references/shared-rules.md#what-waits-for-the-human).
On the human's clear yes:

```sh
mulix approve
mulix tracker publish    # GitHub or GitLab tracker only
mulix state transition tasks-complete
```

- A correction goes into the files first, then the question again: `mulix
  approve` covers the texts exactly as they are.
- On a remote tracker those files become the Issues:
  [remote tasks](references/remote.md).
- **More than six tasks:** say so with the breakdown and propose splitting
  off the tasks that can merge on their own as a later change: every extra
  task keeps the branch open longer and adds merges of the default branch
  and full verification runs. A yes narrows the spec first.

The guard checks the confirmation, every card's title and sections, the quoted
criteria and their coverage, and the blocker titles; on a remote tracker every
task must also be bound and current. Revising a confirmed plan is an amendment.
