#!/usr/bin/env bash
# CDT-917: plan-approve forward-by-default extraction and the finalize safety net.
# Engine-side, hermetic replay of sanitized CDT-915/CDT-916 reports; never LLM-live.
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"

# shellcheck source=../../tests/lib/skip.sh
. "$ROOT/tests/lib/skip.sh"
# shellcheck source=../../tests/lib/hermetic.sh
. "$ROOT/tests/lib/hermetic.sh"
hermetic_init

PASS=0
FAIL=0
ok() { echo "OK: $1"; PASS=$((PASS + 1)); }
bad() { echo "FAIL: $1"; FAIL=$((FAIL + 1)); }
ok_eq() {
  if [ "$2" = "$3" ]; then ok "$1"; else bad "$1 (got: $2 | want: $3)"; fi
}
has() {
  if grep -qF -- "$2" "$3"; then ok "$1"; else bad "$1 (missing: $2)"; fi
}
hasnt() {
  if grep -qF -- "$2" "$3"; then bad "$1 (present: $2)"; else ok "$1"; fi
}

ENGINE="$ROOT/skills/council/engine.sh"
EXTRACTOR="$ROOT/skills/council/prompts/plan-extractor.md"
FIX="$ROOT/skills/council/fixtures/plan-forward-default"
MAPPER="$ROOT/skills/autopilot/ship-gate-verdict.sh"
AMETA="$ROOT/skills/autopilot/fixtures/ship-gate-verdict/meta-7ac-verified.json"
ACARD="$ROOT/skills/autopilot/fixtures/ship-gate-verdict/card1-merge-patch.json"

TMP="$(mktemp -d "${TMPDIR:-/tmp}/plan-forward-default.XXXXXX")"
trap 'rm -rf "$TMP"; hermetic_cleanup' EXIT
REPO="$TMP/repo"
mkdir -p "$REPO"
git init -b master -q "$REPO" || exit 1
cp -R "$FIX/current/." "$REPO/" || exit 1
mkdir -p "$REPO/.claude/hooks" || exit 1
cp "$FIX/current/hook/rescue-pointer.sh" "$REPO/.claude/hooks/rescue-pointer.sh" || exit 1

# run_finalize <name> <fixture-prefix> — replay one committed plan/evidence/judge
# triple with an absolute scope_arg, inside the private repo containing old bytes.
run_finalize() {
  local name="$1" prefix="$2"
  local plan_json="$TMP/$name.plan.json"
  REPORT="$TMP/$name.md"
  META="$REPORT.finalize-meta.json"
  OUT="$TMP/$name.stdout"
  jq --arg scope_arg "$FIX/$prefix-plan.md" '.scope_arg = $scope_arg' \
    "$FIX/$prefix-plan.json" > "$plan_json" || { bad "$name: prepare plan"; return 1; }
  ( cd "$REPO" && bash "$ENGINE" finalize \
      --plan-file "$plan_json" \
      --evidence-file "$FIX/$prefix-evidence.json" \
      --judge-output "$FIX/$prefix-judge.json" \
      --report-out "$REPORT" ) >"$OUT" 2>&1
  RC=$?
  printf 'CMD: bash skills/council/engine.sh finalize --plan-file %s --evidence-file %s --judge-output %s\n' \
    "$prefix-plan.json" "$prefix-evidence.json" "$prefix-judge.json"
  printf 'CMD exit=%s\n' "$RC"
  if [ "$RC" -eq 0 ]; then ok "$name: finalize exit 0"; else
    bad "$name: finalize exit $RC"
    sed 's/^/    /' "$OUT"
  fi
  return 0
}

halt_count() {
  jq -r '[ (.unstruck_verdicts // [])[]
           | select(((.verdict == "CONTRADICTED" or .verdict == "FABRICATED")
                     and .confidence >= 80)
                    or (.verdict == "UNVERIFIED" and .confidence >= 80))
         ] | length' "$1"
}

deferred_ids() {
  jq -r '[(.deferred_claims // [])[].claim_id] | join(",")' "$1"
}

forward_deferred_count() {
  jq -r '[ (.unstruck_verdicts // [])[]
           | select(.verdict == "DEFERRED" and (.claim | startswith("[forward] ")))
         ] | length' "$1"
}

# AC1: the extractor's default is based on plan provenance, not a parsed graph.
has "AC1 forward-by-default rule is present" 'forward by default' "$EXTRACTOR"
has "AC1 light Plan bullets are covered" '## Plan' "$EXTRACTOR"
has "AC1 numbered fix steps are covered" 'numbered fix steps' "$EXTRACTOR"
has "AC1 existing-state claims stay untagged" 'existing state stays untagged' "$EXTRACTOR"
hasnt "AC1 the old no-graph/no-tags rule is removed" \
  'No parsable task graph -> no tagged claims' "$EXTRACTOR"
PROMPT_BODY="$(awk '/^```/{n++; next} n==1' "$EXTRACTOR")"
ok_eq "AC1 one tag vocabulary" \
  "$(printf '%s\n' "$PROMPT_BODY" | grep -o '\[[a-z_][a-z_-]*\]' | sort -u | tr '\n' ' ')" \
  "[forward] "
