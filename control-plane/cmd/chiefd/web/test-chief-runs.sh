#!/usr/bin/env bash
# CDT-868 — the Chief Runs lane (SPEC-056 § "### CDT-868", AC1–AC10).
#
# The one Runs page's own acceptance lane: the single page and its List · Board
# · Timeline switch, the redirect map and deep links, the filter/selection/scroll
# that survive a mode switch, the four-band list with attempt dedupe, the
# Console's removal, the timeline's phase segments, the board's one-line why,
# the token-only light/dark statement, and the render set.
#
#   bash control-plane/cmd/chiefd/web/test-chief-runs.sh
#
# Env:
#   CHIEF_RUNS_LIVE=0     skip the served-route proofs (AC2, the live block)
#   CHIEF_RUNS_DOM=0      skip the painted-page block (AC1, AC5 — needs the
#                         sanctioned container)
#   CHIEF_RUNS_RENDERS=0  skip the render block (AC10) — the default runs it
#   CHIEF_RUNS_RENDERS_DIR  where the PNGs land
#                         (default ${TMPDIR:-/tmp}/CDT-868-renders — never the repo)
#   CHIEF_RENDER_USER     the container's --user (default $(id -u):$(id -g))
#   DOCKER_BIN            the sanctioned container client
#                         (default /home/devteam/bin/docker); DOCKER_HOST names
#                         the socket, as every chief lane runs it
#
# Exit: 0 = every row PASS; 1 = a row FAILed; 2 = the lane cannot run its own
# tools. A missing renderer for AC10 is a FAIL row that names the image,
# matching the lanes' fail-closed rule.
#
# The renderer is the sanctioned one and none is substituted: the pinned
# chief-conformance:cdt-714 container running chromium --headless --screenshot,
# per docs/internal/chief-ui-acceptance.md § "Render mechanism (T23)". The lane
# reads the PNGs as bytes only — file, size, the IHDR chunk, md5sum — and never
# opens an image.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB="$HERE"
CONF="$HERE/conformance"
CHIEFD=$(CDPATH= cd -- "$HERE/.." && pwd)
PLANE=$(CDPATH= cd -- "$CHIEFD/../.." && pwd)
# ROOT is the checkout the lane runs in — docs/ ships beside control-plane/ — so
# every path the lane reads (the design sheet, the container I/O folder) resolves
# inside the tree, the way AC10's renders already do.
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
IMAGE=chief-conformance:cdt-714
DOCKER_BIN=${DOCKER_BIN:-/home/devteam/bin/docker}
export DOCKER_HOST=${DOCKER_HOST:-unix:///run/user/2000/docker.sock}
CROP="$CONF/crop-shot.sh"
# The CSS declaration dump, the three byte readings, and the pinned capture run
# are shared with the shell and run-ticket lanes: one helper, three lanes
# (Copy-extract, SPEC-003).
SHOTS="$WEB/test-shots-lib.sh"
# shellcheck source=./test-shots-lib.sh
. "$SHOTS"
UI_CSS="$ROOT/docs/mockups/chief-linear/ui.css"
INDEX="$WEB/index.html"
MOCK="$ROOT/docs/mockups/chief-journey"
APP="$WEB/app.js"
CSS="$WEB/style.css"
GO_WEB="$CHIEFD/web.go"

LIVE=${CHIEF_RUNS_LIVE:-1}
DOM=${CHIEF_RUNS_DOM:-1}
RENDERS=${CHIEF_RUNS_RENDERS:-1}
RENDER_DIR=${CHIEF_RUNS_RENDERS_DIR:-${TMPDIR:-/tmp}/CDT-868-renders}

ROWFMT='%-4s %-46s %-32s %-30s %s\n'
FAILS=0
PASS=0

# row() — with its five-argument arity guard — ships in test-shots-lib.sh, so
# every Chief lane prints one table and proves its own arity (CDT-904 R6).

die() { echo "chief-runs: $*" >&2; exit 2; }

for F in "$INDEX" "$APP" "$CSS" "$GO_WEB"; do
  [ -f "$F" ] || die "no shipped file: $F"
done

has() { # ac check file needle
  if grep -Fq -- "$4" "$3"; then
    row "$1" "$2" "the shipped text is present" "found" PASS
  else
    row "$1" "$2" "the shipped text is present" "absent: $4" FAIL
  fi
}

hasnt() { # ac check file needle
  if grep -Fq -- "$4" "$3"; then
    row "$1" "$2" "the text stays out" "present: $4" FAIL
  else
    row "$1" "$2" "the text stays out" "absent" PASS
  fi
}

count_is() { # ac check file needle n
  local got
  got=$(grep -cF -- "$4" "$3")
  if [ "$got" = "$5" ]; then
    row "$1" "$2" "exactly $5" "$got" PASS
  else
    row "$1" "$2" "exactly $5" "$got" FAIL
  fi
}

equals() { # ac check expected actual
  if [ "$3" = "$4" ]; then
    row "$1" "$2" "$3" "$4" PASS
  else
    row "$1" "$2" "$3" "$4" FAIL
  fi
}

section() { printf '\n== %s\n' "$*"; printf "$ROWFMT" ac check expected actual result; }

# --- AC1: one page, one head, one region, a switch in place ------------------
section "AC1 — /runs?view=list|board|timeline is one page with one switch"

# CDT-904: the visible Runs template carries the head, mode switch, and list region.
count_is AC1 "one Runs page header" "$MOCK/runs-list.html" '<main><header>' 1
count_is AC7 "Runs ships no second toolbar row" "$MOCK/runs-list.html" 'data-page-toolbar=' 0
count_is AC7 "the head row carries the mode switch" "$APP" 'data-runs-mode="list"' 1
count_is AC7 "the Filter menu rides the head row" "$MOCK/runs-list.html" '> Filter</span>' 1
count_is AC1 "one runs-list region" "$MOCK/runs-list.html" 'data-region="runs-list"' 1
count_is AC7 "the head mounts the switch once" "$MOCK/runs-list.html" 'class="modes"' 1
has AC1 "the switch fragment names one path per mode" "$APP" \
  '<a class="tab" href="/runs?view=list" data-runs-mode="list">List</a>'
has AC1 "the switch offers Board" "$APP" '<a class="tab" href="/runs?view=board" data-runs-mode="board">Board</a>'
has AC1 "the switch offers Timeline" "$APP" '<a class="tab" href="/runs?view=timeline" data-runs-mode="timeline">Timeline</a>'
has AC1 "the modes are one table" "$APP" 'const RUNS_MODE_PATHS = Object.fromEntries('
has AC1 "the URL table is the mode table, spelled once" "$APP" \
  'RUNS_MODES.map(([mode, , path]) => [mode, path]),'
has AC1 "the table is the shell's page table's one Runs row" "$APP" \
  '{ head: "runs-head", page: "runs", title: "Runs", modes: true,'
has AC1 "the title is Runs" "$APP" 'verb: "runs-run-ticket"'
# The switch is in place: the mode lands on the shown view, never on a new view.
has AC1 "the mode switch shows the Runs view" "$APP" 'function setRunsMode(mode) {'
MODESW=$(awk '/^function setRunsMode\(mode\) \{/,/^\}/' "$APP")
if printf '%s\n' "$MODESW" | grep -Fq 'showView("runs");' \
  && printf '%s\n' "$MODESW" | grep -Fq 'writePath(runsModePath(runsMode));' \
  && ! printf '%s\n' "$MODESW" | grep -Eq 'location\.(assign|replace|reload)|href *='; then
  row AC1 "the switch paints in place and writes the mode path" \
    "showView + writePath, no document load" "found" PASS
else
  row AC1 "the switch paints in place and writes the mode path" \
    "showView + writePath, no document load" "$(printf '%s' "$MODESW" | tr '\n' ' ')" FAIL
fi
has AC1 "the panel fold and marks land together" "$APP" \
  'for (const [key, panel] of RUNS_MODES) $(panel).hidden = key !== runsMode;'
has AC1 "the chosen tab is marked aria-current" "$APP" 'tab.setAttribute("aria-current", "true");'
# CDT-870 AC1 retires the run detail's own view: the overlay sits over the Runs
# page, so the map names the Runs row alone and no detail view lights a row.
has AC1 "the runs modes mark the Runs row" "$APP" 'const RAIL_ROW = {'
has AC1 "the Runs row is the map's only row" "$APP" '  runs: "runs",'
hasnt AC1 "the rail map names no run-detail view" "$APP" 'detail: "runs"'
has AC1 "an absent or unknown mode is list" "$APP" 'return RUNS_MODE_PATHS[mode] ? mode : "list";'
has AC1 "the mode is read from the query" "$APP" 'const mode = params.get("view") || "";'
has AC1 "one helper reads the mode off a URL" "$APP" 'function readRunsMode(at) {'
count_is AC1 "every URL paint reads the mode through it" "$APP" 'readRunsMode(at);' 2
has AC1 "the view is the path table's one Runs row" "$APP" \
  'summary: "/today", triage: "/needs", runs: "/runs", chat: "/chat",'
hasnt AC1 "viewForURL spells no clause for the Runs path" "$APP" \
  'if (at.path === "/runs") return "runs";'

# --- AC2: redirects and deep links ------------------------------------------
section "AC2 — the redirect map, the deep links, and the 404s"

MAP=$(awk '/^const REDIRECTS = \{/,/^\};/' "$APP" | sed -n 's/^  "\(\/[a-z-]*\)": "\(\/[a-z0-9?=-]*\)",/\1 -> \2/p' | sort | tr '\n' ';')
equals AC2 "the redirect map" \
  "/ -> /needs;/board -> /runs?view=board;/console -> /runs;/kanban -> /runs?view=board;/route -> /runs?run=1;/summary -> /today;/timeline -> /runs?view=timeline;/triage -> /needs" \
  "${MAP%;}"
has AC2 "a redirect is replaced in place" "$APP" 'history.replaceState(history.state, "", target);'
hasnt AC2 "a redirect never pushes an entry" "$APP" 'history.pushState({ path: target'
has AC2 "the map is the router's one read" "$APP" 'return REDIRECTS[path] || "";'
has AC2 "chiefd serves the old runs paths" "$GO_WEB" '"/timeline", "/chat", "/console", "/route"}'
has AC2 "chiefd serves /runs" "$GO_WEB" 'var uiViews = []string{"/today", "/needs", "/runs", "/board",'
has AC2 "chiefd aliases the kanban path to the board mode" "$GO_WEB" '"/kanban": "/runs?view=board",'
has AC2 "chiefd keeps the static prefix on the page handler" "$GO_WEB" \
  'strings.HasPrefix(r.URL.Path, "/static/")'
has AC2 "every other path still answers through the API" "$GO_WEB" 'api.ServeHTTP(w, r)'
has AC2 "the static file handler is untouched" "$GO_WEB" 'mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {'
has AC2 "the fonts handler is untouched" "$GO_WEB" 'mux.HandleFunc("GET /static/fonts/", func(w http.ResponseWriter, r *http.Request) {'

# --- AC3: filter, selection, and scroll survive the switch -------------------
section "AC3 — one filter, one selection, one scroll per mode"

has AC3 "the page has one narrowed row set" "$APP" 'function runsRows(rows) {'
PAIRS="renderBoard:runsRows(rows)
renderTimeline:runsRows(rows)
boardBandRows:runsRows(rows)
renderKanban:boardBandRows(rows, key)
refreshTimeline:runsRows(runs)"
while IFS= read -r PAIR; do
  fn=${PAIR%%:*}; needle=${PAIR##*:}
  body=$(awk -v f="$fn" '$0 ~ "^(async )?function "f"\\(" {g=1} g {print} g && /^\}/ {exit}' "$APP")
  if printf '%s\n' "$body" | grep -Fq "$needle"; then
    row AC3 "$fn draws the shared row set" "$needle" "found" PASS
  else
    row AC3 "$fn draws the shared row set" "$needle" "the rule names no $needle" FAIL
  fi
done <<< "$PAIRS"
has AC3 "the shared filter narrows it" "$APP" 'const test = boardFilterTest();'
has AC3 "the chips narrow it too" "$APP" '&& (!runsValues.host || r.host === runsValues.host)'
has AC3 "the filter repaints every mode" "$APP" 'function paintRunsModes(rows) {'
has AC3 "the filter's repaint draws all three" "$APP" 'renderBoard(rows);'
has AC3 "one selected run is shared" "$APP" 'function markRunsSelection() {'
has AC3 "the mark reads the page's pick scope" "$APP" 'document.querySelectorAll("#view-runs [data-run-pick]");'
for cls in board-row kanban-card timeline-lane; do
  has AC3 "the $cls carries the pick" "$APP" "dataset.runPick = r.run_id"
done
has AC3 "each mode keeps its own scroll" "$APP" 'const runsScroll = { list: 0, board: 0, timeline: 0 };'
has AC3 "a switch saves the position" "$APP" 'function saveRunsScroll() {'
has AC3 "showing a mode restores it" "$APP" 'function restoreRunsScroll() {'
SWITCH=$(awk '/^function showRunsMode\(\) \{/,/^\}/' "$APP")
if printf '%s\n' "$SWITCH" | grep -Fq 'restoreRunsScroll();'; then
  row AC3 "the position returns last, on the shown panel" "restoreRunsScroll in showRunsMode" "found" PASS
else
  row AC3 "the position returns last, on the shown panel" "restoreRunsScroll in showRunsMode" "absent" FAIL
fi
GOTO=$(awk '/^function gotoView\(view\) \{/,/^\}/' "$APP")
if printf '%s\n' "$GOTO" | grep -Fq 'if (view !== "runs") saveRunsScroll();'; then
  row AC3 "leaving Runs through the rail saves it" "saveRunsScroll on rail leave" "found" PASS
else
  row AC3 "leaving Runs through the rail saves it" "saveRunsScroll on rail leave" "absent" FAIL
fi
count_is AC3 "the list region mounts" "$MOCK/runs-list.html" '<div class="list"' 1
count_is AC3 "the board region mounts" "$MOCK/runs-board.html" '<div class="board"' 1
count_is AC3 "the timeline region mounts" "$MOCK/runs-timeline.html" '<div class="axis"' 1

# --- AC4: four bands, one row per ticket, the row's fields -------------------
section "AC4 — Needs you, Running, Suspended, Done, one row per ticket"

BAND_ORDER='Needs you/Running/Suspended/Done/'
BAND_WORD_RE=${BAND_ORDER%/}
BAND_WORD_RE=${BAND_WORD_RE//\//|}
BANDS=$(awk '/^const RUNS_GROUPS = \[/,/^\];/' "$APP" \
  | sed -n 's/^  \["[a-z-]*", "\([^"]*\)".*/\1/p' | tr '\n' '/')
equals AC4 "the band words, in order" "$BAND_ORDER" "${BANDS}"
equals AC4 "the band table ships once" 1 "$(grep -cF 'const RUNS_GROUPS = [' "$APP")"
BAND_N=$(awk '/^const RUNS_GROUPS = \[/,/^\];/' "$APP" | grep -c '^  \["')
equals AC4 "the band table's rows" 4 "$BAND_N"
has AC4 "operator needs lead except shipped and stopped history" "$APP" '["needs-you", "Needs you", "stalled", (r) => waitsOnOperator(r)],'
has AC4 "live work follows" "$APP" '["running", "Running", "running",'
has AC4 "parked and waiting work is Suspended" "$APP" '["suspended", "Suspended", "suspended",'
has AC4 "the park's own state is in it" "$APP" 'key === "suspended";'
has AC4 "the queue is in it" "$APP" 'key === "new" || key === "waiting" || key === "queued"'
has AC4 "terminal and stopped history closes the list" "$APP" '["done", "Done", "done",'
has AC4 "the bands are the sort's bands" "$APP" 'const RUN_SORT_GROUPS = RUNS_GROUPS.map(([key]) => key);'
# Every served state lands in exactly one band.
STATES=$(awk '/^const RUNS_GROUPS = \[/,/^\];/' "$APP" | grep -o 'key === "[a-z_]*"' | sed 's/key === //; s/"//g' | sort -u | tr '\n' ' ')
for s in running claimed stalled new waiting queued suspended; do
  case " $STATES " in *" $s "*) row AC4 "the band table names $s" "$s" "found" PASS ;;
    *) row AC4 "the band table names $s" "$s" "absent" FAIL ;;
  esac
done
DONE_BAND=$(awk '/^const RUNS_GROUPS = \[/,/^\];/' "$APP" | sed -n '/"done", "Done"/,/^  }\],/p')
for s in completed failed stopped halted; do
  if printf '%s\n' "$DONE_BAND" | grep -qF "key === \"$s\""; then
    row AC4 "Done closes on the terminal state $s" "$s" "found" PASS
  else
    row AC4 "Done closes on the terminal state $s" "$s" "absent" FAIL
  fi
done
has AC4 "one row per ticket: superseded history folds" "$APP" \
  'return Array.from(out.values()).filter((r) => ticketCarrierRank(r) > 0);'
has AC4 "one row per ticket: live superseded rows stay" "$APP" \
  'if (foldLiveRow(r)) return 2;'
has AC4 "the fold feeds the one sort" "$APP" 'return sortRuns(ticketRows(rows));'
for CELL in 'el("span", "board-id mono", runKey(r))' \
            'el("span", "board-title", boardRowTitle(r))' \
            'el("span", "board-reason", runsReason(r))' 'el("span", "board-age", fmtAgeShort(runAgeReadTS(r)))'; do
  has AC4 "the row draws $CELL" "$APP" "$CELL"
done
# CDT-904 R5: the labelled phase cell — "phase plan", empty when the journal
# names no phase, so the column stands with the cell blank.
has AC4 "the row draws the labelled phase cell" "$APP" \
  'phaseCell(r)'
has AC4 "the row's state icon leads" "$APP" 'row.appendChild(stateIconNode(r));'
has AC4 "the row names the host" "$APP" 'const hostName = hostWord(r.host, "title");'
has AC4 "the host reads as the chip word" "$APP" 'el("span", "chip", hostName)'
has AC4 "the phase reads through the shared cell" "$APP" 'const phase = phaseCell(r, false);'

# --- AC5: no other page lists runs ------------------------------------------
section "AC5 — the Console page and its duplicate list are gone"

for DEAD in 'id="console"' 'id="ticket-groups"' 'data-region="runs-list"' \
            'id="console-toggles"' 'renderConsole(' 'renderConsoleToggles' 'function renderGroups('; do
  case "$DEAD" in
    'data-region="runs-list"')
      count_is AC5 "the runs-list region is the page's one" "$MOCK/runs-list.html" "$DEAD" 1 ;;
    *)
      hasnt AC5 "the shipped page ships no $DEAD" "$INDEX" "$DEAD"
      hasnt AC5 "app.js ships no $DEAD" "$APP" "$DEAD"
      ;;
  esac
