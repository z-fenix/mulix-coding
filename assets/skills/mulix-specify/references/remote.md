# Specs on a GitHub or GitLab tracker

Local Markdown changes skip this page. On a remote tracker the bound Issue
body is the authoritative spec; the local file is a gate snapshot.

When `mulix state show` reports `autonomous: true`, the change's Issue writes
need no authorization of their own: the confirmation of the content they
carry is enough, and the steps below that ask for one go straight on.

## Publish a new spec with its confirmation

1. Run `mulix tracker publish spec --dry-run`. Present the exact target,
   title and body as the spec to confirm; the human reviews the content that
   will be published, not a separate draft. The Issue is created with the
   `ready-for-agent` label; if the project lacks it the dry run stops, and
   `setup-mulix` creates it with the user's authorization.
2. On a clear yes to that exact preview, run
   `mulix tracker publish spec --expect TOKEN` and then
   `mulix state set spec_approved true`. One confirmation covers both. If
   the token no longer matches, show the fresh preview and ask again.
3. If an earlier publication is pending, reconcile it with a fresh dry run
   and confirmation. Never create another Issue by hand.

## Revise a bound spec

Use this for an approved amendment back to specify. The bound snapshot is
read-only: draft the revised body separately. The Issue's title is its H1:
gates report a changed remote title or body as drift, and `tracker apply`
writes both back to the local file.

1. Show the exact revised body and the verified host, project and Issue
   number. Edit that same Issue only with separate authorization (an
   autonomous change takes it from the confirmation in step 2), keeping its
   Mulix marker. Do not republish.
2. Run `mulix tracker preview spec` and have the human confirm the exact
   snapshot and token, then `mulix tracker apply spec --expect TOKEN`. For
   a conflicting local edit, review `preview spec --backup-local` and apply
   with `--backup-local --expect TOKEN`.
3. Record the new confirmation with `mulix state set spec_approved true`.

Stop on a stale approval or an unreachable or mismatched target. A sync
failure is not permission to force a transition.
