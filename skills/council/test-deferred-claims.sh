#!/usr/bin/env bash
#
# skills/council/test-deferred-claims.sh — CDT-818 (SPEC-013 § CDT-818
# AC1–AC7). The DEFERRED contract: a plan-scope council claim that describes the
# target state the plan's own task graph schedules is not audited against
# pre-fix bytes. Finalize records it DEFERRED with the ship-gate check that will
# verify it, and the ship gate audits it against the implemented diff — only
# VERIFIED clears ship (PARTIALLY_VERIFIED included in the block).
#
# Engine-side, hermetic, deterministic, never LLM-live. Every engine case feeds
# a committed plan / evidence / judge triple to `engine.sh finalize` and asserts
# the report text, the finalize-meta sidecar, and stdout. Every ship-gate case
# feeds a fixture audit file to `ship-gate-verdict.sh` and asserts the card #2
# shape. The diff fixtures are real git repos built in TMPDIR, so the
# "the diff makes the claim true" cases prove the diff, not a model, decided.
#
# AC map:
#   AC1  plan-extractor.md states current-state vs target-state, keeps
#        `[forward] ` as the one target-state marker (no second vocabulary, no
#        schema field, no bash classifier), and leaves the addendum seam and
#        its render rules untouched
#   AC2  plan gate: target-state claim -> DEFERRED in the report + Audit Trail
#        (naming the ship-gate check) + sidecar deferred_claims[]; the judge
#        taxonomy (5 terms) stays frozen; stdout names the deferred count
#   AC3  ship gate: VERIFIED clears; PARTIALLY_VERIFIED / CONTRADICTED /
#        UNVERIFIED / malformed / missing halt with decision=halt,
#        blocking_condition=7, confidence=0
#   AC4  a current-state CONTRADICTED claim still halts at plan-approve; an
#        S22-pre-ruling carded claim joins the ship-gate audit, and not-VERIFIED
#        blocks it under the same rule
#   AC5  the fixture matrix (a) defer-and-pass (b) halt-on-current-state
#        (c) ship-gate pass on a diff that makes the claim true (d) ship-gate
#        halt on a diff that does not
#   AC6  DEFERRED exists only in plan scope + the ship-gate audit: scope=claim,
#        scope=diff, finding[], m14-ac-split.sh, and the M14 aggregation gain
#        neither the value nor the audit
#   AC7  no new phase, spawn, or claim-budget consumer; the suite auto-discovers
#
# AC8 (the patch-fold release pair) is the release step's contract, not this
# diff's: §6 asserts the implementation diff bumps no version.
#
# Hermetic: private TMPDIR/HOME (tests/lib/skip.sh, tests/lib/hermetic.sh);
# engine runs happen with cwd inside a temp git repo and card runs inside
# another, so nothing lands under the live .claude/.
#
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.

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
ok_eq() {  # ok_eq <label> <got> <want>
  if [ "$2" = "$3" ]; then ok "$1"; else bad "$1 (got: $2 | want: $3)"; fi
}
has() {  # has <label> <fixed-string> <file>
  if grep -qF -- "$2" "$3"; then ok "$1"; else bad "$1 (missing: $2)"; fi
}
hasnt() {  # hasnt <label> <fixed-string> <file>
  if grep -qF -- "$2" "$3"; then bad "$1 (present: $2)"; else ok "$1"; fi
}
skip() { echo "SKIP: $1"; }

ENGINE="$ROOT/skills/council/engine.sh"
FINALIZE="$ROOT/skills/council/engine-finalize.sh"
EXTRACTOR="$ROOT/skills/council/prompts/plan-extractor.md"
ADDENDUM="$ROOT/skills/council/forward-claim-addendum.txt"
JUDGE_PROMPT="$ROOT/skills/council/prompts/judge.md"
M14_SPLIT="$ROOT/skills/council/m14-ac-split.sh"
PHASES67="$ROOT/skills/council/phases-6-7.md"
SGC="$ROOT/skills/autopilot/ship-gate-council.md"
MERGE_RANGE="$ROOT/skills/autopilot/merge-base-range.sh"
MAPPER="$ROOT/skills/autopilot/ship-gate-verdict.sh"
APPEND="$ROOT/skills/autopilot/append-card.sh"
READ_CARDS="$ROOT/skills/autopilot/read-cards.sh"
DESIGN6C="$ROOT/skills/orchestrate/steps/06-design.md"
SKILL_LINT="$ROOT/skills/skill-lint/check-skill-bash.sh"
RUN_ALL="$ROOT/tools/run-all-tests.sh"
FIX="$ROOT/skills/council/fixtures/deferred-claims"
AFIX="$ROOT/skills/autopilot/fixtures/ship-gate-verdict"
AMETA="$AFIX/meta-7ac-verified.json"
ACARD="$AFIX/card1-merge-patch.json"

TMP="$(mktemp -d "${TMPDIR:-/tmp}/deferred-claims.XXXXXX")"
trap 'rm -rf "$TMP"; hermetic_cleanup' EXIT

REPO="$TMP/repo"
mkdir -p "$REPO"
git init -b master -q "$REPO"

# DEFERRED_SHIP_GATE_CHECK is engine-finalize.sh's constant; §4c is its target.
SHIP_GATE_REF='skills/autopilot/ship-gate-council.md §4c'
DEF_CLAIM='[forward] Task T2 adds the deferred-claim audit to skills/autopilot/ship-gate-verdict.sh'
CUR_CLAIM='skills/council/engine.sh has no --deferred-demo flag'
GUARD_PREFIX='forward-claim-guard:'

