// CDT-716-C6 driver (SPEC-047 AC10/AC11, ruling r2): the one fixed sequence
// the page is walked through. Every timer in the page is stubbed, so nothing
// here sleeps: the app's own promise chains are drained with microtask turns,
// and each event is delivered by hand. A missing symbol is a harness fault,
// recorded in conformance-error and never a silent throw.
(() => {
  "use strict";

  const S = window.__stubs;
  const F = window.__fixtures;
  const witnessHost = () => document.getElementById("conformance-witness") || document.body;

  // One microtask turn per app hop: getJSON awaits fetch, refreshBoard awaits
  // Promise.all, the coalescer runs its own pass. 24 turns is the chain's
  // depth with room to spare.
  async function drain(turns) {
    for (let i = 0; i < turns; i += 1) await Promise.resolve();
  }

  function need(name, fn) {
    if (typeof fn !== "function") S.fail("driver: " + name + " is not a function");
    return typeof fn === "function";
  }

  // A one-line DOM witness. The pane's markup is transient — a session
  // boundary repaints it wholesale — so each observation is copied into its
  // own <pre> for --dump-dom to read, the way the ledger is.
  function snap(id, elementID) {
    const pane = document.getElementById(elementID || "detail-output");
    const pre = document.createElement("pre");
    pre.id = id;
    pre.textContent = pane ? String(pane.textContent).replace(/\s+/g, " ").trim() : "MISSING " + elementID;
    witnessHost().appendChild(pre);
  }

  // The board witness carries the rows' own run ids (the `data-run` each row
  // wears), not the row's visible text: the row's id cell renders the ticket
  // slug since the CDT-763-C5 re-skin (runKey = r.ticket || "probe"), so a
  // run id is no longer a fact the board prints. The witness list is what
  // AC10 asserts — the new attempt's row landed on the frame's own refetch —
  // and reading it from the attribute keeps the witness deterministic under
  // the board markup (CDT-791).
  function snapRuns(id, elementID) {
    const pane = document.getElementById(elementID);
    const pre = document.createElement("pre");
    pre.id = id;
    if (!pane) { pre.textContent = "MISSING " + elementID; }
    else {
      const ids = [];
      pane.querySelectorAll("[data-run]").forEach((n) => ids.push(n.getAttribute("data-run")));
      pre.textContent = String(pane.textContent).replace(/\s+/g, " ").trim() +
        (ids.length ? " runs=" + ids.join(",") : "");
    }
    witnessHost().appendChild(pre);
  }

  // The helper pane's shape, not just its words (SPEC-045 ### CDT-836 AC1/AC2):
  // the row order, the counted fold and its expander, where the error text
  // sits, and the clock-and-length pair the ended row prints. A text witness
  // cannot tell a span inside the description from a line of its own.
  function snapHelperShape(id) {
    const host = document.getElementById("detail-helper-rows");
    const pre = document.createElement("pre");
    pre.id = id;
    if (!host) {
      pre.textContent = "MISSING detail-helper-rows";
      witnessHost().appendChild(pre);
      return;
    }
    const cell = (node, sel) => ((node && node.querySelector(sel)) || {}).textContent || "";
    const order = Array.from(host.children).map((li) => [
      cell(li, ".helper-type"), cell(li, ".helper-count"), cell(li, ".helper-state")
    ].filter(Boolean).join(" "));
    const ended = Array.from(host.querySelectorAll(".helper-row"))
      .find((li) => (li.textContent || "").indexOf("cancelled") >= 0);
    const fold = host.querySelector("details.helper-fold");
    // The fold head's marker geometry (SPEC-045 ### CDT-836 AC1, driver ruling
    // 2026-12-15 18:55Z): one marker element per head, centred on the head's
    // type word, and no glyph the CSS wrote. The box centre is what the ruling
    // measures, so the numbers are the boxes, not a look. Under the mockup
    // port's hidden legacy root every rect is zero, so the centre check is
    // vacuous; the visible run-detail overlay ships no helper block. Keep the
    // text/shape witness and leave visible helper parity to CDT-904 (CDT-791).
    const heads = Array.from(host.querySelectorAll("details.helper-fold > summary"));
    const centre = (n) => {
      const r = n.getBoundingClientRect();
      return r.top + r.height / 2;
    };
    let marks = 0;
    let xNodes = 0;
    let dy = 0;
    for (const head of heads) {
      const markers = Array.from(head.querySelectorAll(":scope > .helper-fold-marker"));
      marks += markers.length;
      const text = head.querySelector(".helper-type");
      if (markers.length === 1 && text) {
        dy = Math.max(dy, Math.abs(centre(markers[0]) - centre(text)));
      }
      const walk = document.createTreeWalker(head, NodeFilter.SHOW_TEXT);
      for (let n = walk.nextNode(); n; n = walk.nextNode()) {
        if ((n.nodeValue || "").indexOf("\u00d7") >= 0) xNodes += 1;
      }
    }
    // A type with one finished helper draws a plain row, not a fold. Only the
    // list's own rows count: the rows inside an open fold are the group's.
    const plain = Array.from(host.children)
      .filter((li) => !li.classList.contains("helper-group") &&
        cell(li, ".helper-state") === "completed").length;
    pre.textContent = [
      "order=" + order.join(" / "),
      "fold=" + (fold ? (fold.open ? "open" : "closed") + "/summary:" +
        (fold.querySelector("summary") ? "yes" : "no") : "none"),
      "markers=" + marks + "/" + heads.length,
      "xmark=" + xNodes,
      "dy=" + dy.toFixed(2) + "/onText:" + (heads.length && dy <= 2 ? "1" : "0"),
      "plainCompleted=" + plain,
      "inline=" + (ended && ended.querySelector(".helper-desc .helper-error") ? "1" : "0"),
      "leading=" + (ended && ended.querySelector(":scope > .helper-error") ? "1" : "0"),
      "age=" + cell(ended, ".helper-age")
    ].join(" ");
    witnessHost().appendChild(pre);
  }

  async function run() {    // 1. app.js init ran: refreshBoard, armBoardPoll, openJournalStream. The
    //    stub opened the journal stream on construction and the open fires on
    //    a microtask — the turns below let onopen disarm the board poll.
    await drain(24);
    if (!S.journal) S.fail("driver: no journal stream after init");

    // 2. Open the stalled run first: its detail facts carry the stalled
    // reading, and its pane stream closes when the seed run opens next.
    if (need("openDetail", window.openDetail)) {
      await window.openDetail(F.stallID);
      await drain(24);
      snap("board-card", "detail-facts");
      await window.openDetail(F.runID);
      await drain(24);
    }
    if (!S.output) S.fail("driver: openDetail opened no pane stream");
    snap("pane-tail");
    // The helper rows the pane drew from the served /subagents document
    // (SPEC-045 ### CDT-836 AC1/AC2). The block's rows are the page's own
    // render of that document — the fixture is the lane's only source.
    snap("helpers", "detail-helper-rows");
    snapHelperShape("helper-shape");

    // 3. One journal frame says the journal moved. The fixture board now
    //    carries the new row, and the coalesced refetch paints it (AC10).
    F.setStage("after");
    S.journal.__fire("message", { data: F.journalFrame });
    await drain(24);

    snapRuns("board-frame", "board-rows");
    // 4. A transcript line arrives on the pane's stream (AC10), then a named
    //    session boundary refetches the tail wholesale (M4 coverage).
    S.output.__fire("message", { data: F.lineFrame });
    await drain(8);
    snap("pane-append");
    S.output.__fire("session", { type: "session" });
    await drain(24);
    snap("pane-session");

    // 5. The stream is up, so neither poll is armed (AC11).
    S.publishLedger("poll-ledger-1");

    // 6. The stream drops: both polls return (AC11, return direction).
    S.journal.__fire("error", { type: "error" });
    await drain(24);
    S.publishLedger("poll-ledger-2");

    // 7. Self-check, then the settle marker, last.
    S.selfCheck();
    S.publishLedger("poll-ledger-3");
    document.body.dataset.conformance = "settled";
  }

  run().catch((err) => S.fail("driver: " + (err && err.message ? err.message : String(err))));
})();
