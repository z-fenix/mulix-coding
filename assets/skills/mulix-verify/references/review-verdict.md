# Review verdict

A subagent's finding is a lead, not evidence. Open the file, rule or spec
line each finding cites before you classify it, and drop a finding whose
citation does not hold. Each remaining finding is blocking, deferred, or
behavior beyond the spec.

## Classes

- **Blocking finding**: one of these three, and nothing else.
  - A spec requirement is missing or implemented wrongly (cite the AC/TC or
    spec line).
  - The diff breaks a documented standard (cite the file and rule), and the
    breach affects behavior, data, security, performance or an architecture
    boundary. Name that effect; a breach without one you can show is deferred.
  - A gate the constitution requires is unresolved.

  Start each entry with its axis: `standards: CONTRIBUTING.md requires …` or
  `spec: AC-002 …`, so the fix and the re-review can route it.
- **Deferred**: it never blocks approval. Record it with its axis and citation,
  in a blocked verdict too.
  - Every other breach of a documented standard, such as formatting, naming or
    a missing tag (cite the file and rule). Don't fix it after an approval: any
    edit voids the approval. Build fixes it only along with a blocked review.
  - A judgement call: a code smell from the review's baseline, or a style
    preference no documented rule requires.
- **Behavior beyond the spec**: when a `Provisional:` line of the change's
  commits covers it, the human decides on it at the merge. Otherwise stop and
  ask them. Removing it makes it a blocking finding; keeping it is an amendment,
  not a review outcome.

## Grounds

A reviewer can always construct one more input that goes wrong. A finding that
some input or order of events gives a wrong result blocks only when it names one
of these grounds:

- an existing sample, test data or an example in the spec that shows it;
- steps that a user or an upstream system can take through a public interface to
  get there.

Without grounds it is deferred; say that the input was constructed. A finding
about security, permissions or money needs none.

## Record

A first review records both axes. An approval has both `approved`,
`blocking: []`, and the deferred findings:

```yaml
deferred:
  - axis: standards
    finding: 'possible Feature Envy: report.go:41 reads three Run fields'
```

A blocked verdict sets `result: blocked`, marks each axis `approved` or
`blocked`, and lists every blocking finding:

```yaml
result: blocked
axes:
  standards: approved
  spec: blocked
blocking:
  - 'spec: AC-002 expects exit 2 on a missing file; cmd.go:88 exits 1'
deferred:
  - axis: standards
    finding: 'CONTRIBUTING.md requires a doc comment on exports; cmd.go:12 has none'
```

The reviewer reference names each axis's session. `mulix review`
refuses a blocked verdict without a blocked axis or without cited findings.

## A re-review

The Spec axis judges it alone, so leave `standards` out of `axes`. It says what
became of **every** blocking finding of the round before, Standards ones too,
quoted word for word as `mulix handoff` lists it:

```yaml
result: approved
axes:
  spec: approved
blocking: []
resolved:
  - finding: 'spec: AC-002 expects exit 2 on a missing file; cmd.go:88 exits 1'
    result: 'fixed: cmd.go:88 exits 2, asserted by TestMissingFile'
```

A finding that still holds goes under `blocking` again, word for word; one the
human waived, under `deferred` with its `waiver`. `mulix review` refuses the
verdict while an earlier finding is in none of the three.

## Waivers and repeated blocks

Only the human waives. A waived blocking finding moves to `deferred` with a
`waiver:` line that gives the human's reason.

Record every blocked re-review with `mulix review`, which counts the rounds. The
first two go back to build like the first review, without a question. When the
fix would change the spec, its acceptance or its scope, don't use up the rounds:
that is an amendment now.

When the third re-review blocks too, mulix refuses `verify-fail`, also after a red
final run or as a recovery, and any approval, until a human decided. Report the
findings, ask, and record the human's answer, never your own. They may also
decide earlier, from the first re-review on, while you fix in build too:

- **Another fix round:** `mulix review --decide fix --reason "<their reason>"`,
  then `verify-fail`. It covers one round: past the third re-review, one that
  blocks after it stops again. When the human accepts some findings and wants the others fixed,
  choose this, and move the accepted ones to `deferred` in the next review.
- **A waiver:** `mulix review --decide waive --reason "<their reason>"`. Then
  move every blocking finding, word for word, to `deferred`, each with a
  `waiver:` that contains that reason, approve each axis and run `mulix review`.
- **An amendment:** `mulix amend`, when the spec or the tasks are what is
  wrong. The rounds start over.

Decide while the report still holds the recorded blocked verdict: the decision
answers those findings. `mulix handoff` and `mulix state show` list the round,
the decision and its reason.
