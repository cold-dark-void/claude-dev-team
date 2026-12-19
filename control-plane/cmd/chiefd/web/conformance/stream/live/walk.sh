#!/usr/bin/env bash
# CDT-716-C7 — QA verification walk of all six views, live (SPEC-047
# AC1/AC3/AC10/AC11 in the field). The only environment with genuine cadence:
# the real index.html + app.js run in Chromium over http, served by the walk's
# own proxy, against a real chiefd, in ONE container (SPEC-047 AC12's pinned
# image and flags). Stubs own nothing here: real EventSource, real fetch, real
# setTimeout/setInterval.
#
# Witnesses are the page's own records: a staged-copy-only script (witness.js,
# written by this walk into the staged tree — never into the checkout) wraps
# the EventSource constructor the page builds its streams with and puts a
# MutationObserver on each view's container, then fetches
# /witness?name=…&ts=Date.now()&text=… on the proxy.
# The proxy request log is the witness log and the AC11 cadence observable, on
# the same container clock the page stamps.
#
# Usage: bash control-plane/cmd/chiefd/web/conformance/stream/live/walk.sh
# Exit: 0 = every AC line ok; 1 = the pinned image is absent, the pre-flight
#       probe halted the lane (SPEC-049 M4), a gate failed, or any AC line
#       FAILs.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
CONF=$(CDPATH= cd -- "$HERE/../.." && pwd)
WEB=$(CDPATH= cd -- "$HERE/../../.." && pwd)
PLANE=$(CDPATH= cd -- "$WEB/../../.." && pwd)
IMAGE=chief-conformance:cdt-714

# AC12: fail closed, naming the image, before anything is built.
if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  echo "FAIL: chief-conformance:cdt-714 image is absent — the live lane cannot run (AC12)" >&2
  exit 1
fi

# SPEC-049 M1/M2: the lane stages into the repo's fixed, reused folder. Both
# mounted host paths ($STAGED and $STAGED/out) must not change between runs,
# so the lane clears the contents at the start of each run and never deletes
# the folder itself. The start-of-run clear replaces the old exit trap: the
# lane leaves its tree behind, and there is nothing to remove on exit.
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
if [ -z "$ROOT" ]; then
  echo "FAIL: no git checkout at $HERE — the lane cannot resolve .cache/docker-io (SPEC-049 M2)" >&2
  exit 1
fi
STAGED="$ROOT/.cache/docker-io/walk"
if ! mkdir -p "$STAGED"; then
  echo "FAIL: cannot create the staged lane $STAGED" >&2
  exit 1
fi
if ! find "$STAGED" -mindepth 1 -maxdepth 1 -exec rm -rf {} +; then
  echo "FAIL: cannot clear the staged lane $STAGED" >&2
  exit 1
fi
# KEEP=1 copies the witness log out to $TMPDIR for post-mortem. The staged
# lane itself now lives at a fixed path, so it is there on every run.
KEEP=${KEEP:-0}
if ! mkdir -p "$STAGED/bin" "$STAGED/web" "$STAGED/out"; then
  echo "FAIL: cannot create the staged lane under $STAGED" >&2
  exit 1
fi

# The static binaries (the container ships no toolchain): chiefd is the
# product, the other three are this walk's helpers.
build() { ( cd "$PLANE" && CGO_ENABLED=0 GOOS=linux go build -o "$STAGED/bin/$1" "./$2" ); }
build chiefd ./cmd/chiefd || { echo "FAIL: chiefd build" >&2; exit 1; }
build seed ./cmd/chiefd/web/conformance/stream/live/seed || { echo "FAIL: seed build" >&2; exit 1; }
build ssecat ./cmd/chiefd/web/conformance/stream/live/ssecat || { echo "FAIL: ssecat build" >&2; exit 1; }
build proxy ./cmd/chiefd/web/conformance/stream/live/proxy || { echo "FAIL: proxy build" >&2; exit 1; }

# The staged page: C6's rewrite (the server's /static/ paths become the
# proxy's roots) plus the walk's witness script. The checkout is untouched.
cp "$WEB/index.html" "$WEB/app.js" "$WEB/style.css" "$WEB/halt-question.js" "$STAGED/web/"
cp -r "$WEB/fonts" "$STAGED/web/fonts"
# witness.js is injected BEFORE app.js: app.js opens the journal stream at
# parse time, so the wrap has to exist first.
sed -e 's#src="/static/app.js"#src="witness.js"></script><script src="app.js"#' \
    -e 's#src="/static/halt-question.js"#src="halt-question.js"#' \
    -e 's#href="/static/style.css"#href="style.css"#' \
    -e 's#"/static/fonts/#"/fonts/#g' \
    "$WEB/index.html" > "$STAGED/web/index.html"
sed -e 's#"/static/fonts/#"/fonts/#g' "$WEB/style.css" > "$STAGED/web/style.css"

