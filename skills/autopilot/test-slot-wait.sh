#!/usr/bin/env bash
#
# skills/autopilot/test-slot-wait.sh — SPEC-033 CDT-721-C3 (spawn slot wait is
# excluded from BC6; card budget.waited_s).
#
# Machine-check: bash skills/autopilot/test-slot-wait.sh  (exit 0, all PASS)
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
#
# Case families:
#   sw0-sw12  bracket bites for slot-wait.sh (begin/end, state file, idempotent
#             earliest, stale run, corrupt file, clock-skew clamp, fail-open on
#             an unwritable state dir, no card at begin or end, usage guards)
#   sw13-sw16 AC1/AC4 — a slot wait leaves budget-check.sh's wall_clock_s
#             unaffected after the M9a synthetic-epoch re-mint; a genuine
#             active-time breach still exits 6 with "reason":"wall_clock";
#             budget-check.sh itself stays untouched (argc 5 -> 64, 7-key JSON)
#   sw17-sw21 AC2/AC3 — append-card.sh writes budget.waited_s from the
#             process-local AUTOPILOT_WAITED_S snapshot; read-cards.sh backfills
#             absent as null; resume-state.sh --accumulated re-accumulates
#             active time only
#   sw23      the watchdog back-off reader stays blind to a slot wait
#   sw24-sw31 static drift needles: SPEC-033 M9a region + M13 bullet +
#             ### CDT-721-C3 AC block + Version-History row, SKILL.md,
#             cross-cutting.md (plus the re-mint fence, executed), 00-resolve.md
#   sw32      hermeticity: the real host spawn-tripwire counter is untouched
#
# Hermetic: tests/lib/hermetic.sh (private TMPDIR/HOME, git ceiling), the fake
# MROOT is a throwaway `git init` repo, and every state file (ledger,
# <ticket>.wait.json) lives under $TMPDIR. Nothing here writes the real
# ~/.grok/hooks/.spawn-count, ~/.claude/hooks/, or the real .claude/autopilot/.

set -uo pipefail

REAL_HOME="${HOME:-}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
# shellcheck source=../../tests/lib/hermetic.sh
. "$ROOT/tests/lib/hermetic.sh"
# shellcheck source=../../tests/lib/fence.sh
. "$ROOT/tests/lib/fence.sh"
hermetic_init

SLOT="$ROOT/skills/autopilot/slot-wait.sh"
APPEND="$ROOT/skills/autopilot/append-card.sh"
READ="$ROOT/skills/autopilot/read-cards.sh"
BUDGET="$ROOT/skills/autopilot/budget-check.sh"
RESUME="$ROOT/skills/autopilot/resume-state.sh"
BACKOFF="$ROOT/skills/autopilot/backoff-state.sh"
SPEC="specs/core/SPEC-033-autopilot-policy.md"
SKILL="$ROOT/skills/autopilot/SKILL.md"
CROSS="$ROOT/skills/orchestrate/steps/cross-cutting.md"
RESOLVE="$ROOT/skills/orchestrate/steps/00-resolve.md"

PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); echo "PASS: $1"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }

rc_of() { local rc=0; "$@" >/dev/null 2>&1 || rc=$?; echo "$rc"; }

# has <needle> <haystack> — substring test with no pipe: `printf | grep -q`
# under `set -o pipefail` can report SIGPIPE when grep exits on its first hit.
has() { case "$2" in *"$1"*) return 0 ;; *) return 1 ;; esac; }

# Digest of a host file, for the sw32 untouched guard.
_digest() {
  if [ -f "$1" ]; then
    (sha256sum "$1" 2>/dev/null || shasum -a 256 "$1" 2>/dev/null || wc -c < "$1") | cut -d' ' -f1
  else
    printf 'absent'
  fi
}
SPAWN_COUNT_BEFORE=$(_digest "$REAL_HOME/.grok/hooks/.spawn-count")
CLAUDE_HOOK_BEFORE=$(_digest "$REAL_HOME/.claude/hooks/.spawn-count")

# ---- Fixture git repo (fake MROOT via git-common-dir) -----------------------
TMP=$(mktemp -d "${TMPDIR:-/tmp}/slot-wait.XXXXXX")
git init -b master -q "$TMP" || { echo "FAIL: git init" >&2; exit 1; }
cd "$TMP" || { echo "FAIL: cd $TMP" >&2; exit 1; }

AUTODIR="$TMP/.claude/autopilot"
reset_all() { rm -rf "$AUTODIR"; }
ledger()  { echo "$AUTODIR/$1.jsonl"; }
wfile()   { echo "$AUTODIR/$1.wait.json"; }

