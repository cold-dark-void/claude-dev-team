#!/usr/bin/env bash
# discover-warm-dsh-test.sh — dsh host in warm /handoff discovery.
# Run: bash skills/handoff/discover-warm-dsh-test.sh
#
# The spine of this suite is ownership: warm /handoff mines the session named by
# DSH_SESSION_ID and never a sibling from the same bucket. A dsh bucket is keyed
# by the session's workspace and subagent children are sibling directories in
# it, so "newest log" is a hijack here — every newest-shaped case below must
# resolve the NAMED id.
set -u

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
# shellcheck source=../../tests/lib/skip.sh
. "$HERE/../../tests/lib/skip.sh"
# shellcheck source=../../tests/lib/path.sh
. "$HERE/../../tests/lib/path.sh"
# shellcheck source=../../tests/lib/hermetic.sh
. "$HERE/../../tests/lib/hermetic.sh"

require_cmd python3 zstd
hermetic_init

DISCOVER="$HERE/discover-warm.sh"
ADAPTER="$HERE/grok-to-claude-jsonl.py"
DSH_ADAPTER="$HERE/../transcript-parse/dsh_normalize.py"
GROK_FIX="$HERE/fixtures/grok-chat-mini.jsonl"

PASS=0; FAIL=0
ok()  { PASS=$((PASS+1)); }
bad() { FAIL=$((FAIL+1)); echo "FAIL: $*"; }

WORK=$(path_canon "$(mktemp -d "${TMPDIR:-/tmp}/discover-warm-dsh.XXXXXX")")
trap 'rm -rf "$WORK"; hermetic_cleanup' EXIT

# Ambient dsh pins (a real dsh session exports DSH_SESSION_ID into every Bash
# call) must not win the ladder from a fixture.
unset DSH_SESSION_ID DSH_TRANSCRIPT_PATH DSH_CWD DSH_HOME
unset CLAUDE_CODE_SESSION_ID CLAUDE_SESSION_ID SESSION_ID HANDOFF_SESSION_ID
unset CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH GROK_SESSION_ID GROK_TRANSCRIPT_PATH
unset GROK_CWD CLAUDE_CWD HANDOFF_BRIDGE HANDOFF_DIR HANDOFF_BRIDGE_MAX_AGE

export DSH_SESSIONS_DIR="$WORK/dsh-sessions"
export CLAUDE_PROJECTS_DIR="$WORK/projects"
export GROK_SESSIONS_DIR="$WORK/grok-sessions"
export HANDOFF_BRIDGE="$WORK/bridge/.live-session.json"
export DISCOVER_ASSEMBLE="$WORK/no-such-assemble.py"
export DSH_ADAPTER
mkdir -p "$DSH_SESSIONS_DIR" "$CLAUDE_PROJECTS_DIR" "$GROK_SESSIONS_DIR"
mkdir -p "$(dirname -- "$HANDOFF_BRIDGE")"

PROJ="$WORK/proj"
mkdir -p "$PROJ"

# reset_case — one case's env, from a known-clean base.
reset_case() {
  unset DSH_SESSION_ID DSH_TRANSCRIPT_PATH DSH_CWD HANDOFF_SESSION_ID
  unset CLAUDE_CODE_SESSION_ID CLAUDE_SESSION_ID CLAUDE_TRANSCRIPT_PATH TRANSCRIPT_PATH
  unset GROK_SESSION_ID GROK_TRANSCRIPT_PATH GROK_CWD CLAUDE_CWD
  rm -rf "$WORK/bridge"
  mkdir -p "$(dirname -- "$HANDOFF_BRIDGE")"
}

# dsh_bucket <cwd> → the project bucket hosts.py computes for that cwd.
dsh_bucket() {
  python3 "$HERE/../transcript-parse/hosts.py" encode-project --host dsh --cwd "$1"
}

# mk_dsh_session <sid> <cwd> — a readable two-frame v4 log (the live shape).
mk_dsh_session() {
  local sid="$1" cwd="$2" dir raw
  dir="$DSH_SESSIONS_DIR/$(dsh_bucket "$cwd")/$sid"
  mkdir -p "$dir"
  raw="$WORK/raw-$sid.jsonl"
  {
    printf '{"type":"session","seq":0,"time":1763424000000,"data":{},"cwd":"%s","id":"%s"}\n' "$cwd" "$sid"
    printf '{"type":"user/message","seq":1,"time":1763424001000,"data":{"content":[{"type":"text","text":"%s prompt"}],"source":{"kind":"user"}}}\n' "$sid"
    printf '{"type":"assistant/message","seq":2,"time":1763424002000,"data":{"message":{"role":"assistant","content":[{"type":"text","text":"working on it"}]}}}\n'
    printf '{"type":"tool/call","seq":3,"time":1763424003000,"data":{"callId":"c1","name":"bash","arguments":"{\\"command\\":\\"ls\\"}"}}\n'
    printf '{"type":"tool/result","seq":4,"time":1763424004000,"data":{"message":{"toolCallId":"c1","isError":false,"content":[{"type":"text","text":"file-a"}]}}}\n'
  } > "$raw"
  # Frame boundary after the first assistant turn, so a torn tail keeps a
  # prefix that still satisfies the handoff floor (≥1 user AND ≥1 assistant).
  head -n 3 "$raw" > "$raw.p1"
  tail -n +4 "$raw" > "$raw.p2"
  zstd -q -f -o "$dir/session.v4.jsonl.zstd" "$raw.p1"
  zstd -q -f -c "$raw.p2" >> "$dir/session.v4.jsonl.zstd"
  printf '%s' "$dir/session.v4.jsonl.zstd"
}

