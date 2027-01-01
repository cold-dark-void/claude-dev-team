# SPEC-075: Chief End-to-End Browser Tests — Served-Page Journeys, CI Job, Ship-Gate Check, and Regression Proof

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-30

**Covers**: `specs/core/SPEC-075-chief-e2e-tests.md` (new); `specs/TDD.md` (index row); `control-plane/cmd/chiefd/web/test-chief-e2e.sh` (new suite), `control-plane/cmd/chiefd/web/test-chief-e2e.js` (new CDP browser driver), `control-plane/cmd/chiefd/web/test-chief-e2e-journeys.js` (new journey cases), `.github/workflows/smoke.yml` (new `chief-e2e` job), `tools/ci-workflow-test.sh` (job and docs assertions), `skills/autopilot/SKILL.md`, `skills/autopilot/ship-pipeline.md`, `skills/autopilot/ship-gate-council.md`, `skills/autopilot/test.sh` (ship-gate check fixtures), `README.md` (§ CI required-checks list); `/tmp/CDT-960-renders/` (proof screenshots only, never committed)

---

## Overview

v2.10.61 (CDT-904, `c6c56fe3`) shipped a live Chief that was broken on the
operator's box while every test was green. The render and DOM lanes stage a
static snapshot page (or a `file://` template) inside the renderer container,
where Inter is installed; none loads the pages chiefd actually serves, against
seeded data, and clicks through them. Six regressions shipped:

1. The page fonts returned 404 (the stylesheet kept the mockup-host relative
   paths; chiefd serves them at `/static/fonts/`).
2. Every page stayed stuck on `Loading…`.
3. The desktop sidebar rendered collapsed.
4. The run detail did not close on an outside click.
5. The Overview tab did not come back after another tab.
6. The run detail was too small to read the output (fixed 900 px card,
   `overflow:hidden`, log not scrollable).

CDT-959 (SPEC-078) fixes the first three. At scope time its branch diff touches
`app.js`, `index.html`, `style.css`, `api.go`, `stream.go`, and the tests; the
outside-click close, the Overview-tab return, and the overlay size/output-scroll
fixes are not in that diff. This ticket's suite must find those too; bugs it
finds that CDT-959 does not cover are listed for the driver and marked
`known-fail CDT-959` until they land.

This ticket makes that class of failure impossible to ship again: a
browser-driven end-to-end suite against a temporary chiefd built from the
branch; a CI job that runs it on every push and pull request touching
`control-plane/cmd/chiefd/**`; a ship-choice gate that halts a UI release
unless the suite passed on the final commit; and a recorded proof that the
suite fails on each of the six regressions at `c6c56fe3` and passes on the
CDT-959 fix.

Scope-time reading:

- The approved image `chief-conformance:cdt-714` ships Chromium 156 and `jq`
  only (no Node). The host and CI use Node >=22 for the global WebSocket API;
  the CI job installs Node 22 with the SHA-pinned `actions/setup-node` v4.1.0
  step. A Node DevTools-protocol driver on the host/runner connecting to the
  container's Chromium is the CDT-959 precedent (`test-chief-live-recovery.js` /
  `.sh`) and needs no new image, no Playwright install, and no edit to
  `app.js`, `ui.css`, `style.css`, or `index.html`.
- The seed tool `control-plane/cmd/chiefd/web/conformance/stream/live/seed`
  exists at `c6c56fe3` and appends real journal rows through the engine's own
  append path; the CDT-959 lane already seeds a ≥100 000-event journal this
  way.
- `shipped` and the `release_watch` report are serve-time readings over the
  temp `DEVTEAM_MROOT` (decision-card ledger + `origin/master` ref) and
  `GET /v1/version`; the suite must seed a temp `DEVTEAM_MROOT` git repo and
  ledger for them (see Open Questions).
- Required CI gates are documented in `README.md` § CI (today only `macos` is
  listed as required); `tools/ci-workflow-test.sh` gates workflow shape,
  including G2 (`timeout-minutes` 10 for non-`all-tests`/`macos` jobs) and G3
  (every `uses:` SHA-pinned with a version comment).
- Spec numbering: master holds SPEC-073 (CDT-958), SPEC-074 (CDT-961), and
  SPEC-075 (CDT-960); feat/CDT-963 holds SPEC-076; CDT-959 takes SPEC-078.

## Design decision

