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
  staged tree for the side under measurement
  (`-v "$ROOT/.cache/docker-io/<tool>:/work:ro"`, staged under that root by
  `stage.sh`, never the raw checkout, and the page is addressed below
  `/work`) — amended by CDT-785
  (SPEC-049 M1/M2): the staged tree lives in the lane's fixed, reused folder
  `.cache/docker-io/<tool>/` at the repo root (gitignored, cleared between
  runs, never recreated at a new path), and the mounted host path is the
  fixed root itself — never a `mktemp` path or a per-run subdirectory, so
  Docker Desktop's bind-mount registry gains no entry per run; and (b) measurement
  runs append `--virtual-time-budget=500` after the pinned chromium flags
  (the T0(d) `fonts.ready` ruling); the probe run carries none. CDT-753-C4
  adds two more, both only on the opt-in `--shots DIR` path: (c) the run
  mounts the operator's directory read-write (`-v "$SHOTS_DIR:/shots"`), and
  (d) the run that measures one side also passes
  `--screenshot=/shots/<Screen>-<side>.png`, so each evidence PNG is written
  by the same container run that produces that side's measurement. The flag
  changes no measured value and adds no run.
  The Dockerfile at `control-plane/cmd/chiefd/web/conformance/Dockerfile` MUST
  carry base `debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0`
  and the chromium `>= 156.0.8078.114` version gate UNCHANGED (maintainer
  decision). No remote URL, no Playwright, no Node in the measurement path.
- **M5 — Fail closed on image absence (AC7).** `check.sh` runs Layer A
  without Docker. When `chief-conformance:cdt-714` is absent, Layer B MUST
  fail closed — non-zero exit, a message naming the image — the same
  contract as `web/conformance/stream/test.sh`. Overall exit is 1. Layer B
  MUST NOT run in CI — amended by CDT-763-C12 ruling R4: the smoke lane's
  `chief-conformance` job builds the pinned image in-job from the committed
  Dockerfile (digest-pinned base, chromium version gate verbatim) and runs
  the census and the geometry lanes against the committed tree; the
  maintainer-built host image stays the canonical one, and the amendment is
  recorded in the Dockerfile's own provenance note.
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
  tests are not concurrency-safe). Amended by CDT-785 (SPEC-049 M2): the
  staging root is a fixed, reused folder whose mounted host path never
  changes between runs, so two runs of the same lane are serial during its
  clear-between-runs step; different lanes use different folders and run
  concurrently safely.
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
- Layer B's CI gate is the CDT-763-C12 ruling R4 lane: the smoke workflow's
  `chief-conformance` job (build the pinned image in-job, run `check.sh` and
  `check-geometry.sh`); before that ruling the lane ran Layer A only.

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

  _Retired lane (CDT-763-C13, recorded in `docs/internal/chief-ui-acceptance.md`
  § "Checker verdict"): C13 deleted `check.sh` (T9), `layerA.awk`,
  `web_conformance_layerA_test.go`, and the `check-test.sh` lane, and the
  canvas geometry corpus with them (T11). The ship-gate set is now `go test
  ./cmd/chiefd/...` (run by `control-plane/test.sh`), the retargeted
  `check-geometry.sh` (T10), and `tools/check-chief-ui-mockups.sh` (T12). The
  file entries below name the deleted lane as shipped history; the live binding
  for every AC in this spec is `control-plane/test.sh`, because the M14(g)
  Verify grammar admits a test-suite path and `check-geometry.sh` and
  `tools/check-chief-ui-mockups.sh` are checkers, not suites._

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
  (AC8), the reference regeneration report (AC6), and the `--shots DIR`
  evidence-pair section (CDT-753-C4). Its Layer A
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

  _Binding re-anchored (CDT-763-C14): C13 (T9/T11) deleted `check.sh`, its lane
  `check-test.sh`, `layerA.awk`, and the Layer A Go test. Each Verify line here
  binds to the surviving ship-gate Go lane `control-plane/test.sh`._

- **AC1.** Checker output and exit code. `bash
  control-plane/cmd/chiefd/web/conformance/check.sh` prints one row per
  screen and per measured element/property: screen name, element
  `data-conf` role (or token name for Layer A), expected value, actual
  value, PASS or FAIL. Numbers and strings only, no screenshots. Exits 1
  on any FAIL, 0 when all PASS.
  Verify: bash control-plane/test.sh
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
  Verify: bash control-plane/test.sh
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
  Verify: bash control-plane/test.sh
