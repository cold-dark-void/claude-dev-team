#!/usr/bin/env bash
#
# autopilot/append-card.sh — SPEC-033 AC6/M13 decision-card writer.
#
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
#
# Usage:
#   append-card.sh <workflow> <ticket_id> <gate> <decision> <decided_by> \
#                  <bump|null> <confidence> <blocking_condition|null> \
#                  <run_id> <iteration> <wall_clock_s> <actor> <rationale> \
#                  [<max_loc|null> | <council_tier|null> <grading_reason|null> \
#                   [<max_loc|null>]] [--advisor-json PATH] [--correction-seq N]
#
# Appends ONE JSONL decision card to $MROOT/.claude/autopilot/<ticket_id>.jsonl
# with the M13-frozen key order:
#   { schema_version, type, ts, run_id, workflow, ticket_id, gate, decision,
#     decided_by, bump, confidence, blocking_condition, council_tier,
#     grading_reason, max_loc, rationale, budget, actor, advisor,
#     correction_seq }
#   budget = { iteration, iteration_cap, wall_clock_s, wall_clock_cap_s,
#              tier, source, signals, waited_s }
#
# CDT-126: council_tier / grading_reason are additive + nullable, so argc 13 is
# still legal and means both are null (schema_version stays 1).
# CDT-223: max_loc is additive + nullable in the same envelope (18 keys).
# CDT-224: nested budget.{tier,source,signals} additive + nullable (still 18
# top-level keys). Snapshot via process-local AUTOPILOT_BUDGET_META; MUST NOT
# export META; MUST NOT write AUTOPILOT_*_CAP.
# CDT-721-C3: nested budget.waited_s additive + nullable, in frozen order after
# signals (SPEC-033 M9a spawn-slot-wait exclusion). Snapshot via process-local
# AUTOPILOT_WAITED_S, the same pattern as META: unset/empty -> JSON null, set ->
# require_nnint before any use. schema_version stays 1; argc and the 19
# top-level keys are unchanged.
# CDT-565: optional flag --advisor-json PATH (SPEC-039 M30) appends the
# additive nullable top-level key `advisor` (object or null) as the 19th key,
# after actor. schema_version stays 1; argc 13-16 is unchanged. The flag
# takes a FILE PATH — the ruling object travels on disk, never inside argv
# or shell interpolation (untrusted-input rule). Flag absent or an empty
# file → advisor: null. A present, non-empty file must parse as exactly one
# JSON object with the M30 shape (ruling AGREE|CONTRADICT|INSUFFICIENT|null —
# or, when the object's trigger is d (CDT-589-C3), auth-relevant|
# not-auth-relevant|null; or, when the object's trigger is a
# (CDT-589-C5), the M24 bc1-mis-fire vocabulary halt-stands|mis-fire is
# additionally accepted; corrected_claim string|null, evidence array of
# {cmd,exit,sha256,locator} objects, model string, evidence_over_memory
# boolean, question_hash string, trigger a|b|c|d, cache_hit boolean, timeout
# boolean, marker string|null) —
# any other shape is a hard 64 with no ledger line.
# CDT-871: `decision: rework` is legal on EVERY gate (SPEC-056 ### CDT-871 AC4).
# CDT-812 added the verdict for the ship gate's render review behind a
# ship-choice-only guard; the Chief's Answer box is the second caller and rules
# a rework at the gate the halt asked at. Key order, argc, schema_version 1, and
# every other invariant — the gate enum, the link law, the numeric patterns —
# are unchanged.
# CDT-815: decided_by gains the additive third value `operator`
# (auto|user|operator) — the answer arrived as a chiefd correction from an
# operator. Key order, argc, every cross-field invariant, and schema_version 1
# are unchanged; `actor` is recorded verbatim as given.
# CDT-854: optional flag --correction-seq N (SPEC-044 ### CDT-854 AC1) appends
# the additive nullable top-level key `correction_seq` as the 20th key, after
# advisor. N is the journal seq of the `agent.steer` intent row that carries
# the operator correction this card answers — the ONLY link that makes an
# operator/actor card stand, and chiefd is the reader that checks it. A card
# with `decided_by: operator` or `actor: claude-opus-driver` and no flag is a
# hard 64 with no ledger line: a run cannot write its own operator ruling.
# The flag on a card that carries neither stamp is a hard 64 too — it is the
# operator link, and an auto/user card has none to name. An empty value is a
# 64 in both argv forms (`--correction-seq ""` and `--correction-seq=`).
# Every other card writes `correction_seq: null`. schema_version stays 1;
# argc and the positional shape are unchanged.
# Argc is 13 (all optionals null) | 14 (max_loc, council pair null) |
# 15 (council pair, max_loc null) | 16 (council pair + max_loc).
# Any other argc → 64. Council_tier without grading_reason is not a valid shape.
# AC9: every numeric card argument (confidence, blocking_condition, iteration,
# wall_clock_s) and env cap (AUTOPILOT_ITERATION_CAP, AUTOPILOT_WALLCLOCK_CAP,
# read only when AUTOPILOT_BUDGET_META is unset) is validated BY PATTERN —
# non-negative integer, at most 15 digits, no leading zero — before any
# arithmetic compare. The env caps are external input, not orchestrator-
# constructed, so they get the same treatment as any other untrusted arg.
#
# DELIBERATE INVERSION of metrics/emit-outcome.sh best-effort semantics:
# this writer HARD-FAILS (exit 64) on EVERY failure mode — malformed args,
# invalid enum/range, cross-field-invariant violation, control chars in
# rationale or grading_reason, a free-text field over 1000 characters, jq
# absent, mkdir/write failure. It NEVER exits 0 on failure.
# The decision-card audit trail must be trustworthy; a silently-dropped card
# is worse than a loud abort.
#
# Exit codes:
#   0   success (one card appended)
#  64   ANY failure (usage / validation / jq absent / mkdir / write)

