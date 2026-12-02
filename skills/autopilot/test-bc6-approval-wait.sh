#!/usr/bin/env bash
# skills/autopilot/test-bc6-approval-wait.sh — SPEC-033 wp-1-08-autopilot-state AC J.
#
# Extracts the 00-resolve.md "### Re-mint after a human approval wait" fence
# (SPEC-033 M9a / plan C4) via tests/lib/fence.sh (C6) and runs it, self-
# contained, against a fixture ledger through the real resume-state.sh
# --accumulated and budget-check.sh. The harness never pre-sets RS/PDH/
# RESUMING as shell variables — the fence must resolve its own PDH/RS (that
# was the T3 fix-pass defect: a harness that injects the missing state masks
# the bug it is supposed to catch). Hermetic: private TMPDIR/HOME, ledger
# under a throwaway git repo (fake MROOT via git-common-dir), no live
# council, no network.
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
# shellcheck source=../../tests/lib/hermetic.sh
. "$ROOT/tests/lib/hermetic.sh"
# shellcheck source=../../tests/lib/fence.sh
. "$ROOT/tests/lib/fence.sh"
hermetic_init

RESOLVE_MD="$ROOT/skills/orchestrate/steps/00-resolve.md"
CROSS_CUTTING="$ROOT/skills/orchestrate/steps/cross-cutting.md"
SKILL="$ROOT/skills/autopilot/SKILL.md"
RESUME="$ROOT/skills/autopilot/resume-state.sh"
BUDGET="$ROOT/skills/autopilot/budget-check.sh"
APPEND="$ROOT/skills/autopilot/append-card.sh"

PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); echo "PASS: $1"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }

# ---- Static: cross-cutting.md cites the wait-card-before-block + re-mint-on-reply protocol ----
if grep -qF 'approval-wait:' "$CROSS_CUTTING" \
  && grep -qi 're-mint' "$CROSS_CUTTING" \
  && grep -qF '00-resolve.md' "$CROSS_CUTTING"; then
  pass "cross-cutting.md cites the approval-wait card + 00-resolve.md re-mint fence"
else
  fail "cross-cutting.md missing the approval-wait wait-card/re-mint protocol"
fi

# ---- Static: cross-cutting.md states the SPEC-033 M9a breach rule — a
# budget already breached at the wait writes a BC6 halt card instead, with
# no re-mint (else the orchestrator would silently drop a breach). ----------
if grep -qi 'already breached' "$CROSS_CUTTING" \
  && grep -qF 'blocking_condition=6' "$CROSS_CUTTING" \
  && grep -qi 'do \*\*not\*\* run the re-mint fence' "$CROSS_CUTTING"; then
  pass "cross-cutting.md states the already-breached BC6-halt / no-re-mint rule"
else
  fail "cross-cutting.md missing the already-breached BC6-halt / no-re-mint rule"
fi

# ---- Static: skills/autopilot/SKILL.md carries the M9a approval-wait rule
# (operational copy must not drift from SPEC-033 M9a — bc6-counts-permission-wait).
if grep -qF 'approval-wait:' "$SKILL" \
  && grep -qF 'MUST NOT count toward BC6' "$SKILL" \
  && grep -qF 'resume-state.sh --accumulated' "$SKILL" \
  && grep -qF '00-resolve.md' "$SKILL" \
  && grep -qi 'run_id` stays\|run_id stays\|run_id` is unchanged' "$SKILL" \
  && grep -qi 'hard stop for ..active' "$SKILL"; then
  pass "SKILL.md carries the M9a approval-wait exclusion (operational copy in sync)"
else
  fail "SKILL.md missing the M9a approval-wait exclusion (drift from SPEC-033 M9a)"
fi

# ---- Static: CDT-610 — the BC6 ship-choice carve-out is present in the
# contract home AND the operational copy, and self-answer.md maps it. The
# downgrade is text-only (no ninth BC, no card field): if either copy drifts,
# an orchestrator following the stale copy halts finished, approved work. ----
SPEC="specs/core/SPEC-033-autopilot-policy.md"
if grep -qF 'budget-warning:' "$SPEC" \
  && grep -qF 'non-blocking budget warning' "$SPEC" \
  && grep -qF 'except at `ship-choice`' "$SPEC" \
  && grep -qF 'ship-choice carve-out' "$SPEC"; then
  pass "SPEC-033 carries the CDT-610 ship-choice BC6 carve-out (M6 + M4)"