# run_finalize <name> <plan> <evidence> <judge> — sets REPORT / META / OUT / RC.
run_finalize() {
  local name="$1" plan="$2" evidence="$3" judge="$4"
  REPORT="$TMP/$name.md"
  META="$REPORT.finalize-meta.json"
  OUT="$TMP/$name.stdout"
  rm -f "$REPORT" "$META"
  printf 'CMD: bash skills/council/engine.sh finalize --plan-file %s --evidence-file %s --judge-output %s\n' \
    "${plan#"$ROOT"/}" "${evidence#"$ROOT"/}" "${judge#"$ROOT"/}"
  ( cd "$REPO" && bash "$ENGINE" finalize \
      --plan-file "$plan" \
      --evidence-file "$evidence" \
      --judge-output "$judge" \
      --report-out "$REPORT" ) >"$OUT" 2>&1
  RC=$?
  printf 'CMD exit=%s\n' "$RC"
  if [ "$RC" -eq 0 ]; then ok "$name: finalize exit 0"; else
    bad "$name: finalize exit $RC"
    sed 's/^/    /' "$OUT"
  fi
}

# audit_section <report> — the rendered Audit Trail body.
audit_section() { sed -n '/^## Audit Trail — Struck Lines/,/^## /p' "$1"; }

# halt_count <meta> — the Step 6c halt predicate over the sidecar
# (skills/orchestrate/steps/06-design.md): unstruck CONTRADICTED/FABRICATED at
# confidence >= 80, or unstruck UNVERIFIED at confidence >= 80.
halt_count() {
  jq -r '[ (.unstruck_verdicts // [])[]
           | select(((.verdict == "CONTRADICTED" or .verdict == "FABRICATED")
                     and .confidence >= 80)
                    or (.verdict == "UNVERIFIED" and .confidence >= 80))
         ] | length' "$1"
}

# run_mapper <args...> — sets M_OUT / M_RC / M_ERR.
run_mapper() {
  M_OUT=$(bash "$MAPPER" "$@" 2>"$TMP/mapper-stderr")
  M_RC=$?
  M_ERR=$(cat "$TMP/mapper-stderr")
}

# assert_mapper <label> <decision> <bc-json> <confidence> <bump-json>
assert_mapper() {
  local label="$1" d="$2" bc="$3" conf="$4" bump="$5" got
  got=$(printf '%s' "$M_OUT" | jq -rc \
    --arg d "$d" --argjson bc "$bc" --argjson conf "$conf" --argjson bump "$bump" \
    '[.decision, .blocking_condition, .confidence, .bump] == [$d, $bc, $conf, $bump]' 2>/dev/null)
  if [ "$got" = "true" ]; then
    ok "$label -> $d bc=$bc conf=$conf bump=$bump"
  else
    bad "$label shape (got: ${got:-unparseable} $M_OUT | want: $d bc=$bc conf=$conf bump=$bump)"
  fi
}

# write_audit <path> <verdict> <confidence> <claim_id> — one §4c audit entry.
write_audit() {
  jq -cn --arg cid "$4" --arg v "$2" --argjson conf "$3" \
    --arg c "$DEF_CLAIM" --arg chk "audit this claim against the branch diff vs the merge-base ($SHIP_GATE_REF)" \
    '{deferred_claims: [{claim_id: $cid, claim: $c, ship_gate_check: $chk,
                         audit_verdict: $v, audit_confidence: $conf}]}' > "$1"
}

# =============================================================================
# 1. AC1 — the extractor states the classification; [forward] stays the marker
# =============================================================================
if [ -r "$EXTRACTOR" ]; then
  ok "AC1 plan-extractor.md is readable"
else
  bad "AC1 plan-extractor.md is missing"
fi
has "AC1 frontmatter names the template" "name: plan-extractor" "$EXTRACTOR"
has "AC1 frontmatter carries a description" "description:" "$EXTRACTOR"
has "AC1 the two classes are stated" "CURRENT-STATE" "$EXTRACTOR"
has "AC1 the target class is stated" "TARGET-STATE" "$EXTRACTOR"
has "AC1 [forward] is the ONLY target-state marker" \
  "is the ONLY target-state marker" "$EXTRACTOR"
has "AC1 no second tag, no schema field, no classifier" \
  "There is no second" "$EXTRACTOR"
has "AC1 the target state is the plan's own scheduled work" \
  "asserts code as the plan's own scheduled work" "$EXTRACTOR"
has "AC1 the CDT-818 defect shape: an existing file is not current-state" \
  "The file existing today does NOT make the claim current-state" "$EXTRACTOR"
has "AC1 the task graph is read before the file list" \
  "Read the task graph BEFORE you read the file list" "$EXTRACTOR"
has "AC1 a scheduled-file after-state claim is a Forward claim" \
  "is a Forward claim even when that" "$EXTRACTOR"
# The CDT-589-C4 rule set survives the rewrite (test-plan-locator.sh pins these).
has "AC1 the tagging rule survives" \
  "A claim that asserts work that graph schedules is a Forward claim" "$EXTRACTOR"
has "AC1 the no-graph rule survives" "No parsable task graph -> no tagged claims" "$EXTRACTOR"
has "AC1 the no-schema-field rule survives" "it is not a schema field" "$EXTRACTOR"
has "AC1 the current-state rule survives" "A claim about existing state stays untagged" "$EXTRACTOR"

PROMPT_BODY="$(awk '/^```/{n++; next} n==1' "$EXTRACTOR")"
ok_eq "AC1 the prompt body carries exactly one tag vocabulary" \
  "$(printf '%s\n' "$PROMPT_BODY" | grep -o '\[[a-z_][a-z_-]*\]' | sort -u | tr '\n' ' ')" \
  "[forward] "
ok_eq "AC1 no class is spelled as a tag (no second vocabulary)" \
  "$(printf '%s\n' "$PROMPT_BODY" | grep -cE '\[(target[-_]state|current[-_]state|future|deferred)\]')" "0"
