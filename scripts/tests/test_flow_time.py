import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[1] / "flow_time.py"
spec = importlib.util.spec_from_file_location("flow_time", SCRIPT)
flow_time = importlib.util.module_from_spec(spec)
sys.modules["flow_time"] = flow_time
spec.loader.exec_module(flow_time)

NAME = "2026-12-21-topic"


class Transcript:
    """Writes one transcript; every line says at which minute it was written."""

    def __init__(self, path, repo):
        self.path, self.repo, self.calls = path, repo, 0
        path.parent.mkdir(parents=True, exist_ok=True)

    def line(self, minute, kind, content):
        return self.write(minute, type=kind, message={"content": content})

    def write(self, minute, **fields):
        record = {"cwd": str(self.repo), **fields,
                  "timestamp": f"2026-12-21T{minute // 60:02}:{minute % 60:02}:00.000Z"}
        with open(self.path, "a", encoding="utf-8") as out:
            out.write(json.dumps(record) + "\n")
        return self

    def ask(self, minute, text="SECRET question"):
        return self.line(minute, "user", text)

    def say(self, minute):
        return self.line(minute, "assistant", [{"type": "text", "text": "SECRET answer"}])

    def tool(self, start, end, name, result="", **given):
        self.calls += 1
        key = f"{self.path.stem}-{self.calls}"
        self.line(start, "assistant", [{"type": "tool_use", "id": key, "name": name, "input": given}])
        return self.line(end, "user", [{"type": "tool_result", "tool_use_id": key, "content": [{"type": "text", "text": result}]}])

    def mulix(self, start, command, result="", end=None):
        return self.tool(start, start if end is None else end, "Bash", result, command=f"mulix {command}")

    def move(self, minute, came, to, name=NAME):
        return self.mulix(minute, "state transition x", f'transitioned "{name}": {came} -> {to}')

    def verdict(self, minute, blocked, name=NAME):
        return self.mulix(minute, "review", f"recorded {'blocked' if blocked else 'content-bound'} review for {name} by \"a\"")

    def agent(self, name, description, *minutes):
        """The transcript of an agent this session started, busy over minutes."""
        folder = self.path.with_suffix("") / "subagents"
        agent = Transcript(folder / f"agent-{name}.jsonl", self.repo)
        (folder / f"agent-{name}.meta.json").write_text(json.dumps({"description": description}), encoding="utf-8")
        agent.ask(minutes[0], "SECRET prompt")
        for minute in minutes[1:]:
            agent.say(minute)
        return agent


class FlowTimeTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name).resolve()
        self.logs, self.repo = self.root / "logs", self.root / "shop"
        self.folder = self.logs / flow_time.flow_cost.re.sub(r"[^A-Za-z0-9]", "-", str(self.repo))

    def session(self, name="one"):
        return Transcript(self.folder / f"{name}.jsonl", self.repo)

    def courses(self):
        return flow_time.courses(flow_time.flow_cost.transcripts(self.logs, {self.repo}))

    def run_main(self, *argv, code=0):
        done = subprocess.run([sys.executable, str(SCRIPT), "--logs", str(self.logs), *argv, str(self.repo)],
                              capture_output=True, encoding="utf-8", timeout=120)
        self.assertEqual(done.returncode, code, done.stderr)
        return done.stdout + done.stderr

    def assert_minutes(self, course, **want):
        got = {k.replace(" ", "_"): round(v / 60) for k, v in course.spent.items() if round(v / 60)}
        self.assertEqual(got, want)

    def test_where_the_time_went(self):
        s = self.session().ask(0).move(1, "specify", "build")
        s.say(11)                                             # 10 of work
        s.ask(71)                                             # 60 waiting for the human
        s.move(75, "build", "verify")                         # 4 of work
        s.tool(76, 86, "Agent", "done", description="Spec review", prompt="SECRET")  # 1 of work, 10 of review
        s.agent("a", "Spec review", 76, 86)
        s.verdict(86, False)
        s.mulix(87, "verify", end=117)                        # 1 of work, 30 of final run
        s.move(118, "verify", "archive")                      # 1 of work
        s.ask(178)                                            # 60 waiting for the merge
        s.move(180, "archive", "archive")                     # 2 of work
        s.ask(500).say(600)                                   # after its archive
        course = self.courses()[NAME]
        self.assertFalse(course.several)
        self.assertEqual(course.blocked, False)
        self.assertEqual(round(course.length / 60), 179)
        self.assertIsNone(course.queued)
        self.assert_minutes(course, work=19, waiting=120, review=10, final_run=30)

    def test_agents_and_runs_in_the_background_are_no_waiting(self):
        s = self.session().ask(0).move(1, "tasks", "build")
        s.tool(1, 1, "Agent", "Async agent launched successfully.\nagentId: a1", description="Build task 1", prompt="SECRET")
        s.agent("a1", "Build task 1", 1, 41)
        s.say(2)
        s.ask(43, "<task-notification>\n<task-id>a1</task-id>\n</task-notification>")  # 2 waiting between
        s.tool(43, 43, "Agent", "Async agent launched successfully.\nagentId: a2", description="Review task 1", prompt="SECRET")
        s.agent("a2", "Review task 1", 43, 53)
        s.agent("a3", "Build task 2", 43, 48)                 # beside the review, so 5 more of work and 5 of review
        s.ask(53, "<task-notification>\n<task-id>a2</task-id>\n</task-notification>")
        s.move(53, "build", "verify")
        s.tool(53, 53, "Bash", "Command running in background with ID: b1. Output is being written to: x", command="mulix verify")
        s.say(53)
        s.write(83, type="queue-operation", content="<task-notification>\n<task-id>b1</task-id>\n</task-notification>")
        s.ask(83, "<task-notification>\n<task-id>b1</task-id>\n</task-notification>")
        s.move(83, "verify", "archive").move(83, "archive", "archive")
        course = self.courses()[NAME]
        self.assertTrue(course.several)
        self.assert_minutes(course, work=45, waiting=2, review=5, final_run=30)

    def test_a_run_moved_to_the_background_goes_on(self):
        s = self.session().ask(0).move(1, "tasks", "build").move(1, "build", "verify")
        s.mulix(1, "verify", "Command did not complete within its 600s timeout and was moved to the background (ID: b7). Output is being written to: x", end=11)
        s.ask(41, "<task-notification>\n<task-id>b7</task-id>\n</task-notification>").move(41, "verify", "archive").move(41, "archive", "archive")
        self.assert_minutes(self.courses()[NAME], final_run=40)

    def test_a_change_whose_confirmation_is_not_in_the_logs_is_left_out(self):
        self.session().ask(0).move(1, "verify", "build").move(2, "build", "verify").move(3, "verify", "archive").move(4, "archive", "archive")
        self.assertIsNone(self.courses()[NAME].confirmed)
        self.assertNotIn(NAME, self.run_main())

    def test_a_question_dialog_is_waiting(self):
        s = self.session().ask(0).move(1, "tasks", "build").tool(1, 31, "AskUserQuestion", "yes")
        s.move(31, "build", "verify").move(31, "verify", "archive").move(31, "archive", "archive")
        self.assert_minutes(self.courses()[NAME], waiting=30)

    def test_a_command_that_only_waits_is_waiting(self):
        s = self.session().ask(0).move(1, "tasks", "build")
        s.tool(1, 61, "Bash", command="cd /x\nwhile ! gh pr view 5 | grep -q MERGED; do sleep 60; done")
        s.move(61, "build", "verify").move(61, "verify", "archive").move(61, "archive", "archive")
        self.assert_minutes(self.courses()[NAME], waiting=60)

    def test_a_summary_written_late_does_not_turn_the_night_into_work(self):
        """After a compaction the log goes on with a line from before it."""
        s = self.session().ask(0).move(1, "tasks", "build").say(11)
        s.ask(611).ask(12, "This session is being continued from a previous conversation").say(612)
        s.move(612, "build", "verify").move(612, "verify", "archive").move(612, "archive", "archive")
        self.assert_minutes(self.courses()[NAME], work=11, waiting=600)

    def test_fixes_count_until_the_archive(self):
        s = self.session().ask(0).move(0, "tasks", "build").move(10, "build", "verify").verdict(20, True)
        s.move(20, "verify", "build").move(40, "build", "verify").verdict(50, False).move(60, "verify", "archive")
        s.move(70, "archive", "build").move(80, "build", "verify").move(90, "verify", "archive").move(95, "archive", "archive")
        course = self.courses()[NAME]
        self.assertEqual((round(course.length / 60), course.blocked), (95, True))

    def test_a_change_that_merged_before_it_was_verified_counts(self):
        """The merge ends nothing, whoever made it, nor does a passed final run (AC-043)."""
        s = self.session().ask(0).move(0, "tasks", "build").move(30, "build", "verify")
        s.tool(31, 31, "Bash", "merged", command="gh pr merge 5 --merge")
        s = self.session("the-day-after").ask(600).mulix(601, "context show", f"change: {NAME}")
        s.mulix(602, "verify", end=612).move(612, "verify", "archive").move(620, "archive", "archive")
        course = self.courses()[NAME]
        self.assertEqual(round(course.length / 60), 620)
        self.assertEqual(round(course.spent["final run"] / 60), 10)
        self.assertIn("several tasks: 1 change(s), median 10.3 h", self.run_main())

    def test_the_time_in_the_merge_queue(self):
        """From joining to leaving, and again to the archive, as mulix wrote the
        times itself: the lead reads the output of its run only at the end (AC-043)."""
        other = "2026-12-21-other"
        s = self.session().ask(0).move(0, "tasks", "build").move(10, "build", "verify").move(20, "verify", "archive")
        s.mulix(20, "queue add", f"Change {NAME} waits in the merge queue of origin/main, position 1: candidate abc, PR #5.")
        s.mulix(25, "queue add", f"Change {NAME} waits in the merge queue of origin/main, position 1: candidate abc, PR #5.")
        lead = self.session("lead").ask(30)
        lead.mulix(30, "state show", f"change:        {NAME}")
        lead.mulix(30, "queue run", "queue: running unit on abc", end=50)  # its own time is nobody's work
        lead.mulix(50, "queue run", "Command running in background with ID: q1. Output is being written to: /logs/q1.output")
        s.ask(60).say(70)                                     # with what follows 20 of work while it waits there
        s.move(120, "archive", "build").say(125)
        s.move(130, "build", "verify").move(130, "verify", "archive")
        s.mulix(140, "queue add", f"Change {NAME} waits in the merge queue of origin/main, position 2: candidate abd, PR #5.")
        lead.ask(400, "<task-notification>\n<task-id>q1</task-id>\n</task-notification>")
        lead.tool(400, 400, "Read", f"  1\tChange {NAME} left the merge queue: the batch fails from it on: `unit` (2026-12-21T01:20:00Z)\n"
                  f"  2\tChange {NAME} is archived (2026-12-21T03:00:00Z).\n  3\tChange {other} is archived (2026-12-21T03:01:00Z). It merged as abc; the forge names abd.",
                  file_path="/logs/q1.output")
        lead.tool(401, 401, "Bash", f"Change {NAME} is archived (2026-12-21T02:00:00Z).", command="cat notes.md")
        found = self.courses()
        course = found[NAME]
        self.assertEqual((round(course.length / 60), round(course.queued / 60)), (180, 60 + 40))
        self.assertEqual(round(course.spent["queue"] / 60), 75)  # 5 more before the second add
        self.assertIn(other, found)
        out = self.run_main()
        self.assertIn("  in the merge queue: 1, median 100 min", out)
        self.assertRegex(out, r"change +tasks +hours +final run +work +review +queue +waiting +first review")

    def test_summary(self):
        other, third, open_ = "2026-12-21-other", "2026-12-21-third", "2026-12-21-open"
        self.session("a").ask(0).move(0, "tasks", "build").move(1, "build", "verify").verdict(2, True).move(599, "verify", "archive").move(600, "archive", "archive")
        self.session("b").ask(0).move(0, "tasks", "build", other).verdict(2, False, other).move(239, "verify", "archive", other).move(240, "archive", "archive", other)
        self.session("c").ask(0).move(0, "specify", "build", third).verdict(2, True, third).move(89, "verify", "archive", third).move(90, "archive", "archive", third)
        self.session("d").ask(0).move(0, "specify", "build", open_).verdict(2, True, open_).move(100, "verify", "archive", open_)
        before = {p: p.read_bytes() for p in self.root.rglob("*") if p.is_file()}
        out = self.run_main()
        self.assertEqual({p: p.read_bytes() for p in self.root.rglob("*") if p.is_file()}, before)
        for want in ("several tasks: 2 change(s), median 7.0 h", "  first review blocked: 1 of 2 (50%)",
                     "single task: 1 change(s), median 1.5 h", "  first review blocked: 2 of 2 (100%)",
                     "not archived yet: 1 change(s)"):
            self.assertIn(want, out)
        self.assertNotIn("SECRET", out)
        self.assertNotIn("in the merge queue", out)
        self.assertNotIn(open_, out)
        self.assertIn("several tasks: 0 change(s)", self.run_main("--since", "2026-12-23"))
        self.assertIn("several tasks: 0 change(s)", self.run_main("--until", "2026-12-20"))

    def test_it_leaves_nothing_beside_itself(self):
        """Python would keep a compiled copy of flow_cost.py there."""
        self.session().ask(0).move(0, "specify", "build").move(90, "archive", "archive")
        scripts = self.root / "scripts"
        scripts.mkdir()
        for name in ("flow_time.py", "flow_cost.py"):
            shutil.copy(SCRIPT.with_name(name), scripts)
        env = {k: v for k, v in os.environ.items() if k not in ("PYTHONDONTWRITEBYTECODE", "PYTHONPYCACHEPREFIX")}
        done = subprocess.run([sys.executable, str(scripts / "flow_time.py"), "--logs", str(self.logs), str(self.repo)],
                              env=env, capture_output=True, encoding="utf-8", timeout=120)
        self.assertEqual((done.returncode, done.stderr), (0, ""))
        self.assertIn(NAME, done.stdout)
        self.assertEqual(sorted(p.name for p in scripts.rglob("*")), ["flow_cost.py", "flow_time.py"])

    def test_no_session(self):
        self.logs.mkdir()
        self.assertIn("no session of these repositories", self.run_main(code=2))


if __name__ == "__main__":
    unittest.main()
