#!/usr/bin/env bash
# hosts.py dsh session-root locate — bucket encoding, by-id, pin, refusal of newest.
# Unit-style: temp sessions tree of synthetic zstd fixtures; never reads ~/.dsh.
#
# dsh is bucket-keyed by the SESSION WORKSPACE and subagent children are sibling
# directories inside it, so the suite's spine is: a named id resolves to exactly
# that id, and nothing may ever resolve a session by mtime.
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=../../tests/lib/skip.sh
. "$HERE/../../tests/lib/skip.sh"
# shellcheck source=../../tests/lib/path.sh
. "$HERE/../../tests/lib/path.sh"

require_cmd python3 zstd

PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); printf 'PASS %s\n' "$1"; }
bad()  { FAIL=$((FAIL + 1)); printf 'FAIL %s\n' "$1" >&2; }

WORK="$(path_canon "$(mktemp -d "${TMPDIR:-/tmp}/hosts-dsh-locate.XXXXXX")")"
cleanup() { rm -rf "$WORK"; }
trap cleanup EXIT

# Isolation: the locators read these; a developer shell (a real dsh session) has
# them set, and the suite must resolve fixtures, not the developer's own store.
unset DSH_HOME DSH_SESSIONS_DIR DSH_TRANSCRIPT_PATH DSH_SESSION_ID

HOSTS_PY="$HERE/hosts.py"
SESS="$WORK/sessions"
CWD="$WORK/project"
GEN="session.v4.jsonl.zstd"
mkdir -p "$SESS" "$CWD"

# build_log <session-dir> <session-id> [user-text]
# Minimal readable v4 log: header + one human turn + one assistant turn.
build_log() {
  local dir="$1" sid="$2" text="${3:-real prompt}"
  mkdir -p "$dir"
  local raw="$WORK/raw.jsonl"
  {
    printf '{"type":"session","seq":0,"time":1763424000000,"data":{},"cwd":"%s","id":"%s"}\n' "$CWD" "$sid"
    printf '{"type":"user/message","seq":1,"time":1763424001000,"data":{"content":[{"type":"text","text":"%s"}],"source":{"kind":"user"}}}\n' "$text"
    printf '{"type":"assistant/message","seq":2,"time":1763424002000,"data":{"message":{"role":"assistant","content":[{"type":"text","text":"answer"}]}}}\n'
  } > "$raw"
  zstd -q -f -o "$dir/$GEN" "$raw"
}

# ---------------------------------------------------------------------------
# T1  encode-project: dsh family, hand-computed from the writer rule
# ---------------------------------------------------------------------------
enc() { python3 "$HOSTS_PY" encode-project --cwd "$1" ${2:+--host "$2"}; }

got=$(enc "/home/u/proj.d_x-1" dsh)
if [ "$got" = "--home-u-proj.d_x-1--" ]; then
  pass "T1a dsh key keeps dots/underscores/hyphens literal"
else
  bad "T1a dsh key: want --home-u-proj.d_x-1-- got $got"
fi

got=$(enc "/home/u/p/" dsh)
if [ "$got" = "--home-u-p---" ]; then
  pass "T1b dsh key encodes the cwd verbatim (trailing slash → trailing -)"
else
  bad "T1b verbatim encode: want --home-u-p--- got $got"
fi

got=$(enc "/a/b")
if [ "$got" = "-a-b" ]; then
  pass "T1c encode-project default stays Claude dash-encoding (no host flag = old behavior)"
else
  bad "T1c default encode: want -a-b got $got"
fi

got=$(enc "/a/b" grok)
if [ "$got" = "%2Fa%2Fb" ]; then
  pass "T1d encode-project --host grok is the urlencode family"
else
  bad "T1d grok encode: want %2Fa%2Fb got $got"
fi

# ---------------------------------------------------------------------------
# Fixtures: project bucket with the parent session + a newer subagent sibling,
# plus a second project bucket holding an unrelated id.
# ---------------------------------------------------------------------------
BUCKET="$SESS/$(enc "$CWD" dsh)"
mkdir -p "$BUCKET"
build_log "$BUCKET/session-alpha" "session-alpha" "alpha prompt"
build_log "$BUCKET/0b16child0000" "0b16child0000" "subagent prompt"
touch_when() { # portable mtime bump: newest-mtime must NOT be how dsh resolves
  python3 -c "import os,sys; os.utime(sys.argv[1], (9e9, 9e9))" "$1"
}
touch_when "$BUCKET/0b16child0000/$GEN"

