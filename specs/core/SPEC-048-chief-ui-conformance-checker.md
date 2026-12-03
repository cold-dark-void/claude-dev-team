# SPEC-048: Chief UI Conformance Checker — Measure Each Screen Against Its Artboard

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-03

**Covers**: `docs/mockups/chief-ui-canvas/reference/` (new: generated reference pages + `generate.sh` + fonts), `.gitattributes` (repo root, new: marks the generated reference HTML `linguist-generated`), `control-plane/cmd/chiefd/web/conformance/check.sh` (new), `control-plane/cmd/chiefd/web/conformance/Dockerfile` (new), `control-plane/cmd/chiefd/web/conformance/` (measure driver + fixture data), `control-plane/cmd/chiefd/web_conformance_layerA_test.go` (new Go test)

---

## Overview

CDT-698 shipped all ten canvas screens as one page. CDT-672 drew them as
artboards. Nothing measures the shipped UI against the artboards: drift
between the two is invisible until a human squints at both. The epic
(CDT-713) makes conformance mechanical. This ticket — child 1 — builds the
checker. Epic children 2–4 are done only when this checker passes for their
screens.

Two layers:

- **Layer A (token check)** — a Go test reads each artboard's inline
  styles (through the committed, flattened reference pages, which carry
  those styles verbatim) and the shipped `style.css`, and asserts each
  screen's scope carries the artboard's background, accent, text colour,
  font families, and the font size and weight of its named elements. No
  browser. Runs in CI: the existing `control-plane` smoke job runs
  `go test ./...`, so a Go test file under `control-plane/` is
  auto-discovered. No CI file changes.
- **Layer B (rendered measurement)** — the pinned container
  `chief-conformance:cdt-714` renders each committed reference page and the
  matching live view (static copy + recorded journal fixture — never a
  running chiefd), reads `getBoundingClientRect()` and computed styles of
  every `data-conf="<role>"` element on both sides, and `check.sh`
  compares them.

The live side at v2.7.1 has no `data-conf` markers. That is the point: the
baseline run fails on the unmarked screens (AC2), and later epic children
add the markers to the live markup until the checker passes.

## Design decisions

- **One flattener, one consumer.** The artboards speak the Penpot export
  mini-language (`<x-dc>`, `<helmet>`, `<sc-for>`, `{{…}}`, per-board
  `renderVals()`; `support.js` itself is not in the repo). The committed
  generator flattens it once into static HTML. Layer A reads the reference
  pages instead of re-parsing the artboards, so the mini-language has
  exactly one implementation in the repo.
