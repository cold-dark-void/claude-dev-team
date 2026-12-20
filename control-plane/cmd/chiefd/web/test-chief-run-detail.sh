#!/usr/bin/env bash
# CDT-870 — the Chief run-detail overlay lane (SPEC-056 § "### CDT-870", AC1–AC11).
#
# The overlay's own acceptance lane: the single dialog that opens over the
# still-painted Runs list from every run-opening control; the five-tab strip and
# its in-place panel switch; the history semantics of Close, Esc, and Back; the
# deep links that land Runs in list mode with the overlay raised; the served
# reads behind each tab, including the new read-only decisions read; the visible
# verb row with its refusals; the theme-token scrollbars (folds CDT-817); the
# chief-linear palette in light and dark; and the 12-render set.
#
#   bash control-plane/cmd/chiefd/web/test-chief-run-detail.sh
#
# Env:
#   CHIEF_RD_LIVE=0     skip the served proofs (AC6, AC8 — needs the go toolchain)
#   CHIEF_RD_DOM=0      skip the painted-tab block (AC1, AC4, AC5, AC7 — needs
#                       the sanctioned container)
#   CHIEF_RD_GEOM=0     skip the measured block (AC1, AC5, AC7 — needs the
#                       sanctioned container)
#   CHIEF_RD_RENDERS=0  skip the render block (AC11) — the default runs it
#   CHIEF_RD_RENDERS_DIR  where the PNGs land
#                       (default ${TMPDIR:-/tmp}/CDT-870-renders — never the repo)
#   CHIEF_RENDER_USER     the container's --user (default $(id -u):$(id -g))
#   DOCKER_BIN            the sanctioned container client
#                       (default /home/devteam/bin/docker); DOCKER_HOST names
#                       the socket, as every chief lane runs it
#
# Exit: 0 = every row PASS; 1 = a row FAILed; 2 = the lane cannot run its own
# tools. A missing renderer for AC11 is a FAIL row that names the image,
# matching the lanes' fail-closed rule.
#
# The renderer is the sanctioned one and none is substituted: the pinned
# chief-conformance:cdt-714 container running chromium --headless --screenshot,
# per docs/internal/chief-ui-acceptance.md § "Render mechanism (T23)". The lane
# reads the PNGs as bytes only — file, size, the IHDR chunk, md5sum — and never
# opens an image (one image read ends the driver's session).
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB="$HERE"
CONF="$HERE/conformance"
CHIEFD=$(CDPATH= cd -- "$HERE/.." && pwd)
PLANE=$(CDPATH= cd -- "$CHIEFD/../.." && pwd)
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
IMAGE=chief-conformance:cdt-714
DOCKER_BIN=${DOCKER_BIN:-/home/devteam/bin/docker}
export DOCKER_HOST=${DOCKER_HOST:-unix:///run/user/2000/docker.sock}
CROP="$CONF/crop-shot.sh"
# The CSS declaration dump, the two byte readings, and the pinned capture run are
# shared with the shell, runs, and run-ticket lanes (Copy-extract, SPEC-003).
SHOTS="$WEB/test-shots-lib.sh"
# shellcheck source=./test-shots-lib.sh
. "$SHOTS"
UI_CSS="$ROOT/docs/mockups/chief-linear/ui.css"
INDEX="$WEB/index.html"
APP="$WEB/app.js"
CSS="$WEB/style.css"
GO_API="$PLANE/chief/api.go"
GO_SHIP="$PLANE/chief/ship.go"

LIVE=${CHIEF_RD_LIVE:-1}
DOM=${CHIEF_RD_DOM:-1}
GEOM=${CHIEF_RD_GEOM:-1}
RENDERS=${CHIEF_RD_RENDERS:-1}
RENDER_DIR=${CHIEF_RD_RENDERS_DIR:-${TMPDIR:-/tmp}/CDT-870-renders}

# The overlay's five tabs, in the order the strip wears them (AC4), and the deep
# link's focus word for each (AC8): `events` is the journal's URL word.
TABS="overview output stages journal decisions"

ROWFMT='%-4s %-46s %-32s %-30s %s\n'
FAILS=0
PASS=0

row() { # ac check expected actual verdict
  printf "$ROWFMT" "$1" "$2" "$3" "$4" "$5"
  if [ "$5" = "FAIL" ]; then FAILS=$((FAILS + 1)); else PASS=$((PASS + 1)); fi
}

die() { echo "chief-run-detail: $*" >&2; exit 2; }

for F in "$INDEX" "$APP" "$CSS" "$GO_API" "$GO_SHIP"; do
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

# body_of <file> <func-name> — the shipped function, first line to its close.
body_of() {
  awk -v f="$2" '$0 ~ "^(async )?function "f"\\(" {g=1} g {print} g && /^\}/ {exit}' "$1"
}

# in_body <ac> <check> <func> <needle> — a pin on one shipped function, so a
# copy of the text elsewhere in the file cannot answer it.
in_body() { # ac check func needle
  if body_of "$APP" "$3" | grep -Fq -- "$4"; then
    row "$1" "$2" "in $3" "found" PASS
  else
    row "$1" "$2" "in $3" "absent: $4" FAIL
  fi
}

out_of_body() { # ac check func needle
  if body_of "$APP" "$3" | grep -Fq -- "$4"; then
    row "$1" "$2" "absent from $3" "present: $4" FAIL
  else
    row "$1" "$2" "absent from $3" "absent" PASS
  fi
}

# ---------------------------------------------------------------------------
section "AC1 — one overlay over the Runs list, never a page of its own"

has AC1 "the overlay is one dialog element" "$INDEX" \
  '<aside id="detail" class="detail" role="dialog" aria-modal="true" aria-label="Run detail"'
has AC1 "the overlay carries a dimmed scrim" "$INDEX" \
  '<div id="detail-scrim" class="detail-scrim" hidden></div>'
has AC1 "the head names the page it sits over" "$INDEX" \
  '<span id="detail-back" class="crumb-page">Runs</span>'
has AC1 "the head carries a Close control" "$INDEX" 'id="detail-close"'
has AC1 "the Close control is labelled Close" "$INDEX" '✕ Close</button>'
# The breadcrumb is the page's name, not a link: the overlay is not a page.
BACK=$(grep -F -- 'id="detail-back"' "$INDEX")
case "$BACK" in
  *"<a "*) row AC1 "the breadcrumb is a word, not a link" "no anchor" "$BACK" FAIL ;;
  *) row AC1 "the breadcrumb is a word, not a link" "no anchor" "a span" PASS ;;
esac
# The retired branch: no full-page run-detail view remains in the CSS, the app,
# or the markup.
hasnt AC1 "the app ships no detail view branch" "$APP" 'data-view="detail"'
hasnt AC1 "the sheet ships no detail view branch" "$CSS" 'data-view="detail"'
hasnt AC1 "the markup ships no detail view branch" "$INDEX" 'data-view="detail"'
has AC1 "the overlay paints on the overlay attribute" "$CSS" \
  'body:not([data-run-detail="open"]) #detail'
# The list stays: the overlay opens by painting the Runs page under the scrim,
# and the rail row's aria-current is the shell's own reading of that view.
in_body AC1 "opening paints the Runs page under the scrim" openDetailOverlay 'showView("runs");'
in_body AC1 "opening raises the overlay" openDetailOverlay \
  'document.body.dataset.runDetail = "open";'
in_body AC1 "opening hides the scrim from the page" openDetailOverlay \
  '$("detail-scrim").hidden = false;'
in_body AC1 "opening moves focus into the overlay" openDetail \
  '$("detail-close").focus({ preventScroll: true });'
in_body AC1 "Tab stays inside the overlay" detailTrapTab 'ev.preventDefault();'
in_body AC1 "the trap walks the overlay's own stops" detailStops \
  '$("detail").querySelectorAll('
in_body AC1 "closing restores the opener's focus" closeDetailOverlay \
  'detailOpener.focus({ preventScroll: true });'
# The list keeps its own scroll: the overlay's paint never touches the window,
# and the scrim is a fixed layer over it.
out_of_body AC1 "opening scrolls no page" openDetail 'window.scrollTo('
out_of_body AC1 "opening locks no page scroll" openDetailOverlay 'documentElement.style.overflow'
has AC1 "the scrim is a fixed layer, not a reflow" "$CSS" '.detail-scrim {'
has AC1 "the overlay is a fixed box over the page" "$CSS" '.detail {'

# The stack is explicit: the Run a ticket dialog (CDT-869) keeps its layer above
# the overlay, so it stays the topmost surface and closes first on Esc.
css_z() { # selector -> the z-index its own block declares, empty when it has none
  awk -v sel="$1" '
    index($0, sel " {") == 1 { inb = 1; next }
    inb && /}/ { inb = 0 }
    inb && /z-index/ { gsub(/[^0-9]/, "", $0); print; exit }
  ' "$CSS"
}
z_row() { # ac label under over
  local a b
  a=$(css_z "$3")
  b=$(css_z "$4")
  if [ -n "$a" ] && [ -n "$b" ] && [ "$a" -lt "$b" ]; then
    row "$1" "$2" "$3 under $4" "z $a below z $b" PASS
  else
    row "$1" "$2" "$3 under $4" "z ${a:-none} vs ${b:-none}" FAIL
  fi
}
z_row AC1 "the scrim sits under the overlay" '.detail-scrim' '.detail'
z_row AC1 "the Run ticket dialog stays above" '.detail' '.rt-backdrop'

# ---------------------------------------------------------------------------
section "AC2 — Close, Esc, and Back return to the same list, mode, filter, and scroll"

