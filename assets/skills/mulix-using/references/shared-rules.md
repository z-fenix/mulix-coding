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
- A preview token that no longer matches means the content changed: show
  the fresh preview and ask again, never reuse the earlier answer.
- Old logs, handwritten results and passing claims are not evidence: only
  `mulix test run` and `mulix verify` record receipts.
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
  and anything hard to undo (a data migration, a public interface or
  permission boundary, deleting what others rely on). Everything else whose
  answer follows from the code, the ADRs, the constitution or an existing
  convention, take your recommendation without asking and record it as a
  ruling: under the spec's Assumptions until the spec is confirmed, then as a
  ledger `- Ruling: <decision>; if wrong: <cost>` line (in a light change, under
  Assumptions throughout). The spec and task confirmations and the PR's
  Evidence show the rulings for the human to overrule; a question whose answer
  would be your recommendation wastes a stop.
- Confirmations are explicit answers, recorded in state where the phase
  says so. Silence is not a yes.
- Commits need `commit_authorized: true`. Each push, PR and merge needs its
  own authorization; no confirmation of content grants it.
- **Autonomous:** when `mulix state show` reports `autonomous: true`,
  commits and the change's own Issue writes (publishing, editing and closing
  them) need no authorization of their own: the confirmation of the content
  they carry, where there is one, is enough. Push, PR and merge still wait
  for the human.
- A test seam that neither the spec's Testing Decisions nor a confirmed
  task card names needs the human's confirmation before a test relies on
  it. A change to acceptance goes back to specify, except as
  [light changes](light.md#build) allow.
- A sub-skill never commits, publishes or moves on by itself: the phase
  skill decides, and the next phase's skill takes over after its gate.

## Scratch and retained files

- Temporary material goes under `mulix context show --field scratch-dir`,
  queried with the current session identity, in private directories:
  `verification/` for ad-hoc logs and build output, `brainstorm/` for
  design companions, and `migrations/` for migration material. A query error
  stops creation.
- Retained runtime output is only what guards and recovery read:
  `state.yaml`, `spec.md`, `issues/`, `report.md`, approved design files in
  `specs/`, Karate sources build authors in `tests/`, and the plan's ledger
  in `sdd/`. Keep command summaries in the ledger or report rather than in
  new evidence files. Legacy `brainstorm/`, `verification/`, `migrations/`
  and `_shared/` inside runtime are history, not destinations.

## Changing approved inputs

A same-goal revision of approved inputs, before integration, takes the
[amendment route](amendment.md). A new goal or a merged change needs a new
change.