- **Font parity by construction.** Under `--network=none`, remote webfonts
  (the artboards' Google Fonts links) load on neither side. Reference
  pages load only repo-local OFL fonts via `@font-face`; the harness
  injects the identical `@font-face` block into the staged live copy and
  strips remote font URLs from both sides. Families are compared as the
  declared strings, and measured metrics resolve against the same local
  font set on both sides.
- **The checker never runs chiefd.** The live side of every measurement is
  a static page copy plus a recorded journal fixture, staged like
  SPEC-047's stream harness (`web/conformance/stream/`).

## MUST

- **M1 — Checker output and exit code (AC1).** `check.sh` prints one row
  per screen and per measured element/property: screen name, the element's
  `data-conf` role (or token name for Layer A), expected value, actual
  value, and PASS or FAIL. Rows carry numbers and strings only — no
  screenshots. It MUST exit 1 on any FAIL and 0 when all PASS.
- **M2 — data-conf anchor contract (AC5).** Every measured element carries
  `data-conf="<role>"` in BOTH the reference page and the shipped live
  markup (the live templates in `index.html`/`app.js`). A role present on
  one side and missing on the other MUST be a FAIL row, not a skip. The
  role vocabulary per screen is owned by the reference generator's role
  table; epic children add the same roles to the live markup.
- **M3 — Layer B measurement tolerances (AC5).** Colour and font compare
  exact; size, padding, gap, radius, and width compare within ±2 px.
  `getBoundingClientRect()` and computed styles are read on both sides.
  `size` means the computed `font-size`; among the rect dimensions only
  `width` is compared — `height` is recorded by the driver but not
  asserted.
- **M4 — Pinned container invocation (AC4).** Layer B runs only inside
  `chief-conformance:cdt-714`, invoked verbatim:
  `docker run --rm --network=none --user 1000:1000 --read-only --tmpfs /tmp -e HOME=/tmp -v "$PWD:/work:ro" chief-conformance:cdt-714 chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage --user-data-dir=/tmp/p --window-size=1280,820 --dump-dom "file:///work/<page>"`.
  The one sanctioned deviation: the Phone screen runs
  `--window-size=390,844` (per `canvas.json`, artboard 08 is 390×844).
  The invocation is verbatim except (a) the mount source is the harness's
  staged tree for the side under measurement (`-v "$dir:/work:ro"`, staged
  from the repo by `stage.sh`, never the raw checkout), and (b) measurement
  runs append `--virtual-time-budget=500` after the pinned chromium flags
  (the T0(d) `fonts.ready` ruling); the probe run carries none.
  The Dockerfile at `control-plane/cmd/chiefd/web/conformance/Dockerfile` MUST
  carry base `debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0`
  and the chromium `>= 156.0.8078.114` version gate UNCHANGED (maintainer
  decision). No remote URL, no Playwright, no Node in the measurement path.
- **M5 — Fail closed on image absence (AC7).** `check.sh` runs Layer A
  without Docker. When `chief-conformance:cdt-714` is absent, Layer B MUST
  fail closed — non-zero exit, a message naming the image — the same
  contract as `web/conformance/stream/test.sh`. Overall exit is 1. Layer B
  MUST NOT run in CI.
- **M6 — Reference committed and regenerable (AC6).** Flattened static HTML
  for each of the 10 artboards is committed under
  `docs/mockups/chief-ui-canvas/reference/`, generated by a committed
  script from the artboards' `renderVals()` — not hand-edited. Reference
  pages load only repo-local OFL fonts and local assets, and render over
  `file://` with no network. Regenerating MUST reproduce the committed
  bytes exactly. `.gitattributes` MUST mark the generated reference HTML
  `linguist-generated` (the repo has none today — create it).
- **M7 — Layer A scope assertions (AC3).** The Layer A Go test under
  `control-plane/` asserts each screen's live scope (the page's own
  `body[data-view=…]` mechanism in `style.css`) carries the artboard's
  background, accent, text colour, font families, and the font size and
  weight of the screen's named elements. The test MUST NOT re-implement
  the mini-language: it reads the committed reference pages. A token row
  resolves the screen's scope first; when the scope declares no value it
  falls back to the shipped `:root` token set (the CDT-698 one-token
  reality), names its source in the row's actual value, and therefore
  FAILs at the baseline — it flips to PASS only when the scope itself
  carries the token.
- **M8 — The embed list stays narrow.** `web.go` embeds the shipped assets
  by explicit file list. The new `web/conformance/` subtree MUST NOT enter
  the `go:embed` list (the `web_test.go` embed-narrowing test keeps
  passing), and the harness MUST NOT commit a second copy of the app's
  markup.
- **M9 — Concurrency safety.** Every container run MUST stay ephemeral:
  `--rm`, no fixed container name (SPEC-047 precedent; the live-container
  tests are not concurrency-safe).
- **M10 — Epic shared rules (AC8).** The fixture driving the live view
  contains only data recorded from a real journal — no invented rows. The
  checker loads nothing from outside loopback. Every bundled font is OFL.

## SHOULD

- The generator SHOULD be bash + `jq` (+ a small literal-object extractor
  for `renderVals()`), so the repo needs no new runtime for docs tooling.
- The harness SHOULD reuse the stream harness's probe ruling: one probe
  run decides whether `--dump-dom` races the page's fixture refetch, and
  `--virtual-time-budget` is added only then.
