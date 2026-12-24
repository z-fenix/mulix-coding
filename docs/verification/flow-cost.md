# Measuring what the flow costs

`scripts/flow_cost.py` reads the Claude Code session logs of this machine and shows, for each change, where its output tokens went and how often it was re-reviewed. It needs Python 3.10+. It writes nothing and sends nothing. A log holds whole conversations; the script prints figures and change IDs only. Leave the lines of single changes out when you share the figures: an ID names your work.

```bash
python3 scripts/flow_cost.py --since 2026-12-21 ../shop ../shop-web
```

Sessions that started in a repository or below it count, worktrees under it included. `--since` and `--until` go by the last step of a change that the logs show. `--logs` names another log directory than `~/.claude/projects`. Claude Code deletes logs after 30 days unless `cleanupPeriodDays` says otherwise, so measure in time.

## What the columns count

| Column | Counts |
| --- | --- |
| tokens | Output tokens of the sessions and of every agent they started |
| planning | Everything before build that is no flow step: questions, spec, design, tasks, and checks of the design |
| implementation | Everything from build on that no other column counts |
| fixes | The same, once a review blocked, a final run failed or feedback came |
| first review | The reviewers of the first round and what started them. Reviews of single tasks, in changes from before v0.7.0 and since v0.10.0, count here too |
| re-review | Reviewers that say they review again, or that start after the first verdict |
| flow steps | mulix commands, the recorded test runs before v0.9.0 included, the report, and reading the mulix skills |
| re-review rounds | Rounds of re-review; reviewers belong to one round until files change or a verdict is recorded |

Changes of every mulix version so far are read alike, so before and after can be compared. An answer counts whole in one column, by the tool it calls. When a session works on several changes, an answer goes to the change that mulix named last, and an agent to the one its prompt names. Work of other tools than Claude Code is not seen.

## Two weeks after v0.9.0 (ADR 0018)

Run it with `--since` the release day, and read the last lines:

- **flow steps and re-review** should be under 10% of the output tokens. Counted by hand for ADR 0018 they were about 25%; this script, which also counts starting the reviewers and the rounds since then, gave 30% for ten changes of the same project (`--since 2026-12-21`, measured on 2026-12-22). Compare with that figure.
- **Tests that prove nothing.** Read the first verdict of each change: when in over a fifth of them the Spec axis found a mapped test that does not verify its acceptance criterion, bring the recorded test runs of each task back.
- **Standards after a re-review.** When a change that only the Spec axis re-reviewed needed a fix after its merge because it broke a standard, bring the Standards axis of the re-review back.

The last two need reading: a blocked verdict is rarely committed, so take the first verdicts from the sessions, or from the versions of `report.md` on the change's branch.
