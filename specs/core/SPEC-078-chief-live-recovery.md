# SPEC-078: Chief Live Recovery — Served Fonts, Live First Paint, Expanded Sidebar, and Served-Page Render Review

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-29

**Covers**: `specs/core/SPEC-078-chief-live-recovery.md` (new), `specs/core/SPEC-075-chief-e2e-tests.md`; `specs/TDD.md` (index row); `control-plane/cmd/chiefd/web/style.css`, `control-plane/cmd/chiefd/web/index.html`, `control-plane/cmd/chiefd/web/app.js`, `control-plane/cmd/chiefd/web/favicon.ico`, `control-plane/cmd/chiefd/web.go`, `control-plane/cmd/chiefd/web_test.go`, `control-plane/cmd/chiefd/web/test-chief-live-recovery.sh` (new), `control-plane/cmd/chiefd/web/test-chief-live-recovery.js` (new), `control-plane/cmd/chiefd/web/test-chief-run-detail.sh`, `control-plane/cmd/chiefd/web/test-chief-design-system.sh`, `control-plane/cmd/chiefd/web/test-shots-lib.sh`, `control-plane/cmd/chiefd/web/test-chief-live-data.sh`, `control-plane/cmd/chiefd/web/test-chief-e2e.js`, `control-plane/cmd/chiefd/web/test-chief-e2e-known-fail.json`, `control-plane/cmd/chiefd/web/test-chief-e2e-journeys.js`, `control-plane/cmd/chiefd/web/test-chief-shell.sh`, `control-plane/cmd/chiefd/web/test-chief-chat-today.sh`, `control-plane/test.sh`; snapshot sequence field and first-connect stream cursor `control-plane/chief/api.go`, `control-plane/chief/boardcache.go`, `control-plane/chief/chief.go`, `control-plane/chief/cdt959_test.go`, `control-plane/chief/stream.go` and their Go tests; `.github/workflows/smoke.yml` (`chief-e2e` upload-artifact pin), `tools/` (CI workflow test); `/tmp/CDT-959-renders/` (renders only, never committed)

---

## Overview

v2.10.61 (CDT-904, c6c56fe3) broke live Chief on the operator's box (chiefd 0.9.92).
Its render review ran against a static snapshot inside the renderer container and
never saw the served page in a real browser, so seven served-page failures shipped:

- **Fonts 404.** `web/style.css` lines 1–3 keep the mockup's relative paths
  (`../chief-ui-canvas/reference/fonts/*.woff2`); chiefd embeds and serves the
  fonts at `/static/fonts/` (`web.go` go:embed + `/static/fonts/` route), so every
  `@font-face` request 404s and the browser falls back to system fonts. The
  renderer container has Inter installed locally, hiding the failure.
- **Pages never leave "Loading…".** A live render of `/today` and `/runs` after 8 s
  still shows the in-flight placeholder, with zero counts, while two runs are live.
  The snapshot endpoints answer fast (`/v1/runs` 0.06 s; `/v1/queue`, `/v1/checks`
  under 0.01 s) and `app.js` boots `refreshBoard()`. The root cause is not confirmed
  and must be captured from the served page's browser console first; `/v1/stream`
  also replays from seq 1 (about 600 000 events), which must not block first paint.
- **Sidebar collapsed or wrong.** The operator reports the sidebar collapsed in
  their browser. Reproduce at 1280, 1440, and 1920 px with the fonts missing.
- **Run detail overlay does not close on an outside click.** It did in v2.10.60.
  The mockup layer is the visible application and its dimmed scrim (`.ov`) carries
  no close action; the legacy `#detail-scrim` click listener is hidden with its
  legacy root, so a click outside the open overlay no longer closes it. The
  Run a ticket dialog's mockup backdrop has the same gap.
- **Run detail Overview tab does not come back.** Open any tab other than Overview,
  then click Overview: the selected tab and its content do not return.
- **Run detail overlay is too small for the output.** The desktop overlay is a
  centred 900 px card capped at 760 px high with the log `overflow:visible`; the
  operator approved the full-width overlay (option B) — fill the content area
  beside the sidebar at full height, with the output log scrolling inside itself.
- **Board card click flips the mode.** In Board mode a click on a card shows the
  page switching to List behind the overlay, opening the run detail, and then
  returning to Board on close; the mode must never change. Same rule for Timeline.

Scope-time reading: no snapshot endpoint returns the stream sequence number.
`GET /v1/runs` answers `{"runs":[...]}`; `/v1/queue` `{"slots":[...]}`; `/v1/checks`
`{"checks":[...]}`; `/v1/halts` `{"halts":[...]}`; `/v1/version` its identity keys.
`GET /v1/stream` reads only the `Last-Event-ID` header (`parseLastEventID`), and a
browser `EventSource` cannot set that header on its first connect. The operator
allows a snapshot API change in chiefd only when no snapshot endpoint already gives
the sequence number — checked, and none does.

Fix forward from origin/master (v2.10.61); do not revert CDT-904's markup.

2026-12-31 addenda (operator answers): keep the feat/CDT-959 work already
committed; first merge origin/master (v2.10.64, CDT-960) into the branch; ship
only when the CDT-960 suite (`test-chief-e2e.sh`) passes on the final commit
with an empty known-fail register — every page's sidebar toggle exposes
`aria-expanded`, the Run a ticket dialog keeps its visible theme toggle
(CDT-763-F2), and the `dark-theme-every-page` known-fail entry is deleted with
none added; Today and Needs you print one short reason line (gate plus short
reason), never the raw `bc=… (terminal autopilot card) gate=… rationale=…`
sentence, which stays readable in the run detail; the `chief-e2e` job's
`actions/upload-artifact` pin in `.github/workflows/smoke.yml` is fixed to the
real v4.6.2 commit `ea165f8d65b6e75b540449e92b4886f43607fa02` and that CI job
must show green running the suite.

Spec numbering (2026-12-31): master carries SPEC-073 (CDT-958), SPEC-074
(CDT-961) and SPEC-075 (CDT-960), and the open feat/CDT-963 branch claims
SPEC-076, so the CDT-959 live-recovery spec — created as SPEC-074 on the
c6c56fe3 baseline — is renumbered to SPEC-078 when origin/master merges, with
its file, H1, index row, Version History, and cross-references renamed to
match.

2026-12-31 driver render review (DRIVER-RULING-959-REVIEW-1, operator): the
behavior fixes hold (CDT-960 e2e 31/31 on 9b39daf3), the look is REJECTED. The
ruling names seven served-page fixes on feat/CDT-959 (HEAD 7e9e5442, merging
v2.10.65): Today counts disagree (sidebar 0 / header 0 against 3-halt and
115-run tiles) and every count on every page must come from the same data and
agree with `/v1/runs`; a Today row's ticket id wraps onto two lines; the Board
columns are uneven with a wide gap between Suspended and Done; Board card
actions run inline into the reason text; the Runs header mixes a Board pill
with underlined List/Timeline links and an underlined "‹ Needs you" back link
on top-level Today and Runs; an untitled run detail header repeats the id and
the tabs are lowercase; and the run detail Overview session output is a fixed
6-row box with the overlay empty below it. All seven are accepted below
(AC14–AC16, with AC7 and AC8 tightened).

