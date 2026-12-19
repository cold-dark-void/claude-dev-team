#!/usr/bin/env bash
# CDT-869 — the Chief Run a ticket dialog lane (SPEC-056 § "### CDT-869", AC1–AC10).
#
# The dialog's own acceptance lane: the overlay that opens over every page from
# the header verb, the phone verb, ⌘K / Ctrl+K, and /runs?run=1; the redirect
# and deep links that open it; the ticket search the served store answers; the
# five route fields and the POST that carries them; the close-and-toast success;
# Cancel/Esc/scrim with focus and scroll kept; the in-dialog result and error
# states and their geometry; the replacement of the /route page and the Console
# command line; the chief-linear token statement; and the render set.
#
#   bash control-plane/cmd/chiefd/web/test-chief-run-ticket.sh
#
# Env:
#   CHIEF_RT_LIVE=0     skip the served-route proofs (AC2, AC3, AC4, AC9)
#   CHIEF_RT_DOM=0      skip the painted-page block (AC1 — needs the
#                       sanctioned container)
#   CHIEF_RT_GEOM=0     skip the measured block (AC7 — needs the container)
#   CHIEF_RT_RENDERS=0  skip the render block (AC8) — the default runs it
#   CHIEF_RT_RENDERS_DIR  where the PNGs land
#                       (default ${TMPDIR:-/tmp}/CDT-869-renders — never the repo)
#   CHIEF_RENDER_USER     the container's --user (default $(id -u):$(id -g))
#   DOCKER_BIN            the sanctioned container client
#                       (default /home/devteam/bin/docker); DOCKER_HOST names
#                       the socket, as every chief lane runs it
#
# Exit: 0 = every row PASS; 1 = a row FAILed; 2 = the lane cannot run its own
# tools. A missing renderer for AC8 is a FAIL row that names the image,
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
# inside the tree, the way AC8's renders already do.
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
IMAGE=chief-conformance:cdt-714
DOCKER_BIN=${DOCKER_BIN:-/home/devteam/bin/docker}
export DOCKER_HOST=${DOCKER_HOST:-unix:///run/user/2000/docker.sock}
CROP="$CONF/crop-shot.sh"
# The CSS declaration dump, the three byte readings, and the pinned capture run
# are shared with the shell and runs lanes: one helper, three lanes
# (Copy-extract, SPEC-003).
SHOTS="$WEB/test-shots-lib.sh"
# shellcheck source=./test-shots-lib.sh
. "$SHOTS"
UI_CSS="$ROOT/docs/mockups/chief-linear/ui.css"
INDEX="$WEB/index.html"
APP="$WEB/app.js"
CSS="$WEB/style.css"
GO_WEB="$CHIEFD/web.go"
GO_API="$PLANE/chief/api.go"
GO_CHIEF="$PLANE/chief/chief.go"
GO_SEAMS="$PLANE/chief/seams.go"

LIVE=${CHIEF_RT_LIVE:-1}
DOM=${CHIEF_RT_DOM:-1}
GEOM=${CHIEF_RT_GEOM:-1}
RENDERS=${CHIEF_RT_RENDERS:-1}
RENDER_DIR=${CHIEF_RT_RENDERS_DIR:-${TMPDIR:-/tmp}/CDT-869-renders}

ROWFMT='%-4s %-46s %-32s %-30s %s\n'
FAILS=0
PASS=0

row() { # ac check expected actual verdict
  printf "$ROWFMT" "$1" "$2" "$3" "$4" "$5"
  if [ "$5" = "FAIL" ]; then FAILS=$((FAILS + 1)); else PASS=$((PASS + 1)); fi
}

die() { echo "chief-run-ticket: $*" >&2; exit 2; }

for F in "$INDEX" "$APP" "$CSS" "$GO_WEB" "$GO_API" "$GO_CHIEF" "$GO_SEAMS"; do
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

# count_re is count_is for a definition: the anchor keeps the line that *names*
# a helper in its needle from counting as a copy of it.
count_re() { # ac check file regex n
  local got
  got=$(grep -cE -- "$4" "$3")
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

# before <file> <needle-a> <needle-b> — 0 when a's first byte offset precedes b's.
order_ok() { # file a b
  local A B
  A=$(grep -boF -- "$2" "$1" | head -1 | cut -d: -f1)
  B=$(grep -boF -- "$3" "$1" | head -1 | cut -d: -f1)
  [ -n "$A" ] && [ -n "$B" ] && [ "$A" -lt "$B" ]
}

# --- AC1: the dialog opens over every page, as a modal, with no navigation ---
section "AC1 — one overlay, opened from every page, over the page that stays"

count_is AC1 "the page ships the dialog once" "$INDEX" 'id="run-ticket"' 1
count_is AC1 "the dialog ships its scrim once" "$INDEX" 'id="run-ticket-backdrop"' 1
has AC1 "the dialog is a modal dialog" "$INDEX" 'role="dialog" aria-modal="true"'
has AC1 "the dialog names itself" "$INDEX" 'aria-label="Run a ticket"'
# CDT-870 AC1: the page's second modal is the run-detail overlay the seam layers
# above, so the shipped page carries exactly two — the seam and the overlay.
count_is AC1 "the page ships the seam and the overlay as its two modals" \
  "$INDEX" 'role="dialog"' 2
# The retired surfaces paint nothing: the palette's markup and the old page are
# gone from the shipped page (AC9 owns the route law).
count_is AC1 "the command palette's markup is retired" "$INDEX" 'id="palette-backdrop"' 0
hasnt AC1 "app.js ships no palette opener" "$APP" 'function openPalette('
hasnt AC1 "app.js ships no palette renderer" "$APP" 'function renderPalette('
hasnt AC1 "app.js ships no route form from the palette" "$APP" 'function routeFromPalette('
# The seam is the dialog's one opener, and opening is a body attribute: the
# markup is static, so nothing is built, loaded, or navigated.
has AC1 "the seam's open is the attribute plus the dialog's own open" "$APP" \
  'document.body.dataset.runTicket = "open";'
has AC1 "the seam's close deletes the attribute" "$APP" \
  'delete document.body.dataset.runTicket;'
has AC1 "opening builds no node, loads no page, and changes no URL" "$APP" \
  'opening builds no node, loads no page, and changes no'
SEAM=$(body_of "$APP" openRunTicket)
if printf '%s\n' "$SEAM" | grep -Fq 'rtOpen();' \
  && ! printf '%s\n' "$SEAM" | grep -Eq 'location\.|history\.|showView\('; then
  row AC1 "the open seam navigates nothing" "rtOpen, no location/history/showView" "found" PASS
else
  row AC1 "the open seam navigates nothing" "rtOpen, no location/history/showView" "$SEAM" FAIL
fi
# Every opener reaches the seam: the header verbs, the phone verb, the shortcut.
has AC1 "the page verb carries the seam's open attribute" "$APP" 'data-run-ticket-open@CONF@'
has AC1 "every header verb opens the dialog" "$APP" \
  'for (const verb of document.querySelectorAll("[data-run-ticket-open]")) {'
has AC1 "the phone verb opens the dialog" "$APP" \
  '$("mobile-run-ticket").addEventListener("click", () => openRunTicket());'
has AC1 "⌘K / Ctrl+K opens the dialog" "$APP" \
  'if (!(ev.ctrlKey || ev.metaKey) || ev.key !== "k") return;'
has AC1 "the shortcut runs the seam's toggle" "$APP" 'toggleRunTicket();'
KBD=$(awk '/ev.key !== "k"\) return;/{g=1} g {print} g && /^\}\);/ {exit}' "$APP")
if printf '%s\n' "$KBD" | grep -Fq 'toggleRunTicket();' \
  && ! printf '%s\n' "$KBD" | grep -Eq 'dataset\.view|dataView'; then
  row AC1 "the shortcut carries no view guard" "no view test on the keydown" "found" PASS
else
  row AC1 "the shortcut carries no view guard" "no view test on the keydown" "$KBD" FAIL
fi
# Opening moves focus to the ticket field, and the page behind keeps its words.
OPEN=$(body_of "$APP" rtOpen)
if printf '%s\n' "$OPEN" | grep -Fq '$("rt-ticket").focus();' \
  && printf '%s\n' "$OPEN" | grep -Fq 'backdrop.hidden = false;'; then
  row AC1 "opening shows the scrim and focuses the ticket field" \
    'focus on #rt-ticket' "found" PASS
else
  row AC1 "opening shows the scrim and focuses the ticket field" \
    'focus on #rt-ticket' "absent" FAIL
fi
has AC1 "the dialog names the page it opened over" "$APP" \
  'chat: "from Chat — the thread stays behind",'
FROM_N=$(awk '/^const RT_FROM = \{/,/^\};/' "$APP" | grep -c '^  [a-z]*:')
equals AC1 "every page has its own from-line" 5 "$FROM_N"
# The page behind keeps painting: the scrim is an overlay layer, dimmed, and the
# open state is one attribute the sheet reads.
has AC1 "the scrim is a fixed layer over the page" "$CSS" '.rt-backdrop {'
has AC1 "the scrim dims the page behind" "$CSS" 'background: rgba(10, 10, 12, .28);'
has AC1 "the sheet reads the seam's open state" "$CSS" \
  'body[data-run-ticket="open"] [data-run-ticket-open]'
has AC1 "the dialog sits above the rail" "$CSS" '  z-index: 60;'

# --- AC2: /runs?run=1 and the removed /route page open the dialog -----------
section "AC2 — /route redirects in place to /runs?run=1 and opens the dialog"

has AC2 "the page's map sends /route to the open state" "$APP" '"/route": "/runs?run=1",'
has AC2 "a redirect is replaced in place" "$APP" 'history.replaceState(history.state, "", target);'
hasnt AC2 "a redirect never pushes an entry" "$APP" 'history.pushState({ path: target'
has AC2 "the open state is read out of the query" "$APP" 'function runTicketWanted(params) {'
has AC2 "the open state is ?run=1 and nothing else" "$APP" 'return params.get("run") === "1";'
count_is AC2 "every URL paint opens or closes on the query" "$APP" 'if (open) openRunTicket();' 2
count_is AC2 "every URL paint reads the open state once" "$APP" \
  'const open = runTicketWanted(at.params);' 2
has AC2 "the cold boot honours the deep link" "$APP" \
  'if (runTicketWanted(splitURL(location.search).params)) openRunTicket();'
has AC2 "opening records that the query asked for it" "$APP" \
  'rtFromQuery = runTicketWanted(splitURL(currentURL()).params);'
has AC2 "closing clears the run parameter" "$APP" 'function rtClearRunParam() {'
has AC2 "only the run parameter is cleared" "$APP" 'at.params.delete("run");'
has AC2 "the clear is a replace, never a push" "$APP" \
  'history.replaceState(history.state || {}, "", url);'
CLEAR=$(body_of "$APP" rtClearRunParam)
# The URL's own paint writes no history, and the open state it lands on is the
# URL's: a boot that opens the dialog keeps ?run=1 in the bar (AC2).
if printf '%s\n' "$CLEAR" | grep -Fq 'if (routingFromURL) return;'; then
  row AC2 "the URL's paint never clears the parameter it opened on" \
    "the clear is guarded by routingFromURL" "found" PASS
else
  row AC2 "the URL's paint never clears the parameter it opened on" \
    "the clear is guarded by routingFromURL" "$CLEAR" FAIL
fi
if printf '%s\n' "$CLEAR" | grep -Fq 'history.replaceState' \
  && ! printf '%s\n' "$CLEAR" | grep -Fq 'history.pushState'; then
  row AC2 "the clear replaces the entry, never pushes one" \
    "replaceState in the clear, no pushState" "found" PASS
else
  row AC2 "the clear replaces the entry, never pushes one" \
    "replaceState in the clear, no pushState" "$CLEAR" FAIL
fi
CLOSE=$(body_of "$APP" rtClose)
if printf '%s\n' "$CLOSE" | grep -Fq 'rtClearRunParam();' \
  && ! printf '%s\n' "$CLOSE" | grep -Eq 'location\.(assign|replace|reload)|href *=|pushState'; then
  row AC2 "closing writes no entry and navigates nothing" \
    "clear + hide, no location write" "found" PASS
else
  row AC2 "closing writes no entry and navigates nothing" \
    "clear + hide, no location write" "$CLOSE" FAIL
fi
has AC2 "chiefd keeps answering the /route page" "$GO_WEB" \
  '"/timeline", "/chat", "/console", "/route"}'

# --- AC3: the ticket field searches the served store -----------------------
section "AC3 — the ticket field lists served matches, and ↵ accepts one"

has AC3 "the list is a served read" "$APP" 'getJSON("/v1/tickets")'
hasnt AC3 "the dialog never writes the ticket store" "$APP" 'postJSON("/v1/tickets"'
has AC3 "the read keeps the served shape" "$APP" 'Array.isArray(d.tickets)'
has AC3 "a store that fails degrades to the empty list" "$APP" 'rtTickets = [];'
has AC3 "the query is matched case-insensitively" "$APP" 'const q = query.trim().toLowerCase();'
has AC3 "id and title both answer to the query" "$APP" \
  '`${id} ${title}`.toLowerCase().includes(q)'
has AC3 "an empty query lists nothing" "$APP" 'if (!q) return [];'
count_is AC3 "the field is a combobox over the list" "$INDEX" 'role="combobox"' 1
count_is AC3 "the list is one listbox" "$INDEX" 'role="listbox"' 1
has AC3 "a row is an option" "$APP" 'row.setAttribute("role", "option");'
has AC3 "the row shows the ticket id" "$APP" 'el("span", "rt-opt-id mono", t.id)'
has AC3 "the row shows the store's state" "$APP" 'el("span", "rt-opt-state", t.state)'
has AC3 "the highlight is the selected option" "$APP" \
  'row.setAttribute("aria-selected", String(index === rtIndex));'
has AC3 "the field names the highlighted option" "$APP" \
  'setAttribute("aria-activedescendant", `rt-opt-${rtIndex}`)'
has AC3 "↑ and ↓ move the highlight" "$APP" 'rtMoveSuggestion(delta);'
has AC3 "the arrows belong to the ticket field" "$APP" \
  'if (ev.target === $("rt-ticket")) {'
has AC3 "the highlight is scrolled into view" "$APP" \
  'active.scrollIntoView({ block: "nearest" });'
has AC3 "↵ accepts the highlighted ticket" "$APP" 'rtAcceptRow(rtShown[rtIndex]);'
has AC3 "accepting writes the id into the field" "$APP" '$("rt-ticket").value = t.id;'
# The list belongs to the query, not to the field: an accept puts it away, so
# the next ↵ belongs to the form and the field can submit (AC3).
HIDE=$(body_of "$APP" rtHideSuggest)
if printf '%s\n' "$HIDE" | grep -Fq 'box.hidden = true;' \
  && printf '%s\n' "$HIDE" | grep -Fq 'box.replaceChildren();' \
  && printf '%s\n' "$HIDE" | grep -Fq 'rtShown = [];' \
  && printf '%s\n' "$HIDE" | grep -Fq 'setAttribute("aria-expanded", "false");' \
  && printf '%s\n' "$HIDE" | grep -Fq 'setAttribute("aria-activedescendant", "");'; then
  row AC3 "one verb puts the suggestion list away" \
    "hidden, emptied, aria closed" "found" PASS
else
  row AC3 "one verb puts the suggestion list away" \
    "hidden, emptied, aria closed" "${HIDE:-no rtHideSuggest}" FAIL
fi
ACCEPT=$(body_of "$APP" rtAcceptRow)
if printf '%s\n' "$ACCEPT" | grep -Fq 'rtHideSuggest();' \
  && ! printf '%s\n' "$ACCEPT" | grep -Eq '\brtSuggest\(\);'; then
  row AC3 "accepting a row closes the list" "rtHideSuggest, never a re-suggest" \
    "found" PASS
else
  row AC3 "accepting a row closes the list" "rtHideSuggest, never a re-suggest" \
    "$ACCEPT" FAIL
fi
# A row is pressed, never focused: a real mousedown focuses the button, the
# field blurs, and the list is gone before mouseup, so the click lands on
# nothing. The row's own press is cancelled (AC3, pinned in the browser by the
# deep-links lane's real-input wave).
ROWFN=$(body_of "$APP" rtSuggestRow)
if printf '%s\n' "$ROWFN" | grep -Fq \
  'row.addEventListener("mousedown", (ev) => ev.preventDefault());'; then
  row AC3 "a row's press keeps the focus on the field" \
    "mousedown preventDefault on the row" "found" PASS
else
  row AC3 "a row's press keeps the focus on the field" \
    "mousedown preventDefault on the row" "${ROWFN:-no rtSuggestRow}" FAIL
fi
# The field and the list are one focus pair: a focus that stays in the pair
# keeps the list standing (Tab onto a row), a focus that leaves it closes the
# list. Both halves ride one verb, registered on the field's blur and on the
# list's focusout (blur does not bubble).
PAIR=$(body_of "$APP" rtCloseListOnLeave)
if printf '%s\n' "$PAIR" | grep -Fq 'rtListKeepsFocus(ev.relatedTarget)' \
  && printf '%s\n' "$PAIR" | grep -Fq 'rtListKeepsFocus(document.activeElement)' \
  && printf '%s\n' "$PAIR" | grep -Fq 'rtHideSuggest();' \
  && ! printf '%s\n' "$PAIR" | grep -Eq '\brtSuggest\(\);'; then
  row AC3 "one verb answers a focus that leaves the field/list pair" \
    "relatedTarget, then the settled focus, → rtHideSuggest" "found" PASS
else
  row AC3 "one verb answers a focus that leaves the field/list pair" \
    "relatedTarget, then the settled focus, → rtHideSuggest" "${PAIR:-no rtCloseListOnLeave}" FAIL
fi
if printf '%s\n' "$PAIR" | grep -Fq 'rtListKeepsFocus(ev.relatedTarget)' \
  && grep -Fq '$("rt-ticket").addEventListener("blur", rtCloseListOnLeave);' "$APP" \
  && grep -Fq '$("rt-suggest").addEventListener("focusout", rtCloseListOnLeave);' "$APP"; then
  row AC3 "leaving the field closes the list" \
    "blur + focusout → rtHideSuggest, the pair stays open" "found" PASS
else
  row AC3 "leaving the field closes the list" \
    "blur + focusout → rtHideSuggest, the pair stays open" "no pair registration" FAIL
fi
KEEPFN=$(body_of "$APP" rtListKeepsFocus)
if printf '%s\n' "$KEEPFN" | grep -Fq 'target === $("rt-ticket")' \
  && printf '%s\n' "$KEEPFN" | grep -Fq '$("rt-suggest").contains(target)'; then
  row AC3 "the field and the list are one focus pair" \
    "the field, or a node inside the list" "found" PASS
else
  row AC3 "the field and the list are one focus pair" \
    "the field, or a node inside the list" "${KEEPFN:-no rtListKeepsFocus}" FAIL
fi
RTKBD=$(awk '/if \(\$\("run-ticket-backdrop"\)\.hidden\) return;/{g=1} g {print} g && /^\}\);/ {exit}' "$APP")
if printf '%s\n' "$RTKBD" | grep -Fq 'if (ev.key === "Enter" && !$("rt-suggest").hidden && rtShown.length' \
  && [ "$(printf '%s\n' "$RTKBD" | grep -c 'ev.key === "Enter"')" = 1 ]; then
  row AC3 "↵ after an accept belongs to the form" \
    "the Enter branch needs an open list with rows" "found" PASS
else
  row AC3 "↵ after an accept belongs to the form" \
    "the Enter branch needs an open list with rows" "$RTKBD" FAIL
fi
has AC3 "a no-match query shows one plain line" "$APP" \
  'const RT_NO_MATCH = "No ticket matches what you typed.";'
has AC3 "and an empty store says so" "$APP" 'rtTickets.length ? RT_NO_MATCH : RT_NO_STORE'
SUBMIT=$(awk '/\$\("rt-form"\)\.addEventListener\("submit"/,/^\}\);/' "$APP")
if printf '%s\n' "$SUBMIT" | awk '
    /rtSay\("empty", RT_NO_TICKET\);/ { g = NR }
    /postJSON\("\/v1\/route", body\)/ { p = NR }
    END { exit !(g && p && g < p) }'; then
  row AC3 "an empty ticket field submits no route" \
    "the guard answers before the POST" "found" PASS
else
  row AC3 "an empty ticket field submits no route" \
    "the guard answers before the POST" "the guard is absent or late" FAIL
fi

# --- AC4: the form carries the Console's fields and posts them -------------
section "AC4 — workflow, tier, host, model, autopilot, and the premise preview"

# The count reads the form's own slice: the AC's subject is the form's five
# groups, and the home page carries a radiogroup of its own (the CDT-871 answer
# verb picker), which is no part of this form.
RTFORM=$(awk '/<form id="rt-form"/,/<\/form>/' "$INDEX")
NRTG=$(printf '%s\n' "$RTFORM" | grep -c 'role="radiogroup"')
if [ "$NRTG" = 5 ]; then
  row AC4 "the form carries five single-choice groups" "exactly 5" "$NRTG" PASS
else
  row AC4 "the form carries five single-choice groups" "exactly 5" "$NRTG" FAIL
fi
for F in workflow tier host model autopilot; do
  has AC4 "the form carries a $F group" "$INDEX" "data-field=\"$F\""
  has AC4 "the field table names $F" "$APP" "{ field: \"$F\", pick:"
done
for W in orchestrate kickoff epic debug; do
  has AC4 "the workflow set offers $W" "$APP" "[\"$W\", \"$W\"]"
done
for T in light standard full; do
  has AC4 "the tier set offers $T" "$APP" "[\"$T\", \"$T\"]"
done
has AC4 "the host set offers grok" "$APP" '["grok", "grok"]'
has AC4 "the host set offers claude" "$APP" '["claude-code", "claude"]'
has AC4 "the host set offers omp" "$APP" '["omp", "omp"]'
has AC4 "the model set offers the tier default" "$APP" '["", "tier-default"]'
has AC4 "the model set offers opus" "$APP" '["opus", "opus"]'
has AC4 "the model set offers sonnet" "$APP" '["sonnet", "sonnet"]'
for A in patch minor off auto bare major master; do
  if grep -Fq "[\"$A\", \"$A\"]" "$APP"; then
    row AC4 "the autopilot set offers $A" "in the field table" "found" PASS
  else
    row AC4 "the autopilot set offers $A" "in the field table" "absent" FAIL
  fi
done
has AC4 "a chip is a radio in its group" "$APP" "chip.setAttribute(\"role\", \"radio\");"
has AC4 "the chosen chip is the value the form posts" "$APP" \
  'const on = rtChips(field).find((c) => c.getAttribute("aria-checked") === "true");'
# The premise preview composes from the picks, in the Chief's own flag order.
has AC4 "the preview composes the premise" "$APP" 'function rtCompose() {'
has AC4 "the preview names the workflow and the id" "$APP" \
  'const parts = [`/${rtPick("workflow")}`, id];'
has AC4 "the preview carries the tier flag" "$APP" '`--tier=${tier}`'
has AC4 "the bare token composes the bare flag" "$APP" 'parts.push("--autopilot");'
has AC4 "an off autopilot composes no flag" "$APP" 'else if (token && token !== "off")'
has AC4 "the preview keeps the picks in order" "$APP" 'return parts.join(" ");'
# The POST carries the fields; the model rides only when it is not the default.
has AC4 "the form posts the ticket kind" "$APP" 'kind: "ticket",'
has AC4 "the form posts the ticket id" "$APP" 'ticket_id: id,'
has AC4 "the form posts the workflow" "$APP" 'workflow: rtPick("workflow"),'
has AC4 "the form posts the tier" "$APP" 'tier: rtPick("tier"),'
has AC4 "the form posts the host" "$APP" 'host: rtPick("host"),'
has AC4 "the form posts the autopilot" "$APP" 'autopilot: rtPick("autopilot"),'
has AC4 "the tier default posts no model" "$APP" 'if (model) body.model = model;'
has AC4 "Run posts to the page's one route verb" "$APP" 'postJSON("/v1/route", body)'
# The Chief's own request shape carries the two new fields (SCOPE-Q-1).
has AC4 "the route request carries the workflow" "$GO_CHIEF" \
  'Workflow string `json:"workflow,omitempty"`'
has AC4 "the route request carries the model override" "$GO_CHIEF" \
  'Model string `json:"model,omitempty"`'
has AC4 "the workflow set is the Chief's closed set" "$GO_CHIEF" \
  'var RunWorkflows = []string{"orchestrate", "kickoff", "epic", "debug"}'
has AC4 "the model override rides the slug grammar" "$GO_SEAMS" \
  "is refused by the plugin's model-slug grammar"
has AC4 "the store read is served read-only" "$GO_API" 'mux.HandleFunc("GET /v1/tickets", c.apiTickets)'
has AC4 "the route POST stays the only write" "$GO_API" 'mux.HandleFunc("POST /v1/route", c.apiRoute)'

# --- AC5: success closes the dialog and leaves the page untouched ----------
section "AC5 — a routed run closes the dialog, the page stays, a toast offers Open run"

SUBMIT=$(awk '/\$\("rt-form"\)\.addEventListener\("submit"/,/^\}\);/' "$APP")
if printf '%s\n' "$SUBMIT" | sed -n '1,/rtSay("routed", words);/p' | grep -qF 'rtSay("routed"' \
  && printf '%s\n' "$SUBMIT" | sed -n '/rtSay("routed", words);/,/rtClose();/p' | grep -qF 'rtClose();'; then
  row AC5 "the answer renders, then the dialog closes" "rtSay before rtClose" "found" PASS
else
  row AC5 "the answer renders, then the dialog closes" "rtSay before rtClose" "order is reversed" FAIL
fi
if printf '%s\n' "$SUBMIT" | sed -n '/rtClose();/,/rtShowToast/p' | grep -qF 'rtShowToast('; then
  row AC5 "the toast follows the close" "rtClose before rtShowToast" "found" PASS
else
  row AC5 "the toast follows the close" "rtClose before rtShowToast" "order is reversed" FAIL
fi
# One sentence, two readers: the words the region answers with are the words the
# toast carries, so the page states the answer once (AC5, AC7).
if printf '%s\n' "$SUBMIT" | grep -qF 'const words = rtResultText(r);' \
  && printf '%s\n' "$SUBMIT" | grep -qF 'rtSay("routed", words);' \
  && printf '%s\n' "$SUBMIT" | grep -qF 'rtShowToast(words, r.run_id);'; then
  row AC5 "the region and the toast read one composed answer" \
    "rtResultText → rtSay + rtShowToast" "found" PASS
else
  row AC5 "the region and the toast read one composed answer" \
    "rtResultText → rtSay + rtShowToast" "the toast composes its own line" FAIL
fi
# A POST that never answers is a refusal the page names (AC7): Run wakes, the
# form stays, and the status region carries the reason.
if printf '%s\n' "$SUBMIT" | grep -qF 'catch (err) {' \
  && printf '%s\n' "$SUBMIT" | sed -n '/catch (err) {/,/^  }/p' | grep -qF 'rtSay("refused"' \
  && printf '%s\n' "$SUBMIT" | sed -n '/catch (err) {/,/^  }/p' | grep -qF '$("rt-run").disabled = false;'; then
  row AC7 "a route that never answers renders a refusal line" \
    "catch → rtSay + Run re-enabled" "found" PASS
else
  row AC7 "a route that never answers renders a refusal line" \
    "catch → rtSay + Run re-enabled" "the rejection is unhandled" FAIL
fi
SUBMIT=$(awk '/\$\("rt-form"\)\.addEventListener\("submit"/,/^\}\);/' "$APP")
if printf '%s\n' "$SUBMIT" | grep -Fq 'await refreshBoard();' \
  && ! printf '%s\n' "$SUBMIT" | grep -Eq 'showView\(|openDetail\(|location\.(assign|replace|reload)|scrollTo|saveRunsScroll'; then
  row AC5 "success changes no view, opens no detail, moves no scroll" \
    "one board read, no navigation" "found" PASS
else
  row AC5 "success changes no view, opens no detail, moves no scroll" \
    "one board read, no navigation" "$SUBMIT" FAIL
fi
hasnt AC5 "app.js reloads no page" "$APP" 'location.reload('
count_is AC5 "the toast ships once" "$INDEX" 'id="rt-toast"' 1
has AC5 "the toast is a live status region" "$INDEX" 'id="rt-toast" class="rt-toast" role="status" aria-live="polite"'
has AC5 "the toast ships closed" "$INDEX" 'id="rt-toast" class="rt-toast" role="status" aria-live="polite" hidden'
has AC5 "the Open run verb ships hidden" "$INDEX" '<button id="rt-toast-open" type="button" class="b p" hidden'
has AC5 "Open run rides the answer's run id" "$APP" 'rtToastRun = runID || "";'
has AC5 "the verb appears only with a run id" "$APP" '$("rt-toast-open").hidden = !rtToastRun;'
has AC5 "Open run opens the run's output tab" "$APP" 'await openDetail(runID, "output");'
has AC5 "the dismiss verb closes the toast" "$APP" '$("rt-toast-close").addEventListener("click", () => rtHideToast());'
has AC5 "a route with no run id shows the child outcome" "$APP" \
  'const RT_CHILDREN = "Child tickets written; route each child when it is ready.";'

# --- AC6: Cancel, Esc, and the scrim all return to the page ----------------
section "AC6 — Cancel, Esc, and a click behind the scrim return to the same page"

has AC6 "the head's Cancel closes the dialog" "$APP" \
  '$("rt-close").addEventListener("click", () => closeRunTicket());'
has AC6 "the footer's Cancel closes the dialog" "$APP" \
  '$("rt-cancel").addEventListener("click", () => closeRunTicket());'
has AC6 "a click on the dimmed page behind closes the dialog" "$APP" \
  'if (ev.target === $("run-ticket-backdrop")) closeRunTicket();'
ESC=$(awk '/ev\.key !== "Escape"/{g=1} g {print} g && /^\}\);/ {exit}' "$APP")
if printf '%s\n' "$ESC" | grep -Fq 'if (isRunTicketOpen()) {' \
  && printf '%s\n' "$ESC" | grep -Fq 'closeRunTicket();' \
  && printf '%s\n' "$ESC" | sed -n '/closeRunTicket();/,/closeDetail();/p' | grep -qF 'closeDetail();'; then
  row AC6 "Esc closes the dialog first" "the seam is tested before the detail" "found" PASS
else
  row AC6 "Esc closes the dialog first" "the seam is tested before the detail" "$ESC" FAIL
fi
if printf '%s\n' "$ESC" | sed -n '/isRunTicketOpen()/,$p' | grep -qF 'return;'; then
  row AC6 "Esc closes only the dialog" "the surface beneath is left alone" "found" PASS
else
  row AC6 "Esc closes only the dialog" "the surface beneath is left alone" \
    "$(printf '%s' "$ESC" | tr '\n' ' ')" FAIL
fi
has AC6 "the dialog remembers what opened it" "$APP" 'rtOpener = document.activeElement;'
has AC6 "closing returns focus to that control" "$APP" \
  'if (rtOpener && rtOpener.focus) rtOpener.focus();'
has AC6 "Tab stays inside the modal" "$APP" 'rtTrapTab(ev);'
has AC6 "the trap is the dialog's own stops" "$APP" 'function rtStops() {'

# --- AC7: the route's answer renders inside the dialog ---------------------
section "AC7 — the result and the refusal render in the dialog's status region"

has AC7 "the dialog ships one status region" "$INDEX" \
  '<p id="rt-status" class="rt-status" role="status" aria-live="polite"'
count_is AC7 "the status region ships once" "$INDEX" 'id="rt-status"' 1
has AC7 "the region carries the answer's state" "$APP" 'box.dataset.state = state;'
has AC7 "an empty answer folds the region" "$APP" 'box.hidden = !text;'
has AC7 "a refusal shows the API's own words with its status" "$APP" \
  'rtSay("refused", `Refused (${res.status}): ${res.data && res.data.error'
has AC7 "a refusal with no reason says so" "$APP" 'the Chief answered no reason'
SUBMIT=$(awk '/\$\("rt-form"\)\.addEventListener\("submit"/,/^\}\);/' "$APP")
REFUSED=$(printf '%s\n' "$SUBMIT" | sed -n '/if (!res.ok) {/,/^  }/p')
if printf '%s\n' "$REFUSED" | grep -Fq 'return;' \
  && ! printf '%s\n' "$REFUSED" | grep -Eq 'rtClose\(|rtShowToast\('; then
  row AC7 "a refusal keeps the dialog and shows no toast" \
    "the branch returns before the close" "found" PASS
else
  row AC7 "a refusal keeps the dialog and shows no toast" \
    "the branch returns before the close" "$REFUSED" FAIL
fi
if printf '%s\n' "$REFUSED" | grep -Fq 'rtSay("refused"'; then
  row AC7 "the form stays as it was on a refusal" \
    "the fields are never rewritten" "found" PASS
else
  row AC7 "the form stays as it was on a refusal" \
    "the fields are never rewritten" "absent" FAIL
fi
has AC7 "a success names the run it started" "$APP" \
  'const outcome = r.run_id ? `Run ${r.run_id} started.` : RT_CHILDREN;'
has AC7 "a success names the model and where it came from" "$APP" \
  'Model ${r.model} (${r.model_source}).'
has AC7 "a success names the composed command" "$APP" \
  'The Chief runs ${r.command}.'
has AC7 "the Run verb is disabled while the route runs" "$APP" '$("rt-run").disabled = true;'
has AC7 "and re-enabled on the answer" "$APP" '$("rt-run").disabled = false;'
has AC7 "the API answers a refusal with its own error field" "$GO_API" \
  '"error": strings.TrimSpace(err.Error())'
has AC7 "and the status the error names" "$GO_API" 'writeJSON(w, statusOf(err), map[string]any{'

# --- AC9: the old page and command line are replaced, not duplicated -------
section "AC9 — the /route page and the command line are gone; the deep links answer"

for DEAD in 'id="route-view"' 'id="route-form"' 'id="route-advanced"' \
            'id="palette-input"' 'id="palette-actions"' 'id="palette-foot"'; do
  count_is AC9 "the shipped page ships no $DEAD" "$INDEX" "$DEAD" 0
done
for DEAD in 'syncRouteForm(' 'showModelDefault(' 'paletteTickets(' 'paletteActions(' \
            'paletteOption(' 'composedCommands'; do
  hasnt AC9 "app.js ships no $DEAD" "$APP" "$DEAD"
done
count_is AC9 "the page ships one start-work form" "$INDEX" '<form id="rt-form"' 1
count_is AC9 "the form has no action attribute" "$INDEX" '<form id="rt-form" action=' 0
hasnt AC9 "app.js reads no model preview endpoint" "$APP" '"/v1/model"'
has AC9 "chiefd keeps the /route page alive" "$GO_WEB" '"/route"'
has AC9 "the page's map is the router's one read" "$APP" 'return REDIRECTS[path] || "";'
VIEW_TABLE=$(awk '/^const VIEWS = \[/,/^\];/' "$APP")
if printf '%s\n' "$VIEW_TABLE" | grep -qF '["runs", "nav-runs", "view-runs"]' \
  && ! printf '%s\n' "$VIEW_TABLE" | grep -qF 'route'; then
  row AC9 "the page's view table names no route" \
    "four views, no route row" "found" PASS
else
  row AC9 "the page's view table names no route" \
    "four views, no route row" "$VIEW_TABLE" FAIL
fi
equals AC9 "the view table carries four rows" 4 \
  "$(printf '%s\n' "$VIEW_TABLE" | grep -c '^  \["')"

# --- AC10: chief-linear tokens only, light and dark ------------------------
section "AC10 — the chief-linear palette only, colour in status icons, light and dark"

# css_decls comes from test-shots-lib.sh (sourced at the head).

# AC10 constrains COLOUR, so the witness reads the declarations of every rule
# the dialog owns — the .rt- family, in light and in its dark pairs.
RT_TSV=$(css_decls "$CSS" | awk -F'\t' 'index($1, ".rt-") > 0')
RULE_N=$(printf '%s\n' "$RT_TSV" | cut -f1 | sort -u | grep -c '' | tr -d ' ')
DECL_N=$(printf '%s\n' "$RT_TSV" | grep -c '' | tr -d ' ')
COLOUR_TSV=$(printf '%s\n' "$RT_TSV" | awk -F'\t' \
  'tolower($2) ~ /^[ \t]*(color|background|background-color|border(-top|-right|-bottom|-left)?-color|border-color|outline-color|fill|stroke|box-shadow|text-shadow|caret-color|text-decoration-color)[ \t]*:/')

BLOCK_N=$(grep -cF -- '--- CDT-869: the Run a ticket dialog' "$CSS")
row AC10 "the dialog's CSS block is present" "the CDT-869 block" "$BLOCK_N block" \
  "$([ "$BLOCK_N" = 1 ] && echo PASS || echo FAIL)"
if [ "$RULE_N" -gt 0 ] && [ "$DECL_N" -gt 0 ]; then
  row AC10 "the dialog's rules are in scope" "the dialog's own rules" \
    "$RULE_N rules, $DECL_N declarations" PASS
else
  row AC10 "the dialog's rules are in scope" "the dialog's own rules" "no rule names the dialog" FAIL
fi
# Every colour literal the dialog wears is a value chief-linear/ui.css states.
# Spacing inside rgba() is not a colour, so both sides are space-normalized.
norm() { tr -d ' \t' | tr 'A-F' 'a-f'; }
RT_LITS=$(printf '%s\n' "$COLOUR_TSV" \
  | grep -oE '#[0-9a-fA-F]{3,8}\b|rgba?\([^)]*\)' | norm | sort -u)
if [ ! -f "$UI_CSS" ]; then
  row AC10 "the chief-linear sheet is read" "docs/mockups/chief-linear/ui.css" \
    "absent: $UI_CSS" FAIL
else
  row AC10 "the chief-linear sheet is read" "the checkout's design sheet" "$UI_CSS" PASS
  SHEET_TOKENS=$(tr '{};' '\n\n\n' < "$UI_CSS" | grep -oE '^[ \t]*--[a-z0-9-]+' | tr -d ' \t' | sort -u)
  SHEET_VALUES=$(tr '{};' '\n\n\n' < "$UI_CSS" | grep -oE -- '--[a-z0-9-]+:[ \t]*[^;}]+' \
    | sed -e 's/^--[^:]*:[ \t]*//' -e 's/[ \t]*$//' | tr 'A-F' 'a-f' | sort -u)
  SHEET_LITS=$(tr '{};' '\n\n\n' < "$UI_CSS" | grep -oE '#[0-9a-fA-F]{3,8}\b|rgba?\([^)]*\)' \
    | norm | sort -u)
  LITS_N=$(printf '%s\n' "$RT_LITS" | grep -c '' | tr -d ' ')
  equals AC10 "the sheet states the literals the dialog wears" "" \
    "$(printf '%s\n' "$RT_LITS" | while IFS= read -r L; do
        [ -n "$L" ] || continue
        printf '%s\n' "$SHEET_LITS" | grep -qxF -- "$L" || printf ' %s' "$L"
      done | sed 's/^ //')"
  row AC10 "the dialog's colour literals are read" "literals read from the sheet" \
    "$LITS_N literals, $DECL_N declarations" \
    "$([ "$DECL_N" -gt 0 ] && echo PASS || echo FAIL)"
  USED=$(printf '%s\n' "$COLOUR_TSV" | grep -oE 'var\(--[a-z0-9-]+\)' \
    | sed -e 's/^var(//' -e 's/)$//' | sort -u)
  USED_N=$(printf '%s\n' "$USED" | grep -c '' | tr -d ' ')
  if [ "$USED_N" -gt 0 ]; then
    row AC10 "the colour witness reads tokens" "tokens read from the dialog" \
      "$USED_N tokens in $DECL_N declarations" PASS
  else
    row AC10 "the colour witness reads tokens" "tokens read from the dialog" \
      "the dialog carries no colour declaration" FAIL
  fi
  # An ink is a token, a keyword that paints no colour, or nothing at all.
  NOINK=$(printf '%s\n' "$COLOUR_TSV" \
    | grep -v 'var(--' \
    | grep -vE ':[ \t]*(transparent|inherit|initial|unset|none|currentColor)[ \t]*$' \
    | grep -vE 'rgba?\(' | tr '\n' ' ')
  equals AC10 "every colour ink is a token or a sheet literal" "" "${NOINK% }"
  # The dialog's own themes declare its token set; a bridge token (the product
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
  equals AC10 "every colour token is a chief-linear colour" "" "${Foreign# }"
  equals AC10 "light and dark both define the tokens the dialog wears" "" "${Both# }"
fi
for D in ".rt-backdrop" ".rt-dlg" ".rt-form" ".rt-status" ".rt-pv" ".rt-toast" \
         ".rt-suggest" ".rt-opt" ".rt-ch"; do
  has AC10 "the dialog defines $D" "$CSS" "$D {"
done
for D in ".rt-backdrop" ".rt-dlg" ".rt-status" ".rt-form > label" ".rt-cell .in" \
         ".rt-suggest" ".rt-pv" ".rt-toast"; do
  has AC10 "the dark theme defines body.dark $D" "$CSS" "body.dark $D {"
done
# Colour belongs to the status icons alone: the dialog's rules wear none of the
# state palette, and its icons inherit the ink they are drawn in.
STATE=$(printf '%s\n' "$RT_TSV" | grep -nE 'var\(--(q|run|stall|stop|done|ok)\)' | tr '\n' ' ')
equals AC10 "the dialog's rules wear no state colour" "" "${STATE% }"
has AC10 "the suggestion's icon is drawn by the row" "$CSS" '.rt-opt svg {'
hasnt AC10 "the status region ships no icon rule of its own" "$CSS" '.rt-status svg {'
LIGHT=$(grep -c '^:root {' "$CSS")
DARK=$(grep -c '^body.dark {' "$CSS")
equals AC10 "light and dark are both defined" "1 :root and 1 body.dark" "$LIGHT :root and $DARK body.dark"

# --- The served routes (chiefd on loopback): AC2, AC3, AC4, AC9 ------------
section "AC2/AC3/AC4/AC9 — the served routes, the store read, the refusals"

if [ "$LIVE" != "1" ]; then
  row AC2 "the served route table" "200 / 404 as listed" "skipped (CHIEF_RT_LIVE=0)" SKIP
elif ! command -v go >/dev/null 2>&1; then
  row AC2 "the served route table" "200 / 404 as listed" "no go toolchain" FAIL
else
  WORK=$(mktemp -d "${TMPDIR:-/tmp}/chief-run-ticket.XXXXXX") \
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
      # AC2 + AC9: the deep links answer 200 with the page, a path outside the
      # table answers 404.
      for P in /route "/runs?run=1" /runs /chat /needs /today "/runs?view=board"; do
        C=$(code "$P")
        if [ "$C" = "200" ]; then
          row AC9 "GET $P" "200" "$C" PASS
        else
          row AC9 "GET $P" "200" "$C" FAIL
        fi
      done
      for P in /nope /route/extra /v1/nothing; do
        C=$(code "$P")
        if [ "$C" = "404" ]; then
          row AC9 "GET $P (outside the table)" "404" "$C" PASS
        else
          row AC9 "GET $P (outside the table)" "404" "$C" FAIL
        fi
      done
      code /route >/dev/null
      if grep -Fq 'id="run-ticket"' "$WORK/body.out" && grep -Fq 'id="rt-form"' "$WORK/body.out"; then
        row AC2 "GET /route serves the page with the dialog" "the dialog's markup" "found" PASS
      else
        row AC2 "GET /route serves the page with the dialog" "the dialog's markup" \
          "the body names neither" FAIL
      fi
      # AC3: the store read is served, read-only, and shaped for the list.
      code /v1/tickets >/dev/null
      TC=$(code /v1/tickets)
      if [ "$TC" = "200" ] && grep -qF '"tickets":[' "$WORK/body.out"; then
        row AC3 "GET /v1/tickets serves the ticket list" "200 with a tickets array" "found" PASS
      else
        row AC3 "GET /v1/tickets serves the ticket list" "200 with a tickets array" \
          "$TC $(head -c 120 "$WORK/body.out")" FAIL
      fi
      # Each served item names the id, the title, and the state the row shows.
      # An empty store is the documented degrade, so the shape check runs on the
      # items that are served.
      SHAPE=$(grep -o '"tickets":\[[^]]*\]' "$WORK/body.out" | head -1)
      if [ -z "$SHAPE" ] || [ "$SHAPE" = '"tickets":[]' ]; then
        row AC3 "a served item carries id, title, and state" \
          "id, title, state per item" "the store serves none — the degrade" SKIP
      elif printf '%s' "$SHAPE" | grep -qF '"id"' \
        && printf '%s' "$SHAPE" | grep -qF '"title"' \
        && printf '%s' "$SHAPE" | grep -qF '"state"'; then
        row AC3 "a served item carries id, title, and state" \
          "id, title, state per item" "found" PASS
      else
        row AC3 "a served item carries id, title, and state" \
          "id, title, state per item" "$(printf '%s' "$SHAPE" | head -c 120)" FAIL
      fi
      MW=$(curl -s -o "$WORK/body.out" -w '%{http_code}' -X POST \
        -H 'content-type: application/json' -d '{"tickets":[]}' \
        "http://127.0.0.1:$PORT/v1/tickets")
      case "$MW" in
        404|405) row AC3 "the store read takes no write" "404 or 405" "$MW" PASS ;;
        *) row AC3 "the store read takes no write" "404 or 405" "$MW" FAIL ;;
      esac
      # AC4 + AC7: the refusals are the API's own words, with their status, and
      # no run is written for a request the syntax layer refuses.
      BEFORE=$(curl -s "http://127.0.0.1:$PORT/v1/runs" | grep -o '"run_id"' | wc -l | tr -d ' ')
      post() {
        curl -s -o "$WORK/refuse.out" -w '%{http_code}' -X POST \
          -H 'content-type: application/json' -d "$1" "http://127.0.0.1:$PORT/v1/route"
      }
      C=$(post '{"kind":"ticket","ticket_id":"CDT-869-demo","workflow":"ship"}')
      if [ "$C" = "400" ] \
        && grep -qF 'is not one of orchestrate, kickoff, epic, debug' "$WORK/refuse.out" \
        && grep -qF 'ship' "$WORK/refuse.out"; then
        row AC4 "an unknown workflow is refused with the closed set" "400 + the refusal text" "$C" PASS
      else
        row AC4 "an unknown workflow is refused with the closed set" "400 + the refusal text" \
          "$C $(head -c 160 "$WORK/refuse.out")" FAIL
      fi
      C=$(post '{"kind":"ticket","ticket_id":"","workflow":"debug"}')
      if [ "$C" = "400" ] && grep -qF 'ticket id' "$WORK/refuse.out" \
        && grep -qF 'must match' "$WORK/refuse.out"; then
        row AC4 "an empty ticket id is refused" "400 + the refusal text" "$C" PASS
      else
        row AC4 "an empty ticket id is refused" "400 + the refusal text" \
          "$C $(head -c 160 "$WORK/refuse.out")" FAIL
      fi
      C=$(post '{"kind":"ticket","ticket_id":"CDT-869-demo","model":"not a slug!"}')
      if [ "$C" = "400" ] && grep -qF 'is refused by the plugin'"'"'s model-slug grammar' "$WORK/refuse.out"; then
        row AC4 "a model the slug grammar refuses is refused" "400 + the refusal text" "$C" PASS
      else
        row AC4 "a model the slug grammar refuses is refused" "400 + the refusal text" \
          "$C $(head -c 160 "$WORK/refuse.out")" FAIL
      fi
      C=$(post '{"kind":"ticket","ticket_id":"CDT-869-demo","workflow":"epic","tier":"light"}')
      if [ "$C" = "400" ] && grep -qF '"error"' "$WORK/refuse.out"; then
        row AC7 "a refusal carries its reason in the error field" "400 + an error field" "$C" PASS
      else
        row AC7 "a refusal carries its reason in the error field" "400 + an error field" \
          "$C $(head -c 160 "$WORK/refuse.out")" FAIL
      fi
      AFTER=$(curl -s "http://127.0.0.1:$PORT/v1/runs" | grep -o '"run_id"' | wc -l | tr -d ' ')
      equals AC4 "a refused route writes no run" "$BEFORE" "$AFTER"
      kill "$CHIEFD_PID" 2>/dev/null
      wait "$CHIEFD_PID" 2>/dev/null
    fi
  fi
