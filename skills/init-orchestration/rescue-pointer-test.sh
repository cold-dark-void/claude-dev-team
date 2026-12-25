#!/usr/bin/env bash
# rescue-pointer-test.sh — SPEC-005 CDT-915 AC1–AC6 hook-template tests.
# Run: bash skills/init-orchestration/rescue-pointer-test.sh
# The hook is extracted through the official template extractor; all fixtures
# live below a private temporary directory.
set -u

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT=$(CDPATH= cd -- "$HERE/../.." && pwd)
SKILL="$HERE/SKILL.md"
EXTRACT="$HERE/check-hook-templates.sh"
. "$ROOT/tests/lib/skip.sh"
. "$ROOT/tests/lib/path-farm.sh"
require_cmd python3 jq
PYTHON=$(command -v python3 2>/dev/null) || exit 1
BASH_BIN=$(command -v bash 2>/dev/null) || exit 1

PASS=0
FAIL=0
ok() { PASS=$((PASS+1)); }
bad() { FAIL=$((FAIL+1)); printf 'FAIL: %s\n' "$*"; }

WORK=$(mktemp -d "${TMPDIR:-/tmp}/rescue-pointer-test.XXXXXX") || exit 1
trap 'rm -rf "$WORK"' EXIT
HOOK="$WORK/rescue-pointer.sh"
bash "$EXTRACT" --extract rescue-pointer > "$HOOK" 2>"$WORK/extract.err"
EXTRACT_RC=$?
if [ "$EXTRACT_RC" -ne 0 ]; then
  cat "$WORK/extract.err" >&2
  exit 1
fi
if ! bash -n "$HOOK"; then
  echo "rescue-pointer-test: extracted template does not parse" >&2
  exit 1
fi
chmod +x "$HOOK"

# AC1: no sed invocation may use a bare "-" file operand.
if grep -qF '"${2:--}"' "$HOOK" || \
   grep -qE 'sed .*[[:space:]]-[[:space:]]*($|\|)' "$HOOK"; then
  bad "AC1 extracted template has a sed '-' file operand"
else
  ok
fi

REPO="$WORK/repo"
HDIR="$REPO/.claude/handoff"
SID="00000000-0000-4000-8000-00000000cafe"
ART="$HDIR/${SID}-precompact-001.md"
MARKER="$HDIR/.rescue-pointer.json"
mkdir -p "$HDIR"
git init -b master -q "$REPO" || exit 1
printf 'fixture artifact\n' > "$ART"
NOW=$(date -u +%Y-%m-%dT%H:%M:%SZ)

write_marker() {
  local artifact="$1"
  local created="$2"
  printf '{\n  "session_id": "%s",\n  "artifact": "%s",\n  "created_at": "%s"\n}\n' \
    "$SID" "$artifact" "$created" > "$MARKER"
}
fresh_marker() { write_marker "$ART" "$NOW"; }

