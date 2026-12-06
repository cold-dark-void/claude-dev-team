#!/usr/bin/env bash
# CDT-714 T4 — the chief-ui conformance checker (SPEC-048 M1-M5).
#
# One transcript, both layers:
#   Layer A — token rows from pure file reads: the committed reference pages
#     vs the shipped style.css/index.html/app.js. No Docker (AC7). The rows
#     carry the same tokens the CI twin (web_conformance_layerA_test.go)
#     prints; the checker lane asserts the two agree.
#   Layer B — the T3 harness measured inside chief-conformance:cdt-714 with
#     the pinned invocation (M4), compared per M3: colour and font exact,
#     size, padding, gap, radius, width, height, and placement (x, y) within
#     ±2 px; a data-conf role on one side and missing on the other is a FAIL
#     row, not a skip (M2).
#
# One row per screen per measured element/property (AC1): screen, role or
# token, expected, actual, PASS/FAIL — numbers and strings only. Exits 1 on
# any FAIL, 0 when nothing fails. Since CDT-715-C7 the measured Layer B rows
# carry a third verdict, ROSTER, from the two ratified classes (CDT-753-C3): the
# fixture-data property keys (roster) and
# the one-side regions (presence), each key with a one-line reason in
# roster_reasons. CDT-753-C6 wave 7 deleted the two provisional waiver maps —
# the placement waiver (CDT-753-C1) and the non-fixture property waiver
# (CDT-753-C3) — both empty, so the checker carries no waiver class. A ROSTER row
# never counts into the exit code, so the checker is an exit-code gate: every
# FAIL is a regression. The checker never runs chiefd, never loads a remote
# URL, never touches a live container (M10); every container run is --rm with
# no fixed name (M9).
#
# Usage: check.sh [--shots DIR]
#   --shots DIR (CDT-753-C4) writes the evidence pairs: <Screen>-ref.png and
#   <Screen>-live.png — 20 PNGs — captured by the same pinned container runs
#   that make the measurement. DIR must already exist and be writable; every
#   validation failure exits 2 with usage before any row output. With the flag
#   unset the output is byte-identical to a plain run (SPEC-048 C4). Agents
#   must not open the PNGs; the evidence is the paths and the row table.
set -euo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB=$(CDPATH= cd -- "$HERE/.." && pwd)
ROOT=$(CDPATH= cd -- "$HERE/../../../../../" && pwd)
REF="$ROOT/docs/mockups/chief-ui-canvas/reference"
IMAGE=chief-conformance:cdt-714

# The row format (M1), shared with the Go test's layerARowFormat.
ROWFMT='%-10s %-30s %-44s %-44s %s\n'
SCREENS="Main Console Kanban Timeline ChatFirst RunDetail Palette Mobile Calm Triage"
# The live scope each screen's own mechanism gives it (SPEC-048 mapping).
scope_of() {
  case "$1" in
    Main) echo 'body[data-view="board"]' ;;
    Console) echo 'body[data-view="console"]' ;;
    Kanban) echo 'body[data-view="kanban"]' ;;
    Timeline) echo 'body[data-view="timeline"]' ;;
    ChatFirst) echo 'body[data-view="chat"]' ;;
    RunDetail) echo 'body[data-view="detail"]' ;;
    Palette) echo '.palette-backdrop' ;;
    # Calm and Mobile share the Summary view; app.js narrows the phone with
    # body[data-screen] (CDT-715-C2). The Go twin layerAScreens carries the
    # same string.
    Mobile) echo 'body[data-view="summary"][data-screen="mobile"]' ;;
    Calm) echo 'body[data-view="summary"]' ;;
    Triage) echo 'body[data-view="triage"]' ;;
  esac
}

# CDT-753-C4: --shots DIR. Strict parse, before any output: exactly the one
# form, the directory must already exist (the checker never creates it) and be
# writable by the current user. Every failure mode exits 2 with usage and
# prints no rows. The host-side -w test catches the common case early; the
# shot-file check in run_side is the real guard, because chromium writes no
# PNG and reports no error when the mount dir is not writable by uid 1000.
SHOTS_DIR=""
usage() {
  echo "usage: check.sh [--shots DIR]   DIR: an existing, writable directory" >&2
}
while [ $# -gt 0 ]; do
  case "$1" in
    --shots)
      if [ $# -lt 2 ]; then
        echo "check.sh: --shots needs a directory argument" >&2
        usage
        exit 2
      fi
      SHOTS_DIR="$2"
      shift 2
      ;;
    *)
      echo "check.sh: unrecognized argument: $1" >&2
      usage
      exit 2
      ;;
  esac