ok_eq "AC1 no claim-state schema field" \
  "$(printf '%s\n' "$PROMPT_BODY" | grep -cE 'claim_state|target_state|is_target|"deferred"')" "0"

# AC2/AC3: both sanitized live reports replay without a BC1 halt.  CDT-915
# c0 is below the halt threshold but must still be carried as forward; c7 is
# the original BC1 trigger.  CDT-916 c3 is the title-line title-case trigger.
ok_eq "AC3 sanitized CDT-915 sidecar retains the original c7 refutation" \
  "$(jq -r '.unstruck_verdicts[7].verdict' "$FIX/cdt915-finalize-meta.json")" "CONTRADICTED"
ok_eq "AC3 sanitized CDT-916 sidecar retains the original c3 refutation" \
  "$(jq -r '.unstruck_verdicts[3].verdict' "$FIX/cdt916-finalize-meta.json")" "CONTRADICTED"
run_finalize replay915 cdt915
ok_eq "AC3 CDT-915 BC1 halt count is zero" "$(halt_count "$META")" "0"
ok_eq "AC3 CDT-915 deferred ids are c0,c7" "$(deferred_ids "$META")" "c0,c7"
ok_eq "AC3 CDT-915 forward DEFERRED rows are tagged" "$(forward_deferred_count "$META")" "2"
ok_eq "AC3 CDT-915 emits one guard line per reclassified claim" \
  "$(grep -cF 'forward-claim-guard:' "$REPORT")" "2"
has "AC3 CDT-915 c0 report heading is forward" '### Claim c0: [forward] ' "$REPORT"
has "AC3 CDT-915 c7 report heading is forward" '### Claim c7: [forward] ' "$REPORT"
has "AC3 CDT-915 extracted claim c0 is forward" 'c0: [forward] ' "$REPORT"
cp "$META" "$TMP/replay915.meta.json" || exit 1

run_finalize replay916 cdt916
ok_eq "AC3 CDT-916 BC1 halt count is zero" "$(halt_count "$META")" "0"
ok_eq "AC3 CDT-916 deferred id is c3" "$(deferred_ids "$META")" "c3"
ok_eq "AC3 CDT-916 forward DEFERRED row is tagged" "$(forward_deferred_count "$META")" "1"
ok_eq "AC3 CDT-916 emits one guard line" \
  "$(grep -cF 'forward-claim-guard:' "$REPORT")" "1"
has "AC3 CDT-916 c3 report heading is forward" '### Claim c3: [forward] ' "$REPORT"
has "AC3 CDT-916 extracted claim c3 is forward" 'c3: [forward] ' "$REPORT"

# AC2/AC4: a false claim about an existing, unchanged file still stands.  c0
# fails (b) (the plan does not change that file); c1 also fails (a) (Scope notes).
run_finalize defect defect
ok_eq "AC4 existing-code defect remains CONTRADICTED" \
  "$(jq -r '[.unstruck_verdicts[] | select(.verdict == "CONTRADICTED")] | length' "$META")" "2"
ok_eq "AC4 existing-code defect still halts at BC1" "$(halt_count "$META")" "2"
ok_eq "AC4 no safety-net deferred entry is emitted" \
  "$(jq -r 'has("deferred_claims")' "$META")" "false"

# AC2(b) alternative: a verbatim line in the plan's supplied Problem/before-state
# text is sufficient even when the scheduled file has no current bytes yet.
run_finalize before-state before-state
ok_eq "AC2 before-state evidence reclassifies the claim" "$(deferred_ids "$META")" "c0"
ok_eq "AC2 before-state claim leaves no BC1 halt" "$(halt_count "$META")" "0"

# AC5: the existing ship-gate mapper remains strict for a reclassified forward
# claim whose diff audit is only PARTIALLY_VERIFIED.
AUDIT="$TMP/forward-audit.json"
jq '.deferred_claims = [.deferred_claims[0] +
  {audit_verdict:"PARTIALLY_VERIFIED",audit_confidence:88}]' \
  "$TMP/replay915.meta.json" > "$AUDIT" || exit 1
M_OUT=$(bash "$MAPPER" --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$AUDIT" 2>"$TMP/mapper.err")
M_RC=$?
M_SHAPE=$(printf '%s' "$M_OUT" | jq -rc '[.decision,.blocking_condition,.confidence,.bump] | @json' 2>/dev/null)
ok_eq "AC5 partially verified forward claim halts at BC7" "$M_SHAPE" '["halt",7,0,null]'
ok_eq "AC5 ship-gate mapper exit remains zero with a verdict" "$M_RC" "0"

# AC6: the new replay suite is discoverable and no host paths leak into fixtures.
if bash "$ROOT/tools/run-all-tests.sh" --list 2>/dev/null | grep -qF 'skills/council/test-plan-forward-default.sh'; then
  ok "AC6 new suite auto-discovers"
else
  bad "AC6 new suite auto-discovers"
fi
if grep -R -q '/home/devteam' "$FIX"; then
  bad "AC6 fixtures contain no host absolute paths"
else
  ok "AC6 fixtures contain no host absolute paths"
fi

echo
echo "PASS=$PASS FAIL=$FAIL"
[ "$FAIL" -eq 0 ] || exit 1
exit 0
