---
name: mulix-specify
description: Use when the active change is in the specify phase, to write the functional spec before any design or code.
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
- Decide Mulix's own bookkeeping yourself; never ask it as a question:
  classification, glossary and ADR edits, docs the change makes stale. List
  each under the spec's Assumptions; the spec confirmation can overrule them.
- Update the glossary and ADRs as terms and decisions settle; the hook permits
  the registered domain files in this phase. Add an ADR only for a decision
  that is hard to reverse, surprising without context and a real trade-off.
- Agree the test seams: the public interfaces acceptance tests will drive.
  Prefer existing seams and the highest one that works.
- Classify by impact yourself. **bounded**: no change to a public interface,
  permission boundary, data migration or deployment contract. Otherwise
  **architectural**; when in doubt, architectural. State it, with the impact
  that decides it, under Assumptions; the transition below records it.
- Size the change to merge in five or six tasks; for a larger request, propose
  as a scope question which part ships first as its own change.
- Once nothing material is open, write the spec. Don't ask separately whether
  you share an understanding: the spec confirmation below is the confirmation
  `grilling` waits for, given on the written result.

## Write the spec

Fill `.mulix/templates/spec-template.md` (or `mulix preset resolve
spec-template`) at the pinned `spec_path`, keeping its `##` sections in order.
The file is the spec Issue (H1 title, body below): no HTML comments, local
paths or record of the questions; the glossary's terms, the project's language.
Don't interview while writing: the spec records what the questions settled.

- **Title:** `# Spec: <outcome>`, the result the user gets, not the work.
- **User Stories:** numbered `As a <actor>, I want <capability>, so that
  <benefit>.`
- **Acceptance criteria:** `- **AC-001** (US 2) <observable result>`; every
  user story needs one, and none says "matches the implementation".
- **Implementation Decisions:** module-level decisions and the ADRs they
  rely on, without file paths. For a bounded change this is the short design.
- **Testing Decisions:** the agreed seams, each with what it catches and
  misses.
- **Further Notes:** open gates and their owners, then `### Assumptions`.

## Confirm once and leave

Present the exact spec. On a GitHub or GitLab tracker present the
`mulix tracker publish spec --dry-run` preview instead: confirming that content
also authorizes publishing it, as [remote specs](references/remote.md)
describes. After the human's clear yes:

```sh
mulix state set spec_approved true
mulix state transition design-skipped    # bounded: straight to tasks
```

An architectural change uses `spec-complete` instead, which leads to design.
The guards check the spec's shape, its criteria, the classification and the
confirmation; whether the spec is complete and valuable still needs review.
Editing the spec after confirmation needs a new confirmation; once it has left
specify, it is an amendment.