cat > "$STAGED/web/witness.js" <<'SNIP'
// The walk's staged-only witness snippet: it listens to the page's own streams
// and observes each view's container, then records {name, Date.now(), text} in
// the proxy's log. It adds no behaviour the page has to have.
// It loads BEFORE app.js: app.js builds the journal EventSource at parse time,
// and its bindings are script-scope (let), so the walk wraps the constructor.
(function () {
  "use strict";
  var PAGE = (new URLSearchParams(location.search).get("page")) || "anon";
  var last = {};
  var post = function (name, text, force) {
    var t = String(text).replace(/\s+/g, " ").trim().slice(0, 1200);
    var now = Date.now();
    if (!force && last[name] && now - last[name] < 250) return;
    last[name] = now;
    try {
      fetch("/witness?name=" + encodeURIComponent(name) + "&ts=" + now +
        "&page=" + PAGE + "&text=" + encodeURIComponent(t), { cache: "no-store" });
    } catch (e) { /* the walk reads the log, never the answer */ }
  };
  // A page fault is a harness finding, never a silent one.
  window.addEventListener("error", function (e) {
    post("jserror", e.message + " @" + (e.filename || "?") + ":" + e.lineno, true);
  });
  // The page's render path is async: a rejection there leaves the DOM stale.
  window.addEventListener("unhandledrejection", function (e) {
    var r = e && e.reason;
    post("jsreject", String((r && r.stack) || (r && r.message) || r).slice(0, 300), true);
  });
  // Every read the page makes, with its status: the render path's input.
  var realFetch = window.fetch;
  window.fetch = function (input, init) {
    var url = (typeof input === "string") ? input : ((input && input.url) || "?");
    return realFetch.call(window, input, init).then(function (res) {
      if (!res.ok) { post("fetch-bad", url + " " + res.status, true); }
      return res;
    }, function (err) {
      post("fetch-fail", url + " " + String(err), true);
      throw err;
    });
  };
  var txt = function (id) {
    var n = document.getElementById(id);
    return n ? n.textContent : "MISSING " + id;
  };
  // The rows' own run ids (the `data-run` each row wears). The row's visible
  // id cell renders the ticket slug since the CDT-763-C5 re-skin (runKey =
  // r.ticket || "probe"), so a run id is no longer a fact a view prints —
  // the witnesses read the attribute instead (CDT-792), deterministically
  // under the board markup.
  var runsOf = function (n) {
    var ids = [];
    var rows = n.querySelectorAll("[data-run]");
    for (var i = 0; i < rows.length && i < 40; i += 1) {
      ids.push(rows[i].getAttribute("data-run"));
    }
    return ids.length ? "runs=" + ids.join(",") + " " : "";
  };
  // The pane view's own root: #detail is the run page the row opens, and its
  // text carries the transcript and the output meta line.
  // CDT-868 AC1/AC5: the three runs surfaces are modes of one page, and the
  // Console's #ticket-groups list leaves the page, so the walk witnesses the
  // three mode hosts, the Today page, the inbox, and the pane.
  var VIEWS = [["board", "board-rows"], ["kanban", "kanban-columns"],
    ["timeline", "timeline-lanes"], ["summary", "view-summary"],
    ["triage", "triage"], ["runs", "runs-body"],
    ["pane", "detail"], ["pane-out", "detail-output"]];
  // The detail pane's own visibility, witnessed: a view change closes it.
  var det = document.getElementById("detail");
  if (det) {
    new MutationObserver(function () { post("detail-state", "hidden=" + det.hidden, true); })
      .observe(det, { attributes: true, attributeFilter: ["hidden"] });
  }
  // CDT-868 AC1: a Runs mode is the page's own state, so the witness names a
  // place as view/mode and watches both attributes.
  var placeOf = function () {
    var view = document.body.dataset.view || "?";
    if (view === "runs") view += "/" + (document.body.dataset.runsMode || "?");
    return view;
  };
  new MutationObserver(function () {
    post("body-view", placeOf(), true);
  }).observe(document.body, {
    attributes: true, attributeFilter: ["data-view", "data-runs-mode"],
  });
  VIEWS.forEach(function (v) {
    var n = document.getElementById(v[1]);
    if (n) {
      new MutationObserver(function () { post(v[0], runsOf(n) + txt(v[1])); })
        .observe(n, { childList: true, characterData: true, subtree: true });
    }
  });
  // Stream state, page-stamped. The page owns EventSource; the walk wraps it
  // and listens, so app.js needs to expose no global.
  var state = { journal: "none", output: "none" };
  var RealES = window.EventSource;
  var protoAdd = RealES.prototype.addEventListener;
  var frame = function (key, type, ev) {
    var d = (ev && typeof ev.data === "string") ? ev.data : "";
    var seq = "";
    try {
      var o = JSON.parse(d);
      if (o && o.seq !== undefined) { seq = " seq=" + o.seq; }
    } catch (e) { d = d.slice(0, 120); }
    post("frame-" + key, type + " id=" + ((ev && ev.lastEventId) || "") + seq, true);
    if (seq) { post("journal-seq", seq.slice(5), true); }
  };
  var pageEvent = function (key, k) {
    state[key] = (k === "open") ? "open" : "error";
    post("es-" + key, state[key], true);
    if (k === "open" && key === "journal") {
      if (!document.body.dataset.streamOpenTs) {
        document.body.dataset.streamOpenTs = String(Date.now());
      }
      // Every open is posted, ts = this open; the text keeps the first one.
      post("stream-open", document.body.dataset.streamOpenTs, true);
    }
  };
  var wrapES = function (es, key) {
    es.addEventListener = function (type, fn, opts) {
      protoAdd.call(es, type, function (ev) { frame(key, type, ev); });
      return protoAdd.call(es, type, fn, opts);
    };
    var closer = es.close;
    es.close = function () {
      state[key] = "closed";
      post("es-" + key, "closed", true);
      return closer.call(es);
    };
    ["open", "message", "error"].forEach(function (k) {
      var prev = null;
      Object.defineProperty(es, "on" + k, {
        configurable: true,
        get: function () { return prev; },
        set: function (fn) {
          prev = fn;
          protoAdd.call(es, k, function (ev) {
            pageEvent(key, k);
            if (typeof prev === "function") {
              try { prev.call(es, ev); }
              catch (x) { post("jserror", key + " " + k + ": " + x, true); }
            }
            frame(key, k, ev);
          });
        }
      });
    });
  };
  var ES = function (url, cfg) {
    var es = (cfg === undefined) ? new RealES(url) : new RealES(url, cfg);
    var key = String(url).indexOf("/output/") >= 0 ? "output" : "journal";
    wrapES(es, key);
    post("es-new", key + " " + url, true);
    return es;
  };
  ES.prototype = RealES.prototype;
  ES.CONNECTING = RealES.CONNECTING; ES.OPEN = RealES.OPEN; ES.CLOSED = RealES.CLOSED;
  window.EventSource = ES;
  // The status beacon: the pane's stream state, page-stamped.
  setInterval(function () {
    post("es-state", "journal=" + state.journal + " output=" + state.output, true);
  }, 500);
  post("page-ready", txt("board-rows"), true);
  var q = new URLSearchParams(location.search);
  // The page navigates through its own nav button: a view renders when it is
  // shown, so the walk asks for the view the way an operator does. The
  // snippet loads before app.js binds its listeners, so the click retries
  // until the page's own data-view answers (CDT-792: since CDT-788 the
  // landing view is the Active board and the Console's run list renders only
  // while its view is shown — a single early click is lost).
  var view = q.get("view");
  // CDT-867 AC1/AC3: the rail is four rows and a Runs view mode rides one path,
  // so the walk asks for a Runs mode the way an operator does — the Runs row,
  // then that mode's own tab. Both maps and the mode tabs are the page's own
  // (app.js publishes RAIL_ROW_ID and RUNS_MODE_KEYS on window and builds the
  // head's parts — Copy-extract), and this snippet loads before app.js, so
  // every lookup happens at click time and the walk ships no copy of the
  // shell's shape. (CDT-792: a view renders only while it is shown, and a
  // single early click is lost, so the click retries.)
  var shellMaps = function () {
    return (window.RAIL_ROW_ID && window.RUNS_MODE_PATHS)
      ? { nav: window.RAIL_ROW_ID, tab: window.RUNS_MODE_PATHS }
      : null;
  };
  // "runs/board" is the one Runs page in its board mode; a plain word is a
  // rail view. Both halves come from the page's own tables.
  var viewBase = view.split("/")[0];
  var viewMode = view.indexOf("/") > 0 ? view.split("/")[1] : "";
  var askView = function () {
    if (!view) return;
    var maps = shellMaps();
    if (!maps) return;
    var nav = document.getElementById(maps.nav[viewBase] || ("nav-" + viewBase));
    if (nav) { nav.click(); }
    var tab = (viewMode && Object.prototype.hasOwnProperty.call(maps.tab, viewMode))
      ? document.querySelector('[data-runs-modes] [data-runs-mode="' + viewMode + '"]')
      : null;
    // A mode tab is an anchor: click it only once the page's own router is
    // painting (the Runs page answers the rail click), so an early click can
    // never become a real navigation that rewrites the walk's own query.
    if (tab && document.body.dataset.view === "runs") { tab.click(); }
  };
  if (view) {
    var navTries = 0;
    var navClick = function () {
      // The pane page's own flow takes over the moment the pane shows: a
      // later nav click is how the page closes its own detail pane
      // (SPEC-045), so a pane page's retry stops on the pane, not on the
      // view — the view reads "detail" between the row click and the settle
      // (CDT-792).
      if (placeOf() === view || view === "runs" && placeOf().indexOf("runs/") === 0 ||
          (q.get("pane") === "1" && !document.getElementById("detail").hidden)) {
        return;
      }
      askView();
      post("nav", view, true);
      if (++navTries < 150) { setTimeout(navClick, 100); }
    };
    askView();
    setTimeout(navClick, 100);
    // A view renders when it is shown. renav=1 asks for the view on a 400 ms
    // cadence (the operator coming back). The pane page never re-navigates:
    // navigating away is how a page closes its own detail pane.
    if (q.get("renav") === "1" && q.get("pane") !== "1") {
      setInterval(askView, 400);
    }
  }
  // filter=all asks the page's own All tab. The fresh-page check after the
  // restart replays history the Active default leaves out (a run the walk
  // completed: CDT-788's Active default), so the check reads the history the
  // operator reaches with the page's own All chip (CDT-792). The snippet
  // loads before app.js binds the chip's listener, so the click retries
  // until the chip's own aria-pressed answers.
  if (q.get("filter") === "all") {
    var allBtn = document.getElementById("runs-filter-all");
    var filterTries = 0;
    var filterClick = function () {
      if (!allBtn) return;
      if (allBtn.getAttribute("aria-pressed") === "true") return;
      allBtn.click();
      post("filter", "all", true);
      if (++filterTries < 150) { setTimeout(filterClick, 100); }
    };
    filterClick();
  }
  // The pane opens through the page's own row click (SPEC-045's path).
  if (q.get("pane") === "1" && q.get("run")) {
    var tries = 0;
    var clickRow = function () {
      // The run list's own pick link (aria-controls="detail") is the page's
      // path to the run page; a board row opens the drawer instead. CDT-717
      // moved the row pick from a button to a real anchor (SPEC-050 D4) — the
      // driver follows it (CDT-811 AC5's recorded re-pin).
      // CDT-867 AC1: the pane page lands on a Runs mode, and the timeline's
      // lane is the shell's plain anchor to the run page — the pane these
      // witnesses read. (The board's own row answers the drawer, CDT-698-C4,
      // and the console view left with the seven-item rail; its run-pick list
      // stays read as the fallback it was before the shell — CDT-717 moved the
      // row pick to a real anchor, SPEC-050 D4, CDT-811 AC5's re-pin.)
      // Rows render on every paint of their view, hidden ones included, so the
      // walk waits for the page's own router to show the view it asked for:
      // the snippet loads before app.js binds its click listeners, and an
      // un-prevented anchor click is a real navigation that drops the walk's
      // page identity.
      if (placeOf() !== (view || "runs/timeline")) {
        if (++tries < 150) { setTimeout(clickRow, 100); return; }
        post("pane-miss", q.get("run") + " view=" + placeOf(), true);
        return;
      }
      // CDT-868 AC5: the console's run-pick list is gone with the page, so the
      // timeline lane is the one plain anchor to the run page.
      var host = document.getElementById("timeline-lanes");
      var rows = host ? host.querySelectorAll("a.timeline-lane[data-run]") : [];
      for (var i = 0; i < rows.length; i++) {
        if (rows[i].getAttribute("data-run") === q.get("run")) {
          rows[i].click();
          post("pane-open", q.get("run"), true);
          // One probe of the pane's own state, 2 s after the click: the detail
          // view's content, read from the page.
          setTimeout(function () {
            post("pane-probe", "hidden=" + document.getElementById("detail").hidden +
              " out=" + txt("detail-output").slice(0, 90), true);
            // The pane's own endpoint, read by the page and witnessed: the
            // transcript record the pane is given.
            fetch("/v1/runs/" + encodeURIComponent(q.get("run")) + "/output?lines=12",
              { cache: "no-store" }).then(function (r) { return r.text(); })
              .then(function (t) { post("tail-read", t.slice(0, 300), true); });
          }, 2000);
          return;
        }
      }
      if (++tries < 150) { setTimeout(clickRow, 100); return; }
      post("pane-miss", q.get("run") + " rows=" + rows.length, true);
    };
    clickRow();
  }
})();
SNIP

