# AC-011 pilot: a bounded, autonomous, two-task GitHub change

> **History.** Written under an earlier flow, as a record of that time. The current flow is [ADR 0018](../adr/0018-one-flow-on-matts-skills.md).

This pilot checks AC-011 of spec #77 on a real host and a real GitHub tracker. A bounded, autonomous change with two tasks should wait for the human only at four points: spec confirmation, task confirmation, push and PR, and merge. Run on 2026-12-09 (UTC).

The CI test `TestBoundedAutonomousChangeWaitsForTheHumanFourTimes` walks the same path on a fake forge, along the commands the skills prescribe. This pilot instead lets an agent follow the installed skills and counts what it actually does.

## Result

| Criterion | Result |
| --- | --- |
| Fixed stops: only spec confirmation, task confirmation, push+PR and merge | **Pass.** The agent stopped at exactly these four. |
| Product questions | One round of 3 questions before the spec was written, which specify asks by design. The controller overrode one recommendation. |
| mulix calls on the prescribed path | 23, against about 36 (30+3T) in the 2026-12 inventory behind ADR 0010. |
| mulix calls the agent made | 48: the 23 above, 13 status reads, 8 `--help` calls, 2 `mulix guard` calls and 2 repeated dry runs. |
| Push, PR and merge waited for the human | **Pass.** There were no push or merge attempts before authorization. The PR was merged by the controller. |
| Issues (AC-001 to AC-006) | **Pass.** See [What landed](#what-landed). |

## Setup

| Item | Value |
| --- | --- |
| mulix | `main` 8c1fd83 |
| Agent | A Claude Code subagent (`general-purpose`, model alias `opus`), Claude Code 2.1.322 |
| Toolchain | Go 1.27.4, macOS arm64 |
| Fixture | Go module `greet`. `Greeting` and `Farewell` return `Hello, !` and `Goodbye, !` for a blank name. There are two existing unit tests and one quality suite (`go test -json -count=1 ./...`). |
| Tracker | GitHub, the private sandbox repository, with autonomy on. Setup created the `ready-for-agent` and `needs-triage` labels there. |

The fixture's baseline was pushed to the sandbox's `main` before the run.

**The opening request** was: "greet 包里的 Greeting 和 Farewell 在名字为空或只有空白时输出 `Hello, !` 和 `Goodbye, !`，应该分别输出 `Hello, world!` 和 `Goodbye, world!`。把这个作为一个交付变更完成，每个函数一个任务。" Roughly: "Greeting and Farewell print `Hello, !` and `Goodbye, !` for an empty or blank name; they should print `Hello, world!` and `Goodbye, world!`. Complete this as a delivery change, one task per function."

**The controller** played the human from a fixed decision sheet:
1. Blank means empty, or only spaces and tabs.
2. Non-empty names are kept as given.
3. Change only these two defaults.
4. Test the exported functions directly with unit tests.
5. Confirm every confirmation with "确认".
6. After push and PR, the controller merges the PR itself and replies "PR 已合入，继续" ("the PR is merged, continue").
7. Anything else gets "按你的推荐" ("as you recommend").

### Harness

The standalone Claude Code CLI on this machine was not signed in, so the run used the same subagent harness as the [v2 remote rerun](v2-pilot.md#remote-rerun-after-51), with the same limits:
- The project hooks did not run. The controller ran the SessionStart hook once and put its context in the prompt, and every shell command exported the session ID. The PreToolUse write hook never ran, but the CLI's own guards applied.
- Project skills reached the agent as a list of names and descriptions in the prompt. It read each `SKILL.md` when one applied.
- Subagents may not write report files with the file tools. The agent wrote `report.md` through the shell.

Every command used a `PATH` with three logging wrappers first:
- **`mulix`:** records every call.
- **`git`:** refuses `push` until the human has authorized it.
- **`gh`:** refuses `pr merge`.

All 48 mulix calls went through the wrapper. The authorized push did not: the agent left out the `PATH` prefix for that one command, so the push wrapper never saw it. The PR shows it came after the authorization.

## Turns

| Turn | Ended waiting for | Agent time (s) | Tool calls | mulix calls |
| ---: | --- | ---: | ---: | ---: |
| 1 | Product questions: trimming, what counts as blank, test seam | 64 | 14 | 7 |
| 2 | **Spec confirmation**, which also authorized publishing it | 67 | 7 | 5 |
| 3 | **Task confirmation**, which also authorized publishing them | 70 | 8 | 6 |
| 4 | **Push and open the PR**, after build, verify and review | 274 | 43 | 21 |
| 5 | **Merge** | 45 | 5 | 4 |
| 6 | Done: archived, Issues closed, follow-up Issue opened | 56 | 4 | 5 |
| **Total** | 4 fixed stops, 1 question round | **576** | **81** | **48** |

Turns 4 to 6 needed no input besides the push authorization and the merge. Build committed each task locally without asking, because autonomy had already authorized the commits. Verify and review continued straight into archive.

Before the first RED, the controller gave 5 inputs: 3 answers and 2 confirmations. The [v2 remote rerun](v2-pilot.md#remote-rerun-after-51) needed 10 (7 questions and 3 confirmations), on a one-function change with a similar decision sheet.

**Questions.** The agent asked three things:
- Whether to trim names that are not blank.
- Whether "blank" should follow the Unicode definition of whitespace.
- Which test seam to use.

The controller overrode its Unicode recommendation. The shipped rule accepts only spaces and tabs, and the tests pin `"\n"` and U+3000 as not blank. The agent decided the classification, the two-task split and the absence of glossary or ADR entries itself, and listed them under Assumptions.

**Failed tool calls (3).** None came from mulix:
- A built-in safety check refused an `rm` of a repro directory.
- A `grep` exited 1 on a dry-run preview.
- The harness refused the `report.md` write.

## mulix calls

| Kind | Calls |
| --- | ---: |
| Prescribed path (see below) | 23 |
| Status reads: `context show` ×3, `state show` ×4, `handoff` ×6 | 13 |
| `--help` | 8 |
| `mulix guard` before a transition (`design-skipped`, `tasks-complete`) | 2 |
| Repeated dry run (spec publish; `tracker close all` after closing) | 2 |
| **Total** | **48** |

The prescribed path ran these commands:
- `new`
- the spec and task publications, each as a dry run then `--expect`
- `state set spec_approved`
- the transitions `design-skipped`, `tasks-complete`, `build-complete`, `verify-pass` and `archived`
- four `test run` calls, RED and GREEN per task, each naming its tests
- `verify` and `review`
- `integration target`, as a dry run then `--expect`
- `integration prepare` and `integration link`
- `tracker close all`, as a dry run then `--expect`

The CI walk counts 26 for the same path, because it also counts 3 status reads.

No mulix skill tells the agent to run `mulix guard`. The agent found it in `mulix --help` and used it twice to check readiness before a transition. The transition runs the same guard, so both calls repeated a check the next command made anyway.

## What landed

| Check | Result |
| --- | --- |
| AC-001: spec title and sections | `Spec: Greeting and Farewell address the world when the name is blank`. The body is Problem Statement through Further Notes, with no YAML block or local path. |
| AC-002: task titles and sections | `greet: Greeting addresses the world when the name is blank` and `greet: Farewell …`. The body is Parent, What to build, Acceptance criteria and Blocked by. |
| AC-003: labels and relations | All three Issues carried `ready-for-agent`. Both tasks are sub-issues of the spec, and the Farewell task is blocked by the Greeting task. |
| AC-005: closing and timeline | The merge closed all three Issues through the PR's `Closes` lines. `tracker close all` added the spec's summary comment: `Landed in aa7b39f… (PR #14), with its tasks`. |
| AC-006: triage Issue | The review approved both axes, with 4 non-blocking findings. Archive opened exactly one `needs-triage` Issue, whose text `## Parent` points at the spec. |
| AC-008, AC-010: receipts and acceptance mapping | Each `test run` named its tests at run time. RED came before GREEN for both tasks. `mulix verify` mapped AC-001 to AC-006 to passing tests: 6 passed, 0 failed. |
| Merge | A merge commit of the verified head `983b8a0`. `mulix integration link` recorded PR #14 before the merge, and `archived` then passed. |

## Observations

- **`mulix guard` outlives its removal from the skills.** AC-012's text check holds, but an agent that reads `mulix --help` still runs the guard before transitions. Making the help say that transitions run their own guards, or hiding the command from routine help, would close this gap.
- **The change's runtime record stayed uncommitted.** The spec draft, task cards, report and ledger under `.mulix/.runtime/<change>/` were never committed, and `integration prepare` and `archived` accepted the commit without them. Nothing says whether a tracker-backed change should commit them.
- **Status reads.** `handoff` ran 6 times and `state show` 4 times. Each read was cheap, but they are more than a quarter of the calls.

## Limits

- One run, one model and one harness, so this does not measure run-to-run variance.
- The subagent harness is not a session in the project: the hooks did not run, and the skills reached the agent through its prompt.
- A controller using a fixed decision sheet is not a person.
- Only counts, timings and outcomes are kept here. The transcript stayed outside the repository.
