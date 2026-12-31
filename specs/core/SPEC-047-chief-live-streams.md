# SPEC-047: Chief Live Streams — SSE Push for the Journal and the Session Output

**Status**: ACTIVE
**Category**: core
**Created**: 2026-12-02

**Covers**: `control-plane/chief/stream.go` (new), `control-plane/chief/api.go`, `control-plane/chief/chief.go`, `control-plane/journal/engine.go`, `control-plane/cmd/chiefd/main.go`, `control-plane/cmd/chiefd/web.go`, `control-plane/cmd/chiefd/web/app.js`, `control-plane/cmd/chiefd/web/conformance/stream/` (new), `control-plane/chief/stream_test.go` (new), `control-plane/cmd/chiefd/stream_restart_test.go` (new), `control-plane/cmd/chiefd/web_test.go`

---

## Overview

The web UI polls. The board re-reads `GET /v1/runs` every 5 s
(`app.js:2829`); the output pane re-reads `GET /v1/runs/{id}/output` every
2 s (`OUTPUT_POLL_MS`, `app.js:1892`). A run that claims, halts, or
finishes between polls shows stale state for up to one interval, and the
poll rate grows with every open browser tab while the facts on the page do
not.

Three problems:

- **P1 — liveness by polling.** The page's two polls bound how fast an
  operator sees a claim, a halt, or a completed run. The interval is a
  fixed guess, not a signal.
- **P2 — wasted reads.** Every open tab reads the full board every 5 s
  and the output tail every 2 s, whether or not anything changed.
- **P3 — no resume.** A page that misses a poll window has no way to
  catch up but the next full poll. An SSE feed that carries a cursor
  (`seq`, byte offset) makes resume exact: no gap, no duplicate.

This spec adds two server-sent-events streams to the Chief's one HTTP
interface and retires the page's polls behind them:

- `GET /v1/stream` — the run journal as an SSE feed. Every connected
  client sees each in-scope journal row within 1 s of its commit, with
  `id :=` the journal `seq` for resume.
- `GET /v1/runs/{runID}/output/stream` — the run's host transcript as an
  SSE feed of lines, with `id :=` the byte offset after each line.