2027-01-01 driver render review (DRIVER-RULING-959-REVIEW-3, operator): the
REVIEW-2 fixes hold (collapsed rail, compact key/value column, output box
filling the overlay, single-line "Working now", phone header), and nine
served-page defects are REJECTED at 91f99342: (1) List, Board, Needs you and
run detail show "phase claim" for every run where `/v1/runs` serves plan (for
CDT-959-r5) or wrap (CDT-965, CDT-967, CDT-917) — the shown phase must come
from `/v1/runs`; (2) every page load requests `GET /v1/chat`, which chiefd
does not serve, logging a 404 on chat, needs and run-detail, and the e2e
failed-request check passed it — drop the request and fix the check; (3) the
run detail "Host" row reads "Resume: Not available" — show the run's host
(`grok`) or a dash and move the resume state into the actions; (4) an
untitled run repeats its id as the title on List, Board, Needs you and phone
Runs; (5) the Needs you detail question names actions it does not offer and
its meta line prints `tier-default · orchestrate · stint 1 · phase claim` —
name only offered actions and show host, model and phase in plain words;
(6) Timeline running-run bars draw a tiny stub at the right edge instead of
spanning start to now (or end), and the footer hint "14 lanes · one outcome
bar per run · click a lane…" must go; (7) Today "No rows today." -> "No
decisions answered today.", Board "No run in this band." -> "No suspended
runs.", the Chat state must read in sentence case matching the run's state
(Stalled), and the Chat side panel "This thread mentions" lists a probe run
the thread does not mention; (8) phone Today "Ships that landed" puts the
time mid-row instead of at the right edge; (9) Today "Working now" sits its
status icon about 4 px above the text baseline instead of centering it on the
text line. All nine are accepted below as AC17, and AC4 names the 32 views
(28 served + 4 collapsed-sidebar) and the e2e pass record path.

## Design decision

- **Fonts.** Every `@font-face` `src` in `style.css` points at `/static/fonts/<name>.woff2`
  (the go:embed path chiefd serves). The dead mockup-path rewrite in `app.js`'s
  mockup render (`replaceAll("../chief-ui-canvas/reference/fonts/", ...)`) is removed
  or made a no-op, since it cannot match a normalized CSSOM URL on the live page.
  The page icon is the embedded root `/favicon.ico` route in `web.go`; it is the
  one asset target outside `/static/`.
- **Snapshot sequence + stream cursor.** `GET /v1/runs` carries the journal sequence
  number its snapshot folded as a top-level field, and `GET /v1/stream` accepts a
  first-connect cursor (a query parameter, or a fetch-based stream that sets
  `Last-Event-ID`) so the page opens the stream at the snapshot's sequence number
  and replays only rows above it. The stream must not gate the first paint: the
  snapshot read paints the page; the stream applies deltas after.
- **Sidebar.** Expanded by default at 1280 px and wider; only the user's click
  collapses it; the choice persists in `localStorage` (`chief.sidebar`).
- **Overlay and dialog dismissal.** On the served page the visible mockup overlay's
  dimmed scrim and the visible Run a ticket backdrop close on a plain outside click
  (the legacy scrim handlers are hidden under the mockup layer, so the mockup `ov`
  nodes must drive the same close path as Close); Esc closes the dialog first and
  the overlay second; a click inside the panel or dialog is not a close gesture.
  The run detail overlay opened from a Needs you card obeys the same three rules
  and returns to `/needs` with the selected halt kept.
- **Tabs.** Every run detail tab — Overview, Output, Stages, Activity, Decisions,
  in sentence case — switches in place both ways: the selected tab and its
  content repaint, Overview returns after any other tab, and a tab switch writes
  no URL or history entry.
- **Overlay geometry.** The desktop overlay fills the content area beside the
  expanded 224 px sidebar at full height at 1280, 1440, and 1920 px (no centred
  900 px cap, no 760 px height cap); the output log uses that width and available
  height and scrolls inside itself, and the Overview tab's session output box
  likewise fills the remaining overlay height and scrolls inside (no fixed
  6-row box with the overlay empty below it). The AC8 full-width geometry
  governs where the run-detail mockup's `.card2` rule still carries the old
  900 px centred shape.
- **Counts.** Every count printed on Today and Runs — the sidebar Needs you and
  Runs badges, the Today header's "Open the halts" count, the Today tiles, and
  the rows/cards each count heads — derives from the same served data and agrees
  with `GET /v1/runs`; no surface paints 0 while another paints a nonzero count.
  The CDT-960 e2e lane adds a case comparing Today's and Runs' counts with
  `/v1/runs`.
- **Row and Board layout.** A run id on Today never wraps: the id column sizes
  to the longest id or the id is ellipsized. The Board's four columns (Needs
  you, Running, Suspended, Done) are equal-width columns with equal gutters. A
  Board card's actions sit on their own row below the reason text, never inline
  in its sentence, with the same buttons the List and the phone list draw for
  that run.
- **Header and detail chrome.** The Runs header carries one segmented control
  for List/Board/Timeline (no underlined tab links), the header carries no
  underlined links on any page, and top-level Today and Runs carry no "‹ Needs
  you" back link. An untitled run's detail header prints its id once, never
  "CDT-959HALT — CDT-959HALT".
- **Phase, host, title, and Needs you copy.** The phase shown on every surface
  — List, Board, Needs you, run detail, and phone Runs — is the phase
  `GET /v1/runs` serves for that run (`plan`, `wrap`, and so on), never a
  hard-coded "claim". The run detail's "Host" fact row shows the run's host
  (`grok`) or "—" when there is none, and the resume state lives in the
  actions, not a fact row. A run with no title prints its id once and omits the
  title line, on List, Board, Needs you and phone Runs. The Needs you detail's
  question names only the actions it offers, and its meta line reads host,
  model and phase in plain words (no `tier-default · orchestrate · stint 1 ·
  phase claim`). The CDT-960 e2e lane compares every displayed phase with
  `/v1/runs` and covers each of these rules.
- **Served endpoints only.** The page requests only endpoints chiefd serves:
  the `GET /v1/chat` call that 404s on chat, needs and run-detail is removed,
  and the e2e failed-request check records and fails every failed response
  (404 included) rather than passing it.
- **Timeline bars, copy, and alignment.** A running run's Timeline bar spans
  from its start to now (or its end) — no tiny stub at the right edge — and the
  Timeline footer hint "14 lanes · one outcome bar per run · click a lane…" is
  removed. Today's empty state reads "No decisions answered today.", the
  Board band empty state "No suspended runs.", the Chat state matches the
  run's state in sentence case (Stalled), and the Chat side panel "This thread
  mentions" lists only runs the thread actually mentions. Phone Today "Ships
  that landed" puts the time at the row's right edge, as desktop does, and
  Today "Working now" centers its status icon on the text line like the Needs
  an answer rows.
