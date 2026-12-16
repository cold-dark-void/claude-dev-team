#!/usr/bin/env bash
#
# metrics/test.sh — SPEC-026 + CDV-187 bite-tests for emit-outcome, outcome-rates, rollup
#
# Machine-check: bash skills/metrics/test.sh  (exit 0)
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.

set -u

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
source "$SCRIPT_DIR/../../tests/lib/skip.sh"
EMIT="$SCRIPT_DIR/emit-outcome.sh"
RATES="$SCRIPT_DIR/outcome-rates.sh"
ROLLUP="$SCRIPT_DIR/rollup.sh"

PASS=0
FAIL=0

pass() { PASS=$((PASS + 1)); echo "PASS: $1"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }

# ---- Temp git repo (fake MROOT via git-common-dir) ---------------------------
TMP=$(mktemp -d "${TMPDIR:-/tmp}/metrics-test.XXXXXX")
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT

git init -b master -q "$TMP" || { echo "FAIL: git init" >&2; exit 1; }
cd "$TMP" || { echo "FAIL: cd $TMP" >&2; exit 1; }

LEDGER=".claude/metrics/outcomes.jsonl"

emit() {
  bash "$EMIT" "$@"
}

rates() {
  bash "$RATES" "$@"
}

rollup() {
  bash "$ROLLUP" "$@"
}

reset_ledger() {
  rm -rf .claude/metrics
}

# =============================================================================
# 1. Append + append-only prior line identity
# =============================================================================
reset_ledger
emit "CDV-185" "T1" "ic4" "refactor" "M" "accepted" 2 1 0
RC=$?
LINES=$(wc -l < "$LEDGER" | tr -d ' ')
if [ "$RC" -eq 0 ] && [ "$LINES" -eq 1 ]; then
  pass "1a emit appends one line (rc=0)"
else
  fail "1a emit rc=$RC lines=$LINES (want 0 / 1)"
fi

LINE1=$(cat "$LEDGER")
emit "CDV-185" "T1b" "ic4" "refactor" "S" "accepted" 0 0 0
LINES=$(wc -l < "$LEDGER" | tr -d ' ')
LINE1_AFTER=$(head -n 1 "$LEDGER")
if [ "$LINES" -eq 2 ] && [ "$LINE1" = "$LINE1_AFTER" ]; then
  pass "1b second emit appends; prior line byte-identical"
else
  fail "1b append-only broken lines=$LINES prior_match=$([ "$LINE1" = "$LINE1_AFTER" ] && echo y || echo n)"
fi

