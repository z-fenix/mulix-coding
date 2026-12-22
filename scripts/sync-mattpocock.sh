#!/usr/bin/env bash
# Generate the embedded skills from the pinned Matt Pocock commit (ADR 0018):
#
#   - assets/mattpocock/: the leaf skills the phases call, copied verbatim;
#     only tdd's pointer to the review stage changes.
#   - assets/skills/mulix-{specify,tasks,build,verify}/SKILL.md: the phase
#     skills, upstream's outer skills with the blocks of
#     scripts/mattpocock/<skill>.patch applied. Edit the patch, never the
#     generated file. Their references/ are mulix's own.
#
# Every patch must match exactly once (scripts/mattpocock/apply.pl). Upstream
# drift fails the sync and leaves everything in the repository as it was.
# scripts/mattpocock/generated.sha256 lists what the sync wrote, so that a test
# finds an edit of a generated file without the upstream checkout.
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
patches="$repo/scripts/mattpocock"
expected_version=1.3.2
expected_commit=6634aff3416b6cd9cc6ac825ab68349096ff35eb
# The pin is upstream main after v1.3.2, which upstream has not released yet
# and still calls 1.3.2. The build suffix keeps VERSION from claiming
# the v1.3.2 release; leave it empty when the pin is a release tag.
build_suffix=+6634aff3416b
# The leaf skills, by upstream path; each installs under its own name.
skills=(
  skills/engineering/codebase-design
  skills/engineering/diagnosing-bugs
  skills/engineering/domain-modeling
  skills/engineering/pr
  skills/engineering/prototype
  skills/engineering/research
  skills/engineering/retro
  skills/engineering/tdd
  skills/productivity/grilling
  skills/productivity/writing-for-agents
)
# phase skill:the upstream skills whose bodies it joins, in order
phases=(
  "mulix-specify:skills/engineering/grill-with-docs skills/engineering/to-spec"
  "mulix-tasks:skills/engineering/to-tickets"
  "mulix-build:skills/engineering/implement-spec skills/engineering/implement"
  "mulix-verify:skills/engineering/code-review"
)

[ -e "$src/.git" ] && [ "$(git -C "$src" rev-parse HEAD)" = "$expected_commit" ] || { printf 'expected a checkout of upstream commit %s\n' "$expected_commit" >&2; exit 2; }
version=$(git -C "$src" show "$expected_commit:.claude-plugin/plugin.json" | sed -n 's/^[[:space:]]*"version":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)
[ "$version" = "$expected_version" ] || { printf 'expected upstream %s, got %s\n' "$expected_version" "${version:-unknown}" >&2; exit 2; }
git -C "$src" diff --quiet HEAD -- skills LICENSE .claude-plugin/plugin.json || { printf 'upstream inputs have local edits\n' >&2; exit 2; }

# A patch that names no skill would be left out in silence.
for patch in "$patches"/*.patch; do
  name=$(basename "$patch" .patch)
  case " ${skills[*]##*/} ${phases[*]%%:*} " in
    *" $name "*) ;;
    *) printf 'sync-mattpocock: %s.patch names no skill this sync writes\n' "$name" >&2; exit 2 ;;
  esac
done

# What the sync replaces, relative to the repository.
digests=scripts/mattpocock/generated.sha256
targets=("$digests" assets/mattpocock)
for phase in "${phases[@]}"; do
  targets+=("assets/skills/${phase%%:*}/SKILL.md")
done
for target in "${targets[@]}"; do
  [ ! -L "$repo/$target" ] || { printf 'refusing linked destination %s\n' "$target" >&2; exit 2; }
done
mkdir -p "$repo/assets"
staging=$(mktemp -d "$repo/assets/.mattpocock-sync.XXXXXX")
tree="$staging/tree"
generated="$staging/generated"
previous="$staging/previous"
published=0
placed=()
# Put every replaced target back unless all of them were published.
cleanup() {
  local rc=$? target
  trap - EXIT
  if [ "$published" = 0 ]; then
    for target in ${placed[@]+"${placed[@]}"}; do
      rm -rf -- "${repo:?}/$target"
    done
    for target in "${targets[@]}"; do
      [ -e "$previous/$target" ] || continue
      if ! { rm -rf -- "${repo:?}/$target" && mv -- "$previous/$target" "$repo/$target"; }; then
        printf 'previous content retained under %s; restore it before retrying\n' "$previous" >&2
        exit 1
      fi
    done
  fi
  rm -rf -- "$staging"
  exit "$rc"
}
trap cleanup EXIT