cat > "$STAGED/inner.sh" <<'INNER'
#!/usr/bin/env bash
# The walk, inside the pinned container. One namespace: chiefd + proxy +
# chromium + ssecat. Every write is under the tmpfs at /tmp.
set -u
BIN=/work/bin
DB=/tmp/live/run.db
LOG=/tmp/live/proxy.log
RUN=qa-C7
LIVE=qa-C7-live
S1=s-qa-1
S2=s-qa-2
export HOME=/tmp/livehome DEVTEAM_MROOT=/tmp/live DEVTEAM_STALL_LIMIT=270
mkdir -p /tmp/live /tmp/livehome /tmp/live/work
# The transcript tree is keyed by the chiefd working directory (chief/output.go).
cd /tmp/live/work || exit 1
PROJ=$(printf '%s' /tmp/live/work | sed 's/[^A-Za-z0-9]/-/g')
TDIR=$HOME/.claude/projects/$PROJ
mkdir -p "$TDIR"
: > "$LOG"
FAILED=0
CHIEFD=0; PROXY=0; PIDS=""

now() { date +%s%3N; }
ok()  { echo "ok   ($1) $2"; }
bad() { echo "FAIL ($1) $2"; FAILED=1; }
urldec() { local s="${1-}"; if [ "$#" -eq 0 ]; then s=$(cat); fi; printf '%b' "${s//%/\\x}"; }