in_body AC2 "opening saves the place it sits over" openDetail 'captureDetailReturn();'
in_body AC2 "the saved place names the source view" captureDetailReturn \
  'view: fromView || document.body.dataset.view || DEFAULT_VIEW,'
in_body AC2 "the saved place names the Runs mode" captureDetailReturn 'mode: runsMode,'
in_body AC2 "the saved place saves the list's scroll" captureDetailReturn 'saveRunsScroll();'
in_body AC2 "opening writes one history entry for the run path" openDetail \
  'writePath(pathForRun(runID, pathFocusForTab(detailTab)));'
has AC2 "the writer pushes, and only the page's writes count" "$APP" 'history.pushState'
in_body AC2 "Close takes the history-back path" closeDetail \
  'if (writeHistory && backThroughHistory()) return;'
in_body AC2 "a cold deep link is closed by a replace" closeDetail \
  'if (writeHistory) replaceRunPathWithList();'
in_body AC2 "the replace writes no new entry" replaceRunPathWithList \
  'history.replaceState(history.state, "", RUNS_MODE_PATHS.list);'
in_body AC2 "the replace lands the Runs list mode" replaceRunPathWithList 'runsMode = "list";'
in_body AC2 "the replace paints the Runs page" replaceRunPathWithList 'showView("runs");'
in_body AC2 "the opened row stays selected" closeDetail 'markRunsPick(opened);'
in_body AC2 "the list's scroll comes back with the page" closeDetailOverlay \
  'restoreRunsScroll();'
in_body AC2 "a non-Runs source page comes back with its scroll" closeDetailOverlay \
  'window.scrollTo(0, at.y);'
in_body AC2 "the pane stops reading on close" closeDetail 'stopOutputPoll();'
out_of_body AC2 "Close reloads no page" closeDetail 'location.reload('
out_of_body AC2 "Close assigns no location" closeDetail 'location.assign('
# Esc: the dialog above the overlay closes first, and the overlay is the second
# answer (CDT-869 keeps its precedence).
ESC=$(awk '/ev.key !== "Escape"/{f=1} f{print} f&&/closeDetail\(\)/{exit}' "$APP")
if printf '%s\n' "$ESC" | grep -qF 'closeRunTicket();' \
  && printf '%s\n' "$ESC" | sed -n '/closeRunTicket();/,$p' | grep -qF 'closeDetail('; then
  row AC2 "Esc closes the dialog above first, then the overlay" \
    "closeRunTicket before closeDetail" "in that order" PASS
else
  row AC2 "Esc closes the dialog above first, then the overlay" \
    "closeRunTicket before closeDetail" "${ESC:-no Escape block}" FAIL
fi
# The in-place close returns from its own arm: the Esc that shut the overlay
# stops there and reaches no verb below it (SPEC-056 ### CDT-871 AC6).
ESCCLOSE=$(esc_close_arm "$APP")
if printf '%s\n' "$ESCCLOSE" | grep -qF 'closeDetail();' \
  && printf '%s\n' "$ESCCLOSE" | grep -qE '^[[:space:]]*return;[[:space:]]*$'; then
  row AC2 "Esc takes the same history-back path" \
    "the arm closes in place and returns" "found" PASS
else
  row AC2 "Esc takes the same history-back path" \
    "the arm closes in place and returns" "absent" FAIL
fi
# A tab switch is page state: the switcher calls no writer.
TAB=$(body_of "$APP" showRunTab)
if printf '%s\n' "$TAB" | grep -qE 'writePath|pushState|replaceState|history\.'; then
  row AC2 "a tab switch writes no URL and no history" "no writer, no history call" \
    "$(printf '%s\n' "$TAB" | grep -E 'writePath|pushState|replaceState|history\.' | head -1)" FAIL
else
  row AC2 "a tab switch writes no URL and no history" "no writer, no history call" "none" PASS
fi
out_of_body AC2 "a tab switch reloads no page" showRunTab 'location.reload('

# ---------------------------------------------------------------------------
section "AC3 — every opener lands the overlay over the Runs page"

in_body AC3 "a non-Runs opener lands Runs in list mode" openDetailOverlay \
  'if (!fromRuns) runsMode = "list";'
in_body AC3 "the overlay records the view it opened from" captureDetailReturn \
  'detailReturn = {'
in_body AC3 "the source page's selection is kept" openDetail 'markRunsPick(runID);'
in_body AC3 "Today's decision row opens the journal tab" renderTodayDecisions \
  'pathForRun(r.run_id, "events")'
in_body AC3 "Today's ship row opens the journal tab" renderTodayShips \
  'pathForRun(r.run_id, "events")'
count_is AC3 "the digest rows share the one overlay seam" "$APP" \
  'openDetail(line.dataset.run, line.dataset.tab || "events");' 1
has AC3 "the toast's Open run opens the output tab" "$APP" 'openDetail(runID, "output");'
has AC3 "a focus word names the tab it opens" "$APP" 'function runTabFor(focus) {'
has AC3 "the journal's URL word is events" "$APP" 'events: "journal",'
# The openers are the shipped controls: Needs you's Open run, the chat chips, the
# phone card, Today's rows, the toast, and the Runs rows/cards/lanes. Every one
# of them reaches the overlay through openDetail — the page ships one opener.
N=$(grep -cE '(await )?openDetail\(' "$APP")
if [ "$N" -ge 12 ]; then
  row AC3 "one opener serves every surface" "every run-opening control calls openDetail" \
    "$N call sites" PASS
else
  row AC3 "one opener serves every surface" "every run-opening control calls openDetail" \
    "only $N call sites" FAIL
fi
count_is AC3 "no surface ships a second run-detail page" "$INDEX" \
  'id="detail"' 1

# ---------------------------------------------------------------------------
section "AC4 — the five-tab strip, switched in place"

has AC4 "the strip names its region" "$INDEX" \
  'class="run-tabs" data-region="run-detail-tabs" role="tablist"'
count_is AC4 "the strip carries five tabs" "$INDEX" 'role="tab"' 5
count_is AC4 "every tab has its panel" "$INDEX" 'role="tabpanel"' 5
count_is AC4 "exactly one tab is selected in the markup" "$INDEX" 'aria-selected="true"' 1
count_is AC4 "the strip is labelled" "$INDEX" 'aria-label="Run detail sections"' 1
for T in $TABS; do
  has AC4 "the $T tab is in the strip" "$INDEX" "id=\"run-tab-$T\""
  has AC4 "the $T panel is in the overlay" "$INDEX" "id=\"run-pane-$T\""
done
# The order is the mockup's: overview, output, stages, journal, decisions.
ORDER=$(grep -o 'data-run-tab="[a-z]*"' "$INDEX" | sed -e 's/.*="//' -e 's/"//' \
  | awk 'NR>1' | awk '!seen[$0]++' | tr '\n' ' ')
equals AC4 "the strip's order is the mockup's" "overview output stages journal decisions " "$ORDER"
has AC4 "the tab table is the strip's own" "$APP" 'const RUN_TABS = ['
has AC4 "the tab table is published for the lanes" "$APP" 'window.RUN_TABS = RUN_TABS;'
in_body AC4 "activating a tab marks it selected" showRunTab \
  'btn.setAttribute("aria-selected", String(on));'
in_body AC4 "only one panel shows at a time" showRunTab '$(panelId).hidden = !on;'
in_body AC4 "the strip's own data attribute follows the tab" showRunTab \
  '$("detail").dataset.runTab = detailTab;'
out_of_body AC4 "a tab switch navigates no page" showRunTab 'location.'

# ---------------------------------------------------------------------------
section "AC5 — every tab renders from served reads and invents nothing"

in_body AC5 "overview reads the run's own document" readDetail \
  '/v1/runs/${encodeURIComponent(selectedRun)}`'
in_body AC5 "output reads the bounded transcript tail" pollOutput \
  '/output?lines=${OUTPUT_LINES}'
in_body AC5 "output streams from the served stream" openOutputStream \
  '/output/stream'
in_body AC5 "journal reads the run's events" loadEvents '/events'
in_body AC5 "decisions reads the served decisions read" loadDecisions \
  '/v1/runs/${encodeURIComponent(runID)}/decisions'
has AC5 "the steer form posts the served correction" "$APP" '/corrections'
in_body AC5 "stages cuts the run's own journal phases" renderStages 'timelinePhases(r, detailEvents'
in_body AC5 "the current stage stays open to now" renderStages '"running now"'
in_body AC5 "stages names its empty reading" renderStages 'item(list, STAGES_EMPTY);'
in_body AC5 "decisions names its empty reading" loadDecisions 'item(list, DECISIONS_EMPTY);'
in_body AC5 "an unreadable decisions read refuses in the status region" loadDecisions \
  'showRefusal(`The decision cards are unreadable:'
has AC5 "the decisions row carries the card's facts" "$APP" \
  'card.decided_by, card.actor, card.blocking_condition, card.rationale,'
in_body AC5 "an unknown run renders the not-found state" readDetail 'showRunNotFound'
has AC5 "the not-found pane is inside the overlay" "$INDEX" \
  '<section id="detail-notfound-pane" class="notfound" hidden>'
has AC5 "the refusal line is inside the overlay" "$INDEX" \
  '<p id="detail-refusal" class="refusal" role="status" hidden></p>'
# The stages tab cuts no invented stage: it reads the timeline's own fold.
hasnt AC5 "the stages tab invents no stage list" "$APP" 'const STAGE_WORDS_ALL'

