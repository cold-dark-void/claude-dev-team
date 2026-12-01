#!/usr/bin/env bash
# dsh_normalize.py — v4 session log → Claude-shaped feed.
# Fixtures are built at runtime as raw JSONL and zstd-compressed: the compressed
# blob is the host's real shape, and an inline builder keeps it reviewable
# (a committed .zst is not). Every fixture is synthetic.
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

WORK="$(path_canon "$(mktemp -d "${TMPDIR:-/tmp}/dsh-normalize.XXXXXX")")"
cleanup() { rm -rf "$WORK"; }
trap cleanup EXIT

ADAPTER="$HERE/dsh_normalize.py"
CWD="$WORK/project"
mkdir -p "$CWD"
SID="session-test"

# pack <name> <python-lines-block>   → $WORK/<name>.zst
# The builder writes one JSON record per line, then compresses it the way dsh
# appends frames.
pack() {
  local name="$1" total lines
  python3 -c "$2" > "$WORK/$name.jsonl"
  # Two concatenated frames, the shape dsh appends in: a torn tail is then a
  # complete-frame prefix plus a partial frame, which is what a live session
  # actually looks like to a reader.
  total=$(wc -l < "$WORK/$name.jsonl")
  lines=$(( (total + 1) / 2 ))
  head -n "$lines" "$WORK/$name.jsonl" > "$WORK/$name.p1"
  tail -n "$(( total - lines ))" "$WORK/$name.jsonl" > "$WORK/$name.p2"
  zstd -q -f -o "$WORK/$name.zst" "$WORK/$name.p1"
  zstd -q -f -c "$WORK/$name.p2" >> "$WORK/$name.zst"
  printf '%s' "$WORK/$name.zst"
}

run() { # run <zst> [extra args…] → stdout feed path, stderr captured in $ERRF
  python3 "$ADAPTER" --in "$1" --cwd "$CWD" --session-id "$SID" ${2:+--mode "$2"} \
    --out "$WORK/out.jsonl" 2>"$WORK/err.txt"
}

