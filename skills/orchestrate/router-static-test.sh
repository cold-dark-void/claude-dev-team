#!/usr/bin/env bash
# router-static-test.sh — CDT-199 PR1: /orchestrate SKILL.md is a ≤80-line router.
# Greps committed protocol only (no network, no LLM).
# Run: bash skills/orchestrate/router-static-test.sh [--ac AC<n>]
set -u

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT=$(CDPATH= cd -- "$HERE/../.." && pwd)
SKILL="$HERE/SKILL.md"
STEPS="$HERE/steps"

# Hermetic suite (SPEC-030 R20): AC E (T17) runs the cycle-gate
# fences as live git commands, so this suite must not touch the caller's
# git state.
. "$ROOT/tests/lib/hermetic.sh"
. "$ROOT/tests/lib/fence.sh"
. "$ROOT/tests/lib/ac-receipt.sh"
# CDT-638: bare `timeout` is GNU-only and absent on stock macOS, so the
# portable-lane scanner rejects this suite. portable_with_timeout falls back
# to gtimeout, then to a perl supervisor (CDT-284).
# shellcheck source=../lib/portable.sh
. "$HERE/../lib/portable.sh"
hermetic_init
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
unset GIT_DIR GIT_INDEX_FILE GIT_WORK_TREE

parse_ac_args "$@"

PASS=0; FAIL=0; CUR_AC=""
T38_SKIPPED=0

# Most checks here are the internal T0–T34 taxonomy and evidence no classifier
# AC, so CUR_AC is cleared and the helper's ok is a silent PASS++. Under
# `--ac` such a check contributes nothing: the run reports the labeled subset
# only (SPEC-009 § CDT-595 AC3). t_bad keeps the legacy one-argument message
# and splits it into the helper's slug/detail pair.
t_ok() {
  [ -n "${AC_FILTER:-}" ] && return 0
  CUR_AC=""
  ok
}
t_bad() {
  local msg="${1:-}" slug detail
  [ -n "${AC_FILTER:-}" ] && return 0
  CUR_AC=""
  slug="${msg%% *}"
  detail="${msg#* }"
  [ "$detail" = "$msg" ] && detail=""
  bad "${slug%:}" "$detail"
}

# ---- T0: SKILL.md exists + YAML name ----
if [ -f "$SKILL" ] && grep -q '^name: orchestrate$' "$SKILL"; then t_ok
else t_bad "T0 SKILL.md missing or name: orchestrate absent"; fi

# ---- T1: router ≤80 lines (always-on inject cap) ----
N=$(wc -l < "$SKILL" | tr -d ' ')
if [ "$N" -le 80 ]; then t_ok
else t_bad "T1 SKILL.md is $N lines (must be ≤80 router)"; fi

# ---- T2: load-only-current-phase contract ----
if grep -qiE 'read steps/|current (step|phase)' "$SKILL" \
  && grep -qiE 'do not Read every|only the current|not.*every steps' "$SKILL"; then
  t_ok
else
  t_bad "T2 SKILL.md missing load-only-current-phase protocol"
fi

# ---- T3: step index files exist ----
EXPECTED='
00-resolve.md
01-fetch.md
02-scope.md
03-worktree.md
04-kickoff.md
05-questions.md
06-design.md
07-tasks.md
08-execute.md
09-review.md
10-qa.md
11-ship.md
12-wrap.md
cross-cutting.md
'
missing=""
for f in $EXPECTED; do
  [ -f "$STEPS/$f" ] || missing="$missing $f"
done
if [ -z "$missing" ]; then t_ok
else t_bad "T3 missing step files:$missing"; fi

# ---- T4: no new file >1000 lines ----
over=""
while IFS= read -r path; do
  ln=$(wc -l < "$path" | tr -d ' ')
  if [ "$ln" -gt 1000 ]; then
    over="$over $(basename "$path"):$ln"
  fi
done <<EOF
$(find "$HERE" -type f -name '*.md' ! -path '*/fixtures/*')
EOF
if [ -z "$over" ]; then t_ok
else t_bad "T4 files over 1000 lines:$over"; fi

# ---- T5: monolith gone from always-on path ----
# Router must not embed the Step 8 spawn body or Step 11 ship template.
if ! grep -q 'Spawn @<agent> for Task' "$SKILL" \
  && ! grep -q 'gh pr create --title' "$SKILL"; then
  t_ok
else
  t_bad "T5 SKILL.md still embeds spawn/ship monolith bodies"
fi

# ---- T6: user-visible MUST protocol still in steps/ ----
NEEDLES='
You do NOT write code
assert-release-allowed
history dirty — rewrite needed
Orchestration complete
requires_council
self-answer.md
ensure-ticket-worktree
PM kickoff is mandatory
check-ship-history.sh
--autopilot=master
--council-tier
--resume-ship
Passive notifications
'
miss=""
# newline-safe: read line by line
while IFS= read -r needle; do
  [ -n "$needle" ] || continue
  if ! grep -rqF -- "$needle" "$STEPS"; then
    miss="$miss | $needle"
  fi
done <<EOF
$NEEDLES
EOF
if [ -z "$miss" ]; then t_ok
else t_bad "T6 protocol needles missing from steps/:$miss"; fi

# ---- T7: the retired command tree stays gone (CDT-708) ----
if [ -e "$ROOT/commands" ]; then
  t_bad "T7 commands/ exists — every Surface is a skills/<name>/SKILL.md"
else
  t_ok
fi

# ---- T8: SKILL.md lists --tier=light|standard|full (SPEC-009 CDT-206) ----
# Accept --tier=light|standard|full or --tier=<light|standard|full> on the Arguments line.
if grep -qE -- '--tier=<?light\|standard\|full>?' "$SKILL"; then t_ok
else t_bad "T8 SKILL.md missing --tier=light|standard|full (or equivalent Arguments line)"; fi

# ---- T9: per-tier table + light step map (SPEC-009 CDT-210) ----
# standard and full near a markdown table; light row names the real light path.
if grep -E '^\|' "$SKILL" | grep -q 'standard' \
  && grep -E '^\|' "$SKILL" | grep -q 'full' \
  && grep -E '^\|' "$SKILL" | grep -qiE 'light' \
  && grep -E '^\|' "$SKILL" | grep -iE 'light' | grep -qiE 'scoper-planner' \
  && grep -E '^\|' "$SKILL" | grep -iE 'light' | grep -qiE 'skip DAG|one IC4|single-pass'; then
  t_ok
else
  t_bad "T9 SKILL.md missing per-tier table (standard/full/light + light step map)"
fi

# ---- T10: ORCH_TIER binding + light-branch form (SPEC-009 CDT-207+) ----
# Binding lives in 00-resolve.md. Later children MAY branch on exactly
# `[ "$ORCH_TIER" = "light" ]` in allowed step files. NEVER `!=`.
# Allow: 02-scope.md, 04–10, 12-wrap.md.
# FORBID: 01-fetch.md, 03-worktree.md, 11-ship.md.
# 02-scope.md may also use `[ "$ORCH_TIER" = "null" ]` (C5 auto-size) or ORCH_TIER=.
t10_fail=""
if ! grep -q 'ORCH_TIER=' "$STEPS/00-resolve.md"; then
  t10_fail="$t10_fail 00-resolve.md missing ORCH_TIER="
fi
t10_allow='02-scope.md 04-kickoff.md 05-questions.md 06-design.md 07-tasks.md 08-execute.md 09-review.md 10-qa.md 12-wrap.md'
t10_forbid='01-fetch.md 03-worktree.md 11-ship.md'
for f in $t10_forbid; do
  if grep -q 'ORCH_TIER' "$STEPS/$f"; then
    t10_fail="$t10_fail FORBID:$f"
  fi