# The helper keeps the writer side of stdin open until the hook exits.
run_held() {
  local repo="$1"
  local arg="$2"
  local path="${3:-$PATH}"
  local limit="${4:-2}"
  local d
  d=$(mktemp -d "$WORK/held.XXXXXX") || return 1
  HOLD_REPO="$repo" HOLD_HOOK="$HOOK" HOLD_ARG="$arg" HOLD_PATH="$path" \
    HOLD_BASH="$BASH_BIN" HOLD_TIMEOUT="$limit" HOLD_DIR="$d" \
    "$PYTHON" - <<'PY'
import os
import signal
import subprocess
import sys
import time

repo = os.environ["HOLD_REPO"]
hook = os.environ["HOLD_HOOK"]
arg = os.environ["HOLD_ARG"]
env = os.environ.copy()
env["PATH"] = os.environ["HOLD_PATH"]
args = [os.environ["HOLD_BASH"], hook]
if arg != "__NOARG__":
    args.append(arg)
start = time.monotonic()
p = subprocess.Popen(args, cwd=repo, stdin=subprocess.PIPE,
                     stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env,
                     start_new_session=True)
try:
    p.stdin.write(b'{"hook_event_name":"SessionStart"}')
    p.stdin.flush()
except (BrokenPipeError, OSError):
    pass
try:
    rc = p.wait(timeout=float(os.environ["HOLD_TIMEOUT"]))
except subprocess.TimeoutExpired:
    try:
        p.stdin.close()
    except (BrokenPipeError, OSError):
        pass
    try:
        os.killpg(p.pid, signal.SIGKILL)
    except ProcessLookupError:
        pass
    rc = p.wait()
elapsed_ms = int((time.monotonic() - start) * 1000)
out = p.stdout.read()
err = p.stderr.read()
try:
    p.stdin.close()
except (BrokenPipeError, OSError):
    pass
d = os.environ["HOLD_DIR"]
for name, data in (("out", out), ("err", err)):
    with open(os.path.join(d, name), "wb") as fh:
        fh.write(data)
with open(os.path.join(d, "rc"), "w") as fh:
    fh.write(str(rc))
with open(os.path.join(d, "ms"), "w") as fh:
    fh.write(str(elapsed_ms))
PY
  RUN_RC=$(cat "$d/rc" 2>/dev/null || printf '99')
  RUN_OUT=$(cat "$d/out" 2>/dev/null)
  RUN_ERR=$(cat "$d/err" 2>/dev/null)
  RUN_MS=$(cat "$d/ms" 2>/dev/null || printf '99999')
}

run_closed() {
  local repo="$1"
  local payload="$2"
  local arg="${3:-__NOARG__}"
  local path="${4:-$PATH}"
  if [ "$arg" = "__NOARG__" ]; then
    set --
  else
    set -- "$arg"
  fi
  (cd "$repo" && printf '%s' "$payload" | PATH="$path" "$BASH_BIN" "$HOOK" "$@") \
    >"$WORK/closed.out" 2>"$WORK/closed.err"
  RUN_RC=$?
  RUN_OUT=$(cat "$WORK/closed.out")
  RUN_ERR=$(cat "$WORK/closed.err")
}

pointer_ok() {
  printf '%s\n' "$RUN_OUT" | grep -qF "$ART" &&
    printf '%s\n' "$RUN_OUT" | grep -qF "/handoff $SID" &&
    [ "$(printf '%s\n' "$RUN_OUT" | wc -l)" -eq 1 ]
}

# AC1/AC3: a writer that never closes stdin cannot hold the hook open.
fresh_marker
run_held "$REPO" __NOARG__ "$PATH" 2
if [ "$RUN_RC" -eq 0 ] && [ "$RUN_MS" -lt 1500 ] && pointer_ok && [ -f "$MARKER" ]; then
  ok
else
  bad "AC1/AC3 held-open no-arg: rc=$RUN_RC ms=$RUN_MS out=$RUN_OUT marker=$([ -f "$MARKER" ] && printf yes || printf no)"
fi

# AC1/AC2: argument paths do not consume stdin and meet the tighter bound.
fresh_marker
run_held "$REPO" post-compact "$PATH" 0.6
if [ "$RUN_RC" -eq 0 ] && [ "$RUN_MS" -lt 200 ] && pointer_ok && [ -f "$MARKER" ]; then
  ok
else
  bad "AC1/AC2 held-open post-compact: rc=$RUN_RC ms=$RUN_MS out=$RUN_OUT"
fi

fresh_marker
run_held "$REPO" session-start "$PATH" 0.6
if [ "$RUN_RC" -eq 0 ] && [ "$RUN_MS" -lt 200 ] && pointer_ok && [ ! -f "$MARKER" ]; then
  ok
else
  bad "AC2 held-open session-start consumes marker: rc=$RUN_RC ms=$RUN_MS"
fi
run_closed "$REPO" "" session-start
if [ "$RUN_RC" -eq 0 ] && [ -z "$RUN_OUT" ]; then
  ok
