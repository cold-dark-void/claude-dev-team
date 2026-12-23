#!/usr/bin/env bash
# CDT-906 — the post-release watch's tag namespace and its visible report
# (SPEC-063 § "### CDT-906", AC1, AC2, AC3).
#
# The one command the spec's Verify grammar admits for these proofs. It runs the
# Go proofs over a real git pair — a bare origin and a default-config clone of it
# — with the release pushed by `git push origin master` plus
# `git push origin v<X.Y.Z>`, so the tag namespace the node's default git config
# leaves behind (refs/tags/, never refs/remotes/origin/tags/) is the namespace
# the reads run on. Every fixture writes into its own temp tree.
#
#   bash control-plane/test-cdt906-releasewatch.sh
#
# Exit: 0 = every row PASS; 1 = a row FAILed; 2 = the lane cannot run its own
# tools; 77 = no go toolchain and the Go proofs cannot run (the shared suite-env
# skip).
#
# The row ledger, the go-test runner, and the isolated record root are the shared
# ones (suite-env.sh + suite-go-rows.sh, CDT-846/SPEC-055 AC6): every selector
# must report `--- PASS:` for each proof it names.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
PLANE="$HERE"
# shellcheck source=suite-env.sh
. "$HERE/suite-env.sh"
# shellcheck source=suite-go-rows.sh
. "$HERE/suite-go-rows.sh"

ROWFMT='%-4s %-56s %-26s %s\n'

suite_env_prepare cdt906-releasewatch
suite_rows_init cdt906-releasewatch
case "$DEVTEAM_MROOT" in
  "$SUITE_TMP"/*) row ISO "the lane's record root is a temp tree, not the live root" "" PASS ;;
  *) row ISO "the lane's record root is a temp tree, not the live root" \
    "$DEVTEAM_MROOT is outside $SUITE_TMP" FAIL ;;
esac

if [ -z "$GO" ]; then
  echo "cdt906-releasewatch: no go toolchain on PATH" >&2
  exit 77
fi

# AC1: a release pushed with default git config from a real clone is detected —
# refs/tags/vX.Y.Z peeled to the origin/master commit, with the clone's
# refs/remotes/origin/tags/ namespace asserted empty and no fetch refspec added.
# The pre-fix read reported no release on exactly this fixture.
gorun AC1 chief "the pushed local tag resolves to the release" \
  'TestThePostReleaseWatchDetectsThePushedLocalTag' 120s
# AC1/AC2: every arm that resolves no release reports its own reason — no
# version-bearing commit on refs/remotes/origin/master, no refs/tags/vX.Y.Z, the
# tag commit off origin/master, an unreadable git read — and runs no leg.
gorun AC1 chief "each no-release arm reports its own reason and runs no leg" \
  'TestThePostReleaseWatchNamesWhyItFoundNoRelease' 180s
# AC2: GET /v1/version serves the last pass under release_watch — the honest
# no-pass reading, the found release with its SHA and stamp, and a failed pass
# with its error.
gorun AC2 chief "/v1/version serves the last watch pass (release_watch)" \
  'TestTheVersionEndpointServesTheLastReleaseWatchPass' 120s
# AC2: the Chief UI renders the report in plain words on the footer line.
gorun AC2 cmd/chiefd "the Chief page words the last watch pass" \
  'TestTheChiefPageRendersTheReleaseWatchReport' 120s
# AC3: the shipped close reads the same lookup — the tag commit equal to the
# origin/master commit naming the ticket — and names the local tag ref.
gorun AC3 chief "the shipped close reads the local tag commit" \
  'TestTheShippedCloseReadsTheLocalTagCommit' 120s
# AC3: a tag on another commit, and no tag at all, complete nothing.
gorun AC3 chief "a tag off the release commit completes nothing" \
  'TestTheShippedCloseRefusesATagOffTheReleaseCommit' 120s
# The fixture's own law: the close reads a real clone whose remote-tracking tag
# namespace is empty and whose local tag namespace carries the release.
gorun AC3 chief "the close fixture is a default-config clone" \
  'TestTheShippedCloseRepoIsTheRecordRoot' 120s
# The migrated fixtures stay green on refs/tags: the watch episode (CDT-861 AC1)
# and the finished close (SPEC-044 ### CDT-859 AC3).
gorun AC1 chief "the CDT-861 episode pins pass on the local tag" \
  'TestThePostReleaseWatchOpensOneEpisodePerReleaseSHA|TestThePostReleaseWatchRunsNothingWithNoReleaseTag' \
  180s
gorun AC3 chief "the CDT-859 finished-close pins pass on the local tag" \
  'TestIdleTurnClosesAShippedRun|TestIdleTurnFinishedGuardsCloseNothing' 180s

echo "cdt906-releasewatch: $PASS pass, $FAILS fail"
[ "$FAILS" -eq 0 ] || exit 1
exit 0
