// CDT-904 AC15 (SPEC-064 ### CDT-904): the live-snapshot reader. The staged page
// reads the committed live chiefd responses in conformance/live/snapshot.json,
// served through the harness's own fetch, offline — no chiefd, no network.
//
// The document map is keyed by the served path exactly as the page asks for it,
// query included, so `/v1/runs?digest=today` answers the digest reading and
// `/v1/runs` the plain board reading. The stream lane's stub answers the query
// away (it strips it), and the two documents are two different served folds, so
// this reader keeps the query and installs its own fetch over the stub's.
//
// Three scenarios answer the first-read states SPEC-064 AC2 names, and the
// lane drives them through the page's own reads:
//   served  (the default) the snapshot, as recorded;
//   empty   every collection empty — the served absence, speakable;
//   fail    the board reads answer 500 — the named error state;
//   flight  the board reads answer after __conf.delay ms, so a dump taken
//           inside the delay catches the in-flight DOM;
//   stale   the checks read rewrites the live run's progress stamp in memory,
//           leaving its heartbeat fresh so last-output and age sources diverge;
//   missing the checks read clears the live run's progress stamp so the row
//           keeps its stint and omits the last-output clause;
//   showall the page driver clicks Today's "Show all" link before reading.
// Nothing here invents a document: an unknown path answers 404, the way the
// live chiefd answers GET /v1/chat (the snapshot's provenance records it).
(() => {
  "use strict";

  const conf = window.__conf || {};
  const live = conf.live || {};
  const docs = live.docs || {};
  const scenario = conf.scenario || "served";
  const delay = Number(conf.delay) > 0 ? Number(conf.delay) : 0;
  // The native timer the flight scenario sleeps on: the stream stub replaces
  // setTimeout with a fire-now stub, so conf-boot.js captures the real one
  // before the stub loads.
  const native = window.__liveNative || window;

  // The reads the page's boot makes; the fail and flight scenarios act on these.
  const BOARD_READS = ["/v1/runs", "/v1/halts", "/v1/queue", "/v1/checks",
    "/v1/runs?digest=today"];
  // CDT-904 AC2: the run detail is a first read of its own — the wildcard
  // `/v1/runs/{id}` joins the delayed and failed set so the overlay's in-flight
  // DOM and its named failure are provable offline, the way the board's are.
  const DETAIL_READ = /^\/v1\/runs\/[^/?#]+$/;

  function actedOn(named) {
    return BOARD_READS.indexOf(named) >= 0 || DETAIL_READ.test(named);
  }

  function response(status, doc) {
    return { ok: status < 400, status: status, json: () => Promise.resolve(doc) };
  }

  // emptyDoc is the served absence in chiefd's own shapes: the same document
  // with its collection emptied.
  function emptyDoc(path, doc) {
    if (Array.isArray(doc.runs)) return { runs: [] };
    if (Array.isArray(doc.halts)) return { halts: [] };
    if (Array.isArray(doc.slots)) return { slots: [] };
    if (Array.isArray(doc.checks)) return { checks: [] };
    if (Array.isArray(doc.tickets)) return { tickets: [] };
    return doc;
  }

  function staleChecks(doc, scenario) {
    if (!doc || !Array.isArray(doc.checks)) return doc;
    return Object.assign({}, doc, { checks: doc.checks.map((c) => {
      if (c.run_id === "CDT-904-r3") {
        return Object.assign({}, c, { last_progress_ts: scenario === "missing"
          ? "" : "2026-12-29T19:00:00Z" });
      }
      return c;
    }) });
  }

  function lookup(path) {
    const named = String(path).split("#")[0];
    let decoded;
    try { decoded = decodeURIComponent(named); } catch (err) { decoded = named; }
    let key = decoded;
    let doc = docs[key];
    if (!Object.prototype.hasOwnProperty.call(docs, key)) {
      // The recording holds the unbounded output GET. The page asks for the
      // same transcript with the API's line bound, so answer only that exact
      // bounded shape and apply chiefd's 200/1000 line bounds to the recording.
      const bounded = decoded.match(/^(\/v1\/runs\/[^/?#]+\/output)\?lines=([0-9]+)$/);
      if (!bounded || !Object.prototype.hasOwnProperty.call(docs, bounded[1])) return undefined;
      key = bounded[1];
      doc = docs[key];
      const bound = Math.min(Number(bounded[2]) || 200, 1000);
      const lines = Array.isArray(doc.lines) ? doc.lines : [];
      if (lines.length > bound) {
        doc = Object.assign({}, doc, { lines: lines.slice(-bound), truncated: true });
      }
    }
    if ((scenario === "stale" || scenario === "missing") && key === "/v1/checks")
      doc = staleChecks(doc, scenario);
    return scenario === "empty" ? emptyDoc(key, doc) : doc;
  }

  window.fetch = function (path, opts) {
    const named = String(path);
    if (opts && opts.method && opts.method !== "GET") {
      // A snapshot is a record of GETs. The lane renders; it posts nothing.
      return Promise.resolve(response(405, { error: "the snapshot answers GET only" }));
    }
    const doc = lookup(named);
    if (doc === undefined) return Promise.resolve(response(404, null));
    if (scenario === "fail" && actedOn(named)) {
      return Promise.resolve(response(500, null));
    }
    if (delay > 0 && actedOn(named)) {
      return new Promise((done) => {
        native.setTimeout(() => done(response(200, doc)), delay);
      });
    }
    return Promise.resolve(response(200, doc));
  };

  window.__live = {
    provenance: live.provenance || {},
    scenario: scenario,
    delay: delay,
    lookup: lookup,
    paths: Object.keys(docs)
  };
})();
