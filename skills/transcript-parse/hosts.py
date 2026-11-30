#!/usr/bin/env python3
"""Host adapter registry for multi-host transcript locate + normalize (CDT-156).

Importable contract (SPEC-012 multi-host adapters; transcript-parse boundary):

  HOSTS = ("claude", "grok")
  locate(host, session_id|None, cwd, *, sessions_dir=None) -> abs_source_path|None
  normalize(host, source_path, *, cwd, session_id, mode="scoring"|"handoff") -> abs_feed_path

Claude (this task):
  locate  — wrap assemble.locate(uuid) when session_id set; else newest-mtime
            *.jsonl under ~/.claude/projects/<dash-encoded-cwd>/
  normalize — identity (return source_path); score-compatible, no rewrite

Grok:
  locate  — cwd-bucket under GROK_SESSIONS_DIR (urlencode cwd, else .cwd); by-id or newest
  normalize — grok_normalize.normalize_to_file (scoring keeps tool_result)

CLI (shell callers in retro.md):
  python3 hosts.py locate  --host claude|grok [--session-id SID] --cwd DIR
                           [--sessions-dir DIR]
  python3 hosts.py normalize --host claude|grok --source PATH --cwd DIR
                             --session-id SID [--mode scoring|handoff]
"""

from __future__ import annotations

import argparse
import os
import re
import sys
import urllib.parse
from typing import Callable, Optional

# Same directory as assemble.py / parselib.py — import sibling without package.
_HERE = os.path.dirname(os.path.abspath(__file__))
if _HERE not in sys.path:
    sys.path.insert(0, _HERE)

import assemble  # noqa: E402  — sibling module, not a package
import dsh_normalize  # noqa: E402  — sibling module (dsh host)
import grok_normalize  # noqa: E402  — sibling module (CDT-156 T3)

HOSTS = ("claude", "grok", "dsh")
MODES = ("scoring", "handoff")

# Default Claude projects root (overridable via locate sessions_dir=).
DEFAULT_CLAUDE_PROJECTS_DIR = assemble.PROJECTS_DIR

# Default Grok sessions root when GROK_SESSIONS_DIR unset (resolved at call time).
DEFAULT_GROK_SESSIONS_DIR = os.path.expanduser("~/.grok/sessions")
CHAT_HISTORY_BASENAME = "chat_history.jsonl"

# Default dsh session root when DSH_SESSIONS_DIR / DSH_HOME are unset.
DEFAULT_DSH_SESSIONS_DIR = os.path.expanduser("~/.dsh/sessions")
DSH_GENERATION_BASENAME = dsh_normalize.GENERATION


def _warn(msg: str) -> None:
    sys.stderr.write("transcript-parse hosts: " + msg + "\n")


def _require_host(host: str) -> str:
    h = (host or "").strip().lower()
    if h not in HOSTS:
        raise ValueError(
            f"unknown host {host!r}; expected one of {', '.join(HOSTS)}"
        )
    return h


def _require_mode(mode: str) -> str:
    m = (mode or "scoring").strip().lower()
    if m not in MODES:
        raise ValueError(
            f"unknown mode {mode!r}; expected one of {', '.join(MODES)}"
        )
    return m


def dash_encode_cwd(cwd: str) -> str:
    """Claude project-dir encoding: every non-[A-Za-z0-9] becomes '-'."""
    abs_cwd = os.path.abspath(os.path.expanduser(cwd or "."))
    return re.sub(r"[^A-Za-z0-9]", "-", abs_cwd)


def urlencode_cwd(cwd: str) -> str:
    """Grok session-bucket encoding: urllib.parse.quote(abs_cwd, safe='').

    Matches discover-warm / live layout: slashes become %2F (CDT-92).
    """
    abs_cwd = os.path.abspath(os.path.expanduser(cwd or "."))
    return urllib.parse.quote(abs_cwd, safe="")


def claude_project_dir(cwd: str, *, projects_dir: Optional[str] = None) -> str:
    root = projects_dir or DEFAULT_CLAUDE_PROJECTS_DIR
    return os.path.join(root, dash_encode_cwd(cwd))


def grok_sessions_root(*, sessions_dir: Optional[str] = None) -> str:
    """Resolve Grok sessions root: sessions_dir= > GROK_SESSIONS_DIR > default."""
    if sessions_dir is not None:
        return os.path.abspath(os.path.expanduser(sessions_dir))
    env = os.environ.get("GROK_SESSIONS_DIR")
    if env:
        return os.path.abspath(os.path.expanduser(env))
    return os.path.abspath(DEFAULT_GROK_SESSIONS_DIR)


