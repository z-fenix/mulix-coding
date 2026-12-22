#!/usr/bin/env bash
# End-to-end smoke test: install mulix into a throwaway git repo and walk
# one change through every phase, exercising the hook, the guards, and the
# commands as the skills would call them. It runs twice: a change with
# several tasks, and one whose spec is its single task and that goes from
# specify straight to build, unless MULIX_SMOKE_FLOW selects one.
#
# Usage: scripts/smoke-e2e.sh [path-to-mulix-binary]
set -euo pipefail
[ -n "${SMOKE_TRACE:-}" ] && set -x
if [ -z "${MULIX_SMOKE_FLOW:-}" ]; then
  MULIX_SMOKE_FLOW=several bash "$0" "$@"
  MULIX_SMOKE_FLOW=single bash "$0" "$@"
  exit
fi
flow=$MULIX_SMOKE_FLOW
case "$flow" in several|single) ;; *) echo "MULIX_SMOKE_FLOW must be several or single" >&2; exit 2 ;; esac

repo=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
bin=${1:-}
if [ -z "$bin" ]; then
  bin="$work/mulix"
  (cd "$repo" && go build -o "$bin" ./cmd/mulix)
fi
bin="$(cd "$(dirname "$bin")" && pwd)/$(basename "$bin")"
mkdir "$work/cli"
case "$(uname -s)" in MINGW*|MSYS*|CYGWIN*) cli_name=mulix.exe ;; *) cli_name=mulix ;; esac
cp "$bin" "$work/cli/$cli_name"
export PATH="$work/cli:$PATH"
unset MULIX_SESSION_ID CODEX_SESSION_ID
export MULIX_LOCK_DIR="$work/locks"   # never queue behind this machine's real runs
mulix() { "$bin" "$@"; }

mkdir "$work/project"
cd "$work/project"
git init -q && git config user.email smoke@example.com && git config user.name smoke
git commit -q --allow-empty -m init

step() { printf '\n== %s\n' "$*"; }
expect_fail() { if "$@" >/dev/null 2>&1; then echo "FAIL: expected failure: $*" >&2; exit 1; fi; }

# hook_decision <tool> <path>: run the PreToolUse hook, print allow|deny.
hook_decision() {
  # The hook exits 2 on deny, by contract — capture, don't propagate.
  local out
  out=$(printf '{"hook_event_name":"PreToolUse","tool_name":"%s","tool_input":{"file_path":"%s"}}' "$1" "$2" \
    | mulix hook 2>/dev/null) || true
  printf '%s\n' "$out" | sed -n 's/.*"permissionDecision":"\([a-z]*\)".*/\1/p'
}
expect_hook() {
  local got
  got=$(hook_decision Write "$2")
  [ "$got" = "$1" ] || { echo "FAIL: hook on $2 in phase $(phase): got $got, want $1" >&2; exit 1; }
}
# codex_patch_decision <path>: run the hook as Codex runs it for an
# apply_patch adding <path>; print deny, or allow when the hook stays silent.
# Codex reads the decision from JSON, so the hook must exit 0 either way.
codex_patch_decision() {
  local out status=0
  out=$(printf '%s' '{"session_id":"codex-smoke","turn_id":"t1","hook_event_name":"PreToolUse","tool_name":"apply_patch","tool_use_id":"c1","tool_input":{"command":"*** Begin Patch\n*** Add File: '"$1"'\n+x\n*** End Patch\n"}}' \
    | mulix hook 2>/dev/null) || status=$?
  if [ "$status" != 0 ]; then echo "exit-$status"
  elif [ -z "$out" ]; then echo allow
  elif printf '%s\n' "$out" | grep -q '"permissionDecision":"deny"'; then echo deny
  else echo "unexpected-output"   # e.g. an allow JSON, which Codex records as a failed hook
  fi
}
expect_codex_patch() {
  local got
  got=$(codex_patch_decision "$2")
  [ "$got" = "$1" ] || { echo "FAIL: Codex apply_patch on $2 in phase $(phase): got $got, want $1" >&2; exit 1; }
}
phase() { mulix state show | sed -n 's/^phase: *//p'; }

