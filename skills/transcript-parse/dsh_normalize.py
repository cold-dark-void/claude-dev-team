#!/usr/bin/env python3
"""dsh session.v4.jsonl.zstd → Claude-shaped JSONL (dsh host adapter).

DeepSeek Harness (dsh) persists one session as a concatenation of zstd frames:

    ${DSH_HOME:-~/.dsh}/sessions/<projectKey(cwd)>/<encodeSegment(id)>/session.v4.jsonl.zstd

Records are `{type, seq, time, data, surfaceOp?}` with `time` in epoch
**milliseconds** and no parent/leaf chain. Order comes from `seq`; a record
with `surfaceOp: {op:"replace", startSeq, endSeq}` supersedes the seq range it
names (tool-output prunes, compaction checkpoints), and `compaction/prune`
retires `shadowedSeqs`. Linearizing those two rules is what turns the raw log
into the history the model actually had.

Scoring mode (default): preserve tool_result as user-wrapped blocks; is_error
from the record's own `isError` field — never from result text (the Grok
`exit: N` rule is Grok-specific, SPEC-012 § S2).
Handoff mode: skip tool_result (CDT-92 spine parity).

  python3 dsh_normalize.py \\
    --in <session.v4.jsonl.zstd> \\
    --out <claude-shaped.jsonl> \\
    --cwd <abs-project-dir> \\
    --session-id <id> \\
    [--mode scoring|handoff]

Importable:
  normalize_to_file(source_path, *, cwd, session_id, mode="scoring", out_path=None) -> abs_path

Read-only against the session store: this module never writes to, truncates, or
repairs a `.zstd` log. A torn tail on a live session is expected — zstd emits
every complete frame and stops, so the prefix is kept and the event is noted.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
import tempfile
from datetime import datetime, timezone
from typing import Any, Dict, List, Optional, Sequence, Tuple

MODES = ("scoring", "handoff")

GENERATION = "session.v4.jsonl.zstd"

# Authoritative vocabulary: dsh-session/lib/types/known-event-types.js.
# A record type outside this set without `ignorable` means the writer is newer
# than this reader; refuse rather than silently drop structure.
KNOWN_TYPES = frozenset({
    "agent/inbox/spliced", "agent-preset/selected", "approval/asked",
    "approval/decided", "approval/policy", "assistant/attempt",
    "assistant/message", "command/done", "command/run", "compaction/end",
    "compaction/prune", "compaction/start", "compaction/summary",
    "deliverables/presented", "developer/message", "feedback/message-delete",
    "feedback/message-put", "feedback/record", "goal/change", "hook/invoked",
    "hook/result", "image/offload", "job/registered", "job/settled",
    "llm/retry", "llm/retry-started", "model/selection", "permission/preset",
    "plan/mode", "request/context", "request/header", "sandbox/mode",
    "schedule/change", "session", "session/end-seed", "session/title",
    "session/title-llm-request", "step/end", "step/start", "subagent/catalog",
    "subagent/descriptor", "subagent/model-selection-policy", "system/message",
    "team/member", "team/message/delivered", "team/message/queued",
    "team/task", "todo/write", "tool/call", "tool/ptc-dispatch",
    "tool/ptc-dispatch-start", "tool/result", "tool-workflow/agent-end",
    "tool-workflow/agent-start", "tool-workflow/run-end",
    "tool-workflow/run-start", "turn/end", "turn/start", "user/message",
    "web/deepseek-search-llm-request", "working-directory/change",
    "workspace/changes",
})

# user/message records whose source.kind is not a human prompt. On dsh, every
# machine-injected prompt arrives as `user`; the typed source is the only way
# to tell them apart, and a downstream consumer must not read them as human.
INJECTED_SOURCE_KINDS = frozenset({
    "agent-instructions", "agent-message", "compact-checkpoint",
    "runtime-context", "skill-catalog", "subagent-settled", "time-context",
    "tool-jobs", "working-directory",
})

# Host prompt / bookkeeping: not session spine. Grok parity drops `system`
# (grok_normalize SKIP_ALWAYS); job/* and approval/* are ~21% of a real log.
SKIP_TYPES = frozenset({
    "agent/inbox/spliced", "agent-preset/selected", "approval/asked",
    "approval/decided", "approval/policy", "assistant/attempt", "command/done",
    "command/run", "compaction/end", "compaction/prune", "compaction/start",
    "deliverables/presented", "developer/message", "feedback/message-delete",
    "feedback/message-put", "feedback/record", "goal/change", "hook/invoked",
    "hook/result", "image/offload", "job/registered", "job/settled",
    "llm/retry", "llm/retry-started", "model/selection", "permission/preset",
    "plan/mode", "request/context", "request/header", "sandbox/mode",
    "schedule/change", "session", "session/end-seed", "session/title",
    "session/title-llm-request", "step/end", "step/start", "subagent/catalog",
    "subagent/descriptor", "subagent/model-selection-policy", "system/message",
    "team/member", "team/message/delivered", "team/message/queued",
    "team/task", "todo/write", "tool/ptc-dispatch", "tool/ptc-dispatch-start",
    "tool-workflow/agent-end", "tool-workflow/agent-start",
    "tool-workflow/run-end", "tool-workflow/run-start", "turn/end",
    "turn/start", "web/deepseek-search-llm-request", "workspace/changes",
})

# zstd's own signature for a torn tail; expected on a session being written.
_TAIL_DAMAGE = ("premature end", "unexpected end of file", "Read error (39)")

_UUID_SAFE = re.compile(r"[^A-Za-z0-9._-]+")


def _warn(msg: str) -> None:
    sys.stderr.write(f"dsh_normalize: {msg}\n")


def sanitize_session_id(session_id: str) -> str:
    s = (session_id or "").strip()
    if not s:
        raise ValueError("session_id is required and must be non-empty")
    safe = _UUID_SAFE.sub("-", s)
    while ".." in safe:
        safe = safe.replace("..", "-")
    safe = safe.strip("-._")
    if not safe:
        raise ValueError(
            f"session_id yields empty uuid prefix after sanitize: {session_id!r}"
        )
    return safe


def make_uuid(session_safe: str, line_no: int) -> str:
    """Deterministic stable uuid: <session>-L<n> (1-based emit index)."""
    return f"{session_safe}-L{line_no}"


def synthetic_timestamp(emit_index: int) -> str:
    """Order-preserving ISO-8601 for records that carry no `time`."""
    sec = max(0, emit_index - 1)
    h, rem = divmod(sec, 3600)
    m, s = divmod(rem, 60)
    day = 1 + h // 24
    h = h % 24
    return f"2026-01-{day:02d}T{h:02d}:{m:02d}:{s:02d}Z"


def iso_from_epoch_ms(raw: Any) -> str:
    """Epoch ms (dsh `time`) → ISO-8601 Z. Empty on anything unusable."""
    if isinstance(raw, bool) or not isinstance(raw, (int, float)):
        return ""
    if raw <= 0:
        return ""
    try:
        stamp = datetime.fromtimestamp(raw / 1000.0, tz=timezone.utc)
    except (OverflowError, OSError, ValueError):
        return ""
    return stamp.strftime("%Y-%m-%dT%H:%M:%S.") + f"{int(raw % 1000):03d}Z"


def _zstd_command(path: str) -> List[str]:
    for candidate in ("zstd", "zstdcat"):
        probe = subprocess.run(
            ["sh", "-c", f"command -v {candidate}"],
            capture_output=True, text=True,
        )
        if probe.stdout.strip():
            return [candidate, "-dc", path] if candidate == "zstd" else [candidate, path]
    raise ValueError("zstd not found on PATH; required to read a dsh session log")


def decode_lines(source_path: str) -> Tuple[List[str], bool]:
    """Decompressed lines, plus True when the tail was damaged mid-write."""
    proc = subprocess.run(_zstd_command(source_path), capture_output=True)
    tail_damaged = False
    if proc.returncode != 0:
        err = proc.stderr.decode("utf-8", "replace")
        if not any(marker in err for marker in _TAIL_DAMAGE):
            raise ValueError(f"zstd failed on {source_path}: {err.strip()[:200]}")
        tail_damaged = True
    text = proc.stdout.decode("utf-8", "replace")
    return [line for line in text.split("\n") if line.strip()], tail_damaged


def read_records(source_path: str) -> Tuple[Dict[str, Any], List[Dict[str, Any]], bool]:
    """(header, records, tail_damaged). The header is the `type:"session"` line."""
    lines, tail_damaged = decode_lines(source_path)
    header: Dict[str, Any] = {}
    records: List[Dict[str, Any]] = []
    for index, line in enumerate(lines):
        try:
            obj = json.loads(line)
        except ValueError:
            continue  # frames are record-aligned; belt-and-braces
        if not isinstance(obj, dict) or not isinstance(obj.get("type"), str):
            continue
        if index == 0 and obj["type"] == "session":
            header = obj
            continue
        kind = obj["type"]
        if kind not in KNOWN_TYPES and not obj.get("ignorable"):
            raise ValueError(
                f"unrecognized record type {kind!r} without `ignorable` in "
                f"{source_path}: the log is newer than this reader"
            )
        records.append(obj)
    return header, records, tail_damaged


def linearize(records: Sequence[Dict[str, Any]]) -> List[Dict[str, Any]]:
    """Apply surfaceOp over seq order: the post-prune, post-compaction history."""
    shadowed = set()
    for record in records:
        if record.get("type") == "compaction/prune":
            data = record.get("data")
            if isinstance(data, dict):
                for seq in data.get("shadowedSeqs") or []:
                    if isinstance(seq, int):
                        shadowed.add(seq)

    live: Dict[int, Dict[str, Any]] = {}
    order: List[int] = []
    for record in records:
        seq = record.get("seq")
        if not isinstance(seq, int) or seq in shadowed:
            continue
        op = record.get("surfaceOp")
        if (
            isinstance(op, dict)
            and op.get("op") == "replace"
            and isinstance(op.get("startSeq"), int)
            and isinstance(op.get("endSeq"), int)
        ):
            start, end = op["startSeq"], op["endSeq"]
            order = [s for s in order if not (start <= s <= end)]
        if seq not in live:
            order.append(seq)
        live[seq] = record
    return [live[seq] for seq in sorted(order)]


def _text_blocks(content: Any) -> List[Dict[str, Any]]:
    blocks: List[Dict[str, Any]] = []
    if not isinstance(content, list):
        return blocks
    for item in content:
        if isinstance(item, dict) and item.get("type") == "text":
            text = item.get("text")
            if isinstance(text, str) and text:
                blocks.append({"type": "text", "text": text})
    return blocks


def _blocks_of_type(content: Any, block_type: str) -> List[Dict[str, Any]]:
    blocks: List[Dict[str, Any]] = []
    if not isinstance(content, list):
        return blocks
    for item in content:
        if isinstance(item, dict) and item.get("type") == block_type:
            text = item.get("text")
            if isinstance(text, str) and text:
                blocks.append({"type": block_type, "text": text})
    return blocks


def _thinking_blocks(content: Any) -> List[Dict[str, Any]]:
    """dsh `reasoning` → Claude `thinking` block, text under `thinking`.

    parselib.msg_text keeps thinking blocks for dead-ends extraction; gate.sh
    drops them at its own call site, so keeping them here costs the gate nothing
    and gives /handoff the rejected hypotheses.
    """
    return [{"type": "thinking", "thinking": b["text"]}
            for b in _blocks_of_type(content, "reasoning")]


def parse_tool_arguments(raw: Any) -> Dict[str, Any]:
    """dsh `tool/call.data.arguments` is a JSON **string**; input is an object."""
    if isinstance(raw, dict):
        return raw
    if isinstance(raw, str) and raw.strip():
        try:
            parsed = json.loads(raw)
        except ValueError:
            return {"raw": raw}
        if isinstance(parsed, dict):
            return parsed
        return {"value": parsed}
    return {}


def _base_line(
    *,
    typ: str,
    session_safe: str,
    cwd: str,
    emit_index: int,
    timestamp: str,
    content_blocks: List[Dict[str, Any]],
    is_meta: bool = False,
) -> Dict[str, Any]:
    line: Dict[str, Any] = {
        "type": typ,
        "uuid": make_uuid(session_safe, emit_index),
        "sessionId": session_safe,
        "cwd": cwd,
        "timestamp": timestamp,
        "message": {"role": typ, "content": content_blocks},
    }
    if is_meta:
        line["isMeta"] = True
    return line


def convert_record(
    record: Dict[str, Any],
    *,
    session_safe: str,
    cwd: str,
    emit_start: int,
    mode: str,
) -> Tuple[List[Dict[str, Any]], int, int]:
    """One v4 record → Claude-shaped lines, plus (n_user, n_assistant).

    `n_user` counts human prompts only: injected context is emitted as an
    `isMeta` user line (Claude parity) and never counts as human speech.
    """
    kind = record.get("type")
    data = record.get("data")
    if not isinstance(data, dict):
        data = {}
    stamp = iso_from_epoch_ms(record.get("time"))
    lines: List[Dict[str, Any]] = []
    n_user = 0
    n_assistant = 0
    state = {"index": emit_start}

    def emit(typ: str, blocks: List[Dict[str, Any]], *, is_meta: bool = False) -> None:
        if not blocks:
            return
        lines.append(_base_line(
            typ=typ,
            session_safe=session_safe,
            cwd=cwd,
            emit_index=state["index"],
            timestamp=stamp,
            content_blocks=blocks,
            is_meta=is_meta,
        ))
        state["index"] += 1

    if kind == "user/message":
        source = data.get("source")
        source_kind = source.get("kind") if isinstance(source, dict) else ""
        blocks = _text_blocks(data.get("content"))
        is_meta = source_kind in INJECTED_SOURCE_KINDS
        emit("user", blocks, is_meta=is_meta)
        if blocks and not is_meta:
            n_user += 1
    elif kind == "assistant/message":
        message = data.get("message")
        content = message.get("content") if isinstance(message, dict) else None
        blocks = _text_blocks(content) + _thinking_blocks(content)
        emit("assistant", blocks)
        if _blocks_of_type(content, "text"):
            n_assistant += 1
    elif kind == "tool/call":
        name = data.get("name")
        call_id = data.get("callId")
        blocks = [{
            "type": "tool_use",
            "id": (call_id if isinstance(call_id, str) and call_id
                   else f"toolu-adapt-{state['index']}"),
            "name": name if isinstance(name, str) and name else "unknown",
            "input": parse_tool_arguments(data.get("arguments")),
        }]
        emit("assistant", blocks)
        n_assistant += 1
    elif kind == "tool/result":
        if mode == "handoff":
            return [], 0, 0
        message = data.get("message")
        if not isinstance(message, dict):
            return [], 0, 0
        tool_use_id = message.get("toolCallId")
        text = "\n".join(b["text"] for b in _text_blocks(message.get("content")))
        blocks = [{
            "type": "tool_result",
            "tool_use_id": (tool_use_id if isinstance(tool_use_id, str) and tool_use_id
                            else f"toolu-adapt-{state['index']}"),
            "is_error": bool(message.get("isError")),
            "content": text,
        }]
        emit("user", blocks)
    elif kind == "compaction/summary":
        emit("user", _text_blocks(data.get("summary")), is_meta=True)
    return lines, n_user, n_assistant


def convert_stream(
    source_path: str,
    *,
    session_safe: str,
    cwd: str,
    mode: str,
) -> Tuple[List[Dict[str, Any]], int, int, int, bool]:
    """Full log → (emitted, n_user, n_assistant, n_skipped, tail_damaged)."""
    header, records, tail_damaged = read_records(source_path)
    cwd_state = cwd
    header_cwd = header.get("cwd")
    if isinstance(header_cwd, str) and header_cwd:
        cwd_state = header_cwd

    emitted: List[Dict[str, Any]] = []
    n_user = 0
    n_assistant = 0
    n_skipped = 0
    index = 1
    last_ts = ""
    for record in linearize(records):
        kind = record.get("type")
        if kind == "working-directory/change":
            data = record.get("data")
            if isinstance(data, dict) and isinstance(data.get("cwd"), str) and data["cwd"]:
                cwd_state = data["cwd"]
            n_skipped += 1
            continue
        if kind in SKIP_TYPES:
            n_skipped += 1
            continue
        lines, line_user, line_assistant = convert_record(
            record,
            session_safe=session_safe,
            cwd=cwd_state,
            emit_start=index,
            mode=mode,
        )
        if not lines:
            n_skipped += 1
            continue
        # Order-preserving clamp: a record with no usable `time` never sorts
        # before an earlier real timestamp (consumers sort by timestamp).
        for line in lines:
            if not line["timestamp"] or (last_ts and line["timestamp"] < last_ts):
                line["timestamp"] = last_ts or synthetic_timestamp(index)
            last_ts = line["timestamp"]
            emitted.append(line)
        index += len(lines)
        n_user += line_user
        n_assistant += line_assistant
    return emitted, n_user, n_assistant, n_skipped, tail_damaged


def write_jsonl(path: str, rows: List[Dict[str, Any]]) -> None:
    with open(path, "w", encoding="utf-8") as out:
        for obj in rows:
            out.write(json.dumps(obj, ensure_ascii=False, separators=(",", ":")) + "\n")


def normalize_to_file(
    source_path: str,
    *,
    cwd: str,
    session_id: str,
    mode: str = "scoring",
    out_path: Optional[str] = None,
) -> str:
    """Normalize a dsh v4 log to Claude-shaped JSONL; return the absolute path.

    When out_path is None, write under TMPDIR (or system temp) with a unique name.
    """
    m = (mode or "scoring").strip().lower()
    if m not in MODES:
        raise ValueError(f"unknown mode {mode!r}; expected one of {', '.join(MODES)}")

    cwd_s = (cwd or "").strip()
    if not cwd_s:
        raise ValueError("cwd is required and must be non-empty")

    session_safe = sanitize_session_id(session_id)

    src = os.path.abspath(os.path.expanduser(source_path))
    if not os.path.isfile(src):
        raise ValueError(f"source not found: {src}")

    emitted, n_user, n_assistant, _n_skipped, tail_damaged = convert_stream(
        src, session_safe=session_safe, cwd=cwd_s, mode=m,
    )
    if tail_damaged:
        _warn(f"tail-damaged source, kept the complete-frame prefix: {src}")

    # Handoff parity: require ≥1 user and ≥1 assistant after filter (CDT-92).
    if m == "handoff" and (n_user < 1 or n_assistant < 1):
        raise ValueError(
            f"need ≥1 user and ≥1 assistant after filter "
            f"(got user={n_user} assistant={n_assistant})"
        )

    if out_path:
        dest = os.path.abspath(os.path.expanduser(out_path))
    else:
        tmp_dir = os.environ.get("TMPDIR") or tempfile.gettempdir()
        try:
            os.makedirs(tmp_dir, exist_ok=True)
        except OSError:
            pass
        fd, dest = tempfile.mkstemp(
            prefix=f"dsh-norm-{session_safe}-",
            suffix=".jsonl",
            dir=tmp_dir,
        )
        os.close(fd)

    try:
        write_jsonl(dest, emitted)
    except OSError as e:
        raise ValueError(f"cannot write output {dest}: {e}") from e

    return dest


def parse_args(argv: Optional[List[str]] = None) -> argparse.Namespace:
    p = argparse.ArgumentParser(
        prog="dsh_normalize.py",
        description="Normalize a dsh session.v4.jsonl.zstd to Claude-shaped JSONL.",
    )
    p.add_argument("--in", dest="infile", required=True, help="dsh v4 session log")
    p.add_argument(
        "--out",
        dest="outfile",
        default=None,
        help="Output path (default: unique file under TMPDIR)",
    )
    p.add_argument("--cwd", required=True, help="Project cwd injected on every line")
    p.add_argument(
        "--session-id",
        dest="session_id",
        required=True,
        help="Session id used for uuid/sessionId fields",
    )
    p.add_argument(
        "--mode",
        default="scoring",
        choices=list(MODES),
        help="scoring (keep tool_result) or handoff (skip tool_result)",
    )
    return p.parse_args(argv)


def main(argv: Optional[List[str]] = None) -> int:
    args = parse_args(argv)
    try:
        dest = normalize_to_file(
            args.infile,
            cwd=args.cwd,
            session_id=args.session_id,
            mode=args.mode,
            out_path=args.outfile,
        )
    except (ValueError, OSError) as e:
        _warn(str(e))
        return 1
    sys.stdout.write(dest + "\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