- **CDT-959 render allowance.** The non-visual baseline exception is named and scoped to baselines `0a612c64521566a57812fa285e9b1cbaff1ed26a` and `3ed34e6dbcf0644d6f8b284cb94be6dac195d6b9` (their painted files are byte-identical), painted commits whose subjects name CDT-959, and exactly `app.js`, `index.html`, and `style.css`. Identical after/before PNGs pass only for the recorded frames `runs-timeline`, `runs-timeline-1280`, `chat`, `chat-1280`, `phone-chat`, `phone-detail`, `needs-empty`, `needs-halt`, `runs-list`, `runs-board`, `run-overlay`, `today`, and `phone`; every other identical frame fails. Different bytes still pass the ordinary distinct-paint assertion.
- **Mockup pixel fixture waiver.** `mockup_stage` re-injects the superseded 900 px centred `.card2` CSS only for the `run-detail-overlay` pixel-gate fixture so the approved mockup PNG remains comparable. This is an explicit AC8 waiver: the served page and geometry lane use the approved full-width overlay, and `docs/mockups/` stays unchanged.
- **Mode preservation.** Opening the run detail from a Board or Timeline card keeps
  that mode painted behind the dimmed scrim and keeps `runsMode`/`data-runs-mode`
  unchanged; Close and Esc return to the same mode and reading position, and the
  mode never flips to List.
- **Tests.** A new served-page lane starts a temporary chiefd built from this tree
  (a copy of real data; at least 100 000 journal events) and proves the font URLs,
  live first paint, stream cursor, sidebar, served-bytes guard, overlay/dialog
  dismissal, all five tabs both ways, the measured overlay/output geometry, and
  Board/Timeline card clicks; `test-chief-run-detail.sh`'s old 900 px centred
  geometry assertion is updated to the AC8 full-width shape.
- **Renders.** The approved `chief-conformance:cdt-714` container, with local Inter
  blocked (a test stylesheet or the page's own font-loading check; no new image),
  rendering the served pages — never the static snapshot pages.
- **Master integration.** origin/master merges into feat/CDT-959 first, keeping
  every existing branch commit and both sides' changes: v2.10.64 (CDT-960) and
  v2.10.65 (CDT-963) earlier, and at the REVIEW-3 round v2.10.68 (3ed34e6d,
  CDT-965) — the conflicts in `control-plane/chief/api.go` and `specs/TDD.md`
  resolve to the union, keeping the CDT-959 snapshot-seq addition beside
  master's superseded-attempt status mapping (`ErrSupersededAttempt` in
  `statusOf`) and every master row beside the CDT-959 row; the CDT-959
  live-recovery spec is renumbered to SPEC-078 after master's SPEC-077
  (CDT-965) so no SPEC id repeats.
- **CDT-960 gate.** `test-chief-e2e.sh` gates the ship: it passes on the final
  commit with `test-chief-e2e-known-fail.json` empty. The visible Run a ticket
  dialog carries the theme toggle (CDT-763-F2) labelled "Switch to the dark
  theme" / "Switch to the light theme" that paints the dark token set and
  computed paint on every served page; every page's sidebar toggle exposes
  `aria-expanded`; the theme choice persists like the sidebar choice does.
- **Short reason text.** Today and Needs you print one short line per reason —
  the gate plus a short, word-bounded reason — never the raw halt detail
  sentence (`bc=… (terminal autopilot card) gate=… rationale=…`) and never the
  raw halt reason token; the full rationale stays readable in the run detail's
  "Why it stopped" block.
- **CI pin.** The `chief-e2e` job's `actions/upload-artifact` step pins the real
  v4.6.2 commit `ea165f8d65b6e75b540449e92b4886f43607fa02` (the pinned SHA in
  v2.10.64 does not exist on GitHub), the job runs the suite, and this release's
  CI shows that job green.

## Acceptance criteria

### CDT-959

- **AC1.** Served font URLs resolve: every `@font-face` `src` in the served `/static/style.css` points to the served font path (`/static/fonts/<name>.woff2`), every `url()` in the served stylesheet resolves under `/static/`, and fetching every `url()` found in the served `/static/style.css` from a running test chiefd built from this tree returns HTTP 200, with each font response carrying `font/woff2` and woff2 bytes.
  Verify: bash control-plane/test.sh
- **AC2.** Live first paint from snapshots, not a seq-0 replay: on a test chiefd serving a copy of real data whose journal holds at least 100 000 events, loading `/today`, `/runs` (List, Board, Timeline), `/chat`, and `/needs` in a real browser paints each page's real journal rows (no `Loading…`, no zeroed counts) within 2 s of load, with no uncaught script error in the browser console at boot; the first paint comes from the snapshot endpoints and does not wait on the stream; the snapshot read carries the journal sequence number it folded as a top-level field (no snapshot endpoint returns one today, so the allowed snapshot API change adds it), and the page opens `/v1/stream` at that sequence number rather than 0 — the stream accepts a first-connect cursor (query parameter or fetch-based stream carrying `Last-Event-ID`) — so the stream replays only rows above that cursor. A test proves the snapshot sequence field, the cursor the page sends, the bounded replay on the ≥100 000-event journal, and the 2 s paint on every page; the implementer captures the served page's console on the real bug first and names the boot error in the fix.
  Verify: bash control-plane/test.sh
- **AC3.** Sidebar expanded by default at desktop widths: at 1280, 1440, and 1920 px on the served page with a clean browser profile the desktop sidebar is expanded (224 px wide, with the workspace row, nav labels, section heading, and foot visible, toggle `aria-expanded="true"`), matching the mockup; collapse happens only when the user clicks the toggle (60 px rail, labels and section hidden, `aria-expanded="false"`), that choice persists across a reload, and a second click restores the expanded sidebar and persists that.
  Verify: bash control-plane/test.sh
