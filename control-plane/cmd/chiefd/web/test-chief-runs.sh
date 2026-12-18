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
UI_CSS="$ROOT/docs/mockups/chief-linear/ui.css"
INDEX="$WEB/index.html"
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

row() { # ac check expected actual verdict
  printf "$ROWFMT" "$1" "$2" "$3" "$4" "$5"
  if [ "$5" = "FAIL" ]; then FAILS=$((FAILS + 1)); else PASS=$((PASS + 1)); fi
}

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

count_is AC1 "one Runs page header" "$INDEX" 'data-page-head="runs"' 1
count_is AC1 "one runs-list region" "$INDEX" 'data-region="runs-list"' 1
count_is AC1 "three mode panels in that region" "$INDEX" 'data-runs-mode-panel=' 3
count_is AC1 "the list panel" "$INDEX" 'data-runs-mode-panel="list"' 1
count_is AC1 "the board panel" "$INDEX" 'data-runs-mode-panel="board"' 1
count_is AC1 "the timeline panel" "$INDEX" 'data-runs-mode-panel="timeline"' 1
count_is AC1 "the head mounts the switch once" "$INDEX" '<i data-head="modes"></i>' 1
RUNS_HEAD=$(awk '/<header class="runs-head page-head"/,/<\/header>/' "$INDEX")
equals AC1 "the Runs head mounts one verb and one breadcrumb" "1 1" \
  "$(printf '%s\n' "$RUNS_HEAD" | grep -cF '<i data-head="verb"></i>') $(printf '%s\n' "$RUNS_HEAD" | grep -cF '<i data-head="crumb"></i>')"
has AC1 "the switch fragment names one path per mode" "$APP" \
  '<a class="tab" href="/runs?view=list" data-runs-mode="list">List</a>'
has AC1 "the switch offers Board" "$APP" '<a class="tab" href="/runs?view=board" data-runs-mode="board">Board</a>'
has AC1 "the switch offers Timeline" "$APP" '<a class="tab" href="/runs?view=timeline" data-runs-mode="timeline">Timeline</a>'
has AC1 "the modes are one table" "$APP" 'const RUNS_MODE_PATHS = Object.fromEntries('
has AC1 "the URL table is the mode table, spelled once" "$APP" \
  'RUNS_MODES.map(([mode, , path]) => [mode, path]),'
has AC1 "the table is the shell's page table's one Runs row" "$APP" \
  '{ head: "runs-head", page: "runs", title: "Runs", crumb: true, modes: true,'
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
has AC1 "the rail stays on Runs in every mode" "$APP" 'const RAIL_ROW = { runs: "runs", detail: "runs" };'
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
count_is AC3 "the three panels carry their own scroller" "$INDEX" 'class="board-list runs-scroll"' 1
count_is AC3 "the board's scroller" "$INDEX" 'class="kanban-layout runs-scroll"' 1
count_is AC3 "the timeline's scroller" "$INDEX" 'class="timeline-frame runs-scroll"' 1

# --- AC4: four bands, one row per ticket, the row's fields -------------------
section "AC4 — Needs you, Running, Suspended, Done, one row per ticket"

BANDS=$(awk '/^const RUNS_GROUPS = \[/,/^\];/' "$APP" \
  | sed -n 's/^  \["[a-z-]*", "\([^"]*\)".*/\1/p' | tr '\n' '/')
equals AC4 "the band words, in order" "Needs you/Running/Suspended/Done/" "${BANDS}"
equals AC4 "the band table ships once" 1 "$(grep -cF 'const RUNS_GROUPS = [' "$APP")"
BAND_N=$(awk '/^const RUNS_GROUPS = \[/,/^\];/' "$APP" | grep -c '^  \["')
equals AC4 "the band table's rows" 4 "$BAND_N"
has AC4 "needs_operator leads" "$APP" '["needs-you", "Needs you", "stalled", (r) => r.needs_operator === true],'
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
has AC4 "one row per ticket: the superseded attempt is folded" "$APP" \
  'rows.filter((r) => !r.superseded_by)'
