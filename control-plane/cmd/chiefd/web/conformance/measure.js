// CDT-714 T3 measurement driver (SPEC-048 M2/M3): one file appended to BOTH
// sides. The live side's state is set through the page's own pathways — the
// body[data-view] assignment, the board's drawer, the run page, the
// Run a ticket dialog's Ctrl+K — never by patching page code; the reference side is
// already its one screen. Every [data-conf] element the active view shows is
// measured (CDT-753-C2): a folded or zero-box element is outside the screen
// the state names. Each measured element carries its
// getBoundingClientRect (width, height, and placement relative to the page
// root) and the computed colour, font, padding, gap, and
// radius. The rows land in one <pre id="conf-rows"> so a single --dump-dom
// carries them (the stream harness's dump pattern). The write happens after
// document.fonts.ready, so both sides measure the same loaded local font set
// — the run adds --virtual-time-budget=500 for exactly that wait (T0(d)).
(() => {
  "use strict";

  const conf = window.__conf || {};

  // One element, one line: chromium serializes an appended <pre> alone.
  function el(id, text) {
    let node = cdt904Get(id);
    if (!node) {
      node = document.createElement("pre");
      node.id = id;
      document.body.appendChild(node);
    }
    node.textContent = text;
  }

  // A harness fault, never a skip: the same channel the stream stub writes.
  function fail(text) {
    const seen = cdt904Get("conformance-error");
    const line = seen && seen.textContent ? seen.textContent + "; " + text : text;
    el("conformance-error", line);
  }

  // One microtask turn per app hop: the stub's fetch and the page's own
  // promise chains drain in turns, so nothing here sleeps.
  async function drain(turns) {
    for (let i = 0; i < turns; i += 1) await Promise.resolve();
  }

  // The screen's live state — the spec's screen↔view table, keyed by the
  // reference page's name. `open` names the overlay the screen carries on
  // top of the view: the board's drawer, the run page, or the Run a ticket
  // dialog (SPEC-056 ### CDT-869 AC1 — the overlay the palette's slot took).
  // CDT-868 AC1/AC5: the three runs surfaces are modes of the ONE Runs page, so
  // a screen names a view plus a mode, and the Console screen is gone with its
  // page. The mode is set through the page's own setRunsMode.
  const STATES = {
    Runs: { view: "runs", mode: "list" },
    Needs: { view: "triage" },
    // CDT-870 AC1: the run detail is an overlay over the Runs page, not a view
    // of its own — the screen's state is the Runs list with the overlay open.
    Detail: { view: "runs", mode: "list", open: "run-page", tab: "journal" },
    Today: { view: "summary" },
    Kanban: { view: "runs", mode: "board" },
    Timeline: { view: "runs", mode: "timeline" },
    Chat: { view: "chat" },
    RunTicket: { view: "runs", mode: "list", open: "run-ticket" },
    // CDT-869 AC7/AC8: the dialog's own shots. The overlay rides each view it
    // opens over, and the two answer states seed through the page's own status
    // verb — the same rtSay the route handler calls, so no page code is patched.
    RunTicketChat: { view: "chat", open: "run-ticket" },
    RunTicketRuns: { view: "runs", mode: "list", open: "run-ticket" },
    RunTicketResult: { view: "runs", mode: "list", open: "run-ticket", seed: "routed" },
    RunTicketError: { view: "runs", mode: "list", open: "run-ticket", seed: "refused" },
    Phone: { view: "summary" },
    // CDT-872 AC4/AC5 (CDT-890 AC5 rework): the phone's own screens drive the
    // pages they name — the Needs-you inbox, and the Runs list with the
    // run-detail sheet the same openDetail verb raises. Without these entries
    // the driver fell through to the page's default view and every phone screen
    // measured the triage page.
    PhoneNeeds: { view: "triage" },
    PhoneDetail: { view: "runs", mode: "list", open: "run-page" }
  };

  function need(name, fn) {
    if (typeof fn !== "function") {
      fail("state: the page exposes no " + name);
      return false;
    }
    return true;
  }

  async function setState(st) {
    if (!need("showView", window.showView)) return;
    window.showView(st.view);
    if (st.mode) {
      if (!need("setRunsMode", window.setRunsMode)) return;
      window.setRunsMode(st.mode);
    }
    if (st.open === "drawer" && need("openBoardDrawer", window.openBoardDrawer)) {
      window.openBoardDrawer(conf.pick || "");
    }
    if (st.open === "run-page" && need("openDetail", window.openDetail)) {
      await window.openDetail(conf.pick || "");
      // CDT-870 AC4: the overlay's tab is the page's own verb, so a screen that
      // measures a tab's rows switches to it the way the operator's click does.
      if (st.tab && need("showRunTab", window.showRunTab)) {
        window.showRunTab(st.tab);
      }
    }
    if (st.open === "run-ticket") {
      // The page's own shortcut: one keydown its document listener answers.
      document.dispatchEvent(new KeyboardEvent("keydown",
        { key: "k", ctrlKey: true, bubbles: true }));
      const field = cdt904Get("rt-ticket");
      if (field) {
        // The field answers by its own input verb, so the premise line and the
        // suggestion list ride the served store read (CDT-869 AC3, AC4).
        const ticketQuery = conf.fixture && conf.fixture.provenance
          && conf.fixture.provenance.ticket_query;
        field.value = ticketQuery || "CDT-847";
        field.dispatchEvent(new Event("input", { bubbles: true }));
      }
      // The answer states ride the page's own status verb (CDT-869 AC7).
      if (st.seed === "refused" && typeof window.rtSay === "function") {
        window.rtSay("refused", 'Refused (400): chief: invalid input: "ship" '
          + "is not one of orchestrate, kickoff, epic, debug");
      } else if (st.seed === "routed" && typeof window.rtSay === "function") {
        window.rtSay("routed", "Run CDT-847-r1 started. "
          + "Model sonnet (map). The Chief runs /orchestrate CDT-847 "
          + "--tier=standard --autopilot=patch.");
      }
    }
    await drain(24);
    const got = document.body.dataset.view;
    if (got !== st.view) {
      fail("state: body[data-view]=" + got + ", want " + st.view);
    }
    if (st.open === "drawer" && cdt904Get("board-drawer").hidden) {
      fail("state: the board drawer never opened for " + conf.pick);
    }
    if (st.open === "run-page" && cdt904Get("detail").hidden) {
      fail("state: the run page never opened for " + conf.pick);
    }
    if (st.open === "run-ticket" && cdt904Get("run-ticket-backdrop").hidden) {
      fail("state: the Run a ticket dialog never opened on Ctrl+K");
    }
  }

  // The measured set: geometry from the rect, colour and font and the box's
  // padding, gap, and radius from the computed style — the M3 properties.
  const PROPS = ["fontFamily", "fontSize", "fontWeight", "color",
    "backgroundColor", "padding", "gap", "borderRadius"];

  // CDT-763-C12 (the checker's blind spots): each measured region also
  // carries its visible text (innerText — the rendered words, so a region
  // the mockup paints but the page leaves empty or mislabelled is a row,
  // not a skip). Whitespace collapses to single spaces.
  function visibleText(node) {
    let t = "";
    if (typeof node.innerText === "string") t = node.innerText;
    else if (node.textContent) t = node.textContent;
    return t.replace(/\s+/g, " ").trim();
  }

  // The active-view predicate (CDT-753-C2 decision a): the live page is one
  // shared DOM, so a fold hides a whole screen's markers. A zero-box element
  // carries a meaningless rect (every rect value 0) and a folded one is hidden;
  // neither belongs in the measured set. `position: fixed` is the exception —
  // a fixed container is visible with a null offsetParent (the dialog's scrim
  // .rt-backdrop, and the fixed board header).
  function isActive(node, r) {
    if (r.width <= 0 || r.height <= 0) return false;
    if (node.offsetParent !== null) return true;
    return getComputedStyle(node).position === "fixed";
  }

  function measure() {
    const roles = {};
    const rows = [];
    // CDT-753-C1 (plan decision b): placement is relative to each side's page
    // root — the reference page's single [data-conf="view-root"] container,
    // the live page's <body> (the body[data-view] carrier `scope_of` keys on).
    // Both roots sit at the viewport origin, so root-relative ≡ absolute.
    // A missing reference root is a harness fault, never a skip.
    const isRef = conf.side === "ref";
    const rootEl = isRef ? cdt904Query('[data-conf="view-root"]')
      : document.body;
    if (isRef && !rootEl) {
      fail('root: the reference page carries no [data-conf="view-root"]');
    }
    const rootRect = (rootEl || document.documentElement).getBoundingClientRect();
    // CDT-753-C2 (plan decision c): the reference root is never subject to the
    // active-view filter — a folded root makes every placement row meaningless,
    // so it faults the harness the way a missing root does.
    if (isRef && rootEl && !isActive(rootEl, rootRect)) {
      fail('root: the reference view-root is folded or zero-box');
    }
    const nodes = cdt904QueryAll("[data-conf]");
    nodes.forEach((node) => {
      const role = node.getAttribute("data-conf");
      const r = node.getBoundingClientRect();
      // CDT-753-C2 (plan decision a): only the active view is measured, and the
      // drop happens before role numbering, so role[i] is the visible order.
      if (!isActive(node, r)) return;
      const i = roles[role] || 0;
      roles[role] = i + 1;
      const cs = getComputedStyle(node);
      const row = { role: role, i: i,
        w: Number(r.width.toFixed(2)), h: Number(r.height.toFixed(2)),
        x: Number((r.left - rootRect.left).toFixed(2)),
        y: Number((r.top - rootRect.top).toFixed(2)) };
      for (const p of PROPS) row[p] = cs[p];
      row.tx = visibleText(node);
      rows.push(row);
    });
    const fonts = document.fonts
      ? { declared: document.fonts.size,
          loaded: Array.from(document.fonts)
            .filter((f) => f.status === "loaded").length }
      : null;
    // The region text rides the same channel: "<" escapes so the one <pre>
    // stays one line the dump's sed lift can carry whole (the measurement
    // JSON never breaks out of its element).
    el("conf-rows", JSON.stringify({ side: conf.side || "",
      screen: conf.screen || "", fonts: fonts, roles: roles, rows: rows })
      .replace(/</g, "\\u003c"));
    document.body.dataset.confDone = "settled";
  }

  (async () => {
    try {
      if (conf.side !== "ref") {
        const st = STATES[conf.screen];
        if (!st) {
          fail("driver: no state map for screen " + conf.screen);
        } else {
          await setState(st);
        }
        await drain(24);
        // A fetch the fixture cannot answer is a fixture gap, never a skip.
        const stubs = window.__stubs;
        if (stubs && stubs.unmatched && stubs.unmatched.length) {
          fail("fixture gap: no document for " + stubs.unmatched.join(", "));
        }
      }
      if (document.fonts && document.fonts.ready) await document.fonts.ready;
      measure();
    } catch (err) {
      fail("driver: " + (err && err.message ? err.message : String(err)));
      measure();
    }
  })();
})();
