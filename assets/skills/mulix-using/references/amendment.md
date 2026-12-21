# Amend the same delivery change

The [shared rules](shared-rules.md) apply: tokens, drift and authorization work here as everywhere.

Use this when an **unarchived, not yet integrated** change needs a revision to approved inputs and its delivery goal still holds. A new goal or a completed delivery needs a new change. For implementation-only feedback, use the existing Build return; do not record a test failure to reopen work.

1. Identify the earliest affected decision. Return to `specify` for an acceptance or requirement change; `design` for a changed design within the same requirements; `tasks` for execution order, dependencies or test mapping within the approved scope. A return to specify withdraws the spec confirmation and keeps the design track, and a bounded change amended to design becomes architectural, because the track only moves up. A light change can return only to `specify`, and leaves it as bounded or architectural: [upgrade](light.md#upgrade).
2. Run `mulix amend PHASE --reason "..." --dry-run`. Present what will change, what needs approval or reruns, and which evidence remains eligible. Use `--from-task N` only if every earlier task and all its dependencies are unaffected. If that cannot be shown, requalify every task. A single-task change has no task prefix: `mulix amend tasks` plans its tasks again from Task 1.
3. After explicit confirmation, use the same phase, reason and task bound with `--expect TOKEN`. This operation never edits a spec or Issue, runs tests, or authorizes Git actions.
4. Follow the normal phase skills from that point. Preserve existing task identities, filenames and Issue bindings unless an explicit structural amendment changes the active set. For a bound artifact, show the exact new Issue body, edit that Issue only with authorization, and apply the reviewed snapshot to the same slot. Keep earlier unaffected approvals and receipts only within their verified inputs.
5. Resume using actual evidence. A retired receipt stays in history, not in the current ledger check. Retake an affected task's real RED/GREEN or reasoned CHECK on the correct baseline; stop if you cannot safely establish that baseline. Obtain a current content-bound whole-change approval and a fresh `mulix verify` before preparing integration again.

## Structural task-set amendment

Use `mulix amend tasks --task-order 1,new,2 --reason "..." --dry-run` to propose a list of existing active IDs and one `new` for each new task. If both requirements/design and the task set need revision, confirm the earlier amendment first, advance through the affected approvals, then confirm the structural amendment in Tasks before editing the task files.

`Task N` remains an identity, not a position. Omitting an ID retires it; split or merge by retiring the replaced IDs and allocating new ones. Explain the relation in the reason. Review the exact resulting order, new IDs, retirements and eligible retained prefix before using the same arguments with `--expect TOKEN`. Use `--from-task N` to invalidate an earlier part of the prefix when its dependencies change.

Keep surviving filenames and bindings. In native layout, preserve retired documents and the old ledger as history. Author only the approved active set. On a remote tracker, never infer permission to create, change or close Issues from the amendment itself. Publish new drafts only through the authorized preview/expect flow. The same flow closes retired tasks' Issues as not planned. While the plan is still in Tasks, replace its confirmed order to withdraw an unpublished slot without creating an Issue. Its ID remains retired. Reconcile any uncertain create before another structural change; never retry it by making an alternate Issue.
