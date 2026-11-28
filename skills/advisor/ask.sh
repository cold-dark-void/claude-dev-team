#!/usr/bin/env bash
# ask.sh — advisor two-phase spawn seam (SPEC-039 T6 / epic child CDT-556-C4).
#
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
#
# Bash cannot spawn agents. The orchestrator (or any caller) runs:
#
#   bash skills/advisor/ask.sh probe \
#     --trigger a|b|c|d --question TEXT [--evidence-dir PATH]
#     [--run-id ID] [--epic-id ID] [--bc N] [--model MODEL]
#
#   probe NEVER spawns an agent. On action=spawn the CALLER spawns the advisor
#   Agent natively and then runs finalize. On action=cache-hit the caller reads
#   the cached ruling and spawns nothing. On refuse/cap the caller stops.
#
#   bash skills/advisor/ask.sh finalize --run-id ID \
#     ( --ruling-file PATH | --timeout | --spawn-fail | --refuse )
#
# probe stdout: exactly one JSON object
#   {"action":"spawn|cache-hit|refuse|cap",
#    "model":<string|null>,"spawn_request_path":<string|null>,
#    "cached_ruling_path":<string|null>,"reason":<string|null>}
# exit: 0 on any emitted action; 64 on usage errors or a re-entrant probe
#       (lock already held).
#
# State (all under $MROOT/.claude/advisor/, gitignored):
#   lock                                  flock target — re-entrant probe = 64
#   runs/<run_id>/counters.json           per-run cap counters (M26) + last probe
#   runs/<run_id>/<trigger>-<n>/          ONE probe sequence — every probe of a
#                                         run allocates its own dir (a-1, c-1,
#                                         c-2 …) so a later probe can never see
#                                         an earlier trigger's ruling (CDT-588)
#     spawn-request.json                  written on spawn (probe)
#     gate-mode.json                      trigger (c): names the gate whose
#                                         vocabulary the ruling is validated
#                                         against (probe; gates.sh shadow
#                                         merges into it)
#     status.json                         finalize --timeout/--spawn-fail/--refuse
#     ruling.json                         finalize --ruling-file copy
#     advisor-object.json                 M30 audit artifact (card finalize)
#     class-verify.jsonl                  M40 precision log (trigger d)
#   cache/<question_hash>.json            cached ruling (written by finalize only)
#   epic/<epic_id>/counters.json          epic-level total (default limit 8, M26)
#
# Probe resolution: finalize is given --run-id only, so it resolves the run's
# CURRENT probe dir — counters.json `.last_probe.dir`, else the newest
# <trigger>-<n> dir holding a spawn request, else the run dir (the pre-CDT-588
# layout). skills/advisor/probe-dir.sh owns that rule; gates.sh reads the same
# one. A ruling file that lives in the run dir under a DIFFERENT probe
# sequence reads as absent (exit 64) — a stale ruling is never consumed.
#
# Ruling vocabulary (finalize): trigger a/b — M18 AGREE|CONTRADICT|INSUFFICIENT;
# trigger d — M39 auth-relevant|not-auth-relevant; trigger c — the gate-mode
# vocabulary for the gate recorded in the probe's gate-mode.json (appeal-c:
# M21 halt-stands|re-council), read from gates.sh. A trigger-(c) finalize with
# no gate-mode.json fails closed (64).
#
# Caps (M26): per-trigger reserves a=3, b=4, c=2, d=1; global per-run total 5;
# ADVISOR_MAX_CALLS only lowers the global 5 (integer >= 1, else ignored);
# retries count; dedupe by question hash; cache hits are free and never
# increment caps. Cap exhaustion -> action=cap, no spawn (the CALLER maps
# unavailable-under-autopilot to BC8, M27 — this CLI only reports).
#
# Question hash: sha256 of trigger + normalized question (whitespace
# collapsed) + evidence-dir content hash (sorted rel paths + file sha256s).
# Same inputs -> same hash -> cache-hit; a changed evidence dir is a new
# question. finalize --timeout/--spawn-fail/--refuse never write the cache —
# a timeout is not a partial ruling (SPEC-039 T6 Verify).
#
# Model resolution (SPEC-039 M36/T6/M37): --model wins over ADVISOR_MODEL, and
# either override wins over the Model map. An override enables the advisor even
# when no map layer carries `advisor`, and replaces the mapped choice loudly on
# stderr. A token MUST match [A-Za-z0-9._:+@~/-]+ (`null` / `--clear` reserved);
# an ambient ADVISOR_MODEL is validated even when a flag wins. Without an
# override: resolve-model.sh --mapped advisor first; unmapped -> action=refuse,
# reason "advisor not configured" — never a tier default. resolve-model.sh
# advisor (plain) runs only when mapped. A cache hit reports the model that
# produced the cached ruling, and the hash stays model-blind.
#
# Card writes (SPEC-039 M28/M29/M30, C4 seam + C8 integration): finalize is
# the only place decision cards are written. With --ruling-file plus the
# card-context flags (all five of --card-workflow --card-ticket --card-gate
# --card-iteration --card-run-start-epoch), finalize applies the M29 decision
# map and writes the advisor card via skills/autopilot/append-card.sh
# --advisor-json (actor advisor, decided_by auto, bump null, rationale
# `trigger=<t> ruling=<r> model=<m>`); the M30 advisor object is written to
# runs/<run_id>/<probe>/advisor-object.json and handed over as a file path. The card
# budget mirrors the run's freeze (M43): the latest non-advisor plan-approve
# card with non-null nested budget, copied verbatim into process-local
# AUTOPILOT_BUDGET_META with budget-check argc=4; absent a freeze, argc=2 and
# the nested keys stay null. A card write failure exits 64 BEFORE the ruling is
# cached, so a retry re-spawns
# instead of silently losing the card. Without card context, finalize records
# outcomes under the probe dir and the cache and writes no card. A
# trigger-d (class-verify) finalize applies the M40 demotion map instead of
# M29: not-auth-relevant at confidence >= 80 -> proceed/null; any other
# trigger-d outcome writes NO card (fail-closed to the council, M41), and
# every trigger-d ruling appends one row to
# runs/<run_id>/<probe>/class-verify.jsonl
# (the M40 precision-measurement log). The BC8
# unavailable card is written by the CALLER under autopilot (M27 — this seam
# only reports; see skills/autopilot/self-answer.md §3g).

