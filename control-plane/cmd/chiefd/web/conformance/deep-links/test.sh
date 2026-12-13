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
# checkout) records body[data-view], location.pathname, the detail pane, the
# focused panel, and the scroll offset through GET /witness on the lane proxy,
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
# product; seed, ssecat, and dlproxy are this lane's helpers. The Go build
# runs on the host, as the live walk's does (SPEC-049: the build argv).
build() { ( cd "$PLANE" && CGO_ENABLED=0 GOOS=linux go build -o "$STAGED/bin/$1" "./$2" ); }
build chiefd ./cmd/chiefd || { echo "FAIL: chiefd build" >&2; exit 1; }
build seed ./cmd/chiefd/web/conformance/stream/live/seed || { echo "FAIL: seed build" >&2; exit 1; }
build ssecat ./cmd/chiefd/web/conformance/stream/live/ssecat || { echo "FAIL: ssecat build" >&2; exit 1; }
build dlproxy ./cmd/chiefd/web/conformance/deep-links/proxy || { echo "FAIL: dlproxy build" >&2; exit 1; }

# The staged page: the shipped files, with the lane's witness snippet loaded
# before app.js (app.js opens the journal stream at parse time). The checkout
# is untouched. The staged paths are root-absolute: a run path is two segments
# deep, and a relative "app.js" there resolves to /runs/{id}/app.js.
cp "$WEB/index.html" "$WEB/app.js" "$WEB/style.css" "$STAGED/web/"
cp -r "$WEB/fonts" "$STAGED/web/fonts"
sed -e 's#src="/static/app.js"#src="/witness.js"></script><script src="/app.js"#' \
    -e 's#href="/static/style.css"#href="/style.css"#' \
    -e 's#"/static/fonts/#"/fonts/#g' \
    "$WEB/index.html" > "$STAGED/web/index.html"
sed -e 's#"/static/fonts/#"/fonts/#g' "$WEB/style.css" > "$STAGED/web/style.css"

