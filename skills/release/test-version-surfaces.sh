#!/usr/bin/env bash
# SPEC-010 CDT-827 version-surface gate tests:
# check-version-surfaces.sh exits 0 when CHANGELOG.md's newest `### vX.Y.Z`
# heading, .claude-plugin/plugin.json "version", and root package.json
# "version" all carry one version (the changelog's leading v is the only
# allowed difference), exits 1 on drift — including the v2.9.36 shape (the pair
# bumped, package.json stale) — and fails closed on a missing/unparseable
# surface, and exits 64 on usage. The Step 4.15 wiring and Step 3/Step 5
# three-surface wording are asserted at the end. c19 runs the gate against a
# CHANGELOG.md of the live repo's size (643 headings) — the small fixtures hid
# the reader's SIGPIPE-on-head defect.
# Isolated temp git repos only — never the live worktree.
# Run: bash skills/release/test-version-surfaces.sh
set -u

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
REPO_ROOT=$(CDPATH= cd -- "$HERE/../.." && pwd)
# shellcheck source=../../tests/lib/hermetic.sh
. "$REPO_ROOT/tests/lib/hermetic.sh"
hermetic_init

CHECK="$HERE/check-version-surfaces.sh"

PASS=0
FAIL=0
OUT=""
RC=0

pass() { PASS=$((PASS + 1)); echo "PASS: $*"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL: $*"; }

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
    printf '  out: %s\n' "$OUT" | head -c 800
    echo
  fi
}

run_check() { # run_check <repo-dir> <args...>
  RC=0
  OUT=$(cd "$1" && bash "$CHECK" "${@:2}" 2>&1) && RC=0 || RC=$?
}

run_check_here() { # run_check_here <cwd> <args...> — cwd need not be a repo
  RC=0
  OUT=$(cd "$1" 2>/dev/null && bash "$CHECK" "${@:2}" 2>&1) && RC=0 || RC=$?
}

make_repo() { # make_repo [changelog-ver] [plugin-ver] [package-ver]
  # An empty value drops that surface's file; a "raw:" value is written
  # verbatim as the changelog heading / JSON version line.
  local cl="${1:-2.9.36}" pj="${2:-2.9.36}" pm="${3:-2.9.36}" d
  d=$(mktemp -d "${TMPDIR:-/tmp}/ver-surf-XXXXXX") || return 1
  git -C "$d" init -q -b master || return 1
  git -C "$d" config user.email "test@example.com" || return 1
  git -C "$d" config user.name "Test" || return 1
  if [ "$cl" != "none" ]; then
    {
      printf '# Changelog\n\n'
      printf '### %s\n- **fixture** — detail\n' "$cl"
    } >"$d/CHANGELOG.md" || return 1
  fi
  mkdir -p "$d/.claude-plugin" || return 1
  if [ "$pj" != "none" ]; then
    printf '{\n  "name": "dev-team",\n  "version": "%s"\n}\n' "$pj" \
      >"$d/.claude-plugin/plugin.json" || return 1
  fi
  if [ "$pm" != "none" ]; then
    printf '{\n  "name": "claude-dev-team",\n  "version": "%s"\n}\n' "$pm" \
      >"$d/package.json" || return 1
  fi
  git -C "$d" add -A || return 1
  git -C "$d" commit -qm baseline || return 1
  printf '%s\n' "$d"
}

set_package_ver() { # set_package_ver <dir> <value>
  printf '{\n  "name": "claude-dev-team",\n  "version": "%s"\n}\n' "$2" \
    >"$1/package.json" || return 1
}

BIG_HEADINGS=643

make_big_repo() { # make_big_repo <changelog-ver> <plugin-ver> <package-ver> [headings]
  # make_repo() with a long CHANGELOG.md: the newest heading, then
  # "headings - 1" older ones, so the file matches the live repo's shape
  # (643 `### ` headings over ~3000 lines). c19 needs that size: the small
  # fixtures never filled a pipe, so the reader's SIGPIPE-on-head defect (c0
  # of the M14 ship gate) stayed invisible in this suite.
  local cl="${1:-2.9.36}" n="${4:-$BIG_HEADINGS}" d i
  d=$(make_repo "$@") || return 1
  {
    printf '# Changelog\n\n### %s\n- **newest** — detail\n\n' "$cl"
    for ((i = n - 1; i > 0; i--)); do
      printf '### v2.8.%d\n- **fixture** — detail\n\n' "$i"
    done
  } >"$d/CHANGELOG.md" || return 1
  git -C "$d" commit -qam 'long changelog' || return 1
  printf '%s\n' "$d"
}