ok_eq "AC1 the class is not a schema field" \
  "$(printf '%s\n' "$PROMPT_BODY" | grep -cE 'claim_state|target_state|is_target|"deferred"')" "0"
ok_eq "AC1 the claim record keeps its four fields" \
  "$(printf '%s\n' "$PROMPT_BODY" | grep -c '{claim, source_locator, claim_type, load_weight}')" "1"
# No bash classifier infers the class from wording (CDT-589-C4 AC1 carries over).
ok_eq "AC1 the engine scripts carry no [forward] classifier" \
  "$(grep -lF '[forward] ' "$ROOT/skills/council/engine.sh" "$ROOT/skills/council/engine-preflight.sh" 2>/dev/null | wc -l | tr -d ' ')" "0"
ok_eq "AC1 no classifier script was added for the class" \
  "$(ls "$ROOT/skills/council/" | grep -c 'classif' | tr -d ' ')" "0"
# The addendum seam and its render rules are unchanged in shape (AC1).
ok_eq "AC1 the addendum seam keeps its canonical sentence" "$(cat "$ADDENDUM")" \
  "FORWARD CLAIM RULE: this claim is tagged [forward]. Absence of the described code in current bytes is not evidence. Do not treat that absence as contradiction. Ground bundles in plan, spec, task-graph, and AC-coverage citations."
has "AC1 the workflow render seam is untouched (composeRawArtifacts)" \
  "composeRawArtifacts" "$ROOT/skills/council/workflow.js"
MERGE_BASE="$(git -C "$ROOT" merge-base origin/master HEAD 2>/dev/null || true)"
if [ -n "$MERGE_BASE" ]; then
  ok_eq "AC1 the addendum / render seam files are untouched by this branch" \
    "$(git -C "$ROOT" diff --name-only "$MERGE_BASE"..HEAD -- \
        skills/council/forward-claim-addendum.txt skills/council/workflow.js \
        skills/council/prompts/investigator.md)" ""
  printf 'exhibit: git diff --name-only %s..HEAD (AC1 seam files) is empty\n' "$MERGE_BASE"
else
  skip "AC1 seam diff — no resolvable origin/HEAD in this clone"
fi

# =============================================================================
# 2. AC2 / AC4 / AC5(a)(b) — the plan gate on one claim of each class
# =============================================================================
run_finalize mixed "$FIX/plan-mixed.json" "$FIX/evidence-mixed.json" "$FIX/judge-mixed.json"

# AC5(a) / AC2: the target-state claim is deferred, not judged on pre-fix bytes.
has "AC2 the target-state claim renders DEFERRED at its confidence" \
  "**DEFERRED** — confidence: 88/100" "$REPORT"
has "AC2 the report names the ship-gate check" \
  "DEFERRED to the ship-gate deferred-claim audit" "$REPORT"
has "AC2 the ship-gate check names §4c as the verifier" "$SHIP_GATE_REF" "$REPORT"
if grep -qF -- "$GUARD_PREFIX struck CONTRADICTED on [forward] claim c1" <<<"$(audit_section "$REPORT")"; then
  ok "AC2 the Audit Trail names the deferred claim c1"
else
  bad "AC2 the Audit Trail names the deferred claim c1"
fi
if grep -qF -- "DEFERRED: audit this claim against the branch diff" <<<"$(audit_section "$REPORT")"; then
  ok "AC2 the Audit Trail names the ship-gate check"
else
  bad "AC2 the Audit Trail names the ship-gate check"
fi
printf 'exhibit: audit trail: %s\n' \
  "$(audit_section "$REPORT" | grep -F -- "$GUARD_PREFIX" | head -1 | sed 's/^[[:space:]]*//')"
ok_eq "AC2 sidecar verdict for the target-state claim is DEFERRED" \
  "$(jq -r '.unstruck_verdicts[] | select(.claim | startswith("[forward] ")) | .verdict' "$META")" \
  "DEFERRED"
ok_eq "AC2 the DEFERRED row keeps the judge confidence (no cap-79 rewrite)" \
  "$(jq -r '.unstruck_verdicts[] | select(.claim | startswith("[forward] ")) | .confidence' "$META")" \
  "88"
ok_eq "AC2 sidecar struck_count == 1 (the guard line is auditable)" \
  "$(jq -r .struck_count "$META")" "1"
ok_eq "AC2 stdout names the deferred count" \
  "$(grep -F 'Deferred claims (ship-gate audit):' "$OUT")" \
  "Deferred claims (ship-gate audit): 1"
# AC2: the sidecar carries the deferred set with exactly the three keys.
ok_eq "AC2 deferred_claims has one entry" \
  "$(jq -r '(.deferred_claims // []) | length' "$META")" "1"
ok_eq "AC2 deferred_claims[0].claim_id" "$(jq -r '.deferred_claims[0].claim_id' "$META")" "c1"
ok_eq "AC2 deferred_claims[0].claim keeps the tag" \
  "$(jq -r '.deferred_claims[0].claim' "$META")" "$DEF_CLAIM"
ok_eq "AC2 deferred_claims[0].ship_gate_check names §4c" \
  "$(jq -r '.deferred_claims[0].ship_gate_check' "$META" | grep -cF -- "$SHIP_GATE_REF")" "1"
ok_eq "AC2 the deferred entry carries exactly claim_id, claim, ship_gate_check" \
  "$(jq -rc '.deferred_claims[0] | keys | join(",")' "$META")" "claim,claim_id,ship_gate_check"
# AC2: the judge taxonomy stays frozen at five terms.
ok_eq "AC2 the summary table keeps five taxonomy rows" \
  "$(sed -n '/^| Taxonomy | Count |/,/^$/p' "$REPORT" | grep -c '^| [A-Z_]* | [0-9]* |')" "5"
