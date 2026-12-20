#!/usr/bin/env bash
# CDT-763-C2 — the geometry lane: the sidebar rail must not clip, cover, or
# scroll the page sideways (CDT-763 ACs reflow and kanban-visible).
#
# One staged live page per screen (stage.sh live), one pinned-container run
# per viewport, measuring BOTH rail states in one load: the driver
# (geometry.js) measures the expanded rail, clicks the page's own
# #sidebar-toggle, and measures the collapsed rail. Rows land in one
# <pre id="conf-geometry">; every row must PASS and the lane exits 1 on any
# FAIL. Screens: the eight desktop stage screens (Runs Needs Detail Today
# Kanban Timeline Chat — the last three as modes of the one Runs page) at
# 1280x820 and 1024x768 in both
# rail states, plus the phone at 390x844 — the rail absent, the run verbs
# inside the viewport, and the phone's true 390 px frame (frame390.html) for
# the phone and for the desktop-mapped views (CDT-763-F3 N3: Needs Detail
# Timeline), where the page's only law is that it never scrolls
# sideways. RunTicket stays out: its backdrop overlay covers the viewport by
# design, and Detail since CDT-870 AC1 made the run detail that same shape. NO reference comparison — the retargeted lane (T10)
# measures the live rail's own pinned rows, re-derived from a measured run
# of the chief-linear rail.
#
# The pinned image, the run flags, and the fail-closed image check are
# check.sh's own (M4/M9/AC7): --rm, no fixed container name, no network, the
# same --virtual-time-budget the measurement writes wait on.
#
# Container I/O (SPEC-049 M1/M2, CDT-785): the lane stages into the fixed,
# reused folder .cache/docker-io/check-geometry at the repo root and mounts
# that root ONCE per container run (-v "$IO:/work:ro"), navigating the page
# below /work. The mounted host path is run-stable, so Docker Desktop's
# bind-mount registry gains no entry per run; per-screen staging lands in
# stable subdirectories the lane clears at the start of each run.
set -euo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB=$(CDPATH= cd -- "$HERE/.." && pwd)
IMAGE=chief-conformance:cdt-714

# The fixed I/O root needs the repo. Fail closed when the checkout is absent —
# every caller of this lane runs inside one. Resolve from $HERE, not the cwd,
# so the lane works from any directory (the stream lanes' form).
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
if [ -z "$ROOT" ]; then
  echo "FAIL: the geometry lane needs the repo root for its fixed container-I/O folder (SPEC-049 M1)" >&2
  exit 1
fi
IO="$ROOT/.cache/docker-io/check-geometry"
# CDT-870 AC1 retires the run detail's own view: it is the overlay over the Runs
# page, and a full-width scrim covers the viewport by design — the shape that
# already keeps RunTicket out. Detail's two page laws (the 64 px clock cell that
# never wraps, the steer field's system 13px type) ride the overlay now and are
# measured there, in web/test-chief-run-detail.sh's measured block; the rail laws
# belong to the Runs page and stay in this lane on the Runs screen. The phone
# frame keeps Detail below: its rows measure page-level overflow, which the
# overlay answers inside 390 px.
GEOM_SCREENS=${GEOM_SCREENS:-"Runs Needs Today Kanban Timeline Chat"}
# The desktop-mapped views the 390 px frame measures for page-level overflow
# (CDT-763-F3 N3): the views whose artboard draws a fixed side pane — the needs
# inbox, the console det, the detail pane, the timeline's label column.
GEOM_390_SCREENS=${GEOM_390_SCREENS:-"Needs Detail Timeline"}

# The row format (QA r3 F7): every row names its screen, so a FAIL is
# attributable — screen state token expected actual verdict.
ROWFMT='%-10s %-9s %-26s %-30s %-30s %s\n'

FAILS=0

row() { # screen state token expected actual pass
  printf "$ROWFMT" "$1" "$2" "$3" "$4" "$5" "$6"
  if [ "$6" = "FAIL" ]; then FAILS=$((FAILS + 1)); fi
}

emit_rows() { # screen json-file — one row per driver row
  local s="$1" f="$2"
  while IFS=$'\t' read -r scr state token expected actual verdict || [ -n "$scr" ]; do
    row "${scr:-$s}" "$state" "$token" "$expected" "$actual" "$verdict"
  done < <(jq -r '.rows[] | [.screen, .state, .token, .expected, .actual, .verdict] | @tsv' "$f")
}

