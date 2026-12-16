#!/usr/bin/env bash
# SPEC-010 bump-class gate fixtures. Isolated temp repos only.
# Run: bash skills/release/test-bump-class.sh
set -u

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
CHECK="$HERE/check-bump-class.sh"
DETECT="$HERE/detect-surfaces.sh"
# shellcheck source=../../tests/lib/hermetic.sh
. "$HERE/../../tests/lib/hermetic.sh"
hermetic_init
PASS=0
FAIL=0
OUT=""
RC=0

pass() { PASS=$((PASS + 1)); echo "PASS: $*"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL: $*"; }

run_in() {
  local d="$1"; shift
  RC=0
  OUT=$(cd "$d" && bash "$CHECK" "$@" 2>&1) && RC=0 || RC=$?
}

run_detect_in() {
  local d="$1"; shift
  RC=0
  OUT=$(cd "$d" && bash "$DETECT" "$@" 2>&1) && RC=0 || RC=$?
}

expect_rc() {
  if [ "$RC" -eq "$1" ]; then
    pass "$2 → $1"
  else
    fail "$2 exit $RC != $1: $OUT"
  fi
}

expect_contains() {
  if grep -Fq -- "$1" <<<"$OUT"; then
    pass "output contains: $1"
  else
    fail "output missing: $1"
    echo "  out: $OUT" | head -c 400
    echo
  fi
}

expect_empty() {
  if [ -z "$OUT" ]; then
    pass "no output: $1"
  else
    fail "unexpected output: $1"
    echo "  out: $OUT" | head -c 400
    echo
  fi
}

# set_sec REPO MINOR — write SECURITY.md with the supported-versions table
# for minor MINOR (same shape gen-supported-versions.sh --write emits).
set_sec() {
  local d="$1" min="$2"
  cat >"$d/SECURITY.md" <<EOF
# Security Policy

## Supported Versions
| Version | Supported |
|---------|-----------|
| ${min}.x | Yes       |
| < ${min} | No        |
EOF
}

make_repo() {
  local d
  d=$(mktemp -d "${TMPDIR:-/tmp}/bump-class-XXXXXX")
  git -C "$d" init -q -b master
  git -C "$d" config user.email "test@example.com"
  git -C "$d" config user.name "Test"
  mkdir -p "$d/.claude-plugin" "$d/skills/status"
  printf '{"name":"t","version":"1.7.36"}\n' >"$d/.claude-plugin/plugin.json"
  printf '%s\n' '### v1.7.36' >"$d/CHANGELOG.md"
  printf '%s\n' '# existing' >"$d/skills/status/SKILL.md"
  set_sec "$d" 1.7
  git -C "$d" add CHANGELOG.md .claude-plugin/plugin.json skills/status/SKILL.md SECURITY.md
  git -C "$d" commit -q -m "fix: v1.7.36 — baseline"
  printf '%s\n' "$d"
}

set_ver() {
  printf '{"name":"t","version":"%s"}\n' "$2" >"$1/.claude-plugin/plugin.json"
}

# make_repo_at VER — like make_repo, but the baseline commit carries VER
# instead of 1.7.36.
make_repo_at() {
  local ver="$1" d
  d=$(make_repo)
  set_ver "$d" "$ver"
  git -C "$d" add .claude-plugin/plugin.json
  git -C "$d" commit -q -m "fix: v$ver — baseline bump"
  printf '%s\n' "$d"
}

add_surface() {
  mkdir -p "$1/skills/audit"
  printf '%s\n' '---' 'name: audit' 'description: x' '---' >"$1/skills/audit/SKILL.md"
}

# add_flagged_surface — an added skills/<name>/SKILL.md carrying
# `user-invocable: false`: internal, not a Surface (SPEC-030 ### CDT-708 AC9).
add_flagged_surface() {
  mkdir -p "$1/skills/flagged-one"
  printf '%s\n' '---' 'name: flagged-one' 'description: x' \
    'user-invocable: false' '---' >"$1/skills/flagged-one/SKILL.md"
}

# make_rename_repo — baseline repo plus a committed skills/foo.md, with
# diff.renames=true set so the --no-renames flag has something to override.
make_rename_repo() {
  local d
  d=$(make_repo)
  mkdir -p "$d/skills"
  printf '%s\n' '# foo' >"$d/skills/foo.md"
  git -C "$d" add skills/foo.md
  git -C "$d" commit -q -m "chore: add skills/foo.md"
  git -C "$d" config diff.renames true
  printf '%s\n' "$d"
}

# usage
RC=0
OUT=$(bash "$CHECK" --nope 2>&1) && RC=0 || RC=$?
expect_rc 64 "unknown flag"
expect_contains "unknown flag"

NOT_GIT=$(mktemp -d "${TMPDIR:-/tmp}/bump-class-nogit-XXXXXX")
RC=0
OUT=$(cd "$NOT_GIT" && bash "$CHECK" 2>&1) && RC=0 || RC=$?
expect_rc 64 "not-a-git-repo"
rm -rf "$NOT_GIT"

# no new Surface + patch
REPO=$(make_repo)
set_ver "$REPO" "1.7.37"
printf '%s\n' '# existing edited' >"$REPO/skills/status/SKILL.md"
run_in "$REPO"
expect_rc 0 "edit-existing + patch"

# security pre-gate: minor bump with NO new Surfaces and a stale table
# fails closed (the miss surfaces before the full suite, not at the fold gate)
REPO=$(make_repo)
set_ver "$REPO" "1.8.0"
run_in "$REPO"
expect_rc 1 "minor bump + stale SECURITY.md table (no new Surfaces)"
expect_contains "does not track minor 1.8"
expect_contains "gen-supported-versions.sh --write"
rm -rf "$REPO"

# security pre-gate: the same bump with a regenerated table passes
REPO=$(make_repo)
set_ver "$REPO" "1.8.0"
set_sec "$REPO" 1.8
run_in "$REPO"
expect_rc 0 "minor bump + regenerated SECURITY.md table"
rm -rf "$REPO"

# security pre-gate: fail closed when SECURITY.md is absent entirely
REPO=$(make_repo)
set_ver "$REPO" "1.8.0"
rm "$REPO/SECURITY.md"
run_in "$REPO"
expect_rc 1 "minor bump + missing SECURITY.md"
rm -rf "$REPO"

# new Surface + patch
REPO=$(make_repo)
set_ver "$REPO" "1.7.37"
add_surface "$REPO"
run_in "$REPO"
expect_rc 1 "new Surface + patch"
expect_contains "skills/audit/SKILL.md"
expect_contains "1.7.36 -> 1.7.37"
expect_contains "MUST NOT commit/tag/push"
rm -rf "$REPO"

# new Surface + minor (table regenerated per Step 3d)
REPO=$(make_repo)
set_ver "$REPO" "1.8.0"
set_sec "$REPO" 1.8
add_surface "$REPO"
run_in "$REPO"
expect_rc 0 "new Surface + minor"
rm -rf "$REPO"

# new Surface + major (table regenerated per Step 3d)
REPO=$(make_repo)
set_ver "$REPO" "2.0.0"
set_sec "$REPO" 2.0
add_surface "$REPO"
run_in "$REPO"
expect_rc 0 "new Surface + major"
rm -rf "$REPO"

# new Surface + unchanged version
REPO=$(make_repo)
add_surface "$REPO"
run_in "$REPO"
expect_rc 1 "new Surface + none"
expect_contains "1.7.36 -> 1.7.36"
rm -rf "$REPO"

# --commit: committed patch + new Surface
REPO=$(make_repo)
set_ver "$REPO" "1.7.37"
add_surface "$REPO"
git -C "$REPO" add skills/audit/SKILL.md .claude-plugin/plugin.json
git -C "$REPO" commit -q -m "feat: v1.7.37 — /audit"
run_in "$REPO" --commit HEAD
expect_rc 1 "--commit new+patch"
rm -rf "$REPO"

# --commit: committed minor + new Surface (SECURITY.md folded in per Step 3d)
REPO=$(make_repo)
set_ver "$REPO" "1.8.0"
set_sec "$REPO" 1.8
add_surface "$REPO"
git -C "$REPO" add skills/audit/SKILL.md .claude-plugin/plugin.json SECURITY.md
git -C "$REPO" commit -q -m "feat: v1.8.0 — /audit"
run_in "$REPO" --commit HEAD
expect_rc 0 "--commit new+minor"
rm -rf "$REPO"

# --commit: committed minor + new Surface but SECURITY.md left stale → the
# pre-gate fails closed even though the Surface predicate would pass.
REPO=$(make_repo)
set_ver "$REPO" "1.8.0"
add_surface "$REPO"
git -C "$REPO" add skills/audit/SKILL.md .claude-plugin/plugin.json
git -C "$REPO" commit -q -m "feat: v1.8.0 — /audit (no SECURITY.md)"
run_in "$REPO" --commit HEAD
expect_rc 1 "--commit minor with stale SECURITY.md table"
expect_contains "SECURITY.md supported-versions table"
rm -rf "$REPO"

# --cached: staged new Surface, version not staged (still 1.7.36 on HEAD)
REPO=$(make_repo)
add_surface "$REPO"
git -C "$REPO" add skills/audit/SKILL.md
run_in "$REPO" --cached
expect_rc 1 "--cached new Surface, version unstaged"
rm -rf "$REPO"

# --cached: staged new Surface + minor version (SECURITY.md staged too)
REPO=$(make_repo)
set_ver "$REPO" "1.8.0"
set_sec "$REPO" 1.8
add_surface "$REPO"
git -C "$REPO" add skills/audit/SKILL.md .claude-plugin/plugin.json SECURITY.md
run_in "$REPO" --cached
expect_rc 0 "--cached new Surface + minor staged"
rm -rf "$REPO"

# --cached: minor staged but SECURITY.md NOT staged — the index still holds
# HEAD's 1.7 table, so the pre-gate fails closed (staged-set miss).
REPO=$(make_repo)
set_ver "$REPO" "1.8.0"
set_sec "$REPO" 1.8
add_surface "$REPO"
git -C "$REPO" add skills/audit/SKILL.md .claude-plugin/plugin.json
run_in "$REPO" --cached
expect_rc 1 "--cached: minor staged, SECURITY.md not staged"
expect_contains "gen-supported-versions.sh --write"
rm -rf "$REPO"

# --cached: index-vs-worktree divergence. plugin.json is staged UNCHANGED
# (still HEAD's baseline -- no bump in the index); only the worktree copy
# is bumped to minor, and that worktree edit is never staged. The commit
# this index would produce carries no real version bump, so this MUST
# violate (class "none"). A checker that fell back to reading the
# worktree file whenever plugin.json had no staged diff of its own would
# instead see the worktree's minor bump and wrongly pass -- a pre-commit
# hook bypass (the dev bumped the version in the editor but forgot
# `git add`). Confirmed against the pre-WP script (fbfe91d): that script
# returns 0 (wrongly "ok") on this exact fixture.
REPO=$(make_repo)
add_surface "$REPO"
git -C "$REPO" add skills/audit/SKILL.md .claude-plugin/plugin.json
set_ver "$REPO" "1.8.0"
run_in "$REPO" --cached
expect_rc 1 "--cached: plugin.json staged unchanged, worktree-only minor bump"
expect_contains "1.7.36 -> 1.7.36 (none)"
rm -rf "$REPO"

# Reverse: plugin.json genuinely staged at minor; the worktree is then
# edited back down to patch, unstaged. --cached must still see the staged
# minor bump -- the worktree-only downgrade MUST NOT flip this to a
# violation.
REPO=$(make_repo)
add_surface "$REPO"
set_ver "$REPO" "1.8.0"
set_sec "$REPO" 1.8
git -C "$REPO" add skills/audit/SKILL.md .claude-plugin/plugin.json SECURITY.md
set_ver "$REPO" "1.7.37"
run_in "$REPO" --cached
expect_rc 0 "--cached: staged minor bump, worktree-only patch downgrade"
rm -rf "$REPO"

# rename onto the Surface shape: skills/foo.md -> skills/foo/SKILL.md, patch
# bump, each mode. The repo has diff.renames=true, so a clean detection would
# call it a rename (no new Surface). --no-renames must see it as added.

# --commit mode
REPO=$(make_rename_repo)
mkdir -p "$REPO/skills/foo"
git -C "$REPO" mv skills/foo.md skills/foo/SKILL.md
set_ver "$REPO" "1.7.37"
git -C "$REPO" add -A
git -C "$REPO" commit -q -m "fix: v1.7.37 — rename foo"
run_in "$REPO" --commit HEAD
expect_rc 1 "rename --commit + patch (diff.renames=true)"
rm -rf "$REPO"

# --cached mode
REPO=$(make_rename_repo)
mkdir -p "$REPO/skills/foo"
git -C "$REPO" mv skills/foo.md skills/foo/SKILL.md
set_ver "$REPO" "1.7.37"
git -C "$REPO" add -A
run_in "$REPO" --cached
expect_rc 1 "rename --cached + patch (diff.renames=true)"
rm -rf "$REPO"

# --against HEAD (default/worktree mode)
REPO=$(make_rename_repo)
mkdir -p "$REPO/skills/foo"
git -C "$REPO" mv skills/foo.md skills/foo/SKILL.md
set_ver "$REPO" "1.7.37"
run_in "$REPO" --against HEAD
expect_rc 1 "rename --against HEAD + patch (diff.renames=true)"
rm -rf "$REPO"

# pre-release classification (SPEC-010 B2)

# release -> pre-release of the next minor core + new Surface → ok
REPO=$(make_repo_at "1.18.17")
set_ver "$REPO" "1.19.0-pre.1"
set_sec "$REPO" 1.19
add_surface "$REPO"
run_in "$REPO"
expect_rc 0 "pre-release: 1.18.17 -> 1.19.0-pre.1 + new Surface"
rm -rf "$REPO"

# pre-release -> pre-release, same core → still the core's minor line → ok
REPO=$(make_repo_at "1.19.0-pre.1")
set_ver "$REPO" "1.19.0-pre.2"
set_sec "$REPO" 1.19
add_surface "$REPO"
run_in "$REPO"
expect_rc 0 "pre-release: 1.19.0-pre.1 -> 1.19.0-pre.2 + new Surface"
rm -rf "$REPO"

# release -> pre-release of the next patch core + new Surface → violation
REPO=$(make_repo_at "1.18.17")
set_ver "$REPO" "1.18.18-pre.1"
add_surface "$REPO"
run_in "$REPO"
expect_rc 1 "pre-release: 1.18.17 -> 1.18.18-pre.1 + new Surface (patch core)"
rm -rf "$REPO"

# release -> pre-release of the SAME core → invalid
REPO=$(make_repo_at "1.19.0")
set_ver "$REPO" "1.19.0-pre.1"
add_surface "$REPO"
run_in "$REPO"
expect_rc 1 "pre-release: 1.19.0 -> 1.19.0-pre.1 (invalid, same core)"
expect_contains "(invalid)"
rm -rf "$REPO"

# ---- pre-release arc scheme (SPEC-010 CDT-633; AC1/AC2/AC11) ----------------

# AC1 — a cross-core move to a pre-release core classifies numerically: major
REPO=$(make_repo_at "1.28.9")
set_ver "$REPO" "2.0.0-pre.1"
set_sec "$REPO" 2.0
add_surface "$REPO"
run_in "$REPO"
expect_rc 0 "arc: 1.28.9 -> 2.0.0-pre.1 + new Surface (cross-core major)"
expect_contains "1.28.9 -> 2.0.0-pre.1 (major)"
rm -rf "$REPO"

# AC2 — pre -> pre on the same core is allowed and carries the core's own line
# class (2.0.0 core -> major): the recorded P2 decision, no new class string.
REPO=$(make_repo_at "2.0.0-pre.1")
set_ver "$REPO" "2.0.0-pre.2"
set_sec "$REPO" 2.0
add_surface "$REPO"
run_in "$REPO"
expect_rc 0 "arc: 2.0.0-pre.1 -> 2.0.0-pre.2 + new Surface (same-core pre -> pre)"
expect_contains "2.0.0-pre.1 -> 2.0.0-pre.2 (major)"
rm -rf "$REPO"

# AC1 — pre -> final on the same core is allowed (the final cut of the arc)
REPO=$(make_repo_at "2.0.0-pre.9")
set_ver "$REPO" "2.0.0"
set_sec "$REPO" 2.0
add_surface "$REPO"
run_in "$REPO"
expect_rc 0 "arc: 2.0.0-pre.9 -> 2.0.0 + new Surface (same-core pre -> final)"
expect_contains "2.0.0-pre.9 -> 2.0.0 (major)"
rm -rf "$REPO"

# AC1 — release -> pre-release on the SAME core stays invalid
REPO=$(make_repo_at "2.0.0")
set_ver "$REPO" "2.0.0-pre.1"
add_surface "$REPO"
run_in "$REPO"
expect_rc 1 "arc: 2.0.0 -> 2.0.0-pre.1 + new Surface (invalid, same core)"
expect_contains "2.0.0 -> 2.0.0-pre.1 (invalid)"
rm -rf "$REPO"

# AC1 — pre -> pre on the SAME core with a LOWER pre-release number is a
# version-down move: invalid.
REPO=$(make_repo_at "2.0.0-pre.2")
set_ver "$REPO" "2.0.0-pre.1"
add_surface "$REPO"
run_in "$REPO"
expect_rc 1 "arc: 2.0.0-pre.2 -> 2.0.0-pre.1 + new Surface (invalid, pre-downgrade)"
expect_contains "2.0.0-pre.2 -> 2.0.0-pre.1 (invalid)"
rm -rf "$REPO"

# AC11 — a pre bump with a new Surface is allowed as a major: the shape of the
# 'new Surface + major' case above with a pre-release version.
REPO=$(make_repo)
set_ver "$REPO" "2.0.0-pre.1"
set_sec "$REPO" 2.0
add_surface "$REPO"
run_in "$REPO"
expect_rc 0 "arc: 1.7.36 -> 2.0.0-pre.1 + new Surface (major, new Surface)"
expect_contains "1.7.36 -> 2.0.0-pre.1 (major)"
rm -rf "$REPO"

# AC2 — the SECURITY.md pre-gate keeps failing closed on the pre series: the
# same major-class pre -> pre bump, table left on the old minor.
REPO=$(make_repo_at "2.0.0-pre.1")
set_ver "$REPO" "2.0.0-pre.2"
run_in "$REPO"
expect_rc 1 "arc: 2.0.0-pre.1 -> 2.0.0-pre.2 with a stale SECURITY.md table"
expect_contains "does not track minor 2.0"
rm -rf "$REPO"

# AC2 — the decision is recorded in the checker: an explanatory comment above
# the same-core branch of bump_class, and no class string outside the set the
# gate has always emitted.
BCC=$(grep -nF 'if [ "$ocore" = "$ncore" ]' "$CHECK" | head -1 | cut -d: -f1)
BC_CMT=""
if [ -n "$BCC" ]; then
  BC_CMT=$(awk -v stop="$BCC" 'NR < stop && /#.*(CDT-633|class string)/ {print NR": "$0; exit}' "$CHECK")
fi
if [ -n "$BC_CMT" ]; then
  pass "AC2 recorded decision: explanatory comment above the same-core branch of bump_class ($BC_CMT)"
else
  fail "AC2 recorded decision: no CDT-633 / class-string comment above the same-core branch (branch at line '${BCC:-<none>}')"
fi
BC_CLASSES=$(awk -F"'" '/printf .%s\\n. [a-z]+$/ {gsub(/^[ \t]+/, "", $NF); print $NF}' "$CHECK" | sort -u | tr '\n' ' ')
if [ "$BC_CLASSES" = "invalid major minor none patch " ]; then
  pass "AC2 no new class string: check-bump-class.sh emits only '$BC_CLASSES'"
else
  fail "AC2 no new class string: emitted classes '$BC_CLASSES' != 'invalid major minor none patch '"
fi

# A sub-doc skills/<name>/y.md is not a Surface (only SKILL.md is)
REPO=$(make_repo)
set_ver "$REPO" "1.7.37"
mkdir -p "$REPO/skills/sub"
printf '%s\n' '# nested' >"$REPO/skills/sub/y.md"
run_in "$REPO"
expect_rc 0 "sub-doc skills/sub/y.md + patch — not a Surface"
rm -rf "$REPO"

# --range: two commits, first violates (new Surface + patch), second
# benign — proves --commit HEAD alone is blind to the earlier violation.
REPO=$(make_repo)
BASE_SHA=$(git -C "$REPO" rev-parse HEAD)
set_ver "$REPO" "1.7.37"
add_surface "$REPO"
git -C "$REPO" add skills/audit/SKILL.md .claude-plugin/plugin.json
git -C "$REPO" commit -q -m "fix: v1.7.37 — /audit (violation)"
FIRST_SHORT=$(git -C "$REPO" rev-parse --short HEAD)
printf '%s\n' '# tweak' >"$REPO/CHANGELOG.md"
git -C "$REPO" add CHANGELOG.md
git -C "$REPO" commit -q -m "chore: v1.7.37 — changelog tweak"

run_in "$REPO" --range "${BASE_SHA}..HEAD"
expect_rc 1 "--range covers the earlier violating commit"
expect_contains "$FIRST_SHORT"

run_in "$REPO" --commit HEAD
expect_rc 0 "--commit HEAD alone is blind to the earlier violation"

# a merge commit in the range is skipped, not treated as a failure itself
git -C "$REPO" checkout -qb side
printf '%s\n' 'x' >"$REPO/x.txt"
git -C "$REPO" add x.txt
git -C "$REPO" commit -q -m "chore: side"
git -C "$REPO" checkout -q master
git -C "$REPO" merge -q --no-ff side -m "merge: side"
run_in "$REPO" --range "${BASE_SHA}..HEAD"
expect_rc 1 "--range with a merge commit present still reports the real violation"

run_in "$REPO" --range "HEAD..HEAD"
expect_rc 0 "--range empty range"
expect_contains "empty range — ok"

run_in "$REPO" --range "foo"
expect_rc 64 "--range without .. is a usage error"

run_in "$REPO" --range "${BASE_SHA}..HEAD" --commit HEAD
expect_rc 64 "--range and --commit are mutually exclusive"

run_in "$REPO" --range "deadbeef..HEAD"
expect_rc 64 "--range with an unresolvable base"

rm -rf "$REPO"

# ---- detect-surfaces.sh (SPEC-041 AC8) helper unit cases ----

# usage errors
RC=0
OUT=$(bash "$DETECT" 2>&1) && RC=0 || RC=$?
expect_rc 64 "detect: no mode flag"
OUT=$(bash "$DETECT" --nope 2>&1) && RC=0 || RC=$?
expect_rc 64 "detect: unknown flag"
OUT=$(bash "$DETECT" --against HEAD --commit HEAD 2>&1) && RC=0 || RC=$?
expect_rc 64 "detect: two mode flags"
OUT=$(bash "$DETECT" --against 2>&1) && RC=0 || RC=$?
expect_rc 64 "detect: --against without a ref"

# added file, still untracked ( /release runs before git add )
REPO=$(make_repo)
add_surface "$REPO"
run_detect_in "$REPO" --against HEAD
expect_rc 0 "detect: --against prints an untracked added Surface"
expect_contains "skills/audit/SKILL.md"
rm -rf "$REPO"

# a sub-doc skills/x/y.md is not a Surface
REPO=$(make_repo)
mkdir -p "$REPO/skills/x"
printf '%s\n' '# nested' >"$REPO/skills/x/y.md"
run_detect_in "$REPO" --against HEAD
expect_rc 0 "detect: sub-doc skills/x/y.md → rc 0"
expect_empty "detect: sub-doc skills/x/y.md prints nothing"
rm -rf "$REPO"

# edit of an existing skill is not an added Surface
REPO=$(make_repo)
printf '%s\n' '# edited' >"$REPO/skills/status/SKILL.md"
run_detect_in "$REPO" --against HEAD
expect_rc 0 "detect: edit of existing skill → rc 0"
expect_empty "detect: edit of existing skill prints nothing"
rm -rf "$REPO"

# rename onto the Surface shape counts as added (no-renames), via --commit
REPO=$(make_rename_repo)
mkdir -p "$REPO/skills/foo"
git -C "$REPO" mv skills/foo.md skills/foo/SKILL.md
git -C "$REPO" add -A
git -C "$REPO" commit -q -m "fix: rename foo"
run_detect_in "$REPO" --commit HEAD
expect_rc 0 "detect: --commit rename-onto-top-level → rc 0"
expect_contains "skills/foo/SKILL.md"
rm -rf "$REPO"

# --cached prints staged additions only
REPO=$(make_repo)
add_surface "$REPO"
git -C "$REPO" add skills/audit/SKILL.md
run_detect_in "$REPO" --cached
expect_rc 0 "detect: --cached prints a staged added Surface"
expect_contains "skills/audit/SKILL.md"
rm -rf "$REPO"

# --cached ignores untracked files
REPO=$(make_repo)
add_surface "$REPO"
run_detect_in "$REPO" --cached
expect_rc 0 "detect: --cached untracked → rc 0"
expect_empty "detect: --cached ignores untracked files"
rm -rf "$REPO"

# ---- CDT-628-C1: the service directory is not plugin-gate territory --------

# a service-only commit with an unchanged version (none class) passes
REPO=$(make_repo)
mkdir -p "$REPO/control-plane"
printf '0.1.0\n' >"$REPO/control-plane/VERSION"
git -C "$REPO" add control-plane/VERSION
run_in "$REPO" --cached
expect_rc 0 "bump-class: service-only commit, no version bump → rc 0"
expect_contains "no new Surfaces"
rm -rf "$REPO"

# a service-only commit under a patch bump also passes
REPO=$(make_repo)
mkdir -p "$REPO/control-plane"
printf '0.1.0\n' >"$REPO/control-plane/VERSION"
set_ver "$REPO" 1.7.37
git -C "$REPO" add control-plane/VERSION .claude-plugin/plugin.json
run_in "$REPO" --cached
expect_rc 0 "bump-class: service-only commit with a patch bump → rc 0"
rm -rf "$REPO"

# detect-surfaces never sees a control-plane file as a new Surface — a new
# .md there on a patch bump does not trip the new-Surface rule
REPO=$(make_repo)
mkdir -p "$REPO/control-plane"
printf '%s\n' '# service note' >"$REPO/control-plane/NOTES.md"
git -C "$REPO" add control-plane/NOTES.md
run_detect_in "$REPO" --cached
expect_rc 0 "detect: control-plane file staged → rc 0"
expect_empty "detect: control-plane file is not a Surface"
set_ver "$REPO" 1.7.37
git -C "$REPO" add .claude-plugin/plugin.json
run_in "$REPO" --cached
expect_rc 0 "bump-class: control-plane .md on a patch bump does not trip the Surface rule"
rm -rf "$REPO"

# the plugin path still fires: a new Surface surface on a patch bump fails
REPO=$(make_repo)
add_surface "$REPO"
set_ver "$REPO" 1.7.37
git -C "$REPO" add skills/audit/SKILL.md .claude-plugin/plugin.json
run_in "$REPO" --cached
expect_rc 1 "bump-class: new Surface + patch still fires (control absent)"
expect_contains "require a minor or major bump"
rm -rf "$REPO"

# unresolvable ref is a usage error
REPO=$(make_repo)
run_detect_in "$REPO" --commit deadbeef
expect_rc 64 "detect: unresolvable --commit ref"
rm -rf "$REPO"

# ---- AC8 bites (attempt-2 M14 strike closure) -------------------------------

# 13. Source-inspection: check-bump-class.sh MUST NOT keep a private copy of
# Surface detection — no is_surface_path definition and no inline
# 'git diff'/'git ls-files' detection; the DETECT binding points at the
# shared helper.
N_IS_SP=$(grep -c 'is_surface_path' "$CHECK" || true)
N_GITDIFF=$(grep -c 'git diff' "$CHECK" || true)
N_GITLS=$(grep -c 'git ls-files' "$CHECK" || true)
if [ "$N_IS_SP" = "0" ] && [ "$N_GITDIFF" = "0" ] && [ "$N_GITLS" = "0" ]; then
  pass "AC8 source-inspection: check-bump-class.sh defines no private is_surface_path and no inline 'git diff'/'git ls-files' Surface detection (counts 0/0/0)"
else
  fail "AC8 source-inspection: private Surface copy found — is_surface_path=$N_IS_SP git-diff=$N_GITDIFF git-ls-files=$N_GITLS in $CHECK"
fi
if grep -q 'detect-surfaces\.sh' <<<"$(grep -n 'DETECT=' "$CHECK")"; then
  pass "AC8 source-inspection: check-bump-class.sh DETECT binding points at skills/release/detect-surfaces.sh ($(grep -n 'DETECT=' "$CHECK" | head -1))"
else
  fail "AC8 source-inspection: DETECT binding does not name detect-surfaces.sh"
fi

# 14. Behavioral: --no-renames and rename-onto-the-Surface-shape-counts-as-added.
# Fixtures carry diff.renames=true so the no-renames behavior has something to
# override; the baseline holds skills/status/SKILL.md, skills/old/SKILL.md,
# skills/sub/tool.md and skills/foo.md.
make_toprename_repo() {
  local d
  d=$(make_repo)
  mkdir -p "$d/skills/old" "$d/skills/sub"
  printf '%s\n' '# old' >"$d/skills/old/SKILL.md"
  printf '%s\n' '# tool' >"$d/skills/sub/tool.md"
  printf '%s\n' '# foo' >"$d/skills/foo.md"
  git -C "$d" add skills
  git -C "$d" commit -q -m "chore: baseline surfaces"
  git -C "$d" config diff.renames true
  printf '%s\n' "$d"
}

# 14a. rename ONTO the Surface shape: skills/sub/tool.md -> skills/tool/SKILL.md
# is counted as added (a new Surface) even with rename detection configured.
REPO=$(make_toprename_repo)
BASE=$(git -C "$REPO" rev-parse HEAD)
mkdir -p "$REPO/skills/tool"
git -C "$REPO" mv skills/sub/tool.md skills/tool/SKILL.md
run_detect_in "$REPO" --against "$BASE"
expect_rc 0 "detect: rename-onto-Surface-shape skills/sub/tool.md -> skills/tool/SKILL.md (against resolved baseline $BASE)"
expect_contains "skills/tool/SKILL.md"
rm -rf "$REPO"

# 14b. --no-renames is IN EFFECT: a rename that stays on the Surface shape
# (skills/old/SKILL.md -> skills/new/SKILL.md) is flagged as added — with
# rename detection this pair would collapse to one R record and hide from
# --diff-filter=A, so flagging it proves --no-renames.
REPO=$(make_toprename_repo)
BASE=$(git -C "$REPO" rev-parse HEAD)
mkdir -p "$REPO/skills/new"
git -C "$REPO" mv skills/old/SKILL.md skills/new/SKILL.md
run_detect_in "$REPO" --against "$BASE"
expect_rc 0 "detect: --no-renames in effect — skills/old/SKILL.md -> skills/new/SKILL.md is an added Surface (not hidden as a rename)"
expect_contains "skills/new/SKILL.md"
rm -rf "$REPO"

# 14c. A plain rename that does NOT reach the Surface shape is not flagged.
REPO=$(make_toprename_repo)
BASE=$(git -C "$REPO" rev-parse HEAD)
git -C "$REPO" mv skills/foo.md skills/bar.md
run_detect_in "$REPO" --against "$BASE"
expect_rc 0 "detect: plain rename skills/foo.md -> skills/bar.md does not reach the Surface shape"
expect_empty "detect: plain rename between skills/ sub-docs prints nothing"
rm -rf "$REPO"

# ---- AC8 round-3 closures (helper-call run output + B1–B6 labels) -----------

# run_check_of <checker-path> <repo> [args...] — run_in with an explicit
# checker, so a copy of skills/release can be driven against the real one.
run_check_of() {
  local ck="$1" d="$2"
  shift 2
  RC=0
  OUT=$(cd "$d" && bash "$ck" "$@" 2>&1) && RC=0 || RC=$?
}

# 15. AC8 helper-call (behavioral): check-bump-class.sh calls the shared
# detect-surfaces.sh. The copy of skills/release carries a stub helper that
# records its argv in a marker log, then execs the real helper; the copy's
# classification MUST match the real checker's on an identical fixture.
HC=$(mktemp -d "${TMPDIR:-/tmp}/bump-class-helpercall-XXXXXX")
cp -R "$HERE" "$HC/release"
cp "$DETECT" "$HC/release/detect-surfaces-real.sh"
chmod +x "$HC/release/detect-surfaces-real.sh"
cat > "$HC/release/detect-surfaces.sh" <<WEOF
#!/usr/bin/env bash
# test stub: record the caller's argv in the marker log, then exec the real
# shared helper so the gate still runs end to end.
printf 'detect-surfaces.sh %s\n' "\$*" >> "$HC/detect-called.log"
exec "$HC/release/detect-surfaces-real.sh" "\$@"
WEOF
REPO=$(make_repo)
set_ver "$REPO" "1.7.37"
add_surface "$REPO"
run_in "$REPO"
HC_CONTROL_RC=$RC
REPO2=$(make_repo)
set_ver "$REPO2" "1.7.37"
add_surface "$REPO2"
run_check_of "$HC/release/check-bump-class.sh" "$REPO2"
HC_STUB_RC=$RC
HC_MARK=$(head -1 "$HC/detect-called.log" 2>/dev/null)
if [ -s "$HC/detect-called.log" ] && grep -q -- '--against' <<<"$HC_MARK" \
  && [ "$HC_STUB_RC" -eq "$HC_CONTROL_RC" ] && [ "$HC_STUB_RC" -eq 1 ] \
  && grep -Fq 'bump-class:' <<<"$OUT"; then
  pass "AC8 helper-call: check-bump-class.sh invoked detect-surfaces.sh (marker recorded: '$HC_MARK'; stub exit $HC_STUB_RC == control exit $HC_CONTROL_RC — classification unchanged)"
else
  fail "AC8 helper-call: marker='$HC_MARK' stub=$HC_STUB_RC control=$HC_CONTROL_RC out: $OUT"
fi
rm -rf "$REPO" "$REPO2" "$HC"

# 16. AC8 B1 — deterministic checker CLI: the exit-code contract (0 / 1 / 64)
# and every mode, read from run output.
B1=1
B1_LOG=""
chk_b1() {  # chk_b1 <expected-rc> <label> <repo> [args...]
  local want="$1" label="$2" d="$3"
  shift 3
  run_check_of "$CHECK" "$d" "$@"
  B1_LOG="$B1_LOG $label=$RC"
  if [ "$RC" -ne "$want" ]; then
    B1=0
    fail "AC8 B1: $label exit $RC != $want (out: $(printf '%s' "$OUT" | head -1))"
  fi
}
REPO=$(make_repo)
B1_BASE=$(git -C "$REPO" rev-parse HEAD)
chk_b1 64 "usage-unknown-flag" "$REPO" --nope
NOT_GIT=$(mktemp -d "${TMPDIR:-/tmp}/bump-class-b1nogit-XXXXXX")
chk_b1 64 "not-a-git-repo" "$NOT_GIT"
rm -rf "$NOT_GIT"
set_ver "$REPO" "1.7.37"
add_surface "$REPO"
chk_b1 1 "default-worktree" "$REPO"
chk_b1 1 "against-HEAD" "$REPO" --against HEAD
chk_b1 0 "cached-nothing-staged" "$REPO" --cached
git -C "$REPO" add skills/audit/SKILL.md .claude-plugin/plugin.json
git -C "$REPO" commit -q -m "fix: v1.7.37 — /audit (patch violation)"
chk_b1 1 "commit-mode" "$REPO" --commit HEAD
chk_b1 1 "range-mode" "$REPO" --range "${B1_BASE}..HEAD"
chk_b1 0 "range-empty" "$REPO" --range "HEAD..HEAD"
rm -rf "$REPO"
if [ "$B1" = "1" ]; then
  pass "AC8 B1: exit-code contract — usage 64, not-a-git-repo 64, and all modes from run output:$B1_LOG"
fi

# 17. AC8 B2 — predicate: a sub-doc path is not a Surface, an untracked
# Surface-shape addition is counted, and a rename onto the shape counts as added.
B2=1
B2_LOG=""
REPO=$(make_repo)
set_ver "$REPO" "1.7.37"
mkdir -p "$REPO/skills/sub"
printf '%s\n' '# nested' >"$REPO/skills/sub/x.md"
run_in "$REPO"
B2_LOG="$B2_LOG nested=$RC"
[ "$RC" -eq 0 ] || { B2=0; fail "AC8 B2: nested skills/sub/x.md tripped the gate (exit $RC)"; }
rm -rf "$REPO"
REPO=$(make_repo)
set_ver "$REPO" "1.7.37"
add_surface "$REPO"
run_in "$REPO"
B2_LOG="$B2_LOG untracked=$RC"
if [ "$RC" -ne 1 ] || ! grep -Fq 'skills/audit/SKILL.md' <<<"$OUT"; then
  B2=0
  fail "AC8 B2: untracked skills/audit/SKILL.md was not counted as added (exit $RC)"
fi
rm -rf "$REPO"
REPO=$(make_toprename_repo)
B2_BASE=$(git -C "$REPO" rev-parse HEAD)
mkdir -p "$REPO/skills/tool"
git -C "$REPO" mv skills/sub/tool.md skills/tool/SKILL.md
set_ver "$REPO" "1.7.37"
run_in "$REPO" --against "$B2_BASE"
B2_LOG="$B2_LOG rename-onto-surface-shape=$RC"
if [ "$RC" -ne 1 ] || ! grep -Fq 'skills/tool/SKILL.md' <<<"$OUT"; then
  B2=0
  fail "AC8 B2: rename skills/sub/tool.md -> skills/tool/SKILL.md was not counted as added (exit $RC)"
fi
rm -rf "$REPO"
if [ "$B2" = "1" ]; then
  pass "AC8 B2: predicate — sub-doc skills/sub/x.md is NOT a Surface (0), untracked skills/audit/SKILL.md counts as added (1), rename onto the Surface shape skills/sub/tool.md -> skills/tool/SKILL.md counts as added (1)$B2_LOG"
fi

# 18. AC8 B3 — fail message: 'bump-class:', every new path, old -> new (class),
# the AGENTS.md citation, and the commit/tag/push ban.
REPO=$(make_repo)
set_ver "$REPO" "1.7.37"
add_surface "$REPO"
run_in "$REPO"
B3=1
[ "$RC" -eq 1 ] || { B3=0; fail "AC8 B3: new Surface + patch exit $RC != 1"; }
for b3_need in 'bump-class:' 'skills/audit/SKILL.md' '1.7.36 -> 1.7.37 (patch)' \
               'AGENTS.md' 'MUST NOT commit/tag/push'; do
  grep -Fq -- "$b3_need" <<<"$OUT" \
    || { B3=0; fail "AC8 B3: fail message missing '$b3_need'"; }
done
if [ "$B3" = "1" ]; then
  pass "AC8 B3: fail message — new Surface + patch exits 1 and prints 'bump-class:' + the new path 'skills/audit/SKILL.md' + '1.7.36 -> 1.7.37 (patch)' + the AGENTS.md citation + 'MUST NOT commit/tag/push'"
fi
rm -rf "$REPO"

# 19. AC8 B6 / CDT-708 AC9 — the predicate keys on the frontmatter flag: a
# flagged skill-only addition is not a Surface (patch stands), an unflagged
# skill-only addition IS one (refused), and an edit to an existing skill
# never trips the gate.
REPO=$(make_repo)
set_ver "$REPO" "1.7.37"
add_flagged_surface "$REPO"
printf '%s\n' '# edited' >"$REPO/skills/status/SKILL.md"
run_in "$REPO"
if [ "$RC" -eq 0 ] && grep -Fq 'no new Surfaces — ok' <<<"$OUT"; then
  pass "AC8 B6: must-not — flagged addition (skills/flagged-one/SKILL.md, user-invocable: false) plus an edit of skills/status/SKILL.md on a patch bump exits 0: not treated as a Surface (out: $OUT)"
else
  fail "AC8 B6: flagged skill addition wrongly treated as a Surface — exit $RC out: $OUT"
fi
rm -rf "$REPO"

# CDT-708 AC9 bite 1: added UNFLAGGED skills/newone/SKILL.md on a patch bump
# is a new Surface and MUST be refused.
REPO=$(make_repo)
set_ver "$REPO" "1.7.37"
mkdir -p "$REPO/skills/newone"
printf '%s\n' '---' 'name: newone' 'description: x' '---' '# new' >"$REPO/skills/newone/SKILL.md"
run_in "$REPO"
if [ "$RC" -eq 1 ] \
  && grep -Fq 'skills/newone/SKILL.md' <<<"$OUT" \
  && grep -Fq '1.7.36 -> 1.7.37 (patch)' <<<"$OUT"; then
  pass "CDT-708 AC9: added unflagged skills/newone/SKILL.md + patch pair is refused (exit 1, path named)"
else
  fail "CDT-708 AC9: unflagged skill addition on a patch bump not refused — exit $RC out: $OUT"
fi
rm -rf "$REPO"

# CDT-708 AC9 bite 2: the same pair with a minor pair passes (with the
# SECURITY.md table regenerated per Step 3d).
REPO=$(make_repo)
set_ver "$REPO" "1.8.0"
set_sec "$REPO" 1.8
mkdir -p "$REPO/skills/newone"
printf '%s\n' '---' 'name: newone' 'description: x' '---' '# new' >"$REPO/skills/newone/SKILL.md"
run_in "$REPO"
expect_rc 0 "CDT-708 AC9: added unflagged skill + minor — ok"
rm -rf "$REPO"

# CDT-708 AC9 bite 3: added FLAGGED skill + patch pair is allowed (a flagged
# skill is internal, not a Surface) — the negative control for bite 1.
REPO=$(make_repo)
set_ver "$REPO" "1.7.37"
add_flagged_surface "$REPO"
run_in "$REPO"
expect_rc 0 "CDT-708 AC9: added flagged skill (user-invocable: false) + patch — ok"
rm -rf "$REPO"

# CDT-708 AC9 bite 4: --commit mode over a fixture commit carrying an added
# unflagged skill + the patch pair — refused (the CI-path mode).
REPO=$(make_repo)
set_ver "$REPO" "1.7.37"
mkdir -p "$REPO/skills/newone"
printf '%s\n' '---' 'name: newone' 'description: x' '---' '# new' >"$REPO/skills/newone/SKILL.md"
git -C "$REPO" add skills/newone/SKILL.md .claude-plugin/plugin.json
git -C "$REPO" commit -q -m "feat: v1.7.37 — /newone"
run_in "$REPO" --commit HEAD
expect_rc 1 "CDT-708 AC9: --commit added unflagged skill + patch — refused"
rm -rf "$REPO"

# CDT-708 AC9 bite 4b: same commit mode, flagged addition + patch — allowed.
REPO=$(make_repo)
set_ver "$REPO" "1.7.37"
add_flagged_surface "$REPO"
git -C "$REPO" add skills/flagged-one/SKILL.md .claude-plugin/plugin.json
git -C "$REPO" commit -q -m "feat: v1.7.37 — internal flagged skill"
run_in "$REPO" --commit HEAD
expect_rc 0 "CDT-708 AC9: --commit added flagged skill + patch — ok"
rm -rf "$REPO"

# CDT-708 AC9 bite 5: --cached mode over a staged added unflagged skill +
# unstaged version (HEAD keeps 1.7.36 → class none) — refused.
REPO=$(make_repo)
mkdir -p "$REPO/skills/newone"
printf '%s\n' '---' 'name: newone' 'description: x' '---' '# new' >"$REPO/skills/newone/SKILL.md"
git -C "$REPO" add skills/newone/SKILL.md
run_in "$REPO" --cached
expect_rc 1 "CDT-708 AC9: --cached staged unflagged skill, version unstaged — refused"
rm -rf "$REPO"

# CDT-708 AC9 bite 5b: the flag is read from the INDEX snapshot in --cached
# mode — staged unflagged file, then flagged in the worktree only. The index
# copy is unflagged, so the Surface stands (the worktree flag MUST NOT leak
# into the pre-commit gate).
REPO=$(make_repo)
mkdir -p "$REPO/skills/newone"
printf '%s\n' '---' 'name: newone' 'description: x' '---' '# new' >"$REPO/skills/newone/SKILL.md"
git -C "$REPO" add skills/newone/SKILL.md
printf '%s\n' '---' 'name: newone' 'description: x' 'user-invocable: false' '---' '# new' >"$REPO/skills/newone/SKILL.md"
run_in "$REPO" --cached
expect_rc 1 "CDT-708 AC9: --cached reads the index frontmatter, not the worktree flag"
rm -rf "$REPO"

# 19b. SPEC-053 AC3 — the CI event-range resolver never degenerates on a
# workflow_dispatch run. A dispatch event carries no before/after SHAs; the
# pre-fix workflow step built "^.." from the empty payload and
# check-bump-class.sh exited 64 (--range requires BASE..TIP), cancelling the
# all-tests job. Range resolution now lives in resolve-event-range.sh so this
# suite can drive every event shape. Push and pull_request shapes are asserted
# unchanged.
RESOLVE="$HERE/resolve-event-range.sh"
R_ERR=$(mktemp "${TMPDIR:-/tmp}/bump-class-rerr-XXXXXX")
R_EVENT="" R_PR_BASE="" R_PR_HEAD="" R_PUSH_BEFORE="" R_PUSH_AFTER="" ERR=""

run_resolve_in() { # run_resolve_in <dir> — reads the R_* event variables above
  local d="$1"
  RC=0
  OUT=$(cd "$d" && EVENT_NAME="$R_EVENT" PR_BASE="$R_PR_BASE" PR_HEAD="$R_PR_HEAD" \
    PUSH_BEFORE="$R_PUSH_BEFORE" PUSH_AFTER="$R_PUSH_AFTER" bash "$RESOLVE" 2>"$R_ERR") && RC=0 || RC=$?
  ERR=$(cat "$R_ERR")
}

REPO=$(make_repo)
R_BASE=$(git -C "$REPO" rev-parse HEAD)
printf '%s\n' '# more' >>"$REPO/skills/status/SKILL.md"
git -C "$REPO" commit -qam "fix: second commit"
R_TIP=$(git -C "$REPO" rev-parse HEAD)

# dispatch, 2+ commits: the tip range, announced as a notice
R_EVENT=workflow_dispatch R_PR_BASE="" R_PR_HEAD="" R_PUSH_BEFORE="" R_PUSH_AFTER=""
run_resolve_in "$REPO"
expect_rc 0 "SPEC-053 AC3: dispatch resolves with no usage error"
if [ "$OUT" = "HEAD^..HEAD" ]; then
  pass "SPEC-053 AC3: dispatch range is the single-commit HEAD^..HEAD (got: $OUT)"
else
  fail "SPEC-053 AC3: dispatch range is the single-commit HEAD^..HEAD" "got: '$OUT'"
fi
case "$ERR" in
  *'::notice::'*) pass "SPEC-053 AC3: dispatch explains the fallback with ::notice::" ;;
  *) fail "SPEC-053 AC3: dispatch explains the fallback with ::notice::" "stderr: $ERR" ;;