# write_wait <ticket> <run_id> <epoch|null> <waited_s> — seed the state file.
write_wait() {
  mkdir -p "$AUTODIR"
  jq -cn --arg run_id "$2" --argjson wait_start_epoch "$3" --argjson waited_s "$4" \
    '{run_id: $run_id, wait_start_epoch: $wait_start_epoch, waited_s: $waited_s}' \
    > "$(wfile "$1")"
}

# run_end <ticket> <run_id> — run `end`; rc on stdout, full stdout in
# $TMP/sw.out, full stderr in $TMP/sw.err (the CLI prints two lines, so a
# one-line capture would drop the cumulative total).
run_end() {
  local rc=0
  bash "$SLOT" end "$1" "$2" >"$TMP/sw.out" 2>"$TMP/sw.err" || rc=$?
  printf '%s' "$rc"
}
# kv <KEY> — read one KEY=value line out of the last run_end stdout.
kv() { sed -n "s/^$1=//p" "$TMP/sw.out" | tail -n1; }
sw_err() { cat "$TMP/sw.err" 2>/dev/null; }

# tick_ok <got> <want> — accept <want> or <want>+1. The CLI reads `date +%s` in
# its own process, so a bracket whose fixture epoch lands on the last instants
# of a second measures one tick longer than the backdate. Clock-derived values
# in this suite family are windows, not equalities (see the now+1795..now+1805
# assertion in test-backoff-state.sh).
tick_ok() {
  [ -n "$1" ] && [ "$1" -ge "$2" ] 2>/dev/null && [ "$1" -le "$(( $2 + 1 ))" ] 2>/dev/null
}

# ---- sw0: CLI shape + usage guards -> 64 ------------------------------------
if [ -f "$SLOT" ] && grep -qF 'THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT' "$SLOT"; then
  pass "sw0 slot-wait.sh exists and carries the subprocess-CLI header"
else
  fail "sw0 slot-wait.sh missing, or without the subprocess-CLI header"
fi
expect_rc() {
  local want=$1 desc=$2; shift 2
  local rc=0
  "$@" >/dev/null 2>&1 || rc=$?
  if [ "$rc" -eq "$want" ]; then pass "$desc"; else fail "$desc rc=$rc (want $want)"; fi
}
expect_rc 64 "sw0a no arguments -> 64"                 bash "$SLOT"
expect_rc 64 "sw0b unknown verb -> 64"                 bash "$SLOT" status T1 run-1
expect_rc 64 "sw0c argc 2 -> 64"                       bash "$SLOT" begin T1
expect_rc 64 "sw0d argc 4 -> 64"                       bash "$SLOT" begin T1 run-1 extra
expect_rc 64 "sw0e ticket_id '../evil' -> 64"          bash "$SLOT" begin '../evil' run-1
expect_rc 64 "sw0f ticket_id 'a/b' -> 64"              bash "$SLOT" begin 'a/b' run-1
expect_rc 64 "sw0g empty run_id -> 64"                 bash "$SLOT" begin T1 ''
reset_all

# ---- sw1: begin stamps an open record ---------------------------------------
NOW=$(date +%s)
reset_all
BOUT=$(bash "$SLOT" begin SWE1 run-1 2>"$TMP/sw.stderr"); BRC=$?
ST=$(cat "$(wfile SWE1)" 2>/dev/null)
EPOCH=$(printf '%s' "$ST" | jq -r '.wait_start_epoch' 2>/dev/null)
if [ "$BRC" -eq 0 ] && [ -z "$BOUT" ] \
   && [ -n "$EPOCH" ] && [ "$EPOCH" -ge "$((NOW - 2))" ] 2>/dev/null && [ "$EPOCH" -le "$((NOW + 2))" ] 2>/dev/null \
   && printf '%s' "$ST" | jq -e '.run_id == "run-1" and .waited_s == 0' >/dev/null 2>&1; then
  pass "sw1 begin stamps {run_id, wait_start_epoch ~ now, waited_s 0}, stdout empty, exit 0"
else
  fail "sw1 rc=$BRC out='$BOUT' state='$ST' (want open record, waited_s 0)"
fi

# ---- sw2: begin is idempotent over a retry loop (earliest epoch wins) -------
NOW=$(date +%s)
reset_all
write_wait SWE2 run-1 "$((NOW - 50))" 0
rc_of bash "$SLOT" begin SWE2 run-1 >/dev/null
rc_of bash "$SLOT" begin SWE2 run-1 >/dev/null
ST=$(cat "$(wfile SWE2)" 2>/dev/null)
EPOCH=$(printf '%s' "$ST" | jq -r '.wait_start_epoch' 2>/dev/null)
if [ "$EPOCH" = "$((NOW - 50))" ]; then
  pass "sw2 begin keeps the earliest open epoch for the same run_id (retry loop)"