done
for f in "$STEPS"/*.md; do
  base=$(basename "$f")
  [ "$base" = "00-resolve.md" ] && continue
  case " $t10_allow " in
    *" $base "*) continue ;;
  esac
  if grep -q 'ORCH_TIER' "$f"; then
    t10_fail="$t10_fail leaked:$base"
  fi
done
for f in $t10_allow; do
  path="$STEPS/$f"
  grep -q 'ORCH_TIER' "$path" || continue
  if grep 'ORCH_TIER' "$path" | grep -q '!='; then
    t10_fail="$t10_fail $f has !="
  fi
  while IFS= read -r line; do
    echo "$line" | grep -q 'ORCH_TIER' || continue
    case "$line" in
      *'[ "$ORCH_TIER" = "light" ]'*) continue ;;
    esac
    if [ "$f" = "02-scope.md" ]; then
      case "$line" in
        *'[ "$ORCH_TIER" = "null" ]'*) continue ;;
        *ORCH_TIER=*) continue ;;
      esac
    fi
    t10_fail="$t10_fail $f bad-form"
  done < "$path"
done
if [ -z "$t10_fail" ]; then t_ok
else t_bad "T10$t10_fail"; fi

# ---- T11: spawn-site identity (omit/standard/full else-branch) ----
# Else/default sections MUST still contain today's spawn sites.
t11_fail=""
for n in 0 1 2 3 4 5 6 7 8 9 10 11 12; do
  if ! grep -qE "^\\| $n \\|" "$SKILL"; then
    t11_fail="$t11_fail | missing step $n row"
  fi
done
if ! grep -q 'PM agent' "$STEPS/04-kickoff.md" \
  && ! grep -q '@pm' "$STEPS/04-kickoff.md"; then
  t11_fail="$t11_fail | 04-kickoff.md missing PM spawn"
fi
if ! grep -q 'Tech Lead agent' "$STEPS/04-kickoff.md" \
  && ! grep -q '@tech-lead' "$STEPS/04-kickoff.md"; then
  t11_fail="$t11_fail | 04-kickoff.md missing Tech Lead spawn"
fi
if ! grep -q 'Spawn @' "$STEPS/08-execute.md" \
  && ! grep -qi 'spawn the Claude IC' "$STEPS/08-execute.md"; then
  t11_fail="$t11_fail | 08-execute.md missing spawn instruction"
fi
if ! grep -q '@qa' "$STEPS/10-qa.md" \
  && ! grep -qi 'spawn QA' "$STEPS/10-qa.md"; then
  t11_fail="$t11_fail | 10-qa.md missing QA spawn"
fi
if ! grep -qi 'Tech Lead review' "$STEPS/09-review.md"; then
  t11_fail="$t11_fail | 09-review.md missing Tech Lead review"
fi
if ! grep -q 'task-graph.md' "$STEPS/07-tasks.md"; then
  t11_fail="$t11_fail | 07-tasks.md missing task-graph.md citation"
fi
if ! grep -q 'check-cycle' "$HERE/task-graph.md" 2>/dev/null; then
  t11_fail="$t11_fail | task-graph.md missing DAG check-cycle"
fi
if ! grep -q 'reviewed 3+ times' "$STEPS/09-review.md"; then
  t11_fail="$t11_fail | 09-review.md missing 3-round deadloop"
fi
if [ -z "$t11_fail" ]; then t_ok
else t_bad "T11 spawn-site identity:$t11_fail"; fi

# ---- T12: light-branch exact test (C2–C4 = steps 4–10 + 12) ----
t12_fail=""
for f in 04-kickoff.md 05-questions.md 06-design.md 07-tasks.md 08-execute.md 09-review.md 10-qa.md 12-wrap.md; do
  if ! grep -Fq '[ "$ORCH_TIER" = "light" ]' "$STEPS/$f"; then
    t12_fail="$t12_fail $f"
  fi
done
if ! grep -qi 'scoper-planner' "$STEPS/04-kickoff.md"; then
  t12_fail="$t12_fail 04 missing scoper-planner"
fi
if ! grep -qi 'skip DAG' "$STEPS/07-tasks.md" && ! grep -qi 'skip DAG and task-store' "$STEPS/07-tasks.md"; then
  t12_fail="$t12_fail 07 missing skip DAG"
fi
if ! grep -q 'Spawn @ic4' "$STEPS/08-execute.md"; then
  t12_fail="$t12_fail 08 missing Spawn @ic4"
fi
if ! grep -qi 'single-pass' "$STEPS/09-review.md"; then
  t12_fail="$t12_fail 09 missing single-pass"
fi
if ! grep -qi 'do not spawn `@qa`' "$STEPS/10-qa.md" && ! grep -qi 'do not spawn @qa' "$STEPS/10-qa.md"; then
  t12_fail="$t12_fail 10 missing no-qa-spawn"
fi
if ! grep -qi 'skip Step 12b' "$STEPS/12-wrap.md"; then
  t12_fail="$t12_fail 12 missing wrap-lite"
fi
if ! grep -Fq '[ "$ORCH_TIER" = "null" ]' "$STEPS/02-scope.md"; then
  t12_fail="$t12_fail 02 missing null-test"
fi
if ! grep -q 'S → light' "$STEPS/02-scope.md"; then
  t12_fail="$t12_fail 02 missing S→light"
fi
if [ -z "$t12_fail" ]; then t_ok
else t_bad "T12 light-branch:$t12_fail"; fi

# ---- T13: CDT-242 Recommended-agent legal set includes devops and ds (06 + 07) ----
t13_fail=""
for f in 06-design.md 07-tasks.md; do
  if ! grep -qE 'Recommended agent: <ic4\|ic5\|qa\|devops\|ds>' "$STEPS/$f"; then
    t13_fail="$t13_fail $f"
  fi
done
if [ -z "$t13_fail" ]; then t_ok
else t_bad "T13 Recommended-agent devops|ds missing:$t13_fail"; fi

# ---- T14 + T34: the two AC12-labeled receipts (SPEC-009 C1 AC12) ----
# One `--ac AC12` guard covers both checks: T14 is the C1 AC8 classifier-needle
# evidence and T34 is the C1 AC12 carve-out clause.
KICKOFF="$ROOT/skills/kickoff/SKILL.md"
PARSE="$ROOT/skills/autopilot/parse-flags.sh"
set_ac AC12
if want_ac; then
  # T14: CDT-244 Step 6c + classifier (AC8).
  # 06-design.md: Step 6c, /council --plan, flavors/security.md
  # kickoff SKILL: token list + ticket_class emit; MUST NOT invoke /council
  # orchestrate SKILL / 00-resolve / parse-flags: no --security flag
  t14_fail=""
  if ! grep -q 'Step 6c' "$STEPS/06-design.md"; then
    t14_fail="$t14_fail 06 missing Step 6c"
  fi
  if ! grep -q '/council --plan' "$STEPS/06-design.md"; then
    t14_fail="$t14_fail 06 missing /council --plan"
  fi
  if ! grep -q 'flavors/security.md' "$STEPS/06-design.md"; then
    t14_fail="$t14_fail 06 missing flavors/security.md"
  fi
  for tok in auth-secrets oauth oidc jwt csrf pii ssn apikey 'private key' 'api key' ticket_class; do
    if ! grep -qF -- "$tok" "$KICKOFF"; then
      t14_fail="$t14_fail kickoff missing token:$tok"
    fi
  done
  if ! grep -q 'MUST NOT invoke' "$KICKOFF"; then
    t14_fail="$t14_fail kickoff missing MUST NOT invoke"
  fi
  if grep -qE '/council --plan|/council "' "$KICKOFF"; then
    t14_fail="$t14_fail kickoff invokes /council"
  fi
  for f in "$SKILL" "$STEPS/00-resolve.md" "$PARSE"; do
    if grep -q -- '--security' "$f"; then
      t14_fail="$t14_fail --security in $(basename "$f")"
    fi
  done
  if [ -z "$t14_fail" ]; then ok "T14 classifier-needles"
  else bad "T14 classifier-needles" "$t14_fail"; fi

  # T34: CDT-589-C1 glossary carve-out clause in all four homes.
  # Dual-home contract: the clause is pasted in the same words, not extracted.
  # Match the substring only — the kickoff copy carries a 3-space indent.
  t34_fail=""
  for f in "$STEPS/plan-contract.md" "$KICKOFF" "$STEPS/06-design.md" "$ROOT/specs/core/SPEC-009-ticket-workflow.md"; do
    if ! grep -qF -- 'Glossary carve-out: before the PHRASE-then-WORD scan' "$f"; then
      t34_fail="$t34_fail $(basename "$f")"
    fi
  done
  if [ -z "$t34_fail" ]; then ok "T34 carve-clause"
  else bad "T34 carve-clause" "$t34_fail"; fi
fi

# ---- T35: CDT-589-C2 scan-scope clause in all four prose homes (AC15) ----
# One canonical sentence, pasted in the same words (dual-home, no shared
# partial). Wrapped copies are compared flattened (newlines and indent runs
# collapse to one space), matching how the clause is laid out in 06-design.
set_ac AC15
if want_ac; then
  SCOPE='Scan input is the ticket title, body, and ACs; the plan'"'"'s own `ticket_class:` section is excluded when a plan file is re-scanned.'
  scope_count() {
    tr '\n' ' ' < "$1" | tr -s ' ' | grep -oF -- "$SCOPE" | wc -l | tr -d ' '
  }
  t35_fail=""
  for f in "$STEPS/plan-contract.md" "$KICKOFF" "$STEPS/06-design.md" "$ROOT/specs/core/SPEC-009-ticket-workflow.md"; do
    n=$(scope_count "$f")
    # 06-design carries the sentence twice (Step 6 and Step 6c); the other
    # homes carry it once.
    case "$(basename "$f")" in
      06-design.md) want=2 ;;
      *) want=1 ;;
    esac
    if [ "$n" -lt "$want" ]; then
      t35_fail="$t35_fail $(basename "$f"):$n/$want"
    fi
  done
  if [ -z "$t35_fail" ]; then ok "T35 scan-scope-clause"
  else bad "T35 scan-scope-clause" "scope sentence missing: $t35_fail"; fi
  # The old input list is gone: "title, body, ACs, and plan text" (plan
  # contract) and "title|body|ACs|plan" (SPEC-009 MUST) would feed the
  # plan's own ticket_class section back into the scan.
  if grep -qF -- 'ACs, and plan text' "$STEPS/plan-contract.md" \
     || grep -qF -- 'Match title|body|ACs|plan' "$ROOT/specs/core/SPEC-009-ticket-workflow.md"; then
    bad "T35 old-input-list-gone" "a home still lists plan text as classifier scan input"
  else
    ok "T35 old-input-list-gone"
  fi
  # Fail-closed emission stands: the emission contract line is the run
  # exhibit for the `ticket_class: auth-secrets` unsure outcome.
  EMIT=$(grep -F -- 'If the script cannot run, emit `ticket_class: auth-secrets`' "$STEPS/plan-contract.md" | head -1)
  if [ -n "$EMIT" ]; then
    ok "T35 fail-closed-emission"
    printf 'fail-closed emission: %s\n' "$(printf '%s' "$EMIT" | tr -s ' ')"
  else
    bad "T35 fail-closed-emission" "plan-contract.md lost the unsure-fails-closed emission line"
  fi
  printf 'scan-scope prose: 4 homes hold the sentence; occurrences plan-contract.md=%s SKILL.md=%s 06-design.md=%s SPEC-009-ticket-workflow.md=%s\n' \
    "$(scope_count "$STEPS/plan-contract.md")" "$(scope_count "$KICKOFF")" \
    "$(scope_count "$STEPS/06-design.md")" "$(scope_count "$ROOT/specs/core/SPEC-009-ticket-workflow.md")"
fi

# ---- T15: CDT-244 council Phase 2 flavor-append (AC9) ----
COUNCIL="$ROOT/skills/council/phases-0-2.md"
t15_fail=""
if ! grep -q 'Phase 2' "$COUNCIL"; then
  t15_fail="$t15_fail missing Phase 2"
fi
if ! grep -qiE 'MAY append.*plan\.flavors|append flavor names to `?plan\.flavors' "$COUNCIL"; then
  t15_fail="$t15_fail missing MAY append plan.flavors"
fi
if ! grep -qi 'output_shape_constraint' "$COUNCIL"; then
  t15_fail="$t15_fail missing output_shape_constraint"
fi
if ! grep -qiE 'investigator\.md output schema always wins' "$COUNCIL"; then
  t15_fail="$t15_fail missing investigator schema wins"
fi
if [ -z "$t15_fail" ]; then t_ok
else t_bad "T15 AC9:$t15_fail"; fi



# ---- T16: WP 1-07 AC D — Step 7 task-graph protocol lives in one file ----
TASK_GRAPH="$HERE/task-graph.md"
t16_fail=""
if [ ! -f "$TASK_GRAPH" ]; then
  t16_fail="$t16_fail missing task-graph.md"
else
  if ! grep -q 'skills/orchestrate/task-graph.md' "$STEPS/07-tasks.md"; then
    t16_fail="$t16_fail 07-tasks.md missing task-graph.md path citation"
  fi
  if ! grep -q 'skills/orchestrate/task-graph.md' "$ROOT/skills/kickoff/SKILL.md"; then
    t16_fail="$t16_fail kickoff/SKILL.md missing task-graph.md path citation"
  fi
  if grep -qF '"$TASK_STORE" create' "$STEPS/07-tasks.md"; then
    t16_fail="$t16_fail 07-tasks.md still holds \"\$TASK_STORE\" create"
  fi
  if grep -qF '"$TASK_STORE" create' "$ROOT/skills/kickoff/SKILL.md"; then
    t16_fail="$t16_fail kickoff/SKILL.md still holds \"\$TASK_STORE\" create"
  fi
  if grep -q 'check-cycle' "$STEPS/07-tasks.md"; then
    t16_fail="$t16_fail 07-tasks.md still holds check-cycle"
  fi
  if grep -q 'check-cycle' "$ROOT/skills/kickoff/SKILL.md"; then
    t16_fail="$t16_fail kickoff/SKILL.md still holds check-cycle"
  fi
  if ! grep -qF '"$TASK_STORE" create' "$TASK_GRAPH"; then
    t16_fail="$t16_fail task-graph.md missing \"\$TASK_STORE\" create call"
  fi
  if ! grep -q -- '--plan-ordinal' "$TASK_GRAPH" || ! grep -q -- '--taskcreate-id' "$TASK_GRAPH"; then
    t16_fail="$t16_fail task-graph.md missing --plan-ordinal/--taskcreate-id"
  fi
  p1_line=$(grep -n '^## Phase 1' "$TASK_GRAPH" | head -n1 | cut -d: -f1)
  p2_line=$(grep -n '^## Phase 2' "$TASK_GRAPH" | head -n1 | cut -d: -f1)
  if [ -z "$p1_line" ] || [ -z "$p2_line" ] || [ "$p1_line" -ge "$p2_line" ]; then
    t16_fail="$t16_fail task-graph.md Phase 1 does not precede Phase 2"
  fi
  for f in "$STEPS/07-tasks.md" "$ROOT/skills/kickoff/SKILL.md" "$TASK_GRAPH"; do
    if grep -qF '<ISSUE-ID>-N' "$f"; then
      t16_fail="$t16_fail $(basename "$f") maps Task N to <ISSUE-ID>-N"
    fi
  done
  for f in "$STEPS/07-tasks.md" "$ROOT/skills/kickoff/SKILL.md" "$TASK_GRAPH"; do
    if grep -qiE 're-?mark[a-z]* (every|each|the)? ?dependents? as ready' "$f"; then
      t16_fail="$t16_fail $(basename "$f") says a wrong dep key re-marks dependents as ready"
    fi
  done
fi
if [ -z "$t16_fail" ]; then t_ok
else t_bad "T16 AC D:$t16_fail"; fi

# ---- T17: WP 1-07 AC E — task-graph.md cycle pre-gate fences actually run ----
t17_fail=""
if [ ! -f "$TASK_GRAPH" ]; then
  t17_fail="missing task-graph.md"
else
  WRITE_FENCE=$(fence_nth "$TASK_GRAPH" 'Cycle pre-gate — write fence' 1) || WRITE_FENCE=""
  CHECK_FENCE=$(fence_nth "$TASK_GRAPH" 'Cycle pre-gate — check fence' 1) || CHECK_FENCE=""
  if [ -z "$WRITE_FENCE" ] || [ -z "$CHECK_FENCE" ]; then
    t17_fail="could not extract both fences by heading"
  else
    T17_TMP=$(mktemp -d "${TMPDIR:-/tmp}/router-t17.XXXXXX")
    (
      cd "$T17_TMP" || exit 1
      GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git init -b master -q .
      mkdir -p skills
      : > skills/plugin-dir.sh
      chmod +x skills/plugin-dir.sh
      run_pair() {
        # $1 = fixture JSON (single line), $2 = write-fence text, $3 = check-fence text
        w=$(printf '%s\n' "$2" | sed \
          -e 's/<ISSUE-ID>/T-1/g' \
          -e "s#<JSON array:.*#$1#")
        c=$(printf '%s\n' "$3" | sed \
          -e 's/<ISSUE-ID>/T-1/g' \
          -e 's/<Kickoff|Orchestrate>/Test/g')
        printf '%s\n' "$w" > w.sh
        printf '%s\n' "$c" > c.sh
        portable_with_timeout 20 env CLAUDE_PLUGIN_ROOT="$ROOT" bash w.sh || return 90
        portable_with_timeout 20 env CLAUDE_PLUGIN_ROOT="$ROOT" bash c.sh
      }
      run_pair '[{"task_id":"1","depends_on":[]},{"task_id":"2","depends_on":["1"]}]' "$WRITE_FENCE" "$CHECK_FENCE" > acyclic.out 2>&1
      echo "acyclic_rc=$?" >> acyclic.out
      run_pair '[{"task_id":"1","depends_on":["2"]},{"task_id":"2","depends_on":["1"]}]' "$WRITE_FENCE" "$CHECK_FENCE" > cyclic.out 2>&1
      echo "cyclic_rc=$?" >> cyclic.out
      cat acyclic.out cyclic.out > "$T17_TMP/combined.out"
    )
    ACY_RC=$(grep -o 'acyclic_rc=[0-9]*' "$T17_TMP/combined.out" 2>/dev/null | cut -d= -f2)
    CYC_RC=$(grep -o 'cyclic_rc=[0-9]*' "$T17_TMP/combined.out" 2>/dev/null | cut -d= -f2)
    if [ "$ACY_RC" != "0" ]; then
      t17_fail="$t17_fail acyclic-case-rc=$ACY_RC"
    fi
    if [ -z "$CYC_RC" ] || [ "$CYC_RC" = "0" ]; then
      t17_fail="$t17_fail cyclic-case-did-not-fail(rc=$CYC_RC)"
    fi
    if ! grep -q 'circular dependency detected' "$T17_TMP/combined.out"; then
      t17_fail="$t17_fail missing 'circular dependency detected'"
    fi
    if ! grep -q 'cycle:' "$T17_TMP/combined.out"; then
      t17_fail="$t17_fail missing 'cycle:' text"
    fi
    rm -rf "$T17_TMP"
  fi
fi
if [ -z "$t17_fail" ]; then t_ok
else t_bad "T17 AC E:$t17_fail"; fi

# ---- T18: WP 1-07 AC F — check-fence branches print + exit; no "# halt" stand-in ----
t18_fail=""
if [ ! -f "$TASK_GRAPH" ]; then
  t18_fail="missing task-graph.md"
else
  if ! grep -q 'circular dependency detected' "$TASK_GRAPH"; then
    t18_fail="$t18_fail missing circular-dependency message"
  fi
  if ! grep -q 'cycle gate could not run' "$TASK_GRAPH"; then
    t18_fail="$t18_fail missing cycle-gate-could-not-run message"
  fi
  if ! grep -qE '^[[:space:]]*exit ' "$TASK_GRAPH"; then
    t18_fail="$t18_fail missing an actual exit statement"
  fi
  if grep -qF '# halt' "$TASK_GRAPH"; then
    t18_fail="$t18_fail '# halt' comment stands in for exit"
  fi
  if ! grep -qi 'Do NOT call TaskCreate' "$TASK_GRAPH"; then
    t18_fail="$t18_fail prose does not forbid TaskCreate after a halt"
  fi
fi
if [ -z "$t18_fail" ]; then t_ok
else t_bad "T18 AC F:$t18_fail"; fi

# ---- T19: WP 1-07 AC M — 08-execute ready-set --issue; mirror lives in cross-cutting.md ----
t19_fail=""
if ! grep -qF 'ready-set --issue' "$STEPS/08-execute.md"; then
  t19_fail="$t19_fail 08-execute.md missing ready-set --issue"
fi
if grep -qE 'ready-set)[[:space:]]*$' "$STEPS/08-execute.md"; then
  t19_fail="$t19_fail 08-execute.md still calls bare ready-set (no --issue)"
fi
if grep -qF '"$TASK_STORE" update-status' "$STEPS/09-review.md"; then
  t19_fail="$t19_fail 09-review.md still holds the task-store mirror fence"
fi
if ! grep -qF '"$TASK_STORE" update-status' "$STEPS/cross-cutting.md"; then
  t19_fail="$t19_fail cross-cutting.md missing the task-store mirror fence"
fi
STANDUP_SKILL="$ROOT/skills/standup/SKILL.md"
if [ -f "$STANDUP_SKILL" ]; then
  standup_calls=$(grep -nF 'bash "$DAG_LIB" ready-set' "$STANDUP_SKILL")
  if [ -z "$standup_calls" ]; then
    t19_fail="$t19_fail standup/SKILL.md missing a dag-lib.sh ready-set call"
  elif printf '%s\n' "$standup_calls" | grep -q -- '--issue'; then
    t19_fail="$t19_fail standup/SKILL.md ready-set call passes --issue (must stay cross-issue)"
  fi
fi
if [ -z "$t19_fail" ]; then t_ok
else t_bad "T19 AC M:$t19_fail"; fi

# ---- T20: WP 1-07 AC N — ship window record ----
t20_fail=""
SHIP="$STEPS/11-ship.md"
squash_block=$(awk '/^cd <main-repo-path>$/{print; f=1; next} f{print} f && /^git merge --squash <branch>$/{exit}' "$SHIP")
if ! printf '%s\n' "$squash_block" | grep -qF 'SHIP_START=$(git rev-parse HEAD)'; then
  t20_fail="$t20_fail squash fence missing SHIP_START=\$(git rev-parse HEAD)"
fi
if ! printf '%s\n' "$squash_block" | grep -qF 'echo "SHIP_START=$SHIP_START"'; then
  t20_fail="$t20_fail squash fence missing echo SHIP_START=\$SHIP_START"
fi
cd_line=$(printf '%s\n' "$squash_block" | grep -n 'cd <main-repo-path>' | tail -n1 | cut -d: -f1)
start_line=$(printf '%s\n' "$squash_block" | grep -n 'SHIP_START=\$(git rev-parse HEAD)' | tail -n1 | cut -d: -f1)
merge_line=$(printf '%s\n' "$squash_block" | grep -n 'git merge --squash <branch>' | tail -n1 | cut -d: -f1)
if [ -n "$cd_line" ] && [ -n "$start_line" ] && [ -n "$merge_line" ]; then
  if [ "$start_line" -le "$cd_line" ] || [ "$merge_line" -le "$start_line" ]; then
    t20_fail="$t20_fail SHIP_START not between cd and squash"
  fi
else
  t20_fail="$t20_fail could not locate cd/SHIP_START/squash lines"
fi
if ! awk '/^```bash template$/{tag=NR} /CHECK_SHIP=/{print tag; exit}' "$SHIP" | grep -qv '^$'; then
  t20_fail="$t20_fail ship-history check fence not tagged bash template"
fi
if ! grep -qF 'SHIP_START="<SHIP_START>"' "$SHIP"; then
  t20_fail="$t20_fail check fence missing SHIP_START=\"<SHIP_START>\""
fi
if grep -qF '${SHIP_START:-' "$SHIP"; then
  t20_fail="$t20_fail check fence reads \${SHIP_START:-...} from an earlier shell"
fi
if grep -n 'assert-release-allowed' "$SHIP" | grep -qiE 'on exit 64|exits 64'; then
  t20_fail="$t20_fail an assert-release-allowed line still says exit(s) 64"
fi
if [ -z "$t20_fail" ]; then t_ok
else t_bad "T20 AC N:$t20_fail"; fi

# ---- T21: WP 1-07 AC O — no "§ below/above"; Stint-end in cross-cutting.md; pointer paragraphs name their home file ----
t21_fail=""
if grep -lE '§ below|§ above' "$STEPS"/*.md >/dev/null 2>&1; then
  t21_fail="$t21_fail has section-below/above: $(grep -lE '§ below|§ above' "$STEPS"/*.md | xargs -n1 basename | tr '\n' ',')"
fi
if grep -q '### Stint-end outcome emit' "$STEPS/08-execute.md"; then
  t21_fail="$t21_fail Stint-end outcome emit block still in 08-execute.md"
fi
if ! grep -q '### Stint-end outcome emit' "$STEPS/cross-cutting.md"; then
  t21_fail="$t21_fail Stint-end outcome emit block missing from cross-cutting.md"
fi
for f in "$STEPS"/*.md; do
  base=$(basename "$f")
  bad_paras=$(awk -v basefile="$base" '
    BEGIN { para="" }
    /^[[:space:]]*$/ {
      if (para != "") check(para)
      para=""
      next
    }
    { para = para " " $0 }
    END { if (para != "") check(para) }
    function check(p) {
      if (basefile != "cross-cutting.md" \
          && (p ~ /Stint-end outcome emit/ || p ~ /Task-store status mirror/ || p ~ /Passive notifications/) \
          && p !~ /cross-cutting\.md/) {
        print "missing-cross-cutting"
      }
      if (basefile != "11-ship.md" && p ~ /Linear lifecycle/ && p !~ /11-ship\.md/) {
        print "missing-11-ship"
      }
    }
  ' "$f")
  if [ -n "$bad_paras" ]; then
    t21_fail="$t21_fail $base:$(printf '%s' "$bad_paras" | tr '\n' '+')"
  fi
done
if [ -z "$t21_fail" ]; then t_ok
else t_bad "T21 AC O:$t21_fail"; fi

# ---- T22: WP 1-08 AC I — ITER spawn-site literal + resume restore + run-start fence ----
t22_fail=""
for f in 04-kickoff.md 06-design.md 08-execute.md 09-review.md 10-qa.md; do
  if ! grep -qF 'ITER=$((ITER+1))' "$STEPS/$f"; then
    t22_fail="$t22_fail $f missing ITER=\$((ITER+1))"
  fi
done
# G4: the ITER-restore check must match the code line, not prose that also
# contains the bare string "--iteration" (e.g. the intro paragraph).
if ! grep -qF 'ITER=$(bash "$RS" --iteration' "$STEPS/00-resolve.md"; then
  t22_fail="$t22_fail 00-resolve.md missing ITER=\$(bash \"\$RS\" --iteration restore"
fi
RESOLVE_MD="$STEPS/00-resolve.md"
if [ ! -f "$RESOLVE_MD" ]; then
  t22_fail="$t22_fail missing 00-resolve.md"
else
  RUNSTART_FENCE=$(fence_nth "$RESOLVE_MD" "### Run-start epoch" 1) || RUNSTART_FENCE=""
  if [ -z "$RUNSTART_FENCE" ]; then
    t22_fail="$t22_fail could not extract run-start fence"
  else
    T22_TMP=$(mktemp -d "${TMPDIR:-/tmp}/router-t22.XXXXXX")

    # ---- Positive fixture: a real plugin-dir.sh + a resume-state.sh stub
    # that prints nothing (AC I). The fence must resolve PDH/RS on its own —
    # neither is pre-set by this harness (that was the T3 fix-pass defect).
    T22_FIXROOT="$T22_TMP/fixroot"
    mkdir -p "$T22_FIXROOT/skills/autopilot"
    cp "$ROOT/skills/plugin-dir.sh" "$T22_FIXROOT/skills/plugin-dir.sh"
    printf '#!/usr/bin/env bash\nexit 0\n' > "$T22_FIXROOT/skills/autopilot/resume-state.sh"
    chmod +x "$T22_FIXROOT/skills/autopilot/resume-state.sh"

    RUN_SCRIPT="$T22_TMP/run.sh"
    {
      echo '#!/usr/bin/env bash'
      printf '%s\n' "$RUNSTART_FENCE" | sed \
        -e 's/<ISSUE-ID>/T-1/g' \
        -e 's/<RESUMING>/true/g'
      echo 'echo "RUN_START_EPOCH=$RUN_START_EPOCH"'
    } > "$RUN_SCRIPT"
    T22_BEFORE=$(date +%s)
    T22_OUT=$(CLAUDE_PLUGIN_ROOT="$T22_FIXROOT" PDH="$T22_FIXROOT" bash "$RUN_SCRIPT" 2>"$T22_TMP/stderr.out")
    T22_RC=$?
    T22_AFTER=$(date +%s)
    T22_STDERR=$(cat "$T22_TMP/stderr.out" 2>/dev/null)
    T22_EPOCH=$(printf '%s\n' "$T22_OUT" | sed -n 's/^RUN_START_EPOCH=//p' | tail -n1)
    if [ "$T22_RC" -ne 0 ]; then
      t22_fail="$t22_fail run-start fence exited $T22_RC on the empty-stub fixture: $T22_STDERR"
    elif [ -z "$T22_EPOCH" ]; then
      t22_fail="$t22_fail run-start fence produced no RUN_START_EPOCH"
    elif [ "$T22_EPOCH" -lt "$T22_BEFORE" ] || [ "$T22_EPOCH" -gt "$T22_AFTER" ]; then
      t22_fail="$t22_fail RUN_START_EPOCH=$T22_EPOCH not within [$T22_BEFORE,$T22_AFTER]"
    fi
    if [ -n "$T22_STDERR" ]; then
      t22_fail="$t22_fail run-start fence wrote to stderr: $T22_STDERR"
    fi

    # ---- Negative fixture: a plugin-dir.sh stub that resolves ITSELF (so the
    # fence's own PDH detection succeeds) but always fails to resolve any
    # OTHER relpath (so RS comes back empty) -> the fence must exit non-zero
    # and print no RUN_START_EPOCH line (T3 fix-pass: fail closed, not silent).
    T22_NEGROOT="$T22_TMP/negroot"
    mkdir -p "$T22_NEGROOT/skills"
    cat > "$T22_NEGROOT/skills/plugin-dir.sh" << 'NEG_EOF'
#!/usr/bin/env bash
echo "plugin-dir: stub: not found: $2" >&2
exit 3
NEG_EOF
    chmod +x "$T22_NEGROOT/skills/plugin-dir.sh"
    NEG_SCRIPT="$T22_TMP/neg.sh"
    {
      echo '#!/usr/bin/env bash'
      printf '%s\n' "$RUNSTART_FENCE" | sed \
        -e 's/<ISSUE-ID>/T-1/g' \
        -e 's/<RESUMING>/true/g'
      echo 'echo "RUN_START_EPOCH=$RUN_START_EPOCH"'
    } > "$NEG_SCRIPT"
    NEG_OUT=$(CLAUDE_PLUGIN_ROOT="$T22_NEGROOT" bash "$NEG_SCRIPT" 2>"$T22_TMP/neg-stderr.out")
    NEG_RC=$?
    NEG_STDERR=$(cat "$T22_TMP/neg-stderr.out" 2>/dev/null)
    if [ "$NEG_RC" -eq 0 ]; then
      t22_fail="$t22_fail run-start fence exited 0 with an unresolvable RS (want non-zero)"
    fi
    if printf '%s' "$NEG_OUT" | grep -q '^RUN_START_EPOCH='; then
      t22_fail="$t22_fail run-start fence printed RUN_START_EPOCH with an unresolvable RS"
    fi
    if [ -z "$NEG_STDERR" ]; then
      t22_fail="$t22_fail run-start fence wrote nothing to stderr on an unresolvable RS"
    fi

    rm -rf "$T22_TMP"
  fi
fi
if [ -z "$t22_fail" ]; then t_ok
else t_bad "T22 AC I:$t22_fail"; fi


# ---- T23: CDT-416 no-git fallback phrase is gone ----
if grep -qF 'work in current directory' "$STEPS/cross-cutting.md"; then
  t_bad "T23 cross-cutting.md still has the no-git fallback phrase"
else t_ok; fi

# ---- T24: one absolute plan home ----
t24_fail=""
for f in "$ROOT/skills/kickoff/SKILL.md" "$STEPS/04-kickoff.md" "$STEPS/06-design.md" "$ROOT/skills/autopilot/resume-state.sh"; do
  if ! grep -qF '$MROOT/.claude/plans' "$f"; then
    t24_fail="$t24_fail $(basename "$f")"
  fi
done
if [ -z "$t24_fail" ]; then t_ok
else t_bad "T24 plan home missing \$MROOT/.claude/plans:$t24_fail"; fi

# ---- T25: ticket-class word boundary (author is not auth-secrets) ----
# Labeled receipt (CDT-595): C1 AC14 names this suite's T25 as evidence.
CLASS="$HERE/ticket-class.sh"
set_ac AC14
if want_ac; then
  t25_fail=""
  if [ "$(bash "$CLASS" --text author)" != none ]; then
    t25_fail="$t25_fail author"
  fi
  if [ "$(bash "$CLASS" --text 'The author wrote it')" != none ]; then
    t25_fail="$t25_fail author-sentence"
  fi
  if [ "$(bash "$CLASS" --text auth)" != auth-secrets ]; then
    t25_fail="$t25_fail auth-control"
  fi
  if [ -z "$t25_fail" ]; then ok "T25 word-boundary"
  else bad "T25 word-boundary" "$t25_fail"; fi
fi

# ---- T26: light tier, CI TASK_ID, hazard injection ----
t26_fail=""
if grep -qF 'runs council' "$STEPS/09-review.md"; then
  t26_fail="$t26_fail light-tier still says runs council"
fi
if ! grep -qF 'TASK_ID="<ISSUE-ID>-ci-fixer"' "$STEPS/09-review.md"; then
  t26_fail="$t26_fail CI fence does not set TASK_ID"
fi
if ! grep -qF 'skills/orchestrate/steps/ic-hazards.md' "$STEPS/08-execute.md"; then
  t26_fail="$t26_fail 08 missing hazard checklist"
fi
if ! grep -qF 'skills/orchestrate/steps/ic-hazards.md' "$STEPS/09-review.md"; then
  t26_fail="$t26_fail rework spawn missing hazard checklist"
fi
if [ -z "$t26_fail" ]; then t_ok
else t_bad "T26:$t26_fail"; fi

# ---- T27: QA round cap, release state, m14 always ----
t27_fail=""
if grep -qF 'Repeat until QA passes' "$STEPS/10-qa.md"; then
  t27_fail="$t27_fail uncapped QA loop"
fi
if ! grep -qF 'QA round cap is 3' "$STEPS/10-qa.md"; then
  t27_fail="$t27_fail missing round cap"
fi
if ! grep -qF 'release state' "$STEPS/10-qa.md"; then
  t27_fail="$t27_fail missing release state"
fi
if ! grep -qF 'not live HEAD' "$STEPS/10-qa.md"; then
  t27_fail="$t27_fail missing index-not-HEAD rule"
fi
if ! grep -qF 'git checkout <branch-sha> -- .' "$STEPS/10-qa.md" \
  && ! grep -qF 'git checkout "$BRANCH_SHA" -- .' "$STEPS/10-qa.md"; then
  t27_fail="$t27_fail missing checkout -- ."
fi
if grep -qF 'git merge-base HEAD <baseline>' "$STEPS/10-qa.md"; then
  t27_fail="$t27_fail unquoted baseline redirect"
fi
if ! grep -qF 'git merge-base HEAD "<baseline>"' "$STEPS/10-qa.md"; then
  t27_fail="$t27_fail missing quoted baseline"
fi
if ! grep -qF 'git rev-parse "<branch>"' "$STEPS/10-qa.md"; then
  t27_fail="$t27_fail missing quoted branch"
fi
if ! grep -qF 'm14-check` always runs' "$STEPS/10-qa.md" \
  && ! grep -qF 'm14-check always runs' "$STEPS/10-qa.md"; then
  t27_fail="$t27_fail m14-check not always"
fi
if [ -z "$t27_fail" ]; then t_ok
else t_bad "T27:$t27_fail"; fi

# ---- T28: questions autopilot, get_issue, glossary add, step 7 halt prose ----
t28_fail=""
if ! grep -qF 'do NOT wait on the user' "$STEPS/05-questions.md"; then
  t28_fail="$t28_fail 05 missing autopilot branch"
fi
if grep -qF 'linear_getIssue' "$STEPS/01-fetch.md"; then
  t28_fail="$t28_fail stale linear_getIssue"
fi
if ! grep -qF 'get_issue' "$STEPS/01-fetch.md"; then
  t28_fail="$t28_fail 01 missing get_issue"
fi
if ! grep -qF 'docs/domain/CONTEXT.md' "$STEPS/03-worktree.md"; then
  t28_fail="$t28_fail 03 does not handle docs/domain/CONTEXT.md"
fi
if ! grep -qF 'halt BC1 before spawn' "$STEPS/07-tasks.md"; then
  t28_fail="$t28_fail 07 missing pre-spawn halt"
fi
if grep -qF 'override is Step 9' "$STEPS/07-tasks.md"; then
  t28_fail="$t28_fail 07 still defers the conflict to Step 9"
fi
if [ -z "$t28_fail" ]; then t_ok
else t_bad "T28:$t28_fail"; fi

# ---- T29: squash exit code, baseline clean, hint.sh via plugin-dir ----
t29_fail=""
if grep -n 'assert-release-allowed' "$STEPS/11-ship.md" | grep -q 'exit 64'; then
  t29_fail="$t29_fail assert failure remapped to exit 64"
fi
if ! grep -qF 'is-clean --tracked-only' "$STEPS/11-ship.md"; then
  t29_fail="$t29_fail squash missing baseline clean check"
fi
if grep -qF 'bash "$PDH/skills/retro-gate/hint.sh"' "$STEPS/12-wrap.md"; then
  t29_fail="$t29_fail 12-wrap bypasses plugin-dir for hint.sh"
fi
if ! grep -qF 'file skills/retro-gate/hint.sh' "$STEPS/12-wrap.md"; then
  t29_fail="$t29_fail 12-wrap does not resolve hint.sh"
fi
if grep -qF 'python3 -c' "$STEPS/cross-cutting.md"; then
  t29_fail="$t29_fail MIN_CONF still uses python3"
fi
if ! grep -qF 'min_confidence' "$STEPS/cross-cutting.md"; then
  t29_fail="$t29_fail MIN_CONF jq path missing"
fi
if [ -z "$t29_fail" ]; then t_ok
else t_bad "T29:$t29_fail"; fi

# ---- T30: skip + requires_council halts before spawn ----
HALT=$(fence_nth "$STEPS/07-tasks.md" "Step 7 halt before spawn" 1) || HALT=""
t30_fail=""
if [ -z "$HALT" ]; then
  t30_fail="could not extract halt fence"
else
  run_halt() {
    local tier=$1 any=$2 script rc
    script=$(mktemp "${TMPDIR:-/tmp}/orch-halt.XXXXXX")
    {
      echo '#!/usr/bin/env bash'
      printf '%s\n' "$HALT" | sed \
        -e "s/<COUNCIL_TIER_OVERRIDE>/$tier/" \
        -e "s/<true|false>/$any/"
    } > "$script"
    bash "$script" >/dev/null 2>"$script.err"
    rc=$?
    cat "$script.err"
    rm -f "$script" "$script.err"
    return "$rc"
  }
  err=$(run_halt skip true) && rc=0 || rc=$?
  if [ "$rc" -eq 0 ] || ! printf '%s\n' "$err" | grep -q 'before spawn'; then
    t30_fail="$t30_fail skip+true rc=$rc err=$err"
  fi
  err=$(run_halt skip false) && rc=0 || rc=$?
  if [ "$rc" -ne 0 ]; then
    t30_fail="$t30_fail skip+false rc=$rc"
  fi
  err=$(run_halt full true) && rc=0 || rc=$?
  if [ "$rc" -ne 0 ]; then
    t30_fail="$t30_fail full+true rc=$rc"
  fi
fi
if [ -z "$t30_fail" ]; then t_ok
else t_bad "T30:$t30_fail"; fi

# ---- T31: Step 6 spec commit fence and shared contract pointers ----
t31_fail=""
if ! grep -qF '### Step 6 spec commit' "$STEPS/06-design.md"; then
  t31_fail="$t31_fail missing Step 6 spec commit"
fi
if ! grep -qF 'skills/orchestrate/steps/plan-contract.md' "$STEPS/06-design.md"; then
  t31_fail="$t31_fail 06 missing plan contract"
fi
if ! grep -qF 'skills/orchestrate/steps/plan-contract.md' "$STEPS/04-kickoff.md"; then
  t31_fail="$t31_fail 04 missing plan contract"
fi
if ! grep -qF 'skills/orchestrate/steps/spawn-pm-tl-finder.md' "$ROOT/skills/kickoff/SKILL.md"; then
  t31_fail="$t31_fail kickoff missing shared spawn block"
fi
if ! grep -qF 'spawn-pm-tl-finder.md' "$STEPS/04-kickoff.md"; then
  t31_fail="$t31_fail 04 missing shared spawn block"
fi
if [ -z "$t31_fail" ]; then t_ok
else t_bad "T31:$t31_fail"; fi

# ---- T32: CDT-573 T10 — council-gate concurrency passthrough, IC DAG uncapped ----
# /orchestrate names --concurrency at its Step 0 flag surface and forwards the user's
# own token to every council gate it invokes (Step 6c, Step 8/9 task gate, M14 ship
# gate). Resolution and the fail-closed 64 stay in the council engine — no second
# merge here. The Step 8 IC DAG is not a fleet (SPEC-013 § CDT-573 AC2), so no cap
# text may reach the IC/kickoff/advisor spawn fences.
SHIPGATE="$ROOT/skills/autopilot/ship-gate-council.md"
t32_fail=""
if ! grep -q -- '--concurrency' "$SKILL"; then
  t32_fail="$t32_fail SKILL missing --concurrency"
fi
if ! grep -q -- '--concurrency=N' "$SKILL"; then
  t32_fail="$t32_fail SKILL missing --concurrency=N form"
fi
if ! grep -qF 'ORCH_CONCURRENCY' "$SKILL"; then
  t32_fail="$t32_fail SKILL missing ORCH_CONCURRENCY carrier"
fi
for site in '/council --plan' '--task-id' '/review-and-commit' 'ship-gate-council.md'; do
  if ! grep -qF -- "$site" "$SKILL"; then
    t32_fail="$t32_fail SKILL missing call site:$site"
  fi
done
# Passthrough only: no resolver invocation, no env layer, no Model map layer.
if grep -qE 'bash .*(resolve-concurrency|resolve-model)|COUNCIL_CONCURRENCY' "$SKILL"; then
  t32_fail="$t32_fail SKILL re-merges the cap"
fi
if ! grep -qF -- '--concurrency <N>' "$SHIPGATE"; then
  t32_fail="$t32_fail ship-gate missing --concurrency <N> token"
fi
if ! grep -qF 'is the **sole** flag M14(a) permits' "$SHIPGATE"; then
  t32_fail="$t32_fail ship-gate lost the M14(a) sole-flag carve-out"
fi
# CDT-574-C4: the passthrough prose now lives in 08-execute.md's council-gate block,
# so the IC-DAG guard binds the Step 8 IC spawn fence itself, not the whole file.
# Positive assertion: extract the fence on its own opener and test the fence text.
ic_fence=$(awk '/^Spawn @<agent> for Task <ID>:$/{print; f=1; next} f{print} f && /^```$/{exit}' "$STEPS/08-execute.md")
if ! printf '%s\n' "$ic_fence" | grep -qF 'ic-hazards.md'; then
  t32_fail="$t32_fail cannot extract the Step 8 IC spawn fence"
elif printf '%s\n' "$ic_fence" | grep -qE -- '--concurrency|Spawn contract:'; then
  t32_fail="$t32_fail the IC spawn fence caps the IC DAG"
fi
if grep -qE -- '--concurrency|Spawn contract:' "$STEPS/04-kickoff.md"; then
  t32_fail="$t32_fail 04-kickoff.md caps the IC DAG"
fi
if grep -rqE -- '--concurrency|Spawn contract:' "$ROOT/skills/kickoff/SKILL.md" \
   "$ROOT/skills/advisor/SKILL.md"; then
  t32_fail="$t32_fail kickoff/advisor carries the cap"
fi
if [ -z "$t32_fail" ]; then t_ok
else t_bad "T32:$t32_fail"; fi

# ---- T33: CDT-574-C4 — the steps carry the cap, not only the router ----
# Steps load one file at a time (SKILL.md § Load protocol), so SKILL.md prose cannot
# reach the step that parses flags: 00-resolve.md must name --concurrency, capture the
# user's token verbatim into ORCH_CONCURRENCY, and carry it forward, and every fleet
# council site must state its own passthrough.
t33_fail=""
RES="$STEPS/00-resolve.md"
if ! grep -qF -- '[--concurrency N]' "$RES"; then
  t33_fail="$t33_fail 00-resolve Arguments missing [--concurrency N]"
fi
if ! grep -qF -- '--concurrency=N' "$RES"; then
  t33_fail="$t33_fail 00-resolve missing the --concurrency=N form"
fi
if ! grep -qF 'any position' "$RES"; then
  t33_fail="$t33_fail 00-resolve missing any-position wording"
fi
if ! grep -qF 'ORCH_CONCURRENCY=""' "$RES"; then
  t33_fail="$t33_fail 00-resolve missing the capture fence"
fi
if ! grep -qF 'resolves and validates nothing' "$RES"; then
  t33_fail="$t33_fail 00-resolve capture fence not capture-only"
fi
if ! grep -qF 'exit 64' "$RES"; then
  t33_fail="$t33_fail 00-resolve does not name the engine exit 64"
fi
# Capture only: the merge stays in the council engine. The guard binds the capture
# fence (the shell that would re-merge), not the prose that names the layers.
cap_fence=$(fence_blocks "$RES" "Spawn concurrency cap capture")
if printf '%s\n' "$cap_fence" | grep -qE 'bash .*(resolve-concurrency|resolve-model)|COUNCIL_CONCURRENCY'; then
  t33_fail="$t33_fail 00-resolve capture fence re-merges the cap"
fi
if ! printf '%s\n' "$cap_fence" | grep -qE '^[[:space:]]*--concurrency\)'; then
  t33_fail="$t33_fail capture fence does not read the space form"
fi
if ! printf '%s\n' "$cap_fence" | grep -qF -- '--concurrency=*)'; then
  t33_fail="$t33_fail capture fence does not read the = form"
fi
if ! grep -qF '`ADVISOR_MODEL` / `ORCH_CONCURRENCY`' "$RES"; then
  t33_fail="$t33_fail ORCH_CONCURRENCY not in the carried-forward list"
fi
for site in 06-design.md 08-execute.md 09-review.md; do
  if ! grep -qF -- '--concurrency "$ORCH_CONCURRENCY"' "$STEPS/$site"; then
    t33_fail="$t33_fail $site missing the cap token"
  fi
  if ! grep -qE 'append nothing' "$STEPS/$site"; then
    t33_fail="$t33_fail $site missing the empty-omit rule"
  fi
done
if [ -z "$t33_fail" ]; then t_ok
else t_bad "T33:$t33_fail"; fi

# ---- T36: CDT-594 — the gated sites state wave-plan enforcement (AC12) ----
# Every gated council site carries its wave-plan paragraph under ONE exact
# heading: '**Wave-plan enforcement (SPEC-013 § waves[], CDT-594).**'. A reworded
# heading breaks the grep the spec's Test 28 gate reads, and a heading in any
# other file names a gated site the spec does not (SPEC-013 § waves[] AC12 names
# two; Step 9 mirrors the Step 8 gate). The paragraph states the carriers and
# pre-fires nothing; the Step 8 IC DAG fence stays cap-free (T32 owns that text).
WPE_HEADING='**Wave-plan enforcement (SPEC-013 § waves[], CDT-594).**'
t36_fail=""
for gs in "$SHIPGATE" "$STEPS/08-execute.md" "$STEPS/09-review.md"; do
  hn=$(grep -cF -- "$WPE_HEADING" "$gs")
  if [ "$hn" != "1" ]; then
    t36_fail="$t36_fail ${gs##*/} heading count=$hn want=1"
    continue
  fi
  # The heading opens the paragraph: carriers named, nothing pre-fired, and the
  # batch loop cited in the one copy, never retyped here.
  para=$(awk -v h="$WPE_HEADING" 'index($0,h)==1{p=1;next} p&&/^$/{exit} p' "$gs" \
    | tr -s '[:space:]' ' ')
  if ! printf '%s\n' "$para" | grep -qF -- 'plan.waves[]'; then
    t36_fail="$t36_fail ${gs##*/} paragraph names no plan.waves[]"
  fi
  if ! printf '%s\n' "$para" | grep -qF -- 'single copy of that loop'; then
    t36_fail="$t36_fail ${gs##*/} paragraph does not cite the one copy of the loop"
  fi
  if ! printf '%s\n' "$para" | grep -qF -- 'pre-fires nothing'; then
    t36_fail="$t36_fail ${gs##*/} paragraph does not state that the gate pre-fires nothing"
  fi
  if printf '%s\n' "$para" | grep -qF -- 'spawn exactly the slots of batch'; then
    t36_fail="$t36_fail ${gs##*/} retypes the batch loop"
  fi
