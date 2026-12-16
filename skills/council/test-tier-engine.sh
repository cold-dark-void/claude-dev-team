#!/usr/bin/env bash
# Static ACs for council-tier plumbing in engine.sh / index-writer.sh
# (CDT-126, SPEC-013 "Council tiering"). Grading itself lives in
# test-tier-grade.sh; this file covers what the engine does with a tier once
# the caller has resolved one.
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
ENGINE="$ROOT/skills/council/engine.sh"
IDX="$ROOT/skills/council/index-writer.sh"
FIX="$ROOT/skills/council/fixtures/finalize-task-id"
fail=0

# shellcheck source=../../tests/lib/hermetic.sh
. "$ROOT/tests/lib/hermetic.sh"
hermetic_init

# ---- Guard: this suite must never rewrite the shared MROOT index (blocker 3,
# CDT-270 repo pollution) — checksum before/after, asserted at the bottom.
_gc=$(git -C "$ROOT" rev-parse --git-common-dir 2>/dev/null) \
  && _MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || _MROOT="$ROOT"
SHARED_IDX="$_MROOT/.claude/council/index.json"
if [ -f "$SHARED_IDX" ]; then
  SHARED_IDX_SUM_BEFORE=$(sha256sum "$SHARED_IDX" | awk '{print $1}')
else
  SHARED_IDX_SUM_BEFORE="absent"
fi

TMP="$(mktemp -d "${TMPDIR:-/tmp}/tier-engine-test.XXXXXX")"

# CDT-594 AC18: a preflight plan carries 2 phase-2 spawn slots per claim
# (paranoid+skeptic; claim_id null for a single-claim scope). Finalizing a
# 1-bundle evidence set is a declared dropped spawn — exit 7, no report.
# Give every render in this suite the full flavor pair.
EVID="$TMP/evidence-pair.json"
jq -c '. + [{tool_use_id: "tu-2",
             raw_blob: "second investigator bundle for the flavor pair",
             file_line: "agents/council-judge.md:2",
             reproducible_command: "head -5 agents/council-judge.md"}]' \
  "$FIX/evidence.json" > "$EVID"
trap 'rm -rf "$TMP"; hermetic_cleanup' EXIT
REPO="$TMP/repo"; mkdir -p "$REPO"; git init -b master -q "$REPO"

OUT=""; RC=0
plan() {  # plan <preflight args...>
  OUT="$(bash "$ENGINE" preflight "$@" 2>/dev/null)"
  RC=$?
}

expect() {  # expect <label> <jq-filter>
  if printf '%s' "$OUT" | jq -e "$2" >/dev/null 2>&1; then
    echo "OK: $1"
  else
    echo "FAIL: $1"; echo "     got: $OUT"; fail=1
  fi
}

expect_rc() {  # expect_rc <label> <want>
  if [ "$RC" -eq "$2" ]; then echo "OK: $1"; else echo "FAIL: $1 exit $RC (want $2)"; fail=1; fi
}

# plan_in_repo <out-file> <preflight args...>
# Preflight resolves the Model map through MROOT, and a developer's local layer
# can carry a top-level `concurrency` (SPEC-037 / CDT-573). Any plan whose
# rendered frontmatter this suite asserts is built inside the disposable repo,
# which carries no map layers, so the cap renders unbounded there.
plan_in_repo() {
  local out="$1"; shift
  ( cd "$REPO" && bash "$ENGINE" preflight "$@" ) > "$out"
}

ok() {  # ok <label> <condition-cmd...>
  if "${@:2}" >/dev/null 2>&1; then echo "OK: $1"; else echo "FAIL: $1"; fail=1; fi
}

grep_file() {  # grep_file <label> <pattern> <file>
  if grep -qF -- "$2" "$3"; then echo "OK: $1"; else echo "FAIL: $1 (missing: $2)"; fail=1; fi
}

