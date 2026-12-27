# Project quality policy

`.mulix/quality.yaml` tells mulix **what the project's tests are and how to run
them**: which suites there are, the command of each, what it needs, and which may
run at the same time. mulix knows no test framework. It runs these commands, reads
the result of every test they print, and lets a change merge and archive only on
those results: a suite that is missing here is never run and never missed. What
people and agents should do belongs in the constitution, not here.

Create it with the project's real commands before approving its first change. It is
project-owned configuration: init/update installs this reference, never overwrites
the policy. Review policy changes like code. Every configured suite is mandatory:
the final `mulix verify` runs each, also one that no acceptance criterion names, or
the merge queue does where the project has one. Declare the unit, integration and
final-artifact checks that the project needs.

Where to look below:

| To | Read |
| --- | --- |
| declare the first suites | the next examples and "Formats" |
| make a slow run shorter | "Suites by what they need", "Suites that run in shards", "Suites that run at the same time" |
| test before every merge, a batch at a time | "A merge queue" |
| run the queue on another machine | "Places" |
| let a machine lack an environment | "Suites whose environment may be missing" |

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

Either may add how long the test took: `"seconds": 1.5` in a `json` line; `go-json`
has it already. mulix divides shards by it, and judges nothing by it.

A suite runs whole in `mulix verify` unless it declares `impact` or the project has
a merge queue. While building, run the project's own test commands; mulix records
no result of theirs.

### Suites that fail once

A suite that fails runs once more before the next suite starts, whole, or the shards
that failed when it runs in shards. When every test that failed passes then, the
suite passes and is reported as unstable. The failure stands at once when a failing test may be the change's
own: it proves an acceptance criterion, or is in a file the change touched. So
does one that mulix cannot place, so:

- Declare `base`, the target branch as a ref this clone has. Without it mulix
  does not know what the change touched.
- Name each test after its file or class: `tests/test_save.py::test_empty`,
  `src/save.spec.ts#saves an empty form` (from the suite's `cwd` or the project
  root), `org.example.SaveTest#savesAnEmptyForm`. `go-json` names a package, whose
  test files all count. Any other name, such as `lint`, rules a second attempt
  out.
- Report every result: a suite that breaks, or exits nonzero without a failing
  test, does not run again, unless it was stopped in the merge queue.

mulix looks at the file of the test alone, not at the helpers or base classes it
uses. Karate suites do not run again.

### Suites by what they need

Sort the tests by the environment they need before you make anything run at the same
time. One suite for each layer is a good start:

| Suite | Holds | Typical need |
| --- | --- | --- |
| `checks` | lint, types, generated files, contracts | none; a minute at most |
| `logic` | tests of pure code | none |
| `database` | tests that read or write a database | a database of their own |
| `stack` | tests against the whole running system | services, a browser, containers |

- Most tests of most projects need no environment. As long as they share a suite
  with those that do, they wait for it, and run as slowly.
- Let the tests' own markers, folders or fixtures decide the layer, not a list that
  somebody keeps by hand: a test in no layer never runs. Have `checks` fail when a
  test belongs to none or to two.
- Give a layer that some machines cannot run its own `preflight`.

### Suites that run in shards

A slow suite can run in parts at the same time. It names what it runs, and how many
parts it stands:

```yaml
schema: mulix.quality.v1
suites:
  - id: logic
    command: [python3, scripts/quality.py, logic]
    list: [python3, scripts/quality.py, list, logic]
    shards: 4
    cwd: .
    format: json
    timeout_seconds: 1800
```

- `list` prints one item per line on stdout, each once: a test, a file or a class,
  as fine as you like. Many small items divide best; files are usually fine enough.
  Leave out what holds no test, such as a Go package without test files: an item
  without a result fails the suite.
- `command` runs what the file named by `MULIX_TESTS_FILE` lists, one name per line,
  and everything when the variable is not set. Be ready for **both kinds of name**:
  items of the list, and single tests as the suite reports them, when mulix looks
  for a failure or runs only a change's own tests. Pass on a file or read it in the
  runner; ten thousand names do not fit on a command line. A command that knows
  nothing of the variable, such as a plain `go test`, needs a small script around it.
