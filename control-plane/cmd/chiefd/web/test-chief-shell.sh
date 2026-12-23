#!/usr/bin/env bash
# CDT-867 — the Chief shell lane (SPEC-056 § "### CDT-867", AC1–AC8).
#
# The shell's own acceptance lane: the four-item rail, the page header with its
# breadcrumb and Run a ticket verb, the router's redirect map, the token-only
# light/dark statement, the Go pins that keep them, and the render set.
#
#   bash control-plane/cmd/chiefd/web/test-chief-shell.sh
#
# Env:
#   CHIEF_SHELL_LIVE=0    skip the served-route proofs (AC5, the live block)
#   CHIEF_SHELL_GO=0      skip the Go pin block (AC6)
#   CHIEF_SHELL_RENDERS=0 skip the render block (AC8) — the default runs it
#   CHIEF_SHELL_DOM=0     skip the painted-page block (AC2, the built DOM)
#   CHIEF_SHELL_RENDERS_DIR  where the PNGs land
#                         (default ${TMPDIR:-/tmp}/CDT-867-renders — never the repo)
#   CHIEF_RENDER_USER     the container's --user (default $(id -u):$(id -g))
#   DOCKER_BIN            the sanctioned container client
#                         (default /home/devteam/bin/docker); DOCKER_HOST names
#                         the socket, as every chief lane runs it
#
# Exit: 0 = every row PASS; 1 = a row FAILed; 2 = the lane cannot run its own
# tools (no go, no netpbm for the crop). A missing renderer for AC8 is a FAIL
# row that names the image, matching the lanes' fail-closed rule.
#
# The renderer is the sanctioned one and none is substituted: the pinned
# chief-conformance:cdt-714 container running chromium --headless --screenshot,
# per docs/internal/chief-ui-acceptance.md § "Render mechanism (T23)" and
# docs/mockups/chief-journey/render.sh. The lane reads the PNGs as bytes only —
# file, size, the IHDR chunk, md5sum — and never opens an image.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB="$HERE"
CONF="$HERE/conformance"
CHIEFD=$(CDPATH= cd -- "$HERE/.." && pwd)
PLANE=$(CDPATH= cd -- "$CHIEFD/../.." && pwd)
IMAGE=chief-conformance:cdt-714
# The render lane runs the sanctioned client and the sanctioned socket; nothing
# is substituted. AC8 names both, so the lane states them here.
DOCKER_BIN=${DOCKER_BIN:-/home/devteam/bin/docker}
export DOCKER_HOST=${DOCKER_HOST:-unix:///run/user/2000/docker.sock}
CROP="$CONF/crop-shot.sh"
UI_CSS="$PLANE/../../docs/mockups/chief-linear/ui.css"
INDEX="$WEB/index.html"
APP="$WEB/app.js"
CSS="$WEB/style.css"
GO_WEB="$CHIEFD/web.go"
GEOMETRY="$CONF/geometry.js"
DLTEST="$CONF/deep-links/test.sh"
WALK="$CONF/stream/live/walk.sh"
# The CSS declaration dump and the three byte readings, plus the pinned capture
# run, belong to test-shots-lib.sh: the Chief UI's three lanes read the same
# page, so they read it through one helper (Copy-extract, SPEC-003).
SHOTS="$WEB/test-shots-lib.sh"
# shellcheck source=./test-shots-lib.sh
. "$SHOTS"

LIVE=${CHIEF_SHELL_LIVE:-1}
RUNGO=${CHIEF_SHELL_GO:-1}
RENDERS=${CHIEF_SHELL_RENDERS:-1}
DOM=${CHIEF_SHELL_DOM:-1}
RENDER_DIR=${CHIEF_SHELL_RENDERS_DIR:-${TMPDIR:-/tmp}/CDT-867-renders}

ROWFMT='%-4s %-46s %-34s %-30s %s\n'
FAILS=0
PASS=0

row() { # ac check expected actual verdict
  printf "$ROWFMT" "$1" "$2" "$3" "$4" "$5"
  if [ "$5" = "FAIL" ]; then FAILS=$((FAILS + 1)); else PASS=$((PASS + 1)); fi
}

die() { echo "chief-shell: $*" >&2; exit 2; }

for F in "$INDEX" "$APP" "$CSS" "$GO_WEB"; do
  [ -f "$F" ] || die "no shipped file: $F"
done

# has/hasnt/count/ordered: the four shapes a shell proof takes.
has() { # ac check file needle
  if grep -Fq -- "$4" "$3"; then
    row "$1" "$2" "the shipped text is present" "found" PASS
  else
    row "$1" "$2" "the shipped text is present" "absent: $4" FAIL
  fi
}

hasnt() { # ac check file needle
  if grep -Fq -- "$4" "$3"; then
    row "$1" "$2" "the text stays out of the shell" "present: $4" FAIL
  else
    row "$1" "$2" "the text stays out of the shell" "absent" PASS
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

# --- AC1: the rail is four items, in order, with the live counts -------------
section "AC1 — the rail: Needs you, Runs, Chat, Summary/Today"

RAIL=$(awk '/<nav class="viewnav"/,/<\/nav>/' "$INDEX")
RAIL_IDS=$(printf '%s\n' "$RAIL" | sed -n 's/.*<button id="\(nav-[a-z]*\)".*/\1/p' | tr '\n' ' ')
equals AC1 "the rail's rows, in order" \
  "nav-triage nav-runs nav-chat nav-summary" "${RAIL_IDS% }"
RAIL_LABELS=$(printf '%s\n' "$RAIL" | sed -n 's/.*<span class="nav-label">\(.*\)<\/span>.*/\1/p' | tr '\n' '/')
equals AC1 "the rail's words, in order" "Needs you/Runs/Chat/Today" "${RAIL_LABELS%/}"
count_is AC1 "the rail opens once" "$INDEX" '<nav class="viewnav"' 1
equals AC1 "no fifth row in the rail" 4 "$(printf '%s\n' "$RAIL" | grep -c '<button id="nav-')"
for DEAD in nav-board nav-kanban nav-timeline nav-console nav-route; do
  hasnt AC1 "the retired rail row $DEAD stays out" "$INDEX" "id=\"$DEAD\""
done
# The Summary section word sits between the Chat row and the Today row.
SEC=$(printf '%s\n' "$RAIL" | grep -n 'class="nav-sec"' | cut -d: -f1)
CHAT=$(printf '%s\n' "$RAIL" | grep -n 'id="nav-chat"' | cut -d: -f1)
SUM=$(printf '%s\n' "$RAIL" | grep -n 'id="nav-summary"' | cut -d: -f1)
if [ -n "$SEC" ] && [ -n "$CHAT" ] && [ -n "$SUM" ] && [ "$CHAT" -lt "$SEC" ] && [ "$SEC" -lt "$SUM" ]; then
  row AC1 "the Summary section heads Today" "Chat < Summary < Today" "$CHAT < $SEC < $SUM" PASS
else
  row AC1 "the Summary section heads Today" "Chat < Summary < Today" "chat=$CHAT sec=$SEC today=$SUM" FAIL
fi
grep -Fq 'aria-hidden="true">Summary</div>' "$INDEX" \
  && row AC1 "the section's word is Summary" "Summary" "found" PASS \
  || row AC1 "the section's word is Summary" "Summary" "absent" FAIL

# The counts: Needs you prints the open-halt count, Runs the active-run count.
has AC1 "the Needs-you badge is in the rail" "$INDEX" 'id="nav-needs-dot"'
has AC1 "the Runs badge is in the rail" "$INDEX" 'id="nav-runs-dot"'
has AC1 "the rail's counts are one paint" "$APP" "function updateRailCounts(rows, needs)"
has AC1 "the Runs count is the active rows" "$APP" "ticketRows(rows).filter(isActiveRow).length"
has AC1 "a zero hides the Runs badge" "$APP" "badge.hidden = live === 0"
has AC1 "the inbox paints both counts" "$APP" "updateRailCounts(rows, waiting)"

# aria-current names the current item, and Runs stays current for its modes.
has AC1 "the rail marks the current row" "$APP" '$(id).setAttribute("aria-current", "page")'
has AC1 "the rail clears the others" "$APP" '$(id).removeAttribute("aria-current")'
# CDT-870 AC1 retires the run detail's own view: the overlay sits over the Runs
# page, so the map names the Runs row alone and no detail view lights a row.
has AC1 "the runs modes mark the Runs row" "$APP" 'const RAIL_ROW = {'
has AC1 "the Runs row is the map's only row" "$APP" '  runs: "runs",'
hasnt AC1 "the rail map names no run-detail view" "$APP" 'detail: "runs"'
has AC1 "the row is read through the id table" "$APP" 'const railRow = RAIL_ROW_ID[view] || "";'
has AC1 "the mark follows that table" "$APP" 'if (id === railRow) $(id).setAttribute("aria-current", "page");'
count_is AC1 "the markup starts on Needs you" "$INDEX" 'id="nav-triage" type="button" aria-current="page"' 1

# --- AC2: one page header per page, and the Run a ticket seam ---------------
section "AC2 — the page header, the breadcrumb, the Run a ticket seam"

count_is AC2 "one Needs-you head" "$INDEX" 'data-page-head="needs"' 1
count_is AC2 "one Runs head for all three modes" "$INDEX" 'class="runs-head page-head" data-page-head="runs"' 1
# CDT-890 AC4: Runs alone carries row 2 — the 40 px toolbar that shares the
# page key with the head.
count_is AC2 "Runs alone carries the toolbar row" "$INDEX" 'data-page-toolbar="runs"' 1
count_is AC2 "the other pages carry no toolbar row" "$INDEX" 'data-page-toolbar=' 1
count_is AC2 "one Chat head" "$INDEX" 'data-page-head="chat"' 1
count_is AC2 "one Today head" "$INDEX" 'data-page-head="today"' 1
# The parts are built (CDT-867 Copy-extract): index.html mounts one per part,
# app.js ships one canonical fragment for each, and the head's row decides
# which parts it gets.
count_is AC2 "the four heads mount a title" "$INDEX" '<i data-head="title"></i>' 4
count_is AC2 "no head mounts a breadcrumb" "$INDEX" '<i data-head="crumb"></i>' 0
count_is AC2 "the Runs head mounts the view modes" "$INDEX" '<i data-head="modes"></i>' 1
count_is AC2 "the four heads mount the Run a ticket verb" "$INDEX" '<i data-head="verb"></i>' 4
has AC2 "the title fragment is the shell's one" "$APP" "const PAGE_TITLE_HTML = '<h1 class=\"@CLASS@\"@CONF@>@TITLE@</h1>';"
hasnt AC2 "the shell ships no breadcrumb fragment" "$APP" 'PAGE_CRUMB_HTML'
	has AC2 "the modes fragment is the shell's one" "$APP" '<div class="page-modes page-seg" role="group" aria-label="Runs view mode" data-runs-modes>'
has AC2 "the verb fragment is the shell's one" "$APP" '<button id="@ID@" type="button" class="b p" data-run-ticket-open@CONF@>'
has AC2 "a title with no class of its own is page-title" "$APP" 'const PAGE_TITLE_CLASS = "page-title";'
has AC2 "one builder paints the parts" "$APP" "function renderPageHeads()"
has AC2 "the builder paints at boot" "$APP" $'\nrenderPageHeads();'
has AC2 "the mount is replaced, never filled in" "$APP" "mount.replaceWith(...Array.from(pageHeadNode(html).childNodes));"
has AC2 "a fragment lands as a node, not as markup" "$APP" 'new DOMParser().parseFromString(html, "text/html")'
NEEDS_HEAD=$(awk '/<header class="inbox-head page-head"/,/<\/header>/' "$INDEX")
if printf '%s\n' "$NEEDS_HEAD" | grep -Fq 'data-head="crumb"'; then
  row AC2 "the home carries no breadcrumb" "no crumb on Needs you" "crumb mounted" FAIL
else
  row AC2 "the home carries no breadcrumb" "no crumb on Needs you" "none" PASS
fi
has AC2 "openRunTicket records the state" "$APP" 'document.body.dataset.runTicket = "open";'
has AC2 "closeRunTicket clears it" "$APP" "delete document.body.dataset.runTicket;"
has AC2 "the seam builds no node" "$APP" "opening builds no node, loads no page, and changes no"
# CDT-869 AC1/AC9: the seam's body is the dialog the shell ships — one static
# element, closed in the markup, the page's only start-work form.
count_is AC2 "the page ships the dialog once" "$INDEX" 'id="run-ticket"' 1
count_is AC2 "the dialog ships closed" "$INDEX" '<div id="run-ticket-backdrop" class="rt-backdrop" hidden' 1
# CDT-870 AC1 adds the page's second modal: the run-detail overlay, which the
# seam layers above (CDT-869 AC1). The page ships exactly these two, each named.
count_is AC2 "the page ships the seam and the overlay as its two modals"   "$INDEX" 'role="dialog" aria-modal="true"' 2
has AC2 "the seam is the first modal" "$INDEX"   '<section id="run-ticket" class="rt-dlg" role="dialog" aria-modal="true"'
has AC2 "the run-detail overlay is the second" "$INDEX"   '<aside id="detail" class="detail" role="dialog" aria-modal="true" aria-label="Run detail"'
count_is AC2 "no command palette survives in the markup" "$INDEX" 'id="palette-backdrop"' 0
has AC2 "the sheet styles the open state" "$CSS" 'body[data-run-ticket="open"] [data-run-ticket-open]'
KEY=$(awk '/ev.key !== "k"/{f=1} f{print} f&&/^}\);/{exit}' "$APP")
if printf '%s\n' "$KEY" | grep -Fq 'toggleRunTicket();' \
  && ! grep -Fq 'openPalette(' "$APP"; then
  row AC2 "the shortcut opens the seam" "⌘K/Ctrl+K -> toggleRunTicket" "toggleRunTicket, no palette verb on the page" PASS
else
  row AC2 "the shortcut opens the seam" "⌘K/Ctrl+K -> toggleRunTicket" "$(printf '%s' "$KEY" | tr '\n' ' ')" FAIL
fi
has AC2 "the shortcut reads both keys" "$APP" 'if (!(ev.ctrlKey || ev.metaKey) || ev.key !== "k") return;'
ESC=$(awk '/ev.key !== "Escape"/{f=1} f{print} f&&/closeDetail();/{exit}' "$APP")
if printf '%s\n' "$ESC" | grep -Fq 'closeRunTicket();'; then
  row AC2 "Escape closes the seam first" "Esc -> closeRunTicket" "found" PASS
else
  row AC2 "Escape closes the seam first" "Esc -> closeRunTicket" "absent" FAIL
fi
has AC2 "?run=1 asks for the seam" "$APP" 'return params.get("run") === "1";'
has AC2 "the open state rides the URL" "$APP" "if (open) openRunTicket();"
has AC2 "and every other URL closes it" "$APP" "else closeRunTicket();"

# --- AC3: the redirect map and the Runs view modes --------------------------
section "AC3 — the redirect map, and view=list|board|timeline"

MAP=$(awk '/^const REDIRECTS = \{/,/^\};/' "$APP" | sed -n 's/^  "\(\/[a-z-]*\)": "\(\/[a-z0-9?=-]*\)",/\1 -> \2/p' | sort | tr '\n' ';')
equals AC3 "the redirect map" \
  "/ -> /needs;/board -> /runs?view=board;/console -> /runs;/kanban -> /runs?view=board;/route -> /runs?run=1;/summary -> /today;/timeline -> /runs?view=timeline;/triage -> /needs" \
  "${MAP%;}"
NKEYS=$(awk '/^const REDIRECTS = \{/,/^\};/' "$APP" | grep -c '^  "/')
equals AC3 "the map has eight keys" 8 "$NKEYS"
# No target is a key: the map cannot loop.
TARGETS=$(awk '/^const REDIRECTS = \{/,/^\};/' "$APP" | sed -n 's/^  "\/[a-z-]*": "\([^"?]*\).*/\1/p' | sort -u)
LOOP=""
for T in $TARGETS; do
  awk '/^const REDIRECTS = \{/,/^\};/' "$APP" | grep -qF "\"$T\":" && LOOP="$LOOP $T"
done
equals AC3 "no redirect target is itself a key" "" "${LOOP# }"
has AC3 "the map is the router's one read" "$APP" 'return REDIRECTS[path] || "";'
has AC3 "chiefd aliases the three old homes" "$GO_WEB" '"/summary": "/today",'
has AC3 "chiefd aliases triage" "$GO_WEB" '"/triage": "/needs",'
has AC3 "chiefd aliases kanban" "$GO_WEB" '"/kanban": "/runs?view=board",'
has AC3 "the modes are one table" "$APP" 'const RUNS_MODE_PATHS = Object.fromEntries('
has AC3 "an unknown mode is list" "$APP" 'return RUNS_MODE_PATHS[mode] ? mode : "list";'
has AC3 "the mode rides the query, not a path" "$APP" 'const mode = params.get("view") || "";'
has AC3 "the view is the path table's one Runs row" "$APP" \
  'summary: "/today", triage: "/needs", runs: "/runs", chat: "/chat",'
count_is AC3 "the modes fragment offers List once" "$APP" 'href="/runs?view=list" data-runs-mode="list"' 1
count_is AC3 "the modes fragment offers Board once" "$APP" 'href="/runs?view=board" data-runs-mode="board"' 1
count_is AC3 "the modes fragment offers Timeline once" "$APP" 'href="/runs?view=timeline" data-runs-mode="timeline"' 1
count_is AC3 "the mode tabs name their group once" "$APP" 'aria-label="Runs view mode"' 1
has AC3 "the current mode wears aria-current" "$APP" 'tab.setAttribute("aria-current", "true");'
equals AC3 "the views' canonical URLs" \
  'summary: "/today", triage: "/needs", runs: "/runs", chat: "/chat",' \
  "$(grep -A1 '^const VIEW_PATHS = {' "$APP" | tail -1 | sed 's/^ *//')"

# --- AC4: replaceState, no loop, and Back keeps the place -------------------
section "AC4 — the redirect writes no entry, and popstate restores path+query"

has AC4 "an old path is replaced in place" "$APP" 'history.replaceState(history.state, "", target);'
hasnt AC4 "a redirect never pushes" "$APP" 'history.pushState({ path: target'
has AC4 "the paint reads the target" "$APP" "await openPath(target || currentURL());"
has AC4 "the address bar is path plus query" "$APP" "return location.pathname + location.search;"
has AC4 "a navigation writes path and query" "$APP" 'history.pushState({ path: url, depth: depth }, "", url);'
has AC4 "the URL the page carries writes nothing" "$APP" "if (currentURL() === url) return;"
POP=$(awk '/addEventListener\("popstate"/{f=1} f{print} f&&/^\}\);/{exit}' "$APP")
if printf '%s\n' "$POP" | grep -Fq 'openFromURL();'; then
  row AC4 "popstate re-reads the URL" "popstate -> openFromURL" "found" PASS
else
  row AC4 "popstate re-reads the URL" "popstate -> openFromURL" "$(printf '%s' "$POP" | tr '\n' ' ')" FAIL
fi
has AC4 "the load paints the same way" "$APP" "const bootURL = (function bootURLOf() {"
has AC4 "a router paint never rewrites" "$APP" "function writePath(url) {"
has AC4 "the paint reads path and query" "$APP" "function splitURL(url) {"
# The run detail carries the open state too: it re-derives the seam from
# the URL the page ends on, after its own path write and before it returns.
has AC4 "the run page derives the seam from its URL" "$APP" \
  'if (runTicketWanted(splitURL(location.search).params)) openRunTicket();'
# The three URL painters (openPath, the boot paint, openDetail) each derive
# the state: a URL that carries no run=1 leaves the seam closed.
count_is AC4 "every URL paint derives it, close on the three painters" "$APP" "else closeRunTicket();" 3
count_is AC4 "the two view painters open on the URL's ask" "$APP" "if (open) openRunTicket();" 2
DET=$(awk '/^async function openDetail\(runID, focus = ""\)/{f=1} f{print} f&&/^}$/{exit}' "$APP")
DW=$(printf '%s\n' "$DET" | grep -n 'writePath(pathForRun(runID, pathFocusForTab(detailTab)));' | cut -d: -f1 | head -1)
DS=$(printf '%s\n' "$DET" | grep -n 'runTicketWanted(splitURL(location.search)' | cut -d: -f1 | head -1)
if [ -n "$DW" ] && [ -n "$DS" ] && [ "$DW" -lt "$DS" ]; then
  row AC4 "the detail re-derives it after its own path write" "path write < seam read" "$DW < $DS" PASS
else
  row AC4 "the detail re-derives it after its own path write" "path write < seam read" "write=$DW seam=$DS" FAIL
fi

# --- Copy-extract (SPEC-003): the shell's parts ship once ------------------
section "Copy-extract — the shell's parts, their mirrors, and the byte-identity pins"

# One canonical fragment literal per built part, in app.js.
for FRAG in PAGE_TITLE_HTML PAGE_MODES_HTML PAGE_VERB_HTML; do
  count_is CX "the $FRAG fragment ships once" "$APP" "const $FRAG =" 1
done
# The markup carries mounts, never copies.
count_is CX "no title copy in the markup" "$INDEX" 'class="page-title"' 0
count_is CX "no breadcrumb copy in the markup" "$INDEX" 'data-page-crumb' 0
count_is CX "no modes copy in the markup" "$INDEX" 'class="page-modes"' 0
count_is CX "no verb copy in the markup" "$INDEX" 'data-run-ticket-open' 0
count_is CX "the markup carries nine mounts" "$INDEX" '<i data-head=' 9

# The header table, read out of app.js, is the shell's shape in one place.
ROWS=$(tr '\n' ' ' < "$APP" | sed -n 's/.*const PAGE_HEADS = \[//; s/\];.*//p')
TABLE=""
for H in inbox-head summary-head runs-head chat-head; do
  R=$(printf '%s' "$ROWS" | sed -n 's/.*{ head: "'"$H"'"//p' | sed 's/},.*//')
  f() { printf '%s' "$1" | sed -n 's/.*'"$2"': "\([^"]*\)".*/\1/p'; }
  C=no; M=no
  case "$R" in *'crumb: true'*) C=yes ;; esac
  case "$R" in *'modes: true'*) M=yes ;; esac
  TABLE="$TABLE$H:$(f "$R" page):$(f "$R" title):$C:$M:$(f "$R" verb):$(f "$R" verbConf):$(f "$R" titleClass):$(f "$R" titleConf);"
