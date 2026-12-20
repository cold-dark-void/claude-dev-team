#!/usr/bin/env bash
# CDT-819 — the deep-link refresh lane (SPEC-050 ### CDT-819 AC2/AC3/AC4).
#
# The shipped router's units were pinned by CDT-717; the refresh behavior was
# not. This lane is the browser proof: the real index.html + app.js run in
# Chromium over http against a real chiefd, in ONE container (the SPEC-047
# live-walk pattern, stream/live/walk.sh — the pinned container cannot reach a
# host-loopback chiefd, so chiefd boots inside it). No --virtual-time-budget
# on a live page.
#
# The page's own snippet (witness.js, staged only — never written into the
# checkout) records body[data-view], location.pathname, the raised run-detail
# overlay, the focused panel, and the scroll offset through GET /witness on the
# lane proxy,
# then reloads itself once. The proxy log is the record of what the page
# painted before and after the refresh, on the page's own clock. A second proxy
# holds every board read, which is the shape the defect lived in.
#
# Usage: bash control-plane/cmd/chiefd/web/conformance/deep-links/test.sh
# Env:   KEEP=1 copies the proxy log out to $TMPDIR for post-mortem.
# Exit:  0 = every AC line ok; 1 = the pinned image is absent, the pre-flight
#        probe halted the lane (SPEC-049 M4), a gate failed, or an AC line
#        FAILed.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
CONF=$(CDPATH= cd -- "$HERE/.." && pwd)
WEB=$(CDPATH= cd -- "$HERE/../.." && pwd)
PLANE=$(CDPATH= cd -- "$WEB/../../.." && pwd)
IMAGE=chief-conformance:cdt-714

# AC12's shape, reused: fail closed, naming the image, before anything builds.
if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  echo "FAIL: chief-conformance:cdt-714 image is absent — the deep-link lane cannot run" >&2
  exit 1
fi

# SPEC-049 M4: the shared pre-flight probe runs before this lane's one
# container wave — a dead daemon halts here, not mid-walk.
if ! bash "$CONF/probe-docker.sh"; then
  echo "deep-links: halted by the pre-flight container probe (SPEC-049 M4)" >&2
  exit 1
fi

# SPEC-049 M1/M2: the lane stages into the repo's fixed, reused folder, and
# clears its contents at the start of each run.
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
if [ -z "$ROOT" ]; then
  echo "FAIL: no git checkout at $HERE — the lane cannot resolve .cache/docker-io (SPEC-049 M2)" >&2
  exit 1
fi
STAGED="$ROOT/.cache/docker-io/deep-links"
if ! mkdir -p "$STAGED"; then
  echo "FAIL: cannot create the staged lane $STAGED" >&2
  exit 1
fi
if ! find "$STAGED" -mindepth 1 -maxdepth 1 -exec rm -rf {} +; then
  echo "FAIL: cannot clear the staged lane $STAGED" >&2
  exit 1
fi
KEEP=${KEEP:-0}
if ! mkdir -p "$STAGED/bin" "$STAGED/web" "$STAGED/out"; then
  echo "FAIL: cannot create the staged lane under $STAGED" >&2
  exit 1
fi

# The static binaries (the container ships no toolchain): chiefd is the
# product; seed, ssecat, dlproxy, and rtmouse are this lane's helpers. rtmouse
# is the CDT-869 real-input driver: it drives Chromium over the DevTools
# protocol, so the lane's mouse and keyboard events are the browser's own. The
# Go build runs on the host, as the live walk's does (SPEC-049: the build argv).
build() { ( cd "$PLANE" && CGO_ENABLED=0 GOOS=linux go build -o "$STAGED/bin/$1" "./$2" ); }
build chiefd ./cmd/chiefd || { echo "FAIL: chiefd build" >&2; exit 1; }
build seed ./cmd/chiefd/web/conformance/stream/live/seed || { echo "FAIL: seed build" >&2; exit 1; }
build ssecat ./cmd/chiefd/web/conformance/stream/live/ssecat || { echo "FAIL: ssecat build" >&2; exit 1; }
build dlproxy ./cmd/chiefd/web/conformance/deep-links/proxy || { echo "FAIL: dlproxy build" >&2; exit 1; }
build rtmouse ./cmd/chiefd/web/conformance/deep-links/rtmouse || { echo "FAIL: rtmouse build" >&2; exit 1; }

# The staged page: the shipped files, with the lane's witness snippet loaded
# before app.js (app.js opens the journal stream at parse time). The checkout
# is untouched. The staged paths are root-absolute: a run path is two segments
# deep, and a relative "app.js" there resolves to /runs/{id}/app.js.
cp "$WEB/index.html" "$WEB/app.js" "$WEB/style.css" "$WEB/halt-question.js" "$STAGED/web/"
cp -r "$WEB/fonts" "$STAGED/web/fonts"
sed -e 's#src="/static/app.js"#src="/witness.js"></script><script src="/app.js"#' \
    -e 's#src="/static/halt-question.js"#src="/halt-question.js"#' \
    -e 's#href="/static/style.css"#href="/style.css"#' \
    -e 's#"/static/fonts/#"/fonts/#g' \
    "$WEB/index.html" > "$STAGED/web/index.html"
sed -e 's#"/static/fonts/#"/fonts/#g' "$WEB/style.css" > "$STAGED/web/style.css"

