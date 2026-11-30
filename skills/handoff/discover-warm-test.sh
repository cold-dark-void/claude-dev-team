#!/usr/bin/env bash
# discover-warm-test.sh — CDT-79-6 / CDT-85 / CDT-92 warm session discovery.
# Run: bash skills/handoff/discover-warm-test.sh
set -u

# CDT-285: GNU/BSD-safe mtime helpers (touch -d / find -printf are absent on macOS).
# shellcheck source=../../tests/lib/mtimes.sh
HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$HERE/../../tests/lib/mtimes.sh"
# shellcheck source=../../tests/lib/path.sh
. "$HERE/../../tests/lib/path.sh"
DISCOVER="$HERE/discover-warm.sh"
FIXTURE="$HERE/fixtures/grok-chat-mini.jsonl"
ADAPTER="$HERE/grok-to-claude-jsonl.py"
# shellcheck source=../../tests/lib/hermetic.sh
. "$HERE/../../tests/lib/hermetic.sh"
hermetic_init

PASS=0; FAIL=0
ok()  { PASS=$((PASS+1)); }
bad() { FAIL=$((FAIL+1)); echo "FAIL: $*"; }

WORK=$(mktemp -d "${TMPDIR:-/tmp}/discover-warm-test.XXXXXX")
# A symlinked / trailing-slash TMPDIR (macOS) splits fixture buckets from the
# physical spelling discover-warm.sh live_cwd realpaths before encoding —
# canon WORK once so every fixture bucket matches the resolver's form.
WORK=$(path_canon "$WORK")
trap 'rm -rf "$WORK"; hermetic_cleanup' EXIT

# Isolate env so ambient session vars / live Grok sessions cannot leak.
unset CLAUDE_CODE_SESSION_ID CLAUDE_SESSION_ID SESSION_ID HANDOFF_SESSION_ID CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH
unset GROK_SESSION_ID GROK_TRANSCRIPT_PATH GROK_CWD CLAUDE_CWD
# dsh exports DSH_SESSION_ID into every Bash tool call, so a suite running inside
# a real dsh session has a live pin that would win the ladder and mine the
# developer's own session. Clear it; the dsh host is covered by
# discover-warm-dsh-test.sh with its own fixture root.
unset DSH_SESSION_ID DSH_TRANSCRIPT_PATH DSH_CWD DSH_ADAPTER DSH_HOME
unset HANDOFF_BRIDGE HANDOFF_DIR HANDOFF_BRIDGE_MAX_AGE
export CLAUDE_PROJECTS_DIR="$WORK/projects"
export GROK_SESSIONS_DIR="$WORK/grok-sessions"
export GROK_ADAPTER="$ADAPTER"
mkdir -p "$CLAUDE_PROJECTS_DIR/proj-a" "$CLAUDE_PROJECTS_DIR/proj-b" "$GROK_SESSIONS_DIR"
# Empty dsh root: a fixture-less host resolves nothing instead of ~/.dsh.
export DSH_SESSIONS_DIR="$WORK/dsh-sessions"
mkdir -p "$DSH_SESSIONS_DIR"
# Disable assemble locate fallback unless a test opts in.
export DISCOVER_ASSEMBLE="$WORK/no-such-assemble.py"

SID="warm-disc-sess-001"
OLD="$CLAUDE_PROJECTS_DIR/proj-a/${SID}.jsonl"
NEW="$CLAUDE_PROJECTS_DIR/proj-b/${SID}.jsonl"
printf '{"type":"user","uuid":"u1"}\n' >"$OLD"
printf '{"type":"user","uuid":"u2"}\n' >"$NEW"
# Older mtime on OLD, newer on NEW
touch_when "$OLD" "2020-01-01 00:00:00" || true

touch "$NEW"

# ---- T0: script present ----
if [ -x "$DISCOVER" ]; then ok; else bad "T0 discover-warm.sh missing/not executable"; fi

# ---- T1: CLAUDE_SESSION_ID + stem newest mtime ----
export CLAUDE_SESSION_ID="$SID"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t1.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$SID" ] && [ "$GOT_TR" = "$NEW" ]; then ok
else bad "T1 newest stem rc=$RC sid=$GOT_SID tr=$GOT_TR err=$(cat "$WORK/t1.err")"; fi
unset CLAUDE_SESSION_ID

# ---- T2: HANDOFF_SESSION_ID fallback (generic SESSION_ID is not a pin) ----
export HANDOFF_SESSION_ID="$SID"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t2.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$SID" ]; then ok
else bad "T2 HANDOFF_SESSION_ID rc=$RC sid=$GOT_SID"; fi
unset HANDOFF_SESSION_ID

# ---- T3: CLAUDE_TRANSCRIPT_PATH wins over stem ----
export CLAUDE_SESSION_ID="$SID"
export CLAUDE_TRANSCRIPT_PATH="$OLD"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t3.err")
RC=$?
set -e
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
# realpath may resolve; compare basenames / -ef
if [ "$RC" -eq 0 ] && [ -f "$GOT_TR" ] && [ "$GOT_TR" -ef "$OLD" ]; then ok
else bad "T3 transcript env override tr=$GOT_TR want=$OLD"; fi
unset CLAUDE_TRANSCRIPT_PATH CLAUDE_SESSION_ID

# ---- T4: derive session id from transcript basename when ids unset ----
export CLAUDE_TRANSCRIPT_PATH="$NEW"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t4.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$SID" ]; then ok
else bad "T4 derive sid from path rc=$RC sid=$GOT_SID err=$(cat "$WORK/t4.err")"; fi
unset CLAUDE_TRANSCRIPT_PATH

# ---- T5: missing everything → exit 1 + clear message ----
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t5.err")
RC=$?
set -e
if [ "$RC" -eq 1 ] && grep -qi 'could not resolve this session' "$WORK/t5.err"; then ok
else bad "T5 empty env want rc=1 clear msg got rc=$RC err=$(cat "$WORK/t5.err")"; fi

