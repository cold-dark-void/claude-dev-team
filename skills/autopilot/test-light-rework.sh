#!/usr/bin/env bash
#
# skills/autopilot/test-light-rework.sh — SPEC-033 ### CDT-896 ACs A–F
# (light-tier autopilot extra review round, M17).
#
# Sections:
#  lr1..lr15 — fixture rows from fixtures/light-rework.json run against the
#    real rework-budget.sh (AC A grant + fail-closed, AC D halt rows incl.
#    prose-test rows lr13–lr15, AC E size-does-not-grant, concreteness-positive
#    Makefile/`make test` grant lr12).
#    Each row checks exit code, verdict, and the one-line reason substring;
#    stdin and path-arg input forms alternate.
#  c1..c7 — CDT-892 replay card path (AC B, C): the grant writes exactly ONE
#    decided_by:auto plan-approve decision:rework card via append-card.sh
#    carrying the freeze budget snapshot (AC9 path 1) + fresh wall_clock_s,
#    with zero operator/user cards; c7 static-pins the AC C round-3 APPROVE
#    continuation prose in 09-review.md (proceed, no card, no evaluator call).
#  h — every AC D halt row (13 rows) writes the BC1 plan-approve halt card
#    (blocking_condition 1, decided_by auto) through append-card.sh.
#  s1..s6 — static needles (AC F): SPEC-033 M17 + Version History row,
#    skills/autopilot/SKILL.md mirror (pinned to exactly one heading),
#    SPEC-009 light-path pointer, 09-review.md light-branch wiring +
#    preserved single-pass wording.
#  x1..x4 — TL round-1/2 regression bites: a multi-document input emits exactly
#    ONE fail-closed halt; padded file/identity fields cannot bypass the
#    repeat check; `make test`/`npm test`/`pytest -q`/`bash t.sh`/`src/x.sh`
#    + `Makefile` do not false-halt; punctuated prose ("see above.") and
#    runner-prefixed English sentences ("go ahead and fix it", "make sure it
#    works") each halt (fixture rows lr13–lr15 pin the same).
#
# No live council, agent, journal, or chiefd. Writes only under a hermetic
# TMPDIR (never the real .claude/autopilot/). THIS SCRIPT IS A SUBPROCESS
# CLI — NEVER SOURCE IT.

set -u

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(cd "$SCRIPT_DIR/../.." && pwd)

# shellcheck source=../../tests/lib/hermetic.sh
. "$ROOT/tests/lib/hermetic.sh"
hermetic_init

EVAL="$SCRIPT_DIR/rework-budget.sh"
APPEND="$SCRIPT_DIR/append-card.sh"
FIX="$SCRIPT_DIR/fixtures/light-rework.json"
SPEC33="$ROOT/specs/core/SPEC-033-autopilot-policy.md"
SPEC009="$ROOT/specs/core/SPEC-009-ticket-workflow.md"
SKILL="$SCRIPT_DIR/SKILL.md"
REVIEW="$ROOT/skills/orchestrate/steps/09-review.md"

PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); echo "PASS: $1"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }

if ! command -v jq >/dev/null 2>&1; then
  echo "FAIL: jq not found; cannot run this suite" >&2
  exit 1
fi
for f in "$EVAL" "$APPEND" "$FIX" "$SPEC33" "$SPEC009" "$SKILL" "$REVIEW"; do
  if [ ! -f "$f" ]; then
    echo "FAIL: fixture/source file missing: $f" >&2
    exit 1
  fi
done

TMP=$(mktemp -d "${TMPDIR:-/tmp}/light-rework-test.XXXXXX")
cleanup() { rm -rf "$TMP"; hermetic_cleanup; }
trap cleanup EXIT

# ---- Hermetic fixture git repo (fake MROOT via git-common-dir) -------------
FX="$TMP/mroot"
mkdir -p "$FX"
git init -b master -q "$FX" || { echo "FAIL: git init" >&2; exit 1; }
cd "$FX" || { echo "FAIL: cd $FX" >&2; exit 1; }
AUTODIR="$FX/.claude/autopilot"
ledger() { echo "$AUTODIR/$1.jsonl"; }