# mk_grok_session <sid> <cwd-bucket-name>
mk_grok_session() {
  local sid="$1" bucket="$2" dir
  dir="$GROK_SESSIONS_DIR/$bucket/$sid"
  mkdir -p "$dir"
  cp "$GROK_FIX" "$dir/chat_history.jsonl"
  printf '%s' "$dir/chat_history.jsonl"
}

run_discover() { # → rc in $RC, stdout in $OUT, stderr in $ERR
  OUT=$(bash "$DISCOVER" 2>"$WORK/err"); RC=$?
  ERR=$(cat "$WORK/err")
}

# ---------------------------------------------------------------------------
# T1 — the named dsh session resolves, feeds, and bridges as host=dsh
# ---------------------------------------------------------------------------
reset_case
SRC=$(mk_dsh_session "session-dsh-one" "$PROJ")
DSH_SESSION_ID="session-dsh-one" run_discover
if [ "$RC" -eq 0 ] && [ "$(printf '%s\n' "$OUT" | sed -n '1p')" = "session-dsh-one" ] \
   && [ -f "$(printf '%s\n' "$OUT" | sed -n '2p')" ]; then
  ok
else
  bad "T1 dsh session rc=$RC out=$OUT err=$ERR"
fi
FEED=$(printf '%s\n' "$OUT" | sed -n '2p')

# Contract shape: EXACTLY two lines. The adapter prints its own output path (the
# seam CLI contract); a call site that captures it emits a third line, and the
# warm caller's `sed -n '2p'` contract silently becomes a feed path twice.
if [ "$(printf '%s\n' "$OUT" | sed -n '3p')" = "" ] \
   && [ "$(printf '%s\n' "$OUT" | wc -l)" -eq 2 ]; then
  ok
else
  bad "T1a stdout must be exactly 2 lines: $(printf '%s\n' "$OUT" | tr '\n' '|')"
fi

# Bridge stores the SOURCE v4 log (not the temp feed) and host=dsh.
if [ -f "$HANDOFF_BRIDGE" ] && grep -q '"host": "dsh"' "$HANDOFF_BRIDGE" \
   && grep -qF "$SRC" "$HANDOFF_BRIDGE"; then
  ok
else
  bad "T1b bridge host=dsh + source v4 path bridge=$(cat "$HANDOFF_BRIDGE" 2>/dev/null)"
fi

# Handoff mode: the spine keeps tool_use and drops tool_result payloads.
if [ -n "$FEED" ] && [ -f "$FEED" ] && grep -q '"type":"tool_use"' "$FEED" \
   && ! grep -q '"type":"tool_result"' "$FEED"; then
  ok
else
  bad "T1c handoff feed shape: $(head -c 200 "$FEED" 2>/dev/null)"
fi
if [ -n "$FEED" ] && grep -q '"type":"user"' "$FEED" && grep -q '"type":"assistant"' "$FEED"; then
  ok
else
  bad "T1d feed has both roles"
fi
rm -f "$FEED"

# ---------------------------------------------------------------------------
# T2 — DSH_TRANSCRIPT_PATH alone (no id): sid from the session directory
# ---------------------------------------------------------------------------
reset_case
SRC2=$(mk_dsh_session "session-dsh-pin" "$PROJ")
DSH_TRANSCRIPT_PATH="$SRC2" run_discover
if [ "$RC" -eq 0 ] && [ "$(printf '%s\n' "$OUT" | sed -n '1p')" = "session-dsh-pin" ]; then
  ok
else
  bad "T2 pin-only path rc=$RC out=$OUT err=$ERR"
fi

# ---------------------------------------------------------------------------
# T3 — a transcript path outside the sessions root is not a dsh log
# ---------------------------------------------------------------------------
reset_case
printf '{"type":"user"}\n' > "$WORK/foreign.jsonl"
DSH_TRANSCRIPT_PATH="$WORK/foreign.jsonl" run_discover
if [ "$RC" -eq 1 ] && printf '%s' "$ERR" | grep -qi 'could not resolve this session'; then
  ok
