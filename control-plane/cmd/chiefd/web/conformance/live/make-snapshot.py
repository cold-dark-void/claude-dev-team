#!/usr/bin/env python3
"""Build conformance/live/snapshot.json from the recorded live chiefd reads.

Input: the GET captures in $1 (recorded from a running chiefd, GET only), which
record.sh stamps with the capture time in `recorded.txt`.
Output: the committed snapshot at $2 — the served documents, bounded, with the
provenance SPEC-064 AC2/AC15 names. A missing live shape is normalized only
when the GET capture genuinely lacks it: a parked run, a sub-minute last-output
age, and a halt the operator owes an answer to. Each normalized shape is a
rerun of a recorded row under chiefd's own rerun naming (`<ticket>-rN`), is
marked in provenance.normalized, and never replaces a recorded row or card.
"""
import json
import os
import sys
from datetime import datetime, timedelta, timezone

SRC, OUT = sys.argv[1], sys.argv[2]
PARK_FROM = "CDT-861"
FRESH_FROM = "CDT-872"
HALT = "CDT-867"
LONG = "CDT-846"
DETAILS = (HALT, LONG, "CDT-872")
EVENT_HEAD_ROWS = 16
EVENT_ROWS = 96
OUTPUT_LINES = 60
FIELD_CHARS = 240
# The rerun suffix chiefd gives a re-driven ticket: the first rerun is `-r2`.
FIRST_RERUN = 2


def load(name):
    with open(os.path.join(SRC, name)) as fh:
        return fh.read().strip()


def js(name):
    return json.loads(load(name))


def optional_js(name):
    try:
        return js(name)
    except FileNotFoundError:
        return None


def event_files():
    """Map each recorded run id to its GET capture from record.sh."""
    files = {}
    try:
        with open(os.path.join(SRC, "events-manifest.tsv")) as fh:
            for line in fh:
                name, run_id = line.rstrip("\n").split("\t", 1)
                files[run_id] = name
    except (OSError, ValueError) as exc:
        sys.exit("make-snapshot: unreadable events-manifest.tsv: %s" % exc)
    return files


EVENT_FILES = event_files()


def iso(dt):
    return dt.strftime("%Y-%m-%dT%H:%M:%SZ")


def parse(ts):
    try:
        return datetime.strptime(ts, "%Y-%m-%dT%H:%M:%SZ").replace(
            tzinfo=timezone.utc)
    except (ValueError, TypeError):
        return None


def bound(value, n=FIELD_CHARS):
    if isinstance(value, str) and len(value) > n:
        return value[:n - 3] + "..."
    return value


def bound_doc(doc, n=FIELD_CHARS):
    if isinstance(doc, dict):
        return {k: bound_doc(v, n) for k, v in doc.items()}
    if isinstance(doc, list):
        return [bound_doc(v, n) for v in doc]
    return bound(doc, n)


def recorded_stamp():
    """The capture stamp record.sh writes beside the GETs. The builder carries no
    wall-clock literal: an age is a difference against the clock, so the clock
    comes out of the record itself, and a capture without a stamp is refused."""
    dt = None
    try:
        with open(os.path.join(SRC, "recorded.txt")) as fh:
            dt = parse(fh.read().strip())
    except OSError:
        dt = None
    if dt is None:
        sys.exit("make-snapshot: %s carries no readable recorded.txt — "
                 "record.sh stamps the capture time there" % SRC)
    return dt


def rerun_id(base, taken):
    """chiefd's own naming for a re-driven ticket: `<ticket>-rN`. The normalized
    shapes are reruns of recorded rows, so they take the base ticket's next free
    suffix — a key the served board would really carry."""
    n = FIRST_RERUN
    while "%s-r%d" % (base, n) in taken:
        n += 1
    return "%s-r%d" % (base, n)


RECORDED = recorded_stamp()


version = js("version.json")
runs_doc = js("runs.json")
halts = js("halts.json")
queue = js("queue.json")
checks = js("checks.json")
tickets = js("tickets.json")
graph = js("graph.json")
model = js("model.json")

runs = [bound_doc(r) for r in runs_doc["runs"]]
by_id = {r["run_id"]: r for r in runs}
normalized = []
PARK = FRESH = NEEDS = None

# The serve clock is the GET capture's own completion time. Ages and the day
# bucket then describe the same instant as provenance.recorded; no future
# clock or synthetic heartbeat is introduced into a recorded row.
CLOCK_DT = RECORDED
CLOCK = iso(CLOCK_DT)


