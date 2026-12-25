#!/usr/bin/env python3
"""Show where the output tokens of each mulix change went.

Reads the Claude Code session logs of this machine for the repositories you
name and prints, for each change that reached its review, the shares of
planning, implementation, fixes, first review, re-review and flow steps, and
how often it was re-reviewed. It writes nothing and sends nothing, and of a
session it prints figures and change IDs only.
"""
import argparse
from bisect import bisect_right
from collections import Counter, defaultdict
from concurrent.futures import ProcessPoolExecutor
from dataclasses import dataclass, field
from datetime import date, datetime
import json
import os
from pathlib import Path
import re
import sys

KINDS = ("planning", "implementation", "fixes", "first review", "re-review", "flow steps")
PLANNING, BUILD, FIXES, FIRST, AGAIN, FLOW = KINDS

ID = r"[A-Za-z0-9][\w.-]*"
MOVED = re.compile(rf'transitioned "({ID})": (\w+) -> (\w+)')
CREATED = re.compile(rf'created change "({ID})"')
REVIEWED = re.compile(rf"recorded (blocked|content-bound) review for ({ID}) by ")
SHOWN = re.compile(rf"^change: +({ID})\s*$", re.M)
# What the merge queue says of a change; its own run adds the time, since the
# log only shows when somebody read its output.
AT = r"(?: \((20\d\d-\d\d-\d\dT[\d:]+Z)\))"
QUEUED = re.compile(rf"\bChange ({ID}) waits in the merge queue of ")
UNQUEUED = re.compile(rf"\bChange ({ID}) left the merge queue: .*?{AT}?$", re.M)
ARCHIVED = re.compile(rf"\bChange ({ID}) is archived{AT}?\.")
QUEUE_RUN = re.compile(r"\bmulix\s+queue\s+run\b")
LAUNCHED = re.compile(r"(?:running in background with |moved to the background \()ID: ([\w-]+)")
DATED = re.compile(r"\b20\d\d-\d\d-\d\d-[a-z0-9][a-z0-9-]*")

# The commands of every mulix so far, the retired ones too.
COMMAND = re.compile(
    r"(?:^|[\s;&|(/\"'])mulix\s+(?:amend|approve|baseline|cleanup|context|guard|handoff|integration|new|owed|preset"
    r"|queue|regression|review|state|status|task|test|tracker|verify)\b")
REPORT = re.compile(r"\b(?:report|progress)\.md\b")
SKILL = re.compile(r"\bskills/mulix-|^mulix-")
COMMIT = re.compile(r"\bgit\b[^\n;&|]*\bcommit\b")
SCRATCH = re.compile(r"/tmp/|/scratch")
EDITS = ("Edit", "MultiEdit", "NotebookEdit", "Write")
AGENTS = ("Agent", "Task")

REVIEW = re.compile(r"review|standards|\bspec[ -]axis|评审|审阅|复审|复评|复查|规范轴|规格轴", re.I)
REPEAT = re.compile(r"re-?review|incremental|increment\b|second round|round [2-9]|复审|复评|复查|增量|第[二三四五2-5 ]+[轮次]", re.I)
FIXER = re.compile(r"^\W*(?:fix|address|repair|implement|修|处理|实现)|\byou (?:fix|implement)|\bimplement(?:er|ing)\b|负责实现", re.I)


@dataclass
class Message:
    """One answer of the model: when, how many output tokens, and what for."""
    time: float
    tokens: int = 0
    flow: bool = False
    review: str = ""  # FIRST or AGAIN when it starts a reviewer


@dataclass
class Log:
    """What one transcript tells: a session, or an agent it started."""
    session: str
    agent: bool
    messages: dict = field(default_factory=dict)
    changes: list = field(default_factory=list)  # (time, change), as mulix named them
    moves: list = field(default_factory=list)    # (time, change, from, to)
    verdicts: list = field(default_factory=list)  # (time, change, it blocked)
    queued: list = field(default_factory=list)   # (time, change, it joined the merge queue)
    asked: list = field(default_factory=list)     # changes that an agent's first prompt may name
    edits: list = field(default_factory=list)
    prompts: list = field(default_factory=list)  # (time, says it is a re-review)
    reviewer: bool = False