ok_eq "AC2 the summary table gains no DEFERRED row" \
  "$(grep -c '^| DEFERRED |' "$REPORT")" "0"
ok_eq "AC2 verdict_counts keeps the five frozen keys" \
  "$(jq -rc '.verdict_counts | keys | join(",")' "$META")" \
  "CONTRADICTED,FABRICATED,PARTIALLY_VERIFIED,UNVERIFIED,VERIFIED"
ok_eq "AC2 worst_verdict is not DEFERRED" \
  "$(jq -r '.worst_verdict' "$META")" "CONTRADICTED"
# AC7: no claim-budget loss — both rows stay in the run.
ok_eq "AC7 both rows survive (no claim dropped)" \
  "$(jq -r .unstruck_verdict_count "$META")" "2"
has "AC7 the report audits both claims" "| Claims audited | 2 |" "$REPORT"
# AC5(b) / AC4: the current-state claim is untouched and still halts.
has "AC4 the current-state claim still renders CONTRADICTED" \
  "**CONTRADICTED** — confidence: 90/100" "$REPORT"
ok_eq "AC4 sidecar verdict for the current-state claim" \
  "$(jq -r --arg c "$CUR_CLAIM" '.unstruck_verdicts[] | select(.claim == $c) | .verdict' "$META")" \
  "CONTRADICTED"
ok_eq "AC4 the Step 6c halt list holds exactly the current-state claim" \
  "$(jq -r '[ (.unstruck_verdicts // [])[]
              | select(((.verdict == "CONTRADICTED" or .verdict == "FABRICATED")
                        and .confidence >= 80)
                       or (.verdict == "UNVERIFIED" and .confidence >= 80))
              | .claim ] | join("|")' "$META")" "$CUR_CLAIM"
ok_eq "AC4 the halt list is non-empty (plan-approve still blocks)" \
  "$(halt_count "$META")" "1"
ok_eq "AC2 the DEFERRED row is counted in no taxonomy term (sum of verdict_counts)" \
  "$(jq -r '[.verdict_counts[]] | add' "$META")" "1"
ok_eq "AC2 …while two claims stay audited (DEFERRED sits outside the taxonomy)" \
  "$(jq -r .unstruck_verdict_count "$META")" "2"
printf 'exhibit: the plan gate defers c1 (target state) and halts on c0 (current state): halt list = %s\n' \
  "$CUR_CLAIM"
# DEFERRED is not in the Step 6c halt list as written by the driver.
HAS_LIST_BLOCK="$(sed -n '/^MUST NOT spawn Step 8 ICs when any of:/,/^$/p' "$DESIGN6C")"
if [ -n "$HAS_LIST_BLOCK" ]; then
  ok "AC4 the Step 6c halt list is locatable in 06-design.md"
  ok_eq "AC4 the Step 6c halt list never names DEFERRED" \
    "$(printf '%s\n' "$HAS_LIST_BLOCK" | grep -c 'DEFERRED')" "0"
else
  bad "AC4 the Step 6c halt list is locatable in 06-design.md"
fi

# =============================================================================
# 3. AC6 — scope exclusions
# =============================================================================
sed 's/"scope": "plan"/"scope": "claim"/; s/"slug": "deferred-mixed"/"slug": "deferred-scope-claim"/' \
  "$FIX/plan-mixed.json" > "$TMP/plan-scope-claim.json"
run_finalize scope-claim "$TMP/plan-scope-claim.json" "$FIX/evidence-mixed.json" "$FIX/judge-mixed.json"
hasnt "AC6 scope=claim gains no DEFERRED badge" "**DEFERRED**" "$REPORT"
hasnt "AC6 scope=claim gains no guard line" "$GUARD_PREFIX" "$REPORT"
ok_eq "AC6 scope=claim has no deferred_claims key" \
  "$(jq -r 'has("deferred_claims")' "$META")" "false"
ok_eq "AC6 scope=claim keeps both CONTRADICTED verdicts" \
  "$(jq -r '[.unstruck_verdicts[] | select(.verdict == "CONTRADICTED")] | length' "$META")" "2"
ok_eq "AC6 scope=claim stdout carries no deferred line" \
  "$(grep -cF 'Deferred claims (ship-gate audit):' "$OUT")" "0"

sed 's/"scope": "plan"/"scope": "diff"/; s/"slug": "deferred-mixed"/"slug": "deferred-scope-diff"/' \
  "$FIX/plan-mixed.json" > "$TMP/plan-scope-diff.json"
run_finalize scope-diff "$TMP/plan-scope-diff.json" "$FIX/evidence-mixed.json" "$FIX/judge-mixed.json"
hasnt "AC6 scope=diff gains no DEFERRED badge" "**DEFERRED**" "$REPORT"
ok_eq "AC6 scope=diff has no deferred_claims key" \
  "$(jq -r 'has("deferred_claims")' "$META")" "false"

jq '.output_shape = "finding[]" | .preset = "security" | .flavors = ["security"]
     | .slug = "deferred-findings"
     | .grading_reason = "fixture: CDT-818 AC6 finding[] shape at scope=plan"' \
  "$FIX/plan-mixed.json" > "$TMP/plan-findings.json"
jq -n '{findings: [{file: "skills/autopilot/ship-gate-verdict.sh", line: "10",
                    severity: "warning", category: "design",
                    description: "The deferred-claim audit is not implemented",
                    suggestion: "add the --deferred flag",
                    confidence: 90, tool_use_id: "t2"}], struck_lines: []}' \
  > "$TMP/judge-findings.json"
