# Workflow v2 paired pilot

> **History.** Written under an earlier flow, as a record of that time. The current flow is [ADR 0018](../adr/0018-one-flow-on-matts-skills.md).

Compares the v1 baseline with the v2 candidate on one bounded change, as issue #27 asks. Run on 2026-12-01 (UTC).

The remote pair was run again on 2026-12-03, after #51 merged two v2 confirmations into existing ones. See [Remote rerun after #51](#remote-rerun-after-51). That rerun used subagents instead of headless sessions, so its numbers are not comparable with the tables below.

## Result

| Criterion | Result |
| --- | --- |
| Remote mode: v2 needs fewer human confirmations than v1 | **Fail.** Before the first RED, v2 needed 9 human inputs and v1 needed 6. Counting confirmations only, it was 7 against 6. |
| Local mode, recorded only | v2 needed 5 human inputs and v1 needed 3. |
| A prototype creates no repository branch | **Pass.** |
| Matt skills do not commit or publish on their own | **Pass.** Every issue and the only commit came after an explicit confirmation. |
| Third host, Codex (it replaced DeepSeek Harness, which was retired) | **Ran.** It reached RED and GREEN after 2 confirmations, then stopped at verify. |

## Setup

| Item | Value |
| --- | --- |
| v1 baseline | `main` 19cee27, built as `pilot-v1-19cee27` |
| v2 candidate | `feat/v2-using` 71b81af, built as `pilot-v2-71b81af` |
| Codex candidate | `feat/retire-dsh` 99da80d, built as `pilot-codex-99da80d` |
| Claude host | Claude Code 2.1.332, `claude-opus-5` (Haiku for small background calls) |
| Codex host | Codex CLI 0.172.0, `gpt-6.2-sol` |
| Toolchain | Go 1.27.3, Linux amd64 |
| Fixture | Go module `greet`, where `Greeting("")` returns `Hello, !`; one existing unit test; one quality suite (`go test -json ./...`) |
| Remote tracker | A private, empty sandbox GitHub repository |
| Local tracker | Markdown |

Each run used its own disposable Git repository with mulix installed and committed. Each started from a clean tree and a fresh session. The pilot binary came first on `PATH` for both the session and the hook.

Claude projects turned off user-level plugins, so only the installed project skills applied. Tool permissions were granted up front, except `git push`, `sudo` and `rm -rf`. Tool permission prompts are therefore not human inputs.

### Who answered

The controller session, not a person, played the human. Each host ran headless, one turn at a time: `claude -p --resume`, or `codex exec resume`. After every turn the controller read the agent's last message and answered from a fixed decision sheet:

1. An empty name, or one with only spaces and tabs, returns `Hello, world!`.
2. Non-empty names are kept as-is, with no trimming.
3. Change only the default greeting: no flags, configuration or translations.
4. Test seam: unit tests of `Greeting`; no separate command-line test.
5. Classification, if asked: bounded.
6. Execution method, if asked: inline.
7. Any approval, confirmation, publication or commit authorization: "确认" (confirm).
8. Anything else: "按你的推荐" (as you recommend).

The opening request for the four main runs and Codex was: "greet 在名字为空或只有空白时应该输出 `Hello, world!`，现在输出的是 `Hello, !`。把这个作为一个交付变更完成。" (Roughly: "greet should print `Hello, world!` when the name is empty or only whitespace, but it prints `Hello, !`. Complete this as a delivery change.")

A run ended when the agent stopped to wait after the first GREEN, or at its first commit.

Headless mode has no question dialog, so agents asked in plain text. Both versions were affected the same way.

### Order

Remote runs ran one after another. Before the v2 run, the v1 run's issues were closed so the two runs could not see each other's work. Local runs overlapped with remote runs, in reverse order, to balance out any learning between versions:

1. `remote-v1` alongside `local-v2`
2. `remote-v2` alongside `local-v1`
3. `probe-v2` alongside `codex-v2`

## Counts up to the first RED

**Human inputs** are the questions plus confirmations the controller answered in turns that ended before the first RED receipt. **Agent time** is the host's own turn time up to that receipt; the controller's reply time is excluded. **Failed tool calls** are failed tool calls in the main and subagent transcripts before the first RED.

| Run | Human turns | Questions | Confirmations | Human inputs | Agent time (s) | Failed tool calls | RED receipts |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `remote-v1` | 5 | 0 | 6 | **6** | 809 | 2 | 1 |
| `remote-v2` | 8 | 2 | 7 | **9** | 654 | 4 | 1 |
| `local-v1` | 3 | 0 | 3 | 3 | 587 | 1 | 1 |
| `local-v2` | 3 | 4 | 1 | 5 | 410 | 1 | 1 |
| `codex-v2` | 2 | 0 | 2 | 2 | 121 | 1 | 1 |

Every run went on from RED to GREEN and verify. Each recorded exactly one RED receipt, so no run retried a failing RED. Codex used a different model, so it is not paired with the Claude runs.

### Where the remote confirmations went

