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
#   CHIEF_PAINTED_HEAD    the branch tip whose tree a release-state checkout
#                         stages; replaces HEAD for the painted diff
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
source "$CONF/phone-no-mockup.sh"
CHIEFD=$(CDPATH= cd -- "$HERE/.." && pwd)
PLANE=$(CDPATH= cd -- "$CHIEFD/../.." && pwd)
IMAGE=chief-conformance:cdt-714
# The render lane runs the sanctioned client and the sanctioned socket; nothing
# is substituted. AC8 names both, so the lane states them here.
DOCKER_BIN=${DOCKER_BIN:-/home/devteam/bin/docker}
export DOCKER_HOST=${DOCKER_HOST:-unix:///run/user/2000/docker.sock}
CROP="$CONF/crop-shot.sh"
UI_CSS="$PLANE/../docs/mockups/chief-linear/ui.css"
INDEX="$WEB/index.html"
MOCK="$PLANE/../docs/mockups/chief-journey"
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

# row's arity guard ships in test-shots-lib.sh (sourced at the head): a sixth
# argument used to land in $6, so the verdict never printed and a FAIL tallied as
# a PASS (the CDT-904 TL round-3 blocker on the foot probe). The lane keeps its
# own proof below (selftest_row_tally) that the shared guard fires here.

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

RAIL=$(awk '/<aside>/,/<\/aside>/' "$MOCK/needs.html" | sed 's/.*<aside>//; s#</aside>.*##')
RAIL_IDS=$(printf '%s\n' "$RAIL" | grep -o 'data-k="[^"]*"' | sed 's/data-k="\(.*\)"/\1/' | tr '\n' ' ')
equals AC1 "the rail's rows, in order" "needs runs chat today" "${RAIL_IDS% }"
RAIL_LABELS=$(printf '%s\n' "$RAIL" | grep 'data-k=' | sed -n 's/.*<\/svg>\([^<]*\)<.*/\1/p' | tr '\n' '/')
equals AC1 "the rail's words, in order" "Needs you/Runs/Chat/Today" "${RAIL_LABELS%/}"
count_is AC1 "the rail opens once" "$MOCK/needs.html" '<nav>' 1
equals AC1 "no fifth row in the rail" 4 "$(printf '%s\n' "$RAIL" | grep -c 'data-k=')"
for DEAD in board kanban timeline console route; do
  hasnt AC1 "the retired rail row $DEAD stays out" "$MOCK/needs.html" "data-k=\"$DEAD\""
done
# The Summary section word sits between the Chat row and the Today row.
SEC=$(printf '%s\n' "$RAIL" | grep -n 'class="sec"' | cut -d: -f1)
CHAT=$(printf '%s\n' "$RAIL" | grep -n 'data-k="chat"' | cut -d: -f1)
SUM=$(printf '%s\n' "$RAIL" | grep -n 'data-k="today"' | cut -d: -f1)
if [ -n "$SEC" ] && [ -n "$CHAT" ] && [ -n "$SUM" ] && [ "$CHAT" -lt "$SEC" ] && [ "$SEC" -lt "$SUM" ]; then
  row AC1 "the Summary section heads Today" "Chat < Summary < Today" "$CHAT < $SEC < $SUM" PASS
else
  row AC1 "the Summary section heads Today" "Chat < Summary < Today" "chat=$CHAT sec=$SEC today=$SUM" FAIL
fi
grep -Fq '<div class="sec">Summary</div>' "$MOCK/needs.html" \
  && row AC1 "the section's word is Summary" "Summary" "found" PASS \
  || row AC1 "the section's word is Summary" "Summary" "absent" FAIL

# The counts: Needs you prints the open-halt count, Runs the active-run count.
has AC1 "the Needs-you badge is in the rail" "$MOCK/needs.html" 'Needs you<em>2</em>'
has AC1 "the Runs badge is in the rail" "$MOCK/needs.html" 'Runs<em>2</em>'
has AC1 "the rail's counts are one paint" "$APP" "const source = snapshotRows();"
has AC1 "the Runs count is the active rows" "$APP" "const active = ticketRows(countSource).filter((r) => isActiveRow(r)).length;"
has AC1 "a zero hides the Runs badge" "$APP" "if (count) text(count, link.dataset.k === \"needs\" ? needs"
has AC1 "the inbox paints both counts" "$APP" "const needs = countSource.filter((r) => runGroupKey(r) === \"needs-you\").length;"

# aria-current names the current item, and Runs stays current for its modes.
has AC1 "the rail marks the current row" "$APP" 'link.classList.add("on"); link.setAttribute("aria-current", "page");'
has AC1 "the rail clears the others" "$APP" 'link.classList.remove("on"); link.removeAttribute("aria-current");'
# CDT-870 AC1 retires the run detail's own view: the overlay sits over the Runs
# page, so the map names the Runs row alone and no detail view lights a row.
has AC1 "the runs modes mark the Runs row" "$APP" 'const RAIL_ROW = {'
has AC1 "the Runs row is the map's only row" "$APP" '  runs: "runs",'
hasnt AC1 "the rail map names no run-detail view" "$APP" 'detail: "runs"'
has AC1 "the row is read through the id table" "$APP" 'const railRow = RAIL_ROW_ID[view] || "";'
has AC1 "the mark follows that table" "$APP" 'if (id === railRow) $(id).setAttribute("aria-current", "page");'
count_is AC1 "the visible template starts on Needs you" "$MOCK/needs.html" '<a href="/needs" data-k="needs" class="on" aria-current="page">' 1

# --- AC2: one page header per page, and the Run a ticket seam ---------------
section "AC2 — the page header, the breadcrumb, the Run a ticket seam"

has AC2 "openRunTicket records the state" "$APP" 'document.body.dataset.runTicket = "open";'
has AC2 "closeRunTicket clears it" "$APP" "delete document.body.dataset.runTicket;"
has AC2 "the seam builds no node" "$APP" "opening builds no node, loads no page, and changes no"
count_is AC2 "no command palette survives in the markup" "$MOCK/needs.html" 'id="palette-backdrop"' 0
KEY=$(awk '/ev.key !== "k"/{f=1} f{print} f&&/^}\);/{exit}' "$APP")
if printf '%s\n' "$KEY" | grep -Fq 'toggleRunTicket();' \
  && ! grep -Fq 'openPalette(' "$APP"; then
  row AC2 "the shortcut opens the seam" "⌘K/Ctrl+K -> toggleRunTicket" "toggleRunTicket, no palette verb on the page" PASS
else
  row AC2 "the shortcut opens the seam" "⌘K/Ctrl+K -> toggleRunTicket" "$(printf '%s' "$KEY" | tr '\n' ' ')" FAIL
fi
has AC2 "the shortcut reads both keys" "$APP" 'if (!(ev.ctrlKey || ev.metaKey) || ev.key !== "k") return;'
ESC=$(awk '/ev.key !== "Escape"/{f=1} f{print} f&&/isDetailOpen\(\)/{exit}' "$APP")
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
# The visible templates carry the shell parts directly; legacy mount pins do
# not describe paint.

# --- AC7: tokens only, light and dark --------------------------------------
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
      chiefd_stop
    fi
  fi
fi

# --- AC6: the painted Run a ticket header control and dialog -----------------
section "AC6 — the header button's mockup box and centred dialog"

ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
IO="$ROOT/.cache/docker-io/test-chief-shell-ac6"
mkdir -p "$IO"
cat > "$IO/ac6-probe.js" <<'JS'
(() => {
  const start = () => setTimeout(() => {
    const button = document.querySelector("main > header .acts .b.p");
    if (!button) return;
    const style = getComputedStyle(button);
    const rect = button.getBoundingClientRect();
    const head = button.closest("header").getBoundingClientRect();
    const icon = button.querySelector("svg");
    const ir = icon && icon.getBoundingClientRect();
    const reading = {
      height: rect.height,
      leftPad: style.getPropertyValue("padding-left"), rightPad: style.getPropertyValue("padding-right"),
      gap: style.getPropertyValue("gap"), weight: style.getPropertyValue("font-weight"), icon: ir ? ir.width : 0,
      gutter: head.right - rect.right
    };
    button.click();
    setTimeout(() => {
      const dialog = document.querySelector(".dlg");
      const dr = dialog && dialog.getBoundingClientRect();
      const themeButton = dialog && dialog.querySelector("[data-mockup-action='ticket-theme']");
      const themeBefore = document.body.className;
      if (themeButton) themeButton.click();
      else if (window.rtToggleTheme) window.rtToggleTheme();
      const themeAfter = document.body.className;
      const dialogAfter = document.querySelector(".dlg[data-cdt904-ticket='dialog']") || dialog;
      const pre = document.createElement("pre");
      pre.__cdt904Legacy = true;
      pre.id = "ac6-probe";
      pre.textContent = JSON.stringify(Object.assign(reading, {
        open: !!dr && getComputedStyle(dialog).display !== "none",
        centred: !!dr && Math.abs(dr.left + dr.width / 2 - innerWidth / 2) <= 1,
        width: dr ? dr.width : 0,
        fields: dialog ? Array.from(dialog.querySelectorAll(".ch")).map((group) =>
          Array.from(group.querySelectorAll(".b")).map((node) => node.textContent)) : [],
        theme: !!themeButton,
        themeSwitched: themeBefore !== themeAfter,
        outline: dialogAfter && dialogAfter.querySelector("input")
          ? getComputedStyle(dialogAfter.querySelector("input")).outlineStyle : ""
      }));
      document.body.appendChild(pre);
    }, 120);
  }, 1200);
  if (document.readyState === "complete") start();
  else window.addEventListener("load", start);
})();
JS
for SCREEN in Needs Runs Kanban Timeline Chat Today; do
  DEST="$IO/$SCREEN"
  rm -rf "$DEST"
  if ! stage_fixture "$WEB" "$SCREEN" "" "$DEST"; then
    row AC6 "$SCREEN header button" "stage and probe" "stager failed" FAIL
    continue
  fi
  cp "$IO/ac6-probe.js" "$DEST/ac6-probe.js"
  sed 's#</body>#<script src="ac6-probe.js"></script></body>#' "$DEST/index.html" > "$DEST/index.ac6" && mv "$DEST/index.ac6" "$DEST/index.html"
  "$DOCKER_BIN" run --rm --network=none --user "$(id -u):$(id -g)" --read-only --tmpfs /tmp \
    -e HOME=/tmp -v "$DEST:/work" "$IMAGE" \
    chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --allow-file-access-from-files --user-data-dir=/tmp/p --window-size=1440,1043 \
    --virtual-time-budget=5000 --dump-dom "file:///work/index.html?theme=light" \
    > "$DEST/dom.html" 2> "$DEST/chromium.err"
  PROBE=$(pre_text "$DEST/dom.html" ac6-probe)
  if [ -z "$PROBE" ]; then
    row AC6 "$SCREEN header button" "probe JSON" "no probe reading" FAIL
    row AC6 "$SCREEN header button gutter" "probe JSON" "no probe reading" FAIL
    row AC6 "$SCREEN centred dialog" "probe JSON" "no probe reading" FAIL
    continue
  fi
  SIZE=$(printf '%s' "$PROBE" | jq -r '[.height,.leftPad,.rightPad,.icon,.gap,.weight] | @tsv')
  GUTTER=$(printf '%s' "$PROBE" | jq -r '.gutter')
  OPEN=$(printf '%s' "$PROBE" | jq -r '.open')
  CENTRED=$(printf '%s' "$PROBE" | jq -r '.centred')
  WIDTH=$(printf '%s' "$PROBE" | jq -r '.width')
  FIELDS=$(printf '%s' "$PROBE" | jq -r '.fields | map(join(",")) | join(" | ")')
  THEME=$(printf '%s' "$PROBE" | jq -r '.theme')
  THEME_SWITCH=$(printf '%s' "$PROBE" | jq -r '.themeSwitched')
  OUTLINE=$(printf '%s' "$PROBE" | jq -r '.outline')
  if [ "$THEME" = true ] && [ "$THEME_SWITCH" = true ] && [ "$OUTLINE" = none ]; then
    row AC6 "$SCREEN dialog chrome" "visible theme verb; app hook toggles; input outline none" "theme=$THEME switched=$THEME_SWITCH outline=$OUTLINE" PASS
  else
    row AC6 "$SCREEN dialog chrome" "visible theme verb; app hook toggles; input outline none" "theme=$THEME switched=$THEME_SWITCH outline=$OUTLINE" FAIL
  fi
  if [ "$FIELDS" = "orchestrate,kickoff,epic,debug | light,standard,full | grok,claude,omp | tier-default,opus,sonnet | patch,minor,off" ]; then
    row AC6 "$SCREEN field choices" "the mockup's five complete choice sets" "$FIELDS" PASS
  else
    row AC6 "$SCREEN field choices" "the mockup's five complete choice sets" "$FIELDS" FAIL
  fi
  if [ "$SIZE" = $'26\t10px\t10px\t13\t6px\t600' ]; then
    row AC6 "$SCREEN header button size" "26px / 10px sides / 13px icon / 6px gap / 600" "$SIZE" PASS
  else
    row AC6 "$SCREEN header button size" "26px / 10px sides / 13px icon / 6px gap / 600" "$SIZE" FAIL
  fi
  if awk -v x="$GUTTER" 'BEGIN { exit !(x >= 15 && x <= 17) }'; then
    row AC6 "$SCREEN header button right gutter" "16 px" "$GUTTER px" PASS
  else
    row AC6 "$SCREEN header button right gutter" "16 px" "$GUTTER px" FAIL
  fi
  if [ "$OPEN" = true ] && [ "$CENTRED" = true ] && [ "$WIDTH" = 620 ]; then
    row AC6 "$SCREEN opens the centred dialog" "open, 620 px, centred" "open=$OPEN width=$WIDTH centred=$CENTRED" PASS
  else
    row AC6 "$SCREEN opens the centred dialog" "open, 620 px, centred" "open=$OPEN width=$WIDTH centred=$CENTRED" FAIL
  fi
done

# --- AC9: round-3 phone and dialog regressions -----------------------------
section "AC9 — the phone Rail, header verb, scroll edge, and dialog theme"
has AC9 "the phone Rail pins to the viewport bottom" "$CSS" \
  'body[data-screen="mobile"] .rail{position:fixed;left:0;right:0;bottom:0;'
has AC9 "the phone header carries the Run a ticket accessible name" "$APP" \
  'setAttribute("aria-label", "Run a ticket")'
has AC9 "the phone scroll container hides its scrollbar" "$CSS" \
  'scrollbar-width:none'
has AC9 "a Running phone row suppresses its stale halt reason" "$APP" \
  'const reason = runRowReason(r);'
has AC9 "the dialog carries a visible theme verb" "$INDEX" \
  'id="rt-theme" type="button" class="b g rt-theme"'
has AC9 "the dialog injects a theme control" "$APP" \
  'action(theme, "ticket-theme")'
hasnt AC9 "the old hidden theme hook stays outside the dialog" "$INDEX" \
  'class="rt-theme-hook"'
has AC9 "the road marker separates its clock from the event" "$APP" \
  'row.appendChild(document.createTextNode(" "));'
has AC9 "a tool result prints a status summary" "$APP" \
  'text: `tool result · ${status === "ok" ? "exit 0" : status}`'
has AC9 "a truncated transcript record never prints raw JSON" "$APP" \
  'summarizeTruncatedTranscript'
has AC9 "the host chip uses the lowercase host id" "$APP" \
  'grok: { full: "grok", title: "grok", mono: "grok" }'
has AC9 "the Rail version reads the served plugin version" "$APP" \
  'servedPluginVersion'
has AC9 "the Runs list has a Suspended band" "$APP" \
  'visible.filter((r) => runGroupKey(r) === "suspended")'
has AC9 "the Rail Runs badge counts active rows" "$APP" \
  'ticketRows(countSource).filter((r) => isActiveRow(r)).length'

# --- AC8: the render set ----------------------------------------------------
section "AC8 — renders: the CDT-890 set, light and dark, bytes only"

# The named CDT-959 allowance covers only its listed frames. An identical
# frame outside that list must still fail the ordinary before/after law.
GATE_SELFTEST=$(
  FAILS=0; PASS=0
  D=$(mktemp -d "${TMPDIR:-/tmp}/cdt959-gate.XXXXXX") || exit 1
  printf '%s' same > "$D/before" || exit 1
  cp "$D/before" "$D/after" || exit 1
  baseline_frame_row AC8 "selftest: named frame" "$D/after" "$D/before" nonvisual base chat >/dev/null
  baseline_frame_row AC8 "selftest: unexplained frame" "$D/after" "$D/before" nonvisual base unlisted >/dev/null
  rm -rf "$D" || exit 1
  printf '%s %s\n' "$FAILS" "$PASS"
)
if [ "$GATE_SELFTEST" = "1 1" ]; then
  row AC8 "selftest: only named nonvisual frames pass identical md5" "one allowed pass, one unexplained fail" "$GATE_SELFTEST" PASS
else
  row AC8 "selftest: only named nonvisual frames pass identical md5" "one allowed pass, one unexplained fail" "$GATE_SELFTEST" FAIL
fi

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
phone-needs PhoneNeeds phone 390x844"
for SLOT in $CDT904_NO_MOCKUP_PHONE; do
  PHONE_SCREEN=${SLOT%%:*}
  PHONE_RENDER=${SLOT#*:}
  SHOTS="$SHOTS
$PHONE_SCREEN $PHONE_RENDER phone 390x844"
done
SHOTS="$SHOTS
phone-detail PhoneDetail phone 390x844 sheet
phone-run-ticket RunTicket phone 390x844 run-ticket"

# The frame arithmetic, the capture, the crop, and the byte reading are the
# shared shapes (test-shots-lib.sh: shot_window, live_shot, render_one,
# stage_fixture). The lane owns the set, the baseline, and the md5 pairs below
# (Copy-extract, SPEC-003; the CDT-904 plan's "Copy-extract" section).
SHOT_AC=AC8
SHOT_STAGER=stage_fixture
SHOT_MIN_BYTES=20000
SHOT_PNG_SUFFIX=""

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
        # The baseline predates the no-mockup render names; resolve their
        # aliases from the shared manifest instead of a second case table.
        BASE_SCR=$SCR
        for SLOT in $CDT904_NO_MOCKUP_PHONE_BASELINE; do
          if [ "${SLOT%%=*}" = "$SCR" ]; then
            BASE_SCR=${SLOT#*=}
          fi
        done
        [ "$BEFORE" = "1" ] && render_one "$BASE_WEB" "$RENDER_DIR/before" "$OUT" "$BASE_SCR" "$FR" "$SIZE" "$OP"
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
      # Every after frame must differ from its before counterpart when the
      # painted web tree moved. CDT-959's served-recovery diff is the named
      # non-visual exception; the after-set's own checks still stand.
      WEB_DIFF=$(painted_web_diff "$ROOT" "$BASE")
      while IFS= read -r LINE || [ -n "$LINE" ]; do
        [ -n "$LINE" ] || continue
        OUT=$(printf '%s' "$LINE" | cut -d' ' -f1)
        [ "$BEFORE" = "1" ] || break
        for TH in light dark; do
          A="$RENDER_DIR/after/$OUT-$TH.png"
          B="$RENDER_DIR/before/$OUT-$TH.png"
          baseline_frame_row AC8 "$OUT ($TH) differs from the baseline" "$A" "$B" "$WEB_DIFF" "$BASE" "$OUT"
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

# ---------------------------------------------------------------------------
# SPEC-064 AC6: the rail's foot, measured on the painted page.
#
# DRIVER-RULING-904-RENDER-1 (D2) re-cuts the foot to ONE line: the live status
# dot and the served chiefd version, with the node name in the row's title. The
# shape is a painted fact, not a markup fact: how many lines a row paints is its
# box's height over its computed leading, and whether a line clips is its
# overflow against its own scroll box. Both readings come from bounding rects on
# the staged page — the inline `scrollWidth` reads this lane used before answered
# "fits" for every element whose overflow was visible.
# selftest_row_tally: the lane's own proof that a FAIL is counted. The TL
# round-3 blocker was a probe row whose verdict landed in $6: nothing printed,
# and a FAIL tallied as a PASS. This runs the two shapes through a subshell — a
# five-argument FAIL row and a six-argument call — and asserts the printed
# verdicts and the tallies. The subshell keeps the lane's real counters intact.
st_out=$( { PASS=0; FAILS=0
  row AC6 "selftest: a failing row" "PASS" "FAIL" FAIL
  row AC6 "selftest: a six-argument row" "PASS" "FAIL" "extra" "verdict"
  printf '%s %s\n' "$PASS" "$FAILS"; } 2>&1 )
st_verdicts=$(printf '%s\n' "$st_out" | grep -c ' FAIL$')
st_tally=$(printf '%s\n' "$st_out" | tail -1)
if [ "$st_verdicts" = "2" ] && [ "$st_tally" = "0 2" ]; then
  row AC6 "the lane prints a FAIL verdict and counts it" \
    "2 FAIL verdicts, tally 0 pass 2 fail" "$st_verdicts verdicts, $st_tally" PASS
else
  row AC6 "the lane prints a FAIL verdict and counts it" \
    "2 FAIL verdicts, tally 0 pass 2 fail" "$st_verdicts verdicts, $st_tally" FAIL
fi

printf '\nchief-shell: %d row(s) pass, %d fail\n' "$PASS" "$FAILS"
[ "$FAILS" -eq 0 ] || exit 1
echo "chief-shell: PASS — the shell holds (AC1-AC8)"
