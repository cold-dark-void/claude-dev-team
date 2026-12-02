#!/usr/bin/env bash
# SPEC-010 CDT-692 control-plane VERSION gate tests:
# check-control-plane-version.sh exits 1 when control-plane/ code changes with
# an equal, lower, missing, or unparseable control-plane/VERSION, exits 0 for a
# plugin-only release, a service-only (VERSION-only) release, and a code change
# with a strictly greater VERSION, and exits 64 on usage. Step 4.14 wiring and
# tools/run-all-tests.sh discovery are asserted at the end.
# Isolated temp git repos only — never the live worktree or live index.
# Run: bash skills/release/test-control-plane-version.sh
set -u

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
REPO_ROOT=$(CDPATH= cd -- "$HERE/../.." && pwd)
. "$REPO_ROOT/tests/lib/hermetic.sh"
hermetic_init

CHECK="$HERE/check-control-plane-version.sh"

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
  if printf '%s\n' "$OUT" | grep -Fq -- "$1"; then
    pass "output contains: $1"
  else
    fail "output missing: $1"
    printf '  out: %s\n' "$OUT" | head -c 600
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

make_repo() { # make_repo [version] — baseline tagged v1.0.0; "none" omits VERSION
  local ver="${1:-0.7.0}" d
  d=$(mktemp -d "${TMPDIR:-/tmp}/cpver-XXXXXX") || return 1
  git -C "$d" init -q -b master || return 1
  git -C "$d" config user.email "test@example.com" || return 1
  git -C "$d" config user.name "Test" || return 1
  mkdir -p "$d/control-plane/cmd" || return 1
  printf 'package main\n' >"$d/control-plane/cmd/main.go" || return 1
  printf 'x\n' >"$d/README.md" || return 1
  if [ "$ver" != "none" ]; then
    printf '%s\n' "$ver" >"$d/control-plane/VERSION" || return 1
  fi
  git -C "$d" add -A || return 1
  git -C "$d" commit -qm baseline || return 1
  git -C "$d" tag v1.0.0 || return 1
  printf '%s\n' "$d"
}

cp_edit() { # cp_edit <dir> — change one control-plane/ code path
  printf 'package main // edited\n' >"$1/control-plane/cmd/main.go" || return 1
}

cp_set_ver() { # cp_set_ver <dir> <value>
  printf '%s\n' "$2" >"$1/control-plane/VERSION" || return 1
}

plugin_edit() { # plugin_edit <dir> — change a path outside control-plane/
  printf 'y\n' >"$1/README.md" || return 1
}

# --- c0: the checker ships executable ---------------------------------------
if [ -x "$CHECK" ]; then
  pass "check-control-plane-version.sh is executable"
else
  fail "check-control-plane-version.sh missing or not executable"
fi

# --- c1: control-plane code changed, VERSION unchanged → 1 -------------------
R=$(make_repo)
cp_edit "$R"
run_check "$R" --against v1.0.0
expect_rc 1 "code change with no VERSION bump"
expect_contains "check-control-plane-version.sh refuses"
expect_contains "control-plane/VERSION: 0.7.0 -> 0.7.0"
expect_contains "control-plane/cmd/main.go"
expect_contains "MUST NOT commit/tag/push until control-plane/VERSION is bumped"

# --- c2: code change + strictly greater VERSION → 0 --------------------------
cp_set_ver "$R" "0.7.1"
run_check "$R" --against v1.0.0
expect_rc 0 "code change with a patch bump"
expect_contains "0.7.0 -> 0.7.1 (strictly greater)"

# --- c3: no control-plane/ change → 0 ----------------------------------------
R=$(make_repo)
plugin_edit "$R"
run_check "$R" --against v1.0.0
expect_rc 0 "plugin-only change set"
expect_contains "no control-plane/ path changed"

# --- c4: VERSION-only change → 0 (service-only release) ----------------------
R=$(make_repo)
cp_set_ver "$R" "0.8.0"
run_check "$R" --against v1.0.0
expect_rc 0 "VERSION-only change set"
expect_contains "service-only release"

# --- c5: worktree VERSION deleted with a code change → 1 (fail-closed) -------
R=$(make_repo)
cp_edit "$R"
rm -f "$R/control-plane/VERSION"
run_check "$R" --against v1.0.0
expect_rc 1 "code change with the worktree VERSION deleted"
expect_contains "missing in the worktree"

# --- c6: worktree VERSION unparseable with a code change → 1 -----------------
R=$(make_repo)
cp_edit "$R"
cp_set_ver "$R" "not-a-version"
run_check "$R" --against v1.0.0
expect_rc 1 "code change with an unparseable worktree VERSION"
expect_contains "unparseable in the worktree"

# --- c7: no VERSION at REF with a code change → 1 (fail-closed) --------------
R=$(make_repo none)
cp_edit "$R"
cp_set_ver "$R" "0.1.0"
run_check "$R" --against v1.0.0
expect_rc 1 "code change with no VERSION at REF"
expect_contains "missing at v1.0.0"

# --- c8: lower VERSION with a code change → 1 --------------------------------
R=$(make_repo)
cp_edit "$R"
cp_set_ver "$R" "0.6.9"
run_check "$R" --against v1.0.0
expect_rc 1 "code change with a lower VERSION"
expect_contains "not strictly greater"