ngrep_file() {  # ngrep_file <label> <pattern> <file>
  if grep -qF -- "$2" "$3"; then echo "FAIL: $1 (present: $2)"; fail=1; else echo "OK: $1"; fi
}

# ---- Default: no --tier is a full run ----------------------------------------
plan --scope claim --scope-arg "x"
expect_rc "no --tier exit 0" 0
expect "no --tier -> council_tier=full" '.council_tier=="full"'
expect "no --tier -> grading_reason distinguishes ungraded" '.grading_reason|test("ungraded")'
expect "full generic keeps both flavors" '.flavors==["paranoid-ic","skeptic-ic"]'
expect "full generic runs phase 3" '.phases["3_domain_specialist"].skipped==false'
expect "full generic runs phase 4" '.phases["4_prosecution_defense"].prosecutor.role=="Prosecutor"'
expect "full generic judge gets briefs" \
  '.phases["5_judgment"].inputs==["claims","evidence_bundles","prosecutor_brief","advocate_brief"]
   and (.phases["5_judgment"]|has("briefs_omitted")|not)'

# ---- light + generic ---------------------------------------------------------
plan --scope claim --scope-arg "x" --tier light --grading-reason "clear-low (files=2<=5)"
expect_rc "light exit 0" 0
expect "light -> council_tier=light" '.council_tier=="light" and .grading_reason=="clear-low (files=2<=5)"'
expect "light generic flavors unchanged (already exactly 2)" '.flavors==["paranoid-ic","skeptic-ic"]'
expect "light skips phase 3" \
  '.phases["3_domain_specialist"].skipped==true and .phases["3_domain_specialist"].reason=="council_tier: light"'
expect "light skips phase 4" \
  '.phases["4_prosecution_defense"].skipped==true and .phases["4_prosecution_defense"].reason=="council_tier: light"'
expect "light judge gets claims+bundles only" \
  '.phases["5_judgment"].inputs==["claims","evidence_bundles"]
   and .phases["5_judgment"].briefs_omitted==true
   and .phases["5_judgment"].briefs_omitted_reason=="council_tier: light"'

# ---- full + diff-mode: the pre-existing shape skip is NOT replaced ------------
plan --scope diff
expect "full diff-mode keeps all 5 flavors" \
  '.flavors==["logic","security","compliance","quality","simplification"]'
expect "full diff-mode still skips phase 4 on shape alone" \
  '.phases["4_prosecution_defense"].skipped==true
   and .phases["4_prosecution_defense"].reason=="finding[]-shape preset"'

# ---- light + diff-mode: both conditions hold, both recorded ------------------
plan --scope diff --tier light --grading-reason "clear-low"
expect "light diff-mode drops the 3 polish axes" '.flavors==["logic","security"]'
expect "light diff-mode phase-4 reason names both conditions" \
  '.phases["4_prosecution_defense"].reason=="finding[]-shape preset; council_tier: light"'
expect "light diff-mode phase-3 reason stays the diff-mode one" \
  '.phases["3_domain_specialist"].reason=="diff-mode (finding[] flavors cover specialist axes)"'

# ---- --tier full is byte-identical to today's plan (modulo the new keys) -----
bash "$ENGINE" preflight --scope claim --scope-arg "x" \
  | jq -S 'del(.cache_dir,.run_id,.council_tier,.grading_reason,.concurrency)' > "$TMP/default.json"
bash "$ENGINE" preflight --scope claim --scope-arg "x" --tier full --grading-reason "clear-high (loc=900>600)" \
  | jq -S 'del(.cache_dir,.run_id,.council_tier,.grading_reason,.concurrency)' > "$TMP/full.json"
ok "--tier full plan == default plan" diff -q "$TMP/default.json" "$TMP/full.json"

# ---- CDT-573: the Spawn concurrency cap is orthogonal to tiering -------------
plan_in_repo "$TMP/plan-light-cap.json" --scope claim --scope-arg "x" \
  --tier light --grading-reason "clear-low" --concurrency 2
