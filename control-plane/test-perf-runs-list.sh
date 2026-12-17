#!/usr/bin/env bash
# control-plane runs-list perf harness (CDT-846, SPEC-055 AC1/AC2/AC3/AC6):
# the list read path served over a generated journal of the 2026-12-16
# incident shape — 92 runs, about 212,000 events, three runs of 15,000–23,000
# events, run_progress-heavy, 4 active runs, 8 open /v1/stream clients, and 4
# simulated progress writers at the incident's ~2.2 rows/s.
#
# The four proofs are Go tests (they own the harness: a temp DEVTEAM_MROOT,
# a generated journal, an ephemeral loopback port). This script supplies the
# isolated environment, runs them, and requires every named test to pass:
# AC1 warm GET /v1/runs, AC2 warm GET /v1/halts (answer equal to the full halt
# fold), AC3 idle CPU with the writers running, AC6 parity with the full fold
# and the freshness bound of one serve. Time checks are lenient and CPU is
# measured, so a loaded CI runner reads slow and still passes; the 0.5 s live
# target is the driver's post-deploy reading (AC1).
#
# Isolation (AC6, S49): the journal is generated under mktemp -d, the record
# root is that temp tree, and the serving port is the test's own ephemeral
# loopback port. The live record root and the live chiefd on :8090 are never
# touched, and nothing under this directory survives the run.
#
# Usage: bash control-plane/test-perf-runs-list.sh   # from the repo root (or anywhere)
# Exit: 0 every proof passed; 1 a proof failed; 77 go is absent (skip).
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
# The shared preamble: the go skip, the mktemp -d record root, and the journal
# path under it (SPEC-055 AC6).
. "$HERE/suite-env.sh"
suite_env_prepare cdt846-perf

TESTS='^(TestRunsListServesTheGeneratedJournalInsideTheBound|TestHaltsServesTheGeneratedJournalInsideTheBound|TestIdleCPUWithFourProgressWritersStaysUnderTheBound|TestCachedListReadsMatchTheFullFold)$'

LOG="$SUITE_TMP/perf.log"
status=0
if ! (cd "$HERE" && "$GO" test ./chief/ -count=1 -v -timeout 30m -run "$TESTS") \
    > "$LOG" 2>&1; then
  status=1
fi

# Every named proof must report its own PASS: a pattern that matches nothing
# is a failure, never a silent green.
for name in TestRunsListServesTheGeneratedJournalInsideTheBound \
    TestHaltsServesTheGeneratedJournalInsideTheBound \
    TestIdleCPUWithFourProgressWritersStaysUnderTheBound \
    TestCachedListReadsMatchTheFullFold; do
  if grep -q -- "--- PASS: $name" "$LOG"; then
    # The proof's own block: its measurements and its PASS line.
    awk -v n="$name" '$1 == "===" && $2 == "RUN" && $3 == n { p = 1 }
      p { print }
      p && $1 == "---" && $2 == "PASS:" && $3 == n { exit }' "$LOG"
  else
    echo "FAIL: $name did not pass" >&2
    status=1
  fi
done

if [ "$status" -ne 0 ]; then
  echo "FAIL: the runs-list perf harness; tail of its log:" >&2
  tail -n 40 "$LOG" >&2
  echo "FAIL: bash control-plane/test-perf-runs-list.sh" >&2
  exit 1
fi

echo "PASS: the generated-journal list read is served inside the bound, the halts and" \
  "detail answers equal the full fold, and idle CPU with 4 progress writers stays" \
  "under the bound (SPEC-055 AC1/AC2/AC3/AC6)"