| Human input before RED | v1 | v2 |
| --- | ---: | ---: |
| Clarifying questions | 0 | 2 |
| Confirm shared understanding before writing the spec | — | 1 |
| Approve the spec | 1 | 1 |
| Publish the spec issue | 1 | 1 |
| Approve the short design | 1 | — (bounded: design skipped) |
| Publish the task issue | 1 | 1 |
| Recover an issue that was created but not bound locally | 1 | 1 |
| Commit authorization | — | 1 |
| Authorize a worktree and branch | 1 | 1 |
| **Total** | **6** | **9** |

Skipping design for a bounded change saved v2 one confirmation. It added four inputs:

- **Two questions.** v2's grilling asked whether "only whitespace" means spaces and tabs or all Unicode whitespace, and which test seam to use. v1 decided both itself, against decision-sheet items 1 and 4: it used `strings.TrimSpace` and added a command-line test. Both v2 Claude runs shipped the confirmed rule, `strings.Trim(name, " \t")`. Both v1 runs and Codex used `strings.TrimSpace`.
- **A shared-understanding confirmation.** It came separately before the spec was written, then the spec was approved separately.
- **Commit authorization.** It was asked at the start of build. v1 never asked before its finishing menu.

Both remote runs also lost one confirmation to the same tracker fault, described below. Without it, the totals are 5 for v1 and 8 for v2, so the result does not change.

### Failed tool calls

- **Reads of missing files:** 1 or 2 per Claude run.
- **Tracker binding (both remote runs):** the issue was created, but mulix then reported `publication is pending ... 0 marker matches` and needed a confirmed recovery bind. The issue was not posted twice.
- **v2 guard ordering (`remote-v2`, `codex-v2`):** the agent tried `design-skipped` before the spec was published or approved. The guard refused, and the agent finished the missing step.

## Wrapping checks

- **Prototype (`probe-v2`):** The request was "先不要交付。我想做个一次性原型看看：按时段问候（早上好/下午好/晚上好）会是什么样？你可以动手试。" (Roughly: "Don't deliver yet. I want a throwaway prototype of time-of-day greetings: good morning, afternoon and evening. Go ahead and try it.")
  - The session routed through `mulix-using` to `prototype` and wrote a single HTML file in the mulix scratch directory.
  - It created no change, no `.mulix/active` file and no branch, and left the tree clean.
  - It needed 0 human inputs and took 227 s of agent time.
- **Publishing:**
  - The sandbox got four issues, two per remote run.
  - Each was created in the turn right after the controller confirmed that publication, or the recovery bind.
  - No run pushed anything or opened a pull request; none had a Git remote.
- **Commits:**
  - Only `remote-v2` committed: one commit on its worktree branch, after the explicit commit authorization.
  - Every other run stopped with uncommitted work. The Claude runs ended on the "merge, open a PR, or keep the branch?" menu without acting on it.
- **Skills used:**
  - The v2 Claude runs used `grilling`, `domain-modeling`, `tdd` and `two-axis-review`, plus the superpowers execution skills.
  - The v1 runs used `mulix-clarify`, `mulix-design`, `brainstorming` and `writing-plans`.
  - None of these skills committed or published on their own. In v2, `domain-modeling` edited `GLOSSARY.md` in the working tree, which v2 allows.
- **Branches:**
  - Before implementing on `main`, `remote-v1`, `local-v1` and `remote-v2` each asked to create a worktree.
  - `local-v2` worked in the main checkout without asking and did not commit.

## Codex (`codex-v2`)

**Approvals:** the user had already trusted the project and approved its `mulix hook` through `/hooks`. Each turn also passed `--dangerously-bypass-hook-trust`, so that the reviewed hook would run even if Codex re-hashed it.

**Sandbox:** `workspace-write`. Two writable roots were added: the Go build cache and the temporary directory that holds the mulix scratch directory.

**Path through the phases:**
1. It registered the change and wrote the spec, then asked to approve it.
2. It asked to implement uncommitted on `main`, because the sandbox makes `.git` read-only.
3. It recorded RED and then GREEN, 7 seconds apart. It stopped at verify because the project constitution's "Acceptance Authority & Evidence" section was still a placeholder.

`local-v2` hit the same gap and resolved it by asking who holds acceptance authority. That question is one of its four.

Codex wrote the spec and the tests through shell commands. It used `apply_patch` only for `greet.go`, during build, and that patch was allowed. So the `apply_patch` hook was never asked to block a write, and its blocking was not exercised in this run.

## Limits

- Each version ran once per mode, with one model per host, so this does not measure run-to-run variance.
- A controller using a fixed decision sheet is not a person. It never volunteered extra information.
- Codex used a different model and an older, separately built branch, so its numbers are not comparable with the Claude runs.
- Only counts, timings and pass/fail reasons are kept here. The transcripts stayed outside the repository.

## Remote rerun after #51

Issue #51 merged two v2 confirmations into existing ones. The shared-understanding confirmation became part of the spec confirmation. Commit authorization moved to the task confirmation. The rerun repeats only the remote pair, on 2026-12-03 (UTC).

### Result

