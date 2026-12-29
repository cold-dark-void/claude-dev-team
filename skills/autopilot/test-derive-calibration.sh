#!/usr/bin/env bash
# CDT-733: derive() estimate floor, Go control-plane wall factor, and contract needles.
# Executable as a subprocess; sourcing defines only derive_json_matches for test.sh.
derive_json_matches() {
  local out=$1 t=$2 loc=$3 waves=$4 estimate=$5 area=$6 want_tier=$7 want_ic=$8 want_wc=$9
  jq -e \
    --argjson t "$t" --argjson loc "$loc" --argjson waves "$waves" \
    --arg estimate "$estimate" --arg area "$area" \
    --arg tier "$want_tier" --argjson ic "$want_ic" --argjson wc "$want_wc" '
      .tier == $tier and .iteration_cap == $ic and .wall_clock_cap_s == $wc
      and .signals.tasks == $t and .signals.projected_loc == $loc
      and .signals.waves == $waves and .signals.estimate == $estimate
      and .signals.area == $area
      and (keys_unsorted) == ["tier","iteration_cap","wall_clock_cap_s","signals"]
      and (.signals | keys_unsorted) == ["tasks","projected_loc","waves","estimate","area"]
    ' <<<"$out" >/dev/null 2>&1
}

if [ "${BASH_SOURCE[0]}" != "$0" ]; then
  return 0
fi

set -u

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(cd "$SCRIPT_DIR/../.." && pwd)
BUDGET="$SCRIPT_DIR/budget-check.sh"
SPEC="$ROOT/specs/core/SPEC-033-autopilot-policy.md"
SKILL="$SCRIPT_DIR/SKILL.md"
SELF="$SCRIPT_DIR/self-answer.md"
DESIGN="$ROOT/skills/orchestrate/steps/06-design.md"
FIXTURE="$SCRIPT_DIR/fixtures/self-answer-scenarios.json"

PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); echo "PASS: $1"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }

if ! command -v jq >/dev/null 2>&1; then
  echo "FAIL: jq not found" >&2
  echo "PASS=$PASS FAIL=$FAIL"
  exit 1
fi

ERR_FILE=$(mktemp "${TMPDIR:-/tmp}/derive-calibration.XXXXXX")
trap 'rm -f "$ERR_FILE"' EXIT
run_capture() {
  OUT=$("$@" 2>"$ERR_FILE")
  RC=$?
  ERR=$(cat "$ERR_FILE")
}

check_derived() {
  local label=$1 t=$2 loc=$3 waves=$4 estimate=$5 area=$6 want_tier=$7 want_ic=$8 want_wc=$9
  run_capture bash "$BUDGET" derive "$t" "$loc" "$waves" "$estimate" "$area"
  if [ "$RC" -eq 0 ] && derive_json_matches "$OUT" "$t" "$loc" "$waves" "$estimate" "$area" "$want_tier" "$want_ic" "$want_wc"; then
    pass "$label"
  else
    fail "$label rc=$RC out=$OUT err=$ERR"
  fi
}

check_invalid() {
  local label=$1 needle=$2
  shift 2
  run_capture bash "$BUDGET" derive "$@"
  if [ "$RC" -eq 64 ] && [ -z "$OUT" ] && grep -F -q -- "$needle" <<<"$ERR"; then
    pass "$label"
  else
    fail "$label rc=$RC stdout=$OUT stderr=$ERR"
  fi
}

needle() {
  local label=$1 file=$2 text=$3
  if grep -F -q -- "$text" "$file"; then
    pass "$label"
  else
    fail "$label missing [$text] in $file"
  fi
}

# Estimate floor and the measured area factor, including both no-estimate cases.
check_derived 'estimate floor M/none -> M 25/2700' 3 300 1 M none M 25 2700
check_derived 'estimate floor M/go-control-plane -> M 25/24300' 3 300 1 M go-control-plane M 25 24300
check_derived 'no estimate/none -> S 10/1200' 3 300 1 none none S 10 1200
check_derived 'no estimate/go-control-plane -> S 10/10800' 3 300 1 none go-control-plane S 10 10800
check_derived 'derived M/go-control-plane -> M 25/24300' 4 300 1 none go-control-plane M 25 24300
check_derived 'derived L/go-control-plane -> L 40/40500' 6 100 1 none go-control-plane L 40 40500
check_derived 'estimate L floor then Go factor -> L 40/40500' 3 300 1 L go-control-plane L 40 40500
check_derived 'smaller estimate never lowers derived L' 6 100 1 S none L 40 4500

# The derive path is raw and deterministic even with junk cap environment.
run_capture env AUTOPILOT_ITERATION_CAP=junk AUTOPILOT_WALLCLOCK_CAP=junk \
  bash "$BUDGET" derive 3 300 1 none go-control-plane
if [ "$RC" -eq 0 ] && jq -e '.tier == "S" and .iteration_cap == 10 and .wall_clock_cap_s == 10800' <<<"$OUT" >/dev/null 2>&1; then
  pass 'derive ignores AUTOPILOT_*_CAP environment'
else
  fail "derive env ignore rc=$RC out=$OUT err=$ERR"
fi

