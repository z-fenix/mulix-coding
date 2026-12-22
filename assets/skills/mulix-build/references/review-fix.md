# Review fix

`mulix handoff` lists the blocked review: its blocking findings, each led by
its axis, and the revision it reviewed. Fix every listed finding as one batch;
verify then re-reviews only the changes since that revision, on the Spec axis,
and states what became of each finding. From the second
round on it also gives the human's decision: follow its reason, since a review
that blocks after this round stops for the human again.

The report's `mulix-review` fence also lists `deferred` findings. Fix every
`deferred` breach of a documented standard, the ones that cite a file and rule,
in the same batch. Leave the judgement calls and the waived findings. With no
blocking finding, there is no batch: this change doesn't touch them.

## One implementer

Give the whole batch to one fresh implementer, which works serially on the
change branch. With subagents, dispatch one with the handoff's findings.
Without them, `/clear`, run `mulix handoff` and work from its list, not from
the review conversation.

## Each finding

Route each finding to the Task ID whose task file owns the behavior or code it
cites.

- **spec:** write or correct the test that asserts the AC, watch it fail for
  the finding's reason, then fix the source and watch it pass. A corrected test
  that passes before any source change shows the finding does not hold: report
  that to the human instead of forcing a failure.
- **standards:** fix the source and keep the task's tests passing.

A fix that needs a new AC, a new seam or a task no file owns is an amendment:
stop and raise it with the human.

## Done

Commit the batch on the change branch, naming the task each fix belongs to. When
every listed finding has its fix, run `mulix state transition build-complete`: a
finished task stays recorded with its original commit.