def _cwd_marker_text(path: str) -> Optional[str]:
    """Read a Grok bucket-root `.cwd` marker as UTF-8.

    Strip one trailing LF, CR, or CRLF. No other trim.
    Missing or unreadable → None.
    """
    try:
        with open(path, encoding="utf-8") as f:
            text = f.read()
    except (OSError, UnicodeDecodeError):
        return None
    if text.endswith("\r\n"):
        return text[:-2]
    if text.endswith("\n") or text.endswith("\r"):
        return text[:-1]
    return text


def _grok_marker_buckets(abs_cwd: str, sessions_dir: str) -> list[str]:
    """Immediate child dirs of sessions_dir whose `.cwd` text equals abs_cwd.

    Sorted. Does not walk and does not read JSONL.
    """
    try:
        names = os.listdir(sessions_dir)
    except OSError:
        return []
    matches: list[str] = []
    for name in names:
        if name in (".", ".."):
            continue
        child = os.path.join(sessions_dir, name)
        if not os.path.isdir(child):
            continue
        text = _cwd_marker_text(os.path.join(child, ".cwd"))
        if text is not None and text == abs_cwd:
            matches.append(os.path.abspath(child))
    matches.sort()
    return matches


def grok_cwd_bucket(cwd: str, *, sessions_dir: Optional[str] = None) -> str:
    """Cwd bucket: existing urlencode dir, else lexical-min `.cwd` match, else urlencode path."""
    root = grok_sessions_root(sessions_dir=sessions_dir)
    encoded_path = os.path.join(root, urlencode_cwd(cwd))
    if os.path.isdir(encoded_path):
        return encoded_path
    abs_cwd = os.path.abspath(os.path.expanduser(cwd or "."))
    buckets = _grok_marker_buckets(abs_cwd, root)
    if buckets:
        return buckets[0]
    return encoded_path


def _claude_locate_newest(cwd: str, *, projects_dir: Optional[str] = None) -> Optional[str]:
    """Newest-mtime *.jsonl under the dash-encoded project dir for cwd."""
    pdir = claude_project_dir(cwd, projects_dir=projects_dir)
    if not os.path.isdir(pdir):
        return None
    best_path: Optional[str] = None
    best_mtime: float = -1.0
    try:
        names = os.listdir(pdir)
    except OSError as e:
        _warn(f"cannot list {pdir}: {e}")
        return None
    for name in names:
        if not name.endswith(".jsonl"):
            continue
        path = os.path.join(pdir, name)
        if not os.path.isfile(path):
            continue
        try:
            mtime = os.path.getmtime(path)
        except OSError:
            continue
        # Ties: prefer lexicographically smaller path (deterministic).
        if best_path is None or mtime > best_mtime or (
            mtime == best_mtime and path < best_path
        ):
            best_path, best_mtime = path, mtime
    return best_path


def _claude_locate(
    session_id: Optional[str],
    cwd: str,
    *,
    sessions_dir: Optional[str] = None,
) -> Optional[str]:
    """Claude locate: by uuid (fork-aware) or newest mtime under project dir."""
    if session_id:
        # assemble.locate scans the projects root (fork canonical pick).
        # Pass the override as a parameter. Do not mutate assemble.PROJECTS_DIR.
        if sessions_dir is not None:
            return assemble.locate(session_id, projects_dir=sessions_dir)
        return assemble.locate(session_id)
    return _claude_locate_newest(cwd, projects_dir=sessions_dir)


def _claude_normalize(
    source_path: str,
    *,
    cwd: str,
    session_id: str,
    mode: str,
) -> str:
    """Identity normalize — Claude JSONL is already the gate feed shape."""
    del cwd, session_id, mode  # contract kwargs; unused for identity
    if not source_path:
        raise ValueError("source_path is required")
    return os.path.abspath(os.path.expanduser(source_path))


def _realpath_or_abs(path: str) -> str:
    try:
        return os.path.realpath(path)
    except OSError:
        return os.path.abspath(path)


def _path_under_root(path: str, root: str) -> bool:
    """True if path is root or a descendant (realpath prefix match)."""
    abs_p = _realpath_or_abs(path)
    abs_root = _realpath_or_abs(root).rstrip(os.sep)
    return abs_p == abs_root or abs_p.startswith(abs_root + os.sep)


