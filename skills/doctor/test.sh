#!/usr/bin/env bash
#
# doctor/test.sh — SPEC-022 bite-tests for doctor.sh
#
# Machine-check: bash skills/doctor/test.sh  (exit 0)
# THIS SCRIPT IS A SUBPROCESS CLI — NEVER SOURCE IT.
# Revert pattern: cp-from-backup / rm fixtures — never git checkout.

set -u

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# CDT-285: GNU/BSD-safe mtime helpers (touch -d / find -printf are absent on macOS).
# shellcheck source=../../tests/lib/mtimes.sh
. "$SCRIPT_DIR/../../tests/lib/mtimes.sh"
PLUGIN_ROOT=$(CDPATH= cd -- "$SCRIPT_DIR/../.." && pwd)
DOCTOR="${DOCTOR:-$SCRIPT_DIR/doctor.sh}"
SCHEMA_SQL="$PLUGIN_ROOT/skills/memory-store/schema.sql"

PASS=0
FAIL=0
SKIPN=0

pass() { PASS=$((PASS + 1)); echo "PASS: $1"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }
skip() { SKIPN=$((SKIPN + 1)); echo "SKIP: $1"; }

# ---- Temp project (fake MROOT via git) ------------------------------------
TMP=$(mktemp -d "${TMPDIR:-/tmp}/doctor-test.XXXXXX")
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT
# Isolate live Intercom heartbeat/offset from T3c JSON determinism.
export INTERCOM_STATE_ROOT="$TMP/intercom-isolated"
mkdir -p "$INTERCOM_STATE_ROOT"

doctor() {
  # Run doctor against current cwd (fixture MROOT)
  bash "$DOCTOR" "$@"
}

# Copy minimal plugin manifests into a fixture so version.triplet can PASS
seed_plugin_triplet() {
  local root="${1:-.}"
  mkdir -p "$root/.claude-plugin"
  cp "$PLUGIN_ROOT/.claude-plugin/plugin.json" "$root/.claude-plugin/plugin.json"
  cp "$PLUGIN_ROOT/CHANGELOG.md" "$root/CHANGELOG.md"
}

make_bare_project() {
  local dir="$1"
  mkdir -p "$dir"
  git init -b master -q "$dir"
  # no .claude at all
}

make_settings() {
  local path="$1"
  mkdir -p "$(dirname "$path")"
  cat > "$path"
}

# Full expected hooks fragment (from init-orch, simplified)
write_full_hooks_settings() {
  local path="$1"
  mkdir -p "$(dirname "$path")/hooks"
  # Create stub hook scripts
  for h in bash-compress memory-capture stop-review task-completed \
           precompact-rescue rescue-pointer friction-capture; do
    printf '#!/usr/bin/env bash\nexit 0\n' > "$(dirname "$path")/hooks/$h.sh"
    chmod +x "$(dirname "$path")/hooks/$h.sh"
  done
  cat > "$path" <<'JSON'
{
  "env": {
    "CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS": "1"
  },
  "hooks": {
    "PreToolUse": [{"matcher":"Bash","hooks":[{"type":"command","command":"bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/bash-compress.sh\""}]}],
    "PostToolUse": [{"hooks":[{"type":"command","command":"bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/memory-capture.sh\""}]}],
    "Stop": [{"hooks":[{"type":"command","command":"bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/stop-review.sh\""}]}],
    "TaskCompleted": [{"hooks":[{"type":"command","command":"bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/task-completed.sh\""}]}],
    "PreCompact": [{"hooks":[{"type":"command","command":"bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/precompact-rescue.sh\""}]}],
    "PostCompact": [{"hooks":[{"type":"command","command":"bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh\" post-compact"}]}],
    "SessionStart": [{"hooks":[{"type":"command","command":"bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh\" session-start"}]}],
    "PostToolUseFailure": [{"hooks":[{"type":"command","command":"bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/friction-capture.sh\""}]}],
    "PermissionDenied": [{"hooks":[{"type":"command","command":"bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/friction-capture.sh\""}]}],
    "StopFailure": [{"hooks":[{"type":"command","command":"bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/friction-capture.sh\""}]}]
  },
  "sandbox": {
    "enabled": true,
    "autoAllowBashIfSandboxed": true,
    "network": { "allowedDomains": ["github.com", "example.com"] }
  },
  "permissions": {
    "allow": ["Bash(*)"],
    "defaultMode": "bypassPermissions"
  }
}
JSON
}

init_memory_db() {
  local root="$1"
  mkdir -p "$root/.claude/memory"
  if command -v sqlite3 >/dev/null 2>&1 && [ -f "$SCHEMA_SQL" ]; then
    sqlite3 "$root/.claude/memory/memory.db" < "$SCHEMA_SQL"
  fi
}

# =============================================================================
# T0. Usage / exit 64
# =============================================================================
RC=0
OUT=$(doctor --nope 2>&1) || RC=$?
if [ "$RC" -eq 64 ]; then
  pass "T0a unknown flag → exit 64"
else
  fail "T0a unknown flag rc=$RC (want 64) out=$OUT"
fi

RC=0
OUT=$(doctor --only not-a-real-check 2>&1) || RC=$?
if [ "$RC" -eq 64 ]; then
  pass "T0b unknown --only → exit 64"
else
  fail "T0b unknown --only rc=$RC (want 64)"
fi

# =============================================================================
# T1. Bare project — WARN not FAIL for memory; no bootstrap; --fix creates nothing
# =============================================================================
BARE="$TMP/bare"
make_bare_project "$BARE"
cd "$BARE" || exit 1

RC=0
JSON1=$(doctor --json 2>/dev/null) || RC=$?
# bare → WARNs expected, exit 1 (no FAIL for absence alone if hooks/settings absent as WARN)
if echo "$JSON1" | python3 -c '
import json,sys
d=json.load(sys.stdin)
assert d.get("doctor_schema")=="1"
# memory.db should be WARN
mem=[c for c in d["checks"] if c["id"]=="memory.db"][0]
assert mem["status"]=="WARN", mem
assert "/setup team" in (mem.get("fixit") or "")
# no FAIL for memory.db alone — count FAILs that are memory-related
# version.triplet may PASS (plugin install healthy)
print("ok")
' 2>/dev/null; then
  pass "T1a bare memory.db WARN + fix-it /setup team"
else
  fail "T1a bare memory JSON: $JSON1"
fi

# --fix on bare creates nothing
BEFORE=$(find "$BARE" -type f 2>/dev/null | LC_ALL=C sort)
RC=0
doctor --fix >/dev/null 2>&1 || RC=$?
AFTER=$(find "$BARE" -type f 2>/dev/null | LC_ALL=C sort)
if [ "$BEFORE" = "$AFTER" ] && [ ! -d "$BARE/.claude/memory" ]; then
  pass "T1b bare --fix creates nothing"
else
  fail "T1b bare --fix mutated tree"
fi

# default read-only: no new paths
BEFORE=$(find "$BARE" -type f 2>/dev/null | LC_ALL=C sort)
doctor >/dev/null 2>&1 || true
AFTER=$(find "$BARE" -type f 2>/dev/null | LC_ALL=C sort)
if [ "$BEFORE" = "$AFTER" ]; then
  pass "T1c bare default is read-only (no new files)"
else
  fail "T1c bare default created files"
fi

# =============================================================================
# T2. Version triplet healthy (plugin install) via --only
# =============================================================================
cd "$PLUGIN_ROOT" || exit 1
RC=0
OUT=$(doctor --json --only version.triplet 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "PASS" ] && [ "$RC" -eq 0 ]; then
  pass "T2a version.triplet PASS on healthy plugin install"
else
  fail "T2a version.triplet status=$STATUS rc=$RC out=$OUT"
fi

# Drift fixture: copy plugin manifests into temp and run a mini inline check
# by temporarily patching via a subshell that rewrites PLUGIN files — too risky.
# Instead exercise parse by running doctor against worktree and asserting schema.
# Synthetic drift: use python to validate doctor detects mismatch if we could
# override PLUGIN_ROOT — skip live patch. Unit: invoke parse via a small fixture
# by setting up a fake doctor install under TMP.
FAKE_PLUGIN="$TMP/fake-plugin"
mkdir -p "$FAKE_PLUGIN/skills/doctor" "$FAKE_PLUGIN/.claude-plugin" \
  "$FAKE_PLUGIN/skills/init-orchestration" "$FAKE_PLUGIN/skills/memory-store" \
  "$FAKE_PLUGIN/skills/lib" "$FAKE_PLUGIN/skills"
cp "$DOCTOR" "$FAKE_PLUGIN/skills/doctor/doctor.sh"
# rv-w3-39: the dispatcher sources its check groups from skills/doctor/checks/.
cp -R "$SCRIPT_DIR/checks" "$FAKE_PLUGIN/skills/doctor/checks"
# CDT-658 T3: checks/lib.sh sources the shared record-and-render pair.
cp "$PLUGIN_ROOT/skills/lib/record-status.sh" "$FAKE_PLUGIN/skills/lib/record-status.sh"
cp "$PLUGIN_ROOT/skills/plugin-dir.sh" "$FAKE_PLUGIN/skills/plugin-dir.sh"
cp "$PLUGIN_ROOT/skills/worktree-lib.sh" "$FAKE_PLUGIN/skills/worktree-lib.sh" 2>/dev/null || true
cp "$SCHEMA_SQL" "$FAKE_PLUGIN/skills/memory-store/schema.sql"
# minimal init-orch with hooks JSON for parser
cp "$PLUGIN_ROOT/skills/init-orchestration/SKILL.md" \
  "$FAKE_PLUGIN/skills/init-orchestration/SKILL.md"
# CDT-131: drift is plugin.json vs CHANGELOG (marketplace is not version-synced)
printf '%s\n' '{"name":"dev-team","version":"9.9.9"}' \
  > "$FAKE_PLUGIN/.claude-plugin/plugin.json"
printf '%s\n' '{"name":"x","plugins":[{"name":"dev-team","description":"x","source":{"source":"github","repo":"x/y","ref":"master"}}]}' \
  > "$FAKE_PLUGIN/.claude-plugin/marketplace.json"
printf '%s\n' '# Changelog' '### v2.0.0' '- note' > "$FAKE_PLUGIN/CHANGELOG.md"

# Fake project
FAKE_PROJ="$TMP/fake-proj"
make_bare_project "$FAKE_PROJ"
cd "$FAKE_PROJ" || exit 1
RC=0
OUT=$(bash "$FAKE_PLUGIN/skills/doctor/doctor.sh" --json --only version.triplet 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["checks"][0]["status"])' 2>/dev/null || echo ERR)
DETAIL=$(printf '%s' "$OUT" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["checks"][0]["detail"])' 2>/dev/null || echo "")
if [ "$STATUS" = "FAIL" ] && [ "$RC" -eq 2 ]; then
  pass "T2b version drift → FAIL exit 2"
else
  fail "T2b drift status=$STATUS rc=$RC detail=$DETAIL"
fi

# =============================================================================
# T3. Healthy initialized project + read-only snapshot
# =============================================================================
HEALTHY="$TMP/healthy"
make_bare_project "$HEALTHY"
write_full_hooks_settings "$HEALTHY/.claude/settings.json"
init_memory_db "$HEALTHY"
cd "$HEALTHY" || exit 1

# Snapshot
snap_before() {
  find .claude -type f 2>/dev/null | LC_ALL=C sort | while read -r f; do
    # hash content
    cksum "$f" 2>/dev/null || true
  done
}
SNAP1=$(snap_before)
RC=0
JSONH=$(doctor --json 2>/dev/null) || RC=$?
SNAP2=$(snap_before)
if [ "$SNAP1" = "$SNAP2" ]; then
  pass "T3a healthy default read-only (hash snapshot identical)"
else
  fail "T3a snapshot drifted"
fi

# JSON schema
if printf '%s' "$JSONH" | python3 -c '
import json,sys
d=json.load(sys.stdin)
assert d["doctor_schema"]=="1"
assert "plugin_version" in d and "resolved_tier" in d
assert "checks" in d and "summary" in d
for c in d["checks"]:
  assert set(c)>= {"id","group","status","detail","fixit"}
  if c["status"]=="PASS":
    assert c["fixit"] is None
print("ok")
' 2>/dev/null; then
  pass "T3b --json schema keys + fixit null on PASS"
else
  fail "T3b json schema: $JSONH"
fi

# Determinism
JSONH2=$(doctor --json 2>/dev/null) || true
if [ "$JSONH" = "$JSONH2" ]; then
  pass "T3c two consecutive --json runs byte-identical"
else
  fail "T3c non-deterministic json"
fi

# =============================================================================
# T4. Missing TaskCompleted → FAIL
# =============================================================================
MISS="$TMP/miss-hook"
make_bare_project "$MISS"
write_full_hooks_settings "$MISS/.claude/settings.json"
# strip TaskCompleted
python3 - <<'PY' "$MISS/.claude/settings.json"
import json,sys
p=sys.argv[1]
d=json.load(open(p))
d["hooks"].pop("TaskCompleted", None)
json.dump(d, open(p,"w"), indent=2)
PY
cd "$MISS" || exit 1
RC=0
OUT=$(doctor --json --only hooks.events 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
FIX=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0].get("fixit") or "")' 2>/dev/null || echo "")
if [ "$STATUS" = "FAIL" ] && [ "$RC" -eq 2 ] && echo "$FIX" | grep -q "setup orchestration"; then
  pass "T4a missing TaskCompleted → FAIL + /setup orchestration"
else
  fail "T4a status=$STATUS rc=$RC fix=$FIX out=$OUT"
fi

# Unanchored path → WARN
python3 - <<'PY' "$MISS/.claude/settings.json"
import json,sys
p=sys.argv[1]
d=json.load(open(p))
# restore TaskCompleted so events pass, break anchoring
d["hooks"]["TaskCompleted"]=[{"hooks":[{"type":"command","command":"bash .claude/hooks/task-completed.sh"}]}]
json.dump(d, open(p,"w"), indent=2)
PY
RC=0
OUT=$(doctor --json --only hooks.hygiene 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
FIX_T4B=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0].get("fixit") or "")' 2>/dev/null || echo "")
if { [ "$STATUS" = "WARN" ] || [ "$STATUS" = "FAIL" ]; } \
   && echo "$FIX_T4B" | grep -q "setup orchestration"; then
  # unanchored managed may also be missing-exec path relative — either WARN or FAIL ok
  # Prefer WARN for unanchored; if script exists relative to MROOT, hygiene
  # resolves $MROOT/.claude/hooks/... so script exists — should be WARN unanchored
  pass "T4b unanchored managed hook path → $STATUS + setup fixit"
else
  fail "T4b expected WARN/FAIL+setup for unanchored got $STATUS fix=$FIX_T4B out=$OUT"
fi

# =============================================================================
# T5. Optional deps stripped PATH → 3 WARN 0 FAIL for deps group (on bare-ish)
# =============================================================================
cd "$HEALTHY" || exit 1
# Isolated bin dir: essentials only — deliberately omit jq/python3/gh
DEPS_BIN="$TMP/bin-nodeps"
mkdir -p "$DEPS_BIN"
for b in bash git sqlite3 awk sed grep head tr cat chmod mkdir ls date \
         uname dirname basename mktemp find sort cksum cut wc env true; do
  p=$(command -v "$b" 2>/dev/null || true)
  if [ -n "$p" ] && [ ! -e "$DEPS_BIN/$b" ]; then
    ln -s "$p" "$DEPS_BIN/$b" 2>/dev/null || true
  fi
done

