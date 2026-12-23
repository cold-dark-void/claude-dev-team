#!/usr/bin/env bash
# CDT-892 — the chiefd read-model lane (SPEC-062 § "### CDT-892", AC1, AC2,
# AC4, AC5).
#
# The one command the spec's Verify grammar admits for the read-model proofs.
# It runs the Go proofs over the incident-shape journal (the read-cost harness:
# its own temp record root, its own journal, an ephemeral loopback port — never
# the live journal, :8090, or a committed artifact), and checks the snapshot
# store's record-ownership row.
#
#   bash control-plane/test-cdt892-read-model.sh
#
# Env:
#   CDT892_GO=0     skip the Go block (the proofs cannot run without go)
#   CDT892_RUN_DB   an absolute path to a read-only copy of a journal to prove
#                   against. Unset (the default, CI, this repo) the harness
#                   generates the incident shape — AC1 names this.
#
# Exit: 0 = every row PASS; 1 = a row FAILed; 2 = the lane cannot run its own
# tools; 77 = no go toolchain and the Go proofs cannot run (the shared suite-env
# skip). A read-only journal copy named by CDT892_RUN_DB is opened read-only and
# never written.
#
# The row ledger, the go-test runner, and the isolated record root are the shared
# ones (suite-env.sh + suite-go-rows.sh, CDT-846/SPEC-055 AC6); every selector
# must report `--- PASS:` for each proof it names.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
PLANE="$HERE"
DOC="$HERE/../docs/internal/control-plane/record-ownership.md"
# shellcheck source=suite-env.sh
. "$HERE/suite-env.sh"
# shellcheck source=suite-go-rows.sh
. "$HERE/suite-go-rows.sh"

RUNGO=${CDT892_GO:-1}
if [ "$RUNGO" != "1" ]; then
  SUITE_GO_OPTIONAL=1
fi

# The named journal copy rides the harness's env; the Go harness opens it
# read-only. Unset, the harness generates the incident shape.
if [ -n "${CDT892_RUN_DB:-}" ]; then
  if [ ! -f "$CDT892_RUN_DB" ]; then
    echo "cdt892-read-model: CDT892_RUN_DB names no file: $CDT892_RUN_DB" >&2
    exit 2
  fi
  export CDT892_RUN_DB
fi

suite_env_prepare cdt892-read-model
suite_rows_init cdt892-read-model

if [ "$RUNGO" = "1" ]; then
  if [ -z "$GO" ]; then
    echo "cdt892-read-model: no go toolchain on PATH" >&2
    exit 77
  fi
  # AC4: the warm serve decodes 0 rows; the commit hook carries freshness; the
  # ack memo invalidates; a regressed seq resets; the served answers equal the
  # full fold.
  gorun AC4 chief "warm serve reads 0 rows / commit-hook freshness / memo invalidation / \
regressed-seq reset / full-fold equality" \
    'TestCDT892WarmServesReadNoRows|TestCDT892CommitHookCarriesFreshness|TestCDT892AckMemoInvalidatesOnRecordChange|TestCDT892RegressedSeqResetsTheModel|TestCDT892ServedAnswersEqualTheFullFold' \
    120s
  # AC4: a watch pass over the warm model decodes no journal row — every scan
  # (idle turns, runners, takeover, card provenance, the idle-turn ladder,
  # handshakes, model outage, turn errors, halts, checks) is counted on its own,
  # and so is one supervisor poll tick.
  gorun AC4 chief "watch/takeover/ladder scans + supervisor poll tick read 0 rows" \
    'TestCDT892WatchScansReadNoRows|TestCDT892SupervisorPollTickReadsNoRows' 180s
  # AC4 (round 2): the per-run cache folds a commit only when the batch's rows
  # continue the cached state — a run that grew rows from another writer drops
  # and refolds the whole journal; an in-order commit keeps the cheap serve.
  gorun AC4 journal "the run-state cache drops a gapped fold, keeps an in-order one" \
    'TestCDT892CacheCommitDropsAGappedRunState' 60s
  # AC1: the p95 of 20 warm requests is under 200 ms for /v1/runs, /v1/halts,
  # and /v1/runs/{id}.
  gorun AC1 chief "/v1/runs + /v1/halts + /v1/runs/{id} p95 under 200ms" \
    'TestCDT892WarmReadP95Under200ms|TestP95IsTheNearestRank' 180s
  # AC2: idle CPU with 3 resident supervisors + the watch pass, 5s window.
  gorun AC2 chief "idle CPU under 0.10 core with 3 resident supervisors" \
    'TestCDT892IdleCPUWithResidentSupervisors' 120s
  # AC5: the terminal-run snapshot store — fresh chief 0 rows, corrupt/missing
  # rebuild, no journal row written.
  gorun AC5 chief "terminal snapshot: 0-row cold serve / rebuild / no journal write" \
    'TestCDT892FreshChiefServesCompactedRunWithNoRows|TestCDT892CorruptSnapshotRebuildsFromFold|TestCDT892MissingSnapshotRebuildsFromFold|TestCDT892SnapshotWritesNoJournalRows' \
    120s
fi

# AC5: the snapshot store is recorded as record-ownership row 17, control-plane
# owned, derived-rebuild, under the readmodel path.
if [ -f "$DOC" ] && grep -q '^| 17 |' "$DOC" \
  && grep -q '\.claude/runs/chief/readmodel' "$DOC" \
  && grep -Fq 'derived-rebuild' "$DOC"; then
  row AC5 "record-ownership row 17 (readmodel, derived-rebuild)" "" PASS
else
  row AC5 "record-ownership row 17 (readmodel, derived-rebuild)" "row 17 absent" FAIL
fi

echo "cdt892-read-model: $PASS pass, $FAILS fail"
[ "$FAILS" -eq 0 ] || exit 1
exit 0
