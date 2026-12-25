# Runs

**`named tests that did not run`** lists each test a suite does not have
(`absent`) or skipped, with its AC and the closest names the suite did run. For
a wrong name, correct the mapping and run `mulix verify` again: the review stays
approved and the suites that passed are reused. Mapping a different test needs
the review again. A test that is really missing or skipped is a `verify-fail`.

**`preflight failed`** is not a test result: the environment the project's
preflight checks (databases, ports, buckets) is not up, and nothing was
recorded. Fix the environment and run again; never `verify-fail` for it. When it
names a suite, that suite's own preflight failed, and a human may let the change
[owe the suite](owed.md). A final run then lists it as `owed, not run`: untested,
never passed.

**The final run** waits while another final run of this project, in any worktree
on this machine, holds the verification lock and prints who holds it. Let it
wait; don't start a second run or kill the holder. Other projects' runs don't
wait for each other, but they share the machine's memory.

**`did not finish`** on a suite is not a test failure: it timed out, was killed
or printed more results than mulix keeps, before it reported any failed test. A
run with nothing worse sends nothing back: the review stays approved, and
`mulix verify` runs only the suites that did not pass. First find out why: free
the machine, or have a human raise the suite's `timeout_seconds`. When the
change itself made it slow or hang, go back to build with what shows it:
`mulix state transition verify-fail --reason "<evidence>"`.

**A suite that fails runs once more by itself**, in the same final run and
before the next suite starts. It passes when every test that failed passes then.
Otherwise its first result stands, and `Rerun:` in the report says why: how the
second attempt went, or `none` and what ruled it out. Take `none` as a failure
of this change until you have evidence of another cause.

**`Unstable`** marks a suite that failed and then passed on the same content, in
one run or over a retry. It passed, so go on. The mark stays while the content
does and goes to whoever merges, in the lines `mulix integration prepare` prints
for the PR.

**A failed final run** gets its cause recorded before you run anything again:
one line under `## Final run failures` in `report_path`, a section of your own
outside `## Quality runs`, which later runs rewrite.
``- `<run ID>`: change: <evidence>`` names one of:
- `change`: this change broke it.
- `existing`: it fails, or comes and goes, without this change too.
- `environment`: the machine, a service or the test setup, not the code.
- `unknown`: say what you checked.

When suites failed for different causes, name each suite's. mulix keeps the
line and checks nothing. Never add one after a green run: that edit makes it
stale.

**A suite's scope** is how much of itself it ran in the final run. One that
declares `impact` in the quality policy reports it: `whole`, `selected`, or not
applicable with a reason. **Not applicable means untested, never passed**; say
so wherever you report the run.
- `not applicable, but the change touches its impact paths`: the suite selected
  nothing although the listed files are its own. Fix the suite's selection, or
  an impact path that is too wide; don't reword the reason.
- `reported no scope`: the suite's command lacks the scope line that
  `.mulix/templates/quality-template.md` describes.
- `named tests that did not run` from a suite that has them: it ignored
  `MULIX_INCLUDE_TESTS`, which names the change's tests it must run.

These fixes are deliveries: `verify-fail`, then build.

**`failures waived`** on a suite, and the `Waived failures` list, mean tests
failed and a human let them: the run passed with waivers, not every test did.
[Waiving a failure](waivers.md) says when that is possible.

**`quality policy base … is not a commit`** is not a test result either: fetch
the target branch and run again; nothing was recorded.

**A retry on unchanged inputs** reruns only the suites the previous final run
did not pass. The report names each reused suite. A selected suite also reruns
when the mapping names a test its earlier result lacks. Add `--fresh` only when a
reused result itself is in doubt.

## With a merge queue

With `queue: true` in the quality policy, a final run proves only this change. It
never counts as the full backstop: the queue runs every test before the merge.

- A suite marked `every_change` runs whole.
- **`named tests only`**: any other suite runs the tests that the mapping names,
  each of which must pass, and nothing else.
- **`left to the merge queue`**: the mapping names none of the suite's tests, or
  its environment is missing here. Nobody has to owe it; whatever does run must
  pass. The report lists a criterion of which no test ran as `Not tested yet`: the
  queue tests it before the merge, so go on. Only a suite that already ran and
  failed on this very content is not left to it: that failure is known.

Never run a whole suite by hand to make up for it. A change that comes back from
the queue is repaired as [the queue's page](../../mulix-archive/references/queue.md)
says.

**A suite in shards** fails when an item of its list has no result, or a result
belongs to no item. The report names the items: correct the list or the suite,
not the mapping.