# start_chiefd launches the product on the same db, then gates on the stream.
start_chiefd() {
  "$BIN/chiefd" --addr 127.0.0.1:8100 --db "$DB" >/tmp/live/chiefd.log 2>&1 &
  CHIEFD=$!
  local i
  for i in 1 2 3 4 5 6 7 8 9 10; do
    if "$BIN/ssecat" --url http://127.0.0.1:8100/v1/stream --once >/dev/null 2>&1; then
      return 0
    fi
    sleep 0.5
  done
  return 1
}

# wts NAME AFTER -> the page's own ts of the first witness for NAME after AFTER.
wts() {
  awk -v n="$1" -v after="$2" '
    $2 == "GET" && index($3, "/witness?name=" n "&ts=") == 1 {
      split($3, a, "&ts="); split(a[2], b, "&");
      if (b[1] + 0 > after + 0) { print b[1]; exit }
    }' "$LOG"
}
# wtext NAME TS -> the decoded text sample of that witness.
wtext() {
  awk -v n="$1" -v ts="$2" '
    $2 == "GET" && index($3, "/witness?name=" n "&ts=" ts "&") == 1 {
      line = $3; sub(/^.*&text=/, "", line); print line; exit
    }' "$LOG" | urldec
}
# carries TEXT FILE -> 0 when the file's text holds TEXT.
carries() { case "$2" in *"$1"*) return 0 ;; *) return 1 ;; esac; }
# board_gets FROM TO -> GET /v1/runs fan reads inside the window.
board_gets() {
  awk -v a="$1" -v b="$2" '
    $2 == "GET" { p = $3; sub(/\?.*/, "", p)
      if (p == "/v1/runs" && $1 + 0 > a + 0 && $1 + 0 <= b + 0) c++ }
    END { print c + 0 }' "$LOG"
}
first_board_get() {
  awk -v a="$1" '$2 == "GET" { p = $3; sub(/\?.*/, "", p)
    if (p == "/v1/runs" && $1 + 0 > a + 0) { print $1; exit } }' "$LOG"
}
# last_wtext VIEW AFTER [PAGE] -> the text of the latest sample for VIEW.
last_wtext() {
  local pg="${3:-}"
  awk -v n="$1" -v a="$2" -v pg="$pg" '
    $2 == "GET" && index($3, "/witness?name=" n "&ts=") == 1 {
      if (pg != "" && index($3, "&page=" pg "&") == 0) { next }
      line = $3; s = line; sub(/^.*&ts=/, "", s); sub(/&.*/, "", s)
      if (s + 0 > a + 0) { t = line; sub(/^.*&text=/, "", t); out = t }
    } END { print out }' "$LOG" | urldec
}
# es_closed AFTER -> 0 once the beacon reports the pane's stream CLOSED by the
# page. The walk's beacon starts at output=none, so only "closed" is a fact.
es_closed() {
  awk -v a="$1" '$2 == "GET" && index($3, "/witness?name=es-state&ts=") == 1 &&
      index($3, "&page=live&") {
      split($3, x, "&ts="); split(x[2], y, "&");
      if (y[1] + 0 > a + 0) { line = $3; sub(/^.*&text=/, "", line);
        if (index(line, "output%3Dclosed")) { print "y"; exit } }
    }' "$LOG" | grep -q y
}
# view_carries VIEW AFTER TEXT [PAGE] -> echo the witness ts of the first sample
# of that view, after AFTER, whose text holds TEXT. One scan per poll: the first
# sample after the write is usually an unrelated repaint. PAGE narrows the sample
# to one live page.
view_carries() {
  local view="$1" after="$2" want="$3" page="${4:-}" t i
  for i in $(seq 1 80); do
    t=$(awk -v n="$view" -v a="$after" -v w="$want" -v pg="$page" '
      $2 == "GET" && index($3, "/witness?name=" n "&ts=") == 1 {
        if (pg != "" && index($3, "&page=" pg "&") == 0) { next }
        line = $3; s = line; sub(/^.*&ts=/, "", s); sub(/&.*/, "", s)
        if (s + 0 > a + 0 && index(line, w)) { print s; exit }
      }' "$LOG")
    [ -n "$t" ] && { echo "$t"; return 0; }
    sleep 0.1
  done
  return 1
}
# wait_for COND LIMIT: a gate on the log, never an assertion.
wait_for() {
  local cond="$1" limit="$2" waited=0
  while [ "$waited" -lt "$limit" ]; do
    if eval "$cond"; then return 0; fi
    sleep 0.1; waited=$((waited + 100))
  done
  return 1
}
max_seq() { "$BIN/seed" --db "$DB" --dump | awk 'END { print $1 + 0 }'; }
# wseq SEQ -> 0 once the page has witnessed a journal frame for that seq.
wseq() {
  awk -v s="$1" '$2 == "GET" && index($3, "/witness?name=journal-seq&") == 1 {
      line = $3; sub(/^.*&text=/, "", line); if (line + 0 == s + 0) { print "y"; exit }
    }' "$LOG" | grep -q y
}
dump_page() { # $1: url, $2: out file, $3: profile dir
  timeout 90 chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --user-data-dir="$3" --window-size=1280,820 --dump-dom "$1" >"$2" 2>"$2.stderr"
}

