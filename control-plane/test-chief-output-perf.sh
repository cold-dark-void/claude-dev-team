#!/usr/bin/env bash
# CDT-961 output timestamp incremental-read and incident-shape performance gate.
# The Go proofs own their temp homes and httptest servers; this driver only
# supplies the shared isolated record root and requires every named proof.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$HERE/suite-env.sh"
suite_env_prepare cdt961-output-perf

LOG="$SUITE_TMP/output-perf.log"
(cd "$HERE" && "$GO" test ./chief/ -count=1 -v -timeout 10m \
  -run 'TestCdt961|TestGrokOutput' \
  -bench 'BenchmarkCdt961IncidentShape' -benchtime=1x) >"$LOG" 2>&1
rc=$?
status=0
if [ "$rc" -ne 0 ]; then
  status=1
fi
for name in \
  TestCdt961IncrementalFullScanParity \
  TestCdt961IncrementalLargeFileParity \
  TestCdt961OutputRequestReadsLessThanOneMegabyte \
  TestCdt961IndexedCorrelationVisitsOnce \
  TestCdt961P95BoundRejectsOverBudget \
  TestCdt961IncidentShapeP95 \
  TestGrokOutputTailUsesRecordedUpdateTimestamp \
  TestGrokOutputStreamUsesRecordedUpdateTimestamp \
  TestGrokOutputLinesWithoutRecordedUpdatesDoNotInventTimestamp; do
  if ! grep -q -- "--- PASS: $name" "$LOG"; then
    echo "FAIL: $name did not pass" >&2
    status=1
  fi
done
if ! grep -q -- 'BenchmarkCdt961IncidentShape' "$LOG"; then
  echo "FAIL: BenchmarkCdt961IncidentShape did not run" >&2
  status=1
fi
if [ "$status" -ne 0 ]; then
  tail -n 80 "$LOG" >&2
  echo "FAIL: bash control-plane/test-chief-output-perf.sh" >&2
  exit 1
fi

echo "PASS: CDT-961 incremental reads, indexed correlation, byte bound, incident p95, and existing Grok timestamps"
