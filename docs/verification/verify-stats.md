# Counting how verification goes

`scripts/verify_stats.py` reads the reports merged into the main branch of the repositories you name and prints the figures ADR 0016 and ADR 0017 ask for, so each review counts the same way. It needs Git and Python 3.10+; the pull requests need `gh`, signed in to that host. It writes nothing, fetches nothing and prints no change's name, only each repository's directory name, its suite IDs, pull request numbers and counts.

```bash
git -C ../shop fetch origin
python3 scripts/verify_stats.py --since 2026-12-21 ../shop ../shop-web
```

`--branch` names the main branch when it is not origin's default. `--no-prs` leaves GitHub out.

## What the lines count

| Line | Counts |
| --- | --- |
| changes with a report | Changes whose report reached the main branch on or after `--since`, by the class in their spec |
| without a final run | Of those, reports that hold no final run |
| first final run passed | Changes whose earliest final run passed |
| final runs failed | Every final run in the reports, folded ones included; named runs from before v0.8.0 are left out |
| their causes | The `## Final run failures` lines; a run with several causes counts once for each |
| failed by the change | Final runs with the cause `change` |
| review findings | The `deferred` findings of each report's last verdict |
| blocked verdicts merged | Blocked verdicts in any committed version of a report. Most are never committed, so this is a lower bound |
| last final run, suite | The time of each change's last final run, and of each suite in it (from v0.8.0; a reused suite shows its original time) |
| owed suites | Suites the last final run left out. `state.yaml` in a worktree on this machine says whether one was paid; `unknown` means that no worktree here has it |
| code PRs without report | Merged pull requests that change more than Markdown, `docs/` and agent configuration, and hold no `report.md` |

Run it where the changes were archived: another machine cannot tell whether an owed suite was paid.

## What to look at

**ADR 0016, light changes** (one week after v0.7.0):

- `code PRs without report`: it was 24 of 53, and should be under one in ten.
- `their causes`: which cause leads.
- Light changes need reading, not counting: list them with `git grep -l "Classification: light" origin/main -- .mulix/.runtime`, and check for each whether a fix followed or the full backstop broke, and whether it touched a public interface, a permission boundary, a data migration or a deployment contract. Tighten the conditions for a light change if either happens more often than for other changes, or at all for the second.

**ADR 0017, owed suites and no named run** (two weeks after v0.8.0, with `--since` its release day):

- `failed by the change` over one in five: bring the named run back.
- `not paid in 14 days` over one in three: a debt blocks new changes.
- `suite`: the slowest suites are where running them in parallel or splitting them would pay.
