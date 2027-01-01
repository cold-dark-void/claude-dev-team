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
MOCK="$ROOT/docs/mockups/chief-journey"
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
has AC1 "the thread mounts" "$MOCK/chat.html" '<div class="thread">'
has AC1 "the composer mounts" "$MOCK/chat.html" '<div class="composer">'
has AC1 "the composer's field mounts" "$MOCK/chat.html" '<input class="in"'
has AC1 "the context column mounts" "$MOCK/chat.html" '<div class="ctx">'
has AC1 "the mention column mounts" "$MOCK/chat.html" 'This thread mentions'
has AC1 "the node facts mount" "$MOCK/chat.html" '<div class="kv">'
has AC1 "the column heads the mentions" "$MOCK/chat.html" 'This thread mentions'
# DRIVER-RULING-904-RENDER-1 (D7) amends CDT-904 AC13: the node is one row of
# the same two-column grid the Hosts, Slots, and Model rows ride — a heading
# carrying the value inline laid "Node" out beside its label while every other
# fact sat in columns.
has AC1 "the node is a row of the fact grid" "$APP" \
  'pair(dl, "Node", chiefdHostname);'
in_body AC1 "the grid is emptied before the rows are painted" renderChatNodeFacts \
  'dl.replaceChildren();'
hasnt AC1 "no heading carries the node value inline" "$MOCK/chat.html" 'id="chat-node-name"'
count_is AC1 "the node is named once in the column" "$APP" 'pair(dl, "Node", ' 1
has AC1 "the slot fact shows live use rather than history" "$APP" \
  'function slotUseReading'
has AC1 "live slot use reads only held ledger rows" "$APP" \
  'function heldQueueSlots()'
hasnt AC1 "released ledger rows do not count as held" "$APP" \
  's.granted === true'
has AC1 "host capacity comes from slot grant intent" "$APP" \
  'host_cap'
has AC1 "the chat context restores the mockup spacing" "$CSS" \
  'margin-top:20px'
hasnt AC1 "the slot fact prints no granted/released history" "$APP" \
  ' granted · '

# The rail is gone: the head, the list, and its painter left with it.
hasnt AC1 "the runs rail head is gone" "$MOCK/chat.html" 'id="chat-runs"'
hasnt AC1 "the runs list container is gone" "$MOCK/chat.html" 'chat-run-list'
hasnt AC1 "the rail's painter is gone" "$APP" 'renderChatRuns'
hasnt AC1 "no rail row class survives" "$CSS" '.chat-run-row'
hasnt AC1 "no rail key class survives" "$CSS" '.chat-run-key'

# Chat carries no runs-list region: the marker belongs to the Runs page alone.
RUNS_REGION_N=$(grep -cF 'data-region="runs-list"' "$MOCK/runs-list.html")
equals AC1 "one runs-list region ships, on Runs" "1" "$RUNS_REGION_N"
count_is AC1 "the Chat section carries no runs-list region" "$MOCK/chat.html" 'data-region="runs-list"' 0
count_is AC1 "the Chat section mounts no run list" "$MOCK/chat.html" 'chat-run-list' 0

# The chip: a run link with one state icon, the key cell, and one reason line.
in_body AC1 "chatRunChip: runLink('chat-chip', r.run_id)" chatRunChip 'runLink("chat-chip", r.run_id)'
in_body AC1 "chatRunChip: data-conf='chat-run-chip'" chatRunChip 'data-conf="chat-run-chip"'
in_body AC1 "chatRunChip: stateIconNode(r)" chatRunChip 'stateIconNode(r)'
in_body AC1 "chatRunChip: el('span', 'chat-chip-key', runKey(r))" chatRunChip 'el("span", "chat-chip-key", runKey(r))'
in_body AC1 "chatRunChip: chatChipWhy(r)" chatRunChip 'chatChipWhy(r)'
in_body AC1 "renderChatContext: renderChatNodeFacts(rows)" renderChatContext 'renderChatNodeFacts(rows)'
in_body AC1 "renderChatNodeFacts: the node row carries the served host" renderChatNodeFacts \
  'pair(dl, "Node", chiefdHostname);'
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

has AC2 "the digest head mounts" "$MOCK/today.html" '<main><header>'
# DRIVER-RULING-904-RENDER-1 (D2) retires the foot's day/run reading: the rail's
# foot is ONE line — the live dot, the served chiefd version, and the collapse
# control, with the node name in the title. The date, the run summary, and the
# Now-counts leave the desktop foot.
has AC2 "the rail foot is one row" "$MOCK/today.html" '<div class="foot">'
hasnt AC2 "the foot carries no day/run reading" "$MOCK/today.html" 'id="timeline-count'
has AC2 "the version's tooltip names the node" "$APP" 'foot.title = host();'
has AC2 "the count row mounts" "$MOCK/today.html" '<div class="counts">'
has AC2 "the halts section names itself" "$MOCK/today.html" '<div class="sh">Needs an answer</div>'
has AC2 "the decisions section names itself" "$MOCK/today.html" '<div class="sh">Decisions answered today</div>'
has AC2 "the ships section names itself" "$MOCK/today.html" '<div class="sh">Ships that landed</div>'
has AC2 "the working section names itself" "$MOCK/today.html" '<div class="sh">Working now</div>'
hasnt AC2 "the phone runs list is gone" "$MOCK/today.html" 'summary-runlist'
hasnt AC2 "no band hand-off survives" "$CSS" '.summary-show-'
hasnt AC2 "no runs list survives in the script" "$APP" 'summary-runlist'
RUNS_REGION_T=$(grep -cF 'data-region="runs-list"' "$MOCK/today.html")
equals AC2 "Today carries no runs-list region" "0" "$RUNS_REGION_T"

