#!/usr/bin/env python3
"""Count how verification went in repositories that use mulix.

Reads the reports merged into each repository's main branch and prints how
often final runs failed and why, which suites are unstable, what the reviews
found, how long the suites took, which owed suites were paid, and which merged
code pull requests carry no report. It writes nothing, fetches nothing and
prints no change's name.
"""
import argparse
from collections import Counter
from dataclasses import dataclass, field
from datetime import date, datetime, timedelta, timezone
import json
import os
from pathlib import Path
import re
import statistics
import subprocess
import sys

CAUSES = ("change", "existing", "environment", "unknown")
PAY_WITHIN = timedelta(days=14)  # ADR 0017
REPORT = re.compile(r"(?:^|/)\.mulix/\.runtime/[^/]+/report\.md$")
NO_CODE = re.compile(r"\.md$|(?:^|/)(?:docs|\.mulix|\.claude|\.codex|\.agents)/", re.I)

# Before v0.9.0 a run also named its stage; other stages than verify were runs
# of single tasks. Before, too, a run that did not finish read as failed.
HISTORY = re.compile(r"^- `([^`]+)` (\S+?)(?: (\w+))?: (pass|fail|incomplete|\?); (\d+) suite\(s\)(.*)$")
UNFINISHED = "- Did not finish, and no test failed: "
HEADING = re.compile(r"^### Quality run (\S+)\s*$")
RESULT = re.compile(r"^- (?:Success|Stage: (\w+); task: -?\d+; success): (true|false)\s*$")
TIME = re.compile(r"^- (Started|Finished): (\S+)\s*$")
SUITE = re.compile(r"^- Suite (\S+): (.*)$")
TOOK = re.compile(r"; took (\d+(?:\.\d+)?)s(?: \(reused from run .*\))?$")
OWED = re.compile(r", \d+ owed and not run \(([^)]*)\)")
UNSTABLE = re.compile(r"; unstable: ([^;]*)")
EARLIER = re.compile(r"^  - Unstable: failed in run \S+ on the same content and passed since")
CAUSE = re.compile(r"^- `([^`]+)`: (.*)$")


def run(argv, cwd):
    """Run a command that only reads; None when it fails."""
    env = dict(os.environ, GIT_OPTIONAL_LOCKS="0", GH_PROMPT_DISABLED="1", GH_NO_UPDATE_NOTIFIER="1")
    try:
        done = subprocess.run(argv, cwd=cwd, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                              stderr=subprocess.DEVNULL, timeout=120, check=False)
    except (OSError, subprocess.TimeoutExpired):
        return None
    if done.returncode != 0:
        return None
    # A report may be committed with CRLF.
    return done.stdout.decode("utf-8", "replace").replace("\r\n", "\n")


def git(repo, *args):
    return run(["git", "-c", "core.quotepath=off", *args], repo)


def gh(repo, *args):
    return run(["gh", *args], repo)


def moment(text):
    """An RFC 3339 time; fractions beyond microseconds are dropped."""
    text = re.sub(r"(\.\d{1,6})\d*", lambda m: m[1].ljust(7, "0"), text.strip().strip("\"'"))
    return datetime.fromisoformat(re.sub(r"[zZ]$", "+00:00", text))


@dataclass
class Run:
    """One final run, as the report keeps it."""
    id: str
    started: datetime
    passed: bool = False
    unfinished: bool = False
    suites: int = 0
    owed: list = field(default_factory=list)
    unstable: list = field(default_factory=list)
    finished: datetime = None
    seconds: dict = field(default_factory=dict)


def listed(pattern, line):
    """The suites that a run's line names there, without those that proved unstable in an earlier run."""
    found = pattern.search(line)
    return [suite for suite in found[1].split(", ") if not suite.endswith(" (earlier)")] if found else []


