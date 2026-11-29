#!/usr/bin/env bash
# assemble-evidence.sh — the canonical finalize-input assembly path (SPEC-013 CDT-606).
#
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
#
#   assemble-evidence.sh bank --output FILE --claim cN --out FILE [--salvage]
#   assemble-evidence.sh ndjson-append --pool FILE --bundles FILE --claim cN
#   assemble-evidence.sh blob-copy --bundles FILE --claim cN --judge FILE --out FILE [--claim-text STR]
#   assemble-evidence.sh verdict-check --bundles FILE --judge FILE [--judge FILE ...]
#
# bank          — extract the LAST full-line strict JSON object from a
#                 subagent output.json, validate the investigator shape, set
#                 claim_id, write atomically. --salvage tries documented
#                 closing suffixes for a truncated final message (the
#                 CDT-589/C603 class) before validating.
# ndjson-append — append every bundle of a banked file to a bundle pool as
#                 one validated JSON-object line each. A line that is not an
#                 object with the required string fields fails the WHOLE
#                 append (the all-bundles.jsonl bare-strings class, 68 records).
# blob-copy     — the reshape verb: pick the verdict's first evidence_blob
#                 that is a byte-exact substring of a raw_blob in the claim's
#                 pool (jq string index, codepoint semantics; byte-exact
#                 jq -j write — the `jq -r` trailing-newline class), emit the
#                 verdict record atomically.
# verdict-check — the pre-finalize assertion: every verdict evidence_blob is
#                 a substring of some raw_blob in its claim's pool. Prints a
#                 per-claim FAIL list, exit 1; clean, exit 0.
#
# Guarantees (all verbs): writes go to a temp file next to the target, then
# mv (atomic); a validation failure NEVER modifies the target; a write target
# that resolves to a file being read is refused (the redirect-empties-the-
# slurpfile class). bash/awk/jq/sed only — no interpreter invocation.
#
# Exit codes: 0 ok · 1 validation failure · 64 argv/unusable input/path collision.

set -euo pipefail

usage() {
  echo "usage: assemble-evidence.sh bank --output F --claim cN --out F [--salvage] | ndjson-append --pool F --bundles F --claim cN | blob-copy --bundles F --claim cN --judge F --out F [--claim-text S] | verdict-check --bundles F --judge F [--judge F ...]" >&2
  exit 64
}

need() { [ -n "${1:-}" ] || { echo "error: missing $2" >&2; usage; }; }

phys() {
  # Longest existing prefix via pwd -P, tail appended verbatim (compare only).
  local p="$1" tail="" out=""
  while [ "$p" != "/" ] && [ ! -d "$p" ]; do
    tail="/$(basename "$p")$tail"
    p=$(dirname "$p")
  done
  if out=$(CDPATH='' cd -- "$p" 2>/dev/null && pwd -P); then
    printf '%s%s\n' "$out" "$tail"
  else
    printf '%s\n' "$1"
  fi
}

atomic_write() {
  # atomic_write TMP TARGET — mv a completed temp file onto the target.
  mv -f "$1" "$2"
}

die1() { echo "error: $1" >&2; exit 1; }

# The investigator bundle shape shared by bank, ndjson-append, and pools.
validate_bundles_json() {
  jq -e '
    (.evidence_bundles | type == "array") and (.evidence_bundles | length > 0)
    and all(.evidence_bundles[];
      type == "object"
      and (.tool_use_id | type == "string") and (.tool_use_id | length > 0)
      and (.raw_blob | type == "string")
      and (.reproducible_command | type == "string")
      and (.file_line | type == "string"))
  ' "$1" >/dev/null 2>&1
}

extract_last_json() {
  # The investigator's final message lives in .output of a subagent
  # output.json; a plain text file (no .output key) is scanned as-is.
  # The LAST line that is a whole-line strict JSON object wins.
  jq -r '.output // .' "$1" 2>/dev/null \
    | awk '/^\{.*\}[[:space:]]*$/ {last=$0} END {if (last != "") print last}'
}

