# Shared rules

Every phase skill follows these. They are written only here; phase skills
link to this page instead of restating them.

## Gates

- `mulix state transition <event>` runs that event's guards itself. Read a
  failed check's next step and fix what it names; there is no separate
  check to run first.
- `--force` with a nonempty `--reason` records a recovery bypass, never
  qualification. It cannot make an illegal event legal or skip remote sync.
- Tracker drift is never fixed with `--force`, a hand edit of a bound
  snapshot or another writer: review `mulix tracker preview <spec|task-N>`
  and apply that exact token with `mulix tracker apply`, adding
  `--backup-local` to both for a conflicting local edit.
- A preview token that no longer matches means the content changed: read the
  fresh preview before using its token.
- Old logs, handwritten results and passing claims are not evidence: only
  `mulix verify` records a final run.
- A constitution that is missing, empty or still the template's
  placeholders adds no rule; don't ask about it.

## Evidence before claims

No completion, fixed, or passing claim without fresh verification evidence.
Before claiming any status, expressing satisfaction, committing, opening a PR,
or closing a task:

1. Identify the exact command that proves the claim and run it fresh in full
   (never rely on an earlier run, a partial check, or a linter in place of a
   build or test run).
2. Read the complete output, exit code, and failure count; for a delegated
   subagent's work, inspect the actual Git diff instead of trusting its report.
3. State the observed status with evidence. If anything failed or did not run,
   report that directly.

Red flags that mean stop and verify first: "should pass", "probably fixed",
"seems to work", "looks clean", or claiming success before reading output.

## What waits for the human

- **Ask only what needs a human:** product behavior, scope and acceptance,
  and anything hard to undo. Everything else whose
  answer follows from the code, the ADRs, the constitution or an existing
  convention, take your recommendation without asking and record it as a
  ruling: under the spec's Assumptions until the spec is confirmed, then as a
  `Ruling: <decision>; if wrong: <cost>` line in the message of the commit that
  carries it. The delivery confirmation and the PR's Evidence show the rulings
  for the human to overrule; a question whose answer would be your
  recommendation wastes a stop.
- **A provisional ruling** answers a product question that comes up after the
  confirmation, that the spec leaves open and that is easy to undo. Go on with
  your recommendation, and give it one
  `Provisional: <decision>; instead: <the alternative>; to undo: <what it takes>`
  line in the message of the commit that carries it. The PR lists these lines
  first, and the human's yes to merging accepts them. Ask instead when the answer
  changes what the spec states, migrates or deletes data, moves a public
  interface or a permission boundary, or spends money. While you wait for an
  answer, finish the work that does not depend on it.
- **The delivery confirmation** is one question about the exact spec and, with
  several tasks, their cards. An explicit yes is recorded with `mulix approve`;
  silence is not a yes. It covers the change's own Issue writes, commits,
  worktrees, pushes of its branch and its PR: do those without asking again.
  Changing a confirmed text ends it.
- **Merging** is the human's second and last fixed stop. No confirmation covers
  it, a baseline waiver, an owed suite or how a review that keeps blocking goes
  on. **The one exception is a standing merge approval:** in a project whose target
  branch has a merge queue (`queue: true` in its `.mulix/quality.yaml`), the section `长期合入授权` or `Standing merge approval` of the constitution on the
  target branch approves the merge of each change for which `mulix integration
  prepare` lists no reason to ask. Only the human grants or widens it. Such a
  project merges with `mulix queue add`, not by hand:
  [through the queue](../../mulix-archive/references/queue.md).
- A test seam that neither the spec's Testing Decisions nor a confirmed
  task card names needs the human's confirmation before a test relies on
  it. A change to acceptance goes back to specify.
- A sub-skill never commits, publishes or moves on by itself: the phase
  skill decides, and the next phase's skill takes over after its gate.

## Scratch and retained files

- Temporary material goes under `mulix context show --field scratch-dir`,
  queried with the current session identity, in private directories:
  `verification/` for ad-hoc logs and build output, and `migrations/` for
  migration material. A query error stops creation.
- Retained runtime output is only what guards and recovery read:
  `state.yaml`, `spec.md`, `issues/`, `report.md` and Karate sources build
  authors in `tests/`. Write no other evidence files. Earlier `specs/`, `sdd/`, `brainstorm/`, `verification/`,
  `migrations/` and `_shared/` inside runtime are history, not destinations.

## Changing approved inputs

A same-goal revision of approved inputs, before integration, takes the
[amendment route](amendment.md). A new goal or a merged change needs a new
change.