# run_dump: the pinned invocation of SPEC-048 M4 (the mount-source clause
# amended by CDT-785), with the SPEC-049 M2 mount shape — the fixed I/O root
# is the only mount source, and the page sits below /work at its stable
# staging subdirectory.
run_dump() { # staging subdir under $IO, window WxH, out file
  local sub="$1" win="$2" out="$3"
  docker run --rm --network=none --user 1000:1000 --read-only --tmpfs /tmp \
    -e HOME=/tmp -v "$IO:/work:ro" "$IMAGE" \
    chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --user-data-dir=/tmp/p --window-size="$win" --virtual-time-budget=500 \
    --dump-dom "file:///work/$sub/index.html" >"$out" 2>"$out.stderr"
}

# stage_geometry: stage the live side and append the driver after measure.js,
# the way stage.sh appends the measurement driver — the check owns its own
# stage step, stage.sh stays untouched.
stage_geometry() { # screen dest-dir — prints the staged tree
  local d
  d=$(bash "$HERE/stage.sh" live "$1" "$2")
  cp "$HERE/geometry.js" "$d/"
  sed -e 's#</body>#<script src="geometry.js"></script></body>#' \
    "$d/index.html" >"$d/index.geom" && mv "$d/index.geom" "$d/index.html"
  printf '%s\n' "$d"
}

# AC7: fail closed, naming the image, before any row output.
if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  echo "FAIL: chief-conformance:cdt-714 image is absent — the geometry lane cannot run (AC7)" >&2
  exit 1
fi

# SPEC-049 M4: the pre-flight probe runs before this lane's first container
# run. A dead daemon halts here with the docker error text, the operator
# action, and (inside an autopilot run) one halt card.
bash "$HERE/probe-docker.sh"

WORK=$IO
mkdir -p "$WORK"
# SPEC-049 M2: clear the fixed folder's contents at the start of every run.
# The folder itself is never deleted, so the mounted host path never moves.
if ! find "$WORK" -mindepth 1 -maxdepth 1 -exec rm -rf {} +; then
  echo "FAIL: the geometry lane cannot clear its fixed I/O folder: $WORK (SPEC-049 M2)" >&2
  exit 1
fi

echo "geometry (CDT-763-C2): the rail must not clip, cover, or scroll sideways"
printf "$ROWFMT" screen state token expected actual result

# One measured run per screen and viewport; both rail states ride it.
# Staging lands in the stable subdirectory "$WORK/$s-$label" (SPEC-049 M2 —
# the same path every run, overwritten); the mount stays the fixed root.
run_screen() { # screen win(w,h) label
  local s="$1" wh="$2" label="$3" sub d out json err
  sub="$s-$label"
  d=$(stage_geometry "$s" "$WORK/$sub") || return 0
  out="$WORK/$sub.dump"
  if ! run_dump "$sub" "$wh" "$out"; then
    row "$s" "$label" "container-run" "exit 0 ($label)" "the run failed: $(head -2 "$out.stderr" | tr '\n' ' ')" "FAIL"
    return 0
  fi
  json="$WORK/$sub.json"
  sed -n 's/.*<pre id="conf-geometry">\([^<]*\)<\/pre>.*/\1/p' "$out" | head -1 >"$json"
  if [ ! -s "$json" ]; then
    row "$s" "$label" "conf-geometry" "the geometry JSON ($label)" "absent from the dump" "FAIL"
    return 0
  fi
  err=$(sed -n 's/.*<pre id="conformance-error">\([^<]*\)<\/pre>.*/\1/p' "$out" | head -1)
  if [ -n "$err" ]; then
    row "$s" "$label" "harness-fault" "no fault ($label)" "$err" "FAIL"
    return 0
  fi
  emit_rows "$s" "$json"
}

