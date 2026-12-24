# Task review

A problem is cheapest to fix while its implementer still knows the code, so a
ticket is reviewed as it lands, on the Spec axis. It is no gate: mulix records
nothing, no round counts, and verify still reviews the whole change on both
axes.

## Several tickets

1. Once a ticket is merged and recorded, dispatch one fresh Spec reviewer in the
   background and go on with the next tickets. It does not count towards the
   three implementers.
2. Brief it with pointers: `git diff <integration tip before the merge> <tip
   after it>`, the paths of the ticket and the spec, the
   [grounds](../../mulix-verify/references/review-verdict.md#grounds) a finding
   needs, and this: "Review directly; a reviewer starts no further agents.
   Report, for this ticket's acceptance criteria: (a) what is missing or wrong;
   (b) behavior nobody asked for; (c) every test the ticket adds that does not
   assert its criterion, or that would still pass without the behavior; (d) a
   `Ruling:` or `Provisional:` line that does not hold. Quote the criterion. The
   part of a criterion that another ticket delivers is not missing."
3. Open what each finding cites. Send the ones that hold, as one batch, back to
   the implementer that built it, in its worktree; use a fresh one when it cannot
   go on. It fixes them test-first, and its branch is merged like any ticket's.
   The ticket keeps its recorded commit, and the fix gets no review of its own.
4. Settle every finding before `build-complete`: fixed, or dropped with the
   reason in your report. One that needs the spec changed is an amendment.
5. On a GitHub or GitLab tracker, close the ticket's Issue once its findings are
   settled: `mulix tracker close --task N`. The spec's Issue stays open until the
   change is archived. What verify later finds in a closed ticket is fixed under
   the spec, without reopening it.

After an interruption, review each finished ticket again whose Issue is still
open; on a local tracker, each whose settled review you cannot find.

Without subagents, check each ticket yourself as below.

## One ticket

Nobody else looks before verify. Before `build-complete`, ask those questions of
your own diff: open each criterion's tests and say which change to the code would
make them fail, and run the behavior on the existing samples and the spec's
examples. Fix what you find test-first.