esac
# The resolved range must run clean through the checker — never exit 64.
run_in "$REPO" --range "$OUT"
expect_rc 0 "SPEC-053 AC3: check-bump-class.sh accepts the dispatch range (no exit 64)"

# dispatch on a repo whose HEAD has no parent: skip, announce, no range
SINGLE=$(make_repo)
R_EVENT=workflow_dispatch R_PR_BASE="" R_PR_HEAD="" R_PUSH_BEFORE="" R_PUSH_AFTER=""
run_resolve_in "$SINGLE"
expect_rc 0 "SPEC-053 AC3: dispatch on a parentless HEAD resolves with no usage error"
expect_empty "SPEC-053 AC3: dispatch on a parentless HEAD prints no range (the step skips)"
case "$ERR" in
  *'::notice::'*) pass "SPEC-053 AC3: the skip is announced with ::notice::" ;;
  *) fail "SPEC-053 AC3: the skip is announced with ::notice::" "stderr: $ERR" ;;
esac
rm -rf "$SINGLE"

# push and pull_request shapes are unchanged
R_EVENT=push R_PUSH_BEFORE="0000000000000000000000000000000000000000" R_PUSH_AFTER="$R_TIP"
run_resolve_in "$REPO"
if [ "$OUT" = "origin/master..$R_TIP" ]; then
  pass "SPEC-053 AC3: push-create range unchanged (origin/master..<after>)"
