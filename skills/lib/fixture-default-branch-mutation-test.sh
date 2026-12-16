#!/usr/bin/env bash
# skills/lib/fixture-default-branch-mutation-test.sh — SPEC-053 AC1 mutation
# proof (DRIVER-RULING-848-SHIP-1 condition 3). The gate's own negative
# controls are allowed bare `git init` lines (its one self-exclusion), so a
# red test must come from OUTSIDE that exclusion: plant one bare `git init`
# in a fresh file under skills/ in a mirror clone and prove the gate fails,
# then prove the same mirror passes without the plant.
#
# This file's executable lines never carry the literal `git`-then-`init`
# token adjacency the matcher hunts — the canary line is assembled from split
# words — so the only bare-init line the gate can cite lives in the canary.
#
# Arms:
#   green — a local mirror clone of this repo passes the gate unchanged.
#   red   — one new file `skills/lib/bare-init-mutation-canary.sh` carrying a
#           bare branch-less repo creation makes the gate exit non-zero with
#           the AC1 fail.
# Run: bash skills/lib/fixture-default-branch-mutation-test.sh
set -u

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
# shellcheck source=../../tests/lib/hermetic.sh
. "$HERE/../../tests/lib/hermetic.sh"
hermetic_init

PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); printf '  PASS %s\n' "$1"; }
fail() { FAIL=$((FAIL + 1)); printf '  FAIL %s — %s\n' "$1" "$2"; }

MIRROR="$HERMETIC_ROOT/mirror"
git clone --local --no-hardlinks --quiet "$ROOT" "$MIRROR" || {
  fail "mirror clone" "clone failed"; exit 1; }
# The clone checks out ROOT's HEAD, but the tree under test is ROOT's index
# (the runner seeds a worker clone at HEAD plus the staged bytes; a bare HEAD
# checkout would carry pre-release bytes without the gate itself). Copy the
# index tree over the mirror's checkout so the mirror audits what ROOT stages.
git -C "$ROOT" checkout-index --prefix="$MIRROR/" -f -a || {
  fail "mirror tree sync" "checkout-index failed"; exit 1; }

GATE="skills/lib/fixture-default-branch-test.sh"

# --- green arm: the unmutated mirror passes the gate ------------------------
GATE_OUT="$HERMETIC_ROOT/gate-green.out"
if ( cd "$MIRROR" && bash "$GATE" ) > "$GATE_OUT" 2>&1; then
  pass "green: the unmutated mirror passes the gate (exit 0)"
else
  fail "green: the unmutated mirror passes the gate (exit 0)" \
    "exit=$? tail: $(LC_ALL=C tail -3 "$GATE_OUT" | tr '\n' ' ')"
fi
if LC_ALL=C grep -q '^  PASS AC1: no bare git' "$GATE_OUT"; then
  pass "green: the gate's own AC1 pass line is present"
else
  fail "green: the gate's own AC1 pass line is present" "no AC1 pass line in output"
fi

# --- red arm: one branch-less repo creation in a NEW file fails the gate ----
CANARY="skills/lib/bare-init-mutation-canary.sh"
W1=git W2=init
{
  printf '#!/usr/bin/env bash\n'
  printf '# Mutation canary (DRIVER-RULING-848-SHIP-1 red arm) — deliberately bare.\n'
  printf '%s %s -q .\n' "$W1" "$W2"
} > "$MIRROR/$CANARY"

GATE_RED="$HERMETIC_ROOT/gate-red.out"
RED_RC=0
( cd "$MIRROR" && bash "$GATE" ) > "$GATE_RED" 2>&1 || RED_RC=$?
if [ "$RED_RC" -ne 0 ]; then
  pass "red: the gate fails on one planted branch-less repo creation outside the self-exclusion (exit $RED_RC)"
else
  fail "red: the gate fails on one planted branch-less repo creation outside the self-exclusion" "gate exited 0"
fi
if LC_ALL=C grep -q 'FAIL AC1: bare git' "$GATE_RED" \
    && LC_ALL=C grep -q "$CANARY" "$GATE_RED"; then
  pass "red: the AC1 fail names the canary file"
else
  fail "red: the AC1 fail names the canary file" \
    "no canary-naming AC1 fail line: $(LC_ALL=C grep 'FAIL AC1' "$GATE_RED" | head -2 | tr '\n' ' ')"
fi
# The planted line must be caught and nothing else may excuse it: the red run's
# only AC1 fail is the canary (the gate's own file stays excluded).
if [ "$(LC_ALL=C grep -c 'FAIL AC1: bare git' "$GATE_RED")" -ge 1 ] \
    && LC_ALL=C grep "$CANARY" "$GATE_RED" | LC_ALL=C grep -qE '^[^:]+:[0-9]+:'; then
  pass "red: the fail cites the canary line itself (file:line)"
else
  fail "red: the fail cites the canary line itself (file:line)" "no file:line citation in the fail output"
fi

printf '\n%d passed, %d failed\n' "$PASS" "$FAIL"
[ "$FAIL" -eq 0 ]
