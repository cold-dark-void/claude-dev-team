#!/usr/bin/env bash
# control-plane test suite runner (CDT-656): the one script the ship gate's
# M14(g) Verify grammar admits for the Go lane — SPEC-044's Version History
# records that the 14 per-file Verify lines were dropped because no suite
# script covered the Go lane, and names `control-plane/test.sh` as the
# follow-up that restores the binding.
#
# The Chief UI's shell lanes (CDT-867, CDT-868, CDT-869, CDT-870, CDT-871,
# CDT-872) join the suite here, so one command runs the Go pins and the
# acceptance lanes that read the shipped markup, CSS, and app.js, stage the page
# in the sanctioned container, and measure the renders.
#
# Usage: bash control-plane/test.sh [go test flags]   # from the repo root (or anywhere)
# Extra flags go to go test, so `-race` and `-count=N` proofs reach the lane
# (CDT-808 AC2).
#
# Env: CHIEF_GO=0 skips the Go lane; CHIEF_SHELL_* / CHIEF_RUNS_* / CHIEF_RT_* /
# CHIEF_RD_* / CHIEF_NN_* reach the lanes unchanged (see each lane's header for
# its flags).
# Exit: 0 only when every lane that ran reported no failure.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB="$HERE/cmd/chiefd/web"
LANES=("$WEB/test-chief-shell.sh" "$WEB/test-chief-runs.sh"
       "$WEB/test-chief-run-ticket.sh" "$WEB/test-chief-run-detail.sh"
       "$WEB/test-chief-needs.sh" "$WEB/test-chief-chat-today.sh"
       "$WEB/test-chief-design-system.sh" "$WEB/test-chief-live-data.sh"
       "$WEB/test-chief-live-recovery.sh")

STATUS=0

if [ "${CHIEF_GO:-1}" = "1" ]; then
  echo "== go test ./... -count=1 $*"
  ( cd "$HERE" && go test ./... -count=1 "$@" ) || STATUS=1
fi

for LANE in "${LANES[@]}"; do
  echo "== lane: ${LANE#"$HERE/"}"
  bash "$LANE" || STATUS=1
done

exit "$STATUS"