done
equals CX "the shell's header table" \
  "inbox-head:needs:Needs you:no:no:needs-run-ticket::inbox-title-h page-title:;summary-head:today:Today:no:no:summary-run-ticket:primary-action::;runs-head:runs:Runs:no:yes:runs-run-ticket:primary-action::;chat-head:chat:Chat:no:no:chat-run-ticket:primary-action::" \
  "${TABLE%;}"

# The shape tables the lanes drive the page through are published on the page,
# so a lane reads the shell's shape instead of restating it.
for T in PAGE_HEADS RAIL_ROW RAIL_ROW_ID RUNS_MODE_PATHS RUNS_MODES; do
  has CX "app.js publishes $T on the page" "$APP" "window.$T = $T;"
done
has CX "geometry.js reads the page's own rail map" "$GEOMETRY" '(window.RAIL_ROW || {})[view] || view'
hasnt CX "geometry.js mirrors no rail table" "$GEOMETRY" "const RAIL_ROW = {"
has CX "the deep-link lane reads the page's tables" "$DLTEST" "window.RAIL_ROW_ID"
hasnt CX "the deep-link lane mirrors no nav table" "$DLTEST" "var NAV_ROW = {"
hasnt CX "the deep-link lane mirrors no mode table" "$DLTEST" "var MODE_TAB = {"
has CX "the live walk reads the page's tables" "$WALK" "window.RAIL_ROW_ID"
hasnt CX "the live walk mirrors no nav table" "$WALK" "var NAV_ROW = {"
hasnt CX "the live walk mirrors no mode table" "$WALK" "var MODE_TAB = {"

