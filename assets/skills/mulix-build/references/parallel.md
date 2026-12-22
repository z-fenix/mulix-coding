# Parallel execution over the ready frontier

Use this when state records `execution_method: parallel`. Only the human
chooses it; record that choice with `mulix state set execution_method
parallel`. It is the human's permission for the worktrees below and needs
`commit_authorized: true`, because each task arrives as commits. Each
implementer is a fresh subagent, briefed with pointers as build's loop is.

## Read the frontier

Run `mulix handoff`. Its `ready:` line lists every task whose blockers are
finished. Dispatch only ready tasks whose files, fixtures, ports,
services and data are disjoint from each other and from tasks still running;
keep the rest for a later round. A task reported as `inspect` is never
dispatched.

## Dispatch each ready task

1. Note the change branch tip as the task's base. Create a worktree on a new
   branch from it, named for the change and the task, in a fresh directory
   under `mulix context show --field scratch-dir`.
2. Brief a fresh implementer with pointers, not copies: the task file, the
   spec, the worktree path. It builds the task with `tdd` in that worktree
   only, watching each test fail before it implements. It never runs `mulix`,
   never writes under `.mulix/`, and never dispatches subagents: the
   worktree's copy of the change state is not the one that counts.
3. It commits its work and reports DONE with those commit IDs and its
   rulings, or what blocks it.

Run implementers in the background, so the next ready tasks start as soon as
the frontier moves.

## Integrate one task at a time

The change's state lives in the main checkout, so integration is serial there,
on the change branch:

1. Cherry-pick the task's commits and run its tests and those of the code it
   touches with the project's own test commands.
2. Record it with `mulix task done N`. The whole change is reviewed once, in
   verify.

A conflicting cherry-pick or a failing test stops that task: undo its
cherry-picks with `git reset --keep` to the tip before step 1 (never
`--hard`), and send the finding back to the implementer to rebase on the
current tip. Never resolve it by editing approved inputs.

After a task is recorded, remove its worktree and branch and run
`mulix handoff` again: the frontier may have moved.