The page opens one `EventSource` to `/v1/stream` and one to the output
stream of the run whose output pane is open, refetches its API data on
journal events (the page's standing convention: every field is the
API's own), and arms its two polls only while a stream is down.

## Boundaries

- The journal schema stays frozen (ADR 0001; `journal/schema.sql` is the
  one DDL home, CDT-643). The streams are a read-only fan-out over the
  existing rows.
- The narrow interface stands (ADR 0001 § "The narrow-interface
  boundary"): the only engine addition is one read-side query method.
- The bind stays loopback-only (`cmd/chiefd/main.go` `loopbackOnly`). The
  streams ride `chief.Handler` like every other verb; they add no auth
  surface and no new port.
- One suite entry per lane: the Go lane runs through
  `control-plane/test.sh`; the conformance lane runs through its own
  suite script (AC12).

## MUST

- **M1 — The journal stream (`GET /v1/stream`).** The Chief MUST serve
  the journal as one SSE endpoint. The response MUST be
  `text/event-stream`; the handler MUST require a flusher and MUST flush
  after every frame. The cursor is the journal `seq`: a request without
  `Last-Event-ID` MUST start at seq 0 — the stream first replays every
  in-scope row in seq order, then follows the tail live; a request with
  `Last-Event-ID: N` MUST replay every in-scope row with `seq > N` in
  seq order, then follow the tail live. Replay and live tail MUST share
  one code path, so the boundary between them cannot duplicate or skip a
  row. The emit set is closed and pinned: `run_claimed`,
  `lease_acquired`, `run_started`, `stint_started`, `run_halted`,
  `run_resumed`, `run_completed`, `run_failed`. Each frame MUST carry
  `id: <seq>` and one JSON document
  `{"seq":…,"run_id":"…","kind":"…","ts":"…","payload":{…}}` — the
  journal row's own fields, `payload` the row's `payload_json` object.
  The event is a trigger: the page refetches its data through the
  existing `GET /v1` verbs, and the 1 s budget includes that refetch.
- **M2 — The tail poll.** The journal stream's live tail MUST read the
  journal inside the handler on a fixed interval (default 250 ms) with
  one `WHERE seq > ? ORDER BY seq ASC` query per tick. The read rides
  the existing `idx_events_run_seq` index; WAL mode and `busy_timeout`
  are already set on every open (`journal/open.go`). The loop MUST hold
  no transaction and no connection for its lifetime — the engine pool is
  one connection wide (single-writer discipline), so every read is one
  short query per tick through the pool.
- **M3 — The output stream (`GET /v1/runs/{runID}/output/stream`).** The
  Chief MUST serve each run's host transcript as one SSE feed of lines.
  A run the journal holds no row for MUST answer `404` before any stream
  byte. The stream MUST follow the run's journaled host session — the
  same session-id fold `RunOutput` reads (`takeoverSessionID`), never an
  in-memory capture — and MUST re-read the session id and the run state
  from the journal each tick. Each complete line MUST be one frame with
  `id:` the byte offset immediately after that line's newline and
  `data:` one JSON object `{"line":"…"}`; a trailing partial line MUST
  wait for its newline, so an offset always names a line boundary and a
  resume cannot split a line.
- **M4 — Output resume, session boundary, terminal end.** On reconnect
  with `Last-Event-ID: <offset>` the output stream MUST emit exactly the
  bytes after that offset — no duplicate line, no lost line, including
  lines written while the client was disconnected. When the journal's
  session id for the run changes (takeover or repair starts a new host
  session), the stream MUST emit one `event: session` frame carrying
  `{"session_id":"…"}` and MUST continue from byte offset 0 of the new
  session's transcript. When the run's replayed state is `completed` or
  `failed`, the stream MUST drain the remaining transcript bytes and end
  the response; `halted:<reason>` MUST NOT end it.
- **M5 — One read-side engine method.** `journal.Engine` MUST gain
  exactly one method, `EventsAfter(ctx, after int64)`
  (`WHERE seq > ? ORDER BY seq ASC`), as a read-side fan-out over the
  frozen schema. It MUST be a method on `*Engine` only: the `Doer`
  interface and `Tx` stay untouched, and a stream never runs inside a
  transaction. The method MUST NOT be able to write.
- **M6 — Per-client cap and the registry.** The Chief MUST keep a
  registry of open streams (both endpoints). A stream request that
  arrives at or over the cap MUST be answered `503` before any stream
  byte, with every open stream untouched. The default cap is 32 clients,
  settable through one Chief option. The registry MUST decrement when a
  stream handler returns — request disconnect, terminal output end, or
  Chief shutdown — so a closed stream never holds a slot.
- **M7 — Heartbeat.** While a stream is idle — no frame written for
  15 s — the handler MUST write one SSE comment line (`: ping`) and
  flush. The stream's clock MUST be the Chief's clock seam (`WithNow`,
  `chief.go:202`), so a test injects the clock and proves the comment
  without wall-clock waits.
- **M8 — Shutdown.** Every stream handler MUST select on the request
  context AND the Chief's base context (`WithBaseContext`; chiefd passes
  the signal context). Chief shutdown MUST end every open stream —
  clients see the connection close, every registry slot is released, and
  the 5 s drain of `srv.Shutdown` (`cmd/chiefd/main.go`) is not held open
  by a stream.
- **M9 — The page: one EventSource, polls as fallback.** The page MUST
  open exactly one `EventSource` to `/v1/stream` for the whole page —
  never one per view — and MUST trigger the refetch of the live views
  (board, kanban, timeline, summary, triage home) and the open run
  detail on each stream message, inside the 1 s budget. The output pane
  of a selected run MUST open one `EventSource` to
  `/v1/runs/{runID}/output/stream`, MUST append the frames' lines, and
  MUST refetch the bounded tail on the `session` boundary event. The
  output stream carries the line text, so the pane appends it directly;
  the page MUST NOT derive a number the API did not send.
- **M10 — Poll suspension.** While the journal stream is connected, the
  board poll (`refreshBoard`, the 5 s interval at `app.js:2829`) and the
  output-pane poll (`OUTPUT_POLL_MS`, `app.js:1892`) MUST NOT be armed.
  On a stream error both MUST re-arm (the page falls back to polling);
  on a reconnect both MUST disarm again. `OUTPUT_POLL_MS` and its
  interval call MUST stay in the source (the CDT-676 pin) — the gate
  moves from "always armed" to "armed while the stream is down".
- **M11 — The conformance harness.** The Chromium conformance harness
  MUST live at `control-plane/cmd/chiefd/web/conformance/stream/`. It
  MUST load the real `index.html` and `app.js` from local files — no
  network — with a stub `EventSource`, a stub `fetch` serving fixture
  `/v1` data, and stub `setInterval`/`clearInterval` that record which
  poll was armed. The stubs MUST report their ledger into the page's DOM
  so one `--dump-dom` run proves both the rendered row and the poll
  ledger. The suite script MUST run the pinned container invocation of
  AC12 and MUST fail closed — non-zero, naming the image — when the
  image is absent.

## SHOULD

- The journal stream's tail poll interval SHOULD stay at 250 ms: it
  keeps the worst-case delivery inside the 1 s budget with margin for
  the page's refetch.
- The output stream's per-tick journal reads SHOULD reuse the existing
  folds (`takeoverSessionID`, `journal.Replay`) — one small journal read
  per tick, never a second fold.
- The harness page SHOULD be staged at test time from the real
  `index.html`/`app.js` (URL rewrite + stub injection), so git holds no
  second copy of the app's markup.
- The harness invocation SHOULD add `--virtual-time-budget=<ms>` to the
  pinned flag set when the `--dump-dom` dump races the stub-driven
  refetch — recorded in the harness README, nothing else changed
  (SPEC-047 § Verification notes).

## MUST NOT

- The streams MUST NOT change the journal schema: no column, no table,
  no trigger, no index, no kind (ADR 0001 stays frozen). The closed kind
  set of `journal/event.go` and the DDL of `journal/schema.sql` MUST NOT
  change.
- The streams MUST NOT hook the engine's write path: `Append`,
  `AppendIdempotent`, and `AppendChecked` MUST stay notification-free.
- The stream read loop MUST NOT hold a transaction, and MUST NOT extend
  the `Doer` interface or `Tx`.
- The page MUST NOT open more than one `EventSource` to `/v1/stream`,
  and MUST NOT render a field the `GET /v1` refetch did not send.
- The conformance harness MUST NOT be served by the page: `web.go`
  embeds the shipped assets by explicit file list so `conformance/`
  stays out of the binary and off every route. The harness MUST NOT
  commit a second copy of the app's markup into git.
- The streams MUST NOT add an auth surface, a port, or a non-loopback
  bind path.

## Test

- `control-plane/chief/stream_test.go` — the stream suite: push delivery
  per row to every client through a channel (AC1), frame identity and
  `Last-Event-ID` resume (AC2), the replay/live boundary (AC3
  in-process), the output stream's lines, 404, and terminal end (AC4),
  the byte-offset resume (AC5), the injected-clock heartbeat (AC6), the
  503 cap with open streams untouched (AC7), and shutdown closing every
  stream with the registry released (AC8).
- `control-plane/cmd/chiefd/stream_restart_test.go` — AC3's
  process-restart proof: a real chiefd process on a temp journal, an SSE
  client, a SIGTERM restart on the same journal, and an exactly-once
  replay across the boundary (`go build` harness, the `killtest`
  precedent).
- `control-plane/journal/journal_test.go` — `EventsAfter` reads rows
  after a seq in order and cannot write (AC9), beside the unchanged
  guards of `TestAppendOnlyEnforcement` and `TestKindSetMatchesSchema`.
- `control-plane/cmd/chiefd/web_test.go` — the shipped-page pins: one
  journal-stream EventSource, the output-stream EventSource, both poll
  gates, and the `session` refetch; the CDT-676 `OUTPUT_POLL_MS` pin
  keeps passing.
- `control-plane/cmd/chiefd/web/conformance/stream/test.sh` — the
  conformance lane: the pinned chromium invocation under
  `--network=none --user 1000:1000 --read-only`, the dump-dom row
  assertion, and the poll-suspension ledger for board and output
  (AC10–AC12).

## Acceptance criteria

### CDT-716

- **AC1.** Journal stream delivery. A row of an in-scope kind reaches
  every connected `GET /v1/stream` client within 1 s of its commit as
  one SSE event, with no client poll. The test asserts push delivery
  structurally — the frame arrives through the stream's channel after
  one `Append` — not by measuring wall-clock time. Proof:
  `TestStreamDeliversEachJournalRowToEveryClient`
  (`control-plane/chief/`).  
  Verify: bash control-plane/test.sh
- **AC2.** Event identity. Every `/v1/stream` event carries
  `id :=` the journal `seq` and `data :=` the kind and payload JSON of
  M1, and `Last-Event-ID` resumes from that seq. Proof:
  `TestStreamEventCarriesSeqKindPayload`,
  `TestStreamLastEventIDResumesFromSeq` (`control-plane/chief/`).  
  Verify: bash control-plane/test.sh
- **AC3.** Resume with no loss. Connecting with `Last-Event-ID: N`
  replays every in-scope row with `seq > N` in order, exactly once — no
  gap, no duplicate — across the replay/live boundary, and the proof
  includes a chiefd process restart: the client reconnects to a
  restarted chiefd on the same journal and the stream resumes without
  loss or duplication. Proof:
  `TestStreamResumeAcrossChiefdRestart`
  (`control-plane/cmd/chiefd/`), with the in-process boundary proof in
  `TestStreamReplayAndLiveShareOneBoundary`
  (`control-plane/chief/`).  
  Verify: bash control-plane/test.sh
- **AC4.** Output stream. `GET /v1/runs/{runID}/output/stream` delivers
  each new transcript line within 1 s as one SSE event with
  `id :=` the byte offset after the line; it ends at terminal state
  (`completed` or `failed`), `halted:<reason>` does NOT end it, and an
  unknown run answers `404` before any stream byte. Proof:
  `TestOutputStreamDeliversLinesAndEndsAtTerminal`,
  `TestOutputStreamUnknownRunIs404BeforeStreaming`,
  `TestOutputStreamHaltedDoesNotEnd` (`control-plane/chief/`).  
  Verify: bash control-plane/test.sh
- **AC5.** Output resume. Reconnecting with the last byte offset yields
  exactly the bytes after it — no duplicate line, no lost line —
  including lines written while disconnected. Proof:
  `TestOutputStreamResumeFromByteOffset` (`control-plane/chief/`).  
  Verify: bash control-plane/test.sh
- **AC6.** Heartbeat. Both streams emit one SSE comment every 15 s
  while idle, with the injected clock — the test advances the Chief's
  clock seam and asserts the comment frame without wall-clock waits.
  Proof: `TestStreamsHeartbeatEveryFifteenSecondsOnInjectedClock`
  (`control-plane/chief/`).  
  Verify: bash control-plane/test.sh
- **AC7.** Per-client cap. At the cap a new stream request is answered
  `503` before any stream byte, and every open stream is untouched.
  Proof: `TestStreamCapAnswers503AndLeavesOpenStreams`
  (`control-plane/chief/`).  
  Verify: bash control-plane/test.sh
- **AC8.** Shutdown. Chief shutdown closes every open stream — clients
  see the connection end — and the registry leaks no stream: every slot
  is released when the handlers return. Proof:
  `TestChiefShutdownClosesEveryStreamAndReleasesTheRegistry`
  (`control-plane/chief/`).  
  Verify: bash control-plane/test.sh
- **AC9.** Frozen journal. The streams are read-only fan-out: no journal
  schema change (ADR 0001 stays frozen — no column, table, trigger,
  index, or kind), no write hook on `Append`, and the only engine
  addition is the read-side `EventsAfter` query of M5, which cannot
  write. Proof: `TestEventsAfterReadsAndCannotWrite`
  (`control-plane/journal/`) and the unchanged append-only/kind-set
  guards of `TestAppendOnlyEnforcement` and
  `TestKindSetMatchesSchema` (`control-plane/journal/`).  
  Verify: bash control-plane/test.sh
- **AC10.** Live views. The UI opens ONE `EventSource` to
  `/v1/stream` and updates the six views — triage, board, kanban,
  timeline, summary, output pane — from stream events with no reload.
  Conformance: with a stub `EventSource`, one emitted event and the
  fixture refetch data carry the new row, and `--dump-dom` shows it.
  Proof: the conformance suite's live-view page
  (`control-plane/cmd/chiefd/web/conformance/stream/`).  
  Verify: bash control-plane/cmd/chiefd/web/conformance/stream/test.sh
- **AC11.** Poll suspension. While the stream is connected the 5 s
  board poll (`app.js:2829`) and the output-pane poll
  (`app.js:1892`, `OUTPUT_POLL_MS=2000`) are NOT armed; on stream error
  they re-arm; on reconnect they disarm. The conformance run asserts
  both — board and output — through the stub timer ledger. Proof: the
  conformance suite's poll-suspension assertions
  (`control-plane/cmd/chiefd/web/conformance/stream/`).  
  Verify: bash control-plane/cmd/chiefd/web/conformance/stream/test.sh
- **AC12.** Conformance harness. The harness lives at
  `control-plane/cmd/chiefd/web/conformance/stream/`, loads
  `index.html` and `app.js` from local files with a stub `EventSource`
  and a stub `fetch`, and passes under the pinned container invocation:
  `docker run --rm --network=none --user 1000:1000 --read-only --tmpfs /tmp -e HOME=/tmp -v "$PWD:/work:ro" chief-conformance:cdt-714 chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage --user-data-dir=/tmp/p --window-size=1280,820 --dump-dom "file:///work/<page>"`.
  The suite script fails closed — non-zero, naming the image — when the
  image is absent. Proof: `test.sh` in the harness directory, run from
  the directory the page's relative paths resolve against.
  Amended by CDT-785 (SPEC-049 M1/M2): the mounted `$STAGED` tree is the
  harness's fixed, reused folder `.cache/docker-io/stream-test/` at the
  repo root (gitignored, cleared between runs, never recreated at a new
  path) — never a `mktemp` path, so Docker Desktop's bind-mount registry
  gains no entry per run. The live walk (`stream/live/walk.sh`) mounts the
  same fixed root plus its fixed `out/` subpath.
  Verify: bash control-plane/cmd/chiefd/web/conformance/stream/test.sh

### CDT-791

- **AC1.** The stream conformance witness elements survive the Chief
  mockup port's screen re-paints. The harness appends its witness `<pre>`
  nodes (`pane-tail`, `helpers`, `helper-shape`, `board-card`,
  `poll-ledger*`, `conformance-error`) into one harness-owned host element
  created by `stub.js` before `app.js` loads; the mockup port's `mount()`
  deletes every non-legacy `<body>` child on each paint but leaves that
  legacy-marked host in place, so after the settle point every witness
  element `test.sh` names is present in the `--dump-dom` dump (no
  `MISSING-ELEMENT`), and no `conformance-error` is present on a clean
  run. The v2.10.61 port's removal of body children is the root cause of
  the missing `pane-tail`, `helpers`, `helper-shape`, and `board-card`
  witnesses.
  Verify: bash control-plane/cmd/chiefd/web/conformance/stream/test.sh
- **AC2.** The AC10 board-frame witness stays fixture-driven and green.
  The driver reads the board rows' own `data-run` attribute (the 78ea6be6
  fix), and the emitted journal frame plus the fixture's `after` stage
  land `CDT-716-live` on the board before the stream drops, with no live
  journal state read: the dump carries `data-run="CDT-716-live"` and the
  `board-frame` witness carries `CDT-716-live`.
  Verify: bash control-plane/cmd/chiefd/web/conformance/stream/test.sh