else
  fail "SPEC-053 AC3: push-create range unchanged (origin/master..<after>)" "got: '$OUT'"
fi
R_EVENT=push R_PUSH_BEFORE="$R_BASE" R_PUSH_AFTER="$R_TIP"
run_resolve_in "$REPO"
if [ "$OUT" = "$R_BASE..$R_TIP" ]; then
  pass "SPEC-053 AC3: push range unchanged (<before>..<after>)"
else
  fail "SPEC-053 AC3: push range unchanged (<before>..<after>)" "got: '$OUT'"
fi
R_EVENT=push R_PUSH_BEFORE="deadbeefdeadbeefdeadbeefdeadbeefdeadbeef" R_PUSH_AFTER="$R_TIP"
run_resolve_in "$REPO"
if [ "$OUT" = "$R_TIP^..$R_TIP" ]; then
  pass "SPEC-053 AC3: force-push range unchanged (<after>^..<after>)"
else
  fail "SPEC-053 AC3: force-push range unchanged (<after>^..<after>)" "got: '$OUT'"
fi
case "$ERR" in
  *'::warning::'*) pass "SPEC-053 AC3: force-push keeps its ::warning::" ;;
  *) fail "SPEC-053 AC3: force-push keeps its ::warning::" "stderr: $ERR" ;;
