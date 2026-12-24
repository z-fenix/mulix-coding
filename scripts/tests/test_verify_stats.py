"""verify_stats.py counts made-up reports; mulix's own format is pinned by
internal/quality/verify_stats_test.go, which writes verify_stats_report.md."""
import contextlib
from datetime import datetime, timedelta, timezone
import importlib.util
import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest import mock

HERE = Path(__file__).resolve().parent
CURRENT = (HERE / "verify_stats_report.md").read_text("utf-8")


def load():
    spec = importlib.util.spec_from_file_location("verify_stats_test_module", HERE.parent / "verify_stats.py")
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


stats = load()

BLOCKED = """```mulix-review
result: blocked
blocking:
  - 'spec: AC-001 is missing'
  - 'spec: AC-002 exits 1'
deferred: []
```
"""

# From v0.6.0 to v0.8.0 every run named its stage.
STAGED = CURRENT.replace("Z: fail; ", "Z verify: fail; ").replace("- Success: true\n", "- Stage: verify; task: 0; success: true\n")

# Before v0.6.0 every run was kept in full, and a named run came first.
OLD = """# Report

```mulix-review
result: approved
blocking: []
deferred:
  - axis: standards
    finding: 'one'
  - axis: spec
    finding: 'two'
    waiver: 'the human accepted it'
```

### Quality run old1

- Stage: named; task: 0; success: false
- Started: 2026-12-10T01:00:00.123456789Z
- Finished: 2026-12-10T01:01:00Z
- Suite unit: exit 1; passed 1, failed 1, skipped 0

### Quality run old2

- Stage: verify; task: 0; success: true
- Started: 2026-12-10T02:00:00.123456789Z
- Finished: 2026-12-10T02:10:00.123456789Z
- Suite unit: exit 0; passed 2, failed 0, skipped 0
"""

STATE = """change: made-up
owed_suites:
    - suite: stack
      reason: no stack here
owed_payments:
    - suite: stack
      commit: abc
      passed: 4
      at: {at}
archived: true
"""


class Repository:
    def __init__(self, root, name):
        self.root = root / name
        self.root.mkdir()
        self.git("init", "-q", "-b", "main")
        self.git("config", "user.name", "Tester")
        self.git("config", "user.email", "tester@example.invalid")
        self.git("config", "commit.gpgsign", "false")
        self.commit(40, {"README.md": "x\n", ".gitignore": "state.yaml\n"})

    def git(self, *args, days=0):
        when = (datetime.now(timezone.utc) - timedelta(days=days)).isoformat()
        env = dict(os.environ, GIT_AUTHOR_DATE=when, GIT_COMMITTER_DATE=when)
        return subprocess.run(["git", *args], cwd=self.root, env=env, check=True, capture_output=True, text=True).stdout.strip()

    def commit(self, days, files):
        for name, text in files.items():
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(text, "utf-8", newline="\n")
        self.git("add", "-A")
        self.git("commit", "-qm", "work", days=days)

    def merge(self, change, days, *versions, state=None, **code):
        """Merge a change whose report had these versions; returns the merge."""
        home = f".mulix/.runtime/{change}/"
        self.git("switch", "-qc", change)
        files = {home + "spec.md": f"> Change: `{change}`\n", **{f"{k}.go": v for k, v in code.items()}}
        for report in versions:
            self.commit(days + 1, {**files, home + "report.md": report})
        self.git("switch", "-q", "main")
        self.git("merge", "-q", "--no-ff", "-m", "merge", change, days=days)
        if state is not None:
            (self.root / home / "state.yaml").write_text(state, "utf-8")
        return self.git("rev-parse", "HEAD")


class VerifyStatsTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="mulix-verify-stats-test-")
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.commands = []
        real = stats.run

        def run(argv, cwd):
            self.commands.append(argv)
            return self.prs if argv[0] == "gh" else real(argv, cwd)

        self.prs = None
        patch = mock.patch.object(stats, "run", run)
        patch.start()
        self.addCleanup(patch.stop)

    def count(self, *argv, since=30):
        day = (datetime.now().astimezone() - timedelta(days=since)).date().isoformat()
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            self.assertEqual(stats.main(["--since", day, *map(str, argv)]), 0)
        return out.getvalue()

    def assertLines(self, out, *wants):
        got = [" ".join(line.split()) for line in out.splitlines()]
        for want in wants:
            self.assertIn(want, got, out)

    def test_counts_runs_reviews_times_and_debts(self):
        repo = Repository(self.root, "shop")
        ago = lambda days: (datetime.now(timezone.utc) - timedelta(days=days)).strftime("%Y-%m-%dT%H:%M:%S.123456789Z")
        repo.merge("change-before", 35, OLD)
        repo.merge("change-paid", 20, CURRENT, state=STATE.format(at=ago(10)))
        repo.merge("change-late", 20, STAGED, state=STATE.format(at=ago(2)))
        repo.merge("change-overdue", 19, CURRENT, state="archived: false\n")
        repo.merge("change-open", 3, CURRENT, state="archived: false\n")
        repo.merge("change-elsewhere", 3, CURRENT)
        repo.merge("change-old-format", 2, BLOCKED, OLD)
        repo.merge("change-unverified", 1, "# Report\n\nMerged without a final run.\n")
        before = repo.git("status", "--porcelain", "--ignored"), repo.git("for-each-ref")

        out = self.count(repo.root, "--no-prs")
        self.assertLines(
            out,
            "changes with a report 7",
            "without a final run 1 of 7 (14%)",
            "first final run passed 1 of 6 (17%)",
            "final runs failed 10 of 21 (48%); 5 before any suite ran",
            "final runs not finished 5 of 21 (24%)",
            "runs with unstable suites 15 of 21 (71%): unit 15, api 5",
            "their causes change 5, environment 5",
            "failed by the change 5 of 21 (24%)",
            "review findings 2 deferred, 1 of them waived by a human",
            "blocked verdicts merged 1 with 2 finding(s)",
            "last final run median 1.5 min, longest 10.0 min",
            "suite api median 61.5s, longest 61.5s, 5 run(s)",
            "suite unit median 12.3s, longest 12.3s, 5 run(s)",
            "suite web median 0.4s, longest 0.4s, 5 run(s)",
            "owed suites 5: paid 1, paid late 1, open 1, overdue 1, unknown 1",
            "not paid in 14 days 2 of 5 (40%)",
            "code PRs not counted everywhere: gh is missing, refused or switched off",
        )
        self.assertNotIn("change-", out)
        self.assertTrue(out.startswith("shop (main), merged since "), out)

        # It only reads: Git was asked nothing else, and nothing moved.
        self.assertEqual({c[0] for c in self.commands}, {"git"})
        self.assertLessEqual({c[3] for c in self.commands}, {"rev-parse", "symbolic-ref", "worktree", "log", "show", "diff"})
        self.assertEqual(before, (repo.git("status", "--porcelain", "--ignored"), repo.git("for-each-ref")))

    def test_reads_runs_that_name_their_stage(self):
        self.assertEqual(STAGED.count(" verify: "), 2)
        self.assertEqual(stats.final_runs(STAGED), stats.final_runs(CURRENT))

    def test_reads_a_last_run_that_did_not_finish(self):
        # The section holds the latest run in full, not on one line.
        report = CURRENT.replace("- Success: true\n", "- Success: false\n- Did not finish, and no test failed: api killed, 1.0s in\n")
        self.assertEqual([r.unfinished for r in stats.final_runs(report)], [False, False, True, True])

    def test_names_the_unstable_suites_of_each_run(self):
        self.assertEqual([r.unstable for r in stats.final_runs(CURRENT)], [[], ["unit"], ["unit"], ["unit", "api"]])
        repo = Repository(self.root, "shop")
        repo.merge("change-a", 2, OLD)
        self.assertLines(self.count(repo.root, "--no-prs"), "runs with unstable suites 0 of 1 (0%)")

    def test_names_failures_without_a_cause(self):
        repo = Repository(self.root, "shop")
        repo.merge("change-a", 2, CURRENT.replace("- `run1`: environment: the database was down\n", ""))
        self.assertLines(
            self.count(repo.root, "--no-prs"),
            "their causes change 1, not recorded 1",
            "failed by the change 1 of 4 (25%), or more: some causes are not recorded",
        )

    def test_reads_a_report_committed_with_crlf(self):
        repo = Repository(self.root, "shop")
        repo.git("config", "core.autocrlf", "false")
        repo.merge("change-a", 2, (CURRENT + BLOCKED).replace("\n", "\r\n"))
        self.assertLines(self.count(repo.root, "--no-prs"), "their causes change 1, environment 1", "blocked verdicts merged 1 with 2 finding(s)", "suite api median 61.5s, longest 61.5s, 1 run(s)")

    def test_reads_the_states_in_a_submodules_main_checkout(self):
        repo = Repository(self.root, "shop")
        repo.git("init", "-q", "--separate-git-dir", str(self.root / "modules"))
        repo.git("config", "core.worktree", str(repo.root))
        repo.merge("change-open", 3, CURRENT, state="archived: false\n")
        tree = self.root / "tree"
        repo.git("worktree", "add", "-q", "--detach", str(tree))
        for checkout in (repo.root, tree):
            self.assertLines(self.count(checkout, "--branch", "main", "--no-prs"), "owed suites 1: open 1")

    def test_counts_code_prs_without_a_report_across_repositories(self):
        shop, web = Repository(self.root, "shop"), Repository(self.root, "web")
        merged = shop.merge("change-a", 2, CURRENT, value="package shop\n")
        web.merge("change-b", 2, CURRENT)
        files = lambda *names: [{"path": n} for n in names]
        self.prs = json.dumps([
            # GitHub's list of files is cut short; the merge has the report.
            {"number": 11, "files": files("value.go"), "mergeCommit": {"oid": merged}},
            {"number": 12, "files": files("other.go", "README.md"), "mergeCommit": None},
            {"number": 13, "files": files("docs/guide.html", "README.md", ".claude/settings.json"), "mergeCommit": None},
            {"number": 9, "files": files("last.go"), "mergeCommit": {"oid": "0" * 40}},
        ])
        out = self.count(shop.root, web.root)
        self.assertLines(out, "code PRs without report 2 of 3 (67%)", "#9, #12", "all 2 repositories", "code PRs without report 5 of 6 (83%)", "changes with a report 2")
        asked = [c for c in self.commands if c[0] == "gh"]
        self.assertEqual([c[1:3] for c in asked], [["pr", "list"]] * 2)
        self.assertNotIn("not counted", out)

    def test_refuses_what_it_cannot_read(self):
        repo = Repository(self.root, "shop")
        for argv in (["--since", "2026-12-01", str(self.root / "gone")], ["--since", "2026-12-01", "--branch", "gone", str(repo.root)], ["--since", "yesterday", str(repo.root)]):
            with self.assertRaises(SystemExit) as refused, contextlib.redirect_stderr(io.StringIO()):
                stats.main(argv)
            self.assertEqual(refused.exception.code, 2)


if __name__ == "__main__":
    unittest.main()