def variant(src_row, run_id, state, heartbeat, title, note, needs=False):
    row = dict(src_row)
    row.update({
        "run_id": run_id, "state": state, "last_heartbeat_ts": heartbeat,
        "title": title, "ticket": run_id.split("-r")[0],
        "superseded_by": None, "resolved_by": None, "slot": "released",
        "needs_operator": needs,
    })
    normalized.append({"run_id": run_id, "from": src_row["run_id"], "why": note})
    return row


def has_sub_minute_age():
    """A fresh GET already carries the age shape; do not duplicate it."""
    for row in runs:
        stamp = parse(row.get("last_heartbeat_ts"))
        if stamp is None:
            continue
        age = (RECORDED - stamp).total_seconds()
        if 0 <= age < 60:
            return True
    return False


# Normalize only a shape the served capture does not already carry. In
# particular, a live node with two running rows and no needs_operator row must
# not acquire a third running row or a second copy of an existing halt.
if not any(r.get("state") == "suspended" for r in runs):
    parked_from = by_id.get(PARK_FROM) or (runs[0] if runs else None)
    if parked_from:
        PARK = rerun_id(parked_from.get("ticket") or parked_from["run_id"], by_id)
        runs.append(variant(
            parked_from, PARK, "suspended", iso(CLOCK_DT - timedelta(hours=2, minutes=4)),
            "Chief keeps the parked run honest: the state word, the slot, and the resume verb",
            "shape: suspended — the recorded window served no parked row; the state word "
            "is chiefd's own `suspended` (journal run_suspended)"))

if not has_sub_minute_age():
    fresh_from = by_id.get(FRESH_FROM) or (runs[1] if len(runs) > 1 else runs[0] if runs else None)
    if fresh_from:
        FRESH = rerun_id(fresh_from.get("ticket") or fresh_from["run_id"],
                         [r["run_id"] for r in runs])
        runs.append(variant(
            fresh_from, FRESH, "running", iso(CLOCK_DT - timedelta(seconds=45)),
            "A live run's last output lands seconds ago and the age ladder words it",
            "shape: sub-minute-age — the recorded window had no sub-minute heartbeat; "
            "the row carries a 45 s age against the pinned clock so the ladder is proven"))

# The shape the Needs-you inbox answers is added only when the capture has no
# needs_operator=true row. Recorded halt rows and their cards stay untouched.
if not any(r.get("needs_operator") is True for r in runs):
    needs_from = by_id.get(HALT) or (runs[0] if runs else None)
    if needs_from:
        NEEDS = rerun_id(needs_from.get("ticket") or needs_from["run_id"],
                         [r["run_id"] for r in runs])
        runs.append(variant(
            needs_from, NEEDS, "halted:stalled",
            iso(CLOCK_DT - timedelta(hours=3, minutes=12)),
            needs_from.get("title") or "",
            "shape: open-halt-needs-you — the recorded window served no needs_operator=true "
            "row, so this normalized rerun carries the recorded halt record with chiefd's "
            "served field needs_operator=true and the stalled state word",
            needs=True))

docs = {
    "/v1/runs": {"runs": runs},
    "/v1/halts": bound_doc(halts),
    "/v1/queue": queue,
    "/v1/checks": bound_doc(checks),
    "/v1/tickets": bound_doc(tickets),
    "/v1/version": version,
    "/v1/model": model,
    "/v1/graph": graph,
}

# The Today digest read is a separate served fold. Preserve each recorded
# digest row wholesale; a normalized shape has no recorded card to invent.
recorded_digest = optional_js("runs-digest.json") or {}
recorded_digest_by_id = {
    row.get("run_id"): row for row in recorded_digest.get("runs", [])
    if row.get("run_id")
}
normalized_ids = {item["run_id"] for item in normalized}
digest_rows = []
for r in runs:
    recorded = recorded_digest_by_id.get(r["run_id"])
    if recorded is not None:
        row = bound_doc(recorded)
    else:
        row = dict(r)
        if r["run_id"] in normalized_ids:
            row.pop("today_cards", None)
    digest_rows.append(row)
docs["/v1/runs?digest=today"] = {"runs": digest_rows}

for run_id in DETAILS:
    docs["/v1/runs/%s" % run_id] = bound_doc(js("d-%s.json" % run_id.split("-")[-1]))
