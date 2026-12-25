#!/usr/bin/env python3
"""Show how long mulix changes took from their confirmation to their archive.

Reads the Claude Code session logs of this machine for the repositories you
name and prints, for each change that was archived, how its hours split into
final runs, work, reviews, the merge queue and waiting, then the medians and
how often the first review blocked. It writes nothing and sends nothing, and of a session it prints
figures and change IDs only.
"""
import argparse
from bisect import bisect_right
from collections import Counter, defaultdict
from concurrent.futures import ProcessPoolExecutor
from dataclasses import dataclass, field
from datetime import date
import json
import os
from pathlib import Path
import re
from statistics import median
import sys

# Importing flow_cost would leave a compiled copy of it in the checkout.
sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
import flow_cost  # noqa: E402

# Where several happen at once, the first of these counts.
KINDS = ("final run", "work", "review", "queue", "waiting")
RUN, WORK, REVIEW, QUEUE, WAITING = KINDS

VERIFY = re.compile(r"\bmulix\s+verify\b")
# The queue's run belongs to every change that waits in it.
QUEUE_RUN = re.compile(r"\bmulix\s+queue\s+run\b")
ENDED = re.compile(r"<task-id>([^<]+)</task-id>")
# Tools that only wait: for the human, or for what runs in the background.
WAITS = ("AskUserQuestion", "Monitor", "ScheduleWakeup", "TaskOutput")
SLEEPS = re.compile(r"\bsleep\s+[\d$]")


@dataclass
class Course:
    """One change: when it was confirmed and archived, and what happened between."""
    several: bool = False           # it had a breakdown into tasks
    confirmed: float | None = None  # it entered build
    archived: float | None = None   # it merged, and was closed
    blocked: bool | None = None     # whether its first review did
    queued: float | None = None     # how long it was in the merge queue, if ever
    spent: Counter = field(default_factory=Counter)

    @property
    def length(self):
        return self.archived - self.confirmed


def kind_of(name, given):
    """What the time of a tool call counts as, or None when it only waits."""
    command = str(given.get("command") or "")
    if VERIFY.search(command):
        return RUN
    if name in WAITS or SLEEPS.search(command) or QUEUE_RUN.search(command):
        return None
    if name in flow_cost.AGENTS and flow_cost.reviews(str(given.get("description") or ""), str(given.get("prompt") or "")):
        return REVIEW
    return WORK


def spans(path, reviewer):
    """The (start, end, kind) in which one transcript was busy. The time before
    a prompt is none: the session had ended its turn."""
    own, busy, calls, running, last = REVIEW if reviewer else WORK, [], {}, {}, None

    def ended(text, time):
        for task in ENDED.findall(text):
            if task in running:
                start, kind = running.pop(task)
                busy.append((start, time, kind))

    with open(path, encoding="utf-8", errors="replace") as lines:
        for line in lines:
            try:
                record = json.loads(line)
                time = flow_cost.seconds(record["timestamp"])
            except (ValueError, KeyError, TypeError):
                continue
            if record.get("type") == "queue-operation":
                ended(str(record.get("content") or ""), time)
            message = record.get("message")
            if record.get("type") not in ("assistant", "user") or not isinstance(message, dict):
                continue
            content = message.get("content")
            blocks = [b for b in content if isinstance(b, dict)] if isinstance(content, list) else []
            if record["type"] == "assistant":
                if last is not None:
                    busy.append((last, time, own))
                for block in blocks:
                    if block.get("type") == "tool_use" and isinstance(block.get("input"), dict):
                        kind = kind_of(block.get("name"), block["input"])
                        calls[block.get("id")] = time, own if kind == WORK and block.get("name") not in flow_cost.AGENTS else kind
            else:
                for block in blocks:
                    start, kind = calls.pop(block.get("tool_use_id"), (None, None))
                    if kind is None:
                        continue
                    launched = flow_cost.LAUNCHED.search(flow_cost.texts(block.get("content")))
                    if launched:
                        running[launched[1]] = start, kind
                    else:
                        busy.append((start, time, kind))
                ended(flow_cost.texts(content), time)
            # A summary written after a compaction carries an earlier time.
            last = max(time, last or time)
    return busy


def in_queue(events, end):
    """The spans that a change spent in the merge queue, up to its archive."""
    found, joined = [], None
    for time, joins in sorted(events):
        if joins:
            joined = time if joined is None else joined
        elif joined is not None:
            found.append((joined, time, QUEUE))
            joined = None
    return found if joined is None or joined >= end else [*found, (joined, end, QUEUE)]


