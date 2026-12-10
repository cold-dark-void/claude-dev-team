// CDT-716-C6 driver (SPEC-047 AC10/AC11, ruling r2): the one fixed sequence
// the page is walked through. Every timer in the page is stubbed, so nothing
// here sleeps: the app's own promise chains are drained with microtask turns,
// and each event is delivered by hand. A missing symbol is a harness fault,
// recorded in conformance-error and never a silent throw.
(() => {
  "use strict";

  const S = window.__stubs;
  const F = window.__fixtures;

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
    document.body.appendChild(pre);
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
    document.body.appendChild(pre);
  }

  async function run() {
    // 1. app.js init ran: refreshBoard, armBoardPoll, openJournalStream. The
    //    stub opened the journal stream on construction and the open fires on
    //    a microtask — the turns below let onopen disarm the board poll.
    await drain(24);
    if (!S.journal) S.fail("driver: no journal stream after init");

    // 2. The pane opens: the bounded tail paints, the pane stream opens.
    if (need("openDetail", window.openDetail)) {
      await window.openDetail(F.runID);
      await drain(24);
    }
    if (!S.output) S.fail("driver: openDetail opened no pane stream");
    snap("pane-tail");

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