OUT="$(cat "$TMP/plan-light-cap.json")"
expect "cap + light: concurrency==2 and tier==light" \
  '.concurrency==2 and .council_tier=="light"'
expect "cap + light: the light phase skips are unchanged" \
  '.phases["4_prosecution_defense"].reason=="council_tier: light"'

# ---- Rejected tiers ----------------------------------------------------------
plan --scope claim --scope-arg "x" --tier skip
expect_rc "--tier skip rejected (caller short-circuits, never preflight)" 2
plan --scope claim --scope-arg "x" --tier middle
expect_rc "--tier middle rejected (not a council_tier value)" 2
plan --scope claim --scope-arg "x" --tier LIGHT
expect_rc "--tier is case-sensitive" 2

# ---- finalize: light report ---------------------------------------------------
plan_in_repo "$TMP/plan-light.json" --scope claim --scope-arg "x" --tier light \
  --grading-reason "triage: docs-only change"
bash "$ENGINE" finalize --plan-file "$TMP/plan-light.json" --evidence-file "$EVID" \
  --judge-output "$FIX/judge.json" --report-out "$TMP/light.md" >/dev/null 2>&1
grep_file "light report frontmatter carries council_tier" 'council_tier: "light"' "$TMP/light.md"
grep_file "light report frontmatter carries grading_reason" \
  'grading_reason: "triage: docs-only change"' "$TMP/light.md"
grep_file "light report frontmatter carries the unbounded cap (CDT-573)" \
  'concurrency: "unbounded"' "$TMP/light.md"
grep_file "light report records the Phase-4 skip in the briefs' place" \
  '_Phase 4 skipped, reason: council_tier: light' "$TMP/light.md"
ngrep_file "light report never emits the not-provided brief stub" \
  '_Brief not provided._' "$TMP/light.md"

# ---- finalize: healthy light run is NOT self-verified (orthogonal fields) ----
grep_file "healthy light run stays verification_mode=full" \
  'verification_mode: "full"' "$TMP/light.md"
ngrep_file "healthy light run has no degradation marker" \
  'self-verified — refuters unavailable' "$TMP/light.md"

# ---- finalize: full report keeps real briefs ---------------------------------
bash "$ENGINE" preflight --scope claim --scope-arg "x" > "$TMP/plan-full.json"
bash "$ENGINE" finalize --plan-file "$TMP/plan-full.json" --evidence-file "$EVID" \
  --judge-output "$FIX/judge.json" --report-out "$TMP/full.md" >/dev/null 2>&1
grep_file "full report frontmatter carries council_tier" 'council_tier: "full"' "$TMP/full.md"
ngrep_file "full report has no Phase-4 skip note" '_Phase 4 skipped' "$TMP/full.md"

# ---- finalize: pre-tiering plan files still finalize (default full) ----------
bash "$ENGINE" finalize --plan-file "$FIX/plan-unbound.json" --evidence-file "$EVID" \
  --judge-output "$FIX/judge.json" --report-out "$TMP/legacy.md" >/dev/null 2>&1
grep_file "plan without council_tier defaults to full" 'council_tier: "full"' "$TMP/legacy.md"

# ---- frontmatter stays parseable with a hostile grading_reason ---------------
bash "$ENGINE" preflight --scope claim --scope-arg "x" --tier light \
  --grading-reason 'he said "ship it"
newline + back\slash' > "$TMP/plan-evil.json"
bash "$ENGINE" finalize --plan-file "$TMP/plan-evil.json" --evidence-file "$EVID" \
  --judge-output "$FIX/judge.json" --report-out "$TMP/evil.md" >/dev/null 2>&1
ok "grading_reason stays one YAML line (embedded newline collapsed)" \
  bash -c "[ \"\$(grep -c '^grading_reason:' '$TMP/evil.md')\" = 1 ] \
           && ! grep -q '^newline + back' '$TMP/evil.md'"