done
stray=$(grep -rlF --include='*.md' -- "$WPE_HEADING" "$ROOT/skills" "$ROOT/commands" 2>/dev/null \
  | grep -vF -- "$SHIPGATE" | grep -vF -- "$STEPS/08-execute.md" \
  | grep -vF -- "$STEPS/09-review.md" || true)
if [ -n "$stray" ]; then
  t36_fail="$t36_fail heading in a non-gated file:$stray"
fi
if [ -z "$t36_fail" ]; then t_ok
else t_bad "T36:$t36_fail"; fi

# ---- T37: CDT-812 AC2 — the closeout reads the CI verdict inside the turn ----
# A Grok host delivers a monitor's end frame only inside the NEXT prompt
# (CDT-810 live evidence: monitor started 2026-12-12T05:14:55Z, exited ~05:37,
# end frame delivered 05:43:03Z inside the driver's steer turn). A closeout
# that hands the CI-green wait across the turn boundary therefore never sees
# the verdict: the ticket ships, the closeout idles, and the run stays
# "running" (SPEC-044 § CDT-812 AC2). The closeout polls CI in the turn with a
# bounded loop over skills/ci-watch/poll.sh and never prints the banner on an
# unverified verdict.
CIW="$STEPS/12-wrap.md"
CIV_HEADING='### The CI verdict reads inside the turn (SPEC-044 CDT-812 AC2)'
t37_fail=""
CIV=$(md_section "$CIW" 'The CI verdict reads inside the turn')
if [ -z "$CIV" ]; then
  t37_fail="$t37_fail missing section"