run_finalize findings "$TMP/plan-findings.json" "$FIX/evidence-mixed.json" "$TMP/judge-findings.json"
ok_eq "AC6 finding[] has no deferred_claims key" \
  "$(jq -r 'has("deferred_claims")' "$META")" "false"
ok_eq "AC6 finding[] verdict_counts stays null" \
  "$(jq -r '.verdict_counts | type' "$META")" "null"
ok_eq "AC6 finding[] gains no DEFERRED badge" \
  "$(grep -cF 'DEFERRED' "$REPORT")" "0"

# m14-ac-split.sh and the judge taxonomy know nothing about DEFERRED.
ok_eq "AC6 m14-ac-split.sh never names DEFERRED" \
  "$(grep -c 'DEFERRED' "$M14_SPLIT")" "0"
ok_eq "AC6 the judge prompt never names DEFERRED (taxonomy frozen)" \
  "$(grep -c 'DEFERRED' "$JUDGE_PROMPT")" "0"
ok_eq "AC6 no council prompt names DEFERRED" \
  "$(grep -rl 'DEFERRED' "$ROOT/skills/council/prompts/" 2>/dev/null | wc -l | tr -d ' ')" "0"
# The pre-existing flavor hits are the Phase-7 (lessons.md) sentences, not a
# verdict value; anything else is new scope creep.
ok_eq "AC6 no council flavor names DEFERRED outside the Phase-7 lessons prose" \
  "$(grep -rn 'DEFERRED' "$ROOT/skills/council/flavors/" 2>/dev/null \
     | grep -vc 'Phase 7\|lessons.md' | tr -d ' ')" "0"
ok_eq "AC6 no council flavor emits DEFERRED as a verdict" \
  "$(grep -rn '"DEFERRED"\|verdict.*DEFERRED' "$ROOT/skills/council/flavors/" 2>/dev/null | wc -l | tr -d ' ')" "0"
ok_eq "AC6 the engine taxonomy constant keeps five terms" \
  "$(grep -F 'VERDICT_OK = {' "$FINALIZE" | grep -o '"[A-Z_]*"' | wc -l | tr -d ' ')" "5"

# A DEFERRED row cannot pass the M14 per-AC aggregation: the mapper drops it, the
# AC is unaudited, and the gate halts. DEFERRED launders nothing (AC6).
jq '.unstruck_verdicts[1] = {"claim":"[AC-B] DEFERRED target-state claim","verdict":"DEFERRED","confidence":95}' \
  "$AMETA" > "$TMP/meta-deferred-row.json"
run_mapper --meta "$TMP/meta-deferred-row.json" --card1 "$ACARD" --tier full
assert_mapper "AC6 a DEFERRED verdict row in a ship-gate sidecar" halt 7 0 null
case "$M_OUT" in
  *unaudited*) ok "AC6 the DEFERRED row leaves its AC unaudited (halt names it)" ;;
  *) bad "AC6 the DEFERRED row leaves its AC unaudited (got: $M_OUT)" ;;
esac

# =============================================================================
# 4. AC3 / AC5(c)(d) — the ship-gate audit against the branch diff
# =============================================================================
DREPO="$TMP/diff-repo"
mkdir -p "$DREPO"
git init -b master -q "$DREPO"
git -C "$DREPO" config user.email fixture@example.invalid
git -C "$DREPO" config user.name "fixture"
printf '%s\n' 'package board' '' 'type State struct {' '  Turn int' '}' > "$DREPO/board.go"
git -C "$DREPO" add board.go
git -C "$DREPO" commit -q -m "base: board.go has no shippedNow"
git -C "$DREPO" update-ref refs/remotes/origin/master HEAD
git -C "$DREPO" symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/master
# The range comes from the shipped probe script §3a/§4c both call, so the diff
# fixtures exercise the real seam (CDT-818 rework: one probe implementation).
DBASE=$( cd "$DREPO" && bash "$MERGE_RANGE" | sed -n 's/^MERGE_BASE=//p' )

# The audited claim: "board.go carries shippedNow into the state word".
DIFF_CLAIM='board.go carries shippedNow into the state word'
write_diff_audit() {  # <path> <verdict> <confidence>
  jq -cn --arg v "$2" --argjson conf "$3" --arg c "$DIFF_CLAIM" \
    --arg chk "audit this claim against the branch diff vs the merge-base ($SHIP_GATE_REF)" \
    '{deferred_claims: [{claim_id: "c1", claim: $c, ship_gate_check: $chk,
                         audit_verdict: $v, audit_confidence: $conf}]}' > "$1"
}

# fixture_audit <repo> <base> — the deterministic stand-in for the §4c audit of
# the fixture claim: both tokens in the branch diff is VERIFIED, one token is
# PARTIALLY_VERIFIED (AC3: it blocks), neither is CONTRADICTED.
fixture_audit() {
  local d
  d=$(git -C "$1" diff "$2"..HEAD)
  if grep -q 'shippedNow' <<<"$d" && grep -q 'stateWord' <<<"$d"; then
    printf 'VERIFIED'
  elif grep -q 'shippedNow' <<<"$d"; then
    printf 'PARTIALLY_VERIFIED'
  else
    printf 'CONTRADICTED'
  fi
}

# (c) the diff makes the claim true -> the deferred claim clears, ship proceeds.
git -C "$DREPO" checkout -q -b feat/deferred-true
printf '%s\n' 'package board' '' 'type State struct {' '  Turn int' '  stateWord string' '}' '' \
  'func (s *State) word() string { return s.stateWord + s.shippedNow }' '' \
  'type shipped struct{ shippedNow bool }' > "$DREPO/board.go"