# Read the pinned tree, not the working directory: ignored or local files in
# the checkout must never become embedded assets.
paths=(LICENSE "${skills[@]}")
for phase in "${phases[@]}"; do
  for source in ${phase#*:}; do
    paths+=("$source/SKILL.md")
  done
done
mkdir -p "$tree" "$previous" "$generated/assets/mattpocock/skills"
git -C "$src" archive "$expected_commit" -- "${paths[@]}" | tar -x -C "$tree"
# Installed byte-for-byte: a CRLF shebang line breaks scripts under bash.
find "$tree" -type f -exec perl -pi -e 's/\r\n/\n/g' {} +

vendor="$generated/assets/mattpocock"
mv -- "$tree/LICENSE" "$vendor/LICENSE"
printf '%s\n' "$version$build_suffix" > "$vendor/VERSION"
for skill in "${skills[@]}"; do
  name=${skill##*/}
  mv -- "$tree/$skill" "$vendor/skills/$name"
  if [ -e "$patches/$name.patch" ]; then
    perl "$patches/apply.pl" "$vendor/skills/$name/SKILL.md" "$patches/$name.patch"
  fi
done

# A phase skill opens with its first source, frontmatter included, and goes on
# with the bodies of the others.
for phase in "${phases[@]}"; do
  out="$generated/assets/skills/${phase%%:*}/SKILL.md"
  mkdir -p "$(dirname "$out")"
  for source in ${phase#*:}; do
    if [ -e "$out" ]; then
      printf '\n' >> "$out"
      perl -0777 -pe 's/\A---\n.*?\n---\n\n*//s' "$tree/$source/SKILL.md" >> "$out"
    else
      cat "$tree/$source/SKILL.md" > "$out"
    fi
  done
  perl "$patches/apply.pl" "$out" "$patches/${phase%%:*}.patch"
done

# No phase skill may send the agent to an upstream skill that is not installed.
# In a leaf skill such a mention is upstream's own: it is reported.
installed=$(printf '%s\n' "${skills[@]##*/}" | paste -sd'|' -)
others=$(git -C "$src" ls-tree -r --name-only "$expected_commit" skills |
  sed -n 's#^skills/[^/]*/\([^/]*\)/SKILL\.md$#\1#p' | perl -ne "print unless /^($installed)\$/" | LC_ALL=C sort -u | paste -sd'|' -)
mentions() {
  (cd "$generated/assets" && find "$1" -type f -print0 | LC_ALL=C sort -z | OTHERS="$others" xargs -0 perl -ne '
    while (/(?:[`"]\/?|(?<![\w\/])\/)($ENV{OTHERS})(?![\w-])/g) {
      print "$ARGV:$. references uninstalled skill $1\n";
    }
    close ARGV if eof')
}
mentions mattpocock | sed 's/^/sync-mattpocock: note: /'
stray=$(mentions skills)
if [ -n "$stray" ]; then
  printf 'sync-mattpocock: %s\n' "$stray" >&2
  exit 1
fi

files=$(find "$generated" -type f | wc -l | tr -d ' ')
mkdir -p "$generated/$(dirname "$digests")"
(cd "$generated" && find assets -type f -print0 | LC_ALL=C sort -z |
  xargs -0 perl -MDigest::SHA -e 'print Digest::SHA->new(256)->addfile($_, "b")->hexdigest, "  $_\n" for @ARGV') > "$staging/digests"
mv -- "$staging/digests" "$generated/$digests"
for target in "${targets[@]}"; do
  mkdir -p "$previous/$(dirname "$target")" "$repo/$(dirname "$target")"
  if [ -e "$repo/$target" ]; then
    mv -- "$repo/$target" "$previous/$target"
  fi
  placed+=("$target")
  mv -- "$generated/$target" "$repo/$target"
done
published=1
printf 'generated from mattpocock-skills %s: %s files\n' "$version$build_suffix" "$files"