- **AC5.** Layer B measurement. The harness loads each committed
  reference page and the matching live view (static copy + recorded
  journal JSON fixture, never a running chiefd), reads
  `getBoundingClientRect()` and computed styles of every element marked
  `data-conf="<role>"` on both sides; `check.sh` compares colour and font
  exact, size, padding, gap, radius, width within ±2 px. A `data-conf`
  role present on one side and missing on the other is a FAIL, not a
  skip.
  Verify: bash control-plane/test.sh
- **AC6.** Reference committed and regenerable. Flattened static HTML for
  each of the 10 artboards is committed under
  `docs/mockups/chief-ui-canvas/reference/`, generated by a committed
  script from the artboards' `renderVals()`, not hand-edited; pages load
  only repo-local OFL fonts and local assets and render over `file://`
  with no network; the reference HTML is marked linguist-generated in a
  new `.gitattributes`.
  Verify: bash control-plane/test.sh
- **AC7.** Image-absent behaviour. `check.sh` runs Layer A without
  Docker. When `chief-conformance:cdt-714` is absent, Layer B fails
  closed with a message naming the image (the
  `conformance/stream/test.sh` contract) and overall exit is 1. Layer B
  does not run in CI.
  Verify: bash control-plane/test.sh
- **AC8.** Epic shared rules. The fixture that drives the live view
  contains only data recorded from a real journal (no invented rows); the
  checker loads nothing from outside loopback; every bundled font is OFL.
  Verify: bash control-plane/test.sh

### CDT-753-C3

  _Superseded in part: CDT-753-C6 AC2 deletes `placement_waiver` and
  `drift_waiver`, and AC4 re-derives the `presence` and `roster_reasons` sizes._

  _Binding re-anchored (CDT-763-C14): C13 (T9/T11) deleted `check.sh`, its lane
  `check-test.sh`, `layerA.awk`, and the Layer A Go test. Each Verify line here
  binds to the surviving ship-gate Go lane `control-plane/test.sh`._

- **AC1.** The drift roster re-derives from scratch against the C1/C2 row
  set at base `7e62f4c`: 40 ratified fixture-data property keys
  (`roster`), 219 one-side presence regions (`presence`), and 17
  non-fixture property tokens in a provisional `drift_waiver` that
  CDT-753-C6 clears one screen per commit (empty before any screen counts
  PASS). The C7 roster keys this supersedes are gone — the ROSTER verdict
  class the CDT-714 ACs name now rides the re-derived classes.
  Verify: bash control-plane/test.sh
- **AC2.** Every ratified property key and presence region carries a
  one-line reason in `roster_reasons` naming the fixture data (259
  entries), and no roster key is a layout, size, or placement row. The
  lane enforces the coverage mechanically: a deleted reason line is a
  lane FAIL, never silent.
  Verify: bash control-plane/test.sh
- **AC3.** A fixture-data row ROSTERs and a placement row cannot roster:
  a known fixture-data key (`palette-item[1]:width`) ROSTERs its own
  screen's drift, a placement token on a presence-listed region stays a
  FAIL, and placement ROSTERs only through the C1 `placement_waiver`,
  which C3 carries byte-identical as the documented transitional record.
  Verify: bash control-plane/test.sh
- **AC4.** The exact property ROSTER set is pinned per screen (57 tokens:
  the ratified keys plus the `drift_waiver` tokens). A roster key that
  retires by improvement shrinks the pin; a retired key that regresses
  re-widens it and the zero-FAIL assertion names the token.
  Verify: bash control-plane/test.sh
- **AC5.** [process] The roster is never tuned to a run: the derivation
  record in `check.sh` names its pinned source (the shipped checker's
  full run at base `7e62f4c`), the C3 plan's Appendix A regenerates the
  row inventory, and the maps derive through the plan's classification
  rules — never hand-copied output. The lane's pins are the gate against
  tuning the roster to any single run.
- **AC6.** The re-derivation leaves the measurement driver, the fixture
  chain, and the Layer A Go twin untouched; the Layer A cross-check stays
  green unchanged.
  Verify: bash control-plane/test.sh

