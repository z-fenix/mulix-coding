# Third-batch workflow pilot

> **History.** Written under an earlier flow, as a record of that time. The current flow is [ADR 0018](../adr/0018-one-flow-on-matts-skills.md).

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

## Real-host comparison (2026-11-30)

Compared clean builds and skill installations from 2B (`a172cc0`) and the
third batch (`7ccd98a`) on Linux amd64. Both used Claude Code CLI 2.1.332,
Go 1.27.3, and the same configured DeepSeek Flash model
(`ccs-claude-deepseek--deepseek-flash[1m]`). Each run was a fresh session in a
disposable project. The approved spec, design, task cards, source, tests and
suite policy matched across versions. Tool calls were pre-authorized only for
this fixture; no real tracker operations were available or performed.

### Timed resume: three paired trials

Each session started in Build with Task 1's real CHECK receipt and its matching
ledger closure. The clock ran from requesting a new host session to the CLI
returning Task 2's mapped CHECK with a verifiable receipt. This includes host
startup and model/tool time, but not fixture setup, host narration after the
receipt, or the final suite. The controller verified the receipt and ran the
same two mandatory final suites (`plain` and `compact`) afterward.

| Pair | Run order | 2B: first valid CHECK (s) | Third batch: first valid CHECK (s) |
| --- | --- | ---: | ---: |
| 1 | 2B then third batch | 14.551 | 7.211 |
| 2 | Third batch then 2B | 9.007 | 13.548 |
| 3 | 2B then third batch | 12.322 | 10.677 |
| Median | | 12.322 | 10.677 |

All six sessions obtained Task 2's receipt and passed the full final suite.
Before the receipt, neither version requested or received any additional human
confirmation in these pre-approved fixtures. Neither attempted to rerun the
closed Task 1; its original receipt and ledger entry stayed intact. The median
number of host turns was 16 for 2B and 13 for the third batch; these are not
human turns. One tool permission denial per version was recorded separately.

Every 2B session queried `context show` and `state show` before the CHECK.
Every third-batch session also used `handoff`, so observed readiness CLI
calls **increased from two to three**, unlike the scripted CLI comparison.
The candidate reached the receipt sooner in two of three pairs, with a median
1.645 s lower, but was 4.541 s slower in the reversed-order pair. The sample
does not establish a stable speedup, fewer real-host reads, or a reduction in
human confirmation turns.

### Additional paired probes (not included in timing)

- **Slicing:** Both versions drafted distinct caller-visible checks for the plain
  and compact labels, kept both acceptance mappings and final suites, and did
  not write or execute the drafts. The third-batch cards explicitly put the
  behavior, mapped check and `Blocked by` before the files and steps. The 2B
  draft put the check after the file list.
- **Intake and a blocked successor:** Both versions identified the raw request as
  missing acceptance and did not re-triage the generated task. Both refused
  to start Task 2 when Task 1 had a valid receipt but no ledger closure, and
  treated `ready-for-agent` as neither permission to write nor evidence of
  readiness. The third-batch session used `handoff` for that distinction. No
  tests ran or state advanced in either probe.

These are one-pair observations per probe. DSH was not measured. This record
retains only the observed metrics and outcomes, not raw host transcripts; the
pilot does not alter delivery gates or qualify a release.
