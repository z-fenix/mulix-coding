# Merge through the queue

With `queue: true` in the target branch's `.mulix/quality.yaml`, nobody merges a
PR by hand. The merge queue merges the changes that wait into the newest target
branch, runs every test of every suite there once, pushes exactly what it tested,
archives the changes and closes their Issues. `mulix queue add` replaces
everything under "Merge and close in one go" but its last step, the cleanup.

## Join

1. `mulix integration prepare` says who approves the merge.
   - **The standing approval covers it:** put the line it prints for the PR,
     `按宪法授权合入`, into the body and go on without asking.
   - **It lists reasons** (a sensitive path, the policy, the constitution or a
     file that the policy's commands run, a waived failure, a provisional
     ruling), or the constitution has no standing approval: give the human the
     PR with those reasons and wait for their word.
2. `mulix queue add`, with `--approved "<the human's words>"` when they gave them.
   Those words hold for this commit and these reasons: a new commit, or one more
   reason, needs the human again.
3. `mulix queue run` in the background, unless a run goes on or another session
   leads: a run takes along what joined before its next batch. `--place NAME` only
   where the constitution says so.

`mulix queue remove` takes the change out again, also while its batch is tested.

## After it left

`mulix status` says why a change left, and names the output of a failed batch.
One that contains its commits left with it.

- **A test fails from this change on, or it conflicts:** `mulix state transition
  archive-feedback --reason "<why it left>"`. In build, merge the target branch,
  repair the change test-first and commit; review that increment, run `mulix
  verify`, push, `mulix integration prepare`, `mulix integration link` and
  `mulix queue add` again.
- **Its list lost a test item:** bring it back the same way. Only a human may let
  it go: `mulix queue waive --missing SUITE:ITEM --reason "<their reason>"`.
- **Its PR, approval or record no longer holds:** put that right and add it again.

## When the queue stops

- **The target branch fails by itself:** no change is to blame. A change that
  repairs it joins the queue, or a human waives the test: `mulix queue waive
  --test SUITE:TEST --issue N --reason "<their reason>"`, with the open Issue that
  tracks it. It holds until a batch passes the test, its suite is defined anew or
  the Issue closes.
- **A suite did not finish, or an environment or place is missing:** nothing left
  the queue. Put it right and run the queue again; never pick another place
  yourself.

A PR that somebody merged by hand all the same is archived by the next `mulix
queue run`, once it has run the change's tests on the target branch.
