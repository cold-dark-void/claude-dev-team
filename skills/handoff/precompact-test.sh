#!/usr/bin/env bash
# precompact-test.sh — SPEC-018 M12–M18 bite-tests (spec tests 13–19).
# CDT-79-8: rescue is spine snapshot only — never require STM packet shape.
# Run: bash skills/handoff/precompact-test.sh
#
# Env residuals (OK to SKIP, not suite regressions):
#   T11b/c/d, T12*  — need .claude/hooks/rescue-pointer.sh (init-orchestration)
#   T13             — need .claude/hooks/precompact-rescue.sh
#   T14             — need .claude/settings.json on this machine
set -u

# CDT-285: GNU/BSD-safe mtime helpers (touch -d / find -printf are absent on macOS).
# shellcheck source=../../tests/lib/mtimes.sh
HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$HERE/../../tests/lib/mtimes.sh"
ROOT=$(CDPATH= cd -- "$HERE/../.." && pwd)
CAPTURE="$HERE/precompact-capture.sh"
PREPASS="$HERE/prepass.sh"
ASSEMBLE="$ROOT/skills/transcript-parse/assemble.py"
FRESHNESS="$ROOT/skills/transcript-parse/freshness.sh"
RESCUE_HOOK="$ROOT/.claude/hooks/precompact-rescue.sh"
POINTER_HOOK="$ROOT/.claude/hooks/rescue-pointer.sh"

PASS=0; FAIL=0; SKIP=0
ok()  { PASS=$((PASS+1)); }
bad() { FAIL=$((FAIL+1)); echo "FAIL: $*"; }
skip() { SKIP=$((SKIP+1)); echo "SKIP $*"; }

SID="00000000-0000-4000-8000-00000000cafe"
WORK=$(mktemp -d "${TMPDIR:-/tmp}/precompact-test.XXXXXX")
trap 'rm -rf "$WORK"' EXIT

# Fake repo the hook writes into — NEVER this repo's real .claude/handoff/.
REPO="$WORK/repo"
mkdir -p "$REPO"
git -C "$REPO" init -b master -q
HDIR="$REPO/.claude/handoff"

# Fixture transcript: 4 good message lines (u1..u4), one fat toolUseResult
# sentinel, ONE truncated final line (mid-write simulation, no newline).
TR="$WORK/${SID}.jsonl"
mkfixture() {
  PAD=$(head -c 2000 /dev/zero | tr '\0' 'x')
  : > "$TR"
  printf '%s\n' '{"uuid":"u1","timestamp":"2026-07-03T10:00:00Z","type":"user","message":{"role":"user","content":[{"type":"text","text":"the real bug is in the parser"}]}}' >> "$TR"
  printf '%s\n' '{"uuid":"u2","timestamp":"2026-07-03T10:00:05Z","type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"testing hypothesis A"},{"type":"tool_use","name":"Read","input":{"file_path":"/tmp/a.txt"}}]}}' >> "$TR"
  printf '%s\n' "{\"uuid\":\"u3\",\"timestamp\":\"2026-07-03T10:00:10Z\",\"type\":\"user\",\"message\":{\"role\":\"user\",\"content\":[{\"type\":\"text\",\"text\":\"tool result\"}]},\"toolUseResult\":\"FIXTURE_TOOL_PAYLOAD_XYZ_${PAD}\"}" >> "$TR"
  printf '%s\n' '{"uuid":"u4","timestamp":"2026-07-03T10:00:15Z","type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"hypothesis A is wrong; converged on parser fix"}]}}' >> "$TR"
  printf '%s' '{"uuid":"u5","timestamp":"2026-07-03T10:00:2' >> "$TR"
}
mkfixture

hook_json() {
  printf '{"session_id":"%s","transcript_path":"%s","hook_event_name":"PreCompact","trigger":"%s"}' \
    "$SID" "$TR" "${1:-auto}"
}
run_capture() {   # run_capture [trigger] — rc in $?, stderr in $WORK/cap.err
  ( cd "$REPO" && hook_json "${1:-auto}" | bash "$CAPTURE" 2>"$WORK/cap.err" )
}

# ---- T1/T2: assemble-file mode (M12 locate-skip + truncated-tail drop) ----
OUT="$WORK/asm.out"
if python3 "$ASSEMBLE" assemble-file "$TR" > "$OUT" 2>/dev/null \
   && [ "$(wc -l < "$OUT")" -eq 4 ] && grep -q '"u1"' "$OUT" \
   && ! head -c 100000 "$OUT" | grep -q '"u5"'; then ok; else bad "T1 assemble-file: 4 deduped lines, truncated u5 dropped"; fi
