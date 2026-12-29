#!/usr/bin/env bash
# CDT-862 — six self-driving chiefd acceptance scenarios (SPEC-071).
# Run with: bash control-plane/test-cdt862-acceptance.sh
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
PLANE="$HERE"
ROOT=$(CDPATH= cd -- "$HERE/.." && pwd)
# shellcheck source=suite-env.sh
. "$HERE/suite-env.sh"
# shellcheck source=suite-go-rows.sh
. "$HERE/suite-go-rows.sh"

suite_env_prepare cdt862-acceptance
suite_rows_init cdt862-acceptance
ROWFMT='%-4s %-58s %-30s %s\n'

# The common git dir names the main record root in a worktree; in a plain
# checkout it names the repository itself. The suite root is always separate.
_gc=$(git -C "$ROOT" rev-parse --git-common-dir 2>/dev/null || true)
LIVE_ROOT="$ROOT"
if [ -n "$_gc" ]; then
  case "$_gc" in
    /*) ;;
    *) _gc="$ROOT/$_gc" ;;
  esac
  LIVE_ROOT=$(CDPATH= cd -- "$(dirname -- "$_gc")" && pwd)
fi

suite_iso_temp_row "the lane record root is a temp tree"
suite_iso_outside_row "$LIVE_ROOT" "the lane record root is outside the live root"
suite_iso_outside_row "$ROOT" "the lane record root is outside the repository root"

gorun AC1 cmd/chiefd "hard reboot takes over and completes once" 'TestCdt862HardReboot' 180s
gorun AC1 cmd/chiefd "idle turn gets the exact nudge and continues" 'TestCdt862IdleTurn' 180s
gorun AC1 cmd/chiefd "ghost slot releases and asks once" 'TestCdt862GhostSlot' 180s
gorun AC1 cmd/chiefd "halted slot admits the waiter" 'TestCdt862HaltedSlot' 180s
gorun AC1 cmd/chiefd "model outage waits and resumes on GET probes" 'TestCdt862ModelOutage' 180s
gorun AC1 cmd/chiefd "finished workflow closes and releases" 'TestCdt862FinishedRun' 180s

echo "cdt862-acceptance: $PASS pass, $FAILS fail"
[ "$FAILS" -eq 0 ] || exit 1
exit 0
