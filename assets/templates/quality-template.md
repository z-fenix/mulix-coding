# Project quality policy

Create `.mulix/quality.yaml` with the project's real commands before approving
its first test matrix. This is project-owned configuration: init/update installs
this reference, never overwrites the policy. Review policy changes like code.
Every configured suite is mandatory for final `mulix verify`, including suites
not referenced by a task. Declare unit, integration and final-artifact checks
that the project needs; an undeclared suite cannot be discovered automatically.

Suites may also live in `.mulix/quality.d/*.yaml`, each file holding only a
`suites:` list; they follow those of `quality.yaml` in file-name order, and
`quality.yaml` keeps the `schema`. Suite IDs are unique across all the files,
and anything else in that directory is refused. When concurrent changes each
add suites, give each change or domain its own file there so their branches
merge without conflicts.

`quality.yaml` may also declare one `preflight`: the project's own check that
the environment the suites need is up (databases, ports, buckets, toolchains).
`mulix verify` runs it before any suite, after waiting for the machine-wide
verification lock that keeps one full run per machine. A failing preflight is
not a test result: nothing is recorded and the earlier result stands. `cwd`
defaults to `.`, the timeout to 120 seconds (maximum 1800).

```yaml
preflight:
  command: [python3, scripts/preflight.py]
  timeout_seconds: 60
```

It is for what every suite needs. A suite that needs more than each machine has
declares its own; see "Suites whose environment may be missing" below.

```yaml
schema: mulix.quality.v1
suites:
  - id: unit
    command: [go, test, -json, -count=1, ./...]
    cwd: .
    format: go-json
    timeout_seconds: 300
```

Commands are argv arrays with no implicit shell; cwd is a physical directory
inside the project. Timeout defaults to 300 seconds, maximum 7200. Go commands
must disable result caching (`-count=1`) and avoid repeated identities (`-count`
greater than 1 or repeated `-cpu` values). Nested Go modules need separate suites
with their own cwd; root `./...` does not include them.

Formats:

- `go-json`: exact case identity is `Package#Test` from `go test -json` events.
  A mapped subtest uses its full name, e.g. `example.org/app#TestSave/invalid`.
- `json`: a real test adapter emits one JSON object per test on stdout, e.g.
  `{"name":"cli.creates-item","status":"pass"}`. Status is pass/fail/skip;
  failures must exit nonzero. Send diagnostic prose to stderr. Adapt the real
  framework's result stream, not an unconditional echo or a summary string.

A task run sets `MULIX_TESTS` for each non-Karate suite it runs: the identities
it names there, one per line, as the suite reports them. Read it to run only
those tests, e.g. Surefire `-Dtest=Class#method`, a Vitest name filter, or the
packages plus `go test -run '^(TestA|TestB)$'`. A command that ignores it runs
whole. `mulix verify` never sets it: a suite runs whole there unless it declares
`impact`, so a task's GREEN proves its named tests and regressions elsewhere
surface at the final run.

### Suites that select tests by impact

A `json` suite too slow to run whole for every change may pick its tests by
what the change touches. It must declare so, or its report would claim more
than it ran:

```yaml
schema: mulix.quality.v1
base: origin/main
suites:
  - id: web
    command: [python3, scripts/web_tests.py]
    cwd: .
    format: json
    timeout_seconds: 900
    impact:
      paths: ['web/**', 'shared/**/*.ts', package.json]
```

- `base` names the target branch, as a ref this clone has. mulix compares the
  change with the commit where it left that branch and never fetches; a base
  it cannot read stops the final run before anything is recorded.
- `impact.paths` lists the files the suite covers, relative to the project
  root. `*` and `?` stay within one path segment, `**` spans any number of
  them, and a pattern that matches a directory covers everything in it. List
  fixtures, resources and shared code as well as the sources.
- In the final run the suite prints exactly one scope line among its results:
  `{"scope":"whole|selected|none","reason":"..."}`. `whole` and `selected` need
  at least one executed test. `none` needs a reason and no test results: it is
  reported as not applicable, never as passed. Don't print a placeholder pass.
- mulix checks `none` itself. When a file the change touches (committed,
  staged, edited, deleted or untracked) matches `impact.paths`, the run fails
  and lists those files.
- The final run sets `MULIX_INCLUDE_TESTS` for the suite: the tests the change
  names there, registered by a task or mapped to a criterion, one per line and
  possibly none. Run them whatever else is selected; one that is absent or
  skipped fails the run.

Task runs set `MULIX_TESTS` as usual and need no scope line. `go-json`
and Karate suites cannot declare `impact`.

A policy with an `impact` suite must also declare `regression`, the full
backstop below: the final run no longer runs every test.

### Suites whose environment may be missing

A suite that needs a service, a browser or data some machines lack declares its
own `preflight`, with the same fields as the project's. The policy then needs
`base`:

```yaml
schema: mulix.quality.v1
base: origin/main
suites:
  - id: stack
    command: [python3, scripts/stack_tests.py]
    cwd: .
    format: json
    timeout_seconds: 1800
    preflight:
      command: [python3, scripts/stack_ready.py]
```

- `mulix verify` tries every suite's preflight before it runs any suite. Exit 0
  only when the suite's tests can run: a check that passes too easily turns a
  missing environment into test failures, and those cannot be owed.
- When one fails, nothing runs and nothing is recorded. A human may then let the
  change owe the suite: `mulix owed accept --suite stack --reason "..."`. The
  final run passes without it and reports it as not run.
- After the merge, `mulix owed run --checkout DIR` runs the owed suites, whole,
  in a clean worktree of the target branch. Archive waits until each passed. The
  full backstop below pays for a suite that also declares `impact`.
- Every criterion still needs a test that passed before the merge, so an owed
  suite cannot be the only one that proves it. Karate suites cannot declare a
  preflight: their scenarios belong to the change itself.

Adding or changing a preflight keeps task receipts and voids the decision to owe
that suite.

### Failures the base branch has too

A test may fail in the final run although the change did not break it. With
`base` declared, `mulix baseline run --checkout DIR` runs the final run's failing
tests, through `MULIX_TESTS`, in a worktree of the change's base commit that you
prepared, and counts how often each failed. A human may then let one through:
`mulix baseline waive --test SUITE:IDENTITY --issue N --reason "..."`. The final
run passes when every failure is waived, and lists each one. Changing the
suite's definition voids its waivers.

A waived failure must not hide the tests after it, so a suite has to run to the
end when a test fails: no fail-fast option, such as `-failfast` or `--bail`.
mulix cannot see a test that never ran. It refuses a waiver only where it can
tell: an incomplete result, a killed command (exit 126 or more) or a Go package
that panicked or exited. Karate scenarios are never waived.

When there are waivers, the final run sets `MULIX_WAIVED_TESTS` for every
non-Karate suite: the waived tests of all suites, one per line. A gate that
depends on other suites' results, such as differential coverage, may leave them
out. Suites keep running and reporting a waived test; don't skip it.

### Full backstop

Once a change merged, something must run every test on the target branch, and
archive checks that it passed. Declare what does, one or both:

```yaml
regression:
  workflow: ci.yml                       # a file in .github/workflows
  command: [python3, scripts/all_tests.py]
  cwd: .
  timeout_seconds: 7200                  # 1..14400, default 3600
```

- `workflow`: mulix asks GitHub, for a change merged on GitHub, for a run of
  this workflow on the target branch since the merge, at the merge result or a
  later commit. Only `success` counts; archive names a run that failed, was
  cancelled, is still running or did not start (no job ran a step). Pull request
  runs never count. Its failures cannot be waived.
- `command`: `mulix regression run --checkout DIR` runs it in a clean worktree
  of the target branch at the merge result or later. It prints JSON results like
  a `json` suite, gets no `MULIX_TESTS` and must report `whole` if it prints a
  scope line. It needs `base`. The result is kept on this machine (user cache
  directory, or `MULIX_REGRESSION_DIR`) by repository, commit and command, so
  one run serves every change that commit contains.
- A failure of the command that the target branch had before the merge may be
  waived as above: `mulix baseline run --checkout DIR` in a worktree of the
  target before the merge, then `mulix baseline waive --test
  regression:IDENTITY ...`. Archive checks that each waiver's Issue is open.

A changed command, `cwd` or timeout needs a new result and voids its waivers.

### Opt-in Karate RC1 suite

```yaml
schema: mulix.quality.v1
suites:
  - id: karate
    format: karate-jsonl
    timeout_seconds: 300
    karate:
      version: 2.1.5.RC1
      sha256: 9e5fc19c560fa6824aae07a52ec8ca11542ecf6e93bd9f823b039477525cf9e3
      environment: qa
      env: [APP_BASE_URL]
```

Supply the reviewed JAR as an absolute `MULIX_KARATE_JAR` path. The runner
uses Java 21+ from PATH or an absolute `MULIX_KARATE_JAVA` installation binary;
it checks the JDK's `release` metadata without launching Java to check a
receipt. `karate.environment` and `karate.env` are optional. List only the
project environment variable names the test needs; provide values separately.
Mulix owns argv, cwd and output paths for this format. It never downloads a JAR.

Use `.mulix/.runtime/<change>/tests/features/task-N/` for that task's `.feature`
entries, `features/final/` for final-only entries, and `helpers/` for reusable
`.feature`/`.js`, optionally including `helpers/karate-config.js`. Feature
includes can use `this:../../helpers/...` from a directly nested task entry.
Keep reports, logs, credentials and the JAR out of `tests/`.