if python3 "$ASSEMBLE" assemble-file "$WORK/nope.jsonl" >/dev/null 2>&1; then
  bad "T2 assemble-file missing file must fail"; else ok; fi

# ---- T3/T4: freshness guard default vs carve-out (M9/M14) ----
touch "$TR"
sh "$FRESHNESS" check "$TR" >/dev/null 2>&1; RC=$?
if [ "$RC" -eq 9 ]; then ok; else bad "T3 default guard: fresh file must exit 9 (got $RC)"; fi
sh "$FRESHNESS" check "$TR" --allow-in-progress >/dev/null 2>&1; RC=$?
if [ "$RC" -eq 0 ]; then ok; else bad "T4 carve-out: fresh file + flag must exit 0 (got $RC)"; fi
FUT="$WORK/future-mtime.jsonl"
printf '{}\n' >"$FUT"
touch_when "$FUT" '2027-01-01 00:00:00'
sh "$FRESHNESS" check "$FUT" >/dev/null 2>&1; RC=$?
if [ "$RC" -eq 0 ]; then ok; else bad "future mtime must exit 0, not 9 (got $RC)"; fi

# ---- T5/T6: prepass plumbing — M9 intact without the flag, capture with it ----
touch "$TR"
bash "$PREPASS" prepare --uuid "$SID" --transcript "$TR" --out "$WORK/p1.json" >/dev/null 2>&1; RC=$?
if [ "$RC" -eq 9 ]; then ok; else bad "T5 --transcript alone must still hit M9 exit 9 (got $RC)"; fi
touch "$TR"
if bash "$PREPASS" prepare --uuid "$SID" --transcript "$TR" --allow-in-progress \
     --out "$WORK/p2.json" >/dev/null 2>&1 \
   && [ -f "$WORK/p2.json" ] \
   && SP=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1])).get("spine",""))' "$WORK/p2.json") \
   && [ -n "$SP" ] && grep -q '\[L1\]' "$SP" \
   && ! grep -q 'FIXTURE_TOOL_PAYLOAD_XYZ' "$SP"; then ok
else bad "T6 prepare --transcript --allow-in-progress: spine built, payload stripped"; fi

# ---- T7: carve-out scoped (M14, static) — warm ok; cold + /retro must not ----
# Warm bare /handoff intentionally passes --allow-in-progress (M10/M14 CDT-79).
# Cold PREPARE_EXTRA stays empty; /retro must never mention the flag.
if grep -q 'allow-in-progress' "$ROOT/skills/retro/SKILL.md" 2>/dev/null; then
  bad "T7 carve-out flag leaked into retro"; else ok; fi
if grep -q 'PREPARE_EXTRA=()' "$ROOT/skills/handoff/SKILL.md" \
   && grep -q 'PREPARE_EXTRA=(--transcript "$TRANSCRIPT" --allow-in-progress)' "$ROOT/skills/handoff/SKILL.md"; then ok
else bad "T7 handoff must keep cold PREPARE_EXTRA empty and warm carve-out only"; fi

# ---- T8: capture happy path on a MID-WRITE transcript (M12/M14, spec test 13/15) ----
touch "$TR"
run_capture manual; RC=$?
ART="$HDIR/${SID}-precompact-001.md"
if [ "$RC" -eq 0 ] && [ -f "$ART" ] && grep -q '\[L1\]' "$ART" \
   && grep -q "/handoff $SID" "$ART" && grep -q 'trigger: manual' "$ART"; then ok
else bad "T8 capture: artifact with pointers + recovery line (rc=$RC)"; fi
# M12: spine snapshot — MUST NOT claim STM packet sections (nor retired M4 headings)
for H in '## State now' '## Through-line' '## appendix' \
         '## Convergence' '## Dead-ends' '## Code-state' '## Open-threads' '## Basics'; do
  if grep -q "^$H" "$ART" 2>/dev/null; then bad "T8b artifact must NOT contain packet/legacy heading: $H"; else ok; fi
done
if grep -qiE 'STM packet|compact seed' "$ART" 2>/dev/null \
   && ! grep -qiE 'NOT (an? )?(STM packet|the brief|compact seed)|raw material' "$ART" 2>/dev/null; then
  bad "T8b2 artifact claims STM packet quality"
