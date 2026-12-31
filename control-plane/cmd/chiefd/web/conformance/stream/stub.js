// CDT-716-C6 stubs (SPEC-047 M11): EventSource, fetch, and the timers, so the
// real page runs from local files with no network and no wall clock. Nothing
// here sleeps, retries, or reads the network: an interval never fires, a
// timeout fires once and eagerly, and a fetch answers from fixtures.js.
// The staging step loads this file before app.js.
(() => {
  "use strict";

  const streams = [];
  const openStreams = () => streams.filter((es) => !es.closed);
  const unmatched = [];
  const live = new Map();
  const ledger = {
    arm: [], clear: [], board_armed: false, output_armed: false, streams: 0
  };
  let nextId = 1;

  // The mockup port marks every non-script body child present at app.js load
  // as legacy and preserves it across mount(). Keep all harness witnesses in
  // one hidden host so screen re-paints cannot delete them (CDT-791 AC1).
  const witnessHost = document.createElement("div");
  witnessHost.id = "conformance-witness";
  witnessHost.hidden = true;
  document.body.appendChild(witnessHost);

  const stubs = {
    journal: null, output: null, streams: streams, ledger: ledger,
    unmatched: unmatched, publishLedger: publishLedger, selfCheck: selfCheck,
    fail: fail
  };

  // C5's pinned cadences are the tags the AC11 ledger reads.
  const tagFor = (ms) => (ms === 5000 ? "board" : ms === 2000 ? "output" : "coalesce");

  function write(id, text) {
    let pre = document.getElementById(id);
    if (!pre) {
      pre = document.createElement("pre");
      pre.id = id;
      witnessHost.appendChild(pre);
    }
    pre.textContent = text;
  }

  // A harness fault, never a skip: its presence fails the run (ruling r4).
  function fail(text) {
    const seen = document.getElementById("conformance-error");
    write("conformance-error", seen && seen.textContent ? seen.textContent + "; " + text : text);
  }

  // The stub calls the page's own handlers, so the stub reports their faults.
  // A throw that only reaches `unhandledrejection` is invisible here: Blink
  // dispatches that event in a task after the load event and `--dump-dom`
  // serializes at load, so the page faults in peace. Every callback the stub
  // invokes runs through this guard and lands in the fail-loudly channel.
  function guard(label, fn, self, ev) {
    try {
      fn.call(self, ev);
    } catch (err) {
      fail(label + ": " + (err && err.message ? err.message : String(err)));
    }
  }

  function armed(tag) {
    return ledger.arm.some((a) => a.kind === "interval" && a.tag === tag
      && !ledger.clear.some((c) => c.id === a.id));
  }

  // One JSON document, published twice: the rolling `poll-ledger` and the
  // named snapshot the driver asks for (ruling r3).
  function publishLedger(id) {
    ledger.streams = openStreams().length;
    ledger.board_armed = armed("board");
    ledger.output_armed = armed("output");
    const json = JSON.stringify(ledger);
    write("poll-ledger", json);
    if (id) write(id, json);
  }

  function selfCheck() {
    const problems = [];
    const open = openStreams().length;
    if (open !== 2) {
      problems.push("streams=" + open + ", want the journal's one and the pane's one");
    }
    if (!stubs.journal || !stubs.output) {
      problems.push("no journal stream or no pane stream was constructed");
    }
    if (unmatched.length) {
      problems.push("unmatched fixtures: " + unmatched.join(", "));
    }
    if (problems.length) fail(problems.join("; "));
  }

  // CDT-753-C6: the fixture names the instant its rows depict
  // (provenance.clock). The ages, the day part, and the console clock read
  // the wall clock, so the stub pins it to that instant: the page prints the
  // same words on every run, on every day. Date.parse and new Date(ts) keep
  // reading the rows, and the real Date stays the prototype, so
  // `value instanceof Date` holds. The stream lane carries no fixture, so it
  // keeps the real clock.
  const boot = window.__conf || {};
  const clock = (boot.fixture && boot.fixture.provenance
    && boot.fixture.provenance.clock) || "";
  if (clock && !Number.isNaN(Date.parse(clock))) {
    const pin = Date.parse(clock);
    const RealDate = Date;
    class PinnedDate extends RealDate {
      constructor(...args) {
        super(...(args.length ? args : [pin]));
      }

      static now() {
        return pin;
      }
    }
    window.Date = PinnedDate;
  }

  // --- The timers: one ledger, no clock ---------------------------------
  window.setTimeout = function (fn, ms) {
    const id = nextId++;
    const tag = tagFor(ms);
    ledger.arm.push({ kind: "timeout", ms: ms, tag: tag, id: id });
    ledger.clear.push({ kind: "timeout", tag: tag, id: id, fired: true });
    guard("page timeout handler", fn, window);
    return id;
  };
  window.setInterval = function (fn, ms) {
    const id = nextId++;
    const tag = tagFor(ms);
    ledger.arm.push({ kind: "interval", ms: ms, tag: tag, id: id });
    live.set(id, tag);
    return id;
  };
  window.clearInterval = function (id) {
    ledger.clear.push({ kind: "interval", tag: live.get(id) || "unknown", id: id });
    live.delete(id);
  };
  window.clearTimeout = function (id) {
    ledger.clear.push({ kind: "timeout", tag: live.get(id) || "unknown", id: id });
  };

  // --- fetch: one fixture read, resolved synchronously ------------------
  function response(status, doc) {
    return { ok: status < 400, status: status, json: () => Promise.resolve(doc) };
  }
  window.fetch = function (path) {
    const named = String(path);
    const doc = window.__fixtures.lookup(named.split("?")[0]);
    if (doc === undefined) {
      unmatched.push(named);
      return Promise.resolve(response(404, null));
    }
    return Promise.resolve(response(200, doc));
  };

  // --- EventSource: property handlers, listeners, close, __fire ---------
  // readyState exists at 0 only: app.js must never read it (C5 pinned), and
  // a page that does is caught by the harness, never by a silent throw.
  function StubEventSource(url) {
    const es = this;
    es.url = url;
    es.readyState = 0;
    es.closed = false;
    es.listeners = {};
    streams.push(es);
    if (url === "/v1/stream") stubs.journal = es;
    else stubs.output = es;
    // The stream opens on construction. app.js assigns onopen after the
    // constructor returns, so the open rides the next microtask (carry 2).
    Promise.resolve().then(() => es.__fire("open", { type: "open" }));
  }
  StubEventSource.prototype.addEventListener = function (type, fn) {
    const list = this.listeners[type] || (this.listeners[type] = []);
    list.push(fn);
  };
  StubEventSource.prototype.close = function () {
    this.closed = true;
  };
  StubEventSource.prototype.__fire = function (type, ev) {
    const handler = this["on" + type];
    if (typeof handler === "function") guard("stream " + type + " handler", handler, this, ev);
    const list = this.listeners[type] || [];
    for (const fn of list) guard("stream " + type + " listener", fn, this, ev);
  };
  window.EventSource = StubEventSource;

  // A throw inside the page's own handler must not vanish: the stub fires
  // `open` from a microtask, so a fault in app.js's onopen (and pollsDisarm
  // behind it) rejects a promise nobody awaits. Both traps feed the
  // fail-loudly channel, so the suite fails instead of passing on thin air.
  window.addEventListener("unhandledrejection", (ev) => {
    const why = ev && ev.reason ? (ev.reason.message || ev.reason) : "unknown";
    fail("unhandled rejection: " + why);
  });
  window.onerror = (message) => {
    fail("uncaught error: " + message);
  };

  window.__stubs = stubs;
})();