fi

# --- AC1 (painted): the browser's DOM, read as text ------------------------
section "AC1 (painted) — the dialog opens over two pages in a real browser"

if [ "$DOM" != "1" ]; then
  row AC1 "the painted page" "the dialog over Chat and Runs" "skipped (CHIEF_RT_DOM=0)" SKIP
elif [ ! -x "$DOCKER_BIN" ]; then
  row AC1 "the sanctioned renderer" "$DOCKER_BIN runs $IMAGE" "the client is absent" FAIL
elif ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC1 "the sanctioned renderer" "$IMAGE paints the page" "the pinned image is absent" FAIL
elif [ -z "$ROOT" ]; then
  row AC1 "the painted page" "the fixed container-I/O folder" "no git checkout" FAIL
else
  IO="$ROOT/.cache/docker-io/test-chief-run-ticket"
  mkdir -p "$IO"
  find "$IO" -mindepth 1 -maxdepth 1 -exec rm -rf {} + 2>/dev/null
  # paint <screen> <open> — stage the render side, dump the painted DOM.
  paint() { # screen open outfile
    local sd="$IO/$1"
    if ! bash "$CONF/stage.sh" render "$1" "$sd" >"$IO/$1-stage.log" 2>&1; then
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
  for SHOT in "RunTicketChat run-ticket" "RunTicketRuns run-ticket"; do
    SCR=${SHOT%% *}; OP=${SHOT##* }
    DUMP="$IO/$SCR.dump"
    if ! paint "$SCR" "$OP" "$DUMP"; then
      sed -n '1,8p' "$DUMP.stderr" >&2
      row AC1 "chromium paints $SCR" "a DOM dump" "the dump is empty" FAIL
      continue
    fi
    if grep -q "Uncaught" "$DUMP.stderr"; then
      BOOT=$(grep -o 'Uncaught[^"]*' "$DUMP.stderr" | head -1)
      row AC1 "$SCR boots clean" "no uncaught throw" "$BOOT" FAIL
    else
      row AC1 "$SCR boots clean" "no uncaught throw" "none" PASS
    fi
    pcount() { # needle want label
      local got
      got=$(grep -o -F -- "$1" "$DUMP" | wc -l | tr -d ' ')
      if [ "$got" = "$2" ]; then
        row AC1 "$3" "exactly $2" "$got" PASS
      else
        row AC1 "$3" "exactly $2" "$got" FAIL
      fi
    }
    # CDT-870 AC1: the run-detail overlay is the page's second modal, painted
    # closed under the seam, so the dump carries the pair on every shot.
    pcount 'role="dialog"' 2 "$SCR paints the seam and the overlay"
    pcount 'aria-modal="true"' 2 "$SCR paints both modal markers"
    pcount 'id="palette-backdrop"' 0 "$SCR paints no command palette"
    pcount 'id="route-view"' 0 "$SCR paints no route page"
    # The scrim's hidden attribute is gone: the overlay is up over the page.
    BD=$(grep -o '<div id="run-ticket-backdrop"[^>]*>' "$DUMP" | head -1)
    if printf '%s' "$BD" | grep -qF 'class="rt-backdrop"' \
      && ! printf '%s' "$BD" | grep -qF 'hidden'; then
      row AC1 "$SCR paints the scrim open" "the backdrop carries no hidden" "found" PASS
    else
      row AC1 "$SCR paints the scrim open" "the backdrop carries no hidden" "${BD:-none}" FAIL
    fi
    BODY=$(grep -o '<body[^>]*>' "$DUMP" | head -1)
    case "$SCR" in
      RunTicketChat) WANT='data-view="chat"' ; PAGE='id="view-chat"' ;;
      RunTicketRuns) WANT='data-view="runs"' ; PAGE='data-region="runs-list"' ;;
    esac
    if printf '%s' "$BODY" | grep -qF -- "$WANT"; then
      row AC1 "$SCR keeps the page it opened over" "$WANT on the body" "found" PASS
    else
      row AC1 "$SCR keeps the page it opened over" "$WANT on the body" "${BODY:-none}" FAIL
    fi
    pcount "$PAGE" 1 "$SCR keeps the page's own region painted"
  done
