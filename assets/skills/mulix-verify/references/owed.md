# Owing a suite whose environment is missing

`preflight failed: suite …` means that this machine lacks what that suite
needs. No suite ran and nothing was recorded. A human may let the change merge
first and **owe** the suite: it then has to pass on the target branch before
archive. **Only a human accepts that; the delivery confirmation does not.**

1. **Bring the environment up** if you can do so here, then run `mulix verify`
   again. A suite that can run is never owed.
2. **Ask the human, one suite at a time.** Show what the preflight printed, what
   the suite tests, and that this stays untested until after the merge. The
   choices: provide the environment, run verify on a machine that has it, or owe
   the suite. Ask for the reason.
3. **Record the answer:** `mulix owed accept --suite ID --reason "<the human's
   reason>"`, then run `mulix verify`.

`owed accept` refuses what is not a missing environment:
- The preflight passes now: run `mulix verify`.
- The suite ran and failed on this very content: fix that, or see
  [waivers](waivers.md). A stopped environment does not undo a failure.
- An AC has tests in owed suites only: every AC needs a test that passes before
  the merge. Mapping another test needs the review again.
- The suite declares no preflight: declaring one is a policy change, so a
  delivery: `verify-fail`, then build.

**The run then passes without the suite.** Never report it as every suite
passing: name each suite that did not run and its reason, as the report,
`mulix state show` and `mulix integration prepare` list them.

**The decision ends** when the suite runs, when its definition or its preflight
changes, or when the change is amended. Every `mulix verify` tries the preflight
first and runs the suite if its environment is back.

## Pay it after the merge

Archive waits until each owed suite passed on the merge result or a later commit
of the target branch, and has no way around that. `mulix status` and each new
session list what is still owed. Keep this checkout until then: the debt lives
in its state.

1. Prepare a worktree of the target branch, on no branch, with its dependencies
   installed and nothing uncommitted: `git fetch origin && git worktree add
   --detach DIR origin/main`.
2. On a machine with the environment, run `mulix owed run --checkout DIR`. It
   moves DIR to the newest commit and runs only the suites still owed. One whose preflight fails stays owed, with
   nothing recorded. The result stays on this machine and also pays for other
   changes that commit contains. A suite with `impact`, and any suite of a
   policy without `regression`, can be paid by the
   [full backstop](../../mulix-archive/references/regression.md) instead.
3. `mulix state transition archived`. Remove your worktree. The report stays as
   it merged, so this needs no second PR.

**A failure after the merge** has no waiver. Fix it in a new change; archive this
one once that fix merged and `mulix owed run` passes there.