# ---- T6: id set but no jsonl → exit 1 ----
export CLAUDE_SESSION_ID="no-such-session-zzz"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t6.err")
RC=$?
set -e
if [ "$RC" -eq 1 ] && grep -qi 'could not locate transcript' "$WORK/t6.err"; then ok
else bad "T6 missing jsonl rc=$RC err=$(cat "$WORK/t6.err")"; fi
unset CLAUDE_SESSION_ID

# ---- T7: unsafe session id rejected ----
export CLAUDE_SESSION_ID='evil/../id'
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t7.err")
RC=$?
set -e
if [ "$RC" -eq 1 ] && grep -qi 'unsafe' "$WORK/t7.err"; then ok
else bad "T7 unsafe id rc=$RC err=$(cat "$WORK/t7.err")"; fi
unset CLAUDE_SESSION_ID

# ---- T8: CLAUDE_SESSION_ID beats SESSION_ID ----
export CLAUDE_SESSION_ID="$SID"
export SESSION_ID="other-should-lose"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t8.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$SID" ]; then ok
else bad "T8 precedence CLAUDE_SESSION_ID wins got=$GOT_SID"; fi
unset CLAUDE_SESSION_ID SESSION_ID

# ---- T9: fail diagnostic bans freeform live-context (CDT-85 AC-8) ----
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t9.err")
RC=$?
set -e
if [ "$RC" -eq 1 ] \
   && grep -qi 'could not resolve this session' "$WORK/t9.err" \
   && grep -qi 'freeform' "$WORK/t9.err" \
   && grep -qiE 'Non-Claude|Grok' "$WORK/t9.err"; then ok
else bad "T9 honesty diagnostic rc=$RC err=$(cat "$WORK/t9.err")"; fi

# ---- T10: write session-id bridge on success (CDT-85 AC-4) ----
export CLAUDE_SESSION_ID="$SID"
export HANDOFF_BRIDGE="$WORK/bridge-write.json"
rm -f "$HANDOFF_BRIDGE"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t10.err")
RC=$?
set -e
if [ "$RC" -eq 0 ] && [ -f "$HANDOFF_BRIDGE" ] \
   && grep -q "\"session_id\": \"$SID\"" "$HANDOFF_BRIDGE" \
   && grep -q 'transcript_path' "$HANDOFF_BRIDGE" \
   && grep -q 'discover-warm' "$HANDOFF_BRIDGE"; then ok
else bad "T10 bridge write rc=$RC bridge=$(cat "$HANDOFF_BRIDGE" 2>/dev/null) err=$(cat "$WORK/t10.err")"; fi
unset CLAUDE_SESSION_ID HANDOFF_BRIDGE

# ---- T11: read session-id from bridge when env empty (CDT-85) ----
export HANDOFF_BRIDGE="$WORK/bridge-read.json"
# Point bridge at NEW transcript path
python3 -c '
import datetime, json, sys
now = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
json.dump({
  "session_id": sys.argv[1],
  "transcript_path": sys.argv[2],
  "updated_at": now,
  "source": "test",
}, open(sys.argv[3], "w"), indent=2)
' "$SID" "$NEW" "$HANDOFF_BRIDGE"
unset CLAUDE_SESSION_ID SESSION_ID CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH
# Hide projects dir so stem search cannot win without bridge
export CLAUDE_PROJECTS_DIR="$WORK/projects-empty"
mkdir -p "$CLAUDE_PROJECTS_DIR"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t11.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$SID" ] && [ -f "$GOT_TR" ] && [ "$GOT_TR" -ef "$NEW" ]; then ok
else bad "T11 bridge read rc=$RC sid=$GOT_SID tr=$GOT_TR err=$(cat "$WORK/t11.err")"; fi
# restore projects dir for remaining tests
export CLAUDE_PROJECTS_DIR="$WORK/projects"
unset HANDOFF_BRIDGE

# ---- T12: cwd-newest project dir bridge when env empty (CDT-85) ----
unset CLAUDE_SESSION_ID SESSION_ID CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH HANDOFF_BRIDGE HANDOFF_DIR
export CLAUDE_PROJECTS_DIR="$WORK/projects"
# Encode a fake abs cwd into projects layout
FAKE_CWD="$WORK/fake-proj"
mkdir -p "$FAKE_CWD"
ENC=$(python3 "$HERE/../transcript-parse/hosts.py" encode-project --cwd "$FAKE_CWD")
mkdir -p "$CLAUDE_PROJECTS_DIR/$ENC"
CW_SID="cwd-bridge-sess-99"
CW_TR="$CLAUDE_PROJECTS_DIR/$ENC/${CW_SID}.jsonl"
printf '{"type":"user","uuid":"cw1"}\n' >"$CW_TR"
export CLAUDE_CWD="$FAKE_CWD"
# Isolate bridge write
export HANDOFF_BRIDGE="$WORK/bridge-cwd.json"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t12.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$CW_SID" ] && [ -f "$GOT_TR" ] && [ "$GOT_TR" -ef "$CW_TR" ]; then ok
else bad "T12 cwd-newest rc=$RC sid=$GOT_SID tr=$GOT_TR err=$(cat "$WORK/t12.err")"; fi
unset CLAUDE_CWD HANDOFF_BRIDGE

# =====================================================================
# CDT-92 dual-host (Grok) cases — append only; Claude T0–T12 must stay green
# =====================================================================

