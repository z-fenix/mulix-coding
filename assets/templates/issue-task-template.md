## Task 1: [Observable behavior delivered]

<!-- Workflow v2. Save one file per task directly in the change's `issues/`
     directory, e.g. `01-short-name.md`, with at least two filename digits.
     Keep the positive number stable and match it in the heading and YAML.
     Number the first plan 1..n; after a structural amendment, use the stable
     IDs in state's task_order. v1 changes use templates/v1/. -->

**Spec:** `.mulix/.runtime/<change>/spec.md` — [requirement and AC IDs]

**Observable behavior:** [What a caller or user can verify through an approved seam once this slice lands. For an enabling-only task, name the behavior and the task it unlocks.]

**First verification:** [The smallest mapped AC/TC and its observation: a behavioral RED for code, a meaningful CHECK otherwise.]

**Blocked by:** none

<!-- Replace `none` with active Task IDs, e.g. `Task 2, Task 4`. List blockers
     before dependents in the task order. On a GitHub or GitLab tracker the
     task is published under the spec Issue and linked to each blocker. -->

**Seam:** [The confirmed seam from the spec's Testing Decisions that this task's tests drive.]

**Modules and interfaces:** [The modules this slice changes and the interfaces it adds or changes, at module level. No file paths or code: the implementer derives them test-first with `tdd`.]

**Constraints and shared resources:** [Approved boundaries and resources this task must own or coordinate, such as a schema, a port or a data fixture.]

Keep one `mulix-tests` fence for this task. Declare only this task in `tasks`
and only its cases in `cases`. Use unique TC IDs across all task documents;
together the tasks must cover every AC and each needs an executable case.
Use the exact emitted test identity and the project-relative test file. The
task responsible for a final-only Karate case adds `verify_cases` with task `0`
in this same fence; see `.mulix/templates/quality-template.md`.

```mulix-tests
tasks:
  - number: 1
    kind: code
cases:
  - id: TC-001
    criterion: AC-001
    task: 1
    point: exact value preservation
    given: a literal input
    when: the public operation runs
    then: the returned value equals the literal input
    suite: unit
    test: fixture#TestValue
    file: value_test.go
```

**Steps:** write the mapped test at the seam, run
`mulix test run --task 1 --stage red` and observe the mapped failure (not a
build or environment failure), implement the minimum behavior, then run
`mulix test run --task 1 --stage green`. A non-code task uses
`kind: verification` or `kind: documentation`, an explicit `reason`, and an
actual `--stage check`. Record results in the build ledger, not in this file.
