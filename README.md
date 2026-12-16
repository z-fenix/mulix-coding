# mulix-coding

A Go CLI that brings spec-driven development, an enforced phase state
machine, and Matt Pocock's and superpowers' skills together for **Claude Code**
and **Codex**. It borrows from four existing projects:

- **spec-kit** — the constitution and the template preset system.
- **comet** — the phase state machine, guard-check gating, and (the core
  enforcement mechanism) a Claude Code `PreToolUse` hook that blocks
  `Write`/`Edit` calls that don't match the current phase.
- **superpowers** — verification-before-completion, dispatching-parallel-agents
  and the other retained skills ship inside mulix, with retained artifacts
  under `.mulix/.runtime/` and transient output in context-scoped system
  scratch. Build runs mulix's own thin task loop and archive opens the PR
  itself ([ADR 0010](docs/adr/0010-lighter-delivery-flow.md)), so the
  superpowers executors and branch finisher are no longer embedded.
- **caveman** — the discipline of writing `SKILL.md` `description` fields
  as trigger conditions only (never a process summary, so the model can't
  use the summary as an excuse to skip loading the real content).

**Phase 1 scope** was Claude Code only: no other agent host, no caveman
compression engine/BM25/browse infrastructure, no comet Native
workflow/dashboard, no spec-kit self-update. DeepSeek Harness arrived
later as a second agent host (Phase 14) and has since been retired in
favour of Codex ([ADR 0004](docs/adr/0004-codex-replaces-deepseek-harness.md)) —
see [Agent hosts](#agent-hosts). The rest of that list is still out of
scope; [`docs/PLAN.md`](docs/PLAN.md) has the full phase breakdown.

For GitHub or GitLab delivery changes, use the
[bound Issue workflow](#publish-and-synchronize-bound-issues). Markdown
changes do not need a remote.

## The workflow

Start with [`mulix-using`](assets/skills/mulix-using/SKILL.md). It routes each
request: a discussion stays read-only; an authorized exploration (spike) uses
`prototype` and `research` in private scratch, never a repository branch; and
delivery registers or resumes a change. When you decide to ship a spike,
register a delivery change: reuse prototype source only after a behavioral
RED on the delivery baseline. A prototype's passing tests and approvals do
not carry over.

### Workflow

`mulix new` pins `workflow: v2` in the change's state
([ADR 0003](docs/adr/0003-delivery-flow-v2.md)):

```
specify → [design] → tasks → build → verify → archive
```

| Phase   | What happens | Artifact |
|---------|--------------|----------|
| specify | a reported defect is reproduced first (`diagnosing-bugs` for a hard one) and its result becomes the problem and an AC; `grilling` with `domain-modeling` asks only product decisions (behavior, scope, acceptance, test seams) until none is open, then writes once with no separate shared-understanding check; the agent decides the classification and other bookkeeping itself and lists them under Assumptions; one confirmation of the written spec, which also authorizes remote publication | `spec_path` with Implementation and Testing Decisions; glossary and ADR updates |
| design  | architectural only: `grilling` with `codebase-design`, approve the exact written design | design under runtime `specs/` |
| tasks   | vertical slices with `Blocked by`, seams and module-level interfaces; a bounded change one task delivers writes no card (`tasks-complete --single-task`: the spec is Task 1 and its Issue the ticket); a bounded local plan self-reviews; others confirm once, which also authorizes publishing the Issues and their links and can authorize the task commits (an autonomous change already has it) | per-task Markdown in `tasks_dir`, none for a single task |
| build   | one fresh context per task (a subagent for an architectural change, the build session for a bounded one, or `parallel` worktrees when you ask): `tdd`, RED and GREEN through `mulix test run`, one ledger line, a commit; one authorization covers the task commits, asked here only if neither the task confirmation nor autonomy gave it | code, tests and the `sdd/<plan>/` ledger |
| verify  | acceptance mapping and full suite, then one `two-axis-review` (Standards, and Spec judged on each AC's result) | `report_path` and current verification receipt |
| archive | one question, push and open a PR (local Markdown: merge, PR or keep), with a `pr` body and its `Closes` lines; prove the merge, then close every bound Issue with one authorization, or none for an autonomous change | Git or PR/MR integration evidence |

A **bounded** change (no change to a public interface, permission boundary,
data migration or deployment contract) leaves specify by `design-skipped`: its
confirmed spec is the short design. An **architectural** change leaves by
`spec-complete` into design. The classification only moves up. The phase
skills wrap the embedded Matt Pocock skills and replace their hand-offs. Rules
every phase shares (transitions run their own guards, what waits for you,
autonomy, tokens and drift, scratch) are written once, in `mulix-using`'s
[shared rules](assets/skills/mulix-using/references/shared-rules.md).

On a GitHub or GitLab tracker, setup turns **autonomy** on unless you pass
`--autonomy off`, and `mulix new` pins it into each new change
([ADR 0005](docs/adr/0005-autonomous-tracker-delivery.md)). An autonomous
change still asks you to confirm its spec, its task breakdown and any revised
Issue body, but then the agent publishes, synchronizes and closes its Issues
and commits each task locally without asking again. Pushing, opening a PR and
merging always need you; receipts, gate snapshots and integration evidence are
unchanged. `mulix state show` reports `autonomous:`.

Workflow v1 (with its clarify phase) is retired
([ADR 0007](docs/adr/0007-retire-workflow-v1.md)): mulix refuses a change
whose state has no `workflow` field or says `v1`. Finish such a change with
an earlier mulix release, or register it again with `mulix new`.

### Layout

Run `mulix state show` for the current change's workflow, layout, tracker and paths.
`mulix new` pins `runtime-issues-v2` and the project's tracker:
`.mulix/.runtime/<change>/spec.md`, `issues/NN-short-name.md` (one file per
numbered task), and `report.md`. Markdown is local-only. GitHub/GitLab use
these paths for drafts, then retain snapshots of the bound authoritative Issue
bodies. Changing the project default affects future changes only.

The `runtime-issues-v1` layout is retired
([ADR 0009](docs/adr/0009-matt-shaped-issues-and-acceptance-mapping.md)):
mulix refuses a change pinned to it. Finish an unarchived one with an earlier
mulix release, or register it again with `mulix new`; read an archived one
with an earlier release.

A project set up before tracker configuration has no `.mulix/tracker.json`.
There `mulix new` refuses and asks for `setup-mulix`; choose `markdown` to stay
local ([ADR 0008](docs/adr/0008-new-requires-tracker-config.md)). Its existing
legacy changes keep their spec, single `tasks.md` plan and report in
`docs/specs/<change>/` and `docs/changes/<change>/` and can coexist with native
changes without a migration. One already past tasks finishes on that plan. One
still in specify, design or tasks has no template for its plan: register the
work again with `mulix new` after setup.

The runtime directory also holds `state.yaml`, design docs in `specs/`,
authored Karate sources in `tests/` and execution records in `sdd/<plan>/`
(`sdd/issues/` for native). A task's first `mulix test run` binds that
workspace to the plan and writes its ledger, `progress.md`, with the plan as
its first line; the workspace ignores itself in Git. Build appends one
`- Task N: complete` line per closed task, with any rulings under it. New changes start with an empty
`tests/`; it holds only authored Karate `.feature` entries and helpers.
The spec, task cards, report, `tests/` and `specs/` are the change's record:
archive commits them with the change, so they stay on the main branch after
the merge. `state.yaml` and the `sdd/` ledger stay local; `mulix init` ignores
`state.yaml` in the runtime directory's `.gitignore`, and `mulix update` adds
that rule to a `.gitignore` init wrote earlier, keeping the project's lines.
Visual companions, diagnostics, ad-hoc RED/rerun logs, verification tooling,
migration manifests and build binaries go in private context-scoped system
scratch. Put necessary command/output summaries in the existing ledger or report.
Historical runtime directories and older session-key ignore rules are preserved.

Projects that opt into Karate use the `karate-jsonl` suite described in the
[quality policy template](assets/templates/quality-template.md). Task runs
select only their owned feature entries; `mulix verify` runs every task and
final-only entry plus the other mandatory suites. A task's receipt lives in
state; its ledger line is `- Task N: complete`. Supply the pinned
RC1 JAR separately; `init` and `update` do not install Java or a JAR.

New changes use a local-calendar-date ID, for example
`2026-10-14-add-login`. Collisions get `-2`, `-3`, etc. Existing `001-*`
changes keep their IDs and remain selectable with `mulix state select`.

Two mechanisms provide workflow control from that state:

1. **Guards** check the defined artifacts, local approval flags, the owning
   ledger and actual execution receipts. `state transition` runs them, after
   a separate remote-sync check that recovery `--force` cannot override; the
   remote tracker is read only there. `mulix guard` is a read-only diagnosis.
   Final verification runs every mandatory suite and binds the reviewed report.
2. **The PreToolUse hook** (`mulix hook`) checks Claude Code's
   `Write`/`Edit`, and every path in Codex's `apply_patch`, against the phase
   whitelist. It protects exact published
   snapshots even where a phase permits drafts. In specify and design it
   also permits the glossary files and ADR directories
   that setup registered in `.mulix/domain.json` from the links in
   `docs/agents/domain.md`; without a valid registration it permits nothing extra. The check does not apply to
   other writers; use the confirmed `tracker apply` path, not another writer.
   Transient output is scoped to the resolved scratch directory:
   `brainstorm/` in design, `verification/`, `migrations/` or `sdd/` in build/verify,
   and `diagnosing-superpowers/` for diagnostics. `state.yaml` is CLI-owned.

### Enforcement boundary — not a security sandbox

On Claude Code the hook matches **only `Write|Edit`**; on Codex **only
`apply_patch`**, where one out-of-phase path blocks the whole patch. Bash
(including Codex's shell form of `apply_patch`), MCP, NotebookEdit, and other
filesystem-writing tools are not automatically intercepted. Missing tool-input
`file_path` fields, and patches with no file header, are allowed. **Legacy mode** retains fail-open behavior for
request parsing, root discovery, active/state loading, and output errors.
**Session mode** blocks invalid bindings, configuration, active/state loading,
and lock errors when the project is identifiable; missing bindings alone
fall back to global active. An unidentifiable project root still warns and
allows the call. No current change allows ordinary writes outside runtime, but retained runtime requires an
owning change and session-mode control metadata stays CLI-only. Codex runs the hook only after you
trust the project and approve the hook in `/hooks`, and lets the call through on any hook error;
until then agents follow phase discipline while CLI transitions run guards.

`flow.Table.GuardRefs` is the single source of readiness checks. Guards consume
CLI-generated execution receipts rather than handwritten pass claims. They do
not authenticate reviewer consent or prove assertions match product intent.
Additional project gates come from the project's constitution. Projects using
the former bundled checker must follow the
[optional compatibility migration](compat/formal-workbench/README.md) before updating.
`state transition --force --reason "recovery explanation"` records readiness
bypasses, never makes an illegal phase/event legal and never creates test
qualification. Neither hook nor local receipts authenticate a writer controlling
the filesystem; this is not cryptographic attestation.

### Which mulix the host runs

Hook entries are the plain command `mulix hook`, so hosts run whichever `mulix`
comes first on PATH, as do the session's shell commands. Hosts capture that PATH
when a session starts; Codex takes it from its shell snapshot of your
interactive shell. **Keep a current mulix first on PATH in your shell profile**,
and start a new session after changing it.

Setup and update record a **CLI contract** number in
`.mulix/install-state.json`. A mulix whose contract is lower than the project's
refuses the project: `context show`, `state show` and every other command that
resolves context fail, the PreToolUse hook denies writes on both hosts, and
Claude Code's session start says so. Each names the binary path and version that
ran. Setup and update also refuse to rewrite a project set up for a later
contract. `mulix context show` prints `cli_contract:`, and the bootstrap tells
agents to stay read-only when that line is missing.

**Boundary:** a mulix built before CLI contracts cannot detect the mismatch. Its
hook keeps its old rules (on Codex it allows every `apply_patch`), so the only
signal is the missing `cli_contract:` line or a state decoding error from
`context show`. The hook command stays `mulix hook` because Codex's approval
binds the command string; changing it would require re-approval in `/hooks`.

## Multiple sessions in one checkout

Existing and newly initialized projects default to **legacy** mode. To opt in:

```bash
mulix context mode session
```

Use the real identity supplied by the host, not a made-up ID. When SessionStart
provides `MULIX_SESSION_ID`, commands inherit it; otherwise pass `--session-id`
explicitly. For example, if the host supplied `session-A`:

```bash
mulix state select 2026-10-28-add-login --session-id session-A
```

`new` and `state select` then affect only that session. `--global` on either
command updates `.mulix/active` without changing session bindings. Without a
session identity, commands keep using global active. Query the effective
selection and its `session-binding`, `global-fallback`, or `global` source:

```bash
mulix context show --json
```

An unbound session dynamically follows global active at each new invocation;
merely reading the context never binds it. A damaged/missing-target/archived
binding is an error, not a reason to use a different global change. Repair it
by selecting a valid change for that session, or explicitly return to fallback:

```bash
mulix context unbind --session-id session-A
```

Archiving keeps session bindings and only clears global active if it still
points to the archived change. An already-running script keeps its startup
context. SDD scripts query `mulix context show --field runtime-dir`; companion
scripts query `mulix context show --field scratch-dir`. Failed resolution stops
creation rather than falling back. Both queries use the current identity.

`context show --json` includes an absolute `scratch_dir`, derived from the
project, change and session without creating files. It remains available for
a valid no-change context, whose `runtime_dir` is empty. Querying `runtime-dir`
alone without a current change fails; create/select a change before running a
plan. Scratch directories are private, temporary and not archived; do not use
one context's scratch as another context's output path.

Context files, hashed-ID binding files, and persistent lock files live under
`.mulix/context.json`, `.mulix/sessions/`, and `.mulix/.locks/`, ignored by local
rules installed by init. Session-mode writes require unambiguous Windows path
components (no trailing-dot/space aliases), and relative targets use the same
physical-path policy as absolute targets. State updates use bounded native process locks. This
isolates context, **not source-file edits, Git branches, ports or databases**;
multiple sessions editing the same source still need coordination.

After upgrading the CLI/resources, invoke the `setup-mulix` skill and explicitly select the Claude Code host to install the new startup hook.

Setup merges SessionStart plus Write/Edit PreToolUse hooks without replacing
unrelated hook fields; ordinary `mulix update` never edits host settings.
An already-open session needs restart/resume or explicit identity parameters.
A real Claude CLI 2.1.312 probe verified SessionStart and PreToolUse for
concurrent bound sessions; automatic `CLAUDE_ENV_FILE` injection was not
available in that mode, so explicit `--session-id` remains the fallback.
Desktop, resumed sessions, subagents and Unix were not exercised.
See [integration evidence and limits](docs/verification/session-hook-contract.md).
Codex-only setups install no Claude hooks. Codex gives every shell command
`CODEX_SESSION_ID`, the same value its hooks receive as `session_id`; mulix uses it as the session
identity when neither `--session-id` nor `MULIX_SESSION_ID` is set.

## Embedded superpowers

Seven [superpowers](https://github.com/obra/superpowers) skills
are vendored into `assets/superpowers/` (MIT; license and version
installed to `.mulix/superpowers/`) and installed by `setup-mulix` as
plain project skills in the host's skills directory (`.claude/skills/`
on Claude Code, `.agents/skills/` on Codex) — whole directories,
with their prompt templates, references, and scripts. mulix doesn't
detect or require the superpowers plugin; if it's also enabled, disable
it for mulix projects so its bootstrap and namespaced copies don't
compete with the phase gates.

`scripts/sync-superpowers.sh <superpowers-dir>` regenerates the vendored
copy. The current source pin is `v7.0.2` at
`22f0b463e7a5e579904dd6211a520321035526f7`; use that clean checkout for
release verification. The script stages the generated files and checks all
patches before replacing the embedded tree. It drops the skills mulix no
longer uses, rewrites `superpowers:<skill>` references to the unprefixed
names, directs transient diagnosis material to system scratch through
`mulix context show`, and fails if a kept skill still names a dropped one.
Each patch must match exactly once, so upstream drift fails the sync instead
of shipping a half-rewritten copy.

The executors (`executing-plans`, `subagent-driven-development`) and
`finishing-a-development-branch` are no longer vendored
([ADR 0010](docs/adr/0010-lighter-delivery-flow.md)): `mulix-build` runs one
fresh context per task and `mulix-archive` opens the PR with `pr`. `mulix
update` removes their unmodified installed files; a file you edited stays as
your own, no longer managed, and the update still succeeds. Existing ledgers
stay valid, including legacy `# SDD ledger` identities.

## Embedded Matt Pocock skills

Eleven [Matt Pocock](https://github.com/mattpocock/skills) skills are
vendored into `assets/mattpocock/` (MIT; license and version installed to
`.mulix/mattpocock/`) and installed beside the superpowers skills:
`grilling`, `domain-modeling`, `codebase-design`, `tdd`, `two-axis-review`,
`diagnosing-bugs`, `prototype`, `research`, `pr`, `writing-for-agents` and
`retro`. The phase skills wrap the leaf skills
([ADR 0003](docs/adr/0003-delivery-flow-v2.md)); the bundle has no
orchestrating skills that publish, commit or hand off on their own. `retro` is
the one you invoke yourself: run `/retro` after a change is archived for
suggested fixes to the agent's environment, most severe first. It changes
nothing and gates nothing.

`scripts/sync-mattpocock.sh <mattpocock-skills-dir>` regenerates the bundle
from the pinned upstream commit `58af1d77d729302e277e034758973e42561a63f8`:
`main` after `v1.3.2`, not yet released upstream, so the installed `VERSION`
reads `1.3.2+58af1d77d729`. The pin moves to the next release tag once
upstream publishes one.
Files are copied verbatim except one rename: `code-review` installs as
`two-axis-review`, because hosts ship their own `/code-review`, and the
in-bundle reference to it follows. References to unbundled upstream skills
are reported, not rewritten. Patches must match exactly once, and a failed
sync leaves the embedded tree unchanged.

They replace the superpowers `brainstorming`, `writing-plans`,
`test-driven-development`, `requesting-code-review` and
`systematic-debugging` skills, which `scripts/sync-superpowers.sh` no longer
vendors ([ADR 0007](docs/adr/0007-retire-workflow-v1.md)). `mulix update`
removes their unmodified installed files and keeps any you edited.

## Install into a project

Obtain [`assets/skills/setup-mulix/`](assets/skills/setup-mulix/) from the
source release matching your installed binary. This setup skill is not
installed by the binary. Copy it to your host's skill discovery directory
(for example, `.claude/skills/setup-mulix/` or `.agents/skills/setup-mulix/`), then
invoke `setup-mulix` in the destination project. The skill asks you to choose
hosts and a Markdown, GitHub, or GitLab tracker, presents the selection for
confirmation, and runs the bundled setup bridge. Remote targets require an
explicit hostname and project; an unreachable target is saved as pending only
with your explicit approval. Authentication stays with `gh` or `glab`, and
setup writes nothing remote. A GitHub or GitLab setup turns autonomy on for
future changes unless you pass `--autonomy off`; a rerun for the same target
keeps your choice.

This writes `.mulix/` (shared constitution, bundled templates, the
superpowers license/version, `.mulix/.runtime/.gitignore`, and the
`active`-change marker once a change exists), the skills for the
selected agent hosts, and — for Claude Code — merges `PreToolUse` and
`SessionStart` hook entries into `.claude/settings.json`, or — for Codex — an
`apply_patch` `PreToolUse` entry into `.codex/hooks.json`, without disturbing any
hooks/settings you already have. New changes use runtime paths, never new
`docs/specs/` or `docs/changes/` directories. The
destination is selected through the skill; an explicit force choice backs up
differing managed resources before replacing them for the selected hosts.
The layout applies to the whole project, so setup also checks installed hosts
that were not selected. Reconcile stale workflow resources with `mulix update`
before enabling the new layout.
Existing customized files skipped by normal setup are not silently registered
as official vendor content. Setup refuses unresolved pending updates, even
with force: resolve them through update first.

### Safe resource updates

`mulix update` installs resources embedded in the **current binary**; it
does not upgrade the CLI executable. `.mulix/install-state.json` records
installed hosts, per-file official SHA-256 digests, and pending updates.
For each managed file, B is the last accepted official content, L is the
local file, and N is the current bundled content. A clean three-way merge
stores **L = merged result, B = pure N**, so repeated updates keep local
customizations instead of adopting them as a vendor baseline.

Older installations are proved **per file**: a digest matching B, exact
B=N bytes, or a frozen known official entry fingerprint. Unknown or
corrupt baselines do not become trusted just because L=B. L=N can safely
rebuild the baseline, after protecting a different old B. Digests are local
consistency checks, not signatures or authentication against a malicious
local writer. Corrupt installation metadata is an error even with force;
repair it deliberately, not by treating it as an absent record.

Conflicts leave L and B untouched. Candidates live in
`.mulix/.update-conflicts/<content-id>/merged.md` and `incoming.md`, with a
pending record; retries preserve them. To accept one:

1. Read the reported candidate and incoming file, resolve manually, and
   put the chosen result in the reported **managed target** (not just the
   candidate). Remove this tool's conflict marker lines.
2. Run `mulix update --accept .mulix/templates/spec-template.md` (substitute
   the reported project-relative path; repeat `--accept` for more files).
3. Acceptance keeps your resolved L and advances B to pure N. It requires
   a pending update for the same incoming version; an unknown legacy file
   without pending cannot be accepted this way. If the binary changed,
   finish with the matching version or explicitly choose force.

The spec and task parsers read `.mulix/templates/spec-template.md` and
`.mulix/templates/issue-task-template.md`, so update also checks their shape.
When the local copy of a conflicted template still uses a retired format, the
conflict line names what it found and points at the candidate's `incoming.md`.
Retired formats include a `mulix-*` fence, template comments, a `## Task N:`
heading, an H1 the parser does not read, and missing or reordered sections.
Don't resolve the marked-up merge: start from `incoming.md`, carry the project's
prompts into its sections as bracketed placeholders, and drop the retired
writing. `--accept` refuses a resolution of either template that the parser
could not read, lists each problem, and keeps the pending update. Bracketed
placeholders count as content.

The canonical entry is **`mulix-using`**. Only exact old entry files
`using-mulix/SKILL.md` and `mulix-using-mulix/SKILL.md` are migration
sources. Known pristine sources or a single customization with a trusted
ancestor can migrate. Unknown sources, competing customizations, and
custom target collisions stay blocked; auxiliary files are never
recursively deleted. A rename resolution must use frontmatter
`name: mulix-using`. Accepted cleanup checkpoints allow interrupted
cleanup to resume only while source/target/baseline/backup hashes agree.

`mulix update --force` is an explicit discard decision: it backs up first,
then installs current N and removes obsolete managed resources or exact
old entry sources. It cannot be combined with `--accept`. Normal obsolete
cleanup requires a trusted B and an untouched L. Templates/overrides,
constitution, runtime data, backups, and conflict candidates are outside
the updater's obsolete-file ownership. The retired Issue exporter is a
narrow exception to force: only its exact installed `SKILL.md` is removed,
after backing up a verified unmodified vendor copy. Customized, unknown or
pending copies are reported and retained even with force; resolve those
manually. The retired executor skills are the other exception: an edited or
unverified file of theirs is kept as yours, no longer managed, and reported
without failing the update. Update does not change historical docs or Issue records.

Destructive changes preserve old L, old B, and original metadata in a
unique `.mulix/.backups/update-*/` directory (`local/`, `baseline/`,
`install-state.json` if it existed). The first snapshot is not overwritten;
backup failure stops replacement/deletion. Paths are printed even when a
later operation fails. Backups and conflict files have local ignore rules;
no-op updates create no backup. LF/CRLF versions of the required final ignore
rules are accepted without rewriting existing bytes. Inspect these snapshots for manual recovery
and retain them until satisfied; there is no automatic whole-run rollback.
Conflicted/blocked updates and I/O failures return nonzero and report
completed work rather than claim overall success. A `partial` outcome names
mutations already completed within the failing file and the stage that failed;
it is not a successful whole-file commit. If forced retirement of an obsolete
pending file (other than the retired exporter above) deleted L/B before
metadata saving failed, repeat explicit force to finish retirement; normal
retry stays blocked and candidates are retained.
Windows case-only path aliases share managed/shipped identity, and excluded
overrides remain excluded regardless of directory casing.

State, active, and resource writes prepare a same-directory unique file,
write/sync/close it, then replace the target without first truncating the
old file. **No multi-session lock, concurrent-writer isolation, or
cross-file transaction is provided**. In particular, Go does not guarantee
atomic rename on non-Unix platforms: this is not an absolute all-Windows-
filesystems atomicity promise.

### Agent hosts

Skills are installed per host. Select one or more hosts when invoking `setup-mulix`.

| Host | Skills directory | Enforcement | Bootstrap |
|------|------------------|-------------|-----------|
| `claude` (Claude Code) | `.claude/skills/` | PreToolUse hook + guards | — |
| `codex` (Codex CLI) | `.agents/skills/` | `apply_patch` PreToolUse hook (after you trust the project and approve it in `/hooks`) + guards | mulix section merged into `AGENTS.md` |

Every host receives the same skill set: the `mulix-*` phase skills,
the `mulix-using` bootstrap skill, and every embedded superpowers
skill. mulix's own skills are written per host — wherever they state
the project skills directory they name the installing host's
directory.

`.agents/skills/` is the project skills root Codex scans from any working
directory up to the repository root; Codex loads the project's `AGENTS.md`
unless the project is marked untrusted, so setup merges a mulix section
there that names the entry skill and the hook's boundary. In Codex's `workspace-write` sandbox `.agents/` and `.codex/`
are read-only, so run `setup-mulix` and `mulix update` outside that sandbox
or approve the escalation.

`mulix update` keeps every host tree the project installed (it derives
them from installation metadata and baseline skill footprints, falling
back only to exact current/legacy entry footprints), so no project grows
a tree for a host it never selected; a user's own skills under
`.agents/skills/` are not evidence of a Codex install. Without
host evidence it asks for explicit selection through `setup-mulix`, not default Claude.
A Codex project's `AGENTS.md` section is refreshed only when its canonical
entry is ready; blocked migration does not point it at a missing entry.
To add a host to an existing project, re-run `setup-mulix` and select that host (idempotent — it fills in only what's missing).

**DeepSeek Harness (`dsh`) is retired** ([ADR 0004](docs/adr/0004-codex-replaces-deepseek-harness.md)).
Setup refuses `--host dsh`. In a project that still has a dsh install, `mulix update`
retires it: files under `.dsh/skills/` that equal their baseline are backed up and
removed, locally edited ones are kept and listed as `retained` (no longer managed),
unresolved dsh conflicts lose their record but keep the local file and conflict
material, and the `AGENTS.md` mulix section goes unless Codex is installed. Update
never installs Codex in its place. If dsh is the only host, update changes nothing and
asks you to run `setup-mulix` with `codex` or `claude` first.

## Everyday commands

```
mulix new "<title>"              # create a change and its branch, starts in specify
mulix state show [--change ID]   # see the current phase and what can happen next
mulix state set <field> <value>  # record an artifact path or flag (does not change phase)
mulix state transition <event>   # run guards, then advance the phase if they pass
mulix state select <change>      # set the active change for commands that omit --change
mulix guard <event>              # diagnose guards read-only; not needed before a transition
mulix status                     # list every change and its phase
mulix handoff                    # summarize local evidence and the next action on resume
```

`--change ID` is accepted by `state show`, `state set`, `state
transition`, and `guard`; each defaults to the active change, which
`state select` sets. In a Git worktree, `mulix new` creates the branch
`feat/<change-id>` at the current HEAD and switches to it, carrying uncommitted
changes; `--branch <name>` names it instead, and an existing branch is refused.
Outside Git it creates no branch.

`mulix state transition --force --reason "recovery explanation"` can bypass
ordinary readiness for a legal transition, recording failed checks, the
reason and time. It cannot bypass tracker sync or a recorded clarification
blocker, and is not available for `archive-feedback` or `archived`.
`state show` reports the override count.
Receipts, integration records, and override records are not settable through
`state set`.

Settable fields: `design_track` (`bounded|architectural`, only upward; the
`spec-complete` and `design-skipped` transitions record it), `design_path`,
`design_approved`, `execution_method` (`subagent-driven|inline|parallel`; by
default the track picks inline or subagent-driven, and only your request for
`parallel` changes it), `archive_confirmation`
(a local merge's archive choice), `spec_approved` (in specify) and
`commit_authorized` (in tasks or build). Legacy can also set `spec_path`,
`tasks_path` and `report_path`; native paths are pinned.

`mulix hook` is the `PreToolUse` entry point Claude Code and Codex invoke; you
won't normally run it by hand. Its command string stays `mulix hook`, because
Codex's hook approval is bound to it.

## Resume without repeating verified work

`mulix handoff` uses the session's effective change. It shows the spec,
design, plan and owning ledger, then the first unfinished task in approved
order during Build. The ledger alone is not evidence: closure must agree
with the qualifying task receipt. A task with an unrecorded current receipt
is closed in the ledger without re-running it. Before a build's first task
run there is no ledger yet; handoff starts at Task 1. `--change ID`
inspects a different change without selecting it; `--json` gives the same
local view in a machine-readable form.

A native task's `## Blocked by` section names its blocking tasks by their
exact titles, or reads `None (can start immediately)`; `tasks-complete`
refuses a title that is not an active task's. A legacy plan's
`**Blocked by:**` line uses `none` or active `Task N` IDs, and a missing or
unclear hint calls for inspecting the plan, not assuming readiness.
The `ready:` line lists every task whose blockers have verified completion:
the frontier the `parallel` executor dispatches from, after it checks that
the tasks share no files, fixtures or services. Neither the view nor
its `ready` status runs tests, approves work, verifies remote snapshots, or
proves integration. Use the normal phase skills and guards.

[Triage](assets/skills/mulix-using/references/intake.md) applies only to raw
incoming requests. Spec-derived tasks resume their existing change, and
`ready-for-agent` never replaces a gate or authorizes a mutation. See the
[controlled pilot](docs/verification/third-batch-pilot.md) for the measured
comparison protocol.

## Amend an existing change

When the goal is unchanged and the change is still unarchived and pending
integration, approve an amendment before touching approved inputs:

```sh
mulix amend tasks --reason 'Update a check to depend on the existing behavior' --dry-run
mulix amend tasks --reason 'Update a check to depend on the existing behavior' --expect TOKEN
```

Choose the earliest affected phase: `specify` for requirements or acceptance;
`design` for a revised approach; `tasks` for dependencies or test mapping. Implementation-only work
continues to use `archive-feedback` or `verify-fail` where appropriate. The
amendment keeps the change ID, integration target and published Issue identities.
It records the reason and retired evidence without editing a spec, task or
Issue or running any tests. A normal amendment keeps the active task set.
Use the original Issue, separate edit authorization, and a confirmed snapshot
sync for remote revisions. Unreachable or drifted
Issue inputs block progression. For pre-2A work without a recorded plan
checkpoint, verify the original task set using matching pre-2A execution
records or the existing bound Issues before amending. An unverified
live draft is not an approved baseline. A request that merges after a
return to Build still prevents amending the already integrated change.

By default every task needs evidence again. For a dependency-ordered native
plan, `--from-task N` preserves an earlier prefix only when the human confirms
its dependencies are unaffected and the evidence still matches the same spec,
prefix, definitions of the suites it ran, and mapped tests. The original receipts keep their original
run versions. A legacy combined-plan edit requalifies all affected plan tasks.

### Add, replace, withdraw or reorder tasks

`Task N` is a stable ID, not a position. Before revising the task files, pass
`--task-order` to a Tasks amendment. The list names the desired existing IDs
in execution order and uses `new` for each fresh task. Starting with tasks
`1,2`, the following inserts a new Task 3 between them:

```sh
mulix amend tasks --task-order 1,new,2 --reason 'Add a prerequisite check between the existing tasks' --dry-run
```

Confirm the exact preview, then repeat with `--expect TOKEN` in place of
`--dry-run`. Omit an existing ID to retire it. For a split or merge, omit the
replaced IDs, include one `new` per replacement, and record the relationship
in the reason. IDs are never recycled. If earlier inputs need revision too,
finish those approvals first, then preview the structural amendment in Tasks.

Read `task_order` in `mulix state show`. Use stable IDs in file names,
headings, mappings, `--task N`, `task-N` Issue selectors, and the execution
ledger. Legacy combined plans list headings and declarations in the approved
order. Native plans keep surviving file paths, and leave retired documents
and bindings as history. Prior evidence can stay eligible only for an unchanged
native prefix with confirmed dependencies; `--from-task N` can invalidate it
earlier. Retired tasks and their receipts never qualify new ones.

For a remote tracker, the amendment makes no remote edits or closures.
Publish only the new drafts through the usual separately authorized preview
and `--expect` flow. That flow also closes each retired task's open Issue as
not planned, after a comment naming the tasks that supersede it and the
amendment's reason; a retire-only amendment runs it for that alone. Keep surviving Issue identities and apply authorized
edits to their original snapshots. If a revised plan is still in Tasks, you can supersede it to withdraw an
unpublished reservation without creating an Issue. Its ID stays retired.
If creation was attempted but the outcome is uncertain, reconcile the pending
intent before changing that scope or publishing another batch.
The forward gate checks exactly the active Issue snapshots. A retired Issue
is historical, not an active task to synchronize or close as completed.

## Integration and archive

Entering `archive` means verification succeeded, not that the change has
been integrated. Confirm the exact repository and destination branch before
local merge or PR/MR creation. This target is independent of the Issue tracker.
For a local merge, preview and confirm the target in Archive:

```sh
mulix integration target local main --dry-run
mulix integration target local main --expect TOKEN
```

For a GitHub or GitLab delivery, use `integration target github` or `gitlab`
with an explicit base, `--host` and `--project`. A replacement target requires
a fresh preview and confirmation. After obtaining separate commit authorization
and committing, run `mulix verify` if needed, commit the change's record, then
run `mulix integration prepare`. Preparation refuses, listing the paths, while
the record has changes Git has not committed, and pins HEAD as the candidate.
For a GitHub or GitLab delivery on the tracker's own host, preparation prints
a `Closes #N` line for the spec Issue and each active task Issue; put them in
the request body so merging it closes those Issues.
Preparation checks the actual tested inputs against the commit, including
authored tests; Git status and a matching HEAD alone are insufficient. Go
suites fingerprint ignored Go build inputs and reject such inputs outside
the commit. Keep other suite inputs and fixtures tracked, too; ignored
external dependencies are not proof of a reproducible checkout. A commit
that changes only the change's runtime directory, such as the record commit,
keeps the verification current: runtime files are outside the implementation
hash, and the contract and review bind their content. If a
checkout filter changed the tested bytes, obtain verification on the exact
committed inputs instead of forcing a match.

For a forge, record the selected PR/MR with `mulix integration link <number>`.
An open or closed-but-unmerged request does not qualify. The merged record must
identify the exact tested head and destination, including for a squash. For
a local merge, keep the same project context and verify the actual target
result if a merge changed the revision or worktree inputs. A previously merged
in-flight change may use `prepare --adopt` (local verified candidate) or
`link --adopt` (exact already merged PR/MR); neither command invents evidence
or touches Git refs or the forge.

A PR or MR the forge reports merged is the archive choice: run
`mulix state transition archived`. A local merge needs the human's explicit
choice first: `mulix state set archive_confirmation confirmed`.
Failures leave the change unarchived. Keeping work or opening a PR is not a
release or a deploy. Implementation-only feedback while waiting uses
`mulix state transition archive-feedback --reason "..."` to return the same
change to Build and invalidate final verification and preparation. Re-review
and verify the corrected implementation; scope or acceptance changes need a
separate decision. Historical archives remain readable without new evidence;
all new archives must prove integration through the existing stage.

## Verifiable acceptance (P0)

Before `tasks-complete`, configure project-owned `.mulix/quality.yaml` using the
installed `quality-template.md` ([source reference](assets/templates/quality-template.md)).
Each suite declares an argv command, project-relative cwd, timeout and `go-json`
or generic JSON-lines adapter. Every configured suite is mandatory at final
verification; declare nested modules and integration suites explicitly.

Suites may also live in `.mulix/quality.d/*.yaml`: each file holds only a
`suites:` list, read after those of `quality.yaml` in file-name order, and
`quality.yaml` keeps the `schema`. A suite ID names one suite across all the
files; any other entry in that directory is refused. When concurrent changes
each add suites, give each change or domain its own file there: branches that
add different files merge without conflicts.

`quality.yaml` may also declare one `preflight` (argv, optional `cwd` and
`timeout_seconds`): the project's own check that the databases, ports and
buckets the suites need are up. `mulix verify` and `mulix verify --named` run
it before any suite; a failing preflight records nothing and leaves the
earlier result in place, since an environment that is not ready is not a test
result ([ADR 0013](docs/adr/0013-verify-named-run-then-review.md)).

A task run (`mulix test run`) executes only the suites that hold the tests it
names. In each non-Karate suite it sets `MULIX_TESTS` to the identities named
there, one per line, exactly as the suite reports them. A suite command that
reads the variable can run only those tests, for example:

- Surefire: `-Dtest=Class#method` per identity;
- Vitest: a test-name filter;
- `go test`: the packages and `-run '^(TestA|TestB)$'`.

A command that ignores the variable still runs whole, and the run names the
suite and how many tests it ran beyond the named ones. `mulix verify --named`
sets the variable the same way to every test the change names; the final
`mulix verify` never sets it, so every suite runs whole there.

The trade-off: a task's GREEN proves only its named tests. Regressions in the
rest of a suite surface at the final `mulix verify`, which returns the change
to build.

Verification runs in three steps (ADR 0013): `mulix verify --named` runs the
tests the task receipts registered and the mapped ones and judges each
criterion; the two-axis review follows; after approval, the final `mulix
verify` runs every suite once. It holds a machine-wide lock first (in the user
cache directory, or `MULIX_LOCK_DIR`), so only one final run uses a machine at a
time; a second one waits and names the holder. A retry on unchanged inputs
after a final run that did not pass reuses the suites it executed and passed,
reruns the rest, and marks a suite that failed before and passes now as unstable;
`--fresh` reruns everything. The report keeps these runs in its `## Quality
runs` section: the latest in full, each earlier run on one line.

- spec.md: on the native layout, the spec Issue itself (ADR 0009). Its H1
  `# Spec: <outcome>` is the Issue title; the body keeps the template's
  sections, and each acceptance criterion reads `- **AC-NNN** (US n) <observable
  result>` with every user story covered. Legacy single-file changes keep one
  `mulix-acceptance` YAML fence, AC → FR + observable expectation.
- Native task documents are the task Issue: the H1 `# <area>: <behavior>` is
  its title, without a task number or change ID, and the body has exactly
  `## What to build`, `## Acceptance criteria` (`- [ ] AC-NNN <text>` lines
  quoting the spec) and `## Blocked by`. `tasks-complete` refuses an unknown
  criterion, a criterion whose text differs from the spec, and a criterion no
  active task delivers. Tasks declare no tests: each `mulix test run` names its
  tests as `--test suite:file:identity` and the receipt keeps them; a CHECK also
  gives `--reason`. Legacy changes keep one `mulix-tests` fence in the combined
  `tasks.md`, mapping each TC to an AC/task, point, Given/When/Then, suite,
  emitted test identity and source file, covering every AC and task.
- Native `report.md`: before `mulix verify --named`, an `## Acceptance mapping` section
  maps each acceptance criterion to tests the task receipts registered or to
  final-only Karate scenarios, one ``- AC-001: `suite` `identity` `` line each.
  `mulix verify` judges each criterion by its mapped tests and fails, listing
  them, when one has no passing mapped test.
- `report.md`: one `mulix-review` YAML fence, reviewer reference, `result: approved`
  and `blocking: []`. Review the actual intended delivery (including
  uncommitted files) and acceptance, then run `mulix review` to bind the
  report's verdict to that content; state keeps only the binding. A report alone
  cannot qualify an existing unarchived change. Historical archives stay readable.
- Review is bound to contents and acceptance, not to a Git SHA. A commit-only
  change permits review reuse but still requires current execution evidence.
  Rerunning tests cannot approve changed content. Review recording is not
  reviewer identity authentication or authorization to commit, push or merge.

```sh
# Build phase, one slice at a time: write a test, then (native: name the tests)
mulix test run --task 1 --stage red --test unit:value_test.go:example.com/m#TestValue
# Implement without changing the test or approved contract, then:
mulix test run --task 1 --stage green --test unit:value_test.go:example.com/m#TestValue
# The next slice's GREEN names its new test and every test the task named before:
mulix test run --task 1 --stage red --test unit:value_test.go:example.com/m#TestZero
mulix test run --task 1 --stage green --test unit:value_test.go:example.com/m#TestValue \
  --test unit:value_test.go:example.com/m#TestZero
# Close each verified task in the ledger the first run wrote: - Task 1: complete
# A documentation task, or behavior delivered before the change was
# registered, uses --stage check --reason; mulix verify lists those tasks.
mulix state transition build-complete
# Map each AC to its tests in report_path and run the change's named tests,
# then obtain one whole-change review, write its verdict and bind it to the
# reviewed content; then run every suite once.
mulix verify --named
mulix review
mulix verify
mulix state transition verify-pass
# Archive asks once to push and open the PR; the merge is the human's.
```

A task records one RED→GREEN per slice ([ADR 0011](docs/adr/0011-slice-evidence.md)).
A successful RED means the runner observed every named test fail; a test that
passes before the implementation tests existing behavior. A GREEN names every
test of its RED and of the task's previous GREEN, and is refused once the RED's
test files change. The task closes on its latest GREEN. Receipts recorded
before slices keep the rules they were recorded under. A RED retains the
subprocess's nonzero exit. Infrastructure failures, empty suites,
all-skipped/missing mapped tests, malformed streams and false PASS text fail
closed. Incomplete/failed retries supersede old successes. Corrective
`verify-fail` and new `build-complete` cycles invalidate earlier final verification
without erasing task provenance. Receipts in existing
state.yaml bind physical project, change, spec/plan, test files and source; a
task receipt binds the definitions of the suites it ran, so a suite another
change adds leaves it valid, and the final run binds the whole policy
([ADR 0012](docs/adr/0012-suite-bound-receipts.md)). When a suite a task ran
changes, take only its GREEN again: the RED stands while the task's test files
are unchanged, and `mulix handoff` lists those tasks. A receipt recorded before
that is matched against the policy versions in the project's Git history.
Full streams live in private system scratch, while existing reports retain
summaries and state retains per-test counts/identities and stream digests.

Final verification also binds the report and Git revision; a later revision
that adds only the change's record still matches. Source, policy,
contract or report changes stale normal verify/archive acceptance; only the
legacy parser normalizes verified checkbox-only progress. `mulix verify` can refresh evidence in not-yet-archived
archive phase after authorized finishing changes. If it fails there,
`mulix state transition verify-fail` returns to build; already archived changes
cannot reopen through that event. Existing v2 state remains readable, but continuing old work requires
the new contracts/receipts; historical archived examples are not rewritten.

This is not the product-quality ceiling: only declared suites and mapped cases
are checked. Ignored inputs/external dependencies, assertion adequacy, CI and
native-platform/real-host qualification still need their own controls (P1/P2).

## Templates

Setup installs `assets/templates/*.md` in `.mulix/templates/`. The
`spec-template.md` is the spec Issue: a `# Spec: <outcome>` title and Matt
Pocock's to-spec sections, with acceptance criteria hung on the user stories;
`constitution-template.md` mirrors spec-kit's format. For native plans,
`issue-task-template.md` is the bare skeleton of each `NN-short-name.md`: the
title and Matt Pocock's to-tickets sections; `mulix-tasks` says how to fill
them. The filename's number is the task's identity. For the first plan,
number from 1 without gaps. After a structural amendment, use the approved
stable IDs, which may be nonconsecutive and out of numeric order. Record
`- Task N: complete` in the owning ledger; don't change task Markdown to
record progress.

An existing legacy change's plan is one combined `tasks.md` with ordered
`## Task N:` sections; no template writes a new one. Mark only verified steps
`[X]`; leave skipped steps unchecked, including any unauthorized commit.
Checkboxes and the legacy plain completion line are progress, not runner
evidence.

An architectural change requires an owned written design at approval; an
existing change already past Design does not need a retroactive design or
signature. Task headings outside code fences and the acceptance mappings drive review,
brief extraction and verification.

The phase skills (`assets/skills/mulix-*`) are thin and stay within 80 lines,
with edge paths in `references/`. They invoke the embedded Matt Pocock
skills, and each adds only what mulix needs around a sub-skill — where output goes, which paths
apply, and how the phase's gate replaces the sub-skill's own hand-off.

## Presets

A preset overrides one or more of mulix's bundled templates
(`spec-template`, `issue-task-template`, etc). The override stack, checked in
order, is:

```
.mulix/templates/overrides/<name>.md   (project override, always wins)
installed presets, by priority          (lower number = higher precedence)
embedded bundled template             (core used by preset resolve)
```

Currently `preset resolve` uses embedded core content, not local edits to
`.mulix/templates/<name>.md`. Aligning those core sources is deferred to a
separate change; this update work does not fix that behavior.

A preset is a directory with a `preset.yml` manifest plus the template
files it declares (see `internal/preset/manifest.go` for the exact
schema). Each declared template can compose with the layer below it via
`strategy: replace|prepend|append|wrap` (`wrap` substitutes a
`{CORE_TEMPLATE}` placeholder), the same four strategies spec-kit's own
preset system uses.

```
mulix preset add <dir-or-https-zip-url-or-catalog-id>
mulix preset list [--all]
mulix preset info <id>
mulix preset resolve <template-name>      # print what mulix would actually use
mulix preset set-priority <id> <n>
mulix preset enable|disable <id>
mulix preset remove <id> [--purge]
mulix preset search <query>               # searches the bundled + configured catalogs
mulix preset catalog list|add|remove
```

`preset add` accepts a local directory, an `https://` URL to a zip archive
(GitHub's "Source code (zip)" layout is handled automatically), or a
preset id already listed in the bundled or a configured catalog. mulix
ships with no bundled preset content yet (unlike spec-kit's lean/
constitution-sync), so the bundled catalog is currently metadata-only.

## Publish and synchronize bound Issues

Only native GitHub/GitLab changes use these commands. They use the
change's pinned host, project and Issue identities through the caller's
`gh` or `glab` authentication, not the ambient Git remote or default CLI
project. Markdown and legacy need no tracker options or network access.

1. **Specify:** write the local spec draft. Run `mulix tracker publish spec
   --dry-run`, review the exact target, title and body, then after explicit
   approval run `mulix tracker publish spec --expect TOKEN`. The spec
   confirmation is that approval.
2. **Revise:** for a bound spec, make any authorized edit on its authoritative
   Issue, preserving the binding marker. Review `mulix tracker preview spec`
   and get confirmation before `mulix tracker apply spec --expect TOKEN`.
   Apply writes only the local snapshot: the remote title as its H1, then
   the remote body. Use the same `preview`/`apply` pattern
   for `task-N` as appropriate. If local changes conflict, review a new preview
   with `--backup-local` and pass that flag and token to apply. An old token
   cannot approve new content or another Issue.
3. **Tasks:** write one draft per task using the per-task template. Run
   `mulix tracker publish tasks --dry-run`, then after exact authorization
   `mulix tracker publish tasks --expect TOKEN`. The plan publishes each
   task under the spec Issue, titled by its H1, with a generated `## Parent`
   section naming the spec Issue ahead of the body, and links it to the
   tasks its `Blocked by` section names. Pending
   publication or links use a fresh dry run for reconciliation; it never
   blindly retries creation. A bounded change one task delivers skips this
   step: `mulix state transition tasks-complete --single-task` makes the spec
   Task 1 and its Issue the only ticket. `mulix amend tasks` plans it again
   with cards if it must be split.

The spec and every task Issue are created with the `ready-for-agent` label,
and archive's follow-up Issue for deferred review findings with
`needs-triage`. A dry run stops if the project lacks the label it needs;
`setup-mulix` checks for both and, with `--create-label` after the user
authorizes it, creates the missing ones. mulix never creates a label
implicitly or re-adds one a human removed.

Publication is not automatic: it follows a content confirmation, and needs a
separate authorization only in a change that is not autonomous. Specify and
design exits (including `design-skipped`) recheck the
verified spec; from `tasks-complete` through `archived`, the forward gates
also check the exact set of bound task documents. Missing, inaccessible,
replaced or drifted bindings block the transition before any force override.
A binding drifts when the local document or the Issue's title or body
changes; labels, state and comments are not part of the snapshot.
`verify-fail` returns to Build locally without checking the remote.

### Optional Issue close

- **Task:** in active Build, after the real current GREEN/CHECK receipt and
  its matching native ledger entry, run `mulix tracker close task-N --dry-run`.
  With separate explicit authorization, run `mulix tracker close task-N
  --expect TOKEN`.
- **Spec:** after `archived` succeeds, run `mulix tracker close spec --change
  ID --dry-run`. With separate explicit authorization, run `mulix tracker
  close spec --change ID --expect TOKEN`. Use the explicit archived ID after
  global active is cleared; a session bound to a different change may not
  mutate it. Failure to close leaves the local archive intact; review a fresh
  dry run before retrying. GitLab hosts must support WorkItem closure; there
  is no fallback mutation through a reusable IID.

- **All:** after `archived` succeeds, `mulix tracker close all --change
  ID --dry-run`, then with one explicit authorization (none for an autonomous
  change) `--expect TOKEN` writes the archive timeline: a `needs-triage`
  Issue collecting the review's deferred findings and waivers, if any, with a
  textual `## Parent`; a `Landed in <sha> (PR #X)` comment and closure for
  each task Issue still open; then one summary comment on the spec Issue and
  its closure. Issues the merged request closed are left alone, and each write
  carries a marker, so a rerun plans only what is missing.

Closing an Issue is optional and does not run tests, authenticate review,
prove target-branch integration, or replace archival confirmation. Tokens
bind exact operations and evidence; they are not human identity or consent.

## Development

```bash
go build ./...
go vet ./...
go test -count=1 ./...
go -C examples/todo-cli test -count=1 ./...
bash scripts/smoke-e2e.sh       # bounded and architectural changes in throwaway Git repositories
bash scripts/smoke-sessions.sh  # multi-process sessions and stale-state gates
bash scripts/smoke-update.sh    # update/rename/conflict/accept; needs Python 3
bash scripts/sync-superpowers.sh <superpowers-dir>   # re-vendor superpowers
bash scripts/sync-mattpocock.sh <mattpocock-skills-dir>   # re-vendor Matt Pocock skills
```

Module: `github.com/z-fenix/mulix-coding`, Go 1.27.

For the mandatory full/vet/race/Python/coverage/final-artifact suite, use
[`scripts/quality.py` as documented in docs/quality.md](docs/quality.md).
It records real exits and raw logs, tests installation/upgrades in private
prefixes, and rejects unapproved skips or stale source/artifact evidence.
The pinned-tool six-platform native workflow ends in **P1 required**;
writing the workflow does not activate remote branch protection.

## Build, install, release

The native developer build needs Bash, Git and Go. The release/installer
wrappers additionally need Python 3.10+ (standard library only); installing
an existing verified bundle needs neither Git nor Go.

```bash
bash scripts/build.sh          # bin/mulix; MULIX_VERSION, git describe, or "dev"
bash scripts/build.sh test     # developer build + go vet + go test
bash scripts/release.sh        # six targets in NEW dist/mulix_<version>/
bash scripts/release.sh --dry-run  # plan only: no build or acceptance evidence
bash scripts/install.sh --bundle /path/to/bundle --prefix /chosen/bin
bash scripts/install.sh --source /path/to/checkout --prefix /chosen/bin
```

Release output includes a source/version/architecture-bound manifest and
checksums. Existing output directories are refused, never cleared. Both
installation modes stage and version-check before atomic replacement;
failures preserve the previous executable. Explicit installation without
`--source`/`--bundle` retains the remote source-clone default to `~/.local/bin`.
See [quality and delivery boundaries](docs/quality.md) before publishing:
use the same bundle that passed the native matrix, not a fresh rebuild.