else
  bad "T3 foreign pin must fail closed rc=$RC err=$ERR"
fi

# ---------------------------------------------------------------------------
# T4 — ownership: a live Claude env beats the dsh branch
# (a Claude Code session inside a dsh terminal mines itself)
# ---------------------------------------------------------------------------
reset_case
mk_dsh_session "session-dsh-two" "$PROJ" >/dev/null
mkdir -p "$CLAUDE_PROJECTS_DIR/proj-c"
printf '{"type":"user","uuid":"c1"}\n' > "$CLAUDE_PROJECTS_DIR/proj-c/session-claude-x.jsonl"
CLAUDE_CODE_SESSION_ID="session-claude-x" DSH_SESSION_ID="session-dsh-two" \
  CLAUDE_CWD="$PROJ" GROK_CWD="$PROJ" run_discover
if [ "$RC" -eq 0 ] && [ "$(printf '%s\n' "$OUT" | sed -n '1p')" = "session-claude-x" ] \
   && grep -q '"host": "claude"' "$HANDOFF_BRIDGE" 2>/dev/null; then
  ok
else
  bad "T4 live Claude wins rc=$RC out=$OUT bridge=$(cat "$HANDOFF_BRIDGE" 2>/dev/null) err=$ERR"
fi

# ---------------------------------------------------------------------------
# T5 — no newest-mtime: a newer sibling session must not capture the lookup
# ---------------------------------------------------------------------------
reset_case
NAMED=$(mk_dsh_session "session-named" "$PROJ")
SIBLING=$(mk_dsh_session "0b16-sibling" "$PROJ")
# The sibling is the newest file in the bucket (a subagent that just finished).
python3 -c "import os,sys; os.utime(sys.argv[1], (9e9, 9e9))" "$SIBLING"
DSH_SESSION_ID="session-named" run_discover
if [ "$RC" -eq 0 ] && [ "$(printf '%s\n' "$OUT" | sed -n '1p')" = "session-named" ]; then
  ok
else
  bad "T5 newer sibling captured rc=$RC out=$OUT"
fi
FEED=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ -n "$FEED" ] && grep -q "session-named prompt" "$FEED" \
   && ! grep -q "0b16-sibling prompt" "$FEED"; then
  ok
else
  bad "T5b feed mined the sibling: $(head -c 200 "$FEED" 2>/dev/null)"
fi
rm -f "$FEED"

# T5c — an id that names no session fails closed; newest is not a fallback.
reset_case
mk_dsh_session "0b16-sibling2" "$PROJ" >/dev/null
DSH_SESSION_ID="session-does-not-exist" run_discover
if [ "$RC" -eq 1 ] && printf '%s' "$ERR" | grep -qi 'could not resolve this session'; then
  ok
else
  bad "T5c unknown id must fail closed rc=$RC err=$ERR"
fi

# ---------------------------------------------------------------------------
# T6 — an explicit Grok env still beats dsh (documented ladder head)
# ---------------------------------------------------------------------------
reset_case
mk_dsh_session "session-dsh-g" "$PROJ" >/dev/null
mk_grok_session "grok-sess-1" "proj" >/dev/null
GROK_SESSION_ID="grok-sess-1" DSH_SESSION_ID="session-dsh-g" run_discover
if [ "$RC" -eq 0 ] && [ "$(printf '%s\n' "$OUT" | sed -n '1p')" = "grok-sess-1" ] \
   && grep -q '"host": "grok"' "$HANDOFF_BRIDGE" 2>/dev/null; then
  ok
else
  bad "T6 explicit Grok wins rc=$RC out=$OUT bridge=$(cat "$HANDOFF_BRIDGE" 2>/dev/null) err=$ERR"
fi

# ---------------------------------------------------------------------------
# T7 — a live dsh session blocks the Grok cwd-newest heuristic (no hijack)
# ---------------------------------------------------------------------------
reset_case
mk_dsh_session "session-dsh-h" "$PROJ" >/dev/null
BUCKET_ENC=$(python3 "$HERE/../transcript-parse/hosts.py" encode-project --cwd "$PROJ" --host grok)
mkdir -p "$GROK_SESSIONS_DIR/$BUCKET_ENC"
mk_grok_session "grok-cwd-newest" "$BUCKET_ENC" >/dev/null
DSH_SESSION_ID="session-dsh-h" GROK_CWD="$PROJ" CLAUDE_CWD="$PROJ" run_discover
if [ "$RC" -eq 0 ] && [ "$(printf '%s\n' "$OUT" | sed -n '1p')" = "session-dsh-h" ]; then
  ok
else
  bad "T7 Grok cwd-newest hijacked a dsh session rc=$RC out=$OUT err=$ERR"
fi

