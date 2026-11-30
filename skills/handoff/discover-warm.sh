#!/usr/bin/env bash
#
# discover-warm.sh — resolve this-session id + live JSONL for warm /handoff
# (SPEC-018 M10 / CDT-79-6 / CDT-85 session-id bridge / CDT-92 dual-host).
#
# Usage:
#   discover-warm.sh
#     Prints two lines on stdout:
#       <session_id>
#       <absolute_transcript_path_for_prepare>
#     When host=grok: line 2 is Claude-shaped adapted JSONL (TMPDIR).
#     Exit 0 on success; exit 1 with clear stderr on failure.
#
# Host selection (AC1 / AC3 / AC10):
#   Explicit Grok env (steps 1–2) wins over Claude. Grok cwd-newest (step 3)
#   wins over a *stale* Claude bridge / Claude projects-dir tip — but MUST NOT
#   fire when a definitive live-Claude env signal is present (CLAUDE_CODE_SESSION_ID
#   or CLAUDE_SESSION_ID, or CLAUDE_TRANSCRIPT_PATH / TRANSCRIPT_PATH → real
#   non-Grok file). Else fall through to Claude (CDT-85). If neither → fail hard.
#
# Grok discovery precedence (AC2):
#   1. GROK_SESSION_ID / GROK_TRANSCRIPT_PATH, or HANDOFF_SESSION_ID naming a dir
#      under GROK_SESSIONS_DIR with chat_history.jsonl
#   2. CLAUDE_SESSION_ID / CLAUDE_TRANSCRIPT_PATH / TRANSCRIPT_PATH only if the
#      resolved path is a Grok chat_history.jsonl under sessions root
#      (sid = parent dir of that file — not CLAUDE_SESSION_ID when mixed)
#   3. Newest-mtime chat_history.jsonl under the cwd bucket
#      (urlencode dir if it exists, else a `.cwd` marker match)
#      — SKIPPED when live Claude env signal is set (no silent hijack)
#   4. Grok explicit miss → dsh (live DSH_SESSION_ID) → Grok cwd-newest (gated)
#   5. dsh miss → Claude path
#
# dsh discovery precedence (the harness running the agent; deep host):
#   1. DSH_TRANSCRIPT_PATH → a session.v4.jsonl.zstd under the sessions root
#      (sid = parent dir name = the encoded session id)
#   2. DSH_SESSION_ID → skills/transcript-parse/hosts.py locate --host dsh
#   3. HANDOFF_SESSION_ID naming a dsh session dir under the sessions root
#   4. NO newest-mtime fallback, ever: a dsh bucket is keyed by the session's
#      workspace and subagent children are sibling dirs inside it, so newest
#      can only mine a sibling session. Miss → Claude.
#   Live Claude env (CLAUDE_CODE_SESSION_ID / CLAUDE_SESSION_ID) BEATS the dsh
#   branch: a Claude Code session running inside a dsh terminal is that session
#   and its own env names it. Same guard blocks Grok cwd-newest under dsh.
#
# Claude session id precedence (when Grok miss):
#   1. $CLAUDE_CODE_SESSION_ID (non-empty) — the var Claude Code actually exports
#   2. $CLAUDE_SESSION_ID (non-empty)
#   3. $HANDOFF_SESSION_ID (non-empty). Generic $SESSION_ID is not a pin.
#   4. Bridge file ($HANDOFF_BRIDGE or $HANDOFF_DIR/.live-session.json) session_id
#      when updated_at is within HANDOFF_BRIDGE_MAX_AGE seconds (default 86400)
#   5. Basename stem of $CLAUDE_TRANSCRIPT_PATH / $TRANSCRIPT_PATH when *.jsonl
#   6. Newest-mtime *.jsonl under encoded project dir for live cwd (Claude bridge)
#   7. fail — clear diagnostic; never freeform live-context
#
# dsh source path: skills/transcript-parse/dsh_normalize.py --mode handoff — the
# same Claude-shaped temp feed contract as Grok (line 2 of stdout).
#
# Claude transcript path precedence:
#   1. $CLAUDE_TRANSCRIPT_PATH if set and is a regular file
#   2. $TRANSCRIPT_PATH if set and is a regular file
#   3. Bridge file transcript_path when file still exists
#   4. Newest-mtime match of ${CLAUDE_PROJECTS_DIR:-~/.claude/projects}/*/<id>.jsonl
#   5. skills/transcript-parse/assemble.py locate <id>
#   6. fail
#
# On success (best-effort): writes session-id bridge JSON so cold re-capture
# of the same session can supersede (filename + header already carry the id).
#   Bridge path: $HANDOFF_BRIDGE, else $HANDOFF_DIR/.live-session.json,
#   else resolve-root --transcript → HANDOFF_DIR/.live-session.json
#   Fields: session_id, transcript_path (SOURCE path — Grok chat_history or
#   Claude jsonl, dsh v4 log), updated_at, source, host (grok|claude|dsh).
#
# Test overrides:
#   CLAUDE_PROJECTS_DIR   — projects root (default ~/.claude/projects)
#   GROK_SESSIONS_DIR     — Grok sessions root (default ~/.grok/sessions)
#   GROK_SESSION_ID       — Grok session id (step 1)
#   GROK_TRANSCRIPT_PATH  — path to chat_history.jsonl (step 1)
#   GROK_CWD / CLAUDE_CWD — live cwd for urlencode / Claude enc (default: pwd)
#   GROK_ADAPTER          — path to grok-to-claude-jsonl.py
#   DSH_SESSIONS_DIR      — dsh sessions root (default $DSH_HOME/sessions, else
#                           ~/.dsh/sessions)
#   DSH_SESSION_ID        — dsh session id (dsh exports it into every Bash call)
#   DSH_TRANSCRIPT_PATH   — path to session.v4.jsonl.zstd (step 1)
#   DSH_CWD               — live cwd for the dsh bucket (default: pwd)
#   DSH_ADAPTER           — path to dsh_normalize.py
#   DISCOVER_ASSEMBLE     — path to assemble.py for locate fallback
#   DISCOVER_RESOLVE_ROOT — path to resolve-root.sh for bridge write
#   HANDOFF_BRIDGE        — explicit bridge file path (read + write)
#   HANDOFF_DIR           — handoff dir (bridge = $HANDOFF_DIR/.live-session.json)
#   HANDOFF_SESSION_ID    — namespaced session pin (generic SESSION_ID is ignored)
#   HANDOFF_BRIDGE_MAX_AGE — bridge updated_at window in seconds (default 86400)
#
# Does NOT pass --allow-in-progress; callers (warm command only) own that flag.
# Does NOT invent freeform STM packets when discovery fails (CDT-85 honesty).

