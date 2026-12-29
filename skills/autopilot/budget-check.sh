#!/usr/bin/env bash
#
# autopilot/budget-check.sh — SPEC-033 BC6 (run-budget) + wall-clock helper.
# CDT-224 / M9b + CDT-733: argc 2 | argc 4 | derive.
#
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
#
# Usage:
#   budget-check.sh <iteration> <run_start_epoch>
#   budget-check.sh <iteration> <run_start_epoch> <iteration_cap> <wall_clock_cap_s>
#   budget-check.sh derive <tasks> <projected_loc> <waves> <estimate> <area>
#
# CDT-733 calibration (2026-12-28): measured wall seconds / derived-tier nominal
# cap for Go control-plane runs; N=37/41/78; medians 5.9381/10.2252/8.5047;
# F=ceil(8.5047)=9. Pre-journal and journal populations are combined after
# excluding halt/suspend time; area=go-control-plane scales only wall_clock_cap_s.
#
# Env (argc=2 only; empty = unset → static M 25/2700; AC9: the env caps are
# external input, validated the moment they are read — non-negative integer,
# at most 15 digits, no leading zero; junk or oversized → 64):
#   AUTOPILOT_ITERATION_CAP   (default 25)
#   AUTOPILOT_WALLCLOCK_CAP   (default 2700)   # seconds
# Argc=4 uses argv caps verbatim (MUST NOT re-read env).
# derive uses the raw S/M/L table plus the CDT-733 floor/factor (MUST NOT read env or disk).
# MUST NOT write/export AUTOPILOT_ITERATION_CAP or AUTOPILOT_WALLCLOCK_CAP.
#
# Check path: wall_clock_s = $(date +%s) - run_start_epoch.
# breached = (iteration >= iteration_cap) || (wall_clock_s >= wall_clock_cap_s).
#
# Check stdout: ONE compact JSON object, 7 keys:
#   {"wall_clock_s":N,"iteration":N,"iteration_cap":N,"wall_clock_cap_s":N,
#    "breached":true|false,"blocking_condition":6|null,"reason":"iteration|wall_clock|both|none"}
#
# derive stdout: {tier,iteration_cap,wall_clock_cap_s,signals:{tasks,projected_loc,waves,estimate,area}}
#
# Dual signal: exit code for scripted branching, JSON on stdout so the caller
# can read wall_clock_s (needed for append-card.sh arg 11 regardless of breach).
#
# Deliberate grep-style convention: breach is a nonzero exit (6). A future
# `set -e` caller that wants to continue past a breach must `|| true`-guard
# the call.
#
# Exit codes:
#   0   within budget (check) / derived (derive)
#   6   breached (mnemonic: BC6)
#  64   usage/validation error (bad numeric arg, bad estimate/area, run_start_epoch > now, wrong argc)

set -euo pipefail
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.

USAGE='Usage: budget-check.sh <iteration> <run_start_epoch> [<iteration_cap> <wall_clock_cap_s>]
       budget-check.sh derive <tasks> <projected_loc> <waves> <estimate> <area>'

die() {
  echo "error: $1" >&2
  echo "$USAGE" >&2
  exit 64
}

# require_nnint <name> <value> — non-negative integer, no leading zero
# (except the literal "0"), at most 15 digits (AC9: canonical, exact in jq).
# Every numeric arg (iteration, run_start_epoch, argc-4 caps, derive args,
# the env caps) is checked here BY PATTERN before any -gt/-lt/-ge arithmetic
# ever sees it, so a huge value can never overflow bash's signed-integer
# comparison and silently skip the die (AC9).
require_nnint() {
  case "$2" in
    0) return 0 ;;
    [1-9]*) ;;
    *) die "$1 '$2' must be a non-negative integer" ;;
  esac
  case "$2" in
    *[!0-9]*) die "$1 '$2' must be a non-negative integer" ;;
  esac
  [ "${#2}" -le 15 ] || die "$1 '$2' must be a non-negative integer (at most 15 digits)"
}
require_jq() {
  if ! command -v jq >/dev/null 2>&1; then
    die "jq not found; cannot compute budget-check result"
  fi
}

# Map the selected tier to caps for derive and the static-M check fallback.
set_tier_caps() {
  case "$TIER" in
    S) ITERATION_CAP=10; WALL_CLOCK_CAP_S=1200 ;;
    M) ITERATION_CAP=25; WALL_CLOCK_CAP_S=2700 ;;
    L) ITERATION_CAP=40; WALL_CLOCK_CAP_S=4500 ;;
  esac
}

