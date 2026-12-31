#!/usr/bin/env bash
# CDT-716-C6 Chromium conformance harness for the streams (SPEC-047 M11,
# AC10/AC11/AC12). The page under test is the real index.html + app.js, staged
# into the harness's fixed, reused folder with a stub EventSource, a stub
# fetch, and stub timers injected before app.js, and the driver appended: git
# holds no second copy of the app's markup and no copy of app code.
#
# Usage: bash control-plane/cmd/chiefd/web/conformance/stream/test.sh
# Exit: 0 PASS; 1 the pinned image is absent (AC12), the container probe
# halted the lane (SPEC-049 M4), or an assertion failed.
set -euo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
CONF=$(CDPATH= cd -- "$HERE/.." && pwd)
WEB=$(CDPATH= cd -- "$HERE/../.." && pwd)
IMAGE=chief-conformance:cdt-714

# AC12: fail closed, naming the image, before anything runs.
if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  echo "FAIL: chief-conformance:cdt-714 image is absent — the conformance lane cannot run (AC12)" >&2
  exit 1
fi

# SPEC-049 M4: the shared pre-flight probe runs before this lane's first
# container run. A dead daemon halts here, with the docker error text and the
# operator action, instead of failing mid-wave.
bash "$CONF/probe-docker.sh"

# SPEC-049 M1/M2: the staged tree is the harness's fixed, reused folder. The
# mounted host path must not change between runs, so the lane clears the
# contents at the start of each run and never deletes the folder itself
# (Docker Desktop's bind-mount registry keys on the host path).
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
if [ -z "$ROOT" ]; then
  echo "FAIL: no git checkout at $HERE — the lane cannot resolve .cache/docker-io (SPEC-049 M2)" >&2
  exit 1
fi
STAGED="$ROOT/.cache/docker-io/stream-test"
mkdir -p "$STAGED" || { echo "FAIL: cannot create the staged folder $STAGED" >&2; exit 1; }
find "$STAGED" -mindepth 1 -maxdepth 1 -exec rm -rf {} + \
  || { echo "FAIL: cannot clear the staged folder $STAGED" >&2; exit 1; }
cp "$WEB/app.js" "$WEB/style.css" "$WEB/halt-question.js" "$STAGED/"
cp "$HERE/stub.js" "$HERE/fixtures.js" "$HERE/driver.js" "$STAGED/"
mkdir -p "$STAGED/pages"
cp "$HERE/pages/probe.html" "$STAGED/pages/probe.html"

# The page's own paths are the server's; the harness serves it from a file
# root. Fixtures and stubs load before app.js, the driver last (ruling r1).
sed -e 's#src="/static/app.js"#src="app.js"#' \
    -e 's#src="/static/halt-question.js"#src="halt-question.js"#' \
    -e 's#href="/static/style.css"#href="style.css"#' \
    -e 's#<script src="app.js"></script>#<script src="fixtures.js"></script><script src="stub.js"></script><script src="app.js"></script>#' \
    -e 's#</body>#<script src="driver.js"></script></body>#' \
    "$WEB/index.html" > "$STAGED/index.html"

# CDT-871 AC2: the staged page must reach the page's ONE halt-question reader
# (web/halt-question.js) from the file root, the same rewrite every staging
# harness applies (conformance/stage.sh, stream/live/walk.sh). The guard fails
# closed before this lane's first container run: a staged page whose reader tag
# the rewrite missed loads /static/halt-question.js, which is unreachable under
# file://, and the lane must not be able to pass on such a page.
if [ ! -f "$STAGED/halt-question.js" ]; then
  echo "FAIL (CDT-871): no staged halt-question.js in $STAGED — the staged page has no reader of the halt card's question sentence" >&2
  exit 1
fi
if grep -qF -- 'src="/static/halt-question.js"' "$STAGED/index.html"; then
  echo "FAIL (CDT-871): the staged page still loads /static/halt-question.js — the page's one halt-question reader is unreachable under file:// (the sed rewrite is missing)" >&2
  exit 1
fi
if ! grep -qF -- 'src="halt-question.js"' "$STAGED/index.html"; then
  echo "FAIL (CDT-871): the staged page carries no halt-question.js tag — the page's one halt-question reader is unreachable (CDT-871 AC2)" >&2
  exit 1
fi
echo "ok   (CDT-871) the staged page loads its one halt-question reader from the file root"

