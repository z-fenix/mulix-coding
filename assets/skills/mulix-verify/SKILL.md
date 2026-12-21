---
name: mulix-verify
description: Use when the active change is in the verify phase, or archive evidence is stale before archiving.
---

# Verify phase

The [shared rules](../mulix-using/references/shared-rules.md) apply throughout
(including [evidence before claims](../mulix-using/references/shared-rules.md#evidence-before-claims)).

Read the spec, the approved task files, the owning ledger and
`.mulix/memory/constitution.md`, then run `mulix handoff`: a blocked review
it lists makes this a re-review. A change with `light: true` has no task
receipts and may have to stop and upgrade: follow
[light changes](../mulix-using/references/light.md#verify) along with this page.

## Map the acceptance criteria

Check `.mulix/quality.yaml` and `.mulix/quality.d/` against the real tests:
every required unit, integration and final-artifact suite must be declared (see
`.mulix/templates/quality-template.md`). When the constitution names an
additional gate, run its procedure and record its inputs and actual results.

Write the acceptance mapping in `report_path`: under `## Acceptance mapping`,
one ``- AC-001: `suite` `test identity` `` line per acceptance criterion, `; `
between tests. Map any test a suite runs; copy its identity from a receipt or
the suite's own output. Run `mulix handoff` again: it lists the mapping, marks
each test no task registered, and lists the tasks closed by CHECK. The mapping
is ready when no `report:` note is left. No suite runs before the review, except
for a [plan that declares its tests](references/runs.md).

## Review once, on two axes

1. Leave the delivery unchanged from here until step 5 records the verdict.
2. Invoke `two-axis-review` with the branch's recorded starting commit as the
   fixed point and the spec plus task files as the spec source. It reviews all
   changes since, uncommitted and untracked files included. If they hold work
   outside this change, stop and ask; never stage, commit, stash or switch.
3. Give each axis a fresh subagent that reviews directly: its own axis, no
   `two-axis-review` call, no further agents. Without subagents, run the axes
   one after the other here. Spec gets the mapping and the CHECK tasks as
   `mulix handoff` lists them, and judges what the runner cannot: whether each
   test asserts its AC, above all one marked `not registered by a task`;
   missing, wrong or extra behavior; whether each CHECK reason and ledger
   ruling holds.
   **Re-review:** give both axes the handoff's blocking findings, or a red
   final run's failing suites, and the diff since the revision that block or
   run recorded; they confirm each resolved and review only that increment.
4. Classify each finding after you open its citation:
   [review verdict](references/review-verdict.md). Edit `report_path`
   only inside the `mulix-review` fence; any other edit stales the receipt.

   ```mulix-review
   reviewer: both review session references
   result: approved
   axes:
     standards: approved
     spec: approved
   blocking: []
   deferred: []
   ```
5. Run `mulix review`, for `result: blocked` too. If the delivery changed
   since the review, review the change instead of recording.

## Advance

- **Approved:** After an approved review, run `mulix verify` once: every
  suite, in its scope, and every mapped test. Green: `mulix state transition
  verify-pass`. Red: [record the cause](references/runs.md), then correct a
  wrong mapped name and run again, or `verify-fail`; once fixed, re-review that
  increment first. If only tests the change did not break are red, [take the
  baseline record, then ask](references/waivers.md): only a human may waive one.
  `preflight failed: suite …`: only a human may [owe it](references/owed.md).
- **Blocked:** `mulix state transition verify-fail`; build fixes every listed
  finding in one batch, then this phase re-reviews.
- **Blocked again on a re-review:** mulix stops here. Only a human may choose
  [how it goes on](references/review-verdict.md#waivers-and-the-second-round).

A sync failure is not a test result. After verify-pass, an edit or new revision
needs `mulix verify` again (red: `verify-fail`); feedback follows `mulix-archive`.
