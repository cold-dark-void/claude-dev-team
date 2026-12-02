# CDT-716-C7 — live six-view QA walk: report

SPEC-047 AC1/AC3/AC10/AC11 in the field. The lane: one container
(`chief-conformance:cdt-714`, AC12's pinned image and flags), the real
`index.html` + `app.js` served over http by `live/proxy`, against a real
`chiefd`, with six live Chromium pages — one per view. Every timing is stamped
by the page (`Date.now()` in `live/witness.js`, staged copy only) and lands in
the proxy's request log, which is the witness log.

Verdict: **PASS**. Three consecutive clean runs: 50 s, 51 s, 51 s (24 `ok`
lines, 0 `FAIL` lines each). The numbers below are the third run
(`wall 51 s`, container exit 0).

## AC lines (run 3)

```
ok   (AC1) chiefd readiness gate: /v1/stream answered (10 x 500 ms budget)
ok   (AC1) the live page opened the journal stream 259 ms after load (page-stamped)
ok   (AC1) the live page renders the journal's run: the board sample 33 ms after stream-open names qa-C7
ok   (AC1) six live views rendered, page-witnessed: board=7 kanban=7 timeline=7 summary=7 triage=7 pane=1
ok   (AC10) board: qa-C7-live rendered 41 ms after the row, 458 ms after stream-open (bound 1000)
ok   (AC10) kanban: qa-C7-live rendered 41 ms after the row, 458 ms after stream-open (bound 1000)
ok   (AC10) timeline: qa-C7-live rendered 42 ms after the row, 459 ms after stream-open (bound 1000)
ok   (AC10) summary: qa-C7-live rendered 42 ms after the row, 459 ms after stream-open (bound 1000)
ok   (AC10) triage: qa-C7-live rendered 42 ms after the row, 459 ms after stream-open (bound 1000)
ok   (AC10) output pane follows: transcript line rendered 113 ms after the write
ok   (AC10) session takeover: the pane repainted from s-qa-2 155 ms after the boundary row
ok   (AC10) session takeover: the pane's latest sample carries s-qa-2's line
ok   (AC10) session takeover: the previous session's appended line is gone (wholesale repaint)
ok   (AC10) session takeover: the output stream emitted the named session frame (1 frame)
ok   (AC10) halted pane keeps following: line rendered 149 ms after the write
ok   (AC10) completed pane ends cleanly: the page's transcript stream closed (beacon: outputES closed/none)
ok   (AC11) stream up: 0 GET /v1/runs fan reads in 12001 ms (want 0, window >= 12000)
ok   (AC11) stream died: the board poll returned 2 ms after chiefd closed the stream (one 5 s interval)
ok   (AC11) the page reopened the journal stream 3004 ms after the close
ok   (AC11) reconnect disarms both polls: 0 GET /v1/runs in 12002 ms (want 0)
ok   (AC3) transport catch-up: a resume from Last-Event-ID 15 replays the post-restart row 16 (journal head 16)
ok   (AC3) page-side catch-up: row 16 reached a live page 1 ms into the gate
ok   (AC3) no lost row, no duplicate across the restart: journal streamed rows=8 (above anchor 6), page logged=10
ok   (AC3) post-restart fresh page load shows the caught-up rows (qa-C7-live in the board sample 152 ms after its load)
```

AC10 bound: page-stamped `witness_ts - stream_open_ts` and
`witness_ts - inject_ts`, both ≤ 1000 ms, no sleep-based assertion anywhere.
The five views are asserted against the injected run `qa-C7-live`
(`run_claimed` → `run_started` → `run_halted stalled`); the pane against the
run's own transcript writes.

## TDD evidence

- **T1 — the readiness gate bites.** With chiefd down:
  `ssecat: connect: Get "http://127.0.0.1:8100/v1/stream": dial tcp …: connection refused`,
  rc=1. The gate never asserts on a lane that is not up.
- **T2 — three attacks, each FAILs, then restored byte-clean** (`cmp` clean):
  1. AC11 window shortened to 2 s →
     `FAIL (AC11) stream up: 0 GET /v1/runs fan reads in 2001 ms (want 0, window >= 12000)`, rc=1.
  2. A duplicated seq in the page's witness set →
     `FAIL (AC3) restart catch-up: journal=8 page=11 lost=[] dup=[12]`, rc=1.
     This attack first passed: `uniq -d` ran on the unsorted file. Fixed
     (`sort … | uniq -d`), re-attacked, it now bites.
  3. Witness ts pushed 1001 ms past the bound →
     `FAIL (AC10) board: qa-C7-live rendered 27 ms after the row, 482 ms after stream-open (bound 1000)`
     (and the same for every view), rc=1.
- **T3 — determinism and scope.** 2 consecutive PASSes (50 s, 51 s) before the
  attacks, a third after the restore (51 s). `git status --short` lists only
  `live/` paths; `git diff HEAD -- …/stream/test.sh` is empty (C6's suite is
  byte-identical); the control-plane lane passes.

## Observations (recorded, not asserted)

| # | Observation | Owning child |
|---|-------------|--------------|
| 1 | One-shot `--dump-dom` races the page's async render: 22359 bytes, 0 lines name the run (both dumps). The content record in this lane is the page's own witness sample. C6's ruling-r6 probe blind spot, confirmed live. | C6 (P2) |
| 2 | `GET /v1/graph` answers 500 in the lane: `Chief.Graph` → `lifecycle.LoadDefault()` needs the workflow graph under `DEVTEAM_MROOT`, and the lane ships none. The page shows the graph view's unreadable state; the six views in scope are unaffected. The API has no "no graph" answer distinct from "unreadable". | C1/C2 API (P3) |
| 3 | A view renders when it is shown: a hidden view's container is not re-rendered by a stream frame. The summary page re-navigates (`renav=1`, 400 ms) so its render latency is measured; the four stream-fed views needed no navigation. | C5 page layer |
| 4 | A board row (`#board-rows > button`) opens the board drawer; the run page opens from `#ticket-groups button.run-pick` (`aria-controls="detail"`). The walk's pane path uses the latter, by design (CDT-698-C4). | C5 page layer |
| 5 | Stream loss is forced with `SIGTERM`: `SIGSTOP` leaves the socket open, so the browser never sees a closed stream. The observed close→first-poll gap is 2-3 ms (the in-flight refresh completes); the browser's own reopen is 3004 ms (its backoff). | C5 (M10) |
| 6 | Output-poll cadence is an observation, not an assertion: the `es-state` beacon (`journal=… output=open\|closed\|none`) is the page's own state, sampled every 500 ms; the pane's tail poll was never asserted. | C7 scope |
| 7 | The pane decodes `message.content[].text` (`decodeClaudeCode`); a transcript record with a top-level `text` field renders no line. The walk's fixtures use the real shape. | C6/C7 fixtures |
| 8 | Journal replay is strict, and the lane's seed ladder obeys it: `run_started` needs `stall_limit_s >= 1`; `run_halted` needs a reason from `journal.HaltReasons` with `retry_remaining = budget - prior`; `run_resumed` needs the matching reason; `run_completed` is legal from running only; an intent row needs an idempotency key. | C7 seed |

## Composition (what this lane proves, what the Go tests own)

| AC | Live lane (this walk) | Owned elsewhere |
|----|-----------------------|-----------------|
| AC1 | six views render live, page-stamped stream-open 259 ms after load | C5's page pins, C4's Go stream tests |
| AC3 | journal↔page seq-set compare (no lost, no dup), `ssecat` Last-Event-ID resume, direct and through the proxy, fresh post-restart page load | C4 `TestStreamResumeAcrossChiefdRestart` (page-side resume) |
| AC10 | per-view render ≤ 1000 ms, pane follows / takeover / halted / completed | C5's pins, C6's static conformance render |
| AC11 | proxy request-log windows: 0 fan reads while up, polls return within one interval after loss, re-disarm after reconnect; init burst 27 reads / 4 s / 6 pages, loss burst 6 | C5 `TestTheUIReadsOnlyTheAPI` (the narrowed read set) |
| Session takeover | `event: session` frame witnessed, wholesale repaint, the old session's appended line gone | C4's output-stream tests |
| AC12 | the pinned image and flags, fail-closed before any build | C6 `stream/test.sh` |

## Environment

- Image `chief-conformance:cdt-714`; Chromium 156.0.8078.114, Debian 13 (trixie).
- One container: `--network=none --user 1000:1000 --read-only --tmpfs /tmp`,
  `-e HOME=/tmp/livehome -e DEVTEAM_MROOT=/tmp/live -e DEVTEAM_STALL_LIMIT=270`,
  staged tree read-only at `/work`, log and artifacts to `/out` (host-side,
  `KEEP=1`), every write under the `/tmp` tmpfs.
- Binaries built on the host with `CGO_ENABLED=0`: `chiefd`, `live/seed`,
  `live/ssecat`, `live/proxy`.
- Six live pages (board, kanban, timeline, summary, triage, pane) under
  `--user-data-dir=/tmp/prof-<tag>`, plus two one-shot dumps.
- No CDP, no python, no node on either side. CDP absent means the page's own
  snippet is the only probe: `live/witness.js` wraps `EventSource` (app.js
  builds it at parse time, and its bindings are script-scope `let`), observes
  each view container, and posts `/witness?name=…&ts=Date.now()&page=…&text=…`.