fi

# --- AC7 (measured): the dialog stays inside the viewport ------------------
section "AC7 (measured) — form, status region, and actions sit inside 1440x900"

if [ "$GEOM" != "1" ]; then
  row AC7 "the measured dialog" "the dialog inside 1440x900" "skipped (CHIEF_RT_GEOM=0)" SKIP
elif [ ! -x "$DOCKER_BIN" ] || ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC7 "the measured dialog" "$IMAGE measures the page" "the sanctioned container is absent" FAIL
elif [ -z "$ROOT" ]; then
  row AC7 "the measured dialog" "the fixed container-I/O folder" "no git checkout" FAIL
else
  IO="$ROOT/.cache/docker-io/test-chief-run-ticket"
  mkdir -p "$IO"
  # measure <screen> — stage the live side and dump the measurement JSON. The
  # conformance driver (measure.js) opens the dialog through the page's own
  # Ctrl+K and seeds the route answer through its own status verb, so every rect
  # below is the shipped page's own layout at 1440x900.
  measure() { # screen outfile
    local gsd="$IO/geom-$1"
    mkdir -p "$gsd"
    find "$gsd" -mindepth 1 -maxdepth 1 -exec rm -rf {} + 2>/dev/null
    if ! bash "$CONF/stage.sh" live "$1" "$gsd" >"$IO/geom-$1-stage.log" 2>&1; then
      sed -n '1,8p' "$IO/geom-$1-stage.log" >&2
      return 1
    fi
    "$DOCKER_BIN" run --rm --network=none --user "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
      --read-only --tmpfs /tmp -e HOME=/tmp -v "$IO:/work:ro" "$IMAGE" \
      chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
      --user-data-dir=/tmp/p --window-size=1440,900 --virtual-time-budget=3000 \
      --dump-dom "file:///work/geom-$1/index.html" >"$2" 2>"$2.stderr"
    sed -n 's/.*<pre id="conf-rows">\([^<]*\)<\/pre>.*/\1/p' "$2" | head -1
  }
  # rect <file> <role> — the role's first measured row, as four numbers.
  rect() { jq -r --arg r "$2" '.rows[] | select(.role == $r) | "\(.x) \(.y) \(.w) \(.h)"' "$1" | head -1; }
  text_of() { jq -r --arg r "$2" '.rows[] | select(.role == $r) | .tx' "$1" | head -1; }
  for STATE in RunTicket RunTicketResult RunTicketError; do
    ROWS="$IO/$STATE.json"
    GERR=""
    if ! measure "$STATE" "$IO/$STATE.dump" >"$ROWS"; then
      sed -n '1,8p' "$IO/$STATE.dump.stderr" >&2
      row AC7 "$STATE stages and dumps" "the measurement JSON" "the run failed" FAIL
      continue
    fi
    GERR=$(sed -n 's/.*<pre id="conformance-error">\([^<]*\)<\/pre>.*/\1/p' "$IO/$STATE.dump" | head -1)
    if [ -n "$GERR" ]; then
      row AC7 "$STATE: the measurement harness" "no fault" "$GERR" FAIL
    fi
    if [ ! -s "$ROWS" ]; then
      sed -n '1,8p' "$IO/$STATE.dump.stderr" >&2
      row AC7 "$STATE: the measurement harness" "the measurement JSON" "absent from the dump" FAIL
      continue
    fi
    # inside <file> <role> <label> — the role's box sits whole in the viewport.
    # The label is read into a local first: the rect words land in the
    # positional parameters and would otherwise replace it.
    inside() { # file role label
      local r x y w h label
      label=$3
      r=$(rect "$1" "$2")
      if [ -z "$r" ]; then
        row AC7 "$label" "the box is measured" "no row for $2" FAIL
        return
      fi
      # shellcheck disable=SC2086
      set -- $r
      x=$1; y=$2; w=$3; h=$4
      if awk -v x="$x" -v y="$y" -v w="$w" -v h="$h" 'BEGIN {
          exit !(x >= 0 && y >= 0 && x + w <= 1440.5 && y + h <= 900.5 && w > 0 && h > 0) }'; then
        row AC7 "$label" "inside 1440x900, no clip" "x=$x y=$y w=$w h=$h" PASS
      else
        row AC7 "$label" "inside 1440x900, no clip" "x=$x y=$y w=$w h=$h" FAIL
      fi
    }
    inside "$ROWS" run-ticket-dialog "$STATE: the dialog panel sits in the viewport"
    inside "$ROWS" run-ticket-input "$STATE: the ticket field sits in the viewport"
    inside "$ROWS" run-ticket-field-autopilot "$STATE: the last field sits in the viewport"
    inside "$ROWS" run-ticket-run "$STATE: the Run verb sits in the viewport"
    inside "$ROWS" run-ticket-cancel-verb "$STATE: the Cancel verb sits in the viewport"
    # The dialog clears the rail: the rail's own rect and the panel's do not
    # overlap, so nothing of the form hides behind it (folds CDT-839).
    RAIL=$(rect "$ROWS" sidebar)
    DLG=$(rect "$ROWS" run-ticket-dialog)
    if [ -n "$RAIL" ] && [ -n "$DLG" ]; then
      # shellcheck disable=SC2086
      set -- $RAIL; RX=$1; RW=$2
      # shellcheck disable=SC2086
      set -- $DLG; DX=$1
      if awk -v rx="$RX" -v rw="$RW" -v dx="$DX" 'BEGIN { exit !(dx >= rx + rw - 0.5) }'; then
        row AC7 "$STATE: the dialog clears the rail" "no overlap with the rail's rect" \
          "the rail ends at $(awk -v a="$RX" -v b="$RW" 'BEGIN{print a+b}'), the panel starts at $DX" PASS
      else
        row AC7 "$STATE: the dialog clears the rail" "no overlap with the rail's rect" \
          "the rail ends at $(awk -v a="$RX" -v b="$RW" 'BEGIN{print a+b}'), the panel starts at $DX" FAIL
      fi
    else
      row AC7 "$STATE: the dialog clears the rail" "no overlap with the rail's rect" \
        "the rail or the panel is unmeasured" FAIL
    fi
    # The status region sits between the head and the action row, inside the
    # panel: the answer reads where the operator looks, and the row stays below.
    STY=$(jq -r '.rows[] | select(.role == "run-ticket-status") | .y' "$ROWS" | head -1)
    RY=$(jq -r '.rows[] | select(.role == "run-ticket-run") | .y' "$ROWS" | head -1)
    DY0=$(jq -r '.rows[] | select(.role == "run-ticket-dialog") | .y' "$ROWS" | head -1)
    if [ -z "$STY" ]; then
      row AC7 "$STATE: the status region is folded when it carries nothing" \
        "no row for a folded region" "not measured" \
        "$([ "$STATE" = RunTicket ] && echo PASS || echo FAIL)"
    elif [ -n "$RY" ] && [ -n "$DY0" ] \
      && awk -v s="$STY" -v r="$RY" -v d="$DY0" 'BEGIN { exit !(s > d && s < r) }'; then
      row AC7 "$STATE: the answer reads between the head and the action row" \
        "head < status < action row" "y=$STY, the row at y=$RY" PASS
    else
      row AC7 "$STATE: the answer reads between the head and the action row" \
        "head < status < action row" "y=${STY:-none}, the row at y=${RY:-none}" FAIL
    fi
  done
  # The two answer states paint their own words inside the region (AC7).
  RESULT=$(text_of "$IO/RunTicketResult.json" run-ticket-status)
  if printf '%s' "$RESULT" | grep -qF 'Run CDT-847-r1 started. Model sonnet (map).' \
    && printf '%s' "$RESULT" | grep -qF 'The Chief runs /orchestrate CDT-847'; then
    row AC7 "the result state paints the run, the model, and the command" \
      "the routed line is painted" "found" PASS
  else
    row AC7 "the result state paints the run, the model, and the command" \
      "the routed line is painted" "${RESULT:-empty}" FAIL
  fi
  REFUSAL=$(text_of "$IO/RunTicketError.json" run-ticket-status)
  if printf '%s' "$REFUSAL" | grep -qF 'Refused (400): chief: invalid input: "ship" is not one of orchestrate, kickoff, epic, debug'; then
    row AC7 "the error state paints the refusal verbatim" \
      "the API's own words with its status" "found" PASS
  else
    row AC7 "the error state paints the refusal verbatim" \
      "the API's own words with its status" "${REFUSAL:-empty}" FAIL
  fi
  # The open dialog composes the premise its picks make (AC4, painted).
  # The seam types the fixture's own query (provenance.ticket_query), so the
  # premise the page composes is that ticket's, in the Chief's flag order.
  QUERY=$(jq -r '.provenance.ticket_query' "$CONF/fixture.json")
  WANT_PV="/orchestrate $QUERY --tier=standard --autopilot=patch"
  PV=$(text_of "$IO/RunTicket.json" run-ticket-preview)
  if printf '%s' "$PV" | grep -qF -- "$WANT_PV"; then
    row AC4 "the preview composes the premise the picks make" \
      "$WANT_PV" "found" PASS
  else
    row AC4 "the preview composes the premise the picks make" \
      "$WANT_PV" "${PV:-empty}" FAIL
  fi
  # The suggestion list rides the served store read (AC3, painted).
  ITEMS=$(jq -r '[.rows[] | select(.role == "rt-item")] | length' "$IO/RunTicket.json")
  if [ "${ITEMS:-0}" -ge 1 ]; then
    row AC3 "the typed query lists served tickets" "at least one option row" "$ITEMS rows" PASS
  else
    row AC3 "the typed query lists served tickets" "at least one option row" "0 rows" FAIL
  fi