else ok; fi
if grep -q 'FIXTURE_TOOL_PAYLOAD_XYZ' "$ART" 2>/dev/null; then
  bad "T8c artifact must not carry raw toolUseResult payload"; else ok; fi

# ---- T9: fail-open (M17, spec test 18) — bad transcript, garbage stdin ----
( cd "$REPO" && printf '{"session_id":"%s","transcript_path":"/nope/missing.jsonl","trigger":"auto"}' "$SID" \
  | bash "$CAPTURE" 2>"$WORK/cap9.err" ); RC=$?
if [ "$RC" -eq 0 ] && [ -s "$WORK/cap9.err" ]; then ok; else bad "T9 bad transcript: exit 0 + stderr (rc=$RC)"; fi
if [ "$RC" -eq 2 ]; then bad "T9b MUST NEVER exit 2"; else ok; fi
( cd "$REPO" && printf 'not json at all' | bash "$CAPTURE" 2>/dev/null ); RC=$?
if [ "$RC" -eq 0 ]; then ok; else bad "T9c garbage stdin: exit 0 (rc=$RC)"; fi

# ---- T10: retention N=3, warm STM packet + cache untouched (M15, spec test 16) ----
mkdir -p "$HDIR/cache"
printf 'warm packet sentinel\n' > "$HDIR/${SID}-warm-test.md"
printf '{"leaf_uuid":"u4","packet":"x","path":"/tmp/x.md"}\n' > "$HDIR/cache/${SID}.json"
for i in 1 2 3 4; do touch "$TR"; ( cd "$REPO" && hook_json auto \
  | HANDOFF_PRECOMPACT_MAX_PER_SESSION=3 bash "$CAPTURE" 2>/dev/null ); done
N=$(find "$HDIR" -maxdepth 1 -name "${SID}-precompact-*.md" | wc -l)
if [ "$N" -eq 3 ] && [ -f "$HDIR/${SID}-precompact-005.md" ] \
   && [ ! -f "$HDIR/${SID}-precompact-001.md" ]; then ok
else bad "T10 retention: want newest 3 of 5 (have $N)"; fi
if [ -f "$HDIR/${SID}-warm-test.md" ] && [ -f "$HDIR/cache/${SID}.json" ]; then ok
else bad "T10b prune touched a warm STM packet or the M8 cache"; fi

# ---- T11/T12: surfacing pointer, not dump (M16, spec test 17) ----
MARKER="$HDIR/.rescue-pointer.json"
if [ -f "$MARKER" ]; then ok; else bad "T11 marker missing after capture"; fi
if [ ! -f "$POINTER_HOOK" ]; then
  skip "T11b–T12b (rescue-pointer.sh absent — run init-orchestration /setup)"
else
  PTR_OUT=$( cd "$REPO" && printf '{"hook_event_name":"PostCompact"}' | bash "$POINTER_HOOK" 2>/dev/null )
  if printf '%s' "$PTR_OUT" | grep -q "precompact-005" \
     && printf '%s' "$PTR_OUT" | grep -q "/handoff $SID" && [ -f "$MARKER" ]; then ok
  else bad "T11b PostCompact: pointer line printed, marker kept"; fi
  SS_OUT=$( cd "$REPO" && printf '{"hook_event_name":"SessionStart"}' | bash "$POINTER_HOOK" 2>/dev/null )
  if printf '%s' "$SS_OUT" | grep -q "/handoff $SID" && [ ! -f "$MARKER" ]; then ok
  else bad "T11c SessionStart: pointer printed, marker consumed"; fi
  SS2=$( cd "$REPO" && printf '{"hook_event_name":"SessionStart"}' | bash "$POINTER_HOOK" 2>/dev/null )
  if [ -z "$SS2" ]; then ok; else bad "T11d second SessionStart must print nothing"; fi
  if printf '%s' "$PTR_OUT" | grep -q 'the real bug is in the parser'; then
    bad "T12 surfacing dumped artifact content"; else ok; fi
  if [ "$(printf '%s\n' "$PTR_OUT" | wc -l)" -le 2 ]; then ok; else bad "T12b pointer must be ~1 line"; fi
fi

# ---- T13: shim graceful absence (M18, spec test 19) ----
if [ ! -f "$RESCUE_HOOK" ]; then
  skip "T13 (precompact-rescue.sh absent — run init-orchestration /setup)"
