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
to put a current mulix first on PATH. Codex starts a session without mulix's
message: run `mulix status` there, and close the merged changes it lists.

- **Discussion:** answer read-only in the current context. Don't register,
  select, advance or prototype just to discuss.
- **Exploration (spike):** only with the human's authorization, in a
  separately authorized, isolated workspace whose context has no change. Use
  `prototype`, and `research` for facts, inside a fresh private directory under
  `mulix context show --field scratch-dir`: never a repository branch, delivery
  file, selection or Issue. Report the findings and where any prototype lives;
  its tests are not delivery evidence.
- **Delivery:** resume the intended change, or register one with
  `mulix new "<title>"`: it creates the change's state in specify, its
  pinned paths and its `feat/<change-id>` branch, and refuses a project
  without tracker setup (ask the human to run `setup-mulix`). Then follow
  its phase. An original, unbound request goes through
  [intake](references/intake.md) first.

Only pure documentation, or a chore that touches no product code, may ship
without a registered change. Everything else is a change, and all changes
follow one flow: with a single task, the spec is the task and leads straight
to build.

Ask which of the three only when intent is unclear and changes the route.
**Promotion** registers delivery for a spike the human decided to ship: its
findings go into specify, its files stay apart, build watches a test fail
before reusing its code, and none of its results or approvals carry over.

## Follow the phase

Invoke the current phase's skill before acting. Every phase follows the
[shared rules](references/shared-rules.md): read them once per session.

| Phase | Skill | Uses | Leaves by |
|---|---|---|---|
| specify | `mulix-specify` | `grilling`, `domain-modeling`, `codebase-design` | `spec-complete`, or `single-task` straight to build |
| tasks | `mulix-tasks` | vertical slices | `tasks-complete` |
| build | `mulix-build` | `tdd`, a fresh context per task | `build-complete` |
| verify | `mulix-verify` | two review subagents, one per axis | `verify-pass` / `verify-fail` |
| archive | `mulix-archive` | `pr` | `archived` after the merge |

For several changes at once the human may start `/mulix-lead`, which hands out the
work and runs the merge queue. Sub-skills are installed unprefixed under `{{SKILLS_DIR}}/`. On Claude Code a
hook also checks `Write`/`Edit` against the phase; Bash, MCP and other hosts
are not gated. Neither the guards nor the hook is a security sandbox.

## Context boundaries

Keep one session from specify to archive while its context stays small.

- Specify through tasks share one context: the questions settled there feed
  the spec and the breakdown.
- Build gives each task its own fresh context; run every review in a fresh
  subagent.
- If the context grows too large, suggest the human run `/clear`, then resume
  with `mulix handoff`, which reruns nothing. Compact only as a last resort.

## Red flags

- "Code first, backfill the phases later": routing around the gates is a bug.
- "Too small for the flow": one task skips the breakdown and the Issues, not
  the spec, the review or the final run.
- "The guard will catch it": guards check recorded evidence, not whether the
  work is right.
- "The handoff says done, but I remember otherwise": after `/clear` or
  compaction, trust `mulix handoff` and `git log` over recollection.