set -eu

PROJECTS_DIR="${CLAUDE_PROJECTS_DIR:-$HOME/.claude/projects}"
GROK_SESSIONS_DIR="${GROK_SESSIONS_DIR:-$HOME/.grok/sessions}"
if [ -n "${DSH_SESSIONS_DIR:-}" ]; then
  DSH_SESSIONS_DIR="$DSH_SESSIONS_DIR"
elif [ -n "${DSH_HOME:-}" ]; then
  DSH_SESSIONS_DIR="$DSH_HOME/sessions"
else
  DSH_SESSIONS_DIR="$HOME/.dsh/sessions"
fi
HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)

bridge_path() {
  if [ -n "${HANDOFF_BRIDGE:-}" ]; then
    printf '%s' "$HANDOFF_BRIDGE"
    return 0
  fi
  if [ -n "${HANDOFF_DIR:-}" ]; then
    printf '%s' "${HANDOFF_DIR%/}/.live-session.json"
    return 0
  fi
  return 1
}

# Read session_id (line1) + transcript_path (line2) from bridge JSON. Empty → miss.
read_bridge() {
  local bp out
  bp=$(bridge_path 2>/dev/null) || return 1
  [ -f "$bp" ] || return 1
  command -v python3 >/dev/null 2>&1 || return 1
  # bash 3.2 misparses a heredoc inside $() — capture via a function.
  bridge_py() { BRIDGE_FILE="$bp" python3 - <<'PY'
import json, os, re, sys
try:
    with open(os.environ["BRIDGE_FILE"], encoding="utf-8") as fh:
        d = json.load(fh)
except Exception:
    sys.exit(1)
if not isinstance(d, dict):
    sys.exit(1)
sid = d.get("session_id") or ""
tp = d.get("transcript_path") or ""
if not isinstance(sid, str) or not sid.strip():
    sys.exit(1)
if not isinstance(tp, str):
    tp = ""
if not re.fullmatch(r"[A-Za-z0-9._-]+", sid):
    sys.exit(1)
# Stale or undated bridge must not win. Future skew of 5 minutes is fresh.
import datetime
updated = d.get("updated_at")
if not isinstance(updated, str) or not updated.endswith("Z"):
    sys.exit(1)
try:
    ts = datetime.datetime.fromisoformat(updated[:-1] + "+00:00")
except ValueError:
    sys.exit(1)
if ts.tzinfo is None:
    sys.exit(1)
raw_max = os.environ.get("HANDOFF_BRIDGE_MAX_AGE", "86400")
try:
    max_age = int(raw_max)
except ValueError:
    max_age = 86400
if max_age < 0:
    max_age = 86400
age = (datetime.datetime.now(datetime.timezone.utc) - ts).total_seconds()
if age < -300 or age > max_age:
    sys.exit(1)
# Two lines; path may be empty.
sys.stdout.write(sid + "\n" + tp + "\n")
PY
}
  out=$(bridge_py) || return 1
  [ -n "$out" ] || return 1
  printf '%s' "$out"
  # ensure trailing newline if python omitted last
  case "$out" in
    *$'\n') ;;
    *) printf '\n' ;;
  esac
}