else
  fail "sw2 epoch='$EPOCH' (want $((NOW - 50))) state='$ST'"
fi

# ---- sw3: a record from a different run_id is stale, so begin overwrites ----
NOW=$(date +%s)
reset_all
write_wait SWE3 dead-run "$((NOW - 500))" 400
rc_of bash "$SLOT" begin SWE3 run-3 >/dev/null
ST=$(cat "$(wfile SWE3)" 2>/dev/null)
EPOCH=$(printf '%s' "$ST" | jq -r '.wait_start_epoch' 2>/dev/null)
if printf '%s' "$ST" | jq -e '.run_id == "run-3" and .waited_s == 0' >/dev/null 2>&1 \
   && [ -n "$EPOCH" ] && [ "$EPOCH" -ge "$((NOW - 2))" ] 2>/dev/null; then
  pass "sw3 begin overwrites a stale record (other run_id) — a dead run is never credited"
else
  fail "sw3 state='$ST' (want fresh record for run-3)"
fi

# ---- sw4: end on an open bracket backdated N s ------------------------------
NOW=$(date +%s)
reset_all
write_wait SWE4 run-4 "$((NOW - 7))" 0
RC=$(run_end SWE4 run-4)
ST=$(cat "$(wfile SWE4)" 2>/dev/null)
D4=$(kv WAIT_DELTA); W4=$(kv WAITED_S)
PW4=$(printf '%s' "$ST" | jq -r '.waited_s' 2>/dev/null)
if [ "$RC" = "0" ] && tick_ok "$D4" 7 && tick_ok "$W4" 7 && [ "$D4" = "$W4" ] \
   && printf '%s' "$ST" | jq -e '.wait_start_epoch == null' >/dev/null 2>&1 \
   && [ "$PW4" = "$W4" ]; then
  pass "sw4 end prints WAIT_DELTA=7 / WAITED_S=7, closes the wait, exits 0"
else
  fail "sw4 rc=$RC delta='$D4' waited='$W4' persisted='$PW4' state='$ST' (want 7/7, closed)"
fi

# ---- sw5: the total is cumulative across brackets ---------------------------
NOW=$(date +%s)
reset_all
write_wait SWE5 run-5 "$((NOW - 3))" 10
RC=$(run_end SWE5 run-5)
D5=$(kv WAIT_DELTA); W5=$(kv WAITED_S)
if [ "$RC" = "0" ] && tick_ok "$D5" 3 && tick_ok "$W5" 13 && [ "$W5" = "$(( 10 + D5 ))" ]; then
  pass "sw5 end adds the delta to the cumulative waited_s (10 + 3 = 13)"
else
  fail "sw5 rc=$RC delta='$D5' waited='$W5' (want 3 / 13)"
fi

# ---- sw6: end with no open wait -> WAIT_DELTA=0, exit 0 ---------------------
NOW=$(date +%s)
reset_all
write_wait SWE6 run-6 null 12
RC=$(run_end SWE6 run-6)
ERR=$(sw_err)
if [ "$RC" = "0" ] && [ "$(kv WAIT_DELTA)" = "0" ] && [ -n "$ERR" ]; then
  pass "sw6 end with no open wait prints WAIT_DELTA=0 + a stderr note, exits 0"
else
  fail "sw6 rc=$RC out='$(cat "$TMP/sw.out")' err='$ERR' (want 0 + stderr note, exit 0)"
fi

# ---- sw7: end with a mismatched run_id is a no-op that discards the record --
NOW=$(date +%s)
reset_all
write_wait SWE7 other-run "$((NOW - 900))" 900
RC=$(run_end SWE7 run-7)
ST=$(cat "$(wfile SWE7)" 2>/dev/null)
if [ "$RC" = "0" ] && [ "$(kv WAIT_DELTA)" = "0" ] && [ "$(kv WAITED_S)" = "0" ] \
   && ! grep -q 'other-run' <<<"$ST"; then
  pass "sw7 end with a mismatched run_id prints 0, discards the stale record, exits 0"
else
  fail "sw7 rc=$RC out='$(cat "$TMP/sw.out")' state='$ST'"
fi

# ---- sw8: corrupt state file at end -> WAIT_DELTA=0, exit 0 -----------------
reset_all
mkdir -p "$AUTODIR"
printf 'not json at all\n' > "$(wfile SWE8)"
RC=$(run_end SWE8 run-8)
ERR=$(sw_err)
if [ "$RC" = "0" ] && [ "$(kv WAIT_DELTA)" = "0" ] && [ -n "$ERR" ]; then
  pass "sw8 corrupt state file at end degrades to WAIT_DELTA=0 (the wait counts), exit 0"