done
has AC5 "the Console path redirects to the Runs page" "$APP" '"/console": "/runs",'
has AC5 "chiefd still answers the old Console path" "$GO_WEB" '"/console"'

# --- AC6: the lanes are cut into phases -------------------------------------
section "AC6 — one segment per lifecycle phase on the shared axis"

has AC6 "the lane is cut into phases" "$APP" 'function timelinePhases(r, evs, span, now) {'
has AC6 "the phase word is read from the record" "$APP" 'function timelinePhaseWord('
has AC6 "the segment carries the phase word" "$APP" 'el("span", "timeline-seg", seg.word)'
has AC6 "the segment names its phase for the checker" "$APP" 'node.dataset.phase = seg.word;'
has AC6 "the segment's tooltip carries phase, start, and duration" "$APP" \
  'function timelineSegTitle(seg) {'
has AC6 "the live run's last phase stays open to now" "$APP" \
  'last.open = WORKING_STATES.includes(runStateKey(r));'
has AC6 "a halt, park, resume, or ladder step is a dashed mark" "$APP" \
  'const TIMELINE_MARK_KINDS = ["run_halted", "run_suspended", "run_resumed", "repair"];'
has CDT-860 "a ladder step row wears its ladder/step word" "$APP" \
  'out.push({ at, word: timelineMarkWord(ev), kind: ev.kind });'