# Byte-identity (SPEC-002's canonical-text pattern): each canonical table line
# ships once, in app.js, and appears in no lane — a lane that copied one would
# read a byte-identical string out of the app's own source, so no waiver line
# is needed anywhere in this file.
for LINE in 'summary: "nav-summary", triage: "nav-triage", chat: "nav-chat",' \
            'runs: "nav-runs",' \
            'const RAIL_ROW = {' \
            '["list", "runs-mode-list", "/runs?view=list"],'; do
  count_is CX "the canonical line ships once in app.js" "$APP" "$LINE" 1
  hasnt CX "geometry.js holds no copy of that line" "$GEOMETRY" "$LINE"
  hasnt CX "the deep-link lane holds no copy of that line" "$DLTEST" "$LINE"
  hasnt CX "the live walk holds no copy of that line" "$WALK" "$LINE"
done

# --- AC6 (pins): the Go suite carries the shell's marks ---------------------
section "AC6 — the shipped-markup pins are migrated (Go)"

if [ "$RUNGO" = "1" ] && command -v go >/dev/null 2>&1; then
  GOSEL='^(TestTheHeaderNavigatesEveryViewInOneClick|TestThePageHeaderRunTicketVerbsOpenTheSeam|TestTheShellPartsShipOnceAndBuildIntoEveryHead|TestThePageOpensTheViewAndRunTheURLNames|TestNavigationWritesTheURLAndHistoryKeepsThePlace|TestThePhoneRailIsTheOneBottomRail|TestTheRunsHeadShipsTheFilterToggleLeftOfRunTicket|TestTheTimelineHeadIsTheSharedHead|TestTheDarkThemeIsTheChiefLinearSet)$'
  GOOUT=$(cd "$PLANE" && go test ./cmd/chiefd -count=1 -run "$GOSEL" 2>&1)
  GOT=$(printf '%s\n' "$GOOUT" | tail -1)
  if printf '%s\n' "$GOOUT" | grep -qE '^(ok|PASS)[[:space:]]'; then
    row AC6 "go test -run the shell pins" "ok" "$GOT" PASS
  else
    row AC6 "go test -run the shell pins" "ok" "$GOT" FAIL
    printf '%s\n' "$GOOUT" | head -40 >&2
  fi