esac
R_EVENT=pull_request R_PUSH_BEFORE="" R_PUSH_AFTER="" R_PR_BASE="$R_BASE" R_PR_HEAD="$R_TIP"
run_resolve_in "$REPO"
if [ "$OUT" = "$R_BASE..$R_TIP" ]; then
  pass "SPEC-053 AC3: pull_request range unchanged (base..head)"
else
  fail "SPEC-053 AC3: pull_request range unchanged (base..head)" "got: '$OUT'"
fi
rm -rf "$REPO"

# The checker's usage contract is untouched: an empty range is still refused.
DEG_REPO=$(make_repo)
run_in "$DEG_REPO" --range '^..'
expect_rc 64 "SPEC-053 AC3: the degenerate '^..' range is still a checker usage error"
rm -rf "$DEG_REPO"

RC=0
OUT=$(bash "$RESOLVE" -h 2>&1) && RC=0 || RC=$?
expect_rc 64 "SPEC-053 AC3: resolver -h is a usage exit"
RC=0
OUT=$(bash "$RESOLVE" --nope 2>&1) && RC=0 || RC=$?
expect_rc 64 "SPEC-053 AC3: resolver rejects an unknown argument"
rm -f "$R_ERR"

# Wiring: the workflow step drives the resolver and configures no runner state
# (SPEC-053 AC5 — the fix is in the fixtures and the range, never in git config).
W_STEP=$(grep -n 'bash skills/release/resolve-event-range.sh' "$HERE/../../.github/workflows/smoke.yml" | head -1)
W_CHK=$(grep -n 'bash skills/release/check-bump-class.sh --range "$RANGE"' "$HERE/../../.github/workflows/smoke.yml" | head -1)
W_CFG=$(grep -c 'git config' "$HERE/../../.github/workflows/smoke.yml" || true)
if [ -n "$W_STEP" ] && [ -n "$W_CHK" ] && [ "$W_CFG" = "0" ]; then
  pass "SPEC-053 AC3/AC5 wiring: smoke.yml resolves the range ($W_STEP) then checks it ($W_CHK), with no git config step"