- **AC4.** [process] Served-page render-review gate: the 32 views of the live chiefd pages (a test chiefd on a temp port serving a copy of real data; no static snapshot pages for this ticket) — the 28 served views plus the 4 collapsed-sidebar views (today and runs-board, light and dark, 1440) — are taken in the approved `chief-conformance:cdt-714` container with local Inter blocked so the served `/static/fonts` faces are the ones painted (a test stylesheet blocking local font resolution or the page's own `document.fonts` font-loading check; no new image), light and dark, at 1440 and 390, saved under `/tmp/CDT-959-renders/`; `bash control-plane/cmd/chiefd/web/test-chief-e2e.sh` runs on the final commit with 0 fail and an empty known-fail register, and the run halts with the 32 PNG paths plus the e2e pass record (`<git-common-dir>/chief-e2e-pass.json`, i.e. `/home/devteam/vibes/claude-dev-team/.git/chief-e2e-pass.json`) for driver review before ship; no ship or release happens before driver approval, the change ships as one patch with `/release`, the release's CI shows the `chief-e2e` job green with the suite actually run, and no PNG or render artefact is committed.
- **AC5.** No mockup-host paths on the served page: the served bytes of `/static/style.css`, `/static/app.js`, `/static/halt-question.js`, and the served HTML at `/`, `/needs`, `/runs`, `/chat`, and `/today` contain no occurrence of `chief-ui-canvas/` or `docs/mockups/` anywhere, comment text included; the stylesheet `url()` targets and all asset `href`/`src` targets (stylesheet, script, image, font) resolve under `/static/`, except the page icon's root `/favicon.ico` route, and page anchors resolve to the page's own routes (`/`, `/needs`, `/runs`, `/chat`, `/today`, with query strings); a guard test scans the served assets from a running test chiefd and fails on any occurrence or invalid target.
  Verify: bash control-plane/test.sh
- **AC6.** Overlay and dialog dismissal: on the served page a plain click outside the open run detail overlay (on the dimmed scrim/backdrop) closes it, Esc closes it, and a click inside the overlay does not close it; the Run a ticket dialog closes on a plain click on its backdrop and on Esc, and a click inside the dialog does not close it; the run detail overlay opened from a Needs you card (the card's run link / Open run) obeys the same three rules and returns to `/needs` with the selected halt kept. A DOM test drives outside click, Escape, and inside click on the run detail overlay, the Run a ticket dialog, and the overlay opened from a Needs you card, and asserts the open/closed state and the return view for each.
  Verify: bash control-plane/test.sh
- **AC7.** Every run detail tab switches both ways and reads in sentence case: the five run detail tab labels are "Overview", "Output", "Stages", "Activity", and "Decisions" (sentence case, no lowercase labels), clicking any of them selects that tab (exactly one tab marked selected/on) and shows its content; after opening any tab other than Overview, a click on Overview returns to Overview — the Overview tab is selected again and its content (the run's facts and the Overview's premise and session output) is painted; a tab switch writes no URL or history entry. A DOM test opens each tab, returns to Overview after each, asserts the sentence-case labels, the selected tab and the Overview content, and asserts the URL and history depth are unchanged.
  Verify: bash control-plane/test.sh
- **AC8.** Run detail overlay fills the content area beside the sidebar at full height (option B): at 1280, 1440, and 1920 px on the served page with the expanded 224 px sidebar, the open desktop run detail overlay's box starts at the sidebar's right edge, ends at the viewport's right edge, and spans the viewport's full height (top 0 to bottom; no 900 px centred cap and no 760 px height cap); the output log pane fills the overlay's width and available height and scrolls inside itself (`overflow-y: auto`, bounded clientHeight, inner scroll when the transcript overflows) without being clipped by the overlay, and on the Overview tab the session output box likewise fills the remaining overlay height and scrolls inside itself (no fixed 6-row box with the overlay empty below it); a measured DOM test asserts the overlay, output-pane, and Overview session-output boxes and their inner scroll at all three widths. The run-detail mockup's `.card2` rule carries the old 900 px centred shape — the approved full-width geometry in this AC governs, and the old geometry assertion in `test-chief-run-detail.sh` is updated to it.
  Verify: bash control-plane/test.sh
- **AC9.** Board and Timeline card clicks never change the mode: on the served page, a plain click on a Board card or a Timeline lane opens the run detail overlay over that mode — the page behind the dimmed scrim stays that mode (Board columns or Timeline lanes painted, the mode tab marked, `runsMode` and `body[data-runs-mode]` unchanged while the overlay is open), and closing the overlay (Close or Esc) returns to the same Board or Timeline mode with its reading position, with the mode never flipping to List before, during, or after the detail. A DOM test covers Board and Timeline: click a card, assert the overlay is open and the mode is unchanged, close, and assert the same mode is still painted.
  Verify: bash control-plane/test.sh
- **AC10.** Master integration keeps both sides: the final commit carries origin/master v2.10.64 (4727bce1, CDT-960), v2.10.65 (0a612c64, CDT-963), v2.10.66, v2.10.67 and v2.10.68 (3ed34e6d, CDT-965) in its history — the served-page suite `test-chief-e2e.sh`, `test-chief-e2e.js`, `test-chief-e2e-journeys.js`, and `test-chief-e2e-known-fail.json` present — and keeps every commit already on feat/CDT-959 with the AC1–AC9 content intact; the conflicts resolve to the union — `control-plane/chief/api.go` keeps the CDT-959 snapshot-seq addition (`"seq"` on `/v1/runs`) beside master's superseded-attempt status mapping (`ErrSupersededAttempt` in `statusOf`), `control-plane/cmd/chiefd/web/test-chief-live-data.sh` admits both the CDT-960 paths (`README.md`, `skills/autopilot/`, `tools/ci-workflow-test.sh`) and the CDT-959 paths, and `specs/TDD.md` carries distinct rows for SPEC-073 (CDT-958), SPEC-074 (CDT-961), SPEC-075 (CDT-960), SPEC-076 (CDT-963), SPEC-077 (CDT-965) and SPEC-078 (CDT-959), with the spec file, H1, index row, Version History, and in-spec references renamed to match; `control-plane/test.sh` exits 0 on the merged tree and `spec-lint` is clean.
  Verify: bash control-plane/test.sh
- **AC11.** CDT-960 e2e gate green with an empty known-fail register: `bash control-plane/cmd/chiefd/web/test-chief-e2e.sh` exits 0 on the final commit, the driver reports zero known-fail results, and `control-plane/cmd/chiefd/web/test-chief-e2e-known-fail.json` is an empty JSON array (`[]`) — the CDT-959 `dark-theme-every-page` entry deleted, no entry added; the served `sidebar-toggle` exposes `aria-expanded="true"` when expanded and `"false"` when collapsed and after reload on every page (`/today`, `/runs?view=list`, `/runs?view=board`, `/runs?view=timeline`, `/chat`, `/needs`); the visible Run a ticket dialog carries a theme toggle whose accessible text reads "Switch to the dark theme" (and "Switch to the light theme" once dark) that, once clicked, paints the dark token set and computed paint (`--app #111113`, `--side #0c0c0e`, `--t1 #ececef`, background `rgb(17, 17, 19)`, color `rgb(236, 236, 239)`) on every served page (`/today`, `/runs?view=list`, `/runs?view=board`, `/runs?view=timeline`, `/chat`, `/needs`, `/runs/<run_id>`) and persists the choice; the smoke, dismissal, tab-walk, sidebar, back/forward, output-scroll, and size cases pass.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-e2e.sh
- **AC12.** Today and Needs you print one short reason line: on the served page carrying a workflow halt whose record holds the terminal-autopilot-card gate sentence, each Today row and each Needs you row (desktop inbox row and 390 px phone card) prints one short line built from the state reading and the gate plus a short, word-bounded reason — the line holds no raw `bc=`, `gate=`, or `rationale=` text and no raw halt reason token, and at 390 px it stays one line (wrapped to the page's short-reason bound, not the raw sentence); the full rationale remains readable in the run detail's "Why it stopped" block. A DOM test asserts the Today and Needs you reason lines carry no `bc=`, `gate=`, or `rationale=` text and stay one line at 390 px, and that the run detail still prints the whole rationale.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-live-recovery.sh
- **AC13.** CI `chief-e2e` upload-artifact pin: in `.github/workflows/smoke.yml` the `chief-e2e` job's `actions/upload-artifact` step pins `ea165f8d65b6e75b540449e92b4886f43607fa02` (`# v4.6.2`) and the nonexistent v2.10.64 SHA appears nowhere; the job keeps its diff guard, its `test-chief-e2e.sh` run, and its failure-gated upload; the CI workflow test asserts the exact v4.6.2 upload-artifact pin in the `chief-e2e` job and stays green.
  Verify: bash tools/ci-workflow-test.sh
- **AC14.** Every count on Today and Runs comes from the same data and agrees with `/v1/runs`: on the served page, Today's sidebar Needs you and Runs counts, the Today header's "Open the halts" count, the Today tiles (open halts and runs), and the rows each surface heads — and the same counts on Runs (sidebar, header, and rows/cards) — are computed from the same served set and agree with `GET /v1/runs` for the same moment; no surface shows 0 while another shows a nonzero count. A CDT-960 e2e case compares Today's and Runs' sidebar, header, and tile counts with `/v1/runs` and fails on any disagreement.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-e2e.sh
- **AC15.** Today ids and Board layout: a Today row's ticket id never wraps onto two lines — the id column sizes to the longest id or the id is truncated with an ellipsis, and the id stays on one line at 1440 and 390 px; the Board's four columns (Needs you, Running, Suspended, Done) are four equal-width columns with equal gutters, with no wide empty gap between any two columns; a Board card's actions sit on their own row below the reason text — never inline at the end of the reason sentence — with the same buttons the List and the phone list draw for that run. A DOM test asserts one-line Today ids, equal Board column widths and equal gutters, and the separate actions row carrying the shared run buttons.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-live-recovery.sh
- **AC16.** Header and run detail chrome: the Runs header carries one segmented control for List/Board/Timeline (all three in one segmented group, no underlined tab links), the header carries no underlined links on any page, and top-level Today and Runs carry no "‹ Needs you" back link; an untitled run's detail header prints its run id once (never "CDT-959HALT — CDT-959HALT"); the run detail tab labels read in sentence case ("Overview", "Output", "Stages", "Activity", "Decisions"). A DOM test asserts one segmented control with no underlined header links, no back link on Today and Runs, a single id in an untitled run detail header, and sentence-case tab labels.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-live-recovery.sh
- **AC17.** REVIEW-3 served-page fixes: (1) every shown phase — List, Board, Needs you, run detail, and phone Runs — is the phase `GET /v1/runs` serves for that run (e.g. plan for CDT-959-r5, wrap for CDT-965, CDT-967 and CDT-917), never a hard-coded "claim", and a new e2e case compares each row's shown phase with `/v1/runs` and fails on any mismatch; (2) the page requests only endpoints chiefd serves — `/chat`, `/needs` and the run detail load with zero failed requests, the `GET /v1/chat` request is gone, and the e2e failed-request check is tightened to record and fail on every failed response including a 404 (the check that passed the `/v1/chat` 404 is fixed so it would catch it); (3) the run detail "Host" fact row shows the run's host (`grok`) or "—" when absent, with the resume state shown in the actions, never in a fact row; (4) a run with no title prints its id once and leaves the title line out on List, Board, Needs you and phone Runs; (5) the Needs you detail question names only the actions it offers, and its meta line reads host, model and phase in plain words (no `tier-default · orchestrate · stint 1 · phase claim`); (6) a running run's Timeline bar spans from the run's start to now (or its end), never a tiny stub at the right edge, and the Timeline footer hint "14 lanes · one outcome bar per run · click a lane…" is removed; (7) Today's empty state reads "No decisions answered today.", the Board band reads "No suspended runs.", the Chat state matches the run's state in sentence case (Stalled), and the Chat side panel "This thread mentions" lists only runs the thread mentions (no probe run); (8) phone Today "Ships that landed" puts the time at the row's right edge, as desktop does; (9) Today "Working now" centers its status icon on the text line, as the Needs an answer rows do. The CDT-960 e2e lane carries a case for each item and passes on the final commit with an empty known-fail register.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-e2e.sh

## Alternatives considered

- **Revert CDT-904's markup** — rejected: the operator's ruling is fix forward; the mockup markup is the approved source of truth.
- **Keep the mockup font paths and add a redirect in chiefd** — rejected: the embed and route already serve `/static/fonts/`; fixing the stylesheet removes the dead path rather than hiding it.
- **Point the renderer at a copy of the static snapshot again** — rejected: the CDT-904 static-snapshot renders missed all three live failures; this ticket's review runs on the served page.
- **Add a snapshot sequence field only when absent** — confirmed absent across `/v1/runs`, `/v1/queue`, `/v1/checks`, `/v1/halts`, `/v1/version`; the field and a first-connect cursor path are the minimal API change.
- **Build a new renderer image without Inter installed** — rejected: the operator named `chief-conformance:cdt-714` and permits blocking local fonts in a test stylesheet or the page's font-loading check.
- **Keep the 900 px centred `.card2` sheet** — rejected: the operator approved the full-width option-B overlay so the output is readable; the sheet and its 760 px cap stay too small.
- **Let the Board/Timeline card click land on List and restore Board on close** — rejected: the mode must not change while the overlay is open; the background stays the mode the click came from.
- **Re-open `/v1/stream` at a cursor only after a manual refresh, or keep the seq-0 replay** — rejected: the ≥100 000-event replay blocks the board; the snapshot sequence cursor is the minimal fix.
- **Keep the branch spec under SPEC-074** — rejected: master's SPEC-074 is CDT-961's output-timestamp spec and the spec-lint index row resolves one title per id; the branch spec renumbers to SPEC-078 on merge, the same rule CDT-961 followed when it renumbered from SPEC-073.
- **Keep the `dark-theme-every-page` known-fail entry, or hide the theme toggle off-dialog** — rejected: the operator addendum requires an empty register and the CDT-763-F2 theme toggle stays visible in the Run a ticket dialog; the hidden `#rt-theme` hook alone cannot be clicked.
- **Put the short-reason bound only on Today and leave Needs you raw** — rejected: the 390 px render of both pages wraps the raw `bc=… gate=… rationale=…` sentence; one short-reason line governs both, with the full rationale in run detail.
- **Keep the dead upload-artifact SHA or bump the action version** — rejected: the pin is the real v4.6.2 commit `ea165f8d65b6e75b540449e92b4886f43607fa02`; the job must run the suite, not skip it.
- **Serve a `/v1/chat` endpoint instead of dropping the request** — rejected: chiefd has no chat route and the ruling is that the page must not request an endpoint chiefd does not serve.
- **Keep a client-side phase heuristic or the literal "claim"** — rejected: `/v1/runs` already serves each run's phase; every surface shows that value.

## MUST

- Every `@font-face` `src` in `control-plane/cmd/chiefd/web/style.css` MUST point to `/static/fonts/`, and every `url()` in the served stylesheet MUST return 200 from chiefd with woff2 bytes.
- The served page MUST paint real journal rows on Today, Runs (List, Board, Timeline), Chat, and Needs you within 2 s of load on a ≥100 000-event journal, with no uncaught boot script error.
- The snapshot response MUST carry the journal sequence number it folded, and the page MUST open the stream from that cursor, never from seq 0; the stream MUST replay only rows above the cursor and MUST NOT gate the first paint.
- The desktop sidebar MUST be expanded by default at 1280 px and wider, MUST collapse only on the toggle click, and the choice MUST persist across reloads.
- The run detail overlay MUST close on a plain outside click and on Esc and MUST NOT close on a click inside it; the Run a ticket dialog MUST close on a backdrop click and on Esc and MUST NOT close on an inside click; the overlay opened from a Needs you card MUST follow the same rules and MUST return to Needs you with the selected halt kept.
- Every run detail tab, Overview included, MUST switch both ways; a click on Overview after any other tab MUST restore the Overview tab and its content, and a tab switch MUST write no URL and no history entry.
- At 1280, 1440, and 1920 px with the expanded 224 px sidebar the desktop run detail overlay MUST fill the content area beside the sidebar at full height, and the output log MUST use that width and available height and MUST scroll inside itself.
- A click on a Board or Timeline card MUST open the run detail over that mode without changing the mode, and closing the overlay MUST leave the Board or Timeline where it was.
- The served assets MUST contain no `chief-ui-canvas/` or `docs/mockups/` occurrence anywhere, comment text included; stylesheet `url()` targets and all asset `href`/`src` targets (stylesheet, script, image, font) MUST resolve under `/static/`, except the page icon's root `/favicon.ico` route, while page anchors MUST resolve to the page's own routes (`/`, `/needs`, `/runs`, `/chat`, `/today`, with query strings).
- Render review MUST render the served pages (test chiefd with real data) in `chief-conformance:cdt-714` with local Inter blocked, light and dark at 1440 and 390, into `/tmp/CDT-959-renders/`; no static snapshot pages and no committed PNG.
- The run MUST halt with the PNG paths for driver review before ship, MUST NOT ship before driver approval, and MUST ship as one patch with `/release`.
- The final tree MUST carry origin/master v2.10.64 (CDT-960) and MUST keep every feat/CDT-959 commit; the merge conflicts in `control-plane/cmd/chiefd/web/test-chief-live-data.sh` and `specs/TDD.md` MUST resolve to the union, with the CDT-959 spec renumbered to the next free SPEC id (SPEC-078) so no SPEC id repeats.
- `control-plane/cmd/chiefd/web/test-chief-e2e-known-fail.json` MUST be an empty array on the final commit (the CDT-959 `dark-theme-every-page` entry deleted, none added), and `test-chief-e2e.sh` MUST pass on the final commit.
- Every served page's sidebar toggle MUST expose `aria-expanded` ("true" expanded, "false" collapsed and after reload), and the visible Run a ticket dialog MUST carry a theme toggle ("Switch to the dark theme" / "Switch to the light theme") that paints the dark tokens and computed paint on every served page and persists the choice.
- Today and Needs you MUST print one short reason line per row (gate plus a short reason) and MUST NOT show raw `bc=`, `gate=`, or `rationale=` text or the raw halt reason token; the full rationale MUST remain readable in the run detail's "Why it stopped" block.
- The `chief-e2e` job's `actions/upload-artifact` step MUST pin `ea165f8d65b6e75b540449e92b4886f43607fa02` (v4.6.2), and the release's CI `chief-e2e` job MUST run the suite and show green.
- Every count on Today and Runs MUST derive from the same served data and MUST agree with `/v1/runs`; the e2e lane MUST compare Today's and Runs' sidebar, header, and tile counts with `/v1/runs`.
- A Today row's ticket id MUST NOT wrap onto two lines; the Board's four columns MUST be equal width with equal gutters; a Board card's actions MUST sit on their own row with the same buttons as the List and phone list.
- The Runs header MUST carry one segmented control for List/Board/Timeline with no underlined header links and no "‹ Needs you" back link on Today or Runs; an untitled run detail header MUST print its id once and the run detail tabs MUST read in sentence case.
- Every surface MUST show the phase `GET /v1/runs` serves for that run, NEVER a hard-coded value; the run detail "Host" row MUST show the run's host (`grok`) or "—", with the resume state in the actions; an untitled run MUST print its id once and MUST omit the title line on List, Board, Needs you and phone Runs; the Needs you question MUST name only the actions it offers and its meta line MUST read host, model and phase in plain words.
- The page MUST NOT request an endpoint chiefd does not serve (the `GET /v1/chat` request is removed), and the e2e failed-request check MUST catch any failed response including a 404.
- A running run's Timeline bar MUST span from its start to now (or its end), with no right-edge stub and no footer hint; Today's empty state MUST read "No decisions answered today.", the Board band MUST read "No suspended runs.", the Chat state MUST match the run's state in sentence case (Stalled), and the Chat "This thread mentions" MUST list only runs the thread mentions; phone Today's time MUST sit at the row's right edge, and Today "Working now" MUST center its status icon on the text line.
- On the Overview tab the session output box MUST fill the remaining overlay height and MUST scroll inside itself.

## Test

- `bash control-plane/cmd/chiefd/web/test-chief-live-recovery.sh` (with `test-chief-live-recovery.js`) — AC1, AC2, AC3, AC5, AC6, AC7, AC8, AC9, AC12: served stylesheet `url()` fetches, live page paint within 2 s, snapshot sequence plus stream cursor and bounded replay on a ≥100 000-event journal, sidebar expanded/collapse/persist at 1280/1440/1920, the served-bytes guard, DOM dismissal gestures (outside click, Esc, inside click) on the run detail overlay, the Run a ticket dialog, and the overlay opened from a Needs you card, the five run detail tabs both ways including Overview returning, measured overlay/output geometry and inner log scroll at 1280/1440/1920, Board/Timeline card clicks keeping the mode, and the one-line reason text on Today and Needs you (no raw `bc=`/`gate=`/`rationale=` on the cards, one line at 390 px, whole rationale in the run detail).
- `bash control-plane/cmd/chiefd/web/test-chief-run-detail.sh` — the overlay's existing lane, with its geometry assertion updated from the old 900 px centred sheet to AC8's full-width overlay and inner-scrolling output log.
- `bash control-plane/cmd/chiefd/web/test-chief-e2e.sh` — AC11, AC14 and AC17: the CDT-960 served-page suite on the merged tree with `test-chief-e2e-known-fail.json` empty — smoke, dismissal, tab walk, sidebar default/collapse/reload/`aria-expanded` on every page, stored rail, the Run a ticket theme toggle and dark paint on every page, back/forward, output scroll, size cases, the Today/Runs count-vs-`/v1/runs` comparison, and the REVIEW-3 cases: shown phase vs `/v1/runs` on every row, failed-request check catching a 404, Host row and resume in actions, single untitled id, Needs you question/meta, Timeline running bars and no hint, the empty-state/Chat copy and thread mentions, phone time at the right edge, and the Working now icon baseline; it writes the pass record at `<git-common-dir>/chief-e2e-pass.json`.
- `bash control-plane/cmd/chiefd/web/test-chief-live-recovery.sh` (with `test-chief-live-recovery.js`) — AC15 and AC16: one-line Today ids, equal Board column widths and gutters, Board card actions on their own row with the shared run buttons, one segmented List/Board/Timeline control with no underlined header links, no "‹ Needs you" back link on Today or Runs, a single id in an untitled run detail header, sentence-case run detail tab labels, and the Overview session-output box geometry and inner scroll.
- `bash control-plane/test.sh` — the Go suite and every Chief lane remain green on the merged tree, including the new lane, the snapshot/stream API tests, and `test-chief-live-data.sh`'s changed-path scope (AC10).
- `bash tools/ci-workflow-test.sh` — AC13: the `chief-e2e` upload-artifact pin is the v4.6.2 commit `ea165f8d65b6e75b540449e92b4886f43607fa02`, the job runs the suite, and the action pins stay a full 40-hex SHA.

## Validation

- Baseline at c6c56fe3 (v2.10.61): `style.css` lines 1–3 carry `../chief-ui-canvas/reference/fonts/`; `/static/fonts/*.woff2` is the served path.
- Snapshot endpoints read: no top-level sequence field in `/v1/runs`, `/v1/queue`, `/v1/checks`, `/v1/halts`, or `/v1/version`; `/v1/stream` parses `Last-Event-ID` only.
- Live failure shape: `/today` and `/runs` render "Loading…" after 8 s with zero counts while two runs are live; `/v1/runs` 0.06 s, `/v1/queue` and `/v1/checks` under 0.01 s.
- Served bytes: `index.html` has six comments and `app.js` two comments naming `docs/mockups/` or `chief-ui-canvas/`; the guard requires them reworded (no markup change).
- Overlay dismissal at baseline: the mockup layer's `.ov` scrim carries no close action and the legacy `#detail-scrim` / `#run-ticket-backdrop` click handlers sit under hidden legacy roots, so an outside click no longer closes either overlay.
- Overlay geometry at baseline: `style.css` desktop `.card2` is `position:fixed;left:50%;top:72px;width:900px;max-height:760px;overflow:hidden` and `.card2 .log` is `max-height:none;overflow:visible`; `test-chief-run-detail.sh` asserts the "approved centred sheet" (900 px, centred, 72 px from the top). AC8's full-width geometry supersedes it.
- Render-gate rework validation: the shared delta helper feeds both unchanged and non-visual callers. The CDT-959 allowance requires the recorded baseline, CDT-959 painted commit subjects, and the exact three-file pathset; `baseline_frame_row` receives the frame name and fails an identical unlisted frame. The self-test proves one named identical frame passes while an unexplained identical frame fails.
- Mockup-pixel waiver validation: the `mockup_stage` CSS override is retained only as the explicit AC8 fixture waiver recorded under Design decision; it does not alter the served page or `docs/mockups/`.
- Mode paint at baseline: `fillDetail` mounts the `run-detail-overlay` template, which mounts `runs-list` behind the scrim, so a Board or Timeline card click paints List behind the overlay until close.
- Tab strip at baseline: the mockup overlay has one content card whose log is re-fed per tab; opening another tab and returning to Overview must restore the Overview tab and its content.
- Renders and PNGs live only under `/tmp/CDT-959-renders/`; no PNG is committed.
- Master merge (2026-12-31): origin/master at v2.10.64 (4727bce1, CDT-960) adds `test-chief-e2e.sh`, `test-chief-e2e.js`, `test-chief-e2e-journeys.js`, and `test-chief-e2e-known-fail.json`, and widens `test-chief-live-data.sh`'s changed-path scope with `README.md`, `skills/autopilot/*`, and `tools/ci-workflow-test.sh`; both files conflict with feat/CDT-959 and resolve to the union.
- Known-fail register: `test-chief-e2e-known-fail.json` on master holds one entry — `case: dark-theme-every-page`, `ticket: CDT-959`, `match: "dark theme switch is missing"` — because the served Run a ticket dialog has no visible theme switch; AC11 deletes that entry and adds none.
- Theme toggle: `index.html`'s only theme control is `#rt-theme` (`hidden aria-hidden="true" tabindex="-1"`, labelled "Switch to the dark theme"), so the visible dialog carries no clickable toggle today; `rtToggleTheme` exists in `app.js` and the dialog must surface it visibly (CDT-763-F2).
- Sidebar `aria-expanded`: `index.html`'s `#sidebar-toggle` starts `aria-expanded="true"` and `applyRail` writes it for `#sidebar-toggle` and `[data-mockup-action="rail-toggle"]`; AC11 needs it on every page's toggle.
- CI pin: `.github/workflows/smoke.yml` chief-e2e carried a nonexistent v2.10.64 upload-artifact SHA; the real v4.6.2 commit is `ea165f8d65b6e75b540449e92b4886f43607fa02`. `tools/ci-workflow-test.sh` B14 checks only the 40-hex pin shape, so AC13 tightens it to the exact SHA.
- Reason text: the 390 px Today/Needs-you fixture shows the wrapped raw gate sentence; `runRowReason` appends `r.halt.detail` and `phoneHaltCard`'s `factLine` includes `r.halt.reason` and `r.halt.detail`, so both surfaces can print `bc=BC1 (terminal autopilot card) gate=plan-approve rationale=…`.
- Numbering: master carries SPEC-073 (CDT-958), SPEC-074 (CDT-961), SPEC-075 (CDT-960), SPEC-076 (CDT-963) and SPEC-077 (CDT-965, v2.10.68 3ed34e6d); the CDT-959 spec (created as SPEC-074 on the c6c56fe3 baseline, merged as SPEC-077 at v2.10.65) renumbers to SPEC-078 at the v2.10.68 merge, and `tools/spec-lint.sh` must report no finding for SPEC-078 or `specs/TDD.md`.
- REVIEW-3 render review (2027-01-01 06:35Z): the 32 renders on 91f99342 show "phase claim" for every run where `/v1/runs` serves plan (CDT-959-r5) and wrap (CDT-965, CDT-967, CDT-917); the render manifest lists `GET /v1/chat` 404s on chat, needs and run-detail while the e2e failed-request check passed it; run detail "Host" reads "Resume: Not available"; untitled runs repeat their id; the Needs you question offers only Retry and Stop while naming Resume and its meta line prints `tier-default · orchestrate · stint 1 · phase claim`; running Timeline runs (CDT-959 6 h, CDT-965 4 h) draw a tiny stub at the right edge under the footer hint; Today prints "No rows today.", Board prints "No run in this band.", Chat prints "stalled · operator halt.", and the Chat "This thread mentions" lists a probe run; phone Today puts 01:29 mid-row after the version; and Today "Working now" sits its status icon about 4 px above the text baseline. AC17 covers all nine and the e2e pass record is at /home/devteam/vibes/claude-dev-team/.git/chief-e2e-pass.json.
- Render review (DRIVER-RULING-959-REVIEW-1, 2026-12-31): the 28 served-page renders on 9b39daf3 show Today's sidebar at Needs you 0 / Runs 0 and header "Open the halts 0" against tiles of 3 open halts and 115 runs; `CDT-959HALT` wraps onto two lines in Today rows; the Board leaves a wide gap between Suspended and Done; Board card actions append inline to the reason text; the Runs header mixes a Board pill with underlined List/Timeline links and an underlined "‹ Needs you" back link on Today and Runs; an untitled run detail header prints `CDT-959HALT — CDT-959HALT` over lowercase tabs; and the Overview session output is a fixed 6-row box with the overlay empty below it. AC7 and AC8 are tightened and AC14–AC16 added to cover them; the e2e suite (31/31) still passes on 9b39daf3.

## Open questions

- **Run-detail mockup `.card2` rule.** `docs/mockups/chief-journey/run-detail-overlay.html` still carries `.card2{...left:50%;top:72px;width:900px...max-height:760px}`, while AC8 requires the overlay to fill the content area beside the sidebar at full height. AC8's explicit geometry governs; updating the mockup file is outside the operator's `control-plane/cmd/chiefd/web/` scope unless the driver approves it.
- **Needs you card surface.** The served page has no separate Needs-you dialog; the only overlay a Needs you card opens is the run detail overlay (the card's run link / Open run). AC6 covers that overlay's three gestures from the Needs you card (outside click, Esc, inside click) and the return to `/needs` with the same halt selected; if the driver means another Needs-you dialog or overlay, name it before implementation.
- **Spec id after the merge.** Resolved: the v2.10.68 merge gives the CDT-959 live-recovery spec SPEC-078 (master holds SPEC-073/074/075/076/077), with the file, H1, index row, Version History, and cross-references renamed to match.
- **Theme toggle placement.** AC11 needs a visible control in the Run a ticket dialog labelled "Switch to the dark theme" / "Switch to the light theme"; the existing `#rt-theme` hook stays the handler, and the visible control rides it. If the driver wants the control worded differently, the accessible name must still match those two strings for the CDT-960 case to click it.

## Version History

| Date | Change |
|------|--------|
| 2027-01-01 | CDT-959: DRIVER-RULING-959-REVIEW-3 rework — AC17 added for the nine ruled served-page fixes (phase from `/v1/runs` with an e2e comparison, no `/v1/chat` request and a tightened failed-request check, Host row with resume state in actions, single untitled id, Needs you question/meta, Timeline running bars and hint removal, empty-state/Chat copy and thread mentions, phone time at the right edge, Working now icon baseline); AC4 names the 32 views (28 served + 4 collapsed-sidebar) and the e2e pass record path; AC10 updated for the origin/master v2.10.68 merge; Design decision, MUST, Test, Validation, Alternatives, and Open questions updated. |
| 2027-01-01 | CDT-959: merged origin/master v2.10.68 (3ed34e6d, CDT-965) into feat/CDT-959 after v2.10.66/v2.10.67 — `control-plane/chief/api.go` keeps the CDT-959 snapshot-seq addition beside master's `ErrSupersededAttempt` status mapping; `specs/TDD.md` keeps every master row (SPEC-077 CDT-965) beside the CDT-959 row; the CDT-959 spec renumbers from SPEC-077 to SPEC-078 (file, H1, index row, Version History, cross-references). |
| 2026-12-31 | CDT-959: REVIEW-2 rework — run detail tabs use Activity; AC5 and the MUST asset rule name the embedded root `/favicon.ico` exception; Covers and Design decision include `web/favicon.ico` and `web.go`. |
| 2026-12-31 | CDT-959: TL review rework — extracted shared browser geometry/visibility helpers and action styling, shared the Overview/Output CSS rules, and synchronized the render allowance baseline to `0a612c64`. |
| 2026-12-31 | CDT-959: DRIVER-RULING-959-REVIEW-1 rework — AC14 Today/Runs counts agree with `/v1/runs` (e2e comparison case); AC15 one-line Today ids, four equal Board columns with equal gutters, Board card actions on their own row with the List/phone buttons; AC16 one segmented List/Board/Timeline header control with no underlined header links and no "‹ Needs you" back link on Today/Runs, single id in an untitled run detail header, sentence-case run detail tabs; AC7 tightened to sentence-case tab labels and AC8 tightened so the Overview session-output box fills the remaining overlay height and scrolls inside. Design decision, MUST, Test, and Validation updated. |
| 2026-12-31 | CDT-959: merged origin/master v2.10.65 (0a612c64, CDT-963) after the v2.10.64 merge, preserving every feat/CDT-959 commit and both sides' chief.go/app.js changes; the TDD union keeps SPEC-078 and the fetched master's CDT-963 row at SPEC-076 (no SPEC-078 row exists in 0a612c64). |
| 2026-12-31 | CDT-959 light-tier rework: extracted the theme control and short-reason marking, scoped the render allowance to named CDT-959 deltas and frames, recorded the AC8 mockup-fixture waiver, removed the duplicate premise/rationale fallback, completed per-page sidebar coverage, cancelled paused e2e streams during browser cleanup, and synchronized Covers and cross-references. |
| 2026-12-31 | CDT-959: AC10–AC13 added from the operator's 2026-12-31 addenda — AC10 origin/master v2.10.64 merge keeping both sides and renumbering the CDT-959 spec from SPEC-074 to SPEC-078 at the merge; AC11 CDT-960 e2e gate green on the final commit with an empty known-fail register (the `dark-theme-every-page` entry deleted), `aria-expanded` on every page's sidebar toggle, and the visible Run a ticket theme toggle; AC12 one short reason line on Today and Needs you with the raw gate sentence only in run detail; AC13 the `chief-e2e` upload-artifact pin fixed to the real v4.6.2 commit `ea165f8d65b6e75b540449e92b4886f43607fa02`. AC4 [process] gains the CI `chief-e2e` green clause. MUST, Design decision, Test, Validation, Alternatives, and Open questions updated. |
| 2026-12-30 | CDT-959: AC6–AC9 added — outside-click/Esc dismissal for the run detail overlay, Run a ticket dialog, and Needs you card overlay; every run detail tab switching both ways including Overview; AC8 full-width full-height overlay geometry with an inner-scrolling output log at 1280/1440/1920; Board/Timeline card clicks keeping the mode. MUST, Design decision, Test, Validation, and Alternatives updated; DOM tests added to the live-recovery lane and `test-chief-run-detail.sh`'s 900 px geometry assertion retargeted. |
| 2026-12-29 | CDT-959: Chief Live Recovery — Served Fonts, Live First Paint, Expanded Sidebar, and Served-Page Render Review registered — index row (Status DRAFT); AC1–AC3/AC5 technical with the served-page lane, AC4 [process] render-review gate; snapshot sequence plus first-connect stream cursor permitted by the operator after confirming no snapshot endpoint carries the journal sequence number. |