# run_capture <cmd...> -> sets G_OUT, G_ERR, G_RC.
run_capture() {
  local errfile
  errfile=$(mktemp "${TMPDIR:-/tmp}/lrw-err.XXXXXX")
  G_OUT=$("$@" 2>"$errfile")
  G_RC=$?
  G_ERR=$(cat "$errfile")
  rm -f "$errfile"
}

# =========================================================================
# lr rows — evaluator fixture replay (AC A, D, E)
# =========================================================================
NROW=$(jq '.fixtures | length' "$FIX")
[ "$NROW" -ge 15 ] || fail "fixture row count $NROW < 15"
i=0
while [ "$i" -lt "$NROW" ]; do
  id=$(jq -r ".fixtures[$i].id" "$FIX")
  expect=$(jq -r ".fixtures[$i].expect" "$FIX")
  want=$(jq -r ".fixtures[$i].reason_contains" "$FIX")
  payload="$TMP/in-$i.json"
  if jq -e ".fixtures[$i] | has(\"raw\")" "$FIX" >/dev/null; then
    jq -r ".fixtures[$i].raw" "$FIX" > "$payload"
  else
    jq -c ".fixtures[$i].input" "$FIX" > "$payload"
  fi
  # Alternate input forms: even rows on stdin, odd rows via path arg.
  if [ $((i % 2)) -eq 0 ]; then
    G_OUT=$(bash "$EVAL" < "$payload" 2>/dev/null); G_RC=$?
  else
    G_OUT=$(bash "$EVAL" "$payload" 2>/dev/null); G_RC=$?
  fi
  verdict=$(printf '%s' "$G_OUT" | jq -r '.verdict // "none"' 2>/dev/null)
  reason=$(printf '%s' "$G_OUT" | jq -r '.reason // ""' 2>/dev/null)
  want_rc=1; [ "$expect" = "grant" ] && want_rc=0
  if [ "$G_RC" -eq "$want_rc" ] && [ "$verdict" = "$expect" ] \
     && printf '%s' "$reason" | grep -qF -- "$want"; then
    pass "$id: verdict $expect + reason '$want' (exit $G_RC)"
  else
    fail "$id: rc=$G_RC (want $want_rc) verdict='$verdict' (want $expect) reason='$reason' (want substring '$want')"
  fi
  i=$((i + 1))
done

# single-line compact JSON object with exactly the verdict+reason keys
bash "$EVAL" < <(jq -c '.fixtures[0].input' "$FIX") > "$TMP/one.out" 2>/dev/null
keys=$(jq -r 'keys | join(",")' "$TMP/one.out" 2>/dev/null)
lines=$(wc -l < "$TMP/one.out" | tr -d ' ')
if [ "$keys" = "reason,verdict" ] && [ "$lines" = "1" ]; then
  pass "evaluator stdout is one compact {reason,verdict} JSON line"
else
  fail "evaluator stdout shape: lines=$lines keys='$keys'"
fi

# wrong argc is a usage error (64), not a grant and not a silent halt
run_capture bash "$EVAL" "$TMP/in-0.json" "$TMP/in-1.json"
if [ "$G_RC" -eq 64 ]; then
  pass "argc 2 -> exit 64 (usage)"
else
  fail "argc 2: rc=$G_RC (want 64)"
fi

# x1 — multi-document input (two concatenated qualifying objects) is malformed:
# exactly ONE fail-closed halt line, never two verdicts, never a grant.
cat "$TMP/in-0.json" "$TMP/in-0.json" > "$TMP/multi.json"
run_capture bash "$EVAL" "$TMP/multi.json"
mlines=$(printf '%s\n' "$G_OUT" | grep -c .)
mverdict=$(printf '%s' "$G_OUT" | jq -r '.verdict' 2>/dev/null)
if [ "$G_RC" -eq 1 ] && [ "$mlines" = "1" ] && [ "$mverdict" = "halt" ] \
   && printf '%s' "$G_OUT" | grep -qF 'exactly one JSON document'; then
  pass "x1: two concatenated documents -> one halt line, 'exactly one JSON document'"