else
  fail "SPEC-053 AC3/AC5 wiring: smoke.yml resolves the range then checks it, with no git config step" \
    "step='$W_STEP' check='$W_CHK' gitconfig='$W_CFG'"
fi

# 20. AC8 B4 (advisory) — wiring: /release Step 4.11 runs the checker and
# hard-stops on non-zero; githooks/pre-commit runs --cached on master/main only.
B4_REL=$(grep -n 'skills/release/check-bump-class.sh' "$HERE/SKILL.md" | head -1)
B4_STOP=$(grep -n 'bash "\$CHECK_BUMP" || exit 1' "$HERE/SKILL.md" | head -1)
B4_HOOK=$(grep -n 'exec bash "\$CHECK" --cached' "$HERE/../../githooks/pre-commit" | head -1)
B4_BRANCH=$(grep -n 'master|main)' "$HERE/../../githooks/pre-commit" | head -1)
if [ -n "$B4_REL" ] && [ -n "$B4_STOP" ] && [ -n "$B4_HOOK" ] && [ -n "$B4_BRANCH" ]; then
  pass "AC8 B4 (advisory): wiring unchanged — /release Step 4.11 resolves check-bump-class.sh (SKILL.md:$B4_REL) and hard-stops (SKILL.md:$B4_STOP); githooks/pre-commit gates on master|main ($B4_BRANCH) then execs --cached ($B4_HOOK)"