# DRIVER-RULING-904-RENDER-1 (D6) retires the counts' own lifecycle walk: the
# counters, the headline, and the sections read ONE set of rows, so a page cannot
# say "3 Shipped" over a section that says no ship landed. The four words are the
# shipped table; each count is its section's own length.
has AC2 "the count words are the shipped table" "$APP" \
  'const TODAY_COUNTS = ['
for K in needs working ships decisions; do
  has AC2 "the count table carries $K" "$APP" ", \"$K\"],"
done
in_body AC2 "renderTodayCounts: the count is the section's length" renderTodayCounts \
  'String(counts[key].length)'
in_body AC2 "renderTodayCounts: one loop over the count table" renderTodayCounts \
  'for (const [word, key] of TODAY_COUNTS) {'
in_body AC2 "renderSummary folds the four sets once" renderSummary \
  'const counts = { needs, working, ships, decisions };'
for CALL in 'renderTodayCounts(counts);' 'renderTodayHalts(needs);' \
            'renderTodayDecisions(decisions);' 'renderTodayShips(ships);' \
            'renderTodayNow(working);'; do
  in_body AC2 "renderSummary paints $CALL" renderSummary "$CALL"
done
in_body AC2 "the headline counts the same working set" renderSummary \
  'summaryHeadline(working.length, needs.length)'
hasnt AC2 "the counts keep no second walk" "$APP" "function dayCounts(rows"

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
# D6: the section reads todayDecisionRows — the day's cards, deduped on the row's
# words, so the same answer painted three times collapses to one line — and the
# record's token (`decided_by operator`) reads "by you".
in_body AC2 "todayDecisionRows walks the served cards" todayDecisionRows 'for (const card of (r.today_cards || []))'
in_body AC2 "todayDecisionRows keeps the day's cards" todayDecisionRows 'if (stampDay(card.ts) === day) candidates.push([r, card]);'
in_body AC2 "todayDecisionRows sorts the day's cards newest-first" todayDecisionRows 'candidates.sort((a, b) => (Date.parse(b[1].ts) || 0) - (Date.parse(a[1].ts) || 0)'
in_body AC2 "todayDecisionRows dedupes the identical row" todayDecisionRows 'if (seen.has(words)) continue;'
in_body AC2 "todayDecisionRows' words name the answer" todayDecisionRows 'card.gate, card.decision,'
in_body AC2 "todayDecisionRows words who answered" todayDecisionRows 'decidedByWords(card.decided_by)'
in_body AC2 "renderTodayDecisions paints the deduped set" renderTodayDecisions 'for (const [r, card] of shown)'
in_body AC2 "who answered reads in words on the row" renderTodayDecisions 'decidedByWords(card.decided_by)'
has AC2 "the answerer's token becomes words" "$APP" 'if (by === "operator") return "by you";'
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
in_body AC2 "the foot's tooltip is the node's one reading" renderRailStatus \
  '$("conn").title = reading;'
in_body AC2 "the version shares that tooltip" renderRailStatus \
  '$("brand-version").title = reading;'
in_body AC2 "the node reading is one joined line" nodeLineText \
  'return factLine([chiefdHostname, up]);'
out_of_body AC2 "the foot paints no day clause on the line" renderRailStatus \
  'timelineDateWords'
in_body AC2 "todayStamp rides the shipped UTC clock" todayStamp 'return stallClock(ts);'

# Ships carry the version read out of the release commit subject on master. The
# filter is the served shipped mark, never the version token: a release subject
# that names no version keeps its row and shows no version cell (AC2's honest
# absence). The day the row lands is the release-watch episode stamp.
# D6: the ships set is read once, by todayShipRows, and the counter and the
# section ride that same set.
in_body AC2 "todayShipRows: the filter reads shipped rows and versions" todayShipRows \
  'if (!(r.shipped === true || r.shipped_version)) continue;'
in_body AC2 "todayShipRows: no ship the record dates elsewhere lands" todayShipRows \
  'if (!at || stampDay(at) !== day) continue;'
in_body AC2 "renderTodayShips paints the section's own set" renderTodayShips \
  'const shown = shipped.slice(0, TODAY_FINISHED_ROWS);'
in_body AC2 "renderTodayShips: id: r.shipped_version" renderTodayShips 'id: r.shipped_version'
in_body AC2 "a ship with no version words the key, not the absence" renderTodayShips \
  '{ id: runKey(r), ti: runSubject(r) || runKey(r) }'