- **Suite shape.** `test-chief-e2e.sh` owns the temporary chiefd lifecycle
  (temp data dir, temp `DEVTEAM_MROOT`, free port, process-group cleanup) and
  builds chiefd and the seed tool from the target tree. It starts headless
  Chromium in the sanctioned `chief-conformance:cdt-714` image and runs a Node
  CDP driver (`test-chief-e2e.js`) with hard-failure capture (console errors,
  uncaught exceptions, every 4xx/5xx request, `Loading…` after 2 s, API-listed
  runs missing from the page). The HTTP-status exemptions are `/favicon.ico`
  and `/v1/chat` on the `/chat` page only (neither is served by chiefd); all
  other 4xx/5xx responses remain hard failures. Every journey is its own named case in
  `test-chief-e2e-journeys.js`; failures write a screenshot and console log
  to a temp artifact directory that CI uploads and the repo never commits.
- **Seeding.** The temporary journal has at least 100 000 events plus fixture
  runs in every state chiefd serves: running, halted needing the operator
  (`needs_operator: true`), suspended, shipped (ship card plus an
  `origin/master` release commit naming the ticket in the temp `MROOT`),
  stopped (`operator_halt`), and a release-watch report on `GET /v1/version`.
- **`--root` override (regression proof).** The suite takes `--root <dir>`
  (or `CHIEF_E2E_ROOT=<dir>`), defaulting to the repo root of the suite. It
  builds chiefd and the seed tool from `$ROOT/control-plane`, so the served
  pages are the target tree's go:embed bytes; the driver and test files stay
  in the CDT-960 tree. This is how the same suite runs against `c6c56fe3` and
  the CDT-959 worktree without editing `app.js`, `ui.css`, `style.css`, or
  `index.html`.
- **CI.** A new ubuntu-latest job `chief-e2e` in `.github/workflows/smoke.yml`
  with a diff-touch guard on `control-plane/cmd/chiefd/**`: it skips the
  heavy suite when the path is untouched, runs the suite when touched with
  Node 22 installed by the pinned setup-node action, and on failure uploads
  screenshots and the console log through a SHA-pinned artifact action. The
  job keeps the G2 default `timeout-minutes: 10`. `README.md` § CI names
  `chief-e2e` on the required-checks list for the operator to mark required.
- **Known-fail register.** `test-chief-e2e-known-fail.json` is the committed
  temporary list for CDT-959, with one ticket reason and expected-error `match`
  regex per case. A registered failure is non-fatal only when every failure in
  the case matches that expected-error regex and `FAIL_COUNT == 0`; the suite
  then writes its pass record. The register is approved only as a temporary
  list for CDT-959: `skills/autopilot/chief-e2e-gate.sh` halts when the shipped
  ticket is named in the register, so CDT-959 must delete every entry and pass
  with zero known-fails before it ships. Dark theme stays a known-fail
  (CDT-763-F2 past design ruling). The documented `/v1/chat` 404 exemption is
  scoped to the one URL `/v1/chat` on the `/chat` page only, like
  `/favicon.ico`, and is not a known-fail; chiefd carries no `/v1/chat` route.
- **Overview tab walk.** `walk-tabs-overview` clicks the tab buttons only
  (never navigates by URL), keeps the running run emitting `run_progress`
  journal rows through the target tree's seeder while the browser walks every
  tab and back to Overview, and asserts Overview content shows after each
  return. The seeder path and journal path reach the driver through
  `CHIEF_E2E_SEED` and `CHIEF_E2E_DB`.
- **Sidebar state and widths.** Every page asserts `aria-expanded` on the
  sidebar toggle, so the toggle exposes its state. Desktop size cases include
  1024 and 1180 in addition to 1280, 1440, and 1920; the desktop Rail
  assertions start at 1024. A reload case seeds the v2.10.60 stored Rail value
  (`chief.sidebar` = `collapsed`, read from
  `git show b71b53a6:control-plane/cmd/chiefd/web/app.js`) and checks that
  reload honors it and the toggle state.
- **Ship gate.** A new helper beside `skills/autopilot/` checks the branch
  diff (merge-base to HEAD) for `control-plane/cmd/chiefd/web/`. When
  touched, it requires a pass record written by the suite whose commit equals
  `git rev-parse HEAD` and whose tree was clean; otherwise the `ship-choice`
  gate halts (BC7, no ninth blocking condition) naming the suite. It also
  halts when the shipped ticket is named in the known-fail register, so a
  ticket with temporary known-fail entries cannot ship until it clears them.
  On pass, the suite command and result are cited in the ship council's evidence.
