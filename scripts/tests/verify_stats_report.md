# Report

## Final run failures

- `run1`: environment: the database was down
- `run2`: api: change: AC-002 broke

```mulix-review
reviewer: r
result: approved
axes:
  standards: approved
  spec: approved
blocking: []
deferred: []
```

## Quality runs

Written by `mulix verify`: the latest run in full, each earlier run on one line.

- `run1` 2026-12-15T01:02:03Z: fail; 0 suite(s); execution started but has not completed
- `run2` 2026-12-15T02:02:03Z: fail; 3 suite(s), 1 owed and not run (stack); failed: api; unstable: unit
- `run3` 2026-12-15T03:02:03Z: incomplete; 3 suite(s), 1 reused, 1 owed and not run (stack); did not finish: api; unstable: unit (reused)

### Quality run run4

- Success: true
- Started: 2026-12-15T04:02:03Z
- Finished: 2026-12-15T04:03:33Z
- Source: source
- Contract: contract
- Suite unit: exit 0; passed 3, failed 0, skipped 0; took 12.3s (reused from run run2, started 2026-12-15T01:02:03Z)
  - Unstable: `tests/test_a.py::test_b` failed, then passed when the suite ran again in the same run
- Suite api: exit 0; passed 2, failed 0, skipped 0; took 61.5s
  - Unstable: failed in run run2 on the same inputs
  - Command: [] (cwd )
  - stdout SHA-256: stdout
  - stderr SHA-256: stderr
- Suite stack: owed, not run: no stack here
  - Command: [] (cwd )
  - Preflight: exited 3
- Suite web: not applicable: no change under web/; took 0.4s
  - Command: [] (cwd )
  - stdout SHA-256: stdout
  - stderr SHA-256: stderr