# ---------------------------------------------------------------------------
section "AC6 — chiefd serves the decisions read (the Go suite owns the walk)"

has AC6 "the route is served" "$GO_API" \
  'mux.HandleFunc("GET /v1/runs/{runID}/decisions", c.apiRunDecisions)'
has AC6 "the document names the run" "$GO_API" '"run_id": runID, "decisions": cs'
has AC6 "an empty set is served as an empty list" "$GO_API" 'cs = []DecisionCard{}'
has AC6 "the card carries the SPEC-033 fields" "$GO_SHIP" 'DecidedBy         string `json:"decided_by"`'
has AC6 "the card carries the blocking condition" "$GO_SHIP" 'BlockingCondition any    `json:"blocking_condition"`'
has AC6 "the card carries the rationale" "$GO_SHIP" 'Rationale         string `json:"rationale"`'
has AC6 "the card carries the actor" "$GO_SHIP" 'Actor             string `json:"actor"`'
has AC6 "the walk is the shipped ledger walk" "$GO_SHIP" 'if _, err := c.cardLedgerPaths(rs.Ticket); err != nil {'
has AC6 "the fold is the shipped card fold" "$GO_SHIP" \
  'c.foldLedgerCards(ctx, rs.Ticket, verbatimCardLinks(), func(card decisionCard) bool {'
has AC6 "the cards are filtered to the run" "$GO_SHIP" 'if card.RunID != runID {'
RD_BODY=$(awk '/^func \(c \*Chief\) RunDecisions\(/{f=1} f{print} f&&/^\}/{exit}' "$GO_SHIP")
if printf '%s\n' "$RD_BODY" | grep -qE 'os\.(WriteFile|Create|OpenFile)|INSERT|Append|Exec\('; then
  row AC6 "the read writes nothing" "no write call in the reader" \
    "$(printf '%s\n' "$RD_BODY" | grep -E 'os\.(WriteFile|Create|OpenFile)|INSERT|Append|Exec\(' | head -1)" FAIL
else
  row AC6 "the read writes nothing" "no write call in the reader" "none" PASS
fi
GO_TESTS=$PLANE/chief/cdt870_test.go
if [ -f "$GO_TESTS" ]; then
  row AC6 "the Go suite covers the read" "a test file for the decisions read" \
    "${GO_TESTS#"$ROOT"/}" PASS
  for T in TestRunDecisionsServesTheRunsOwnCardsInLedgerOrder \
           TestRunDecisionsSkipsACorruptLine \
           TestRunDecisionsAnswersTheEmptyListForNoLedger \
           TestRunDecisionsRefusesAnUnknownRunAndAnUnsafeTicket \
           TestRunDecisionsWritesNothing; do
    has AC6 "the suite proves $T" "$GO_TESTS" "func $T("
  done
else
  row AC6 "the Go suite covers the read" "a test file for the decisions read" "absent" FAIL
fi

# ---------------------------------------------------------------------------
section "AC7 — every verb is visible; a refused verb names its reason"

for V in answer stop resume suspend retry; do
  has AC7 "the row ships the $V verb" "$INDEX" "id=\"action-$V\""
  if grep -A 3 -F "id=\"action-$V\"" "$INDEX" | grep -qF 'hidden'; then
    row AC7 "the $V verb ships visible" "no hidden attribute" "hidden" FAIL
  else
    row AC7 "the $V verb ships visible" "no hidden attribute" "visible" PASS
  fi
done
has AC7 "Retry is the row's fifth verb (SCOPE-Q-2)" "$INDEX" 'id="action-retry"'
ROW_ORDER=$(grep -o 'id="action-[a-z]*"' "$INDEX" | sed -e 's/.*action-//' -e 's/"//' | tr '\n' ',')
equals AC7 "the row's order is the mockup's" "answer,stop,resume,suspend,retry," "$ROW_ORDER"
has AC7 "the row's reasons are visible text" "$INDEX" \
  '<p id="verb-reason" class="verb-reason" role="status"></p>'
has AC7 "a verb's refusal reaches its title" "$APP" 'btn.title = allowed ? "" : (noRoute ? NO_RESUME_ROUTE'
has AC7 "the gate writes the reason line" "$APP" 'setVerbReason(action.verb, btn.title);'
has AC7 "the unsettled state is named" "$APP" 'const NOT_SETTLED = "the run'\''s state is not settled yet";'
has AC7 "the missing route is named" "$APP" 'const NO_RESUME_ROUTE = "no resume route";'
has AC7 "the spent budget is named" "$APP" 'const NO_RETRIES_LEFT = "no retries left";'
hasnt AC7 "a refused verb is never removed from the row" "$APP" 'btn.hidden = '
ANSWER=$(awk '/\$\("action-answer"\).addEventListener\("click"/{f=1} f{print} f&&/^}\);/{exit}' "$APP")
if printf '%s\n' "$ANSWER" | grep -qF '$("steer-text").focus();' \
  && ! printf '%s\n' "$ANSWER" | grep -qE 'postJSON|fetch\('; then
  row AC7 "Answer moves focus to the note and posts nothing" \
    "focus on the steer note, no post" "found" PASS
else
  row AC7 "Answer moves focus to the note and posts nothing" \
    "focus on the steer note, no post" "${ANSWER:-no Answer listener}" FAIL
fi
has AC7 "the verbs post the shipped endpoints" "$APP" 'postJSON(`/v1/runs/${encodeURIComponent(runID)}/${action.verb}`, action.body)'
has AC7 "a refusal re-reads the run in place" "$APP" 'async function refreshSelected'
in_body AC7 "the refusion keeps the overlay open" refreshSelected 'if (!$("detail").hidden && selectedRun) await readDetail();'

# ---------------------------------------------------------------------------
section "AC8 — the deep links land the overlay over the Runs list"

has AC8 "a focus path names its tab" "$APP" 'function pathFocusForTab'
has AC8 "the run path carries the tab's word" "$APP" 'function pathForRun'
has AC8 "the boot paints a run path before any read" "$APP" 'function paintBootPath'
has AC8 "an old path is replaced in place" "$APP" 'function redirectTarget'
for R in '"/": ' '/board' '/timeline' '/console' '/route' '/summary' '/triage' '/kanban'; do
  if grep -Fq -- "$R" "$APP"; then
    row AC8 "the old path $R keeps its home" "the redirect table names it" "found" PASS
  else
    row AC8 "the old path $R keeps its home" "the redirect table names it" "absent" FAIL
  fi
done
count_is AC8 "no route paints a second run-detail page" "$APP" 'id="detail"' 0

if [ "$LIVE" != "1" ]; then
  row AC6 "the served decisions read" "200 / 404 as listed" "skipped (CHIEF_RD_LIVE=0)" SKIP
  row AC8 "the served pages" "200 / 404 as listed" "skipped (CHIEF_RD_LIVE=0)" SKIP
elif ! command -v go >/dev/null 2>&1; then
  row AC6 "the served decisions read" "the API answers as listed" "no go toolchain" FAIL
  row AC8 "the served pages" "the page answers as listed" "no go toolchain" FAIL
