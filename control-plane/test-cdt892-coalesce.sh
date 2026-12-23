#!/usr/bin/env bash
# CDT-892 — the journal coalescing lane (SPEC-062 § "### CDT-892", AC3).
#
# The one command the spec's Verify grammar admits for the coalescing proofs.
# It runs the agent-side cadence proofs (the injected clock's row counts, the
# unchanged lease beat, the quiet/active flip, the published-stamp window) and
# the chief-side reading-parity proof (the Stalled / quiet / no-progress reading
# fires at the same injected-clock instants as the pre-fix journal-driven
# reading). No wall-clock assertion the runner cannot honor: every proof runs
# an injected clock.
#
#   bash control-plane/test-cdt892-coalesce.sh
#
# Env:
#   CDT892_GO=0   skip the Go block (the proofs cannot run without go)
#
# Exit: 0 = every row PASS; 1 = a row FAILed; 2 = the lane cannot run its own
# tools (no go).
#
# The row ledger and the go-test runner are the shared ones (suite-go-rows.sh,
# CDT-846/SPEC-055 AC6); every selector must report `--- PASS:` for each proof it
# names.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
PLANE="$HERE"
# shellcheck source=suite-go-rows.sh
. "$HERE/suite-go-rows.sh"

RUNGO=${CDT892_GO:-1}
ROWFMT='%-4s %-58s %-18s %s\n'
suite_rows_init cdt892-coalesce

GO=$(command -v go || true)
if [ -z "$GO" ]; then
  die "no go toolchain on PATH"
fi
if [ "$RUNGO" = "1" ]; then
  # AC3, the agent side: the cadence bounds, the row-due rule, the coalesced
  # progress and heartbeat row counts over an injected clock, the lease beat
  # kept past the coalesced rows, and the published-stamp window.
  gorun AC3 agent "cadence bounds / row-due rule" \
    'TestCDT892CadenceBounds|TestCDT892LiveRunRowCadence' 60s
  gorun AC3 agent "coalesced run_progress row count over an injected clock" \
    'TestCDT892JournalProgressCoalesces' 60s
  # Round 2 (the same-second stamp): the capture is second-precise while the
  # poll runs every 100 ms, so a repeated stamp must not flip the reading.
  gorun AC3 agent "second-precise stamp cadence + real flip interrupt" \
    'TestCDT892SecondPrecisionStampsKeepTheCadence|TestCDT892RealFlipInterruptsTheCadence' 60s
  gorun AC3 agent "coalesced heartbeat row count + lease beat kept past the rows" \
    'TestCDT892BeatRunKeepsLeaseCoalescesHeartbeat' 60s
  gorun AC3 agent "published in-memory stamps are what a reading judges" \
    'TestCDT892PublishedStampsTrackTheReading' 60s
  gorun AC3 agent "existing journal rows are neither deleted nor rewritten" \
    'TestCDT892CoalescingLeavesExistingRowsUntouched' 120s
  # AC3, the chief side: the coalesced rows plus the live overlay keep the
  # Stalled / quiet / no-progress reading at the same injected-clock instant.
  gorun AC3 chief "coalesced rows keep the quiet reading's firing instant" \
    'TestCDT892CoalescedRowsKeepTheQuietReadingInstant' 60s
  gorun AC3 chief "Stalled fires at one instant through Machine.Watchdog + stallGate" \
    'TestCDT892StalledReadingKeepsItsInstantThroughTheWatchdog' 120s
  gorun AC3 chief "quiet + NoProgress fire at one instant on the served readings" \
    'TestCDT892QuietAndNoProgressFlagsKeepTheirInstant' 120s
  gorun AC3 chief "CDT-888 failed-correction clearing fires at one instant (board + route)" \
    'TestCDT892FailedCorrectionClearsAtOneInstantOnBothShapes' 120s
  gorun AC3 chief "CDT-859 idle_turn fires at one instant on both shapes" \
    'TestCDT892IdleTurnFiresAtOneInstantOnBothShapes' 120s
  gorun AC3 chief "the Chief's liveOverlay serves the in-memory pair" \
    'TestCDT892ChiefLiveOverlayServesTheMemoryPair' 60s
fi

echo "cdt892-coalesce: $PASS pass, $FAILS fail"
[ "$FAILS" -eq 0 ] || exit 1
exit 0