has CDT-860 "the ladder-step words are the page's table" "$APP" \
  'const TIMELINE_RECOVERY_WORDS = {'
has CDT-860 "the nudge step reads Nudge" "$APP" '"idle_turn:nudge": "Nudge",'
has CDT-860 "the question step asks the operator" "$APP" \
  'const TIMELINE_QUESTION_WORD = "Asked the operator";'
has CDT-860 "an unreadable observation words no ladder" "$APP" \
  'function timelineRecoveryObservation(raw) {'
has AC6 "the mark is its own segment" "$APP" 'el("span", "timeline-seg timeline-mark", mark.word)'
has AC6 "timeline marks do not paint label-sized boxes" "$APP" 'node.style.background = "transparent";'
has AC6 "timeline marks are hairline borders" "$APP" 'node.style.borderLeftWidth = "1px";'
has AC6 "a run with no phase history keeps one neutral bar" "$APP" \
  'el("span", "timeline-bar", stateForm(r, "triage"))'
has AC6 "no phase records means one real bar" "$APP" \
  'return [{ word: served, start: span.start, end: span.end,'
has AC6 "a retried attempt reads its own records" "$APP" 'timelineEvts.get(r.run_id)'
has AC6 "the lane set is the page's row set" "$APP" 'const list = runsRows(rows);'
has AC6 "the head counts the lanes it draws" "$APP" \
  '$("runs-count").textContent = String(runsRows(rows).length);'
