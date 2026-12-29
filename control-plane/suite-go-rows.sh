#!/usr/bin/env bash
# control-plane/suite-go-rows.sh — the shared row ledger and go-test runner of the
# control-plane lanes (CDT-892, CDT-897; SPEC-062): the PASS/FAIL table a driver
# prints, and the selector that proves the proofs it names actually ran.
#
# Source it after suite-env.sh (which supplies `$GO` and the isolated record
# root), set `$PLANE` to the control-plane root, then:
#
#   suite_rows_init <lane-name>
#   row <ac> <check> <actual> <verdict>
#   gorun <ac> <pkg> <check> <selector> <timeout>
#   die <message>
#
# `ROWFMT` is the row's column layout; a lane with wider names sets it before it
# prints.
#
# gorun requires every test the selector names to report its own
# `--- PASS: <name>`: a selector that matches nothing — a typo, a renamed proof —
# exits 0 with no test run, and that is a FAIL row, never a silent green (the law
# test-perf-runs-list.sh states for the perf harness).

ROWFMT=${ROWFMT:-'%-4s %-52s %-30s %s\n'}
PASS=0
FAILS=0
LANE_NAME=suite

# suite_rows_init <lane-name>: name the lane (die's prefix) and reset the ledger.
suite_rows_init() {
  LANE_NAME="$1"
  PASS=0
  FAILS=0
}

# row <ac> <check> <actual> <verdict>: print one row and count it.
row() {
  printf "$ROWFMT" "$1" "$2" "$3" "$4"
  if [ "$4" = "FAIL" ]; then FAILS=$((FAILS + 1)); else PASS=$((PASS + 1)); fi
}

# die <message>: the lane cannot run its own tools.
die() {
  echo "$LANE_NAME: $*" >&2
  exit 2
}

# gorun <ac> <pkg> <check> <selector> <timeout>: one go-test selector in one
# package, one PASS/FAIL row, and the tail of the output on a FAIL. The selector
# is a `|`-separated list of test names, and every name in it must pass: a
# selector that matches nothing exits 0 with `[no tests to run]`, which is a
# FAIL row here.
gorun() {
  local ac="$1" pkg="$2" check="$3" sel="$4" to="$5"
  local out rc=0 name missing=""
  local GO_BIN="${GO:-go}"
  out=$(cd "$PLANE" && "$GO_BIN" test "./$pkg/" -run "$sel" -count=1 -v -timeout "$to" 2>&1) || rc=$?
  if [ "$rc" -eq 0 ]; then
    local IFS='|'
    local -a names
    names=($sel)
    for name in "${names[@]}"; do
      name=${name//[!A-Za-z0-9_\/]/}
      [ -n "$name" ] || continue
      printf '%s\n' "$out" | grep -qF -- "--- PASS: $name" || missing="$missing $name"
    done
    if [ -z "${names[*]:-}" ]; then
      missing=" (the selector names no test)"
    fi
    [ -n "$missing" ] && rc=1
  fi
  if [ "$rc" -eq 0 ]; then
    row "$ac" "$check" "" PASS
  else
    if [ -n "$missing" ]; then
      row "$ac" "$check" "no PASS row for:$missing" FAIL
    else
      row "$ac" "$check" "go test failed" FAIL
    fi
    printf '%s\n' "$out" | tail -25
  fi
}

# suite_iso_temp_row <check>: prove the lane record root is inside its temp root.
suite_iso_temp_row() {
  local check="$1"
  case "$DEVTEAM_MROOT" in
    "$SUITE_TMP"/*) row ISO "$check" "" PASS ;;
    *) row ISO "$check" "$DEVTEAM_MROOT is outside $SUITE_TMP" FAIL ;;
  esac
}

# suite_iso_outside_row <root> <check>: prove the lane record root is outside root.
suite_iso_outside_row() {
  local root="$1" check="$2"
  case "$DEVTEAM_MROOT" in
    "$root"|"$root"/*) row ISO "$check" "$DEVTEAM_MROOT is under $root" FAIL ;;
    *) row ISO "$check" "" PASS ;;
  esac
}