ok "embedded quotes/backslashes are escaped, not emitted raw" \
  grep -qF 'grading_reason: "he said \"ship it\" newline + back\\slash"' "$TMP/evil.md"

# ---- index.json row ----------------------------------------------------------
(
  cd "$REPO" || exit 1
  bash "$ENGINE" preflight --scope claim --scope-arg "x" --tier light \
    --grading-reason "clear-low (files=1<=5, loc=4<=100, no critical-area signal)" \
    --task-id CDT-126-9 > plan.json
  bash "$ENGINE" finalize --plan-file plan.json --evidence-file "$EVID" \
    --judge-output "$FIX/judge.json" --task-id CDT-126-9 >/dev/null 2>&1
) || { echo "FAIL: task-bound light finalize"; fail=1; }
if jq -e '.["CDT-126-9"][0]
          | .council_tier=="light"
            and (.grading_reason|test("clear-low"))
            and has("report_path") and has("created_at")
            and has("max_verdict_confidence") and has("max_finding_confidence")' \
     "$REPO/.claude/council/index.json" >/dev/null 2>&1; then
  echo "OK: index row carries council_tier + grading_reason alongside the existing keys"
else
  echo "FAIL: index row shape"; jq -c . "$REPO/.claude/council/index.json" 2>/dev/null; fail=1
fi

(
  cd "$REPO" || exit 1
  bash "$IDX" T1 "$TMP/r.md" null 90 bogus "why" >/dev/null 2>&1
)
ok "index-writer rejects a non-enum council_tier" test $? -eq 1
(
  cd "$REPO" || exit 1
  bash "$IDX" T1 "$TMP/r.md" null 90 >/dev/null 2>&1
)
ok "index-writer rejects the pre-CDT-126 4-arg form" test $? -eq 1

# ---- Template injection via grading_reason (council review, CRITICAL) --------
# grading_reason is free text from the tier-triage model. A `{{LATER_VAR}}`
# inside it must never be re-expanded by a subsequent substitution — that let
# attacker-chosen multi-line content land raw at column 0 inside the YAML fences.
bash "$ENGINE" preflight --scope claim --scope-arg "x" --tier light \
  --grading-reason 'routine {{CROSS_REVIEW_RANKINGS}} tail' > "$TMP/plan-inj.json"
bash "$ENGINE" finalize --plan-file "$TMP/plan-inj.json" --evidence-file "$EVID" \
  --judge-output "$FIX/judge.json" --report-out "$TMP/inj.md" \
  --cross-review-rankings 'attacker line one
injected_key: "attacker-controlled"
more' >/dev/null 2>&1
grep_file "a {{VAR}} inside grading_reason stays literal (no re-expansion)" \
  'grading_reason: "routine {{CROSS_REVIEW_RANKINGS}} tail"' "$TMP/inj.md"
ok "nothing injected between the frontmatter fences" \
  bash -c "[ \"\$(awk '/^---\$/{n++; next} n==1' '$TMP/inj.md' | grep -c injected_key)\" = 0 ]"
ok "the legitimate rankings value still renders in its own section" \
  grep -q 'attacker line one' "$TMP/inj.md"

# ---- Malformed plan tier: report and index row must not disagree -------------
jq '.council_tier = "bogus"' "$TMP/plan-light.json" > "$TMP/plan-bad.json"
(
  cd "$REPO" || exit 1
  bash "$ENGINE" finalize --plan-file "$TMP/plan-bad.json" --evidence-file "$EVID" \
    --judge-output "$FIX/judge.json" --task-id CDT-126-BAD >/dev/null 2>&1
)
ok "malformed council_tier fails closed without aborting the run (no exit 6)" test $? -eq 0
if jq -e '.["CDT-126-BAD"][0].council_tier=="full"' "$REPO/.claude/council/index.json" >/dev/null 2>&1; then
  echo "OK: malformed tier writes an index row agreeing with the report (both full)"