else
  WORK=$(mktemp -d "${TMPDIR:-/tmp}/chief-run-detail.XXXXXX") \
    || die "cannot create a temp dir under ${TMPDIR:-/tmp}"
  trap 'rm -rf "$WORK"' EXIT INT TERM
  # The record root chiefd reads its decision cards from, and the journal the
  # run lives in. The lane seeds one run with a ticket, so the read answers a
  # real served row and the ledger walk is the shipped one.
  mkdir -p "$WORK/mroot/.claude/autopilot"
  if ! ( cd "$PLANE" && CGO_ENABLED=0 go build -o "$WORK/chiefd" ./cmd/chiefd \
    && CGO_ENABLED=0 go build -o "$WORK/seed" \
      ./cmd/chiefd/web/conformance/stream/live/seed ) >"$WORK/build.log" 2>&1; then
    sed -n '1,20p' "$WORK/build.log" >&2
    row AC8 "chiefd and the seeder build" "both binaries build" "the build failed" FAIL
  else
    SRUN=rd870served
    STICKET=CDT-870DEMO
    SEED="$WORK/seed --db $WORK/journal.db --run $SRUN"
    if ! $SEED --kind run_claimed \
      --payload "{\"owner\":\"node-agent-1\",\"token\":1,\"ticket\":\"$STICKET\",\"workflow\":\"orchestrate\",\"model\":\"sonnet\"}" \
      >"$WORK/seed.log" 2>&1; then
      sed -n '1,6p' "$WORK/seed.log" >&2
      row AC6 "the lane seeds a served run" "the journal holds one run" "the seed failed" FAIL
    elif ! $SEED --kind run_started --payload '{"stall_limit_s":3600}' \
      >>"$WORK/seed.log" 2>&1; then
      sed -n '1,6p' "$WORK/seed.log" >&2
      row AC6 "the lane seeds a served run" "the journal holds one run" "the seed failed" FAIL
    else
      PORT=$((22000 + (RANDOM % 900)))
      DEVTEAM_MROOT="$WORK/mroot" "$WORK/chiefd" -addr "127.0.0.1:$PORT" \
        -db "$WORK/journal.db" >"$WORK/chiefd.log" 2>&1 &
      CHIEFD_PID=$!
      # A bounded start; every wait below carries its own deadline.
      DEADLINE=$((SECONDS + 20))
      READY=0
      while [ "$SECONDS" -lt "$DEADLINE" ]; do
        if curl -fsS -o /dev/null "http://127.0.0.1:$PORT/v1/runs" 2>/dev/null; then READY=1; break; fi
        if ! kill -0 "$CHIEFD_PID" 2>/dev/null; then break; fi
        sleep 0.2
      done
      if [ "$READY" != "1" ]; then
        sed -n '1,10p' "$WORK/chiefd.log" >&2
        row AC8 "chiefd serves on loopback" "the API answers" "chiefd never answered in 20 s" FAIL
        kill "$CHIEFD_PID" 2>/dev/null
      else
        code() { curl -s -o "$WORK/body.out" -w '%{http_code}' "http://127.0.0.1:$PORT$1"; }
        # The seeded run is the board's own row.
        C=$(code /v1/runs)
        if [ "$C" = "200" ] && grep -qF "\"run_id\":\"$SRUN\"" "$WORK/body.out"; then
          row AC6 "the seeded run is served" "200 naming $SRUN" "$C" PASS
        else
          row AC6 "the seeded run is served" "200 naming $SRUN" \
            "$C $(head -c 120 "$WORK/body.out")" FAIL
        fi
        # AC6, no ledger: 200 with the empty list, and the run's own id.
        C=$(code "/v1/runs/$SRUN/decisions")
        if [ "$C" = "200" ] && grep -qF '"decisions":[]' "$WORK/body.out" \
          && grep -qF "\"run_id\":\"$SRUN\"" "$WORK/body.out"; then
          row AC6 "a ticket with no ledger answers 200 with an empty list" \
            '200 with "decisions":[]' "$C" PASS
        else
          row AC6 "a ticket with no ledger answers 200 with an empty list" \
            '200 with "decisions":[]' "$C $(head -c 120 "$WORK/body.out")" FAIL
        fi
        # AC6: the cards come from the ticket's ledger set, filtered to the run,
        # in the walk's order — the children first, then the ticket's own ledger.
        # A corrupt line is skipped, and a card of another run is not served.
        cat > "$WORK/mroot/.claude/autopilot/$STICKET-2.jsonl" <<JSON
{"schema_version":1,"type":"autopilot_decision","ts":"2026-12-18T10:02:00Z","run_id":"$SRUN","workflow":"orchestrate","ticket_id":"$STICKET","gate":"ship-choice","decision":"merge","decided_by":"auto","bump":"patch","confidence":90,"blocking_condition":null,"council_tier":null,"grading_reason":null,"max_loc":null,"rationale":"child ledger card","budget":null,"actor":"orchestrator","advisor":null}
JSON
        cat > "$WORK/mroot/.claude/autopilot/$STICKET.jsonl" <<JSON
{"schema_version":1,"type":"autopilot_decision","ts":"2026-12-18T10:00:00Z","run_id":"$SRUN","workflow":"orchestrate","ticket_id":"$STICKET","gate":"scope-confirm","decision":"proceed","decided_by":"auto","bump":null,"confidence":88,"blocking_condition":null,"council_tier":null,"grading_reason":null,"max_loc":null,"rationale":"one overlay over the list","budget":null,"actor":"orchestrator","advisor":null}
this line is not a card
{"schema_version":1,"type":"autopilot_decision","ts":"2026-12-18T10:01:00Z","run_id":"$SRUN","workflow":"orchestrate","ticket_id":"$STICKET","gate":"plan-approve","decision":"approve","decided_by":"operator","bump":null,"confidence":91,"blocking_condition":"BC1 (terminal autopilot card)","council_tier":null,"grading_reason":null,"max_loc":null,"rationale":"the plan is the overlay","budget":null,"actor":"claude-opus-driver","advisor":null}
{"schema_version":1,"type":"autopilot_decision","ts":"2026-12-18T10:03:00Z","run_id":"rd870other","workflow":"orchestrate","ticket_id":"$STICKET","gate":"other-run-gate","decision":"proceed","decided_by":"auto","bump":null,"confidence":80,"blocking_condition":null,"council_tier":null,"grading_reason":null,"max_loc":null,"rationale":"another run","budget":null,"actor":"orchestrator","advisor":null}
JSON
        C=$(code "/v1/runs/$SRUN/decisions")
        DOC=$(cat "$WORK/body.out")
        NCARD=$(printf '%s' "$DOC" | grep -o '"gate":"' | grep -c '')
        if [ "$C" = "200" ] && [ "$NCARD" = 3 ]; then
          row AC6 "the run's cards are served in ledger order" \
            "3 cards, the corrupt line skipped" "$NCARD" PASS
        else
          row AC6 "the run's cards are served in ledger order" \
            "3 cards, the corrupt line skipped" "$C, $NCARD cards" FAIL
        fi
        if printf '%s' "$DOC" | grep -qF '"gate":"other-run-gate"'; then
          row AC6 "a card of another run is not served" "filtered to the run id" "present" FAIL
        else
          row AC6 "a card of another run is not served" "filtered to the run id" "absent" PASS
        fi
        P1=$(printf '%s' "$DOC" | grep -bo 'ship-choice' | head -1 | cut -d: -f1)
        P2=$(printf '%s' "$DOC" | grep -bo 'scope-confirm' | head -1 | cut -d: -f1)
        if [ -n "$P1" ] && [ -n "$P2" ] && [ "$P1" -lt "$P2" ]; then
          row AC6 "the child ledger reads before the ticket's own ledger" \
            "the child card comes first" "$P1 < $P2" PASS
        else
          row AC6 "the child ledger reads before the ticket's own ledger" \
            "the child card comes first" "${P1:-none} / ${P2:-none}" FAIL
        fi
        # Every SPEC-033 field the tab shows rides the served card.
        MISSING=""
        for F in '"ts":' '"gate":' '"decision":' '"decided_by":' \
                 '"blocking_condition":' '"rationale":' '"actor":'; do
          printf '%s' "$DOC" | grep -qF -- "$F" || MISSING="$MISSING $F"
        done
        equals AC6 "a served card carries the SPEC-033 fields" "" "${MISSING# }"
        if printf '%s' "$DOC" | grep -qF '"decided_by":"operator"' \
          && printf '%s' "$DOC" | grep -qF '"actor":"claude-opus-driver"' \
          && printf '%s' "$DOC" | grep -qF 'BC1 (terminal autopilot card)'; then
          row AC6 "the card's words reach the served document verbatim" \
            "decided_by, actor, blocking condition" "found" PASS
        else
          row AC6 "the card's words reach the served document verbatim" \
            "decided_by, actor, blocking condition" "$(printf '%s' "$DOC" | head -c 120)" FAIL
        fi
        # AC6, typed 4xx: an unknown run answers the API's 404 with its error
        # field — a body a missing route never carries.
        C=$(code "/v1/runs/rd870-never-seen/decisions")
        if [ "$C" = "404" ] && grep -qF '"error"' "$WORK/body.out"; then
          row AC6 "an unknown run answers the typed 404" "404 + an error field" "$C" PASS
        else
          row AC6 "an unknown run answers the typed 404" "404 + an error field" \
            "$C $(head -c 120 "$WORK/body.out")" FAIL
        fi
        # The read is read-only: no POST route, and no journal row written.
        C=$(curl -s -o /dev/null -w '%{http_code}' -X POST \
          "http://127.0.0.1:$PORT/v1/runs/$SRUN/decisions")
        case "$C" in
          404|405) row AC6 "the read answers no POST" "405 or 404" "$C" PASS ;;
          *) row AC6 "the read answers no POST" "405 or 404" "$C" FAIL ;;
        esac
        if command -v sqlite3 >/dev/null 2>&1; then
          ROWS0=$(sqlite3 "$WORK/journal.db" 'select count(*) from events;' 2>/dev/null)
          code "/v1/runs/$SRUN/decisions" >/dev/null
          code "/v1/runs/$SRUN/decisions" >/dev/null
          ROWS1=$(sqlite3 "$WORK/journal.db" 'select count(*) from events;' 2>/dev/null)
          equals AC6 "the read writes no journal row" "$ROWS0" "$ROWS1"
          LED0=$(cat "$WORK/mroot/.claude/autopilot/$STICKET.jsonl" \
            "$WORK/mroot/.claude/autopilot/$STICKET-2.jsonl" | md5sum | awk '{print $1}')
          code "/v1/runs/$SRUN/decisions" >/dev/null
          LED1=$(cat "$WORK/mroot/.claude/autopilot/$STICKET.jsonl" \
            "$WORK/mroot/.claude/autopilot/$STICKET-2.jsonl" | md5sum | awk '{print $1}')
          if [ -n "$LED0" ] && [ "$LED0" = "$LED1" ]; then
            equals AC6 "the read writes no ledger line" "$LED0" "$LED1"
          else
            row AC6 "the read writes no ledger line" "the ledger digest is stable" \
              "${LED0:-none} / ${LED1:-none}" FAIL
          fi
        else
          row AC6 "the read writes no journal row" "the counts are unchanged" \
            "sqlite3 is absent — the Go suite proves it" SKIP
        fi
        # AC8: every run path answers 200 with the page that carries the overlay.
        for P in "/runs/$SRUN" "/runs/$SRUN/output" "/runs/$SRUN/events"; do
          C=$(code "$P")
          if [ "$C" = "200" ] && grep -qF 'aria-label="Run detail"' "$WORK/body.out"; then
            row AC8 "GET $P" "200 with the overlay's markup" "$C" PASS
          else
            row AC8 "GET $P" "200 with the overlay's markup" \
              "$C $(head -c 100 "$WORK/body.out")" FAIL
          fi
        done
        # An unknown run answers 200 with the page: the overlay renders its
        # named "run not found" state (AC5), so the route stays alive.
        C=$(code "/runs/rd870-never-seen")
        if [ "$C" = "200" ] && grep -qF 'id="detail-notfound-pane"' "$WORK/body.out"; then
          row AC8 "GET /runs/{unknown run}" "200 with the not-found pane" "$C" PASS
        else
          row AC8 "GET /runs/{unknown run}" "200 with the not-found pane" "$C" FAIL
        fi
        for P in / /board /timeline /console /route /summary /triage /kanban; do
          C=$(code "$P")
          if [ "$C" = "200" ] && grep -qF 'id="detail"' "$WORK/body.out"; then
            row AC8 "GET $P (the old path)" "200 with the page" "$C" PASS
          else
            row AC8 "GET $P (the old path)" "200 with the page" "$C" FAIL
          fi
        done
        for P in /nope /runs/$SRUN/nope /v1/nothing; do
          C=$(code "$P")
          if [ "$C" = "404" ]; then
            row AC8 "GET $P (outside the table)" "404" "$C" PASS
          else
            row AC8 "GET $P (outside the table)" "404" "$C" FAIL
          fi
        done
        kill "$CHIEFD_PID" 2>/dev/null
        wait "$CHIEFD_PID" 2>/dev/null
      fi
    fi
  fi