# write_bridge <sid> <source_transcript> [host] [resolve_from]
# resolve_from: a readable JSONL to derive HANDOFF_DIR from, when the stored
# source is not (dsh stores a zstd log; resolve-root reads JSONL cwd fields and
# a dash-encoded Claude bucket name, never a compressed frame). Pass the adapted
# feed here so the bridge lands in the SAME root the /handoff command resolves
# from its own --transcript call — plan-fields reads host from that file.
write_bridge() {
  local sid="$1" tr="$2" host="${3:-}" resolve_from="${4:-}"
  local bp="" hdir="" root_out="" resolve=""

  [ -n "$resolve_from" ] || resolve_from="$tr"
  if bp=$(bridge_path 2>/dev/null); then
    :
  else
    # Best-effort: resolve HANDOFF_DIR from transcript (CDT-80 root).
    resolve="${DISCOVER_RESOLVE_ROOT:-}"
    if [ -z "$resolve" ] && [ -f "$HERE/resolve-root.sh" ]; then
      resolve="$HERE/resolve-root.sh"
    fi
    if [ -n "$resolve" ] && [ -f "$resolve" ] && [ -f "$resolve_from" ]; then
      root_out=$(bash "$resolve" --transcript "$resolve_from" 2>/dev/null) || root_out=""
      hdir=$(printf '%s\n' "$root_out" | sed -n '3p')
      if [ -n "$hdir" ]; then
        bp="${hdir%/}/.live-session.json"
      fi
    fi
  fi
  [ -n "$bp" ] || return 0
  command -v python3 >/dev/null 2>&1 || return 0
  mkdir -p "$(dirname -- "$bp")" 2>/dev/null || return 0
  BRIDGE_FILE="$bp" BRIDGE_SID="$sid" BRIDGE_TR="$tr" BRIDGE_HOST="$host" \
    python3 - <<'PY' 2>/dev/null || true
import datetime, json, os
path = os.environ["BRIDGE_FILE"]
payload = {
    "session_id": os.environ["BRIDGE_SID"],
    "transcript_path": os.environ["BRIDGE_TR"],
    "updated_at": datetime.datetime.now(datetime.timezone.utc)
    .isoformat()
    .replace("+00:00", "Z"),
    "source": "discover-warm",
}
host = (os.environ.get("BRIDGE_HOST") or "").strip()
if host:
    payload["host"] = host
tmp = path + ".tmp"
with open(tmp, "w", encoding="utf-8") as fh:
    json.dump(payload, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
os.replace(tmp, path)
PY
}

# Absolute live cwd for Grok urlencode / Claude enc / adapter inject.
live_cwd() {
  local cwd
  cwd="${GROK_CWD:-${CLAUDE_CWD:-}}"
  if [ -z "$cwd" ]; then
    cwd=$(pwd 2>/dev/null || true)
  fi
  [ -n "$cwd" ] || return 1
  if command -v realpath >/dev/null 2>&1; then
    cwd=$(realpath -- "$cwd" 2>/dev/null || printf '%s' "$cwd")
  fi
  printf '%s' "$cwd"
}

# urllib.parse.quote(cwd, safe="") — must match on-disk %2F… dirs.
urlencode_cwd() {
  local cwd="$1"
  CWD_RAW="$cwd" python3 - <<'PY'
import os, urllib.parse
print(urllib.parse.quote(os.environ["CWD_RAW"], safe=""), end="")
PY
}

# Abs path helper.
abs_path() {
  local p="$1"
  if command -v realpath >/dev/null 2>&1; then
    realpath -- "$p"
  else
    printf '%s' "$p"
  fi
}

# True iff path is a regular file named chat_history.jsonl under GROK_SESSIONS_DIR.
is_grok_chat_history() {
  local p="$1" base abs root
  [ -n "$p" ] && [ -f "$p" ] || return 1
  base=$(basename -- "$p")
  [ "$base" = "chat_history.jsonl" ] || return 1
  abs=$(abs_path "$p")
  if command -v realpath >/dev/null 2>&1; then
    root=$(realpath -- "$GROK_SESSIONS_DIR" 2>/dev/null || printf '%s' "$GROK_SESSIONS_DIR")
  else
    root="$GROK_SESSIONS_DIR"
  fi
  # Strip trailing slash for prefix match.
  root="${root%/}"
  case "$abs" in
    "$root"/*) return 0 ;;
    *) return 1 ;;
  esac
}

# Definitive live-Claude env: step-3 Grok cwd-newest must yield (no hijack).
# Explicit Grok env (steps 1–2) still wins; only the heuristic is gated.
live_claude_env_blocks_grok_cwd() {
  local cand
  if [ -n "${CLAUDE_CODE_SESSION_ID:-}" ] || [ -n "${CLAUDE_SESSION_ID:-}" ]; then
    return 0
  fi
  for cand in "${CLAUDE_TRANSCRIPT_PATH:-}" "${TRANSCRIPT_PATH:-}"; do
    if [ -n "$cand" ] && [ -f "$cand" ] && ! is_grok_chat_history "$cand"; then
      return 0
    fi
  done
  return 1
}

# Locate chat_history for a Grok session id under sessions root (any cwd bucket).
# Prints absolute path or empty.
grok_find_by_sid() {
  local sid="$1"
  local f m best_m=-1 best_p=""
  [ -n "$sid" ] || return 0
  [ -d "$GROK_SESSIONS_DIR" ] || return 0
  # Null-delimited: sid charset-guarded before use as path component in tests.
  while IFS= read -r -d '' f; do
    m=$(stat -c %Y "$f" 2>/dev/null || stat -f %m "$f" 2>/dev/null || echo 0)
    if [ "$m" -gt "$best_m" ]; then
      best_m=$m
      best_p=$f
    fi
  done < <(find "$GROK_SESSIONS_DIR" -type f -path "*/${sid}/chat_history.jsonl" -print0 2>/dev/null)
  if [ -n "$best_p" ] && [ -f "$best_p" ]; then
    abs_path "$best_p"
  fi
}

# Cwd bucket via hosts.grok_cwd_bucket (urlencode dir, else codepoint-min .cwd).
# Prints the bucket path. The path may not exist. Does not realpath.
grok_cwd_bucket() {
  local cwd="$1" hosts_py bucket
  hosts_py="$HERE/../transcript-parse/hosts.py"
  [ -f "$hosts_py" ] || return 0
  command -v python3 >/dev/null 2>&1 || return 0
  # bash 3.2 misparses a heredoc inside $() — capture via a function.
  grok_bucket_py() { python3 - "$hosts_py" "$cwd" "$GROK_SESSIONS_DIR" <<'PY'
import importlib.util, sys
path, cwd, sessions = sys.argv[1], sys.argv[2], sys.argv[3]
spec = importlib.util.spec_from_file_location("handoff_hosts", path)
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)
sys.stdout.write(mod.grok_cwd_bucket(cwd, sessions_dir=sessions))
PY
}
  bucket=$(grok_bucket_py) || return 0
  printf '%s' "$bucket"
}

