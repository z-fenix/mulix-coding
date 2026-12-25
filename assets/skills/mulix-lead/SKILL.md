---
name: mulix-lead
description: "Coordinate a project's changes from one session: what comes next, what runs at the same time, the merge queue and the questions for the human."
disable-model-invocation: true
---

# Lead

The human started this session to **lead**: it hands out and arranges the work
of the project's changes, and every change is worked on in a session or subagent
of its own. The [shared rules](../mulix-using/references/shared-rules.md) apply.

Read `.mulix/memory/constitution.md` first. It may set how many changes run at
the same time, when another place than this machine runs the queue, and a
standing merge approval.

## One round

Go through these whenever something finished, and at the start.

1. **Look.** `mulix status` lists every worktree's changes: the phase of each,
   its place in the merge queue or why it left, what it waits for, and which of
   them wait for the human. Believe it rather than a session's own report.
2. **List what comes next** from the tracker's open Issues: in your order, each
   with what blocks it and whether the human has confirmed its spec.
3. **Start** each change whose spec is confirmed and that nothing blocks, up to
   **three at the same time**, or the constitution's number. One counts until it
   waits in the merge queue or for its merge. Give it a worktree and a fresh
   session or background subagent of its own, with the change or Issue to deliver
   and the order to follow `mulix-using` to the archive phase. Changes that will
   edit the same files go one after the other.
   For an Issue without a confirmed spec, offer the human a session that writes it
   with them (`mulix-specify`).
4. **Fill the queue.** With `queue: true` in the target branch's
   `.mulix/quality.yaml`, a change whose PR is open joins with `mulix queue add`, in its worktree, as soon as its
   merge is approved: [through the queue](../mulix-archive/references/queue.md).
   Without a queue the human merges each PR, as `mulix-archive` says.
5. **Run the queue** in the background with `mulix queue run`, one run at a time:
   it takes along what joins meanwhile, tests each batch once, merges it and
   archives its changes. When it ends, read its output, then `mulix cleanup
   --change ID` for each, from the main checkout. It runs on this machine unless the constitution says
   when to use another place: then `--place NAME`. If that place is not ready, do
   what the constitution says for that case, or else ask.
6. **Send back what left.** Pass the reason and the output that `mulix status`
   names to the change's own session, to repair and add again. When the target
   branch fails by itself, a change that repairs it goes first.
7. **Ask once.** Collect what needs the human and put it into one message, each
   question with your recommendation: specs to confirm, merges to approve with the
   reasons `mulix integration prepare` lists, waivers, owed suites, a review that
   keeps blocking, money. Meanwhile go on with everything else.

## What the lead never does

- **It writes no code**, no test and no document of a change, not even a small
  fix: the change's own session does.
- **It runs no tests by hand** and repeats no run to be sure: the records of
  `mulix verify` and `mulix queue run` are the evidence.
- **It confirms no spec for the human.** `mulix approve` follows their yes.
- **It approves no change that needs its own approval.** `--approved` carries the
  human's words about that very change; no general yes and no standing approval
  stands in for them.
- **It spends no money unasked**: a paid place, machine or service waits for the
  human's yes each time, unless the constitution already gives it with a limit.
