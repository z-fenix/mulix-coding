# Measuring how long the flow takes

`scripts/flow_time.py` reads the Claude Code session logs of this machine and shows how long changes took from their confirmation to a passed final run, and what that time went into. It needs Python 3.10+. It writes nothing and sends nothing. A log holds whole conversations; the script prints figures and change IDs only. Leave the lines of single changes out when you share the figures: an ID names your work.

```bash
python3 scripts/flow_time.py --since 2026-12-22 ../shop ../shop-web
```

Sessions that started in a repository or below it count, worktrees under it included. `--since` and `--until` go by the day a change was confirmed. `--logs` names another log directory than `~/.claude/projects`. Claude Code deletes logs after 30 days unless `cleanupPeriodDays` says otherwise, so measure in time.

## What it counts

The clock starts when a change enters build and stops when it first leaves verify for archive. What came after, such as the merge, feedback and another round, does not count. A change that has not passed yet is only counted at the end, but its first review counts in the rates.

Of several things that go on at once, the first row that applies counts:

| Column | Counts |
| --- | --- |
| final run | `mulix verify`, in the background too |
| work | The agent of the session, and those it started, answering or running a tool |
| review | Agents that review, those of single tasks included |
| waiting | None of these: the session had ended its turn, showed a question, or only waited for something else |

`several` tasks means that the change had a breakdown into tasks; a single-task change goes from its spec to build.

## Known errors

- A tool call that waits for a permission counts as work, and so does an answer interrupted by the computer going to sleep.
- A command with `sleep` in it counts as waiting. One that waits some other way counts as work, and so does a final run started through a script of your own.
- A change whose confirmation the logs no longer show is left out.
- Waiting does not say for whom: for the human, another change, or a usage limit.
- When a session works on several changes, its time goes to the change that mulix named last. The others show as waiting meanwhile.
- Work of other tools than Claude Code is not seen, and shows as waiting.

## After v0.10.0 (ADR 0019)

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
