---
name: mulix-build
description: Use when the active change is in the build phase, before writing any production code or test for it.
---

# Build phase

Run `mulix handoff`. It names the spec, its **tickets** (a ticket is one mulix **task**; a single-task change's ticket is the spec), each finished one with its commit, the ones that can start now, and a blocked review's findings. The [shared rules](../mulix-using/references/shared-rules.md) apply throughout.

The goal is the entire spec implemented on a single **integration branch**, the change's own, with every ticket recorded as finished by its commit. The delivery confirmation covers this change's commits and worktrees, so ask for neither. If a ticket would exceed the approved scope or acceptance, or the plan needs a substantive change, stop for a new decision instead of editing approved inputs.

- **One ticket:** build it yourself, in this session, with [the loop](#the-loop-per-ticket).
- **Several tickets:** one fresh subagent and one worktree per ticket, as follows.
- **A blocked review:** fix every finding that `mulix handoff` lists as one batch: [review fix](references/review-fix.md).

## Several tickets

The tickets are not a list of steps. They are a **task graph** with blocking relationships between them. This means there is always a **frontier** of tickets which are ready to be grabbed: the `ready:` line of `mulix handoff`.

Delegate all hands-on work, including debugging, to subagents, each started with a fresh context window.

Communication to and from subagents should be sparse. Communicate primarily through **context pointers**: to the spec, tickets, research notes, and previous commits. Don't duplicate information already available via pointers.

**Implementer subagents** should be run in the background where possible for maximum concurrency, at most three at the same time.

1. Read the spec and tickets to understand the task graph.

2. (optional) Use an **exploration subagent** to conduct any exploration required by the tickets - relevant codebase files or external documentation. Ensure the exploration subagent can save files - it should save its markdown notes under `verification/` in `mulix context show --field scratch-dir`, accessible by all future subagents. This lets **implementer subagents** focus on implementation rather than exploration.

3. Pick from the frontier the tickets whose files, fixtures, ports, services and data are disjoint from each other and from those still running; the rest wait for a later round. Never dispatch a ticket that `mulix handoff` marks `inspect`: the branch lost its commit, so find the commit that holds its work and record that one.

4. A worktree holds only what is committed: first commit what the earlier phases changed outside `.mulix/.runtime/`, such as the glossary, ADRs and quality policy. Then use a fresh **implementer subagent** for each ticket, each in its own worktree, in a fresh temporary directory (`mktemp -d`) outside the project and the scratch directory, on its own branch, named for the change and the ticket. Brief it with [the loop](#the-loop-per-ticket) and with absolute paths to its ticket and the spec in the change's own checkout: no worktree has them. Each implementer subagent:
   - confirms its worktree is based on the integration branch before starting, and resets onto it if not;
   - builds the ticket in that worktree only. It runs no `mulix` command, writes nothing under `.mulix/` and dispatches no subagents: the change's state is in its own checkout alone. A Karate ticket's scenarios are the exception: they go to `tests/features/task-N/` of the change in its own checkout, and you brief the output directory;
   - merges the integration branch tip into its own branch before reporting done, with its commit IDs and rulings, or what blocks it

5. Once an **implementer subagent** completes, merge its branch to the integration branch in the change's own checkout, one ticket at a time. Run the ticket's tests and those of the code it touches with the project's own test commands, then record it with `mulix task done N`: N is the ticket's stable ID, not its position, and every `mulix` command runs in the change's own checkout, where the hook's context is. A conflict or a failing test, other than one the card of a wide refactor's batch announces, stops that ticket: undo its merge (`git merge --abort`, or `git reset --keep` to the tip before it) and send the finding back to the implementer. Then [review the ticket](references/task-review.md) in the background; do not wait for it.

6. If this changes the **frontier** of available tickets, kick off more **implementer subagents** to work on the new tickets. This allows for maximum concurrency.

7. Once the findings of every task review are settled, clean up all **implementer subagent** worktrees and their branches.

## The loop, per ticket

Implement the work described in the ticket and its spec.

Call the Skill tool with "tdd" at pre-agreed seams: those that the spec's Testing Decisions or the ticket name. One slice, one behavior, at a time:

- Write the slice's test and run it with the project's own test command; a Karate scenario runs from the reviewed JAR, as `.mulix/templates/quality-template.md` shows. Watch it fail for the missing behavior: an infrastructure failure is not RED. Implement only that behavior, watch the test pass, then start the next one.
- Wrote code before its test? Delete it and start the slice from the test; never break code to get a RED. Reusing prototype source follows [promotion](references/promotion.md).

Run typechecking regularly and single test files regularly. The full suites run once, in verify.

Once done, commit your work to the current branch. The message carries one `Ruling: <decision>; if wrong: <cost>` line per decision you made on the human's behalf, and one `Provisional:` line per [provisional ruling](../mulix-using/references/shared-rules.md#what-waits-for-the-human).

In this session, record the ticket too: `mulix task done N` takes HEAD as the commit that finished it, `--commit REV` another one, such as the commit that delivered the behavior before this change was registered. Then [check your own work](references/task-review.md#one-ticket).

## Leave

1. **Update the documents.** Search the README, `docs/`, ADRs, glossary and help text for every command, field, default and term this change altered. Fix each document it made wrong or incomplete and commit it; with none to fix, say why in your report.
2. **Merge the target branch**, before the first review only: fetch the quality policy's `base`, or else the default branch, merge it into the change's branch, resolve what conflicts and run the tests of the code that came together. The review then covers the result. Later, merge it only when the PR conflicts.
3. Report every ruling in the change's commits to the human, then run `mulix state transition build-complete`. The whole change gets one two-axis review in verify.
