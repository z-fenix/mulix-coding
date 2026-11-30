---
name: mulix-verify
description: Use when the active change is in the verify phase, or archive evidence is stale before archiving.
---

# Verify phase

**REQUIRED SUB-SKILL:** `verification-before-completion` governs claims.

Run `mulix state show`. If it reports `workflow: v1`, follow
[the v1 verify phase](references/v1.md) instead. The rest of this skill is v2.

Read the spec, the approved task files, the owning ledger and
`.mulix/memory/constitution.md`. When the constitution names an additional
gate, run its procedure, record input identities and actual results in the
report, and list unresolved required gates under `blocking`.

## Review once, on two axes

Build ran task reviews only; this is the change's one whole-change review.

1. Run `mulix review --dry-run` for the current subject and keep its token.
2. Invoke `two-axis-review` with the branch's recorded starting commit as the
   fixed point, so it reviews `<base>...HEAD`, and the spec plus task files as
   the spec source. If approved delivery content is still uncommitted, build
   the scoped `review-package --worktree` described in `executing-plans` and
   review that; a filtered or commit-only package cannot approve a dirty
   candidate. Stop if the scope is unclear or packaging refuses the checkout.
3. Run each axis in a fresh subagent; on a host without subagents, run them
   one after the other here. Standards checks the repository's documented
   standards. Spec checks every AC/TC against the Acceptance Baseline &
   Scope, boundaries, errors and integration behavior, and whether each build
   ruling still holds.
4. Address blocking findings and review the changed content again.
5. Record the actual verdict in exactly one fence in `report_path`:

   ```mulix-review
   reviewer: both review session references
   result: approved
   axes:
     standards: approved
     spec: approved
   blocking: []
   ```

   Then run `mulix review --expect TOKEN`. A record without both axes approved
   is refused. If the token no longer matches, review the changed subject
   instead of blessing the new token. Reuse an approval only when just the
   commit ID changed; changed content or acceptance needs a new review.

## Run the full suite

Check `.mulix/quality.yaml` against the real test surface: every required
unit, integration and final-artifact suite must be declared (see
`.mulix/templates/quality-template.md`). Then run `mulix verify`. It executes
every configured suite, including all task and final-only Karate entries,
checks the exact mapped cases and appends summaries to the report. Missing,
all-skipped or malformed results fail closed; review unmapped skips and
manual checks explicitly. Manual `verify_result=pass`, old logs and
handwritten RED/GREEN are not receipts.

## Advance

On success run `mulix guard verify-pass` and
`mulix state transition verify-pass` with the current receipt and unchanged
report; archive then waits for `archive_confirmation`. A sync failure is not
a test result: resolve tracker drift through the confirmed sync first. If
verification fails, explain the failing behavior and its task, then
`mulix state transition verify-fail` for recovery in build; report repeated
failures instead of looping.

Source, tests, policy, spec, plan, Git revision or report edits stale the
final evidence. If finishing changes inputs after verify-pass, run
`mulix verify` again in archive; a failed revalidation returns to build with
`verify-fail`. Implementation feedback while waiting to merge follows
`mulix-archive`'s return path. Runner output stays in the context's scratch
`verification/` directory; keep requirement checks in the report.