- **Temporary-root isolation guard.** The suite prepends fake `PATH` wrappers
  for `docker`, `systemctl`, `systemd-run`, `claude`, `grok`, `codex`, `cursor`,
  `code`, `curl`, `wget`, `bash`, and `gh`; its `git` wrapper delegates only
  operations under the temporary `DEVTEAM_MROOT` or from that directory and
  rejects everything else. The temporary `$HOME/.grok/config.toml` points the
  model at a loopback canary, while upper- and lowercase `HTTP(S)_PROXY`,
  `ALL_PROXY`, and `NO_PROXY` route other network traffic through a logging
  502 proxy. These wrappers and the canary/proxy make unexpected host or
  network access observable before the suite can touch the operator's
  `dev-team-chiefd` or real model server.

## Acceptance criteria

### CDT-960

- **AC1.** Real served pages from a temporary chiefd: the suite builds chiefd and the seed tool from the target tree (default this checkout; `--root <dir>` or `CHIEF_E2E_ROOT=<dir>` selects another checkout for the proof runs) and starts chiefd on a free temporary port with its own temporary data dir and temporary `DEVTEAM_MROOT`, never touching the operator's `dev-team-chiefd` or the real model server. Its temporary journal holds at least 100 000 events and fixture runs in every state: running, halted needing the operator (`needs_operator: true`), suspended, shipped, stopped (`operator_halt`), plus a release-watch report on `GET /v1/version`. It loads `/today`, `/runs` (List, Board, Timeline), `/chat`, and Needs you from that chiefd's served origin, never from a static snapshot or a `file://` page, and cleans up its chiefd and temporary directories on exit.
  AC1 also requires the **Temporary-root isolation guard** described under
  Design decision; its fail conditions and observed evidence are recorded under
  Validation and in `/tmp/CDT-960-renders/PROOF.md`.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-e2e.sh
- **AC2.** Hard failures on every loaded page: any browser console error or uncaught exception fails the suite; any request the page makes (fonts, CSS, JS, API) returning 4xx or 5xx fails the suite; a `Loading…` placeholder still visible 2 s after load fails the suite; and any run that `GET /v1/runs` lists but the page does not show fails the suite. The documented exemption is `/v1/chat` 404 on the `/chat` page only (like `/favicon.ico`); it is not a known-fail. Each failure names the page, the URL/status or console text, and captures a screenshot and console log under the run's temporary artifact directory.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-e2e.sh
- **AC3.** No local font fallback: the browser profile has no Inter, IBM Plex Mono, or other page font installed (blocked local fonts / clean profile), and on every loaded page `document.fonts` shows every declared `@font-face` face reaches `loaded` (none `unloaded` or `error`), so the served `/static/fonts/` faces are the ones painted.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-e2e.sh
- **AC4.** Operator journeys, each its own named test: open a run from Runs List, Board, and Needs you; close the run detail by outside click, by Esc, and by the back link, and a click inside the detail does not close it; click the run-detail tab buttons through (overview, output, stages, journal, decisions) and return to Overview after each tab with Overview content shown again while the running run emits journal events into the open detail; open Run a ticket, cancel it, and open it again; collapse and expand the sidebar, reload, and check the choice persists and the toggle's `aria-expanded` moves with it; seed the v2.10.60 stored Rail value (`chief.sidebar`) and reload; assert `aria-expanded` on the toggle on every page; switch the theme and check every page renders in dark; navigate Today -> Runs -> a run -> back with browser back and forward; and check the run-detail overlay fills the content area and its output log scrolls.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-e2e.sh
- **AC5.** Sizes: at 1024, 1180, 1280, 1440, and 1920 desktop widths and 390 phone width, every page has no horizontal scroll (`document.documentElement.scrollWidth` at or below `clientWidth`), no clipped text in the header or sidebar, and the sidebar is expanded by default on desktop with `aria-expanded=true`; phone pages paint within the 390 px frame with no horizontal cut.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-e2e.sh
- **AC6.** CI job and required-check docs: `.github/workflows/smoke.yml` gains a new ubuntu-latest job `chief-e2e` that runs the e2e suite on every push and pull request whose diff touches `control-plane/cmd/chiefd/**` (a diff-touch guard skips the suite when the path is untouched; existing triggers and jobs stay unchanged), fails on any suite failure, and on failure uploads the screenshots and console log as a CI artifact through a SHA-pinned action. `README.md` § CI names `chief-e2e` in its required-checks list so the operator can mark it required (branch-protection registration is a repo setting recorded on the ticket). No screenshot, console log, journal, or `.db` file is committed. `tools/ci-workflow-test.sh` asserts the new job's shape and the README required-checks entry.
  Verify: bash tools/ci-workflow-test.sh
