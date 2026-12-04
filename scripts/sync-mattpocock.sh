#!/usr/bin/env bash
# Vendor the pinned Matt Pocock leaf skills into assets/mattpocock/.
#
# The skills are wrapped by mulix phase skills, not rewritten: every file is
# copied verbatim except for one rename. code-review installs as
# two-axis-review because hosts ship their own /code-review; its frontmatter
# name and the in-bundle reference to it follow the rename. References to
# upstream skills that are not bundled are reported, not rewritten — the
# phase skills own those hand-offs.
#
# Each patch must apply exactly once; upstream drift fails the sync instead
# of shipping a half-renamed copy, and leaves the live bundle untouched.
#
# Usage: scripts/sync-mattpocock.sh <pinned-mattpocock-skills-checkout>
set -euo pipefail

if [ $# -ne 1 ]; then
  echo "usage: $0 <mattpocock-skills-dir>" >&2
  exit 2
fi

src=$1
[ -d "$src/skills" ] || { echo "no skills/ directory under $src" >&2; exit 2; }

repo=$(cd "$(dirname "$0")/.." && pwd)
live="$repo/assets/mattpocock"
expected_version=1.3.2
expected_commit=58af1d77d729302e277e034758973e42561a63f8
# The pin is upstream main after v1.3.2, which upstream has not released yet
# and still calls 1.3.2 (#62). The build suffix keeps VERSION from claiming
# the v1.3.2 release; leave it empty when the pin is a release tag.
build_suffix=+58af1d77d729
# upstream path -> installed name
skills=(
  "skills/engineering/codebase-design:codebase-design"
  "skills/engineering/code-review:two-axis-review"
  "skills/engineering/diagnosing-bugs:diagnosing-bugs"
  "skills/engineering/domain-modeling:domain-modeling"
  "skills/engineering/pr:pr"
  "skills/engineering/prototype:prototype"
  "skills/engineering/research:research"
  "skills/engineering/retro:retro"
  "skills/engineering/tdd:tdd"
  "skills/productivity/grilling:grilling"
  "skills/productivity/writing-for-agents:writing-for-agents"
)

[ -e "$src/.git" ] && [ "$(git -C "$src" rev-parse HEAD)" = "$expected_commit" ] || { printf 'expected a checkout of upstream commit %s\n' "$expected_commit" >&2; exit 2; }
version=$(git -C "$src" show "$expected_commit:.claude-plugin/plugin.json" | sed -n 's/^[[:space:]]*"version":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)
[ "$version" = "$expected_version" ] || { printf 'expected upstream %s, got %s\n' "$expected_version" "${version:-unknown}" >&2; exit 2; }
git -C "$src" diff --quiet HEAD -- skills LICENSE .claude-plugin/plugin.json || { printf 'upstream inputs have local edits\n' >&2; exit 2; }

[ ! -L "$live" ] || { printf 'refusing linked vendor destination\n' >&2; exit 2; }
mkdir -p "$repo/assets"
staging=$(mktemp -d "$repo/assets/.mattpocock-sync.XXXXXX")
tree="$staging/tree"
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

# Read the pinned tree, not the working directory: ignored or local files in
# the checkout must never become embedded assets.
paths=(LICENSE)
for entry in "${skills[@]}"; do
  paths+=("${entry%%:*}")
done
mkdir "$tree" "$dest" "$dest/skills"
git -C "$src" archive "$expected_commit" -- "${paths[@]}" | tar -x -C "$tree"
for entry in "${skills[@]}"; do
  mv -- "$tree/${entry%%:*}" "$dest/skills/${entry##*:}"
done
mv -- "$tree/LICENSE" "$dest/LICENSE"
printf '%s\n' "$version$build_suffix" > "$dest/VERSION"

# Installed byte-for-byte: a CRLF shebang line breaks scripts under bash.
find "$dest" -type f -exec perl -pi -e 's/\r\n/\n/g' {} +

# patch FILE PERL_SUBSTITUTION: apply a substitution that must match
# exactly once.
patch() {
  local file=$1 expr=$2
  local count
  count=$(PATCH_EXPR="$expr" perl -0777 -ne 'my $n = eval "\$_ =~ $ENV{PATCH_EXPR}"; die $@ if $@; print $n + 0' "$file")
  if [ "$count" != "1" ]; then
    echo "sync-mattpocock: patch matched $count times (want 1) in $file: $expr" >&2
    exit 1
  fi
  PATCH_EXPR="$expr" perl -0777 -pi -e 'eval "\$_ =~ $ENV{PATCH_EXPR}"; die $@ if $@' "$file"
}

mp="$dest/skills"
patch "$mp/two-axis-review/SKILL.md" 's{^name: code-review$}{name: two-axis-review}mg'
patch "$mp/tdd/SKILL.md" 's{\(see the `code-review` skill\)}{(see the `two-axis-review` skill)}g'

# Nothing bundled may still name the renamed skill.
leftover=$(find "$mp" -type f -exec perl -ne 'print "$ARGV:$.: $_" if /(?:`\/?|(?<![\w\/])\/|^name: )code-review(?![\w-])/; close ARGV if eof' {} +)
if [ -n "$leftover" ]; then
  printf '%s\n' "$leftover" >&2
  echo "sync-mattpocock: references to code-review survived the rename (see above)" >&2
  exit 1
fi

# Report references to upstream skills that are not bundled; the wrapping
# phase skills decide those hand-offs.
bundled=$(for entry in "${skills[@]}"; do basename "${entry%%:*}"; done | paste -sd'|' -)
others=$(git -C "$src" ls-tree -r --name-only "$expected_commit" skills |
  sed -n 's#^skills/[^/]*/\([^/]*\)/SKILL\.md$#\1#p' | perl -ne "print unless /^($bundled)\$/" | LC_ALL=C sort -u | paste -sd'|' -)
(cd "$mp" && find . -type f -print0 | LC_ALL=C sort -z | OTHERS="$others" xargs -0 perl -ne '
  while (/(?:`\/?|(?<![\w\/])\/)($ENV{OTHERS})(?![\w-])/g) {
    my ($name, $f) = ($1, $ARGV);
    $f =~ s{^\./}{};
    print "sync-mattpocock: note: $f:$. references unbundled skill $name\n";
  }
  close ARGV if eof')

files=$(find "$dest" -type f | wc -l | tr -d ' ')
if [ -e "$live" ]; then
  mv -- "$live" "$previous"
fi
[ ! -e "$live" ] && [ ! -L "$live" ] || { printf 'vendor destination appeared during sync\n' >&2; exit 1; }
mv -- "$dest" "$live"
published=1
printf 'vendored mattpocock-skills %s into %s (%s files)\n' "$version$build_suffix" "$live" "$files"