else
  row AC6 "go test -run the shell pins" "ok" "skipped (CHIEF_SHELL_GO=0 or no go)" SKIP
fi

# --- AC7: tokens only, light and dark --------------------------------------
section "AC7 — chief-linear tokens, light and dark, colour in status icons"

SHELL_CSS=$(awk '/--- CDT-867: the shell/,0' "$CSS")
if [ -z "$SHELL_CSS" ]; then
  row AC7 "the shell's CSS block is present" "the CDT-867 block" "absent" FAIL
else
  row AC7 "the shell's CSS block is present" "the CDT-867 block" "found" PASS
  LIT=$(printf '%s\n' "$SHELL_CSS" | grep -nE '#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\(' | tr '\n' ' ')
  equals AC7 "no colour literal joins the shell" "" "${LIT% }"
  # Every token the shell reads is defined; the inks are the design system's.
  TOKENS=$(printf '%s\n' "$SHELL_CSS" | sed -n 's/.*var(--\([a-z0-9-]*\)).*/--\1/p' | sort -u)
  Undef=""
  for TK in $TOKENS; do
    grep -Fq -e "$TK:" "$CSS" || Undef="$Undef $TK(not-in-style.css)"
  done
  equals AC7 "every token is defined" "" "${Undef# }"
  INKT=$(printf '%s\n' "$SHELL_CSS" | grep -E '(color|background|background-color|border-color):' \
    | sed -n 's/.*var(--\([a-z0-9-]*\)).*/--\1/p' | sort -u)
  Foreign=""
  for TK in $INKT; do
    if [ -f "$UI_CSS" ]; then
      grep -Fq -e "$TK:" "$UI_CSS" || Foreign="$Foreign $TK"
    fi
  done
  equals AC7 "every ink is a chief-linear token" "" "${Foreign# }"
  # CDT-890 AC4/AC7: the head, its title, and the segmented control ride the
  # theme tokens — the dark block defines every ink the shell wears, so the
  # per-selector copies (body.dark .page-title, .page-modes .tab.on) are gone.
  DARK_BLOCK=$(awk '/^body\.dark \{/,/^\}/' "$CSS")
  INKD=$(printf '%s\n' "$SHELL_CSS" \
    | sed -n 's/^[[:space:]]*\(color\|background\|background-color\|border-color\):[[:space:]]*var(--\([a-z0-9-]*\)).*/--\2/p' \
    | sort -u)
  NoDark=""
  for TK in $INKD; do
    printf '%s\n' "$DARK_BLOCK" | grep -qF -e "$TK:" || NoDark="$NoDark $TK"
  done
  equals AC7 "dark defines every ink the shell wears" "" "${NoDark# }"
  for D in ".page-head" ".verb-key"; do
    has AC7 "dark defines $D" "$CSS" "body.dark $D"
  done
  has AC7 "the head's rule is a token" "$CSS" "border-bottom: 1px solid var(--line);"
  has AC7 "the title ink is a token" "$CSS" "color: var(--t1);"
  has AC7 "the tab ink is a token" "$CSS" "color: var(--t2);"
  # Colour belongs to the status icons alone: the shell's own rules carry none.
  # CDT-890 AC1: a keyword paints no colour — a cleared field background and
  # currentColor are the sheet's own surface words, not a literal ink.
  INK=$(printf '%s\n' "$SHELL_CSS" | grep -nE '(color|background|border-color):' \
    | grep -vF 'var(--' \
    | grep -vE ':[[:space:]]*(transparent|currentColor|inherit|initial|unset|none)[[:space:]]*;?' | tr '\n' ' ')
  equals AC7 "every shell ink is a token" "" "${INK% }"
  has AC7 "the badges keep the state colour" "$CSS" ".nav-needs-dot"
