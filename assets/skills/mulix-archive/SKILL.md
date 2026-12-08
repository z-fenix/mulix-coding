---
name: mulix-archive
description: Use when the active change is in the archive phase, after verification has passed, to integrate the work with an explicit human decision.
---

# Archive phase

Read the verified report at `report_path`, the current verification receipt
and the evidence of any delivery gate the constitution adds. Stop on missing
evidence, input drift or an open blocker; return to the phase that owns it.

## Pin the target

Offer `finishing-a-development-branch`'s choices (local merge, push and open
a PR, or keep the work), using this skill's evidence rules instead of its
finish gate. Each push, PR and merge needs its own authorization, and so
does each commit unless state shows `autonomous: true`.

```sh
mulix integration target local main --dry-run   # github|gitlab: add --host and --project
mulix integration target local main --expect TOKEN
```

Use the target recorded in state; reconfirm any replacement. After an
authorized commit, run `mulix verify` on that revision unless the receipt is
current, then `mulix integration prepare`. Stage deliverable inputs only.

## Write the PR body

**REQUIRED SUB-SKILL:** `pr` for a PR or MR body, in the glossary's terms.
- **Summary:** the smallest view that shows the change.
- **Evidence:** the final verification receipt and suites from `report_path`,
  the two-axis review record with its `deferred` findings, and the task
  receipts that matter, as before and after runs. Claim nothing else.
- **Merge Danger:** one-way or two-way door, and the blast radius.
- **Closes:** the `Closes #N` lines from `integration prepare`, if any.

Record the request with `mulix integration link <number>`. A PR or kept work
is not archival: stay in archive until it merges, keeping the verified
candidate checkout even after a squash. Review and verify a local merge whose
result differs from the tested revision. Older pending work may use
`--adopt` on prepare or link; adoption never invents approval or a merge.

## Archive

On a PR or MR route the human's merge is the archive choice: once the forge
reports it merged, archive. A local merge needs the human's explicit choice
first, recorded with `mulix state set archive_confirmation confirmed`.

```sh
mulix state transition archived
```

Stay unarchived if any evidence is missing, stale or names another target;
there is no `--force` archive. Afterwards, suggest the human run `/retro`.

## Feedback before integration

An implementation correction while the request is pending must fit the current
spec and acceptance: run
`mulix state transition archive-feedback --reason "<feedback>"`, then review
the changed content and take fresh verification and preparation. A same-goal
change to approved inputs uses the amendment route in `mulix-using`; a merged
change or a new goal needs a new change.

## Close the Issues (GitHub/GitLab)

After `archived` succeeds, with the explicit change ID:

```sh
mulix tracker close all --change ID --dry-run
mulix tracker close all --change ID --expect TOKEN
```

One authorization, or none when state shows `autonomous: true`, writes the
timeline: a `needs-triage` Issue for the review's `deferred` findings, with a
textual `## Parent`; a `Landed in <sha> (PR #X)` comment and closure for each
open task Issue; then the spec Issue's summary comment and closure. Closed
Issues stay as they are; after a failure, a fresh dry run plans what is left.
Closing is tracker status, not proof of tests or review.