git -C "$DREPO" commit -qam "feat: board.go carries shippedNow into the state word"
AUDIT_TRUE="$TMP/audit-true.json"
write_diff_audit "$AUDIT_TRUE" "$(fixture_audit "$DREPO" "$DBASE")" 93
ok_eq "AC5(c) the fixture audit reads the diff as VERIFIED" \
  "$(jq -r '.deferred_claims[0].audit_verdict' "$AUDIT_TRUE")" "VERIFIED"
ok_eq "AC5(c) the branch diff adds shippedNow" \
  "$([ "$(git -C "$DREPO" diff "$DBASE"..HEAD | grep -c '^+.*shippedNow')" -gt 0 ] && echo yes)" "yes"
ok_eq "AC5(c) the branch diff adds stateWord" \
  "$([ "$(git -C "$DREPO" diff "$DBASE"..HEAD | grep -c '^+.*stateWord')" -gt 0 ] && echo yes)" "yes"
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$AUDIT_TRUE"
assert_mapper "AC5(c) a VERIFIED deferred audit" merge null 82 '"patch"'
ok_eq "AC5(c) the mapper exit is 0 on the clear path" "$M_RC" "0"
printf 'exhibit: %s\n' "$M_OUT"

# (d) the diff does not make the claim true -> halt, BC7, confidence 0.
git -C "$DREPO" checkout -q master
git -C "$DREPO" checkout -q -b feat/deferred-noop
printf '%s\n' '# churn' > "$DREPO/NOTES.md"
git -C "$DREPO" add NOTES.md
git -C "$DREPO" commit -qm "chore: unrelated note only"
AUDIT_FALSE="$TMP/audit-false.json"
write_diff_audit "$AUDIT_FALSE" "$(fixture_audit "$DREPO" "$DBASE")" 90
ok_eq "AC5(d) the fixture audit reads the diff as CONTRADICTED" \
  "$(jq -r '.deferred_claims[0].audit_verdict' "$AUDIT_FALSE")" "CONTRADICTED"
ok_eq "AC5(d) the branch diff adds neither token" \
  "$(git -C "$DREPO" diff "$DBASE"..HEAD | grep -c '^+.*shippedNow\|^+.*stateWord')" "0"
printf 'exhibit: git diff %s..HEAD on feat/deferred-noop adds no shippedNow and no stateWord\n' "$DBASE"
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$AUDIT_FALSE"
assert_mapper "AC5(d) a CONTRADICTED deferred audit" halt 7 0 null
case "$M_OUT" in *'c1=CONTRADICTED'*) ok "AC5(d) the rationale names the failing claim" ;;
  *) bad "AC5(d) the rationale names the failing claim (got: $M_OUT)" ;; esac
printf 'exhibit: %s\n' "$M_OUT"

# AC3 strictness: PARTIALLY_VERIFIED blocks exactly like CONTRADICTED.
git -C "$DREPO" checkout -q master
git -C "$DREPO" checkout -q -b feat/deferred-partial
printf '%s\n' 'package board' '' 'type shipped struct{ shippedNow bool }' > "$DREPO/shipped.go"
git -C "$DREPO" add shipped.go
git -C "$DREPO" commit -qm "feat: shippedNow exists, not in the state word"
AUDIT_PART="$TMP/audit-partial.json"
write_diff_audit "$AUDIT_PART" "$(fixture_audit "$DREPO" "$DBASE")" 88
ok_eq "AC3 the fixture audit reads a half-landed claim as PARTIALLY_VERIFIED" \
  "$(jq -r '.deferred_claims[0].audit_verdict' "$AUDIT_PART")" "PARTIALLY_VERIFIED"
ok_eq "AC3 the partial diff adds shippedNow" \
  "$([ "$(git -C "$DREPO" diff "$DBASE"..HEAD | grep -c '^+.*shippedNow')" -gt 0 ] && echo yes)" "yes"
ok_eq "AC3 the partial diff never reaches the state word" \
  "$(git -C "$DREPO" diff "$DBASE"..HEAD | grep -c '^+.*stateWord')" "0"
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$AUDIT_PART"
assert_mapper "AC3 a PARTIALLY_VERIFIED deferred audit blocks ship" halt 7 0 null
case "$M_OUT" in *'c1=PARTIALLY_VERIFIED@88'*) ok "AC3 the halt names the verdict and confidence" ;;
  *) bad "AC3 the halt names the verdict and confidence (got: $M_OUT)" ;; esac

# AC3: the §4c fail-closed rule for an unresolvable range — UNVERIFIED halts.
write_diff_audit "$TMP/audit-unresolvable.json" UNVERIFIED 0
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$TMP/audit-unresolvable.json"
assert_mapper "AC3 an unauditable range (UNVERIFIED)" halt 7 0 null

# AC3: an empty deferred set is a no-op — byte-identical to the same call
# without the flag.
echo '{"deferred_claims":[]}' > "$TMP/audit-empty.json"
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$TMP/audit-empty.json"
M_OUT_EMPTY="$M_OUT"
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full
if [ "$M_OUT_EMPTY" = "$M_OUT" ]; then
  ok "AC3 an empty deferred set leaves the mapper output unchanged"
else
  bad "AC3 an empty deferred set changed the output (got: $M_OUT vs $M_OUT_EMPTY)"
fi
echo '{}' > "$TMP/audit-nokey.json"
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$TMP/audit-nokey.json"
if [ "$M_OUT_EMPTY" = "$M_OUT" ]; then
  ok "AC3 an audit file with no deferred_claims key is the same no-op"
else
  bad "AC3 an audit file with no key changed the output (got: $M_OUT vs $M_OUT_EMPTY)"
fi
echo '{"deferred_claims":"VERIFIED"}' > "$TMP/audit-badshape.json"
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$TMP/audit-badshape.json"
assert_mapper "AC3 a non-array deferred_claims is a malformed audit" halt 7 0 null