has AC4 "the fold feeds the one sort" "$APP" 'return sortRuns(ticketRows(rows));'
for CELL in 'el("span", "board-id mono", runKey(r))' 'el("span", "board-title", boardTitle(r))' \
            'el("span", "board-state", runsMeta(r))' 'el("span", "board-age", fmtAgeShort(r.last_heartbeat_ts))'; do
  has AC4 "the row draws $CELL" "$APP" "$CELL"
done
has AC4 "the row's state icon leads" "$APP" 'row.appendChild(stateIconNode(r));'
has AC4 "the row names the host" "$APP" 'const host = hostWord(r.host, "title");'
has AC4 "the host reads as the chip word" "$APP" 'el("span", "chip", host)'
has AC4 "the phase reads on the row" "$APP" 'if (r.phase) return r.phase;'

# --- AC5: no other page lists runs ------------------------------------------
section "AC5 — the Console page and its duplicate list are gone"

for DEAD in 'id="console"' 'id="ticket-groups"' 'data-region="runs-list"' \
            'id="console-toggles"' 'renderConsole(' 'renderConsoleToggles' 'function renderGroups('; do
  case "$DEAD" in
    'data-region="runs-list"')
      count_is AC5 "the runs-list region is the page's one" "$INDEX" "$DEAD" 1 ;;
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
has AC6 "a halt, park, or resume is a dashed mark" "$APP" \
  'const TIMELINE_MARK_KINDS = ["run_halted", "run_suspended", "run_resumed"];'
has AC6 "the mark is its own segment" "$APP" 'el("span", "timeline-seg timeline-mark", mark.word)'
has AC6 "the dashed rule is the mark's CSS" "$CSS" 'border-left: 1px dashed var(--t3);'
has AC6 "a run with no phase history keeps one neutral bar" "$APP" \
  'el("span", "timeline-bar", stateForm(r, "triage"))'
has AC6 "no phase records means no segments" "$APP" 'if (!records.length) return [];'
has AC6 "a retried attempt reads its own records" "$APP" 'timelineEvts.get(r.run_id)'
has AC6 "the lane set is the page's row set" "$APP" 'const list = runsRows(rows);'
has AC6 "the head counts the lanes it draws" "$APP" '`${list.length} runs`'
has AC6 "the axis is the page's shared window" "$APP" 'function timelineWindow(spans, now) {'
has AC6 "a lane pick marks the shared pick and opens the run page" "$APP" \
  'pickRunsRun(pick.dataset.runPick, RUNS_PICK_PAGE)'
has AC6 "the open phase is anchored on its right edge" "$APP" \
  'if (seg.open) node.style.right = "0";'
has AC6 "a phase too narrow for its word keeps no padding" "$APP" \
  'seg.classList.add("clip");'
has AC6 "and its CSS drops the padding" "$CSS" '.timeline-seg.clip { padding-left: 0; padding-right: 0; }'

# --- AC7: Why it stopped is one readable line -------------------------------
section "AC7 — one plain line, and the excerpt under Last output"

has AC7 "the board's why is the page's one reader" "$APP" 'function runsWhy(r) {'
has AC7 "that reader is the plain-sentence reader" "$APP" 'return decisionWhy(r);'
has AC7 "the line lands in the drawer" "$APP" 'const whyNode = $("board-drawer-why");'
has AC7 "and is the run's whole reading" "$APP" 'whyNode.textContent = why;'
has AC7 "the whole line rides the tooltip" "$APP" 'whyNode.title = why;'
has AC7 "the card's why line is the same reading" "$APP" 'el("p", "kanban-why", kanbanWhy(r))'
if awk '/^\.board-det-why-body/,/\}/' "$CSS" | grep -qF 'white-space: normal'; then
  row AC7 "the why body is not clipped at the pane" "white-space: normal" "found" PASS
else
  row AC7 "the why body is not clipped at the pane" "white-space: normal" "absent" FAIL
fi
if awk '/^\.board-det-why-body/,/\}/' "$CSS" | grep -qF 'overflow-wrap: anywhere'; then
  row AC7 "the line wraps inside the pane" "overflow-wrap: anywhere" "found" PASS
