#!/usr/bin/env bash
# Multi-session smoke in a disposable project. Optional argument: mulix binary.
set -euo pipefail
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
mulix() { "$bin" "$@"; }
mkdir "$work/project"
cd "$work/project"
git init -q
mulix _setup --host claude --tracker markdown >/dev/null
mulix context mode session >/dev/null
mulix new "Global context" --global >/dev/null
mulix new "Session A" --session-id session-A >/dev/null
mulix new "Session B" --session-id session-B >/dev/null
change() { mulix state show --session-id "$1" | sed -n 's/^change: *//p'; }
a=$(change session-A)
b=$(change session-B)
cat > ".mulix/.runtime/$b/spec.md" <<'EOF'
# Spec: session B has something to build

## Problem Statement

Sessions need changes in different phases.

## Solution

Bring one change to build.

## User Stories

1. As a maintainer, I want one change in build, so that sessions differ.

## Acceptance criteria

- **AC-001** (US 1) The change is in build.

## Implementation Decisions

- None.

## Testing Decisions

- **Hook seam**: the PreToolUse hook.

## Out of Scope

- Delivery.

## Further Notes

- None.
EOF
cat > .mulix/quality.yaml <<'EOF'
schema: mulix.quality.v1
suites:
  - id: unit
    command: [go, test, -json, -count=1, .]
    cwd: .
    format: go-json
    timeout_seconds: 120
EOF
mulix approve --session-id session-B >/dev/null
mulix state transition single-task --session-id session-B >/dev/null
# --force below only constructs phase fixtures; guard behavior is tested in e2e.
expect_hook() {
  local id=$1 path=$2 expected=$3 out code
  if out=$(printf '{"session_id":"%s","tool_name":"Write","tool_input":{"file_path":"%s"}}' "$id" "$path" | mulix hook 2>"$work/hook-error"); then code=0; else code=$?; fi
  [ "$code" = "$expected" ] || { printf 'FAIL: %s on %s returned %s, wanted %s: %s\n' "$id" "$path" "$code" "$expected" "$out" >&2; exit 1; }
  case "$expected:$out" in 0:*'"permissionDecision":"allow"'*|2:*'"permissionDecision":"deny"'*) ;; *) printf 'FAIL: malformed hook response: %s\n' "$out" >&2; exit 1 ;; esac
}
expect_hook session-A src/code.go 2
expect_hook session-B src/code.go 0
expect_hook session-C src/code.go 2
mulix state select "$b" --global --session-id session-A >/dev/null
expect_hook session-A src/code.go 2
expect_hook session-C src/code.go 0
expect_hook session-A ".mulix/.runtime/$a/spec.md" 0
expect_hook session-B ".mulix/.runtime/$a/spec.md" 2
expect_hook session-B .mulix/context.json 2
expect_hook session-B .mulix/sessions/other.json 2
scratch_a=$(mulix context show --field scratch-dir --session-id session-A)
scratch_b=$(mulix context show --field scratch-dir --session-id session-B)
[ "$scratch_a" != "$scratch_b" ]
if command -v cygpath >/dev/null 2>&1; then
  scratch_a=$(cygpath -m "$scratch_a")
  scratch_b=$(cygpath -m "$scratch_b")
fi
expect_hook session-B "$scratch_b/verification/tests.log" 0
expect_hook session-B "$scratch_a/verification/tests.log" 2
expect_hook session-A "$scratch_b/verification/tests.log" 2
if command -v sha256sum >/dev/null 2>&1; then
  digest=$(printf session-A | sha256sum)
else
  digest=$(printf session-A | shasum -a 256)
fi
digest=${digest%% *}
printf '{' > ".mulix/sessions/$digest.json"
expect_hook session-A src/code.go 2
if mulix context show --session-id session-A >/dev/null 2>&1; then printf 'FAIL: corrupt binding fell back\n' >&2; exit 1; fi
mulix context unbind --session-id session-A >/dev/null
expect_hook session-A src/code.go 0
for event in build-complete verify-pass; do mulix state transition "$event" --force --reason 'session phase fixture; not delivery qualification' --session-id session-B >/dev/null; done
if mulix state transition archived --force --reason 'fixture still has no integration' --session-id session-B >/dev/null 2>"$work/force-error"; then
  printf 'FAIL: forced archive fabricated integration proof\n' >&2; exit 1
fi
grep -q -- '--force cannot archive' "$work/force-error"
grep -Fxq "$b" .mulix/active
# A historical archive fixture tests old binding behavior, not new delivery qualification.
state_b=".mulix/.runtime/$b/state.yaml"
sed 's/^archived: false$/archived: true/' "$state_b" > "$work/historical-state.yaml"
grep -Fxq 'archived: true' "$work/historical-state.yaml"
mv "$work/historical-state.yaml" "$state_b"
rm .mulix/active
expect_hook session-B src/code.go 2
expect_hook session-C src/code.go 0
expect_hook session-C .mulix/context.json 2
mulix context show --json --session-id session-C > "$work/empty-context.json"
grep -q '"runtime_dir":""' "$work/empty-context.json"
if runtime=$(mulix context show --field runtime-dir --session-id session-C 2>"$work/no-runtime-error"); then
  printf 'FAIL: missing-current query returned runtime %s\n' "$runtime" >&2; exit 1
fi
[ -z "$runtime" ]
scratch=$(mulix context show --field scratch-dir --session-id session-C)
[ -n "$scratch" ]
test ! -e "$scratch"
expect_hook session-C ".mulix/.runtime/$b/report.md" 2
if mulix context show --field scratch-dir --session-id session-B > "$work/archived-scratch" 2>&1; then
  printf 'FAIL: archived binding produced scratch fallback\n' >&2; exit 1
fi
mulix context mode legacy >/dev/null
expect_hook session-B src/code.go 0
printf '\nPASS: session binding, dynamic fallback, invalid binding, unbind, archive, controls, legacy\n'