# ---- derive (raw table + CDT-733 floor/factor; no env or disk reads) --------
if [ "${1:-}" = "derive" ]; then
  [ $# -eq 6 ] || die "derive requires exactly 5 operands after 'derive' (got $(($# - 1)))"
  TASKS="$2"
  PROJECTED_LOC="$3"
  WAVES="$4"
  ESTIMATE="$5"
  AREA="$6"
  require_nnint tasks "$TASKS"
  require_nnint projected_loc "$PROJECTED_LOC"
  require_nnint waves "$WAVES"
  case "$ESTIMATE" in
    S|M|L|none) ;;
    *) die "estimate '$ESTIMATE' must be S|M|L|none" ;;
  esac
  case "$AREA" in
    go-control-plane|none) ;;
    *) die "area '$AREA' must be go-control-plane|none" ;;
  esac
  require_jq
  # L first, then S, else M. Base auto-tune caps stay <=40 / <=4500.
  if [ "$TASKS" -ge 6 ] || [ "$PROJECTED_LOC" -gt 1000 ] || [ "$WAVES" -ge 3 ]; then
    TIER=L
  elif [ "$TASKS" -le 3 ] && [ "$PROJECTED_LOC" -le 300 ] && [ "$WAVES" -eq 1 ]; then
    TIER=S
  else
    TIER=M
  fi

  # CDT-733 estimate floor: S<M<L; the estimate can raise, never lower, the tier.
  case "$ESTIMATE" in
    M)
      if [ "$TIER" = "S" ]; then
        TIER=M
      fi
      ;;
    L)
      TIER=L
      ;;
  esac
  set_tier_caps

  # Measured Go factor applies after tier selection; iteration_cap is unchanged.
  if [ "$AREA" = "go-control-plane" ]; then
    WALL_CLOCK_CAP_S=$((WALL_CLOCK_CAP_S * 9))
  fi

  jq -cn \
    --arg tier "$TIER" \
    --argjson iteration_cap "$ITERATION_CAP" \
    --argjson wall_clock_cap_s "$WALL_CLOCK_CAP_S" \
    --argjson tasks "$TASKS" \
    --argjson projected_loc "$PROJECTED_LOC" \
    --argjson waves "$WAVES" \
    --arg estimate "$ESTIMATE" \
    --arg area "$AREA" \
    '{
      tier: $tier,
      iteration_cap: $iteration_cap,
      wall_clock_cap_s: $wall_clock_cap_s,
      signals: {tasks: $tasks, projected_loc: $projected_loc, waves: $waves, estimate: $estimate, area: $area}
    }'
  exit 0
fi

# ---- check argc 2 | 4 (argc=3 stays 64) -------------------------------------
case $# in
  2|4) ;;
  *) die "budget-check.sh requires 2 or 4 arguments, or derive (got $#)" ;;
esac

ITERATION="$1"
RUN_START_EPOCH="$2"
require_nnint iteration "$ITERATION"
require_nnint run_start_epoch "$RUN_START_EPOCH"

if [ $# -eq 4 ]; then
  # Verbatim freeze. MUST NOT re-read AUTOPILOT_*_CAP.
  ITERATION_CAP="$3"
  WALL_CLOCK_CAP_S="$4"
  require_nnint iteration_cap "$ITERATION_CAP"
  require_nnint wall_clock_cap_s "$WALL_CLOCK_CAP_S"
else
  TIER=M
  set_tier_caps
  if [ -n "${AUTOPILOT_ITERATION_CAP:-}" ]; then
    require_nnint AUTOPILOT_ITERATION_CAP "$AUTOPILOT_ITERATION_CAP"
    ITERATION_CAP="$AUTOPILOT_ITERATION_CAP"
  fi
  if [ -n "${AUTOPILOT_WALLCLOCK_CAP:-}" ]; then
    require_nnint AUTOPILOT_WALLCLOCK_CAP "$AUTOPILOT_WALLCLOCK_CAP"
    WALL_CLOCK_CAP_S="$AUTOPILOT_WALLCLOCK_CAP"
  fi
fi

NOW=$(date +%s)
[ "$RUN_START_EPOCH" -gt "$NOW" ] && die "run_start_epoch '$RUN_START_EPOCH' is in the future (now=$NOW)"

require_jq

WALL_CLOCK_S=$((NOW - RUN_START_EPOCH))

ITERATION_BREACH=false
[ "$ITERATION" -ge "$ITERATION_CAP" ] && ITERATION_BREACH=true

WALLCLOCK_BREACH=false
[ "$WALL_CLOCK_S" -ge "$WALL_CLOCK_CAP_S" ] && WALLCLOCK_BREACH=true

case "${ITERATION_BREACH}:${WALLCLOCK_BREACH}" in
  true:true)  REASON="both" ;;
  true:false) REASON="iteration" ;;
  false:true) REASON="wall_clock" ;;
  *)          REASON="none" ;;
esac

if [ "$REASON" = "none" ]; then
  BREACHED=false
  BLOCKING_CONDITION_JSON="null"
else
  BREACHED=true
  BLOCKING_CONDITION_JSON="6"
fi

jq -cn \
  --argjson wall_clock_s "$WALL_CLOCK_S" \
  --argjson iteration "$ITERATION" \
  --argjson iteration_cap "$ITERATION_CAP" \
  --argjson wall_clock_cap_s "$WALL_CLOCK_CAP_S" \
  --argjson breached "$BREACHED" \
  --argjson blocking_condition "$BLOCKING_CONDITION_JSON" \
  --arg reason "$REASON" \
  '{
    wall_clock_s: $wall_clock_s,
    iteration: $iteration,
    iteration_cap: $iteration_cap,
    wall_clock_cap_s: $wall_clock_cap_s,
    breached: $breached,
    blocking_condition: $blocking_condition,
    reason: $reason
  }'

if [ "$BREACHED" = true ]; then
  exit 6
fi
exit 0