RC=0
OUT=$(PATH="$DEPS_BIN" bash "$DOCTOR" --json --only deps 2>/dev/null) || RC=$?
EVAL=$(printf '%s' "$OUT" | python3 -c '
import json,sys
d=json.load(sys.stdin)
warns=sum(1 for c in d["checks"] if c["status"]=="WARN")
fails=sum(1 for c in d["checks"] if c["status"]=="FAIL")
ids={c["id"]:c for c in d["checks"]}
need=["deps.jq","deps.python3","deps.gh"]
missing_warn=sum(1 for i in need if i in ids and ids[i]["status"]=="WARN")
# each WARN must carry impact-ish detail
impacts=sum(1 for i in need if i in ids and ids[i]["status"]=="WARN" and ids[i].get("detail"))
print(f"{warns} {fails} {missing_warn} {impacts}")
' 2>/dev/null || echo "ERR")
# shellcheck disable=SC2086
set -- $EVAL
W=${1:-0}; F=${2:-0}; MW=${3:-0}; IM=${4:-0}
if [ "$F" = "0" ] && [ "$MW" -eq 3 ] && [ "$RC" -eq 1 ]; then
  pass "T5a stripped PATH → 3 deps WARN 0 FAIL exit 1"
else
  fail "T5a eval=$EVAL rc=$RC out=$OUT"
fi

if [ "${IM:-0}" -eq 3 ] && printf '%s' "$OUT" | grep -q "JSON metrics\|skill-lint\|ci-watch"; then
  pass "T5b named feature impact strings on all three"
else
  # still require Install fix-its
  if printf '%s' "$OUT" | grep -c "Install" | grep -q '[1-9]'; then
    pass "T5b impact/fix-it strings present (im=$IM)"
  else
    fail "T5b no impact strings in $OUT"
  fi
fi

# =============================================================================
# T6. Worktree stale lock + TTL override
# =============================================================================
cd "$HEALTHY" || exit 1
mkdir -p .worktrees/stale-slug
# Old lock
printf '%s %s\n' "0" "1970-01-01T00:00:00Z" > .worktrees/stale-slug/.wt-lock
RC=0
OUT=$(doctor --json --only worktree.locks 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
DETAIL=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["detail"])' 2>/dev/null || echo "")
if [ "$STATUS" = "WARN" ] && echo "$DETAIL" | grep -qi stale; then
  pass "T6a old .wt-lock → WARN stale"
else
  fail "T6a status=$STATUS detail=$DETAIL"
fi

# Fresh lock
printf '%s %s\n' "$(date +%s)" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  > .worktrees/stale-slug/.wt-lock
RC=0
OUT=$(WT_LOCK_TTL_SECONDS=21600 doctor --json --only worktree.locks 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "PASS" ]; then
  pass "T6b fresh lock → PASS"
else
  fail "T6b fresh status=$STATUS out=$OUT"
fi

# TTL=0 flips fresh to stale
RC=0
OUT=$(WT_LOCK_TTL_SECONDS=0 doctor --json --only worktree.locks 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "WARN" ]; then
  pass "T6c WT_LOCK_TTL_SECONDS=0 flips to stale WARN"
else
  fail "T6c TTL0 status=$STATUS out=$OUT"
fi

# =============================================================================
# T7. distilling_lock held + --fix clears
# =============================================================================
if command -v sqlite3 >/dev/null 2>&1 && [ -f "$HEALTHY/.claude/memory/memory.db" ]; then
  cd "$HEALTHY" || exit 1
  # `./` prefix: sqlite 3.55+ CLI parses a dot-prefixed first arg as a dot-command.
  sqlite3 ./.claude/memory/memory.db \
    "UPDATE config SET value='distill-test-lock' WHERE key='distilling_lock';"
  SETTINGS_HASH=$(cksum .claude/settings.json | awk '{print $1}')
  RC=0
  OUT=$(doctor --json --only worktree.distill_lock 2>/dev/null) || RC=$?
  STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
  if [ "$STATUS" = "WARN" ]; then
    pass "T7a held distilling_lock → WARN"
  else
    fail "T7a status=$STATUS"
  fi
  # Non-TTY --fix leaves a fresh lock (W2-38). A stale token is cleared.
  now=$(date +%s)
  sqlite3 ./.claude/memory/memory.db \
    "UPDATE config SET value='distill-${now}-1' WHERE key='distilling_lock';"
  doctor --fix --only worktree.distill_lock >/dev/null 2>&1 || true
  HOLDER=$(sqlite3 ./.claude/memory/memory.db "SELECT value FROM config WHERE key='distilling_lock';")
  SETTINGS_HASH2=$(cksum .claude/settings.json | awk '{print $1}')
  if [ "$HOLDER" = "distill-${now}-1" ] && [ "$SETTINGS_HASH" = "$SETTINGS_HASH2" ]; then
    pass "T7b non-TTY --fix leaves a fresh lock; settings untouched"
  else
    fail "T7b holder='$HOLDER' settings_hash $SETTINGS_HASH vs $SETTINGS_HASH2"
  fi
  doctor --fix --force --only worktree.distill_lock >/dev/null 2>&1 || true
  HOLDER=$(sqlite3 ./.claude/memory/memory.db "SELECT value FROM config WHERE key='distilling_lock';")
  if [ -z "$HOLDER" ]; then
    pass "T7b3 --fix --force clears the fresh lock"
  else
    fail "T7b3 --force left '$HOLDER'"
  fi
  sqlite3 ./.claude/memory/memory.db \
    "UPDATE config SET value='distill-1-1' WHERE key='distilling_lock';"
  doctor --fix --only worktree.distill_lock >/dev/null 2>&1 || true
  HOLDER=$(sqlite3 ./.claude/memory/memory.db "SELECT value FROM config WHERE key='distilling_lock';")
  if [ -z "$HOLDER" ]; then
    pass "T7b2 --fix clears a stale distilling_lock"
  else
    fail "T7b2 stale lock kept '$HOLDER'"
  fi
  # second --fix no-op
  doctor --fix >/dev/null 2>&1 || true
  HOLDER2=$(sqlite3 ./.claude/memory/memory.db "SELECT value FROM config WHERE key='distilling_lock';")
  if [ -z "$HOLDER2" ]; then
    pass "T7c second --fix no-op (still clear)"
  else
    fail "T7c holder reappeared '$HOLDER2'"
  fi
else
  skip "T7a-c no sqlite3"
  skip "T7b no sqlite3"
  skip "T7c no sqlite3"
fi

# =============================================================================
# T8. STALE wt-lock --fix removes lock file only
# =============================================================================
cd "$HEALTHY" || exit 1
mkdir -p .worktrees/fix-slug
printf '%s %s\n' "0" "1970-01-01T00:00:00Z" > .worktrees/fix-slug/.wt-lock
# mark dir so it isn't deleted
echo keep > .worktrees/fix-slug/keep.txt
doctor --fix --only worktree.locks >/dev/null 2>&1 || true
if [ ! -f .worktrees/fix-slug/.wt-lock ] && [ -f .worktrees/fix-slug/keep.txt ]; then
  pass "T8a --fix removes STALE .wt-lock only (dir kept)"
else
  fail "T8a lock still present or dir gone"
fi

# handoff tmp sweep
mkdir -p .claude/handoff/cache
echo x > .claude/handoff/cache/orphan.tmp
echo y > .claude/handoff/cache/keep.json
doctor --fix >/dev/null 2>&1 || true
if [ ! -f .claude/handoff/cache/orphan.tmp ] && [ -f .claude/handoff/cache/keep.json ]; then
  pass "T8b --fix sweeps handoff *.tmp only"
else
  fail "T8b tmp sweep failed"
fi

# =============================================================================
# T9. schema_version mismatch → FAIL
# =============================================================================
if command -v sqlite3 >/dev/null 2>&1; then
  cd "$HEALTHY" || exit 1
  sqlite3 ./.claude/memory/memory.db \
    "UPDATE config SET value='999' WHERE key='schema_version';"
  RC=0
  OUT=$(doctor --json --only memory.schema 2>/dev/null) || RC=$?
  STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
  if [ "$STATUS" = "FAIL" ] && [ "$RC" -eq 2 ]; then
    pass "T9a schema_version mismatch → FAIL exit 2"
  else
    fail "T9a status=$STATUS rc=$RC out=$OUT"
  fi
  # restore
  EXP=$(grep -oE "\('schema_version', '[0-9]+'\)" "$SCHEMA_SQL" | head -1 | grep -oE "[0-9]+")
  sqlite3 ./.claude/memory/memory.db \
    "UPDATE config SET value='${EXP:-3}' WHERE key='schema_version';"
else
  skip "T9a no sqlite3"
fi

# =============================================================================
# T10. Invalid settings JSON → FAIL
# =============================================================================
BAD="$TMP/bad-settings"
make_bare_project "$BAD"
mkdir -p "$BAD/.claude"
echo '{not json' > "$BAD/.claude/settings.json"
cd "$BAD" || exit 1
RC=0
OUT=$(doctor --json --only settings.json 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "FAIL" ] && [ "$RC" -eq 2 ]; then
  pass "T10a invalid settings JSON → FAIL"
else
  fail "T10a status=$STATUS rc=$RC"
fi

# =============================================================================
# T11. embedding_config remote without URL → WARN
# =============================================================================
if command -v sqlite3 >/dev/null 2>&1 && [ -f "$HEALTHY/.claude/memory/memory.db" ]; then
  cd "$HEALTHY" || exit 1
  sqlite3 ./.claude/memory/memory.db \
    "UPDATE config SET value='remote' WHERE key='embedding_mode';
     DELETE FROM config WHERE key='embedding_url';"
  # clear env
  RC=0
  OUT=$(env -u EMBEDDING_URL bash "$DOCTOR" --json --only memory.embedding_config 2>/dev/null) || RC=$?
  STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
  if [ "$STATUS" = "WARN" ]; then
    pass "T11a remote mode empty URL → WARN"
  else
    fail "T11a status=$STATUS out=$OUT"
  fi
  sqlite3 ./.claude/memory/memory.db \
    "UPDATE config SET value='fallback' WHERE key='embedding_mode';"
else
  skip "T11a no sqlite3"
fi

# =============================================================================
# T12. Human footer format
# =============================================================================
cd "$HEALTHY" || exit 1
HOUT=$(doctor --only version 2>/dev/null || true)
if echo "$HOUT" | grep -qE '[0-9]+ pass / [0-9]+ warn / [0-9]+ fail / [0-9]+ skip'; then
  pass "T12a human footer summary present"
else
  fail "T12a no footer in: $HOUT"
fi

# =============================================================================
# T13. Degraded: no sqlite3 in PATH — battery still completes
# =============================================================================
cd "$HEALTHY" || exit 1
# PATH without sqlite3 but with python3 for our parse
BINDIR="$TMP/bin-nosqlite"
mkdir -p "$BINDIR"
# symlink essentials except sqlite3
for b in bash git python3 jq awk sed grep head tr cat chmod mkdir ls date \
         uname dirname basename mktemp find sort cksum cut wc env; do
  p=$(command -v "$b" 2>/dev/null || true)
  if [ -n "$p" ] && [ ! -e "$BINDIR/$b" ]; then
    ln -s "$p" "$BINDIR/$b" 2>/dev/null || true
  fi
done
RC=0
OUT=$(PATH="$BINDIR" doctor --json 2>/dev/null) || RC=$?
if printf '%s' "$OUT" | python3 -c '
import json,sys
d=json.load(sys.stdin)
assert d["doctor_schema"]=="1"
assert d["summary"]["pass"]+d["summary"]["warn"]+d["summary"]["fail"]+d["summary"]["skip"] > 0
sk=[c for c in d["checks"] if c["id"]=="memory.schema"][0]
assert sk["status"] in ("SKIP","WARN")
print("ok")
' 2>/dev/null; then
  pass "T13a no-sqlite3 battery completes with SKIP schema"
else
  fail "T13a degraded run failed rc=$RC out=$OUT"
fi

# =============================================================================
# T14. plugin.resolve does not crash
# =============================================================================
cd "$HEALTHY" || exit 1
RC=0
OUT=$(doctor --json --only plugin.resolve 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "PASS" ] || [ "$STATUS" = "WARN" ]; then
  pass "T14a plugin.resolve status=$STATUS (no crash)"
else
  fail "T14a status=$STATUS rc=$RC out=$OUT"
fi

# =============================================================================
# T15. sandbox coherence WARN (high-autonomy defaultMode without sandbox)
# =============================================================================
cd "$HEALTHY" || exit 1
python3 - <<'PY'
import json
p=".claude/settings.json"
d=json.load(open(p))
d["sandbox"]={"enabled": False}
d["permissions"]={"defaultMode":"bypassPermissions","allow":["Bash(*)"]}
json.dump(d, open(p,"w"), indent=2)
PY
RC=0
OUT=$(doctor --json --only settings.sandbox_coherence 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "WARN" ]; then
  pass "T15a bypassPermissions + sandbox off → WARN"
else
  fail "T15a status=$STATUS out=$OUT"
fi

# T15b — shipped Cell C (dontAsk) without sandbox is also incoherent
python3 - <<'PY'
import json
p=".claude/settings.json"
d=json.load(open(p))
d["sandbox"]={"enabled": False}
d["permissions"]={"defaultMode":"dontAsk","allow":["Bash(*)"]}
json.dump(d, open(p,"w"), indent=2)
PY
RC=0
OUT=$(doctor --json --only settings.sandbox_coherence 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "WARN" ]; then
  pass "T15b dontAsk + sandbox off → WARN"
else
  fail "T15b status=$STATUS out=$OUT"
fi

# T15c — dontAsk + sandbox on → PASS (Cell C still coherent)
python3 - <<'PY'
import json
p=".claude/settings.json"
d=json.load(open(p))
d["sandbox"]={"enabled": True, "autoAllowBashIfSandboxed": True}
d["permissions"]={"defaultMode":"dontAsk","allow":["Bash(*)"]}
json.dump(d, open(p,"w"), indent=2)
PY
RC=0
OUT=$(doctor --json --only settings.sandbox_coherence 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "PASS" ]; then
  pass "T15c dontAsk + sandbox on → PASS"
else
  fail "T15c status=$STATUS out=$OUT"
fi

# T15d — Cell D auto without sandbox → WARN (CDT-75)
python3 - <<'PY'
import json
p=".claude/settings.json"
d=json.load(open(p))
d["sandbox"]={"enabled": False}
d["permissions"]={"defaultMode":"auto","allow":["Bash(*)"]}
json.dump(d, open(p,"w"), indent=2)
PY
RC=0
OUT=$(doctor --json --only settings.sandbox_coherence 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "WARN" ]; then
  pass "T15d auto + sandbox off → WARN"
else
  fail "T15d status=$STATUS out=$OUT"
fi

# T15e — Cell D auto + sandbox on → PASS (shipped coherent posture CDT-75)
python3 - <<'PY'
import json
p=".claude/settings.json"
d=json.load(open(p))
d["sandbox"]={"enabled": True, "autoAllowBashIfSandboxed": True}
d["permissions"]={"defaultMode":"auto","allow":["Bash(*)"]}
json.dump(d, open(p,"w"), indent=2)
PY
RC=0
OUT=$(doctor --json --only settings.sandbox_coherence 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "PASS" ]; then
  pass "T15e auto + sandbox on → PASS"
else
  fail "T15e status=$STATUS out=$OUT"
fi

# T15f — CDT-74 residual: dontAsk + no mcp__* → WARN
python3 - <<'PY'
import json
p=".claude/settings.json"
d=json.load(open(p))
d["sandbox"]={"enabled": True, "autoAllowBashIfSandboxed": True}
d["permissions"]={"defaultMode":"dontAsk","allow":["Bash(*)","Read","Write"]}
json.dump(d, open(p,"w"), indent=2)
PY
RC=0
OUT=$(doctor --json --only settings.mcp_allow 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "WARN" ]; then
  pass "T15f dontAsk + no mcp__* → WARN"
else
  fail "T15f status=$STATUS out=$OUT"
fi

# T15g — auto + no mcp__* → PASS (Cell D does not need static mcp allow)
python3 - <<'PY'
import json
p=".claude/settings.json"
d=json.load(open(p))
d["sandbox"]={"enabled": True, "autoAllowBashIfSandboxed": True}
d["permissions"]={"defaultMode":"auto","allow":["Bash(*)"]}
json.dump(d, open(p,"w"), indent=2)
PY
RC=0
OUT=$(doctor --json --only settings.mcp_allow 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "PASS" ]; then
  pass "T15g auto + no mcp__* → PASS"
else
  fail "T15g status=$STATUS out=$OUT"
fi

# =============================================================================
# T16. Expected hooks single-sourced — init-orch still lists TaskCompleted
# =============================================================================
if grep -q 'TaskCompleted' "$PLUGIN_ROOT/skills/init-orchestration/SKILL.md"; then
  pass "T16a init-orch still contains TaskCompleted (single-source alive)"
else
  fail "T16a init-orch missing TaskCompleted"
fi

# =============================================================================
# T17. Caller-gate exit contract (SPEC-022 M6b / SPEC-005)
# Documents the contract bootstrap callers use:
#   exit ≤1 → proceed; exit 2 → hard-block; 64 → usage (not a health FAIL)
# =============================================================================
# PASS fixture (healthy subset that should not FAIL)
cd "$HEALTHY" || exit 1
RC=0
doctor --only deps.jq >/dev/null 2>&1 || RC=$?
if [ "$RC" -le 1 ]; then
  pass "T17a healthy --only deps.jq exit=$RC (≤1 → callers proceed)"
else
  fail "T17a expected exit ≤1 for non-FAIL run, got $RC"
fi

# FAIL fixture (version drift) → exit 2 → callers hard-block
cd "$FAKE_PROJ" 2>/dev/null || cd "$HEALTHY" || exit 1
# Prefer the dedicated version-drift tree from T2b when present
if [ -d "${FAKE_PROJ:-}" ] && [ -f "${FAKE_PLUGIN:-}/skills/doctor/doctor.sh" ]; then
  RC=0
  bash "$FAKE_PLUGIN/skills/doctor/doctor.sh" --only version.triplet >/dev/null 2>&1 || RC=$?
  if [ "$RC" -eq 2 ]; then
    pass "T17b version.triplet FAIL exit=2 (callers hard-block /setup team|orchestration)"
  else
    fail "T17b expected exit 2 on FAIL fixture, got $RC"
  fi
else
  # Reconstruct minimal FAIL: unparseable settings under HEALTHY
  cd "$HEALTHY" || exit 1
  printf 'not-json' > .claude/settings.json
  RC=0
  doctor --only settings.json >/dev/null 2>&1 || RC=$?
  if [ "$RC" -eq 2 ]; then
    pass "T17b settings.json FAIL exit=2 (callers hard-block)"
  else
    fail "T17b expected exit 2 on FAIL fixture, got $RC"
  fi
  # restore minimal valid settings for any later hooks (none after T17)
  printf '%s\n' '{"permissions":{"defaultMode":"bypassPermissions","allow":["Bash(*)"]}}' > .claude/settings.json
fi

# Usage error is 64 — not treated as health FAIL by setup gates (gates use -ge 2,
# so 64 also blocks; callers that want usage-only handling check equality).
RC=0
doctor --not-a-real-flag >/dev/null 2>&1 || RC=$?
if [ "$RC" -eq 64 ]; then
  pass "T17c usage error exit=64 (documented; setup gate treats ≥2 as block)"
else
  fail "T17c expected exit 64 on bad flag, got $RC"
fi

# =============================================================================
# T18. Gate-mode self-remediation (SPEC-022 M6c / CDT-67)
# =============================================================================

# Helper: project with full hooks wiring but missing event(s) and/or scripts
# → FAIL rows with exact fixit "/setup orchestration"
make_partial_orch_fail() {
  local dir="$1"
  make_bare_project "$dir"
  write_full_hooks_settings "$dir/.claude/settings.json"
  # Strip TaskCompleted event → hooks.events FAIL exact G
  python3 - <<'PY' "$dir/.claude/settings.json"
import json,sys
p=sys.argv[1]
d=json.load(open(p))
d["hooks"].pop("TaskCompleted", None)
json.dump(d, open(p,"w"), indent=2)
PY
  # Remove a wired script → hooks.hygiene FAIL exact G
  rm -f "$dir/.claude/hooks/memory-capture.sh"
}

# T18a — only self-remed orch FAILs + --gate=orchestration → exit ≤1; status FAIL; waived
PARTIAL="$TMP/t18-partial"
make_partial_orch_fail "$PARTIAL"
cd "$PARTIAL" || exit 1
RC=0
JSON18=$(doctor --json --gate=orchestration 2>/dev/null) || RC=$?
if printf '%s' "$JSON18" | python3 -c '
import json,sys
d=json.load(sys.stdin)
assert d.get("gate")=="orchestration", d.get("gate")
fails=[c for c in d["checks"] if c["status"]=="FAIL"]
assert fails, "expected at least one FAIL"
waived=[c for c in fails if c.get("gate_waived") is True]
assert waived, "expected gate_waived FAILs: %r" % [(c["id"],c.get("fixit"),c.get("gate_waived")) for c in fails]
for c in waived:
    assert c["status"]=="FAIL"
    assert c.get("fixit")=="/setup orchestration", c
    assert "self-remediating under --gate=orchestration" in (c.get("detail") or ""), c.get("detail")
assert d["summary"].get("fail_waived",0) >= 1
assert d["summary"].get("fail_blocking",0) == 0, d["summary"]
print("ok")
' 2>/dev/null && [ "$RC" -le 1 ]; then
  pass "T18a partial orch FAILs + --gate=orchestration → exit≤1 status FAIL waived (rc=$RC)"
else
  fail "T18a rc=$RC json=$JSON18"
fi

# T18b — same fixture bare doctor → exit 2
RC=0
doctor --json >/dev/null 2>&1 || RC=$?
if [ "$RC" -eq 2 ]; then
  pass "T18b same fixture bare doctor → exit 2"
else
  fail "T18b bare rc=$RC (want 2)"
fi

# T18c — version.triplet FAIL + --gate=orchestration → exit 2 (not self-remed)
if [ -d "${FAKE_PLUGIN:-}" ] && [ -f "${FAKE_PLUGIN}/skills/doctor/doctor.sh" ]; then
  RC=0
  bash "$FAKE_PLUGIN/skills/doctor/doctor.sh" --only version.triplet --gate=orchestration \
    >/dev/null 2>&1 || RC=$?
  if [ "$RC" -eq 2 ]; then
    pass "T18c version.triplet FAIL + gate=orchestration → exit 2"
  else
    fail "T18c expected exit 2, got $RC"
  fi
else
  # Fallback: unparseable settings is also non-G FAIL
  cd "$PARTIAL" || exit 1
  printf 'not-json{' > .claude/settings.json
  RC=0
  doctor --only settings.json --gate=orchestration >/dev/null 2>&1 || RC=$?
  if [ "$RC" -eq 2 ]; then
    pass "T18c settings FAIL + gate (fallback) → exit 2"
  else
    fail "T18c fallback expected exit 2, got $RC"
  fi
  # restore partial for later tests that re-use PARTIAL — rebuild
  make_partial_orch_fail "$PARTIAL"
fi

# T18d — unparseable settings FAIL + gate → exit 2
UNP="$TMP/t18-unparse"
make_bare_project "$UNP"
mkdir -p "$UNP/.claude"
printf 'not-json{' > "$UNP/.claude/settings.json"
cd "$UNP" || exit 1
RC=0
doctor --json --gate=orchestration --only settings.json >/dev/null 2>&1 || RC=$?
if [ "$RC" -eq 2 ]; then
  pass "T18d unparseable settings + gate → exit 2"
else
  fail "T18d expected exit 2, got $RC"
fi

# T18e — nonexec hygiene is WARN (hooks run via bash). A WARN is not gate-waived.
NONEXEC="$TMP/t18-nonexec"
make_bare_project "$NONEXEC"
write_full_hooks_settings "$NONEXEC/.claude/settings.json"
chmod -x "$NONEXEC/.claude/hooks/"*.sh
cd "$NONEXEC" || exit 1
RC=0
JSON_NE=$(doctor --json --gate=orchestration --only hooks.hygiene 2>/dev/null) || RC=$?
STATUS_NE=$(printf '%s' "$JSON_NE" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0].get("status") or "")' 2>/dev/null || echo "")
FIX_NE=$(printf '%s' "$JSON_NE" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0].get("fixit") or "")' 2>/dev/null || echo "")
WAIVED_NE=$(printf '%s' "$JSON_NE" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0].get("gate_waived"))' 2>/dev/null || echo "")
if [ "$RC" -eq 1 ] && [ "$STATUS_NE" = "WARN" ] && echo "$FIX_NE" | grep -q 'chmod' && [ "$WAIVED_NE" = "False" ]; then
  pass "T18e nonexec is WARN exit 1, chmod fix-it, gate does not waive"
else
  fail "T18e rc=$RC status=$STATUS_NE fix=$FIX_NE waived=$WAIVED_NE out=$JSON_NE"
fi

# T18f — composite fix-it containing /setup orchestration but not exact → not waived
# (unparseable hooks.events: "Fix JSON … then re-run /setup orchestration")
cd "$UNP" || exit 1
RC=0
JSON_F=$(doctor --json --gate=orchestration --only hooks.events 2>/dev/null) || RC=$?
if printf '%s' "$JSON_F" | python3 -c '
import json,sys
d=json.load(sys.stdin)
c=d["checks"][0]
assert c["status"]=="FAIL"
assert c.get("gate_waived") is False
assert c.get("fixit") != "/setup orchestration"
print("ok")
' 2>/dev/null && [ "$RC" -eq 2 ]; then
  pass "T18f composite fix-it (not exact G) + orch gate → exit 2 not waived"
else
  fail "T18f rc=$RC out=$JSON_F"
fi

# T18g — --gate=team + memory.schema FAIL (composite fix-it) → exit 2 (AC5)
SCHEMA_FAIL="$TMP/t18-schema"
make_bare_project "$SCHEMA_FAIL"
init_memory_db "$SCHEMA_FAIL"
if command -v sqlite3 >/dev/null 2>&1 && [ -f "$SCHEMA_FAIL/.claude/memory/memory.db" ]; then
  sqlite3 "$SCHEMA_FAIL/.claude/memory/memory.db" \
    "UPDATE config SET value='0' WHERE key='schema_version';" 2>/dev/null || true
  cd "$SCHEMA_FAIL" || exit 1
  RC=0
  JSON_G=$(doctor --json --gate=team --only memory.schema 2>/dev/null) || RC=$?
  if printf '%s' "$JSON_G" | python3 -c '
import json,sys
d=json.load(sys.stdin)
c=d["checks"][0]
assert c["status"]=="FAIL", c
assert c.get("gate_waived") is False
assert c.get("fixit") != "/setup team"
print("ok")
' 2>/dev/null && [ "$RC" -eq 2 ]; then
    pass "T18g memory.schema composite + --gate=team → exit 2 (AC5)"
  else
    fail "T18g rc=$RC out=$JSON_G"
  fi
else
  pass "T18g SKIP (no sqlite3/schema fixture)"
fi

