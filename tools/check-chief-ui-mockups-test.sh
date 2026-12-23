#!/usr/bin/env bash
# Bite: check-chief-ui-mockups.sh refuses every unruled change to the Chief UI
# mockups (board or reference page), accepts a change carrying a ruling from
# either source (the guard's exemption table, or $MOCKUPS_GUARD_EXTRA_EXEMPT),
# refuses a ruling that matches no change, and refuses when the pinned baseline
# commit is absent from the repository. A clean tree passes, and an exemption
# line that breaks the <path>\t<ruling-ref> contract is refused by name.
#
# Every verdict matches the captured $OUT through a here-string, never a pipe
# into a -q grep: that reader exits at its first match and kills printf with
# SIGPIPE, which flipped cases red at random under the --jobs 8 pool load
# (CDT-894 AC3).
set -uo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
GUARD="$HERE/check-chief-ui-mockups.sh"
SRC=$(git -C "$HERE" rev-parse --show-toplevel)
SCOPE="docs/mockups/chief-ui-canvas"

# The scratch clone must not sit inside a .git path: the parallel runner gives
# each worker a TMPDIR nested in its scratch .git (CDT-534 R39).
ROOT=$(mktemp -d "${TMPDIR:-/tmp}/chief-ui-mockups-test.XXXXXX")
case $ROOT in
  */.git/*) rm -rf "$ROOT"; ROOT=$(mktemp -d /tmp/chief-ui-mockups-test.XXXXXX) || exit 1 ;;
esac
trap 'rm -rf "$ROOT"' EXIT
PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); printf 'PASS: %s\n' "$1"; }
fail() { FAIL=$((FAIL + 1)); printf 'FAIL: %s\n' "$1"; }

REPO="$ROOT/repo"
# --no-hardlinks: the scratch lives under ${TMPDIR:-/tmp}, which is a different
# filesystem from the repo on this box, so git cannot hardlink the object store.
git clone --local --no-hardlinks --quiet "$SRC" "$REPO" >/dev/null 2>&1 \
  || { echo "chief-ui-mockups-test: cannot clone $SRC"; exit 1; }
git -C "$REPO" checkout --quiet "$(git -C "$SRC" rev-parse HEAD)" \
  || { echo "chief-ui-mockups-test: cannot check out the branch under test"; exit 1; }

# reset_scratch — drop every edit a case made, tracked and untracked.
reset_scratch() {
  git -C "$REPO" checkout --quiet -- . 2>/dev/null
  git -C "$REPO" clean -qfd -- "$SCOPE" 2>/dev/null
}

# run_guard — the guard on the scratch tree; stdout+stderr, rc in $RC.
run_guard() {
  OUT=$(bash "$GUARD" --root "$REPO" 2>&1)
  RC=$?
}

# 1. clean tree
run_guard
[ "$RC" -eq 0 ] && grep -q 'ok — ' <<< "$OUT" \
  && pass "clean tree exits 0" || fail "clean tree rc=$RC out=$OUT"

# 2. board edit, no ruling
printf '\n<!-- tamper -->\n' >> "$REPO/$SCOPE/Main.dc.html"
run_guard
[ "$RC" -eq 1 ] && grep -q '^FAIL: identity' <<< "$OUT" \
  && grep -q "$SCOPE/Main.dc.html" <<< "$OUT" \
  && pass "board edit exits 1 naming identity" || fail "board edit rc=$RC out=$OUT"

# 3. exemption for that board via the environment
MOCKUPS_GUARD_EXTRA_EXEMPT="$SCOPE/Main.dc.html" run_guard
[ "$RC" -eq 0 ] && pass "ruled board edit exits 0" || fail "ruled board edit rc=$RC out=$OUT"
reset_scratch

# 4. reference-page edit, no ruling. The target must be a page the guard's own
# exemption table does not rule: CDT-763-C12 ruling R1 ruled Calm.html and the
# other regenerated pages, so a ruled page cannot carry this bite (CDT-763-C14).
printf '\n<!-- tamper -->\n' >> "$REPO/$SCOPE/reference/Palette.html"
run_guard
[ "$RC" -eq 1 ] && grep -q '^FAIL: identity' <<< "$OUT" \
  && grep -q "$SCOPE/reference/Palette.html" <<< "$OUT" \
  && pass "reference-page edit exits 1 naming identity" \
  || fail "reference-page edit rc=$RC out=$OUT"

# 5. the same reference page carries a ruling: it is derived from the boards,
# so generate.sh --check is the check that keeps refusing.
MOCKUPS_GUARD_EXTRA_EXEMPT="$SCOPE/reference/Palette.html" run_guard
[ "$RC" -eq 1 ] && grep -q '^FAIL: reference-check' <<< "$OUT" \
  && ! grep -q '^FAIL: identity' <<< "$OUT" \
  && pass "ruled reference page exits 1 naming reference-check" \
  || fail "ruled reference page rc=$RC out=$OUT"
reset_scratch

# 5b. a ruling that covers no change, next to a real unruled change
printf '\n<!-- tamper -->\n' >> "$REPO/$SCOPE/Main.dc.html"
MOCKUPS_GUARD_EXTRA_EXEMPT="$SCOPE/Triage.dc.html" run_guard
[ "$RC" -eq 1 ] && grep -q '^FAIL: identity' <<< "$OUT" \
  && grep -q '^FAIL: stale-exemption' <<< "$OUT" \
  && pass "unruled change plus unused ruling names identity and stale-exemption" \
  || fail "unused ruling rc=$RC out=$OUT"
reset_scratch

# 6. stale exemption on a clean tree
MOCKUPS_GUARD_EXTRA_EXEMPT="$SCOPE/ChatFirst.dc.html" run_guard
[ "$RC" -eq 1 ] && grep -q '^FAIL: stale-exemption' <<< "$OUT" \
  && grep -q 'ChatFirst.dc.html' <<< "$OUT" \
  && pass "stale exemption exits 1 naming stale-exemption" \
  || fail "stale exemption rc=$RC out=$OUT"

# 7. pinned baseline commit missing
FIX="$ROOT/no-pin"
mkdir -p "$FIX"
git -C "$FIX" init -b master --quiet >/dev/null 2>&1
git -C "$FIX" -c user.email=t@example.com -c user.name=t commit --quiet --allow-empty -m init >/dev/null 2>&1
OUT=$(bash "$GUARD" --root "$FIX" 2>&1)
RC=$?
[ "$RC" -eq 1 ] && grep -q '^FAIL: pin' <<< "$OUT" \
  && pass "missing pinned commit exits 1 naming pin" || fail "missing pin rc=$RC out=$OUT"

# 8. a ruling recorded in the guard's own exemption table (tab-separated)
printf '# exempt: %s\tcdt-763-ruling-1\n' "$SCOPE/Main.dc.html" >> "$REPO/tools/check-chief-ui-mockups.sh"
printf '\n<!-- tamper -->\n' >> "$REPO/$SCOPE/Main.dc.html"
OUT=$(bash "$REPO/tools/check-chief-ui-mockups.sh" --root "$REPO" 2>&1)
RC=$?
[ "$RC" -eq 0 ] && pass "table ruling covers the board edit and exits 0" \
  || fail "table ruling rc=$RC out=$OUT"
git -C "$REPO" checkout --quiet -- tools/check-chief-ui-mockups.sh
reset_scratch

# 9. a table ruling with no matching change is stale
printf '# exempt: %s\tcdt-763-ruling-2\n' "$SCOPE/Triage.dc.html" >> "$REPO/tools/check-chief-ui-mockups.sh"
OUT=$(bash "$REPO/tools/check-chief-ui-mockups.sh" --root "$REPO" 2>&1)
RC=$?
[ "$RC" -eq 1 ] && grep -q '^FAIL: stale-exemption' <<< "$OUT" \
  && pass "stale table ruling exits 1 naming stale-exemption" \
  || fail "stale table ruling rc=$RC out=$OUT"
git -C "$REPO" checkout --quiet -- tools/check-chief-ui-mockups.sh

# 10. a malformed exemption line (no tab) is refused and its content is named
printf '# exempt: %s space-separated-ref\n' "$SCOPE/Triage.dc.html" >> "$REPO/tools/check-chief-ui-mockups.sh"
OUT=$(bash "$REPO/tools/check-chief-ui-mockups.sh" --root "$REPO" 2>&1)
RC=$?
[ "$RC" -eq 1 ] && grep -q '^FAIL: identity — malformed exemption line' <<< "$OUT" \
  && grep -q 'space-separated-ref' <<< "$OUT" \
  && pass "malformed exemption line exits 1 and names the line" \
  || fail "malformed exemption line rc=$RC out=$OUT"
git -C "$REPO" checkout --quiet -- tools/check-chief-ui-mockups.sh

echo "check-chief-ui-mockups tests: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