def output_lines():
    """Keep the recorded JSON intact; add only timestamps found in the
    recorded host updates. The original transcript has no clock fields, so a
    capture without those artifacts stays untimed rather than inventing one."""
    lines = js("o-867.json")["lines"]
    try:
        with open(os.path.join(SRC, "host-updates.jsonl")) as fh:
            updates = [json.loads(line) for line in fh if line.strip()]
    except FileNotFoundError:
        return lines

    def timestamp_for(record):
        tool_id = record.get("tool_call_id")
        if not tool_id:
            calls = record.get("tool_calls") or []
            tool_id = calls[0].get("id") if calls else None
        wanted_text = ""
        if record.get("type") == "reasoning":
            wanted_text = (record.get("summary") or [{}])[0].get("text", "")
        elif record.get("type") == "assistant" and not tool_id:
            wanted_text = record.get("content", "")
        candidates = []
        for update in updates:
            params = update.get("params", {}).get("update", {})
            kind = params.get("sessionUpdate")
            if tool_id and params.get("toolCallId") == tool_id:
                if record.get("type") == "tool_result":
                    if kind == "tool_call_update" and params.get("status") == "completed":
                        candidates.append(update)
                elif kind == "tool_call":
                    candidates.append(update)
            elif wanted_text and kind in ("agent_thought_chunk", "agent_message_chunk"):
                content = params.get("content", {})
                if content.get("text") == wanted_text:
                    candidates.append(update)
        if not candidates:
            return None
        chosen = candidates[-1]
        micros = chosen.get("timestamp_us")
        if micros is None:
            return None
        dt = datetime.fromtimestamp(micros / 1000000, timezone.utc)
        return dt.isoformat(timespec="milliseconds").replace("+00:00", "Z")

    stamped = []
    for line in lines:
        try:
            record = json.loads(line)
        except (TypeError, ValueError):
            stamped.append(line)
            continue
        stamp = timestamp_for(record)
        if stamp and "timestamp" not in record and line.rstrip().endswith("}"):
            line = line.rstrip()[:-1] + ',"timestamp":"%s"}' % stamp
        stamped.append(line)
    return stamped


docs["/v1/runs/%s/output" % HALT] = {
    "run_id": HALT, "host": "grok", "truncated": True,
    "lines": output_lines()[-OUTPUT_LINES:]}
docs["/v1/runs/%s/subagents" % HALT] = bound_doc(js("s-867.json"), 120)

# The rows the overlay answers on the normalized shapes: the board row is the
# fold chiefd serves on the list, so a shot of the overlay reads the same facts
# the list does. The needs-you row answers the recorded detail of the halt it
# carries, under its own key.
for run_id in [item for item in (PARK, FRESH) if item]:
    docs["/v1/runs/%s" % run_id] = dict(
        next(r for r in runs if r["run_id"] == run_id))
if NEEDS:
    needs_detail = dict(docs["/v1/runs/%s" % HALT])
    needs_detail["run_id"] = NEEDS
    needs_detail["state"] = "halted:stalled"
    needs_detail["needs_operator"] = True
    docs["/v1/runs/%s" % NEEDS] = bound_doc(needs_detail)

# Every visible run gets its recorded journal. Normalized rows reuse their
# source run's capture and rewrite the document and event run_id fields; no
# fixture events are authored here. The head preserves the run's start and the
# tail preserves its newest rows, marks, and current phase within the size bound.
normalized_sources = {item["run_id"]: item["from"] for item in normalized}
for row in runs:
    run_id = row["run_id"]
    source = normalized_sources.get(run_id, run_id)
    capture = EVENT_FILES.get(source)
    if not capture:
        sys.exit("make-snapshot: no recorded events capture for %s (source %s)"
                 % (run_id, source))
    evs = js(capture)["events"]
    if len(evs) > EVENT_HEAD_ROWS + EVENT_ROWS:
        kept = evs[:EVENT_HEAD_ROWS] + evs[-EVENT_ROWS:]
    else:
        kept = evs
    recorded_events = [bound_doc(e) for e in kept]
    if source != run_id:
        for event in recorded_events:
            event["run_id"] = run_id
    docs["/v1/runs/%s/events" % run_id] = {
        "run_id": run_id, "events": recorded_events,
        "count": len(evs), "bounded": len(kept)}

