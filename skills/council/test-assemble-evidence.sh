#!/usr/bin/env bash
#
# test-assemble-evidence.sh — SPEC-013 CDT-606 bite-tests for assemble-evidence.sh
#
# Machine-check: bash skills/council/test-assemble-evidence.sh  (exit 0)
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
#
# One fixture per named historical failure (CDT-589 walk, C603 wave):
# jq -r trailing newline · redirect-onto-read-file · bare-strings append ·
# head -1 blob truncation · --argfile removal (jq 1.8.2) · codepoint/byte
# length · truncated final message.

set -u

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
AE="$SCRIPT_DIR/assemble-evidence.sh"
. "$SCRIPT_DIR/../lib/portable.sh"   # portable_sha256: the BSD lane has shasum, not sha256sum (CDT-284)

PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); echo "PASS: $1"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }

TMP=$(mktemp -d "${TMPDIR:-/tmp}/ae-test.XXXXXX")
TMP=$(cd "$TMP" && pwd -P)   # macOS TMPDIR carries a trailing slash; keep one spelling for every compare
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT

run() {
  RC=0
  : >"$TMP/out"
  : >"$TMP/err"
  bash "$AE" "$@" >"$TMP/out" 2>"$TMP/err" || RC=$?
}

# ---- fixtures ---------------------------------------------------------------
mk_bundle() {
  # mk_bundle TOOL RAW — one bundle object, fixed command/file_line.
  jq -cn --arg t "$1" --arg r "$2" \
    '{tool_use_id:$t, raw_blob:$r, reproducible_command:"printf hi", file_line:"f.sh:1"}'
}

mk_banks() {
  # mk_banks FILE BLOB — banks file (claim set later by bank verb)
  jq -cn --argjson b "$1" '{claim_id:"cX", evidence_bundles:[$b]}'
}

B1=$(mk_bundle "inv-c0-paranoid-ic-1" "line-one
line-two
line-three")
BANK=$(mk_banks "$B1")

# banks output.json wrapper (subagent output.json shape: .output carries
# prose + the final single-line JSON). jq builds the wrapper so escaping of
# the embedded raw_blob newlines is mechanical, not hand-written.
wrap() {
  # wrap PATH MODE TEXT — MODE: pre | post | raw
  case "$2" in
    pre) jq -cn --arg o "prose
$3
trailing prose" '{output:$o}' >"$1" ;;
    post) jq -cn --arg o "$3
after-prose" '{output:$o}' >"$1" ;;
    raw) jq -cn --arg o "$3" '{output:$o}' >"$1" ;;
  esac
}

wrap "$TMP/output-ok.json" pre "$BANK"

# ---- bank -------------------------------------------------------------------
run bank --output "$TMP/output-ok.json" --claim c0 --out "$TMP/banks.json"
[ "$RC" -eq 0 ] && pass bank-happy || fail "bank-happy rc=$RC err=$(cat "$TMP/err")"
[ "$(jq -r '.claim_id' "$TMP/banks.json" 2>/dev/null)" = "c0" ] \
  && pass bank-claim-set || fail "bank-claim-set"

# prose AFTER the JSON line: the last full-line JSON object wins
wrap "$TMP/output-after.json" post "$BANK"
run bank --output "$TMP/output-after.json" --claim c1 --out "$TMP/banks1.json"
[ "$RC" -eq 0 ] && pass bank-prose-after || fail "bank-prose-after rc=$RC"

# truncated final message (the C603 class): cut the closing `]}`
TRUNC=${BANK%??}   # cut the closing `]}` — ${var%??}, not `head -c -2` (BSD head rejects a negative byte count)
wrap "$TMP/output-trunc.json" raw "$TRUNC"
run bank --output "$TMP/output-trunc.json" --claim c2 --out "$TMP/banks2.json"
[ "$RC" -eq 1 ] && [ ! -f "$TMP/banks2.json" ] \
  && pass bank-truncated-refuses || fail "bank-truncated-refuses rc=$RC out-exists=$([ -f "$TMP/banks2.json" ] && echo yes)"
