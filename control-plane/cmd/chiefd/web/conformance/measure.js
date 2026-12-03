// CDT-714 T3 measurement driver (SPEC-048 M2/M3): one file appended to BOTH
// sides. The live side's state is set through the page's own pathways — the
// body[data-view] assignment, the board's drawer, the run page, the
// palette's Ctrl+K — never by patching page code; the reference side is
// already its one screen. Every [data-conf] element is measured: its
// getBoundingClientRect and the computed colour, font, padding, gap, and
// radius. The rows land in one <pre id="conf-rows"> so a single --dump-dom
// carries them (the stream harness's dump pattern). The write happens after
// document.fonts.ready, so both sides measure the same loaded local font set
// — the run adds --virtual-time-budget=500 for exactly that wait (T0(d)).
(() => {
  "use strict";

  const conf = window.__conf || {};

  // One element, one line: chromium serializes an appended <pre> alone.
  function el(id, text) {
    let node = document.getElementById(id);
    if (!node) {
      node = document.createElement("pre");
      node.id = id;
      document.body.appendChild(node);
    }
    node.textContent = text;
  }

  // A harness fault, never a skip: the same channel the stream stub writes.
  function fail(text) {
    const seen = document.getElementById("conformance-error");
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
  // top of the view: the board's drawer, the run page, or the palette.
  const STATES = {
    Main: { view: "board", open: "drawer" },
    Console: { view: "console" },
    Kanban: { view: "kanban" },
    Timeline: { view: "timeline" },
    ChatFirst: { view: "chat" },
    RunDetail: { view: "detail", open: "run-page" },
    Palette: { view: "board", open: "palette" },
    Mobile: { view: "summary" },
    Calm: { view: "summary" },
    Triage: { view: "triage" }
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
    if (st.open === "drawer" && need("openBoardDrawer", window.openBoardDrawer)) {
      window.openBoardDrawer(conf.pick || "");
    }
    if (st.open === "run-page" && need("openDetail", window.openDetail)) {
      await window.openDetail(conf.pick || "");
    }
    if (st.open === "palette") {
      // The page's own shortcut: one keydown its document listener answers.
      document.dispatchEvent(new KeyboardEvent("keydown",
        { key: "k", ctrlKey: true, bubbles: true }));
    }
    await drain(24);
    const got = document.body.dataset.view;
    if (got !== st.view) {
      fail("state: body[data-view]=" + got + ", want " + st.view);
    }
    if (st.open === "drawer" && document.getElementById("board-drawer").hidden) {
      fail("state: the board drawer never opened for " + conf.pick);
    }
    if (st.open === "run-page" && document.getElementById("detail").hidden) {
      fail("state: the run page never opened for " + conf.pick);
    }
    if (st.open === "palette" && document.getElementById("palette-backdrop").hidden) {
      fail("state: the palette never opened on Ctrl+K");
    }
  }

  // The measured set: geometry from the rect, colour and font and the box's
  // padding, gap, and radius from the computed style — the M3 properties.
  const PROPS = ["fontFamily", "fontSize", "fontWeight", "color",
    "backgroundColor", "padding", "gap", "borderRadius"];

  function measure() {
    const roles = {};
    const rows = [];
    const nodes = document.querySelectorAll("[data-conf]");
    nodes.forEach((node) => {
      const role = node.getAttribute("data-conf");
      const i = roles[role] || 0;
      roles[role] = i + 1;
      const r = node.getBoundingClientRect();
      const cs = getComputedStyle(node);
      const row = { role: role, i: i,
        w: Number(r.width.toFixed(2)), h: Number(r.height.toFixed(2)) };
      for (const p of PROPS) row[p] = cs[p];
      rows.push(row);
    });
    const fonts = document.fonts
      ? { declared: document.fonts.size,
          loaded: Array.from(document.fonts)
            .filter((f) => f.status === "loaded").length }
      : null;
    el("conf-rows", JSON.stringify({ side: conf.side || "",
      screen: conf.screen || "", fonts: fonts, roles: roles, rows: rows }));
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
