#!/usr/bin/env bash
#
# autopilot/test.sh — SPEC-033 AC6/M13 bite-tests for append-card.sh + read-cards.sh
# + CDT-111-C3 T2 bite-tests for budget-check.sh.
# + CDT-111-C4 T1 bite-tests for parse-flags.sh.
#
# Machine-check: bash skills/autopilot/test.sh  (exit 0, all PASS)
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
#
# Covers plan T3 cases (a)-(l): happy-path schema, append-only identity, argc,
# 5 bad-enum, both cross-field invariants, control-char rationale, env override,
# reader empty/N-cards/argc, and path-traversal rejection for BOTH scripts.
# jq is REQUIRED to run this harness (both scripts hard-fail 64 without it), so
# the jq-absent path is intentionally not exercised here.
#
# Covers CDT-111-C3 T2 cases (m)-(u) for budget-check.sh: within-budget,
# iteration breach, wall-clock breach (backdated run_start_epoch), both-breach,
# non-numeric arg, future run_start_epoch, wrong argc, env-override caps, and
# 7-key JSON shape.
#
# Covers CDT-111-C4 T1 cases (v)-(ad) for parse-flags.sh: flag-only, flag+bump,
# env-only, flag+env both set (flag wins), illegal bump, empty bump, off,
# unset, and 6-key JSON shape (enabled, bump, source, council_tier, tier, max_loc).
#
# Covers CDT-126 T5 cases (an)-(ap) for the council_tier/grading_reason card
# fields: 15-arg append + frozen key position, argc-14 / bad-enum / invariant-(c)
# / control-char rejections, and reader backfill + invariant-(c) hard-fail.
#
# Covers CDT-126 T6 cases (aq)-(au) for parse-flags.sh --council-tier: tier
# resolves independently of --autopilot, absent → null, illegal/bare → 64.
#
# Covers CDT-111-C8 T1 cases (ae)-(aj) for resume-state.sh: not-found, found
# with recorded on/bump state, found off-recorded, found pre-feature (no
# autopilot_on line), multi-match newest-mtime wins, bad ISSUE-ID, and
# accumulated-mode 0/1/N-card max.
#
# Covers CDT-185 T2 cases (av)-(bd) for M14(a) process-stamp predicate +
# static claim contract on ship-gate-council.md: stamp happy path, fail-closed
# matrix (missing/empty/BC7/halt/user/non-null-tier), and §3b technical-only
# claim / no RAW_ARTIFACTS.
#
# Covers CDT-195 T2 cases (be)-(bj) for bump=master sentinel: parse accept
# =master; illegal/empty list all four; env cannot set master; append-card
# accepts master on ship-choice / rejects on non-ship-choice; resume-state
# round-trip master.
#
# Covers CDT-206 T1 cases (bk)-(cc) for parse-flags.sh --tier: omit → null,
# light|standard|full accepted, independent of --council-tier/--autopilot,
# malformed/duplicate/bare/space/case → 64, mixed argv with --resume-ship.
#
# Covers WP 1-08 Task 2 cases (cd)-(ci) for skills/lib/plan-resolve.sh +
# resume-state.sh (SPEC-033 AC D/E): AUTOPILOT* env hermeticity (AC D),
# CDV-30 vs CDV-30-C1 exact-not-prefix match, Tracking-only reads
# (autopilot_on outside `## Tracking` ignored), legacy plan with no
# ticket_id: → not found, a worktree-toplevel-only plan found from inside
# that worktree, --accumulated 0 on a read-cards.sh failure, and
# --iteration max / 0-with-no-cards. WP 1-08 also flips the CDT-223
# --max-loc duplicate rows below from last-wins to exit 64 (SPEC-033 M16 /
# C8: a repeated --max-loc is now malformed regardless of value).
#
# Covers CDT-721-C3 cases (w1)-(w8) for the nested budget.waited_s writer +
# reader pair (SPEC-033 M9a spawn-slot-wait exclusion / M13): process-local
# AUTOPILOT_WAITED_S unset/empty → null, set → the integer verbatim, 0 stays 0,
# the frozen key order (after signals, schema_version 1, 20 top-level keys),
# coexistence with AUTOPILOT_BUDGET_META, the reader backfill of a
# pre-amendment budget, the AC9 pattern guard on the env snapshot (64, no
# ledger line), and --accumulated staying active-only.

set -u

# SPEC-033 AC D (WP 1-08 Task 2): a caller's AUTOPILOT* env MUST NOT leak
# into this harness's own subject-script invocations — test-env-hermetic.sh
# runs this whole file with all four set and asserts rc 0 / zero FAIL.
unset AUTOPILOT AUTOPILOT_WALLCLOCK_CAP AUTOPILOT_ITERATION_CAP AUTOPILOT_BUDGET_META AUTOPILOT_WAITED_S

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
APPEND="$SCRIPT_DIR/append-card.sh"
READ="$SCRIPT_DIR/read-cards.sh"
BUDGET="$SCRIPT_DIR/budget-check.sh"
# Reuse the calibration suite's side-effect-free derive JSON predicate.
. "$SCRIPT_DIR/test-derive-calibration.sh"
PARSE="$SCRIPT_DIR/parse-flags.sh"
RESUME="$SCRIPT_DIR/resume-state.sh"
SHIP_GATE="$SCRIPT_DIR/ship-gate-council.md"

PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); echo "PASS: $1"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }

# rc N of a command without tripping anything; prints nothing.
rc_of() { local rc=0; "$@" >/dev/null 2>&1 || rc=$?; echo "$rc"; }

# M14(a) CDT-185 process-stamp predicate (SPEC-033 stamp shape).
# Reads ledger via read-cards.sh; exit 0 = stamp pass, 1 = fail.
# Shape on first ship-choice card for its run_id:
#   gate=ship-choice, decision∈{pr,merge}, blocking_condition=null,
#   decided_by=auto, council_tier=null, grading_reason=null.
process_stamps_ok() {
  local ticket=$1 out rc=0
  out=$(bash "$READ" "$ticket" 2>/dev/null) || rc=$?
  [ "$rc" -eq 0 ] || return 1
  printf '%s' "$out" | jq -e '
    length > 0
    and (
      (map(select(.gate == "ship-choice")) | .[0]) as $c
      | $c != null
      and ($c.decision == "pr" or $c.decision == "merge")
      and $c.blocking_condition == null
      and $c.decided_by == "auto"
      and $c.council_tier == null
      and $c.grading_reason == null
      and (
        ([.[] | select(.gate == "ship-choice" and .run_id == $c.run_id)] | .[0])
        == $c
      )
    )
  ' >/dev/null 2>&1
}

# expect_rc <want> <desc> <cmd...>
expect_rc() {
  local want=$1 desc=$2; shift 2
  local rc=0
  "$@" >/dev/null 2>&1 || rc=$?
  if [ "$rc" -eq "$want" ]; then pass "$desc"; else fail "$desc rc=$rc (want $want)"; fi
}

# expect_rc_err <want> <needle> <desc> <cmd...>
# stderr must contain needle. A wrong reason with the right rc fails.
expect_rc_err() {
  local want=$1 needle=$2 desc=$3; shift 3
  local rc=0 err
  err=$("$@" 2>&1 >/dev/null) || rc=$?
  if [ "$rc" -eq "$want" ] && printf '%s\n' "$err" | grep -qF -- "$needle"; then
    pass "$desc"
  else
    fail "$desc rc=$rc err=$err (want $want and '$needle')"
  fi
}

# ---- Temp git repo (fake MROOT via git-common-dir) ---------------------------
TMP=$(mktemp -d "${TMPDIR:-/tmp}/autopilot-test.XXXXXX")
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT

git init -b master -q "$TMP" || { echo "FAIL: git init" >&2; exit 1; }
cd "$TMP" || { echo "FAIL: cd $TMP" >&2; exit 1; }

AUTODIR="$TMP/.claude/autopilot"
reset() { rm -rf "$AUTODIR"; }
ledger() { echo "$AUTODIR/$1.jsonl"; }

# A known-valid 13-arg card (bump=null, plan-approve) — flip one field per case.
# order: workflow ticket gate decision decided_by bump confidence blocking run_id iter wall actor rationale

# =============================================================================
# (a) happy-path append → rc 0, 1 line, jq . parses, 20 keys, type/schema/ts
# (CDT-565: M30 adds the additive nullable 19th key `advisor`)
# =============================================================================
reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-111 ship-choice merge auto patch 90 null run-1 3 120 orchestrator "ship it")
L=$(ledger CDT-111)
LINES=$(wc -l < "$L" 2>/dev/null | tr -d ' ')
if [ "$RC" -eq 0 ] && [ "${LINES:-0}" -eq 1 ] && jq -e . "$L" >/dev/null 2>&1; then
  pass "a1 happy-path append rc=0, 1 line, jq parses"
else
  fail "a1 rc=$RC lines=${LINES:-?} (want 0/1, jq-parseable)"
fi
KEYS_OK=$(jq -e '
  (keys_unsorted | length) == 20
  and has("schema_version") and has("type") and has("ts") and has("run_id")
  and has("workflow") and has("ticket_id") and has("gate") and has("decision")
  and has("decided_by") and has("bump") and has("confidence")
  and has("blocking_condition") and has("council_tier") and has("grading_reason")
  and has("max_loc") and has("rationale") and has("budget") and has("actor")
  and has("advisor")
  and .council_tier == null and .grading_reason == null and .max_loc == null
  and .advisor == null
  and .schema_version == 1 and .type == "autopilot_decision"
  and (.ts | test("^[0-9T:-]+Z$"))
  and (.budget | (has("iteration") and has("iteration_cap")
       and has("wall_clock_s") and has("wall_clock_cap_s")))
  and .budget.iteration_cap == 25 and .budget.wall_clock_cap_s == 2700
' "$L" >/dev/null 2>&1 && echo y || echo n)
if [ "$KEYS_OK" = "y" ]; then
  pass "a2 all 20 keys (incl. CDT-565 advisor + CDT-854 correction_seq) + type/schema_version/ts-shape + default budget caps"
else
  fail "a2 schema mismatch: $(cat "$L" 2>/dev/null)"
fi

# =============================================================================
# (b) append-only — prior line byte-identical after 2nd write
# =============================================================================
reset
bash "$APPEND" orchestrate CDT-111 plan-approve proceed auto null 70 null run-1 1 10 orch "first" >/dev/null 2>&1
L=$(ledger CDT-111)
LINE1=$(cat "$L")
bash "$APPEND" orchestrate CDT-111 plan-approve approve user null 65 null run-1 2 20 orch "second" >/dev/null 2>&1
LINES=$(wc -l < "$L" | tr -d ' ')
LINE1_AFTER=$(head -n 1 "$L")
if [ "$LINES" -eq 2 ] && [ "$LINE1" = "$LINE1_AFTER" ]; then
  pass "b append-only: 2 lines, prior line byte-identical"
else
  fail "b lines=$LINES prior_match=$([ "$LINE1" = "$LINE1_AFTER" ] && echo y || echo n)"
fi

# =============================================================================
# (c) wrong argc → 64
# =============================================================================
reset
expect_rc 64 "c1 argc=12 (one short) → 64" \
  bash "$APPEND" orchestrate CDT-111 plan-approve proceed auto null 70 null run-1 1 10 orch
expect_rc 64 "c2 argc=0 → 64" bash "$APPEND"
# argc 14 is legal (max_loc). "extra" fails as max_loc, not as argc.
expect_rc_err 64 "invalid max_loc" "c3 argc=14 max_loc=extra → 64 invalid max_loc" \
  bash "$APPEND" orchestrate CDT-111 plan-approve proceed auto null 70 null run-1 1 10 orch "r" extra
# negative control: a real argc error must not be reported as invalid max_loc
c1_err=$(bash "$APPEND" orchestrate CDT-111 plan-approve proceed auto null 70 null run-1 1 10 orch 2>&1 >/dev/null || true)
if printf '%s\n' "$c1_err" | grep -qF 'invalid max_loc'; then
  fail "c3 negative: argc=12 stderr must not say invalid max_loc"
else
  pass "c3 negative: argc=12 stderr is not invalid max_loc"
fi

# =============================================================================
# (d) each of the 5 bad-enum cases → 64 (workflow, gate, decision, decided_by, bump)
# =============================================================================
reset
expect_rc 64 "d1 bad workflow → 64" \
  bash "$APPEND" BOGUS CDT-111 plan-approve proceed auto null 70 null run-1 1 10 orch "r"
expect_rc 64 "d2 bad gate → 64" \
  bash "$APPEND" orchestrate CDT-111 BOGUS proceed auto null 70 null run-1 1 10 orch "r"
expect_rc 64 "d3 bad decision → 64" \
  bash "$APPEND" orchestrate CDT-111 plan-approve BOGUS auto null 70 null run-1 1 10 orch "r"
expect_rc 64 "d4 bad decided_by → 64" \
  bash "$APPEND" orchestrate CDT-111 plan-approve proceed BOGUS null 70 null run-1 1 10 orch "r"
expect_rc 64 "d5 bad bump → 64" \
  bash "$APPEND" orchestrate CDT-111 ship-choice merge auto BOGUS 70 null run-1 1 10 orch "r"

# =============================================================================
# (e) bump non-null + non-ship-choice gate → 64
# =============================================================================
reset
expect_rc 64 "e bump=patch on gate=scope-confirm → 64" \
  bash "$APPEND" orchestrate CDT-111 scope-confirm proceed auto patch 70 null run-1 1 10 orch "r"

# =============================================================================
# (f) blocking_condition=7 + confidence>=80 → 64 ; confidence<80 → rc 0
# =============================================================================
reset
expect_rc 64 "f1 blocking_condition=7 + confidence=80 → 64" \
  bash "$APPEND" orchestrate CDT-111 plan-approve halt auto null 80 7 run-1 1 10 orch "r"
reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-111 plan-approve halt auto null 79 7 run-1 1 10 orch "bc7 low conf")
L=$(ledger CDT-111)
if [ "$RC" -eq 0 ] && jq -e '.blocking_condition == 7 and .confidence == 79' "$L" >/dev/null 2>&1; then
  pass "f2 blocking_condition=7 + confidence=79 → rc 0 (card written)"
else
  fail "f2 rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# =============================================================================
# (g) newline / tab in rationale → 64
# =============================================================================
reset
expect_rc 64 "g1 newline in rationale → 64" \
  bash "$APPEND" orchestrate CDT-111 plan-approve proceed auto null 70 null run-1 1 10 orch $'line1\nline2'
expect_rc 64 "g2 tab in rationale → 64" \
  bash "$APPEND" orchestrate CDT-111 plan-approve proceed auto null 70 null run-1 1 10 orch $'a\tb'

# (g3) CDT-358: rationale / grading_reason over 1000 characters → 64, no card.
# 1000 characters is still legal (negative control for a too-tight cap).
reset
LONG=$(printf '%1001s' x | tr ' ' x)
OKLONG=$(printf '%1000s' x | tr ' ' x)
expect_rc_err 64 "exceeds 1000 characters" "g3 rationale over 1000 characters → 64" \
  bash "$APPEND" orchestrate CDT-111 plan-approve proceed auto null 70 null run-1 1 10 orch "$LONG"
[ ! -e "$(ledger CDT-111)" ] && pass "g3 oversize rationale writes no card" \
  || fail "g3 oversize rationale wrote a card"
RC=$(rc_of bash "$APPEND" orchestrate CDT-111 plan-approve proceed auto null 70 null run-1 1 10 orch "$OKLONG")
L=$(ledger CDT-111)
if [ "$RC" -eq 0 ] && jq -e --arg r "$OKLONG" '.rationale == $r' "$L" >/dev/null 2>&1; then
  pass "g3 rationale of 1000 characters → rc 0"
else
  fail "g3 1000-char rationale rc=$RC"
fi
reset
expect_rc_err 64 "exceeds 1000 characters" "g3 grading_reason over 1000 characters → 64" \
  bash "$APPEND" orchestrate CDT-111 ship-choice pr auto null 90 null run-1 1 10 orch "r" light "$LONG"
[ ! -e "$(ledger CDT-111)" ] && pass "g3 oversize grading_reason writes no card" \
  || fail "g3 oversize grading_reason wrote a card"

# =============================================================================
# (h) env override respected (AUTOPILOT_ITERATION_CAP=5 → budget.iteration_cap==5)
# =============================================================================
reset
AUTOPILOT_ITERATION_CAP=5 bash "$APPEND" orchestrate CDT-111 plan-approve proceed auto null 70 null run-1 1 10 orch "cap5" >/dev/null 2>&1
L=$(ledger CDT-111)
if jq -e '.budget.iteration_cap == 5' "$L" >/dev/null 2>&1; then
  pass "h env AUTOPILOT_ITERATION_CAP=5 → budget.iteration_cap==5"
else
  fail "h iteration_cap override not honored: $(cat "$L" 2>/dev/null)"
fi

# =============================================================================
# (i) reader empty → [] rc 0
# =============================================================================
reset
RC=0
OUT=$(bash "$READ" NOPE 2>/dev/null) || RC=$?
if [ "$RC" -eq 0 ] && [ "$OUT" = "[]" ]; then
  pass "i reader on empty/missing ledger → [] rc 0"
else
  fail "i reader empty rc=$RC out=$OUT (want [] / 0)"
fi

# =============================================================================
# (j) reader over N cards → array length N
# =============================================================================
reset
N=3
i=1
while [ "$i" -le "$N" ]; do
  bash "$APPEND" orchestrate CDT-J plan-approve proceed auto null 70 null run-1 "$i" 10 orch "card$i" >/dev/null 2>&1
  i=$((i + 1))
done
RC=0
LEN=$(bash "$READ" CDT-J 2>/dev/null | jq 'length') || RC=$?
if [ "$RC" -eq 0 ] && [ "$LEN" = "$N" ]; then
  pass "j reader over $N cards → array length $N"
else
  fail "j reader length rc=$RC len=$LEN (want $N)"
fi

# =============================================================================
# (k) reader bad argc → 64
# =============================================================================
expect_rc 64 "k1 reader argc=0 → 64" bash "$READ"
expect_rc 64 "k2 reader argc=2 → 64" bash "$READ" CDT-J extra

# =============================================================================
# (l) traversal-rejection for BOTH scripts (../evil → 64, nothing escapes)
# =============================================================================
reset
# would-be traversal target if the guard were absent: $MROOT/.claude/autopilot/../evil.jsonl
# → $MROOT/.claude/evil.jsonl
ESCAPE_TARGET="$TMP/.claude/evil.jsonl"
rm -f "$ESCAPE_TARGET"
expect_rc 64 "l1 writer ticket_id='../evil' → 64" \
  bash "$APPEND" orchestrate "../evil" plan-approve proceed auto null 70 null run-1 1 10 orch "r"
expect_rc 64 "l2 reader ticket_id='../evil' → 64" bash "$READ" "../evil"
# also reject a bare slash and a dot-only id (both outside the charset)
expect_rc 64 "l3 writer ticket_id='a/b' → 64" \
  bash "$APPEND" orchestrate "a/b" plan-approve proceed auto null 70 null run-1 1 10 orch "r"
expect_rc 64 "l4 reader ticket_id='..' → 64" bash "$READ" ".."
if [ ! -e "$ESCAPE_TARGET" ]; then
  pass "l5 no file written/read outside .claude/autopilot ($ESCAPE_TARGET absent)"
else
  fail "l5 traversal escaped: $ESCAPE_TARGET exists"
fi