cat > "$STAGED/web/witness.js" <<'SNIP'
// The lane's staged-only witness snippet. It adds no behaviour the page has
// to have: it reads body[data-view], location.pathname, the raised run-detail
// overlay, the focused panel, and the scroll offset, and posts them to the
// proxy log.
// mode=refresh  records the place, reloads once, records it again.
// mode=rail     clicks every rail row and records the address bar.
// mode=pick     picks a run on three surfaces and records the address bar.
(function () {
  "use strict";
  // The lane's identity rides the query on the first load and the tab's
  // sessionStorage after it: the router's canonical write (replaceState on an
  // alias) drops the query string, so the reload of an aliased path arrives
  // with none.
  var q = new URLSearchParams(location.search);
  var store = function (key, dflt) {
    try {
      if (q.get(key)) { sessionStorage.setItem("dl-" + key, q.get(key)); }
      return sessionStorage.getItem("dl-" + key) || dflt;
    } catch (e) { return q.get(key) || dflt; }
  };
  var PAGE = store("page", "anon");
  var MODE = store("mode", "refresh");
  var RUN = store("run", "");
  var CARD = store("card", "");
  var post = function (name, text) {
    var t = String(text).replace(/\s+/g, " ").trim().slice(0, 400);
    try {
      fetch("/witness?name=" + encodeURIComponent(name) + "&ts=" + Date.now() +
        "&page=" + encodeURIComponent(PAGE) + "&text=" + encodeURIComponent(t),
      { cache: "no-store" });
    } catch (e) { /* the lane reads the proxy log, never the answer */ }
  };
  // A page fault is a lane finding, never a silent one.
  window.addEventListener("error", function (e) {
    post("jserror", e.message + " @" + (e.filename || "?") + ":" + e.lineno);
  });
  window.addEventListener("unhandledrejection", function (e) {
    var r = e && e.reason;
    post("jsreject", String((r && r.stack) || (r && r.message) || r).slice(0, 300));
  });

  // A reload keeps the tab's sessionStorage, so the count tells the lane's
  // two records apart: load=1 is the place before the refresh, load=2 after.
  var loads = 1;
  try {
    loads = (Number(sessionStorage.getItem("dl-loads")) || 0) + 1;
    sessionStorage.setItem("dl-loads", String(loads));
  } catch (e) { loads = 1; }

  var txt = function (id) {
    var n = document.getElementById(id);
    return n ? n.textContent : "";
  };
  // The panel's own place on the screen: an overlay pane scrolls inside its
  // own box, so a focused panel shows as a moved panel, not as a scrolled
  // window.
  var top = function (id) {
    var n = document.getElementById(id);
    return n ? Math.round(n.getBoundingClientRect().top) : -1;
  };
  var facts = function () {
    var det = document.getElementById("detail");
    var act = document.activeElement;
    var view = document.body.dataset.view || "?";
    // CDT-868 AC1: the Runs page is ONE view and the mode is its state, so the
    // witness names a place as view/mode — "runs/board" is the page and mode
    // the old lane saw as two views.
    if (view === "runs") view += "/" + (document.body.dataset.runsMode || "?");
    // CDT-870 AC1: the run detail is an overlay, so its raised state is its own
    // witness, read from the attribute the page's CSS visibility rides.
    var raised = det ? (document.body.dataset.runDetail === "open") : "?";
    return "load=" + loads +
      " view=" + view +
      " path=" + location.pathname +
      " q=" + location.search +
      " run=" + (document.body.dataset.runTicket || "-") +
      " detail=" + raised +
      " crumb=" + txt("detail-crumb").slice(0, 30) +
      " focus=" + (act && act.id ? act.id : "-") +
      " etop=" + top("detail-events") +
      " otop=" + top("detail-output") +
      " sy=" + Math.round(window.scrollY);
  };
  var tick = function () { post("paint", facts()); };
  tick();
  setInterval(tick, 250);

  // The boot's board read is the URL open's precondition, so the settle window
  // is the page's own: the board read, the stream open, and the paint.
  var settle = 3000;

  // CDT-867 AC1/AC3: the rail is four rows and a Runs view mode rides one path,
  // so the page's path to a Runs mode is the Runs row plus that mode's own tab.
  // The click goes first: AC4 asks what a click writes, including on the view
  // already shown. Both maps are the page's own — app.js publishes RAIL_ROW_ID
  // and RUNS_MODE_KEYS on window (Copy-extract) — and this snippet loads
  // before app.js, so it reads them at click time and ships no copy of the
  // shell's shape. The one deadline covers both waits: 60 turns at 100 ms.
  var shellMaps = function () {
    return (window.RAIL_ROW_ID && window.RUNS_MODE_PATHS)
      ? { nav: window.RAIL_ROW_ID, tab: window.RUNS_MODE_PATHS }
      : null;
  };
  // A place is "runs/board" (the one Runs page, named mode) or a rail view.
  var placeOf = function () {
    var view = document.body.dataset.view || "?";
    if (view === "runs") view += "/" + (document.body.dataset.runsMode || "?");
    return view;
  };
  var navTo = function (view, then) {
    var tries = 0;
    var step = function () {
      var maps = shellMaps();
      if (!maps) {
        if (++tries < 60) { setTimeout(step, 100); return; }
        post("nav-miss", "view=" + view + " shell tables unpublished");
        setTimeout(then, 300);
        return;
      }
      if (placeOf() === view) {
        post("nav", "view=" + view + " path=" + location.pathname +
          " q=" + location.search +
          " run=" + (document.body.dataset.runTicket || "-"));
        setTimeout(then, 500);
        return;
      }
      // CDT-868 AC1: a Runs mode is the Runs rail row plus that mode's own tab,
      // both read out of the page's tables.
      var base = view.split("/")[0];
      var mode = view.indexOf("/") > 0 ? view.split("/")[1] : "";
      var nav = document.getElementById(maps.nav[base] || ("nav-" + base));
      var tab = (mode && Object.prototype.hasOwnProperty.call(maps.tab, mode))
        ? document.querySelector('[data-runs-modes] [data-runs-mode="' + mode + '"]')
        : null;
      if (nav) { nav.click(); }
      if (tab) { tab.click(); }
      if (++tries < 60) { setTimeout(step, 100); return; }
      post("nav-miss", "view=" + view + " path=" + location.pathname);
      setTimeout(then, 300);
    };
    setTimeout(step, 100);
  };

  if (MODE === "refresh") {
    if (loads === 1) {
      setTimeout(function () {
        post("reload", facts());
        location.reload();
      }, settle + 500);
    } else {
      setTimeout(function () { post("done", facts()); }, settle + 2500);
    }
    return;
  }

  if (MODE === "slow") {
    // The lane's proxy holds every board read, so this sample is the page's
    // own answer to "what did the refresh paint while the read was in
    // flight" — the CDT-819 repro.
    setTimeout(function () { post("early", facts()); }, 900);
    // The driver's render review (CDT-819, CDT-822): the place must also
    // survive the read landing. The lane holds every board read 12 s, so
    // this second sample records what the page paints once the read has
    // answered — the deep link's view and run must still be painted, not
    // reset when the board's rows arrive.
    setTimeout(function () { post("landed", facts()); }, 14000);
    setTimeout(function () { post("done", facts()); }, 2400);
    return;
  }

  if (MODE === "rail") {
    // The four rail rows, then the Runs modes on their one path, then the
    // header verb, which opens the seam and writes no route of its own
    // (CDT-867 AC1, AC3).
    var RAIL = [["summary", "today"], ["triage", "needs"],
      ["runs/list", "runs"], ["chat", "chat"]];
    var stepRail = function (i) {
      if (i >= RAIL.length) {
        navTo("runs/board", function () {
          navTo("runs/timeline", function () {
            navTo("summary", function () {
              var verb = document.getElementById("summary-run-ticket");
              if (verb) { verb.click(); }
              setTimeout(function () {
                post("nav", "view=verb path=" + location.pathname +
                  " q=" + location.search +
                  " run=" + (document.body.dataset.runTicket || "-"));
                post("done", "rail-complete");
              }, 600);
            });
          });
        });
        return;
      }
      navTo(RAIL[i][0], function () { stepRail(i + 1); });
    };
    setTimeout(function () { stepRail(0); }, settle);
    return;
  }

  if (MODE === "pick") {
    var pickFrom = function (view, selector, surface, then) {
      navTo(view, function () {
        var tries = 0;
        var step = function () {
          var node = document.querySelector(selector);
          if (node) {
            node.click();
            post("pick", "surface=" + surface + " path=" + location.pathname +
              " detail=" + String(document.body.dataset.runDetail === "open"));
            setTimeout(then, 700);
            return;
          }
          if (++tries < 60) { setTimeout(step, 100); return; }
          post("pick-miss", "surface=" + surface + " path=" + location.pathname);
          setTimeout(then, 300);
        };
        step();
      });
    };
    // CDT-867 AC2: ⌘K / Ctrl+K belongs to the Run a ticket seam now, so the
    // lane's seam witness is the shortcut itself: the key opens the state and
    // the address bar keeps the page's own path.
    var seamByShortcut = function (then) {
      document.dispatchEvent(new KeyboardEvent("keydown",
        { key: "k", ctrlKey: true, bubbles: true }));
      setTimeout(function () {
        post("seam", "run=" + (document.body.dataset.runTicket || "-") +
          " path=" + location.pathname + " view=" + (document.body.dataset.view || "?"));
        setTimeout(then, 300);
      }, 400);
    };
    var rowSel = function (host, cls, id) {
      return "#" + host + " a." + cls + "[data-run=\"" + (id || RUN) + "\"]";
    };
    var chain = function () {
      // Three surfaces whose pick is the run page: the timeline's lane, the
      // kanban card, and the chat row. (The board's row answers the drawer, so
      // its click writes no run path — CDT-698-C4.)
      pickFrom("runs/timeline", rowSel("timeline-lanes", "timeline-lane"), "timeline", function () {
        pickFrom("runs/board", rowSel("kanban-columns", "kanban-card-pick"), "kanban", function () {
          pickFrom("chat", rowSel("chat-mentions", "chat-chip", CARD), "chat", function () {
            seamByShortcut(function () { post("done", "pick-complete"); });
          });
        });
      });
    };
    setTimeout(chain, settle);
    return;
  }

  if (MODE === "seamclick") {
    // CDT-867 AC4: the Run a ticket open state is the URL's state on every
    // branch, the run detail's included. The page opens on the timeline mode
    // with run=1 (seam open), picks a run (the run path carries no run=1, so
    // the detail closes it), and Back returns to the URL that asked for it
    // (the seam opens again).
    var seamSay = function (name) {
      post(name, "run=" + (document.body.dataset.runTicket || "-") +
        " path=" + location.pathname + " view=" + (document.body.dataset.view || "?"));
    };
    var pickLane = function (then) {
      // The lane's own run identity rides the query as a second run=, so the
      // pick names the lane the journal serves rather than a query word: the
      // seeded journal holds one run, and its lane is the first one painted.
      // The window covers the page's own boot: the board read, the URL open,
      // and the timeline's lane read.
      var sel = "#timeline-lanes a.timeline-lane[data-run]";
      var tries = 0;
      var step = function () {
        var node = document.querySelector(sel);
        if (node) {
          node.click();
          setTimeout(function () { seamSay("after-pick"); then(); }, 700);
          return;
        }
        if (++tries < 150) { setTimeout(step, 100); return; }
        post("pick-miss", "seamclick path=" + location.pathname +
          " view=" + (document.body.dataset.view || "?"));
        then();
      };
      step();
    };
    setTimeout(function () {
      seamSay("at-open");
      pickLane(function () {
        history.back();
        setTimeout(function () {
          seamSay("after-back");
          post("done", "seamclick-complete");
        }, 1500);
      });
    }, settle);
    return;
  }

  if (MODE === "rtcold") {
    // CDT-869 AC2: the cold load of /runs?run=1 opens the dialog and keeps the
    // parameter the URL asked for; the operator's close is what clears it, with
    // replaceState, so the bar lands on /runs and the history grows by nothing.
    // The window covers the page's own boot: the board read, the first paint,
    // and the URL open that follows the read — the boot's second open is the
    // one that used to clear the bar out from under the open dialog.
    var rtSay = function (name) {
      post(name, "run=" + (document.body.dataset.runTicket || "-") +
        " path=" + location.pathname + " q=" + location.search +
        " hist=" + history.length);
    };
    setTimeout(function () {
      rtSay("rt-open");
      var verb = document.getElementById("rt-close");
      if (verb) { verb.click(); }
      setTimeout(function () {
        rtSay("rt-closed");
        post("done", "rtcold-complete");
      }, 600);
    }, settle + 500);
    return;
  }

  if (MODE === "todaydigest") {
    // CDT-872 AC2: the Today digest's decisions band is the served day-card
    // read, painted live. The lane reads the painted rows out of the DOM, so the
    // witness is the page's own render path, not a fixture.
    var band = function () {
      var host = document.getElementById("summary-decisions");
      var rows = host ? host.querySelectorAll("a.line[data-run]") : [];
      var out = [];
      var cell = function (n, sel) {
        var c = n.querySelector(sel);
        return c ? c.textContent.replace(/\s+/g, " ").trim() : "-";
      };
      for (var i = 0; i < rows.length; i++) {
        out.push(cell(rows[i], ".line-id") + "/" + cell(rows[i], ".line-ti") +
          "/" + cell(rows[i], ".line-tag") + "/" + cell(rows[i], ".line-when"));
      }
      var empty = host ? host.querySelector("p.empty") : null;
      post("band", "rows=" + rows.length +
        " empty=" + (empty ? empty.textContent.replace(/\s+/g, " ").trim() : "-") +
        " first=" + (out[0] || "-"));
    };
    setTimeout(function () {
      band();
      setTimeout(function () { post("done", "todaydigest-complete"); }, 300);
    }, settle + 400);
    return;
  }

  if (MODE === "rtmouse") {
    // CDT-869 AC3: this page is driven from outside it. rtmouse dispatches the
    // browser's own mouse and Tab events over the DevTools protocol and records
    // every reading as its own witness, the done that closes the wave included.
    // A click the page synthesises fires the row's listener on a node the
    // field's blur has already removed — the very defect — so nothing here
    // touches the dialog. The snippet keeps the page-fault witnesses running.
    return;
  }

  setTimeout(function () { post("done", "idle"); }, settle + 1000);
})();
SNIP