else
  row AC7 "the line wraps inside the pane" "overflow-wrap: anywhere" "absent" FAIL
fi
hasnt AC7 "no line clamp clips the why body" "$CSS" '.board-det-why-body { -webkit-line-clamp'
has AC7 "the excerpt's label is Last output" "$APP" 'const BOARD_LOG_LABEL = "Last output";'
has AC7 "the drawer words that label" "$APP" '$("board-drawer-log-label").textContent = BOARD_LOG_LABEL;'
has AC7 "the excerpt is the newest assistant text line" "$APP" 'if (part.cls === "out-msg") assistant.push(part.text);'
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
has AC8 "a list row runs the one pick seam" "$APP" \
  'pickRunsRun(pick.dataset.runPick, RUNS_PICK_DRAWER);'
has AC8 "and the seam answers it in the drawer" "$APP" 'openBoardDrawer(runID)'
has AC8 "the seam ships once" "$APP" 'async function pickRunsRun(runID, answer) {'
count_is AC8 "the seam is the page's only pick opener" "$APP" 'pickRunsRun(' 4
hasnt AC8 "no renderer marks the pick itself" "$APP" 'classList.add("sel")'

# --- AC9: chief-linear tokens, light and dark -------------------------------
section "AC9 — the chief-linear palette only, light and dark both defined"

# css_decls <sheet> — one "selector<TAB>declaration" line per declaration. The
# witness reads declarations, not whole blocks: a block scan on the greedy side
# reads the last var() of a line and calls the line checked.
css_decls() {
  awk '
    BEGIN { inc = 0; sel = ""; at = "" }
    {
      line = $0
      while (1) {
        if (inc) {
          e = index(line, "*/")
          if (e == 0) { line = ""; break }
          line = substr(line, e + 2); inc = 0
        }
        c = index(line, "/*")
        if (c == 0) break
        line = substr(line, 1, c - 1); inc = 1
      }
      gsub(/^[ \t]+|[ \t]+$/, "", line)
      if (line == "") next
      if (substr(line, length(line), 1) == "{") {
        head = substr(line, 1, length(line) - 1)
        gsub(/^[ \t]+|[ \t]+$/, "", head)
        if (substr(head, 1, 1) == "@") { at = head; next }
        sel = (sel == "" ? head : sel " " head); next
      }
      if (substr(line, length(line), 1) == "}") {
        if (sel != "") { sel = ""; next }
        at = ""; next
      }
      n = split(line, parts, ";")
      for (i = 1; i <= n; i++) {
        d = parts[i]
        gsub(/^[ \t]+|[ \t]+$/, "", d)
        if (d == "") continue
        print sel "\t" d
      }
    }' "$1"
}

# AC9 constrains COLOUR, so the witness reads the colour declarations of every
# rule the Runs page owns — the runs, board, kanban, and timeline families the
# page ships, and the mode rules that show them — and leaves the shell's
# typography rules (the local --sans font token) out of a colour claim.
RUNS_TSV=$(css_decls "$CSS" | awk -F'\t' 'tolower($1) ~ /runs|board|kanban|timeline/')
RULE_N=$(printf '%s\n' "$RUNS_TSV" | cut -f1 | sort -u | grep -c '' | tr -d ' ')
DECL_N=$(printf '%s\n' "$RUNS_TSV" | grep -c '' | tr -d ' ')
COLOUR_TSV=$(printf '%s\n' "$RUNS_TSV" | awk -F'\t' \
  'tolower($2) ~ /^[ \t]*(color|background|background-color|border(-top|-right|-bottom|-left)?-color|border-color|outline-color|fill|stroke|box-shadow|text-shadow|caret-color|text-decoration-color)[ \t]*:/')

BLOCK_N=$(grep -cF -- '--- CDT-868: the one Runs page' "$CSS")
row AC9 "the Runs page's CSS block is present" "the CDT-868 block" "$BLOCK_N block" \
  "$([ "$BLOCK_N" = 1 ] && echo PASS || echo FAIL)"