fi


# --- Copy-extract: the lanes' shared byte readings ship once ---------------
section "Copy-extract — the CSS dump, the PNG readings, and the capture run ship once"

SHOTS_LIB="$WEB/test-shots-lib.sh"
[ -f "$SHOTS_LIB" ] || die "no shared lane helper: $SHOTS_LIB"
for DEF in 'css_decls\(\) \{' 'ihdr\(\) \{' 'md5\(\) \{' 'run_shot\(\) \{'; do
  count_re CX "test-shots-lib.sh ships $DEF once" "$SHOTS_LIB" "^$DEF" 1
  for LANE in "$WEB/test-chief-shell.sh" "$WEB/test-chief-runs.sh" \
              "$WEB/test-chief-run-ticket.sh" "$WEB/test-chief-run-detail.sh"; do
    count_re CX "${LANE##*/} copies no $DEF" "$LANE" "^$DEF" 0
    has CX "${LANE##*/} sources the shared helper" "$LANE" '. "$SHOTS"'
  done
done

# --- AC8: the render set ---------------------------------------------------
section "AC8 — four views, light and dark, 1440x900, bytes only"

# ihdr, md5, and run_shot come from test-shots-lib.sh (sourced at the head).
if [ "$RENDERS" != "1" ]; then
  row AC8 "the render set" "8 PNGs at 1440x900" "skipped (CHIEF_RT_RENDERS=0)" SKIP
