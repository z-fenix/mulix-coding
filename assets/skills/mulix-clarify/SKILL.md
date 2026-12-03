---
name: mulix-clarify
description: Use when a workflow v1 change is in the clarify phase, to resolve ambiguity in the spec before design begins.
---

# Clarify phase

Only workflow v1 changes have this phase; v2 changes resolve ambiguity by
asking before they write, in `mulix-specify`.

Run `mulix state show` and read the spec at `spec_path`. The output is a
spec with the answers incorporated before design, or an explicit skip.
For a GitHub/GitLab change, start with `mulix tracker preview spec` to read
and identify the authoritative Issue body. Use the local snapshot as
read-only; resolve any existing drift with the human before advancing.

## Scan for ambiguity first

Read the spec and classify each of these categories as Clear / Partial /
Missing (keep this scan internal, don't dump it unless nothing needs
asking):

- **Functional scope & behavior** — core user goals, explicit
  out-of-scope declarations, actor/persona differences
- **Domain & data model** — entities, attributes, relationships,
  identity/uniqueness, lifecycle/state transitions, scale assumptions
- **Interaction & UX flow** — critical journeys, error/empty/loading
  states, accessibility/localization
- **Non-functional quality** — performance, scalability, reliability,
  observability, security/privacy, compliance
- **Integration & external dependencies** — external services/APIs and
  their failure modes, data formats, versioning
- **Edge cases & failure handling** — negative scenarios, rate limiting,
  concurrent-edit conflicts
- **Constraints & tradeoffs** — technical constraints, explicit
  tradeoffs or rejected alternatives
- **Terminology** — consistent canonical terms, no drift
- **Completion signals** — testable acceptance criteria
- **Placeholders** — leftover TODOs, vague adjectives ("robust",
  "intuitive") lacking quantification

For each Partial/Missing category, it's a candidate question — unless
the answer wouldn't materially change implementation, or it's really a
design/task-breakdown question that belongs in design/tasks instead.

## Ask in dependency order

Resolve facts from the spec, code and project domain docs before asking the
human. Rank only decisions that would materially change behavior, scope or
acceptance. In each round:

1. Ask together the independent decisions whose prerequisites are settled.
   Give each a recommendation and why; defer questions that depend on an
   unanswered decision.
2. Record each accepted answer as `- Q: <question> → A: <answer>` under
   `## Clarifications` / `### Session YYYY-MM-DD`. Update the affected
   requirement, criterion or scenario and replace its blocker marker. Draft
   separately for remote edits; edit the spec directly only for local Markdown
   or legacy.
3. Rescan the revised spec for the next round. Advance only when no material
   ambiguity remains. If the human stops while a blocker remains, report it
   and stay in Clarify.

If there are no material questions, explain why and obtain explicit
agreement before recording `clarify_skipped=true`.

## Confirm remote clarifications (GitHub/GitLab only)

Present the exact revised body and the bound Issue's verified host, project
and number. Get explicit authorization to edit that Issue's body using
its provider; keep the Mulix marker intact. Answers to questions are not
authorization to send a remote edit. Do not upload a replacement Issue.

After the authorized remote edit, run `mulix tracker preview spec` and
have the human confirm the exact snapshot/token, then run
`mulix tracker apply spec --expect TOKEN`. For a conflicting local edit,
review a new `preview spec --backup-local` and use that token with
`apply spec --backup-local --expect TOKEN`. This is the local sync path,
not permission to edit the snapshot with another tool. Stop on stale
approval or an unreachable/mismatched target.

## Advancing out of this phase

Both exits require no recorded blockers and a current spec snapshot for a
remote tracker. A normal exit requires accepted decisions under `##
Clarifications`; a skip requires explicit agreement. Run the matching
`mulix guard` first, then transition without `--force`:

```sh
mulix state transition clarify-complete
```

or, only after explicit agreement to skip:

```sh
mulix state set clarify_skipped true
mulix guard clarify-skipped
mulix state transition clarify-skipped
```