set -euo pipefail
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.

USAGE='Usage: append-card.sh <workflow> <ticket_id> <gate> <decision> <decided_by> <bump|null> <confidence> <blocking_condition|null> <run_id> <iteration> <wall_clock_s> <actor> <rationale> [<max_loc|null> | <council_tier|null> <grading_reason|null> [<max_loc|null>]] [--advisor-json PATH] [--correction-seq N]'

die() {
  echo "error: $1" >&2
  echo "$USAGE" >&2
  exit 64
}

# ---- Optional flags: --advisor-json PATH / --correction-seq N ----------------
# Pre-scanned out of argv so the frozen 13/14/15/16 positional shape is
# unchanged. File-path only for the advisor object: it is read from disk, never
# embedded in argv (untrusted-input rule). --correction-seq (CDT-854) is a
# journal seq — a plain integer, validated by pattern below before any use.
ADVISOR_JSON_PATH=""
CORRECTION_SEQ=""
_ADV_ARGS=()
while [ $# -gt 0 ]; do
  case "$1" in
    --advisor-json)
      [ $# -ge 2 ] || die "--advisor-json requires a path argument"
      case "${2:-}" in
        --*) die "--advisor-json requires a path argument (got flag-like token '$2')" ;;
      esac
      [ -z "$ADVISOR_JSON_PATH" ] || die "--advisor-json specified more than once"
      ADVISOR_JSON_PATH="$2"
      shift 2 ;;
    --advisor-json=*)
      [ -z "$ADVISOR_JSON_PATH" ] || die "--advisor-json specified more than once"
      ADVISOR_JSON_PATH="${1#*=}"
      [ -n "$ADVISOR_JSON_PATH" ] || die "--advisor-json requires a non-empty path"
      shift ;;
    --correction-seq)
      [ $# -ge 2 ] || die "--correction-seq requires a seq argument"
      case "${2:-}" in
        --*) die "--correction-seq requires a seq argument (got flag-like token '$2')" ;;
      esac
      [ -n "${2:-}" ] || die "--correction-seq requires a non-empty seq"
      [ -z "$CORRECTION_SEQ" ] || die "--correction-seq specified more than once"
      CORRECTION_SEQ="$2"
      shift 2 ;;
    --correction-seq=*)
      [ -z "$CORRECTION_SEQ" ] || die "--correction-seq specified more than once"
      CORRECTION_SEQ="${1#*=}"
      [ -n "$CORRECTION_SEQ" ] || die "--correction-seq requires a non-empty seq"
      shift ;;
    *) _ADV_ARGS+=("$1"); shift ;;
  esac
done
if [ "${#_ADV_ARGS[@]}" -gt 0 ]; then
  set -- "${_ADV_ARGS[@]}"