in_body AC2 "renderTodayShips: the release stamp words the row's time" renderTodayShips \
  'todayStamp(r.shipped_ts || runAgeSourceTS(r))'
has AC2 "the master-log reader returns the version" "$GO_CHIEF/ship.go" \
  'func (c *Chief) masterReleaseForTicket(ticket string) masterRelease {'
in_go AC2 "the release read names the ticket" "$GO_CHIEF/ship.go" releaseNamedIn \
  'named.MatchString(cm.Subject)'
in_go AC2 "the release read cuts the version token" "$GO_CHIEF/ship.go" releaseNamedIn \
  'masterVersionRE.FindString(cm.Subject)'
in_go AC2 "the naming test is word-bounded" "$GO_CHIEF/ship.go" releaseNamedIn \
  '`\b` + regexp.QuoteMeta(ticket) + `\b`'
in_go AC2 "the release read cuts the commit stamp" "$GO_CHIEF/ship.go" masterLogOf \
  '--format=%H%x09%cI%x09%s'
in_go AC2 "the master-log reader delegates to that read" "$GO_CHIEF/ship.go" readMasterLog \
  'c.masterLogOf(ctx, root, ref)'
in_go AC2 "the stamp lands in the record's UTC" "$GO_CHIEF/ship.go" releaseStamp \
  'journal.FormatTS(t)'
has AC2 "the row serves the version" "$GO_CHIEF/chief.go" 'ShippedVersion string'
has AC2 "the row serves the ship day" "$GO_CHIEF/chief.go" 'ShippedTS string'
has AC2 "the version rides the shipped mark" "$GO_CHIEF/boardcache.go" \
  'rel := c.masterReleaseForTicket(st.Ticket)'
has AC2 "the day rides the same read" "$GO_CHIEF/boardcache.go" \
  'rs.ShippedVersion, rs.ShippedTS = rel.Version, rel.TS'

# The open halts ride the served needs_operator rows; Working now is a compact count.
in_body AC2 "renderSummary: const needs = summaryNeedsRows(rows);" renderSummary 'const needs = summaryNeedsRows(rows);'
in_body AC2 "renderTodayHalts words the short halt reason" renderTodayHalts \
  'shortHaltReason(r)'
in_body AC2 "renderTodayHalts marks the one-line reason" renderTodayHalts 'markShortReason'
in_body AC2 "renderTodayHalts: stateForm(r, 'triage')" renderTodayHalts 'stateForm(r, "triage")'
in_body AC2 "renderTodayNow: compact working count" renderTodayNow \
  '`${working.length} ${working.length === 1 ? "run" : "runs"} working`'
in_body AC2 "renderTodayNow: compact Timeline link" renderTodayNow \
  'el("a", "today-now-link", OPEN_TIMELINE)'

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
has AC3 "Open the halts links to Needs you" "$MOCK/today.html" \
  '<a class="b" href="/needs">Open the halts'
in_body AC3 "renderTodayNow: link.href = '/runs?view=timeline';" renderTodayNow 'link.href = "/runs?view=timeline";'
has AC3 "the stanza's link rides the mode switch" "$APP" '$("summary-working").addEventListener("click"'
has AC3 "the stanza sets the timeline mode" "$APP" 'runsMode = "timeline";'
# No Today row paints a runs list and none opens a full-page run detail: the
# rows are anchors the page opens through the one overlay seam.
in_body AC3 "todayLine: el('a', \`line \${className}\`)" todayLine 'el("a", `line ${className}`)'
out_of_body AC3 "todayLine: el('button'" todayLine 'el("button"'
out_of_body AC3 "renderTodayShips: runsRows(" renderTodayShips 'runsRows('
out_of_body AC3 "renderTodayHalts: runsRows(" renderTodayHalts 'runsRows('

# ---------------------------------------------------------------------------
section "AC4 — at 390 px the rail is one bottom rail and the detail is a sheet"

hasnt AC4 "the glass menu opener is gone" "$MOCK/phone-needs.html" 'id="mobile-nav"'
hasnt AC4 "the glass menu list is gone" "$MOCK/phone-needs.html" 'id="mobile-nav-menu"'
hasnt AC4 "no glass menu item style survives" "$CSS" '.mobile-nav-item'
hasnt AC4 "the menu's opener painter is gone" "$APP" 'updateMobileNav'
hasnt AC4 "the menu's current-row mark is gone" "$APP" 'markMobileNavCurrent'
hasnt AC4 "the menu's opener verb is gone" "$APP" 'setMobileNav'

# One rail, four rows, in the rail's order, marked by the shipped law.
RAIL_IDS=$(awk '/<div class="rail">/,/<\/div>/' "$MOCK/phone-needs.html" \
  | grep -oE 'href="/(needs|runs|chat|today)"' | sed 's/href="\///; s/"//' | tr '\n' ' ')
equals AC4 "the rail ships its four rows in order" "needs runs chat today " "$RAIL_IDS"
has AC4 "the rail names the home row" "$MOCK/phone-needs.html" '>Needs you</a>'
has AC4 "the rail marks the current row" "$APP" 'link.classList.add("on"); link.setAttribute("aria-current", "page");'
has AC4 "the rail clears the other rows" "$APP" 'link.classList.remove("on"); link.removeAttribute("aria-current");'

