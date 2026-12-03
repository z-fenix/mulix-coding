# Feature Specification: [FEATURE NAME]

**Change**: `[YYYY-MM-DD-change-slug]` · **Created**: [DATE] · **Status**: Draft

<!--
  Workflow v2. Write this after the grilling questions are answered: the
  spec records decisions, it does not ask them. Use the glossary's terms.
  Avoid file paths and code; they go stale. A bounded change's confirmed
  spec is its short design, so its Implementation Decisions must be enough
  for tasks without another design document.
-->

## Problem Statement

[The problem from the user's perspective: who is affected and what they cannot do today.]

## Solution

[The solution from the user's perspective, in a few sentences.]

## User Stories

1. As a [actor], I want [capability], so that [benefit].

<!-- Cover every behavior the change delivers; don't invent stories to fill the list. -->

## Requirements

- **FR-001**: [Testable requirement, e.g., "Users can reset their password by email"]
- **FR-002**: [Testable requirement]

<!-- Optional, only when relevant:
- **SC-001**: [Measurable, technology-agnostic outcome]
- **[Entity]**: [What it represents and how it relates to others] -->

## Acceptance

**Baseline & Scope**

- **Product authority**: [Requirement source and the version it was read at]
- **Constitution**: [The actual project constitution path and version, not its template]
- **Delivery boundary**: [What this change delivers and what stays outside it]
- **Acceptance state**: NOT_RUN (scope approval, implementation or test design is not a passing run)
- **Exclusions and approval**: [Each exclusion, its reason, impact and explicit confirmation; "none" if none]
- **Blocking gates**: [Open dependencies, security, authorization or environment gates and their owners]

Keep exactly one `mulix-acceptance` YAML fence. Every FR identifier needs at
least one AC; each `requirement` is one existing FR identifier. An expected
result describes observable behavior, not "matches implementation".

```mulix-acceptance
criteria:
  - id: AC-001
    requirement: FR-001
    expected: The requested value is returned unchanged.
```

The tasks phase maps each AC to executable cases at the seams below; the runner
verifies those exact tests ran. Traceability does not prove an assertion is
sufficient: review normal, boundary, error, permission and integration behavior.

## Implementation Decisions

- [Module-level decision: which modules change, the interfaces they expose and why.]
- [Applicable ADRs, cited by path, and the constraint each contributes.]

## Testing Decisions

- **[Seam]**: [The public interface tests use, what it catches and what it misses. Confirmed with the user.]

<!-- Prefer existing seams and the highest seam that works; the ideal number of new seams is one. -->

## Out of Scope

- [What this change deliberately does not do.]

## Assumptions

- **Classification**: [bounded or architectural, and the impact that decides it.]
- [Reasonable defaults chosen where the request was silent.]
- [Bookkeeping decided without asking: glossary or ADR edits, an empty or missing constitution, documentation updates.]

## Clarifications

<!-- Record each answered question from the grilling as
     `- Q: <question> → A: <answer>` under `### Session YYYY-MM-DD`. -->
