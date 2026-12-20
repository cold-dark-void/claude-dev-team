#!/usr/bin/env bash
# CDT-872 — the Chief Chat, Today, and phone lane (SPEC-056 § "### CDT-872", AC1–AC10).
#
# The lane's own acceptance proofs: Chat keeps its thread, its composer, and its
# run chips and carries no runs rail; Today is the day's digest — four counts,
# the decisions answered today with their verb, the ships with their versions,
# the open halts, and the `Working now` stanza — with no runs list; Today's rows
# link into the surfaces that own them; at 390 px the rail is one fixed bottom
# rail on every page, Needs you is the phone artboard, and the run detail is the
# sheet with its `‹ Runs` way back; the route table and the deep links hold; the
# palette stays chief-linear in light and dark; the scope stays this ticket's
# surfaces; and the 8-render set lands outside the repo.
#
#   bash control-plane/cmd/chiefd/web/test-chief-chat-today.sh
#
# Env:
#   CHIEF_CT_LIVE=0     skip the served proofs (AC6 — needs the go toolchain)
#   CHIEF_CT_GO=0       skip the Go blocks (AC2's served reads, AC9's pin set)
#   CHIEF_CT_RENDERS=0  skip the render block (AC8) — the default runs it
#   CHIEF_CT_RENDERS_DIR  where the PNGs land
#                       (default ${TMPDIR:-/tmp}/CDT-872-renders — never the repo)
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
IMAGE=chief-conformance:cdt-714
DOCKER_BIN=${DOCKER_BIN:-/home/devteam/bin/docker}
export DOCKER_HOST=${DOCKER_HOST:-unix:///run/user/2000/docker.sock}
CROP="$CONF/crop-shot.sh"
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
[ -n "$ROOT" ] || die "no git checkout at $HERE — the design sheet and the container-I/O root are unresolvable"
UI_CSS="$ROOT/docs/mockups/chief-linear/ui.css"
INDEX="$WEB/index.html"
APP="$WEB/app.js"
CSS="$WEB/style.css"
GO_WEB="$CHIEFD/web.go"
GO_CHIEF="$PLANE/chief"
GEOMETRY="$CONF/geometry.js"
RENDERBOOT="$CONF/render-boot.js"
FRAMEPHONE="$CONF/frame-phone.html"
DLTEST="$CONF/deep-links/test.sh"
SHOTS="$WEB/test-shots-lib.sh"
# shellcheck source=./test-shots-lib.sh
. "$SHOTS"

LIVE=${CHIEF_CT_LIVE:-1}
RUNGO=${CHIEF_CT_GO:-1}
RENDERS=${CHIEF_CT_RENDERS:-1}
RENDER_DIR=${CHIEF_CT_RENDERS_DIR:-${TMPDIR:-/tmp}/CDT-872-renders}

ROWFMT='%-4s %-46s %-34s %-30s %s\n'
FAILS=0
PASS=0

die() { echo "chief-chat-today: $*" >&2; exit 2; }

for F in "$INDEX" "$APP" "$CSS" "$GO_WEB" "$SHOTS"; do
  [ -f "$F" ] || die "no shipped file: $F"
done

# ---------------------------------------------------------------------------
section "AC1 — Chat: the thread, the composer, the run chips, and no runs rail"

# The thread and the composer are the page's own mounts, and the run reference
# is a chip: a real anchor to the run's path that the page opens as the shipped
# CDT-870 overlay, so Chat stays the page underneath.
has AC1 "the thread mounts" "$INDEX" 'id="thread" class="chat-thread"'
has AC1 "the composer mounts" "$INDEX" 'id="chat-composer"'
has AC1 "the composer's field mounts" "$INDEX" 'id="chat-message"'
has AC1 "the context column mounts" "$INDEX" 'id="chat-ctx" class="chat-ctx"'
has AC1 "the mention column mounts" "$INDEX" 'id="chat-mentions" class="chat-mentions"'
has AC1 "the node facts mount" "$INDEX" 'id="chat-node-facts"'
has AC1 "the column heads the mentions" "$INDEX" '<h2 class="chat-ctx-head">This thread mentions</h2>'
has AC1 "the column heads the node" "$INDEX" '<h2 class="chat-ctx-head">Node</h2>'

# The rail is gone: the head, the list, and its painter left with it.
hasnt AC1 "the runs rail head is gone" "$INDEX" 'id="chat-runs"'
hasnt AC1 "the runs list container is gone" "$INDEX" 'chat-run-list'
hasnt AC1 "the rail's painter is gone" "$APP" 'renderChatRuns'
hasnt AC1 "no rail row class survives" "$CSS" '.chat-run-row'
hasnt AC1 "no rail key class survives" "$CSS" '.chat-run-key'

# Chat carries no runs-list region: the marker belongs to the Runs page alone.
RUNS_REGION_N=$(grep -cF 'data-region="runs-list"' "$INDEX")
equals AC1 "one runs-list region ships, on Runs" "1" "$RUNS_REGION_N"
CHAT_SECTION=$(awk '/id="view-chat"/{g=1} g{print} g&&/^  <\/section>/{exit}' "$INDEX")
if printf '%s' "$CHAT_SECTION" | grep -qF 'data-region="runs-list"'; then
  row AC1 "the Chat section carries no runs-list region" "no marker" "the marker is in" FAIL
else
  row AC1 "the Chat section carries no runs-list region" "no marker" "no marker" PASS
fi
if printf '%s' "$CHAT_SECTION" | grep -qE 'id="chat-(run|runs)[a-z-]*"'; then
  row AC1 "the Chat section mounts no run list" "no list mount" "a list mount is in" FAIL
else
  row AC1 "the Chat section mounts no run list" "no list mount" "no list mount" PASS
fi

# The chip: a run link with one state icon, the key cell, and one reason line.
in_body AC1 "chatRunChip: runLink('chat-chip', r.run_id)" chatRunChip 'runLink("chat-chip", r.run_id)'
in_body AC1 "chatRunChip: data-conf='chat-run-chip'" chatRunChip 'data-conf="chat-run-chip"'
in_body AC1 "chatRunChip: stateIconNode(r)" chatRunChip 'stateIconNode(r)'
in_body AC1 "chatRunChip: el('span', 'chat-chip-key', runKey(r))" chatRunChip 'el("span", "chat-chip-key", runKey(r))'
in_body AC1 "chatRunChip: chatChipWhy(r)" chatRunChip 'chatChipWhy(r)'
in_body AC1 "renderChatContext: renderChatNodeFacts(rows)" renderChatContext 'renderChatNodeFacts(rows)'
in_body AC1 "renderChatNodeFacts: pair(dl, 'Node', chiefdHostname)" renderChatNodeFacts 'pair(dl, "Node", chiefdHostname)'
# The column is the thread's mentions, never the head's rows: the painter reads
# the thread's own mention order.
in_body AC1 "renderChatContext: chatMentionOrder" renderChatContext 'chatMentionOrder'
in_body AC1 "renderChatContext: CHAT_MENTIONS_EMPTY" renderChatContext 'CHAT_MENTIONS_EMPTY'

# A chip is a pick: the column's click seam and the thread's own seam both ride
# the one openDetail seam, and the overlay's return law hands Chat back with
# its thread and its scroll.
has AC1 "the column's click seam is wired" "$APP" '$("chat-mentions").addEventListener("click"'
has AC1 "the column's pick opens the overlay" "$APP" 'openDetail(chip.dataset.run)'
has AC1 "the thread's click seam is wired" "$APP" '$("thread").addEventListener("click"'
in_body AC1 "say: chatInlineChips" say 'chatInlineChips'
has AC1 "the overlay captures the page and its scroll" "$APP" 'function captureDetailReturn(fromView) {'
has AC1 "the capture keeps the scroll" "$APP" 'y: window.scrollY || 0,'
has AC1 "the capture keeps the thread's reading position" "$APP" \
  'thread: $("thread") ? $("thread").scrollTop : 0,'
has AC1 "the close returns to the captured page" "$APP" 'showView(at.view);'
has AC1 "the close restores the scroll" "$APP" 'window.scrollTo(0, at.y);'
has AC1 "the close restores the chat thread" "$APP" \
  'if (at.view === "chat" && $("thread")) $("thread").scrollTop = at.thread;'
# A mention is a word, not a substring: the chip for CDT-872 never chips inside
# CDT-8721 (the same boundary chief/ship.go's release read applies).
in_body AC1 "mentionAt: the word boundary" mentionAt 'if (!MENTION_EDGE.test(before) && !MENTION_EDGE.test(after)) return at;'
in_body AC1 "firstRunMention reads the bounded mention" firstRunMention 'const at = mentionAt(text, needle);'
ESC_ARM=$(esc_close_arm "$APP")
if printf '%s' "$ESC_ARM" | grep -qF 'closeDetail('; then
  row AC1 "Esc closes the overlay in place" "the shipped Esc arm" "found" PASS
else
  row AC1 "Esc closes the overlay in place" "the shipped Esc arm" "the arm is gone" FAIL
fi

# ---------------------------------------------------------------------------
section "AC2 — Today is the digest: four counts, decisions, ships, halts, Working now"

has AC2 "the digest head mounts" "$INDEX" 'class="summary-head page-head" data-page-head="today"'
has AC2 "the day line mounts" "$INDEX" 'id="summary-when"'
has AC2 "the headline mounts" "$INDEX" 'id="summary-headline"'
has AC2 "the count row mounts" "$INDEX" 'id="summary-counts" class="today-counts"'
has AC2 "the halts section names itself" "$INDEX" 'aria-label="Needs an answer"'
has AC2 "the decisions section names itself" "$INDEX" 'aria-label="Decisions answered today"'
has AC2 "the ships section names itself" "$INDEX" 'aria-label="Ships that landed"'
has AC2 "the working section names itself" "$INDEX" 'aria-label="Working now"'
hasnt AC2 "the phone runs list is gone" "$INDEX" 'summary-runlist'
hasnt AC2 "no band hand-off survives" "$CSS" '.summary-show-'
hasnt AC2 "no runs list survives in the script" "$APP" 'summary-runlist'
RUNS_REGION_T=$(awk '/id="view-summary"/{g=1} g{print} g&&/^  <\/section>/{exit}' "$INDEX" \
  | grep -cF 'data-region="runs-list"')
equals AC2 "Today carries no runs-list region" "0" "$RUNS_REGION_T"

# The four counts, in the artboard's order, from the served journal rows.
in_body AC2 "dayCounts: for (const [word, kind] of TODAY_COUNTS) counts[kind] = 0;" dayCounts 'for (const [word, kind] of TODAY_COUNTS) counts[kind] = 0;'
in_body AC2 "dayCounts: for (const row of (r.lifecycle || []))" dayCounts 'for (const row of (r.lifecycle || []))'
in_body AC2 "dayCounts: if (counts[row.kind] === undefined) continue;" dayCounts 'if (counts[row.kind] === undefined) continue;'
in_body AC2 "dayCounts: counts[row.kind] += 1;" dayCounts 'counts[row.kind] += 1;'
in_body AC2 "renderTodayCounts: const counts = dayCounts(rows, day);" renderTodayCounts 'const counts = dayCounts(rows, day);'
in_body AC2 "renderTodayCounts: String(counts[kind])" renderTodayCounts 'String(counts[kind])'
for K in KindRunHalted KindRunResumed KindRunCompleted KindRunSuspended; do
  has AC2 "the digest counts $K" "$GO_CHIEF/digest.go" "journal.$K:"
done
has AC2 "the fold appends the lifecycle kinds it sees" "$GO_CHIEF/boardcache.go" \
  'if lifecycleKinds[ev.Kind] {'
has AC2 "the fold carries the lifecycle" "$GO_CHIEF/boardcache.go" 'rs.Lifecycle = e.lifecycle'
has AC2 "the row serves the lifecycle" "$GO_CHIEF/chief.go" 'Lifecycle []LifecycleRow'

# Decisions answered today ride the served decision-card ledger read, and the
# page asks for it: chief/api.go fills `today_cards` only under the digest gate,
# so a Today view that reads the plain /v1/runs paints its absence every day.
in_body AC2 "renderTodayDecisions: for (const card of (r.today_cards || []))" renderTodayDecisions 'for (const card of (r.today_cards || []))'
in_body AC2 "renderTodayDecisions: if (stampDay(card.ts) !== day) continue;" renderTodayDecisions 'if (stampDay(card.ts) !== day) continue;'
in_body AC2 "renderTodayDecisions: card.gate, card.decision" renderTodayDecisions 'card.gate, card.decision'
in_body AC2 "renderTodayDecisions: `decided_by ${card.decided_by}`" renderTodayDecisions '`decided_by ${card.decided_by}`'
has AC2 "the page reads the digest gate" "$APP" 'const TODAY_DIGEST_URL = "/v1/runs?digest=today";'
in_body AC2 "the Today read takes the gated URL" refreshTodayDigest 'doc = await getJSON(TODAY_DIGEST_URL);'
in_body AC2 "the view switch takes the Today read" showView 'if (view === "summary") refreshTodayDigest();'
in_body AC2 "the board cadence takes the Today read" refreshBoard 'refreshTodayDigest();'
has AC2 "the digest read is gated on the query" "$GO_CHIEF/digest.go" \
  'func wantsTodayDigest(q interface{ Get(string) string }) bool'
has AC2 "the gate names its parameter" "$GO_CHIEF/digest.go" 'const digestTodayParam = "digest"'
has AC2 "the digest read fills the served rows" "$GO_CHIEF/api.go" 'if wantsTodayDigest(r.URL.Query()) {'
has AC2 "the cards ride the ledger walk" "$GO_CHIEF/digest.go" 'func (c *Chief) ledgerCardsOnDay('
has AC2 "the row serves the day's cards" "$GO_CHIEF/chief.go" 'TodayCards []DecisionCard'
# One zone: the record writes UTC, so the day the page buckets by is the UTC day
# and the row's clock is the shipped UTC seam.
in_body AC2 "digestDayStamp reads the UTC parts" digestDayStamp 'now.getUTCFullYear()'
in_body AC2 "the day stamp pads on the page's one seam" digestDayStamp 'pad2(now.getUTCMonth() + 1)'
in_body AC2 "dayLine reads the UTC parts" dayLine 'DAY_NAMES[now.getUTCDay()]'
in_body AC2 "todayStamp rides the shipped UTC clock" todayStamp 'return stallClock(ts);'

# Ships carry the version read out of the release commit subject on master. The
# filter is the served shipped mark, never the version token: a release subject
# that names no version keeps its row and shows no version cell (AC2's honest
# absence). The day the row lands is the release commit's own stamp.
in_body AC2 "renderTodayShips: the filter is the shipped mark" renderTodayShips \
  'summaryFinishedRows(rows).filter((r) => r.shipped'
in_body AC2 "renderTodayShips: no ship the record dates elsewhere lands" renderTodayShips \
  '(!r.shipped_ts || stampDay(r.shipped_ts) === day)'
in_body AC2 "renderTodayShips: id: r.shipped_version" renderTodayShips 'id: r.shipped_version'
in_body AC2 "a ship with no version words the key, not the absence" renderTodayShips \
  '{ id: runKey(r), ti: runSubjectLine(r) || runKey(r) }'
in_body AC2 "renderTodayShips: the release stamp words the row's time" renderTodayShips \
  'todayStamp(r.shipped_ts || r.last_heartbeat_ts)'
has AC2 "the master-log reader returns the version" "$GO_CHIEF/ship.go" \
  'func (c *Chief) masterReleaseForTicket(ticket string) masterRelease {'
in_go AC2 "the release read names the ticket" "$GO_CHIEF/ship.go" releaseNamedIn \
  'named.MatchString(cm.Subject)'
in_go AC2 "the release read cuts the version token" "$GO_CHIEF/ship.go" releaseNamedIn \
  'masterVersionRE.FindString(cm.Subject)'
in_go AC2 "the naming test is word-bounded" "$GO_CHIEF/ship.go" releaseNamedIn \
  '`\b` + regexp.QuoteMeta(ticket) + `\b`'
in_go AC2 "the release read cuts the commit stamp" "$GO_CHIEF/ship.go" readMasterLog \
  '--format=%H%x09%cI%x09%s'
in_go AC2 "the stamp lands in the record's UTC" "$GO_CHIEF/ship.go" releaseStamp \
  'journal.FormatTS(t)'
has AC2 "the row serves the version" "$GO_CHIEF/chief.go" 'ShippedVersion string'
has AC2 "the row serves the ship day" "$GO_CHIEF/chief.go" 'ShippedTS string'
has AC2 "the version rides the shipped mark" "$GO_CHIEF/boardcache.go" \
  'rel := c.masterReleaseForTicket(st.Ticket)'
has AC2 "the day rides the same read" "$GO_CHIEF/boardcache.go" \
  'rs.ShippedVersion, rs.ShippedTS = rel.Version, rel.TS'

# The open halts ride the served needs_operator rows; Working now names the live runs.
in_body AC2 "renderSummary: const needs = summaryNeedsRows(rows);" renderSummary 'const needs = summaryNeedsRows(rows);'
in_body AC2 "renderTodayHalts: r.halt ? r.halt.reason : ''" renderTodayHalts 'r.halt ? r.halt.reason : ""'
in_body AC2 "renderTodayHalts: r.halt.blocking_condition" renderTodayHalts 'r.halt.blocking_condition'
in_body AC2 "renderTodayHalts: stateForm(r, 'triage')" renderTodayHalts 'stateForm(r, "triage")'
in_body AC2 "renderTodayNow: const names = working.map((r) => runKey(r)" renderTodayNow 'const names = working.map((r) => runKey(r)'
in_body AC2 "renderTodayNow: in phase ${r.phase}" renderTodayNow 'in phase ${r.phase}'

# ---------------------------------------------------------------------------
section "AC3 — Today links into the surfaces that own them"

# A ship row and a decision row open that run's overlay on its journal tab.
in_body AC3 "renderTodayDecisions: pathForRun(r.run_id, 'events')" renderTodayDecisions 'pathForRun(r.run_id, "events")'
in_body AC3 "renderTodayDecisions: line.dataset.tab = 'events';" renderTodayDecisions 'line.dataset.tab = "events";'
in_body AC3 "renderTodayShips: pathForRun(r.run_id, 'events')" renderTodayShips 'pathForRun(r.run_id, "events")'
in_body AC3 "renderTodayShips: line.dataset.tab = 'events';" renderTodayShips 'line.dataset.tab = "events";'
has AC3 "the row seam opens the overlay on the tab" "$APP" \
  'openDetail(line.dataset.run, line.dataset.tab || "events");'
# The halt row lands on Needs you with that halt selected.
has AC3 "the halt row seam is wired" "$APP" '$("summary-needs").addEventListener("click"'
in_body AC3 "todayLine: line.href = href;" todayLine 'line.href = href;'
has AC3 "the halt row carries its halt" "$APP" 'line.dataset.halt = r.run_id;'
has AC3 "the halt row selects it" "$APP" 'selectedDecision = line.dataset.halt;'
has AC3 "the halt row opens Needs you" "$APP" 'gotoView("triage");'
# The head's verb and the stanza's link.
has AC3 "Open the halts links to Needs you" "$INDEX" \
  '<a id="summary-halts-link" class="b g summary-halts-link" href="/needs"'
in_body AC3 "renderTodayNow: link.href = '/runs?view=timeline';" renderTodayNow 'link.href = "/runs?view=timeline";'
has AC3 "the stanza's link rides the mode switch" "$APP" '$("summary-working").addEventListener("click"'
has AC3 "the stanza sets the timeline mode" "$APP" 'runsMode = "timeline";'
# No Today row paints a runs list and none opens a full-page run detail: the
# rows are anchors the page opens through the one overlay seam.
in_body AC3 "todayLine: el('a', `line ${className}`)" todayLine 'el("a", `line ${className}`)'
out_of_body AC3 "todayLine: el('button'" todayLine 'el("button"'
out_of_body AC3 "renderTodayShips: runsRows(" renderTodayShips 'runsRows('
out_of_body AC3 "renderTodayHalts: runsRows(" renderTodayHalts 'runsRows('

# ---------------------------------------------------------------------------
section "AC4 — at 390 px the rail is one bottom rail and the detail is a sheet"

hasnt AC4 "the glass menu opener is gone" "$INDEX" 'id="mobile-nav"'
hasnt AC4 "the glass menu list is gone" "$INDEX" 'id="mobile-nav-menu"'
hasnt AC4 "no glass menu item style survives" "$CSS" '.mobile-nav-item'
hasnt AC4 "the menu's opener painter is gone" "$APP" 'updateMobileNav'
hasnt AC4 "the menu's current-row mark is gone" "$APP" 'markMobileNavCurrent'
hasnt AC4 "the menu's opener verb is gone" "$APP" 'setMobileNav'

# One rail, four rows, in the rail's order, marked by the shipped law.
RAIL_IDS=$(grep -oE 'id="nav-(triage|runs|chat|summary)"' "$INDEX" \
  | sed 's/.*id="nav-//; s/"//' | tr '\n' ' ')
equals AC4 "the rail ships its four rows in order" "triage runs chat summary " "$RAIL_IDS"
has AC4 "the rail names the home row" "$INDEX" '>Needs you<'
has AC4 "the rail marks the current row" "$APP" '$(id).setAttribute("aria-current", "page");'
has AC4 "the rail clears the other rows" "$APP" '$(id).removeAttribute("aria-current");'
has AC4 "the rail is published on the page" "$APP" 'window.RAIL_ROW_ID = RAIL_ROW_ID;'

# The phone's rail is that rail, laid out as one fixed bottom bar.
has AC4 "the phone header is the fixed bar" "$CSS" 'body[data-screen="mobile"] > header {'
BAR_BLOCK=$(printf '%s\n' "$(css_decls "$CSS")" | awk -F'\t' '$1 == "body[data-screen=\"mobile\"] > header"')
for D in "position: fixed" "bottom: 0" "z-index: 6"; do
  if printf '%s\n' "$BAR_BLOCK" | grep -qF -- "$D"; then
    row AC4 "the phone bar states $D" "the declaration" "found" PASS
  else
    row AC4 "the phone bar states $D" "the declaration" "absent" FAIL
  fi
done
has AC4 "the bar rows sit in a row" "$CSS" 'body[data-screen="mobile"] .viewnav {'
has AC4 "the current row reads as current" "$CSS" \
  'body[data-screen="mobile"] .viewnav button[aria-current="page"] {'
has AC4 "the page pays the bar's height" "$CSS" \
  'body[data-screen="mobile"] main { padding-bottom: 64px; }'

# The run detail at phone width: the sheet over the dimmed list, with ‹ Runs.
has AC4 "the sheet is the overlay's own box" "$CSS" 'body[data-screen="mobile"] .detail {'
has AC4 "the scrim stays behind the sheet" "$CSS" '.detail-scrim {'
has AC4 "the rail rides above the scrim" "$CSS" \
  'body[data-screen="mobile"][data-run-detail="open"] > header { z-index: 60; }'
has AC4 "the sheet head carries the way back" "$INDEX" 'id="detail-phone-back"'
has AC4 "the way back names its anchor" "$INDEX" 'data-conf="detail-phone-back">‹ Runs</a>'
has AC4 "the way back is an anchor to Runs" "$INDEX" 'class="b g detail-phone-back" href="/runs"'
has AC4 "the way back is off the desktop" "$CSS" '.detail-phone-back { display: none; text-decoration: none; }'
has AC4 "the way back shows at phone width" "$CSS" \
  'body[data-screen="mobile"] .detail-phone-back { display: inline-flex; flex: none; }'
has AC4 "the way back closes the sheet" "$APP" '$("detail-phone-back").addEventListener'
in_body AC4 "closeDetailOverlay: showView(at.view);" closeDetailOverlay 'showView(at.view);'
in_body AC4 "closeDetailOverlay: restoreRunsScroll();" closeDetailOverlay 'restoreRunsScroll();'
in_body AC4 "captureDetailReturn: saveRunsScroll();" captureDetailReturn 'saveRunsScroll();'
count_is AC4 "the sheet carries the five tabs" "$INDEX" 'role="tab"' 5
count_is AC4 "the sheet carries the action row once" "$INDEX" 'class="actions"' 1

# The phone sheet's layout laws (driver ruling DRIVER-RULING-872-RENDER-1): the
# sheet is full-bleed, the head crumb truncates the title on one line beside
# ‹ Runs, Send shares the field's row, and the verbs stay in one row.
phone_decl_has() { # <selector> <declaration>
  printf '%s\n' "$(css_decls "$CSS")" | awk -F'\t' -v s="$1" '$1 == s { print $2 }' \
    | grep -qxF -- "$2"
}
for D in "padding: 0" "left: 0" "right: 0" "top: 104px" "bottom: 74px"; do
  if phone_decl_has 'body[data-screen="mobile"] .detail' "$D"; then
    row AC4 "the phone sheet states $D" "the declaration" "found" PASS
  else
    row AC4 "the phone sheet states $D" "the declaration" "absent" FAIL
  fi
done
for PAIR in 'body[data-screen="mobile"] .crumbs|min-width: 0' \
            'body[data-screen="mobile"] .crumbs|white-space: nowrap' \
            'body[data-screen="mobile"] .crumb-title|min-width: 0' \
            'body[data-screen="mobile"] .crumb-title|white-space: nowrap' \
            'body[data-screen="mobile"] .crumb-title|overflow: hidden' \
            'body[data-screen="mobile"] .crumb-title|text-overflow: ellipsis' \
            'body[data-screen="mobile"] .steer|flex-wrap: nowrap' \
            'body[data-screen="mobile"] .steer button|width: auto' \
            'body[data-screen="mobile"] .actions|flex-wrap: nowrap' \
            'body[data-screen="mobile"] .actions .b|white-space: nowrap'; do
  SEL=${PAIR%%|*}
  DECL=${PAIR#*|}
  if phone_decl_has "$SEL" "$DECL"; then
    row AC4 "the phone sheet keeps $SEL at $DECL" "the declaration" "found" PASS
  else
    row AC4 "the phone sheet keeps $SEL at $DECL" "the declaration" "absent" FAIL
  fi
done

# ---------------------------------------------------------------------------
section "AC5 — at 390 px Needs you is the phone artboard"

# The phone head: the page label, the live badge, and the node chip.
has AC5 "the head carries the live badge" "$INDEX" 'id="mobile-badge" class="mobile-only mobile-badge"'
has AC5 "the head carries the node chip" "$INDEX" 'id="inbox-node-chip" class="node-chip"'
has AC5 "the badge speaks the count" "$APP" 'function mobileBadgeText(n) {'
in_body AC5 "renderNodeChip: chip.textContent = chiefdHostname" renderNodeChip 'chip.textContent = chiefdHostname'
in_body AC5 "renderNodeChip: chip.hidden = chiefdHostname === ''" renderNodeChip 'chip.hidden = chiefdHostname === ""'
has AC5 "the chip is off the desktop" "$CSS" 'body:not([data-screen="mobile"]) .node-chip { display: none; }'

# The running strip: one line, one state icon, and the page's single link to Runs.
has AC5 "the strip mounts" "$INDEX" 'id="needs-now" class="needs-now"'
has AC5 "the strip links to Runs" "$INDEX" 'id="needs-now-link" class="needs-now-link" href="/runs?view=list"'
in_body AC5 "renderPhoneNeeds: strip.textContent = 'Runs ›';" renderPhoneNeeds 'strip.textContent = "Runs ›";'
in_body AC5 "renderPhoneNeeds: $('needs-now').classList.add('phone-running-strip')" renderPhoneNeeds '$("needs-now").classList.add("phone-running-strip")'
in_body AC5 "renderNeedsNow: conf(glyph," renderNeedsNow 'conf(glyph, '\''data-conf="run-status-dot"'\'')'
# One card per open halt, with the card's facts and the gate's verbs.
in_body AC5 "renderInbox: if (isPhoneScreen()) renderPhoneNeeds(list);" renderInbox 'if (isPhoneScreen()) renderPhoneNeeds(list);'
in_body AC5 "renderInbox: for (const r of list) host.appendChild(phoneHaltCard(r));" renderInbox 'for (const r of list) host.appendChild(phoneHaltCard(r));'
in_body AC5 "phoneHaltCard: card.dataset.state = runStateKey(r);" phoneHaltCard 'card.dataset.state = runStateKey(r);'
in_body AC5 "phoneHaltCard: runLink('phone-halt-key mono', r.run_id)" phoneHaltCard 'runLink("phone-halt-key mono", r.run_id)'
in_body AC5 "phoneHaltCard: el('span', 'phone-halt-age', fmtAgeShort(r.last_heartbeat_ts))" phoneHaltCard 'el("span", "phone-halt-age", fmtAgeShort(r.last_heartbeat_ts))'
in_body AC5 "phoneHaltCard: el('span', 'phone-halt-state', stateForm(r, 'triage'))" phoneHaltCard 'el("span", "phone-halt-state", stateForm(r, "triage"))'
in_body AC5 "phoneHaltCard: el('p', 'phone-halt-title', inboxTitle(r))" phoneHaltCard 'el("p", "phone-halt-title", inboxTitle(r))'
in_body AC5 "phoneHaltCard: el('p', 'phone-halt-why', why)" phoneHaltCard 'el("p", "phone-halt-why", why)'
in_body AC5 "phoneHaltCard: card.appendChild(phoneHaltActions(r))" phoneHaltCard 'card.appendChild(phoneHaltActions(r))'
in_body AC5 "phoneHaltActions: for (const a of surfaceVerbs(r))" phoneHaltActions 'for (const a of surfaceVerbs(r))'
in_body AC5 "phoneHaltActions: MOBILE_ACT_CLASS[a.verb]" phoneHaltActions 'MOBILE_ACT_CLASS[a.verb]'
in_body AC5 "phoneHaltActions: BOARD_ACT_LABELS[a.verb]" phoneHaltActions 'BOARD_ACT_LABELS[a.verb]'
in_body AC5 "phoneHaltActions: btn.dataset.verb = a.verb;" phoneHaltActions 'btn.dataset.verb = a.verb;'
# The card's verbs ride the shipped answer path and the shipped verb path.
has AC5 "the card's verb seam is wired" "$APP" 'button.phone-halt-act'
has AC5 "the card's Answer rides the answer pane" "$APP" 'openAnswerPane'
has AC5 "the card's verb rides the shipped post" "$APP" 'postChoiceAction('
has AC5 "the card's key opens the sheet" "$APP" 'a.phone-halt-key'
# The full-width Run a ticket bar sits above the rail.
has AC5 "the bar mounts" "$INDEX" '<button id="mobile-run-ticket" type="button" class="primary mobile-only">'
has AC5 "the bar is the artboard's go" "$CSS" 'body[data-screen="mobile"] #mobile-run-ticket {'
has AC5 "the rail clears the bar" "$CSS" \
  'body[data-view="triage"][data-screen="mobile"] > header { bottom: 64px; }'
# No desktop inbox column at phone width.
has AC5 "the phone column stacks" "$CSS" '.triage { flex-direction: column; }'
has AC5 "the inbox takes the page's width" "$CSS" '.inbox { width: auto; }'

# ---------------------------------------------------------------------------
section "AC6 — routes and deep links hold (chiefd on loopback)"

if [ "$LIVE" != "1" ]; then
  row AC6 "the served route table" "200 / 404 as listed" "skipped (CHIEF_CT_LIVE=0)" SKIP
elif ! command -v go >/dev/null 2>&1; then
  row AC6 "the served route table" "200 / 404 as listed" "no go toolchain" FAIL
else
  WORK=$(mktemp -d "${TMPDIR:-/tmp}/chief-chat-today.XXXXXX") \
    || die "cannot create a temp dir under ${TMPDIR:-/tmp}"
  trap 'rm -rf "$WORK"' EXIT INT TERM
  if ! ( cd "$PLANE" && CGO_ENABLED=0 go build -o "$WORK/chiefd" ./cmd/chiefd ) \
    >"$WORK/build.log" 2>&1; then
    sed -n '1,20p' "$WORK/build.log" >&2
    row AC6 "chiefd builds" "the binary builds" "the build failed" FAIL
  else
    PORT=$((22000 + (RANDOM % 900)))
    "$WORK/chiefd" -addr "127.0.0.1:$PORT" -db "$WORK/journal.db" >"$WORK/chiefd.log" 2>&1 &
    CHIEFD_PID=$!
    # A bounded start with a deadline: every path out of this loop leaves it.
    DEADLINE=$((SECONDS + 20))
    READY=0
    while [ "$SECONDS" -lt "$DEADLINE" ]; do
      if curl -fsS -o /dev/null "http://127.0.0.1:$PORT/v1/runs" 2>/dev/null; then READY=1; break; fi
      kill -0 "$CHIEFD_PID" 2>/dev/null || break
      sleep 0.2
    done
    if [ "$READY" != "1" ]; then
      sed -n '1,10p' "$WORK/chiefd.log" >&2
      row AC6 "chiefd serves on loopback" "the API answers" "no answer in 20 s" FAIL
      kill "$CHIEFD_PID" 2>/dev/null
    else
      code() { curl -s -o "$WORK/body.out" -w '%{http_code}' "http://127.0.0.1:$PORT$1"; }
      for P in /chat /today /needs /triage /summary /runs "/runs?view=list" \
               "/runs?view=board" "/runs?view=timeline" / "/board" /timeline /console \
               /route /kanban /runs/cdt-872-demo /runs/cdt-872-demo/output \
               /runs/cdt-872-demo/events /v1/runs "/v1/runs?digest=today" \
               /v1/halts /static/app.js /static/style.css; do
        C=$(code "$P")
        if [ "$C" = "200" ]; then
          row AC6 "GET $P" "200" "$C" PASS
        else
          row AC6 "GET $P" "200" "$C" FAIL
        fi
      done
      for P in /nope /chat/extra /runs/cdt-872-demo/bogus /v1/nothing /today/extra; do
        C=$(code "$P")
        if [ "$C" = "404" ]; then
          row AC6 "GET $P (outside the table)" "404" "$C" PASS
        else
          row AC6 "GET $P (outside the table)" "404" "$C" FAIL
        fi
      done
      # The page each route serves is the shell, and the deep-link run paths
      # carry the overlay's own opener.
      code /runs/cdt-872-demo/events >/dev/null
      if grep -Fq 'id="detail"' "$WORK/body.out" \
        && grep -Fq 'data-run-tab="journal"' "$WORK/body.out"; then
        row AC6 "the events deep link serves the overlay" "the sheet and its journal tab" "found" PASS
      else
        row AC6 "the events deep link serves the overlay" "the sheet and its journal tab" "the body names neither" FAIL
      fi
      code /today >/dev/null
      if grep -Fq 'id="summary-counts"' "$WORK/body.out"; then
        row AC6 "GET /today serves the digest" "the count row" "found" PASS
      else
        row AC6 "GET /today serves the digest" "the count row" "absent" FAIL
      fi
      code /chat >/dev/null
      if grep -Fq 'id="chat-mentions"' "$WORK/body.out" \
        && ! grep -Fq 'chat-run-list' "$WORK/body.out"; then
        row AC6 "GET /chat serves the context column, no rail" "the mentions, no list" "found" PASS
      else
        row AC6 "GET /chat serves the context column, no rail" "the mentions, no list" "the rail survives" FAIL
      fi
      # The digest read is served and gated: the plain board read carries no
      # today_cards, the digest read answers 200 with the board.
      code /v1/runs >"$WORK/plain.out"
      code "/v1/runs?digest=today" >"$WORK/digest.out"
      if [ "$(cat "$WORK/plain.out")" = "$(cat "$WORK/digest.out")" ]; then
        row AC6 "the digest read answers the empty board" "the same board rows" "identical" PASS
      else
        row AC6 "the digest read answers the empty board" "the same board rows" "the bodies differ" FAIL
      fi
      if grep -qF 'today_cards' "$WORK/plain.out"; then
        row AC6 "the plain board read serves no ledger walk" "no today_cards" "present" FAIL
      else
        row AC6 "the plain board read serves no ledger walk" "no today_cards" "absent" PASS
      fi
      kill "$CHIEFD_PID" 2>/dev/null
      wait "$CHIEFD_PID" 2>/dev/null
    fi
  fi
fi

# The router's own map, and the route table's shape.
has AC6 "the alias table names Today" "$GO_WEB" '"/summary": "/today", "/triage": "/needs"'
has AC6 "the view table names Chat" "$GO_WEB" '"/timeline", "/chat", "/console", "/route"}'
has AC6 "the run paths keep their tabs" "$GO_WEB" 'return !hasTail || tail == "output" || tail == "events"'
has AC6 "the in-place redirect is the page's" "$APP" 'history.replaceState'

# ---------------------------------------------------------------------------
section "AC7 — the chief-linear palette only, colour in status icons, light and dark"

if [ ! -f "$UI_CSS" ]; then
  row AC7 "the chief-linear sheet is read" "docs/mockups/chief-linear/ui.css" \
    "absent: $UI_CSS" FAIL
else
  row AC7 "the chief-linear sheet is read" "the checkout's design sheet" "$UI_CSS" PASS
  # AC7 constrains COLOUR, so the witness reads the declarations of every rule
  # this ticket owns: the Chat context column and its chips, the digest's head,
  # counts, rows, and stanza, the phone's head, cards, strip, rail, bar, and
  # sheet, and the node chip.
  DECL=$(css_decls "$CSS")
  CT_TSV=$(printf '%s\n' "$DECL" | awk -F'\t' \
    '$1 ~ /chat-ctx|chat-mention|chat-chip|summary-head|summary-when|summary-mobile|summary-halts|summary-headline|today-|^a\.line|\.line-|phone-halt|phone-running|node-chip|needs-now|viewnav|detail-phone-back|mobile-badge|mobile-run-ticket|#view-summary/')
  RULE_N=$(printf '%s\n' "$CT_TSV" | cut -f1 | sort -u | grep -c '' | tr -d ' ')
  DECL_N=$(printf '%s\n' "$CT_TSV" | grep -c '' | tr -d ' ')
  COLOUR_TSV=$(printf '%s\n' "$CT_TSV" | awk -F'\t' \
    'tolower($2) ~ /^[ \t]*(color|background|background-color|border(-top|-right|-bottom|-left)?-color|border-color|outline-color|fill|stroke|box-shadow|text-shadow|caret-color|text-decoration-color|scrollbar-color)[ \t]*:/')
  norm() { tr -d ' \t' | tr 'A-F' 'a-f'; }
  CT_LITS=$(printf '%s\n' "$COLOUR_TSV" \
    | grep -oE '#[0-9a-fA-F]{3,8}\b|rgba?\([^)]*\)' | norm | sort -u)
  SHEET_TOKENS=$(tr '{};' '\n\n\n' < "$UI_CSS" | grep -oE '^[ \t]*--[a-z0-9-]+' | tr -d ' \t' | sort -u)
  SHEET_VALUES=$(tr '{};' '\n\n\n' < "$UI_CSS" | grep -oE -- '--[a-z0-9-]+:[ \t]*[^;}]+' \
    | sed -e 's/^--[^:]*:[ \t]*//' -e 's/[ \t]*$//' | tr 'A-F' 'a-f' | sort -u)
  SHEET_LITS=$(tr '{};' '\n\n\n' < "$UI_CSS" | grep -oE '#[0-9a-fA-F]{3,8}\b|rgba?\([^)]*\)' \
    | norm | sort -u)
  if [ "$RULE_N" -gt 0 ] && [ "$DECL_N" -gt 0 ]; then
    row AC7 "this ticket's rules are in scope" "the surfaces' own rules" \
      "$RULE_N rules, $DECL_N declarations" PASS
  else
    row AC7 "this ticket's rules are in scope" "the surfaces' own rules" \
      "no rule names a new surface" FAIL
  fi
  equals AC7 "the sheet states the literals the surfaces wear" "" \
    "$(printf '%s\n' "$CT_LITS" | while IFS= read -r L; do
        [ -n "$L" ] || continue
        printf '%s\n' "$SHEET_LITS" | grep -qxF -- "$L" || printf ' %s' "$L"
      done | sed 's/^ //')"
  USED=$(printf '%s\n' "$COLOUR_TSV" | grep -oE 'var\(--[a-z0-9-]+\)' \
    | sed -e 's/^var(//' -e 's/)$//' | sort -u)
  USED_N=$(printf '%s\n' "$USED" | grep -c '' | tr -d ' ')
  if [ "$USED_N" -gt 0 ]; then
    row AC7 "the colour witness reads tokens" "tokens read from the surfaces" \
      "$USED_N tokens in $DECL_N declarations" PASS
  else
    row AC7 "the colour witness reads tokens" "tokens read from the surfaces" \
      "the surfaces carry no colour declaration" FAIL
  fi
  NOINK=$(printf '%s\n' "$COLOUR_TSV" \
    | grep -v 'var(--' \
    | grep -vE ':[ \t]*(transparent|inherit|initial|unset|none|currentColor)[ \t]*$' \
    | grep -vE 'rgba?\(' | tr '\n' ' ')
  equals AC7 "every colour ink is a token, a sheet literal, or a keyword" "" "${NOINK% }"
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
  equals AC7 "every colour token is a chief-linear colour" "" "${Foreign# }"
  equals AC7 "light and dark both define the tokens the surfaces wear" "" "${Both# }"