run bank --output "$TMP/output-trunc.json" --claim c2 --out "$TMP/banks2.json" --salvage
[ "$RC" -eq 0 ] && jq -e '.evidence_bundles|length==1' "$TMP/banks2.json" >/dev/null 2>&1 \
  && pass bank-salvage-recovers || fail "bank-salvage-recovers rc=$RC err=$(cat "$TMP/err")"

# schema violation: evidence_bundles not an array — target must stay untouched
printf 'PRE-EXISTING' >"$TMP/banks3.json"
BAD=$(jq -cn '{claim_id:"c0", evidence_bundles:"x"}')
wrap "$TMP/output-bad.json" raw "$BAD"
run bank --output "$TMP/output-bad.json" --claim c0 --out "$TMP/banks3.json"
[ "$RC" -eq 1 ] && [ "$(cat "$TMP/banks3.json")" = "PRE-EXISTING" ] \
  && pass bank-schema-fail-atomic || fail "bank-schema-fail-atomic rc=$RC content=$(cat "$TMP/banks3.json")"

# missing required bundle field (file_line dropped)
MISS=$(jq -cn --argjson b "$B1" '{claim_id:"c0", evidence_bundles:[($b|del(.file_line))]}')
wrap "$TMP/output-miss.json" raw "$MISS"
run bank --output "$TMP/output-miss.json" --claim c0 --out "$TMP/banks4.json"
[ "$RC" -eq 1 ] && [ ! -f "$TMP/banks4.json" ] && pass bank-field-missing-refuses || fail "bank-field-missing-refuses rc=$RC"

# redirect onto the file being read (the slurpfile-empties class)
run bank --output "$TMP/output-ok.json" --claim c0 --out "$TMP/output-ok.json"
[ "$RC" -eq 64 ] && [ -s "$TMP/output-ok.json" ] \
  && pass bank-path-collision-guard || fail "bank-path-collision-guard rc=$RC src-empty=$([ -s "$TMP/output-ok.json" ] && echo no)"

# ---- ndjson-append ----------------------------------------------------------
POOL="$TMP/pool.ndjson"
run ndjson-append --pool "$POOL" --bundles "$TMP/banks.json" --claim c0
[ "$RC" -eq 0 ] && [ "$(wc -l <"$POOL")" -eq 1 ] && pass append-creates || fail "append-creates rc=$RC"
run ndjson-append --pool "$POOL" --bundles "$TMP/banks2.json" --claim c2
[ "$(wc -l <"$POOL")" -eq 2 ] && [ "$(jq -r '.claim_id' "$POOL" | tr '\n' ' ')" = "c0 c2 " ] \
  && pass append-grows-claims || fail "append-grows-claims"

# bare JSON strings appended (the 68-record class): object WITHOUT
# evidence_bundles — whole append refused, pool byte-identical
BEFORE=$(portable_sha256 "$POOL")
printf '%s' '{"evidence_bundles":["bare-string-not-an-object"]}' >"$TMP/bare.json"
run ndjson-append --pool "$POOL" --bundles "$TMP/bare.json" --claim c3
[ "$RC" -eq 1 ] && [ "$(portable_sha256 "$POOL")" = "$BEFORE" ] \
  && pass append-bare-strings-refused || fail "append-bare-strings-refused rc=$RC"

# ---- blob-copy --------------------------------------------------------------
ALLB=$(jq -sc '.' "$POOL")
printf '%s' "$ALLB" >"$TMP/all-bundles.json"

