---
name: mulix-verify
description: Use when the active change is in the verify phase, or archive evidence is stale before archiving.
---

# Verify phase

**REQUIRED SUB-SKILL:** `verification-before-completion` governs claims.

Read the spec, the approved task files, the owning ledger and
`.mulix/memory/constitution.md`, then run `mulix handoff`: a blocked review
it lists makes this a re-review.

## Test first

Check `.mulix/quality.yaml` against the real test surface: every required
unit, integration and final-artifact suite must be declared (see
`.mulix/templates/quality-template.md`). When the constitution names an
additional gate, run its procedure and record input identities and actual
results in the report; an unresolved required gate is a blocking finding.

Write the acceptance mapping in `report_path` first: under `## Acceptance
mapping`, one ``- AC-001: `suite` `test identity` `` line per acceptance
criterion, `; ` between tests. Map tests the task receipts registered, or
final-only Karate scenarios. Then run `mulix verify`: it executes every
configured suite, judges each AC by its mapped tests and appends the results.
An unmapped AC, or one with no passing mapped test, fails it; editing the
mapping afterwards stales the receipt. Old logs and handwritten results are
not receipts. A red run goes straight to `mulix state transition
verify-fail`: explain the failing behavior and its task, and review nothing.

## Review once, on two axes

1. Run `mulix review --dry-run` for the current subject and keep its token.
2. Invoke `two-axis-review` with the branch's recorded starting commit as the
   fixed point and the spec plus task files as the spec source. It reviews
   every change since that commit, uncommitted and untracked files included.
   If that diff holds work outside this change, stop and ask; never stage,
   commit, stash or switch branches to narrow it.
3. Give each axis a fresh subagent that reviews directly: its own axis, no
   `two-axis-review` call, no further agents. Without subagents, run the axes
   one after the other here. Standards checks the documented standards. Spec
   gets the acceptance results `mulix verify` appended and judges what the
   runner cannot: whether each test asserts its AC, missing or wrong behavior,
   behavior beyond the spec, and whether each build ruling holds.
   **Re-review:** give both axes the handoff's blocking findings and the diff
   since its revision; they confirm each finding resolved and review only
   that increment.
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
5. Run `mulix review --expect TOKEN`. It records `result: approved` or
   `result: blocked` against the reviewed content. If the token no longer
   matches, review the changed subject instead of blessing the new token.

## Advance

- **Approved:** `mulix guard verify-pass`, then `mulix state transition
  verify-pass`; archive waits for `archive_confirmation`.
- **Blocked:** `mulix state transition verify-fail`; build fixes every listed
  finding in one batch, then this phase re-reviews.
- **Blocked again on a re-review:** stop and report the findings. The human
  chooses another fix round, a waiver, or an amendment.

A sync failure is not a test result: resolve tracker drift through the
confirmed sync first. Source, tests, policy, spec, plan or Git revision
edits after verify-pass need `mulix verify` again in archive, and
`verify-fail` if it fails; feedback while waiting to merge follows
`mulix-archive`'s return path. Runner output stays in the context's scratch
`verification/` directory; keep requirement checks in the report.