# Helper: install fixture chat_history under GROK_SESSIONS_DIR/<urlenc>/<sid>/
install_grok_session() {
  local sid="$1" dest_dir enc cwd
  cwd="${2:-$WORK/fake-grok-cwd}"
  mkdir -p "$cwd"
  enc=$(python3 -c 'import sys,urllib.parse; print(urllib.parse.quote(sys.argv[1], safe=""))' "$cwd")
  dest_dir="$GROK_SESSIONS_DIR/$enc/$sid"
  mkdir -p "$dest_dir"
  cp "$FIXTURE" "$dest_dir/chat_history.jsonl"
  printf '%s\n' "$dest_dir/chat_history.jsonl"
}

# ---- T13: GROK_TRANSCRIPT_PATH → sid from parent dir; prepare-ready has phrase ----
unset CLAUDE_SESSION_ID SESSION_ID CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH
unset GROK_SESSION_ID GROK_TRANSCRIPT_PATH HANDOFF_BRIDGE HANDOFF_DIR CLAUDE_CWD
export GROK_SESSIONS_DIR="$WORK/grok-sessions"
export CLAUDE_PROJECTS_DIR="$WORK/projects-empty-t13"
mkdir -p "$CLAUDE_PROJECTS_DIR" "$GROK_SESSIONS_DIR"
G13_SID="grok-t13-sess-001"
G13_CWD="$WORK/fake-grok-cwd-t13"
G13_SRC=$(install_grok_session "$G13_SID" "$G13_CWD")
export GROK_TRANSCRIPT_PATH="$G13_SRC"
export GROK_CWD="$G13_CWD"
export HANDOFF_BRIDGE="$WORK/bridge-t13.json"
rm -f "$HANDOFF_BRIDGE"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t13.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$G13_SID" ] && [ -f "$GOT_TR" ] \
   && grep -q 'message' "$GOT_TR" \
   && grep -q 'CDT92-FIXTURE-PHRASE-ALPHA' "$GOT_TR"; then ok
else bad "T13 GROK_TRANSCRIPT_PATH rc=$RC sid=$GOT_SID tr=$GOT_TR err=$(cat "$WORK/t13.err")"; fi
unset GROK_TRANSCRIPT_PATH GROK_CWD HANDOFF_BRIDGE

# ---- T14: cwd-newest Grok mtime wins among sessions ----
unset CLAUDE_SESSION_ID SESSION_ID CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH
unset GROK_SESSION_ID GROK_TRANSCRIPT_PATH HANDOFF_BRIDGE
export GROK_SESSIONS_DIR="$WORK/grok-sessions-t14"
export CLAUDE_PROJECTS_DIR="$WORK/projects-empty-t14"
mkdir -p "$CLAUDE_PROJECTS_DIR" "$GROK_SESSIONS_DIR"
G14_CWD="$WORK/fake-grok-cwd-t14"
G14_OLD_SID="grok-t14-old"
G14_NEW_SID="grok-t14-new"
G14_OLD=$(install_grok_session "$G14_OLD_SID" "$G14_CWD")
G14_NEW=$(install_grok_session "$G14_NEW_SID" "$G14_CWD")
touch_when "$G14_OLD" "2020-01-01 00:00:00" || true
touch "$G14_NEW"
export GROK_CWD="$G14_CWD"
export HANDOFF_BRIDGE="$WORK/bridge-t14.json"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t14.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$G14_NEW_SID" ] && [ -f "$GOT_TR" ]; then ok
else bad "T14 cwd-newest Grok rc=$RC sid=$GOT_SID want=$G14_NEW_SID err=$(cat "$WORK/t14.err")"; fi
unset GROK_CWD HANDOFF_BRIDGE

# ---- T15: stale Claude bridge loses to live Grok (AC3) ----
unset CLAUDE_SESSION_ID SESSION_ID CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH
unset GROK_SESSION_ID GROK_TRANSCRIPT_PATH
export GROK_SESSIONS_DIR="$WORK/grok-sessions-t15"
export CLAUDE_PROJECTS_DIR="$WORK/projects-t15"
mkdir -p "$CLAUDE_PROJECTS_DIR/proj-a" "$GROK_SESSIONS_DIR"
# Stale Claude bridge pointing at Claude jsonl
CLAUDE_STALE_SID="claude-stale-bridge-99"
CLAUDE_STALE_TR="$CLAUDE_PROJECTS_DIR/proj-a/${CLAUDE_STALE_SID}.jsonl"
printf '{"type":"user","uuid":"stale"}\n' >"$CLAUDE_STALE_TR"
export HANDOFF_BRIDGE="$WORK/bridge-t15-stale.json"
python3 -c '
import json, sys
json.dump({
  "session_id": sys.argv[1],
  "transcript_path": sys.argv[2],
  "updated_at": "2020-01-01T00:00:00Z",
  "source": "stale-claude",
  "host": "claude",
}, open(sys.argv[3], "w"), indent=2)
' "$CLAUDE_STALE_SID" "$CLAUDE_STALE_TR" "$HANDOFF_BRIDGE"
# Live Grok session for cwd
G15_SID="grok-t15-live"
G15_CWD="$WORK/fake-grok-cwd-t15"
G15_SRC=$(install_grok_session "$G15_SID" "$G15_CWD")
export GROK_CWD="$G15_CWD"
# Also plant Claude cwd-newest so Claude path would resolve if Grok skipped
export CLAUDE_CWD="$G15_CWD"
ENC15=$(python3 "$HERE/../transcript-parse/hosts.py" encode-project --cwd "$G15_CWD")
mkdir -p "$CLAUDE_PROJECTS_DIR/$ENC15"
printf '{"type":"user","uuid":"cwd-claude"}\n' \
  >"$CLAUDE_PROJECTS_DIR/$ENC15/claude-cwd-tip.jsonl"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t15.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$G15_SID" ] && [ -f "$GOT_TR" ] \
   && grep -q 'CDT92-FIXTURE-PHRASE-ALPHA' "$GOT_TR" \
   && [ "$GOT_SID" != "$CLAUDE_STALE_SID" ]; then ok