else
  fail "x1: rc=$G_RC lines=$mlines out='$G_OUT'"
fi

# x2 — padded file/identity fields cannot bypass the repeat check (M17 (c)):
jq -c '.fixtures[1].input | .round2.blocking[1].file = "  skills/x/b.sh "
       | .round2.blocking[1].identity = "  AC-C  "' "$FIX" > "$TMP/pad.json"
run_capture bash "$EVAL" "$TMP/pad.json"
if [ "$G_RC" -eq 1 ] && printf '%s' "$G_OUT" | grep -qF 'repeats a round-1 finding'; then
  pass "x2: padded file/identity repeat is detected (trim-normalized)"
else
  fail "x2: rc=$G_RC out='$G_OUT'"
fi

# x3 — concreteness positives: Makefile + `make test`/`npm test`/`pytest -q`,
# a runner+test-file command, and a bare path-shaped token all grant on a
# shrinking qualifying set (no false-halt).
cat > "$TMP/conc.json" <<'EOF'
{"autopilot_on":true,"tier":"light","extra_round_granted":false,
 "round1":{"blocking":[
   {"file":"Makefile","test":"make test","identity":"AC-A"},
   {"file":"package.json","test":"npm test","identity":"AC-B"},
   {"file":"app/cli.py","test":"pytest -q","identity":"AC-C"},
   {"file":"docs/r.md","test":"see the notes","identity":"nit-1"},
   {"file":"app/cli.py","test":"pytest -q","identity":"AC-D"}]},
 "round2":{"blocking":[
   {"file":"Makefile","test":"make test","identity":"AC-E"},
   {"file":"package.json","test":"npm test","identity":"AC-F"},
   {"file":"app/cli.py","test":"bash t.sh","identity":"AC-G"},
   {"file":"src/x.sh","test":"src/x.sh","identity":"AC-H"}]}}
EOF
run_capture bash "$EVAL" "$TMP/conc.json"
if [ "$G_RC" -eq 0 ] && [ "$(printf '%s' "$G_OUT" | jq -r '.verdict')" = "grant" ]; then
  pass "x3: Makefile + make test/npm test/pytest -q/bash t.sh/src/x.sh grant (no false-halt)"
else
  fail "x3: rc=$G_RC out='$G_OUT'"
fi

# x4 — TL round-2 repro triplet: punctuated prose and runner-prefixed English
# sentences must each halt (exit 1), never pass as a concrete test.
x4_ok=1
for t in 'see above.' 'go ahead and fix it' 'make sure it works'; do
  jq -c --arg t "$t" '.fixtures[12].input | .round2.blocking[0].test = $t' "$FIX" > "$TMP/x4.json"
  bash "$EVAL" "$TMP/x4.json" >/dev/null 2>&1
  rc=$?
  [ "$rc" -eq 1 ] || { x4_ok=0; echo "  x4 leaked rc=$rc for test='$t'" >&2; }
done
if [ "$x4_ok" = "1" ]; then
  pass "x4: 'see above.' / 'go ahead and fix it' / 'make sure it works' each halt"
else
  fail "x4: prose test leaked a grant"
fi

# =========================================================================
# c1..c6 — CDT-892 replay grant writes exactly one auto rework card (AC B, C)
# =========================================================================
# Freeze: the plan-approve approve card carries the AC9 budget snapshot.
FREEZE_META='{"iteration_cap":25,"wall_clock_cap_s":2700,"tier":"M","source":"auto","signals":{"tasks":3,"projected_loc":400,"waves":1}}'
AUTOPILOT_BUDGET_META="$FREEZE_META" bash "$APPEND" orchestrate CDT-892R plan-approve approve auto null \
  88 null run-lr 5 240 orchestrator "plan approved with frozen budget" >/dev/null 2>&1 \
  || { fail "c0: freeze card write failed"; }