else
  bad "AC2 second session-start is silent: rc=$RUN_RC out=$RUN_OUT"
fi

fresh_marker
run_held "$REPO" unknown-argument "$PATH" 0.6
if [ "$RUN_RC" -eq 0 ] && [ "$RUN_MS" -lt 200 ] && pointer_ok && [ -f "$MARKER" ]; then
  ok
else
  bad "AC2 unknown argument keeps marker: rc=$RUN_RC ms=$RUN_MS out=$RUN_OUT"
fi

# AC3: legacy closed stdin distinguishes events, including EOF without a newline.
fresh_marker
run_closed "$REPO" '{"hook_event_name":"SessionStart"}'
if [ "$RUN_RC" -eq 0 ] && pointer_ok && [ ! -f "$MARKER" ]; then
  ok
else
  bad "AC3 legacy SessionStart consumes: rc=$RUN_RC out=$RUN_OUT"
fi
fresh_marker
run_closed "$REPO" '{"hook_event_name":"PostCompact"}'
if [ "$RUN_RC" -eq 0 ] && pointer_ok && [ -f "$MARKER" ]; then
  ok
else
  bad "AC3 legacy PostCompact keeps: rc=$RUN_RC out=$RUN_OUT"
fi
for payload in '' 'not json at all'; do
  fresh_marker
  run_closed "$REPO" "$payload"
  if [ "$RUN_RC" -eq 0 ] && pointer_ok && [ -f "$MARKER" ]; then
    ok
  else
    bad "AC3 empty/garbage stdin is unknown: payload=$payload rc=$RUN_RC out=$RUN_OUT"
  fi
done

# AC4: jq is sufficient with no python3, timeout, or gtimeout on PATH.
NO_PY="$WORK/no-python-bin"
path_farm "$NO_PY" bash git rm dirname date head cat grep wc sed awk jq || exit 1
fresh_marker
run_held "$REPO" post-compact "$NO_PY" 0.6
if [ "$RUN_RC" -eq 0 ] && [ "$RUN_MS" -lt 200 ] && pointer_ok && [ -f "$MARKER" ]; then
  ok
else
  bad "AC4 no-python argument path: rc=$RUN_RC ms=$RUN_MS out=$RUN_OUT"
fi
fresh_marker
run_held "$REPO" session-start "$NO_PY" 0.6
if [ "$RUN_RC" -eq 0 ] && [ "$RUN_MS" -lt 200 ] && pointer_ok && [ ! -f "$MARKER" ]; then
  ok
else
  bad "AC4 no-python session-start path: rc=$RUN_RC ms=$RUN_MS out=$RUN_OUT"
fi
fresh_marker
run_closed "$REPO" '{"hook_event_name":"SessionStart"}' __NOARG__ "$NO_PY"
if [ "$RUN_RC" -eq 0 ] && pointer_ok && [ ! -f "$MARKER" ]; then
  ok
else
  bad "AC4 no-python legacy SessionStart: rc=$RUN_RC out=$RUN_OUT"
fi
fresh_marker
run_closed "$REPO" '{"hook_event_name":"PostCompact"}' __NOARG__ "$NO_PY"
if [ "$RUN_RC" -eq 0 ] && pointer_ok && [ -f "$MARKER" ]; then
  ok
else
  bad "AC4 no-python legacy PostCompact: rc=$RUN_RC out=$RUN_OUT"
fi

# The portable shell/sed path also builds the pointer without jq or python3.
SHELL_FARM="$WORK/shell-bin"
path_farm "$SHELL_FARM" bash git rm dirname date head cat grep wc awk || exit 1
REAL_SED=$(command -v sed 2>/dev/null) || exit 1
cat > "$SHELL_FARM/sed" <<EOF || exit 1
#!/usr/bin/env bash
for arg in "\$@"; do
  if [ "\$arg" = "-" ]; then
    printf 'sed: -: No such file or directory\\n' >&2
    exit 1
  fi