if [ "$RULE_N" -gt 0 ]; then
  row AC9 "the Runs page's rules are in scope" "the page's own rules" \
    "$RULE_N rules, $DECL_N declarations" PASS
else
  row AC9 "the Runs page's rules are in scope" "the page's own rules" "no rule names the Runs page" FAIL
fi
LIT=$(printf '%s\n' "$RUNS_TSV" | grep -nE '#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\(' | tr '\n' ' ')
equals AC9 "no colour literal joins the page" "" "${LIT% }"
# An ink is a token, a gradient built from tokens, or a keyword that paints no
# colour at all (transparent, inherit, none, currentColor).
NOINK=$(printf '%s\n' "$COLOUR_TSV" \
  | grep -v 'var(--' \
  | grep -vE ':[ \t]*(transparent|inherit|initial|unset|none|currentColor)[ \t]*$' \
  | tr '\n' ' ')
equals AC9 "every colour ink is a token" "" "${NOINK% }"

if [ ! -f "$UI_CSS" ]; then
  row AC9 "the chief-linear sheet is read" "docs/mockups/chief-linear/ui.css" \
    "absent: $UI_CSS" FAIL
else
  row AC9 "the chief-linear sheet is read" "the checkout's design sheet" "$UI_CSS" PASS
  # The sheet's colour set, in both themes and the state family: every value it
  # declares, and every name it declares.
  SHEET_TOKENS=$(tr '{};' '\n\n\n' < "$UI_CSS" | grep -oE '^[ \t]*--[a-z0-9-]+' | tr -d ' \t' | sort -u)
  SHEET_VALUES=$(tr '{};' '\n\n\n' < "$UI_CSS" | grep -oE -- '--[a-z0-9-]+:[ \t]*[^;}]+' \
    | sed -e 's/^--[^:]*:[ \t]*//' -e 's/[ \t]*$//' | tr 'A-F' 'a-f' | sort -u)
  # Every var() occurrence is read (grep -o, not a greedy match on the last one
  # of the line), over the colour declarations of every rule the page owns.
  USED=$(printf '%s\n' "$COLOUR_TSV" | grep -oE 'var\(--[a-z0-9-]+\)' \
    | sed -e 's/^var(//' -e 's/)$//' | sort -u)
  USED_N=$(printf '%s\n' "$USED" | grep -c '' | tr -d ' ')
  if [ "$USED_N" -gt 0 ]; then
    row AC9 "the colour witness reads tokens" "tokens read from the page" \
      "$USED_N tokens in $DECL_N declarations" PASS
  else
    row AC9 "the colour witness reads tokens" "tokens read from the page" \
      "the page carries no colour declaration" FAIL
  fi
  # The page's own themes declare its token set; a bridge token (the product
  # names the shell rides) is chief-linear when the value it carries is a value
  # the sheet declares. var() chains are followed to the painted value.
  LIGHT_DECL=$(css_decls "$CSS" | awk -F'\t' '$1 == ":root"')
  DARK_DECL=$(css_decls "$CSS" | awk -F'\t' '$1 == "body.dark"')
  tok_value() { # <theme decls> <token> -> the declared value, "" when absent
    printf '%s\n' "$1" | awk -F'\t' -v tk="$2" '
      index($2, tk ":") == 1 { v = $2; sub(/^[^:]*:[ \t]*/, "", v); sub(/[ \t;]+$/, "", v); print v; exit }'
  }
  tok_final() { # <theme decls> <token> -> the value the token paints
    local tsv=$1 tk=$2 d=0 v
    while :; do
      v=$(tok_value "$tsv" "$tk")
      [ -n "$v" ] || { printf ''; return; }
      case "$v" in
        var\(--[a-z0-9-]*\))
          tk=$(printf '%s' "$v" | sed -e 's/^var(--//' -e 's/)$//')
          d=$((d + 1)); [ "$d" -lt 6 ] && continue
          ;;
      esac
      printf '%s' "$v" | tr 'A-F' 'a-f'
      return
    done
  }
  Foreign=""
  Both=""
  for TK in $USED; do
    for THEME in light dark; do
      TSV="$LIGHT_DECL"
      [ "$THEME" = dark ] && TSV="$DARK_DECL"
      VAL=$(tok_final "$TSV" "$TK")
      if [ -z "$VAL" ]; then
        Both="$Both $THEME:$TK"
        continue
      fi
      printf '%s\n' "$SHEET_TOKENS" | grep -qx -- "$TK" && continue
      printf '%s\n' "$SHEET_VALUES" | grep -qxF -- "$VAL" \
        || Foreign="$Foreign $THEME:$TK($VAL)"
    done
  done
  equals AC9 "every colour token is a chief-linear colour" "" "${Foreign# }"
  equals AC9 "light and dark both define the tokens the page wears" "" "${Both# }"
