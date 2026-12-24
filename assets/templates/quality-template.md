# Project quality policy

Create `.mulix/quality.yaml` with the project's real commands before approving
its first change. This is project-owned configuration: init/update installs
this reference, never overwrites the policy. Review policy changes like code.
Every configured suite is mandatory for final `mulix verify`, including suites
no acceptance criterion names. Declare unit, integration and final-artifact checks
that the project needs; an undeclared suite cannot be discovered automatically.

Suites may also live in `.mulix/quality.d/*.yaml`, each file holding only a
`suites:` list; they follow those of `quality.yaml` in file-name order, and
`quality.yaml` keeps the `schema`. Suite IDs are unique across all the files,
and anything else in that directory is refused. When concurrent changes each
add suites, give each change or domain its own file there so their branches
merge without conflicts.

`quality.yaml` may also declare one `preflight`: the project's own check that
the environment the suites need is up (databases, ports, buckets, toolchains).
`mulix verify` runs it before any suite, after waiting for the verification lock
that keeps one full run per project on a machine. Another project's full run may
be going at the same time, so give the project ports and databases of its own. A
failing preflight is not a test result: nothing is recorded and the earlier
result stands. `cwd` defaults to `.`, the timeout to 120 seconds (maximum 1800).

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

A suite runs whole in `mulix verify` unless it declares `impact`. While building,
run the project's own test commands; mulix records no result of theirs.

### Suites that fail once

A suite that fails runs once more, whole, before the next suite starts. When
every test that failed passes then, the suite passes and is reported as
unstable. The failure stands at once when a failing test may be the change's
own: it proves an acceptance criterion, or is in a file that differs from the
target branch. So does one that mulix cannot place, so:

- Declare `base`, the target branch as a ref this clone has. Without it mulix
  does not know what the change touched.
- Name each test after its file or class: `tests/test_save.py::test_empty`,
  `src/save.spec.ts#saves an empty form` (from the suite's `cwd` or the project
  root), `org.example.SaveTest#savesAnEmptyForm`. `go-json` names a package, whose
  test files all count. Any other name, such as `lint`, rules a second attempt
  out.
- Report every result: a suite that breaks, or exits nonzero without a failing
  test, does not run again.

mulix looks at the file of the test alone, not at the helpers or base classes it
uses. Karate suites do not run again.

### Suites that run at the same time

Suites run one after another, in the policy's order. Those that don't get in each
other's way may run at the same time; `quality.yaml` groups them by ID:

```yaml
schema: mulix.quality.v1
suites:
  - {id: lint, command: [node, scripts/lint.mjs], cwd: ., format: json, timeout_seconds: 300}
  - {id: unit, command: [node, scripts/unit.mjs], cwd: ., format: json, timeout_seconds: 900}
  - {id: e2e, command: [node, scripts/e2e.mjs], cwd: ., format: json, timeout_seconds: 900}
parallel: [[lint, unit]]
```

- A group starts when the first of its suites is due, and the next suite waits
  for all of them. Each suite belongs to one group at most.
- Group suites only when the machine has the memory for all of them at once,
  next to another project's final run, and when they share no port, database,
  build directory or file. Leave a suite that reads another's output, such as a
  coverage gate, out of its group and after it.
- Compare the run's total time before and after: suites that compete are slower
  together, and time out. Those that fail run again one by one after the group.
- Only `mulix verify` runs suites together; the full backstop does not.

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
- The final run sets `MULIX_INCLUDE_TESTS` for the suite: the tests the
  acceptance mapping names there, one per line and possibly none. Run them whatever else is selected; one that is absent or
  skipped fails the run.

`go-json` and Karate suites cannot declare `impact`.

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
  full backstop below pays for a suite that also declares `impact`, and without
  `regression` for every suite it ran.
- Every criterion still needs a test that passed before the merge, so an owed
  suite cannot be the only one that proves it. Karate suites cannot declare a
  preflight: their scenarios belong to the change itself.

Adding or changing a preflight voids the decision to owe that suite.

### Failures the base branch has too

A test may fail in the final run although the change did not break it. With
`base` declared, `mulix baseline run --checkout DIR` runs the final run's failing
tests in a worktree of the change's base commit that you prepared, and counts how
often each failed. It names them in `MULIX_TESTS`, one per line, as the suite
reports them. Read it to run only those tests, e.g. Surefire
`-Dtest=Class#method`, a Vitest name filter, or the packages plus
`go test -run '^(TestA|TestB)$'`. A command that ignores it runs whole. A human may then let one through:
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

Once a change merged, every test must pass on the target branch before archive,
unless the final run ran every suite whole on exactly what merged. By default
`mulix regression run --checkout DIR` runs every suite above there, as the target
branch defines them. A project whose suites select by `impact` declares what runs
every test instead, one or both:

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
  of the target branch, moved to the newest commit. It prints JSON results like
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
recorded run. `karate.environment` and `karate.env` are optional. List only the
project environment variable names the test needs; provide values separately.
Mulix owns argv, cwd and output paths for this format. It never downloads a JAR.

Use `.mulix/.runtime/<change>/tests/features/task-N/` for the `.feature` entries a
task writes, `features/final/` for the change's own, and `helpers/` for reusable
`.feature`/`.js`, optionally including `helpers/karate-config.js`. Feature
includes can use `this:../../helpers/...` from a directly nested task entry.
Keep reports, logs, credentials and the JAR out of `tests/`.

While building, run a feature from the same JAR, with the output in scratch:

```sh
tests=.mulix/.runtime/<change>/tests
java -jar "$MULIX_KARATE_JAR" run --no-pom -w "$tests" -g "$tests/helpers" \
  -f '~html,karate:jsonl' -o "$(mulix context show --field scratch-dir)/verification/karate" \
  "$tests/features/task-N/name.feature"
```

Add `-e <environment>` when the policy sets one. Final verification runs every
feature entry of the change, not helpers as standalone cases, and all other
configured suites. Name a Karate test in the acceptance mapping as
`<feature path>#<exact scenario name>` (the expanded Outline name), its feature
path being root-relative. A zero exit on a dry run, empty scope, or skipped
required scenario is not PASS.

All suites require executed, non-skipped tests, except one that reports a
checked `none` scope; mapped tests must be present and not skipped.
Missing/malformed/duplicate results, inconsistent exit codes and infrastructure
failures fail closed. Unmapped skips are counted and reported; review their
reasons before delivery. stdout, which carries the results, is bounded to 16
MiB: a suite that prints more did not finish, like one that times out or is
killed, unless it had reported a failed test. stderr is a log, cut off at the
same size without affecting the result. Keep generated build/test output in
ignored directories or context scratch so it does not change source during the
run. Git projects fingerprint tracked plus nonignored untracked files; non-Git
projects scan regular files. Ignored application inputs and external
services/dependencies are not fully bound: promote important inputs to tracked
files and qualify externally in CI.