done
exec "$REAL_SED" "\$@"
EOF
chmod +x "$SHELL_FARM/sed" || exit 1
fresh_marker
run_closed "$REPO" '{"hook_event_name":"SessionStart"}' __NOARG__ "$SHELL_FARM"
if [ "$RUN_RC" -eq 0 ] && pointer_ok && [ ! -f "$MARKER" ]; then
  ok
else
  bad "AC3/AC4 shell fallback SessionStart: rc=$RUN_RC out=$RUN_OUT err=$RUN_ERR"
fi
fresh_marker
run_closed "$REPO" '{"hook_event_name":"PostCompact"}' __NOARG__ "$SHELL_FARM"
if [ "$RUN_RC" -eq 0 ] && pointer_ok && [ -f "$MARKER" ]; then
  ok
else
  bad "AC3/AC4 shell fallback PostCompact keeps: rc=$RUN_RC out=$RUN_OUT err=$RUN_ERR"
fi
fresh_marker
run_closed "$REPO" "" post-compact "$SHELL_FARM"
if [ "$RUN_RC" -eq 0 ] && pointer_ok && [ -f "$MARKER" ]; then
  ok
else
  bad "AC4 shell fallback argument path: rc=$RUN_RC out=$RUN_OUT err=$RUN_ERR"
fi

# AC5: the shell fallback applies the same stale-marker deletion contract.
for arg in __NOARG__ post-compact; do
  write_marker "$ART" '2000-01-01T00:00:00Z'
  run_closed "$REPO" "" "$arg" "$SHELL_FARM"
  if [ "$RUN_RC" -eq 0 ] && [ -z "$RUN_OUT" ] && [ ! -f "$MARKER" ]; then
    ok
  else
    bad "AC5 shell stale marker ($arg): rc=$RUN_RC out=$RUN_OUT marker=$([ -f "$MARKER" ] && printf yes || printf no)"
  fi
done

# With no usable JSON parser, the hook fails open without printing.
NONE_FARM="$WORK/no-parser-bin"
path_farm "$NONE_FARM" bash git rm dirname date head cat grep wc || exit 1
fresh_marker
run_closed "$REPO" '{"hook_event_name":"SessionStart"}' post-compact "$NONE_FARM"
if [ "$RUN_RC" -eq 0 ] && [ -z "$RUN_OUT" ]; then
  ok
else
  bad "AC4 no-parser fail-open: rc=$RUN_RC out=$RUN_OUT err=$RUN_ERR"
fi

# AC4: the no-marker fast path neither reads stdin nor invokes a parser.
PARSER_BIN="$WORK/parser-bin"
PARSER_LOG="$WORK/parser.log"
mkdir -p "$PARSER_BIN"
for tool in jq python3; do
  printf '#!/usr/bin/env bash\nprintf "%%s\\n" "%s" >> "$PARSER_LOG"\nexit 1\n' "$tool" > "$PARSER_BIN/$tool"
  chmod +x "$PARSER_BIN/$tool"
done
export PARSER_LOG
rm -f "$MARKER"
run_held "$REPO" __NOARG__ "$PARSER_BIN:$PATH" 0.6
if [ "$RUN_RC" -eq 0 ] && [ "$RUN_MS" -lt 200 ] && [ -z "$RUN_OUT" ] && [ ! -s "$PARSER_LOG" ]; then
  ok
else
  bad "AC4 no-marker path: rc=$RUN_RC ms=$RUN_MS out=$RUN_OUT parser_log=$(cat "$PARSER_LOG" 2>/dev/null)"
fi

# AC5: stale markers disappear silently; missing artifacts stay silent.
fresh_marker
write_marker "$ART" '2000-01-01T00:00:00Z'
run_closed "$REPO" "" post-compact
if [ "$RUN_RC" -eq 0 ] && [ -z "$RUN_OUT" ] && [ ! -f "$MARKER" ]; then
  ok