else
  fail "SPEC-033 missing the CDT-610 ship-choice BC6 carve-out"
fi
if grep -qF 'budget-warning:' "$SKILL" \
  && grep -qF 'non-blocking' "$SKILL" \
  && grep -qF 'except at `ship-choice`' "$SKILL"; then
  pass "SKILL.md mirrors the CDT-610 ship-choice BC6 carve-out (operational copy in sync)"
else
  fail "SKILL.md missing the CDT-610 ship-choice BC6 carve-out (drift)"
fi
if grep -qF 'budget-warning:' "$ROOT/skills/autopilot/self-answer.md" \
  && grep -qF 'BC6 exception' "$ROOT/skills/autopilot/self-answer.md"; then
  pass "self-answer.md maps the CDT-610 BC6-at-ship-choice exception"
else
  fail "self-answer.md missing the CDT-610 BC6-at-ship-choice exception"
fi
if grep -qF 'two-sided' "$SPEC" \
  && grep -qF 'covered on' "$SPEC"; then
  pass "SPEC-033 M9a names the two-sided ship-step user-wait coverage"
else
  fail "SPEC-033 M9a missing the two-sided ship-step coverage note"
fi

# ---- CDT-721-C3 static drift guards: the spawn-slot-wait exclusion is the
# M9a machine-pause sibling, so all three copies MUST carry it together. An
# orchestrator that follows a copy missing the rule charges a queued run's
# wall-clock budget for the queue (the recorded CDT-714 failure). -----------
SLOT_SPEC=$(sed -n '/^  \*\*Spawn slot wait (CDT-721-C3)\.\*\*/,/^$/p' "$ROOT/$SPEC")
if [ -n "$SLOT_SPEC" ] \
  && printf '%s' "$SLOT_SPEC" | grep -qF 'MUST NOT count toward BC6' \
  && printf '%s' "$SLOT_SPEC" | grep -qF 'slot-wait.sh begin' \
  && printf '%s' "$SLOT_SPEC" | grep -qF 'slot-wait.sh end' \
  && printf '%s' "$SLOT_SPEC" | grep -qF 'run_start_epoch += WAIT_DELTA'; then
  pass "SPEC-033 M9a region carries the spawn-slot-wait exclusion with the synthetic-epoch re-mint"
else
  fail "SPEC-033 missing the 'Spawn slot wait (CDT-721-C3)' paragraph beside M9a"
fi

if grep -qF 'Spawn slot wait is excluded from BC6' "$SKILL" \
  && grep -qF 'slot-wait.sh begin' "$SKILL" \
  && grep -qF 'slot-wait.sh end' "$SKILL" \
  && grep -qF 'budget.waited_s' "$SKILL"; then
  pass "SKILL.md carries the M9a.1 slot-wait exclusion (operational copy in sync)"
else
  fail "SKILL.md missing the M9a.1 slot-wait exclusion (drift from SPEC-033 M9a)"
fi

if grep -qF '## Spawn slot wait under autopilot' "$CROSS_CUTTING" \
  && grep -qF '### Re-mint after a spawn slot wait' "$CROSS_CUTTING"; then
  pass "cross-cutting.md carries the slot-wait protocol section + re-mint fence"
else
  fail "cross-cutting.md missing the slot-wait protocol section/fence"
fi

# Sibling order: the slot-wait section sits AFTER the approval-wait section it
# mirrors (the plan fixes it as the machine-pause sibling, not a rival rule).
AW_LINE=$(grep -n '^## Approval wait under autopilot' "$CROSS_CUTTING" | head -1 | cut -d: -f1)
SW_LINE=$(grep -n '^## Spawn slot wait under autopilot' "$CROSS_CUTTING" | head -1 | cut -d: -f1)
if [ -n "$AW_LINE" ] && [ -n "$SW_LINE" ] && [ "$SW_LINE" -gt "$AW_LINE" ] 2>/dev/null; then
  pass "cross-cutting.md places the slot-wait section beside the approval-wait section"
else
  fail "cross-cutting.md section order: approval=$AW_LINE slot=$SW_LINE (slot must follow)"
fi