cat > "$STAGED/inner.sh" <<'INNER'
#!/usr/bin/env bash
# The lane, inside the pinned container. One namespace: chiefd + proxy +
# chromium. Every write is under the tmpfs at /tmp.
set -u
BIN=/work/bin
DB=/tmp/dl/run.db
LOG=/tmp/dl/proxy.log
RUN=qa-819
CARDRUN=qa-872-card
SESS=s-qa-819
export HOME=/tmp/dlhome DEVTEAM_MROOT=/tmp/dl/store DEVTEAM_STALL_LIMIT=270
mkdir -p /tmp/dl /tmp/dlhome /tmp/dl/work
# CDT-869 AC3: the dialog's suggestions are served data — GET /v1/tickets reads
# the plugin-owned backlog store through skills/backlog/sweep.sh merge-open, and
# the lane ships no store. So the lane stages the store's shape in the tmpfs:
# the dev-team manifest (the seam resolves its plugin root from the same MROOT)
# and the verb's own JSONL answer. The wave reads the list and never routes, so
# no other seam is reached.
mkdir -p /tmp/dl/store/.claude-plugin /tmp/dl/store/skills/backlog
printf '%s\n' '{"name":"dev-team","version":"0.0.0-lane"}' \
  > /tmp/dl/store/.claude-plugin/plugin.json