else
  civn=$(grep -cF -- "$CIV_HEADING" "$CIW")
  if [ "$civn" != "1" ]; then
    t37_fail="$t37_fail heading count=$civn want=1"
  fi
  for phrase in 'inside the turn' 'CDT-810' \
                'MUST NOT hand the CI wait across the turn boundary' \
                '**MUST NOT** print' 'Orchestration complete'; do
    if ! printf '%s\n' "$CIV" | grep -qF -- "$phrase"; then
      t37_fail="$t37_fail section missing:$phrase"
    fi
  done
  # The named cross-turn waiters are the ones the host cannot wake on in-turn.
  for waiter in monitor cron CI-watch; do
    if ! printf '%s\n' "$CIV" | grep -qiF -- "$waiter"; then
      t37_fail="$t37_fail section names no waiter:$waiter"
    fi
  done
  # Section placement: the verdict is read before the banner block prints it.
  civline=$(grep -nF -- "$CIV_HEADING" "$CIW" | head -1 | cut -d: -f1)
  printline=$(grep -nF 'Print (master-land only when ship-history clean' "$CIW" | head -1 | cut -d: -f1)
  if [ -z "$printline" ]; then
    t37_fail="$t37_fail banner print block unlabelled"
  elif [ "${civline:-0}" -gt "${printline:-0}" ]; then
    t37_fail="$t37_fail section sits after the banner print block"
  fi