# --- c0: the checker ships executable ---------------------------------------
if [ -x "$CHECK" ]; then
  pass "check-version-surfaces.sh is executable"
else
  fail "check-version-surfaces.sh missing or not executable"
fi

# --- c1: all three agree (changelog v-prefix) → 0 ----------------------------
R=$(make_repo "v2.9.36" "2.9.36" "2.9.36")
run_check "$R"
expect_rc 0 "all three surfaces agree"
expect_contains "version-surfaces: ok"
expect_contains "2.9.36"

# --- c2: bare changelog heading (no v) → 0 (v-prefix tolerance) --------------
R=$(make_repo "2.9.36" "2.9.36" "2.9.36")
run_check "$R"
expect_rc 0 "changelog heading without the v prefix"

# --- c3: the v2.9.36 shape — pair bumped, package.json stale → 1 ------------
R=$(make_repo "v2.9.36" "2.9.36" "2.9.35")
run_check "$R"
expect_rc 1 "pair agrees, package.json stale"
expect_contains "check-version-surfaces.sh refuses"
expect_contains "mismatched surface(s): package.json"
expect_contains "  package.json: 2.9.35"
expect_contains "MUST NOT commit/tag/push until every version surface carries one version"

# --- c4: package.json ahead of the pair → 1 naming package.json --------------
R=$(make_repo "v2.9.36" "2.9.36" "2.9.37")
run_check "$R"
expect_rc 1 "package.json ahead of the pair"
expect_contains "mismatched surface(s): package.json"

# --- c5: the changelog lags the two JSON surfaces → 1 ------------------------
R=$(make_repo "v2.9.35" "2.9.36" "2.9.36")
run_check "$R"
expect_rc 1 "changelog heading lags both JSON surfaces"
expect_contains "mismatched surface(s): CHANGELOG.md"

# --- c6: all three distinct → 1, every surface named -------------------------
R=$(make_repo "v2.9.36" "2.9.37" "2.9.38")
run_check "$R"
expect_rc 1 "three distinct versions"
expect_contains "no two agree"
expect_contains "CHANGELOG.md"
expect_contains "plugin.json"
expect_contains "package.json"

# --- c7: pre-release arc version agrees on all three → 0 ---------------------
R=$(make_repo "v2.0.0-pre.7" "2.0.0-pre.7" "2.0.0-pre.7")
run_check "$R"
expect_rc 0 "pre-release version on all three surfaces"

# --- c8: package.json deleted → 1 (fail-closed) ------------------------------
R=$(make_repo "v2.9.36" "2.9.36" "2.9.36")
rm -f "$R/package.json"
run_check "$R"
expect_rc 1 "package.json deleted"
expect_contains "<no version in package.json>"

# --- c9: package.json with no version field → 1 ------------------------------
R=$(make_repo "v2.9.36" "2.9.36" "2.9.36")
printf '{\n  "name": "claude-dev-team"\n}\n' >"$R/package.json"
run_check "$R"
expect_rc 1 "package.json with no version field"
expect_contains "<no version in package.json>"

# --- c10: package.json version unparseable → 1 -------------------------------
R=$(make_repo "v2.9.36" "2.9.36" "2.9.36")
set_package_ver "$R" "main"
run_check "$R"
expect_rc 1 "package.json version is not a version"
expect_contains "<unparseable version in package.json: main>"

# --- c11: nested "version" is not read as the top-level one → 1 --------------
R=$(make_repo "v2.9.36" "2.9.36" "2.9.36")
printf '{\n  "name": "claude-dev-team",\n  "peerDependencies": {\n    "x": "~1.0.0"\n  },\n  "version": "2.9.36"\n}\n' \
  >"$R/package.json"
run_check "$R"
expect_rc 0 "top-level version read past a nested object"
R=$(make_repo "v2.9.36" "2.9.36" "2.9.36")
printf '{\n  "name": "claude-dev-team",\n    "version": "2.9.30"\n}\n' >"$R/package.json"
run_check "$R"
expect_rc 1 "a nested version line is not the top-level surface"
expect_contains "<no version in package.json>"