# --- bring the lane up -------------------------------------------------
start_chiefd || { echo "FAIL (AC1) chiefd readiness gate: /v1/stream never answered"; exit 1; }
ok AC1 "chiefd readiness gate: /v1/stream answered (10 x 500 ms budget)"
"$BIN/proxy" --listen 127.0.0.1:8101 --upstream http://127.0.0.1:8100 \
  --root /work/web --log "$LOG" >/tmp/live/proxy.err 2>&1 &
PROXY=$!
if ! wait_for '"$BIN/ssecat" --url http://127.0.0.1:8101/v1/version --once >/dev/null 2>&1' 6000; then
  echo "FAIL (AC1) the proxy never answered on 127.0.0.1:8101"; cat /tmp/live/proxy.err; exit 1
fi

# --- seed one run, its host, its session, its transcript --------------
# The order is the journal's own ladder: claim, start, then the side_effect
# rows. A side_effect from `new` or `claimed` is a replay the Chief refuses
# (chief/replay.go), and /v1/runs answers 500.
"$BIN/seed" --db "$DB" --run "$RUN" --kind run_claimed --payload '{"owner":"node-a","token":1}' >/dev/null
"$BIN/seed" --db "$DB" --run "$RUN" --kind run_started --payload '{"stall_limit_s":270}' >/dev/null
"$BIN/seed" --db "$DB" --run "$RUN" --start /usr/bin/claude >/dev/null
"$BIN/seed" --db "$DB" --run "$RUN" --session "$S1" >/dev/null
# A real Claude Code record: decodeTranscript's path for host claude-code is
# message.content[].text, so the pane has a line to show.
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"WALK-TAIL-ONE the bounded tail"}]}}' > "$TDIR/$S1.jsonl"

# --- AC1: the live page renders and streams ---------------------------
LOAD=$(now)
# Six live pages, one per view: each is a real Chromium on the staged page over
# http, each navigates through its own nav button, each stamps its own clocks.
# The pane page (tag "live") is the walk's anchor: it lands on the Runs list
# — where the run rows render — and opens the run's detail. CDT-867 AC1 makes
# that list the rail's Runs row (the console view left the shell with the
# seven-item rail), so the pane page asks for Runs the way an operator does
# before its row click (CDT-792's shape, kept).
open_page() { # $1 page tag, $2 view, $3 pane, $4 renav (1 = return to the view), $5 filter (all)
  local tag=$1 view=$2 pane=$3
  local renav="${4:-}"
  local url="http://127.0.0.1:8101/?page=$tag"
  [ -n "$view" ] && url="$url&view=$view"
  [ "$pane" = "1" ] && url="$url&pane=1&run=$RUN"
  [ "$renav" = "1" ] && url="$url&renav=1"
  [ -n "${5:-}" ] && url="$url&filter=$5"
  timeout 300 chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --user-data-dir=/tmp/prof-"$tag" --window-size=1280,820 "$url" \
    >"/tmp/live/chromium-$tag.log" 2>&1 &
  PIDS="$PIDS $!"
}
open_page live runs/timeline 1
open_page board runs/list 0
open_page kanban runs/board 0
open_page timeline runs/timeline 0
open_page summary summary 0 1
open_page triage triage 0
if ! wait_for "[ -n \"\$(wts stream-open $LOAD)\" ]" 40000; then
  echo "FAIL (AC1) the live page never opened /v1/stream"
  echo "--- page faults:"; grep '/witness?name=jserror' "$LOG" | head -3
  echo "--- witness lines: $(grep -c '/witness?' "$LOG")"; tail -3 "$LOG"
  cat /tmp/live/chromium-live.log 2>/dev/null | grep -v -i 'dbus\|bus.cc\|object_proxy' | head -5
  exit 1
fi
OPEN_TS=$(wts stream-open "$LOAD")
ok AC1 "the live page opened the journal stream $((OPEN_TS - LOAD)) ms after load (page-stamped)"
BASE=$(max_seq)   # rows above this seq are the page's own stream's to deliver
echo "obs  (AC3) page stream anchor: journal head at seq $BASE when the page opened"
# The content record is the live page's own witness sample: the one-shot
# --dump-dom races the async render (C6 ruling r6), so the serialized DOM is
# kept as an artifact and recorded as an observation.
BS=$(view_carries board 0 "$RUN" live || true)
if [ -n "$BS" ]; then
  ok AC1 "the live page renders the journal's run: the Runs-list sample $((BS - OPEN_TS)) ms after stream-open names $RUN"
else
  bad AC1 "no live Runs-list sample names the journal's run $RUN"
  echo "--- render faults:"
  grep -o '/witness?name=\(jsreject\|jserror\|fetch-bad\|fetch-fail\|pane-miss\)[^ ]*' "$LOG" | head -6
  echo "--- page-ready sample: $(last_wtext page-ready 0)"