OTHER="$SESS/--other-project--"
mkdir -p "$OTHER"
build_log "$OTHER/session-gamma" "session-gamma" "gamma prompt"

locate() { python3 "$HOSTS_PY" locate --host dsh --cwd "$CWD" --sessions-dir "$SESS" ${1:+--session-id "$1"} 2>/dev/null; }
locate_rc() {
  python3 "$HOSTS_PY" locate --host dsh --cwd "$CWD" --sessions-dir "$SESS" \
    ${1:+--session-id "$1"} >/dev/null 2>&1
  printf '%s' "$?"
}

# T2 by-id exact
got=$(locate "session-alpha")
if [ "$got" = "$BUCKET/session-alpha/$GEN" ]; then
  pass "T2 by-id resolves to the named session file"
else
  bad "T2 by-id: want $BUCKET/session-alpha/$GEN got $got"
fi

# T3 no id → no newest fallback
if [ "$(locate_rc "")" = "1" ]; then
  pass "T3 omitted --session-id locates nothing (pin-only host, no newest-mtime)"
else
  bad "T3 omitted id must exit 1, got $(locate_rc "")"
fi

# T4 the NEWER subagent sibling is never chosen
got=$(locate "session-alpha")
if [ "$got" = "$BUCKET/session-alpha/$GEN" ] && printf '%s' "$got" | grep -q "session-alpha"; then
  pass "T4 newer sibling session in the same bucket does not capture the lookup"
else
  bad "T4 sibling capture: got $got"
fi

# T5 DSH_TRANSCRIPT_PATH pin honored
export DSH_TRANSCRIPT_PATH="$BUCKET/session-alpha/$GEN"
got=$(locate "session-alpha")
if [ "$got" = "$DSH_TRANSCRIPT_PATH" ]; then
  pass "T5 DSH_TRANSCRIPT_PATH pin is honored"
else
  bad "T5 pin: want $DSH_TRANSCRIPT_PATH got $got"
fi

# T6 pin named for something else is not a dsh generation → by-id still resolves
printf 'not a v4 log\n' > "$WORK/foreign.jsonl"
DSH_TRANSCRIPT_PATH="$WORK/foreign.jsonl" got=$(locate "session-gamma")
if [ "$got" = "$OTHER/session-gamma/$GEN" ]; then
  pass "T6 pin ignored when the basename is not the v4 generation (falls back to by-id)"
else
  bad "T6 foreign pin: want $OTHER/session-gamma/$GEN got $got"
fi
export DSH_TRANSCRIPT_PATH

# T7 pin naming a different session than --session-id is ignored, never mined
pinned="$BUCKET/session-alpha/$GEN"
DSH_TRANSCRIPT_PATH="$pinned"
got=$(locate "session-gamma")
if [ "$got" = "$OTHER/session-gamma/$GEN" ] && [ "$got" != "$pinned" ]; then
  pass "T7a pin for a different session-id is ignored (no cross-session leak)"
else
  bad "T7a mismatched pin leaked: got $got want $OTHER/session-gamma/$GEN"
fi

if [ "$(DSH_TRANSCRIPT_PATH="$pinned" locate_rc "session-delta")" = "1" ]; then
  pass "T7b a pin cannot conjure a session that does not exist"
else
  bad "T7b pin-only phantom id must exit 1"
fi

unset DSH_TRANSCRIPT_PATH

# T8 traversal / separator ids refused
for bad_id in "../evil" "a/b" ".."; do
  if [ "$(locate_rc "$bad_id")" = "1" ]; then
    pass "T8 id $bad_id refused"
  else
    bad "T8 id $bad_id must exit 1"
  fi
done

# T9 cwd drift: id lives in another project bucket (session workspace ≠ shell cwd)
got=$(cd "$WORK" && python3 "$HOSTS_PY" locate --host dsh --cwd "$WORK/nowhere" \
      --sessions-dir "$SESS" --session-id session-gamma 2>/dev/null)