has AC6 "the lanes draw through the page's one filter fold" "$APP" \
  'renderRunsFilters(rows);'
has AC6 "the axis is the page's shared window" "$APP" 'function timelineWindow(spans, now, choice) {'
has AC6 "a lane pick marks the shared pick and opens the run page" "$APP" \
  'pickRunsRun(pick.dataset.runPick, RUNS_PICK_PAGE)'
has AC6 "the open phase uses its clamped width and clears the right anchor" "$APP" \
  'node.style.right = "auto";'
has AC6 "a phase too narrow for its word keeps no padding" "$APP" \
  'node.classList.add("clip");'
has AC6 "the timeline defaults to the last 24 hours" "$APP" \
  'let timelineWindowChoice = "24h";'
has AC6 "the timeline window choices are bounded" "$APP" \
  'const TIMELINE_WINDOW_CHOICES = ["24h", "7d", "30d", "all"];'
has AC6 "the chosen window is independent of the event span" "$APP" \
  'function timelineWindow(spans, now, choice)'
has AC6 "the page head carries the window control" "$APP" \
  'data-timeline-window'
has AC6 "labels are measured before they paint" "$APP" \
  'measureText'
has AC6 "the window choice invalidates the mockup render" "$APP" \
  'timelineWindowChoice,'
has AC4 "post-release runs get operator titles" "$APP" \
  'Release watch ${'
has AC4 "the native setup probe keeps its probe key and title" "$APP" \
  'Setup probe (native runner)'
has AC4 "every native-host ticketless run keeps the probe key" "$APP" \
  'if (r.host === NATIVE_HOST) return PROBE_KEY;'

# --- AC7: Why it stopped is one readable line -------------------------------
section "AC7 — one plain line, and the excerpt under Last output"

has AC7 "the board's why is the page's one reader" "$APP" 'function runsWhy(r) {'
has AC7 "that reader is the plain-sentence reader" "$APP" 'return decisionWhy(r);'
# CDT-904 R5: the det drawer is retired, so the why line reaches the operator
# through the overlay (the reading) and the list's reason cell (the one line),
# with the full reading riding the cell's tooltip.
has AC7 "the why line lands in the overlay" "$APP" \
  '$("detail-why").textContent = decisionWhy(d);'
has AC7 "the reason cell is the run's one-line reading" "$APP" \
  'const reason = el("span", "board-reason", runsReason(r));'
has AC7 "the full reading rides the cell's tooltip" "$APP" \
  'if (stall) reason.title = stall;'
has AC7 "the card's why line is the same reading" "$APP" 'el("p", "kanban-why", kanbanWhy(r))'
hasnt AC7 "no line clamp clips the why body" "$CSS" '.detail-why { -webkit-line-clamp'
has AC7 "the overlay words the Last output fact" "$APP" \
  'pair(facts, "Last output", fmtAge('
has AC7 "the overlay's output pane is mounted" "$MOCK/run-detail-overlay.html" \
  '<div class="log"'
has AC7 "the output tail keeps the assistant's text lines" "$APP" 'cls: "out-msg"'
hasnt AC7 "no raw tool line reaches the why" "$APP" '"tool: "'

# --- AC8: the board is the same set as columns ------------------------------
section "AC8 — the columns are the shared bands, the cards are the tickets"

has AC8 "the columns come from the band table" "$APP" \
  'const BOARD_BANDS = RUNS_GROUPS.map(([key, word, iconKey]) => [key, word, iconKey]);'
has AC8 "the board draws every band" "$APP" \
  'for (const [key, word, iconKey] of BOARD_BANDS) {'
has AC8 "a column reads the shared narrowed set" "$APP" \
  'return runsRows(rows).filter((r) => boardColumnFor(r) === key);'
has AC8 "the column's band is the run's shared band" "$APP" 'return runGroupKey(r);'
has AC8 "an empty band keeps its column" "$APP" 'el("p", "kanban-empty"'
for CELL in 'el("span", "kanban-ticket", runKey(r))' 'el("span", "kanban-host", hostWord(r.host, "title"))' \
            'el("p", "kanban-title", title)' 'el("span", "kanban-meta-word", kanbanMeta(r))'; do
  has AC8 "the card draws $CELL" "$APP" "$CELL"
done
has AC8 "the card's why line is the same reading" "$APP" 'el("p", "kanban-why", kanbanWhy(r))'
has AC8 "a card pick marks the page's shared pick" "$APP" \
  'pickRunsRun(card.dataset.runPick, RUNS_PICK_PAGE)'
has AC8 "the shared pick is marked in every mode" "$APP" 'markRunsSelection();'
has AC8 "and the pick opens the run page" "$APP" 'await openDetail(runID);'
# CDT-904 R5: the list row answers the one pick seam, and the seam opens the
# overlay — the page's only detail surface. The side panel and its opener are
# gone from the shipped page.
count_is AC8 "every Runs surface runs the one pick seam" "$APP" \
  'pickRunsRun(pick.dataset.runPick, RUNS_PICK_PAGE);' 2
hasnt AC8 "no side-panel opener ships" "$APP" 'openBoardDrawer'
hasnt AC8 "the side panel ships no markup" "$INDEX" 'id="board-drawer"'
count_is AC8 "a row click opens the overlay" "$APP" 'await openDetail(runID);' 1
has AC8 "the seam ships once" "$APP" 'async function pickRunsRun(runID, answer) {'
count_is AC8 "the seam is the page's only pick opener" "$APP" 'pickRunsRun(' 4
hasnt AC8 "no renderer marks the pick itself" "$APP" 'classList.add("sel")'

# --- SPEC-064 AC7/AC8 (R5): the list is the approved mockup's list ----------
# docs/mockups/chief-journey/runs-list.html, the shape DRIVER-NOTE-904-R5-1
# names: a full-width list with no persistent side panel, the row's one-line
# reason right-aligned before a labelled phase, the host pill, the real age
# last, the view switch and Filter in the page header, and the footer hint.
section "AC7/AC8 (R5) — the runs list matches runs-list.html"

count_is AC7 "the page ships no side panel" "$INDEX" 'board-det' 0
hasnt AC7 "the sheet ships no side-panel rule" "$CSS" ".board-det {"
has AC7 "the list fills the content box" "$CSS" '.list{flex:1;overflow:hidden}'
has AC7 "the scope switch rides the head row" "$MOCK/runs-list.html" \
  '<div class="modes">'
# The four aligned columns: the reason ends the title group on the right, the
# labelled phase, host, and age follow in the grid's fixed columns, so a row
# with no chip leaves its cell empty and shifts nothing.
for LABEL in 'board-col-reason", "Reason' 'board-col-phase", "Phase' \
  'board-col-host", "Host' 'board-col-age", "Age'; do
  has AC7 "the label row names ${LABEL##*\", \"}" "$APP" "el(\"span\", \"$LABEL\")"
done
has AC7 "the label row rides above the first group" "$APP" \
  'host.appendChild(boardColHead());'