# Newest chat_history.jsonl under the cwd bucket. Prints sid\npath or empty.
grok_cwd_newest_chat_history() {
  local cwd root f m best_m=-1 best_p="" sid
  # hosts.grok_cwd_bucket uses abspath, not realpath (SPEC-036 M5a).
  cwd="${GROK_CWD:-${CLAUDE_CWD:-}}"
  if [ -z "$cwd" ]; then
    cwd=$(pwd 2>/dev/null || true)
  fi
  [ -n "$cwd" ] || return 0
  root=$(grok_cwd_bucket "$cwd") || return 0
  [ -n "$root" ] && [ -d "$root" ] || return 0
  while IFS= read -r -d '' f; do
    m=$(stat -c %Y "$f" 2>/dev/null || stat -f %m "$f" 2>/dev/null || echo 0)
    if [ "$m" -gt "$best_m" ]; then
      best_m=$m
      best_p=$f
    fi
  done < <(find "$root" -mindepth 2 -maxdepth 2 -type f -name 'chat_history.jsonl' -print0 2>/dev/null)
  if [ -n "$best_p" ] && [ -f "$best_p" ]; then
    sid=$(basename -- "$(dirname -- "$best_p")")
    printf '%s\n%s\n' "$sid" "$(abs_path "$best_p")"
  fi
}

# Resolve Grok source, explicit env only (steps 1–2). Prints sid\npath; rc 1 miss.
resolve_grok_explicit() {
  local sid="" src="" cand="" base parent

  # --- step 1: Grok/session env ---
  if [ -n "${GROK_TRANSCRIPT_PATH:-}" ] && [ -f "${GROK_TRANSCRIPT_PATH}" ]; then
    if is_grok_chat_history "$GROK_TRANSCRIPT_PATH"; then
      src=$(abs_path "$GROK_TRANSCRIPT_PATH")
      if [ -n "${GROK_SESSION_ID:-}" ]; then
        sid="$GROK_SESSION_ID"
      else
        sid=$(basename -- "$(dirname -- "$src")")
      fi
      printf '%s\n%s\n' "$sid" "$src"
      return 0
    fi
  fi

  if [ -n "${GROK_SESSION_ID:-}" ]; then
    cand=$(grok_find_by_sid "$GROK_SESSION_ID")
    if [ -n "$cand" ] && [ -f "$cand" ]; then
      printf '%s\n%s\n' "$GROK_SESSION_ID" "$cand"
      return 0
    fi
  fi

  # HANDOFF_SESSION_ID naming a Grok session dir. Generic SESSION_ID is not a pin.
  if [ -n "${HANDOFF_SESSION_ID:-}" ]; then
    cand=$(grok_find_by_sid "$HANDOFF_SESSION_ID")
    if [ -n "$cand" ] && [ -f "$cand" ]; then
      printf '%s\n%s\n' "$HANDOFF_SESSION_ID" "$cand"
      return 0
    fi
  fi

  # --- step 2: CLAUDE_* / TRANSCRIPT_PATH only if Grok chat_history under root ---
  for cand in "${CLAUDE_TRANSCRIPT_PATH:-}" "${TRANSCRIPT_PATH:-}"; do
    if [ -n "$cand" ] && [ -f "$cand" ] && is_grok_chat_history "$cand"; then
      src=$(abs_path "$cand")
      # Sid from Grok folder — never pair Claude env sid with a Grok source.
      if [ -n "${GROK_SESSION_ID:-}" ]; then
        sid="$GROK_SESSION_ID"
      else
        sid=$(basename -- "$(dirname -- "$src")")
      fi
      printf '%s\n%s\n' "$sid" "$src"
      return 0
    fi
  done

  if [ -n "${CLAUDE_SESSION_ID:-}" ]; then
    cand=$(grok_find_by_sid "$CLAUDE_SESSION_ID")
    if [ -n "$cand" ] && [ -f "$cand" ]; then
      printf '%s\n%s\n' "$CLAUDE_SESSION_ID" "$cand"
      return 0
    fi
  fi

  return 1
}

# Resolve Grok by the cwd heuristic (step 3). Gated: a live Claude env OR a live
# dsh session blocks it — a cwd-newest Grok mine under a live session mines
# somebody else's transcript.
resolve_grok_newest() {
  local sid="" src="" cn_out=""
  if live_claude_env_blocks_grok_cwd || live_dsh_env; then
    return 1
  fi
  if cn_out=$(grok_cwd_newest_chat_history 2>/dev/null); then
    sid=$(printf '%s\n' "$cn_out" | sed -n '1p')
    src=$(printf '%s\n' "$cn_out" | sed -n '2p')
    if [ -n "$sid" ] && [ -n "$src" ] && [ -f "$src" ]; then
      printf '%s\n%s\n' "$sid" "$src"
      return 0
    fi
  fi
  return 1
}

# Full Grok ladder (explicit, then gated newest). Kept for callers that want
# Grok end to end in one call; main() interleaves dsh between the two.
resolve_grok() {
  local out
  if out=$(resolve_grok_explicit 2>/dev/null); then
    printf '%s\n' "$out"
    return 0
  fi
  resolve_grok_newest
}

