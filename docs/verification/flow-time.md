# Measuring how long the flow takes

`scripts/flow_time.py` reads the Claude Code session logs of this machine and shows how long changes took from their confirmation to their archive, and what that time went into. It needs Python 3.10+. It writes nothing and sends nothing. A log holds whole conversations; the script prints figures and change IDs only. Leave the lines of single changes out when you share the figures: an ID names your work.

```bash
python3 scripts/flow_time.py --since 2026-12-22 ../shop ../shop-web
```

Sessions that started in a repository or below it count, worktrees under it included. `--since` and `--until` go by the day a change was confirmed. `--logs` names another log directory than `~/.claude/projects`. Claude Code deletes logs after 30 days unless `cleanupPeriodDays` says otherwise, so measure in time.

## What it counts

The clock starts when a change enters build and stops when it is archived, by `mulix state transition archived` or by the merge queue. Neither the merge nor a passed final run stops it, so a change that merged before it was verified counts with all it took. A change that is not archived yet is only counted at the end, but its first review counts in the rates. Until v0.11.0 the clock stopped at the first passed final run: do not compare figures from the two.

Of several things that go on at once, the first row that applies counts:

| Column | Counts |
| --- | --- |
| final run | `mulix verify`, in the background too |
| work | The agent of the session, and those it started, answering or running a tool |
| review | Agents that review, those of single tasks included |
| queue | None of these, while the change was in the merge queue |
| waiting | None of these: the session had ended its turn, showed a question, or only waited for something else |

`mulix queue run` belongs to every change that waits, so it counts as none's work. Under the medians, "in the merge queue" gives how many of the changes were in it and how long, whatever else went on meanwhile: from joining it until they left it or were archived.

`several` tasks means that the change had a breakdown into tasks; a single-task change goes from its spec to build.

## Known errors

- A tool call that waits for a permission counts as work, and so does an answer interrupted by the computer going to sleep.
- A command with `sleep` in it counts as waiting. One that waits some other way counts as work, and so does a final run started through a script of your own.
- A change whose confirmation the logs no longer show is left out.
- The end of a change that the merge queue archived is seen only in a session that read the output of `mulix queue run`, as the one that started it does.
- Waiting does not say for whom: for the human, another change, or a usage limit.
- When a session works on several changes, its time goes to the change that mulix named last. The others show as waiting meanwhile.
- Work of other tools than Claude Code is not seen, and shows as waiting.

## After v0.12.0 (ADR 0020)

Run it with `--since` the day a project opened its merge queue, once some 15 of its changes are archived. The medians should be under 6 h for several tasks and under 1.5 h for a single one, with no more than 45 min of that in the merge queue. If the queue takes longer, look at how long one batch runs before anything else: the shards, and what each of them needs.

## After v0.10.0 (ADR 0019)

These figures go up to the first passed final run, as v0.11.0 measured.

Run it once with `--until` the release day and once with `--since`. v0.11.0 brought the rest of the ADR, the shorter final run: split at its release day too. Before the release, for the changes of two projects confirmed on 2026-12-22 and 2026-12-23, it gave:

| | passed | median | waiting, median | first review blocked |
| --- | --- | --- | --- | --- |
| several tasks | 6 | 10.3 h | 5.0 h | 14 of 15 |
| single task | 4 | 1.7 h | 0.5 h | 6 of 8 |

These are few changes. One of the four single ones only tried mulix out, in two minutes; without it their median is 2.9 h.

[ADR 0019](../adr/0019-stop-less-review-earlier.md) quotes 11.3 h, 2.4 h and 26 of 31. Those were counted by another script, over the changes that were still going on in these two days, confirmed earlier or not. Compare with the table.

- **Time.** The medians should be under 6 h for several tasks and under 1.5 h for a single one.
- **Task reviews.** After 15 changes of several tasks, the first review should block under half of them. If not, drop the task reviews.
- **Fixes after the merge.** If more changes than before only fix a defect that an earlier change brought in, take back the automatic fixing or the grounds a finding needs, whichever let it through. The script cannot tell: read the specs of the fixing changes. Branch names say little about the cause.