cat > /tmp/dl/store/skills/backlog/sweep.sh <<'SWEEP'
#!/usr/bin/env bash
# The lane's stand-in for `sweep.sh merge-open`: two open items in the verb's
# own JSONL shape. The seam reads it and writes nothing.
printf '%s\n' '{"linear_id":"CDT-869","slug":"run-ticket-dialog","title":"Chief Run a ticket dialog","status":"ready"}'
printf '%s\n' '{"linear_id":"CDT-870","slug":"route-page-retired","title":"The route page is retired","status":"open"}'
SWEEP
chmod +x /tmp/dl/store/skills/backlog/sweep.sh
# The transcript tree is keyed by the chiefd working directory (chief/output.go).
cd /tmp/dl/work || exit 1
PROJ=$(printf '%s' /tmp/dl/work | sed 's/[^A-Za-z0-9]/-/g')
TDIR=$HOME/.claude/projects/$PROJ
mkdir -p "$TDIR"
: > "$LOG"
FAILED=0
CHIEFD=0; PROXY=0; PROXY_SLOW=0; PIDS=""
# The real-input wave (CDT-869 AC3) opens Chromium's DevTools socket on a port
# of its own; no other wave needs one, so the flag stays empty for them.
CDP_FLAG=""
CDP_PORT=9223

now() { date +%s%3N; }
ok()  { echo "ok   ($1) $2"; }
bad() { echo "FAIL ($1) $2"; FAILED=1; }
urldec() { local s="${1-}"; if [ "$#" -eq 0 ]; then s=$(cat); fi; printf '%b' "${s//%/\\x}"; }

# start_chiefd launches the product, then gates on the stream.
start_chiefd() {
  "$BIN/chiefd" --addr 127.0.0.1:8110 --db "$DB" >/tmp/dl/chiefd.log 2>&1 &
  CHIEFD=$!
  local i
  for i in 1 2 3 4 5 6 7 8 9 10; do
    if "$BIN/ssecat" --url http://127.0.0.1:8110/v1/stream --once >/dev/null 2>&1; then
      return 0
    fi
    sleep 0.5
  done
  return 1
}

# wlines NAME PAGE -> every decoded witness text for NAME on PAGE, in order.
wlines() {
  awk -v n="$1" -v pg="$2" '
    $2 == "GET" && index($3, "/witness?name=" n "&ts=") == 1 && index($3, "&page=" pg "&") {
      line = $3; sub(/^.*&text=/, "", line); print line }' "$LOG" | urldec
}
# wlast NAME PAGE -> the last decoded witness text for NAME on PAGE.
wlast() { wlines "$1" "$2" | tail -1; }
# field TEXT KEY -> the value of KEY= in a witness text.
field() { printf '%s\n' "$1" | tr ' ' '\n' | sed -n "s/^$2=//p" | tail -1; }

# wait_for COND LIMIT: a gate on the log, never an assertion.
wait_for() {
  local cond="$1" limit="$2" waited=0
  while [ "$waited" -lt "$limit" ]; do
    if eval "$cond"; then return 0; fi
    sleep 0.1; waited=$((waited + 100))
  done
  return 1
}

# open_page TAG PATH MODE [PORT] — one live Chromium on one path. A path that
# already carries a query (a Runs mode, ?run=1) joins the lane's identity with
# "&", so the page's own view/run words and the lane's page/mode words share one
# query (CDT-867 AC3).
open_page() {
  local tag=$1 path=$2 mode=$3 port=${4:-8111} join="?"
  case "$path" in *\?*) join="&" ;; esac
  # shellcheck disable=SC2086
  timeout 150 chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --user-data-dir=/tmp/prof-"$tag" --window-size=1280,820 $CDP_FLAG \
    "http://127.0.0.1:$port$path${join}page=$tag&mode=$mode&run=$RUN&card=$CARDRUN" \
    >"/tmp/dl/chromium-$tag.log" 2>&1 &
  PIDS="$PIDS $!"
}
# run_wave SPECS… — TAG:PATH:MODE[:PORT] specs, one Chromium each, all closed
# on exit. WAVE_AC names the AC the readiness gate reports under.
run_wave() {
  PIDS=""
  local spec tag ac="${WAVE_AC:-AC2}"
  # WAVE_WAIT names the witness the wave waits on before the page is closed:
  # "done" everywhere, except the slow wave, which must hold the page open
  # through the landed sample at 14 s (the driver's render review, CDT-819).
  local wait_name=${WAVE_WAIT:-done}
  for spec in "$@"; do
    tag=${spec%%:*}
    open_page "$tag" "$(printf '%s' "$spec" | cut -d: -f2)" \
      "$(printf '%s' "$spec" | cut -d: -f3)" "$(printf '%s' "$spec" | cut -s -d: -f4)"
  done
  for spec in "$@"; do
    tag=${spec%%:*}
    if ! wait_for "[ -n \"\$(wlast $wait_name $tag)\" ]" 90000; then
      bad "$ac" "page $tag never reported $wait_name"
    fi
  done
  for p in $PIDS; do kill "$p" 2>/dev/null; done
  PIDS=""
}

# mouse_wave TAG PATH MODE — one live page whose DevTools socket the rtmouse
# driver drives: the mouse and Tab events are Chromium's own, so the blur race
# a page-synthesised click hides is in play. The wave waits on the driver's own
# done witness — in this mode the page's snippet reports faults only.
mouse_wave() {
  local tag=$1 path=$2 mode=$3 ac="${WAVE_AC:-AC3}"
  PIDS=""
  CDP_FLAG="--remote-debugging-port=$CDP_PORT"
  open_page "$tag" "$path" "$mode"
  CDP_FLAG=""
  "$BIN/rtmouse" --debug "127.0.0.1:$CDP_PORT" \
    --witness "http://127.0.0.1:8111/witness" --page "$tag" --match "page=$tag" \
    >"/tmp/dl/rtmouse-$tag.log" 2>&1 &
  PIDS="$PIDS $!"
  if ! wait_for "[ -n \"\$(wlast done $tag)\" ]" 120000; then
    bad "$ac" "the real-input driver never reported done on $tag"
  fi
  for p in $PIDS; do kill "$p" 2>/dev/null; done
  PIDS=""
}

# --- bring the lane up -------------------------------------------------
start_chiefd || { echo "FAIL (lane) chiefd readiness gate: /v1/stream never answered"; exit 1; }
ok lane "chiefd readiness gate: /v1/stream answered"
"$BIN/dlproxy" --listen 127.0.0.1:8111 --upstream http://127.0.0.1:8110 \
  --root /work/web --log "$LOG" >/tmp/dl/proxy.err 2>&1 &
PROXY=$!
if ! wait_for '"$BIN/ssecat" --url http://127.0.0.1:8111/v1/version --once >/dev/null 2>&1' 8000; then
  echo "FAIL (lane) the proxy never answered on 127.0.0.1:8111"; cat /tmp/dl/proxy.err; exit 1
fi
ok lane "the proxy answers on 127.0.0.1:8111 (page + /v1 forward)"