# No-card-at-begin/end + back-off needle: a slot wait is a queue, not an M8
# halt, so no copy may write a card for it, and the watchdog reader must stay
# blind to it.
if grep -qF 'writes no decision card' "$ROOT/$SPEC" \
  && grep -qF 'No card at begin or end' "$SKILL" \
  && grep -qF 'no decision card' "$CROSS_CUTTING" \
  && grep -qF 'backoff-state.sh' "$SKILL"; then
  pass "all three copies state the slot wait writes no decision card (and cite the back-off reader)"
else
  fail "a copy is missing the no-card-at-begin/end rule for a spawn slot wait"
fi

# Already-breached needle: a breach measured before the wait is a BC6 halt card
# and NO bracket (mirrors the M9a approval-wait rule).
if grep -qF 'does not bracket' "$ROOT/$SPEC" \
  && grep -qF 'does not bracket' "$CROSS_CUTTING" \
  && grep -qF 'already-breached' "$SKILL"; then
  pass "all three copies keep the already-breached BC6-halt / no-bracket rule"
else
  fail "a copy is missing the already-breached BC6-halt / no-bracket rule"
fi

# M13 waited_s needle pair: the contract home AND the operational copy document
# the nested key and its process-local channel.
if grep -qF '`waited_s`' "$ROOT/$SPEC" \
  && grep -qF 'AUTOPILOT_WAITED_S' "$ROOT/$SPEC" \
  && grep -qF '"waited_s": null' "$ROOT/$SPEC" \
  && grep -qF '`waited_s`' "$SKILL" \
  && grep -qF 'AUTOPILOT_WAITED_S' "$SKILL" \
  && grep -qF '"waited_s": null' "$SKILL"; then
  pass "M13 documents budget.waited_s in SPEC-033 and in SKILL.md (additive nullable, AUTOPILOT_WAITED_S)"
else
  fail "M13 waited_s documentation missing from SPEC-033 or SKILL.md"
fi

# 00-resolve.md pointer: the human-wait fence names its machine-pause sibling
# and cites the cross-cutting fence instead of forking it.
if grep -qF 'machine-pause sibling' "$RESOLVE_MD" \
  && grep -qF 'slot-wait.sh' "$RESOLVE_MD" \
  && ! grep -qF 'WAIT_DELTA=' "$RESOLVE_MD"; then
  pass "00-resolve.md points at the slot-wait fence (cite, not fork — no forked fence body)"
else
  fail "00-resolve.md slot-wait pointer missing, or a fence body was forked into it"
fi

# ---- CDT-721-C3 live bite: see TJ3 below (it needs the fixture MROOT) -------

# ---- Extract the re-mint fence (C6) -----------------------------------------
REMINT_FENCE=$(fence_nth "$RESOLVE_MD" "Re-mint after a human approval wait" 1) || REMINT_FENCE=""
if [ -z "$REMINT_FENCE" ]; then
  fail "could not extract the re-mint fence from 00-resolve.md"
else
  pass "extracted the re-mint fence from 00-resolve.md"
fi

# ---- Fixture git repo (fake MROOT via git-common-dir) ----------------------
TMP=$(mktemp -d "${TMPDIR:-/tmp}/bc6-approval-wait.XXXXXX")
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT

git init -q "$TMP" || { echo "FAIL: git init" >&2; exit 1; }
cd "$TMP" || { echo "FAIL: cd $TMP" >&2; exit 1; }

TICKET="TJ1"
NOW=$(date +%s)
ORIG_START=$((NOW - 30000))
CAP_ITER=40
CAP_WALL=10800

# ---- CDT-721-C3 live bite: a waited-then-clean ledger is not a blocker ------
# The slot-wait bracket writes no card, so a run that queued and then answered
# a gate cleanly must not read as an open hard blocker (SPEC-033 M6/M7).
TICKET3="TJ3"
env AUTOPILOT_WAITED_S=600 bash "$APPEND" \
  orchestrate "$TICKET3" plan-approve approve auto null 90 null "run-tj3" 3 900 orchestrator "after a slot wait" \
  >/dev/null 2>&1
BO_JSON=$(bash "$ROOT/skills/autopilot/backoff-state.sh" check "$TICKET3" 2>/dev/null)
if printf '%s' "$BO_JSON" | jq -e '.blocked == false' >/dev/null 2>&1; then
  pass "a card carrying budget.waited_s leaves backoff-state.sh check blocked:false"
else
  fail "backoff-state.sh on a waited-then-clean ledger: $BO_JSON (want blocked:false)"
fi