else
  fail "sw8 rc=$RC out='$(cat "$TMP/sw.out")' err='$ERR' (want 0 + stderr note, exit 0)"
fi

# ---- sw9: a future wait_start_epoch clamps the delta to 0 -------------------
NOW=$(date +%s)
reset_all
write_wait SWE9 run-9 "$((NOW + 100))" 0
RC=$(run_end SWE9 run-9)
if [ "$RC" = "0" ] && [ "$(kv WAIT_DELTA)" = "0" ] && [ "$(kv WAITED_S)" = "0" ]; then
  pass "sw9 clock skew (future epoch) clamps WAIT_DELTA to 0 — never a negative epoch move"
else
  fail "sw9 rc=$RC out='$(cat "$TMP/sw.out")' (want 0/0)"
fi

# ---- sw10: unwritable state dir -> begin fails open (exit 0, the wait counts)
reset_all
mkdir -p "$TMP/.claude"
printf 'not a directory\n' > "$AUTODIR"
expect_rc 0 "sw10a begin with an unwritable state dir exits 0 (fail-open)" \
  bash "$SLOT" begin SWE10 run-10
RC=$(run_end SWE10 run-10)
if [ "$RC" = "0" ] && [ "$(kv WAIT_DELTA)" = "0" ]; then
  pass "sw10b end with an unwritable state dir prints WAIT_DELTA=0, exits 0"
else
  fail "sw10b rc=$RC out='$(cat "$TMP/sw.out")' (want 0, exit 0)"
fi
rm -f "$AUTODIR"

# ---- sw11: a bracket never writes a decision card ---------------------------
NOW=$(date +%s)
reset_all
rc_of bash "$SLOT" begin SWE11 run-11 >/dev/null
rc_of bash "$SLOT" end SWE11 run-11 >/dev/null
if [ ! -e "$(ledger SWE11)" ]; then
  pass "sw11 begin + end write no decision card (a slot wait is not an M8 halt)"
else
  fail "sw11 ledger exists: $(cat "$(ledger SWE11)" 2>/dev/null)"
fi

# ---- sw12: corrupt state file at begin is replaced by a fresh bracket -------
NOW=$(date +%s)
reset_all
mkdir -p "$AUTODIR"
printf '}{\n' > "$(wfile SWE12)"
expect_rc 0 "sw12a begin over a corrupt state file exits 0" bash "$SLOT" begin SWE12 run-12
ST=$(cat "$(wfile SWE12)" 2>/dev/null)
EPOCH=$(printf '%s' "$ST" | jq -r '.wait_start_epoch' 2>/dev/null)
if [ -n "$EPOCH" ] && [ "$EPOCH" != "null" ] && [ "$EPOCH" -ge "$((NOW - 2))" ] 2>/dev/null; then
  pass "sw12b begin replaces a corrupt state file with a fresh open bracket"
else
  fail "sw12b state='$ST' (want a fresh open record)"
fi

# =============================================================================
# AC1 / AC4 — the wait is excluded from wall_clock_s; BC6 still bites real work
# =============================================================================
CAP_ITER=40
CAP_WALL=10800

# ---- sw13: a run 2000 s into a 10800 s cap is within budget -----------------
NOW=$(date +%s)
START=$((NOW - 2000))
J=$(bash "$BUDGET" 3 "$START" "$CAP_ITER" "$CAP_WALL" 2>/dev/null); RC=$?
WCS=$(printf '%s' "$J" | jq -r '.wall_clock_s' 2>/dev/null)
if [ "$RC" -eq 0 ] && [ "$WCS" -ge 1995 ] 2>/dev/null && [ "$WCS" -le 2005 ] 2>/dev/null \
   && printf '%s' "$J" | jq -e '.breached == false' >/dev/null 2>&1; then
  pass "sw13 budget-check.sh reports wall_clock_s ~2000 / breached false before the wait"
else
  fail "sw13 rc=$RC json=$J (want wall_clock_s ~2000, breached false)"
fi