# The slow-chiefd front door (CDT-819 AC1): the same page, the same chiefd, and
# every board read held for 12 s. A refresh of a deep link must paint the place
# the path names inside that window, not the markup's default view.
SLOW=12000
"$BIN/dlproxy" --listen 127.0.0.1:8112 --upstream http://127.0.0.1:8110 \
  --root /work/web --log "$LOG" --delay-reads ${SLOW}ms >/tmp/dl/proxy-slow.err 2>&1 &
PROXY_SLOW=$!
if ! wait_for '"$BIN/ssecat" --url http://127.0.0.1:8112/v1/version --once >/dev/null 2>&1' 8000; then
  echo "FAIL (lane) the slow proxy never answered on 127.0.0.1:8112"; cat /tmp/dl/proxy-slow.err; exit 1
fi
ok lane "the slow proxy answers on 127.0.0.1:8112 (board reads held ${SLOW} ms)"

# One run, in the journal's own ladder: claim, start, then the agent rows.
"$BIN/seed" --db "$DB" --run "$RUN" --kind run_claimed --payload '{"owner":"node-a","token":1}' >/dev/null
"$BIN/seed" --db "$DB" --run "$RUN" --kind run_started --payload '{"stall_limit_s":270}' >/dev/null
"$BIN/seed" --db "$DB" --run "$RUN" --start /usr/bin/claude >/dev/null
"$BIN/seed" --db "$DB" --run "$RUN" --session "$SESS" >/dev/null
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"DEEPLINK-TAIL the bounded tail"}]}}' > "$TDIR/$SESS.jsonl"
# A journal with rows, so the detail page's journal panel has content to focus.
for i in $(seq 1 60); do
  "$BIN/seed" --db "$DB" --run "$RUN" --kind heartbeat --payload '{"owner":"node-a","token":1}' >/dev/null
done
if ! timeout 60 chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --user-data-dir=/tmp/prof-check --window-size=1280,820 --dump-dom \
    http://127.0.0.1:8111/v1/runs 2>/dev/null | grep -q "$RUN"; then
  echo "FAIL (lane) /v1/runs through the proxy does not name the seeded run $RUN"; exit 1
fi
ok lane "the seeded run $RUN answers /v1/runs"

# CDT-872 AC2: a second, finished run that carries a ticket, and the card the
# operator answered on it today. The day's cards ride the digest read alone
# (chief/api.go's gate), so the Today page is the only reader that paints them,
# and the card file is the ledger chiefd reads (.claude/autopilot/<ticket>.jsonl).
# The run is finished: the Chat seed names the finished run, so the mention chip
# the pick lane drives beside the day's card is this run's.
"$BIN/seed" --db "$DB" --run "$CARDRUN" --kind run_claimed \
  --payload '{"owner":"node-a","token":1,"ticket":"CDT-872"}' >/dev/null
"$BIN/seed" --db "$DB" --run "$CARDRUN" --kind run_started \
  --payload '{"stall_limit_s":270}' >/dev/null
"$BIN/seed" --db "$DB" --run "$CARDRUN" --kind run_completed --payload '{"outcome":"ok"}' >/dev/null
mkdir -p /tmp/dl/store/.claude/autopilot
CARD_TS=$(date -u +%Y-%m-%dT%H:%M:%SZ)
CARD_JSON="{\"ts\":\"$CARD_TS\",\"gate\":\"ship-choice\",\"decision\":\"merge\",\"decided_by\":\"operator\",\"actor\":\"claude-opus-driver\",\"run_id\":\"$CARDRUN\"}"
printf '%s\n' "$CARD_JSON" > /tmp/dl/store/.claude/autopilot/CDT-872.jsonl
timeout 60 chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --user-data-dir=/tmp/prof-card --window-size=1280,820 --dump-dom \
    "http://127.0.0.1:8111/v1/runs?digest=today" > /tmp/dl/digest.dom 2>/tmp/dl/digest.err
if ! grep -q 'ship-choice' /tmp/dl/digest.dom; then
  echo "FAIL (lane) the digest read serves no card for $CARDRUN"
  echo "--- card file:"; cat /tmp/dl/store/.claude/autopilot/CDT-872.jsonl
  echo "--- digest.dom:"; head -c 700 /tmp/dl/digest.dom
  exit 1
fi
ok lane "the digest read serves the day's card for $CARDRUN"

# --- AC2 / AC3: a refresh keeps the view and the run -------------------
# Row shape: TAG PATH WANTVIEW CANONICAL KIND [want]
#   kind=view  the pane is a view; kind=detail the run-detail overlay is raised.
#   For /runs/{id}/output the want is the focused panel; for /events it is the
#   scroll offset the focus path earns, compared with the plain run path.
#   want=open (CDT-867 AC2) asks that the paint of this URL carries the open
#   Run a ticket state.
# CDT-867 AC3/AC4: an old path is replaced in place, so its canonical column is
# its new home; a Runs view mode rides the query and its path is /runs.
# CDT-870 AC1/AC8: a run path is no longer a view of its own — it is the Runs
# list with the overlay over it — so the run rows' place is runs/list and the
# overlay's raised state is the detail column's own witness.
ROWS="
today|/today|summary|/today|view|-
needs|/needs|triage|/needs|view|-
runs|/runs|runs/list|/runs|view|-
mode-board|/runs?view=board|runs/board|/runs|view|-
mode-timeline|/runs?view=timeline|runs/timeline|/runs|view|-
mode-junk|/runs?view=zx|runs/list|/runs|view|-
seam|/runs?run=1|runs/list|/runs|view|open
redir-board|/board|runs/board|/runs|view|-
redir-timeline|/timeline|runs/timeline|/runs|view|-
redir-console|/console|runs/list|/runs|view|-
redir-route|/route|runs/list|/runs|view|open
alias-summary|/summary|summary|/today|view|-
alias-triage|/triage|triage|/needs|view|-
alias-kanban|/kanban|runs/board|/runs|view|-
run|/runs/$RUN|runs/list|RUNPATH|detail|-
run-seam|/runs/$RUN?run=1|runs/list|RUNPATH|detail|open
run-out|/runs/$RUN/output|runs/list|RUNOUT|detail|detail-output
run-ev|/runs/$RUN/events|runs/list|RUNEV|detail|-
"

echo "table: path | before refresh (view path) | after refresh (view path) | verdict"
run_wave "today:/today:refresh" "needs:/needs:refresh" "runs:/runs:refresh"
run_wave "mode-board:/runs?view=board:refresh" "mode-timeline:/runs?view=timeline:refresh" \
  "mode-junk:/runs?view=zx:refresh"
run_wave "seam:/runs?run=1:refresh" "redir-board:/board:refresh" \
  "redir-timeline:/timeline:refresh"
run_wave "redir-console:/console:refresh" "redir-route:/route:refresh" \
  "alias-summary:/summary:refresh"
run_wave "alias-triage:/triage:refresh" "alias-kanban:/kanban:refresh"
run_wave "run:/runs/$RUN:refresh" "run-seam:/runs/$RUN?run=1:refresh" \
  "run-out:/runs/$RUN/output:refresh" "run-ev:/runs/$RUN/events:refresh"

