#!/usr/bin/env bash
# Vendor the superpowers skills into assets/superpowers/, rewritten for
# mulix:
#
#   - the skills that served only the retired workflow v1 (ADR 0007) are
#     dropped: brainstorming, requesting-code-review, systematic-debugging,
#     test-driven-development and writing-plans. Matt Pocock's leaf skills
#     replace them.
#   - the executors and the branch finisher are dropped too (ADR 0010):
#     mulix-build runs its own thin task loop, and mulix-archive opens the
#     PR with Matt Pocock's pr skill.
#   - "superpowers:<skill>" references become "<skill>": mulix installs the
#     skills as plain project skills (.claude/skills/<skill>/), not as a
#     namespaced plugin.
#   - retained artifacts move under .mulix/.runtime/<change>/; transient
#     output uses the session's system scratch.
#
# Everything else is copied verbatim. Each patch must apply exactly once;
# upstream drift fails the sync instead of silently shipping a half-
# rewritten copy.
#
# Usage: scripts/sync-superpowers.sh <pinned-superpowers-checkout>
set -euo pipefail

if [ $# -ne 1 ]; then
  echo "usage: $0 <superpowers-dir>" >&2
  exit 2
fi

src=$1
[ -d "$src/skills" ] || { echo "no skills/ directory under $src" >&2; exit 2; }

repo=$(cd "$(dirname "$0")/.." && pwd)
live="$repo/assets/superpowers"
expected_version=7.0.2
expected_commit=22f0b463e7a5e579904dd6211a520321035526f7
v1_only_skills="brainstorming requesting-code-review systematic-debugging test-driven-development writing-plans"
retired_skills="executing-plans subagent-driven-development finishing-a-development-branch"
[ -e "$src/.git" ] && [ "$(git -C "$src" rev-parse HEAD)" = "$expected_commit" ] || { printf 'expected a checkout of upstream commit %s\n' "$expected_commit" >&2; exit 2; }
version=$(git -C "$src" show "$expected_commit:.claude-plugin/plugin.json" | sed -n 's/^[[:space:]]*"version":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)
[ "$version" = "$expected_version" ] || { printf 'expected upstream %s, got %s\n' "$expected_version" "${version:-unknown}" >&2; exit 2; }
git -C "$src" diff --quiet HEAD -- skills LICENSE .claude-plugin/plugin.json || { printf 'upstream inputs have local edits\n' >&2; exit 2; }

# Generate everything off the live tree. Exact-match failures are expected
# during upstream upgrades and must not leave an incomplete embedded bundle.
[ ! -L "$live" ] || { printf 'refusing linked vendor destination\n' >&2; exit 2; }
mkdir -p "$repo/assets"
staging=$(mktemp -d "$repo/assets/.superpowers-sync.XXXXXX")
dest="$staging/generated"
previous="$staging/previous"
published=0
cleanup() {
  local rc=$?
  trap - EXIT
  if [ "$published" = 0 ] && [ -e "$previous" ]; then
    if [ -e "$live" ] || ! mv -- "$previous" "$live"; then
      printf 'previous bundle retained at %s; restore it before retrying\n' "$previous" >&2
      exit 1
    fi
  fi
  rm -rf -- "$staging"
  exit "$rc"
}
trap cleanup EXIT
mkdir "$dest"
# Read the pinned tree, not the working directory: ignored files (for
# example a local note or editor output) must never become embedded assets.
git -C "$src" archive "$expected_commit" -- skills LICENSE | tar -x -C "$dest"
for skill in $v1_only_skills $retired_skills; do
  [ -d "$dest/skills/$skill" ] || { printf 'upstream no longer ships %s\n' "$skill" >&2; exit 1; }
  rm -rf -- "${dest:?}/skills/$skill"
done
printf '%s\n' "$version" > "$dest/VERSION"

# Normalize line endings: the embedded copies are installed byte-for-byte,
# and a CRLF shebang line breaks the scripts under bash.
find "$dest" -type f -exec perl -pi -e 's/\r\n/\n/g' {} +

# --- generic rewrites (all text files) ---
find "$dest/skills" -type f \( -name '*.md' -o -name '*.sh' -o -name '*.js' -o -name '*.cjs' -o -name '*.html' -o -name '*.ts' -o -name '*.dot' -o -name '*.py' -o -perm -u+x \) -print0 |
  xargs -0 perl -pi -e '
    s{superpowers:([a-z][a-z-]*)}{$1}g;
    s{docs/superpowers/specs/}{.mulix/.runtime/<change>/specs/}g;
    s{docs/superpowers/plans/}{docs/changes/<change>/}g;
    s{~/\.superpowers/}{<scratch-dir>/}g;
    s{\.superpowers/}{.mulix/.runtime/<change>/}g;
  '

# patch FILE PERL_SUBSTITUTION: apply a substitution that must match
# exactly once.
patch() {
  local file=$1 expr=$2
  local count
  count=$(PATCH_EXPR="$expr" perl -0777 -ne 'my $n = eval "\$_ =~ $ENV{PATCH_EXPR}"; die $@ if $@; print $n + 0' "$file")
  if [ "$count" != "1" ]; then
    echo "sync-superpowers: patch matched $count times (want 1) in $file: $expr" >&2
    exit 1
  fi
  PATCH_EXPR="$expr" perl -0777 -pi -e 'eval "\$_ =~ $ENV{PATCH_EXPR}"; die $@ if $@' "$file"
}

# patch_n FILE COUNT PERL_SUBSTITUTION: a global substitution that must
# match exactly COUNT times.
patch_n() {
  local file=$1 want=$2 expr=$3
  local count
  count=$(PATCH_EXPR="$expr" perl -0777 -ne 'my $n = eval "\$_ =~ $ENV{PATCH_EXPR}"; die $@ if $@; print $n + 0' "$file")
  if [ "$count" != "$want" ]; then
    echo "sync-superpowers: patch matched $count times (want $want) in $file: $expr" >&2
    exit 1
  fi
  PATCH_EXPR="$expr" perl -0777 -pi -e 'eval "\$_ =~ $ENV{PATCH_EXPR}"; die $@ if $@' "$file"
}

sp="$dest/skills"

patch "$sp/diagnosing-superpowers/SKILL.md" 's{Enumerate subagent transcripts\. Create\n   `<scratch-dir>/diagnosing-superpowers/<session-id>/`, tell your}{Enumerate subagent transcripts. First query\n   `mulix context show --field scratch-dir` from the project with the current\n   session identity; stop on an error, including an invalid binding. The query\n   works without a current change. Use its absolute path as `<scratch-dir>`,\n   create `diagnosing-superpowers/<session-id>/` there with owner-only\n   permissions (`umask 077`), tell your}g'

# writing-skills uses Matt Pocock's tdd and diagnosing-bugs in place of the
# dropped test-driven-development and systematic-debugging.
patch_n "$sp/writing-skills/SKILL.md" 2 's{test-driven-development}{tdd}g'
patch "$sp/writing-skills/references/testing-skills-with-subagents.md" 's{You MUST understand test-driven-development}{You MUST understand tdd}g'
patch_n "$sp/writing-skills/references/discovery.md" 3 's{test-driven-development}{tdd}g'
patch "$sp/writing-skills/references/discovery.md" 's{systematic-debugging}{diagnosing-bugs}g'
# using-superpowers names brainstorming and systematic-debugging as its
# usual process skills; mulix-using routes new work, diagnosing-bugs debugs.
patch "$sp/using-superpowers/SKILL.md" 's{if you haven.t already brainstormed, invoke the brainstorming skill first\.}{route the request through `mulix-using` first.}g'
patch "$sp/using-superpowers/SKILL.md" 's{Brainstorming and systematic-debugging are Superpowers. most common process skills,}{`mulix-using` and `diagnosing-bugs` are the most common process skills here,}g'
patch "$sp/using-superpowers/SKILL.md" 's{"Let.s build X" → brainstorming first,}{"Let\x27s build X" → `mulix-using` first,}g'
patch "$sp/using-superpowers/SKILL.md" 's{"Fix this bug" → systematic-debugging first,}{"Fix this bug" → `diagnosing-bugs` first,}g'

# Kept references that point at the dropped executors: Claude Code needs no
# orchestration note once mulix-build owns the task loop.
patch "$sp/using-superpowers/references/claude-code-tools.md" 's{\(`Agent` for a subagent dispatch, todos, `Skill`\)\. These notes cover the\n.*\z}{(`Agent` for a subagent dispatch, todos, `Skill`), so they need no\ntranslation here.\n}s'
patch "$sp/using-superpowers/references/codex-tools.md" 's{`dispatching-parallel-agents` and `subagent-driven-development` use\.}{`dispatching-parallel-agents` and the `mulix-build` executor use.}g'
patch "$sp/using-superpowers/references/codex-tools.md" 's{See `using-git-worktrees` Step 0 and `finishing-a-development-branch`\nStep 1 for how each skill uses these signals\.}{See `using-git-worktrees` Step 0 for how it uses these signals.}g'
patch "$sp/using-superpowers/references/gemini-tools.md" 's{either reference a prompt-template file \(e\.g\., `subagent-driven-development`\x27s `\./implementer-prompt\.md`\) or supply}{either reference a prompt-template file or supply}g'
patch_n "$sp/writing-skills/render-graphs.js" 2 's{\./render-graphs\.js \.\./subagent-driven-development}{./render-graphs.js ../dispatching-parallel-agents}g'

# Nothing may still point at the upstream locations.
if grep -rnE '\.superpowers/|docs/superpowers/|superpowers:[a-z]' "$sp"; then
  echo "sync-superpowers: upstream paths/references survived the rewrite (see above)" >&2
  exit 1
fi
# Nor link into, or require, a dropped skill.
if grep -rnE "\.\./(\.\./)?(${v1_only_skills// /|})/|(REQUIRED[A-Z -]*:\*\*|[Uu]se|load|invoke|understand) \`?(${v1_only_skills// /|})([^a-z-]|$)" "$sp"; then
  echo "sync-superpowers: a kept skill still depends on a dropped v1-only skill (see above)" >&2
  exit 1
fi
# A retired executor is not named at all: mulix-build and mulix-archive
# replace it.
if grep -rnwE "${retired_skills// /|}" "$sp"; then
  echo "sync-superpowers: a kept skill still names a retired executor (see above)" >&2
  exit 1
fi

files=$(find "$sp" -type f | wc -l | tr -d ' ')
if [ -e "$live" ]; then
  mv -- "$live" "$previous"
fi
[ ! -e "$live" ] && [ ! -L "$live" ] || { printf 'vendor destination appeared during sync\n' >&2; exit 1; }
mv -- "$dest" "$live"
published=1
printf 'vendored superpowers %s into %s (%s files)\n' "$version" "$live" "$files"
