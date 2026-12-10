#!/usr/bin/env bash
# lanes-test.sh — the one-command replay of the conformance lanes (SPEC-049
# M6; the AC6 Verify entry). Runs the three lanes in order from the repo root
# and stops at the first failure with that lane's exit code.
#
# The lanes own their own gates: each fails closed when the pinned image
# chief-conformance:cdt-714 is absent, and each runs the pre-flight probe
# (probe-docker.sh, SPEC-049 M4) before its container wave. This script adds
# no checks of its own — the lane output is the evidence.
#
# Usage: bash control-plane/cmd/chiefd/web/conformance/lanes-test.sh
# Exit: 0 = all three lanes passed; otherwise the first failing lane's code.
# The walk lane builds the Go binaries, so it needs the toolchain and a
# working docker daemon; the first two lanes need only docker.
set -uo pipefail

PROG="lanes-test.sh"
HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)

ROOT=$(CDPATH= cd -- "$HERE/../../../../.." 2>/dev/null && pwd) || ROOT=""
if [ -z "$ROOT" ]; then
  echo "$PROG: cannot resolve the repo root from $HERE" >&2
  exit 1
fi
if ! cd "$ROOT"; then
  echo "$PROG: cannot enter the repo root $ROOT" >&2
  exit 1
fi

LANES=(
  "control-plane/cmd/chiefd/web/conformance/check-geometry.sh"
  "control-plane/cmd/chiefd/web/conformance/stream/test.sh"
  "control-plane/cmd/chiefd/web/conformance/stream/live/walk.sh"
)

for lane in "${LANES[@]}"; do
  echo "lanes: $lane"
  bash "$lane"
  rc=$?
  if [ "$rc" -ne 0 ]; then
    echo "$PROG: FAIL — $lane exited $rc (later lanes did not run)" >&2
    exit "$rc"
  fi
done

echo "$PROG: PASS — geometry lane, stream test, live walk"
exit 0