SY_BASE=""
printf '%s\n' "$ROWS" | while IFS='|' read -r tag path want canon kind extra || [ -n "$tag" ]; do
  [ -n "$tag" ] || continue
  before=$(wlines paint "$tag" | grep 'load=1 ' | tail -1)
  after=$(wlines paint "$tag" | grep -E 'load=[2-9] ' | tail -1)
  bv=$(field "$before" view); bp=$(field "$before" path)
  av=$(field "$after" view);   ap=$(field "$after" path)
  ad=$(field "$after" detail)
  wantpath="$canon"
  case "$canon" in
    RUNPATH) wantpath="/runs/$RUN" ;;
    RUNOUT)  wantpath="/runs/$RUN/output" ;;
    RUNEV)   wantpath="/runs/$RUN/events" ;;
  esac
  verdict=PASS
  [ "$bv" = "$want" ] || verdict=FAIL
  [ "$av" = "$want" ] || verdict=FAIL
  [ "$ap" = "$wantpath" ] || verdict=FAIL
  if [ "$kind" = detail ]; then
    [ "$ad" = true ] || verdict=FAIL
  fi
  if [ "$extra" = open ]; then
    # CDT-867 AC2: the URL's paint opens the seam. The canonical write keeps the
    # page's path, so a refresh of that path paints the page closed — the seam
    # is the URL's open verb, not a place in the history.
    [ "$(field "$before" run)" = open ] || verdict=FAIL
  fi
  if [ "$tag" = run-out ]; then
    # /output focuses the session-output panel: the page's focus answers it.
    [ "$(field "$after" focus)" = detail-output ] || verdict=FAIL
    [ "$(field "$before" focus)" = detail-output ] || verdict=FAIL
  fi
  if [ "$tag" = run-ev ]; then
    # /events focuses the journal panel. The panel carries no tabindex, so its
    # focus shows as its place on the page (the pane scrolls inside its own
    # box, so the window never moves). AC3's property is that the place the
    # focus path painted survives the refresh, identical to the paint before
    # it, on the same run.
    btop=$(field "$before" etop); atop=$(field "$after" etop)
    [ -n "$btop" ] && [ "$btop" = "$atop" ] || verdict=FAIL
    [ "$(field "$before" focus)" = "$(field "$after" focus)" ] || verdict=FAIL
  fi
  printf 'table: %-14s | %-22s | %-22s | %s\n' "$path" "$bv $bp" "$av $ap" "$verdict"
done > /tmp/dl/table.txt
cat /tmp/dl/table.txt
grep -q 'FAIL$' /tmp/dl/table.txt && FAILED=1
nrows=$(grep -c '^table: /' /tmp/dl/table.txt)
if [ "$nrows" -eq 18 ]; then
  ok AC2 "the refresh table holds all 18 rows (7 canonical paths, 4 redirects, 3 aliases, 4 run paths)"
else
  bad AC2 "the refresh table holds $nrows rows, want 18"
fi
nkeep=$(grep -c '| PASS$' /tmp/dl/table.txt)
if [ "$nkeep" -eq 18 ]; then
  ok AC2 "a refresh keeps the view on every view path and keeps the run on every run path ($nkeep/18 rows)"
else
  bad AC2 "a refresh lost the place on $((18 - nkeep)) of 18 rows (see the table)"
fi

# CDT-872 AC2: the Today page asks for the day's cards. chief/api.go serves
# `today_cards` only under the digest gate, so a Today page that reads the plain
# /v1/runs prints "No decision-card was answered today" on every real day. The
# proxy log is the record of the reads the page itself made, query included.
NGATE=$(grep -c ' GET /v1/runs?digest=today' "$LOG")
NPLAIN=$(grep -c ' GET /v1/runs$' "$LOG")
if [ "$NGATE" -ge 1 ] && [ "$NPLAIN" -ge 1 ]; then
  ok AC2 "the Today page's own read carries the digest gate ($NGATE gated reads beside $NPLAIN plain board reads)"
else
  bad AC2 "the page made $NGATE gated and $NPLAIN plain board reads: the Today view must read /v1/runs?digest=today"
fi

# CDT-872 AC2, painted live: the decisions band names the card the operator
# answered today — the run key, the gate and verb, `decided_by`, and the time.
WAVE_AC=AC2 run_wave "today-digest:/today:todaydigest"
BD=$(wlast band today-digest)
BROWS=$(field "$BD" rows)
BFIRST=$(printf '%s' "$BD" | sed -n 's/.*first=//p')
if [ "$BROWS" = 1 ] && printf '%s' "$BFIRST" | grep -q 'CDT-872' \
  && printf '%s' "$BFIRST" | grep -q 'ship-choice' \
  && printf '%s' "$BFIRST" | grep -q 'merge' \
  && printf '%s' "$BFIRST" | grep -q 'decided_by operator' \
  && printf '%s' "$BFIRST" | grep -qE '[0-9]{2}:[0-9]{2}Z'; then
  ok AC2 "the live Today digest paints the day's card: $BFIRST"
else
  bad AC2 "the live Today digest's decisions band reads: ${BD:-none}"
fi