else bad "T15 AC3 Grok over stale Claude bridge rc=$RC sid=$GOT_SID tr=$GOT_TR err=$(cat "$WORK/t15.err")"; fi
# Bridge rewritten to Grok id
if [ -f "$HANDOFF_BRIDGE" ] \
   && grep -q "\"session_id\": \"$G15_SID\"" "$HANDOFF_BRIDGE" \
   && grep -q '"host": "grok"' "$HANDOFF_BRIDGE"; then ok
else bad "T15b bridge rewrite to Grok bridge=$(cat "$HANDOFF_BRIDGE" 2>/dev/null)"; fi
unset GROK_CWD CLAUDE_CWD HANDOFF_BRIDGE

# ---- T16: CLAUDE_TRANSCRIPT_PATH pointing at Grok chat_history (AC2.2) ----
unset CLAUDE_SESSION_ID SESSION_ID TRANSCRIPT_PATH GROK_SESSION_ID GROK_TRANSCRIPT_PATH
export GROK_SESSIONS_DIR="$WORK/grok-sessions-t16"
export CLAUDE_PROJECTS_DIR="$WORK/projects-empty-t16"
mkdir -p "$CLAUDE_PROJECTS_DIR" "$GROK_SESSIONS_DIR"
G16_SID="grok-t16-via-claude-env"
G16_CWD="$WORK/fake-grok-cwd-t16"
G16_SRC=$(install_grok_session "$G16_SID" "$G16_CWD")
export CLAUDE_TRANSCRIPT_PATH="$G16_SRC"
export GROK_CWD="$G16_CWD"
export HANDOFF_BRIDGE="$WORK/bridge-t16.json"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t16.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$G16_SID" ] && [ -f "$GOT_TR" ] \
   && grep -q 'CDT92-FIXTURE-PHRASE-ALPHA' "$GOT_TR"; then ok
else bad "T16 CLAUDE_TRANSCRIPT_PATH=Grok chat_history rc=$RC sid=$GOT_SID err=$(cat "$WORK/t16.err")"; fi
unset CLAUDE_TRANSCRIPT_PATH GROK_CWD HANDOFF_BRIDGE

# ---- T17: Claude-only path still works when no Grok (AC9 regression) ----
unset CLAUDE_SESSION_ID SESSION_ID CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH
unset GROK_SESSION_ID GROK_TRANSCRIPT_PATH GROK_CWD CLAUDE_CWD
export GROK_SESSIONS_DIR="$WORK/grok-sessions-empty-t17"
export CLAUDE_PROJECTS_DIR="$WORK/projects"
mkdir -p "$GROK_SESSIONS_DIR"
export CLAUDE_SESSION_ID="$SID"
export HANDOFF_BRIDGE="$WORK/bridge-t17.json"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t17.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$SID" ] && [ -f "$GOT_TR" ] && [ "$GOT_TR" -ef "$NEW" ]; then ok
else bad "T17 Claude-only regression rc=$RC sid=$GOT_SID tr=$GOT_TR err=$(cat "$WORK/t17.err")"; fi
# host=claude on bridge
if [ -f "$HANDOFF_BRIDGE" ] && grep -q '"host": "claude"' "$HANDOFF_BRIDGE"; then ok
else bad "T17b bridge host=claude bridge=$(cat "$HANDOFF_BRIDGE" 2>/dev/null)"; fi
unset CLAUDE_SESSION_ID HANDOFF_BRIDGE

# ---- T18: bridge host + source path on Grok success (AC12/AC13) ----
unset CLAUDE_SESSION_ID SESSION_ID CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH
export GROK_SESSIONS_DIR="$WORK/grok-sessions-t18"
export CLAUDE_PROJECTS_DIR="$WORK/projects-empty-t18"
mkdir -p "$CLAUDE_PROJECTS_DIR" "$GROK_SESSIONS_DIR"
G18_SID="grok-t18-bridge"
G18_CWD="$WORK/fake-grok-cwd-t18"
G18_SRC=$(install_grok_session "$G18_SID" "$G18_CWD")
export GROK_SESSION_ID="$G18_SID"
export GROK_CWD="$G18_CWD"
export HANDOFF_BRIDGE="$WORK/bridge-t18.json"
rm -f "$HANDOFF_BRIDGE"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t18.err")
RC=$?
set -e
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ "$RC" -eq 0 ] && [ -f "$HANDOFF_BRIDGE" ] \
   && grep -q "\"session_id\": \"$G18_SID\"" "$HANDOFF_BRIDGE" \
   && grep -q '"host": "grok"' "$HANDOFF_BRIDGE" \
   && grep -q 'chat_history.jsonl' "$HANDOFF_BRIDGE" \
   && ! grep -q 'handoff-grok-adapt' "$HANDOFF_BRIDGE" \
   && [ -f "$GOT_TR" ] && grep -q 'message' "$GOT_TR"; then ok
else bad "T18 bridge source+host rc=$RC bridge=$(cat "$HANDOFF_BRIDGE" 2>/dev/null) tr=$GOT_TR err=$(cat "$WORK/t18.err")"; fi
unset GROK_SESSION_ID GROK_CWD HANDOFF_BRIDGE

# ---- T19: neither host resolvable → fail hard (AC10) ----
unset CLAUDE_SESSION_ID SESSION_ID CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH
unset GROK_SESSION_ID GROK_TRANSCRIPT_PATH GROK_CWD CLAUDE_CWD HANDOFF_BRIDGE HANDOFF_DIR
export GROK_SESSIONS_DIR="$WORK/grok-sessions-empty-t19"
export CLAUDE_PROJECTS_DIR="$WORK/projects-empty-t19"
mkdir -p "$GROK_SESSIONS_DIR" "$CLAUDE_PROJECTS_DIR"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t19.err")
RC=$?
set -e
if [ "$RC" -eq 1 ] \
   && grep -qi 'could not resolve this session' "$WORK/t19.err" \
   && grep -qi 'freeform' "$WORK/t19.err" \
   && grep -qiE 'Grok|GROK_' "$WORK/t19.err"; then ok