# ---------------------------------------------------------------------------
# T8 — a dsh miss falls through to Claude (bridge/projects), no fabrication
# ---------------------------------------------------------------------------
reset_case
mkdir -p "$CLAUDE_PROJECTS_DIR/proj-d"
printf '{"type":"user","uuid":"d1"}\n' > "$CLAUDE_PROJECTS_DIR/proj-d/session-claude-only.jsonl"
DSH_SESSION_ID="session-absent" CLAUDE_CODE_SESSION_ID="session-claude-only" run_discover
if [ "$RC" -eq 0 ] && [ "$(printf '%s\n' "$OUT" | sed -n '1p')" = "session-claude-only" ]; then
  ok
else
  bad "T8 dsh miss → Claude rc=$RC out=$OUT err=$ERR"
fi

# ---------------------------------------------------------------------------
# T9 — an unsafe id is skipped, never used as a path component
# ---------------------------------------------------------------------------
reset_case
mk_dsh_session "session-ok9" "$PROJ" >/dev/null
DSH_SESSION_ID="../escape" run_discover
if [ "$RC" -eq 1 ] && ! printf '%s' "$ERR" | grep -qi "unsafe session id"; then
  ok
else
  bad "T9 traversal id must be skipped, not resolved rc=$RC err=$ERR"
fi

# T9b — an id that resolves nothing readable fails closed; exit 1, no feed.
reset_case
DSH_SESSION_ID="session-nope" run_discover
if [ "$RC" -eq 1 ] && [ -z "$OUT" ]; then
  ok
else
  bad "T9b empty root must fail closed rc=$RC out=$OUT"
fi

# ---------------------------------------------------------------------------
# T10 — a live (torn-tail) log still yields a feed: warm runs mid-session
# ---------------------------------------------------------------------------
reset_case
LIVE=$(mk_dsh_session "session-live" "$PROJ")
SIZE=$(wc -c < "$LIVE")
head -c $(( SIZE * 5 / 6 )) "$LIVE" > "$WORK/torn-tail.zst"
mkdir -p "$DSH_SESSIONS_DIR/$(dsh_bucket "$PROJ")/session-torn"
cp "$WORK/torn-tail.zst" "$DSH_SESSIONS_DIR/$(dsh_bucket "$PROJ")/session-torn/session.v4.jsonl.zstd"
DSH_SESSION_ID="session-torn" run_discover
FEED=$(printf '%s\n' "$OUT" | sed -n '2p')
if [ "$RC" -eq 0 ] && [ -n "$FEED" ] && [ -s "$FEED" ]; then
  ok
  rm -f "$FEED"
else
  bad "T10 live torn log must still feed rc=$RC out=$OUT err=$ERR"
fi

# ---------------------------------------------------------------------------
# T13 — no HANDOFF_BRIDGE / HANDOFF_DIR (the real /handoff shape): the bridge
# must land in the root derived from the ADAPTED FEED. resolve-root reads JSONL
# cwd fields and a dash-encoded Claude bucket name — never a zstd frame — so a
# dsh bridge resolved from the stored source silently lands nowhere, and
# plan-fields falls back to host=claude for a dsh session.
# ---------------------------------------------------------------------------
reset_case
mk_dsh_session "session-bridge13" "$PROJ" >/dev/null
BRIDGE13=$(find "$PROJ" -name '.live-session.json' 2>/dev/null || true)
[ -z "$BRIDGE13" ] || rm -f "$BRIDGE13"
( unset HANDOFF_BRIDGE HANDOFF_DIR
  DSH_SESSION_ID="session-bridge13" bash "$DISCOVER" >"$WORK/t13.out" 2>"$WORK/t13.err" )
FEED13=$(sed -n '2p' "$WORK/t13.out")
BRIDGE13=$(find "$PROJ" -name '.live-session.json' 2>/dev/null | head -1)
if [ -n "$BRIDGE13" ] && grep -q '"host": "dsh"' "$BRIDGE13" \
   && grep -q "session-bridge13" "$BRIDGE13"; then
  ok
else
  bad "T13 bridge must land in the session root out=$(cat "$WORK/t13.out") err=$(head -c 200 "$WORK/t13.err") bridge=$BRIDGE13"
fi
# Stored transcript_path is the SOURCE v4 log, not the temp feed.
if [ -n "$BRIDGE13" ] && grep -q 'session.v4.jsonl.zstd' "$BRIDGE13" \
   && ! grep -q 'handoff-dsh-adapt' "$BRIDGE13"; then
  ok
else
  bad "T13b bridge must store the source v4 path bridge=$(cat "$BRIDGE13" 2>/dev/null)"
fi
rm -f "$FEED13" "$BRIDGE13"
export HANDOFF_BRIDGE="$WORK/bridge/.live-session.json"

printf '\n%d passed, %d failed\n' "$PASS" "$FAIL"
[ "$FAIL" -eq 0 ]