# The phone's rail is that rail, laid out as one fixed bottom bar.
has AC4 "the phone rail is the fixed bar" "$CSS" 'body[data-screen="mobile"] .rail{'
BAR_BLOCK=$(printf '%s\n' "$(css_decls "$CSS")" | awk -F'\t' '$1 == "body[data-screen=\"mobile\"] .rail"')
for D in "position: fixed" "left: 0" "right: 0" "bottom: 0"; do
  if printf '%s\n' "$BAR_BLOCK" | grep -qF -- "$D"; then
    row AC4 "the phone bar states $D" "the declaration" "found" PASS
  else
    row AC4 "the phone bar states $D" "the declaration" "absent" FAIL
  fi
done
has AC4 "the bar rows sit in a row" "$CSS" 'body[data-screen="mobile"] .rail a{'
has AC4 "the current row reads as current" "$CSS" \
  'body[data-screen="mobile"] .rail a.on{'
has AC4 "the page pays the bar's height" "$CSS" \
  'body[data-screen="mobile"] .gap{height:120px}'

# The run detail at phone width: the sheet over the dimmed list, with ‹ Runs.
has AC4 "the sheet is the overlay's own box" "$CSS" 'body[data-screen="mobile"][data-run-detail="open"] .sheet{'
has AC4 "the scrim stays behind the sheet" "$CSS" 'body[data-screen="mobile"][data-run-detail="open"] .dim{'
has AC4 "the rail rides above the scrim" "$CSS" \
  'body[data-screen="mobile"][data-run-detail="open"] .rail{'
has AC4 "the rail keeps its top stacking order" "$CSS" 'padding:8px 0 10px;z-index:3'
has AC4 "the visible sheet head carries the way back" "$MOCK/phone-run-detail.html" 'class="b g" data-back href="/runs"'
has AC4 "the visible way back names Runs" "$MOCK/phone-run-detail.html" '>‹ Runs</a>'
equals AC4 "the visible sheet carries the five tabs" 5 "$(grep -o 'data-tab=' "$MOCK/phone-run-detail.html" | wc -l)"
count_is AC4 "the visible sheet carries the action row once" "$MOCK/phone-run-detail.html" 'class="acts"' 1

# The phone sheet's layout laws (driver ruling DRIVER-RULING-872-RENDER-1): the
# sheet is full-bleed, the head crumb truncates the title on one line beside
# ‹ Runs, Send shares the field's row, and the verbs stay in one row.
phone_decl_has() { # <selector> <declaration>
  if printf '%s\n' "$(css_decls "$CSS")" | awk -F'\t' -v s="$1" '$1 == s { print $2 }' \
    | grep -qxF -- "$2"; then return 0; fi
  grep -F -- "$1" "$CSS" | tr -d ' ' | grep -qF -- "$(printf '%s' "$2" | tr -d ' ')"
}
for D in "padding: 12px 16px" "left: 0" "right: 0" "top: 104px" "bottom: 74px"; do
  if phone_decl_has 'body[data-screen="mobile"][data-run-detail="open"] .sheet' "$D"; then
    row AC4 "the phone sheet states $D" "the declaration" "found" PASS
  else
    row AC4 "the phone sheet states $D" "the declaration" "absent" FAIL
  fi
done
# The phone sheet keeps its approved header, tab, and action rows in the
# phone-run-detail.html layout.
for PAIR in 'body[data-screen="mobile"][data-run-detail="open"] .sh-h|display: flex' \
            'body[data-screen="mobile"][data-run-detail="open"] .tabs|display: flex' \
            'body[data-screen="mobile"][data-run-detail="open"] .tabs span|white-space: nowrap' \
            '.acts|display: flex'; do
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

# The visible phone template carries the head, summary, halt verbs, and no
# full-width ticket bar; the rendered-DOM lane checks the app against it.
has AC5 "the visible phone head carries its node chip" "$MOCK/phone-needs.html" '<span class="chip">wsl-node</span>'
has AC5 "the visible phone summary carries its running strip" "$MOCK/phone-needs.html" '2 running · 1 suspended · 3 ships landed'
has AC5 "the visible phone halt card carries its verbs" "$MOCK/phone-needs.html" 'data-action="answer"'
count_is AC5 "the visible phone has no full-width ticket bar" "$APP" '<div class="bar">' 0

# ---------------------------------------------------------------------------
section "AC6 — routes and deep links hold (chiefd on loopback)"

if [ "$LIVE" != "1" ]; then
  row AC6 "the served route table" "200 / 404 as listed" "skipped (CHIEF_CT_LIVE=0)" SKIP
elif ! command -v go >/dev/null 2>&1; then
  row AC6 "the served route table" "200 / 404 as listed" "no go toolchain" FAIL