cat > "$STAGED/web/witness.js" <<'SNIP'
// The lane's staged-only witness snippet. It adds no behaviour the page has
// to have: it reads body[data-view], location.pathname, the detail pane, the
// focused panel, and the scroll offset, and posts them to the proxy log.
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
  // The panel's own place on the screen: the detail pane scrolls inside its
  // own box, so a focused panel shows as a moved panel, not as a scrolled
  // window.
  var top = function (id) {
    var n = document.getElementById(id);
    return n ? Math.round(n.getBoundingClientRect().top) : -1;
  };
  var facts = function () {
    var det = document.getElementById("detail");
    var act = document.activeElement;
    return "load=" + loads +
      " view=" + (document.body.dataset.view || "?") +
      " path=" + location.pathname +
      " detail=" + (det ? String(!det.hidden) : "?") +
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

  var navTo = function (view, then) {
    // The rail row is the page's own path to a view. The click goes first:
    // AC4 asks what a click writes, including on the view already shown.
    var nav = document.getElementById("nav-" + view);
    if (nav) { nav.click(); }
    var tries = 0;
    var step = function () {
      if (document.body.dataset.view === view) {
        post("nav", "view=" + view + " path=" + location.pathname);
        setTimeout(then, 500);
        return;
      }
      if (nav) { nav.click(); }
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
    var RAIL = [["summary", "today"], ["triage", "needs"], ["board", "runs"],
      ["kanban", "board"], ["timeline", "timeline"], ["chat", "chat"],
      ["console", "console"]];
    var stepRail = function (i) {
      if (i >= RAIL.length) {
        // /route has no rail row (CDT-763-F2 T13): the view's own verb opens
        // it, so the lane clicks that verb on the page's path to /route.
        navTo("summary", function () {
          var verb = document.getElementById("summary-run-ticket");
          if (verb) { verb.click(); }
          setTimeout(function () {
            post("nav", "view=route path=" + location.pathname);
            post("done", "rail-complete");
          }, 600);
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
              " detail=" + String(!document.getElementById("detail").hidden));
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
    var paletteVerb = function (label, then) {
      document.dispatchEvent(new KeyboardEvent("keydown",
        { key: "k", ctrlKey: true, bubbles: true }));
      var tries = 0;
      var step = function () {
        var opts = document.querySelectorAll("#palette-list a.palette-option, #palette-list button.palette-option");
        for (var i = 0; i < opts.length; i += 1) {
          if (opts[i].textContent.indexOf(label) >= 0) {
            opts[i].click();
            post("pick", "surface=palette path=" + location.pathname);
            setTimeout(then, 700);
            return;
          }
        }
        if (++tries < 60) { setTimeout(step, 100); return; }
        post("pick-miss", "surface=palette path=" + location.pathname);
        setTimeout(then, 300);
      };
      setTimeout(step, 200);
    };
    var rowSel = function (host, cls) {
      return "#" + host + " a." + cls + "[data-run=\"" + RUN + "\"]";
    };
    var chain = function () {
      pickFrom("console", rowSel("ticket-groups", "run-pick"), "console", function () {
        pickFrom("kanban", rowSel("kanban-columns", "kanban-card-pick"), "kanban", function () {
          paletteVerb("Open session output", function () {
            post("done", "pick-complete");
          });
        });
      });
    };
    setTimeout(chain, settle);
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
SESS=s-qa-819
export HOME=/tmp/dlhome DEVTEAM_MROOT=/tmp/dl DEVTEAM_STALL_LIMIT=270
mkdir -p /tmp/dl /tmp/dlhome /tmp/dl/work
# The transcript tree is keyed by the chiefd working directory (chief/output.go).
cd /tmp/dl/work || exit 1
PROJ=$(printf '%s' /tmp/dl/work | sed 's/[^A-Za-z0-9]/-/g')
TDIR=$HOME/.claude/projects/$PROJ
mkdir -p "$TDIR"
: > "$LOG"
FAILED=0
CHIEFD=0; PROXY=0; PROXY_SLOW=0; PIDS=""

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

# open_page TAG PATH MODE [PORT] — one live Chromium on one path.
open_page() {
  local tag=$1 path=$2 mode=$3 port=${4:-8111}
  timeout 150 chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --user-data-dir=/tmp/prof-"$tag" --window-size=1280,820 \
    "http://127.0.0.1:$port$path?page=$tag&mode=$mode&run=$RUN" \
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

# --- AC2 / AC3: a refresh keeps the view and the run -------------------
# Row shape: TAG PATH WANTVIEW CANONICAL KIND [want]
#   kind=view  the pane is a view; kind=detail  the pane is the run page.
#   For /runs/{id}/output the want is the focused panel; for /events it is the
#   scroll offset the focus path earns, compared with the plain run path.
ROWS="
today|/today|summary|/today|view|-
needs|/needs|triage|/needs|view|-
runs|/runs|board|/runs|view|-
board|/board|kanban|/board|view|-
timeline|/timeline|timeline|/timeline|view|-
chat|/chat|chat|/chat|view|-
console|/console|console|/console|view|-
route|/route|route|/route|view|-
alias-summary|/summary|summary|/today|view|-
alias-triage|/triage|triage|/needs|view|-
alias-kanban|/kanban|kanban|/board|view|-
run|/runs/$RUN|detail|RUNPATH|detail|-
run-out|/runs/$RUN/output|detail|RUNOUT|detail|detail-output
run-ev|/runs/$RUN/events|detail|RUNEV|detail|-
"

echo "table: path | before refresh (view path) | after refresh (view path) | verdict"
run_wave "today:/today:refresh" "needs:/needs:refresh" "runs:/runs:refresh"
run_wave "board:/board:refresh" "timeline:/timeline:refresh" "chat:/chat:refresh"
run_wave "console:/console:refresh" "route:/route:refresh" "alias-summary:/summary:refresh"
run_wave "alias-triage:/triage:refresh" "alias-kanban:/kanban:refresh"
run_wave "run:/runs/$RUN:refresh" "run-out:/runs/$RUN/output:refresh" "run-ev:/runs/$RUN/events:refresh"

SY_BASE=""
printf '%s\n' "$ROWS" | while IFS='|' read -r tag path want canon kind _; do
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
if [ "$nrows" -eq 14 ]; then
  ok AC2 "the refresh table holds all 14 rows (8 view paths, 3 aliases, 3 run paths)"
else
  bad AC2 "the refresh table holds $nrows rows, want 14"
fi
nkeep=$(grep -c '| PASS$' /tmp/dl/table.txt)
if [ "$nkeep" -eq 14 ]; then
  ok AC2 "a refresh keeps the view on every view path and keeps the run on every run path ($nkeep/14 rows)"
else
  bad AC2 "a refresh lost the place on $((14 - nkeep)) of 14 rows (see the table)"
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
for spec in "slow-board:/board:kanban" "slow-run:/runs/$RUN:detail"; do
  tag=${spec%%:*}; rest=${spec#*:}; wantp=${rest%%:*}; wantv=${rest##*:}
  early=$(wlast early "$tag")
  ev=$(field "$early" view); ep=$(field "$early" path); ed=$(field "$early" detail)
  verdict=PASS
  [ "$ev" = "$wantv" ] || verdict=FAIL
  [ "$ep" = "$wantp" ] || verdict=FAIL
  if [ "$wantv" = detail ]; then [ "$ed" = true ] || verdict=FAIL; fi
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
for spec in "slow-board:/board:kanban" "slow-run:/runs/$RUN:detail"; do
  tag=${spec%%:*}; rest=${spec#*:}; wantp=${rest%%:*}; wantv=${rest##*:}
  landed=$(wlast landed "$tag")
  lv=$(field "$landed" view); lp=$(field "$landed" path); ld=$(field "$landed" detail); lc=$(field "$landed" crumb)
  verdict=PASS
  [ "$lv" = "$wantv" ] || verdict=FAIL
  [ "$lp" = "$wantp" ] || verdict=FAIL
  if [ "$wantv" = detail ]; then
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
for pair in summary:/today triage:/needs board:/runs kanban:/board \
            timeline:/timeline chat:/chat console:/console route:/route; do
  v=${pair%%:*}; wantp=${pair#*:}
  line=$(wlines nav rail | grep -F "view=$v " | tail -1)
  got=$(field "$line" path)
  verdict=PASS
  [ "$got" = "$wantp" ] || verdict=FAIL
  printf 'table: %-10s | %-16s | %s\n' "$v" "${got:-none}" "$verdict"
  echo "$v $verdict" >> /tmp/dl/nav.txt
done
if [ "$(grep -c ' PASS$' /tmp/dl/nav.txt)" -eq 8 ]; then
  ok AC4 "every rail click writes its view's canonical path (8 of 8: the 7 rail rows and the route verb)"
else
  bad AC4 "a rail click wrote no path ($(grep -c ' PASS$' /tmp/dl/nav.txt) of 8 rows pass)"
fi

echo "table: run pick | address bar | verdict"
: > /tmp/dl/pick.txt
for pair in console:/runs/$RUN kanban:/runs/$RUN palette:/runs/$RUN/output; do
  s=${pair%%:*}; wantp=${pair#*:}
  line=$(wlines pick pick | grep -F "surface=$s " | tail -1)
  got=$(field "$line" path)
  verdict=PASS
  [ "$got" = "$wantp" ] || verdict=FAIL
  printf 'table: %-10s | %-22s | %s\n' "$s" "${got:-none}" "$verdict"
  echo "$s $verdict" >> /tmp/dl/pick.txt
done
if [ "$(grep -c ' PASS$' /tmp/dl/pick.txt)" -eq 3 ]; then
  ok AC4 "every run pick writes the run's path (console row, kanban card, palette verb)"
else
  bad AC4 "a run pick wrote no run path ($(grep -c ' PASS$' /tmp/dl/pick.txt) of 3 rows pass)"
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
for f in /tmp/dl/chromium-*.log /tmp/dl/chiefd.log; do cp "$f" /out/ 2>/dev/null || true; done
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
