---
name: mulix-tasks
description: Use when the active change is in the tasks phase, to break its spec into tasks and have both confirmed before any code is written.
---

# Tasks phase

Break the spec into a set of **tickets**: tracer-bullet vertical slices, each declaring the tickets that **block** it. A ticket is one mulix **task**, and its card is the task Issue. The [shared rules](../mulix-using/references/shared-rules.md) apply throughout.

### 1. Gather context

Work from the spec at `spec_path`, whose Implementation and Testing Decisions are the design, `.mulix/memory/constitution.md` and `.mulix/quality.yaml` (with any `.mulix/quality.d/*.yaml`). Stay inside the spec's scope. If slicing shows the spec wrong or incomplete, correct `spec.md` now; an amendment that returned here from a later phase goes back to specify for that instead.

### 2. Explore the codebase (optional)

If you have not already explored the codebase, do so to understand the current state of the code. Ticket titles and descriptions should use the project's domain glossary vocabulary, and respect ADRs in the area you're touching.

Look for opportunities to prefactor the code to make the implementation easier. "Make the change easy, then make the easy change."

### 3. Draft vertical slices

Break the work into **tracer bullet** tickets.

<vertical-slice-rules>

- Each slice cuts a narrow but COMPLETE path through every layer (schema, API, UI, tests): vertical, NOT a horizontal slice of one layer
- A completed slice is demoable or verifiable on its own
- Each slice is sized to fit in a single fresh context window
- Any prefactoring should be done first
- No ticket only checks: a behavior's tests belong to the ticket that builds it, and the change's acceptance runs in verify
- An enabling-only ticket names the behavior and the ticket it unlocks

</vertical-slice-rules>

Give each ticket its **blocking edges**: the other tickets that must complete before it can start. A ticket with no blockers can start immediately. Name shared files, ports, data and fixtures too: build runs unblocked tickets in parallel only when they share none.

**Wide refactors are the exception to vertical slicing.** A **wide refactor** is one mechanical change (rename a column, retype a shared symbol) whose **blast radius** fans across the whole codebase, so a single edit breaks thousands of call sites at once and no vertical slice can land green. Don't force it into a tracer bullet; sequence it as **expand–contract**. First expand: add the new form beside the old so nothing breaks. Then migrate the call sites over in batches sized by blast radius (per package, per directory), each batch its own ticket blocked by the expand, keeping CI green batch to batch because the old form still exists. Finally contract: delete the old form once no caller remains, in a ticket blocked by every migrate batch. When even the batches can't stay green alone, keep the sequence: they share the change's branch, each batch's card names the tests that stay red after it, and green is promised only once the last one is in.

### 4. Write the cards

Copy `.mulix/templates/issue-task-template.md` to one `NN-short-name.md` per ticket in the pinned `tasks_dir`, numbered from `01` in dependency order (blockers first), and fill it as the template below says. The number is the task's identity: after a structural amendment follow the `task_order` of `mulix state show` without renumbering.

Then check the breakdown yourself, and correct it until every answer is yes:

- Is the granularity right? (neither too coarse nor too fine)
- Are the blocking edges correct: does each ticket only depend on tickets that genuinely gate it?
- Do the tickets together deliver every AC, each with executable checks?
- Does the spec's Testing Decisions name every seam the tickets use? Name one that it lacks in the breakdown.

### 5. Confirm the delivery

Present the exact spec and the breakdown together, the breakdown as a numbered list. For each ticket, show:

- **Title**: the card's H1
- **Blocked by**: which other tickets (if any) must complete first
- **What it delivers**: the end-to-end behaviour this ticket makes work

Ask one question, the [delivery confirmation](../mulix-using/references/shared-rules.md#what-waits-for-the-human). On the human's clear yes:

```sh
mulix approve
mulix tracker publish    # GitHub or GitLab tracker only
mulix state transition tasks-complete
```

- A correction goes into the files first, then the question again: `mulix approve` covers the texts exactly as they are.
- On a remote tracker those files become the Issues, blockers first: [remote tasks](references/remote.md).
- **More than six tasks:** say so with the breakdown and propose splitting off the ones that can merge on their own as a later change. A yes narrows the spec first.

The guard checks the confirmation, every card's title and sections, the quoted criteria and their coverage, and the blocker titles; on a remote tracker every task must also be bound and current. Revising a confirmed plan is an amendment.

<issue-template>

# <area>: <behavior>, a statement of what holds once the ticket lands, unique in the plan and without its number

## What to build

The end-to-end behaviour this ticket makes work, from the user's perspective, not layer-by-layer implementation. When needed, the seam its tests drive, module-level interfaces and shared resources; no test cases.

## Acceptance criteria

- [ ] AC-NNN <the spec's text for this criterion, quoted exactly>

## Blocked by

- <the exact H1 of one blocking ticket>

One such line per blocker, or only `None (can start immediately)`.

</issue-template>

mulix adds `## Parent` when publishing. Avoid specific file paths or code snippets: they go stale fast. Exception: if a prototype produced a snippet that encodes a decision more precisely than prose can (state machine, reducer, schema, type shape), inline it and note briefly that it came from a prototype. Trim to the decision-rich parts, not a working demo, just the important bits.