# Emit a resolved Grok pair: guard, adapt, bridge, print. rc 0 = packet ready.
handle_grok_out() {
  local pair="$1" sid src tr
  sid=$(printf '%s\n' "$pair" | sed -n '1p')
  src=$(printf '%s\n' "$pair" | sed -n '2p')
  [ -n "$sid" ] && [ -n "$src" ] && [ -f "$src" ] || return 1
  guard_sid "$sid"
  tr=$(adapt_grok "$sid" "$src") || exit 1
  # Bridge stores SOURCE chat_history + host=grok (AC12/AC13).
  write_bridge "$sid" "$src" "grok" || true
  printf '%s\n%s\n' "$sid" "$tr"
}

# Session ids become filename components in packet names.
guard_sid() {
  local sid="$1"
  case "$sid" in
    *[!A-Za-z0-9._-]*|*..*|*'/'*|*'\'*|'')
      echo "error: warm /handoff: unsafe session id: $sid" >&2
      exit 1
      ;;
  esac
}

# True when this shell has a definitive live-dsh signal. dsh exports
# DSH_SESSION_ID into every Bash tool call, so this is the dsh analog of a live
# Claude env: it names THIS session, and no cwd heuristic may override it.
live_dsh_env() {
  [ -n "${DSH_SESSION_ID:-}" ] && return 0
  if [ -n "${DSH_TRANSCRIPT_PATH:-}" ] && is_dsh_generation "$DSH_TRANSCRIPT_PATH"; then
    return 0
  fi
  return 1
}