else
  mkdir -p "$WORK/norepo" "$WORK/nohome"
  ( cd "$WORK/norepo" && printf '%s' "$(hook_json)" \
    | HOME="$WORK/nohome" CLAUDE_PROJECT_DIR="$WORK/norepo" bash "$RESCUE_HOOK" 2>"$WORK/shim.err" ); RC=$?
  if [ "$RC" -eq 0 ]; then ok; else bad "T13 shim without plugin must exit 0 (rc=$RC)"; fi
fi

# ---- T14: registration + templates (M13, spec test 14) ----
SETTINGS="$ROOT/.claude/settings.json"
if [ -f "$SETTINGS" ]; then
  if python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); h=d.get("hooks",{}); sys.exit(0 if "PreCompact" in h and "PostCompact" in h and "SessionStart" in h else 1)' "$SETTINGS" 2>/dev/null; then ok
  else bad "T14 settings.json missing PreCompact/PostCompact/SessionStart"; fi
  if python3 - "$SETTINGS" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
cmds = []
for ev in ("PreCompact", "PostCompact", "SessionStart"):
    for grp in d.get("hooks", {}).get(ev, []):
        for h in grp.get("hooks", []):
            cmds.append(h.get("command", ""))
bad = [c for c in cmds if "|" in c or "${CLAUDE_PROJECT_DIR}" not in c]
sys.exit(1 if (bad or not cmds) else 0)
PY
  then ok; else bad "T14b new hook commands: no pipes + CLAUDE_PROJECT_DIR-anchored"; fi
else
  skip "T14 (.claude/settings.json absent on this machine)"
fi
if bash "$ROOT/skills/init-orchestration/check-hook-templates.sh" >/dev/null 2>&1; then ok
else bad "T14c check-hook-templates.sh must pass"; fi

# ---- T15: retention stays numeric across seq 999 → 1000 (W2-31) ----
printf 'old\n' > "$HDIR/${SID}-precompact-999.md"
printf 'old\n' > "$HDIR/${SID}-precompact-1000.md"
touch "$TR"
( cd "$REPO" && hook_json auto | HANDOFF_PRECOMPACT_MAX_PER_SESSION=2 bash "$CAPTURE" 2>/dev/null )
if [ -f "$HDIR/${SID}-precompact-1001.md" ] && [ -f "$HDIR/${SID}-precompact-1000.md" ] \
   && [ ! -f "$HDIR/${SID}-precompact-999.md" ]; then ok
else bad "T15 retention must keep 1001 and 1000, drop 999"; fi

# ---- T16: slow prepare, including a python grandchild, is killed (W2-31) ----
SLOW="$WORK/slow-prepass.sh"
cat > "$SLOW" << EOF
#!/bin/bash
python3 -c 'import time; time.sleep(60)' &
echo \$! > "$WORK/grand.pid"
wait
EOF
chmod +x "$SLOW"
# A timeout that does not signal the child group. The old wrapper uses it
# and leaves the grandchild. _timeout uses setsid and does not call it.
mkdir -p "$WORK/bin"
cat > "$WORK/bin/timeout" << 'EOF'
#!/bin/bash
shift
"$@" &
wait $!
EOF
chmod +x "$WORK/bin/timeout"
: > "$WORK/grand.pid"
T16_START=$(date +%s)
( cd "$REPO" && hook_json manual | PATH="$WORK/bin:$PATH" HANDOFF_PRECOMPACT_TIMEOUT=1 HANDOFF_PRECOMPACT_PREPASS="$SLOW" bash "$CAPTURE" 2>"$WORK/t16.err" )
T16_RC=$?
T16_END=$(date +%s)
GRAND=$(cat "$WORK/grand.pid" 2>/dev/null || true)
if [ "$T16_RC" -eq 0 ] && [ $((T16_END - T16_START)) -lt 15 ]; then ok
else bad "T16 capture must fail-open quickly rc=$T16_RC elapsed=$((T16_END - T16_START))"; fi
if [ -n "$GRAND" ] && ! kill -0 "$GRAND" 2>/dev/null; then ok
else bad "T16 python grandchild still alive pid=${GRAND:-none}"; fi

# ---- T17: settings template sets an explicit PreCompact timeout ----
if grep -q 'precompact-rescue.sh' "$ROOT/skills/init-orchestration/SKILL.md" \
   && grep -q '"timeout": 45' "$ROOT/skills/init-orchestration/SKILL.md"; then ok
else bad "T17 PreCompact settings template missing timeout 45"; fi

echo "---"
echo "precompact tests: $PASS passed, $FAIL failed, $SKIP skipped"
[ "$FAIL" -eq 0 ]
