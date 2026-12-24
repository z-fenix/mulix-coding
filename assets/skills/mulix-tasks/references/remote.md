# Issues on a GitHub or GitLab tracker

Local Markdown and single-task changes skip this page. Once published, the
Issue bodies are authoritative; the local files are read-only gate snapshots.

## Publish the confirmed delivery

`mulix tracker publish` writes exactly the spec and cards the human confirmed,
and nothing else: the spec Issue, then each task's, blockers first, then every
link. Each Issue is titled by its file's H1; a task's body opens with a
generated `## Parent` naming the spec Issue. After an amendment it also reopens the
closed Issue of a task to be built again and closes each retired task's. `--dry-run` shows all of it without writing, also
before the confirmation.

- **It stopped part-way:** run it again. It reconciles a creation left
  pending, repeats none and writes only what is missing. Never create an Issue
  by hand.
- **A text changed since the confirmation:** it refuses. Restore the text, or
  have the human confirm the new one.
- **The `ready-for-agent` label is missing:** it stops; `setup-mulix` creates
  the label with the user's authorization. mulix never re-adds a label a human
  later removes.

## Revise a published text

Use this in an [amendment](../../mulix-using/references/amendment.md), for the
spec in specify and for a task in tasks. The Issue follows the local text, and
only after the human's yes:

1. Revise the local file and present it as part of the delivery confirmation,
   with the cards of any new task.
2. On a clear yes, record it with `mulix approve`.
3. Edit that same Issue to the confirmed text, keeping its Mulix marker and any
   `## Parent` section. Its title is the file's H1.
4. Run `mulix tracker preview <spec|task-N>`. If the Issue reads exactly as
   confirmed, run `mulix tracker apply <spec|task-N> --expect TOKEN`; any other
   difference is drift, so stop and show it.
5. Run `mulix tracker publish`: it creates new tasks' Issues, reopens the closed
   ones of tasks to be built again and retires the rest.

Change membership or order only with the structural `--task-order` amendment.
Each surviving task keeps its ID, path and Issue. A retired task's Issue is
closed as not planned, after a comment naming the tasks that supersede it and
the amendment's reason; one already closed, as a finished task's is, only gets
the comment.