cmd_bank() {
  local OUT="" CLAIM="" TARGET="" SALVAGE=0 RAW TMP
  while [ $# -gt 0 ]; do
    case "$1" in
      --output) need "${2:-}" "--output"; OUT=$2; shift 2 ;;
      --claim) need "${2:-}" "--claim"; CLAIM=$2; shift 2 ;;
      --out) need "${2:-}" "--out"; TARGET=$2; shift 2 ;;
      --salvage) SALVAGE=1; shift ;;
      *) usage ;;
    esac
  done
  need "$OUT" "--output"; need "$CLAIM" "--claim"; need "$TARGET" "--out"
  [ -f "$OUT" ] || die1 "no such file: $OUT"
  [ "$(phys "$OUT")" != "$(phys "$TARGET")" ] || { echo "error: --out resolves to the file being read" >&2; exit 64; }
  command -v jq >/dev/null 2>&1 || die1 "jq required"

  TMP=$(mktemp "${TARGET}.tmp.XXXXXX")
  RAW=$(extract_last_json "$OUT")
  if [ -z "$RAW" ]; then
    rm -f "$TMP"
    die1 "no full-line strict JSON object in $OUT (truncated final message? --salvage needs at least a partial object line)"
  fi
  if ! printf '%s' "$RAW" | jq -e . >"$TMP" 2>/dev/null; then
    if [ "$SALVAGE" -eq 1 ]; then
      # Documented closing suffixes, tried in order (the truncated-tail
      # class: the message cut inside/after the last bundle object).
      local suf
      for suf in ']}' ']' '}}' '}]' '}}}' ']}]'; do
        if printf '%s%s' "$RAW" "$suf" | jq -e . >"$TMP" 2>/dev/null; then
          echo "model-map: salvage: closed truncated output with suffix '$suf'" >&2
          break
        fi
      done
      if ! jq -e . "$TMP" >/dev/null 2>&1; then
        rm -f "$TMP"; die1 "truncated JSON in $OUT: --salvage found no closing suffix"
      fi
    else
      rm -f "$TMP"; die1 "truncated JSON in $OUT (last-line object does not parse; retry with --salvage)"
    fi
  fi
  jq -c --arg cid "$CLAIM" '.claim_id = $cid' "$TMP" >"$TMP.set" 2>/dev/null || { rm -f "$TMP" "$TMP.set"; die1 "not a JSON object"; }
  if ! validate_bundles_json "$TMP.set"; then
    rm -f "$TMP" "$TMP.set"
    die1 "investigator shape invalid (need evidence_bundles[] with tool_use_id/raw_blob/reproducible_command/file_line strings)"
  fi
  mv -f "$TMP.set" "$TARGET"
  rm -f "$TMP"
  echo "banked claim=$CLAIM bundles=$(jq '.evidence_bundles | length' "$TARGET")"
}

cmd_ndjson_append() {
  local POOL="" BUNDLES="" CLAIM="" TMP N
  while [ $# -gt 0 ]; do
    case "$1" in
      --pool) need "${2:-}" "--pool"; POOL=$2; shift 2 ;;
      --bundles) need "${2:-}" "--bundles"; BUNDLES=$2; shift 2 ;;
      --claim) need "${2:-}" "--claim"; CLAIM=$2; shift 2 ;;
      *) usage ;;
    esac
  done
  need "$POOL" "--pool"; need "$BUNDLES" "--bundles"; need "$CLAIM" "--claim"
  [ -f "$BUNDLES" ] || die1 "no such file: $BUNDLES"
  command -v jq >/dev/null 2>&1 || die1 "jq required"
  validate_bundles_json "$BUNDLES" || die1 "bundles file fails the investigator shape (every appended line must be an object with the required fields)"

  TMP=$(mktemp "${POOL}.tmp.XXXXXX")
  if ! jq -c --arg cid "$CLAIM" '.evidence_bundles[] + {claim_id: $cid}' "$BUNDLES" >"$TMP" 2>/dev/null; then
    rm -f "$TMP"; die1 "append-line generation failed"
  fi
  # Re-validate every generated line: object, required string fields.
  while IFS= read -r line; do
    if ! printf '%s' "$line" | jq -e '
        type == "object"
        and (.tool_use_id | type == "string") and (.tool_use_id | length > 0)
        and (.raw_blob | type == "string")
        and (.reproducible_command | type == "string")
        and (.file_line | type == "string")
        and (.claim_id | type == "string")' >/dev/null 2>&1; then
      rm -f "$TMP"; die1 "generated line is not a valid bundle object — pool unchanged"
    fi
  done <"$TMP"
  N=$(wc -l <"$TMP")
  if [ -f "$POOL" ]; then
    cat "$POOL" "$TMP" >"$POOL.new" && mv -f "$POOL.new" "$POOL"
  else
    mv -f "$TMP" "$POOL"
    echo "ndjson-append: created $POOL lines=$N"
    return 0
  fi
  rm -f "$TMP"
  echo "ndjson-append: appended $N line(s) to $POOL"
}

