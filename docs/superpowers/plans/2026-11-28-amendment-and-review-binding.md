# Same-change Amendment and Review Binding (2A) Implementation Plan

> **History.** Written under an earlier flow, as a record of that time. The current flow is [ADR 0018](../../adr/0018-one-flow-on-matts-skills.md).

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans or superpowers:subagent-driven-development. Do not commit without authorization.

**Goal:** Resume the same unarchived delivery at its earliest affected phase, and qualify only content actually reviewed and a version actually tested.

**Architecture:** Keep the seven phases and current Issue authority. Add two CLI-owned, preview/confirm operations: `mulix review` seals the current review subject, and `mulix amend` records an authorized backward transition and its impact. The existing guard and locked state update enforce both.

**Tech Stack:** Go, the current Cobra CLI/YAML state, Git fixture repositories, and Markdown skills for both hosts.

**Spec:** [ADR 0001](https://github.com/z-fenix/mulix-coding/blob/19cee27/docs/adr/0001-separate-exploration-from-delivery.md), [ADR 0002](../../adr/0002-tracker-and-acceptance-evidence.md), and [delivery workflow specification](../../specs/adr-0001-delivery-workflow.md). This batch keeps task identities, paths and Issue bindings; task add/remove/split/rebinding belong to 2B.

## Global Constraints

- Preserve first-batch patches and unrelated YAML work. No real Git or remote mutations in tests. Do not rewrite archived changes, change the delivery goal/target or add a phase.
- Reuse the current review fence as a verdict, not evidence. SHA changes alone do not invalidate reviewed contents; normal verification still runs against its current version. Existing unarchived changes without a content-bound approval need a real review before passing Verify/Archive.
- A `--dry-run` reads only. Apply must check the same change, state and input version under its lock. It never approves external Issue edits, Git operations or acceptance.

## Review Focus

- Staged removal, untracked deliverable files, mode and acceptance changes, same-content commit, report-only receipt appends, stale or replayed preview.
- Early versus late phase, remote snapshots offline or changed, already merged/archived, stale running test, task set edited or Issue slot renamed during a revision.
- A native earlier task may retain its receipt only through an exact pinned contract and unchanged spec/policy, task/potential predecessor inputs and mapped tests; legacy combined-plan edits have no provable per-task isolation. Old receipts stay immutable.

## Task 1: Bind final review to contents

- [ ] RED: `TestReviewApprovalSeparatesContentFromGitRevision` shows a legacy report alone cannot pass; a review on a dirty tree survives staging/committing identical bytes (including a deletion) while the test receipt becomes stale. `TestReviewApprovalCannotBeReplacedByRerunningTests` rejects outdated reviews or preview tokens after source changes.
- [ ] GREEN: `internal/quality/review.go` builds a revision-free subject from content, scope and test sources; `internal/cliutil/review_cmd.go` accepts `review --dry-run` or `review --expect TOKEN` in Verify/unarchived Archive, after actual review and an approved report verdict. `flow.State` persists current and past review records. `verify-pass`, integration preparation and archive require both kinds of evidence. Review does not run tests or authorize commits.
- [ ] Verify with focused CLI/quality tests and adapt positive fixture flows to explicitly seal their synthetic approvals.

## Task 2: Amend an existing same-goal change

- [ ] RED: CLI tests show confirmed `amend tasks` keeps change ID, approved design and target; rejects stale preview, unsupported phase, changed task inventory and remote drift; invalidates final/revised evidence without a failed-test count. Clarify-only changes cannot replace acceptance criteria.
- [ ] GREEN: `mulix amend <specify|clarify|design|tasks> --reason TEXT --dry-run|--expect TOKEN` moves a current unarchived change to the requested earlier phase with an immutable audit entry. For Tasks optionally declare `--from-task N` (default 1) when earlier native tasks are confirmed independent of changed later tasks. Keep the same task files/numbers and remote bindings; recheck protected prefix, version, and snapshots before leaving Tasks. Retire affected attempts, review and integration readiness; only carry unchanged native receipt IDs through the exact new contract. Other task-set changes are rejected for 2B.
- [ ] Verify state, guard, tracker, review and real-receipt fixtures. Update skills, `README` and smoke scripts, then test the built CLI, both hosts' installation and independent review. Report any real-host or release checks not run.
