#!/usr/bin/env bash
#
# autopilot/slot-wait.sh — SPEC-033 M9a / CDT-721-C3 spawn-slot-wait bracket.
#
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
#
# Usage:
#   slot-wait.sh begin <ticket_id> <run_id>
#   slot-wait.sh end   <ticket_id> <run_id>
#
# A live autopilot run that is blocked waiting for a host spawn slot (a denied
# spawn: host tripwire, concurrency cap, slot exhaustion) is an M9a-class
# machine pause — the same class of pause as the SPEC-033 M9a human approval
# wait — so that time MUST NOT count toward BC6. The orchestrator brackets the
# wait itself: `begin` at the denial, `end` after the spawn retry succeeds.
#
# begin  — stamp the open wait. Idempotent over a retry loop: an already-open
#          wait for the SAME run_id keeps its earliest `wait_start_epoch`. A
#          record that carries a different run_id is stale (a dead prior
#          attempt) and is overwritten, so a dead run's open wait is never
#          credited to a resume. Silent on success.
# end    — close the open wait for the SAME run_id and print two lines:
#            WAIT_DELTA=<d>     seconds this bracket adds to the exclusion
#            WAITED_S=<total>   cumulative excluded seconds for this run
#          The caller re-mints `RUN_START_EPOCH += WAIT_DELTA` — the M9a
#          synthetic-epoch move (`skills/orchestrate/steps/cross-cutting.md`
#          § "Re-mint after a spawn slot wait") — and carries `WAITED_S` as the
#          process-local `AUTOPILOT_WAITED_S` snapshot into the next
#          `append-card.sh` call (SPEC-033 M13 `budget.waited_s`).
#
# State file: $MROOT/.claude/autopilot/<ticket_id>.wait.json —
#   {"run_id":str,"wait_start_epoch":int|null,"waited_s":int}
# git-ignored local state, in the ledger's directory, like the back-off timer
# file `<ticket_id>.backoff.json` (CDT-617): a bracket, not a decision record.
# `wait_start_epoch` is null when no wait is open.
#
# This script NEVER writes a decision card and never touches
# `backoff-state.sh` state: a slot wait is a queue, not an M8 halt, so it must
# not make `backoff-state.sh check` report an open blocker for a run that is
# merely queued (SPEC-033 M6/M7).
#
# Fail direction (SPEC-033 M9a asymmetry, mirrored from the M9a fence): every
# state-file failure — an unwritable directory, a corrupt or missing file, a
# run_id mismatch, clock skew — degrades to "the wait counts"
# (`WAIT_DELTA=0`), never to silent exclusion. Losing the bracket over-charges
# toward a false BC6 halt; it can never under-charge a runaway.
#
# AC9 pattern guards: `ticket_id` is charset-checked before it is concatenated
# into a path, `run_id` must be non-empty, and every integer read back out of
# the state file (external input) is validated BY PATTERN — non-negative
# integer, at most 15 digits, no leading zero — before any arithmetic touches
# it, so a hostile or corrupt file can never hand `[ -gt ]` an overflowing
# value.
#
# Exit codes:
#   0   success, or any degraded-bracket outcome (the wait simply counts)
#  64   usage/validation error (wrong argc, unknown verb, bad ticket_id
#       charset, empty run_id), jq absent, or a state-file write that fails
#       after `end` already printed its numbers

set -euo pipefail
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.

USAGE='Usage: slot-wait.sh begin <ticket_id> <run_id>
       slot-wait.sh end   <ticket_id> <run_id>'

die() {
  echo "error: $1" >&2
  echo "$USAGE" >&2
  exit 64
}

# A degraded bracket is a warning, never a failure: the caller keeps its
# numbers (0) and the run keeps its BC6 charge.
warn() { echo "warning: $1" >&2; }

# require_nnint <name> <value> — non-negative integer, no leading zero (except
# the literal "0"), at most 15 digits. Verbatim append-card.sh AC9 guard shape.
require_nnint() {
  local name="$1" val="$2"
  case "$val" in
    0) return 0 ;;
    [1-9]*) ;;
    *) die "$name '$val' must be a non-negative integer" ;;
  esac
  case "$val" in
    *[!0-9]*) die "$name '$val' must be a non-negative integer" ;;
  esac
  [ "${#val}" -le 15 ] || die "$name '$val' must be a non-negative integer (at most 15 digits)"
}

# is_nnint <value> — same pattern, status only (for values read out of the
# state file: a value that fails the pattern is treated as no open wait).
is_nnint() {
  case "$1" in
    0) return 0 ;;
    [1-9]*) ;;
    *) return 1 ;;
  esac
  case "$1" in
    *[!0-9]*) return 1 ;;
  esac
  [ "${#1}" -le 15 ]
}

# ---- Usage ------------------------------------------------------------------
MODE="${1:-}"
case "$MODE" in
  begin|end) ;;
  *) die "slot-wait.sh requires 'begin' or 'end' (got '${1:-}')" ;;
esac
[ $# -eq 3 ] || die "slot-wait.sh $MODE requires 2 arguments (got $(($# - 1)))"

TICKET_ID="$2"
RUN_ID="$3"

# Path-safety: ticket_id is concatenated into the state-file path below. Same
# convention as append-card.sh — no dots, no slashes.
[ -z "$TICKET_ID" ] && die "ticket_id must not be empty"
case "$TICKET_ID" in *[!A-Za-z0-9_-]*) die "ticket_id must match ^[A-Za-z0-9_-]+\$" ;; esac
[ -z "$RUN_ID" ] && die "run_id must not be empty"

if ! command -v jq >/dev/null 2>&1; then
  die "jq not found; cannot read the slot-wait state file"