# CDT-904 R6 (AC7 at 390 px): the phone keeps every labelled column. The row
# folds onto two lines — the icon, the key, the title, and the age on the head
# line, the reason, the labelled phase, and the host pill on the second — and the
# label row mirrors the fold, so the phone's list reads the same four columns as
# the desktop's. The measured proof (the labels visible, the phase word whole)
# rides test-chief-live-data.sh's AC7 at 1440, 1280, and 390, and the geometry
# gate measures the same law at the phone's own frame.
# The mockup's `.ph` is nowrap only (docs/mockups/chief-journey/runs-list.html:5):
# the phase cell declares no clip, so the column carries the phase's whole word.
PH_RULE=$(grep -o '\.row \.ph{[^}]*}' "$CSS" | head -1)
if printf '%s\n' "$PH_RULE" | grep -qE 'overflow: hidden|text-overflow'; then
  row AC7 "the phase cell ships the mockup's nowrap, no clip" \
    "no overflow: hidden, no text-overflow" "a clip is declared" FAIL
else
  row AC7 "the phase cell ships the mockup's nowrap, no clip" \
    "no overflow: hidden, no text-overflow" "nowrap only" PASS
fi
if ! printf '%s\n' "$PH_RULE" | grep -qF 'white-space:nowrap'; then
  row AC7 "the phase cell keeps the mockup's one line" "white-space:nowrap" \
    "absent" FAIL
else
  row AC7 "the phase cell keeps the mockup's one line" "white-space:nowrap" \
    "found" PASS
fi
has AC7 "the gate measures the phone's labelled columns" "$CONF/geometry.js" \
  '"ds-phone-runs-list-columns"'
has AC7 "the gate breaks the phone's labelled columns" "$CONF/check-geometry.sh" \
  'DS_PHONE_RUNS_TOKENS="ds-phone-runs-list-columns"'
has AC7 "the phone's frame owes the labelled columns" "$CONF/check-geometry.sh" \
  'Runs/390-frame|Detail/390-frame) base="$base ds-phone-runs-list-columns"'
has AC7 "a hostless row leaves the host cell empty" "$APP" \
  'if (hostName) host.appendChild(el("span", "chip", hostName));'
# R1: the age column is the served stamp's own age word.
has AC7 "the age cell reads the served stamp" "$APP" \
  'row.appendChild(el("span", "board-age", fmtAgeShort(runAgeReadTS(r))));'
# DRIVER-RULING-904-RENDER-1 (D4): the list, the overlay's clock, and the facts
# all read ONE age source — the newer of the progress stamp and the heartbeat.
has AC7 "one age source reads progress and heartbeat" "$APP" \
  'function runAgeSourceTS(r) {'
for SRC in 'progressTS.get(r.run_id)' 'r.last_heartbeat_ts'; do
  if awk '/^function runAgeSourceTS/,/^}/' "$APP" | grep -qF "$SRC"; then
    row AC7 "the age source reads the newer stamp" "$SRC" "found" PASS
  else
    row AC7 "the age source reads the newer stamp" "$SRC" "absent" FAIL
  fi
done
# The footer hint line, with the dynamic count and the page's two keys.
for HINT in '${n} run${n === 1 ? "" : "s"}' \
  ' · click a row to open the run detail in place · ' \
  ' opens the selected row · ' ' runs a ticket' \
  'el("kbd", "", "↵")' 'el("kbd", "", "⌘K")'; do
  has AC7 "the footer hint carries $HINT" "$APP" "$HINT"
done
has AC7 "the hint mounts under the rows" "$MOCK/runs-list.html" \
  '>8 runs · click a row to open the run detail in place · <kbd>↵</kbd>'
has AC8 "an empty list hides the hint" "$APP" 'foot.hidden = n === 0;'
has AC8 "a band with no row draws no head" "$APP" \
  'if (group.length) groups.push([word, iconKey, group]);'
has AC8 "the Active scope drops the Done band" "$APP" \
  'if (key === "done" && boardFilter === "active") continue;'
# SPEC-064 AC8, as amended by DRIVER-RULING-904-RENDER-1 (D3): the row's title
# cell shows the subject on ONE line and ellipsizes the tail, as the artboard's
# `.ti` cell does (docs/mockups/chief-linear/ui.css). The whole subject rides the
# row's tooltip; the row pays the 36 px token as its floor. The measured proof —
# the snapshot's >80-char subject on one painted line, ellipsized, with no
# clipped glyph, at 1440, 1280, and 390 — rides test-chief-live-data.sh's AC8.
TI_RULE=$(grep -o '\.row \.ti{[^}]*}' "$CSS" | head -1)
for DECL in 'white-space:nowrap' 'overflow:hidden' 'text-overflow:ellipsis'; do
  if printf '%s\n' "$TI_RULE" | grep -qF "$DECL"; then
    row AC8 "the row title cell truncates to one line" "$DECL" "found" PASS
  else
    row AC8 "the row title cell truncates to one line" "$DECL" "absent" FAIL
  fi
done
if printf '%s\n' "$TI_RULE" | grep -qF 'white-space:normal'; then
  row AC8 "the row title cell ships no wrap rule" "no white-space: normal" \
    "present" FAIL
else
  row AC8 "the row title cell ships no wrap rule" "no white-space: normal" \
    "absent" PASS
fi
has AC8 "the full subject rides the row's tooltip" "$APP" \
  'title.title = boardRowTitle(r);'
has AC8 "the row's subject is the unclipped title" "$APP" \
  'function boardRowTitle(r) {'
hasnt AC8 "the row ships no clipped tooltip" "$APP" \
  'title.title = clip(boardSubjectFull(r), 240);'
has AC8 "the row's key cell is the untitled fallback" "$APP" \
  'const id = el("span", "board-id mono", runKey(r));'
has AC8 "the live key cell keeps the CSS row selector" "$CSS" \
  'body[data-cdt904-live="true"][data-view="runs"][data-screen="desktop"][data-runs-mode="list"] .row .id,'
has AC8 "the live key cell keeps the CSS board-id geometry" "$CSS" \
  'body[data-cdt904-live="true"][data-view="runs"][data-screen="desktop"][data-runs-mode="list"] .board-id{width:120px;flex:none;white-space:nowrap;overflow:visible;text-overflow:clip}'
hasnt AC8 "the live key cell has no JavaScript geometry styler" "$APP" 'styleReadableRunId'
# The geometry gate carries the R5 shape: the head row is the one control row,
# and the list's labelled columns are measured with a synthetic self-test.
has AC7 "the gate measures the head row's one control row" \
  "$CONF/geometry.js" '"runs-filter-ends-the-toolbar"'
has AC7 "the gate measures the list's labelled columns" \
  "$CONF/geometry.js" '"ds-runs-list-columns"'
has AC7 "the self-test breaks the column law" \
  "$CONF/check-geometry.sh" 'ds-runs-list-columns'

# --- AC9: chief-linear tokens, light and dark -------------------------------
section "AC10 — three modes, light and dark, 1440x900, bytes only"

# ihdr, md5, and run_shot come from test-shots-lib.sh (sourced at the head).
if [ "$RENDERS" != "1" ]; then
  row AC10 "the render set" "6 PNGs at 1440x900" "skipped (CHIEF_RUNS_RENDERS=0)" SKIP
elif [ ! -x "$DOCKER_BIN" ]; then
  row AC10 "the sanctioned renderer" "$DOCKER_BIN runs $IMAGE" "the client is absent" FAIL