def final_runs(report):
    """The final runs in a report, oldest first. Reports from before v0.6.0
    keep every run in full, later ones only the latest."""
    runs, block, stage, suite, reused = [], None, "", "", False

    def close():
        if block is not None and stage == "verify" and block.started:
            runs.append(block)

    for line in report.splitlines():
        if m := HEADING.match(line):
            close()
            block, stage = Run(m[1], None), ""
        elif line.startswith("#") and not line.startswith("####"):
            close()
            block = None
        elif m := HISTORY.match(line):
            if m[3] in (None, "verify"):
                runs.append(Run(m[1], moment(m[2]), m[4] == "pass", m[4] == "incomplete", int(m[5]), listed(OWED, m[6]), listed(UNSTABLE, m[6])))
        elif block is None:
            continue
        elif m := RESULT.match(line):
            stage, block.passed = m[1] or "verify", m[2] == "true"
        elif line.startswith(UNFINISHED):
            block.unfinished = True
        elif m := TIME.match(line):
            setattr(block, m[1].lower(), moment(m[2]))
        elif line.startswith("  - Unstable: "):
            block.unstable += [] if reused or EARLIER.match(line) else [suite]
        elif m := SUITE.match(line):
            suite, reused = m[1], "(reused from run " in m[2]
            block.suites += 1
            if m[2].startswith("owed, not run: "):
                block.owed.append(m[1])
            elif took := TOOK.search(m[2]):
                block.seconds[m[1]] = float(took[1])
    close()
    return sorted(runs, key=lambda r: r.started)


def section(report, heading):
    m = re.search(rf"^## {re.escape(heading)}[ \t]*\n(.*?)(?=^##? |\Z)", report, re.M | re.S)
    return m[1] if m else ""


def failure_causes(report):
    """Run ID to the causes its line names, one per suite at most."""
    causes = {}
    for line in section(report, "Final run failures").splitlines():
        if m := CAUSE.match(line.strip()):
            named = re.findall(rf"\b({'|'.join(CAUSES)})\s*:", m[2])
            causes.setdefault(m[1], set()).update(named)
    return causes


def verdicts(report):
    """The mulix-review fences: result, blocking, deferred and waived findings."""
    out = []
    for body in re.findall(r"^```mulix-review[ \t]*\n(.*?)^```", report, re.M | re.S):
        result = re.search(r"^result: (\w+)", body, re.M)
        blocking = re.search(r"^blocking:[ \t]*\n((?:[ \t-].*\n)*)", body, re.M)
        out.append({
            "result": result[1] if result else "",
            "blocking": len(re.findall(r"^\s*- ", blocking[1], re.M)) if blocking else 0,
            "deferred": len(re.findall(r"^[\s-]*finding:", body, re.M)),
            "waived": len(re.findall(r"^[\s-]*waiver:", body, re.M)),
            "text": body,
        })
    return out


def payments(state):
    """Suite to the time it passed after the merge, from a change's state.yaml."""
    block = re.search(r"^owed_payments:[ \t]*\n((?:[ \t-].*\n?)*)", state, re.M)
    paid = {}
    for item in re.split(r"^\s*- (?=\w+:)", block[1], flags=re.M)[1:] if block else []:
        suite, at = re.search(r"^\s*suite: (\S+)", item, re.M), re.search(r"^\s*at: (\S+)", item, re.M)
        if suite and at:
            paid[suite[1].strip("\"'")] = moment(at[1])
    return paid


@dataclass
class Stats:
    changes: int = 0
    verified: int = 0
    first_passed: int = 0
    runs: int = 0
    failed: int = 0
    failed_unrun: int = 0
    unfinished: int = 0
    unstable_runs: int = 0
    unstable: Counter = field(default_factory=Counter)
    causes: Counter = field(default_factory=Counter)
    blocks: int = 0
    blocking: int = 0
    deferred: int = 0
    waived: int = 0
    minutes: list = field(default_factory=list)
    suites: dict = field(default_factory=dict)
    owed: Counter = field(default_factory=Counter)
    prs: int = 0
    unreported: list = field(default_factory=list)
    prs_unknown: bool = False

    def add(self, other):
        for name, value in vars(other).items():
            mine = getattr(self, name)
            if isinstance(value, dict) and not isinstance(value, Counter):
                for key, more in value.items():
                    mine.setdefault(key, []).extend(more)
            elif isinstance(value, bool):
                setattr(self, name, mine or value)
            else:
                setattr(self, name, mine + value)