else
  bad "AC5 stale marker deletion: rc=$RUN_RC out=$RUN_OUT marker=$([ -f "$MARKER" ] && printf yes || printf no)"
fi
write_marker "$HDIR/missing-artifact.md" "$NOW"
run_closed "$REPO" "" post-compact
if [ "$RUN_RC" -eq 0 ] && [ -z "$RUN_OUT" ] && [ -f "$MARKER" ]; then
  ok
else
  bad "AC5 missing artifact silence: rc=$RUN_RC out=$RUN_OUT"
fi
printf 'not json\n' > "$MARKER"
run_closed "$REPO" "" post-compact
if [ "$RUN_RC" -eq 0 ] && [ -z "$RUN_OUT" ] && [ -f "$MARKER" ]; then
  ok
else
  bad "AC5 malformed marker fail-open with marker kept: rc=$RUN_RC out=$RUN_OUT marker=$([ -f "$MARKER" ] && printf yes || printf no)"
fi

# Older jq versions can use rc 2 for parse errors; that is not a stale marker.
OLD_JQ="$WORK/old-jq-bin"
mkdir -p "$OLD_JQ"
printf '#!/usr/bin/env bash\nexit 2\n' > "$OLD_JQ/jq"
chmod +x "$OLD_JQ/jq"
printf 'not json\n' > "$MARKER"
run_closed "$REPO" "" post-compact "$OLD_JQ:$PATH"
if [ "$RUN_RC" -eq 0 ] && [ -z "$RUN_OUT" ] && [ -f "$MARKER" ]; then
  ok
else
  bad "AC5 older-jq parse error keeps marker: rc=$RUN_RC out=$RUN_OUT marker=$([ -f "$MARKER" ] && printf yes || printf no)"
fi

# AC6: both the greenfield JSON and merge prose carry exact argument forms.
SS_JSON='bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh\" session-start'
PC_JSON='bash \"${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh\" post-compact'
SS_RAW='bash "${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh" session-start'
PC_RAW='bash "${CLAUDE_PROJECT_DIR}/.claude/hooks/rescue-pointer.sh" post-compact'
if grep -qF "$SS_JSON" "$SKILL" && grep -qF "$PC_JSON" "$SKILL" \
   && grep -qF "$SS_RAW" "$SKILL" && grep -qF "$PC_RAW" "$SKILL"; then
  ok
else
  bad "AC6 greenfield and merge registrations lack event arguments"
fi

if grep -qE '^[[:space:]]*(timeout|gtimeout)([[:space:]]|$)' "$HOOK"; then
  bad "AC3 no GNU timeout/gtimeout command in template"
else
  ok
fi

# Copy-extract: pointer text and JSON-field parsing each have one home.
POINTER_PHRASE='A pre-compaction rescue artifact exists for session'
POINTER_SITES=$(grep -oF "$POINTER_PHRASE" "$HOOK" | wc -l)
if [ "$POINTER_SITES" -eq 1 ] && \
   [ "$(grep -c 'json_field()' "$HOOK")" -eq 1 ] && \
   ! grep -q 'rescue_field' "$HOOK"; then
  ok
else
  bad "Copy-extract pointer/helper sites: pointer=$POINTER_SITES json_field=$(grep -c 'json_field()' "$HOOK") rescue_field=$(grep -c 'rescue_field' "$HOOK")"
fi

# AC7: exercise the real template tree, including its shellcheck gate when present.
bash "$HERE/check-hook-templates.sh" >"$WORK/template-gate.out" 2>"$WORK/template-gate.err"
TEMPLATE_GATE_RC=$?
if [ "$TEMPLATE_GATE_RC" -eq 0 ]; then
  ok
else
  bad "AC7 real-tree template gate: rc=$TEMPLATE_GATE_RC $(cat "$WORK/template-gate.err")"
fi

printf '%s\n' "rescue-pointer tests: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