# The pinned invocation of SPEC-047 AC12, verbatim. The staged tree is bound
# read-only; chromium writes only under the tmpfs at /tmp.
BUDGET=()
run_dump() { # $1: page under /work, $2: where to write the dump
  local page="$1" out="$2"
  docker run --rm --network=none --user 1000:1000 --read-only --tmpfs /tmp -e HOME=/tmp \
    -v "$STAGED:/work:ro" "$IMAGE" \
    chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --user-data-dir=/tmp/p --window-size=1280,820 ${BUDGET[@]+"${BUDGET[@]}"} --dump-dom \
    "file:///work/$page" >"$out" 2>"$out.stderr"
}

# Ruling r6: the probe decides whether --dump-dom races the page's refetch.
# One probe run, one recorded ruling: no sleep, no rerun loop.
PROBE_RC=0
run_dump pages/probe.html "$STAGED/probe" || PROBE_RC=$?
if [ "$PROBE_RC" -ne 0 ]; then
  echo "FAIL (AC12): the probe run exited $PROBE_RC:" >&2
  cat "$STAGED/probe.stderr" >&2
  exit 1
fi
if grep -q "PROBE-SETTLED-MARKER" "$STAGED/probe"; then
  echo "probe: --dump-dom landed the async write — no --virtual-time-budget"
else
  echo "probe: --dump-dom raced the async write — adding --virtual-time-budget=500"
  BUDGET=(--virtual-time-budget=500)
fi

RUN_RC=0
run_dump index.html "$STAGED/dom" || RUN_RC=$?
if [ "$RUN_RC" -ne 0 ]; then
  echo "FAIL (AC12): the container run exited $RUN_RC:" >&2
  cat "$STAGED/dom.stderr" >&2
  exit 1
fi
DOM="$STAGED/dom"
FAILED=0

need() { # $1: the AC it proves, $2: fixed string, $3: file, $4: label
  if grep -qF -- "$2" "$3"; then
    echo "ok   ($1) $4"
  else
    echo "FAIL ($1): no $4 in the dump: $2" >&2
    FAILED=1
  fi
}
refuse() { # $1: the AC, $2: fixed string, $3: file, $4: label
  if grep -qF -- "$2" "$3"; then
    echo "FAIL ($1): the dump carries $4: $2" >&2
    FAILED=1
  else
    echo "ok   ($1) no $4"
  fi
}
# One element's own text, never the line it shares with the other witnesses:
# chromium serializes every appended <pre> on one line, so a grep for the id
# would hand every assertion the same whole-page text.
witness() { # $1: element id, $2: file to hold that element's text
  sed -n "s/.*<pre id=\"$1\">\([^<]*\)<\/pre>.*/\1/p" "$DOM" | head -1 >"$2"
  [ -s "$2" ] || echo "MISSING-ELEMENT $1" >"$2"
}

# AC12: the sequence ran to its end. AC10/AC11: the harness reported no fault,
# which now covers a throw inside the page's own handlers — the stub traps
# unhandled rejections and uncaught errors into conformance-error.
need AC12 'data-conformance="settled"' "$DOM" "settle marker"
refuse AC10 'id="conformance-error"' "$DOM" "harness fault"

# AC10: one emitted frame carried the new row into the board, and the pane's
# stream appended its record.
need AC10 'data-run="CDT-716-live"' "$DOM" "board row the frame carried"
witness board-frame "$STAGED/board-frame"
need AC10 'CDT-716-live' "$STAGED/board-frame" "board row carried before the stream dropped"
witness pane-tail "$STAGED/pane-1"
witness pane-append "$STAGED/pane-2"
witness pane-session "$STAGED/pane-3"
need AC10 'tail-line-one' "$STAGED/pane-1" "bounded tail the pane painted on open"
need AC10 'streamed-line-two' "$STAGED/pane-2" "transcript line the stream appended"
# The session boundary refetches the tail wholesale (M4): the appended line
# leaves the pane, and the tail fixture takes its place.
need AC10 'tail-line-one' "$STAGED/pane-3" "wholesale tail repaint on the session boundary"
refuse AC10 'streamed-line-two' "$STAGED/pane-3" "appended line surviving the session-boundary repaint"