def count_report(stats, report, now, merged, state):
    """Add one merged change's report. state is its state.yaml, if this
    machine has it."""
    runs, causes = final_runs(report), failure_causes(report)
    stats.changes += 1
    stats.verified += bool(runs)
    stats.first_passed += bool(runs) and runs[0].passed
    for r in runs:
        stats.runs += 1
        stats.unfinished += r.unfinished
        stats.unstable_runs += bool(r.unstable)
        stats.unstable.update(r.unstable)
        if not r.passed and not r.unfinished:
            stats.failed += 1
            stats.failed_unrun += r.suites == 0
            stats.causes.update(causes.get(r.id) or ["not recorded"])
    for v in verdicts(report)[-1:]:
        stats.deferred += v["deferred"]
        stats.waived += v["waived"]
    if not runs:
        return
    last = runs[-1]
    if last.finished:
        stats.minutes.append((last.finished - last.started).total_seconds() / 60)
    for suite, seconds in last.seconds.items():
        stats.suites.setdefault(suite, []).append(seconds)
    paid = payments(state) if state is not None else {}
    for suite in last.owed:
        if suite in paid:
            stats.owed["paid late" if paid[suite] - merged > PAY_WITHIN else "paid"] += 1
        elif state is None:
            stats.owed["unknown"] += 1
        else:
            stats.owed["overdue" if now - merged > PAY_WITHIN else "open"] += 1


