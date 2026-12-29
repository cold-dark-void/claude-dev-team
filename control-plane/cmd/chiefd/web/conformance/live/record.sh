#!/usr/bin/env bash
# CDT-904 AC15 (SPEC-064 ### CDT-904): the live snapshot's recorder.
#
# Re-record the committed snapshot from a running chiefd:
#
#   bash control-plane/cmd/chiefd/web/conformance/live/record.sh [capture-dir] [out.json]
#
# Defaults: the captures land in a fresh mktemp dir, the snapshot is written to
# conformance/live/snapshot.json in the checkout this script sits in.
#
# The API reads are GET only: SPEC-064 AC16 keeps the server untouched, so this
# script posts nothing, starts nothing, and stops nothing. It also copies the
# Grok session's recorded sibling updates.jsonl into host-updates.jsonl so the
# snapshot builder can correlate the host's own timestamps. It reads the
# operator's own node at 127.0.0.1:8090 (override with CHIEFD_ORIGIN) and never
# a remote host.
#
# What it records is the served shape; what it bounds is size: the events and
# the transcript run to megabytes on a live node, so make-snapshot.py keeps the
# first and newest rows of every run's events (its own bounds, named in
# provenance.bounds). A parked run, a sub-minute last-output age, and a halt the
# operator owes an answer to are normalized only when the GET capture lacks that
# shape; every normalized row is named in provenance.normalized.
set -euo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB=$(CDPATH= cd -- "$HERE/../.." && pwd)
ORIGIN=${CHIEFD_ORIGIN:-http://127.0.0.1:8090}
SRC=${1:-}
OUT=${2:-$HERE/snapshot.json}
if [ -z "$SRC" ]; then
  SRC=$(mktemp -d "${TMPDIR:-/tmp}/chief-live-snapshot.XXXXXX")
fi
mkdir -p "$SRC"

get() { # <path> <out-name> [timeout] [required]
  local path=$1 name=$2 t=${3:-60} required=${4:-}
  local code
  code=$(curl -sS -m "$t" -X GET -o "$SRC/$name" -w '%{http_code}' \
    "$ORIGIN$path" 2>"$SRC/$name.err") || code=000
  printf '%-34s %s %s\n' "$path" "$code" "$(wc -c <"$SRC/$name" | tr -d ' ')B"
  [ "$code" = 200 ] || echo "  (recorded as served: $code)" >&2
  [ "$code" = 200 ] || [ "$required" != required ]
}

echo "recording from $ORIGIN into $SRC"
get /v1/runs             runs.json
get /v1/runs?digest=today runs-digest.json
get /v1/halts            halts.json
get /v1/queue            queue.json
get /v1/checks           checks.json
get /v1/tickets          tickets.json
get /v1/version          version.json
get /v1/model            model.json
get /v1/graph            graph.json
get /v1/chat             chat.json 10

# Every served run row needs its own journal document for the timeline. The
# manifest keeps the raw id beside a bounded capture filename; the builder uses
# it to derive normalized rows without authoring fixture events.
: > "$SRC/events-manifest.tsv"
N=0
while IFS= read -r R; do
  [ -n "$R" ] || continue
  N=$((N + 1))
  F=$(printf 'events-%04d.json' "$N")
  ENC=$(jq -rn --arg v "$R" '$v|@uri')
  get "/v1/runs/$ENC/events" "$F" 180 required
  printf '%s\t%s\n' "$F" "$R" >> "$SRC/events-manifest.tsv"
done < <(jq -r '.runs[].run_id' "$SRC/runs.json")

# The three runs the screens answer: the open halt, the long-title completed
# run, and a live run. Override with CHIEFD_DETAIL_IDS="A B C".
IDS=${CHIEFD_DETAIL_IDS:-CDT-867 CDT-846 CDT-872}
set -- $IDS
RUN_A=${1:-}; RUN_B=${2:-}; RUN_C=${3:-}
for R in "$RUN_A" "$RUN_B" "$RUN_C"; do
  [ -n "$R" ] || continue
  N=${R##*-}
  get "/v1/runs/$R" "d-$N.json"
  get "/v1/runs/$R/events" "e-$N.json" 180
done
if [ -n "$RUN_A" ]; then
  get "/v1/runs/$RUN_A/output" "o-${RUN_A##*-}.json"
  get "/v1/runs/$RUN_A/subagents" "s-${RUN_A##*-}.json"
fi
if [ -n "$RUN_A" ] && [ -f "$SRC/o-${RUN_A##*-}.json" ]; then
  OUTPUT_SOURCE=$(jq -r '.source // empty' "$SRC/o-${RUN_A##*-}.json" 2>/dev/null || true)
  if [ -n "$OUTPUT_SOURCE" ]; then
    OUTPUT_UPDATES="$(dirname "$OUTPUT_SOURCE")/updates.jsonl"
    if [ -f "$OUTPUT_UPDATES" ]; then
      cp "$OUTPUT_UPDATES" "$SRC/host-updates.jsonl"
    fi
  fi
fi

# Stamp after the GETs: provenance.recorded is the fresh capture's completion
# time, not the start of a long events walk.
date -u +%Y-%m-%dT%H:%M:%SZ > "$SRC/recorded.txt"
echo "building $OUT"
python3 "$HERE/make-snapshot.py" "$SRC" "$OUT"
echo "recorded: $OUT (GET reads of $ORIGIN plus read-only host updates; the captures stay in $SRC)"
echo "review the provenance block, then commit the snapshot with the ticket that re-recorded it."