jq -c '.fixtures[0].input' "$FIX" > "$TMP/replay.json"
run_capture bash "$EVAL" "$TMP/replay.json"
if [ "$G_RC" -eq 0 ]; then
  pass "c1: CDT-892 replay (7 -> 3 qualifying) grants the extra round"
else
  fail "c1: replay grant rc=$G_RC out=$G_OUT"
fi
# Grant card: freeze budget snapshot (path 1) + fresh iteration/wall_clock_s.
REWORK_RATIONALE="M17 auto extra round: round-1 blocking 7 > round-2 blocking 3; each remaining blocker names a file and a test; no repeat; no prior extra round"
AUTOPILOT_BUDGET_META="$FREEZE_META" bash "$APPEND" orchestrate CDT-892R plan-approve rework auto null \
  88 null run-lr 8 410 orchestrator "$REWORK_RATIONALE" >/dev/null 2>&1 \
  || fail "c2: rework card write failed"
L=$(ledger CDT-892R)
if [ "$(wc -l < "$L" | tr -d ' ')" = "2" ]; then
  pass "c2: grant writes exactly one card (ledger = freeze + rework)"
else
  fail "c2: ledger line count $(wc -l < "$L" | tr -d ' ') != 2"
fi
card=$(sed -n '2p' "$L")
got=$(printf '%s' "$card" | jq -r '[.schema_version,.gate,.decision,.decided_by,(.blocking_condition|tostring),(.bump|tostring),.actor] | join(",")' 2>/dev/null)
if [ "$got" = "1,plan-approve,rework,auto,null,null,orchestrator" ]; then
  pass "c3: card is schema_version 1 plan-approve rework auto bc=null bump=null actor=orchestrator"
else
  fail "c3: card fields '$got' (want 1,plan-approve,rework,auto,null,null,orchestrator)"
fi
bgot=$(printf '%s' "$card" | jq -r '[.budget.iteration_cap,.budget.wall_clock_cap_s,.budget.tier,.budget.source,(.budget.signals|tojson),.budget.wall_clock_s,.budget.iteration] | join(",")' 2>/dev/null)
if [ "$bgot" = "25,2700,M,auto,{\"tasks\":3,\"projected_loc\":400,\"waves\":1},410,8" ]; then
  pass "c4: budget = freeze snapshot copied + fresh wall_clock_s/iteration (AC9 path 1)"
else
  fail "c4: budget '$bgot' (want 25,2700,M,auto,signals,410,8)"
fi
if printf '%s' "$card" | jq -e '.rationale | contains("7") and contains("3") and contains("file") and contains("test")' >/dev/null 2>&1; then
  pass "c5: rationale names both blocking counts and the file+test fact"
else
  fail "c5: rationale '$(printf '%s' "$card" | jq -r .rationale)'"
fi
if jq -s -e '[.[].decided_by] | all(. == "auto")' "$L" >/dev/null 2>&1 \
   && [ "$(jq -s '[.[] | select(.decision == "rework")] | length' "$L")" = "1" ]; then
  pass "c6: zero operator/user cards; exactly one rework card"
else
  fail "c6: decided_by set or rework count wrong in $L"
fi
# c7 — AC C continuation, static pin: the wiring's LR_RC=0 branch defines the
# round-3 APPROVE outcome as proceed-to-Step-10 with no card and no further
# evaluator call (the evaluator is consulted on REQUEST CHANGES only).
if grep -qF 'proceeds to Step 10 with no further card and no evaluator call' "$REVIEW"; then
  pass "c7: 09-review.md pins the round-3 APPROVE continuation (proceed, no card, no evaluator call)"
else
  fail "c7: round-3 APPROVE continuation prose lost from 09-review.md"
fi

