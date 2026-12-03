---
name: mulix-specify
description: Use when the active change is in the specify phase, to write the functional spec before any design or code.
---

# Specify phase

Run `mulix state show`. If it reports `workflow: v1`, follow
[the v1 specify phase](references/v1.md) instead. The rest of this skill is
v2: ask first, then write.

## Ask until nothing material is open

**REQUIRED SUB-SKILLS:** run `grilling` together with `domain-modeling` on the
request before writing anything. An empty request is not a feature: ask for one.

- Read `docs/agents/domain.md` and the glossary and ADRs it points to, the
  actual `.mulix/memory/constitution.md`, and the relevant code. Look facts up
  yourself; ask the human only for decisions.
- Ask in rounds, each question with your recommendation, until nothing that
  would change scope, acceptance or the test seams is open. Use stated
  defaults for the rest and record them as assumptions.
- Update the glossary and ADRs as terms and decisions settle; the hook permits
  the registered domain files in this phase. Offer an ADR only for a decision
  that is hard to reverse, surprising without context and a real trade-off.
- Agree the test seams: the public interfaces acceptance tests will drive.
  Prefer existing seams and the highest one that works.
- Classify by impact, out loud. **bounded**: no change to a public interface,
  permission boundary, data migration or deployment contract. Otherwise
  **architectural**; when in doubt, architectural. Record it with
  `mulix state set design_track bounded` (or `architectural`).
- Once nothing material is open, write the spec. Don't ask separately whether
  you share an understanding: the spec confirmation below is the confirmation
  `grilling` waits for, given on the written result.

## Write the spec

Fill `.mulix/templates/spec-template.md` (or `mulix preset resolve
spec-template`) at the pinned `spec_path`, keeping its section order. Don't
interview while writing: the spec records what the questions settled.

- **Requirements:** testable FR identifiers; measurable SC items only when
  they matter.
- **Acceptance:** the Baseline & Scope and exactly one `mulix-acceptance`
  fence, every FR covered by an observable AC.
- **Implementation Decisions:** module-level decisions and the ADRs they
  rely on, without file paths. For a bounded change this is the short design.
- **Testing Decisions:** the agreed seams, each with what it catches and
  misses.
- **Clarifications:** each answered question as `- Q: … → A: …` under
  `### Session YYYY-MM-DD`.

## Confirm once and leave

Present the exact spec. On a GitHub or GitLab tracker present the
`mulix tracker publish spec --dry-run` preview instead: confirming that content
also authorizes publishing it, as [remote specs](references/remote.md)
describes. After the human's clear yes:

```sh
mulix state set spec_approved true
mulix guard design-skipped               # bounded: the spec is the design
mulix state transition design-skipped    # straight to tasks
```

An architectural change uses `spec-complete` instead, which leads to design.
The guards check a real spec, the acceptance fence, the classification and the
confirmation; whether the spec is complete and valuable still needs review.
Editing the spec after confirmation needs a new confirmation; once it has left
specify, use the amendment route in `mulix-using`.