Name a Karate test `<feature path>#<exact scenario name>` (the expanded
Outline name), its feature path being root-relative. A task run passes
`--test <suite>:<feature path>:<feature path>#<scenario>` for its own entries;
final-only scenarios are named in the report's acceptance mapping. Task
commands use only the named entries; final verification
runs all task and final entries, not helpers as standalone cases. It also runs
all other configured mandatory suites. Read the produced JSONL evidence; a zero
exit on a dry run, empty scope, or skipped required scenario is not PASS.

All suites require executed, non-skipped tests, except one that reports a
checked `none` scope; mapped tests must be present and
not skipped. Missing/malformed/duplicate results, inconsistent exit codes and
infrastructure failures fail closed. Unmapped skips are counted and reported;
review their reasons before delivery. stdout and stderr are separately bounded
to 16 MiB. Keep generated build/test output in ignored directories or context
scratch so it does not change source during the run. Git projects fingerprint
tracked plus nonignored untracked files; non-Git projects scan regular files.
Ignored application inputs and external services/dependencies are not fully
bound: promote important inputs to tracked files and qualify externally in CI.

Build a task one slice at a time: write a test, run `mulix test run --task N
--stage red --test <suite>:<file>:<identity>`, implement, then run `--stage
green` naming that test and every test the task named before. Every test a RED
names must fail; a GREEN names every test of its RED and of the task's previous
GREEN, and the RED's test files may not change before it. A successful RED
command exits zero because it observed the required failures; the receipt
retains the subprocess's actual nonzero exit. Spec and plan definitions stay
stable between a RED and its GREEN. A task receipt binds only the suites it ran:
adding a suite leaves it valid, and changing one it ran needs only a new GREEN. Keep native step progress in the SDD
ledger; only legacy `tasks.md` normalizes checkbox-status edits. A task with no
behavior to drive red, or behavior delivered before the change was registered,
uses `check` with a concrete `--reason`; `mulix verify` lists those tasks.
The CLI saves task receipts only to existing state.yaml; `mulix verify` keeps
its runs in the report's `## Quality runs` section, the latest in full and
each earlier one on a line. Human prose cannot substitute for execution.

A native change's verification maps its criteria to tests, reviews, then runs
every suite once. The report is the native change's pinned
`.mulix/.runtime/<change>/report.md`; a legacy change uses its existing
`docs/changes/<change>/report.md` and runs step 5 before step 3.

1. For a native change, write the acceptance mapping in the report: under
   `## Acceptance mapping`, one ``- AC-001: `suite` `test identity` `` line
   per acceptance criterion, `; ` between tests. Any test a suite runs may
   prove a criterion, whether or not a task registered it.
2. Run `mulix handoff`. It prints the mapping, marks the tests no task
   registered and lists the tasks closed by CHECK, without running a test.
3. Review the delivery independently on two axes, standards and spec, with
   that list in hand.
4. Record the verdict in the report's `mulix-review` fence, editing nothing
   else in the report, then run `mulix review`:

   ```mulix-review
   reviewer: actual reviewer identity or review session reference
   result: approved
   axes:
     standards: approved
     spec: approved
   blocking: []
   deferred: []
   ```

   Blocked: `mulix state transition verify-fail`. Blocked again on a
   re-review: mulix waits for a human's choice, recorded with
   `mulix review --decide fix|waive --reason "..."` or `mulix amend`.
5. Approved: run `mulix verify`. It runs every mandatory suite, whole or in
   the scope it reports, and judges each AC by its mapped tests. A mapped test
   that is absent or skipped fails the run, which lists its criterion, suite,
   identity and the closest names the suite has; after correcting a wrong name,
   run again. A retry on unchanged inputs reruns only the suites the previous run did not pass
   and lists the reused ones; `--fresh` reruns all.
6. Green: `mulix state transition verify-pass`. Red:
   `mulix state transition verify-fail`.

All mandatory suites and mapped cases must pass against current inputs, except
for the failures a human waived. The
native report records the spec and task paths and SHA-256 digests actually
run against, the checked receipt IDs, and suite results. Editing source,
tests, spec, policy, task definitions (including file names) or the final
report invalidates final evidence. If finishing changes the revision after verify-pass, rerun
`mulix verify` in the not-yet-archived archive phase before `archived`.
Failed/incomplete retries supersede old successes. A corrective `verify-fail`
or a new `build-complete` verification cycle invalidates old final verification;
historical task RED/GREEN provenance remains. Correct the underlying
failure; do not use `--force` to claim acceptance. Recovery requires an explicit
`--reason`, records guard overrides and creates no test qualification.

This is local evidence, not cryptographic attestation or proof of integration.
Review identity is a local claim; semantic assertion quality and reviewer
independence need human review. A writer controlling policy, adapters and all local files can forge
claims outside this workflow's assurance boundary.