def is_grok_chat_history(path: str, *, sessions_dir: Optional[str] = None) -> bool:
    """True iff path is a regular file named chat_history.jsonl under sessions root."""
    if not path or not os.path.isfile(path):
        return False
    if os.path.basename(path) != CHAT_HISTORY_BASENAME:
        return False
    return _path_under_root(path, grok_sessions_root(sessions_dir=sessions_dir))


def _grok_env_transcript_path(
    session_id: Optional[str],
    *,
    sessions_dir: Optional[str] = None,
) -> Optional[str]:
    """Honor GROK_TRANSCRIPT_PATH when under sessions root and named chat_history.jsonl."""
    env_path = os.environ.get("GROK_TRANSCRIPT_PATH")
    if not env_path:
        return None
    if not is_grok_chat_history(env_path, sessions_dir=sessions_dir):
        return None
    abs_p = os.path.abspath(env_path)
    if session_id:
        parent_sid = os.path.basename(os.path.dirname(abs_p))
        if parent_sid != session_id:
            return None
    return abs_p


def _grok_locate_by_id(
    session_id: str,
    cwd: str,
    *,
    sessions_dir: Optional[str] = None,
) -> Optional[str]:
    """Urlencode file if present; else lexical-min `.cwd` match with sid file."""
    if not session_id or session_id in (".", "..") or os.sep in session_id:
        return None
    if os.altsep and os.altsep in session_id:
        return None
    root = grok_sessions_root(sessions_dir=sessions_dir)
    encoded_file = os.path.join(
        root, urlencode_cwd(cwd), session_id, CHAT_HISTORY_BASENAME
    )
    if os.path.isfile(encoded_file):
        return os.path.abspath(encoded_file)
    abs_cwd = os.path.abspath(os.path.expanduser(cwd or "."))
    hits: list[str] = []
    for bucket in _grok_marker_buckets(abs_cwd, root):
        path = os.path.join(bucket, session_id, CHAT_HISTORY_BASENAME)
        if os.path.isfile(path):
            hits.append(os.path.abspath(path))
    if not hits:
        return None
    hits.sort()
    return hits[0]


def _grok_locate_newest(
    cwd: str,
    *,
    sessions_dir: Optional[str] = None,
) -> Optional[str]:
    """Newest-mtime chat_history.jsonl under cwd bucket only (no MROOT fan-out)."""
    bucket = grok_cwd_bucket(cwd, sessions_dir=sessions_dir)
    if not os.path.isdir(bucket):
        return None
    best_path: Optional[str] = None
    best_mtime: float = -1.0
    try:
        names = os.listdir(bucket)
    except OSError as e:
        _warn(f"cannot list {bucket}: {e}")
        return None
    for name in names:
        # Layout: bucket/<sid>/chat_history.jsonl (mindepth 2 / maxdepth 2).
        if name in (".", ".."):
            continue
        path = os.path.join(bucket, name, CHAT_HISTORY_BASENAME)
        if not os.path.isfile(path):
            continue
        try:
            mtime = os.path.getmtime(path)
        except OSError:
            continue
        if best_path is None or mtime > best_mtime or (
            mtime == best_mtime and path < best_path
        ):
            best_path, best_mtime = path, mtime
    return os.path.abspath(best_path) if best_path else None


def _grok_locate(
    session_id: Optional[str],
    cwd: str,
    *,
    sessions_dir: Optional[str] = None,
) -> Optional[str]:
    """Grok locate: cwd-bucket by-id or newest; optional GROK_TRANSCRIPT_PATH pin.

    Path layout: urlencode dir if present, else bucket-root `.cwd` match
    (SPEC-036 M5a). Newest follows grok_cwd_bucket (no extra scan).
    """
    pinned = _grok_env_transcript_path(session_id, sessions_dir=sessions_dir)
    if pinned is not None:
        return pinned
    if session_id:
        return _grok_locate_by_id(session_id, cwd, sessions_dir=sessions_dir)
    return _grok_locate_newest(cwd, sessions_dir=sessions_dir)


def _grok_normalize(
    source_path: str,
    *,
    cwd: str,
    session_id: str,
    mode: str,
) -> str:
    """Grok → Claude-shaped feed via grok_normalize (TMPDIR unless out set)."""
    return grok_normalize.normalize_to_file(
        source_path,
        cwd=cwd,
        session_id=session_id,
        mode=mode,
    )