fi

resolve_mroot() {
  local _gc
  if _gc=$(git rev-parse --git-common-dir 2>/dev/null); then
    MROOT=$(cd "$(dirname "$_gc")" && pwd)
  else
    MROOT=$(pwd)
  fi
}
resolve_mroot

autopilot_dir="$MROOT/.claude/autopilot"
state_file="$autopilot_dir/$TICKET_ID.wait.json"
NOW=$(date +%s)

# read_state — best-effort parse of the state file. Sets RS_OK=1 when the file
# holds one object of the record shape; RS_RUN_ID / RS_EPOCH / RS_WAITED carry
# its fields (RS_EPOCH is empty when no wait is open, RS_WAITED is empty when
# the cumulative seconds are absent or malformed).
RS_OK=0
RS_RUN_ID=""
RS_EPOCH=""
RS_WAITED=""
read_state() {
  local rec
  [ -s "$state_file" ] || return 0
  rec=$(jq -ce '
    select(type == "object")
    | {run_id: (.run_id | if type == "string" then . else null end),
       wait_start_epoch: .wait_start_epoch,
       waited_s: .waited_s}
  ' "$state_file" 2>/dev/null) || rec=""
  if [ -z "$rec" ]; then
    return 0
  fi
  RS_OK=1
  RS_RUN_ID=$(printf '%s' "$rec" | jq -r '.run_id // empty')
  RS_EPOCH=$(printf '%s' "$rec" | jq -r '.wait_start_epoch // empty')
  RS_WAITED=$(printf '%s' "$rec" | jq -r '.waited_s // empty')
  is_nnint "$RS_EPOCH" || RS_EPOCH=""
  is_nnint "$RS_WAITED" || RS_WAITED=""
  return 0
}

# write_state <run_id> <epoch-json> <waited_s> — one create/truncate write.
write_state() {
  local line
  if ! line=$(jq -cn --arg run_id "$1" --argjson wait_start_epoch "$2" --argjson waited_s "$3" \
    '{run_id: $run_id, wait_start_epoch: $wait_start_epoch, waited_s: $waited_s}' 2>/dev/null); then
    return 1
  fi
  printf '%s\n' "$line" > "$state_file"
}

if [ "$MODE" = "begin" ]; then
  if ! mkdir -p "$autopilot_dir" 2>/dev/null; then
    warn "cannot create $autopilot_dir; the slot wait will count toward BC6"
    exit 0
  fi
  read_state
  open_epoch=""
  prev_waited=0
  if [ "$RS_OK" = "1" ] && [ "$RS_RUN_ID" = "$RUN_ID" ]; then
    # Same run: keep the earliest open epoch (a retry loop re-enters begin)
    # and carry the cumulative total forward.
    open_epoch="$RS_EPOCH"
    if [ -n "$RS_WAITED" ]; then
      prev_waited="$RS_WAITED"
    fi
  elif [ "$RS_OK" = "0" ] && [ -s "$state_file" ]; then
    warn "$state_file is not a readable slot-wait record; starting a fresh bracket"
  fi
  new_epoch="$NOW"
  if [ -n "$open_epoch" ] && [ "$open_epoch" -lt "$NOW" ]; then
    new_epoch="$open_epoch"
  fi
  if ! write_state "$RUN_ID" "$new_epoch" "$prev_waited"; then
    warn "cannot write $state_file; the slot wait will count toward BC6"
    exit 0
  fi
  exit 0
fi

# ---- end --------------------------------------------------------------------
# Print the numbers first, then persist the closed bracket: a write failure
# must never cost the caller the delta it already earned.
delta=0
total=0
if ! mkdir -p "$autopilot_dir" 2>/dev/null; then
  echo "WAIT_DELTA=0"
  echo "WAITED_S=0"
  warn "cannot create $autopilot_dir; the slot wait counted toward BC6"
  exit 0
fi
read_state
degrade=""
close_waited=0
if [ ! -s "$state_file" ]; then
  degrade="no slot-wait record for $TICKET_ID; nothing to close"
elif [ "$RS_OK" = "0" ]; then
  degrade="$state_file is not a readable slot-wait record; treating the wait as counted"
elif [ "$RS_RUN_ID" != "$RUN_ID" ]; then
  degrade="open slot-wait record carries run_id '$RS_RUN_ID', not '$RUN_ID'; discarding the stale record"
elif [ -z "$RS_EPOCH" ]; then
  degrade="no open slot wait for $TICKET_ID (the bracket is already closed)"
else
  delta=$((NOW - RS_EPOCH))
  if [ "$delta" -lt 0 ]; then
    warn "wait_start_epoch '$RS_EPOCH' is ahead of now ($NOW); clamping WAIT_DELTA to 0"
    delta=0
  fi
  if [ -n "$RS_WAITED" ]; then
    close_waited="$RS_WAITED"
  fi
  total=$((close_waited + delta))
  close_waited="$total"
fi

echo "WAIT_DELTA=$delta"
echo "WAITED_S=$total"

if [ -n "$degrade" ]; then
  warn "$degrade — WAIT_DELTA=0 (the wait counts toward BC6)"
  # Discard a stale record so a later bracket for this run starts clean.
  if [ "$RS_OK" = "1" ] && [ "$RS_RUN_ID" != "$RUN_ID" ]; then
    write_state "$RUN_ID" null 0 || warn "cannot clear $state_file; it is ignored (foreign run_id)"
  fi
  exit 0
fi

if ! write_state "$RUN_ID" null "$close_waited"; then
  warn "cannot write $state_file after closing the bracket; the printed numbers stand"
  exit 64
fi
exit 0