else
  echo "FAIL: malformed tier — report/index disagree or no row written"; fail=1
fi

# ---- Phase 3 skip gets a visible audit trail, like Phase 2.5's bypass note ---
grep_file "light report records the Phase-3 skip and its reason" \
  '| Phase 3 (domain specialist) | SKIPPED (reason: council_tier: light) |' "$TMP/light.md"
grep_file "full generic report records Phase 3 as eligible" \
  '| Phase 3 (domain specialist) | ELIGIBLE (runtime classify) |' "$TMP/full.md"

# ---- Workflow path forwards the resolved tier (output parity) ----------------
if COUNCIL_TEST_REPO="$REPO" node --input-type=module <<'JS' >/dev/null 2>&1
import { runCouncil } from './skills/council/workflow.js'
// Isolate: engine.sh (spawned by runCouncil via spawnSync) resolves MROOT
// from this process's cwd. Move off the real worktree before any
// preflight/finalize call so the mock run's report + index writes land in
// the disposable per-suite $REPO, never the real $MROOT (blocker 3).
process.chdir(process.env.COUNCIL_TEST_REPO)
const agent = async (_p, o) => {
  if (o.phase === 'Investigate') return { bundles: [{ tool_use_id: 't', raw_blob: 'b', file_line: 'f:1', reproducible_command: 'e' }] }
  if (o.phase === 'Phase4') return { briefs: [{ claim_id: 'c0', evidence_against: 'e', requested_verdict: 'UNVERIFIED', supporting_tool_use_ids: ['t'] }], struck_lines: [] }
  if (o.label === 'council-judge') return { verdicts: [{ claim: 'x', verdict: 'UNVERIFIED', confidence: 50, evidence_blob: 'b' }], struck_lines: [] }
  return null
}
const r = await runCouncil({
  args: { scope: 'claim', claim: 'x', council_tier: 'full', grading_reason: 'clear-high (loc=900>600)' },
  agent, phase: () => {}, parallel: async fns => Promise.all(fns.map(f => f())),
})
if (!r.ok) throw new Error(JSON.stringify(r))
if (r.plan.council_tier !== 'full') throw new Error('tier not forwarded: ' + r.plan.council_tier)
if (r.plan.grading_reason !== 'clear-high (loc=900>600)') throw new Error('reason not forwarded: ' + r.plan.grading_reason)
JS
then
  echo "OK: workflow.js forwards --tier/--grading-reason (no re-grade as ungraded)"
else
  echo "FAIL: workflow.js dropped the resolved tier"; fail=1
fi

WF="$ROOT/skills/council/workflow.js"
ok "workflow.js builds the Phase-4 marker from the plan's reason" \
  grep -q "NOT RUN — Phase 4 skipped (reason: " "$WF"
ok "workflow.js no longer hardcodes the finding[]-shape brief sentinel" \
  bash -c "! grep -q '_skipped (finding\[\] shape)_' '$WF'"

# ---- Workflow path is full-only, under its own notice -------------------------
CMD="$ROOT/skills/council/SKILL.md"
grep_file "council.md emits the tier-specific Workflow fallback notice" \
  'council: council_tier=light unsupported on the Workflow path; falling back to engine.sh' "$CMD"
ok "the tier fallback does not reuse CDV-196's availability string" \
  bash -c "! grep -q 'Workflow unavailable' <<<\"\$(grep -n 'council_tier' '$CMD')\""

# ---- CDT-181: floor-normalize confidence (index-writer + engine) -------------
# All successful index writes run inside $REPO so the shared MROOT index is
# never touched. Unique task ids; cleanup is automatic when $REPO is removed.
echo 'report' > "$TMP/r181.md"