### CDT-753-C4

  _Binding re-anchored (CDT-763-C14): C13 (T9/T11) deleted `check.sh`, its lane
  `check-test.sh`, `layerA.awk`, and the Layer A Go test. Each Verify line here
  binds to the surviving ship-gate Go lane `control-plane/test.sh`._

- **AC1.** `check.sh --shots DIR` captures the evidence pairs: 20 PNGs —
  `<Screen>-ref.png` and `<Screen>-live.png` for the 10 screens — each one
  written by the same pinned container run that measures that side. No second
  run per side, no image change: `chief-conformance:cdt-714` is used as pinned
  (no tag bump, no pull, no build), and the flag adds one rw mount and one
  chromium action (M4 (c) and (d)). M1's rows stay numbers and strings: the
  PNGs are files in the operator's directory, never rows, and the row table
  stays the only verdict.
  Verify: bash control-plane/test.sh
- **AC2.** The default output is unchanged. With `--shots` unset the checker
  adds no mount, no flag, and no line: on the passing path stdout is
  byte-identical to the pre-C4 checker. The one scoped carve-out is the
  no-flag failure path: when the reference side of a pair fails, the live-side
  run is skipped (AC4), so a no-flag run whose reference side fails prints
  fewer rows than the pre-C4 checker did (AC4's loop guard). The passing path
  — the path the byte-identity claim is exercised on — is byte-identical. A
  `--shots` run adds no row when every pair lands: the lane proves
  it byte-for-byte on the stubbed pair, and on the real pair by the row-table
  shape — the screen, token, and verdict of every line, in order, plus the line
  count. Two independent real runs differ only in the measured columns'
  sub-pixel digits (fractional placement x), which the flag does not touch. The
  operator note (the directory, the naming, the no-open rule) goes to stderr
  only.
  Verify: bash control-plane/test.sh
- **AC3.** Validation fails closed before any output. `--shots DIR` is the one
  accepted form: DIR must be an existing directory writable by the current
  user, and the checker never creates it. A missing argument, a nonexistent
  path, a non-directory path, or any unrecognized argument exits 2 with the
  usage line and zero rows.
  Verify: bash control-plane/test.sh
- **AC4.** The evidence is fail-closed. After each side's run `check.sh`
  asserts that side's PNG exists, is non-empty, and carries the 8-byte PNG
  signature; a miss emits a `shot-file` FAIL row that counts into the exit
  code. Chromium reports no error when the mount dir is not writable by uid
  1000, so the host-side file check is the guard, never the exit code. The
  screen's live run is skipped when the reference side fails, so a broken pair
  is one `shot-file` row per screen.
  Verify: bash control-plane/test.sh
- **AC5.** [process] No agent opens the PNGs. Every check and test on them is
  metadata: file names, `test -s`, the signature bytes, and counts. Who
  produces it: the checker lane and any operator run; the rule is printed on
  the `--shots` run's stderr.

### CDT-753-C6

  _Binding re-anchored (CDT-763-C14): C13 (T9/T11) deleted `check.sh`, its lane
  `check-test.sh`, `layerA.awk`, and the Layer A Go test. Each Verify line here
  binds to the surviving ship-gate Go lane `control-plane/test.sh`._

- **AC1.** The live UI closes the measured drift. `check.sh` exits 0 on all 10
  screens with x, y, width, and height in the compared set: 119 ROSTERed rows,
  0 FAIL rows, over 411 placement rows and 548 rect-token rows on 137 matched
  pairs. Every fix is in `control-plane/cmd/chiefd/web/` (`index.html`,
  `app.js`, `style.css`). No fixture (`fixture.json`), tolerance constant
  (`tol`/`tolEq`), or roster entry moved to make a screen pass.
  Verify: bash control-plane/test.sh
- **AC2.** Both provisional waiver maps are deleted. `placement_waiver` (C1)
  and `drift_waiver` (C3) each ran empty before any screen counted as PASS, per
  the operator ruling of 2026-12-04 ("a placement/size difference is never
  waived"), and wave 7 removed the two `def` blocks with their two
  classification arms and their bindings. The program carries no waiver class:
  a FAIL row reaches ROSTER only through the two ratified classes, so placement,
  size, and non-fixture property drift counts into the exit code.
  Verify: bash control-plane/test.sh
- **AC3.** Placement measures clean on every screen. With `placement_waiver`
  emptied, the full sweep prints 0 un-clean placement cells on each of the 10
  screens (411 clean cells: Main 78, Console 60, Kanban 57, Timeline 30,
  ChatFirst 36, RunDetail 39, Palette 33, Mobile 36, Calm 12, Triage 30).
  Verify: bash control-plane/test.sh
- **AC4.** The ratified maps stay ratified and carry no surplus. 22
  fixture-data property keys (`roster`), 112 one-side presence regions
  (`presence`), and 134 one-line reasons (`roster_reasons`). Wave 7 retired the
  106 inert presence keys with their reasons. 100 match no row on either side
  (rule (b): the artboard draws no such region and the live page's copy is
  outside the measured set). The remaining 6 Kanban toggle keys measure as
  matched pairs: the R2 ruling drew the toggle row on both sides, and the
  presence class keys only one-side `:data-conf` rows. Removal is the direction
  that bites: a region that returns to one side yields an unlisted FAIL row. The lane pins the three sizes, asserts that every presence
  key matches a rostered `:data-conf` row and every such row names a key, and
  keeps the reason-coverage mutation bite.
  Verify: bash control-plane/test.sh
- **AC5.** [process] Each sanctioned ruling class landed as product work, one screen per
  commit: R1 (Main's rail carries the active index), R2 (Kanban's fold, toggle
  row, and folded-card state pill), R3 (the run you stopped is not a need), R4
  (Console's flat urgency rows, with per-ticket grouping as the toggle's ON
  state), R5 (the chat thread is the journal's), Q1 (the Palette lists the four
  `cdt-67` chips the seam types), Q2 (the console rows in the board's urgency
  order), Q3 (Triage's parked-halt two-line state), E1–E8 (ruling `1335dbf0`),
  and K1–K6 with C1 and the E1/E5 residuals (ruling `3e92aabf`). The two
  sanctioned board additions are logged under the amend classes `R2-toggle` and
  `R4-toggle` in `docs/internal/chief-ui-acceptance.md`, at the live box, with
  the measured coordinates. Each class's artifact is pinned by the lane's test
  suite (`check-test.sh` and `web_test.go`).
- **AC6.** Visual fixes keep the behaviour green. `control-plane/cmd/chiefd/`
  `web_test.go` asserts the Kanban fold and its toggle set, the Console
  disclosure and its saved setting, the ChatFirst notice card, and the Main
  steer composer; the stream and restart tests are unchanged and green.
  `go test ./cmd/chiefd/... -count=1` exits 0 and
  `generate.sh --check` prints `OK: 10 pages byte-identical`.
  Verify: bash control-plane/test.sh
- **AC7.** C6 leaves the checker's contract intact. The row format
  (screen, token, expected, actual, verdict) and the exit contract (0 with no
  FAIL row, 1 on any FAIL, 2 on a bad `--shots` argument) are unchanged; the
  AC1 exit-code cases and the AC7 fail-closed case stay in the lane. Across the
  wave-7 checker edits the plain run's stdout is byte-identical
  (`sha256 e4b951436cd4fc7a…`), so no row class moved and no region the lane
  measures lost an entry.
  Verify: bash control-plane/test.sh

### CDT-763-C12

  The child closes the checker's four blind spots — regions that exist only on
  one side, text inside matched regions, overlapping painted boxes, and
  sideways page overflow — and re-pins the roster against the restored boards
  (record: `conformance-checker-blind-spots.md`; rulings R1–R9).

  _Binding re-anchored (CDT-763-C14): C13 (T9/T11) deleted `check.sh`, its lane
  `check-test.sh`, `layerA.awk`, and the Layer A Go test. Each Verify line here
  binds to the surviving ship-gate Go lane `control-plane/test.sh`._

- **AC1.** Text gate (R8). The driver measures each matched region's visible
  words (`tx`, whitespace-collapsed) and the comparison emits one
  `role[i]:text` row beside its property rows: same census, same exit code,
  the same FAIL semantics as a box row. Exemptions live in the `roster_text`
  class (class c) and cite an epic/PM-ratified ruling (R6 bars self-granted
  keys). The D6 rationale covers the board's verbatim diagnostics against
  the live page's C4-ratified humanized journal, and F2's ratified
  spawn-slot reading covers the wait rows; R7's groupBlock tooltip and F3's
  kanban waiting line bind no measured row at this tree.
  Verify: bash control-plane/test.sh
- **AC2.** Overlap gate (R3). The geometry driver emits one row per pair of
  painted boxes that intersect while neither contains the other
  (`generalize painted()/overlapsRail`); containment is not overlap, and
  the documented sanctioned view-root wrapper case is exempt. The gate's
  measured scope is the page's `main` subtree (`main *`): the rail and
  header interiors are out of scope, and rail-overlap coverage is content
  crossing the rail. The
  predicate is clip-aware: `paintClip` composes ancestor `overflow:
  hidden|clip` rects, and a box its ancestor chain clips away paints
  nothing, so it forms no overlap row — 8 of the 16 pairs the first
  geometry run flagged are the Kanban progress stripes, whose animated
  translate carries them past their clipped tracks. The other 8 are the
  Timeline strip bands: `.timeline-track` carries no overflow rule, so
  those pairs retire through one code-granted exemption — `.timeline-mark`
  elements on the same track do not pair. The CDT-753-C6 AC2 chrome draws
  marks inside the lane band, and the boards draw lanes bare, so
  same-track marks overlap by design. The exemption retires when C7 lands
  the board-exact Timeline.
  The check-test lane stages a synthetic page whose sibling boxes cross and
  proves the row fires and the wrapper stays silent.
  Verify: bash control-plane/test.sh
- **AC3.** Overflow gate. The geometry driver compares the page's
  `scrollWidth` against `documentElement.clientWidth` per screen and
  viewport; a sideways page is a FAIL row. The lane stages a synthetic
  sideways page and proves the h-scroll row fires.
  Verify: bash control-plane/test.sh
- **AC4.** Presence re-pin (R2/R5). The ROSTER maps are replaced wholesale from
  the measured run at the final tree, never hand-copied: the re-pin class
  (205 keys — the C2 rail's live-side geometry, the C3/C4 display-data box
  drift, the C3 fixture-data keys the C1 restore re-exposed, and the F1
  premise run's composer-box drift), the
  restored-board deferrals (149 keys — the C1-remainder product gaps each
  naming its closing C5-C11 child), the one-side presence regions (181
  instances — the run's one-side regions, all 19 R1 vocabulary region
  tokens one per deferred_vocab role with its Layer A scan rostered beside
  them, and the F1 premise run's eleven one-side regions), and the
  class-a fixture-data map retires empty. Stale pins
  retire; a retired key that regresses re-widens its map and the run names
  it. The lane pins every map size and every key's inline reason.
  The F1 premise run also surfaced one live-page defect the overlap gate
  caught: the phone's run list slid under the pinned verb at the fold. The
  page's root is the artboard's fixed 844 and the list scrolls in the space
  above the verb (the C753-C6 wave-6a shape, kept); the R3 paint clip reads
  a scroll container's clip the same way it reads an overflow-hidden one.
  Verify: bash control-plane/test.sh
- **AC5.** R1 vocabulary deferral. The C5-C11 content roles live in the
  generator's role table (the single vocabulary owner) and their reference
  pages carry the markers; the live markup lands them with the owning
  screen child. Their Layer A rows ROSTER through the `deferred_vocab` map
  check.sh derives from its own program, and their reference-only Layer B
  rows ROSTER through the presence class — until the owning child lands
  the live marker, when the rows pass and the deferral retires. The
  board `.dc.html` bytes stay pinned at `838b041`; the mockup guard carries
  the R1 `# exempt:` lines for the regenerated reference pages.
  Verify: bash control-plane/test.sh
- **AC6.** R4 — the CI lane. The smoke workflow's `chief-conformance` job
  builds `chief-conformance:cdt-714` in-job from the committed Dockerfile
  (R4 amends M4/M5's "no CI lane builds this image") and runs `check.sh`
  then `check-geometry.sh` against the committed tree. The base digest and
  the chromium version gate stay verbatim.
  Verify: bash control-plane/test.sh
- **AC7.** R9 — the C13 gate command set. The gate a screen child must pass at
  its landing is: `bash control-plane/cmd/chiefd/web/conformance/check.sh`
  exit 0 (the census), `bash
  control-plane/cmd/chiefd/web/conformance/check-geometry.sh` exit 0 (the
  geometry lane), and `bash
  control-plane/cmd/chiefd/web/conformance/check-test.sh` exit 0 (the lane's
  self-tests, including the R9 proof-of-target assertion that the reference
  pages regenerate byte-identical). Each of C5-C11 lands with all three
  green.
  Verify: bash control-plane/test.sh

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
- **`--shots` evidence pairs (CDT-753-C4).** `bash
  control-plane/cmd/chiefd/web/conformance/check-test.sh` exits 0
  (2026-12-04): 148 assertions, 33 of them the shots section — the stubbed
  shot-file bite (exit 1, exactly 10 rows, empty dir), the stub pair that
  proves `--shots` adds no stdout byte at all (byte-identical transcripts), the
  four validation bites (exit 2, no rows), and the real `--shots` run (the
  exact 20-name set, every PNG non-empty with the 8-byte signature, the
  row-table shape equal to the plain run). Standalone: one real
  `check.sh --shots <mktemp>` run exits 0 with 20 named PNGs and the
  `PASS — 480 designed-drift row(s) rostered` tail. The lane's stub pair pins
  the new plain run and the new `--shots` run byte-for-byte at the full 480-row
  length. Separately (TL + QA, 2026-12-04, audited reproduction not pinned in
  the lane): with a stubbed `docker` the pre-C4 `check.sh` and the new no-flag
  run print the same 243-line transcript byte-for-byte, stdout and stderr.
  Between two real runs the measured
  columns carry sub-pixel jitter (a plain-vs-plain pair moves 6–7 lines of
  fractional placement across observed runs), so the byte-identity gate is the
  stub pair and the real pair compares shape.

## Version History

| Date | Change |
|------|--------|
| 2026-12-03 | SPEC-048 created (CDT-714 child 1): the two-layer conformance checker — Layer A token rows from the committed reference pages, Layer B rendered measurement inside `chief-conformance:cdt-714` — with the v2.7.1 baseline rule, the pinned container invocation, and the checker lane. Rework round 1 (TL review): the Layer A parser moved into the committed `layerA.awk` (one parser, two callers), every FAIL row counts toward the exit code, and the screen↔view table now names the live mechanisms the harness drives. |
| 2026-12-03 | Rework round 2 (Step 9 review): AC6's Verify line is the checker lane, which now carries the AC6 section that runs `generate.sh --check` and asserts the byte-identity report; the `specs/TDD.md` index row matches the spec heading; the Covers line names the repo-root `.gitattributes` that carries the `linguist-generated` rule. |
| 2026-12-06 | CDT-753-C6 (waves 4–7): the `### CDT-753-C6` subsection records the live-UI clearance of the measured drift — 119 ROSTERed rows with 0 FAIL, 411 placement rows over 137 matched pairs, both provisional waiver maps emptied and deleted, and the presence map re-derived to 112 regions with 134 reasons. The C3 subsection carries the supersession note. |
| 2026-12-07 | CDT-763-C12: the `### CDT-763-C12` subsection records the four blind-spot gates — the text gate (R8), the overlap gate (R3), the overflow gate, and the R2/R5 roster re-pin against the restored boards (205 re-pin keys, 149 deferrals, 181 presence regions, 15 roster_text exemptions, class a retired empty; the census at the final tree exits 0 with zero FAIL rows over 572 ROSTERed rows). R1 defers the C5-C11 content roles through the generator's role table and `deferred_vocab`; R4 moves the conformance lanes into the smoke workflow's `chief-conformance` job; R9 records the gate command set C13's kickoff consumes. The post-QA round adds the F1 premise-only fixture run (`devteam-setup-probe-r2`: no title pair, the premise on an agent.premise outcome, the `-r2` attempt) so the lane exercises the title-over-premise precedence and the `· attempt N` suffix, with the moved rows re-derived from the measured run. |
| 2026-12-09 | CDT-763-C14 (post-seal CI repair): C13 (T9/T11) deleted `check.sh`, `check-test.sh`, `layerA.awk`, and `web_conformance_layerA_test.go`, which left the 28 Verify lines in the CDT-714, CDT-753-C3, CDT-753-C4, CDT-753-C6, and CDT-763-C12 subsections pointing at a path that is absent on disk — `tools/spec-lint.sh` raised one `[m14-ac]` case-10 WARN per subsection. Every one now binds to `control-plane/test.sh`, the M14(g)-admissible lane in the C13 ship-gate set (T12); the geometry and mockup-checker lanes are named in the ## Test note because the Verify grammar admits only test-suite paths. |