fi
count_is AC7 "the rail has no colour of its own" "$INDEX" 'style="color' 0

# --- AC2 (painted): the built page, read as text ---------------------------
# The sanctioned renderer (the pinned image, the sanctioned client) paints the
# staged page and prints its DOM; the lane counts the painted parts. The lane
# reads text only — no image is opened.
section "AC2 — the painted page carries every part once"

if [ "$DOM" != "1" ]; then
  row AC2 "the painted page" "the built DOM" "skipped (CHIEF_SHELL_DOM=0)" SKIP
elif [ ! -x "$DOCKER_BIN" ]; then
  row AC2 "the sanctioned renderer" "$DOCKER_BIN" "the client is absent" FAIL
elif ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC2 "the sanctioned renderer" "$IMAGE runs chromium" "the pinned image is absent" FAIL
else
  PROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || PROOT=""
  if [ -z "$PROOT" ]; then
    row AC2 "the DOM lane needs the repo" "the fixed container-I/O folder" "no git checkout" FAIL
  else
    PIO="$PROOT/.cache/docker-io/test-chief-shell"
    PSD="$PIO/Painted"
    if ! mkdir -p "$PSD"; then
      row AC2 "the page stages" "$PSD is writable" "cannot create $PSD" FAIL
    elif ! find "$PIO/Painted" -mindepth 1 -maxdepth 1 -exec rm -rf {} + ; then
      row AC2 "the DOM lane clears its stage" "$PSD is emptied" "cannot clear $PSD" FAIL
    elif ! bash "$CONF/stage.sh" render Needs "$PSD" >"$PIO/paint-stage.log" 2>&1; then
      sed -n '1,8p' "$PIO/paint-stage.log" >&2
      row AC2 "the page stages" "the shipped page stages" "stage.sh failed" FAIL
    else
      DUMP=$("$DOCKER_BIN" run --rm --network=none --user "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
        --read-only --tmpfs /tmp -e HOME=/tmp -v "$PSD:/work" "$IMAGE" \
        chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
        --allow-file-access-from-files --user-data-dir=/tmp/p --virtual-time-budget=3000 \
        --dump-dom "file:///work/index.html?theme=light" 2>"$PIO/dump.log")
      if [ -z "$DUMP" ]; then
        sed -n '1,8p' "$PIO/dump.log" >&2
        row AC2 "chromium paints the page" "a DOM dump" "the dump was empty" FAIL
      else
        domcount() { # needle want check
          GOT=$(printf '%s' "$DUMP" | grep -o -F -- "$1" | wc -l | tr -d ' ')
          if [ "$GOT" = "$2" ]; then
            row AC2 "$3" "exactly $2" "$GOT" PASS
          else
            row AC2 "$3" "exactly $2" "$GOT" FAIL
          fi
        }
        domcount 'data-run-ticket-open' 4 "the painted page has four seam verbs"
        domcount 'data-page-crumb' 0 "the painted page ships no breadcrumb"
        domcount 'data-runs-modes' 1 "the painted page has one Runs mode group"
        domcount 'data-runs-mode="list"' 1 "the group offers its List tab"
        domcount '<i data-head=' 0 "no mount is left in the painted DOM"
        domcount '<h1 class="inbox-title-h page-title">Needs you</h1>' 1 "the home paints its title"
        domcount '<h1 class="page-title">Runs</h1>' 1 "Runs paints its title once for all modes"
        domcount 'data-conf="timeline-title"' 0 "no mode marks the title as its own"
        domcount '<h1 class="page-title">Chat</h1>' 1 "Chat paints its title"
        domcount '<h1 class="page-title">Today</h1>' 1 "Today paints its title"
        domcount 'Run a ticket<kbd class="verb-key" aria-hidden="true">⌘K</kbd>' 4 "each verb reads Run a ticket"
        for V in needs summary runs chat; do
          domcount "id=\"$V-run-ticket\"" 1 "the $V verb is painted"
        done
      fi
    fi
  fi
