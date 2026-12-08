# Task Issues on a GitHub or GitLab tracker

Local Markdown changes skip this page. Bound task Issue bodies are
authoritative; their local files are read-only gate snapshots.

When `mulix state show` reports `autonomous: true`, publishing and editing the
change's task Issues need no authorization of their own: the confirmation of
the breakdown or the revised task is enough.

## Publish the confirmed breakdown

1. Run `mulix tracker publish tasks --dry-run`. It shows every Issue to
   create and every link to record: each task under the spec Issue, and each
   task blocked by the tasks its Blocked by section names. Each task Issue is
   titled by its H1, and its body opens with a generated `## Parent` naming
   the spec Issue. After an amendment it also lists each retired task's Issue
   to close. Present this exact plan as the breakdown to confirm.
2. On the human's clear yes to that plan, run
   `mulix tracker publish tasks --expect TOKEN`. If the token no longer
   matches, show the fresh preview and ask again; never route around it.
3. If an Issue creation is left pending, reconcile it with a fresh dry run;
   never create another Issue by hand. If only links failed, the next dry run
   lists just the missing links and creates nothing.

Every task Issue, like the spec Issue, is created with the `ready-for-agent`
label and no other; if the project lacks it the dry run stops, and
`setup-mulix` creates it with the user's authorization. mulix never re-adds a
label a human later removes.

## Revise bound tasks

Use the structural `--task-order` amendment in `mulix-using` before changing
membership or order. Keep each surviving task's ID, path and Issue binding;
retired documents stay as history.

- For an already published task, show the exact proposed body and obtain
  separate authorization to edit that same Issue (an autonomous change takes
  it from the confirmation that follows). Then run
  `mulix tracker preview task-N` and, after confirmation,
  `mulix tracker apply task-N --expect TOKEN`. Do not republish a bound task.
- New tasks from the amendment go through the publication steps above.
- Each retired task's open Issue is closed there too, as not planned, after
  a comment naming the tasks that supersede it and the amendment's reason
  (GitLab has no close reason; the comment carries it). A retire-only
  amendment still runs the publication steps for this; an Issue a human
  already closed is left alone.
- A changed remote title is drift like a changed body; `tracker apply`
  writes the remote title to the local H1.
- Stop on drift or a missing mapping; do not force `tasks-complete`.