- **AC7.** Ship gate: when the branch diff (merge-base to HEAD) touches `control-plane/cmd/chiefd/web/`, autopilot's `ship-choice` gate halts unless the e2e suite passed on the final commit. A helper beside `skills/autopilot/` skips when the path is untouched, accepts only a pass record written by the e2e suite whose commit equals `git rev-parse HEAD` with a clean tree, and otherwise halts through BC7 (no ninth blocking condition) naming the suite. It also halts when the shipped ticket is named in the known-fail register. On pass, the suite command and result are cited in the ship council's evidence. `skills/autopilot/test.sh` proves the skip, pass, stale-commit, dirty-tree, missing-record, and shipped-ticket-in-register cases with fixtures.
  Verify: bash skills/autopilot/test.sh
- **AC8.** [process] Regression proof: run the suite against v2.10.61 (`c6c56fe3`) through the `--root` override and show it fails on each of the six shipped regressions (font 404s, pages stuck on `Loading…`, collapsed sidebar, outside click does not close run detail, Overview tab does not return, run detail too small with no output scroll); run it against the CDT-959 fix and show it passes; record both results (commands, failing and passing cases, commit ids) in the PR or release notes. Any bug the suite finds that CDT-959 does not cover is listed for the driver and its test marked `known-fail CDT-959` until it lands. This proof is refreshed and recorded in `/tmp/CDT-960-renders/PROOF.md`.
- **AC9.** [process] Driver ruling and patch release: the driver approved DRIVER-RULING-960-SHIP-1 (scope `/v1/chat` exemption to `/chat`; live event-emitting tab walk; `aria-expanded`, widths 1024/1180, v2.10.60 Rail reload; register gate rule; dark theme stays known-fail), the run records that operator ruling and ships the ship-choice card as merge by auto when its gates pass, reruns the suite on CDT-959, updates `/tmp/CDT-960-renders/PROOF.md`, and releases as one patch with `/release`. No PNG, screenshot, console log, journal, or `.db` file is committed.

## Alternatives considered

- **Use Playwright with headless Chromium** — rejected: the sanctioned image
  has no Node and the host box needs no new install; a Node DevTools-protocol
  driver over the pinned image is the existing CDT-959 precedent and runs on
  ubuntu-latest with its preinstalled Node.
- **Build a new renderer image with Node and no Inter** — rejected: the
  operator named `chief-conformance:cdt-714`; the driver runs beside the
  image and blocks local fonts from the page side.
- **Keep the static snapshot pages as the e2e target** — rejected: the
  v2.10.61 regressions were only reproducible on the served pages against
  seeded data.
- **Put the e2e suite inside `control-plane/test.sh` LANES** — rejected: the
  suite is heavy (100 000-event journal, Chromium journeys) and belongs in its
  own CI job; the existing Chief lanes stay fast static/Go gates.
- **Mark a touched-web release as warning-only in the ship gate** — rejected:
  the operator requires a UI release to be unable to pass the gate without a
  pass on the final commit.
- **Add a ninth blocking condition** — rejected: SPEC-033 reuses BC7 for
  ship-gate halts; a missing/failed e2e pass is a confidence halt, not a new
  BC.

## MUST

- The e2e suite MUST build chiefd and the seed tool from the target tree, run
  chiefd on a temporary port and temporary data dir with a temporary
  `DEVTEAM_MROOT`, and MUST NOT touch the operator's `dev-team-chiefd` or the
  real model server.
- The temporary journal MUST hold at least 100 000 events and fixture runs in
  running, halted-needing-operator, suspended, shipped, and stopped states plus
  a release-watch report; the suite MUST load only the pages chiefd serves.
- A browser console error or uncaught exception, any 4xx/5xx request, a
  `Loading…` placeholder 2 s after load, or an API-listed run missing from the
  page MUST fail the suite.
- `document.fonts` MUST show every declared face loaded with no local page
  font installed; the sidebar MUST be expanded by default on desktop at 1024,
  1180, 1280, 1440, and 1920 px with `aria-expanded=true` on its toggle; 390 px
  phone pages MUST show no horizontal scroll or cut.