fi
for D in ".runs-chip" ".runs-scroll" ".kanban-why" ".timeline-seg" ".kanban-card" ".timeline-lane"; do
  has AC9 "the page defines $D" "$CSS" "$D {"
done
# Colour belongs to the status icons alone: the page's own rules carry none of
# the state palette.
STATE=$(printf '%s\n' "$RUNS_TSV" | grep -nE 'var\(--(q|run|stall|stop|done|ok)\)' | tr '\n' ' ')
equals AC9 "the page's rules wear no state colour" "" "${STATE% }"
LIGHT=$(grep -c '^:root {' "$CSS")
DARK=$(grep -c '^body.dark {' "$CSS")
equals AC9 "light and dark are both defined" "1 :root and 1 body.dark" "$LIGHT :root and $DARK body.dark"

# --- AC10: the render set ---------------------------------------------------
section "AC10 — three modes, light and dark, 1440x900, bytes only"

ihdr() { # ihdr <png> -> "WxH" from the IHDR chunk; bytes only, never pixels
  local f=$1
  [ -f "$f" ] || { printf 'missing\n'; return 0; }
  od -An -tu1 -N24 "$f" | tr -s ' \n' ' ' \
    | awk '{w=$17*16777216+$18*65536+$19*256+$20; h=$21*16777216+$22*65536+$23*256+$24; print w"x"h}'
}

md5() { md5sum "$1" | awk '{print $1}'; }