def split(busy, start, end):
    """How the time from start to end divides among the kinds."""
    marks, on, spent, now = [], Counter(), Counter(), start
    for begun, over, kind in busy:
        begun, over = max(begun, start), min(over, end)
        if over > begun:
            marks += [(begun, 1, kind), (over, -1, kind)]
    for time, step, kind in sorted(marks) + [(end, 0, WAITING)]:
        spent[next((k for k in KINDS if on[k] > 0), WAITING)] += time - now
        on[kind] += step
        now = time
    return spent


def read(path):
    """What flow_cost keeps of a transcript, and when it was busy."""
    log = flow_cost.read(path)
    return log, spans(path, log.reviewer)


def courses(files):
    """The course of every change in the transcripts, by ID."""
    with ProcessPoolExecutor(min(4, os.cpu_count() or 1)) as pool:
        logs, busy = zip(*pool.map(read, files, chunksize=8))
    changes = flow_cost.collect(logs)
    of, mine = flow_cost.attribution(logs, changes), defaultdict(list)
    for log, found in zip(logs, busy):
        begun = min((m.time for m in log.messages.values()), default=0)
        for span in found:
            mine[of(log, begun if log.agent else span[0])].append(span)
    result = {}
    for name, change in changes.items():
        course = result[name] = Course(several=any(came == "tasks" for _, came, _ in change.moves))
        course.confirmed = next((t for t, came, to in change.moves if to == "build" and came not in ("verify", "archive")), None)
        if change.verdicts:
            course.blocked = min(change.verdicts)[1]
        if course.confirmed is not None:
            at = bisect_right(change.times, course.confirmed)
            # Nothing but its archive ends a change: it may have merged before it was verified.
            course.archived = next((t for t, came, to in change.moves[at:] if (came, to) == ("archive", "archive")), None)
        if course.archived is not None:
            queue = in_queue(change.queued, course.archived)
            course.queued = sum(over - begun for begun, over, _ in queue) if queue else None
            course.spent = split(mine[name] + queue, course.confirmed, course.archived)
    return result


def table(chosen):
    """The lines to print, for the confirmed changes given by ID."""
    done = {name: c for name, c in chosen.items() if c.archived is not None}
    if done:
        width = max(len(name) for name in done)
        yield f"{'change':<{width}}  tasks    hours  " + "  ".join(f"{k:>9}" for k in KINDS) + "  first review"
        for name, c in done.items():
            shares = "  ".join(f"{c.spent[k] / (c.length or 1):>9.0%}" for k in KINDS)
            first = {None: "not seen", True: "blocked", False: "approved"}[c.blocked]
            yield f"{name:<{width}}  {'several' if c.several else 'single':<7}  {c.length / 3600:>5.1f}  {shares}  {first}"
    for label, several in (("several tasks", True), ("single task", False)):
        hours = [c.length / 3600 for c in done.values() if c.several == several]
        waited = [c.spent[WAITING] / 3600 for c in done.values() if c.several == several]
        queued = [c.queued / 60 for c in done.values() if c.several == several and c.queued is not None]
        yield f"{label}: {len(hours)} change(s)" + (
            f", median {median(hours):.1f} h; waiting, median {median(waited):.1f} h" if hours else "")
        if queued:
            yield f"  in the merge queue: {len(queued)}, median {median(queued):.0f} min"
        first = [c.blocked for c in chosen.values() if c.several == several and c.blocked is not None]
        yield f"  first review blocked: {sum(first)} of {len(first)}" + (f" ({sum(first) / len(first):.0%})" if first else "")
    yield f"not archived yet: {len(chosen) - len(done)} change(s)"


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("repos", nargs="+", metavar="REPO", help="a repository; its sessions, and those below it, count")
    parser.add_argument("--since", type=date.fromisoformat, metavar="DATE", help="leave out changes confirmed before")
    parser.add_argument("--until", type=date.fromisoformat, metavar="DATE", help="leave out changes confirmed on or after")
    parser.add_argument("--logs", type=Path, metavar="DIR", default=Path(
        os.environ.get("CLAUDE_CONFIG_DIR") or Path.home() / ".claude") / "projects", help="where the session logs are")
    args = parser.parse_args(argv)
    if not args.logs.is_dir():
        parser.error(f"no session logs at {args.logs}")
    files = flow_cost.transcripts(args.logs, {p for r in args.repos for p in (Path(os.path.abspath(r)), Path(r).resolve())})
    if not files:
        parser.error("no session of these repositories in the logs")

    def wanted(course):
        if course.confirmed is None:
            return False
        day = date.fromtimestamp(course.confirmed)
        return (args.since is None or day >= args.since) and (args.until is None or day < args.until)

    print("\n".join(table({name: c for name, c in sorted(courses(files).items()) if wanted(c)})))
    return 0


if __name__ == "__main__":
    sys.exit(main())