# --- the paint never waits on the board read (the CDT-819 repro) --------
# The slow proxy holds GET /v1/runs, /v1/queue, and /v1/checks for 12 s — the
# shape of a chiefd answering behind its journal writes. The shipped markup
# paints the default view, so a URL open that waits on that read reads the
# home view for the whole window. The refreshed page must paint the place its
# path names inside it.
echo "table: path with every board read held 12 s | paint at 900 ms | verdict"
WAVE_AC=AC2 WAVE_WAIT=landed run_wave "slow-board:/board:slow:8112" "slow-run:/runs/$RUN:slow:8112"
: > /tmp/dl/slow.txt
# CDT-870 AC1: the run path's place is the Runs list with the overlay raised,
# so a run row names its view and asks for the overlay in a fourth field.
for spec in "slow-board:/board:runs/board" "slow-run:/runs/$RUN:runs/list:overlay"; do
  tag=${spec%%:*}; rest=${spec#*:}; wantp=${rest%%:*}; rest2=${rest#*:}
  wantv=${rest2%%:*}; ovl=${rest2#*:}
  early=$(wlast early "$tag")
  ev=$(field "$early" view); ep=$(field "$early" path); ed=$(field "$early" detail)
  verdict=PASS
  [ "$ev" = "$wantv" ] || verdict=FAIL
  [ "$ep" = "$wantp" ] || verdict=FAIL
  if [ "$ovl" = overlay ]; then [ "$ed" = true ] || verdict=FAIL; fi
  printf 'table: %-26s | %-22s | %s\n' "$wantp" "${ev:-none} ${ep:-none}" "$verdict"
  echo "$tag $verdict" >> /tmp/dl/slow.txt
done
if [ "$(grep -c ' PASS$' /tmp/dl/slow.txt)" -eq 2 ]; then
  ok AC2 "the refresh paints the path's place while every board read is held 12 s (view path and run path)"
else
  bad AC2 "the refresh sat on the markup's default view while the board read was held ($(grep -c ' PASS$' /tmp/dl/slow.txt) of 2 rows pass)"
fi

# The driver's render review (CDT-819, CDT-822): the live box's board read is
# slow (~7.7 s), so the place must also survive the read landing. The landed
# witness samples the page 14 s in — after the held reads have answered — and
# the deep link's view and run must still be painted. The seeded run wears no
# host and no ticket title, so its landed crumb is the key law's "ad hoc"
# word; the reading state's placeholder crumb is "probe" (a run key a row
# that is not in the held rows carries). A crumb still reading "probe" at
# 14 s names a run that never opened.
echo "table: path with every board read held 12 s | paint at 14 s (after the read lands) | verdict"
: > /tmp/dl/slow-landed.txt
# CDT-867 AC4: by the landed sample the redirect has landed — the bar carries the
# old path's new home (/runs), the view it painted is the same one.
for spec in "slow-board:/runs:runs/board" "slow-run:/runs/$RUN:runs/list:overlay"; do
  tag=${spec%%:*}; rest=${spec#*:}; wantp=${rest%%:*}; rest2=${rest#*:}
  wantv=${rest2%%:*}; ovl=${rest2#*:}
  landed=$(wlast landed "$tag")
  lv=$(field "$landed" view); lp=$(field "$landed" path); ld=$(field "$landed" detail); lc=$(field "$landed" crumb)
  verdict=PASS
  [ "$lv" = "$wantv" ] || verdict=FAIL
  [ "$lp" = "$wantp" ] || verdict=FAIL
  if [ "$ovl" = overlay ]; then
    [ "$ld" = true ] || verdict=FAIL
    case "$lc" in probe|"") verdict=FAIL ;; esac
  fi
  printf 'table: %-26s | %-38s | %s\n' "$wantp" "${lv:-none} ${lp:-none} crumb=${lc:-none}" "$verdict"
  echo "$tag $verdict" >> /tmp/dl/slow-landed.txt
done
if [ "$(grep -c ' PASS$' /tmp/dl/slow-landed.txt)" -eq 2 ]; then
  ok AC2 "the place survives the held read landing — the view and run are still painted at 14 s (2 of 2 rows)"
else
  bad AC2 "the read landing reset the place ($(grep -c ' PASS$' /tmp/dl/slow-landed.txt) of 2 landed rows pass)"
fi

# --- AC4: every navigation writes the URL ------------------------------
WAVE_AC=AC4 run_wave "rail:/:rail" "pick:/:pick"

echo "table: rail click | address bar | verdict"
: > /tmp/dl/nav.txt
# CDT-867 AC1/AC3: the rail's four rows, the Runs modes on their one path, and
# the header verb, which opens the seam and writes no route of its own.
for pair in summary:/today triage:/needs runs/list:/runs chat:/chat \
            runs/board:/runs runs/timeline:/runs verb:/today; do
  v=${pair%%:*}; wantp=${pair#*:}
  line=$(wlines nav rail | grep -F "view=$v " | tail -1)
  got=$(field "$line" path)
  verdict=PASS
  [ "$got" = "$wantp" ] || verdict=FAIL
  if [ "$v" = verb ]; then
    [ "$(field "$line" run)" = open ] || verdict=FAIL
  fi
  printf 'table: %-10s | %-16s | %s\n' "$v" "${got:-none}" "$verdict"
  echo "$v $verdict" >> /tmp/dl/nav.txt
done
if [ "$(grep -c ' PASS$' /tmp/dl/nav.txt)" -eq 7 ]; then
  ok AC4 "every rail click writes its view's canonical path (7 of 7: the 4 rail rows, the 2 Runs modes, the header verb)"
else
  bad AC4 "a rail click wrote no path ($(grep -c ' PASS$' /tmp/dl/nav.txt) of 7 rows pass)"
fi

echo "table: run pick | address bar | verdict"
: > /tmp/dl/pick.txt
for pair in timeline:/runs/$RUN kanban:/runs/$RUN chat:/runs/$CARDRUN; do
  s=${pair%%:*}; wantp=${pair#*:}
  line=$(wlines pick pick | grep -F "surface=$s " | tail -1)
  got=$(field "$line" path)
  verdict=PASS
  [ "$got" = "$wantp" ] || verdict=FAIL
  printf 'table: %-10s | %-22s | %s\n' "$s" "${got:-none}" "$verdict"
  echo "$s $verdict" >> /tmp/dl/pick.txt
done
if [ "$(grep -c ' PASS$' /tmp/dl/pick.txt)" -eq 3 ]; then
  ok AC4 "every run pick writes the run's path (timeline lane, kanban card, chat row)"
else
  bad AC4 "a run pick wrote no run path ($(grep -c ' PASS$' /tmp/dl/pick.txt) of 3 rows pass)"
fi

# CDT-867 AC2: the shortcut is the seam's, from any page, and writes no route.
SEAM=$(wlast seam pick)
if [ "$(field "$SEAM" run)" = open ] && [ "$(field "$SEAM" path)" = "/runs/$CARDRUN" ]; then
  ok AC2 "⌘K opens the seam on the run page and writes no route (run=open path=$(field "$SEAM" path))"
else
  bad AC2 "the shortcut did not open the seam (${SEAM:-no seam witness})"
fi

# CDT-867 AC4: the open state is the URL's on the run detail's branch too. The
# page opens on the timeline mode with run=1, picks a run, and comes Back.
WAVE_AC=AC4 run_wave "seamclick:/runs?view=timeline&run=1:seamclick"
ATOPEN=$(wlast at-open seamclick)
AFTER=$(wlast after-pick seamclick)
BACK=$(wlast after-back seamclick)
if [ "$(field "$ATOPEN" run)" = open ] && [ "$(field "$ATOPEN" path)" = "/runs" ]; then
  ok AC4 "the open URL paints the seam on the Runs page (run=open path=/runs)"
else
  bad AC4 "the open URL did not paint the seam (${ATOPEN:-no at-open witness})"
fi
if [ -z "$AFTER" ]; then
  bad AC4 "the run pick never reported the seam state"
elif [ "$(field "$AFTER" run)" = "-" ] && [ "$(field "$AFTER" path)" = "/runs/$RUN" ]; then
  ok AC4 "a run pick off /runs?run=1 closes the seam on the run's own path (run=- path=$(field "$AFTER" path))"
else
  bad AC4 "the seam rode into the run detail (${AFTER})"
fi
if [ "$(field "$BACK" run)" = open ] && [ "$(field "$BACK" path)" = "/runs" ]; then
  ok AC4 "Back onto the URL that carried run=1 opens the seam again (run=open path=/runs)"
else
  bad AC4 "Back did not re-derive the seam from the URL (${BACK:-no after-back witness})"
fi

# --- CDT-869 AC2: the cold load keeps its parameter; the close clears it ----
# The deep link's open verb is the URL's, so the paint that opens the dialog
# writes no history: the bar keeps ?run=1 while the dialog is up, and the
# operator's close is the write that clears it — a replace, never a push.
WAVE_AC=AC2 run_wave "rtcold:/runs?run=1:rtcold"
RTO=$(wlast rt-open rtcold)
RTC=$(wlast rt-closed rtcold)
if [ -z "$RTO" ] || [ -z "$RTC" ]; then
  bad AC2 "the cold-load page never reported the dialog (${RTO:-no rt-open} / ${RTC:-no rt-closed})"
else
  OQ=$(field "$RTO" q); CQ=$(field "$RTC" q)
  case "$OQ" in *run=1*) OKEEP=1 ;; *) OKEEP=0 ;; esac
  case "$CQ" in *run=1*) CCLEAR=0 ;; *) CCLEAR=1 ;; esac
  if [ "$(field "$RTO" run)" = open ] && [ "$OKEEP" = 1 ]; then
    ok AC2 "a cold load of /runs?run=1 opens the dialog and keeps the parameter (run=open q=$OQ)"
  else
    bad AC2 "the cold load lost the dialog or its parameter ($RTO)"
  fi
  if [ "$(field "$RTC" run)" = "-" ] && [ "$CCLEAR" = 1 ] \
    && [ "$(field "$RTC" path)" = "/runs" ] \
    && [ "$(field "$RTC" hist)" = "$(field "$RTO" hist)" ]; then
    ok AC2 "closing a ?run=1 dialog clears run with replaceState (q=${CQ:-none} hist=$(field "$RTC" hist), path=/runs)"
  else
    bad AC2 "the close did not clear the parameter in place ($RTC)"
  fi
fi

# --- CDT-869 AC3: a real mouse and a real Tab reach the rows ----------------
# The rows are the operator's path to a served ticket, and the race lives
# between the browser's mousedown and mouseup: the press focuses the row, the
# field blurs, and a blur handler that hides the list pulls the rows out from
# under the pointer, so the click lands on nothing and the accept never runs.
# A click the page synthesises fires the row's own listener on a detached node
# and cannot see that, so this wave is driven from OUTSIDE the page with
# Chromium's own events (rtmouse, over the DevTools protocol) and read between
# the press and the release. Focus moving out of the field/list pair closes the
# list: the same readings prove both halves coexist.
WAVE_AC=AC3 mouse_wave "rtm" "/runs?run=1" "rtmouse"
RTT=$(wlast rt-typed rtm)
RTP=$(wlast rt-press rtm)
RTR=$(wlast rt-release rtm)
RTI=$(wlast rt-tab-in rtm)
RTO=$(wlast rt-tab-out rtm)
RTL=$(wlast rt-leave rtm)
if [ -z "$RTT" ] || [ -z "$RTP" ] || [ -z "$RTR" ]; then
  bad AC3 "the real-input wave never read the list, the press, and the release (${RTT:-no rt-typed} / ${RTP:-no rt-press} / ${RTR:-no rt-release})"
else
  if [ "$(field "$RTT" rows)" -ge 1 ] 2>/dev/null && [ "$(field "$RTT" hidden)" = false ]; then
    ok AC3 "the typed query paints the served rows ($(field "$RTT" rows) rows, list open)"
  else
    bad AC3 "the typed query painted no rows to click ($RTT)"
  fi
  if [ "$(field "$RTP" hidden)" = false ] && [ "$(field "$RTP" focus)" = rt-ticket ]; then
    ok AC3 "a real press on a row leaves the field focused and the list standing (focus=rt-ticket hidden=false rows=$(field "$RTP" rows))"
  else
    bad AC3 "the press on a row blurred the field and took the list away ($RTP)"
  fi
  if [ "$(field "$RTR" value)" = "CDT-869" ] && [ "$(field "$RTR" hidden)" = true ]; then
    ok AC3 "a real click on a row accepts its id into the field and closes the list (value=CDT-869 hidden=true)"
  else
    bad AC3 "the real click on a row never accepted the ticket ($RTR)"
  fi
fi
if [ -z "$RTI" ] || [ -z "$RTO" ]; then
  bad AC3 "the real-input wave never read the Tab branch (${RTI:-no rt-tab-in} / ${RTO:-no rt-tab-out})"
else
  if [ "$(field "$RTI" hidden)" = false ] && [ "$(field "$RTI" focus)" = rt-opt-0 ]; then
    ok AC3 "Tab from the field lands on a row with the list standing (focus=rt-opt-0 hidden=false)"
  else
    bad AC3 "Tab from the field fell out of the list ($RTI)"
  fi
  case "$(field "$RTO" focus)" in
    rt-opt-*) LEFT=0 ;;
    *) LEFT=1 ;;
  esac
  if [ "$LEFT" = 1 ] && [ "$(field "$RTO" hidden)" = true ]; then
    ok AC3 "Tab on out of the rows closes the list (hidden=true focus=$(field "$RTO" focus))"
  else
    bad AC3 "Tab out of the rows left it standing ($RTO)"
  fi
