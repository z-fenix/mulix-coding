---
name: mulix-verify
description: Use when the active change is in the verify phase, or archive evidence is stale before archiving.
---

# Verify phase

The [shared rules](../mulix-using/references/shared-rules.md) apply throughout
(including [evidence before claims](../mulix-using/references/shared-rules.md#evidence-before-claims)).

Read the spec, the approved task files and `.mulix/memory/constitution.md`,
then run `mulix handoff`: once the change was reviewed, this is a re-review.

## Map the acceptance criteria

Check `.mulix/quality.yaml` and `.mulix/quality.d/` against the real tests:
every required unit, integration and final-artifact suite must be declared (see
`.mulix/templates/quality-template.md`). When the constitution names an
additional gate, run its procedure and record its inputs and actual results.

Write the acceptance mapping in `report_path`: under `## Acceptance mapping`,
one ``- AC-001: `suite` `test identity` `` line per acceptance criterion, `; `
between tests. Map any test a suite runs; copy its identity from the suite's own
output. Run `mulix handoff` again: the mapping is ready when no `report:` note is
left. No suite runs before the review.

## Review once, on two axes

1. Leave the delivery unchanged from here until step 5 records the verdict.
2. Invoke `two-axis-review` with the branch's recorded starting commit as the
   fixed point and the spec plus task files as the spec source. It reviews all
   changes since, uncommitted and untracked files included. If they hold work
   outside this change, stop and ask; never stage, commit, stash or switch.
3. Give each axis a fresh subagent that reviews directly: its own axis, no
   `two-axis-review` call, no further agents. Without subagents, run the axes
   one after the other here. Spec gets the mapping as `mulix handoff` lists it
   and judges what the runner cannot. It opens **every** mapped test: does it
   assert its AC, and would it fail without the behavior? It looks for missing,
   wrong or extra behavior, and whether each `Ruling:` line in the change's
   commits holds.
   **Re-review:** run the Spec axis alone, on the handoff's `re-review` files
   since the revision it names, with every blocking finding of the round before,
   Standards ones too, or a red final run's failing suites. It reviews only that
   increment and [states each finding's result](references/review-verdict.md#a-re-review).
4. Classify each finding after you open its citation:
   [review verdict](references/review-verdict.md). Edit `report_path`
   only inside the `mulix-review` fence; any other edit makes an existing final run stale.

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
  `did not finish`: [no test failed](references/runs.md), so run it again.
  `preflight failed: suite …`: only a human may [owe it](references/owed.md).
- **Blocked:** `mulix state transition verify-fail`; build fixes every listed
  finding in one batch, then this phase re-reviews.
- **Blocked again on a re-review:** mulix stops here. Only a human may choose
  [how it goes on](references/review-verdict.md#waivers-and-the-second-round).

A sync failure is not a test result. After verify-pass, an edit or new revision
needs `mulix verify` again (red: `verify-fail`); feedback follows `mulix-archive`.