else bad "T19 neither host rc=$RC err=$(cat "$WORK/t19.err")"; fi

# ---- T20: live CLAUDE_SESSION_ID beats Grok cwd-newest (no hijack) ----
# Dual-present: same cwd has Grok chat_history AND resolvable Claude session.
# Bare /handoff in live Claude must not mine yesterday's Grok tip.
unset CLAUDE_SESSION_ID SESSION_ID CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH
unset GROK_SESSION_ID GROK_TRANSCRIPT_PATH
export GROK_SESSIONS_DIR="$WORK/grok-sessions-t20"
export CLAUDE_PROJECTS_DIR="$WORK/projects-t20"
mkdir -p "$CLAUDE_PROJECTS_DIR/proj-live" "$GROK_SESSIONS_DIR"
G20_CWD="$WORK/fake-dual-cwd-t20"
G20_GROK_SID="grok-sid-stale-111"
G20_CLAUDE_SID="claude-sid-live-999"
G20_SRC=$(install_grok_session "$G20_GROK_SID" "$G20_CWD")
# Make Grok tip "newer" so a pure mtime heuristic would prefer it
touch "$G20_SRC"
CLAUDE_LIVE_TR="$CLAUDE_PROJECTS_DIR/proj-live/${G20_CLAUDE_SID}.jsonl"
printf '{"type":"user","uuid":"live-claude-u1","message":{"role":"user","content":"LIVE-CLAUDE-SESSION"}}\n' \
  >"$CLAUDE_LIVE_TR"
touch_when "$CLAUDE_LIVE_TR" "2020-01-01 00:00:00" || true

export CLAUDE_SESSION_ID="$G20_CLAUDE_SID"
export GROK_CWD="$G20_CWD"
export CLAUDE_CWD="$G20_CWD"
export HANDOFF_BRIDGE="$WORK/bridge-t20.json"
rm -f "$HANDOFF_BRIDGE"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t20.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$G20_CLAUDE_SID" ] \
   && [ "$GOT_TR" = "$CLAUDE_LIVE_TR" ] \
   && [ "$GOT_SID" != "$G20_GROK_SID" ]; then ok
else bad "T20 Claude env beats Grok cwd rc=$RC sid=$GOT_SID want=$G20_CLAUDE_SID tr=$GOT_TR err=$(cat "$WORK/t20.err")"; fi
if [ -f "$HANDOFF_BRIDGE" ] && grep -q '"host": "claude"' "$HANDOFF_BRIDGE" \
   && grep -q "\"session_id\": \"$G20_CLAUDE_SID\"" "$HANDOFF_BRIDGE"; then ok
else bad "T20b bridge host=claude bridge=$(cat "$HANDOFF_BRIDGE" 2>/dev/null)"; fi
unset CLAUDE_SESSION_ID GROK_CWD CLAUDE_CWD HANDOFF_BRIDGE

# ---- T21: GROK_SESSION_ID still wins over CLAUDE_SESSION_ID (explicit Grok) ----
unset CLAUDE_SESSION_ID SESSION_ID CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH
unset GROK_TRANSCRIPT_PATH
export GROK_SESSIONS_DIR="$WORK/grok-sessions-t21"
export CLAUDE_PROJECTS_DIR="$WORK/projects-t21"
mkdir -p "$CLAUDE_PROJECTS_DIR/proj-a" "$GROK_SESSIONS_DIR"
G21_CWD="$WORK/fake-dual-cwd-t21"
G21_GROK_SID="grok-sid-explicit-222"
G21_CLAUDE_SID="claude-sid-also-333"
G21_SRC=$(install_grok_session "$G21_GROK_SID" "$G21_CWD")
printf '{"type":"user","uuid":"c21"}\n' \
  >"$CLAUDE_PROJECTS_DIR/proj-a/${G21_CLAUDE_SID}.jsonl"
export GROK_SESSION_ID="$G21_GROK_SID"
export CLAUDE_SESSION_ID="$G21_CLAUDE_SID"
export GROK_CWD="$G21_CWD"
export HANDOFF_BRIDGE="$WORK/bridge-t21.json"
rm -f "$HANDOFF_BRIDGE"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t21.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$G21_GROK_SID" ] && [ -f "$GOT_TR" ] \
   && grep -q 'CDT92-FIXTURE-PHRASE-ALPHA' "$GOT_TR"; then ok
else bad "T21 explicit GROK_SESSION_ID wins rc=$RC sid=$GOT_SID err=$(cat "$WORK/t21.err")"; fi
if [ -f "$HANDOFF_BRIDGE" ] && grep -q '"host": "grok"' "$HANDOFF_BRIDGE"; then ok
else bad "T21b bridge host=grok bridge=$(cat "$HANDOFF_BRIDGE" 2>/dev/null)"; fi
unset GROK_SESSION_ID CLAUDE_SESSION_ID GROK_CWD HANDOFF_BRIDGE

# ---- T22: chat_history outside GROK_SESSIONS_DIR is not a Grok source ----
unset CLAUDE_SESSION_ID SESSION_ID TRANSCRIPT_PATH GROK_SESSION_ID GROK_TRANSCRIPT_PATH
export GROK_SESSIONS_DIR="$WORK/grok-sessions-t22"
export CLAUDE_PROJECTS_DIR="$WORK/projects-t22"
mkdir -p "$GROK_SESSIONS_DIR" "$CLAUDE_PROJECTS_DIR/proj-a"
G22_CLAUDE_SID="claude-sid-t22"
printf '{"type":"user","uuid":"t22"}\n' \
  >"$CLAUDE_PROJECTS_DIR/proj-a/${G22_CLAUDE_SID}.jsonl"