pool_blob_hits() {
  # pool_blob_hits BUNDLES_FILE CLAIM BLOB_FILE — count raw_blobs containing
  # the blob (jq string index; codepoint semantics, byte-preserving read).
  jq -r --arg cid "$1" --rawfile b "$2" \
    '[.[] | select(.claim_id == $cid) | .raw_blob | select(type == "string") | index($b)]
     | map(select(. != null)) | length' "$3"
}

cmd_blob_copy() {
  local BUNDLES="" CLAIM="" JUDGE="" TARGET="" CLAIMTEXT="null" TMP BLOB TMPB HITS n j
  while [ $# -gt 0 ]; do
    case "$1" in
      --bundles) need "${2:-}" "--bundles"; BUNDLES=$2; shift 2 ;;
      --claim) need "${2:-}" "--claim"; CLAIM=$2; shift 2 ;;
      --judge) need "${2:-}" "--judge"; JUDGE=$2; shift 2 ;;
      --out) need "${2:-}" "--out"; TARGET=$2; shift 2 ;;
      --claim-text) need "${2:-}" "--claim-text"; CLAIMTEXT=$(jq -cn --arg s "$2" '$s'); shift 2 ;;
      *) usage ;;
    esac
  done
  need "$BUNDLES" "--bundles"; need "$CLAIM" "--claim"; need "$JUDGE" "--judge"; need "$TARGET" "--out"
  [ -f "$BUNDLES" ] && [ -f "$JUDGE" ] || { echo "error: missing file" >&2; exit 64; }
  [ "$(phys "$JUDGE")" != "$(phys "$TARGET")" ] && [ "$(phys "$BUNDLES")" != "$(phys "$TARGET")" ] \
    || { echo "error: --out resolves to a file being read" >&2; exit 64; }
  command -v jq >/dev/null 2>&1 || die1 "jq required"
  jq -e '.verdicts | type == "array"' "$JUDGE" >/dev/null 2>&1 || die1 "judge output has no verdicts[] array"

  n=$(jq '.verdicts[0].evidence_blobs | length' "$JUDGE" 2>/dev/null || echo 0)
  [ "$n" -ge 1 ] || die1 "verdicts[0] carries no evidence_blobs"
  j=0
  TMPB=$(mktemp "${TMPDIR:-/tmp}/ae-blob.XXXXXX")
  while [ "$j" -lt "$n" ]; do
    jq -j --argjson j "$j" '.verdicts[0].evidence_blobs[$j]' "$JUDGE" >"$TMPB"
    HITS=$(pool_blob_hits "$CLAIM" "$TMPB" "$BUNDLES")
    if [ "${HITS:-0}" -ge 1 ]; then
      TMP=$(mktemp "${TARGET}.tmp.XXXXXX")
      jq -cn --arg cid "$CLAIM" --slurpfile v "$JUDGE" --rawfile blob "$TMPB" \
        --argjson claim "$CLAIMTEXT" \
        '{claim: $claim, claim_id: $cid,
          verdict: $v[0].verdicts[0].verdict,
          confidence: $v[0].verdicts[0].confidence,
          rationale: $v[0].verdicts[0].rationale,
          evidence_blob: $blob}' >"$TMP"
      mv -f "$TMP" "$TARGET"
      rm -f "$TMPB"
      echo "blob-copy: claim=$CLAIM blob $j of $n admissible (hits=$HITS)"
      return 0
    fi
    j=$((j + 1))
  done
  rm -f "$TMPB"
  die1 "no evidence_blob of $JUDGE is a byte-exact substring of a raw_blob in the $CLAIM pool (tried $n)"
}

