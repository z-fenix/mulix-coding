# Session context, phase resolution and enforcement

Details behind `mulix-using`. Read the part you need.

## Enforcement

1. On Claude Code, a **PreToolUse hook** checks only `Write`/`Edit`
   against the current phase's whitelist. Read a deny's reason and next
   action; don't retry the same call or route around it. **Bash, MCP,
   NotebookEdit, and other writers are not automatically gated.** Missing
   `file_path` tool-input fields are allowed. Legacy mode keeps fail-open
   parsing/root/active/state/output errors. In session mode, invalid bindings,
   configuration, active/state loading, or lock failures block writes when the
   project is identifiable; only a missing binding permits global fallback.
   No current change allows ordinary writes outside runtime, but retained runtime
   needs an owning change and session control metadata is still CLI-only. An unidentifiable project root warns and allows the call.
   On Codex, the same hook checks every path in an `apply_patch` call, but
   only after the user trusts the project and approves it in `/hooks`; Codex
   lets the call run on hook errors and never sends Bash writes. Writers
   without this hook (Bash, MCP and others) rely on your discipline. This is not a filesystem security sandbox.
2. **Guard checks** (`mulix guard <event>`, run automatically inside
   `mulix state transition <event>`) check recorded evidence (artifact
   existence, acceptance mappings, approval flags, ledger completion and
   source-bound runner receipts). Use `mulix test run` and `mulix verify` for
   actual executions; read `.mulix/templates/quality-template.md` when configuring
   suites or interpreting receipts. Local records do not authenticate human
   consent, assertion quality or a writer controlling all files. `--force` with
   a nonempty `--reason` records a recovery bypass, never test qualification,
   and cannot make an illegal event legal or bypass remote sync.
3. **Which mulix runs.** Hooks and shell commands run the first `mulix` on
   the PATH the host captured when the session started (Codex takes it from
   its shell snapshot). A mulix whose CLI contract is lower than the one the
   project records refuses it: commands fail and the hook denies writes,
   naming the binary and version that ran. A mulix older than CLI contracts
   cannot tell: its `context show` prints no `cli_contract:` line and its hook
   may allow every write. Treat either as a blocker until the human fixes PATH.

## Resolve the delivery phase

For the selected delivery change, use `mulix handoff` on resume to find the
spec, approved design, active plan, owning ledger, and the next local action
or blocker. It reads existing evidence without selecting a change, running
tests or querying the tracker. Read the referenced inputs before acting.
For approval flags and tracker details use `mulix state show`; follow the
current phase and paths rather than conversation history or the project's
default tracker:

| `artifact_layout` and `tracker` | Artifact and publication rules |
| --- | --- |
| `runtime-issues-v2`, `markdown` | Use the pinned `spec_path`, `tasks_dir` and `report_path`. All artifacts are local. |
| `runtime-issues-v2`, `github` or `gitlab` | Same pinned paths. Publish only through the phase's `mulix tracker publish` dry run and authorized `--expect` command. Once bound, the Issue body is authoritative and its local snapshot is read-only to ordinary writers. |
| Legacy (empty layout) | Registered before tracker setup. Past tasks, finish on the existing spec, single `tasks_path` plan and report in `docs/`, without tracker commands. Still in specify, design or tasks, no skill writes its spec or plan: ask the human to run `setup-mulix` and register the work again with `mulix new`, carrying the confirmed content over. |

For a remote change, the forward guards require the verified project and
current spec Issue from `spec-complete`; `tasks-complete` through `archived`
also require an exact, current binding for every task document. For drift,
review `mulix tracker preview <spec|task-N>` and use `mulix tracker apply`
only with authorization for that exact token. For a local conflict, review
again with `--backup-local` and apply with the same flag and fresh token.
Never substitute a different writer or `--force`. `verify-fail` is local
recovery, not forward acceptance.

Invoke the skill for the current phase before acting. `setup-mulix` installs
unprefixed superpowers and Matt Pocock skills under `{{SKILLS_DIR}}/`, e.g. `tdd`.
The phase skill replaces their hand-offs: pass the CLI gate before invoking
an executor or the next phase's skill.

## Session context

Run `mulix context show` to read mode, session, change and source. With no
configuration the mode is **legacy** and commands use global `.mulix/active`.
Enable session mode only on the human's instruction with
`mulix context mode session`.

In **session** mode, use the host-provided identity: `MULIX_SESSION_ID` from
SessionStart, `CODEX_SESSION_ID` that Codex gives every shell command, or
explicit `--session-id '<host-id>'` when neither is inherited.
Explicit identity overrides the environment. No identity means global use;
an empty/invalid supplied identity is an error, not permission to guess one.
For bundled helpers that query context themselves (including the visual
companion), pass the same host identity as `MULIX_SESSION_ID` in the helper's
environment if SessionStart did not export it. A flag on a previous CLI
call is not inherited by the helper.

| Source | Next action |
| --- | --- |
| `session-binding` | Work on that bound change, regardless of global active. |
| `global-fallback` | No binding exists; this invocation uses global active. A later global switch affects the next invocation. |
| Binding invalid or archived | Repair with `mulix state select <change> --session-id '<host-id>'`, or explicitly unbind with `mulix context unbind --session-id '<host-id>'`. A broken binding never falls back. |

In session mode with identity, `new` / `state select` bind only this session.
`--global` on those two commands changes global active without changing
bindings. Unbind removes only this session record and resumes global fallback.
Archiving retains bindings and clears global active only if it still names
that archived change: an A→X binding with global Y stays bound to archived X,
not Y, until explicitly repaired or unbound.

For retained runtime artifacts, query `mulix context show --field runtime-dir`
with the same identity; the SDD scripts use that query themselves. For temporary
material, query `mulix context show --field scratch-dir`. A query error stops
creation. With no current change, JSON
inspection succeeds with an empty `runtime_dir` and a valid `scratch_dir`, while
querying `runtime-dir` alone fails. Each running tool/script keeps its startup
snapshot; a switch affects the next call, not an already-running process.