check_invalid 'invalid estimate names estimate' estimate 3 300 1 X none
check_invalid 'invalid area names area' area 3 300 1 none python
check_invalid 'non-numeric tasks names tasks' tasks abc 300 1 none none
check_invalid 'non-numeric projected_loc names projected_loc' projected_loc 3 abc 1 none none
check_invalid 'non-numeric waves names waves' waves 3 300 abc none none
check_invalid 'too few operands exits 64' derive 3 300 1 none
check_invalid 'too many operands exits 64' derive 3 300 1 none none extra

# AC E: a derive result frozen through the writer retains both new signals.
CARD_FX=$(mktemp -d "${TMPDIR:-/tmp}/derive-card.XXXXXX") || exit 1
git init -b master -q "$CARD_FX" || { rm -rf "$CARD_FX"; exit 1; }
DERIVE=$(bash "$BUDGET" derive 3 300 1 M go-control-plane) || { rm -rf "$CARD_FX"; exit 1; }
CARD_META=$(jq -cn --argjson d "$DERIVE" \
  '{iteration_cap:$d.iteration_cap, wall_clock_cap_s:$d.wall_clock_cap_s, tier:$d.tier, source:"auto", signals:$d.signals}') \
  || { rm -rf "$CARD_FX"; exit 1; }
(
  cd "$CARD_FX" || exit 1
  env -u AUTOPILOT_WAITED_S AUTOPILOT_BUDGET_META="$CARD_META" \
    bash "$ROOT/skills/autopilot/append-card.sh" \
    orchestrate CDT-CAL plan-approve approve auto null 85 null run-CAL 1 0 orch "budget_tier=M"
) >/dev/null 2>&1
CARD_RC=$?
CARD=$(cat "$CARD_FX/.claude/autopilot/CDT-CAL.jsonl" 2>/dev/null)
rm -rf "$CARD_FX"
if [ "$CARD_RC" -eq 0 ] && jq -e '
  .budget.tier == "M" and .budget.wall_clock_cap_s == 24300
  and .budget.signals.tasks == 3 and .budget.signals.projected_loc == 300
  and .budget.signals.waves == 1 and .budget.signals.estimate == "M"
  and .budget.signals.area == "go-control-plane"
' <<<"$CARD" >/dev/null 2>&1; then
  pass 'AC E M/go card freeze retains estimate and area signals'
else
  fail "AC E card freeze rc=$CARD_RC card=$CARD"
fi

# One tier-to-caps mapping and one shared derive JSON predicate.
for cap in 10 25 40 1200 2700 4500; do
  count=$(grep -cE "ITERATION_CAP=$cap|WALL_CLOCK_CAP_S=$cap" "$BUDGET")
  if [ "$count" -eq 1 ]; then
    pass "single cap assignment $cap"
  else
    fail "single cap assignment $cap count=$count"
  fi
done
dquote='"'
shared_predicate_needle="keys_unsorted) == [${dquote}tasks${dquote}"
shared_predicate_count=$(grep -hF "$shared_predicate_needle" "$SCRIPT_DIR/test.sh" "$SCRIPT_DIR/test-derive-calibration.sh" | wc -l)
if [ "$shared_predicate_count" -eq 1 ]; then
  pass 'shared derive JSON predicate has one copy'
else
  fail "shared derive JSON predicate copies=$shared_predicate_count"
fi

# Static contract needles: implementation, callers, operational mirror, and spec.
needle 'budget header five-operand usage' "$BUDGET" 'budget-check.sh derive <tasks> <projected_loc> <waves> <estimate> <area>'
needle 'budget calibration sample counts' "$BUDGET" 'N=37/41/78'
needle 'budget calibration medians' "$BUDGET" '5.9381/10.2252/8.5047'
needle 'budget calibration factor' "$BUDGET" 'ceil(8.5047)=9'
needle 'self-answer envelope estimate' "$SELF" 'estimate:'
needle 'self-answer envelope area' "$SELF" 'area:'
needle 'self-answer five-operand derive' "$SELF" 'budget-check.sh derive <tasks> <projected_loc> <waves> <estimate> <area>'
needle 'design local estimate frontmatter' "$DESIGN" 'estimate:'
needle 'design Linear estimate fallback' "$DESIGN" 'Linear estimate'
needle 'design counted Go path area' "$DESIGN" 'control-plane/**/*.go'
needle 'design envelope estimate operand' "$DESIGN" 'estimate:<'
needle 'design envelope area operand' "$DESIGN" 'area:<'
needle 'operational mirror Go ceiling' "$SKILL" '40500'
needle 'operational mirror five-operand usage' "$SKILL" 'budget-check.sh derive <tasks> <projected_loc> <waves> <estimate> <area>'
needle 'spec Go ceiling' "$SPEC" '40500'
needle 'spec dated CDT-733 history' "$SPEC" '| 2026-12-28 | CDT-733'
needle 'fixture five-operand F6 row' "$FIXTURE" '"args": ["4", "500", "1", "none", "none"]'

printf '%s\n' '----------------------------------------'
echo "PASS=$PASS FAIL=$FAIL"
[ "$FAIL" -eq 0 ]
