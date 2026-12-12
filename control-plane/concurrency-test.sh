#!/usr/bin/env bash
# control-plane concurrency proof (CDT-810, SPEC-051 AC1/AC2/AC3): run two
# control-plane/test.sh processes at once — the shape two M14 worktrees
# produce — and require both to exit 0, then require no devteam-run-live-
# container left in docker ps -a. Live-test contention must no longer turn a
# clean diff UNVERIFIED and halt BC7.
#
# Usage: bash control-plane/concurrency-test.sh   # from the repo root (or anywhere)
# Exit: 0 the proof passed; 1 a run failed or a live test container leaked;
#       77 Docker is unreachable — the live tests' own skip rule, so the
#       G-02 CI lane (no socket) reports a skip, not a failure.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
SUITE="$HERE/test.sh"

DOCKER_BIN=$(command -v docker || true)
if [ -z "$DOCKER_BIN" ]; then
  echo "SKIP: docker CLI not on PATH"
  exit 77
fi
if ! "$DOCKER_BIN" info --format ok >/dev/null 2>&1; then
  echo "SKIP: docker daemon unreachable"
  exit 77
fi

OUT=$(mktemp -d)
trap 'rm -rf "$OUT"' EXIT

"$SUITE" > "$OUT/a.log" 2>&1 &
pid_a=$!
"$SUITE" > "$OUT/b.log" 2>&1 &
pid_b=$!

rc_a=0
wait "$pid_a" || rc_a=$?
rc_b=0
wait "$pid_b" || rc_b=$?

# report_tail <label> <log> — name the failed run and show why.
report_tail() {
  echo "FAIL: the $1 suite run exited non-zero; tail of its log:" >&2
  tail -n 30 "$OUT/$2" >&2
}
[ "$rc_a" -eq 0 ] || report_tail first a.log
[ "$rc_b" -eq 0 ] || report_tail second b.log
if [ "$rc_a" -ne 0 ] || [ "$rc_b" -ne 0 ]; then
  echo "FAIL: concurrent runs exited $rc_a and $rc_b, want both 0" >&2
  exit 1
fi

# The residue check needs docker's own reading: a docker ps that cannot run
# must fail the proof, never read as a clean sweep.
if ! names=$("$DOCKER_BIN" ps -a --format '{{.Names}}' 2> "$OUT/ps.err"); then
  echo "FAIL: cannot read docker ps -a: $(cat "$OUT/ps.err")" >&2
  exit 1
fi
leftover=$(printf '%s\n' "$names" | grep '^devteam-run-live-' || true)
if [ -n "$leftover" ]; then
  echo "FAIL: live test containers left in docker ps -a:" >&2
  printf '%s\n' "$leftover" >&2
  exit 1
fi

echo "PASS: two concurrent control-plane/test.sh runs exited 0; no devteam-run-live- container left"
