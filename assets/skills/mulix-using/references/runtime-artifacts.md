# Runtime artifacts and change registration

Details behind `mulix-using`. Read the part you need.

## Runtime artifact policy

- Retained runtime output includes `state.yaml`, native `spec.md`, `issues/`
  and `report.md`, `specs/` for approved design documents, `tests/` for
  authored Karate sources, and `sdd/<plan>/` for execution records. Only build
  authors `tests/`; use `mulix test run` for task scope and `mulix verify` for
  final scope. Karate reports and rolling logs stay in scratch.
- A native plan's runtime workspace holds only what guards read: `plan-path`
  and `progress.md`, plus `sdd/.gitignore`. Keep it for guards and recovery,
  in its existing ledger format. Its `task-N-brief.md`, `task-N-report.md` and
  `review-<base>..<head>.diff` go to `<scratch-dir>/sdd/<plan>/`
  (`sdd-workspace --scratch`); receipts live in state.
- Temporary companion files go under `<scratch-dir>/brainstorm/` in design;
  ad-hoc RED/rerun logs, build binaries and verification or migration material
  go under `<scratch-dir>/verification/` or `migrations/` in build/verify.
  Diagnostics use `<scratch-dir>/diagnosing-superpowers/` in any phase.
  Resolve the absolute scratch path first with the current identity, create
  private directories, and retain necessary command/output summaries in the
  existing task report, ledger or final report rather than more evidence files.
- A valid no-change context still has scratch for standalone companion/diagnosis;
  retained SDD work needs a selected change. Legacy `brainstorm/`, `verification/`,
  `migrations/` and `_shared/` inside runtime are history, not new destinations.
  Init/update preserve those files and their sensitive-file ignore rules.

## Register a delivery change

For new work the user intends to deliver, run `mulix new "<title>"`
before drafting the delivery spec. It creates an owned runtime directory
and state in `specify`, pins the project's tracker and native paths, and
selects it for the effective context. A project without tracker setup is
refused: ask the human to run `setup-mulix` first.

**Promotion** is registering a delivery change after the user decides to
ship an exploration. Bring the findings into Specify and keep prototype
files separate. Follow the change's phases and tracker rules; no
exploration receipt, approval or passing log is inherited. In Build,
follow `mulix-build`'s promotion steps before bringing over source.
The decision to deliver does not authorize commits, pushes or publication.

IDs use the local date, e.g. `2026-10-14-add-login`, with `-2`, `-3` for
collisions. Existing changes keep their IDs and layouts; select them as-is.