cmd_verdict_check() {
  local BUNDLES="" JUDGES=() TMPB TOTAL=0 BAD=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --bundles) need "${2:-}" "--bundles"; BUNDLES=$2; shift 2 ;;
      --judge) need "${2:-}" "--judge"; JUDGES+=("$2"); shift 2 ;;
      *) usage ;;
    esac
  done
  need "$BUNDLES" "--bundles"
  [ "${#JUDGES[@]}" -ge 1 ] || usage
  [ -f "$BUNDLES" ] || { echo "error: missing file" >&2; exit 64; }
  command -v jq >/dev/null 2>&1 || die1 "jq required"

  TMPB=$(mktemp "${TMPDIR:-/tmp}/ae-blob.XXXXXX")
  local jf nv j cid HITS
  for jf in "${JUDGES[@]}"; do
    [ -f "$jf" ] || { rm -f "$TMPB"; echo "error: missing judge file: $jf" >&2; exit 64; }
    jq -e '.verdicts | type == "array"' "$jf" >/dev/null 2>&1 || { rm -f "$TMPB"; die1 "judge output has no verdicts[]: $jf"; }
    cid=$(jq -r '.verdicts[0].claim_id // "unknown"' "$jf")
    nv=$(jq '[.verdicts[] | .evidence_blobs | length] | add // 0' "$jf")
    j=0
    # Per verdict blob: index over verdicts supports one-verdict judge files
    # (claim-atomic) and multi-verdict files alike.
    local vi nb
    vi=0
    while [ "$vi" -lt "$(jq '.verdicts | length' "$jf")" ]; do
      nb=$(jq --argjson vi "$vi" '.verdicts[$vi].evidence_blobs | length' "$jf")
      j=0
      while [ "$j" -lt "$nb" ]; do
        TOTAL=$((TOTAL + 1))
        jq -j --argjson vi "$vi" --argjson j "$j" '.verdicts[$vi].evidence_blobs[$j]' "$jf" >"$TMPB"
        HITS=$(pool_blob_hits "$(jq -r --argjson vi "$vi" '.verdicts[$vi].claim_id // "unknown"' "$jf")" "$TMPB" "$BUNDLES")
        if [ "${HITS:-0}" -lt 1 ]; then
          BAD=$((BAD + 1))
          echo "FAIL claim=$(jq -r --argjson vi "$vi" '.verdicts[$vi].claim_id // "unknown"' "$jf") verdict=$vi blob=$j :: $(head -c 60 "$TMPB" | tr '\n' ' ')..." >&2
        fi
        j=$((j + 1))
      done
      vi=$((vi + 1))
    done
  done
  rm -f "$TMPB"
  if [ "$BAD" -gt 0 ]; then
    echo "verdict-check: $BAD/$TOTAL blob(s) not byte-exact in their claim pool" >&2
    exit 1
  fi
  echo "verdict-check: $TOTAL blob(s) all byte-exact substrings of claim-pool raw_blobs"
}

[ -n "${1:-}" ] || usage
CMD=$1
shift || true
case "$CMD" in
  bank) cmd_bank "$@" ;;
  ndjson-append) cmd_ndjson_append "$@" ;;
  blob-copy) cmd_blob_copy "$@" ;;
  verdict-check) cmd_verdict_check "$@" ;;
  *) usage ;;
esac
exit 0