- `check.sh` SHOULD print Layer A rows and Layer B rows under one format
  so a single transcript reads top to bottom.

## MUST NOT

- The checker MUST NOT run or require a running chiefd, a network
  connection beyond loopback (none at all under `--network=none`), a
  Node runtime, or Playwright.
- The pinned invocation, digest, and chromium version gate MUST NOT be
  altered by this ticket.
- The generated reference HTML MUST NOT be hand-edited; drift is fixed in
  the generator.
- The checker MUST NOT widen the `go:embed` list or serve harness assets
  from the page's routes.
- Layer B MUST NOT gate the CI lane: CI runs Layer A only.

## Fidelity caveat (recorded limitation)

The flattening reproduces the artboards' inline styles and layout boxes,
not Penpot's renderer. Measured values are reference-vs-live parity under
the container's local font set — not Penpot-pixel parity. Fraunces (the
artboards' display face) has no repo-local OFL file; both sides resolve it
to the same local serif fallback, so parity holds but the rendered face is
the fallback, not Fraunces. Inter and JetBrains Mono use the shipped
repo-local woff2 files on both sides.

## Screen ↔ view mapping

Built from `canvas.json` and the view registry (`VIEWS`, `app.js:70`) and
the page's own scope mechanism (`body[data-view]`, `style.css:219+`):

| # | Artboard (`canvas.json` order) | Live view | Live scope mechanism |
|---|-------------------------------|-----------|----------------------|
| 1 | `Main.dc.html` — Clean board + detail drawer | Board | `body[data-view=board]`; board drawer open (`openBoardDrawer`) |
| 2 | `Console.dc.html` — Dark ops console | Console | `body[data-view=console]` (`#console`) |
| 3 | `Kanban.dc.html` — Kanban by run state | Kanban | `body[data-view=kanban]` |
| 4 | `Timeline.dc.html` — Timeline of runs | Timeline | `body[data-view=timeline]` |
| 5 | `ChatFirst.dc.html` — Chat-first Chief | Chat | `body[data-view=chat]` |
| 6 | `RunDetail.dc.html` — Run detail focus | Run detail | `body[data-view="detail"]` (`#detail`) |
| 7 | `Palette.dc.html` — Command palette | Command palette | `#palette-backdrop` overlay (Ctrl+K) |
| 8 | `Mobile.dc.html` — Phone | Summary at 390 px | `body[data-view=summary]`, window `390,844` |
| 9 | `Calm.dc.html` — Calm summary | Summary | `body[data-view=summary]` |
| 10 | `Triage.dc.html` — Needs-you triage | Triage (home) | `body[data-view=triage]` |

The harness opens each live state through the page's own pathways: the
`data-view` assignment, the board drawer (`openBoardDrawer`), and the
palette's Ctrl+K overlay. It never patches page code.

## The v2.7.1 baseline rule (AC2)

The baseline proves the checker bites: live files are taken from tag
`v2.7.1` (`git show v2.7.1:control-plane/cmd/chiefd/web/…`), the checker
from this branch. At that tag the live markup carries no `data-conf`
markers, so at least Calm, Kanban, and Timeline FAIL. This ticket's run
produces that transcript and attaches it to Linear issue CDT-714 before
ship. Later epic children land markers and drive the same checker to PASS
for their screens.

## Test

- `control-plane/cmd/chiefd/web/conformance/layerA.awk` — the Layer A
  parser (AC3). One committed program, two callers: `check.sh` execs it
  for the checker's Layer A rows, and
  `control-plane/cmd/chiefd/web_conformance_layerA_test.go` execs the
  same file with argv only and pins its rows against the v2.7.1 baseline
  table (`layerABaselines`). The parser is dialect-portable: it runs
  under gawk on the host and mawk inside the G-02 image.
