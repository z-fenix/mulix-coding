# Stable task identity and task-set amendments (2B) Implementation Plan

> **History.** Written under an earlier flow, as a record of that time. The current flow is [ADR 0018](../../adr/0018-one-flow-on-matts-skills.md).

> **For agentic workers:** Use `superpowers:executing-plans` or `superpowers:subagent-driven-development`. No commit, push or remote mutation without explicit authorization.

**Goal:** Add, split, merge, withdraw or reorder tasks inside the same unintegrated change without transferring an old Issue or receipt to a new task.

**Architecture:** `Task N` remains an immutable numeric ID in paths, headings, cases, CLI selectors, Issue markers and receipt records. A confirmed `mulix amend tasks --task-order ...` stores a separate ordered active list and retired history. This uses the same amendment token, phase locks, immutable tracker binding, and review/test gates as 2A.

**Tech stack:** Go, Cobra, YAML, existing GitHub/GitLab adapters, native/legacy Markdown plans and SDD ledgers.

**Spec:** [ADR 0001](https://github.com/z-fenix/mulix-coding/blob/19cee27/docs/adr/0001-separate-exploration-from-delivery.md), [ADR 0002](../../adr/0002-tracker-and-acceptance-evidence.md), and the approved 2B scope. Overlapping 2A work in the checkout is the baseline, not a commit to rewrite.

## Task 1: Approve order and reserve stable IDs

- [ ] RED: `TestTaskSetAmendmentKeepsIDsAndRetiresReplacedReceipts` uses real earlier task runs and a structural revision. Preview has no side effects; confirm allocates fresh IDs; earlier proven work can be retained; retired scope and unapproved files cannot execute. Legacy combined plans use the approved heading/matrix order and retain no per-task proof across structural edits.
- [ ] GREEN: `internal/quality/task_set.go` projects ordered native inputs, guards active/retired identities and confirms the shape of both layouts. `internal/cliutil/amendment_cmd.go` accepts CSV with active IDs and `new` placeholders, derives monotonically fresh IDs above all past ones, and pins exact impact/order in the preview token. Keep a verified unchanged dependency prefix only; restate or lower the intended prefix when an earlier dependency is affected. Precisely store retired document metadata, the reason, bindings and retired receipts. No automatic file deletion or Issue closure.

## Task 2: Preserve tracker checkpoints and enforce active scope

- [ ] RED: `TestTaskSetPublicationRecoversFreshSlotsWithoutReplacingBindings` demotes an old bound slot into history, keeps a survivor with its original identity and path, simulates an interrupted new Issue creation on each provider, reconciles without another POST, and checks gates against the exact active set rather than all historical slots.
- [ ] GREEN: keep historical `.Tracker.Issues` entries immutable. Publication preflight and checkpoints require approved active drafts/new markers, recover pending creates before another structural revision, and exclude retired slots from forward sync and normal apply/close. Check matched issue IDs and pinned surviving files. Keep native retired snapshots read-only; exclude retired Karate task entries from new runs without weakening tests for active and final entries.

## Task 3: Verify and document

- [ ] Document Task ID vs position, `--task-order 1,new,2`, split/merge as retiring old IDs and allocating new ones, separate remote authorization, and how existing work is recovered. Run focused Go end-to-end tests, full Go tests and Vet, both installed CLI smokes, and an independent review. Never launch 3 or a live write to a tracker during this batch.