# True iff path is a regular file named session.v4.jsonl.zstd under the dsh root.
is_dsh_generation() {
  local p="$1" base abs root
  [ -n "$p" ] && [ -f "$p" ] || return 1
  base=$(basename -- "$p")
  [ "$base" = "session.v4.jsonl.zstd" ] || return 1
  abs=$(abs_path "$p")
  root="$DSH_SESSIONS_DIR"
  if command -v realpath >/dev/null 2>&1; then
    root=$(realpath -- "$DSH_SESSIONS_DIR" 2>/dev/null || printf '%s' "$DSH_SESSIONS_DIR")
  fi
  root="${root%/}"
  case "$abs" in
    "$root"/*) return 0 ;;
    *) return 1 ;;
  esac
}

# Locate a dsh session log by id through the shared seam (hosts.py). Prints an
# absolute path, or empty. Pin-only — hosts._dsh_locate has no newest fallback,
# and this function must not add one.
dsh_find_by_sid() {
  local sid="$1" cwd="" found="" hosts_py
  [ -n "$sid" ] || return 0
  hosts_py="$HERE/../transcript-parse/hosts.py"
  [ -f "$hosts_py" ] || return 0
  command -v python3 >/dev/null 2>&1 || return 0
  cwd="${DSH_CWD:-}"
  if [ -z "$cwd" ]; then
    cwd=$(live_cwd 2>/dev/null || true)
  fi
  [ -n "$cwd" ] || cwd="."
  found=$(python3 "$hosts_py" locate --host dsh --session-id "$sid" \
    --cwd "$cwd" --sessions-dir "$DSH_SESSIONS_DIR" 2>/dev/null) || return 0
  [ -n "$found" ] && [ -f "$found" ] || return 0
  abs_path "$found"
}

# Resolve dsh source. Prints sid\nsource_path on success; rc 1 on miss.
# Never newest-mtime (see header). A live Claude env wins: a Claude Code
# session running in a dsh terminal is that session, and its env names it.
resolve_dsh() {
  local sid="" src="" cand=""

  if live_claude_env_blocks_grok_cwd; then
    return 1
  fi

  # --- step 1: explicit dsh transcript path ---
  if [ -n "${DSH_TRANSCRIPT_PATH:-}" ] && is_dsh_generation "$DSH_TRANSCRIPT_PATH"; then
    src=$(abs_path "$DSH_TRANSCRIPT_PATH")
    if [ -n "${DSH_SESSION_ID:-}" ]; then
      sid="$DSH_SESSION_ID"
    else
      sid=$(basename -- "$(dirname -- "$src")")
    fi
    [ -n "$sid" ] || return 1
    printf '%s\n%s\n' "$sid" "$src"
    return 0
  fi

  # --- step 2: DSH_SESSION_ID, then HANDOFF_SESSION_ID naming a dsh session ---
  for sid in "${DSH_SESSION_ID:-}" "${HANDOFF_SESSION_ID:-}"; do
    [ -n "$sid" ] || continue
    case "$sid" in
      *[!A-Za-z0-9._-]*|*..*|*'/'*|*'\'*) continue ;;
    esac
    cand=$(dsh_find_by_sid "$sid")
    if [ -n "$cand" ] && [ -f "$cand" ]; then
      printf '%s\n%s\n' "$sid" "$cand"
      return 0
    fi
  done

  return 1
}

# Adapt a dsh v4 log → Claude-shaped temp file (handoff mode: tool_result out).
# Prints the adapted path. A live dsh log is by definition mid-write; the
# adapter keeps the complete-frame prefix, so no freshness gate applies here.
adapt_dsh() {
  local sid="$1" src="$2"
  local adapter cwd out err
  adapter="${DSH_ADAPTER:-}"
  if [ -z "$adapter" ] && [ -f "$HERE/../transcript-parse/dsh_normalize.py" ]; then
    adapter="$HERE/../transcript-parse/dsh_normalize.py"
  fi
  if [ -z "$adapter" ] || [ ! -f "$adapter" ]; then
    echo "error: warm /handoff: dsh adapter not found (set DSH_ADAPTER or ship skills/transcript-parse/dsh_normalize.py)" >&2
    return 1
  fi
  if ! command -v zstd >/dev/null 2>&1; then
    echo "error: warm /handoff: zstd not found on PATH; required to read a dsh session log" >&2
    return 1
  fi
  cwd="${DSH_CWD:-}"
  if [ -z "$cwd" ]; then
    cwd=$(live_cwd 2>/dev/null || true)
  fi
  if [ -z "$cwd" ]; then
    echo "error: warm /handoff: cannot resolve cwd for dsh adapter inject" >&2
    return 1
  fi
  # BSD mktemp rejects a suffix after the X-run: create, then rename.
  out=$(mktemp "${TMPDIR:-/tmp}/handoff-dsh-adapt.XXXXXX") || {
    echo "error: warm /handoff: mktemp failed for dsh adapter output" >&2
    return 1
  }
  if ! mv "$out" "$out.jsonl"; then
    rm -f "$out"
    echo "error: warm /handoff: mktemp failed for dsh adapter output" >&2
    return 1
  fi
  out="$out.jsonl"
  err=$(mktemp "${TMPDIR:-/tmp}/handoff-dsh-adapt.XXXXXX") || {
    rm -f "$out"
    echo "error: warm /handoff: mktemp failed for dsh adapter stderr" >&2
    return 1
  }
  if ! mv "$err" "$err.err"; then
    rm -f "$out" "$err"
    echo "error: warm /handoff: mktemp failed for dsh adapter stderr" >&2
    return 1
  fi
  err="$err.err"
  # The adapter prints its output path (seam CLI contract); this call site
  # already passes --out, so that print must not reach our stdout — the caller
  # reads exactly two lines (sid, feed).
  if ! python3 "$adapter" --in "$src" --out "$out" --cwd "$cwd" --session-id "$sid" \
       --mode handoff >/dev/null 2>"$err"; then
    echo "error: warm /handoff: dsh→Claude adapt failed for session $sid" >&2
    if [ -s "$err" ]; then
      cat "$err" >&2
    fi
    rm -f "$out" "$err"
    return 1
  fi
  rm -f "$err"
  if [ ! -f "$out" ]; then
    echo "error: warm /handoff: dsh adapter produced no output at $out" >&2
    return 1
  fi
  printf '%s' "$out"
}

# Adapt Grok chat_history → Claude-shaped temp file. Prints adapted path.
adapt_grok() {
  local sid="$1" src="$2"
  local adapter cwd out err
  adapter="${GROK_ADAPTER:-}"
  if [ -z "$adapter" ] && [ -f "$HERE/grok-to-claude-jsonl.py" ]; then
    adapter="$HERE/grok-to-claude-jsonl.py"
  fi
  if [ -z "$adapter" ] || [ ! -f "$adapter" ]; then
    echo "error: warm /handoff: Grok adapter not found (set GROK_ADAPTER or ship grok-to-claude-jsonl.py)" >&2
    return 1
  fi
  cwd=$(live_cwd) || {
    echo "error: warm /handoff: cannot resolve cwd for Grok adapter inject" >&2
    return 1
  }
  # Unique temp paths (avoid fixed-name races / predictable paths). BSD mktemp
  # rejects a suffix after the X-run: create, then rename to the same final
  # name; the template honors TMPDIR either way.
  out=$(mktemp "${TMPDIR:-/tmp}/handoff-grok-adapt.XXXXXX") || {
    echo "error: warm /handoff: mktemp failed for adapter output" >&2
    return 1
  }
  if ! mv "$out" "$out.jsonl"; then
    rm -f "$out"
    echo "error: warm /handoff: mktemp failed for adapter output" >&2
    return 1
  fi
  out="$out.jsonl"
  err=$(mktemp "${TMPDIR:-/tmp}/handoff-grok-adapt.XXXXXX") || {
    rm -f "$out"
    echo "error: warm /handoff: mktemp failed for adapter stderr" >&2
    return 1
  }
  if ! mv "$err" "$err.err"; then
    rm -f "$out" "$err"
    echo "error: warm /handoff: mktemp failed for adapter stderr" >&2
    return 1
  fi
  err="$err.err"
  if ! python3 "$adapter" --in "$src" --out "$out" --cwd "$cwd" --session-id "$sid" 2>"$err"; then
    echo "error: warm /handoff: Grok→Claude adapt failed for session $sid" >&2
    if [ -s "$err" ]; then
      cat "$err" >&2
    fi
    rm -f "$out" "$err"
    return 1
  fi
  rm -f "$err"
  [ -f "$out" ] || {
    echo "error: warm /handoff: adapter produced no output at $out" >&2
    return 1
  }
  printf '%s' "$out"
}

# Claude project-dir name. Prefer hosts.py encode-project (same class).
encode_project_dir() {
  local cwd="$1" hosts_py enc
  hosts_py="$HERE/../transcript-parse/hosts.py"
  if [ -f "$hosts_py" ] && command -v python3 >/dev/null 2>&1; then
    if enc=$(python3 "$hosts_py" encode-project --cwd "$cwd" 2>/dev/null) && [ -n "$enc" ]; then
      printf '%s' "$enc"
      return 0
    fi
  fi
  printf '%s' "$cwd" | sed 's|[^A-Za-z0-9]|-|g'
}

# Newest *.jsonl under encoded project dir for live cwd. Prints sid\npath or empty.
cwd_newest_jsonl() {
  local cwd enc pdir f m best_m=-1 best_p="" base
  cwd="${CLAUDE_CWD:-}"
  if [ -z "$cwd" ]; then
    cwd=$(pwd 2>/dev/null || true)
  fi
  [ -n "$cwd" ] || return 0
  # Prefer absolute path for encoding (Claude uses abs path with / → -).
  if command -v realpath >/dev/null 2>&1; then
    cwd=$(realpath -- "$cwd" 2>/dev/null || printf '%s' "$cwd")
  fi
  enc=$(encode_project_dir "$cwd")
  pdir="$PROJECTS_DIR/$enc"
  [ -d "$pdir" ] || return 0
  while IFS= read -r -d '' f; do
    m=$(stat -c %Y "$f" 2>/dev/null || stat -f %m "$f" 2>/dev/null || echo 0)
    if [ "$m" -gt "$best_m" ]; then
      best_m=$m
      best_p=$f
    fi
  done < <(find "$pdir" -maxdepth 1 -type f -name '*.jsonl' -print0 2>/dev/null)
  if [ -n "$best_p" ] && [ -f "$best_p" ]; then
    base=$(basename -- "$best_p")
    printf '%s\n%s\n' "${base%.jsonl}" "$best_p"
  fi
}

resolve_session_id() {
  if [ -n "${CLAUDE_CODE_SESSION_ID:-}" ]; then
    printf '%s' "$CLAUDE_CODE_SESSION_ID"
    return 0
  fi
  if [ -n "${CLAUDE_SESSION_ID:-}" ]; then
    printf '%s' "$CLAUDE_SESSION_ID"
    return 0
  fi
  if [ -n "${HANDOFF_SESSION_ID:-}" ]; then
    printf '%s' "$HANDOFF_SESSION_ID"
    return 0
  fi
  # Bridge file (CDT-85) — prior warm discover or agent-written live tip.
  local br_sid br_rest
  if br_rest=$(read_bridge 2>/dev/null); then
    br_sid=$(printf '%s\n' "$br_rest" | sed -n '1p')
    if [ -n "$br_sid" ]; then
      printf '%s' "$br_sid"
      return 0
    fi
  fi
  local tp="${CLAUDE_TRANSCRIPT_PATH:-${TRANSCRIPT_PATH:-}}"
  if [ -n "$tp" ]; then
    local base
    base=$(basename -- "$tp")
    case "$base" in
      *.jsonl)
        printf '%s' "${base%.jsonl}"
        return 0
        ;;
    esac
  fi
  # Claude Code without env: newest JSONL for this project cwd (session-id bridge).
  local cn_out cn_sid
  if cn_out=$(cwd_newest_jsonl 2>/dev/null); then
    cn_sid=$(printf '%s\n' "$cn_out" | sed -n '1p')
    if [ -n "$cn_sid" ]; then
      printf '%s' "$cn_sid"
      return 0
    fi
  fi
  return 1
}

# Newest mtime among stem matches under projects dir. Empty → not found.
stem_newest() {
  local sid="$1"
  local f m best_m=-1 best_p=""
  [ -d "$PROJECTS_DIR" ] || return 0
  # Null-delimited find: sid is charset-guarded by caller before this runs.
  while IFS= read -r -d '' f; do
    m=$(stat -c %Y "$f" 2>/dev/null || stat -f %m "$f" 2>/dev/null || echo 0)
    if [ "$m" -gt "$best_m" ]; then
      best_m=$m
      best_p=$f
    fi
  done < <(find "$PROJECTS_DIR" -type f -name "${sid}.jsonl" -print0 2>/dev/null)
  if [ -n "$best_p" ] && [ -f "$best_p" ]; then
    printf '%s' "$best_p"
  fi
}

resolve_transcript() {
  local sid="$1"
  local tp

  if [ -n "${CLAUDE_TRANSCRIPT_PATH:-}" ] && [ -f "${CLAUDE_TRANSCRIPT_PATH}" ]; then
    # Prefer realpath when available so packet metadata sees absolute paths.
    if command -v realpath >/dev/null 2>&1; then
      realpath -- "$CLAUDE_TRANSCRIPT_PATH"
    else
      printf '%s' "$CLAUDE_TRANSCRIPT_PATH"
    fi
    return 0
  fi
  if [ -n "${TRANSCRIPT_PATH:-}" ] && [ -f "${TRANSCRIPT_PATH}" ]; then
    if command -v realpath >/dev/null 2>&1; then
      realpath -- "$TRANSCRIPT_PATH"
    else
      printf '%s' "$TRANSCRIPT_PATH"
    fi
    return 0
  fi

  # Bridge transcript when still on disk.
  local br_rest br_tp
  if br_rest=$(read_bridge 2>/dev/null); then
    br_tp=$(printf '%s\n' "$br_rest" | sed -n '2p')
    if [ -n "$br_tp" ] && [ -f "$br_tp" ]; then
      if command -v realpath >/dev/null 2>&1; then
        realpath -- "$br_tp"
      else
        printf '%s' "$br_tp"
      fi
      return 0
    fi
  fi

  tp=$(stem_newest "$sid")
  if [ -n "$tp" ] && [ -f "$tp" ]; then
    printf '%s' "$tp"
    return 0
  fi

  # Fallback: shared locate (stem-or-uuid-in-file).
  local assemble="${DISCOVER_ASSEMBLE:-}"
  if [ -z "$assemble" ]; then
    if [ -f "$HERE/../transcript-parse/assemble.py" ]; then
      assemble="$HERE/../transcript-parse/assemble.py"
    fi
  fi
  if [ -n "$assemble" ] && [ -f "$assemble" ]; then
    tp=$(python3 "$assemble" locate "$sid" 2>/dev/null || true)
    if [ -n "$tp" ] && [ -f "$tp" ]; then
      printf '%s' "$tp"
      return 0
    fi
  fi

  # Last resort: cwd newest if its stem matches sid (session-id bridge).
  local cn_out cn_sid cn_tp
  if cn_out=$(cwd_newest_jsonl 2>/dev/null); then
    cn_sid=$(printf '%s\n' "$cn_out" | sed -n '1p')
    cn_tp=$(printf '%s\n' "$cn_out" | sed -n '2p')
    if [ "$cn_sid" = "$sid" ] && [ -n "$cn_tp" ] && [ -f "$cn_tp" ]; then
      printf '%s' "$cn_tp"
      return 0
    fi
  fi

  return 1
}

fail_no_session() {
  cat >&2 <<'EOF'
error: warm /handoff could not resolve this session's id
  Warm STM = spine-mine THIS session's live JSONL (shared engine) — not a
  freeform brief from model memory / live-context.
  Host selection: explicit Grok env wins; Grok cwd-newest wins over stale Claude
  bridge; live Claude env (CLAUDE_CODE_SESSION_ID / CLAUDE_SESSION_ID / non-Grok
  *_TRANSCRIPT_PATH) beats Grok cwd-heuristic; else Claude; neither → fail (CDT-92).
  Grok precedence: GROK_SESSION_ID / GROK_TRANSCRIPT_PATH → CLAUDE_* only if
  path is Grok chat_history.jsonl under sessions root → newest chat_history under
  ${GROK_SESSIONS_DIR:-~/.grok/sessions}/<urlencode(cwd)>/*/ (skipped if live Claude env).
  dsh precedence: DSH_TRANSCRIPT_PATH (a session.v4.jsonl.zstd under the sessions
  root) → DSH_SESSION_ID → HANDOFF_SESSION_ID, resolved by
  skills/transcript-parse/hosts.py locate --host dsh under
  ${DSH_SESSIONS_DIR:-${DSH_HOME:-~/.dsh}/sessions}; a live Claude env beats it;
  NO newest-mtime fallback (a dsh bucket also holds sibling subagent sessions).
  Claude precedence: CLAUDE_CODE_SESSION_ID → CLAUDE_SESSION_ID →
  HANDOFF_SESSION_ID → .live-session.json bridge (fresh updated_at) →
  basename stem of CLAUDE_TRANSCRIPT_PATH /
  TRANSCRIPT_PATH (*.jsonl) → newest *.jsonl under encoded project cwd in
  CLAUDE_PROJECTS_DIR.
  Use cold /handoff <uuid> on a disk transcript, or export host session env
  (GROK_SESSION_ID / DSH_SESSION_ID / CLAUDE_CODE_SESSION_ID / CLAUDE_SESSION_ID /
  *_TRANSCRIPT_PATH)
  before bare /handoff.
  Do NOT call freeform live-context output a warm STM packet (CDT-85 / AC-16).
EOF
  exit 1
}