# ---- sw14: a 300 s slot wait + the synthetic-epoch re-mint leaves it at 2000 -
# Fixture clock: the run burned 2000 s of active time and then queued 300 s, so
# its raw epoch (NOW-2300) charges 2300 s; the re-mint moves the epoch forward
# by the bracket, which is the M9a exclusion.
reset_all
NOW=$(date +%s)
START=$((NOW - 2300))
write_wait SWE14 run-14 "$((NOW - 300))" 0
RC=$(run_end SWE14 run-14)
DELTA=$(kv WAIT_DELTA)
MINT=$((START + DELTA))
J=$(bash "$BUDGET" 3 "$MINT" "$CAP_ITER" "$CAP_WALL" 2>/dev/null); RC2=$?
WCS=$(printf '%s' "$J" | jq -r '.wall_clock_s' 2>/dev/null)
JR=$(bash "$BUDGET" 3 "$START" "$CAP_ITER" "$CAP_WALL" 2>/dev/null)
WCS_RAW=$(printf '%s' "$JR" | jq -r '.wall_clock_s' 2>/dev/null)
if [ "$RC" = "0" ] && tick_ok "$DELTA" 300 && [ "$RC2" -eq 0 ] \
   && [ "$WCS" -ge 1995 ] 2>/dev/null && [ "$WCS" -le 2005 ] 2>/dev/null \
   && [ "$WCS_RAW" -ge 2295 ] 2>/dev/null && [ "$WCS_RAW" -le 2305 ] 2>/dev/null; then
  pass "sw14 AC1: RUN_START_EPOCH += 300 keeps wall_clock_s ~2000 (un-excluded clock reads ~2300)"
else
  fail "sw14 rc=$RC delta='$DELTA' remint rc=$RC2 wcs='$WCS' raw='$WCS_RAW' (want 300, ~2000, ~2300)"
fi

# ---- sw15: genuine active-time breach stays a BC6 halt ----------------------
# 11000 s of recorded active time against the same 10800 s cap: a 60 s bracket
# cannot erase it (the exclusion is bounded by the real queue), and with no
# bracket at all the breach is unchanged.
reset_all
T15="SW15"
META='{"iteration_cap":40,"wall_clock_cap_s":10800,"tier":"L","source":"auto","signals":{"tasks":6,"projected_loc":1200,"waves":3}}'
env AUTOPILOT_BUDGET_META="$META" bash "$APPEND" \
  orchestrate "$T15" plan-approve approve auto null 90 null "run-15" 4 11000 orchestrator "real work" \
  >/dev/null 2>&1
ACCUM=$(bash "$RESUME" --accumulated "$T15" 2>/dev/null)
START15=$(( $(date +%s) - ACCUM ))
J=$(bash "$BUDGET" 4 "$START15" "$CAP_ITER" "$CAP_WALL" 2>/dev/null); RC_NA=$?
REASON_NA=$(printf '%s' "$J" | jq -r '.reason' 2>/dev/null)
write_wait "$T15" run-15 "$(( $(date +%s) - 60 ))" 0
RC=$(run_end "$T15" run-15)
DELTA=$(kv WAIT_DELTA)
J=$(bash "$BUDGET" 4 "$((START15 + DELTA))" "$CAP_ITER" "$CAP_WALL" 2>/dev/null); RC=$?
REASON=$(printf '%s' "$J" | jq -r '.reason' 2>/dev/null)
if [ "$ACCUM" = "11000" ] && [ "$RC_NA" -eq 6 ] && [ "$REASON_NA" = "wall_clock" ] \
   && tick_ok "$DELTA" 60 && [ "$RC" -eq 6 ] && [ "$REASON" = "wall_clock" ]; then
  pass "sw15 AC4: 11000 s of genuine active time exits 6 with \"reason\":\"wall_clock\" before and after the bracket"
else
  fail "sw15 accum='$ACCUM' no-bracket rc=$RC_NA/$REASON_NA delta='$DELTA' rc=$RC reason='$REASON' (want 11000, 6, 60, 6, wall_clock)"
fi

# ---- sw16: budget-check.sh is untouched (argc 5 -> 64, exactly 7 keys) ------
expect_rc 64 "sw16a budget-check.sh argc 5 still -> 64 (contract frozen)" \
  bash "$BUDGET" 1 "$NOW" 10 100 100
KEYS=$(bash "$BUDGET" 1 "$NOW" 2>/dev/null | jq -e 'keys_unsorted | length' 2>/dev/null)
if [ "$KEYS" = "7" ]; then
  pass "sw16b budget-check.sh check JSON keeps exactly 7 keys (no waited_s key added)"
else
  fail "sw16b keys='$KEYS' (want 7)"
fi
grep -q 'waited_s' "$BUDGET" && fail "sw16c budget-check.sh mentions waited_s (it must not)" \
  || pass "sw16c budget-check.sh carries no waited_s arithmetic (the epoch is pre-excluded)"

# =============================================================================
# AC2 / AC3 — budget.waited_s on the card, reader backfill, resume re-accumulation
# =============================================================================
BUDGET_KEYS='["iteration","iteration_cap","wall_clock_s","wall_clock_cap_s","tier","source","signals","waited_s"]'

# ---- sw17: AUTOPILOT_WAITED_S=N writes budget.waited_s = N ------------------
reset_all
rc_of env AUTOPILOT_WAITED_S=300 bash "$APPEND" \
  orchestrate SWE17 plan-approve approve auto null 90 null run-17 2 2000 orchestrator "after a slot wait" >/dev/null
