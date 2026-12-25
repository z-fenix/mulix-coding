import importlib.util
import json
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[1] / "flow_cost.py"
spec = importlib.util.spec_from_file_location("flow_cost", SCRIPT)
flow_cost = importlib.util.module_from_spec(spec)
sys.modules["flow_cost"] = flow_cost
spec.loader.exec_module(flow_cost)


class Session:
    """Writes the transcript of a session, one second per line."""

    def __init__(self, logs, repo, name, clock=0):
        folder = logs / re.sub(r"[^A-Za-z0-9]", "-", str(repo))
        self.repo, self.path, self.clock, self.calls = repo, folder / f"{name}.jsonl", clock, 0
        folder.mkdir(parents=True, exist_ok=True)

    def line(self, kind, message):
        self.clock += 1
        record = {"type": kind, "cwd": str(self.repo), "message": message,
                  "timestamp": f"2026-12-21T{self.clock // 60:02}:{self.clock % 60:02}:00.000Z"}
        with open(self.path, "a", encoding="utf-8") as out:
            out.write(json.dumps(record) + "\n")

    def ask(self, text):
        self.line("user", {"role": "user", "content": text})
        return self

    def say(self, tokens, tool=None, result="", **given):
        """An answer of that many tokens, stored in two lines as Claude Code
        does, with one tool call and its result."""
        self.calls += 1
        key = f"{self.path.stem}-{self.calls}"
        for part, blocks in ((min(1, tokens), [{"type": "text", "text": "SECRET answer"}]),
                             (tokens, [{"type": "tool_use", "id": key, "name": tool, "input": given}] if tool else [])):
            self.line("assistant", {"id": key, "content": blocks, "usage": {"output_tokens": part}})
        if tool:
            self.line("user", {"content": [{"type": "tool_result", "tool_use_id": key,
                                            "content": [{"type": "text", "text": result}]}]})
        return self

    def mulix(self, tokens, command, result=""):
        return self.say(tokens, "Bash", result, command=f"cd /x && mulix {command}")

    def move(self, change, came, to, tokens=10):
        return self.mulix(tokens, "state transition x", f'transitioned "{change}": {came} -> {to}')

    def agent(self, name, description, prompt="SECRET prompt", dispatch=1):
        """Starts an agent; its transcript begins now."""
        self.say(dispatch, "Agent", "done", description=description, prompt=prompt)
        folder = self.path.with_suffix("") / "subagents"
        folder.mkdir(parents=True, exist_ok=True)
        (folder / f"agent-{name}.meta.json").write_text(json.dumps({"description": description}), encoding="utf-8")
        agent = Session.__new__(Session)
        agent.repo, agent.path, agent.clock, agent.calls = self.repo, folder / f"agent-{name}.jsonl", self.clock, 0
        return agent.ask(prompt)


class FlowCostTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name).resolve()
        self.logs, self.repo = self.root / "logs", self.root / "shop"
        self.logs.mkdir()

    def session(self, name="one", repo=None, clock=0):
        return Session(self.logs, repo or self.repo, name, clock)

    def changes(self, *repos):
        files = flow_cost.transcripts(self.logs, set(repos or [self.repo]))
        return flow_cost.collect([flow_cost.read(f) for f in files])

    def run_main(self, *argv, code=0):
        done = subprocess.run([sys.executable, str(SCRIPT), "--logs", str(self.logs), *argv, str(self.repo)],
                              capture_output=True, encoding="utf-8", timeout=120)
        self.assertEqual(done.returncode, code, done.stderr)
        return done.stdout + done.stderr

    def assert_tokens(self, change, **want):
        self.assertEqual({k.replace(" ", "_").replace("-", "_"): v for k, v in change.tokens.items()}, want)

    def test_new_flow(self):
        s = self.session().ask("SECRET question").say(100)
        s.mulix(5, "new topic", 'created change "2026-12-21-topic": spec at x (phase: specify)').say(200)
        s.mulix(5, "state transition single-task", 'transitioned "2026-12-21-topic": specify -> build')
        s.say(1000, "Edit", file_path="/x/app.py").say(50, "Bash", command="git commit -m x")
        s.move("2026-12-21-topic", "build", "verify", 5)
        s.say(20, "Edit", file_path="/x/.mulix/.runtime/2026-12-21-topic/report.md")
        standards = s.agent("a", "Standards review", dispatch=3)
        spec_axis = s.agent("b", "Spec review", dispatch=4)
        standards.say(300)
        spec_axis.say(400)
        s.clock += 10
        s.mulix(5, "review", 'recorded blocked review for 2026-12-21-topic by "a; b" with 1 blocking findings, round 1; no tests were run.')
        s.move("2026-12-21-topic", "verify", "build", 5)
        s.agent("c", "Fix the review findings").say(500, "Edit", file_path="/x/app.py")
        s.clock += 10
        s.move("2026-12-21-topic", "build", "verify", 5)
        s.agent("d", "Spec re-review", dispatch=2).say(80)
        s.clock += 10
        s.mulix(5, "review", 'recorded content-bound review for 2026-12-21-topic by "d"; no tests were run')
        s.mulix(5, "verify")
        change = self.changes()["2026-12-21-topic"]
        self.assert_tokens(change, planning=300, implementation=1050, first_review=707, fixes=501, re_review=82, flow_steps=60)
        self.assertEqual(change.rounds, 1)

    def test_old_flow(self):
        """Design phase, receipts, task reviews and both axes again."""
        s = self.session().mulix(1, "new topic", 'created change "2026-12-07-topic": x').move("2026-12-07-topic", "specify", "design", 1)
        s.agent("check", "Review of the design").say(30)
        s.clock += 5
        s.move("2026-12-07-topic", "design", "tasks", 1).move("2026-12-07-topic", "tasks", "build", 1)
        s.agent("t1", "Build task 1").say(600, "Edit", file_path="/x/a.py")
        s.clock += 5
        s.mulix(40, "test run --task 1 -- pytest")
        s.agent("r1", "Review task 1", dispatch=0).say(50)
        s.clock += 5
        s.agent("t2", "Build task 2").say(600, "Edit", file_path="/x/b.py")
        s.clock += 5
        s.agent("r2", "Review task 2", dispatch=0).say(60)
        s.clock += 5
        s.move("2026-12-07-topic", "build", "verify", 1)
        for round_, name in (("第一轮", "评审"), ("第二轮", "复审"), ("第三轮", "复审")):
            s.agent(f"s{round_}", f"规范轴{name}", dispatch=0).say(10)
            s.agent(f"p{round_}", f"规格轴{name}", dispatch=0).say(20)
            s.clock += 5
            s.say(7, "Edit", file_path="/x/a.py")
        change = self.changes()["2026-12-07-topic"]
        self.assertEqual(change.tokens["first review"], 50 + 60 + 30)
        self.assertEqual(change.tokens["re-review"], 60)
        self.assertEqual(change.tokens["flow steps"], 1 + 1 + 1 + 1 + 40 + 1)
        self.assertEqual(change.tokens["planning"], 31)
        self.assertEqual(change.rounds, 2)

    def test_first_round_is_no_re_review(self):
        s = self.session().move("2026-12-21-topic", "tasks", "build").move("2026-12-21-topic", "build", "verify")
        s.agent("a", "规格轴复查").say(10)
        change = self.changes()["2026-12-21-topic"]
        self.assertEqual((change.tokens["first review"], change.tokens["re-review"], change.rounds), (11, 0, 0))

    def test_fixes_after_a_block_whose_way_back_is_missing(self):
        s = self.session().move("2026-12-21-topic", "tasks", "build").say(10).move("2026-12-21-topic", "build", "verify")
        s.mulix(1, "review", 'recorded blocked review for 2026-12-21-topic by "a" with 1 blocking findings, round 1').say(20)
        change = self.changes()["2026-12-21-topic"]
        self.assertEqual((change.tokens["implementation"], change.tokens["fixes"]), (10, 20))

    def test_two_changes_in_one_session(self):
        s = self.session().move("2026-12-21-a", "tasks", "build").say(10)
        s.move("2026-12-21-b", "tasks", "build").say(20)
        s.agent("x", "Do the rest", "Task 2 of .mulix/.runtime/2026-12-21-a/spec.md").say(300)
        s.agent("y", "Do more", "Go on").say(4000)
        s.clock += 5
        s.move("2026-12-21-b", "archive", "archive").say(50000)
        s.mulix(1, "handoff", "change: 2026-12-21-a\nphase: build\n")
        changes = self.changes()
        self.assertEqual(changes["2026-12-21-a"].tokens["implementation"], 50310)
        self.assertEqual(changes["2026-12-21-b"].tokens["implementation"], 4022)

    def test_reads_what_mulix_prints(self):
        """When mulix words one of these lines anew, the script must follow."""
        commands = SCRIPT.parents[1] / "internal" / "cliutil"
        printed = "".join(p.read_text("utf-8") for p in commands.glob("*.go") if not p.name.endswith("_test.go"))
        for text, pattern in (
                ('transitioned %q: %s -> %s', flow_cost.MOVED), ('created change %q', flow_cost.CREATED),
                ('recorded blocked review for %s by %q', flow_cost.REVIEWED),
                ('recorded content-bound review for %s by %q', flow_cost.REVIEWED), ('change: %s\\n', flow_cost.SHOWN),
                ('Change %s waits in the merge queue of %s, position', flow_cost.QUEUED),
                ('Change %s left the merge queue: %s', flow_cost.UNQUEUED),
                ('Change %s is archived%s.', flow_cost.ARCHIVED)):
            self.assertIn(text, printed)
            shown = text.replace("archived%s", "archived").replace("%q", '"topic"').replace("%s", "topic").replace("\\n", "\n")
            self.assertRegex(shown, pattern)

    def test_only_the_queue_is_read_in_the_background(self):
        """Without a merge queue the figures are those of every version before."""
        s = self.session().move("2026-12-21-a", "tasks", "build").say(10)
        s.mulix(1, "verify", "Command running in background with ID: v1. Output is being written to: /logs/v1.output")
        s.move("2026-12-21-b", "tasks", "build").say(20)
        s.say(1, "Read", 'transitioned "2026-12-21-a": verify -> build', file_path="/logs/v1.output").say(300)
        changes = self.changes()
        self.assertEqual(changes["2026-12-21-a"].tokens["implementation"], 10)
        self.assertEqual(changes["2026-12-21-b"].tokens["implementation"], 321)

    def test_forked_session_counts_once(self):
        s = self.session().move("2026-12-21-topic", "tasks", "build").say(10)
        (s.path.parent / "two.jsonl").write_text(s.path.read_text("utf-8"), encoding="utf-8")
        self.assertEqual(sum(self.changes()["2026-12-21-topic"].tokens.values()), 20)

    def test_quoted_output_is_no_event(self):
        s = self.session()
        s.say(10, "Bash", 'transitioned "2026-12-21-topic": tasks -> build', command="cat notes.txt")
        self.assertEqual(self.changes(), {})

    def test_only_sessions_of_the_repository(self):
        self.session().move("2026-12-21-topic", "tasks", "build")
        self.session("sub", self.repo / ".claude" / "worktrees" / "w").move("2026-12-21-worktree", "tasks", "build")
        self.session("other", self.root / "shop-web").move("2026-12-21-web", "tasks", "build")
        self.assertEqual(sorted(self.changes()), ["2026-12-21-topic", "2026-12-21-worktree"])

    def test_prints_figures_only(self):
        s = self.session().ask("SECRET question").move("2026-12-21-topic", "tasks", "build", 100)
        s.say(700).move("2026-12-21-topic", "build", "verify", 100)
        s.agent("a", "Spec review of SECRET", "SECRET prompt", dispatch=0).say(100, "Bash", "SECRET output", command="cat SECRET")
        self.session("two").move("2026-12-21-open", "tasks", "build")
        with open(s.path, "a", encoding="utf-8") as out:
            out.write("not json\n[]\n{\"timestamp\": 1}\n")
        out = self.run_main()
        self.assertNotIn("SECRET", out)
        self.assertRegex(out, r"(?m)^2026-12-21-topic +1k +0% +70% +0% +10% +0% +20% +0$")
        self.assertRegex(out, r"(?m)^all changes +1k ")
        self.assertIn("1 change(s); flow steps and re-review: 20.0% of the output tokens", out)
        self.assertIn("left out: 1 change(s) that did not reach their review", out)
        self.assertNotIn("topic", self.run_main("--since", "2026-12-23"))
        self.assertNotIn("topic", self.run_main("--until", "2026-12-20"))

    def test_refuses_what_it_cannot_read(self):
        self.assertIn("no session of these repositories", self.run_main(code=2))
        self.assertIn("no session logs at", self.run_main("--logs", str(self.root / "none"), code=2))


if __name__ == "__main__":
    unittest.main()
