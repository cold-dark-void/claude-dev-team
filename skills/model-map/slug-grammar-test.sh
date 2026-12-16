#!/usr/bin/env bash
#
# slug-grammar-test.sh — SPEC-037 M37 bite-tests for slug-grammar.sh (CDT-603)
#
# Machine-check: bash skills/model-map/slug-grammar-test.sh  (exit 0)
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.

set -u

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
SLUG="$SCRIPT_DIR/slug-grammar.sh"

PASS=0
FAIL=0

pass() { PASS=$((PASS + 1)); echo "PASS: $1"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }

TMP=$(mktemp -d "${TMPDIR:-/tmp}/slug-grammar-test.XXXXXX")
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT

git init -b master -q "$TMP" || { echo "FAIL: git init" >&2; exit 1; }
cd "$TMP" || { echo "FAIL: cd $TMP" >&2; exit 1; }

OUTF="$TMP/stdout.txt"
ERRF="$TMP/stderr.txt"
EXT=".claude/dev-team/model-prefixes.local.json"

run() {
  RC=0
  : >"$OUTF"
  : >"$ERRF"
  bash "$SLUG" "$@" >"$OUTF" 2>"$ERRF" || RC=$?
}

check_rc() {
  local id=$1 want=$2
  if [ "$RC" -eq "$want" ]; then
    pass "$id"
  else
    fail "$id rc=$RC (want $want) out='$(cat "$OUTF")' err='$(cat "$ERRF")'"
  fi
}

LONG=$(printf 'a%.0s' $(seq 1 121))

# Grammar: well-formed bare slugs are always known (0)
run --check sonnet; check_rc G1-bare-sonnet 0
run --check haiku; check_rc G2-bare-haiku 0
run --check grok-code-fast-1; check_rc G3-bare-hostname 0

# Grammar: prefixed slugs with roster prefixes (0)
run --check anthropic/claude-sonnet-4-5; check_rc G4-provider-slug 0
run --check spark-tf/ornith1.5-35b-a3b-8x256k-mlx4-kv16-mtp; check_rc G5-local-family 0
run --check local-llama/lfm3-1.7b-16x128k-qad-q4-kv8; check_rc G6-local-llama 0

# Warn class: well-formed, prefix not in the roster (2)
run --check studio-mlx/foo; check_rc G7-unknown-prefix 2
run --check grok/known-bare-family-slug; check_rc G8-grok-prefix 0

# Reject class: malformed slugs (1)
run --check ""; check_rc G9-empty 1
run --check "two words"; check_rc G10-whitespace 1
run --check "bad!slug"; check_rc G11-metachar 1
run --check "/lead"; check_rc G12-leading-slash 1
run --check "trail/"; check_rc G13-trailing-slash 1
run --check "a//b"; check_rc G14-double-slash 1
run --check "a/b/c"; check_rc G15-three-segments 1
run --check "$LONG"; check_rc G16-over-120 1
run --check "glob*star"; check_rc G17-glob-char 1
run --check "semi;colon"; check_rc G18-semicolon 1

# argv
run --check; check_rc A1-check-no-arg 64
run; check_rc A2-no-argv 64
run --bogus x; check_rc A3-bad-flag 64
run --check a b; check_rc A4-check-two-args 64

# Roster: built-in entries printed
run --roster
check_rc R1-roster-rc 0
grep -qx anthropic "$OUTF" && grep -qx spark-tf "$OUTF" \
  && pass R2-roster-builtin || fail "R2-roster-builtin missing anthropic/spark-tf"
run --roster extra; check_rc R3-roster-extra-argv 64

# Local extension file admits a new family (0), shared via MROOT
mkdir -p "$(dirname "$EXT")"
printf '{"prefixes":["studio-mlx"]}\n' >"$EXT"
run --check studio-mlx/foo; check_rc E1-extension-admits 0
run --roster
grep -qx studio-mlx "$OUTF" && pass E2-extension-in-roster || fail "E2-extension-in-roster"

# Unparseable extension: warn on stderr, roster keeps working, no admit
printf 'not json' >"$EXT"
run --check studio-mlx/foo; check_rc E3-bad-ext-no-admit 2
grep -q 'extension ignored' "$ERRF" \
  && pass E4-bad-ext-warn || fail "E4-bad-ext-warn stderr='$(cat "$ERRF")'"

# Non-string entries are skipped, strings in the same array still admit
printf '{"prefixes":[7,"acme",null]}\n' >"$EXT"
run --check acme/model-x; check_rc E5-nonstring-skipped 0
run --check seven/model-x; check_rc E6-number-entry-not-admitted 2

echo "slug-grammar-test: PASS=$PASS FAIL=$FAIL"
[ "$FAIL" -eq 0 ] || exit 1
exit 0