elif ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC10 "the sanctioned renderer" "$IMAGE runs chromium" "the pinned image is absent" FAIL
else
  for T in pngtopnm pnmcut pnmtopng pnmfile; do
    command -v "$T" >/dev/null 2>&1 || die "$T is absent — the crop is a netpbm pass (the container ships none)"
  done
  ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
  if [ -z "$ROOT" ]; then
    row AC10 "the render lane needs the repo" "the fixed container-I/O folder" "no git checkout" FAIL
  else
    IO="$ROOT/.cache/docker-io/test-chief-runs"
    if ! mkdir -p "$IO"; then
      row AC10 "the render lane stages" "$IO is writable" "cannot create $IO" FAIL
    elif ! mkdir -p "$RENDER_DIR"; then
      row AC10 "the render lane writes" "$RENDER_DIR is writable" "cannot create $RENDER_DIR" FAIL
    else
      if ! find "$IO" -mindepth 1 -maxdepth 1 -exec rm -rf {} +; then
        row AC10 "the render lane clears its I/O folder" "$IO is emptied" "cannot clear $IO" FAIL
      fi
      printf 'rendering into %s (bytes only: file, size, IHDR, md5sum)\n' "$RENDER_DIR"
      # The stage's screen name, one per Runs mode (render-boot.js maps each to
      # the page's own setRunsMode): Runs=/runs?view=list Kanban=board
      # Timeline=timeline.
      for SCR in Runs Kanban Timeline; do
        SD="$IO/$SCR"
        if ! bash "$CONF/stage.sh" render "$SCR" "$SD" >"$IO/stage.log" 2>&1; then
          sed -n '1,10p' "$IO/stage.log" >&2
          row AC10 "stage $SCR" "the page stages" "stage.sh failed" FAIL
          continue
        fi
        for TH in light dark; do
          CAP="$SD/$SCR-$TH-cap.png"
          PNG="$RENDER_DIR/runs-$SCR-$TH.png"
          if ! run_shot "$SD" "$SCR" "$TH" "" "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
            && grep -q "Permission denied" "$IO/$SCR-$TH.log" 2>/dev/null; then
            # A rootless daemon maps the host uid to a subuid, which the capture
            # mount denies. Inside such a container, root is the daemon's owner.
            # One retry, only for that cause.
            run_shot "$SD" "$SCR" "$TH" "" "0:0"
          fi
          if [ -s "$CAP" ]; then
            if bash "$CROP" "$CAP" "$PNG" 1440 900 >"$IO/crop.log" 2>&1; then
              KIND=$(file -b "$PNG")
              SIZE=$(wc -c <"$PNG" | tr -d ' ')
              DIM=$(ihdr "$PNG")
              case "$KIND" in *PNG*) PNGOK=1 ;; *) PNGOK=0 ;; esac
              if [ "$DIM" = "1440x900" ] && [ "$PNGOK" = "1" ] && [ "$SIZE" -gt 20000 ]; then
                row AC10 "$SCR ($TH)" "PNG 1440x900, bytes" "$DIM, $SIZE B" PASS
              else
                row AC10 "$SCR ($TH)" "PNG 1440x900, bytes" "$KIND $DIM, $SIZE B" FAIL
              fi
            else
              sed -n '1,6p' "$IO/crop.log" >&2
              row AC10 "$SCR ($TH)" "the crop to 1440x900" "crop-shot.sh failed" FAIL
            fi
          else
            sed -n '1,8p' "$IO/$SCR-$TH.log" >&2
            row AC10 "$SCR ($TH)" "chromium writes a capture" "chromium wrote none" FAIL
          fi
        done
      done
      # Each light/dark pair must differ: the theme reaches the page's paint.
      for SCR in Runs Kanban Timeline; do
        L="$RENDER_DIR/runs-$SCR-light.png"
        D="$RENDER_DIR/runs-$SCR-dark.png"
        if [ -f "$L" ] && [ -f "$D" ]; then
          ML=$(md5 "$L"); MD=$(md5 "$D")
          if [ "$ML" != "$MD" ]; then
            row AC10 "$SCR light differs from dark" "two distinct paints" "${ML:0:8}/${MD:0:8}" PASS
          else
            row AC10 "$SCR light differs from dark" "two distinct paints" "identical md5" FAIL
          fi
        else
          row AC10 "$SCR light differs from dark" "two distinct paints" "a PNG is missing" FAIL
        fi
      done
      if git -C "$ROOT" status --porcelain | grep -qE '\.png$'; then
        row AC10 "no PNG lands in the repo" "the render dir only" "a PNG is in git status" FAIL
      else
        row AC10 "no PNG lands in the repo" "the render dir only" "$RENDER_DIR" PASS
      fi
    fi
  fi
fi

# --- The painted page (AC1, AC5): the DOM the browser holds -----------------
section "AC1 — the painted page shows one mode of one Runs page"

PSD=""
if [ "$DOM" != "1" ]; then
  row AC1 "the painted page" "one Runs head, one region" "skipped (CHIEF_RUNS_DOM=0)" SKIP