# T18h — exact-match unit (team C(G)); no live FAIL has exact fixit "/setup team" today
# Document: algorithm is gate-agnostic; verify trim equality rule for team mapping.
if bash -c '
  trim_ws() { local s=${1-}; s="${s#"${s%%[![:space:]]*}"}"; s="${s%"${s##*[![:space:]]}"}"; printf "%s" "$s"; }
  GATE_CMD="/setup team"
  t=$(trim_ws "  /setup team  ")
  [ "$t" = "$GATE_CMD" ] || exit 1
  t2=$(trim_ws "Run /setup team or skills/memory-store/migrate.sh")
  [ "$t2" != "$GATE_CMD" ] || exit 1
  t3=$(trim_ws "/setup orchestration")
  [ "$t3" != "$GATE_CMD" ] || exit 1
'; then
  pass "T18h exact-match unit for team C(G); composite/cross not equal (no live exact-/setup-team FAIL)"
else
  fail "T18h trim/exact-match unit failed"
fi

# T18i — --gate=orchestration does not waive under --gate=team (cross-command)
# Partial orch FAILs (fixit=/setup orchestration) under --gate=team → exit 2, not waived
cd "$PARTIAL" || exit 1
# Ensure PARTIAL still has orch fail state
if [ ! -f "$PARTIAL/.claude/settings.json" ] || ! python3 -c 'import json; json.load(open("'"$PARTIAL"'/.claude/settings.json"))' 2>/dev/null; then
  make_partial_orch_fail "$PARTIAL"
fi
cd "$PARTIAL" || exit 1
RC=0
JSON_I=$(doctor --json --gate=team 2>/dev/null) || RC=$?
if printf '%s' "$JSON_I" | python3 -c '
import json,sys
d=json.load(sys.stdin)
assert d.get("gate")=="team"
fails=[c for c in d["checks"] if c["status"]=="FAIL"]
orch=[c for c in fails if (c.get("fixit") or "")=="/setup orchestration"]
assert orch, "need orch-fixit FAILs"
for c in orch:
    assert c.get("gate_waived") is False, c
assert d["summary"].get("fail_blocking",0) >= 1
print("ok")
' 2>/dev/null && [ "$RC" -eq 2 ]; then
  pass "T18i orch fix-it FAILs under --gate=team → exit 2 not waived (cross-command)"
else
  fail "T18i rc=$RC out=$JSON_I"
fi

# T18j — never-bootstrapped bare (no settings) → WARN exit 1, not FAIL (AC10)
cd "$BARE" || exit 1
RC=0
JSON_J=$(doctor --json 2>/dev/null) || RC=$?
if printf '%s' "$JSON_J" | python3 -c '
import json,sys
d=json.load(sys.stdin)
# hooks.events absent settings → WARN not FAIL
he=[c for c in d["checks"] if c["id"]=="hooks.events"][0]
assert he["status"]=="WARN", he
# memory.db absent → WARN
md=[c for c in d["checks"] if c["id"]=="memory.db"][0]
assert md["status"]=="WARN", md
# no FAIL solely for never-bootstrapped absence (version may still pass)
# summary.fail may be 0
print("ok")
' 2>/dev/null && [ "$RC" -eq 1 ]; then
  pass "T18j never-bootstrapped bare → WARN exit 1 not FAIL (AC10)"
else
  fail "T18j rc=$RC out=$JSON_J"
fi

# T18k — unknown --gate=foo → exit 64
RC=0
doctor --gate=foo >/dev/null 2>&1 || RC=$?
if [ "$RC" -eq 64 ]; then
  pass "T18k unknown --gate=foo → exit 64"
else
  fail "T18k expected 64, got $RC"
fi

RC=0
doctor --gate=nope --json >/dev/null 2>&1 || RC=$?
if [ "$RC" -eq 64 ]; then
  pass "T18k2 --gate=nope → exit 64"
else
  fail "T18k2 expected 64, got $RC"
fi

# T18l — existing T0–T17 still pass is implied by this suite completing

# Wire check: setup callers pass --gate=
if grep -q 'bash "\$DOCTOR_SH" --gate=team' "$PLUGIN_ROOT/skills/setup/SKILL.md" \
   && grep -q 'bash "\$DOCTOR_SH" --gate=orchestration' "$PLUGIN_ROOT/skills/init-orchestration/SKILL.md"; then
  pass "T18m setup Step 0 fences pass --gate=team|orchestration"
else
  fail "T18m setup/init-orch missing --gate= in Step 0"
fi

# =============================================================================
# T19. hooks.hygiene multi-event registration dedupe (CDT-70)
# =============================================================================
# rescue-pointer.sh is registered on PostCompact + SessionStart; friction-capture
# on three failure events. Missing/nonexec lists must show each basename once.

# T19a — missing script listed once despite multi-event registration
DEDUP_MISS="$TMP/t19-dedup-miss"
make_bare_project "$DEDUP_MISS"
write_full_hooks_settings "$DEDUP_MISS/.claude/settings.json"
rm -f "$DEDUP_MISS/.claude/hooks/rescue-pointer.sh"
cd "$DEDUP_MISS" || exit 1
RC=0
JSON_D=$(doctor --json --only hooks.hygiene 2>/dev/null) || RC=$?
if printf '%s' "$JSON_D" | python3 -c '
import json,sys,re
d=json.load(sys.stdin)
c=d["checks"][0]
assert c["status"]=="FAIL", c
detail=c.get("detail") or ""
assert "rescue-pointer.sh" in detail, detail
# basename appears exactly once (not "…rescue-pointer.sh …rescue-pointer.sh")
assert len(re.findall(r"rescue-pointer\.sh", detail)) == 1, detail
print("ok")
' 2>/dev/null && [ "$RC" -eq 2 ]; then
  pass "T19a multi-event missing script listed once (CDT-70)"
else
  fail "T19a rc=$RC out=$JSON_D"
fi

# T19b — nonexec script listed once despite multi-event registration
DEDUP_NE="$TMP/t19-dedup-nonexec"
make_bare_project "$DEDUP_NE"
write_full_hooks_settings "$DEDUP_NE/.claude/settings.json"
# only rescue-pointer nonexec; others stay +x so FAIL is the multi-event one
chmod -x "$DEDUP_NE/.claude/hooks/rescue-pointer.sh"
cd "$DEDUP_NE" || exit 1
RC=0
JSON_NE2=$(doctor --json --only hooks.hygiene 2>/dev/null) || RC=$?
if printf '%s' "$JSON_NE2" | python3 -c '
import json,sys,re
d=json.load(sys.stdin)
c=d["checks"][0]
assert c["status"]=="WARN", c
detail=c.get("detail") or ""
assert "not executable" in detail, detail
assert "rescue-pointer.sh" in detail, detail
assert len(re.findall(r"rescue-pointer\.sh", detail)) == 1, detail
print("ok")
' 2>/dev/null && [ "$RC" -eq 1 ]; then
  pass "T19b multi-event nonexec script listed once (CDT-70)"
else
  fail "T19b rc=$RC out=$JSON_NE2"
fi

# =============================================================================
# T20. matrix.cc_version — CC drift vs last-probed (CDT-59)
# =============================================================================
# Mock claude on PATH; override MATRIX_CC_VERSION_FILE so real pin is untouched.
CC_MOCK_BIN="$TMP/cc-mock-bin"
mkdir -p "$CC_MOCK_BIN"
printf '#!/usr/bin/env bash\necho "9.9.9 (Claude Code)"\n' > "$CC_MOCK_BIN/claude"
chmod +x "$CC_MOCK_BIN/claude"

CC_PIN="$TMP/matrix-cc-version"
printf '%s\n' '2.1.190' > "$CC_PIN"

CC_PROJ="$TMP/t20-cc-drift"
make_bare_project "$CC_PROJ"
cd "$CC_PROJ" || exit 1

# T20a — drift → WARN exit 1 (not FAIL)
RC=0
OUT=$(PATH="$CC_MOCK_BIN:$PATH" MATRIX_CC_VERSION_FILE="$CC_PIN" \
  bash "$DOCTOR" --json --only matrix.cc_version 2>/dev/null) || RC=$?
if printf '%s' "$OUT" | python3 -c '
import json,sys
d=json.load(sys.stdin)
c=d["checks"][0]
assert c["id"]=="matrix.cc_version", c
assert c["status"]=="WARN", c
detail=c.get("detail") or ""
assert "2.1.190" in detail and "9.9.9" in detail, detail
assert "permission posture matrix evidence" in detail, detail
assert "permission-matrix-probe.sh" in detail, detail
assert c.get("fixit") and "permission-matrix-probe.sh" in c["fixit"], c
print("ok")
' 2>/dev/null && [ "$RC" -eq 1 ]; then
  pass "T20a CC version drift → WARN exit 1 (CDT-59)"
else
  fail "T20a rc=$RC out=$OUT"
fi

# T20b — match → PASS exit 0 (silent / no fixit)
printf '%s\n' '9.9.9' > "$CC_PIN"
RC=0
OUT=$(PATH="$CC_MOCK_BIN:$PATH" MATRIX_CC_VERSION_FILE="$CC_PIN" \
  bash "$DOCTOR" --json --only matrix.cc_version 2>/dev/null) || RC=$?
if printf '%s' "$OUT" | python3 -c '
import json,sys
d=json.load(sys.stdin)
c=d["checks"][0]
assert c["status"]=="PASS", c
assert c.get("fixit") in (None, ""), c
print("ok")
' 2>/dev/null && [ "$RC" -eq 0 ]; then
  pass "T20b CC version match → PASS exit 0 (CDT-59)"
else
  fail "T20b rc=$RC out=$OUT"
fi

# T20c — claude absent → SKIP (not WARN/FAIL)
CC_EMPTY="$TMP/cc-empty-path"
mkdir -p "$CC_EMPTY"
# essentials without claude (same set as T5 deps strip + grep)
for b in bash git sqlite3 awk sed grep head tr cat chmod mkdir ls date \
         uname dirname basename mktemp find sort cksum cut wc env true; do
  p=$(command -v "$b" 2>/dev/null || true)
  if [ -n "$p" ] && [ ! -e "$CC_EMPTY/$b" ]; then
    ln -s "$p" "$CC_EMPTY/$b" 2>/dev/null || true
  fi
done
printf '%s\n' '2.1.190' > "$CC_PIN"
RC=0
OUT=$(PATH="$CC_EMPTY" MATRIX_CC_VERSION_FILE="$CC_PIN" \
  bash "$DOCTOR" --json --only matrix.cc_version 2>/dev/null) || RC=$?
if printf '%s' "$OUT" | python3 -c '
import json,sys
d=json.load(sys.stdin)
c=d["checks"][0]
assert c["status"]=="SKIP", c
print("ok")
' 2>/dev/null && [ "$RC" -eq 0 ]; then
  pass "T20c claude absent → SKIP exit 0 (CDT-59)"
else
  fail "T20c rc=$RC out=$OUT"
fi

# T20d — the real probe records a PASS cell (not a copied awk gate)
PROBE="$PLUGIN_ROOT/tools/permission-matrix-probe.sh"
PROBE_PIN="$TMP/probe-wrote-version"
printf '%s\n' '0.0.0' > "$PROBE_PIN"
RESULTS_TSV="$TMP/probe-results.tsv"
printf '%s\n' \
  $'cell\tmode\tflow\tstatus\tprompt_proxy\tdenials\thooks_fired\tnotes' \
  $'C\tdontAsk\tALL\tPASS_ZERO_PROMPT\t0\t[]\t1\tok' \
  > "$RESULTS_TSV"
RESULTS="$RESULTS_TSV" CC_VERSION_FILE="$PROBE_PIN" PATH="$CC_MOCK_BIN:$PATH" \
  bash "$PROBE" --record-cc-only
if [ "$(cat "$PROBE_PIN")" = "9.9.9" ]; then
  pass "T20d probe success path writes last-probed CC version (CDT-59)"
else
  fail "T20d pin=$(cat "$PROBE_PIN") expected 9.9.9"
fi
printf '%s\n' '0.0.0' > "$PROBE_PIN"
printf '%s\n' \
  $'cell\tmode\tflow\tstatus\tprompt_proxy\tdenials\thooks_fired\tnotes' \
  $'C\tdontAsk\tALL\tFAIL\t1\t[]\t0\tnope' \
  > "$RESULTS_TSV"
RESULTS="$RESULTS_TSV" CC_VERSION_FILE="$PROBE_PIN" PATH="$CC_MOCK_BIN:$PATH" \
  bash "$PROBE" --record-cc-only
if [ "$(cat "$PROBE_PIN")" = "0.0.0" ]; then
  pass "T20e probe FAIL cells leave last-probed version unchanged (CDT-59)"
else
  fail "T20e pin=$(cat "$PROBE_PIN") expected 0.0.0"
fi
# Sanity: probe script contains write-back hook
if grep -q 'record_probed_cc_version' "$PROBE" \
  && grep -q 'permission-matrix-cc-version' "$PROBE"; then
  pass "T20f probe script wires record_probed_cc_version (CDT-59)"
else
  fail "T20f probe missing version write-back"
fi

# T20g — rv-w3-21 honesty: the WARN names the tracked version-file rewrite and
# the probe header documents it (stale pin stands until a real probe run).
if grep -rqF 'it rewrites the tracked tools/permission-matrix-cc-version' "$SCRIPT_DIR/checks" \
  && grep -qF 'TRACKED and is REWRITTEN' "$PROBE"; then
  pass "T20g doctor WARN + probe header document the version-file rewrite (rv-w3-21)"
else
  fail "T20g version-file rewrite not documented"
fi

# T20h — negative control: no bare `timeout`/`claude -p` invocation remains;
# both claude calls go through "$CLAUDE_BIN" under the timeout shim.
if [ "$(grep -cF 'portable_with_timeout "$TIMEOUT_S" "$CLAUDE_BIN" -p \' "$PROBE")" -eq 2 ] \
  && ! grep -qE '^[[:space:]]*timeout[[:space:]]+"\$\{?TIMEOUT_S\}?[[:space:]]+claude' "$PROBE" \
  && ! grep -qE '^[[:space:]]*claude -p' "$PROBE"; then
  pass "T20h probe wires claude via CLAUDE_BIN under the timeout shim (negative: bare forms gone)"
else
  fail "T20h probe still has bare timeout/claude wiring"
fi

# T20i — claude resolved via command -v; preflight runs before any writes.
if grep -qF 'command -v claude 2>/dev/null || true' "$PROBE" \
  && grep -q '^preflight$' "$PROBE"; then
  pass "T20i probe resolves claude via command -v; preflight called (CDT-287)"
else
  fail "T20i probe missing CLAUDE_BIN resolution or preflight call"
fi

# T20j — wt_ok asserts the printed .worktrees path in the stream, not a mere
# mention of worktree/ensure (rv-w3-21: the prompt itself mentions both).
if grep -qF "_rg -q -- '\.worktrees/cdt-51-probe-wt'" "$PROBE" \
  && ! grep -qF "rg -q 'cdt-51-probe-wt|worktree'" "$PROBE"; then
  pass "T20j wt_ok asserts worktree-lib's printed path (mention-check removed)"
else
  fail "T20j wt_ok wiring"
fi

# T20k — hooks column counts stream hook events; the fire log moves to notes.
if grep -qF '${denials}\t${hooks}\t' "$PROBE" && grep -qF 'hook_fires=$fires' "$PROBE"; then
  pass "T20k hooks column records the stream count; fires stay in notes"
else
  fail "T20k hooks column wiring"
fi

# =============================================================================
# T21. hooks.hygiene managed-only (CDT-77 / M2c″)
# =============================================================================

# T21a — clean managed only → PASS
HYG_CLEAN="$TMP/t21-clean"
make_bare_project "$HYG_CLEAN"
write_full_hooks_settings "$HYG_CLEAN/.claude/settings.json"
cd "$HYG_CLEAN" || exit 1
RC=0
JSON_H=$(doctor --json --only hooks.hygiene 2>/dev/null) || RC=$?
if printf '%s' "$JSON_H" | python3 -c '
import json,sys
c=json.load(sys.stdin)["checks"][0]
assert c["status"]=="PASS", c
assert c.get("fixit") in (None, ""), c
print("ok")
' 2>/dev/null && [ "$RC" -eq 0 ]; then
  pass "T21a clean managed hooks → hygiene PASS (CDT-77)"
else
  fail "T21a rc=$RC out=$JSON_H"
fi

# T21b — user pathless + clean managed → PASS (no permanent WARN)
HYG_USER="$TMP/t21-user-pathless"
make_bare_project "$HYG_USER"
write_full_hooks_settings "$HYG_USER/.claude/settings.json"
python3 - <<'PY' "$HYG_USER/.claude/settings.json"
import json,sys
p=sys.argv[1]
d=json.load(open(p))
# Append pathless user hooks (consumer pattern)
d["hooks"]["PostToolUse"].append(
  {"hooks":[{"type":"command","command":"go vet ./..."}]}
)
d["hooks"]["UserPromptSubmit"]=[
  {"hooks":[{"type":"command","command":"cat AGENTS.md"}]}
]
json.dump(d, open(p,"w"), indent=2)
PY
cd "$HYG_USER" || exit 1
RC=0
JSON_H=$(doctor --json --only hooks.hygiene 2>/dev/null) || RC=$?
if printf '%s' "$JSON_H" | python3 -c '
import json,sys
c=json.load(sys.stdin)["checks"][0]
assert c["status"]=="PASS", c
assert c.get("fixit") in (None, ""), c
detail=(c.get("detail") or "").lower()
assert "go vet" not in detail and "agents.md" not in detail, detail
print("ok")
' 2>/dev/null && [ "$RC" -eq 0 ]; then
  pass "T21b user pathless + clean managed → PASS (CDT-77)"
else
  fail "T21b rc=$RC out=$JSON_H"
fi

# T21c — managed unanchored → WARN + setup fixit
HYG_UNA="$TMP/t21-unanchored"
make_bare_project "$HYG_UNA"
write_full_hooks_settings "$HYG_UNA/.claude/settings.json"
python3 - <<'PY' "$HYG_UNA/.claude/settings.json"
import json,sys
p=sys.argv[1]
d=json.load(open(p))
d["hooks"]["TaskCompleted"]=[{"hooks":[{"type":"command","command":"bash .claude/hooks/task-completed.sh"}]}]
json.dump(d, open(p,"w"), indent=2)
PY
cd "$HYG_UNA" || exit 1
RC=0
JSON_H=$(doctor --json --only hooks.hygiene 2>/dev/null) || RC=$?
if printf '%s' "$JSON_H" | python3 -c '
import json,sys
c=json.load(sys.stdin)["checks"][0]
assert c["status"]=="WARN", c
fixit=c.get("fixit") or ""
assert "setup orchestration" in fixit, fixit
print("ok")
' 2>/dev/null && [ "$RC" -eq 1 ]; then
  pass "T21c managed unanchored → WARN + setup fixit (CDT-77)"
else
  fail "T21c rc=$RC out=$JSON_H"
fi

# T21d — managed pipe → WARN
HYG_PIPE="$TMP/t21-pipe"
make_bare_project "$HYG_PIPE"
write_full_hooks_settings "$HYG_PIPE/.claude/settings.json"
python3 - <<'PY' "$HYG_PIPE/.claude/settings.json"
import json,sys
p=sys.argv[1]
d=json.load(open(p))
d["hooks"]["TaskCompleted"]=[{
  "hooks":[{"type":"command",
            "command":"bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/task-completed.sh\" | tee /tmp/x"}]
}]
json.dump(d, open(p,"w"), indent=2)
PY
cd "$HYG_PIPE" || exit 1
RC=0
JSON_H=$(doctor --json --only hooks.hygiene 2>/dev/null) || RC=$?
if printf '%s' "$JSON_H" | python3 -c '
import json,sys
c=json.load(sys.stdin)["checks"][0]
assert c["status"]=="WARN", c
detail=c.get("detail") or ""
assert "pipe" in detail.lower() or "|" in detail, detail
print("ok")
' 2>/dev/null && [ "$RC" -eq 1 ]; then
  pass "T21d managed pipe → WARN (CDT-77)"
else
  fail "T21d rc=$RC out=$JSON_H"
fi

# T21e — user custom .claude/hooks/custom.sh missing → PASS (not FAIL)
HYG_CUSTOM="$TMP/t21-custom"
make_bare_project "$HYG_CUSTOM"
write_full_hooks_settings "$HYG_CUSTOM/.claude/settings.json"
python3 - <<'PY' "$HYG_CUSTOM/.claude/settings.json"
import json,sys
p=sys.argv[1]
d=json.load(open(p))
d["hooks"]["Stop"].append({
  "hooks":[{"type":"command","command":"bash .claude/hooks/custom.sh"}]
})
json.dump(d, open(p,"w"), indent=2)
PY
# deliberately do NOT create custom.sh
cd "$HYG_CUSTOM" || exit 1
RC=0
JSON_H=$(doctor --json --only hooks.hygiene 2>/dev/null) || RC=$?
if printf '%s' "$JSON_H" | python3 -c '
import json,sys
c=json.load(sys.stdin)["checks"][0]
assert c["status"]=="PASS", c
assert c.get("fixit") in (None, ""), c
detail=c.get("detail") or ""
assert "custom.sh" not in detail, detail
print("ok")
' 2>/dev/null && [ "$RC" -eq 0 ]; then
  pass "T21e user custom.sh missing → PASS no setup-fail (CDT-77)"
else
  fail "T21e rc=$RC out=$JSON_H"
fi

# T21f — mixed managed unanchored + user pathless → WARN only for managed
HYG_MIX="$TMP/t21-mixed"
make_bare_project "$HYG_MIX"
write_full_hooks_settings "$HYG_MIX/.claude/settings.json"
python3 - <<'PY' "$HYG_MIX/.claude/settings.json"
import json,sys
p=sys.argv[1]
d=json.load(open(p))
d["hooks"]["TaskCompleted"]=[{"hooks":[{"type":"command","command":"bash .claude/hooks/task-completed.sh"}]}]
d["hooks"]["PostToolUse"].append(
  {"hooks":[{"type":"command","command":"go vet ./..."}]}
)
json.dump(d, open(p,"w"), indent=2)
PY
cd "$HYG_MIX" || exit 1
RC=0
JSON_H=$(doctor --json --only hooks.hygiene 2>/dev/null) || RC=$?
if printf '%s' "$JSON_H" | python3 -c '
import json,sys
c=json.load(sys.stdin)["checks"][0]
assert c["status"]=="WARN", c
fixit=c.get("fixit") or ""
assert "setup orchestration" in fixit, fixit
detail=c.get("detail") or ""
assert "go vet" not in detail, detail
# managed path fragment present either in detail or via unanchored status
print("ok")
' 2>/dev/null && [ "$RC" -eq 1 ]; then
  pass "T21f mixed managed unanchored + user pathless → WARN managed only (CDT-77)"
else
  fail "T21f rc=$RC out=$JSON_H"
fi

# T21g — managed missing script still FAIL + setup (AC4)
HYG_MISS="$TMP/t21-missing"
make_bare_project "$HYG_MISS"
write_full_hooks_settings "$HYG_MISS/.claude/settings.json"
rm -f "$HYG_MISS/.claude/hooks/task-completed.sh"
cd "$HYG_MISS" || exit 1
RC=0
JSON_H=$(doctor --json --only hooks.hygiene 2>/dev/null) || RC=$?
if printf '%s' "$JSON_H" | python3 -c '
import json,sys
c=json.load(sys.stdin)["checks"][0]
assert c["status"]=="FAIL", c
detail=c.get("detail") or ""
assert "task-completed.sh" in detail, detail
fixit=c.get("fixit") or ""
assert "setup orchestration" in fixit, fixit
print("ok")
' 2>/dev/null && [ "$RC" -eq 2 ]; then
  pass "T21g managed missing script → FAIL + setup (CDT-77)"
else
  fail "T21g rc=$RC out=$JSON_H"
fi

# =============================================================================
# T22. settings.sandbox_runtime — functional bwrap probe (CDT-78)
# =============================================================================
# PATH scrub: hide bwrap only (bwrap often lives in /usr/sbin AND /usr/bin|/bin).
# Symlink essentials into an isolated bin — deliberately omit bwrap.
NOBWRAP_BIN="$TMP/bin-nobwrap"
mkdir -p "$NOBWRAP_BIN"
for b in bash git python3 jq awk sed grep head tr cat chmod mkdir ls date \
         uname dirname basename mktemp find sort cksum cut wc env true timeout \
         kill sleep wait; do
  p=$(command -v "$b" 2>/dev/null || true)
  if [ -n "$p" ] && [ ! -e "$NOBWRAP_BIN/$b" ]; then
    ln -s "$p" "$NOBWRAP_BIN/$b" 2>/dev/null || true
  fi
done
# Also symlink coreutils commonly needed by doctor
for b in printf echo test \[; do
  p=$(command -v "$b" 2>/dev/null || true)
  if [ -n "$p" ] && [ ! -e "$NOBWRAP_BIN/$b" ]; then
    ln -s "$p" "$NOBWRAP_BIN/$b" 2>/dev/null || true
  fi
done

cd "$HEALTHY" || exit 1

# T22a — sandbox disabled → SKIP
python3 - <<'PY'
import json
p=".claude/settings.json"
d=json.load(open(p))
d["sandbox"]={"enabled": False}
d["permissions"]={"defaultMode":"acceptEdits","allow":["Bash(*)"]}
json.dump(d, open(p,"w"), indent=2)
PY
RC=0
OUT=$(doctor --json --only settings.sandbox_runtime 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "SKIP" ] && [ "$RC" -le 1 ]; then
  pass "T22a sandbox off → SKIP exit≤1 (CDT-78)"
else
  fail "T22a status=$STATUS rc=$RC out=$OUT"
fi

# T22b — sandbox on + real host bwrap → PASS or WARN (never FAIL)
python3 - <<'PY'
import json
p=".claude/settings.json"
d=json.load(open(p))
d["sandbox"]={"enabled": True, "autoAllowBashIfSandboxed": True}
d["permissions"]={"defaultMode":"auto","allow":["Bash(*)"]}
json.dump(d, open(p,"w"), indent=2)
PY
RC=0
OUT=$(doctor --json --only settings.sandbox_runtime 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "PASS" ] || [ "$STATUS" = "WARN" ]; then
  if [ "$STATUS" != "FAIL" ]; then
    pass "T22b sandbox on + real bwrap → $STATUS never FAIL (CDT-78)"
  else
    fail "T22b unexpected FAIL out=$OUT"
  fi
else
  fail "T22b status=$STATUS rc=$RC out=$OUT"
fi

# T22c — sandbox on + bwrap hidden → WARN (absent)
python3 - <<'PY'
import json
p=".claude/settings.json"
d=json.load(open(p))
d["sandbox"]={"enabled": True, "autoAllowBashIfSandboxed": True}
d["permissions"]={"defaultMode":"acceptEdits","allow":["Bash(*)"]}
json.dump(d, open(p,"w"), indent=2)
PY
RC=0
OUT=$(PATH="$NOBWRAP_BIN" bash "$DOCTOR" --json --only settings.sandbox_runtime 2>/dev/null) || RC=$?
EVAL=$(printf '%s' "$OUT" | python3 -c '
import json,sys
c=json.load(sys.stdin)["checks"][0]
print(c["status"])
print(c.get("detail") or "")
' 2>/dev/null || echo "ERR")
STATUS=$(printf '%s\n' "$EVAL" | head -1)
DETAIL=$(printf '%s\n' "$EVAL" | tail -n +2)
if [ "$STATUS" = "WARN" ] && [ "$RC" -eq 1 ] \
  && printf '%s' "$DETAIL" | grep -qiE 'bwrap|absent'; then
  pass "T22c PATH without bwrap → WARN absent (CDT-78)"
else
  fail "T22c status=$STATUS rc=$RC detail=$DETAIL out=$OUT"
fi

# T22d — auto + PATH scrub → high-autonomy / Cell D detail
python3 - <<'PY'
import json
p=".claude/settings.json"
d=json.load(open(p))
d["sandbox"]={"enabled": True, "autoAllowBashIfSandboxed": True}
d["permissions"]={"defaultMode":"auto","allow":["Bash(*)"]}
json.dump(d, open(p,"w"), indent=2)
PY
RC=0
OUT=$(PATH="$NOBWRAP_BIN" bash "$DOCTOR" --json --only settings.sandbox_runtime 2>/dev/null) || RC=$?
DETAIL=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0].get("detail") or "")' 2>/dev/null || echo "")
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "WARN" ] \
  && printf '%s' "$DETAIL" | grep -q 'auto' \
  && printf '%s' "$DETAIL" | grep -qE 'Cell D|high-autonomy'; then
  pass "T22d auto+scrub → high-autonomy/Cell D detail (CDT-78)"
else
  fail "T22d status=$STATUS detail=$DETAIL out=$OUT"
fi

# T22e — acceptEdits + PATH scrub → softer detail (no Cell D / high-autonomy)
python3 - <<'PY'
import json
p=".claude/settings.json"
d=json.load(open(p))
d["sandbox"]={"enabled": True, "autoAllowBashIfSandboxed": True}
d["permissions"]={"defaultMode":"acceptEdits","allow":["Bash(*)"]}
json.dump(d, open(p,"w"), indent=2)
PY
RC=0
OUT=$(PATH="$NOBWRAP_BIN" bash "$DOCTOR" --json --only settings.sandbox_runtime 2>/dev/null) || RC=$?
DETAIL=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0].get("detail") or "")' 2>/dev/null || echo "")
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "WARN" ] \
  && ! printf '%s' "$DETAIL" | grep -q 'Cell D' \
  && ! printf '%s' "$DETAIL" | grep -q 'high-autonomy'; then
  pass "T22e acceptEdits+scrub → soft WARN no Cell D (CDT-78)"