fi

# ---------------------------------------------------------------------------
section "AC9 — the output tab's scrollbar paints from the theme tokens"

DECL=$(css_decls "$CSS")
# The overlay's own block, read as the shipped text: the shared css_decls dumps
# one declaration per line and reads no selector list that spans lines, which is
# exactly how the scroll surfaces are written.
SEG=$(awk '/^\/\* --- CDT-870:/{f=1;next} f && /^\/\* CDT-/{exit} f' "$CSS")
SEG_N=$(printf '%s\n' "$SEG" | grep -c '' | tr -d ' ')
if [ "$SEG_N" -gt 20 ]; then
  row AC9 "the overlay's CSS block is present" "the CDT-870 block" "$SEG_N lines" PASS
else
  row AC9 "the overlay's CSS block is present" "the CDT-870 block" "$SEG_N lines" FAIL
fi
seg_line() { # exact-line needle want label
  local got
  got=$(printf '%s\n' "$SEG" | grep -cxF -- "$1")
  if [ "$got" = "$2" ]; then
    row AC9 "$3" "exactly $2 lines" "$got" PASS
  else
    row AC9 "$3" "exactly $2 lines" "$got" FAIL
  fi
}
seg_count() { # needle want label
  local got
  got=$(printf '%s\n' "$SEG" | grep -cF -- "$1")
  if [ "$got" = "$2" ]; then
    row AC9 "$3" "exactly $2 in the block" "$got" PASS
  else
    row AC9 "$3" "exactly $2 in the block" "$got" FAIL
  fi
}
# The two scrollable surfaces (the transcript pane and the tab's scroll
# container) are named together, and every one of the five surfaces carries the
# ink pair in light and in dark.
seg_line '.output,' 1 'the output pane names its scroll surface'
seg_line '.detail-main {' 1 'the tab scroll container names its surface'
seg_count 'scrollbar-color: var(--line2) var(--sunk);' 2 'scrollbar-color is themed light + dark'
seg_count 'scrollbar-width: thin;' 1 'the surfaces set the thin width once'
seg_count '.output::-webkit-scrollbar-track,' 2 'the track is themed light + dark'
seg_count '.output::-webkit-scrollbar-thumb,' 2 'the thumb is themed light + dark'
seg_count '.output::-webkit-scrollbar,' 1 'the scrollbar box is sized'
seg_count '.output::-webkit-scrollbar-corner,' 1 'the corner is themed'
seg_count 'body.dark .output::-webkit-scrollbar-track,' 1 'dark restates the track'
seg_count 'body.dark .output::-webkit-scrollbar-thumb,' 1 'dark restates the thumb'
# No colour literal in the block: the ink is a token in every mode, so no white
# track can ride a dark theme and none of it lives outside the sheet.
LIT=$(printf '%s\n' "$SEG" | grep -oE '#[0-9a-fA-F]{3,8}\b|rgba?\([^)]*\)' | sort -u)
equals AC9 "the scroll rules carry no colour literal" "" "${LIT%$'\n'}"
# Every colour token the block paints is declared in both theme layers. The
# split is per declaration, so a font token on the same line as a colour is no
# part of the colour witness.
SEG_TOKENS=$(printf '%s\n' "$SEG" | tr ';' '\n' | awk '
  tolower($0) ~ /^[ \t]*(color|background|background-color|border(-top|-right|-bottom|-left)?-color|border-color|outline-color|box-shadow|scrollbar-color)[ \t]*:/ {
    while (match($0, /var\(--[a-z0-9-]+\)/)) {
      print substr($0, RSTART + 4, RLENGTH - 5)
      $0 = substr($0, RSTART + RLENGTH)
    }
  }' | sort -u)
LIGHT_DECL=$(printf '%s\n' "$DECL" | awk -F'\t' '$1 == ":root"')
DARK_DECL=$(printf '%s\n' "$DECL" | awk -F'\t' '$1 == "body.dark"')
Missing=""
for TK in $SEG_TOKENS; do
  printf '%s\n' "$LIGHT_DECL" | grep -qF -- "$TK:" || Missing="$Missing light:$TK"
  printf '%s\n' "$DARK_DECL" | grep -qF -- "$TK:" || Missing="$Missing dark:$TK"
done
equals AC9 "both theme layers declare every colour token the block paints" "" "${Missing# }"

# ---------------------------------------------------------------------------
section "AC10 — the chief-linear palette only, colour in status icons, light and dark"

if [ ! -f "$UI_CSS" ]; then
  row AC10 "the chief-linear sheet is read" "docs/mockups/chief-linear/ui.css" \
    "absent: $UI_CSS" FAIL
else
  row AC10 "the chief-linear sheet is read" "the checkout's design sheet" "$UI_CSS" PASS
  # AC10 constrains COLOUR, so the witness reads the declarations of every rule
  # the overlay owns — its scrim, head, tabs, panes, footer, reason line, and the
  # scroll surfaces — in light and in their dark pairs.
  OV_TSV=$(css_decls "$CSS" | awk -F'\t' \
    '$1 ~ /#detail|#run-tab|#verb-reason|\.detail|\.run-tab|\.run-pane|\.verb-reason|\.crumb-page|\.stages|\.decisions|\.stage |\.decision /')
  RULE_N=$(printf '%s\n' "$OV_TSV" | cut -f1 | sort -u | grep -c '' | tr -d ' ')
  DECL_N=$(printf '%s\n' "$OV_TSV" | grep -c '' | tr -d ' ')
  COLOUR_TSV=$(printf '%s\n' "$OV_TSV" | awk -F'\t' \
    'tolower($2) ~ /^[ \t]*(color|background|background-color|border(-top|-right|-bottom|-left)?-color|border-color|outline-color|fill|stroke|box-shadow|text-shadow|caret-color|text-decoration-color|scrollbar-color)[ \t]*:/')
  norm() { tr -d ' \t' | tr 'A-F' 'a-f'; }
  OV_LITS=$(printf '%s\n' "$COLOUR_TSV" \
    | grep -oE '#[0-9a-fA-F]{3,8}\b|rgba?\([^)]*\)' | norm | sort -u)
  SHEET_TOKENS=$(tr '{};' '\n\n\n' < "$UI_CSS" | grep -oE '^[ \t]*--[a-z0-9-]+' | tr -d ' \t' | sort -u)
  SHEET_VALUES=$(tr '{};' '\n\n\n' < "$UI_CSS" | grep -oE -- '--[a-z0-9-]+:[ \t]*[^;}]+' \
    | sed -e 's/^--[^:]*:[ \t]*//' -e 's/[ \t]*$//' | tr 'A-F' 'a-f' | sort -u)
  SHEET_LITS=$(tr '{};' '\n\n\n' < "$UI_CSS" | grep -oE '#[0-9a-fA-F]{3,8}\b|rgba?\([^)]*\)' \
    | norm | sort -u)
  if [ "$RULE_N" -gt 0 ] && [ "$DECL_N" -gt 0 ]; then
    row AC10 "the overlay's rules are in scope" "the overlay's own rules" \
      "$RULE_N rules, $DECL_N declarations" PASS
  else
    row AC10 "the overlay's rules are in scope" "the overlay's own rules" \
      "no rule names the overlay" FAIL
  fi
  equals AC10 "the sheet states the literals the overlay wears" "" \
    "$(printf '%s\n' "$OV_LITS" | while IFS= read -r L; do
        [ -n "$L" ] || continue
        printf '%s\n' "$SHEET_LITS" | grep -qxF -- "$L" || printf ' %s' "$L"
      done | sed 's/^ //')"
  USED=$(printf '%s\n' "$COLOUR_TSV" | grep -oE 'var\(--[a-z0-9-]+\)' \
    | sed -e 's/^var(//' -e 's/)$//' | sort -u)
  USED_N=$(printf '%s\n' "$USED" | grep -c '' | tr -d ' ')
  if [ "$USED_N" -gt 0 ]; then
    row AC10 "the colour witness reads tokens" "tokens read from the overlay" \
      "$USED_N tokens in $DECL_N declarations" PASS
  else
    row AC10 "the colour witness reads tokens" "tokens read from the overlay" \
      "the overlay carries no colour declaration" FAIL
  fi
  NOINK=$(printf '%s\n' "$COLOUR_TSV" \
    | grep -v 'var(--' \
    | grep -vE ':[ \t]*(transparent|inherit|initial|unset|none|currentColor)[ \t]*$' \
    | grep -vE 'rgba?\(' | tr '\n' ' ')
  equals AC10 "every colour ink is a token, a sheet literal, or a keyword" "" "${NOINK% }"
  LIGHT_DECL=$(printf '%s\n' "$DECL" | awk -F'\t' '$1 == ":root"')
  DARK_DECL=$(printf '%s\n' "$DECL" | awk -F'\t' '$1 == "body.dark"')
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
  equals AC10 "every colour token is a chief-linear colour" "" "${Foreign# }"
  equals AC10 "light and dark both define the tokens the overlay wears" "" "${Both# }"