def main_branch(repo):
    head = git(repo, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
    for ref in ([head.strip()] if head else []) + ["origin/main", "origin/master", "main", "master"]:
        if git(repo, "rev-parse", "--verify", "--quiet", ref + "^{commit}"):
            return ref
    return None


def merged_reports(repo, branch, since):
    """Report path to when it reached the branch, for those since then."""
    log = git(repo, "log", "--first-parent", "-m", "--no-renames", "--diff-filter=A", "--name-only",
              "--format=%x00%cI", "--since=" + since.isoformat(), branch) or ""
    out = {}
    for entry in log.split("\0")[1:]:
        when, *paths = entry.split("\n")
        out.update({p: moment(when) for p in paths if REPORT.search(p)})
    return out


def local_state(worktrees, report):
    for root in worktrees:
        try:
            return (Path(root) / report).with_name("state.yaml").read_text("utf-8", "replace")
        except OSError:
            continue
    return None


def count_prs(stats, repo, branch, since):
    """Merged pull requests that change code, and those without a report."""
    listed = gh(repo, "pr", "list", "--state", "merged", "--base", re.sub(r"^origin/", "", branch), "--limit", "1000",
                "--search", f"merged:>={since.date().isoformat()}", "--json", "number,files,mergeCommit")
    if listed is None:
        stats.prs_unknown = True
        return
    for pr in json.loads(listed):
        files = {f["path"] for f in pr.get("files") or []}
        # GitHub lists at most 100 files of each; the merge itself has them all.
        commit = (pr.get("mergeCommit") or {}).get("oid")
        if commit:
            files.update((git(repo, "diff", "--name-only", commit + "^1", commit) or "").splitlines())
        if all(NO_CODE.search(f) for f in files):
            continue
        stats.prs += 1
        if not any(REPORT.search(f) for f in files):
            stats.unreported.append(pr["number"])


def count_repository(repo, branch, since, now, prs=True):
    stats = Stats()
    listing = git(repo, "worktree", "list", "--porcelain") or ""
    worktrees = [line[len("worktree "):] for line in listing.splitlines() if line.startswith("worktree ")]
    # Git lists a submodule's main checkout by its repository, which names it.
    worktrees[:1] = [(git(top, "rev-parse", "--show-toplevel") or top).strip() for top in worktrees[:1]]
    for path, merged in sorted(merged_reports(repo, branch, since).items()):
        report = git(repo, "show", f"{branch}:{path}")
        if report is None:
            continue  # removed since
        count_report(stats, report, now, merged, local_state(worktrees, path))
        seen = set()
        for commit in (git(repo, "log", "--format=%H", branch, "--", path) or "").split():
            for v in verdicts(git(repo, "show", f"{commit}:{path}") or ""):
                if v["result"] == "blocked" and v["text"] not in seen:
                    seen.add(v["text"])
                    stats.blocks += 1
                    stats.blocking += v["blocking"]
    if prs:
        count_prs(stats, repo, branch, since)
    else:
        stats.prs_unknown = True
    return stats


def share(part, whole):
    return f"{part} of {whole}" + (f" ({100 * part / whole:.0f}%)" if whole else "")


def lines(stats):
    yield "changes with a report", str(stats.changes)
    yield "without a final run", share(stats.changes - stats.verified, stats.changes)
    yield "first final run passed", share(stats.first_passed, stats.verified)
    yield "final runs failed", share(stats.failed, stats.runs) + (f"; {stats.failed_unrun} before any suite ran" if stats.failed_unrun else "")
    yield "final runs not finished", share(stats.unfinished, stats.runs)
    suites = ", ".join(f"{suite} {count}" for suite, count in stats.unstable.most_common())
    yield "runs with unstable suites", share(stats.unstable_runs, stats.runs) + (f": {suites}" if suites else "")
    if stats.failed:
        yield "their causes", ", ".join(f"{c} {stats.causes[c]}" for c in (*CAUSES, "not recorded") if stats.causes[c])
        yield "failed by the change", share(stats.causes["change"], stats.runs) + (", or more: some causes are not recorded" if stats.causes["not recorded"] else "")
    yield "review findings", f"{stats.deferred} deferred, {stats.waived} of them waived by a human"
    yield "blocked verdicts merged", f"{stats.blocks} with {stats.blocking} finding(s)"
    if stats.minutes:
        yield "last final run", f"median {statistics.median(stats.minutes):.1f} min, longest {max(stats.minutes):.1f} min"
    for suite, seconds in sorted(stats.suites.items(), key=lambda s: -statistics.median(s[1])):
        yield f"  suite {suite}", f"median {statistics.median(seconds):.1f}s, longest {max(seconds):.1f}s, {len(seconds)} run(s)"
    owed = sum(stats.owed.values())
    if owed:
        late = stats.owed["paid late"] + stats.owed["overdue"]
        yield "owed suites", f"{owed}: " + ", ".join(f"{k} {stats.owed[k]}" for k in ("paid", "paid late", "open", "overdue", "unknown") if stats.owed[k])
        yield f"  not paid in {PAY_WITHIN.days} days", share(late, owed)
    else:
        yield "owed suites", "0"
    if stats.prs or not stats.prs_unknown:
        yield "code PRs without report", share(len(stats.unreported), stats.prs)
    if stats.prs_unknown:
        yield "code PRs", "not counted everywhere: gh is missing, refused or switched off"


def show(title, stats, numbers=False):
    print(title)
    for name, value in lines(stats):
        print(f"  {name:<26}{value}")
        if numbers and name == "code PRs without report" and stats.unreported:
            print(f"  {'':<26}" + ", ".join(f"#{n}" for n in sorted(stats.unreported)))
    print()


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("repositories", nargs="+", metavar="REPO", help="path of a local clone, fetched by you")
    parser.add_argument("--since", required=True, type=date.fromisoformat, metavar="YYYY-MM-DD", help="count what merged from this day on")
    parser.add_argument("--branch", help="main branch, as a ref each clone has (default: origin's own default branch)")
    parser.add_argument("--no-prs", action="store_true", help="don't ask GitHub, through gh, for the merged pull requests")
    args = parser.parse_args(argv)
    since = datetime.combine(args.since, datetime.min.time()).astimezone()
    now, total = datetime.now(timezone.utc), Stats()
    for path in args.repositories:
        top = git(path, "rev-parse", "--show-toplevel") if Path(path).is_dir() else None
        if top is None:
            parser.error(f"{path} is not a Git repository")
        repo = top.strip()
        branch = args.branch or main_branch(repo)
        if branch is None or git(repo, "rev-parse", "--verify", "--quiet", branch + "^{commit}") is None:
            parser.error(f"{path} has no branch {args.branch or 'main or master'}; name one with --branch")
        stats = count_repository(repo, branch, since, now, not args.no_prs)
        show(f"{Path(repo).name} ({branch}), merged since {args.since}", stats, numbers=True)
        total.add(stats)
    if len(args.repositories) > 1:
        show(f"all {len(args.repositories)} repositories", total)
    return 0


if __name__ == "__main__":
    sys.exit(main())