if [ "$got" = "$OTHER/session-gamma/$GEN" ]; then
  pass "T9 exact-id match across project buckets survives a drifted cwd"
else
  bad "T9 drift fallback: want $OTHER/session-gamma/$GEN got $got"
fi

# T10 DSH_SESSIONS_DIR resolves the root (the seam's symmetric override, mirroring
# GROK_SESSIONS_DIR), and DSH_HOME resolves one below itself.
DSH_ROOT="$WORK/dshhome"
mkdir -p "$DSH_ROOT/sessions"
cp -R "$SESS/." "$DSH_ROOT/sessions/"
got=$(DSH_SESSIONS_DIR="$DSH_ROOT/sessions" python3 "$HOSTS_PY" locate --host dsh \
      --cwd "$CWD" --session-id session-alpha 2>/dev/null)
if [ "$got" = "$DSH_ROOT/sessions/$(enc "$CWD" dsh)/session-alpha/$GEN" ]; then
  pass "T10a DSH_SESSIONS_DIR resolves the sessions root"
else
  bad "T10a DSH_SESSIONS_DIR: want $DSH_ROOT/sessions/…/session-alpha/$GEN got $got"
fi

got=$(DSH_HOME="$DSH_ROOT" python3 "$HOSTS_PY" locate --host dsh --cwd "$CWD" \
      --session-id session-alpha 2>/dev/null)
if [ "$got" = "$DSH_ROOT/sessions/$(enc "$CWD" dsh)/session-alpha/$GEN" ]; then
  pass "T10b DSH_HOME resolves the root one level below it"
else
  bad "T10b DSH_HOME: want $DSH_ROOT/sessions/…/session-alpha/$GEN got $got"
fi

# T11 explicit root flag beats the environment
got=$(DSH_SESSIONS_DIR="$DSH_ROOT/sessions" python3 "$HOSTS_PY" locate --host dsh \
      --cwd "$CWD" --session-id session-alpha --sessions-dir "$SESS" 2>/dev/null)
if [ "$got" = "$BUCKET/session-alpha/$GEN" ]; then
  pass "T11 --sessions-dir overrides DSH_SESSIONS_DIR"
else
  bad "T11 override: want $BUCKET/session-alpha/$GEN got $got"
fi

# T12 python surface: generation guard + bucket builder
if python3 - "$SESS" "$BUCKET" "$GEN" "$HERE" <<'PY'
import os, sys
sys.path.insert(0, sys.argv[4])  # suite dir: tools/run-all-tests.sh runs from the repo root
import hosts
sess, bucket, gen = sys.argv[1:4]
assert hosts.HOSTS == ("claude", "grok", "dsh"), hosts.HOSTS
assert hosts.dsh_project_dir("/home/u/p", sessions_dir=sess).startswith(sess)
assert hosts.is_dsh_generation(os.path.join(bucket, "session-alpha", gen), sessions_dir=sess)
assert not hosts.is_dsh_generation(os.path.join(bucket, "session-alpha", "chat_history.jsonl"), sessions_dir=sess)
assert not hosts.is_dsh_generation("/tmp/elsewhere/" + gen, sessions_dir=sess)
assert hosts.dsh_encode_segment(".") == "~002E"
assert hosts.dsh_encode_segment("..") == "~002E~002E"
print("t12-ok")
PY
then pass "T12 HOSTS tuple, dsh_project_dir, generation guard, segment escapes"; else bad "T12 python surface"; fi

# T13 normalize through the registry (integration smoke; depth in dsh-normalize-test.sh)
out=$(python3 "$HOSTS_PY" normalize --host dsh --source "$BUCKET/session-alpha/$GEN" \
      --cwd "$CWD" --session-id session-alpha --mode scoring 2>/dev/null)
if [ -s "$out" ] && grep -q '"type":"assistant"' "$out" && grep -q '"type":"user"' "$out"; then
  pass "T13 hosts.py normalize emits a readable feed for host=dsh"
else
  bad "T13 registry normalize produced no feed"
fi
rm -f "$out"

printf '\n%d passed, %d failed\n' "$PASS" "$FAIL"
[ "$FAIL" -eq 0 ]