step 'refuse registration without tracker setup'
# A project installed before tracker configuration has no tracker.json; no
# skill knows where its Issues go, so new refuses (ADR 0008).
untracked="$work/untracked"
mkdir -p "$untracked/.mulix"
if refused=$(cd "$untracked" && mulix new "Add greeting" 2>&1); then
  echo "FAIL: mulix new registered a change without tracker configuration" >&2; exit 1
fi
grep -q 'setup-mulix' <<<"$refused"
test ! -e "$untracked/docs"
test ! -e "$untracked/.mulix/.runtime" || test -z "$(find "$untracked/.mulix/.runtime" -name state.yaml)"

step init
mulix _setup --host claude --tracker markdown >/dev/null
test -f .claude/skills/tdd/SKILL.md
test ! -e .claude/skills/brainstorming
test -f .claude/skills/mulix-using/SKILL.md
test -f .mulix/templates/issue-task-template.md
for retired in executing-plans subagent-driven-development finishing-a-development-branch; do
  test ! -e ".claude/skills/$retired"
done
test -f .mulix/.runtime/.gitignore
grep -q '"GLOSSARY.md"' .mulix/domain.json
grep -q '"docs/adr"' .mulix/domain.json

step 'explore before registration'
spike_scratch=$(mulix context show --field scratch-dir)
if command -v cygpath >/dev/null 2>&1; then spike_scratch=$(cygpath -m "$spike_scratch"); fi
expect_hook allow "$spike_scratch/spike/demo.go"
spike="$work/spike"
mkdir "$spike"
printf 'module fixture\n\ngo 1.27.0\n' > "$spike/go.mod"
printf 'package fixture\nfunc Value() int { return 2 }\n' > "$spike/value.go"
cat > "$work/value_test.go" <<'EOF'
package fixture
import "testing"
func TestValue(t *testing.T) {
    if Value() != 2 { t.Fatalf("Value = %d; want 2", Value()) }
}
EOF
cp "$work/value_test.go" "$spike/value_test.go"
(cd "$spike" && go test -count=1 ./...)
test ! -e .mulix/active
test -z "$(find .mulix/.runtime -mindepth 1 -maxdepth 1 -type d -print)"

step 'register for delivery'
mulix new "Add greeting" >/dev/null
[ "$(phase)" = specify ]
IFS= read -r c < .mulix/active
[[ "$c" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}-add-greeting$ ]]
[ "$(git branch --show-current)" = "feat/$c" ]   # new creates the change's branch
change_dir=".mulix/.runtime/$c"
spec="$change_dir/spec.md"
plan="$change_dir/issues"
report="$change_dir/report.md"
test -d "$plan"
test -f "$change_dir/state.yaml"
# A change on an earlier workflow is refused, not misread: before versions
# were recorded that was v1.
cp "$change_dir/state.yaml" "$work/state.yaml"
for earlier in '/^workflow: v3$/d' 's/^workflow: v3$/workflow: v2/'; do
  sed "$earlier" "$work/state.yaml" > "$change_dir/state.yaml"
  expect_fail mulix state show
done
expect_fail mulix update   # an open v2 change needs the installed release
cat "$work/state.yaml" > "$change_dir/state.yaml"
# Capture before matching: grep -q exits early, and under pipefail the
# writer's SIGPIPE would fail the smoke whenever it loses that race.
shown=$(mulix state show); grep -qx "workflow: *v3" <<<"$shown"
handed=$(mulix handoff); grep -qx "workflow: v3" <<<"$handed"
mulix new "Add greeting" >/dev/null
IFS= read -r second < .mulix/active
[ "$second" = "$c-2" ]
[ "$(git branch --show-current)" = "feat/$second" ]
test -d ".mulix/.runtime/$second/issues"
test ! -e "docs/specs/$second"
test ! -e "docs/changes/$second"
mulix state select "$c" >/dev/null
git switch -q "feat/$c"

step specify
expect_hook deny "src/main.go"
expect_hook deny "$change_dir/state.yaml"
expect_hook deny "docs/specs/$c/spec.md"
expect_hook allow "$spec"
expect_hook allow "GLOSSARY.md"           # registered domain docs
expect_hook allow "docs/adr/0001-greeting.md"
expect_hook deny "docs/notes.md"
expect_codex_patch deny "src/main.go"
expect_codex_patch allow "$spec"
scratch=$(mulix context show --field scratch-dir)
if command -v cygpath >/dev/null 2>&1; then scratch=$(cygpath -m "$scratch"); fi
cat > "$spec" <<EOF
# Spec: a greeting CLI and a value of two