OUTSIDE="$WORK/outside-t22/chat_history.jsonl"
mkdir -p "$(dirname "$OUTSIDE")"
cp "$FIXTURE" "$OUTSIDE"
export CLAUDE_TRANSCRIPT_PATH="$OUTSIDE"
export CLAUDE_SESSION_ID="$G22_CLAUDE_SID"
export HANDOFF_BRIDGE="$WORK/bridge-t22.json"
rm -f "$HANDOFF_BRIDGE"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t22.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
# Outside path must not be accepted as Grok (no host:grok / no adapt). Claude sid wins.
# (CLAUDE_TRANSCRIPT_PATH still wins for Claude resolve_transcript path precedence —
# that is separate; the bug was treating any chat_history basename as Grok.)
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$G22_CLAUDE_SID" ] \
   && ! printf '%s' "$GOT_TR" | grep -q 'handoff-grok-adapt'; then ok
else bad "T22 outside chat_history not Grok rc=$RC sid=$GOT_SID tr=$GOT_TR err=$(cat "$WORK/t22.err")"; fi
if [ -f "$HANDOFF_BRIDGE" ] && grep -q '"host": "claude"' "$HANDOFF_BRIDGE" \
   && ! grep -q '"host": "grok"' "$HANDOFF_BRIDGE"; then ok
else bad "T22b bridge host=claude bridge=$(cat "$HANDOFF_BRIDGE" 2>/dev/null)"; fi
unset CLAUDE_TRANSCRIPT_PATH CLAUDE_SESSION_ID HANDOFF_BRIDGE

# =====================================================================
# CDT-104 — CLAUDE_CODE_SESSION_ID precedence
# =====================================================================

# ---- T23: CLAUDE_CODE_SESSION_ID alone resolves Claude session ----
unset CLAUDE_SESSION_ID SESSION_ID CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH
unset GROK_SESSION_ID GROK_TRANSCRIPT_PATH GROK_CWD CLAUDE_CWD HANDOFF_BRIDGE HANDOFF_DIR
export CLAUDE_PROJECTS_DIR="$WORK/projects"
export GROK_SESSIONS_DIR="$WORK/grok-sessions-empty-t23"
mkdir -p "$GROK_SESSIONS_DIR"
export CLAUDE_CODE_SESSION_ID="$SID"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t23.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$SID" ] && [ "$GOT_TR" = "$NEW" ]; then ok
else bad "T23 CLAUDE_CODE_SESSION_ID alone rc=$RC sid=$GOT_SID tr=$GOT_TR err=$(cat "$WORK/t23.err")"; fi
unset CLAUDE_CODE_SESSION_ID

# ---- T24: CLAUDE_CODE_SESSION_ID beats CLAUDE_SESSION_ID when both set ----
unset SESSION_ID CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH
unset GROK_SESSION_ID GROK_TRANSCRIPT_PATH GROK_CWD CLAUDE_CWD HANDOFF_BRIDGE HANDOFF_DIR
export CLAUDE_PROJECTS_DIR="$WORK/projects"
export GROK_SESSIONS_DIR="$WORK/grok-sessions-empty-t24"
mkdir -p "$GROK_SESSIONS_DIR"
export CLAUDE_CODE_SESSION_ID="$SID"
export CLAUDE_SESSION_ID="other-should-lose-t24"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t24.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$SID" ]; then ok
else bad "T24 precedence CLAUDE_CODE_SESSION_ID wins got=$GOT_SID err=$(cat "$WORK/t24.err")"; fi
unset CLAUDE_CODE_SESSION_ID CLAUDE_SESSION_ID

# ---- T25: CLAUDE_CODE_SESSION_ID alone blocks Grok cwd-newest hijack ----
# Regression clone of T20 with CLAUDE_CODE_SESSION_ID instead of
# CLAUDE_SESSION_ID: the CDT-92 anti-hijack gate was dead in live Claude Code
# sessions because it only checked CLAUDE_SESSION_ID.
unset CLAUDE_SESSION_ID SESSION_ID CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH
unset GROK_SESSION_ID GROK_TRANSCRIPT_PATH CLAUDE_CODE_SESSION_ID
export GROK_SESSIONS_DIR="$WORK/grok-sessions-t25"
export CLAUDE_PROJECTS_DIR="$WORK/projects-t25"
mkdir -p "$CLAUDE_PROJECTS_DIR/proj-live" "$GROK_SESSIONS_DIR"
G25_CWD="$WORK/fake-dual-cwd-t25"
G25_GROK_SID="grok-sid-stale-t25"
G25_CLAUDE_SID="claude-sid-live-t25"
G25_SRC=$(install_grok_session "$G25_GROK_SID" "$G25_CWD")
# Make Grok tip "newer" so a pure mtime heuristic would prefer it
touch "$G25_SRC"
CLAUDE_LIVE_TR="$CLAUDE_PROJECTS_DIR/proj-live/${G25_CLAUDE_SID}.jsonl"
printf '{"type":"user","uuid":"live-claude-u1","message":{"role":"user","content":"LIVE-CLAUDE-SESSION"}}\n' \
  >"$CLAUDE_LIVE_TR"
touch_when "$CLAUDE_LIVE_TR" "2020-01-01 00:00:00" || true

export CLAUDE_CODE_SESSION_ID="$G25_CLAUDE_SID"
export GROK_CWD="$G25_CWD"
export CLAUDE_CWD="$G25_CWD"
export HANDOFF_BRIDGE="$WORK/bridge-t25.json"
rm -f "$HANDOFF_BRIDGE"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t25.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$G25_CLAUDE_SID" ] \
   && [ "$GOT_TR" = "$CLAUDE_LIVE_TR" ] \
   && [ "$GOT_SID" != "$G25_GROK_SID" ]; then ok