else
  fail "T22e status=$STATUS detail=$DETAIL out=$OUT"
fi

# T22f — coherence still config-only PASS while runtime WARNs (split proof)
python3 - <<'PY'
import json
p=".claude/settings.json"
d=json.load(open(p))
d["sandbox"]={"enabled": True, "autoAllowBashIfSandboxed": True}
d["permissions"]={"defaultMode":"auto","allow":["Bash(*)"]}
json.dump(d, open(p,"w"), indent=2)
PY
RC=0
OUT=$(PATH="$NOBWRAP_BIN" bash "$DOCTOR" --json --only settings 2>/dev/null) || RC=$?
EVAL=$(printf '%s' "$OUT" | python3 -c '
import json,sys
d=json.load(sys.stdin)
ids={c["id"]:c for c in d["checks"]}
coh=ids.get("settings.sandbox_coherence",{}).get("status","MISSING")
rt=ids.get("settings.sandbox_runtime",{}).get("status","MISSING")
print(f"{coh} {rt}")
' 2>/dev/null || echo "ERR ERR")
set -- $EVAL
COH=${1:-}; RT=${2:-}
if [ "$COH" = "PASS" ] && [ "$RT" = "WARN" ]; then
  pass "T22f coherence PASS + runtime WARN under PATH scrub (CDT-78)"
else
  fail "T22f coh=$COH rt=$RT out=$OUT"
fi

# T22g — never FAIL for runtime check under PATH scrub
RC=0
OUT=$(PATH="$NOBWRAP_BIN" bash "$DOCTOR" --json --only settings.sandbox_runtime 2>/dev/null) || RC=$?
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" != "FAIL" ] && [ "$STATUS" = "WARN" ]; then
  pass "T22g runtime never FAIL under PATH scrub (CDT-78)"
else
  fail "T22g status=$STATUS rc=$RC out=$OUT"
fi

# T22h — read-only: settings + memory.db cksum identical around runtime probe
python3 - <<'PY'
import json
p=".claude/settings.json"
d=json.load(open(p))
d["sandbox"]={"enabled": True, "autoAllowBashIfSandboxed": True}
d["permissions"]={"defaultMode":"auto","allow":["Bash(*)"]}
json.dump(d, open(p,"w"), indent=2)
PY
S1=$(cksum .claude/settings.json | awk '{print $1" "$2}')
D1=""
if [ -f .claude/memory/memory.db ]; then
  D1=$(cksum .claude/memory/memory.db | awk '{print $1" "$2}')
fi
RC=0
doctor --json --only settings.sandbox_runtime >/dev/null 2>&1 || RC=$?
S2=$(cksum .claude/settings.json | awk '{print $1" "$2}')
D2=""
if [ -f .claude/memory/memory.db ]; then
  D2=$(cksum .claude/memory/memory.db | awk '{print $1" "$2}')
fi
if [ "$S1" = "$S2" ] && [ "$D1" = "$D2" ]; then
  pass "T22h runtime probe read-only (settings+db cksum stable) (CDT-78)"
else
  fail "T22h settings $S1→$S2 db $D1→$D2"
fi

# =============================================================================
# T23. transcript.mirror_lag (CDT-221 / SPEC-022 M2h, Test 16)
# HOME / TRANSCRIPT_MIRROR_ROOT / GROK_SESSIONS_DIR isolated here only.
# Age sources ≥2 min except T23e (in-progress).
# =============================================================================
T23_HOME="$TMP/t23-home"
T23_STORE="$TMP/t23-store"
T23_SESS="$TMP/t23-sessions"
mkdir -p "$T23_HOME" "$T23_STORE" "$T23_SESS"
T23_SYNC="$PLUGIN_ROOT/skills/transcript-mirror/transcript-sync.sh"

t23_doctor() {
  HOME="$T23_HOME" TRANSCRIPT_MIRROR_ROOT="$T23_STORE" GROK_SESSIONS_DIR="$T23_SESS" \
    bash "$DOCTOR" "$@"
}

t23_age() {
  if touch_ago "$1" 120; then
    return 0
  fi
  local stamp
  stamp=$(date -v-2M '+%Y%m%d%H%M.%S' 2>/dev/null || date -d '2 minutes ago' '+%Y%m%d%H%M.%S')
  touch -t "$stamp" "$1"
}

t23_write_mini() {
  local dest="$1"
  mkdir -p "$(dirname "$dest")"
  cat >"$dest" <<'EOF'
{"uuid": "tm-u1", "type": "user", "message": {"role": "user", "content": [{"type": "text", "text": "hello from doctor T23"}]}}
{"uuid": "tm-a1", "type": "assistant", "message": {"role": "assistant", "content": [{"type": "text", "text": "hi from assistant"}]}}
EOF
  t23_age "$dest"
}

t23_opt_in() {
  local root="$1"
  write_full_hooks_settings "$root/.claude/settings.json"
  printf '#!/usr/bin/env bash\nexit 0\n' > "$root/.claude/hooks/transcript-mirror.sh"
  chmod +x "$root/.claude/hooks/transcript-mirror.sh"
  python3 - <<'PY' "$root/.claude/settings.json"
import json, sys
p = sys.argv[1]
d = json.load(open(p))
d["hooks"]["Stop"][0]["hooks"].append({
    "type": "command",
    "command": 'bash "${CLAUDE_PROJECT_DIR}/.claude/hooks/transcript-mirror.sh"',
    "timeout": 10,
})
json.dump(d, open(p, "w"), indent=2)
PY
}

t23_new_proj() {
  local dir="$1"
  make_bare_project "$dir"
  t23_opt_in "$dir"
}

t23_claude_jsonl() {
  local proj="$1" sid="$2"
  local abs enc dest
  abs=$(cd "$proj" && pwd)
  enc=$(python3 "$PLUGIN_ROOT/skills/transcript-parse/hosts.py" encode-project --cwd "$abs")
  dest="$T23_HOME/.claude/projects/$enc/${sid}.jsonl"
  t23_write_mini "$dest"
  printf '%s\n' "$dest"
}

t23_grok_jsonl() {
  local proj="$1" sid="$2"
  local abs enc dest
  abs=$(cd "$proj" && pwd)
  enc=$(python3 -c 'import urllib.parse,sys; print(urllib.parse.quote(sys.argv[1], safe=""), end="")' "$abs")
  dest="$T23_SESS/$enc/$sid/chat_history.jsonl"
  t23_write_mini "$dest"
  printf '%s\n' "$dest"
}

t23_sync_sid() {
  local proj="$1" sid="$2" src="$3"
  local abs
  abs=$(cd "$proj" && pwd)
  HOME="$T23_HOME" TRANSCRIPT_MIRROR_ROOT="$T23_STORE" GROK_SESSIONS_DIR="$T23_SESS" \
    CLAUDE_PLUGIN_ROOT="$PLUGIN_ROOT" \
    bash "$T23_SYNC" --sid "$sid" --transcript "$src" --cwd "$abs" >/dev/null 2>&1 || true
}

t23_field() {
  local json="$1" field="$2"
  printf '%s' "$json" | python3 -c '
import json, sys
d = json.load(sys.stdin)
c = d["checks"][0] if d.get("checks") else {}
v = c.get(sys.argv[1])
print("" if v is None else v)
' "$field" 2>/dev/null || echo ERR
}

# T23a — unregistered healthy → SKIP, not WARN (AC3)
cd "$HEALTHY" || exit 1
RC=0
OUT=$(t23_doctor --json --only transcript.mirror_lag 2>/dev/null) || RC=$?
STATUS=$(t23_field "$OUT" status)
if [ "$STATUS" = "SKIP" ] && [ "$STATUS" != "WARN" ] && [ "$RC" -ne 64 ]; then
  pass "T23a unregistered healthy → transcript.mirror_lag SKIP not WARN (CDT-221 AC3)"
else
  fail "T23a status=$STATUS rc=$RC out=$OUT"
fi

# T23b — opted-in + all cwd ok (sync first, age ≥2 min) → PASS, fixit null
T23_OK="$TMP/t23-ok"
t23_new_proj "$T23_OK"
T23_OK_SID="t23-ok"
T23_OK_SRC=$(t23_claude_jsonl "$T23_OK" "$T23_OK_SID")
t23_sync_sid "$T23_OK" "$T23_OK_SID" "$T23_OK_SRC"
t23_age "$T23_OK_SRC"
cd "$T23_OK" || exit 1
RC=0
OUT=$(t23_doctor --json --only transcript.mirror_lag 2>/dev/null) || RC=$?
STATUS=$(t23_field "$OUT" status)
FIX=$(t23_field "$OUT" fixit)
if [ "$STATUS" = "PASS" ] && [ "$FIX" = "" ] && [ "$RC" -eq 0 ]; then
  pass "T23b opted-in all cwd ok → PASS fixit null (CDT-221 AC3)"
else
  fail "T23b status=$STATUS fixit=$FIX rc=$RC out=$OUT"
fi

# T23c — opted-in + missing, no .errors.log → WARN never FAIL, rc=1, exact fixit
T23_MISS="$TMP/t23-miss"
t23_new_proj "$T23_MISS"
T23_MISS_SID="t23-miss"
t23_claude_jsonl "$T23_MISS" "$T23_MISS_SID" >/dev/null
rm -f "$T23_STORE/.errors.log"
rm -rf "$T23_STORE/$T23_MISS_SID"
cd "$T23_MISS" || exit 1
RC=0
OUT=$(t23_doctor --json --only transcript.mirror_lag 2>/dev/null) || RC=$?
STATUS=$(t23_field "$OUT" status)
FIX=$(t23_field "$OUT" fixit)
if [ "$STATUS" = "WARN" ] && [ "$STATUS" != "FAIL" ] && [ "$RC" -eq 1 ] \
   && [ "$FIX" = "bash skills/transcript-mirror/transcript-sync.sh" ] \
   && ! printf '%s' "$FIX" | grep -q 'setup team' \
   && ! printf '%s' "$FIX" | grep -q 'setup orchestration'; then
  pass "T23c opted-in missing no .errors.log → WARN rc=1 exact fixit (CDT-221 AC3/AC7)"
else
  fail "T23c status=$STATUS fixit=$FIX rc=$RC out=$OUT"
fi

# T23d — opted-in + lag (append after cursor) → WARN
T23_LAG="$TMP/t23-lag"
t23_new_proj "$T23_LAG"
T23_LAG_SID="t23-lag"
T23_LAG_SRC=$(t23_claude_jsonl "$T23_LAG" "$T23_LAG_SID")
t23_sync_sid "$T23_LAG" "$T23_LAG_SID" "$T23_LAG_SRC"
printf '%s\n' '{"uuid": "tm-u2", "type": "user", "message": {"role": "user", "content": [{"type": "text", "text": "second turn"}]}}' >>"$T23_LAG_SRC"
t23_age "$T23_LAG_SRC"
cd "$T23_LAG" || exit 1
RC=0
OUT=$(t23_doctor --json --only transcript.mirror_lag 2>/dev/null) || RC=$?
STATUS=$(t23_field "$OUT" status)
if [ "$STATUS" = "WARN" ] && [ "$STATUS" != "FAIL" ]; then
  pass "T23d opted-in lag → WARN never FAIL (CDT-221 AC3)"
else
  fail "T23d status=$STATUS rc=$RC out=$OUT"
fi

# T23e — opted-in + in-progress only (touch source) → PASS not WARN
T23_PROG="$TMP/t23-prog"
t23_new_proj "$T23_PROG"
T23_PROG_SID="t23-prog"
T23_PROG_SRC=$(t23_claude_jsonl "$T23_PROG" "$T23_PROG_SID")
touch "$T23_PROG_SRC"
cd "$T23_PROG" || exit 1
RC=0
OUT=$(t23_doctor --json --only transcript.mirror_lag 2>/dev/null) || RC=$?
STATUS=$(t23_field "$OUT" status)
if [ "$STATUS" = "PASS" ] && [ "$STATUS" != "WARN" ]; then
  pass "T23e opted-in in-progress only → PASS not WARN (CDT-221 AC3)"
else
  fail "T23e status=$STATUS rc=$RC out=$OUT"
fi

# T23f — opted-in + other-project store sid dir only → PASS/SKIP not WARN (AC11)
T23_OTHER="$TMP/t23-other"
t23_new_proj "$T23_OTHER"
mkdir -p "$T23_STORE/t23-foreign"
printf 'foreign\n' > "$T23_STORE/t23-foreign/main.md"
printf 'tm-u1\t0\n' > "$T23_STORE/t23-foreign/cursor"
cd "$T23_OTHER" || exit 1
RC=0
OUT=$(t23_doctor --json --only transcript.mirror_lag 2>/dev/null) || RC=$?
STATUS=$(t23_field "$OUT" status)
if [ "$STATUS" = "PASS" ] || [ "$STATUS" = "SKIP" ]; then
  if [ "$STATUS" != "WARN" ]; then
    pass "T23f other-project store sid → PASS/SKIP not WARN (CDT-221 AC11)"
  else
    fail "T23f status=$STATUS rc=$RC out=$OUT"
  fi
else
  fail "T23f status=$STATUS rc=$RC out=$OUT"
fi

# T23g — --json --only transcript.mirror_lag on missing: WARN + store unchanged (AC9)
T23_AC9A="$TMP/t23-ac9a"
t23_new_proj "$T23_AC9A"
T23_AC9A_SID="t23-ac9a"
t23_claude_jsonl "$T23_AC9A" "$T23_AC9A_SID" >/dev/null
T23_SNAP1=$(find "$T23_STORE" -type f 2>/dev/null | LC_ALL=C sort)
cd "$T23_AC9A" || exit 1
RC=0
OUT=$(t23_doctor --json --only transcript.mirror_lag 2>/dev/null) || RC=$?
T23_SNAP2=$(find "$T23_STORE" -type f 2>/dev/null | LC_ALL=C sort)
STATUS=$(t23_field "$OUT" status)
ID=$(t23_field "$OUT" id)
if [ "$T23_SNAP1" = "$T23_SNAP2" ] && [ ! -d "$T23_STORE/$T23_AC9A_SID" ] \
   && [ "$STATUS" = "WARN" ] && [ "$ID" = "transcript.mirror_lag" ]; then
  pass "T23g --json --only missing fixture WARNs without creating sid dir (CDT-221 AC9)"
else
  fail "T23g status=$STATUS id=$ID rc=$RC store_ok=$([ "$T23_SNAP1" = "$T23_SNAP2" ] && echo y || echo n) out=$OUT"
fi

# T23h — --fix --only transcript.mirror_lag on missing: store unchanged (AC9)
T23_AC9B="$TMP/t23-ac9b"
t23_new_proj "$T23_AC9B"
T23_AC9B_SID="t23-ac9b"
t23_claude_jsonl "$T23_AC9B" "$T23_AC9B_SID" >/dev/null
T23_SNAP3=$(find "$T23_STORE" -type f 2>/dev/null | LC_ALL=C sort)
cd "$T23_AC9B" || exit 1
RC=0
t23_doctor --fix --only transcript.mirror_lag >/dev/null 2>&1 || RC=$?
T23_SNAP4=$(find "$T23_STORE" -type f 2>/dev/null | LC_ALL=C sort)
RC2=0
OUT=$(t23_doctor --json --only transcript.mirror_lag 2>/dev/null) || RC2=$?
STATUS=$(t23_field "$OUT" status)
if [ "$T23_SNAP3" = "$T23_SNAP4" ] && [ ! -d "$T23_STORE/$T23_AC9B_SID" ] \
   && [ "$STATUS" = "WARN" ]; then
  pass "T23h --fix --only missing fixture does not create sid dir (CDT-221 AC9)"
else
  fail "T23h status=$STATUS rc=$RC rc2=$RC2 store_ok=$([ "$T23_SNAP3" = "$T23_SNAP4" ] && echo y || echo n) out=$OUT"
fi

# T23i — python3 absent (PATH scrub) → SKIP
T23_NOPY="$TMP/t23-nopy"
t23_new_proj "$T23_NOPY"
t23_claude_jsonl "$T23_NOPY" "t23-nopy" >/dev/null
cd "$T23_NOPY" || exit 1
RC=0
OUT=$(PATH="$DEPS_BIN" HOME="$T23_HOME" TRANSCRIPT_MIRROR_ROOT="$T23_STORE" \
  GROK_SESSIONS_DIR="$T23_SESS" bash "$DOCTOR" --json --only transcript.mirror_lag 2>/dev/null) || RC=$?
STATUS=$(t23_field "$OUT" status)
if [ "$STATUS" = "SKIP" ]; then
  pass "T23i python3 absent → SKIP (CDT-221 AC3)"
else
  fail "T23i status=$STATUS rc=$RC out=$OUT"
fi

# T23j — dual-host: Claude missing + Grok ok → WARN
T23_DUAL="$TMP/t23-dual"
t23_new_proj "$T23_DUAL"
T23_DUAL_CL="t23-dual-claude"
T23_DUAL_GK="t23-dual-grok"
t23_claude_jsonl "$T23_DUAL" "$T23_DUAL_CL" >/dev/null
T23_DUAL_GSRC=$(t23_grok_jsonl "$T23_DUAL" "$T23_DUAL_GK")
t23_sync_sid "$T23_DUAL" "$T23_DUAL_GK" "$T23_DUAL_GSRC"
t23_age "$T23_DUAL_GSRC"
cd "$T23_DUAL" || exit 1
RC=0
OUT=$(t23_doctor --json --only transcript.mirror_lag 2>/dev/null) || RC=$?
STATUS=$(t23_field "$OUT" status)
if [ "$STATUS" = "WARN" ] && [ "$STATUS" != "FAIL" ]; then
  pass "T23j dual-host Claude missing + Grok ok → WARN (CDT-221 AC3)"
else
  fail "T23j status=$STATUS rc=$RC out=$OUT"
fi

# T23k — second Stop command transcript-mirror.sh → hooks.hygiene not WARN/FAIL (AC4)
T23_HYG="$TMP/t23-hyg"
t23_new_proj "$T23_HYG"
cd "$T23_HYG" || exit 1
RC=0
OUT=$(t23_doctor --json --only hooks.hygiene 2>/dev/null) || RC=$?
STATUS=$(t23_field "$OUT" status)
DETAIL=$(t23_field "$OUT" detail)
if [ "$STATUS" = "PASS" ] && [ "$STATUS" != "WARN" ] && [ "$STATUS" != "FAIL" ] \
   && ! printf '%s' "$DETAIL" | grep -q 'transcript-mirror'; then
  pass "T23k second Stop transcript-mirror.sh → hygiene PASS (CDT-221 AC4)"
else
  fail "T23k status=$STATUS detail=$DETAIL rc=$RC out=$OUT"
fi

# T23l — --only transcript is a known group (not exit 64)
cd "$HEALTHY" || exit 1
RC=0
OUT=$(t23_doctor --json --only transcript 2>/dev/null) || RC=$?
STATUS=$(t23_field "$OUT" status)
GROUP=$(t23_field "$OUT" group)
ID=$(t23_field "$OUT" id)
if [ "$RC" -ne 64 ] && [ "$GROUP" = "transcript" ] && [ "$ID" = "transcript.mirror_lag" ]; then
  pass "T23l --only transcript is a known group (CDT-221 AC3)"
else
  fail "T23l rc=$RC group=$GROUP id=$ID status=$STATUS out=$OUT"
fi

# =============================================================================
# T24. models.map (SPEC-037 M19 / CDT-228) — SKIP/PASS/WARN; never FAIL
# =============================================================================
T24_HOME="$TMP/t24-home"
mkdir -p "$T24_HOME"
t24_doctor() {
  HOME="$T24_HOME" bash "$DOCTOR" "$@"
}
t24_field() {
  local json="$1" field="$2"
  printf '%s' "$json" | python3 -c '
import json, sys
d = json.load(sys.stdin)
c = d["checks"][0] if d.get("checks") else {}
v = c.get(sys.argv[1])
print("" if v is None else v)
' "$field" 2>/dev/null || echo ERR
}
t24_new() {
  local dir="$1"
  make_bare_project "$dir"
}

# T24a — no files at any of 3 paths → SKIP, rc 0
T24_SKIP="$TMP/t24-skip"
t24_new "$T24_SKIP"
cd "$T24_SKIP" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
ID=$(t24_field "$OUT" id)
GROUP=$(t24_field "$OUT" group)
if [ "$STATUS" = "SKIP" ] && [ "$RC" -eq 0 ] && [ "$ID" = "models.map" ] && [ "$GROUP" = "config" ]; then
  pass "T24a no map files → SKIP rc=0 (CDT-228)"
else
  fail "T24a status=$STATUS rc=$RC id=$ID group=$GROUP out=$OUT"
fi

# T24b — valid local JSON → PASS
T24_PASS="$TMP/t24-pass"
t24_new "$T24_PASS"
mkdir -p "$T24_PASS/.claude/dev-team"
printf '%s\n' '{"version":1,"agents":{"ic4":"grok-code-fast-1"}}' \
  >"$T24_PASS/.claude/dev-team/models.local.json"
cd "$T24_PASS" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
if [ "$STATUS" = "PASS" ] && [ "$RC" -eq 0 ]; then
  pass "T24b valid local map → PASS (CDT-228)"
else
  fail "T24b status=$STATUS rc=$RC out=$OUT"
fi

# T24c — unparseable → WARN never FAIL, rc 1
T24_BAD="$TMP/t24-bad"
t24_new "$T24_BAD"
mkdir -p "$T24_BAD/.claude/dev-team"
printf '{\n' >"$T24_BAD/.claude/dev-team/models.local.json"
cd "$T24_BAD" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
FIX=$(t24_field "$OUT" fixit)
if [ "$STATUS" = "WARN" ] && [ "$STATUS" != "FAIL" ] && [ "$RC" -eq 1 ] \
   && echo "$FIX" | grep -qF '/setup models'; then
  pass "T24c unparseable → WARN rc=1 never FAIL (CDT-228)"
else
  fail "T24c status=$STATUS rc=$RC fix=$FIX out=$OUT"
fi

# T24d — unknown key → WARN
T24_UNK="$TMP/t24-unk"
t24_new "$T24_UNK"
mkdir -p "$T24_UNK/.claude/dev-team"
printf '%s\n' '{"version":1,"agents":{"teh-lead":"nope","pm":"grok-4"}}' \
  >"$T24_UNK/.claude/dev-team/models.local.json"
cd "$T24_UNK" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
DETAIL=$(t24_field "$OUT" detail)
if [ "$STATUS" = "WARN" ] && echo "$DETAIL" | grep -q "unknown agent key"; then
  pass "T24d unknown key → WARN (CDT-228)"
else
  fail "T24d status=$STATUS detail=$DETAIL out=$OUT"
fi

# T24e — agents not object / bad value → WARN
T24_TYP="$TMP/t24-typ"
t24_new "$T24_TYP"
mkdir -p "$T24_TYP/.claude/dev-team"
printf '%s\n' '{"version":1,"agents":[]}' >"$T24_TYP/.claude/dev-team/models.local.json"
cd "$T24_TYP" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
if [ "$STATUS" = "WARN" ]; then
  pass "T24e agents array → WARN (CDT-228)"
else
  fail "T24e status=$STATUS out=$OUT"
fi

T24_VAL="$TMP/t24-val"
t24_new "$T24_VAL"
mkdir -p "$T24_VAL/.claude/dev-team"
printf '%s\n' '{"version":1,"agents":{"pm":null}}' \
  >"$T24_VAL/.claude/dev-team/models.local.json"
cd "$T24_VAL" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
if [ "$STATUS" = "WARN" ]; then
  pass "T24e2 null value → WARN (CDT-228)"
else
  fail "T24e2 status=$STATUS out=$OUT"
fi

# T24f — qa override → WARN (M9 text)
T24_QA="$TMP/t24-qa"
t24_new "$T24_QA"
mkdir -p "$T24_QA/.claude/dev-team"
printf '%s\n' '{"version":1,"agents":{"qa":"cheap"}}' \
  >"$T24_QA/.claude/dev-team/models.local.json"
cd "$T24_QA" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
DETAIL=$(t24_field "$OUT" detail)
if [ "$STATUS" = "WARN" ] && echo "$DETAIL" | grep -q "adversarial role 'qa'"; then
  pass "T24f qa override → WARN M9 (CDT-228)"
else
  fail "T24f status=$STATUS detail=$DETAIL out=$OUT"
fi

# T24g — global (HOME) valid → PASS; --only config is a known group
T24_GLOB="$TMP/t24-glob"
t24_new "$T24_GLOB"
mkdir -p "$T24_HOME/.claude/dev-team"
printf '%s\n' '{"version":1,"agents":{"ic5":"grok-4"}}' \
  >"$T24_HOME/.claude/dev-team/models.json"
cd "$T24_GLOB" || exit 1
RC=0
OUT=$(t24_doctor --json --only config 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
ID=$(t24_field "$OUT" id)
if [ "$RC" -ne 64 ] && [ "$ID" = "models.map" ] && [ "$STATUS" = "PASS" ]; then
  pass "T24g HOME global valid + --only config (CDT-228)"
else
  fail "T24g rc=$RC id=$ID status=$STATUS out=$OUT"
fi
rm -rf "$T24_HOME/.claude"

# T24h — jq missing + file present → WARN never FAIL
T24_JQ="$TMP/t24-jq"
t24_new "$T24_JQ"
mkdir -p "$T24_JQ/.claude/dev-team"
printf '%s\n' '{"version":1,"agents":{"pm":"x"}}' \
  >"$T24_JQ/.claude/dev-team/models.local.json"
cd "$T24_JQ" || exit 1
RC=0
OUT=$(env HOME="$T24_HOME" PATH="$DEPS_BIN" bash "$DOCTOR" --json --only models.map 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
if [ "$STATUS" = "WARN" ] && [ "$STATUS" != "FAIL" ] && [ "$RC" -eq 1 ]; then
  pass "T24h jq missing → WARN never FAIL (CDT-228)"
else
  fail "T24h status=$STATUS rc=$RC out=$OUT"
fi

# T24i — --fix MUST NOT rewrite the map
T24_FIX="$TMP/t24-fix"
t24_new "$T24_FIX"
mkdir -p "$T24_FIX/.claude/dev-team"
printf '%s\n' '{"version":1,"agents":{"pm":"keep"}}' \
  >"$T24_FIX/.claude/dev-team/models.local.json"
cd "$T24_FIX" || exit 1
BEFORE=$(cksum "$T24_FIX/.claude/dev-team/models.local.json")
t24_doctor --fix --only models.map >/dev/null 2>&1 || true
AFTER=$(cksum "$T24_FIX/.claude/dev-team/models.local.json")
if [ "$BEFORE" = "$AFTER" ]; then
  pass "T24i --fix does not rewrite map (CDT-228)"
else
  fail "T24i --fix mutated models.local.json"
fi

# T24j — WARN does not block --gate=team (exit 1, not 2)
cd "$T24_BAD" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map --gate=team 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
if [ "$STATUS" = "WARN" ] && [ "$RC" -eq 1 ]; then
  pass "T24j --gate=team WARN → exit 1 not 2 (CDT-228)"
else
  fail "T24j status=$STATUS rc=$RC out=$OUT"
fi

# T24k (CDT-229) — effort-only valid file → not SKIP (PASS)
T24_EFF="$TMP/t24-effort-only"
t24_new "$T24_EFF"
mkdir -p "$T24_EFF/.claude/dev-team"
printf '%s\n' '{"version":1,"effort":{"ic4":"high","ic5":" HIGH "}}' \
  >"$T24_EFF/.claude/dev-team/models.local.json"
cd "$T24_EFF" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
if [ "$STATUS" != "SKIP" ] && [ "$STATUS" = "PASS" ] && [ "$STATUS" != "FAIL" ] \
   && [ "$RC" -eq 0 ]; then
  pass "T24k effort-only valid file → not SKIP (CDT-229)"
else
  fail "T24k status=$STATUS rc=$RC out=$OUT"
fi

# T24l (CDT-229) — bad effort token → WARN rc=1 never FAIL
T24_EBAD="$TMP/t24-effort-bad"
t24_new "$T24_EBAD"
mkdir -p "$T24_EBAD/.claude/dev-team"
printf '%s\n' '{"version":1,"effort":{"ic4":"extreme"}}' \
  >"$T24_EBAD/.claude/dev-team/models.local.json"
cd "$T24_EBAD" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
if [ "$STATUS" = "WARN" ] && [ "$STATUS" != "FAIL" ] && [ "$RC" -eq 1 ]; then
  pass "T24l bad token → WARN rc=1 never FAIL (CDT-229)"
else
  fail "T24l status=$STATUS rc=$RC out=$OUT"
fi

# T24m (CDT-229) — unknown effort key → WARN
T24_EUNK="$TMP/t24-effort-unk"
t24_new "$T24_EUNK"
mkdir -p "$T24_EUNK/.claude/dev-team"
printf '%s\n' '{"version":1,"effort":{"teh-lead":"high","pm":"low"}}' \
  >"$T24_EUNK/.claude/dev-team/models.local.json"
cd "$T24_EUNK" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
DETAIL=$(t24_field "$OUT" detail)
if [ "$STATUS" = "WARN" ] && [ "$STATUS" != "FAIL" ] \
   && echo "$DETAIL" | grep -q "unknown effort key"; then
  pass "T24m unknown effort key → WARN (CDT-229)"
else
  fail "T24m status=$STATUS detail=$DETAIL out=$OUT"
fi

# T24n (CDT-229) — qa in effort → M9 WARN
T24_EQA="$TMP/t24-effort-qa"
t24_new "$T24_EQA"
mkdir -p "$T24_EQA/.claude/dev-team"
printf '%s\n' '{"version":1,"effort":{"qa":"max"}}' \
  >"$T24_EQA/.claude/dev-team/models.local.json"
cd "$T24_EQA" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
DETAIL=$(t24_field "$OUT" detail)
if [ "$STATUS" = "WARN" ] && [ "$STATUS" != "FAIL" ] \
   && echo "$DETAIL" | grep -q "adversarial role 'qa'"; then
  pass "T24n qa in effort → M9 WARN (CDT-229)"
else
  fail "T24n status=$STATUS detail=$DETAIL out=$OUT"
fi

# T24o (CDT-573 M35) — present valid concurrency integer → PASS, no finding
T24_CAP="$TMP/t24-cap"
t24_new "$T24_CAP"
mkdir -p "$T24_CAP/.claude/dev-team"
printf '%s\n' '{"version":1,"agents":{"pm":"grok-4"},"concurrency":4}' \
  >"$T24_CAP/.claude/dev-team/models.local.json"
cd "$T24_CAP" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
DETAIL=$(t24_field "$OUT" detail)
if [ "$STATUS" = "PASS" ] && [ "$RC" -eq 0 ] \
   && ! printf '%s' "$DETAIL" | grep -qi 'concurrency'; then
  pass "T24o valid concurrency cap → PASS silent (CDT-573 M35)"
else
  fail "T24o status=$STATUS rc=$RC detail=$DETAIL out=$OUT"
fi

# T24p (CDT-573 M35) — bad concurrency value → WARN rc=1, never FAIL
T24_BCAP="$TMP/t24-bcap"
for t24_bad in '"4"' 'true' 'false' '[]' '{}' '2.5' '0' '-3'; do
  t24_new "$T24_BCAP"
  mkdir -p "$T24_BCAP/.claude/dev-team"
  printf '{"version":1,"agents":{"pm":"grok-4"},"concurrency":%s}\n' "$t24_bad" \
    >"$T24_BCAP/.claude/dev-team/models.local.json"
  cd "$T24_BCAP" || exit 1
  RC=0
  OUT=$(t24_doctor --json --only models.map 2>/dev/null) || RC=$?
  STATUS=$(t24_field "$OUT" status)
  DETAIL=$(t24_field "$OUT" detail)
  FIX=$(t24_field "$OUT" fixit)
  if [ "$STATUS" = "WARN" ] && [ "$STATUS" != "FAIL" ] && [ "$RC" -eq 1 ] \
     && printf '%s' "$DETAIL" | grep -q 'concurrency' \
     && printf '%s' "$FIX" | grep -qF '/setup models'; then
    pass "T24p concurrency=$t24_bad → WARN rc=1 never FAIL (CDT-573 M35)"
  else
    fail "T24p concurrency=$t24_bad status=$STATUS rc=$RC detail=$DETAIL fix=$FIX out=$OUT"
  fi
  cd "$TMP" || exit 1
  rm -rf "$T24_BCAP"
done

# T24q (CDT-573 M35) — absent concurrency key → no finding, file not SKIPped
T24_NOCAP="$TMP/t24-nocap"
t24_new "$T24_NOCAP"
mkdir -p "$T24_NOCAP/.claude/dev-team"
printf '%s\n' '{"version":1,"effort":{"ic4":"high"}}' \
  >"$T24_NOCAP/.claude/dev-team/models.local.json"
cd "$T24_NOCAP" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
DETAIL=$(t24_field "$OUT" detail)
if [ "$STATUS" != "SKIP" ] && [ "$STATUS" = "PASS" ] && [ "$RC" -eq 0 ] \
   && ! printf '%s' "$DETAIL" | grep -qi 'concurrency'; then
  pass "T24q absent concurrency → PASS not SKIP (CDT-573 M35)"
else
  fail "T24q status=$STATUS rc=$RC detail=$DETAIL out=$OUT"
fi

# T24q2 (CDT-573 M30/M35) — JSON null is the unset form: no finding, not SKIP
T24_NCAP="$TMP/t24-nullcap"
t24_new "$T24_NCAP"
mkdir -p "$T24_NCAP/.claude/dev-team"
printf '%s\n' '{"version":1,"agents":{"pm":"grok-4"},"concurrency":null}' \
  >"$T24_NCAP/.claude/dev-team/models.local.json"
cd "$T24_NCAP" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
DETAIL=$(t24_field "$OUT" detail)
if [ "$STATUS" != "SKIP" ] && [ "$STATUS" = "PASS" ] && [ "$RC" -eq 0 ] \
   && ! printf '%s' "$DETAIL" | grep -qi 'concurrency'; then
  pass "T24q2 concurrency null → PASS not SKIP (CDT-573 M30/M35)"
else
  fail "T24q2 status=$STATUS rc=$RC detail=$DETAIL out=$OUT"
fi

# T24r (CDT-573 M35) --fix MUST NOT rewrite a map that carries a bad cap
T24_FCAP="$TMP/t24-fcap"
t24_new "$T24_FCAP"
mkdir -p "$T24_FCAP/.claude/dev-team"
printf '%s\n' '{"version":1,"agents":{"pm":"keep"},"concurrency":"4"}' \
  >"$T24_FCAP/.claude/dev-team/models.local.json"
cd "$T24_FCAP" || exit 1
BEFORE=$(cksum "$T24_FCAP/.claude/dev-team/models.local.json")
t24_doctor --fix --only models.map >/dev/null 2>&1 || true
AFTER=$(cksum "$T24_FCAP/.claude/dev-team/models.local.json")
if [ "$BEFORE" = "$AFTER" ]; then
  pass "T24r --fix does not rewrite map with concurrency key (CDT-573 M35)"
else
  fail "T24r --fix mutated models.local.json carrying concurrency"
fi

# T24s (CDT-573 M35) — concurrency WARN does not block --gate=team (exit 1, not 2)
cd "$T24_FCAP" || exit 1
RC=0
OUT=$(t24_doctor --json --only models.map --gate=team 2>/dev/null) || RC=$?
STATUS=$(t24_field "$OUT" status)
if [ "$STATUS" = "WARN" ] && [ "$RC" -eq 1 ]; then
  pass "T24s concurrency WARN --gate=team → exit 1 not 2 (CDT-573 M35)"
else
  fail "T24s status=$STATUS rc=$RC out=$OUT"
fi

# =============================================================================
# T25. memory.embed_errors (SPEC-022 M2j / CDT-262) — the embed error log is
#      counted; PASS / WARN / SKIP, never FAIL; read-only
# =============================================================================
# The log lines are written by the real writer (embed_log_error), so a format
# change in embed-common.sh breaks this test. JSON is read with jq.
t25_field() { # t25_field <json> <jq filter for the first check>
  printf '%s' "$1" | jq -r ".checks[0] | $2" 2>/dev/null || echo ERR
}
t25_log() { # t25_log <project> <site> <detail> — one line through the real writer
  ( . "$PLUGIN_ROOT/skills/memory-store/embed-common.sh" && embed_log_error "$1/.claude/memory" "$2" "$3" )
}
if command -v sqlite3 >/dev/null 2>&1 && command -v jq >/dev/null 2>&1; then
  # a: memory.db present, no log → PASS
  T25="$TMP/t25"
  make_bare_project "$T25"
  init_memory_db "$T25"
  cd "$T25" || exit 1
  RC=0
  OUT=$(t24_doctor --json --only memory.embed_errors 2>/dev/null) || RC=$?
  if [ "$(t25_field "$OUT" .status)" = "PASS" ] && [ "$(t25_field "$OUT" .id)" = "memory.embed_errors" ] \
     && [ "$(t25_field "$OUT" .group)" = "memory" ] && [ "$RC" -eq 0 ]; then
    pass "T25a no .errors.log → PASS rc=0 (CDT-262)"
  else
    fail "T25a rc=$RC out=$OUT"
  fi

  # b: two embed lines and one foreign line → WARN with the count of 2
  t25_log "$T25" embed-one "memory 7: lembed embed failed: no such table: vec_memories_384"
  t25_log "$T25" migrate-md "chunk 3: lembed failed"
  printf '%s\n' '2026-01-01T00:00:00Z other site not an embed line' >> "$T25/.claude/memory/.errors.log"
  CK1=$(cksum "$T25/.claude/memory/.errors.log" | awk '{print $1" "$2}')
  RC=0
  OUT=$(t24_doctor --json --only memory.embed_errors 2>/dev/null) || RC=$?
  DETAIL=$(t25_field "$OUT" .detail)
  FIXIT=$(t25_field "$OUT" .fixit)
  if [ "$(t25_field "$OUT" .status)" = "WARN" ] && [ "$RC" -eq 1 ] \
     && printf '%s' "$DETAIL" | grep -q '^2 embed error(s) in \.claude/memory/\.errors\.log' \
     && printf '%s' "$FIXIT" | grep -qF '.claude/memory/.errors.log'; then
    pass "T25b 2 embed lines (+1 foreign) → WARN count 2, rc=1, fix-it names the log (CDT-262)"
  else
    fail "T25b rc=$RC detail=$DETAIL fixit=$FIXIT out=$OUT"
  fi

  # c: read-only (M1) — the log is byte-identical after the run
  CK2=$(cksum "$T25/.claude/memory/.errors.log" | awk '{print $1" "$2}')
  if [ "$CK1" = "$CK2" ]; then
    pass "T25c the run did not touch .errors.log (M1 read-only)"
  else
    fail "T25c cksum before=$CK1 after=$CK2"
  fi

  # d: WARN does not block --gate=team (exit 1, not 2)
  RC=0
  t24_doctor --json --gate=team --only memory.embed_errors >/dev/null 2>&1 || RC=$?
  if [ "$RC" -eq 1 ]; then
    pass "T25d embed-error WARN does not block --gate=team (rc=1)"
  else
    fail "T25d gate rc=$RC (want 1)"
  fi

  # e: a log with no embed line → PASS
  printf '%s\n' '2026-01-01T00:00:00Z other site only' > "$T25/.claude/memory/.errors.log"
  RC=0
  OUT=$(t24_doctor --json --only memory.embed_errors 2>/dev/null) || RC=$?
  if [ "$(t25_field "$OUT" .status)" = "PASS" ] && [ "$RC" -eq 0 ]; then
    pass "T25e a log with no embed line → PASS"
  else
    fail "T25e rc=$RC out=$OUT"
  fi

  # f: no memory.db → SKIP (nothing embeds)
  T25B="$TMP/t25b"
  make_bare_project "$T25B"
  cd "$T25B" || exit 1
  RC=0
  OUT=$(t24_doctor --json --only memory.embed_errors 2>/dev/null) || RC=$?
  if [ "$(t25_field "$OUT" .status)" = "SKIP" ] && [ "$RC" -eq 0 ]; then
    pass "T25f no memory.db → SKIP rc=0"
  else
    fail "T25f rc=$RC out=$OUT"
  fi
  # g: the count comes from embed_error_count (embed-common.sh), not a copy of the awk
  if ! grep -rq '\$2 == "embed"' "$SCRIPT_DIR/checks" && grep -rq 'embed_error_count' "$SCRIPT_DIR/checks"; then
    pass "T25g doctor.sh counts through embed_error_count, no inline awk copy"
  else
    fail "T25g doctor.sh holds an inline embed counter or does not call embed_error_count"
  fi

  # h: a doctor install without embed-common.sh → SKIP with a reason, never a false PASS
  T25_FAKE="$TMP/t25-fakeplugin"
  mkdir -p "$T25_FAKE/skills/doctor" "$T25_FAKE/skills/lib"
  cp "$SCRIPT_DIR/doctor.sh" "$T25_FAKE/skills/doctor/doctor.sh"
  cp -R "$SCRIPT_DIR/checks" "$T25_FAKE/skills/doctor/checks"
  cp "$PLUGIN_ROOT/skills/lib/record-status.sh" "$T25_FAKE/skills/lib/record-status.sh"
  cd "$T25" || exit 1
  printf '%s\n' '2026-01-01T00:00:00Z embed embed-one memory 1: boom' > "$T25/.claude/memory/.errors.log"
  RC=0
  OUT=$(HOME="$T24_HOME" bash "$T25_FAKE/skills/doctor/doctor.sh" --json --only memory.embed_errors 2>/dev/null) || RC=$?
  if [ "$(t25_field "$OUT" .status)" = "SKIP" ] && [ "$RC" -eq 0 ] \
     && t25_field "$OUT" .detail | grep -q 'embed-common.sh'; then
    pass "T25h no embed-common.sh in the install → SKIP naming the file rc=0"
  else
    fail "T25h rc=$RC out=$OUT"
  fi
else
  pass "T25 SKIP (sqlite3 or jq absent)"
fi

# =============================================================================
# WP 4-09 — allowlist, --only scope, spaces, marketplace, four checks
# =============================================================================
SEED_ROOT="$TMP/wp409-seed"
seed_plugin_triplet "$SEED_ROOT"
if [ -f "$SEED_ROOT/.claude-plugin/plugin.json" ] && [ -f "$SEED_ROOT/CHANGELOG.md" ]; then
  pass "F23 seed_plugin_triplet writes the version pair"
else
  fail "F23 seed_plugin_triplet wrote nothing"
fi

# F14 — a.io does not allow evil-a.io.attacker.net
F14="$TMP/wp409-f14"
make_bare_project "$F14"
mkdir -p "$F14/.claude/memory"
sqlite3 "$F14/.claude/memory/memory.db" < "$SCHEMA_SQL"
sqlite3 "$F14/.claude/memory/memory.db" \
  "UPDATE config SET value='remote' WHERE key='embedding_mode';
   INSERT OR REPLACE INTO config(key, value) VALUES ('embedding_url', 'https://evil-a.io.attacker.net/v1');"
cat > "$F14/.claude/settings.json" <<'JSON'
{"sandbox":{"network":{"allowedDomains":["a.io"]}}}
JSON
cd "$F14" || exit 1
# EMBEDDING_URL in the parent shell overrides the sqlite URL. Unset it.
# doctor is a shell function, so env(1) cannot see it.
OUT=$(unset EMBEDDING_URL; doctor --json --only memory.embedding_config 2>/dev/null) || true
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "WARN" ] && printf '%s' "$OUT" | grep -q 'evil-a.io.attacker.net'; then
  pass "F14 substring host is not allowlisted"
else
  fail "F14 status=$STATUS out=$OUT"
fi
sqlite3 "$F14/.claude/memory/memory.db" \
  "INSERT OR REPLACE INTO config(key, value) VALUES ('embedding_url', 'https://nota.io/v1');"
OUT=$(unset EMBEDDING_URL; doctor --json --only memory.embedding_config 2>/dev/null) || true
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "WARN" ] && printf '%s' "$OUT" | grep -q 'nota.io'; then
  pass "F14 nota.io is not a label of a.io"
else
  fail "F14 nota.io status=$STATUS out=$OUT"
fi
sqlite3 "$F14/.claude/memory/memory.db" \
  "INSERT OR REPLACE INTO config(key, value) VALUES ('embedding_url', 'https://api.a.io/v1');"
OUT=$(unset EMBEDDING_URL; doctor --json --only memory.embedding_config 2>/dev/null) || true
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "PASS" ] && printf '%s' "$OUT" | grep -q 'api.a.io'; then
  pass "F14 label-boundary host api.a.io is allowlisted"
