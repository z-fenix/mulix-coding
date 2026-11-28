---
name: mulix-design
description: Use when the active change is in the design phase, before any plan or code exists for it.
---

# Design phase

Use this phase for design work on the selected delivery change only. For
an unrelated request or throwaway exploration, return to `mulix-using` to
route it before invoking a design skill. A spike is not a design track.

If `mulix state show` shows a Clarify-only amendment and the already
approved design still applies without changes, run `mulix guard design-approved`.
If it passes, advance with the existing approval instead
of repeating the design review. Otherwise follow the design path below.

**REQUIRED SUB-SKILL:** invoke `brainstorming` now and follow it
exactly. This skill only adds what mulix needs around it: where its
output goes, which path applies, and how the phase ends.

## Inputs

Run `mulix state show` and read the clarified spec at `spec_path` and
`.mulix/memory/constitution.md` if substantive. The spec is the requirements
authority: do not re-ask answered questions or design past its Out of Scope.

Follow the project's domain-doc pointer (normally `docs/agents/domain.md`)
to the glossary and the ADRs relevant to this design. Cite each applicable
ADR by ID/path and the constraint it contributes; use the decision as
settled context, not something to restate or ask the human to approve
again. If your approach contradicts one, name it and explain why revisiting
it is justified. Draft a new decision only if a durable tradeoff needs a
record; capture the candidate in the permitted design output, not by
writing or moving ADR/glossary files during this phase.

## Paths

Classify out loud, as brainstorming says, then record it:

```
mulix state set design_track bounded        # or: architectural
```

- **bounded** — a well-scoped change to an existing flow that does not
  change a public interface, permissions, data migration or deployment
  contract. Save a short design with scope/non-goals, approach, affected
  constraints or surfaces, and the acceptance checks. Present that exact
  design for explicit approval; it must be recoverable without chat.
- **architectural** — any change outside that boundary. Use the full brainstorming process: the
  conversation, then the written design at
  `.mulix/.runtime/<change>/specs/YYYY-MM-DD-<topic>-design.md`, its
  builder check (a fresh subagent reads it as the builder and at most one
  round of questions comes back), and the human's review of the written
  file.

When in doubt, take architectural. The ratchet is one-way: hidden
complexity found mid-design upgrades bounded → architectural (record the
new track), never the reverse.

## Where things go

- Written design for either track: `.mulix/.runtime/<change>/specs/`.
- Visual companion: pass the project root as `--project-dir` and carry the
  identity as described in `mulix-using`'s session context rules. The
  launcher queries `mulix context show --field scratch-dir` and puts private
  sessions in its `brainstorm/` directory. Save the returned screen/state
  paths; these are temporary materials, not archived runtime output.
- Keep agent-authored design documents and companion files in their respective
  paths. Claude Code's hook checks `Write`/`Edit`, with mode-specific error
  handling described in `mulix-using`; Bash, MCP and other writers are not
  automatically gated. Other hosts rely on discipline. Uncovered writes are
  not permission to edit the spec, tasks or source here. If the design shows
  the spec itself is wrong, stop and tell the human; changing requirements
  is their call.

## Ending the phase

After explicit approval of the exact short or full design file, record it:

```
mulix state set design_path .mulix/.runtime/<change>/specs/<file>.md
mulix state set design_approved true
mulix guard design-approved
mulix state transition design-approved
```

The file is the cross-session handoff; do not change it after approval or
use any other file under the same approval. The Tasks phase invokes
`writing-plans`; no implementation starts here. Both tracks require a
nonblank design owned by the selected change.
For GitHub/GitLab the bound spec must still be current; handle drift via
authorized `tracker preview spec` / `tracker apply spec`, not a design-phase
edit or a forced transition.
