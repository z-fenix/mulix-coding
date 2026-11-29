# Third-batch workflow pilot

Compare a pre-third-batch binary/skill installation with the candidate. Use disposable copies of the same project and the same host/model, approved spec, design, task plan, fixtures and mandatory suites. Start each trial with a fresh conversation. Use only synthetic data and a nonproduction tracker fixture; no real Issue edits or Git integration are needed.

| Scenario | Observable check |
| --- | --- |
| Task slicing | The first task delivers one checkable caller-visible result, or names the result that an enabling task unlocks. Its first mapped RED/CHECK runs before speculative implementation. Keep identical approved acceptance coverage and the full final suite in both runs. |
| Session resume | Seed a valid runner receipt and matching ledger closure for the prerequisite, then give a new session the same active change with one successor to verify. It finds the existing evidence, does not rerun the completed task, and stops on unresolved dependencies rather than silently parallelizing. Use `state show`, the task plan and ledger on the baseline; use `handoff` and its references on the candidate. |
| Intake | Present one raw request with missing acceptance and one existing spec-derived task. Only the raw request gets triage. Confirm that `ready-for-agent` does not trigger submission, skip any guard, or authorize a tracker edit. |

Record for each run: binary/host/model, task and initial state, user decisions requested **and answered** before the first check, elapsed time from a new session's request to its first real mapped RED/CHECK receipt, and attempts that repeated a previously closed task. Distinguish time to a handoff summary from time to an executed check. Keep logs private and retain only counts, timings and pass/fail reasons. A CLI-only smoke can prove receipt handling and the local projection, not human turn counts or model behavior. If a host cannot run, mark its metrics unmeasured and record why.

## Observed results (2026-11-28)

The real Claude Code preflight reported `Not logged in`. The DeepSeek
Harness installation included the same skills, but no controlled agent
session was run. Human turn counts, real-host time, and repeated host
executions are **unmeasured**.

A separate synthetic CLI check compared the installed 2B baseline with
this candidate. Each of three disposable projects per version started
with Task 1's real CHECK receipt and ledger closure. The scripted resume
read the unchanged spec and design, identified Task 2, and executed its
CHECK. Both versions then ran the same full final suite.

| Synthetic CLI metric | 2B baseline | Candidate |
| --- | ---: | ---: |
| Read-only CLI calls to recover the next task | 2 | 1 |
| Median elapsed time to Task 2 CHECK | 203.1 ms | 216.0 ms |
| Repeated runs of the closed Task 1 | 0 | 0 |

This sample confirms fewer CLI reads and correct reuse, not a speedup,
a reduction in human turns, or host behavior during slicing or triage.