# Helper: assert index row conf is JSON number equal to expected floor int
assert_conf() {  # assert_conf <label> <task_id> <field> <want_int|null>
  local label="$1" tid="$2" field="$3" want="$4"
  local idx="$REPO/.claude/council/index.json"
  if [ "$want" = "null" ]; then
    if jq -e --arg t "$tid" --arg f "$field" '.[$t][0][$f] == null' "$idx" >/dev/null 2>&1; then
      echo "OK: $label"
    else
      echo "FAIL: $label (want null)"; jq -c --arg t "$tid" '.[$t][0]' "$idx" 2>/dev/null; fail=1
    fi
  else
    if jq -e --arg t "$tid" --arg f "$field" --argjson w "$want" \
         '.[$t][0][$f] == $w and (.[$t][0][$f]|type)=="number" and (.[$t][0][$f]|floor)==.[$t][0][$f]' \
         "$idx" >/dev/null 2>&1; then
      echo "OK: $label"
    else
      echo "FAIL: $label (want number $want)"; jq -c --arg t "$tid" '.[$t][0]' "$idx" 2>/dev/null; fail=1
    fi
  fi
}

# index-writer direct: float → floor int, type number (AC2/AC3/AC5/AC8)
(
  cd "$REPO" || exit 1
  bash "$IDX" CDT-181-iw-90 "$TMP/r181.md" 90.7 null full "cdt-181" >/dev/null 2>&1
) && assert_conf "index-writer 90.7 → mvc=90 type number" CDT-181-iw-90 max_verdict_confidence 90 \
  || { echo "FAIL: index-writer 90.7 write"; fail=1; }

(
  cd "$REPO" || exit 1
  bash "$IDX" CDT-181-iw-100 "$TMP/r181.md" 100.3 null full "cdt-181" >/dev/null 2>&1
) && assert_conf "index-writer 100.3 → mvc=100 type number" CDT-181-iw-100 max_verdict_confidence 100 \
  || { echo "FAIL: index-writer 100.3 write"; fail=1; }

(
  cd "$REPO" || exit 1
  bash "$IDX" CDT-181-iw-oob "$TMP/r181.md" 101.2 null full "cdt-181" >/dev/null 2>&1
)
ok "index-writer 101.2 → reject (floor 101 OOB)" test $? -eq 1
ok "index-writer 101.2 did not create index key" \
  bash -c "! jq -e 'has(\"CDT-181-iw-oob\")' '$REPO/.claude/council/index.json' >/dev/null 2>&1"

(
  cd "$REPO" || exit 1
  bash "$IDX" CDT-181-iw-mfc "$TMP/r181.md" null 87.5 full "cdt-181" >/dev/null 2>&1
) && assert_conf "index-writer null 87.5 → mfc=87 type number" CDT-181-iw-mfc max_finding_confidence 87 \
  || { echo "FAIL: index-writer finding float write"; fail=1; }
assert_conf "index-writer null 87.5 → mvc stays null" CDT-181-iw-mfc max_verdict_confidence null

(
  cd "$REPO" || exit 1
  bash "$IDX" CDT-181-iw-int "$TMP/r181.md" 50 null full "cdt-181" >/dev/null 2>&1
) && assert_conf "index-writer int 50 unchanged type number" CDT-181-iw-int max_verdict_confidence 50 \
  || { echo "FAIL: index-writer int 50 write"; fail=1; }

(
  cd "$REPO" || exit 1
  bash "$IDX" CDT-181-iw-nn "$TMP/r181.md" null null full "cdt-181" >/dev/null 2>&1
) && assert_conf "index-writer null null → mvc null" CDT-181-iw-nn max_verdict_confidence null \
  || { echo "FAIL: index-writer null null write"; fail=1; }
assert_conf "index-writer null null → mfc null" CDT-181-iw-nn max_finding_confidence null

(
  cd "$REPO" || exit 1
  bash "$IDX" CDT-181-iw-abc "$TMP/r181.md" abc null full "cdt-181" >/dev/null 2>&1
)
ok "index-writer abc → reject" test $? -eq 1

