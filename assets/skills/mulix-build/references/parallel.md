# Parallel execution over the ready frontier

Use this when state records `execution_method: parallel`. Only the human
chooses it; record that choice with `mulix state set execution_method
parallel`. It is the human's permission for the worktrees below and needs
`commit_authorized: true`, because each task arrives as commits. Follow
`subagent-driven-development` for briefs, report statuses and task reviews,
except as this page says: its rule against parallel implementers gives way to
the frontier below.

## Read the frontier

Run `mulix handoff`. Its `ready:` line lists every task whose blockers have
verified completion. Dispatch only ready tasks whose files, fixtures, ports,
services and data are disjoint from each other and from tasks still running;
keep the rest for a later round. A task reported as `inspect` or `record` is
never dispatched.

## Dispatch each ready task

1. Note the change branch tip as the task's base. Create a worktree on a new
   branch from it, named for the change and the task, in a fresh directory
   under `mulix context show --field scratch-dir`.
2. Brief a fresh implementer with pointers, not copies: the task file, the
   spec, the worktree path. It builds the task with `tdd` in that worktree
   only, running the project's own test commands. It never runs `mulix`,
   never writes under `.mulix/`, and never dispatches subagents: the
   worktree's copy of the change state is not the one that counts.
3. It delivers one commit holding only the task's mapped tests, then the
   implementation commits, and reports DONE with those commit IDs or another
   status.

Run implementers in the background, so the next ready tasks start as soon as
the frontier moves.

## Integrate one task at a time

State, ledger and receipts live in the main checkout, so integration is
serial there, on the change branch:

1. Cherry-pick the test commit and run
   `mulix test run --task N --stage red` with the task's `--test` arguments;
   confirm the failure.
2. Cherry-pick the implementation commits and run the same command with
   `--stage green`.
3. Review the task as `subagent-driven-development` does, with the change
   tip before step 1 as BASE, and handle its findings.
4. Close the task in the ledger with its receipt and commit it, as any
   executor does.

A conflicting cherry-pick, a RED that does not fail as mapped, or a failing
GREEN stops that task: undo its cherry-picks with `git reset --keep` to the
tip before step 1, which keeps the receipts already recorded (never
`--hard`), and send the finding back to the implementer to rebase on the
current tip. Never resolve it by editing approved inputs.

After a task closes, remove its worktree and branch and run `mulix handoff`
again: closing it may have moved the frontier.