else bad "T25 CLAUDE_CODE_SESSION_ID beats Grok cwd rc=$RC sid=$GOT_SID want=$G25_CLAUDE_SID tr=$GOT_TR err=$(cat "$WORK/t25.err")"; fi
if [ -f "$HANDOFF_BRIDGE" ] && grep -q '"host": "claude"' "$HANDOFF_BRIDGE" \
   && grep -q "\"session_id\": \"$G25_CLAUDE_SID\"" "$HANDOFF_BRIDGE"; then ok
else bad "T25b bridge host=claude bridge=$(cat "$HANDOFF_BRIDGE" 2>/dev/null)"; fi
unset CLAUDE_CODE_SESSION_ID GROK_CWD CLAUDE_CWD HANDOFF_BRIDGE

# ---- T26: generic SESSION_ID does not override transcript resolution ----
unset CLAUDE_SESSION_ID CLAUDE_CODE_SESSION_ID HANDOFF_SESSION_ID GROK_SESSION_ID GROK_TRANSCRIPT_PATH
export CLAUDE_PROJECTS_DIR="$WORK/projects"
export CLAUDE_TRANSCRIPT_PATH="$NEW"
export SESSION_ID="other-should-lose"
printf '{"type":"user","uuid":"poison"}\n' >"$CLAUDE_PROJECTS_DIR/proj-a/other-should-lose.jsonl"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t26.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$SID" ]; then ok
else bad "T26 SESSION_ID must not override transcript rc=$RC sid=$GOT_SID err=$(cat "$WORK/t26.err")"; fi
unset SESSION_ID CLAUDE_TRANSCRIPT_PATH

# ---- T27: SESSION_ID alone does not resolve ----
export SESSION_ID="$SID"
unset CLAUDE_TRANSCRIPT_PATH CLAUDE_SESSION_ID CLAUDE_CODE_SESSION_ID HANDOFF_SESSION_ID HANDOFF_BRIDGE
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t27.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
if [ "$RC" -ne 0 ] && [ "$GOT_SID" != "$SID" ]; then ok
else bad "T27 SESSION_ID alone must miss rc=$RC sid=$GOT_SID"; fi
unset SESSION_ID

# ---- T28: cwd with '.' and '_' resolves (not slash-only encoding) ----
unset CLAUDE_SESSION_ID CLAUDE_CODE_SESSION_ID HANDOFF_SESSION_ID SESSION_ID
unset CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH HANDOFF_BRIDGE HANDOFF_DIR
unset GROK_SESSION_ID GROK_TRANSCRIPT_PATH GROK_CWD
export CLAUDE_PROJECTS_DIR="$WORK/projects-dot"
export GROK_SESSIONS_DIR="$WORK/grok-empty-t28"
mkdir -p "$CLAUDE_PROJECTS_DIR" "$GROK_SESSIONS_DIR"
DOT_CWD="$WORK/my.proj/.worktrees/wt_1"
mkdir -p "$DOT_CWD"
DOT_ENC=$(python3 "$HERE/../transcript-parse/hosts.py" encode-project --cwd "$DOT_CWD")
DOT_SLASH=$(printf '%s' "$DOT_CWD" | sed 's|/|-|g')
mkdir -p "$CLAUDE_PROJECTS_DIR/$DOT_ENC" "$CLAUDE_PROJECTS_DIR/$DOT_SLASH"
printf '{"type":"user","uuid":"dot"}\n' >"$CLAUDE_PROJECTS_DIR/$DOT_ENC/dot-sid.jsonl"
printf '{"type":"user","uuid":"slash"}\n' >"$CLAUDE_PROJECTS_DIR/$DOT_SLASH/slash-decoy.jsonl"
export CLAUDE_CWD="$DOT_CWD"
export HANDOFF_BRIDGE="$WORK/bridge-t28.json"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t28.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "dot-sid" ] && [ "$DOT_ENC" != "$DOT_SLASH" ]; then ok
else bad "T28 dotted cwd rc=$RC sid=$GOT_SID enc=$DOT_ENC slash=$DOT_SLASH err=$(cat "$WORK/t28.err")"; fi
unset CLAUDE_CWD HANDOFF_BRIDGE

# ---- T29: stale bridge does not beat cwd-newest ----
unset CLAUDE_SESSION_ID CLAUDE_CODE_SESSION_ID HANDOFF_SESSION_ID SESSION_ID
unset CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH GROK_SESSION_ID GROK_TRANSCRIPT_PATH GROK_CWD
export CLAUDE_PROJECTS_DIR="$WORK/projects-stale"
mkdir -p "$CLAUDE_PROJECTS_DIR"
STALE_CWD="$WORK/stale-cwd-proj"
mkdir -p "$STALE_CWD"
STALE_ENC=$(python3 "$HERE/../transcript-parse/hosts.py" encode-project --cwd "$STALE_CWD")
mkdir -p "$CLAUDE_PROJECTS_DIR/$STALE_ENC"
printf '{"type":"user","uuid":"freshcwd"}\n' >"$CLAUDE_PROJECTS_DIR/$STALE_ENC/fresh-cwd-sid.jsonl"
export CLAUDE_CWD="$STALE_CWD"
export HANDOFF_BRIDGE="$WORK/bridge-t29.json"
python3 -c '
import json, sys
json.dump({
  "session_id": sys.argv[1],
  "transcript_path": sys.argv[2],
  "updated_at": "2020-01-01T00:00:00Z",
  "source": "stale",
  "host": "claude",
}, open(sys.argv[3], "w"), indent=2)
' "$SID" "$NEW" "$HANDOFF_BRIDGE"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t29.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "fresh-cwd-sid" ]; then ok
else bad "T29 stale bridge rc=$RC sid=$GOT_SID err=$(cat "$WORK/t29.err")"; fi
unset CLAUDE_CWD HANDOFF_BRIDGE