else
  set --
fi

# ---- Usage ------------------------------------------------------------------
# 13: all optionals null · 14: max_loc, council pair null
# 15: council pair, max_loc null · 16: council pair + max_loc
case $# in
  13|14|15|16) ;;
  *) die "append-card.sh requires 13, 14, 15, or 16 arguments (got $#)" ;;
esac

WORKFLOW="$1"
TICKET_ID="$2"
GATE="$3"
DECISION="$4"
DECIDED_BY="$5"
BUMP="$6"
CONFIDENCE="$7"
BLOCKING_CONDITION="$8"
RUN_ID="$9"
ITERATION="${10}"
WALL_CLOCK_S="${11}"
ACTOR="${12}"
RATIONALE="${13}"
COUNCIL_TIER=null
GRADING_REASON=null
MAX_LOC=null
if [ $# -ge 15 ]; then
  COUNCIL_TIER="${14}"
  GRADING_REASON="${15}"
fi
if [ $# -eq 14 ]; then
  MAX_LOC="${14}"
elif [ $# -eq 16 ]; then
  MAX_LOC="${16}"
fi

# ---- Required non-empty string fields ---------------------------------------
[ -z "$TICKET_ID" ] && die "ticket_id must not be empty"
# Path-safety: ticket_id is concatenated into card_file below. Match the repo
# convention (skills/ci-watch/sidecar.sh:38, skills/worktree-lib.sh:184) — no
# dots, no slashes — so a value like "../../tmp/evil" cannot escape .claude/autopilot/.
case "$TICKET_ID" in *[!A-Za-z0-9_-]*) die "ticket_id must match ^[A-Za-z0-9_-]+$" ;; esac
[ -z "$RUN_ID" ]    && die "run_id must not be empty"
[ -z "$ACTOR" ]     && die "actor must not be empty"

# ---- Enum guards (5) --------------------------------------------------------
case "$WORKFLOW" in
  orchestrate|kickoff|epic) ;;
  *) die "invalid workflow '$WORKFLOW' (expected orchestrate|kickoff|epic)" ;;
esac

case "$GATE" in
  scope-confirm|plan-approve|ship-choice) ;;
  *) die "invalid gate '$GATE' (expected scope-confirm|plan-approve|ship-choice)" ;;
esac

case "$DECISION" in
  proceed|approve|pr|merge|reroute-epic|halt) ;;
  # CDT-812: ship-choice gains the additive value `rework` — a driver render
  # review (or any operator review at the ship gate) that orders another pass
  # without the run ending: the loop returns to the IC, and a later card
  # supersedes it. Not terminal; halt stays terminal.
  # CDT-871: the verdict is legal on every gate. The Chief's Answer box records
  # a rework ruling at the gate the halt asked at (SPEC-056 ### CDT-871 AC4),
  # and the order means the same thing at scope-confirm and plan-approve:
  # another pass, nothing ended. The gate enum above stays closed.
  rework) ;;
  *) die "invalid decision '$DECISION' (expected proceed|approve|pr|merge|reroute-epic|halt|rework)" ;;
esac

# CDT-815: `operator` = the answer arrived as a chiefd correction from an
# operator (not the session's own user). M13 owns the semantics; the M14 stamp
# still keys on auto alone.
case "$DECIDED_BY" in
  auto|user|operator) ;;
  *) die "invalid decided_by '$DECIDED_BY' (expected auto|user|operator)" ;;
esac

case "$BUMP" in
  patch|minor|major|master|null) ;;
  *) die "invalid bump '$BUMP' (expected patch|minor|major|master|null)" ;;
esac

# council_tier vocabulary is SPEC-013's (Council tiering), not this spec's (M13/N4).
case "$COUNCIL_TIER" in
  skip|light|full|null) ;;
  *) die "invalid council_tier '$COUNCIL_TIER' (expected skip|light|full|null)" ;;
esac

# ---- Numeric-range guards ---------------------------------------------------
# AC9: every numeric card argument is validated BY PATTERN before any
# arithmetic (-gt/-lt/-ge) ever touches it. A pattern that requires the WHOLE
# arg to match a bounded shape can never hand `[ -gt/-lt/-ge ]` a value long
# enough to overflow bash's signed-integer arithmetic (which otherwise fails
# open: `[: N: integer expected` is a nonzero `[` status that a `&&`-guarded
# `die` silently skips, and jq happily writes an oversized number to the
# card — the exact gap AC9 closes).