def seconds(text):
    return datetime.fromisoformat(re.sub(r"[zZ]$", "+00:00", text)).timestamp()


def texts(content):
    """The text of a message or tool result, whichever way it is stored."""
    if isinstance(content, str):
        return content
    return "\n".join(b.get("text") or "" for b in content or [] if isinstance(b, dict) and b.get("type") == "text")


def reviews(description, prompt, edited=False):
    """Whether an agent reviews, going by its description, else by its prompt."""
    if REVIEW.search(description):
        return not FIXER.search(description)
    head = prompt[:200]
    return bool(REVIEW.search(head)) and not FIXER.search(description) and not FIXER.search(head) and not edited


def repeats(description, prompt):
    return bool(REPEAT.search(description) or REPEAT.search(prompt[:200]))


def is_flow(name, given):
    """Whether a tool call serves the flow rather than the change itself."""
    command, path = str(given.get("command") or ""), str(given.get("file_path") or "")
    if name == "Skill":
        return bool(SKILL.search(str(given.get("skill") or "")))
    return bool(COMMAND.search(command) or REPORT.search(path) or SKILL.search(path) or SKILL.search(command)
                or REPORT.search(command) and ".mulix/" in command)


def read(path):
    """The Log of one transcript; lines that do not parse are left out."""
    path = Path(path)
    agent = "subagents" in path.parts
    log = Log(path.parts[path.parts.index("subagents") - 1] if agent else path.stem, agent)
    description, first, mulix, queue, running = "", None, set(), set(), set()
    if agent:
        try:
            description = str(json.loads(path.with_suffix(".meta.json").read_text("utf-8")).get("description") or "")
        except (OSError, ValueError, AttributeError):
            pass
    with open(path, encoding="utf-8", errors="replace") as lines:
        for line in lines:
            try:
                record = json.loads(line)
                time, message = seconds(record["timestamp"]), record["message"]
                content = message["content"]
            except (ValueError, KeyError, TypeError):
                continue
            blocks = [b for b in content if isinstance(b, dict)] if isinstance(content, list) else []
            if record.get("type") == "assistant":
                entry = log.messages.setdefault(message.get("id") or record.get("uuid"), Message(time))
                entry.tokens = max(entry.tokens, (message.get("usage") or {}).get("output_tokens") or 0)
                for block in blocks:
                    if block.get("type") != "tool_use" or not isinstance(block.get("input"), dict):
                        continue
                    name, given = block.get("name"), block["input"]
                    command = str(given.get("command") or "")
                    if COMMAND.search(command):
                        mulix.add(block.get("id"))
                    if QUEUE_RUN.search(command) or running and any(task in str(v) for v in given.values() for task in running):
                        queue.add(block.get("id"))  # it runs the merge queue, or reads what one in the background printed
                    if is_flow(name, given):
                        entry.flow = True
                    elif name in EDITS and not SCRATCH.search(str(given.get("file_path") or "")) or COMMIT.search(command):
                        log.edits.append(time)
                    if name in AGENTS:
                        about = str(given.get("description") or ""), str(given.get("prompt") or "")
                        if reviews(*about):
                            entry.review = AGAIN if repeats(*about) else FIRST
            elif record.get("type") == "user":
                for block in blocks:
                    # Only what mulix itself printed: other output may quote it.
                    if block.get("type") != "tool_result":
                        continue
                    out = texts(block.get("content")) if block.get("tool_use_id") in mulix | queue else ""
                    if block.get("tool_use_id") in queue:
                        running.update(LAUNCHED.findall(out))
                    if out:
                        log.queued += [(time, m[1], True) for m in QUEUED.finditer(out)]
                        log.queued += [(seconds(m[2]) if m[2] else time, m[1], False) for m in UNQUEUED.finditer(out)]
                        log.moves += [(seconds(m[2]) if m[2] else time, m[1], "archive", "archive") for m in ARCHIVED.finditer(out)]
                    if block.get("tool_use_id") in mulix:
                        log.moves += [(time, *m.groups()) for m in MOVED.finditer(out)]
                        log.verdicts += [(time, m[2], m[1] == "blocked") for m in REVIEWED.finditer(out)]
                        log.changes += [(time, m[1]) for p in (CREATED, SHOWN, MOVED) for m in p.finditer(out)]
                said = texts(content)
                if agent and said and not record.get("isMeta") and not said.startswith("<"):
                    first = said if first is None else first
                    log.prompts.append((time, repeats(description if said is first else "", said)))
    log.changes += [v[:2] for v in log.verdicts]
    log.asked = DATED.findall(first or "")
    log.reviewer = agent and reviews(description, first or "", bool(log.edits))
    log.changes.sort()
    return log