set -u

usage() {
  cat >&2 <<'EOF'
usage: ask.sh probe --trigger a|b|c|d --question TEXT [--evidence-dir PATH]
                    [--run-id ID] [--epic-id ID] [--bc N] [--model MODEL]
       ask.sh finalize --run-id ID (--ruling-file PATH | --timeout | --spawn-fail | --refuse)
                       [--card-workflow W --card-ticket T --card-gate G
                        --card-iteration N --card-run-start-epoch E]
EOF
  exit 64
}

die64() { echo "ask.sh: $1" >&2; exit 64; }

# require_nnint <label> <value> — AC9 pattern check (non-negative integer, no
# leading zero except literal 0, at most 15 digits) before any arithmetic.
# Defined before arg parsing: the finalize flag validation calls it there.
require_nnint() {
  case "$2" in
    0) return 0 ;;
    [1-9]*) ;;
    *) die64 "finalize: $1 must be a non-negative integer" ;;
  esac
  case "$2" in
    *[!0-9]*) die64 "finalize: $1 must be a non-negative integer" ;;
  esac
  [ "${#2}" -le 15 ] || die64 "finalize: $1 must be a non-negative integer (at most 15 digits)"
}

# Whitespace trim helper (used by the model arms below).
trim() {
  local s=$1
  s="${s#"${s%%[![:space:]]*}"}"
  s="${s%"${s##*[![:space:]]}"}"
  printf '%s' "$s"
}

# A model token must survive shell and jq transport unchanged and must not be
# confusable with an "absent" sentinel (SPEC-039 M37). The allowlist rejects
# whitespace, control characters and shell metacharacters. It mirrors
# skills/advisor/parse-flags.sh on purpose: the seam refuses an ambient bad
# value as an outcome, the parser exits 64 on argv misuse, and these subprocess
# CLIs are never sourced, so there is no shared file.
valid_model() {
  case "$1" in
    ''|null|--clear) return 1 ;;
    *..*) return 1 ;;
    *[!A-Za-z0-9._:+@~/-]*) return 1 ;;
  esac
  return 0
}

CMD="${1:-}"
[ -n "$CMD" ] || usage
shift

# ---- PDH (SPEC-002 canonical stanza; later-fence wrapper variant) -----------
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"

# ---- state root -------------------------------------------------------------
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
# ADVISOR_STATE_ROOT reroutes the state root for tests (same pattern as
# INTERCOM_STATE_ROOT); production state lives under $MROOT/.claude/advisor/.
ADVISOR_DIR="${ADVISOR_STATE_ROOT:-$MROOT/.claude/advisor}"

# Sibling resolution (self-dir: the plugin ships skills/ as one dir — the same
# pattern appeal.sh uses).
SELF_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd) || SELF_DIR=""
PROBE_DIR_SH="${SELF_DIR:+$SELF_DIR/probe-dir.sh}"
GATES_SH="${SELF_DIR:+$SELF_DIR/gates.sh}"

# probe_dir_of <run-id> — the run's current probe-sequence dir (SPEC-039 M34,
# CDT-588). The rule lives in probe-dir.sh; when that sibling is not installed
# the answer is the pre-CDT-588 run dir, never a guess. (These subprocess CLIs
# are never sourced, so this 4-line wrapper is repeated, not shared.)
probe_dir_of() {
  local d=""
  if [ -n "$PROBE_DIR_SH" ] && [ -f "$PROBE_DIR_SH" ]; then
    d=$(bash "$PROBE_DIR_SH" resolve --run-id "$1" 2>/dev/null) || d=""
  fi
  if [ -n "$d" ]; then printf '%s' "$d"; return 0; fi
  printf '%s' "$ADVISOR_DIR/runs/$1"
}