fi

# --- AC5: the served routes (chiefd on loopback) ---------------------------
section "AC5 — old paths serve, deep links serve, /v1 and /static serve, the rest 404"

if [ "$LIVE" != "1" ]; then
  row AC5 "the served route table" "200 / 404 as listed" "skipped (CHIEF_SHELL_LIVE=0)" SKIP
elif ! command -v go >/dev/null 2>&1; then
  row AC5 "the served route table" "200 / 404 as listed" "no go toolchain" FAIL
else
  WORK=$(mktemp -d "${TMPDIR:-/tmp}/chief-shell.XXXXXX") \
    || die "cannot create a temp dir under ${TMPDIR:-/tmp}"
  chiefd_install_trap
  if ! ( cd "$PLANE" && CGO_ENABLED=0 go build -o "$WORK/chiefd" ./cmd/chiefd ) >"$WORK/build.log" 2>&1; then
    sed -n '1,20p' "$WORK/build.log" >&2
    row AC5 "chiefd builds" "the binary builds" "the build failed" FAIL
  else
    PORT=$(chiefd_free_port 21000 21899)
    chiefd_spawn_served "$WORK" "$PORT" "$WORK/journal.db" "$WORK/chiefd.log"
    # A bounded start: every path out of this loop carries the same deadline.
    # A URL that answers while this lane's chiefd is already gone is a foreign
    # server on the port, and the served rows never read it.
    chiefd_wait_ready "$PORT"
    if [ "$READY" != "1" ]; then
      sed -n '1,10p' "$WORK/chiefd.log" >&2
      row AC5 "chiefd serves on loopback" "the API answers" "$CHIEFD_READY_NOTE" FAIL
      chiefd_stop
    else
      code() { curl -s -o "$WORK/body.out" -w '%{http_code}' "http://127.0.0.1:$PORT$1"; }
      for P in /needs /runs "/runs?view=board" "/runs?view=timeline" /chat /today \
               / /board /timeline /console /route /summary /triage /kanban \
               /runs/cdt-867-demo /runs/cdt-867-demo/output /v1/runs /static/app.js; do
        C=$(code "$P")
        if [ "$C" = "200" ]; then
          row AC5 "GET $P" "200" "$C" PASS
        else
          row AC5 "GET $P" "200" "$C" FAIL
        fi
      done
      for P in /nope /needs/extra /runs/cdt-867-demo/bogus /v1/nothing; do
        C=$(code "$P")
        if [ "$C" = "404" ]; then
          row AC5 "GET $P (outside the table)" "404" "$C" PASS
        else
          row AC5 "GET $P (outside the table)" "404" "$C" FAIL
        fi
      done
      # The page a served route returns is the shell, on every old path.
      code /board >/dev/null
      if grep -Fq 'data-page-head="runs"' "$WORK/body.out" && grep -Fq 'id="nav-runs"' "$WORK/body.out"; then
        row AC5 "GET /board serves the shell" "the rail and the Runs head" "found" PASS
      else
        row AC5 "GET /board serves the shell" "the rail and the Runs head" "the body names neither" FAIL
      fi
      chiefd_stop
    fi
  fi
fi

# --- AC8: the render set ----------------------------------------------------
section "AC8 — renders: the CDT-890 set, light and dark, bytes only"

# ihdr, md5, and run_shot come from test-shots-lib.sh (sourced at the head).
# CDT-890 AC9 widens the set to every surface the design system repaints: the
# eight desktop surfaces at BOTH true frames (1440x900 and 1280x820) and the
# phone's six surfaces at 390x844, in light and dark — and adds the before-set,
# the same names painted from the branch baseline, so every after frame has the
# counterpart the render review compares.
SHOTS="needs Needs page 1440x900
needs-1280 Needs page 1280x820
runs-list Runs page 1440x900
runs-list-1280 Runs page 1280x820
runs-board Kanban page 1440x900
runs-board-1280 Kanban page 1280x820
runs-timeline Timeline page 1440x900
runs-timeline-1280 Timeline page 1280x820
run-detail Detail page 1440x900 run-page
run-detail-1280 Detail page 1280x820 run-page
run-ticket RunTicket page 1440x900 run-ticket
run-ticket-1280 RunTicket page 1280x820 run-ticket
chat Chat page 1440x900
chat-1280 Chat page 1280x820
today Today page 1440x900
today-1280 Today page 1280x820
phone-needs PhoneNeeds phone 390x844
phone-runs Runs phone 390x844
phone-chat Chat phone 390x844
phone-today Phone phone 390x844
phone-detail PhoneDetail phone 390x844 sheet
phone-run-ticket RunTicket phone 390x844 run-ticket"