# ---- main: Grok explicit → live dsh → Grok cwd-newest (gated) → Claude ----

GROK_OUT=""
if GROK_OUT=$(resolve_grok_explicit 2>/dev/null); then
  if handle_grok_out "$GROK_OUT"; then
    exit 0
  fi
fi

# Live dsh session (the harness running this shell). Pin-only: resolve_dsh names
# THIS session by id and never mines a sibling subagent session from the bucket.
DSH_OUT=""
if DSH_OUT=$(resolve_dsh 2>/dev/null); then
  SID=$(printf '%s\n' "$DSH_OUT" | sed -n '1p')
  DSH_SRC=$(printf '%s\n' "$DSH_OUT" | sed -n '2p')
  if [ -n "$SID" ] && [ -n "$DSH_SRC" ] && [ -f "$DSH_SRC" ]; then
    guard_sid "$SID"
    TR=$(adapt_dsh "$SID" "$DSH_SRC") || exit 1
    # Bridge stores the SOURCE v4 log + host=dsh (AC12/AC13 shape). The root is
    # derived from the adapted feed, because resolve-root cannot read a zstd log.
    write_bridge "$SID" "$DSH_SRC" "dsh" "$TR" || true
    printf '%s\n%s\n' "$SID" "$TR"
    exit 0
  fi
fi

if GROK_OUT=$(resolve_grok_newest 2>/dev/null); then
  if handle_grok_out "$GROK_OUT"; then
    exit 0
  fi
fi

SID=$(resolve_session_id) || fail_no_session

guard_sid "$SID"

TR=$(resolve_transcript "$SID") || {
  echo "error: warm /handoff could not locate transcript JSONL for session $SID" >&2
  echo "  precedence: CLAUDE_TRANSCRIPT_PATH → TRANSCRIPT_PATH → bridge path →" >&2
  echo "  \${CLAUDE_PROJECTS_DIR:-~/.claude/projects}/*/${SID}.jsonl (newest mtime) →" >&2
  echo "  assemble.py locate ${SID} → cwd-newest when stem matches" >&2
  echo "  (Grok path already missed; no freeform live-context.)" >&2
  echo "  Warm path requires a real transcript file (no freeform live-context)." >&2
  exit 1
}

# Best-effort session-id bridge for cold re-capture / later warm discover.
write_bridge "$SID" "$TR" "claude" || true

printf '%s\n%s\n' "$SID" "$TR"
