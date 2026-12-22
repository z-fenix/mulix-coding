# Behavior slices and resumable handoff (third batch) Implementation Plan

> **History.** Written under an earlier flow, as a record of that time. The current flow is [ADR 0018](../../adr/0018-one-flow-on-matts-skills.md).

> **For agentic workers:** Use `superpowers:executing-plans` or `superpowers:subagent-driven-development`. Do not commit or publish without authorization.

**Goal:** Get to the first observable check sooner and resume the same change without repeating work that has valid evidence.

**Architecture:** Keep the phase machine and acceptance contract unchanged. A read-only `mulix handoff [--change ID] [--json]` reads the effective state, actual task receipts and owning ledger, and shows the next local action or the blocker. Task templates express behavior and dependencies before files; triage guidance applies only to raw requests.

**Tech Stack:** Go, Cobra, existing native/legacy Markdown, state and SDD ledger, Claude Code and DeepSeek Harness skill assets.

**Spec:** [ADR 0001](https://github.com/z-fenix/mulix-coding/blob/19cee27/docs/adr/0001-separate-exploration-from-delivery.md), [ADR 0002](../../adr/0002-tracker-and-acceptance-evidence.md), and the approved third-batch design. Preserve first-batch/2A/2B changes in the shared checkout.

## Global Constraints

- No new state schema, acceptance gates, test waivers, or automatic provider actions.
- The read-only projection cannot run tests, edit the ledger, select a change, authenticate a reviewer, or certify remote Gate Snapshots or Integration Evidence.
- Use stable Task IDs and the approved order, not filenames sorted lexically. Dependency prose is optional; a missing or malformed hint does not gate delivery, but cannot justify declaring work safe to start or parallelize.

## Task 1: Read-only handoff

- [ ] RED: real CLI fixtures prove a valid historical closed task is skipped, a fabricated ledger line is not completion, a current unclosed receipt can be recorded without rerunning, and unresolved predecessors block the next action. Verify ordered active tasks and a valid no-change or explicit-change read. No writes, suite runs or provider reads.
- [ ] GREEN: add `internal/cliutil/handoff_cmd.go` and `internal/guard/handoff.go`. Reuse the owning ledger parser and the existing per-task evidence matcher; expose a per-task handoff result without changing any gate. With only local knowledge during Verify and Archive, report local blockers without asserting acceptance or integration.

## Task 2: Skill authoring and pilot

- [ ] Native and legacy task cards lead with observable behavior, the first executable verification, and `**Blocked by:** none` or `Task N, Task M`. An infrastructure-only task states which user-visible behavior it enables. Resource sharing is a human/executor check, not an inferred independence proof.
- [ ] Route only raw requests to triage; generated spec/task Issues retain their normal ownership, evidence and authority. `ready-for-agent` is not a phase gate or authorization. Add an installed reference and point resume entry to `handoff`.
- [ ] Verify full Go/Vet and installed CLI smokes, targeted passive-projection tests, review and both hosts' installation. Attempt a controlled baseline-vs-new host pilot using synthetic data and record actual authorization turns, time to first qualifying behavior check, and repeated task runs. Report blocked/not-measured metrics rather than substituting synthetic CLI probes for a live host run.