L=$(ledger SWE17)
if jq -e --argjson bk "$BUDGET_KEYS" '
  .schema_version == 1 and (keys_unsorted | length) == 19
  and .budget.waited_s == 300 and (.budget | keys_unsorted) == $bk
' "$L" >/dev/null 2>&1; then
  pass "sw17 AC2: AUTOPILOT_WAITED_S=300 -> budget.waited_s 300, frozen order after signals, 19 keys"
else
  fail "sw17 card=$(cat "$L" 2>/dev/null)"
fi

# ---- sw18: snapshot unset -> waited_s null ----------------------------------
reset_all
rc_of env -u AUTOPILOT_WAITED_S bash "$APPEND" \
  orchestrate SWE18 plan-approve approve auto null 90 null run-18 2 100 orchestrator "no wait" >/dev/null
L=$(ledger SWE18)
if jq -e --argjson bk "$BUDGET_KEYS" '
  .schema_version == 1 and (keys_unsorted | length) == 19
  and .budget.waited_s == null and (.budget | keys_unsorted) == $bk
' "$L" >/dev/null 2>&1; then
  pass "sw18 AUTOPILOT_WAITED_S unset -> budget.waited_s null (additive nullable, schema_version 1)"
else
  fail "sw18 card=$(cat "$L" 2>/dev/null)"
fi

# ---- sw19: malformed AUTOPILOT_WAITED_S -> 64, no ledger line ---------------
reset_all
expect_rc 64 "sw19a AUTOPILOT_WAITED_S=abc -> 64" \
  env AUTOPILOT_WAITED_S=abc bash "$APPEND" \
  orchestrate SWE19 plan-approve approve auto null 90 null run-19 2 100 orchestrator "r"
expect_rc 64 "sw19b AUTOPILOT_WAITED_S=-1 -> 64" \
  env AUTOPILOT_WAITED_S=-1 bash "$APPEND" \
  orchestrate SWE19 plan-approve approve auto null 90 null run-19 2 100 orchestrator "r"
expect_rc 64 "sw19c AUTOPILOT_WAITED_S=007 (leading zero) -> 64" \
  env AUTOPILOT_WAITED_S=007 bash "$APPEND" \
  orchestrate SWE19 plan-approve approve auto null 90 null run-19 2 100 orchestrator "r"
expect_rc 64 "sw19d AUTOPILOT_WAITED_S 16 digits -> 64" \
  env AUTOPILOT_WAITED_S=1234567890123456 bash "$APPEND" \
  orchestrate SWE19 plan-approve approve auto null 90 null run-19 2 100 orchestrator "r"
if [ ! -e "$(ledger SWE19)" ]; then pass "sw19e a rejected AUTOPILOT_WAITED_S appends no ledger line"
else fail "sw19e ledger written: $(cat "$(ledger SWE19)" 2>/dev/null)"; fi