else
  WORK=$(mktemp -d "${TMPDIR:-/tmp}/chief-chat-today.XXXXXX") \
    || die "cannot create a temp dir under ${TMPDIR:-/tmp}"
  chiefd_install_trap
  if ! ( cd "$PLANE" && CGO_ENABLED=0 go build -o "$WORK/chiefd" ./cmd/chiefd ) \
    >"$WORK/build.log" 2>&1; then
    sed -n '1,20p' "$WORK/build.log" >&2
    row AC6 "chiefd builds" "the binary builds" "the build failed" FAIL
  else
    PORT=$(chiefd_free_port 22000 22899)
    chiefd_spawn_served "$WORK" "$PORT" "$WORK/journal.db" "$WORK/chiefd.log"
    # A bounded start with a deadline: every path out of this loop leaves it.
    # A URL that answers while this lane's chiefd is already gone is a foreign
    # server on the port, and the served rows never read it.
    chiefd_wait_ready "$PORT"
    if [ "$READY" != "1" ]; then
      sed -n '1,10p' "$WORK/chiefd.log" >&2
      row AC6 "chiefd serves on loopback" "the API answers" "$CHIEFD_READY_NOTE" FAIL
      chiefd_stop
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
      chiefd_stop
    fi
  fi
fi

# The router's own map, and the route table's shape.
has AC6 "the alias table names Today" "$GO_WEB" '"/summary": "/today", "/triage": "/needs"'
has AC6 "the view table names Chat" "$GO_WEB" '"/timeline", "/chat", "/console", "/route"}'
has AC6 "the run paths keep their tabs" "$GO_WEB" 'return !hasTail || tail == "output" || tail == "events"'
has AC6 "the in-place redirect is the page's" "$APP" 'history.replaceState'

# ---------------------------------------------------------------------------
# SPEC-064 AC13/AC14 (the CDT-904 fold on SPEC-056 § "### CDT-872"): Chat names
# the node once, words every chip tail, and paints one column; a Today section
# with nothing in it says so in words.
section "AC13 — the node is named once, every chip tail means something, Chat is one column"

# D7: the node rides the grid, so its label and value sit on the same columns as
# Hosts and Model. The name is painted once, as the grid's first row.
in_body AC13 "the node's row carries the served hostname" renderChatNodeFacts \
  'pair(dl, "Node", chiefdHostname);'
in_body AC13 "the grid's rows share one pair painter" renderChatNodeFacts \
  'pair(dl, "Hosts", hosts.join(" · "));'
hasnt AC13 "no heading carries the node value inline" "$MOCK/chat.html" 'id="chat-node-name"'
in_body AC13 "a ticket-less run's chip carries its derived title and state" chatChipWhy \
  'if (!r.ticket) return factLine([ticketlessTitle(r), stateForm(r, "triage")]);'
CHIP_TITLE_LINE=$(body_of "$APP" chatChipWhy | grep -nF 'if (!r.ticket)' | cut -d: -f1)
CHIP_HALT_LINE=$(body_of "$APP" chatChipWhy | grep -nF 'if (isHaltKey' | cut -d: -f1)
if [ -n "$CHIP_TITLE_LINE" ] && [ -n "$CHIP_HALT_LINE" ] && [ "$CHIP_TITLE_LINE" -lt "$CHIP_HALT_LINE" ]; then
  row AC13 "a ticket-less chip takes its title before halt wording" "title before halt" "ordered" PASS
else
  row AC13 "a ticket-less chip takes its title before halt wording" "title before halt" "halt first" FAIL
fi
in_body AC13 "a ticket-less chat card carries its derived title" chatRunCard \
  'factLine([runSubjectLine(r), boardStateText(r)])'
in_body AC13 "a ticket-less run's chip takes its state word" chatChipWhy \
  'return phaseOrElse(r, () => chatStateWord(r));'
in_body AC13 "the chip phase fallback reads the shared cell" phaseOrElse \
  'const phase = phaseCell(r, false);'
in_body AC13 "a halt chip names the halt in words" chatChipWhy \
  'return haltReasonWords(r.halt.reason);'
hasnt AC13 "no chip compounds the ad hoc key with a phase word" "$APP" 'ad hoc ${'
has AC13 "one Chat column: the thread and composer take the pane's width" "$CSS" \
  'body[data-view="chat"][data-screen="desktop"] .thread{flex:1'
has AC13 "the phone uses the one-column phone shell" "$CSS" \
  'body[data-screen="mobile"] .rail{position:fixed'
hasnt AC13 "the Chat subline's dead rule is gone" "$CSS" '.chat-sub {'
hasnt AC13 "the context column's dead note rule is gone" "$CSS" '.chat-ctx-note {'
hasnt AC14 "the digest's dead note rule is gone" "$CSS" '.today-note {'

section "AC14 — a Today section with nothing in it says so in words"

has AC14 "the digest's absences are one word table" "$APP" 'const SUMMARY_EMPTY = {'
in_body AC14 "the halts section words its absence" renderTodayHalts \
  'host.appendChild(el("p", "empty", todaySectionWords(SUMMARY_EMPTY.halts)));'
in_body AC14 "the decisions section words its absence" renderTodayDecisions \
  'todaySectionWords(SUMMARY_EMPTY.decisions)));'