TRIGGER="" QUESTION="" EVIDENCE_DIR="" RUN_ID="" EPIC_ID="" BC=""
MODEL_OVERRIDE="" MODEL_SEEN=0
RULING_FILE="" FIN_MODE=""
CARD_WORKFLOW="" CARD_TICKET="" CARD_GATE="" CARD_ITERATION="" CARD_RUN_START_EPOCH=""
case "$CMD" in
  probe)
    while [ $# -gt 0 ]; do
      case "$1" in
        --trigger) [ $# -ge 2 ] || usage; TRIGGER="$2"; shift 2 ;;
        --trigger=*) TRIGGER="${1#*=}"; shift ;;
        --question) [ $# -ge 2 ] || usage; QUESTION="$2"; shift 2 ;;
        --question=*) QUESTION="${1#*=}"; shift ;;
        --evidence-dir) [ $# -ge 2 ] || usage; EVIDENCE_DIR="$2"; shift 2 ;;
        --evidence-dir=*) EVIDENCE_DIR="${1#*=}"; shift ;;
        --run-id) [ $# -ge 2 ] || usage; RUN_ID="$2"; shift 2 ;;
        --run-id=*) RUN_ID="${1#*=}"; shift ;;
        --epic-id) [ $# -ge 2 ] || usage; EPIC_ID="$2"; shift 2 ;;
        --epic-id=*) EPIC_ID="${1#*=}"; shift ;;
        --bc) [ $# -ge 2 ] || usage; BC="$2"; shift 2 ;;
        --bc=*) BC="${1#*=}"; shift ;;
        --model) [ $# -ge 2 ] || usage; [ "$MODEL_SEEN" -eq 0 ] || die64 "probe: --model specified more than once"; MODEL_OVERRIDE="$2"; MODEL_SEEN=1; shift 2 ;;
        --model=*) [ "$MODEL_SEEN" -eq 0 ] || die64 "probe: --model specified more than once"; MODEL_OVERRIDE="${1#*=}"; MODEL_SEEN=1; shift ;;
        *) usage ;;
      esac
    done
    [ -n "$TRIGGER" ] || usage
    case "$TRIGGER" in a|b|c|d) ;; *) die64 "probe: --trigger must be a|b|c|d" ;; esac
    [ -n "$QUESTION" ] || usage
    if [ "$MODEL_SEEN" -eq 1 ]; then
      MODEL_OVERRIDE=$(trim "$MODEL_OVERRIDE")
      valid_model "$MODEL_OVERRIDE" || die64 "probe: --model '$MODEL_OVERRIDE' is not a valid model token [A-Za-z0-9._:+@~/-], and null / --clear are reserved"
    fi
    ;;
  finalize)
    while [ $# -gt 0 ]; do
      case "$1" in
        --run-id) [ $# -ge 2 ] || usage; RUN_ID="$2"; shift 2 ;;
        --run-id=*) RUN_ID="${1#*=}"; shift ;;
        --ruling-file) [ $# -ge 2 ] || usage; RULING_FILE="$2"; shift 2 ;;
        --ruling-file=*) RULING_FILE="${1#*=}"; shift ;;
        --timeout) FIN_MODE="timeout"; shift ;;
        --spawn-fail) FIN_MODE="spawn-fail"; shift ;;
        --refuse) FIN_MODE="refuse"; shift ;;
        --card-workflow) [ $# -ge 2 ] || usage; CARD_WORKFLOW="$2"; shift 2 ;;
        --card-workflow=*) CARD_WORKFLOW="${1#*=}"; shift ;;
        --card-ticket) [ $# -ge 2 ] || usage; CARD_TICKET="$2"; shift 2 ;;
        --card-ticket=*) CARD_TICKET="${1#*=}"; shift ;;
        --card-gate) [ $# -ge 2 ] || usage; CARD_GATE="$2"; shift 2 ;;
        --card-gate=*) CARD_GATE="${1#*=}"; shift ;;
        --card-iteration) [ $# -ge 2 ] || usage; CARD_ITERATION="$2"; shift 2 ;;
        --card-iteration=*) CARD_ITERATION="${1#*=}"; shift ;;
        --card-run-start-epoch) [ $# -ge 2 ] || usage; CARD_RUN_START_EPOCH="$2"; shift 2 ;;
        --card-run-start-epoch=*) CARD_RUN_START_EPOCH="${1#*=}"; shift ;;
        *) usage ;;
      esac
    done
    [ -n "$RUN_ID" ] || usage
    MODES=0
    [ -n "$RULING_FILE" ] && MODES=$((MODES + 1))
    [ -n "$FIN_MODE" ] && MODES=$((MODES + 1))
    [ "$MODES" -eq 1 ] || die64 "finalize: exactly one of --ruling-file | --timeout | --spawn-fail | --refuse"
    # Card context (CDT-565 / M28-M30): all five flags or none. Only a ruling
    # finalize writes a card; a status finalize (--timeout etc.) never does
    # (the CALLER maps unavailable-under-autopilot to BC8, M27).
    CARD_CTX=0
    for _cv in "$CARD_WORKFLOW" "$CARD_TICKET" "$CARD_GATE" "$CARD_ITERATION" "$CARD_RUN_START_EPOCH"; do
      [ -n "$_cv" ] && CARD_CTX=$((CARD_CTX + 1))
    done
    if [ "$CARD_CTX" -ne 0 ] && [ "$CARD_CTX" -ne 5 ]; then
      die64 "finalize: card writing requires all of --card-workflow --card-ticket --card-gate --card-iteration --card-run-start-epoch"
    fi
    if [ "$CARD_CTX" -eq 5 ] && [ -n "$FIN_MODE" ]; then
      die64 "finalize: card context applies only to --ruling-file finalize"
    fi
    if [ "$CARD_CTX" -eq 5 ]; then
      require_nnint "--card-iteration" "$CARD_ITERATION"
      require_nnint "--card-run-start-epoch" "$CARD_RUN_START_EPOCH"
    fi
    ;;
  *) usage ;;
esac

mkdir -m 700 -p "$ADVISOR_DIR" 2>/dev/null || mkdir -p "$ADVISOR_DIR"
touch "$ADVISOR_DIR/lock"

# ---- helpers ----------------------------------------------------------------