fi
dump_page "http://127.0.0.1:8101/?page=dump1&view=runs/timeline&pane=1&run=$RUN" /tmp/live/dump1.html /tmp/p1
echo "obs  (AC1) one-shot --dump-dom: $(wc -c </tmp/live/dump1.html) bytes, $(grep -c -F "$RUN" /tmp/live/dump1.html || true) line(s) name $RUN (C6 r6 race, artifact at /tmp/live/dump1.html)"
SEEN=""
for v in board kanban timeline summary triage pane; do
  c=$(awk -v n="$v" '$2 == "GET" && index($3, "/witness?name=" n "&") == 1 { c++ } END { print c + 0 }' "$LOG")
  [ "${c:-0}" -ge 1 ] && SEEN="$SEEN $v=$c"
done
if [ "$(printf '%s' "$SEEN" | wc -w)" -eq 6 ]; then
  ok AC1 "six live views rendered, page-witnessed:$SEEN"
else
  bad AC1 "only these views rendered live:$SEEN (want 6)"
  grep -o '/witness?name=pane-\(open\|miss\)[^ ]*' "$LOG" | head -3
fi

# --- AC10: one journal row lands in every open view within 1 s --------
INJECT=$(now)
# Three rows, one run: the board, kanban, timeline, and summary read a stalled
# run (the summary's needs group takes a run that waits on the operator, and
# app.js excludes a run the operator stopped from it); triage names it too.
"$BIN/seed" --db "$DB" --run "$LIVE" --kind run_claimed --payload '{"owner":"node-b","token":1}' >/dev/null
"$BIN/seed" --db "$DB" --run "$LIVE" --kind run_started --payload '{"stall_limit_s":270}' >/dev/null
"$BIN/seed" --db "$DB" --run "$LIVE" --kind run_halted \
  --payload '{"reason":"stalled","retry_budget":1,"retry_remaining":1}' >/dev/null
for v in board kanban timeline summary triage; do
  T=$(view_carries "$v" "$INJECT" "$LIVE")
  if [ -z "$T" ]; then
    bad AC10 "$v: no witness carrying $LIVE within 8 s of the row"
    echo "obs  (AC10) $v latest sample: $(printf '%s' "$(last_wtext "$v" "$INJECT")" | head -c 160)"
    continue
  fi
  # The bound is the row's own delivery: the view carries the row within 1 s
  # of its commit (SPEC-047 AC10's 1 s), delivered by the stream the page
  # already holds open. The retired second clause measured the walk's own
  # preamble against stream-open — the row is injected after the pages open
  # by design, so that clause bounded the harness, never the page (CDT-792).
  if [ $((T - INJECT)) -le 1000 ]; then
    ok AC10 "$v: $LIVE rendered $((T - INJECT)) ms after the row (bound 1000)"
  else
    bad AC10 "$v: $LIVE rendered $((T - INJECT)) ms after the row (bound 1000)"
  fi
done

# --- AC10 pane: follows, session takeover, halted, completed ---------
A1=$(now)
echo "obs  (AC10) transcript tree: $(ls -l "$TDIR" 2>&1 | head -4 | tr '\n' ' ')"
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"WALK-LINE-FOLLOWS-1 the stream appends it"}]}}' >> "$TDIR/$S1.jsonl"
T=$(view_carries pane-out "$A1" WALK-LINE-FOLLOWS live)
if [ -n "$T" ] && [ $((T - A1)) -le 1000 ]; then
  ok AC10 "output pane follows: transcript line rendered $((T - A1)) ms after the write"
elif [ -n "$T" ]; then
  bad AC10 "output pane follows: line took $((T - A1)) ms (bound 1000)"
else
  bad AC10 "output pane never showed the appended transcript line"
  echo "obs  (AC10) pane witnesses: $(grep -c '/witness?name=pane&' "$LOG"), tail-read: $(last_wtext tail-read 0 live)"
  echo "obs  (AC10) reads the page calls that failed: $(grep -o 'name=fetch-bad[^ ]*' "$LOG" | sed 's/.*&text=//' | sort | uniq -c | tr -s ' \n' ' ')"
fi

"$BIN/ssecat" --url "http://127.0.0.1:8100/v1/runs/$RUN/output/stream" \
  --deadline 16 >/tmp/live/out.stream 2>&1 &
SC=$!
sleep 2
B1=$(now)
"$BIN/seed" --db "$DB" --run "$RUN" --session "$S2" >/dev/null
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"WALK-SESSION-TWO-1 the new file"}]}}' > "$TDIR/$S2.jsonl"
T=$(view_carries pane-out "$B1" WALK-SESSION-TWO live)
if [ -n "$T" ] && [ $((T - B1)) -le 1000 ]; then
  ok AC10 "session takeover: the pane repainted from $S2 $((T - B1)) ms after the boundary row"
elif [ -n "$T" ]; then
  bad AC10 "session takeover: repaint took $((T - B1)) ms (bound 1000)"
else
  bad AC10 "session takeover: the pane never showed $S2's transcript"
fi
PANE_TXT=$(last_wtext pane-out "$B1" live)
if carries WALK-SESSION-TWO "$PANE_TXT"; then
  ok AC10 "session takeover: the pane's latest sample carries $S2's line"
else
  bad AC10 "session takeover: the pane's latest sample does not carry $S2's line"
fi
if carries WALK-LINE-FOLLOWS "$PANE_TXT"; then
  bad AC10 "session takeover: the pane still carries the previous session's appended line (append across the boundary)"
else
  ok AC10 "session takeover: the previous session's appended line is gone (wholesale repaint)"
fi
wait "$SC" 2>/dev/null
if grep -q 'event=session' /tmp/live/out.stream; then
  ok AC10 "session takeover: the output stream emitted the named session frame ($(grep -c 'event=session' /tmp/live/out.stream) frame)"
else
  bad AC10 "session takeover: no event: session frame on the output stream"
fi

"$BIN/seed" --db "$DB" --run "$RUN" --kind run_halted \
  --payload '{"reason":"operator_halt","retry_budget":1,"retry_remaining":1}' >/dev/null
