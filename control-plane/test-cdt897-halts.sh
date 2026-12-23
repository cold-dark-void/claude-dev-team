#!/usr/bin/env bash
# CDT-897 — the chiefd halts read model and the bounded page lane
# (SPEC-062 § "### CDT-897", AC1, AC2, AC3, AC4).
#
# The one command the spec's Verify grammar admits for these proofs. It runs the
# Go proofs over the incident-shape journal (54 halts, one active run, 60 runs —
# the 2026-12-22 incident shape, or a read-only copy named by CDT897_RUN_DB) on
# the read-cost harness: its own temp record root, its own journal, an ephemeral
# loopback port — never the live journal, :8090, or a committed artifact.
#
#   bash control-plane/test-cdt897-halts.sh
#
# Env:
#   CDT897_GO=0     skip the Go block (the isolation rows still print)
#   CDT897_RUN_DB   an absolute path to a read-only copy of a journal to prove
#                   against. Unset (the default, CI, this repo) the harness
#                   generates the incident shape — AC1 names this.
#
# Exit: 0 = every row PASS; 1 = a row FAILed; 2 = the lane cannot run its own
# tools (no temp root); 77 = no go toolchain and the Go proofs cannot run (the
# shared suite-env skip). A read-only journal copy named by CDT897_RUN_DB is
# copied into the harness's own root and the source is never written.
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

RUNGO=${CDT897_GO:-1}
if [ "$RUNGO" != "1" ]; then
  SUITE_GO_OPTIONAL=1
fi

# The named journal copy rides the harness's env; the Go harness copies it into
# its own root and never writes the source. Unset, the harness generates the
# incident shape.
if [ -n "${CDT897_RUN_DB:-}" ]; then
  case "$CDT897_RUN_DB" in
    /*) ;;
    *) echo "cdt897-halts: CDT897_RUN_DB must be an absolute path: $CDT897_RUN_DB" >&2; exit 2 ;;
  esac
  if [ ! -f "$CDT897_RUN_DB" ]; then
    echo "cdt897-halts: CDT897_RUN_DB names no file: $CDT897_RUN_DB" >&2
    exit 2
  fi
  export CDT897_RUN_DB
fi

# The lane's own record root: mktemp -d honoring $TMPDIR, the journal path under
# it, and the whole tree removed on exit. The live record root is out of reach by
# construction (S49).
suite_env_prepare cdt897-halts
suite_rows_init cdt897-halts
case "$DEVTEAM_MROOT" in
  "$SUITE_TMP"/*) row ISO "the lane's record root is a temp tree, not the live root" "" PASS ;;
  *) row ISO "the lane's record root is a temp tree, not the live root" \
    "$DEVTEAM_MROOT is outside $SUITE_TMP" FAIL ;;
esac

# The lane binds an ephemeral loopback port and never the live chiefd's :8090.
# The Go proofs serve on httptest's own ephemeral port; this row proves the lane
# can bind one at all and names the port it took. python3 first, the go
# toolchain the lane already needs as the fallback.
PORT=$(python3 - <<'PY' 2>/dev/null || true
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
)
if [ -z "$PORT" ] && [ -n "$GO" ]; then
  probe="$SUITE_TMP/port.go"
  cat >"$probe" <<'GO' || true
package main

import (
	"fmt"
	"net"
)

func main() {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return
	}
	fmt.Println(ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()
}
GO
  PORT=$(cd "$SUITE_TMP" && "$GO" run port.go 2>/dev/null || true)
fi
if [ -n "$PORT" ] && [ "$PORT" != "8090" ]; then
  row ISO "an ephemeral loopback port binds ($PORT); :8090 stays the live chief's" "" PASS
else
  row ISO "an ephemeral loopback port binds; :8090 stays the live chief's" \
    "no ephemeral port" FAIL
fi

if [ "$RUNGO" = "1" ]; then
  if [ -z "$GO" ]; then
    echo "cdt897-halts: no go toolchain on PATH" >&2
    exit 77
  fi
  # AC1 + AC2: a warm GET /v1/halts decodes 0 journal rows and reads 0
  # page-record bytes of a seeded record, and answers every row and field —
  # both `Notified` arms — equal to the full fold.
  gorun AC1 chief "warm /v1/halts reads 0 rows + 0 record bytes = the full fold" \
    'TestCDT897WarmHaltsServeReadsNothing' 180s
  # AC1: the nearest-rank p95 of 20 warm requests is under 200 ms for /v1/halts
  # and /v1/runs, on the rank helper the proof pins.
  gorun AC1 chief "/v1/halts + /v1/runs p95 under 200ms (nearest rank)" \
    'TestCDT897WarmReadP95Under200ms|TestP95IsTheNearestRank' 300s
  # AC2: a new halt row and a delivered outcome stand in the very next serve —
  # the commit hook and the page append carry them, no request rebuilds.
  gorun AC2 chief "a new halt + a delivered outcome stand in the next serve" \
    'TestCDT897HaltAndDeliveredStandInTheNextServe' 180s
  # AC2: the record is tailed from its last-read offset — only appended bytes
  # parse after EOF, and a shrunk record is read again from offset 0.
  gorun AC2 chief "the page-record tail is incremental; a truncation re-reads from 0" \
    'TestCDT897PageRecordReadIsIncremental' 120s
  # AC2: the tail rolls over the record's FIRST append too — the pair that
  # creates the record is measured from offset 0, so the next serve reads none.
  gorun AC2 chief "the record's first append rolls the model (0 bytes next serve)" \
    'TestCDT897FirstPageRecordAppendRollsTheModel' 120s
  # AC2: a journal append from outside the serving engine moves the board past
  # the halt memo's own cursor, and the memo is dropped — never a stale halt set.
  gorun AC2 chief "an outside append past the memo's board cursor re-folds the halts" \
    'TestCDT897HaltMemoDropsOnAnExternalAppend' 180s
  # AC3: a full Watch pass (every scan) and the supervisor's poll loop over an
  # unchanged journal decode 0 rows, read 0 record bytes, and call neither
  # AllEvents nor a per-run full event read.
  gorun AC3 chief "full watch pass + supervisor poll ticks read 0 rows / 0 bytes" \
    'TestCDT897WatchPassAndPollTickReadNothing' 180s
  # AC4: 54 undelivered halts and a failing channel over 55 s of 12 watch ticks:
  # each halt pages once, the record grows by at most two lines per halt, and no
  # halt is retried before the 60 s bound.
  gorun AC4 chief "bounded page retry: one page per halt in 55s, ≤2 record lines" \
    'TestCDT897PageRetryIsBounded' 180s
  # AC4 (the existing behaviour, kept): a failed page re-pages on the cadence and
  # a delivered page never re-pages, across a restart too.
  gorun AC4 chief "failed page retries on the cadence / restart carries the cadence" \
    'TestFailedPageRepPagesUntilDelivered|TestFailedPageRepPagesAcrossARestart|TestAPIHaltsReportHonestNotified|TestStalledHaltAnsweredAfterTheIntentIsSuppressed' \
    180s
  # AC5 support: --cpuprofile captures a pprof CPU profile of the running
  # process, is off by default, and a chief started with no flag writes no file;
  # the API surface is unchanged.
  gorun AC5 cmd/chiefd "--cpuprofile captures the process / off by default / no-flag writes none" \
    'TestCPUProfileFlagCapturesTheRunningProcess|TestCPUProfileFlagWritesNothingByDefault|TestCPUProfileFlagDefaultsOff' 120s
fi

echo "cdt897-halts: $PASS pass, $FAILS fail"
[ "$FAILS" -eq 0 ] || exit 1
exit 0
