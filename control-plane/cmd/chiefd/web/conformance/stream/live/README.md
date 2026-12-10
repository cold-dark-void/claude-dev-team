# Live walk of all six views (CDT-716-C7)

Chromium proof against a **running chiefd**: the real `index.html` and `app.js`
load over http, with a real `EventSource`, a real `fetch`, and real
`setTimeout`/`setInterval`. The stubbed harness (`../`) owns page mechanics;
this lane owns transport, cadence, and restart. SPEC-047 AC1, AC3, AC10, AC11.

## Run it

```bash
bash control-plane/cmd/chiefd/web/conformance/stream/live/walk.sh
```

One line per assertion (`ok (ACn) …` / `FAIL (ACn) …`), observations
(`obs (ACn) …`), then
`walk: C7 six-view live PASS (AC1/AC3/AC10/AC11)`. The exit code is non-zero
when any AC line fails, when the pinned image is absent, or when a gate fails.
Wall time is about 50 s.

The lane stages at the repo's fixed, reused folder `.cache/docker-io/walk/`
(SPEC-049 M1/M2): it clears the contents at the start of each run and leaves
them behind, so the two mounted host paths (`/work` and `/out`) are the same
every run. `KEEP=1 bash …/walk.sh` copies the witness log to
`${TMPDIR:-/tmp}/cdt716-last-proxy.log`; the other artifacts land in
`<staged>/out/` (proxy log, chromium logs, chiefd log, dumps) on every run.

The committed `report.md` carries the last measured run, the observations, and
the composition table.

## What runs

One container, `chief-conformance:cdt-714`, pinned flags:
`--network=none --user 1000:1000 --read-only --tmpfs /tmp`, with
`-e HOME=/tmp/livehome -e DEVTEAM_MROOT=/tmp/live -e DEVTEAM_STALL_LIMIT=270`,
the staged tree read-only at `/work`, and `$STAGED/out` mounted writable at
`/out`. Inside it:

- `chiefd` (static `CGO_ENABLED=0` build) on `127.0.0.1:8100`, `--db
  /tmp/live/run.db`, cwd `/tmp/live/work` (that cwd keys the transcript tree).
- `proxy` — serves the staged page and forwards `/v1` to chiefd with
  `FlushInterval = -1` (SSE frames stream through, never buffered). Its request
  log is the AC11 cadence observable and the witness channel (the page's own
  `GET /witness?name=…&ts=…&page=…&text=…`). `/witness` answers 204.
- `seed` — writes journal rows through the engine's own append path and dumps
  `seq\tkind\trun_id`. The ladder it writes is the replay's own:
  `run_claimed` → `run_started` (`stall_limit_s >= 1`) → `agent.start` →
  `agent.session` → `run_halted` (a reason from `journal.HaltReasons`, with
  `retry_remaining = budget - prior`) → `run_resumed` (the matching reason) →
  `run_completed` (legal from running only).
- `ssecat` — reads a stream with wall timestamps: the readiness gate
  (10 × 500 ms, non-zero when chiefd is down), the session-frame witness, and
  the `Last-Event-ID` resume proof.
- `chromium` — six live pages, one per view (`?page=<tag>&view=<view>`, the
  pane page adds `&pane=1&run=…`), each with its own
  `--user-data-dir=/tmp/prof-<tag>`. Two one-shot dumps (`/tmp/p1`, `/tmp/p2`)
  are artifacts: a dumped page is a dead page.

Everything writable lives under the tmpfs: `/tmp/live` (journal db, proxy log,
dumps), `/tmp/livehome` (transcript tree), `/tmp/live/work` (chiefd's cwd).

## The witness channel

`walk.sh` writes `witness.js` into the **staged** copy of the page only — never
into the checkout, and it is loaded **before** `app.js`. It wraps
`window.EventSource` (app.js builds the journal stream at parse time, and its
`journalES`/`outputES` bindings are script-scope `let`, so only the constructor
is reachable) and listens: every `open`/`message`/`error`/`session` frame, the
stream state beacon (`es-state: journal=… output=open|closed|none`, 500 ms),
and a `MutationObserver` on each view's container — `board-rows`,
`kanban-columns`, `timeline-lanes`, `view-summary`, `triage`, `detail` (the run
page) and `detail-output` (the transcript). It also witnesses page faults
(`window.onerror`, `unhandledrejection`) and non-2xx reads (`fetch-bad`).

Each record carries the page's `Date.now()`, so "appears within 1 s" is
measured from page timestamps: `witness_ts − stream_open_ts ≤ 1000` and
`witness_ts − inject_ts ≤ 1000`. No assertion sleeps.

## Limits of this lane

- `--dump-dom` is one-shot and races the async render: both dumps land the
  shell (22 kB) and name no run. Content checks read the live pages' witness
  samples; the dumps stay as serialized-DOM artifacts.
- No CDP in the image: no network panel, no click automation, no CDP timing.
  The pane opens through the page's own path: `#ticket-groups
  button.run-pick` (a board row opens the board drawer, not the run page).
- A view renders when it is shown. A hidden view's container is not re-rendered
  by a stream frame, so the summary page re-navigates on a 400 ms cadence
  (`&renav=1`). The pane page never re-navigates: navigating closes the pane.
- The output-pane poll is an **observation** (the beacon reports the stream
  state), not an assertion: the stubbed harness owns that ledger.
- `GET /v1/graph` answers 500 in this lane: `lifecycle.LoadDefault()` needs a
  workflow graph under `DEVTEAM_MROOT` and the lane ships none. The graph view
  is outside the six views this walk gates. See `report.md`, observation 2.
- Stream loss is forced with `SIGTERM`. `SIGSTOP` leaves the socket open, so
  the browser never sees a closed stream and the polls never re-arm.
