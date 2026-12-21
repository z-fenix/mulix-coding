---
name: mulix-verify
description: Use when the active change is in the verify phase, or archive evidence is stale before archiving.
---

# Verify phase

The [shared rules](../mulix-using/references/shared-rules.md) apply throughout
(including [evidence before claims](../mulix-using/references/shared-rules.md#evidence-before-claims)).

Read the spec, the approved task files, the owning ledger and
`.mulix/memory/constitution.md`, then run `mulix handoff`: a blocked review
it lists makes this a re-review.

## Named tests first

Check `.mulix/quality.yaml` and `.mulix/quality.d/` against the real tests:
every required unit, integration and final-artifact suite must be declared (see
`.mulix/templates/quality-template.md`). When the constitution names an
additional gate, run its procedure and record input identities and actual
results in the report; an unresolved required gate is a blocking finding.

Write the acceptance mapping in `report_path` first: under `## Acceptance
mapping`, one ``- AC-001: `suite` `test identity` `` line per acceptance
criterion, `; ` between tests. Map any test a suite runs, by the identity it
reports. Then run `mulix verify --named`: it runs only the change's tests and
judges each AC by its mapped tests; an unmapped AC, or one with no passing
mapped test, fails it. Unless only a mapped name was wrong
([runs](references/runs.md), also for preflight errors, declared tests and
retries), a red run goes to `mulix state transition verify-fail`: explain the
failing behavior and its task, and review nothing.

## Review once, on two axes

1. Leave the delivery unchanged from here until step 5 records the verdict.
2. Invoke `two-axis-review` with the branch's recorded starting commit as the
   fixed point and the spec plus task files as the spec source. It reviews all
   changes since, uncommitted and untracked files included. If they hold work
   outside this change, stop and ask; never stage, commit, stash or switch.
3. Give each axis a fresh subagent that reviews directly: its own axis, no
   `two-axis-review` call, no further agents. Without subagents, run the axes
   one after the other here. Standards checks the documented standards. Spec
   gets the acceptance results the named run wrote and the tasks it lists as
   closed by CHECK, and judges what the runner cannot: whether each test
   asserts its AC, above all one marked `not registered by a task`; missing,
   wrong or extra behavior; whether each CHECK reason and ledger ruling holds.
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
5. Run `mulix review`. It records the report's `result: approved` or
   `result: blocked` against the current content. If the delivery changed
   since the review, review the change instead of recording.

## Advance

- **Approved:** After an approved review, run `mulix verify` once: every
  suite, in its scope. Green: `mulix state transition verify-pass`. Red:
  [record the cause](references/runs.md), then `verify-fail`; once fixed, repeat
  from the named run. If only tests the change did not break are red, [take the
  baseline record, then ask](references/waivers.md): only a human may waive one.
- **Blocked:** `mulix state transition verify-fail`; build fixes every listed
  finding in one batch, then this phase re-reviews.
- **Blocked again on a re-review:** mulix stops here. Only a human may choose
  [how it goes on](references/review-verdict.md#waivers-and-the-second-round).

A sync failure is not a test result. After verify-pass, an edit or new revision
needs `mulix verify` again (red: `verify-fail`); feedback follows `mulix-archive`.