for run_id in DETAILS + tuple(item for item in (PARK, FRESH, NEEDS) if item):
    docs.setdefault("/v1/runs/%s/output" % run_id,
                    {"run_id": run_id, "host": "grok", "lines": [],
                     "truncated": False})
    docs.setdefault("/v1/runs/%s/subagents" % run_id,
                    {"run_id": run_id, "subagents": [],
                     "reason": "the host names no helper"})
    docs.setdefault("/v1/runs/%s/decisions" % run_id,
                    {"run_id": run_id, "decisions": []})

states = {}
for r in runs:
    key = str(r.get("state"))
    states[key] = states.get(key, 0) + 1
long_title = max((r for r in runs if r.get("title")
                  and r.get("state") == "completed"),
                 key=lambda r: len(r["title"]),
                 default={"run_id": "", "title": ""})
recorded_needs = [r["run_id"] for r in runs_doc["runs"]
                  if r.get("needs_operator") is True]
recorded_suspended = [r["run_id"] for r in runs_doc["runs"]
                      if r.get("state") == "suspended"]
recorded_fresh = [r["run_id"] for r in runs_doc["runs"]
                  if parse(r.get("last_heartbeat_ts")) is not None
                  and 0 <= (RECORDED - parse(r.get("last_heartbeat_ts"))).total_seconds() < 60]

snapshot = {
    "provenance": {
        "recorded": iso(RECORDED),
        "clock": CLOCK,
        "clock_why": "the GET capture completion time in recorded.txt: ages, "
                     "the day part, and the rail clock all read the same fresh "
                     "capture instant",
        "source": "GET-only reads from the live chiefd on 127.0.0.1:8090 — the "
                  "operator's node. No POST, no server change, no new route.",
        "today_cards": "recorded /v1/runs?digest=today rows and cards are "
                       "preserved wholesale; normalized shapes receive no "
                       "invented card without a recorded digest row",
        "output_timestamps": "recorded host-updates.jsonl supplies timestamps "
                             "correlated by tool-call id or text; a capture "
                             "without those artifacts stays untimed",
        "chiefd_version": version.get("version"),
        "commit": version.get("commit"),
        "hostname": version.get("hostname"),
        "plugin_version": version.get("plugin_version"),
        "started_unix_ms": version.get("started_unix_ms"),
        "counts": {
            "runs": len(runs), "runs_recorded": len(runs_doc["runs"]),
            "events_docs": len(runs), "events_recorded": len(runs_doc["runs"]),
            "events_normalized": len(normalized),
            "halts": len(halts.get("halts") or []),
            "slots": len(queue.get("slots") or []),
            "checks": len(checks.get("checks") or []),
            "tickets": len(tickets.get("tickets") or []),
            "states": states},
        "shapes": {
            "active": [r["run_id"] for r in runs if r.get("state") == "running"],
            "halted": [r["run_id"] for r in runs
                       if str(r.get("state", "")).startswith("halted")],
            "suspended": recorded_suspended + ([PARK] if PARK else []),
            "completed_over_80_char_title": {
                "run_id": long_title["run_id"],
                "title_chars": len(long_title["title"])},
            "sub_minute_age": FRESH or (recorded_fresh[0] if recorded_fresh else None),
            "open_halt": HALT,
            "needs_operator_true": recorded_needs + ([NEEDS] if NEEDS else []),
            "needs_operator_note": "normalization is conditional: recorded "
                                   "needs_operator rows are preserved, and a "
                                   "normalized row is added only when the GET "
                                   "capture has none"},
        "normalized": normalized,
        "bounds": {
            "events_head_rows": EVENT_HEAD_ROWS, "events_rows": EVENT_ROWS,
            "events_total_rows": EVENT_HEAD_ROWS + EVENT_ROWS,
            "output_lines": OUTPUT_LINES, "field_chars": FIELD_CHARS,
            "why": "the served events and transcript run to megabytes; every "
                   "run keeps its first rows and newest bounded tail so the "
                   "timeline retains its span and the file stays reviewable"},
        "chat": "the live chiefd answers GET /v1/chat with 404 (chiefd serves no "
                "thread store), so the snapshot carries no chat document and the "
                "Chat screen seeds its thread from the board rows, the shipped "
                "path",
    },
    "docs": docs,
}

with open(OUT, "w") as fh:
    json.dump(snapshot, fh, indent=1, sort_keys=True)
    fh.write("\n")
print("runs=%d halts=%d docs=%d bytes=%d clock=%s" % (
    len(runs), len(halts.get("halts") or []), len(docs), os.path.getsize(OUT),
    CLOCK))