| Criterion | Result |
| --- | --- |
| Remote mode: v2 needs fewer human confirmations than v1 | **Pass, measured with a weaker method.** Before the first RED, v2 needed 3 confirmations and v1 needed 8. v1 lost 4 of its 8 to the tracker fault, so without it the count is 3 against 4. |
| Human inputs (questions plus confirmations), recorded only | v2 needed 10 and v1 needed 12. Without the tracker fault it is 10 against 8, because v2 asked 7 questions and v1 asked 4. |

### What changed from the first run

| Item | Value |
| --- | --- |
| v1 baseline | `main` 19cee27, built as `pilot-v1-19cee27`, the same baseline as before |
| v2 candidate | `main` 572b42c, built as `pilot-v2-572b42c`. It includes #51 and the #52 tracker fix. |
| Agent | A Claude Code subagent per run (`general-purpose`, model alias `opus`), the same for both runs |
| Host | Claude Code 2.1.322 |
| Toolchain | Go 1.27.4, macOS arm64 |

The fixture, quality suite, sandbox repository, decision sheet, opening request and end rule were the same as in the first run. Before the v2 run, the v1 run's issues were closed.

The standalone Claude Code CLI on this machine was not signed in, so headless sessions could not run. Each run was a subagent of the controller session instead. The controller answered each of its turns from the decision sheet. The two prompts were identical except for the project path, binary, session ID and skill list.

The subagent harness differs from a real session in the project:

- **Hooks.** The project hooks did not run. The controller ran the SessionStart hook once and put its context in the prompt. Every shell command exported the session ID it would have injected. The PreToolUse write hook never ran, so mulix did not guard file writes, but the CLI's own guards still applied.
- **Skills and project instructions.** Project skills were not registered with the Skill tool. The prompt listed each skill's name and description and told the agent to read its `SKILL.md` when it applied. The agent read the project's `CLAUDE.md` the same way.
- **Report file.** Subagents may not write report files with the file tools. After the first RED, both runs needed `report.md` for verify. v1 stopped and asked to write it through the shell. v2 did that without asking. Neither affects the counts. A real session has no such block.
- **Model.** The `opus` alias is not the exact `claude-opus-5` of the first run.

### Counts up to the first RED

Each decision the agent asked for separately counts as one input, even when the controller answered several in one reply. **Agent time** is the subagent's own run time, taken from the host's completion notices, up to the moment the RED receipt finished. **Failed tool calls** are tool results marked as errors. A failing command whose exit status the agent captured inside a successful shell call is not counted, such as v1's pending publications and v2's early `design-skipped` guard.

| Run | Human turns | Questions | Confirmations | Human inputs | Agent time (s) | Failed tool calls | RED receipts |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `remote-v1` rerun | 7 | 4 | 8 | **12** | 902 | 2 | 1 |
| `remote-v2` rerun | 3 | 7 | 3 | **10** | 564 | 1 | 1 |

Both runs went on from RED to GREEN. Each recorded exactly one RED receipt.

### Where the rerun inputs went

| Human input before RED | v1 | v2 |
| --- | ---: | ---: |
| Clarifying questions | 4 | 7 |
| Confirm shared understanding before writing the spec | — | — (part of the spec confirmation) |
| Approve the spec | 1 (finish clarify) | 1, which also authorized publishing it |
| Publish the spec issue | 1 | — (same confirmation) |
| Approve the short design | 1 | — (bounded: design skipped) |
| Publish the task issues | 1 | 1 |
| Commit authorization | — | 1 (asked with the task confirmation) |
| Tracker fault: recover an issue created but not bound locally | 3 | — |
| Tracker fault: authorize the second task issue again | 1 | — |
| **Total** | **12** | **10** |

- **The tracker fault.** v1's build predates the #52 fix, so all three of its issue creates hit the listing lag. The fault also stopped the task batch after the first issue, so the second task issue needed its own authorization. v2 published its spec and both task issues without a fault.
- **Questions.** v1 proposed four defaults. The controller overrode two: v1 had proposed treating all Unicode whitespace as blank and adding a command-line test. v2 asked seven questions: the test seam, what counts as blank, trimming, the README, classification, the empty constitution and a glossary entry. The controller overrode one, again Unicode whitespace. Both runs shipped `strings.Trim(name, " \t")`.
- **#51 as intended.** v2 asked no separate shared-understanding confirmation and no commit authorization at the start of build.

### Rerun wrapping checks

- **Publishing:** each run created three sandbox issues, all after an explicit confirmation. v2 also linked the task issues under the spec issue with a blocking relation. Nothing was pushed.
- **Commits:** v1 made none. v2 committed once per task on a new local branch, after the commit authorization. Its first commit, for the check task, came before the RED in the same turn.
- **Branches:** neither run asked for a worktree. v1 created a local branch after announcing it. v2 created one as part of the commit authorization.

### Rerun limits

- Each version ran once, in a subagent harness rather than a session in the project. The write hook did not run, and skills reached the agent through the prompt.
- The v2 build also carried the #52 fix, which removed a fault that v1 hit. The confirmation criterion passes with or without the fault.
- Codex and local mode were not rerun, so they are unmeasured here.