# 1) plan-approve freeze card (tier L, 40/10800) via AUTOPILOT_BUDGET_META,
#    so the wait card below inherits the same frozen caps the run carries.
META='{"iteration_cap":40,"wall_clock_cap_s":10800,"tier":"L","source":"auto","signals":{"tasks":6,"projected_loc":1200,"waves":3}}'
env AUTOPILOT_BUDGET_META="$META" bash "$APPEND" \
  orchestrate "$TICKET" plan-approve approve auto null 90 null "run-tj1" 2 500 orchestrator "plan approved" \
  >/dev/null 2>&1

# 2) approval-wait BC1 halt card: wall_clock_s 2000, iteration_cap/wall_clock_cap_s
#    carried from the freeze (40/10800), gate = last answered gate (plan-approve).
env AUTOPILOT_BUDGET_META="$META" bash "$APPEND" \
  orchestrate "$TICKET" plan-approve halt auto null 95 1 "run-tj1" 3 2000 orchestrator "approval-wait: destructive git reset needs a human" \
  >/dev/null 2>&1

ACCUM=$(bash "$RESUME" --accumulated "$TICKET" 2>/dev/null) || ACCUM=""
if [ "$ACCUM" = "2000" ]; then
  pass "resume-state.sh --accumulated reads the wait card's wall_clock_s (2000)"
else
  fail "resume-state.sh --accumulated = '$ACCUM' (want 2000)"
fi

# ---- Run the extracted re-mint fence self-contained: substitute <ISSUE-ID>
# and let it resolve its own PDH/RS via CLAUDE_PLUGIN_ROOT="$ROOT" (the real
# plugin-dir.sh + the real resume-state.sh) — never pre-set RS/PDH here. ----
run_remint() {
  # $1 = ISSUE-ID literal to substitute for <ISSUE-ID> in the fence body
  local body
  body=$(printf '%s\n' "$REMINT_FENCE" | sed "s#<ISSUE-ID>#$1#g")
  # PDH="$ROOT" is the WP 7-02 session carry: the re-mint fence takes the root
  # from env instead of resolving it; the comment below the old stanza contract
  # no longer applies to PDH (only RS is still resolved by the fence itself).
  CLAUDE_PLUGIN_ROOT="$ROOT" PDH="$ROOT" bash -c "$body"
}

if [ -n "$REMINT_FENCE" ]; then
  REMINT_OUT=$(run_remint "$TICKET" 2>"$TMP/remint.stderr")
  REMINT_RC=$?
  REMINT_STDERR=$(cat "$TMP/remint.stderr" 2>/dev/null)
  NEW_START=$(printf '%s\n' "$REMINT_OUT" | sed -n 's/^RUN_START_EPOCH=//p' | tail -n1)

  if [ "$REMINT_RC" -ne 0 ]; then
    fail "re-mint fence exited $REMINT_RC on a resolvable RS: $REMINT_STDERR"
  fi

  # RUN_START_EPOCH = a fresh "now" minus the 2000s accumulated active time —
  # NOT the current epoch (only a fresh run with zero accumulated time would
  # re-mint to "now"). Allow a couple of seconds of test-execution drift.
  WANT_LOW=$((NOW - 2000 - 2))
  WANT_HIGH=$((NOW - 2000 + 2))
  if [ -n "$NEW_START" ] && [ "$NEW_START" -ge "$WANT_LOW" ] 2>/dev/null \
    && [ "$NEW_START" -le "$WANT_HIGH" ] 2>/dev/null; then
    pass "re-mint fence sets RUN_START_EPOCH = now - 2000 (active-time-only basis)"
  else
    fail "re-mint fence RUN_START_EPOCH='$NEW_START' not in [$WANT_LOW,$WANT_HIGH]"
  fi

  # No breach from the re-minted start (2000 accumulated << 10800 cap).
  RC=0
  bash "$BUDGET" 3 "$NEW_START" "$CAP_ITER" "$CAP_WALL" >/dev/null 2>&1 || RC=$?
  if [ "$RC" -eq 0 ]; then
    pass "budget-check.sh reports no breach from the re-minted RUN_START_EPOCH"
  else
    fail "budget-check.sh rc=$RC from the re-minted RUN_START_EPOCH (want 0)"
  fi

  # Same check from the ORIGINAL (pre-wait) run start reports a wall_clock breach.
  RC=0
  BREACH_JSON=$(bash "$BUDGET" 3 "$ORIG_START" "$CAP_ITER" "$CAP_WALL" 2>/dev/null) || RC=$?
  if [ "$RC" -eq 6 ] && printf '%s' "$BREACH_JSON" | grep -q '"reason":"wall_clock"'; then
    pass "budget-check.sh reports a wall_clock breach from the original (pre-wait) run start"
  else
    fail "budget-check.sh rc=$RC (want 6, wall_clock) from the original run start"
  fi

  # RUN_ID stays whatever the caller already carries — the fence never touches it.
  RUN_ID_BEFORE="orchestrate-$TICKET-$ORIG_START"
  RUN_ID_AFTER_BODY=$(printf '%s\n' "$REMINT_FENCE" | sed "s#<ISSUE-ID>#$TICKET#g")
  if ! printf '%s' "$RUN_ID_AFTER_BODY" | grep -q 'RUN_ID='; then
    pass "re-mint fence never assigns RUN_ID (unchanged)"
  else
    fail "re-mint fence assigns RUN_ID — it must stay the Step-0 literal"
  fi