A2=$(now)
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"WALK-LINE-HALTED-1 a halted run keeps following"}]}}' >> "$TDIR/$S2.jsonl"
T=$(view_carries pane-out "$A2" WALK-LINE-HALTED live)
if [ -n "$T" ] && [ $((T - A2)) -le 1000 ]; then
  ok AC10 "halted pane keeps following: line rendered $((T - A2)) ms after the write"
elif [ -n "$T" ]; then
  bad AC10 "halted pane: line took $((T - A2)) ms (bound 1000)"
else
  bad AC10 "halted pane stopped following the transcript"
fi

# run_completed is legal from running only (journal/replay.go), so the halted
# run resumes first: the same run then ends on its own terms.
"$BIN/seed" --db "$DB" --run "$RUN" --kind run_resumed --payload '{"reason":"operator_halt"}' >/dev/null
"$BIN/seed" --db "$DB" --run "$RUN" --kind run_completed --payload '{}' >/dev/null
CLOSED=$(now)
if wait_for 'es_closed '"$CLOSED" 12000; then
  ok AC10 "completed pane ends cleanly: the page's transcript stream closed (beacon: outputES closed/none)"
else
  bad AC10 "completed pane: the page's transcript stream never closed"
fi

# --- AC11: the polls stand down while the stream is up ---------------
W0=$(now); sleep 12; W1=$(now)
N=$(board_gets "$W0" "$W1")
if [ "$N" -eq 0 ] && [ $((W1 - W0)) -ge 12000 ]; then
  ok AC11 "stream up: $N GET /v1/runs fan reads in $((W1 - W0)) ms (want 0, window >= 12000)"
else
  bad AC11 "stream up: $N GET /v1/runs fan reads in $((W1 - W0)) ms (want 0, window >= 12000)"
fi
TERM=$(now)
kill -TERM "$CHIEFD" 2>/dev/null
FP=$(wait_for '[ -n "$(first_board_get '"$TERM"')" ]' 9000 && first_board_get "$TERM")
if [ -n "$FP" ]; then
  if [ $((FP - TERM)) -le 6000 ]; then
    ok AC11 "stream died: the board poll returned $((FP - TERM)) ms after chiefd closed the stream (one 5 s interval)"
  else
    bad AC11 "stream died: the board poll took $((FP - TERM)) ms to return (one 5 s interval)"
  fi
else
  bad AC11 "stream died: no GET /v1/runs within 9 s of the stream close"
fi
BURST=$(board_gets "$TERM" "$(now)")
if start_chiefd; then
  if wait_for "[ -n \"\$(wts stream-open $TERM)\" ]" 30000; then
    ok AC11 "the page reopened the journal stream $(( $(wts stream-open "$TERM") - TERM )) ms after the close"
    W2=$(now); sleep 12; W3=$(now)
    N2=$(board_gets "$W2" "$W3")
    if [ "$N2" -eq 0 ]; then
      ok AC11 "reconnect disarms both polls: $N2 GET /v1/runs in $((W3 - W2)) ms (want 0)"
    else
      bad AC11 "reconnect left the board poll armed: $N2 GET /v1/runs in $((W3 - W2)) ms"
    fi
  else
    bad AC11 "the page never reopened the stream after chiefd returned"
  fi
else
  bad AC11 "chiefd did not restart"
fi

# --- AC3: restart mid-run, no lost row, no duplicate -----------------
# The pair that brackets the restart is a legal ladder for $LIVE, which the
# AC10 injection left stalled: the resume spends that halt, and the operator
# halt is the row written while chiefd is down.
"$BIN/seed" --db "$DB" --run "$LIVE" --kind run_resumed --payload '{"reason":"stalled"}' >/dev/null
PRE=$(max_seq)
TERM2=$(now)
kill -TERM "$CHIEFD" 2>/dev/null
sleep 1
"$BIN/seed" --db "$DB" --run "$LIVE" --kind run_halted \
  --payload '{"reason":"operator_halt","retry_budget":1,"retry_remaining":1}' >/dev/null
POST=$(max_seq)
if ! start_chiefd; then
  bad AC3 "chiefd did not restart for the seq comparison"