else
  fail "AC8 B4 (advisory): wiring lines missing — rel='$B4_REL' stop='$B4_STOP' hook='$B4_HOOK' branch='$B4_BRANCH'"
fi

# 21. AC8 B5 (advisory) — tests exist: this suite is SPEC-041's AC8 Verify
# command, and it is running (counters are live).
B5_VERIFY=$(grep -n 'Verify: bash skills/release/test-bump-class.sh' \
  "$HERE/../../specs/core/SPEC-041-auto-ship-tiering.md" | head -1)
if [ -f "$HERE/test-bump-class.sh" ] && [ -n "$B5_VERIFY" ]; then
  pass "AC8 B5 (advisory): tests exist — skills/release/test-bump-class.sh is the SPEC-041 AC8 Verify command ($B5_VERIFY) and this run is executing it (live counters: $PASS passed, $FAIL failed so far)"
else
  fail "AC8 B5 (advisory): no test file / no AC8 Verify line pointing at this suite"
fi

# 22. AC8 B1-B6 unchanged — the whole suite, re-run as a subprocess. The nested
# run skips this case (BUMP_CLASS_NESTED) so there is no recursion; its summary
# is therefore exactly this run's counter at launch (one case shorter than the
# outer run). Suite runtime is ~1 s per pass, so the re-run is cheap.
if [ -n "${BUMP_CLASS_NESTED:-}" ]; then
  :