# ---- T30: Grok .cwd marker when the urlencode bucket is absent ----
unset CLAUDE_SESSION_ID CLAUDE_CODE_SESSION_ID HANDOFF_SESSION_ID SESSION_ID
unset CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH GROK_SESSION_ID GROK_TRANSCRIPT_PATH CLAUDE_CWD
export GROK_SESSIONS_DIR="$WORK/grok-marker-t30"
export CLAUDE_PROJECTS_DIR="$WORK/projects-empty-t30"
mkdir -p "$GROK_SESSIONS_DIR" "$CLAUDE_PROJECTS_DIR"
M_CWD="$WORK/marker cwd proj"
mkdir -p "$M_CWD"
M_ABS=$(python3 -c 'import os,sys; print(os.path.abspath(sys.argv[1]))' "$M_CWD")
M_SID="grok-marker-sid"
M_BUCKET="$GROK_SESSIONS_DIR/marker-bucket"
mkdir -p "$M_BUCKET/$M_SID"
cp "$FIXTURE" "$M_BUCKET/$M_SID/chat_history.jsonl"
printf '%s\n' "$M_ABS" >"$M_BUCKET/.cwd"
export GROK_CWD="$M_ABS"
export HANDOFF_BRIDGE="$WORK/bridge-t30.json"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t30.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
GOT_TR=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$M_SID" ] && [ -f "$GOT_TR" ] \
   && grep -q 'CDT92-FIXTURE-PHRASE-ALPHA' "$GOT_TR"; then ok
else bad "T30 grok .cwd marker rc=$RC sid=$GOT_SID tr=$GOT_TR err=$(cat "$WORK/t30.err")"; fi
unset GROK_CWD HANDOFF_BRIDGE

# ---- T31: two .cwd buckets pick the codepoint-min name (Zed before alpha) ----
unset CLAUDE_SESSION_ID CLAUDE_CODE_SESSION_ID HANDOFF_SESSION_ID SESSION_ID
unset CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH GROK_SESSION_ID GROK_TRANSCRIPT_PATH CLAUDE_CWD
export GROK_SESSIONS_DIR="$WORK/grok-lex-t31"
export CLAUDE_PROJECTS_DIR="$WORK/projects-empty-t31"
mkdir -p "$GROK_SESSIONS_DIR" "$CLAUDE_PROJECTS_DIR"
LEX_CWD="$WORK/lex-cwd"
mkdir -p "$LEX_CWD"
LEX_ABS=$(python3 -c 'import os,sys; print(os.path.abspath(sys.argv[1]))' "$LEX_CWD")
for pair in "alpha:sid-alpha" "Zed:sid-zed"; do
  bname=${pair%%:*}
  bsid=${pair##*:}
  mkdir -p "$GROK_SESSIONS_DIR/$bname/$bsid"
  cp "$FIXTURE" "$GROK_SESSIONS_DIR/$bname/$bsid/chat_history.jsonl"
  printf '%s\n' "$LEX_ABS" >"$GROK_SESSIONS_DIR/$bname/.cwd"
done
export GROK_CWD="$LEX_ABS"
export HANDOFF_BRIDGE="$WORK/bridge-t31.json"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t31.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
if [ "$RC" -eq 0 ] && [ "$GOT_SID" = "sid-zed" ]; then ok
else bad "T31 lexical-min bucket rc=$RC sid=$GOT_SID err=$(cat "$WORK/t31.err")"; fi
unset GROK_CWD HANDOFF_BRIDGE

# ---- T32: .cwd marker matches the logical path, not the realpath ----
unset CLAUDE_SESSION_ID CLAUDE_CODE_SESSION_ID HANDOFF_SESSION_ID SESSION_ID
unset CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH GROK_SESSION_ID GROK_TRANSCRIPT_PATH CLAUDE_CWD
export GROK_SESSIONS_DIR="$WORK/grok-link-t32"
export CLAUDE_PROJECTS_DIR="$WORK/projects-empty-t32"
mkdir -p "$GROK_SESSIONS_DIR" "$CLAUDE_PROJECTS_DIR"
LINK_REAL="$WORK/link-real"
LINK_PATH="$WORK/link-name"
mkdir -p "$LINK_REAL"
ln -s "$LINK_REAL" "$LINK_PATH"
LINK_ABS=$(python3 -c 'import os,sys; print(os.path.abspath(sys.argv[1]))' "$LINK_PATH")
LINK_REALPATH=$(realpath "$LINK_PATH")
L_SID="sid-link"
L_BUCKET="$GROK_SESSIONS_DIR/link-bucket"
mkdir -p "$L_BUCKET/$L_SID"
cp "$FIXTURE" "$L_BUCKET/$L_SID/chat_history.jsonl"
printf '%s\n' "$LINK_ABS" >"$L_BUCKET/.cwd"
export GROK_CWD="$LINK_PATH"
export HANDOFF_BRIDGE="$WORK/bridge-t32.json"
set +e
OUT=$(bash "$DISCOVER" 2>"$WORK/t32.err")
RC=$?
set -e
GOT_SID=$(printf '%s\n' "$OUT" | sed -n '1p')
if [ "$LINK_ABS" != "$LINK_REALPATH" ] && [ "$RC" -eq 0 ] && [ "$GOT_SID" = "$L_SID" ]; then ok
else bad "T32 logical cwd rc=$RC sid=$GOT_SID abs=$LINK_ABS real=$LINK_REALPATH err=$(cat "$WORK/t32.err")"; fi
unset GROK_CWD HANDOFF_BRIDGE

# Restore defaults for cleanliness
export CLAUDE_PROJECTS_DIR="$WORK/projects"
export GROK_SESSIONS_DIR="$WORK/grok-sessions"

echo
echo "discover-warm-test: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