def dsh_sessions_root(*, sessions_dir: Optional[str] = None) -> str:
    """Resolve dsh session root: sessions_dir= > DSH_SESSIONS_DIR > $DSH_HOME/sessions.

    Symmetric to grok_sessions_root: DSH_HOME is the harness's own home, so the
    sessions root is one below it (`dsh-session-persistence-jsonl`).
    """
    if sessions_dir is not None:
        return os.path.abspath(os.path.expanduser(sessions_dir))
    env = os.environ.get("DSH_SESSIONS_DIR")
    if env:
        return os.path.abspath(os.path.expanduser(env))
    home = os.environ.get("DSH_HOME")
    if home:
        return os.path.join(os.path.abspath(os.path.expanduser(home)), "sessions")
    return os.path.abspath(DEFAULT_DSH_SESSIONS_DIR)


def _utf16_units(text: str) -> "list[str]":
    """UTF-16 code units of `text`, matching JS string indexing (charCodeAt)."""
    raw = text.encode("utf-16-le", "surrogatepass")
    return [raw[i:i + 2].decode("utf-16-le", "surrogatepass")
            for i in range(0, len(raw), 2)]


def _dsh_escape_unit(unit: str) -> str:
    return "~" + format(ord(unit), "04X")


def _dsh_unit_is_safe(unit: str) -> bool:
    return unit != "~" and len(unit) == 1 and _DSH_SAFE_RE.match(unit) is not None


_DSH_SAFE_RE = re.compile(r"[A-Za-z0-9._-]")


def dsh_encode_segment(raw: str) -> str:
    """dsh session-id → one safe path segment (port of `encodeSegment`).

    Safe code units stay literal; every other unit, including `~`, becomes
    `~XXXX` over UTF-16 code units, so lone surrogates survive.
    """
    if raw == "":
        raise ValueError("cannot encode an empty path segment")
    if raw == ".":
        return "~002E"
    if raw == "..":
        return "~002E~002E"
    out = []
    for unit in _utf16_units(raw):
        out.append(unit if _dsh_unit_is_safe(unit) else _dsh_escape_unit(unit))
    return "".join(out)


def dsh_encode_cwd(cwd: str) -> str:
    """dsh project-directory key (port of `projectKey`): the dsh bucket name.

    `/`, `\\`, `:` become `-` with separator runs collapsing to one `-`; safe
    units (dots and hyphens included) stay literal; anything else is `~XXXX`.
    Leading `-` runs are stripped, empty becomes `root`, the key is bounded to
    251 and wrapped in `--…--`. Separator folding and truncation are lossy in
    the writer, so decode the cwd from the log header, never from the name.

    The writer encodes the recorded cwd **verbatim** — it does not normalize —
    so neither do we: a trailing slash yields a trailing `-`. Pass an absolute
    path; the harness records `process.cwd()`, which is always absolute.
    """
    if cwd == "":
        raise ValueError("cannot encode an empty project path")
    readable = []
    separator_run = False
    for unit in _utf16_units(cwd):
        if unit in ("/", "\\", ":"):
            if not separator_run:
                readable.append("-")
            separator_run = True
        elif _dsh_unit_is_safe(unit):
            readable.append(unit)
            separator_run = False
        else:
            readable.append(_dsh_escape_unit(unit))
            separator_run = False
    key = "".join(readable).lstrip("-")
    return "--%s--" % (key[:251] if key else "root")


def dsh_project_dir(cwd: str, *, sessions_dir: Optional[str] = None) -> str:
    """The dsh bucket for a project: <root>/<projectKey(cwd)>."""
    return os.path.join(dsh_sessions_root(sessions_dir=sessions_dir), dsh_encode_cwd(cwd))


def is_dsh_generation(path: str, *, sessions_dir: Optional[str] = None) -> bool:
    """True when `path` is a dsh generation log under the resolved sessions root."""
    if not path:
        return False
    abs_p = os.path.abspath(os.path.expanduser(path))
    if os.path.basename(abs_p) != DSH_GENERATION_BASENAME:
        return False
    root = dsh_sessions_root(sessions_dir=sessions_dir)
    return os.path.commonpath([root, abs_p]) == root


