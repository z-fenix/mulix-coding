# Amend the same delivery change

The [shared rules](shared-rules.md) apply: tokens, drift and authorization work here as everywhere.

Use this when an **unarchived, not yet integrated** change needs a revision to approved inputs and its delivery goal still holds. A new goal or a completed delivery needs a new change. For implementation-only feedback, use the existing Build return; do not record a test failure to reopen work.

1. Identify the earliest affected decision. Return to `specify` for an acceptance, requirement or design change; `tasks` for execution order, dependencies or test mapping within the approved scope. Every amendment withdraws the delivery confirmation. From specify a change without published Issues or task cards may again leave by `single-task`; any other is planned in tasks.
2. Run `mulix amend PHASE --reason "..." --dry-run`. It lists what is reopened, what must be confirmed or run again, and which finished tasks stay finished. Use `--from-task N` only if every earlier task and all its dependencies are unaffected; those keep their commits. If that cannot be shown, every task is open again. A single-task change has no task prefix: `mulix amend tasks` plans it as several tasks. Give the behavior already written tasks of its own, and record each with the commit that built it: `mulix task done N --commit REV`.
3. Run it with the same phase, reason and task bound and `--expect TOKEN`. It only moves the change back: it never edits a spec or Issue, runs tests or publishes. The human decides once, on the revised texts, not on this step.
4. Follow the normal phase skills from that point, up to a new delivery confirmation of the revised spec and cards; say what changed since the last one. Preserve existing task identities, filenames and Issue bindings unless an explicit structural amendment changes the active set. A published text is revised as [remote tasks](../../mulix-tasks/references/remote.md#revise-a-published-text) describes.
5. Resume from `mulix handoff`. Build each task it lists as open test-first against the revised plan and record its new commit; where the work already in the branch still satisfies the task, check it against the revised card and record the commit that holds it. Obtain a current content-bound whole-change approval and a fresh `mulix verify` before preparing integration again.

## Structural task-set amendment

Use `mulix amend tasks --task-order 1,new,2 --reason "..." --dry-run` to propose a list of existing active IDs and one `new` for each new task. If both the spec and the task set need revision, amend to specify first, revise the spec, leave by `spec-complete`, then run the structural amendment in Tasks before editing the task files; one confirmation covers both.

`Task N` remains an identity, not a position. Omitting an ID retires it; split or merge by retiring the replaced IDs and allocating new ones. Explain the relation in the reason. Review the exact resulting order, new IDs, retirements and retained prefix before using the same arguments with `--expect TOKEN`. Use `--from-task N` to invalidate an earlier part of the prefix when its dependencies change.

Keep surviving filenames and bindings. Preserve retired documents as history. Author only the approved active set. On a remote tracker the amendment itself writes no Issue: after the new confirmation `mulix tracker publish` creates the new tasks', reopens the closed one of a task to be built again and closes the retired ones' as not planned. While the plan is still in Tasks, replace its confirmed order to withdraw an unpublished slot without creating an Issue. Its ID remains retired. Reconcile any uncertain create before another structural change; never retry it by making an alternate Issue.