# ---------------------------------------------------------------------------
# Rich fixture: human turn, injected context, tool call + error result,
# reasoning, a pruned duplicate, a shadowed seq, a compaction summary, cwd move.
# ---------------------------------------------------------------------------
RICH=$(pack rich '
import json
T0 = 1763424000000
def rec(t, seq, data, **kw):
    r = {"type": t, "seq": seq, "time": T0 + seq * 1000, "data": data}
    r.update(kw)
    return json.dumps(r, ensure_ascii=False)
rows = [
  json.dumps({"type": "session", "seq": 0, "time": T0, "data": {}, "cwd": "'"$CWD"'",
              "id": "session-test"}),
  rec("user/message", 1, {"content": [{"type": "text", "text": "real prompt"}],
                          "source": {"kind": "user"}}),
  rec("user/message", 2, {"content": [{"type": "text", "text": "runtime context"}],
                          "source": {"kind": "runtime-context"}}),
  rec("assistant/message", 3, {"message": {"role": "assistant", "content": [
      {"type": "reasoning", "text": "think first"},
      {"type": "text", "text": "I will run it"}]}}),
  rec("tool/call", 4, {"callId": "call-1", "name": "bash",
                       "arguments": json.dumps({"command": "ls -1"})}),
  rec("assistant/message", 5, {"message": {"role": "assistant", "content": [
      {"type": "text", "text": "superseded draft"}],
      "stream": "duplicate of content"}}),
  rec("tool/result", 6, {"message": {"toolCallId": "call-1", "isError": True,
      "content": [{"type": "text", "text": "Permission denied"}]}}),
  rec("assistant/message", 7, {"message": {"role": "assistant", "content": [
      {"type": "text", "text": "final answer"}]}}),
  rec("user/message", 8, {"content": [{"type": "text", "text": "shadowed prompt"}],
                          "source": {"kind": "user"}}),
  rec("compaction/prune", 9, {"shadowedSeqs": [8]}),
  rec("compaction/summary", 10, {"summary": [{"type": "text", "text": "compact summary"}]}),
  rec("working-directory/change", 11, {"cwd": "'"$CWD"'/subdir"}),
  rec("user/message", 12, {"content": [{"type": "text", "text": "after the move"}],
                           "source": {"kind": "user"}}),
  rec("job/settled", 13, {"id": "j1"}),
  # seq 14 supersedes seq 5: in dsh the record CARRYING the replace op is the
  # replacement, and it lands at its own seq position in the surface order.
  rec("assistant/message", 14, {"message": {"role": "assistant", "content": [
      {"type": "text", "text": "corrected draft"}]}},
      surfaceOp={"op": "replace", "startSeq": 5, "endSeq": 5}),
]
print("\n".join(rows))
')

if out=$(run "$RICH" scoring); then
  pass "N1 rich fixture normalizes (scoring)"
else
  bad "N1 rich fixture failed: $(cat "$WORK/err.txt")"
  printf 'N1 abort\n'; exit 1
fi

python3 - "$out" "$CWD" <<'PY' && pass "N2 Claude-shaped line fields (type/uuid/sessionId/cwd/timestamp/message)" || bad "N2 line fields"
import json, re, sys
rows = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
cwd, sub = sys.argv[2], sys.argv[2] + "/subdir"
for i, r in enumerate(rows, 1):
    assert r["type"] in ("user", "assistant"), r["type"]
    assert r["uuid"] == "session-test-L%d" % i, r["uuid"]
    assert r["sessionId"] == "session-test"
    assert r["cwd"] in (cwd, sub), r["cwd"]
    # ISO-8601 with ms, UTC: what assemble.py sorts on. Shape, not a year.
    assert re.match(r"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$", r["timestamp"]), r["timestamp"]
    assert isinstance(r["message"]["content"], list) and r["message"]["content"]
    assert r["message"]["role"] == r["type"]
print("ok")
PY

python3 - "$out" <<'PY' && pass "N3 tool/call → assistant tool_use with double-decoded input" || bad "N3 tool_use shape"
import json, sys
rows = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
uses = [b for r in rows for b in r["message"]["content"] if b["type"] == "tool_use"]
assert len(uses) == 1, uses
u = uses[0]
assert u["name"] == "bash" and u["id"] == "call-1", u
assert u["input"] == {"command": "ls -1"}, u["input"]
assert all(r["type"] == "assistant" for r in rows if any(b["type"] == "tool_use" for b in r["message"]["content"]))
print("ok")
PY

python3 - "$out" <<'PY' && pass "N4 tool/result → user tool_result; is_error from the record, not the text" || bad "N4 tool_result shape"
import json, sys
rows = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
res = [b for r in rows for b in r["message"]["content"] if b["type"] == "tool_result"]
assert len(res) == 1, res
assert res[0]["is_error"] is True and res[0]["tool_use_id"] == "call-1", res[0]
assert res[0]["content"] == "Permission denied"
assert all(r["type"] == "user" for r in rows if any(b["type"] == "tool_result" for b in r["message"]["content"]))
print("ok")
PY

python3 - "$out" <<'PY' && pass "N5 injected context is an isMeta user line; a human prompt is not" || bad "N5 isMeta split"
import json, sys
rows = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
meta = [r for r in rows if r.get("isMeta")]
texts = [b["text"] for r in meta for b in r["message"]["content"] if b["type"] == "text"]
assert "runtime context" in texts and "compact summary" in texts, texts
assert all(r["type"] == "user" for r in meta)
humans = [b["text"] for r in rows if not r.get("isMeta") and r["type"] == "user"
          for b in r["message"]["content"] if b["type"] == "text"]
assert "real prompt" in humans and "after the move" in humans, humans
assert "runtime context" not in humans
print("ok")
PY

python3 - "$out" <<'PY' && pass "N6 surfaceOp replace prunes the superseded line; compaction/prune drops shadowedSeqs" || bad "N6 linearization"
import json, sys
rows = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
all_text = [b.get("text", "") for r in rows for b in r["message"]["content"]]
assert "superseded draft" not in all_text, all_text
assert "corrected draft" in all_text, all_text
assert "shadowed prompt" not in all_text, all_text
assert "final answer" in all_text and "real prompt" in all_text
print("ok")
PY

python3 - "$out" <<'PY' && pass "N7 reasoning → thinking block; job/* and bookkeeping skipped" || bad "N7 reasoning/skip"
import json, sys
rows = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
kinds = {b["type"] for r in rows for b in r["message"]["content"]}
assert "thinking" in kinds, kinds
assert "reasoning" not in kinds
assert not any("job" in k for k in kinds), kinds
print("ok")
PY

python3 - "$out" "$CWD" <<'PY' && pass "N8 working-directory/change replays into per-line cwd" || bad "N8 cwd replay"
import json, sys
rows = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
sub = sys.argv[2] + "/subdir"
seq = [r["cwd"] for r in rows]
assert sub in seq, seq
assert seq.index(sub) > seq.index(sys.argv[2]), "move must apply forward, not rewrite history"
assert all(c == sub for c in seq[seq.index(sub):]), "cwd stays moved"
print("ok")
PY

if out=$(run "$RICH" handoff); then
  python3 - "$out" <<'PY' && pass "N9 handoff mode drops tool_result (CDT-92 spine parity)" || bad "N9 handoff filter"
import json, sys
rows = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
assert not [b for r in rows for b in r["message"]["content"] if b["type"] == "tool_result"]
assert [b for r in rows for b in r["message"]["content"] if b["type"] == "tool_use"], "spine keeps tool_use"
print("ok")
PY
else
  bad "N9 handoff run failed: $(cat "$WORK/err.txt")"
fi

# ---------------------------------------------------------------------------
# Floor: injected context is not a human turn.
# ---------------------------------------------------------------------------
META_ONLY=$(pack meta_only '
import json
print(json.dumps({"type": "session", "seq": 0, "time": 1763424000000, "data": {}, "cwd": "'"$CWD"'"}))
print(json.dumps({"type": "user/message", "seq": 1, "time": 1763424001000, "data": {
    "content": [{"type": "text", "text": "context only"}], "source": {"kind": "runtime-context"}}}))
print(json.dumps({"type": "assistant/message", "seq": 2, "time": 1763424002000, "data": {
    "message": {"role": "assistant", "content": [{"type": "text", "text": "reply"}]}}}))
')
if run "$META_ONLY" handoff >"$WORK/rc.txt" 2>"$WORK/err.txt"; then
  bad "N10 injected-only session must not satisfy the handoff floor"
else
  # Needle follows the shipped dsh_normalize.py floor message ("need ≥1
  # user and ≥1 assistant after filter (got user=N assistant=N)"): match
  # ASCII-only fragments so the check is locale-independent (a C-locale grep
  # treats `.` as one byte and cannot match the multibyte ≥).
  if grep -q "need" "$WORK/err.txt" \
    && grep -q "user and" "$WORK/err.txt" \
    && grep -q "user=0 assistant=1)" "$WORK/err.txt"; then
    pass "N10 injected context never satisfies the ≥1 human user floor"
  else
    bad "N10 wrong floor message: $(cat "$WORK/err.txt")"
  fi
fi

if python3 "$ADAPTER" --in "$META_ONLY" --cwd "$CWD" --session-id "$SID" --mode scoring \
     --out "$WORK/out2.jsonl" >/dev/null 2>&1; then
  pass "N11 scoring accepts the same session (mode floor is handoff-only)"
else
  bad "N11 scoring must accept a meta-only session"
fi

# ---------------------------------------------------------------------------
# Newer-harness guard and tail damage.
# ---------------------------------------------------------------------------
FUTURE=$(pack future '
import json
print(json.dumps({"type": "session", "seq": 0, "time": 1763424000000, "data": {}, "cwd": "'"$CWD"'"}))
print(json.dumps({"type": "user/message", "seq": 1, "time": 1763424001000, "data": {
    "content": [{"type": "text", "text": "hi"}], "source": {"kind": "user"}}}))
print(json.dumps({"type": "assistant/message", "seq": 2, "time": 1763424002000, "data": {
    "message": {"role": "assistant", "content": [{"type": "text", "text": "yo"}]}}}))
print(json.dumps({"type": "quantum/leap", "seq": 3, "time": 1763424003000, "data": {"x": 1}}))
')
if python3 "$ADAPTER" --in "$FUTURE" --cwd "$CWD" --session-id "$SID" --out "$WORK/o.jsonl" \
     >"$WORK/out.txt" 2>"$WORK/err.txt"; then
  bad "N12 unknown record type must be refused"
else
  if grep -q "quantum/leap" "$WORK/err.txt" && grep -q "newer than this reader" "$WORK/err.txt"; then
    pass "N12 unknown non-ignorable record type refuses the log (names the type)"
  else
    bad "N12 refusal message wrong: $(cat "$WORK/err.txt")"
  fi
fi

IGNORABLE=$(pack ignorable '
import json
print(json.dumps({"type": "session", "seq": 0, "time": 1763424000000, "data": {}, "cwd": "'"$CWD"'"}))
print(json.dumps({"type": "user/message", "seq": 1, "time": 1763424001000, "data": {
    "content": [{"type": "text", "text": "hi"}], "source": {"kind": "user"}}}))
print(json.dumps({"type": "assistant/message", "seq": 2, "time": 1763424002000, "data": {
    "message": {"role": "assistant", "content": [{"type": "text", "text": "yo"}]}}}))
print(json.dumps({"type": "quantum/leap", "seq": 3, "time": 1763424003000, "ignorable": True,
                  "data": {"x": 1}}))
')
if python3 "$ADAPTER" --in "$IGNORABLE" --cwd "$CWD" --session-id "$SID" --out "$WORK/o.jsonl" \
     >/dev/null 2>&1; then
  pass "N13 an unknown record marked ignorable is skipped, not fatal"
else
  bad "N13 ignorable record must be skipped"
fi

# A single frame truncated mid-frame decodes to NOTHING, which is not the live
# shape. Cut inside the second frame so frame one must survive.
python3 - "$RICH" "$WORK/torn.zst" <<'PY'
import sys
data = open(sys.argv[1], "rb").read()
cut = data.find(b"\x28\xb5\x2f\xfd", 4)
assert cut > 0, "expected a multi-frame fixture"
cut += (len(data) - cut) * 2 // 3
open(sys.argv[2], "wb").write(data[:cut])
PY
if python3 "$ADAPTER" --in "$WORK/torn.zst" --cwd "$CWD" --session-id "$SID" --mode scoring \
     --out "$WORK/torn.jsonl" >/dev/null 2>"$WORK/err.txt"; then
  if grep -qi "tail-damaged" "$WORK/err.txt" && grep -q "real prompt" "$WORK/torn.jsonl"; then
    pass "N14 torn tail (live session mid-write) keeps the readable prefix and says so"
  else
    bad "N14 torn tail: no warning or no prefix (err: $(cat "$WORK/err.txt"))"
  fi
else
  bad "N14 torn tail must normalize the prefix, rc was non-zero: $(cat "$WORK/err.txt")"
fi

# ---------------------------------------------------------------------------
# Gate compatibility: the feed is consumable by the seam's own primitives.
# ---------------------------------------------------------------------------
run "$RICH" scoring >/dev/null
python3 - "$WORK/out.jsonl" "$HERE" <<'PY' && pass "N15 parselib primitives read the feed (gate-compatible)" || bad "N15 parselib round-trip"
import sys
sys.path.insert(0, sys.argv[2])
import parselib
rows = [parselib.parse_line(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
assert all(rows), "unparsable line"
assert parselib.msg_text(rows[0]["message"]["content"]) == "real prompt"
assert any(parselib.is_meta(r) for r in rows)
wrapped = [r for r in rows if parselib.is_tool_result(r)]
assert wrapped, "no tool_result line"
blocks = [b for b in wrapped[0]["message"]["content"] if b["type"] == "tool_result"]
assert blocks[0].get("is_error") is True, blocks[0]
stamps = [r["timestamp"] for r in rows]
assert stamps == sorted(stamps), "feed must be chronological for assemble.py"
print("ok")
PY

# Argument plumbing.
if python3 "$ADAPTER" --in "$RICH" --cwd "" --session-id "$SID" >/dev/null 2>&1; then
  bad "N16 empty --cwd must be refused"
else
  pass "N16 empty --cwd refused"
fi
if python3 "$ADAPTER" --in "$RICH" --cwd "$CWD" --session-id "" >/dev/null 2>&1; then
  bad "N17 empty --session-id must be refused"
else
  pass "N17 empty --session-id refused"
fi
if python3 "$ADAPTER" --in "$RICH" --cwd "$CWD" --session-id "$SID" --mode bogus >/dev/null 2>&1; then
  bad "N18 unknown --mode must be refused"
else
  pass "N18 unknown --mode refused"
fi
if python3 "$ADAPTER" --in "$WORK/nonexistent.zst" --cwd "$CWD" --session-id "$SID" >/dev/null 2>&1; then
  bad "N19 missing source must be refused"
else
  pass "N19 missing source refused (no silent empty feed)"
fi
if out=$(python3 "$ADAPTER" --in "$RICH" --cwd "$CWD" --session-id "$SID" 2>/dev/null) && [ -s "$out" ]; then
  pass "N20 default output lands under TMPDIR with the dsh-norm prefix"
  case "$out" in *dsh-norm-session-test*) pass "N21 default name is session-scoped";; *) bad "N21 default name: $out";; esac
  rm -f "$out"
else
  bad "N20 default TMPDIR output"
fi

printf '\n%d passed, %d failed\n' "$PASS" "$FAIL"
[ "$FAIL" -eq 0 ]
