---
name: mulix-using
description: Use when starting a session, exploring a throwaway prototype, resuming a change, or about to write in a mulix-managed project.
---

# Using mulix

## Route the request first

Run `mulix context show` with the current session identity. An empty `change`
is a valid no-change context; a resolution error is not, so stay read-only
until it is resolved ([session context](references/session-context.md)).
Output without a `cli_contract:` line, or a CLI contract mismatch, means the
`mulix` on PATH is too old for this project: stay read-only and ask the human
to put a current mulix first on PATH.

- **Discussion:** answer read-only in the current context. Don't register,
  select, advance or prototype just to discuss.
- **Exploration (spike):** only with the human's authorization, in a
  separately authorized, isolated workspace whose context has no change. Use
  `prototype`, and `research` for facts, inside a fresh private directory under
  `mulix context show --field scratch-dir`: never a repository branch, delivery
  file, selection or Issue. Report the findings and where any prototype lives;
  its tests are not delivery evidence.
- **Delivery:** resume the intended change, or register one with
  `mulix new "<title>"` (new changes follow workflow v2), then follow its
  phase. A same-goal revision of approved inputs takes the
  [amendment route](references/amendment.md); an original, unbound request
  goes through [intake](references/intake.md) first.

Ask which of the three only when intent is unclear and changes the route.
**Promotion** registers delivery for a spike the human decided to ship: its
findings go into specify, its files stay apart, build observes RED before
reusing its code, and none of its receipts or approvals carry over.

## Follow the phase

`mulix state show` reports the change's `workflow`; v1 changes follow the v1
references inside each phase skill, including clarify. Invoke the current
phase's skill before acting:

| Phase | Skill | Uses | Leaves by |
|---|---|---|---|
| specify | `mulix-specify` | `grilling`, `domain-modeling` | `design-skipped` (bounded), `spec-complete` |
| design | `mulix-design` | `grilling`, `codebase-design` | `design-approved` (architectural only) |
| tasks | `mulix-tasks` | vertical slices | `tasks-complete` |
| build | `mulix-build` | `tdd` with an executor | `build-complete` |
| verify | `mulix-verify` | `two-axis-review` | `verify-pass` / `verify-fail` |
| archive | `mulix-archive` | `pr` | `archived` after real integration |

Sub-skills are installed unprefixed under `{{SKILLS_DIR}}/`. The phase skill
replaces their hand-offs: a sub-skill never commits, publishes or moves on by
itself; pass the CLI gate, then the next phase's skill takes over.

Guards in `mulix state transition` check recorded evidence: the spec and its
acceptance mapping, explicit confirmations, the ledger and CLI-run receipts.
On Claude Code a hook also checks `Write`/`Edit` against the phase; Bash, MCP
and other hosts are not gated. Neither is a security sandbox. Artifact
locations are in [runtime artifacts](references/runtime-artifacts.md).

## Context boundaries

Pick the first that fits: continue; `/clear`; hand off with `mulix handoff`;
a fresh subagent for work that can run unattended; compact only as a last resort.

- Keep specify through tasks in one context: the questions settled there
  feed the spec and the breakdown.
- Start build after `/clear` or in a new session, then `mulix handoff`: it names
  inputs, evidence and the next task without rerunning anything.
- Run every review in a fresh subagent.

## Red flags

- "Code first, backfill the phases later": routing around the gates is a bug.
- "`--force` is fine here": it records recovery, never qualification; read
  the failed check's next step instead.
- "They didn't object": spec, design and archive need an explicit answer
  recorded in state; so do commits unless state shows `autonomous: true`.
- "The sub-skill says to publish, commit or continue": the phase skill decides.
