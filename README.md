# mulix-coding

A Go CLI for spec-driven development with an enforced phase state machine,
guard-check gating, `PreToolUse` write hooks, and bundled skills for **Claude
Code** and **Codex**:

- **Phase state machine and guards** — explicit phase transitions backed by
  guards, recorded commits and final runs, plus `PreToolUse` hooks that
  block out-of-phase `Write`/`Edit` (Claude Code) and `apply_patch` (Codex)
  calls.
- **Templates, constitution, and presets** — project-owned constitution,
  spec/task/quality templates, and a layered template preset override system.
- **Bundled skills** — `mulix-*` phase skills, four of them generated from
  [Matt Pocock's](#embedded-matt-pocock-skills) flow, with retained artifacts
  under `.mulix/.runtime/` and transient output in context-scoped system
  scratch. Every `SKILL.md` `description` is written as trigger conditions
  only (never a process summary).

For GitHub or GitLab delivery changes, use the
[bound Issue workflow](#publish-and-synchronize-bound-issues). Markdown
changes do not need a remote.

## The workflow

Start with [`mulix-using`](assets/skills/mulix-using/SKILL.md). It routes each
request: a discussion stays read-only; an authorized exploration (spike) uses
`prototype` and `research` in private scratch, never a repository branch; and
delivery registers or resumes a change. When you decide to ship a spike,
register a delivery change: reuse prototype source only after a test failed
without it on the delivery baseline. A prototype's passing tests and approvals do
not carry over.

### Workflow

Every change follows one flow
([ADR 0018](docs/adr/0018-one-flow-on-matts-skills.md)); `mulix new` pins it as
`workflow: v3` in the change's state:

```
specify → [tasks] → build → verify → archive
```

| Phase   | What happens | Artifact |
|---------|--------------|----------|
| specify | a reported defect is reproduced first (`diagnosing-bugs` for a hard one) and its result becomes the problem and an AC; `grilling` with `domain-modeling` asks only product decisions (behavior, scope, acceptance, test seams) until none is open and settles the design, with `codebase-design` where an interface changes; the agent decides the bookkeeping itself and lists it under Assumptions; with a single task you confirm the delivery here | `spec_path` with Implementation and Testing Decisions; glossary and ADR updates |
| tasks   | only with several tasks: vertical slices with `Blocked by`, seams and module-level interfaces, then you confirm the delivery, spec and cards together, and the Issues are published | per-task Markdown in `tasks_dir` |
| build   | a single task in the build session, several with a fresh subagent and worktree each and independent ones in parallel, at most three: `tdd` with the project's own test commands, then a commit that `mulix task done` records, and a review of each task as it lands that holds nothing up; the target branch is merged in and the documents the change affects are updated before it leaves build | code, tests and one recorded commit per task |
| verify  | acceptance mapping, then one two-axis review (Standards, and Spec judged on the mapping), then one final full-suite `mulix verify` that judges each AC; a human may waive a failure the base commit has too, may let the change owe a suite whose environment is missing, and decides how the change goes on when the third re-review still blocks | `report_path` and the current final run |
| archive | push and open a PR with a `pr` body and its `Refs` and `Closes` lines (local Markdown: one question, merge, PR or keep); you merge it; prove the merge, pass each owed suite after it, then close what the merge left open | Git or PR/MR integration evidence |

A change with several tasks leaves specify by `spec-complete`. A change that one
task delivers leaves by `single-task` straight for build: the spec is Task 1, so
it has no task card and publishes no Issue, and its PR lists the acceptance
criteria with their results. `mulix amend tasks` plans it again with cards if it
must be split, and starts over in tasks. Pure documentation, and chores that
touch no product code, may ship without a registered change.

This mulix reads no unfinished change of workflow v2: finish those on v0.8.0
before you update. `mulix status` still names the archived ones, and `mulix
update` changes nothing while any worktree of the repository has an open one.

You start none of the phases yourself: the agent invokes the phase's skill and
goes on until it needs you. Rules every phase shares (transitions run their own guards, what
waits for you, tokens and drift, scratch) are written once, in
`mulix-using`'s [shared
rules](assets/skills/mulix-using/references/shared-rules.md).

A change stops for you at two fixed points. The first is the **delivery
confirmation**: one yes to the exact spec and, with several tasks, their cards,
recorded by `mulix approve`. It covers the change's Issues, commits, worktrees,
pushes of its branch and its PR, so the agent asks for none of them again. The
second is merging. A changed text ends the confirmation: entering build,
publishing Issues and `verify-pass` refuse until you confirm again, and
`--force` does not get past that. Waivers, owed suites, a third re-review that
still blocks, and product questions that touch the spec or are hard to undo still
come to you. The agent answers any other product question with a **provisional
ruling** and goes on: the PR lists these first, and merging accepts them
([ADR 0019](docs/adr/0019-stop-less-review-earlier.md)).

A project may put a [merge queue](#merge-queue) before its target branch. Then
nothing merges that a run of every test has not passed on, and you may approve
merges once for all in the constitution, for every change that touches nothing
sensitive. When several changes are under way, start `/mulix-lead` in a session of
its own: it hands out the work, runs the queue, writes no code, and brings you what
needs you in one message.

### Layout

Run `mulix state show` for the current change's workflow, layout, tracker and paths.
`mulix new` requires `.mulix/tracker.json` (configured by `setup-mulix`) and
pins `runtime-issues-v2` and the project's tracker:
`.mulix/.runtime/<change>/spec.md`, `issues/NN-short-name.md` (one file per
numbered task), and `report.md`. Markdown is local-only. GitHub/GitLab use
these paths for drafts, then retain snapshots of the bound authoritative Issue
bodies. Changing the project default affects future changes only.

The runtime directory also holds `state.yaml` and authored Karate sources in
`tests/`. Progress is Git's: a finished task is the
commit that `mulix task done` recorded in `state.yaml`. New changes start with an empty
`tests/`; it holds only authored Karate `.feature` entries and helpers.
The spec, task cards, report and `tests/` are the change's record:
archive commits them with the change, so they stay on the main branch after
the merge. `state.yaml` stays local; setup ignores it in `.mulix/.runtime/.gitignore`.
Visual companions, diagnostics, ad-hoc RED/rerun logs, verification tooling,
migration manifests and build binaries go in private context-scoped system
scratch.

Projects that opt into Karate use the `karate-jsonl` suite described in the
[quality policy template](assets/templates/quality-template.md). `mulix
verify` runs every feature entry of the change plus the other mandatory suites;
the template shows how to run one while building. Supply the pinned
RC1 JAR separately; setup and `mulix update` do not install Java or a JAR.

Changes use a local-calendar-date ID, for example
`2026-10-14-add-login`. Collisions get `-2`, `-3`, etc.

Two mechanisms provide workflow control from that state:

1. **Guards** check the defined artifacts, the delivery confirmation, the
   commit of every task and the actual final run. `state transition` runs them, after
   a separate remote-sync check that recovery `--force` cannot override; the
   remote tracker is read only there. `mulix guard` is a read-only diagnosis.
   Final verification runs every mandatory suite and binds the reviewed report.
2. **The PreToolUse hook** (`mulix hook`) checks Claude Code's
   `Write`/`Edit`, and every path in Codex's `apply_patch`, against the phase
   whitelist. From build on it also protects the published snapshots. In
   specify it
   also permits the glossary files and ADR directories
   that setup registered in `.mulix/domain.json` from the links in
   `docs/agents/domain.md`; without a valid registration it permits nothing extra. The check does not apply to
   other writers; use `tracker apply`, not another writer.
   Transient output is scoped to the resolved scratch directory:
   `verification/` in specify, where it holds the reproduction of a defect,
   and `verification/` or `migrations/` in build/verify. `state.yaml` is
   CLI-owned.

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
the final run the CLI recorded rather than handwritten pass claims. They do
not authenticate reviewer consent or prove assertions match product intent.
Additional project gates come from the project's constitution.
`state transition --force --reason "recovery explanation"` records readiness
bypasses, never makes an illegal phase/event legal and never creates test
qualification. Neither hook nor local records authenticate a writer controlling
the filesystem; this is not cryptographic attestation.

### Which mulix the host runs

Hook entries stay the plain command `mulix hook` (Codex binds its `/hooks`
approval to the command string), so hosts run whichever `mulix` comes first on
PATH, as do the session's shell commands. Hosts capture that PATH when a
session starts; Codex takes it from its shell snapshot of your interactive
shell. **Keep a current mulix first on PATH in your shell profile**, and start
a new session after changing it.

Setup and update record a **CLI contract** number in
`.mulix/install-state.json`. A mulix whose contract is lower than the project's
refuses the project: `context show`, `state show` and every other command that
resolves context fail, the PreToolUse hook denies writes on both hosts, and
Claude Code's session start says so. Each names the binary path and version that
ran. Setup and update also refuse to rewrite a project set up for a later
contract. `mulix context show` prints `cli_contract:`, and the bootstrap tells
agents to stay read-only when that line is missing.

## Multiple sessions in one checkout

Projects default to **legacy** mode. To opt in:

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
points to the archived change. Use `mulix context show --field runtime-dir`
for retained runtime artifacts and `mulix context show --field scratch-dir`
for temporary scratch output; both use the current session identity and fail
rather than falling back on an invalid binding.

`context show --json` includes an absolute `scratch_dir`, derived from the
project, change and session without creating files. It remains available for
a valid no-change context, whose `runtime_dir` is empty. Querying `runtime-dir`
alone without a current change fails; create/select a change before running a
plan. Scratch directories are private, temporary and not archived; do not use
one context's scratch as another context's output path.

Context files, hashed-ID binding files, and persistent lock files live under
`.mulix/context.json`, `.mulix/sessions/`, and `.mulix/.locks/`, ignored by local
rules installed by setup. Session-mode writes require unambiguous Windows path
components (no trailing-dot/space aliases), and relative targets use the same
physical-path policy as absolute targets. State updates use bounded native process locks. This
isolates context, **not source-file edits, Git branches, ports or databases**;
multiple sessions editing the same source still need coordination.

Setup merges SessionStart plus Write/Edit PreToolUse hooks without replacing
unrelated hook fields; ordinary `mulix update` never edits host settings.
An already-open session needs restart/resume or explicit `--session-id`.
Codex-only setups install no Claude hooks. Codex gives every shell command
`CODEX_SESSION_ID`, the same value its hooks receive as `session_id`; mulix uses it as the session
identity when neither `--session-id` nor `MULIX_SESSION_ID` is set.

## Embedded Matt Pocock skills

The flow is [Matt Pocock's](https://github.com/mattpocock/skills) (MIT; license
and version installed to `.mulix/mattpocock/`). mulix keeps it going from one
phase to the next and holds its gates. `setup-mulix` installs both kinds of
skill into the host's skills directory (`.claude/skills/` on Claude Code,
`.agents/skills/` on Codex):

- **Four phase skills are generated from upstream's outer skills**, with a few
  patches: the agent goes on by itself, the breakdown is confirmed with the
  spec, the spec has acceptance criteria, a fix is reviewed again, and the final
  run is judged on the acceptance mapping.

  | Phase skill | Upstream |
  |---|---|
  | `mulix-specify` | `grill-with-docs`, `to-spec` |
  | `mulix-tasks` | `to-tickets` |
  | `mulix-build` | `implement-spec`, `implement` |
  | `mulix-verify` | `code-review` |

  `mulix-archive`, `mulix-lead` and `mulix-using` are mulix's own.
- **Ten leaf skills that the phases call are copied verbatim** into
  `assets/mattpocock/`: `grilling`, `domain-modeling`, `codebase-design`, `tdd`,
  `diagnosing-bugs`, `prototype`, `research`, `pr`, `writing-for-agents` and
  `retro`. Only `tdd`'s pointer to the review stage changes. `retro` is the one
  you invoke yourself: run `/retro` after a change is archived for suggested
  fixes to the agent's environment, most severe first. It changes nothing and
  gates nothing.

`scripts/sync-mattpocock.sh <mattpocock-skills-dir>` regenerates both from the
pinned upstream commit `6634aff3416b6cd9cc6ac825ab68349096ff35eb`: `main` after
`v1.3.2`, not yet released upstream, so the installed `VERSION` reads
`1.3.2+6634aff3416b`. To change a generated `SKILL.md`, edit its patch in
`scripts/mattpocock/` and run the script again; its `references/` are ordinary
files. Every patch must match exactly once, and no phase skill may name an
upstream skill that is not installed. A sync that fails leaves every embedded
skill unchanged. The leaf skills' own mentions of such skills are only reported.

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
setup writes nothing remote.

This writes `.mulix/` (shared constitution, bundled templates, tracker
configuration, the Matt Pocock license/version files,
`.mulix/.runtime/.gitignore`, and the `active`-change marker once a change
exists), the skills for the selected agent hosts, and — for Claude Code —
merges `PreToolUse` and `SessionStart` hook entries into `.claude/settings.json`,
or — for Codex — an `apply_patch` `PreToolUse` entry into `.codex/hooks.json`,
without disturbing any hooks/settings you already have. The destination is
selected through the skill; an explicit force choice backs up differing managed
resources before replacing them for the selected hosts.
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

Baselines are verified **per file** against recorded SHA-256 digests (or exact
`B = N` bytes). Git carries the records but not the baselines, so a fresh clone
or worktree has no B and a checkout that merged an update has an old one. There
an L or N that matches the recorded digest is B: unmodified files update or
retire without force, and edits to the current N are kept. Edits to an older
release need B's content to merge, so they are blocked. Unknown or corrupt
baselines do not become trusted just because `L = B`. `L = N` can safely rebuild the baseline, after backing up a differing
old B. Digests are local consistency checks, not signatures or authentication
against a malicious local writer. Corrupt installation metadata is an error
even with force; repair it deliberately, not by treating it as an absent record.

Conflicts leave L and B untouched. Candidates live in
`.mulix/.update-conflicts/<content-id>/merged.md` and `incoming.md`, with a
pending record; retries preserve them. To accept one:

1. Read the reported candidate and incoming file, resolve manually, and
   put the chosen result in the reported **managed target** (not just the
   candidate). Remove this tool's conflict marker lines.
2. Run `mulix update --accept .mulix/templates/spec-template.md` (substitute
   the reported project-relative path; repeat `--accept` for more files).
3. Acceptance keeps your resolved L and advances B to pure N. It requires
   a pending update for the same incoming version; an unmanaged file
   without a pending record cannot be accepted this way. If the binary changed,
   finish with the matching version or explicitly choose force.

The spec and task parsers read `.mulix/templates/spec-template.md` and
`.mulix/templates/issue-task-template.md`, so `mulix update` checks their shape
and `--accept` refuses a resolution of either template that the parser cannot
read, listing each problem and keeping the pending update. Bracketed
placeholders count as content.

`mulix update --force` is an explicit discard decision: it backs up first,
then installs current N and removes obsolete managed resources. It cannot be
combined with `--accept`. Normal obsolete cleanup requires a trusted B and an
untouched L; when L is already gone, it only clears the old B and record. Templates/overrides, constitution, runtime data, backups, and
conflict candidates are outside the updater's obsolete-file ownership. Update
does not modify project docs or Issue records.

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
pending file deleted L/B before metadata saving failed, repeat explicit force
to finish retirement; normal retry stays blocked and candidates are retained.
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
the `mulix-using` bootstrap skill, and every embedded Matt Pocock skill.
mulix's own skills are written per host — wherever they state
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
back only to exact installed entry footprints), so no project grows
a tree for a host it never selected; a user's own skills under
`.agents/skills/` are not evidence of a Codex install. Without
host evidence it asks for explicit selection through `setup-mulix`, not default Claude.
To add a host to an existing project, re-run `setup-mulix` and select that host (idempotent — it fills in only what's missing).

## Everyday commands

```
mulix new "<title>"              # create a change and its branch, starts in specify
mulix state show [--change ID]   # see the current phase and what can happen next
mulix state set <field> <value>  # record an artifact path or flag (does not change phase)
mulix state transition <event>   # run guards, then advance the phase if they pass
mulix state select <change>      # set the active change for commands that omit --change
mulix guard <event>              # diagnose guards read-only; not needed before a transition
mulix status                     # list every worktree's changes, what each waits for, and which wait for you
mulix handoff                    # summarize local evidence and the next action on resume
mulix approve                    # record your one confirmation of the exact spec and tasks
```

`--change ID` is accepted by `state show`, `state set`, `state
transition`, and `guard`; each defaults to the active change, which
`state select` sets. In a Git worktree, `mulix new` creates the branch
`feat/<change-id>` at the current HEAD and switches to it, carrying uncommitted
changes; `--branch <name>` names it instead, and an existing branch is refused.
Outside Git it creates no branch.

`mulix state transition --force --reason "recovery explanation"` can bypass
ordinary readiness for a legal transition, recording failed checks, the
reason and time. It cannot bypass tracker sync or an amendment constraint,
and is not available for `archive-feedback` or `archived`.
`state show` reports the override count.
Task commits, final runs, integration records, and override records are not settable through
`state set`.

The only settable field is `archive_confirmation`, a local merge's archive
choice. The artifact paths are pinned by `mulix new`. `state show` reports the
delivery confirmation as `approval:`, with the files that changed since.

`mulix hook` is the `PreToolUse` entry point Claude Code and Codex invoke; you
won't normally run it by hand.

In a project with a [merge queue](#merge-queue):

```
mulix queue add                  # let the change merge with the next batch
mulix queue run [--place NAME]   # test and merge what waits, batch after batch
mulix queue remove               # take the change out again, also while its batch is tested
mulix queue waive                # record that a human lets a test or a lost list item pass
```

## Resume without repeating verified work

`mulix handoff` uses the session's effective change. It shows the spec and
plan, then during Build every task in approved order: finished, with
the commit that finished it, ready to start, or blocked and by what. It also
lists a blocked review's findings. A finished task whose commit the branch no
longer contains, after a rebase for example, is reported as `inspect`: record
the commit that holds its work with `mulix task done N --commit REV`. `--change ID`
inspects a different change without selecting it; `--json` gives the same
local view in a machine-readable form.

A task's `## Blocked by` section names its blocking tasks by their
exact titles, or reads `None (can start immediately)`; `tasks-complete`
refuses a title that is not an active task's.
The `ready:` line lists every task whose blockers are finished:
the frontier build dispatches from, in parallel once it checked that the tasks
share no files, fixtures or services. Neither the view nor
its `ready` status runs tests, approves work, verifies remote snapshots, or
proves integration. Use the normal phase skills and guards.

[Triage](assets/skills/mulix-using/references/intake.md) applies only to raw
incoming requests. Spec-derived tasks resume their existing change, and
`ready-for-agent` never replaces a gate or authorizes a mutation.

## Amend an existing change

When the goal is unchanged and the change is still unarchived and pending
integration, amend it before touching the confirmed texts:

```sh
mulix amend tasks --reason 'Update a check to depend on the existing behavior' --dry-run
mulix amend tasks --reason 'Update a check to depend on the existing behavior' --expect TOKEN
```

Choose the earliest affected phase: `specify` for requirements, acceptance or
the approach; `tasks` for task breakdown or dependencies. Implementation-only work
continues to use `archive-feedback` or `verify-fail` where appropriate. The
amendment keeps the change ID, integration target and published Issue identities.
It records the reason and the replaced final run without editing a spec, task or
Issue or running any tests. A normal amendment keeps the active task set.
It ends the delivery confirmation: revise the spec or cards, confirm them again
with `mulix approve`, then bring each published Issue to the confirmed text (see
[Publish and synchronize bound Issues](#publish-and-synchronize-bound-issues)).
Unreachable or drifted Issues block progression. A request that merges after a
return to Build still prevents amending the already integrated change.

By default every task is open again. For a dependency-ordered plan,
`--from-task N` keeps the tasks before it finished, with their commits; use it
only when the human confirms their dependencies are unaffected.

### Add, replace, withdraw or reorder tasks

`Task N` is a stable ID, not a position. Before revising the task files, pass
`--task-order` to a Tasks amendment. The list names the desired existing IDs
in execution order and uses `new` for each fresh task. Starting with tasks
`1,2`, the following inserts a new Task 3 between them:

```sh
mulix amend tasks --task-order 1,new,2 --reason 'Add a prerequisite check between the existing tasks' --dry-run
```

Review the exact preview, then repeat with `--expect TOKEN` in place of
`--dry-run`. Omit an existing ID to retire it. For a split or merge, omit the
replaced IDs, include one `new` per replacement, and record the relationship
in the reason. IDs are never recycled. If the spec needs revision too, amend to
specify first, then preview the structural amendment in Tasks; one confirmation
covers both.

Read `task_order` in `mulix state show`. Use stable IDs in file names,
`mulix task done N` and `task-N` Issue selectors. Surviving tasks keep their file paths, leaving retired documents
and bindings as history. Tasks stay finished only in an unchanged prefix with
confirmed dependencies; `--from-task N` can reopen it earlier. A retired task
and its commit never finish a new one.

For a remote tracker, the amendment makes no remote edits or closures.
After the new confirmation `mulix tracker publish` creates the new tasks'
Issues, reopens the closed one of a task that has to be built again, and closes
each retired task's open one as not planned, after a comment naming the tasks that
supersede it and the amendment's reason. One already closed only gets the comment.
Surviving tasks keep their Issues. If a revised plan is still in Tasks, you can supersede it to withdraw an
unpublished reservation without creating an Issue. Its ID stays retired.
If creation was attempted but the outcome is uncertain, reconcile the pending
intent before changing that scope or publishing another batch.
The forward gate checks exactly the active Issue snapshots. A retired Issue
is historical, not an active task to synchronize or close as completed.

## Integration and archive

Entering `archive` means verification succeeded, not that the change has
been integrated. On a GitHub or GitLab tracker the target follows from the
tracker's project: the branch `quality.yaml` names as `base`, or else the
project's default branch. Record another one, or the target of a project with a
local Markdown tracker, in Archive:

```sh
mulix integration target local main
mulix integration target github main --host github.com --project team/project
```

Commit the deliverable, run `mulix verify` if needed, commit the change's
record, then run `mulix integration prepare`. Preparation refuses, listing the paths, while
the record has changes Git has not committed, and pins HEAD as the candidate.
For a GitHub or GitLab delivery on the tracker's own host, preparation prints
a `Closes #N` line for each active task Issue and `Refs #N` for the spec Issue; put
them in the request body. Merging it closes the task Issues still open. The spec's
stays open until the change is archived.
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
choice first: `mulix state set archive_confirmation confirmed`. Unless the final
run ran every suite whole on exactly what merged, the full backstop must pass on
the merge result too (see [Verifiable acceptance](#verifiable-acceptance)).
Failures leave the change unarchived. Keeping work or opening a PR is not a
release or a deploy. Implementation-only feedback while waiting uses
`mulix state transition archive-feedback --reason "..."` to return the same
change to Build and invalidate final verification and preparation. Re-review
and verify the corrected implementation; scope or acceptance changes need a
separate decision.

## Verifiable acceptance

Before the change enters build, configure project-owned `.mulix/quality.yaml` using the
installed `quality-template.md` ([source reference](assets/templates/quality-template.md)).
Each suite declares an argv command, project-relative cwd, timeout and `go-json`
or generic JSON-lines adapter. Every configured suite is mandatory at final
verification, or in the merge queue's run where the project has one; declare nested
modules and integration suites explicitly.

Suites may also live in `.mulix/quality.d/*.yaml`: each file holds only a
`suites:` list, read after those of `quality.yaml` in file-name order, and
`quality.yaml` keeps the `schema`. A suite ID names one suite across all the
files; any other entry in that directory is refused. When concurrent changes
each add suites, give each change or domain its own file there: branches that
add different files merge without conflicts.

`quality.yaml` may also declare one `preflight` (argv, optional `cwd` and
`timeout_seconds`): the project's own check that the databases, ports and
buckets the suites need are up. `mulix verify` runs it before any suite; a
failing preflight records nothing and leaves the earlier result in place, since
an environment that is not ready is not a test result
([ADR 0013](docs/adr/0013-verify-named-run-then-review.md)).

A suite whose environment some machines lack declares a `preflight` of its own,
and `quality.yaml` then needs `base`
([ADR 0017](docs/adr/0017-owed-suites.md)). `mulix verify` tries those before
any suite. When one fails, a human may let the change merge first and owe the
suite:

```sh
# Record the human's decision, then verify without the suite
mulix owed accept --suite stack --reason "no container runtime on this machine"
mulix verify
# After the merge, where the environment is up
git fetch origin && git worktree add --detach ../after-merge origin/main
mulix owed run --checkout ../after-merge
mulix state transition archived
```

`owed accept` refuses a suite whose preflight passes, one that ran and failed on
the same content, and one that alone would prove a criterion. The report and
`mulix integration prepare` name each suite that did not run. Archive requires
each to have passed on the merge result or a later commit of the target branch,
with no waiver and no `--force`; `mulix status` and each new session list what
is still owed. The full backstop below pays for a suite that also declares
`impact` and, in a project without `regression`, for every suite it ran. The
decision ends when the suite runs, when its definition or preflight changes, or
with an amendment.

A JSON suite may select its tests by the change's impact
([ADR 0015](docs/adr/0015-honest-verification-evidence.md)). It then declares
`impact.paths`, the files it covers, and `quality.yaml` declares `base`, the
target branch. In the final run such a suite prints one
`{"scope":"whole|selected|none","reason":"..."}` line. `none` is reported as not
applicable, with its reason, and never as passed; mulix compares the change with
its merge base itself and fails the run, listing the files, when it touches a
path the suite covers. The final run hands these suites the change's named tests
in `MULIX_INCLUDE_TESTS`, and fails when one of them does not run. A suite
without `impact` is taken to run whole.

A test that also fails on the target branch need not hold a change up. Prepare a
worktree of the commit where the change left `base`, then:

```sh
# Run the final run's failing tests there, and count how often each fails.
# Suites get their names in MULIX_TESTS.
mulix baseline run --checkout ../base-checkout --repeat 5
# Record the human's decision about one of them, then verify again
mulix baseline waive --test legacy:old#Calendar --issue 77 --reason "fails on main since the calendar change"
mulix verify
```

Only a human waives a failure, and only of a test that failed on the base
commit and is not mapped to a criterion. The final
run passes when waived tests are all that failed; a suite that broke, was killed
or stopped early still fails. `verify-pass` requires each waiver's Issue to be
open (a local Markdown change names a project file instead). The report, `mulix
state show` and the PR's Evidence list every waived test with its base commit,
counts, Issue and reason. A change to the suite's definition or an amendment
voids the waiver. The final run hands the waived tests to the suites in
`MULIX_WAIVED_TESTS`, so a gate such as differential coverage can leave them out.

Archive requires a **full backstop**
([ADR 0018](docs/adr/0018-one-flow-on-matts-skills.md)): every test passing on
the merge result or a later commit of the target branch. The final run is one
when it ran every suite whole on exactly what merged. Otherwise `mulix
regression run` runs every suite of the quality policy there. A project with an
impact suite must declare `regression` instead, what runs every test, and either
source is enough:

- `workflow: ci.yml`: a GitHub Actions workflow. mulix reads its runs on the
  target branch from GitHub (never a pull request's) and needs one that
  succeeded; one that failed, was cancelled, is still running or did not start
  (no job ran a step) holds archive up.
- `command: [...]`: `mulix regression run` runs it in place of the suites.

```sh
git fetch origin && git worktree add --detach ../after-merge origin/main
mulix regression run --checkout ../after-merge
mulix state transition archived
```

It waits for the project's other verifications on this machine, fetches the
target branch and takes a result that covers the merge, if one passed here
meanwhile. Otherwise it moves the worktree, which must be clean and on no
branch, to the newest commit and runs there. The result stays on this machine
(user cache directory, or `MULIX_REGRESSION_DIR`), so one run serves every
change merged into that commit.
A local failure that the target branch had before the merge may be waived as
above, in archive: `mulix baseline run` in a worktree of the commit before the
merge, then `mulix baseline waive --test SUITE:IDENTITY ...`, with `regression`
as the declared command's SUITE.
Archive checks each waiver's Issue is open and keeps the evidence it used in
state. A failure the change caused is fixed in a new change; archive this one
once the fix merged and the full backstop passes.

mulix runs no test during build: a regression surfaces at the final
`mulix verify`, which returns the change to build.

### Merge queue

With `queue: true` in the target branch's `quality.yaml`
([ADR 0020](docs/adr/0020-merge-queue.md)), a change's own final run proves only
the change: it runs whole what `every_change` marks and of the other suites the
tests that the acceptance mapping names. `mulix queue run` does the rest for all
changes that wait:

1. It merges them into the newest target branch in a worktree of its own, one merge
   commit each. One that conflicts leaves.
2. It runs every test of every suite on the result, on this machine or at a place
   that `quality.yaml` names. Each change's mapped tests have to pass there, and the
   lists must not have lost an item.
3. When all pass and every change still holds, with its PR open and its approval
   covering the same commit, it pushes exactly that commit, fast-forward only.
   GitHub marks the PRs merged.
4. It archives the changes and closes their Issues. The run was their full backstop.

When a test fails, it reruns only what failed, first on the target branch and then
from change to change, sends the change back with which the failure begins, and
tests the others again. A test that fails on the target branch itself is nobody's
fault: the queue stops until a change repairs it or a human waives it with `mulix
queue waive`. An interrupted run is simply repeated.

`mulix queue add` takes a change whose review and final run hold, whose PR is linked
and whose merge is approved: by you (`--approved "your words"`), or by the section
`长期合入授权` or `Standing merge approval` of the constitution on the target branch.
That one never covers a change that touches a `sensitive` path, the quality policy,
the constitution or a file that the policy's commands name, that passed on a waived
failure, or that holds a provisional ruling: `mulix integration prepare` lists these
reasons, and your approval is good for that commit and those reasons only.

A human waives only what the queue has seen: a test that failed on the target branch
itself, with an open Issue, for every batch until one passes it, the suite is defined
anew or the Issue is closed; or an item that a list lost, for the change with which it
went.

So far the queue works for GitHub, for a branch that may be pushed to directly, and
without Karate suites. It checks that `base` is a branch of the project the PRs are
in; a host alias of your SSH configuration it takes on trust. A project without `queue: true` works as before.
[The quality template](assets/templates/quality-template.md) says how to set it up.

Verification runs its suites once
([ADR 0013](docs/adr/0013-verify-named-run-then-review.md),
[ADR 0017](docs/adr/0017-owed-suites.md)): the report maps each criterion to its
tests, the two-axis review opens those tests, as `mulix handoff` lists them, and
after approval `mulix verify` runs every
suite, whole or in the scope it reports, and judges each criterion. It holds
the project's lock first (in the user cache directory, or `MULIX_LOCK_DIR`),
which all worktrees of the repository share, so a project has only one final run
on a machine at a time; a second one waits and names the holder. Other projects
don't wait, but share the machine's memory. A retry on unchanged inputs after a
final run that did not pass reuses the suites it executed and passed, reruns the
rest; `--fresh` reruns everything.

A suite that fails runs once more in the same run
([ADR 0019](docs/adr/0019-stop-less-review-earlier.md)), unless the failure may
be the change's own; the report says what ruled a second attempt out. A suite
that failed and then passed on the same content, in this run or a retry, passes
as unstable: the report, `mulix verify` and `mulix integration prepare` name it
for whoever merges.

Suites run one after another, since on one machine they compete for memory. A
project names those that may run at the same time in `parallel` of
`quality.yaml`. A slow suite may also run in shards at the same time
([ADR 0020](docs/adr/0020-merge-queue.md)): it declares a `list` command, which
prints what it runs, and `shards`, how many parts may run at once. mulix divides the
items by the time each took before, uses no more shards than cores are idle, and
fails the suite when an item has no result.

The report keeps these runs in its `## Quality runs` section: the latest in full,
with the time each suite took (a reused suite keeps its original time), and each
earlier run on one line.

- `spec.md`: the spec Issue itself
  ([ADR 0009](docs/adr/0009-matt-shaped-issues-and-acceptance-mapping.md)). Its H1
  `# Spec: <outcome>` is the Issue title; the body keeps the template's
  sections, and each acceptance criterion reads `- **AC-NNN** (US n) <observable
  result>` with every user story covered.
- Task documents (`issues/NN-short-name.md`) are the task Issues: the H1
  `# <area>: <behavior>` is the title, without a task number or change ID, and
  the body has exactly `## What to build`, `## Acceptance criteria`
  (`- [ ] AC-NNN <text>` lines quoting the spec) and `## Blocked by`.
  `tasks-complete` refuses an unknown criterion, a criterion whose text differs
  from the spec, and a criterion no active task delivers. Tasks declare no
  tests.
- `report.md` acceptance mapping: before the review, an
  `## Acceptance mapping` section maps each acceptance criterion to tests the
  quality policy's suites run, one ``- AC-001: `suite` `identity` `` line each.
  `mulix verify` judges each
  criterion by its mapped tests and fails, listing them, when one has no
  passing mapped test, and when a mapped test is absent or skipped: it then
  names the closest tests the suite has.
- `report.md` review verdict: one `mulix-review` YAML fence, reviewer reference,
  `result: approved` and `blocking: []`. The first review judges both axes,
  `standards` and `spec`; `mulix review` refuses it with one missing. Review the actual intended delivery
  (including uncommitted files) and acceptance, then run `mulix review` to bind
  the report's verdict to that content; state keeps the binding and, of a
  blocked review, its findings. A report alone cannot qualify a change.
- A re-review judges only the `spec` axis, on what `mulix handoff` lists as
  changed since the last review. `mulix review` refuses it until every blocking
  finding of the round before, on either axis, is quoted under `resolved` with
  its `result`, under `deferred` with the human's `waiver`, or again under
  `blocking`.
- A `result: blocked` verdict returns the change to build, and so do the first two
  re-reviews that still block. When the third blocks too, mulix refuses
  `verify-fail` (`--force` included) and any approval until a human decided, who
  may also do so earlier
  ([ADR 0019](docs/adr/0019-stop-less-review-earlier.md)):
  `mulix review --decide fix --reason "..."` allows one more fix round;
  `mulix review --decide waive --reason "..."` accepts the findings, which the
  report then lists under `deferred`, each with that reason as its `waiver`;
  `mulix amend` revises the approved inputs. An approval or an amendment starts
  the count over. `mulix state show` and `mulix handoff` list the round and the
  decision.
- Review is bound to contents and acceptance, not to a Git SHA. A commit-only
  change permits review reuse but still requires current execution evidence.
  Rerunning tests cannot approve changed content. Review recording is not
  reviewer identity authentication or authorization to commit, push or merge.
- A merge commit that takes in the target branch without conflicts or edits
  keeps both the review and the final run
  ([ADR 0018](docs/adr/0018-one-flow-on-matts-skills.md)). mulix repeats the
  merge with `git merge-tree` (Git 2.38 or later) and compares: a conflict
  someone resolved, or a file someone changed in the merge, voids both, and
  `mulix handoff` lists exactly those files for the re-review. It knows the
  target branch by the policy's `base`, by the recorded integration target, or
  by the remote's default branch; any other merge counts in full, as does a
  rebase. Both must have been recorded on committed content.

```sh
# Build phase, per task: test-first with the project's own commands, then commit
git commit -m "value: return two"
# Record HEAD, or --commit REV, as the commit that finished the task
mulix task done 1
mulix state transition build-complete
# Map each AC to its tests in report_path and let handoff list the mapping,
# then obtain one whole-change review, write its verdict and bind it to the
# reviewed content; then run every suite once.
mulix handoff
mulix review
mulix verify
mulix state transition verify-pass
# Archive pushes and opens the PR; the merge is the human's.
```

`build-complete` needs a recorded commit for every task of the plan, and each
must be in the history of the change's branch. mulix does not check that a test
failed before its implementation: the review's Spec axis opens every mapped test
instead ([ADR 0018](docs/adr/0018-one-flow-on-matts-skills.md)). Infrastructure
failures, empty suites, all-skipped/missing mapped tests, malformed streams and
false PASS text fail the final run closed.

A suite that times out, is killed or prints more than 16 MiB of results without
having reported a failed test did not finish, which is no test failure
([ADR 0013](docs/adr/0013-verify-named-run-then-review.md)). When nothing worse
happened, `verify_result` is `incomplete`: the review stays approved, the next
`mulix verify` runs only the suites that did not pass, and `verify-fail` needs
`--reason` with the evidence that the change is to blame. Standard error is only
a log: past 16 MiB it is cut off, with a note in the report.

Incomplete/failed retries supersede old successes. Corrective `verify-fail` and
new `build-complete` cycles invalidate the earlier final run and leave the
finished tasks. The final run in `state.yaml` binds physical project, change,
spec/plan, test files, source and the whole quality policy. Full streams live
in private system scratch, while reports retain summaries and state retains
per-test counts/identities and stream digests.

Final verification also binds the report and Git revision; a later revision
that adds only the change's record still matches. Source, policy,
contract or report changes stale verify/archive acceptance. `mulix verify`
can refresh evidence in not-yet-archived archive phase after authorized
finishing changes. If it fails there, `mulix state transition verify-fail`
returns to build; already archived changes cannot reopen through that event.

This is not the product-quality ceiling: only declared suites and mapped cases
are checked. Ignored inputs/external dependencies, assertion adequacy, CI and
native-platform/real-host qualification still need their own controls.

## Templates

Setup installs `assets/templates/*.md` in `.mulix/templates/`.
`spec-template.md` defines the spec Issue (`# Spec: <outcome>` title, problem
and solution, user stories, acceptance criteria, and implementation/testing
decisions);
`constitution-template.md` defines the project constitution; and
`issue-task-template.md` is the bare skeleton of each `NN-short-name.md`
(`What to build`, `Acceptance criteria`, and `Blocked by`; `mulix-tasks` says
how to fill it). The filename's number is the task's identity. For the first plan,
number from 1 without gaps. After a structural amendment, use the approved
stable IDs, which may be nonconsecutive and out of numeric order. Record
progress with `mulix task done N`, not in the task Markdown.

The phase skills (`assets/skills/mulix-*`) keep to their main path, with edge
paths in `references/`: `mulix-using`, `mulix-lead` and `mulix-archive` within 80 lines, the
[generated ones](#embedded-matt-pocock-skills) within 1500 words.

## Presets

A preset overrides one or more of mulix's bundled templates
(`spec-template`, `issue-task-template`, etc). The override stack, checked in
order, is:

```
.mulix/templates/overrides/<name>.md   (project override, always wins)
installed presets, by priority          (lower number = higher precedence)
embedded bundled template             (core used by preset resolve)
```

`preset resolve` uses embedded core content rather than local edits to
`.mulix/templates/<name>.md`.

A preset is a directory with a `preset.yml` manifest plus the template
files it declares (see `internal/preset/manifest.go` for the exact
schema). Each declared template can compose with the layer below it via
`strategy: replace|prepend|append|wrap` (`wrap` substitutes a
`{CORE_TEMPLATE}` placeholder).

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
ships with no bundled preset content yet, so the bundled catalog is
currently metadata-only.

## Publish and synchronize bound Issues

Only GitHub/GitLab changes use these commands. They use the
change's pinned host, project and Issue identities through the caller's
`gh` or `glab` authentication, not the ambient Git remote or default CLI
project. Markdown changes need no tracker options or network access.

1. **Publish:** write the spec and one card per task from the templates, have
   both confirmed and record it with `mulix approve`. Then `mulix tracker
   publish` writes exactly those texts: the spec Issue, then each task's in
   dependency order, titled by its H1, with a generated `## Parent` section
   naming the spec Issue ahead of the body, and at last the links between them.
   `--dry-run` shows all of it without writing. If it stops part-way run it
   again: it reconciles a pending creation, never blindly retries one, and
   writes only what is missing.
2. **Revise:** in an amendment change the local text, confirm it with `mulix
   approve`, then edit its Issue to that text, preserving the binding marker
   and the `## Parent` section. `mulix tracker preview spec` (or `task-N`)
   compares the two and `mulix tracker apply spec --expect TOKEN` records the
   Issue's new body.
3. **Take a change made on the Issue:** the same `preview` and `apply` write the
   remote title and body to the local file. That is a changed text, so confirm
   it again; from build on that takes an amendment. If local changes conflict, preview again with `--backup-local` and pass that flag and token to
   apply. An old token does not fit new content or another Issue.

A single-task change publishes neither the spec nor a task, and takes none of
these steps.

The spec and every task Issue are created with the `ready-for-agent` label,
and archive's follow-up Issue for deferred review findings with
`needs-triage`. Publishing stops if the project lacks the label it needs;
`setup-mulix` checks for both and, with `--create-label` after the user
authorizes it, creates the missing ones. mulix never creates a label
implicitly or re-adds one a human removed.

From `tasks-complete` through `archived` the forward gates check the exact set
of bound documents, the spec and every active task. Missing, inaccessible,
replaced or drifted bindings block the transition before any force override.
A binding drifts when the local document or the Issue's title or body
changes; labels, state and comments are not part of the snapshot.
`verify-fail` returns to Build locally without checking the remote.

### Close a finished task

A task's Issue closes when its work is on the change's branch and its review is
settled, long before the merge
([ADR 0019](docs/adr/0019-stop-less-review-earlier.md)): `mulix tracker close
--task N` comments which commit finished it and closes it. It checks that commit
and the Issue's text, not whether the task was reviewed. The spec Issue stays open
until the whole change is accepted, merged and archived. When an amendment opens a
closed task again, the next `mulix tracker publish` reopens its Issue.

### Close a merged change

`mulix status` lists the changes of every worktree that wait for their merge or
for what follows it, with their PR, their worktree and what is missing, after those
that are still under way. A new
Claude Code session starts with that list; on Codex `mulix-using` asks for it.
The agent closes a merged change without asking again.

- **What the merge left open:** after `archived` succeeds, `mulix tracker close
  --change ID` writes the archive timeline: a `needs-triage`
  Issue collecting the review's deferred findings and waivers, if any, with a
  textual `## Parent`; a `Landed in <sha> (PR #X)` comment and closure for
  each task Issue still open; then one summary comment on the spec Issue and
  its closure. Issues the merged request closed are left alone, and each write
  carries a marker, so a rerun writes only what is missing.
- **The local worktree and branch:** `mulix cleanup --change ID`, run from another
  checkout, removes both once the change is archived. It refuses, and lists
  what it found, when the worktree holds uncommitted files or the branch has
  commits that did not merge.

`tracker close` takes `--dry-run`. Use the explicit archived ID after global active is
cleared; a session bound to a different change may not mutate it. A failure
leaves the local archive intact. GitLab hosts must support WorkItem closure;
there is no fallback mutation through a reusable IID.

Closing an Issue does not run tests, authenticate review, prove target-branch
integration, or replace the archive choice. Tokens bind exact operations and
evidence; they are not human identity or consent.

## Development

```bash
go build ./...
go vet ./...
go test -count=1 ./...
go -C examples/todo-cli test -count=1 ./...
bash scripts/smoke-e2e.sh       # a change with several tasks and a single-task one, in throwaway Git repositories
bash scripts/smoke-sessions.sh  # multi-process sessions and stale-state gates
bash scripts/smoke-update.sh    # resource update/conflict/accept; needs Python 3
bash scripts/smoke-queue.sh     # two changes merged in one batch of the example project; needs Python 3
bash scripts/sync-mattpocock.sh <mattpocock-skills-dir>   # regenerate the skills taken from Matt Pocock
```

Module: `github.com/z-fenix/mulix-coding`, Go 1.27.

For the mandatory full/vet/race/Python/coverage/final-artifact suite, use
[`scripts/quality.py` as documented in docs/quality.md](docs/quality.md).
It records real exits and raw logs, tests installation/upgrades in private
prefixes, and rejects unapproved skips or stale source/artifact evidence.
The pinned-tool six-platform native CI workflow ends in **P1 required**.

`scripts/verify_stats.py` counts how verification went in repositories that use
mulix; see [docs/verification/verify-stats.md](docs/verification/verify-stats.md).
`scripts/flow_time.py` shows from this machine's Claude Code logs how long
changes took from their confirmation to their archive, and what they waited
for: [docs/verification/flow-time.md](docs/verification/flow-time.md).
`scripts/flow_cost.py` shows from the same logs where the
output tokens of each change went; see
[docs/verification/flow-cost.md](docs/verification/flow-cost.md).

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
failures preserve the previous executable. Running `install.sh` without
`--source` or `--bundle` clones the remote repository and installs to `~/.local/bin`.
See [quality and delivery boundaries](docs/quality.md) before publishing:
use the same bundle that passed the native matrix, not a fresh rebuild.

