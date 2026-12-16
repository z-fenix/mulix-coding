# Runs

`mulix verify --named` hands each suite the change's tests in `MULIX_TESTS`:
every test a closing task receipt registered and every mapped one. It writes
its acceptance results into the report's `## Quality runs` section and never
counts as final verification.

**A plan that declares its tests** (a legacy `tasks.md` with a `mulix-tests`
fence) has no named run: run `mulix verify` before the review instead, and
don't run it again after approval.

**`preflight failed`** is not a test result: the environment the project's
preflight checks (databases, ports, buckets) is not up, and nothing was
recorded. Fix the environment and run again; never `verify-fail` for it.

**The final run** waits while another final run on this machine holds the
verification lock and prints who holds it. Let it wait; don't start a second
run or kill the holder.

**A retry on unchanged inputs** reruns only the suites the previous final run
did not pass. The report names each reused suite and each unstable one (failed
before, passes now on the same inputs); carry unstable suites into the PR's
Evidence. Add `--fresh` only when a reused result itself is in doubt.
