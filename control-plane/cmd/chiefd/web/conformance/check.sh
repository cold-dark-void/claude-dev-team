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
#     size, padding, gap, radius, width within ±2 px; a data-conf role on
#     one side and missing on the other is a FAIL row, not a skip (M2).
#
# One row per screen per measured element/property (AC1): screen, role or
# token, expected, actual, PASS/FAIL — numbers and strings only. Exits 1 on
# any FAIL, 0 when nothing fails. Since CDT-715-C7 the measured Layer B rows
# carry a third verdict, ROSTER: the designed drift the epic ratified (the
# per-screen roster keys and the shared-DOM live-only class). A ROSTER row
# never counts into the exit code, so the checker is an exit-code gate: every
# FAIL is a regression. The checker never runs chiefd, never loads a remote
# URL, never touches a live container (M10); every container run is --rm with
# no fixed name (M9).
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
  docker run --rm --network=none --user 1000:1000 --read-only --tmpfs /tmp \
    -e HOME=/tmp -v "$dir:/work:ro" "$IMAGE" \
    chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --user-data-dir=/tmp/p --window-size="$win" "$@" --dump-dom "file:///work/$pg" \
    >"$out" 2>"$out.stderr"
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
# colour and font exact, size/padding/gap/radius/width within ±2 px.
cat >"$WORK/cmp.jq" <<'JQ'
def props: ["fontFamily","fontSize","fontWeight","color","backgroundColor","padding","gap","borderRadius","width"];
def nums(v): [v | scan("[0-9]*\\.?[0-9]+") | tonumber];
def skel(v): v | gsub("[0-9]*\\.?[0-9]+"; "#");
def norm(v): (v | gsub("[\\s]+"; " ") | gsub("^ +"; "") | gsub(" +$"; "") | ascii_downcase);
def tol(a; b): ((a - b) | if . < 0 then -. else . end) <= 2.000001;
def tolEq(e; a): (skel(e) == skel(a))
  and ((nums(e) | length) == (nums(a) | length))
  and ([range(0; (nums(e) | length))] | all(tol(nums(e)[.]; nums(a)[.])));