# run_screen_390: the phone's true 390 px viewport (CDT-763-F1, ruling T2).
# --window-size=390,844 on the dump path clamps (measured: innerWidth 500,
# innerHeight 701, clientWidth 485), so the 390 measurement rides frame390.html
# — an iframe of exactly 390 px whose page runs the same geometry driver, whose
# channel this page copies into its own dump. The 390 rows emit at innerWidth 390
# alone (geometry.js); the lane fails closed when the frame reports no such row.
#
# CDT-763-F3 (QA P2, N3): the frame runs the desktop-mapped views as well
# ($GEOM_390_SCREENS). A view the page maps into the phone frame owes the
# phone's own law — the page never scrolls sideways — and before this the
# desktop screens were never measured there, so a fixed desktop column in the
# needs inbox and the console det shipped past the frame.
run_screen_390() { # screen label
  local s="$1" label="$2" sub d out json err rows
  sub="$s-$label"
  d=$(bash "$HERE/stage.sh" live "$s" "$WORK/$sub") || return 0
  cp "$HERE/geometry.js" "$HERE/frame390.html" "$d/"
  sed -e 's#</body>#<script src="geometry.js"></script></body>#' \
    "$d/index.html" >"$d/index.geom" && mv "$d/index.geom" "$d/index.html"
  out="$WORK/$sub.dump"
  # The one mount is the fixed I/O root (SPEC-049 M2); the frame and its page
  # sit below /work in the run-stable staging subdirectory.
  if ! docker run --rm --network=none --user 1000:1000 --read-only --tmpfs /tmp \
      -e HOME=/tmp -v "$IO:/work:ro" "$IMAGE" \
      chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
      --allow-file-access-from-files \
      --user-data-dir=/tmp/p --window-size=1280,900 --virtual-time-budget=3000 \
      --dump-dom "file:///work/$sub/frame390.html" >"$out" 2>"$out.stderr"; then
    row "$s" "$label" "container-run" "exit 0 ($label)" \
      "the run failed: $(head -2 "$out.stderr" | tr '\n' ' ')" "FAIL"
    return 0
  fi
  json="$WORK/$sub.json"
  sed -n 's/.*<pre id="conf-geometry">\([^<]*\)<\/pre>.*/\1/p' "$out" | head -1 >"$json"
  if [ ! -s "$json" ]; then
    row "$s" "$label" "conf-geometry" "the geometry JSON ($label)" \
      "absent from the dump — the 390 px frame never measured" "FAIL"
    return 0
  fi
  err=$(sed -n 's/.*<pre id="conformance-error">\([^<]*\)<\/pre>.*/\1/p' "$out" | head -1)
  if [ -n "$err" ]; then
    row "$s" "$label" "harness-fault" "no fault ($label)" "$err" "FAIL"
    return 0
  fi
  emit_rows "$s" "$json"
  # Fail closed: a frame that measured at any other width carries no 390 rows.
  rows=$(jq -r '[.rows[] | select(.token == "phone-h-scroll-390")] | length' "$json")
  if [ "$rows" = "0" ]; then
    row "$s" "$label" "phone-h-scroll-390" \
      "the row emits at innerWidth 390" "the frame measured no 390 px viewport" "FAIL"
  fi
  # CDT-763-F3, kept by CDT-872 AC5: the phone's own .mobile-only boxes — the
  # Needs-you running strip and the full-width Run a ticket bar — are the phone
  # frame's rows. The clamped 500 px window folds every one of them, so they have
  # no box to measure there. They are the phone screen's own boxes, so only that
  # screen answers for them.
  if [ "$s" = "Phone" ]; then
    for token in phone-needs-strip-state-icon phone-needs-bar-is-the-artboards-go; do
      rows=$(jq -r --arg t "$token" \
        '[.rows[] | select(.token == $t)] | length' "$json")
      if [ "$rows" = "0" ]; then
        row "$s" "$label" "$token" \
          "the row emits at innerWidth 390" "the frame measured no 390 px viewport" "FAIL"
      fi
    done
  fi
}

for S in $GEOM_SCREENS; do
  run_screen "$S" "1280,820" "1280x820"
  run_screen "$S" "1024,768" "1024x768"
done
run_screen "Phone" "390,844" "390x844"
run_screen_390 Phone "390-frame"
for S in $GEOM_390_SCREENS; do
  run_screen_390 "$S" "390-frame"
done

if [ "$FAILS" -gt 0 ]; then
  echo "geometry: FAIL — $FAILS failing row(s)"
  exit 1
fi
echo "geometry: PASS — the rail holds at both viewports in both states"
exit 0