- Every item needs a result, or the suite does not pass: one whose name is the item,
  or goes on from it with `::`, `#`, `/` or `.`, as `tests/test_save.py::test_empty`
  does from `tests/test_save.py`. A result of no item, and one that two shards
  report, fails the suite too. Report skipped tests as `skip`.
- mulix divides the items so that the shards take about the same time, by what each
  took before, and never uses more shards than cores are idle on this machine.
- `mulix verify`, the full backstop and the merge queue divide the suite alike. A
  suite with `impact` and a Karate suite have no list.

**Keep the shards apart.** Several parts of one suite, and runs of other changes,
are at work at the same time. Every run of a suite gets a new `MULIX_RUN_ID`, and
each of its shards a number, `MULIX_SHARD` (1, 2, …; not set without shards). Name
by the two whatever only one may use: the database, port, bucket, container, browser
profile, build and temporary directory. Remove your own at the end. An interrupted
run leaves its own behind: remove at the start only what is older than the suite's
timeout, since anything younger may belong to a run that is at work.

```python
run = os.environ.get("MULIX_RUN_ID", uuid.uuid4().hex) + "_" + os.environ.get("MULIX_SHARD", "0")
database = "test_" + run            # not "test"
port = 0                            # let the system choose a free one, and read it back
scratch = tempfile.mkdtemp(prefix="app-" + run + "-")
```

**Give the tests a throwaway database in memory.** Tests that write to a database
spend most of their time waiting for the disk. The data is gone after the run
anyway, so start a database server for each shard that keeps it in memory and does
not wait for anything to be saved:

```sh
docker run -d --rm --name "pg_${MULIX_RUN_ID}_${MULIX_SHARD:-0}" \
  -e POSTGRES_PASSWORD=test -p 127.0.0.1::5432 \
  --tmpfs /var/lib/postgresql/data postgres:17 \
  -c fsync=off -c synchronous_commit=off -c full_page_writes=off
```

From PostgreSQL 18 on, mount `/var/lib/postgresql` instead. Ask Docker for the port it
chose (`docker port`), wait until the server answers there (`pg_isready`), and stop the
container at the end, also when a test fails. Apply the migrations once to a template
database, then copy it for each test class (`CREATE DATABASE x TEMPLATE base`). Use the same server version and
extensions as in production, not another product that only resembles it. Never use
these settings where data matters.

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
- The shards of all suites in a group share one limit, the idle cores, so a group
  of divided suites does not take the machine twice.
- Group suites only when the machine has the memory for all of them at once,
  next to another project's final run, and when they share no port, database,
  build directory or file. Leave a suite that reads another's output, such as a
  coverage gate, out of its group and after it.
- Compare the run's total time before and after: suites that compete are slower
  together, and time out. Those that fail run again one by one after the group.
- `mulix verify` and the merge queue run suites together; `mulix regression run` and
  `mulix baseline run` do not.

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
- With a merge queue, nobody owes a suite: one whose preflight fails is left to the
  queue. The rest of this list is for a project without one.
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

### A merge queue

With `queue: true` a change proves only itself, and the merge queue proves the
target branch: it merges the changes that are ready into the newest target branch,
runs **every test of every suite** on the result once, and pushes exactly what it
tested. The branch is never untested, and ten changes cost one full run.

```yaml
schema: mulix.quality.v1
base: origin/main
queue: true
prepare:
  command: [python3, scripts/quality.py, prepare]
  timeout_seconds: 1800                # 1..7200, default 1800
sensitive: ['migrations/**', 'deploy/**', src/contract.py]
suites:
  - {id: checks, command: [python3, scripts/quality.py, checks], cwd: ., format: json, timeout_seconds: 600, every_change: true}
  - {id: logic, command: [python3, scripts/quality.py, logic], list: [python3, scripts/quality.py, list, logic], shards: 4, cwd: ., format: json, timeout_seconds: 1800}
  - {id: database, command: [python3, scripts/quality.py, database], list: [python3, scripts/quality.py, list, database], shards: 4, cwd: ., format: json, timeout_seconds: 1800}
parallel: [[logic, database]]
```