elif ! command -v "$DOCKER_BIN" >/dev/null 2>&1 || ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC1 "the painted page" "$IMAGE paints the page" "the sanctioned container is absent" FAIL
else
  DROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || DROOT=""
  if [ -z "$DROOT" ]; then
    row AC1 "the painted page" "the fixed container-I/O folder" "no git checkout" FAIL
  else
    IO="$DROOT/.cache/docker-io/test-chief-runs"
    PSD="$IO/Painted"
    mkdir -p "$IO"
    find "$IO/Painted" -mindepth 1 -maxdepth 1 -exec rm -rf {} + 2>/dev/null
  if ! bash "$CONF/stage.sh" render Runs "$PSD" >"$IO/paint-stage.log" 2>&1; then
    sed -n '1,8p' "$IO/paint-stage.log" >&2
    row AC1 "the page stages" "the shipped page stages" "stage.sh failed" FAIL
  else
    DUMP=$("$DOCKER_BIN" run --rm --network=none --user "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
      --read-only --tmpfs /tmp -e HOME=/tmp -v "$PSD:/work" "$IMAGE" \
      chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
      --allow-file-access-from-files --user-data-dir=/tmp/p --virtual-time-budget=3000 \
      --enable-logging=stderr \
      --dump-dom "file:///work/index.html?theme=light" 2>"$IO/dump.log")
    if [ -z "$DUMP" ]; then
      sed -n '1,8p' "$IO/dump.log" >&2
      row AC1 "chromium paints the page" "a DOM dump" "the dump was empty" FAIL
    else
      pcount() { # needle want check
        local got
        got=$(printf '%s' "$DUMP" | grep -o -F -- "$1" | wc -l | tr -d ' ')
        if [ "$got" = "$2" ]; then
          row AC1 "$3" "exactly $2" "$got" PASS
        else
          row AC1 "$3" "exactly $2" "$got" FAIL
        fi
      }
      pcount '<header class="runs-head page-head"' 1 "the page paints one Runs head"
      pcount '<div class="list" data-region="runs-list" data-view="list"' 1 "the page paints one visible runs-list region"
      pcount 'data-runs-modes' 1 "the head paints one mode switch"
      pcount 'data-runs-mode-panel=' 3 "the region holds three mode panels"
      pcount 'id="runs-run-ticket"' 1 "the head paints the Run a ticket verb"
      pcount 'data-run-ticket-open' 4 "the page carries four seam verbs"
      pcount 'id="ticket-groups"' 0 "the Console's list is gone from the DOM"
      pcount 'id="console"' 0 "the Console view is gone from the DOM"
      # CDT-904 R5: the painted list is the mockup's list — full width, no side
      # panel, the labelled column row above the first group, and the footer
      # hint under the rows.
      pcount 'board-det' 0 "the painted page carries no side panel"
      pcount 'class="board-cols"' 1 "the list paints its labelled column row"
      NREASON=$(printf '%s' "$DUMP" | grep -o -F -- 'class="board-reason"' | wc -l | tr -d ' ')
      if [ "${NREASON:-0}" -ge 1 ]; then
        row AC7 "each row paints its one-line reason cell" "at least 1" "$NREASON" PASS
      else
        row AC7 "each row paints its one-line reason cell" "at least 1" "0" FAIL
      fi
      ORDER=$(printf '%s' "$DUMP" | grep -o -E -- \
        'class="board-cols"|class="board-grp"' | head -1)
      if [ "$ORDER" = 'class="board-cols"' ]; then
        row AC7 "the label row rides above the first group" "board-cols first" \
          "$ORDER" PASS
      else
        row AC7 "the label row rides above the first group" "board-cols first" \
          "${ORDER:-none}" FAIL
      fi
      if printf '%s' "$DUMP" | grep -qF -- 'id="runs-foot" class="runs-foot" hidden'; then
        row AC7 "the fixture's empty list hides the footer hint" "hidden" \
          "hidden" PASS
      elif printf '%s' "$DUMP" | grep -qF -- 'id="runs-foot" class="runs-foot"'; then
        row AC7 "the list paints the footer hint" "the hint line" "present" PASS
      else
        row AC7 "the list paints the footer hint" "the hint line" "absent" FAIL
      fi
      # The painted page is the shipped app.js running, so a boot-time throw
      # (a table read before it is declared, a missing function) fails here
      # rather than leaving six identical blank renders further down.
      if grep -q "Uncaught" "$IO/dump.log"; then
        BOOT=$(grep -o 'Uncaught[^"]*' "$IO/dump.log" | head -1)
        row AC1 "the page boots clean" "no uncaught throw" "$BOOT" FAIL
      else
        row AC1 "the page boots clean" "no uncaught throw" "none" PASS
      fi
      # All three modes are painted in place on the one page: the list rows,
      # the board's cards, and the timeline's lanes are in the same DOM.
      for NEEDLE in 'class="board-row' 'class="kanban-card' 'class="timeline-lane'; do
        N=$(printf '%s' "$DUMP" | grep -o -F -- "$NEEDLE" | wc -l | tr -d ' ')
        if [ "$N" -ge 1 ]; then
          row AC1 "the DOM carries the mode's rows ($NEEDLE)" "at least 1" "$N" PASS
        else
          row AC1 "the DOM carries the mode's rows ($NEEDLE)" "at least 1" "0" FAIL
        fi
      done
      BODY=$(printf '%s' "$DUMP" | grep -o '<body[^>]*>' | head -1)
      if printf '%s' "$BODY" | grep -q 'data-view="runs"' \
        && printf '%s' "$BODY" | grep -q 'data-runs-mode="list"'; then
        row AC1 "the body names the view and the mode that are up" \
          'data-view="runs" data-runs-mode="list"' "on the body tag" PASS
      else
        row AC1 "the body names the view and the mode that are up" \
          'data-view="runs" data-runs-mode="list"' "$BODY" FAIL
      fi
      pcount 'data-runs-mode="list"' 2 "the body and the List tab name the mode"
      BANDS=$(printf '%s' "$DUMP" | grep -oE "(${BAND_WORD_RE})<span class=\"n\">[0-9]+</span>" | sed -E 's/<span.*//' | tr '\n' '/')
      if [ "$BANDS" = "$BAND_ORDER" ]; then
        row AC4 "each visible band keeps its own name and order" \
          "$BAND_ORDER" "$BANDS" PASS
      else
        row AC4 "each visible band keeps its own name and order" \
          "$BAND_ORDER" "${BANDS:-none}" FAIL
      fi
    fi
  fi
  # AC6 on the SHAPE live chiefd serves. The staged fixture serves the current
  # phase at the TOP level of the run row (chief.RunStatus.Phase — the recorded
  # pair lives in fixture.json provenance.served_phase), which is the only phase
  # source a live page has: a live run_progress payload carries last_output_ts
  # alone. cdt-672 is served one rung past the last phase its payload rows name
  # (QA past Tech Lead review) and cdt-671's payload rows name no phase at all,
  # so the painted lanes below can only come from the row's own phase field.
  PTD="$IO/PaintedTimeline"
  mkdir -p "$PTD"
  find "$PTD" -mindepth 1 -maxdepth 1 -exec rm -rf {} + 2>/dev/null
  if ! bash "$CONF/stage.sh" render Timeline "$PTD" >"$IO/phase-stage.log" 2>&1; then
    sed -n '1,8p' "$IO/phase-stage.log" >&2
    row AC6 "the timeline page stages" "the shipped page stages" "stage.sh failed" FAIL
  else
    TDUMP=$("$DOCKER_BIN" run --rm --network=none --user "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
      --read-only --tmpfs /tmp -e HOME=/tmp -v "$PTD:/work" "$IMAGE" \
      chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
      --allow-file-access-from-files --user-data-dir=/tmp/tp --virtual-time-budget=3000 \
      --dump-dom "file:///work/index.html?theme=light" 2>"$IO/phase-dump.log")
    if [ -z "$TDUMP" ]; then
      sed -n '1,8p' "$IO/phase-dump.log" >&2
      row AC6 "chromium paints the lanes" "a DOM dump" "the dump was empty" FAIL
    else
      # The dump inlines the sheet, the app, and the fixture, so a run id appears
      # in the head as well as in the page. A record between two closing anchors
      # carries at most one lane, and the lane's own pick attribute is the key.
      lane_of() { # run-key -> that lane's own markup
        printf '%s' "$TDUMP" | awk -v RS='</a>' -v k="$1" '
          { i = index($0, "<a class=\"timeline-lane run-link")
            if (i > 0 && index(substr($0, i), "data-run=\"" k "\"") > 0) {
              print substr($0, i); exit } }'
      }
      RUNGLANE=$(lane_of cdt-672-web-ui-v2)
      QUIETLANE=$(lane_of cdt-671-progress-signal)
      if printf '%s' "$RUNGLANE" | grep -qF 'data-phase="qa"'; then
        row AC6 "the running lane shows the phase the ROW serves" \
          'data-phase="qa" (top-level, past the payload rows)' "in the lane" PASS
      else
        row AC6 "the running lane shows the phase the ROW serves" \
          'data-phase="qa" (top-level, past the payload rows)' \
          "$(printf '%s' "$RUNGLANE" | grep -o 'data-phase="[^"]*"' | tr '\n' ' ')" FAIL
      fi
      if printf '%s' "$RUNGLANE" | grep -qE 'class="timeline-seg cur open[^"]*"[^>]*data-phase="qa"'; then
        row AC6 "the served phase is the lane's open current segment" \
          'class="timeline-seg cur open" data-phase="qa"' "found" PASS
      else
        row AC6 "the served phase is the lane's open current segment" \
          'class="timeline-seg cur open" data-phase="qa"' \
          "$(printf '%s' "$RUNGLANE" | grep -o 'class="timeline-seg[^"]*"[^>]*data-phase="qa"' | head -1)" FAIL
      fi
      # Every phase the plot has room for is a box of its own, in order.
      for PH in scope plan build; do
        if printf '%s' "$RUNGLANE" | grep -qF "data-phase=\"$PH\""; then
          row AC6 "the running lane keeps its payload phase $PH" "in the lane" "found" PASS
        else
          row AC6 "the running lane keeps its payload phase $PH" "in the lane" "absent" FAIL
        fi
      done
      # The phase the served phase overtook at the same instant has no span left,
      # so it paints no box: a box for it would be room bought from a neighbour,
      # and the geometry law is that no painted box crosses a sibling.
      if printf '%s' "$RUNGLANE" | grep -qF 'data-phase="tech lead review"'; then
        row AC6 "a phase with no room left paints no box" "no .timeline-seg box" \
          "$(printf '%s' "$RUNGLANE" | grep -o 'data-phase=\"[^\"]*\"' | tr '\n' ' ')" FAIL
      else
        row AC6 "a phase with no room left paints no box" "no .timeline-seg box" "none" PASS
      fi
      # The open phase is the lane's last box, on the plot's right edge.
      LASTSEG=$(printf '%s' "$RUNGLANE" | grep -o 'class="timeline-seg[^"]*"[^>]*data-phase="[^"]*"' | tail -1)
      if printf '%s' "$LASTSEG" | grep -qE 'class="timeline-seg cur open'; then
        row AC6 "the lane's last box is the open current phase" \
          'the last .timeline-seg is cur + open' "the QA box" PASS
      else
        row AC6 "the lane's last box is the open current phase" \
          'the last .timeline-seg is cur + open' "${LASTSEG:-none}" FAIL
      fi
      # A lane the journal cut wears its phases, never one state-only bar.
      if printf '%s' "$RUNGLANE" | grep -qF 'class="timeline-bar"'; then
        row AC6 "a phase-cut lane paints no state-only bar" "no .timeline-bar" "found one" FAIL
      else
        row AC6 "a phase-cut lane paints no state-only bar" "no .timeline-bar" "none" PASS
      fi
      if printf '%s' "$QUIETLANE" | grep -qF 'data-phase="build"'; then
        row AC6 "a row whose payload names no phase is cut by its own phase" \
          'data-phase="build" from the served row' "in the lane" PASS
      else
        row AC6 "a row whose payload names no phase is cut by its own phase" \
          'data-phase="build" from the served row' \
          "$(printf '%s' "$QUIETLANE" | grep -o 'data-phase="[^"]*"' | tr '\n' ' ')" FAIL
      fi
      LANES=$(printf '%s' "$TDUMP" | grep -o 'class="timeline-lane' | wc -l | tr -d ' ')
      if [ "$LANES" -ge 1 ]; then
        row AC6 "the timeline mode paints its lanes" "at least 1 lane" "$LANES" PASS
      else
        row AC6 "the timeline mode paints its lanes" "at least 1 lane" "0" FAIL
      fi
    fi
  fi
  fi
fi

# --- AC2 live: the served routes --------------------------------------------
section "AC2 — chiefd serves every path, and 404s the rest"

if [ "$LIVE" != "1" ]; then
  row AC2 "the served route table" "200 / 404 as listed" "skipped (CHIEF_RUNS_LIVE=0)" SKIP
elif ! command -v go >/dev/null 2>&1; then
  row AC2 "the served route table" "200 / 404 as listed" "no go toolchain" FAIL
else
  WORK=$(mktemp -d "${TMPDIR:-/tmp}/chief-runs.XXXXXX") \
    || die "cannot create a temp dir under ${TMPDIR:-/tmp}"
  chiefd_install_trap
  if ! ( cd "$PLANE" && CGO_ENABLED=0 go build -o "$WORK/chiefd" ./cmd/chiefd ) >"$WORK/build.log" 2>&1; then
    sed -n '1,20p' "$WORK/build.log" >&2
    row AC2 "chiefd builds" "the binary builds" "the build failed" FAIL
  else
    PORT=$(chiefd_free_port 21000 21899)
    chiefd_spawn_served "$WORK" "$PORT" "$WORK/journal.db" "$WORK/chiefd.log"
    # A bounded start: every path out of this loop carries the same deadline.
    # A URL that answers while this lane's chiefd is already gone is a foreign
    # server on the port, and the served rows never read it.
    chiefd_wait_ready "$PORT"
    if [ "$READY" != "1" ]; then
      sed -n '1,10p' "$WORK/chiefd.log" >&2
      row AC2 "chiefd serves on loopback" "the API answers" "$CHIEFD_READY_NOTE" FAIL
      chiefd_stop
    else
      code() { curl -s -o "$WORK/body.out" -w '%{http_code}' "http://127.0.0.1:$PORT$1"; }
      for P in /runs "/runs?view=list" "/runs?view=board" "/runs?view=timeline" "/runs?view=bogus" \
               /needs /chat /today / /board /timeline /console /route /summary /triage /kanban; do
        C=$(code "$P")
        if [ "$C" = "200" ]; then
          row AC2 "GET $P" "200" "$C" PASS
        else
          row AC2 "GET $P" "200" "$C" FAIL
        fi
      done
      for P in /nope /needs/extra /v1/nothing; do
        C=$(code "$P")
        if [ "$C" = "404" ]; then
          row AC2 "GET $P (outside the table)" "404" "$C" PASS
        else
          row AC2 "GET $P (outside the table)" "404" "$C" FAIL
        fi
      done
      # The page a served mode carries is the one Runs page.
      code "/runs?view=timeline" >/dev/null
      if grep -Fq 'data-page-head="runs"' "$WORK/body.out" \
        && grep -Fq 'data-runs-mode-panel="timeline"' "$WORK/body.out"; then
        row AC2 "GET /runs?view=timeline serves the one page" "the Runs head and the lane panel" "found" PASS
      else
        row AC2 "GET /runs?view=timeline serves the one page" "the Runs head and the lane panel" "the body names neither" FAIL
      fi
      # The API prefixes keep their handlers.
      C=$(code /v1/runs)
      if [ "$C" = "200" ] && grep -qF '{"runs":' "$WORK/body.out"; then
        row AC2 "GET /v1/runs keeps its handler" "200 and a run payload" "$C, a payload" PASS
      else
        row AC2 "GET /v1/runs keeps its handler" "200 and a run payload" "$C" FAIL
      fi
      C=$(code /static/app.js)
      if [ "$C" = "200" ] && grep -qF 'function showRunsMode()' "$WORK/body.out"; then
        row AC2 "GET /static/app.js keeps its handler" "200 and the shipped app" "$C, the app" PASS
      else
        row AC2 "GET /static/app.js keeps its handler" "200 and the shipped app" "$C" FAIL
      fi
      chiefd_stop
    fi
  fi
fi

printf '\nchief-runs: %d row(s) pass, %d fail\n' "$PASS" "$FAILS"
[ "$FAILS" -eq 0 ] || exit 1
echo "chief-runs: PASS — the one Runs page holds (AC1-AC10)"