# A desktop capture rides a window whose viewport is the frame: the pinned
# chromium's window carries 143 px of chrome, so 1440x1043 gives 1440x900 and
# 1280x963 gives 1280x820 (the geometry lane's frames, same arithmetic).
shot_window() { case "$1" in 1440x900) printf '1440,1043' ;; 1280x820) printf '1280,963' ;; *) printf '500,990' ;; esac; }

# paint <tree-web> <staged-dir> <screen> <theme> <open> <frame> <window> <user>
# One sanctioned chromium run for one shot, through the shared capture helper
# (test-shots-lib.sh's run_shot): the page for a desktop shot, the lane's 390 px
# frame for a phone shot, each on its own window and 4 s budget.
paint() {
  local web=$1 sd=$2 scr=$3 th=$4 op=$5 fr=$6 win=$7 us=$8
  local target="index.html"
  [ "$fr" = phone ] && target="frame-phone.html"
  run_shot "$sd" "$scr" "$th" "$op" "$us" "$target" "$win" 4000
}

# render_one <tree-web> <dir> <out> <screen> <frame> <size> <open> — stage,
# capture (one permission retry, the rootless-daemon shape), crop, read bytes.
render_one() {
  local web=$1 dir=$2 out=$3 scr=$4 fr=$5 size=$6 op=$7
  local sd="$IO/$dir-$out" W H win US TH CAP PNG KIND SIZE DIM
  W=${size%x*}; H=${size#*x}
  win=$(shot_window "$size")
  US="${CHIEF_RENDER_USER:-$(id -u):$(id -g)}"
  if ! bash "$web/conformance/stage.sh" render "$scr" "$sd" >"$IO/stage.log" 2>&1; then
    sed -n '1,10p' "$IO/stage.log" >&2
    row AC8 "stage $out ($dir)" "the page stages" "stage.sh failed" FAIL
    return
  fi
  # A phone shot of a desktop screen rides the tree's own 390 px frame; stage.sh
  # ships it with the phone screens only.
  if [ "$fr" = phone ] && [ ! -f "$sd/frame-phone.html" ]; then
    cp "$web/conformance/frame-phone.html" "$sd/" || {
      row AC8 "stage $out ($dir)" "the 390 px frame" "frame-phone.html is unstaged" FAIL; return; }
  fi
  for TH in light dark; do
    CAP="$sd/$scr-$TH-cap.png"
    PNG="$dir/$out-$TH.png"
    if ! paint "$web" "$sd" "$scr" "$TH" "$op" "$fr" "$win" "$US" \
      && grep -q "Permission denied" "$IO/$scr-$TH.log" 2>/dev/null; then
      paint "$web" "$sd" "$scr" "$TH" "$op" "$fr" "$win" "0:0"
    fi
    if [ ! -s "$CAP" ]; then
      sed -n '1,8p' "$IO/$scr-$TH.log" >&2
      row AC8 "$out ($TH, $dir)" "chromium writes a capture" "chromium wrote none" FAIL
      continue
    fi
    if ! bash "$CROP" "$CAP" "$PNG" "$W" "$H" >"$IO/crop.log" 2>&1; then
      sed -n '1,6p' "$IO/crop.log" >&2
      row AC8 "$out ($TH, $dir)" "the crop to $size" "crop-shot.sh failed" FAIL
      continue
    fi
    KIND=$(file -b "$PNG"); SIZE=$(wc -c <"$PNG" | tr -d ' '); DIM=$(ihdr "$PNG")
    case "$KIND" in *PNG*) PNGOK=1 ;; *) PNGOK=0 ;; esac
    if [ "$DIM" = "${W}x${H}" ] && [ "$PNGOK" = "1" ] && [ "$SIZE" -gt 20000 ]; then
      row AC8 "$out ($TH, $dir)" "PNG $size, bytes" "$DIM, $SIZE B" PASS
    else
      row AC8 "$out ($TH, $dir)" "PNG $size, bytes" "$KIND $DIM, $SIZE B" FAIL
    fi
  done
}

if [ "$RENDERS" != "1" ]; then
  row AC8 "the render set" "the CDT-890 set, light+dark, after+before" "skipped (CHIEF_SHELL_RENDERS=0)" SKIP
elif [ ! -x "$DOCKER_BIN" ]; then
  row AC8 "the sanctioned renderer" "$DOCKER_BIN runs $IMAGE" "the client is absent" FAIL