# CDT-715-C7 r1: the designed-drift roster. Each screen carries the ref-side
# keys the epic ratified (plan Appendix A, pinned from the run at 2931a3a and
# the C3-C6 records' roster tables). A FAIL on a roster key is designed drift:
# it emits ROSTER and never counts into the exit code. A roster key that
# PASSes emits PASS — a cell retires by improvement, and check-test.sh's exact
# per-screen pin bites on the move. Never tune this list to a run: the roster
# is a ceiling pinned from the ratified record.
def roster: {
  "Main": [
    "sidebar-link[0]:fontWeight", "sidebar-link[0]:color",
    "sidebar-link[0]:backgroundColor", "sidebar-link[0]:borderRadius",
    "sidebar-link[2]:fontWeight", "sidebar-link[2]:color",
    "sidebar-link[2]:backgroundColor", "sidebar-link[2]:borderRadius",
    "primary-action[0]:width", "run-row[0]:backgroundColor",
    "status-pill[0]:color", "status-pill[0]:backgroundColor", "status-pill[0]:width",
    "status-pill[1]:color", "status-pill[1]:backgroundColor", "status-pill[1]:width",
    "run-row[3]:backgroundColor", "status-pill[3]:color",
    "status-pill[3]:backgroundColor", "status-pill[4]:width", "status-pill[5]:width"
  ],
  "Console": ["run-row[1]:backgroundColor", "run-row[4]:backgroundColor"],
  "Kanban": ["card-action[1]:data-conf"],
  "Timeline": [
    "timeline-bar[0]:width",
    "timeline-bar[1]:color", "timeline-bar[1]:backgroundColor", "timeline-bar[1]:width",
    "timeline-bar[2]:width",
    "timeline-bar[3]:color", "timeline-bar[3]:backgroundColor", "timeline-bar[3]:width",
    "timeline-bar[4]:color", "timeline-bar[4]:backgroundColor", "timeline-bar[4]:width",
    "timeline-bar[5]:color", "timeline-bar[5]:backgroundColor", "timeline-bar[5]:width"
  ],
  "ChatFirst": [
    "chat-message[0]:color", "chat-message[0]:backgroundColor",
    "chat-message[0]:borderRadius", "chat-message[0]:width",
    "chat-message[1]:data-conf", "chat-message[2]:data-conf",
    "notice-card[0]:backgroundColor"
  ],
  "RunDetail": [],
  "Palette": ["palette-item[1]:width"],
  "Mobile": [
    "view-root[0]:width", "card[0]:width", "card[1]:width",
    "run-status-dot[1]:backgroundColor", "card[2]:width", "card[3]:width",
    "run-status-dot[3]:backgroundColor", "card[4]:width", "primary-action[0]:width"
  ],
  "Calm": ["run-action-row[1]:width", "done-chip[0]:width", "done-chip[1]:width"],
  "Triage": [
    "choice-card[0]:color", "choice-card[0]:backgroundColor",
    "choice-card[2]:backgroundColor"
  ]
};
# The ratified per-screen live-only ceilings (the C6 counts, plan Appendix A).
# The live page is one shared DOM and the driver measures every [data-conf]
# element, hidden views included, so every screen measures the other screens'
# markers: those rows are structural, not drift, and they ride the ROSTER
# class. A count above the ceiling is a new marker: it emits live-only-drift
# as a FAIL, so a regression bites. Under the ceiling is not a check.sh fail;
# check-test.sh pins the exact count.
def live_ceiling: {
  "Triage": 69, "Calm": 74, "Mobile": 78, "ChatFirst": 77, "Palette": 77,
  "Main": 56, "Console": 76, "Kanban": 66, "Timeline": 75, "RunDetail": 75
};
($R[0].rows) as $r | ($L[0].rows) as $l |
( [ $r[] as $e |
    ( [$l[] | select(.role == $e.role and .i == $e.i)] | first) as $m |
    [ if ($m | not) then
        [ ($e.role + "[" + ($e.i|tostring) + "]:data-conf"),
          "measured on the reference page", "absent from the live view", "FAIL" ]
      else
        ( props[] as $p |
          ((if $p == "width" then ($e.w | tostring) else ($e[$p] // "") end)) as $ev |
          ((if $p == "width" then ($m.w | tostring) else ($m[$p] // "") end)) as $av |
          ( ($p == "fontSize" or $p == "padding" or $p == "gap" or $p == "borderRadius" or $p == "width") as $num |
            ( if $num then tolEq($ev; $av) else norm($ev) == norm($av) end ) as $ok |
            [ ($e.role + "[" + ($e.i|tostring) + "]:" + $p), $ev, $av,
              (if $ok then "PASS" else "FAIL" end) ] ) )
    end ] ]
  | add // [] ) as $refrows |
( [ $l[] as $e |
    ( [$r[] | select(.role == $e.role and .i == $e.i)] | first | not ) | select(.) |
    [ ($e.role + "[" + ($e.i|tostring) + "]:data-conf"),
      "absent from the reference page", "measured on the live view", "FAIL" ] ] ) as $liveonly |
# The classification. $screen is empty when the caller names no screen (the
# AC5 unit cases run the program over synthetic sides): the roster and the
# live-only class stay inert and every FAIL stays a FAIL.
($screen // "") as $scr |
(roster[$scr] // []) as $keys |
([ $liveonly[] ] | length) as $nlive |
( [ $refrows[] | . as $row |
    # $row, not .: an index() argument is evaluated against $keys, so a `.[0]`
    # closure there reads the roster's first key, never the row's token.
    (if ($scr != "" and $row[3] == "FAIL" and (($keys | index($row[0])) != null))
     then $row | .[3] = "ROSTER" else $row end) ] ) as $refside |
( [ $liveonly[] |
    (if $scr == "" then . else .[3] = "ROSTER" end) ] ) as $liveside |
( if ($scr != "" and $nlive > (live_ceiling[$scr] // 0)) then
    [[ "live-only-drift",
       "at most \((live_ceiling[$scr] // 0)) live-only rows",
       "\($nlive) live-only rows", "FAIL" ]]
  else [] end ) as $over |
($refside + $liveside + $over) | .[] | @tsv
JQ

# One side's pinned run, its measurement JSON and its fault channel.
run_side() { # $1 stage dir, $2 window, $3 out json, $4 screen, $5 side
  local rc=0
  run_dump "$1" "$2" index.html "$3.dump" --virtual-time-budget=500 || rc=$?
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
  if run_side "$LD" "$win" "$WORK/live-$S.json" "$S" live; then LOK=1; fi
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
