# Waiving a failure the base has too

A final run may fail on a test this change did not break: it fails, or comes
and goes, on the target branch as well. A human may waive that one failure.
**Only a human waives, also in an autonomous change.** Take the baseline record
first, then ask.

1. **Rule out the change.** Read the failure. Fix what the change caused:
   `verify-fail`, then build. No waiver covers a suite that broke: one with an
   `Error`, one that was killed, a Go package that panicked, or a red exit with
   no failing test.
2. **Prepare a checkout of the base commit.** Use a worktree of this repository
   at the commit where the change left the policy's `base`, with its
   dependencies installed and nothing uncommitted, for example
   `git worktree add --detach DIR "$(git merge-base HEAD origin/main)"`. mulix
   checks it, and neither creates nor removes it; remove your own worktree when
   the waiver is settled.
3. **Take the baseline record:** `mulix baseline run --checkout DIR`. It runs
   only the final run's failing tests there and counts how often each failed.
   For a failure that comes and goes add `--repeat N` (at most 20); runs on the
   same commit add up. `no usable result` means that the checkout is not ready
   or that the suite lacks the test there: read the output files it names.
4. **Stay red where the record does not help.** A test that never failed on the
   base, is absent there, is mapped to an AC or was registered by a task cannot
   be waived, and neither can a Karate scenario: `verify-fail`.
5. **Ask the human, one test at a time.** Show the failure in this change, the
   one on the base from those output files, its counts, and whether both look
   like the same cause: mulix compares only the test's name. Ask for the reason
   and the open Issue that tracks the failure; creating one needs their yes.
6. **Record the answer:** `mulix baseline waive --test SUITE:IDENTITY --issue N
   --reason "<the human's reason>"`, then run `mulix verify` again. On unchanged
   inputs it reuses the suites it can. Once the change merged newer commits from
   the target branch, a new waiver needs a record from the new base commit.

A local Markdown tracker has no Issue to check: `--issue` names a project file
that describes the failure. Adding it changes the delivery, so review that
change too.

**The run then passes with waivers.** Never report it as all tests passing: name
each waived test, its base commit and counts, its Issue and the reason, as the
report and `mulix state show` list them.

**`verify-pass` checks that each Issue is open.** For a failure the run passed
on, a missing or closed one stops it: reopen the Issue, or record the waiver
again with the right `--issue` and run `mulix verify`. If the tracker was out of
reach, just retry. An Issue may close after that.

**A waiver ends** when its suite's definition changes or the change is amended;
merging the target branch keeps it. A waived test that passes is listed as
unused.

**A gate that counts failures**, such as differential coverage, can leave out
the tests in `MULIX_WAIVED_TESTS`; see `.mulix/templates/quality-template.md`.

**In archive**, only the waivers `verify-pass` confirmed still count. Any other
failure of the final run goes back through `verify-fail`. Archive waives only
the local full backstop's failures, against the target branch before the merge:
see the archive skill's
[full backstop](../../mulix-archive/references/regression.md).
