// chiefd web UI — everything on this page rides the Chief's /v1 endpoints.
// No other endpoint exists for the UI alone, and no terminal tab is needed.
// The home view is the two-pane triage (CDT-697 AC1): the Needs-you inbox
// left, the decision pane right. The route form and the console (run board,
// panels, chat, graph) ride the nav; the run detail is its own view.
"use strict";

const $ = (id) => document.getElementById(id);

async function getJSON(path) {
  const res = await fetch(path);
  if (!res.ok) throw new Error(`${path}: ${res.status}`);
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

// conf stamps one conformance marker on a node from its literal attribute
// text. The role literal lives at each call site: the conformance checker
// greps the page's own bytes for the marker attribute (layerA.awk:308). The
// attribute name plus the opening quote is 11 characters.
function conf(node, attr) {
  node.setAttribute("data-conf", attr.slice(11, -1));
}

function pair(list, label, value) {
  const box = el("div");
  box.appendChild(el("dt", "", label));
  box.appendChild(el("dd", "", value === "" || value === undefined || value === null ? "—" : String(value)));
  list.appendChild(box);
  return box;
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
function say(who, text) {
  const li = el("li", who === "you" ? "you" : "chief");
  conf(li, 'data-conf="chat-message"');
  li.setAttribute("aria-label", who === "you" ? "You" : "Chief");
  li.appendChild(document.createTextNode(text));
  $("thread").appendChild(li);
  $("thread").scrollTop = $("thread").scrollHeight;
  return li;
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
  ["board", "nav-board", "view-board"],
  ["kanban", "nav-kanban", "view-kanban"],
  ["timeline", "nav-timeline", "view-timeline"],
  ["chat", "nav-chat", "view-chat"],
  ["console", "nav-console", ""],
  ["route", "nav-route", ""],
];

function showView(view) {
  document.body.dataset.view = view;
  $("route-view").hidden = view !== "route";
  $("console").hidden = view !== "console";
  for (const [name, id, section] of VIEWS) {
    if (section) $(section).hidden = view !== name;
    if (name === view) $(id).setAttribute("aria-current", "page");
    else $(id).removeAttribute("aria-current");
  }
  dockBoardDrawer();
  // The timeline's bars and marks are the runs' own journal rows: they land
  // while the timeline is the view, so no other view does the fetching
  // (CDT-698-C6 AC2).
  if (view === "timeline") refreshTimeline();
  // The Console's picked pane and its journal rows exist only while the
  // console is the view (CDT-715-C3 r6), so the view switch is their one
  // activation hook.
  if (view === "console") renderConsole();
  else markConsoleRunRows();
  // The chat's seeded thread and its runs aside are the journal's own rows:
  // the view switch is their one activation hook (CDT-715-C6c, the C3
  // pattern).
  if (view === "chat") seedChatView();
}

// The phone screen (CDT-715-C2): the Mobile artboard is the Summary view at
// phone width, and the two summary scopes carry different palettes. The body
// carries the screen the page sits on, on the sheet's own 620 px boundary, so
// style.css can tell them apart; the view never changes the screen, so the
// resize listener is the only other writer.
function syncScreen() {
  document.body.dataset.screen =
    window.matchMedia("(max-width: 620px)").matches ? "mobile" : "desktop";
}

// gotoView is the nav's one path to a view: an open run detail closes first,
// and so does an open board drawer — a view never opens behind a stale
// selection (CDT-698-C3 AC4, CDT-698-C4 AC2).
function gotoView(view) {
  if (!$("detail").hidden) closeDetail();
  if (!$("board-drawer").hidden) closeBoardDrawer();
  showView(view);
}

function applyTheme(dark) {
  document.body.classList.toggle("dark", dark);
  const btn = $("theme-toggle");
  btn.textContent = dark ? "Light" : "Dark";
  btn.setAttribute("aria-pressed", String(dark));
}

// The theme key is the page's own (CDT-698-C1): light is the default on
// every first load, and a chosen dark carries to the next visit. Both
// helpers guard the store — a browser that refuses it keeps the toggle
// working for the page's lifetime.
const THEME_KEY = "chief.theme";

function storedTheme() {
  try {
    return localStorage.getItem(THEME_KEY) === "dark";
  } catch (err) {
    return false;
  }
}

function rememberTheme(dark) {
  try {
    localStorage.setItem(THEME_KEY, dark ? "dark" : "light");
  } catch (err) {
    // Storage refused: the toggle still answers this page's lifetime.
  }
}

// fmtAge renders a journaled timestamp as the operator's "how long ago"
// reading; an absent time renders empty, never a guess.
function fmtAge(ts) {
  if (!ts) return "";
  const t = Date.parse(ts);
  if (Number.isNaN(t)) return ts;
  const s = Math.max(0, Math.round((Date.now() - t) / 1000));
  if (s < 60) return `${s}s ago`;
  if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s ago`;
  return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m ago`;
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

// An operator halt asks nothing: the operator stopped the run on purpose,
// and its recovery path is a fresh attempt, never a resume prompt
// (SPEC-045 M4). Triage.dc.html shows it as a plain "Stopped" row — red
// label, no highlight bar — below the runs that wait on a decision
// (CDT-698-C2 AC1).
const OPERATOR_HALT = "operator_halt";

// HALT_READINGS words each named halt for a person. The reason code is a
// journal token; the inbox row is an operator's sentence, so no code reaches
// the page and an unnamed reason never prints its code (CDT-698-C2 AC3).
const HALT_READINGS = {
  stalled: "Stalled · no session progress",
  lease_lost: "Halted · the node lost its lease",
  reconcile_failed: "Halted · the Chief could not read its state",
  budget_exhausted: "Halted · the run budget ran out",
  handshake_failed: "Halted · the session never opened",
  premise_undelivered: "Halted · the premise never reached the session",
  workflow_halt: "Halted · the workflow asks for a decision",
  operator_halt: "Stopped · by you",
};
const HALT_FALLBACK_READING = "Halted · it needs your decision";

// WORKFLOW_HALT is the parked halt's reason token (SPEC-044 CDT-731 AC1),
// and APPROVAL_WAIT is the rationale prefix the autopilot writes before it
// blocks on a human answer (SPEC-033 M8).
const WORKFLOW_HALT = "workflow_halt";
const APPROVAL_WAIT_PREFIX = "approval-wait:";

// WORKFLOW_HALT_DETAIL_RE reads the run_halted detail the halt leg journals
// (SPEC-044 CDT-731 AC4): the BC, the gate the card asked at, and the card's
// bounded rationale. The keys are the leg's pinned format, so the board words
// the reading from the row and never guesses.
//
// COPY-ACCEPTED: divergence-expected — the sentence is one writer-pinned
// format that two runtimes read: this JavaScript literal and the chief's RE2
// (workflowHaltQuestionRE). Two runtimes cannot share one regex literal, and
// the lane runs no JS runtime that could execute a shared fixture on this
// side, so each reader pins the sentence in its own suite — web_test.go pins
// these shipped bytes; the chief tests parse the same sentence.
const WORKFLOW_HALT_DETAIL_RE =
  /^the last autopilot card of ticket (.+) is a halt: bc=(\S+) \(terminal autopilot card\) gate=(\S+) rationale=(.*)$/;

// workflowHaltCard picks the card question out of the halt report: the
// payload's gate and rationale fields when the served row carries them, the
// pinned detail format otherwise. Neither present answers null — the board
// keeps its static reading and never invents a question.
function workflowHaltCard(r) {
  if (!r.halt || r.halt.reason !== WORKFLOW_HALT) return null;
  let gate = r.halt.gate || "";
  let rationale = r.halt.rationale || "";
  if (!gate || !rationale) {
    const m = WORKFLOW_HALT_DETAIL_RE.exec(r.halt.detail || "");
    if (m) {
      gate = gate || m[3];
      rationale = rationale || m[4];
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
  return HALT_READINGS[r.halt.reason] || HALT_FALLBACK_READING;
}

// isStoppedByYou names the halt the operator chose: the journal state is a
// named halt and its reason is the stop verb's own.
function isStoppedByYou(r) {
  return !!r && stateKey(r.state) === "halted"
    && !!r.halt && r.halt.reason === OPERATOR_HALT;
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
  if (isStoppedByYou(r)) return "stopped";
  if (isStalled(r)) return "stalled";
  if (r.slot === "waiting") return "waiting";
  return stateKey(r.state);
}

// SPAWN_SLOT_WAITING is the CDT-721-C5 AC1 reading: a run the admission
// gate queued on host capacity waits for a spawn slot, and the payload's
// slot_host names the host it would spawn on. A payload with no host
// falls closed to the host-less reading — the page names the absence and
// never guesses.
const SPAWN_SLOT_WAITING = "Waiting · spawn slot";

function spawnSlotReading(r) {
  return r.slot_host ? `${SPAWN_SLOT_WAITING} on ${r.slot_host}` : SPAWN_SLOT_WAITING;
}

const TERMINAL_STATES = ["completed", "failed"];

// --- The run board ---------------------------------------------------
// Every field is the API's own (GET /v1/runs). The console view groups
// runs by ticket, each run shown as its attempt (SPEC-045 AC5); the home
// inbox lists the same rows by urgency.

let runs = [];
let selectedRun = "";
let selectedDecision = "";
// progressTS maps a run id to the session's last progress time, read from
// GET /v1/checks (CDT-671). The detail's Last output fact is the one copy.
let progressTS = new Map();
// checksById keeps each run's full checks row, the source of the stalled
// fold (CDT-697 AC5) and of the Why-it-halted reading.
let checksById = new Map();

// The inbox order (CDT-698-C2 AC1): the runs that wait on a decision lead,
// the runs the operator stopped follow as plain rows, the live and finished
// ones fall below them. The spawn-slot wait (CDT-721-C5) sits below the
// rows you stopped and above the live ones: it waits on time, not you.
const STATE_ORDER = ["halted", "stalled", "failed", "stopped", "waiting", "running",
  "claimed", "new", "completed"];

// stateRank is the board's one urgency rank: the position in STATE_ORDER, and
// a state the order does not name ranks last.
function stateRank(state) {
  const i = STATE_ORDER.indexOf(state);
  return i === -1 ? STATE_ORDER.length : i;
}

async function refreshBoard() {
  try {
    const [runsDoc, haltsDoc, queueDoc, checksDoc] = await Promise.all([
      getJSON("/v1/runs"), getJSON("/v1/halts"),
      getJSON("/v1/queue"), getJSON("/v1/checks"),
    ]);
    runs = runsDoc.runs || [];
    const checks = checksDoc.checks || [];
    progressTS = new Map(checks.map((c) => [c.run_id, c.last_progress_ts || ""]));
    checksById = new Map(checks.map((c) => [c.run_id, c]));
    renderSummary(runs);
    renderBoard(runs);
    renderKanban(runs);
    renderTimeline(runs);
    renderInbox(runs);
    renderDecision(runs);
    // The Console's panes read the same rows: the bar, the picked run, and
    // its journal window repaint on this cadence while the console is the
    // view (CDT-715-C3).
    if (document.body.dataset.view === "console") renderConsole();
    renderTally(runs);
    renderList($("halts"), haltsDoc.halts || [], haltLine);
    renderList($("queue"), queueDoc.slots || [], slotLine);
    renderList($("checks"), checks, checkLine);
    syncRunPickers(runs);
    markGraph();
    // The palette's entries read the board's rows: an open palette follows
    // the same cadence, so its list never outlives the journal (CDT-698-C8).
    if (!$("palette-backdrop").hidden) renderPalette();
    refreshSelected();
    refreshDecisionOutput();
    // The timeline's journal rows land on the board's cadence too, while the
    // timeline is the view (CDT-698-C6 AC2).
    if (document.body.dataset.view === "timeline") refreshTimeline();
    $("conn").dataset.state = "live";
    $("conn-text").textContent = "live";
  } catch (err) {
    $("conn").dataset.state = "down";
    $("conn-text").textContent = "the Chief is unreachable: " + err.message;
  }
}

// runsByTicket groups the board rows by the ticket the journal names
// (SPEC-045 M2: the run's ticket field is the grouping key, and the run id
// carries its attempt). A run with no ticket groups under its own id.
function runsByTicket(rows) {
  const groups = new Map();
  for (const r of rows) {
    const key = r.ticket || r.run_id;
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(r);
  }
  for (const list of groups.values()) {
    list.sort((a, b) => (a.attempt || 1) - (b.attempt || 1)
      || String(a.run_id).localeCompare(String(b.run_id)));
  }
  // An operator reads a control board by urgency: a group that needs a
  // decision leads, a finished group falls to the bottom.
  return [...groups.entries()].sort((x, y) =>
    (groupPriority(x[1]) - groupPriority(y[1])) || x[0].localeCompare(y[0]));
}

function groupPriority(list) {
  return list.reduce((acc, r) => Math.min(acc, stateRank(runStateKey(r))),
    STATE_ORDER.length);
}

// renderGroups paints the Console's run list. Ruling R4 (CDT-753-C6): the
// default is the artboard's flat rows in the board's urgency order — the same
// order consolePickRun answers, so the list's head and the pane always name one
// run — and the per-ticket group heads are the "Group by ticket" toggle's ON
// state (SPEC-045 AC5 as amended). A retry keeps its own row: one card per run,
// its run id and its attempt on its face.
function renderGroups(rows) {
  const host = $("ticket-groups");
  host.replaceChildren();
  const ordered = boardRows(rows);
  $("board-empty").hidden = ordered.length > 0;
  if (consoleGroup) {
    for (const [ticket, list] of runsByTicket(rows)) host.appendChild(groupBlock(ticket, list));
  } else {
    for (const r of ordered) host.appendChild(runCard(r));
  }
  markConsoleRunRows();
}

// markConsoleRunRows sheds the artboard's run-row marker from the Console's
// rows once the Console is no longer the view: the page ships the same role on
// the board's rows, so the console's cards wear the marker on this view only
// (the C3 r6 dynamic-on-activation rule, read across the shared DOM by
// CDT-715-C5).
function markConsoleRunRows() {
  if (document.body.dataset.view === "console") return;
  for (const card of $("ticket-groups").querySelectorAll(".run-card")) {
    card.removeAttribute("data-conf");
  }
}

function groupBlock(ticket, list) {
  const group = el("section", "group");
  const head = el("div", "group-head");
  head.appendChild(el("h3", "group-ticket", ticket));
  head.appendChild(el("span", "group-count",
    list.length === 1 ? "attempt 1" : `${list.length} attempts`));
  const spread = el("span", "spread");
  spread.title = list.map((r) => `${r.run_id}: ${r.state || "new"}`).join("\n");
  for (const r of list) {
    const seg = el("i", "spread-seg");
    seg.dataset.state = runStateKey(r);
    spread.appendChild(seg);
  }
  head.appendChild(spread);
  group.appendChild(head);

  const cards = el("div", "group-cards");
  for (const r of list) cards.appendChild(runCard(r));
  group.appendChild(cards);
  return group;
}

// runCard is the Console's run row: Console.html:35-57's six columns — the
// attempt, the run id, the state reading, the host, the stint, and the
// heartbeat age — from the fields GET /v1/runs serves. The picked pane beside
// it carries the artboard's fact column: host, model, phase, and the age
// (factLine), so no fact is read twice.
function runCard(r) {
  const card = el("article", "run-card");
  conf(card, 'data-conf="run-row"');
  card.dataset.state = runStateKey(r);
  card.dataset.run = r.run_id;
  if (r.run_id === selectedRun || r.run_id === consolePick) card.dataset.selected = "true";

  card.appendChild(el("span", "attempt", `#${r.attempt || 1}`));
  const pick = el("button", "run-pick", r.run_id);
  pick.type = "button";
  pick.dataset.run = r.run_id;
  pick.setAttribute("aria-controls", "detail");
  card.appendChild(pick);
  const badge = el("p", "badge", badgeText(r));
  badge.dataset.state = runStateKey(r);
  card.appendChild(badge);
  card.appendChild(el("span", "run-host", r.host || BOARD_NO_HOST));
  card.appendChild(el("span", "run-stint", r.stint ? String(r.stint) : "—"));
  card.appendChild(el("span", "run-age", fmtAge(r.last_heartbeat_ts) || "—"));
  return card;
}

// badgeText is AC5's reading: a stalled run's badge never reads as the
// bare journal state, and a run waiting for a spawn slot wears the C5
// reading, not the bare journal state (CDT-721-C5 AC1).
function badgeText(r) {
  if (isStalled(r)) return `${r.state} · stalled (needs you)`;
  if (r.slot === "waiting") return spawnSlotReading(r);
  return r.state || "new";
}

// queueFact is the run's Queue fact: the waiting runner's position, and
// when the payload names the refused grant's host, the fact names the
// spawn slot it waits on (CDT-721-C5); otherwise the slot state stands.
function queueFact(r) {
  if (!r.queue_position) return r.slot;
  return r.slot_host ? `#${r.queue_position} waiting · slot on ${r.slot_host}`
    : `#${r.queue_position} waiting`;
}

function renderTally(rows) {
  const counts = new Map();
  for (const r of rows) {
    const key = runStateKey(r);
    counts.set(key, (counts.get(key) || 0) + 1);
  }
  const order = [...counts.keys()].sort((a, b) => stateRank(a) - stateRank(b));
  const list = $("tally");
  list.replaceChildren();
  for (const key of order) {
    const li = el("li");
    li.dataset.state = key;
    li.appendChild(el("span", "n", String(counts.get(key))));
    li.appendChild(el("span", "label", key));
    list.appendChild(li);
  }
}

// --- The Needs-you inbox (CDT-674 AC1, CDT-697 AC1/AC5) ---------------
// The home leads with the runs that need a decision: halted and stalled
// runs first, then the live ones. A row is a pick: it fills the decision
// pane beside it. The actions live in the pane, not in small row buttons
// (CDT-697 AC2).
function inboxRows(rows) {
  const live = rows.filter((r) => runStateKey(r) !== "completed");
  return live.sort((a, b) =>
    (stateRank(runStateKey(a)) - stateRank(runStateKey(b)))
    || String(a.run_id).localeCompare(String(b.run_id)));
}

// waitsOnOperator names the runs the inbox marks and the decision pane
// answers: a halt the operator did not choose, a stall, and a failure. The
// run you stopped asks for nothing (CDT-698-C2 AC1/AC2).
function waitsOnOperator(r) {
  if (isStoppedByYou(r)) return false;
  return ["halted", "stalled", "failed"].includes(runStateKey(r));
}

// allowedActionsFor folds one run row through the ACTIONS gate: the same
// table the detail header uses, applied to the board row's own fields. A
// stalled run is gated as halted: it waits on the operator, and the Chief
// answers any verb its budget gate refuses with the typed refusal, shown
// verbatim (SPEC-045 AC7).
function allowedActionsFor(r) {
  const state = isStalled(r) ? "halted" : stateKey(r.state);
  const parked = state === "halted" && !!r.halt && r.halt.reason === WORKFLOW_HALT;
  return ACTIONS.filter((a) =>
    (a.from.includes(state) || (a.parkedHaltToo && parked))
    && !(a.exceptParkedHalt && parked)
    && !(a.needsResumeRoute && r.resume_supported !== true));
}

function inboxKind(r) {
  const k = runStateKey(r);
  if (k === "halted" || k === "stopped") return haltReading(r);
  if (k === "failed") return "Failed";
  if (k === "running") return "Running";
  if (k === "claimed") return "Claimed";
  if (k === "waiting") return spawnSlotReading(r);
  if (k === "new") return r.queue_position ? `Queued #${r.queue_position}` : "New";
  return r.state || "new";
}

// The row's subject line is bounded so the row stays one line high at the
// artboard's 360 px column width.
const ROW_TITLE_CHARS = 80;

// inboxTitle words the row's subject: the ticket and the first line of the
// premise the run was sent with, plus the attempt when the run id names one
// beyond the first (CDT-698-C2 AC3).
function inboxTitle(r) {
  const base = r.ticket || r.run_id;
  const subject = clip(firstLine(r.premise), ROW_TITLE_CHARS);
  if (!subject) return `${base} · attempt ${r.attempt || 1}`;
  if (r.attempt > 1) return `${base} · ${subject} · attempt ${r.attempt}`;
  return `${base} · ${subject}`;
}

// inboxMeta words the row's facts: the host, the phase the run reached, and
// the retry count only where a budget above 0 exists to spend. A fact the run
// does not carry is absent, never a placeholder (CDT-698-C2 AC3).
function inboxMeta(r) {
  const meta = [];
  if (r.host) meta.push(r.host);
  if (r.phase) meta.push(r.phase);
  if (r.halt && r.halt.retry_budget > 0) {
    meta.push(`retry ${r.halt.retry_remaining} of ${r.halt.retry_budget} left`);
  }
  return factLine(meta);
}

function inboxRow(r) {
  const row = el("div", "inbox-row");
  conf(row, 'data-conf="inbox-item"');
  row.dataset.state = runStateKey(r);
  // Only a run that waits on the operator takes the highlight bar: the run
  // you stopped is a plain row (CDT-698-C2 AC1).
  if (waitsOnOperator(r)) row.dataset.needs = "you";
  if (r.run_id === selectedDecision) row.dataset.selected = "true";

  const pick = el("button", "inbox-pick");
  pick.type = "button";
  pick.dataset.run = r.run_id;
  pick.appendChild(el("span", "inbox-kind", inboxKind(r)));
  pick.appendChild(el("span", "inbox-title", inboxTitle(r)));
  pick.appendChild(el("span", "inbox-meta", inboxMeta(r)));
  row.appendChild(pick);

  row.appendChild(el("span", "inbox-age", fmtAge(r.last_heartbeat_ts) || "—"));
  return row;
}

function renderInbox(rows) {
  const host = $("inbox-list");
  host.replaceChildren();
  const list = inboxRows(rows);
  const waiting = list.filter(waitsOnOperator);
  const running = list.filter((r) => ["running", "claimed"].includes(runStateKey(r))).length;
  const queued = list.filter((r) => runStateKey(r) === "new").length;
  const stopped = list.filter(isStoppedByYou).length;
  $("inbox-count").textContent = String(waiting.length);
  // The phone header speaks the same count in the artboard's form.
  $("mobile-badge").textContent = mobileBadgeText(waiting.length);
  const rest = [];
  if (stopped) rest.push(`${stopped} stopped`);
  if (running) rest.push(`${running} running`);
  if (queued) rest.push(`${queued} queued`);
  $("inbox-note").textContent = rest.length ? `then ${rest.join(" · ")}` : "";
  if (!list.length) {
    host.appendChild(el("p", "empty", "Nothing needs you. No run is live."));
    return;
  }
  for (const r of list) host.appendChild(inboxRow(r));
}

// --- The phone home (CDT-698-C9) -------------------------------------
// At 390 px the home is Mobile.dc.html: the "N need you" badge, one dark card
// for the run the operator owes a decision, the run list, and the full-width
// route verb. The card answers the run the decision pane answers — the inbox's
// own order, the inbox's own needs-you guard, the pane's own question, and the
// run page's own gate — so the phone layout adds no state, no gate, and no
// verb of its own.

// MOBILE_TOP_ACTIONS is the artboard's pair: the card carries the run's two
// main actions, in the gate's own priority order.
const MOBILE_TOP_ACTIONS = 2;

// mobileBadgeText words the header badge in the artboard's form.
function mobileBadgeText(n) {
  if (n === 0) return "Nothing needs you";
  if (n === 1) return "1 run needs you";
  return `${n} need you`;
}

// mobileTopRun names the run the card answers: the operator's pick when it
// still waits on them, else the run the inbox leads with.
function mobileTopRun(rows) {
  const list = inboxRows(rows).filter(waitsOnOperator);
  return list.find((x) => x.run_id === selectedDecision) || list[0] || null;
}

// mobileTopActions are the run's two main verbs, read through the gate the run
// page, the decision pane, and the board drawer all read. The artboard's first
// action is the filled one, so the gate's first allowed verb wears "primary".
function mobileTopActions(r) {
  return allowedActionsFor(r).slice(0, MOBILE_TOP_ACTIONS).map((a, i) => {
    const c = CHOICES.find((x) => x.verb === a.verb);
    const btn = el("button", "mobile-top-act", c ? c.label : a.verb);
    btn.type = "button";
    btn.dataset.verb = a.verb;
    btn.dataset.run = r.run_id;
    if (i === 0) btn.classList.add("primary");
    if (a.verb === "stop") btn.classList.add("danger");
    return btn;
  });
}

// mobileTopCard fills the card with the run's own words: the inbox row's
// reading and subject, the pane's own question, and the journal's time.
function mobileTopCard(r) {
  const card = $("mobile-top");
  card.dataset.state = runStateKey(r);
  $("mobile-top-state").textContent = factLine([inboxKind(r), r.host]);
  $("mobile-top-title").textContent = inboxTitle(r);
  $("mobile-top-why").textContent = decisionQuestion(r);
  $("mobile-top-age").textContent = fmtAge(r.last_heartbeat_ts) || "no time";
  $("mobile-top-actions").replaceChildren(...mobileTopActions(r));
}

// renderMobileTop draws the card, and closes it when nothing waits on the
// operator: the badge, the list, and the route verb stay, the card asks for
// nothing (CDT-698-C2 AC2).
function renderMobileTop(rows) {
  const r = mobileTopRun(rows);
  if (!r) {
    $("mobile-top").hidden = true;
    $("mobile-top-actions").replaceChildren();
    return;
  }
  $("mobile-top").hidden = false;
  mobileTopCard(r);
}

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

const CHOICES = [
  { verb: "resume", label: "Resume",
    effect: "Take over the same session and continue from its last step." },
  { verb: "retry", label: "Retry",
    effect: "Start a fresh attempt from the ticket. Uses one retry." },
  { verb: "stop", label: "Stop",
    effect: "Halt the run as stopped by you. Nothing is resumed later." },
];

// workflowHaltQuestion words the parked run's headline question from the
// card: the gate the operator must answer and the rationale the session
// waits on. An approval-wait card carries its remainder as the answer that
// is being waited for (CDT-731 AC4/D7).
function workflowHaltQuestion(card) {
  if (card.rationale.startsWith(APPROVAL_WAIT_PREFIX)) {
    const answer = card.rationale.slice(APPROVAL_WAIT_PREFIX.length);
    return `The ${card.gate} gate is waiting for your answer: ${answer} — resume it, retry it, or stop it?`;
  }
  return `The ${card.gate} gate asks: ${card.rationale} — resume it, retry it, or stop it?`;
}

// decisionQuestion words the headline in plain language, per state.
function decisionQuestion(r) {
  const k = runStateKey(r);
  if (k === "stalled") return "The session went quiet. Resume it, retry it, or stop it?";
  if (k === "halted") {
    const card = r.halt && r.halt.reason === WORKFLOW_HALT
      ? workflowHaltCard(r) : null;
    if (card) return workflowHaltQuestion(card);
    return "The run halted. Resume it, retry it, or stop it?";
  }
  if (k === "failed") return "The run failed. Start a fresh attempt, or stop?";
  if (k === "stopped") return "You stopped this run. Start a fresh attempt, or leave it stopped?";
  if (k === "running") return "The session is live. Nothing is asked of you — stop it if it must not finish.";
  if (k === "claimed") return "A runner has the run and is starting it. Stop it if that was a mistake.";
  return "The run is queued. Nothing is asked of you yet.";
}

// choiceTag names each card's tag: the recommended marker on the first
// allowed choice (priority resume, retry, stop), the gate's reason on a
// disabled one, the retry budget on a live Retry, and "Final" on Stop.
function choiceTag(r, c, allowed, recommended) {
  if (recommended) return "Recommended";
  const k = runStateKey(r);
  if (!allowed) {
    if (c.verb === "resume" && r.resume_supported !== true) return "no resume route";
    if (c.verb === "retry" && r.halt && r.halt.retry_remaining <= 0) return "no retries left";
    return `not valid from ${k}`;
  }
  if (c.verb === "retry" && r.halt) {
    return `${r.halt.retry_remaining} of ${r.halt.retry_budget} retries left`;
  }
  if (c.verb === "stop") return "Final";
  return "";
}

function choiceCard(r, c) {
  const allowed = allowedActionsFor(r).some((a) => a.verb === c.verb);
  const firstAllowed = allowedActionsFor(r)[0];
  const recommended = allowed && firstAllowed && firstAllowed.verb === c.verb;
  const btn = el("button", "choice-card");
  conf(btn, 'data-conf="choice-card"');
  btn.type = "button";
  btn.dataset.verb = c.verb;
  btn.appendChild(el("span", "choice-label", c.label));
  btn.appendChild(el("span", "choice-effect", c.effect));
  const tag = choiceTag(r, c, allowed, recommended);
  if (tag) btn.appendChild(el("span", "choice-tag", tag));
  if (recommended) btn.dataset.recommended = "true";
  if (!allowed) {
    btn.disabled = true;
    btn.title = `${c.verb} is not valid for a ${runStateKey(r)} run`;
  }
  return btn;
}

// haltWhy words the halt for the "Why it halted" block: the plain-language
// reading, with the label the row already carries trimmed off its front.
function haltWhy(r) {
  return haltReading(r).replace(/^(Halted|Stopped) · /, "");
}

// decisionWhy words the "Why it halted" block from the journal's own
// fields: the halt report, the checks reading, the state.
function decisionWhy(r) {
  const k = runStateKey(r);
  if (k === "halted" && r.halt) {
    const bits = [haltWhy(r)];
    if (r.halt.detail) bits.push(r.halt.detail);
    bits.push(`${r.halt.retry_remaining} of ${r.halt.retry_budget} retries left`);
    return bits.join(" — ");
  }
  if (k === "stalled") {
    const c = checksById.get(r.run_id) || {};
    const since = c.last_progress_ts ? `since ${fmtAge(c.last_progress_ts)}` : "with no progress time";
    const flag = c.stalled ? "the watchdog's stall limit passed"
      : "the no-progress bound passed";
    return `No session progress ${since} — ${flag}. The journal still calls the run running; the Chief lists it here because it waits on you (CDT-697 AC5).`;
  }
  if (k === "failed") return "The run failed. The journal rows carry the failure.";
  if (k === "stopped") {
    const detail = r.halt && r.halt.detail ? ` — ${r.halt.detail}` : "";
    return `You stopped this run${detail}. Nothing resumes it: a fresh attempt from the ticket is the way forward.`;
  }
  if (k === "running") return "The session is live and printing. Nothing is asked of you.";
  if (k === "claimed") return "A runner claimed the run and is starting the session.";
  return r.queue_position ? `The run waits in the queue at #${r.queue_position}.`
    : "The run is new and unclaimed.";
}

// markInboxSelected highlights the inbox row the decision pane answers.
function markInboxSelected() {
  for (const row of $("inbox-list").children) {
    const pick = row.querySelector && row.querySelector("button.inbox-pick");
    if (pick && pick.dataset.run === selectedDecision) row.dataset.selected = "true";
    else if (row.dataset) delete row.dataset.selected;
  }
}

function clearDecision() {
  $("decision-slug").textContent = "";
  $("decision-age").textContent = "";
  $("decision-question").textContent = DECISION_EMPTY;
  $("decision-choices").replaceChildren();
  $("decision-why-body").textContent = "—";
  $("decision-output").replaceChildren();
  $("decision-steer-form").hidden = true;
  hideDecisionRefusal();
}

// renderDecision answers the one run the operator is asked about. A run they
// stopped, a live run, and a finished run ask nothing, so they never fill the
// pane: with none left it keeps its calm empty state (CDT-698-C2 AC2).
function renderDecision(rows) {
  const list = inboxRows(rows).filter(waitsOnOperator);
  if (!list.some((r) => r.run_id === selectedDecision)) {
    selectedDecision = list.length ? list[0].run_id : "";
  }
  // The phone layout answers the run the pane answers, so one pick drives
  // both (CDT-698-C9 AC1).
  renderMobileTop(rows);
  const r = list.find((x) => x.run_id === selectedDecision);
  if (!r) {
    clearDecision();
    return;
  }
  markInboxSelected();

  $("decision-slug").textContent = factLine(
    [r.run_id, r.host, `stint ${r.stint || r.attempt || 1}`]);
  const k = runStateKey(r);
  const age = fmtAge(r.last_heartbeat_ts);
  $("decision-age").textContent = age ? `${k[0].toUpperCase()}${k.slice(1)} ${age}` : "";
  $("decision-question").textContent = decisionQuestion(r);
  $("decision-choices").replaceChildren(
    ...CHOICES.map((c) => choiceCard(r, c)));
  $("decision-why-body").textContent = decisionWhy(r);
  $("decision-steer-form").hidden = false;
  hideDecisionRefusal();
}

// refreshDecisionOutput tails the selected run's transcript through the
// same bounded read the detail page uses. A response for a run the
// operator has since unselected is dropped.
async function refreshDecisionOutput() {
  const id = selectedDecision;
  if (!id) return;
  try {
    const tail = await getJSON(
      `/v1/runs/${encodeURIComponent(id)}/output?lines=${DECISION_OUTPUT_LINES}`);
    if (id !== selectedDecision) return;
    const out = $("decision-output");
    out.replaceChildren();
    const lines = (tail.lines || []).slice(-DECISION_OUTPUT_LINES);
    if (!lines.length) {
      out.textContent = tail.reason || "— the tail is empty —";
    } else {
      for (const line of lines) {
        for (const part of decodeTranscript(line, tail.host)) {
          out.appendChild(el("div", "line " + part.cls, part.text));
        }
      }
      out.appendChild(el("div", "out-meta", "— tail —"));
    }
  } catch (err) {
    if (id === selectedDecision) {
      $("decision-output").textContent = `the output tail is unreadable: ${err.message}`;
    }
  }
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

async function postChoiceAction(r, action) {
  hideDecisionRefusal();
  hideBoardRefusal();
  hideMobileRefusal();
  say("you", `${action.verb[0].toUpperCase()}${action.verb.slice(1)} ${r.run_id}`);
  const res = await postAction(r.run_id, action);
  // The refusal is the API's verbatim typed message (SPEC-045 AC7), shown
  // wherever the operator posted the verb from (CDT-698-C4 AC3).
  if (!res.ok) {
    const message = `Refused (${res.status}): ${res.data.error || "the Chief gave no reason"}`;
    showDecisionRefusal(message);
    showBoardRefusal(message);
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
    ? `Stopped ${r.run_id}: the run is halted:${res.data.halted || "operator_halt"}.`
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

const SUMMARY_EMPTY = {
  needs: "Nothing needs a word from you.",
  working: "No run is working.",
  earlier: "Nothing has finished today.",
};

// SUMMARY_EARLIER_ROWS bounds the earlier window when nothing finished
// today (CDT-715-C6 r4): the artboard (Calm.html:53) shows two chips, and
// the shipped day filter starves on a recorded journal. The window is the
// artboard's own shape, the data is the journal's — the C5 r5
// BOARD_LOG_LINES precedent.
const SUMMARY_EARLIER_ROWS = 2;

// WORKING_STATES are the runs the Chief is busy with: a live session. A
// queued run waits for a runner and a finished run is history, so neither is
// "working".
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

function summaryWorkingRows(rows) {
  return rows.filter((r) => WORKING_STATES.includes(runStateKey(r)));
}

// summaryNeedsRows is the inbox's rule, unchanged: the runs that wait on the
// operator (waitsOnOperator). A run you stopped asks for nothing (AC3).
function summaryNeedsRows(rows) {
  return rows.filter(waitsOnOperator);
}

// dayStamp names the calendar day one timestamp falls on, read in the
// operator's own day terms. An absent or unreadable time has no day, so it is
// never "today".
function dayStamp(value) {
  if (!value) return "";
  const d = value instanceof Date ? value : new Date(Date.parse(value));
  if (Number.isNaN(d.getTime())) return "";
  return `${d.getFullYear()}-${d.getMonth() + 1}-${d.getDate()}`;
}

// summaryEarlier is the runs that finished today (AC2). When the day holds
// none, the bounded earlier window stands in: the last
// SUMMARY_EARLIER_ROWS terminal runs in the board's own urgency order
// (CDT-715-C6 r4). The chips keep fmtAge, so an older run says its age.
function summaryEarlier(rows, now) {
  const today = dayStamp(now);
  if (!today) return [];
  const sameDay = rows.filter((r) => TERMINAL_STATES.includes(stateKey(r.state))
    && dayStamp(r.last_heartbeat_ts) === today);
  if (sameDay.length) return sameDay;
  return boardRows(rows)
    .filter((r) => TERMINAL_STATES.includes(stateKey(r.state)))
    .slice(-SUMMARY_EARLIER_ROWS);
}

// dayPart words the moment for the quiet line above the headline.
function dayPart(now) {
  const hour = now.getHours();
  const part = hour < 12 ? "morning" : (hour < 18 ? "afternoon" : "evening");
  return `${DAY_NAMES[now.getDay()]} ${part}`;
}

// summaryWhy words a card's one line from the journal's own facts: the halt's
// plain-language reading, the failure's next step, and otherwise the decision
// pane's reading. No reason code reaches the page (the C2 rule).
function summaryWhy(r) {
  const k = runStateKey(r);
  if (k === "halted" || k === "stalled") return haltWhy(r);
  if (k === "failed") return "The run failed. A fresh attempt starts from the ticket.";
  return decisionWhy(r);
}

// summaryPrimary is a card's one action: the first verb the gate table allows
// for this run, wearing the decision card's own label.
function summaryPrimary(r) {
  const allowed = allowedActionsFor(r)[0];
  if (!allowed) return null;
  return CHOICES.find((c) => c.verb === allowed.verb) || null;
}

function summaryDetails(r, className) {
  const btn = el("button", className, "Details");
  btn.type = "button";
  btn.dataset.run = r.run_id;
  return btn;
}

function summaryNeedCard(r) {
  const card = el("div", "summary-card");
  conf(card, 'data-conf="card"');
  card.dataset.state = runStateKey(r);
  card.dataset.run = r.run_id;
  // The phone's hero wears the artboard's state dot (artboard 08, Mobile;
  // CDT-715-C6 r5). On the wider Calm page it is an unmeasured span.
  const dot = el("span", "summary-run-dot");
  dot.setAttribute("aria-hidden", "true");
  conf(dot, 'data-conf="run-status-dot"');
  card.appendChild(dot);
  // The artboard's row (Calm.html:31) is one flex row: the run's words beside
  // the verbs. CDT-753-C6 puts the measured run-action-row on that row, so the
  // words ride inside it.
  const row = el("div", "summary-card-body");
  conf(row, 'data-conf="run-action-row"');
  const words = el("div", "summary-card-text");
  words.appendChild(el("p", "summary-card-kind", inboxKind(r)));
  words.appendChild(el("p", "summary-card-title", inboxTitle(r)));
  words.appendChild(el("p", "summary-card-why", summaryWhy(r)));
  row.appendChild(words);
  const primary = summaryPrimary(r);
  const acts = el("div", "summary-card-actions");
  const verb = el("button", "summary-act primary",
    primary ? primary.label : "Open the run");
  verb.type = "button";
  verb.dataset.run = r.run_id;
  verb.dataset.verb = primary ? primary.verb : "";
  verb.disabled = !primary;
  acts.appendChild(verb);
  acts.appendChild(summaryDetails(r, "summary-act"));
  row.appendChild(acts);
  card.appendChild(row);
  return card;
}

function summaryWorkingCard(r) {
  const card = el("div", "summary-card");
  card.dataset.state = runStateKey(r);
  card.dataset.run = r.run_id;
  card.appendChild(el("p", "summary-card-title", inboxTitle(r)));
  const bits = [];
  if (r.phase) bits.push(`The session is in ${r.phase}.`);
  const out = fmtAge(progressTS.get(r.run_id) || "");
  bits.push(out ? `Last output ${out}.` : "The session carries no output time.");
  card.appendChild(el("p", "summary-card-why", bits.join(" ")));
  card.appendChild(summaryDetails(r, "summary-act"));
  return card;
}

function summaryChip(r) {
  const chip = el("button", "summary-chip");
  conf(chip, 'data-conf="done-chip"');
  chip.type = "button";
  chip.dataset.run = r.run_id;
  chip.appendChild(el("strong", "", r.ticket || r.run_id));
  chip.appendChild(el("span", "", ` · ${fmtAge(r.last_heartbeat_ts) || "no time"}`));
  return chip;
}

// mobileRunCard is the phone's run-list row (artboard 08, Mobile,
// CDT-715-C6 r5): the run's own dot, the inbox title, and the board's state
// word. A run the journal lacks renders nowhere.
function mobileRunCard(r) {
  const card = el("article", "mobile-run-card");
  conf(card, 'data-conf="card"');
  card.dataset.state = runStateKey(r);
  card.dataset.run = r.run_id;
  const dot = el("span", "summary-run-dot");
  dot.setAttribute("aria-hidden", "true");
  conf(dot, 'data-conf="run-status-dot"');
  card.appendChild(dot);
  card.appendChild(el("p", "mobile-run-title", inboxTitle(r)));
  card.appendChild(el("p", "mobile-run-state", boardStateText(r)));
  return card;
}

function renderSummary(rows) {
  const now = new Date();
  const needs = summaryNeedsRows(rows);
  const working = summaryWorkingRows(rows);
  $("summary-when").textContent = dayPart(now);
  $("summary-headline").textContent = summaryHeadline(working.length, needs.length);

  const needsHost = $("summary-needs");
  needsHost.replaceChildren();
  if (!needs.length) needsHost.appendChild(el("p", "empty", SUMMARY_EMPTY.needs));
  for (const r of needs) needsHost.appendChild(summaryNeedCard(r));

  // The phone fold (artboard 08, Mobile; CDT-715-C6 r5): the run list under
  // the hero, and the view's verb stamped as the artboard's primary action.
  // syncScreen sets data-screen at boot, so the desktop page never stamps.
  const isPhone = document.body.dataset.screen === "mobile";
  const listHost = $("summary-runlist");
  listHost.hidden = !isPhone;
  listHost.replaceChildren();
  if (isPhone) {
    const heroRuns = new Set(needs.map((r) => r.run_id));
    for (const r of boardRows(rows)) {
      if (heroRuns.has(r.run_id)) continue;
      listHost.appendChild(mobileRunCard(r));
    }
  }
  const verb = $("summary-run-ticket");
  if (isPhone) conf(verb, 'data-conf="primary-action"');
  else verb.removeAttribute("data-conf");

  const workHost = $("summary-working");
  workHost.replaceChildren();
  if (!working.length) workHost.appendChild(el("p", "empty", SUMMARY_EMPTY.working));
  for (const r of working) workHost.appendChild(summaryWorkingCard(r));

  const earlier = summaryEarlier(rows, now);
  const earlyHost = $("summary-earlier");
  earlyHost.replaceChildren();
  if (!earlier.length) earlyHost.appendChild(el("p", "empty", SUMMARY_EMPTY.earlier));
  for (const r of earlier) earlyHost.appendChild(summaryChip(r));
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
};
const BOARD_STATE_FALLBACK = "the journal names no state for this run";
const BOARD_NO_HOST = "no host named";
const BOARD_NO_WORKFLOW = "no workflow named";
const BOARD_EMPTY = "Nothing has run yet. Route work to start one.";
const BOARD_DRAWER_NONE = "The gate allows no verb for this run."
  + " The run page reads the same gate.";

// BOARD_LOG_LINES bounds the drawer's session tail (Main.html:113's log box
// shows three lines); BOARD_LOG_NONE names the absence, the way the Console's
// session tail names its empty tail (CDT-715-C5 r5).
const BOARD_LOG_LINES = 3;
const BOARD_LOG_NONE = "— the session tail holds no lines —";

// boardRows is the board's row set: every run the journal serves, in the
// inbox's own urgency order. No state is filtered out — a finished run is a
// row like any other (AC1).
function boardRows(rows) {
  return rows.slice().sort((a, b) =>
    (stateRank(runStateKey(a)) - stateRank(runStateKey(b)))
    || String(a.run_id).localeCompare(String(b.run_id)));
}

// boardStateText is one row's state in plain language: a halt wears its
// reading, a stall names the stall, and every other state wears its word.
function boardStateText(r) {
  const k = runStateKey(r);
  if (k === "halted" || k === "stopped") return haltReading(r);
  if (k === "stalled") return HALT_READINGS.stalled;
  return STATE_WORDS[k] || BOARD_STATE_FALLBACK;
}

// boardRow is the artboard's row: the ticket line over the run id, the state,
// the host, the workflow, and the age. The whole row is the pick, so a row is
// a button that names the drawer it opens.
function boardRow(r) {
  const row = el("button", "board-row");
  conf(row, 'data-conf="run-row"');
  row.type = "button";
  row.dataset.state = runStateKey(r);
  row.dataset.run = r.run_id;
  row.setAttribute("aria-controls", "board-drawer");
  if (r.run_id === boardPick) row.dataset.selected = "true";

  const run = el("span", "board-run");
  run.appendChild(el("span", "board-title", inboxTitle(r)));
  run.appendChild(el("span", "board-id mono", r.run_id));
  row.appendChild(run);
  const state = el("span", "board-state", boardStateText(r));
  conf(state, 'data-conf="status-pill"');
  row.appendChild(state);
  row.appendChild(el("span", "board-host", r.host || BOARD_NO_HOST));
  row.appendChild(el("span", "board-wf mono", r.workflow || BOARD_NO_WORKFLOW));
  row.appendChild(el("span", "board-age", fmtAge(r.last_heartbeat_ts) || "no time"));
  return row;
}

// boardPick is the row the drawer answers. It is the board's own choice: the
// inbox's selected decision and the run detail's selected run are separate.
let boardPick = "";

function renderBoard(rows) {
  const host = $("board-rows");
  host.replaceChildren();
  const list = boardRows(rows);
  const empty = $("board-none");
  empty.textContent = BOARD_EMPTY;
  empty.hidden = list.length > 0;
  $("board-count").textContent = list.length === 1
    ? "One run in the journal"
    : `${list.length} runs in the journal`;
  for (const r of list) host.appendChild(boardRow(r));
  renderBoardDrawer();
}

// openBoardDrawer answers the picked run in the drawer beside the table. The
// board stays on screen (AC2): the drawer unhides, no view changes. It docks
// into the view the pick came from first, so a kanban card answers in the
// kanban (CDT-698-C5 AC2).
function openBoardDrawer(runID) {
  boardPick = runID;
  // The composer belongs to the picked run: a note typed for another run never
  // rides the new pick (ruling 3e92aabf, class E5).
  $("board-drawer-steer-text").value = "";
  dockBoardDrawer();
  hideBoardRefusal();
  $("board-drawer").hidden = false;
  renderBoard(runs);
}

function closeBoardDrawer() {
  boardPick = "";
  $("board-drawer").hidden = true;
  $("board-drawer-steer-text").value = "";
  hideBoardRefusal();
  renderBoard(runs);
}

// renderBoardDrawer fills the drawer with the artboard's four facts, read
// from the board row and the checks row — never a client-side guess. A pick
// the journal no longer serves closes the drawer.
function renderBoardDrawer() {
  const drawer = $("board-drawer");
  const r = runs.find((x) => x.run_id === boardPick);
  $("board-drawer-slug").textContent = r ? r.run_id : "";
  $("board-drawer-title").textContent = r ? inboxTitle(r) : "—";
  const facts = $("board-drawer-facts");
  facts.replaceChildren();
  const actions = $("board-drawer-actions");
  actions.replaceChildren();
  if (!r) {
    $("board-drawer-log").textContent = "";
    drawer.hidden = true;
    return;
  }
  drawer.hidden = false;
  pair(facts, "Host", r.host);
  pair(facts, "Model", r.model);
  pair(facts, "Step", r.phase);
  pair(facts, "Last output", fmtAge(progressTS.get(r.run_id) || ""));
  boardDrawerActions(r);
  loadBoardDrawerLog(r.run_id);
}

// loadBoardDrawerLog quotes the picked run's transcript tail in the drawer's
// log box: the API bounds the read (lines and bytes), and an absent
// transcript answers with its reason, never an invented line (CDT-715-C5 r5).
async function loadBoardDrawerLog(runID) {
  const node = $("board-drawer-log");
  try {
    const tail = await getJSON(
      `/v1/runs/${encodeURIComponent(runID)}/output?lines=${BOARD_LOG_LINES}`);
    const lines = tail.lines || [];
    node.textContent = lines.length
      ? lines.slice(-BOARD_LOG_LINES).join("\n")
      : tail.reason || BOARD_LOG_NONE;
  } catch (err) {
    node.textContent = `the output tail is unreadable: ${err.message}`;
  }
}

// boardDrawerActions lists the picked run's verbs: the same gate the run page
// reads — allowedActionsFor over the shipped ACTIONS table, with the host's
// resume route honored — wearing the decision cards' labels (AC3). The drawer
// adds no gate and invents no verb.
function boardDrawerActions(r) {
  const host = $("board-drawer-actions");
  const allowed = allowedActionsFor(r);
  if (!allowed.length) {
    host.appendChild(el("p", "board-drawer-none", BOARD_DRAWER_NONE));
  }
  for (const a of allowed) {
    const c = CHOICES.find((x) => x.verb === a.verb);
    const btn = el("button", "board-act", c ? c.label : a.verb);
    btn.type = "button";
    btn.dataset.verb = a.verb;
    btn.dataset.run = r.run_id;
    if (a.verb === "resume") btn.classList.add("primary");
    if (a.verb === "stop") btn.classList.add("danger");
    host.appendChild(btn);
  }
  // Send steer leads the row, as the artboard draws it (Main.dc.html:84): it is
  // the composer's submit, reached through the form attribute, so the composer
  // stays one line and the drawer's box keeps the artboard's height.
  const send = el("button", "board-act board-steer-send", "Send steer");
  send.type = "submit";
  send.setAttribute("form", "board-drawer-steer");
  send.classList.add("primary");
  host.insertBefore(send, host.firstChild);
}

function showBoardRefusal(message) {
  const node = $("board-drawer-refusal");
  node.textContent = message;
  node.hidden = false;
}

function hideBoardRefusal() {
  const node = $("board-drawer-refusal");
  node.textContent = "";
  node.hidden = true;
}

// --- The Runs kanban view (CDT-698-C5, R2 ruling CDT-753-C6) ----------
// The kanban view, per artboard 03 (Kanban.dc.html): the artboard's four
// columns by default, each card carrying the ticket, the host, the state pill,
// and the age. The R2 ruling (operator, 2026-12-05) supersedes CDT-698-C5 AC1's
// one-column-per-state rule: every other state folds into a default column and
// keeps its own pill, so no run disappears, and each folded state has a toggle
// that opens a column of its own. The columns come from the board's own reading
// of a run (runStateKey), the header words are the page's own, so no journal
// token reaches a column, and a column the journal leaves empty stays on the
// board with a note (the C4 rule set, re-read).

// KANBAN_ORDER is the column order — Queued, Running, the runs that need you,
// Done — with the states the four columns group opened out into the shipped
// state model. It orders the columns; KANBAN_COLUMNS chooses which are open.
const KANBAN_ORDER = ["new", "claimed", "waiting", "running", "stalled",
  "halted", "failed", "stopped", "completed"];

// KANBAN_COLUMNS is the artboard's default board (Kanban.dc.html:58-68): the
// four columns the R2 ruling shows every viewer, in KANBAN_ORDER's order.
const KANBAN_COLUMNS = ["new", "running", "halted", "completed"];

// KANBAN_FOLD is the R2 folding: claimed and waiting go to Queued, stalled
// goes to Running, failed goes to Needs you, stopped goes to Done. A state the
// table does not name goes to Needs you, so a state the journal invents keeps
// its run on the board where the operator will see it.
const KANBAN_FOLD = {
  new: "new", claimed: "new", waiting: "new",
  running: "running", stalled: "running",
  halted: "halted", failed: "halted",
  stopped: "completed", completed: "completed",
};
const KANBAN_FOLD_FALLBACK = "halted";

// KANBAN_TOGGLES names the states a viewer can open into a column of their own;
// KANBAN_TOGGLE_KEY is where that set is saved, per viewer, off by default.
const KANBAN_TOGGLES = ["claimed", "waiting", "stalled", "failed", "stopped"];
const KANBAN_TOGGLE_KEY = "chief.kanbanToggles";

// KANBAN_WORDS heads each column in plain words: the artboard's word where it
// names the column ("Queued", "Needs you", "Done") and the board's word
// (STATE_WORDS) for the states it leaves out. A folded card wears the same word
// as its pill, so the run's own state stays on the card.
const KANBAN_WORDS = {
  new: "Queued", claimed: "Claimed", waiting: "Waiting", running: "Running",
  stalled: "Stalled", halted: "Needs you", failed: "Failed",
  stopped: "Stopped", completed: "Done",
};

// KANBAN_EMPTY words a column with no cards, so an empty column reads as a
// calm statement and never as a broken panel.
const KANBAN_EMPTY = {
  new: "No run waits in the queue.",
  claimed: "No runner has taken a run.",
  waiting: "No run waits for a spawn slot.",
  running: "No session is live.",
  stalled: "No session has gone quiet.",
  halted: "Nothing needs a decision from you.",
  failed: "No run has failed.",
  stopped: "You have stopped no run.",
  completed: "No run has finished.",
};
const KANBAN_EMPTY_FALLBACK = "No run is in this state.";

// kanbanFoldOf is one state's default column: the R2 fold, with the needs-you
// column carrying any state the table does not name.
function kanbanFoldOf(key) {
  return KANBAN_FOLD[key] || KANBAN_FOLD_FALLBACK;
}

// kanbanColumnFor is the column one run rides: its own state when the viewer
// opened it, the state's default column otherwise. Every run answers exactly
// one column, so no run disappears when a state folds.
function kanbanColumnFor(r, toggles) {
  const key = runStateKey(r);
  return toggles.includes(key) ? key : kanbanFoldOf(key);
}

// storedKanbanToggles reads this viewer's toggle set. It is off by default:
// storage that refuses, holds nothing, or holds anything the row cannot open
// answers with the empty set, the way the theme key's reader does (CDT-698-C1).
function storedKanbanToggles() {
  try {
    const saved = JSON.parse(localStorage.getItem(KANBAN_TOGGLE_KEY) || "[]");
    return KANBAN_TOGGLES.filter((key) => saved.includes(key));
  } catch (err) {
    return [];
  }
}

function rememberKanbanToggles(toggles) {
  try {
    localStorage.setItem(KANBAN_TOGGLE_KEY, JSON.stringify(toggles));
  } catch (err) {
    // Storage refused: the toggles still answer this page's lifetime.
  }
}

let kanbanToggles = storedKanbanToggles();

// kanbanOpen is the open column set: the artboard's four, plus a column for
// every state the viewer toggled on, in KANBAN_ORDER's column order.
function kanbanOpen(toggles) {
  const open = KANBAN_COLUMNS.slice();
  for (const key of KANBAN_TOGGLES) {
    if (toggles.includes(key) && !open.includes(key)) open.push(key);
  }
  return KANBAN_ORDER.filter((key) => open.includes(key));
}

// kanbanColumns is the column set the viewer sees, with any column the fold
// names added last, so a state the shipped tables never saw is still on the
// board rather than invisible.
function kanbanColumns(rows, toggles) {
  const keys = kanbanOpen(toggles);
  for (const r of rows) {
    const key = kanbanColumnFor(r, toggles);
    if (!keys.includes(key)) keys.push(key);
  }
  return keys;
}

// kanbanColumnRows is one column's card set: the board's own urgency order,
// kept to the runs whose column the shipped fold lands on this key.
function kanbanColumnRows(rows, key, toggles) {
  return boardRows(rows).filter((r) => kanbanColumnFor(r, toggles) === key);
}

function kanbanHeader(key) {
  return KANBAN_WORDS[key] || STATE_WORDS[key] || BOARD_STATE_FALLBACK;
}

function kanbanEmptyNote(key) {
  return KANBAN_EMPTY[key] || KANBAN_EMPTY_FALLBACK;
}

// kanbanSubject is the card's title line: the premise's first line, clipped
// to the inbox's bound, with the attempt named when the run carries no
// premise (the inboxTitle pattern, minus the ticket the card shows above).
function kanbanSubject(r) {
  const subject = clip(firstLine(r.premise), ROW_TITLE_CHARS);
  return subject || `attempt ${r.attempt || 1}`;
}

// kanbanCard is the artboard's card (Kanban.html:37-66): the ticket and the
// host on the top line, the subject below, the running card's progress track,
// and the age under it; the runs that need you carry their own verb chips.
// The whole card is the drawer's pick (AC2): a cover button under the chips
// keeps the pick while the card wears the artboard's article box. A live
// run's progress fraction is unknowable from the board's row, so the track
// carries an indeterminate stripe and claims no number (CDT-715-C4 r4).
// K4 (ruling 3e92aabf) narrows R2 clause 2: the state pill rides a FOLDED card
// only — a card whose own state is not the column it rides. A card in its own
// column needs no pill, because the column head already names that state, and
// the artboard's 18 px card top line has no room for a pill the board does not
// draw. The columnKey argument is the column the card was rendered into.
function kanbanCard(r, columnKey) {
  const card = el("article", "kanban-card");
  conf(card, 'data-conf="kanban-card"');
  card.dataset.state = runStateKey(r);
  card.setAttribute("aria-controls", "board-drawer");
  if (r.run_id === boardPick) card.dataset.selected = "true";

  const pick = el("button", "kanban-card-pick");
  pick.type = "button";
  pick.dataset.run = r.run_id;
  pick.setAttribute("aria-label", inboxTitle(r));
  card.appendChild(pick);

  const top = el("div", "kanban-card-top");
  top.appendChild(el("span", "kanban-ticket mono", r.ticket || r.run_id));
  // K4: a folded card keeps its own state pill, so the column's word never
  // reads as the run's state. A card in its own column draws no pill.
  if (runStateKey(r) !== columnKey) {
    const pill = el("span", "kanban-card-state", kanbanHeader(runStateKey(r)));
    pill.dataset.state = runStateKey(r);
    top.appendChild(pill);
  }
  top.appendChild(el("span", "kanban-host", r.host || BOARD_NO_HOST));
  card.appendChild(top);
  card.appendChild(el("p", "kanban-title", kanbanSubject(r)));
  if (runStateKey(r) === "running") {
    const track = el("div", "kanban-card-progress");
    conf(track, 'data-conf="card-progress"');
    track.appendChild(el("span", "kanban-card-progress-fill"));
    card.appendChild(track);
  }
  card.appendChild(el("p", "kanban-age", fmtAge(r.last_heartbeat_ts) || "no time"));
  if (waitsOnOperator(r)) {
    const actions = el("div", "kanban-card-actions");
    conf(actions, 'data-conf="card-action"');
    for (const a of allowedActionsFor(r)) {
      const c = CHOICES.find((x) => x.verb === a.verb);
      const chip = el("button", "kanban-card-chip", c ? c.label : a.verb);
      chip.type = "button";
      chip.dataset.verb = a.verb;
      chip.dataset.run = r.run_id;
      actions.appendChild(chip);
    }
    const open = el("button", "kanban-card-chip kanban-card-open", "Open");
    open.type = "button";
    open.dataset.run = r.run_id;
    actions.appendChild(open);
    card.appendChild(actions);
  }
  return card;
}

// kanbanColumn is the artboard's column: the header with its count, the cards,
// and — when the journal leaves the column empty — its note. An empty column
// is never hidden (AC3).
function kanbanColumn(key, list) {
  const header = kanbanHeader(key);
  const col = el("section", "kanban-column");
  conf(col, 'data-conf="kanban-col"');
  col.dataset.state = key;
  col.setAttribute("aria-label", header);

  const head = el("h2", "kanban-column-head", header);
  head.appendChild(el("span", "kanban-column-count", String(list.length)));
  col.appendChild(head);

  const cards = el("div", "kanban-cards");
  for (const r of list) cards.appendChild(kanbanCard(r, key));
  col.appendChild(cards);
  if (!list.length) col.appendChild(el("p", "kanban-empty", kanbanEmptyNote(key)));
  return col;
}

// renderKanbanToggles draws the R2 toggle row: one chip per state that can open
// a column of its own, worded with the state's own column word, pressed when the
// viewer has it open. The row is the board's own chrome: it reads no endpoint.
function renderKanbanToggles() {
  const row = $("kanban-toggles");
  row.replaceChildren();
  for (const key of KANBAN_TOGGLES) {
    const on = kanbanToggles.includes(key);
    const chip = el("button", "kanban-toggle", kanbanHeader(key));
    chip.type = "button";
    conf(chip, 'data-conf="kanban-toggle"');
    chip.dataset.state = key;
    chip.setAttribute("aria-pressed", on ? "true" : "false");
    row.appendChild(chip);
  }
}

function renderKanban(rows) {
  const host = $("kanban-columns");
  host.replaceChildren();
  renderKanbanToggles();
  const list = boardRows(rows);
  const columns = kanbanColumns(list, kanbanToggles);
  for (const key of columns) {
    host.appendChild(kanbanColumn(key, kanbanColumnRows(list, key, kanbanToggles)));
  }
}

// --- The Runs timeline view (CDT-698-C6) -----------------------------
// The timeline view, per artboard 04 (Timeline.dc.html): one lane per run on
// one shared time axis. Each bar is drawn from the run's own journal rows —
// it spans the first row the run carries to the row that ended it, and a
// live run's bar reaches now — and the halts and the decisions that lifted
// them sit on the bar as marks. The geometry is pure CSS on percentages of
// the one shared window: no canvas, no library. The axis labels are the
// page's own clock words, never a raw ISO row (the C2 rule).

// The journal rows a bar ends on: the run's state stopped advancing at one
// of these — a halt, a finish, a failure. A live run's bar ends at now
// instead (the board's own working set).
const TIMELINE_END_KINDS = ["run_halted", "run_completed", "run_failed"];

// The mark set (AC2): a halt and the decision that lifted it, read off the
// run's own journal rows. The words are the page's own readings — a halt
// wears its HALT_READINGS word, never its reason code (the C2 rule).
const TIMELINE_MARK_KINDS = ["run_halted", "run_resumed"];
const TIMELINE_RESUME_WORD = "Resumed";

// The quiet notes a lane carries while it has no bar: rows still on their
// way, rows the API could not serve, and a run the journal has not started.
const TIMELINE_READING = "reading the journal…";
const TIMELINE_UNREADABLE = "The journal rows are unreadable.";
const TIMELINE_NOT_STARTED = "The run has not started yet.";

// The axis is the artboard's: six hour lines between the window's ends.
const TIMELINE_TICKS = 6;
const MONTH_WORDS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun",
  "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

// timelineMoment words one instant for the axis: a clock time, with the day
// beside it when the window spans more than one day. It composes the words
// from the date's own parts, so no cell prints the journal's raw ISO row.
function timelineMoment(ms, withDay) {
  const d = new Date(ms);
  if (Number.isNaN(d.getTime())) return "";
  const clock = `${String(d.getHours()).padStart(2, "0")}:` +
    `${String(d.getMinutes()).padStart(2, "0")}`;
  return withDay ? `${MONTH_WORDS[d.getMonth()]} ${d.getDate()} · ${clock}` : clock;
}

// timelineEvts keeps each run's fetched journal rows — the timeline's one
// source, the same /v1 verb the run detail reads. A fetch that failed stores
// null, so the lane names it instead of guessing.
let timelineEvts = new Map();

// timelineStartEnd reads one run's span off its journal rows: the first row
// is the bar's start; the end is the run's last end-kind row — or now while
// the run is live (AC1).
function timelineStartEnd(r, evs, now) {
  let start = 0;
  let end = 0;
  for (const ev of evs) {
    const t = Date.parse(ev.ts);
    if (Number.isNaN(t)) continue;
    if (!start || t < start) start = t;
    if (WORKING_STATES.includes(runStateKey(r))) {
      end = now;
      continue;
    }
    if (TIMELINE_END_KINDS.includes(ev.kind) && t > end) end = t;
  }
  return { start, end };
}

// timelineWindow is the one shared span every bar and mark rides: the
// earliest journal row the board serves to the latest end any run names,
// with now inside it so a live bar can reach now (AC1).
function timelineWindow(spans, now) {
  let start = now;
  let end = now;
  for (const { start: s, end: e } of spans) {
    if (s && s < start) start = s;
    if (e > end) end = e;
  }
  return { start, end };
}

// timelinePct places one instant on the shared window as a percentage.
function timelinePct(ms, win) {
  const span = win.end - win.start;
  if (!Number.isFinite(ms) || span <= 0) return 0;
  return Math.min(100, Math.max(0, ((ms - win.start) / span) * 100));
}

// timelineBar is one run's bar geometry (AC1): percentages of the shared
// window, from the run's own journal rows. A run whose rows name no span
// yet draws no bar.
function timelineBar(r, evs, win, now) {
  const { start, end } = timelineStartEnd(r, evs, now);
  if (!start) return null;
  const left = timelinePct(start, win);
  return { left, width: Math.max(1.5, timelinePct(end, win) - left) };
}

// timelineMarks turns the run's halts and the decisions that lifted them
// into marks on the bar (AC2), each at its own journal instant and wearing
// the page's own plain-language reading — never a reason code (the C2 rule).
function timelineMarks(evs, win) {
  const marks = [];
  for (const ev of evs) {
    if (!TIMELINE_MARK_KINDS.includes(ev.kind)) continue;
    const word = ev.kind === "run_resumed"
      ? TIMELINE_RESUME_WORD
      : (HALT_READINGS[(ev.payload || {}).reason] || HALT_FALLBACK_READING);
    const mark = el("span", "timeline-mark" +
      (ev.kind === "run_resumed" ? " decision" : ""));
    mark.style.left = timelinePct(Date.parse(ev.ts), win) + "%";
    mark.title = word;
    mark.setAttribute("aria-label", word);
    marks.push(mark);
  }
  return marks;
}

// timelineLane is the artboard's lane: the run's label column beside its
// track on the shared axis, the bar wearing the board's own plain-language
// state reading, and the halt and decision marks on it (AC2). The whole lane
// is the pick: it opens CDT-698-C4's board drawer with no view change (AC3).
function timelineLane(r, evs, win, now) {
  const lane = el("button", "timeline-lane");
  lane.type = "button";
  lane.dataset.run = r.run_id;
  lane.setAttribute("aria-controls", "board-drawer");
  if (r.run_id === boardPick) lane.dataset.selected = "true";

  const run = el("span", "timeline-run");
  run.appendChild(el("span", "timeline-ticket", inboxTitle(r)));
  run.appendChild(el("span", "timeline-host mono",
    factLine([r.host || BOARD_NO_HOST, r.workflow || BOARD_NO_WORKFLOW])));
  lane.appendChild(run);

  const track = el("span", "timeline-track");
  const bar = timelineBar(r, evs, win, now);
  if (!bar) {
    const known = timelineEvts.get(r.run_id);
    track.appendChild(el("span", "timeline-quiet",
      known === undefined ? TIMELINE_READING
        : known === null ? TIMELINE_UNREADABLE : TIMELINE_NOT_STARTED));
  } else {
    const strip = el("span", "timeline-strip");
    conf(strip, 'data-conf="timeline-bar"');
    strip.dataset.state = runStateKey(r);
    strip.style.left = bar.left + "%";
    strip.style.width = bar.width + "%";
    const barSpan = el("span", "timeline-bar", boardStateText(r));
    strip.appendChild(barSpan);
    track.appendChild(strip);
    for (const mark of timelineMarks(evs, win)) track.appendChild(mark);
  }
  lane.appendChild(track);
  return lane;
}

// renderTimeline draws the artboard's lanes under the axis (AC1): one shared
// window computed once over every run the board serves, so all the bars and
// their marks sit on the same axis.
function renderTimeline(rows) {
  const lanes = $("timeline-lanes");
  lanes.replaceChildren();
  const none = $("timeline-none");
  none.textContent = BOARD_EMPTY;
  none.hidden = rows.length > 0;
  renderTimelinePane(rows);
  if (!rows.length) return;
  $("timeline-count").textContent = rows.length === 1
    ? "One run over time"
    : `${rows.length} runs over time`;

  const now = Date.now();
  const reading = rows.map((r) => ({ r, evs: timelineEvts.get(r.run_id) || [] }));
  const win = timelineWindow(reading.map((x) => timelineStartEnd(x.r, x.evs, now)), now);
  const axis = $("timeline-axis");
  axis.replaceChildren();
  axis.appendChild(el("span", "timeline-axis-run", "Run"));
  const ticks = el("span", "timeline-ticks");
  for (let i = 1; i <= TIMELINE_TICKS; i++) {
    const at = win.start + ((win.end - win.start) * i) / (TIMELINE_TICKS + 1);
    const tick = el("span", "timeline-tick",
      timelineMoment(at, win.end - win.start > 86400000));
    tick.style.left = (i / (TIMELINE_TICKS + 1)) * 100 + "%";
    ticks.appendChild(tick);
  }
  axis.appendChild(ticks);
  for (const lane of reading) {
    lanes.appendChild(timelineLane(lane.r, lane.evs, win, now));
  }
}

// timelinePick is the run the artboard's pane answers — the view's own
// choice, beside consolePick and boardPick (CDT-715-C4 r8).
let timelinePick = "";

// timelinePaneRun is the pane's default: the board's urgency head, the same
// head the console pane falls back to (the C3 r6 rule). A pick the journal
// no longer serves releases the pane to the head again.
function timelinePaneRun(rows) {
  if (rows.some((r) => r.run_id === timelinePick)) return timelinePick;
  const ordered = boardRows(rows);
  return ordered.length ? ordered[0].run_id : "";
}

// renderTimelinePane fills the artboard's bottom section (Timeline.html:81-98):
// the picked run's title, state reading, and gated verbs; the run's own halt
// and decision journal rows as steps — the same timelineEvts rows the lane
// marks ride; and the board's next up beside it. The pane's geometry is the
// artboard's; every word inside is the journal's.
function renderTimelinePane(rows) {
  const head = $("timeline-pane-head");
  const steps = $("timeline-steps");
  head.replaceChildren();
  steps.replaceChildren();
  timelinePick = timelinePaneRun(rows);
  const r = rows.find((x) => x.run_id === timelinePick);
  if (!r) {
    head.appendChild(el("h3", "timeline-pane-title", BOARD_EMPTY));
    renderTimelineNext(rows, null);
    return;
  }
  const line = el("div", "timeline-pane-line");
  line.appendChild(el("h3", "timeline-pane-title", inboxTitle(r)));
  line.appendChild(el("span", "timeline-pane-state", boardStateText(r)));
  const verbs = el("span", "timeline-pane-verbs");
  for (const a of allowedActionsFor(r)) {
    const c = CHOICES.find((x) => x.verb === a.verb);
    const btn = el("button", "timeline-pane-act", c ? c.label : a.verb);
    btn.type = "button";
    btn.dataset.verb = a.verb;
    btn.dataset.run = r.run_id;
    if (a.verb === "resume") btn.classList.add("primary");
    if (a.verb === "stop") btn.classList.add("danger");
    verbs.appendChild(btn);
  }
  line.appendChild(verbs);
  head.appendChild(line);

  const evs = timelineEvts.get(r.run_id) || [];
  const marks = evs.filter((ev) => TIMELINE_MARK_KINDS.includes(ev.kind));
  if (!marks.length) {
    steps.appendChild(el("li", "timeline-step",
      "The journal carries no halt on this run."));
  }
  for (const ev of marks) {
    const li = el("li", "timeline-step");
    const bar = el("span", "timeline-step-bar");
    bar.dataset.kind = ev.kind === "run_resumed" ? "decision" : "halt";
    li.appendChild(bar);
    li.appendChild(el("span", "timeline-step-word", ev.kind === "run_resumed"
      ? TIMELINE_RESUME_WORD
      : (HALT_READINGS[(ev.payload || {}).reason] || HALT_FALLBACK_READING)));
    steps.appendChild(li);
  }
  renderTimelineNext(rows, r);
}

// renderTimelineNext words the "Next up" card: the board's next run that
// waits in the queue, or the calm reading when nothing does — real data,
// never a placeholder.
function renderTimelineNext(rows, picked) {
  const queued = boardRows(rows).find((r) => r.run_id !== (picked && picked.run_id)
    && ["new", "claimed", "waiting"].includes(runStateKey(r)));
  $("timeline-next-title").textContent = queued
    ? inboxTitle(queued)
    : "Nothing waits in the queue.";
  $("timeline-next-note").textContent = queued
    ? `${STATE_WORDS[runStateKey(queued)] || "Queued"} · ${queued.host || BOARD_NO_HOST}`
    : "Route work to start the next run.";
}

// refreshTimeline fetches the journal rows the timeline draws: one fetch per
// run, the same /v1 verb the run detail reads — the bars and the marks come
// from the journal's own instants, never a page-side copy (AC2). The rows
// land while the timeline is the view, so no other view does this work.
async function refreshTimeline() {
  if (document.body.dataset.view !== "timeline") return;
  const ids = runs.map((r) => r.run_id);
  const docs = await Promise.all(ids.map((id) =>
    getJSON(`/v1/runs/${encodeURIComponent(id)}/events`).catch(() => null)));
  const fetched = new Map();
  docs.forEach((doc, i) => {
    fetched.set(ids[i], doc && Array.isArray(doc.events) ? doc.events : null);
  });
  timelineEvts = fetched;
  renderTimeline(runs);
}

// The board drawer is one element that answers the pick in the view the pick
// came from, so each view gives it a slot and the drawer docks into it. The
// slot is display: contents, which keeps the drawer in the layout of the view
// it rides (CDT-698-C5 AC2, CDT-698-C6 AC3).
function dockBoardDrawer() {
  const view = document.body.dataset.view;
  const slot = view === "timeline" ? $("timeline-drawer-slot")
    : view === "kanban" ? $("kanban-drawer-slot")
    : view === "chat" ? $("chat-drawer-slot")
    : $("board-drawer-slot");
  const drawer = $("board-drawer");
  if (slot && drawer.parentElement !== slot) slot.appendChild(drawer);
}

// --- The console panels (CDT-697 AC1) --------------------------------
// Halts, Queue, and Checks left the home view and ride the console. The
// readings are the API's own rows, unchanged.

function haltLine(h) {
  return `${h.run_id}: ${h.reason} — ${h.detail || ""} retry ${h.retry_remaining}/${h.retry_budget}` +
    (h.notified ? " (paged)" : " (not paged)");
}

function slotLine(s) {
  return `${s.run_id} · ${s.runner} · ${s.state}` +
    (s.model ? ` · ${s.model}` : "") +
    (s.model_cap ? ` · cap ${s.model_cap}` : "");
}

function checkLine(c) {
  const bits = [c.state];
  if (c.stalled) bits.push("STALLED");
  if (c.no_progress) bits.push("NO_PROGRESS");
  // The progress time is the session's own signal, beside the heartbeat's.
  // A runner with no output capture has none, and the line says so (CDT-671).
  bits.push(c.last_progress_ts ? `progress ${c.last_progress_ts}` : "no progress time");
  if (c.pending_effects && c.pending_effects.length) {
    bits.push(`pending: ${c.pending_effects.join(", ")}`);
  }
  bits.push(`${c.repairs} repairs`);
  return `${c.run_id}: ${bits.join(" · ")}`;
}

function renderList(list, rows, line) {
  list.replaceChildren();
  if (!rows.length) item(list, "— none —");
  for (const row of rows) item(list, line(row));
}

function runLabel(r) {
  return `#${r.attempt || 1} ${r.run_id} — ${r.state || "new"}`;
}

function syncRunPickers(rows) {
  for (const [id, label] of [["chat-run", chatPickerLabel], ["graph-run", runLabel]]) {
    const picker = $(id);
    const current = picker.value;
    picker.replaceChildren();
    if (!rows.length) {
      picker.appendChild(el("option", "", "no runs"));
      continue;
    }
    for (const r of rows) {
      const opt = document.createElement("option");
      opt.value = r.run_id;
      opt.textContent = label(r);
      picker.appendChild(opt);
    }
    if ([...picker.options].some((o) => o.value === current)) picker.value = current;
  }
}

// --- The Console view (CDT-715-C3) -----------------------------------
// The Console is Console.html's two panes (artboard 02): the run rows in the
// artboard's six columns on the left, and the picked run's head, its journal
// window, and its session tail on the right. Every value is the journal's
// own — GET /v1/runs, GET /v1/runs/{run}/events, and
// GET /v1/runs/{run}/output — and none of the artboard's static copy lands
// on the page. The pane renders only while the console is the view.

// CONSOLE_JOURNAL_ROWS is the artboard's journal window (Console.html shows
// six rows); CONSOLE_TAIL_LINES bounds the session tail the pane quotes.
const CONSOLE_JOURNAL_ROWS = 6;
const CONSOLE_TAIL_LINES = 6;
const CONSOLE_NO_RUN = "no run in the journal";
const CONSOLE_NO_JOURNAL = "— the journal holds no rows —";
const CONSOLE_TAIL_HEAD = "── session tail";

// consolePick is the run the Console's right pane answers. It is the view's
// own choice, beside the run page's selectedRun and the board's boardPick.
let consolePick = "";

// CONSOLE_GROUP_LABEL is the one toggle's words and CONSOLE_GROUP_KEY is where
// this viewer's choice is saved. Ruling R4 (CDT-753-C6): the list is the
// artboard's flat rows by default and the per-ticket grouping is the toggle's
// ON state (SPEC-045 AC5 as amended).
const CONSOLE_GROUP_LABEL = "Group by ticket";
const CONSOLE_GROUP_KEY = "chief.consoleGroup";

// storedConsoleGroup reads this viewer's grouping. It is off by default:
// storage that refuses, holds nothing, or holds any other word answers off,
// the way the theme key's reader does (CDT-698-C1).
function storedConsoleGroup() {
  try {
    return localStorage.getItem(CONSOLE_GROUP_KEY) === "on";
  } catch (err) {
    return false;
  }
}

function rememberConsoleGroup(on) {
  try {
    localStorage.setItem(CONSOLE_GROUP_KEY, on ? "on" : "off");
  } catch (err) {
    // Storage refused: the toggle still answers this page's lifetime.
  }
}

let consoleGroup = storedConsoleGroup();

// CONSOLE_DETAILS_LABEL words the view's SECOND toggle row and
// CONSOLE_DETAILS_KEY is where this viewer's choice is saved. Ruling 3e92aabf
// (CDT-753-C6 wave 6f): the v1 Halts/Queue/Checks panels and the lifecycle
// graph stay shipped and move behind this one disclosure, collapsed by default,
// so the console measures the artboard's 820 px box (the R2/R4 toggle pattern).
const CONSOLE_DETAILS_LABEL = "Details";
const CONSOLE_DETAILS_KEY = "chief.consoleDetails";

// storedConsoleDetails reads this viewer's disclosure. It is collapsed by
// default: storage that refuses, holds nothing, or holds any other word answers
// collapsed, the way the grouping key's reader does.
function storedConsoleDetails() {
  try {
    return localStorage.getItem(CONSOLE_DETAILS_KEY) === "on";
  } catch (err) {
    return false;
  }
}

function rememberConsoleDetails(on) {
  try {
    localStorage.setItem(CONSOLE_DETAILS_KEY, on ? "on" : "off");
  } catch (err) {
    // Storage refused: the toggle still answers this page's lifetime.
  }
}

let consoleDetails = storedConsoleDetails();

// renderConsoleDetailsToggles draws the disclosure row's one chip and applies
// this viewer's state to the panels and the graph. The row is the view's own
// chrome: it reads no endpoint, opens no view, and hides no run.
function renderConsoleDetailsToggles() {
  const row = $("console-details-toggles");
  row.replaceChildren();
  const chip = el("button", "console-toggle", CONSOLE_DETAILS_LABEL);
  chip.type = "button";
  conf(chip, 'data-conf="console-toggle"');
  chip.setAttribute("aria-pressed", consoleDetails ? "true" : "false");
  chip.setAttribute("aria-expanded", consoleDetails ? "true" : "false");
  chip.setAttribute("aria-controls", "console-details-body");
  row.appendChild(chip);
  $("console-details-body").hidden = !consoleDetails;
}

// consolePickRun is the view's default: the board's urgency head — the
// STATE_ORDER rank with the run id as its tie-break (CDT-753-C6 H2). The pane
// answers the run the row list puts first, so the highlight and the pane always
// name the same run: a finished run sits at the tail of the board and a run that
// needs you sits at its head. An empty journal answers "" and the pane prints
// CONSOLE_NO_RUN.
function consolePickRun(rows) {
  const ordered = boardRows(rows);
  return ordered.length ? ordered[0].run_id : "";
}

// renderConsoleBar fills the artboard's status cluster from the state the
// page already holds: the connection, the build identity loadVersion read,
// the runs that wait on the operator, and the journal's size.
function renderConsoleBar(rows) {
  const build = $("build-version").textContent;
  const waiting = rows.filter((r) => {
    const k = runStateKey(r);
    return k === "halted" || k === "stalled";
  }).length;
  const status = $("console-status");
  status.replaceChildren();
  for (const [state, text] of [
    [$("conn").dataset.state === "live" ? "ok" : "down", $("conn-text").textContent],
    [build ? "ok" : "down", build || "chiefd identity unread"],
    [waiting ? "warn" : "ok", `${waiting} halted`],
    ["quiet", `${rows.length} runs`],
  ]) {
    const entry = el("span", "console-status-item");
    const dot = el("span", "console-dot");
    dot.dataset.state = state;
    dot.setAttribute("aria-hidden", "true");
    entry.appendChild(dot);
    entry.appendChild(document.createTextNode(text));
    status.appendChild(entry);
  }
}

// consolePickedHead is the artboard's picked row: the run id (the pane's
// title), the state reading, the verbs the run's own gate allows, and the
// facts the row's columns do not carry. The title span is created here — it
// exists only while the console is the view, so no other screen's selected
// run pairing moves.
function consolePickedHead(r) {
  const head = $("console-picked-head");
  head.replaceChildren();
  const title = el("span", "console-picked-title", r ? r.run_id : CONSOLE_NO_RUN);
  conf(title, 'data-conf="selected-run"');
  head.appendChild(title);
  if (!r) return;
  const state = el("span", "console-picked-state", boardStateText(r));
  state.dataset.state = runStateKey(r);
  // The head prints the reading on one line beside the title, so the words the
  // box clips away stay readable (the journal note's rule).
  state.title = boardStateText(r);
  head.appendChild(state);
  const verbs = el("span", "console-picked-verbs");
  for (const a of allowedActionsFor(r)) {
    const c = CHOICES.find((x) => x.verb === a.verb);
    const btn = el("button", "console-key", c ? c.label : a.verb);
    btn.type = "button";
    btn.dataset.verb = a.verb;
    btn.dataset.run = r.run_id;
    verbs.appendChild(btn);
  }
  head.appendChild(verbs);
  head.appendChild(el("span", "console-picked-facts", factLine(
    [r.host, r.model, r.phase, fmtAge(progressTS.get(r.run_id) || "")])));
}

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

// consolePayloadNote is the payload as a quiet note, clipped like the run
// page's journal rows: the row's own bytes, never a paraphrase.
function consolePayloadNote(payload) {
  const raw = JSON.stringify(payload);
  if (!raw || raw === "null" || raw === "{}") return "";
  return raw.length > 120 ? `${raw.slice(0, 120)}…` : raw;
}

function consoleJournalRow(ev) {
  const li = el("li");
  conf(li, 'data-conf="journal-row"');
  li.appendChild(el("span", "journal-seq", String(ev.seq)));
  li.appendChild(el("span", "journal-ts", journalClock(ev.ts)));
  li.appendChild(el("span", "journal-kind", ev.kind));
  const note = el("span", "journal-note", consolePayloadNote(ev.payload));
  // The row prints one line, so the payload it folds away stays readable:
  // the note carries the row's own bytes.
  const raw = JSON.stringify(ev.payload);
  if (raw && raw !== "null" && raw !== "{}") note.title = raw;
  li.appendChild(note);
  return li;
}

function renderConsoleJournal(events) {
  const list = $("console-journal");
  list.replaceChildren();
  const shown = events.slice(-CONSOLE_JOURNAL_ROWS);
  if (!shown.length) {
    item(list, CONSOLE_NO_JOURNAL);
    return;
  }
  for (const ev of shown) list.appendChild(consoleJournalRow(ev));
}

async function loadConsoleJournal(runID) {
  try {
    const doc = await getJSON(`/v1/runs/${encodeURIComponent(runID)}/events`);
    renderConsoleJournal(doc.events || []);
  } catch (err) {
    const list = $("console-journal");
    list.replaceChildren();
    item(list, `the journal rows are unreadable: ${err.message}`);
  }
}

// loadConsoleTail quotes the transcript tail the API bounds (lines and
// bytes); an absent transcript answers with the API's own reason.
async function loadConsoleTail(runID) {
  const node = $("console-tail");
  try {
    const tail = await getJSON(
      `/v1/runs/${encodeURIComponent(runID)}/output?lines=${CONSOLE_TAIL_LINES}`);
    const lines = tail.lines || [];
    $("console-tail-head").textContent = tail.host
      ? `${CONSOLE_TAIL_HEAD} · ${tail.host}` : CONSOLE_TAIL_HEAD;
    node.textContent = lines.length
      ? lines.slice(-CONSOLE_TAIL_LINES).join("\n")
      : tail.reason || "— the tail is empty —";
  } catch (err) {
    node.textContent = `the output tail is unreadable: ${err.message}`;
  }
}

// renderConsoleToggles draws the R4 toggle row: the one chip, pressed when this
// viewer groups the list by ticket. The row is the view's own chrome: it reads
// no endpoint, opens nothing, and leaves no run off the list.
function renderConsoleToggles() {
  const row = $("console-toggles");
  row.replaceChildren();
  const chip = el("button", "console-toggle", CONSOLE_GROUP_LABEL);
  chip.type = "button";
  conf(chip, 'data-conf="console-toggle"');
  chip.setAttribute("aria-pressed", consoleGroup ? "true" : "false");
  row.appendChild(chip);
}

// renderConsole paints the view: its run rows, the bar, the picked run, and
// the pane's two journal reads. A pick the journal no longer serves falls back
// to the view's own default.
function renderConsole() {
  // The artboard's six-column rows are this view's own pane: they land here
  // and nowhere else, so no other view carries them (CDT-715-C3 r6, C5).
  renderConsoleToggles();
  renderConsoleDetailsToggles();
  renderGroups(runs);
  renderConsoleBar(runs);
  if (!runs.some((r) => r.run_id === consolePick)) consolePick = consolePickRun(runs);
  // The picked run wears the artboard's row surface: the cards render on the
  // board's pass, so the view marks them when it settles its own pick.
  markSelected();
  const r = runs.find((x) => x.run_id === consolePick) || null;
  consolePickedHead(r);
  if (!r) {
    renderConsoleJournal([]);
    $("console-tail-head").textContent = CONSOLE_TAIL_HEAD;
    $("console-tail").textContent = "";
    return;
  }
  loadConsoleJournal(r.run_id);
  loadConsoleTail(r.run_id);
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

function markSelected() {
  for (const card of $("ticket-groups").querySelectorAll(".run-card")) {
    if (card.dataset.run === selectedRun || card.dataset.run === consolePick) {
      card.dataset.selected = "true";
    } else {
      delete card.dataset.selected;
    }
  }
}

async function openDetail(runID) {
  // One stream per run: a browser reconnect carries the byte offset of the
  // transcript that stream read, so the previous run's feed closes before the
  // new run's opens (SPEC-047 ruling 1).
  if (outputES) {
    outputES.close();
    outputES = null;
  }
  streamedLines = 0;
  selectedRun = runID;
  detailRun = null;
  lastTail = null;
  $("detail").hidden = false;
  showView("detail");
  $("detail-crumb").textContent = runID;
  $("detail-run").textContent = runID;
  $("detail-badge").textContent = "—";
  $("detail-badge").dataset.state = "unknown";
  $("detail-meta").textContent = "";
  hideRefusal();
  gateActions(null);
  $("detail-premise").textContent = "reading…";
  $("detail-fields").replaceChildren();
  $("detail-facts").replaceChildren();
  $("detail-events").replaceChildren();
  $("detail-output").textContent = "";
  $("output-meta").textContent = "";
  $("output-silent").textContent = "";
  markSelected();
  window.scrollTo(0, 0);
  await refreshSelected();
  await loadEvents(runID);
  await pollOutput(runID);
  openOutputStream(runID);
  // The pane's tail poll is the fallback: it runs while the journal stream is
  // down, and the stream's own frames feed the pane while it is up (M10).
  if (!journalStreamUp) armOutputPoll();
}

function closeDetail() {
  selectedRun = "";
  detailRun = null;
  lastTail = null;
  stopOutputPoll();
  if (outputES) {
    outputES.close();
    outputES = null;
  }
  streamedLines = 0;
  $("detail").hidden = true;
  showView("triage");
  markSelected();
}

// refreshSelected re-reads the selected run on the board's cadence so the
// pane, its colors, and its buttons follow the journal.
async function refreshSelected() {
  if (!$("detail").hidden && selectedRun) {
    try {
      renderDetail(await getJSON(`/v1/runs/${encodeURIComponent(selectedRun)}`));
    } catch (err) {
      showRefusal(`The run detail is unreadable: ${err.message}`);
    }
  }
}

function renderDetail(d) {
  detailRun = d;
  if (d.run_id) selectedRun = d.run_id;
  $("detail-run").textContent = d.run_id || "—";
  const badge = $("detail-badge");
  badge.textContent = badgeText(d);
  badge.dataset.state = runStateKey(d);
  $("detail-meta").textContent = factLine(
    [`attempt ${d.attempt || 1}`, d.host, d.workflow]);
  $("output-silent").textContent = isStalled(d)
    ? "stalled — the session waits on the operator" : "";
  $("detail-premise").textContent = d.premise || "the journal names no premise for this run.";

  const fields = $("detail-fields");
  fields.replaceChildren();
  pair(fields, "Attempt", d.attempt ? `#${d.attempt}` : "");
  pair(fields, "State", d.state);
  pair(fields, "Phase", d.phase);
  pair(fields, "Ticket", d.ticket);
  pair(fields, "Host", d.host);
  pair(fields, "Model", d.model);
  pair(fields, "Resume route", d.resume_supported ? "the host has a resume route" : "no resume route");
  pair(fields, "Workflow", d.workflow);
  pair(fields, "Halt", d.halt ? `${d.halt.reason} — retry ${d.halt.retry_remaining}/${d.halt.retry_budget}` : "");
  pair(fields, "Node", d.owner);
  pair(fields, "Queue", queueFact(d));
  pair(fields, "Runner", d.runner_type);
  // The budget caps in effect (SPEC-046 M9). The composed command the run
  // carries is its premise, printed under its own heading above.
  pair(fields, "Wallclock cap", d.wallclock_cap_s ? `${d.wallclock_cap_s} s` : "");
  pair(fields, "Iteration cap", d.iteration_cap_s ? `${d.iteration_cap_s} stints` : "");
  renderFacts(d);
  gateActions(d);
}

// renderFacts draws the four facts the detail page leads with (CDT-674
// AC2, CDT-697 AC3): host, model, workflow, and the session's last output
// time — the CDT-671 progress reading, never a client-side guess. The
// artboard wears them as four cards (RunDetail.html:41-44), so the
// conformance marker rides each card, not the strip (CDT-715-C5 r7).
function renderFacts(d) {
  const facts = $("detail-facts");
  facts.replaceChildren();
  const cards = [
    pair(facts, "Host", d.host),
    pair(facts, "Model", d.model),
    pair(facts, "Workflow", d.workflow),
    pair(facts, "Last output", fmtAge(progressTS.get(d.run_id) || "")),
  ];
  for (const card of cards) conf(card, 'data-conf="fact-card"');
}

// DETAIL_JOURNAL_ROWS is the artboard's journal window (RunDetail.html shows
// five rows), beside the Console's window (CONSOLE_JOURNAL_ROWS).
const DETAIL_JOURNAL_ROWS = 5;

// renderEvents draws the journal timeline per the RunDetail artboard: a
// dot, the time, the row's kind, and the payload as a quiet note. The pane
// quotes the window the artboard shows — the newest rows — and the journal
// itself stays whole behind it.
function renderEvents(events) {
  const list = $("detail-events");
  list.replaceChildren();
  const shown = events.slice(-DETAIL_JOURNAL_ROWS);
  if (!shown.length) item(list, "— the journal holds no rows —");
  for (const ev of shown) {
    const li = el("li");
    conf(li, 'data-conf="journal-row"');
    li.appendChild(el("span", "dot"));
    li.appendChild(el("span", "ts", journalClock(ev.ts)));
    const body = el("span", "journal-body");
    body.appendChild(el("strong", "kind", `${ev.kind}`));
    body.appendChild(el("span", "note", ` · ${ev.seq}`));
    const raw = JSON.stringify(ev.payload);
    if (raw && raw !== "null") {
      const note = el("span", "note", " · " +
        (raw.length > 300 ? raw.slice(0, 300) + "…" : raw));
      // The row prints one line, so the clipped tail carries its own bytes.
      note.title = raw;
      body.appendChild(note);
    }
    li.appendChild(body);
    list.appendChild(li);
  }
}

async function loadEvents(runID) {
  try {
    const doc = await getJSON(`/v1/runs/${encodeURIComponent(runID)}/events`);
    renderEvents(doc.events || []);
  } catch (err) {
    renderEvents([]);
    item($("detail-events"), `the journal rows are unreadable: ${err.message}`);
  }
}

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
    $("detail-output").textContent = `the output tail is unreadable: ${err.message}`;
    $("output-meta").textContent = "";
  }
}

// renderOutput draws the tail in the mode the Raw toggle names. Readable
// mode decodes each transcript record per host (CDT-674 AC4); raw mode
// shows the bytes the host wrote, one record per line.
function renderOutput(tail) {
  const out = $("detail-output");
  const lines = tail.lines || [];
  out.replaceChildren();
  if (outputRaw) {
    out.textContent = lines.join("\n") || tail.reason || "— the tail is empty —";
  } else if (!lines.length) {
    out.textContent = tail.reason || "— the tail is empty —";
  } else {
    for (const line of lines) {
      for (const part of decodeTranscript(line, tail.host)) {
        out.appendChild(el("div", "line " + part.cls, part.text));
      }
    }
  }
  $("output-meta").textContent = tail.source
    ? `${tail.host}: ${lines.length} lines${tail.truncated ? " (bounded)" : ""}`
    : tail.reason || "";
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
  outputES.onmessage = (ev) => appendStreamedLine(ev.data, runID);
  outputES.addEventListener("session", () => {
    streamedLines = 0;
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
  if (streamedLines === 0) out.replaceChildren();
  if (outputRaw) {
    out.appendChild(el("div", "line", line));
  } else {
    for (const part of decodeTranscript(line, lastTail ? lastTail.host : "")) {
      out.appendChild(el("div", "line " + part.cls, part.text));
    }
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
    text: `→ ${status} · ${clip(firstLine(content), 160)}`,
  };
}

function decodeTranscript(line, host) {
  const text = line.trim();
  if (!text) return [];
  if (text[0] !== "{") return [{ cls: "out-text", text }];
  let rec;
  try {
    rec = JSON.parse(text);
  } catch (err) {
    return [{ cls: "out-text", text: clip(text, 240) }];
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
// Stop, Resume, Retry ride POST /v1/runs/{run}/<verb>. A button is hidden
// for a state that cannot take the action and disabled only while the
// state is unsettled (no detail read yet). A host with no resume route in
// the capability matrix shows no Resume button at all — Retry only. The
// detail header's buttons and the decision pane's cards ride this one
// table; a stalled run is gated as halted (CDT-697 AC5).
const ACTIONS = [
  // Stop is valid from the parked halt too (SPEC-044 CDT-731 AC7): a run in
  // halted:workflow_halt waits on the operator, so the operator may close it.
  // The parked-only branch checks the halt reason — the stop of a run in any
  // other named halt stays refused (SPEC-045 M4).
  { id: "action-stop", verb: "stop", from: ["running", "claimed"], parkedHaltToo: true, body: {} },
  // Resume is not valid from the parked halt (SPEC-044 CDT-731 AC7): the
  // workflow_halt budget stays 0, so the Chief's resume gate always refuses
  // it there — the recovery path is the correction's resume (AC3), the
  // steer box beside the decision cards.
  { id: "action-resume", verb: "resume", from: ["halted"], needsResumeRoute: true, exceptParkedHalt: true, body: {} },
  { id: "action-retry", verb: "retry", from: ["failed", "halted"], body: {} },
];

function gateActions(detail) {
  const state = detail ? gateState(detail) : "";
  for (const action of ACTIONS) {
    const btn = $(action.id);
    if (!state) {
      btn.hidden = false;
      btn.disabled = true;
      btn.title = "the run's state is not settled yet";
      continue;
    }
    const parked = state === "halted" && !!detail.halt
      && detail.halt.reason === WORKFLOW_HALT;
    let allowed = action.from.includes(state) || (action.parkedHaltToo && parked);
    if (allowed && action.exceptParkedHalt && parked) {
      allowed = false;
    }
    if (allowed && action.needsResumeRoute && detail.resume_supported !== true) {
      allowed = false;
    }
    btn.hidden = !allowed;
    btn.disabled = false;
    btn.title = allowed ? "" : `${action.verb} is not valid from ${state}`;
  }
}

// gateState names the state the action table reads for a run: the stalled
// fold applies — a run that waits on the operator is gated as halted, the
// states that carry resume and retry (CDT-697 AC5).
function gateState(r) {
  return isStalled(r) ? "halted" : stateKey(r.state);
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
    showRefusal(`Refused (${res.status}): ${res.data.error || "the Chief gave no reason"}`);
    return;
  }
  if (action.verb === "retry") {
    say("chief", `Retried ${runID}: run ${res.data.run_id} started.`);
    await refreshBoard();
    await openDetail(res.data.run_id);
    return;
  }
  const done = action.verb === "stop"
    ? `Stopped ${runID}: the run is halted:${res.data.halted || "operator_halt"}.`
    : `Resumed ${runID} in place.`;
  say("chief", done);
  await refreshBoard();
  await refreshSelected();
}

for (const action of ACTIONS) {
  $(action.id).addEventListener("click", () => runAction(action));
}

// --- The route form ---------------------------------------------------
// The route is one of the C9 verbs, not a new integration: a route is POST
// /v1/route, and the Chief's answers are the API's own responses. The route
// form rides its own view; a run a correction reaches reports into the chat
// thread (CDT-698-C7).

const TICKET_KIND = "ticket";
const EPIC_KIND = "epic";

// The autopilot vocabulary is the plugin's own (skills/autopilot/parse-flags.sh);
// the Chief validates the token through that parser, so the form's select is a
// picker over the same six tokens, never a second parser. The Advanced
// section's fields are free text for the same reason: the Chief's seams are
// the gate, so the page carries the vocabularies as hints only.

// ADVANCED_INPUTS names the Advanced section's controls in the SPEC-046 M1
// order: the input id, the JSON name it posts, and whether its value composes
// into the command line. The two caps do not (SPEC-046 M5) — they ride the
// run's runner environment, so the preview never shows them.
const ADVANCED_INPUTS = [
  ["route-tier", "tier", true],
  ["route-council-tier", "council_tier", true],
  ["route-max-loc", "max_loc", true],
  ["route-concurrency", "concurrency", true],
  ["route-advisor", "with_advisor", true],
  ["route-wallclock-cap", "wallclock_cap", false],
  ["route-iteration-cap", "iteration_cap", false],
];

// advancedValue reads one control's text. Empty is empty: the Chief composes
// nothing for it and refuses only an illegal value (SPEC-046 AC2).
function advancedValue(id) {
  return $(id).value.trim();
}

// advancedOptions are the seven SPEC-046 M1 fields the route body carries. An
// empty field posts an empty string; the Chief treats it as absent.
function advancedOptions() {
  const opts = {};
  for (const [id, name] of ADVANCED_INPUTS) opts[name] = advancedValue(id);
  return opts;
}

// advancedFlags previews the command-line options in the SPEC-046 M2 pinned
// order: --tier, --council-tier, --max-loc, --concurrency N (the plugin's
// two-token form), then --with-advisor[=<model>]. Only a filled field
// composes. The autopilot token is appended last by composedCommands.
function advancedFlags() {
  const parts = [];
  const tier = advancedValue("route-tier");
  if (tier) parts.push(`--tier=${tier}`);
  const councilTier = advancedValue("route-council-tier");
  if (councilTier) parts.push(`--council-tier=${councilTier}`);
  const maxLoc = advancedValue("route-max-loc");
  if (maxLoc) parts.push(`--max-loc=${maxLoc}`);
  const concurrency = advancedValue("route-concurrency");
  if (concurrency) parts.push(`--concurrency ${concurrency}`);
  const advisor = advancedValue("route-advisor");
  if (advisor) parts.push(advisor === "true" ? "--with-advisor" : `--with-advisor=${advisor}`);
  return parts;
}

// composedCommands previews the command a ticket route composes. The
// authoritative command is the route response's `command` field, which the
// route result prints. The page cannot read a ticket record's kind, so the
// preview names both surfaces the ticket route can ride: the Chief runs
// /epic when the routed id names an epic.
// COPY-ACCEPTED: divergence-expected (this preview only).
function composedCommands() {
  const id = $("route-ticket").value.trim();
  if (!id) return null;
  const token = $("route-autopilot").value;
  const flag = token === "bare" ? "--autopilot" : `--autopilot=${token}`;
  const advanced = advancedFlags();
  if (advanced.length) {
    // SPEC-046 M4: an epic id applies none of these options, so the preview
    // names no /epic command — the Chief refuses that route by name.
    return { ticket: `/orchestrate ${id} ${advanced.join(" ")} ${flag}`, epic: "" };
  }
  return {
    ticket: `/orchestrate ${id} ${flag}`,
    epic: `/epic ${id} ${flag}`,
  };
}

function syncRouteForm() {
  const kind = $("route-kind").value;
  const ticket = kind === TICKET_KIND;
  $("ticket-box").hidden = !ticket;
  $("route-advanced").hidden = !ticket;
  $("work-box").hidden = ticket;
  $("children-box").hidden = kind !== EPIC_KIND;
  $("route-ticket").required = ticket;
  $("route-title").required = !ticket;
  $("route-text").required = !ticket;
  const preview = $("command-preview");
  const composed = ticket ? composedCommands() : null;
  preview.hidden = !composed;
  preview.textContent = composedPreview(composed);
}

// composedPreview words the two cases: a run-options-free route can ride
// either surface, and a route that carries them rides /orchestrate alone.
function composedPreview(composed) {
  if (!composed) return "";
  const capsNote = " The caps are not in it: they ride the run's environment.";
  if (!composed.epic) {
    return `Preview (approximate): ${composed.ticket}.` + capsNote +
      " The route reply names the command the run runs." +
      " An epic id applies none of these options: the Chief refuses the route.";
  }
  return `Preview (approximate): ${composed.ticket} — ${composed.epic} when the ` +
    "id names an epic. The route reply names the command the run runs.";
}

$("route-kind").addEventListener("change", syncRouteForm);
$("route-ticket").addEventListener("input", syncRouteForm);
$("route-autopilot").addEventListener("change", syncRouteForm);
for (const [id, , previews] of ADVANCED_INPUTS) {
  if (previews) $(id).addEventListener("input", syncRouteForm);
}

// showModelDefault reads the Model map's default for the agent the form
// names, so the operator sees the model before routing (SPEC-045 AC4).
async function showModelDefault() {
  const agent = $("route-agent").value.trim();
  try {
    const m = await getJSON(`/v1/model?agent=${encodeURIComponent(agent)}`);
    $("model-preview").textContent =
      `Model map default for ${agent || "the Tier default"}: ${m.model || "tier default"} (${m.source}).`;
  } catch (err) {
    $("model-preview").textContent = `The Model map is unreadable: ${err.message}`;
  }
}

$("route-agent").addEventListener("change", showModelDefault);

$("route-form").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const kind = $("route-kind").value;
  const body = { kind, host: $("route-host").value };
  if (kind === TICKET_KIND) {
    body.ticket_id = $("route-ticket").value.trim();
    body.autopilot = $("route-autopilot").value;
    // The six run options ride the same request (SPEC-046 M1). Every field is
    // posted, empty included: the Chief composes nothing for an empty one.
    Object.assign(body, advancedOptions());
  } else {
    body.title = $("route-title").value;
    body.text = $("route-text").value;
  }
  if ($("route-agent").value.trim()) body.agent = $("route-agent").value.trim();
  if (kind === EPIC_KIND) {
    body.children = $("route-children").value.split("\n")
      .map((line) => line.trim()).filter(Boolean)
      .map((line) => {
        const [title, ...rest] = line.split("|");
        const child = { title: title.trim() };
        if (rest.length) child.text = rest.join("|").trim();
        return child;
      });
  }
  const said = kind === TICKET_KIND ? `Route ${body.ticket_id} (${body.autopilot})`
    : `Route a ${kind}: ${body.title}`;
  say("you", said);
  const res = await postJSON("/v1/route", body);
  const result = $("route-result");
  result.hidden = false;
  if (!res.ok) {
    const message = `Refused (${res.status}): ${res.data.error || "unknown error"}`;
    result.dataset.state = "refused";
    result.textContent = message;
    say("chief", message);
    return;
  }
  const r = res.data;
  result.dataset.state = "routed";
  const ran = r.command ? ` The Chief runs ${r.command}.` : "";
  result.textContent = (r.run_id
    ? `Run ${r.run_id} started (${r.model}, ${r.model_source}).`
    : "Child tickets written; route each child when it is ready.") + ran;
  say("chief", `Routed to ${r.surface ? r.surface.name : r.kind}.${ran}` +
    (r.run_id ? ` Run ${r.run_id} started (${r.model}, ${r.model_source}).` :
      " Child tickets written."));
  syncRouteForm();
  await refreshBoard();
  if (r.run_id) await openDetail(r.run_id);
});

// --- The Chat view (CDT-698-C7) --------------------------------------
// The chat view, per artboard 05 (ChatFirst.dc.html): the page's one
// conversation thread — every verb the page posts reports here — over a
// composer whose message reaches a run through the corrections verb. The
// run a message names rides its own card, and the card opens the board's
// shared drawer or the run page (AC3) — no second drawer, no second gate.

// chatPickerLabel words a composer option: the ticket over the run's state
// in the page's own words (the board's plain-language reading), and the
// attempt when the run id names one beyond the first.
function chatPickerLabel(r) {
  const base = r.ticket || r.run_id;
  const state = boardStateText(r);
  if (r.attempt > 1) return `${base} · ${state} · attempt ${r.attempt}`;
  return `${base} · ${state}`;
}

// chatRunCard is the thread's run answer: the ticket line over the run's
// state, opening the shared board drawer, with the run page one click
// beside it. A run the journal no longer serves carries no card.
function chatRunCard(runID) {
  const r = runs.find((x) => x.run_id === runID);
  if (!r) return null;
  const card = el("div", "chat-run-card");
  const open = el("button", "chat-card-open");
  open.type = "button";
  open.setAttribute("aria-controls", "board-drawer");
  open.appendChild(el("strong", "", r.ticket || r.run_id));
  open.appendChild(el("span", "chat-card-state", boardStateText(r)));
  open.addEventListener("click", () => openBoardDrawer(r.run_id));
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

// renderChatRuns fills the runs aside's list (ChatFirst.html:44): one card per
// run the journal holds, the run's own dot, its title over the facts line, and
// its state word at the end of the row — the artboard's three-record card.
// Live-only rows beyond the artboard's five are noise (r6).
function renderChatRuns(rows) {
  const host = $("chat-run-list");
  host.replaceChildren();
  for (const r of rows) {
    const card = el("div", "chat-run-list-item");
    conf(card, 'data-conf="run-list-item"');
    card.dataset.state = runStateKey(r);
    const dot = el("span", "chat-run-dot");
    dot.setAttribute("aria-hidden", "true");
    card.appendChild(dot);
    const copy = el("div", "chat-run-copy");
    copy.appendChild(el("p", "chat-run-title", inboxTitle(r)));
    copy.appendChild(el("p", "chat-run-meta", chatRunMeta(r)));
    card.appendChild(copy);
    card.appendChild(el("p", "chat-run-state",
      KANBAN_WORDS[runStateKey(r)] || boardStateText(r)));
    host.appendChild(card);
  }
}

// chatRunMeta words the card's facts line the way the artboard does
// (ChatFirst.html:47): the host, the phase, and the run's own age. A fact the
// run carries no value for is absent from the line, never a placeholder
// (CDT-698-C2 AC3); the age names its absence in words.
function chatRunMeta(r) {
  return factLine([r.host, r.phase, fmtAge(r.last_heartbeat_ts) || "no time"]);
}

// E1 (ruling 3e92aabf): the notice is the artboard's 3-part card (ChatFirst.dc.html:26-31)
// — its head, the run's own reading, and the verbs the gate allows. Every word
// is a reading the page already prints (the inbox title, the run's age, the
// decision question, the halt report's retry words, the gate table's verbs), so
// the card reads no new API and invents no sentence.
function noticeNarrative(r) {
  const parts = [decisionQuestion(r)];
  if (r.halt) parts.push(`${r.halt.retry_remaining} of ${r.halt.retry_budget} retries left.`);
  const age = fmtAge(r.last_heartbeat_ts);
  if (age) {
    const k = runStateKey(r);
    parts.push(`${k[0].toUpperCase()}${k.slice(1)} ${age}.`);
  }
  return parts.join(" ");
}

function noticeCard(r) {
  const card = el("li", "chief notice-card");
  card.setAttribute("aria-label", "Chief");
  card.dataset.run = r.run_id;
  conf(card, 'data-conf="notice-card"');

  const head = el("div", "notice-head");
  const dot = el("span", "notice-dot");
  dot.dataset.state = runStateKey(r);
  dot.setAttribute("aria-hidden", "true");
  head.appendChild(dot);
  head.appendChild(el("strong", "notice-title", inboxTitle(r)));
  head.appendChild(el("span", "notice-age", fmtAge(r.last_heartbeat_ts) || "no time"));
  card.appendChild(head);

  card.appendChild(el("p", "notice-why", noticeNarrative(r)));

  const verbs = el("div", "notice-verbs");
  for (const a of allowedActionsFor(r)) {
    const c = CHOICES.find((x) => x.verb === a.verb);
    const chip = el("button", "notice-verb", c ? c.label : a.verb);
    chip.type = "button";
    chip.dataset.verb = a.verb;
    chip.dataset.run = r.run_id;
    verbs.appendChild(chip);
  }
  const open = el("button", "notice-verb notice-open", "Open");
  open.type = "button";
  open.dataset.run = r.run_id;
  verbs.appendChild(open);
  card.appendChild(verbs);

  $("thread").appendChild(card);
  $("thread").scrollTop = $("thread").scrollHeight;
  return card;
}

// CDT-753-C6 ruling (R5): the thread's rows are the journal's. GET /v1/chat
// carries the rows the operator's screen shows, in that order, and each lands
// through the page's own say() path, so the seeded notice sits at its
// chronological position among them. The notice row carries no words: the page
// builds it from the board's own rows. chiefd proper serves no /v1/chat, so an
// empty read keeps the seed the board rows give.
async function seedChatView() {
  renderChatRuns(boardRows(runs));
  if (chatSeeded || !runs.length) return;
  chatSeeded = true;
  const ordered = boardRows(runs);
  const head = ordered[0];
  const sayNotice = () => noticeCard(head);
  const doc = await getJSON("/v1/chat").catch(() => null);
  const rows = (doc && doc.messages) || [];
  if (!rows.length) {
    sayNotice();
    const done = ordered
      .filter((r) => TERMINAL_STATES.includes(stateKey(r.state))).pop();
    if (done) say("chief", factLine([done.run_id, boardStateText(done)]));
    return;
  }
  for (const m of rows) {
    if (m.kind === "notice") { sayNotice(); continue; }
    say(m.author === "operator" ? "you" : "chief", m.text);
  }
}

// The notice card's verbs are the page's own verb path: an allowed action
// posts through the shared action call site and reports into the thread, and
// Open opens the run the card names (the phone card's path, CDT-698-C9 AC1).
$("thread").addEventListener("click", async (ev) => {
  const open = ev.target.closest("button.notice-open");
  if (open) {
    openDetail(open.dataset.run);
    return;
  }
  const act = ev.target.closest("button.notice-verb");
  if (!act || act.disabled) return;
  const r = runs.find((x) => x.run_id === act.dataset.run);
  if (!r) return;
  const action = allowedActionsFor(r).find((a) => a.verb === act.dataset.verb);
  if (action) await postChoiceAction(r, action);
});

// The composer posts the page's one body — a message, no host: the Chief
// derives the host itself, and a run it cannot derive one for answers its
// typed refusal into the thread (the CDT-695 surface, shown and not fixed).
$("chat-composer").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const runID = $("chat-run").value;
  const message = $("chat-message").value.trim();
  if (!message || !runID) return;
  say("you", `To ${runID}: ${message}`);
  const res = await postJSON(`/v1/runs/${encodeURIComponent(runID)}/corrections`,
    { message });
  const reply = say("chief", res.ok
    ? `Delivered for ${runID} — ${res.data.delivered}.`
    : `Refused (${res.status}): ${res.data.error || "the Chief gave no reason"}`);
  const card = chatRunCard(runID);
  if (card) reply.appendChild(card);
  $("chat-message").value = "";
});

// The composer's pills are the artboard's four starts. They open the route
// form — the page's one route surface — and set the kind where the route
// form carries one.
$("chat-pills").addEventListener("click", (ev) => {
  const pill = ev.target.closest("button.chat-pill");
  if (!pill) return;
  $("route-kind").value = pill.dataset.kind;
  gotoView("route");
  syncRouteForm();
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
  say("chief", `Recorded for ${selectedRun} — ${res.data.delivered}.`);
  $("steer-text").value = "";
});

// The decision pane's steer note posts the same corrections verb for the
// run the pane shows (CDT-697 AC2).
$("decision-steer-form").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const message = $("decision-steer-text").value.trim();
  const runID = selectedDecision;
  if (!message || !runID) return;
  say("you", `Steer ${runID}: ${message}`);
  const res = await postJSON(`/v1/runs/${encodeURIComponent(runID)}/corrections`,
    { message });
  if (!res.ok) {
    showDecisionRefusal(`Refused (${res.status}): ${res.data.error || "unknown error"}`);
    return;
  }
  say("chief", `Recorded for ${runID} — ${res.data.delivered}.`);
  $("decision-steer-text").value = "";
});

// The board drawer's composer is the artboard's steer note (Main.dc.html:80-84,
// ruling 3e92aabf class E5): the same C9 corrections verb as the run page's
// steer note and the chat composer, posted for the picked run. A refusal keeps
// the note in the field; the drawer's status line carries the API's words.
$("board-drawer-steer").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const message = $("board-drawer-steer-text").value.trim();
  if (!message || !boardPick) return;
  hideBoardRefusal();
  say("you", `Steer ${boardPick}: ${message}`);
  const res = await postJSON(`/v1/runs/${encodeURIComponent(boardPick)}/corrections`,
    { message });
  if (!res.ok) {
    showBoardRefusal(`Refused (${res.status}): ${res.data.error || "the Chief gave no reason"}`);
    return;
  }
  say("chief", `Recorded for ${boardPick} — ${res.data.delivered}.`);
  $("board-drawer-steer-text").value = "";
});

// --- The command palette (CDT-698-C8) --------------------------------
// The page's one overlay, per artboard 07 (Palette.dc.html): Ctrl+K opens
// it over whatever view is up and Esc closes it. Its entries are the
// tickets the journal serves — one per ticket, the board's own words — and
// the selected run's actions: the board drawer's gate (allowedActionsFor),
// then the run page's two handoffs, Steer and the session output. The
// palette adds no gate and invents no verb; Enter on a ticket composes the
// route form's own POST /v1/route body, autopilot auto, and the host the
// form's select carries.

const PALETTE_TICKETS_HEAD = "Run a ticket";
const PALETTE_ACTIONS_HEAD = "Actions";
const PALETTE_STEER = "Steer the session";
const PALETTE_OUTPUT = "Open session output";
const PALETTE_NO_RUN =
  "No run is picked yet. The actions ride the run you pick on the page.";
const PALETTE_NO_MATCH = "Nothing matches what you typed.";

// paletteRun is the run the palette's actions ride: the page's own pick —
// the run page's, the inbox's, or the board drawer's, in that order. No
// fourth selection: one run, three views that already pick it.
function paletteRun() {
  for (const id of [selectedRun, selectedDecision, boardPick]) {
    if (!id) continue;
    const r = runs.find((x) => x.run_id === id);
    if (r) return r;
  }
  return null;
}

// paletteTickets is the "Run a ticket" group: one entry per ticket the
// journal serves — the freshest attempt's facts — and the run with no
// ticket rides its own run id.
function paletteTickets(rows) {
  const latest = new Map();
  for (const r of rows) {
    const key = r.ticket || r.run_id;
    const cur = latest.get(key);
    if (!cur || (r.attempt || 1) > (cur.attempt || 1)) latest.set(key, r);
  }
  return boardRows(rows)
    .filter((r) => latest.get(r.ticket || r.run_id) === r)
    .map((r) => ({ kind: "ticket", ticket: r.ticket || r.run_id,
      label: inboxTitle(r), hint: boardStateText(r) }));
}

// paletteActions is the selected run's group: the gate's verbs first —
// allowedActionsFor, wearing the decision cards' labels — then the two
// handoffs the run page owns. A run with no allowed verb still carries the
// handoffs; the gate's verdict reaches the page only through this call.
function paletteActions(r) {
  if (!r) return [];
  const out = [];
  for (const a of allowedActionsFor(r)) {
    const c = CHOICES.find((x) => x.verb === a.verb);
    out.push({ kind: a.verb, label: c ? c.label : a.verb, hint: r.run_id });
  }
  out.push({ kind: "steer", label: PALETTE_STEER, hint: r.run_id });
  out.push({ kind: "output", label: PALETTE_OUTPUT, hint: r.run_id });
  return out;
}

// paletteMatches filters both groups on the typed text — the entry's own
// words, its label and its hint, case-insensitively.
function paletteMatches(entries, q) {
  if (!q) return entries;
  return entries.filter((e) => `${e.label} ${e.hint || ""}`.toLowerCase().includes(q));
}

let paletteIndex = 0;
let paletteShown = [];
let paletteReturnFocus = null;

function paletteOption(entry, index) {
  const btn = el("button", "palette-option");
  btn.type = "button";
  btn.id = `palette-opt-${index}`;
  btn.setAttribute("role", "option");
  btn.setAttribute("aria-selected", String(index === paletteIndex));
  if (index === paletteIndex) btn.classList.add("palette-active");
  // The artboard's option shape (Palette.html:43-66, CDT-715-C6c r7): the
  // ticket entries carry the mono chip, the gate's verbs carry the icon
  // square wearing the page's --act-<verb> colour.
  if (entry.kind === "ticket") {
    const chip = el("span", "palette-chip", entry.ticket || entry.label);
    conf(chip, 'data-conf="palette-item"');
    btn.appendChild(chip);
  } else {
    const icon = el("span", "palette-icon");
    icon.dataset.act = entry.kind;
    conf(icon, 'data-conf="action-row"');
    btn.appendChild(icon);
  }
  btn.appendChild(el("span", "palette-label", entry.label));
  btn.appendChild(el("span", "palette-hint mono", entry.hint || ""));
  btn.addEventListener("click", () => runPaletteEntry(entry, false));
  return btn;
}

function renderPalette() {
  const q = $("palette-input").value.trim().toLowerCase();
  const tickets = paletteMatches(paletteTickets(runs), q);
  const actions = paletteMatches(paletteActions(paletteRun()), q);
  paletteShown = [...tickets, ...actions];
  if (paletteIndex >= paletteShown.length) paletteIndex = 0;

  const list = $("palette-list");
  list.replaceChildren();
  if (!paletteShown.length) {
    // The two empties speak plainly: nothing typed and nothing in the
    // journal is the board's own empty line; a filter that matches nothing
    // says so (the C2 rule).
    list.appendChild(el("p", "palette-none", q ? PALETTE_NO_MATCH : BOARD_EMPTY));
    $("palette-input").setAttribute("aria-activedescendant", "");
    return;
  }
  const groups = [[PALETTE_TICKETS_HEAD, tickets, 0],
    [PALETTE_ACTIONS_HEAD, actions, tickets.length]];
  for (const [head, entries, offset] of groups) {
    const group = el("div", "palette-group");
    group.appendChild(el("p", "palette-group-head", head));
    if (!entries.length) {
      group.appendChild(el("p", "palette-none", PALETTE_NO_RUN));
    }
    entries.forEach((e, i) => group.appendChild(paletteOption(e, offset + i)));
    list.appendChild(group);
  }
  $("palette-input").setAttribute("aria-activedescendant",
    `palette-opt-${paletteIndex}`);
}

function movePaletteSelection(delta) {
  if (!paletteShown.length) return;
  paletteIndex = (paletteIndex + delta + paletteShown.length) % paletteShown.length;
  renderPalette();
  const active = $("palette-list").querySelector(".palette-active");
  if (active) active.scrollIntoView({ block: "nearest" });
}

function openPalette() {
  if (!$("palette-backdrop").hidden) return;
  paletteReturnFocus = document.activeElement;
  $("palette-backdrop").hidden = false;
  document.body.dataset.palette = "open";
  $("palette-input").value = "";
  $("palette-input").setAttribute("aria-expanded", "true");
  paletteIndex = 0;
  renderPalette();
  $("palette-input").focus();
}

function closePalette() {
  $("palette-backdrop").hidden = true;
  delete document.body.dataset.palette;
  $("palette-input").setAttribute("aria-expanded", "false");
  if (paletteReturnFocus && paletteReturnFocus.focus) paletteReturnFocus.focus();
  paletteReturnFocus = null;
}

// routeFromPalette posts the route form's own verb: the same endpoint and
// field names, the autopilot token auto (AC3), and the host the form's
// select carries. The Chief's answer reports into the thread, the page's
// one conversation — the refusal verbatim (SPEC-045 AC7).
async function routeFromPalette(ticket) {
  const body = { kind: TICKET_KIND, ticket_id: ticket,
    autopilot: "auto", host: $("route-host").value };
  say("you", `Route ${ticket} (${body.autopilot})`);
  const res = await postJSON("/v1/route", body);
  if (!res.ok) {
    say("chief", `Refused (${res.status}): ${res.data.error || "unknown error"}`);
    return;
  }
  const r = res.data;
  say("chief", r.run_id
    ? `Run ${r.run_id} started (${r.model}, ${r.model_source}).`
    : "Child tickets written; route each child when it is ready.");
  await refreshBoard();
  if (r.run_id) await openDetail(r.run_id);
}

async function runPaletteEntry(entry, shift) {
  if (!entry) return;
  if (entry.kind === "ticket") {
    closePalette();
    if (shift) {
      // The host is the route form's own choice: Shift+Enter opens the
      // form with the ticket id filled in (AC3).
      $("route-kind").value = TICKET_KIND;
      $("route-ticket").value = entry.ticket;
      gotoView("route");
      syncRouteForm();
      $("route-host").focus();
      return;
    }
    await routeFromPalette(entry.ticket);
    return;
  }
  const r = paletteRun();
  if (!r) return;
  closePalette();
  if (entry.kind === "output") {
    await openDetail(r.run_id);
    return;
  }
  if (entry.kind === "steer") {
    await openDetail(r.run_id);
    $("steer-text").focus();
    return;
  }
  const action = ACTIONS.find((a) => a.verb === entry.kind);
  if (action) await postChoiceAction(r, action);
}

// --- The lifecycle graph -------------------------------------------
// Drawn from GET /v1/graph — the C3 graph JSON, no second model. The
// layout is computed here from the order fields; the file carries no
// coordinates. The run's current position is marked: its run-state vertex
// outlined, its phase vertex filled. The graph rides the console view.

let graph = null;
const BOX_W = 104, BOX_H = 34, GAP = 12;

function drawGraph() {
  if (!graph) return;
  const svg = $("lifecycle");
  const phases = graph.vertices.filter((v) => v.kind === "workflow-phase")
    .sort((a, b) => a.order - b.order);
  const states = graph.vertices.filter((v) => v.kind === "run-state")
    .sort((a, b) => a.order - b.order);
  const cols = Math.max(phases.length, states.length);
  const width = cols * (BOX_W + GAP) + GAP;
  const rowY = { "workflow-phase": 24, "run-state": 96 };
  const height = rowY["run-state"] + BOX_H + 16;
  svg.setAttribute("viewBox", `0 0 ${width} ${height}`);

  const ns = "http://www.w3.org/2000/svg";
  const pos = new Map();
  const box = (v, x, y) => {
    pos.set(v.id, { x: x + BOX_W / 2, y: y + BOX_H / 2, top: v.kind === "workflow-phase" });
    const g = document.createElementNS(ns, "g");
    g.setAttribute("class", "box");
    g.dataset.id = v.id;
    const rect = document.createElementNS(ns, "rect");
    rect.setAttribute("x", x); rect.setAttribute("y", y);
    rect.setAttribute("width", BOX_W); rect.setAttribute("height", BOX_H);
    g.appendChild(rect);
    const label = document.createElementNS(ns, "text");
    label.setAttribute("x", x + BOX_W / 2);
    label.setAttribute("y", y + BOX_H / 2 + 4);
    label.setAttribute("text-anchor", "middle");
    label.textContent = v.label;
    g.appendChild(label);
    svg.appendChild(g);
  };
  phases.forEach((v, i) => box(v, GAP + i * (BOX_W + GAP), rowY["workflow-phase"]));
  states.forEach((v, i) => box(v, GAP + i * (BOX_W + GAP), rowY["run-state"]));

  const defs = document.createElementNS(ns, "defs");
  const marker = document.createElementNS(ns, "marker");
  marker.setAttribute("id", "arrow");
  marker.setAttribute("viewBox", "0 0 10 10");
  marker.setAttribute("refX", "9"); marker.setAttribute("refY", "5");
  marker.setAttribute("markerWidth", "6"); marker.setAttribute("markerHeight", "6");
  marker.setAttribute("orient", "auto-start-reverse");
  const path = document.createElementNS(ns, "path");
  path.setAttribute("d", "M 0 0 L 10 5 L 0 10 z");
  path.setAttribute("fill", "#6b6b6b");
  marker.appendChild(path);
  defs.appendChild(marker);
  svg.prepend(defs);

  for (const e of graph.edges) {
    const a = pos.get(e.from), b = pos.get(e.to);
    if (!a || !b) continue;
    const line = document.createElementNS(ns, "path");
    const bend = a.top === b.top ? -18 : 0;
    line.setAttribute("d",
      `M ${a.x} ${a.y + (a.top ? BOX_H / 2 : -BOX_H / 2)}` +
      ` C ${a.x} ${(a.y + b.y) / 2 + bend}, ${b.x} ${(a.y + b.y) / 2 + bend},` +
      ` ${b.x} ${b.y + (b.top ? BOX_H / 2 : -BOX_H / 2)}`);
    line.setAttribute("class", `edge${e.kind === "gate" ? " gate" : ""}`);
    line.setAttribute("marker-end", "url(#arrow)");
    svg.appendChild(line);
    const label = document.createElementNS(ns, "text");
    label.setAttribute("class", "edge-label");
    label.setAttribute("x", (a.x + b.x) / 2);
    label.setAttribute("y", (a.y + b.y) / 2 - (a.top ? 4 : -10));
    label.setAttribute("text-anchor", "middle");
    label.textContent = e.gate || e.label;
    svg.appendChild(label);
  }
}

function markGraph() {
  if (!graph) return;
  const runID = $("graph-run").value;
  const run = runs.find((r) => r.run_id === runID);
  for (const g of $("lifecycle").querySelectorAll("g.box")) {
    g.classList.remove("state-current", "phase-current");
  }
  if (!run) return;
  const mark = (vertex, className) => {
    if (!vertex) return;
    const node = $("lifecycle").querySelector(`g.box[data-id="${CSS.escape(vertex)}"]`);
    if (node) node.classList.add(className);
  };
  mark(run.state, "state-current");
  mark(run.phase, "phase-current");
}

async function loadGraph() {
  try {
    graph = await getJSON("/v1/graph");
    drawGraph();
  } catch (err) {
    $("graph-legend").textContent = "the lifecycle graph is unreadable: " + err.message;
  }
}

// --- The served build identity ---------------------------------------
// GET /v1/version answers the identity stamped into the running binary
// (SPEC-043 CDT-678 AC3) — the build's own, never a copy the page carries. It
// cannot change under a live page, so the read happens once at load. A failed
// read renders no version: a blank line is honest, a version the binary did
// not serve is not.
async function loadVersion() {
  try {
    const v = await getJSON("/v1/version");
    const commit = v.commit ? ` (${v.commit})` : "";
    $("build-version").textContent = `chiefd ${v.version}${commit}`;
  } catch (err) {
    $("build-version").textContent = "";
  }
}

// --- Wiring ---------------------------------------------------------
for (const [view, id] of VIEWS) {
  $(id).addEventListener("click", () => gotoView(view));
}

$("ticket-groups").addEventListener("click", (ev) => {
  const pick = ev.target.closest("button.run-pick");
  if (pick) openDetail(pick.dataset.run);
});

// The Console's picked verbs ride the run page's one gate table and the
// page's one action call site (postAction); the answer reports into the
// thread, the refusal verbatim (SPEC-045 AC7).
$("console-picked-head").addEventListener("click", async (ev) => {
  const btn = ev.target.closest("button[data-verb]");
  if (!btn) return;
  const action = ACTIONS.find((a) => a.verb === btn.dataset.verb);
  if (!action) return;
  const runID = btn.dataset.run;
  say("you", `${action.verb[0].toUpperCase()}${action.verb.slice(1)} ${runID}`);
  const res = await postAction(runID, action);
  if (!res.ok) {
    say("chief", `Refused (${res.status}): ${res.data.error || "the Chief gave no reason"}`);
    return;
  }
  if (action.verb === "retry" && res.data.run_id) {
    say("chief", `Retried ${runID}: run ${res.data.run_id} started.`);
    await refreshBoard();
    await openDetail(res.data.run_id);
  }
});

// The Console's command row hands the ticket to the route form: the palette's
// Shift+Enter pathway (fill the id, open the form, focus the host picker).
// The form's parsers are the gate, so the view adds no parser of its own.
$("console-command").addEventListener("submit", (ev) => {
  ev.preventDefault();
  const typed = $("console-input").value.trim();
  if (!typed) return;
  $("route-kind").value = TICKET_KIND;
  $("route-ticket").value = typed;
  gotoView("route");
  syncRouteForm();
  $("route-host").focus();
});

// The R4 toggle row (CDT-753-C6): one press groups the list by ticket, the next
// returns it to the artboard's flat urgency order, and the choice is saved for
// this viewer. The list re-draws from the rows the page already holds — the
// toggle reads nothing, opens nothing, and changes no view.
$("console-toggles").addEventListener("click", () => {
  consoleGroup = !consoleGroup;
  rememberConsoleGroup(consoleGroup);
  renderConsoleToggles();
  renderGroups(runs);
});

// The disclosure row (CDT-753-C6, ruling 3e92aabf): one press shows the v1
// Halts/Queue/Checks panels and the lifecycle graph, the next puts them away,
// and the choice is saved for this viewer. The panels read the endpoints the
// view already reads; the disclosure opens no view.
$("console-details-toggles").addEventListener("click", () => {
  consoleDetails = !consoleDetails;
  rememberConsoleDetails(consoleDetails);
  renderConsoleDetailsToggles();
});

$("detail-back").addEventListener("click", closeDetail);
$("graph-run").addEventListener("change", markGraph);
document.addEventListener("keydown", (ev) => {
  if (ev.key !== "Escape") return;
  // The palette is an overlay: its Esc closes only the palette, so the run
  // page and the drawer beneath it stay as they were (CDT-698-C8 AC1).
  if (!$("palette-backdrop").hidden) {
    closePalette();
    return;
  }
  if (!$("detail").hidden) closeDetail();
  else if (!$("board-drawer").hidden) closeBoardDrawer();
});

// Ctrl+K (Cmd+K on a Mac keyboard) opens the palette from every view — the
// page's one overlay, so the shortcut carries no view guard (CDT-698-C8
// AC1).
document.addEventListener("keydown", (ev) => {
  if (!(ev.ctrlKey || ev.metaKey) || ev.key !== "k") return;
  ev.preventDefault();
  if ($("palette-backdrop").hidden) openPalette();
  else closePalette();
});

// The palette owns the keyboard while it is open: Tab stays on its one tab
// stop, the arrows move the selection through both groups, and Enter and
// Shift+Enter run the highlighted entry (CDT-698-C8 AC4).
document.addEventListener("keydown", (ev) => {
  if ($("palette-backdrop").hidden) return;
  if (ev.key === "Tab") {
    ev.preventDefault();
    return;
  }
  if (ev.key === "ArrowDown") {
    ev.preventDefault();
    movePaletteSelection(1);
    return;
  }
  if (ev.key === "ArrowUp") {
    ev.preventDefault();
    movePaletteSelection(-1);
    return;
  }
  if (ev.key === "Enter") {
    ev.preventDefault();
    runPaletteEntry(paletteShown[paletteIndex], ev.shiftKey);
  }
});

$("palette-input").addEventListener("input", () => {
  paletteIndex = 0;
  renderPalette();
});

// The scrim is the backdrop's own click target: a click that lands on it
// closes the palette, the dialog's convention beside Esc.
$("palette-backdrop").addEventListener("click", (ev) => {
  if (ev.target === $("palette-backdrop")) closePalette();
});

// The inbox: a row that waits on you picks the run the decision pane answers
// (CDT-697 AC1). A row that does not — the run you stopped, a live run, a
// finished one — opens the run detail, where its verbs live, and leaves the
// pane calm (CDT-698-C2 AC2).
$("inbox-list").addEventListener("click", (ev) => {
  const pick = ev.target.closest("button.inbox-pick");
  if (!pick) return;
  const r = runs.find((x) => x.run_id === pick.dataset.run);
  if (r && !waitsOnOperator(r)) {
    openDetail(r.run_id);
    return;
  }
  selectedDecision = pick.dataset.run;
  renderDecision(runs);
  refreshDecisionOutput();
});

// The phone card (CDT-698-C9 AC1): a verb posts through the shared action call
// site on the run page's own gate, and the card's link opens the run detail,
// where the steer note, the output, and every other verb live.
$("mobile-top").addEventListener("click", async (ev) => {
  const act = ev.target.closest("button.mobile-top-act");
  if (!act || act.disabled) return;
  const r = runs.find((x) => x.run_id === act.dataset.run);
  if (!r) return;
  const action = allowedActionsFor(r).find((a) => a.verb === act.dataset.verb);
  if (action) await postChoiceAction(r, action);
});

$("mobile-top-more").addEventListener("click", () => {
  const r = mobileTopRun(runs);
  if (r) openDetail(r.run_id);
});

// The phone's route verb opens the route form on the nav's own path.
$("mobile-run-ticket").addEventListener("click", () => gotoView("route"));

// The decision pane: a card posts its verb for the selected run; the
// footer opens the run detail.
$("decision-choices").addEventListener("click", async (ev) => {
  const card = ev.target.closest("button.choice-card");
  if (!card || card.disabled) return;
  const r = runs.find((x) => x.run_id === selectedDecision);
  const action = ACTIONS.find((a) => a.verb === card.dataset.verb);
  if (r && action) await postChoiceAction(r, action);
});

$("decision-open").addEventListener("click", () => {
  if (selectedDecision) openDetail(selectedDecision);
});

// The Summary cards (CDT-698-C3 AC2): the primary verb posts through the
// shared action call site, every Details button opens the run detail, and a
// chip opens the run it names.
$("summary-needs").addEventListener("click", async (ev) => {
  const act = ev.target.closest("button.summary-act");
  if (!act || act.disabled) return;
  const r = runs.find((x) => x.run_id === act.dataset.run);
  if (!r) return;
  if (!act.dataset.verb) {
    openDetail(r.run_id);
    return;
  }
  const action = ACTIONS.find((a) => a.verb === act.dataset.verb);
  if (action) await postChoiceAction(r, action);
});

$("summary-working").addEventListener("click", (ev) => {
  const pick = ev.target.closest("button.summary-act");
  if (pick) openDetail(pick.dataset.run);
});

$("summary-earlier").addEventListener("click", (ev) => {
  const chip = ev.target.closest("button.summary-chip");
  if (chip) openDetail(chip.dataset.run);
});

// AC4: the Summary's verb opens the route form, on the nav's own path.
$("summary-run-ticket").addEventListener("click", () => gotoView("route"));

// The board (CDT-698-C4 AC2/AC3): a row picks the run the drawer answers, a
// drawer verb posts through the shared action call site, the drawer's link
// opens the run page, and its verb opens the route form.
$("board-rows").addEventListener("click", (ev) => {
  const pick = ev.target.closest("button.board-row");
  if (pick) openBoardDrawer(pick.dataset.run);
});

$("board-drawer-actions").addEventListener("click", async (ev) => {
  const act = ev.target.closest("button.board-act");
  if (!act || act.disabled) return;
  const r = runs.find((x) => x.run_id === act.dataset.run);
  if (!r) return;
  const action = ACTIONS.find((a) => a.verb === act.dataset.verb);
  if (action) await postChoiceAction(r, action);
});

$("board-drawer-open").addEventListener("click", () => {
  if (boardPick) openDetail(boardPick);
});

$("board-drawer-close").addEventListener("click", closeBoardDrawer);

$("board-run-ticket").addEventListener("click", () => gotoView("route"));

// The kanban (CDT-698-C5 AC2): a card picks the run the board drawer answers,
// in place, and the view's verb opens the route form. The needs-you card's
// chips post their verb through the drawer's own call site and the Open chip
// opens the drawer (CDT-715-C4 r5).
$("kanban-columns").addEventListener("click", (ev) => {
  const pick = ev.target.closest("button.kanban-card-pick");
  if (pick) {
    openBoardDrawer(pick.dataset.run);
    return;
  }
  const chip = ev.target.closest("button.kanban-card-chip");
  if (!chip) return;
  if (chip.classList.contains("kanban-card-open")) {
    openBoardDrawer(chip.dataset.run);
    return;
  }
  const r = runs.find((x) => x.run_id === chip.dataset.run);
  if (!r) return;
  const action = ACTIONS.find((a) => a.verb === chip.dataset.verb);
  if (action) postChoiceAction(r, action);
});

$("kanban-run-ticket").addEventListener("click", () => gotoView("route"));

// The R2 toggle row (CDT-753-C6): a chip opens its state's own column, a second
// press folds it back into the artboard's four, and the set is saved for this
// viewer. The board redraws from the rows it already holds — a toggle reads
// nothing, opens nothing, and leaves no view.
$("kanban-toggles").addEventListener("click", (ev) => {
  const chip = ev.target.closest("button.kanban-toggle");
  if (!chip) return;
  const key = chip.dataset.state;
  if (!KANBAN_TOGGLES.includes(key)) return;
  kanbanToggles = kanbanToggles.includes(key)
    ? kanbanToggles.filter((k) => k !== key)
    : kanbanToggles.concat(key);
  rememberKanbanToggles(kanbanToggles);
  renderKanban(runs);
});

// The timeline (CDT-698-C6 AC3): a bar picks the run the board drawer
// answers, in place, and the view's verb opens the route form.
$("timeline-lanes").addEventListener("click", (ev) => {
  const pick = ev.target.closest("button.timeline-lane");
  if (pick) openBoardDrawer(pick.dataset.run);
});

$("timeline-run-ticket").addEventListener("click", () => gotoView("route"));

// The pane's verbs post through the decision pane's own call site, the same
// gate and the same refusal path (CDT-715-C4 r8).
$("timeline-pane-head").addEventListener("click", async (ev) => {
  const act = ev.target.closest("button.timeline-pane-act");
  if (!act || act.disabled) return;
  const r = runs.find((x) => x.run_id === act.dataset.run);
  if (!r) return;
  const action = ACTIONS.find((a) => a.verb === act.dataset.verb);
  if (action) await postChoiceAction(r, action);
});

// The Raw toggle flips the session-output panel between the decoded
// reading and the transcript bytes (CDT-674 AC4).
$("output-raw").addEventListener("click", () => {
  outputRaw = !outputRaw;
  const btn = $("output-raw");
  btn.textContent = outputRaw ? "Readable" : "Raw";
  btn.setAttribute("aria-pressed", String(outputRaw));
  if (lastTail) renderOutput(lastTail);
});

$("theme-toggle").addEventListener("click", () => {
  const dark = !document.body.classList.contains("dark");
  applyTheme(dark);
  rememberTheme(dark);
});

// --- The journal stream (SPEC-047 M9/M10) ----------------------------
// One EventSource serves the whole page: a frame says the journal moved, and
// the page refetches the documents the board poll read. The browser owns the
// reconnect and the resume cursor, so the page owns only the gates — the
// polls stand down while the stream is connected and return when it drops. A
// frame carries no field the /v1 reads did not send.

let journalES = null;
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

function openJournalStream() {
  journalES = new EventSource("/v1/stream");
  journalES.onopen = () => {
    journalStreamUp = true;
    pollsDisarm();
  };
  journalES.onerror = () => {
    // The browser retries on its own backoff — a full stream registry answers
    // 503 and lands here — so the polls carry the page until onopen fires
    // again.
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
}

// Light-first (CDT-698-C1): the page opens light on every first load, even
// on a system that prefers dark; a stored dark choice reopens dark.
syncRouteForm();
showModelDefault();
applyTheme(storedTheme());
syncScreen();
window.addEventListener("resize", syncScreen);
refreshBoard();
loadGraph();
loadVersion();
armBoardPoll();
openJournalStream();
