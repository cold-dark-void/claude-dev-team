#!/usr/bin/env bash
# skills/council/test.sh — council suite runner (SPEC-013; CDT-708 T2).
#
# Machine-check: bash skills/council/test.sh  (exit 0)
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
#
# Runs the council template-var drift gate, then every skills/council/test-*.sh
# suite in sorted order, one line per suite. Exit 0 only when every gate and
# suite passes; exit 1 names the failures. A suite exiting 77 (tests/lib/skip.sh
# protocol, SPEC-030 R18) counts as SKIP, not failure.
#
# tools/run-all-tests.sh runs each suite individually; this runner is the
# one-command council lane the CDT-708 plan Verify line names. bash 3.2 / BSD
# safe (no mapfile, no associative arrays, no coreutils timeout).
set -u

HERE=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(CDPATH= cd -- "$HERE/../.." && pwd)

PASS=0
FAIL=0
SKIP=0
FAILED_NAMES=""

run_one() {  # run_one <label> <path>
  local label="$1" path="$2" rc=0 out err
  out="$FAILDIR/$label.out"
  err="$FAILDIR/$label.err"
  ( cd "$ROOT" && bash "$path" >"$out" 2>"$err" ) || rc=$?
  case "$rc" in
    0)  PASS=$((PASS + 1)); rm -f "$out" "$err" ;;
    77) SKIP=$((SKIP + 1)); echo "SKIP: $label (77)"; rm -f "$out" "$err" ;;
    *)  FAIL=$((FAIL + 1)); FAILED_NAMES="$FAILED_NAMES $label"
        echo "FAIL: $label (rc=$rc)"
        # Keep the failing suite's own verdict lines in the aggregate output —
        # a red lane must say WHY (the run-all .out only carries this file).
        sed -n 's/^/    | /p' "$out" | grep -E 'FAIL|fail=' || true
        tail -5 "$err" | sed 's/^/    | err: /' || true ;;
  esac
}
FAILDIR=$(mktemp -d "${TMPDIR:-/tmp}/council-test-fails.XXXXXX")
trap 'rm -rf "$FAILDIR"' EXIT

# The drift gate is a check, not a suite; it runs first (fastest signal).
run_one "check-template-vars.sh" "$HERE/check-template-vars.sh"

suites=$(ls "$HERE"/test-*.sh 2>/dev/null | sort)
if [ -z "$suites" ]; then
  echo "FAIL: no test-*.sh suites found under $HERE" >&2
  exit 1
fi
# BSD-safe loop over newline-separated paths (suite names carry no spaces).
IFS=$'\n'
for s in $suites; do
  run_one "$(basename "$s")" "$s"
done
unset IFS

echo "council: $PASS passed, $FAIL failed, $SKIP skipped"
if [ "$FAIL" -ne 0 ]; then
  echo "council failing suites:$FAILED_NAMES" >&2
  exit 1
fi
exit 0