# AC11: the poll ledger, read twice. While the stream is up no poll is armed;
# after the fired stream error both return.
witness poll-ledger-1 "$STAGED/ledger-1"
witness poll-ledger-2 "$STAGED/ledger-2"
witness poll-ledger-3 "$STAGED/ledger-3"
need AC11 '"board_armed":false' "$STAGED/ledger-1" "armed board poll in snapshot 1"
need AC11 '"output_armed":false' "$STAGED/ledger-1" "armed output poll in snapshot 1"
need AC11 '"board_armed":true' "$STAGED/ledger-2" "returned board poll in snapshot 2"
need AC11 '"output_armed":true' "$STAGED/ledger-2" "returned output poll in snapshot 2"
# The stream count read last: a stream opened after snapshot 2 is still seen.
need AC10 '"streams":2' "$STAGED/ledger-3" "journal stream plus pane stream at the settle point"

# CDT-836 AC1: the pane lists the session's helper agents, drawn from the
# served /v1/runs/{run}/subagents document only — one row per helper, with the
# type, the state word, and the description the host's meta.json carries.
witness helpers "$STAGED/helpers"
need AC1 'ic5' "$STAGED/helpers" "helper row the served document carried"
need AC1 'Design the read' "$STAGED/helpers" "helper description"
need AC1 'cancelled' "$STAGED/helpers" "helper state word"
# CDT-836 AC1 (driver ruling 2026-12-15 1a): the cancelled row leads and the
# two finished helpers of one type fold into one counted row that opens on a
# click. 1b: the row's time pair is the start's clock time and the length.
witness helper-shape "$STAGED/helper-shape"
need AC1 'order=ic4 cancelled / ic5 x2 completed' "$STAGED/helper-shape" "the ended row first, the counted fold after"
need AC1 'fold=closed/summary:yes' "$STAGED/helper-shape" "the counted fold with its keyboard expander"
need AC1 'age=11:58Z · 3 min' "$STAGED/helper-shape" "the clock-and-length pair"
refuse AC1 'age=start' "$STAGED/helper-shape" "retired run-age pair"
# CDT-836 AC1 (driver ruling 2026-12-15 18:55Z): the fold head carries one
# chevron marker — an element, centred on the head's own text — and no glyph the
# CSS wrote beside it. A type with one finished helper draws a plain row.
need AC1 'markers=1/1' "$STAGED/helper-shape" "one marker element per fold head"
need AC1 'xmark=0' "$STAGED/helper-shape" "no stray × text node in a fold head"
need AC1 'onText:1' "$STAGED/helper-shape" "the marker centred on the head's row text"
refuse AC1 'onText:0' "$STAGED/helper-shape" "the marker off the head's row text"
need AC1 'plainCompleted=1' "$STAGED/helper-shape" "a type with one finished helper is a plain row"
refuse AC1 'markers=2/' "$STAGED/helper-shape" "two markers on one fold head"
# CDT-836 AC2: the run's last output (12:00:00Z) sits before the cancelled
# helper's end (12:01:00Z) and the run takes no turn after the cancel, so the
# row carries the helper's own error text and the one not-continued sentence.
need AC2 'interrupted by process restart' "$STAGED/helpers" "helper error text"
need AC2 'The run has not continued since.' "$STAGED/helpers" "not-continued sentence"
need AC2 'inline=1' "$STAGED/helper-shape" "the error text inside the description span"
need AC2 'leading=0' "$STAGED/helper-shape" "no leading error line of its own"
# CDT-836 AC3: the transcript carries the restart marker at the point the
# journal names, with the cause in the journal's own words (driver ruling
# 2026-12-15 3a/3b) — never the command line the start intent also carries.
need AC3 'Runner restarted · the runner exited' "$STAGED/pane-1" "the transcript's restart marker with its journal cause"
refuse AC3 'grok agent --always-approve' "$STAGED/pane-1" "the command line as a cause"
# CDT-836 AC4 (driver ruling 2026-12-15): the run-detail facts print the
# stalled reading — the bound and the last output's clock time.
witness board-card "$STAGED/board-card"
need AC4 'No session output for' "$STAGED/board-card" "the stalled reading in the run-detail facts"
need AC4 '(limit 10 min)' "$STAGED/board-card" "the bound in the run-detail facts"
need AC4 'Last output 11:00Z.' "$STAGED/board-card" "the last output's clock time in the run-detail facts"

if [ "$FAILED" -ne 0 ]; then
  echo "conformance: stream FAIL (AC10/AC11/AC12)" >&2
  exit 1
fi
echo "conformance: stream PASS (AC10/AC11/AC12)"
