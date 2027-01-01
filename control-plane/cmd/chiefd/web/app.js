// chiefd web UI — everything on this page rides the Chief's /v1 endpoints.
// No other endpoint exists for the UI alone, and no terminal tab is needed.
// The home view is the two-pane triage (CDT-697 AC1): the Needs-you inbox
// left, the decision pane right. The four rail views ride the nav; the run
// detail is its own view, and the Run a ticket dialog opens over any of them.
"use strict";

const $ = (id) => document.getElementById(id);
// Browser JS cannot source bash. This screen→view map is the JS half of the
// screen:render bridge in conformance/phone-no-mockup.sh; web_test.go pins the
// same screens and render/view pairs across the two runtimes.
const NO_MOCKUP_PHONE_VIEWS = {
  "phone-runs": "runs",
  "phone-chat": "chat",
  "phone-today": "summary",
};
const NO_MOCKUP_PHONE_SCREENS = new Set(Object.keys(NO_MOCKUP_PHONE_VIEWS));

async function getJSON(path) {
  const res = await fetch(path);
  if (!res.ok) {
    // The status rides the error: a 404 from the run detail is the page's
    // "run not found" state, not an unreadable pane (SPEC-050 D5).
    const err = new Error(`${path}: ${res.status}`);
    err.status = res.status;
    throw err;
  }
  return res.json();
}

async function postJSON(path, body) {
  const res = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  const data = await res.json().catch(() => ({}));
  return { ok: res.ok, status: res.status, data };
}

// Untrusted text never becomes markup: every dynamic string lands through
// textContent, never innerHTML.
function el(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

function markShortReason(node) {
  if (node) node.classList.add("short-reason");
  return node;
}

// conf stamps one conformance marker on a node from its literal attribute
// text. The role literal lives at each call site: the conformance checker
// greps the page's own bytes for the marker attribute (layerA.awk:308). The
// attribute name plus the opening quote is 11 characters.
function conf(node, attr) {
  node.setAttribute("data-conf", attr.slice(11, -1));
}

// pair is the hide-when-empty fact row (CDT-763-F2 ruling T5.2, driver item
// R5 — the D3 amendment): a fact the run record does not carry leaves the
// strip whole — no row, no em-dash placeholder. Main's cdt-670 "—" age row
// is the named site; every fact row on the ten screens reads the same law.
// The two cells land as the list's own children (CDT-763-F3 ruling T6, driver
// item RUNS): the props grid is the row, so a wrapper box would drop the label
// and the value into the grid's 96 px label column together.
function pair(list, label, value, cls) {
  if (value === "" || value === undefined || value === null) return null;
  list.appendChild(el("dt", "", label));
  list.appendChild(el("dd", cls || "", String(value)));
  return list;
}

// pairIf is pair's explicit form — the name the drawer's Step row shipped
// with (CDT-763-F1, driver item Main); the two read the same law now.
function pairIf(list, label, value) {
  return pair(list, label, value);
}

function item(list, text) {
  list.appendChild(el("li", "", text));
}

// factLine joins the facts one row carries. A fact the journal does not carry
// is absent from the line, never a placeholder (CDT-698-C2 AC3).
function factLine(facts) {
  return facts.filter(Boolean).join(" · ");
}

// say draws one bubble. The artboard's bubbles are label-less boxes: the
// author is the box's alignment, and the page states it again for the reader
// that cannot see the alignment (CDT-753-C6 ruling 1335dbf0, E1).
//
// CDT-872 AC1: a run the words name is a chip, not a word — the bubble's
// inline reference is the same bordered chip the right-hand column carries, and
// it opens the shipped CDT-870 overlay over Runs.
function say(who, text) {
  const li = el("li", who === "you" ? "you" : "chief");
  conf(li, 'data-conf="chat-message"');
  li.setAttribute("aria-label", who === "you" ? "You" : "Chief");
  if (who === "you") {
    li.append(...chatInlineChips(text));
  } else {
    // The artboard's Chief row: the avatar, then the words in a copy column
    // a run card can join (chat.html, the reply rows).
    const av = el("span", "chat-av", "C");
    av.setAttribute("aria-hidden", "true");
    li.appendChild(av);
    const copy = el("div", "chat-copy");
    copy.append(...chatInlineChips(text));
    li.appendChild(copy);
  }
  $("thread").appendChild(li);
  $("thread").scrollTop = $("thread").scrollHeight;
  return li;
}

// chatInlineChips words one bubble's nodes: the text between a run reference
// stays text, the reference becomes a chip, and the run joins the column's
// mention list. The references are the runs the journal serves — the page
// chips a run it has a row for, and a word that looks like a key with no row
// behind it stays a word.
function chatInlineChips(text) {
  const nodes = [];
  let rest = String(text);
  for (;;) {
    const hit = firstRunMention(rest);
    if (!hit) {
      nodes.push(document.createTextNode(rest));
      return nodes;
    }
    if (hit.at > 0) nodes.push(document.createTextNode(rest.slice(0, hit.at)));
    chatMention(hit.row.run_id);
    nodes.push(chatRunChip(hit.row));
    rest = rest.slice(hit.at + hit.needle.length);
  }
}

// mentionAt is the first place one needle stands as its own reference in a line:
// the characters on either side name no id character, so the chip for CDT-872
// never chips inside CDT-8721. chief/ship.go's releaseNamedIn applies the same
// word boundary to a ticket id in a commit subject.
const MENTION_EDGE = /[\w-]/;
function mentionAt(text, needle) {
  for (let at = text.indexOf(needle); at >= 0; at = text.indexOf(needle, at + 1)) {
    const before = at > 0 ? text[at - 1] : "";
    const after = at + needle.length < text.length ? text[at + needle.length] : "";
    if (!MENTION_EDGE.test(before) && !MENTION_EDGE.test(after)) return at;
  }
  return -1;
}

// firstRunMention finds the earliest run reference in one line and the id that
// carries it. The longest needle wins a tie, so a row's full id ("CDT-855-r2")
// beats the ticket key ("CDT-855") it starts with.
function firstRunMention(text) {
  let best = null;
  for (const r of runs) {
    for (const needle of [r.run_id, runKey(r)]) {
      if (!needle) continue;
      const at = mentionAt(text, needle);
      if (at < 0) continue;
      if (!best || at < best.at
        || (at === best.at && needle.length > best.needle.length)) {
        best = { at, needle, row: r };
      }
    }
  }
  return best;
}

// --- Views and theme -------------------------------------------------
// The header's one-click views (CDT-698-C1): every view rides one page
// through body[data-view]. The built views are the triage home, the route
// form, the console, and the run detail; the not-built ones answer with a
// short placeholder panel until their epic child replaces it. The theme is
// light-first — the page opens light even on a system that prefers dark —
// and the operator's dark choice is the page's own device-local preference
// under one key, not the Chief's state (SPEC-045 AC9 keeps the Chief's
// state off the device).
const VIEWS = [
  ["summary", "nav-summary", "view-summary"],
  ["triage", "nav-triage", ""],
  ["runs", "nav-runs", "view-runs"],
  ["chat", "nav-chat", "view-chat"],
];

// RAIL_ROW maps a view onto the rail row that is current for it (CDT-867 AC1).
// The rail carries four rows — Needs you, Runs, Chat, Today — so the Runs row
// answers the list, the board mode, and the timeline mode, and a view with no
// row of its own (the console) lights nothing. CDT-870 AC1 retires the run
// detail's own view: the detail is an overlay that sits over the Runs page, so
// the Runs row stays current while it is open and the map names no detail view.
const RAIL_ROW = {
  runs: "runs",
};

// RAIL_ROW_ID is that row's element id, in one table (CDT-867 AC1): the row a
// view's click reaches and the row showView marks are the same cell, and the
// conformance lanes drive the page through this table (window, below) so no
// lane ships its own copy of the shell's shape.
const RAIL_ROW_ID = {
  summary: "nav-summary", triage: "nav-triage", chat: "nav-chat",
  runs: "nav-runs",
};

// --- The page header, built (CDT-867 AC2, Copy-extract) ---------------------
// PAGE_HEADS is the shell's one header table. Every page header is built from
// the same parts — the page title, the Runs view modes, and the Run a ticket
// verb — and each part ships as ONE canonical fragment below, mounted into the
// head that asks for it. CDT-890 AC4 drops the top-level breadcrumb: a crumb
// renders only in a drill-down, and the run detail's `Runs ›` crumb is that
// drill-down's own markup. index.html carries the head (and, on Runs, the 40 px
// toolbar that carries the modes mount), its layout class, its page-owned
// controls (counts, filters, sub lines), and one <i data-head="…"> mount per
// built part; the mount is replaced, so the painted DOM is the shipped shape
// with no mount left.
// The parts are built from this file's own literals only — no operator or
// journal text reaches them.
const PAGE_HEADS = [
  { head: "inbox-head", page: "needs", title: "Needs you",
    titleClass: "inbox-title-h page-title", verb: "needs-run-ticket" },
  { head: "summary-head", page: "today", title: "Today",
    verb: "summary-run-ticket", verbConf: "primary-action" },
  { head: "runs-head", page: "runs", title: "Runs", modes: true,
    verb: "runs-run-ticket", verbConf: "primary-action" },
  { head: "chat-head", page: "chat", title: "Chat",
    verb: "chat-run-ticket", verbConf: "primary-action" },
];

// The four canonical fragments, one line each, with the row's values in
// @TOKEN@ cells: the Runs view modes (CDT-867 AC3 — one path, three words,
// CDT-890 AC4: the 24 px segmented switch in the 40 px toolbar), the page
// title, and the Run a ticket verb with its shortcut chip (the seam CDT-869
// fills). A @CONF@ cell fills as ` data-conf="value"`, and an empty cell leaves
// the tag as written. web_test.go's shellPageHTML fills the same cells from the
// same literals, so a pin that names a built part names the shipped text
// (Copy-extract).
const PAGE_TITLE_HTML = '<h1 class="@CLASS@"@CONF@>@TITLE@</h1>';
const PAGE_MODES_HTML = '<div class="page-modes page-seg" role="group" aria-label="Runs view mode" data-runs-modes><a class="tab" href="/runs?view=list" data-runs-mode="list">List</a><a class="tab" href="/runs?view=board" data-runs-mode="board">Board</a><a class="tab" href="/runs?view=timeline" data-runs-mode="timeline">Timeline</a></div>';
const PAGE_VERB_HTML = '<button id="@ID@" type="button" class="b p" data-run-ticket-open@CONF@><svg aria-hidden="true" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"><path d="M8 3v10M3 8h10"/></svg>Run a ticket<kbd class="verb-key" aria-hidden="true">⌘K</kbd></button>';
const PAGE_TITLE_CLASS = "page-title";

function pageHeadConf(value) {
  return value ? ` data-conf="${value}"` : "";
}

function pageHeadHTML(part, row) {
  if (part === "title") {
    return PAGE_TITLE_HTML.replace("@CLASS@", row.titleClass || PAGE_TITLE_CLASS)
      .replace("@CONF@", pageHeadConf(row.titleConf)).replace("@TITLE@", row.title);
  }
  if (part === "modes") return PAGE_MODES_HTML;
  if (part === "verb") {
    return PAGE_VERB_HTML.replace("@ID@", row.verb).replace("@CONF@", pageHeadConf(row.verbConf));
  }
  return "";
}

// pageHeadNode turns one built fragment into nodes. The sheet ships no
// innerHTML assignment (the iconNode rule, CDT-763-F2 QA F1), so a fragment
// lands through a parse and an import, never as markup; the parse is
// "text/html", which gives the verb's inline <svg> its namespace.
function pageHeadNode(html) {
  return document.importNode(new DOMParser().parseFromString(html, "text/html").body, true);
}

function renderPageHeads() {
  for (const row of PAGE_HEADS) {
    // CDT-890 AC4: a page's built parts land in every row that carries the
    // page's mark — the 48 px header and, on Runs, the 40 px toolbar.
    const rows = document.querySelectorAll(`[data-page-head="${row.page}"]`);
    if (!rows.length) continue;
    for (const head of rows) {
      for (const mount of Array.from(head.querySelectorAll("[data-head]"))) {
        const html = pageHeadHTML(mount.dataset.head, row);
        if (!html) continue;
        mount.replaceWith(...Array.from(pageHeadNode(html).childNodes));
      }
    }
  }
}

renderPageHeads();

// The route view has no nav row (CDT-763-F2 T13: the rail is chief-linear's
// _side.html — no Run-a-ticket item). The screens' Run-ticket verbs open it
// through gotoView, and showView's explicit fold above carries the switch.

function showView(view) {
  document.body.dataset.view = view;
  const railRow = RAIL_ROW_ID[view] || "";
  for (const [name, id, section] of VIEWS) {
    if (section) $(section).hidden = view !== name;
    if (!id) continue;
    if (id === railRow) $(id).setAttribute("aria-current", "page");
    else $(id).removeAttribute("aria-current");
  }
  markRunsModes();
  // CDT-872 AC4: the rail IS the phone's navigation — one fixed bottom rail on
  // every phone page — so the aria-current mark above is the whole current-row
  // rule on both screens. The phone's floating glass menu is gone; no second
  // current-mark system rides showView.
  // CDT-868 AC1: the Runs page is one view; the mode it paints is runsMode,
  // and the mode's own paint is its activation hook (the timeline's bars and
  // marks are the runs' journal rows, so no other mode fetches them).
  if (view === "runs") showRunsMode();
  // CDT-872 AC2: the day's decision cards ride the Today page's own read, so the
  // view switch takes it — the page never paints "no card answered today" from a
  // read that never asked for cards.
  if (view === "summary") refreshTodayDigest();
  // The chat's seeded thread and its runs aside are the journal's own rows:
  // the view switch is their one activation hook (CDT-715-C6c, the C3
  // pattern).
  if (view === "chat") seedChatView();
}

// --- The Runs view modes (CDT-868 AC1) ---------------------------------
// RUNS_MODES is the page's one mode table: the mode word the URL carries, the
// container it paints, and the URL that names it. List, board, and timeline
// are three modes of ONE page — one path (/runs), the mode in the query, and
// never a page of their own.
const RUNS_MODES = [
  ["list", "runs-mode-list", "/runs?view=list"],
  ["board", "runs-mode-board", "/runs?view=board"],
  ["timeline", "runs-mode-timeline", "/runs?view=timeline"],
];

// runsMode is the mode the page paints. It is page state, not URL state: a
// mode switch writes it and the URL together, and a rail round trip keeps it.
let runsMode = "list";

// runsScroll keeps each mode's own reading position (AC3). A mode container
// that is hidden keeps no scroll of its own, so the position is saved on the
// way out and handed back on the way in — across a mode switch, and across a
// trip through the rail that hides the whole page.
const runsScroll = { list: 0, board: 0, timeline: 0 };

function runsModeRow(mode) {
  return RUNS_MODES.find((row) => row[0] === mode) || RUNS_MODES[0];
}

function runsModePath(mode) {
  return RUNS_MODES.some((row) => row[0] === mode)
    ? runsModeRow(mode)[2] : RUNS_MODES[0][2];
}

function runsScrollNode(mode) {
  return $(`runs-scroll-${runsModeRow(mode)[1].replace("runs-mode-", "")}`);
}

function runsScrollProperty(mode) {
  return mode === "timeline" ? "scrollLeft" : "scrollTop";
}

function saveRunsScroll() {
  const node = runsScrollNode(runsMode);
  if (node) runsScroll[runsMode] = node[runsScrollProperty(runsMode)];
}

function restoreRunsScroll() {
  const node = runsScrollNode(runsMode);
  if (!node) return;
  node[runsScrollProperty(runsMode)] = runsScroll[runsMode];
}

// showRunsMode paints the chosen mode and folds the other two. The order is
// the law: the mode marks and the paint land on the shown container, and the
// saved reading position is restored last, when the container has a layout to
// scroll in.
function showRunsMode() {
  document.body.dataset.runsMode = runsMode;
  for (const [key, panel] of RUNS_MODES) $(panel).hidden = key !== runsMode;
  markRunsModes();
  paintRunsMode();
  restoreRunsScroll();
  if (runsMode === "timeline") refreshTimeline();
}

// paintRunsMode draws the mode that is up. The other two keep their last paint
// — the shared filter, selection, and rows are repainted on the board's
// cadence (refreshBoard), so a mode switch costs no read.
function paintRunsMode() {
  renderRunsFilters(runs);
  if (runsMode === "list") renderBoard(runs);
  else if (runsMode === "board") renderKanban(runs);
  else renderTimeline(runs);
}

// paintRunsModes redraws all three modes from the rows the board just read, so
// a mode switch paints fresh rows with no read of its own. The hidden modes
// cost a repaint and nothing else; the timeline's journal rows are fetched only
// while the mode is up.
function paintRunsModes(rows) {
  renderRunsFilters(rows);
  renderBoard(rows);
  renderKanban(rows);
  renderTimeline(rows);
}

// setRunsMode is AC1's in-place switch: the mode changes, the URL names it,
// and no document load happens. One history entry is written for the mode, so
// Back returns to the mode the operator left.
function setRunsMode(mode) {
  const next = runsModeRow(mode)[0];
  if (document.body.dataset.view === "runs") saveRunsScroll();
  runsMode = next;
  if (document.body.dataset.view !== "runs") {
    gotoView("runs");
    return;
  }
  showView("runs");
  writePath(runsModePath(runsMode));
}

// The phone screen (CDT-715-C2): the Mobile artboard is the Summary view at
// phone width, and the two summary scopes carry different palettes. The body
// carries the screen the page sits on, so style.css can tell them apart; the
// view never changes the screen, so the resize listener is the only other
// writer.
//
// DRIVER-RULING-904-RENDER-1 (D1): the boundary is 640 px, not the shipped
// 620 px. At 640 px and below the 224 px desktop rail must be gone — the nav
// collapses into the phone's own bar, the content takes the full frame, and the
// page never paints past the frame's right edge. The rail's collapse control is
// the desktop's menu affordance above the boundary; below it the bar is the
// menu (CDT-872 AC4).
function syncScreen() {
  const phone = window.matchMedia("(max-width: 640px)").matches;
  document.body.dataset.screen = phone ? "mobile" : "desktop";
}

// gotoView is the nav's one path to a view: an open run detail closes first —
// a view never opens behind a stale selection (CDT-698-C3 AC4). The det pane
// hides with its own view section, so no close rides the nav (T13: the pane
// always answers a run). CDT-872 AC4 retires the phone's glass menu — at phone
// width the shared rail is the page's navigation, and the rail's rows open
// views through this same path. The nav writes the target's path alone: the
// close that precedes it writes no entry of its own, so one rail click from a
// run costs one history entry (SPEC-050 D3).
function gotoView(view) {
  if (!$("detail").hidden) closeDetail(false);
  // CDT-867 AC2: a navigation leaves the Run a ticket open state behind — the
  // URL the nav writes carries no ?run=1, so the placeholder closes with it.
  closeRunTicket();
  // CDT-868 AC3: leaving Runs through the rail saves the mode's reading
  // position, and returning restores it — the mode itself is untouched.
  if (view !== "runs") saveRunsScroll();
  showView(view);
  writePath(view === "runs" ? runsModePath(runsMode) : VIEW_PATHS[view]);
}

// --- The URL router (SPEC-050, the CDT-867 shell) --------------------
// Every view and every run has a URL (the server's table: web.go), and this
// is the page's half of it: the page reads location.pathname plus
// location.search on load and on popstate, every navigation writes the URL
// with history.pushState, and an old path is replaced in place with
// history.replaceState, so a refresh, a back step, and a forward step keep the
// view, the Runs view mode, the Run a ticket open state, and the run the
// operator was reading (D3, SPEC-056 CDT-867 AC2–AC4). The router composes
// URLs only — it names no host, so the page never leaves the origin that
// served it.
const DEFAULT_VIEW = "triage";

// VIEW_PATHS is the page's view table: the URL chiefd serves for each view.
// The paths are the rail labels the user reads (D1): the Today screen's URL is
// /today, the Needs-you inbox's is /needs, the Chat page's is /chat. CDT-867
// AC3 gives the Runs page's three view modes ONE path — /runs — told apart by
// ?view=, so the URL carries the mode in its query and never as a second path.
const VIEW_PATHS = {
  summary: "/today", triage: "/needs", runs: "/runs", chat: "/chat",
};

// RUNS_MODE_PATHS is the mode table read as words: the URL each Runs view mode
// names (CDT-868 AC1). It is RUNS_MODES read by mode word — the same table, the
// same URLs, spelled once. An absent or unknown ?view= is the list.
const RUNS_MODE_PATHS = Object.fromEntries(
  RUNS_MODES.map(([mode, , path]) => [mode, path]),
);

// The shell's shape tables, published on the page (CDT-867 Copy-extract): the
// conformance lanes drive and check the shell through these tables, so the
// shell's shape ships once, here. A staged lane loads its witness before
// app.js and reads the tables once they exist (window, not a bare name, so an
// early read is an absent table and a retry, never a ReferenceError).
window.PAGE_HEADS = PAGE_HEADS;
window.RAIL_ROW = RAIL_ROW;
window.RAIL_ROW_ID = RAIL_ROW_ID;
window.RUNS_MODE_PATHS = RUNS_MODE_PATHS;
window.RUNS_MODES = RUNS_MODES;

// REDIRECTS is the shell's route map (CDT-867 AC3): every path the seven-item
// rail carried lands on its new home, chiefd still serves the page on the old
// path (AC5), and the router writes the target with history.replaceState (AC4).
// No target below is itself a key, so a redirect can never run twice.
const REDIRECTS = {
  "/": "/needs",
  "/board": "/runs?view=board",
  "/timeline": "/runs?view=timeline",
  "/console": "/runs",
  "/route": "/runs?run=1",
  "/summary": "/today",
  "/triage": "/needs",
  "/kanban": "/runs?view=board",
};

// RUN_PATH is the detail overlay and its two focuses (D2, CDT-870 AC8):
// /runs/{run_id}, /runs/{run_id}/output, and /runs/{run_id}/events.
const RUN_PATH = /^\/runs\/([^/]+)(?:\/(output|events))?$/;

// RUN_TABS is the overlay's one tab strip (CDT-870 AC4): the tab word, its
// control, panel, and visible heading, in the order the strip reads. The table
// is published (window, below) so the conformance lanes drive the tabs through
// the page's own shape and ship no copy of it.
const RUN_TABS = [
  ["overview", "run-tab-overview", "run-pane-overview", "Premise"],
  ["output", "run-tab-output", "run-pane-output", "Session output"],
  ["stages", "run-tab-stages", "run-pane-stages", "Stages"],
  ["journal", "run-tab-journal", "run-pane-journal", "Activity"],
  ["decisions", "run-tab-decisions", "run-pane-decisions", "Decision cards"],
];

// RUN_PANELS maps each focus word onto the tab its path opens (D2, CDT-870
// AC8): /runs/{run}/output opens the output tab and /runs/{run}/events the
// journal tab; every other path and opener opens the overview.
const RUN_PANELS = {
  overview: "overview", output: "output", stages: "stages",
  journal: "journal", events: "journal", decisions: "decisions",
};

// The overlay's shape tables, published for the conformance lanes (CDT-867's
// Copy-extract rule): the lanes drive the five tabs and their deep-link words
// through the page's own tables and ship no copy of them.
window.RUN_TABS = RUN_TABS;
window.RUN_PANELS = RUN_PANELS;

// runTabFor names the tab a focus word opens; an unknown word is the overview.
function runTabFor(focus) {
  return RUN_PANELS[focus] || "overview";
}

// pathFocusForTab is the inverse: the path word a tab's own deep link carries
// (AC8). The tabs that ship no path of their own write the bare run path.
function pathFocusForTab(tab) {
  return tab === "output" ? "output" : (tab === "journal" ? "events" : "");
}

// --- The run-detail overlay (CDT-870 AC1–AC4) ---------------------------
// The overlay is one element over the page that stays: the scrim dims it and
// the panel holds the run. `detailReturn` is the place the click came from —
// the view, the Runs view mode, that mode's reading position, the window's
// scroll, and the control that opened the overlay — so Close, Esc, and Back
// give it back (AC2, AC3). `detailTab` is the tab the panel shows; a tab switch
// is page state, never a URL (AC4).
let detailTab = "overview";
let detailReturn = null;
let detailOpener = null;

function isDetailOpen() {
  return document.body.dataset.runDetail === "open";
}

// captureDetailReturn reads the place the overlay will sit over, and saves the
// reading position it must hand back: each Runs mode keeps its own scroll, and
// every other page's rows ride the window's. A cold deep link names its own
// view — the page the overlay sits over is the Runs list (AC8).
function captureDetailReturn(fromView) {
  saveRunsScroll();
  const at = document.activeElement;
  detailOpener = at && at !== document.body && !$("detail").contains(at)
    ? at : null;
  detailReturn = {
    view: fromView || document.body.dataset.view || DEFAULT_VIEW,
    mode: runsMode,
    y: window.scrollY || 0,
    // CDT-871 AC6: the inbox's own reading position is part of the place the
    // overlay opened from — Needs you returns with the halt the operator left.
    inbox: $("inbox") ? $("inbox").scrollTop : 0,
    // CDT-872 AC1: the chat thread is its own scroller, and the overlay hides
    // the view that carries it — Chat returns at the reading position too.
    thread: $("thread") ? $("thread").scrollTop : 0,
  };
}

// openDetailOverlay paints the place the overlay sits over and raises it. A
// non-Runs opener lands Runs in list mode (AC3, JOURNEY §3); a Runs opener
// keeps the mode, the filter, and the scroll the page is on.
function openDetailOverlay(tab) {
  const fromRuns = detailReturn ? detailReturn.view === "runs" : true;
  if (!fromRuns) runsMode = "list";
  showView("runs");
  showRunTab(tab);
  document.body.dataset.runDetail = "open";
  $("detail-scrim").hidden = false;
  $("detail").hidden = false;
}

// closeDetailOverlay folds the overlay and hands the page back the place the
// click came from: the source view (the Runs page in the mode the operator left,
// any other page with its window scroll), and the focus on the control that
// opened it, while that control is still in the page.
function closeDetailOverlay() {
  const at = detailReturn;
  document.body.dataset.runDetail = "";
  $("detail-scrim").hidden = true;
  $("detail").hidden = true;
  if (at && at.view && at.view !== "runs") {
    runsMode = at.mode;
    showView(at.view);
    window.scrollTo(0, at.y);
    // CDT-871 AC6: the inbox comes back at the scroll the operator left it at.
    if ($("inbox") && at.inbox) $("inbox").scrollTop = at.inbox;
    // CDT-872 AC1: so does the chat thread — Close, Esc, and Back return to Chat
    // with the thread and its scroll position.
    if (at.view === "chat" && $("thread")) $("thread").scrollTop = at.thread;
  } else if (at) {
    runsMode = at.mode;
    showView("runs");
    restoreRunsScroll();
  }
  detailReturn = null;
  if (detailOpener && detailOpener.isConnected && detailOpener.focus) {
    detailOpener.focus({ preventScroll: true });
  }
  detailOpener = null;
}

// showRunTab switches the panel in place (AC4): one tab shows, the head, tabs,
// and action row stay put, and no history entry or URL moves — the writer is
// never called from here.
function showRunTab(tab) {
  const row = RUN_TABS.find((r) => r[0] === tab) || RUN_TABS[0];
  detailTab = row[0];
  $("detail").dataset.runTab = detailTab;
  for (const [name, tabId, panelId] of RUN_TABS) {
    const on = name === detailTab;
    const btn = $(tabId);
    btn.setAttribute("aria-selected", String(on));
    btn.tabIndex = on ? 0 : -1;
    $(panelId).hidden = !on;
  }
  // The tabs own their activation hook: the stages tab cuts its rows from the
  // journal rows the overlay already holds, and the decisions tab reads the
  // served decisions read (AC5).
  if (detailTab === "stages") renderStages();
  if (detailTab === "decisions") loadDecisions();
}

// detailStops are the overlay's focusable controls, in DOM order, the same
// reading the Run a ticket dialog's trap uses.
function detailStops() {
  return Array.from($("detail").querySelectorAll(
    "button, input, select, textarea, [href], [tabindex]:not([tabindex='-1'])"))
    .filter((n) => !n.disabled && n.offsetParent !== null);
}

// detailTrapTab keeps Tab inside the modal overlay (AC1): the page behind the
// scrim stays rendered, and a trapless dialog would strand a keyboard user
// behind it.
function detailTrapTab(ev) {
  const stops = detailStops();
  if (!stops.length) return;
  const first = stops[0];
  const last = stops[stops.length - 1];
  const at = document.activeElement;
  if (ev.shiftKey && (at === first || !$("detail").contains(at))) {
    ev.preventDefault();
    last.focus();
  } else if (!ev.shiftKey && at === last) {
    ev.preventDefault();
    first.focus();
  }
}

// STAGES_EMPTY and DECISIONS_EMPTY are the two tabs' explicit empty readings
// (AC5): the page says the journal names no phases, and that the run wrote no
// decision cards. It never leaves an unlabelled blank, and never invents a row.
const STAGES_EMPTY = "No stages recorded.";
const DECISIONS_EMPTY = "No decision cards recorded.";

// renderStages cuts the stages tab from the journal rows the overlay already
// holds, with the Runs timeline's own reading (AC5): timelinePhases over the
// run's served row and its journal rows, the current phase open to now. Each
// row is one phase — its start, its word, and how long it ran — and the
// builder invents no stage the journal does not name.
function renderStages() {
  const list = $("detail-stages");
  list.replaceChildren();
  const r = runs.find((x) => x.run_id === selectedRun) || detailRun;
  const now = Date.now();
  const phases = r && !isReleaseEpisode(r)
    ? timelinePhases(r, detailEvents, timelineStartEnd(r, detailEvents, now), now)
    : [];
  if (!phases.length) {
    item(list, STAGES_EMPTY);
    return;
  }
  for (const ph of phases) {
    const li = el("li", "stage");
    li.appendChild(el("span", "ts", timelineMoment(ph.start, true)));
    li.appendChild(el("span", "word", ph.word));
    li.appendChild(el("span", "dur", ph.open
      ? "running now"
      : `${stallDurationWords(Math.max(0, Math.round((ph.end - ph.start) / 1000)))} long`));
    list.appendChild(li);
  }
}

// loadDecisions reads the served decisions read (AC6) and paints one row per
// card: its time, gate, decision, and the facts the card carries. A ledger the
// store does not have answers 200 with an empty list, which is the tab's empty
// reading; an unreadable read refuses in the overlay's status region (AC5).
async function loadDecisions() {
  const runID = selectedRun;
  const list = $("detail-decisions");
  list.replaceChildren();
  try {
    const doc = await getJSON(`/v1/runs/${encodeURIComponent(runID)}/decisions`);
    if (runID !== selectedRun) return;
    const cards = doc.decisions || [];
    if (!cards.length) {
      item(list, DECISIONS_EMPTY);
      scheduleMockupRender();
      return;
    }
    for (const card of cards) {
      const li = el("li", "decision");
      li.appendChild(el("span", "ts", fmtAgeShort(card.ts)));
      li.appendChild(el("span", "gate", card.gate || "gate"));
      li.appendChild(el("span", "verdict", card.decision || "—"));
      li.appendChild(el("span", "note", factLine([
        card.decided_by, card.actor, card.blocking_condition, card.rationale,
      ])));
      list.appendChild(li);
    }
    scheduleMockupRender();
  } catch (err) {
    if (runID !== selectedRun) return;
    showRefusal(`The decision cards are unreadable: ${err.message}`);
  }
}

// routingFromURL marks a render the URL drove: it paints, and it writes no
// history entry of its own, so a back step never grows the history it walks.
let routingFromURL = false;

// historyDepth counts this page's own writes: the detail's back verb follows
// the operator's history and never steps past the page's first paint (D3).
let historyDepth = 0;

// backInFlight marks the one step the page has asked the browser for.
// history.back() answers on popstate, so a second back click in the same turn
// would step twice and skip the entry between the two; the flag answers it from
// the step already walking, and popstate clears it.
let backInFlight = false;

// --- The Run a ticket seam (CDT-867 AC2, filled by CDT-869) ----------
// The pair is the dialog's one opener and its one record of the open state:
// the header verbs, the phone verb, the chat pills, ⌘K / Ctrl+K, and a
// ?run=1 URL all invoke it, and nothing else writes the attribute. The dialog
// is static markup, so opening builds no node, loads no page, and changes no
// URL (SPEC-056 ### CDT-869 AC1); closing clears the ?run=1 parameter a deep
// link wrote, and nothing else (AC2).
function openRunTicket() {
  document.body.dataset.runTicket = "open";
  rtOpen();
}

function closeRunTicket() {
  delete document.body.dataset.runTicket;
  rtClose();
}

function isRunTicketOpen() {
  return document.body.dataset.runTicket === "open";
}

// toggleRunTicket is the shortcut's verb: the same key opens the seam and
// closes it again, from any page.
function toggleRunTicket() {
  if (isRunTicketOpen()) closeRunTicket();
  else openRunTicket();
}

// splitURL splits one URL into its path and its query parameters (AC2): the
// router reads location.pathname + location.search and composes URLs of the
// same shape, so a mode rides a query and never a second path.
function splitURL(url) {
  const at = url.indexOf("?");
  if (at < 0) return { path: url, params: new URLSearchParams("") };
  return { path: url.slice(0, at), params: new URLSearchParams(url.slice(at + 1)) };
}

// runsModeOf names the Runs view mode a query asks for; an unknown or absent
// ?view= value is the list (AC3).
function runsModeOf(params) {
  const mode = params.get("view") || "";
  return RUNS_MODE_PATHS[mode] ? mode : "list";
}

// readRunsMode is the URL's one read of the Runs mode: a URL that names the
// Runs path says which mode to paint, and every paint route — a deep link, a
// Back, the boot paint — reads it here (AC1, AC3).
function readRunsMode(at) {
  if (at.path === VIEW_PATHS.runs) runsMode = runsModeOf(at.params);
}

// runTicketWanted reads the Run a ticket open state out of a query: ?run=1
// opens the placeholder, every other value leaves it closed (AC2).
function runTicketWanted(params) {
  return params.get("run") === "1";
}

// currentURL is the address bar as the router reads it: path plus query (AC2).
function currentURL() {
  return location.pathname + location.search;
}

// redirectTarget names the URL an old path redirects to, and "" for a path
// that is already a canonical home (AC3).
function redirectTarget(path) {
  return REDIRECTS[path] || "";
}

// viewForURL names the view a URL opens. A URL with no route mapping opens the
// page's default view — the URL never answers a blank page (AC2).
function viewForURL(url) {
  const at = splitURL(url);
  // The view is the path's, read off the one table (VIEW_PATHS): /runs is the
  // Runs page's row there, so no path needs a clause of its own. A query the
  // page did not write (a shared link's tracking pair, the conformance lane's
  // identity) rides along and never moves the view: only the words the router
  // owns — view and run — read it.
  for (const [view, name] of Object.entries(VIEW_PATHS)) {
    if (splitURL(name).path === at.path) return view;
  }
  return DEFAULT_VIEW;
}

// markRunsModes puts the on-mark on the view-mode tab the view paints and
// keeps aria-current on it, so a Runs page names its own mode in every mode
// (AC2). A view that is not a Runs mode marks no tab.
function markRunsModes() {
  const mode = document.body.dataset.view === "runs" ? runsMode : "";
  for (const tab of document.querySelectorAll("[data-runs-modes] [data-runs-mode]")) {
    const on = tab.dataset.runsMode === mode;
    tab.classList.toggle("on", on);
    if (on) tab.setAttribute("aria-current", "true");
    else tab.removeAttribute("aria-current");
  }
}

// runForPath names the run a path opens and the focus the path carries; a path
// that names no run answers null.
function runForPath(path) {
  const m = RUN_PATH.exec(path);
  if (!m) return null;
  return { runID: decodeRunID(m[1]), focus: m[2] || "" };
}

// decodeRunID reads the run id out of the path. A malformed escape names no
// run the API can serve, so the raw text rides on and the API's 404 answers
// the named state — a typed-in path never leaves the page blank (AC5).
function decodeRunID(raw) {
  try {
    return decodeURIComponent(raw);
  } catch (err) {
    return raw;
  }
}

// pathForRun composes the detail page's path for a run and its focus.
function pathForRun(runID, focus) {
  const base = `/runs/${encodeURIComponent(runID)}`;
  return focus ? `${base}/${focus}` : base;
}

// runHref is the run's own page path — the href every run link carries.
function runHref(runID) {
  return pathForRun(runID, "");
}

// runLink is a real link to one run (D4): an anchor whose href names the run's
// page, so Ctrl/Cmd-click and middle-click open it in a new tab the way the
// web always has. The row keeps the class, the dataset.run pick, and the role
// its surface ships with.
function runLink(className, runID) {
  const link = el("a", className);
  link.classList.add("run-link");
  link.href = runHref(runID);
  link.dataset.run = runID;
  return link;
}

// plainClick is the page's half of D4: a plain left click is the page's to
// paint, and every other click — a modifier key, a middle button, a right
// button, any key held — is the browser's. The page never preventDefault-ed
// one, so open-in-a-new-tab and the context menu keep working.
function plainClick(ev) {
  return ev.button === 0 && !ev.ctrlKey && !ev.metaKey
    && !ev.shiftKey && !ev.altKey;
}

// writePath is the router's one history write: a navigation lands in the
// operator's history, the URL the page already carries writes nothing, and a
// router-driven render writes nothing at all (AC3). The URL it writes carries
// the query, so a Runs view mode lands in the history as the mode it is.
function writePath(url) {
  if (routingFromURL) return;
  if (currentURL() === url) return;
  const depth = historyDepth + 1;
  // A file:// origin refuses the write: SPEC-048's conformance lane renders
  // this page from disk, where pushState throws SecurityError. The view keeps
  // its in-place navigation there, and the depth counts only real entries.
  try {
    history.pushState({ path: url, depth: depth }, "", url);
  } catch (err) {
    return;
  }
  historyDepth = depth;
}

// backThroughHistory returns the operator to where they came from (D3): the
// detail's back verb follows the browser's history the browser's own way.
function backThroughHistory() {
  // A second click while the page's one step is walking is answered by that
  // step: the page never asks for two, so no entry between them is skipped.
  if (backInFlight) return true;
  if (historyDepth > 0) {
    backInFlight = true;
    // The depth drops with the request; popstate re-reads the real depth from
    // the entry the browser lands on.
    historyDepth -= 1;
    history.back();
    return true;
  }
  return false;
}

// focusRunPanel opens the tab a focus path names (D2, CDT-870 AC8): the path's
// word names the tab, the tab's panel takes the reading, and the URL the page
// already carries is untouched — opening a tab is no navigation (AC4).
function focusRunPanel(focus) {
  const tab = RUN_PANELS[focus];
  if (!tab) return;
  showRunTab(tab);
  const row = RUN_TABS.find((r) => r[0] === tab) || RUN_TABS[0];
  const node = $(row[2]);
  node.scrollIntoView({ block: "center" });
  // The panel's own scrollable surface takes the reading, so the browser's
  // focus lands on the node the operator scrolls (AC8's focus path).
  const target = node.querySelector("[tabindex]") || node;
  if (target.focus) target.focus({ preventScroll: true });
}

// openPath paints the place a URL names: the run detail with that run
// selected and the focus the path carries, the Run a ticket open state the
// query asks for, or the view the URL names. The URL-driven window covers the
// paint only — the destination is decided and painted synchronously, and the
// flag drops before the detail's reads begin, so a click the operator makes
// while a deep link loads is a navigation of its own and writes its URL (D3).
function openPath(url) {
  routingFromURL = true;
  try {
    const at = splitURL(url);
    const run = runForPath(at.path);
    // The run detail's branch re-derives the Run a ticket open state from the
    // URL it lands on before it returns (AC4): a Back, a Forward, or a deep
    // link onto /runs/<id> leaves no stale open state riding in.
    if (run) return openDetail(run.runID, run.focus);
    const open = runTicketWanted(at.params);
    readRunsMode(at);
    gotoView(viewForURL(url));
    if (open) openRunTicket();
    else closeRunTicket();
    return Promise.resolve();
  } finally {
    routingFromURL = false;
  }
}

// openFromURL paints the page from location.pathname + location.search — the
// load entry point and the popstate handler's (AC2, AC3, AC4). A paint that
// throws is the pane's own refusal line, never an unhandled rejection at the
// page's root.
async function openFromURL() {
  try {
    const target = redirectTarget(location.pathname);
    if (target) {
      // An old path: its new home replaces it in place (replaceState, so no
      // entry is written and Back keeps the page the operator came from).
      // A file:// origin refuses the write; the paint below reads the target
      // either way.
      try {
        history.replaceState(history.state, "", target);
      } catch (err) { /* file:// keeps the in-place paint */ }
    }
    await openPath(target || currentURL());
  } catch (err) { /* the pane names the failed read */ }
}

// bootURL is the address bar as the boot reads it, held until the view, the
// Runs view mode, the Run a ticket open state, and the run are painted
// (CDT-819, CDT-867 AC3): an old path resolves to its new home, and a
// canonical path is read with its query.
const bootURL = (function bootURLOf() {
  const target = redirectTarget(location.pathname);
  return target || currentURL();
})();

// paintBootURL paints the place the boot URL names before any read lands.
// The shipped markup paints the default view, and the boot's board read can
// be slow — chiefd answers GET /v1/runs behind the journal's writes, and
// getJSON sets no timeout — so a refresh of a deep link read the home view,
// and a run path opened no run, for as long as that read was in flight. The
// run path paints the detail page in the reading state it already ships; the
// boot's URL open then fills it from the rows the read brings, which is
// SPEC-050 AC2's ordering for the row pick. The paint is the URL's, so it
// writes no history entry of its own, and the view the markup already carries
// is painted no further.
function paintBootPath() {
  const at = splitURL(bootURL);
  const run = runForPath(at.path);
  if (!run && viewForURL(bootURL) === document.body.dataset.view
      && !runTicketWanted(at.params)) return;
  routingFromURL = true;
  try {
    if (run) {
      // AC8: a cold run path paints the Runs page in list mode with the
      // overlay's reading state up, so a refresh of a deep link never flashes
      // the home view. The overlay's reads fill it when the rows land.
      captureDetailReturn("runs");
      selectedRun = run.runID;
      openDetailOverlay(runTabFor(run.focus));
      return;
    }
    const open = runTicketWanted(at.params);
    readRunsMode(at);
    gotoView(viewForURL(bootURL));
    if (open) openRunTicket();
    else closeRunTicket();
  } finally {
    routingFromURL = false;
  }
}

// Back and forward move through the operator's own trail of views and picks:
// the URL names the place, and the page renders it (AC3).
window.addEventListener("popstate", () => {
  backInFlight = false;
  historyDepth = (history.state && history.state.depth) || 0;
  openFromURL();
});

// --- The phone's head parts (CDT-872 AC4, AC5) ------------------------
// CDT-872 AC4 retires the phone's glass menu and its FAB: at phone width the
// shared rail is one fixed bottom bar on every page (style.css,
// `body[data-screen="mobile"] > header`), and the rail's own rows carry the
// navigation and the current mark through showView. What the phone head keeps
// is the two parts the artboard draws in it: the needs pill's glyph and the
// node chip.

// mobileBadgeText words the header badge in the artboard's form.
function mobileBadgeText(n) {
  if (n === 0) return "Nothing needs you";
  if (n === 1) return "1 run needs you";
  return `${n} need you`;
}

// mobileNeedsIcon is the phone head's pill glyph (CDT-763-F6, driver item P2):
// the artboard draws the needs glyph inside the "N need you" chip
// (phone.html:13), so the pill leads with the same 14 px stall disc every
// needs row leads with. It is the shipped STATE_ICON source read through
// iconNode — the phone adds no second copy of the glyph.
function mobileNeedsIcon() {
  return iconNode(STATE_ICON.stalled);
}

// mobileNeedsPill stamps the Today head's phone pill: the words print in
// renderSummary from the live needs count, and the glyph rides their head here
// (CDT-763-F6, driver item P2). The stamp is idempotent: a restamp replaces the
// glyph it drew, never stacks a second one.
function mobileNeedsPill() {
  const pill = $("summary-mobile-badge");
  const drawn = pill.querySelector("svg");
  if (drawn) drawn.remove();
  const icon = mobileNeedsIcon();
  if (icon) pill.insertBefore(icon, pill.firstChild);
}

// renderNodeChip fills the phone Needs-you head's node chip (AC5,
// phone-needs.html: the head ends in `wsl-node`). The word is the rail foot's
// served hostname — the same reading nodeLineText prints — and a node the page
// has no name for leaves the chip folded (the D3 absence rule).
function renderNodeChip() {
  const chip = $("inbox-node-chip");
  chip.textContent = chiefdHostname;
  chip.hidden = chiefdHostname === "";
}

// The theme is the body class alone (CDT-763-F1, driver item S3): the rail's
// "Dark" control is gone, so the Run a ticket dialog's theme verb is the page's
// only switch (CDT-869: the verb moved with the overlay that owned it).
function applyTheme(dark) {
  document.body.classList.toggle("dark", dark);
  document.documentElement.classList.toggle("dark", dark);
  document.documentElement.style.colorScheme = dark ? "dark" : "light";
}

const THEME_KEY = "chief.theme";

// The theme key is the page's own (CDT-698-C1), and CDT-763-F2 (ruling
// point 3, T15) sets the switch: follow the OS setting
// (prefers-color-scheme), plus a toggle that persists — the dialog's theme
// verb (ruling E2) is the toggle's surface. A stored choice wins; with none,
// the OS setting answers.

function storedTheme() {
  try {
    const v = localStorage.getItem(THEME_KEY);
    if (v === "dark") return true;
    if (v === "light") return false;
  } catch (err) {
    // Storage refused: the OS setting answers for this page's lifetime.
  }
  return window.matchMedia("(prefers-color-scheme: dark)").matches;
}

function rememberTheme(dark) {
  try {
    localStorage.setItem(THEME_KEY, dark ? "dark" : "light");
  } catch (err) {
    // Storage refused: the toggle still answers this page's lifetime.
  }
}

// storedChoice and rememberChoice are the page's one localStorage pair
// (SPEC-003 copy-extract): a read that refuses, holds nothing, or holds a
// value isKnown rejects answers with the fallback; a write that refuses is
// swallowed. The rail, the toggle set, and the timeline window ride it. The
// theme keeps its own pair: its fallback is the OS setting, not a table row.
function storedChoice(key, isKnown, fallback) {
  try {
    const v = localStorage.getItem(key);
    return isKnown(v) ? v : fallback;
  } catch (err) {
    return fallback;
  }
}

function rememberChoice(key, value) {
  try {
    localStorage.setItem(key, value);
  } catch (err) {
    // Storage refused: the choice still answers this page's lifetime.
  }
}

// The sidebar rail (CDT-763-C2): expanded is the default on every first
// load, and a collapsed choice carries to the next visit under one key of
// its own, guarded like the theme's.
const SIDEBAR_KEY = "chief.sidebar";
const RAIL_EXPAND_LABEL = "Expand the sidebar";
const RAIL_COLLAPSE_LABEL = "Collapse the sidebar";

function railToggleLabel(collapsed) {
  return collapsed ? RAIL_EXPAND_LABEL : RAIL_COLLAPSE_LABEL;
}

function setRailToggle(toggle, collapsed) {
  const label = railToggleLabel(collapsed);
  toggle.setAttribute("aria-expanded", String(!collapsed));
  toggle.setAttribute("aria-label", label);
  toggle.title = label;
}

function storedRail() {
  return storedChoice(SIDEBAR_KEY, (v) => v === "collapsed", "") === "collapsed";
}

function rememberRail(collapsed) {
  rememberChoice(SIDEBAR_KEY, collapsed ? "collapsed" : "expanded");
}

function applyRail(collapsed) {
  document.body.dataset.rail = collapsed ? "collapsed" : "expanded";
  for (const toggle of document.querySelectorAll('#sidebar-toggle, [data-mockup-action="rail-toggle"]')) {
    setRailToggle(toggle, collapsed);
  }
}

// updateNavNeeds paints the Needs-you count on the rail's triage row (the
// a2 badge, the collapsed pip): zero folds it away.
function updateNavNeeds(n) {
  const dot = $("nav-needs-dot");
  dot.textContent = String(n);
  dot.hidden = n === 0;
}

// updateRailCounts paints the two live counts CDT-867 AC1 pins on the rail:
// Needs you is the open-halt count the inbox prints (the served needs_operator
// reading, passed in so the rail and the inbox can never disagree), and Runs is
// the active-run count — ticketRows filtered by isActiveRow, the same membership
// the list's Active tab answers. A zero count hides its badge.
function updateRailCounts(rows, needs) {
  updateNavNeeds(needs);
  const live = ticketRows(rows).filter(isActiveRow).length;
  const badge = $("nav-runs-dot");
  badge.textContent = String(live);
  badge.hidden = live === 0;
}

// AGE_MONTHS is the ladder's date rung: the three-letter month word the page
// prints for an age of 14 days and older ("Nov 25"). The page names the months
// itself so the rung never reads the browser's locale.
const AGE_MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun",
  "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

// The age ladder's rungs, in seconds: an hour, a day, and fourteen days.
const AGE_HOUR_S = 3600;
const AGE_DAY_S = 86400;
const AGE_DATE_S = 14 * AGE_DAY_S;

// runAgeWords is the operator's age ladder (SPEC-045 ### CDT-789 AC2, the
// sub-minute rung amended by SPEC-064 ### CDT-904 AC7). One ladder words
// every age the page prints about a run — the row cells, the inbox rows, the
// notice card, and the detail facts: under an hour "<1m" then "42m", under a day
// "5h", under a fortnight "8d", and 14 days and older the date the run's own
// time names, "Nov 25". A sub-minute age reads "<1m": the ladder never prints
// the zero reading "0m" for a run that printed a line seconds ago — the cell
// names the age as under a minute, and with it the zero-padded compound
// ("1h 05m") the CDT-763-C4 ladder drew stays retired.
// atMS is the instant the age measures from — the date rung prints its day.
function runAgeWords(seconds, atMS) {
  if (seconds < 60) return "<1m";
  if (seconds < AGE_HOUR_S) return `${Math.floor(seconds / 60)}m`;
  if (seconds < AGE_DAY_S) return `${Math.floor(seconds / AGE_HOUR_S)}h`;
  if (seconds < AGE_DATE_S) return `${Math.floor(seconds / AGE_DAY_S)}d`;
  const at = new Date(atMS);
  return `${AGE_MONTHS[at.getMonth()]} ${at.getDate()}`;
}

// fmtAge renders a journaled timestamp as the operator's age reading; an
// absent time renders empty, never a guess (the hide-when-empty law, T5.2).
function fmtAge(ts) {
  if (!ts) return "";
  const t = Date.parse(ts);
  if (Number.isNaN(t)) return ts;
  return runAgeWords(Math.max(0, Math.round((Date.now() - t) / 1000)), t);
}

// ageWords is the chiefd-uptime duration (CDT-763-C4): "8s", "42m", "1h 05m",
// minutes zero-padded. The bar's uptime word is the one age the ladder does
// not word (the CDT-789 AC2 boundary): it is a running duration of the service,
// not the age of a run, so it keeps the compound form.
function ageWords(seconds) {
  if (seconds < 60) return `${seconds}s`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m`;
  return `${Math.floor(seconds / 3600)}h ` +
    `${String(Math.floor((seconds % 3600) / 60)).padStart(2, "0")}m`;
}

// fmtAgeShort is the row cell's age — the same ladder reading fmtAge prints,
// under the name the row, chip, card, and fact builders call. A run with no
// time prints nothing: the fact lines hide an absent fact (the D3 amendment,
// T5.2; CDT-763-F2 QA F4 retires the em-dash ruling D3 left behind), and the
// artboards draw the empty cell (runs.html:17).
function fmtAgeShort(ts) {
  return fmtAge(ts);
}

// HOST_WORDS spells each host token the way the screens print it
// (CDT-763-C4 ruling D2): the full name, the title-case chip word, and the
// Console's mono token. "native" is the probe's runner reading off its
// start record, not a host CLI. A token outside the map prints its own
// name; a run with no host prints nothing (T5.2's hide-when-empty law,
// CDT-763-F2 QA F4) — pair() drops the fact card with it.
const HOST_WORDS = {
  "claude-code": { full: "Claude Code", title: "Claude", mono: "claude" },
  grok: { full: "grok", title: "grok", mono: "grok" },
  omp: { full: "omp", title: "omp", mono: "omp" },
  native: { full: "native", title: "native", mono: "native" },
};

function hostWord(host, form) {
  if (!host) return "";
  const words = HOST_WORDS[host];
  return words ? words[form || "full"] : host;
}

// stateKey folds a lifecycle state to the one token that owns its color:
// a named halt (halted:<reason>) is one state, so it takes the halt color
// and prints its reason as text. Color is never the only signal.
function stateKey(state) {
  if (!state) return "new";
  return state.startsWith("halted:") ? "halted" : state;
}

// isStalled is the CDT-697 AC5 fold (absorbing CDT-694): a run the journal
// still calls running, whose checks reading says the session went quiet
// (the watchdog's stalled flag or the progress reading's no_progress flag),
// is a run that waits on the operator. It never reads as plain "running".
function isStalled(r) {
  if (!r || stateKey(r.state) !== "running") return false;
  const c = checksById.get(r.run_id);
  return !!(c && (c.stalled || c.no_progress));
}

// stallDurationWords is the shared seconds-to-words ladder
// (SPEC-045 ### CDT-836 AC4): compact badge pairs ("10 h 2 min", "10 min",
// "45 s") and the long prose form used by the stalled reason.
function stallDurationWords(seconds, long = false) {
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) {
    return long ? `${s} second${s === 1 ? "" : "s"}` : `${s} s`;
  }
  if (s < AGE_HOUR_S) {
    const minutes = Math.round(s / 60);
    return long ? `${minutes} minute${minutes === 1 ? "" : "s"}` : `${minutes} min`;
  }
  const h = Math.floor(s / AGE_HOUR_S);
  if (long) return `${h} hour${h === 1 ? "" : "s"}`;
  const m = Math.round((s % AGE_HOUR_S) / 60);
  return m ? `${h} h ${m} min` : `${h} h`;
}

// stallClock is the badge's last-output time: the hour and minute of the
// journal's own UTC stamp, with the Z the operator reads beside a session
// time. The parts are read off the date, never printed as a raw ISO row.
function stallClock(ts) {
  const d = new Date(Date.parse(ts));
  if (Number.isNaN(d.getTime())) return "";
  return `${String(d.getUTCHours()).padStart(2, "0")}:` +
    `${String(d.getUTCMinutes()).padStart(2, "0")}Z`;
}

function heartbeatClock(ts) {
  const d = new Date(Date.parse(ts));
  if (Number.isNaN(d.getTime())) return "";
  return `${String(d.getUTCHours()).padStart(2, "0")}:` +
    `${String(d.getUTCMinutes()).padStart(2, "0")}:` +
    `${String(d.getUTCSeconds()).padStart(2, "0")}Z`;
}

// stalledBadgeLine is the Stalled badge's reading: the quiet since the last
// session output, the no-progress bound in the checks reading, and the last
// output's clock time (SPEC-045 ### CDT-836 AC4). isStalled (the CDT-697 AC5
// fold) is the only trigger, and a run with no progress time never claims the
// reading.
function stalledBadgeLine(r) {
  if (!isStalled(r)) return "";
  const c = checksById.get(r.run_id) || {};
  const last = c.last_progress_ts || "";
  const t = last ? Date.parse(last) : NaN;
  if (Number.isNaN(t)) return "";
  const quiet = stallDurationWords((Date.now() - t) / 1000);
  const clock = stallClock(last);
  return `No session output for ${quiet}.` +
    (clock ? ` Last output ${clock}.` : "");
}

// isIdleTurn is the CDT-859 AC2 fold: a run the journal still calls running whose
// checks reading says the host session ended a completed turn, no helper agent is
// running, and the idle bound has passed since that turn. It is the session's own
// reading, beside the watchdog's stalled flag and the progress reading, and a run
// wearing it never reads as plain "running".
function isIdleTurn(r) {
  if (!r || stateKey(r.state) !== "running") return false;
  const c = checksById.get(r.run_id);
  return !!(c && c.idle_turn);
}

// idleTurnBadgeLine is the idle reading's line (SPEC-044 ### CDT-859 AC2): what
// chiefd read off the session, and what it does not do. isIdleTurn is the only
// trigger. The reading is the session's own — a turn that ended with nothing
// written after it — so the line names no clock and no bound: the checks row's
// progress stamp and no-progress limit are the journal's watchdog readings, and
// the operator can move the limit, so neither is this finding's measure. It acts
// on nothing (CDT-860 owns the nudge) and wears the same grey token the stalled
// reason wears, because a quiet session is not an alarm.
function idleTurnBadgeLine(r) {
  if (!isIdleTurn(r)) return "";
  return "Idle session: the session ended a turn and has written nothing since." +
    " Chiefd names the finding; it acts on nothing.";
}

// An operator halt asks nothing: the operator stopped the run on purpose,
// and its recovery path is a fresh attempt, never a resume prompt
// (SPEC-045 M4). Triage.dc.html shows it as a plain "Stopped" row — red
// label, no highlight bar — below the runs that wait on a decision
// (CDT-698-C2 AC1).
const OPERATOR_HALT = "operator_halt";

// HALT_CAUSES words each named halt for a person in its two parts: the state
// word the row leads with, and the halt's own cause clause. The reason code is
// a journal token; the inbox row is an operator's sentence, so no code reaches
// the page and an unnamed reason never prints its code (CDT-698-C2 AC3). The
// cause is data, not prose to cut: CDT-790 AC3 prints it on a card, and
// haltCause reads it straight off this table.
const HALT_CAUSES = {
  stalled: { word: "Stalled", cause: "no session progress" },
  lease_lost: { word: "Halted", cause: "the node lost its lease" },
  reconcile_failed: { word: "Halted", cause: "the Chief could not read its state" },
  budget_exhausted: { word: "Halted", cause: "the run budget ran out" },
  handshake_failed: { word: "Could not start", cause: "the session never opened" },
  premise_undelivered: { word: "Halted", cause: "the premise never reached the session" },
  workflow_halt: { word: "Halted", cause: "the workflow asks for a decision" },
  operator_ask: { word: "Halted", cause: "your session asks a question" },
  operator_halt: { word: "Stopped", cause: "by you" },
};

// HALT_READINGS is the same table's sentence form: the state word over its
// cause clause. One table words a halt; nothing restates its prefix.
const HALT_READINGS = Object.fromEntries(
  Object.entries(HALT_CAUSES)
    .map(([reason, { word, cause }]) => [reason, `${word} · ${cause}`]),
);
const HALT_FALLBACK_READING = "Halted · it needs your decision";

// HALT_FACT_WORDS words one served halt reason for a fact cell, a Today row,
// and a Chat chip (DRIVER-RULING-904-RENDER-1, D5/D6): the halt is named in the
// operator's words — "Stopped by you" — and the journal's token
// (`operator_halt`) reaches the page nowhere. The words ride HALT_CAUSES' table,
// so the reason keeps one word source. HALT_REASON_WORDS below is the journal
// pane's shorter word; the fact table is the sentence the operator reads.
const HALT_FACT_WORDS = Object.fromEntries(
  Object.entries(HALT_CAUSES).map(([reason, { word, cause }]) => [
    reason, cause === "by you" ? `${word} ${cause}` : `${word} · ${cause}`,
  ]),
);
const HALT_FACT_FALLBACK_WORD = "It needs your decision";

function haltReasonWords(reason) {
  return HALT_FACT_WORDS[reason] || HALT_FACT_FALLBACK_WORD;
}

// decidedByWords words who answered a decision card (D6): the record's token is
// `operator` and `auto`; the row reads "by you" and "by the autopilot".
function decidedByWords(by) {
  if (by === "operator") return "by you";
  if (by === "auto") return "by the autopilot";
  return by ? `by ${by}` : "";
}

// WORKFLOW_HALT is the parked halt's reason token (SPEC-044 CDT-731 AC1),
// and APPROVAL_WAIT is the rationale prefix the autopilot writes before it
// blocks on a human answer (SPEC-033 M8).
const WORKFLOW_HALT = "workflow_halt";

// STALLED_HALT is the stall's halt-reason token (CDT-697 AC5): the journal
// names it on the run that went quiet, and the checks fold carries no halt
// record at all — both readings are one stall to the gate (CDT-763-F3 T4).
const STALLED_HALT = "stalled";
const APPROVAL_WAIT_PREFIX = "approval-wait:";

// OPERATOR_ASK is the parked ask's halt-reason token (SPEC-059 ### CDT-883 AC1):
// the session called `ask_user_question` and its turn stays open until the
// operator answers, so the run holds its slot with its session alive. The
// question rides the served halt's own ask payload — every question's text,
// each option's label and description, and the session the answer goes back to —
// so the card prints what the session asked, drops no option, and invents none.
const OPERATOR_ASK = "operator_ask";

// servedAsk picks the question a halt was parked on: the served ask payload of
// an `operator_ask` halt, and null for every halt no ask asked. The page reads
// the payload's shape and nothing else — it never parses the halt's detail.
function servedAsk(r) {
  const ask = r.halt && r.halt.reason === OPERATOR_ASK ? r.halt.ask : null;
  if (!ask || !Array.isArray(ask.questions) || ask.questions.length === 0) {
    return null;
  }
  return ask;
}

// askLines folds a served ask into the card's rows: one question's text with
// every option label the session offered, in the order it offered them.
function askLines(ask) {
  return ask.questions.map((q) => ({
    text: q.question || "",
    options: (q.options || []).map((o) => (o && o.label) || "").filter((s) => !!s),
  }));
}

// askReading words the parked ask's one-line reading: the first question the
// session asked. HALT_CAUSES' clause words a payload that named none, so the
// line never prints an empty question.
function askReading(ask) {
  const [first] = askLines(ask);
  return first && first.text
    ? `Halted · your session asks: ${first.text}`
    : HALT_READINGS[OPERATOR_ASK];
}

// parkedHaltRow is the park the operator's verbs reach: the workflow card's park
// (SPEC-044 CDT-731 AC3) and the parked question (SPEC-059 ### CDT-883 AC4) both
// keep the session alive and hold the slot, so the gate's parked admit names
// both — the same pair chief.Stop's `st.IsParked()` reads.
function parkedHaltRow(state, halt) {
  return state === "halted" && !!halt
    && (halt.reason === WORKFLOW_HALT || halt.reason === OPERATOR_ASK);
}

// workflowHaltCard picks the card question out of the halt report: the
// payload's gate and rationale fields when the served row carries them, the
// pinned detail format otherwise — read by the page's one sentence reader,
// readHaltQuestion (halt-question.js, loaded before this file), never by a copy
// of the format. Neither present answers null — the board keeps its static
// reading and never invents a question.
function workflowHaltCard(r) {
  if (!r.halt || r.halt.reason !== WORKFLOW_HALT) return null;
  let gate = r.halt.gate || "";
  let rationale = r.halt.rationale || "";
  if (!gate || !rationale) {
    const q = readHaltQuestion(r.halt.detail);
    if (q) {
      gate = gate || q.gate;
      rationale = rationale || q.rationale;
    }
  }
  if (!gate || !rationale) return null;
  return { gate: gate, rationale: rationale };
}

// workflowHaltReading words the parked run's reading from the card: the gate
// and the rationale the session waits on. An approval-wait card reads as
// "waiting for your answer" (CDT-731 D7); any other rationale names the gate
// that asked and the question it wrote.
function workflowHaltReading(card) {
  if (card.rationale.startsWith(APPROVAL_WAIT_PREFIX)) {
    return `Halted · waiting for your answer at the ${card.gate} gate`;
  }
  return `Halted · the ${card.gate} gate asks: ${card.rationale}`;
}

function haltReading(r) {
  if (!r.halt) return "Halted";
  if (r.halt.reason === WORKFLOW_HALT) {
    const card = workflowHaltCard(r);
    if (card) return workflowHaltReading(card);
  }
  const ask = servedAsk(r);
  if (ask) return askReading(ask);
  return HALT_READINGS[r.halt.reason] || HALT_FALLBACK_READING;
}

// HALT_STATE_KEYS is the halt half of the one state table (CDT-789 AC3): the
// state key each named halt words. A workflow halt is the run asking a
// question, so it words "Needs a decision" and wears the orange needs mark.
// "Stalled" names only a run with no session progress — the stall's own halt,
// the watchdog's stalled flag, or the progress reading's no_progress flag (the
// isStalled fold, which runs first) — and "Stopped" names only the halt the
// operator chose (the isStoppedByYou fold, which runs first). A handshake
// failure never reached a session, so it words "Could not start".
// HALT_STATE_FALLBACK words every other halt the same way: a lease lost, a
// state the Chief could not read, a spent budget, and an undelivered premise
// all stand in HALT_READINGS' own words as a run that needs its operator.
const HALT_STATE_KEYS = {
  workflow_halt: "needs",
  operator_ask: "needs",
  stalled: "stalled",
  operator_halt: "stopped",
  handshake_failed: "no_start",
};
const HALT_STATE_FALLBACK = "needs";

// HALT_KEYS is the closed set of state keys that word a halt asking its
// operator — the readings the kanban fold, the retry count, and the decision
// prose treat as one family. The operator's own stop is not in it: it asks for
// nothing (CDT-788 AC4), and a quiet session is the stall's own reading.
const HALT_KEYS = ["halted", "needs", "no_start"];

function isHaltKey(key) {
  return HALT_KEYS.includes(key);
}

// haltStateKey is a named halt's state key: the table's reading for the halt
// report's reason, and the fallback for a reason the table does not name. A
// halt with no report at all reads the fallback too — the run asks its operator
// either way, and the row never prints the reason code.
function haltStateKey(r) {
  const reason = (r && r.halt && r.halt.reason) || "";
  return HALT_STATE_KEYS[reason] || HALT_STATE_FALLBACK;
}

// STATE_FORMS is the one state-word table (CDT-763-C4 ruling D1, superseded
// here by SPEC-045 ### CDT-789 AC3 wherever the two conflict): the word each
// screen prints for a run, keyed by the run's state key. The forms are
// named for the screens: "triage" (Triage.html:26-58 kind word), "pill"
// (Main.html:51-97 status pill), "header" (RunDetail.html:29 badge),
// "console" (console.html:14-20 STATE column), "kanban" (Kanban.html:52-64
// state line), "bar" (Timeline.html:46-76 bar label), and "chat"
// (ChatFirst.html:47-68 aside word — Running, Stalled, Queued, Stopped,
// Shipped; CDT-763-C9 ruling I5, completed→Shipped on the bar's precedent).
// CDT-763-F2 QA F7 re-pins the entries to the chief-linear state words
// (runs.html, needs.html, console.html, timeline.html, phone.html, detail.html
// — Stalled, Stopped, Queued, Running, Shipped): the system prints no
// "Halted" word and no journal code in a state cell, so the canvas colon
// words — the halt reason joined to the halt code — retire with the canvas.
// The console form is the State column's cell (console.html:14-20), so it
// wears those words as the artboard spells them. The pill form keeps the
// lower-case board word (palette.html draws both cases).
// CDT-789 AC3 retires ruling D1's halted-equals-"Stalled" entry: a run is never
// stalled for parking at a gate. The halted entry is the needs reading it
// retires into, kept as the alias the fold's fallback words, so no screen
// composes a state on its own. haltReading keeps the long card sentence for the
// panes that print a sentence.
const STATE_FORMS = {
  running: { triage: "Running", pill: "running", header: "Running",
    console: "Running", kanban: "Running", bar: "running", chat: "Running" },
  claimed: { triage: "Claimed", pill: "claimed", header: "Claimed",
    console: "Claimed", kanban: "Claimed", bar: "claimed", chat: "Claimed" },
  new: { triage: "Queued", pill: "queued", header: "Queued",
    console: "Queued", kanban: "Queued", bar: "queued", chat: "Queued" },
  waiting: { triage: "Queued", pill: "queued", header: "Queued",
    console: "Queued", kanban: "Queued", bar: "queued", chat: "Queued" },
  // suspended is the park SPEC-054 adds: the runner is unloaded, the slot is
  // free, and only an operator resume moves the run. It is no failure, so it
  // wears no halt reading and no red mark.
  suspended: { triage: "Suspended", pill: "suspended", header: "Suspended",
    console: "Suspended", kanban: "Suspended", bar: "suspended",
    chat: "Suspended" },
  completed: { triage: "Completed", pill: "completed", header: "Completed",
    console: "Completed", kanban: "Shipped", bar: "shipped",
    chat: "Shipped" },
  // shipped words the run the operator stopped on a ticket that shipped
  // (SPEC-044 CDT-812 AC3): the ship is the reading, on every screen, so a
  // Stop after the ship never reads as a red Stopped. The journal row stays
  // run_halted with reason operator_halt — the word is a reading.
  shipped: { triage: "Shipped", pill: "shipped", header: "Shipped",
    console: "Shipped", kanban: "Shipped", bar: "shipped",
    chat: "Shipped" },
  failed: { triage: "Failed", pill: "failed", header: "Failed",
    console: "Failed", kanban: "Failed", bar: "failed", chat: "Failed" },
  needs: { triage: "Needs a decision", pill: "needs a decision",
    header: "Needs a decision", console: "Needs a decision",
    kanban: "Needs a decision", bar: "needs a decision",
    chat: "Needs a decision" },
  no_start: { triage: "Could not start", pill: "could not start",
    header: "Could not start", console: "Could not start",
    kanban: "Could not start", bar: "could not start",
    chat: "Could not start" },
  halted: { triage: "Needs a decision", pill: "needs a decision",
    header: "Needs a decision", console: "Needs a decision",
    kanban: "Needs a decision", bar: "needs a decision",
    chat: "Needs a decision" },
  stopped: { triage: "Stopped", pill: "stopped",
    header: "Stopped", console: "Stopped",
    kanban: "Stopped", bar: "stopped", chat: "Stopped" },
  stalled: { triage: "Stalled", pill: "stalled",
    header: "Stalled", console: "Stalled",
    kanban: "Stalled", bar: "stalled", chat: "Stalled" },
};

// chatStateWord is the chat aside's row word (ChatFirst.html:47-68, ruling
// I5): the chat form's board word for the run's key. CDT-763-F2 (driver item
// R5, ruling L2.2b): the state carrier reads "queued" — the F4 spawn-slot
// reading leaves the state word (the waiter's place rides its meta line).
function chatStateWord(r) {
  return stateForm(r, "chat");
}

// STATE_ICON is the system's status icons (CDT-763-F2 ruling point 3;
// T17 — the chief-linear _icons.sh sources, verbatim): the queued dashed
// circle, the running half circle, the stalled orange !, the stopped red x,
// and the done filled check. The icons are the ONLY coloured elements in the
// system — their fills and strokes read the state tokens (--q/--run/--stall/
// --stop/--done), and the state text next to them stays grey.
// CDT-789 AC3 adds the two marks the chief-linear source does not carry, in the
// same icon language at the same 14×14 geometry, one state colour each: the
// orange needs mark (a filled --stall circle with a white question, the run
// asking its operator) and the could-not-start mark (a filled --stop circle
// with a white power glyph, a session that never opened).
const STATE_ICON = {
  queued:
    '<svg width="14" height="14" viewBox="0 0 14 14"><circle cx="7" cy="7" r="5.5" fill="none" stroke="var(--q)" stroke-width="1.5" stroke-dasharray="2.2 2"/></svg>',
  running:
    '<svg width="14" height="14" viewBox="0 0 14 14"><circle cx="7" cy="7" r="5.5" fill="none" stroke="var(--run)" stroke-width="1.5"/><path d="M7 3.5a3.5 3.5 0 010 7z" fill="var(--run)"/></svg>',
  stalled:
    '<svg width="14" height="14" viewBox="0 0 14 14"><circle cx="7" cy="7" r="6" fill="var(--stall)"/><path d="M7 3.8v3.7" stroke="#fff" stroke-width="1.6" stroke-linecap="round"/><circle cx="7" cy="9.9" r=".95" fill="#fff"/></svg>',
  needs:
    '<svg width="14" height="14" viewBox="0 0 14 14"><circle cx="7" cy="7" r="6" fill="var(--stall)"/><path d="M5.5 5.4A1.55 1.55 0 117.4 7.6c-.55.35-.9.75-.9 1.45" fill="none" stroke="#fff" stroke-width="1.5" stroke-linecap="round"/><circle cx="6.5" cy="10.6" r=".95" fill="#fff"/></svg>',
  no_start:
    '<svg width="14" height="14" viewBox="0 0 14 14"><circle cx="7" cy="7" r="6" fill="var(--stop)"/><path d="M7 3.4v3.3" stroke="#fff" stroke-width="1.5" stroke-linecap="round"/><path d="M4.9 5.2a3.1 3.1 0 104.2 0" fill="none" stroke="#fff" stroke-width="1.5" stroke-linecap="round"/></svg>',
  stopped:
    '<svg width="14" height="14" viewBox="0 0 14 14"><circle cx="7" cy="7" r="6" fill="var(--stop)"/><path d="M4.9 4.9l4.2 4.2M9.1 4.9l-4.2 4.2" stroke="#fff" stroke-width="1.5" stroke-linecap="round"/></svg>',
  done:
    '<svg width="14" height="14" viewBox="0 0 14 14"><circle cx="7" cy="7" r="6" fill="var(--done)"/><path d="M4.4 7.2l1.8 1.8 3.5-3.7" fill="none" stroke="#fff" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>',
  // The park's mark (SPEC-054 AC7): the queued language's dashed circle — the
  // run is not running and waits to be started again — with the pause bars
  // inside it. One state colour, like every other mark.
  suspended:
    '<svg width="14" height="14" viewBox="0 0 14 14"><circle cx="7" cy="7" r="5.5" fill="none" stroke="var(--q)" stroke-width="1.5" stroke-dasharray="2.2 2"/><path d="M5.9 4.9v4.2M8.1 4.9v4.2" stroke="var(--q)" stroke-width="1.5" stroke-linecap="round"/></svg>',
};

// stateIconKey folds a run row onto the icon key: the run's own state key,
// split the way the STATE column splits it (CDT-789 AC3) — a run with no
// session progress wears the stall icon, the run that asks a decision wears the
// orange needs mark, the session that never opened wears the power mark, and
// every run the operator stopped (and every failure) wears the stop icon. The
// fold fails closed to queued (the G2 fail-closed pattern).
function stateIconKey(r) {
  const k = stateRenderKey(r);
  if (k === "completed" || k === "shipped") return "done";
  if (k === "stalled") return "stalled";
  if (k === "suspended") return "suspended";
  if (k === "needs" || k === "halted") return "needs";
  if (k === "no_start") return "no_start";
  if (k === "stopped" || k === "failed") return "stopped";
  if (k === "running" || k === "claimed") return "running";
  return "queued";
}

// iconNode parses one page-owned SVG source through DOMParser and imports it
// — the sheet ships no innerHTML assignment, so the source lands as a node,
// never as markup.
//
// The parse carries the SVG namespace (CDT-763-F2 QA F1). The STATE_ICON
// sources are the artboard's inline HTML, where the HTML parser supplies the
// namespace; the same bytes through "image/svg+xml" parse to namespace-less
// elements (namespaceURI null, no CSSStyleDeclaration) that are not SVG
// elements at all: Chrome paints them with the canvas default, so every icon
// read black and the queued dashed circle and the running outline — fill:none
// with a var() stroke — painted nothing. With the namespace declared the
// imported tree is real SVG and the source's own var() paints resolve on the
// served page (measured: --stall rgb(224,122,46), --q rgb(154,154,163)), so
// the STATE_ICON strings stay the _icons.sh bytes (T17).
const SVG_NS = "http://www.w3.org/2000/svg";
const SVG_NS_ATTR = ' xmlns="' + SVG_NS + '"';

function iconNode(src) {
  if (!src) return null;
  const doc = new DOMParser().parseFromString(
    src.replace("<svg", "<svg" + SVG_NS_ATTR), "image/svg+xml");
  const root = doc.documentElement;
  // Fail closed: a source that does not parse as SVG paints nothing, and a
  // namespace-less node would reach the page as an unpainted black box.
  if (!root || root.namespaceURI !== SVG_NS) return null;
  const svg = document.importNode(root, true);
  svg.setAttribute("aria-hidden", "true");
  return svg;
}

function swapIcon(node, next) {
  const old = node && node.querySelector("svg");
  if (old && next) old.replaceWith(next);
  else if (next && node) node.prepend(next);
}

function setBandWord(node, word) {
  if (!node) return;
  for (const child of Array.from(node.childNodes)) {
    if (child.nodeType === 3 && child.textContent.trim()) child.textContent = word;
  }
}

// stateIconNode is the row's icon: the STATE_ICON source for the run's key.
function stateIconNode(r) {
  return iconNode(STATE_ICON[stateIconKey(r)]);
}

// runGlyphCell is the row's first cell. The glyph column is the state icon
// now (CDT-763-F2 T17: the Console's RUN_GLYPHS died with the canvas artboard
// — the row leads with the same five icons every screen wears). Its
// data-state is the icon key, so a DOM probe can name the state, and its
// tooltip names the state in the same words the STATE column prints.
function runGlyphCell(r) {
  const word = badgeText(r, "console");
  const cell = el("span", "run-glyph");
  const icon = stateIconNode(r);
  if (icon) cell.appendChild(icon);
  cell.dataset.state = stateIconKey(r);
  cell.setAttribute("role", "img");
  cell.setAttribute("aria-label", word);
  cell.title = word;
  return cell;
}

// STAGE_WORDS is the workflow's fixed shape, the six stages the artboard names
// (Timeline.html:78-90). CDT-872 retires the Today working card's static stage
// bar, so the table's one carrier is the Timeline lane: TIMELINE_LADDER_WORDS
// spells the served phase ladder in these words, and a numeric stage reads them
// by index.
const STAGE_WORDS = ["Scope", "Plan", "Build", "Tech Lead review", "QA", "Ship"];

// stateForm is the table's one read: the word the named screen prints. A
// run with no state is the artboard's "queued" — a run the journal has not
// moved is queued. The run the operator stopped rides the table's key
// "stopped"; every other halt wears the stalled words, and the parked
// halt's card sentence stays haltReading's.
function canonicalStateWord(r) {
  const key = stateRenderKey(r) || "new";
  const words = STATE_FORMS[key] || STATE_FORMS.new;
  return words.triage;
}

function stateForm(r, form) {
  return canonicalStateWord(r);
}

// isStoppedByYou names the halt the operator chose: the journal state is a
// named halt and its reason is the stop verb's own.
function isStoppedByYou(r) {
  return !!r && stateKey(r.state) === "halted"
    && !!r.halt && r.halt.reason === OPERATOR_HALT;
}

// isShippedStop names the run the operator stopped on a ticket that shipped
// (SPEC-044 CDT-812 AC3): chiefd serves the shipped reading (chief/board.go
// foldLiveWork) and the page carries no copy of the store rule. The journal
// row stays run_halted with reason operator_halt — the reading changes the
// word and the icon, never the record.
function isShippedStop(r) {
  return isStoppedByYou(r) && !!r && r.shipped === true;
}

// A halted attempt whose ticket has a shipped version is shipped history on
// every surface, regardless of the served operator flag.
function isShippedHalt(r) {
  return !!r && stateKey(r.state) === "halted" && !!r.shipped_version;
}

// A queued release watch with no halt is an operator decision, not a plain
// queued run. Stalled and named-halt readings keep their more specific keys.
function isNeedsDecisionRow(r) {
  return !!r && r.needs_operator === true && !isShippedHalt(r)
    && !r.halt && !isStalled(r);
}

// stateRenderKey is the state key the word and the icon print: the board's
// reading (runStateKey) with the shipped stop reading ahead of it, because a
// run that shipped reads Shipped wherever the Chief names its state
// (SPEC-044 CDT-812 AC3). Grouping, band membership, verbs, and actions keep
// reading the underlying run state; shipped halts are history even when the
// served operator flag is stale.
function stateRenderKey(r) {
  if (isShippedStop(r) || isShippedHalt(r)) return "shipped";
  if (isNeedsDecisionRow(r)) return "needs";
  return runStateKey(r);
}

// runStateKey is the board's reading of one run: the stalled fold, the
// operator-halt fold, and the spawn-slot-wait fold applied. A run the
// operator stopped is its own state for the board — it waits on no one.
// The waiting fold (CDT-721-C5) rides last: a run the admission gate
// queued on host capacity carries the payload's slot "waiting" marker,
// which outranks the journal state — the journal keeps calling the run
// running until it spawns (C4 AC2), so a starved run never reads as plain
// "running". A waiter heartbeats its lease, so the stalled fold cannot
// claim it, and needs-you keeps precedence by this fold order.
function runStateKey(r) {
  if (isReleaseEpisode(r) && r.needs_operator !== true) {
    const key = stateKey(r.state);
    if (key === "completed" || key === "failed") return key;
    if (isStoppedByYou(r)) return "stopped";
    return "running";
  }
  if (isStoppedByYou(r)) return "stopped";
  if (isStalled(r)) return "stalled";
  if (r.slot === "waiting") return "waiting";
  const key = stateKey(r.state);
  return key === "halted" ? haltStateKey(r) : key;
}

// SPAWN_SLOT_WAITING is the spawn-slot meta reading (CDT-763-F2 ruling
// T5.1, driver item R5 — supersedes the C4-F2 ratified "Waiting · spawn
// slot" and CDT-721-C5's host suffix): the card meta line names the wait
// and the autopilot that will spend the slot. The "on claude" host suffix
// dies — the host is the slot ledger's own fact, never a suffix the page
// composes.
const SPAWN_SLOT_WAITING = "Waiting for a slot · Autopilot auto";

function spawnSlotReading(r) {
  return SPAWN_SLOT_WAITING;
}

// queueSlots is the served slot ledger (/v1/queue, the queue's own order),
// the source the after-reading names the waiter's place from (T5.1).
let queueSlots = [];

function slotGrantCapacity(events) {
  for (const ev of Array.isArray(events) ? events : []) {
    const payload = ev && ev.payload || {};
    if (payload.effect !== "slot.grant") continue;
    const cap = payload.intent && payload.intent.host_cap;
    if (Number.isInteger(cap) && cap > 0) return cap;
  }
  return 0;
}

function heldQueueSlots() {
  return queueSlots.filter((s) => s.state === "held");
}

function servedHostCapacity() {
  const docs = window.__conf && window.__conf.live && window.__conf.live.docs || {};
  const held = heldQueueSlots();
  const ids = held.map((s) => s.run_id).filter(Boolean);
  const read = (id) => {
    const raw = `/v1/runs/${id}/events`;
    const encoded = `/v1/runs/${encodeURIComponent(id)}/events`;
    let doc = docs[raw] || docs[encoded];
    if (!doc && window.__live && typeof window.__live.lookup === "function") {
      doc = window.__live.lookup(raw) || window.__live.lookup(encoded);
    }
    return slotGrantCapacity(doc && doc.events);
  };
  for (const id of ids) {
    const cap = read(id);
    if (cap) return cap;
  }
  if (typeof timelineEvts !== "undefined") {
    for (const events of timelineEvts.values()) {
      const cap = slotGrantCapacity(events);
      if (cap) return cap;
    }
  }
  if (!ids.length) {
    for (const [path, doc] of Object.entries(docs)) {
      if (!path.endsWith("/events")) continue;
      const cap = slotGrantCapacity(doc && doc.events);
      if (cap) return cap;
    }
  }
  return 0;
}

function slotUseReading() {
  const held = heldQueueSlots().length;
  const cap = servedHostCapacity();
  return cap ? `${held} of ${cap} in use` : `${held} in use`;
}

// slotAfterReading words a spawn-slot waiter's order (CDT-763-F2 ruling
// T5.1, driver item R5; T20 — the chief-linear sources are the copy
// authority, runs.html:17 "After CDT-672"): the run the served ledger shows
// holding the slot ahead of it, by the ticket the holder's row names. A
// waiter with no holder ahead of it in the ledger names nothing (D3 — no
// placeholder); the no-holder fallback is spawnSlotReading's sentence, and
// it never depicts on this dataset.
function slotAfterReading(r) {
  const i = queueSlots.findIndex((s) =>
    s.run_id === r.run_id && s.state === "waiting");
  if (i < 0) return "";
  for (let j = i - 1; j >= 0; j -= 1) {
    const s = queueSlots[j];
    if (s.state !== "held") continue;
    const holder = runs.find((x) => x.run_id === s.run_id);
    return `After ${holder ? runKey(holder) : s.run_id}`;
  }
  return "";
}

const TERMINAL_STATES = ["completed", "failed"];

// --- The run board ---------------------------------------------------
// Every field is the API's own (GET /v1/runs). The console view groups
// runs by ticket, each run shown as its attempt (SPEC-045 AC5); the home
// inbox lists the same rows by urgency.

let runs = [];
let todayDigestRows = null;
let selectedRun = "";
let selectedDecision = "";
// decisionChoice is the verb the operator's card pick names (CDT-763-F3
// ruling T5): the choice cards select and the acts row posts, so the pane
// carries the pick. "" means no pick — the acts row wears the recommended
// verb. The pick is scoped to the run the pane answers.
let decisionChoice = "";
let decisionChoiceRun = "";
// decisionCardsPost is the gate-less pane's control law (CDT-904 recovery r3,
// D4): true while the answer box stands down, so the action cards post their own
// verbs and the acts row's primary leaves the paint. Set by renderAnswerGate,
// read by renderDecisionActs and by the card click; cleared with the pane.
let decisionCardsPost = false;
// progressTS maps a run id to the session's last progress time, read from
// GET /v1/checks (CDT-671). The detail's Last output fact is the one copy.
let progressTS = new Map();
// checksById keeps each run's full checks row, the source of the stalled
// fold (CDT-697 AC5) and of the Why-it-halted reading.
let checksById = new Map();
// helperSet is the selected run's helper-agent reading, served by
// GET /v1/runs/{run}/subagents (SPEC-045 ### CDT-836 AC1). It carries the rows
// chiefd read off the host session tree plus the reason an empty set names —
// the page never reads the session directory itself.
let helperSet = { run_id: "", subagents: [], reason: "" };

// CDT-763-C2 AC1's state-word rank (STATE_ORDER/stateRank) retires with
// CDT-790 AC1: sortRuns orders every screen that draws runs and the group order
// RUN_SORT_GROUPS is the only rank the page ships. CDT-789 AC3 words the states
// (STATE_FORMS) and HALT_CAUSES words each halt; nothing reads a state rank.

// pageRead is the per-page first-read state (SPEC-064 ### CDT-904 AC2):
// loading, empty, and error are three distinct states, and only the second is
// an absence the operator is told about. One entry per page read — `runs` is
// the board read every page paints from, `digest` the Today page's own read,
// `chat` the Chat seed. The value is "in-flight" until the first response
// lands, "resolved" after one, and "failed" when the read itself failed.
// Every empty-state paint asks this first, so an in-flight page never paints
// an empty message, an empty box, or a decision form.
const pageRead = { runs: "in-flight", digest: "in-flight", chat: "in-flight" };

const READ_FLIGHT = "in-flight";
const READ_SERVED = "resolved";
const READ_FAILED = "failed";

// READ_EMPTY words a read that failed: a named error state, never the
// collection's empty words (AC2).
const READ_EMPTY = {
  inbox: "The Chief is unreachable — the runs did not read.",
  board: "The Chief is unreachable — no run row read.",
  digest: "The Chief is unreachable — the day did not read.",
  chat: "The Chief is unreachable — the thread did not read.",
};

// READ_WORDS is the in-flight line each region paints: a loading placeholder
// that keeps the page's layout (AC2).
const READING_RUNS = "Reading runs…";

const READ_WORDS = {
  inbox: READING_RUNS,
  board: READING_RUNS,
  digest: READING_RUNS,
  decision: READING_RUNS,
  chat: READING_RUNS,
};

// todaySectionWords is one Today section's absence line (CDT-904 AC2/AC22):
// in flight it names the read, a failed read names the failure, and only a
// served day speaks its own empty words.
function todaySectionWords(empty) {
  if (pageRead.digest === READ_FLIGHT) return READ_WORDS.digest;
  if (pageRead.digest === READ_FAILED) return READ_EMPTY.digest;
  return empty;
}

// TODAY_DIGEST_URL is the Today page's own read: the board rows beside the
// day's decision-card set, which the plain board read answers without
// (chief/api.go's digest gate, SPEC-056 ### CDT-872 AC2). Only the page that
// prints the cards asks for it, so no other view pays the ledger walk
// (SPEC-044 ### CDT-822 AC2's cost law).
const TODAY_DIGEST_URL = "/v1/runs?digest=today";

function scheduleMockupRender() {
  if (typeof window.__cdt904Schedule === "function") window.__cdt904Schedule();
}

// refreshTodayDigest paints the Today digest from the read that carries the
// day's decision cards. It rides the board's cadence and the view switch — the
// timeline's journal rows (refreshTimeline) are the shipped pattern for a
// view-scoped read. It takes the board's cadence, not a new timer, and a read
// that lands after the operator left the page paints nothing.
async function refreshTodayDigest() {
  if (document.body.dataset.view !== "summary") return;
  let doc;
  try {
    doc = await getJSON(TODAY_DIGEST_URL);
  } catch (err) {
    // CDT-904 AC2: a digest read that failed names itself — Today paints the
    // named error state, never the day's empty words. The foot still words the
    // board's own refusal.
    pageRead.digest = READ_FAILED;
    todayDigestRows = null;
    renderSummary(runs);
    scheduleMockupRender();
    return;
  }
  const rows = doc && Array.isArray(doc.runs) ? doc.runs : null;
  if (!rows || document.body.dataset.view !== "summary") return;
  todayDigestRows = rows;
  // CDT-904 AC2: the served reading is what lets an empty section paint its
  // empty line at all — before this the page was in flight.
  pageRead.digest = READ_SERVED;
  renderSummary(rows);
  scheduleMockupRender();
}

async function refreshBoard() {
  try {
    const [runsDoc, queueDoc, checksDoc] = await Promise.all([
      getJSON("/v1/runs"), getJSON("/v1/queue"), getJSON("/v1/checks"),
    ]);
    // CDT-904 AC2: the served reading is what makes an absence speakable. Until
    // this line runs the page is in flight and every empty region paints its
    // loading placeholder; a served read paints the real empty state.
    pageRead.runs = READ_SERVED;
    runs = runsDoc.runs || [];
    if (Number.isSafeInteger(runsDoc.seq) && runsDoc.seq > journalCursor) {
      journalCursor = runsDoc.seq;
    }
    queueSlots = queueDoc.slots || [];
    const checks = checksDoc.checks || [];
    progressTS = new Map(checks.map((c) => [c.run_id, c.last_progress_ts || ""]));
    checksById = new Map(checks.map((c) => [c.run_id, c]));
    renderSummary(runs);
    // CDT-872 AC2: the digest rows the page prints include the day's decision
    // cards, and the plain board read answers without them — this is the page's
    // own read, taken on the board's cadence (the timeline's journal rows are
    // the shipped pattern for a view-scoped read).
    refreshTodayDigest();
    renderInbox(runs);
    renderDecision(runs);
    // CDT-872 AC5: the phone Needs-you head ends in the node chip, and AC1's
    // Chat column reads the node's facts — both repaint on this cadence, from
    // the served hostname the foot words.
    renderNodeChip();
    // CDT-890 AC4: the status line is the rail's footer block, painted on every
    // page from the same served rows the Runs modes draw.
    renderRailStatus();
    if (document.body.dataset.view === "chat") {
      renderChatContext(boardRows(runs));
    }
    // CDT-868 AC3: the three modes read one row set and one filter, so the
    // mode that is up repaints on this cadence and the other two keep their
    // last paint for the next switch.
    paintRunsModes(runs);
    // The Halts/Queue/Checks lists and the graph picker retired with
    // CDT-763-F3 ruling T9: the checks rows still feed the stalled fold and
    // the det pane's Last output fact, and the queue's slots still feed the
    // after-reading (queueSlots above) — the panels that printed them raw are
    // gone.
    refreshSelected();
    refreshDecisionOutput();
    // The timeline's journal rows land on the board's cadence too, while the
    // timeline is the view (CDT-698-C6 AC2).
    if (document.body.dataset.view === "runs" && runsMode === "timeline") {
      refreshTimeline();
    }
    $("conn").dataset.state = "live";
    // CDT-763-F2 (driver item R2): the foot words the node — the served
    // hostname over the runner word — never the bare connection word. The
    // dot keeps the live/down colour.
    // CDT-904 AC6: the live reading paints no connection word at all — the
    // green dot is the one connection state, and `connecting…` belongs to the
    // unread page alone. A live read never words "connecting…".
    $("conn-text").textContent = "";
  } catch (err) {
    // CDT-904 AC2: the read failed. Every page names the failure instead of
    // painting an empty collection, and the foot's one connection word returns.
    pageRead.runs = READ_FAILED;
    pageRead.digest = READ_FAILED;
    $("conn").dataset.state = "down";
    $("conn-text").textContent = "The Chief is unreachable: " + err.message;
    renderInbox(runs);
    renderDecision(runs);
    renderRailStatus();
    paintRunsModes(runs);
    renderSummary(runs);
  }
}

// badgeText is the STATE column's reading: the run's state in the named
// screen's words (STATE_FORMS), never the raw journal state text (CDT-763-C4
// AC3). A run waiting for a spawn slot keeps the C5 reading (CDT-721-C5 AC1).
// badgeText is the state word a cell wears. CDT-763-F2 (driver item R5,
// ruling L2.2b): the state carrier reads "queued" — the spawn-slot waiter's
// pill is the queued word (the F4 reading rides the meta lines only).
function badgeText(r, form) {
  return stateForm(r, form);
}

// queueFact is the run's Queue fact: the waiting runner's position, and
// when the payload names the refused grant's host, the fact names the
// spawn slot it waits on (CDT-721-C5); otherwise the slot state stands.
// CDT-763-F2 (ruling T5.1): the "on claude" host suffix dies — the host is
// the ledger's own fact, never a suffix the page composes.
function queueFact(r) {
  if (!r.queue_position) return r.slot;
  return r.slot_host
    ? `#${r.queue_position} waiting · slot`
    : `#${r.queue_position} waiting`;
}

// --- The Needs-you inbox (CDT-674 AC1, CDT-697 AC1/AC5) ---------------
// The home leads with the runs that need a decision: halted and stalled
// runs first, then the live ones. A row is a pick: it fills the decision
// pane beside it. The actions live in the pane, not in small row buttons
// (CDT-697 AC2).
// inboxRows is the Needs-you screen's row set (CDT-763-C2 AC1): every run the
// journal has not finished, in the page's one order (CDT-790 AC1) — the runs
// that wait on a decision lead, and inside that group the newest journal event
// leads. The view narrows it to the runs that wait on you (renderInbox).
function inboxRows(rows) {
  const live = rows.filter((r) => runStateKey(r) !== "completed");
  return sortRuns(live);
}

// waitsOnOperator is the server's reading, folded (CDT-788 AC1). chiefd
// computes the live-work rules once on GET /v1/runs (R1–R5) and serves
// `needs_operator`: a halt the operator did not choose, or a run the watchdog
// reading says went quiet, that is neither superseded by the ticket's newest
// attempt, resolved by its shipped attempt, nor archived — and never a failed
// run, which is terminal history (Step-5 rulings Q1/Q2). The page carries no
// copy of that rule. This reverses CDT-763-F2 ruling L2.2/T5.6: the run you
// stopped is Done-side history (R3, AC4), so it is not a needs-you row.
function waitsOnOperator(r) {
  return !!r && r.needs_operator === true && !isShippedHalt(r) && !isStoppedByYou(r);
}

// retryBudgetSpent is the halt's own budget verdict: the run whose halt reports
// no retries left has none to spend, so the gate refuses Retry (CDT-811 AC1).
// A run that names no halt carries no budget, so its fresh attempt stands. The
// halt the operator chose is exempt: its budget is 0 by design (SPEC-045 M4)
// and its ruled recovery path is that fresh attempt (CDT-763-F2 ruling T5.6).
function retryBudgetSpent(r) {
  return !!r && !!r.halt && r.halt.retry_remaining <= 0 && !isStoppedByYou(r);
}

// allowedActionsFor folds one run row through the ACTIONS gate: the same
// table the detail header uses, applied to the board row's own fields. A
// stalled run is gated as halted: it waits on the operator, and the Chief
// answers any verb its budget gate refuses with the typed refusal, shown
// verbatim (SPEC-045 AC7). The run the operator stopped is gated as stopped
// (CDT-763-F2 ruling L2.2/T5.6, driver item R4): its recovery path is the
// fresh attempt — Retry, the verb the gate's stopped from-list admits — and
// the verbs a live run takes (resume, stop) refuse, the way the Chief's own
// budget gate refuses them (the operator_halt budget stays 0). The stalled
// halt admits Stop as well (CDT-763-F3 ruling T4).
function allowedActionsFor(r) {
  const stopped = isStoppedByYou(r);
  const state = stopped ? "stopped" : (isStalled(r) ? "halted" : stateKey(r.state));
  const parked = parkedHaltRow(state, r.halt);
  // The same stall reading gateActions carries (CDT-763-F3 ruling T4): the
  // journal's halted/stalled row, and the checks-fold row whose fold names no
  // halt at all.
  const stalledHalt = state === "halted"
    && (!r.halt || r.halt.reason === STALLED_HALT);
  return ACTIONS.filter((a) =>
    (stopped ? a.verb === "retry" : (a.from.includes(state) || (a.parkedHaltToo && parked)
      || (a.stalledHaltToo && stalledHalt)))
    && !(a.exceptParkedHalt && parked)
    && !(a.needsResumeRoute && r.resume_supported !== true)
    && !(a.refusesSpentBudget && retryBudgetSpent(r)));
}

// inboxKind is the Triage row's kind word (Triage.html:26-58): the
// STATE_FORMS triage form — Stalled, Stopped, Running, Queued — never the
// raw journal state. CDT-763-F2 (driver item R5, ruling L2.2b): the state
// carrier reads "queued" — the spawn-slot waiter's kind is the Queued word,
// and its place in the queue moves to the row's meta (the after-reading).
// The run parked at #N in the queue names its place.
function inboxKind(r) {
  const k = runStateKey(r);
  if (k === "new") return r.queue_position ? `Queued #${r.queue_position}` : "Queued";
  return stateForm(r, "triage");
}

// The row's subject line is bounded so the row stays one line high at the
// artboard's 360 px column width.
const ROW_TITLE_CHARS = 80;

// The F1 title dedup (driver item S5) retired in CDT-763-F3 ruling T1: the
// prefix-eat that led here is gone, because the artboard words the journaled H1
// verbatim — "CDT-600 dogfood" under the CDT-600 key (runs.html:3, needs.html:8,
// today.html). subjectOf's whole-string case-fold test is the only dedup left.

const PROBE_KEY = "probe";
const AD_HOC_KEY = "ad hoc";
const NATIVE_HOST = "native";

function postreleaseVersion(r) {
  const match = String(r && r.run_id || "").match(/^postrelease:(.+)$/);
  return match ? match[1] : "";
}

function runKey(r) {
  if (isReleaseEpisode(r)) return r.release.version;
  if (r.ticket && String(r.ticket).startsWith("dogfood-host-smoke-")) {
    const host = hostWord(r.host, "mono")
      || String(r.ticket).replace(/^dogfood-host-smoke-/, "");
    return `dogfood-${host}`;
  }
  if (r.ticket) return r.ticket;
  return ticketlessKey(r);
}

// servedRuns is the page's one guarded read of the served board (SPEC-003).
function servedRuns() {
  return typeof runs !== "undefined" && Array.isArray(runs) ? runs : [];
}

// phaseOrState owns the release/phase decision for every view. Null marks a
// release watch's empty phase; labeled keeps the board's "phase …" wording.
function phaseOrState(r, fallback, labeled = false) {
  const served = servedRuns().find((row) => row.run_id === r.run_id) || null;
  r = served || r;
  if (isReleaseEpisode(r)) return null;
  // Phase names are lowercase words everywhere (driver ruling FINAL-4 U5,
  // as in the mockup's board and timeline rows).
  const phase = typeof r.phase === "string" ? r.phase.trim().toLowerCase() : "";
  if (phase) return labeled ? `phase ${phase}` : phase;
  return typeof fallback === "function" ? fallback() : fallback;
}

// phaseCell is the labelled phase-cell view of that one reader.
function phaseCell(r, labeled = true) {
  return phaseOrState(r, () => "", labeled) || "";
}

function phaseOrElse(r, fallback) {
  const phase = phaseCell(r, false);
  return phase || (typeof fallback === "function" ? fallback() : fallback);
}

function humanRunId(value) {
  return String(value || "").replace(/[-_]+/g, " ").replace(/\s+/g, " ").trim();
}

function isSetupProbe(r) {
  const id = String(r && r.run_id || "");
  return id === "devteam-setup-probe" || /(^|[-_])setup[-_]probe($|[-_])/.test(id)
    || (!id && r.host === NATIVE_HOST);
}

function ticketlessKey(r) {
  const version = postreleaseVersion(r);
  if (version) return version;
  if (r.host === NATIVE_HOST) return PROBE_KEY;
  if (isSetupProbe(r)) return PROBE_KEY;
  return humanRunId(r.run_id) || humanRunId(r.host) || "untitled-run";
}

function ticketlessTitle(r) {
  const version = postreleaseVersion(r);
  if (version) return `Release watch ${version}`;
  if (isSetupProbe(r)) return "Setup probe (native runner)";
  return humanRunId(r.run_id) || humanRunId(r.host) || "Untitled run";
}

// Ticketed titles retain the existing dedup; ticketless titles never fall back
// to an empty subject when the served row has no title.
function subjectOf(r) {
  const key = runKey(r);
  const s = firstLine(r.title);
  if (!r.ticket) return s || ticketlessTitle(r) || key;
  return s && s.toLowerCase() === key.toLowerCase() ? "" : s;
}

// runSubject is that subject bounded to the row.
function runSubject(r) {
  return clip(subjectOf(r), ROW_TITLE_CHARS);
}

// runSubjectLine is the subject with the attempt suffix a "-rN" run id names
// (CDT-698-C2 AC3): " · attempt 2" rides the subject the row words.
function runSubjectLine(r) {
  const subject = runSubject(r);
  if (!subject) return "";
  return r.attempt > 1 ? `${subject} · attempt ${r.attempt}` : subject;
}

// stintNumber is the one stint reading every view prints (DRIVER-RULING-904-
// FINAL-3 T5): chiefd's served stint, falling back to the attempt only when a
// row carries no stint field.
function stintNumber(r) {
  return (r && (r.stint || r.attempt)) || 1;
}

// runElapsedSourceTS is the start of the run's current stint (DRIVER-RULING-
// 904-FINAL-3 T4): the latest transition into running in the served lifecycle.
// Later resumes therefore replace earlier claims instead of ageing the whole run.
function runElapsedSourceTS(r) {
  const life = r && Array.isArray(r.lifecycle) ? r.lifecycle : [];
  let best = "";
  let bestT = -Infinity;
  for (const row of life) {
    if (!row || (row.kind !== "run_claimed" && row.kind !== "run_started"
      && row.kind !== "run_resumed")) continue;
    const t = Date.parse(row.ts);
    if (!Number.isNaN(t) && t > bestT) { bestT = t; best = row.ts; }
  }
  return best || (r && r.last_heartbeat_ts) || "";
}

// runAgeReadTS is the age cell's source: a running run measures from its
// stint start; every other row keeps the shared newest-stamp age source.
function runAgeReadTS(r) {
  if (r && runGroupKey(r) === "running") return runElapsedSourceTS(r);
  return runAgeSourceTS(r);
}

// inboxTitle words a row that prints no id cell of its own — the phone's run
// list, the chat rail, the notice head, the palette and kanban picks: the key
// over the subject, the artboard's composite line (phone.html, chat.html).
// A subject that duplicates the key leaves, so a run is named once.
function inboxTitle(r) {
  const key = runKey(r);
  const subject = runSubject(r);
  return subject ? `${key} · ${subject}` : key;
}


// inboxMeta words the needs inbox row (needs.html:8 .c): the run's own
// reading, the runs row's one reader. CDT-763-F2 QA F7 aligns the line with
// the artboard — "Stalled, 1 retry left", "Stopped by you", "After CDT-672" —
// so the host leaves this line (the runs row's chip wears it, and needs.html
// draws none) and the retry count takes the artboard's words.
function inboxMeta(r) {
  if (r.halt) return shortHaltReason(r);
  return runsMeta(r);
}

function inboxRow(r) {
  const row = el("div", "inbox-row");
  conf(row, 'data-conf="inbox-item"');
  row.dataset.state = runStateKey(r);
  // Only a run that waits on the operator takes the highlight bar: the run
  // you stopped is a plain row (CDT-698-C2 AC1).
  if (waitsOnOperator(r)) row.dataset.needs = "you";
  if (r.run_id === selectedDecision) row.dataset.selected = "true";

  // The artboard's .it row (needs.html:8): the state icon over the text
  // column — the id and the age on one spread line, the title, the grey meta.
  const pick = runLink("inbox-pick", r.run_id);
  pick.appendChild(stateIconNode(r));
  const tx = el("span", "inbox-tx");
  const a = el("span", "inbox-a");
  a.appendChild(el("span", "inbox-id mono", runKey(r)));
  a.appendChild(el("span", "inbox-age", fmtAgeShort(r.last_heartbeat_ts)));
  tx.appendChild(a);
  tx.appendChild(el("span", "inbox-title", runSubjectLine(r)));
  tx.appendChild(markShortReason(el("span", "inbox-meta", inboxMeta(r))));
  pick.appendChild(tx);
  row.appendChild(pick);
  // The row's own Acknowledge verb (SPEC-045 ### CDT-888 AC4): the run the
  // Chief pages for a failed correction answers that pair from the row, and a
  // row whose pair is acknowledged or cleared carries no node.
  const ack = ackControl(r, "b ack inbox-ack");
  if (ack) row.appendChild(ack);

  return row;
}

function renderInbox(rows) {
  const host = $("inbox-list");
  host.replaceChildren();
  // CDT-763-F3 ruling T5: the list is the runs that wait on you and nothing
  // else (needs.html:22-24 draws the stalled row and the stopped row, no live
  // tail). The live runs keep their surfaces — the Board, the Runs list, the
  // rail counts — and the "then N stopped · N running" note that used to
  // append them here is retired with its carrier element.
  const list = inboxRows(rows).filter(waitsOnOperator);
  const waiting = list.length;
  $("inbox-count").textContent = pageRead.runs === READ_FLIGHT ? "0" : String(waiting);
  // The rail's Needs-you row speaks the same count (CDT-763-C2), and its Runs
  // row answers the live work the list shows (CDT-867 AC1).
  updateRailCounts(rows, waiting);
  // The phone header speaks the same count in the artboard's form.
  $("mobile-badge").textContent = mobileBadgeText(waiting);
  // CDT-871 AC3: the home's one "What is running" line paints with the inbox,
  // from the same served rows — the counts are the page's one group reading.
  // AC5 (CDT-872): the phone's artboard words that strip "Runs ›" — the same
  // served line, the same link, the phone's own label.
  renderNeedsNow(rows);
  if (isPhoneScreen()) renderPhoneNeeds(list);
  // CDT-904 AC2/AC10: the left column speaks three distinct states. In flight
  // it words the read, never the collection's absence; a failed read names the
  // failure; only a served read with no row paints the empty line (AC10).
  if (pageRead.runs === READ_FLIGHT) {
    host.appendChild(el("p", "empty", READ_WORDS.inbox));
    return;
  }
  if (pageRead.runs === READ_FAILED) {
    host.appendChild(el("p", "empty", READ_EMPTY.inbox));
    return;
  }
  if (!list.length) {
    host.appendChild(el("p", "empty", "Nothing needs you. No run is live."));
    return;
  }
  // CDT-872 AC5: at 390 px the home is the artboard's stack of halt cards —
  // one card per open halt, each carrying its Answer / Resume / Stop verbs. The
  // desktop keeps its inbox row + decision pane, and the phone's single hero
  // card folds: the cards answer every halt, not one.
  if (isPhoneScreen()) {
    for (const r of list) host.appendChild(phoneHaltCard(r));
    return;
  }
  for (const r of list) host.appendChild(inboxRow(r));
}

// isPhoneScreen is the page's own reading of the phone fold (syncScreen sets
// data-screen from the 640 px boundary DRIVER-RULING-904-RENDER-1 (D1) sets;
// the artboard frames are 390).
function isPhoneScreen() {
  return document.body.dataset.screen === "mobile";
}

// renderPhoneNeeds paints the phone Needs-you page's parts that the desktop
// home has no place for: the node chip in the head, the "what is running" strip
// the artboard draws under the cards, and the phone's own strip label. The card
// set above them is the caller's list, already the runs that wait on the
// operator.
function renderPhoneNeeds(list) {
  const strip = $("needs-now-link");
  strip.textContent = "Runs ›";
  $("needs-now").classList.add("phone-running-strip");
  $("mobile-badge").textContent = mobileBadgeText(list.length);
  renderNodeChip();
}

// --- The Needs-you card (CDT-871) ------------------------------------
// The card answers the halt the inbox row names. Three readers land here: the
// home's one "What is running" line (AC3), the halt's served facts (AC2), and
// the answer box's verb picker (AC4). Every fact is a served field — the card
// invents no reading and copies no rule.

// NEEDS_NOW words the summary line's three counts (needs.html:7 "Now: 2
// running · 1 suspended · 4 done today"). The words are the page's, the numbers
// are the served rows' (RUNS_GROUPS' own bands, the same membership the Runs
// page's columns answer).
const NEEDS_NOW = {
  lead: "Now:",
  running: "running",
  suspended: "suspended",
  done: "done today",
};

// needsNowLine words the one line from the served rows. A count of 0 prints its
// own zero: the line names the absence, it never hides a band.
function needsNowLine(rows) {
  const working = summaryTodayWorkingRows(rows);
  rows = ticketRows(rows);
  const band = (key) => rows.filter((r) => runGroupKey(r) === key).length;
  const doneToday = rows.filter((r) => runGroupKey(r) === "done"
    && isTodayEvent(r)).length;
  return `${NEEDS_NOW.lead} ${working.length} ${NEEDS_NOW.running} · `
    + `${band("suspended")} ${NEEDS_NOW.suspended} · `
    + `${doneToday} ${NEEDS_NOW.done}`;
}

// isTodayEvent is the "done today" test: the run's newest journal event (the
// page's one stamp reader, runEventStamp) falls on the browser's calendar day.
// A run with no stamp is not today's.
function isTodayEvent(r) {
  const at = runEventStamp(r);
  if (!at) return false;
  return digestDayStamp(new Date(at)) === digestDayStamp(new Date());
}

// renderNeedsNow paints the home's one summary line: the counts, the state
// glyph, and the one link to the Runs list (the link is the markup's own).
// CDT-904 AC6 takes the glyph off the desktop foot — the counts name every
// state there, and the glyph's box pushed the counts off the foot's left edge —
// and CDT-872 AC5 keeps it on the phone's running strip, where the strip leads
// with one 14 px state icon (style.css hides the box on the desktop).
function renderNeedsNow(rows) {
  $("needs-now-counts").textContent = needsNowLine(rows);
  const icon = $("needs-now-icon");
  icon.replaceChildren();
  const glyph = iconNode(STATE_ICON.running);
  if (glyph) conf(glyph, 'data-conf="run-status-dot"');
  if (glyph) icon.appendChild(glyph);
}

// haltFactState words the run's state in the header's words, with the reading
// the park carries where present: the suspended run's released slot.
function haltFactState(r) {
  const word = canonicalStateWord(r);
  return r.slot === "released" ? `${word} · slot released` : word;
}

const CORRECTION_RESTART_DETAIL = "Correction not delivered after runner restart";

// undeliveredCorrection reads the existing served correction entry for the
// CDT-958 restart halt. The halt detail keeps its exact CDT-958 text.
function undeliveredCorrection(r) {
  if (!r || !r.halt || r.halt.reason !== STALLED_HALT
    || r.halt.detail !== CORRECTION_RESTART_DETAIL) return null;
  return (r.corrections || []).find((c) =>
    (c.state === "failed" || c.state === "queued") && c.open === true && c.message) || null;
}

// renderDecisionFacts fills the card's fact list from the served halt report:
// the state and, where the halt carries them, the reason in words, the gate,
// and the blocking condition chiefd parsed off the halt's detail.
//
// DRIVER-RULING-904-RENDER-1 (D5) amends SPEC-064 AC12 and SPEC-056 ### CDT-871
// AC2: a halt that carries no field prints no row at all, and a halt that
// names none prints its state alone. The reason prints in the operator's words
// ("Stopped by you"), never its journal token, and the journal's sequence
// number stays off the card.
function renderDecisionFacts(r) {
  const list = $("decision-facts");
  list.replaceChildren();
  const h = r.halt;
  // CDT-904 AC12 (the CDT-895 fold): a fact prints once — the card prints one
  // row per distinct term and value.
  const seen = new Set();
  const once = (term, value) => {
    if (!value) return;
    const v = String(value);
    const key = `${term}\u0000${v}`;
    if (seen.has(key)) return;
    seen.add(key);
    factRow(list, term, v);
  };
  once("State", haltFactState(r));
  if (h) {
    once("Halted", haltReasonWords(h.reason));
    once("Gate", h.gate);
    once("Blocking", h.blocking_condition);
  }
  const correction = undeliveredCorrection(r);
  if (correction) once("Correction", correction.message);
  // The parked ask prints the question its session asked, one pair of rows per
  // question: the text and every option label the session offered (SPEC-059
  // ### CDT-883 AC1). A question with no options carries no options row.
  const ask = servedAsk(r);
  if (ask) {
    for (const q of askLines(ask)) {
      once("Question", q.text);
      once("Options", q.options.join(" · "));
    }
  }
}

// factRow is the card's fact row: a term and its value, printed even when the
// value names an absence (pair's hide-when-empty law is the detail page's, and
// AC2 asks this card to print the absence). The value wears the page's UI face
// at the labels' size — monospace is reserved for run ids, commands, and the
// output block (driver item B3).
function factRow(list, term, value) {
  list.appendChild(el("div", "halt-fact-term", term));
  list.appendChild(el("div", "halt-fact-value", String(value)));
}

// ANSWER_VERBS is the answer box's closed verb set (AC4): the three rulings the
// endpoint admits, in the card's order. The words are the card's; the closed
// set is the endpoint's (chief.Answer refuses any verb outside it).
const ANSWER_VERBS = [
  ["resume", "Resume", "Record your ruling, then continue the same session."],
  ["rework", "Rework", "Record the ruling as a rework and send the run back."],
  ["stop", "Stop", "Record the ruling and stop the run. Nothing resumes later."],
];

// ANSWER_VERBS_ASK is the picker's ask set (SPEC-059 ### CDT-883 AC2,
// SCOPE-Q-3): a parked question names no gate and has no card to rule on, so
// the endpoint admits the two verbs that answer it — the ruling goes to the
// session as the tool result the question waits for, or the run closes. Rework
// has nothing to send back.
const ANSWER_VERBS_ASK = [
  ["resume", "Answer", "Send your answer. The session reads it as the tool "
    + "result and continues the same turn."],
  ["stop", "Stop", "Close the run. Its open question goes with it."],
];

// answerVerbStop is one picker stop: the verb's radio, its label, and the effect
// the card words beside it. The pick is the form's own state — the page reads it
// on post.
function answerVerbStop(verb, label, effect, chosen) {
  const card = el("label", "answer-verb");
  const input = el("input");
  input.type = "radio";
  input.name = "answer-verb";
  input.value = verb;
  input.checked = verb === chosen;
  card.appendChild(input);
  card.appendChild(el("span", "answer-verb-label", label));
  card.appendChild(el("span", "answer-verb-effect", effect));
  return card;
}

// renderAnswerVerbs fills the picker once per card paint: the halt's verbs as
// radio stops, the first chosen. A parked question is painted from the ask set —
// the endpoint's closed pair, Answer and Stop (SPEC-059 ### CDT-883 AC2) — every
// other halt from the card set.
function renderAnswerVerbs(r) {
  const host = $("answer-verbs");
  const chosen = chosenAnswerVerb();
  host.replaceChildren();
  if (servedAsk(r)) {
    for (const [verb, label, effect] of ANSWER_VERBS_ASK) {
      host.appendChild(answerVerbStop(verb, label, effect, chosen));
    }
    return;
  }
  for (const [verb, label, effect] of ANSWER_VERBS) {
    host.appendChild(answerVerbStop(verb, label, effect, chosen));
  }
}

// chosenAnswerVerb is the picker's reading: the checked stop, and the closed
// set's first verb when nothing is checked (a card that has never been picked).
function chosenAnswerVerb() {
  const host = $("answer-verbs");
  const picked = host.querySelector("input[name=\"answer-verb\"]:checked");
  return picked ? picked.value : ANSWER_VERBS[0][0];
}

// ANSWER_ASK_NOTE words the box for a parked question: an ask names no gate and
// writes no card, and its ruling is the answer the session is blocked on
// (SPEC-059 ### CDT-883 AC2, SCOPE-Q-3).
const ANSWER_ASK_NOTE = "Your session is waiting on this answer. Send it and "
  + "the same session continues its turn — no gate card is written.";

// ANSWER_ASK_PLACEHOLDER is the note field's label and placeholder for a parked
// question: the box takes the answer the session reads as its tool result.
const ANSWER_ASK_PLACEHOLDER = "Write the answer your session reads as its tool result";

// ANSWER_RULING_PLACEHOLDER is the same field's shipped words for every other
// halt — the label index.html carries — restated here so the paint that words
// the ask field restores them when the pane moves on. CDT-904 AC3: the sentence
// is the operator's action in plain words.
const ANSWER_RULING_PLACEHOLDER = "Write the ruling the run follows next";

// setAnswerGate is the box's one enable/disable fold (SPEC-044 ### CDT-871 AC4,
// SPEC-059 ### CDT-883 AC2, amended by DRIVER-RULING-904-RENDER-1 D5): a halt
// that names a gate, and a parked question, open the ruling box; a halt that
// names none stands the whole box down — its note field, its verb picker, its
// note, and its Answer, Cancel, and Open run buttons leave the paint together,
// so the pane carries ONE control set: the action cards and their primary verb.
// A standing-down box prints no sentence about why it stands down. `note` prints
// in the box where a caller has words to say (empty hides the note) and
// `placeholder` labels the field.
function setAnswerGate(off, note, placeholder) {
  const el = $("answer-gate-note");
  el.textContent = note;
  el.hidden = note === "";
  const field = $("decision-steer-text");
  field.placeholder = placeholder;
  field.setAttribute("aria-label", placeholder);
  $("answer-verbs").setAttribute("aria-disabled", off ? "true" : "false");
  for (const input of $("answer-verbs").querySelectorAll("input")) {
    input.disabled = off;
  }
  for (const id of ["decision-steer-text", "answer-verbs", "decision-answer",
    "decision-cancel", "decision-open-run"]) {
    $(id).hidden = off;
  }
  $("decision-steer-text").disabled = off;
  $("decision-answer").disabled = off;
}

// renderAskAnswerGate opens the box for a parked question: an ask names no gate
// and writes no card, so the picker, the note field, and Answer stand open and
// the note words the answer the session is blocked on (SPEC-059 ### CDT-883 AC2,
// SCOPE-Q-3). It runs in place of the gate reading, never beside it.
function renderAskAnswerGate() {
  setAnswerGate(false, ANSWER_ASK_NOTE, ANSWER_ASK_PLACEHOLDER);
}

// answerGateStandsDown is the pane's ONE verdict for the halt that names no
// gate: a stop, a stall, and a failed start carry no card verdict to record, so
// the whole answer box stands down. CDT-904 recovery r3 (D4) widens the reading
// past the box: where it stands down, the action cards are the pane's controls —
// each card posts its verb at once and the acts row's separate primary leaves
// the paint, so the pane paints exactly ONE control per allowed verb. A parked
// question takes the ask door (renderAskAnswerGate) and keeps the picker.
function answerGateStandsDown(r) {
  return !servedAsk(r) && !(r.halt && r.halt.gate);
}

// renderAnswerGate opens the box for a halt that names its gate and stands the
// whole box down for every halt that names neither (D5): it records the standing
// down in `decisionCardsPost`, the one reading renderDecisionActs and the card
// click share. It runs after renderAnswerVerbs, which builds the picker it
// disables.
function renderAnswerGate(r) {
  decisionCardsPost = answerGateStandsDown(r);
  if (servedAsk(r)) {
    renderAskAnswerGate();
    return;
  }
  setAnswerGate(decisionCardsPost, "", ANSWER_RULING_PLACEHOLDER);
}

// postAnswer posts the card's answer (AC4): the ruling text and the picked verb
// to chiefd's one halt answer write. A refusal prints the API's typed words
// verbatim in the card's status region and changes nothing else (AC5). On
// success the note box empties, the rows re-read, the answered halt leaves the
// inbox, the counts drop, and the next halt takes the selection — with the
// inbox and the page exactly where the operator left them and no history entry.
async function postAnswer(r, text, verb) {
  hideDecisionRefusal();
  say("you", `Answer ${r.run_id}: ${text}`);
  const boxTop = $("inbox").scrollTop;
  const pageTop = window.scrollY;
  const res = await postJSON(`/v1/runs/${encodeURIComponent(r.run_id)}/answer`,
    { text, verb });
  if (!res.ok) {
    showDecisionRefusal(apiRefusal(res));
    return;
  }
  $("decision-steer-text").value = "";
  // The ask answer names no gate and writes no card (SPEC-059 ### CDT-883 AC2),
  // so its receipt words the session it answered; a card ruling keeps the
  // gate-and-card receipt CDT-871 AC5 serves.
  const receipt = servedAsk(r)
    ? `Answered ${r.run_id} — your answer went to the session, `
      + `row ${res.data.correction_seq}. The run is ${res.data.state}.`
    : `Answered ${r.run_id} — ${res.data.decision} at ${res.data.gate}, `
      + `card ${res.data.correction_seq}. The run is ${res.data.state}.`;
  say("chief", receipt);
  await refreshBoard();
  $("inbox").scrollTop = boxTop;
  window.scrollTo(0, pageTop);
}

// --- The phone home (CDT-698-C9) -------------------------------------
// At 390 px the home is Mobile.dc.html: the "N need you" badge, one dark card
// for the run the operator owes a decision, the run list, and the full-width
// route verb. The card answers the run the decision pane answers — the inbox's
// own order, the inbox's own needs-you guard, the pane's own question, and the
// run page's own gate — so the phone layout adds no state, no gate, and no
// verb of its own.


function showMobileRefusal(message) {
  const node = $("mobile-refusal");
  node.textContent = message;
  node.hidden = false;
}

function hideMobileRefusal() {
  $("mobile-refusal").textContent = "";
  $("mobile-refusal").hidden = true;
}

// --- The decision pane (CDT-697 AC2) ---------------------------------
// The pane beside the inbox turns the selected run into one decision: a
// plain-language headline question, three choice cards — each a label, a
// one-line effect, and a tag, one marked "Recommended" — the
// "Why it halted" reading, the output tail, and a steer note. The cards
// read the same gated actions as the detail header; the resume_supported
// cell gates Resume.
const DECISION_OUTPUT_LINES = 12;

// DECISION_EMPTY is the pane's calm empty state, worded once for the page and
// the script: no run waits on a decision (CDT-698-C2 AC2).
const DECISION_EMPTY = "Nothing needs you. No run waits on a decision.";

// ANSWER is the gate halt's pane verb (SPEC-045 ### CDT-809 AC3): the note the
// pane's note box carries, posted through the run's corrections verb — the
// correction the takeover itself rides, the recovery path a workflow_halt
// budget of 0 leaves open (SPEC-044 CDT-731 AC7). It is the pane's own verb,
// never a gate verb: the ACTIONS table stays the one verdict of what the run
// may post.
const ANSWER = "answer";

// ANSWER_NOTE_MISSING words the pane when Answer is pressed with an empty note
// box: the note IS the answer, so there is nothing to post.
const ANSWER_NOTE_MISSING = "Write the answer in the note box first.";

const CHOICES = [
  // Answer leads the table (SPEC-045 ### CDT-809 AC3): gateOrder ranks the
  // cards by this index, so a gate halt reads Answer, Retry, Stop, and the
  // destructive verb stays last (ruling L9/T13 unchanged).
  { verb: ANSWER, label: "Answer",
    effect: "Send the note as the gate's answer. The session resumes on it." },
  { verb: "resume", label: "Resume",
    effect: "Take over the same session and continue from its last step." },
  { verb: "retry", label: "Retry",
    effect: "Start a fresh attempt from the ticket. Uses one retry." },
  // Suspend ranks between the constructive verbs and the destructive one
  // (SPEC-054 AC7): Stop stays the gate's last verb on every surface
  // (ruling L9/T13), and the park never takes a card's primary slot, so the
  // surfaces draw Suspend bordered.
  { verb: "suspend", label: "Suspend",
    effect: "End the runner at its next step and free its slot. "
      + "Resume continues the same session." },
  { verb: "stop", label: "Stop",
    effect: "Halt the run as stopped by you. Nothing is resumed later." },
];

// isGateHalt is the run parked on a workflow halt card: the pane's Answer
// recommendation, and the only halt whose note is the gate's answer
// (SPEC-045 ### CDT-809 AC3). A stall and every other named halt keep the
// shipped Resume-first reading.
function isGateHalt(r) {
  return isHaltKey(runStateKey(r)) && !!r.halt && r.halt.reason === WORKFLOW_HALT;
}

// choiceAllowed is the pane's one card-eligibility reader: Answer is the gate
// halt's card, every other verb is the gate table's own verdict. The pane
// widens nothing — Answer posts the corrections verb, not a gate verb.
function choiceAllowed(r, verb) {
  if (verb === ANSWER) return isGateHalt(r);
  return allowedActionsFor(r).some((a) => a.verb === verb);
}

// decisionChoices is the card set one run's pane draws: the gate halt gains
// Answer, and every other run keeps only the cards its gate admits
// (SPEC-045 ### CDT-809 AC3).
function decisionChoices(r) {
  return CHOICES.filter((c) => choiceAllowed(r, c.verb));
}

// gateName words the halt report's gate token as a name. The park journals the
// gate in its own form ("ship"); the pane names it (SPEC-045 ### CDT-811 AC3's
// "the Ship gate").
function gateName(gate) {
  return gate ? gate[0].toUpperCase() + gate.slice(1) : "";
}

// workflowHaltQuestion words the parked run's pane heading (SPEC-045 ###
// CDT-811 AC3): the ticket's title and the gate it is parked on, on one short
// readable line — the CDT-790 AC3 short-reason law applied to the pane. The
// gate's internal question string prints nowhere here: the driver's render
// review found the pane printing the words the Why-it-halted body already
// carries. factLine drops a title the journal never named, so a title-less run
// reads the gate clause alone and the heading never leads on a separator.
function workflowHaltQuestion(r, card) {
  const ask = card.rationale.startsWith(APPROVAL_WAIT_PREFIX)
    ? `the ${gateName(card.gate)} gate waits for your answer`
    : `the ${gateName(card.gate)} gate asks a question`;
  return factLine([runHeading(r), ask]);
}

// approvalWaitAnswer words the answer an approval-wait card waits for
// (CDT-731 AC4/D7): the card's rationale past its pinned prefix. Any other
// card, and any halt no card wrote, answers nothing.
function approvalWaitAnswer(r) {
  const card = r.halt && r.halt.reason === WORKFLOW_HALT
    ? workflowHaltCard(r) : null;
  if (!card || !card.rationale.startsWith(APPROVAL_WAIT_PREFIX)) return "";
  return card.rationale.slice(APPROVAL_WAIT_PREFIX.length);
}

// askHeading words the parked ask's pane heading (SPEC-059 ### CDT-883 AC1):
// the run's own heading and the first question its session asked, on one short
// readable line — the CDT-790 AC3 short-reason law, as the gate heading wears it.
function askHeading(r, ask) {
  const [first] = askLines(ask);
  const clause = first && first.text
    ? `your session asks: ${first.text}` : "your session asks a question";
  return factLine([runHeading(r), clause]);
}

function decisionActionQuestion(r, prefix) {
  const actions = decisionChoices(r).filter((choice) => choice.verb !== ANSWER)
    .map((choice, index) => `${index === 0 ? choice.label : choice.label.toLowerCase()} it`);
  if (!actions.length) return `${prefix} What would you like to do?`;
  const list = actions.length === 1 ? actions[0]
    : actions.length === 2 ? `${actions[0]} or ${actions[1]}`
    : `${actions.slice(0, -1).join(", ")}, or ${actions[actions.length - 1]}`;
  return `${prefix} ${list}?`;
}

// decisionQuestion words the headline in plain language, per state.
function decisionQuestion(r) {
  const k = runStateKey(r);
  if (k === "stalled") return decisionActionQuestion(r, "The session went quiet.");
  if (isHaltKey(k)) {
    const ask = servedAsk(r);
    if (ask) return askHeading(r, ask);
    const card = r.halt && r.halt.reason === WORKFLOW_HALT
      ? workflowHaltCard(r) : null;
    if (card) return workflowHaltQuestion(r, card);
    return decisionActionQuestion(r, "The run halted.");
  }
  if (k === "failed") return "The run failed. Start a fresh attempt, or stop?";
  if (k === "stopped") return "You stopped this run. Start a fresh attempt, or leave it stopped?";
  if (k === "running") return "The session is live. Nothing is asked of you — stop it if it must not finish.";
  if (k === "claimed") return "A runner has the run and is starting it. Stop it if that was a mistake.";
  return "The run is queued. Nothing is asked of you yet.";
}

// gateOrder is the page's one verb-order reader (CDT-763-F4 ruling L9/T13,
// driver item G6: "primary first, then Retry bordered, then Stop LAST"). The
// verbs one gate admits, ranked by the CHOICES priority — resume, retry, stop —
// so the destructive verb lands last on every surface. The gate table stays the
// only verdict of what a run may do; this is a layout reading of its answer,
// never a widening of it, and it retires the runs pane's private BOARD_ACT_ORDER
// (ruling T6's order is this order). A verb CHOICES names nowhere keeps its gate
// place behind the three (Array.prototype.sort is stable).
function gateOrder(allowed) {
  const rank = (verb) => {
    const at = CHOICES.findIndex((c) => c.verb === verb);
    return at < 0 ? CHOICES.length : at;
  };
  return allowed.slice().sort((a, b) => rank(a.verb) - rank(b.verb));
}

// recommendedVerb is the recommendation's one reading (CDT-763-F2 ruling
// T5.5, driver item R3): the first ALLOWED verb in the CHOICES priority —
// answer, resume, retry, stop — never the ACTIONS array's order. A gate halt
// recommends Answer (SPEC-045 ### CDT-809 AC3): the parked halt's budget is 0
// (CDT-731 AC7), so Resume refuses there by contract and Retry drops the parked
// work, leaving the correction the takeover itself rides. A stall recommends
// Resume, a parked halt recommended Retry before that amendment; the gate's
// verdicts are untouched, only the order the cards read them in.
function recommendedVerb(r) {
  if (isGateHalt(r)) return ANSWER;
  const first = gateOrder(allowedActionsFor(r))[0];
  return first ? first.verb : "";
}

// surfaceVerbs is the verb row every surface draws for one run: the gate's own
// admitted verbs in the page's one order (gateOrder), with the pane's Answer
// card leading a gate halt (SPEC-045 ### CDT-809 AC3, the driver's render
// review: "Answer as the primary action on every surface that offers one"). The
// Today card, the runs det pane, the Console's acts row, the chat halt card, and
// both phone rows read it, so a gate halt never ships a Retry primary on one
// screen and an Answer primary on another. The gate table stays the only verdict
// of what a run may post: Answer rides the pane's note box and the C9
// corrections verb, so it joins this reading and never the ACTIONS table.
function surfaceVerbs(r) {
  const allowed = gateOrder(allowedActionsFor(r));
  return isGateHalt(r) ? [{ verb: ANSWER }, ...allowed] : allowed;
}

// isFillVerb is the fill law's one reader (ruling L2/T18, widened by SPEC-045
// ### CDT-809 AC3): the constructive verbs wear the artboard's neutral fill —
// Resume, and Answer, the gate halt's card — so the primary is never a bordered
// card and every surface paints the same word as the fill.
function isFillVerb(verb) {
  return verb === "resume" || verb === ANSWER;
}

// choiceTag names each card's tag: the recommended marker on the first
// allowed choice (priority resume, retry, stop), the retry budget on a live
// Retry, and "Final" on Stop.
function choiceTag(r, c, recommended) {
  if (recommended) return "Recommended";
  if (c.verb === "retry" && r.halt && r.halt.retry_budget > 0) {
    return `${r.halt.retry_remaining} of ${r.halt.retry_budget} retries left`;
  }
  if (c.verb === "stop") return "Final";
  return "";
}


// choiceEffect words the card's one-line effect. A zero-budget halt's fresh
// attempt carries no retry-count claim (CDT-904 recovery r3, D3).
function choiceEffect(r, c) {
  if (c.verb === "retry" && r.halt && r.halt.retry_budget <= 0) {
    return "Start a fresh attempt from the ticket.";
  }
  return c.effect;
}

function choiceCard(r, c) {
  const allowed = choiceAllowed(r, c.verb);
  const recommended = allowed && recommendedVerb(r) === c.verb;
  const btn = el("button", "choice-card");
  conf(btn, 'data-conf="choice-card"');
  btn.type = "button";
  btn.dataset.verb = c.verb;
  btn.appendChild(el("span", "choice-label", c.label));
  btn.appendChild(el("span", "choice-effect", choiceEffect(r, c)));
  const tag = choiceTag(r, c, recommended);
  if (tag) btn.appendChild(el("span", "choice-tag", tag));
  if (allowed && decisionChosenVerb(r) === c.verb) btn.classList.add("on");
  return btn;
}


// decisionChosenVerb is the acts row's verb: the operator's card pick when it
// still names an allowed verb for this run, and the recommended verb
// otherwise (CDT-763-F3 ruling T5). A pick does not outlive its run.
function decisionChosenVerb(r) {
  if (decisionChoiceRun === r.run_id
    && choiceAllowed(r, decisionChoice)) {
    return decisionChoice;
  }
  return recommendedVerb(r);
}

// renderDecisionActs fills the artboard's acts row (needs.html:30): the
// chosen verb as the primary, then Cancel. The row is the pane's one post.
function renderDecisionActs(r) {
  const verb = decisionChosenVerb(r);
  const act = $("decision-act");
  const c = CHOICES.find((x) => x.verb === verb);
  act.dataset.verb = verb;
  act.textContent = c ? c.label : verb;
  act.disabled = false;
  // CDT-904 AC12 (the CDT-895 fold) and recovery r3 (D4): the pane ships ONE
  // control per allowed verb. Where the Answer card is live — its picker names
  // the verb and Answer posts the ruling with it — the pane's own gate verb is
  // the second, duplicated row, so it leaves the paint. Where the answer box
  // stands down (a halt that names no gate) the action cards are the controls
  // and each card posts its own verb, so the row leaves the paint as well.
  act.hidden = !verb || decisionCardsPost || !$("decision-answer").disabled;
  // The chosen verb wears its own class (ruling L2, CDT-763-F3): the pane's
  // act row is the fill for Resume and Retry and the ghost for Stop, so the
  // verb the operator chooses never repaints a destructive verb as a primary.
  act.className = verbClass(verb);
  act.title = verb ? `${verb} ${r.run_id}` : "The gate admits no verb for this run";
}

// haltWhy words the halt for the "Why it halted" block: the plain-language
// reading, with the label the row already carries trimmed off its front.
// CDT-789 AC3 adds the labels the one state table words (Stalled, Could not
// start, Needs a decision) to the set the row can carry.
function haltWhy(r) {
  return haltReading(r).replace(/^(Halted|Stopped|Stalled|Could not start|Needs a decision) · /, "");
}

// decisionWhy words the "Why it halted" block in ONE plain sentence, built
// from haltReading's prose (CDT-763-F1, driver item Triage; ruling T4): the
// halt report's own reading plus the board's retry count. The raw
// halt.detail field is dropped — its internals (the gate's own tokens) are
// the record's, and the driver failed them on the page. The record stays
// readable in the run's journal.
function decisionWhy(r) {
  const k = runStateKey(r);
  // The post-release episode's line is its release and its open question
  // (SPEC-063 ### CDT-861 AC8) — the episode carries no halt.
  if (isReleaseEpisode(r)) return releaseWhy(r.release);
  if (isHaltKey(k) && r.halt) {
    // CDT-811 AC3: the pane's heading is the short line, so the gate's whole
    // rationale lives here — an approval-wait card names the answer the session
    // waits on (CDT-731 AC4/D7).
    const answer = approvalWaitAnswer(r);
    const why = answer ? `${haltWhy(r)}: ${answer}` : haltWhy(r);
    if (r.halt.retry_budget > 0) {
      return `${why} (${r.halt.retry_remaining} of ${r.halt.retry_budget} retries left).`;
    }
    return `${why}.`;
  }
  if (k === "stalled") {
    const c = checksById.get(r.run_id) || {};
    const last = c.last_progress_ts ? Date.parse(c.last_progress_ts) : NaN;
    if (Number.isNaN(last)) return "No output has been recorded, so the run was marked stalled.";
    const seconds = Math.max(0, Math.round((Date.now() - last) / 1000));
    const span = stallDurationWords(seconds, true);
    return `No output for ${span}, so the run was marked stalled.`;
  }
  if (k === "failed") return "The run failed. The run history carries the failure.";
  if (k === "stopped") {
    return "You stopped this run. Nothing resumes it: a fresh attempt from the ticket is the way forward.";
  }
  if (k === "running") return "The session is live and printing. Nothing is asked of you.";
  if (k === "claimed") return "A runner claimed the run and is starting the session.";
  return r.queue_position ? `The run waits in the queue at #${r.queue_position}.`
    : "The run is new and unclaimed.";
}

// SHORT_REASON_CHARS bounds a card's one-line reason: the gate's rationale is
// the longest clause a halt carries, and the line the cards print never wraps
// into a paragraph (SPEC-045 ### CDT-790 AC3).
const SHORT_REASON_CHARS = 64;

// clipWords bounds a card's one-line reason on a word boundary (SPEC-045 ###
// CDT-813 AC4): the cut walks back to the last whole word that fits the bound
// and ends on the ellipsis, so the line never splits a word. One word longer
// than the whole bound has no boundary to walk back to; it keeps its head at the
// bound, because the line stays one line and the ellipsis says the sentence
// goes on. It always goes on one click away: the detail pane's Why block prints
// the rationale whole (the CDT-811 AC3 body).
function clipWords(text, max) {
  const flat = String(text).replace(/\s+/g, " ").trim();
  if (flat.length <= max) return flat;
  const cut = flat.slice(0, max);
  const at = cut.lastIndexOf(" ");
  return (at > 0 ? cut.slice(0, at) : cut) + "…";
}

// haltCause words a halt's own named reason, short: the cause clause the halt
// table carries, and for a run parked at a gate the gate's own question. It
// composes no sentence — the card joins it to the state word.
function haltCause(r) {
  const reason = (r.halt && r.halt.reason) || "";
  const card = reason === WORKFLOW_HALT ? workflowHaltCard(r) : null;
  if (card) {
    return card.rationale.startsWith(APPROVAL_WAIT_PREFIX)
      ? `waiting for your answer at the ${card.gate} gate`
      : `the ${card.gate} gate asks: `
        + `${clipWords(card.rationale, SHORT_REASON_CHARS)}`;
  }
  if (isStalled(r) && !r.halt) return HALT_CAUSES[STALLED_HALT].cause;
  const named = HALT_CAUSES[reason];
  return named ? named.cause : "";
}

// shortHaltReason is a halt card's one reason line (CDT-790 AC3): the state
// word from the one state table (CDT-789 AC3 — "Needs a decision", "Stopped",
// "Could not start", "Stalled") over the halt's own named cause, on one line.
// The long prose stays on the panes that read a sentence: Run detail, the
// decision pane, and the runs drawer.
function shortHaltReason(r) {
  const word = stateForm(r, "triage");
  const cause = haltCause(r);
  return clipWords(cause ? `${word} · ${cause}` : word, SHORT_REASON_CHARS);
}

// markInboxSelected highlights the inbox row the decision pane answers.
// The row's pick is the run link (runLink builds an anchor), so the mark reads
// the class, not a tag — a tag-named selector never matched the shipped row.
function markInboxSelected() {
  for (const row of $("inbox-list").children) {
    const pick = row.querySelector && row.querySelector(".inbox-pick");
    if (pick && pick.dataset.run === selectedDecision) row.dataset.selected = "true";
    else if (row.dataset) delete row.dataset.selected;
  }
}

function clearDecision(message) {
  $("decision-slug").textContent = "";
  $("decision-question").textContent = message || DECISION_EMPTY;
  $("decision-facts").replaceChildren();
  $("answer-verbs").replaceChildren();
  // An empty pane carries no box state: the gate note clears and the box is
  // live again for the next card the operator picks.
  $("answer-gate-note").hidden = true;
  $("answer-gate-note").textContent = "";
  $("answer-verbs").setAttribute("aria-disabled", "false");
  $("decision-steer-text").disabled = false;
  $("decision-answer").disabled = false;
  $("decision-choices").replaceChildren();
  // CDT-904 AC11: a pane that answers no halt renders no "Why it stopped" label
  // and value and no output bar — the block leaves the paint, so no empty
  // bordered box stands where the reading would (AC6).
  const support = document.querySelector("#decision .decision-support");
  if (support) support.hidden = true;
  $("decision-why-body").textContent = "";
  $("decision-output").replaceChildren();
  $("decision-output").hidden = true;
  $("decision-steer-form").hidden = true;
  decisionChoice = "";
  decisionChoiceRun = "";
  decisionCardsPost = false;
  hideDecisionRefusal();
}

// decisionPaneMessage folds the pane's first-read state into one line
// (CDT-904 AC2): the in-flight pane words the read and paints no decision form,
// a failed read names the failure, and a served read with no halt keeps the
// calm empty message (AC9).
function decisionPaneMessage() {
  if (pageRead.runs === READ_FLIGHT) return READ_WORDS.decision;
  if (pageRead.runs === READ_FAILED) return READ_EMPTY.inbox;
  return DECISION_EMPTY;
}

// renderDecision answers the one run the operator is asked about. A run they
// stopped, a live run, and a finished run ask nothing, so they never fill the
// pane: with none left it keeps its calm empty state (CDT-698-C2 AC2).
function renderDecision(rows) {
  // CDT-904 AC2: the pane answers a run only once the read has landed. In
  // flight it paints its loading line and no decision form; a failed read
  // names the failure.
  if (pageRead.runs !== READ_SERVED) {
    selectedDecision = "";
    clearDecision(decisionPaneMessage());
    return;
  }
  const list = inboxRows(rows).filter(waitsOnOperator);
  if (!list.some((r) => r.run_id === selectedDecision)) {
    selectedDecision = list.length ? list[0].run_id : "";
    decisionChoice = "";
    decisionChoiceRun = "";
  }
  const r = list.find((x) => x.run_id === selectedDecision);
  if (!r) {
    clearDecision();
    return;
  }
  markInboxSelected();

  // The card that answers a halt brings the support block back (clearDecision
  // hides it for an empty pane, CDT-904 AC2/AC9).
  const support = document.querySelector("#decision .decision-support");
  if (support) support.hidden = false;
  // CDT-904 recovery r3 (D4): the box returns folded — refreshDecisionOutput
  // opens it only when the tail carries lines, so a card never paints an empty
  // output rectangle while its read is in flight.
  $("decision-output").hidden = true;

  // The pane's head line is the artboard's key line (needs.html:13:
  // "CDT-671 · omp · stint 2"). The id element keeps its name as the DOM
  // anchor; G1 (CDT-763-F3) keeps the run slug out of it — the slug is the run
  // page's "Run id" prop and the Console's column, never this line.
  $("decision-slug").textContent = factLine(
    [runKey(r), hostWord(r.host, "title"), `stint ${stintNumber(r)}`]);
  $("decision-question").textContent = decisionQuestion(r);
  renderDecisionFacts(r);
  renderAnswerVerbs(r);
  renderAnswerGate(r);
  $("decision-choices").replaceChildren(
    ...decisionChoices(r).map((c) => choiceCard(r, c)));
  renderDecisionActs(r);
  $("decision-why-body").textContent = decisionWhy(r);
  $("decision-steer-form").hidden = false;
  hideDecisionRefusal();
}

// refreshDecisionOutput tails the selected run's transcript through the
// same bounded read the detail page uses. A response for a run the
// operator has since unselected is dropped.
//
// CDT-904 recovery r3 (D4): the box paints only when the tail carries lines. A
// run with nothing to read paints NO box — the empty placeholder rectangle
// retires, and a tail the page cannot read is the page's own failure
// (`/v1/runs/<id>/output?lines=12: 404`), so it leaves the paint with the box.
async function refreshDecisionOutput() {
  const id = selectedDecision;
  if (!id) return;
  const out = $("decision-output");
  try {
    const tail = await getJSON(
      `/v1/runs/${encodeURIComponent(id)}/output?lines=${DECISION_OUTPUT_LINES}`);
    if (id !== selectedDecision) return;
    out.replaceChildren();
    const lines = (tail.lines || []).slice(-DECISION_OUTPUT_LINES);
    out.hidden = lines.length === 0;
    // CDT-763-F4 (ruling T17): the pane ends on its last journal line — the
    // artboard's output box (needs.html:30) carries no caption under the tail.
    for (const line of lines) {
      for (const part of decodeTranscript(line, tail.host)) {
        out.appendChild(el("div", "line " + part.cls, part.text));
      }
    }
  } catch (err) {
    if (id === selectedDecision) {
      out.replaceChildren();
      out.hidden = true;
    }
  }
}

// openAnswerPane opens the page's one Answer flow (SPEC-045 ### CDT-809 AC3, the
// driver's render review): the needs view, the run picked in the pane, and its
// note box focused. Every surface's Answer verb lands here — the Today card, the
// runs det pane, the Console, the chat card, the phone rows, and the palette —
// so the note field that posts the correction through
// POST /v1/runs/{run}/corrections is one flow on every screen, never a second
// one per surface.
function openAnswerPane(runID) {
  selectedDecision = runID;
  gotoView("triage");
  renderDecision(runs);
  refreshDecisionOutput();
  $("decision-steer-text").focus();
}

function showDecisionRefusal(message) {
  const node = $("decision-refusal");
  node.textContent = message;
  node.hidden = false;
}

function hideDecisionRefusal() {
  $("decision-refusal").textContent = "";
  $("decision-refusal").hidden = true;
}

const API_REFUSAL_FALLBACK = "The Chief gave no reason";

// apiRefusal words the API's typed refusal (SPEC-045 AC7). A body the server
// leaves out answers null from res.json(), so the message reads the field
// only when the document carries one.
function apiRefusal(res) {
  const why = res.data && res.data.error ? res.data.error : API_REFUSAL_FALLBACK;
  return `Refused (${res.status}): ${why}`;
}

async function postChoiceAction(r, action) {
  hideDecisionRefusal();
  hideMobileRefusal();
  say("you", `${action.verb[0].toUpperCase()}${action.verb.slice(1)} ${r.run_id}`);
  const res = await postAction(r.run_id, action);
  // The refusal is the API's verbatim typed message (SPEC-045 AC7), shown
  // wherever the operator posted the verb from (CDT-698-C4 AC3).
  if (!res.ok) {
    const message = apiRefusal(res);
    showDecisionRefusal(message);
    showMobileRefusal(message);
    return;
  }
  if (action.verb === "retry") {
    say("chief", `Retried ${r.run_id}: run ${res.data.run_id} started.`);
    await refreshBoard();
    await openDetail(res.data.run_id);
    return;
  }
  say("chief", action.verb === "stop"
    ? `Stopped ${r.run_id}: the run is ${HALT_READINGS[res.data.halted] || HALT_FALLBACK_READING}.`
    : `Resumed ${r.run_id} in place.`);
  await refreshBoard();
}

// --- The Summary view (CDT-698-C3) -----------------------------------
// The landing view, per artboard 09 (Calm.dc.html): one sentence on the live
// situation, the cards that need a word from you, the run that is working,
// and the runs that finished today. Every count and every card reads the
// inbox's own guards — waitsOnOperator is the one needs-you rule — so the run
// you stopped shows no card (AC3), and the run detail stays the home of every
// verb. The layout is Calm's; the words are plain and the shipped tokens own
// the type and the colors.

// COUNT_WORDS spells the counts the headline speaks; a count past the list
// prints its own number.
const COUNT_WORDS = ["No", "One", "Two", "Three", "Four", "Five", "Six",
  "Seven", "Eight", "Nine", "Ten", "Eleven", "Twelve"];

const DAY_NAMES = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday",
  "Friday", "Saturday"];

// HEADLINE_LINES carries the headline's sentences as data, so the page's own
// words are one readable table.
const HEADLINE_LINES = {
  workingOne: "One run is working.",
  workingMany: "runs are working.",
  workingNone: "No run is working.",
  needsOne: "One run needs a word from you.",
  needsMany: "need a word from you.",
  needsNone: "Nothing needs a word from you.",
};

// SUMMARY_EMPTY words the digest's absences (SPEC-056 ### CDT-872 AC2): a
// section with nothing in it names the absence in words; it draws no empty box.
const SUMMARY_EMPTY = {
  halts: "Nothing needs a word from you.",
  decisions: "No decision-card was answered today.",
  ships: "No ship has landed today.",
  working: "No run is working.",
};

// TODAY_COUNTS is the digest's count row (SPEC-056 ### CDT-872 AC2, amended by
// DRIVER-RULING-904-RENDER-1 D6): the four figures ride the four sections the
// digest draws, so every number on the row is the count of the rows the page
// shows under its own heading, and the headline counts the same sets. A counter
// folded off the raw journal (a `run_resumed` row per resume, a `run_completed`
// row per completion) could read "3 Shipped" beside a "Ships that landed"
// section that names none — the section reads the served ship, the counter read
// the lifecycle. One row, one reading, one source: each figure is its section's
// own length.
const TODAY_COUNTS = [
  ["Needs you", "needs"],
  ["Working", "working"],
  ["Shipped", "ships"],
  ["Answered", "decisions"],
];

// TODAY_NEEDS_ROWS and TODAY_FINISHED_ROWS cap the digest's two longest sections
// (SPEC-045 ### CDT-790 AC2): the five newest runs that need a word, and the
// last five ships. The "Working now" stanza is uncapped — every live run is
// work the operator would otherwise miss. The capped sections' "Show all" verbs
// retired with the runs list (CDT-872 AC2): the day page names its cards,
// decisions, and ships, and the Runs page is the list it links into.
const TODAY_NEEDS_ROWS = 5;
const TODAY_FINISHED_ROWS = 5;

// WORKING_STATES are the runs the Chief is busy with: a live session. A
// queued run waits for a runner and a finished run is history, so neither is
// "working". The headline's working count and the timeline's open-ended bar
// read it; the Today view's live band reads the shared groups instead, so it
// shows the queue beside the live sessions (CDT-790 AC2).
const WORKING_STATES = ["running", "claimed"];

function countWord(n) {
  return COUNT_WORDS[n] || String(n);
}

// summaryHeadline states the live situation in one sentence (AC1).
function summaryHeadline(working, needs) {
  const w = working === 0 ? HEADLINE_LINES.workingNone
    : working === 1 ? HEADLINE_LINES.workingOne
      : `${countWord(working)} ${HEADLINE_LINES.workingMany}`;
  const n = needs === 0 ? HEADLINE_LINES.needsNone
    : needs === 1 ? HEADLINE_LINES.needsOne
      : `${countWord(needs)} ${HEADLINE_LINES.needsMany}`;
  return `${w} ${n}`;
}

// summaryGroupRows is one Today section's row set (SPEC-045 ### CDT-790 AC2):
// the page's one order (sortRuns), narrowed to the shared groups the section
// names. The group tests are RUNS_GROUPS' own, so Today, the Runs list, the
// Board's columns, and the sort read one membership rule and one order.
function summaryGroupRows(rows, groups) {
  return sortRuns(rows).filter((r) => groups.includes(runGroupKey(r)));
}

// summaryNeedsRows is the inbox's rule, unchanged: the runs that wait on the
// operator (the served needs_operator reading, RUNS_GROUPS' "needs-you" band).
// A run you stopped asks for nothing (CDT-788 AC4).
function summaryNeedsRows(rows) {
  return summaryGroupRows(rows, ["needs-you"]);
}

// summaryWorkingRows is the generic live band: Running and Suspended rows,
// including a live row that a result carrier has superseded.
function summaryWorkingRows(rows) {
  return summaryGroupRows(rows, ["running", "suspended"]);
}

// summaryTodayWorkingRows is Today's Running-only digest. Fold the ticket
// attempts first so a superseded live row stays visible without reviving history.
function summaryTodayWorkingRows(rows) {
  return summaryGroupRows(ticketRows(rows), ["running"])
    .filter((r) => !isStoppedByYou(r));
}

// summaryFinishedRows is the finished band (AC2): the Done group — the terminal
// history, the halt you chose included — newest journal event first, under the
// CDT-788 Active rule: one newest row per ticket, and a ticket whose newest
// row is live (Needs you, Running, Suspended, or Queued) keeps its history in
// that live row, so the ticket never draws twice on Today. The dedupe's live set
// is wider than the Working band on purpose (recovery r3, D2): a parked ticket is
// not working, yet its finished rows stay out of the finished band.
// renderSummary keeps the last TODAY_FINISHED_ROWS of them.
function summaryFinishedRows(rows) {
  const liveTickets = new Set(
    summaryGroupRows(rows, ["needs-you", "running", "suspended"])
      .map((r) => ticketGroupKey(r)));
  const seen = new Set();
  return summaryGroupRows(rows, ["done"]).filter((r) => {
    if (isReleaseEpisode(r)) return false;
    const t = ticketGroupKey(r);
    if (liveTickets.has(t) || seen.has(t)) return false;
    seen.add(t);
    return true;
  });
}

// summaryWhy words a Today card's one line (SPEC-045 ### CDT-790 AC3): a halt
// card prints the state word and its named cause on one line, never the long
// prose — the paragraph readings live on Run detail, the decision pane, and
// the runs drawer. A row that names no halt prints the pane's reading. No
// reason code reaches the page (the C2 rule).
function summaryWhy(r) {
  const k = runStateKey(r);
  if (isHaltKey(k) || k === "stalled" || k === "failed") return shortHaltReason(r);
  return decisionWhy(r);
}

// verbClass is the artboard's verb colour law (CDT-763-F3 ruling L2/T3, driver
// item G5: "one primary (filled) per surface; others bordered; Stop is a ghost
// button"). The class follows the verb, never the surface: the constructive
// verbs take the neutral fill and a destructive verb takes the ghost, so no
// card paints a filled Stop. The class is a render reading only — the gate
// table (ACTIONS, gateActions) stays the one verdict of what a run may do.
function verbClass(verb) {
  return verb === "stop" ? "b g" : "b p";
}

// MOBILE_ACT_CLASS is the phone card's verb look (ruling T13/T19): the
// constructive verbs wear the fill the artboard's card foot draws, the
// destructive verb keeps the ghost (ruling L2), and Answer wears the fill too
// (SPEC-045 ### CDT-809 AC3) — a gate halt's card answers, so the phone's primary
// is the Answer word, never the bordered Retry. A verb the map names nowhere is
// a plain bordered verb.
const MOBILE_ACT_CLASS = { resume: "b p", answer: "b p", stop: "b g" };

// phoneHaltCard is the phone's Needs-you card (SPEC-056 ### CDT-872 AC5,
// chief-journey phone-needs.html): the state icon over the run key, the age,
// and the state word on the top line; the subject; the halt's one reason line —
// reason, gate, blocking condition, and the halt's own detail, all served
// readings — and the verbs the halt allows. The desktop's inbox row and decision
// pane stay the home on every wider screen; the phone's artboard is a stack of
// these cards, and every word on one is a reading the page already prints.
function phoneHaltCard(r) {
  const card = el("div", "phone-halt-card");
  conf(card, 'data-conf="phone-halt-card"');
  card.dataset.state = runStateKey(r);
  card.dataset.run = r.run_id;
  const top = el("div", "phone-halt-top");
  const icon = stateIconNode(r);
  conf(icon, 'data-conf="run-status-dot"');
  top.appendChild(icon);
  // The key is the card's run link: on the phone it opens the run-detail sheet
  // over Runs, the same deep link every other run opener writes (AC5).
  top.appendChild(runLink("phone-halt-key mono", r.run_id))
    .textContent = runKey(r);
  top.appendChild(el("span", "phone-halt-dot", "·"));
  top.appendChild(el("span", "phone-halt-age", fmtAgeShort(r.last_heartbeat_ts)));
  top.appendChild(el("span", "board-sp"));
  top.appendChild(el("span", "phone-halt-state", stateForm(r, "triage")));
  card.appendChild(top);
  const title = el("p", "phone-halt-title", inboxTitle(r));
  title.title = inboxTitle(r);
  card.appendChild(title);
  const why = shortHaltReason(r);
  if (why) card.appendChild(markShortReason(el("p", "phone-halt-why", why)));
  card.appendChild(phoneHaltActions(r));
  return card;
}

// phoneHaltActions is the card's verb row: the run's own surface verbs in the
// page's one G6 order (surfaceVerbs), the runs pane's words (BOARD_ACT_LABELS),
// and the phone's verb look (MOBILE_ACT_CLASS) — Answer and Resume fill, Stop
// ghosts. Each button carries the run and the verb, so a tap rides the shipped
// Needs-you answer path and the shipped verb path (postChoiceAction): the phone
// posts nothing of its own.
function phoneHaltActions(r) {
  const acts = el("div", "phone-halt-actions");
  for (const a of surfaceVerbs(r)) {
    const c = CHOICES.find((x) => x.verb === a.verb);
    const btn = el("button", `phone-halt-act ${MOBILE_ACT_CLASS[a.verb] || "b"}`,
      BOARD_ACT_LABELS[a.verb] || (c ? c.label : a.verb));
    btn.type = "button";
    btn.dataset.run = r.run_id;
    btn.dataset.verb = a.verb;
    acts.appendChild(btn);
  }
  return acts;
}

// pad2 is the clock's zero-pad seam: the day stamp and every HH:MM the page
// words share this one copy (SPEC-003).
const pad2 = (n) => String(n).padStart(2, "0");

// digestDayStamp is the day the digest reads, in the record's own date form
// ("2026-12-19"). The record writes UTC (the ledger writer and journal.FormatTS
// both stamp UTC, and chief/digest.go narrows the day's cards by the UTC date),
// so the page reads the same UTC day off its clock — the one zone SPEC-056
// ### CDT-872 AC2 needs to agree with the served set. The UTC parts are the
// record's parts; no local-time reader enters the day.
function digestDayStamp(now) {
  return `${now.getUTCFullYear()}-${pad2(now.getUTCMonth() + 1)}-` +
    `${pad2(now.getUTCDate())}`;
}

// stampDay is the day one served stamp names. An unparseable stamp names none.
function stampDay(ts) {
  return typeof ts === "string" && /^\d{4}-\d{2}-\d{2}/.test(ts)
    ? ts.slice(0, 10) : "";
}

// renderTodayCounts paints the count row: one box per figure, the figure over
// the word, in TODAY_COUNTS' order. Each figure is the section's own row count
// (D6) — the caller folds the sections once and hands the set here, so the row,
// the headline, and the sections can never disagree.
function renderTodayCounts(counts) {
  const host = $("summary-counts");
  host.replaceChildren();
  for (const [word, key] of TODAY_COUNTS) {
    const box = el("div", "today-count");
    box.dataset.kind = key;
    box.appendChild(el("b", "today-count-n", String(counts[key].length)));
    box.appendChild(el("span", "today-count-w", word));
    host.appendChild(box);
  }
}

// todayLine is one digest row (today.html's .line): the state icon, the id
// cell, the words, an optional tag, and the time. The row is a real anchor to
// the place it opens, so the browser's own affordances work and the page's
// delegated click answers a plain click through the shipped seam.
function todayLine(className, href, r, words, tag, at) {
  const line = el("a", `line ${className}`);
  line.href = href;
  if (r) {
    line.dataset.run = r.run_id;
    const icon = stateIconNode(r);
    conf(icon, 'data-conf="run-status-dot"');
    line.appendChild(icon);
  }
  line.appendChild(el("span", "line-id", words.id));
  const ti = el("span", "line-ti", words.ti);
  ti.title = words.ti;
  line.appendChild(ti);
  if (tag) line.appendChild(el("span", "line-tag", tag));
  line.appendChild(el("span", "line-when", at || ""));
  return line;
}

// todayStamp words a row's time. The digest reads one zone — the record's UTC
// (digestDayStamp, chief/digest.go's day, the journal's own stamps) — so the row
// prints the shipped UTC clock seam (stallClock: "21:42Z", the Z the operator
// reads beside a session time) rather than a local reading the day bucket cannot
// agree with. A stamp the page cannot read names no time.
function todayStamp(ts) {
  return stallClock(ts);
}

// renderTodayHalts fills "Needs an answer" from the served needs_operator rows
// (AC2): the run key, the halt's reason and gate, the state reading, and the
// time. Each row opens Needs you with that halt selected (AC3).
function renderTodayHalts(needs) {
  const host = $("summary-needs");
  host.replaceChildren();
  const shown = needs.slice(0, TODAY_NEEDS_ROWS);
  if (!shown.length) {
    host.appendChild(el("p", "empty", todaySectionWords(SUMMARY_EMPTY.halts)));
    return;
  }
  for (const r of shown) {
    // D6: the row names the halt in words ("Stopped by you · ship"), never the
    // journal's token (`operator_halt`).
    const why = r.halt ? shortHaltReason(r) : factLine([]);
    const line = todayLine("today-halt", "/needs", r,
      { id: runKey(r), ti: why || summaryWhy(r) },
      stateForm(r, "triage"), todayStamp(r.last_heartbeat_ts));
    const reasonNode = line.querySelector(".line-ti");
    if (reasonNode) markShortReason(reasonNode);
    line.dataset.halt = r.run_id;
    conf(line, 'data-conf="today-halt"');
    host.appendChild(line);
  }
}

// todayDecisionRows is "Decisions answered today"'s row set (SPEC-056 ###
// CDT-872 AC2, amended by DRIVER-RULING-904-RENDER-1 D6): the day's served
// decision-card ledger, in the page's one order, collapsed to one row per
// distinct reading. Three attempts of one ticket that answered the same card at
// the same gate with the same verb are one reading — three rows that differ
// only in the state icon answer no question. The set is the section's and the
// counter's one source, so the figure names the rows the page draws.
function todayDecisionRows(rows, day) {
  const candidates = [];
  for (const r of rows) {
    for (const card of (r.today_cards || [])) {
      if (stampDay(card.ts) === day) candidates.push([r, card]);
    }
  }
  candidates.sort((a, b) => (Date.parse(b[1].ts) || 0) - (Date.parse(a[1].ts) || 0)
    || runKey(a[0]).localeCompare(runKey(b[0])));
  const seen = new Set();
  const out = [];
  for (const [r, card] of candidates) {
    const words = factLine([runKey(r), card.gate, card.decision,
      decidedByWords(card.decided_by)]);
    if (seen.has(words)) continue;
    seen.add(words);
    out.push([r, card]);
  }
  return out;
}

// renderTodayDecisions fills "Decisions answered today" from the served
// decision-card ledger read (AC2): the run key, the card's gate, its decision
// verb, who answered it, and the time. Each row opens that run's overlay on its
// journal tab (AC3). The set is todayDecisionRows' — the section's and the
// counter's one source (D6).
function renderTodayDecisions(seen) {
  const host = $("summary-decisions");
  host.replaceChildren();
  const shown = seen.slice(0, TODAY_FINISHED_ROWS);
  if (!shown.length) {
    host.appendChild(el("p", "empty",
      todaySectionWords(SUMMARY_EMPTY.decisions)));
    return;
  }
  for (const [r, card] of shown) {
    const line = todayLine("today-decision", pathForRun(r.run_id, "events"), r,
      { id: runKey(r), ti: factLine([card.gate, card.decision]) },
      decidedByWords(card.decided_by), todayStamp(card.ts));
    const statusIcon = line.querySelector("svg");
    if (statusIcon) statusIcon.remove();
    line.dataset.tab = "events";
    conf(line, 'data-conf="today-decision"');
    host.appendChild(line);
  }
}

// A release watch names the release and its tickets; the last ticket is the
// one the release commit subject names. Use its newest attempt for the title,
// and the release episode when that attempt has no served ship timestamp.
function releaseShipRows(rows, day) {
  const out = [];
  for (const watch of rows) {
    const release = watch && watch.release;
    if (!release || !release.version || !Array.isArray(release.tickets)
      || !release.tickets.length) continue;
    const ticket = release.tickets[release.tickets.length - 1];
    const candidates = rows.filter((r) => r && r.ticket === ticket && !r.superseded_by);
    candidates.sort((a, b) => runEventStamp(b) - runEventStamp(a));
    const source = candidates[0] || rows.find((r) => r && r.ticket === ticket);
    if (!source) continue;
    const at = source.shipped_ts || releaseEpisodeStamp(watch) || watch.last_heartbeat_ts || "";
    if (!at || stampDay(at) !== day) continue;
    out.push({ ...source, shipped: true, shipped_version: release.version, shipped_ts: at });
  }
  return out;
}

function todayShipTitle(r) {
  const subject = subjectOf(r);
  return subject ? factLine([runKey(r), subject]) : runKey(r);
}

// todayShipRows is "Ships that landed"'s row set (AC2, D6): one row per
// release, newest first. Release-watch data fills ships whose ticket rows lack
// the served shipped boolean; explicit ship rows remain the fallback.
function todayShipRows(rows, day) {
  const byVersion = new Map();
  for (const r of summaryFinishedRows(rows)) {
    if (!(r.shipped === true || r.shipped_version)) continue;
    const at = r.shipped_ts || r.last_heartbeat_ts || "";
    if (!at || stampDay(at) !== day) continue;
    const key = r.shipped_version || r.run_id;
    if (!byVersion.has(key)) byVersion.set(key, { ...r, shipped_ts: at });
  }
  for (const r of releaseShipRows(rows, day)) byVersion.set(r.shipped_version, r);
  return Array.from(byVersion.values()).sort((a, b) =>
    (Date.parse(b.shipped_ts) || 0) - (Date.parse(a.shipped_ts) || 0));
}

// renderTodayShips fills "Ships that landed" from the served ship reading
// (AC2): the version the release commit subject names (`shipped_version`), the
// ticket and its title, and the release-watch episode time (`shipped_ts`). The
// band is the served shipped reading — a ticket whose release subject names no
// version keeps its row and shows no version cell, which is the honest absence
// AC2 names. The row lands today when the record dates the release commit to
// this day; a ship the record dates nowhere stays (the record names no day for
// it, and the page invents none). Each row opens that run's overlay on its
// journal tab (AC3).
function renderTodayShips(shipped) {
  const host = $("summary-ships");
  host.replaceChildren();
  const shown = shipped.slice(0, TODAY_FINISHED_ROWS);
  if (!shown.length) {
    host.appendChild(el("p", "empty", todaySectionWords(SUMMARY_EMPTY.ships)));
    return;
  }
  for (const r of shown) {
    const words = r.shipped_version
      ? { id: r.shipped_version, ti: todayShipTitle(r) }
      : { id: runKey(r), ti: runSubject(r) || runKey(r) };
    const line = todayLine("today-ship", pathForRun(r.run_id, "events"), r,
      words, "", todayStamp(r.shipped_ts || runAgeSourceTS(r)));
    line.dataset.tab = "events";
    conf(line, 'data-conf="today-ship"');
    host.appendChild(line);
  }
}

// renderTodayNow writes the "Working now" stanza (AC2): the live runs in the
// Slots, each named with its phase, over the one link into the Timeline. The
// stanza names runs; it draws no runs list.
const OPEN_TIMELINE = "Open Timeline";

function renderTodayNow(working) {
  const host = $("summary-working");
  host.replaceChildren();
  if (!working.length) {
    host.appendChild(el("span", "today-now-words",
      todaySectionWords(SUMMARY_EMPTY.working)));
    return;
  }
  host.appendChild(el("span", "today-now-words",
    `${working.length} ${working.length === 1 ? "run" : "runs"} working`));
  host.appendChild(document.createTextNode(" · "));
  const link = el("a", "today-now-link", OPEN_TIMELINE);
  link.href = "/runs?view=timeline";
  conf(link, 'data-conf="today-timeline-link"');
  host.appendChild(link);
}

// renderSummary paints the Today digest (SPEC-056 ### CDT-872 AC2/AC3): the
// headline, the day's four counts, the halts that still need an answer, the
// decisions answered today with the verb each carried, the ships that landed
// with the version the release commit names, and the one "Working now" stanza.
// The page carries no runs list: the Runs page is the list, and every row here
// links into the surface that owns it.
function renderSummary(rows) {
  const now = new Date();
  const day = digestDayStamp(now);
  // D6 (DRIVER-RULING-904-RENDER-1): the digest folds its four sections ONCE
  // and paints the headline, the count row, and every section from that one
  // set. A count folded off the raw journal (`run_completed` rows) and a section
  // built off the served ship reading disagreed — "3 Shipped" over "No ship has
  // landed today" — because they were two readings of the day.
  const needs = summaryNeedsRows(rows);
  const working = summaryTodayWorkingRows(rows);
  const ships = todayShipRows(rows, day);
  const decisions = todayDecisionRows(rows, day);
  const counts = { needs, working, ships, decisions };
  // CDT-890 render review (driver item B6): Today's header wears no count — a
  // bare number beside the page name answers no question. The open-halt count
  // speaks where it acts (the `Open the halts` verb) and in the digest's own
  // headline; the day line joins the footer's status block above, where it
  // prints once for every page (CDT-904 AC6 retires the page's own copy).
  $("summary-headline").textContent = summaryHeadline(working.length, needs.length);

  // The phone fold: the head's label and badge speak the live needs count in
  // the artboard's form (ruling K2); syncScreen sets data-screen at boot, so
  // the desktop page never stamps.
  const isPhone = isPhoneScreen();
  $("summary-mobile-badge").textContent = mobileBadgeText(needs.length);
  if (isPhone) mobileNeedsPill();

  // AC3: the head's `Open the halts` verb names the count it opens.
  const haltsCount = $("summary-halts-count");
  haltsCount.textContent = needs.length ? String(needs.length) : "";
  $("summary-halts-link").hidden = needs.length === 0;

  renderTodayCounts(counts);
  renderTodayHalts(needs);
  renderTodayDecisions(decisions);
  renderTodayShips(ships);
  renderTodayNow(working);
}

// --- The Runs board view (CDT-698-C4) --------------------------------
// The board view, per artboard 01 (Main.dc.html): every run the journal
// serves in the artboard's five columns, and the picked run answered in the
// side drawer beside the table. Unlike the inbox and the Summary, the board
// lists the finished, failed, and stopped runs too — it is the whole journal
// in the one urgency order (AC1). The state text is the page's own
// plain-language reading, so no journal code reaches a column (the C2 rule).
// The drawer's verbs ride the run page's gate table (AC3) and post through
// the Console's own action call site.

// STATE_WORDS spells the states HALT_READINGS does not name, so the state
// column is a word the operator reads and never a journal token.
const STATE_WORDS = {
  running: "Running", claimed: "Claimed", new: "Queued",
  completed: "Completed", failed: "Failed", waiting: "Waiting",
  suspended: "Suspended",
};
const BOARD_STATE_FALLBACK = "No state recorded.";
// The absence glyph for a host, a workflow, and a time is the em-dash — the
// artboards' own (CDT-763-C4 ruling D3).
const BOARD_EMPTY = "Nothing has run yet. Route work to start one.";

// runsWhy is the one readable "Why it stopped" line (CDT-868 AC7): the page's
// plain-sentence reader over the run's own row. It is prose built from the
// halt's reading, never a transcript, so no "tool:" line and no arrow line
// reaches the block.
function runsWhy(r) {
  return decisionWhy(r);
}

// ticketRows is R1's fold (CDT-788 AC2, DRIVER-RULING-904-FINAL-3 T3): one row
// per ticket — the carrier attempt — so Timeline, List, Board, and Today never
// draw the same ticket twice. Older attempts belong in the run detail's Earlier
// attempts list. A live superseded row still outranks a result carrier
// (CDT-956 AC2 keeps it in every live count and band).
function newerCarrier(a, b) {
  const at = runEventStamp(a);
  const bt = runEventStamp(b);
  if (at !== bt) return at > bt;
  const aa = (a && a.attempt) || 1;
  const bb = (b && b.attempt) || 1;
  if (aa !== bb) return aa > bb;
  return String(a.run_id) > String(b.run_id);
}

function foldLiveRow(r) {
  if (!r || !isLiveRow(r)) return false;
  const key = runStateKey(r);
  return key === "running" || key === "claimed" || key === "suspended"
    || waitsOnOperator(r);
}

function ticketCarrierRank(r) {
  if (!r) return 0;
  if (foldLiveRow(r)) return 2;
  if (!r.superseded_by) return 1;
  return 0;
}

function ticketRows(rows) {
  const out = new Map();
  for (const r of rows) {
    if (!r) continue;
    const key = r.ticket || r.run_id;
    const prev = out.get(key);
    if (!prev) { out.set(key, r); continue; }
    const ra = ticketCarrierRank(r);
    const rb = ticketCarrierRank(prev);
    if (ra > rb || (ra === rb && newerCarrier(r, prev))) out.set(key, r);
  }
  return Array.from(out.values()).filter((r) => ticketCarrierRank(r) > 0);
}

// isActiveRow is the Active filter's membership (R5, AC6): live work only —
// the running run, the queue, and the rows that still need the operator (the
// stalled reading, and a halt the operator did not choose that R1–R4 left
// standing). A completed, failed, stopped, resolved, superseded, or archived
// row is history: All shows it, Active never does (Step-5 ruling Q2).
function isActiveRow(r) {
  if (!r || r.archived || isShippedHalt(r) || isStoppedByYou(r)) return false;
  if (waitsOnOperator(r)) return true;
  const key = runStateKey(r);
  return key === "running" || key === "claimed" || key === "new"
    || key === "waiting" || key === "queued" || key === "stalled"
    || key === "suspended";
}

// boardRows is the board's row set: one row per ticket (R1) in the page's one
// order (CDT-790 AC1). CDT-788 AC6's flat newest-first reading of the All tab
// is superseded by the shared sort: the history still reads newest event first
// inside its group, and the groups put the live work above it.
function boardRows(rows) {
  return sortRuns(ticketRows(rows));
}

// The list's tabs (CDT-763-F2 T13, chief-linear runs.html): All, Active, Done.
// CDT-788 AC6 amends the set and the default: Active is the default the
// operator lands on, and its membership is R5's closed set — running, the
// queue, and the rows that still need the operator — with Done the terminal
// history and All the newest-first history of every ticket.
const BOARD_FILTERS = [
  ["all", "All", () => true],
  ["active", "Active", (r) => isActiveRow(r)],
  ["done", "Done", (r) => runGroupKey(r) === "done"],
];

// RUNS_VALUE_FILTERS are the two cycling chips the page's head carries
// (CDT-763-C6 ruling F2, Kanban.html:29-30, lifted onto the whole page by
// CDT-868 AC3): each chip's values come from the runs the journal serves,
// never a fixed list, and "any" is the page's own unfiltered word.
const RUNS_VALUE_FILTERS = [
  ["host", "Host", (r) => r.host, (v) => hostWord(v, "title")],
  ["workflow", "Workflow", (r) => r.workflow, (v) => v],
];
const RUNS_FILTER_ANY = "any";

// boardFilter is the run list's one choice, shared by the views that list
// runs — Runs (and the phone's list with it), Console, and Today's
// hand-off (AC6) — so the operator's read of "live work" is one reading.
// The Timeline is not one of them: its window is that view's only run
// picker (SPEC-045 ### CDT-813 AC2). It is never the inbox's choice.
//
// CDT-790 AC5: Active is the Console's live-only default as well as the runs
// list's, and its membership (isActiveRow) is exactly the live work the
// Console shows: the rows that need you, the running runs, and the queue.
let boardFilter = "active";
// U2: Today's decision digest shows the newest five rows; the Show all link
// expands the rest in place and this flag survives the mirror re-render.
let todayDecisionsExpanded = false;

// runsValues is the shared filter's value half (CDT-868 AC3): the host and the
// workflow the page's chips cycle. One choice, read by list, board, and
// timeline alike.
let runsValues = { host: "", workflow: "" };

// RUNS_GROUPS is the runs list's grouping (T13, runs.html:6-22): the runs
// that need you lead, the working run follows, the queue follows it, and the
// finished runs close. Each group wears its own state icon; the word and the
// count are the group's live reading.
//
// From CDT-788 the tests read the row, not the state key: "Needs you" is the
// served `needs_operator` reading (R3/R5), and the run you stopped, the
// resolved halt, and the archived halt are Done-side history (AC4). The four
// tests stay a closed cover of every row a payload can carry
// (CDT-763-F2 QA F2): a row the needs reading claims leaves the Running band,
// so it is counted once, and every state key lands in exactly one band.
const RUNS_GROUPS = [
  ["needs-you", "Needs you", "stalled", (r) => waitsOnOperator(r)],
  ["running", "Running", "running", (r) => {
    if (waitsOnOperator(r)) return false;
    const key = runStateKey(r);
    return key === "running" || key === "claimed" || key === "stalled";
  }],
  ["suspended", "Suspended", "suspended", (r) => {
    if (isReleaseEpisode(r)) return false;
    const key = runStateKey(r);
    return key === "new" || key === "waiting" || key === "queued"
      || key === "suspended";
  }],
  ["done", "Done", "done", (r) => {
    // A halt that still pages the operator lives in "Needs you" (R5), so the
    // bands stay disjoint: Done is the terminal history, the halt you chose
    // included. A shipped halt is history even when the served flag is stale.
    if (isStoppedByYou(r) || isShippedHalt(r)) return true;
    if (waitsOnOperator(r)) return false;
    const key = stateKey(r.state);
    return key === "completed" || key === "failed" || key === "stopped"
      || key === "halted";
  }],
];

// RUN_SORT_GROUPS is the one group order every screen that draws runs uses
// (SPEC-045 ### CDT-790 AC1, amended by SPEC-056 ### CDT-868 AC4): the runs
// page's four bands, in the page's own order — Needs you, Running, Suspended,
// Done. One table decides the bands and the order between them, and the band
// set is closed: the parked run (suspended), the queue, the waiter, and the
// unclaimed run all ride Suspended, so every row the payload carries lands in
// exactly one band. The state-word rank inside a group retires with
// RUNS_ROW_ORDER: the CDT-763-C4 ruling D1 ordering it encoded is superseded
// here (CDT-789 AC3 words the states; this orders them).
const RUN_SORT_GROUPS = RUNS_GROUPS.map(([key]) => key);

// RUN_EVENT_FIELDS are the served timestamps a run row can carry, each named as
// the pair [the object holding it, the field on it]; "" is the row itself. The
// newest of them is the row's most recent journal event (AC1): the heartbeat the
// Chief last heard, and the halt's own row time — a halted run beats no
// heartbeat, so its halt row is the newest event it has. A row that carries
// neither yields 0, and the run id tie-break governs it.
const RUN_EVENT_FIELDS = [["", "last_heartbeat_ts"], ["halt", "ts"]];

// runEventStamp is a row's newest journal event in milliseconds, 0 when the
// served row names none.
function runEventStamp(r) {
  let stamp = 0;
  for (const [obj, field] of RUN_EVENT_FIELDS) {
    const holder = obj ? r[obj] : r;
    const at = holder && holder[field] ? Date.parse(holder[field]) : NaN;
    if (!Number.isNaN(at) && at > stamp) stamp = at;
  }
  return stamp;
}

// runGroupKey is the shared group one row rides: the RUNS_GROUPS test that
// claims it (R5's membership, read the same way the runs list's bands read
// it). A row no band claims has no group.
function runGroupKey(r) {
  const band = RUNS_GROUPS.find(([, , , test]) => test(r));
  return band ? band[0] : "";
}

function groupCount(rows, key) {
  return ticketRows(rows).filter((r) => runGroupKey(r) === key).length;
}

function runGroupRank(r) {
  const i = RUN_SORT_GROUPS.indexOf(runGroupKey(r));
  return i === -1 ? RUN_SORT_GROUPS.length : i;
}

// sortRuns is the page's one sort (AC1): the group order Needs you, Running,
// Queued, Done, and inside a group the newest journal event first with the run
// id breaking equal stamps. Every screen that draws runs — Today, Needs you,
// Runs, the Board's columns, the Timeline's lanes, and the Console — routes
// through it; no screen keeps a second sort implementation. The tie-break is the
// run id's own code-point order, the same rule the lane's mirror applies.
function sortRuns(rows) {
  return rows.slice().sort((a, b) =>
    (runGroupRank(a) - runGroupRank(b))
    || (runEventStamp(b) - runEventStamp(a))
    || (String(a.run_id) < String(b.run_id) ? -1
      : String(a.run_id) > String(b.run_id) ? 1 : 0));
}

function boardFilterTest() {
  const entry = BOARD_FILTERS.find((f) => f[0] === boardFilter);
  return entry ? entry[2] : BOARD_FILTERS[0][2];
}

// filterRows narrows a row list through the list's own tab (AC6). The views
// that draw the board's rows — the Runs list, the Console's list, and Today's
// hand-off — ride it, so one choice answers "live work" on all of them. The
// Timeline rides the window alone (SPEC-045 ### CDT-813 AC2).
function filterRows(rows) {
  const test = boardFilterTest();
  return rows.filter((r) => test(r));
}

// runsRows is the page's ONE filtered row set (CDT-868 AC3): one row per
// ticket, in the page's one order, narrowed by the shared filter — the state tab
// and the two chips. List, board, and timeline all draw from here, so the same
// filter narrows all three modes and no mode carries a filter of its own.
// CDT-872 AC2 retires Today's band hand-off with the sections' "Show all" verbs:
// the digest links to a run, a halt, and the Timeline, never to a filtered list.
function runsRows(rows) {
  const test = boardFilterTest();
  return boardRows(rows).filter((r) => test(r)
    && (!runsValues.host || r.host === runsValues.host)
    && (!runsValues.workflow || r.workflow === runsValues.workflow));
}

// runsValueValues lists one chip's live values, in the page's row order.
function runsValueValues(rows, name) {
  const entry = RUNS_VALUE_FILTERS.find((f) => f[0] === name);
  const out = [];
  for (const r of boardRows(rows)) {
    const value = entry ? entry[2](r) : "";
    if (value && !out.includes(value)) out.push(value);
  }
  return out;
}

// The cycling chips retire with the redesigned header (CDT-890 AC4): the Filter
// menu names the value the operator picks, so nothing cycles.

// renderRunsFilters words the state segments, the title's count, the Filter
// menu's options, and the active filters' chips, and marks the chosen ones, so
// no choice is carried by colour alone (CDT-890 AC4, SCOPE-Q-2/SCOPE-Q-4).
function renderRunsFilters(rows) {
  for (const [name, word] of BOARD_FILTERS) {
    const btn = $(`runs-filter-${name}`);
    btn.textContent = word;
    btn.setAttribute("aria-pressed", String(boardFilter === name));
  }
  // The header's count is the visible row count of the current state switch
  // and Filter-menu filters — the one row set every mode draws.
  $("runs-count").textContent = String(runsRows(rows).length);
  renderRunsFilterMenu(rows);
  renderRunsChips();
}

// renderRunsFilterMenu builds the Filter menu's one group per run filter — host
// and workflow, and any later filter the table gains — with one 24 px option per
// value the served row set carries. The trigger is the toolbar's one 28 px
// control; no select box is built (AC4).
function renderRunsFilterMenu(rows) {
  const panel = $("runs-filter-panel");
  panel.replaceChildren();
  for (const [name, word, , show] of RUNS_VALUE_FILTERS) {
    const group = el("div", "filter-group");
    group.setAttribute("role", "group");
    group.setAttribute("aria-label", `${word} filter`);
    group.appendChild(el("p", "filter-label", word));
    const opts = el("div", "filter-opts");
    const any = el("button", "filter-opt", RUNS_FILTER_ANY);
    any.type = "button";
    any.dataset.filterName = name;
    any.setAttribute("aria-pressed", String(runsValues[name] === ""));
    opts.appendChild(any);
    for (const value of runsValueValues(rows, name)) {
      const opt = el("button", "filter-opt", show(value));
      opt.type = "button";
      opt.dataset.filterName = name;
      opt.dataset.filterValue = value;
      opt.setAttribute("aria-pressed", String(runsValues[name] === value));
      opts.appendChild(opt);
    }
    group.appendChild(opts);
    panel.appendChild(group);
  }
}

// renderRunsChips words one 24 px chip per filter the page is holding, each with
// its own way off: removing the chip clears that filter (AC4).
function renderRunsChips() {
  const host = $("runs-chips");
  host.replaceChildren();
  for (const [name, word, , show] of RUNS_VALUE_FILTERS) {
    const chosen = runsValues[name];
    if (!chosen) continue;
    const chip = el("span", "runs-chip");
    chip.dataset.filter = name;
    chip.appendChild(el("span", "runs-chip-word", `${word}: ${show(chosen)}`));
    const off = el("button", "runs-chip-remove", "✕");
    off.type = "button";
    off.dataset.filterClear = name;
    off.setAttribute("aria-label", `Clear the ${word} filter`);
    chip.appendChild(off);
    host.appendChild(chip);
  }
  host.hidden = host.children.length === 0;
}

// setRunsFilter is the menu's one writer: one value per filter, the empty value
// meaning "any". The narrowed set reaches all three modes (CDT-868 AC3).
function setRunsFilter(name, value) {
  runsValues[name] = value;
  saveRunsScroll();
  applyListFilter();
}

// closeRunsFilterMenu folds the disclosure; the trigger owns the open state and
// the menu never keeps a filter it did not apply.
function closeRunsFilterMenu() {
  $("runs-filter-toggle").setAttribute("aria-expanded", "false");
  $("runs-filter-panel").hidden = true;
}

// markRunsSelection marks the shared pick in every mode (CDT-868 AC3): the
// list's row, the board's card, and the timeline's lane all name one run, and
// each mode shows it as the selected one.
function markRunsSelection() {
  const scope = document.querySelectorAll("#view-runs [data-run-pick]");
  for (const node of scope) {
    const on = node.dataset.runPick === boardPick && boardPick !== "";
    node.classList.toggle("sel", on);
    node.toggleAttribute("aria-current", on);
    if (on) node.setAttribute("aria-current", "true");
  }
}

// boardStateText is one row's state in the board's pill words (STATE_FORMS'
// "pill" form): a halt wears the stalled reading, the run the operator
// stopped wears the operator words, and every other state wears its word.
// No journal code reaches a column (the C2 rule, CDT-763-C4 D1).
function boardStateText(r) {
  return stateForm(r, "pill");
}

// boardSubjectFull is the board cell's tooltip: the whole first line of the
// journaled title, unclipped, and empty where the whole subject IS the key
// (SPEC-045 ### CDT-806 AC3) — the cell that clips must not hand the operator
// a tooltip that repeats the key the row already prints.
function boardSubjectFull(r) {
  return subjectOf(r);
}

// boardTitle is the board's subject cell (runs.html:7 .ti): the store H1 the
// workflow journaled (CDT-763-C3) verbatim. CDT-763-F3 ruling T1: the subject
// is verbatim, and CDT-806 AC3 empties the cell where the subject IS the key —
// the row's id cell prints the key, so the subject cell prints nothing and the
// row names the run once (the kanban card's rule).
function boardTitle(r) {
  return runSubject(r);
}

// boardRowTitle is the runs list's subject cell with the row's bound lifted
// (SPEC-064 AC8, MUST line 113): the whole journaled title, unwrapped by no
// 80-character clip and closed by no UI-inserted ellipsis — the cell wraps it
// across lines at every width (style.css .board-title). It stays empty where
// the whole subject IS the key (CDT-806 AC3), so the row's id cell prints the
// key alone: that is AC8's key-only fallback, and the row names the run once.
function boardRowTitle(r) {
  return subjectOf(r);
}

// runHeading is the name a surface prints when it carries no id cell of its
// own: the board's subject cell, and the key where CDT-806 AC3 empties it. The
// fallback is one copy (SPEC-003 copy-extract, CDT-806 QA round 1).
function runHeading(r) {
  return boardTitle(r) || runKey(r);
}

// runHeadingFull is the same name with the row's bound lifted
// (SPEC-064 ### CDT-904 AC8/AC15): the surfaces that own a whole line for the
// name — the Runs side panel's title, the overlay's content heading, and the
// overlay's breadcrumb — print the subject in full and wrap it, with the key
// only where the journal names no title. The list row keeps runHeading: its
// cell is one line high by the artboard's law.
function runHeadingFull(r) {
  return subjectOf(r) || runKey(r);
}

// retryLeftReading words the budget a halted run still has, in the screens'
// own words: "1 retry left" (runs.html:7, needs.html:8, phone.html:20,
// kanban.html). The count is a fact about a budget — the caller asks only
// where one above 0 exists (CDT-698-C2 AC3).
function retryLeftReading(r) {
  const left = r.halt.retry_remaining;
  return `${left} retry${left === 1 ? "" : "s"} left`;
}

// runsMeta is the runs row's grey word (runs.html:7 .m): the run's own
// reading — the phase leads, the queue's after-reading follows, the run you
// stopped reads "Stopped by you", and the halt's retries ride the state word.
// No journal code reaches the column (the C2 rule, CDT-763-C4 D1). The needs
// inbox and the phone's needs rows read the same line (inboxMeta).
function runsMeta(r) {
  if (isShippedHalt(r) || isShippedStop(r)) {
    return r.shipped_version ? `Shipped ${r.shipped_version}` : stateForm(r, "triage");
  }
  const k = runStateKey(r);
  // The post-release episode row's grey word is its release and its newest word
  // (SPEC-063 ### CDT-861 AC8) — the release version, never a journal code.
  if (isReleaseEpisode(r)) return releaseEpisodeMeta(r.release);
  if (k === "waiting") return slotAfterReading(r) || spawnSlotReading(r);
  return phaseOrElse(r, () => {
    if (k === "stopped") return "Stopped by you";
    const word = stateForm(r, "triage");
    if ((isHaltKey(k) || k === "stalled") && r.halt && r.halt.retry_budget > 0) {
      return `${word}, ${retryLeftReading(r)}`;
    }
    return word;
  });
}

function releaseWatchSteps(r) {
  return r && r.release && Array.isArray(r.release.steps) ? r.release.steps : [];
}

function releaseCurrentStepWord(r) {
  const steps = releaseWatchSteps(r);
  const current = steps[steps.length - 1];
  return current && current.step ? current.step : "";
}

// Release watches carry the deploy question in their step ledger even when
// the watch row has no heartbeat or halt. Keep the reason to one operator line.
function releaseWatchReason(r) {
  const steps = releaseWatchSteps(r);
  const blocked = steps.some((s) => s && s.step === "deploy" && s.outcome === "blocked");
  const refused = steps.some((s) => s && ((s.step === "resume" && s.outcome === "refused")
    || /resume refused/i.test(s.detail || "")));
  if (blocked && refused) return "Deploy blocked · resume refused";
  if (blocked) return "Deploy blocked";
  if (refused) return "Resume refused";
  const question = r && r.release && r.release.operator_question;
  return typeof question === "string" && question ? clipWords(question, 80) : "";
}

// The open question, rather than a later supersede row, is the useful age for
// a release watch that has not heartbeated. Completed watches use their own
// heartbeat through runAgeSourceTS.
function releaseWatchStamp(r) {
  const steps = releaseWatchSteps(r).filter((s) => s && typeof s.ts === "string");
  const relevant = steps.filter((s) => s.step === "question" || s.outcome === "blocked"
    || s.outcome === "refused");
  const episode = steps.filter((s) => s.step === "episode");
  const step = relevant[relevant.length - 1] || episode[episode.length - 1]
    || steps[steps.length - 1];
  return step ? step.ts : "";
}

function releaseEpisodeStamp(r) {
  const steps = releaseWatchSteps(r).filter((s) => s && s.step === "episode" && s.ts);
  return steps.length ? steps[steps.length - 1].ts : "";
}

// lastOutputSourceTS is the real last-output reading: the newest of the
// checks progress and the run's own last_output_ts. A heartbeat is not output.
function lastOutputSourceTS(r) {
  const progress = progressTS.get(r.run_id) || "";
  const own = (r && r.last_output_ts) || "";
  const a = Date.parse(progress);
  const b = Date.parse(own);
  if (Number.isNaN(a)) return own || "";
  if (Number.isNaN(b)) return progress || "";
  return a >= b ? progress : own;
}

// runAgeSourceTS remains the D4 age-cell source: newest progress or heartbeat,
// with the release-watch fallback. It is deliberately not the last-output source.
function runAgeSourceTS(r) {
  const out = progressTS.get(r.run_id) || "";
  const beat = (r && r.last_heartbeat_ts) || "";
  const release = releaseWatchStamp(r);
  const a = Date.parse(out);
  const b = Date.parse(beat);
  if (Number.isNaN(a)) return beat || release || "";
  if (Number.isNaN(b)) return out || release || "";
  return a >= b ? out : beat;
}

// runsReason is the runs row's reason cell (SPEC-064 ### CDT-904 AC3, the
// runs-list.html mockup's .m — one line, right-aligned before the phase):
// "Halted at plan-approve, BC1 · suspended, slot released", "Stint 1 · last
// output <1m ago", "Shipped v2.9.54". Every clause is derived from the served
// row — the halt's own reading, the attempt and last-output readings, the
// shipped version, the queue's after-reading. A row with nothing to say leaves
// the cell empty; the row invents no word.
function runsReason(r) {
  if (isShippedHalt(r) || isShippedStop(r)) {
    return r.shipped_version ? `Shipped ${r.shipped_version}` : stateForm(r, "triage");
  }
  if (isReleaseEpisode(r)) {
    const reason = releaseWatchReason(r);
    return reason ? `${stateForm(r, "triage")} · ${reason}` : stateForm(r, "triage");
  }
  if (runStateKey(r) === "completed") {
    const version = shippedVersionFor(r);
    if (version) return `Shipped ${version}`;
  }
  const k = runStateKey(r);
  if (isHaltKey(k) || k === "stalled") {
    // HALT_KEYS is the closed halt family and never carries "suspended", so the
    // halt's reading stands alone here; the suspended state words its own
    // release on its own branch below.
    return haltReading(r);
  }
  // DRIVER-RULING-904-RENDER-1 (D3): a ship is a reason, not a state. A run the
  // journal still calls live and that carries a shipped version says both — the
  // release it carried and the fact that it has not ended — so a ship never
  // reads as a finished run inside the Running band.
  if (r.shipped_version && (k === "running" || k === "claimed"
    || k === "stalled")) {
    return `Shipped ${r.shipped_version} · the run has not ended`;
  }
  if (r.shipped_version) return `Shipped ${r.shipped_version}`;
  if (k === "stopped") return "Stopped by you";
  if (k === "completed") return "Completed";
  if (k === "suspended") return "Suspended, slot released";
  if (k === "waiting") return slotAfterReading(r) || spawnSlotReading(r);
  if (k === "running" || k === "claimed") {
    const parts = [];
    if (r.stint || r.attempt) parts.push(`Stint ${stintNumber(r)}`);
    const out = lastOutputSourceTS(r);
    if (out) parts.push(`last output ${fmtAgeShort(out)} ago`);
    return parts.join(" · ");
  }
  const releaseReason = releaseWatchReason(r);
  if (releaseReason) return `${stateForm(r, "triage")} · ${releaseReason}`;
  return "";
}

function shippedVersionFor(r) {
  if (!r) return "";
  if (r.shipped_version) return r.shipped_version;
  if (isReleaseEpisode(r)) return r.release.version;
  const at = runEventStamp(r);
  if (!at || !r.ticket) return "";
  let best = null;
  for (const watch of servedRuns()) {
    if (!isReleaseEpisode(watch) || !(watch.release.tickets || []).includes(r.ticket)) continue;
    const first = releaseWatchSteps(watch).find((step) => step && step.ts);
    const stamp = first ? Date.parse(first.ts) : 0;
    if (!stamp || stamp > at + 60000) continue;
    if (!best || stamp > best.stamp) best = { version: watch.release.version, stamp };
  }
  return best ? best.version : "";
}

function runRowReason(r) {
  if (!r) return "";
  if (isShippedHalt(r) || isShippedStop(r)) {
    const version = shippedVersionFor(r);
    return version ? `Shipped ${version}` : canonicalStateWord(r);
  }
  if (isReleaseEpisode(r)) {
    const reason = releaseWatchReason(r);
    return reason ? `${canonicalStateWord(r)} · ${reason}` : canonicalStateWord(r);
  }
  const state = runStateKey(r);
  if (state === "stopped") return runsReason(r);
  if (r.halt && (runGroupKey(r) === "needs-you" || isHaltKey(state)
    || state === "stalled" || state === "stopped")) {
    return shortHaltReason(r);
  }
  return runsReason(r) || decisionWhy(r);
}

function boardCardStatus(r) {
  const group = runGroupKey(r);
  if (isReleaseEpisode(r)) return canonicalStateWord(r);
  const version = shippedVersionFor(r);
  if (group === "done") return version ? `Shipped ${version}` : canonicalStateWord(r);
  if (group === "needs-you") {
    const age = fmtAgeShort(runAgeSourceTS(r) || r.last_heartbeat_ts);
    return factLine([releaseWatchReason(r) || (r.halt && r.halt.gate),
      r.halt && r.halt.blocking_condition, canonicalStateWord(r), age]);
  }
  if (group === "running") {
    const facts = [runsMeta(r), `stint ${stintNumber(r)}`];
    if (r.attempt > 1) facts.push(`attempt ${r.attempt}`);
    const dur = runElapsedSourceTS(r);
    if (dur) facts.push(fmtAgeShort(dur));
    return factLine(facts);
  }
  if (group === "suspended") return haltFactState(r);
  return canonicalStateWord(r);
}

function cardActionVerbs(r) {
  return surfaceVerbs(r).map((action) => action.verb).filter(Boolean);
}

// boardRow is the runs list's row (runs.html:7-8, re-cut by SPEC-064 ### CDT-904
// R5 against the approved Runs list design: the state icon, the
// run id, the title, the one-line reason (right-aligned before the phase), the
// labelled phase, the host pill, and the real age in the last column. The row
// invents no word — every cell reads the served row. The whole row is the pick,
// and CDT-904 R5 makes it the overlay's opener: a row click opens the
// full-width run detail overlay as the page's only detail surface.
//
// CDT-904 AC7/AC7: the row is the list grid (style.css .board-row), so the
// reason, the labelled phase, the host pill, and the age sit in the columns
// the label row names. A run with no host still paints its pill cell — an
// empty one — so no column slides to fill the gap.
function boardRow(r) {
  const row = runLink("board-row", r.run_id);
  conf(row, 'data-conf="run-row"');
  row.dataset.state = runStateKey(r);
  row.dataset.runPick = r.run_id;

  row.appendChild(stateIconNode(r));
  const id = el("span", "board-id mono", runKey(r));
  row.appendChild(id);
  // SPEC-064 AC8 as DRIVER-RULING-904-RENDER-1 (D3) reads it: the cell is the
  // mockup's one-line `.ti` — nowrap over a clipped box with the ellipsis — so a
  // subject wider than the column is cut, and the WHOLE subject rides the cell's
  // tooltip (style.css `.board-title`, test-chief-live-data.sh's AC8). The
  // subject is the journaled H1 alone: the command premise renders as no title
  // anywhere (CDT-789 AC1). Both cells empty the subject where it IS the key, so
  // the row names the run once (CDT-806 AC3). The overlay keeps the full wrap.
  const title = el("span", "board-title", boardRowTitle(r));
  title.title = boardRowTitle(r);
  row.appendChild(title);
  // The reason cell (runs-list.html's .m, right-aligned before the phase):
  // the run's own one-line reading — the halt's gate and retries, the stint
  // and last output, the shipped version. The row's cell is one line by the
  // artboard's law, so the full reading rides the cell's tooltip.
  const reason = el("span", "board-reason", runsReason(r));
  const stall = stalledBadgeLine(r);
  if (stall) reason.title = stall;
  const idle = idleTurnBadgeLine(r);
  if (idle) reason.title = reason.title ? `${reason.title} ${idle}` : idle;
  row.appendChild(reason);
  // The labelled phase cell (runs-list.html's .ph: "phase plan"). A run the
  // journal gives no phase leaves the cell empty — the column stands.
  row.appendChild(el("span", "board-phase", phaseCell(r)));
  // A run with no host wears no pill (T5.2 hide-when-empty, CDT-763-F2 QA F4):
  // the bordered pill is the placeholder the artboard never draws. CDT-904
  // AC13 keeps the cell — the empty cell is the column's own absence.
  const host = el("span", "board-host");
  const hostName = hostWord(r.host, "title");
  if (hostName) host.appendChild(el("span", "chip", hostName));
  row.appendChild(host);
  row.appendChild(el("span", "board-age", fmtAgeShort(runAgeReadTS(r))));
  return row;
}

// boardColHead is the runs list's one label row (SPEC-064 ### CDT-904 AC3):
// Reason, Phase, Host, and Age name the four aligned columns above the first
// group, so a column is named, not guessed. The row rides the row grid — each
// label sits over its own cells and the icon/id/title cells stay empty.
function boardColHead() {
  const head = el("div", "board-cols");
  head.setAttribute("aria-hidden", "true");
  head.appendChild(el("span", "board-col-reason", "Reason"));
  head.appendChild(el("span", "board-col-phase", "Phase"));
  head.appendChild(el("span", "board-col-host", "Host"));
  head.appendChild(el("span", "board-col-age", "Age"));
  return head;
}

// boardGroup renders the group's head row (runs.html:6): the group's state
// icon, its word, and its live count.
function boardGroup(word, iconKey, count) {
  const grp = el("div", "board-grp");
  grp.setAttribute("aria-hidden", "true");
  const icon = iconNode(STATE_ICON[iconKey]);
  if (icon) grp.appendChild(icon);
  grp.appendChild(el("span", "board-grp-word", word));
  grp.appendChild(el("span", "board-grp-n", String(count)));
  return grp;
}

// boardPick is the row the det pane answers. It is the board's own choice: the
// inbox's selected decision and the run detail's selected run are separate.
let boardPick = "";

function renderBoard(rows) {
  const host = $("board-rows");
  host.replaceChildren();
  const list = runsRows(rows);
  renderRunsFilters(rows);
  const empty = $("board-none");
  // CDT-904 AC2: an unread list paints its loading line and no band at all —
  // no group head and no "Nothing has run yet" row. The absence is speakable
  // only once a response has landed; a failed read names the failure.
  if (pageRead.runs !== READ_SERVED) {
    boardPick = "";
    empty.textContent = pageRead.runs === READ_FAILED ? READ_EMPTY.board : READ_WORDS.board;
    empty.hidden = false;
    renderRunsFoot(0);
    return;
  }
  // CDT-868 AC4 (amended by SPEC-064 ### CDT-904 AC8): the band set stays the
  // page's closed set, and a row the bands claim lands in one of them — but a
  // band with no visible row draws no head row, and the Active filter drops the
  // Done band entirely, so a grey bar answers no question.
  const groups = [];
  for (const [key, word, iconKey, groupTest] of RUNS_GROUPS) {
    if (key === "done" && boardFilter === "active") continue;
    const group = list.filter(groupTest);
    if (group.length) groups.push([word, iconKey, group]);
  }
  const shown = groups.reduce((n, g) => n + g[2].length, 0);
  const visible = [];
  if (shown) {
    // AC13: the columns are named above the first group, once per list.
    host.appendChild(boardColHead());
    for (const [word, iconKey, group] of groups) {
      host.appendChild(boardGroup(word, iconKey, group.length));
      for (const r of group) {
        host.appendChild(boardRow(r));
        visible.push(r);
      }
    }
  }
  // The det pane always answers a run (runs.html:24): the list's first row is
  // the pick until the operator chooses one. The pick is a row the tab draws,
  // so the pane never answers a run the Active filter left out.
  // The list has no persistent side panel (CDT-904 R5): the pick marks the
  // row the ↵ key opens, and a click opens the full-width detail overlay.
  if (!boardPick && visible.length) boardPick = visible[0].run_id;
  empty.textContent = BOARD_EMPTY;
  empty.hidden = shown > 0;
  markRunsSelection();
  renderRunsFoot(shown);
}

// renderRunsFoot paints the footer hint line under the list (SPEC-064 ###
// CDT-904 AC3, the runs-list.html mockup's last line): "N runs · click a row
// to open the run detail in place · ↵ opens the selected row · ⌘K runs a
// ticket", N the rows the page draws. A list with no rows hides the line —
// the empty message is the page's word then. The keys ride kbd tags.
function renderRunsFoot(n) {
  const foot = $("runs-foot");
  foot.replaceChildren();
  foot.hidden = n === 0;
  if (!n) return;
  foot.appendChild(el("span", "", `${n} run${n === 1 ? "" : "s"}`));
  foot.appendChild(el("span", "", " · click a row to open the run detail in place · "));
  foot.appendChild(el("kbd", "", "↵"));
  foot.appendChild(el("span", "", " opens the selected row · "));
  foot.appendChild(el("kbd", "", "⌘K"));
  foot.appendChild(el("span", "", " runs a ticket"));
}

// CDT-904 R5 (DRIVER-NOTE-904-R5-1): the Runs list has no persistent side
// panel and no drawer. The run detail overlay is the page's one detail
// surface, and the pick seam below opens it for every Runs surface.
// The answer a Runs pick gets (CDT-868 AC3, re-cut by CDT-904 R5): the run
// page overlay, on the list, the board, and the timeline alike.
const RUNS_PICK_PAGE = "run-page";

// markRunsPick is the page's one mark of the shared pick: the picked id, and
// every mode's rows told about it (AC3).
function markRunsPick(runID) {
  boardPick = runID;
  markRunsSelection();
}

// pickRunsRun is the Runs page's ONE pick seam (CDT-868 AC3; the overlay
// consumer of CDT-870 rides this call): the run becomes the page's one shared
// pick, then the full-width run detail overlay opens (SPEC-064 ### CDT-904
// AC7: a row click, a board card, and a timeline lane all open the one
// overlay — the page ships no drawer).
async function pickRunsRun(runID, answer) {
  markRunsPick(runID);
  await openDetail(runID);
}

// BOARD_ACT_LABELS is the surface's per-verb word (ruling T6): the Runs
// surfaces stop "the run", the decision cards keep their own word. No gate
// verb and no CHOICES label changes for it. The chat halt card shares the word
// (CDT-763-F4 ruling L9); the decision cards keep "Stop".
const BOARD_ACT_LABELS = { stop: "Stop run" };

// --- The Runs board mode (CDT-698-C5 as CDT-868 AC8) -------------------
// Board mode is the runs list read sideways: the SAME deduped row set, the
// SAME shared filter, and the SAME four bands — Needs you, Running, Suspended,
// Done — drawn as four columns of cards, one card per ticket. The card carries
// the ticket id, the host, the title, the state reading, and the one readable
// why line; a column the journal leaves empty stays on the board with its note,
// so no run disappears and no column is invented. Selecting a card is the
// page's one shared selection, the same one list and timeline mark.

// BOARD_BANDS is the runs page's four bands read as columns: the band's key,
// its word, and the state icon its head wears. The order is RUNS_GROUPS' own.
const BOARD_BANDS = RUNS_GROUPS.map(([key, word, iconKey]) => [key, word, iconKey]);

// The board's columns are a shape the staged lanes check, so the table is
// published where it is declared — an earlier read of the bare name is a
// temporal-dead-zone error that takes the whole page down with it.
window.BOARD_BANDS = BOARD_BANDS;

// BOARD_BAND_EMPTY words a column with no cards, so an empty band reads as a
// calm statement and never as a broken panel.
const BOARD_BAND_EMPTY = {
  "needs-you": "Nothing needs a decision from you.",
  running: "No session is live.",
  suspended: "No run is parked or waiting.",
  done: "No run has finished.",
};
const BOARD_BAND_EMPTY_FALLBACK = "No run is in this band.";

// boardColumnFor is the column one run rides: its shared band, the one
// membership rule every screen reads (CDT-788 R5, CDT-790 AC1, CDT-868 AC8).
// Every row the bands claim answers exactly one column.
function boardColumnFor(r) {
  return runGroupKey(r);
}

// boardBandRows is one column's card set: the page's one filtered row set kept
// to the runs whose band is this key.
function boardBandRows(rows, key) {
  return runsRows(rows).filter((r) => boardColumnFor(r) === key);
}

function boardBandEmpty(key) {
  return BOARD_BAND_EMPTY[key] || BOARD_BAND_EMPTY_FALLBACK;
}

// boardBandHead is the column's head (runs-board.html's h4): the band's icon,
// its word, and its live count.
function boardBandHead(key, word, iconKey, count) {
  const head = el("h4", "kanban-column-head");
  head.dataset.band = key;
  const icon = iconNode(STATE_ICON[iconKey]);
  if (icon) head.appendChild(icon);
  head.appendChild(el("span", "kanban-column-word", word));
  head.appendChild(el("span", "kanban-column-n", String(count)));
  return head;
}

// kanbanTitle is the card's subject line, empty where the subject would
// repeat the ticket line: the card then names the run once, on the ticket
// (CDT-763-C6 ruling F7, the C3 carry).
function kanbanTitle(r) {
  return runSubject(r);
}

// kanbanSubject is the card's one-line name for the pick's aria-label: the
// subject over the key it stands for (CDT-763-C3: "attempt 1" is never a
// title; CDT-763-F3 ruling T1: the key, not the slug).
function kanbanSubject(r) {
  return kanbanTitle(r) || runKey(r);
}

// kanbanMeta words the card's fact line (Kanban.html:40,48): the state's
// detail words, the halt's retry count, and the age last. CDT-763-F2 (T5.1/
// T20): the meta carrier for the spawn-slot wait is the after-reading —
// "After CDT-672" — with spawnSlotReading's sentence as the no-holder
// fallback (it never depicts on this dataset). The running card claims no
// progress number (ruling F3, CDT-715-C4 r4), and a fact the run does not
// carry is absent, never a placeholder (CDT-698-C2 AC3).
function kanbanMeta(r) {
  const group = runGroupKey(r);
  if (group === "done" || group === "needs-you" || group === "running") return boardCardStatus(r);
  const facts = [runStateKey(r) === "waiting"
    ? (slotAfterReading(r) || spawnSlotReading(r)) : stateForm(r, "kanban")];
  if (r.halt && r.halt.retry_budget > 0) {
    facts.push(`retry ${r.halt.retry_remaining} of ${r.halt.retry_budget}`);
  }
  // CDT-763-F1 (driver item Kanban): a fact the run does not carry leaves the
  // line — an age the journal never wrote printed a trailing "· —".
  if (r.last_heartbeat_ts) facts.push(fmtAgeShort(r.last_heartbeat_ts));
  return factLine(facts);
}

// kanbanWhy is the card's one readable why line (CDT-868 AC7/AC8): the page's
// plain-sentence reader, on one line. No transcript line and no tool line
// reaches it; the whole sentence rides the line's tooltip, and the sheet wraps
// the line, so the pane width never clips it.
function kanbanWhy(r) {
  return `Why it stopped: ${runsWhy(r)}`;
}

// kanbanCard is the artboard's card (runs-board.html): the ticket and the host
// on the top line, the subject below, the state icon over the run's own
// reading, and the why line under them. The card carries no verbs and no
// progress stripe; it is the page's shared pick, and its verbs live in the
// drawer the pick answers.
function kanbanCard(r) {
  const card = el("article", "kanban-card");
  conf(card, 'data-conf="kanban-card"');
  card.dataset.state = runStateKey(r);
  card.dataset.runPick = r.run_id;

  const top = el("div", "kanban-card-top");
  top.appendChild(el("span", "kanban-ticket", runKey(r)));
  // CDT-763-F1 (driver item Kanban): a run with no host wears no host chip —
  // the queued card's top line is the ticket alone, and the em-dash chip the
  // unclaimed run wore is retired on this surface (the D3 amendment).
  if (r.host) top.appendChild(el("span", "kanban-host", hostWord(r.host, "title")));
  card.appendChild(top);
  // F7: the title line rides only where it names something the ticket line
  // does not — a run titled as its ticket is named once.
  const title = kanbanTitle(r);
  const titleNode = el("p", "kanban-title", title);
  if (title) {
    titleNode.title = clip(boardSubjectFull(r), 240);
    card.appendChild(titleNode);
  }
  // The bot line (kanban.html): the state icon over the run's own reading.
  const meta = el("div", "kanban-meta");
  meta.appendChild(stateIconNode(r));
  const words = el("span", "kanban-meta-word", kanbanMeta(r));
  const stall = stalledBadgeLine(r);
  if (stall) words.title = stall;
  const idle = idleTurnBadgeLine(r);
  if (idle) words.title = words.title ? `${words.title} ${idle}` : idle;
  meta.appendChild(words);
  card.appendChild(meta);
  // The why line (CDT-868 AC7): one plain sentence, wrapped, whole in title.
  const why = el("p", "kanban-why", kanbanWhy(r));
  why.title = kanbanWhy(r);
  card.appendChild(why);
  // The card is the pick (runs-board.html): a plain click answers it in the
  // drawer; every other click keeps the browser's own run-page semantics.
  const pick = runLink("kanban-card-pick", r.run_id);
  pick.setAttribute("aria-label", inboxTitle(r));
  card.appendChild(pick);
  return card;
}

// kanbanColumn is one band: its head, its cards in the page's one order, and
// its note when the band is empty (the C4 rule: an empty column stays on the
// board and says so).
function kanbanColumn(key, word, iconKey, list) {
  const col = el("section", "kanban-column");
  col.dataset.band = key;
  conf(col, 'data-conf="kanban-column"');
  col.appendChild(boardBandHead(key, word, iconKey, list.length));
  if (!list.length) {
    col.appendChild(el("p", "kanban-empty", boardBandEmpty(key)));
    return col;
  }
  for (const r of list) col.appendChild(kanbanCard(r));
  return col;
}

// renderKanban draws the four shared bands as columns over the page's one
// filtered row set (CDT-868 AC8): every band draws its column, empty included,
// so the board never invents a column and never drops a run.
function renderKanban(rows) {
  const host = $("kanban-columns");
  host.replaceChildren();
  renderRunsFilters(rows);
  // CDT-904 AC2: the bands speak only over served rows. In flight the board
  // paints the loading line and no band; a failed read names the failure.
  if (pageRead.runs !== READ_SERVED) {
    host.appendChild(el("p", "empty", pageRead.runs === READ_FAILED
      ? READ_EMPTY.board : READ_WORDS.board));
    return;
  }
  for (const [key, word, iconKey] of BOARD_BANDS) {
    host.appendChild(kanbanColumn(key, word, iconKey, boardBandRows(rows, key)));
  }
  markRunsSelection();
}

// --- The Runs timeline mode (CDT-698-C6 as CDT-868 AC6) ---------------
// One lane per ticket on one shared time axis, and each lane is CUT INTO ITS
// LIFECYCLE PHASES: one segment per phase the run's own records name, placed
// on the same axis, the current phase's segment open to now, and a halt or a
// park drawn as a dashed segment at its journal instant. The geometry is pure
// CSS on percentages of the one shared window: no canvas, no library. The axis
// labels are the page's own clock words, never a raw ISO row (the C2 rule).
//
// The lane set is the runs page's ONE row set — one row per ticket, the shared
// filter, the shared order, the shared pick (CDT-868 AC6). The view owns no
// window of its own: a time window would draw lanes the list does not show.

// The journal rows a lane ends on: the run's state stopped advancing at one
// of these — a halt, a finish, a failure. A live run's lane reaches now
// instead (the board's own working set).
const TIMELINE_END_KINDS = ["run_halted", "run_completed", "run_failed"];

// The dashed marks (AC6): the run's own halt, park, resume, and recovery-ladder
// rows. Their words are the page's readings, never a reason code (the C2 rule).
const TIMELINE_MARK_KINDS = ["run_halted", "run_suspended", "run_resumed", "repair"];
const TIMELINE_MARK_WORDS = {
  run_halted: "Halted", run_suspended: "Suspended", run_resumed: "Resumed",
  repair: "Repair",
};

// The recovery-ladder words (SPEC-044 ### CDT-860 AC1). A `repair` row whose
// target opens with the ladder prefix is one ladder step, and its observation
// names the ladder and the step; the lane words each one in these operator words.
// A repair row outside the table — a reconciler repair, the CDT-859 idle_turn
// finding — keeps the page's plain "Repair" word, and a ladder step the page has
// no word for is the plain word too: the lane invents no reading.
const TIMELINE_RECOVERY_PREFIX = "recovery:";
const TIMELINE_QUESTION_STEP = "question";
const TIMELINE_QUESTION_WORD = "Asked the operator";
const TIMELINE_RECOVERY_WORDS = {
  "idle_turn:nudge": "Nudge",
  "idle_turn:second_nudge": "Second nudge",
  "lease_lost:halt": "Runner stopped",
  "lease_lost:retry": "Runner restarted",
  "handshake_failed:retry": "Handshake retried",
  "model_outage:waiting_model": "Waiting for model",
  "model_outage:resumed": "Model answered",
  "turn_error:resume_correction": "Resume sent",
};

// The post-release episode words (SPEC-063 ### CDT-861 AC8). A `repair` row whose
// target opens with the episode prefix is one step of a release episode, and its
// target names the step; the lane words each one in these operator words. The
// closed step set is chief/releasewatch.go's ReleaseSteps, in the same order, and
// the web_test pin pairs the two. A step the page has no word for keeps the
// page's plain "Repair" word: the lane invents no reading.
const TIMELINE_RELEASE_PREFIX = "postrelease:";
const TIMELINE_RELEASE_WORDS = {
  "postrelease:episode": "Release watched",
  "postrelease:ci": "Release CI",
  "postrelease:rerun": "CI run rerun",
  "postrelease:classify": "CI failure read",
  "postrelease:hygiene": "Release hygiene",
  "postrelease:plugin": "Plugin updated",
  "postrelease:deploy": "Chiefd deploy",
  "postrelease:version_check": "Release version verified",
  "postrelease:resume": "Suspended runs resumed",
  "postrelease:liveness": "Resumed run checked",
  "postrelease:question": TIMELINE_QUESTION_WORD,
  "postrelease:clear": "Release episode clear",
  "postrelease:supersede": "Superseded by a newer release",
  "postrelease:waiting_release": "Waiting for the release push",
};

// The episode row's words (SPEC-063 ### CDT-861 AC8): the Chief prints the
// release the episode watches, the tickets it shipped, every step it walked, and
// the question that stands. The step words are the timeline table's readings —
// one table, one word per step — and an episode the record carries nothing for
// prints no fact row (pair's law, CDT-763-C10 R5).
const RELEASE_FACT_RELEASE = "Release";
const RELEASE_FACT_TICKETS = "Release tickets";
const RELEASE_FACT_STEPS = "Release steps";
const RELEASE_FACT_QUESTION = "Open question";

// The watch-report line's words (SPEC-063 ### CDT-906 AC2): the footer's label
// and its two honest fallbacks. The page names the pass it read and the reason
// the record carried; it invents no release and no reason.
const RELEASE_WATCH_WORD = "Release watch";
const RELEASE_WATCH_NO_PASS = "No watch pass has run yet";
const RELEASE_WATCH_NO_REASON = "The pass named no reason";

// isReleaseEpisode is the episode row: a run row the record serves with a
// release episode (chief/boardcache.go's fold of the `postrelease:` rows).
function isReleaseEpisode(r) {
  return !!r && !!r.release && typeof r.release.version === "string"
    && r.release.version !== "";
}

// releaseStepWord words one episode step in the page's operator word: the
// timeline table's entry for it, and the step token where the page has no word
// (the timeline's fail-open rule — the page names the step, it guesses nothing).
function releaseStepWord(step) {
  return TIMELINE_RELEASE_WORDS[`${TIMELINE_RELEASE_PREFIX}${step}`] || step || "";
}

// The deploy step's outcome words (SPEC-063 ### CDT-908 AC6). Every deploy
// outcome chiefd journals (chief/releasewatch.go's DeployOutcomes — the closed
// set the web_test pin pairs with this table) rides the closed `deploy` step and
// the closed `repair` kind; the page words each one in plain operator language.
// An outcome the table has no word for keeps its own token: the page names it, it
// guesses nothing.
const RELEASE_DEPLOY_STEP = "deploy";
const RELEASE_DEPLOY_OUTCOME_WORDS = {
  "tools": "Deploy tools resolved",
  "checkout": "Checkout at the release commit",
  "fast-forwarded": "Checkout fast-forwarded",
  "suspend-intent": "Run next in the suspend set",
  "suspended": "Run suspended for the deploy",
  "refused": "Deploy verb refused",
  "intent": "Deploy intended",
  "spawned": "Deploy child started",
  "failed": "Deploy child refused to start",
  "external": "Release deployed outside the watch",
  "waiting_version": "Waiting for the served version",
  "exit": "Deploy child exit recorded",
  "blocked": "Deploy blocked",
  "unblocked": "Deploy question cleared",
};

// releaseOutcomeWord words one episode step's outcome: the deploy step's outcomes
// get the table's plain words, every other step prints its own answer token.
function releaseOutcomeWord(step, outcome) {
  if (step !== RELEASE_DEPLOY_STEP) return outcome;
  return RELEASE_DEPLOY_OUTCOME_WORDS[outcome] || outcome;
}

// releaseStepsReading words every step the episode walked, in journal order:
// "Release watched · Release CI: green · Release hygiene". A step that answered
// names its own answer beside its word; a step with no answer words alone.
function releaseStepsReading(steps) {
  return (steps || []).map((s) => {
    const word = releaseStepWord(s && s.step);
    if (!word) return "";
    return s.outcome
      ? `${word}: ${releaseOutcomeWord(s.step, s.outcome)}`
      : word;
  }).filter(Boolean).join(" · ");
}

// releaseEpisodeMeta is the episode row's grey word: the release it watches and
// its newest word — the standing question, the newer release that superseded it,
// and otherwise the newest step it walked.
function releaseEpisodeMeta(ep) {
  if (!ep || !ep.version) return "";
  if (ep.superseded) return `${ep.version} — ${releaseStepWord("supersede")}`;
  if (ep.operator_question) {
    return `${ep.version} — ${TIMELINE_QUESTION_WORD}`;
  }
  const steps = ep.steps || [];
  const newest = steps.length ? steps[steps.length - 1] : null;
  const word = newest ? releaseStepWord(newest.step) : "";
  return word ? `${ep.version} — ${word}` : ep.version;
}

// releaseFacts draws the episode's facts on the run's fact strip: the release,
// its tickets, its steps, and the open question.
function releaseFacts(facts, d) {
  const ep = d.release;
  if (!isReleaseEpisode(d)) return;
  pair(facts, RELEASE_FACT_RELEASE, ep.version);
  pair(facts, RELEASE_FACT_TICKETS, (ep.tickets || []).join(", "));
  pair(facts, RELEASE_FACT_STEPS, releaseStepsReading(ep.steps));
  pair(facts, RELEASE_FACT_QUESTION, ep.operator_question || "");
}

// releaseWhy words the episode row's "Why it halted" line in one plain
// sentence: the standing question's own sentence, the newer release that
// superseded the episode, and otherwise the release the Chief is watching.
function releaseWhy(ep) {
  if (!ep || !ep.version) return "";
  if (ep.operator_question) return `Release ${ep.version}: ${ep.operator_question}`;
  if (ep.superseded) {
    return `Release ${ep.version} is superseded by a newer release on origin/master.`;
  }
  return `Release ${ep.version}: the Chief watches its own release — `
    + `${releaseEpisodeMeta(ep)}.`;
}

// timelineTargetUnder is the shared shape of both step-word tables: one repair
// row's target, read only when it opens with the family's prefix. A target
// outside the family is the empty string, so the lane words the row with the
// journal's plain word and invents no reading.
function timelineTargetUnder(payload, prefix) {
  const target = payload && typeof payload.target === "string" ? payload.target : "";
  return target.startsWith(prefix) ? target : "";
}

// timelineReleaseWord is the word of one post-release episode step row, and the
// empty string for a row that names no episode step.
function timelineReleaseWord(payload) {
  const target = timelineTargetUnder(payload, TIMELINE_RELEASE_PREFIX);
  return target ? (TIMELINE_RELEASE_WORDS[target] || "") : "";
}

// timelineRecoveryObservation decodes one repair row's observation, the record's
// own JSON text. Unreadable text is no observation: the lane words the row
// "Repair" and guesses no ladder.
function timelineRecoveryObservation(raw) {
  if (typeof raw !== "string" || raw === "") return null;
  try {
    const obs = JSON.parse(raw);
    return obs && typeof obs === "object" ? obs : null;
  } catch (err) {
    return null;
  }
}

// timelineRecoveryWord is the ladder/step word of one ladder step row, and the
// empty string for a row that names no ladder step.
function timelineRecoveryWord(payload) {
  if (!timelineTargetUnder(payload, TIMELINE_RECOVERY_PREFIX)) return "";
  const obs = timelineRecoveryObservation(payload.observation);
  if (!obs || typeof obs.ladder !== "string" || typeof obs.step !== "string") return "";
  if (obs.step === TIMELINE_QUESTION_STEP) return TIMELINE_QUESTION_WORD;
  return TIMELINE_RECOVERY_WORDS[`${obs.ladder}:${obs.step}`] || "";
}

// timelineMarkWord is one row's mark word: the kind's own word, and for a
// ladder step row the ladder/step word the record names, and for a post-release
// episode step row the episode's word.
function timelineMarkWord(ev) {
  const kind = ev && typeof ev.kind === "string" ? ev.kind : "";
  if (kind === "repair") {
    return timelineRecoveryWord(ev.payload) || timelineReleaseWord(ev.payload) ||
      TIMELINE_MARK_WORDS.repair;
  }
  return TIMELINE_MARK_WORDS[kind] || "Mark";
}

// The quiet notes a lane carries while it has no bar: rows still on their way,
// rows the API could not serve, and a run the journal has not started.
const TIMELINE_UNREADABLE = "The run history is unreadable.";
const TIMELINE_NOT_STARTED = "The run has not started yet.";

// TIMELINE_LADDER_WORDS spells the phase ladder chiefd serves in `phase`
// (chief/board.go's currentPhase, SPEC-044 ### CDT-816) in the words the
// operator's phase bar reads (STAGE_WORDS). A word outside the ladder is the
// record's own word and is printed as it stands.
const TIMELINE_LADDER_WORDS = {
  claim: STAGE_WORDS[0], plan: STAGE_WORDS[1], implement: STAGE_WORDS[2],
  review: STAGE_WORDS[3], qa: STAGE_WORDS[4], ship: STAGE_WORDS[5],
  wrap: "Wrap",
};

// timelinePhaseWord names the phase one record carries: the record's own phase
// word (the ladder word spelled out, or the stage word the fixture records),
// and the numeric stage's word where a row names only the number. A served run
// row carries its current phase at the TOP level (chief.RunStatus.Phase,
// SPEC-044 ### CDT-816 — a live run_progress payload carries no phase at all),
// a journal record carries it in its payload; both shapes are read, and a row
// that names neither carries no phase, so the lane invents none (AC6).
function timelinePhaseWord(record) {
  if (!record) return "";
  const lower = (word) => word.trim().toLowerCase();
  for (const raw of [record.phase, record.payload && record.payload.phase]) {
    const word = typeof raw === "string" ? raw.trim() : "";
    if (word) return lower(TIMELINE_LADDER_WORDS[word] || word);
  }
  for (const stage of [record.stage, record.payload && record.payload.stage]) {
    if (Number.isInteger(stage) && stage >= 0 && stage < STAGE_WORDS.length) {
      return lower(STAGE_WORDS[stage]);
    }
  }
  return "";
}

// timelinePhases cuts one lane into its phase segments (AC6). The records are
// the run's own: the journal rows that name a phase, and the phase the board
// serves on the run row (the live currentPhase word), which is the run's
// CURRENT phase and so opens to the lane's end. A run with no phase record
// keeps one neutral bar and guesses no stages; a retried attempt shows only
// its own records, because its lane reads only its own journal.
function timelinePhases(r, evs, span, now) {
  const records = [];
  for (const ev of evs) {
    const word = timelinePhaseWord(ev);
    const at = Date.parse(ev.ts);
    if (word && !Number.isNaN(at)) records.push({ at, word });
  }
  records.sort((a, b) => a.at - b.at);
  const served = phaseOrState(r, () => timelinePhaseWord(r));
  if (served === null) {
    return [{ word: "", start: span.start, end: span.end,
      current: true, open: WORKING_STATES.includes(runStateKey(r)) }];
  }
  if (!records.length) {
    return [{ word: served, start: span.start, end: span.end,
      current: true, open: WORKING_STATES.includes(runStateKey(r)) }];
  }
  if (served) {
    const at = records.length ? records[records.length - 1].at : span.start;
    if (!records.length || records[records.length - 1].word !== served) {
      records.push({ at, word: served, current: true });
    } else {
      records[records.length - 1].current = true;
    }
  }
  const out = [];
  for (let i = 0; i < records.length; i++) {
    const rec = records[i];
    if (out.length && out[out.length - 1].word === rec.word) {
      out[out.length - 1].end = i + 1 < records.length
        ? records[i + 1].at : span.end;
      out[out.length - 1].current = out[out.length - 1].current || !!rec.current;
      continue;
    }
    out.push({
      word: rec.word,
      start: Math.max(rec.at, span.start),
      end: i + 1 < records.length ? records[i + 1].at : span.end,
      current: !!rec.current,
    });
  }
  const clipped = [];
  for (const seg of out) {
    const start = Math.max(seg.start, span.start);
    const end = Math.min(seg.end, span.end);
    if (end < start || (end === start && !seg.current)) continue;
    clipped.push({ ...seg, start, end });
  }
  if (!clipped.length) return [];
  // The lane's last segment is the run's open end: a live run's current phase
  // reaches now, and a finished run's reaches the row that ended it.
  const last = clipped[clipped.length - 1];
  last.end = Math.max(last.end, last.start);
  last.open = WORKING_STATES.includes(runStateKey(r));
  return clipped;
}

// timelineMarks reads a lane's dashed marks off its own rows: the halts, the
// parks, and the recovery-ladder steps, at their instants.
function timelineMarks(evs, span) {
  const out = [];
  for (const ev of evs) {
    if (!TIMELINE_MARK_KINDS.includes(ev.kind)) continue;
    const at = Date.parse(ev.ts);
    if (Number.isNaN(at) || at < span.start || at > span.end) continue;
    out.push({ at, word: timelineMarkWord(ev), kind: ev.kind });
  }
  return out;
}

// The axis uses round-hour instants, positioned by their real time in the
// window. Long windows use fewer, day-aware ticks rather than crowded hours.
const TIMELINE_TICKS = 6;
function timelineTicks(win) {
  const span = win.end - win.start;
  const hour = 3600000;
  if (timelineOutcomeMode()) {
    const step = span > 86400000
      ? Math.max(86400000, Math.ceil(span / (TIMELINE_TICKS * hour)) * hour)
      : 3 * hour;
    const out = [];
    const add = (at) => {
      if (at < win.start || at > win.end || out.some((tick) => tick.at === at)) return;
      out.push({ at, pct: timelinePct(at, win), withDay: span > 86400000 });
    };
    add(win.start);
    for (let at = win.start + step; at < win.end; at += step) add(at);
    add(win.end);
    return out.sort((a, b) => a.at - b.at);
  }
  const step = span > 86400000
    ? Math.max(86400000, Math.ceil(span / (TIMELINE_TICKS * hour)) * hour)
    : 3 * hour;
  const first = new Date(win.start);
  first.setMinutes(0, 0, 0);
  if (step >= 86400000) {
    first.setHours(0, 0, 0, 0);
    if (first.getTime() < win.start) first.setDate(first.getDate() + 1);
  } else {
    const remainder = ((first.getHours() % 3) + 3) % 3;
    first.setHours(first.getHours() + ((3 - remainder) % 3));
    if (first.getTime() < win.start) first.setHours(first.getHours() + 3);
  }
  const out = [];
  for (let at = first.getTime(); at <= win.end; at += step) {
    out.push({ at, pct: timelinePct(at, win), withDay: span > 86400000 });
  }
  return out;
}
const TIMELINE_WINDOW_CHOICES = ["24h", "7d", "30d", "all"];
let timelineWindowChoice = "24h";

function timelineWindowControlNode() {
  const select = el("select", "b g timeline-window");
  select.setAttribute("data-timeline-window", "");
  select.setAttribute("aria-label", "Timeline window");
  const labels = { "24h": "24 h", "7d": "7 d", "30d": "30 d", all: "All" };
  for (const choice of TIMELINE_WINDOW_CHOICES) {
    const option = el("option", "", labels[choice]);
    option.value = choice;
    select.appendChild(option);
  }
  select.value = timelineWindowChoice;
  select.title = "Timeline window ending at the page clock";
  return select;
}

function ensureTimelineWindowControl(head) {
  if (!head || head.querySelector("[data-timeline-window]")) return;
  const modes = head.querySelector(".modes, [data-runs-modes]");
  const control = timelineWindowControlNode();
  if (modes) modes.insertAdjacentElement("afterend", control);
  else head.insertBefore(control, head.querySelector(".sp") || head.querySelector(".acts"));
}

function setTimelineWindow(choice) {
  if (!TIMELINE_WINDOW_CHOICES.includes(choice)) return;
  timelineWindowChoice = choice;
  for (const control of document.querySelectorAll("[data-timeline-window]")) control.value = choice;
  if (document.body.dataset.view === "runs" && runsMode === "timeline") {
    renderTimeline(runs);
    scheduleMockupRender();
  }
}

document.addEventListener("change", (ev) => {
  const control = ev.target && ev.target.closest("[data-timeline-window]");
  if (control) setTimelineWindow(control.value);
});
const MONTH_WORDS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun",
  "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const DAY_WORDS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

// timelineMoment words one instant for the axis, a segment's start, and a
// mark's instant: a clock time, with the day beside it when the window spans
// more than one day. It composes the words from the date's own parts, so no
// cell prints the journal's raw ISO row.
function timelineMoment(ms, withDay) {
  const d = new Date(ms);
  if (Number.isNaN(d.getTime())) return "";
  const clock = `${String(d.getHours()).padStart(2, "0")}:` +
    `${String(d.getMinutes()).padStart(2, "0")}`;
  return withDay ? `${MONTH_WORDS[d.getMonth()]} ${d.getDate()} · ${clock}` : clock;
}

// timelineDateWords words the head's day (CDT-763-C7 ruling G5): the weekday,
// the day, and the month — the board's "Wed 25 Nov" shape (Timeline.html:25).
// It composes the words from the date's own parts, the same rule
// timelineMoment follows.
function timelineDateWords(ms) {
  const d = new Date(ms);
  if (Number.isNaN(d.getTime())) return "";
  return `${DAY_WORDS[d.getDay()]} ${d.getDate()} ${MONTH_WORDS[d.getMonth()]}`;
}

// timelineEvts keeps each run's fetched journal rows — the timeline's one
// source, the same /v1 verb the run detail reads. A fetch that failed stores
// null, so the lane names it instead of guessing.
let timelineEvts = new Map();
let timelineRequestKey = "";
let timelineLoading = false;

// timelineStartEnd reads one run's span off its journal rows: the first row
// is the lane's start; the end is the run's last end-kind row — or now while
// the run is live (AC1).
function timelineStartEnd(r, evs, now) {
  const stamps = [];
  for (const ev of evs) stamps.push(ev.ts);
  for (const step of Array.isArray(r.lifecycle) ? r.lifecycle : []) stamps.push(step && step.ts);
  for (const ts of [r.last_heartbeat_ts, r.last_output_ts, r.shipped_ts,
    r.created_at, r.started_at, r.ended_at, r.halt && r.halt.ts]) stamps.push(ts);
  for (const step of releaseWatchSteps(r)) stamps.push(step && step.ts);
  if (typeof progressTS !== "undefined") stamps.push(progressTS.get(r.run_id) || "");
  let start = 0;
  let last = 0;
  for (const ts of stamps) {
    const t = Date.parse(ts);
    if (Number.isNaN(t)) continue;
    if (!start || t < start) start = t;
    if (t > last) last = t;
  }
  const state = runStateKey(r);
  const open = WORKING_STATES.includes(runStateKey(r)) || waitsOnOperator(r)
    || state === "suspended" || state === "new" || state === "waiting"
    || state === "queued";
  const end = open ? now : last;
  return { start, end, open };
}

// Clip a run to the chosen window. Completely old or future runs become an
// edge indicator instead of stretching the axis or painting outside a track.
function timelineVisibleSpan(r, evs, win, now) {
  const full = timelineStartEnd(r, evs, now);
  if (!full.start) return null;
  const fullEnd = full.end || full.start;
  if (fullEnd < win.start) {
    return { start: win.start, end: win.start, fullStart: full.start,
      fullEnd, open: full.open, outside: "before" };
  }
  if (full.start > win.end) {
    return { start: win.end, end: win.end, fullStart: full.start,
      fullEnd, open: full.open, outside: "after" };
  }
  return { start: Math.max(full.start, win.start),
    end: Math.min(fullEnd, win.end), fullStart: full.start,
    fullEnd, open: full.open, outside: "" };
}

// The default and bounded choices end at the page clock. Only All reads the
// global event span; one long-lived run cannot widen the default window.
function timelineWindow(spans, now, choice) {
  if (timelineOutcomeMode()) {
    return timelineAlignedWindow(spans, now, choice);
  }
  const selected = TIMELINE_WINDOW_CHOICES.includes(choice) ? choice : timelineWindowChoice;
  if (selected !== "all") {
    const days = selected === "7d" ? 7 : selected === "30d" ? 30 : 1;
    return { start: now - days * 86400000, end: now };
  }
  let start = now;
  let end = now;
  for (const { start: s, end: e } of spans) {
    if (s && s < start) start = s;
    if (e > end) end = e;
  }
  return { start, end: Math.max(end, now) };
}

// Static mockups keep their reference phase segments. Every live render uses
// one outcome bar per run until CDT-953 supplies the phase contract.
function timelineOutcomeMode() {
  return !(window.__conf && window.__conf.fixture && !window.__conf.live);
}

function timelineAlignedWindow(spans, now, choice) {
  const hour = 3600000;
  const day = 86400000;
  const selected = TIMELINE_WINDOW_CHOICES.includes(choice) ? choice : timelineWindowChoice;
  if (selected !== "all") {
    const days = selected === "7d" ? 7 : selected === "30d" ? 30 : 1;
    // End on the first hour after now, including when now is exactly on an
    // hour. The exact-duration window then keeps an open bar inside the grid.
    const end = (Math.floor(now / hour) + 1) * hour;
    return { start: end - days * day, end };
  }
  let start = now;
  let end = now;
  for (const span of spans) {
    if (span.start && span.start < start) start = span.start;
    if (span.end > end) end = span.end;
  }
  const alignedStart = Math.floor(start / hour) * hour;
  const alignedEnd = Math.floor(Math.max(end, now) / hour) * hour + hour;
  return { start: alignedStart, end: Math.max(alignedEnd, alignedStart + hour) };
}

function timelineOverlapsWindow(r, evs, win, now) {
  const span = timelineVisibleSpan(r, evs, win, now);
  return !!span && !span.outside;
}

function timelineOutcome(r) {
  const key = runStateKey(r);
  if (WORKING_STATES.includes(key) || key === "running" || key === "claimed") {
    return "Running";
  }
  if (isReleaseEpisode(r)) return canonicalStateWord(r);
  const version = r.shipped_version || shippedVersionFor(r);
  if (version && (isShippedHalt(r) || isShippedStop(r))) return `Shipped ${version}`;
  if (isStoppedByYou(r)) return "Stopped";
  if (key === "completed") return version ? `Shipped ${version}` : "Completed";
  if (key === "failed") return "Failed";
  if (key === "suspended" || key === "new" || key === "waiting" || key === "queued") {
    return "Suspended";
  }
  return canonicalStateWord(r);
}

function timelinePaintOutcomeBar(track, r, bar, span) {
  const outcome = timelineOutcome(r);
  const node = el("u", "", "");
  node.dataset.outcome = outcome;
  node.title = outcome;
  let left = bar.left;
  let width = bar.width;
  if (width <= 0) {
    width = 0.75;
    left = span && span.open ? Math.max(0, bar.left + bar.width - width)
      : Math.min(left, 100 - width);
  }
  node.style.left = left + "%";
  node.style.width = width + "%";
  node.style.right = "auto";
  node.setAttribute("aria-label", outcome);
  track.appendChild(node);
  const label = el("span", "timeline-outcome", outcome);
  label.dataset.barStart = String(left);
  label.dataset.barEnd = String(left + width);
  track.appendChild(label);
}

function timelinePlaceOutcomeLabels(root) {
  for (const label of Array.from(root.querySelectorAll(".timeline-outcome"))) {
    const track = label.parentNode;
    const width = track && track.clientWidth;
    if (!width) continue;
    const labelWidth = label.scrollWidth || label.getBoundingClientRect().width;
    const end = Math.max(0, Math.min(100, Number(label.dataset.barEnd) || 0)) / 100 * width;
    const start = Math.max(0, Math.min(100, Number(label.dataset.barStart) || 0)) / 100 * width;
    let left = end + 4;
    if (left + labelWidth > width) {
      left = start - 4 - labelWidth;
      if (left < 0) left = end - labelWidth;
    }
    left = Math.max(0, Math.min(Math.max(0, width - labelWidth), left));
    label.style.left = left + "px";
    label.style.right = "auto";
    label.style.transform = "none";
    if (labelWidth > width) {
      label.style.maxWidth = width + "px";
      label.style.overflow = "hidden";
      label.style.textOverflow = "ellipsis";
    }
  }
}

// timelinePct places one instant on the shared window as a percentage.
function timelinePct(ms, win) {
  const span = win.end - win.start;
  if (!Number.isFinite(ms) || span <= 0) return 0;
  return Math.min(100, Math.max(0, ((ms - win.start) / span) * 100));
}

// TIMELINE_BAR_MIN is the narrowest lane the view draws, in track percents: a
// lane keeps its floor, because a lane that leaves the track is a broken plot.
// A phase has no floor (TIMELINE_SEG_MIN is the width of one degenerate lane
// whose window spans no time at all): a phase box is its own span, and a phase
// the plot has no room for paints no box rather than crossing its neighbour.
const TIMELINE_BAR_MIN = 1.5;
const TIMELINE_BAR_OUTCOME_MIN = 3.5;
const TIMELINE_SEG_MIN = 2;

// timelineBar is one run's lane geometry (AC1): percentages of the shared
// window, from the run's own journal rows. A run whose rows name no span
// yet draws no lane.
//
// Ruling T7: the lane never leaves the track. The left clamps into 0..100 and
// the width into the room the left leaves; the floor keeps a lane a lane, so
// the left is the clamped one when a run starts inside the last lane's width.
function timelineBar(r, evs, win, now, visibleSpan) {
  const span = visibleSpan || timelineStartEnd(r, evs, now);
  if (!span || !span.start) return null;
  const floor = timelineOutcomeMode() ? TIMELINE_BAR_OUTCOME_MIN : TIMELINE_BAR_MIN;
  if (span.open && timelineOutcomeMode()) {
    const end = timelinePct(span.end, win);
    const start = timelinePct(span.start, win);
    const left = Math.max(0, Math.min(start, end - floor));
    const width = Math.max(0, Math.min(100 - left, Math.max(floor, end - left)));
    return { left, width, outside: span.outside || "" };
  }
  const left = Math.min(100 - floor, timelinePct(span.start, win));
  const width = Math.min(100 - left,
    Math.max(floor, timelinePct(span.end, win) - left));
  return { left, width, outside: span.outside || "" };
}

// timelineSegPct places one phase inside its lane: percentages of the lane's
// own span. A box is the phase's own span, clamped into the lane; width 0 says
// the plot has no room for the phase and it paints nothing.
function timelineSegPct(seg, span) {
  const total = span.end - span.start;
  if (total <= 0) return { left: 0, width: TIMELINE_SEG_MIN };
  const at = (ms) => ((Math.min(span.end, Math.max(span.start, ms))
    - span.start) / total) * 100;
  // A box is its own phase: it starts on the phase's start and ends on the
  // phase's end, clipped to the plot. The floor a short phase would want is
  // room bought from a neighbour, and a box that buys it crosses the phase
  // beside it — the geometry law (CDT-763-C12 R3) is that no painted box
  // crosses a sibling, so a phase with no room paints no box and its word
  // rides the strip's tooltip (the clip pass retires the word the same way).
  // The open phase runs to the plot's edge, so it needs no floor at all.
  const start = at(seg.start);
  if (seg.open) return { left: Math.min(100, start), width: Math.max(0, 100 - Math.min(100, start)) };
  return { left: start, width: Math.max(0, Math.min(100 - start, at(seg.end) - start)) };
}

// timelinePhaseWords is a segment's tooltip (AC6): the phase, its start, and
// its duration — the three facts the segment carries.
function timelineSegTitle(seg) {
  const parts = [seg.word, `from ${timelineMoment(seg.start, true)}`];
  if (seg.open) parts.push("running now");
  else parts.push(`${stallDurationWords(Math.max(0, Math.round((seg.end - seg.start) / 1000)))} long`);
  return parts.join(" · ");
}

// timelineLane is the artboard's lane (runs-timeline.html): the 46 px row —
// the state icon, the id, and the title on the label column, and the lane on
// the track. The lane is the run's span; inside it sits one segment per
// lifecycle phase (AC6), the dashed marks, and the run's own reading as the
// lane's word. The whole lane is the page's shared pick.
function timelineLane(r, evs, win, now) {
  const lane = runLink("timeline-lane", r.run_id);
  lane.dataset.runPick = r.run_id;

  const run = el("span", "timeline-run");
  run.appendChild(stateIconNode(r));
  // The artboard's label (timeline.html): the t2 id at its own 64 px cell,
  // the title clipping on the row's own line. The id prints once.
  const ticket = el("span", "timeline-ticket", runKey(r));
  ticket.title = runKey(r);
  ticket.style.cssText = "width:62px;flex:none;overflow:hidden;text-overflow:ellipsis;white-space:nowrap";
  if (timelineOutcomeMode()) {
    const keyLength = runKey(r).length;
    const keyWidth = keyLength <= 10 ? 64 : keyLength <= 12 ? 88 : 120;
    ticket.style.setProperty("width", `${keyWidth}px`, "important");
    ticket.style.overflow = "visible";
    ticket.style.textOverflow = "clip";
  }
  run.appendChild(ticket);
  run.appendChild(el("span", "timeline-subject", runSubjectLine(r)));
  lane.appendChild(run);

  const track = el("span", "timeline-track");
  const span = timelineVisibleSpan(r, evs, win, now);
  const bar = timelineBar(r, evs, win, now, span);
  if (!bar) {
    lane.appendChild(track);
    return lane;
  }
  const strip = el("span", "timeline-strip");
  conf(strip, 'data-conf="timeline-bar"');
  strip.dataset.state = runStateKey(r);
  strip.style.left = bar.left + "%";
  strip.style.width = bar.width + "%";
  if (span.outside) {
    lane.appendChild(track);
    return lane;
  }
  if (timelineOutcomeMode()) {
    timelinePaintOutcomeBar(track, r, bar, span);
    lane.appendChild(track);
    return lane;
  }
  const segs = timelinePhases(r, evs, span, now);
  // AC6: with phase records the lane is cut into its phases, and it is never
  // one state-only bar — the state word rides the lane's bar only where the
  // journal has no phases to cut. Each phase is one box on the strip, cut
  // apart by the app's face, and a box never crosses its neighbour.
  const laid = [];
  for (const seg of segs) {
    const at = timelineSegPct(seg, span);
    // A phase the plot has no room for paints no box: its boundary is the
    // neighbour's edge, and its word is the strip's tooltip.
    if (at.width <= 0) continue;
    const node = el("span", "timeline-seg", seg.word);
    node.dataset.phase = seg.word;
    if (seg.current) node.classList.add("cur");
    if (seg.open) node.classList.add("open");
    node.style.left = at.left + "%";
    // The open phase runs to now, so it is anchored on the box's own right
    // edge: rounding a 100 % width off the percentage can paint past the
    // plot's edge, and a right anchor lands it on the track exactly.
    if (seg.open) {
      node.style.right = "0";
    } else {
      node.style.width = at.width + "%";
      node.style.right = "auto";
    }
    node.title = timelineSegTitle(seg);
    strip.appendChild(node);
    laid.push({ seg, node });
  }
  // A halt, park, or resume is one dashed rule INSIDE the phase it ends: a mark
  // is a boundary of its own phase, so it rides inside that phase's box — the
  // geometry lane's law is that no painted box crosses a sibling's, and CDT-868
  // AC6 keeps the marker. Anchoring on the near edge keeps the 1 px rule of the
  // box inside the phase at every phase width.
  for (const mark of timelineMarks(evs, span)) {
    const home = laid.find((h) => mark.at >= h.seg.start && mark.at <= h.seg.end)
      || laid[laid.length - 1];
    if (!home) continue;
    const spanMs = home.seg.end - home.seg.start;
    const frac = spanMs > 0 ? (mark.at - home.seg.start) / spanMs : 0;
    const node = el("span", "timeline-seg timeline-mark", mark.word);
    node.dataset.mark = mark.kind;
    node.style.width = "0";
    node.style.padding = "0";
    node.style.background = "transparent";
    node.style.borderWidth = "0";
    node.style.borderStyle = "dashed";
    if (frac <= 0.5) node.style.borderLeftWidth = "1px";
    else node.style.borderRightWidth = "1px";
    if (frac <= 0.5) node.style.left = (frac * 100) + "%";
    else node.style.right = ((1 - frac) * 100) + "%";
    node.title = `${mark.word} · ${timelineMoment(mark.at, true)}`;
    home.node.appendChild(node);
  }
  if (!laid.length) {
    const label = el("span", "timeline-bar", stateForm(r, "triage"));
    label.title = stateForm(r, "triage");
    strip.appendChild(label);
  }
  track.appendChild(strip);
  lane.appendChild(track);
  return lane;
}

// Paint a label only when its measured word and its text rectangles fit the
// segment and do not collide with another label in the same track.
function timelineTextNodes(node) {
  return Array.from(node.childNodes || []).filter((n) => n.nodeType === 3);
}

function timelineRememberText(node) {
  if (node.__timelineTextNodes) return;
  node.__timelineTextNodes = timelineTextNodes(node)
    .map((n) => ({ node: n, value: n.nodeValue || "" }));
}

function timelineRestoreText(node, show) {
  for (const entry of node.__timelineTextNodes || []) {
    entry.node.nodeValue = show ? entry.value : "";
  }
}

function timelineDirectText(node) {
  return timelineTextNodes(node).map((n) => n.nodeValue || "").join("");
}

function timelineTextWidth(node, word) {
  const style = getComputedStyle(node);
  const canvas = document.createElement("canvas").getContext("2d");
  if (!canvas) return word.length * 7;
  canvas.font = style.font || `${style.fontStyle} ${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
  return canvas.measureText(word).width;
}

function timelineTextRects(node) {
  const range = document.createRange();
  const out = [];
  for (const child of timelineTextNodes(node)) {
    if (!(child.nodeValue || "").trim()) continue;
    range.selectNodeContents(child);
    out.push(...Array.from(range.getClientRects()).filter((r) => r.width > 0 && r.height > 0));
  }
  return out;
}

function timelinePlaceWords(lanesEl) {
  const root = lanesEl || document;
  for (const track of Array.from(root.querySelectorAll(".timeline-track, .tr"))) {
    const nodes = Array.from(track.querySelectorAll(
      ".timeline-seg, .timeline-bar, .timeline-word, u"));
    for (const node of nodes) timelineRememberText(node);
    for (const node of nodes) timelineRestoreText(node, true);
    const plot = track.getBoundingClientRect();
    const kept = [];
    for (const node of nodes) {
      const word = timelineDirectText(node).trim();
      if (!word) continue;
      const style = getComputedStyle(node);
      const padLeft = parseFloat(style.paddingLeft) || 0;
      const padRight = parseFloat(style.paddingRight) || 0;
      const available = node.clientWidth - padLeft - padRight;
      const rects = timelineTextRects(node);
      const box = node.getBoundingClientRect();
      const contentRight = box.right - (parseFloat(style.borderRightWidth) || 0) - padRight;
      const outside = rects.some((rect) => rect.left < plot.left - 0.5
        || rect.right > plot.right + 0.5 || rect.right > contentRight + 0.5);
      const collision = rects.some((rect) => kept.some((prior) => prior.rects.some((other) =>
        rect.left < other.right - 0.5 && rect.right > other.left + 0.5
        && rect.top < other.bottom - 0.5 && rect.bottom > other.top + 0.5)));
      if (timelineTextWidth(node, word) > Math.max(0, available) + 1 || outside || collision) {
        timelineRestoreText(node, false);
        node.classList.add("clip");
        continue;
      }
      node.classList.remove("clip");
      kept.push({ rects });
    }
  }
}

// renderRailStatus paints the foot's ONE line (CDT-904 AC6, re-cut by
// DRIVER-RULING-904-RENDER-1 D2): the live status dot — the connection state
// `setConn` owns — and the served chiefd version, with the node name as the
// row's tooltip. The day/run summary, the `Now:` counts, the `Open Runs` link,
// the host clause, and the uptime clause left the foot: they ran together with
// no separator, wrapped over four lines, and repeated the Today summary and the
// rail's own Runs row.
function renderRailStatus() {
  const reading = nodeLineText();
  $("conn").title = reading;
  $("brand-version").title = reading;
}

// renderTimeline draws the artboard's lanes under the axis (AC1, AC6): one
// shared window computed once over every run the page's one row set shows, so
// all the lanes, segments, and marks sit on the same axis.
function renderTimeline(rows) {
  ensureTimelineWindowControl(document.querySelector('[data-page-head="runs"]'));
  // CDT-868 AC6: the lane set is the runs page's one row set — one row per
  // ticket, the shared filter, the page's one order — and the head counts the
  // lanes it draws.
  const list = runsRows(rows);
  renderRunsFilters(rows);
  const lanes = $("timeline-lanes");
  lanes.replaceChildren();
  const none = $("timeline-none");
  // CDT-904 AC2: an unread lane set words the read and draws no lanes; the
  // empty line speaks only once a response has landed.
  if (pageRead.runs !== READ_SERVED) {
    none.textContent = pageRead.runs === READ_FAILED
      ? READ_EMPTY.board : READ_WORDS.board;
    none.hidden = false;
    return;
  }
  none.textContent = BOARD_EMPTY;
  none.hidden = list.length > 0;
  // CDT-763-C7 ruling G5's head data line (the day, the runs, the node reading)
  // retired with DRIVER-RULING-904-RENDER-1 (D2): the rail's foot is one line —
  // the dot and the version — and a header row prints no data line (the CDT-904
  // AC6 rule that hid `.page-head .timeline-count` now removes it outright). The
  // view's count rides the page head's own `#runs-count`.
  const now = Date.now();
  if (!list.length) return;
  const requestKey = list.map((r) => r.run_id).join("|");
  if (requestKey !== timelineRequestKey && !timelineLoading) {
    refreshTimeline();
    return;
  }

  const allReading = list.map((r) => ({ r, evs: timelineEvts.get(r.run_id) || [] }));
  const win = timelineWindow(allReading.map((x) => timelineStartEnd(x.r, x.evs, now)), now, timelineWindowChoice);
  const reading = timelineOutcomeMode()
    ? allReading.filter((x) => timelineOverlapsWindow(x.r, x.evs, win, now)) : allReading;
  if (!reading.length) {
    none.textContent = "No runs overlap this window.";
    none.hidden = false;
    return;
  }
  const axis = $("timeline-axis");
  axis.dataset.windowChoice = timelineWindowChoice;
  axis.dataset.windowStart = String(win.start);
  axis.dataset.windowEnd = String(win.end);
  axis.replaceChildren();
  axis.appendChild(el("span", "timeline-axis-run", "Run"));
  const ticks = el("span", "timeline-ticks");
  // CDT-763-F1 (driver item Timeline): the axis rules run the chart's whole
  // height. The lane tracks carry them, one painted column per tick, at the
  // same percentages the axis labels, so every lane's rule sits under its
  // label for as many lanes as the board draws.
  // CDT-763-F4 (ruling T16): the rules are the artboard's columns
  // (timeline.html:11-16 — six flex columns, each with its own border-left), so
  // they paint at the boundaries i / TIMELINE_TICKS. The first boundary IS the
  // plot's left rule and the last sits inside its right edge; the label reads
  // inside its own column, left-aligned on the rule it names. The old
  // i / (TICKS + 1) grid left both ends unpainted, so the plot the driver reads
  // from the painted rules was narrower than the bars.
  //
  // CDT-763-F5 (driver item Timeline): the rules paint on the track, and the
  // track carries the plot's 24 px right inset (style.css), so the boundaries
  // are percentages of the inset plot and both of the plot's edges are painted.
  const rule = [];
  const ruleAt = [];
  for (const tickData of timelineTicks(win)) {
    const tick = el("span", "timeline-tick",
      timelineMoment(tickData.at, tickData.withDay));
    tick.style.left = tickData.pct + "%";
    tick.style.transform = tickData.pct === 0 ? "none"
      : tickData.pct >= 90 ? "translateX(-100%)" : "translateX(-50%)";
    ruleAt.push(tick.style.left + " 0");
    rule.push("linear-gradient(var(--border2), var(--border2))");
    ticks.appendChild(tick);
  }
  axis.appendChild(ticks);
  lanes.style.setProperty("--timeline-grid", rule.join(", "));
  lanes.style.setProperty("--timeline-grid-at", ruleAt.join(", "));
  // The artboard's now line (timeline.html): the dashed rule at the window's
  // own now reading, over every lane's rules. CDT-763-F5 (driver item
  // Timeline): the reading is the fraction of the PAINTED PLOT, not of the
  // lanes box — the plot starts on the label column and stops on its 24 px
  // right inset, and the rule rides that same span, so an open-ended lane that
  // ends at now ends on the line, inside the plot.
  lanes.style.setProperty("--timeline-now-frac",
    String(timelinePct(now, win) / 100));
  for (const lane of reading) {
    lanes.appendChild(timelineLane(lane.r, lane.evs, win, now));
  }
  markRunsSelection();
  // The lanes are painted; now the words that do not fit in them move outside.
  if (timelineOutcomeMode()) timelinePlaceOutcomeLabels(lanes);
  else timelinePlaceWords(lanes);
}

// refreshTimeline fetches the journal rows the timeline draws: one fetch per
// run, the same /v1 verb the run detail reads — the lanes, the phase segments,
// and the marks come from the journal's own instants, never a page-side copy
// (AC2). The rows land while timeline mode is up, so no other mode does this
// work, and the fetch covers exactly the rows the page's one row set shows.
async function refreshTimeline() {
  if (document.body.dataset.view !== "runs" || runsMode !== "timeline") return;
  const ids = runsRows(runs).map((r) => r.run_id);
  const requestKey = ids.join("|");
  if (timelineLoading && requestKey === timelineRequestKey) return;
  timelineRequestKey = requestKey;
  timelineLoading = true;
  const docs = await Promise.all(ids.map((id) =>
    getJSON(`/v1/runs/${encodeURIComponent(id)}/events`).catch(() => null)));
  const fetched = new Map();
  docs.forEach((doc, i) => {
    fetched.set(ids[i], doc && Array.isArray(doc.events) ? doc.events : null);
  });
  timelineEvts = fetched;
  timelineLoading = false;
  renderTimeline(runs);
}

// The console's Halts/Queue/Checks panels retired with CDT-763-F3 ruling T9
// (CDT-697 AC1's panels, ruled out at L7.3): the "Details" trigger that opened
// them was the driver's stray link, and a fold nobody can open ships nothing.
// Their readings keep their served carriers — GET /v1/checks drives the stalled
// fold (checksById) and the det pane's Last output fact, GET /v1/queue drives
// the after-reading (queueSlots), and the halts ride the needs-you pane.

// --- The journal prose (CDT-868 AC5: the Console view is gone) ----------
// The Console page and its duplicate runs list are removed: /console redirects
// to the Runs page, the shell carries no #console view, no #ticket-groups list,
// and no console list renderer. What stays here is the journal prose the run
// page's own activity list reads — the clock word, the halt word, the event
// word, and the row's note — because that pane reads the same rows, in the same
// words, and the C2 rule that owns them is unchanged.
//
// chiefdStartedMs and chiefdHostname are the two facts GET /v1/version serves
// that the shell reads (CDT-763-C8 ruling H2, CDT-763-F2 ruling R2): the
// served start time, and the node name the rail's foot prints.

// journalClock is a journal row's clock time — the artboard's HH:MM:SS — in
// the page's own clock words, composed from the row's own ts. Both journals
// read it: the Console's pane and the run page's journal, whose time column is
// the artboard's 64 px cell. A row with no readable time names the absence.
function journalClock(ts) {
  const d = new Date(Date.parse(ts));
  if (Number.isNaN(d.getTime())) return "—";
  return `${String(d.getHours()).padStart(2, "0")}:` +
    `${String(d.getMinutes()).padStart(2, "0")}:` +
    `${String(d.getSeconds()).padStart(2, "0")}`;
}

// HALT_REASON_WORDS is the row's short halt word (CDT-763-C4): the
// run_halted reason in words, beside the retry count. The reason code
// prints nowhere in a journal pane.
const HALT_REASON_WORDS = {
  stalled: "Stalled",
  operator_halt: "Operator stop",
  workflow_halt: "The workflow asks for a decision",
};

// JOURNAL_EVENT_WORDS is the closed word list the journal panes print
// (CDT-763-F3 ruling T6, driver item RUN DETAIL "event names plain words"):
// one plain word per kind in the journal schema's closed set
// (journal/schema.sql) and one per side effect the services write
// (agent/agent.go, queue/queue.go, journal/replay.go). A row keys on its kind,
// a side effect on its effect (milestoneKey), so no raw journal token reaches
// a pane's text; a key the map leaves out prints the fallback, and the
// web_test's closed-map check fails the build on it.
const JOURNAL_EVENT_WORDS = {
  run_claimed: "Claimed",
  lease_acquired: "Lease acquired",
  run_started: "Session started",
  stint_started: "Stint started",
  heartbeat: "Heartbeat",
  run_progress: "Output",
  side_effect: "Side effect",
  run_halted: "Halted",
  run_resumed: "Resumed",
  run_suspended: "Suspended",
  repair: "Repair",
  run_completed: "Completed",
  run_failed: "Failed",
  "agent.start": "Agent started",
  "agent.stop": "Agent stopped",
  "agent.steer": "Steer sent",
  "agent.status": "Session status",
  "agent.kill": "Agent killed",
  "agent.session": "Session recorded",
  "agent.premise": "Premise delivered",
  "agent.handshake": "Handshake read",
  "ticket.title": "Title recorded",
  "slot.grant": "Spawn slot granted",
  "slot.wait": "Spawn slot asked",
  "slot.release": "Spawn slot released",
};
const JOURNAL_EVENT_FALLBACK = "Activity row";

// journalEventWord is a row's plain word: the effect's word for a side effect,
// the kind's word for every other row.
function journalEventWord(ev) {
  return JOURNAL_EVENT_WORDS[milestoneKey(ev)] || JOURNAL_EVENT_FALLBACK;
}

// journalKind words the Console's mono journal row by the raw kind token its
// artboard prints (console.html:22: run_claimed, agent.start, halted). The run
// page's activity list words its rows from JOURNAL_EVENT_WORDS (T6).
function journalKind(ev) {
  if (ev.kind === "side_effect") {
    const e = (ev.payload || {}).effect || "";
    return e === "agent.premise" ? "premise" : e;
  }
  if (ev.kind === "run_halted") return "halted";
  if (ev.kind === "run_progress") return "output";
  return ev.kind;
}

// heartbeatNo is the row's heartbeat count: the Nth heartbeat row of the
// run, the "× N" the Console artboard prints. The count is a fold of the
// run's own rows, never a guess.
function heartbeatNo(events, ev) {
  let n = 0;
  for (const e of events) if (e.kind === "heartbeat" && e.seq <= ev.seq) n += 1;
  return n;
}

// journalNote is the shared journal-row prose (CDT-763-C4 ruling D6): the
// payload's reading in the shape the artboards print — the claim's token,
// the spawn's command line and pid, the premise's delivery, the heartbeat's
// count, the progress row's reading, and the halt's reason words with its
// retry count. A row the pane shows no words for prints no note; the raw
// bytes stay on the row's title tooltip. No journal pane prints raw JSON.
function journalNote(ev, hb) {
  const p = ev.payload || {};
  if (ev.kind === "run_claimed") return `Token ${p.token}`;
  if (ev.kind === "run_started") return "Session caps set";
  if (ev.kind === "stint_started") return `Stint ${p.stint}`;
  if (ev.kind === "heartbeat") return `× ${hb}`;
  if (ev.kind === "run_progress") return "Last session event";
  if (ev.kind === "run_halted") {
    const word = HALT_REASON_WORDS[p.reason] || HALT_FALLBACK_READING;
    return p.retry_budget
      ? `${word} · Retry ${p.retry_remaining}/${p.retry_budget}` : word;
  }
  if (ev.kind === "run_completed") return "Completed";
  if (ev.kind === "run_failed") return "Failed";
  if (ev.kind === "run_resumed") return "Resumed";
  if (ev.kind === "run_suspended") return "Suspended";
  if (ev.kind === "lease_acquired") return "Lease acquired";
  if (ev.kind === "lease_expired") return "Lease expired";
  if (ev.kind === "side_effect") {
    const intent = p.intent || {};
    const outcome = p.outcome || {};
    switch (p.effect) {
      case "agent.start":
        return p.intent
          ? [intent.command, ...(intent.args || [])].join(" ").trim()
          : `PID ${outcome.pid}`;
      case "agent.premise":
        // The row's word is the delivery (ruling T6); the note names only the
        // absence the word cannot carry.
        return (p.outcome || p.intent).delivered ? "" : "Not delivered";
      case "ticket.title":
        return "Title recorded";
      case "slot.grant":
        return p.outcome ? "Spawn slot granted" : "Spawn slot asked";
      case "slot.wait":
        return p.outcome ? "Spawn slot granted" : "Waiting for a spawn slot";
      case "slot.release":
        return "Spawn slot released";
      default:
        return p.effect || "";
    }
  }
  return "";
}

let chiefdStartedMs = 0;
let chiefdHostname = "";
let servedPluginVersion = "";

// nodeLineText is the rail foot's one node reading (CDT-763-F2 driver item R2):
// the served hostname, with the served uptime beside it when GET /v1/version
// carried started_unix_ms. CDT-868 AC5 retires the Console bar, and the uptime
// reading moves onto this line: both halves stay served, and a fact the page
// has no value for leaves the line (factLine).
function nodeLineText() {
  const up = chiefdStartedMs
    ? "Chiefd up " + ageWords(Math.max(0, Math.round((Date.now() - chiefdStartedMs) / 1000)))
    : "";
  return factLine([chiefdHostname, up]);
}

// --- The run detail view (CDT-697 AC3) -------------------------------
// Every field is a read of the API: GET /v1/runs/{run} (the detail row),
// GET /v1/runs/{run}/events (the journal rows), and
// GET /v1/runs/{run}/output (the bounded transcript tail, polled at ~2 s
// while the pane is open and the run is not terminal).

const OUTPUT_LINES = 200;
const OUTPUT_POLL_MS = 2000;
let detailRun = null;
let outputTimer = null;
// outputES is the open pane's transcript stream (SPEC-047 M9): one per
// selected run, closed on a run switch and when the pane closes.
// streamedLines counts the records the stream appended past the bounded tail,
// so the pane keeps OUTPUT_LINES records on screen.
let outputES = null;
let streamedLines = 0;
let streamedRawLines = [];

function markSelected() {
  markRunsSelection();
}

async function openDetail(runID, focus = "") {
  // One stream per run: a browser reconnect carries the byte offset of the
  // transcript that stream read, so the previous run's feed closes before the
  // new run's opens (SPEC-047 ruling 1).
  if (outputES) {
    outputES.close();
    outputES = null;
  }
  streamedLines = 0;
  // AC2/AC3: the place this click came from is saved before anything paints,
  // so Close, Esc, and Back can hand it back with its mode, filter, scroll, and
  // focus.
  captureDetailReturn();
  selectedRun = runID;
  detailRun = null;
  lastTail = null;
  // The opened row is the page's shared pick: the list behind the scrim shows
  // it as the selected row, and it stays selected when the overlay closes.
  markRunsPick(runID);
  showRunFound();
  openDetailOverlay(runTabFor(focus));
  writePath(pathForRun(runID, pathFocusForTab(detailTab)));
  // The URL owns the seam (AC4): a run page re-derives the Run a ticket open
  // state from the URL the page ends on — the path a click wrote carries no
  // run=1, and a deep link's own query is honoured. No stale open state rides
  // into the detail or out of it.
  if (runTicketWanted(splitURL(location.search).params)) openRunTicket();
  else closeRunTicket();
  // CDT-763-F3 ruling T1: the detail head is the key (detail.html's
  // "Runs › CDT-671") and the content column's title is the subject. The
  // served row names both; a run the board no longer serves wears the key
  // law's ticket-less word — the slug reaches the page only as the "Run id"
  // prop and in the Console (L1).
  const picked = runs.find((x) => x.run_id === runID);
  const pickedKey = picked ? runKey(picked) : PROBE_KEY;
  // CDT-904 AC9: the overlay owns a whole line for the name — the breadcrumb
  // subject and the content heading carry the journal's title in full and wrap
  // it, with the key alone where the journal names no title.
  // DRIVER-RULING-904-RENDER-1 (D4): the overlay names the run once. The
  // breadcrumb carries "Runs › CDT-867" — the key, the place to go back to — and
  // the content heading owns the subject in full. The subject used to print in
  // both, so the same title read twice on one panel.
  $("detail-crumb").textContent = pickedKey;
  $("detail-run").textContent = picked ? runHeadingFull(picked) : pickedKey;
  $("detail-why").textContent = "";
  hideRefusal();
  gateActions(null);
  // CDT-904 AC9: the in-flight premise is a plain muted line. The code-box
  // surface is a served premise's own, so the reading never wears it.
  $("detail-premise").className = "premise premise-plain";
  $("detail-premise").textContent = READING_RUNS;
  $("detail-fields").replaceChildren();
  $("detail-facts").replaceChildren();
  $("detail-events").replaceChildren();
  $("detail-stages").replaceChildren();
  $("detail-decisions").replaceChildren();
  helperSet = { run_id: runID, subagents: [], reason: "" };
  $("detail-helper-rows").replaceChildren();
  $("detail-helpers").hidden = true;
  $("detail-output").textContent = "";
  $("output-meta").textContent = "";
  $("output-silent").textContent = "";
  // AC1: the overlay takes the reading, and the page behind it keeps its own
  // scroll — the list is dimmed, never moved.
  // CDT-904 AC9 (amends CDT-870 AC1's open focus): the open focus lands on the
  // overlay's own container, not on Close — a dialog is the reading, and Close
  // paints no ring until the keyboard reaches it. Tab stays trapped inside the
  // panel and Close, Esc, and Back hand the focus back to the opener.
  $("detail").focus({ preventScroll: true });
  // A run the API does not serve answers 404: the overlay renders its named
  // "run not found" state and reads no further (SPEC-050 D5, CDT-870 AC5).
  if (!(await readDetail())) return;
  await loadEvents(runID);
  await loadSubagents(runID);
  await pollOutput(runID);
  openOutputStream(runID);
  // The pane's tail poll is the fallback: it runs while the journal stream is
  // down, and the stream's own frames feed the pane while it is up (M10).
  if (!journalStreamUp) armOutputPoll();
  // D2: /runs/{run_id}/output and /runs/{run_id}/events open the overlay on the
  // tab their path names (AC8).
  focusRunPanel(focus);
}

// showRunNotFound renders the detail page's empty state: a real absence, not
// a half-drawn run (D5). The crumb carries the id the operator followed, the
// heading names the absence, one line says what is missing, and the page's
// own link returns to Runs. No action buttons, no output, no steer, no
// premise, no options, no activity — an absent run has none of them.
function showRunNotFound() {
  stopOutputPoll();
  if (outputES) {
    outputES.close();
    outputES = null;
  }
  hideRefusal();
  const id = selectedRun || "";
  $("detail-notfound-pane").hidden = false;
  $("detail").querySelector(".actions").hidden = true;
  $("detail").querySelector(".detail-head .crumbs").hidden = true;
  $("detail").querySelector(".run-tabs").hidden = true;
  $("verb-reason").textContent = "";
  $("detail-notfound-crumb").textContent = id;
  $("detail-notfound-copy").textContent =
    `No run found with the id ${id}.`;
  $("detail-body").hidden = true;
  $("detail-foot").hidden = true;
}

// showRunFound re-reveals the overlay's own chrome after a not-found paint: the
// state swap must leave the overlay exactly as a run's own opening drew it, so
// the next detail opens from a whole shell.
function showRunFound() {
  $("detail-notfound-pane").hidden = true;
  $("detail").querySelector(".actions").hidden = false;
  $("detail").querySelector(".detail-head .crumbs").hidden = false;
  $("detail").querySelector(".run-tabs").hidden = false;
  $("detail-body").hidden = false;
  $("detail-foot").hidden = false;
}

// readDetail reads the detail document once and renders it. An absent run
// lands in the named state; an unreadable one lands in the refusal line, the
// shipped reading (SPEC-050 D5). It answers whether the pane has a run.
async function readDetail() {
  try {
    renderDetail(await getJSON(`/v1/runs/${encodeURIComponent(selectedRun)}`));
    return true;
  } catch (err) {
    if (err.status === 404) {
      showRunNotFound();
      return false;
    }
    showRefusal(`The run detail is unreadable: ${err.message}`);
    return false;
  }
}

// closeDetail folds the overlay and returns the operator to the place the
// overlay opened over (CDT-870 AC2): the browser's own back step when the page
// has a prior in-page entry, and the Runs list in place when it has none. The
// nav closes the overlay on its way to a target view and passes writeHistory
// false: the target's own path is the entry that nav writes, so one rail click
// from a run costs one history entry (SPEC-050 D3).
function closeDetail(writeHistory = true) {
  const opened = selectedRun;
  selectedRun = "";
  detailRun = null;
  lastTail = null;
  stopOutputPoll();
  if (outputES) {
    outputES.close();
    outputES = null;
  }
  streamedLines = 0;
  closeDetailOverlay();
  // AC2: Close, Esc, and Back are one path. The page's own history step returns
  // to the entry the click came from — the same Runs mode, filter, and scroll,
  // or the source page — and popstate paints it.
  if (writeHistory && backThroughHistory()) return;
  // The cold deep link has no entry to return to: the run path is replaced in
  // place by the Runs list (no new entry, no reload), in list mode, with the
  // row the operator opened still selected.
  if (writeHistory) replaceRunPathWithList();
  if (opened) markRunsPick(opened);
  markSelected();
}

// replaceRunPathWithList is the cold deep link's close (AC2): the run path in
// the address bar becomes the Runs list's own path with
// history.replaceState, so no entry is written and Back keeps the page the
// operator came in from. A file:// origin refuses the write; the paint below
// runs either way.
function replaceRunPathWithList() {
  try {
    history.replaceState(history.state, "", RUNS_MODE_PATHS.list);
  } catch (err) { /* file:// keeps the in-place paint */ }
  runsMode = "list";
  showView("runs");
}

// refreshSelected re-reads the selected run on the board's cadence so the
// pane, its colors, and its buttons follow the journal.
async function refreshSelected() {
  if (!$("detail").hidden && selectedRun) await readDetail();
}

function renderDetail(d) {
  detailRun = d;
  if (d.run_id) selectedRun = d.run_id;
  // The content column leads with the ticket title the journal's
  // ticket.title rows name (CDT-763-C10 ruling J2, D4); the crumb is the key
  // (detail.html: the "Runs › CDT-671" head, CDT-763-F3 ruling T1). A run
  // whose journal names no title keeps its key in the heading — the page
  // never invents a title, and the slug reaches the page only as the
  // "Run id" prop this function renders (ruling L1/T1). A title that IS the
  // key reads as no subject (CDT-806 AC3), so the head falls back to the key.
  // SPEC-064 ### CDT-904 AC11 (the round-1 blocker): the overlay owns a whole
  // line for the name — the heading carries the title in FULL and wraps it.
  // The row-bound runHeading (the 80-char clip) stays on the list row; the
  // overlay never wears it.
  $("detail-run").textContent = runHeadingFull(d);
  $("detail-crumb").textContent = runKey(d);
  // DRIVER-RULING-904-RENDER-1 (D4): the head names the key alone; the content
  // heading above owns the subject, once. (CDT-870 AC1's "Runs › CDT-854 —
  // subject" line printed the title a second time beside the heading.)
  // The why prose is the page's one plain-sentence reader — the same reading
  // the decision pane and the det pane print (T14).
  $("detail-why").textContent = decisionWhy(d);
  // CDT-763-F1 (driver item RunDetail): the session header's silence clock —
  // the artboard's "silent 4m 12s" (detail.html), the last output's age
  // on the page's own age ladder. It rides a session the journal still calls
  // running (live, or stalled on the no-progress bound) that has a last-output
  // time; every other session carries no clock.
  const lastOut = lastOutputSourceTS(d);
  const silent = stateKey(d.state) === "running" && lastOut
    ? `Silent ${fmtAgeShort(lastOut)}` : "";
  $("output-silent").hidden = silent === "";
  $("output-silent").textContent = silent;
  // CDT-904 AC9: the code-box surface rides a served premise alone. The
  // absence line is a plain sentence, so it leaves the box.
  const premise = $("detail-premise");
  premise.className = d.premise ? "premise" : "premise premise-plain";
  premise.textContent = d.premise || "No premise recorded.";

  const fields = $("detail-fields");
  fields.replaceChildren();
  pair(fields, "Attempt", d.attempt ? `#${d.attempt}` : "");
  // The title the run's journal carries (CDT-763-C3). A run whose journal
  // names none reads like the page's other unset facts.
  pair(fields, "Title", d.title);
  pair(fields, "State", stateForm(d, "header"));
  pair(fields, "Phase", phaseCell(d, false));
  pair(fields, "Ticket", d.ticket, "mono");
  pair(fields, "Host", hostWord(d.host, "full"));
  pair(fields, "Model", d.model);
  pair(fields, "Workflow", d.workflow);
  // CDT-904 recovery r3 (D3): the budget clause rides a budget — a halt that
  // names none (the stop you chose) prints its reading alone, never "0/0".
  pair(fields, "Halt", d.halt
    ? `${haltReading(d)}${d.halt.retry_budget > 0
      ? ` — retry ${d.halt.retry_remaining}/${d.halt.retry_budget}` : ""}` : "");
  pair(fields, "Node", d.owner);
  pair(fields, "Queue", queueFact(d));
  pair(fields, "Runner", d.runner_type);
  // The budget caps in effect (SPEC-046 M9). The composed command the run
  // carries is its premise, printed under its own heading above.
  pair(fields, "Wallclock cap", d.wallclock_cap_s ? `${d.wallclock_cap_s} s` : "");
  pair(fields, "Iteration cap", d.iteration_cap_s ? `${d.iteration_cap_s} stints` : "");
  renderFacts(d);
  renderEarlierAttempts(d);
  renderHelpers(d);
  gateActions(d);
  renderDetailAnswer(d);
  renderDetailVerbFill(d);
  renderDetailAcknowledge(d);
}

// renderDetailAcknowledge rebuilds the detail's Acknowledge control on every
// paint (SPEC-045 ### CDT-888 AC4). The action row's five gate verbs are the
// row's own; this verb is not a gate verb, so it lands beside them as the page's
// node and is removed whole when the run serves no open pair — the read that
// follows the verb retires the control with the acknowledged flag.
function renderDetailAcknowledge(d) {
  const row = $("detail-foot").querySelector(".actions");
  if (!row) return;
  const old = row.querySelector("button.ack");
  if (old) old.remove();
  const btn = ackControl(d, "b ack");
  if (btn) row.appendChild(btn);
}

// renderEarlierAttempts draws the ticket's older attempts on the newest
// attempt's detail (CDT-788 AC2): the rows the payload marks superseded_by
// this run (R1). Each names its run, its final state in the reader's words,
// and its own detail link. A ticket that never retried carries no section.
function renderEarlierAttempts(d) {
  const block = $("detail-attempts");
  const host = $("detail-attempt-rows");
  const list = runs.filter((r) => r.superseded_by === d.run_id)
    .sort((a, b) => (b.attempt || 1) - (a.attempt || 1));
  host.replaceChildren();
  block.hidden = list.length === 0;
  for (const r of list) {
    const li = el("li", "attempt-row");
    const link = runLink("attempt-link", r.run_id);
    link.textContent = r.run_id;
    li.appendChild(link);
    const state = el("span", "attempt-state", stateForm(r, "triage"));
    state.dataset.state = runStateKey(r);
    li.appendChild(state);
    li.appendChild(el("span", "attempt-age", fmtAgeShort(r.last_heartbeat_ts)));
    host.appendChild(li);
  }
}

// HELPER_STATES words the host's helper-agent states for the row (SPEC-045
// ### CDT-836 AC1). The state set is the observed census: completed,
// cancelled, failed, running. A word the table does not name renders as that
// raw word — the row never invents a state the host did not write.
const HELPER_STATES = {
  completed: "completed", cancelled: "cancelled", failed: "failed",
  running: "running",
};

// HELPER_ICONS is the same set in the page's icon language: the done mark, the
// running half circle, and the stop mark for the helpers that ended badly. An
// unnamed state word wears the queued circle, the fold's fail-closed mark —
// colour rides the icon alone, the row's text stays grey.
const HELPER_ICONS = {
  completed: "done", running: "running", cancelled: "stopped", failed: "stopped",
};

// HELPER_ENDED is the pair the not-continued line speaks for: a helper the
// host cancelled and a helper that failed are the two endings that can leave a
// run with nothing running (SPEC-045 ### CDT-836 AC2).
const HELPER_ENDED = ["cancelled", "failed"];

// HELPER_COLLAPSE names the one state the pane folds: a long run's finished
// helpers are its bulk (the live CDT-830 render drew 89 flat rows of 90), so
// they read as one counted row per type that opens on click. The endings the
// operator reads first stay whole, one row each
// (SPEC-045 ### CDT-836 AC1, driver ruling 2026-12-15 1a).
const HELPER_COLLAPSE = "completed";

function helperStateWord(state) {
  return HELPER_STATES[state] || state || "unnamed";
}

// helperIconKey is the row's icon key: the named state's mark, the queued
// circle for a word the set does not name.
function helperIconKey(state) {
  return HELPER_ICONS[state] || "queued";
}

// helperNotContinued is AC2's one line: for a cancelled or failed helper whose
// end is at or after the run's last session output, the helper's type, its
// state, the age of its end, and its own error text, closed by the sentence
// that says the run never moved. The transcript's lines carry no timestamps of
// their own, so the checks row's last_progress_ts is the only not-continued
// measure, and a run with no progress time has no measure to claim.
function helperNotContinued(h, lastProgress) {
  if (!HELPER_ENDED.includes(h.state) || !h.end_ts) return "";
  const end = Date.parse(h.end_ts);
  if (Number.isNaN(end)) return "";
  const last = lastProgress ? Date.parse(lastProgress) : NaN;
  if (Number.isNaN(last) || last > end) return "";
  const err = h.error ? ` (${h.error})` : "";
  return `${h.type || "helper"} ${helperStateWord(h.state)} ` +
    `${fmtAgeShort(h.end_ts)} ago${err}. The run has not continued since.`;
}

// helperTimes is the row's time pair: the start's clock time and the helper's
// length — "21:05Z · 7 min" (SPEC-045 ### CDT-836 AC1, driver ruling
// 2026-12-15 1b). The ages the row printed before named two run-ages and no
// clock, so "start 22h · end 22h" said nothing about how long the helper ran.
// A helper with no start names nothing (the hide-when-empty law, T5.2), and a
// helper with no end names its start alone: a duration the host never closed
// is not a duration the page invents.
function helperTimes(h) {
  const parts = [];
  const clock = stallClock(h.start_ts);
  if (clock) parts.push(clock);
  const s = h.start_ts ? Date.parse(h.start_ts) : NaN;
  const e = h.end_ts ? Date.parse(h.end_ts) : NaN;
  if (!Number.isNaN(s) && !Number.isNaN(e) && e >= s) {
    parts.push(stallDurationWords((e - s) / 1000));
  }
  return parts.join(" · ");
}

// helperTimesTitle is the cell's tooltip: the two ISO stamps the clock pair
// rounds, so the operator reads the exact minute on hover.
function helperTimesTitle(h) {
  const parts = [h.start_ts, h.end_ts].filter(Boolean);
  return parts.join(" → ");
}

// helperRow is one helper row: the state's mark, its type, its state word,
// its description with its error riding muted after it, and its times. A
// cancelled or failed helper shows the icon and the label; the not-continued
// sentence joins them only while the run has not continued past that ending
// (AC2). The row's text is the page's grey — colour rides the icon alone.
// The error sits inside the description's own inline flow (driver ruling
// 2026-12-15, AC2): on its own row-leading line it read as the heading of the
// rows under it.
function helperRow(h, lastProgress) {
  const li = el("li", "helper-row");
  const key = helperIconKey(h.state);
  const word = helperStateWord(h.state);
  const cell = el("span", "helper-icon");
  const icon = iconNode(STATE_ICON[key]);
  if (icon) cell.appendChild(icon);
  cell.dataset.state = key;
  cell.setAttribute("role", "img");
  cell.setAttribute("aria-label", word);
  cell.title = word;
  li.appendChild(cell);
  li.appendChild(el("span", "helper-type", h.type || "helper"));
  li.appendChild(el("span", "helper-state", word));
  const desc = el("span", "helper-desc");
  if (h.description) desc.appendChild(document.createTextNode(h.description));
  if (h.error) desc.appendChild(el("span", "helper-error", ` · ${h.error}`));
  if (desc.childNodes.length) li.appendChild(desc);
  const age = el("span", "helper-age", helperTimes(h));
  const title = helperTimesTitle(h);
  if (title) age.title = title;
  li.appendChild(age);
  const line = helperNotContinued(h, lastProgress);
  if (line) li.appendChild(el("span", "helper-note", line));
  return li;
}

// helperGroupRow is one collapsed row for a run's finished helpers of one
// type: the mark, the type, the count, and the state word —
// "finder x27 completed" — over the rows it folds (SPEC-045 ### CDT-836 AC1,
// driver ruling 2026-12-15 1a). The fold is a native details element, so the
// operator opens it with a click or the keyboard and the page keeps no state
// the journal has to carry.
function helperGroupRow(type, set, lastProgress) {
  const li = el("li", "helper-row helper-group");
  li.dataset.type = type;
  li.dataset.count = String(set.length);
  const det = el("details", "helper-fold");
  const head = el("summary", "helper-fold-head");
  // The head's one marker is an element, not a pseudo-glyph (driver ruling
  // 2026-12-15 18:55Z): the row measures its box, and the page-wide disclosure
  // pseudo-marker retires on this head so no second glyph rides beside it.
  const mark = el("span", "helper-fold-marker");
  mark.setAttribute("aria-hidden", "true");
  head.appendChild(mark);
  const key = helperIconKey(HELPER_COLLAPSE);
  const word = helperStateWord(HELPER_COLLAPSE);
  const cell = el("span", "helper-icon");
  const icon = iconNode(STATE_ICON[key]);
  if (icon) cell.appendChild(icon);
  cell.dataset.state = key;
  cell.setAttribute("role", "img");
  cell.setAttribute("aria-label", `${set.length} ${word}`);
  cell.title = word;
  head.appendChild(cell);
  head.appendChild(el("span", "helper-type", type));
  head.appendChild(el("span", "helper-count", `x${set.length}`));
  head.appendChild(el("span", "helper-state", word));
  det.appendChild(head);
  const inner = el("ul", "helper-fold-rows");
  for (const h of set) inner.appendChild(helperRow(h, lastProgress));
  det.appendChild(inner);
  li.appendChild(det);
  return li;
}

// helperOrder is the pane's row order (driver ruling 2026-12-15 1a): the
// helpers the host cancelled and the helpers that failed lead — they are the
// run's news — then every row the state set words as live, then one collapsed
// row per finished type. A state word the set does not name keeps its own
// row: the fold never swallows a word it cannot name (the fail-closed rule).
function helperOrder(rows) {
  const ended = [];
  const single = [];
  const groups = new Map();
  for (const h of rows) {
    if (HELPER_ENDED.includes(h.state)) ended.push(h);
    else if (h.state === HELPER_COLLAPSE) {
      const key = h.type || "helper";
      if (!groups.has(key)) groups.set(key, []);
      groups.get(key).push(h);
    } else single.push(h);
  }
  return { ended, single, groups };
}

// renderHelpers draws the helper-agent block from the served document only
// (AC1). An empty set with a reason names the reason; an empty set with no
// reason leaves the block out — a run with no helpers carries no block.
function renderHelpers(d) {
  const block = $("detail-helpers");
  const host = $("detail-helper-rows");
  host.replaceChildren();
  const set = d && helperSet.run_id === d.run_id ? helperSet : null;
  const rows = (set && set.subagents) || [];
  const last = (checksById.get(d ? d.run_id : "") || {}).last_progress_ts || "";
  const shelves = helperOrder(rows);
  for (const h of shelves.ended) host.appendChild(helperRow(h, last));
  for (const h of shelves.single) host.appendChild(helperRow(h, last));
  for (const [type, group] of shelves.groups) {
    // One finished helper of a type has nothing to count: it reads as a plain
    // row, and the fold is for a set the count is worth (driver ruling
    // 2026-12-15 18:55Z).
    if (group.length === 1) {
      host.appendChild(helperRow(group[0], last));
      continue;
    }
    host.appendChild(helperGroupRow(type, group, last));
  }
  if (!rows.length && set && set.reason) item(host, set.reason);
  block.hidden = !rows.length && !(set && set.reason);
}

// loadSubagents reads the run's helper agents once, beside the journal window.
// An unreadable read names itself in the block; the page never reads the
// session directory (SPEC-045 ### CDT-836 AC1).
async function loadSubagents(runID) {
  try {
    const doc = await getJSON(`/v1/runs/${encodeURIComponent(runID)}/subagents`);
    helperSet = { run_id: runID, subagents: doc.subagents || [], reason: doc.reason || "" };
  } catch (err) {
    helperSet = {
      run_id: runID, subagents: [],
      reason: `The helper-agent read is unreadable: ${err.message}`,
    };
  }
  if (runID === selectedRun) renderHelpers(detailRun);
}

// renderFacts draws the det pane's props grid (detail.html: the Status row
// leads with the state icon, then Host, Model, Workflow, Stint, the halt's
// Retries, and Last output) — read off the fields the detail document serves,
// never a client-side guess. A fact the record does not carry leaves its row
// out (the T5.2 law).
function renderFacts(d) {
  const facts = $("detail-facts");
  facts.replaceChildren();
  const st = el("dd", "detail-status");
  st.appendChild(stateIconNode(d));
  const statusWord = el("span", "board-state", stateForm(d, "triage"));
  st.appendChild(statusWord);
  conf(st, 'data-conf="status-pill"');
  // AC4: the Stalled badge names its own reason — the quiet, the bound, and
  // the last output's time — beside the word it wears.
  const stall = stalledBadgeLine(d);
  if (stall) {
    statusWord.title = stall;
    st.appendChild(el("span", "stall-reason", stall));
  }
  // The idle session wears the same reading beside the badge (CDT-859 AC2).
  const idle = idleTurnBadgeLine(d);
  if (idle) {
    statusWord.title = statusWord.title ? `${statusWord.title} ${idle}` : idle;
    st.appendChild(el("span", "stall-reason", idle));
  }
  facts.appendChild(el("dt", "", "Status"));
  facts.appendChild(st);
  pair(facts, "Host", hostWord(d.host, "full"));
  pair(facts, "Model", d.model);
  pair(facts, "Workflow", d.workflow);
  pair(facts, "Stint", d.stint ? String(d.stint) : "");
  // CDT-904 recovery r3 (D3): the Retries row rides a budget. A halt that names
  // no budget leaves the row out (pairIf drops an empty reading), so the overlay
  // never reads "Retries 0 of 0 left".
  pairIf(facts, "Retries", d.halt && d.halt.retry_budget > 0
    ? `${d.halt.retry_remaining} of ${d.halt.retry_budget} left` : "");
  pair(facts, "Last output", fmtAge(lastOutputSourceTS(d)));
  // The run's own slug reads here and on the Console, under its own label
  // (CDT-763-F3 ruling L1/T6): every list, card, and head carries the key.
  pair(facts, "Run id", d.run_id, "mono");
  // The post-release episode's facts (SPEC-063 ### CDT-861 AC8): the release,
  // its tickets, its steps, and the question that stands.
  releaseFacts(facts, d);
}

// DETAIL_MILESTONES is the run page's journal window (CDT-763-C10 ruling J5,
// RunDetail.html:50-56): the five named milestones the artboard quotes — the
// claim, the start, the premise, the session's output, and the halt. The pane
// quotes one row per effect, newest-wins, the detailFold discipline
// (chief/detail.go): a taken-over run carries one row per effect per attempt
// and the newest one speaks. The newest-N raw slice is not this pane's window
// — the depicted run's newest rows are heartbeats, which scroll the
// milestones out. Heartbeat rows leave this pane only: the Console keeps its
// own journal window (CONSOLE_JOURNAL_ROWS) and the raw journal stays whole
// behind the Raw toggle (the G3 carriers pattern).
const DETAIL_MILESTONES = ["run_claimed", "agent.start", "agent.premise",
  "run_progress", "run_halted"];

// milestoneKey names the milestone one journal row carries: a side effect
// names its effect, every other row names its kind.
function milestoneKey(ev) {
  if (ev.kind === "side_effect") return (ev.payload || {}).effect || "";
  return ev.kind;
}

// detailMilestones folds a run's rows into the pane's window: the newest row
// of each milestone, in journal order. A row of a kind the pane quotes
// nothing for — the heartbeat above all — never lands. The restart roads are
// the window's second half (SPEC-045 ### CDT-836 AC3): every re-spawn,
// takeover, and session-reload row lands beside the milestones, each in place,
// because the pane's job on a stalled run is to show the roads it took.
function detailMilestones(events) {
  const roads = detailRoads(events);
  const newest = new Map();
  for (const ev of events) {
    const key = milestoneKey(ev);
    if (DETAIL_MILESTONES.includes(key) && !roads.has(ev.seq)) newest.set(key, ev);
  }
  const rows = Array.from(newest.values());
  const seen = new Set(rows.map((ev) => ev.seq));
  for (const ev of events) {
    if (roads.has(ev.seq) && !seen.has(ev.seq)) {
      rows.push(ev);
      seen.add(ev.seq);
    }
  }
  return rows.sort((a, b) => a.seq - b.seq);
}

// The restart roads' words (SPEC-045 ### CDT-836 AC3): the pane names the road
// the journal evidence names, and a road the table does not name keeps the
// row's own kind word (the fail-closed rule).
const ROAD_RESPAWN = "Runner restarted";
const ROAD_ADOPT = "Runner restarted by chiefd upgrade";
const ROAD_TAKEOVER = "Takeover";
const ROAD_RELOAD = "Session reloaded";

// ROAD_CAUSE_LEASE and ROAD_CAUSE_RESUME word the cause tokens the journal's
// own payloads carry (SPEC-045 ### CDT-836 AC3, driver ruling 2026-12-15 3b).
// A token the table does not name names no cause, and a road with no named
// cause keeps its kind word (the fail-closed rule).
const ROAD_CAUSE_LEASE = { takeover: "a new runner took the run over" };
const ROAD_CAUSE_RESUME = { stalled: "the run resumed after its stall" };

// roadMoment indexes the rows that share a road's instant: the lease a new
// runner took, the stint that opened, and the resume that lifted a halt, all
// keyed by the journal's own ts. A restart row names no cause of its own; the
// rows stamped at the same instant do, and they are the journal's words
// (driver ruling 2026-12-15 3b).
function roadMoment(events) {
  const byTs = new Map();
  for (const ev of events) {
    const p = ev.payload || {};
    const slot = byTs.get(ev.ts) || {};
    if (ev.kind === "lease_acquired") slot.lease = p.reason || "";
    if (ev.kind === "run_resumed") slot.resume = p.reason || "";
    if (ev.kind === "stint_started") {
      slot.stint = p.label
        || (p.outcome || {}).label
        || (p.intent || {}).label || "";
    }
    byTs.set(ev.ts, slot);
  }
  return byTs;
}

// roadCause is a re-spawn's cause, from the journal's named words only: the
// start intent's own reason, the lease the same instant names, the resume the
// same instant opens, the stint label the same instant opens. The command line
// the intent carries is never the cause — it names what the runner ran, not why
// the run restarted (driver ruling 2026-12-15 3b) — so it reaches no road row
// and no tooltip.
function roadCause(moment, payload) {
  const intent = (payload && payload.intent) || {};
  if (intent.reason) return String(intent.reason);
  const at = moment || {};
  if (ROAD_CAUSE_LEASE[at.lease]) return ROAD_CAUSE_LEASE[at.lease];
  if (ROAD_CAUSE_RESUME[at.resume]) return ROAD_CAUSE_RESUME[at.resume];
  const kept = /^adopted attempt (\d+)$/.exec(at.stint || "");
  if (kept) return `the run kept attempt ${kept[1]}`;
  const took = /^attempt (\d+)$/.exec(at.stint || "");
  if (took) return `the run took attempt ${took[1]}`;
  return "";
}

// detailRoads names the run's restart roads, seq → {word, cause}: an
// agent.start intent after the run's first names a re-spawn (the road the
// upgrade takes, the operator's Retry, and the resume that spawns a fresh
// runner, on the same attempt or a new one); an "adopted attempt N" stint
// names the re-spawn a chiefd upgrade left behind (the label adopt.go
// composes); a resumed halt names the takeover; and a new agent.session id on
// the attempt it landed on names the session reload. Each cause is the row's
// own payload, never a guess.
function detailRoads(events) {
  const roads = new Map();
  const moment = roadMoment(events);
  let startIntents = 0;
  let lastSession = "";
  let lastAttempt = null;
  for (const ev of events) {
    const p = ev.payload || {};
    const outcome = p.outcome || {};
    const intent = p.intent || {};
    if (ev.kind === "side_effect" && p.effect === "agent.start" && p.intent) {
      startIntents += 1;
      if (startIntents > 1) {
        roads.set(ev.seq, { word: ROAD_RESPAWN, cause: roadCause(moment.get(ev.ts), p) });
      }
    }
    if (ev.kind === "stint_started") {
      // A stint row carries its label at the payload's top level
      // (journal.StintPayload) — the shape chiefd serves. The nested pair is
      // read for the shapes the payloads also carry, so a label is never
      // missed for riding in the one place the fold expected it.
      const label = p.label || outcome.label || intent.label || "";
      const adopted = /^adopted attempt (\d+)$/.exec(label);
      if (adopted) {
        roads.set(ev.seq, { word: ROAD_ADOPT, cause: `the run kept attempt ${adopted[1]}` });
      }
    }
    if (ev.kind === "run_resumed") {
      roads.set(ev.seq, { word: ROAD_TAKEOVER, cause: "the run resumed from its halt" });
    }
    if (ev.kind === "side_effect" && p.effect === "agent.session") {
      const rec = p.outcome || p.intent || {};
      const id = rec.session_id || "";
      const attempt = rec.attempt === undefined ? null : rec.attempt;
      if (id && lastSession && id !== lastSession && attempt === lastAttempt) {
        roads.set(ev.seq, { word: ROAD_RELOAD, cause: `session ${id}` });
      }
      if (id) {
        lastSession = id;
        lastAttempt = attempt;
      }
    }
  }
  return roads;
}

// renderEvents draws the journal timeline per the RunDetail artboard: a
// dot, the time, the row's kind, and the row's prose note (journalNote) —
// the payload's reading, never its raw bytes. The raw payload stays on the
// note's title tooltip. The pane quotes the five milestones the artboard
// shows (detailMilestones); the journal itself stays whole behind it.
function renderEvents(events) {
  const list = $("detail-events");
  list.replaceChildren();
  const shown = detailMilestones(events);
  const roads = detailRoads(events);
  if (!shown.length) item(list, "No rows recorded.");
  for (const ev of shown) {
    const li = el("li");
    conf(li, 'data-conf="journal-row"');
    // The artboard's activity row (detail.html): the time's 44 px t3 cell
    // over the row's words — no dot, no colour.
    li.appendChild(el("span", "ts", journalClock(ev.ts)));
    const body = el("span", "journal-body");
    // A restart road wears the road's word and the cause its own payload
    // names; every other row keeps the kind word and its note (CDT-836 AC3).
    const road = roads.get(ev.seq) || null;
    const kind = el("strong", "kind", journalEventWord(ev));
    let note = journalNote(ev, heartbeatNo(events, ev));
    if (road) {
      kind.textContent = road.word;
      kind.dataset.road = "restart";
      note = road.cause;
      li.title = `${road.word}${road.cause ? `, ${road.cause}` : ""}`;
    }
    body.appendChild(kind);
    if (note) {
      const span = el("span", "note", ` · ${note}`);
      // One line per row (driver ruling 2026-12-15 3c): the rail clips, and
      // the whole reading rides the tooltip — the road's words for a marker,
      // the payload's bytes for every other row.
      span.title = road
        ? `${road.word}${road.cause ? `, ${road.cause}` : ""}`
        : (JSON.stringify(ev.payload) !== "null" ? JSON.stringify(ev.payload) : "");
      body.appendChild(span);
    }
    li.appendChild(body);
    list.appendChild(li);
  }
}

async function loadEvents(runID) {
  try {
    const doc = await getJSON(`/v1/runs/${encodeURIComponent(runID)}/events`);
    detailEvents = doc.events || [];
    renderEvents(detailEvents);
  } catch (err) {
    detailEvents = [];
    renderEvents([]);
    item($("detail-events"), `The run history is unreadable: ${err.message}`);
  }
  // The transcript's restart markers read these rows, so a tail that painted
  // before the journal landed repaints with them (CDT-836 AC3). The repaint is
  // wholesale, and a pane that already carries streamed lines keeps them
  // (SPEC-047 AC10: the pane follows the transcript), so it runs only while the
  // pane holds no streamed line; the next tail read carries the markers.
  if (lastTail && selectedRun === runID && streamedLines === 0) renderOutput(lastTail);
}

// detailEvents is the detail pane's journal window: the rows the rail prints
// and the transcript anchors its restart markers on (CDT-836 AC3).
let detailEvents = [];

// pollOutput reads the transcript tail the API bounds (lines and bytes);
// an absent transcript answers with its reason, never an error.
let lastTail = null;
let outputRaw = false;

async function pollOutput(runID) {
  try {
    const tail = await getJSON(
      `/v1/runs/${encodeURIComponent(runID)}/output?lines=${OUTPUT_LINES}`);
    lastTail = tail;
    renderOutput(tail);
  } catch (err) {
    lastTail = null;
    $("detail-output").textContent = `The output tail is unreadable: ${err.message}`;
    $("output-meta").textContent = "";
  }
}

function plainOutputText(value) {
  return String(value == null ? "" : value)
    .replace(/```[^\n]*\n?/g, "")
    .replace(/!\[([^\]]*)\]\([^)]+\)/g, "$1")
    .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
    .replace(/`([^`]*)`/g, "$1")
    .replace(/(\*\*|__)(?=\S)([\s\S]*?\S)\1/g, "$2")
    .replace(/(^|[\s(])\*([^*\n]+)\*(?=$|[\s).,!?])/g, "$1$2")
    .replace(/(^|[\s(])_([^_\n]+)_(?=$|[\s).,!?])/g, "$1$2")
    .replace(/^\s{0,3}#{1,6}\s+/gm, "")
    .replace(/^\s*>\s?/gm, "")
    .replace(/^\s*\|?[\s:|-]+\|[\s:|-]*$/gm, "")
    .replace(/\|/g, " · ");
}

function plainOutputRows(log) {
  if (!log) return;
  const walk = (node) => {
    for (const child of Array.from(node.childNodes || [])) {
      if (child.nodeType === 3) child.nodeValue = plainOutputText(child.nodeValue);
      else walk(child);
    }
  };
  walk(log);
}

// renderOutput draws the tail in the mode the Raw toggle names. Readable
// mode decodes each transcript record per host (CDT-674 AC4); raw mode
// shows the bytes the host wrote, one record per line. The restart markers
// ride the readable pane (SPEC-045 ### CDT-836 AC3, driver ruling 2026-12-15
// 3a): the transcript is where the operator reads the session, so the restart
// is a row there, not only in the rail.
function renderOutput(tail) {
  const out = $("detail-output");
  const lines = tail.lines || [];
  out.replaceChildren();
  if (outputRaw) {
    out.textContent = lines.join("\n") || tail.reason || "— the tail is empty —";
  } else if (!lines.length) {
    out.textContent = tail.reason || "— the tail is empty —";
  } else {
    const logical = logicalOutputRows(lines, tail.host, detailEvents);
    if (logical) {
      for (const part of logical) out.appendChild(outputRow(part));
      $("output-meta").textContent = tail.source
        ? `${hostWord(tail.host, "mono")}: ${logical.length} rows${tail.truncated ? " (truncated)" : ""}`
        : tail.reason || "";
    } else {
      // Records without their own clock keep the legacy decoder rather than
      // inventing a timestamp. Live snapshots carry recorded host-artifact
      // times and take the timed path above.
      const marks = transcriptRoadMarks(detailEvents, lines, tail.host);
      let n = 0;
      for (const line of lines) {
        for (const ev of marks.get(n) || []) out.appendChild(roadMarkerRow(ev, detailRoads(detailEvents).get(ev.seq)));
        for (const part of decodeTranscript(line, tail.host)) {
          out.appendChild(el("div", "line " + part.cls, plainOutputText(part.text)));
        }
        n += 1;
      }
      for (const ev of marks.get(lines.length) || []) out.appendChild(roadMarkerRow(ev, detailRoads(detailEvents).get(ev.seq)));
      $("output-meta").textContent = tail.source
        ? `${hostWord(tail.host, "mono")}: ${lines.length} lines${tail.truncated ? " (truncated)" : ""}`
        : tail.reason || "";
    }
  }
}

// roadMarkerRow is the transcript's restart marker: the time, the road's word,
// and the cause the journal names. It wears the road's own words, never the
// command line (CDT-836 AC3).
function roadMarkerRow(ev, road) {
  if (!road) return el("div", "line out-road", journalClock(ev.ts));
  const row = el("div", "line out-road");
  row.dataset.road = "restart";
  row.appendChild(el("span", "out-road-ts", journalClock(ev.ts)));
  row.appendChild(document.createTextNode(" "));
  row.appendChild(el("strong", "out-road-word", road.word));
  if (road.cause) row.appendChild(el("span", "out-road-cause", ` · ${road.cause}`));
  row.title = `${road.word}${road.cause ? `, ${road.cause}` : ""} · ${ev.ts}`;
  return row;
}

// transcriptLineTime is one transcript record's own stamp, read off the field
// the host names: Claude Code writes "timestamp", omp writes "ts", and the
// grok record carries none (SPEC-045 ### CDT-836 AC2: the transcript's lines
// carry no timestamps of their own). A record that names no time answers NaN.
function transcriptLineTime(line, host) {
  const text = (line || "").trim();
  if (!text || text[0] !== "{") return NaN;
  let rec;
  try {
    rec = JSON.parse(text);
  } catch (err) {
    return NaN;
  }
  const raw = host === "omp" ? (rec.ts || rec.timestamp)
    : (rec.timestamp || rec.ts);
  return raw ? Date.parse(raw) : NaN;
}

// transcriptRoadMarks anchors the run's restart roads in the printed tail:
// line index → the rows to print above that line. A host whose records name a
// time anchors a road at its own instant. The grok record names none, so the
// road lands at the head of the pane — the bounded tail's first line is the
// oldest line the pane prints, and a road no printed record time reaches sits
// at or before it. The row carries the journal's time, so the pane names the
// point it speaks for; a tail with no lines prints no markers.
function transcriptRoadMarks(events, lines, host) {
  const marks = new Map();
  const roads = detailRoads(events);
  if (!roads.size || !lines.length) return marks;
  const times = lines.map((line) => transcriptLineTime(line, host));
  const head = times.every((t) => Number.isNaN(t)) ? 0 : -1;
  for (const ev of events) {
    if (!roads.has(ev.seq)) continue;
    const at = Date.parse(ev.ts);
    let idx = head;
    if (idx < 0 && !Number.isNaN(at)) {
      idx = times.findIndex((t) => !Number.isNaN(t) && t >= at);
      if (idx < 0) idx = lines.length;
    }
    if (!marks.has(idx)) marks.set(idx, []);
    marks.get(idx).push(ev);
  }
  return marks;
}

// openOutputStream follows the run's transcript as one stream (SPEC-047 M9).
// The pane's first paint is the bounded tail above; every frame after it is a
// line the host wrote. The browser owns the byte-offset resume, so the page
// names no cursor, and a session boundary — where the offset space restarts —
// refetches the tail wholesale instead of appending across the boundary.
function openOutputStream(runID) {
  if (outputES) {
    outputES.close();
  }
  streamedLines = 0;
  outputES = new EventSource(`/v1/runs/${encodeURIComponent(runID)}/output/stream`);
  streamedRawLines = [];
  outputES.onmessage = (ev) => appendStreamedLine(ev.data, runID);
  outputES.addEventListener("session", () => {
    streamedLines = 0;
    streamedRawLines = [];
    pollOutput(runID);
  });
  // A terminal run's stream ends by the server's design, so the page closes
  // it: an open EventSource reconnects forever against a transcript that has
  // nothing left to append (SPEC-047 ruling 6).
  outputES.onerror = () => {
    if (detailRun && TERMINAL_STATES.includes(stateKey(detailRun.state))) {
      outputES.close();
      outputES = null;
    }
  };
}

// appendStreamedLine renders one transcript record through the pane's own
// decode path (CDT-674 AC4); raw mode appends the line the host wrote. The
// pane keeps the tail's bound: the oldest record leaves as the newest arrives.
function appendStreamedLine(data, runID) {
  if (runID !== selectedRun) return;
  let frame = null;
  try {
    frame = JSON.parse(data);
  } catch (err) {
    return;
  }
  const line = frame && typeof frame.line === "string" ? frame.line : "";
  const out = $("detail-output");
  // The first frame of a stream replaces the polled tail's markup: the pane
  // shows one transcript, never the tail and the stream side by side.
  if (streamedLines === 0) {
    out.replaceChildren();
    streamedRawLines = [];
  }
  if (outputRaw) {
    out.appendChild(el("div", "line", line));
  } else {
    streamedRawLines.push(line);
    renderOutput({ lines: streamedRawLines,
      host: lastTail ? lastTail.host : "", source: true });
  }
  streamedLines += 1;
  while (out.childElementCount > OUTPUT_LINES) out.removeChild(out.firstElementChild);
  $("output-meta").textContent = lastTail && lastTail.source
    ? `${lastTail.host}: streaming`
    : "streaming";
}

// --- The readable session output (CDT-674 AC4) ------------------------
// The API's tail is the run's raw host transcript: one JSON record per
// line, escaped as the host wrote it. Each decoder below turns one record
// into readable lines — the agent's messages, a tool call as its name and
// one short argument, a tool result as its status and first line. The
// readings mirror the hostadapter's per-host decoders (SPEC-044 CDT-690):
// grok's chat_history records, claude-code's stream-json records, omp's
// session message records. A record no decoder claims renders as plain
// text, and a host outside the closed set passes through untouched — the
// tail is never rewritten, only read.

const ARG_KEYS = ["command", "cmd", "target_file", "file_path", "path",
  "pattern", "query", "prompt", "description", "purpose", "i"];

function clip(text, max) {
  const flat = String(text).replace(/\s+/g, " ").trim();
  return flat.length > max ? flat.slice(0, max) + "…" : flat;
}

function firstLine(text) {
  const s = String(text || "");
  const i = s.indexOf("\n");
  return (i < 0 ? s : s.slice(0, i)).trim();
}

// blockText flattens a content value: a string, or the text blocks of a
// content-block array (claude-code and omp shape a result either way).
function blockText(content) {
  if (typeof content === "string") return content;
  if (Array.isArray(content)) {
    const parts = content
      .filter((b) => b && b.type === "text" && b.text)
      .map((b) => b.text);
    if (parts.length) return parts.join("\n");
  }
  return "";
}

// shortArgs names a tool call by its most meaningful argument: the first
// string value under a known argument key, then any string value at all.
function shortArgs(obj) {
  if (!obj || typeof obj !== "object") return "";
  for (const key of ARG_KEYS) {
    const v = obj[key];
    if (typeof v === "string" && v.trim()) return clip(v, 90);
  }
  for (const v of Object.values(obj)) {
    if (typeof v === "string" && v.trim()) return clip(v, 90);
  }
  return "";
}

// resultStatus reads the tool result's status: an explicit non-zero exit
// names itself, an error flag names itself, and everything else is ok.
function resultStatus(content, isError) {
  if (isError) return "failed";
  const m = /^\s*exit:\s*(\d+)/.exec(content || "");
  if (m && m[1] !== "0") return `exit ${m[1]}`;
  return "ok";
}

function toolLine(name, args) {
  const short = shortArgs(args);
  return { cls: "out-tool", text: short ? `tool: ${name} (${short})` : `tool: ${name}` };
}

function resultLine(content, isError) {
  const status = resultStatus(content, isError);
  return {
    cls: status === "ok" ? "out-ok" : "out-bad",
    kind: "tool_result",
    status,
    text: `tool result · ${status === "ok" ? "exit 0" : status}`,
  };
}

function summarizeTruncatedTranscript(text) {
  const type = /"type"\s*:\s*"([^"]+)"/.exec(text);
  if (!type || type[1] !== "tool_result") return [];
  const content = /"content"\s*:\s*"([^"]*)/.exec(text);
  const failed = /"is_error"\s*:\s*true/.test(text);
  return [resultLine(content ? content[1] : "", failed)];
}

function decodeTranscript(line, host) {
  const text = line.trim();
  if (!text) return [];
  if (text[0] !== "{") return [{ cls: "out-text", text }];
  let rec;
  try {
    rec = JSON.parse(text);
  } catch (err) {
    return summarizeTruncatedTranscript(text);
  }
  if (host === "grok") return decodeGrok(rec);
  if (host === "claude-code") return decodeClaudeCode(rec);
  if (host === "omp") return decodeOmp(rec);
  return [{ cls: "out-text", text }];
}

function decodeGrok(rec) {
  if (rec.type === "assistant") {
    const out = [];
    if (rec.content && rec.content.trim()) out.push({ cls: "out-msg", text: rec.content.trim() });
    for (const tc of rec.tool_calls || []) {
      let args = tc.arguments;
      if (typeof args === "string") {
        try { args = JSON.parse(args); } catch (err) { args = null; }
      }
      out.push(toolLine(tc.name, args));
    }
    return out;
  }
  if (rec.type === "tool_result") return [resultLine(blockText(rec.content))];
  if (rec.type === "user") return [{ cls: "out-user", text: "user: " + clip(firstLine(blockText(rec.content)), 160) }];
  if (rec.type === "system") return [{ cls: "out-meta", text: "system: " + clip(firstLine(blockText(rec.content)), 160) }];
  // reasoning and every other record is the host's interior, not the
  // session's printed line.
  return [];
}

function decodeClaudeCode(rec) {
  if (rec.type !== "assistant" && rec.type !== "user") return [];
  const msg = rec.message || {};
  const blocks = Array.isArray(msg.content)
    ? msg.content : [{ type: "text", text: msg.content }];
  const out = [];
  for (const b of blocks) {
    if (!b) continue;
    if (b.type === "text" && b.text && b.text.trim()) {
      out.push(rec.type === "user"
        ? { cls: "out-user", text: "user: " + clip(b.text.trim(), 240) }
        : { cls: "out-msg", text: b.text.trim() });
    } else if (b.type === "tool_use") {
      out.push(toolLine(b.name, b.input));
    } else if (b.type === "tool_result") {
      out.push(resultLine(blockText(b.content), b.is_error));
    }
  }
  return out;
}

function decodeOmp(rec) {
  if (rec.type !== "message") return [];
  const msg = rec.message || {};
  if (msg.role === "toolResult") return [resultLine(blockText(msg.content), msg.isError)];
  const blocks = Array.isArray(msg.content)
    ? msg.content : [{ type: "text", text: msg.content }];
  const out = [];
  for (const b of blocks) {
    if (!b) continue;
    if (b.type === "text" && b.text && b.text.trim()) {
      out.push(msg.role === "user"
        ? { cls: "out-user", text: "user: " + clip(b.text.trim(), 240) }
        : { cls: "out-msg", text: b.text.trim() });
    } else if (b.type === "toolCall") {
      out.push(toolLine(b.name, b.arguments));
    }
  }
  return out;
}

function toolResultsText(items) {
  if (items.length === 1) return items[0].text;
  const statuses = items.map((item) => item.status || "ok");
  const counts = new Map();
  for (const status of statuses) counts.set(status, (counts.get(status) || 0) + 1);
  let reading;
  if (statuses.every((status) => status === "ok")) reading = "exit 0";
  else if (counts.size === 1) reading = statuses[0] === "failed" ? "failed" : statuses[0];
  else reading = Array.from(counts, ([status, count]) =>
    `${count} ${status === "ok" ? "exit 0" : status}`).join(", ");
  return `${items.length} tool results · ${reading}`;
}

// Fold first, then take the last six logical rows. A missing record clock
// returns null: the caller keeps the untimed legacy view instead of fabricating
// a time. Recorded host artifacts supply the times for the live snapshot.
function logicalOutputRows(lines, host, events) {
  if (!lines.length) return [];
  const times = lines.map((line) => transcriptLineTime(line, host));
  if (times.some((time) => Number.isNaN(time))) return null;
  const parts = [];
  const roads = detailRoads(events || []);
  const marks = transcriptRoadMarks(events || [], lines, host);
  const addRoad = (ev) => {
    const road = roads.get(ev.seq);
    parts.push({ cls: "out-road", kind: "other", time: Date.parse(ev.ts),
      text: road ? road.word + (road.cause ? ` · ${road.cause}` : "") : "restart" });
  };
  for (let n = 0; n < lines.length; n += 1) {
    for (const ev of marks.get(n) || []) addRoad(ev);
    for (const part of decodeTranscript(lines[n], host)) {
      parts.push({ ...part, kind: part.kind || "other", time: times[n] });
    }
  }
  for (const ev of marks.get(lines.length) || []) addRoad(ev);
  const folded = [];
  for (const part of parts) {
    if (part.kind !== "tool_result") {
      folded.push(part);
      continue;
    }
    const prior = folded[folded.length - 1];
    if (prior && prior.kind === "tool_result") {
      prior.items.push(part);
      prior.cls = prior.items.some((item) => item.status !== "ok") ? "out-bad" : "out-ok";
      prior.text = toolResultsText(prior.items);
    } else {
      folded.push({ ...part, items: [part], text: toolResultsText([part]) });
    }
  }
  return folded.slice(-6);
}

function outputRow(part) {
  const d = new Date(part.time);
  const row = el("div", "line " + part.cls);
  row.appendChild(el("span", "out-ts t3",
    `${pad2(d.getHours())}:${pad2(d.getMinutes())}`));
  row.appendChild(document.createTextNode(" " + plainOutputText(part.text)));
  row.dataset.time = String(part.time);
  return row;
}

// --- The poll gates (SPEC-047 M10) -----------------------------------
// The two cadences the page owns, each behind one arm/disarm pair, so the
// stream's two handlers are the only place their state changes.

let boardTimer = null;

// armBoardPoll runs the board's cadence: one read now, then one per 5 s. The
// immediate read matters on a stream drop, when the page is already stale.
function armBoardPoll() {
  if (boardTimer) clearInterval(boardTimer);
  refreshBoard();
  boardTimer = setInterval(refreshBoard, 5000);
}

// armOutputPoll arms the transcript tail poll under the bounds the poll owns:
// the pane open, the run unfinished (SPEC-045 AC3). The journal stream disarms
// it while it is connected, and a stream error arms it again (SPEC-047 M10).
function armOutputPoll() {
  stopOutputPoll();
  if ($("detail").hidden || !selectedRun) return;
  // A terminal run has no transcript left to follow: the poll is bounded by
  // the pane being open and the run being unfinished (SPEC-045 AC3).
  if (detailRun && TERMINAL_STATES.includes(stateKey(detailRun.state))) return;
  outputTimer = setInterval(async () => {
    if ($("detail").hidden || !selectedRun) {
      stopOutputPoll();
      return;
    }
    if (detailRun && TERMINAL_STATES.includes(stateKey(detailRun.state))) {
      stopOutputPoll();
      return;
    }
    await pollOutput(selectedRun);
  }, OUTPUT_POLL_MS);
}

function stopOutputPoll() {
  if (outputTimer) {
    clearInterval(outputTimer);
    outputTimer = null;
  }
}

// --- The operator actions ------------------------------------------
// Stop, Resume, Retry ride POST /v1/runs/{run}/<verb>. CDT-870 AC7 (amending
// CDT-811 AC2): the action row is the operator's verb row, so every verb it
// ships is present and visible — a verb the run's state, host, or budget
// cannot take renders DISABLED and names its reason, as its title and as visible
// text beside the row. The detail header's buttons and the decision pane's cards
// ride this one table; a stalled run is gated as halted (CDT-697 AC5).
const RESUME_AVAILABLE = "Resume: Available";
const RESUME_NOT_AVAILABLE = "Resume: Not available";

function resumeAvailability(r) {
  return allowedActionsFor(r).some((a) => a.verb === "resume") ? RESUME_AVAILABLE : RESUME_NOT_AVAILABLE;
}

const ACTIONS = [
  // Stop admits every non-terminal state, including new (the release-watch
  // episode shape), suspended and every named halt; repeating an operator halt
  // is idempotent (CDT-920 AC6). Terminal states stay refused. The parked and
  // stalled folds retain their surface contracts (SPEC-044 CDT-731 AC7,
  // SPEC-045 M4, CDT-763-F3 T4).
  { id: "action-stop", verb: "stop", from: ["new", "running", "claimed", "suspended", "halted", "stopped"], parkedHaltToo: true, stalledHaltToo: true, body: {} },
  // A parked run is an operator's own park, so the operator's verbs ride it:
  // Suspend ends a live run (SPEC-054 AC1), and Resume is the park's only way
  // out (AC2) — the same attempt, the same session, loaded back over the
  // host's ACP session/load route, which the matrix gate keeps.
  { id: "action-suspend", verb: "suspend", from: ["running"], body: {} },
  // Resume is not valid from the parked halt (SPEC-044 CDT-731 AC7): the
  // workflow_halt budget stays 0, so the Chief's resume gate always refuses
  // it there — the recovery path is the correction's resume (AC3), the
  // steer box beside the decision cards.
  { id: "action-resume", verb: "resume", from: ["halted", "suspended"], needsResumeRoute: true, exceptParkedHalt: true, body: {} },
  // CDT-763-F2 (driver item R4, ruling T5.6 — the wave's ONE sanctioned
  // ship-gate byte change, mutation-proven): the run the operator stopped
  // waits on them for its fresh attempt, so Retry admits the stopped state.
  // CDT-811 AC1: the same row carries the budget verdict, so the halt that has
  // spent its retries never offers a live Retry on any surface.
  { id: "action-retry", verb: "retry", from: ["failed", "halted", "stopped"], refusesSpentBudget: true, body: {} },
];

// verbReasons is the action row's visible reason line (CDT-870 AC7): the gate's
// fold writes the gate verbs, the pane's Answer fold writes its own verb, and
// the row paints the pair in the order the operator reads it.
const VERB_WORDS = {
  answer: "Answer", stop: "Stop", resume: "Resume",
  suspend: "Suspend", retry: "Retry",
};
const VERB_REASON_ORDER = ["answer", "stop", "resume", "suspend", "retry"];
const verbReasons = new Map();

function setVerbReason(verb, reason) {
  if (reason) verbReasons.set(verb, reason);
  else verbReasons.delete(verb);
  paintVerbReason();
}

// paintVerbReason prints the row's ONE reason (SPEC-064 ### CDT-904 AC10,
// amending SPEC-056 ### CDT-870 AC7). The verbs a run's state, host, and budget
// refuse share one reading, so that reading prints once — the same sentence
// beside every verb is the defect this amends. The row carries no reason at all
// when the state already makes it clear (a terminal run's verb row is dark, and
// the state badge above it says why).
function paintVerbReason() {
  const seen = [];
  for (const verb of VERB_REASON_ORDER) {
    const reason = verbReasons.get(verb);
    if (reason && !seen.includes(reason)) seen.push(reason);
  }
  $("verb-reason").textContent = seen.length ? seen[0] : "";
}

// gateActions lands the row's verdict. DRIVER-RULING-904-RENDER-1 (D4) re-cuts
// CDT-870 AC7 and SPEC-064 AC10: the row shows ONLY the actions the run's state,
// the host's route, and the retry budget allow. A verb the state cannot take is
// absent, not a dark button wearing a validation sentence — a stopped run's row
// is Retry alone, and the row prints no reason before the operator acts. The
// refusal a POST answers stays the API's own verbatim line (`#detail-refusal`),
// which is a reply to an action, never a warning ahead of one.
function gateActions(detail) {
  const state = detail ? gateState(detail) : "";
  const terminal = !!detail && TERMINAL_STATES.includes(stateKey(detail.state));
  const stopped = isStoppedByYou(detail);
  verbReasons.clear();
  for (const action of ACTIONS) {
    const btn = $(action.id);
    // Before the read lands the row has no verdict to show: no verb, no reason.
    if (!state) {
      btn.hidden = true;
      btn.disabled = true;
      btn.title = "";
      continue;
    }
    const parked = !terminal && parkedHaltRow(state, detail.halt);
    // stalledHalt is the stall the operator owes an answer for: the run the
    // journal halted with reason "stalled", and the run the checks reading
    // stalls — gateState's fold, which carries no halt record (CDT-697 AC5,
    // CDT-763-F3 ruling T4).
    const stalledHalt = !terminal && state === "halted"
      && (!detail.halt || detail.halt.reason === STALLED_HALT);
    let allowed = stopped ? action.verb === "retry" : (action.from.includes(state)
      || (action.parkedHaltToo && parked)
      || (action.stalledHaltToo && stalledHalt));
    if (allowed && action.exceptParkedHalt && parked) {
      allowed = false;
    }
    // The host's capability matrix is the resume route's own gate, and the
    // retry budget is the row's (CDT-811 AC1): a verb they refuse is not an
    // action this run can take, so it leaves the row.
    if (allowed && action.needsResumeRoute && detail.resume_supported !== true) {
      allowed = false;
    }
    if (allowed && action.refusesSpentBudget && retryBudgetSpent(detail)) {
      allowed = false;
    }
    btn.hidden = !allowed;
    btn.disabled = !allowed;
    btn.title = "";
  }
  // Answer is the pane's verb (CDT-813 AC3), and its gate is isGateHalt —
  // renderDetailAnswer owns its visibility.
  if (!state) {
    $("action-answer").hidden = true;
    $("action-answer").disabled = true;
  }
  paintVerbReason();
}

// CDT-870 AC7 retires the pane's refused-Resume reading (CDT-763-C10 ruling J4,
// as CDT-811 AC2 narrowed it): the reading un-hid one verb the settled gate
// refused on a halt. The overlay's action row states that reading for every
// verb, in every state — gateActions renders each one visible, disabled, and
// titled with its reason, and the row's own reason line prints it. The
// decision cards, the drawer, and the Console keep their shipped readings.

// ANSWER_STEER_HINT words the detail header's Answer verb: the note the page's
// steer box carries IS the gate's answer, so the button moves the caret there
// and posts nothing itself.
const ANSWER_STEER_HINT = "Write the answer in the steer note below, then send it.";

// renderDetailAnswer leads a gate halt's action row with Answer (SPEC-045
// ### CDT-813 AC3): the Today card already recommends Answer for this state
// (CDT-809 AC3), so the two screens read the operator the same way. Answer is
// the pane's verb, never a gate verb (CDT-809 AC3), so it rides no ACTIONS row
// and gates on the pane's own reading, isGateHalt. DRIVER-RULING-904-RENDER-1
// (D4): a run that waits on no gate answer shows no Answer verb and no
// "answer is not valid from <state>" sentence — the row states the actions the
// run can take, and nothing else.
function renderDetailAnswer(detail) {
  const btn = $("action-answer");
  const gate = isGateHalt(detail);
  btn.hidden = !gate;
  btn.disabled = !gate;
  btn.title = gate ? ANSWER_STEER_HINT : "";
  setVerbReason(ANSWER, "");
}

// detailFillVerb is the detail header's one fill reading: the verb that wears the
// artboard's fill — its primary style. A gate halt answers, so Answer carries it
// (SPEC-045 ### CDT-809 AC3); every other run keeps the constructive verb's fill
// (CDT-763-F3 ruling L2/T18).
function detailFillVerb(r) {
  return isGateHalt(r) ? ANSWER : "resume";
}

// renderDetailVerbFill keeps one filled verb in the detail header (SPEC-045
// ### CDT-813 AC3, the operator's ruling on the render review). The pane shows a
// refused Resume visible-and-disabled (ruling J4) and the fill rode the verb, so a
// gate halt's header painted Answer and Resume in the same primary style — the
// refused verb read as the run's action, the same defect CDT-811 AC2 closed for a
// running run. On a gate halt the fill moves to Answer alone and Resume wears the
// secondary bordered class, the look every non-primary verb in the header wears.
// The verb's gate verdict, label, order, and enabled state are untouched.
function renderDetailVerbFill(detail) {
  const fill = detailFillVerb(detail);
  for (const verb of [ANSWER, "resume"]) {
    // CDT-870 AC7 keeps every verb visible, so the fill rides the live verb
    // alone: a refused verb never wears the primary's fill.
    const btn = $("action-" + verb);
    btn.classList.toggle("p", verb === fill && !btn.disabled);
  }
}

// gateState names the state the action table reads for a run: the stalled fold
// applies — a run that waits on the operator is gated as halted, the states that
// carry resume and retry (CDT-697 AC5) — and so does the operator-halt fold, the
// same reading the board's bands and allowedActionsFor use. Without it a run the
// operator stopped read its journal state (suspended) and the row offered Resume
// beside the body's "Nothing resumes it" (DRIVER-RULING-904-RENDER-1, D4).
function gateState(r) {
  return isStalled(r) ? "halted"
    : (isStoppedByYou(r) ? "stopped" : stateKey(r.state));
}

function showRefusal(message) {
  const node = $("detail-refusal");
  node.textContent = message;
  node.hidden = false;
}

function hideRefusal() {
  $("detail-refusal").textContent = "";
  $("detail-refusal").hidden = true;
}

// postAction posts one operator verb for any run. The detail header's
// buttons and the decision pane's cards share this one call site: the
// gate table's verb names the endpoint (SPEC-045 AC7, CDT-674 AC1).
function postAction(runID, action) {
  return postJSON(`/v1/runs/${encodeURIComponent(runID)}/${action.verb}`, action.body);
}

async function runAction(action) {
  const runID = selectedRun;
  if (!runID) return;
  hideRefusal();
  say("you", `${action.verb[0].toUpperCase()}${action.verb.slice(1)} ${runID}`);
  const res = await postAction(runID, action);
  // The refusal is the API's verbatim typed message (SPEC-045 AC7).
  if (!res.ok) {
    showRefusal(`Refused (${res.status}): ${res.data.error || API_REFUSAL_FALLBACK}`);
    return;
  }
  if (action.verb === "retry") {
    say("chief", `Retried ${runID}: run ${res.data.run_id} started.`);
    await refreshBoard();
    await openDetail(res.data.run_id);
    return;
  }
  const done = action.verb === "stop"
    ? `Stopped ${runID}: the run is ${HALT_READINGS[res.data.halted] || HALT_FALLBACK_READING}.`
    : (action.verb === "suspend"
      ? `Suspended ${runID}: the runner ends at its next step and its slot is free.`
      : `Resumed ${runID} in place.`);
  say("chief", done);
  await refreshBoard();
  await refreshSelected();
}

for (const action of ACTIONS) {
  $(action.id).addEventListener("click", () => runAction(action));
}

// --- The Acknowledge verb (SPEC-045 ### CDT-888 AC4) ------------------
// openFailures is the served reading the Acknowledge control mounts on: the
// run's corrections the Chief serves as open (`open: true`) — a failed pair the
// operator has not acknowledged and that no progress has cleared. The open
// reading is the Chief's alone (AC2/AC4): the page ships no copy of the state,
// acknowledgment, and progress comparison, so a correction the served row marks
// cleared mounts nothing even while its state stays failed.
function openFailures(r) {
  if (!r || !Array.isArray(r.corrections)) return [];
  return r.corrections.filter((c) => c.open === true);
}

// ackControl is the page's one Acknowledge control: the row's small verb, absent
// for a run that carries no open pair. The Run detail mounts it in the action
// row and the Needs-you row appends it (AC4); a run whose pair the Chief serves
// acknowledged gets no node at all.
function ackControl(r, className) {
  if (!openFailures(r).length) return null;
  const btn = el("button", className, "Acknowledge");
  btn.type = "button";
  btn.dataset.run = r.run_id;
  btn.title = "Acknowledge the failed correction — it stays failed, the page stops asking";
  btn.addEventListener("click", () => postAcknowledge(r.run_id));
  return btn;
}

// postAcknowledge posts the run-level verb with the page's own body — none: the
// verb acknowledges every open pair of the run and answers their seqs (AC4). A
// refusal is the API's verbatim typed message, shown wherever the operator
// posted from; the board and the open detail refresh, and the refresh is what
// retires the control — the served pair then reads acknowledged.
async function postAcknowledge(runID) {
  hideRefusal();
  hideDecisionRefusal();
  say("you", `Acknowledge ${runID}`);
  const res = await postJSON(`/v1/runs/${encodeURIComponent(runID)}/acknowledge`, {});
  if (!res.ok) {
    const message = apiRefusal(res);
    showRefusal(message);
    showDecisionRefusal(message);
    return;
  }
  const seqs = Array.isArray(res.data.acknowledged) ? res.data.acknowledged : [];
  say("chief", seqs.length
    ? `Acknowledged ${runID}: ${seqs.length} failed correction${seqs.length === 1 ? "" : "s"}, `
      + "the run keeps its state."
    : `Nothing stands to acknowledge for ${runID}.`);
  await refreshBoard();
  await refreshSelected();
}

// The header's Answer verb is the pane's note flow on the run page (SPEC-045
// ### CDT-813 AC3): it opens nothing and posts nothing — it moves the caret to
// this page's steer box, whose note is the corrections verb the gate's answer
// rides (the same C9 verb the decision pane's Answer posts, CDT-809 AC3).
$("action-answer").addEventListener("click", () => {
  $("steer-text").focus();
});

// --- The Run a ticket dialog (SPEC-056 ### CDT-869) ------------------
// The page's one start-work overlay. The header verbs, the phone verb,
// ⌘K / Ctrl+K, and /runs?run=1 open it over whatever page is up, and it carries
// the fields the Console's command line had — workflow, tier, host, model,
// autopilot — as a form (AC1, AC4). It is the seam's body: openRunTicket and
// closeRunTicket (CDT-867 AC2) are its only openers, the body attribute is the
// one record of the open state, and the markup is static in index.html, so
// opening builds no node, loads no page, and changes no URL.

// RT_FIELDS is the form's field table, in the mockup's order (AC4): the field
// the route body carries and its chips, each a [value, label] pair. The values
// are the API's own vocabularies — workflow is chief.RunWorkflows, tier is the
// plugin parser's, host is the matrix's, model is the model-slug grammar's with
// the empty value the map default, autopilot is the plugin's token set plus the
// Chief's "off" for the absent flag. The Chief's seams are the gate: a chip is
// a picker over a closed set, never a second parser.
const RT_FIELDS = [
  { field: "workflow", pick: "orchestrate", words: [
    ["orchestrate", "orchestrate"], ["kickoff", "kickoff"],
    ["epic", "epic"], ["debug", "debug"]] },
  { field: "tier", pick: "standard", words: [
    ["light", "light"], ["standard", "standard"], ["full", "full"]] },
  { field: "host", pick: "grok", words: [
    ["grok", "grok"], ["claude-code", "claude"], ["omp", "omp"]] },
  { field: "model", pick: "", words: [
    ["", "tier-default"], ["opus", "opus"], ["sonnet", "sonnet"]] },
  { field: "autopilot", pick: "patch", words: [
    ["patch", "patch"], ["minor", "minor"], ["off", "off"], ["auto", "auto"],
    ["bare", "bare"], ["major", "major"], ["master", "master"]] },
];

// The dialog's copy, in one place: the empty list, the refusal, the success.
const RT_NO_MATCH = "No ticket matches what you typed.";
const RT_NO_TICKET = "Name a ticket to run it.";
const RT_NO_STORE = "The ticket store answers nothing — type the id to run it.";
const RT_CHILDREN = "Child tickets written; route each child when it is ready.";
// RT_FROM words the page the dialog opened over, in the mockup's own shape
// ("From Chat — the thread stays behind").
const RT_FROM = {
  triage: "From Needs you — the list stays behind",
  runs: "From Runs — the list stays behind",
  chat: "From Chat — the thread stays behind",
  summary: "From Today — the digest stays behind",
  detail: "From the run — it stays behind",
};
// RT_SUGGEST_CAP bounds the list the query answers: the dialog is a picker, and
// a hundred rows is a page, not a suggestion list.
const RT_SUGGEST_CAP = 12;

// The dialog's own state. The suggestions are one read per page load, the
// highlight and the matched rows ride the current query, and the opener is the
// control focus returns to when the dialog closes (AC6).
let rtTickets = [];
let rtTicketsRead = false;
let rtShown = [];
let rtIndex = 0;
let rtOpener = null;
let rtFromQuery = false;
let rtToastRun = "";

// rtGroup is a field's chip group; rtChips its chips in the table's order.
function rtGroup(field) {
  return document.querySelector(`.rt-ch[data-field="${field}"]`);
}

function rtChips(field) {
  return Array.from(rtGroup(field).querySelectorAll("[role='radio']"));
}

// rtPick reads a field's chosen value from its aria state — the DOM is the one
// record of the form, so a chip's mark and the value the route posts can never
// disagree.
function rtPick(field) {
  const on = rtChips(field).find((c) => c.getAttribute("aria-checked") === "true");
  return on ? on.dataset.value : "";
}

// rtChoose marks one chip and its aria state, and refreshes the preview.
function rtChoose(field, value) {
  for (const chip of rtChips(field)) {
    const on = chip.dataset.value === value;
    chip.setAttribute("aria-checked", String(on));
    chip.tabIndex = on ? 0 : -1;
    chip.classList.toggle("p", on);
  }
  rtSync();
}

// rtCompose previews the premise the picks compose, in the Chief's own pinned
// order (SPEC-046 M2): the Surface, the id, --tier, --autopilot. The dialog
// names the workflow, so the Chief composes exactly this line; the model and
// the host ride the run, never the command.
function rtCompose() {
  const id = $("rt-ticket").value.trim();
  if (!id) return "Pick a ticket to compose the premise.";
  const parts = [`/${rtPick("workflow")}`, id];
  const tier = rtPick("tier");
  if (tier) parts.push(`--tier=${tier}`);
  const token = rtPick("autopilot");
  if (token === "bare") parts.push("--autopilot");
  else if (token && token !== "off") parts.push(`--autopilot=${token}`);
  return parts.join(" ");
}

function rtSync() {
  $("rt-preview").textContent = rtCompose();
}

// rtBuildChips fills the five groups from the table, in the page's boot.
function rtBuildChips() {
  for (const row of RT_FIELDS) {
    const group = rtGroup(row.field);
    group.replaceChildren();
    row.words.forEach(([value, label]) => {
      const chip = el("button", "b rt-chip");
      chip.type = "button";
      chip.setAttribute("role", "radio");
      chip.dataset.value = value;
      chip.textContent = label;
      chip.addEventListener("click", () => rtChoose(row.field, value));
      group.appendChild(chip);
    });
    rtChoose(row.field, row.pick);
  }
}

// rtSay renders one line in the dialog's status region (AC7): the route's
// answer, refused or routed, with its state on the element for the style.
function rtSay(state, text) {
  const box = $("rt-status");
  box.dataset.state = state;
  box.textContent = text;
  box.hidden = !text;
}

// --- The suggestions (AC3) --------------------------------------------
// The list is served data: GET /v1/tickets, read once per page load, and the
// page holds no ticket list of its own. A read that fails is the empty store,
// and the field stays typeable — the form submits whatever id the operator
// names.

async function rtReadTickets() {
  if (rtTicketsRead) return;
  rtTicketsRead = true;
  try {
    const d = await getJSON("/v1/tickets");
    rtTickets = Array.isArray(d.tickets) ? d.tickets : [];
  } catch (err) {
    rtTickets = [];
  }
  rtSuggest();
}

// rtMatches filters the served items on the query, case-insensitively on the
// id and the title (AC3). An empty query lists nothing: the field is the
// operator's own until they name something.
function rtMatches(query) {
  const q = query.trim().toLowerCase();
  if (!q) return [];
  const out = [];
  for (const t of rtTickets) {
    const id = String(t.id || "");
    const title = String(t.title || "");
    if (`${id} ${title}`.toLowerCase().includes(q)) out.push({ id, title, state: String(t.state || "") });
    if (out.length >= RT_SUGGEST_CAP) break;
  }
  return out;
}

// rtSuggestRow is one option: the state icon (the page's one colour, AC10),
// the id, the title, and the store's own state word.
function rtSuggestRow(t, index) {
  const row = el("button", "rt-opt");
  row.type = "button";
  row.id = `rt-opt-${index}`;
  row.dataset.conf = "rt-item";
  row.setAttribute("role", "option");
  row.setAttribute("aria-selected", String(index === rtIndex));
  row.classList.toggle("rt-active", index === rtIndex);
  const icon = iconNode(STATE_ICON[runStateIconKey(t.state)]);
  if (icon) row.appendChild(icon);
  row.appendChild(el("span", "rt-opt-id mono", t.id));
  row.appendChild(el("span", "rt-opt-title", t.title));
  row.appendChild(el("span", "rt-opt-state", t.state));
  // A row is pressed, never focused: a real mousedown moves the focus to the
  // button, the field blurs, and the list is gone before mouseup — so the click
  // lands on nothing and the accept never runs. The field keeps the focus and
  // the click lands (AC3).
  row.addEventListener("mousedown", (ev) => ev.preventDefault());
  row.addEventListener("click", () => rtAcceptRow(t));
  return row;
}

// runStateIconKey maps the store's own state word onto the page's icon set, so
// a suggestion wears the same mark a run row wears. An unknown word is the
// queued mark: the store's states are its own vocabulary, not the journal's.
function runStateIconKey(state) {
  const word = state.trim().toLowerCase();
  if (word.includes("progress") || word.includes("started")) return "running";
  if (word.includes("review")) return "running";
  if (word.includes("halt")) return "halted";
  if (word.includes("block") || word.includes("stall")) return "stalled";
  if (word.includes("done") || word.includes("closed") || word.includes("ship")) return "done";
  return "queued";
}

function rtHideSuggest() {
  const box = $("rt-suggest");
  box.hidden = true;
  box.replaceChildren();
  rtShown = [];
  $("rt-ticket").setAttribute("aria-expanded", "false");
  $("rt-ticket").setAttribute("aria-activedescendant", "");
}

function rtSuggest() {
  const box = $("rt-suggest");
  const query = $("rt-ticket").value;
  rtShown = rtMatches(query);
  if (!query.trim()) {
    rtHideSuggest();
    return;
  }
  box.hidden = false;
  box.replaceChildren();
  if (!rtShown.length) {
    // One plain-language line, and no row to accept (AC3).
    box.appendChild(el("p", "rt-none",
      rtTickets.length ? RT_NO_MATCH : RT_NO_STORE));
    $("rt-ticket").setAttribute("aria-expanded", "true");
    $("rt-ticket").setAttribute("aria-activedescendant", "");
    return;
  }
  if (rtIndex >= rtShown.length) rtIndex = 0;
  rtShown.forEach((t, i) => box.appendChild(rtSuggestRow(t, i)));
  $("rt-ticket").setAttribute("aria-expanded", "true");
  $("rt-ticket").setAttribute("aria-activedescendant", `rt-opt-${rtIndex}`);
}

function rtMoveSuggestion(delta) {
  if (!rtShown.length) return;
  rtIndex = (rtIndex + delta + rtShown.length) % rtShown.length;
  rtSuggest();
  const active = document.getElementById(`rt-opt-${rtIndex}`);
  if (active) active.scrollIntoView({ block: "nearest" });
}

// rtAcceptRow writes the accepted ticket into the field and puts the list away
// (AC3: ↵ accepts). The list leaves because its work is done — a list that
// stayed open would take the next ↵ for itself and the form would never submit.
// The preview follows the field.
function rtAcceptRow(t) {
  if (!t) return;
  $("rt-ticket").value = t.id;
  rtIndex = 0;
  rtHideSuggest();
  rtSync();
  $("rt-ticket").focus();
}

// --- Open and close ---------------------------------------------------

// rtOpen shows the dialog over the page that is up. Focus moves to the ticket
// field (AC1); the page behind keeps its scroll, its filter, and its DOM.
function rtOpen() {
  const backdrop = $("run-ticket-backdrop");
  if (!backdrop.hidden) return;
  rtOpener = document.activeElement;
  rtFromQuery = runTicketWanted(splitURL(currentURL()).params);
  $("rt-from").textContent = RT_FROM[document.body.dataset.view]
    || "From this page — it stays behind";
  rtSay("", "");
  rtSuggest();
  backdrop.hidden = false;
  rtReadTickets();
  $("rt-ticket").focus();
}

// rtClose hides the dialog. It writes no history entry and navigates nothing:
// a dialog opened through ?run=1 clears that one parameter with replaceState
// (AC2), and every other open leaves the page's URL exactly as it was. Focus
// returns to the control that opened the dialog (AC6).
function rtClose() {
  const backdrop = $("run-ticket-backdrop");
  if (backdrop.hidden) return;
  backdrop.hidden = true;
  rtHideSuggest();
  rtClearRunParam();
  if (rtOpener && rtOpener.focus) rtOpener.focus();
  rtOpener = null;
  rtFromQuery = false;
}

function rtClearRunParam() {
  if (!rtFromQuery) return;
  // The URL's own paint writes no history (SPEC-050 D3), and the open state it
  // lands on is the URL's: a boot or a Back step that opens the dialog leaves
  // ?run=1 in the bar, and the operator's close is what clears it (AC2).
  if (routingFromURL) return;
  const at = splitURL(currentURL());
  if (!at.params.has("run")) return;
  at.params.delete("run");
  const url = at.path + (at.params.toString() ? `?${at.params}` : "");
  // replaceState, never pushState: the open state is not a place in history,
  // and the write replaces the entry the redirect wrote (AC2). A file://
  // origin refuses it, as writePath's does; the page keeps its URL there.
  try {
    history.replaceState(history.state || {}, "", url);
  } catch (err) {
    return;
  }
}

// rtToggleTheme is the page's theme verb, carried over from the retired
// overlay that owned it (CDT-763-C5 ruling E2): the rail keeps no theme
// control, so the dialog's footer does, on the same guarded pair. The verb
// flips the theme; rtThemeLabel is the one writer of the verb's own words.
function rtToggleTheme() {
  const dark = !document.body.classList.contains("dark");
  applyTheme(dark);
  rememberTheme(dark);
  rtThemeLabel();
}

function rtThemeLabel() {
  const label = document.body.classList.contains("dark")
    ? "Switch to the light theme" : "Switch to the dark theme";
  for (const button of document.querySelectorAll("#rt-theme, [data-mockup-action='ticket-theme']")) {
    button.textContent = label;
  }
}

// --- The toast (AC5) --------------------------------------------------

function rtShowToast(text, runID) {
  rtToastRun = runID || "";
  $("rt-toast-text").textContent = text;
  $("rt-toast-open").hidden = !rtToastRun;
  $("rt-toast").hidden = false;
}

function rtHideToast() {
  $("rt-toast").hidden = true;
  rtToastRun = "";
}

// --- The route (AC4, AC5, AC7) ----------------------------------------
// The dialog posts the page's one route verb: POST /v1/route with kind and
// ticket_id, the picked fields, and nothing else. A refusal renders the API's
// own words with its status and keeps the form (AC7); a success composes the
// toast and refreshes the lists the run belongs to (AC5).

// rtResultText is the route's answer in the Chief's own words: the run the
// route started (or the child tickets it wrote), the model that carries it with
// its source, and the composed command (AC7). One writer: the status region and
// the toast both read this sentence, so the page never says it twice.
function rtResultText(r) {
  const model = r.model ? ` Model ${r.model} (${r.model_source}).` : "";
  const ran = r.command ? ` The Chief runs ${r.command}.` : "";
  const outcome = r.run_id ? `Run ${r.run_id} started.` : RT_CHILDREN;
  return `${outcome}${model}${ran}`;
}

$("rt-form").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const id = $("rt-ticket").value.trim();
  // An empty ticket submits nothing (AC3).
  if (!id) {
    rtSay("empty", RT_NO_TICKET);
    $("rt-ticket").focus();
    return;
  }
  const body = {
    kind: "ticket",
    ticket_id: id,
    workflow: rtPick("workflow"),
    tier: rtPick("tier"),
    host: rtPick("host"),
    autopilot: rtPick("autopilot"),
  };
  // The tier default posts no model: the Model map's answer stands.
  const model = rtPick("model");
  if (model) body.model = model;
  $("rt-run").disabled = true;
  let res = null;
  try {
    res = await postJSON("/v1/route", body);
  } catch (err) {
    // A POST that never answers is the page's own refusal, in the same region
    // as the Chief's: the form stays, Run wakes up, and the line names the
    // failure (AC7).
    rtSay("refused", `Refused (0): the Chief answered nothing (${err.message})`);
    $("rt-run").disabled = false;
    return;
  }
  $("rt-run").disabled = false;
  if (!res.ok) {
    // The refusal is the API's own text, verbatim, with its status (AC7). The
    // dialog stays open, the form stays as it was, and no toast appears.
    rtSay("refused", `Refused (${res.status}): ${res.data && res.data.error
      ? res.data.error : "the Chief answered no reason"}`);
    return;
  }
  const r = res.data || {};
  // One sentence, two readers: the status region answers inside the dialog and
  // the toast carries the same words out of it (AC5, AC7).
  const words = rtResultText(r);
  rtSay("routed", words);
  rtClose();
  rtHideToast();
  rtShowToast(words, r.run_id);
  // The new run belongs in the lists the page shows: one board read, no view
  // change, no scroll write (AC5).
  await refreshBoard();
});

// --- The Chat view (CDT-763-F2, chief-linear chat.html) --------------
// The chat view, per the chief-linear chat artboard: the page's one
// conversation thread — every verb the page posts reports here — over a
// composer whose message reaches a run through the corrections verb. The
// run a message names rides its own card, and the card opens the board's
// shared drawer or the run page (AC3) — no second drawer, no second gate.

// chatRunCard is the thread's run answer: the key line over the run's state,
// with the run page one click beside it. CDT-763-F3 ruling T8 retires the
// drawer trigger: the chat view ships no drawer, so both triggers open the run
// page. A run the journal no longer serves carries no card.
function chatRunCard(runID) {
  const r = runs.find((x) => x.run_id === runID);
  if (!r) return null;
  const card = el("div", "chat-run-card");
  const open = el("button", "chat-card-open");
  open.type = "button";
  open.setAttribute("aria-controls", "detail");
  open.appendChild(el("strong", "", runKey(r)));
  open.appendChild(el("span", "chat-card-state", r.ticket
    ? boardStateText(r) : factLine([runSubjectLine(r), boardStateText(r)])));
  open.addEventListener("click", () => openDetail(r.run_id));
  card.appendChild(open);
  const page = el("button", "chat-card-page");
  page.type = "button";
  page.textContent = "Open the run page";
  page.addEventListener("click", () => openDetail(r.run_id));
  card.appendChild(page);
  return card;
}

// CDT-715-C6c ruling (b): the thread opens once per page load. The seed is
// chief-only: authored operator words are fabrication. The words are the
// console-bar fact class (factLine), the runs' own ids and the board's state
// words. CDT-753-C6 ruling (R5) keeps that rule: the thread's own rows, the
// operator's included, arrive as journal records through GET /v1/chat, and the
// page authors only the urgency head's reading.
let chatSeeded = false;

// renderChatContext fills the column beside the thread (CDT-872 AC1,
// chief-journey chat.html): the runs the thread mentions, as chips, over the
// node's facts. Chat ships no runs list at all — the column names no list: its
// chips are the thread's own references and its rows are facts about the node.
// Each chip is a run link: a plain click opens the shipped CDT-870 overlay over
// Runs through `openDetail`, and Close, Esc, and Back hand the Chat page back
// with its thread and its scroll (the overlay's own return law, `detailReturn`).
function renderChatContext(rows) {
  const byID = new Map(rows.map((r) => [r.run_id, r]));
  const host = $("chat-mentions");
  host.replaceChildren();
  const mentioned = chatMentionOrder
    .map((id) => byID.get(id))
    .filter((r) => !!r);
  if (!mentioned.length) {
    host.appendChild(el("p", "empty", CHAT_MENTIONS_EMPTY));
  }
  for (const r of mentioned) host.appendChild(chatRunChip(r));
  renderChatNodeFacts(rows);
}

// CHAT_MENTIONS_EMPTY words the column's absence: a thread that names no run
// shows the absence, never a placeholder row (the D3 rule).
const CHAT_MENTIONS_EMPTY = "This thread names no run yet.";

// chatMentionOrder is the thread's mention list in the order the thread speaks
// the runs: the ids the thread's rows named, first mention first. The seed
// fills it through chatMention() from the journal's own rows — authored
// references are fabrication, so only a run the thread actually named is a
// chip.
let chatMentionOrder = [];

function chatMention(runID) {
  if (!runID || chatMentionOrder.includes(runID)) return;
  chatMentionOrder.push(runID);
}

// chatRunChip is one mention: the artboard's bordered chip (chat.html's .run) —
// the run's state icon, its key, and its gate or state word — over the run's
// own path. It is a real link (`runLink`: /runs/<id>), so the browser's own
// open-in-tab keeps working and a plain click rides the page's opener.
function chatRunChip(r) {
  const chip = runLink("chat-chip", r.run_id);
  conf(chip, 'data-conf="chat-run-chip"');
  chip.dataset.state = runStateKey(r);
  const icon = stateIconNode(r);
  conf(icon, 'data-conf="run-status-dot"');
  chip.appendChild(icon);
  chip.appendChild(el("span", "chat-chip-key", runKey(r)));
  const why = chatChipWhy(r);
  // A chip with no tail paints its key alone — an empty tail cell is a gap,
  // not a word.
  if (why) chip.appendChild(el("span", "chat-chip-why", why));
  return chip;
}

// chatChipWhy words the chip's tail: the gate a halted run stopped at, the
// phase a live run is in, and the state word for everything else — the
// artboard's three chips read "plan-approve", "stopped", "ship".
//
// Ticketless chips carry their derived title and real state; ticketed chips
// use the halt reason, phase, or state word.
function chatChipWhy(r) {
  if (!r.ticket) return factLine([ticketlessTitle(r), stateForm(r, "triage")]);
  const k = runStateKey(r);
  if (isHaltKey(k) && r.halt && r.halt.reason) {
    return haltReasonWords(r.halt.reason);
  }
  return phaseOrElse(r, () => chatStateWord(r));
}

// renderChatNodeFacts fills the column's fact list from served reads only: the
// hosts its runs ride, the slot ledger's grant count, and the models in play.
// A fact the page has no value for leaves the list (factLine's law, `pair`'s
// guard).
//
// CDT-904 AC13: the node is named once. Its word is the column's heading, and
// the served hostname rides that heading as its value — the list below carries
// no second "Node" row beside the heading that already says it.
function renderChatNodeFacts(rows) {
  const dl = $("chat-node-facts");
  dl.replaceChildren();
  // D7: the node is one row of the same two-column grid every fact in the
  // column rides, so its label and value sit on the Hosts and Model columns.
  pair(dl, "Node", chiefdHostname);
  const hosts = [...new Set(rows.map((r) => r.host).filter(Boolean))]
    .map((h) => hostWord(h, "title"));
  pair(dl, "Hosts", hosts.join(" · "));
  pair(dl, "Slots", slotUseReading());
  const models = [...new Set(rows.map((r) => r.model).filter(Boolean))];
  pair(dl, "Model", models.join(" · "));
}

// The column's chips are the picks: a plain left click opens the run's overlay
// over Runs; every other click is the browser's (D4).
$("chat-mentions").addEventListener("click", (ev) => {
  const chip = ev.target.closest("a.chat-chip");
  if (!chip || !plainClick(ev)) return;
  ev.preventDefault();
  openDetail(chip.dataset.run);
});

// chatRunMeta words the card's facts line the way the artboard does
// (ChatFirst.html:47): the host's title word and the run's own age — the
// shared fact-line joiner (the C6 F4 pattern). The phase clause is dropped
// (CDT-763-C9 ruling I4, G2: the journal carries no phase). CDT-763-F2 (driver
// item R5, ruling T5.1): the spawn-slot waiter's meta names its order in the
// served slot ledger — "After CDT-672" (T20, the chief-linear copy authority) —
// where the state word stood; the no-holder fallback is spawnSlotReading's
// sentence. A fact the run carries no value for is absent from the line, never
// a placeholder (CDT-698-C2 AC3; the D3 amendment T5.2).
//
// CDT-763-F3 (QA P2, ruling G2/L1): the state word leaves this line. The row
// ends in its own state cell, so the rail prints one state word per row — the
// facts line that carried "omp · Stalled · 4m" beside that cell doubled it.
function chatRunMeta(r) {
  if (runStateKey(r) === "waiting") {
    return factLine([r.host ? hostWord(r.host, "title") : "",
      slotAfterReading(r) || spawnSlotReading(r)]);
  }
  return factLine([r.host ? hostWord(r.host, "title") : "",
    fmtAgeShort(r.last_heartbeat_ts)]);
}

// E1 (ruling 3e92aabf): the notice is the artboard's 3-part card (the
// chief-linear chat.html needs-you box) — its head, the run's own reading,
// and the verbs the gate allows. Every word is a reading the page already
// prints (the inbox title, the run's age, the decision question, the halt
// report's retry words, the gate table's verbs), so the card reads no new
// API and invents no sentence. The card rides the Chief's avatar the way
// the artboard's box does.
function noticeNarrative(r) {
  const parts = [decisionQuestion(r)];
  // CDT-904 recovery r3 (D3): the chat card's budget sentence rides a budget —
  // the halt that names none prints its question and its age, never "0 of 0".
  if (r.halt && r.halt.retry_budget > 0) {
    parts.push(`${r.halt.retry_remaining} of ${r.halt.retry_budget} retries left.`);
  }
  const age = fmtAge(r.last_heartbeat_ts);
  if (age) {
    const k = runStateKey(r);
    parts.push(`${k[0].toUpperCase()}${k.slice(1)} ${age}.`);
  }
  return parts.join(" ");
}

function noticeCard(r) {
  const li = el("li", "chief");
  li.setAttribute("aria-label", "Chief");
  const av = el("span", "chat-av", "C");
  av.setAttribute("aria-hidden", "true");
  li.appendChild(av);
  const card = el("div", "notice-card");
  card.dataset.run = r.run_id;
  conf(card, 'data-conf="notice-card"');
  li.appendChild(card);

  const head = el("div", "notice-head");
  head.dataset.state = runStateKey(r);
  head.appendChild(stateIconNode(r));
  // CDT-763-F4 (ruling T18, driver item CHAT: "card title shows the key once"):
  // the head is the artboard's two cells on one line — the key in t2 on the
  // row's own 400, the subject beside it (chief-linear today.html:13). The bold
  // key-and-title composite is retired; the clipped tail rides the cell's title.
  const who = el("span", "notice-who");
  who.appendChild(el("span", "notice-key", runKey(r)));
  who.appendChild(document.createTextNode(" "));
  who.appendChild(el("span", "notice-subject", runSubjectLine(r)));
  who.title = inboxTitle(r);
  head.appendChild(who);
  head.appendChild(el("span", "board-sp"));
  head.appendChild(el("span", "notice-age", fmtAgeShort(r.last_heartbeat_ts)));
  card.appendChild(head);

  card.appendChild(el("p", "notice-why", noticeNarrative(r)));

  const verbs = el("div", "notice-verbs");
  const ordered = surfaceVerbs(r);
  let stopDrawn = false;
  for (const a of ordered) {
    const c = CHOICES.find((x) => x.verb === a.verb);
    // The artboard's verb row, in the page's one G6 order (ruling T13, driver
    // item CHAT: "Resume, Retry, Show session output, Stop run last"): the
    // resume word is the primary, the stop word the ghost (T18), the rest
    // bordered, and the card's fixed "Show session output" slot sits between
    // the constructive verbs and the stop verb, which is drawn last. The card
    // shares the pane's stop word (ruling L9). The slot is fixed (L9): when
    // the gate admits no stop verb (a stopped head), the output affordance
    // still draws, before nothing.
    if (a.verb === "stop") stopDrawn = true;
    if (a.verb === "stop" || (!stopDrawn && a === ordered[ordered.length - 1])) {
      const out = el("button", "notice-verb b notice-open", "Show session output");
      out.type = "button";
      out.dataset.run = r.run_id;
      verbs.appendChild(out);
    }
    const look = a.verb === "stop" ? "notice-verb b g"
      : isFillVerb(a.verb) ? "notice-verb b p" : "notice-verb b";
    const chip = el("button", look,
      BOARD_ACT_LABELS[a.verb] || (c ? c.label : a.verb));
    chip.type = "button";
    chip.dataset.verb = a.verb;
    chip.dataset.run = r.run_id;
    verbs.appendChild(chip);
  }
  card.appendChild(verbs);

  $("thread").appendChild(li);
  $("thread").scrollTop = $("thread").scrollHeight;
  return li;
}

// CDT-753-C6 ruling (R5): the thread's rows are the journal's. GET /v1/chat
// carries the rows the operator's screen shows, in that order, and each lands
// through the page's own say() path, so the seeded notice sits at its
// chronological position among them. The notice row carries no words: the page
// builds it from the board's own rows. chiefd proper serves no /v1/chat, so an
// empty read keeps the seed the board rows give.
async function seedChatView() {
  renderChatContext(boardRows(runs));
  if (chatSeeded || !runs.length) return;
  chatSeeded = true;
  const ordered = boardRows(runs);
  const head = ordered[0];
  const sayNotice = () => noticeCard(head);
  let doc = null;
  try {
    doc = window.__live && typeof window.__live.lookup === "function"
      ? window.__live.lookup("/v1/chat") : window.__conf?.live?.docs?.["/v1/chat"] || null;
  } catch (_) { /* a local fixture read is optional */ }
  const rows = (doc && doc.messages) || [];
  if (!rows.length) {
    sayNotice();
    // The thread's one seeded line is a sentence, not a bare tail: a line of
    // `run_id · state` reaches the bubble as a chip and the words "· Completed"
    // (DRIVER-RULING-904-RENDER-1 D7).
    const done = ordered
      .filter((r) => TERMINAL_STATES.includes(stateKey(r.state))).pop();
    if (done) {
      say("chief", `The newest finished run is ${done.run_id} — `
        + `${boardStateText(done).toLowerCase()}.`);
    }
    renderChatContext(boardRows(runs));
    return;
  }
  for (const m of rows) {
    if (m.kind === "notice") { sayNotice(); continue; }
    say(m.author === "operator" ? "you" : "chief", m.text);
  }
  // The column is the thread's own reading: it paints after the rows that name
  // the runs, so the chips are the references the thread actually carries.
  renderChatContext(boardRows(runs));
}

// The notice card's verbs are the page's own verb path: an allowed action
// posts through the shared action call site and reports into the thread, and
// Open opens the run the card names (the phone card's path, CDT-698-C9 AC1).
$("thread").addEventListener("click", async (ev) => {
  // CDT-872 AC1: an inline chip in a bubble is a run reference — a plain click
  // opens the shipped overlay over Runs, and the overlay's return hands Chat
  // back with its thread and its scroll.
  const chip = ev.target.closest("a.chat-chip");
  if (chip) {
    if (!plainClick(ev)) return;
    ev.preventDefault();
    openDetail(chip.dataset.run);
    return;
  }
  const open = ev.target.closest("button.notice-open");
  if (open) {
    openDetail(open.dataset.run);
    return;
  }
  const act = ev.target.closest("button.notice-verb");
  if (!act || act.disabled) return;
  const r = runs.find((x) => x.run_id === act.dataset.run);
  if (!r) return;
  // Answer opens the pane's note flow and posts no gate verb (SPEC-045
  // ### CDT-809 AC3).
  if (act.dataset.verb === ANSWER) {
    openAnswerPane(r.run_id);
    return;
  }
  const action = allowedActionsFor(r).find((a) => a.verb === act.dataset.verb);
  if (action) await postChoiceAction(r, action);
});

// CHAT_NO_TARGET is the composer's own answer when the page names no run. It
// is the page's typed refusal, not the API's: nothing posts (CDT-763-F3 ruling
// T8, the wave's one invented behaviour for the chat).
const CHAT_NO_TARGET = "Nothing to steer: no run is selected and none waits on you.";

// chatTarget is the composer's implicit target (ruling T8): the run the page
// already picked, in the order the picks are made — the run page's selected
// run, the needs-you pick, the board's drawer pick — and the run at the head
// of the needs-you list when no pick is open. The needs-you head is the same
// guard the needs-you pane prints (inboxRows + waitsOnOperator).
function chatTarget() {
  if (selectedRun) return selectedRun;
  if (selectedDecision) return selectedDecision;
  if (boardPick) return boardPick;
  const list = inboxRows(runs).filter(waitsOnOperator);
  return list.length ? list[0].run_id : "";
}

// The composer posts the page's one body — a message, no host: the Chief
// derives the host itself, and a run it cannot derive one for answers its
// typed refusal into the thread (the CDT-695 surface, shown and not fixed).
// Ruling T8: the composer names no run of its own. Send is never disabled.
$("chat-composer").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const message = $("chat-message").value.trim();
  if (!message) return;
  const runID = chatTarget();
  if (!runID) {
    say("chief", CHAT_NO_TARGET);
    return;
  }
  say("you", `To ${runID}: ${message}`);
  const res = await postJSON(`/v1/runs/${encodeURIComponent(runID)}/corrections`,
    { message });
  // The refusal is the API's verbatim message, read null-body safe (the T6
  // class): an answer with no body must not throw here.
  const reply = say("chief", res.ok
    ? `Recorded for ${runID} — ${res.data.state}.`
    : apiRefusal(res));
  const card = chatRunCard(runID);
  if (card) reply.querySelector(".chat-copy").appendChild(card);
  $("chat-message").value = "";
});

// The composer's pills are the artboard's four starts. They open the Run a
// ticket dialog (CDT-869 AC1) with the workflow they name: an existing ticket
// rides /orchestrate, an epic plan rides /epic (SPEC-056 ### CDT-869 AC4).
$("chat-pills").addEventListener("click", (ev) => {
  const pill = ev.target.closest("button.chat-pill");
  if (!pill) return;
  openRunTicket();
  rtChoose("workflow", pill.dataset.kind === "epic" ? "epic" : "orchestrate");
});

// The steer note is the detail page's copy of the same C9 verb: a
// correction for the selected run, delivered at its next step boundary.
$("steer-form").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const message = $("steer-text").value.trim();
  if (!message || !selectedRun) return;
  say("you", `Steer ${selectedRun}: ${message}`);
  const res = await postJSON(`/v1/runs/${encodeURIComponent(selectedRun)}/corrections`,
    { message });
  if (!res.ok) {
    say("chief", `Refused (${res.status}): ${res.data.error || "unknown error"}`);
    return;
  }
  say("chief", `Recorded for ${selectedRun} — ${res.data.state}.`);
  $("steer-text").value = "";
});

// The acts row is the decision pane's one post (CDT-763-F3 ruling T5), and a
// typed note rides the C9 corrections verb FIRST: chiefd answers that read
// 202 {"state": "queued"} when the run resolves a host
// session, and 409 {"error": …} when it cannot address one
// (chief/chief.go Correct, chief/api.go statusOf — the run halted with no
// session id answers ErrNoSessionForSteer). A refusal surfaces verbatim and
// keeps the note in the box; the verb never posts behind it, so the note is
// never silently dropped.
$("decision-steer-form").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const runID = selectedDecision;
  const r = runs.find((x) => x.run_id === runID);
  if (!r) return;
  const message = $("decision-steer-text").value.trim();
  // CDT-871 AC4: Answer is the halt card's own verb — it posts the ruling and
  // the picked verb to the Chief's one answer write and no gate verb behind it.
  // chiefd journals the ruling as the run's correction on that write, so the
  // note is the answer and is never dropped.
  if (ev.submitter === $("decision-answer")) {
    await postAnswer(r, message, chosenAnswerVerb());
    return;
  }
  const chosen = $("decision-act").dataset.verb;
  // Answer is the gate halt's recommendation (SPEC-045 ### CDT-809 AC3): the
  // note IS the post, and no gate verb rides behind it — the correction is the
  // one path the workflow_halt budget of 0 leaves open (CDT-731 AC7). An empty
  // box is no answer, so the pane says so and posts nothing.
  if (chosen === ANSWER) {
    if (!message) {
      showDecisionRefusal(ANSWER_NOTE_MISSING);
      return;
    }
    say("you", `Answer ${runID}: ${message}`);
    const res = await postJSON(`/v1/runs/${encodeURIComponent(runID)}/corrections`,
      { message });
    if (!res.ok) {
      showDecisionRefusal(apiRefusal(res));
      return;
    }
    say("chief", `Recorded for ${runID} — ${res.data.state}.`);
    $("decision-steer-text").value = "";
    return;
  }
  if (message) {
    say("you", `Steer ${runID}: ${message}`);
    const res = await postJSON(`/v1/runs/${encodeURIComponent(runID)}/corrections`,
      { message });
    if (!res.ok) {
      showDecisionRefusal(apiRefusal(res));
      return;
    }
    say("chief", `Recorded for ${runID} — ${res.data.state}.`);
    $("decision-steer-text").value = "";
  }
  const action = allowedActionsFor(r)
    .find((a) => a.verb === chosen);
  if (action) await postChoiceAction(r, action);
});

// CDT-904 R5: the board drawer and its composer are gone — the list row opens
// the run detail overlay, whose own steer note is the page's one composer.

// ticketGroupKey is the runs list's freshest-attempt group key (CDT-789 AC5):
// the ticket the journal carries, and the run id alone where it carries none.
// "probe" and "ad hoc" word a kind of run, not one run, so the key cell's word
// cannot group a ticket's attempts.
function ticketGroupKey(r) {
  return r.ticket || r.run_id;
}


// The lifecycle graph (GET /v1/graph) retired with CDT-763-F3 ruling T9: it
// rode the console's "Details" fold, and the driver named that trigger a stray
// link. With the trigger gone the graph had no way to be seen, so it left the
// page — the run's state and phase ride the det pane's props.

// --- The served build identity ---------------------------------------
// GET /v1/version answers the identity stamped into the running binary
// (SPEC-043 CDT-678 AC3) — the build's own, never a copy the page carries. It
// cannot change under a live page, so the read happens once at load. A failed
// read renders no version: a blank line is honest, a version the binary did
// not serve is not.
//
// The post-release watch report in plain words (SPEC-063 ### CDT-906 AC2): what
// the last watch pass read. The words are the served report's own fields, so a
// watch that finds nothing says why on the page — the sentence is the record's,
// never a reading the page invents.
function releaseWatchWords(w) {
  if (!w || !w.ts) return `${RELEASE_WATCH_WORD}: ${RELEASE_WATCH_NO_PASS}`;
  if (w.found) {
    const at = w.sha ? ` (${w.sha})` : "";
    return `${RELEASE_WATCH_WORD}: release ${w.version}${at} on origin/master — ${w.ts}.`;
  }
  const why = w.reason || RELEASE_WATCH_NO_REASON;
  const err = w.error ? ` — the pass returned an error: ${w.error}` : "";
  return `${RELEASE_WATCH_WORD}: no release found — ${why} — ${w.ts}.${err}`;
}

async function loadVersion() {
  try {
    const v = await getJSON("/v1/version");
    const commit = v.commit ? ` (${v.commit})` : "";
    $("build-version").textContent = `Chiefd ${v.version}${commit}`;
    $("release-watch").textContent = releaseWatchWords(v.release_watch);
    // CDT-763-C8 (ruling H2): the served start time feeds the bar's uptime
    // word. A chief that serves none leaves the bar on its honest fallback.
    chiefdStartedMs = Number.isFinite(v.started_unix_ms) ? v.started_unix_ms : 0;
    chiefdHostname = typeof v.hostname === "string" ? v.hostname : "";
    servedPluginVersion = typeof v.plugin_version === "string" ? v.plugin_version : "";
    // CDT-763-C5 (ruling E4), cut by CDT-904 AC6 and re-cut by
    // DRIVER-RULING-904-RENDER-1 (D2): the foot's one line is chiefd's own stamp
    // — `chiefd v0.9.66` — and its tooltip is the node reading (the host, with
    // the served uptime beside it). The plugin's version is not a painted
    // footer reading: the ruling names the chiefd version and the node, and the
    // pair the AC6 foot carried retires with it. An unserved version paints
    // nothing: the rail shows no version the API did not serve.
    const stamp = v.version ? `Chiefd v${v.version}` : "";
    $("brand-version").textContent = stamp;
    $("brand-version").title = nodeLineText();
    scheduleMockupRender();
  } catch (err) {
    $("build-version").textContent = "";
    $("brand-version").textContent = "";
    $("release-watch").textContent = "";
  }
}

// --- Wiring ---------------------------------------------------------
// The rail's four rows (CDT-867 AC1): a row opens its view. The Runs page's
// board and timeline modes ride the same row, so their table entries name no
// row of their own and are skipped here.
for (const [view, id] of VIEWS) {
  if (!id) continue;
  $(id).addEventListener("click", () => gotoView(view));
}

// The Runs page's view-mode tabs (CDT-867 AC3, CDT-868 AC1): a tab is a real
// link to /runs?view=<mode>, so a modifier click opens its own browser tab; a
// plain click switches the mode IN PLACE — no document load, no view change —
// and writes one history entry for the mode, so Back returns to the mode the
// operator left.
for (const tab of document.querySelectorAll("[data-runs-modes] [data-runs-mode]")) {
  tab.addEventListener("click", (ev) => {
    if (!plainClick(ev)) return;
    ev.preventDefault();
    setRunsMode(runsModeOf(splitURL(tab.getAttribute("href")).params));
  });
}

// The Run a ticket verbs (CDT-867 AC2, filled by CDT-869): every page header's
// verb — and the phone's full-width verb — opens the dialog over the page that
// is up. No verb navigates: the page behind stays as it was (AC1).
for (const verb of document.querySelectorAll("[data-run-ticket-open]")) {
  verb.addEventListener("click", () => openRunTicket());
}

// applyListFilter repaints every surface that lists runs (CDT-788 AC6): the
// Runs page's mode that is up, its phone fold, and Today. The list's tab is one
// shared choice (CDT-868 AC3), so one press narrows all three modes at once.
function applyListFilter() {
  renderSummary(runs);
  paintRunsMode();
}

// The Console's tab row retires with the page (CDT-868 AC5): the Runs head
// carries the page's one filter row.

// The overlay's own verbs (CDT-870 AC1, AC2, AC4): `Close` is the named return,
// clicking the dimmed scrim is the same close, and the tab strip switches its
// panel in place. The `Runs ›` crumb names the page the overlay sits over — it
// is not a link, so it carries no handler and opens nothing.
$("detail-close").addEventListener("click", () => closeDetail());
$("detail-scrim").addEventListener("click", () => closeDetail());
// CDT-872 AC4: the phone sheet's `‹ Runs` anchor is the twin of Close. It is a
// real link to /runs, so a modifier click opens its own browser tab; a plain
// click rides the close path — the same list, view mode, filter, scroll, and
// selected row the operator left, with no extra history entry.
$("detail-phone-back").addEventListener("click", (ev) => {
  if (!plainClick(ev)) return;
  ev.preventDefault();
  closeDetail();
});
document.querySelector("[data-region=\"run-detail-tabs\"]")
  .addEventListener("click", (ev) => {
    const tab = ev.target.closest ? ev.target.closest(".run-tab") : null;
    if (tab) showRunTab(tab.dataset.runTab);
  });

// An earlier attempt's link opens that attempt's own detail (CDT-788 AC2): the
// lists carry one row per ticket, so this is the reader's way back to the
// superseded rows, and each one answers for itself.
$("detail-attempt-rows").addEventListener("click", (ev) => {
  const link = ev.target.closest("a[data-run]");
  if (!link || !plainClick(ev)) return;
  ev.preventDefault();
  openDetail(link.dataset.run);
});
document.addEventListener("keydown", (ev) => {
  if (ev.key !== "Escape") return;
  // CDT-867 AC2: Esc is the Run a ticket seam's close verb — it clears the
  // open state the header verb, the shortcut, and ?run=1 all set. CDT-869's
  // dialog rides the same state.
  if (isRunTicketOpen()) {
    closeRunTicket();
    return;
  }
  // The overlay is an overlay under the dialog (CDT-869 AC6, CDT-870 AC2): the
  // branch above closes the dialog and stops, so a detail beneath it stays
  // exactly as it was. Escape is the overlay's own back verb: with page history
  // under the open run it follows that history, so browser-Back keeps the place
  // the operator escaped from. With no page history it closes in place (AC2) —
  // and stops there: the halt the card had selected stays selected, so the
  // clear verb below answers an Esc on the home, never the Esc that just closed
  // an overlay (SPEC-056 ### CDT-871 AC2, AC6).
  if (isDetailOpen() && !backThroughHistory()) {
    closeDetail();
    return;
  }
  // CDT-890 AC4: the Runs Filter menu is the next disclosure down — an open
  // menu folds here and stops, so Esc never clears a card through a menu that
  // is still on screen.
  if (!$("runs-filter-panel").hidden) {
    closeRunsFilterMenu();
    return;
  }
  // CDT-871 AC2: with no dialog, no overlay, and no open menu, Esc is the
  // card's clear verb — the selection leaves the pane and the inbox row, the
  // page stays on Needs you and writes no history entry.
  if (!isRunTicketOpen() && !isDetailOpen() && selectedDecision) {
    selectedDecision = "";
    markInboxSelected();
    clearDecision();
  }
});

// The overlay owns the keyboard while it is open (CDT-870 AC1): Tab stays
// inside it. The Run a ticket dialog sits above the overlay and keeps its own
// trap (CDT-869 AC6), so this handler stands down whenever the dialog is up.
document.addEventListener("keydown", (ev) => {
  if (ev.key !== "Tab" || isRunTicketOpen() || !isDetailOpen()) return;
  detailTrapTab(ev);
});

// The tab strip is the tabs pattern's arrow-key row (CDT-870 AC4): ← and → move
// the choice, Home and End jump to the ends, and every move is an in-place
// switch — no navigation, no URL, no history entry.
document.addEventListener("keydown", (ev) => {
  if (!isDetailOpen()) return;
  const strip = ev.target.closest
    ? ev.target.closest("[data-region=\"run-detail-tabs\"]") : null;
  if (!strip) return;
  const names = RUN_TABS.map((r) => r[0]);
  const at = names.indexOf(detailTab);
  let to = -1;
  if (ev.key === "ArrowRight") to = (at + 1) % names.length;
  else if (ev.key === "ArrowLeft") to = (at + names.length - 1) % names.length;
  else if (ev.key === "Home") to = 0;
  else if (ev.key === "End") to = names.length - 1;
  if (to < 0) return;
  ev.preventDefault();
  showRunTab(names[to]);
  $(RUN_TABS[to][1]).focus();
});

// ⌘K / Ctrl+K opens the Run a ticket dialog from every page (CDT-867 AC2,
// CDT-869 AC1) — the page's one verb for starting work, so the shortcut carries
// no view guard, and the retired command palette intercepts nothing.
document.addEventListener("keydown", (ev) => {
  if (!(ev.ctrlKey || ev.metaKey) || ev.key !== "k") return;
  ev.preventDefault();
  toggleRunTicket();
});

// A run link answers Enter the web's own way; Space activated the row when the
// row was a button, so the page keeps that key on its links (SPEC-050 AC4).
// The synthesized click rides the surface's own delegated handler.
document.addEventListener("keydown", (ev) => {
  if (ev.key !== " " || !ev.target.closest) return;
  const link = ev.target.closest("a.run-link");
  if (!link) return;
  ev.preventDefault();
  link.click();
});

// The dialog owns the keyboard while it is open (CDT-869 AC3, AC6): Tab stays
// inside the dialog, the arrows move the ticket suggestion, ↵ accepts it, and
// the arrows on a chip move the choice inside its own group.
document.addEventListener("keydown", (ev) => {
  if ($("run-ticket-backdrop").hidden) return;
  if (ev.key === "Tab") {
    rtTrapTab(ev);
    return;
  }
  if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
    const delta = ev.key === "ArrowDown" ? 1 : -1;
    if (ev.target === $("rt-ticket")) {
      ev.preventDefault();
      rtMoveSuggestion(delta);
      return;
    }
    const chip = ev.target.closest ? ev.target.closest(".rt-chip") : null;
    if (chip) {
      ev.preventDefault();
      rtMoveChip(chip, delta);
    }
    return;
  }
  if (ev.key === "Enter" && !$("rt-suggest").hidden && rtShown.length
      && ev.target === $("rt-ticket")) {
    // ↵ accepts the highlighted ticket; with no list up, Enter submits.
    ev.preventDefault();
    rtAcceptRow(rtShown[rtIndex]);
  }
});

// rtStops are the dialog's focusable controls, in DOM order.
function rtStops() {
  return Array.from($("run-ticket").querySelectorAll(
    "button, input, select, textarea, [href], [tabindex]:not([tabindex='-1'])"))
    .filter((n) => !n.disabled && n.offsetParent !== null);
}

// rtTrapTab keeps Tab inside the modal dialog: aria-modal true with the page
// behind still focusable would strand a keyboard user behind the scrim.
function rtTrapTab(ev) {
  const stops = rtStops();
  if (!stops.length) return;
  const first = stops[0];
  const last = stops[stops.length - 1];
  const at = document.activeElement;
  if (ev.shiftKey && (at === first || !$("run-ticket").contains(at))) {
    ev.preventDefault();
    last.focus();
  } else if (!ev.shiftKey && at === last) {
    ev.preventDefault();
    first.focus();
  }
}

// rtMoveChip moves a field's choice with the arrows, the radiogroup's own
// keyboard, and keeps the group's tab stop on the chosen chip.
function rtMoveChip(chip, delta) {
  const group = chip.closest(".rt-ch");
  const chips = Array.from(group.querySelectorAll(".rt-chip"));
  const at = (chips.indexOf(chip) + delta + chips.length) % chips.length;
  const next = chips[at];
  rtChoose(group.dataset.field, next.dataset.value);
  next.focus();
}

$("rt-ticket").addEventListener("input", () => {
  rtIndex = 0;
  rtSuggest();
  rtSync();
});

// rtListKeepsFocus answers a focus move: the ticket field and its list are one
// pair, so a focus that stays inside the pair keeps the list standing — a Tab
// onto a row, a Shift-Tab back to the field — and a focus that leaves the pair
// closes it (AC3).
function rtListKeepsFocus(target) {
  if (!target) return false;
  return target === $("rt-ticket") || $("rt-suggest").contains(target);
}

// rtCloseListOnLeave is that answer for one blur: a relatedTarget inside the
// pair keeps the list, anything else puts it away. The deferred read is the
// browser's own answer for the moves that carry no relatedTarget.
function rtCloseListOnLeave(ev) {
  if (rtListKeepsFocus(ev.relatedTarget)) return;
  window.setTimeout(() => {
    if (rtListKeepsFocus(document.activeElement)) return;
    rtHideSuggest();
  }, 0);
}

// The list closes when the pair loses the focus (AC3): the field's blur and the
// list's own focusout answer with that one verb, so a Tab through the list
// lands on its rows and a focus that goes past them leaves no list standing
// behind the field.
$("rt-ticket").addEventListener("blur", rtCloseListOnLeave);
$("rt-suggest").addEventListener("focusout", rtCloseListOnLeave);

// The scrim is the backdrop's own click target: a click that lands on the
// dimmed page behind closes the dialog (CDT-869 AC6), the convention beside Esc.
$("run-ticket-backdrop").addEventListener("click", (ev) => {
  if (ev.target === $("run-ticket-backdrop")) closeRunTicket();
});

// The dialog's own verbs: the head's ✕ and the footer's Cancel are the same
// close, and the theme verb is the page's switch (CDT-763-C5 ruling E2).
$("rt-close").addEventListener("click", () => closeRunTicket());
$("rt-cancel").addEventListener("click", () => closeRunTicket());
$("rt-theme").addEventListener("click", () => rtToggleTheme());

// The toast's two verbs: Open run lands on the run detail overlay over Runs on
// its output tab (CDT-869 AC5); Dismiss leaves the page as it was.
$("rt-toast-open").addEventListener("click", async () => {
  const runID = rtToastRun;
  rtHideToast();
  if (runID) await openDetail(runID, "output");
});
$("rt-toast-close").addEventListener("click", () => rtHideToast());

// The inbox: a row that waits on you picks the run the decision pane answers
// (CDT-697 AC1). A row that does not — the run you stopped, a live run, a
// finished one — opens the run detail, where its verbs live, and leaves the
// pane calm (CDT-698-C2 AC2).
$("inbox-list").addEventListener("click", async (ev) => {
  // CDT-872 AC5: on the phone the list is the stack of halt cards. A verb rides
  // the same answer path and verb path the decision pane drives — the page adds
  // no gate of its own — and the card's key opens the run-detail sheet over
  // Runs through the one openDetail seam.
  const act = ev.target.closest("button.phone-halt-act");
  if (act && plainClick(ev) && !act.disabled) {
    ev.preventDefault();
    const r = runs.find((x) => x.run_id === act.dataset.run);
    if (!r) return;
    if (act.dataset.verb === ANSWER) {
      openAnswerPane(r.run_id);
      return;
    }
    const action = allowedActionsFor(r).find((a) => a.verb === act.dataset.verb);
    if (action) await postChoiceAction(r, action);
    return;
  }
  const key = ev.target.closest("a.phone-halt-key");
  if (key && plainClick(ev)) {
    ev.preventDefault();
    openDetail(key.dataset.run);
    return;
  }
  const pick = ev.target.closest("a.inbox-pick");
  if (!pick || !plainClick(ev)) return;
  ev.preventDefault();
  const r = runs.find((x) => x.run_id === pick.dataset.run);
  if (r && !waitsOnOperator(r)) {
    openDetail(r.run_id);
    return;
  }
  selectedDecision = pick.dataset.run;
  renderDecision(runs);
  refreshDecisionOutput();
});


// The phone's Run-a-ticket verb opens the Run a ticket seam (CDT-867 AC2), the
// same hook the page headers and the shortcut drive.
$("mobile-run-ticket").addEventListener("click", () => openRunTicket());

// The decision pane (CDT-763-F3 ruling T5): a card picks the verb and wears
// the artboard's on-box; the acts row is the pane's one post. CDT-904 recovery
// r3 (D4): where the answer box stands down — the halt that names no gate, with
// no ruling to record and no primary beside the cards — the card IS the control:
// its click posts the verb through the pane's one action call site.
$("decision-choices").addEventListener("click", async (ev) => {
  const card = ev.target.closest("button.choice-card");
  if (!card || card.disabled) return;
  if (decisionCardsPost) {
    const r = runs.find((x) => x.run_id === selectedDecision);
    const action = r
      && allowedActionsFor(r).find((a) => a.verb === card.dataset.verb);
    if (r && action) await postChoiceAction(r, action);
    return;
  }
  decisionChoice = card.dataset.verb;
  decisionChoiceRun = selectedDecision;
  renderDecision(runs);
});

// Open run on the card (CDT-871 AC6): the shipped CDT-870 overlay through the
// page's one opener, on the overview tab. Needs you stays the page underneath,
// so Close, Esc, and Back return to the same selected halt.
$("decision-open-run").addEventListener("click", () => {
  if (selectedDecision) openDetail(selectedDecision, "overview");
});

// Cancel asks for nothing: the note goes back, the pick returns to the
// recommended verb, and no verb posts (needs.html:30).
$("decision-cancel").addEventListener("click", () => {
  decisionChoice = "";
  decisionChoiceRun = "";
  $("decision-steer-text").value = "";
  hideDecisionRefusal();
  if (selectedDecision) renderDecision(runs);
});

// The Summary cards (CDT-698-C3 AC2): the primary verb posts through the
// shared action call site, every Details button opens the run detail, and a
// chip opens the run it names.
// AC3 (SPEC-056 ### CDT-872): an open-halt row opens Needs you with that halt
// selected — the inbox row marked and its card open. The row is a real link to
// /needs, so a plain click answers through the nav's own path (the overlay
// closes, the home opens, no second route) and every other click stays the
// browser's.
$("summary-needs").addEventListener("click", (ev) => {
  const line = ev.target.closest("a[data-conf=\"today-halt\"]");
  if (!line || !plainClick(ev)) return;
  ev.preventDefault();
  selectedDecision = line.dataset.halt;
  gotoView("triage");
  renderDecision(runs);
  refreshDecisionOutput();
});

// AC3: a decision row and a ship row open that run's overlay on its `journal`
// tab — the digest's reading is the run's own journal rows — and Close, Esc, and
// Back hand the Today digest back with its scroll (the overlay's return law).
for (const id of ["summary-decisions", "summary-ships"]) {
  $(id).addEventListener("click", (ev) => {
    const line = ev.target.closest("a[data-run]");
    if (!line || !plainClick(ev)) return;
    ev.preventDefault();
    openDetail(line.dataset.run, line.dataset.tab || "events");
  });
}

// AC3: the `Working now` stanza links to the day in the Runs page's timeline
// mode. The link is a real href, so a plain click rides the page's own mode
// switch — one history entry, the mode in the URL.
$("summary-working").addEventListener("click", (ev) => {
  const link = ev.target.closest("a[data-conf=\"today-timeline-link\"]");
  if (!link || !plainClick(ev)) return;
  ev.preventDefault();
  runsMode = "timeline";
  gotoView("runs");
});

// AC4: the Today header's verb is the Run a ticket seam, wired with the
// page headers' verbs above (CDT-867 AC2).

// AC4 (CDT-872): the phone's navigation is the shared rail, restyled as one
// fixed bottom bar at phone width — the rail's rows are wired once, above, and
// `gotoView` marks the current row. The glass menu's opener and item handlers
// retired with its markup.

// The board (CDT-698-C4 AC2/AC3, re-cut by SPEC-064 ### CDT-904 R5): a row is
// the page's one pick, and the pick opens the full-width run detail overlay —
// the page ships no side panel. The overlay's own action row posts the verbs.
$("board-rows").addEventListener("click", (ev) => {
  const pick = ev.target.closest("a.board-row");
  if (!pick || !plainClick(ev)) return;
  ev.preventDefault();
  pickRunsRun(pick.dataset.runPick, RUNS_PICK_PAGE);
});

// The toolbar's Filter control discloses the Filter menu (CDT-890 AC4): one
// press opens the menu of run filters, the next folds it, and a click outside
// the menu or Escape closes it. It reads no run, posts nothing, and leaves the
// chosen switches alone.
$("runs-filter-toggle").addEventListener("click", () => {
  const open = $("runs-filter-toggle").getAttribute("aria-expanded") !== "false";
  $("runs-filter-toggle").setAttribute("aria-expanded", open ? "false" : "true");
  $("runs-filter-panel").hidden = open;
});
$("runs-filter-panel").addEventListener("click", (ev) => {
  const opt = ev.target.closest(".filter-opt");
  if (!opt) return;
  setRunsFilter(opt.dataset.filterName, opt.dataset.filterValue || "");
});
// A chip's ✕ is that filter's way off; the chip leaves and the filter clears.
$("runs-chips").addEventListener("click", (ev) => {
  const off = ev.target.closest("[data-filter-clear]");
  if (!off) return;
  setRunsFilter(off.dataset.filterClear, "");
});
document.addEventListener("click", (ev) => {
  if ($("runs-filter-panel").hidden) return;
  if (ev.target.closest(".runs-filter-menu")) return;
  closeRunsFilterMenu();
});

// The Runs list's header verb is the Run a ticket seam, wired with the page
// headers' verbs (CDT-867 AC2).

// The list's tabs (T13): a tab narrows the groups under it, the chosen tab
// carries aria-pressed, and every view that lists runs follows the choice
// (CDT-788 AC6).
// The shared filter's state tabs (CDT-788 AC2/AC6, CDT-868 AC3): one press
// narrows all three modes to live work, the history, or everything. The choice
// is one, so it survives a mode switch and a rail round trip.
for (const [name] of BOARD_FILTERS) {
  $(`runs-filter-${name}`).addEventListener("click", () => {
    boardFilter = name;
    saveRunsScroll();
    applyListFilter();
  });
}

// The cycling chips are the Filter menu's options now (CDT-890 AC4,
// SCOPE-Q-4): the menu names each value the run set carries and the toolbar
// carries one removable chip per filter the page holds.

// The kanban (CDT-763-F2 T13/T14): a card opens the run page — the artboard's
// kanban has no det pane, so the dock re-derives there — and the view's verb
// opens the Run a ticket dialog.
// The board's card (CDT-868 AC8): a plain click marks the page's one shared
// pick and opens the run page. Every other click keeps the browser's own
// run-page semantics (D4).
$("kanban-columns").addEventListener("click", (ev) => {
  const card = ev.target.closest(".kanban-card");
  if (!card || !plainClick(ev)) return;
  ev.preventDefault();
  pickRunsRun(card.dataset.runPick, RUNS_PICK_PAGE);
});

// The board mode's header verb is the Run a ticket seam, wired with the page
// headers' verbs (CDT-867 AC2). The columns' own tabs, chips, and per-state
// toggle row retire with CDT-868 AC3: the page carries ONE filter, and the
// columns are the four shared bands.

// The timeline (CDT-763-F2 T14): a lane opens the run page — the artboard's
// timeline has no det pane, so the dock re-derives there. CDT-763-C7 ruling
// G6: the view carries no verb — the board's Timeline header has none, and
// run entry lives on the runs and board screens.
// A lane is the page's shared pick (CDT-868 AC6): a plain click marks the run
// in all three modes and opens the run page — the artboard's timeline has no
// det pane. Modifier clicks keep the browser's run-page semantics.
$("timeline-lanes").addEventListener("click", (ev) => {
  const pick = ev.target.closest("a.timeline-lane");
  if (!pick || !plainClick(ev)) return;
  ev.preventDefault();
  pickRunsRun(pick.dataset.runPick, RUNS_PICK_PAGE);
});

// The timeline's own window control retires with CDT-868 AC6: the lane set is
// the runs page's ONE row set, so a window of its own would draw lanes the list
// does not show. The shared filter narrows the lanes.

// The Raw toggle flips the session-output panel between the decoded
// reading and the transcript bytes (CDT-674 AC4).
$("output-raw").addEventListener("click", () => {
  outputRaw = !outputRaw;
  const btn = $("output-raw");
  btn.textContent = outputRaw ? "Readable" : "Raw";
  btn.setAttribute("aria-pressed", String(outputRaw));
  if (lastTail) renderOutput(lastTail);
});

// CDT-763-F1 (driver item S3): the rail's theme control is gone. The Run a
// ticket dialog's theme verb (rtToggleTheme) is the page's only switch, and it
// runs the same two helpers below.

// --- The journal stream (SPEC-047 M9/M10) ----------------------------
// One EventSource serves the whole page: a frame says the journal moved, and
// the page refetches the documents the board poll read. The browser owns the
// reconnect and the resume cursor, so the page owns only the gates — the
// polls stand down while the stream is connected and return when it drops. A
// frame carries no field the /v1 reads did not send.

let journalES = null;
let journalCursor = 0;
let journalStreamUp = false;
let refreshQueued = false;
let refreshInFlight = false;
let refreshRun = "";

// scheduleRefresh coalesces a burst into one round: the fan delivers a whole
// server tick at once, and one board read covers every row in it (ruling 5).
// The run a row names rides the same pass, so an open pane's journal list
// never costs a second trip.
function scheduleRefresh(runID) {
  if (runID) refreshRun = runID;
  if (refreshQueued) return;
  refreshQueued = true;
  setTimeout(runCoalescedRefresh, 0);
}

async function runCoalescedRefresh() {
  if (refreshInFlight) return;
  refreshQueued = false;
  refreshInFlight = true;
  const run = refreshRun;
  refreshRun = "";
  try {
    await refreshBoard();
    if (run && run === selectedRun) await loadEvents(run);
    // The helper rows follow the journal too: a helper the host ends while the
    // pane is open lands on the next frame (CDT-836 AC1).
    if (run && run === selectedRun) await loadSubagents(run);
  } finally {
    refreshInFlight = false;
  }
  // Rows that landed while the pass was reading get a pass of their own.
  if (refreshQueued) setTimeout(runCoalescedRefresh, 0);
}

function pollsArm() {
  armBoardPoll();
  armOutputPoll();
}

function pollsDisarm() {
  if (boardTimer) {
    clearInterval(boardTimer);
    boardTimer = null;
  }
  stopOutputPoll();
}

let journalOpenTimer = null;

function clearJournalOpenPoll() {
  if (journalOpenTimer) clearTimeout(journalOpenTimer);
  journalOpenTimer = null;
}

function armJournalOpenPoll() {
  clearJournalOpenPoll();
  journalOpenTimer = setTimeout(() => {
    journalOpenTimer = null;
    if (!journalStreamUp) armBoardPoll();
  }, 2000);
}

function openJournalStream() {
  journalES = new EventSource(`/v1/stream?after=${journalCursor}`);
  journalES.onopen = () => {
    clearJournalOpenPoll();
    journalStreamUp = true;
    pollsDisarm();
  };
  journalES.onerror = () => {
    // The browser retries on its own backoff — a full stream registry answers
    // 503 and lands here — so the polls carry the page until onopen fires
    // again.
    clearJournalOpenPoll();
    journalStreamUp = false;
    pollsArm();
  };
  journalES.onmessage = (ev) => {
    let row = null;
    try {
      row = JSON.parse(ev.data);
    } catch (err) {
      row = null;
    }
    scheduleRefresh(row && row.run_id ? row.run_id : "");
  };
  armJournalOpenPoll();
}

// Light-first (CDT-698-C1): the page opens light on every first load, even
// on a system that prefers dark; a stored dark choice reopens dark.
rtBuildChips();
applyTheme(storedTheme());
rtThemeLabel();
applyRail(storedRail());
syncScreen();
window.addEventListener("resize", syncScreen);
// The rail state is the operator's own choice (CDT-763-C2): the toggle flips
// the body's attribute, its aria state, and the stored choice.
$("sidebar-toggle").addEventListener("click", () => {
  const collapsed = document.body.dataset.rail === "collapsed";
  applyRail(!collapsed);
  rememberRail(!collapsed);
});
// The boot's board read is the URL open's precondition (SPEC-050 AC2): the
// page opens on the rows it serves, so a deep link's crumb, name, and row pick
// read the run the path names. The snapshot paints first; only then does the
// stream open at the sequence that snapshot folded.
const bootRead = refreshBoard();
loadVersion();
// The URL paints on its own, synchronously: a slow board read must not leave
// the operator on the markup's default view (CDT-819).
paintBootPath();
// CDT-904 AC2: the markup ships no collection reading, so the boot paints the
// in-flight state into every region the first read answers. Without this the
// operator reads the markup's calm empty words as the journal's answer.
renderInbox(runs);
renderDecision(runs);
renderRailStatus();
renderSummary(runs);
paintRunsModes(runs);
bootRead.then(() => openFromURL()).then(openJournalStream);
const MOCKUP_TEMPLATES = {"needs":"<!doctype html><html><head><meta charset=\"utf-8\"><title>Needs you — Chief journey mockup</title><link rel=\"stylesheet\" href=\"../chief-linear/ui.css\"><style>\nheader .acts{margin-top:0}\n.now{display:flex;align-items:center;gap:8px;height:34px;padding:0 20px;background:var(--sunk);border-bottom:1px solid var(--line);color:var(--t2);font-size:12px}\n.now a{color:var(--t1);text-decoration:none;border-bottom:1px solid var(--line2)}\n.kv{display:grid;grid-template-columns:104px 1fr;row-gap:9px;margin:0 0 18px;font-size:12.5px}\n.kv div:nth-child(odd){color:var(--t2)}\n.kv div{display:flex;align-items:center;gap:7px}\n</style></head><body data-mockup=\"needs\" data-k=\"needs\"><aside><div class=\"ws\"><b>C</b><span>Chief</span><i>v2.9.57</i></div><nav>\n<a href=\"/needs\" data-k=\"needs\" class=\"on\" aria-current=\"page\" title=\"Needs you\" aria-label=\"Needs you\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 9.5h3l1 2h3l1-2h3M2.5 9.5l1.5-6h8l1.5 6v3.5h-11z\"/></svg><span class=\"nav-label\">Needs you</span><em class=\"nav-count\">2</em></a>\n<a href=\"/runs\" data-k=\"runs\" title=\"Runs\" aria-label=\"Runs\"><svg viewBox=\"0 0 16 16\"><path d=\"M3 4h10M3 8h10M3 12h10\"/></svg><span class=\"nav-label\">Runs</span><em class=\"nav-count\">2</em></a>\n<a href=\"/chat\" data-k=\"chat\" title=\"Chat\" aria-label=\"Chat\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 3h11v8h-6l-3 2.5V11h-2z\"/></svg><span class=\"nav-label\">Chat</span></a>\n<div class=\"sec\">Summary</div>\n<a href=\"/today\" data-k=\"today\" title=\"Today\" aria-label=\"Today\"><svg viewBox=\"0 0 16 16\"><circle cx=\"8\" cy=\"8\" r=\"5.5\"/><path d=\"M8 5v3l2 1.5\"/></svg><span class=\"nav-label\">Today</span></a></nav>\n<div class=\"foot\"><span class=\"d\"></span><span class=\"foot-host\">wsl-node</span><svg data-mockup-action=\"rail-toggle\" aria-expanded=\"true\" title=\"Collapse the sidebar\" aria-label=\"Collapse the sidebar\" viewBox=\"0 0 16 16\"><rect x=\"2.5\" y=\"2.5\" width=\"11\" height=\"11\" rx=\"2\"/><path d=\"M6.5 2.5v11\"/></svg></div></aside>\n<main><header><h1>Needs you</h1><span class=\"t3\">2 open halts</span><span class=\"sp\"></span><div class=\"acts\" data-actions=\"needs you\"><span class=\"b g\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 4h11M4.5 8h7M6.5 12h3\"/></svg> Filter</span><span class=\"b p\"><svg viewBox=\"0 0 16 16\"><path d=\"M8 3v10M3 8h10\"/></svg> Run a ticket<kbd style=\"margin-left:4px\">⌘K</kbd></span></div></header>\n<div class=\"now\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg> Now: 2 running · 1 suspended · 4 done today<a href=\"/runs?view=list\">Open Runs</a></div>\n<div class=\"body\"><div class=\"inbox\">\n<div class=\"it sel\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stall)\"/><path d=\"M7 3.8v3.7\" stroke=\"#fff\" stroke-width=\"1.6\" stroke-linecap=\"round\"/><circle cx=\"7\" cy=\"9.9\" r=\".95\" fill=\"#fff\"/></svg><div class=\"tx\"><div class=\"a\"><span>CDT-854</span><span>2h 12m</span></div><div class=\"b1\">A halted run writes its own operator ruling and ships</div><div class=\"c\">Halted at plan-approve · BC1</div></div></div>\n<div class=\"it\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stop)\"/><path d=\"M4.9 4.9l4.2 4.2M9.1 4.9l-4.2 4.2\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\"/></svg><div class=\"tx\"><div class=\"a\"><span>CDT-855</span><span>2h 01m</span></div><div class=\"b1\">A queued driver correction never reaches the run</div><div class=\"c\">Stopped by you · superseded by CDT-855-r2</div></div></div>\n</div><div style=\"flex:1;padding:24px 32px;overflow:hidden\"><div class=\"t2\" style=\"font-size:12px\">CDT-854 · grok · tier-default · orchestrate · stint 2 · phase plan</div>\n<div style=\"font-size:18px;font-weight:600;margin:6px 0 16px\">The plan gate has no consensus. Answer it, resume it, or stop it?</div>\n<div class=\"kv\"><div>State</div><div><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"none\" stroke=\"var(--q)\" stroke-width=\"1.5\" stroke-dasharray=\"2.2 2\"/><path d=\"M5.6 4.8v4.4M8.4 4.8v4.4\" stroke=\"var(--q)\" stroke-width=\"1.4\" stroke-linecap=\"round\"/></svg> suspended · slot released</div>\n<div>Halt reason</div><div><span class=\"mono\">Workflow decision</span> · gate plan-approve</div>\n<div>Blocking</div><div><span class=\"mono\">BC1</span> · retry 0 of 0</div></div>\n<div style=\"display:flex;gap:10px;margin-bottom:20px\"><div class=\"opt on\"><b>Answer the gate</b><p>Record your ruling as a decision-card, then resume the same session from its last step.</p><i>Recommended</i></div><div class=\"opt\"><b>Resume</b><p>Take over the same session with no ruling recorded.</p><i>Resume: Available</i></div><div class=\"opt\"><b>Stop</b><p>Stop the run. Nothing resumes later.</p><i>Final</i></div></div>\n<div class=\"h3\">Why it stopped</div><p class=\"t2\" style=\"margin-bottom:12px;line-height:1.5\">The last autopilot card of ticket CDT-854 is a halt: <span class=\"mono\">Plan approval</span>. Rationale: TL-IC consensus not reached after the light-tier single rework (2 review rounds); AC2 unproven at 50e6250d.</p>\n<div class=\"log\" style=\"margin-bottom:16px\"><span class=\"t3\">21:42</span> Run halted · workflow decision · plan approval<br><span class=\"t3\">21:42</span> Decision recorded · plan approval · halt · decided by auto<br><span class=\"t3\">21:48</span> Run suspended · suspended by the operator<br><span class=\"t3\">21:48</span> Slot released · runner CDT-854</div>\n<textarea rows=\"2\" placeholder=\"Write the ruling the run records on its next stint\"></textarea><div class=\"acts\" data-actions=\"halt card\"><span class=\"b p\">Answer</span><span class=\"b\">Resume</span><span class=\"b\">Suspend</span><span class=\"b g\">Stop run</span><a class=\"b g\" href=\"/runs/CDT-854\">Open run</a></div>\n</div></div></main><script>const t=location.hash.slice(1)||\"light\";document.body.classList.add(t)</script></body></html>\n","runs-list":"<!doctype html><html><head><meta charset=\"utf-8\"><title>Runs — list mode — Chief journey mockup</title><link rel=\"stylesheet\" href=\"../chief-linear/ui.css\"><style>\nheader .acts{margin-top:0}\n.modes{display:flex;gap:2px}\n.row{cursor:default}\n.row .ph{width:96px;color:var(--t3);font-size:12px;white-space:nowrap}\n</style></head><body data-mockup=\"runs-list\" data-k=\"runs\"><aside><div class=\"ws\"><b>C</b><span>Chief</span><i>v2.9.57</i></div><nav>\n<a href=\"/needs\" data-k=\"needs\" title=\"Needs you\" aria-label=\"Needs you\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 9.5h3l1 2h3l1-2h3M2.5 9.5l1.5-6h8l1.5 6v3.5h-11z\"/></svg><span class=\"nav-label\">Needs you</span><em class=\"nav-count\">2</em></a>\n<a href=\"/runs\" data-k=\"runs\" class=\"on\" aria-current=\"page\" title=\"Runs\" aria-label=\"Runs\"><svg viewBox=\"0 0 16 16\"><path d=\"M3 4h10M3 8h10M3 12h10\"/></svg><span class=\"nav-label\">Runs</span><em class=\"nav-count\">8</em></a>\n<a href=\"/chat\" data-k=\"chat\" title=\"Chat\" aria-label=\"Chat\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 3h11v8h-6l-3 2.5V11h-2z\"/></svg><span class=\"nav-label\">Chat</span></a>\n<div class=\"sec\">Summary</div>\n<a href=\"/today\" data-k=\"today\" title=\"Today\" aria-label=\"Today\"><svg viewBox=\"0 0 16 16\"><circle cx=\"8\" cy=\"8\" r=\"5.5\"/><path d=\"M8 5v3l2 1.5\"/></svg><span class=\"nav-label\">Today</span></a></nav>\n<div class=\"foot\"><span class=\"d\"></span><span class=\"foot-host\">wsl-node</span><svg data-mockup-action=\"rail-toggle\" aria-expanded=\"true\" title=\"Collapse the sidebar\" aria-label=\"Collapse the sidebar\" viewBox=\"0 0 16 16\"><rect x=\"2.5\" y=\"2.5\" width=\"11\" height=\"11\" rx=\"2\"/><path d=\"M6.5 2.5v11\"/></svg></div></aside>\n<main><header><a class=\"b g\" data-back href=\"/needs\">‹ Needs you</a><h1>Runs</h1><div class=\"modes\"><span class=\"tab on\">List</span><a class=\"tab\" href=\"/runs?view=board\">Board</a><a class=\"tab\" href=\"/runs?view=timeline\">Timeline</a></div><span class=\"t3\">All · host grok</span><span class=\"sp\"></span><div class=\"acts\" data-actions=\"runs\"><span class=\"b g\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 4h11M4.5 8h7M6.5 12h3\"/></svg> Filter</span><span class=\"b p\"><svg viewBox=\"0 0 16 16\"><path d=\"M8 3v10M3 8h10\"/></svg> Run a ticket<kbd style=\"margin-left:4px\">⌘K</kbd></span></div></header>\n<div class=\"body\"><div class=\"list\" data-region=\"runs-list\" data-view=\"list\">\n<div class=\"grp\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stall)\"/><path d=\"M7 3.8v3.7\" stroke=\"#fff\" stroke-width=\"1.6\" stroke-linecap=\"round\"/><circle cx=\"7\" cy=\"9.9\" r=\".95\" fill=\"#fff\"/></svg>Needs you<span class=\"n\">2</span></div>\n<a class=\"row sel\" href=\"/runs/CDT-854\" style=\"text-decoration:none;color:inherit\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stall)\"/><path d=\"M7 3.8v3.7\" stroke=\"#fff\" stroke-width=\"1.6\" stroke-linecap=\"round\"/><circle cx=\"7\" cy=\"9.9\" r=\".95\" fill=\"#fff\"/></svg><span class=\"id\">CDT-854</span><span class=\"ti\">A halted run writes its own operator ruling and ships</span><span class=\"m\">Halted at plan-approve, BC1 · suspended, slot released · suspended, slot released</span><span class=\"ph\">phase plan</span><span class=\"chip\">grok</span><span class=\"age\">2h</span></a>\n<a class=\"row\" href=\"/runs/CDT-855\" style=\"text-decoration:none;color:inherit\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stop)\"/><path d=\"M4.9 4.9l4.2 4.2M9.1 4.9l-4.2 4.2\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\"/></svg><span class=\"id\">CDT-855</span><span class=\"ti\">A queued driver correction never reaches the run</span><span class=\"m\">Stopped by you · superseded by CDT-855-r2</span><span class=\"ph\">phase ship</span><span class=\"chip\">grok</span><span class=\"age\">2h</span></a>\n<div class=\"grp\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg>Running<span class=\"n\">2</span></div>\n<a class=\"row\" href=\"/runs/CDT-865\" style=\"text-decoration:none;color:inherit\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg><span class=\"id\">CDT-865</span><span class=\"ti\">Chief journey: operator journeys, navigation model, and mockups</span><span class=\"m\">Stint 1 · last output 3 s ago</span><span class=\"ph\">phase implement</span><span class=\"chip\">grok</span><span class=\"age\">28m</span></a>\n<a class=\"row\" href=\"/runs/CDT-855-r2\" style=\"text-decoration:none;color:inherit\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg><span class=\"id\">CDT-855-r2</span><span class=\"ti\">Corrections reach the run (recovery: resume at the ship gate)</span><span class=\"m\">Stint 1 · ship gate open</span><span class=\"ph\">phase ship</span><span class=\"chip\">grok</span><span class=\"age\">4m</span></a>\n<div class=\"grp\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg>Done<span class=\"n\">4</span></div>\n<a class=\"row\" href=\"/runs/CDT-850\" style=\"text-decoration:none;color:inherit\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg><span class=\"id\">CDT-850</span><span class=\"ti\">CI is red since v2.9.53: CDT-840 tests fail in control-plane job and macOS lane</span><span class=\"m\">Shipped v2.9.54</span><span class=\"ph\">phase wrap</span><span class=\"chip\">grok</span><span class=\"age\">12h</span></a>\n<a class=\"row\" href=\"/runs/CDT-846\" style=\"text-decoration:none;color:inherit\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg><span class=\"id\">CDT-846</span><span class=\"ti\">GET /v1/runs takes 10-21 s and chiefd burns 1.5 cores</span><span class=\"m\">Shipped v2.9.55</span><span class=\"ph\">phase wrap</span><span class=\"chip\">grok</span><span class=\"age\">8h</span></a>\n<a class=\"row\" href=\"/runs/CDT-834\" style=\"text-decoration:none;color:inherit\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg><span class=\"id\">CDT-834</span><span class=\"ti\">Suspend a run: unload the runner and free the slot, then resume later</span><span class=\"m\">Shipped v2.9.56</span><span class=\"ph\">phase wrap</span><span class=\"chip\">grok</span><span class=\"age\">10h</span></a>\n<a class=\"row\" href=\"/runs/devteam-setup-probe\" style=\"text-decoration:none;color:inherit\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg><span class=\"id\">probe</span><span class=\"ti\">Setup probe (native runner)</span><span class=\"m\">Completed</span><span class=\"ph\">phase wrap</span><span class=\"chip\">native</span><span class=\"age\">1d</span></a>\n<div style=\"padding:12px 20px;color:var(--t3);font-size:12px\">8 runs · click a row to open the run detail in place · <kbd>↵</kbd> opens the selected row · <kbd>⌘K</kbd> runs a ticket</div>\n</div></div></main><script>const t=location.hash.slice(1)||\"light\";document.body.classList.add(t)</script></body></html>\n","runs-board":"<!doctype html><html><head><meta charset=\"utf-8\"><title>Runs — board mode — Chief journey mockup</title><link rel=\"stylesheet\" href=\"../chief-linear/ui.css\"><style>\nheader .acts{margin-top:0}\n.modes{display:flex;gap:2px}\n.card a{color:inherit;text-decoration:none}\n.card .why{color:var(--t2);font-size:12px;line-height:1.45;border-top:1px solid var(--line);padding-top:8px;margin-top:2px}\n.selcard{box-shadow:0 0 0 1px var(--t1) inset}\n</style></head><body data-mockup=\"runs-board\" data-k=\"runs\"><aside><div class=\"ws\"><b>C</b><span>Chief</span><i>v2.9.57</i></div><nav>\n<a href=\"/needs\" data-k=\"needs\" title=\"Needs you\" aria-label=\"Needs you\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 9.5h3l1 2h3l1-2h3M2.5 9.5l1.5-6h8l1.5 6v3.5h-11z\"/></svg><span class=\"nav-label\">Needs you</span><em class=\"nav-count\">2</em></a>\n<a href=\"/runs\" data-k=\"runs\" class=\"on\" aria-current=\"page\" title=\"Runs\" aria-label=\"Runs\"><svg viewBox=\"0 0 16 16\"><path d=\"M3 4h10M3 8h10M3 12h10\"/></svg><span class=\"nav-label\">Runs</span><em class=\"nav-count\">8</em></a>\n<a href=\"/chat\" data-k=\"chat\" title=\"Chat\" aria-label=\"Chat\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 3h11v8h-6l-3 2.5V11h-2z\"/></svg><span class=\"nav-label\">Chat</span></a>\n<div class=\"sec\">Summary</div>\n<a href=\"/today\" data-k=\"today\" title=\"Today\" aria-label=\"Today\"><svg viewBox=\"0 0 16 16\"><circle cx=\"8\" cy=\"8\" r=\"5.5\"/><path d=\"M8 5v3l2 1.5\"/></svg><span class=\"nav-label\">Today</span></a></nav>\n<div class=\"foot\"><span class=\"d\"></span><span class=\"foot-host\">wsl-node</span><svg data-mockup-action=\"rail-toggle\" aria-expanded=\"true\" title=\"Collapse the sidebar\" aria-label=\"Collapse the sidebar\" viewBox=\"0 0 16 16\"><rect x=\"2.5\" y=\"2.5\" width=\"11\" height=\"11\" rx=\"2\"/><path d=\"M6.5 2.5v11\"/></svg></div></aside>\n<main><header><a class=\"b g\" data-back href=\"/needs\">‹ Needs you</a><h1>Runs</h1><div class=\"modes\"><a class=\"tab\" href=\"/runs?view=list\">List</a><span class=\"tab on\">Board</span><a class=\"tab\" href=\"/runs?view=timeline\">Timeline</a></div><span class=\"t3\">All · host grok · urgency order</span><span class=\"sp\"></span><div class=\"acts\" data-actions=\"runs\"><span class=\"b g\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 4h11M4.5 8h7M6.5 12h3\"/></svg> Filter</span><span class=\"b p\"><svg viewBox=\"0 0 16 16\"><path d=\"M8 3v10M3 8h10\"/></svg> Run a ticket<kbd style=\"margin-left:4px\">⌘K</kbd></span></div></header>\n<div class=\"body\"><div class=\"board\" data-region=\"runs-list\" data-view=\"board\">\n<div class=\"col\"><h4><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stall)\"/><path d=\"M7 3.8v3.7\" stroke=\"#fff\" stroke-width=\"1.6\" stroke-linecap=\"round\"/><circle cx=\"7\" cy=\"9.9\" r=\".95\" fill=\"#fff\"/></svg>Needs you<span class=\"n\">2</span></h4>\n<div class=\"card selcard\"><a href=\"/runs/CDT-854\"><div class=\"top\"><span>CDT-854</span><span>grok</span></div><div class=\"ti\">A halted run writes its own operator ruling and ships</div><div class=\"bot\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stall)\"/><path d=\"M7 3.8v3.7\" stroke=\"#fff\" stroke-width=\"1.6\" stroke-linecap=\"round\"/><circle cx=\"7\" cy=\"9.9\" r=\".95\" fill=\"#fff\"/></svg> plan-approve · BC1 · suspended · 2h</div>\n<div class=\"why\">Why it stopped: the plan gate's last card is a halt — TL-IC consensus not reached after the light-tier single rework (2 review rounds), AC2 unproven at 50e6250d. <span class=\"t3\">Answer · Resume · Suspend · Stop</span></div></a></div>\n<div class=\"card\"><a href=\"/runs/CDT-855\"><div class=\"top\"><span>CDT-855</span><span>grok</span></div><div class=\"ti\">A queued driver correction never reaches the run</div><div class=\"bot\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stop)\"/><path d=\"M4.9 4.9l4.2 4.2M9.1 4.9l-4.2 4.2\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\"/></svg> stopped by you · 2h</div>\n<div class=\"why\">Why it stopped: <span class=\"mono\">Stopped by you</span> — stopped by the operator (pid 2022310). Superseded by CDT-855-r2. <span class=\"t3\">Answer · Stop</span></div></a></div>\n</div>\n<div class=\"col\"><h4><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg>Running<span class=\"n\">2</span></h4>\n<div class=\"card\"><a href=\"/runs/CDT-865\"><div class=\"top\"><span>CDT-865</span><span>grok</span></div><div class=\"ti\">Chief journey: operator journeys, navigation model, and mockups</div><div class=\"bot\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg> implement · stint 1 · 28m</div></a></div>\n<div class=\"card\"><a href=\"/runs/CDT-855-r2\"><div class=\"top\"><span>CDT-855-r2</span><span>grok</span></div><div class=\"ti\">Corrections reach the run (recovery: resume at the ship gate)</div><div class=\"bot\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg> ship · stint 1 · 4m</div></a></div>\n</div>\n<div class=\"col\"><h4><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg>Done<span class=\"n\">4</span></h4>\n<div class=\"card\"><a href=\"/runs/CDT-850\"><div class=\"top\"><span>CDT-850</span><span>grok</span></div><div class=\"ti\">CI is red since v2.9.53: CDT-840 tests fail in the control-plane job</div><div class=\"bot\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg> Shipped v2.9.54</div></a></div>\n<div class=\"card\"><a href=\"/runs/CDT-846\"><div class=\"top\"><span>CDT-846</span><span>grok</span></div><div class=\"ti\">GET /v1/runs takes 10-21 s and chiefd burns 1.5 cores</div><div class=\"bot\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg> Shipped v2.9.55</div></a></div>\n<div class=\"card\"><a href=\"/runs/CDT-834\"><div class=\"top\"><span>CDT-834</span><span>grok</span></div><div class=\"ti\">Suspend a run: unload the runner and free the slot</div><div class=\"bot\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg> Shipped v2.9.56</div></a></div>\n<div class=\"card\"><a href=\"/runs/devteam-setup-probe\"><div class=\"top\"><span>probe</span><span>native</span></div><div class=\"ti\">Setup probe</div><div class=\"bot\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg> Completed</div></a></div>\n</div>\n<div style=\"position:fixed;left:224px;right:0;bottom:0;padding:10px 20px;background:var(--app);border-top:1px solid var(--line);color:var(--t3);font-size:12px\">8 runs · a card per run · click a card to open the run detail in place · <kbd>⌘K</kbd> runs a ticket</div>\n</div></div></main><script>const t=location.hash.slice(1)||\"light\";document.body.classList.add(t)</script></body></html>\n","runs-timeline":"<!doctype html><html><head><meta charset=\"utf-8\"><title>Runs — timeline mode — Chief journey mockup</title><link rel=\"stylesheet\" href=\"../chief-linear/ui.css\"><style>\nheader .acts{margin-top:0}\n.modes{display:flex;gap:2px}\n.axis{display:flex;height:26px;border-bottom:1px solid var(--line);background:var(--sunk);color:var(--t3);font-size:11.5px;position:relative}\n.axis i{position:absolute;top:6px;font-style:normal;transform:translateX(-50%)}\n.lane{display:flex;height:46px;border-bottom:1px solid var(--line);align-items:center;position:relative}\n.lane .who{width:300px;flex:none;display:flex;gap:10px;align-items:center;padding:0 20px}\n.lane .tr{flex:1;position:relative;height:100%}\n.lane .tr u{position:absolute;top:14px;height:20px;display:flex;align-items:center;padding:0 7px;border-radius:5px;background:var(--hover);border:1px solid var(--line2);color:var(--t2);font-size:11.5px;text-decoration:none;white-space:nowrap;overflow:hidden}\n.lane .tr u.cur{background:var(--t1);border-color:var(--t1);color:var(--app)}\n.lane .tr u.susp{background:transparent;border-style:dashed;border-color:var(--line2)}\n.lane.sel{background:var(--hover)}\n</style></head><body data-mockup=\"runs-timeline\" data-k=\"runs\"><aside><div class=\"ws\"><b>C</b><span>Chief</span><i>v2.9.57</i></div><nav>\n<a href=\"/needs\" data-k=\"needs\" title=\"Needs you\" aria-label=\"Needs you\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 9.5h3l1 2h3l1-2h3M2.5 9.5l1.5-6h8l1.5 6v3.5h-11z\"/></svg><span class=\"nav-label\">Needs you</span><em class=\"nav-count\">2</em></a>\n<a href=\"/runs\" data-k=\"runs\" class=\"on\" aria-current=\"page\" title=\"Runs\" aria-label=\"Runs\"><svg viewBox=\"0 0 16 16\"><path d=\"M3 4h10M3 8h10M3 12h10\"/></svg><span class=\"nav-label\">Runs</span><em class=\"nav-count\">8</em></a>\n<a href=\"/chat\" data-k=\"chat\" title=\"Chat\" aria-label=\"Chat\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 3h11v8h-6l-3 2.5V11h-2z\"/></svg><span class=\"nav-label\">Chat</span></a>\n<div class=\"sec\">Summary</div>\n<a href=\"/today\" data-k=\"today\" title=\"Today\" aria-label=\"Today\"><svg viewBox=\"0 0 16 16\"><circle cx=\"8\" cy=\"8\" r=\"5.5\"/><path d=\"M8 5v3l2 1.5\"/></svg><span class=\"nav-label\">Today</span></a></nav>\n<div class=\"foot\"><span class=\"d\"></span><span class=\"foot-host\">wsl-node</span><svg data-mockup-action=\"rail-toggle\" aria-expanded=\"true\" title=\"Collapse the sidebar\" aria-label=\"Collapse the sidebar\" viewBox=\"0 0 16 16\"><rect x=\"2.5\" y=\"2.5\" width=\"11\" height=\"11\" rx=\"2\"/><path d=\"M6.5 2.5v11\"/></svg></div></aside>\n<main><header><a class=\"b g\" data-back href=\"/needs\">‹ Needs you</a><h1>Runs</h1><div class=\"modes\"><a class=\"tab\" href=\"/runs?view=list\">List</a><a class=\"tab\" href=\"/runs?view=board\">Board</a><span class=\"tab on\">Timeline</span></div><span class=\"t3\">All · 12:00 → 00:30 · phases</span><span class=\"sp\"></span><div class=\"acts\" data-actions=\"runs\"><span class=\"b g\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 4h11M4.5 8h7M6.5 12h3\"/></svg> Filter</span><span class=\"b p\"><svg viewBox=\"0 0 16 16\"><path d=\"M8 3v10M3 8h10\"/></svg> Run a ticket<kbd style=\"margin-left:4px\">⌘K</kbd></span></div></header>\n<div class=\"body\" style=\"flex-direction:column\"><div class=\"axis\" data-region=\"runs-list\" data-view=\"timeline\" style=\"flex:1;display:block;overflow:hidden\"><i style=\"left:300px;margin-left:-300px\"></i><i style=\"left:calc(300px + (100% - 300px) * 0)\">12:00</i><i style=\"left:calc(300px + (100% - 300px) * 0.24)\">15:00</i><i style=\"left:calc(300px + (100% - 300px) * 0.48)\">18:00</i><i style=\"left:calc(300px + (100% - 300px) * 0.72)\">21:00</i><i style=\"left:calc(300px + (100% - 300px) * 0.96)\">00:00</i>\n<div class=\"lane sel\" style=\"margin-top:26px\"><div class=\"who\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg><span class=\"t2\" style=\"width:64px;white-space:nowrap\">CDT-850</span><span style=\"white-space:nowrap;overflow:hidden;text-overflow:ellipsis\">CI is red since v2.9.53</span></div><div class=\"tr\" style=\"position:absolute;left:300px;right:0\"><u style=\"left:0%;width:2.6%\">plan</u><u style=\"left:2.6%;width:1.4%\">build</u><u style=\"left:4%;width:1.6%\">review</u><u style=\"left:5.6%;width:0%;border-style:dashed\">halt BC7</u><u style=\"left:5.6%;width:0%\">ship</u><u class=\"cur\" style=\"left:5.6%;width:0%\">wrap · v2.9.54</u></div></div>\n<div class=\"lane\"><div class=\"who\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg><span class=\"t2\" style=\"width:64px;white-space:nowrap\">CDT-834</span><span style=\"white-space:nowrap;overflow:hidden;text-overflow:ellipsis\">Suspend a run: unload the runner and free the slot</span></div><div class=\"tr\" style=\"position:absolute;left:300px;right:0\"><u style=\"left:7.1%;width:3.4%\">plan</u><u style=\"left:10.5%;width:4.2%\">build</u><u style=\"left:14.7%;width:2.6%\">review</u><u style=\"left:17.3%;width:1.4%\">QA</u><u class=\"cur\" style=\"left:18.7%;width:1.2%\">ship</u></div></div>\n<div class=\"lane\"><div class=\"who\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg><span class=\"t2\" style=\"width:64px;white-space:nowrap\">CDT-846</span><span style=\"white-space:nowrap;overflow:hidden;text-overflow:ellipsis\">GET /v1/runs takes 10-21 s, chiefd burns 1.5 cores</span></div><div class=\"tr\" style=\"position:absolute;left:300px;right:0\"><u style=\"left:25.3%;width:3%\">plan</u><u style=\"left:28.3%;width:4%\">build</u><u style=\"left:32.3%;width:2.2%\">review</u><u class=\"cur\" style=\"left:34.5%;width:1.6%\">ship</u></div></div>\n<div class=\"lane\"><div class=\"who\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stop)\"/><path d=\"M4.9 4.9l4.2 4.2M9.1 4.9l-4.2 4.2\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\"/></svg><span class=\"t2\" style=\"width:64px;white-space:nowrap\">CDT-855</span><span style=\"white-space:nowrap;overflow:hidden;text-overflow:ellipsis\">A queued driver correction never reaches the run</span></div><div class=\"tr\" style=\"position:absolute;left:300px;right:0\"><u style=\"left:52.3%;width:6%\">plan · 4 stints</u><u style=\"left:58.3%;width:11%\">implement</u><u style=\"left:69.3%;width:12%\">review</u><u style=\"left:81.3%;width:9%\">ship · halt BC7</u><u style=\"left:90.3%;width:4.8%;border-style:dashed\">stopped by you 23:53</u></div></div>\n<div class=\"lane\"><div class=\"who\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"none\" stroke=\"var(--q)\" stroke-width=\"1.5\" stroke-dasharray=\"2.2 2\"/><path d=\"M5.6 4.8v4.4M8.4 4.8v4.4\" stroke=\"var(--q)\" stroke-width=\"1.4\" stroke-linecap=\"round\"/></svg><span class=\"t2\" style=\"width:64px;white-space:nowrap\">CDT-854</span><span style=\"white-space:nowrap;overflow:hidden;text-overflow:ellipsis\">A halted run writes its own operator ruling</span></div><div class=\"tr\" style=\"position:absolute;left:300px;right:0\"><u style=\"left:75.5%;width:2.9%\">plan · halt BC1 21:42</u><u class=\"susp\" style=\"left:78.4%;width:6%\">suspended 21:48 · slot released</u></div></div>\n<div class=\"lane\"><div class=\"who\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg><span class=\"t2\" style=\"width:68px;white-space:nowrap\">CDT-865</span><span style=\"white-space:nowrap;overflow:hidden;text-overflow:ellipsis\">Chief journey: journeys, navigation model, mockups</span></div><div class=\"tr\" style=\"position:absolute;left:300px;right:0\"><u style=\"left:91.5%;width:2%\">scope</u><u class=\"cur\" style=\"left:93.5%;width:6.5%\">implement · stint 1</u></div></div>\n<div class=\"lane\"><div class=\"who\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg><span class=\"t2\" style=\"width:68px;white-space:nowrap\">CDT-855-r2</span><span style=\"white-space:nowrap;overflow:hidden;text-overflow:ellipsis\">Corrections reach the run (recovery of CDT-855)</span></div><div class=\"tr\" style=\"position:absolute;left:300px;right:0\"><u class=\"cur\" style=\"left:95.1%;width:4.9%\">ship · gate open</u></div></div>\n<div style=\"position:absolute;left:0;right:0;bottom:0;padding:10px 20px;color:var(--t3);font-size:12px\">7 lanes · one lane per run, one segment per lifecycle phase (CDT-847) · click a lane to open the run detail in place</div>\n</div></div></main><script>const t=location.hash.slice(1)||\"light\";document.body.classList.add(t)</script></body></html>\n","run-detail-overlay":"<!doctype html><html><head><meta charset=\"utf-8\"><title>Run detail overlay (option B) — Chief journey mockup</title><link rel=\"stylesheet\" href=\"../chief-linear/ui.css\"><style>\nheader .acts{margin-top:0}\n.modes{display:flex;gap:2px}\n.tabs{display:flex;gap:2px;border-bottom:1px solid var(--line);margin-bottom:14px}\n.tabs span{height:26px;display:flex;align-items:center;padding:0 9px;border-radius:5px 5px 0 0;color:var(--t2);font-size:12px}\n.tabs span.on{color:var(--t1);background:var(--hover)}\n.card2{position:fixed;left:50%;top:72px;width:900px;transform:translateX(-50%);background:var(--app);border:1px solid var(--line2);border-radius:12px;box-shadow:0 24px 60px rgba(0,0,0,.22);padding:18px 22px;max-height:760px;overflow:hidden}\n.dark .card2{box-shadow:0 24px 60px rgba(0,0,0,.55)}\n.cols{display:grid;grid-template-columns:1fr 320px;gap:22px}\n.grid2{display:grid;grid-template-columns:92px 1fr;row-gap:9px;align-content:start;align-self:start;font-size:12.5px}\n.grid2 div:nth-child(odd){color:var(--t2)}\n.grid2 div{display:flex;align-items:center;gap:7px}\n</style></head><body data-mockup=\"run-detail-overlay\" data-k=\"runs\"><aside><div class=\"ws\"><b>C</b><span>Chief</span><i>v2.9.57</i></div><nav>\n<a href=\"/needs\" data-k=\"needs\" title=\"Needs you\" aria-label=\"Needs you\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 9.5h3l1 2h3l1-2h3M2.5 9.5l1.5-6h8l1.5 6v3.5h-11z\"/></svg><span class=\"nav-label\">Needs you</span><em class=\"nav-count\">2</em></a>\n<a href=\"/runs\" data-k=\"runs\" class=\"on\" aria-current=\"page\" title=\"Runs\" aria-label=\"Runs\"><svg viewBox=\"0 0 16 16\"><path d=\"M3 4h10M3 8h10M3 12h10\"/></svg><span class=\"nav-label\">Runs</span><em class=\"nav-count\">8</em></a>\n<a href=\"/chat\" data-k=\"chat\" title=\"Chat\" aria-label=\"Chat\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 3h11v8h-6l-3 2.5V11h-2z\"/></svg><span class=\"nav-label\">Chat</span></a>\n<div class=\"sec\">Summary</div>\n<a href=\"/today\" data-k=\"today\" title=\"Today\" aria-label=\"Today\"><svg viewBox=\"0 0 16 16\"><circle cx=\"8\" cy=\"8\" r=\"5.5\"/><path d=\"M8 5v3l2 1.5\"/></svg><span class=\"nav-label\">Today</span></a></nav>\n<div class=\"foot\"><span class=\"d\"></span><span class=\"foot-host\">wsl-node</span><svg data-mockup-action=\"rail-toggle\" aria-expanded=\"true\" title=\"Collapse the sidebar\" aria-label=\"Collapse the sidebar\" viewBox=\"0 0 16 16\"><rect x=\"2.5\" y=\"2.5\" width=\"11\" height=\"11\" rx=\"2\"/><path d=\"M6.5 2.5v11\"/></svg></div></aside>\n<main><header><a class=\"b g\" data-back href=\"/needs\">‹ Needs you</a><h1>Runs</h1><div class=\"modes\"><span class=\"tab on\">List</span><a class=\"tab\" href=\"/runs?view=board\">Board</a><a class=\"tab\" href=\"/runs?view=timeline\">Timeline</a></div><span class=\"t3\">All · host grok</span><span class=\"sp\"></span><div class=\"acts\" data-actions=\"runs\"><span class=\"b g\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 4h11M4.5 8h7M6.5 12h3\"/></svg> Filter</span><span class=\"b p\"><svg viewBox=\"0 0 16 16\"><path d=\"M8 3v10M3 8h10\"/></svg> Run a ticket</span></div></header>\n<div class=\"body\"><div class=\"list\" data-region=\"runs-list\" data-view=\"list\">\n<div class=\"grp\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stall)\"/><path d=\"M7 3.8v3.7\" stroke=\"#fff\" stroke-width=\"1.6\" stroke-linecap=\"round\"/><circle cx=\"7\" cy=\"9.9\" r=\".95\" fill=\"#fff\"/></svg>Needs you<span class=\"n\">2</span></div>\n<div class=\"row sel\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stall)\"/><path d=\"M7 3.8v3.7\" stroke=\"#fff\" stroke-width=\"1.6\" stroke-linecap=\"round\"/><circle cx=\"7\" cy=\"9.9\" r=\".95\" fill=\"#fff\"/></svg><span class=\"id\">CDT-854</span><span class=\"ti\">A halted run writes its own operator ruling and ships</span><span class=\"m\">Halted at plan-approve, BC1</span><span class=\"chip\">grok</span><span class=\"age\">2h</span></div>\n<div class=\"row\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stop)\"/><path d=\"M4.9 4.9l4.2 4.2M9.1 4.9l-4.2 4.2\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\"/></svg><span class=\"id\">CDT-855</span><span class=\"ti\">A queued driver correction never reaches the run</span><span class=\"m\">Stopped by you · superseded by CDT-855-r2</span><span class=\"chip\">grok</span><span class=\"age\">2h</span></div>\n<div class=\"grp\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg>Running<span class=\"n\">2</span></div>\n<div class=\"row\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg><span class=\"id\">CDT-865</span><span class=\"ti\">Chief journey: operator journeys, navigation model, and mockups</span><span class=\"m\">Stint 1 · last output 3 s ago</span><span class=\"chip\">grok</span><span class=\"age\">28m</span></div>\n<div class=\"row\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg><span class=\"id\">CDT-855-r2</span><span class=\"ti\">Corrections reach the run (recovery: resume at the ship gate)</span><span class=\"m\">Stint 1 · ship gate open</span><span class=\"chip\">grok</span><span class=\"age\">4m</span></div>\n<div class=\"grp\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg>Done<span class=\"n\">4</span></div>\n<div class=\"row\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg><span class=\"id\">CDT-850</span><span class=\"ti\">CI is red since v2.9.53: CDT-840 tests fail in control-plane job</span><span class=\"m\">Shipped v2.9.54</span><span class=\"chip\">grok</span><span class=\"age\">12h</span></div>\n<div class=\"row\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg><span class=\"id\">CDT-846</span><span class=\"ti\">GET /v1/runs takes 10-21 s and chiefd burns 1.5 cores</span><span class=\"m\">Shipped v2.9.55</span><span class=\"chip\">grok</span><span class=\"age\">8h</span></div>\n</div>\n<div class=\"ov\"></div>\n<div class=\"card2\"><div style=\"display:flex;align-items:center;gap:8px;margin-bottom:8px\"><span class=\"t2\">Runs</span><span class=\"t3\">›</span><span style=\"font-size:15px;font-weight:600\">CDT-854</span><span class=\"t2\">— A halted run writes its own operator ruling and ships</span><span class=\"sp\"></span><span class=\"b g\" data-back data-action=\"close\" title=\"Close the overlay (Esc)\">✕ Close</span></div>\n<div class=\"tabs\" data-region=\"run-detail-tabs\"><span class=\"on\" data-tab=\"overview\">Overview</span><span data-tab=\"output\">Output</span><span data-tab=\"stages\">Stages</span><span data-tab=\"journal\">Activity</span><span data-tab=\"decisions\">Decisions</span></div>\n<div class=\"cols\"><div>\n<div class=\"h3\">Why it stopped</div><p class=\"t2\" style=\"margin-bottom:14px;line-height:1.5\">TL-IC consensus not reached after the light-tier single rework (2 review rounds). AC2 unproven: the recorded stop fixture shows the boundary <span class=\"mono\">tool_call_update</span> in progress before the cancelled turn end.</p>\n<div class=\"h3\">Session output</div>\n<div class=\"log\" style=\"min-height:120px;margin-bottom:14px\"><span class=\"t3\">21:31</span> tool_execution_end edit<br><span class=\"t3\">21:34</span> message: AC2 needs a cancel assertion<br><span class=\"t3\">21:41</span> turn_end<br><span class=\"t3\">21:42</span> Run halted · workflow decision · plan approval<br><span class=\"t3\">21:42</span> Decision recorded · plan approval · halt · decided by auto<br><span class=\"t3\">21:48</span> Run suspended · suspended by the operator</div>\n<div class=\"h3\">Answer the gate</div><textarea rows=\"2\" placeholder=\"Record the ruling, then resume the same session\"></textarea>\n<div class=\"acts\" data-actions=\"run detail\"><span class=\"b p\" data-action=\"answer\">Answer</span><span class=\"b\" data-action=\"stop\">Stop</span><span class=\"b\" data-action=\"resume\">Resume</span><span class=\"b\" data-action=\"suspend\">Suspend</span></div>\n\n</div><div class=\"grid2\">\n<div>State</div><div><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"none\" stroke=\"var(--q)\" stroke-width=\"1.5\" stroke-dasharray=\"2.2 2\"/><path d=\"M5.6 4.8v4.4M8.4 4.8v4.4\" stroke=\"var(--q)\" stroke-width=\"1.4\" stroke-linecap=\"round\"/></svg> suspended · <span class=\"mono\">slot: released</span></div>\n<div>Halt</div><div><span class=\"mono\">Workflow decision</span> · plan-approve</div>\n<div>Blocking</div><div><span class=\"mono\">BC1</span> · retry 0 of 0</div>\n<div>Host</div><div>grok · native · Resume: Available</div>\n<div>Model</div><div>tier-default</div>\n<div>Workflow</div><div>orchestrate · stint 2</div>\n<div>Phase</div><div>plan</div>\n<div>Owner</div><div class=\"mono\">node-agent-1315636</div>\n<div>Heartbeat</div><div class=\"mono\">21:48:38Z</div>\n<div>Cap</div><div>86400 s wall-clock</div></div></div></div>\n</div></main><script>const t=location.hash.slice(1)||\"light\";document.body.classList.add(t)</script></body></html>\n","run-ticket-dialog":"<!doctype html><html><head><meta charset=\"utf-8\"><title>Run a ticket — dialog (option B) — Chief journey mockup</title><link rel=\"stylesheet\" href=\"../chief-linear/ui.css\"><style>\nheader .acts{margin-top:0}\n.dlg{position:fixed;left:50%;top:96px;width:620px;transform:translateX(-50%);background:var(--app);border:1px solid var(--line2);border-radius:12px;box-shadow:0 24px 60px rgba(0,0,0,.22);padding:18px 22px;z-index:2}\n.dark .dlg{box-shadow:0 24px 60px rgba(0,0,0,.55)}\n.form{display:grid;grid-template-columns:104px 1fr;gap:10px 12px;align-items:center;margin:14px 0 4px}\n.form label{color:var(--t2);font-size:12px}\n.ch{display:flex;gap:6px;flex-wrap:wrap}\n.pv{background:var(--sunk);border:1px solid var(--line);border-radius:6px;padding:8px 10px;font-family:Mono,monospace;font-size:12px;color:var(--t1)}\n.msg{display:flex;gap:10px;margin-bottom:14px}\n.bub{max-width:70%;border:1px solid var(--line2);border-radius:10px;padding:8px 12px;line-height:1.5}\n.bub.me{background:var(--btn);color:var(--btn-t);border-color:var(--btn)}\n</style></head><body data-mockup=\"run-ticket-dialog\" data-k=\"chat\"><aside><div class=\"ws\"><b>C</b><span>Chief</span><i>v2.9.57</i></div><nav>\n<a href=\"/needs\" data-k=\"needs\" title=\"Needs you\" aria-label=\"Needs you\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 9.5h3l1 2h3l1-2h3M2.5 9.5l1.5-6h8l1.5 6v3.5h-11z\"/></svg><span class=\"nav-label\">Needs you</span><em class=\"nav-count\">2</em></a>\n<a href=\"/runs\" data-k=\"runs\" title=\"Runs\" aria-label=\"Runs\"><svg viewBox=\"0 0 16 16\"><path d=\"M3 4h10M3 8h10M3 12h10\"/></svg><span class=\"nav-label\">Runs</span><em class=\"nav-count\">8</em></a>\n<a href=\"/chat\" data-k=\"chat\" class=\"on\" aria-current=\"page\" title=\"Chat\" aria-label=\"Chat\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 3h11v8h-6l-3 2.5V11h-2z\"/></svg><span class=\"nav-label\">Chat</span></a>\n<div class=\"sec\">Summary</div>\n<a href=\"/today\" data-k=\"today\" title=\"Today\" aria-label=\"Today\"><svg viewBox=\"0 0 16 16\"><circle cx=\"8\" cy=\"8\" r=\"5.5\"/><path d=\"M8 5v3l2 1.5\"/></svg><span class=\"nav-label\">Today</span></a></nav>\n<div class=\"foot\"><span class=\"d\"></span><span class=\"foot-host\">wsl-node</span><svg data-mockup-action=\"rail-toggle\" aria-expanded=\"true\" title=\"Collapse the sidebar\" aria-label=\"Collapse the sidebar\" viewBox=\"0 0 16 16\"><rect x=\"2.5\" y=\"2.5\" width=\"11\" height=\"11\" rx=\"2\"/><path d=\"M6.5 2.5v11\"/></svg></div></aside>\n<main><header><a class=\"b g\" data-back href=\"/needs\">‹ Needs you</a><h1>Chat</h1><span class=\"t3\">with Chief · wsl-node</span><span class=\"sp\"></span><div class=\"acts\" data-actions=\"chat\"><span class=\"b p\">Run a ticket<kbd style=\"margin-left:4px\">⌘K</kbd></span></div></header>\n<div class=\"body\"><div style=\"flex:1;padding:22px 32px;overflow:hidden\">\n<div class=\"msg\"><span class=\"av\">C</span><div class=\"bub\">CDT-854 is halted at its plan gate and CDT-855 was stopped by you. Two open halts, <span class=\"mono\">BC1</span> and <span class=\"mono\">Stopped by you</span>. <a href=\"/needs\" style=\"color:inherit\">Answer them</a>.</div></div>\n<div class=\"msg\" style=\"justify-content:flex-end\"><div class=\"bub me\">Also start the Timeline stages work.</div></div>\n<div class=\"ov\"></div>\n<div class=\"dlg\"><div style=\"display:flex;align-items:center;gap:8px\"><span style=\"font-size:15px;font-weight:600\">Run a ticket</span><span class=\"t3\">from Chat — the thread stays behind</span><span class=\"sp\"></span><span class=\"b g\" data-back data-action=\"close\" title=\"Cancel and return to Chat, scroll kept (Esc)\">✕ Cancel</span></div>\n<div class=\"form\"><label>Ticket</label><input class=\"in mono\" value=\"CDT-847\">\n<label>Workflow</label><div class=\"ch\"><span class=\"b\">orchestrate</span><span class=\"b\">kickoff</span><span class=\"b\">epic</span><span class=\"b\">debug</span></div>\n<label>Tier</label><div class=\"ch\"><span class=\"b\">light</span><span class=\"b p\">standard</span><span class=\"b\">full</span></div>\n<label>Host</label><div class=\"ch\"><span class=\"b p\">grok</span><span class=\"b\">claude</span><span class=\"b\">omp</span></div>\n<label>Model</label><div class=\"ch\"><span class=\"b p\">tier-default</span><span class=\"b\">opus</span><span class=\"b\">sonnet</span></div>\n<label>Autopilot</label><div class=\"ch\"><span class=\"b p\">patch</span><span class=\"b\">minor</span><span class=\"b\">off</span></div>\n<label>Premise</label><div class=\"pv\">/orchestrate CDT-847 --tier=standard --autopilot=patch</div></div>\n<div class=\"t3\" style=\"font-size:11.5px;margin:10px 0 2px\">The run starts when capacity is free; otherwise it waits in the queue.</div>\n<div class=\"acts\" data-actions=\"run a ticket\"><span class=\"b p\" data-action=\"run\">Run</span><span class=\"b\" data-action=\"cancel\">Cancel</span></div>\n</div>\n</div></div></main><script>const t=location.hash.slice(1)||\"light\";document.body.classList.add(t)</script></body></html>\n","chat":"<!doctype html><html><head><meta charset=\"utf-8\"><title>Chat — Chief journey mockup</title><link rel=\"stylesheet\" href=\"../chief-linear/ui.css\"><style>\nheader .acts{margin-top:0}\n.thread{flex:1;padding:22px 32px 0;overflow:hidden;display:flex;flex-direction:column}\n.msg{display:flex;gap:10px;margin-bottom:16px}\n.msg.me{justify-content:flex-end}\n.bub{max-width:66%;border:1px solid var(--line2);border-radius:10px;padding:9px 13px;line-height:1.5}\n.bub.me{background:var(--btn);color:var(--btn-t);border-color:var(--btn)}\n.bub .meta{color:var(--t3);font-size:11.5px;margin-top:6px}\n.bub.me .meta{color:var(--btn-t);opacity:.7}\n.run{display:inline-flex;align-items:center;gap:6px;border:1px solid var(--line2);border-radius:10px;padding:1px 8px;font-size:12px;color:var(--t2);text-decoration:none}\n.bub.me .run{border-color:var(--btn-t);color:var(--btn-t)}\n.composer{border-top:1px solid var(--line);padding:12px 16px;display:flex;gap:8px;align-items:center}\n.ctx{width:300px;flex:none;border-left:1px solid var(--line);padding:16px 18px;overflow:hidden}\n.kv{display:grid;grid-template-columns:88px 1fr;row-gap:8px;font-size:12px}\n.kv div:nth-child(odd){color:var(--t2)}\n</style></head><body data-mockup=\"chat\" data-k=\"chat\"><aside><div class=\"ws\"><b>C</b><span>Chief</span><i>v2.9.57</i></div><nav>\n<a href=\"/needs\" data-k=\"needs\" title=\"Needs you\" aria-label=\"Needs you\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 9.5h3l1 2h3l1-2h3M2.5 9.5l1.5-6h8l1.5 6v3.5h-11z\"/></svg><span class=\"nav-label\">Needs you</span><em class=\"nav-count\">2</em></a>\n<a href=\"/runs\" data-k=\"runs\" title=\"Runs\" aria-label=\"Runs\"><svg viewBox=\"0 0 16 16\"><path d=\"M3 4h10M3 8h10M3 12h10\"/></svg><span class=\"nav-label\">Runs</span><em class=\"nav-count\">8</em></a>\n<a href=\"/chat\" data-k=\"chat\" class=\"on\" aria-current=\"page\" title=\"Chat\" aria-label=\"Chat\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 3h11v8h-6l-3 2.5V11h-2z\"/></svg><span class=\"nav-label\">Chat</span></a>\n<div class=\"sec\">Summary</div>\n<a href=\"/today\" data-k=\"today\" title=\"Today\" aria-label=\"Today\"><svg viewBox=\"0 0 16 16\"><circle cx=\"8\" cy=\"8\" r=\"5.5\"/><path d=\"M8 5v3l2 1.5\"/></svg><span class=\"nav-label\">Today</span></a></nav>\n<div class=\"foot\"><span class=\"d\"></span><span class=\"foot-host\">wsl-node</span><svg data-mockup-action=\"rail-toggle\" aria-expanded=\"true\" title=\"Collapse the sidebar\" aria-label=\"Collapse the sidebar\" viewBox=\"0 0 16 16\"><rect x=\"2.5\" y=\"2.5\" width=\"11\" height=\"11\" rx=\"2\"/><path d=\"M6.5 2.5v11\"/></svg></div></aside>\n<main><header><a class=\"b g\" data-back href=\"/needs\">‹ Needs you</a><h1>Chat</h1><span class=\"t3\">one thread with Chief · wsl-node</span><span class=\"sp\"></span><div class=\"acts\" data-actions=\"chat\"><span class=\"b\">Steer a run</span><span class=\"b p\"><svg viewBox=\"0 0 16 16\"><path d=\"M8 3v10M3 8h10\"/></svg> Run a ticket<kbd style=\"margin-left:4px\">⌘K</kbd></span></div></header>\n<div class=\"body\"><div class=\"thread\">\n<div class=\"msg\"><span class=\"av\">C</span><div class=\"bub\"><a class=\"run\" href=\"/runs/CDT-854\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stall)\"/><path d=\"M7 3.8v3.7\" stroke=\"#fff\" stroke-width=\"1.6\" stroke-linecap=\"round\"/><circle cx=\"7\" cy=\"9.9\" r=\".95\" fill=\"#fff\"/></svg> CDT-854</a> halted at 21:42 — <span class=\"mono\">Workflow decision</span>, gate plan-approve, <span class=\"mono\">BC1</span>. The gate has no consensus after 2 review rounds. It is suspended, so the Slot is free.<div class=\"meta\">21:48 · current run</div></div></div>\n<div class=\"msg me\"><div class=\"bub\">Leave 854 to me. Why did CDT-855 stop?<div class=\"meta\">21:51</div></div></div>\n<div class=\"msg\"><span class=\"av\">C</span><div class=\"bub\"><a class=\"run\" href=\"/runs/CDT-855\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stop)\"/><path d=\"M4.9 4.9l4.2 4.2M9.1 4.9l-4.2 4.2\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\"/></svg> CDT-855</a> — <span class=\"mono\">Stopped by you</span> at 23:53: stopped by the operator (pid 2022310), <span class=\"mono\"></span>. Its recovery run <a class=\"run\" href=\"/runs/CDT-855-r2\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg> CDT-855-r2</a> is running in phase <span class=\"mono\">ship</span> with the ship gate open (awaiting your answer).<div class=\"meta\">23:54 · current run</div></div></div>\n<div class=\"msg me\"><div class=\"bub\">Start CDT-847 — the Timeline stages work. Light tier, autopilot patch.<div class=\"meta\">23:56</div></div></div>\n<div class=\"msg\"><span class=\"av\">C</span><div class=\"bub\">Say <kbd>⌘K</kbd> and I will open the route form with those fields filled in.<div class=\"meta\">23:56</div></div></div>\n<div class=\"composer\"><input class=\"in\" placeholder=\"Tell Chief what to do — Steer lands at a run's next step boundary\"><span class=\"b p\" data-action=\"send\">Send</span></div>\n</div><div class=\"ctx\"><div class=\"t2\" style=\"font-size:12px;margin-bottom:10px\">This thread mentions</div>\n<div style=\"display:flex;flex-direction:column;gap:8px;align-items:flex-start\">\n<a class=\"run\" href=\"/runs/CDT-854\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stall)\"/><path d=\"M7 3.8v3.7\" stroke=\"#fff\" stroke-width=\"1.6\" stroke-linecap=\"round\"/><circle cx=\"7\" cy=\"9.9\" r=\".95\" fill=\"#fff\"/></svg> CDT-854 · plan-approve</a>\n<a class=\"run\" href=\"/runs/CDT-855\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stop)\"/><path d=\"M4.9 4.9l4.2 4.2M9.1 4.9l-4.2 4.2\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\"/></svg> CDT-855 · stopped</a>\n<a class=\"run\" href=\"/runs/CDT-855-r2\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg> CDT-855-r2 · ship</a></div>\n<div class=\"t2\" style=\"font-size:12px;margin:20px 0 10px\">Node</div>\n<div class=\"kv\"><div>Node</div><div>wsl-node</div><div>Hosts</div><div>grok · native</div><div>Slots</div><div>0 in use</div><div>Model</div><div>tier-default</div></div>\n<div class=\"t3\" style=\"margin-top:18px;font-size:11.5px\">Runs has the full list; this panel names only runs in the thread.</div>\n</div></div></main><script>const t=location.hash.slice(1)||\"light\";document.body.classList.add(t)</script></body></html>\n","today":"<!doctype html><html><head><meta charset=\"utf-8\"><title>Today — Chief journey mockup</title><link rel=\"stylesheet\" href=\"../chief-linear/ui.css\"><style>\nheader .acts{margin-top:0}\n.wrap{max-width:820px}\n.counts{display:flex;gap:10px;margin-bottom:6px}\n.count{flex:1;border:1px solid var(--line);border-radius:8px;padding:10px 12px}\n.count b{display:block;font-size:18px;font-weight:600}\n.count span{color:var(--t2);font-size:12px}\n.line{display:flex;gap:10px;align-items:center;padding:10px 14px;border-bottom:1px solid var(--line);text-decoration:none;color:inherit}\n.line:last-child{border-bottom:0}\n.line .id{width:78px;color:var(--t2);font-variant-numeric:tabular-nums}\n.line .ti{flex:1;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}\n.tag{border:1px solid var(--line2);border-radius:10px;padding:0 7px;color:var(--t2);font-size:12px}\n</style></head><body data-mockup=\"today\" data-k=\"today\"><aside><div class=\"ws\"><b>C</b><span>Chief</span><i>v2.9.57</i></div><nav>\n<a href=\"/needs\" data-k=\"needs\" title=\"Needs you\" aria-label=\"Needs you\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 9.5h3l1 2h3l1-2h3M2.5 9.5l1.5-6h8l1.5 6v3.5h-11z\"/></svg><span class=\"nav-label\">Needs you</span><em class=\"nav-count\">2</em></a>\n<a href=\"/runs\" data-k=\"runs\" title=\"Runs\" aria-label=\"Runs\"><svg viewBox=\"0 0 16 16\"><path d=\"M3 4h10M3 8h10M3 12h10\"/></svg><span class=\"nav-label\">Runs</span><em class=\"nav-count\">8</em></a>\n<a href=\"/chat\" data-k=\"chat\" title=\"Chat\" aria-label=\"Chat\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 3h11v8h-6l-3 2.5V11h-2z\"/></svg><span class=\"nav-label\">Chat</span></a>\n<div class=\"sec\">Summary</div>\n<a href=\"/today\" data-k=\"today\" class=\"on\" aria-current=\"page\" title=\"Today\" aria-label=\"Today\"><svg viewBox=\"0 0 16 16\"><circle cx=\"8\" cy=\"8\" r=\"5.5\"/><path d=\"M8 5v3l2 1.5\"/></svg><span class=\"nav-label\">Today</span></a></nav>\n<div class=\"foot\"><span class=\"d\"></span><span class=\"foot-host\">wsl-node</span><svg data-mockup-action=\"rail-toggle\" aria-expanded=\"true\" title=\"Collapse the sidebar\" aria-label=\"Collapse the sidebar\" viewBox=\"0 0 16 16\"><rect x=\"2.5\" y=\"2.5\" width=\"11\" height=\"11\" rx=\"2\"/><path d=\"M6.5 2.5v11\"/></svg></div></aside>\n<main><header><a class=\"b g\" data-back href=\"/needs\">‹ Needs you</a><h1>Today</h1><span class=\"t3\">2026-12-17 · wsl-node</span><span class=\"sp\"></span><div class=\"acts\" data-actions=\"today\"><a class=\"b\" href=\"/needs\">Open the halts<em style=\"font-style:normal;margin-left:4px\">2</em></a><span class=\"b p\"><svg viewBox=\"0 0 16 16\"><path d=\"M8 3v10M3 8h10\"/></svg> Run a ticket<kbd style=\"margin-left:4px\">⌘K</kbd></span></div></header>\n<div class=\"body\"><div style=\"flex:1;overflow:hidden\"><div class=\"wrap\" style=\"padding:26px 24px\">\n<div class=\"counts\">\n<div class=\"count\"><b>8</b><span>all runs</span></div>\n<div class=\"count\"><b>2</b><span>open halts</span></div>\n<div class=\"count\"><b>3</b><span>answered today</span></div>\n<div class=\"count\"><b>3</b><span>ships landed</span></div>\n<div class=\"count\"><b>2</b><span>running now</span></div></div>\n<div class=\"sh\">Needs an answer</div><div class=\"box\">\n<a class=\"line\" href=\"/needs\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stall)\"/><path d=\"M7 3.8v3.7\" stroke=\"#fff\" stroke-width=\"1.6\" stroke-linecap=\"round\"/><circle cx=\"7\" cy=\"9.9\" r=\".95\" fill=\"#fff\"/></svg><span class=\"id\">CDT-854</span><span class=\"ti\">plan-approve · BC1 — TL-IC consensus not reached after the light-tier single rework</span><span class=\"tag\">suspended</span><span class=\"t3\">21:42</span></a>\n<a class=\"line\" href=\"/needs\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stop)\"/><path d=\"M4.9 4.9l4.2 4.2M9.1 4.9l-4.2 4.2\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\"/></svg><span class=\"id\">CDT-855</span><span class=\"ti\">Stopped by you — stopped by the operator (pid 2022310) · superseded by CDT-855-r2</span><span class=\"tag\">halted</span><span class=\"t3\">23:53</span></a></div>\n<div class=\"sh\">Decisions answered today</div><div class=\"box\">\n<a class=\"line\" href=\"/runs/CDT-850/events\"><span class=\"id\">CDT-850</span><span class=\"ti\">ship-choice · approve after <span class=\"mono\">BC7</span> (AC7 CONTRADICTED) — resumed, then shipped</span><span class=\"tag\">decided_by operator</span><span class=\"t3\">12:42</span></a>\n<a class=\"line\" href=\"/runs/CDT-855/events\"><span class=\"id\">CDT-855</span><span class=\"ti\">plan-approve · override of the BC5 reroute — iteration cap 25, cap 86400 s</span><span class=\"tag\">decided_by operator</span><span class=\"t3\">18:32</span></a>\n<a class=\"line\" href=\"/runs/CDT-854/events\"><span class=\"id\">CDT-854</span><span class=\"ti\">plan-approve · halt recorded by the run itself, <span class=\"mono\">BC1</span></span><span class=\"tag\">decided_by auto</span><span class=\"t3\">21:42</span></a></div>\n<div class=\"sh\">Ships that landed</div><div class=\"box\">\n<a class=\"line\" href=\"/runs/CDT-850/events\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg><span class=\"id\">v2.9.54</span><span class=\"ti\">CDT-850 — CI is red since v2.9.53: CDT-840 tests fail in the control-plane job and macOS lane</span><span class=\"t3\">12:42</span></a>\n<a class=\"line\" href=\"/runs/CDT-846/events\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg><span class=\"id\">v2.9.55</span><span class=\"ti\">CDT-846 — GET /v1/runs took 10-21 s, chiefd burned 1.5 cores</span><span class=\"t3\">16:31</span></a>\n<a class=\"line\" href=\"/runs/CDT-834/events\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--done)\"/><path d=\"M4.4 7.2l1.8 1.8 3.5-3.7\" fill=\"none\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/></svg><span class=\"id\">v2.9.56</span><span class=\"ti\">CDT-834 — Suspend a run: unload the runner and free the Slot, then resume the same session</span><span class=\"t3\">14:29</span></a></div>\n<div class=\"sh\">Working now</div><div class=\"box\" style=\"padding:12px 14px;color:var(--t2)\">\n<svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg> 2 runs working · <a href=\"/runs?view=timeline\" style=\"color:var(--t1);text-decoration:none\">Open Timeline</a></div>\n<div class=\"t3\" style=\"margin-top:16px;font-size:11.5px\">Today names ships, decisions, and open halts. The full runs list is on the Runs page.</div>\n</div></div></div></main><script>const t=location.hash.slice(1)||\"light\";document.body.classList.add(t)</script></body></html>\n","phone-needs":"<!doctype html><html><head><meta charset=\"utf-8\"><title>Phone — Needs you — Chief journey mockup</title><link rel=\"stylesheet\" href=\"../chief-linear/ui.css\"><style>\nhtml,body{height:844px;width:390px;overflow:hidden}\nbody{display:block;position:relative}\n.ph-h{display:flex;align-items:center;gap:8px;padding:18px 16px 12px}\n.ph-h h1{font-size:20px;font-weight:600}\n.card{background:var(--chip);border:1px solid var(--line2);border-radius:10px;padding:12px 14px;margin:0 16px 10px}\n.card .top{display:flex;align-items:center;gap:8px;color:var(--t2);font-size:12px;margin-bottom:6px}\n.card .ti{line-height:1.4;margin-bottom:8px}\n.card .why{color:var(--t2);font-size:12px;line-height:1.45;border-top:1px solid var(--line);padding-top:8px}\n\n\n.rail{position:fixed;left:0;right:0;bottom:0;display:flex;border-top:1px solid var(--line);background:var(--side);padding:8px 0 calc(6px + env(safe-area-inset-bottom, 0))}\n.rail a{flex:1;display:flex;flex-direction:column;align-items:center;gap:3px;color:var(--t2);font-size:11px;text-decoration:none}\n.rail a svg{width:17px;height:17px;stroke:currentColor;fill:none;stroke-width:1.5}\n.rail a.on{color:var(--t1)}\n.gap{height:120px}\n</style></head><body data-mockup=\"phone-needs\" data-k=\"needs\">\n<div class=\"ph-h\"><b style=\"width:20px;height:20px;border-radius:5px;background:var(--t1);color:var(--app);display:grid;place-items:center;font-size:11px\">C</b><h1>Needs you</h1><span class=\"t3\">2</span><span class=\"sp\"></span><span class=\"chip\">wsl-node</span><span class=\"b p\" data-mockup-action=\"ticket\" role=\"button\" aria-label=\"Run a ticket\" title=\"Run a ticket\"><svg viewBox=\"0 0 16 16\"><path d=\"M8 3v10M3 8h10\"/></svg></span></div>\n<div class=\"card\"><div class=\"top\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stall)\"/><path d=\"M7 3.8v3.7\" stroke=\"#fff\" stroke-width=\"1.6\" stroke-linecap=\"round\"/><circle cx=\"7\" cy=\"9.9\" r=\".95\" fill=\"#fff\"/></svg><span>CDT-854</span><span>·</span><span>2h 12m</span><span class=\"sp\"></span><span>suspended</span></div><div class=\"ti\">A halted run writes its own operator ruling and ships</div><div class=\"t2\" style=\"font-size:12px;margin-bottom:8px\">plan-approve · <span class=\"mono\">BC1</span> · no TL-IC consensus after 2 review rounds</div>\n<div style=\"display:flex;gap:6px\"><span class=\"b p\" data-action=\"answer\">Answer</span><span class=\"b\" data-action=\"resume\">Resume</span><span class=\"b\" data-action=\"stop\">Stop</span></div></div>\n<div class=\"card\"><div class=\"top\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stop)\"/><path d=\"M4.9 4.9l4.2 4.2M9.1 4.9l-4.2 4.2\" stroke=\"#fff\" stroke-width=\"1.5\" stroke-linecap=\"round\"/></svg><span>CDT-855</span><span>·</span><span>2h 01m</span><span class=\"sp\"></span><span>halted</span></div><div class=\"ti\">A queued driver correction never reaches the run</div><div class=\"t2\" style=\"font-size:12px;margin-bottom:8px\"><span class=\"mono\">Stopped by you</span> · stopped by you · superseded by CDT-855-r2</div>\n<div style=\"display:flex;gap:6px\"><span class=\"b p\" data-action=\"answer\">Answer</span><span class=\"b\" data-action=\"stop\">Stop</span></div></div>\n<div class=\"card\" style=\"display:flex;align-items:center;gap:8px\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"5.5\" fill=\"none\" stroke=\"var(--run)\" stroke-width=\"1.5\"/><path d=\"M7 3.5a3.5 3.5 0 010 7z\" fill=\"var(--run)\"/></svg><div style=\"flex:1;font-size:12.5px\">2 running · 1 suspended · 3 ships landed</div><span class=\"t2\" style=\"font-size:12px\">Runs ›</span></div>\n<div class=\"gap\"></div>\n\n<div class=\"rail\"><a class=\"on\" aria-current=\"page\" href=\"/needs\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 9.5h3l1 2h3l1-2h3M2.5 9.5l1.5-6h8l1.5 6v3.5h-11z\"/></svg>Needs you</a><a href=\"/runs\"><svg viewBox=\"0 0 16 16\"><path d=\"M3 4h10M3 8h10M3 12h10\"/></svg>Runs</a><a href=\"/chat\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 3h11v8h-6l-3 2.5V11h-2z\"/></svg>Chat</a><a href=\"/today\"><svg viewBox=\"0 0 16 16\"><circle cx=\"8\" cy=\"8\" r=\"5.5\"/><path d=\"M8 5v3l2 1.5\"/></svg>Today</a></div>\n\n<script>const t=location.hash.slice(1)||\"light\";document.body.classList.add(t)</script></body></html>\n","phone-run-detail":"<!doctype html><html><head><meta charset=\"utf-8\"><title>Phone — run detail — Chief journey mockup</title><link rel=\"stylesheet\" href=\"../chief-linear/ui.css\"><style>\nhtml,body{height:844px;width:390px;overflow:hidden}\nbody{display:block;position:relative}\n.ph-h{display:flex;align-items:center;gap:8px;padding:14px 16px 8px}\n.ph-h h1{font-size:17px;font-weight:600}\n.sheet{position:fixed;left:0;right:0;top:104px;bottom:74px;background:var(--app);border-top:1px solid var(--line2);box-shadow:0 -12px 40px rgba(10,10,12,.28);padding:12px 16px;overflow:hidden;z-index:2}\n.dark .sheet{box-shadow:0 -12px 40px rgba(0,0,0,.55)}\n.sh-h{display:flex;align-items:center;gap:8px;margin-bottom:8px}\n.tabs{display:flex;gap:2px;overflow:hidden;border-bottom:1px solid var(--line);margin-bottom:12px}\n.tabs span{height:26px;display:flex;align-items:center;padding:0 8px;border-radius:5px 5px 0 0;color:var(--t2);font-size:12px;white-space:nowrap}\n.tabs span.on{color:var(--t1);background:var(--hover)}\n.kv{display:grid;grid-template-columns:84px 1fr;row-gap:8px;font-size:12px;margin-bottom:12px}\n.kv div:nth-child(odd){color:var(--t2)}\n.kv div{display:flex;align-items:center;gap:6px}\n.rail{position:fixed;left:0;right:0;bottom:0;display:flex;border-top:1px solid var(--line);background:var(--side);padding:8px 0 10px;z-index:3}\n.rail a{flex:1;display:flex;flex-direction:column;align-items:center;gap:3px;color:var(--t2);font-size:11px;text-decoration:none}\n.rail a svg{width:17px;height:17px;stroke:currentColor;fill:none;stroke-width:1.5}\n.rail a.on{color:var(--t1)}\n.dim{position:fixed;left:0;right:0;top:0;bottom:0;background:rgba(10,10,12,.28)}\n.dark .dim{background:rgba(0,0,0,.55)}\n</style></head><body data-mockup=\"phone-run-detail\" data-k=\"runs\">\n<div class=\"ph-h\"><b style=\"width:20px;height:20px;border-radius:5px;background:var(--t1);color:var(--app);display:grid;place-items:center;font-size:11px\">C</b><h1>Runs</h1><span class=\"sp\"></span><span class=\"chip\">2 need you</span></div>\n<div class=\"grp\" style=\"padding:0 16px\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stall)\"/><path d=\"M7 3.8v3.7\" stroke=\"#fff\" stroke-width=\"1.6\" stroke-linecap=\"round\"/><circle cx=\"7\" cy=\"9.9\" r=\".95\" fill=\"#fff\"/></svg>Needs you<span class=\"n\">2</span></div>\n<div class=\"row sel\" data-region=\"runs-list\" data-view=\"list\" style=\"height:48px;padding:0 16px\"><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"var(--stall)\"/><path d=\"M7 3.8v3.7\" stroke=\"#fff\" stroke-width=\"1.6\" stroke-linecap=\"round\"/><circle cx=\"7\" cy=\"9.9\" r=\".95\" fill=\"#fff\"/></svg><div style=\"flex:1;min-width:0\"><div style=\"white-space:nowrap;overflow:hidden;text-overflow:ellipsis\"><span class=\"t2\">CDT-854</span>&nbsp; A halted run writes its own operator ruling</div><div class=\"t2\" style=\"font-size:12px\">plan-approve · BC1 · 2h</div></div></div>\n<div class=\"dim\"></div>\n<div class=\"sheet\"><div class=\"sh-h\"><a class=\"b g\" data-back href=\"/runs\">‹ Runs</a><span class=\"sp\"></span><span class=\"b g\" data-back data-action=\"close\" title=\"Close the panel\">✕ Close</span></div>\n<div style=\"font-size:15px;font-weight:600;margin-bottom:2px\">CDT-854</div>\n<div class=\"t2\" style=\"font-size:12px;margin-bottom:10px\">A halted run writes its own operator ruling and ships</div>\n<div class=\"tabs\" data-region=\"run-detail-tabs\"><span class=\"on\" data-tab=\"overview\">Overview</span><span data-tab=\"output\">Output</span><span data-tab=\"stages\">Stages</span><span data-tab=\"journal\">Activity</span><span data-tab=\"decisions\">Decisions</span></div>\n<div class=\"kv\"><div>State</div><div><svg width=\"14\" height=\"14\" viewBox=\"0 0 14 14\"><circle cx=\"7\" cy=\"7\" r=\"6\" fill=\"none\" stroke=\"var(--q)\" stroke-width=\"1.5\" stroke-dasharray=\"2.2 2\"/><path d=\"M5.6 4.8v4.4M8.4 4.8v4.4\" stroke=\"var(--q)\" stroke-width=\"1.4\" stroke-linecap=\"round\"/></svg> suspended · slot released</div>\n<div>Halt</div><div><span class=\"mono\">Workflow decision</span> · plan-approve</div>\n<div>Blocking</div><div><span class=\"mono\">BC1</span> · retry 0 of 0</div>\n<div>Host</div><div>grok · native · Resume: Available</div>\n<div>Workflow</div><div>orchestrate · tier-default · stint 2</div>\n<div>Phase</div><div>plan · node-agent-1315636</div></div>\n<div class=\"h3\">Why it stopped</div><p class=\"t2\" style=\"font-size:12px;line-height:1.5;margin-bottom:10px\">TL-IC consensus not reached after the light-tier single rework (2 review rounds); AC2 unproven at 50e6250d.</p>\n<textarea rows=\"2\" placeholder=\"Record the ruling\"></textarea>\n<div class=\"acts\" data-actions=\"phone run detail\"><span class=\"b p\" data-action=\"answer\">Answer</span><span class=\"b\" data-action=\"resume\">Resume</span><span class=\"b\" data-action=\"suspend\">Suspend</span><span class=\"b g\" data-action=\"stop\">Stop</span></div>\n</div>\n<div class=\"rail\"><a href=\"/needs\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 9.5h3l1 2h3l1-2h3M2.5 9.5l1.5-6h8l1.5 6v3.5h-11z\"/></svg>Needs you</a><a class=\"on\" aria-current=\"page\" href=\"/runs\"><svg viewBox=\"0 0 16 16\"><path d=\"M3 4h10M3 8h10M3 12h10\"/></svg>Runs</a><a href=\"/chat\"><svg viewBox=\"0 0 16 16\"><path d=\"M2.5 3h11v8h-6l-3 2.5V11h-2z\"/></svg>Chat</a><a href=\"/today\"><svg viewBox=\"0 0 16 16\"><circle cx=\"8\" cy=\"8\" r=\"5.5\"/><path d=\"M8 5v3l2 1.5\"/></svg>Today</a></div>\n<script>const t=location.hash.slice(1)||\"light\";document.body.classList.add(t)</script></body></html>\n"};
/* CDT-904: approved journey templates are the visible application. The legacy
 * DOM stays connected for its routes, API reads, and action handlers. */
(() => {
  "use strict";

  const templates = (window.__conf && window.__conf.fixture
    && window.__conf.fixture.mockup_screens) || MOCKUP_TEMPLATES;
  const mockupStatic = !!(window.__conf && window.__conf.fixture
    && window.__conf.fixture.mockup_static);
  boardFilter = "all";
  const body = document.body;
  const root = body;
  const legacyRoots = Array.from(body.children).filter((child) => child.tagName !== "SCRIPT");
  for (const node of legacyRoots) {
    node.__cdt904Legacy = true;
    node.hidden = true;
    node.style.display = "none";
    node.setAttribute("aria-hidden", "true");
  }
  let currentMockup = "";
  const isLegacy = (node) => {
    for (let at = node; at && at !== body; at = at.parentNode) {
      if (at.__cdt904Legacy) return true;
    }
    return false;
  };
  const visibleNodes = (selector, scope) => Array.from((scope || body).querySelectorAll(selector))
    .filter((node) => !isLegacy(node));

  let queued = false;
  let signature = "";
  let rendering = false;

  const viewForPath = (path) => {
    if (path === "/chat") return "chat";
    if (path === "/today") return "summary";
    if (path === "/runs" || path.startsWith("/runs/")) return "runs";
    return "triage";
  };
  const phone = () => document.body.dataset.screen === "mobile"
    || window.matchMedia("(max-width: 640px)").matches;
  const rows = () => Array.isArray(runs) ? runs : [];
  const needsRows = () => rows().filter((r) => waitsOnOperator(r));
  const visibleRows = () => runsRows(rows());
  const snapshotRows = () => visibleRows();
  const runByID = (id) => rows().find((r) => r.run_id === id) || null;
  const selected = () => runByID(selectedRun) || detailRun
    || runByID(selectedDecision) || needsRows()[0] || visibleRows()[0] || rows()[0] || null;
  const clock = () => (window.__live && window.__live.provenance
    && window.__live.provenance.clock) || (window.__conf && window.__conf.live
    && window.__conf.live.provenance && window.__conf.live.provenance.clock) || "";
  const day = () => clock() ? clock().slice(0, 10) : digestDayStamp(new Date());
  const host = () => chiefdHostname || "wsl-node";
  const text = (node, value) => { if (node) node.textContent = value == null ? "" : String(value); };
  const one = (selector, scope = root) => visibleNodes(selector, scope)[0] || null;
  const all = (selector, scope = root) => visibleNodes(selector, scope);
  const scrollPositions = new Map();
  const scrollSelectors = [".inbox", ".thread", ".list", ".board", ".axis", ".wrap", ".sheet", ".card2"];
  const captureScroll = () => {
    if (!currentMockup) return;
    for (const selector of scrollSelectors) {
      const values = all(selector).map((node) => ({ top: node.scrollTop, left: node.scrollLeft }));
      if (values.length) scrollPositions.set(`${currentMockup}:${selector}`, values);
    }
  };
  const restoreScroll = (screen) => {
    for (const selector of scrollSelectors) {
      const values = scrollPositions.get(`${screen}:${selector}`);
      if (!values) continue;
      all(selector).forEach((node, index) => {
        if (index < values.length) {
          node.scrollTop = values[index].top;
          node.scrollLeft = values[index].left;
        }
      });
    }
  };
  const remove = (node) => { if (node && node.parentNode) node.parentNode.removeChild(node); };
  const clear = (node) => { if (node) node.replaceChildren(); };
  const clone = (node) => node ? node.cloneNode(true) : null;
  const icon = (r) => {
    const node = stateIconNode(r);
    return node ? document.importNode(node, true) : null;
  };
  const replaceIcon = (node, r) => {
    swapIcon(node, icon(r));
  };
  const action = (node, name, value) => {
    if (!node) return;
    node.setAttribute("data-mockup-action", name);
    if (value !== undefined) node.setAttribute("data-mockup-value", value);
    node.setAttribute("role", "button");
    node.tabIndex = 0;
  };
  const runAction = (node, r) => {
    if (!node || !r) return;
    node.setAttribute("data-mockup-run", r.run_id);
    if (node.tagName === "A") node.href = runHref(r.run_id);
  };
  const quiet = (hostNode, message) => {
    clear(hostNode);
    if (message) hostNode.appendChild(el("p", "t3", message));
  };
  const copyChildren = (from, to) => {
    if (!from || !to) return;
    clear(to);
    for (const child of Array.from(from.childNodes)) to.appendChild(clone(child));
    to.removeAttribute("hidden");
  };
  const boundOutputRows = (log) => {
    if (!log) return;
    if (!log.children.length && log.textContent.includes("\n")) {
      const lines = log.textContent.split("\n");
      clear(log);
      for (const line of lines) log.appendChild(el("div", "line", line));
    }
    log.style.overflowWrap = "normal";
    for (const row of Array.from(log.children)) {
      row.style.display = "block";
      row.style.whiteSpace = "nowrap";
      row.style.overflow = "hidden";
      row.style.textOverflow = "ellipsis";
      row.style.minWidth = "0";
    }
  };
  const fact = (list, label, value) => {
    if (value === "" || value == null) return;
    list.appendChild(el("div", "", label));
    list.appendChild(el("div", "", String(value)));
  };
  const runFacts = (r) => {
    const out = [];
    if (!r) return out;
    out.push(["State", haltFactState(r)]);
    if (r.halt) {
      const card = workflowHaltCard(r);
      out.push(["Halt", card ? `Waiting for ${card.gate}` : haltReasonWords(r.halt.reason)]);
      out.push(["Blocking", factLine([r.halt.blocking_condition,
        r.halt.retry_budget > 0 ? `retry ${r.halt.retry_remaining} of ${r.halt.retry_budget}` : ""])]);
    }
    out.push(["Host", factLine([hostWord(r.host, "title") || "—", r.runner_type || r.host_type || ""])]);
    out.push(["Model", r.model || r.tier || ""]);
    out.push(["Workflow", factLine([r.workflow, `stint ${stintNumber(r)}`])]);
    out.push(["Phase", phaseCell(r, false)]);
    out.push(["Owner", r.owner || r.runner || ""]);
    out.push(["Heartbeat", heartbeatClock(r.last_heartbeat_ts) || ""]);
    out.push(["Cap", r.wall_clock ? `${r.wall_clock} s wall-clock` : ""]);
    return out;
  };
  const fillFacts = (list, r) => {
    clear(list);
    for (const [label, value] of runFacts(r)) fact(list, label, value);
  };
  const rowTitle = (r, full = false) => {
    const subject = runSubject(r);
    return subject ? (full ? runHeadingFull(r) : subject) : "";
  };
  const paintRowTitle = (node, r, full = false) => {
    if (!node) return;
    const value = rowTitle(r, full);
    text(node, value);
    node.hidden = !value;
    node.title = value;
  };
  const phaseReason = (r, reason) => factLine([phaseCell(r), reason]);

  const fillRunRow = (row, r, selectedRow = false) => {
    runAction(row, r);
    row.classList.toggle("sel", selectedRow);
    replaceIcon(row, r);
    const id = one(".id", row);
    if (id) { text(id, runKey(r)); id.title = runKey(r); }
    paintRowTitle(one(".ti", row), r, true);
    const meta = one(".m", row); if (meta) text(meta, runRowReason(r) || "\u00a0");
    const phase = one(".ph", row); if (phase) text(phase, phaseCell(r) || "\u00a0");
    const chip = one(".chip", row);
    if (chip) {
      const host = hostWord(r.host, "title");
      text(chip, host || "\u00a0");
      chip.style.borderColor = host ? "" : "transparent";
      chip.style.background = host ? "" : "transparent";
    }
    const age = one(".age", row); if (age) text(age, fmtAgeShort(runAgeReadTS(r)) || "\u00a0");
    return row;
  };
  const fillSharedActions = (acts, r) => {
    if (!acts) return;
    clear(acts);
    const verbs = cardActionVerbs(r);
    for (const verb of verbs) {
      const choice = CHOICES.find((item) => item.verb === verb);
      const look = MOBILE_ACT_CLASS[verb] || "b";
      const node = el("span", look, BOARD_ACT_LABELS[verb] || (choice && choice.label) || verb);
      node.dataset.mockupRun = r.run_id;
      node.dataset.run = r.run_id;
      node.dataset.verb = verb;
      action(node, "phone-need-action", verb);
      acts.appendChild(node);
    }
    acts.hidden = !verbs.length;
  };
  const appendCardActions = (why, r) => {
    if (!why || runGroupKey(r) !== "needs-you" || !cardActionVerbs(r).length) return;
    const card = why.closest(".card");
    if (!card) return;
    let actions = one(".card-actions", card);
    if (!actions) {
      actions = el("div", "card-actions");
      why.after(actions);
    }
    fillSharedActions(actions, r);
  };
  const fillCard = (card, r, selectedCard = false) => {
    runAction(card, r);
    const link = one("a", card); if (link) runAction(link, r);
    card.classList.toggle("selcard", selectedCard);
    const top = all(".top span", card);
    if (top[0]) text(top[0], runKey(r));
    if (top[1]) text(top[1], hostWord(r.host, "title"));
    paintRowTitle(one(".ti", card), r);
    const bot = one(".bot", card);
    if (bot) {
      replaceIcon(bot, r);
      const old = Array.from(bot.childNodes).filter((n) => n.nodeType === 3);
      for (const n of old) n.remove();
      bot.appendChild(document.createTextNode(` ${boardCardStatus(r)}`));
    }
    const phaseText = phaseCell(r);
    if (phaseText && bot) {
      const phaseNode = el("span", "ph", phaseText);
      phaseNode.style.cssText = "display:block;margin-top:4px;color:var(--t3);font-size:12px";
      bot.after(phaseNode);
    }
    const why = one(".why", card);
    if (why) {
      clear(why);
      const reason = runRowReason(r);
      why.appendChild(document.createTextNode(`Why it stopped: ${reason}`));
      why.title = reason;
      appendCardActions(why, r);
    }
    return card;
  };
  const normalizeModes = (name) => {
    if (name.startsWith("phone-") || (name !== "run-detail-overlay" && !name.startsWith("runs-"))) return;
    const header = one("main > header");
    const group = header && one(".modes", header);
    if (!group) return;
    for (const legacy of document.querySelectorAll("[data-runs-modes]")) {
      if (!isLegacy(legacy)) continue;
      legacy.removeAttribute("data-runs-modes");
      for (const tab of legacy.querySelectorAll("[data-runs-mode]")) tab.removeAttribute("data-runs-mode");
    }
    group.classList.add("page-modes", "page-seg");
    group.setAttribute("role", "group");
    group.setAttribute("aria-label", "Runs view mode");
    group.setAttribute("data-runs-modes", "");
    const current = body.dataset.runsMode || runsMode || "list";
    for (const node of group.querySelectorAll(".tab")) {
      const mode = node.dataset.runsMode
        || new URL(node.getAttribute("href") || "", location.origin).searchParams.get("view")
        || node.textContent.trim().toLowerCase();
      node.dataset.runsMode = mode;
      const on = mode === current;
      node.classList.toggle("on", on);
      node.setAttribute("aria-pressed", String(on));
      action(node, "mode", mode);
    }
  };
  const normalizeRail = () => {
    for (const link of all("aside nav a[data-k]")) {
      let label = link.getAttribute("aria-label") || link.title || "";
      if (!label) {
        const copy = link.cloneNode(true);
        for (const node of Array.from(copy.querySelectorAll("svg, em, .nav-label"))) remove(node);
        label = copy.textContent.trim();
      }
      let labelNode = one(".nav-label", link);
      if (!labelNode) {
        labelNode = el("span", "nav-label", label);
        const glyph = one("svg", link);
        if (glyph) glyph.after(labelNode); else link.prepend(labelNode);
      }
      for (const node of Array.from(link.childNodes)) {
        if (node.nodeType === 3 && node.textContent.trim()) node.remove();
      }
      link.title = label;
      link.setAttribute("aria-label", label);
      const count = one("em", link);
      if (count) count.classList.add("nav-count");
    }
    const toggle = one("aside .foot svg");
    if (toggle) {
      toggle.setAttribute("data-mockup-action", "rail-toggle");
      setRailToggle(toggle, body.dataset.rail === "collapsed");
    }
  };

  const fillShell = (name) => {
    const isPhone = name.startsWith("phone-");
    normalizeRail();
    const currentView = body.dataset.view || viewForPath(location.pathname);
    if (!isPhone && (name === "today" || name.startsWith("runs-"))) {
      for (const node of all("main > header [data-back]")) remove(node);
    }
    const source = snapshotRows();
    const countSource = currentView === "summary" && Array.isArray(todayDigestRows)
      ? todayDigestRows : source;
    const needs = countSource.filter((r) => runGroupKey(r) === "needs-you").length;
    const active = ticketRows(countSource).filter((r) => isActiveRow(r)).length;
    for (const link of all("aside nav a[data-k]")) {
      const count = one("em", link);
      if (count) text(count, link.dataset.k === "needs" ? needs
        : link.dataset.k === "runs" ? active : "");
      const currentKey = { triage: "needs", runs: "runs", chat: "chat", summary: "today" }[currentView];
      if (link.dataset.k === currentKey) {
        link.classList.add("on"); link.setAttribute("aria-current", "page");
      } else { link.classList.remove("on"); link.removeAttribute("aria-current"); }
    }
    const currentKey = { triage: "needs", runs: "runs", chat: "chat", summary: "today" }[currentView];
    for (const link of all(".rail a[href]")) {
      const key = { "/needs": "needs", "/runs": "runs", "/chat": "chat", "/today": "today" }[link.getAttribute("href")];
      if (key === currentKey) { link.classList.add("on"); link.setAttribute("aria-current", "page"); }
      else { link.classList.remove("on"); link.removeAttribute("aria-current"); }
    }
    for (const link of all(".modes a[href*='view=']")) {
      const mode = new URL(link.href, location.origin).searchParams.get("view");
      if (mode) action(link, "mode", mode);
    }
    for (const link of all("a[href^='/runs?view=']")) {
      const mode = new URL(link.href, location.origin).searchParams.get("view");
      if (mode) action(link, "mode", mode);
    }
    for (const node of all("main > header [data-back]")) action(node, "back");
    for (const node of all(".card2 [data-back], .sheet [data-back]")) action(node, "close-detail");
    for (const node of all(".fab")) action(node, "ticket");
    const railToggle = one("aside .foot svg"); if (railToggle) action(railToggle, "rail-toggle");
    for (const node of all("main > header .acts a[href='/needs'] em")) text(node, String(needs));
    const version = one("aside .ws i");
    const versionText = servedPluginVersion ? `v${servedPluginVersion}` : "";
    if (version) { text(version, versionText); version.hidden = !versionText; }
    const foot = one("aside .foot");
    if (foot) {
      foot.title = host();
      const footHost = one(".foot-host", foot);
      if (footHost) text(footHost, host());
      else for (const node of Array.from(foot.childNodes)) {
        if (node.nodeType === 3 && node.textContent.trim()) node.textContent = host();
      }
    }
    if (name === "runs-timeline") ensureTimelineWindowControl(one("main > header"));
    const headerCount = one("main > header > .t3");
    if (headerCount && name === "needs") text(headerCount, `${needs} open halts`);
    // U1: the Runs header counts the same ticket-folded set as Today's tile
    // (T3's one-row-per-ticket rule), so the two counts never disagree.
    if (headerCount && name.startsWith("runs")) text(headerCount, `All · ${ticketRows(source).length} runs`);
    if (isPhone) {
      const title = one(".ph-h h1");
      const titles = { triage: "Needs you", runs: "Runs", chat: "Chat", summary: "Today" };
      text(title, titles[currentView] || "Chief");
      const count = one(".ph-h .t3"); if (count) { const label = currentView === "triage" ? String(needs) : ""; text(count, label); count.hidden = !label; }
      const chip = one(".ph-h .chip");
      if (chip) {
        text(chip, host());
        chip.hidden = !chiefdHostname;
      }
      if (name === "phone-run-detail" && !one(".ph-h [data-mockup-action='ticket']")) {
        const phoneDoc = new DOMParser().parseFromString(templates["phone-needs"], "text/html");
        const ticketTemplate = phoneDoc.body.querySelector(".ph-h [data-mockup-action='ticket']");
        const phoneHead = one(".ph-h");
        if (ticketTemplate && phoneHead) phoneHead.appendChild(document.importNode(ticketTemplate, true));
      }
      const ticketButton = one(".ph-h [data-mockup-action='ticket']");
      if (ticketButton) {
        ticketButton.setAttribute("aria-label", "Run a ticket");
        action(ticketButton, "ticket");
      }
    }
    for (const node of all("main > header .acts .b.p")) {
      if (/Run a ticket/.test(node.textContent)) action(node, "ticket");
    }
    normalizeModes(name);
    for (const node of all("[data-action]")) action(node, node.dataset.action, node.dataset.action);
    for (const link of all("a[href^='/runs/']")) {
      const match = link.getAttribute("href").match(/^\/runs\/([^/]+)/);
      if (match) link.setAttribute("data-mockup-run", match[1]);
    }
  };
  let detailBackground = "runs-list";
  const mount = (name, preserve = false) => {
    if (name === "run-detail-overlay" && !preserve) {
      const fromRuns = detailReturn && detailReturn.view === "runs";
      const mode = fromRuns ? detailReturn.mode : "";
      const base = currentMockup === "runs-board" || currentMockup === "runs-timeline"
        ? currentMockup
        : mode === "board" || mode === "timeline" ? `runs-${mode}` : "runs-list";
      detailBackground = base;
      fillRuns(base);
      const doc = new DOMParser().parseFromString(templates[name], "text/html");
      const nodes = Array.from(doc.body.querySelectorAll(".body > .ov, .body > .card2"));
      const host = one("main > .body");
      for (const node of nodes) host.appendChild(document.importNode(node, true));
      currentMockup = name;
      all("[id]").forEach((n) => n.removeAttribute("id"));
      fillShell(name);
      restoreScroll(base);
      return;
    }
    for (const child of Array.from(body.children)) {
      if (child.tagName !== "SCRIPT" && !isLegacy(child)) remove(child);
    }
    const doc = new DOMParser().parseFromString(templates[name], "text/html");
    const nodes = Array.from(doc.body.children).filter((n) => n.tagName !== "SCRIPT");
    const firstLegacy = legacyRoots.find((node) => node.parentNode === body);
    for (const node of nodes) body.insertBefore(document.importNode(node, true), firstLegacy || null);
    currentMockup = name;
    all("[id]").forEach((n) => n.removeAttribute("id"));
    if (!preserve) fillShell(name);
  };

  const fillNeeds = () => {
    mount("needs");
    const inbox = one(".inbox");
    const rowTemplate = one(".it", inbox);
    all(".it", inbox).forEach(remove);
    const list = snapshotRows().filter((r) => runGroupKey(r) === "needs-you");
    if (pageRead.runs === READ_FLIGHT) quiet(inbox, "Loading…");
    else if (pageRead.runs === READ_FAILED) quiet(inbox, "Could not load.");
    else if (!list.length) quiet(inbox, "Nothing needs you.");
    else {
      for (const r of list) {
        const row = clone(rowTemplate);
        row.classList.toggle("sel", r.run_id === selectedDecision);
        fillRunRow(row, r, r.run_id === selectedDecision);
        row.removeAttribute("href");
        row.setAttribute("data-mockup-run", r.run_id);
        const a = all(".a span", row);
        if (a[0]) text(a[0], runKey(r));
        if (a[1]) text(a[1], fmtAgeShort(r.last_heartbeat_ts));
        paintRowTitle(one(".b1", row), r, true);
        const meta = one(".c", row);
        if (meta) {
          markShortReason(meta);
          text(meta, phaseReason(r, runRowReason(r) || canonicalStateWord(r)));
        }
        inbox.appendChild(row);
      }
    }
    const now = one(".now");
    if (now) {
      const summary = Array.from(now.childNodes).find((node) => node.nodeType === 3
        && node.textContent.includes("Now:"));
      if (summary) summary.textContent = ` ${needsNowLine(snapshotRows())}`;
      else text(one("span", now), needsNowLine(snapshotRows()));
      const link = one("a", now); if (link) text(link, "Open Runs");
    }
    const pane = all(".body > div", root).find((n) => !n.classList.contains("inbox"));
    if (!pane) return;
    if (pageRead.runs !== READ_SERVED) {
      quiet(pane, pageRead.runs === READ_FLIGHT ? "Loading…" : "Could not load.");
      return;
    }
    const r = list.find((x) => x.run_id === selectedDecision) || list[0] || null;
    if (!r) {
      quiet(pane, DECISION_EMPTY);
      return;
    }
    let refusal = one(".mockup-refusal", pane);
    if (!refusal) {
      refusal = el("p", "t3 mockup-refusal");
      refusal.setAttribute("role", "status");
      pane.insertBefore(refusal, one(".h3", pane) || null);
    }
    text(refusal, $("decision-refusal") ? $("decision-refusal").textContent : "");
    refusal.hidden = !refusal.textContent;
    text(one(":scope > div.t2", pane) || one(".t2", pane), factLine([
      hostWord(r.host, "title") || "—", r.model || "—", phaseCell(r, false) || "—",
    ]));
    text(one("div[style*='font-size:18px']", pane), decisionQuestion(r));
    const facts = one(".kv", pane);
    if ($("decision-facts") && $("decision-facts").children.length) {
      copyChildren($("decision-facts"), facts);
    } else {
      clear(facts);
      for (const [label, value] of runFacts(r).slice(0, 3)) fact(facts, label, value);
    }
    const choices = one("div[style*='display:flex;gap:10px']", pane);
    const choiceTemplates = all(".opt", choices);
    const choiceData = decisionChoices(r);
    choiceTemplates.forEach(remove);
    for (const c of choiceData) {
      const card = clone(choiceTemplates[choiceData.indexOf(c)] || choiceTemplates[0]);
      if (!card) continue;
      card.dataset.verb = c.verb;
      action(card, "decision-choice", c.verb);
      card.disabled = false;
      card.removeAttribute("aria-disabled");
      card.title = "";
      card.classList.toggle("on", decisionChosenVerb(r) === c.verb);
      text(one("b", card), c.label);
      text(one("p", card), choiceEffect(r, c));
      text(one("i", card), choiceTag(r, c, recommendedVerb(r) === c.verb));
      choices.appendChild(card);
    }
    text(one(".h3", pane), "Why it stopped");
    const why = one("p.t2", pane); text(why, decisionWhy(r)); why.title = decisionWhy(r);
    const log = one(".log", pane);
    const legacyOutput = $("decision-output");
    if (legacyOutput && legacyOutput.children.length && !legacyOutput.hidden) {
      copyChildren(legacyOutput, log);
    } else {
      clear(log);
      if (log) log.hidden = true;
    }
    const standDown = answerGateStandsDown(r);
    const ta = one("textarea", pane);
    if (ta && $("decision-steer-text")) {
      ta.placeholder = $("decision-steer-text").placeholder;
      ta.value = $("decision-steer-text").value;
      ta.hidden = standDown || $("decision-steer-text").hidden;
    }
    const acts = one(".acts", pane);
    if (acts) {
      acts.hidden = standDown;
      clear(acts);
      const verbs = surfaceVerbs(r).map((a) => a.verb);
      verbs.push("open");
      for (const verb of verbs) {
        const choice = CHOICES.find((item) => item.verb === verb);
        const label = verb === "open" ? "Open run" : verb === "stop" ? "Stop run"
          : choice ? choice.label : verb;
        const node = el(verb === "open" ? "a" : "span",
          verb === "open" ? "b g" : isFillVerb(verb) ? "b p" : verb === "stop" ? "b g" : "b", label);
        if (verb === "open") {
          node.href = runHref(r.run_id);
          action(node, "open-run");
        } else {
          node.dataset.action = verb;
          action(node, "action", verb);
        }
        acts.appendChild(node);
      }
    }
  };

  const fillList = () => {
    const list = one(".list");
    if (!list) return;
    const groups = all(".grp", list);
    const rowTemplates = groups.map((group) => {
      let node = group.nextElementSibling;
      while (node && !node.classList.contains("row")) node = node.nextElementSibling;
      return node;
    });
    const footer = Array.from(list.children).find((n) => !n.classList.contains("grp") && !n.classList.contains("row"));
    groups.forEach(remove); all(".row", list).forEach(remove);
    if (footer) footer.style.display = "none";
    if (pageRead.runs === READ_FLIGHT) { quiet(list, "Loading…"); return; }
    if (pageRead.runs === READ_FAILED) { quiet(list, "Could not load."); return; }
    const visible = visibleRows();
    if (!visible.length) { quiet(list, "Nothing has run yet."); return; }
    const sets = [
      visible.filter((r) => runGroupKey(r) === "needs-you"),
      visible.filter((r) => runGroupKey(r) === "running"),
      visible.filter((r) => runGroupKey(r) === "suspended"),
      visible.filter((r) => runGroupKey(r) === "done"),
    ];
    list.style.overflowY = "auto";
    for (let gi = 0; gi < sets.length; gi += 1) {
      if (!sets[gi].length) continue;
      const templateIndex = gi === 2 ? 1 : gi === 3 ? 2 : gi;
      const group = clone(groups[templateIndex] || groups[0]);
      if (!group) continue;
      if (gi === 2) {
        replaceIcon(group, { state: "suspended", needs_operator: false });
        setBandWord(group, "Suspended");
      }
      text(one(".n", group), String(sets[gi].length));
      if (footer) list.insertBefore(group, footer); else list.appendChild(group);
      const template = rowTemplates[templateIndex] || rowTemplates[0];
      for (const r of sets[gi]) {
        const row = clone(template);
        fillRunRow(row, r, r.run_id === boardPick || r.run_id === selectedRun);
        if (footer) list.insertBefore(row, footer); else list.appendChild(row);
      }
    }
    if (footer) {
      footer.style.display = "";
      if ($("runs-foot") && $("runs-foot").children.length) copyChildren($("runs-foot"), footer);
      else text(footer, `${visible.length} runs · click a row to open the run detail in place · ↵ opens the selected row · ⌘K runs a ticket`);
    }
  };

  const fillBoard = () => {
    mount("runs-board");
    const board = one(".board");
    let columns = all(".col", board);
    let templatesByColumn = columns.map((c) => one(".card", c));
    const visible = visibleRows();
    board.style.overflowY = "auto";
    const sets = [
      visible.filter((r) => runGroupKey(r) === "needs-you"),
      visible.filter((r) => runGroupKey(r) === "running"),
      visible.filter((r) => runGroupKey(r) === "suspended"),
      visible.filter((r) => runGroupKey(r) === "done"),
    ];
    if (columns.length === 3) {
      const suspended = clone(columns[1]);
      const head = suspended && one("h4", suspended);
      if (head) {
        replaceIcon(head, { state: "suspended", needs_operator: false });
        setBandWord(head, "Suspended");
      }
      if (suspended) {
        board.insertBefore(suspended, columns[2]);
        columns = all(".col", board);
        templatesByColumn = columns.map((c) => one(".card", c));
      }
    }
    columns.forEach((col, i) => {
      all(".card", col).forEach(remove);
      text(one(".n", col), String(sets[i].length));
      if (!sets[i].length) col.appendChild(el("p", "t3", i === 2 ? "No suspended runs."
        : i === 3 ? "No run has finished." : "No run in this band."));
      for (const r of sets[i]) {
        const card = clone(templatesByColumn[i] || templatesByColumn[0]);
        if (card) { fillCard(card, r, r.run_id === boardPick || r.run_id === selectedRun); col.appendChild(card); }
      }
    });
    const foot = Array.from(board.children).find((n) => n.style && n.style.position === "fixed");
    if (foot && board.scrollHeight > board.clientHeight + 1) {
      foot.style.position = "static";
      foot.style.flex = "0 0 100%";
      board.style.flexWrap = "wrap";
    }
    if (foot) text(foot, `${visible.length} runs · a card per run · click a card to open the run detail in place · ⌘K runs a ticket`);
    if (pageRead.runs === READ_FLIGHT) quiet(board, "Loading…");
    else if (pageRead.runs === READ_FAILED) quiet(board, "Could not load.");
  };

  const fillTimeline = () => {
    mount("runs-timeline");
    const axis = one(".axis");
    const laneTemplates = all(".lane", axis);
    const foot = Array.from(axis.children).find((n) => n.style && n.style.position === "absolute"
      && (n.style.bottom === "0" || n.style.bottom === "0px"));
    laneTemplates.forEach(remove);
    const visible = visibleRows();
    if (pageRead.runs === READ_FLIGHT) { quiet(axis, "Loading…"); return; }
    if (pageRead.runs === READ_FAILED) { quiet(axis, "Could not load."); return; }
    if (!visible.length) { quiet(axis, "Nothing has run yet."); return; }
    axis.style.overflowY = "auto";
    axis.style.overflowX = "auto";
    const now = Date.now();
    const allReading = visible.map((r) => ({ r, evs: timelineEvts.get(r.run_id) || [] }));
    const win = timelineWindow(allReading.map((x) => timelineStartEnd(x.r, x.evs, now)), now, timelineWindowChoice);
    const reading = timelineOutcomeMode()
      ? allReading.filter((x) => timelineOverlapsWindow(x.r, x.evs, win, now)) : allReading;
    if (!reading.length) { quiet(axis, "No runs overlap this window."); return; }
    axis.dataset.windowChoice = timelineWindowChoice;
    axis.dataset.windowStart = String(win.start);
    axis.dataset.windowEnd = String(win.end);
    all("i", axis).forEach(remove);
    for (const tickData of timelineTicks(win)) {
      const tick = el("i", "", timelineMoment(tickData.at, tickData.withDay));
      tick.style.left = `calc(300px + (100% - 300px) * ${tickData.pct / 100})`;
      tick.style.transform = tickData.pct === 0 ? "none"
        : tickData.pct >= 90 ? "translateX(-100%)" : "translateX(-50%)";
      axis.appendChild(tick);
    }
    const headerCount = one("main > header > .t3");
    if (headerCount) text(headerCount, `All · ${ticketRows(rows()).length} runs · ${timelineMoment(win.start, true)} → ${timelineMoment(win.end, true)} · ${timelineOutcomeMode() ? "outcomes" : "phases"}`);
    reading.forEach(({ r, evs }, i) => {
      const lane = clone(laneTemplates[i % laneTemplates.length]);
      if (!lane) return;
      lane.style.marginTop = i === 0 ? "26px" : "0";
      runAction(lane, r);
      lane.classList.toggle("sel", r.run_id === boardPick || r.run_id === selectedRun);
      const who = one(".who", lane);
      if (who) {
        replaceIcon(who, r);
        const spans = all("span", who);
        if (spans[0]) {
          text(spans[0], runKey(r)); spans[0].title = runKey(r);
        }
        if (spans[1]) { text(spans[1], runSubject(r)); spans[1].title = runHeadingFull(r); }
        if (timelineOutcomeMode() && spans[0]) {
          const keyLength = runKey(r).length;
          const keyWidth = keyLength <= 10 ? 64 : keyLength <= 12 ? 88 : 120;
          spans[0].style.setProperty("width", `${keyWidth}px`, "important");
        }
      }
      const track = one(".tr", lane);
      if (track) {
        clear(track);
        const span = timelineVisibleSpan(r, evs, win, now);
        const bar = timelineBar(r, evs, win, now, span);
        if (bar && !span.outside && timelineOutcomeMode()) {
          timelinePaintOutcomeBar(track, r, bar, span);
        } else if (bar && !span.outside) {
          const segs = timelinePhases(r, evs, span, now);
          for (const seg of segs) {
            const at = timelineSegPct(seg, span);
            if (at.width <= 0) continue;
            const node = el("u", seg.current ? "cur" : "", seg.word);
            node.dataset.phase = seg.word;
            node.style.left = `${bar.left + (at.left * bar.width) / 100}%`;
            // The open phase ends at now (the track's right edge): anchor it
            // on the right so rounding never paints past the plot's edge.
            if (seg.open) {
              node.style.right = "0";
            } else {
              node.style.width = `${(at.width * bar.width) / 100}%`;
              node.style.right = "auto";
            }
            node.title = timelineSegTitle(seg);
            track.appendChild(node);
          }
        }
      }
      if (foot) axis.insertBefore(lane, foot); else axis.appendChild(lane);
    });
    if (foot) {
      const lastLane = all(".lane", axis).slice(-1)[0];
      const axisRect = axis.getBoundingClientRect();
      const footHeight = foot.getBoundingClientRect().height || 40;
      if (axis.scrollHeight > axis.clientHeight + 1
        || (lastLane && lastLane.getBoundingClientRect().bottom > axisRect.bottom - footHeight))
        foot.style.position = "static";
    }
    if (!timelineOutcomeMode()) for (const track of all(".tr", axis)) {
      const tr = track.getBoundingClientRect();
      for (const node of all("u", track)) {
        let rect = node.getBoundingClientRect();
        if (rect.left >= tr.left - 0.5 && rect.right <= tr.right + 0.5) continue;
        node.style.padding = "0";
        rect = node.getBoundingClientRect();
        if (rect.left >= tr.left - 0.5 && rect.right <= tr.right + 0.5) continue;
        const left = Math.max(tr.left, Math.min(rect.left, tr.right - 2));
        const open = Number.isFinite(parseFloat(node.style.right))
          && parseFloat(node.style.right) === 0;
        node.style.left = `${left - tr.left}px`;
        node.style.right = open ? "0" : "auto";
        node.style.width = "0px";
      }
    }
    if (timelineOutcomeMode()) timelinePlaceOutcomeLabels(axis);
    else timelinePlaceWords(axis);
    if (foot && timelineOutcomeMode()) remove(foot);
    else if (foot) text(foot, `${visible.length} lanes · one lane per run, one segment per lifecycle phase · click a lane to open the run detail in place`);
  };

  const fillRuns = (screen) => {
    if (screen === "runs-board") fillBoard();
    else if (screen === "runs-timeline") fillTimeline();
    else { mount("runs-list"); fillList(); }
  };

  const makeChatMessage = (messageTemplates, templateIndex, r, mine, words, meta, opts = {}) => {
    const msg = clone(messageTemplates[templateIndex % messageTemplates.length]);
    if (!msg) return null;
    msg.classList.toggle("me", mine);
    const bub = one(".bub", msg);
    if (!bub) return msg;
    clear(bub);
    const runList = !mine ? (Array.isArray(r) ? r.filter(Boolean) : (r ? [r] : [])) : [];
    if (runList.length) {
      if (opts.prefix) bub.appendChild(document.createTextNode(opts.prefix));
      runList.forEach((run, index) => {
        if (index) bub.appendChild(document.createTextNode(opts.sep || " · "));
        const chip = el("a", "run");
        chip.href = runHref(run.run_id); chip.setAttribute("data-mockup-run", run.run_id);
        const glyph = icon(run); if (glyph) chip.appendChild(glyph);
        chip.appendChild(document.createTextNode(` ${runKey(run)}`));
        bub.appendChild(chip);
      });
      if (opts.nowrap) bub.style.whiteSpace = "nowrap";
      if (words) bub.appendChild(document.createTextNode(` ${words}`));
    } else {
      bub.appendChild(document.createTextNode(words || ""));
    }
    if (meta) bub.appendChild(el("div", "meta", meta));
    return msg;
  };

  // U4: the thread carries only real messages (the served /v1/chat rows and
  // the operator's own sends). When there are none, one live status line
  // from Chief stands in, with the empty-state hint above the composer.
  const chatDoc = () => {
    if (window.__live && typeof window.__live.lookup === "function") {
      try { return window.__live.lookup("/v1/chat") || null; } catch (err) { return null; }
    }
    const docs = window.__conf && window.__conf.live && window.__conf.live.docs;
    return docs && docs["/v1/chat"] || null;
  };
  const realChatRows = () => {
    const doc = chatDoc();
    const rows = doc && Array.isArray(doc.messages) ? doc.messages : [];
    return rows.filter((m) => m && typeof m.text === "string" && m.text.trim()
      && m.kind !== "notice");
  };
  const chatLiveStatus = () => {
    const visible = visibleRows();
    const openHalt = visible.find((r) => runGroupKey(r) === "needs-you") || null;
    const running = summaryTodayWorkingRows(rows()).filter((r) => runGroupKey(r) === "running");
    const liveRunning = running.length ? running : visible.filter((r) => runGroupKey(r) === "running");
    const count = liveRunning.length;
    const haltWords = openHalt
      ? `${chatStateWord(openHalt)}. ${runSubject(openHalt)}`
      : (count
        ? `No open halt. ${count} ${count === 1 ? "run is" : "runs are"} running.`
        : "No open halt. No run is running.");
    return { openHalt, liveRunning, haltWords,
      statusMeta: openHalt || count === 1 ? "current run" : "current runs" };
  };
  const chatEmptyHint = (phone) => `No messages yet. ${phone ? "Tap +" : "Press ⌘K"} to run a ticket, or type below.`;
  const chatEmptyMessages = (messageTemplates, phone) => {
    const status = chatLiveStatus();
    const out = [makeChatMessage(messageTemplates, 0, status.openHalt, false,
      status.haltWords, status.statusMeta)];
    if (status.liveRunning.length) {
      out.push(makeChatMessage(messageTemplates, 2, status.liveRunning, false, "",
        "", { prefix: "Running: ", sep: " ", nowrap: true }));
    }
    if (!phone) {
      const hint = el("p", "chat-empty", chatEmptyHint(false));
      hint.style.cssText = "color:var(--t3);font-size:12px;margin:2px 0 12px";
      out.push(hint);
    }
    return out.filter(Boolean);
  };
  const chatRealMessages = (messageTemplates) => realChatRows().map((m) => {
    const mine = m.author === "operator";
    return makeChatMessage(messageTemplates, mine ? 1 : 0, null, mine, m.text, "");
  }).filter(Boolean);

  const fillChat = () => {
    mount("chat");
    const thread = one(".thread");
    const composer = one(".composer", thread);
    const messageTemplates = all(".msg", thread);
    messageTemplates.forEach(remove);
    const visible = visibleRows();
    if (pageRead.runs === READ_FLIGHT) quiet(thread, "Loading…");
    else if (pageRead.runs === READ_FAILED) quiet(thread, "Could not load.");
    else {
      const real = chatRealMessages(messageTemplates);
      if (real.length) {
        for (const msg of real) thread.insertBefore(msg, composer);
      } else {
        const messages = chatEmptyMessages(messageTemplates, false);
        for (const msg of messages) thread.insertBefore(msg, composer);
        const hint = one(".chat-empty", thread);
        if (hint && composer) thread.insertBefore(hint, composer);
      }
    }
    if (composer) {
      const input = one("input", composer);
      if (input && $("chat-message")) input.placeholder = $("chat-message").placeholder;
      const send = one(".b.p", composer); if (send) action(send, "send");
    }
    const ctx = one(".ctx");
    const nodeHeading = ctx && Array.from(ctx.children).find((n) => n.textContent.trim() === "Node");
    if (nodeHeading) nodeHeading.remove();
    const chatSub = one("main > header > .t3");
    if (chatSub) text(chatSub, `one thread with Chief · ${host()}`);
    const mentionHost = all("div", ctx).find((n) => n.style && n.style.display === "flex" && n.style.flexDirection === "column");
    if (mentionHost) {
      const mentionTemplate = one("a.run", mentionHost);
      mentionHost.replaceChildren();
      const threadWords = thread.innerText;
      const chosen = rows().filter((r) => [r.run_id, runKey(r)]
        .some((needle) => needle && mentionAt(threadWords, needle) >= 0));
      if (!chosen.length) mentionHost.appendChild(el("p", "t3", CHAT_MENTIONS_EMPTY));
      for (const r of chosen) {
        const chip = clone(mentionTemplate);
        if (!chip) continue;
        runAction(chip, r); replaceIcon(chip, r);
        for (const node of Array.from(chip.childNodes)) {
          if (node.nodeType === 3) node.remove();
        }
        const key = runKey(r);
        const why = chatChipWhy(r);
        chip.appendChild(document.createTextNode(` ${key}${why ? ` · ${why}` : ""}`));
        mentionHost.appendChild(chip);
      }
    }
    const kv = one(".kv", ctx);
    if (kv) {
      clear(kv);
      fact(kv, "Node", host());
      fact(kv, "Hosts", Array.from(new Set(rows().map((r) => hostWord(r.host, "title")).filter(Boolean))).join(" · "));
      fact(kv, "Slots", slotUseReading());
      fact(kv, "Model", rows().map((r) => r.model || r.tier).filter(Boolean)[0] || "");
    }
  };

  const paintTodayDigest = (wrap) => {
    if (pageRead.digest === READ_FLIGHT) { quiet(wrap, "Loading…"); return; }
    if (pageRead.digest === READ_FAILED) { quiet(wrap, "Could not load."); return; }
    const todayRows = todayDigestRows || snapshotRows();
    if (!todayRows.length) { quiet(wrap, "Nothing to show."); return; }
    const needs = summaryNeedsRows(todayRows);
    const working = summaryTodayWorkingRows(todayRows);
    const ships = todayShipRows(todayRows, day());
    const decisions = todayDecisionRows(todayRows, day());
    const counts = all(".count", wrap);
    const values = [ticketRows(todayRows).length, needs.length, decisions.length, ships.length, working.length];
    counts.forEach((box, i) => {
      text(one("b", box), String(values[i] || 0));
    });
    const boxes = all(".box", wrap);
    const lineTemplates = boxes.map((box) => one(".line", box));
    const fillLines = (box, template, items, kind) => {
      if (!box) return;
      all(".line", box).forEach(remove);
      if (!items.length) {
        box.appendChild(el("p", "t3", kind === "needs" ? "Nothing needs you."
          : kind === "decisions" ? "No decisions answered today." : "No rows today."));
        return;
      }
      for (const item of items) {
        const line = clone(template);
        if (!line) continue;
        const r = item[0] || item;
        runAction(line, r);
        replaceIcon(line, r);
        if (kind === "decisions") {
          const statusIcon = line.querySelector("svg");
          if (statusIcon) statusIcon.remove();
        }
        const id = one(".id", line); if (id) text(id, kind === "ships" && r.shipped_version ? r.shipped_version : runKey(r));
        const title = one(".ti", line);
        if (title) {
          const value = kind === "decisions" ? factLine([item[1].gate, item[1].decision])
            : kind === "needs" ? runRowReason(r)
              : kind === "ships" ? todayShipTitle(r) : runSubject(r);
          if (kind === "needs") markShortReason(title);
          text(title, value); title.title = runHeadingFull(r);
        }
        const tag = one(".tag", line);
        if (tag) text(tag, kind === "decisions" ? decidedByWords(item[1].decided_by) : canonicalStateWord(r));
        const at = one(".t3", line);
        if (at) {
          text(at, item[1] && item[1].ts ? item[1].ts.slice(11, 16) : (r.shipped_ts || runAgeSourceTS(r) || "").slice(11, 16));
          if (kind === "ships") at.style.marginLeft = "auto";
        }
        box.appendChild(line);
      }
    };
    fillLines(boxes[0], lineTemplates[0], needs.map((r) => [r]), "needs");
    const decisionShown = todayDecisionsExpanded
      ? decisions : decisions.slice(0, TODAY_FINISHED_ROWS);
    fillLines(boxes[1], lineTemplates[1], decisionShown, "decisions");
    if (boxes[1] && decisions.length > TODAY_FINISHED_ROWS) {
      const more = el("a", "today-show-all",
        todayDecisionsExpanded ? "Show fewer" : `Show all ${decisions.length}`);
      more.href = "#";
      more.dataset.conf = "today-show-all";
      more.style.cssText = "display:inline-block;margin:4px 14px 6px;padding:0;color:var(--t1);font-size:12px;text-decoration:underline";
      more.addEventListener("click", (ev) => {
        ev.preventDefault();
        todayDecisionsExpanded = !todayDecisionsExpanded;
        schedule();
      });
      boxes[1].appendChild(more);
    }
    fillLines(boxes[2], lineTemplates[2], ships.map((r) => [r]), "ships");
    const workingBox = boxes[3];
    if (workingBox) {
      clear(workingBox);
      if (working.length) {
        workingBox.style.display = "flex";
        workingBox.style.alignItems = "center";
        workingBox.style.gap = "6px";
        workingBox.style.whiteSpace = "nowrap";
        workingBox.style.overflow = "hidden";
        const glyph = icon(working[0]); if (glyph) workingBox.appendChild(glyph);
        workingBox.appendChild(document.createTextNode(` ${working.length} ${working.length === 1 ? "run" : "runs"} working`));
        workingBox.appendChild(document.createTextNode(" · "));
        const link = el("a", "", OPEN_TIMELINE); link.href = "/runs?view=timeline"; link.style.color = "var(--t1)"; link.style.textDecoration = "none"; link.setAttribute("data-mockup-mode", "timeline"); workingBox.appendChild(link);
      } else workingBox.appendChild(el("p", "t3", "No run is working now."));
    }
  };

  const fillToday = () => {
    mount("today");
    const wrap = one(".wrap");
    paintTodayDigest(wrap);
    const sub = one("main > header > .t3");
    if (sub) text(sub, `${day()} · ${host()}`);
  };

  const fillDetailActions = (acts) => {
    if (!acts) return;
    clear(acts);
    const row = $("detail-foot") && $("detail-foot").querySelector(".actions");
    const buttons = row ? Array.from(row.querySelectorAll("button")) : [];
    const detail = detailRun || selected();
    for (const button of buttons) {
      if (button.hidden || button.disabled) continue;
      const verb = button.id.replace(/^action-/, "");
      const allowed = detail ? new Set(surfaceVerbs(detail).map((a) => a.verb)) : new Set();
      if (["answer", "stop", "resume", "suspend", "retry"].includes(verb) && !allowed.has(verb)) continue;
      const node = el("span", button.classList.contains("p") ? "b p" : "b", button.textContent.trim());
      if (verb && verb !== button.id) {
        node.dataset.action = verb;
        action(node, "detail-action", verb);
      } else action(node, "detail-legacy", button.id);
      acts.appendChild(node);
    }
    if (detail) {
      acts.appendChild(el("span", "t3 mockup-resume-state", resumeAvailability(detail)));
    }
  };

  const fillDetail = () => {
    mount("run-detail-overlay");
    const card = one(".card2");
    if (!card) return;
    const reading = !!selectedRun;
    const r = reading ? detailRun : selected();
    const head = card.firstElementChild;
    if (head) {
      const spans = all("span", head);
      if (spans[2]) text(spans[2], r ? runKey(r) : selectedRun);
      const heading = r ? runHeadingFull(r) : "";
      if (spans[3]) text(spans[3], r && heading !== runKey(r) ? `— ${heading}` : r ? "" : "Loading…");
      const close = one("[data-action='close']", head); if (close) action(close, "close-detail");
    }
    const tab = detailTab || "overview";
    for (const node of all(".tabs [data-tab]", card)) {
      const on = node.dataset.tab === tab;
      node.classList.toggle("on", on); node.setAttribute("aria-selected", String(on));
      action(node, "detail-tab", node.dataset.tab);
    }
    const cols = one(".cols", card);
    const left = cols && cols.firstElementChild;
    const right = cols && cols.lastElementChild;
    if (reading && !r) {
      if (left) {
        clear(left);
        left.appendChild(el("p", "t2 premise premise-plain", READING_RUNS));
      }
      if (right) clear(right);
    } else if (r && left && right) {
      card.dataset.runTab = tab;
      const outputOnly = tab === "output";
      const overview = tab === "overview";
      const tabRow = RUN_TABS.find((row) => row[0] === tab) || RUN_TABS[0];
      right.hidden = outputOnly;
      cols.style.gridTemplateColumns = outputOnly ? "minmax(0, 1fr)" : "";
      const headings = all(".h3", left);
      const premiseHeading = headings[0];
      const outputHeading = headings[1];
      if (premiseHeading) {
        premiseHeading.textContent = tabRow[3];
        premiseHeading.hidden = !overview;
      }
      const why = one("p.t2", left);
      if (why) {
        const premise = $("detail-premise");
        const premiseText = r.premise || (premise && premise.textContent !== READING_RUNS
          ? premise.textContent : "");
        text(why, premiseText); why.title = premiseText;
        why.className = r.premise ? "t2 premise" : "t2 premise premise-plain";
        why.hidden = !overview;
        // AC12 keeps the full halt rationale beside the AC7 premise without
        // changing the overview tab's existing headings.
        if (isGateHalt(r)) {
          let detailWhy = one(".cdt959-detail-why", left);
          if (!detailWhy) {
            detailWhy = el("div", "cdt959-detail-why");
            detailWhy.appendChild(el("div", "t3", "Why it stopped"));
            const copy = el("p", "t2", decisionWhy(r));
            copy.style.cssText = "margin-bottom:14px;line-height:1.5";
            detailWhy.appendChild(copy);
            why.after(detailWhy);
          }
          text(one("p.t2", detailWhy), decisionWhy(r));
          detailWhy.hidden = !overview;
        }
      }
      const log = one(".log", left);
      if (outputHeading) {
        const outputRow = RUN_TABS.find((row) => row[0] === "output") || RUN_TABS[1];
        outputHeading.textContent = overview ? outputRow[3] : tabRow[3];
        outputHeading.hidden = true;
      }
      if (log) {
        let source = $("detail-output");
        if (tab === "journal") source = $("detail-events");
        else if (tab === "stages") source = $("detail-stages");
        else if (tab === "decisions") source = $("detail-decisions");
        const hasRows = source && (source.children.length > 0 || source.textContent.trim().length > 0);
        if (hasRows) {
          copyChildren(source, log);
          if (tab === "output" || tab === "overview") plainOutputRows(log);
          boundOutputRows(log);
          log.hidden = false;
          if (tab === "journal") {
            for (const clock of all(".ts", log)) {
              clock.style.cssText = "display:inline-block;width:64px;white-space:nowrap;flex:none";
            }
          }
        } else {
          clear(log); log.hidden = true;
        }
      }
      if (outputHeading) outputHeading.hidden = !log || log.hidden;
      const ta = one("textarea", left);
      const gateAnswer = isGateHalt(r);
      const answerHeading = left ? Array.from(left.querySelectorAll(".h3"))
        .find((node) => /Answer the gate/.test(node.textContent)) : null;
      if (answerHeading) answerHeading.hidden = outputOnly || !gateAnswer;
      if (ta) ta.hidden = outputOnly || !gateAnswer;
      if (ta && $("steer-text")) { ta.placeholder = $("steer-text").placeholder; ta.value = $("steer-text").value; }
      const acts = one(".acts", left);
      if (acts) {
        acts.hidden = outputOnly;
        if (!outputOnly) {
          fillDetailActions(acts);
          let reason = one(".mockup-verb-reason", left);
          if (!reason) {
            reason = el("p", "t3 mockup-verb-reason");
            reason.setAttribute("role", "status");
            acts.parentNode.insertBefore(reason, acts.nextSibling);
          }
          const legacyReason = $("verb-reason");
          text(reason, legacyReason ? legacyReason.textContent : "");
          reason.hidden = !reason.textContent;
        }
      }
      fillFacts(right, r);
    }
    restoreScroll(detailBackground);
    card.tabIndex = -1;
    const active = document.activeElement;
    if (active === document.body || active === $("detail")) card.focus({ preventScroll: true });
  };

  const fillPhoneActions = (acts, r) => fillSharedActions(acts, r);
  const phoneSummaryText = (source, digestSource = source) => {
    const liveSource = rows();
    const working = summaryTodayWorkingRows(liveSource);
    const suspended = summaryGroupRows(ticketRows(liveSource), ["suspended"]).length;
    return `${working.length} running · ${suspended} suspended · ${todayShipRows(digestSource, day()).length} ships landed`;
  };
  const makePhoneSummary = (source, digestSource = source) => {
    const doc = new DOMParser().parseFromString(templates["phone-needs"], "text/html");
    const template = Array.from(doc.body.querySelectorAll(".card"))
      .find((card) => card.style.display === "flex" && /running/.test(card.textContent));
    if (!template) return null;
    const card = document.importNode(template, true);
    const working = summaryTodayWorkingRows(rows());
    const runningRow = working[0] || rows().find((r) => runGroupKey(r) === "running");
    if (runningRow) replaceIcon(card, runningRow);
    const copy = all("div", card).find((node) => node.style && node.style.fontSize === "12.5px");
    if (copy) text(copy, phoneSummaryText(source, digestSource));
    const link = all("span", card).pop();
    if (link) { text(link, "  Runs ›"); action(link, "mode", "list"); }
    return card;
  };

  const fillPhoneNeeds = () => {
    mount("phone-needs");
    const cards = all(".card");
    const haltTemplate = cards[0];
    const runningTemplate = cards[2] || cards[cards.length - 1];
    const running = runningTemplate ? clone(runningTemplate) : null;
    cards.forEach(remove);
    const gap = one(".gap");
    if (running && gap) gap.parentNode.insertBefore(running, gap);
    else if (running) root.insertBefore(running, one(".rail"));
    const quietPhone = (message) => {
      const line = el("p", "t3", message);
      line.style.cssText = "padding:0 16px";
      if (running) root.insertBefore(line, running); else root.appendChild(line);
    };
    const list = snapshotRows().filter((r) => runGroupKey(r) === "needs-you");
    if (pageRead.runs === READ_FLIGHT) quietPhone("Loading…");
    else if (pageRead.runs === READ_FAILED) quietPhone("Could not load.");
    else if (!list.length) quietPhone("Nothing needs you.");
    else {
      for (const r of list) {
        const card = clone(haltTemplate);
        if (!card) continue;
        runAction(card, r);
        replaceIcon(card, r);
        const top = all(".top span", card);
        const age = fmtAgeShort(runAgeReadTS(r) || r.last_heartbeat_ts);
        if (top[0]) text(top[0], runKey(r));
        if (top[1]) text(top[1], age ? "·" : "");
        if (top[2]) text(top[2], age);
        if (top[1]) top[1].style.display = age ? "" : "none";
        const state = all(".top span", card).pop(); if (state) text(state, canonicalStateWord(r));
        paintRowTitle(one(".ti", card), r, true);
        const meta = all("div", card).find((n) => n.style && n.style.fontSize === "12px" && n !== one(".top", card));
        if (meta) {
          markShortReason(meta);
          const metaText = phaseReason(r, runRowReason(r));
          text(meta, metaText);
          meta.hidden = !metaText;
        }
        const acts = all("div", card).find((n) => n.style && n.style.display === "flex" && n.style.gap === "6px");
        fillPhoneActions(acts, r);
        if (running) root.insertBefore(card, running); else root.appendChild(card);
      }
    }
    if (running) {
      const working = summaryTodayWorkingRows(rows());
      const runningRow = working[0] || rows().find((r) => runGroupKey(r) === "running") || rows()[0];
      const glyph = one("svg", running);
      if (glyph && runningRow) replaceIcon(running, { ...runningRow, state: "running", needs_operator: false });
      const copy = one("div", running);
      if (copy) text(copy, phoneSummaryText(rows()));
      const link = all("span", running).pop(); if (link) text(link, "Runs ›");
      action(link, "mode", "list");
    }
  };

  const phoneRow = (r, selectedRow = false) => {
    const doc = new DOMParser().parseFromString(templates["phone-needs"], "text/html");
    const template = doc.body.querySelector(".card");
    const card = template ? document.importNode(template, true) : el("div", "card");
    all("[id]", card).forEach((n) => n.removeAttribute("id"));
    runAction(card, r);
    card.classList.toggle("sel", selectedRow);
    replaceIcon(card, r);
    const top = all(".top span", card);
    if (top[0]) text(top[0], runKey(r));
    const age = fmtAgeShort(runAgeReadTS(r) || r.last_heartbeat_ts);
    if (top[1]) text(top[1], age ? "·" : "");
    if (top[2]) text(top[2], age);
    const state = all(".top span", card).pop();
    if (state) text(state, canonicalStateWord(r));
    const title = one(".ti", card);
    paintRowTitle(title, r, true);
    const meta = all("div", card).find((n) => n.style && n.style.fontSize === "12px" && n !== one(".top", card));
    const reason = runRowReason(r);
    if (meta) {
      markShortReason(meta);
      const metaText = phaseReason(r, reason);
      text(meta, metaText);
      meta.hidden = !metaText;
    }
    if (top[1]) top[1].style.display = top[2] && top[2].textContent ? "" : "none";
    const acts = all("div", card).find((n) => n.style && n.style.display === "flex" && n.style.gap === "6px");
    fillPhoneActions(acts, r);
    return card;
  };

  function fillPhoneChat(thread, composer) {
    const doc = new DOMParser().parseFromString(templates["chat"], "text/html");
    const source = doc.body.querySelector(".thread");
    const messageTemplates = source ? Array.from(source.querySelectorAll(".msg")) : [];
    if (!messageTemplates.length) return;
    const real = chatRealMessages(messageTemplates);
    if (real.length) {
      for (const msg of real) thread.appendChild(msg);
    } else {
      for (const msg of chatEmptyMessages(messageTemplates, true)) thread.appendChild(msg);
      const hint = el("p", "chat-empty", chatEmptyHint(true));
      hint.style.cssText = "color:var(--t3);font-size:12px;margin:10px 0 8px";
      thread.appendChild(hint);
    }
    const input = one("input", composer);
    if (input && $("chat-message")) input.placeholder = $("chat-message").placeholder;
    const send = one(".b.p", composer);
    if (send) action(send, "send");
  }

  const fillPhoneOther = (view) => {
    mount("phone-needs");
    all(".card").forEach(remove);
    const gap = one(".gap"); if (gap) gap.remove();
    const actions = one("[data-actions='phone needs you']"); if (actions) actions.remove();
    const rail = one(".rail");
    const hostNode = el("div", "");
    hostNode.setAttribute("data-phone-scroll", "");
    const railH = rail ? Math.max(44, Math.ceil(rail.getBoundingClientRect().height)) : 44;
    hostNode.style.cssText = `position:fixed;left:0;right:0;top:58px;bottom:${railH}px;overflow-y:auto;padding:0 0 20px`;
    const quietPhone = (message) => {
      const line = el("p", "t3", message); line.style.cssText = "padding:0 16px"; hostNode.appendChild(line);
    };
    if (pageRead.runs === READ_FLIGHT) quietPhone("Loading…");
    else if (pageRead.runs === READ_FAILED) quietPhone("Could not load.");
    else if (view === "runs") {
      const visible = visibleRows();
      if (!visible.length) quietPhone("Nothing has run yet.");
      for (const r of visible) hostNode.appendChild(phoneRow(r, r.run_id === boardPick));
    } else if (view === "chat") {
      const railH = rail ? Math.ceil(rail.getBoundingClientRect().height) : 0;
      hostNode.style.cssText = `position:fixed;left:0;right:0;top:58px;bottom:${Math.max(railH, 44)}px;overflow:hidden;padding:0;display:flex;flex-direction:column`;
      const thread = el("div", "thread");
      thread.style.cssText = "flex:1;min-height:0;overflow-y:auto;padding:10px 16px 16px";
      const composer = el("div", "card composer");
      composer.style.cssText = "display:flex;gap:8px;align-items:center;padding:10px 16px;margin:0;flex:none;border:0;border-top:1px solid var(--line);border-radius:0;background:var(--app);width:100%";
      const input = el("input", "in");
      if ($("chat-message")) input.placeholder = $("chat-message").placeholder;
      const send = el("span", "b p", "Send"); action(send, "send");
      composer.appendChild(input); composer.appendChild(send);
      fillPhoneChat(thread, composer);
      hostNode.appendChild(thread); hostNode.appendChild(composer);
    } else {
      const doc = new DOMParser().parseFromString(templates["today"], "text/html");
      const wrapTemplate = doc.body.querySelector(".wrap");
      const wrap = wrapTemplate ? document.importNode(wrapTemplate, true) : el("div", "wrap");
      wrap.style.maxWidth = "none";
      wrap.style.padding = "16px";
      hostNode.appendChild(wrap);
      paintTodayDigest(wrap);
    }
    if (rail) root.insertBefore(hostNode, rail); else root.appendChild(hostNode);
    if (view === "chat") {
      const thread = one(".thread", hostNode);
      if (thread) thread.scrollTop = thread.scrollHeight;
    }
    const title = one(".ph-h h1"); text(title, view === "runs" ? "Runs" : view === "chat" ? "Chat" : "Today");
    const count = one(".ph-h .t3");
    if (count) {
      const label = view === "chat" ? "thread" : "";
      text(count, label);
      count.hidden = !label;
    }
    if (rail) {
      const current = view === "runs" ? "/runs" : view === "chat" ? "/chat" : "/today";
      for (const link of all("a", rail)) {
        const on = link.getAttribute("href") === current;
        link.classList.toggle("on", on);
        if (on) link.setAttribute("aria-current", "page");
        else link.removeAttribute("aria-current");
      }
    }
  };

  const fillPhoneDetail = () => {
    mount("phone-run-detail");
    const r = selected();
    if (!r) return;
    const band = one(".grp");
    if (band) {
      const key = runGroupKey(r);
      const groupDef = RUNS_GROUPS.find(([k]) => k === key);
      const bandWord = groupDef?.[1] || "";
      const bandIcon = iconNode(STATE_ICON[groupDef?.[2]]);
      swapIcon(band, bandIcon);
      setBandWord(band, bandWord);
      text(one(".n", band), String(groupCount(snapshotRows(), key)));
    }
    const row = one(".row");
    if (row) {
      runAction(row, r); row.classList.toggle("sel", true); replaceIcon(row, r);
      const inner = one("div", row);
      const lines = inner ? all("div", inner) : [];
      if (lines[0]) {
        const id = one(".t2", lines[0]); if (id) text(id, runKey(r));
        for (const node of Array.from(lines[0].childNodes)) {
          if (node.nodeType === 3) node.remove();
        }
        lines[0].appendChild(document.createTextNode(`  ${runSubjectLine(r)}`));
      }
      if (lines[1]) text(lines[1], factLine([r.halt && r.halt.gate, r.halt && r.halt.blocking_condition, fmtAgeShort(r.last_heartbeat_ts)]));
    }
    const sheet = one(".sheet");
    if (!sheet) return;
    const title = all("div", sheet).find((n) => n.style && n.style.fontSize === "15px");
    if (title) text(title, runKey(r));
    const subject = all("div", sheet).find((n) => n.style && n.style.fontSize === "12px" && n.classList.contains("t2"));
    paintRowTitle(subject, r);
    const tab = detailTab || "overview";
    for (const node of all(".tabs [data-tab]", sheet)) {
      const on = node.dataset.tab === tab; node.classList.toggle("on", on); action(node, "detail-tab", node.dataset.tab);
    }
    const kv = one(".kv", sheet); fillFacts(kv, r);
    const why = one("p.t2", sheet); if (why) text(why, decisionWhy(r));
    const ta = one("textarea", sheet);
    const gateAnswer = isGateHalt(r);
    if (ta) ta.hidden = !gateAnswer;
    if (ta && $("steer-text")) { ta.placeholder = $("steer-text").placeholder; ta.value = $("steer-text").value; }
    const acts = one(".acts", sheet);
    const sectionGap = acts ? getComputedStyle(acts).marginTop : "10px";
    let outputHeading = Array.from(sheet.querySelectorAll(".h3"))
      .find((node) => /Session output/.test(node.textContent));
    if (outputHeading) outputHeading.style.marginTop = sectionGap;
    let outputLog = one(".log", sheet);
    if (!outputLog && (tab === "output" || tab === "overview")) {
      outputHeading = el("div", "h3", "Session output");
      outputHeading.style.marginTop = sectionGap;
      outputLog = el("div", "log");
      const anchor = acts ? acts.nextSibling : ta ? ta.nextSibling : one(".rail", sheet);
      sheet.insertBefore(outputHeading, anchor);
      sheet.insertBefore(outputLog, anchor);
    }
    if (outputLog) {
      const source = $("detail-output");
      if (source && source.children.length) {
        copyChildren(source, outputLog);
        if (tab === "output" || tab === "overview") plainOutputRows(outputLog);
        boundOutputRows(outputLog);
        outputLog.hidden = false;
        if (outputHeading) outputHeading.hidden = false;
      } else {
        outputLog.hidden = true;
        if (outputHeading) outputHeading.hidden = true;
      }
    }
    fillDetailActions(acts);
    const close = one("[data-action='close']", sheet); if (close) action(close, "close-detail");
  };

  const addTicket = () => {
    if (body.dataset.runTicket !== "open") return;
    const host = one(".body", root) || one("main", root) || root;
    let ov = one(".ov[data-cdt904-ticket='backdrop']");
    let dlg = one(".dlg[data-cdt904-ticket='dialog']");
    const isNew = !dlg;
    if (!ov) {
      ov = el("div", "ov");
      ov.dataset.cdt904Ticket = "backdrop";
      host.appendChild(ov);
    }
    if (!dlg) {
      const doc = new DOMParser().parseFromString(templates["run-ticket-dialog"], "text/html");
      const dialog = doc.body.querySelector(".dlg");
      if (!dialog) return;
      dlg = document.importNode(dialog, true);
      dlg.dataset.cdt904Ticket = "dialog";
      all("[id]", dlg).forEach((n) => n.removeAttribute("id"));
      dlg.setAttribute("role", "dialog");
      dlg.setAttribute("aria-modal", "true");
      dlg.setAttribute("aria-labelledby", "run-ticket-title");
      const title = Array.from(dlg.querySelectorAll("span"))
        .find((n) => n.textContent.trim() === "Run a ticket");
      if (title) title.id = "run-ticket-title";
      host.appendChild(dlg);
    }
    const from = one(".t3", dlg);
    if (from && $("rt-from")) text(from, $("rt-from").textContent);
    const form = one(".form", dlg);
    if (!form) return;
    const input = one("input", form);
    if (input && $("rt-ticket")) {
      input.value = $("rt-ticket").value;
      input.placeholder = $("rt-ticket").placeholder;
      input.setAttribute("role", "combobox");
      input.setAttribute("aria-autocomplete", "list");
      input.setAttribute("aria-controls", "run-ticket-suggest");
    }
    for (const field of ["workflow", "tier", "host", "model", "autopilot"]) {
      const group = one(`.ch[data-field='${field}']`, dlg) || all(".ch", form)[["workflow", "tier", "host", "model", "autopilot"].indexOf(field)];
      if (!group) continue;
      const existing = all(".b", group).map((n) => [n.dataset.value || n.textContent,
        n.textContent, n.classList.contains("p")]);
      group.dataset.field = field; clear(group);
      const source = $(`rt-${field}`) ? all("button", $(`rt-${field}`)) : [];
      const values = source.length ? source.map((n) => [n.dataset.value, n.textContent, n.getAttribute("aria-checked") === "true"])
        : existing.length ? existing : [["patch", "patch", false]];
      for (const [value, label, on] of values) {
        const chip = el("span", on ? "b p" : "b", label); chip.dataset.value = value;
        action(chip, "ticket-field", `${field}:${value}`); group.appendChild(chip);
      }
    }
    const preview = one(".pv", dlg);
    if (preview && $("rt-preview")) text(preview, $("rt-preview").textContent);
    const acts = one(".acts", dlg);
    let status = one(".mockup-rt-status", dlg);
    if (!status && acts) {
      status = el("p", "t3 mockup-rt-status");
      status.setAttribute("role", "status");
      status.setAttribute("aria-live", "polite");
      acts.parentNode.insertBefore(status, acts);
    }
    if (status && $("rt-status")) {
      text(status, $("rt-status").textContent);
      status.hidden = $("rt-status").hidden || !status.textContent;
      status.dataset.state = $("rt-status").dataset.state || "";
    }
    let suggest = one(".rt-suggest", dlg);
    if (!suggest && input) {
      suggest = el("div", "rt-suggest");
      suggest.setAttribute("role", "listbox");
      suggest.setAttribute("aria-label", "Matching tickets");
      suggest.style.cssText = "grid-column:2;flex-direction:column;gap:4px;max-height:160px;overflow-y:auto";
      input.parentNode.insertBefore(suggest, input.nextSibling);
    }
    if (suggest) {
      suggest.id = "run-ticket-suggest";
      clear(suggest);
      const matches = typeof rtShown !== "undefined" ? rtShown : [];
      if (input) input.setAttribute("aria-expanded", String(matches.length > 0));
      suggest.hidden = !matches.length;
      suggest.style.display = matches.length ? "flex" : "none";
      for (const ticket of matches) {
        const row = el("button", "rt-opt", `${ticket.id} ${ticket.title} ${ticket.state}`);
        row.type = "button";
        row.setAttribute("role", "option");
        row.style.cssText = "display:flex;gap:8px;text-align:left;padding:6px 8px;border:1px solid var(--line2);border-radius:6px;background:var(--app);color:var(--t1);font:500 12px Inter";
        action(row, "ticket-suggest", ticket.id);
        suggest.appendChild(row);
      }
    }
    if (acts) {
      for (const node of all(".b", acts)) {
        const label = node.textContent.trim().toLowerCase();
        action(node, label === "run" ? "ticket-run" : label === "cancel" ? "ticket-cancel" : "ticket-action", label);
      }
    }
    const close = one("[data-action='close']", dlg); if (close) action(close, "ticket-cancel");
    let theme = one(".rt-theme", dlg);
    if (!theme) {
      theme = clone($("rt-theme"));
      if (theme) (acts || dlg).appendChild(theme);
    }
    if (theme) {
      theme.type = "button";
      theme.id = "mockup-rt-theme";
      action(theme, "ticket-theme");
    }
    rtThemeLabel();
    if (isNew && input) input.focus({ preventScroll: true });
  };

  const screenName = () => {
    if (mockupStatic && window.__conf && window.__conf.screen) return window.__conf.screen;
    if (body.dataset.runDetail === "open") return phone() ? "phone-run-detail" : "run-detail-overlay";
    const view = body.dataset.view || viewForPath(location.pathname);
    if (phone()) {
      const ownPhone = Object.keys(NO_MOCKUP_PHONE_VIEWS)
        .find((screen) => NO_MOCKUP_PHONE_VIEWS[screen] === view);
      return ownPhone || "phone-needs";
    }
    if (view === "runs") return `runs-${runsMode || "list"}`;
    if (view === "chat") return "chat";
    if (view === "summary") return "today";
    return "needs";
  };

  const currentSignature = () => JSON.stringify({
    screen: screenName(), view: body.dataset.view, mode: runsMode, detail: body.dataset.runDetail,
    ticket: body.dataset.runTicket, tab: detailTab, decision: selectedDecision, run: selectedRun,
    ticketState: JSON.stringify({
      value: $("rt-ticket") ? $("rt-ticket").value : "",
      preview: $("rt-preview") ? $("rt-preview").textContent : "",
      status: $("rt-status") ? $("rt-status").textContent + $("rt-status").hidden : "",
      from: $("rt-from") ? $("rt-from").textContent : "",
      suggestions: typeof rtShown !== "undefined" ? rtShown.map((t) => t.id) : [],
    }),
    pick: boardPick, filter: boardFilter, values: runsValues, todayExpanded: todayDecisionsExpanded, read: pageRead.runs,
    digest: pageRead.digest, chat: pageRead.chat,
    rows: rows(), detailRow: detailRun, tail: lastTail, events: detailEvents,
    decisions: $("detail-decisions") ? $("detail-decisions").childNodes.length + ":" + $("detail-decisions").textContent : "",
    chatMentions: chatMentionOrder, theme: body.className, path: location.pathname + location.search,
    timelineWindowChoice,
    timeline: Array.from(timelineEvts.entries()).map(([id, events]) => [id, events === null ? null : events.length]),
  });

  const render = () => {
    if (rendering) return;
    rendering = true;
    try {
      body.classList.toggle("light", !body.classList.contains("dark"));
      const next = currentSignature();
      if (next === signature) return;
      signature = next;
      captureScroll();
      const screen = screenName();
      const ownPhoneScreen = NO_MOCKUP_PHONE_SCREENS.has(screen);
      body.dataset.cdt904Live = mockupStatic && !ownPhoneScreen ? "" : "true";
      if (mockupStatic && !ownPhoneScreen) {
        const fixtureView = { needs: "triage", "runs-list": "runs",
          "runs-board": "runs", "runs-timeline": "runs",
          "run-detail-overlay": "runs", "run-ticket-dialog": "chat",
          chat: "chat", today: "summary", "phone-needs": "triage",
          "phone-run-detail": "runs" }[screen] || "triage";
        body.dataset.screen = screen.startsWith("phone-") ? "mobile" : "desktop";
        body.dataset.view = fixtureView;
        body.dataset.runsMode = screen === "runs-board" ? "board"
          : screen === "runs-timeline" ? "timeline" : "list";
        body.dataset.runDetail = screen === "run-detail-overlay"
          || screen === "phone-run-detail" ? "open" : "";
        body.dataset.runTicket = screen === "run-ticket-dialog" ? "open" : "";
        mount(screen, true);
      } else {
        if (ownPhoneScreen && mockupStatic) {
          body.dataset.screen = "mobile";
          body.dataset.view = NO_MOCKUP_PHONE_VIEWS[screen];
          body.dataset.runsMode = "list";
        }
        if (screen === "needs") fillNeeds();
        else if (screen === "runs-list" || screen === "runs-board" || screen === "runs-timeline") fillRuns(screen);
        else if (screen === "chat") fillChat();
        else if (screen === "today") fillToday();
        else if (screen === "run-detail-overlay") fillDetail();
        else if (screen === "phone-needs") fillPhoneNeeds();
        else if (screen === "phone-run-detail") fillPhoneDetail();
        else fillPhoneOther(screen.replace("phone-", ""));
        addTicket();
      }
      restoreScroll(screen);
      applyRail(body.dataset.rail === "collapsed");
    } finally { rendering = false; }
  };
  const schedule = () => {
    if (queued) return;
    queued = true;
    setTimeout(() => { queued = false; render(); }, 0);
  };
  window.__cdt904Schedule = schedule;

  const openRun = (id, tab = "") => {
    if (!id) return;
    if (typeof openDetail === "function") openDetail(id, tab);
    schedule();
  };
  const closeOverlay = () => {
    if (body.dataset.runTicket === "open") closeRunTicket();
    else if (body.dataset.runDetail === "open") closeDetail();
    schedule();
  };
  const mirrorDecision = (id) => {
    selectedDecision = id;
    if (typeof renderDecision === "function") renderDecision(rows());
    schedule();
  };
  const visibleAction = (name, value, node) => {
    const r = runByID(node && node.dataset.mockupRun) || selected();
    const mockupVerb = name;
    if (["answer", "resume", "suspend", "stop", "stop run", "open", "open run"].includes(name)) {
      name = "action"; value = mockupVerb;
    }
    if (name === "close") name = "close-detail";
    if (name === "cancel") name = "ticket-cancel";
    if (name === "rail-toggle") {
      const collapsed = body.dataset.rail === "collapsed";
      applyRail(!collapsed); rememberRail(!collapsed); schedule(); return;
    }
    if (name === "ticket") { openRunTicket(); schedule(); return; }
    if (name === "open-run") { if (r) openRun(r.run_id); schedule(); return; }
    if (name === "back") { gotoView("triage"); schedule(); return; }
    if (name === "close-detail" || name === "ticket-cancel") { closeOverlay(); return; }
    if (name === "ticket-theme") { rtToggleTheme(); schedule(); return; }
    if (name === "ticket-suggest") {
      const ticket = (typeof rtShown !== "undefined" ? rtShown : [])
        .find((item) => item.id === value);
      if (ticket && typeof rtAcceptRow === "function") rtAcceptRow(ticket);
      schedule(); return;
    }
    if (name === "ticket-run") {
      if ($("rt-ticket") && node && one("input", root)) $("rt-ticket").value = one("input", root).value;
      if ($("rt-form")) $("rt-form").dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      schedule(); return;
    }
    if (name && name.startsWith("ticket-field")) {
      const [field, fieldValue] = value.split(":");
      if (typeof rtChoose === "function") rtChoose(field, fieldValue);
      schedule(); return;
    }
    if (name === "send") {
      const input = one(".composer input", root);
      if (input && $("chat-message")) {
        $("chat-message").value = input.value;
        $("chat-composer").dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
        input.value = "";
      }
      schedule(); return;
    }
    if (name === "detail-tab") { showRunTab(value); schedule(); return; }
    if (name === "detail-action") {
      const map = { answer: "action-answer", stop: "action-stop", resume: "action-resume", suspend: "action-suspend", retry: "action-retry" };
      if ($("steer-text") && one("textarea", root)) $("steer-text").value = one("textarea", root).value;
      const id = map[value]; if (id && $(id)) $(id).click();
      schedule(); return;
    }
    if (name === "detail-legacy") {
      if (value && $(value)) $(value).click();
      schedule(); return;
    }
    if (name === "decision-choice") {
      if (!r) return;
      mirrorDecision(r.run_id);
      if (decisionCardsPost) {
        const choice = allowedActionsFor(r).find((item) => item.verb === value);
        if (choice) postChoiceAction(r, choice);
      } else if (choiceAllowed(r, value)) {
        decisionChoice = value;
        decisionChoiceRun = r.run_id;
        renderDecision(rows());
      }
      schedule(); return;
    }
    if (name === "phone-need-action" || name === "need-action") {
      if (!r) return;
      mirrorDecision(r.run_id);
      if (value === "retry") {
        const choice = ACTIONS.find((item) => item.verb === "retry");
        if (choice) postChoiceAction(r, choice);
        schedule(); return;
      }
      const verb = value === "answer" ? "decision-answer" : value === "resume" ? "decision-act" : value === "stop" ? "decision-stop" : value === "suspend" ? "decision-suspend" : "";
      if (verb && $(verb)) $(verb).click();
      schedule(); return;
    }
    if (name === "action" && r) {
      mirrorDecision(r.run_id);
      const verb = value || node.textContent.trim().toLowerCase();
      if (verb === "retry") {
        const choice = ACTIONS.find((item) => item.verb === "retry");
        if (choice) postChoiceAction(r, choice);
        schedule(); return;
      }
      const id = verb === "answer" ? "decision-answer" : verb === "resume" ? "decision-act" : verb === "stop run" || verb === "stop" ? "decision-stop" : verb === "suspend" ? "decision-suspend" : verb === "open" || verb === "open run" ? "decision-open-run" : "";
      if (id && $(id)) $(id).click();
      schedule(); return;
    }
    if (name === "mode") { setRunsMode(value); schedule(); return; }
    if (name === "view") { gotoView(value); schedule(); return; }
  };

  root.addEventListener("click", (ev) => {
    const backdrop = ev.target.closest ? ev.target.closest(".ov") : null;
    if (backdrop && !isLegacy(backdrop) && plainClick(ev)) {
      ev.preventDefault();
      ev.stopPropagation();
      if (body.dataset.runTicket === "open") closeRunTicket();
      else if (body.dataset.runDetail === "open") closeDetail();
      schedule();
      return;
    }
    const target = ev.target.closest("[data-mockup-action], [data-mockup-run], [data-mockup-mode], aside nav a[data-k], .rail a[href]");
    if (!target || !root.contains(target)) return;
    if (target.dataset.mockupAction) {
      ev.preventDefault(); ev.stopPropagation();
      visibleAction(target.dataset.mockupAction, target.dataset.mockupValue || target.textContent.trim().toLowerCase(), target);
      return;
    }
    if (target.dataset.mockupMode) {
      ev.preventDefault(); ev.stopPropagation(); setRunsMode(target.dataset.mockupMode); schedule(); return;
    }
    const nav = target.closest("aside nav a[data-k], .rail a[href]");
    if (nav) {
      ev.preventDefault(); ev.stopPropagation();
      const key = nav.dataset.k || { "/needs": "needs", "/runs": "runs", "/chat": "chat", "/today": "today" }[nav.getAttribute("href")];
      const view = { needs: "triage", runs: "runs", chat: "chat", today: "summary" }[key];
      if (view) gotoView(view); schedule(); return;
    }
    const runNode = target.closest("[data-mockup-run]");
    if (runNode && runNode.dataset.mockupRun) {
      ev.preventDefault(); ev.stopPropagation();
      const id = runNode.dataset.mockupRun;
      if (currentMockup === "needs" && target.closest(".it")) mirrorDecision(id);
      else openRun(id);
    }
  }, true);
  root.addEventListener("keydown", (ev) => {
    if (ev.key !== "Enter" && ev.key !== " ") return;
    const target = ev.target.closest("[data-mockup-action]");
    if (!target) return;
    ev.preventDefault(); target.click();
  }, true);
  root.addEventListener("input", (ev) => {
    if (ev.target.matches(".dlg input")) {
      if ($("rt-ticket")) { $("rt-ticket").value = ev.target.value; $("rt-ticket").dispatchEvent(new Event("input", { bubbles: true })); }
    }
    if (ev.target.matches(".composer input") && $("chat-message")) $("chat-message").value = ev.target.value;
    if (ev.target.matches("textarea") && $("steer-text")) $("steer-text").value = ev.target.value;
  }, true);

  for (const node of legacyRoots) {
    new MutationObserver(schedule).observe(node, { subtree: true, childList: true, attributes: true });
  }
  new MutationObserver(schedule).observe(body, { attributes: true, attributeFilter: ["class", "data-view", "data-screen", "data-runs-mode", "data-run-detail", "data-run-ticket"] });
  window.addEventListener("load", schedule);
  window.addEventListener("resize", schedule);
  render();
  if (typeof bootRead !== "undefined") bootRead.then(schedule).catch(schedule);
})();
