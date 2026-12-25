#!/usr/bin/env bash
# CDT-914 — post-release episodes reach a terminal state and Chief labels them.
# The lane uses the shared isolated record root and the shared Go row runner.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
PLANE="$HERE"
# shellcheck source=suite-env.sh
. "$HERE/suite-env.sh"
# shellcheck source=suite-go-rows.sh
. "$HERE/suite-go-rows.sh"

ROWFMT='%-4s %-56s %-26s %s\n'
suite_env_prepare cdt914-release-terminal
suite_rows_init cdt914-release-terminal
case "$DEVTEAM_MROOT" in
  "$SUITE_TMP"/*) row ISO "the lane uses an isolated record root" "" PASS ;;
  *) row ISO "the lane uses an isolated record root" "$DEVTEAM_MROOT" FAIL ;;
esac

gorun AC1 chief "supersede closes once and later releases write no row" \
  'TestCDT914SupersedeClosesEpisodeOnce' 180s
gorun AC1 chief "a clear record still takes the newer supersede row" \
  'TestCDT914SupersedeClosesClearEpisode' 180s
gorun AC1 chief "a newer supersede clears a questioned clear record" \
  'TestCDT914SupersedeOverridesClearQuestion' 180s
gorun AC2 chief "clear closes in one lifecycle transaction with complete outcome" \
  'TestCDT914ClearClosesInOneLifecycleTransaction' 180s
gorun AC3 chief "startup repair is idempotent and skips active or questioned episodes" \
  'TestCDT914StartupRepairIsIdempotentAndSkipsActive' 180s
gorun AC4 chief "terminal watch and deploy passes write no later row" \
  'TestCDT914TerminalPassWritesNoLaterRow' 180s
gorun AC5 chief "the closed journal kind set and schema version remain unchanged" \
  'TestThePostReleaseStepsRideTheClosedKindSetAndNoLinearClient' 180s
gorun AC6,AC7 cmd/chiefd "release labels, Runs bands, and Today exclusions" \
  'TestCDT914ReleaseRowsUseReleaseLabelsAndExcludeToday' 180s
gorun AC7 cmd/chiefd "genuine needs-operator release rows stay in Needs you" \
  'TestCDT914SummaryNeedsKeepsGenuineReleaseEpisodes' 180s

echo "cdt914-release-terminal: $PASS pass, $FAILS fail"
[ "$FAILS" -eq 0 ] || exit 1
exit 0
