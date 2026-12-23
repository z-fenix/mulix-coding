# The full backstop

Archive needs every test passing on the change's merge result or a later commit
of the target branch. Several changes may share one run. Any of these counts:

- **The final run**, when it ran every suite whole on exactly what merged.
  Nothing is left to run.
- **The workflow** that the policy's `regression` names, on GitHub.
- **A run on this machine:** the command `regression` declares, or every suite of
  the policy in a project that declares no `regression`.

**Run it here** right after the merge, in the background and without asking,
unless the policy names only a workflow.

1. Prepare a worktree of the target branch, on no branch, with its dependencies
   installed and nothing uncommitted: `git fetch origin && git worktree add
   --detach DIR origin/main`.
2. `mulix regression run --checkout DIR`. It waits for the project's other
   verifications on this machine, fetches the target branch, and takes a result
   that covers the merge if one passed meanwhile. Otherwise it moves DIR to the
   newest commit and runs there. If that commit needs other dependencies, install them and run
   it again.
3. `mulix state transition archived`, which copies the result it uses into
   state. Remove your worktree.

Without `regression`, a repeated run on the same commit runs only the suites that
have not passed there, and pays for the owed suites that passed. A missing
environment keeps the result open: prepare it and repeat.

**With a workflow, wait, don't push.** `mulix state transition archived` says
what it saw: no run yet, a run still running, cancelled, failed, or one that did
not start because no job ran a step. Report that and wait, or offer to re-run
it; only runs on the target branch count, never a pull request's.

**A failure the change caused** is fixed in a new change. Archive this one once
that fix merged and the full backstop passes.

**A failure the target branch had before the merge** may be waived as in
verify: only by a human, only for a test that is not mapped to a criterion and no
Karate scenario.

1. Prepare a worktree at the commit `regression run` names: the target branch
   just before the merge.
2. `mulix baseline run --checkout DIR [--repeat N]` runs the local full
   backstop's failures there. A rebase merge needs the commit before the
   change's first one; mulix refuses a commit that holds the change.
3. Ask the human, one test at a time, as in
   [verify's waivers](../../mulix-verify/references/waivers.md), then record
   `mulix baseline waive --test SUITE:IDENTITY --issue N --reason "..."`. SUITE
   is `regression` for the declared command.
4. `mulix state transition archived` checks that each waiver's Issue is open,
   and lists every waived test in state. Report them; never call it all
   passing.

A failing workflow run cannot be waived: its results are not read. Fix the
workflow or run the command here.