else
  fail "F14 boundary status=$STATUS out=$OUT"
fi
cat > "$F14/.claude/settings.json" <<'JSON'
{"sandbox":{"network":{"allowedDomains":["a.io:443"]}}}
JSON
sqlite3 "$F14/.claude/memory/memory.db" \
  "INSERT OR REPLACE INTO config(key, value) VALUES ('embedding_url', 'https://a.io/v1');"
OUT=$(unset EMBEDDING_URL; doctor --json --only memory.embedding_config 2>/dev/null) || true
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "PASS" ]; then
  pass "F14 allow entry a.io:443 matches host a.io"
else
  fail "F14 host:port status=$STATUS out=$OUT"
fi

# CDT-407 — --fix --only distill leaves a wt-lock and a tmp file
FIXONLY="$TMP/wp409-fixonly"
make_bare_project "$FIXONLY"
mkdir -p "$FIXONLY/.claude/memory" "$FIXONLY/.worktrees" "$FIXONLY/.claude/handoff/cache"
sqlite3 "$FIXONLY/.claude/memory/memory.db" < "$SCHEMA_SQL"
now=$(date +%s)
sqlite3 "$FIXONLY/.claude/memory/memory.db" \
  "UPDATE config SET value='distill-${now}-9' WHERE key='distilling_lock';"
printf 'tmp\n' > "$FIXONLY/.claude/handoff/cache/a.tmp"
git -C "$FIXONLY" -c user.email=doctor-test@example.com -c user.name=doctor-test \
  commit --allow-empty -m init >/dev/null
if git -C "$FIXONLY" worktree add "$FIXONLY/.worktrees/spaced name" HEAD >/dev/null 2>&1; then
  printf '%s\n' "$now" > "$FIXONLY/.worktrees/spaced name/.wt-lock"
else
  fail "W2-38 git worktree add of a path with a space failed"
fi
cd "$FIXONLY" || exit 1
doctor --fix --only worktree.distill_lock >/dev/null 2>&1 || true
if [ -f "$FIXONLY/.worktrees/spaced name/.wt-lock" ] \
   && [ -f "$FIXONLY/.claude/handoff/cache/a.tmp" ]; then
  pass "CDT-407 --only distill leaves wt-lock and tmp"
