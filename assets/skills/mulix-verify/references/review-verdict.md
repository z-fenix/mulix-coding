# Review verdict (workflow v2)

A subagent's finding is a lead, not evidence. Open the file, rule or spec
line each finding cites before you classify it, and drop a finding whose
citation does not hold. Each remaining finding is blocking, deferred, or
behavior beyond the spec.

## Classes

- **Blocking finding**: the diff breaks a documented project standard (cite
  the file and rule), or a spec requirement is missing or implemented wrongly
  (cite the AC/TC or spec line). An unresolved required constitution gate is
  blocking too. Start each entry with its axis: `standards: CONTRIBUTING.md
  requires …` or `spec: AC-002 …`, so the fix and the re-review can route it.
- **Deferred**: a judgement call, such as a code smell from the review's
  baseline or a style preference no documented rule requires. Record it with
  its axis and citation; it never blocks approval.
- **Behavior beyond the spec**: stop and ask the human. Removing it makes it
  a blocking finding; keeping it is an amendment through `mulix-using`, not a
  review outcome.

## Record

An approval has both axes `approved`, `blocking: []`, and the deferred
findings:

```yaml
deferred:
  - axis: standards
    finding: 'possible Feature Envy: report.go:41 reads three Receipt fields'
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
```

The reviewer reference names both axis sessions. `mulix review --expect`
refuses a blocked verdict without a blocked axis or without cited findings.

## Waivers and the second round

Only the human waives. A waived blocking finding moves to `deferred` with a
`waiver:` line that gives the human's reason. A re-review that still finds
blocking findings is a **second blocked review**: record it, then stop
instead of returning to build, report the findings, and let the human choose
another fix round, a waiver, or an amendment.