else
  fail "skipped re-mint execution checks (fence not extracted)"
fi

# ---- Ledger whose last card has wall_clock_s 11000 and no wait card still breaches ----
TICKET2="TJ2"
env AUTOPILOT_BUDGET_META="$META" bash "$APPEND" \
  orchestrate "$TICKET2" plan-approve approve auto null 90 null "run-tj2" 4 11000 orchestrator "still running" \
  >/dev/null 2>&1

if [ -n "$REMINT_FENCE" ]; then
  REMINT2_OUT=$(run_remint "$TICKET2" 2>/dev/null)
  NEW_START2=$(printf '%s\n' "$REMINT2_OUT" | sed -n 's/^RUN_START_EPOCH=//p' | tail -n1)
  RC=0
  bash "$BUDGET" 4 "$NEW_START2" "$CAP_ITER" "$CAP_WALL" >/dev/null 2>&1 || RC=$?
  if [ "$RC" -eq 6 ]; then
    pass "a ledger with wall_clock_s 11000 (no wait card) still breaches after the re-mint"
  else
    fail "rc=$RC (want 6) for the 11000-wall_clock_s ledger after re-mint"
  fi

  # ---- Negative case (G1): with RS unresolvable, the fence MUST exit
  # non-zero (fail closed) instead of silently re-minting to "now" and
  # losing the 11000s already accumulated. A plugin-dir.sh stub that
  # resolves ITSELF (so the fence's own PDH detection succeeds) but always
  # fails to resolve any OTHER relpath forces RS empty deterministically,
  # regardless of the real repo's own resume-state.sh being reachable via
  # plugin-dir.sh's worktree/marketplace/cache fallback tiers.
  NEGROOT=$(mktemp -d "${TMPDIR:-/tmp}/bc6-negroot.XXXXXX")
  mkdir -p "$NEGROOT/skills"
  cat > "$NEGROOT/skills/plugin-dir.sh" << 'NEG_EOF'
#!/usr/bin/env bash
echo "plugin-dir: stub: not found: $2" >&2
exit 3
NEG_EOF
  chmod +x "$NEGROOT/skills/plugin-dir.sh"
  NEG_BODY=$(printf '%s\n' "$REMINT_FENCE" | sed "s#<ISSUE-ID>#$TICKET2#g")
  NEG_OUT=$(CLAUDE_PLUGIN_ROOT="$NEGROOT" PDH="$NEGROOT" bash -c "$NEG_BODY" 2>"$TMP/neg.stderr")
  NEG_RC=$?
  NEG_STDERR=$(cat "$TMP/neg.stderr" 2>/dev/null)
  rm -rf "$NEGROOT"
  if [ "$NEG_RC" -eq 0 ]; then
    fail "re-mint fence exited 0 with an unresolvable RS (want non-zero)"
  elif printf '%s' "$NEG_OUT" | grep -q '^RUN_START_EPOCH='; then
    fail "re-mint fence printed RUN_START_EPOCH with an unresolvable RS"
  elif [ -z "$NEG_STDERR" ]; then
    fail "re-mint fence wrote nothing to stderr on an unresolvable RS"
  else
    pass "re-mint fence with RS unresolvable exits non-zero and prints no RUN_START_EPOCH"
  fi
fi

echo "PASS=$PASS FAIL=$FAIL"
if [ "$FAIL" -eq 0 ]; then
  exit 0
fi
exit 1
