// CDT-871 — the Needs-you lane's shared staged harness (SPEC-003 copy-extract).
// Staged-only, like the lane's drivers: test-chief-needs.sh copies this into
// the drive dir and the answer-shot dir and loads it before each driver, so
// the two drivers share one copy of the chiefd answer stub, the tick pump, the
// inbox-row reading, and the pinned reading box. It stands where chiefd
// stands: it answers POST /v1/runs/{run}/answer with the endpoint's own typed
// document (the contract the served block and chief/cdt871_test.go prove
// against real chiefd) and re-serves /v1/runs with the answered row no longer
// needs_operator. It adds no page behaviour: every page move the drivers
// measure runs through the shipped handlers.
(function () {
  "use strict";

  // ticks(n) — n microtask turns, the pump the drivers use to let the page's
  // own promise chains (fetch, refreshBoard, render) settle between readings.
  function ticks(n) {
    var p = Promise.resolve();
    for (var i = 0; i < n; i++) { p = p.then(function () {
      return new Promise(function (res) { Promise.resolve().then(res); });
    }); }
    return p;
  }

  // inboxRows() — the inbox rows as the page marks them: the run id the row's
  // pick carries and the selected mark the card's selection paints.
  function inboxRows() {
    if (window.cdt904QueryAll) {
      var visible = cdt904QueryAll("#inbox-list .inbox-row");
      if (visible.length) {
        return visible.map(function (r) {
          return { run: r.getAttribute("data-mockup-run") || "",
            selected: r.classList.contains("sel") };
        });
      }
    }
    return Array.prototype.map.call(
      document.querySelectorAll("#inbox-list .inbox-row"), function (r) {
        var p = r.querySelector("a.inbox-pick");
        return { run: p ? p.getAttribute("data-run") : "",
          selected: r.getAttribute("data-selected") === "true" };
      });
  }

  // emitReading(id, obj) — the reading's pinned box. The box is off the
  // viewport AND pinned to 1x1 px: a <pre> that carries the whole reading JSON
  // is ~60,000 px wide, and an unpinned one paints a slice of it back across
  // the page (the reading text leaked into a render's header). The lanes read
  // it out of the DOM dump, never off the screen, and a render stays ink-free.
  function emitReading(id, obj) {
    var pre = document.createElement("pre");
    pre.id = id;
    pre.style.cssText = "position:fixed;left:-9999px;top:0;width:1px;height:1px;overflow:hidden";
    pre.textContent = JSON.stringify(obj);
    document.body.appendChild(pre);
  }

  // installChiefdAnswerStub() — the endpoint's own contract, restated at the
  // boundary the stub owns: 400 for an empty ruling and a verb outside the
  // set, 202 for the accepted answer, and a /v1/runs re-read that no longer
  // lists the answered halt.
  var answered = "";
  function installChiefdAnswerStub() {
    var real = window.fetch;
    window.fetch = function (path, opts) {
      var p = String(path);
      var method = (opts && opts.method) || "GET";
      if (method === "POST" && /\/answer$/.test(p)) {
        var body = {};
        try { body = JSON.parse(opts.body); } catch (err) { body = {}; }
        var text = typeof body.text === "string" ? body.text : "";
        var verbs = ["resume", "rework", "stop"];
        answered = decodeURIComponent(p.split("/")[3] || "");
        if (!text || !text.trim()) {
          return Promise.resolve({ ok: false, status: 400, json: function () {
            return Promise.resolve({ error: "chief: invalid input: an answer needs the ruling text" });
          } });
        }
        if (verbs.indexOf(body.verb) < 0) {
          return Promise.resolve({ ok: false, status: 400, json: function () {
            return Promise.resolve({ error: 'chief: invalid input: verb "' + body.verb
              + '" is outside resume|rework|stop' });
          } });
        }
        return Promise.resolve({ ok: true, status: 202, json: function () {
          return Promise.resolve({ run_id: answered, seq: 53601, correction_seq: 53601,
            gate: "plan-approve", decision: "rework", state: "running" });
        } });
      }
      if (p === "/v1/runs" && answered) {
        var doc = JSON.parse(JSON.stringify(window.__fixtures.lookup("/v1/runs")));
        var hit = doc.runs.filter(function (r) { return r.run_id === answered; })[0];
        if (hit) hit.needs_operator = false;
        return Promise.resolve({ ok: true, status: 200, json: function () {
          return Promise.resolve(doc);
        } });
      }
      return real(path, opts);
    };
  }

  window.NNHarness = {
    ticks: ticks,
    inboxRows: inboxRows,
    emitReading: emitReading,
    installChiefdAnswerStub: installChiefdAnswerStub
  };
})();