- **AC3.** The stalled-reading witness follows the current page UI. The
  driver no longer calls the removed `openBoardDrawer` or reads
  `#board-drawer`; it opens the stalled fixture run through the page's
  `openDetail(stallID)` and the `board-card` witness carries the stalled
  reading from the run-detail facts (`#detail-facts`): `No session output
  for`, `(limit 10 min)`, and `Last output 11:00Z.`. `fixtures.js` serves
  the stalled run's `/v1/runs/CDT-716-stall`, `/events`, and `/subagents`
  documents beside its existing `/output` tail so no fixture read is
  unmatched, and the stream README and `test.sh` labels name the
  run-detail facts as the witness source.
  Verify: bash control-plane/cmd/chiefd/web/conformance/stream/test.sh
- **AC4.** The stub ledger counts open streams. A closed pane stream does
  not count: after the driver opens the stalled run's detail and then the
  seed run's detail, `selfCheck` passes and the settle ledger reports
  `"streams":2` (the journal stream plus the open pane stream).
  Verify: bash control-plane/cmd/chiefd/web/conformance/stream/test.sh
- **AC5.** [process] The stream conformance suite exits 0 on the pinned
  `chief-conformance:cdt-714` container: every AC10–AC12 and CDT-836
  assertion prints `ok`, no `conformance-error` is present, and the final
  line is `conformance: stream PASS (AC10/AC11/AC12)`.
