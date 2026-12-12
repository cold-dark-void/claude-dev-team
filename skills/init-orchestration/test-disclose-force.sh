#!/usr/bin/env bash
# test-disclose-force.sh — CDT-51 AC5 force-overwrite disclosure (SPEC-005)
# Machine-check: bash skills/init-orchestration/test-disclose-force.sh  (exit 0)
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.

set -u

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
HELPER="$SCRIPT_DIR/disclose-force-overwrite.sh"
SKILL="$SCRIPT_DIR/SKILL.md"
SETUP="$SCRIPT_DIR/../../skills/setup/SKILL.md"

PASS=0
FAIL=0

# shellcheck source=../../tests/lib/assert.sh
. "$SCRIPT_DIR/../../tests/lib/assert.sh"

echo "=== test-disclose-force (SPEC-005 / CDT-51 AC5) ==="

assert_file "helper exists" "$HELPER"
assert_file "SKILL.md exists" "$SKILL"
assert_file "setup.md exists" "$SETUP"

# ---------- Protocol grep: skill must document disclosure on force ----------
echo "-- protocol grep"
for needle in \
  "FORCE-OVERWRITE" \
  "key:" \
  "old:" \
  "new:" \
  "restore:" \
  "permissions.defaultMode" \
  "disclose-force-overwrite.sh" \
  "Forced + silent = FAIL"
do
  if grep -qF -- "$needle" "$SKILL"; then
    PASS=$((PASS + 1)); echo "  ok  skill has [$needle]"
  else
    FAIL=$((FAIL + 1)); echo "  FAIL skill missing [$needle]"
  fi
done

if grep -qF -- "disclose-force-overwrite.sh" "$SETUP"; then
  PASS=$((PASS + 1)); echo "  ok  setup.md references helper"
else
  FAIL=$((FAIL + 1)); echo "  FAIL setup.md missing helper ref"
fi

# ---------- Helper: print mode ----------
echo "-- helper print mode"
OUT=$(bash "$HELPER" --key permissions.defaultMode --old bypassPermissions --new dontAsk 2>&1)
RC=$?
assert_rc "print mode rc 0 (change)" "$RC" 0
assert_contains "print FORCE-OVERWRITE" "$OUT" "FORCE-OVERWRITE"
assert_contains "print key" "$OUT" "key:     permissions.defaultMode"
assert_contains "print old" "$OUT" "old:     bypassPermissions"
assert_contains "print new" "$OUT" "new:     dontAsk"
assert_contains "print restore" "$OUT" "restore: permissions.defaultMode"

OUT=$(bash "$HELPER" --key permissions.defaultMode --old dontAsk --new dontAsk 2>&1)
RC=$?
assert_rc "print mode rc 1 (same)" "$RC" 1
assert_eq "print mode silent on same" "$OUT" ""

# ---------- Helper: settings mode ----------
echo "-- helper settings mode"
TMP=$(mktemp -d "${TMPDIR:-/tmp}/disclose-force-test.XXXXXX")
trap 'rm -rf "$TMP"' EXIT

cat > "$TMP/settings.json" <<'JSON'
{
  "permissions": {
    "defaultMode": "bypassPermissions",
    "allow": ["Bash(*)"]
  },
  "sandbox": {
    "enabled": false,
    "autoAllowBashIfSandboxed": true
  }
}
JSON

OUT=$(bash "$HELPER" \
  --settings "$TMP/settings.json" \
  --key permissions.defaultMode \
  --new dontAsk \
  --backup-dir "$TMP/bak" 2>&1)
RC=$?
assert_rc "settings force rc 0" "$RC" 0
assert_contains "settings old bypass" "$OUT" "old:     bypassPermissions"
assert_contains "settings new dontAsk" "$OUT" "new:     dontAsk"
assert_contains "settings key" "$OUT" "key:     permissions.defaultMode"
assert_contains "settings restore backup path" "$OUT" "settings.force-permissions_defaultMode"

# backup file written
BAK_COUNT=$(find "$TMP/bak" -name 'settings.force-*' 2>/dev/null | wc -l | tr -d ' ')
assert_eq "backup created" "$BAK_COUNT" "1"