# =========================================================================
# h1..h5 — each AC D halt case writes the BC1 halt card (AC D)
# =========================================================================
h_n=0
i=0
while [ "$i" -lt "$NROW" ]; do
  expect=$(jq -r ".fixtures[$i].expect" "$FIX")
  [ "$expect" = "halt" ] || { i=$((i + 1)); continue; }
  id=$(jq -r ".fixtures[$i].id" "$FIX")
  tkt="LRH-$(printf '%s' "$id" | tr 'a-z' 'A-Z')"
  jq -r ".fixtures[$i] | if has(\"raw\") then .raw else (.input|tojson) end" "$FIX" > "$TMP/h-$i.json"
  bash "$EVAL" < "$TMP/h-$i.json" >/dev/null 2>&1
  rc=$?
  # The workflow's BC1 path (SPEC-033 M8): the halt card is appended.
  bash "$APPEND" orchestrate "$tkt" plan-approve halt auto null \
    85 1 "run-$i" 6 300 orchestrator "light-path round-2 halt: evaluator verdict halt" >/dev/null 2>&1
  hcard=$(sed -n '1p' "$(ledger "$tkt")" 2>/dev/null)
  hgot=$(printf '%s' "$hcard" | jq -r '[.gate,.decision,.decided_by,(.blocking_condition|tostring)] | join(",")' 2>/dev/null)
  if [ "$rc" -eq 1 ] && [ "$hgot" = "plan-approve,halt,auto,1" ]; then
    pass "h: $id halt (exit 1) -> BC1 plan-approve halt auto bc=1 card"
  else
    fail "h: $id rc=$rc (want 1) card='$hgot'"
  fi
  h_n=$((h_n + 1))
  i=$((i + 1))
done
[ "$h_n" -ge 5 ] || fail "h-section: only $h_n halt rows exercised (< 5)"

# =========================================================================
# s1..s6 — static doc needles (AC F)
# =========================================================================
if grep -qF 'M17 — Light-tier automatic extra review round' "$SPEC33"; then
  pass "s1: SPEC-033 carries the M17 clause"
else
  fail "s1: SPEC-033 M17 clause missing"
fi
if grep -qE '^\| 2026-12-22 \| CDT-896:' "$SPEC33"; then
  pass "s2: SPEC-033 Version History has the dated CDT-896 row"
else
  fail "s2: no dated CDT-896 Version History row"
fi
if grep -qF 'SPEC-033 M17' "$SKILL" && grep -qF 'rework-budget.sh' "$SKILL"; then
  pass "s3: skills/autopilot/SKILL.md mirrors M17 once and names the evaluator"
else
  fail "s3: SKILL.md M17 mirror missing"
fi
if [ "$(grep -c '^### Light-tier automatic extra review round (SPEC-033 M17; CDT-896)$' "$SKILL")" = "1" ]; then
  pass "s3b: the SKILL.md M17 mirror heading appears exactly once (single home)"
else
  fail "s3b: SKILL.md M17 mirror heading count != 1"
fi
if grep -F 'single-pass TL diff review' "$SPEC009" | grep -qF 'SPEC-033 M17'; then
  pass "s4: SPEC-009 light-path bullet cites SPEC-033 M17"
else
  fail "s4: SPEC-009 light-path pointer missing"
fi
if grep -qF 'rework-budget.sh' "$REVIEW" && grep -qF 'AUTOPILOT_ON' "$REVIEW" \
   && grep -qF 'Branch on `LR_RC`' "$REVIEW" \
   && ! grep -qF 'Parse the Tech Lead' "$REVIEW"; then
  pass "s5: 09-review.md light branch invokes the evaluator, branches on LR_RC only, cites (no restatement)"
else
  fail "s5: 09-review.md wiring missing, LR_RC-branch pin lost, or M17 restated"
fi
if grep -qi 'single-pass' "$REVIEW"; then
  pass "s6: 09-review.md keeps the single-pass light wording"
else
  fail "s6: single-pass wording lost"
fi

echo "PASS=$PASS FAIL=$FAIL"
[ "$FAIL" -eq 0 ] || exit 1
exit 0