# run_shot <staging-dir> <screen> <theme> <container-user> — 0 when chromium
# left a capture. One attempt; the caller owns the single documented retry.
run_shot() {
  local sd=$1 scr=$2 th=$3 us=$4
  "$DOCKER_BIN" run --rm --network=none --user "$us" --read-only --tmpfs /tmp \
    -e HOME=/tmp -v "$sd:/work" "$IMAGE" \
    chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --allow-file-access-from-files --user-data-dir=/tmp/p \
    --window-size=1440,1043 --virtual-time-budget=3000 \
    --screenshot="/work/$scr-$th-cap.png" \
    "file:///work/index.html?theme=$th" >"$IO/$scr-$th.log" 2>&1
  [ -s "$sd/$scr-$th-cap.png" ]
}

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
          if ! run_shot "$SD" "$SCR" "$TH" "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
            && grep -q "Permission denied" "$IO/$SCR-$TH.log" 2>/dev/null; then
            # A rootless daemon maps the host uid to a subuid, which the capture
            # mount denies. Inside such a container, root is the daemon's owner.
            # One retry, only for that cause.
            run_shot "$SD" "$SCR" "$TH" "0:0"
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
      pcount 'data-page-head="runs"' 1 "the page paints one Runs head"
      pcount 'data-region="runs-list"' 1 "the page paints one runs-list region"
      pcount 'data-runs-modes' 1 "the head paints one mode switch"
      pcount 'data-runs-mode-panel=' 3 "the region holds three mode panels"
      pcount 'id="runs-run-ticket"' 1 "the head paints the Run a ticket verb"
      pcount 'data-run-ticket-open' 4 "the page carries four seam verbs"
      pcount 'id="ticket-groups"' 0 "the Console's list is gone from the DOM"
      pcount 'id="console"' 0 "the Console view is gone from the DOM"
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
      if printf '%s' "$RUNGLANE" | grep -qF 'data-phase="QA"'; then
        row AC6 "the running lane shows the phase the ROW serves" \
          'data-phase="QA" (top-level, past the payload rows)' "in the lane" PASS
      else
        row AC6 "the running lane shows the phase the ROW serves" \
          'data-phase="QA" (top-level, past the payload rows)' \
          "$(printf '%s' "$RUNGLANE" | grep -o 'data-phase="[^"]*"' | tr '\n' ' ')" FAIL
      fi
      if printf '%s' "$RUNGLANE" | grep -qE 'class="timeline-seg cur open[^"]*"[^>]*data-phase="QA"'; then
        row AC6 "the served phase is the lane's open current segment" \
          'class="timeline-seg cur open" data-phase="QA"' "found" PASS
      else
        row AC6 "the served phase is the lane's open current segment" \
          'class="timeline-seg cur open" data-phase="QA"' \
          "$(printf '%s' "$RUNGLANE" | grep -o 'class="timeline-seg[^"]*"[^>]*data-phase="QA"' | head -1)" FAIL
      fi
      # Every phase the plot has room for is a box of its own, in order.
      for PH in Scope Plan Build; do
        if printf '%s' "$RUNGLANE" | grep -qF "data-phase=\"$PH\""; then
          row AC6 "the running lane keeps its payload phase $PH" "in the lane" "found" PASS
        else
          row AC6 "the running lane keeps its payload phase $PH" "in the lane" "absent" FAIL
        fi
      done
      # The phase the served phase overtook at the same instant has no span left,
      # so it paints no box: a box for it would be room bought from a neighbour,
      # and the geometry law is that no painted box crosses a sibling.
      if printf '%s' "$RUNGLANE" | grep -qF 'data-phase="Tech Lead review"'; then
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
      if printf '%s' "$QUIETLANE" | grep -qF 'data-phase="Build"'; then
        row AC6 "a row whose payload names no phase is cut by its own phase" \
          'data-phase="Build" from the served row' "in the lane" PASS
      else
        row AC6 "a row whose payload names no phase is cut by its own phase" \
          'data-phase="Build" from the served row' \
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
  trap 'rm -rf "$WORK"' EXIT INT TERM
  if ! ( cd "$PLANE" && CGO_ENABLED=0 go build -o "$WORK/chiefd" ./cmd/chiefd ) >"$WORK/build.log" 2>&1; then
    sed -n '1,20p' "$WORK/build.log" >&2
    row AC2 "chiefd builds" "the binary builds" "the build failed" FAIL
  else
    PORT=$((21000 + (RANDOM % 900)))
    "$WORK/chiefd" -addr "127.0.0.1:$PORT" -db "$WORK/journal.db" >"$WORK/chiefd.log" 2>&1 &
    CHIEFD_PID=$!
    # A bounded start: every path out of this loop carries the same deadline.
    DEADLINE=$((SECONDS + 20))
    READY=0
    while [ "$SECONDS" -lt "$DEADLINE" ]; do
      if curl -fsS -o /dev/null "http://127.0.0.1:$PORT/v1/runs" 2>/dev/null; then READY=1; break; fi
      if ! kill -0 "$CHIEFD_PID" 2>/dev/null; then break; fi
      sleep 0.2
    done
    if [ "$READY" != "1" ]; then
      sed -n '1,10p' "$WORK/chiefd.log" >&2
      row AC2 "chiefd serves on loopback" "the API answers" "chiefd never answered in 20 s" FAIL
      kill "$CHIEFD_PID" 2>/dev/null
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
      kill "$CHIEFD_PID" 2>/dev/null
      wait "$CHIEFD_PID" 2>/dev/null
    fi
  fi
fi

printf '\nchief-runs: %d row(s) pass, %d fail\n' "$PASS" "$FAILS"
[ "$FAILS" -eq 0 ] || exit 1
echo "chief-runs: PASS — the one Runs page holds (AC1-AC10)"