# same value → no-op
OUT=$(bash "$HELPER" \
  --settings "$TMP/settings.json" \
  --key permissions.defaultMode \
  --new bypassPermissions 2>&1)
RC=$?
assert_rc "settings no-op rc 1" "$RC" 1
assert_eq "settings no-op silent" "$OUT" ""

# boolean sandbox key
OUT=$(bash "$HELPER" \
  --settings "$TMP/settings.json" \
  --key sandbox.enabled \
  --new true 2>&1)
RC=$?
assert_rc "sandbox.enabled force rc 0" "$RC" 0
assert_contains "sandbox old false" "$OUT" "old:     false"
assert_contains "sandbox new true" "$OUT" "new:     true"

# missing settings file → no-op (greenfield)
OUT=$(bash "$HELPER" \
  --settings "$TMP/nope.json" \
  --key permissions.defaultMode \
  --new dontAsk 2>&1)
RC=$?
assert_rc "missing settings rc 1" "$RC" 1

# missing settings KEY (file exists, key absent) → not a force-overwrite (AC G)
echo "-- helper settings mode: missing key"
OUT=$(bash "$HELPER" \
  --settings "$TMP/settings.json" \
  --key permissions.someMissingKey \
  --new dontAsk \
  --backup-dir "$TMP/bak-missing" 2>&1)
RC=$?
assert_rc "missing key rc 1" "$RC" 1
assert_eq "missing key prints nothing (no FORCE-OVERWRITE)" "$OUT" ""
MISSING_BAK_COUNT=$(find "$TMP/bak-missing" -name 'settings.force-*' 2>/dev/null | wc -l | tr -d ' ')
assert_eq "missing key creates no backup" "$MISSING_BAK_COUNT" "0"

# present key with a changed value still discloses (control for the above)
OUT=$(bash "$HELPER" \
  --settings "$TMP/settings.json" \
  --key permissions.defaultMode \
  --new dontAsk 2>&1)
RC=$?
assert_rc "present key changed rc 0" "$RC" 0
assert_contains "present key changed discloses" "$OUT" "FORCE-OVERWRITE"

# ---------- AC G: exit-code header documents missing-key, drops "--new empty" ----------
echo "-- exit-code header text"
if grep -qF -- '--new empty' "$HELPER"; then
  FAIL=$((FAIL + 1)); echo "  FAIL header still mentions --new empty"
else
  PASS=$((PASS + 1)); echo "  ok  header has no --new empty"
fi
# The producer is captured, so the inverted -v consumer keeps its answer: a
# here-string feeds one empty line where the pipe fed none, and an empty line
# satisfies -v. The -n test carries the pipeline's "no line, no pass".
HDR_EXIT1=$(grep -E '^#[[:space:]]+1[[:space:]].*missing key' "$HELPER")
if [ -n "$HDR_EXIT1" ] && grep -qv -- '--new empty' <<<"$HDR_EXIT1"; then
  PASS=$((PASS + 1)); echo "  ok  header documents exit 1 for missing key"
else
  FAIL=$((FAIL + 1)); echo "  FAIL header missing exit-1-for-missing-key doc"
fi

# usage error
set +e
OUT=$(bash "$HELPER" 2>&1)
RC=$?
assert_rc "usage rc 2" "$RC" 2

echo "-- trailing value flag (CDT-286 [06 F23], WP 2-02)"
# shellcheck source=../../tests/lib/trailing-flag.sh
. "$SCRIPT_DIR/../../tests/lib/trailing-flag.sh"
trailing_flag_scan "$HELPER" 2
if [ "$TF_SKIP" = "1" ]; then
  echo "  skip trailing-flag probe: no timeout command"
else
  assert_eq "6 value flags probed" "$TF_N" "6"
  assert_eq "each value flag with no value exits 2, never hangs" "${TF_BAD:-none}" "none"
fi

echo "=== results: PASS=$PASS FAIL=$FAIL ==="
if [ "$FAIL" -gt 0 ]; then
  exit 1
fi
exit 0