fi
for D in ".detail-scrim" ".detail" ".detail-head" ".run-tabs" ".run-tab" \
         ".run-pane" ".detail-foot" ".verb-reason" ".detail-return"; do
  has AC10 "the overlay defines $D" "$CSS" "$D {"
done
has AC10 "the dark theme restates the scrim" "$CSS" "body.dark .detail-scrim"
has AC10 "the dark theme restates the overlay box" "$CSS" "body.dark .detail {"
has AC10 "the dark theme restates the disabled verb" "$CSS" "body.dark .detail-foot .actions .b:disabled"

# ---------------------------------------------------------------------------
section "AC1 (painted) + AC4/AC5/AC7 (painted) — the five tabs in a real browser"

if [ "$DOM" != "1" ]; then
  row AC4 "the painted tabs" "the overlay on each tab" "skipped (CHIEF_RD_DOM=0)" SKIP
elif [ ! -x "$DOCKER_BIN" ]; then
  row AC4 "the sanctioned renderer" "$DOCKER_BIN runs $IMAGE" "the client is absent" FAIL
elif ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC4 "the sanctioned renderer" "$IMAGE paints the page" "the pinned image is absent" FAIL
elif [ -z "$ROOT" ]; then
  row AC4 "the painted tabs" "the fixed container-I/O folder" "no git checkout" FAIL
else
  IO="$ROOT/.cache/docker-io/test-chief-run-detail"
  mkdir -p "$IO"
  find "$IO" -mindepth 1 -maxdepth 1 -exec rm -rf {} + 2>/dev/null
  # paint <staging-dir> <open+tab query> <outfile> — stage the render side and
  # dump the painted DOM. The overlay rides the page's own open verbs.
  paint() { # tag query outfile
    local sd="$IO/$1"
    if ! bash "$CONF/stage.sh" render Detail "$sd" >"$IO/$1-stage.log" 2>&1; then
      sed -n '1,8p' "$IO/$1-stage.log" >&2
      return 1
    fi
    "$DOCKER_BIN" run --rm --network=none --user "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
      --read-only --tmpfs /tmp -e HOME=/tmp -v "$sd:/work" "$IMAGE" \
      chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
      --allow-file-access-from-files --user-data-dir=/tmp/p --window-size=1440,900 \
      --virtual-time-budget=3000 --enable-logging=stderr \
      --dump-dom "file:///work/index.html?theme=light&open=$2" \
      >"$3" 2>"$3.stderr"
    [ -s "$3" ]
  }
  for T in $TABS; do
    DUMP="$IO/detail-$T.dump"
    if ! paint "d-$T" "run-page&tab=$T" "$DUMP"; then
      sed -n '1,8p' "$DUMP.stderr" >&2
      row AC4 "chromium paints the $T tab" "a DOM dump" "the dump is empty" FAIL
      continue
    fi
    if grep -q "Uncaught" "$DUMP.stderr"; then
      BOOT=$(grep -o 'Uncaught[^"]*' "$DUMP.stderr" | head -1)
      row AC4 "the $T tab boots clean" "no uncaught throw" "$BOOT" FAIL
    else
      row AC4 "the $T tab boots clean" "no uncaught throw" "none" PASS
    fi
    BODY=$(grep -o '<body[^>]*>' "$DUMP" | head -1)
    if printf '%s\n' "$BODY" | grep -qF 'data-run-detail="open"'; then
      row AC1 "the $T tab paints the overlay open" 'data-run-detail="open"' "found" PASS
    else
      row AC1 "the $T tab paints the overlay open" 'data-run-detail="open"' \
        "${BODY:-none}" FAIL
    fi
    if printf '%s\n' "$BODY" | grep -qF 'data-view="runs"'; then
      row AC1 "the $T tab sits over the Runs page" 'data-view="runs"' "found" PASS
    else
      row AC1 "the $T tab sits over the Runs page" 'data-view="runs"' "${BODY:-none}" FAIL
    fi
    if grep -qF 'data-region="runs-list"' "$DUMP"; then
      row AC1 "the $T tab keeps the list behind the scrim" 'the runs list region' "found" PASS
    else
      row AC1 "the $T tab keeps the list behind the scrim" 'the runs list region' "none" FAIL
    fi
    # The strip's aria-selected rides the tab the shot asked for, and exactly one
    # panel is unhidden.
    ON=$(grep -o 'id="run-tab-[a-z]*"[^>]*aria-selected="true"' "$DUMP" | head -1)
    case "$ON" in
      *"run-tab-$T"*) row AC4 "the $T tab is the selected tab" 'aria-selected="true"' "found" PASS ;;
      *) row AC4 "the $T tab is the selected tab" 'aria-selected="true"' "${ON:-none}" FAIL ;;
    esac
    NSEL=$(grep -o 'aria-selected="true"' "$DUMP" | grep -c '')
    if [ "$NSEL" = 1 ]; then
      row AC4 "the $T shot marks one tab selected" "exactly 1" "$NSEL" PASS
    else
      row AC4 "the $T shot marks one tab selected" "exactly 1" "$NSEL" FAIL
    fi
    SHOW=$(grep -o 'id="run-pane-[a-z]*"[^>]*' "$DUMP" | grep -vF 'hidden' | head -1)
    case "$SHOW" in
      *"run-pane-$T"*) row AC5 "the $T panel is the shown panel" "one unhidden panel" "found" PASS ;;
      *) row AC5 "the $T panel is the shown panel" "one unhidden panel" "${SHOW:-none}" FAIL ;;
    esac
    NHID=$(grep -o 'id="run-pane-[a-z]*"[^>]*' "$DUMP" | grep -vF 'hidden' | grep -c '')
    if [ "$NHID" = 1 ]; then
      row AC4 "the $T shot shows one panel at a time" "exactly 1" "$NHID" PASS
    else
      row AC4 "the $T shot shows one panel at a time" "exactly 1" "$NHID" FAIL
    fi
    # The action row is painted in every shot, with all five verbs present.
    NACT=$(grep -o 'id="action-[a-z]*"' "$DUMP" | grep -c '')
    if [ "$NACT" = 5 ]; then
      row AC7 "the $T shot keeps all five verbs in the row" "exactly 5" "$NACT" PASS
    else
      row AC7 "the $T shot keeps all five verbs in the row" "exactly 5" "$NACT" FAIL
    fi
    case "$T" in
      decisions)
        if grep -qF 'this run wrote no decision cards' "$DUMP"; then
          row AC5 "the decisions shot paints its empty reading" "the empty reading" "found" PASS
        else
          row AC5 "the decisions shot paints its empty reading" "the empty reading" "absent" FAIL
        fi ;;
      stages)
        if grep -qF 'names no lifecycle phases' "$DUMP" || grep -qF 'class="stage"' "$DUMP"; then
          row AC5 "the stages shot paints phases or its empty reading" \
            "a stage row or the empty reading" "found" PASS
        else
          row AC5 "the stages shot paints phases or its empty reading" \
            "a stage row or the empty reading" "absent" FAIL
        fi ;;
      journal)
        if grep -qF 'id="detail-events"' "$DUMP"; then
          row AC5 "the journal shot paints the event rows" 'id="detail-events"' "found" PASS
        else
          row AC5 "the journal shot paints the event rows" 'id="detail-events"' "absent" FAIL
        fi ;;
      output)
        if grep -qF 'id="detail-output"' "$DUMP"; then
          row AC5 "the output shot paints the transcript pane" 'id="detail-output"' "found" PASS
        else
          row AC5 "the output shot paints the transcript pane" 'id="detail-output"' "absent" FAIL
        fi ;;
      overview)
        if grep -qF 'id="detail-facts"' "$DUMP" && grep -qF 'id="steer-form"' "$DUMP"; then
          row AC5 "the overview shot paints the facts and the note" \
            "facts + the steer form" "found" PASS
        else
          row AC5 "the overview shot paints the facts and the note" \
            "facts + the steer form" "absent" FAIL
        fi ;;
    esac
  done
  # The disabled-verb state: the running run's row refuses Resume, and the refusal
  # is visible text beside the row (AC7).
  DUMP="$IO/detail-refused.dump"
  if paint "d-refused" "run-page&run=cdt-672-web-ui-v2" "$DUMP"; then
    NDIS=$(grep -o '<button id="action-[a-z]*"[^>]*disabled' "$DUMP" | grep -c '')
    if [ "$NDIS" -ge 1 ]; then
      row AC7 "the running run's row paints a disabled verb" "at least 1" "$NDIS" PASS
    else
      row AC7 "the running run's row paints a disabled verb" "at least 1" "$NDIS" FAIL
    fi
    NONE=$(grep -o '<button id="action-[a-z]*"[^>]*hidden' "$DUMP" | grep -c '')
    if [ "$NONE" = 0 ]; then
      row AC7 "the refused verb stays in the row" "no hidden verb" "$NONE" PASS
    else
      row AC7 "the refused verb stays in the row" "no hidden verb" "$NONE hidden" FAIL
    fi
    RSN=$(grep -o '<p id="verb-reason"[^>]*>[^<]*' "$DUMP" | sed 's/.*>//')
    case "$RSN" in
      *"not valid from"*) row AC7 "the refusal names itself as visible text" \
        "the reason is in the row" "${RSN:0:60}" PASS ;;
      *) row AC7 "the refusal names itself as visible text" \
        "the reason is in the row" "${RSN:-empty}" FAIL ;;
    esac
  else
    sed -n '1,8p' "$DUMP.stderr" >&2
    row AC7 "chromium paints the refused-verb state" "a DOM dump" "the dump is empty" FAIL
  fi