- The documented `/v1/chat` 404 exemption MUST apply only to `/v1/chat` on the
  `/chat` page; every page's sidebar toggle MUST expose `aria-expanded`; the
  tab walk MUST click tab buttons, keep the running run emitting journal
  events, and assert Overview content after each return.
- Every operator journey in AC4 MUST be its own named test, and the suite
  MUST support `--root <dir>` / `CHIEF_E2E_ROOT=<dir>` for the regression
  proof.
- The CI job MUST be ubuntu-latest, run on diffs touching
  `control-plane/cmd/chiefd/**` via a diff-touch guard, upload screenshots
  and console log on failure through a SHA-pinned action, and the required
  checks list in `README.md` § CI MUST name `chief-e2e`.
- The `ship-choice` gate MUST halt (BC7) on a `control-plane/cmd/chiefd/web/`
  diff without an e2e pass on the final HEAD commit, and MUST also halt when
  the shipped ticket is named in the known-fail register; on pass it MUST cite
  the suite in the ship council's evidence.
- This ticket MUST NOT modify `control-plane/cmd/chiefd/web/app.js`,
  `control-plane/cmd/chiefd/web/style.css`, `docs/mockups/chief-linear/ui.css`,
  or `control-plane/cmd/chiefd/web/index.html`; those belong to CDT-959.
- No PNG, screenshot, console log, journal, or `.db` file may be committed;
  the suite's screenshots and logs stay under the temp directory and the
  proof renders under `/tmp/CDT-960-renders/`.

## Test

- `bash control-plane/cmd/chiefd/web/test-chief-e2e.sh` — AC1–AC5: starts the
  temporary chiefd from the target tree on a temp port and data dir with a
  ≥100 000-event journal and every fixture state, loads the served pages in
  Chromium, asserts the hard failures, font faces, operator journeys, sizes,
  and the `--root` target selection.
- `bash tools/ci-workflow-test.sh` — AC6: the new `chief-e2e` job's shape
  (ubuntu-latest, timeout, `control-plane/cmd/chiefd/**` diff guard, artifact
  upload on failure, SHA-pinned action) and the `README.md` § CI
  required-checks entry.
- `bash skills/autopilot/test.sh` — AC7: the ship-gate helper's skip, pass,
  stale-commit, dirty-tree, missing-record, and shipped-ticket-in-register
  cases, and the evidence cite.
- `bash control-plane/cmd/chiefd/web/test-chief-e2e.sh --root <c6c56fe3-checkout>`
  and `--root <CDT-959-checkout>` — AC8: the regression proof against
  v2.10.61 and the CDT-959 fix, recorded in the PR or release notes.
- `bash tools/spec-lint.sh` — no finding for SPEC-075 or `specs/TDD.md`.

## Validation

- Baseline shipped with the six regressions: v2.10.61, commit `c6c56fe3`
  (`CHANGELOG.md` v2.10.61 and `control-plane/cmd/chiefd/web/` at that commit).
- Served-page failure precedent: CDT-959 (SPEC-078) records the 404 font paths,
  the stuck `Loading…` first paint, and the collapsed sidebar in its Overview;
  `control-plane/cmd/chiefd/web/test-chief-live-recovery.sh` shows the temp
  chiefd + container Chromium + Node CDP driver pattern.
- Seed tool present at baseline: `control-plane/cmd/chiefd/web/conformance/stream/live/seed/main.go`
  exists at `c6c56fe3` and is already used by the CDT-959 lane.
- CI workflow contract: `tools/ci-workflow-test.sh` enforces G2 with
  `chief-e2e` at the default 10 minutes and G3 with the SHA-pinned Node 22
  setup action and artifact upload. The mutation fixtures cover a missing
  setup action and a Node 20 selection.
- Known-fail contract: `test-chief-e2e-known-fail.json` is validated by the
  shell preflight and parsed by the driver. Registered failures do not prevent
  a pass record when there are zero ordinary failures; the pass record uses
  the common git dir so a gate invoked from `$MROOT` can read it. The register
  is temporary for CDT-959; the gate halts when the shipped ticket is named in
  it.
- Rendered assertion contract: `api-runs-visible` compares API run IDs with
  rendered `runIds` on List, Board, Timeline, and the applicable Today/Needs
  rows. Dark-theme checks require the computed `--app`, `--side`, and `--t1`
  tokens plus body background `rgb(17, 17, 19)` and color `rgb(236, 236, 239)`.
  Size checks include clipped header/Rail text and decoded 390 px PNG paint/cut
  assertions.