# --- c12: CHANGELOG deleted / no heading / unparseable heading → 1 -----------
R=$(make_repo "v2.9.36" "2.9.36" "2.9.36")
rm -f "$R/CHANGELOG.md"
run_check "$R"
expect_rc 1 "CHANGELOG.md deleted"
expect_contains "<no version in CHANGELOG.md>"

R=$(make_repo "v2.9.36" "2.9.36" "2.9.36")
printf '# Changelog\n\nNo headings here.\n' >"$R/CHANGELOG.md"
run_check "$R"
expect_rc 1 "CHANGELOG.md with no version heading"
expect_contains "<no version in CHANGELOG.md>"

R=$(make_repo "v2.9.36" "2.9.36" "2.9.36")
printf '# Changelog\n\n### Unreleased\n- **fixture** — detail\n' >"$R/CHANGELOG.md"
run_check "$R"
expect_rc 1 "CHANGELOG.md newest heading is not a version"
expect_contains "<unparseable version in CHANGELOG.md: Unreleased>"

# --- c13: plugin.json deleted → 1 --------------------------------------------
R=$(make_repo "v2.9.36" "2.9.36" "2.9.36")
rm -f "$R/.claude-plugin/plugin.json"
run_check "$R"
expect_rc 1 "plugin.json deleted"
expect_contains "<no version in .claude-plugin/plugin.json>"

# --- c14: newest heading wins (an older section matching package.json) -------
R=$(make_repo "v2.9.36" "2.9.36" "2.9.36")
{
  printf '# Changelog\n\n'
  printf '### v2.9.36\n- **newest** — detail\n\n'
  printf '### v2.9.35\n- **previous** — detail\n'
} >"$R/CHANGELOG.md"
run_check "$R"
expect_rc 0 "newest changelog heading drives the check"

# --- c15: usage errors → 64 ---------------------------------------------------
R=$(make_repo "v2.9.36" "2.9.36" "2.9.36")
run_check "$R" --bogus
expect_rc 64 "unknown flag → 64"
run_check "$R" package.json
expect_rc 64 "positional argument → 64"
run_check "$R" --help
expect_rc 64 "--help prints usage → 64"
NOREPO=$(mktemp -d "${TMPDIR:-/tmp}/ver-surf-norepo-XXXXXX")
run_check_here "$NOREPO"
expect_rc 64 "non-repo cwd → 64"

# --- c16: the gate mutates nothing (read-only) -------------------------------
R=$(make_repo "v2.9.36" "2.9.36" "2.9.35")
before=$(git -C "$R" status --porcelain)
run_check "$R"
after=$(git -C "$R" status --porcelain)
if [ "$before" = "$after" ]; then
  pass "refusal leaves the worktree/index unchanged"
else
  fail "the gate mutated the worktree: '$before' -> '$after'"
fi

# --- c17: Step 4.15 wiring + three-surface docs (SKILL.md / AGENTS.md) -------
SKILL="$REPO_ROOT/skills/release/SKILL.md"
if grep -qF '## Step 4.15: Version-surface consistency gate' "$SKILL"; then
  pass "SKILL.md has Step 4.15"
else
  fail "SKILL.md has no Step 4.15 version-surface gate"
fi
if grep -qF 'check-version-surfaces.sh' "$SKILL"; then
  pass "SKILL.md Step 4.15 runs the checker"
else
  fail "SKILL.md does not run check-version-surfaces.sh"
fi
if grep -qF '## Step 3: Bump every version surface' "$SKILL" \
  && grep -qF '## Step 4: Verify every version surface matches' "$SKILL"; then
  pass "SKILL.md Steps 3 and 4 name the version surfaces (not a pair)"
else
  fail "SKILL.md Step 3/Step 4 headings still name a version pair"
fi
if grep -qF 'git add CHANGELOG.md .claude-plugin/plugin.json package.json' "$SKILL"; then
  pass "SKILL.md Step 5 stages package.json as a version surface"
else
  fail "SKILL.md Step 5 stage template omits package.json"
fi
if grep -qF 'Two files must have matching versions' "$REPO_ROOT/AGENTS.md"; then
  fail "AGENTS.md still states the two-file version contract"
