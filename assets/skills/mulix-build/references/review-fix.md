# Review fix

`mulix handoff` lists the blocked review: its blocking findings, each led by
its axis, and the revision it reviewed. Fix every listed finding as one batch;
verify then re-reviews only the changes since that revision.

## One implementer

Give the whole batch to one fresh implementer, whatever `execution_method`
the change recorded; `parallel` runs it serially on the change branch. With
subagents, dispatch one with the handoff's findings. Without them, `/clear`,
run `mulix handoff` and work from its list, not from the review conversation.

## Each finding

Route each finding to the Task ID whose task file owns the behavior or code it
cites, and record the fix in that task's `### Task N` ledger section.

- **spec:** write or correct the test that asserts the AC, run
  `mulix test run --task N --stage red` with the task's `--test` arguments,
  that test included, and observe its failure, fix the source, then run the
  same command with `--stage green`. A corrected
  test that passes before any source change cannot go RED: report it to the
  human instead of forcing a receipt.
- **standards:** fix the source, then run `--stage green` again; the task's
  RED still holds while its tests are unchanged. A documentation or
  verification task runs `--stage check`.

A fix that needs a new AC, a new seam or a task no file owns is an amendment
through `mulix-using`: stop and raise it with the human.

## Done

Close each touched task again with its new receipt,
`- Task N: complete (receipt <id>)`, and commit it on the change branch when
commits are authorized. When every listed finding has its fix and a current
receipt, run `mulix guard build-complete` and
`mulix state transition build-complete`.