done
if [ -n "$SHOTS_DIR" ]; then
  if [ ! -d "$SHOTS_DIR" ]; then
    echo "check.sh: --shots: not a directory: $SHOTS_DIR" >&2
    usage
    exit 2
  fi
  if [ ! -w "$SHOTS_DIR" ]; then
    echo "check.sh: --shots: directory is not writable: $SHOTS_DIR" >&2
    usage
    exit 2
  fi
  SHOTS_DIR=$(CDPATH= cd -- "$SHOTS_DIR" && pwd)
  echo "shots: writing <Screen>-ref.png and <Screen>-live.png (20 PNGs) to $SHOTS_DIR — agents must not open the PNGs; evidence is the paths and the row table only" >&2
fi

WORK=$(mktemp -d "${TMPDIR:-/tmp}/cdt714-check.XXXX")
trap 'rm -rf "$WORK"' EXIT
FAILS=0
ROSTERED=0

row() { # screen token expected actual pass — print, and count every
  # FAIL row here, so a fault row counts too (M1: any FAIL ⇒ exit 1).
  # ROSTER is the ratified designed drift (CDT-715-C7): it never bites.
  printf "$ROWFMT" "$1" "$2" "$3" "$4" "$5"
  if [ "$5" = "FAIL" ]; then FAILS=$((FAILS + 1)); fi
  if [ "$5" = "ROSTER" ]; then ROSTERED=$((ROSTERED + 1)); fi
}

emit_rows() { # screen tsv-file — one row per TSV line a parser emitted
  while IFS=$'\t' read -r token expected actual verdict || [ -n "$token" ]; do
    row "$1" "$token" "$expected" "$actual" "$verdict"
  done <"$2"
}

# ---------------------------------------------------------------- Layer A --
# The checker reads the committed flattened pages and the shipped stylesheet
# exactly the way the Go test does (M7): never the artboards, never the
# mini-language. Layer A's parser is the committed layerA.awk beside this
# script — one parser, two callers, since the Go test execs the same file
# (argv only); the T6 lane diffs their rows against each other.

echo "Layer A (SPEC-048 M7): artboard tokens vs the live scope"
printf "$ROWFMT" screen token expected actual result
for S in $SCREENS; do
  if ! awk -v screen="$S" -v scope="$(scope_of "$S")" \
      -v csspath="$WEB/style.css" -v livepath1="$WEB/index.html" -v livepath2="$WEB/app.js" \
      -f "$HERE/layerA.awk" "$REF/$S.html" "$WEB/style.css" "$WEB/index.html" "$WEB/app.js" \
      >"$WORK/layerA-$S.tsv"; then
    row "$S" "layer-a" "the reference page parses" "the page read failed" "FAIL"
    continue
  fi
  emit_rows "$S" "$WORK/layerA-$S.tsv"
done

# ---------------------------------------------------------------- Layer B --
# M4: Layer B runs only inside the pinned image, invoked verbatim; the one
# sanctioned deviation is the Phone screen at 390x844 (canvas.json board 08).
# M9: --rm, no fixed container name. The live side is the T3 harness staged
# from the delivered index.html/app.js/style.css and the recorded journal
# fixture — never a running chiefd.

# AC7: fail closed, naming the image, after Layer A's rows are out.
if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  echo "FAIL: chief-conformance:cdt-714 image is absent — the conformance lane cannot run (AC7)" >&2
  exit 1
fi

run_dump() { # $1 staged dir, $2 window WxH, $3 page, $4 out file; extra chromium flags after
  local dir="$1" win="$2" pg="$3" out="$4"
  shift 4
  # CDT-753-C4: with --shots, the same run writes its PNG into the rw mount.
  local shots=()
  if [ -n "$SHOTS_DIR" ]; then
    shots=(-v "$SHOTS_DIR:/shots")
  fi
  docker run --rm --network=none --user 1000:1000 --read-only --tmpfs /tmp \
    -e HOME=/tmp -v "$dir:/work:ro" ${shots[@]+"${shots[@]}"} "$IMAGE" \
    chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --user-data-dir=/tmp/p --window-size="$win" "$@" --dump-dom "file:///work/$pg" \
    >"$out" 2>"$out.stderr"
}

# Metadata-only proof a screenshot landed: name, size, signature — never
# pixel content (SPEC-048 C4).
is_png() { # path
  [ -f "$1" ] && [ -s "$1" ] && head -c 8 "$1" | cmp -s - <(printf '\211PNG\r\n\032\n')
}

# The stream harness's r6 ruling re-read each run: one probe run records
# whether --dump-dom races the page's async write. The measurement runs carry
# --virtual-time-budget=500 regardless (T0(d)): every measurement write waits
# on document.fonts.ready, which plain --dump-dom races away.
PROBE=$(bash "$HERE/stage.sh" probe "$WORK/probe")
PROBE_RC=0
run_dump "$PROBE" "1280,820" index.html "$WORK/probe.dump" || PROBE_RC=$?
if [ "$PROBE_RC" -ne 0 ]; then
  echo "FAIL (AC4): the probe run exited $PROBE_RC:" >&2
  cat "$WORK/probe.dump.stderr" >&2
  exit 1
fi
if grep -qF '<pre id="probe-ready">' "$WORK/probe.dump"; then
  echo "probe: --dump-dom landed the async write — the measurement runs keep --virtual-time-budget=500 (T0(d))" >&2