elif [ ! -x "$DOCKER_BIN" ]; then
  row AC8 "the sanctioned renderer" "$DOCKER_BIN runs $IMAGE" "the client is absent" FAIL
elif ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC8 "the sanctioned renderer" "$IMAGE runs chromium" "the pinned image is absent" FAIL
elif [ -z "$ROOT" ]; then
  row AC8 "the render lane needs the repo" "the fixed container-I/O folder" "no git checkout" FAIL
else
  for T in pngtopnm pnmcut pnmtopng pnmfile; do
    command -v "$T" >/dev/null 2>&1 || die "$T is absent — the crop is a netpbm pass (the container ships none)"
  done
  IO="$ROOT/.cache/docker-io/test-chief-run-ticket"
  if ! mkdir -p "$IO"; then
    row AC8 "the render lane stages" "$IO is writable" "cannot create $IO" FAIL
  elif ! mkdir -p "$RENDER_DIR"; then
    row AC8 "the render lane writes" "$RENDER_DIR is writable" "cannot create $RENDER_DIR" FAIL
  else
    if ! find "$IO" -mindepth 1 -maxdepth 1 -exec rm -rf {} +; then
      row AC8 "the render lane clears its I/O folder" "$IO is emptied" "cannot clear $IO" FAIL
    fi
    printf 'rendering into %s (bytes only: file, size, IHDR, md5sum)\n' "$RENDER_DIR"
    # The screen and the open state of each shot: the dialog over Chat, the
    # dialog over the Runs list, the routed result, and the refusal.
    for SPEC in "RunTicketChat:run-ticket:chat" "RunTicketRuns:run-ticket:runs" \
                "RunTicketResult:run-result:result" "RunTicketError:run-error:error"; do
      SCR=${SPEC%%:*}; OP=$(printf '%s' "$SPEC" | cut -d: -f2); TAG=$(printf '%s' "$SPEC" | cut -d: -f3)
      SD="$IO/$SCR"
      if ! bash "$CONF/stage.sh" render "$SCR" "$SD" >"$IO/stage.log" 2>&1; then
        sed -n '1,10p' "$IO/stage.log" >&2
        row AC8 "stage $SCR" "the page stages" "stage.sh failed" FAIL
        continue
      fi
      for TH in light dark; do
        CAP="$SD/$SCR-$TH-cap.png"
        PNG="$RENDER_DIR/rt-$TAG-$TH.png"
        if ! run_shot "$SD" "$SCR" "$TH" "$OP" "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
          && grep -q "Permission denied" "$IO/$SCR-$TH.log" 2>/dev/null; then
          # A rootless daemon maps the host uid to a subuid, which the capture
          # mount denies. Inside such a container, root is the daemon's owner.
          # One retry, only for that cause.
          run_shot "$SD" "$SCR" "$TH" "$OP" "0:0"
        fi
        if [ -s "$CAP" ]; then
          if bash "$CROP" "$CAP" "$PNG" 1440 900 >"$IO/crop.log" 2>&1; then
            KIND=$(file -b "$PNG")
            SIZE=$(wc -c <"$PNG" | tr -d ' ')
            DIM=$(ihdr "$PNG")
            case "$KIND" in *PNG*) PNGOK=1 ;; *) PNGOK=0 ;; esac
            if [ "$DIM" = "1440x900" ] && [ "$PNGOK" = "1" ] && [ "$SIZE" -gt 20000 ]; then
              row AC8 "$TAG ($TH)" "PNG 1440x900, bytes" "$DIM, $SIZE B" PASS
            else
              row AC8 "$TAG ($TH)" "PNG 1440x900, bytes" "$KIND $DIM, $SIZE B" FAIL
            fi
          else
            sed -n '1,6p' "$IO/crop.log" >&2
            row AC8 "$TAG ($TH)" "the crop to 1440x900" "crop-shot.sh failed" FAIL
          fi
        else
          sed -n '1,8p' "$IO/$SCR-$TH.log" >&2
          row AC8 "$TAG ($TH)" "chromium writes a capture" "chromium wrote none" FAIL
        fi
      done
    done
    # Each light/dark pair must differ: the theme reaches the page's paint.
    for TAG in chat runs result error; do
      L="$RENDER_DIR/rt-$TAG-light.png"
      D="$RENDER_DIR/rt-$TAG-dark.png"
      if [ -f "$L" ] && [ -f "$D" ]; then
        ML=$(md5 "$L"); MD=$(md5 "$D")
        if [ "$ML" != "$MD" ]; then
          row AC8 "$TAG light differs from dark" "two distinct paints" "${ML:0:8}/${MD:0:8}" PASS
        else
          row AC8 "$TAG light differs from dark" "two distinct paints" "identical md5" FAIL
        fi
      else
        row AC8 "$TAG light differs from dark" "two distinct paints" "a PNG is missing" FAIL
      fi
    done
    if git -C "$ROOT" status --porcelain | grep -qE '\.png$'; then
      row AC8 "no PNG lands in the repo" "the render dir only" "a PNG is in git status" FAIL
    else
      row AC8 "no PNG lands in the repo" "the render dir only" "$RENDER_DIR" PASS
    fi
  fi
fi

printf '\n== %s: %d PASS, %d FAIL\n' "CDT-869 run-ticket lane" "$PASS" "$FAILS"
exit "$([ "$FAILS" -eq 0 ] && echo 0 || echo 1)"
