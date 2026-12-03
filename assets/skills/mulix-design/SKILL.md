---
name: mulix-design
description: Use when the active change is in the design phase, before any plan or code exists for it.
---

# Design phase

Run `mulix state show`. If it reports `workflow: v1`, follow
[the v1 design phase](references/v1.md) instead. The rest of this skill is v2,
where only **architectural** changes reach design: a bounded change's
confirmed spec is its short design, and it leaves specify by `design-skipped`.

Use this phase for the selected delivery change only. An unrelated request or
a throwaway spike goes back to `mulix-using` for routing.

## Inputs

Read the confirmed spec at `spec_path`, its Implementation and Testing
Decisions, `.mulix/memory/constitution.md`, and the glossary and ADRs that
`docs/agents/domain.md` points to. The spec is the requirements authority:
don't re-ask what it answered or design past its Out of Scope. Cite each
applicable ADR by path and the constraint it adds; if the design contradicts
one, name it and explain why revisiting it is justified.

## Design it

**REQUIRED SUB-SKILLS:** `codebase-design` for the vocabulary (modules,
interfaces, depth, seams, adapters) and `grilling` for the decisions the spec
left open.

- Ask only what changes the design, in rounds with recommendations; look facts
  up in the code yourself.
- Record new terms and hard-to-reverse decisions in the glossary and ADRs as
  they settle; the hook permits the registered domain files here.
- Write the design to `.mulix/.runtime/<change>/specs/YYYY-MM-DD-<topic>-design.md`:
  the modules and the interfaces between them, the seams the spec's Testing
  Decisions name, data and control flow, failure handling, migration or
  rollout where relevant, and the alternatives rejected.
- Run the [builder check](references/builder-check.md) on the written file and
  fold its answers into the design.

If the design shows the spec itself is wrong, stop and tell the human: return
to specify through the amendment route in `mulix-using`. The track only moves
up; nothing here makes an architectural change bounded.

## Approve and leave

Present the exact design file for the human's review and revise it on
feedback. After explicit approval of that file:

```sh
mulix state set design_path .mulix/.runtime/<change>/specs/<file>.md
mulix state set design_approved true
mulix guard design-approved
mulix state transition design-approved
```

Don't change the file after approval or use another file under the same
approval; it is the cross-session handoff to tasks. Visual companion output
and other temporary material belong in the context's scratch directory. For a
GitHub or GitLab change the bound spec must still be current: handle drift
through the authorized `tracker preview spec` / `tracker apply spec` route,
never with a design-phase edit or a forced transition.