## Problem Statement

Callers have no value to rely on and users get no greeting.

## Solution

Value returns two and the CLI prints hello.

## User Stories

1. As a caller, I want Value to return two, so that I can build on it.
2. As a user, I want the CLI to greet me, so that I know it runs.

## Acceptance criteria

- **AC-001** (US 1) Value returns exactly two.
- **AC-002** (US 2) The CLI exits zero and stdout equals hello, with no newline.

## Implementation Decisions

- The fixture module owns Value; the CLI calls nothing else.

## Testing Decisions

- **Value seam**: the exported function, called with no input.
- **CLI seam**: the built binary, run as a subprocess.

## Out of Scope

- Localized greetings.

## Further Notes

### Assumptions

- **Tasks**: $flow, chosen by the smoke flow.
EOF
for retired in clarify-complete design-skipped light-ready; do
  expect_fail mulix state transition "$retired"
done
for retired in spec_approved commit_authorized; do
  expect_fail mulix state set "$retired" true
done
expect_fail mulix approve                             # no quality policy yet
expect_fail mulix state transition single-task        # nor a confirmation

write_policy() {
cat > .mulix/quality.yaml <<'EOF'
schema: mulix.quality.v1
suites:
  - id: unit
    command: [go, test, -json, -count=1, -run, '^TestValue$', .]
    cwd: .
    format: go-json
    timeout_seconds: 120
  - id: integration
    command: [go, test, -json, -count=1, -run, '^TestGreetingCLI$', .]
    cwd: .
    format: go-json
    timeout_seconds: 120
EOF
}

# Executors use runtime-dir; companion tools use scratch-dir. Their actual
# process/env behavior is exercised by TestSessionScripts_*.
runtime=$(mulix context show --field runtime-dir)
case "$runtime" in *"$c") ;; *) printf 'FAIL: runtime context is %s\n' "$runtime" >&2; exit 1 ;; esac

if [ "$flow" = several ]; then
mulix state transition spec-complete >/dev/null
[ "$(phase)" = tasks ]

step tasks
expect_hook allow "$spec"                 # it is confirmed with its tasks
expect_hook deny "GLOSSARY.md"            # domain docs close after specify
state_before_spike=$(git hash-object --no-filters "$change_dir/state.yaml")
expect_hook deny "$scratch/spike/demo.go"
expect_hook deny "$scratch/verification/tests.log"
[ "$(git hash-object --no-filters "$change_dir/state.yaml")" = "$state_before_spike" ]
[ "$(< .mulix/active)" = "$c" ]
expect_hook allow "$plan/01-greeter.md"
expect_hook deny "$plan/nested/01-greeter.md"
expect_hook deny "docs/changes/$c/tasks.md"
cat > "$plan/01-greeter.md" <<'EOF'
# greeting: Value returns two

## What to build

Value returns two, proved by `fixture#TestValue` in value_test.go.

````markdown
## Task 9: an example heading inside a fence is not a task
```
- [ ] **Step 1: An example, not an executed step**
````

## Acceptance criteria

- [ ] AC-001 Value returns exactly two.

## Blocked by

None (can start immediately)
EOF
cat > "$plan/02-cli.md" <<'EOF'
# greeting: the CLI prints hello

## What to build

The CLI prints hello, proved by `fixture#TestGreetingCLI` in cli_test.go.

## Acceptance criteria

- [ ] AC-002 The CLI exits zero and stdout equals hello, with no newline.

## Blocked by

- greeting: Value returns two
EOF
write_policy
expect_fail mulix state transition tasks-complete     # not confirmed yet
mulix approve >/dev/null
cp "$spec" "$work/confirmed-spec"
printf '\n- One more promise.\n' >> "$spec"
expect_fail mulix state transition tasks-complete --force --reason 'the confirmed text changed'
cp "$work/confirmed-spec" "$spec"
mulix state transition tasks-complete >/dev/null
card="$plan/01-greeter.md"
else
write_policy
mulix approve >/dev/null
mulix state transition single-task >/dev/null
[ -z "$(find "$plan" -mindepth 1 -print)" ]   # the spec is the task: no card
card=$spec
fi
[ "$(phase)" = build ]
shown=$(mulix state show)
if grep -Eq '^(design|light|autonomous|execution)[a-z_]*:' <<<"$shown"; then
  printf 'FAIL: state show names a retired class or executor:\n%s\n' "$shown" >&2; exit 1