- **`every_change: true`** marks a suite that `mulix verify` runs whole for each
  change: the quick checks. Of every other suite it runs only the tests that the
  acceptance mapping names, handed over in `MULIX_TESTS_FILE`, so such a suite has
  to read that variable, with a list or without. What it leaves out is recorded as
  left to the merge queue, also when a suite's own preflight fails.
- **`prepare`** makes the queue's own checkout ready: install dependencies, generate
  code. mulix creates that checkout, holding nothing but the commit, and runs the
  command after every move to another one, so make it quick when nothing changed. It
  must leave tracked files alone and put what it makes into ignored places.
- **`sensitive`** lists what a human approves one by one, even where the
  constitution has a standing merge approval: migrations, permissions, money,
  deployment, public contracts. The patterns are those of `impact.paths`, and the
  target branch's list counts. The policy, the constitution and every file of the
  project that a command here names are always sensitive. mulix sees only what the
  command itself names: for `[make, test]` or `[npm, test]`, list `Makefile` or
  `package.json` here, and the scripts that these call.
- **Not with a queue:** `impact` and `regression`, since nothing guesses which tests
  a change affects and the queue's run is the full backstop; Karate suites; a target
  that is not a branch on GitHub, or one that nobody may push to directly.
- **Changes go on running `mulix verify` while the queue tests**, on this machine too.
  A suite with one fixed port or database gets in its own way then, also without
  shards, and the queue may send back a change that broke nothing: name whatever only
  one may use by `MULIX_RUN_ID`.
- The queue takes an item that a list named in the last full run and that is gone now
  for a lost test, unless the file it is in changed. It may move, under the
  same name, to a suite that is new or had a list without it, or its suite may drop
  the list and still run it.
- Changes under way when `queue: true` lands need not start over: they merge the
  target branch in and go on by the new policy.

`mulix queue add` puts a change in, `mulix queue run` tests and merges, and `mulix
status` shows who waits. Who approves a merge is in the constitution.

### Places

The queue runs on this machine. When that is too slow or lacks something, name
where else it may run, and how to get there:

```yaml
places:
  server:
    command: [scripts/on_server.sh]
    preflight:
      command: [scripts/on_server.sh, ready]
    shards: 6
```

- `mulix queue run --place server` starts every command of the suites, their lists
  and `prepare` behind that `command`: `scripts/on_server.sh python3
  scripts/quality.py logic`. Only its first word is looked up from the project's
  root; the command runs in the suite's `cwd`. The final run of a change always
  stays on this machine.
- **The command brings along what is needed**: the code of `MULIX_COMMIT`, the
  content of the file in `MULIX_TESTS_FILE`, whose path is this machine's, and the
  `MULIX_*` variables. It passes the output and the exit code back. The commit is new
  and on no remote yet, so the place cannot fetch it from GitHub: send it from here,
  for example with `git push` to a repository on the server.
- **Each command proves what it tested**: it prints a line `{"commit":"<sha>"}` with
  the commit that is really checked out there. Read it from Git there, don't repeat
  `MULIX_COMMIT`. Without the line, or with another commit, the run counts for
  nothing.
- The place's `preflight` runs here and says whether the place can be used; those of
  the project and of the suites run there, behind the command, like the suites. When
  one fails, no suite runs. mulix never goes to another place by itself.
- `shards` is how many commands may run there at the same time.
- When to use a place, how much of it, and what to do when it is not reachable are
  rules for people and agents: write them in the constitution. Addresses, keys and
  passwords belong in neither file.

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

This part is for a project without a merge queue, whose run is the full backstop.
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
killed, unless it had reported a failed test. In
the merge queue it gets a second run in either case. stderr is a log, cut off at the
same size without affecting the result. Keep generated build/test output in
ignored directories or context scratch so it does not change source during the
run. Git projects fingerprint tracked plus nonignored untracked files; non-Git
projects scan regular files. Ignored application inputs and external
services/dependencies are not fully bound: promote important inputs to tracked
files and qualify externally in CI.