- **AC6.** CDT-785's lane transport is unchanged: `test.sh` keeps the
  fixed staged folder `.cache/docker-io/stream-test/`, the pinned image
  `chief-conformance:cdt-714`, and the `probe-docker.sh` pre-flight, and
  no `mktemp` bind mount is introduced.
  Verify: bash skills/spec-tooling/check-container-mounts-test.sh

## Alternatives considered

- **Write hook on `Engine.Append`** — a notify channel fired on commit.
  Rejected: `Append` is the frozen engine's one write path; a write hook
  couples the engine to its readers and invites a missed-notify race
  that a seq-cursor poll does not have. The poll's worst-case latency
  (250 ms) is inside the 1 s budget.
- **One SSE endpoint per view** — rejected: six connections per tab, six
  journal readers, six cursors. One page-wide stream and one refetch
  keeps the page's "every field is the API's own" convention.
- **WebSocket instead of SSE** — rejected: SSE gives the resume cursor
  (`Last-Event-ID`) natively, rides plain HTTP/1.1 on the existing
  loopback port, and needs no protocol upgrade path in the page's stub
  fetch surface.
- **Ship the transcript bytes through the journal stream** — rejected:
  the journal is state transitions only (ADR 0001); transcript bytes in
  journal frames would turn a state feed into a log feed and drag
  `run_progress` noise back in.