fi

step build
expect_hook allow "src/main.go"
expect_hook deny "$card"
expect_hook deny "$change_dir/sdd/issues/progress.md"
expect_hook deny "$scratch/sdd/issues/task-1-report.md"
expect_hook allow ".mulix/.runtime/$c/tests/features/task-1/api.feature"
expect_hook deny ".mulix/.runtime/$c/tests/features/task-1/run.json"
expect_hook allow "$scratch/verification/tests.log"
expect_hook deny ".mulix/.runtime/$c/verification/tests.log"
expect_hook deny ".mulix/.runtime/$c/migrations/manifest.json"
expect_hook deny ".mulix/.runtime/$c/state.yaml"
# Each task is built test-first with the project's own commands, committed, and
# recorded with the commit that finished it; no progress file exists.
base_branch=$(git branch --show-current)
git switch -qc smoke-delivery
commit_work() {
  git -c core.autocrlf=false add -A -- . ':(exclude).mulix/.runtime/**' ':(exclude).mulix/active'
  git -c core.autocrlf=false commit -qm "$1"
}
expect_fail mulix state transition build-complete   # no task is finished
expect_fail mulix test run --task 1 --stage red     # retired with its receipts
cp "$card" "$work/card-before.md"
printf 'module fixture\n\ngo 1.27.0\n' > go.mod
printf 'package fixture\nfunc Value() int { return 0 }\n' > value.go
cp "$work/value_test.go" value_test.go
expect_fail go test -count=1 -run '^TestValue$' .
cp "$spike/value.go" value.go
go test -count=1 -run '^TestValue$' . >/dev/null
open_task=$(mulix guard build-complete 2>&1 || true)
grep -Fq 'mulix task done 1' <<<"$open_task"   # passing tests alone finish nothing
commit_work 'value returns two'
expect_fail mulix task done 3                       # not a task of this change
if [ "$flow" = several ]; then
mulix task done 1 >/dev/null
cmp "$work/card-before.md" "$card"
handoff=$(mulix handoff)
grep -Fq "commit $(git rev-parse HEAD)" <<<"$handoff"
grep -Fq "ready: Task 2" <<<"$handoff"
grep -Fq "($plan/02-cli.md)" <<<"$handoff"
expect_fail mulix state transition build-complete   # Task 2 is not finished
else
handoff=$(mulix handoff)
grep -Fq "ready: Task 1" <<<"$handoff"
grep -Fq "($spec)" <<<"$handoff"
expect_fail mulix task done 2                       # the spec is the only task
fi
mkdir -p cmd/greet
printf 'package main\nimport "fmt"\nfunc main(){fmt.Print("")}\n' > cmd/greet/main.go
cat > cli_test.go <<'EOF'
package fixture
import (
    "os/exec"
    "testing"
)
func TestGreetingCLI(t *testing.T) {
    out, err := exec.Command("go", "run", "./cmd/greet").CombinedOutput()
    if err != nil || string(out) != "hello" { t.Fatalf("CLI: %v %q; want hello", err, out) }
}
EOF
expect_fail go test -count=1 -run '^TestGreetingCLI$' .
printf 'package main\nimport "fmt"\nfunc main(){fmt.Print("hello")}\n' > cmd/greet/main.go
go test -count=1 -run '^TestGreetingCLI$' . >/dev/null
commit_work 'the CLI prints hello'
if [ "$flow" = several ]; then mulix task done 2 >/dev/null; else mulix task done 1 >/dev/null; fi
mulix state transition build-complete >/dev/null

step verify
expect_hook allow "$report"
expect_hook deny "docs/changes/$c/report.md"
expect_hook allow "$scratch/verification/full-suite.log"
expect_hook deny "$change_dir/verification/full-suite.log"
expect_hook deny "$change_dir/sdd/issues/progress.md"
expect_hook deny "src/main.go"
cat > "$report" <<'EOF'
# Delivery review