else
  echo "probe: --dump-dom raced the async write — the measurement runs carry --virtual-time-budget=500 (T0(d))" >&2
fi

# M3 comparison, over the two sides' measurement JSON from the T3 driver:
# colour and font exact, size/padding/gap/radius/width/height/x/y within ±2 px
# (CDT-753-C1: placement joins the compared set).
cat >"$WORK/cmp.jq" <<'JQ'
def props: ["fontFamily","fontSize","fontWeight","color","backgroundColor","padding","gap","borderRadius","x","y","width","height"];
# The numeric tokens name the driver's rect fields (CDT-753-C1 decision a):
# width→.w, height→.h, x→.x, y→.y; every other token is a computed-style string.
def field(p): if p == "width" then ((.w // "") | tostring)
  elif p == "height" then ((.h // "") | tostring)
  elif p == "x" then ((.x // "") | tostring)
  elif p == "y" then ((.y // "") | tostring)
  else (.[p] // "") end;
# The region a token names (CDT-753-C2): "run-row[0]:x" → "run-row[0]",
# "run-row[0]:data-conf" → "run-row[0]". Every other token is returned
# unchanged, so it never matches a presence key.
def region_token: sub(":(x|y|height|data-conf)$"; "");
def nums(v): [v | scan("[0-9]*\\.?[0-9]+") | tonumber];
def skel(v): v | gsub("[0-9]*\\.?[0-9]+"; "#");
def norm(v): (v | gsub("[\\s]+"; " ") | gsub("^ +"; "") | gsub(" +$"; "") | ascii_downcase);
# CDT-753-C1 decision f: Mobile compares at the standard ±2 px. canvas.json
# board 08 (Mobile.dc.html) is {x:1360,y:2820,w:390,h:844} and the only board
# without "expand":"fill" — a fixed artboard, not a fluid canvas — so no
# ±4 px relaxation applies. Empirical cross-check on the measured tree: no
# Mobile placement row lands in the ±2–±4 band (at C1 the drift was structural,
# 280–400 px; C6 wave 6a put the phone on the artboard's 390 px frame, so every
# Mobile placement row now measures clean). Revisit only if a run puts a Mobile
# row between 2 and 4 px.
def tol(a; b): ((a - b) | if . < 0 then -. else . end) <= 2.000001;
def tolEq(e; a): (skel(e) == skel(a))
  and ((nums(e) | length) == (nums(a) | length))
  and ([range(0; (nums(e) | length))] | all(tol(nums(e)[.]; nums(a)[.])));
# CDT-715-C7 r1, re-derived at CDT-753-C3: the designed-drift roster, class a —
# the property keys. A FAIL on a roster key is designed drift: it emits ROSTER
# and never counts into the exit code. A roster key that PASSes emits PASS — a
# cell retires by improvement, and check-test.sh's exact per-screen pin bites
# on the move.
# Derivation record (C3 plan decision i): re-derived from scratch at CDT-753-C3
# against the C1/C2 visible-only row set measured at base 7e62f4c — the shipped
# checker's full run. The classification (fixture-data property keys vs the live
# page's own styling, plan decision c) splits the 57 measured property rows into
# these keys plus the 17 tokens of the C3 drift_waiver (CDT-753-C6 wave 6f
# retired its last token and wave 7 deleted that map); no key carries over
# from the C7 roster without re-ratification, and no placement cell rides this
# map. Every key carries a one-line reason naming the fixture data in
# roster_reasons below.
# Retake: the plan's Appendix A regenerates the row inventory from the pinned
# tree, and the maps derive from it through that plan's classification rules —
# never by hand-copying a run. Never tune this list to a run: the roster is a
# ceiling of designed drift.
# Retirement (C6 wave 5b, rulings Q1 and Q2): Palette palette-item[1]:width and
# Console run-row[1]:backgroundColor + run-row[4]:backgroundColor retire by
# improvement — the artboard chips now print the same four cdt-67 ticket ids the
# live palette lists, and the console rows are amended to the board's urgency
# order with the pane's pick on row 0, so each of those cells measures equal.
# Retirement (C6 wave 6b, Timeline ruling): Timeline timeline-bar[2]:width and
# timeline-bar[3]/[4]/[5]:width + [3]/[4]:color + [3]/[4]:backgroundColor retire
# by improvement — the board's lane records now carry the left/width percentages
# the product's own window math folds from the fixture timestamps, so those bars
# measure equal on width, and the amended lane order puts each bar's own state
# colour where the artboard draws it.
# Retirement (C6 wave 6e, ruling 1335dbf0 class E8): ChatFirst
# chat-message[0]:color retires by improvement — the operator's bubble takes
# the artboard's own #fff on the chat scope's --bubble-you-ink token, so the
# ink measures equal and the key carries no drift.
# Retirement (C6 wave 6e, ruling 1335dbf0 class E2): Timeline
# timeline-bar[0]:width and timeline-bar[1]:width retire by improvement — the
# lane column's 3 px left rule carried the whole grid right, which widened the
# two bars the rule pushed; with the rule dropped, the bars take the artboard's
# widths and the keys carry no drift.
# Retirement (C6 wave 6e, ruling 1335dbf0 class E4): Calm done-chip[0]:width and
# done-chip[1]:width retire by improvement — the amended board's chip records now
# carry the shipped chip text (the ticket, the middot, the fixture-clock age) and
# the shipped flush parts, so each chip measures the live width exactly.
# Retirement (C6 wave 6e, ruling 1335dbf0 classes E7+E5): Main
# run-row[0]:backgroundColor and run-row[3]:backgroundColor retire by improvement
# — the amended board washes the picked row (the cdt-671 urgency head, row 0) and
# the running row, and the board scope takes the artboard's own #F5F7FF for the
# picked row, so both rows measure the same wash on both sides.
def roster: {
  "Main": [
    "status-pill[0]:backgroundColor", "status-pill[0]:color", "status-pill[0]:width",
    "status-pill[1]:backgroundColor", "status-pill[1]:color", "status-pill[1]:width",
    "status-pill[3]:backgroundColor", "status-pill[3]:color",
    "status-pill[4]:width", "status-pill[5]:width"
  ],
  "Console": [],
  "Kanban": [],
  "Timeline": [
    "timeline-bar[1]:backgroundColor", "timeline-bar[1]:color",
    "timeline-bar[5]:backgroundColor", "timeline-bar[5]:color"
  ],
  "ChatFirst": [
    "chat-message[0]:backgroundColor", "chat-message[0]:borderRadius", "chat-message[0]:width"
  ],
  "RunDetail": [],
  "Palette": [],
  "Mobile": [
    "run-status-dot[1]:backgroundColor", "run-status-dot[3]:backgroundColor"
  ],
  "Calm": [],
  "Triage": [
    "choice-card[0]:backgroundColor", "choice-card[0]:color", "choice-card[2]:backgroundColor"
  ]
};
# CDT-753-C3: the ratified roster, class b — the presence keys, one per one-side
# region of the same 7e62f4c measurement (Appendix A). A presence key names a
# region, not a token: it matches a :data-conf row measured on one side only, in
# either direction, and never a property, size, or placement row.
# It replaces C2's provisional liveonly_waiver (its 216 regions) and absorbs the
# three reference-only regions the old property map carried: Kanban
# card-action[1] and ChatFirst chat-message[1] and chat-message[2]. The dormant
# Calm run-action-row[1]:width property key drops — that region is reference-only
# today, so if it ever matches again and its width drifts, the row FAILs and
# bites. 219 regions at the C3 derivation (112 since wave 7); each carries a
# one-line reason in roster_reasons below.
# Same derivation record as the roster above; never tune it to a run.
# Retirement (C6 wave 5b, ruling Q1): Palette palette-item[3] retires — the
# artboard draws the same four cdt-67 ticket chips the live palette lists, so
# that region is measured on both sides and carries no :data-conf row.
# Retirement (C6 wave 6b, ruling R3): Calm run-action-row[1] retires — the
# artboard's second Needs-you card (the run you stopped) drops, so the region
# exists on neither side and draws no :data-conf row.
# Retirement (C6 wave 6b, ruling R5): ChatFirst chat-message[1] and
# chat-message[2] retire — the page now renders the thread GET /v1/chat
# records, so the artboard's second and third bubbles are measured on both
# sides and carry no :data-conf row.
# Retirement (C6 wave 6e, ruling 1335dbf0 class E8): ChatFirst
# chat-message[0]:color retires by improvement — the operator's bubble takes
# the artboard's own #fff on the chat scope's --bubble-you-ink token, so the
# ink measures equal and the key carries no drift.
# Join (C6 wave 6c, ruling R2, class R2-toggle): Kanban kanban-toggles[0] and
# kanban-toggle[0..4] join — the ruling's toggle row is a new region on both
# sides, and the R2 ruling names it as the board's only addition. The R2 fold
# also takes Kanban kanban-col[4..8] out of the run (the board draws four
# columns, not nine); the keys stay as the ruling directs ("retire nothing else
# in presence"), and a presence key that matches no row is inert.
# Retirement (C6 wave 7, task C6-13, rule (b)): the 106 inert keys retire, each
# with its roster_reasons entry. Inert means measured, not lost: the run at
# a8f3650 emits 112 :data-conf rows and 218 keys, so 106 keys match no row.
# 100 of them key a region that exists on neither side of the pair — the artboard
# draws no such region and the live page's copy sits outside the measured set
# (Kanban 36 and Timeline 41 whole-page regions the wave-5 view fold stopped
# measuring, Kanban kanban-col[4..8] behind the four-column board, and on the
# other nine screens the shared chat aside's chat-input[0]/chat-thread[0] plus the
# sibling view roots the fold hides). The remaining 6 are Kanban
# kanban-toggle[0..4] and kanban-toggles[0]: the R2 ruling drew that row on BOTH
# sides, so each key measures 12 clean rows as a matched pair and the one-side
# class cannot apply to it. Removal is the direction that bites: a region that
# returns to one side yields an unlisted :data-conf FAIL row, and check-test.sh
# pins the map at 112 regions and asserts every key matches a rostered row.
def presence: {
  "Main": [
    "run-action-row[0]", "view-root[1]"
  ],
  "Console": [
    "sidebar[0]", "sidebar-link[0]", "sidebar-link[1]", "sidebar-link[2]",
    "sidebar-link[3]", "sidebar-link[4]", "sidebar-link[5]", "sidebar-link[6]",
    "sidebar-link[7]", "view-root[1]"
  ],
  "Kanban": [
    "sidebar[0]", "sidebar-link[0]", "sidebar-link[1]", "sidebar-link[2]",
    "sidebar-link[3]", "sidebar-link[4]", "sidebar-link[5]", "sidebar-link[6]",
    "sidebar-link[7]", "view-root[1]"
  ],
  "Timeline": [
    "sidebar[0]", "sidebar-link[0]", "sidebar-link[1]", "sidebar-link[2]",
    "sidebar-link[3]", "sidebar-link[4]", "sidebar-link[5]", "sidebar-link[6]",
    "sidebar-link[7]", "view-root[1]"
  ],
  "ChatFirst": [
    "run-list-item[5]", "sidebar[0]", "sidebar-link[0]", "sidebar-link[1]",
    "sidebar-link[2]", "sidebar-link[3]", "sidebar-link[4]", "sidebar-link[5]",
    "sidebar-link[6]", "sidebar-link[7]", "view-root[1]"
  ],
  "RunDetail": [
    "sidebar[0]", "sidebar-link[0]", "sidebar-link[1]", "sidebar-link[2]",
    "sidebar-link[3]", "sidebar-link[4]", "sidebar-link[5]", "sidebar-link[6]",
    "sidebar-link[7]", "view-root[1]"
  ],
  "Palette": [
    "board-table[0]", "primary-action[0]", "run-row[0]", "run-row[1]", "run-row[2]",
    "run-row[3]", "run-row[4]", "run-row[5]", "sidebar[0]", "sidebar-link[0]",
    "sidebar-link[1]", "sidebar-link[2]", "sidebar-link[3]", "sidebar-link[4]",
    "sidebar-link[5]", "sidebar-link[6]", "sidebar-link[7]", "status-pill[0]",
    "status-pill[1]", "status-pill[2]", "status-pill[3]", "status-pill[4]",
    "status-pill[5]", "view-root[1]", "view-root[2]"
  ],
  "Mobile": [
    "card[5]", "run-action-row[0]", "run-status-dot[5]", "sidebar[0]",
    "sidebar-link[0]", "sidebar-link[1]", "sidebar-link[2]", "sidebar-link[3]",
    "sidebar-link[4]", "sidebar-link[5]", "sidebar-link[6]", "sidebar-link[7]",
    "view-root[1]"
  ],
  "Calm": [
    "card[0]", "sidebar[0]", "sidebar-link[0]", "sidebar-link[1]", "sidebar-link[2]",
    "sidebar-link[3]", "sidebar-link[4]", "sidebar-link[5]", "sidebar-link[6]",
    "sidebar-link[7]", "view-root[1]"
  ],
  "Triage": [
    "sidebar[0]", "sidebar-link[0]", "sidebar-link[1]", "sidebar-link[2]",
    "sidebar-link[3]", "sidebar-link[4]", "sidebar-link[5]", "sidebar-link[6]",
    "sidebar-link[7]", "view-root[1]"
  ]
};
# CDT-753-C3 (plan decision f): the reason for every ratified key, kept beside
# the maps it documents. One entry per roster property key and per presence
# region (259 entries at the C3 derivation, 255 since wave 5b retired the two
# Palette and two Console keys, 134 since wave 7 retired the 106 inert presence
# keys with their reasons — 22 keys + 112 regions), keyed by screen, one line
# each. check-test.sh's
# AC5
# section enforces coverage mechanically: every key and every region carries a
# non-empty reason, and a deleted reason line bites as a lane FAIL. The lane
# never hand-verifies the 134 lines; it enforces the invariant.
def roster_reasons: {
  "Main": {
    "status-pill[0]:backgroundColor": "the pill shows the state word and colour from dataset.state = runStateKey(r) over the fixture board rows; the fixture runs carry halted/failed states where the artboard depicts running/done ones; the width follows that state text",
    "status-pill[0]:color": "the pill shows the state word and colour from dataset.state = runStateKey(r) over the fixture board rows; the fixture runs carry halted/failed states where the artboard depicts running/done ones; the width follows that state text",
    "status-pill[0]:width": "the pill shows the state word and colour from dataset.state = runStateKey(r) over the fixture board rows; the fixture runs carry halted/failed states where the artboard depicts running/done ones; the width follows that state text",
    "status-pill[1]:backgroundColor": "the pill shows the state word and colour from dataset.state = runStateKey(r) over the fixture board rows; the fixture runs carry halted/failed states where the artboard depicts running/done ones; the width follows that state text",
    "status-pill[1]:color": "the pill shows the state word and colour from dataset.state = runStateKey(r) over the fixture board rows; the fixture runs carry halted/failed states where the artboard depicts running/done ones; the width follows that state text",
    "status-pill[1]:width": "the pill shows the state word and colour from dataset.state = runStateKey(r) over the fixture board rows; the fixture runs carry halted/failed states where the artboard depicts running/done ones; the width follows that state text",
    "status-pill[3]:backgroundColor": "the pill shows the state word and colour from dataset.state = runStateKey(r) over the fixture board rows; the fixture runs carry halted/failed states where the artboard depicts running/done ones; the width follows that state text",
    "status-pill[3]:color": "the pill shows the state word and colour from dataset.state = runStateKey(r) over the fixture board rows; the fixture runs carry halted/failed states where the artboard depicts running/done ones; the width follows that state text",
    "status-pill[4]:width": "the pill shows the state word and colour from dataset.state = runStateKey(r) over the fixture board rows; the fixture runs carry halted/failed states where the artboard depicts running/done ones; the width follows that state text",
    "status-pill[5]:width": "the pill shows the state word and colour from dataset.state = runStateKey(r) over the fixture board rows; the fixture runs carry halted/failed states where the artboard depicts running/done ones; the width follows that state text",
    "run-action-row[0]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "view-root[1]": "the live shared DOM keeps sibling view roots mounted as visible-width carriers; a single-view artboard has one view root",
  },
  "Console": {
    "sidebar[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[1]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[2]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[3]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[4]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[5]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[6]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[7]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "view-root[1]": "the live shared DOM keeps sibling view roots mounted as visible-width carriers; a single-view artboard has one view root",
  },
  "Kanban": {
    "sidebar[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[1]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[2]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[3]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[4]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[5]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[6]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[7]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "view-root[1]": "the live shared DOM keeps sibling view roots mounted as visible-width carriers; a single-view artboard has one view root",
  },
  "Timeline": {
    "timeline-bar[1]:backgroundColor": "the bar colour is the run state (dataset.state) from the fixture runs",
    "timeline-bar[1]:color": "the bar colour is the run state (dataset.state) from the fixture runs",
    "timeline-bar[5]:backgroundColor": "the bar colour is the run state (dataset.state) from the fixture runs",
    "timeline-bar[5]:color": "the bar colour is the run state (dataset.state) from the fixture runs",
    "sidebar[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[1]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[2]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[3]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[4]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[5]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[6]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[7]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "view-root[1]": "the live shared DOM keeps sibling view roots mounted as visible-width carriers; a single-view artboard has one view root",
  },
  "ChatFirst": {
    "chat-message[0]:backgroundColor": "seedChatView() seeds chief-authored messages from the fixture board rows, so the live first bubble is chief-authored (light, 16px 16px 16px 4px radius, 80 percent max-width) where the artboard depicts the user message first (dark, 16px 16px 4px 16px, 70 percent); the author order is the fixture data",
    "chat-message[0]:borderRadius": "seedChatView() seeds chief-authored messages from the fixture board rows, so the live first bubble is chief-authored (light, 16px 16px 16px 4px radius, 80 percent max-width) where the artboard depicts the user message first (dark, 16px 16px 4px 16px, 70 percent); the author order is the fixture data",
    "chat-message[0]:width": "seedChatView() seeds chief-authored messages from the fixture board rows, so the live first bubble is chief-authored (light, 16px 16px 16px 4px radius, 80 percent max-width) where the artboard depicts the user message first (dark, 16px 16px 4px 16px, 70 percent); the author order is the fixture data",
    "run-list-item[5]": "the fixture data renders one more region than the artboard depicts (six runs, eight nav items, the ticket entries the palette lists); the count comes from the fixture",
    "sidebar[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[1]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[2]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[3]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[4]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[5]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[6]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[7]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "view-root[1]": "the live shared DOM keeps sibling view roots mounted as visible-width carriers; a single-view artboard has one view root",
  },
  "RunDetail": {
    "sidebar[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[1]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[2]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[3]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[4]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[5]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[6]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[7]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "view-root[1]": "the live shared DOM keeps sibling view roots mounted as visible-width carriers; a single-view artboard has one view root",
  },
  "Palette": {
    "board-table[0]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "primary-action[0]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "run-row[0]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "run-row[1]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "run-row[2]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "run-row[3]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "run-row[4]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "run-row[5]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "sidebar[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[1]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[2]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[3]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[4]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[5]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[6]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[7]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "status-pill[0]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "status-pill[1]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "status-pill[2]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "status-pill[3]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "status-pill[4]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "status-pill[5]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "view-root[1]": "the live shared DOM keeps sibling view roots mounted as visible-width carriers; a single-view artboard has one view root",
    "view-root[2]": "the live shared DOM keeps sibling view roots mounted as visible-width carriers; a single-view artboard has one view root",
  },
  "Mobile": {
    "run-status-dot[1]:backgroundColor": "the dot colour is runStateKey(r) over the fixture run states",
    "run-status-dot[3]:backgroundColor": "the dot colour is runStateKey(r) over the fixture run states",
    "card[5]": "the fixture data renders one more region than the artboard depicts (six runs, eight nav items, the ticket entries the palette lists); the count comes from the fixture",
    "run-action-row[0]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "run-status-dot[5]": "the fixture data renders one more region than the artboard depicts (six runs, eight nav items, the ticket entries the palette lists); the count comes from the fixture",
    "sidebar[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[1]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[2]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[3]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[4]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[5]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[6]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[7]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "view-root[1]": "the live shared DOM keeps sibling view roots mounted as visible-width carriers; a single-view artboard has one view root",
  },
  "Calm": {
    "card[0]": "the live page keeps the board, summary, and palette panels laid out behind and around the measured view; the artboards are single composed views",
    "sidebar[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[1]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[2]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[3]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[4]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[5]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[6]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[7]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "view-root[1]": "the live shared DOM keeps sibling view roots mounted as visible-width carriers; a single-view artboard has one view root",
  },
  "Triage": {
    "choice-card[0]:backgroundColor": "the card recommended and disabled states come from allowedActionsFor(r) over the fixture run state",
    "choice-card[0]:color": "the card recommended and disabled states come from allowedActionsFor(r) over the fixture run state",
    "choice-card[2]:backgroundColor": "the card recommended and disabled states come from allowedActionsFor(r) over the fixture run state",
    "sidebar[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[0]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[1]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[2]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[3]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[4]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[5]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[6]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "sidebar-link[7]": "the live view-nav is fixed and carries all eight view buttons on every view; a single-view artboard depicts only its own nav items",
    "view-root[1]": "the live shared DOM keeps sibling view roots mounted as visible-width carriers; a single-view artboard has one view root",
  }
};
# CDT-753-C6 wave 7 (task C6-13) deletes the two provisional waiver maps that
# lived here: drift_waiver (CDT-753-C3, the non-fixture property drift, keyed by
# exact token) and placement_waiver (CDT-753-C1, the placement drift, keyed by
# region). Both carried the operator's empty-before-PASS rule (the C6 ruling,
# 2026-12-04): every token retired by a live-UI fix, one screen per commit, and
# the last cell closed at wave 6f (ruling 3e92aabf). The checker now classifies
# a FAIL row only through the two ratified classes above, so a placement, size,
# or non-fixture property drift counts into the exit code. The retirement trail —
# every wave, screen, region, and ruling — is
# docs/internal/chief-ui-acceptance.md (the C6 wave sections) and
# specs/core/SPEC-048-chief-ui-conformance-checker.md § CDT-753-C6.
($R[0].rows) as $r | ($L[0].rows) as $l |
( [ $r[] as $e |
    ( [$l[] | select(.role == $e.role and .i == $e.i)] | first) as $m |
    [ if ($m | not) then
        [ ($e.role + "[" + ($e.i|tostring) + "]:data-conf"),
          "measured on the reference page", "absent from the live view", "FAIL" ]
      else
        ( props[] as $p |
          ($e | field($p)) as $ev |
          ($m | field($p)) as $av |
          ( ($p == "fontSize" or $p == "padding" or $p == "gap" or $p == "borderRadius" or $p == "width"
             or $p == "height" or $p == "x" or $p == "y") as $num |
            ( if $num then tolEq($ev; $av) else norm($ev) == norm($av) end ) as $ok |
            [ ($e.role + "[" + ($e.i|tostring) + "]:" + $p), $ev, $av,
              (if $ok then "PASS" else "FAIL" end) ] ) )
    end ] ]
  | add // [] ) as $refrows |
( [ $l[] as $e |
    ( [$r[] | select(.role == $e.role and .i == $e.i)] | first | not ) | select(.) |
    [ ($e.role + "[" + ($e.i|tostring) + "]:data-conf"),
      "absent from the reference page", "measured on the live view", "FAIL" ] ] ) as $liveonly |
# The classification (CDT-753-C3, plan decision e; CDT-753-C6 wave 7 removes the
# two provisional waiver arms). $screen is empty when the caller names no screen
# (the AC5 unit cases run the program over synthetic sides): both maps stay inert
# and every FAIL stays a FAIL.
($screen // "") as $scr |
(roster[$scr] // []) as $keys |
(presence[$scr] // []) as $solo |
( [ $refrows[] | . as $row |
    # $row, not .: an index() argument is evaluated against $keys, so a `.[0]`
    # closure there reads the roster's first key, never the row's token.
    # The ratified classes match by shape: a property row needs its exact token
    # in roster (class a); a presence key (class b) matches a :data-conf one-side
    # row on its region — the endswith test is what keeps a placement, size, or
    # property token off a presence-listed region, so a placement row can only
    # reach the exit code. Any other token indexes the map and misses.
    (if ($scr != "" and $row[3] == "FAIL"
         and ((($keys | index($row[0])) != null)
              or (($row[0] | endswith(":data-conf"))
                  and (($solo | index($row[0] | region_token)) != null))))
     then $row | .[3] = "ROSTER" else $row end) ] ) as $refside |
# CDT-753-C3: a live-only row is a region, not a class. It rosters only when the
# screen's ratified presence list names that region; an unlisted one is a FAIL,
# so a marker that leaves the measured set bites the exit code.
( [ $liveonly[] | . as $row |
    (if ($scr != "" and ($row[0] | endswith(":data-conf"))
                and (($solo | index($row[0] | region_token)) != null))
     then $row | .[3] = "ROSTER" else $row end) ] ) as $liveside |
($refside + $liveside) | .[] | @tsv
JQ

# One side's pinned run, its measurement JSON and its fault channel.
run_side() { # $1 stage dir, $2 window, $3 out json, $4 screen, $5 side
  local rc=0 shot=""
  # CDT-753-C4: the pair name comes from the side this call already owns, so
  # the PNG and the measurement share the run.
  if [ -n "$SHOTS_DIR" ]; then
    shot="$SHOTS_DIR/$4-$5.png"
  fi
  local flags=(--virtual-time-budget=500)
  if [ -n "$shot" ]; then
    # --screenshot=/shots/ names the container mount point, not the host path.
    flags+=(--screenshot=/shots/"$4-$5.png")
  fi
  run_dump "$1" "$2" index.html "$3.dump" ${flags[@]+"${flags[@]}"} || rc=$?
  if [ "$rc" -ne 0 ]; then
    echo "FAIL (AC4): the $5 container run for $4 exited $rc:" >&2
    cat "$3.dump.stderr" >&2
    row "$4" "container-run" "exit 0" "exit $rc ($5)" "FAIL"
    return 1
  fi
  # one <pre> per side carries the T3 driver's measurement JSON
  sed -n 's/.*<pre id="conf-rows">\([^<]*\)<\/pre>.*/\1/p' "$3.dump" | head -1 >"$3"
  if [ ! -s "$3" ]; then
    row "$4" "conf-rows" "the measurement JSON ($5)" "absent from the dump" "FAIL"
    return 1
  fi
  # the same fault channel the stream stub writes: a fault is never a skip
  errtext=$(sed -n 's/.*<pre id="conformance-error">\([^<]*\)<\/pre>.*/\1/p' "$3.dump" | head -1)
  if [ -n "$errtext" ]; then
    row "$4" "harness-fault" "no fault ($5)" "$errtext" "FAIL"
    return 1
  fi
  # CDT-753-C4: the fail-closed evidence check — a root-owned mount dir, a
  # full disk, or a chrome that skipped the flag yields no PNG and no error,
  # so the host inspects the file. The row counts into the exit code.
  if [ -n "$shot" ] && ! is_png "$shot"; then
    row "$4" "shot-file" "a non-empty PNG ($5)" "absent, empty, or not a PNG" "FAIL"
    return 1
  fi
  return 0
}

echo "Layer B (SPEC-048 M3): measured in chief-conformance:cdt-714, reference vs live"
printf "$ROWFMT" screen token expected actual result
for S in $SCREENS; do
  win="1280,820"
  if [ "$S" = "Mobile" ]; then win="390,844"; fi
  RD=$(bash "$HERE/stage.sh" ref "$S" "$WORK/ref-$S")
  LD=$(bash "$HERE/stage.sh" live "$S" "$WORK/live-$S")
  ROK=0; LOK=0
  if run_side "$RD" "$win" "$WORK/ref-$S.json" "$S" ref; then ROK=1; fi
  # CDT-753-C4: with a reference side that failed (a broken run, no
  # measurement, no PNG), the screen's evidence pair is already lost, so the
  # live run is skipped: one shot-file row per screen, never two.
  if [ "$ROK" -eq 1 ] && run_side "$LD" "$win" "$WORK/live-$S.json" "$S" live; then LOK=1; fi
  if [ "$ROK" -eq 1 ] && [ "$LOK" -eq 1 ]; then
    if ! jq -nrc -f "$WORK/cmp.jq" --slurpfile R "$WORK/ref-$S.json" --slurpfile L "$WORK/live-$S.json" \
        --arg screen "$S" >"$WORK/rowsB-$S.tsv"; then
      row "$S" "compare" "the two sides compare" "the comparison failed" "FAIL"
      continue
    fi
    emit_rows "$S" "$WORK/rowsB-$S.tsv"
  fi
done

if [ "$FAILS" -gt 0 ]; then
  echo "conformance: FAIL — $FAILS failing row(s)"
  exit 1
fi
echo "conformance: PASS — $ROSTERED designed-drift row(s) rostered"
exit 0