# require_nnint <name> <value> — non-negative integer, no leading zero
# (except the literal "0"), at most 15 digits (AC9: canonical, exact in jq).
require_nnint() {
  local name="$1" val="$2"
  case "$val" in
    0) return 0 ;;
    [1-9]*) ;;
    *) die "$name '$val' must be a non-negative integer" ;;
  esac
  case "$val" in
    *[!0-9]*) die "$name '$val' must be a non-negative integer" ;;
  esac
  [ "${#val}" -le 15 ] || die "$name '$val' must be a non-negative integer (at most 15 digits)"
}

# confidence: integer 0..100, no leading zero (0-9 | 10-99 | 100 only).
case "$CONFIDENCE" in
  [0-9]|[1-9][0-9]|100) ;;
  *) die "confidence '$CONFIDENCE' must be an integer 0..100" ;;
esac

# blocking_condition: literal null or a single digit 1..8.
if [ "$BLOCKING_CONDITION" != "null" ]; then
  case "$BLOCKING_CONDITION" in
    [1-8]) ;;
    *) die "blocking_condition '$BLOCKING_CONDITION' must be null or 1..8" ;;
  esac
fi

# iteration / wall_clock_s: non-negative integers, at most 15 digits.
require_nnint iteration "$ITERATION"
require_nnint wall_clock_s "$WALL_CLOCK_S"

# max_loc: null | unbound | ^[1-9][0-9]*$  (JSON null / string / number)
# Legal on every gate (unlike council_tier). 0 / leading-zero / junk → 64.
case "$MAX_LOC" in
  null|unbound) ;;
  ''|*[!0-9]*|0*) die "invalid max_loc '$MAX_LOC' (expected null|unbound|^[1-9][0-9]*$)" ;;
esac

# correction_seq (CDT-854): a journal seq — positive integer, no leading zero,
# at most 15 digits (AC9 pattern law: validated before it reaches jq --argjson).
# Journal seqs start at 1, so 0 is not a seq.
CORRECTION_SEQ_JSON=null
if [ -n "$CORRECTION_SEQ" ]; then
  require_nnint correction_seq "$CORRECTION_SEQ"
  [ "$CORRECTION_SEQ" != "0" ] || die "correction_seq '$CORRECTION_SEQ' must be a journal seq (>= 1)"
  CORRECTION_SEQ_JSON="$CORRECTION_SEQ"
fi