## Acceptance mapping

- AC-001: `unit` `fixture#TestValue`
- AC-002: `integration` `fixture#TestGreetingCLI`

## Review

- AC-001: exact Value assertion reviewed against US 1.
- AC-002: subprocess exit/stdout assertion reviewed against US 2.

```mulix-review
reviewer: smoke fixture review (synthetic, not human approval)
result: approved
axes:
  standards: approved
  spec: approved
blocking: []
```
EOF
expect_fail mulix state set verify_result pass   # retired: verification is the only verdict
expect_fail mulix state transition verify-pass   # no verification yet
mulix verify >/dev/null
grep -Fq -- "- Input \"$spec\": SHA-256 " "$report"
if [ "$flow" = several ]; then
grep -Fq -- "- Input \"$plan/01-greeter.md\": SHA-256 " "$report"
grep -Fq -- "- Input \"$plan/02-cli.md\": SHA-256 " "$report"
fi
record_review() { mulix review >/dev/null; }
expect_fail mulix state transition verify-pass  # the report's verdict is not bound yet
record_review
mulix state transition verify-pass >/dev/null

step 'archive (local phase gates)'
expect_hook deny "$report"
expect_fail mulix state transition archived
mulix state set archive_confirmation confirmed >/dev/null
printf '\n// stale input probe\n' >> value.go
expect_fail mulix state transition archived
mulix verify >/dev/null
expect_fail mulix state transition archived  # verification is not a merge or a new review
record_review
commit_work 'commit smoke candidate'
mulix verify >/dev/null
mulix integration target local "$base_branch" >/dev/null
expect_fail mulix integration prepare  # the change's record is not committed
git -c core.autocrlf=false add -A -- "$change_dir"
git -c core.autocrlf=false commit -qm 'commit the change record'
git ls-files --error-unmatch "$spec" "$report" >/dev/null
if git ls-files --error-unmatch "$change_dir/state.yaml" >/dev/null 2>&1; then
  echo "FAIL: state.yaml was committed with the record" >&2; exit 1
fi
mulix integration prepare >/dev/null  # a record-only commit keeps the final run
git worktree add -q "$work/others" "$base_branch"
printf 'not this change\n' > "$work/others/others.txt"
git -C "$work/others" add -- others.txt
git -C "$work/others" -c core.autocrlf=false commit -qm "others' work"
git worktree remove "$work/others"
git -c core.autocrlf=false merge -q --no-edit "$base_branch"
mulix integration prepare >/dev/null  # so does a clean merge of the target branch
mulix state set archive_confirmation confirmed >/dev/null
expect_fail mulix guard archived
git -c core.autocrlf=false switch -q "$base_branch"
git -c core.autocrlf=false merge --ff-only smoke-delivery >/dev/null
mulix verify >/dev/null  # switching branches can rewrite tested worktree files
if ! mulix guard archived >/dev/null; then record_review; fi
mulix guard archived >/dev/null
mulix state transition archived >/dev/null
test ! -f .mulix/active

step "retained runtime inventory"
test ! -e "docs/specs/$c"
test ! -e "docs/changes/$c"
test ! -e "$change_dir/tasks.md"
test ! -e "$plan/tasks.md"
test -d "$change_dir/tests"
[ -z "$(find "$change_dir/tests" -mindepth 1 -print)" ] # non-Karate fixture creates only the empty source directory
while IFS= read -r dir; do
  case "$(basename "$dir")" in tests|issues) ;; *) printf 'FAIL: extra runtime directory %s\n' "$dir" >&2; exit 1 ;; esac
done < <(find "$change_dir" -mindepth 1 -maxdepth 1 -type d)

step "legacy git hygiene"
# Historical session keys must remain ignored even though no new launcher
# writes this retained path. Init/update deliberately do not delete history.
mkdir -p ".mulix/.runtime/$c/brainstorm/s1" && echo key > ".mulix/.runtime/$c/brainstorm/s1/.last-token"
git check-ignore -q ".mulix/.runtime/$c/brainstorm/s1/.last-token"
git check-ignore -q ".mulix/.runtime/$c/state.yaml" # stays local; archive commits the rest

printf '\nsmoke-e2e (%s): all phases passed\n' "$flow"
