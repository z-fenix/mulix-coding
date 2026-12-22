---
name: mulix-specify
description: Use when the active change is in the specify phase, to settle the open questions and write the spec, design included, before any code.
---

# Specify phase

Ask first, then write. The [shared rules](../mulix-using/references/shared-rules.md)
apply throughout.

## Ask until nothing material is open

**REQUIRED SUB-SKILLS:** run `grilling` together with `domain-modeling` on the
request before writing anything. An empty request is not a feature: ask for one.

- Read `docs/agents/domain.md` and the glossary and ADRs it points to,
  `.mulix/memory/constitution.md` and the relevant code. Look facts up
  yourself; ask the human only for decisions.
- Reproduce a reported defect before asking: run the observable behavior, or
  for a hard bug follow `diagnosing-bugs` through its feedback loop only, in
  private scratch. Its actual result goes in the Problem Statement and the
  expected one becomes an AC; ask only what the reproduction leaves open.
- Ask in rounds, each question with your recommendation, only about the
  product: its behavior, scope, acceptance and test seams, where the code, an
  ADR or a convention leaves it open. Stop when none is; use stated defaults
  for the rest and record them as assumptions.
- Decide Mulix's own bookkeeping yourself; never ask it as a question: the
  number of tasks, glossary and ADR edits, docs the change makes stale. List
  each with its reason under Assumptions, where the human can overrule it.
- Update the glossary and ADRs as terms and decisions settle; the hook permits
  the registered domain files in this phase. Add an ADR only for a decision
  that is hard to reverse, surprising without context and a real trade-off.
- Agree the test seams: the public interfaces acceptance tests will drive.
  Prefer existing seams and the highest one that works.
- Settle the design here too; there is no phase for it later. Use
  `codebase-design` when the change adds or reshapes a module's interface.
- Size the change to merge in five or six tasks; for a larger request, propose
  as a scope question which part ships first as its own change.
- Then write the spec; its confirmation below is what `grilling` waits for.

## Write the spec

Fill `.mulix/templates/spec-template.md` (or `mulix preset resolve
spec-template`) at the pinned `spec_path`, keeping its `##` sections in order.
The file is the spec Issue (H1 title, body below): no HTML comments, local
paths or record of the questions; the glossary's terms, the project's language.

- **Title:** `# Spec: <outcome>`, the result the user gets, not the work.
- **User Stories:** numbered, each in the template's form.
- **Acceptance criteria:** `- **AC-001** (US 2) <observable result>`; every
  user story needs one, and none says "matches the implementation".
- **Implementation Decisions:** the design: modules and the interfaces between
  them, failure handling, any migration and the ADRs behind it; no file paths.
- **Testing Decisions:** the agreed seams, what each catches and misses.
- **Further Notes:** open gates and their owners, then `### Assumptions`.

## Confirm once and leave

Count the tasks: one when a single fresh context can build and test the whole
change, several otherwise.

- **One task:** present the exact spec. After the human's clear yes the spec is
  Task 1, with no task card and no Issue, and build starts:

  ```sh
  mulix state set spec_approved true
  mulix state transition single-task
  ```

- **Several tasks:** on a GitHub or GitLab tracker present and publish the spec
  as [remote specs](references/remote.md) describes, else the file. Then:

  ```sh
  mulix state set spec_approved true
  mulix state transition spec-complete
  ```

The guards check the spec's form, not whether it is complete and valuable.
Editing the spec after confirmation needs a new confirmation; once it has left
specify, it is an amendment.