def _dsh_env_transcript_path(
    session_id: Optional[str],
    *,
    sessions_dir: Optional[str] = None,
) -> Optional[str]:
    """Honor DSH_TRANSCRIPT_PATH when under the sessions root, named for the id."""
    env_path = os.environ.get("DSH_TRANSCRIPT_PATH")
    if not env_path:
        return None
    if not is_dsh_generation(env_path, sessions_dir=sessions_dir):
        return None
    abs_p = os.path.abspath(env_path)
    if session_id:
        parent = os.path.basename(os.path.dirname(abs_p))
        if parent != dsh_encode_segment(session_id):
            return None
    return abs_p


def _dsh_locate(
    session_id: Optional[str],
    cwd: str,
    *,
    sessions_dir: Optional[str] = None,
) -> Optional[str]:
    """dsh locate: DSH_TRANSCRIPT_PATH pin, else by-id. Never newest-mtime.

    Pin-only by design. The bucket is the session's *workspace* and subagent
    children are sibling directories in it, so newest-mtime in a bucket can
    silently mine a sibling session — warm self-mine must name its own id.

    A named id is first sought in the bucket for `cwd`, then by exact segment
    name across the root's project buckets: the agent's shell cwd drifts away
    from the session workspace (`cd` into a subdir), and the id is a uuid, so
    an exact-name match is unambiguous where a cwd-derived guess is not.
    """
    pinned = _dsh_env_transcript_path(session_id, sessions_dir=sessions_dir)
    if pinned is not None:
        return pinned
    if not session_id:
        return None
    if session_id in (".", "..") or os.sep in session_id:
        return None
    if os.altsep and os.altsep in session_id:
        return None
    segment = dsh_encode_segment(session_id)
    root = dsh_sessions_root(sessions_dir=sessions_dir)
    path = os.path.join(dsh_project_dir(cwd, sessions_dir=sessions_dir),
                        segment, DSH_GENERATION_BASENAME)
    if os.path.isfile(path):
        return os.path.abspath(path)
    try:
        buckets = sorted(os.listdir(root))
    except OSError:
        return None
    for bucket in buckets:
        path = os.path.join(root, bucket, segment, DSH_GENERATION_BASENAME)
        if os.path.isfile(path):
            return os.path.abspath(path)
    return None


def _dsh_normalize(
    source_path: str,
    *,
    cwd: str,
    session_id: str,
    mode: str,
) -> str:
    """dsh v4 log → Claude-shaped feed via dsh_normalize (TMPDIR unless out set)."""
    return dsh_normalize.normalize_to_file(
        source_path,
        cwd=cwd,
        session_id=session_id,
        mode=mode,
    )


# Dispatch tables — T2/T3 replace stub callables in place or extend maps.
_LOCATORS: dict[str, Callable[..., Optional[str]]] = {
    "claude": _claude_locate,
    "grok": _grok_locate,
    "dsh": _dsh_locate,
}
_NORMALIZERS: dict[str, Callable[..., str]] = {
    "claude": _claude_normalize,
    "grok": _grok_normalize,
    "dsh": _dsh_normalize,
}


def locate(
    host: str,
    session_id: Optional[str],
    cwd: str,
    *,
    sessions_dir: Optional[str] = None,
) -> Optional[str]:
    """Return absolute source transcript path for host, or None if missing.

    host: "claude" | "grok" | "dsh"
    session_id: explicit session uuid, or None for newest under host root
                (dsh has no newest fallback — it returns None without an id)
    cwd: project directory used for host bucket encoding
    sessions_dir: optional override root (Claude: projects dir; Grok: sessions
                  dir; dsh: sessions root, else $DSH_HOME/sessions)
    """
    h = _require_host(host)
    if not cwd:
        raise ValueError("cwd is required")
    fn = _LOCATORS[h]
    return fn(session_id, cwd, sessions_dir=sessions_dir)


def normalize(
    host: str,
    source_path: str,
    *,
    cwd: str,
    session_id: str,
    mode: str = "scoring",
) -> str:
    """Return absolute gate-feed path (Claude-shaped JSONL for scoring).

    Claude scoring/handoff: identity (source_path).
    Grok scoring: tool_result kept + name map + exit:N is_error (TMPDIR path).
    Grok handoff: skip tool_result (CDT-92 parity; T8 may wrap handoff script).
    dsh scoring: zstd-decode, surfaceOp linearize, is_error from isError.
    dsh handoff: skip tool_result (same CDT-92 spine parity).
    """
    h = _require_host(host)
    m = _require_mode(mode)
    if not source_path:
        raise ValueError("source_path is required")
    if not cwd:
        raise ValueError("cwd is required")
    if not session_id:
        raise ValueError("session_id is required")
    fn = _NORMALIZERS[h]
    return fn(source_path, cwd=cwd, session_id=session_id, mode=m)