in_body AC14 "the ships section words its absence" renderTodayShips \
  'host.appendChild(el("p", "empty", todaySectionWords(SUMMARY_EMPTY.ships)));'
in_body AC14 "the Working stanza words its absence in text" renderTodayNow \
  'el("span", "today-now-words",'
in_body AC14 "the stanza's absence is words on a line, not a box" renderTodayNow \
  'host.appendChild(el("span", "today-now-words",'
in_body AC14 "a read in flight words the line in its place" todaySectionWords \
  'if (pageRead.digest === READ_FLIGHT) return READ_WORDS.digest;'
in_body AC14 "a failed read words the line in its place" todaySectionWords \
  'if (pageRead.digest === READ_FAILED) return READ_EMPTY.digest;'
has AC14 "the Working stanza mounts as a text line" "$MOCK/today.html" \
  '<div class="sh">Working now</div><div class="box"'

# ---------------------------------------------------------------------------
# AC13's edges and AC14's empty sections are painted facts, so the lane measures
# them in the sanctioned container. The measure snippet is staged-only: it reads
# boxes off the shipped page and writes them into one <pre>; the checkout rides
# untouched.
section "AC13/AC14 (measured) — Chat's one column at 390 px, the shared edges at 1440 px, Today's empty lines"

if [ ! -x "$DOCKER_BIN" ] || ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC13 "the measured Chat column" "$IMAGE measures the page" \
    "the sanctioned container is absent" FAIL
elif [ -z "$ROOT" ]; then
  row AC13 "the measured Chat column" "the fixed container-I/O folder" "no git checkout" FAIL
else
  MIO="$ROOT/.cache/docker-io/test-chief-chat-today"
  mkdir -p "$MIO"
  MSD="$MIO/ac13"
  TSD="$MIO/ac14"
  if ! bash "$CONF/stage.sh" render Chat "$MSD" >"$MIO/ac13-stage.log" 2>&1; then
    sed -n '1,8p' "$MIO/ac13-stage.log" >&2
    row AC13 "the Chat page stages" "the page stages" "stage.sh failed" FAIL
  elif ! bash "$CONF/stage.sh" render Today "$TSD" >"$MIO/ac14-stage.log" 2>&1; then
    sed -n '1,8p' "$MIO/ac14-stage.log" >&2
    row AC14 "the Today page stages" "the page stages" "stage.sh failed" FAIL
  else
    cat > "$MSD/ct-measure.js" <<'SNIP'
(function () {
  "use strict";
  // The phone's true 390 px viewport rides frame-phone.html: chromium clamps
  // --window-size, so the frame's iframe is the 390 page. The probe runs inside
  // it and hands its reading to the frame's document, where --dump-dom sees it.
  function box(el) {
    if (!el) return null;
    var r = el.getBoundingClientRect();
    var cs = getComputedStyle(el);
    return { x: r.x, y: r.y, w: r.width, h: r.height,
      fd: cs.flexDirection, disp: cs.display };
  }
  function emit(text) {
    var doc = (window.parent && window.parent.document) ? window.parent.document : document;
    var old = doc.getElementById("ct-rows");
    if (old) old.parentNode.removeChild(old);
    var pre = doc.createElement("pre");
    pre.id = "ct-rows";
    pre.textContent = text;
    doc.body.appendChild(pre);
  }
  function paint() {
    // Inside frame-phone.html the page is the frame's document; on a plain
    // desktop dump it is the page itself.
    var f = window.frameElement ? null : cdt904Get("f");
    var d = (f && f.contentDocument) ? f.contentDocument : document;
    var w = (f && f.contentDocument) ? f.contentWindow : window;
    var out = { vw: w.innerWidth };
    var phone = w.innerWidth === 390;
    var host = cdt904QueryAll("div").find(function (n) {
      return n.style.position === "fixed" && n.style.top === "58px";
    }) || null;
    var cols = phone ? host : cdt904Query("main > .body");
    var pane = phone ? host : cdt904Query(".thread");
    var ctx = phone ? cdt904Query(".composer") : cdt904Query(".ctx");
    out.phone = phone;
    out.cols = box(cols);
    out.pane = box(pane);
    out.ctx = box(ctx);
    out.thread = box(pane);
    out.composer = box(cdt904Query(".composer"));
    out.mentions = box(phone ? null : ctx);
    out.sidebar = box(phone ? null : d.querySelector("aside"));
    out.scroll = { sw: d.documentElement.scrollWidth, cw: d.documentElement.clientWidth };
    emit(JSON.stringify(out));
  }
  function arm() { setTimeout(paint, 1200); }
  if (window.parent !== window) {
    // The frame's own page runs this snippet; report to the frame's document.
    window.addEventListener("load", arm);
  } else {
    window.addEventListener("load", function () {
      var f = cdt904Get("f");
      if (f) { f.addEventListener("load", arm); } else { arm(); }
    });
  }
})();
SNIP
    cat > "$TSD/ct-today.js" <<'SNIP'