else
  pass "AGENTS.md no longer states a two-file version contract"
fi
if grep -qF 'version pair' "$REPO_ROOT/AGENTS.md"; then
  fail "AGENTS.md still uses the version-pair wording"
else
  pass "AGENTS.md names the three version surfaces"
fi

# --- c18: SPEC-010 Verify line + suite discovery -----------------------------
if grep -qF 'Verify: bash skills/release/test-version-surfaces.sh' \
  "$REPO_ROOT/specs/core/SPEC-010-code-review-release.md"; then
  pass "SPEC-010 CDT-827 Verify points at this suite"
else
  fail "SPEC-010 CDT-827 Verify line missing"
fi
RC=0
OUT=$(cd "$REPO_ROOT" && bash tools/run-all-tests.sh --list 2>&1) && RC=0 || RC=$?
if [ "$RC" -eq 0 ] && grep -Fxq 'skills/release/test-version-surfaces.sh' <<<"$OUT"; then
  pass "tools/run-all-tests.sh discovers this suite"
else
  fail "tools/run-all-tests.sh --list does not discover this suite (rc $RC)"
fi

# --- c19: a CHANGELOG of the live repo's size (643 headings) -----------------
# The M14 ship gate found the defect these cases pin: the changelog reader was
# `sed … | head -1`, head closed the pipe after one line, sed died of SIGPIPE
# (exit 141), pipefail failed the read, and the gate reported the changelog
# surface as missing on a fully consistent tree. The gate must pass a long
# CHANGELOG, and it must stay fail-closed on one.
R=$(make_big_repo "v2.9.36" "2.9.36" "2.9.36")
headings=$(grep -c '^### ' "$R/CHANGELOG.md")
if [ "$headings" -ge 600 ]; then
  pass "the long-CHANGELOG fixture carries $headings headings"
else
  fail "the long-CHANGELOG fixture is too small: $headings headings"
fi
run_check "$R"
expect_rc 0 "all three surfaces agree on a long CHANGELOG"
expect_contains "version-surfaces: ok"
expect_contains "2.9.36"

# Mirror case: the gate must refuse a long CHANGELOG whose newest heading
# disagrees, naming the changelog surface and its value.
R=$(make_big_repo "v2.9.35" "2.9.36" "2.9.36")
run_check "$R"
expect_rc 1 "long CHANGELOG newest heading lags both JSON surfaces"
expect_contains "mismatched surface(s): CHANGELOG.md"
expect_contains "  CHANGELOG.md: v2.9.35"

# A long CHANGELOG with no version heading stays a missing surface.
R=$(make_big_repo "v2.9.36" "2.9.36" "2.9.36")
{
  printf '# Changelog\n\n'
  for ((i = BIG_HEADINGS; i > 0; i--)); do
    printf '## Unreleased %d\n- **fixture** — detail\n\n' "$i"
  done
} >"$R/CHANGELOG.md"
run_check "$R"
expect_rc 1 "long CHANGELOG with no version heading"
expect_contains "<no version in CHANGELOG.md>"

# --- c20: the readers use the BSD-safe sed brace form (macOS lane) -----------
# BSD sed (macOS) requires a semicolon before the closing brace of a `{ … }`
# block. GNU sed accepts `{s/…/…/p;q}`; BSD sed exits 1 on it, so every reader
# returned nothing and the gate reported all three surfaces as missing —
# fail-closed on a fully consistent tree (CI run 49282537854). `q}` is the
# GNU-only form; `q;}` is the form both seds accept.
GNU_BRACE=$(awk '/^[[:space:]]*#/ { next } /q}/ { printf "%d:%s\n", NR, $0 }' "$CHECK")
if [ -z "$GNU_BRACE" ]; then
  pass "no GNU-only sed brace block (q}) in the checker"
else
  fail "GNU-only sed brace block (BSD sed needs ';}'): $GNU_BRACE"
fi
if grep -qF 'p;q;}' "$CHECK"; then
  pass "the readers close their sed brace block with ';}'"
else
  fail "the readers do not use the BSD-safe ';}' brace form"
fi

printf '\nPASS=%d FAIL=%d\n' "$PASS" "$FAIL"
[ "$FAIL" -eq 0 ]