fi
# Colour stays in the status icons: the surfaces' own rules state no status
# colour token, and the icon's colour rides the shared glyph carrier.
for TK in --run --stall --stop --ok --wait; do
  HITS=$(printf '%s\n' "$CT_TSV" | grep -cF -- "var($TK)" | tr -d ' ')
  equals AC7 "no new surface paints the status token $TK" "0" "$HITS"
done
for D in ".today-count" ".today-lines" "a.line" ".today-now" ".phone-halt-card" \
         ".phone-halt-actions" ".chat-ctx" ".chat-chip" ".node-chip" \
         ".phone-running-strip" ".detail-phone-back"; do
  has AC7 "the sheet defines $D" "$CSS" "$D"
done
has AC7 "dark restates the digest row" "$CSS" "body.dark a.line:hover"
has AC7 "dark restates the halt card" "$CSS" "body.dark .phone-halt-card"
has AC7 "dark restates the running strip" "$CSS" "body.dark .needs-now"
has AC7 "dark restates the sheet" "$CSS" "body.dark[data-screen=\"mobile\"] .detail"

# ---------------------------------------------------------------------------
section "AC8 — the render set: 4 views × light/dark, bytes only"

# The four views the ticket changes: Chat and Today at 1440x900, the phone's
# Needs-you page and its run-detail sheet at 390x844.
if [ "$RENDERS" != "1" ]; then
  row AC8 "the render set" "8 PNGs, 1440x900 and 390x844" "skipped (CHIEF_CT_RENDERS=0)" SKIP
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
    IO="$ROOT/.cache/docker-io/test-chief-chat-today"
    if ! mkdir -p "$IO"; then
      row AC8 "the render lane stages" "$IO is writable" "cannot create $IO" FAIL
    elif ! mkdir -p "$RENDER_DIR"; then
      row AC8 "the render lane writes" "$RENDER_DIR is writable" "cannot create $RENDER_DIR" FAIL
    else
      if ! find "$IO" -mindepth 1 -maxdepth 1 -exec rm -rf {} +; then
        row AC8 "the render lane clears its I/O folder" "$IO is emptied" "cannot clear $IO" FAIL
      fi
      printf 'rendering into %s (bytes only: file, size, IHDR, md5sum)\n' "$RENDER_DIR"
      # <screen> <dir> <window> <crop> <open> — the desktop shots ride the
      # 1440x1043 window (a 1440x900 viewport); the phone shots ride the
      # 390 px frame at 500x990 and crop to the frame's own rows.
      run_phone_shot() { # <staged-dir> <screen> <theme> <open> <user>
        local sd=$1 scr=$2 th=$3 op=$4 us=$5
        local url="file:///work/frame-phone.html?theme=$th"
        [ -n "$op" ] && url="$url&open=$op"
        "$DOCKER_BIN" run --rm --network=none --user "$us" --read-only --tmpfs /tmp \
          -e HOME=/tmp -v "$sd:/work" "$IMAGE" \
          chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
          --allow-file-access-from-files --user-data-dir=/tmp/p \
          --window-size=500,990 --virtual-time-budget=4000 \
          --screenshot="/work/$scr-$th-cap.png" \
          "$url" >"$IO/$scr-$th.log" 2>&1
        [ -s "$sd/$scr-$th-cap.png" ]
      }
      render_view() { # <screen> <out-name> <desktop|phone> <open>
        local scr=$1 out=$2 kind=$3 op=$4
        local SD="$IO/$scr" W H
        if ! bash "$CONF/stage.sh" render "$scr" "$SD" >"$IO/stage.log" 2>&1; then
          sed -n '1,10p' "$IO/stage.log" >&2
          row AC8 "stage $scr" "the page stages" "stage.sh failed" FAIL
          return
        fi
        if [ "$kind" = phone ]; then W=390; H=844; else W=1440; H=900; fi
        for TH in light dark; do
          CAP="$SD/$scr-$TH-cap.png"
          PNG="$RENDER_DIR/$out-$TH.png"
          if [ "$kind" = phone ]; then
            if ! run_phone_shot "$SD" "$scr" "$TH" "$op" \
              "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
              && grep -q "Permission denied" "$IO/$scr-$TH.log" 2>/dev/null; then
              # A rootless daemon maps the host uid to a subuid, which the
              # capture mount denies. Inside such a container, root is the
              # daemon's owner — one retry, only for that cause.
              run_phone_shot "$SD" "$scr" "$TH" "$op" "0:0"
            fi
          elif ! run_shot "$SD" "$scr" "$TH" "$op" "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
            && grep -q "Permission denied" "$IO/$scr-$TH.log" 2>/dev/null; then
            run_shot "$SD" "$scr" "$TH" "$op" "0:0"
          fi
          if [ -s "$CAP" ]; then
            if bash "$CROP" "$CAP" "$PNG" "$W" "$H" >"$IO/crop.log" 2>&1; then
              KIND=$(file -b "$PNG")
              SIZE=$(wc -c <"$PNG" | tr -d ' ')
              DIM=$(ihdr "$PNG")
              case "$KIND" in *PNG*) PNGOK=1 ;; *) PNGOK=0 ;; esac
              if [ "$DIM" = "${W}x${H}" ] && [ "$PNGOK" = "1" ] && [ "$SIZE" -gt 20000 ]; then
                row AC8 "$out ($TH)" "PNG ${W}x${H}, bytes" "$DIM, $SIZE B" PASS
              else
                row AC8 "$out ($TH)" "PNG ${W}x${H}, bytes" "$KIND $DIM, $SIZE B" FAIL
              fi
            else
              sed -n '1,6p' "$IO/crop.log" >&2
              row AC8 "$out ($TH)" "the crop to ${W}x${H}" "crop-shot.sh failed" FAIL
            fi
          else
            sed -n '1,8p' "$IO/$scr-$TH.log" >&2
            row AC8 "$out ($TH)" "chromium writes a capture" "chromium wrote none" FAIL
          fi
        done
      }
      render_view Chat Chat desktop ""
      render_view Today Today desktop ""
      render_view PhoneNeeds phone-needs phone ""
      render_view PhoneDetail phone-run-detail phone "sheet"
      for PAIR in "Chat Chat" "Today Today" "phone-needs PhoneNeeds" \
                  "phone-run-detail PhoneDetail"; do
        OUT=${PAIR% *}
        L="$RENDER_DIR/$OUT-light.png"
        D="$RENDER_DIR/$OUT-dark.png"
        if [ -f "$L" ] && [ -f "$D" ]; then
          ML=$(md5 "$L"); MD=$(md5 "$D")
          if [ "$ML" != "$MD" ]; then
            row AC8 "$OUT light differs from dark" "two distinct paints" \
              "${ML:0:8}/${MD:0:8}" PASS
          else
            row AC8 "$OUT light differs from dark" "two distinct paints" "identical md5" FAIL
          fi
        else
          row AC8 "$OUT light differs from dark" "two distinct paints" "a PNG is missing" FAIL
        fi
      done
      if git -C "$ROOT" status --porcelain | grep -qE '\.png$'; then
        row AC8 "no PNG lands in the repo" "the render dir only" "a PNG is in git status" FAIL
      else
        row AC8 "no PNG lands in the repo" "the render dir only" "$RENDER_DIR" PASS
      fi
    fi
  fi
