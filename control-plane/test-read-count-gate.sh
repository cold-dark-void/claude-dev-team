#!/usr/bin/env bash
# control-plane read-count gate (CDT-846, SPEC-055 AC4): the count proof for
# the list read path. A warm GET /v1/runs or GET /v1/halts must decode no
# journal row of a run whose rows have not changed since the last fold — the
# only reads it may make are the seq high-water check and the tail appended
# since the last fold. The gate counts decoded rows through the journal
# engine's read hook and never asserts on a wall clock, so a loaded CI runner
# cannot turn it red and a silent fall back to full reads cannot pass it.
#
# Usage: bash control-plane/test-read-count-gate.sh   # from the repo root (or anywhere)
# Exit: 0 the gate passed; 1 the gate failed; 77 go is absent (skip).
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
# The shared preamble: the go skip, the mktemp -d record root, and the journal
# path under it (SPEC-055 AC6).
. "$HERE/suite-env.sh"
suite_env_prepare cdt846-gate

# The proof is the count the tests log, so show it: a warm request must report
# 0 decoded rows, and the request after one appended row must name that run
# alone.
LOG="$SUITE_TMP/gate.log"
if ! (cd "$HERE" && "$GO" test ./chief/ -count=1 -v -timeout 10m \
    -run '^(TestWarmListRequestsReadNoUnchangedRunRows|TestWarmServeOfAnUntitledTerminalRunReadsNothing)$') \
    > "$LOG" 2>&1; then
  echo "FAIL: the read-count gate refused the read path; tail of its log:" >&2
  tail -n 40 "$LOG" >&2
  echo "FAIL: bash control-plane/test-read-count-gate.sh" >&2
  exit 1
fi

for name in TestWarmListRequestsReadNoUnchangedRunRows \
    TestWarmServeOfAnUntitledTerminalRunReadsNothing; do
  if ! grep -q -- "--- PASS: $name" "$LOG"; then
    echo "FAIL: $name did not run and pass" >&2
    tail -n 20 "$LOG" >&2
    echo "FAIL: bash control-plane/test-read-count-gate.sh" >&2
    exit 1
  fi
done

if ! grep -q 'warm request 0 (/runs) decoded 0 journal rows' "$LOG"; then
  echo "FAIL: no warm /v1/runs request reported 0 decoded journal rows:" >&2
  grep 'decoded .* journal rows' "$LOG" >&2 || tail -n 20 "$LOG" >&2
  echo "FAIL: bash control-plane/test-read-count-gate.sh" >&2
  exit 1
fi

grep 'decoded .* journal rows' "$LOG"
echo "PASS: warm GET /v1/runs and GET /v1/halts decoded 0 journal rows, including the" \
  "untitled terminal run whose title row the journal refuses, and the request after" \
  "one appended row read only that run's row (SPEC-055 AC4)"