fi

# ---------------------------------------------------------------------------
section "AC1/AC5/AC7 (measured) — the overlay sits inside 1440x900 over the live page"

if [ "$GEOM" != "1" ]; then
  row AC1 "the measured overlay" "the overlay inside 1440x900" "skipped (CHIEF_RD_GEOM=0)" SKIP
elif [ ! -x "$DOCKER_BIN" ] || ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC1 "the measured overlay" "$IMAGE measures the page" "the sanctioned container is absent" FAIL
elif [ -z "$ROOT" ]; then
  row AC1 "the measured overlay" "the fixed container-I/O folder" "no git checkout" FAIL
else
  IO="$ROOT/.cache/docker-io/test-chief-run-detail"
  mkdir -p "$IO"
  GSD="$IO/geom"
  if ! bash "$CONF/stage.sh" render Detail "$GSD" >"$IO/geom-stage.log" 2>&1; then
    sed -n '1,8p' "$IO/geom-stage.log" >&2
    row AC1 "the measured overlay stages" "the page stages" "stage.sh failed" FAIL
  else
    # The lane's staged-only measure snippet. It adds no behaviour the page has
    # to have: it reads boxes and computed styles off the shipped page and writes
    # them into one <pre> the lane reads out of the DOM dump. The checkout is
    # untouched.
    cat > "$GSD/rd-geom.js" <<'SNIP'
(function () {
  "use strict";
  function box(el) {
    if (!el) return null;
    var r = el.getBoundingClientRect();
    var cs = getComputedStyle(el);
    return { x: r.x, y: r.y, w: r.width, h: r.height, fs: cs.fontSize,
      lh: cs.lineHeight, radius: cs.borderRadius, border: cs.borderTopColor,
      bg: cs.backgroundColor, display: cs.display, hidden: !!el.hidden,
      title: el.title || "", disabled: !!el.disabled,
      aria: el.getAttribute("aria-current") || "" };
  }
  function paint() {
    var out = {};
    var probe = document.createElement("div");
    probe.style.cssText = "display:none;border:1px solid var(--line2);background:var(--app)";
    document.body.appendChild(probe);
    var pcs = getComputedStyle(probe);
    out.line2 = pcs.borderTopColor;
    out.app = pcs.backgroundColor;
    probe.remove();
    out.vw = window.innerWidth;
    out.vh = window.innerHeight;
    out.overlay = box(document.getElementById("detail"));
    out.scrim = box(document.getElementById("detail-scrim"));
    out.tabs = box(document.querySelector(".run-tabs"));
    out.foot = box(document.getElementById("detail-foot"));
    out.reason = box(document.getElementById("verb-reason"));
    out.reasonText = document.getElementById("verb-reason").textContent || "";
    out.panel = box(document.getElementById("run-pane-journal"));
    out.field = box(document.getElementById("steer-text"));
    out.ts = box(document.querySelector("#detail-events .ts"));
    out.rail = box(document.querySelector("[data-conf=\"sidebar\"]"));
    out.railRow = box(document.getElementById("nav-runs"));
    out.list = box(document.getElementById("runs-body"));
    out.scrollY = window.scrollY;
    out.verbs = Array.prototype.map.call(
      document.querySelectorAll("#detail-foot .actions .b"), function (b) {
        var r = b.getBoundingClientRect();
        return { id: b.id, w: r.width, h: r.height, disabled: !!b.disabled,
          hidden: !!b.hidden, display: getComputedStyle(b).display,
          title: b.title || "" };
      });
    // The page behind the scrim keeps its own scroll: the overlay is a layer,
    // not a lock, so a scroll on the list is the list's own.
    out.maxScroll = document.documentElement.scrollHeight - window.innerHeight;
    window.scrollTo(0, 240);
    out.scrolled = window.scrollY;
    var pre = document.createElement("pre");
    pre.id = "rd-rows";
    pre.textContent = JSON.stringify(out);
    document.body.appendChild(pre);
  }
  window.addEventListener("load", function () { setTimeout(paint, 1200); });
})();
SNIP
    sed -e 's#</body>#<script src="rd-geom.js"></script></body>#' \
      "$GSD/index.html" > "$GSD/index.html.new" && mv "$GSD/index.html.new" "$GSD/index.html"
    "$DOCKER_BIN" run --rm --network=none --user "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
      --read-only --tmpfs /tmp -e HOME=/tmp -v "$GSD:/work" "$IMAGE" \
      chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
      --allow-file-access-from-files --user-data-dir=/tmp/p --window-size=1440,900 \
      --virtual-time-budget=3000 --dump-dom \
      "file:///work/index.html?theme=light&open=run-page&tab=journal" \
      >"$IO/geom.dump" 2>"$IO/geom.dump.stderr"
    DOC=$(sed -n 's/.*<pre id="rd-rows">\([^<]*\)<\/pre>.*/\1/p' "$IO/geom.dump" | head -1)
    if [ -z "$DOC" ]; then
      sed -n '1,8p' "$IO/geom.dump.stderr" >&2
      row AC1 "the measured overlay" "the snippet reports its boxes" "no reading in the dump" FAIL
    else
      gq() { printf '%s' "$DOC" | jq -r "$1" 2>/dev/null; }
      # inside <key> <label> — the key's box sits whole in the shot's viewport.
      # The label is read into a local first: the box words land in the positional
      # parameters and would otherwise replace it.
      inside() { # key label
        local key label r
        key=$1; label=$2
        r=$(gq "[.$key.x, .$key.y, .$key.w, .$key.h] | @tsv")
        case "$r" in
          null*|"") row AC1 "$label" "the box is measured" "no box for $key" FAIL; return ;;
        esac
        # shellcheck disable=SC2086
        set -- $r
        if awk -v x="$1" -v y="$2" -v w="$3" -v h="$4" -v vw="$VW" -v vh="$VH" 'BEGIN {
            exit !(x >= -0.5 && y >= -0.5 && x + w <= vw + 0.5 && y + h <= vh + 0.5 &&
                   w > 0 && h > 0) }'; then
          row AC1 "$label" "inside the viewport, no clip" "x=$1 y=$2 w=$3 h=$4" PASS
        else
          row AC1 "$label" "inside the viewport, no clip" "x=$1 y=$2 w=$3 h=$4" FAIL
        fi
      }
      VW=$(gq .vw); VH=$(gq .vh)
      inside overlay "$VW x $VH: the overlay panel"
      inside tabs "the tab strip"
      inside foot "the action row"
      inside panel "the shown tab panel"
      inside field "the steer field"
      # The overlay is a full-width sheet, capped by the artboard's own box.
      OW=$(gq .overlay.w)
      MAXW=$(awk -v vw="$VW" 'BEGIN { m = vw - 32; print (m < 900 ? m : 900) }')
      if awk -v w="$OW" -v m="$MAXW" 'BEGIN { exit !(w > 600 && w <= m + 0.5) }'; then
        row AC1 "the overlay is the full-width sheet" "600 < w <= $MAXW" "w=$OW" PASS
      else
        row AC1 "the overlay is the full-width sheet" "600 < w <= $MAXW" "w=$OW" FAIL
      fi
      # The scrim dims the whole viewport, so the page reads as behind.
      SW=$(gq .scrim.w); SH=$(gq .scrim.h)
      if awk -v w="$SW" -v h="$SH" -v vw="$VW" -v vh="$VH" 'BEGIN {
          exit !(w >= vw - 20 && h >= vh - 0.5) }'; then
        row AC1 "the scrim covers the page's whole box" \
          "the window, its scrollbar column aside" "${SW}x${SH} in ${VW}x${VH}" PASS
      else
        row AC1 "the scrim covers the page's whole box" \
          "the window, its scrollbar column aside" "${SW}x${SH} in ${VW}x${VH}" FAIL
      fi
      # The page behind stays painted, and the Runs rail row stays the current
      # page (AC1) — the overlay rides the page, it never replaces it.
      LW=$(gq .list.w); LH=$(gq .list.h)
      if awk -v w="$LW" -v h="$LH" 'BEGIN { exit !(w > 0 && h > 0) }'; then
        row AC1 "the runs list stays painted behind the scrim" "the list has a box" \
          "${LW}x${LH}" PASS
      else
        row AC1 "the runs list stays painted behind the scrim" "the list has a box" \
          "${LW}x${LH}" FAIL
      fi
      CUR=$(gq .railRow.aria)
      if [ "$CUR" = "page" ]; then
        row AC1 "the Runs rail row keeps aria-current" 'aria-current="page"' "$CUR" PASS
      else
        row AC1 "the Runs rail row keeps aria-current" 'aria-current="page"' \
          "${CUR:-absent}" FAIL
      fi
      # The list keeps its own scroll: with the overlay up, the page scrolls.
      SY=$(gq .scrolled); MS=$(gq .maxScroll)
      if awk -v s="$SY" -v m="$MS" 'BEGIN {
          want = (m < 240 ? m : 240); exit !(m > 0 && s >= want - 1) }'; then
        row AC1 "the page behind keeps its scroll" \
          "the window scrolls with the overlay up" "scrollY=$SY of $MS" PASS
      else
        row AC1 "the page behind keeps its scroll" \
          "the window scrolls with the overlay up" "scrollY=$SY, max $MS" FAIL
      fi
      # The two geometry laws the run-detail screen carried into the conformance
      # lane ride the overlay now: the 64 px clock cell never wraps, and the steer
      # field wears the system's 13px type.
      TW=$(gq .ts.w); TH=$(gq .ts.lh)
      if awk -v w="$TW" -v h="$(gq .ts.h)" -v l="$TH" 'BEGIN {
          d = w - 64; if (d < 0) d = -d;
          exit !(w > 0 && d <= 1 && l !~ /nan/ && h <= l * 1.6) }'; then
        row AC5 "the journal clock cell is the 64 px column, one line" \
          "64 px wide, one line tall" "w=$TW h=$(gq .ts.h) line=$TH" PASS
      else
        row AC5 "the journal clock cell is the 64 px column, one line" \
          "64 px wide, one line tall" "w=${TW:-absent} line=${TH:-}" FAIL
      fi
      FFS=$(gq .field.fs); FLH=$(gq .field.lh); FR=$(gq .field.radius)
      FBD=$(gq .field.border); FBG=$(gq .field.bg)
      if [ "$FFS" = "13px" ] \
        && awk -v l="$FLH" 'BEGIN { d = (l + 0) - 18.2; if (d < 0) d = -d; exit !(d <= 0.6) }' \
        && [ "$FR" = "6px" ] && [ "$FBD" = "$(gq .line2)" ] && [ "$FBG" = "$(gq .app)" ]; then
        row AC5 "the steer field wears the system's 13px type" \
          "13px / 1.4, the 6px radius, the line2 border, the app fill" \
          "fs=$FFS lh=$FLH radius=$FR" PASS
      else
        row AC5 "the steer field wears the system's 13px type" \
          "13px / 1.4, the 6px radius, the line2 border, the app fill" \
          "fs=$FFS lh=$FLH radius=$FR border=$FBD bg=$FBG" FAIL
      fi
      # AC7 measured: every verb is painted (visible), a refused one is painted
      # disabled, and its title carries the reason.
      NV=$(printf '%s' "$DOC" | jq -r '.verbs | length')
      NPAINT=$(printf '%s' "$DOC" | jq -r '[.verbs[] | select(.w > 0 and .h > 0
        and .hidden == false and .display != "none")] | length')
      if [ "$NV" = 5 ] && [ "$NPAINT" = 5 ]; then
        row AC7 "every verb is painted in the row" "5 visible boxes" "$NPAINT/$NV" PASS
      else
        row AC7 "every verb is painted in the row" "5 visible boxes" "$NPAINT/$NV" FAIL
      fi
      NDIS=$(printf '%s' "$DOC" | jq -r '[.verbs[] | select(.disabled == true)] | length')
      NTIT=$(printf '%s' "$DOC" | jq -r '[.verbs[] | select(.disabled == true
        and (.title | length) > 0)] | length')
      if [ "$NDIS" -ge 1 ] && [ "$NDIS" = "$NTIT" ]; then
        row AC7 "a refused verb is painted disabled with its title" \
          "every disabled verb names a reason" "$NTIT/$NDIS" PASS
      else
        row AC7 "a refused verb is painted disabled with its title" \
          "every disabled verb names a reason" "$NTIT/$NDIS" FAIL
      fi
      RSN=$(gq .reasonText)
      if [ -n "$RSN" ] && [ "${#RSN}" -gt 4 ]; then
        row AC7 "the refusal reads as visible text in the row" \
          "the reason line carries words" "${RSN:0:60}" PASS
      else
        row AC7 "the refusal reads as visible text in the row" \
          "the reason line carries words" "${RSN:-empty}" FAIL
      fi
    fi
  fi