# AC3 fail-closed shapes.
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$TMP/no-such-audit.json"
assert_mapper "AC3 a missing audit file" halt 7 0 null
jq -c '.deferred_claims[0] |= del(.audit_verdict)' "$AUDIT_PART" > "$TMP/audit-noverdict.json"
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$TMP/audit-noverdict.json"
assert_mapper "AC3 an entry with no audit_verdict" halt 7 0 null
jq -c '.deferred_claims[0].audit_verdict = "DEFERRED"' "$AUDIT_PART" > "$TMP/audit-deferred.json"
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$TMP/audit-deferred.json"
assert_mapper "AC3 DEFERRED is not an admissible audit verdict" halt 7 0 null
jq -c '.deferred_claims = 3' "$AUDIT_PART" > "$TMP/audit-notarray.json"
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$TMP/audit-notarray.json"
assert_mapper "AC3 deferred_claims is not an array" halt 7 0 null
jq -c '.deferred_claims[0].audit_confidence = 150' "$AUDIT_PART" > "$TMP/audit-conf150.json"
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$TMP/audit-conf150.json"
assert_mapper "AC3 audit_confidence outside 0..100" halt 7 0 null
ok_eq "AC3 argv: --deferred twice is exit 64" \
  "$(bash "$MAPPER" --meta "$AMETA" --card1 "$ACARD" --tier full \
        --deferred "$AUDIT_TRUE" --deferred "$AUDIT_TRUE" >/dev/null 2>&1; echo $?)" "64"
ok_eq "AC3 argv: --deferred with no value is exit 64" \
  "$(bash "$MAPPER" --meta "$AMETA" --card1 "$ACARD" --tier full --deferred >/dev/null 2>&1; echo $?)" "64"
# BC7-confidence invariant + writer acceptance (append-card.sh cross-field (b)).
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$AUDIT_FALSE"
ok_eq "AC3 every deferred halt carries confidence 0" \
  "$(printf '%s' "$M_OUT" | jq -r 'if .blocking_condition == 7 then (.confidence == 0) else "no-bc7" end')" \
  "true"
( cd "$DREPO" && bash "$APPEND" orchestrate deferred-halt ship-choice halt auto \
    null 0 7 run-1 0 10 ship-gate-council "$(printf '%s' "$M_OUT" | jq -r '.rationale')" \
    full "fixture grading" null ) >/dev/null 2>"$TMP/append-stderr"
ok_eq "AC3 append-card.sh accepts the deferred halt card (rc 0)" "$?" "0"
printf '%s' "$M_OUT" | jq -r '.rationale' | grep -qF '; council_tier=full' \
  && ok "AC3 the halt rationale ends '; council_tier=full'" \
  || bad "AC3 the halt rationale ends '; council_tier=full' (got: $(printf '%s' "$M_OUT" | jq -r '.rationale'))"

# =============================================================================
# 5. AC4 — the S22-pre-ruling carded claim joins the ship-gate audit
# =============================================================================
S22_TICKET="cdt818-s22-$RANDOM"
# Link law: an operator card must cite its linked correction seq
# (SPEC-044 ### CDT-854 AC1) — the S22 scenario now carries its seq.
( cd "$DREPO" && bash "$APPEND" orchestrate "$S22_TICKET" plan-approve approve operator \
    null 88 null run-1 0 12 claude-opus-driver \
    "S22 pre-ruling in the ticket — target-state claim c1 audited on pre-fix bytes" \
    --correction-seq 22 ) \
  >/dev/null 2>"$TMP/s22-stderr"
ok_eq "AC4 the plan-approve S22 card is written (rc 0)" "$?" "0"
S22_CARDS=$( cd "$DREPO" && bash "$READ_CARDS" "$S22_TICKET" 2>/dev/null )
ok_eq "AC4 read-cards.sh reads the ledger back" \
  "$(printf '%s' "$S22_CARDS" | jq -r 'length')" "1"
ok_eq "AC4 the card shape is approve / claude-opus-driver / operator" \
  "$(printf '%s' "$S22_CARDS" | jq -r '.[0] | "\(.decision)/\(.actor)/\(.decided_by)"')" \
  "approve/claude-opus-driver/operator"
ok_eq "AC4 §4c's selector picks the plan-approve card by the S22 token" \
  "$(printf '%s' "$S22_CARDS" | jq -r '[.[] | select(.gate == "plan-approve")
      | select(.rationale | contains("S22 pre-ruling"))] | length')" "1"
ok_eq "AC4 a ship-choice card is not the S22 set" \
  "$(printf '%s' "$S22_CARDS" | jq -r '[.[] | select(.gate == "ship-choice")
      | select(.rationale | contains("S22 pre-ruling"))] | length')" "0"
# The carded claim is audited under the s22-1 id; not VERIFIED blocks ship.
jq -cn --arg c "$DEF_CLAIM" --arg chk "S22 pre-ruling carded claim (AC4)" \
  '{deferred_claims: [{claim_id: "s22-1", claim: $c, ship_gate_check: $chk,
                       audit_verdict: "CONTRADICTED", audit_confidence: 85}]}' \
  > "$TMP/audit-s22-fail.json"
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$TMP/audit-s22-fail.json"
assert_mapper "AC4 an S22 carded claim that is not VERIFIED" halt 7 0 null
case "$M_OUT" in *'s22-1=CONTRADICTED'*) ok "AC4 the halt names the carded claim id" ;;
  *) bad "AC4 the halt names the carded claim id (got: $M_OUT)" ;; esac