# =============================================================================
# 2. Schema keys / enums / nulls
# =============================================================================
reset_ledger
emit "null" "null" "ic5" "null" "null" "escalated" "null" "null" "null"
REC=$(tail -n 1 "$LEDGER")
KEYS_OK=$(printf '%s' "$REC" | jq -e '
  has("ts") and has("ticket") and has("task_id") and has("agent")
  and has("task_class") and has("size") and has("outcome")
  and has("review_cycles") and has("qa_bounces") and has("council_overturns")
  and (.ticket == null) and (.task_id == null) and (.task_class == null)
  and (.size == null) and (.review_cycles == null) and (.qa_bounces == null)
  and (.council_overturns == null)
  and (.agent == "ic5") and (.outcome == "escalated")
  and (.ts | type == "number")
' >/dev/null 2>&1 && echo y || echo n)
if [ "$KEYS_OK" = "y" ]; then
  pass "2a schema keys + nulls + enums"
else
  fail "2a schema/nulls: $REC"
fi

# invalid agent / outcome → 64
RC=0
OUT=$(emit "t" "id" "tech-lead" "refactor" "M" "accepted" 0 0 0 2>&1) || RC=$?
if [ "$RC" -eq 64 ]; then
  pass "2b invalid agent exits 64"
else
  fail "2b invalid agent rc=$RC (want 64)"
fi

RC=0
OUT=$(emit "t" "id" "ic4" "refactor" "M" "success" 0 0 0 2>&1) || RC=$?
if [ "$RC" -eq 64 ]; then
  pass "2c invalid outcome exits 64"
else
  fail "2c invalid outcome rc=$RC (want 64)"
fi

RC=0
OUT=$(emit too few args 2>&1) || RC=$?
if [ "$RC" -eq 64 ]; then
  pass "2d wrong argc exits 64"
else
  fail "2d wrong argc rc=$RC (want 64)"
fi

# =============================================================================
# 3. Fail-open without jq (PATH without jq)
# =============================================================================
reset_ledger
NOJQ_BIN="$TMP/nojq-bin"
mkdir -p "$NOJQ_BIN"
for c in bash sh git date mkdir cat dirname pwd tr wc head tail uname; do
  p=$(command -v "$c" 2>/dev/null) || continue
  ln -sf "$p" "$NOJQ_BIN/$(basename "$p")"
done
BASH_ABS=$(command -v bash)
# Ensure jq is NOT on PATH for the child (invoke bash by absolute path)
RC=0
ERR=$(env PATH="$NOJQ_BIN" "$BASH_ABS" "$EMIT" "CDV-185" "T3" "ic4" "refactor" "M" "accepted" 0 0 0 2>&1 >/dev/null) || RC=$?
if [ "$RC" -eq 0 ] && [ ! -f "$LEDGER" ] && printf '%s' "$ERR" | grep -qi 'jq'; then
  pass "3 fail-open without jq (rc=0, no write, stderr notice)"
else
  fail "3 no-jq rc=$RC ledger=$([ -f "$LEDGER" ] && echo y || echo n) err=$ERR"
fi

# =============================================================================
# 4. Fail-open unwritable metrics dir
# =============================================================================
if ( skip_if_root "4 chmod 555" ); then
  reset_ledger
  mkdir -p .claude
  chmod 555 .claude
  RC=0
  ERR=$(emit "CDV-185" "T4" "ic4" "refactor" "M" "accepted" 0 0 0 2>&1 >/dev/null) || RC=$?
  chmod 755 .claude 2>/dev/null || true
  if [ "$RC" -eq 0 ] && [ ! -f "$LEDGER" ] && printf '%s' "$ERR" | grep -qi 'skipping\|cannot'; then
    pass "4 fail-open unwritable metrics dir"
  else
    fail "4 unwritable rc=$RC ledger=$([ -f "$LEDGER" ] && echo y || echo n) err=$ERR"
  fi
fi

# =============================================================================
# 5. Corrupt JSONL skipped by rates
# =============================================================================
reset_ledger
mkdir -p .claude/metrics
# 2 good + 1 corrupt + 1 good = 3 countable for (ic4, refactor)
emit "CDV-185" "c1" "ic4" "refactor" "M" "accepted" 1 0 0
printf 'NOT-JSON{{{\n' >> "$LEDGER"
emit "CDV-185" "c2" "ic4" "refactor" "M" "escalated" 2 0 0
emit "CDV-185" "c3" "ic4" "refactor" "M" "accepted" 0 0 0
JSON=$(rates ic4 refactor --json)
N=$(printf '%s' "$JSON" | jq -r '.n')
E=$(printf '%s' "$JSON" | jq -r '.escalated_count')
if [ "$N" = "3" ] && [ "$E" = "1" ]; then
  pass "5 corrupt JSONL line skipped (n=3 e=1)"
else
  fail "5 corrupt skip got n=$N e=$E json=$JSON"
fi

# =============================================================================
# 6. Cold-start silence n=3
# =============================================================================
reset_ledger
i=1
while [ "$i" -le 3 ]; do
  emit "CDV-185" "cs$i" "ic4" "refactor" "M" "escalated" 3 0 0
  i=$((i + 1))
done
HUMAN=$(OUTCOME_MIN_SAMPLES=5 rates ic4 refactor 2>/dev/null || true)
JSON=$(OUTCOME_MIN_SAMPLES=5 rates ic4 refactor --json)
ADV=$(printf '%s' "$JSON" | jq -r '.advisory')
N=$(printf '%s' "$JSON" | jq -r '.n')
if [ -z "$HUMAN" ] && [ "$ADV" = "false" ] && [ "$N" = "3" ]; then
  pass "6 cold-start silence n=3 (empty stdout, advisory=false)"
else
  fail "6 cold-start human='$HUMAN' adv=$ADV n=$N"
fi

# =============================================================================
# 7. Advisory fires n=5 high escalate rate on refactor
# =============================================================================
reset_ledger
# 3 escalated + 2 accepted = rate 0.6 ≥ 0.5, n=5
for i in 1 2 3; do
  emit "CDV-185" "a$i" "ic4" "refactor" "M" "escalated" 2 0 0
done
for i in 4 5; do
  emit "CDV-185" "a$i" "ic4" "refactor" "M" "accepted" 0 0 0
done
HUMAN=$(OUTCOME_MIN_SAMPLES=5 rates ic4 refactor 2>/dev/null || true)
JSON=$(OUTCOME_MIN_SAMPLES=5 rates ic4 refactor --json)
ADV=$(printf '%s' "$JSON" | jq -r '.advisory')
ALT=$(printf '%s' "$JSON" | jq -r '.alt')
N=$(printf '%s' "$JSON" | jq -r '.n')
E=$(printf '%s' "$JSON" | jq -r '.escalated_count')
if [ "$ADV" = "true" ] && [ "$ALT" = "ic5" ] && [ "$N" = "5" ] && [ "$E" = "3" ] \
  && printf '%s' "$HUMAN" | grep -q '^Advisory: ic4 escalated 3/5 refactor' \
  && printf '%s' "$HUMAN" | grep -q 'consider ic5'; then
  pass "7 advisory fires n=5 escalated 3/5 refactor → ic5"
else
  fail "7 advisory human='$HUMAN' json=$JSON"
fi

# =============================================================================
# 8. Boundary: impl-novel never advises ic4; no tech-lead alt
# =============================================================================
reset_ledger
# ic5 + impl-novel: high escalate, n=5 — alt empty → no advisory (never suggest ic4)
for i in 1 2 3 4 5; do
  emit "CDV-185" "n$i" "ic5" "impl-novel" "L" "escalated" 3 0 0
done
HUMAN=$(OUTCOME_MIN_SAMPLES=5 rates ic5 impl-novel 2>/dev/null || true)
JSON=$(OUTCOME_MIN_SAMPLES=5 rates ic5 impl-novel --json)
ADV=$(printf '%s' "$JSON" | jq -r '.advisory')
ALT=$(printf '%s' "$JSON" | jq -r '.alt')
if [ -z "$HUMAN" ] && [ "$ADV" = "false" ] && [ "$ALT" = "null" ]; then
  pass "8a impl-novel never advises ic4 (silence, alt=null)"
else
  fail "8a impl-novel boundary human='$HUMAN' json=$JSON"
fi

# ic5 + refactor may suggest ic4 (control — legal flip)
reset_ledger
for i in 1 2 3 4 5; do
  emit "CDV-185" "r$i" "ic5" "refactor" "M" "escalated" 2 0 0
done
JSON=$(OUTCOME_MIN_SAMPLES=5 rates ic5 refactor --json)
ALT=$(printf '%s' "$JSON" | jq -r '.alt')
ADV=$(printf '%s' "$JSON" | jq -r '.advisory')
if [ "$ADV" = "true" ] && [ "$ALT" = "ic4" ]; then
  pass "8b ic5+refactor may advise ic4 (legal)"
else
  fail "8b ic5 refactor control json=$JSON"
fi

# No agent path yields tech-lead / pm as alt
reset_ledger
for agent_tc in "ic4:refactor" "ic5:test" "local:impl-extend" "qa:test" "devops:infra" "ds:discovery"; do
  agent=${agent_tc%%:*}
  tc=${agent_tc##*:}
  for i in 1 2 3 4 5; do
    emit "CDV-185" "b${agent}$i" "$agent" "$tc" "M" "escalated" 3 0 0
  done
done
BAD_ALT=0
for agent_tc in "ic4:refactor" "ic5:test" "local:impl-extend" "qa:test" "devops:infra" "ds:discovery"; do
  agent=${agent_tc%%:*}
  tc=${agent_tc##*:}
  ALT=$(OUTCOME_MIN_SAMPLES=5 rates "$agent" "$tc" --json | jq -r '.alt // empty')
  case "$ALT" in
    tech-lead|pm|qa|devops|ds) BAD_ALT=1; echo "  bad alt for $agent/$tc: $ALT" >&2 ;;
  esac
done
if [ "$BAD_ALT" -eq 0 ]; then
  pass "8c no tech-lead/pm (or other boundary-cross) alt ever proposed"
else
  fail "8c boundary-crossing alt detected"
fi

# =============================================================================
# 9. Rates treat only escalated as failure metric
# =============================================================================
reset_ledger
# 2 accepted + 2 rejected + 1 escalated → n=5, escalated_count=1, rate=0.2
emit "CDV-185" "f1" "ic4" "test" "S" "accepted" 0 0 0
emit "CDV-185" "f2" "ic4" "test" "S" "accepted" 1 0 0
emit "CDV-185" "f3" "ic4" "test" "S" "rejected" 0 0 0
emit "CDV-185" "f4" "ic4" "test" "S" "rejected" 2 0 0
emit "CDV-185" "f5" "ic4" "test" "S" "escalated" 1 0 0
JSON=$(OUTCOME_MIN_SAMPLES=5 rates ic4 test --json)
N=$(printf '%s' "$JSON" | jq -r '.n')
E=$(printf '%s' "$JSON" | jq -r '.escalated_count')
RATE=$(printf '%s' "$JSON" | jq -r '.escalated_rate')
ADV=$(printf '%s' "$JSON" | jq -r '.advisory')
# rate 0.2 < 0.5; mean cycles (0+1+0+2+1)/5 = 0.8 < 2.0 → no advisory
if [ "$N" = "5" ] && [ "$E" = "1" ] && [ "$ADV" = "false" ] \
  && printf '%s' "$JSON" | jq -e '.escalated_rate == 0.2' >/dev/null; then
  pass "9 rates count only escalated as failure (e=1 rate=0.2; rejected ignored)"
else
  fail "9 failure metric json=$JSON"
fi

# null task_class excluded from aggregation
reset_ledger
for i in 1 2 3 4 5; do
  emit "CDV-185" "null$i" "ic4" "null" "M" "escalated" 5 0 0
done
JSON=$(OUTCOME_MIN_SAMPLES=5 rates ic4 refactor --json)
N=$(printf '%s' "$JSON" | jq -r '.n')
if [ "$N" = "0" ]; then
  pass "9b null task_class excluded from rates cells"
else
  fail "9b null class leaked n=$N json=$JSON"
fi

# =============================================================================
# 10. rollup.sh — usage exit 64
# =============================================================================
RC=0
OUT=$(rollup --section bogon 2>&1) || RC=$?
if [ "$RC" -eq 64 ]; then
  pass "10a rollup bad section exits 64"
else
  fail "10a rollup bad section rc=$RC out=$OUT"
fi

RC=0
OUT=$(rollup --unknown 2>&1) || RC=$?
if [ "$RC" -eq 64 ]; then
  pass "10b rollup unknown flag exits 64"
else
  fail "10b rollup unknown flag rc=$RC out=$OUT"
fi

# =============================================================================
# 11. rollup — missing sources present:false / exit 0
# =============================================================================
rm -rf .claude/council .claude/metrics .claude/tasks .worktrees
RC=0
JSON=$(rollup --json) || RC=$?
OK=$(printf '%s' "$JSON" | jq -e '
  .council.present == false
  and .outcomes.present == false
  and .worktree.present == false
  and has("council") and has("outcomes") and has("worktree")
' >/dev/null 2>&1 && echo y || echo n)
if [ "$RC" -eq 0 ] && [ "$OK" = "y" ]; then
  pass "11 missing sources present:false exit 0"
else
  fail "11 missing sources rc=$RC ok=$OK json=$JSON"
fi

# =============================================================================
# 13. rollup — council buckets
# =============================================================================
rm -rf .claude/council
mkdir -p .claude/council
cat > .claude/council/index.json << 'EOF'
{
  "task-a": [
    {"report_path":"a.md","max_verdict_confidence":90,"max_finding_confidence":null,"created_at":"2026-01-01"},
    {"report_path":"a2.md","max_verdict_confidence":60,"max_finding_confidence":null,"created_at":"2026-01-02"}
  ],
  "task-b": [
    {"report_path":"b.md","max_verdict_confidence":null,"max_finding_confidence":40,"created_at":"2026-01-03"}
  ]
}
EOF
JSON=$(rollup --json --section council)
OK=$(printf '%s' "$JSON" | jq -e '
  .council.present == true
  and .council.task_ids == 2
  and .council.entries == 3
  and .council.verdict_buckets.ge80 == 1
  and .council.verdict_buckets.b50_79 == 1
  and .council.verdict_buckets.lt50 == 0
  and .council.verdict_buckets.null == 1
' >/dev/null 2>&1 && echo y || echo n)
if [ "$OK" = "y" ]; then
  pass "13 council buckets ge80/b50_79/null (90,60,null)"
else
  fail "13 council buckets json=$JSON"
fi

# lt50 + missing field
cat > .claude/council/index.json << 'EOF'
{
  "t1": [
    {"report_path":"x.md","max_verdict_confidence":10,"max_finding_confidence":null,"created_at":"t"},
    {"report_path":"y.md","max_finding_confidence":5,"created_at":"t"}
  ]
}
EOF
JSON=$(rollup --json --section council)
OK=$(printf '%s' "$JSON" | jq -e '
  .council.entries == 2
  and .council.verdict_buckets.lt50 == 1
  and .council.verdict_buckets.null == 1
' >/dev/null 2>&1 && echo y || echo n)
if [ "$OK" = "y" ]; then
  pass "13b council lt50 + missing confidence → null"
else
  fail "13b council lt50 json=$JSON"
fi

# =============================================================================
# 14. rollup — outcomes aggregate + bad-line skip + null class key
# =============================================================================
rm -rf .claude/metrics
mkdir -p .claude/metrics
# Use emit for 3 good lines + inject corrupt + null task_class
emit "CDV-187" "o1" "ic4" "refactor" "M" "accepted" 1 0 0
printf 'NOT-JSON{{{\n' >> .claude/metrics/outcomes.jsonl
emit "CDV-187" "o2" "ic4" "refactor" "S" "escalated" 2 1 0
emit "null" "o3" "ic5" "null" "null" "rejected" "null" "null" "null"
JSON=$(rollup --json --section outcomes)
OK=$(printf '%s' "$JSON" | jq -e '
  .outcomes.present == true
  and .outcomes.n == 3
  and .outcomes.by_outcome.accepted == 1
  and .outcomes.by_outcome.escalated == 1
  and .outcomes.by_outcome.rejected == 1
  and .outcomes.by_agent.ic4 == 2
  and .outcomes.by_agent.ic5 == 1
  and .outcomes.by_task_class.refactor == 2
  and .outcomes.by_task_class["null"] == 1
' >/dev/null 2>&1 && echo y || echo n)
if [ "$OK" = "y" ]; then
  pass "14 outcomes aggregate + corrupt skip + null class key"
else
  fail "14 outcomes json=$JSON"
fi

# =============================================================================
# 15. rollup — worktree/task counts
# =============================================================================
rm -rf .worktrees .claude/tasks
mkdir -p .worktrees/wt-a .worktrees/wt-b .claude/tasks
# a file under .worktrees should not count as a worktree dir
printf 'x' > .worktrees/not-a-dir
printf '%s\n' '{"id":"t1","status":"pending"}' > .claude/tasks/t1.json
printf '%s\n' '{"id":"t2","status":"in_progress"}' > .claude/tasks/t2.json
printf '%s\n' '{"id":"t3","status":"completed"}' > .claude/tasks/t3.json
printf '%s\n' '{"id":"t4","status":"blocked"}' > .claude/tasks/t4.json
printf '%s\n' '{"id":"t5","status":"weird"}' > .claude/tasks/t5.json
JSON=$(rollup --json --section worktree)
OK=$(printf '%s' "$JSON" | jq -e '
  .worktree.present == true
  and .worktree.worktrees_n == 2
  and .worktree.tasks.pending == 1
  and .worktree.tasks.in_progress == 1
  and .worktree.tasks.completed == 1
  and .worktree.tasks.blocked == 1
  and .worktree.tasks.other == 1
  and .worktree.tasks.files_n == 5
' >/dev/null 2>&1 && echo y || echo n)
if [ "$OK" = "y" ]; then
  pass "15 worktree dirs=2 + task status tallies"
else
  fail "15 worktree json=$JSON"
fi

# =============================================================================
# 16. rollup — no-write guard (ledger/index mtimes byte-identity)
# =============================================================================
# Seed the write-owned surfaces
mkdir -p .claude/council .claude/metrics
printf '%s\n' '{"tid":[{"report_path":"r.md","max_verdict_confidence":80,"max_finding_confidence":null,"created_at":"t"}]}' \
  > .claude/council/index.json
printf '%s\n' '{"ts":1,"ticket":"X","task_id":"Y","agent":"ic4","task_class":"test","size":"S","outcome":"accepted","review_cycles":0,"qa_bounces":0,"council_overturns":0}' \
  > .claude/metrics/outcomes.jsonl

cp .claude/council/index.json "$TMP/before-ci.json"
cp .claude/metrics/outcomes.jsonl "$TMP/before-out.jsonl"
CI_MTIME=$(stat -c %Y .claude/council/index.json 2>/dev/null || stat -f %m .claude/council/index.json)
OUT_MTIME=$(stat -c %Y .claude/metrics/outcomes.jsonl 2>/dev/null || stat -f %m .claude/metrics/outcomes.jsonl)

# ensure mtime resolution gap
sleep 1
RC=0
rollup --json >/dev/null || RC=$?
rollup >/dev/null || RC=$?

CI_AFTER=$(stat -c %Y .claude/council/index.json 2>/dev/null || stat -f %m .claude/council/index.json)
OUT_AFTER=$(stat -c %Y .claude/metrics/outcomes.jsonl 2>/dev/null || stat -f %m .claude/metrics/outcomes.jsonl)

BYTE_OK=1
cmp -s "$TMP/before-ci.json" .claude/council/index.json || BYTE_OK=0
cmp -s "$TMP/before-out.jsonl" .claude/metrics/outcomes.jsonl || BYTE_OK=0

if [ "$RC" -eq 0 ] && [ "$BYTE_OK" -eq 1 ] \
  && [ "$CI_MTIME" = "$CI_AFTER" ] && [ "$OUT_MTIME" = "$OUT_AFTER" ]; then
  pass "16 no-write guard: ledgers byte-identical + mtime unchanged"
else
  fail "16 no-write rc=$RC byte=$BYTE_OK mtimes $CI_MTIME/$CI_AFTER $OUT_MTIME/$OUT_AFTER"
fi

# =============================================================================
# 17. rollup — no-jq degrade exit 0
# =============================================================================
NOJQ_BIN="$TMP/nojq-bin-rollup"
mkdir -p "$NOJQ_BIN"
for c in bash sh git date mkdir cat dirname pwd tr wc head tail uname find cmp sleep stat; do
  p=$(command -v "$c" 2>/dev/null) || continue
  ln -sf "$p" "$NOJQ_BIN/$(basename "$p")"
done
BASH_ABS=$(command -v bash)
RC=0
JSON_OUT=$(env PATH="$NOJQ_BIN" "$BASH_ABS" "$ROLLUP" --json 2>/dev/null) || RC=$?
# human mode: notice on stderr
RC2=0
ERR2=$(env PATH="$NOJQ_BIN" "$BASH_ABS" "$ROLLUP" 2>&1 >/dev/null) || RC2=$?
if [ "$RC" -eq 0 ] && [ "$RC2" -eq 0 ] \
  && printf '%s' "$JSON_OUT" | grep -qi 'jq' \
  && printf '%s' "$ERR2" | grep -qi 'jq'; then
  pass "17 rollup no-jq degrade exit 0 with notice"
else
  fail "17 no-jq rc=$RC/$RC2 json=$JSON_OUT err2=$ERR2"
fi

# =============================================================================
# 18. rv-w3-24 — emit-outcome rejects non-numeric count fields with exit 64
#     (old code passed them to --argjson and mis-reported "cannot write")
# =============================================================================
reset_ledger
emit "T" "T1" "ic4" "refactor" "M" "accepted" abc 1 0
RC=$?
LINES=$(wc -l < "$LEDGER" 2>/dev/null || echo 0)
if [ "$RC" -eq 64 ] && [ "$LINES" -eq 0 ]; then
  pass "18a emit non-numeric review_cycles exit 64, ledger untouched"
else
  fail "18a emit non-numeric review_cycles rc=$RC lines=$LINES (want 64 / 0)"
fi
ERR18=$(emit "T" "T1" "ic4" "refactor" "M" "accepted" abc 1 0 2>&1 >/dev/null || true)
printf '%s' "$ERR18" | grep -q "review_cycles" \
  && pass "18b emit names the offending field" \
  || fail "18b emit names the offending field: $ERR18"
emit "T" "T1" "ic4" "refactor" "M" "accepted" 1 0 '{"x":1}'
RC=$?
if [ "$RC" -eq 64 ]; then
  pass "18c emit object council_overturns exit 64"
else
  fail "18c emit object council_overturns rc=$RC (want 64)"
fi
emit "T" "T1" "ic4" "refactor" "M" "accepted" null null null
RC=$?
if [ "$RC" -eq 0 ]; then
  pass "18d emit null counts still accepted"
else
  fail "18d emit null counts rc=$RC (want 0)"
fi

# =============================================================================
# 19. rv-w3-24 — rollup survives one malformed task file (per-file parse)
# =============================================================================
reset_ledger
rm -rf .claude/tasks
mkdir -p .claude/tasks
printf '{"status":"pending"}' > .claude/tasks/a.json
printf 'not json{' > .claude/tasks/bad.json
printf '{"status":"blocked"}' > .claude/tasks/c.json
TJ=$(rollup --json --section worktree | jq -r '.worktree.tasks')
TP=$(printf '%s' "$TJ" | jq -r '.pending')
TB=$(printf '%s' "$TJ" | jq -r '.blocked')
TO=$(printf '%s' "$TJ" | jq -r '.other')
TN=$(printf '%s' "$TJ" | jq -r '.files_n')
if [ "$TP" = "1" ] && [ "$TB" = "1" ] && [ "$TO" = "1" ] && [ "$TN" = "3" ]; then
  pass "19 rollup counts the good files around one malformed file"
else
  fail "19 rollup malformed-file tolerance: pending=$TP blocked=$TB other=$TO files_n=$TN (want 1/1/1/3)"
fi

# =============================================================================
# 20. rv-w3-24 — rollup keeps outcomes when .agent is a non-string
# =============================================================================
reset_ledger
mkdir -p .claude/metrics
printf '%s\n' '{"ts":1,"ticket":"A","task_id":"T1","agent":"ic4","task_class":"refactor","size":"M","outcome":"accepted","review_cycles":1,"qa_bounces":0,"council_overturns":0}' >> "$LEDGER"
printf '%s\n' '{"ts":2,"ticket":null,"task_id":null,"agent":5,"task_class":null,"size":null,"outcome":"rejected","review_cycles":null,"qa_bounces":null,"council_overturns":null}' >> "$LEDGER"
OJ=$(rollup --json --section outcomes | jq -r '.outcomes')
ON=$(printf '%s' "$OJ" | jq -r '.n')
OA_IC4=$(printf '%s' "$OJ" | jq -r '.by_agent.ic4 // 0')
if [ "$ON" = "2" ] && [ "$OA_IC4" = "1" ]; then
  pass "20 rollup outcomes survive a non-string agent (n=2, ic4=1)"
else
  fail "20 rollup non-string agent: n=$ON by_agent.ic4=$OA_IC4 (want 2 / 1)"
fi

# =============================================================================
# 21. rv-w3-24 — outcome-rates pins the number format to the C locale
# =============================================================================
RATES_TEXT=$(cat "$RATES")
if printf '%s' "$RATES_TEXT" | grep -q "LC_ALL=C printf '%.1f'"; then
  pass "21 outcome-rates formats the mean under LC_ALL=C"
else
  fail "21 outcome-rates locale pin missing (LC_ALL=C printf '%.1f')"
fi
# Negative control: the banned locale-sensitive form is detectable.
PLANT21='MEAN_FMT="$(printf '"'"'%.1f'"'"' "$MEAN")"'
printf '%s' "$PLANT21" | grep -q '^MEAN_FMT="$(printf' \
  && pass "21n negative control: bare printf '%.1f' form is detectable" \
  || fail "21n negative control: bare printf form not detected"

# =============================================================================
# Summary
# =============================================================================
echo ""
echo "PASS=$PASS FAIL=$FAIL"
if [ "$FAIL" -ne 0 ]; then
  exit 1
fi
exit 0
