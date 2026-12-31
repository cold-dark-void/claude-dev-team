# Stream conformance harness (CDT-716-C6)

Chromium proof that the shipped page consumes the streams: one emitted journal
frame carries a new row into the board, the pane's stream appends its
transcript line, and the poll ledger shows both polls standing down while the
stream is up and returning when it drops. SPEC-047 M11, AC10, AC11, AC12.

## Run it

```bash
bash control-plane/cmd/chiefd/web/conformance/stream/test.sh
```

`test.sh` prints one line per assertion and ends with
`conformance: stream PASS (AC10/AC11/AC12)`. All three conformance lanes run in
order through one command: `bash
control-plane/cmd/chiefd/web/conformance/lanes-test.sh` (SPEC-049 AC6).

## The pinned invocation (AC12)

```bash
docker run --rm --network=none --user 1000:1000 --read-only --tmpfs /tmp -e HOME=/tmp \
  -v "$STAGED:/work:ro" chief-conformance:cdt-714 \
  chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
  --user-data-dir=/tmp/p --window-size=1280,820 --dump-dom "file:///work/<page>"
```

`$STAGED` is the harness's fixed, reused folder `.cache/docker-io/stream-test/`
at the repo root (SPEC-049 M1/M2) — never a `mktemp` path.

- `--network=none` — the page reads files, never the network. The stub `fetch`
  is the only source of `/v1` data.
- `--user 1000:1000` — an unprivileged user; the harness runs no root.
- `--read-only` plus `-v "$STAGED:/work:ro"` — the staged tree is read-only, so
  a page cannot write into the checkout. The mount source is that fixed folder,
  so the host path is the same on every run and Docker Desktop's bind-mount
  registry gains no entry per run (SPEC-049 M2).
- `--tmpfs /tmp -e HOME=/tmp --user-data-dir=/tmp/p` — the only writable ground
  is the tmpfs, which is where chromium writes its profile.
- `--headless --no-sandbox --disable-gpu --disable-dev-shm-usage` — the
  container has no display, no user namespace, and little `/dev/shm`.
- `--window-size=1280,820 --dump-dom` — a desktop viewport, then the DOM.

The image is `chief-conformance:cdt-714` (Chromium 156 at `/usr/bin/chromium`,
`CMD ["bash"]`, user `1000:1000`). `test.sh` runs `docker image inspect` first
and fails closed — non-zero, naming the image — when it is absent (AC12).
Before its first container run it runs the shared pre-flight probe
(`conformance/probe-docker.sh`); a dead daemon halts the lane with the docker
error text and the operator action (SPEC-049 M4).

## Running it without the container

You cannot: AC12 pins the container, and `test.sh` refuses without it. Expect:

```
FAIL: chief-conformance:cdt-714 image is absent — the conformance lane cannot run (AC12)
```

## Staged layout

`test.sh` stages the repo's fixed, reused folder
`.cache/docker-io/stream-test/` (gitignored, created on first run, cleared at
the start of every run, never deleted or moved) and binds it read-only:

- `index.html` — the real page, sed-rewritten (`/static/…` → relative) with
  `fixtures.js` and `stub.js` injected before `app.js` and `driver.js` appended.
- `app.js`, `style.css` — the served bytes, copied at test time.
- `fixtures.js` — the `/v1` documents and the stream frames.
- `stub.js` — `EventSource`, `fetch`, `setInterval`/`clearInterval`,
  `setTimeout`/`clearTimeout`.
- `driver.js` — the fixed sequence of rulings r2 (steps 1–7).

Git holds no second copy of the page's markup and no copy of app code: the
harness drives the delivered files.

## Probe ruling (AC12 prose)

`pages/probe.html` lands its DOM after a promise chain and one 0 ms timer.
The recorded ruling on this host (Chromium 156.0.8078.114, 2026-12-02): the
plain `--dump-dom` run lands the marker, so the suite runs with **no**
`--virtual-time-budget`. `test.sh` re-reads the probe on every run and adds
`--virtual-time-budget=500` itself if the dump ever starts racing.