fi
if [ -z "$RTL" ]; then
  bad AC3 "the real-input wave never read a focus leaving the pair"
elif [ "$(field "$RTL" hidden)" = true ]; then
  ok AC3 "a real click that leaves the field and the list closes the list (hidden=true focus=$(field "$RTL" focus))"
else
  bad AC3 "focus left the field and the list and it stayed standing ($RTL)"
fi

# --- observations (recorded, never asserted) ---------------------------
echo "obs  (lane) witness lines: $(grep -c '/witness?' "$LOG")"
echo "obs  (lane) page faults: jserror=$(grep -c '/witness?name=jserror' "$LOG") jsreject=$(grep -c '/witness?name=jsreject' "$LOG")"
echo "obs  (env)  chromium: $(chromium --version 2>/dev/null || echo unknown)"

for p in $PIDS; do kill "$p" 2>/dev/null; done
kill "$PROXY" 2>/dev/null
kill "$PROXY_SLOW" 2>/dev/null
kill "$CHIEFD" 2>/dev/null
cp "$LOG" /out/proxy.log 2>/dev/null || true
cp /tmp/dl/table.txt /out/table.txt 2>/dev/null || true
for f in /tmp/dl/chromium-*.log /tmp/dl/chiefd.log /tmp/dl/rtmouse-*.log; do cp "$f" /out/ 2>/dev/null || true; done
if [ "$FAILED" -ne 0 ]; then
  echo "deep-links: FAIL (see the FAIL lines and the table above)"
  exit 1
fi
echo "deep-links: PASS (AC2/AC3/AC4)"
INNER

echo "deep-links: staged lane at $STAGED (image $IMAGE)"
START=$(date +%s)
docker run --rm --network=none --user 1000:1000 --read-only --tmpfs /tmp \
  -e HOME=/tmp/dlhome -e DEVTEAM_MROOT=/tmp/dl -e DEVTEAM_STALL_LIMIT=270 \
  -v "$STAGED:/work:ro" -v "$STAGED/out:/out" "$IMAGE" bash /work/inner.sh
RC=$?
if [ "$KEEP" = 1 ] && [ -f "$STAGED/out/proxy.log" ]; then
  cp "$STAGED/out/proxy.log" "${TMPDIR:-/tmp}/cdt819-last-proxy.log"
  echo "deep-links: witness log kept at ${TMPDIR:-/tmp}/cdt819-last-proxy.log (lane $STAGED/out)"
fi
echo "deep-links: container exit $RC, wall $(( $(date +%s) - START )) s"
exit "$RC"