# ---- advisor object (CDT-565 / SPEC-039 M30) --------------------------------
# Flag absent or an EMPTY file → JSON null (additive nullable: argc 13-16
# callers keep writing advisor: null). A present, non-empty file must parse
# as exactly one JSON object with the M30 shape; anything else is a hard 64
# before any ledger write (this writer never exits 0 on failure).
ADVISOR_JSON=null
if [ -n "$ADVISOR_JSON_PATH" ]; then
  [ -r "$ADVISOR_JSON_PATH" ] || die "cannot read --advisor-json file: $ADVISOR_JSON_PATH"
  if [ -s "$ADVISOR_JSON_PATH" ]; then
    if ! ADVISOR_JSON=$(jq -s -ce '
      (if length != 1 then error("expected exactly one JSON value") else .[0] end)
      | select(
          type == "object"
          and has("ruling")
          and ((.trigger == "d" and (.ruling == null or .ruling == "auth-relevant"
                    or .ruling == "not-auth-relevant"))
               or (.trigger == "a" and (.ruling == null or .ruling == "AGREE"
                    or .ruling == "CONTRADICT" or .ruling == "INSUFFICIENT"
                    or .ruling == "halt-stands" or .ruling == "mis-fire"))
               or ((.trigger == "b" or .trigger == "c") and (.ruling == null
                    or .ruling == "AGREE" or .ruling == "CONTRADICT"
                    or .ruling == "INSUFFICIENT"))
               or .trigger == null)
          and has("corrected_claim")
          and (.corrected_claim == null or (.corrected_claim | type == "string"))
          and has("evidence") and (.evidence | type == "array")
          and (.evidence | all(.[];
                (type == "object")
                and has("cmd") and (.cmd | type == "string")
                and has("exit") and (.exit | type == "number")
                and has("sha256") and (.sha256 | type == "string")
                and has("locator") and (.locator | type == "string")))
          and has("model") and (.model == null or (.model | type == "string"))
          and has("evidence_over_memory") and (.evidence_over_memory | type == "boolean")
          and has("question_hash") and (.question_hash | type == "string")
          and has("trigger") and (.trigger == "a" or .trigger == "b"
               or .trigger == "c" or .trigger == "d")
          and has("cache_hit") and (.cache_hit | type == "boolean")
          and has("timeout") and (.timeout | type == "boolean")
          and has("marker") and (.marker == null or (.marker | type == "string"))
        )
    ' "$ADVISOR_JSON_PATH" 2>/dev/null) || [ -z "$ADVISOR_JSON" ]; then
      die "--advisor-json file is not a valid M30 advisor object: $ADVISOR_JSON_PATH"
    fi
  fi
fi

# ---- Cross-field invariants (M13) -------------------------------------------
# (a) bump non-null ONLY on a ship-choice card.
if [ "$BUMP" != "null" ] && [ "$GATE" != "ship-choice" ]; then
  die "bump '$BUMP' requires gate=ship-choice (got '$GATE')"
fi
# (b) blocking_condition=7 (BC7) requires confidence below the threshold (<80).
if [ "$BLOCKING_CONDITION" = "7" ] && [ "$CONFIDENCE" -ge 80 ]; then
  die "blocking_condition=7 requires confidence < 80 (got $CONFIDENCE)"
fi
# (c) council_tier / grading_reason non-null ONLY on a ship-choice card (CDT-126).
# Deliberately weaker than M13's prose rule, which scopes them to the M14 council
# card (ship-choice card #2) alone. Cards #1 and #2 share gate/run_id/decided_by
# and M13 defines no write-time discriminator, so a stricter writer check would
# have to invent one (N4). The narrower rule is enforced by the caller —
# skills/autopilot/ship-gate-council.md §6, which passes null/null on card #1.
if { [ "$COUNCIL_TIER" != "null" ] || [ "$GRADING_REASON" != "null" ]; } \
   && [ "$GATE" != "ship-choice" ]; then
  die "council_tier/grading_reason require gate=ship-choice (got '$GATE')"
fi
# (d) CDT-854 / SPEC-044 ### CDT-854 AC1: an operator ruling carries its link.
# `decided_by: operator` and `actor: claude-opus-driver` are the operator's
# stamps — a run that writes one is writing its own ruling — so the writer
# refuses the pair without --correction-seq, the journal seq of the
# agent.steer intent row that carries the operator's correction. chiefd is the
# reader that proves the link; the writer only refuses to mint an unlinked one.
if [ -z "$CORRECTION_SEQ" ]; then
  if [ "$DECIDED_BY" = "operator" ]; then
    die "decided_by 'operator' requires --correction-seq N (the agent.steer intent row that carries the operator correction)"
  fi
  if [ "$ACTOR" = "claude-opus-driver" ]; then
    die "actor 'claude-opus-driver' requires --correction-seq N (the agent.steer intent row that carries the operator correction)"
  fi
fi
# (e) CDT-854 review 3: the flag is the operator link, so it belongs to an
# operator card and to nothing else. A card the run answers for itself has no
# link to name — carrying one would plant a fake link the reader cannot tell
# from a real ruling.
if [ -n "$CORRECTION_SEQ" ] && [ "$DECIDED_BY" != "operator" ] \
   && [ "$ACTOR" != "claude-opus-driver" ]; then
  die "--correction-seq is the operator link: it requires decided_by 'operator' or actor 'claude-opus-driver' (got decided_by '$DECIDED_BY', actor '$ACTOR')"
fi

# ---- rationale control-char guard -------------------------------------------
# Reject any newline / control character (secret-scrubbing is the caller's job).
# NOTE: a piped `grep '[[:cntrl:]]'` can't catch newlines (grep splits input on
# them, so an embedded \n is never seen as line content). Bash's [[ =~ ]] tests
# the whole string — newlines included — so it catches \n as well as \t etc.
if [[ "$RATIONALE" =~ [[:cntrl:]] ]]; then
  die "rationale must not contain newlines or control characters"
fi
# grading_reason carries the same one-line + redaction obligation as rationale (M13).
if [[ "$GRADING_REASON" =~ [[:cntrl:]] ]]; then
  die "grading_reason must not contain newlines or control characters"
fi
# 1000 characters, not bytes. Longer free text makes the JSON line a multi-write
# append. Reject; do not truncate.
[ "${#RATIONALE}" -le 1000 ] || die "rationale exceeds 1000 characters"
[ "${#GRADING_REASON}" -le 1000 ] || die "grading_reason exceeds 1000 characters"

# ---- jq guard (HARD FAIL — divergence from emit-outcome.sh) ------------------
if ! command -v jq >/dev/null 2>&1; then
  die "jq not found; cannot write decision card"
fi

# ---- resolve_mroot (copied from metrics/emit-outcome.sh) --------------------
resolve_mroot() {
  local _gc
  if _gc=$(git rev-parse --git-common-dir 2>/dev/null); then
    MROOT=$(cd "$(dirname "$_gc")" && pwd)
  else
    MROOT=$(pwd)
  fi
}

# Literal "null" → JSON null; else JSON-encode as string via jq.
json_str_or_null() {
  if [ "$1" = "null" ]; then
    printf '%s' 'null'
  else
    jq -cn --arg v "$1" '$v'
  fi
}

# max_loc: JSON null, string "unbound", or a JSON number.
json_max_loc() {
  case "$1" in
    null) printf '%s' 'null' ;;
    unbound) printf '%s' '"unbound"' ;;
    *) printf '%s' "$1" ;;
  esac
}