# --- c9: committed code change (the tagged window) → 1 -----------------------
R=$(make_repo)
cp_edit "$R"
git -C "$R" add -A
git -C "$R" commit -qm "service edit"
run_check "$R" --against v1.0.0
expect_rc 1 "committed code change with no bump"

# --- c10: staged-only code change (index window) → 1 -------------------------
R=$(make_repo)
cp_edit "$R"
git -C "$R" add -A
run_check "$R" --against v1.0.0
expect_rc 1 "staged code change with no bump"

# --- c11: default REF (HEAD) with an uncommitted change → 1 ------------------
R=$(make_repo)
cp_edit "$R"
run_check "$R"
expect_rc 1 "default REF is HEAD"

# --- c12: field-wise numeric compare (0.7.9 < 0.10.0) → 0 --------------------
R=$(make_repo "0.7.9")
cp_edit "$R"
cp_set_ver "$R" "0.10.0"
run_check "$R" --against v1.0.0
expect_rc 0 "0.7.9 -> 0.10.0 is strictly greater"

# --- c13: pre-release precedence ---------------------------------------------
R=$(make_repo "0.8.0-pre.1")
cp_edit "$R"
cp_set_ver "$R" "0.8.0-pre.2"
run_check "$R" --against v1.0.0
expect_rc 0 "0.8.0-pre.1 -> 0.8.0-pre.2 is strictly greater"
R=$(make_repo "0.8.0-pre.2")
cp_edit "$R"
cp_set_ver "$R" "0.8.0-pre.1"
run_check "$R" --against v1.0.0
expect_rc 1 "0.8.0-pre.2 -> 0.8.0-pre.1 is a regression"
R=$(make_repo "0.8.0-pre.9")
cp_edit "$R"
cp_set_ver "$R" "0.8.0"
run_check "$R" --against v1.0.0
expect_rc 0 "0.8.0-pre.9 -> 0.8.0 (arc cut) is strictly greater"

# --- c14: VERSION-only change that ships an unparseable value → 1 ------------
R=$(make_repo)
cp_set_ver "$R" "main"
run_check "$R" --against v1.0.0
expect_rc 1 "VERSION-only change with an unparseable value"
expect_contains "unparseable in the worktree"

# --- c15: VERSION-only change that introduces VERSION (no REF value) → 0 -----
R=$(make_repo none)
cp_set_ver "$R" "0.1.0"
run_check "$R" --against v1.0.0
expect_rc 0 "VERSION-only change introducing the file"

# --- c15b: VERSION-only change with an unparseable VERSION at REF → 0 --------
R=$(make_repo "garbage-not-a-version")
cp_set_ver "$R" "0.8.0"
run_check "$R" --against v1.0.0
expect_rc 0 "VERSION-only change with an unparseable VERSION at REF"
expect_contains "<unparseable at v1.0.0> -> 0.8.0"
expect_contains "service-only release"

# --- c16: a control-plane deletion is a code change → 1 ----------------------
R=$(make_repo)
rm -f "$R/control-plane/cmd/main.go"
run_check "$R" --against v1.0.0
expect_rc 1 "deleted control-plane/ path with no bump"
expect_contains "control-plane/cmd/main.go"

# --- c17: usage errors → 64 ---------------------------------------------------
R=$(make_repo)
run_check "$R" --against
expect_rc 64 "--against with no value → 64"
run_check "$R" --bogus
expect_rc 64 "unknown flag → 64"
run_check "$R" v1.0.0
expect_rc 64 "positional argument → 64"
run_check "$R" --against no-such-ref
expect_rc 64 "unresolvable REF → 64"
NOREPO=$(mktemp -d "${TMPDIR:-/tmp}/cpver-norepo-XXXXXX")
run_check_here "$NOREPO"
expect_rc 64 "non-repo cwd → 64"

# --- c18: Step 4.14 wiring + suite discovery ---------------------------------
if grep -qF '## Step 4.14: Control-plane VERSION gate' "$REPO_ROOT/skills/release/SKILL.md"; then
  pass "SKILL.md has Step 4.14"
else
  fail "SKILL.md has no Step 4.14 control-plane VERSION gate"
fi
if grep -qF 'check-control-plane-version.sh' "$REPO_ROOT/skills/release/SKILL.md" \
  && grep -qF -- '--against "$LAST_TAG"' "$REPO_ROOT/skills/release/SKILL.md"; then
  pass "SKILL.md Step 4.14 runs the checker against \$LAST_TAG"
else
  fail "SKILL.md does not run the checker with --against \"\$LAST_TAG\""
fi
if grep -qF 'Verify: bash skills/release/test-control-plane-version.sh' \
  "$REPO_ROOT/specs/core/SPEC-010-code-review-release.md"; then
  pass "SPEC-010 CDT-692 Verify points at this suite"
else
  fail "SPEC-010 CDT-692 Verify line missing"
fi
RC=0
OUT=$(cd "$REPO_ROOT" && bash tools/run-all-tests.sh --list 2>&1) && RC=0 || RC=$?
if [ "$RC" -eq 0 ] && printf '%s\n' "$OUT" | grep -Fxq 'skills/release/test-control-plane-version.sh'; then
  pass "tools/run-all-tests.sh discovers this suite"
else
  fail "tools/run-all-tests.sh --list does not discover this suite (rc $RC)"
fi

printf '\nPASS=%d FAIL=%d\n' "$PASS" "$FAIL"
[ "$FAIL" -eq 0 ]