- AC8 proof record: `/tmp/CDT-960-renders/PROOF.md` records the exact c6 and
  CDT-959 commands, case statuses, failing assertion text, PNG paths, and the
  DRIVER-RULING-960-SHIP-1 resolution for `/v1/chat`, the Overview walk, the
  Rail toggle state and widths, the register gate rule, and dark theme.
- **Temporary-root isolation guard validation:** the fake `PATH` wrappers
  (`docker/systemctl/systemd-run/claude/grok/codex/cursor/code/bash/curl/wget/gh`
  plus the git allow-list), the `$HOME/.grok/config.toml` model canary, and the
  logging 502 `HTTP(S)_PROXY`/`NO_PROXY` path are checked after the journeys.
  A nonempty `GUARD_LOG`, a `^host-deny ` host-log line, or a missing
  `/proc/$CHIEFD_PID/environ` assertion for `DEVTEAM_MROOT`, `HOME`,
  `DEVTEAM_RUNNER=off`, `CP_VERSION_URL`, or `HTTP_PROXY` fails the suite.
  `git-allow`, `gh-fake`, and `bash-fake` entries are observations, not the
  fatal `^host-deny ` condition. The passing smoke run's preserved readings
  are recorded in `/tmp/CDT-960-renders/PROOF.md`.
- Required-check documentation: the only required-gate list today is
  `README.md` § CI (`macos`); branch-protection registration is a repo setting
  recorded on the ticket (SPEC-032 Open Questions).
- Scope check: at scope time the CDT-959 branch fixes only three of the six
  regressions (fonts, first paint, sidebar); the other three are not in its
  diff. DRIVER-RULING-960-SHIP-1 resolved the remaining proof questions and
  the ticket ships with the register entries for CDT-959.
- No PNG, render, journal, `.db`, or `/tmp` file is committed; proof renders
  live under `/tmp/CDT-960-renders/`.

## Open Questions

None open. DRIVER-RULING-960-SHIP-1 (operator ruling, correction_seq 610845)
resolved the driver questions:
- `/v1/chat`: keep the documented exemption scoped to the one URL `/v1/chat`
  on `/chat` page only (like `/favicon.ico`), not a known-fail, no product
  route. The test was updated accordingly and `smoke--chat` was removed from
  the register.
- Overview tab: `walk-tabs-overview` now clicks tab buttons only, keeps the
  running run emitting journal events into the open detail, returns to
  Overview after each tab, and asserts Overview content after each return.
  If it still passes on `c6c56fe3`, that is stated in PROOF.md.
- Sidebar: the toggle must expose `aria-expanded` on every page. Widths 1024
  and 1180 are added, desktop Rail assertions start at 1024, and a reload test
  uses the v2.10.60 stored `chief.sidebar` value. Any failure is registered as
  known-fail CDT-959.
- Known-fail register: approved only as a temporary list for CDT-959, and the
  gate halts when the shipped ticket is named in it. CDT-959 must delete every
  entry and pass with zero known-fails before shipping.
- Dark theme: stays known-fail CDT-959 (CDT-763-F2 design ruling).

## Version History

| Date | Change |
|------|--------|
| 2026-12-31 | CDT-959: corrected the SPEC-075 cross-references from the branch's former SPEC-074 identifier to SPEC-078 after the master merge; no behavior change. |
| 2026-12-30 | CDT-960: scoped — Chief end-to-end browser tests (served-page journeys, temp chiefd with ≥100 000-event journal and every fixture state, hard-failure assertions, no-local-font check, operator journeys, sizes, CI `chief-e2e` job with artifact upload, ship-choice gate check, and the `--root` regression proof against `c6c56fe3` and CDT-959) registered — index row (Status DRAFT); AC1–AC7 technical with Verify lines, AC8–AC9 [process]. |
| 2026-12-30 | CDT-960: applied DRIVER-RULING-960-SHIP-1 — `/v1/chat` exemption scoped to `/chat` only and removed from register; live-event tab walk with Overview assertions after each return; `aria-expanded` on every page, widths 1024/1180, v2.10.60 stored Rail reload test; gate halts when shipped ticket is named in register; dark theme stays known-fail CDT-959; AC9 records the driver ruling and patch ship. |