fi

# ---------------------------------------------------------------------------
section "AC9 — the Go pins carry the new markup and the lane is wired"

if [ "$RUNGO" != "1" ]; then
  row AC9 "the Go pin set" "ok" "skipped (CHIEF_CT_GO=0)" SKIP
elif ! command -v go >/dev/null 2>&1; then
  row AC9 "the Go pin set" "ok" "no go toolchain" FAIL
else
  GOSEL='^(TestTheServedRowCarriesTheShippedVersion|TestTheServedRowCarriesTheLifecycleRows|TestTheDigestReadServesTheDaysDecisionCards|TestTheTodayDigestPaintsTheDayCounts|TestTheTodayViewAsksForTheDigestRead|TestTheTodayDigestReadsOneZone|TestTheChatThreadReturnsToItsReadingPosition|TestTheRoundOneQualityLaws|TestTheStagedDigestFoldMirrorsTheServedDayReading|TestTheDigestLinksIntoTheSurfacesThatOwnThem|TestTheChatViewShipsNoDrawerPopover|TestThePhoneRailIsTheOneBottomRail|TestTheHomeAtPhoneWidthIsTheMobileArtboard)$'
  GOOUT=$(cd "$PLANE" && go test ./chief ./cmd/chiefd -count=1 -run "$GOSEL" -v 2>&1)
  GOT=$(printf '%s\n' "$GOOUT" | tail -1)
  # Every named pin must actually run: a selector that names no test passes the
  # go tool and pins nothing.
  NRUN=$(printf '%s\n' "$GOOUT" | grep -c '^=== RUN')
  NWANT=$(printf '%s' "${GOSEL#^(}" | tr -d ')$' | tr '|' '\n' | grep -c .)
  if printf '%s\n' "$GOOUT" | grep -qE '^(ok|PASS)[[:space:]]' \
    && ! printf '%s\n' "$GOOUT" | grep -q 'no tests to run' \
    && [ "$NRUN" -ge "$NWANT" ]; then
    row AC9 "go test -run the CDT-872 pins" "$NWANT pins run, all ok" "$NRUN run, $GOT" PASS
  else
    printf '%s\n' "$GOOUT" | tail -25 >&2
    row AC9 "go test -run the CDT-872 pins" "$NWANT pins run, all ok" "$NRUN run, $GOT" FAIL
  fi