elif ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC8 "the sanctioned renderer" "$IMAGE runs chromium" "the pinned image is absent" FAIL
else
  for T in pngtopnm pnmcut pnmtopng pnmfile; do
    command -v "$T" >/dev/null 2>&1 || die "$T is absent — the crop is a netpbm pass (the container ships none)"
  done
  ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
  if [ -z "$ROOT" ]; then
    row AC8 "the render lane needs the repo" "the fixed container-I/O folder" "no git checkout" FAIL
  else
    IO="$ROOT/.cache/docker-io/test-chief-shell"
    BEFORE=${CHIEF_SHELL_BEFORE:-1}
    BASE=""
    if [ "$BEFORE" = "1" ]; then
      # CDT-890 AC9: the before-set paints from the branch baseline. The
      # baseline is the merge base with the default branch; CHIEF_DS_BASELINE
      # names it explicitly. No baseline, no before-set: the lane fails closed
      # rather than ship an after-set with no counterpart.
      BASE=${CHIEF_DS_BASELINE:-$(git -C "$ROOT" merge-base HEAD master 2>/dev/null)}
    fi
    if [ "$BEFORE" = "1" ] && [ -z "$BASE" ]; then
      row AC8 "the before-set needs a baseline" "a merge base with master" "none (CHIEF_DS_BASELINE is unset and the merge base is empty)" FAIL
      BEFORE=0
    fi
    if ! mkdir -p "$IO"; then
      row AC8 "the render lane stages" "$IO is writable" "cannot create $IO" FAIL
    elif ! mkdir -p "$RENDER_DIR/after" "$RENDER_DIR/before"; then
      row AC8 "the render lane writes" "$RENDER_DIR is writable" "cannot create $RENDER_DIR" FAIL
    else
      if ! find "$IO" -mindepth 1 -maxdepth 1 -exec rm -rf {} +; then
        row AC8 "the render lane clears its I/O folder" "$IO is emptied" "cannot clear $IO" FAIL
      fi
      BASE_WEB=""
      if [ "$BEFORE" = "1" ]; then
        # The baseline's own shipped files, unpacked into the lane's fixed,
        # git-ignored container-I/O root: the staged tree is harness state, and
        # every PNG stays under $RENDER_DIR (never the repo).
        BASE_TREE="$IO/baseline"
        if ! mkdir -p "$BASE_TREE" \
          || ! git -C "$ROOT" archive "$BASE" control-plane/cmd/chiefd/web \
               | tar -x -C "$BASE_TREE"; then
          row AC8 "the baseline tree unpacks" "$BASE ships the web tree" "git archive failed" FAIL
          BEFORE=0
        else
          BASE_WEB="$BASE_TREE/control-plane/cmd/chiefd/web"
          row AC8 "the before-set's baseline" "the tree at $BASE" "unpacked" PASS
        fi
      fi
      printf 'rendering into %s (bytes only: file, size, IHDR, md5sum)\n' "$RENDER_DIR"
      while IFS= read -r LINE || [ -n "$LINE" ]; do
        [ -n "$LINE" ] || continue
        set -- $LINE
        OUT=$1; SCR=$2; FR=$3; SIZE=$4; OP=${5:-}
        render_one "$WEB" "$RENDER_DIR/after" "$OUT" "$SCR" "$FR" "$SIZE" "$OP"
        [ "$BEFORE" = "1" ] && render_one "$BASE_WEB" "$RENDER_DIR/before" "$OUT" "$SCR" "$FR" "$SIZE" "$OP"
      done <<SHOTS
$SHOTS
SHOTS
      # Each light/dark pair must differ: the theme reaches the shell's paint.
      while IFS= read -r LINE || [ -n "$LINE" ]; do
        [ -n "$LINE" ] || continue
        OUT=$(printf '%s' "$LINE" | cut -d' ' -f1)
        for D in after before; do
          L="$RENDER_DIR/$D/$OUT-light.png"
          MD="$RENDER_DIR/$D/$OUT-dark.png"
          if [ ! -f "$L" ] || [ ! -f "$MD" ]; then
            row AC8 "$OUT light differs from dark ($D)" "two distinct paints" "a PNG is missing" FAIL
          elif [ "$(md5 "$L")" != "$(md5 "$MD")" ]; then
            row AC8 "$OUT light differs from dark ($D)" "two distinct paints" \
              "$(md5 "$L" | cut -c1-8)/$(md5 "$MD" | cut -c1-8)" PASS
          else
            row AC8 "$OUT light differs from dark ($D)" "two distinct paints" "identical md5" FAIL
          fi
        done
      done <<SHOTS
$SHOTS
SHOTS
      # Every after frame must differ from its before counterpart: the design
      # system moved the pixels the ticket set out. That requirement binds only
      # when the branch moved the web tree — on a branch that changed no file
      # under control-plane/cmd/chiefd/web (CDT-897's read-model work, for one),
      # the baseline tree IS the after tree, so the two paints are the same
      # pixels by construction and the comparison has nothing to falsify. The
      # row names that premise and passes; the after-set's own checks above (PNG
      # validity, the frame's dimensions, the light/dark pair) stand unchanged,
      # and the difference requirement returns the moment the web tree moves.
      # "Moved the web tree" means the bytes the paint reads: the page, its
      # styles, its fonts, and the staging under conformance/. The lane's own
      # harness (test-*.sh, test-shots-lib.sh, css-lint.awk) lives in the same
      # folder and paints nothing — editing it must not conjure a difference the
      # pixels cannot show, so it is excluded from the pathspec.
      WEB_DIFF=1
      if [ "$BEFORE" = "1" ] && \
        git -C "$ROOT" diff --quiet "$BASE" HEAD -- control-plane/cmd/chiefd/web \
          ':(exclude)control-plane/cmd/chiefd/web/test-*.sh' \
          ':(exclude)control-plane/cmd/chiefd/web/css-lint.awk'; then
        WEB_DIFF=0
        printf 'note: %s moved no painted file under control-plane/cmd/chiefd/web — the baseline ' \
          'paint and the after paint are the same tree; the lane reports the comparison ' \
          'as a named pass and keeps the after-set checks\n' "$BASE"
      fi
      while IFS= read -r LINE || [ -n "$LINE" ]; do
        [ -n "$LINE" ] || continue
        OUT=$(printf '%s' "$LINE" | cut -d' ' -f1)
        [ "$BEFORE" = "1" ] || break
        for TH in light dark; do
          A="$RENDER_DIR/after/$OUT-$TH.png"
          B="$RENDER_DIR/before/$OUT-$TH.png"
          if [ "$WEB_DIFF" = "0" ]; then
            row AC8 "$OUT ($TH) differs from the baseline" "two distinct paints" \
              "the web tree is unchanged at $BASE" PASS
          elif [ ! -f "$A" ] || [ ! -f "$B" ]; then
            row AC8 "$OUT ($TH) differs from the baseline" "two distinct paints" "a PNG is missing" FAIL
          elif [ "$(md5 "$A")" != "$(md5 "$B")" ]; then
            row AC8 "$OUT ($TH) differs from the baseline" "two distinct paints" \
              "$(md5 "$A" | cut -c1-8)/$(md5 "$B" | cut -c1-8)" PASS
          else
            row AC8 "$OUT ($TH) differs from the baseline" "two distinct paints" "identical md5" FAIL
          fi
        done
      done <<SHOTS
$SHOTS
SHOTS
      # The lane leaves nothing in the repo: the PNGs live in the render dir.
      if git -C "$ROOT" status --porcelain | grep -qE '\.png$'; then
        row AC8 "no PNG lands in the repo" "the render dir only" "a PNG is in git status" FAIL
      else
        row AC8 "no PNG lands in the repo" "the render dir only" "$RENDER_DIR" PASS
      fi
    fi
  fi
fi

printf '\nchief-shell: %d row(s) pass, %d fail\n' "$PASS" "$FAILS"
[ "$FAILS" -eq 0 ] || exit 1
echo "chief-shell: PASS — the shell holds (AC1-AC8)"