jq -cn --arg c "$DEF_CLAIM" --arg chk "S22 pre-ruling carded claim (AC4)" \
  '{deferred_claims: [{claim_id: "s22-1", claim: $c, ship_gate_check: $chk,
                       audit_verdict: "VERIFIED", audit_confidence: 91}]}' \
  > "$TMP/audit-s22-pass.json"
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$TMP/audit-s22-pass.json"
assert_mapper "AC4 a VERIFIED S22 carded claim clears" merge null 82 '"patch"'
# The card that cleared plan-approve never clears the ship gate by itself: the
# same set with no verdict at all halts (no card-to-verdict laundering).
jq -cn '{deferred_claims: [{claim_id: "s22-1", claim: "x", ship_gate_check: "y"}]}' \
  > "$TMP/audit-s22-nov.json"
run_mapper --meta "$AMETA" --card1 "$ACARD" --tier full --deferred "$TMP/audit-s22-nov.json"
assert_mapper "AC4 a carded claim with no audit verdict" halt 7 0 null

# =============================================================================
# 6. The contract surface: docs, seam paths, lint, discovery, release scope
# =============================================================================
has "AC3 §4c exists in ship-gate-council.md" "### 4c. Deferred-claim audit" "$SGC"
has "AC2 §4c consumes deferred_claims[]" "deferred_claims[]" "$SGC"
has "AC3 §4c audits against the merge-base range (the shared probe)" \
  "skills/autopilot/merge-base-range.sh" "$SGC"
# CDT-818 rework (TL review): §4c calls §3a's probe script — the doc keeps no
# copy of the probe, so there is one default-branch resolution path (M14(e)).
hasnt "AC3 §4c restates no executable copy of the origin/HEAD probe" \
  'DEFAULT_REF=$(git symbolic-ref refs/remotes/origin/HEAD)' "$SGC"
has "AC3 §4c states PARTIALLY_VERIFIED blocks ship" "Under AC3 this **blocks ship**" "$SGC"
has "AC4 §4c names the S22 pre-ruling set" "S22 pre-ruling" "$SGC"
has "AC3 §4c passes the audit with --deferred" '--deferred "<run-dir>/deferred-audit.json"' "$SGC"
has "AC4 §4c never treats the S22 card as a verdict" "It never clears" "$SGC"
has "AC7 §4c adds no spawn and no claim-budget consumer" \
  "no council phase, no spawn, and no claim-budget consumer" "$SGC"
has "AC3 §4c fails closed on an unresolvable range" "MUST NOT treat an unresolvable range" "$SGC"
has "AC6 §7 keeps DEFERRED out of every other scope" \
  '**Carry `DEFERRED` outside plan scope.**' "$SGC"
has "AC2 phases-6-7.md documents deferred_claims[]" "**Deferred claims (CDT-818 AC2):**" "$PHASES67"
has "AC2 the sidecar doc keeps the key absent, never []" 'absent, never `[]`' "$PHASES67"
has "AC3 the mapper documents --deferred" '--deferred <audit.json> (CDT-818 AC3, optional)' "$MAPPER"
has "AC3 the mapper states only VERIFIED clears" 'Only VERIFIED clears' "$MAPPER"
# Referenced-path resolution: every path §4c and the suite name must exist.
MISSING=""
for p in skills/autopilot/ship-gate-council.md skills/autopilot/ship-gate-verdict.sh \
         skills/autopilot/merge-base-range.sh \
         skills/autopilot/read-cards.sh skills/autopilot/append-card.sh \
         skills/council/engine-finalize.sh skills/council/forward-claim-addendum.txt \
         skills/council/prompts/plan-extractor.md skills/orchestrate/steps/06-design.md \
         skills/council/fixtures/deferred-claims/plan-mixed.json \
         skills/council/fixtures/deferred-claims/evidence-mixed.json \
         skills/council/fixtures/deferred-claims/judge-mixed.json \
         skills/autopilot/fixtures/ship-gate-verdict/meta-7ac-verified.json \
         skills/autopilot/fixtures/ship-gate-verdict/card1-merge-patch.json; do
  [ -f "$ROOT/$p" ] || MISSING="$MISSING $p"
done
ok_eq "AC7 every path §4c and this suite reference exists" "$MISSING" ""
if [ -n "$MERGE_BASE" ]; then
  ok_eq "AC8 the implementation diff bumps no version (the release step owns the fold)" \
    "$(git -C "$ROOT" diff --name-only "$MERGE_BASE"..HEAD -- CHANGELOG.md .claude-plugin/plugin.json)" ""
else
  skip "AC8 version-bump check — no resolvable origin/HEAD in this clone"
fi
# AC7: the suite auto-discovers.
if [ -x "$RUN_ALL" ] || [ -r "$RUN_ALL" ]; then
  if bash "$RUN_ALL" --list 2>/dev/null | grep -qF 'skills/council/test-deferred-claims.sh'; then
    ok "AC7 tools/run-all-tests.sh --list discovers this suite"
  else
    bad "AC7 tools/run-all-tests.sh --list does not discover this suite"
  fi
else
  bad "AC7 tools/run-all-tests.sh is missing"
fi
# Skill-lint C1–C5 over every fenced bash block this change touched.
if ( require_cmd python3 ); then
  LINT_OUT="$(bash "$SKILL_LINT" -- skills/autopilot/ship-gate-council.md \
              skills/council/phases-6-7.md skills/council/prompts/plan-extractor.md 2>&1)"
  LINT_RC=$?
  if [ "$LINT_RC" -eq 0 ]; then
    ok "AC1 skill-lint C1–C5 clean on the changed markdown fences"
  else
    bad "AC1 skill-lint reported unwaived findings (rc $LINT_RC)"
    printf '%s\n' "$LINT_OUT" | sed 's/^/    /'
  fi
else
  skip "skill-lint C1–C5 — missing command: python3"
fi

echo
echo "PASS=$PASS FAIL=$FAIL"
[ "$FAIL" -eq 0 ] || exit 1
exit 0
