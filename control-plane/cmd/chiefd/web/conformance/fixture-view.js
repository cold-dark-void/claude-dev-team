// CDT-714 T3 fixture view (SPEC-048 M10/AC8): the /v1 documents the staged
// live page reads, folded from the recorded journal rows in fixture.json —
// recorded rows only, never an invented one. The folds mirror chiefd's own
// readers for the kinds this window carries: the board row and the detail
// doc (chief/status, chief/detail.go detailOf), the queue slot state
// (queue/ledger.go), and the checks reading, whose flags the window cannot
// assert (no run_progress and no repair rows exist in it). The stream frames
// are the rows themselves. The stub reads window.__fixtures.lookup(path)
// with the query stripped, exactly as the stream harness's stub.js does.
(() => {
  "use strict";

  const conf = window.__conf || {};
  const fx = conf.fixture || {};
  const events = Array.isArray(fx.events) ? fx.events : [];
  const identity = (fx.provenance && fx.provenance.derived) || {};
  const chatRows = (fx.provenance && fx.provenance.chat) || [];
  const transcripts = (fx.provenance && fx.provenance.transcript) || {};
  const HOST_BY_COMMAND = { claude: "claude-code", grok: "grok", omp: "omp" };

  // attemptFromRunID (chief/detail.go): 1 for a plain slug, N for "-r<N>".
  function attemptOf(runID) {
    const i = runID.lastIndexOf("-r");
    if (i < 0) return 1;
    const tail = runID.slice(i + 2);
    const n = parseInt(tail, 10);
    return n >= 2 && String(n) === tail ? n : 1;
  }

  // One fold per run: the replayed board row (journal.State for the kinds
  // the window carries) plus the detail fields detailOf folds onto it.
  function foldRun(rows) {
    const d = { run_id: rows[0].run_id, state: "", stint: 0, halt: null };
    const start = {}; // the newest run_started row's caps and limits
    for (const ev of rows) {
      const p = ev.payload || {};
      if (ev.kind === "run_claimed") {
        d.state = "claimed";
        d.owner = p.owner; d.ticket = p.ticket;
        d.workflow = p.workflow; d.model = p.model;
      } else if (ev.kind === "lease_acquired") {
        d.owner = p.owner;
      } else if (ev.kind === "run_started") {
        d.state = "running";
        start.stall_limit_s = p.stall_limit_s || 0;
        start.wallclock_cap_s = p.wallclock_cap_s || 0;
        start.iteration_cap_s = p.iteration_cap_s || 0;
        if (p.model) d.model = p.model;
      } else if (ev.kind === "stint_started") {
        d.stint = p.stint || d.stint;
      } else if (ev.kind === "heartbeat") {
        d.last_heartbeat_ts = ev.ts;
      } else if (ev.kind === "run_progress") {
        d.last_progress_ts = ev.ts;
        // CDT-763-F2 ruling T5.10: the phase the artboards depict rides the
        // run_progress row (the fixture's phase source; the live chiefd's
        // spool phases are outside the journal, so a live row with no phase
        // records designed drift). stage is the conformance-only fill index
        // (the STAGE_WORDS slot, 0-based) — the fill readers consume it at
        // the theme wave; the field lands now so the source is one row.
        if (p.phase) d.phase = p.phase;
        if (p.stage !== undefined) d.stage = p.stage;
      } else if (ev.kind === "run_halted") {
        d.state = "halted:" + p.reason;
        d.halt = { run_id: d.run_id, seq: ev.seq, reason: p.reason,
          detail: p.detail || "", retry_budget: p.retry_budget || 0,
          retry_remaining: p.retry_remaining || 0, ts: ev.ts, notified: false };
      } else if (ev.kind === "run_completed") {
        d.state = "completed";
      } else if (ev.kind === "run_failed") {
        d.state = "failed";
      } else if (ev.kind === "side_effect") {
        if (p.effect === "slot.grant" && p.outcome) d.slotState = "held";
        if (p.effect === "slot.wait" && !p.outcome) {
          d.slotState = "waiting";
          // The refused grant's host (CDT-721-C5): the slot.wait row's own
          // payload names it, the way the queue ledger's Slot.Host does.
          d.slotHost = p.slot_host || "";
        }
        if (p.effect === "slot.wait" && p.outcome) d.slotState = "";
        if (p.effect === "slot.release") d.slotState = "released";
        if (p.effect === "agent.start" && !p.intent_seq && p.intent
          && (HOST_BY_COMMAND[String(p.intent.command || "")]
            || p.intent.runner === "native")) {
          // The native probe spawns no host CLI: its intent names the
          // runner type, and the board reads that reading (CDT-763-C4
          // ruling D2a, chief/detail.go detailFold).
          d.host = HOST_BY_COMMAND[String(p.intent.command || "")]
            || "native";
          d.attempt = p.intent.attempt || d.attempt || 1;
        }
        if (p.effect === "agent.premise") {
          const raw = p.outcome || p.intent || {};
          if (raw.premise) d.premise = raw.premise;
        }
        if (p.effect === "ticket.title") {
          // CDT-763-C3: the title the workflow's Step 1 journaled — the
          // detail fold's order (chief/detail.go): the outcome closes the
          // effect without naming a title, so the intent's title stands.
          const raw = p.outcome || p.intent || {};
          if (raw.title) d.title = raw.title;
        }
      }
    }
    d.wallclock_cap_s = start.wallclock_cap_s;
    d.iteration_cap_s = start.iteration_cap_s;
    d.stall_limit_s = start.stall_limit_s;
    d.attempt = d.attempt || attemptOf(d.run_id);
    return d;
  }

  // Group the rows by run, in recorded order — the order the board lists.
  const byRun = new Map();
  for (const ev of events) {
    if (!byRun.has(ev.run_id)) byRun.set(ev.run_id, []);
    byRun.get(ev.run_id).push(ev);
  }
  const folded = [];
  for (const rows of byRun.values()) folded.push(foldRun(rows));

  // The board row: the status the board reads, slot state strongest-first
  // (waiting outranks held, per queue.slotState). The detail fields the real
  // /v1/runs rows carry ride along (CDT-763-C12 C3 QA F3): premise (the
  // title-over-premise precedence inboxTitle reads), the attempt number
  // (the `· attempt N` suffix, omitted for a first attempt like the Go
  // `attempt,omitempty` tag), and the refused grant's slot_host (the
  // CDT-721-C5 spawn-slot reading).
  function boardRow(d) {
    const r = { run_id: d.run_id, state: d.state, ticket: d.ticket,
      workflow: d.workflow, model: d.model, owner: d.owner, stint: d.stint,
      last_heartbeat_ts: d.last_heartbeat_ts };
    if (d.host) r.host = d.host;
    if (d.title) r.title = d.title;
    if (d.premise) r.premise = d.premise;
    // The served row's phase (chief.RunStatus.Phase, omitempty) and the
    // conformance-only stage index (T5.10).
    if (d.phase) r.phase = d.phase;
    if (d.stage !== undefined) r.stage = d.stage;
    if (d.attempt > 1) r.attempt = d.attempt;
    if (d.halt) r.halt = d.halt;
    if (d.slotState) r.slot = d.slotState;
    if (d.slotState === "waiting" && d.slotHost) r.slot_host = d.slotHost;
    // The host rule chiefd serves (chief.go: a run that waits for a spawn
    // slot has no start record yet, so the refused grant's host stands in).
    // The staged fold left it out, so the queued row wore no host chip and
    // the Console's host cell stayed empty where runs.html:17 and
    // console.html draw the host (CDT-763-F2 QA F4).
    if (!r.host && d.slotState === "waiting" && d.slotHost) r.host = d.slotHost;
    // The resume route (CDT-763-F2 QA F3): chiefd's /v1/runs answers with
    // chief.Details() (chief/api.go), so a real board row carries
    // resume_supported (chief/detail.go reads it off the host). A hosted run
    // has a route; the staged row says the same, or every board-row surface
    // drops Resume and the needs pane prints the no-route tag.
    if (d.host) r.resume_supported = true;
    return r;
  }

  // The detail doc: the board row plus detailOf's folds (the host the start
  // record names, the newest agent.premise row's premise, the title the
  // ticket.title rows name, the attempt the run id names, the caps the
  // run_started row journals).
  function detailRow(d) {
    const r = Object.assign(boardRow(d), {
      premise: d.premise || "", host: d.host || "",
      attempt: d.attempt, resume_supported: d.host ? true : false,
      wallclock_cap_s: d.wallclock_cap_s, iteration_cap_s: d.iteration_cap_s
    });
    if (d.title) r.title = d.title;
    return r;
  }

  const docs = {
    "/v1/runs": { runs: folded.map(boardRow) },
    "/v1/halts": { halts: folded.filter((d) => d.halt).map((d) => d.halt) },
    "/v1/queue": { slots: folded.filter((d) => d.slotState).map((d) => ({
      run_id: d.run_id, runner: d.run_id, state: d.slotState,
      model: d.model || "", grant_key: d.model || "", host_cap: 1 })) },
    "/v1/checks": { checks: folded.map((d) => ({ run_id: d.run_id,
      state: d.state, stalled: false, no_progress: false,
      last_progress_ts: d.last_progress_ts || "", repairs: 0 })) },
    "/v1/graph": conf.graph || { vertices: [], edges: [] },
    "/v1/version": identity.version || {},
    "/v1/model": identity.model_default || {},
    // The thread the journal records (CDT-753-C6): the chat rows the fixture
    // carries, in the order the operator's screen shows them. chiefd proper
    // serves no /v1/chat — the thread is the page's own session — so this key
    // exists only for the staged page.
    "/v1/chat": { messages: chatRows }
  };

  window.__fixtures = {
    runID: (fx.provenance && fx.provenance.pick) || "",
    lookup(url) {
      const runDoc = /^\/v1\/runs\/([^/]+)(\/events|\/output)?$/.exec(url);
      if (runDoc) {
        const rows = byRun.get(decodeURIComponent(runDoc[1]));
        if (!rows) return undefined;
        if (runDoc[2] === "/events") {
          return { run_id: runDoc[1], events: rows };
        }
        if (runDoc[2] === "/output") {
          // The tail reads the host's transcript, outside the journal. The
          // fixture carries the transcript the artboard's tail shows in
          // provenance.transcript, keyed by run; a run with none answers the
          // empty tail the API serves.
          const t = transcripts[runDoc[1]];
          if (t) {
            return { host: t.host || "", lines: t.lines || [],
              truncated: !!t.truncated };
          }
          return { host: "", lines: [], truncated: false };
        }
        return detailRow(folded.find((d) => d.run_id === runDoc[1]));
      }
      return Object.prototype.hasOwnProperty.call(docs, url) ? docs[url] : undefined;
    }
  };

  // seam:typed-string begin
  // The typed string the Palette artboard's input carries (CDT-753-C6 wave 5b
  // ruling Q1, CDT-759 defdcc8b): the seam types provenance.palette_query, so
  // the staged ticket group answers the same rows the board draws.
  //
  // Ordering (CDT-753-C6-17): the page's own openPalette() clears the field on
  // open and refreshBoard() repaints an open palette on its cadence, so writing
  // the string once after one open is a claim about who writes last. The seam is
  // a standing guarantee instead: it re-asserts the string on every mutation of
  // the overlay, and a write is confirmed only by the page's own filter — the
  // field carries the string and every ticket chip the overlay lists answers it.
  // A confirmed overlay sets body[data-palette-seam]="typed"; the driver's
  // settle flag (body[data-conf-done], which measure.js sets with the
  // measurement) is the read time, and an unfiltered palette at that moment is
  // a fault on the page's own fault channel, never a silent row delta.
  const paletteQuery = (fx.provenance && fx.provenance.palette_query) || "";
  if (conf.screen === "Palette" && paletteQuery) {
    const backdrop = document.getElementById("palette-backdrop");
    const input = document.getElementById("palette-input");
    if (!backdrop || !input) {
      // A seam with no target is a harness fault, never a silent skip.
      const pre = document.createElement("pre");
      pre.id = "conformance-error";
      pre.textContent = "seam: the staged page carries no palette backdrop or field";
      document.body.appendChild(pre);
    } else {
      const q = paletteQuery.trim().toLowerCase();
      const fault = (text) => {
        const seen = document.getElementById("conformance-error");
        const pre = seen || document.createElement("pre");
        if (!seen) pre.id = "conformance-error";
        pre.textContent = seen && seen.textContent ? seen.textContent + "; " + text : text;
        if (!seen) document.body.appendChild(pre);
      };
      // The filter, restated from paletteMatches (app.js): every ticket chip's
      // own words carry the string, and the field carries it.
      const chips = () => Array.from(backdrop.querySelectorAll('[data-conf="palette-item"]'));
      const filtered = () => !backdrop.hidden
        && input.value.trim().toLowerCase() === q
        && chips().length > 0
        && chips().every((c) => c.textContent.trim().toLowerCase().includes(q));
      const confirm = () => {
        if (filtered()) document.body.dataset.paletteSeam = "typed";
        else delete document.body.dataset.paletteSeam;
      };
      // A standing observer needs a ceiling: a field the page keeps clearing
      // past the budget is a fault the read-time assertion names, never a
      // repaint loop.
      const WRITE_BUDGET = 24;
      let writes = 0;
      new MutationObserver(() => {
        if (!backdrop.hidden && input.value !== paletteQuery
            && writes < WRITE_BUDGET) {
          writes += 1;
          input.value = paletteQuery;
          if (typeof window.renderPalette === "function") window.renderPalette();
        }
        confirm();
      }).observe(backdrop, { attributes: true, attributeFilter: ["hidden"],
        childList: true, subtree: true, characterData: true });
      new MutationObserver(() => {
        if (!document.body.dataset.confDone) return;
        if (filtered()) return;
        fault('seam: the measured palette is not the typed filter "' + paletteQuery
          + '" (field="' + input.value + '", chips=' + chips().length
          + ', open=' + (backdrop.hidden ? "no" : "yes") + ")");
      }).observe(document.body, { attributes: true, attributeFilter: ["data-conf-done"] });
      confirm();
    }
  }
  // seam:typed-string end
})();
