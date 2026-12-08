## Task 1: [Observable behavior delivered]

<!-- Save one file per task directly in the change's `issues/` directory,
     e.g. `01-short-name.md`, with at least two filename digits. Keep the
     positive number stable and match it in the heading. Number the
     first plan 1..n; after a structural amendment, use the stable IDs in
     state's task_order. -->

**Spec:** `.mulix/.runtime/<change>/spec.md` — [AC IDs]

**Observable behavior:** [What a caller or user can verify through an approved seam once this slice lands. For an enabling-only task, name the behavior and the task it unlocks.]

**First verification:** [The first test and what it observes: a behavioral RED for code, a meaningful CHECK otherwise.]

**Blocked by:** none

<!-- Replace `none` with active Task IDs, e.g. `Task 2, Task 4`. List blockers
     before dependents in the task order. On a GitHub or GitLab tracker the
     task is published under the spec Issue and linked to each blocker. -->

**Seam:** [The confirmed seam from the spec's Testing Decisions that this task's tests drive.]

**Modules and interfaces:** [The modules this slice changes and the interfaces it adds or changes, at module level. No file paths or code: the implementer derives them test-first with `tdd`.]

**Constraints and shared resources:** [Approved boundaries and resources this task must own or coordinate, such as a schema, a port or a data fixture.]

**Steps:** write the behavior test at the seam, run
`mulix test run --task 1 --stage red --test <suite>:<file>:<identity>` (one
`--test` per test) and observe its failure (not a build or environment
failure), implement the minimum behavior, then run the same command with
`--stage green`. A task with no behavior to drive red runs `--stage check
--reason "<why>"` with the tests that check it. Record results in the build
ledger, not in this file.
