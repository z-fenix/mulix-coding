---
name: mulix-archive
description: Use when the active change is in the archive phase, after verification has passed, to integrate the work with an explicit human decision.
---

# Archive phase

Run `mulix state show` and read the current verified report (`report_path`
for native changes) and latest verification receipt. If the project
constitution names an additional delivery gate, confirm its recorded
evidence is current using that project's procedure. Stop on missing evidence,
input drift or unresolved blockers; return to the phase that owns the fix.
Project-specific evidence supplements the native receipt and does not replace
the human integration decision below.

## Confirm and prepare the target

Use the integration choices from `finishing-a-development-branch`: local
merge, push/open a PR, or keep the work. Use this skill's evidence and
cleanup rules instead of that skill's finish gate. A choice alone is not
proof or permission to commit, push, open, or merge; get authorization for
each external or Git action before carrying it out.

Before the first merge or PR, review the exact repository and base branch:

```sh
mulix integration target local main --dry-run
mulix integration target local main --expect TOKEN
```

For a forge, use `github` or `gitlab` with an explicit `--host` and
`--project`. The delivery target is independent of the Issue tracker. Use
the target recorded in state, not an ambient default; reconfirm a replacement.
After any authorized commit, run `mulix verify` on that exact revision
if the current receipt is stale. `mulix integration prepare` checks its
committed inputs against the receipt; run it before integration. Stage
only deliverable inputs, not local workflow output that would change
when verification records a receipt. Do not author delivery files in
Archive or use another writer to get around the hook.

## Check actual integration

- **Keeping the work or opening a PR is not archival.** Record the selected
  request with `mulix integration link <number>` and keep the change in Archive
  until it has actually merged. For forge closure, keep access to the exact
  verified candidate checkout, including after squash.
- **Local merge:** Verify the actual target result if it differs from the
  tested revision or changed inputs. If a merge needs substantive changes
  to the proposed delivery, settle them and review the candidate before
  completing that integration. Do not rely on an old review for changed content.
- **Older pending changes:** Use `integration prepare --adopt` for a local
  candidate already proved present on the target, or `integration link --adopt`
  for an already merged PR/MR. An adoption needs the same verified candidate
  and matching target; it does not invent an earlier approval or merge record.

Once the human confirms archival, run the actual evidence checks:

```sh
mulix state set archive_confirmation confirmed
mulix guard archived
mulix state transition archived
```

Stay unarchived if any evidence is missing, stale, or points to a different
target. A bound spec and tasks must still match their remote snapshots. There
is no `--force` archive. Preserve the existing ledger and artifacts; archive
clears the global active pointer only if it still selects this change.

## Feedback before integration

If review requests an implementation correction while pending, confirm it
fits the current spec, design and task acceptance. Return to Build under the
same change using `mulix guard archive-feedback` and `mulix state transition
archive-feedback --reason "<implementation feedback>"`. Review changed
content and take fresh verification and preparation before trying again.
This is not a failed test; use `verify-fail` only after failed verification.
For a same-goal change to approved inputs, use the [amendment route](../mulix-using/references/amendment.md) before editing.
An already integrated change or a new delivery goal requires a new change.

## Optional spec Issue close (GitHub/GitLab only)

After the `archived` transition actually succeeds, use the explicit change
ID, even after global active is cleared. Inspect it with `mulix state show
--change ID`; do not reselect an archived change. Close before switching the
session to work on another change.

1. Run `mulix tracker close spec --change ID --dry-run` and show the bound
   Issue and eligibility. Get separate authorization for that close.
2. Run `mulix tracker close spec --change ID --expect TOKEN` with the
   approved token. Leave the Issue open if authorization is absent.

If close fails, report it separately, leaving the local archive intact.
Retry only with a fresh reviewed dry run. Close is tracker status, not
proof of tests, review, branch integration, release, or deployment.