class Change:
    """The course of one change over every session that worked on it."""

    def __init__(self):
        self.moves, self.verdicts, self.queued = set(), set(), set()
        self.edits, self.starts, self.tokens = [], [], Counter()
        self.rounds, self.first = 0, float("-inf")

    def order(self):
        self.blocked = [t for t, blocked in self.verdicts if blocked]
        self.moves = sorted(self.moves)
        self.times = [m[0] for m in self.moves]

    def stage(self, time):
        """Planning, implementation or fixes: what work at that time was for."""
        stage, begun = PLANNING, 0
        for at, came, to in self.moves[:bisect_right(self.times, time)]:
            if to in ("specify", "design", "tasks"):
                stage = PLANNING
            elif to == "build":
                stage, begun = FIXES if came in ("verify", "archive") else BUILD, at
        # The way back to build may be missing in the logs.
        return FIXES if stage == BUILD and any(begun < t <= time for t in self.blocked) else stage

    def judge(self):
        """Sort the reviewers into rounds. A round lasts until files change or
        a verdict is recorded. The first one is no re-review, whatever it is
        called; a later one is when it says so or a verdict came before it."""
        verdicts = [t for t, _ in self.verdicts]
        back = [t for t, came, to in self.moves if (came, to) == ("verify", "build")]
        self.verdict = min(verdicts + back, default=float("inf"))
        marks, groups = sorted(self.edits + verdicts), {}
        for time, said in sorted(self.starts):
            if self.stage(time) != PLANNING:
                groups.setdefault(bisect_right(marks, time), []).append((time, said))
        rounds = list(groups.values())
        if rounds:
            self.first = rounds[0][-1][0]
        self.rounds = sum(any(self.review(*start) == AGAIN for start in group) for group in rounds)

    def review(self, time, said):
        """Which review one that started at that time was."""
        if self.stage(time) == PLANNING:
            return PLANNING  # a check of the design
        return AGAIN if time > self.first and (said or time > self.verdict) else FIRST


def owner(changes, time, archived):
    """The change a session was on: the last one mulix named, or the next one
    before the first and after an archived one."""
    at = bisect_right(changes, (time, "\uffff")) - 1
    if at < 0:
        return changes[0][1]
    name = changes[at][1]
    if archived.get(name, float("inf")) <= time:
        return next((c for _, c in changes[at + 1:] if c != name), name)
    return name


def attribution(logs, changes):
    """The function that names the change, of those given by ID, that a
    transcript was on at a time."""
    archived = {name: time for log in logs for time, name, came, to in log.moves
                if came == "archive" and to not in ("build", "tasks", "design", "specify")}
    sessions = {log.session: log.changes for log in logs if not log.agent}

    def of(log, time):
        if log.agent and log.changes:
            return log.changes[0][1]
        asked = next((name for name in log.asked if name in changes), None)
        if asked:
            return asked
        named = sessions.get(log.session)
        return owner(named, time, archived) if named else None

    return of


def collect(logs):
    """The changes in the logs, by ID."""
    changes, seen = defaultdict(Change), set()
    for log in logs:
        for time, name, came, to in log.moves:
            changes[name].moves.add((time, came, to))
        for time, name, blocked in log.verdicts:
            changes[name].verdicts.add((time, blocked))
        for time, name, joined in log.queued:
            changes[name].queued.add((time, joined))
    for change in changes.values():
        change.order()
    of = attribution(logs, changes)

    # Which review a reviewer belongs to depends on all of them.
    begun = [min((m.time for m in log.messages.values()), default=0) for log in logs]
    for log, start in zip(logs, begun):
        for time in log.edits:
            name = of(log, start if log.agent else time)
            if name in changes:
                changes[name].edits.append(time)
        if log.reviewer and of(log, start) in changes:
            changes[of(log, start)].starts += log.prompts
    for change in changes.values():
        change.judge()

    for log, start in zip(logs, begun):
        for key, message in log.messages.items():
            change = changes.get(of(log, start if log.agent else message.time))
            if change is None or key in seen:
                continue  # a forked session repeats the answers before the fork
            seen.add(key)
            if log.reviewer:
                kind = change.review(*max([p for p in log.prompts if p[0] <= message.time], default=(message.time, False)))
            elif message.review:
                kind = change.review(message.time, message.review == AGAIN)
            else:
                kind = FLOW if message.flow else change.stage(message.time)
            change.tokens[kind] += message.tokens
    return changes