# judge whose blob is a byte-exact substring INCLUDING a trailing-newline
# hazard: blob "line-two\nline-three" of the raw "line-one\nline-two\nline-three"
JUDGE=$(jq -cn --arg cid c0 --arg blob "line-two
line-three" \
  '{verdicts:[{claim_id:$cid, verdict:"VERIFIED", confidence:90, rationale:"ok", evidence_blobs:[$blob]}]}')
printf '%s' "$JUDGE" >"$TMP/judge.json"
run blob-copy --bundles "$TMP/all-bundles.json" --claim c0 --judge "$TMP/judge.json" --out "$TMP/verdict.ndjson" --claim-text "[AC-AC1] For CDT-606, criterion."
[ "$RC" -eq 0 ] && pass blobcopy-admissible || fail "blobcopy-admissible rc=$RC err=$(cat "$TMP/err")"
# byte-exactness: the record's evidence_blob must equal the jq -j extraction
# of the judge blob (no trailing newline added — the jq -r class)
EX=$(jq -r '.evidence_blob' "$TMP/verdict.ndjson" | wc -c)
JBS=$(jq -r '.verdicts[0].evidence_blobs[0]' "$TMP/judge.json" | wc -c)
[ "$(jq -j '.evidence_blob' "$TMP/verdict.ndjson" | portable_sha256)" = "$(jq -j '.verdicts[0].evidence_blobs[0]' "$TMP/judge.json" | portable_sha256)" ] \
  && pass blobcopy-byte-exact || fail "blobcopy-byte-exact lens: record=$EX judge=$JBS"

# spliced blob across two raw_blobs — refusal, no target
SPLICE=$(jq -cn --arg cid c0 '{verdicts:[{claim_id:$cid, verdict:"VERIFIED", confidence:90, rationale:"x", evidence_blobs:["line-three line-one"]}]}')
printf '%s' "$SPLICE" >"$TMP/judge-spliced.json"
run blob-copy --bundles "$TMP/all-bundles.json" --claim c0 --judge "$TMP/judge-spliced.json" --out "$TMP/verdict2.ndjson"
[ "$RC" -eq 1 ] && [ ! -f "$TMP/verdict2.ndjson" ] && pass blobcopy-spliced-refuses || fail "blobcopy-spliced-refuses rc=$RC"

# second-blob fallback: first blob garbage, second admissible
J2=$(jq -cn --arg cid c0 --arg ok "line-one" '{verdicts:[{claim_id:$cid, verdict:"VERIFIED", confidence:80, rationale:"x", evidence_blobs:["not-in-pool-zzz",$ok]}]}')
printf '%s' "$J2" >"$TMP/judge2.json"
run blob-copy --bundles "$TMP/all-bundles.json" --claim c0 --judge "$TMP/judge2.json" --out "$TMP/verdict3.ndjson"
[ "$RC" -eq 0 ] && [ "$(jq -r '.evidence_blob' "$TMP/verdict3.ndjson")" = "line-one" ] \
  && pass blobcopy-second-blob || fail "blobcopy-second-blob rc=$RC"

# ---- verdict-check ----------------------------------------------------------
run verdict-check --bundles "$TMP/all-bundles.json" --judge "$TMP/judge.json"
[ "$RC" -eq 0 ] && pass vcheck-clean || fail "vcheck-clean rc=$RC err=$(cat "$TMP/err")"
run verdict-check --bundles "$TMP/all-bundles.json" --judge "$TMP/judge-spliced.json"
[ "$RC" -eq 1 ] && grep -q "^FAIL claim=c0 verdict=0 blob=0" "$TMP/err" \
  && pass vcheck-per-claim-fail-list || fail "vcheck-per-claim-fail-list rc=$RC err=$(cat "$TMP/err")"

# per-BLOB fail lines: a judge carrying TWO non-substring blobs must emit one
# FAIL line per blob (blob=0 AND blob=1), never a single collapsed line.
J2BAD=$(jq -cn --arg cid c0 '{verdicts:[{claim_id:$cid, verdict:"VERIFIED", confidence:70, rationale:"x", evidence_blobs:["not-in-pool-alpha","not-in-pool-beta"]}]}')
printf '%s' "$J2BAD" >"$TMP/judge-2bad.json"
run verdict-check --bundles "$TMP/all-bundles.json" --judge "$TMP/judge-2bad.json"
[ "$RC" -eq 1 ] && grep -q "^FAIL claim=c0 verdict=0 blob=0" "$TMP/err" \
  && grep -q "^FAIL claim=c0 verdict=0 blob=1" "$TMP/err" \
  && pass vcheck-multi-blob-fail-lines || fail "vcheck-multi-blob-fail-lines rc=$RC err=$(cat "$TMP/err")"

# claim-pool scoping: a blob present in the pool ONLY under another claim's
# raw_blob must FAIL this claim — the "in its own claim's pool" clause.
B9=$(mk_bundle "inv-c9-x-1" "c9-only-secret-line")
# pool line = bundle-level record (what ndjson-append writes), not bank shape
jq -cn --argjson b "$B9" --arg cid c9 '$b + {claim_id:$cid}' >>"$POOL"
jq -sc '.' "$POOL" >"$TMP/all-bundles2.json"
JSCOPE=$(jq -cn --arg cid c0 '{verdicts:[{claim_id:$cid, verdict:"VERIFIED", confidence:90, rationale:"x", evidence_blobs:["c9-only-secret-line"]}]}')
printf '%s' "$JSCOPE" >"$TMP/judge-scope.json"
run verdict-check --bundles "$TMP/all-bundles2.json" --judge "$TMP/judge-scope.json"
[ "$RC" -eq 1 ] && grep -q "^FAIL claim=c0 verdict=0 blob=0" "$TMP/err" \
  && pass vcheck-claim-pool-scoping || fail "vcheck-claim-pool-scoping rc=$RC err=$(cat "$TMP/err")"
# and the same blob IS admissible for its owning claim (scope not inverted)
JOWN=$(jq -cn --arg cid c9 '{verdicts:[{claim_id:$cid, verdict:"VERIFIED", confidence:90, rationale:"x", evidence_blobs:["c9-only-secret-line"]}]}')
printf '%s' "$JOWN" >"$TMP/judge-own.json"
run verdict-check --bundles "$TMP/all-bundles2.json" --judge "$TMP/judge-own.json"
[ "$RC" -eq 0 ] && pass vcheck-own-claim-admissible || fail "vcheck-own-claim-admissible rc=$RC"

# multi-line blob survives intact (the head -1 truncation class): a two-line
# blob must be checked as a WHOLE — a first-line-only check would hit "line-one"
# and pass vacuously; this blob spans lines one+two.
JML=$(jq -cn --arg cid c0 --arg blob "line-one
line-two" '{verdicts:[{claim_id:$cid, verdict:"VERIFIED", confidence:80, rationale:"x", evidence_blobs:[$blob]}]}')
printf '%s' "$JML" >"$TMP/judge-ml.json"
run verdict-check --bundles "$TMP/all-bundles.json" --judge "$TMP/judge-ml.json"
[ "$RC" -eq 0 ] && pass vcheck-multiline || fail "vcheck-multiline rc=$RC"

# unparseable judge — refused, no crash
printf 'not json' >"$TMP/judge-bad.json"
run verdict-check --bundles "$TMP/all-bundles.json" --judge "$TMP/judge-bad.json"
[ "$RC" -eq 1 ] && pass vcheck-bad-judge || fail "vcheck-bad-judge rc=$RC"

# argv
run bank; [ "$RC" -eq 64 ] && pass argv-bank-incomplete || fail "argv-bank-incomplete rc=$RC"
run verdict-check --bundles "$TMP/all-bundles.json"; [ "$RC" -eq 64 ] && pass argv-vcheck-nojudge || fail "argv-vcheck-nojudge rc=$RC"
run --bogus; [ "$RC" -eq 64 ] && pass argv-bad-verb || fail "argv-bad-verb rc=$RC"

echo ""
echo "PASS=$PASS FAIL=$FAIL"
[ "$FAIL" -eq 0 ] || exit 1
exit 0