fi
# The fence: resolve poll.sh through plugin-dir.sh (never bypass it, never source).
CIV_FENCE=$(fence_nth "$CIW" 'The CI verdict reads inside the turn' 1)
if [ -z "$CIV_FENCE" ]; then
  t37_fail="$t37_fail no bash fence in the section"
else
  if ! printf '%s\n' "$CIV_FENCE" | grep -qF 'file skills/ci-watch/poll.sh'; then
    t37_fail="$t37_fail fence does not resolve poll.sh through plugin-dir.sh"
  fi
  if printf '%s\n' "$CIV_FENCE" | grep -qF '"$PDH/skills/ci-watch/poll.sh"'; then
    t37_fail="$t37_fail fence bypasses plugin-dir.sh for poll.sh"
  fi
  if printf '%s\n' "$CIV_FENCE" | grep -qE '(^|[[:space:]])(source|\.)[[:space:]]+"?\$?\{?POLL'; then
    t37_fail="$t37_fail fence sources poll.sh"
  fi
  if printf '%s\n' "$CIV_FENCE" | grep -qE '\btimeout[[:space:]]'; then
    t37_fail="$t37_fail fence uses GNU-only timeout"
  fi
  # Bound: an integer-guarded budget and sleep, and the loop reads the budget.
  for bound in CI_POLL_BUDGET CI_POLL_SLEEP; do
    if ! printf '%s\n' "$CIV_FENCE" | grep -qE "^[[:space:]]*${bound}="; then
      t37_fail="$t37_fail fence has no $bound"
    fi
  done
  if ! printf '%s\n' "$CIV_FENCE" | grep -qF '[!0-9]'; then
    t37_fail="$t37_fail bound values are not integer-guarded"
  fi
  # The poll words: the terminal verdicts break, `wait` keeps polling.
  if ! printf '%s\n' "$CIV_FENCE" | grep -qE 'done\|fail\|cap\)[[:space:]]*break'; then
    t37_fail="$t37_fail fence does not break on done|fail|cap"
  fi
  for w in 'ci-verdict green' 'ci-verdict fail' 'ci-verdict cap' 'ci-verdict pending'; do
    if ! printf '%s\n' "$CIV_FENCE" | grep -qF -- "$w"; then
      t37_fail="$t37_fail fence has no $w path"
    fi
  done
  # Live shape: run the fence against a stub PDH + stub poll.sh.
  FAKE=$(mktemp -d "${TMPDIR:-/tmp}/orch-ciw.XXXXXX")
  mkdir -p "$FAKE/skills/ci-watch"
  printf '%s\n' '#!/usr/bin/env bash' \
    '[ "${1:-}" = file ] || exit 1' \
    'printf "%s/%s\n" "$(cd "$(dirname "$0")/.." && pwd)" "$2"' \
    > "$FAKE/skills/plugin-dir.sh"
  run_ci_fence() {
    local word=$1 budget=$2 script rc out
    printf '%s\n' '#!/usr/bin/env bash' \
      'printf "%s\n" x >> "${CALLS:-/dev/null}"' \
      "echo $word" > "$FAKE/skills/ci-watch/poll.sh"
    chmod +x "$FAKE/skills/ci-watch/poll.sh"
    script=$(mktemp "${TMPDIR:-/tmp}/orch-ciw-run.XXXXXX")
    printf '%s\n' "$CIV_FENCE" > "$script"
    CALLS="$FAKE/calls.$word"
    : > "$CALLS"
    out=$(PDH="$FAKE" ISSUE_ID=CDT-812 CI_POLL_BUDGET="$budget" CI_POLL_SLEEP=0 \
          CALLS="$CALLS" bash "$script" 2>&1)
    rc=$?
    rm -f "$script"
    printf '%s\t%s\t%s\n' "$rc" "$(wc -l < "$CALLS" | tr -d ' ')" "$out"
  }
  res=$(run_ci_fence done 3); rc=${res%%$'\t'*}
  if [ "$rc" -ne 0 ] || ! printf '%s' "$res" | grep -qF 'ci-verdict green'; then
    t37_fail="$t37_fail green path rc/out=$res"
  fi
  res=$(run_ci_fence fail 3); rc=${res%%$'\t'*}
  if [ "$rc" -eq 0 ] || ! printf '%s' "$res" | grep -qF 'ci-verdict fail'; then
    t37_fail="$t37_fail fail path rc/out=$res"
  fi
  printf '%s' "$res" | grep -qF 'green' && t37_fail="$t37_fail fail path claims green"
  res=$(run_ci_fence wait 3); rc=${res%%$'\t'*}
  n=$(printf '%s' "$res" | cut -f2)
  if [ "$rc" -eq 0 ] || ! printf '%s' "$res" | grep -qF 'ci-verdict pending'; then
    t37_fail="$t37_fail budget-exhausted path rc/out=$res"
  fi
  if [ "$n" != "3" ]; then
    t37_fail="$t37_fail wait path polled $n times, budget=3"
  fi
  printf '%s' "$res" | grep -qF 'green' && t37_fail="$t37_fail pending path claims green"
  rm -rf "$FAKE"