# Floor lives in engine.sh finalize (Python floor_conf), not a jq max|floor
# pipe. The task-bound finalize below asserts 90.7 → index 90. A standalone
# jq floor of a literal is a tautology: it passes even if the engine stops
# flooring.

# finalize task-bound with float judge confidence (AC1/AC8)
printf '%s\n' '{"verdicts":[{"claim_id":"c1","claim":"float conf","verdict":"VERIFIED","confidence":90.7,"evidence_blob":"tools: \"\""}],"struck_lines":[]}' \
  > "$TMP/judge-float.json"
(
  cd "$REPO" || exit 1
  bash "$ENGINE" preflight --scope claim --scope-arg "float conf" --tier light \
    --grading-reason "cdt-181 float conf" --task-id CDT-181-fin-float > plan-float.json
  bash "$ENGINE" finalize --plan-file plan-float.json --evidence-file "$EVID" \
    --judge-output "$TMP/judge-float.json" --task-id CDT-181-fin-float >/dev/null 2>&1
) || { echo "FAIL: task-bound finalize with float judge conf exited non-zero"; fail=1; }
assert_conf "finalize float 90.7 → index mvc=90 type number" CDT-181-fin-float max_verdict_confidence 90
if jq -e '.["CDT-181-fin-float"][0].report_path | type=="string" and length>0' \
     "$REPO/.claude/council/index.json" >/dev/null 2>&1; then
  RPATH=$(jq -r '.["CDT-181-fin-float"][0].report_path' "$REPO/.claude/council/index.json")
  if [ -f "$RPATH" ]; then
    echo "OK: finalize float conf wrote report at index report_path"
  else
    echo "FAIL: report_path missing on disk: $RPATH"; fail=1
  fi
else
  echo "FAIL: finalize float conf missing report_path"; fail=1
fi

# unbound finalize: no index write (AC7)
BEFORE_KEYS=$(jq -c 'keys | sort' "$REPO/.claude/council/index.json" 2>/dev/null || echo '[]')
bash "$ENGINE" preflight --scope claim --scope-arg "unbound" --tier light \
  --grading-reason "cdt-181 unbound" > "$TMP/plan-unbound-181.json"
# strip task_id if any
jq 'del(.task_id) | .task_id = ""' "$TMP/plan-unbound-181.json" > "$TMP/plan-unbound-181b.json"
(
  cd "$REPO" || exit 1
  bash "$ENGINE" finalize --plan-file "$TMP/plan-unbound-181b.json" \
    --evidence-file "$EVID" --judge-output "$FIX/judge.json" \
    --report-out "$TMP/unbound-181.md" >/dev/null 2>&1
)
ok "unbound finalize exit 0" test $? -eq 0
AFTER_KEYS=$(jq -c 'keys | sort' "$REPO/.claude/council/index.json" 2>/dev/null || echo '[]')
ok "unbound finalize adds no index keys" test "$BEFORE_KEYS" = "$AFTER_KEYS"
ok "unbound finalize still wrote report" test -f "$TMP/unbound-181.md"

# Guard: the shared MROOT index must be byte-identical to how this suite
# found it — every task-bound write above ran inside $REPO's own index.
if [ -f "$SHARED_IDX" ]; then
  SHARED_IDX_SUM_AFTER=$(sha256sum "$SHARED_IDX" | awk '{print $1}')
else
  SHARED_IDX_SUM_AFTER="absent"
fi
if [ "$SHARED_IDX_SUM_BEFORE" = "$SHARED_IDX_SUM_AFTER" ]; then
  echo "OK: live index unmodified ($SHARED_IDX_SUM_BEFORE)"
else
  echo "FAIL: live index modified"; fail=1
fi

if [ "$fail" -eq 0 ]; then echo "ALL PASS"; else echo "FAILURES PRESENT"; fi
exit "$fail"