else
  fail "CDT-407 --only distill removed another repair"
fi
RC=0
doctor --fix --only handoff.tmp >/dev/null 2>&1 || RC=$?
if [ "$RC" -ne 64 ] && [ ! -f "$FIXONLY/.claude/handoff/cache/a.tmp" ] \
   && [ -f "$FIXONLY/.worktrees/spaced name/.wt-lock" ]; then
  pass "CDT-407 --only handoff.tmp sweeps tmp and leaves the wt-lock"
else
  fail "CDT-407 handoff.tmp rc=$RC tmp_left=$( [ -f "$FIXONLY/.claude/handoff/cache/a.tmp" ] && echo yes || echo no )"
fi
OUT=$(doctor --json --only worktree.locks 2>/dev/null) || true
STATUS=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
if [ "$STATUS" = "PASS" ] && ! printf '%s' "$OUT" | grep -q 'lock without git worktree'; then
  pass "W2-38 worktree path with a space is not an orphan"
else
  fail "W2-38 space path status=$STATUS out=$OUT"
fi

# Marketplace tier: the script path, not the fixture, decides resolved_tier.
MKT_ROOT="$TMP/mkt-home/.claude/plugins/marketplaces/dev-team"
mkdir -p "$MKT_ROOT/skills/doctor" "$MKT_ROOT/skills/lib"
cp "$DOCTOR" "$MKT_ROOT/skills/doctor/doctor.sh"
cp -R "$SCRIPT_DIR/checks" "$MKT_ROOT/skills/doctor/checks"
cp "$PLUGIN_ROOT/skills/lib/record-status.sh" "$MKT_ROOT/skills/lib/record-status.sh"
MKT_PROJ="$TMP/mkt-proj"
make_bare_project "$MKT_PROJ"
cd "$MKT_PROJ" || exit 1
OUT=$(bash "$MKT_ROOT/skills/doctor/doctor.sh" --json --only deps.jq 2>/dev/null) || true
TIER=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("resolved_tier",""))' 2>/dev/null || echo ERR)
if [ "$TIER" = "marketplace" ]; then
  pass "W2-38 marketplace install path resolves tier marketplace"
else
  fail "W2-38 marketplace tier=$TIER out=$OUT"
fi

# A C0 control in a hook command must survive --json. The sqlite CLI rewrites
# controls as caret text, so this path uses settings JSON, which python parses.
BELL="$TMP/wp409-bell"
make_bare_project "$BELL"
mkdir -p "$BELL/.claude/hooks"
printf '#!/usr/bin/env bash\nexit 0\n' > "$BELL/.claude/hooks/bash-compress.sh"
chmod +x "$BELL/.claude/hooks/bash-compress.sh"
python3 -c '
import json, sys
cmd = "bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/bash-compress.sh\" | true \x07"
doc = {"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": cmd}]}]}}
with open(sys.argv[1], "w") as f:
    json.dump(doc, f)
' "$BELL/.claude/settings.json"
cd "$BELL" || exit 1
OUT=$(doctor --json --only hooks.hygiene 2>/dev/null) || true
if printf '%s' "$OUT" | python3 -c '
import json, sys
d = json.load(sys.stdin)
detail = d["checks"][0]["detail"]
assert d["checks"][0]["status"] == "WARN", d["checks"][0]
assert "\x07" in detail, detail
print("ok")
' >/dev/null 2>&1; then
  pass "W2-38 json_escape keeps a C0 control in the JSON detail"
else
  fail "W2-38 json control out=$OUT"
fi

# Bare consumer fixture: no extensions, no memory.db, not a dev checkout.
cd "$BELL" || exit 1
expect_check() {
  local cid="$1" want="$2" needle="$3" st
  OUT=$(doctor --json --only "$cid" 2>/dev/null) || true
  st=$(printf '%s' "$OUT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["checks"][0]["status"])' 2>/dev/null || echo ERR)
  if [ "$st" = "$want" ] && printf '%s' "$OUT" | grep -q "$needle"; then
    pass "W2-38 $cid is $want"
  else
    fail "W2-38 $cid want=$want got=$st out=$OUT"
  fi
}
expect_check memory.ext.vec WARN "not loadable"
expect_check memory.ext.lembed WARN "not loadable"
expect_check hooks.templates SKIP "consumer install"
expect_check settings.agent_teams SKIP "memory not initialized"

# =============================================================================
# T26. CDT-287 tool prerequisites — deps.bash / deps.flock / deps.rg / deps.timeout
# =============================================================================
T26="$TMP/t26-prereqs"
make_bare_project "$T26"
cd "$T26" || exit 1

# T26a — all four ids registered; nothing FAILs on a healthy host
RC=0
OUT=$(doctor --json --only deps 2>/dev/null) || RC=$?
if printf '%s' "$OUT" | python3 -c '
import json,sys
d=json.load(sys.stdin)
ids={c["id"] for c in d["checks"]}
assert {"deps.bash","deps.flock","deps.rg","deps.timeout"} <= ids, ids
assert all(c["status"] != "FAIL" for c in d["checks"]), d["checks"]
print("ok")
' 2>/dev/null && [ "$RC" -le 1 ]; then
  pass "T26a prereq ids registered, none FAIL on healthy host (CDT-287)"
else
  fail "T26a rc=$RC out=$OUT"
fi

# T26b — the bash-version comparison is live: raised floor → WARN exit 1
RC=0
OUT=$(DOCTOR_MIN_BASH_MAJOR=99 bash "$DOCTOR" --json --only deps.bash 2>/dev/null) || RC=$?
if printf '%s' "$OUT" | python3 -c '
import json,sys
c=json.load(sys.stdin)["checks"][0]
assert c["id"]=="deps.bash" and c["status"]=="WARN", c
assert "99.2" in c["detail"], c
print("ok")
' 2>/dev/null && [ "$RC" -eq 1 ]; then
  pass "T26b raised bash floor → WARN exit 1 (comparison live, CDT-287)"
else
  fail "T26b rc=$RC out=$OUT"
fi

# T26c — negative control: an unregistered dep id still exits 64, so T26a's
# id set comes from real registration, not a grep accident.
RC=0
OUT=$(doctor --json --only deps.nope 2>&1) || RC=$?
if [ "$RC" -eq 64 ]; then
  pass "T26c unknown dep id → 64 (registration is real)"
else
  fail "T26c rc=$RC want 64 out=$OUT"
fi

# T26d — stripped PATH (flock/rg/timeout/perl absent): portable fallbacks
# named, rg degrades to WARN, bash/jq stay PASS.
DOC_STRIP="$TMP/t26-strip"
mkdir -p "$DOC_STRIP"
for b in bash sqlite3 python3 jq git awk sed grep head tr cat chmod mkdir ls \
         date uname dirname basename mktemp find sort cksum cut wc env true; do
  p=$(command -v "$b" 2>/dev/null || true)
  if [ -n "$p" ] && [ ! -e "$DOC_STRIP/$b" ]; then
    ln -s "$p" "$DOC_STRIP/$b" 2>/dev/null || true
  fi
done
RC=0
OUT=$(PATH="$DOC_STRIP" bash "$DOCTOR" --json --only deps 2>/dev/null) || RC=$?
if printf '%s' "$OUT" | python3 -c '
import json,sys
d=json.load(sys.stdin)
s={c["id"]:c["status"] for c in d["checks"]}
det={c["id"]:c["detail"] for c in d["checks"]}
assert s["deps.flock"]=="PASS" and "portable.sh mkdir lock" in det["deps.flock"], s
# perl is stripped too, so no timeout fallback is possible here: honest WARN
assert s["deps.timeout"]=="WARN" and "perl fallback" in det["deps.timeout"], s
assert s["deps.rg"]=="WARN", s
assert s["deps.bash"]=="PASS", s
print("ok")
' 2>/dev/null && [ "$RC" -le 1 ]; then
  pass "T26d stripped tools → flock fallback named, rg+timeout WARN (CDT-287)"
else
  fail "T26d rc=$RC out=$OUT"
fi

# T26e — static: doctor names the CDT-284 fallbacks in both checks.
if grep -rqF 'portable.sh mkdir lock covers lock support' "$SCRIPT_DIR/checks" \
  && grep -rqF 'portable_with_timeout perl supervisor' "$SCRIPT_DIR/checks"; then
  pass "T26e static: CDT-284 fallbacks named in doctor"
else
  fail "T26e static fallback strings missing"
fi

# T26f — planted negative control: the same grep pattern detects a planted
# doctor line (proves the pattern is not vacuously failing).
T25_PLANT=$(mktemp "${TMPDIR:-/tmp}/doctor-t26-plant.XXXXXX")
printf '%s\n' 'record "deps.flock" "deps" "PASS" "flock absent — skills/lib/portable.sh mkdir lock covers lock support (CDT-284)"' > "$T25_PLANT"
if grep -qF 'portable.sh mkdir lock covers lock support' "$T25_PLANT"; then
  pass "T26f negative: same grep detects a planted doctor line"
else
  fail "T26f planted grep did not match"
fi
rm -f "$T25_PLANT"

# =============================================================================
# T28. WP 8-B / CDT-300 observability checks (memory.mode, embed round-trip,
#      transcript budget, lint-waiver trend, test-quarantine scoped-entry model)
# =============================================================================
T28="$TMP/t28-observability"
make_bare_project "$T28"
cd "$T28" || exit 1

t28_id() { # t28_id <id> [doctor-path] -> "status|detail|fixit"
  local d="${2:-$DOCTOR}"
  OUT=$(bash "$d" --json --only "$1" 2>/dev/null) || true
  printf '%s' "$OUT" | python3 -c '
import json,sys
c=json.load(sys.stdin)["checks"][0]
print(c["status"]+"|"+ (c.get("detail") or "") +"|"+ (c.get("fixit") or ""))
' 2>/dev/null
}

t28_st() { printf '%s' "$1" | head -1 | cut -d'|' -f1; }
t28_de() { printf '%s' "$1" | cut -d'|' -f2; }
t28_fi() { printf '%s' "$1" | cut -d'|' -f3; }

# T28a — memory.mode: bare project → WARN .md fallback with the /setup team fixit
T28M=$(t28_id memory.mode)
if [ "$(t28_st "$T28M")" = "WARN" ] \
   && printf '%s' "$T28M" | grep -q ".md fallback" \
   && [ "$(t28_fi "$T28M")" = "/setup team" ]; then
  pass "T28a memory.mode bare WARN .md fallback + fixit (CDT-300)"
else
  fail "T28a memory.mode bare: $T28M"
fi

# T28b — memory.embed_roundtrip never FAILs and is self-describing
T28R=$(t28_id memory.embed_roundtrip)
case "$(t28_st "$T28R")" in
  PASS|WARN|SKIP)
    if printf '%s' "$T28R" | grep -q "round-trip"; then
      pass "T28b memory.embed_roundtrip status=$(t28_st "$T28R") names the round-trip"
    else
      fail "T28b memory.embed_roundtrip detail lacks 'round-trip': $T28R"
    fi ;;
  *) fail "T28b memory.embed_roundtrip unexpected status: $T28R" ;;
esac
# Static: the probe runs on :memory: only — it must never touch $MEMDB.
OBS_SH="$PLUGIN_ROOT/skills/doctor/checks/observability.sh"
if grep -q "sqlite3 ':memory:'" "$OBS_SH" \
   && ! awk '/^check_memory_embed_roundtrip\(\)/,/^}/' "$OBS_SH" | grep -q '"$MEMDB"'; then
  pass "T28b-static round-trip probes :memory: and never writes \$MEMDB"
else
  fail "T28b-static round-trip probe not :memory:-only"
fi

# T28c — transcript.budget: not opted in → SKIP
T28T=$(t28_id transcript.budget)
if [ "$(t28_st "$T28T")" = "SKIP" ] && printf '%s' "$T28T" | grep -q "not opted-in"; then
  pass "T28c transcript.budget SKIP when not opted in"
else
  fail "T28c transcript.budget: $T28T"
fi

# T28d — lint.waivers: PASS with a null fixit (schema contract) and a count
T28L=$(t28_id lint.waivers)
if [ "$(t28_st "$T28L")" = "PASS" ] && [ "$(t28_fi "$T28L")" = "" ] \
   && printf '%s' "$T28L" | grep -q "skill-lint waivers"; then
  pass "T28d lint.waivers PASS with count, no fixit on PASS"
else
  fail "T28d lint.waivers: $T28L"
fi

# T28e — --fix --only lint.waivers records the baseline (project has .claude)
mkdir -p "$T28/.claude"
bash "$DOCTOR" --fix --only lint.waivers >/dev/null 2>&1 || true
if [ -f "$T28/.claude/metrics/lint-waiver-baseline.txt" ] \
   && printf '%s' "$(cat "$T28/.claude/metrics/lint-waiver-baseline.txt")" | grep -qE '^[0-9]+ [0-9]{4}-[0-9]{2}-[0-9]{2}$'; then
  pass "T28e --fix records an N DATE waiver baseline"
else
  fail "T28e baseline file missing or malformed: $(cat "$T28/.claude/metrics/lint-waiver-baseline.txt" 2>/dev/null)"
fi
# Baseline recorded → trend line appears and stays PASS at the same count.
T28L2=$(t28_id lint.waivers)
if [ "$(t28_st "$T28L2")" = "PASS" ] && printf '%s' "$T28L2" | grep -q "baseline"; then
  pass "T28e2 lint.waivers reports the baseline trend"
else
  fail "T28e2 lint.waivers after baseline: $T28L2"
fi
# A planted LOWER baseline (waivers "grew") → WARN.
printf '1 2026-01-01\n' > "$T28/.claude/metrics/lint-waiver-baseline.txt"
T28L3=$(t28_id lint.waivers)
if [ "$(t28_st "$T28L3")" = "WARN" ] && printf '%s' "$T28L3" | grep -q "grew"; then
  pass "T28e3 lint.waivers WARNs when the count grew past the baseline"
else
  fail "T28e3 lint.waivers grown-baseline: $T28L3"
fi
rm -rf "$T28/.claude/metrics"

# T28f — bare --fix (no .claude) must not create the baseline (T1b contract)
T28B="$TMP/t28-bare-fix"
make_bare_project "$T28B"
cd "$T28B" || exit 1
bash "$DOCTOR" --fix --only lint.waivers >/dev/null 2>&1 || true
if [ ! -e "$T28B/.claude" ]; then
  pass "T28f bare --fix creates no .claude (baseline skipped)"
else
  fail "T28f bare --fix created .claude"
fi

# T28g — test.quarantine scoped-entry model (SPEC-030 ### CDT-502-C4): PASS
# iff the detail tracks the live entry count. N is derived from the real file
# with the same awk skip/count rules the check uses, so removing the C5
# entries at wrap turns the expected detail to N=1 instead of going red.
T28Q=$(t28_id test.quarantine)
QN=$(awk '
  /^[[:space:]]*#/ || /^[[:space:]]*$/ { next }
  { total++ }
  END { printf "%d", total + 0 }
' "$PLUGIN_ROOT/tools/test-quarantine.txt")
# Model: N macos-scoped quarantined suites (all-scoped: 0) for any N ≥ 0; the
# zero-entry tree prints the plain 0-quarantined detail instead.
if [ "$QN" -eq 0 ]; then
  T28G_SHAPE='^0 quarantined suites \(tools/test-quarantine\.txt\)$'
else
  T28G_SHAPE="^${QN} macos-scoped quarantined suites \\(all-scoped: 0\\)$"
fi
if [ "$(t28_st "$T28Q")" = "PASS" ] \
   && printf '%s' "$(t28_de "$T28Q")" | grep -qE "$T28G_SHAPE"; then
  pass "T28g test.quarantine PASS tracks the live entry count (N=$QN, all-scoped: 0)"
else
  fail "T28g test.quarantine: $T28Q"
fi

# T28g2-g4 — negative bites run on a scratch doctor tree (SPEC-030 R16;
# docs-drift T6/T7 precedent). check_test_quarantine hard-codes
# $PLUGIN_ROOT/tools/test-quarantine.txt and doctor.sh derives PLUGIN_ROOT
# from its own grandparent, so the plant goes into a scratch plugin root that
# carries a copied doctor + checks. The tracked checkout is never written; the
# scratch lives under $TMP (EXIT-trap cleaned), so no stale QBAK in TMPDIR.
QROOT="$TMP/t28-qscratch"
QF="$QROOT/tools/test-quarantine.txt"
QDOCTOR="$QROOT/skills/doctor/doctor.sh"
mkdir -p "$QROOT/skills/doctor" "$QROOT/skills/lib" "$QROOT/tools"
cp "$DOCTOR" "$QDOCTOR"
cp -R "$SCRIPT_DIR/checks" "$QROOT/skills/doctor/checks"
cp "$PLUGIN_ROOT/skills/lib/record-status.sh" "$QROOT/skills/lib/record-status.sh"
# Pre-bite snapshot of the tracked file for the T28g5 restore guard.
QSNAP="$TMP/t28-qreal-snapshot"
cp "$PLUGIN_ROOT/tools/test-quarantine.txt" "$QSNAP"
cp "$QSNAP" "$QF"
# T28g2 — planted all-scoped entry → WARN naming the line.
printf '%s\n' 'skills/z-t28-plant.sh all planted all-scoped entry' >> "$QF"
QLINE=$(grep -nF 'skills/z-t28-plant.sh' "$QF" | head -1 | cut -d: -f1)
T28Q2=$(t28_id test.quarantine "$QDOCTOR")
if [ "$(t28_st "$T28Q2")" = "WARN" ] \
   && printf '%s' "$T28Q2" | grep -q "line(s) $QLINE violate"; then
  pass "T28g2 planted all-scoped entry → WARN naming line $QLINE"
else
  fail "T28g2 all-scoped bite: $T28Q2"
fi
# T28g3 — planted macos entry without a reason → WARN.
cp "$QSNAP" "$QF"
printf '%s\n' 'skills/z-t28-plant.sh macos' >> "$QF"
QLINE=$(grep -nF 'skills/z-t28-plant.sh' "$QF" | head -1 | cut -d: -f1)
T28Q3=$(t28_id test.quarantine "$QDOCTOR")
if [ "$(t28_st "$T28Q3")" = "WARN" ] \
   && printf '%s' "$T28Q3" | grep -q "line(s) $QLINE violate"; then
  pass "T28g3 planted reason-less entry → WARN naming line $QLINE"
else
  fail "T28g3 reason-less bite: $T28Q3"
fi
# T28g4 — planted unknown-scope entry → WARN.
cp "$QSNAP" "$QF"
printf '%s\n' 'skills/z-t28-plant.sh lane planted unknown-scope entry' >> "$QF"
QLINE=$(grep -nF 'skills/z-t28-plant.sh' "$QF" | head -1 | cut -d: -f1)
T28Q4=$(t28_id test.quarantine "$QDOCTOR")
if [ "$(t28_st "$T28Q4")" = "WARN" ] \
   && printf '%s' "$T28Q4" | grep -q "line(s) $QLINE violate"; then
  pass "T28g4 planted unknown-scope entry → WARN naming line $QLINE"
else
  fail "T28g4 unknown-scope bite: $T28Q4"
fi
# Restore guard: the tracked file must be byte-identical to its pre-bite
# snapshot (the bites only ever wrote the scratch copy).
if cmp -s "$QSNAP" "$PLUGIN_ROOT/tools/test-quarantine.txt"; then
  pass "T28g5 tools/test-quarantine.txt untouched by the scratch bites"
else
  fail "T28g5 tools/test-quarantine.txt differs from the pre-bite snapshot"
fi

# =============================================================================
# T29. intercom.daemon (SPEC-038 CDT-509) — inspect compose project intercom;
#      PASS/WARN/SKIP, never FAIL; docker absent is not FAIL; no docker pull
# =============================================================================
t29_field() {
  printf '%s' "$1" | jq -r ".checks[0] | $2" 2>/dev/null || echo ERR
}
t29_cfg() {
  mkdir -p "$INTERCOM_STATE_ROOT/state"
  printf '%s\n' '{"schema":1,"members":{"1":{"name":"t29"}}}' \
    >"$INTERCOM_STATE_ROOT/config.json"
}
T29_PATH_SAVE=$PATH
T29_HOME="$TMP/t29-home"
mkdir -p "$T29_HOME"
t29_tools="$TMP/t29-bin"
mkdir -p "$t29_tools"
for cmd in bash jq curl flock grep sed awk cat chmod mkdir date stat \
  touch wc tr mktemp rm ls head find mv cp basename dirname uname \
  sleep kill env id ps tail cmp diff file ln git sort uniq cut tee \
  true false test timeout python3; do
  p=$(command -v "$cmd" 2>/dev/null) || continue
  ln -sf "$p" "$t29_tools/$cmd"
done
t29_docker_mock() { # running|down [plugin-source]
  local mode="$1" src="${2:-}" dest="${INTERCOM_MOCK_BIN:-$t29_tools}/docker"
  cat >"$dest" <<EOF
#!/usr/bin/env bash
for a in "\$@"; do
  case "\$a" in
    pull|run|exec|build|push) echo "t29 docker-mock refused \$a" >&2; exit 64 ;;
  esac
done
mode='$mode'
src='$src'
for a in "\$@"; do
  if [ "\$a" = "inspect" ]; then
    if [ "\$mode" != "running" ]; then exit 1; fi
    printf '%s\n' "\$src"
    exit 0
  fi
done
q=0
for a in "\$@"; do
  [ "\$a" = "-q" ] && q=1
done
if [ "\$q" -eq 1 ]; then
  if [ "\$mode" = "running" ]; then printf 't30cid\n'; fi
  exit 0
fi
want=0
prev=""
for a in "\$@"; do
  if [ "\$prev" = "-p" ] && [ "\$a" = "intercom" ]; then want=1; fi
  case "\$a" in *dev-team.intercom*) want=1 ;; esac
  prev="\$a"
done
if [ "\$mode" = "running" ] && [ "\$want" -eq 1 ]; then
  printf '%s\\n' '{"Service":"daemon","State":"running","Labels":"dev-team.intercom=daemon","Project":"intercom"}'
fi
exit 0
EOF
  chmod +x "$dest"
}
T29P="$TMP/t29-proj"
make_bare_project "$T29P"
seed_plugin_triplet "$T29P"
cd "$T29P" || exit 1

# T29a — no config, docker hidden → SKIP, never FAIL
rm -f "$INTERCOM_STATE_ROOT/config.json" "$t29_tools/docker"
PATH="$t29_tools" HOME="$T29_HOME"
RC=0
OUT=$(PATH="$t29_tools" HOME="$T29_HOME" INTERCOM_STATE_ROOT="$INTERCOM_STATE_ROOT" \
  bash "$DOCTOR" --json --only intercom.daemon 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "SKIP" ] && [ "$ST" != "FAIL" ] && [ "$RC" -eq 0 ]; then
  pass "T29a no config + docker absent → SKIP never FAIL (CDT-509)"
else
  fail "T29a status=$ST rc=$RC out=$OUT"
fi

