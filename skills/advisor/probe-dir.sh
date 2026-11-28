#!/usr/bin/env bash
# probe-dir.sh — resolve a run's current probe-sequence dir (SPEC-039 M34,
# CDT-588).
#
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT. Deterministic bash+jq
# only: no spawn, no LLM, no network, no advisor invocation.
#
#   bash skills/advisor/probe-dir.sh resolve --run-id ID
#
# stdout: exactly one directory path. Resolution rule, in order:
#   1. runs/<run-id>/counters.json `.last_probe.dir`, when that directory
#      holds a spawn-request.json — the probe's own record of the newest
#      probe in the run;
#   2. the newest runs/<run-id>/<trigger>-<n>/ directory that holds a
#      spawn-request.json, ordered by n, then by the spawn request's `ts`,
#      then by name (state with no counters, e.g. a hand-built run dir);
#   3. the run dir itself — the pre-CDT-588 layout, so run state written
#      before the probe-sequence subkey stays readable.
#
# The per-run files stay at the run dir (counters.json — M26 caps;
# shadow.jsonl — M25; appeal.json, appeal-evidence/, static-check-receipts/).
# The probe's own files live in the resolved dir: spawn-request.json,
# gate-mode.json, ruling.json, status.json, advisor-object.json,
# class-verify.jsonl.
#
# State root: $ADVISOR_STATE_ROOT (default $MROOT/.claude/advisor/), the same
# channel ask.sh / gates.sh / appeal.sh read. Exit 64 on a usage error or an
# unsafe run-id.

if [ "${BASH_SOURCE[0]:-}" != "$0" ]; then
  echo "probe-dir.sh is a subprocess CLI — never source it (SPEC-039 M34)" >&2
  return 64 2>/dev/null || exit 64
fi

set -u

usage() {
  cat >&2 <<'EOF'
usage: probe-dir.sh resolve --run-id ID
EOF
  exit 64
}

die64() { echo "probe-dir.sh: $1" >&2; exit 64; }

# Run-id sanitization: empty, '/', or '..' can never reach the runs/ path
# (same rule as gates.sh).
check_run_id() { # check_run_id <run-id>
  case "$1" in
    ''|*..*|*/*) die64 "invalid run-id: empty, '/', or '..' not allowed" ;;
  esac
}

CMD="${1:-}"
[ -n "$CMD" ] || usage
shift
[ "$CMD" = "resolve" ] || usage

RUN_ID=""
while [ $# -gt 0 ]; do
  case "$1" in
    --run-id) [ $# -ge 2 ] || usage; RUN_ID="$2"; shift 2 ;;
    --run-id=*) RUN_ID="${1#*=}"; shift ;;
    *) usage ;;
  esac
done
[ -n "$RUN_ID" ] || usage
check_run_id "$RUN_ID"

# ---- state root (same pattern as ask.sh / gates.sh) --------------------------
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
ADVISOR_DIR="${ADVISOR_STATE_ROOT:-$MROOT/.claude/advisor}"
RUN_DIR="$ADVISOR_DIR/runs/$RUN_ID"

# A probe-sequence dir is <trigger>-<n> and must hold a spawn request.
is_seq_dir() { # is_seq_dir <name>
  case "$1" in
    a-[0-9]*|b-[0-9]*|c-[0-9]*|d-[0-9]*)
      case "${1#*-}" in
        ''|*[!0-9]*) return 1 ;;
      esac
      return 0 ;;
  esac
  return 1
}

has_request() { # has_request <dir>
  [ -n "$1" ] && [ -f "$1/spawn-request.json" ]
}

# Rule 3 baseline.
BEST="$RUN_DIR"
BEST_N=-1
BEST_TS=""

if [ -d "$RUN_DIR" ]; then
  # Rule 1: the probe's own record wins. `.last_probe.dir` is state, so the
  # name is re-validated before it touches a path.
  LD=$(jq -r '.last_probe.dir // empty' "$RUN_DIR/counters.json" 2>/dev/null)
  LD=${LD:-}
  if is_seq_dir "$LD" && has_request "$RUN_DIR/$LD"; then
    printf '%s\n' "$RUN_DIR/$LD"
    exit 0
  fi
  # Rule 2: newest sequence key — n, then the spawn request's ts, then name.
  BEST_NAME=""
  for d in "$RUN_DIR"/*/; do
    [ -d "$d" ] || continue
    name=${d%/}
    name=${name##*/}
    is_seq_dir "$name" || continue
    has_request "$d" || continue
    n=$((10#${name#*-}))
    ts=$(jq -r '.ts // empty' "$d/spawn-request.json" 2>/dev/null)
    ts=${ts:-}
    if [ "$n" -gt "$BEST_N" ]; then
      BEST_N=$n
    elif [ "$n" -lt "$BEST_N" ]; then
      continue
    elif [[ "$ts" > "$BEST_TS" ]]; then
      :
    elif [[ "$ts" == "$BEST_TS" && "$name" > "$BEST_NAME" ]]; then
      :
    else
      continue
    fi
    BEST="$d"; BEST_TS=$ts; BEST_NAME=$name
  done
fi

# Trim the trailing slash the glob carries.
printf '%s\n' "${BEST%/}"
exit 0