# =============================================================================
# (m) budget-check.sh: within-budget → rc 0, breached:false, reason:"none"
# =============================================================================
OUT=$(bash "$BUDGET" 3 "$(date +%s)" 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.breached == false and .reason == "none"' >/dev/null 2>&1; then
  pass "m budget-check within-budget rc=0, breached:false, reason:none"
else
  fail "m rc=$RC out=$OUT (want 0 / breached:false / reason:none)"
fi

# =============================================================================
# (n) budget-check.sh: iteration breach via AUTOPILOT_ITERATION_CAP override → rc 6, reason:iteration
# =============================================================================
OUT=$(AUTOPILOT_ITERATION_CAP=2 bash "$BUDGET" 5 "$(date +%s)" 2>/dev/null); RC=$?
if [ "$RC" -eq 6 ] && echo "$OUT" | jq -e '.breached == true and .reason == "iteration" and .blocking_condition == 6' >/dev/null 2>&1; then
  pass "n budget-check iteration breach rc=6, reason:iteration"
else
  fail "n rc=$RC out=$OUT (want 6 / breached:true / reason:iteration)"
fi

# =============================================================================
# (o) budget-check.sh: wall-clock breach via backdated run_start_epoch → rc 6, reason:wall_clock
# =============================================================================
BACKDATED=$(( $(date +%s) - 3000 ))
OUT=$(bash "$BUDGET" 1 "$BACKDATED" 2>/dev/null); RC=$?
if [ "$RC" -eq 6 ] && echo "$OUT" | jq -e '.breached == true and .reason == "wall_clock" and .blocking_condition == 6' >/dev/null 2>&1; then
  pass "o budget-check wall-clock breach rc=6, reason:wall_clock"
else
  fail "o rc=$RC out=$OUT (want 6 / breached:true / reason:wall_clock)"
fi

# =============================================================================
# (p) budget-check.sh: both breach (iteration + wall-clock) → rc 6, reason:both
# =============================================================================
OUT=$(AUTOPILOT_ITERATION_CAP=2 bash "$BUDGET" 5 "$BACKDATED" 2>/dev/null); RC=$?
if [ "$RC" -eq 6 ] && echo "$OUT" | jq -e '.breached == true and .reason == "both" and .blocking_condition == 6' >/dev/null 2>&1; then
  pass "p budget-check both breach rc=6, reason:both"
else
  fail "p rc=$RC out=$OUT (want 6 / breached:true / reason:both)"
fi

# =============================================================================
# (q) budget-check.sh: non-numeric arg → 64
# =============================================================================
expect_rc 64 "q1 non-numeric iteration → 64" bash "$BUDGET" abc "$(date +%s)"
expect_rc 64 "q2 non-numeric run_start_epoch → 64" bash "$BUDGET" 3 abc

# =============================================================================
# (r) budget-check.sh: future run_start_epoch → 64
# =============================================================================
FUTURE=$(( $(date +%s) + 1000 ))
expect_rc 64 "r budget-check future run_start_epoch → 64" bash "$BUDGET" 1 "$FUTURE"

# =============================================================================
# (s) budget-check.sh: wrong argc → 64
# =============================================================================
expect_rc 64 "s1 budget-check argc=0 → 64" bash "$BUDGET"
expect_rc 64 "s2 budget-check argc=1 → 64" bash "$BUDGET" 3
expect_rc 64 "s3 budget-check argc=3 → 64" bash "$BUDGET" 3 100 200

# =============================================================================
# (t) budget-check.sh: env-override caps respected in JSON output
# =============================================================================
OUT=$(AUTOPILOT_ITERATION_CAP=10 AUTOPILOT_WALLCLOCK_CAP=500 bash "$BUDGET" 3 "$(date +%s)" 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.iteration_cap == 10 and .wall_clock_cap_s == 500' >/dev/null 2>&1; then
  pass "t budget-check env-override caps reflected in JSON (iteration_cap=10, wall_clock_cap_s=500)"
else
  fail "t rc=$RC out=$OUT (want iteration_cap=10 / wall_clock_cap_s=500)"
fi

# =============================================================================
# (u) budget-check.sh: JSON shape has all 7 keys
# =============================================================================
OUT=$(bash "$BUDGET" 3 "$(date +%s)" 2>/dev/null)
if echo "$OUT" | jq -e '
  (keys_unsorted | length) == 7
  and has("wall_clock_s") and has("iteration") and has("iteration_cap")
  and has("wall_clock_cap_s") and has("breached") and has("blocking_condition")
  and has("reason")
' >/dev/null 2>&1; then
  pass "u budget-check JSON shape has all 7 keys"
else
  fail "u JSON shape mismatch: $OUT"
fi

# =============================================================================
# (v) parse-flags.sh: flag-only (--autopilot) → enabled,null,flag
# =============================================================================
OUT=$(bash "$PARSE" --autopilot 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.enabled == true and .bump == null and .source == "flag"' >/dev/null 2>&1; then
  pass "v parse-flags flag-only → enabled:true, bump:null, source:flag"
else
  fail "v rc=$RC out=$OUT (want enabled:true/bump:null/source:flag)"
fi

# =============================================================================
# (w) parse-flags.sh: flag+bump (--autopilot=minor) → enabled,minor,flag
# =============================================================================
OUT=$(bash "$PARSE" --autopilot=minor 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.enabled == true and .bump == "minor" and .source == "flag"' >/dev/null 2>&1; then
  pass "w parse-flags flag+bump=minor → enabled:true, bump:minor, source:flag"
else
  fail "w rc=$RC out=$OUT (want enabled:true/bump:minor/source:flag)"
fi

# =============================================================================
# (x) parse-flags.sh: env-only (AUTOPILOT=1) → enabled,null,env
# =============================================================================
OUT=$(AUTOPILOT=1 bash "$PARSE" 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.enabled == true and .bump == null and .source == "env"' >/dev/null 2>&1; then
  pass "x parse-flags env-only AUTOPILOT=1 → enabled:true, bump:null, source:env"
else
  fail "x rc=$RC out=$OUT (want enabled:true/bump:null/source:env)"
fi

# =============================================================================
# (y) parse-flags.sh: flag+env both set → flag wins (--autopilot=major, AUTOPILOT=1)
# =============================================================================
OUT=$(AUTOPILOT=1 bash "$PARSE" --autopilot=major 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.enabled == true and .bump == "major" and .source == "flag"' >/dev/null 2>&1; then
  pass "y parse-flags flag+env both set → flag wins (bump:major, source:flag)"
else
  fail "y rc=$RC out=$OUT (want enabled:true/bump:major/source:flag)"
fi

# =============================================================================
# (z) parse-flags.sh: illegal bump (--autopilot=huge) → exit 64
# =============================================================================
expect_rc 64 "z parse-flags illegal bump --autopilot=huge → 64" bash "$PARSE" --autopilot=huge

# =============================================================================
# (aa) parse-flags.sh: empty bump (--autopilot=) → exit 64
# =============================================================================
expect_rc 64 "aa parse-flags empty bump --autopilot= → 64" bash "$PARSE" --autopilot=

# =============================================================================
# (ab) parse-flags.sh: off (AUTOPILOT=0, no flag) → false,null,none
# =============================================================================
OUT=$(AUTOPILOT=0 bash "$PARSE" 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.enabled == false and .bump == null and .source == "none"' >/dev/null 2>&1; then
  pass "ab parse-flags off AUTOPILOT=0 → enabled:false, bump:null, source:none"
else
  fail "ab rc=$RC out=$OUT (want enabled:false/bump:null/source:none)"
fi

# =============================================================================
# (ac) parse-flags.sh: unset (no flag, no env) → false,null,none
# =============================================================================
OUT=$(env -u AUTOPILOT bash "$PARSE" 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.enabled == false and .bump == null and .source == "none"' >/dev/null 2>&1; then
  pass "ac parse-flags unset (no flag/env) → enabled:false, bump:null, source:none"
else
  fail "ac rc=$RC out=$OUT (want enabled:false/bump:null/source:none)"
fi

# =============================================================================
# (ad) parse-flags.sh: JSON shape has all 6 keys (CDT-223 adds max_loc)
# =============================================================================
OUT=$(bash "$PARSE" --autopilot=patch 2>/dev/null)
if echo "$OUT" | jq -e '
  (keys_unsorted | length) == 6
  and has("enabled") and has("bump") and has("source") and has("council_tier")
  and has("tier") and has("max_loc")
' >/dev/null 2>&1; then
  pass "ad parse-flags JSON shape has all 6 keys"
else
  fail "ad JSON shape mismatch: $OUT"
fi


# =============================================================================
# (ae) resume-state.sh: no matching plan → {"found":false}
# =============================================================================
reset
PLANDIR="$TMP/.claude/plans"
rm -rf "$PLANDIR"
mkdir -p "$PLANDIR"
OUT=$(bash "$RESUME" CDT-RS 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && [ "$OUT" = '{"found":false}' ]; then
  pass "ae resume-state no matching plan → {\"found\":false}"
else
  fail "ae rc=$RC out=$OUT (want 0 / {\"found\":false})"
fi

# =============================================================================
# (af) resume-state.sh: found, recorded state on:true bump:minor
# =============================================================================
rm -rf "$PLANDIR"
mkdir -p "$PLANDIR"
cat > "$PLANDIR/2026-08-04-CDT-RS-plan.md" << 'EOF'
## Tracking
- source: backlog
- ticket_id: CDT-RS
- autopilot_on: true
- autopilot_bump: minor
EOF
OUT=$(bash "$RESUME" CDT-RS 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.found == true and .autopilot_on == true and .autopilot_bump == "minor" and (.plan | test("2026-08-04-CDT-RS-plan.md$"))' >/dev/null 2>&1; then
  pass "af resume-state found, on:true bump:minor"
else
  fail "af rc=$RC out=$OUT (want found:true/on:true/bump:minor)"
fi

# =============================================================================
# (ag) resume-state.sh: found, recorded state on:false (bump always null)
# =============================================================================
rm -rf "$PLANDIR"
mkdir -p "$PLANDIR"
cat > "$PLANDIR/2026-08-04-CDT-RS-plan.md" << 'EOF'
## Tracking
- ticket_id: CDT-RS
- autopilot_on: false
- autopilot_bump: null
EOF
OUT=$(bash "$RESUME" CDT-RS 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.found == true and .autopilot_on == false and .autopilot_bump == null' >/dev/null 2>&1; then
  pass "ag resume-state found, on:false → bump:null"
else
  fail "ag rc=$RC out=$OUT (want found:true/on:false/bump:null)"
fi

# =============================================================================
# (ah) resume-state.sh: found, pre-C8 plan (no autopilot_on line) → on:null
# =============================================================================
rm -rf "$PLANDIR"
mkdir -p "$PLANDIR"
cat > "$PLANDIR/2026-08-04-CDT-RS-plan.md" << 'EOF'
## Tracking
- source: backlog
- ticket_id: CDT-RS
EOF
OUT=$(bash "$RESUME" CDT-RS 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.found == true and .autopilot_on == null and .autopilot_bump == null' >/dev/null 2>&1; then
  pass "ah resume-state found, pre-C8 plan (no autopilot_on) → on:null"
else
  fail "ah rc=$RC out=$OUT (want found:true/on:null/bump:null)"
fi

# =============================================================================
# (ai) resume-state.sh: two matching plans (different date prefixes) → most
# recently modified wins, regardless of filename sort order.
# =============================================================================
rm -rf "$PLANDIR"
mkdir -p "$PLANDIR"
cat > "$PLANDIR/2026-01-01-CDT-RS-old.md" << 'EOF'
## Tracking
- ticket_id: CDT-RS
- autopilot_on: false
EOF
cat > "$PLANDIR/2026-08-04-CDT-RS-new.md" << 'EOF'
## Tracking
- ticket_id: CDT-RS
- autopilot_on: true
- autopilot_bump: major
EOF
# Make the alphabetically-later filename the mtime-older one, so a
# filename-sort implementation and an mtime implementation disagree —
# proves the mtime rule is actually in effect.
touch -t 202001010000 "$PLANDIR/2026-08-04-CDT-RS-new.md"
OUT=$(bash "$RESUME" CDT-RS 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.found == true and (.plan | test("old.md$")) and .autopilot_on == false' >/dev/null 2>&1; then
  pass "ai resume-state multi-match → most recently modified wins"
else
  fail "ai rc=$RC out=$OUT (want plan=...old.md / on:false)"
fi
rm -rf "$PLANDIR"

# =============================================================================
# (aj) resume-state.sh: bad ISSUE-ID (path traversal) → 64
# =============================================================================
expect_rc 64 "aj1 resume-state ISSUE-ID='../evil' → 64" bash "$RESUME" "../evil"
expect_rc 64 "aj2 resume-state --accumulated ISSUE-ID='a/b' → 64" bash "$RESUME" --accumulated "a/b"
expect_rc 64 "aj3 resume-state wrong argc (0) → 64" bash "$RESUME"
expect_rc 64 "aj4 resume-state wrong argc (3) → 64" bash "$RESUME" a b c
expect_rc 64 "aj5 resume-state unknown flag → 64" bash "$RESUME" --bogus CDT-RS

# =============================================================================
# (ak) resume-state.sh --accumulated: 0 cards → 0
# =============================================================================
reset
OUT=$(bash "$RESUME" --accumulated CDT-RSACC 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && [ "$OUT" = "0" ]; then
  pass "ak resume-state --accumulated 0 cards → 0"
else
  fail "ak rc=$RC out=$OUT (want 0)"
fi

# =============================================================================
# (al) resume-state.sh --accumulated: 1 card → its wall_clock_s
# =============================================================================
reset
bash "$APPEND" orchestrate CDT-RSACC plan-approve proceed auto null 70 null run-1 1 42 orch "only" >/dev/null 2>&1
OUT=$(bash "$RESUME" --accumulated CDT-RSACC 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && [ "$OUT" = "42" ]; then
  pass "al resume-state --accumulated 1 card → 42"
else
  fail "al rc=$RC out=$OUT (want 42)"
fi

# =============================================================================
# (am) resume-state.sh --accumulated: N cards with varying wall_clock_s → max
# =============================================================================
reset
bash "$APPEND" orchestrate CDT-RSACC plan-approve proceed auto null 70 null run-1 1 100 orch "c1" >/dev/null 2>&1
bash "$APPEND" orchestrate CDT-RSACC plan-approve proceed auto null 70 null run-1 2 55 orch "c2" >/dev/null 2>&1
bash "$APPEND" orchestrate CDT-RSACC ship-choice merge auto patch 90 null run-1 3 300 orch "c3" >/dev/null 2>&1
OUT=$(bash "$RESUME" --accumulated CDT-RSACC 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && [ "$OUT" = "300" ]; then
  pass "am resume-state --accumulated N cards (100,55,300) → max 300"
else
  fail "am rc=$RC out=$OUT (want 300)"
fi

# =============================================================================
# (an) CDT-126: 15-arg ship-choice card carries council_tier/grading_reason
#      in the frozen M13 position (after blocking_condition, before rationale)
# =============================================================================
reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-T ship-choice halt auto null 0 7 run-1 2 20 orch \
  "council disagreed (council_tier=light)" light "clear-low (files=3, loc=40)")
L=$(ledger CDT-T)
TIER_OK=$(jq -e '
  .council_tier == "light" and .grading_reason == "clear-low (files=3, loc=40)"
  and .max_loc == null
  and (keys_unsorted | index("council_tier")) == (keys_unsorted | index("blocking_condition")) + 1
  and (keys_unsorted | index("max_loc")) == (keys_unsorted | index("grading_reason")) + 1
  and (keys_unsorted | index("rationale")) == (keys_unsorted | index("max_loc")) + 1
' "$L" >/dev/null 2>&1 && echo y || echo n)
if [ "$RC" -eq 0 ] && [ "$TIER_OK" = "y" ]; then
  pass "an 15-arg append: tier fields present in frozen M13 key order"
else
  fail "an rc=$RC keys=$(cat "$L" 2>/dev/null)"
fi

# =============================================================================
# (ao) CDT-126: writer rejections — argc 14, bad tier enum, invariant (c),
#      control-char grading_reason
# =============================================================================
reset
# 14th arg is max_loc, not council_tier. "light" is an invalid max_loc.
expect_rc_err 64 "invalid max_loc" "ao1 argc=14 max_loc=light → 64 invalid max_loc" \
  bash "$APPEND" orchestrate CDT-T ship-choice pr auto patch 90 null run-1 1 10 orch "r" light
expect_rc 64 "ao2 council_tier='bogus' → 64" \
  bash "$APPEND" orchestrate CDT-T ship-choice pr auto patch 90 null run-1 1 10 orch "r" bogus "why"
expect_rc 64 "ao3 invariant (c): tier on plan-approve → 64" \
  bash "$APPEND" orchestrate CDT-T plan-approve proceed auto null 70 null run-1 1 10 orch "r" light "why"
expect_rc 64 "ao4 control-char grading_reason → 64" \
  bash "$APPEND" orchestrate CDT-T ship-choice pr auto patch 90 null run-1 1 10 orch "r" light "$(printf 'a\nb')"

# =============================================================================
# (ap) CDT-126: reader backfills absent tier keys as explicit nulls (M13
#      absent ≡ null) and hard-fails invariant (c) on a corrupt ledger
# =============================================================================
reset
mkdir -p "$AUTODIR"
LEGACY=$(ledger CDT-LEG)
echo '{"schema_version":1,"type":"autopilot_decision","gate":"ship-choice","blocking_condition":null,"rationale":"old","actor":"orch"}' > "$LEGACY"
RC=0
OUT=$(bash "$READ" CDT-LEG 2>/dev/null) || RC=$?
BACKFILL_OK=$(printf '%s' "$OUT" | jq -e '
  (.[0] | has("council_tier")) and (.[0].council_tier == null)
  and (.[0] | has("grading_reason")) and (.[0].grading_reason == null)
  and (.[0] | keys_unsorted | index("council_tier"))
      == (.[0] | keys_unsorted | index("blocking_condition")) + 1
' >/dev/null 2>&1 && echo y || echo n)
if [ "$RC" -eq 0 ] && [ "$BACKFILL_OK" = "y" ]; then
  pass "ap1 reader backfills absent tier keys as nulls in frozen position"
else
  fail "ap1 rc=$RC out=$OUT"
fi

CORRUPT=$(ledger CDT-COR)
echo '{"schema_version":1,"type":"autopilot_decision","gate":"plan-approve","blocking_condition":null,"council_tier":"light","grading_reason":"x","rationale":"r","actor":"orch"}' > "$CORRUPT"
expect_rc 64 "ap2 reader rejects tier on a non-ship-choice card → 64" bash "$READ" CDT-COR

# =============================================================================
# (aq) parse-flags.sh: --council-tier=light → council_tier:light, autopilot unaffected
# =============================================================================
OUT=$(bash "$PARSE" --council-tier=light 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.council_tier == "light" and .enabled == false and .bump == null and .source == "none"' >/dev/null 2>&1; then
  pass "aq parse-flags --council-tier=light → council_tier:light, autopilot untouched"
else
  fail "aq rc=$RC out=$OUT (want council_tier:light, enabled:false/bump:null/source:none)"
fi

# =============================================================================
# (ar) parse-flags.sh: --autopilot=minor --council-tier=skip → both resolve independently
# =============================================================================
OUT=$(bash "$PARSE" --autopilot=minor --council-tier=skip 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.enabled == true and .bump == "minor" and .source == "flag" and .council_tier == "skip"' >/dev/null 2>&1; then
  pass "ar parse-flags --autopilot=minor --council-tier=skip → both flags resolve independently"
else
  fail "ar rc=$RC out=$OUT (want enabled:true/bump:minor/source:flag/council_tier:skip)"
fi

# =============================================================================
# (as) parse-flags.sh: no --council-tier → council_tier:null
# =============================================================================
OUT=$(bash "$PARSE" --autopilot 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.council_tier == null' >/dev/null 2>&1; then
  pass "as parse-flags no --council-tier → council_tier:null"
else
  fail "as rc=$RC out=$OUT (want council_tier:null)"
fi

# =============================================================================
# (at) parse-flags.sh: illegal tier (--council-tier=bogus) → exit 64
# =============================================================================
expect_rc 64 "at parse-flags illegal tier --council-tier=bogus → 64" bash "$PARSE" --council-tier=bogus

# =============================================================================
# (au) parse-flags.sh: bare --council-tier (no value) → exit 64
# =============================================================================
expect_rc 64 "au parse-flags bare --council-tier (no value) → 64" bash "$PARSE" --council-tier

# =============================================================================
# (av) CDT-185: stamp predicate happy — clean ship-choice card #1 → PASS
# =============================================================================
reset
bash "$APPEND" orchestrate CDT-185 ship-choice merge auto patch 90 null run-1 1 10 orch \
  "clean ship" >/dev/null 2>&1
if process_stamps_ok CDT-185; then
  pass "av stamp predicate happy: clean merge card #1 → PASS"
else
  fail "av stamp predicate happy expected PASS; cards=$(bash "$READ" CDT-185 2>/dev/null)"
fi

# also pr decision stamps
reset
bash "$APPEND" orchestrate CDT-185 ship-choice pr auto patch 90 null run-1 1 10 orch \
  "clean pr" >/dev/null 2>&1
if process_stamps_ok CDT-185; then
  pass "av2 stamp predicate happy: clean pr card #1 → PASS"
else
  fail "av2 stamp predicate happy pr expected PASS"
fi

# =============================================================================
# (aw) CDT-185: stamp fail — missing ledger → fail
# =============================================================================
reset
if process_stamps_ok CDT-185-MISSING; then
  fail "aw missing ledger expected stamp FAIL"
else
  pass "aw stamp fail-closed: missing ledger → FAIL"
fi

# =============================================================================
# (ax) CDT-185: stamp fail — empty ledger [] → fail
# =============================================================================
reset
mkdir -p "$AUTODIR"
: > "$(ledger CDT-185-EMPTY)"
if process_stamps_ok CDT-185-EMPTY; then
  fail "ax empty ledger expected stamp FAIL"
else
  pass "ax stamp fail-closed: empty [] → FAIL"
fi

# =============================================================================
# (ay) CDT-185: stamp fail — halt card #1 with blocking_condition=7 → fail
# =============================================================================
reset
bash "$APPEND" orchestrate CDT-185 ship-choice halt auto null 0 7 run-1 1 10 orch \
  "bc7 halt" >/dev/null 2>&1
if process_stamps_ok CDT-185; then
  fail "ay BC7 halt card #1 expected stamp FAIL"
else
  pass "ay stamp fail-closed: blocking_condition=7 → FAIL"
fi

# =============================================================================
# (az) CDT-185: stamp fail — decision=halt (non-clean) → fail
# =============================================================================
reset
# halt with null BC still fails decision∈{pr,merge}
bash "$APPEND" orchestrate CDT-185 ship-choice halt auto null 50 null run-1 1 10 orch \
  "halt no bc" >/dev/null 2>&1
if process_stamps_ok CDT-185; then
  fail "az decision=halt expected stamp FAIL"
else
  pass "az stamp fail-closed: decision=halt → FAIL"
fi

# =============================================================================
# (ba) CDT-185: stamp fail — decided_by=user → fail
# =============================================================================
reset
bash "$APPEND" orchestrate CDT-185 ship-choice merge user patch 90 null run-1 1 10 orch \
  "human merge" >/dev/null 2>&1
if process_stamps_ok CDT-185; then
  fail "ba decided_by=user expected stamp FAIL"
else
  pass "ba stamp fail-closed: decided_by=user → FAIL"
fi

# =============================================================================
# (bb) CDT-185: stamp fail — non-null council_tier on first ship-choice → fail
# =============================================================================
reset
bash "$APPEND" orchestrate CDT-185 ship-choice merge auto patch 90 null run-1 1 10 orch \
  "tier on card1" light "clear-low (files=1, loc=10)" >/dev/null 2>&1
if process_stamps_ok CDT-185; then
  fail "bb non-null council_tier on card #1 expected stamp FAIL"
else
  pass "bb stamp fail-closed: non-null council_tier on first ship-choice → FAIL"
fi

# =============================================================================
# (bc) CDT-185: static claim contract — §3b technical-only / no process phrases
# =============================================================================
if [ ! -f "$SHIP_GATE" ]; then
  fail "bc ship-gate-council.md missing at $SHIP_GATE"
else
  # Extract §3b block (### 3b … next ## heading) for claim-template scoping.
  SEC3B=$(awk '
    /^### 3b\./ { grab=1 }
    grab && /^## / && !/^### / { exit }
    grab { print }
  ' "$SHIP_GATE")
  if [ -z "$SEC3B" ]; then
    fail "bc could not extract §3b from ship-gate-council.md"
  else
    HAS_TECH=$(printf '%s' "$SEC3B" | grep -E -q 'technical-only|narrow claim|process.stamp|process stamp' && echo y || echo n)
    HAS_QA=$(printf '%s' "$SEC3B" | grep -F -q 'QA PASS' && echo y || echo n)
    HAS_10B=$(printf '%s' "$SEC3B" | grep -F -q 'Step-10b' && echo y || echo n)
    HAS_RAW=$(printf '%s' "$SEC3B" | grep -E -q 'MUST NOT inject RAW_ARTIFACTS|MUST NOT.*RAW_ARTIFACTS' && echo y || echo n)
    if [ "$HAS_TECH" = "y" ]; then
      pass "bc1 §3b has technical-only / narrow-claim / process-stamp language"
    else
      fail "bc1 §3b missing technical-only/narrow-claim/process-stamp language"
    fi
    if [ "$HAS_QA" = "n" ] && [ "$HAS_10B" = "n" ]; then
      pass "bc2 §3b claim template has no QA PASS / Step-10b process assertions"
    else
      fail "bc2 §3b still contains process phrases (QA PASS=$HAS_QA Step-10b=$HAS_10B)"
    fi
    if [ "$HAS_RAW" = "y" ]; then
      pass "bc3 §3b forbids RAW_ARTIFACTS injection"
    else
      fail "bc3 §3b missing RAW_ARTIFACTS forbid"
    fi
  fi
fi

# =============================================================================
# (bd) CDT-185: procedure cites stamp pre-flight + M14(a) CDT-185
# =============================================================================
if [ -f "$SHIP_GATE" ] \
  && grep -q 'Process-stamp pre-flight' "$SHIP_GATE" \
  && grep -q 'CDT-185' "$SHIP_GATE" \
  && grep -q 'Agree without process stamps' "$SHIP_GATE"; then
  pass "bd ship-gate-council.md cites stamp pre-flight + CDT-185 + §7 stamp boundary"
else
  fail "bd procedure missing stamp pre-flight / CDT-185 / §7 stamp boundary"
fi

# =============================================================================
# (be) CDT-195: parse-flags --autopilot=master → enabled,master,flag
# =============================================================================
OUT=$(bash "$PARSE" --autopilot=master 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.enabled == true and .bump == "master" and .source == "flag"' >/dev/null 2>&1; then
  pass "be parse-flags --autopilot=master → enabled:true, bump:master, source:flag"
else
  fail "be rc=$RC out=$OUT (want enabled:true/bump:master/source:flag)"
fi

# =============================================================================
# (bf) CDT-195: illegal/empty bump still 64; error lists patch,minor,major,master
# =============================================================================
ERR=$(bash "$PARSE" --autopilot=huge 2>&1 >/dev/null) || true
RC=$(rc_of bash "$PARSE" --autopilot=huge)
if [ "$RC" -eq 64 ] \
  && echo "$ERR" | grep -q 'patch' \
  && echo "$ERR" | grep -q 'minor' \
  && echo "$ERR" | grep -q 'major' \
  && echo "$ERR" | grep -q 'master'; then
  pass "bf1 parse-flags illegal bump → 64 and error lists patch,minor,major,master"
else
  fail "bf1 rc=$RC err=$ERR (want 64 + four legal tokens)"
fi
ERR=$(bash "$PARSE" --autopilot= 2>&1 >/dev/null) || true
RC=$(rc_of bash "$PARSE" --autopilot=)
if [ "$RC" -eq 64 ] \
  && echo "$ERR" | grep -q 'patch' \
  && echo "$ERR" | grep -q 'minor' \
  && echo "$ERR" | grep -q 'major' \
  && echo "$ERR" | grep -q 'master'; then
  pass "bf2 parse-flags empty bump → 64 and error lists patch,minor,major,master"
else
  fail "bf2 rc=$RC err=$ERR (want 64 + four legal tokens)"
fi

# =============================================================================
# (bg) CDT-195: env AUTOPILOT never carries master (only 1|true enable)
# =============================================================================
OUT=$(AUTOPILOT=master bash "$PARSE" 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.enabled == false and .bump == null and .source == "none"' >/dev/null 2>&1; then
  pass "bg1 parse-flags AUTOPILOT=master → disabled (env cannot set master)"
else
  fail "bg1 rc=$RC out=$OUT (want enabled:false/bump:null/source:none)"
fi
OUT=$(AUTOPILOT=1 bash "$PARSE" 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.enabled == true and .bump == null and .source == "env"' >/dev/null 2>&1; then
  pass "bg2 parse-flags AUTOPILOT=1 still → enabled,null,env (regression)"
else
  fail "bg2 rc=$RC out=$OUT (want enabled:true/bump:null/source:env)"
fi

# =============================================================================
# (bh) CDT-195: release tokens still accepted (=patch|minor|major) + bare flag
# =============================================================================
for tok in patch minor major; do
  OUT=$(bash "$PARSE" --autopilot="$tok" 2>/dev/null); RC=$?
  if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e --arg t "$tok" '.enabled == true and .bump == $t and .source == "flag"' >/dev/null 2>&1; then
    pass "bh1 parse-flags --autopilot=$tok → bump:$tok (regression)"
  else
    fail "bh1 --autopilot=$tok rc=$RC out=$OUT"
  fi
done
OUT=$(bash "$PARSE" --autopilot 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.enabled == true and .bump == null and .source == "flag"' >/dev/null 2>&1; then
  pass "bh2 parse-flags bare --autopilot → enabled,null,flag (regression)"
else
  fail "bh2 rc=$RC out=$OUT (want enabled:true/bump:null/source:flag)"
fi

# =============================================================================
# (bi) CDT-195: append-card accepts master on ship-choice; rejects on non-ship
# =============================================================================
reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-195 ship-choice merge auto master 90 null run-1 1 10 orch "land-no-release")
L=$(ledger CDT-195)
if [ "$RC" -eq 0 ] && [ -f "$L" ] \
  && jq -e '.[0].bump == "master" and .[0].gate == "ship-choice"' < <(jq -s . "$L") >/dev/null 2>&1; then
  pass "bi1 append-card bump=master on ship-choice → 0, card bump:master"
else
  fail "bi1 rc=$RC ledger=$(cat "$L" 2>/dev/null)"
fi
expect_rc 64 "bi2 append-card bump=master on gate=scope-confirm → 64" \
  bash "$APPEND" orchestrate CDT-195 scope-confirm proceed auto master 90 null run-1 1 10 orch "bad"

# =============================================================================
# (bj) CDT-195: resume-state autopilot_bump: master → JSON "master"
# =============================================================================
reset
PLANDIR="$TMP/.claude/plans"
rm -rf "$PLANDIR"
mkdir -p "$PLANDIR"
cat > "$PLANDIR/2026-08-10-CDT-195RS-plan.md" <<'EOF'
# plan
## Tracking
- source: linear
- ticket_id: CDT-195RS
- autopilot_on: true
- autopilot_bump: master
EOF
OUT=$(bash "$RESUME" CDT-195RS 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.found == true and .autopilot_on == true and .autopilot_bump == "master"' >/dev/null 2>&1; then
  pass "bj resume-state autopilot_bump: master → bump:master"
else
  fail "bj rc=$RC out=$OUT (want found:true/on:true/bump:master)"
fi

# =============================================================================
# (bk) CDT-206: no --tier → tier:null, exit 0
# =============================================================================
OUT=$(bash "$PARSE" 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e 'has("tier") and .tier == null' >/dev/null 2>&1; then
  pass "bk parse-flags no --tier → tier:null"
else
  fail "bk rc=$RC out=$OUT (want has(tier) and tier:null, rc=0)"
fi

# =============================================================================
# (bl) CDT-206: --tier=light → tier:light
# =============================================================================
OUT=$(bash "$PARSE" --tier=light 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.tier == "light"' >/dev/null 2>&1; then
  pass "bl parse-flags --tier=light → tier:light"
else
  fail "bl rc=$RC out=$OUT (want tier:light)"
fi

# =============================================================================
# (bm) CDT-206: --tier=standard → tier:standard
# =============================================================================
OUT=$(bash "$PARSE" --tier=standard 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.tier == "standard"' >/dev/null 2>&1; then
  pass "bm parse-flags --tier=standard → tier:standard"
else
  fail "bm rc=$RC out=$OUT (want tier:standard)"
fi

# =============================================================================
# (bn) CDT-206: --tier=full → tier:full
# =============================================================================
OUT=$(bash "$PARSE" --tier=full 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.tier == "full"' >/dev/null 2>&1; then
  pass "bn parse-flags --tier=full → tier:full"
else
  fail "bn rc=$RC out=$OUT (want tier:full)"
fi

# =============================================================================
# (bo) CDT-206: --tier=light --council-tier=full → independent
# =============================================================================
OUT=$(bash "$PARSE" --tier=light --council-tier=full 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.tier == "light" and .council_tier == "full"' >/dev/null 2>&1; then
  pass "bo parse-flags --tier=light --council-tier=full → independent"
else
  fail "bo rc=$RC out=$OUT (want tier:light, council_tier:full)"
fi

# =============================================================================
# (bp) CDT-206: --council-tier=light --tier=full → reverse independence
# =============================================================================
OUT=$(bash "$PARSE" --council-tier=light --tier=full 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.tier == "full" and .council_tier == "light"' >/dev/null 2>&1; then
  pass "bp parse-flags --council-tier=light --tier=full → reverse independence"
else
  fail "bp rc=$RC out=$OUT (want tier:full, council_tier:light)"
fi

# =============================================================================
# (bq) CDT-206: --autopilot=minor --tier=standard --council-tier=skip → all three independent
# =============================================================================
OUT=$(bash "$PARSE" --autopilot=minor --tier=standard --council-tier=skip 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.enabled == true and .bump == "minor" and .source == "flag" and .tier == "standard" and .council_tier == "skip"' >/dev/null 2>&1; then
  pass "bq parse-flags --autopilot=minor --tier=standard --council-tier=skip → all three independent"
else
  fail "bq rc=$RC out=$OUT (want enabled:true/bump:minor/source:flag/tier:standard/council_tier:skip)"
fi

# =============================================================================
# (br)–(bu) CDT-206: illegal --tier values → exit 64
# =============================================================================
expect_rc 64 "br parse-flags illegal --tier=skip → 64" bash "$PARSE" --tier=skip
expect_rc 64 "bs parse-flags illegal --tier=bogus → 64" bash "$PARSE" --tier=bogus
expect_rc 64 "bt parse-flags illegal --tier=std → 64" bash "$PARSE" --tier=std
expect_rc 64 "bu parse-flags illegal --tier=max → 64" bash "$PARSE" --tier=max

# =============================================================================
# (bv) CDT-206: empty --tier= → exit 64
# =============================================================================
expect_rc 64 "bv parse-flags empty --tier= → 64" bash "$PARSE" --tier=

# =============================================================================
# (bw) CDT-206: bare --tier → exit 64
# =============================================================================
expect_rc 64 "bw parse-flags bare --tier (no value) → 64" bash "$PARSE" --tier

# =============================================================================
# (bx) CDT-206: space form --tier light (two argv) → exit 64
# =============================================================================
expect_rc 64 "bx parse-flags space form --tier light → 64" bash "$PARSE" --tier light

# =============================================================================
# (by) CDT-206: --tier=LIGHT (case) → exit 64
# =============================================================================
expect_rc 64 "by parse-flags --tier=LIGHT → 64" bash "$PARSE" --tier=LIGHT

# =============================================================================
# (bz) CDT-206: --tier=Full (case) → exit 64
# =============================================================================
expect_rc 64 "bz parse-flags --tier=Full → 64" bash "$PARSE" --tier=Full

# =============================================================================
# (ca) CDT-206: duplicate --tier=full --tier=full → exit 64
# =============================================================================
expect_rc 64 "ca parse-flags duplicate --tier=full --tier=full → 64" bash "$PARSE" --tier=full --tier=full

# =============================================================================
# (cb) CDT-206: duplicate --tier=light --tier=standard → exit 64
# =============================================================================
expect_rc 64 "cb parse-flags duplicate --tier=light --tier=standard → 64" bash "$PARSE" --tier=light --tier=standard

# =============================================================================
# (cc) CDT-206: mixed argv --autopilot --tier=full --council-tier=light --resume-ship
# =============================================================================
OUT=$(bash "$PARSE" CDT-206 --autopilot --tier=full --council-tier=light --resume-ship 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.tier == "full" and .council_tier == "light" and .enabled == true and .bump == null and .source == "flag"' >/dev/null 2>&1; then
  pass "cc parse-flags mixed argv --tier=full; other flags unchanged; --resume-ship ignored"
else
  fail "cc rc=$RC out=$OUT (want tier:full, council_tier:light, enabled:true/bump:null/source:flag)"
fi

# =============================================================================
# (cd) WP 1-08 Task 2 — SPEC-033 AC E: CDV-30 vs CDV-30-C1 is an EXACT
# Tracking ticket_id match (plan-resolve.sh), never a prefix/substring match.
# =============================================================================
reset
PLANDIR="$TMP/.claude/plans"
rm -rf "$PLANDIR"
mkdir -p "$PLANDIR"
cat > "$PLANDIR/2026-09-28-CDV-30-C1-plan.md" << 'EOF'
## Tracking
- ticket_id: CDV-30-C1
- autopilot_on: true
- autopilot_bump: patch
EOF
OUT=$(bash "$RESUME" CDV-30 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && [ "$OUT" = '{"found":false}' ]; then
  pass "cd1 resume-state CDV-30 query, only CDV-30-C1 plan on disk → found:false"
else
  fail "cd1 rc=$RC out=$OUT (want 0 / {\"found\":false})"
fi

cat > "$PLANDIR/2026-09-28-CDV-30-plan.md" << 'EOF'
## Tracking
- ticket_id: CDV-30
- autopilot_on: true
- autopilot_bump: minor
EOF
OUT=$(bash "$RESUME" CDV-30 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
  .found == true and .autopilot_on == true and .autopilot_bump == "minor"
  and (.plan | test("CDV-30-plan.md$"))
' >/dev/null 2>&1; then
  pass "cd2 resume-state CDV-30 query, parent plan added → parent found (not the -C1 child)"
else
  fail "cd2 rc=$RC out=$OUT (want found:true/plan=...CDV-30-plan.md/bump:minor)"
fi
rm -rf "$PLANDIR"

# =============================================================================
# (ce) WP 1-08 Task 2 — SPEC-033 AC E: a `- autopilot_on:` line OUTSIDE
# `## Tracking` is ignored; only the Tracking section's own copy counts.
# =============================================================================
mkdir -p "$PLANDIR"
cat > "$PLANDIR/2026-09-28-CDT-CE-plan.md" << 'EOF'
## Tracking
- ticket_id: CDT-CE

## Notes
- autopilot_on: true
- autopilot_bump: major
EOF
OUT=$(bash "$RESUME" CDT-CE 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
  .found == true and .autopilot_on == null and .autopilot_bump == null
' >/dev/null 2>&1; then
  pass "ce resume-state ignores autopilot_on/autopilot_bump outside ## Tracking"
else
  fail "ce rc=$RC out=$OUT (want found:true/on:null/bump:null)"
fi
rm -rf "$PLANDIR"

# =============================================================================
# (cf) WP 1-08 Task 2 — SPEC-033 AC E / D11: a plan with no `ticket_id:`
# line at all (legacy plan) → found:false.
# =============================================================================
mkdir -p "$PLANDIR"
cat > "$PLANDIR/2026-09-28-CDT-CF-plan.md" << 'EOF'
## Tracking
- source: backlog
- autopilot_on: true
- autopilot_bump: patch
EOF
OUT=$(bash "$RESUME" CDT-CF 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && [ "$OUT" = '{"found":false}' ]; then
  pass "cf resume-state legacy plan (no ticket_id:) → found:false"
else
  fail "cf rc=$RC out=$OUT (want 0 / {\"found\":false})"
fi
rm -rf "$PLANDIR"

# =============================================================================
# (cg) WP 1-08 Task 2 — SPEC-033 AC E / C1: a plan that lives ONLY under a
# worktree's own .claude/plans (not $MROOT's) is found when the script runs
# inside that worktree.
# =============================================================================
git -c user.email=t@t.invalid -c user.name=t commit -q --allow-empty -m "wp-1-08 T2 worktree fixture root" >/dev/null 2>&1
WTDIR="${TMP}-wt-cg"
rm -rf "$WTDIR"
if git worktree add -q -b wp108-t2-cg "$WTDIR" >/dev/null 2>&1; then
  mkdir -p "$WTDIR/.claude/plans"
  cat > "$WTDIR/.claude/plans/2026-09-28-CDT-CG-plan.md" << 'EOF'
## Tracking
- ticket_id: CDT-CG
- autopilot_on: false
EOF
  OUT=$(cd "$WTDIR" && bash "$RESUME" CDT-CG 2>/dev/null); RC=$?
  if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
    .found == true and .autopilot_on == false
    and (.plan | test("CDT-CG-plan.md$"))
  ' >/dev/null 2>&1; then
    pass "cg resume-state finds a worktree-toplevel-only plan from inside that worktree"
  else
    fail "cg rc=$RC out=$OUT (want found:true/on:false/plan=...CDT-CG-plan.md)"
  fi
  git worktree remove -f "$WTDIR" >/dev/null 2>&1
else
  fail "cg git worktree add failed — cannot exercise worktree-toplevel lookup"
fi
rm -rf "$WTDIR"

# =============================================================================
# (ch) WP 1-08 Task 2 — SPEC-033 AC E: --accumulated / --iteration print `0`
# on a read-cards.sh failure (corrupt ledger), never a propagated non-zero
# exit.
# =============================================================================
reset
mkdir -p "$AUTODIR"
printf 'not valid jsonl\n' > "$(ledger CDT-RSBAD)"
OUT=$(bash "$RESUME" --accumulated CDT-RSBAD 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && [ "$OUT" = "0" ]; then
  pass "ch1 resume-state --accumulated 0 on a read-cards.sh failure (corrupt ledger)"
else
  fail "ch1 rc=$RC out=$OUT (want 0)"
fi
OUT=$(bash "$RESUME" --iteration CDT-RSBAD 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && [ "$OUT" = "0" ]; then
  pass "ch2 resume-state --iteration 0 on a read-cards.sh failure (corrupt ledger)"
else
  fail "ch2 rc=$RC out=$OUT (want 0)"
fi
reset

# =============================================================================
# (ci) WP 1-08 Task 2 — SPEC-033 C2: resume-state.sh --iteration — 0 with no
# cards; the max recorded budget.iteration across N cards otherwise.
# =============================================================================
reset
OUT=$(bash "$RESUME" --iteration CDT-RSITER 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && [ "$OUT" = "0" ]; then
  pass "ci1 resume-state --iteration 0 cards → 0"
else
  fail "ci1 rc=$RC out=$OUT (want 0)"
fi

bash "$APPEND" orchestrate CDT-RSITER plan-approve proceed auto null 70 null run-1 3 100 orch "c1" >/dev/null 2>&1
bash "$APPEND" orchestrate CDT-RSITER plan-approve proceed auto null 70 null run-1 7 55 orch "c2" >/dev/null 2>&1
bash "$APPEND" orchestrate CDT-RSITER ship-choice merge auto patch 90 null run-1 2 300 orch "c3" >/dev/null 2>&1
OUT=$(bash "$RESUME" --iteration CDT-RSITER 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && [ "$OUT" = "7" ]; then
  pass "ci2 resume-state --iteration N cards (3,7,2) → max 7"
else
  fail "ci2 rc=$RC out=$OUT (want 7)"
fi

# --- CDT-223 T1 parse-flags max_loc ---
# =============================================================================
# omit → null; numeric → JSON number; unbound → JSON string; junk → 64;
# duplicate (same-value or different-value) → 64 (SPEC-033 M16 / C8, WP 1-08:
# was last-wins); independence; 6-key JSON; env-ignore.
# =============================================================================

# omit → max_loc:null
OUT=$(bash "$PARSE" 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e 'has("max_loc") and .max_loc == null' >/dev/null 2>&1; then
  pass "cdt223-t1 omit --max-loc → max_loc:null"
else
  fail "cdt223-t1 omit rc=$RC out=$OUT (want max_loc:null, rc=0)"
fi

# numeric → JSON number (not string)
OUT=$(bash "$PARSE" --max-loc=4000 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.max_loc == 4000 and (.max_loc | type) == "number"' >/dev/null 2>&1; then
  pass "cdt223-t1 --max-loc=4000 → JSON number 4000"
else
  fail "cdt223-t1 numeric rc=$RC out=$OUT (want number 4000)"
fi

OUT=$(bash "$PARSE" --max-loc=1 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.max_loc == 1 and (.max_loc | type) == "number"' >/dev/null 2>&1; then
  pass "cdt223-t1 --max-loc=1 → JSON number 1"
else
  fail "cdt223-t1 min-numeric rc=$RC out=$OUT (want number 1)"
fi

# unbound → JSON string (case-sensitive)
OUT=$(bash "$PARSE" --max-loc=unbound 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.max_loc == "unbound" and (.max_loc | type) == "string"' >/dev/null 2>&1; then
  pass "cdt223-t1 --max-loc=unbound → JSON string unbound"
else
  fail "cdt223-t1 unbound rc=$RC out=$OUT (want string unbound)"
fi

# junk / 0 / negative / UNBOUND/off/none/unlimited/inf → 64, stderr, no success JSON
for junk in bogus 0 -1 UNBOUND off none unlimited inf; do
  OUT=$(bash "$PARSE" --max-loc="$junk" 2>/dev/null); RC=$?
  ERR=$(bash "$PARSE" --max-loc="$junk" 2>&1 >/dev/null) || true
  if [ "$RC" -eq 64 ] && [ -z "$OUT" ] && [ -n "$ERR" ]; then
    pass "cdt223-t1 junk --max-loc=$junk → 64, no success JSON, stderr"
  else
    fail "cdt223-t1 junk --max-loc=$junk rc=$RC out=$OUT err=$ERR"
  fi
done

# empty --max-loc=
OUT=$(bash "$PARSE" --max-loc= 2>/dev/null); RC=$?
ERR=$(bash "$PARSE" --max-loc= 2>&1 >/dev/null) || true
if [ "$RC" -eq 64 ] && [ -z "$OUT" ] && [ -n "$ERR" ]; then
  pass "cdt223-t1 empty --max-loc= → 64, no success JSON, stderr"
else
  fail "cdt223-t1 empty rc=$RC out=$OUT err=$ERR"
fi

# bare --max-loc
OUT=$(bash "$PARSE" --max-loc 2>/dev/null); RC=$?
ERR=$(bash "$PARSE" --max-loc 2>&1 >/dev/null) || true
if [ "$RC" -eq 64 ] && [ -z "$OUT" ] && [ -n "$ERR" ]; then
  pass "cdt223-t1 bare --max-loc → 64, no success JSON, stderr"
else
  fail "cdt223-t1 bare rc=$RC out=$OUT err=$ERR"
fi

# space form --max-loc n
OUT=$(bash "$PARSE" --max-loc 4000 2>/dev/null); RC=$?
ERR=$(bash "$PARSE" --max-loc 4000 2>&1 >/dev/null) || true
if [ "$RC" -eq 64 ] && [ -z "$OUT" ] && [ -n "$ERR" ]; then
  pass "cdt223-t1 space form --max-loc 4000 → 64, no success JSON, stderr"
else
  fail "cdt223-t1 space rc=$RC out=$OUT err=$ERR"
fi

# duplicate --max-loc → 64 (SPEC-033 M16 / C8, WP 1-08: was last-wins,
# same-value and different-value both now malformed, like --tier)
expect_rc 64 "cdt223-t1 duplicate same-value --max-loc=4000 --max-loc=4000 → 64" \
  bash "$PARSE" --max-loc=4000 --max-loc=4000

expect_rc 64 "cdt223-t1 duplicate same-value --max-loc=unbound --max-loc=unbound → 64" \
  bash "$PARSE" --max-loc=unbound --max-loc=unbound

expect_rc 64 "cdt223-t1 duplicate different-value --max-loc=4000 --max-loc=unbound → 64" \
  bash "$PARSE" --max-loc=4000 --max-loc=unbound

expect_rc 64 "cdt223-t1 duplicate different-value --max-loc=unbound --max-loc=2000 → 64" \
  bash "$PARSE" --max-loc=unbound --max-loc=2000

# independence of --autopilot / --council-tier / --tier
OUT=$(bash "$PARSE" --autopilot=minor --council-tier=skip --tier=light --max-loc=4000 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
  .enabled == true and .bump == "minor" and .source == "flag"
  and .council_tier == "skip" and .tier == "light"
  and .max_loc == 4000 and (.max_loc | type) == "number"
' >/dev/null 2>&1; then
  pass "cdt223-t1 independence: all four flags resolve without writing each other"
else
  fail "cdt223-t1 independence rc=$RC out=$OUT"
fi

OUT=$(bash "$PARSE" --max-loc=unbound 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
  .enabled == false and .bump == null and .source == "none"
  and .council_tier == null and .tier == null
  and .max_loc == "unbound" and (.max_loc | type) == "string"
' >/dev/null 2>&1; then
  pass "cdt223-t1 --max-loc=unbound alone does not enable other flags"
else
  fail "cdt223-t1 max_loc-alone rc=$RC out=$OUT"
fi

OUT=$(bash "$PARSE" --tier=light --council-tier=full --autopilot 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
  .tier == "light" and .council_tier == "full" and .enabled == true
  and has("max_loc") and .max_loc == null
' >/dev/null 2>&1; then
  pass "cdt223-t1 other flags omit --max-loc → max_loc:null"
else
  fail "cdt223-t1 other-flags-omit rc=$RC out=$OUT"
fi

# 6-key JSON with max_loc set
OUT=$(bash "$PARSE" --max-loc=4000 2>/dev/null)
if echo "$OUT" | jq -e '
  (keys_unsorted | length) == 6
  and has("enabled") and has("bump") and has("source") and has("council_tier")
  and has("tier") and has("max_loc")
' >/dev/null 2>&1; then
  pass "cdt223-t1 --max-loc=4000 JSON has all 6 keys"
else
  fail "cdt223-t1 6-key JSON mismatch: $OUT"
fi

# MUST NOT read MAX_LOC / AUTOPILOT_MAX_LOC
OUT=$(MAX_LOC=4000 AUTOPILOT_MAX_LOC=unbound env -u AUTOPILOT bash "$PARSE" 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e 'has("max_loc") and .max_loc == null and .enabled == false' >/dev/null 2>&1; then
  pass "cdt223-t1 env MAX_LOC/AUTOPILOT_MAX_LOC ignored → max_loc:null"
else
  fail "cdt223-t1 env-ignore omit rc=$RC out=$OUT (want max_loc:null)"
fi

OUT=$(MAX_LOC=999 AUTOPILOT_MAX_LOC=unbound bash "$PARSE" --max-loc=4000 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.max_loc == 4000 and (.max_loc | type) == "number"' >/dev/null 2>&1; then
  pass "cdt223-t1 env does not override --max-loc=4000"
else
  fail "cdt223-t1 env-ignore flag rc=$RC out=$OUT (want number 4000)"
fi

# --- CDT-223 T2 loc-exclude ---
# SPEC-033 M15 arms 1–2: lockfile/snap/prefix excluded; linguist-generated=true
# excluded; =false counted; missing attrs → built-in only; src/vendor/x counted;
# usage 64. Helper does NOT classify test files (arm 3 is the caller).
LOC_EXCLUDE="$SCRIPT_DIR/loc-exclude.sh"
rm -f .gitattributes

# lockfile basenames (exact), nested and ./ stripped
for lf in package-lock.json yarn.lock pnpm-lock.yaml bun.lock bun.lockb \
          Cargo.lock composer.lock Gemfile.lock poetry.lock Pipfile.lock \
          uv.lock flake.lock go.sum; do
  expect_rc 0 "cdt223-t2 lockfile $lf excluded" bash "$LOC_EXCLUDE" is-excluded "$lf"
  expect_rc 0 "cdt223-t2 lockfile dir/$lf excluded" bash "$LOC_EXCLUDE" is-excluded "dir/$lf"
  expect_rc 0 "cdt223-t2 lockfile ./$lf excluded" bash "$LOC_EXCLUDE" is-excluded "./$lf"
done

# snap glob (basename)
expect_rc 0 "cdt223-t2 snap foo.snap excluded" bash "$LOC_EXCLUDE" is-excluded foo.snap
expect_rc 0 "cdt223-t2 snap dir/bar.snap excluded" bash "$LOC_EXCLUDE" is-excluded dir/bar.snap
expect_rc 0 "cdt223-t2 snap ./baz.snap excluded" bash "$LOC_EXCLUDE" is-excluded ./baz.snap
expect_rc 1 "cdt223-t2 snap foo.snap.bak counted" bash "$LOC_EXCLUDE" is-excluded foo.snap.bak
expect_rc 1 "cdt223-t2 snap foo.SNAP counted" bash "$LOC_EXCLUDE" is-excluded foo.SNAP

# vendored prefixes (after stripping ./); mid-path does NOT match
for pfx in vendor third_party node_modules; do
  expect_rc 0 "cdt223-t2 prefix $pfx/x excluded" bash "$LOC_EXCLUDE" is-excluded "$pfx/x"
  expect_rc 0 "cdt223-t2 prefix $pfx exact excluded" bash "$LOC_EXCLUDE" is-excluded "$pfx"
  expect_rc 0 "cdt223-t2 prefix ./$pfx/x excluded" bash "$LOC_EXCLUDE" is-excluded "./$pfx/x"
  expect_rc 1 "cdt223-t2 mid-path src/$pfx/x counted" bash "$LOC_EXCLUDE" is-excluded "src/$pfx/x"
done
# nested under vendor/ (arm 2 starts-with vendor/; * in case matches /)
expect_rc 0 "cdt223-t2 prefix vendor/pkg/foo.go nested excluded" bash "$LOC_EXCLUDE" is-excluded vendor/pkg/foo.go

# missing attrs → built-in only
rm -f .gitattributes
expect_rc 1 "cdt223-t2 missing-attrs src/foo.go counted" bash "$LOC_EXCLUDE" is-excluded src/foo.go
expect_rc 0 "cdt223-t2 missing-attrs go.sum still excluded" bash "$LOC_EXCLUDE" is-excluded go.sum

# linguist-generated=true / set excluded; =false counted (non-builtin)
printf '%s\n' 'gen.go linguist-generated=true' > .gitattributes
expect_rc 0 "cdt223-t2 linguist-generated=true excluded" bash "$LOC_EXCLUDE" is-excluded gen.go
printf '%s\n' 'set.go linguist-generated' > .gitattributes
expect_rc 0 "cdt223-t2 linguist-generated set excluded" bash "$LOC_EXCLUDE" is-excluded set.go
printf '%s\n' 'plain.go linguist-generated=false' > .gitattributes
expect_rc 1 "cdt223-t2 linguist-generated=false counted" bash "$LOC_EXCLUDE" is-excluded plain.go

# union: lockfile stays excluded even when linguist-generated=false
printf '%s\n' 'go.sum linguist-generated=false' > .gitattributes
expect_rc 0 "cdt223-t2 lockfile union beats linguist-generated=false" bash "$LOC_EXCLUDE" is-excluded go.sum

# *.pb.go / *_gen.* NOT built-in (attrs can still exclude)
rm -f .gitattributes
expect_rc 1 "cdt223-t2 foo.pb.go counted (not built-in)" bash "$LOC_EXCLUDE" is-excluded foo.pb.go
expect_rc 1 "cdt223-t2 foo_gen.go counted (not built-in)" bash "$LOC_EXCLUDE" is-excluded foo_gen.go
expect_rc 1 "cdt223-t2 foo_gen.bar counted (not built-in)" bash "$LOC_EXCLUDE" is-excluded foo_gen.bar
printf '%s\n' '*.pb.go linguist-generated' > .gitattributes
expect_rc 0 "cdt223-t2 foo.pb.go excluded via attrs" bash "$LOC_EXCLUDE" is-excluded foo.pb.go
rm -f .gitattributes

# arm 3 stays with caller — helper does NOT classify test/spec paths
expect_rc 1 "cdt223-t2 foo_test.go counted (not classified)" bash "$LOC_EXCLUDE" is-excluded foo_test.go
expect_rc 1 "cdt223-t2 tests/foo.go counted (not classified)" bash "$LOC_EXCLUDE" is-excluded tests/foo.go
expect_rc 1 "cdt223-t2 specs/bar.md counted (not classified)" bash "$LOC_EXCLUDE" is-excluded specs/bar.md

# malformed .gitattributes → arm 1 empty; built-in still runs; never halt
printf '%s\n' '[[[' > .gitattributes
expect_rc 1 "cdt223-t2 malformed attrs src/foo.go counted" bash "$LOC_EXCLUDE" is-excluded src/foo.go
expect_rc 0 "cdt223-t2 malformed attrs yarn.lock excluded" bash "$LOC_EXCLUDE" is-excluded yarn.lock
rm -f .gitattributes

# fail-open on git check-attr errors (never exit 2)
expect_rc 1 "cdt223-t2 git-fail-open non-builtin counted" env GIT_DIR=/dev/null bash "$LOC_EXCLUDE" is-excluded src/foo.go
expect_rc 0 "cdt223-t2 git-fail-open lockfile still excluded" env GIT_DIR=/dev/null bash "$LOC_EXCLUDE" is-excluded go.sum
failopen_rc=$(rc_of env GIT_DIR=/dev/null bash "$LOC_EXCLUDE" is-excluded src/foo.go)
if [ "$failopen_rc" -ne 2 ]; then
  pass "cdt223-t2 git-fail-open MUST NOT exit 2 (rc=$failopen_rc)"
else
  fail "cdt223-t2 git-fail-open exited 2"
fi

# usage 64
expect_rc 64 "cdt223-t2 usage no-args" bash "$LOC_EXCLUDE"
expect_rc 64 "cdt223-t2 usage missing path" bash "$LOC_EXCLUDE" is-excluded
expect_rc 64 "cdt223-t2 usage extra args" bash "$LOC_EXCLUDE" is-excluded foo bar
expect_rc 64 "cdt223-t2 usage bad command" bash "$LOC_EXCLUDE" exclude foo
expect_rc 64 "cdt223-t2 usage empty path" bash "$LOC_EXCLUDE" is-excluded ""

# W3-36: filter batches one check-attr --stdin and uses the cwd worktree's attrs.
# Three non-builtin paths → one check-attr. Three is-excluded calls → three.
# Negative control: the counter moves, so a batched call that looped would be 3.
printf '%s\n' 'gen.go linguist-generated=true' 'plain.go linguist-generated=false' > .gitattributes
REAL_GIT=$(command -v git)
ATTR_COUNT=$(mktemp "${TMPDIR:-/tmp}/loc-attr-count.XXXXXX")
: >"$ATTR_COUNT"
GITWRAP=$(mktemp -d "${TMPDIR:-/tmp}/loc-gitwrap.XXXXXX")
cat >"$GITWRAP/git" <<WRAP
#!/bin/sh
for a in "\$@"; do
  if [ "\$a" = "check-attr" ]; then
    printf 'x\n' >>"$ATTR_COUNT"
    break
  fi
done
exec "$REAL_GIT" "\$@"
WRAP
chmod +x "$GITWRAP/git"
# bash 3.2 misparses a heredoc inside $() — capture via a function.
loc_filter_in() { PATH="$GITWRAP:$PATH" bash "$LOC_EXCLUDE" filter <<'EOF'
gen.go
plain.go
src/other.go
EOF
}
FILTER_OUT=$(loc_filter_in)
FILTER_RC=$?
ATTR_N=$(wc -l < "$ATTR_COUNT" | tr -d ' ')
if [ "$FILTER_RC" -eq 0 ] && [ "$ATTR_N" -eq 1 ] \
  && printf '%s\n' "$FILTER_OUT" | grep -qx 'gen.go	0' \
  && printf '%s\n' "$FILTER_OUT" | grep -qx 'plain.go	1' \
  && printf '%s\n' "$FILTER_OUT" | grep -qx 'src/other.go	1'; then
  pass "w3-36 filter: one check-attr for 3 paths; worktree attrs honored"
else
  fail "w3-36 filter rc=$FILTER_RC attr_n=$ATTR_N out=$FILTER_OUT"
fi
: >"$ATTR_COUNT"
PATH="$GITWRAP:$PATH" bash "$LOC_EXCLUDE" is-excluded gen.go >/dev/null 2>&1 || true
PATH="$GITWRAP:$PATH" bash "$LOC_EXCLUDE" is-excluded plain.go >/dev/null 2>&1 || true
PATH="$GITWRAP:$PATH" bash "$LOC_EXCLUDE" is-excluded src/other.go >/dev/null 2>&1 || true
EACH_N=$(wc -l < "$ATTR_COUNT" | tr -d ' ')
if [ "$EACH_N" -eq 3 ]; then
  pass "w3-36 negative: three is-excluded calls are three check-attr spawns"
else
  fail "w3-36 negative: three is-excluded calls counted $EACH_N check-attr (want 3)"
fi
rm -rf "$GITWRAP"
rm -f "$ATTR_COUNT" .gitattributes

# Linked worktree .gitattributes, not the main checkout's.
git -C "$TMP" config user.email "test@example.com"
git -C "$TMP" config user.name "Test"
git -C "$TMP" commit --allow-empty -q -m "init" || fail "w3-36 worktree commit"
WT_LOC=$(mktemp -d "${TMPDIR:-/tmp}/loc-wt.XXXXXX")
if git -C "$TMP" worktree add -q "$WT_LOC" HEAD; then
  printf '%s\n' 'only-wt.go linguist-generated=true' > "$WT_LOC/.gitattributes"
  mkdir -p "$WT_LOC/nested"
  WT_RC=0
  (cd "$WT_LOC/nested" && bash "$LOC_EXCLUDE" is-excluded only-wt.go) >/dev/null 2>&1 || WT_RC=$?
  MAIN_RC=0
  (cd "$TMP" && bash "$LOC_EXCLUDE" is-excluded only-wt.go) >/dev/null 2>&1 || MAIN_RC=$?
  if [ "$WT_RC" -eq 0 ] && [ "$MAIN_RC" -eq 1 ]; then
    pass "w3-36 worktree .gitattributes honored; main checkout does not see them"
  else
    fail "w3-36 worktree rc=$WT_RC main rc=$MAIN_RC (want 0 and 1)"
  fi
  git -C "$TMP" worktree remove --force "$WT_LOC" >/dev/null 2>&1 || true
else
  fail "w3-36 worktree add failed"
fi
rm -rf "$WT_LOC"

# --- CDT-223 T3 card max_loc ---
# =============================================================================
# CDT-223 T3: M13 max_loc additive-nullable (argc 13|14|15|16, frozen key order)
# =============================================================================
reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-T3 plan-approve proceed auto null 70 null run-1 1 10 orch "r")
L=$(ledger CDT-T3)
if [ "$RC" -eq 0 ] && jq -e '.max_loc == null and .schema_version == 1 and (keys_unsorted | length) == 20' "$L" >/dev/null 2>&1; then
  pass "t3-13 13-arg append writes max_loc:null, schema_version=1, 20 keys"
else
  fail "t3-13 rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-T3 plan-approve proceed auto null 70 null run-1 1 10 orch "r" 4000)
L=$(ledger CDT-T3)
if [ "$RC" -eq 0 ] && jq -e '.max_loc == 4000 and (.max_loc | type) == "number" and .council_tier == null and .grading_reason == null' "$L" >/dev/null 2>&1; then
  pass "t3-14n 14-arg append writes max_loc number, council pair null"
else
  fail "t3-14n rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-T3 plan-approve proceed auto null 70 null run-1 1 10 orch "r" unbound)
L=$(ledger CDT-T3)
if [ "$RC" -eq 0 ] && jq -e '.max_loc == "unbound" and (.max_loc | type) == "string"' "$L" >/dev/null 2>&1; then
  pass "t3-14u 14-arg append writes max_loc:\"unbound\""
else
  fail "t3-14u rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

reset
bash "$APPEND" orchestrate CDT-T3 plan-approve proceed auto null 70 null run-1 1 10 orch "r" 2000 >/dev/null 2>&1
L=$(ledger CDT-T3)
POS_OK=$(jq -e '
  (keys_unsorted | index("max_loc")) == (keys_unsorted | index("grading_reason")) + 1
  and (keys_unsorted | index("rationale")) == (keys_unsorted | index("max_loc")) + 1
' "$L" >/dev/null 2>&1 && echo y || echo n)
if [ "$POS_OK" = "y" ]; then
  pass "t3-pos max_loc immediately after grading_reason, before rationale"
else
  fail "t3-pos keys=$(jq -c 'keys_unsorted' "$L" 2>/dev/null)"
fi

reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-T3 ship-choice pr auto patch 90 null run-1 1 10 orch "r" light "why")
L=$(ledger CDT-T3)
if [ "$RC" -eq 0 ] && jq -e 'has("max_loc") and .council_tier == "light" and .grading_reason == "why" and .max_loc == null' "$L" >/dev/null 2>&1; then
  pass "t3-15 15-arg append writes council pair, max_loc:null"
else
  fail "t3-15 rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-T3 ship-choice pr auto patch 90 null run-1 1 10 orch "r" full "band" unbound)
L=$(ledger CDT-T3)
if [ "$RC" -eq 0 ] && jq -e '.council_tier == "full" and .grading_reason == "band" and .max_loc == "unbound"' "$L" >/dev/null 2>&1; then
  pass "t3-16 16-arg append writes council pair + max_loc"
else
  fail "t3-16 rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-T3 scope-confirm proceed auto null 70 null run-1 1 10 orch "r" null null 3000)
L=$(ledger CDT-T3)
if [ "$RC" -eq 0 ] && jq -e '.gate == "scope-confirm" and .max_loc == 3000 and .council_tier == null' "$L" >/dev/null 2>&1; then
  pass "t3-gate max_loc legal on scope-confirm (not ship-choice-only)"
else
  fail "t3-gate rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

expect_rc 64 "t3-argc17 argc=17 → 64" \
  bash "$APPEND" orchestrate CDT-T3 plan-approve proceed auto null 70 null run-1 1 10 orch "r" light "why" 4000 extra
expect_rc 64 "t3-bad0 max_loc=0 → 64" \
  bash "$APPEND" orchestrate CDT-T3 plan-approve proceed auto null 70 null run-1 1 10 orch "r" 0
expect_rc 64 "t3-badU max_loc=UNBOUND → 64" \
  bash "$APPEND" orchestrate CDT-T3 plan-approve proceed auto null 70 null run-1 1 10 orch "r" UNBOUND
expect_rc 64 "t3-badn max_loc=-1 → 64" \
  bash "$APPEND" orchestrate CDT-T3 plan-approve proceed auto null 70 null run-1 1 10 orch "r" -1

reset
mkdir -p "$AUTODIR"
PRE=$(ledger CDT-PREML)
echo '{"schema_version":1,"type":"autopilot_decision","gate":"plan-approve","blocking_condition":null,"council_tier":null,"grading_reason":null,"rationale":"old","actor":"orch"}' > "$PRE"
RC=0
OUT=$(bash "$READ" CDT-PREML 2>/dev/null) || RC=$?
BF_OK=$(printf '%s' "$OUT" | jq -e '
  (.[0] | has("max_loc")) and (.[0].max_loc == null)
  and (.[0] | keys_unsorted | index("max_loc"))
      == (.[0] | keys_unsorted | index("grading_reason")) + 1
  and (.[0] | keys_unsorted | index("rationale"))
      == (.[0] | keys_unsorted | index("max_loc")) + 1
' >/dev/null 2>&1 && echo y || echo n)
if [ "$RC" -eq 0 ] && [ "$BF_OK" = "y" ]; then
  pass "t3-bf1 reader backfills absent max_loc as null after grading_reason"
else
  fail "t3-bf1 rc=$RC out=$OUT"
fi

reset
mkdir -p "$AUTODIR"
PRE126=$(ledger CDT-PRE126)
echo '{"schema_version":1,"type":"autopilot_decision","gate":"ship-choice","blocking_condition":null,"rationale":"old","actor":"orch"}' > "$PRE126"
RC=0
OUT=$(bash "$READ" CDT-PRE126 2>/dev/null) || RC=$?
BF126_OK=$(printf '%s' "$OUT" | jq -e '
  (.[0] | has("council_tier")) and (.[0].council_tier == null)
  and (.[0] | has("grading_reason")) and (.[0].grading_reason == null)
  and (.[0] | has("max_loc")) and (.[0].max_loc == null)
  and (.[0] | keys_unsorted | index("council_tier"))
      == (.[0] | keys_unsorted | index("blocking_condition")) + 1
  and (.[0] | keys_unsorted | index("max_loc"))
      == (.[0] | keys_unsorted | index("grading_reason")) + 1
' >/dev/null 2>&1 && echo y || echo n)
if [ "$RC" -eq 0 ] && [ "$BF126_OK" = "y" ]; then
  pass "t3-bf2 reader backfills pre-CDT-126 card with council pair AND max_loc"
else
  fail "t3-bf2 rc=$RC out=$OUT"
fi

# --- CDT-223 T7 QA holes (AC8 M15/M16) ---
# Resume MUST NOT seed max_loc (N11). Kickoff MUST NOT document/bind --max-loc
# (junk still 64 via shared parser). F4/F4-* writer shapes + decided_by=auto.
# M13 JSON keys/order match SPEC-033. Does not weaken ACs.
ROOT=$(cd "$SCRIPT_DIR/../.." && pwd)
AP_SKILL="$SCRIPT_DIR/SKILL.md"
SPEC033="$ROOT/specs/core/SPEC-033-autopilot-policy.md"
# 05 E5: machine-readable successor of the retired self-answer-scenarios.md
SCEN_FIXTURE="$SCRIPT_DIR/fixtures/self-answer-scenarios.json"
KICKOFF_SKILL="$ROOT/skills/kickoff/SKILL.md"
EPIC_SKILL="$ROOT/skills/epic/SKILL.md"
# WP 7-04 split: epic Step 0 lives in run-start.md, A.5/B.3 envelopes in mode
# files — content greps target the concatenated body.
EPIC_BODY=$(mktemp "${TMPDIR:-/tmp}/ap-epic-body.XXXXXX")
cat "$ROOT"/skills/epic/SKILL.md "$ROOT"/skills/epic/run-start.md \
  "$ROOT"/skills/epic/mode-a-decompose.md "$ROOT"/skills/epic/mode-b-execute.md \
  "$ROOT"/skills/epic/mode-c-status.md "$ROOT"/skills/epic/mode-d-complete.md \
  "$ROOT"/skills/epic/mode-e-redecompose.md "$ROOT"/skills/epic/mode-f-sync.md > "$EPIC_BODY"
ORCH_SKILL="$ROOT/skills/orchestrate/SKILL.md"
SCAFFOLD_SKILL="$ROOT/skills/scaffold-project/SKILL.md"
: "${LOC_EXCLUDE:=$SCRIPT_DIR/loc-exclude.sh}"

# F4 rewritten: counted hand-written path vs F4-gen excluded lockfile/snap
expect_rc 1 "cdt223-t7 F4 counted src/impl.go" bash "$LOC_EXCLUDE" is-excluded src/impl.go
expect_rc 0 "cdt223-t7 F4-gen package-lock.json excluded" bash "$LOC_EXCLUDE" is-excluded package-lock.json
expect_rc 0 "cdt223-t7 F4-gen foo.snap excluded" bash "$LOC_EXCLUDE" is-excluded foo.snap

# F4 rewritten card (argc 13, max_loc null, decided_by auto, BC4 halt)
reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-200 plan-approve halt auto null 85 4 ap-rs 4 60 orchestrator \
  "one counted hand-written file 1400 lines exceeds per-file cap")
L=$(ledger CDT-200)
if [ "$RC" -eq 0 ] && jq -e '
  .decision == "halt" and .blocking_condition == 4 and .decided_by == "auto"
  and .max_loc == null and .gate == "plan-approve"
' "$L" >/dev/null 2>&1; then
  pass "cdt223-t7 F4 rewritten card argc13 halt bc=4 decided_by=auto max_loc=null"
else
  fail "cdt223-t7 F4 rewritten rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# F4-gen card: excluded 1400 → approve, no BC4
reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-200 plan-approve approve auto null 88 null ap-rs 4 60 orchestrator \
  "lockfile 1400 excluded; counted LOC within caps")
L=$(ledger CDT-200)
if [ "$RC" -eq 0 ] && jq -e '
  .decision == "approve" and .blocking_condition == null and .decided_by == "auto"
  and .max_loc == null
' "$L" >/dev/null 2>&1; then
  pass "cdt223-t7 F4-gen card argc13 approve no BC4 decided_by=auto"
else
  fail "cdt223-t7 F4-gen rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# F4-n-tight plan-approve → BC4 halt argc 14; rationale mentions override
reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-200 plan-approve halt auto null 85 4 ap-rs 4 60 orchestrator \
  "max-loc=1500 tightens per-PR; counted 1800 exceeds n" 1500)
L=$(ledger CDT-200)
if [ "$RC" -eq 0 ] && jq -e '
  .decision == "halt" and .blocking_condition == 4 and .decided_by == "auto"
  and .max_loc == 1500 and (.max_loc | type) == "number"
  and (.rationale | test("max-loc=1500"))
' "$L" >/dev/null 2>&1; then
  pass "cdt223-t7 F4-n-tight plan-approve argc14 halt bc=4 decided_by=auto"
else
  fail "cdt223-t7 F4-n-tight plan rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# F4-n-tight scope-confirm → M10.1 reroute-epic
reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-200 scope-confirm reroute-epic auto null 85 5 ap-rs 2 60 orchestrator \
  "max-loc=1500; counted 1800 trips M10.1" 1500)
L=$(ledger CDT-200)
if [ "$RC" -eq 0 ] && jq -e '
  .decision == "reroute-epic" and .blocking_condition == 5 and .decided_by == "auto"
  and .max_loc == 1500 and .gate == "scope-confirm"
' "$L" >/dev/null 2>&1; then
  pass "cdt223-t7 F4-n-tight scope-confirm argc14 reroute-epic M10.1 decided_by=auto"
else
  fail "cdt223-t7 F4-n-tight scope rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# F4-unbound-m10: unbound does not disable M10.2 → BC5 reroute-epic
reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-200 scope-confirm reroute-epic auto null 85 5 ap-rs 1 60 orchestrator \
  "max-loc=unbound; 4 workstreams still M10.2 overflow" unbound)
L=$(ledger CDT-200)
if [ "$RC" -eq 0 ] && jq -e '
  .decision == "reroute-epic" and .blocking_condition == 5 and .decided_by == "auto"
  and .max_loc == "unbound" and (.max_loc | type) == "string"
  and (.rationale | test("max-loc=unbound"))
' "$L" >/dev/null 2>&1; then
  pass "cdt223-t7 F4-unbound-m10 argc14 reroute-epic M10.2 decided_by=auto"
else
  fail "cdt223-t7 F4-unbound-m10 rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# Fixture rows (05 E5): F4 hand-written argc13; F4-gen excluded approve;
# F4-n-tight dual gate (BC4 at plan-approve, M10.1 at scope-confirm);
# F4-unbound-m10 reroute with string max_loc — structural, not prose greps.
if [ "$(jq -r '[.fixtures[] | select(.id=="F4" and .kind=="card")][0].card[2]' "$SCEN_FIXTURE")" = "plan-approve" ] \
  && [ "$(jq -r '[.fixtures[] | select(.id=="F4" and .kind=="card")][0].expect.bc' "$SCEN_FIXTURE")" = "4" ] \
  && [ "$(jq -r '[.fixtures[] | select(.id=="F4" and .kind=="card")][0].card | length' "$SCEN_FIXTURE")" = "13" ] \
  && [ "$(jq -r '[.fixtures[] | select(.id=="F4-gen")][0].expect.decision' "$SCEN_FIXTURE")" = "approve" ] \
  && [ "$(jq -r '[.fixtures[] | select(.id=="F4-gen")][0].card[13] // "null"' "$SCEN_FIXTURE")" = "null" ] \
  && [ "$(jq -r '[.fixtures[] | select(.id=="F4-n-tight" and .card[2]=="plan-approve")][0].expect.bc' "$SCEN_FIXTURE")" = "4" ] \
  && [ "$(jq -r '[.fixtures[] | select(.id=="F4-n-tight" and .card[2]=="scope-confirm")][0].expect.bc' "$SCEN_FIXTURE")" = "5" ] \
  && [ "$(jq -r '[.fixtures[] | select(.id=="F4-unbound-m10")][0].expect.decision' "$SCEN_FIXTURE")" = "reroute-epic" ] \
  && [ "$(jq -r '[.fixtures[] | select(.id=="F4-unbound-m10")][0].card[13]' "$SCEN_FIXTURE")" = "unbound" ]; then
  pass "cdt223-t7 fixture rows: F4 argc13 bc4; F4-gen approve; F4-n-tight dual-gate; F4-unbound-m10 reroute bc5 unbound"
else
  fail "cdt223-t7 fixture rows missing expected F4/F4-gen/F4-n-tight/F4-unbound-m10 shapes"
fi

# Kickoff: --max-loc=bogus → 64 (shared parser, kickoff Step 0)
OUT=$(bash "$PARSE" --autopilot --max-loc=bogus 2>/dev/null); RC=$?
ERR=$(bash "$PARSE" --autopilot --max-loc=bogus 2>&1 >/dev/null) || true
if [ "$RC" -eq 64 ] && [ -z "$OUT" ] && [ -n "$ERR" ]; then
  pass "cdt223-t7 kickoff argv --max-loc=bogus → 64"
else
  fail "cdt223-t7 kickoff bogus rc=$RC out=$OUT err=$ERR"
fi
# --max-loc=4000 parses; kickoff MUST NOT document the flag (gates unchanged).
# M13 still requires cards to record the parse: envelopes that pass
# max_loc:MAX_LOC MUST have Step 0 bind MAX_LOC=$(jq …) from AP_JSON.
OUT=$(bash "$PARSE" --autopilot --max-loc=4000 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.max_loc == 4000' >/dev/null 2>&1 \
  && ! grep -q '\[--max-loc' "$KICKOFF_SKILL"; then
  pass "cdt223-t7 kickoff --max-loc=4000 unused as a documented flag (no Arguments row)"
else
  fail "cdt223-t7 kickoff unused-docs rc=$RC out=$OUT"
fi
for pair in "kickoff:$KICKOFF_SKILL" "epic:$EPIC_BODY"; do
  name="${pair%%:*}"
  skill="${pair#*:}"
  if grep -q 'max_loc:MAX_LOC' "$skill"; then
    if grep -q 'MAX_LOC=$(jq' "$skill"; then
      pass "cdt223-t7 $name envelopes pass MAX_LOC and Step 0 binds it"
    else
      fail "cdt223-t7 $name envelopes pass max_loc:MAX_LOC but Step 0 does not bind MAX_LOC=\$(jq"
    fi
  else
    pass "cdt223-t7 $name envelopes omit max_loc (caller-null → argc 13)"
  fi
done

# Resume without --max-loc → parse max_loc:null; resume-state has no max_loc key
# even if the plan tracking line names one (N11: MUST NOT resume-seed)
OUT=$(env -u AUTOPILOT bash "$PARSE" 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.max_loc == null' >/dev/null 2>&1; then
  pass "cdt223-t7 resume-omit parse-flags → max_loc:null"
else
  fail "cdt223-t7 resume-omit parse rc=$RC out=$OUT"
fi
PLANDIR="$TMP/.claude/plans"
rm -rf "$PLANDIR"
mkdir -p "$PLANDIR"
cat > "$PLANDIR/2026-08-27-CDT-RS-plan.md" << 'EOF'
## Tracking
- ticket_id: CDT-RS
- autopilot_on: true
- autopilot_bump: minor
- max_loc: 4000
EOF
OUT=$(bash "$RESUME" CDT-RS 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
  .found == true and .autopilot_on == true and .autopilot_bump == "minor"
  and (has("max_loc") | not)
' >/dev/null 2>&1; then
  pass "cdt223-t7 resume-state ignores plan max_loc (no JSON key)"
else
  fail "cdt223-t7 resume-state max_loc leak rc=$RC out=$OUT"
fi
rm -rf "$PLANDIR"

# orch SKILL ≤80; M13 JSON keys/order match SPEC-033 (indent-stripped bodies)
N=$(wc -l < "$ORCH_SKILL" | tr -d ' ')
if [ "$N" -le 80 ]; then
  pass "cdt223-t7 orchestrate SKILL.md ≤80 lines (got $N)"
else
  fail "cdt223-t7 orchestrate SKILL.md is $N lines (must be ≤80)"
fi
m13_body() {
  awk '
    /^[[:space:]]*```json[[:space:]]*$/ {p=1; next}
    p && /^[[:space:]]*```[[:space:]]*$/ {exit}
    p { sub(/^[[:space:]]+/, ""); print }
  ' "$1"
}
if cmp -s <(m13_body "$SPEC033") <(m13_body "$AP_SKILL"); then
  pass "cdt223-t7 M13 JSON fence keys/order match SPEC-033"
else
  fail "cdt223-t7 M13 JSON fence mismatch vs SPEC-033"
fi

# scaffold seed: append-missing heredoc has M15 paths, no *.pb.go
if grep -q 'append missing markers only' "$SCAFFOLD_SKILL" \
  && grep -q 'package-lock.json' "$SCAFFOLD_SKILL" \
  && grep -q 'vendor/\*\*' "$SCAFFOLD_SKILL" \
  && ! grep -E '^[[:space:]]*\*\.pb\.go' "$SCAFFOLD_SKILL"; then
  pass "cdt223-t7 scaffold seeds .gitattributes append-missing; no *.pb.go in seed"
else
  fail "cdt223-t7 scaffold seed missing or contains *.pb.go"
fi

# --- CDT-224 T2 ---
# =============================================================================
# CDT-224 T2: M13 nested budget.{tier,source,signals} via AUTOPILOT_BUDGET_META
# =============================================================================
BUDGET_KEYS='["iteration","iteration_cap","wall_clock_s","wall_clock_cap_s","tier","source","signals","waited_s"]'
META_S_AUTO='{"iteration_cap":10,"wall_clock_cap_s":1200,"tier":"S","source":"auto","signals":{"tasks":2,"projected_loc":150,"waves":1}}'
META_MIXED='{"iteration_cap":25,"wall_clock_cap_s":1200,"tier":"S","source":"mixed","signals":{"tasks":2,"projected_loc":150,"waves":1}}'

# META unset → nested null + 25/2700; frozen 7-key budget; top-level still 18
reset
RC=$(rc_of env -u AUTOPILOT_BUDGET_META -u AUTOPILOT_ITERATION_CAP -u AUTOPILOT_WALLCLOCK_CAP \
  bash "$APPEND" orchestrate CDT-T2 plan-approve proceed auto null 70 null run-1 1 10 orch "r")
L=$(ledger CDT-T2)
if [ "$RC" -eq 0 ] && jq -e --argjson bk "$BUDGET_KEYS" '
  (keys_unsorted | length) == 20
  and .budget.iteration_cap == 25 and .budget.wall_clock_cap_s == 2700
  and .budget.tier == null and .budget.source == null and .budget.signals == null
  and (.budget | keys_unsorted) == $bk
' "$L" >/dev/null 2>&1; then
  pass "t2-unset META unset → nested null + 25/2700, keys_unsorted length==20"
else
  fail "t2-unset rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# META S auto
reset
RC=$(rc_of env AUTOPILOT_BUDGET_META="$META_S_AUTO" \
  bash "$APPEND" orchestrate CDT-T2 plan-approve approve auto null 85 null run-1 1 10 orch "budget_tier=S")
L=$(ledger CDT-T2)
if [ "$RC" -eq 0 ] && jq -e --argjson bk "$BUDGET_KEYS" '
  (keys_unsorted | length) == 20
  and .budget.iteration_cap == 10 and .budget.wall_clock_cap_s == 1200
  and .budget.tier == "S" and .budget.source == "auto"
  and .budget.signals.tasks == 2 and .budget.signals.projected_loc == 150
  and .budget.signals.waves == 1
  and (.budget | keys_unsorted) == $bk
' "$L" >/dev/null 2>&1; then
  pass "t2-s-auto META S auto writes 10/1200 + nested S/auto/signals"
else
  fail "t2-s-auto rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# META mixed (one env + one auto)
reset
RC=$(rc_of env AUTOPILOT_BUDGET_META="$META_MIXED" \
  bash "$APPEND" orchestrate CDT-T2 plan-approve approve auto null 85 null run-1 1 10 orch "budget_tier=S env")
L=$(ledger CDT-T2)
if [ "$RC" -eq 0 ] && jq -e '
  .budget.iteration_cap == 25 and .budget.wall_clock_cap_s == 1200
  and .budget.tier == "S" and .budget.source == "mixed"
  and .budget.signals.tasks == 2
' "$L" >/dev/null 2>&1; then
  pass "t2-mixed META mixed writes 25/1200 + nested S/mixed"
else
  fail "t2-mixed rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# META ignores AUTOPILOT_ITERATION_CAP
reset
RC=$(rc_of env AUTOPILOT_ITERATION_CAP=99 AUTOPILOT_WALLCLOCK_CAP=99 \
  AUTOPILOT_BUDGET_META="$META_S_AUTO" \
  bash "$APPEND" orchestrate CDT-T2 plan-approve proceed auto null 70 null run-1 1 10 orch "r")
L=$(ledger CDT-T2)
if [ "$RC" -eq 0 ] && jq -e '
  .budget.iteration_cap == 10 and .budget.wall_clock_cap_s == 1200
  and .budget.tier == "S"
' "$L" >/dev/null 2>&1; then
  pass "t2-meta-ignores-cap META ignores AUTOPILOT_ITERATION_CAP/WALLCLOCK_CAP"
else
  fail "t2-meta-ignores-cap rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# reader backfill: pre-CDT-224 4-key budget → nested nulls in frozen order
reset
mkdir -p "$AUTODIR"
PRE224=$(ledger CDT-PRE224)
echo '{"schema_version":1,"type":"autopilot_decision","gate":"plan-approve","blocking_condition":null,"council_tier":null,"grading_reason":null,"max_loc":null,"rationale":"old","budget":{"iteration":1,"iteration_cap":25,"wall_clock_s":10,"wall_clock_cap_s":2700},"actor":"orch"}' > "$PRE224"
RC=0
OUT=$(bash "$READ" CDT-PRE224 2>/dev/null) || RC=$?
BF_OK=$(printf '%s' "$OUT" | jq -e --argjson bk "$BUDGET_KEYS" '
  .[0].budget.tier == null and .[0].budget.source == null and .[0].budget.signals == null
  and (.[0].budget | keys_unsorted) == $bk
  and .[0].budget.iteration_cap == 25 and .[0].budget.wall_clock_cap_s == 2700
' >/dev/null 2>&1 && echo y || echo n)
if [ "$RC" -eq 0 ] && [ "$BF_OK" = "y" ]; then
  pass "t2-bf reader backfills absent nested budget.tier/source/signals as null"
else
  fail "t2-bf rc=$RC out=$OUT"
fi

# t3-13 still 20 keys (13-arg append after nested budget; CDT-565 advisor, CDT-854 correction_seq)
reset
RC=$(rc_of env -u AUTOPILOT_BUDGET_META \
  bash "$APPEND" orchestrate CDT-T3 plan-approve proceed auto null 70 null run-1 1 10 orch "r")
L=$(ledger CDT-T3)
if [ "$RC" -eq 0 ] && jq -e '.max_loc == null and .schema_version == 1 and (keys_unsorted | length) == 20' "$L" >/dev/null 2>&1; then
  pass "t2-t3-13 13-arg append still max_loc:null, schema_version=1, 20 keys"
else
  fail "t2-t3-13 rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# malformed META → 64
reset
expect_rc 64 "t2-malformed-json META not-json → 64" \
  env AUTOPILOT_BUDGET_META='not-json' \
  bash "$APPEND" orchestrate CDT-T2 plan-approve proceed auto null 70 null run-1 1 10 orch "r"
expect_rc 64 "t2-malformed-obj META array → 64" \
  env AUTOPILOT_BUDGET_META='[]' \
  bash "$APPEND" orchestrate CDT-T2 plan-approve proceed auto null 70 null run-1 1 10 orch "r"
expect_rc 64 "t2-malformed-keys META missing nested keys → 64" \
  env AUTOPILOT_BUDGET_META='{"iteration_cap":10,"wall_clock_cap_s":1200}' \
  bash "$APPEND" orchestrate CDT-T2 plan-approve proceed auto null 70 null run-1 1 10 orch "r"

# --- CDT-224 T1 ---
# budget-check.sh argv 2|4|derive (SPEC-033 AC9 / M9b)
# =============================================================================
NOW=$(date +%s)

# T1.2 argc=2: empty env = unset → static M 25/2700
OUT=$(AUTOPILOT_ITERATION_CAP= AUTOPILOT_WALLCLOCK_CAP= bash "$BUDGET" 3 "$NOW" 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.iteration_cap == 25 and .wall_clock_cap_s == 2700' >/dev/null 2>&1; then
  pass "cdt224-t1 argc=2 empty env → static M 25/2700"
else
  fail "cdt224-t1 empty-env rc=$RC out=$OUT (want 25/2700)"
fi

# T1.2 argc=2: junk non-integer env → 64
expect_rc 64 "cdt224-t1 argc=2 junk AUTOPILOT_ITERATION_CAP=abc → 64" \
  env AUTOPILOT_ITERATION_CAP=abc bash "$BUDGET" 3 "$NOW"
expect_rc 64 "cdt224-t1 argc=2 junk AUTOPILOT_WALLCLOCK_CAP=12.5 → 64" \
  env AUTOPILOT_WALLCLOCK_CAP=12.5 bash "$BUDGET" 3 "$NOW"
expect_rc 64 "cdt224-t1 argc=2 junk AUTOPILOT_ITERATION_CAP=-1 → 64" \
  env AUTOPILOT_ITERATION_CAP=-1 bash "$BUDGET" 3 "$NOW"

# T1.5 argc=3 still 64
expect_rc 64 "cdt224-t1 argc=3 → 64" bash "$BUDGET" 3 "$NOW" 10

# T1.3 argc=4: verbatim freeze, 7 keys, env ignored even if set/junk
OUT=$(AUTOPILOT_ITERATION_CAP=2 AUTOPILOT_WALLCLOCK_CAP=100 bash "$BUDGET" 5 "$NOW" 40 4500 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
  .iteration == 5 and .iteration_cap == 40 and .wall_clock_cap_s == 4500
  and .breached == false and .reason == "none"
  and (keys_unsorted | length) == 7
  and has("wall_clock_s") and has("iteration") and has("iteration_cap")
  and has("wall_clock_cap_s") and has("breached") and has("blocking_condition")
  and has("reason")
' >/dev/null 2>&1; then
  pass "cdt224-t1 argc=4 freeze 40/4500 ignores env ITER=2 WALL=100; 7 keys"
else
  fail "cdt224-t1 argc=4 env-ignore rc=$RC out=$OUT"
fi

OUT=$(AUTOPILOT_ITERATION_CAP=abc AUTOPILOT_WALLCLOCK_CAP=nope bash "$BUDGET" 3 "$NOW" 10 1200 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.iteration_cap == 10 and .wall_clock_cap_s == 1200' >/dev/null 2>&1; then
  pass "cdt224-t1 argc=4 ignores junk env"
else
  fail "cdt224-t1 argc=4 junk-env rc=$RC out=$OUT (want 10/1200, not 64)"
fi

OUT=$(bash "$BUDGET" 10 "$NOW" 10 1200 2>/dev/null); RC=$?
if [ "$RC" -eq 6 ] && echo "$OUT" | jq -e '
  .breached == true and .reason == "iteration" and .blocking_condition == 6
  and .iteration_cap == 10
' >/dev/null 2>&1; then
  pass "cdt224-t1 argc=4 S freeze iteration=10 → BC6"
else
  fail "cdt224-t1 argc=4 S-breach rc=$RC out=$OUT"
fi

OUT=$(bash "$BUDGET" 9 "$NOW" 10 1200 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '.breached == false and .iteration_cap == 10' >/dev/null 2>&1; then
  pass "cdt224-t1 argc=4 S freeze iteration=9 → no BC6"
else
  fail "cdt224-t1 argc=4 S-ok rc=$RC out=$OUT"
fi

expect_rc 64 "cdt224-t1 argc=4 non-numeric iter_cap → 64" bash "$BUDGET" 3 "$NOW" abc 1200
expect_rc 64 "cdt224-t1 argc=4 non-numeric wall_s → 64" bash "$BUDGET" 3 "$NOW" 10 abc
expect_rc 64 "cdt224-t1 argc=5 → 64" bash "$BUDGET" 3 "$NOW" 10 1200 extra

# T1.4 derive: L-first then S else M; MUST NOT read env
derive_ok() {
  local t=$1 loc=$2 w=$3 estimate=$4 area=$5 want_tier=$6 want_ic=$7 want_wc=$8
  local out rc=0
  out=$(AUTOPILOT_ITERATION_CAP=99 AUTOPILOT_WALLCLOCK_CAP=99 bash "$BUDGET" derive "$t" "$loc" "$w" "$estimate" "$area" 2>/dev/null) || rc=$?
  if [ "$rc" -eq 0 ] && derive_json_matches "$out" "$t" "$loc" "$w" "$estimate" "$area" "$want_tier" "$want_ic" "$want_wc"; then
    pass "cdt224-t1 derive $t/$loc/$w/$estimate/$area → $want_tier $want_ic/$want_wc (env ignored)"
  else
    fail "cdt224-t1 derive $t/$loc/$w/$estimate/$area rc=$rc out=$out (want $want_tier $want_ic/$want_wc)"
  fi
}
derive_ok 3 300 1 none none S 10 1200
derive_ok 4 300 1 none none M 25 2700
derive_ok 3 301 1 none none M 25 2700
derive_ok 3 300 2 none none M 25 2700
derive_ok 5 1000 2 none none M 25 2700
derive_ok 6 100 1 none none L 40 4500
derive_ok 2 1001 1 none none L 40 4500
derive_ok 2 200 3 none none L 40 4500
derive_ok 100 5000 5 none none L 40 4500

expect_rc 64 "cdt224-t1 derive non-numeric tasks → 64" bash "$BUDGET" derive abc 300 1 none none
expect_rc 64 "cdt224-t1 derive non-numeric loc → 64" bash "$BUDGET" derive 3 abc 1 none none
expect_rc 64 "cdt224-t1 derive non-numeric waves → 64" bash "$BUDGET" derive 3 300 abc none none
expect_rc 64 "cdt224-t1 derive argc=3 → 64" bash "$BUDGET" derive 3 300
expect_rc 64 "cdt224-t1 derive argc=5 → 64" bash "$BUDGET" derive 3 300 1 extra

# N12: helper MUST NOT write/export AUTOPILOT_*_CAP
if grep -Eq '^[[:space:]]*(export[[:space:]]+)?AUTOPILOT_(ITERATION_CAP|WALLCLOCK_CAP)=' "$BUDGET"; then
  fail "cdt224-t1 budget-check.sh writes/exports AUTOPILOT_*_CAP"
else
  pass "cdt224-t1 budget-check.sh MUST NOT write/export AUTOPILOT_*_CAP"
fi

# --- CDT-224 T5 ---
# Isolation + remaining tests (SPEC-033 AC9 / N13): kickoff/epic argc=2 at
# iteration=10 (would-be S ignored), resume argc=4 from freeze card (env
# mutation ignored), parse-flags still six keys, SKILL/SPEC M13 fence cmp,
# F6 rewritten pins M (tasks=4, loc in (300,1000], waves=1).
: "${ROOT:=$(cd "$SCRIPT_DIR/../.." && pwd)}"
: "${AP_SKILL:=$SCRIPT_DIR/SKILL.md}"
: "${SPEC033:=$ROOT/specs/core/SPEC-033-autopilot-policy.md}"
: "${KICKOFF_SKILL:=$ROOT/skills/kickoff/SKILL.md}"
: "${EPIC_SKILL:=$ROOT/skills/epic/SKILL.md}"
ORCH00="$ROOT/skills/orchestrate/steps/00-resolve.md"
NOW=$(date +%s)

# Would-be S signals (kickoff/epic MUST ignore): derive 2/150/1 → S 10/1200
OUT=$(bash "$BUDGET" derive 2 150 1 none none 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
  .tier == "S" and .iteration_cap == 10 and .wall_clock_cap_s == 1200
  and .signals.tasks == 2 and .signals.projected_loc == 150 and .signals.waves == 1
' >/dev/null 2>&1; then
  pass "cdt224-t5 would-be S derive 2/150/1 → S 10/1200 (counterfactual)"
else
  fail "cdt224-t5 would-be-S rc=$RC out=$OUT"
fi

# Kickoff argc=2 at iteration=10: static M 25, not BC6 (S would halt at 10)
OUT=$(env -u AUTOPILOT_ITERATION_CAP -u AUTOPILOT_WALLCLOCK_CAP \
  bash "$BUDGET" 10 "$NOW" 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
  .breached == false and .reason == "none" and .iteration == 10
  and .iteration_cap == 25 and .wall_clock_cap_s == 2700
  and (keys_unsorted | length) == 7
' >/dev/null 2>&1; then
  pass "cdt224-t5 kickoff argc=2 iteration=10 → not BC6 (static 25)"
else
  fail "cdt224-t5 kickoff argc=2 rc=$RC out=$OUT"
fi

if grep -q 'N13 isolation' "$KICKOFF_SKILL" \
  && grep -F -q 'envelopes omit `tasks` / `projected_loc` / `waves`' "$KICKOFF_SKILL" \
  && grep -q 'engine argc=2' "$KICKOFF_SKILL" \
  && ! grep -q 'budget-check.sh derive' "$KICKOFF_SKILL" \
  && ! grep -q 'AUTOPILOT_BUDGET_META' "$KICKOFF_SKILL" \
  && ! grep -qE -- '--(iteration-cap|wall-clock-cap|budget-cap)' "$KICKOFF_SKILL"; then
  pass "cdt224-t5 kickoff SKILL N13 argc=2, no derive/META/cap-flag"
else
  fail "cdt224-t5 kickoff SKILL isolation grep miss"
fi

reset
RC=$(rc_of env -u AUTOPILOT_BUDGET_META -u AUTOPILOT_ITERATION_CAP -u AUTOPILOT_WALLCLOCK_CAP \
  bash "$APPEND" kickoff CDT-T5K scope-confirm proceed auto null 90 null run-1 10 60 orch \
  "kickoff argc=2 static 25; iteration 10 in budget")
L=$(ledger CDT-T5K)
if [ "$RC" -eq 0 ] && jq -e '
  .workflow == "kickoff" and .decision == "proceed" and .blocking_condition == null
  and .budget.iteration == 10 and .budget.iteration_cap == 25
  and .budget.tier == null and .budget.source == null and .budget.signals == null
' "$L" >/dev/null 2>&1; then
  pass "cdt224-t5 F6-kickoff card argc13 proceed nested-null iter=10"
else
  fail "cdt224-t5 F6-kickoff rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# Epic Mode A: same argc=2 isolation
OUT=$(env -u AUTOPILOT_ITERATION_CAP -u AUTOPILOT_WALLCLOCK_CAP \
  bash "$BUDGET" 10 "$NOW" 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
  .breached == false and .iteration_cap == 25 and .iteration == 10
' >/dev/null 2>&1; then
  pass "cdt224-t5 epic Mode A argc=2 iteration=10 → not BC6 (static 25)"
else
  fail "cdt224-t5 epic argc=2 rc=$RC out=$OUT"
fi

if grep -q 'N13 isolation' "$EPIC_BODY" \
  && grep -F -q 'Mode A envelopes omit `tasks` / `projected_loc` / `waves`' "$EPIC_BODY" \
  && grep -q 'engine argc=2' "$EPIC_BODY" \
  && grep -q 'child `/orchestrate` freezes independently' "$EPIC_BODY" \
  && ! grep -q 'budget-check.sh derive' "$EPIC_BODY" \
  && ! grep -q 'AUTOPILOT_BUDGET_META' "$EPIC_BODY"; then
  pass "cdt224-t5 epic SKILL N13 Mode A argc=2, no derive/META"
else
  fail "cdt224-t5 epic SKILL isolation grep miss"
fi

reset
RC=$(rc_of env -u AUTOPILOT_BUDGET_META -u AUTOPILOT_ITERATION_CAP -u AUTOPILOT_WALLCLOCK_CAP \
  bash "$APPEND" epic CDT-T5E scope-confirm proceed auto null 90 null run-1 10 60 orch \
  "epic Mode A argc=2 static 25; iteration 10 in budget")
L=$(ledger CDT-T5E)
if [ "$RC" -eq 0 ] && jq -e '
  .workflow == "epic" and .decision == "proceed" and .blocking_condition == null
  and .budget.iteration == 10 and .budget.iteration_cap == 25
  and .budget.tier == null and .budget.source == null and .budget.signals == null
' "$L" >/dev/null 2>&1; then
  pass "cdt224-t5 epic Mode A card argc13 proceed nested-null iter=10"
else
  fail "cdt224-t5 epic card rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# Resume: argc=4 from freeze card; env mutation ignored
reset
META_S='{"iteration_cap":10,"wall_clock_cap_s":1200,"tier":"S","source":"auto","signals":{"tasks":2,"projected_loc":150,"waves":1}}'
RC=$(rc_of env AUTOPILOT_BUDGET_META="$META_S" \
  bash "$APPEND" orchestrate CDT-T5R plan-approve approve auto null 88 null run-1 1 10 orch \
  "budget_tier=S freeze")
L=$(ledger CDT-T5R)
if [ "$RC" -ne 0 ]; then
  fail "cdt224-t5 resume freeze-card write rc=$RC"
else
  IC=$(jq -r '.budget.iteration_cap' "$L")
  WC=$(jq -r '.budget.wall_clock_cap_s' "$L")
  TIER=$(jq -r '.budget.tier' "$L")
  # env 99/99 would NOT breach at iter=10; freeze 10/1200 DOES
  OUT=$(AUTOPILOT_ITERATION_CAP=99 AUTOPILOT_WALLCLOCK_CAP=99 \
    bash "$BUDGET" 10 "$NOW" "$IC" "$WC" 2>/dev/null); RC=$?
  if [ "$RC" -eq 6 ] && [ "$IC" = "10" ] && [ "$WC" = "1200" ] && [ "$TIER" = "S" ] \
    && echo "$OUT" | jq -e '
      .breached == true and .reason == "iteration" and .iteration_cap == 10
      and .wall_clock_cap_s == 1200 and .blocking_condition == 6
    ' >/dev/null 2>&1; then
    pass "cdt224-t5 resume argc=4 from card 10/1200; env 99 ignored → BC6"
  else
    fail "cdt224-t5 resume argc=4 rc=$RC ic=$IC wc=$WC out=$OUT"
  fi
  OUT=$(AUTOPILOT_ITERATION_CAP=99 AUTOPILOT_WALLCLOCK_CAP=99 \
    bash "$BUDGET" 9 "$NOW" "$IC" "$WC" 2>/dev/null); RC=$?
  if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
    .breached == false and .iteration_cap == 10 and .wall_clock_cap_s == 1200
  ' >/dev/null 2>&1; then
    pass "cdt224-t5 resume argc=4 iter=9 freeze 10 → no BC6 (env 99 unused)"
  else
    fail "cdt224-t5 resume iter=9 rc=$RC out=$OUT"
  fi
fi

# resume-state.sh MUST NOT seed caps from plan frontmatter
PLANDIR="$TMP/.claude/plans"
rm -rf "$PLANDIR"
mkdir -p "$PLANDIR"
cat > "$PLANDIR/2026-08-27-CDT-T5R-plan.md" << 'EOF'
## Tracking
- ticket_id: CDT-T5R
- autopilot_on: true
- autopilot_bump: minor
- iteration_cap: 10
- wall_clock_cap_s: 1200
- budget_tier: S
EOF
OUT=$(bash "$RESUME" CDT-T5R 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
  .found == true and .autopilot_on == true and .autopilot_bump == "minor"
  and (has("iteration_cap") | not) and (has("wall_clock_cap_s") | not)
  and (has("budget") | not) and (has("tier") | not)
' >/dev/null 2>&1; then
  pass "cdt224-t5 resume-state ignores plan cap keys (no JSON seed)"
else
  fail "cdt224-t5 resume-state cap leak rc=$RC out=$OUT"
fi
rm -rf "$PLANDIR"

if grep -q 'Freeze-on-resume' "$ORCH00" \
  && grep -q 'read-cards.sh' "$ORCH00" \
  && grep -q 'MUST NOT seed caps from plan frontmatter' "$ORCH00" \
  && grep -q 'engine argc=4' "$ORCH00"; then
  pass "cdt224-t5 00-resolve freeze-on-resume cites card not resume-state"
else
  fail "cdt224-t5 00-resolve freeze-on-resume grep miss"
fi

# parse-flags.sh still six keys; unknown cap flags ignored (no 7th key)
OUT=$(bash "$PARSE" --autopilot=patch 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
  (keys_unsorted | length) == 6
  and has("enabled") and has("bump") and has("source") and has("council_tier")
  and has("tier") and has("max_loc")
  and (has("iteration_cap") | not) and (has("wall_clock_cap_s") | not)
  and (has("budget") | not)
' >/dev/null 2>&1; then
  pass "cdt224-t5 parse-flags JSON still exactly six keys"
else
  fail "cdt224-t5 parse-flags six-key mismatch: $OUT"
fi

OUT=$(bash "$PARSE" --iteration-cap=10 --wall-clock-cap=1200 --budget-cap=S 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
  (keys_unsorted | length) == 6
  and (has("iteration_cap") | not) and (has("wall_clock_cap_s") | not)
  and .enabled == false and .max_loc == null
' >/dev/null 2>&1; then
  pass "cdt224-t5 parse-flags unknown cap flags ignored; still six keys"
else
  fail "cdt224-t5 parse-flags cap-flag leak rc=$RC out=$OUT"
fi

if ! grep -qE -- '--(iteration-cap|wall-clock-cap|budget-cap)' "$PARSE"; then
  pass "cdt224-t5 parse-flags.sh has no cap-flag surface"
else
  fail "cdt224-t5 parse-flags.sh grew a cap-flag surface"
fi

# SKILL/SPEC M13 fence still cmp (indent-stripped JSON fences byte-identical)
if ! type m13_body >/dev/null 2>&1; then
  m13_body() {
    awk '
      /^[[:space:]]*```json[[:space:]]*$/ {p=1; next}
      p && /^[[:space:]]*```[[:space:]]*$/ {exit}
      p { sub(/^[[:space:]]+/, ""); print }
    ' "$1"
  }
fi
if cmp -s <(m13_body "$SPEC033") <(m13_body "$AP_SKILL"); then
  pass "cdt224-t5 M13 JSON fence indent-stripped still byte-identical"
else
  fail "cdt224-t5 M13 JSON fence mismatch vs SPEC-033"
fi

# F6 rewritten pins M: tasks=4, loc in (300,1000], waves=1 — the derive row in
# the JSON fixture carries those signals (05 E5, structural)
F6_ROW=$(jq -c '[.fixtures[] | select(.id=="F6" and .kind=="budget" and .mode=="derive")][0]' "$SCEN_FIXTURE")
if [ "$(jq -r '.args | join(" ")' <<<"$F6_ROW")" = "4 500 1 none none" ] \
  && [ "$(jq -r '.expect.tier' <<<"$F6_ROW")" = "M" ] \
  && [ "$(jq -r '.expect.icap' <<<"$F6_ROW")" = "25" ] \
  && [ "$(jq -r '.expect.wcap' <<<"$F6_ROW")" = "2700" ] \
  && [ -n "$(jq -r '[.fixtures[] | select(.id=="F6-kickoff" and .kind=="budget")][0].id' "$SCEN_FIXTURE")" ]; then
  pass "cdt224-t5 F6 derive fixture row pins M tasks=4 loc=500 waves=1 → 25/2700; F6-kickoff argc2 row present"
else
  fail "cdt224-t5 F6/F6-kickoff fixture rows wrong (F6_ROW=$F6_ROW)"
fi

OUT=$(bash "$BUDGET" derive 4 500 1 none none 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
  .tier == "M" and .iteration_cap == 25 and .wall_clock_cap_s == 2700
  and .signals.tasks == 4 and .signals.projected_loc == 500 and .signals.waves == 1
' >/dev/null 2>&1; then
  pass "cdt224-t5 derive 4/500/1 → M 25/2700 (F6 rewritten live)"
else
  fail "cdt224-t5 F6 derive rc=$RC out=$OUT (want M 25/2700)"
fi

META_M='{"iteration_cap":25,"wall_clock_cap_s":2700,"tier":"M","source":"auto","signals":{"tasks":4,"projected_loc":500,"waves":1}}'
reset
RC=$(rc_of env AUTOPILOT_BUDGET_META="$META_M" \
  bash "$APPEND" orchestrate CDT-200 plan-approve halt auto null 90 6 ap-rs 25 60 orchestrator \
  "budget_tier=M; iteration cap 25 reached")
L=$(ledger CDT-200)
if [ "$RC" -eq 0 ] && jq -e '
  .decision == "halt" and .blocking_condition == 6 and .decided_by == "auto"
  and .budget.tier == "M" and .budget.source == "auto"
  and .budget.iteration_cap == 25 and .budget.wall_clock_cap_s == 2700
  and .budget.signals.tasks == 4 and .budget.signals.projected_loc == 500
  and .budget.signals.waves == 1
' "$L" >/dev/null 2>&1; then
  pass "cdt224-t5 F6 rewritten card argc13 halt bc=6 M freeze 4/500/1"
else
  fail "cdt224-t5 F6 rewritten card rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# --- CDT-224 T3b ---
# P1#1: freeze card run_id=A, envelope run_id=B (synthetic epoch) still argc=4
# (engine lookup by ticket_id + latest plan-approve nested-non-null, not solely
# envelope run_id). P1#2: unfrozen M10.6 vs 4500; BC6 argc=2 stays 25/2700.
ENGINE="$SCRIPT_DIR/self-answer.md"
NOW=$(date +%s)

# Procedure: freeze is latest plan-approve nested-non-null; same ticket AND
# (same run_id OR resume); MUST NOT key solely on envelope run_id.
FREEZE_BLK=$(awk '/A \*\*freeze\*\*/,/^Pick \*\*one\*\* path/' "$ENGINE")
if printf '%s\n' "$FREEZE_BLK" | grep -q 'latest `gate=plan-approve`' \
  && printf '%s\n' "$FREEZE_BLK" | grep -q 'RESUMING=true' \
  && printf '%s\n' "$FREEZE_BLK" | grep -q 'MUST derive, not steal' \
  && printf '%s\n' "$FREEZE_BLK" | grep -q 'MUST NOT key freeze solely' \
  && ! printf '%s\n' "$FREEZE_BLK" | grep -q 'card with this'; then
  pass "cdt224-t3b engine freeze lookup ticket_id+latest plan-approve, not solely run_id"
else
  fail "cdt224-t3b freeze-lookup procedure grep miss"
fi

# Live: freeze card run_id=A; envelope run_id=B would miss if keyed on run_id;
# ticket_id + latest nested-non-null still yields argc=4; env ignored.
reset
META_S='{"iteration_cap":10,"wall_clock_cap_s":1200,"tier":"S","source":"auto","signals":{"tasks":2,"projected_loc":150,"waves":1}}'
RC=$(rc_of env AUTOPILOT_BUDGET_META="$META_S" \
  bash "$APPEND" orchestrate CDT-T3b plan-approve approve auto null 88 null run-A 1 10 orch \
  "budget_tier=S freeze")
if [ "$RC" -ne 0 ]; then
  fail "cdt224-t3b freeze-card write rc=$RC"
else
  CARDS=$(bash "$READ" CDT-T3b 2>/dev/null)
  MATCH_B=$(printf '%s' "$CARDS" | jq '[.[] | select(.run_id == "run-B" and .gate == "plan-approve" and .budget.tier != null)] | length')
  FREEZE=$(printf '%s' "$CARDS" | jq -c '
    [.[] | select(.gate == "plan-approve"
      and .budget.tier != null and .budget.source != null and .budget.signals != null)] | last
  ')
  FRID=$(printf '%s' "$FREEZE" | jq -r '.run_id')
  IC=$(printf '%s' "$FREEZE" | jq -r '.budget.iteration_cap')
  WC=$(printf '%s' "$FREEZE" | jq -r '.budget.wall_clock_cap_s')
  TIER=$(printf '%s' "$FREEZE" | jq -r '.budget.tier')
  if [ "$MATCH_B" = "0" ] && [ "$FRID" = "run-A" ] && [ "$IC" = "10" ] && [ "$WC" = "1200" ] && [ "$TIER" = "S" ]; then
    OUT=$(AUTOPILOT_ITERATION_CAP=99 AUTOPILOT_WALLCLOCK_CAP=99 \
      bash "$BUDGET" 10 "$NOW" "$IC" "$WC" 2>/dev/null); RC=$?
    if [ "$RC" -eq 6 ] && echo "$OUT" | jq -e '
      .breached == true and .reason == "iteration" and .iteration_cap == 10
      and .wall_clock_cap_s == 1200 and .blocking_condition == 6
    ' >/dev/null 2>&1; then
      pass "cdt224-t3b freeze run_id=A envelope run_id=B still argc=4 10/1200; env 99 ignored → BC6"
    else
      fail "cdt224-t3b resume-mismatch argc=4 rc=$RC ic=$IC wc=$WC out=$OUT"
    fi
  else
    fail "cdt224-t3b lookup match_b=$MATCH_B frid=$FRID ic=$IC wc=$WC tier=$TIER"
  fi
fi

# P1#2: §3d splits M10.6 4500 from unfrozen BC6 argc=2 2700
if grep -q 'M10.6 vs \*\*4500 s\*\*' "$ENGINE" \
  && grep -q 'Unfrozen BC6 stays argc=2' "$ENGINE" \
  && grep -q 'separate compare' "$ENGINE" \
  && ! grep -q 'effective wall-clock cap from step (b)' "$ENGINE"; then
  pass "cdt224-t3b §3d unfrozen M10.6 vs 4500; BC6 argc=2 unchanged"
else
  fail "cdt224-t3b M10.6 split grep miss"
fi

# F6-m10.6-scope fixture row: unfrozen argc2 not breached (the 4500-vs-2700
# M10.6 compare is engine-side; budget-check sees only the argc=2 25/2700)
if [ "$(jq -r '[.fixtures[] | select(.id=="F6-m10.6-scope")][0].mode' "$SCEN_FIXTURE")" = "argc2" ] \
  && [ "$(jq -r '[.fixtures[] | select(.id=="F6-m10.6-scope")][0].expect.breached' "$SCEN_FIXTURE")" = "false" ] \
  && [ "$(jq -r '[.fixtures[] | select(.id=="F6-m10.6-scope")][0].expect.wcap' "$SCEN_FIXTURE")" = "2700" ]; then
  pass "cdt224-t3b F6-m10.6-scope fixture row: unfrozen argc2 25/2700 not breached"
else
  fail "cdt224-t3b F6-m10.6-scope fixture row wrong"
fi

# Live: unfrozen BC6 argc=2 still 25/2700 (do not retune pre-freeze BC6)
OUT=$(env -u AUTOPILOT_ITERATION_CAP -u AUTOPILOT_WALLCLOCK_CAP \
  bash "$BUDGET" 2 "$NOW" 2>/dev/null); RC=$?
if [ "$RC" -eq 0 ] && echo "$OUT" | jq -e '
  .breached == false and .iteration == 2
  and .iteration_cap == 25 and .wall_clock_cap_s == 2700
' >/dev/null 2>&1; then
  pass "cdt224-t3b unfrozen argc=2 still BC6 25/2700 (M10.6 4500 is separate)"
else
  fail "cdt224-t3b unfrozen argc=2 rc=$RC out=$OUT (want 25/2700)"
fi

# =============================================================================
# CDT-378 stale labels (section cites, not line numbers)
# =============================================================================
if sed -n '1,40p' "$SCRIPT_DIR/test.sh" | grep -q '5-key JSON'; then
  fail "cdt378 header still says 5-key JSON"
else
  pass "cdt378 header does not say 5-key JSON"
fi
if grep -q 'NON-protected' "$SCEN_FIXTURE" || grep -q 'Recommend Tech Lead' "$SCEN_FIXTURE" \
  || grep -q 'all 12 fixtures' "$SCEN_FIXTURE"; then
  fail "cdt378 fixture still has the impossible F12, a Task 4 note, or a 12-fixture count"
else
  pass "cdt378 fixture: F12 is a baseline land; gaps are closed; count is not 12"
fi
if [ "$(jq -r '[.fixtures[] | select(.id=="F12")][0].expect.decision' "$SCEN_FIXTURE")" = "merge" ] \
  && [ "$(jq -r '[.fixtures[] | select(.id=="F12")][0].card[5]' "$SCEN_FIXTURE")" = "patch" ] \
  && jq -e '[.fixtures[] | select(.id=="F12")][0].cite | test("end-state.md §3")' "$SCEN_FIXTURE" >/dev/null 2>&1; then
  pass "cdt378 F12 fixture row: merge with patch bump, cites end-state §3"
else
  fail "cdt378 F12 fixture row missing or does not cite end-state §3"
fi
# negative control: a planted impossible phrase must be detected by the same grep
PLANT=$(mktemp "${TMPDIR:-/tmp}/cdt378-plant.XXXXXX")
printf '%s\n' 'NON-protected integration branch' >"$PLANT"
if grep -q 'NON-protected' "$PLANT"; then
  pass "cdt378 negative: planted NON-protected is detected"
else
  fail "cdt378 negative: planted NON-protected was not detected"
fi
rm -f "$PLANT"
if grep -q 'append-card.sh:' "$SHIP_GATE"; then
  fail "cdt378 ship-gate-council still cites append-card.sh by line"
else
  pass "cdt378 ship-gate-council cites append-card.sh by invariant, not line"
fi
if grep -q '§5a' "$SCRIPT_DIR/end-state.md" || grep -q '§5b' "$SCRIPT_DIR/end-state.md" \
  || grep -q 'lines 11' "$SCRIPT_DIR/end-state.md"; then
  fail "cdt378 end-state still uses §5a/§5b or a line-number cite"
else
  pass "cdt378 end-state cites §5-release / §5-land-no-release and Step names"
fi
if grep -q 'T4 owns' "$SCRIPT_DIR/self-answer.md" \
  || grep -q 'in \*\*CDT-111-C2\*\*' "$SCRIPT_DIR/SKILL.md"; then
  fail "cdt378 future-tense C2/T4 wording still present"
else
  pass "cdt378 no T4-owns or CDT-111-C2 ship-as wording"
fi
if grep -q 'the writer only rejects' "$SCRIPT_DIR/self-answer.md"; then
  fail "cdt358 self-answer still says the writer only rejects control chars"
else
  pass "cdt358 self-answer does not limit the writer to control chars"
fi
if grep -q '1000 characters' "$SCRIPT_DIR/self-answer.md" \
  && grep -q 'APPEND_RC' "$SCRIPT_DIR/self-answer.md" \
  && grep -q 'exit "$APPEND_RC"' "$SCRIPT_DIR/self-answer.md"; then
  pass "cdt358 self-answer caps rationale at 1000 and exits on writer reject"
else
  fail "cdt358 self-answer missing the 1000 cap or the writer-status exit"
fi
SPEC033="$SCRIPT_DIR/../../specs/core/SPEC-033-autopilot-policy.md"
if grep -q 'at most 1000 characters' "$SPEC033" \
  && grep -q 'grading_reason' "$SPEC033" \
  && grep -A2 '1000-character cap as `rationale`' "$SPEC033" | grep -q 'grading_reason'; then
  pass "cdt358 SPEC-033 M13 caps rationale and grading_reason at 1000"
else
  fail "cdt358 SPEC-033 M13 missing the 1000-character cap"
fi
if [ "$(jq -r '[.fixtures[] | select(.id=="FE-abc")][0].expect.exit' "$SCEN_FIXTURE")" = "64" ]; then
  pass "cdt358 fixture records FE (budget-check exit 64) as a closed no-card path"
else
  fail "cdt358 FE fixture row missing or wrong"
fi
if grep -q 'confirming the FE gap' "$SCEN_FIXTURE" \
  || grep -q 'intentionally-documented \*\*gap\*\*' "$SCEN_FIXTURE" \
  || grep -q 'procedure does not cover' "$SCEN_FIXTURE"; then
  fail "cdt358 fixture still calls FE an uncovered gap"
else
  pass "cdt358 fixture records FE as a closed no-card path"
fi

# =============================================================================
# WP 7-04 (CDT-289 05 E4): one ship pipeline composes the three stage docs
# =============================================================================
SHIP_PIPELINE="$SCRIPT_DIR/ship-pipeline.md"
if [ -f "$SHIP_PIPELINE" ]; then
  pass "wp704 ship-pipeline.md exists"
else
  fail "wp704 ship-pipeline.md missing at $SHIP_PIPELINE"
fi
if grep -qF 'skills/autopilot/self-answer.md' "$SHIP_PIPELINE" \
  && grep -qF 'skills/autopilot/ship-gate-council.md' "$SHIP_PIPELINE" \
  && grep -qF 'skills/autopilot/end-state.md' "$SHIP_PIPELINE"; then
  pass "wp704 pipeline cites all three stage docs"
else
  fail "wp704 pipeline does not cite self-answer + ship-gate-council + end-state"
fi
# Ordered stages: Stage 1 decide precedes Stage 2 audit precedes Stage 3 execute.
if [ "$(grep -n '^## Stage' "$SHIP_PIPELINE" | head -3 | awk -F: '{print $1}' | tr '\n' ' ' | awk '$1<$2 && $2<$3 {print "ok"}')" = "ok" ]; then
  pass "wp704 pipeline stages are ordered decide → audit → execute"
else
  fail "wp704 pipeline stage headings missing or out of order"
fi
if grep -qF 'skills/autopilot/ship-pipeline.md' "$SCRIPT_DIR/SKILL.md" \
  && grep -qF 'skills/autopilot/ship-pipeline.md' "$ROOT/skills/orchestrate/steps/11-ship.md"; then
  pass "wp704 autopilot SKILL.md and orchestrate Step 11 enter via the pipeline"
else
  fail "wp704 callers do not cite ship-pipeline.md"
fi

# =============================================================================
# 05 E5 (CDT-293): self-answer gate fixtures — every row runs against the
# REAL budget-check.sh / append-card.sh (expected decision, BC, exit code).
# The self-answer-scenarios.md prose is retired; the JSON fixture is the
# single source. No `timeout` wrapper here on purpose: this suite stays in
# run-all-tests' bash-3.2 portable lane and both helpers are local
# subprocesses guarded by the runner's per-suite watchdog (R7).
# =============================================================================
SCEN_FIXTURE="$SCRIPT_DIR/fixtures/self-answer-scenarios.json"
NOW=$(date +%s)

# scen_expand_arg NOW-<n> / NOW+<n> -> epoch; anything else verbatim.
scen_expand_arg() {
  case "$1" in
    NOW-*) echo $(( NOW - ${1#NOW-} )) ;;
    NOW+*) echo $(( NOW + ${1#NOW+} )) ;;
    *) echo "$1" ;;
  esac
}

# scen_want <row-json> <expect-key> -> expectation or "__unset__" when absent
scen_want() {
  jq -r --arg k "$2" '(.expect[$k] // "__unset__")' <<<"$1"
}

# scen_check <id> <row-json> <label> <jq-path> <actual> — counts one FAIL on mismatch
SCEN_FAILS=0
scen_check() {
  local sid="$1" row="$2" label="$3" path="$4" actual="$5" w
  w=$(scen_want "$row" "$label")
  [ "$w" = "__unset__" ] && return 0
  if [ "$actual" != "$w" ]; then
    echo "  FAIL scen $sid: $3=[$actual] want=[$w]" >&2
    SCEN_FAILS=$((SCEN_FAILS + 1))
  fi
}

# scen_run <fixture.json> — runs every row; echoes the failure count.
scen_run() {
  local file="$1" rows rc out id kind mode ticket cards sig want
  rows="$TMP/scen-rows.$$"
  if ! jq -c '.fixtures[]' "$file" > "$rows" 2>/dev/null; then
    echo 1
    return
  fi
  SCEN_FAILS=0
  while IFS= read -r row; do
    [ -n "$row" ] || continue
    # refresh per row: budget-check compares against ITS OWN clock, so a
    # section-level NOW drifts by the suite's runtime and tight wall margins
    # (F6-S-1199: 1199 vs cap 1200) would false-breach
    NOW=$(date +%s)
    id=$(jq -r '.id' <<<"$row")
    kind=$(jq -r '.kind' <<<"$row")
    ENVARGS=()
    while IFS= read -r kv; do
      [ -n "$kv" ] && ENVARGS+=("$kv")
    done <<<"$(jq -r '(.env // {}) | to_entries[] | "\(.key)=\(.value)"' <<<"$row")"
    # strip the operator/hermetic env first so only the row's own env applies
    # (AC D: the suite must pass with AUTOPILOT_* exported by the caller)
    if [ "$kind" = "budget" ]; then
      ARGS=()
      while IFS= read -r a; do
        [ -n "$a" ] || continue
        ARGS+=("$(scen_expand_arg "$a")")
      done <<<"$(jq -r '(.args // [])[]' <<<"$row")"
      mode=$(jq -r '.mode // ""' <<<"$row")
      case "$mode" in
        derive)
          out=$(env -u AUTOPILOT_ITERATION_CAP -u AUTOPILOT_WALLCLOCK_CAP -u AUTOPILOT_BUDGET_META \
            ${ENVARGS[@]+"${ENVARGS[@]}"} bash "$BUDGET" derive ${ARGS[@]+"${ARGS[@]}"} 2>/dev/null)
          rc=$?
          ;;
        argc2|argc4)
          out=$(env -u AUTOPILOT_ITERATION_CAP -u AUTOPILOT_WALLCLOCK_CAP -u AUTOPILOT_BUDGET_META \
            ${ENVARGS[@]+"${ENVARGS[@]}"} bash "$BUDGET" ${ARGS[@]+"${ARGS[@]}"} 2>/dev/null)
          rc=$?
          ;;
        *)
          echo "  FAIL scen $id: bad mode [$mode]" >&2
          SCEN_FAILS=$((SCEN_FAILS + 1))
          continue
          ;;
      esac
      scen_check "$id" "$row" "exit" "exit" "$rc"
      if [ "$(scen_want "$row" stdout_empty)" = "true" ]; then
        if [ -n "$out" ]; then
          echo "  FAIL scen $id: expected empty stdout, got [$out]" >&2
          SCEN_FAILS=$((SCEN_FAILS + 1))
        fi
      elif [ "$rc" -eq 0 ] || [ "$rc" -eq 6 ]; then
        scen_check "$id" "$row" "reason" "reason" "$(jq -r '.reason // ""' <<<"$out" 2>/dev/null)"
        scen_check "$id" "$row" "breached" "breached" "$(jq -r 'if .breached == null then "null" else (.breached|tostring) end' <<<"$out" 2>/dev/null)"
        scen_check "$id" "$row" "bc" "blocking_condition" "$(jq -r '.blocking_condition // "null"' <<<"$out" 2>/dev/null)"
        scen_check "$id" "$row" "tier" "tier" "$(jq -r '.tier // "null"' <<<"$out" 2>/dev/null)"
        scen_check "$id" "$row" "icap" "iteration_cap" "$(jq -r '.iteration_cap // "null"' <<<"$out" 2>/dev/null)"
        scen_check "$id" "$row" "wcap" "wall_clock_cap_s" "$(jq -r '.wall_clock_cap_s // "null"' <<<"$out" 2>/dev/null)"
      fi
    elif [ "$kind" = "card" ]; then
      ARGS=()
      while IFS= read -r a; do
        [ -n "$a" ] && ARGS+=("$a")
      done <<<"$(jq -r '(.card // [])[]' <<<"$row")"
      reset
      out=$(env -u AUTOPILOT_ITERATION_CAP -u AUTOPILOT_WALLCLOCK_CAP -u AUTOPILOT_BUDGET_META \
        ${ENVARGS[@]+"${ENVARGS[@]}"} bash "$APPEND" ${ARGS[@]+"${ARGS[@]}"} 2>/dev/null)
      rc=$?
      scen_check "$id" "$row" "exit" "exit" "$rc"
      ticket=$(jq -r '.card[1]' <<<"$row")
      if [ "$rc" -eq 0 ]; then
        cards=$(bash "$READ" "$ticket" 2>/dev/null)
        scen_check "$id" "$row" "decision" "decision" "$(jq -r '.[0].decision // "null"' <<<"$cards" 2>/dev/null)"
        scen_check "$id" "$row" "bc" "blocking_condition" "$(jq -r '.[0].blocking_condition // "null"' <<<"$cards" 2>/dev/null)"
        scen_check "$id" "$row" "decided_by" "decided_by" "$(jq -r '.[0].decided_by // "null"' <<<"$cards" 2>/dev/null)"
        scen_check "$id" "$row" "max_loc" "max_loc" "$(jq -r '.[0].max_loc // "null"' <<<"$cards" 2>/dev/null)"
        scen_check "$id" "$row" "tier" "budget.tier" "$(jq -r '.[0].budget.tier // "null"' <<<"$cards" 2>/dev/null)"
        scen_check "$id" "$row" "source" "budget.source" "$(jq -r '.[0].budget.source // "null"' <<<"$cards" 2>/dev/null)"
        scen_check "$id" "$row" "icap" "budget.iteration_cap" "$(jq -r '.[0].budget.iteration_cap // "null"' <<<"$cards" 2>/dev/null)"
        scen_check "$id" "$row" "wcap" "budget.wall_clock_cap_s" "$(jq -r '.[0].budget.wall_clock_cap_s // "null"' <<<"$cards" 2>/dev/null)"
        # jq == compares objects key-order-independently; both sides sorted
        if jq -e '.expect | has("signals") and .expect.signals != null' <<<"$row" >/dev/null 2>&1; then
          sig=$(jq -cS '.[0].budget.signals' <<<"$cards" 2>/dev/null)
          wsig=$(jq -cS '.expect.signals' <<<"$row")
          if [ "$sig" != "$wsig" ]; then
            echo "  FAIL scen $id: budget.signals=[$sig] want=[$wsig]" >&2
            SCEN_FAILS=$((SCEN_FAILS + 1))
          fi
        fi
      fi
    else
      echo "  FAIL scen $id: bad kind [$kind]" >&2
      SCEN_FAILS=$((SCEN_FAILS + 1))
    fi
  done < "$rows"
  rm -f "$rows"
  echo "$SCEN_FAILS"
}

SCEN_NROWS=$(jq '.fixtures | length' "$SCEN_FIXTURE" 2>/dev/null)
if [ -n "$SCEN_NROWS" ] && [ "$SCEN_NROWS" -ge 30 ]; then
  pass "scen fixture parses with $SCEN_NROWS rows (not a prose file)"
else
  fail "scen fixture missing/undersized rows=$SCEN_NROWS"
fi

reset
SCEN_FAILS=$(scen_run "$SCEN_FIXTURE")
if [ "$SCEN_FAILS" = "0" ]; then
  pass "scen all $SCEN_NROWS fixture rows pass against budget-check/append-card"
else
  fail "scen $SCEN_FAILS fixture row(s) failed against budget-check/append-card"
fi

# scen negative control: one flipped expectation must fail the runner, proving
# the row assertions bite (not a vacuous loop).
jq '.fixtures |= map(if (.id == "F6" and .kind == "budget" and .mode == "argc4") then .expect.exit = 0 else . end)' \
  "$SCEN_FIXTURE" > "$TMP/scen-mut.json" 2>/dev/null
SCEN_MUT_FAILS=$(scen_run "$TMP/scen-mut.json")
if [ "$SCEN_MUT_FAILS" -ge 1 ] 2>/dev/null; then
  pass "scen negative control: flipped F6 exit expectation fails the runner"
else
  fail "scen negative control: mutated fixture still passed (runner does not bite)"
fi

# =============================================================================
# CDT-721-C3 (w1)-(w8): nested budget.waited_s — writer + reader pair
# (SPEC-033 M9a spawn-slot-wait exclusion / M13 additive nullable key)
# =============================================================================

# w1: snapshot unset → waited_s null, frozen order, schema_version 1, 20 keys
reset
RC=$(rc_of env -u AUTOPILOT_WAITED_S \
  bash "$APPEND" orchestrate CDT-W1 plan-approve proceed auto null 70 null run-1 1 10 orch "r")
L=$(ledger CDT-W1)
if [ "$RC" -eq 0 ] && jq -e --argjson bk "$BUDGET_KEYS" '
  (keys_unsorted | length) == 20 and .schema_version == 1
  and .budget.waited_s == null and (.budget | keys_unsorted) == $bk
' "$L" >/dev/null 2>&1; then
  pass "w1 AUTOPILOT_WAITED_S unset → budget.waited_s null, 8-key budget in frozen order"
else
  fail "w1 rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# w2: snapshot set → the integer verbatim
reset
RC=$(rc_of env AUTOPILOT_WAITED_S=300 \
  bash "$APPEND" orchestrate CDT-W2 plan-approve approve auto null 85 null run-1 2 2000 orch "after a slot wait")
L=$(ledger CDT-W2)
if [ "$RC" -eq 0 ] && jq -e '
  .budget.waited_s == 300 and (.budget | keys_unsorted | last) == "waited_s"
' "$L" >/dev/null 2>&1; then
  pass "w2 AUTOPILOT_WAITED_S=300 → budget.waited_s 300 verbatim (last nested key)"
else
  fail "w2 rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# w3: 0 is a real value, not null
reset
RC=$(rc_of env AUTOPILOT_WAITED_S=0 \
  bash "$APPEND" orchestrate CDT-W3 plan-approve proceed auto null 70 null run-1 1 10 orch "r")
L=$(ledger CDT-W3)
if [ "$RC" -eq 0 ] && jq -e '.budget.waited_s == 0' "$L" >/dev/null 2>&1; then
  pass "w3 AUTOPILOT_WAITED_S=0 → budget.waited_s 0 (a bracket that closed with no wait)"
else
  fail "w3 rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# w4: empty string reads as unset (null), not as a malformed number
reset
RC=$(rc_of env AUTOPILOT_WAITED_S= \
  bash "$APPEND" orchestrate CDT-W4 plan-approve proceed auto null 70 null run-1 1 10 orch "r")
L=$(ledger CDT-W4)
if [ "$RC" -eq 0 ] && jq -e '.budget.waited_s == null' "$L" >/dev/null 2>&1; then
  pass "w4 AUTOPILOT_WAITED_S empty → budget.waited_s null (empty = unset)"
else
  fail "w4 rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# w5: reader backfills a pre-amendment 7-key budget (absent ≡ null)
reset
mkdir -p "$AUTODIR"
PRE7=$(ledger CDT-PRE721)
echo '{"schema_version":1,"type":"autopilot_decision","gate":"plan-approve","blocking_condition":null,"council_tier":null,"grading_reason":null,"max_loc":null,"rationale":"pre-amendment","budget":{"iteration":1,"iteration_cap":25,"wall_clock_s":10,"wall_clock_cap_s":2700,"tier":null,"source":null,"signals":null},"actor":"orch","advisor":null}' > "$PRE7"
RC=0
OUT=$(bash "$READ" CDT-PRE721 2>/dev/null) || RC=$?
BF_OK=$(printf '%s' "$OUT" | jq -e --argjson bk "$BUDGET_KEYS" '
  (.[0].budget | keys_unsorted) == $bk and .[0].budget.waited_s == null
' >/dev/null 2>&1 && echo y || echo n)
if [ "$RC" -eq 0 ] && [ "$BF_OK" = "y" ]; then
  pass "w5 reader backfills an absent nested budget.waited_s as null in frozen order"
else
  fail "w5 rc=$RC out=$OUT"
fi

# w6: coexists with AUTOPILOT_BUDGET_META (the freeze and the wait are orthogonal)
reset
RC=$(rc_of env AUTOPILOT_BUDGET_META="$META_S_AUTO" AUTOPILOT_WAITED_S=120 \
  bash "$APPEND" orchestrate CDT-W6 plan-approve approve auto null 85 null run-1 1 10 orch "budget_tier=S")
L=$(ledger CDT-W6)
if [ "$RC" -eq 0 ] && jq -e '
  .budget.iteration_cap == 10 and .budget.wall_clock_cap_s == 1200
  and .budget.tier == "S" and .budget.signals.waves == 1 and .budget.waited_s == 120
' "$L" >/dev/null 2>&1; then
  pass "w6 META freeze + AUTOPILOT_WAITED_S=120 land together (frozen caps + waited_s)"
else
  fail "w6 rc=$RC card=$(cat "$L" 2>/dev/null)"
fi

# w7: AC9 — the env snapshot is external input: pattern-checked, names the
# variable, and appends nothing.
expect_rc_err 64 "AUTOPILOT_WAITED_S" "w7a AUTOPILOT_WAITED_S=abc → 64, names the variable" \
  env AUTOPILOT_WAITED_S=abc \
  bash "$APPEND" orchestrate CDT-W7 plan-approve proceed auto null 70 null run-1 1 10 orch "r"
expect_rc 64 "w7b AUTOPILOT_WAITED_S=-1 → 64" \
  env AUTOPILOT_WAITED_S=-1 \
  bash "$APPEND" orchestrate CDT-W7 plan-approve proceed auto null 70 null run-1 1 10 orch "r"
expect_rc 64 "w7c AUTOPILOT_WAITED_S=007 (leading zero) → 64" \
  env AUTOPILOT_WAITED_S=007 \
  bash "$APPEND" orchestrate CDT-W7 plan-approve proceed auto null 70 null run-1 1 10 orch "r"
expect_rc 64 "w7d AUTOPILOT_WAITED_S 16 digits → 64" \
  env AUTOPILOT_WAITED_S=1234567890123456 \
  bash "$APPEND" orchestrate CDT-W7 plan-approve proceed auto null 70 null run-1 1 10 orch "r"
if [ ! -e "$(ledger CDT-W7)" ]; then
  pass "w7e a rejected AUTOPILOT_WAITED_S appends no ledger line"
else
  fail "w7e ledger written: $(cat "$(ledger CDT-W7)" 2>/dev/null)"
fi

# w8: --accumulated stays the active-only max (the excluded wait is never
# re-charged, and never subtracted a second time, on resume).
reset
RC=$(rc_of env AUTOPILOT_WAITED_S=300 \
  bash "$APPEND" orchestrate CDT-W8 plan-approve approve auto null 85 null run-1 3 2000 orch "after a slot wait")
ACC=$(bash "$RESUME" --accumulated CDT-W8 2>/dev/null)
if [ "$RC" -eq 0 ] && [ "$ACC" = "2000" ]; then
  pass "w8 resume-state.sh --accumulated = 2000 on a card with wall_clock_s 2000 / waited_s 300"
else
  fail "w8 rc=$RC accum='$ACC' (want 2000)"
fi

# =============================================================================
# (cs) CDT-854 — the card-provenance contract: SPEC-044 ### CDT-854 AC4/AC5.
# The writer's half is the `--correction-seq N` flag (family q in
# test-card-validation.sh); this family is the prose home and the self-answer
# scenario: a run never writes its own operator ruling, ticket pre-answers feed
# only the gates autopilot passes by itself, and a BC7 halt waits for the
# operator.
# =============================================================================
SPEC33_DOC="$ROOT/specs/core/SPEC-033-autopilot-policy.md"
SKILL_DOC="$SCRIPT_DIR/SKILL.md"
SHIP_STEP="$ROOT/skills/orchestrate/steps/11-ship.md"

if grep -qF '"correction_seq": null' "$SPEC33_DOC" \
  && grep -qF '"correction_seq": null' "$SKILL_DOC"; then
  pass "cs1 SPEC-033 M13 and SKILL.md M13 carry the 20th key \"correction_seq\": null"
else
  fail "cs1 the schema fence lacks correction_seq"
fi

if grep -qE 'makes it \*\*20\*\*' "$SPEC33_DOC" \
  && grep -qF 'Top-level key count is 20 since CDT-854' "$SKILL_DOC"; then
  pass "cs2 both homes fix the top-level key count at 20 (schema_version stays 1)"
else
  fail "cs2 a home still claims 19 keys"
fi

if grep -qF 'MUST NOT write `decided_by: operator`' "$SPEC33_DOC" \
  && grep -qF 'A run never writes `decided_by: operator`' "$SKILL_DOC"; then
  pass "cs3 the law is stated in plain words: a run never writes the operator ruling"
else
  fail "cs3 a home lacks the run-never-writes-operator rule"
fi

if grep -qF 'actor: claude-opus-driver' "$SKILL_DOC" \
  && grep -qF 'actor: claude-opus-driver' "$SHIP_STEP"; then
  pass "cs4 the actor stamp is named beside the decided_by stamp (SKILL.md + 11-ship.md)"
else
  fail "cs4 the actor stamp is missing from a home"
fi

if grep -qF -- '--correction-seq N' "$SPEC33_DOC" \
  && grep -qF -- '--correction-seq N' "$SKILL_DOC" \
  && grep -qF -- '--correction-seq' "$SHIP_STEP"; then
  pass "cs5 the field contract names the writer flag in all three homes"
else
  fail "cs5 a home lacks the --correction-seq contract"
fi

if grep -qF 'quarantine/<TICKET>.jsonl' "$SKILL_DOC" \
  && grep -qF 'card_provenance_violation' "$SKILL_DOC"; then
  pass "cs6 SKILL.md names chiefd's refusal: the quarantine file and the violation"
else
  fail "cs6 the chiefd-side reading is missing from SKILL.md"
fi

if grep -qF 'waits for the operator' "$SHIP_STEP" \
  && grep -qF 'never license an `operator` card' "$SHIP_STEP"; then
  pass "cs7 11-ship.md: a BC7 halt waits for the operator, pre-answers never license a card"
else
  fail "cs7 11-ship.md lacks the halt-waits-for-the-operator rule"
fi

if grep -qF 'never answer a BC7 halt' "$SCRIPT_DIR/self-answer.md" \
  && grep -qF 'Operator answers' "$SCRIPT_DIR/self-answer.md"; then
  pass "cs8 self-answer.md R2: ticket pre-answers stay auto-only, never a BC7 answer"
else
  fail "cs8 self-answer.md lacks the pre-answer scope rule"
fi

if grep -qF 'Usage: append-card.sh' "$APPEND" \
  && grep -qF '[--correction-seq N]' "$APPEND"; then
  pass "cs9 the writer's usage line advertises [--correction-seq N]"
else
  fail "cs9 usage line lacks the flag"
fi

# cs10 — the self-answer scenario on the writer: a BC7 halt with pre-answers
# present records an `auto` halt card carrying correction_seq null; the same
# run's operator ruling is refused; the operator's own card, carrying the link,
# writes.
reset
RC=$(rc_of bash "$APPEND" orchestrate CDT-CS plan-approve halt auto null 0 7 \
  run-1 1 10 orchestrator "BC7: pre-answers never answer an operator-only halt")
L=$(ledger CDT-CS)
if [ "$RC" -eq 0 ] && jq -e '
  .decided_by == "auto" and .actor == "orchestrator" and .correction_seq == null
  and .blocking_condition == 7 and .decision == "halt"
  and (keys_unsorted | length) == 20
' "$L" >/dev/null 2>&1; then
  pass "cs10a a BC7 halt with pre-answers records an auto card with correction_seq null"
else
  fail "cs10a rc=$RC card=$(cat "$L" 2>/dev/null)"
fi
BEFORE=$(cat "$L")
RC=$(rc_of bash "$APPEND" orchestrate CDT-CS ship-choice merge operator patch 90 null \
  run-1 1 10 claude-opus-driver "the run writes its own ruling")
if [ "$RC" -eq 64 ] && [ "$(cat "$L")" = "$BEFORE" ]; then
  pass "cs10b the run's own operator card is refused (64) and appends nothing"
else
  fail "cs10c rc=$RC ledger=$(cat "$L" 2>/dev/null)"
fi
RC=$(rc_of bash "$APPEND" orchestrate CDT-CS ship-choice merge operator patch 90 null \
  run-1 1 10 claude-opus-driver "the operator's ruling, journaled" --correction-seq 41)
if [ "$RC" -eq 0 ] && jq -e '.decided_by == "operator" and .correction_seq == 41' \
  "$L" >/dev/null 2>&1; then
  pass "cs10d the linked operator card writes with correction_seq 41 as the 20th key"
else
  fail "cs10e rc=$RC ledger=$(tail -1 "$L" 2>/dev/null)"
fi

# cs11: the reader backfills a pre-CDT-854 19-key line and keeps the link of a
# 20-key one — the schema stays v1 on both sides.
reset
mkdir -p "$AUTODIR"
LEGACY_CS=$(ledger CDT-CSLEG)
printf '%s\n' "$BEFORE" | jq -c 'del(.correction_seq)' > "$LEGACY_CS"
OUT=$(bash "$READ" CDT-CSLEG 2>/dev/null) || OUT=""
BF=$(printf '%s' "$OUT" | jq -e '.[0].correction_seq == null' >/dev/null 2>&1 && echo y || echo n)
if [ "$BF" = "y" ]; then
  pass "cs11a read-cards.sh backfills a pre-CDT-854 card's correction_seq as null"
else
  fail "cs11b legacy backfill: out=$OUT"
fi

# cs12 — AC4/AC5, the rule in BOTH homes: the BC7 halt's waiting rule and the
# pre-answer scope are stated in the step doc AND in skills/autopilot/SKILL.md
# M13 (SPEC-044 ### CDT-854 AC5 names both).
if grep -qF -- 'waits for the operator' "$SHIP_STEP" \
   && grep -qF -- 'never answer a BC7' "$SHIP_STEP" \
   && grep -qF -- 'A BC7 halt waits for the operator' "$SKILL_DOC" \
   && grep -qF -- 'never answer a BC7 halt' "$SKILL_DOC" \
   && grep -qF -- 'Operator answers' "$SKILL_DOC"; then
  pass "cs12 the BC7-wait + pre-answer-scope rule is in 11-ship.md and in SKILL.md M13"
else
  fail "cs12 the BC7-wait / pre-answer rule is missing from a home"
fi

# cs13 — AC4 as a scenario, not a grep: a ticket that carries operator
# pre-answers runs the self-answer R2 walk. The pre-answers answer the gate
# autopilot passes by itself (an `auto` card), the BC7 records its halt card and
# waits, and the ledger ends with NO operator stamp and no link anywhere — the
# answer the pre-answers cannot give is the one the writer refuses to mint.
reset
TICKET_DOC="$TMP/ticket-CDT-CS13.md"
cat > "$TICKET_DOC" <<'TICKET'
# CDT-CS13 — ship the patch

## Operator answers
1. scope: confirmed, proceed with the plan
2. bump: patch
TICKET
# The gate autopilot passes by itself: the pre-answer is the answer, the card is
# `auto` (self-answer.md R2), and it carries no link.
RC=$(rc_of bash "$APPEND" orchestrate CDT-CS13 plan-approve approve auto null 90 null \
  run-13 1 10 orchestrator "auto from the ticket pre-answers: scope confirmed")
L13=$(ledger CDT-CS13)
if [ "$RC" -ne 0 ]; then
  fail "cs13a pre-answered auto gate rc=$RC"
fi
# The BC7 halt: pre-answers present, the gate is operator-only, so the run halts
# and records its halt card, decided_by auto.
RC=$(rc_of bash "$APPEND" orchestrate CDT-CS13 ship-choice halt auto null 0 7 \
  run-13 1 10 orchestrator "BC7: the ship gate is operator-only, the halt waits")
# The answer the pre-answers cannot give, written by the run: refused.
BEFORE13=$(cat "$L13")
RC=$(rc_of bash "$APPEND" orchestrate CDT-CS13 ship-choice merge operator patch 90 null \
  run-13 1 10 claude-opus-driver "the pre-answer read as an operator ruling")
AFTER13=$(cat "$L13")
CS13=$(bash "$READ" CDT-CS13 2>/dev/null)
N13=$(printf '%s' "$CS13" | jq -r 'length')
OPS13=$(printf '%s' "$CS13" | jq -r '[.[] | select(.decided_by == "operator" or .actor == "claude-opus-driver")] | length')
LINKS13=$(printf '%s' "$CS13" | jq -r '[.[] | select(.correction_seq != null)] | length')
TERMINAL13=$(printf '%s' "$CS13" | jq -r '.[-1].decision')
if [ "$RC" -eq 64 ] && [ "$BEFORE13" = "$AFTER13" ] && [ "$N13" = "2" ] \
   && [ "$OPS13" = "0" ] && [ "$LINKS13" = "0" ] && [ "$TERMINAL13" = "halt" ]; then
  pass "cs13 scenario: pre-answered auto gate + BC7 halt card, no operator card, no link, the halt stands"
else
  fail "cs13 rc=$RC cards=$N13 operator_cards=$OPS13 terminal=$TERMINAL13 ledger=$(cat "$L13" 2>/dev/null)"
fi

# =============================================================================
# CDT-960 AC7: chief-e2e-gate.sh skip/pass/stale/dirty/missing fixtures.
# The fixture repo has a real origin/HEAD merge-base and a web-only branch diff.
# =============================================================================
GATE_REPO="$TMP/chief-e2e-gate-repo"
GATE_RECORD="$TMP/chief-e2e-pass.json"
GATE_HELPER="$SCRIPT_DIR/chief-e2e-gate.sh"
if git init -q -b master "$GATE_REPO"; then
  mkdir -p "$GATE_REPO/control-plane/cmd/chiefd/web"
  printf 'base\n' > "$GATE_REPO/control-plane/cmd/chiefd/web/app.js"
  printf 'base\n' > "$GATE_REPO/README.md"
  git -C "$GATE_REPO" add README.md control-plane/cmd/chiefd/web/app.js
  git -C "$GATE_REPO" -c user.name=e2e -c user.email=e2e@invalid commit -q -m base
  git -C "$GATE_REPO" update-ref refs/remotes/origin/master HEAD
  git -C "$GATE_REPO" symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/master
  git -C "$GATE_REPO" checkout -q -b feat/skip
  printf 'skip\n' >> "$GATE_REPO/README.md"
  git -C "$GATE_REPO" add README.md
  git -C "$GATE_REPO" -c user.name=e2e -c user.email=e2e@invalid commit -q -m skip
  SKIP_OUT=$(cd "$GATE_REPO" && bash "$GATE_HELPER" 2>&1); SKIP_RC=$?
  if [ "$SKIP_RC" -eq 0 ] && printf '%s\n' "$SKIP_OUT" | grep -qF 'SKIP chief-e2e'; then
    pass "cdt960 gate skip: web-untouched diff skips"
  else
    fail "cdt960 gate skip rc=$SKIP_RC out=$SKIP_OUT"
  fi

  git -C "$GATE_REPO" checkout -q -b feat/web master
  printf 'web change\n' >> "$GATE_REPO/control-plane/cmd/chiefd/web/app.js"
  git -C "$GATE_REPO" add control-plane/cmd/chiefd/web/app.js
  git -C "$GATE_REPO" -c user.name=e2e -c user.email=e2e@invalid commit -q -m web
  GATE_HEAD=$(git -C "$GATE_REPO" rev-parse HEAD)
  jq -n --arg commit "$GATE_HEAD" --arg command 'bash control-plane/cmd/chiefd/web/test-chief-e2e.sh' \
    '{commit:$commit,tree_clean:true,command:$command,result:"PASS",cases:25}' > "$GATE_RECORD"
  PASS_OUT=$(cd "$GATE_REPO" && CHIEF_E2E_PASS_RECORD="$GATE_RECORD" bash "$GATE_HELPER" 2>&1); PASS_RC=$?
  if [ "$PASS_RC" -eq 0 ] && printf '%s\n' "$PASS_OUT" | grep -qF 'PASS chief-e2e:' \
     && printf '%s\n' "$PASS_OUT" | grep -qF 'test-chief-e2e.sh'; then
    pass "cdt960 gate pass: final-HEAD clean record cites the suite"
  else
    fail "cdt960 gate pass rc=$PASS_RC out=$PASS_OUT"
  fi

  jq '.commit = "0000000000000000000000000000000000000000"' "$GATE_RECORD" > "$GATE_RECORD.stale"
  mv "$GATE_RECORD.stale" "$GATE_RECORD"
  STALE_OUT=$(cd "$GATE_REPO" && CHIEF_E2E_PASS_RECORD="$GATE_RECORD" bash "$GATE_HELPER" 2>&1); STALE_RC=$?
  if [ "$STALE_RC" -eq 1 ] && printf '%s\n' "$STALE_OUT" | grep -qF 'HALT BC7 chief-e2e test-chief-e2e.sh: stale pass record'; then
    pass "cdt960 gate stale-commit: stale record halts BC7"
  else
    fail "cdt960 gate stale rc=$STALE_RC out=$STALE_OUT"
  fi

  jq -n --arg commit "$GATE_HEAD" --arg command 'bash control-plane/cmd/chiefd/web/test-chief-e2e.sh' \
    '{commit:$commit,tree_clean:true,command:$command,result:"PASS",cases:25}' > "$GATE_RECORD"
  printf 'dirty\n' > "$GATE_REPO/dirty.txt"
  DIRTY_OUT=$(cd "$GATE_REPO" && CHIEF_E2E_PASS_RECORD="$GATE_RECORD" bash "$GATE_HELPER" 2>&1); DIRTY_RC=$?
  rm -f "$GATE_REPO/dirty.txt"
  if [ "$DIRTY_RC" -eq 1 ] && printf '%s\n' "$DIRTY_OUT" | grep -qF 'HALT BC7 chief-e2e test-chief-e2e.sh: invoking tree is dirty'; then
    pass "cdt960 gate dirty-tree: dirty invoking tree halts BC7"
  else
    fail "cdt960 gate dirty rc=$DIRTY_RC out=$DIRTY_OUT"
  fi

  rm -f "$GATE_RECORD"
  MISSING_OUT=$(cd "$GATE_REPO" && CHIEF_E2E_PASS_RECORD="$GATE_RECORD" bash "$GATE_HELPER" 2>&1); MISSING_RC=$?
  if [ "$MISSING_RC" -eq 1 ] && printf '%s\n' "$MISSING_OUT" | grep -qF 'HALT BC7 chief-e2e test-chief-e2e.sh: missing pass record'; then
    pass "cdt960 gate missing-record: missing record halts BC7"
  else
    fail "cdt960 gate missing rc=$MISSING_RC out=$MISSING_OUT"
  fi

  # DRIVER-RULING-960-SHIP-1 item 4: a shipped ticket named in the known-fail
  # register halts BC7; a different ticket with the same register passes.
  git -C "$GATE_REPO" checkout -q -b feat/CDT-959 feat/web
  mkdir -p "$GATE_REPO/control-plane/cmd/chiefd/web"
  printf '%s\n' '[{"case":"demo","ticket":"CDT-959","match":"expected failure","reason":"temporary register entry"}]' \
    > "$GATE_REPO/control-plane/cmd/chiefd/web/test-chief-e2e-known-fail.json"
  git -C "$GATE_REPO" add control-plane/cmd/chiefd/web/test-chief-e2e-known-fail.json
  git -C "$GATE_REPO" -c user.name=e2e -c user.email=e2e@invalid commit -q -m 'register names CDT-959'
  TICKET_HEAD=$(git -C "$GATE_REPO" rev-parse HEAD)
  jq -n --arg commit "$TICKET_HEAD" --arg command 'bash control-plane/cmd/chiefd/web/test-chief-e2e.sh' \
    '{commit:$commit,tree_clean:true,command:$command,result:"PASS",cases:25}' > "$GATE_RECORD"
  TICKET_OUT=$(cd "$GATE_REPO" && CHIEF_E2E_PASS_RECORD="$GATE_RECORD" bash "$GATE_HELPER" 2>&1); TICKET_RC=$?
  if [ "$TICKET_RC" -eq 1 ] && printf '%s\n' "$TICKET_OUT" | grep -qF 'HALT BC7 chief-e2e test-chief-e2e.sh: known-fail register names the shipped ticket CDT-959'; then
    pass "cdt960 gate ticket-in-register: shipped ticket named in the register halts BC7"
  else
    fail "cdt960 gate ticket-in-register rc=$TICKET_RC out=$TICKET_OUT"
  fi

  git -C "$GATE_REPO" checkout -q -b feat/CDT-958 feat/CDT-959
  printf 'other ticket\n' >> "$GATE_REPO/README.md"
  git -C "$GATE_REPO" add README.md
  git -C "$GATE_REPO" -c user.name=e2e -c user.email=e2e@invalid commit -q -m 'other ticket'
  OTHER_HEAD=$(git -C "$GATE_REPO" rev-parse HEAD)
  jq -n --arg commit "$OTHER_HEAD" --arg command 'bash control-plane/cmd/chiefd/web/test-chief-e2e.sh' \
    '{commit:$commit,tree_clean:true,command:$command,result:"PASS",cases:25}' > "$GATE_RECORD"
  OTHER_OUT=$(cd "$GATE_REPO" && CHIEF_E2E_PASS_RECORD="$GATE_RECORD" bash "$GATE_HELPER" 2>&1); OTHER_RC=$?
  if [ "$OTHER_RC" -eq 0 ] && printf '%s\n' "$OTHER_OUT" | grep -qF 'PASS chief-e2e:'; then
    pass "cdt960 gate ticket-not-in-register: another shipped ticket passes with the register present"
  else
    fail "cdt960 gate ticket-not-in-register rc=$OTHER_RC out=$OTHER_OUT"
  fi
else
  fail "cdt960 gate fixture repository init failed"
fi

# =============================================================================
# Summary
# =============================================================================
echo ""
echo "PASS=$PASS FAIL=$FAIL"
[ "$FAIL" -ne 0 ] && exit 1
exit 0