# ---------------------------------------------------------------------------
# CLI
# ---------------------------------------------------------------------------

def _cmd_locate(args: argparse.Namespace) -> int:
    try:
        path = locate(
            args.host,
            args.session_id,
            args.cwd,
            sessions_dir=args.sessions_dir,
        )
    except NotImplementedError as e:
        _warn(str(e))
        return 2
    except ValueError as e:
        _warn(str(e))
        return 2
    if path is None:
        sid = args.session_id or "(newest)"
        _warn(f"no transcript for host={args.host} session={sid} cwd={args.cwd}")
        return 1
    sys.stdout.write(path + "\n")
    return 0


def _cmd_encode_project(args: argparse.Namespace) -> int:
    """Print the host project-dir/bucket name for --cwd (default: Claude)."""
    host = getattr(args, "host", "claude") or "claude"
    if host == "dsh":
        sys.stdout.write(dsh_encode_cwd(args.cwd))
    elif host == "grok":
        sys.stdout.write(urlencode_cwd(args.cwd))
    else:
        sys.stdout.write(dash_encode_cwd(args.cwd))
    return 0


def _cmd_normalize(args: argparse.Namespace) -> int:
    try:
        out = normalize(
            args.host,
            args.source,
            cwd=args.cwd,
            session_id=args.session_id,
            mode=args.mode,
        )
    except NotImplementedError as e:
        _warn(str(e))
        return 2
    except ValueError as e:
        _warn(str(e))
        return 2
    sys.stdout.write(out + "\n")
    return 0


def _build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(
        prog="hosts.py",
        description=(
            "Multi-host transcript adapter: locate source JSONL and normalize "
            "to a Claude-shaped gate feed (CDT-156)."
        ),
    )
    sub = p.add_subparsers(dest="command", required=True)

    loc = sub.add_parser("locate", help="Locate source transcript for a host")
    loc.add_argument(
        "--host",
        required=True,
        choices=list(HOSTS),
        help="Host adapter (claude|grok|dsh)",
    )
    loc.add_argument(
        "--session-id",
        default=None,
        help="Session id/uuid; omit for newest under host bucket for --cwd",
    )
    loc.add_argument(
        "--cwd",
        required=True,
        help="Project directory (dash-encode for Claude; urlencode for Grok)",
    )
    loc.add_argument(
        "--sessions-dir",
        default=None,
        help="Override host sessions/projects root (tests / GROK_SESSIONS_DIR)",
    )
    loc.set_defaults(func=_cmd_locate)

    enc = sub.add_parser(
        "encode-project",
        help="Print the host project-dir/bucket name for --cwd (claude default)",
    )
    enc.add_argument("--cwd", required=True, help="Project directory to encode")
    enc.add_argument(
        "--host",
        default="claude",
        choices=list(HOSTS),
        help="Encoding family (claude|grok|dsh). Defaults to claude.",
    )
    enc.set_defaults(func=_cmd_encode_project)

    norm = sub.add_parser(
        "normalize",
        help="Normalize source path to Claude-shaped gate feed",
    )
    norm.add_argument(
        "--host",
        required=True,
        choices=list(HOSTS),
        help="Host adapter (claude|grok|dsh)",
    )
    norm.add_argument(
        "--source",
        required=True,
        help="Absolute (or expandable) source transcript path",
    )
    norm.add_argument("--cwd", required=True, help="Project directory")
    norm.add_argument(
        "--session-id",
        required=True,
        help="Session id (used for Grok turn_id / metadata)",
    )
    norm.add_argument(
        "--mode",
        default="scoring",
        choices=list(MODES),
        help="scoring (keep tool_result) or handoff (may skip tool_result)",
    )
    norm.set_defaults(func=_cmd_normalize)

    return p


def main(argv: Optional[list[str]] = None) -> int:
    parser = _build_parser()
    args = parser.parse_args(argv)
    return int(args.func(args))


if __name__ == "__main__":
    sys.exit(main())