emit() { # emit <action> <model> <spawn_request_path> <cached_ruling_path> <reason>
  jq -cn --arg action "$1" --arg model "${2:-}" --arg srp "${3:-}" \
         --arg crp "${4:-}" --arg reason "${5:-}" \
    '{action:$action,
      model:(if $model=="" then null else $model end),
      spawn_request_path:(if $srp=="" then null else $srp end),
      cached_ruling_path:(if $crp=="" then null else $crp end),
      reason:(if $reason=="" then null else $reason end)}'
}

# normalized question: trim + collapse all whitespace runs to single spaces
norm_question() { printf '%s' "$1" | tr -s '[:space:]' ' ' | sed -e 's/^ //' -e 's/ $//'; }

# evidence content hash: sha256 over sorted "relpath sha256(file)" lines
evidence_hash() {
  local dir="$1"
  if [ -z "$dir" ] || [ ! -d "$dir" ]; then printf 'none' | sha256sum | cut -d" " -f1; return; fi
  ( cd "$dir" && find . -type f ! -name '.*' -print0 2>/dev/null | sort -z \
      | xargs -0 -r sha256sum ) | sha256sum | cut -d" " -f1
}

question_hash() { # question_hash <trigger> <question> <evidence_dir>
  local eh
  eh=$(evidence_hash "$3")
  printf '%s' "$1|$2|$eh" | sha256sum | cut -d" " -f1
}

json_get() { jq -r "$2 // empty" "$1" 2>/dev/null; }