fi
has AC9 "the lane is wired into the plane's suite" "$PLANE/test.sh" "test-chief-chat-today.sh"
has AC9 "the geometry witnesses moved to the chips" "$GEOMETRY" 'chat-mention-chips-are-picks'
hasnt AC9 "the geometry lane names no retired chat list" "$GEOMETRY" 'chat-run-list-item'
has AC9 "the deep-link lane drives the chip" "$DLTEST" \
  'rowSel("chat-mentions", "chat-chip", CARD)'
has AC9 "the deep-link lane proves the page's digest read" "$DLTEST" \
  'GET /v1/runs?digest=today'
hasnt AC9 "the deep-link lane names no retired chat list" "$DLTEST" 'chat-run-list'
has AC9 "the render boot seeds the phone screens" "$RENDERBOOT" 'PhoneNeeds: "triage", PhoneDetail: "runs"'
has AC9 "the phone frame proves the rail" "$FRAMEPHONE" 'data-conf="sidebar-link"'
hasnt AC9 "the phone frame names no retired glass menu" "$FRAMEPHONE" 'mobile-nav'

# ---------------------------------------------------------------------------
section "AC10 — the scope stays this ticket's surfaces"

hasnt AC10 "no run-detail panel surface ships" "$INDEX" 'detail-panel'
hasnt AC10 "no run-detail panel painter ships" "$APP" 'detailPanel'
hasnt AC10 "no run-ticket bar surface ships" "$INDEX" 'run-ticket-bar'
hasnt AC10 "no run-ticket bar painter ships" "$APP" 'runTicketBar'
has AC10 "the run detail stays the one overlay" "$INDEX" 'id="detail-scrim"'
has AC10 "Run a ticket stays the one dialog" "$INDEX" 'id="run-ticket-backdrop"'
count_is AC10 "one run-detail dialog ships" "$INDEX" 'role="dialog"' 2
count_is AC10 "the page ships seven view roots" "$INDEX" 'data-conf="view-root"' 7
hasnt AC10 "no sibling page is added" "$GO_WEB" '"/settings"'
hasnt AC10 "no sibling page is added to the rail" "$INDEX" 'id="nav-settings"'

printf '\nchief-chat-today: %d row(s) pass, %d fail\n' "$PASS" "$FAILS"
[ "$FAILS" -eq 0 ] || exit 1
echo "chief-chat-today: PASS — Chat, Today, and the phone hold (AC1-AC10)"