else
  if "$BIN/ssecat" --url http://127.0.0.1:8100/v1/stream --last "$PRE" --deadline 12 \
      --expect "\"seq\":$POST," >/tmp/live/replay.stream 2>&1; then
    ok AC3 "transport catch-up: a resume from Last-Event-ID $PRE replays the post-restart row $POST (journal head $POST)"
  else
    bad AC3 "resume from $PRE never delivered row $POST"
  fi
  # The same resume through the proxy the page loads from: the transport
  # question behind the browser's own reconnect.
  if "$BIN/ssecat" --url http://127.0.0.1:8101/v1/stream --last "$PRE" --deadline 12 \
      --expect "\"seq\":$POST," >/dev/null 2>&1; then
    echo "obs  (AC3) the same resume through the proxy: row $POST delivered"
  else
    echo "obs  (AC3) the same resume through the proxy: row $POST NOT delivered"
  fi
  # The page's own catch-up, gated on its stream reopening after the kill and
  # then on the post-restart row reaching it.
  if ! wait_for "[ -n \"\$(wts stream-open $TERM2)\" ]" 30000; then
    bad AC3 "the page never reopened the journal stream after the restart"
  fi
  C0=$(now)
  if wait_for 'wseq '"$POST" 20000; then
    ok AC3 "page-side catch-up: row $POST reached a live page $(( $(now) - C0 )) ms into the gate"
  else
    bad AC3 "row $POST never reached a live page"
  fi
  # The eight kinds /v1/stream emits, above the page's own anchor.
  "$BIN/seed" --db "$DB" --dump | awk -v base="$BASE" '
    BEGIN { split("run_claimed lease_acquired run_started stint_started run_halted run_resumed run_completed run_failed", k, " ");
      for (i in k) s[k[i]] = 1 }
    $1 + 0 > base + 0 && $2 in s { print $1 }' | sort > /tmp/live/journal.seq
  awk '$2 == "GET" && index($3, "/witness?name=journal-seq&") == 1 &&
       index($3, "&page=live&") { line = $3; sub(/^.*&text=/, "", line); print line + 0 }' \
    "$LOG" | sort > /tmp/live/page.seq
  JN=$(wc -l < /tmp/live/journal.seq); PN=$(wc -l < /tmp/live/page.seq)
  LOST=$(comm -23 /tmp/live/journal.seq /tmp/live/page.seq | tr '\n' ' ')
  DUP=$(sort /tmp/live/page.seq | uniq -d | tr '\n' ' ')
  if [ -z "${LOST// /}" ] && [ -z "${DUP// /}" ]; then
    ok AC3 "no lost row, no duplicate across the restart: journal streamed rows=$JN (above anchor $BASE), page logged=$PN"
  else
    bad AC3 "restart catch-up: journal=$JN page=$PN lost=[${LOST// /}] dup=[${DUP// /}]"
    echo "obs  (AC3) journal seqs: $(tr '\n' ' ' < /tmp/live/journal.seq)"
    echo "obs  (AC3) page seqs:    $(tr '\n' ' ' < /tmp/live/page.seq)"
    echo "obs  (AC3) GET /v1/stream after TERM: $(awk -v a="$TERM" '$1 + 0 > a && ($3 == "/v1/stream" || $3 ~ /^\/v1\/stream/) { print $1 }' "$LOG" | tr '\n' ' ')"
    echo "obs  (AC3) frame-journal witnesses after TERM: $(awk -v a="$TERM" '$2 == "GET" && index($3, "/witness?name=frame-journal&") == 1 && $1 + 0 > a { line = $3; sub(/^.*&text=/, "", line); print line }' "$LOG" | tail -6 | tr '\n' ' ')"
  fi
  # A fresh page load after the restart: its own stream, its own witnesses.
  # The page's All tab is the view where the replayed history shows: the run
  # the walk completed sits on the Done side under CDT-788's Active default
  # (CDT-792).
  open_page after board 0 "" all
  AFTER=$(now)
  FS=$(view_carries board "$AFTER" "$LIVE" after || true)
  if [ -n "$FS" ]; then
    ok AC3 "post-restart fresh page load shows the caught-up rows ($LIVE in the board sample $((FS - AFTER)) ms after its load)"
  else
    bad AC3 "post-restart fresh page load is missing $LIVE"
  fi
  dump_page "http://127.0.0.1:8101/?page=dump2&view=runs/list&filter=all" /tmp/live/dump2.html /tmp/p2
  echo "obs  (AC3) post-restart --dump-dom: $(wc -c </tmp/live/dump2.html) bytes, $(grep -c -F "$LIVE" /tmp/live/dump2.html || true) line(s) name $LIVE"
fi

# --- observations (recorded, never asserted) -------------------------
echo "obs  (AC11) init board reads: $(board_gets "$LOAD" "$((LOAD + 4000))") GET /v1/runs in the first 4 s of the page load"
echo "obs  (AC11) stream-loss burst: $BURST GET /v1/runs between the close and the reconnect window"
echo "obs  (AC11) pane cadence beacon: $(last_wtext es-state "$LOAD" live)"
echo "obs  (walk) witness lines: $(grep -c '/witness?' "$LOG"); es-state: $(grep -c '/witness?name=es-state&' "$LOG")"
echo "obs  (walk) witness histogram: $(awk -F'[?&]' '{ for (i = 1; i <= NF; i++) if ($i ~ /^name=/) print substr($i, 6) }' "$LOG" | sort | uniq -c | sort -rn | head -14 | tr -s ' \n' ' ')"
echo "obs  (AC11) SIGSTOP note: a stalled chiefd keeps the socket open, so the walk forces the loss with SIGTERM (the honest close)"
echo "obs  (env)  chromium: $(chromium --version 2>/dev/null || echo unknown)"
echo "obs  (env)  journal: $DB; transcript tree: $TDIR"

for p in $PIDS; do kill "$p" 2>/dev/null; done
kill "$PROXY" 2>/dev/null
cp "$LOG" /out/proxy.log 2>/dev/null || true
for f in /tmp/live/chromium-*.log /tmp/live/chiefd.log /tmp/live/dump*.html; do
  cp "$f" /out/ 2>/dev/null || true
done
if [ "$FAILED" -ne 0 ]; then
  echo "walk: C7 six-view live FAIL (see the FAIL lines above)"
  exit 1
fi
echo "walk: C7 six-view live PASS (AC1/AC3/AC10/AC11)"
INNER

# SPEC-049 M4: the shared pre-flight probe runs before this lane's one
# container wave — a dead daemon halts here, not 50 s into the walk.
if ! bash "$CONF/probe-docker.sh"; then
  echo "walk: halted by the pre-flight container probe (SPEC-049 M4)" >&2
  exit 1
fi

echo "walk: staged lane at $STAGED (image $IMAGE)"
START=$(date +%s)
# SPEC-049 M2: both mount sources are fixed paths. The T1 spike measured the
# registry on the affected host: the parent root mints one entry, the fixed
# out/ subpath a second one-time entry, and identical repeats mint none — so
# the two-mount shape stands.
docker run --rm --network=none --user 1000:1000 --read-only --tmpfs /tmp \
  -e HOME=/tmp/livehome -e DEVTEAM_MROOT=/tmp/live -e DEVTEAM_STALL_LIMIT=270 \
  -v "$STAGED:/work:ro" -v "$STAGED/out:/out" "$IMAGE" bash /work/inner.sh
RC=$?
if [ "$KEEP" = 1 ] && [ -f "$STAGED/out/proxy.log" ]; then
  cp "$STAGED/out/proxy.log" "${TMPDIR:-/tmp}/cdt716-last-proxy.log"
  echo "walk: witness log kept at ${TMPDIR:-/tmp}/cdt716-last-proxy.log (lane $STAGED/out)"
fi
echo "walk: container exit $RC, wall $(( $(date +%s) - START )) s"
exit "$RC"
