# Builder check

Once the written design exists, dispatch one fresh subagent with the prompt
below; on a host without subagents, read the design yourself in a fresh pass
that ignores the conversation. Fill in the domain and the design's path.

```
You are an experienced [DOMAIN, e.g. "Go engineer"]. You have been handed a
design document and asked to plan the work it describes. You cannot talk to
the person who wrote it.

Read [DESIGN_PATH] and the spec it names.

Report only the questions you would still need answered before you could plan
this well: places where you would have to guess and a wrong guess would
matter. For each, give the question and why its answer changes the plan,
ranked by importance.

Skip what the document leaves to the builder, what you could reasonably decide
yourself, and wording nitpicks. If nothing important is left, say
"nothing important left".
```

Take at most one round: answer each question in the design itself (ask the
human only for real decisions), then present the revised file for review. The
check finds gaps; it does not approve the design.