- `control-plane/cmd/chiefd/web_conformance_layerA_test.go` — the Layer A
  suite (AC3): the CDT-676 pins and the embed-narrowing test in
  `web_test.go` keep passing beside it. The smoke job's `go test ./...`
  discovers the suite — no CI file changes.
- `control-plane/cmd/chiefd/web/conformance/check-test.sh` — the checker
  lane: row format and exit codes (AC1), comparison semantics and the
  missing-role FAIL (AC5), the verbatim Dockerfile and invocation pins
  (AC4), the fail-closed image-absent branch via a stubbed `docker` on
  `PATH` (AC7), the fixture-provenance and loopback-only and OFL asserts
  (AC8), and the reference regeneration report (AC6). Its Layer A
  cross-check diffs the two callers' per-screen row
  tables inside the digest-pinned G-02 image
  (`golang:1.27-bookworm@sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea`);
  the lane fails closed when that image is absent.
- `docs/mockups/chief-ui-canvas/reference/generate.sh --check` —
  regenerate to a temp dir and diff; `check-test.sh` runs it and asserts
  the byte-identity report (AC6).
- `bash control-plane/cmd/chiefd/web/conformance/check.sh` — the live run
  (AC2 baseline against `v2.7.1`; AC7's image-absent behaviour).

## Acceptance criteria

### CDT-714

- **AC1.** Checker output and exit code. `bash
  control-plane/cmd/chiefd/web/conformance/check.sh` prints one row per
  screen and per measured element/property: screen name, element
  `data-conf` role (or token name for Layer A), expected value, actual
  value, PASS or FAIL. Numbers and strings only, no screenshots. Exits 1
  on any FAIL, 0 when all PASS.
  Verify: bash control-plane/cmd/chiefd/web/conformance/check-test.sh
- **AC2.** [process] The checker bites — baseline. A baseline gate run
  against the UI as of tag `v2.7.1` shows FAIL on at least Calm, Kanban,
  and Timeline. The run transcript is attached to Linear issue CDT-714
  before ship. Who produces it: this ticket's run; live files from
  `v2.7.1`, checker from this branch.
- **AC3.** Layer A (token check) in CI. A Go test under `control-plane/`
  reads each artboard's inline styles and the shipped `style.css`, and
  asserts each screen's scope carries the artboard's background, accent,
  text colour, font families, and the font size and weight of its named
  elements. The existing smoke triggers push/PR to master and
  workflow_dispatch suffice — the control-plane smoke job runs
  `go test ./...`, so the test file is auto-discovered and no CI file
  changes.
  Verify: bash control-plane/cmd/chiefd/web/conformance/check-test.sh --layer-a
- **AC4.** Layer B pinned container. Layer B runs only inside
  `chief-conformance:cdt-714` with the pinned run command verbatim
  (`--network=none --user 1000:1000 --read-only --tmpfs /tmp -e
  HOME=/tmp`, `-v "$PWD:/work:ro"`, `chromium --headless --no-sandbox
  --disable-gpu --disable-dev-shm-usage --user-data-dir=/tmp/p
  --window-size=1280,820 --dump-dom "file:///work/<page>"`; the Phone
  screen at `--window-size=390,844`). The Dockerfile is committed at
  `control-plane/cmd/chiefd/web/conformance/Dockerfile` with base
  `debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0`
  and the chromium `>= 156.0.8078.114` gate unchanged. No remote URL, no
  Playwright, no Node.
  Verify: bash control-plane/cmd/chiefd/web/conformance/check-test.sh
- **AC5.** Layer B measurement. The harness loads each committed
  reference page and the matching live view (static copy + recorded
  journal JSON fixture, never a running chiefd), reads
  `getBoundingClientRect()` and computed styles of every element marked
  `data-conf="<role>"` on both sides; `check.sh` compares colour and font
  exact, size, padding, gap, radius, width within ±2 px. A `data-conf`
  role present on one side and missing on the other is a FAIL, not a
  skip.
  Verify: bash control-plane/cmd/chiefd/web/conformance/check-test.sh
- **AC6.** Reference committed and regenerable. Flattened static HTML for
  each of the 10 artboards is committed under
  `docs/mockups/chief-ui-canvas/reference/`, generated by a committed
  script from the artboards' `renderVals()`, not hand-edited; pages load
  only repo-local OFL fonts and local assets and render over `file://`
  with no network; the reference HTML is marked linguist-generated in a
  new `.gitattributes`.
  Verify: bash control-plane/cmd/chiefd/web/conformance/check-test.sh
- **AC7.** Image-absent behaviour. `check.sh` runs Layer A without
  Docker. When `chief-conformance:cdt-714` is absent, Layer B fails
  closed with a message naming the image (the
  `conformance/stream/test.sh` contract) and overall exit is 1. Layer B
  does not run in CI.
  Verify: bash control-plane/cmd/chiefd/web/conformance/check-test.sh
- **AC8.** Epic shared rules. The fixture that drives the live view
  contains only data recorded from a real journal (no invented rows); the
  checker loads nothing from outside loopback; every bundled font is OFL.
  Verify: bash control-plane/cmd/chiefd/web/conformance/check-test.sh

## Alternatives considered

- **Playwright / Node-based harness** — rejected: the maintainer-pinned
  path is a bare chromium in the approved image; Playwright adds a Node
  runtime and a second driver model.
- **Screenshots + pixel diff** — rejected: the AC mandates numbers and
  strings only, and pixel diffs break on font rasterisation noise.
- **Layer A parsing the artboards directly** — rejected: it would
  re-implement the mini-language a second time; the flattened reference
  pages carry the same inline styles and are the single parse target.
- **Serving the live view from a real chiefd for Layer B** — rejected:
  static copy + recorded fixture keeps the measurement hermetic and
  reproducible (the SPEC-047 harness precedent).

## Validation

- **Checker lane.** `bash control-plane/cmd/chiefd/web/conformance/check-test.sh`
  exits 0 (T6, 2026-12-03; re-proven after the rework round): 61
  assertions over the AC4 pins, the AC8 provenance and loopback and OFL
  asserts, the AC6 regeneration report (`generate.sh --check` exits 0 and
  names the 10 pages byte-identical), the AC7 fail-closed run, the AC1 exit
  codes on staged all-PASS, drifted, and faulted runs, the AC5 tolerance
  edges in both directions, and the Layer A cross-check.
- **Layer A suite.** `go test ./cmd/chiefd/ -run LayerA -count=1` inside
  the pinned G-02 image is green (T5/T6, 2026-12-03; re-proven after the
  rework round).
- **AC2 baseline.** The live run against the `v2.7.1` files exits 1 over
  243 rows — 15 PASS, 228 FAIL, with Calm, Kanban, and Timeline among the
  failing screens (T7, 2026-12-03). The transcript is attached to Linear
  issue CDT-714.
- **Reference regen.** `generate.sh --check` prints `OK: 10 pages
  byte-identical` and exits 0 (T2, 2026-12-03; re-proven after the rework
  round).

## Version History

| Date | Change |
|------|--------|
| 2026-12-03 | SPEC-048 created (CDT-714 child 1): the two-layer conformance checker — Layer A token rows from the committed reference pages, Layer B rendered measurement inside `chief-conformance:cdt-714` — with the v2.7.1 baseline rule, the pinned container invocation, and the checker lane. Rework round 1 (TL review): the Layer A parser moved into the committed `layerA.awk` (one parser, two callers), every FAIL row counts toward the exit code, and the screen↔view table now names the live mechanisms the harness drives. |
| 2026-12-03 | Rework round 2 (Step 9 review): AC6's Verify line is the checker lane, which now carries the AC6 section that runs `generate.sh --check` and asserts the byte-identity report; the `specs/TDD.md` index row matches the spec heading; the Covers line names the repo-root `.gitattributes` that carries the `linguist-generated` rule. |