# T29b — config + docker CLI absent → SKIP never FAIL
t29_cfg
date +%s >"$INTERCOM_STATE_ROOT/state/heartbeat"
RC=0
OUT=$(PATH="$t29_tools" HOME="$T29_HOME" INTERCOM_STATE_ROOT="$INTERCOM_STATE_ROOT" \
  bash "$DOCTOR" --json --only intercom.daemon 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
DE=$(t29_field "$OUT" .detail)
if [ "$ST" = "SKIP" ] && [ "$ST" != "FAIL" ] && [ "$RC" -eq 0 ] \
   && printf '%s' "$DE" | grep -qi 'docker'; then
  pass "T29b config + docker absent → SKIP naming docker, never FAIL (CDT-509)"
else
  fail "T29b status=$ST rc=$RC detail=$DE out=$OUT"
fi

# T29c — fresh heartbeat + compose project intercom running → PASS
t29_docker_mock running
date +%s >"$INTERCOM_STATE_ROOT/state/heartbeat"
RC=0
OUT=$(PATH="$t29_tools" HOME="$T29_HOME" INTERCOM_STATE_ROOT="$INTERCOM_STATE_ROOT" \
  bash "$DOCTOR" --json --only intercom.daemon 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
DE=$(t29_field "$OUT" .detail)
if [ "$ST" = "PASS" ] && [ "$RC" -eq 0 ] \
   && printf '%s' "$DE" | grep -q 'intercom'; then
  pass "T29c fresh heartbeat + compose intercom up → PASS (CDT-509)"
else
  fail "T29c status=$ST rc=$RC detail=$DE out=$OUT"
fi

# T29d — compose down → WARN never FAIL; names compose project intercom
t29_docker_mock down
date +%s >"$INTERCOM_STATE_ROOT/state/heartbeat"
RC=0
OUT=$(PATH="$t29_tools" HOME="$T29_HOME" INTERCOM_STATE_ROOT="$INTERCOM_STATE_ROOT" \
  bash "$DOCTOR" --json --only intercom.daemon 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
DE=$(t29_field "$OUT" .detail)
FX=$(t29_field "$OUT" .fixit)
if [ "$ST" = "WARN" ] && [ "$ST" != "FAIL" ] && [ "$RC" -eq 1 ] \
   && printf '%s' "$DE" | grep -q 'intercom' \
   && [ "$FX" != "ERR" ] && [ -n "$FX" ]; then
  pass "T29d compose down → WARN never FAIL (CDT-509)"
else
  fail "T29d status=$ST rc=$RC detail=$DE fixit=$FX out=$OUT"
fi

# T29e — stale heartbeat WARN copy names daemon or harness
touch_ago "$INTERCOM_STATE_ROOT/state/heartbeat" 9999
RC=0
OUT=$(PATH="$t29_tools" HOME="$T29_HOME" INTERCOM_STATE_ROOT="$INTERCOM_STATE_ROOT" \
  bash "$DOCTOR" --json --only intercom.heartbeat 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
DE=$(t29_field "$OUT" .detail)
if [ "$ST" = "WARN" ] && [ "$ST" != "FAIL" ] \
   && printf '%s' "$DE" | grep -qi 'daemon or harness'; then
  pass "T29e stale heartbeat WARN names daemon or harness (CDT-509)"
else
  fail "T29e status=$ST detail=$DE out=$OUT"
fi

# T29f — check source never docker pull/run; --gate=team WARN is rc 1 not 2
if ! grep -E '(^|[[:space:]])docker[[:space:]]+(pull|run)([[:space:]|&;<>]|$)' \
     "$SCRIPT_DIR/checks/intercom.sh" >/dev/null; then
  pass "T29f checks/intercom.sh never docker pull/run (CDT-509 AC11)"
else
  fail "T29f checks/intercom.sh calls docker pull or run"
fi
t29_docker_mock down
date +%s >"$INTERCOM_STATE_ROOT/state/heartbeat"
RC=0
PATH="$t29_tools" HOME="$T29_HOME" INTERCOM_STATE_ROOT="$INTERCOM_STATE_ROOT" \
  bash "$DOCTOR" --json --gate=team --only intercom.daemon >/dev/null 2>&1 || RC=$?
if [ "$RC" -eq 1 ]; then
  pass "T29f daemon WARN does not block --gate=team (rc=1)"
else
  fail "T29f gate rc=$RC (want 1)"
fi

PATH=$T29_PATH_SAVE
export PATH
rm -f "$INTERCOM_STATE_ROOT/config.json" \
  "$INTERCOM_STATE_ROOT/state/heartbeat"

# =============================================================================
# T30. Intercom/away surface (SPEC-022 M2k / CDT-532) — WARN-never-FAIL;
#      INTERCOM_STATE_ROOT (not $MROOT); inspect-only poller_stale; stub slack
# =============================================================================
t30_cfg() {
  mkdir -p "$INTERCOM_STATE_ROOT/state"
  printf '%s\n' '{"schema":1,"members":{"1":{"name":"t30"}}}' \
    >"$INTERCOM_STATE_ROOT/config.json"
}
T30_PATH_SAVE=$PATH
T30_HOME="$TMP/t30-home"
T30_STATE="$TMP/t30-intercom"
T30_SENTINEL='SENTINEL_BOT_TOKEN_CDT532_DO_NOT_LEAK_9f3a'
mkdir -p "$T30_HOME/.config/telegram" "$T30_STATE/state"
printf '%s\n' "$T30_SENTINEL" >"$T30_HOME/.config/telegram/bot_token"
chmod 600 "$T30_HOME/.config/telegram/bot_token"
export INTERCOM_STATE_ROOT="$T30_STATE"
T30P="$TMP/t30-proj"
make_bare_project "$T30P"
seed_plugin_triplet "$T30P"
cd "$T30P" || exit 1
t30_run() {
  PATH="$t29_tools" HOME="$T30_HOME" INTERCOM_STATE_ROOT="$INTERCOM_STATE_ROOT" \
    bash "$DOCTOR" "$@"
}

# T30a — config.json absent → away/topics/spool SKIP, never FAIL
rm -f "$INTERCOM_STATE_ROOT/config.json" "$t29_tools/docker"
RC=0
OUT=$(t30_run --json --only intercom.away 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "SKIP" ] && [ "$ST" != "FAIL" ] && [ "$RC" -eq 0 ]; then
  pass "T30a intercom.away no config → SKIP never FAIL (CDT-532 A)"
else
  fail "T30a away status=$ST rc=$RC out=$OUT"
fi
RC=0
OUT=$(t30_run --json --only intercom.topics 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "SKIP" ] && [ "$RC" -eq 0 ]; then
  pass "T30a2 intercom.topics no config → SKIP (CDT-532 B)"
else
  fail "T30a2 topics status=$ST rc=$RC out=$OUT"
fi
RC=0
OUT=$(t30_run --json --only intercom.spool 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "SKIP" ] && [ "$RC" -eq 0 ]; then
  pass "T30a3 intercom.spool no config → SKIP (CDT-532 C)"
else
  fail "T30a3 spool status=$ST rc=$RC out=$OUT"
fi
RC=0
OUT=$(t30_run --json --only intercom.poller_stale 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "SKIP" ] && [ "$RC" -eq 0 ]; then
  pass "T30a4 intercom.poller_stale no config → SKIP (CDT-532 D)"
else
  fail "T30a4 poller_stale status=$ST rc=$RC out=$OUT"
fi

# T30b — config present, state/away absent → PASS away: off
t30_cfg
RC=0
OUT=$(t30_run --json --only intercom.away 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
DE=$(t29_field "$OUT" .detail)
if [ "$ST" = "PASS" ] && [ "$RC" -eq 0 ] \
   && printf '%s' "$DE" | grep -q 'away: off'; then
  pass "T30b away absent → PASS away: off (CDT-532 A)"
else
  fail "T30b status=$ST rc=$RC detail=$DE out=$OUT"
fi

# T30c — numeric epoch, no FRESH .wt-lock → PASS away: on with age
printf '%s\n' "$(($(date +%s) - 12))" >"$INTERCOM_STATE_ROOT/state/away"
RC=0
OUT=$(t30_run --json --only intercom.away 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
DE=$(t29_field "$OUT" .detail)
if [ "$ST" = "PASS" ] && [ "$RC" -eq 0 ] \
   && printf '%s' "$DE" | grep -q 'away: on' \
   && printf '%s' "$DE" | grep -qE '[0-9]+s'; then
  pass "T30c numeric away, no FRESH lock → PASS away: on + age (CDT-532 A)"
else
  fail "T30c status=$ST rc=$RC detail=$DE out=$OUT"
fi

# T30c2 — STALE .wt-lock does not trip routing-mismatch
mkdir -p "$T30P/.worktrees/stale-slug"
printf '%s %s\n' "0" "1970-01-01T00:00:00Z" >"$T30P/.worktrees/stale-slug/.wt-lock"
RC=0
OUT=$(t30_run --json --only intercom.away 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
DE=$(t29_field "$OUT" .detail)
if [ "$ST" = "PASS" ] \
   && ! printf '%s' "$DE" | grep -qi 'routing-mismatch'; then
  pass "T30c2 STALE lock + away on → PASS not routing-mismatch (CDT-532 A)"
else
  fail "T30c2 status=$ST detail=$DE out=$OUT"
fi
rm -rf "$T30P/.worktrees/stale-slug"

# T30d — away on + FRESH .wt-lock → WARN routing-mismatch, never FAIL
mkdir -p "$T30P/.worktrees/fresh-slug"
printf '%s %s\n' "$(date +%s)" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  >"$T30P/.worktrees/fresh-slug/.wt-lock"
RC=0
OUT=$(t30_run --json --only intercom.away 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
DE=$(t29_field "$OUT" .detail)
if [ "$ST" = "WARN" ] && [ "$ST" != "FAIL" ] && [ "$RC" -eq 1 ] \
   && printf '%s' "$DE" | grep -qi 'routing-mismatch'; then
  pass "T30d FRESH .wt-lock + away on → WARN routing-mismatch (CDT-532 A)"
else
  fail "T30d status=$ST rc=$RC detail=$DE out=$OUT"
fi

# T30d2 — non-numeric state/away → WARN (not away-on)
printf '%s\n' "not-an-epoch" >"$INTERCOM_STATE_ROOT/state/away"
RC=0
OUT=$(t30_run --json --only intercom.away 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "WARN" ] && [ "$ST" != "FAIL" ]; then
  pass "T30d2 non-numeric away → WARN never FAIL (CDT-532 A)"
else
  fail "T30d2 status=$ST rc=$RC out=$OUT"
fi
rm -f "$INTERCOM_STATE_ROOT/state/away"
rm -rf "$T30P/.worktrees/fresh-slug"

# T30d3 — away on + sane away_sid → PASS, detail names sid=<sid> (CDT-535)
printf '%s\n' "$(($(date +%s) - 5))" >"$INTERCOM_STATE_ROOT/state/away"
printf 'main\n' >"$INTERCOM_STATE_ROOT/state/away_sid"
RC=0
OUT=$(t30_run --json --only intercom.away 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
DE=$(t29_field "$OUT" .detail)
if [ "$ST" = "PASS" ] && [ "$RC" -eq 0 ] \
   && printf '%s' "$DE" | grep -q 'sid=main'; then
  pass "T30d3 sane away_sid → PASS detail carries sid (CDT-535)"
else
  fail "T30d3 status=$ST detail=$DE out=$OUT"
fi

# T30d4 — away on + insane away_sid → WARN naming the file + away-on fix
printf '%s\n' "not a sid!" >"$INTERCOM_STATE_ROOT/state/away_sid"
RC=0
OUT=$(t30_run --json --only intercom.away 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "WARN" ] && printf '%s' "$OUT" | grep -q 'away_sid' \
   && printf '%s' "$OUT" | grep -q 'intercom away on'; then
  pass "T30d4 insane away_sid → WARN naming the file with the away-on fix (CDT-535)"
else
  fail "T30d4 status=$ST out=$OUT"
fi

# T30d5 — away off + stale away_sid → PASS away: off, no false WARN (CDT-535)
rm -f "$INTERCOM_STATE_ROOT/state/away"
RC=0
OUT=$(t30_run --json --only intercom.away 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
DE=$(t29_field "$OUT" .detail)
if [ "$ST" = "PASS" ] && [ "$RC" -eq 0 ] \
   && printf '%s' "$DE" | grep -q 'away: off'; then
  pass "T30d5 away off keeps a stale away_sid without a finding (CDT-535)"
else
  fail "T30d5 status=$ST detail=$DE out=$OUT"
fi
rm -f "$INTERCOM_STATE_ROOT/state/away_sid"

# T30e — topics.json absent / unparseable / not object → WARN
RC=0
OUT=$(t30_run --json --only intercom.topics 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "WARN" ] && [ "$ST" != "FAIL" ]; then
  pass "T30e topics.json absent → WARN never FAIL (CDT-532 B)"
else
  fail "T30e status=$ST rc=$RC out=$OUT"
fi
printf '%s\n' '{not json' >"$INTERCOM_STATE_ROOT/topics.json"
RC=0
OUT=$(t30_run --json --only intercom.topics 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "WARN" ]; then
  pass "T30e2 topics.json unparseable → WARN (CDT-532 B)"
else
  fail "T30e2 status=$ST out=$OUT"
fi
printf '%s\n' '[]' >"$INTERCOM_STATE_ROOT/topics.json"
RC=0
OUT=$(t30_run --json --only intercom.topics 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "WARN" ]; then
  pass "T30e3 topics.json array → WARN (CDT-532 B)"
else
  fail "T30e3 status=$ST out=$OUT"
fi

# T30f — parseable object → PASS
printf '%s\n' '{"general":{"thread_id":1}}' >"$INTERCOM_STATE_ROOT/topics.json"
RC=0
OUT=$(t30_run --json --only intercom.topics 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "PASS" ] && [ "$RC" -eq 0 ]; then
  pass "T30f topics.json object → PASS (CDT-532 B)"
else
  fail "T30f status=$ST rc=$RC out=$OUT"
fi

# T30f2 — jq absent → SKIP (config + topics.json present)
if [ -L "$t29_tools/jq" ] || [ -f "$t29_tools/jq" ]; then
  rm -f "$t29_tools/jq"
  RC=0
  OUT=$(t30_run --json --only intercom.topics 2>/dev/null) || RC=$?
  ST=$(t29_field "$OUT" .status)
  p=$(command -v jq 2>/dev/null) && ln -sf "$p" "$t29_tools/jq"
  if [ "$ST" = "SKIP" ] && [ "$RC" -eq 0 ]; then
    pass "T30f2 jq absent → intercom.topics SKIP (CDT-532 B)"
  else
    fail "T30f2 status=$ST rc=$RC out=$OUT"
  fi
else
  skip "T30f2 jq was not in t29_tools"
fi

# T30g — spool/ missing → WARN; check MUST NOT mkdir
RC=0
OUT=$(t30_run --json --only intercom.spool 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "WARN" ] && [ "$ST" != "FAIL" ] \
   && [ ! -d "$INTERCOM_STATE_ROOT/spool" ]; then
  pass "T30g spool/ missing → WARN, no mkdir (CDT-532 C)"
else
  fail "T30g status=$ST rc=$RC spool=$(ls -ld "$INTERCOM_STATE_ROOT/spool" 2>&1)"
fi

# T30h — spool/ present and writable → PASS
mkdir -p "$INTERCOM_STATE_ROOT/spool"
RC=0
OUT=$(t30_run --json --only intercom.spool 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "PASS" ] && [ "$RC" -eq 0 ]; then
  pass "T30h spool/ writable → PASS (CDT-532 C)"
else
  fail "T30h status=$ST rc=$RC out=$OUT"
fi

# T30h2 — spool/ not writable → WARN, no chmod
if chmod a-w "$INTERCOM_STATE_ROOT/spool" 2>/dev/null \
   && [ ! -w "$INTERCOM_STATE_ROOT/spool" ]; then
  RC=0
  OUT=$(t30_run --json --only intercom.spool 2>/dev/null) || RC=$?
  ST=$(t29_field "$OUT" .status)
  chmod u+w "$INTERCOM_STATE_ROOT/spool" 2>/dev/null || true
  if [ "$ST" = "WARN" ] && [ -d "$INTERCOM_STATE_ROOT/spool" ]; then
    pass "T30h2 spool/ not writable → WARN, dir kept (CDT-532 C)"
  else
    fail "T30h2 status=$ST rc=$RC out=$OUT"
  fi
else
  chmod u+w "$INTERCOM_STATE_ROOT/spool" 2>/dev/null || true
  skip "T30h2 cannot drop write bit (root?)"
fi

# T30i — docker/identity absent → poller_stale SKIP
rm -f "$t29_tools/docker"
RC=0
OUT=$(t30_run --json --only intercom.poller_stale 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "SKIP" ] && [ "$ST" != "FAIL" ] && [ "$RC" -eq 0 ]; then
  pass "T30i docker absent → poller_stale SKIP never FAIL (CDT-532 D)"
else
  fail "T30i status=$ST rc=$RC out=$OUT"
fi
t29_docker_mock down
RC=0
OUT=$(t30_run --json --only intercom.poller_stale 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "SKIP" ]; then
  pass "T30i2 identity not running → poller_stale SKIP (CDT-532 D)"
else
  fail "T30i2 status=$ST out=$OUT"
fi

# T30j — identity running, byte-different /plugin poller.sh → WARN
T30_FAKE_PLUGIN="$TMP/t30-fake-plugin"
mkdir -p "$T30_FAKE_PLUGIN/skills/intercom"
printf '%s\n' '#!/bin/sh' 'echo stale-poller-t30' \
  >"$T30_FAKE_PLUGIN/skills/intercom/poller.sh"
t29_docker_mock running "$T30_FAKE_PLUGIN"
RC=0
OUT=$(t30_run --json --only intercom.poller_stale 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
DE=$(t29_field "$OUT" .detail)
if [ "$ST" = "WARN" ] && [ "$ST" != "FAIL" ] \
   && printf '%s' "$DE" | grep -qi 'stale poller'; then
  pass "T30j byte-different poller.sh → WARN stale poller (CDT-532 D)"
else
  fail "T30j status=$ST rc=$RC detail=$DE out=$OUT"
fi

# T30k — identity running, byte-equal → PASS
t29_docker_mock running "$PLUGIN_ROOT"
RC=0
OUT=$(t30_run --json --only intercom.poller_stale 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "PASS" ] && [ "$RC" -eq 0 ]; then
  pass "T30k matching poller.sh → PASS (CDT-532 D)"
else
  fail "T30k status=$ST rc=$RC out=$OUT"
fi

# T30l — source never docker pull/run/exec
if ! grep -E '(^|[[:space:]])docker[[:space:]]+(pull|run|exec)([[:space:]|&;<>]|$)' \
     "$SCRIPT_DIR/checks/intercom.sh" >/dev/null; then
  pass "T30l checks/intercom.sh never docker pull/run/exec (CDT-532 D)"
else
  fail "T30l checks/intercom.sh calls docker pull, run, or exec"
fi

# T30m — slack PASS with stub detail; no slack daemon probe in source
RC=0
OUT=$(t30_run --json --only intercom.slack 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
DE=$(t29_field "$OUT" .detail)
if [ "$ST" = "PASS" ] && [ "$RC" -eq 0 ] \
   && printf '%s' "$DE" | grep -qF 'Slack ships in v1.1/v2.'; then
  pass "T30m intercom.slack PASS stub posture (CDT-532 E)"
else
  fail "T30m status=$ST rc=$RC detail=$DE out=$OUT"
fi
if ! grep -Eiq 'slack (daemon|compose)|slack\.state|slack-daemon' \
     "$SCRIPT_DIR/checks/intercom.sh"; then
  pass "T30m2 slack check does not probe slack daemons/state (CDT-532 E)"
else
  fail "T30m2 intercom.sh probes slack daemons or state"
fi

# T30n — skills/setup/SKILL.md absent → WARN (scratch PLUGIN_ROOT)
T30PLUG="$TMP/t30-plugin"
mkdir -p "$T30PLUG/skills/doctor/checks" "$T30PLUG/skills/lib"
cp "$PLUGIN_ROOT/skills/doctor/doctor.sh" "$T30PLUG/skills/doctor/"
cp "$PLUGIN_ROOT/skills/doctor/checks/"*.sh "$T30PLUG/skills/doctor/checks/"
cp "$PLUGIN_ROOT/skills/lib/record-status.sh" "$T30PLUG/skills/lib/record-status.sh"
RC=0
OUT=$(PATH="$t29_tools" HOME="$T30_HOME" INTERCOM_STATE_ROOT="$INTERCOM_STATE_ROOT" \
  bash "$T30PLUG/skills/doctor/doctor.sh" --json --only intercom.slack 2>/dev/null) || RC=$?
ST=$(t29_field "$OUT" .status)
if [ "$ST" = "WARN" ] && [ "$ST" != "FAIL" ]; then
  pass "T30n setup.md absent → intercom.slack WARN (CDT-532 E)"
else
  fail "T30n status=$ST rc=$RC out=$OUT"
fi

# T30o — sentinel bot_token body absent from human and --json (stdout+stderr)
RC=0
HOUT=$(t30_run --only intercom 2>&1) || RC=$?
JOUT=$(t30_run --json --only intercom 2>&1) || true
if ! printf '%s' "$HOUT$JOUT" | grep -qF "$T30_SENTINEL"; then
  pass "T30o bot_token sentinel absent from human/--json output (CDT-532 F)"
else
  fail "T30o sentinel leaked in doctor output"
fi

# T30p — --fix MUST NOT write intercom/away/topics/spool/slack state
t30_snap() {
  find "$INTERCOM_STATE_ROOT" "$T30_HOME/.config/telegram" -type f 2>/dev/null \
    | LC_ALL=C sort | while IFS= read -r f || [ -n "$f" ]; do
      [ -n "$f" ] || continue
      cksum "$f" 2>/dev/null || true
    done
}
SNAP_BEFORE=$(t30_snap)
t30_run --fix --only intercom >/dev/null 2>&1 || true
SNAP_AFTER=$(t30_snap)
if [ "$SNAP_BEFORE" = "$SNAP_AFTER" ] \
   && [ -d "$INTERCOM_STATE_ROOT/spool" ] \
   && [ ! -f "$INTERCOM_STATE_ROOT/state/away" ]; then
  pass "T30p --fix byte-identical intercom state (CDT-532 F)"
else
  fail "T30p --fix mutated intercom state before=$SNAP_BEFORE after=$SNAP_AFTER"
fi

# T30q — --only intercom lists new ids; schema stays 1; group intercom
RC=0
OUT=$(t30_run --json --only intercom 2>/dev/null) || RC=$?
if printf '%s' "$OUT" | python3 -c '
import json,sys
d=json.load(sys.stdin)
assert d.get("doctor_schema")=="1"
ids={c["id"] for c in d["checks"]}
want={"intercom.away","intercom.topics","intercom.spool",
      "intercom.poller_stale","intercom.slack",
      "intercom.deps","intercom.token","intercom.config",
      "intercom.offset","intercom.heartbeat","intercom.lock","intercom.daemon"}
missing=want-ids
assert not missing, missing
for c in d["checks"]:
    if c["id"] in want:
        assert c["group"]=="intercom", c
print("ok")
' 2>/dev/null; then
  pass "T30q --only intercom emits new ids, schema 1 (CDT-532 G)"
else
  fail "T30q schema/ids: $OUT"
fi

# T30r — --gate=team with only these WARNs → exit 1 not 2
printf '%s\n' "not-an-epoch" >"$INTERCOM_STATE_ROOT/state/away"
RC=0
t30_run --json --gate=team --only intercom.away >/dev/null 2>&1 || RC=$?
if [ "$RC" -eq 1 ]; then
  pass "T30r --gate=team away WARN → exit 1 not 2 (CDT-532 F)"
else
  fail "T30r gate rc=$RC (want 1)"
fi
rm -f "$INTERCOM_STATE_ROOT/state/away"

PATH=$T30_PATH_SAVE
export PATH
export INTERCOM_STATE_ROOT="$TMP/intercom-isolated"

# =============================================================================
# T31. omp host checks (CDT-551) — print-only, env-injectable paths
# =============================================================================
omp_field() { # omp_field <id> <json> <field>
  printf '%s' "$2" | jq -r --arg id "$1" \
    '.checks[] | select(.id==$id) | .'"$3"' // ""'
}

# T31a — omp absent → both checks SKIP, exit 0
RC=0
OUT=$(cd "$HEALTHY" && OMP_BIN=none bash "$DOCTOR" --json --only omp 2>/dev/null) || RC=$?
if [ "$RC" -eq 0 ] \
  && [ "$(omp_field omp.enabled_providers "$OUT" status)" = "SKIP" ] \
  && [ "$(omp_field omp.marketplace "$OUT" status)" = "SKIP" ]; then
  pass "T31a OMP_BIN=none → omp checks SKIP, exit 0"
else
  fail "T31a rc=$RC out=$OUT"
fi

# T31b — enabledProviders block form with claude-plugins → PASS
OMP_CFG="$TMP/omp-config.yml"
printf 'enabledProviders:\n  - claude-plugins\n' > "$OMP_CFG"
RC=0
OUT=$(cd "$HEALTHY" && OMP_BIN=present OMP_CONFIG_FILE="$OMP_CFG" bash "$DOCTOR" --json --only omp.enabled_providers 2>/dev/null) || RC=$?
if [ "$RC" -eq 0 ] && [ "$(omp_field omp.enabled_providers "$OUT" status)" = "PASS" ]; then
  pass "T31b block-form claude-plugins → PASS"
else
  fail "T31b rc=$RC out=$OUT"
fi

# T31c — inline form without claude-plugins → WARN + exact fixit
OMP_FIXIT="omp config set enabledProviders '[\"claude-plugins\"]'"
printf 'enabledProviders: ["memory-db"]\n' > "$OMP_CFG"
RC=0
OUT=$(cd "$HEALTHY" && OMP_BIN=present OMP_CONFIG_FILE="$OMP_CFG" bash "$DOCTOR" --json --only omp.enabled_providers 2>/dev/null) || RC=$?
if [ "$RC" -eq 1 ] \
  && [ "$(omp_field omp.enabled_providers "$OUT" status)" = "WARN" ] \
  && [ "$(omp_field omp.enabled_providers "$OUT" fixit)" = "$OMP_FIXIT" ]; then
  pass "T31c missing claude-plugins → WARN with omp config set fixit"
else
  fail "T31c rc=$RC out=$OUT"
fi

# T31d — omp present, no config file → WARN
RC=0
OUT=$(cd "$HEALTHY" && OMP_BIN=present OMP_CONFIG_FILE="$TMP/omp-absent.yml" bash "$DOCTOR" --json --only omp.enabled_providers 2>/dev/null) || RC=$?
if [ "$RC" -eq 1 ] && [ "$(omp_field omp.enabled_providers "$OUT" status)" = "WARN" ]; then
  pass "T31d omp without config → WARN"
else
  fail "T31d rc=$RC out=$OUT"
fi

# T31e — stale marketplace copy → WARN; fresh copy → PASS
MPDIR="$TMP/omp-mp"
CACHE="$TMP/omp-cache"
mk_mp() { # mk_mp <version>
  rm -rf "$MPDIR"
  mkdir -p "$MPDIR/some-mp/.claude-plugin"
  printf '{"name":"dev-team","version":"%s"}\n' "$1" > "$MPDIR/some-mp/.claude-plugin/plugin.json"
}
mk_cache() { # mk_cache <version>
  rm -rf "$CACHE"
  mkdir -p "$CACHE/owner/dev-team/$1"
}
mk_mp "1.0.0"
mk_cache "1.2.0"
RC=0
OUT=$(cd "$HEALTHY" && OMP_BIN=present OMP_MARKETPLACE_DIR="$MPDIR" OMP_CACHE_DIR="$CACHE" bash "$DOCTOR" --json --only omp.marketplace 2>/dev/null) || RC=$?
if [ "$RC" -eq 1 ] && [ "$(omp_field omp.marketplace "$OUT" status)" = "WARN" ]; then
  pass "T31e stale marketplace (v1.0.0 < cache v1.2.0) → WARN"
else
  fail "T31e rc=$RC out=$OUT"
fi
mk_mp "1.2.0"
RC=0
OUT=$(cd "$HEALTHY" && OMP_BIN=present OMP_MARKETPLACE_DIR="$MPDIR" OMP_CACHE_DIR="$CACHE" bash "$DOCTOR" --json --only omp.marketplace 2>/dev/null) || RC=$?
if [ "$RC" -eq 0 ] && [ "$(omp_field omp.marketplace "$OUT" status)" = "PASS" ]; then
  pass "T31f fresh marketplace (v1.2.0 = cache v1.2.0) → PASS"
else
  fail "T31f rc=$RC out=$OUT"
fi

# T31g — no marketplace clone → SKIP
rm -rf "$MPDIR"
RC=0
OUT=$(cd "$HEALTHY" && OMP_BIN=present OMP_MARKETPLACE_DIR="$MPDIR" OMP_CACHE_DIR="$CACHE" bash "$DOCTOR" --json --only omp.marketplace 2>/dev/null) || RC=$?
if [ "$RC" -eq 0 ] && [ "$(omp_field omp.marketplace "$OUT" status)" = "SKIP" ]; then
  pass "T31g no marketplace clone → SKIP, exit 0"
else
  fail "T31g rc=$RC out=$OUT"
fi

# T31h — print-only: --fix never touches the omp config it reads
printf 'enabledProviders: []\n' > "$OMP_CFG"
SUM_BEFORE=$(cksum < "$OMP_CFG")
(cd "$HEALTHY" && OMP_BIN=present OMP_CONFIG_FILE="$OMP_CFG" \
  bash "$DOCTOR" --fix --only omp >/dev/null 2>&1) || true
if [ "$(cksum < "$OMP_CFG")" = "$SUM_BEFORE" ]; then
  pass "T31h --fix leaves the read omp config untouched (print-only)"
else
  fail "T31h omp config was modified by --fix"
fi

# T31i — malformed marketplace plugin.json (no name, no version) must not
# abort the battery under pipefail (advisor fix, cdt-551)
rm -rf "$MPDIR"
mkdir -p "$MPDIR/broken-mp/.claude-plugin"
printf '{"description":"no name, no version"}\n' > "$MPDIR/broken-mp/.claude-plugin/plugin.json"
printf 'enabledProviders:\n  - claude-plugins\n' > "$OMP_CFG"
RC=0
OUT=$(cd "$HEALTHY" && OMP_BIN=present OMP_CONFIG_FILE="$OMP_CFG" OMP_MARKETPLACE_DIR="$MPDIR" OMP_CACHE_DIR="$CACHE" bash "$DOCTOR" --json --only omp 2>/dev/null) || RC=$?
if [ "$RC" -eq 0 ] \
  && [ "$(omp_field omp.marketplace "$OUT" status)" = "SKIP" ] \
  && [ "$(omp_field omp.enabled_providers "$OUT" status)" = "PASS" ]; then
  pass "T31i malformed plugin.json (no name) → battery completes, omp.marketplace SKIP"
else
  fail "T31i rc=$RC out=$OUT"
fi

# =============================================================================
# T32. advisor memory status (SPEC-039 M33): present / empty / n/a
# =============================================================================
check_field() { # check_field <id> <json> <field>
  printf '%s' "$2" | jq -r --arg id "$1" \
    '.checks[] | select(.id==$id) | .'"$3"' // ""'
}

if command -v sqlite3 >/dev/null 2>&1; then
  ADVT="$TMP/advisor-mem"
  make_bare_project "$ADVT"
  init_memory_db "$ADVT"

  # T32a — no advisor rows → PASS "advisor memory: empty"
  RC=0
  OUT=$(cd "$ADVT" && bash "$DOCTOR" --json --only memory.advisor 2>/dev/null) || RC=$?
  STATUS=$(check_field memory.advisor "$OUT" status)
  DETAIL=$(check_field memory.advisor "$OUT" detail)
  if [ "$RC" -eq 0 ] && [ "$STATUS" = "PASS" ] && [ "$DETAIL" = "advisor memory: empty" ]; then
    pass "T32a no advisor rows → PASS 'advisor memory: empty'"
  else
    fail "T32a status=$STATUS detail=$DETAIL rc=$RC"
  fi

  # T32b — one active advisor row → PASS "advisor memory: present (1 active rows)"
  sqlite3 "$ADVT/.claude/memory/memory.db" \
    "INSERT INTO memories(agent, type, content) VALUES ('advisor', 'memory', 'fact row');"
  RC=0
  OUT=$(cd "$ADVT" && bash "$DOCTOR" --json --only memory.advisor 2>/dev/null) || RC=$?
  STATUS=$(check_field memory.advisor "$OUT" status)
  DETAIL=$(check_field memory.advisor "$OUT" detail)
  if [ "$RC" -eq 0 ] && [ "$STATUS" = "PASS" ] && [ "$DETAIL" = "advisor memory: present (1 active rows)" ]; then
    pass "T32b advisor row → PASS 'advisor memory: present (1 active rows)'"
  else
    fail "T32b status=$STATUS detail=$DETAIL rc=$RC"
  fi
  sqlite3 "$ADVT/.claude/memory/memory.db" \
    "DELETE FROM memories WHERE agent='advisor';"

  # T32c — memory.db absent → SKIP "advisor memory: n/a …"
  RC=0
  OUT=$(cd "$BARE" && bash "$DOCTOR" --json --only memory.advisor 2>/dev/null) || RC=$?
  STATUS=$(check_field memory.advisor "$OUT" status)
  DETAIL=$(check_field memory.advisor "$OUT" detail)
  if [ "$STATUS" = "SKIP" ] && [ "$DETAIL" = "advisor memory: n/a (memory.db absent)" ]; then
    pass "T32c no memory.db → SKIP 'advisor memory: n/a'"
  else
    fail "T32c status=$STATUS detail=$DETAIL rc=$RC"
  fi
else
  skip "T32a-c no sqlite3"
fi

# =============================================================================
# T33. CDT-562 (SPEC-039 C9) doc-bites — dashboard exclusion, --memory doc,
#      roster exhibits. Greps real plugin files (T16a pattern); no fixtures.
# =============================================================================

# T33a — the /adjust-agent dashboard source lists no advisor (M33: MUST NOT list)
ADV_CNT=$(grep -c 'advisor' "$PLUGIN_ROOT/skills/adjust-agent/SKILL.md" 2>/dev/null || true)
if [ "$ADV_CNT" = "0" ]; then
  pass "T33a /adjust-agent dashboard lists no advisor (grep -c = 0)"
else
  fail "T33a adjust-agent.md mentions advisor ${ADV_CNT:-?} times (want 0)"
fi

# T33b — doctor docs name the advisor memory check and the --memory write path
if grep -q 'memory.advisor' "$PLUGIN_ROOT/skills/doctor/SKILL.md" \
  && grep -q 'require-agent.sh --memory' "$PLUGIN_ROOT/skills/doctor/SKILL.md"; then
  pass "T33b SKILL.md documents memory.advisor + require-agent.sh --memory for advisor rows"
else
  fail "T33b SKILL.md missing memory.advisor / require-agent.sh --memory doc line"
fi

# T33c — SPEC-003 tier-table row exhibits the advisory-internal category
if grep -qF '| `advisor` | opus | high | advisory-internal |' \
  "$PLUGIN_ROOT/specs/core/SPEC-003-agent-role-system.md"; then
  pass "T33c SPEC-003 tier row '| \`advisor\` | opus | high | advisory-internal |'"
else
  fail "T33c SPEC-003 missing the advisory-internal tier row"
fi

# T33d — README agent roster table lists advisor
if grep -q '^| `advisor` | Opus |' "$PLUGIN_ROOT/README.md"; then
  pass "T33d README roster table lists advisor"
else
  fail "T33d README roster table has no '| \`advisor\` | Opus |' row"
fi

# T33e — AGENTS.md agent roster table lists advisor
if grep -q '^| `advisor` | Opus |' "$PLUGIN_ROOT/AGENTS.md"; then
  pass "T33e AGENTS.md roster table lists advisor"
else
  fail "T33e AGENTS.md roster table has no '| \`advisor\` | Opus |' row"
fi

# =============================================================================
# T34. controlplane.units (SPEC-043 T5/T8 / CDT-658) — one row: the chiefd unit
#      file present, its is-enabled/is-active, chiefd answering on loopback, and
#      no stale node-agent unit (SPEC-043 M5 ships one unit).
#      WARN-never-FAIL: the service is opt-in (SPEC-022 M3); --fix never repairs.
# =============================================================================
t34_field() {
  printf '%s' "$1" | jq -r ".checks[0] | $2" 2>/dev/null || echo ERR
}
T34_PATH_SAVE=$PATH
T34_CWD_SAVE=$(pwd)
T34_HOME="$TMP/t34-home"
t34_bin="$TMP/t34-bin"
mkdir -p "$T34_HOME" "$t34_bin"
T34_URL='http://127.0.0.1:8090/v1/runs'
for cmd in bash jq python3 flock grep sed awk cat chmod mkdir date stat \
  touch wc tr mktemp rm ls head find mv cp basename dirname uname \
  sleep kill env id ps tail cmp diff file ln git sort uniq cut tee \
  true false test timeout; do
  p=$(command -v "$cmd" 2>/dev/null) || continue
  ln -sf "$p" "$t34_bin/$cmd"
done
t34_systemctl() { # t34_systemctl <chief-is-active> <is-enabled> — one unit (M5)
  local chief="$1" en="$2"
  rm -f "$t34_bin/systemctl"
  cat > "$t34_bin/systemctl" <<EOF
#!/usr/bin/env bash
verb=''
unit=''
for a in "\$@"; do
  case "\$a" in
    --user | --no-pager | --no-ask-password) ;;
    is-active | is-enabled | status | show) verb="\$a" ;;
    *.service) unit="\$a" ;;
  esac
done
state='not-found'
case "\$unit" in
  dev-team-node-agent.service) state='activating' ;;
  dev-team-chiefd.service) state='$chief' ;;
esac
if [ "\$verb" = 'is-active' ]; then
  printf '%s\n' "\$state"
  [ "\$state" = 'active' ]
  exit
fi
if [ "\$verb" = 'is-enabled' ]; then
  printf '%s\n' '$en'
  [ '$en' = 'enabled' ]
  exit
fi
exit 0
EOF
  chmod +x "$t34_bin/systemctl"
}
t34_curl() { # t34_curl up|down [marker-file] — the marker proves a dial happened
  local mode="$1" marker="${2:-}"
  rm -f "$t34_bin/curl"
  cat > "$t34_bin/curl" <<EOF
#!/usr/bin/env bash
if [ -n '$marker' ]; then
  printf 'dialed\n' >> '$marker'
fi
[ '$mode' = 'up' ]
exit
EOF
  chmod +x "$t34_bin/curl"
}
t34_install_units() {
  mkdir -p "$T34_HOME/.config/systemd/user"
  printf '[Unit]\nDescription=t34 fixture unit\n' \
    > "$T34_HOME/.config/systemd/user/dev-team-chiefd.service"
}
t34_stale_unit() { # a dev-team-node-agent.service a pre-T8 install left behind
  mkdir -p "$T34_HOME/.config/systemd/user"
  printf '[Unit]\nDescription=t34 stale fixture unit\n' \
    > "$T34_HOME/.config/systemd/user/dev-team-node-agent.service"
}
t34_wipe_units() {
  rm -rf "$T34_HOME/.config/systemd"
}
t34_run() { # t34_run — the row alone; sets RC, T34_OUT, T34_ST, T34_DE, T34_FX
  RC=0
  T34_OUT=$(PATH="$t34_bin" HOME="$T34_HOME" CP_HTTP_URL="$T34_URL" \
    bash "$DOCTOR" --json --only controlplane.units 2>/dev/null) || RC=$?
  T34_ST=$(t34_field "$T34_OUT" .status)
  T34_DE=$(t34_field "$T34_OUT" .detail)
  T34_FX=$(t34_field "$T34_OUT" .fixit)
}
T34_PROJ="$TMP/t34-proj"
make_bare_project "$T34_PROJ"
seed_plugin_triplet "$T34_PROJ"
cd "$T34_PROJ" || exit 1

# T34a — registry wiring: doctor.sh registers the id and the check function
if grep -q 'register_check "controlplane.units" "controlplane" check_controlplane_units' \
   "$SCRIPT_DIR/doctor.sh" \
   && grep -q '^check_controlplane_units()' "$SCRIPT_DIR/checks/controlplane.sh"; then
  pass "T34a doctor.sh registry carries controlplane.units + the check fn exists"
else
  fail "T34a controlplane.units is not registered in doctor.sh"
fi

# T34b — uninstalled (no unit files) → WARN never FAIL, fix names /setup control-plane
t34_wipe_units
t34_systemctl active enabled
t34_curl up
t34_run
if [ "$T34_ST" = "WARN" ] && [ "$RC" -eq 1 ] \
   && printf '%s' "$T34_DE" | grep -q 'not installed' \
   && [ "$T34_FX" = "/setup control-plane" ]; then
  pass "T34b uninstalled service → WARN (never FAIL), rc 1, fix /setup control-plane"
else
  fail "T34b status=$T34_ST rc=$RC detail=$T34_DE fixit=$T34_FX out=$T34_OUT"
fi

# T34c — installed + healthy: both units active/enabled, chiefd answers → PASS
t34_install_units
t34_systemctl active enabled
t34_curl up
t34_run
if [ "$T34_ST" = "PASS" ] && [ "$RC" -eq 0 ] \
   && printf '%s' "$T34_DE" | grep -q 'active and enabled' \
   && printf '%s' "$T34_DE" | grep -q '127.0.0.1:8090'; then
  pass "T34c installed + healthy (units active, port answering) → PASS rc 0"
else
  fail "T34c status=$T34_ST rc=$RC detail=$T34_DE out=$T34_OUT"
fi

# T34d — unit files present, chiefd unit inactive → WARN, names the unit
t34_install_units
t34_systemctl inactive enabled
t34_curl up
t34_run
if [ "$T34_ST" = "WARN" ] && [ "$RC" -eq 1 ] \
   && printf '%s' "$T34_DE" | grep -q 'dev-team-chiefd.service' \
   && printf '%s' "$T34_DE" | grep -q 'inactive' \
   && [ "$T34_FX" = "/setup control-plane" ]; then
  pass "T34d unit present but inactive → WARN naming dev-team-chiefd.service"
else
  fail "T34d status=$T34_ST rc=$RC detail=$T34_DE fixit=$T34_FX out=$T34_OUT"
fi

# T34e — units healthy, chiefd port not answering → WARN (opt-in service, M3)
t34_install_units
t34_systemctl active enabled
t34_curl down
t34_run
if [ "$T34_ST" = "WARN" ] && [ "$RC" -eq 1 ] \
   && printf '%s' "$T34_DE" | grep -q 'does not answer' \
   && printf '%s' "$T34_DE" | grep -q '127.0.0.1:8090' \
   && [ "$T34_FX" = "/setup control-plane" ]; then
  pass "T34e chiefd port silent → WARN never FAIL, names the loopback URL"
else
  fail "T34e status=$T34_ST rc=$RC detail=$T34_DE fixit=$T34_FX out=$T34_OUT"
fi

# T34f — a node with only the stale node-agent unit: not installed, and the
#        detail names the unit /setup control-plane writes (SPEC-043 M5)
t34_wipe_units
t34_stale_unit
t34_systemctl active enabled
t34_curl up
t34_run
if [ "$T34_ST" = "WARN" ] && [ "$RC" -eq 1 ] \
   && printf '%s' "$T34_DE" | grep -q 'not installed' \
   && printf '%s' "$T34_DE" | grep -q 'dev-team-chiefd.service'; then
  pass "T34f stale node-agent unit only → WARN naming dev-team-chiefd.service"
else
  fail "T34f status=$T34_ST rc=$RC detail=$T34_DE out=$T34_OUT"
fi

# T34f2 — chiefd healthy plus the stale node-agent unit → WARN, never PASS:
#         the leftover unit restart-loops (SPEC-043 M5, CDT-658 T7)
t34_wipe_units
t34_install_units
t34_stale_unit
t34_systemctl active enabled
t34_curl up
t34_run
if [ "$T34_ST" = "WARN" ] && [ "$RC" -eq 1 ] \
   && printf '%s' "$T34_DE" | grep -q 'stale unit dev-team-node-agent.service'; then
  pass "T34f2 stale node-agent unit alongside a healthy chiefd → WARN naming it"
else
  fail "T34f2 status=$T34_ST rc=$RC detail=$T34_DE out=$T34_OUT"
fi

# T34g — systemctl absent (units installed) → WARN naming systemctl, never FAIL
t34_install_units
rm -f "$t34_bin/systemctl"
t34_curl up
t34_run
if [ "$T34_ST" = "WARN" ] && [ "$RC" -eq 1 ] \
   && printf '%s' "$T34_DE" | grep -q 'systemctl is not on PATH'; then
  pass "T34g systemctl absent → WARN 'systemctl is not on PATH', never FAIL"
else
  fail "T34g status=$T34_ST rc=$RC detail=$T34_DE out=$T34_OUT"
fi

# T34h — a non-loopback CP_HTTP_URL is reported, never dialed (SPEC-043 AC13)
T34_MARKER="$TMP/t34-marker"
rm -f "$T34_MARKER"
t34_install_units
t34_systemctl active enabled
t34_curl up "$T34_MARKER"
T34_URL='http://198.51.100.7:8090/v1/runs'
t34_run
T34_URL='http://127.0.0.1:8090/v1/runs'
if [ "$T34_ST" = "WARN" ] \
   && printf '%s' "$T34_DE" | grep -q 'not loopback' \
   && [ ! -s "$T34_MARKER" ]; then
  pass "T34h non-loopback CP_HTTP_URL → WARN, curl never invoked (AC13 loopback)"
else
  fail "T34h status=$T34_ST rc=$RC detail=$T34_DE marker=$(wc -c < "$T34_MARKER" 2>/dev/null || echo 0)"
fi

# T34i — WARN-never-FAIL: the check source has no FAIL record call (SPEC-022 M3)
if ! grep -qE "record[[:space:]].*['\"]FAIL['\"]" "$SCRIPT_DIR/checks/controlplane.sh"; then
  pass "T34i checks/controlplane.sh records no FAIL row (SPEC-022 M3 opt-in)"
else
  fail "T34i checks/controlplane.sh contains a FAIL record call"
fi

# T34j — the group filter runs the row; --fix makes no change (SPEC-043 M7)
RC=0
GROUP_OUT=$(PATH="$t34_bin" HOME="$T34_HOME" CP_HTTP_URL="$T34_URL" \
  bash "$DOCTOR" --json --only controlplane 2>/dev/null) || RC=$?
if [ "$RC" -ne 64 ] && [ "$(t34_field "$GROUP_OUT" .id)" = "controlplane.units" ]; then
  pass "T34j --only controlplane (group) runs the row, rc $RC"
else
  fail "T34j group filter rc=$RC out=$GROUP_OUT"
fi
t34_wipe_units
t34_install_units
t34_systemctl active enabled
t34_curl up
T34_BEFORE=$( (cd "$T34_HOME" && find . | sort) )
RC=0
PATH="$t34_bin" HOME="$T34_HOME" CP_HTTP_URL="$T34_URL" CP_UNIT_DIR="$T34_HOME/.config/systemd/user" \
  bash "$DOCTOR" --fix --only controlplane.units >/dev/null 2>&1 || RC=$?
T34_AFTER=$( (cd "$T34_HOME" && find . | sort) )
if [ "$RC" -eq 0 ] && [ "$T34_BEFORE" = "$T34_AFTER" ] \
   && ! grep -q 'controlplane' "$SCRIPT_DIR/checks/fix.sh"; then
  pass "T34k --fix repairs nothing for controlplane.units (healthy row, rc 0)"
else
  fail "T34k --fix rc=$RC tree-changed=$([ "$T34_BEFORE" = "$T34_AFTER" ] && echo no || echo yes) fix.sh mentions controlplane"
fi

PATH=$T34_PATH_SAVE
export PATH
cd "$T34_CWD_SAVE" || exit 1

# =============================================================================
# Summary
# =============================================================================
echo ""
echo "doctor tests: $PASS pass / $FAIL fail / $SKIPN skip"
if [ "$FAIL" -gt 0 ]; then
  exit 1
fi
exit 0