fi

# ---------------------------------------------------------------------------
section "AC11 — 12 renders: five tabs and a disabled-verb state, light and dark"

if [ "$RENDERS" != "1" ]; then
  row AC11 "the render set" "12 PNGs at 1440x900" "skipped (CHIEF_RD_RENDERS=0)" SKIP
elif [ ! -x "$DOCKER_BIN" ]; then
  row AC11 "the sanctioned renderer" "$DOCKER_BIN runs $IMAGE" "the client is absent" FAIL
elif ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC11 "the sanctioned renderer" "$IMAGE runs chromium" "the pinned image is absent" FAIL
elif [ -z "$ROOT" ]; then
  row AC11 "the render lane needs the repo" "the fixed container-I/O folder" "no git checkout" FAIL
else
  IO="$ROOT/.cache/docker-io/test-chief-run-detail"
  if ! mkdir -p "$IO" "$RENDER_DIR"; then
    row AC11 "the render lane writes" "$RENDER_DIR is writable" "cannot create it" FAIL
  else
    find "$RENDER_DIR" -maxdepth 1 -name 'rd-*.png' -exec rm -f {} + 2>/dev/null
    printf 'rendering into %s (bytes only: file, size, IHDR, md5sum)\n' "$RENDER_DIR"
    # STATE:QUERY — the five tabs through the page's own tab verb, plus the
    # running run's row, whose Resume is refused (the disabled-verb state).
    for SPEC in "overview:run-page&tab=overview" "output:run-page&tab=output" \
                "stages:run-page&tab=stages" "journal:run-page&tab=journal" \
                "decisions:run-page&tab=decisions" \
                "refused:run-page&run=cdt-672-web-ui-v2&tab=overview"; do
      TAG=${SPEC%%:*}; Q=$(printf '%s' "${SPEC#*:}")
      SD="$IO/shot-$TAG"
      if ! bash "$CONF/stage.sh" render Detail "$SD" >"$IO/shot-$TAG.log" 2>&1; then
        sed -n '1,10p' "$IO/shot-$TAG.log" >&2
        row AC11 "stage the $TAG shot" "the page stages" "stage.sh failed" FAIL
        continue
      fi
      for TH in light dark; do
        CAP="$SD/Detail-$TH-cap.png"
        PNG="$RENDER_DIR/rd-$TAG-$TH.png"
        if ! run_shot "$SD" Detail "$TH" "$Q" "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
          && grep -q "Permission denied" "$IO/Detail-$TH.log" 2>/dev/null; then
          # A rootless daemon maps the host uid to a subuid, which the capture
          # mount denies. Inside such a container, root is the daemon's owner.
          run_shot "$SD" Detail "$TH" "$Q" "0:0"
        fi
        if [ -s "$CAP" ]; then
          if bash "$CROP" "$CAP" "$PNG" 1440 900 >"$IO/crop-$TAG-$TH.log" 2>&1; then
            KIND=$(file -b "$PNG")
            SIZE=$(wc -c <"$PNG" | tr -d ' ')
            DIM=$(ihdr "$PNG")
            case "$KIND" in *PNG*) PNGOK=1 ;; *) PNGOK=0 ;; esac
            if [ "$DIM" = "1440x900" ] && [ "$PNGOK" = "1" ] && [ "$SIZE" -gt 20000 ]; then
              row AC11 "$TAG ($TH)" "PNG 1440x900, bytes" "$DIM, $SIZE B" PASS
            else
              row AC11 "$TAG ($TH)" "PNG 1440x900, bytes" "$KIND $DIM, $SIZE B" FAIL
            fi
          else
            sed -n '1,6p' "$IO/crop-$TAG-$TH.log" >&2
            row AC11 "$TAG ($TH)" "the crop to 1440x900" "crop-shot.sh failed" FAIL
          fi
        else
          sed -n '1,8p' "$IO/Detail-$TH.log" >&2
          row AC11 "$TAG ($TH)" "chromium writes a capture" "chromium wrote none" FAIL
        fi
      done
    done
    for TAG in overview output stages journal decisions refused; do
      L="$RENDER_DIR/rd-$TAG-light.png"
      D="$RENDER_DIR/rd-$TAG-dark.png"
      if [ -f "$L" ] && [ -f "$D" ]; then
        ML=$(md5 "$L"); MD=$(md5 "$D")
        if [ "$ML" != "$MD" ]; then
          row AC11 "$TAG light differs from dark" "two distinct paints" \
            "${ML:0:8}/${MD:0:8}" PASS
        else
          row AC11 "$TAG light differs from dark" "two distinct paints" "identical md5" FAIL
        fi
      else
        row AC11 "$TAG light differs from dark" "two distinct paints" "a PNG is missing" FAIL
      fi
    done
    NPNG=$(find "$RENDER_DIR" -maxdepth 1 -name 'rd-*.png' | grep -c '')
    if [ "$NPNG" = 12 ]; then
      row AC11 "the render set is complete" "12 PNGs" "$NPNG" PASS
    else
      row AC11 "the render set is complete" "12 PNGs" "$NPNG" FAIL
    fi
    if git -C "$ROOT" status --porcelain | grep -qE '\.png$'; then
      row AC11 "no PNG lands in the repo" "the render dir only" "a PNG is in git status" FAIL
    else
      row AC11 "no PNG lands in the repo" "the render dir only" "$RENDER_DIR" PASS
    fi
  fi
fi

printf '\n== %s: %d PASS, %d FAIL\n' "CDT-870 run-detail lane" "$PASS" "$FAILS"
exit "$([ "$FAILS" -eq 0 ] && echo 0 || echo 1)"