# ---- finalize ---------------------------------------------------------------
if [ "$CMD" = "finalize" ]; then
  RUN_DIR="$ADVISOR_DIR/runs/$RUN_ID"
  # CDT-588 AC2: the run's CURRENT probe sequence, resolved from the run id —
  # the probe dir holds this probe's spawn request, ruling, and status.
  PROBE_DIR=$(probe_dir_of "$RUN_ID")
  if [ "$PROBE_DIR" = "$RUN_DIR" ]; then PROBE_LABEL="(run dir)"; else PROBE_LABEL="${PROBE_DIR##*/}"; fi
  SRP="$PROBE_DIR/spawn-request.json"
  [ -f "$SRP" ] || die64 "finalize: no spawn-request for run $RUN_ID (probe first)"
  HASH=$(json_get "$SRP" ".question_hash")
  [ -n "$HASH" ] || die64 "finalize: spawn-request missing question_hash"
  # The trigger decides the ruling vocabulary (M18 vs the CDT-589-C3 M39
  # class-verify vocab), so read it before validating the ruling.
  SRP_TRIGGER=$(json_get "$SRP" ".trigger"); SRP_TRIGGER=${SRP_TRIGGER:-}

  (
    exec 9>>"$ADVISOR_DIR/lock" || die64 "finalize: cannot open advisor lock"
    flock -w 10 9 || die64 "finalize: could not acquire advisor lock"
    if [ -n "$FIN_MODE" ]; then
      # --timeout/--spawn-fail/--refuse record status only; never the cache
      # (a timeout is not a partial ruling — SPEC-039 T6 Verify).
      jq -cn --arg s "$FIN_MODE" --arg ts "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
        '{status:$s, ts:$ts}' > "$PROBE_DIR/status.json"
      exit 0
    fi
    [ -f "$RULING_FILE" ] || die64 "finalize: ruling file not found: $RULING_FILE"
    # CDT-588 AC3: a ruling file that lives inside this run under a DIFFERENT
    # probe sequence is not this probe's ruling. XYZ-434 handed finalize the
    # trigger-(a) run-dir ruling.json on a trigger-(c) probe and the stale
    # ruling was consumed silently. It reads as absent: 64, nothing recorded.
    RULING_DIR=$(CDPATH= cd -- "$(dirname -- "$RULING_FILE")" 2>/dev/null && pwd -P) || RULING_DIR=""
    RUN_DIR_ABS=$(CDPATH= cd -- "$RUN_DIR" 2>/dev/null && pwd -P) || RUN_DIR_ABS=""
    PROBE_DIR_ABS=$(CDPATH= cd -- "$PROBE_DIR" 2>/dev/null && pwd -P) || PROBE_DIR_ABS="$PROBE_DIR"
    RULING_ABS="${RULING_DIR:+$RULING_DIR/$(basename -- "$RULING_FILE")}"
    if [ -n "$RULING_DIR" ] && [ -n "$RUN_DIR_ABS" ]; then
      case "$RULING_ABS" in
        "$RUN_DIR_ABS"/*)
          [ "$RULING_DIR" = "$PROBE_DIR_ABS" ] || die64 "finalize: ruling file '$RULING_FILE' is not from probe $PROBE_LABEL of run $RUN_ID (it lives in $RULING_DIR) — a ruling from another probe sequence is treated as absent (CDT-588)"
          ;;
      esac
    fi
    RULING=$(json_get "$RULING_FILE" ".ruling")
    case "$SRP_TRIGGER" in
      d)
        # M39 (CDT-589-C3): the class-verify vocabulary.
        case "$RULING" in
          auth-relevant|not-auth-relevant) ;;
          *) die64 "finalize: trigger-d ruling must be auth-relevant|not-auth-relevant (got '$RULING')" ;;
        esac ;;
      c)
        # CDT-588 AC1: the probe's gate mode decides the vocabulary. gates.sh
        # owns the table (M24/M21); this seam keeps no copy of the members.
        GATE_MODE="$PROBE_DIR/gate-mode.json"
        [ -f "$GATE_MODE" ] || die64 "finalize: trigger-c probe $PROBE_LABEL has no gate-mode.json — the ruling vocabulary is undetermined, so nothing is recorded (CDT-588)"
        GATE_ID=$(json_get "$GATE_MODE" ".gate"); GATE_ID=${GATE_ID:-}
        [ -n "$GATE_ID" ] || die64 "finalize: $GATE_MODE names no gate — the trigger-c ruling vocabulary is undetermined, so nothing is recorded (CDT-588)"
        VOCAB=""
        if [ -n "$GATES_SH" ] && [ -f "$GATES_SH" ]; then
          VOCAB=$(bash "$GATES_SH" vocab --bc "$GATE_ID" 2>/dev/null | jq -r '.vocabulary // [] | join("|")' 2>/dev/null)
        fi
        [ -n "$VOCAB" ] || die64 "finalize: no vocabulary for trigger-c gate '$GATE_ID' — nothing is recorded (SPEC-039 M24)"
        VOCAB_OK=0
        case "|$VOCAB|" in *"|$RULING|"*) VOCAB_OK=1 ;; esac
        [ "$VOCAB_OK" -eq 1 ] || die64 "finalize: trigger-c ruling for gate $GATE_ID must be $VOCAB (got '$RULING')" ;;
      *)
        case "$RULING" in
          AGREE|CONTRADICT|INSUFFICIENT) ;;
          *) die64 "finalize: ruling must be AGREE|CONTRADICT|INSUFFICIENT (got '$RULING')" ;;
        esac ;;
    esac
    CONF=$(json_get "$RULING_FILE" ".confidence")
    case "$CONF" in
      ''|*[!0-9]*) die64 "finalize: confidence must be an integer 0-100" ;;
    esac
    [ "$CONF" -ge 0 ] && [ "$CONF" -le 100 ] || die64 "finalize: confidence must be an integer 0-100"
    BAD=$(jq -r '[.evidence[]? | select((.locator // "") | test("^[^[:space:]]+:[0-9]+$") | not)] | length' "$RULING_FILE" 2>/dev/null)
    [ "$BAD" = "0" ] || die64 "finalize: evidence[].locator must be path:line (M18)"
    # M18: a ruling must carry at least one evidence item — .evidence[]? on a
    # missing/empty array would pass vacuously and cache an evidence-free ruling.
    NEV=$(jq -r '(.evidence // []) | length' "$RULING_FILE" 2>/dev/null)
    case "$NEV" in ''|*[!0-9]*|0) die64 "finalize: evidence[] must be a non-empty array (M18)" ;; esac
    # Provenance travels from the spawn request: the model that ran this ruling
    # and where that model came from (flag | env | model-map, SPEC-039 M37).
    SRP_MODEL=$(json_get "$SRP" ".model"); SRP_MODEL=${SRP_MODEL:-}
    SRP_SOURCE=$(json_get "$SRP" ".model_source"); SRP_SOURCE=${SRP_SOURCE:-model-map}
    CARD_DECISION=""
    if [ "$CARD_CTX" -eq 5 ]; then
      if [ "$SRP_TRIGGER" = "d" ]; then
        # M40 (CDT-589-C3): demotion card ONLY — not-auth-relevant at
        # confidence >= 80 maps to proceed/null. Every other trigger-d outcome
        # is fail-closed to the council (M41) and writes NO card.
        if [ "$RULING" = "not-auth-relevant" ] && [ "$CONF" -ge 80 ]; then
          CARD_DECISION="proceed"; CARD_BC="null"; CARD_CONF="$CONF"
        fi
      else
        # M29 decision map: AGREE + confidence >= 80 -> proceed/null; CONTRADICT
        # or INSUFFICIENT, or confidence < 80 regardless of ruling, -> halt/BC7.
        # M29 says the card confidence is the ruling's 0-100, but append-card
        # cross-field invariant (b) (SPEC-033 M13) hard-rejects a BC7 card with
        # confidence >= 80 — a high-confidence CONTRADICT/INSUFFICIENT (the C4
        # fixture itself rules CONTRADICT at 92) would be unwritable. Fail closed
        # to 0 there, the M14(b) CONTRADICTED->BC7->confidence-0 precedent.
        case "$RULING" in
          AGREE)
            if [ "$CONF" -ge 80 ]; then CARD_DECISION="proceed"; CARD_BC="null"; CARD_CONF="$CONF"
            else CARD_DECISION="halt"; CARD_BC="7"; CARD_CONF="$CONF"; fi ;;
          *)
            CARD_DECISION="halt"; CARD_BC="7"
            if [ "$CONF" -ge 80 ]; then CARD_CONF=0; else CARD_CONF="$CONF"; fi ;;
        esac
      fi
      if [ -n "$CARD_DECISION" ]; then
        # wall_clock_s measured at write time via budget-check.sh (the self-answer
        # §3f C5 discipline); a breach (6) is an outcome — only a validation
        # failure (64) aborts the card.
        # CDT-663 / SPEC-039 M43: freeze-aware, self-answer §3b Path 1 / Path 3.
        # The freeze is the LAST plan-approve card on this ticket whose nested
        # budget.{tier,source,signals} are non-null and whose actor is not
        # "advisor" (the guard keeps a prior advisor card from being the run's
        # freeze). A freeze copies its snapshot verbatim into process-local
        # AUTOPILOT_BUDGET_META and calls argc=4 with the copied caps — the caps
        # are never re-derived from env. No freeze: argc=2, no META, nested
        # keys null.
        BUDGET_CHECK=$(bash "$PDH/skills/plugin-dir.sh" file skills/autopilot/budget-check.sh)
        READ_CARDS=$(bash "$PDH/skills/plugin-dir.sh" file skills/autopilot/read-cards.sh)
        CARDS=$(bash "$READ_CARDS" "$CARD_TICKET" 2>/dev/null) || CARDS='[]'
        FR_META=$(printf '%s' "$CARDS" | jq -c '
          [.[] | select(.gate == "plan-approve"
                        and .budget.tier != null and .budget.source != null
                        and .budget.signals != null and .actor != "advisor")]
          | last
          | if . == null then empty
            else .budget | {iteration_cap, wall_clock_cap_s, tier, source, signals} end
        ' 2>/dev/null)
        FR_ITER=""
        FR_WALL=""
        if [ -n "$FR_META" ]; then
          FR_ITER=$(printf '%s' "$FR_META" | jq -r '.iteration_cap')
          FR_WALL=$(printf '%s' "$FR_META" | jq -r '.wall_clock_cap_s')
          # AC9: ledger-sourced caps are external input — validated by pattern
          # before they reach budget-check argv (a junk freeze is 64, no card).
          require_nnint "freeze iteration_cap" "$FR_ITER"
          require_nnint "freeze wall_clock_cap_s" "$FR_WALL"
        fi
        BC_RC=0
        if [ -n "$FR_META" ]; then
          BC_OUT=$(bash "$BUDGET_CHECK" "$CARD_ITERATION" "$CARD_RUN_START_EPOCH" "$FR_ITER" "$FR_WALL" 2>/dev/null)
        else
          BC_OUT=$(bash "$BUDGET_CHECK" "$CARD_ITERATION" "$CARD_RUN_START_EPOCH" 2>/dev/null)
        fi
        BC_RC=$?
        # CDT-568 fix: $? after `!` is always 0 - capture the raw rc instead.
        if [ "$BC_RC" != 0 ] && [ "$BC_RC" != 6 ]; then
          die64 "finalize: budget-check.sh failed (rc $BC_RC) — no decision card written"
        fi
        WALL_CLOCK_S=$(printf '%s' "$BC_OUT" | jq -r '.wall_clock_s')
        # The advisor object rides on disk (M30: argv/file-path only, never
        # embedded in shell interpolation) and stays as the run's audit artifact.
        ADVISOR_OBJ="$PROBE_DIR/advisor-object.json"
        jq -cn --slurpfile r "$RULING_FILE" \
          --arg model "$SRP_MODEL" --arg qhash "$HASH" --arg trigger "$SRP_TRIGGER" \
          '{ruling: $r[0].ruling,
            corrected_claim: ($r[0].corrected_claim // null),
            evidence: ($r[0].evidence),
            model: $model,
            evidence_over_memory: (if ($r[0] | has("evidence_over_memory")) and ($r[0].evidence_over_memory | type == "boolean") then $r[0].evidence_over_memory else true end),
            question_hash: $qhash,
            trigger: $trigger,
            cache_hit: false,
            timeout: false,
            marker: null}' > "$ADVISOR_OBJ" \
          || die64 "finalize: cannot write the advisor object to $ADVISOR_OBJ"
        RATIONALE="trigger=$SRP_TRIGGER ruling=$RULING model=$SRP_MODEL"
        APPEND_CARD=$(bash "$PDH/skills/plugin-dir.sh" file skills/autopilot/append-card.sh)
        # META is process-local on the writer invocation (never exported, M43).
        if [ -n "$FR_META" ]; then
          AUTOPILOT_BUDGET_META="$FR_META" bash "$APPEND_CARD" \
            "$CARD_WORKFLOW" "$CARD_TICKET" "$CARD_GATE" \
            "$CARD_DECISION" auto null "$CARD_CONF" "$CARD_BC" "$RUN_ID" \
            "$CARD_ITERATION" "$WALL_CLOCK_S" advisor "$RATIONALE" \
            --advisor-json "$ADVISOR_OBJ" \
            || die64 "finalize: append-card.sh rejected the decision card — ruling not cached"
        else
          env -u AUTOPILOT_BUDGET_META bash "$APPEND_CARD" \
            "$CARD_WORKFLOW" "$CARD_TICKET" "$CARD_GATE" \
            "$CARD_DECISION" auto null "$CARD_CONF" "$CARD_BC" "$RUN_ID" \
            "$CARD_ITERATION" "$WALL_CLOCK_S" advisor "$RATIONALE" \
            --advisor-json "$ADVISOR_OBJ" \
            || die64 "finalize: append-card.sh rejected the decision card — ruling not cached"
        fi
      fi
    fi
    if [ "$SRP_TRIGGER" = "d" ]; then
      # M40: precision-measurement log — one row per trigger-d ruling. The
      # decision is the 6c outcome (demote iff not-auth-relevant at
      # confidence >= 80), independent of whether a card context was passed.
      if [ "$RULING" = "not-auth-relevant" ] && [ "$CONF" -ge 80 ]; then CV_DECISION="demote"; else CV_DECISION="council"; fi
      jq -cn --arg decision "$CV_DECISION" --arg ruling "$RULING" --argjson conf "$CONF" \
        --arg model "$SRP_MODEL" --arg ticket "${CARD_TICKET:-}" \
        --arg ts "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
        '{class:"class-verify", decision:$decision, ruling:$ruling, confidence:$conf,
          model:$model, ticket:(if $ticket == "" then null else $ticket end), ts:$ts}' \
        >> "$PROBE_DIR/class-verify.jsonl" \
        || die64 "finalize: cannot append the class-verify log row"
    fi
    jq -cn --arg hash "$HASH" --arg run_id "$RUN_ID" --arg ts "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
        --arg model "$SRP_MODEL" --arg msrc "$SRP_SOURCE" \
        --slurpfile ruling "$RULING_FILE" \
      '{question_hash:$hash, run_id:$run_id, ts:$ts, ruling:$ruling[0],
        model:$model, model_source:$msrc}' \
      > "$ADVISOR_DIR/cache/$HASH.json"
    # The ruling copy stays with the probe it belongs to (CDT-588 AC2). A
    # ruling handed in from this very probe dir is already in place — `cp` of
    # a file onto itself is an error, so it is skipped, not swallowed.
    if [ "$RULING_ABS" != "$PROBE_DIR_ABS/ruling.json" ]; then
      cp "$RULING_FILE" "$PROBE_DIR/ruling.json" \
        || die64 "finalize: cannot record the ruling in $PROBE_DIR"
    fi
    jq -cn --arg s "ruled" --arg ts "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
      '{status:$s, ts:$ts}' > "$PROBE_DIR/status.json"  ) || exit $?
  exit 0
fi

# ---- probe ------------------------------------------------------------------

# Re-entrant probe: the advisor lock is already held -> 64 (T6). The fd is
# held for the probe's lifetime, so a concurrent probe fails to acquire.
exec 9>>"$ADVISOR_DIR/lock" || die64 "probe: cannot open advisor lock"
flock -n 9 || die64 "probe: advisor lock held — probe already in progress"

# Model resolution (M36/T6/M37): explicit override first, then the Model map.
# --model wins over ADVISOR_MODEL; either override skips the mapped probe and
# enables the advisor even when no map layer carries `advisor`. An ambient
# ADVISOR_MODEL is validated even when a flag wins, so a malformed env value is
# never a silent fallback for the next run.
ENV_MODEL=""
if [ -n "${ADVISOR_MODEL:-}" ]; then
  ENV_MODEL=$(trim "${ADVISOR_MODEL}")
  if ! valid_model "$ENV_MODEL"; then
    emit refuse "" "" "" "advisor model invalid"
    exit 0
  fi
fi
MODEL=""
MODEL_SOURCE="model-map"
if [ "$MODEL_SEEN" -eq 1 ]; then
  MODEL="$MODEL_OVERRIDE"
  MODEL_SOURCE="flag"
elif [ -n "$ENV_MODEL" ]; then
  MODEL="$ENV_MODEL"
  MODEL_SOURCE="env"
else
  RESOLVE=$(bash "$PDH/skills/plugin-dir.sh" file skills/model-map/resolve-model.sh)
  if [ "$(bash "$RESOLVE" --mapped advisor)" != "mapped" ]; then
    emit refuse "" "" "" "advisor not configured"
    exit 0
  fi
  MODEL=$(bash "$RESOLVE" advisor)
fi
# An override replaces the operator's `/setup models` choice, and the resolver's
# own adversarial-role warning is unreachable on this leg — say it out loud.
if [ "$MODEL_SOURCE" != "model-map" ]; then
  RESOLVE="${RESOLVE:-$(bash "$PDH/skills/plugin-dir.sh" file skills/model-map/resolve-model.sh)}"
  if [ "$(bash "$RESOLVE" --mapped advisor)" = "mapped" ]; then
    echo "advisor: model override '$MODEL' (source=$MODEL_SOURCE) replaces the Model map choice" >&2
  fi
fi

HASH=$(question_hash "$TRIGGER" "$(norm_question "$QUESTION")" "$EVIDENCE_DIR")

mkdir -p "$ADVISOR_DIR/cache" "$ADVISOR_DIR/runs"

# Cache: same question hash -> free ruling, no spawn, no cap increment (M26).
CACHED="$ADVISOR_DIR/cache/$HASH.json"
if [ -f "$CACHED" ]; then
  # The key is model-blind (M26 dedupe), so report the model that actually
  # ruled rather than the one this run asked for (M37 provenance). A pre-M37
  # cache entry carries no model and falls back to the requested one.
  CACHED_MODEL=$(json_get "$CACHED" ".model"); CACHED_MODEL=${CACHED_MODEL:-$MODEL}
  emit cache-hit "$CACHED_MODEL" "" "$CACHED" ""
  exit 0
fi

RUN_ID="${RUN_ID:-advisor-$(date -u +%Y%m%dT%H%M%SZ)-$HASH}"
RUN_DIR="$ADVISOR_DIR/runs/$RUN_ID"
mkdir -p "$RUN_DIR"

# Caps (M26): per-trigger reserves (a)=3 (b)=4 (c)=2 (d)=1; global per-run 5;
# ADVISOR_MAX_CALLS only lowers the global (integer >= 1, else ignored).
GLOBAL_LIMIT=5
case "${ADVISOR_MAX_CALLS:-}" in
  ''|*[!0-9]*) : ;;
  *) [ "${ADVISOR_MAX_CALLS}" -ge 1 ] && [ "${ADVISOR_MAX_CALLS}" -lt "$GLOBAL_LIMIT" ] && GLOBAL_LIMIT="${ADVISOR_MAX_CALLS}" ;;
esac
case "$TRIGGER" in a) RESERVE=3 ;; b) RESERVE=4 ;; c) RESERVE=2 ;; d) RESERVE=1 ;; esac

COUNTERS="$RUN_DIR/counters.json"
[ -f "$COUNTERS" ] || echo '{"a":0,"b":0,"c":0,"d":0,"total":0}' > "$COUNTERS"
CNT_A=$(json_get "$COUNTERS" ".a"); CNT_A=${CNT_A:-0}
CNT_B=$(json_get "$COUNTERS" ".b"); CNT_B=${CNT_B:-0}
CNT_C=$(json_get "$COUNTERS" ".c"); CNT_C=${CNT_C:-0}
CNT_D=$(json_get "$COUNTERS" ".d"); CNT_D=${CNT_D:-0}
CNT_T=$(json_get "$COUNTERS" ".total"); CNT_T=${CNT_T:-0}

cap_reason=""
case "$TRIGGER" in
  a) [ "$CNT_A" -ge "$RESERVE" ] && cap_reason="trigger a reserve exhausted (3)" ;;
  b) [ "$CNT_B" -ge "$RESERVE" ] && cap_reason="trigger b reserve exhausted (4)" ;;
  c) [ "$CNT_C" -ge "$RESERVE" ] && cap_reason="trigger c reserve exhausted (2)" ;;
  d) [ "$CNT_D" -ge "$RESERVE" ] && cap_reason="trigger d reserve exhausted (1)" ;;
esac
if [ -z "$cap_reason" ] && [ "$CNT_T" -ge "$GLOBAL_LIMIT" ]; then
  cap_reason="global per-run cap exhausted ($GLOBAL_LIMIT)"
fi

# Epic-level total (M26): default limit 8, stored under
# .claude/advisor/epic/<epic_id>/counters.json.
if [ -z "$cap_reason" ] && [ -n "$EPIC_ID" ]; then
  EPIC_DIR="$ADVISOR_DIR/epic/$EPIC_ID"
  mkdir -p "$EPIC_DIR"
  EPIC_COUNTERS="$EPIC_DIR/counters.json"
  [ -f "$EPIC_COUNTERS" ] || echo '{"total":0}' > "$EPIC_COUNTERS"
  EPIC_CNT=$(json_get "$EPIC_COUNTERS" ".total"); EPIC_CNT=${EPIC_CNT:-0}
  if [ "$EPIC_CNT" -ge 8 ]; then
    cap_reason="epic total cap exhausted (8)"
  else
    jq --argjson v "$((EPIC_CNT + 1))" '.total = $v' "$EPIC_COUNTERS" > "$EPIC_COUNTERS.tmp" \
      && mv "$EPIC_COUNTERS.tmp" "$EPIC_COUNTERS"
  fi
fi

if [ -n "$cap_reason" ]; then
  emit cap "" "" "" "$cap_reason"
  exit 0
fi

# Increment (retries count; cache hits never reach here). M26: only the
# current trigger's counter and the run total bump — every other reserve
# stays at its counted value. CDT-588 AC2: the bumped counter is also this
# probe's sequence key, so a probe allocates runs/<run-id>/<trigger>-<n>/ and
# a later probe can never read an earlier trigger's ruling. counters.json
# stays at the run dir — the M26 caps are per-run, unchanged.
case "$TRIGGER" in
  a) CNT_SELF=$CNT_A ;;
  b) CNT_SELF=$CNT_B ;;
  c) CNT_SELF=$CNT_C ;;
  d) CNT_SELF=$CNT_D ;;
esac
PROBE_SEQ="$TRIGGER-$((CNT_SELF + 1))"
PROBE_DIR="$RUN_DIR/$PROBE_SEQ"
mkdir -p "$PROBE_DIR" || die64 "probe: cannot create the probe dir $PROBE_DIR"
jq --arg key "$TRIGGER" --argjson v "$((CNT_SELF + 1))" --argjson t "$((CNT_T + 1))" \
   --arg seq "$PROBE_SEQ" \
   '.[$key] = $v | .total = $t
    | .last_probe = {trigger: $key, n: $v, dir: $seq}' \
   "$COUNTERS" > "$COUNTERS.tmp" \
  && mv "$COUNTERS.tmp" "$COUNTERS"

# Spawn request for the CALLER to act on — probe itself never spawns.
SRP="$PROBE_DIR/spawn-request.json"
jq -cn --arg run_id "$RUN_ID" --arg trigger "$TRIGGER" --arg question "$QUESTION" \
       --arg hash "$HASH" --arg model "$MODEL" --arg msrc "$MODEL_SOURCE" \
       --arg evidence "${EVIDENCE_DIR:-}" \
       --arg bc "${BC:-}" --arg seq "$PROBE_SEQ" --arg ts "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  '{run_id:$run_id, trigger:$trigger, question:$question, question_hash:$hash,
    model:$model, model_source:$msrc,
    evidence_dir:(if $evidence=="" then null else $evidence end),
    bc:(if $bc=="" then null else $bc end), probe:$seq, ts:$ts, status:"awaiting-spawn"}' > "$SRP"

# Trigger (c) records the gate whose vocabulary the ruling is validated
# against (CDT-588 AC1). The council-residue appeal is the trigger-(c) gate
# (M20/M21); gates.sh owns the id set and the vocabulary table, and
# `gates.sh shadow` merges into this file without losing the gate key.
if [ "$TRIGGER" = "c" ]; then
  jq -cn --arg gate "appeal-c" --arg seq "$PROBE_SEQ" \
         --arg ts "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    '{gate:$gate, probe:$seq, written_by:"probe", ts:$ts}' > "$PROBE_DIR/gate-mode.json" \
    || die64 "probe: cannot record the appeal gate for probe $PROBE_SEQ"
fi

emit spawn "$MODEL" "$SRP" "" ""
exit 0
