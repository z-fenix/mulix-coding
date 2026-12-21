# The full backstop

A project whose suites pick tests by impact declares `regression` in
`quality.yaml`: a GitHub workflow, a local command or both that run every test.
Archive then needs every test passing on the change's merge result or a later
commit of the target branch; either source is enough. Several changes may share
one run. A project without `regression` archives as before.

**Wait, don't push.** `mulix state transition archived` says what it saw: no
run yet, a run still running, cancelled, failed, or one that did not start
because no job ran a step. Report that and wait, or offer to re-run it; only
runs on the target branch count, never a pull request's.

**Run it here** when the policy declares a command and the human agrees: it
takes as long as the suites do.

1. Prepare a worktree of the target branch at the merge result or later, with
   its dependencies installed and nothing uncommitted, for example
   `git fetch origin && git worktree add --detach DIR origin/main`. mulix never
   fetches, and neither creates nor removes it.
2. `mulix regression run --checkout DIR`. It holds the final run's machine lock
   and keeps the result on this machine for every change that commit contains.
3. `mulix state transition archived`, which copies the result it uses into
   state. Remove your worktree.

**A failure the change caused** is fixed in a new change. Archive this one once
that fix merged and the full backstop passes.

**A failure the target branch had before the merge** may be waived as in
verify: only by a human, only for a test that is not mapped to a criterion, not
registered by a task and no Karate scenario.

1. Prepare a worktree at the commit `regression run` names: the target branch
   just before the merge.
2. `mulix baseline run --checkout DIR [--repeat N]` runs the local full
   backstop's failures there. A rebase merge needs the commit before the
   change's first one; mulix refuses a commit that holds the change.
3. Ask the human, one test at a time, as in
   [verify's waivers](../../mulix-verify/references/waivers.md), then record
   `mulix baseline waive --test regression:IDENTITY --issue N --reason "..."`.
4. `mulix state transition archived` checks that each waiver's Issue is open,
   and lists every waived test in state. Report them; never call it all
   passing.

A failing workflow run cannot be waived: its results are not read. Fix the
workflow or run the command here.