def started_in(folder):
    """The directory in which the sessions of a log folder started."""
    for path in sorted(folder.glob("*.jsonl")):
        with open(path, encoding="utf-8", errors="replace") as lines:
            for line in lines:
                try:
                    return Path(json.loads(line)["cwd"])
                except (ValueError, KeyError, TypeError):
                    continue
    return None


def transcripts(logs, repos):
    """The transcripts of the sessions that started in the repositories or
    below. A folder's name is its directory's, with every separator a dash, so
    shop-web looks like a directory of shop."""
    names = [re.sub(r"[^A-Za-z0-9]", "-", str(r)) for r in repos]
    found = []
    for folder in sorted(p for p in logs.iterdir() if p.is_dir() and p.name.startswith(tuple(names))):
        directory = started_in(folder)
        if directory and any(r == directory or r in directory.parents for r in repos):
            found += sorted(folder.rglob("*.jsonl"))
    return found


def amount(tokens):
    return f"{tokens / 1e6:.1f}M" if tokens >= 1e6 else f"{tokens / 1e3:.0f}k"


def table(changes):
    """The lines to print, for the changes given by ID."""
    width = max([len(name) for name in changes] + [len("all changes")])
    yield f"{'change':<{width}}  tokens  " + "  ".join(KINDS) + "  re-review rounds"

    def row(name, tokens, rounds):
        total = sum(tokens.values()) or 1
        cells = "  ".join(f"{tokens[k] / total:>{len(k)}.0%}" for k in KINDS)
        return f"{name:<{width}}  {amount(sum(tokens.values())):>6}  {cells}  {rounds:>16}"

    whole, rounds = Counter(), 0
    for name, change in changes.items():
        whole += change.tokens
        rounds += change.rounds
        yield row(name, change.tokens, change.rounds)
    yield row("all changes", whole, rounds)
    total = sum(whole.values()) or 1
    yield (f"{len(changes)} change(s); flow steps and re-review: {(whole[FLOW] + whole[AGAIN]) / total:.1%} "
           "of the output tokens")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("repos", nargs="+", metavar="REPO", help="a repository; its sessions, and those below it, count")
    parser.add_argument("--since", type=date.fromisoformat, metavar="DATE", help="leave out changes whose last step was before")
    parser.add_argument("--until", type=date.fromisoformat, metavar="DATE", help="leave out changes whose last step was on or after")
    parser.add_argument("--logs", type=Path, metavar="DIR", default=Path(
        os.environ.get("CLAUDE_CONFIG_DIR") or Path.home() / ".claude") / "projects", help="where the session logs are")
    args = parser.parse_args(argv)
    if not args.logs.is_dir():
        parser.error(f"no session logs at {args.logs}")
    repos = {p for r in args.repos for p in (Path(os.path.abspath(r)), Path(r).resolve())}
    files = transcripts(args.logs, repos)
    if not files:
        parser.error("no session of these repositories in the logs")
    with ProcessPoolExecutor(min(4, os.cpu_count() or 1)) as pool:
        changes = collect(list(pool.map(read, files, chunksize=8)))

    def wanted(change):
        last = date.fromtimestamp(change.times[-1]) if change.times else date.min
        return (args.since is None or last >= args.since) and (args.until is None or last < args.until)

    chosen = {name: c for name, c in sorted(changes.items()) if wanted(c)}
    reviewed = {name: c for name, c in chosen.items() if any(to == "verify" for _, _, to in c.moves)}
    if reviewed:
        print("\n".join(table(reviewed)))
    print(f"left out: {len(chosen) - len(reviewed)} change(s) that did not reach their review")
    return 0


if __name__ == "__main__":
    sys.exit(main())