# ---- Writer-derived fields --------------------------------------------------
# CDT-224 / M9b: AUTOPILOT_BUDGET_META (compact JSON) is process-local only.
# MUST NOT export it. MUST NOT write AUTOPILOT_ITERATION_CAP / AUTOPILOT_WALLCLOCK_CAP.
# Set → numeric caps + nested keys verbatim (do not also apply AUTOPILOT_*_CAP).
# Unset → nested JSON null; numerics from env-or-default as today.
# Malformed META → 64.
if [ -n "${AUTOPILOT_BUDGET_META:-}" ]; then
  if ! parsed=$(printf '%s' "$AUTOPILOT_BUDGET_META" | jq -ce '
    select(
      type == "object"
      and has("iteration_cap") and has("wall_clock_cap_s")
      and has("tier") and has("source") and has("signals")
      and (.iteration_cap | type == "number" and . == floor and . >= 0)
      and (.wall_clock_cap_s | type == "number" and . == floor and . >= 0)
      and (.tier == null or .tier == "S" or .tier == "M" or .tier == "L")
      and (.source == null or .source == "auto" or .source == "env"
           or .source == "default" or .source == "mixed")
      and (
        .signals == null
        or (
          (.signals | type) == "object"
          and (.signals | has("tasks") and has("projected_loc") and has("waves"))
        )
      )
    )
  ' 2>/dev/null); then
    die "malformed AUTOPILOT_BUDGET_META"
  fi
  ITERATION_CAP=$(printf '%s' "$parsed" | jq -c '.iteration_cap')
  WALL_CLOCK_CAP_S=$(printf '%s' "$parsed" | jq -c '.wall_clock_cap_s')
  BUDGET_TIER_JSON=$(printf '%s' "$parsed" | jq -c '.tier')
  BUDGET_SOURCE_JSON=$(printf '%s' "$parsed" | jq -c '.source')
  BUDGET_SIGNALS_JSON=$(printf '%s' "$parsed" | jq -c '.signals')
else
  # AC9: the env caps are external input (set by whatever invoked this run,
  # not orchestrator-constructed), so validate each one the moment it is
  # read, before it reaches jq --argjson.
  ITERATION_CAP=${AUTOPILOT_ITERATION_CAP:-25}
  if [ -n "${AUTOPILOT_ITERATION_CAP:-}" ]; then
    require_nnint AUTOPILOT_ITERATION_CAP "$ITERATION_CAP"
  fi
  WALL_CLOCK_CAP_S=${AUTOPILOT_WALLCLOCK_CAP:-2700}
  if [ -n "${AUTOPILOT_WALLCLOCK_CAP:-}" ]; then
    require_nnint AUTOPILOT_WALLCLOCK_CAP "$WALL_CLOCK_CAP_S"
  fi
  BUDGET_TIER_JSON=null
  BUDGET_SOURCE_JSON=null
  BUDGET_SIGNALS_JSON=null
fi
ts=$(date -u +%Y-%m-%dT%H:%M:%SZ)

# CDT-721-C3 / M9a: AUTOPILOT_WAITED_S (cumulative excluded spawn-slot-wait
# seconds) is process-local only — MUST NOT be exported. Unset/empty -> JSON
# null (additive nullable: every pre-amendment caller keeps writing
# waited_s: null). Set -> validated by pattern (AC9) before it reaches jq
# --argjson, then emitted verbatim.
BUDGET_WAITED_S_JSON=null
if [ -n "${AUTOPILOT_WAITED_S:-}" ]; then
  require_nnint AUTOPILOT_WAITED_S "$AUTOPILOT_WAITED_S"
  BUDGET_WAITED_S_JSON="$AUTOPILOT_WAITED_S"
fi

bump_json=$(json_str_or_null "$BUMP")
council_tier_json=$(json_str_or_null "$COUNCIL_TIER")
grading_reason_json=$(json_str_or_null "$GRADING_REASON")
max_loc_json=$(json_max_loc "$MAX_LOC")

# ---- Emit (HARD FAIL on mkdir/jq/write) -------------------------------------
resolve_mroot

autopilot_dir="$MROOT/.claude/autopilot"
card_file="$autopilot_dir/$TICKET_ID.jsonl"

if ! mkdir -p "$autopilot_dir" 2>/dev/null; then
  die "cannot create $autopilot_dir"
fi

# Build the card in one variable, then one printf >> . PIPE_BUF atomicity is a
# pipe guarantee, not a regular-file O_APPEND guarantee, so this writer does
# not claim it. rationale and grading_reason are capped so the line stays one
# write. No flock.
if ! card_line=$(jq -cn \
  --argjson schema_version 1 \
  --arg ts "$ts" \
  --arg run_id "$RUN_ID" \
  --arg workflow "$WORKFLOW" \
  --arg ticket_id "$TICKET_ID" \
  --arg gate "$GATE" \
  --arg decision "$DECISION" \
  --arg decided_by "$DECIDED_BY" \
  --argjson bump "$bump_json" \
  --argjson confidence "$CONFIDENCE" \
  --argjson blocking_condition "$BLOCKING_CONDITION" \
  --argjson council_tier "$council_tier_json" \
  --argjson grading_reason "$grading_reason_json" \
  --argjson max_loc "$max_loc_json" \
  --arg rationale "$RATIONALE" \
  --argjson iteration "$ITERATION" \
  --argjson iteration_cap "$ITERATION_CAP" \
  --argjson wall_clock_s "$WALL_CLOCK_S" \
  --argjson wall_clock_cap_s "$WALL_CLOCK_CAP_S" \
  --argjson budget_tier "$BUDGET_TIER_JSON" \
  --argjson budget_source "$BUDGET_SOURCE_JSON" \
  --argjson budget_signals "$BUDGET_SIGNALS_JSON" \
  --argjson budget_waited_s "$BUDGET_WAITED_S_JSON" \
  --arg actor "$ACTOR" \
  --argjson advisor "$ADVISOR_JSON" \
  --argjson correction_seq "$CORRECTION_SEQ_JSON" \
  '{
    schema_version: $schema_version,
    type: "autopilot_decision",
    ts: $ts,
    run_id: $run_id,
    workflow: $workflow,
    ticket_id: $ticket_id,
    gate: $gate,
    decision: $decision,
    decided_by: $decided_by,
    bump: $bump,
    confidence: $confidence,
    blocking_condition: $blocking_condition,
    council_tier: $council_tier,
    grading_reason: $grading_reason,
    max_loc: $max_loc,
    rationale: $rationale,
    budget: {
      iteration: $iteration,
      iteration_cap: $iteration_cap,
      wall_clock_s: $wall_clock_s,
      wall_clock_cap_s: $wall_clock_cap_s,
      tier: $budget_tier,
      source: $budget_source,
      signals: $budget_signals,
      waited_s: $budget_waited_s
    },
    actor: $actor,
    advisor: $advisor,
    correction_seq: $correction_seq
  }' 2>/dev/null); then
  die "cannot write decision card to $card_file"
fi
if ! printf '%s\n' "$card_line" >> "$card_file"; then
  die "cannot write decision card to $card_file"
fi

exit 0