else
  NEST_AT=$PASS
  NEST_OUT=$(BUMP_CLASS_NESTED=1 bash "$HERE/test-bump-class.sh" 2>&1)
  NEST_RC=$?
  NEST_SUM=$(printf '%s\n' "$NEST_OUT" | grep -E '^[0-9]+ passed, [0-9]+ failed$' | tail -1)
  NEST_FAILS=$(printf '%s\n' "$NEST_OUT" | grep -c '^FAIL:' || true)
  if [ "$NEST_RC" -eq 0 ] && [ "$NEST_FAILS" = "0" ] \
    && [ "$NEST_SUM" = "$NEST_AT passed, 0 failed" ]; then
    pass "AC8 B1-B6 unchanged: full existing suite green — self re-run rc=$NEST_RC, $NEST_SUM, 0 FAIL lines (the 71 pre-existing SPEC-010 B1-B6 cases plus this round's AC8 additions; gate behavior unchanged)"
  else
    fail "AC8 B1-B6 unchanged: re-run rc=$NEST_RC summary='$NEST_SUM' fails=$NEST_FAILS (expected '$NEST_AT passed, 0 failed')"
  fi
fi

echo
echo "$PASS passed, $FAIL failed"
if [ "$FAIL" -gt 0 ]; then
  exit 1
fi
exit 0