fi
if [ -z "$t37_fail" ]; then t_ok
else t_bad "T37:$t37_fail"; fi

# ---- T38: CDT-821 AC4 — T17 extraction is locale-invariant ----
if [ -z "${AC_FILTER:-}" ]; then
  t38_extract() {
    local locale=$1
    LC_ALL="$locale" bash -c '
      . "$1"
      w=$(fence_nth "$2" "Cycle pre-gate — write fence" 1) || exit 1
      c=$(fence_nth "$2" "Cycle pre-gate — check fence" 1) || exit 1
      [ -n "$w" ] && [ -n "$c" ]
    ' bash "$ROOT/tests/lib/fence.sh" "$TASK_GRAPH"
  }
  t38_fail=""
  t38_c_out=$(t38_extract C 2>&1); t38_c_rc=$?
  if [ "$t38_c_rc" -ne 0 ]; then
    t38_fail="C rc=$t38_c_rc out=[$t38_c_out]"
  fi
  t38_utf8=""
  for t38_candidate in C.utf8 C.UTF-8 en_US.UTF-8 en_US.utf8; do
    if locale -a 2>/dev/null | grep -qixF "$t38_candidate"; then
      t38_utf8=$t38_candidate
      break
    fi
  done
  if [ -z "$t38_utf8" ]; then
    if [ -n "$t38_fail" ]; then
      t_bad "T38:$t38_fail"
    else
      T38_SKIPPED=1
      skip_ac "T38 dual-locale extraction (no UTF-8 locale)"
    fi
  else
    t38_u_out=$(t38_extract "$t38_utf8" 2>&1); t38_u_rc=$?
    if [ "$t38_u_rc" -ne 0 ]; then
      t38_fail="$t38_fail UTF-8($t38_utf8) rc=$t38_u_rc out=[$t38_u_out]"
    fi
    if [ -z "$t38_fail" ]; then t_ok
    else t_bad "T38:$t38_fail"; fi
  fi
fi

# ---- Harness self-check: the suite defines 41 checks (T0-T38). Check numbers
# follow the block label, not the run order (T34 sits next to T14). A total
# below 41 means a check was skipped silently (stale copy of this file, an
# early return, or an environment-dependent short-circuit) — turn that into
# an explicit failure instead of a quietly-smaller PASS count. The explicit
# no-UTF-8-locale skip counts as a run, not a pass. Under --ac the run is a
# labeled subset, so 41 does not apply.
if [ -z "${AC_FILTER:-}" ]; then
  EXPECTED_CHECKS=41
  RUN_TOTAL=$((PASS + FAIL + T38_SKIPPED))
  if [ "$RUN_TOTAL" -ne "$EXPECTED_CHECKS" ]; then
    t_bad "harness ran $RUN_TOTAL checks, expected $EXPECTED_CHECKS (a check did not run)"
  fi
fi
ac_finish