(function () {
  "use strict";
  function emit(text) {
    var old = cdt904Get("ct-rows");
    if (old) old.parentNode.removeChild(old);
    var pre = document.createElement("pre");
    pre.id = "ct-rows";
    pre.textContent = text;
    document.body.appendChild(pre);
  }
  function paint() {
    var out = { sections: [] };
    var boxes = cdt904QueryAll(".wrap > .box");
    for (var i = 0; i < boxes.length; i++) {
      var box = boxes[i];
      var head = box.previousElementSibling;
      out.sections.push({
        label: head && head.classList.contains("sh") ? head.textContent.replace(/\s+/g, " ").trim() : "",
        box: true,
        rows: box.querySelectorAll(".line").length,
        empty: !!box.querySelector("p.t3"),
        words: (box.textContent || "").replace(/\s+/g, " ").trim().length,
        text: (box.textContent || "").replace(/\s+/g, " ").trim()
      });
    }
    emit(JSON.stringify(out));
  }
  window.addEventListener("load", function () { setTimeout(paint, 1200); });
})();
SNIP
    # The phone's true 390 px viewport is the conformance frame (chromium clamps
    # --window-size), so the 390 dump rides frame-phone.html.
    cp "$FRAMEPHONE" "$MSD/frame-phone.html"
    for D in "$MSD:ct-measure.js" "$TSD:ct-today.js"; do
      dir=${D%:*}; snip=${D##*:}
      sed -e "s#</body>#<script src=\"$snip\"></script></body>#" \
        "$dir/index.html" > "$dir/index.html.new" && mv "$dir/index.html.new" "$dir/index.html"
    done
    ct_dump() { # dir size outfile page
      "$DOCKER_BIN" run --rm --network=none --user "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
        --read-only --tmpfs /tmp -e HOME=/tmp -v "$1:/work" "$IMAGE" \
        chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
        --allow-file-access-from-files --user-data-dir=/tmp/p --window-size="$2" \
        --virtual-time-budget=4000 --dump-dom "file:///work/$3?theme=light" \
        >"$4" 2>"$4.stderr"
    }
    ct_read() { # dumpfile
      sed -n 's/.*<pre id="ct-rows">\([^<]*\)<\/pre>.*/\1/p' "$1" | head -1
    }
    ct_dump "$MSD" "1440,900" "index.html" "$MIO/chat-1440.dump"
    ct_dump "$MSD" "500,990" "frame-phone.html" "$MIO/chat-390.dump"
    ct_dump "$TSD" "1440,900" "index.html" "$MIO/today-1440.dump"
    D14=$(ct_read "$MIO/chat-1440.dump")
    D39=$(ct_read "$MIO/chat-390.dump")
    DT1=$(ct_read "$MIO/today-1440.dump")
    if [ -z "$D14" ] || [ -z "$D39" ]; then
      sed -n '1,8p' "$MIO/chat-390.dump.stderr" >&2
      row AC13 "the measured Chat column" "the snippet reports its boxes" \
        "no reading in the dump" FAIL
    else
      gqt() { printf '%s' "$1" | command jq -r "$2" 2>/dev/null; }
      VW=$(gqt "$D39" .vw)
      FD=$(gqt "$D39" '.cols.fd')
      DISP=$(gqt "$D39" '.cols.disp')
      SW=$(gqt "$D39" '.scroll.sw')
      CW=$(gqt "$D39" '.scroll.cw')
      PW=$(gqt "$D39" '.pane.w')
      PX=$(gqt "$D39" '.pane.x')
      if [ "$FD" = "column" ] || [ "$DISP" = "block" ]; then
        row AC13 "390 px: the Chat row stacks to one column" \
          "a one-column or block layout" "$FD/$DISP" PASS
      else
        row AC13 "390 px: the Chat row stacks to one column" \
          "a one-column or block layout" "$FD/$DISP" FAIL
      fi
      if awk -v w="$PW" -v vw="$VW" -v sw="$SW" -v cw="$CW" 'BEGIN { exit !(w >= vw - 1.5 && w > 300 && sw <= cw) }'; then
        row AC13 "390 px: the thread pane spans the phone content width" \
          "the pane is the view's width, not a 90 px sliver" "pane=${PW} vw=${VW}" PASS
      else
        row AC13 "390 px: the thread pane spans the phone content width" \
          "the pane is the view's width, not a 90 px sliver" "pane=${PW} vw=${VW}" FAIL
      fi
      PY=$(gqt "$D39" '.pane.y'); PH=$(gqt "$D39" '.pane.h')
      CY=$(gqt "$D39" '.ctx.y')
      if awk -v y="$CY" -v py="$PY" -v ph="$PH" 'BEGIN { exit !(y >= py && y < py + ph) }'; then
        row AC13 "390 px: the composer rides inside the phone column" \
          "inside the one-column host" "ctx.y=$CY host.y=$PY host.h=$PH" PASS
      else
        row AC13 "390 px: the composer rides inside the phone column" \
          "inside the one-column host" "ctx.y=$CY host.y=$PY host.h=$PH" FAIL
      fi
      TX=$(gqt "$D14" '.thread.x'); TW=$(gqt "$D14" '.thread.w')
      CX=$(gqt "$D14" '.composer.x'); CW=$(gqt "$D14" '.composer.w')
      if awk -v a="$TX" -v b="$CX" 'BEGIN { exit !(b >= a && b > a) }'; then
        row AC13 "1440 px: the composer rides inside the thread pane" \
          "its left edge is inside the thread" "thread=$TX composer=$CX" PASS
      else
        row AC13 "1440 px: the composer rides inside the thread pane" \
          "its left edge is inside the thread" "thread=$TX composer=$CX" FAIL
      fi
      if awk -v a="$TX" -v aw="$TW" -v b="$CX" -v bw="$CW" \
        'BEGIN { exit !(b + bw <= a + aw + 0.5) }'; then
        row AC13 "1440 px: the composer stays inside the thread pane" \
          "its right edge is inside the thread" "thread.right=$(awk -v a="$TX" -v w="$TW" 'BEGIN{print a+w}') composer.right=$(awk -v a="$CX" -v w="$CW" 'BEGIN{print a+w}')" PASS
      else
        row AC13 "1440 px: the composer stays inside the thread pane" \
          "its right edge is inside the thread" "thread.right=$(awk -v a="$TX" -v w="$TW" 'BEGIN{print a+w}') composer.right=$(awk -v a="$CX" -v w="$CW" 'BEGIN{print a+w}')" FAIL
      fi
      NARROW=$(awk -v tw="$TW" -v cw="$CW" 'BEGIN { print (cw <= tw + 0.5) ? 0 : 1 }')
      if [ "$NARROW" = 0 ]; then
        row AC13 "1440 px: no part is wider than the thread pane" \
          "the composer fits the thread width" "thread=$TW composer=$CW" PASS
      else
        row AC13 "1440 px: no part is wider than the thread pane" \
          "the composer fits the thread width" "thread=$TW composer=$CW" FAIL
      fi
    fi
    if [ -z "$DT1" ]; then
      sed -n '1,8p' "$MIO/today-1440.dump.stderr" >&2
      row AC14 "the measured Today sections" "the snippet reports its sections" \
        "no reading in the dump" FAIL
    else
      SEC_N=$(printf '%s' "$DT1" | command jq -r '.sections | length' 2>/dev/null)
      BAD=$(printf '%s' "$DT1" | command jq -r \
        '[.sections[] | select(.label != "Working now" and .rows == 0 and .empty == false and .words <= 30) | .label] | join(", ")' 2>/dev/null)
      WORKING_OK=$(printf '%s' "$DT1" | command jq -r \
        '[.sections[] | select(.label == "Working now" and ((.text // "") | test("^[0-9]+ runs? working · Open Timeline$")))] | length' 2>/dev/null)
      if [ "${SEC_N:-0}" -ge 4 ] && [ -z "$BAD" ] && [ "${WORKING_OK:-0}" -eq 1 ]; then
        row AC14 "every painted Today section carries rows or words" \
          "no label-only section" "$SEC_N sections" PASS
      else
        row AC14 "every painted Today section carries rows or words" \
          "no label-only section; compact Working line" \
          "quiet: ${BAD:-none}, sections=${SEC_N:-0}, working=${WORKING_OK:-0}" FAIL
      fi
      EMPTY_BOX=$(printf '%s' "$DT1" | command jq -r \
        '[.sections[] | select(.rows == 0 and .box == true and .words == 0) | .label] | join(", ")' 2>/dev/null)
      if [ -z "$EMPTY_BOX" ]; then
        row AC14 "no empty section paints a bare box" \
          "a box carries rows or an empty line" "none" PASS
      else
        row AC14 "no empty section paints a bare box" \
          "a box carries rows or an empty line" "bare: $EMPTY_BOX" FAIL
      fi
    fi
  fi
fi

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

hasnt AC10 "no run-detail panel surface ships" "$MOCK/run-detail-overlay.html" 'detail-panel'
hasnt AC10 "no run-detail panel painter ships" "$APP" 'detailPanel'
hasnt AC10 "no run-ticket bar surface ships" "$MOCK/run-ticket-dialog.html" 'run-ticket-bar'
hasnt AC10 "no run-ticket bar painter ships" "$APP" 'runTicketBar'
has AC10 "the run detail stays the one overlay" "$MOCK/run-detail-overlay.html" '<div class="ov"></div>'
has AC10 "Run a ticket stays the one dialog" "$MOCK/run-ticket-dialog.html" '<div class="dlg">'
count_is AC10 "one run-detail dialog ships" "$MOCK/run-detail-overlay.html" 'class="card2"' 1
hasnt AC10 "no sibling page is added" "$GO_WEB" '"/settings"'
hasnt AC10 "no sibling page is added to the rail" "$MOCK/needs.html" 'data-k="settings"'

printf '\nchief-chat-today: %d row(s) pass, %d fail\n' "$PASS" "$FAILS"
[ "$FAILS" -eq 0 ] || exit 1
echo "chief-chat-today: PASS — Chat, Today, and the phone hold (AC1-AC10)"
