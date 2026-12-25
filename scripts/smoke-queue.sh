#!/usr/bin/env bash
# Smoke test of the merge queue: the example project gets a queue and a remote
# on this machine, two changes are taken into it and merged in one batch, and a
# third one, which breaks a test of another change, leaves it again. mulix
# and every test are real; a small stand-in for gh answers for GitHub.
#
# Usage: scripts/smoke-queue.sh [path-to-mulix-binary]   (needs Python 3)
set -euo pipefail
[ -n "${SMOKE_TRACE:-}" ] && set -x

repo=$(cd "$(dirname "$0")/.." && pwd)
work=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$work"' EXIT
mkdir "$work/cli"
if [ -n "${1:-}" ]; then cp "$1" "$work/cli/mulix"; else (cd "$repo" && go build -o "$work/cli/mulix" ./cmd/mulix); fi

step() { printf '\n== %s\n' "$*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }
expect_fail() { if "$@" >/dev/null 2>&1; then fail "expected failure: $*"; fi; }
has() { grep -Fq -- "$2" <<<"$1" || fail "lacks '$2':"$'\n'"$1"; }

export PATH="$work/cli:$PATH" SMOKE_FORGE="$work/forge"
export MULIX_LOCK_DIR="$work/locks" MULIX_REGRESSION_DIR="$work/regression"   # nothing in the user's cache
export GIT_CONFIG_GLOBAL="$work/gitconfig" GIT_CONFIG_NOSYSTEM=1
unset MULIX_SESSION_ID CODEX_SESSION_ID
git config --global user.email smoke@example.com
git config --global user.name smoke
git config --global core.autocrlf false
git config --global "url.$work/forge/origin.git.insteadOf" https://forge.example.test/team/todo.git

# The forge calls a PR merged once its head is in main, whoever pushed that.
mkdir "$work/forge"
cat > "$work/cli/gh" <<'EOF'
#!/usr/bin/env python3
import json, os, re, subprocess, sys

forge = os.environ["SMOKE_FORGE"]
project = {"id": 42, "node_id": "R_todo", "full_name": "team/todo", "default_branch": "main"}


def git(*args):
    return subprocess.run(["git", "-C", forge + "/origin.git", *args], capture_output=True, text=True)


endpoint = sys.argv[2]
pull = re.fullmatch(r"repos/team/todo/pulls/(\d+)", endpoint)
if endpoint == "graphql":
    query = json.load(sys.stdin)
    print(json.dumps({"data": {"node": {"label": {"id": "LA_1", "name": query["variables"]["name"]}}}}))
elif endpoint == "repos/team/todo":
    print(json.dumps(project))
elif pull:
    head = git("rev-parse", "--verify", "refs/heads/" + open(forge + "/pull-" + pull[1]).read().strip()).stdout.strip()
    merged = git("merge-base", "--is-ancestor", head, "main").returncode == 0
    result = [c for c in git("rev-list", "--first-parent", "main").stdout.split() if git("merge-base", "--is-ancestor", head, c).returncode == 0]
    print(json.dumps({"id": 700 + int(pull[1]), "number": int(pull[1]), "state": "closed" if merged else "open", "merged": merged,
                      "merged_at": "2026-01-01T00:00:00Z" if merged else None, "merge_commit_sha": result[-1] if result else None,
                      "head": {"sha": head}, "base": {"ref": "main", "repo": project}}))
else:
    sys.exit("the stand-in for gh does not know " + endpoint)
EOF
chmod +x "$work/cli/gh"

step 'the example project with a merge queue'
mkdir -p "$work/todo/tools"
for part in go.mod cmd src tests; do cp -R "$repo/examples/todo-cli/$part" "$work/todo/$part"; done
cd "$work/todo"
git init -q -b main
# One runner for every suite: "vet", "list" and "test". A test is named
# DIRECTORY#TestName, and only the tests of MULIX_TESTS_FILE run.
cat > tools/tests.py <<'EOF'
import collections, json, os, subprocess, sys


def go(*args):
    return subprocess.run(["go", *args], capture_output=True, text=True)


def names():
    module = go("list", "-m").stdout.strip()
    for package in go("list", "./...").stdout.split():
        found = go("test", "-list", "^Test", package)
        if found.returncode:
            sys.exit(found.stdout + found.stderr)
        for line in found.stdout.splitlines():
            if line.startswith("Test"):
                yield package.removeprefix(module + "/") + "#" + line


if sys.argv[1] == "vet":
    vet = go("vet", "./...")
    print(json.dumps({"name": "vet", "status": "fail" if vet.returncode else "pass"}))
    sys.exit(vet.returncode)
if sys.argv[1] == "list":
    print("\n".join(names()))
    sys.exit()
chosen = open(os.environ["MULIX_TESTS_FILE"]).read().split() if os.environ.get("MULIX_TESTS_FILE") else list(names())
packages, code = collections.defaultdict(list), 0
for name in chosen:
    packages[name.split("#")[0]].append(name.split("#")[1])
with open(os.path.join(os.environ["SMOKE_FORGE"], "runs"), "a") as log:
    print(os.environ.get("MULIX_SHARD", "0"), *chosen, file=log)
for package, tests in packages.items():
    run = go("test", "-json", "-count=1", "-run", "^(" + "|".join(tests) + ")$", "./" + package)
    code = code or run.returncode
    for line in run.stdout.splitlines():
        event = json.loads(line)
        if event.get("Test") in tests and event["Action"] in ("pass", "fail", "skip"):
            print(json.dumps({"name": package + "#" + event["Test"], "status": event["Action"], "seconds": event.get("Elapsed", 0)}))
sys.exit(code)
EOF
mulix _setup --host claude --tracker github --hostname forge.example.test --project team/todo >/dev/null
cat > .mulix/quality.yaml <<'EOF'
schema: mulix.quality.v1
base: origin/main
queue: true
sensitive: ['src/services/**']
suites:
  - {id: vet, command: [python3, tools/tests.py, vet], cwd: ., format: json, timeout_seconds: 300, every_change: true}
  - {id: go, command: [python3, tools/tests.py, test], list: [python3, tools/tests.py, list], shards: 2, cwd: ., format: json, timeout_seconds: 300}
EOF
printf '\n## Standing merge approval\n\nOrdinary changes merge once the tests and the review passed.\n' >> .mulix/memory/constitution.md
git add -A && git commit -qm 'the todo CLI'
git clone -q --bare . "$work/forge/origin.git"
git remote add origin https://forge.example.test/team/todo.git
git fetch -q origin

commit() { git add -A -- . ':(exclude).mulix/active' && git commit -qm "$1"; }
requests=0
# change NAME WANT: a change in a worktree of its own, from its spec to a PR
# that the queue may take. Its files are in $work/NAME already.
change() {
  local name=$1 test=$2 id report
  git -C "$work/todo" worktree add -q --detach "$work/$name-tree" origin/main
  cd "$work/$name-tree"
  mulix new "Todo $name" --global >/dev/null
  IFS= read -r id < .mulix/active
  report=".mulix/.runtime/$id/report.md"
  cat > ".mulix/.runtime/$id/spec.md" <<EOF
# Spec: $name

## Problem Statement

The todo CLI lacks $name.

## Solution

Add $name.

## User Stories

1. As a user, I want $name, so that my list is easier to read.

## Acceptance criteria

- **AC-001** (US 1) The test of $name passes.

## Implementation Decisions

- It is a function of the models package.

## Testing Decisions

- **Models seam**: the exported function.

## Out of Scope

- Other packages.

## Further Notes

### Assumptions

- **Tasks**: single, the smoke's choice.
EOF
  mulix approve >/dev/null
  mulix state transition single-task >/dev/null
  cp -R "$work/$name/." .
  commit "$name"
  mulix task done 1 >/dev/null
  mulix state transition build-complete >/dev/null
  cat > "$report" <<EOF
# Delivery review

## Acceptance mapping

- AC-001: \`go\` \`$test\`

## Review

- AC-001: the assertion was reviewed against US 1.

\`\`\`mulix-review
reviewer: smoke fixture review (synthetic, not human approval)
result: approved
axes:
  standards: approved
  spec: approved
blocking: []
\`\`\`
EOF
  mulix review >/dev/null
  mulix verify > "$work/$name.verify"
  mulix state transition verify-pass >/dev/null
  commit "$name: the record"
  mulix integration prepare >/dev/null
  git push -q origin "HEAD:refs/heads/$(git branch --show-current)"
  requests=$((requests + 1))
  git branch --show-current > "$work/forge/pull-$requests"
  mulix integration link "$requests" >/dev/null
}
# model NAME FUNCTION RESULT: the files of a change that adds one function.
model() {
  mkdir -p "$work/$1/src/models"
  printf 'package models\n\n// %s is what the smoke adds.\nfunc %s() string { return "%s" }\n' "$2" "$2" "$3" > "$work/$1/src/models/$1.go"
  printf 'package models\n\nimport "testing"\n\nfunc Test%s(t *testing.T) {\n\tif got := %s(); got != "%s" {\n\t\tt.Fatal(got)\n\t}\n}\n' "$2" "$2" "$3" > "$work/$1/src/models/$1_test.go"
}

step 'two changes, each verified by its own tests'
model header Header TODO
model footer Footer done
change header src/models#TestHeader
has "$(cat "$work/header.verify")" 'Scope: named: 1 test(s)'
expect_fail mulix state transition archived   # nothing has merged
mulix queue add --approved 'merge it' >/dev/null
change footer src/models#TestFooter
mulix queue add >/dev/null                    # the constitution's standing approval
expect_fail grep -q TestList "$work/forge/runs"   # nobody ran the other tests yet

step 'one batch, tested once'
cd "$work/todo"
before=$(git -C "$work/forge/origin.git" rev-parse main)
has "$(mulix status)" 'it waits in the merge queue, position 2 of 2'
rm "$work/forge/runs"
mulix queue run
tip=$(git -C "$work/forge/origin.git" rev-parse main)
[ "$(git -C "$work/forge/origin.git" rev-list --first-parent --count "$before..main")" = 2 ] || fail 'the batch is not two merges'
[ "$(tr ' ' '\n' < "$work/forge/runs" | grep -c '#Test')" = "$(tr ' ' '\n' < "$work/forge/runs" | grep '#Test' | sort -u | wc -l | tr -d ' ')" ] || fail 'a test ran twice'
for test in src/models#TestHeader src/models#TestFooter tests/unit#TestList_OrdersHighMediumLow; do
  grep -Fq "$test" "$work/forge/runs" || fail "$test did not run on the batch"
done
for name in header footer; do
  (cd "$work/$name-tree" && has "$(mulix state show --change "$(basename .mulix/.runtime/*-todo-$name)")" 'archived:      true')
done

step 'a change that breaks another test leaves the queue'
mkdir -p "$work/breaks/src/models"
model breaks Breaks broken
sed 's/return "TODO"/return "LIST"/' "$work/header/src/models/header.go" > "$work/breaks/src/models/header.go"
change breaks src/models#TestBreaks
mulix queue add --approved 'merge it' >/dev/null
cd "$work/todo"
if out=$(mulix queue run 2>&1); then echo "$out"; else echo "$out (exit $?)"; fi
[ "$(git -C "$work/forge/origin.git" rev-parse main)" = "$tip" ] || fail 'a failed batch reached the target branch'
has "$out" '`go` `src/models#TestHeader`: failed'
cd "$work/breaks-tree"
has "$(mulix status)" 'left the merge queue'
mulix state transition archive-feedback --reason 'the batch failed in TestHeader' >/dev/null
has "$(mulix state show)" 'phase:         build'

printf '\nsmoke-queue: all steps passed\n'
