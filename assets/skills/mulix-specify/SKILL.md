---
name: mulix-specify
description: Use when the active change is in the specify phase, to settle the open questions and write the spec, design included, before any code.
---

# Specify phase

Ask first, then write. The [shared rules](../mulix-using/references/shared-rules.md) apply throughout.

## Ask until nothing material is open

Call the Skill tool twice, for "grilling" and "domain-modeling", before you write anything. An empty request is not a feature: ask for one.

- **Look facts up yourself:** `docs/agents/domain.md` with the glossary and ADRs it points to, `.mulix/memory/constitution.md` and the code. Ask the human only for decisions.
- **Reproduce a reported defect first.** Run the observable behavior, or for a hard bug follow `diagnosing-bugs` through its feedback loop only. Its scripts go under `verification/` in `mulix context show --field scratch-dir`, never into the project. Its actual result goes in the Problem Statement and the expected one becomes an AC; ask only what the reproduction leaves open.
- **Ask only about the product:** its behavior, scope, acceptance and test seams, where the code, an ADR or a convention leaves it open. Stop when none is; use stated defaults for the rest.
- **Decide Mulix's own bookkeeping yourself; never ask it as a question:** the number of tasks, glossary and ADR edits, docs the change makes stale. List each with its reason under Assumptions, where the human can overrule it.
- **Settle the design here too.** Call `codebase-design` when the change adds or reshapes a module's interface.
- **Write glossary terms and ADRs down as they settle.** The hook permits the registered domain files in this phase.
- **Size the change to merge in five or six tasks.** For a larger request, propose as a scope question which part ships first as its own change.
- **A request over two repositories** gets one change in each, one round of questions and one confirmation of both specs.

The confirmation that `grilling` ends with is the delivery confirmation below: write the spec first.

## Write the spec

Take the current conversation context and codebase understanding and produce a spec. Do NOT interview the user again; just synthesize what you already know.

1. Explore the repo to understand the current state of the codebase, if you haven't already. Use the project's domain glossary vocabulary throughout the spec, and respect any ADRs in the area you're touching.

2. Sketch out the seams at which you're going to test the feature. Existing seams should be preferred to new ones. Use the highest seam possible. If new seams are needed, propose them at the highest point you can. The fewer seams across the codebase, the better - the ideal number is one.

The human agrees these seams together with the spec.

3. Write the spec at the pinned `spec_path` on `.mulix/templates/spec-template.md` (or the file `mulix preset resolve spec-template` names), keeping its `##` sections in order; the template below says what goes in each. The file is the spec Issue: no HTML comments, local paths or record of the questions; the glossary's terms, the project's language.

<spec-template>

# Spec: the result the user gets, not the work

## Problem Statement

The problem that the user is facing, from the user's perspective.

## Solution

The solution to the problem, from the user's perspective.

## User Stories

A numbered list of user stories, as many as the change needs: one to three when a single task delivers it. Each user story should be in the format of:

1. As an <actor>, I want a <feature>, so that <benefit>

<user-story-example>
1. As a mobile bank customer, I want to see balance on my accounts, so that I can make better informed decisions about my spending
</user-story-example>

## Acceptance criteria

The observable results that prove the stories. Every user story needs one, and none says "matches the implementation". Each in the format of:

- **AC-001** (US 1) <observable result>

## Implementation Decisions

A list of implementation decisions that were made. This can include:

- The modules that will be built/modified
- The interfaces of those modules that will be modified
- Technical clarifications from the developer
- Architectural decisions
- Schema changes
- API contracts
- Specific interactions
- Failure handling, any migration, and the ADRs behind a decision

Do NOT include specific file paths or code snippets. They may end up being outdated very quickly.

Exception: if a prototype produced a snippet that encodes a decision more precisely than prose can (state machine, reducer, schema, type shape), inline it within the relevant decision and note briefly that it came from a prototype. Trim to the decision-rich parts, not a working demo, just the important bits.

## Testing Decisions

A list of testing decisions that were made. Include:

- A description of what makes a good test (only test external behavior, not implementation details)
- The agreed seams, and what each catches and misses
- Prior art for the tests (i.e. similar types of tests in the codebase)

## Out of Scope

A description of the things that are out of scope for this spec.

## Further Notes

Open gates and their owners, then `### Assumptions`: each decision you made on the human's behalf and its reason.

</spec-template>

## Leave

Count the tasks: one when a single fresh context can build and test the whole change, several otherwise.

- **One task:** the spec is Task 1, with no task card and no Issue. Present the exact spec and ask for the [delivery confirmation](../mulix-using/references/shared-rules.md#what-waits-for-the-human). On the human's clear yes:

  ```sh
  mulix approve
  mulix state transition single-task
  ```

- **Several tasks:** ask nothing yet. The spec is confirmed once, together with its tasks:

  ```sh
  mulix state transition spec-complete
  ```

The guards check the spec's form, not whether it is complete and valuable.