- **Fan the output tail through `GET /v1/runs/{id}/output` refetches on
  journal events** — rejected: output grows between journal rows; the
  byte-offset stream is the only shape that resumes exactly and ends
  only at terminal state.

## Validation

- **Go lane.** `bash control-plane/test.sh` from the repo root
  (`go test ./... -count=1`) — the one suite entry the ship gate admits —
  covers AC1–AC9 through the named proofs.
- **Conformance lane.**
  `bash control-plane/cmd/chiefd/web/conformance/stream/test.sh` covers
  AC10–AC12 under the pinned container invocation.
- **Frozen-journal check.** `git diff` over `control-plane/journal/schema.sql`
  and `control-plane/journal/event.go` is empty at delivery; the only
  engine delta is the `EventsAfter` read method (AC9).
- **Unverified assumption, clear first.** The conformance Chromium's
  `--dump-dom` timing against stub-driven `EventSource` + `fetch`
  microtasks is not yet measured on this image. The harness work starts
  with one probe page under the pinned invocation; if the dump races the
  refetch, the pinned flag set gains `--virtual-time-budget=<ms>` —
  recorded in the harness README — and nothing else about the
  invocation changes.
- **Concurrent readers under WAL.** The stream loop's 250 ms read on the
  one-connection pool runs against concurrent writers; `busy_timeout` is
  set on every open (`journal/open.go`). The stream tests append while a
  stream is open, so the suite itself covers the contention.

## Version History

| Date | Change |
|------|--------|
| 2026-12-02 | SPEC-047 created (CDT-716): the Chief's two SSE live streams — the journal feed (`/v1/stream`, seq cursor, closed emit set) and the output feed (`/v1/runs/{id}/output/stream`, byte-offset cursor, session boundary, terminal end) — with poll suspension on the page, the per-client cap, the injected-clock heartbeat, and the Chromium conformance harness. The journal schema stays frozen (ADR 0001). |
| 2026-12-29 | CDT-791: the stream conformance harness is made deterministic under the v2.10.61 Chief mockup port — witnesses live in a legacy-preserved host so `mount()` re-paints no longer delete them, the stalled-reading witness opens the run detail via `openDetail` (the retired `openBoardDrawer` is gone), the stalled fixture run serves its detail/events/subagents documents, and the stub ledger counts open streams. AC10–AC12's 1 s delivery bound and the AC11 no-poll checks stay; CDT-785's lane transport is unchanged. |