## Witness host and detail source (CDT-791)

`stub.js` creates one hidden `#conformance-witness` body child before `app.js`
loads. The mockup port marks that child as legacy and preserves it across
`mount()` re-paints; `write()`/`fail()` and the driver's `snap`, `snapRuns`, and
`snapHelperShape` witnesses append there. The stalled-run `board-card` witness
reads `#detail-facts` after `openDetail(F.stallID)`, not the removed board
drawer. The stub ledger counts only open `EventSource` objects, so the closed
stalled-run pane stream does not inflate the settle count.

The helper-shape marker-centre check is vacuous under the hidden legacy root:
all `getBoundingClientRect()` boxes are zero. The visible mockup
`run-detail-overlay` ships no helper block. The text/shape assertions remain;
visible helper parity is a CDT-904 follow-up, and CDT-791 adds no product markup.

## What the assertions read

Each witness is one element's own text. `test.sh` extracts it with
`sed -n 's/.*id="<id>">\([^<]*\)<\/pre>.*/\1/p'`, because chromium serializes
every appended `<pre>` on one line: a grep for the id would hand every
assertion the same whole-page text, and each witness would read like all the
others. A missing element writes `MISSING-ELEMENT <id>`.

- AC10 — `data-run="CDT-716-live"`, and the witnesses the driver publishes:
  `board-frame` (the row lands on the frame's own refetch, before any stream
  drop), `pane-tail` (`tail-line-one`), `pane-append` (`streamed-line-two`).
- AC10 session boundary — `pane-session` holds the pane after the named
  `session` event. The assertion needs `tail-line-one` and refuses
  `streamed-line-two`: the boundary refetches the tail, so the appended line
  leaves the pane and the tail fixture takes its place. Both halves must hold —
  the tail text alone is what the `pane-tail` witness already shows.
- AC10 stream count — `poll-ledger-3` is published after `selfCheck`, at the
  settle point, so a stream opened late is still counted: `"streams":2` open
  streams (the journal and the seed pane; the closed stalled pane is excluded).
- AC11 — `<pre id="poll-ledger-1">` shows `"board_armed":false` and
  `"output_armed":false`; `<pre id="poll-ledger-2">` shows both true after the
  fired `onerror`.
- AC12 also rides `control-plane/cmd/chiefd/web_test.go`:
  `TestTheConformanceFilesStayOutOfTheBinary` globs the embedded FS, so a widened
  `go:embed` that swallows `web/conformance/` fails the Go lane.
- AC12 — the settle marker, plus the absence of `<pre id="conformance-error">`,
  which the stub writes when the harness itself is broken.

## Fault traps

The stub calls the page's own handlers, so the stub reports their faults. Every
callback the stub invokes — a fired stream handler, a fired stream listener, an
eager `setTimeout` body — runs through a guard that writes the throw into
`conformance-error`. `stub.js` also registers `unhandledrejection` and
`window.onerror` on the same channel.

Recorded limit (Chromium 156.0.8078.114, 2026-12-02): Blink dispatches
`unhandledrejection` in a task after the load event, and `--dump-dom`
serializes at load, so a rejection that reaches only that listener never lands
in the dump. The guard is what fails the run; the listener is the backstop for
hosts that keep running past the dump.

## Mutation checks

Each check was run against the harness and reverted.

- Drop `S.output.__fire("session", …)` from the driver → the session-boundary
  pair fails: `FAIL (AC10): no wholesale tail repaint on the session boundary in
  the dump: tail-line-one` and `FAIL (AC10): the dump carries appended line
  surviving the session-boundary repaint: streamed-line-two`.
- Rename `stopOutputPoll()` to `stopOutputPollXX()` in `app.js`'s `pollsDisarm`
  (QA MU15) → `FAIL (AC10): the dump carries harness fault:
  id="conformance-error"`, which the trap writes as
  `stream open handler: stopOutputPollXX is not defined`. Before the trap this
  mutation passed.