# ---- sw20: reader round-trip + pre-amendment backfill -----------------------
reset_all
mkdir -p "$AUTODIR"
PRE=$(ledger SWPRE)
echo '{"schema_version":1,"type":"autopilot_decision","gate":"plan-approve","blocking_condition":null,"council_tier":null,"grading_reason":null,"max_loc":null,"rationale":"pre-amendment","budget":{"iteration":1,"iteration_cap":25,"wall_clock_s":10,"wall_clock_cap_s":2700,"tier":null,"source":null,"signals":null},"actor":"orch","advisor":null}' > "$PRE"
OUT=$(bash "$READ" SWPRE 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && printf '%s' "$OUT" | jq -e --argjson bk "$BUDGET_KEYS" '
  (.[0].budget | keys_unsorted) == $bk and .[0].budget.waited_s == null
' >/dev/null 2>&1; then
  pass "sw20a T3: a pre-amendment card backfills budget.waited_s as null in frozen order"
else
  fail "sw20a rc=$RC out=$OUT"
fi
reset_all
rc_of env AUTOPILOT_WAITED_S=45 bash "$APPEND" \
  orchestrate SWRT plan-approve approve auto null 90 null run-rt 2 100 orchestrator "r" >/dev/null
OUT=$(bash "$READ" SWRT 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && printf '%s' "$OUT" | jq -e '.[0].budget.waited_s == 45' >/dev/null 2>&1; then
  pass "sw20b a waited card round-trips budget.waited_s through read-cards.sh"
else
  fail "sw20b rc=$RC out=$OUT"
fi

# ---- sw21: resume re-accumulates active time only ---------------------------
reset_all
env AUTOPILOT_WAITED_S=300 bash "$APPEND" \
  orchestrate SWACC plan-approve approve auto null 90 null run-acc 3 2000 orchestrator "after a 300 s slot wait" \
  >/dev/null 2>&1
ACCUM=$(bash "$RESUME" --accumulated SWACC 2>/dev/null)
if [ "$ACCUM" = "2000" ]; then
  pass "sw21 AC3: resume-state.sh --accumulated returns the active-only 2000 (not 2300, not 1700)"
else
  fail "sw21 accum='$ACCUM' (want 2000)"
fi

# ---- sw23: the watchdog back-off stays blind to a slot wait -----------------
reset_all
env AUTOPILOT_WAITED_S=600 bash "$APPEND" \
  orchestrate SWBO plan-approve approve auto null 90 null run-bo 3 900 orchestrator "after a slot wait" \
  >/dev/null 2>&1
J=$(bash "$BACKOFF" check SWBO 2>/dev/null)
if printf '%s' "$J" | jq -e '.blocked == false' >/dev/null 2>&1; then
  pass "sw23 backoff-state.sh check on a waited-then-clean ledger says blocked:false"
else
  fail "sw23 json=$J (want blocked:false)"
fi

# =============================================================================
# sw24-sw31 — static drift needles (SPEC-033, SKILL.md, cross-cutting.md)
# =============================================================================
if grep -qF '**Spawn slot wait (CDT-721-C3).**' "$ROOT/$SPEC" \
  && grep -qF 'slot-wait.sh begin' "$ROOT/$SPEC" \
  && grep -qF 'slot-wait.sh end' "$ROOT/$SPEC" \
  && grep -qF 'MUST NOT count toward BC6' "$ROOT/$SPEC" \
  && grep -qF 'writes no decision card' "$ROOT/$SPEC" \
  && grep -qF 'watchdog back-off' "$ROOT/$SPEC" \
  && grep -qF 'does not bracket' "$ROOT/$SPEC"; then
  pass "sw24 SPEC-033 M9a region carries the spawn-slot-wait exclusion (bracket, no card, breach preserved)"
else
  fail "sw24 SPEC-033 missing the spawn-slot-wait paragraph beside M9a"
fi

SPEC_TEXT=$(cat "$ROOT/$SPEC")
M13_BUDGET=$(sed -n '/`budget` snapshots the AC3 counters/,/^- `actor`/p' "$ROOT/$SPEC")
if has '`waited_s`' "$SPEC_TEXT" \
  && has 'AUTOPILOT_WAITED_S' "$SPEC_TEXT" \
  && has 'waited_s' "$M13_BUDGET" \
  && has 'absent ≡ `null`' "$M13_BUDGET"; then
  pass "sw25 SPEC-033 M13 budget bullet documents waited_s (additive nullable, AUTOPILOT_WAITED_S)"
else
  fail "sw25 SPEC-033 M13 budget bullet missing waited_s"
fi

ACSUB=$(awk '/^### CDT-721-C3$/{f=1;next} f && /^### /{exit} f && /^---$/{exit} f' "$ROOT/$SPEC")
ACN=$(printf '%s\n' "$ACSUB" | grep -c '^- \*\*AC' || true)
ACV=$(printf '%s\n' "$ACSUB" | grep -c '^  Verify: bash skills/autopilot/' || true)
if [ -n "$ACSUB" ] && [ "$ACN" -eq 5 ] && [ "$ACV" -eq 5 ]; then
  pass "sw26 SPEC-033 has ### CDT-721-C3 with 5 ACs, each with a Verify binding"
else
  fail "sw26 AC block acs=$ACN verifies=$ACV (want 5/5)"
fi

if grep -qF 'Spawn slot wait is excluded from BC6' "$SKILL" \
  && grep -qF 'slot-wait.sh begin' "$SKILL" \
  && grep -qF 'slot-wait.sh end' "$SKILL" \
  && grep -qF 'budget.waited_s' "$SKILL" \
  && grep -qF 'no decision card' "$SKILL" \
  && grep -qF 'backoff-state.sh' "$SKILL" \
  && grep -qF 'already-breached' "$SKILL"; then
  pass "sw27 SKILL.md carries the M9a-class slot-wait subsection (operational copy in sync)"
else
  fail "sw27 SKILL.md missing the slot-wait subsection"
fi

if grep -qF '## Spawn slot wait under autopilot' "$CROSS" \
  && grep -qF '### Re-mint after a spawn slot wait' "$CROSS" \
  && grep -qF 'already breached' "$CROSS" \
  && grep -qF 'does not bracket' "$CROSS"; then
  pass "sw28a cross-cutting.md owns the slot-wait protocol section + named re-mint fence"
else
  fail "sw28a cross-cutting.md missing the slot-wait section/fence"
fi

SW_FENCE=$(fence_nth "$CROSS" "Re-mint after a spawn slot wait" 1) || SW_FENCE=""
if [ -n "$SW_FENCE" ] && has 'RUN_START_EPOCH' "$SW_FENCE" \
  && has 'WAIT_DELTA' "$SW_FENCE" \
  && ! has 'RUN_ID=' "$SW_FENCE"; then
  pass "sw28b the slot-wait re-mint fence is extractable, moves RUN_START_EPOCH, never assigns RUN_ID"
else
  fail "sw28b slot-wait fence not extracted or missing the epoch re-mint"
fi

if grep -qF 'slot-wait.sh' "$RESOLVE" \
  && grep -qiF 'machine-pause sibling' "$RESOLVE"; then
  pass "sw29 00-resolve.md points the M9a re-mint fence at the slot-wait sibling (cite, not fork)"
else
  fail "sw29 00-resolve.md missing the slot-wait pointer sentence"
fi

VH_TOP=$(grep -m1 '^| 20[0-9][0-9]-[0-9][0-9]-[0-9][0-9] |' "$ROOT/$SPEC")
VH_TOP_DATE=$(printf '%s' "$VH_TOP" | sed -n 's/^| \(20[0-9][0-9]-[0-9][0-9]-[0-9][0-9]\) |.*/\1/p')
VH_ROW_721=$(grep -m1 '^| 2026-12-02 | CDT-721-C3:' "$ROOT/$SPEC")
if [ -n "$VH_ROW_721" ] && [ -n "$VH_TOP_DATE" ] \
   && [ ! "$VH_TOP_DATE" \< "2026-12-02" ]; then
  pass "sw30 SPEC-033 keeps the dated 2026-12-02 CDT-721-C3 row and the table newest-first (top: $VH_TOP_DATE)"
else
  fail "sw30 Version History: cdt721-row='$VH_ROW_721' top-date='$VH_TOP_DATE'"
fi

# ---- sw31: run the cross-cutting fence for real -----------------------------
if [ -n "$SW_FENCE" ]; then
  reset_all
  NOW=$(date +%s)
  START31=$((NOW - 2000))
  write_wait SWFENCE run-fence "$((NOW - 120))" 0
  FBODY=$(printf '%s\n' "$SW_FENCE" | sed 's#<ISSUE-ID>#SWFENCE#g')
  FOUT=$(CLAUDE_PLUGIN_ROOT="$ROOT" PDH="$ROOT" \
    RUN_ID="run-fence" RUN_START_EPOCH="$START31" bash -c "$FBODY" 2>"$TMP/fence.stderr")
  FRC=$?
  FERR=$(cat "$TMP/fence.stderr" 2>/dev/null)
  NEWSTART=$(printf '%s' "$FOUT" | sed -n 's/^RUN_START_EPOCH=//p' | tail -n1)
  FWAITED=$(printf '%s' "$FOUT" | sed -n 's/^AUTOPILOT_WAITED_S=//p' | tail -n1)
  CLOSED=n
  FSEEK=$(jq -r '.waited_s' "$(wfile SWFENCE)" 2>/dev/null)
  if jq -e '.wait_start_epoch == null' "$(wfile SWFENCE)" >/dev/null 2>&1; then
    CLOSED=y
  fi
  if [ "$FRC" -eq 0 ] && tick_ok "$FWAITED" 120 && [ "$NEWSTART" = "$(( START31 + FWAITED ))" ] \
     && [ "$FSEEK" = "$FWAITED" ] && [ "$CLOSED" = "y" ]; then
    pass "sw31 the executed fence re-mints RUN_START_EPOCH += 120, publishes AUTOPILOT_WAITED_S, closes the bracket"
  else
    fail "sw31 rc=$FRC start='$NEWSTART' (want $START31 + 120/121) waited='$FWAITED' persisted='$FSEEK' closed=$CLOSED err=$FERR"
  fi
else
  fail "sw31 skipped: fence not extracted"
fi

# ---- sw32: the real host spawn-tripwire counter is untouched ----------------
if [ "$SPAWN_COUNT_BEFORE" = "$(_digest "$REAL_HOME/.grok/hooks/.spawn-count")" ] \
  && [ "$CLAUDE_HOOK_BEFORE" = "$(_digest "$REAL_HOME/.claude/hooks/.spawn-count")" ]; then
  pass "sw32 the suite never wrote the real host spawn-tripwire counter"
else
  fail "sw32 the real spawn-count changed (before=$SPAWN_COUNT_BEFORE after=$(_digest "$REAL_HOME/.grok/hooks/.spawn-count"))"
fi

echo ""
echo "PASS=$PASS FAIL=$FAIL"
[ "$FAIL" -ne 0 ] && exit 1
exit 0
