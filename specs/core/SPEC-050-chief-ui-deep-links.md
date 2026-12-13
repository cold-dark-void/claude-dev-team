# SPEC-050: Chief UI Deep Links — a URL for Every View and Run

**Status**: ACTIVE
**Category**: core
**Created**: 2026-12-11

**Covers**: `control-plane/cmd/chiefd/web.go`, `control-plane/cmd/chiefd/web/app.js`, `control-plane/cmd/chiefd/web/index.html`, `control-plane/cmd/chiefd/web/style.css`, `control-plane/cmd/chiefd/web_test.go`, `control-plane/cmd/chiefd/web/conformance/` (witness markup refresh only), `control-plane/cmd/chiefd/web/conformance/deep-links/` (CDT-819 browser lane)

---

## Overview

The Chief UI never reads or writes the URL. Every view and every run sits at
`/`: a refresh loses the view, a bookmark saves nothing, and a link an
operator pastes into a chat opens the start screen. The page's own
navigation — the rail, the row picks, the palette — is all programmatic
(`gotoView`, `openDetail`), so the browser has no URL to own.

This spec gives every view and run a path:

- `/today`, `/needs`, `/runs`, `/board`, `/timeline`, `/chat`,
  `/console`, `/route` — the page's views, at paths that match the rail
  labels the user reads.
- `/runs/{run_id}` — one run's detail page.
- `/runs/{run_id}/output` and `/runs/{run_id}/events` — the same detail
  page focused on the session output or the journal section.

The page's pre-deep-link internal paths (`/summary`, `/triage`,
`/kanban`) stay as aliases: they serve the same page, and the router
replaces the URL with the canonical path (`history.replaceState`), so an
old bookmark lands and the address bar reads the name the rail prints.
`/board` is the Board's own path; the old /board-means-Runs reading
lives at `/runs`.

chiefd serves the embedded `index.html` for exactly these paths and keeps
its current handlers for `/v1/*` and `/static/*`. Any other path answers
404. The page navigates with `history.pushState` and answers `popstate`,
so refresh, back, and forward keep the view and the selected run. Every
run link — in every view, the palette, and the triage inbox — becomes a
real `<a href="/runs/…">`, so Ctrl+click and middle-click open the run in
a new tab the way the web always has.

No new API surface: the page keeps reading only the endpoints
`chief.Handler` serves (the `TestTheUIReadsOnlyTheAPI` inventory does not
grow). The product board's `STATE_ORDER` urgency rank is ratified and is
not disturbed.

CDT-819 found a defect in that shipped router: it loses the place on
reload. The driver could not reproduce the report in a browser (chiefd
listens on loopback only, so the pinned container cannot reach the
operator's running chiefd), and the unit pins do not catch whatever
paints the default view or rewrites the path after `openFromURL()`
runs. CDT-717's ACs proved the router's units; CDT-819's ACs prove the
behavior in the pinned browser against a running chiefd. The lane
follows SPEC-047's live-walk pattern (`stream/live/walk.sh`): the
harness boots chiefd inside the `chief-conformance:cdt-714` container
and drives the real page over `http` — no `--virtual-time-budget` on a
live page.

## Constraints

- No build step, no JS framework (SPEC-045): the router is plain
  JavaScript in `app.js`, proved against the shipped bytes.
- The page is delivery, not data: the routes serve the page shell only,
  and the page reads the facts from `/v1/*` as it does today.
- The API's typed refusals stay exact: `GET /v1/runs/<unknown>/…` still
  answers `chief: unknown run`, never a page (CDT-672 AC3).
- The conformance witnesses read the shipped markup (SPEC-048), so the
  witness rows move with the anchor conversion in the same change.
- The page must not leave loopback (SPEC-047's served-page test): the
  router composes paths only.

## Decisions

- **D1 — Path routes, exact table.** `withUI` routes the canonical path
  shapes above — the eight view paths whose names match the rail labels,
  plus the three run shapes — to the embedded `index.html`; the
  pre-deep-link internal paths (`/summary`, `/triage`, `/kanban`) are
  aliases that serve the same page, and the page's router replaces the
  aliased URL with the canonical one (`history.replaceState`, no history
  entry). `/board` is the Board's own path; the old
  /board-means-Runs reading lives at `/runs`. Everything else falls
  through to the API handler, whose mux answers 404 for unknown paths as
  it does today. The route table lives in one place in `web.go`, next to
  the `/static/` table.
- **D2 — One detail page, two focuses.** The run detail page already
  shows the session output and the journal together; the page has no
  sub-tabs. `/runs/{run_id}/output` and `/runs/{run_id}/events` open that
  page and focus the session-output panel or the journal section
  respectively — they are focuses, not separate screens.
- **D3 — The history is the page's own.** Every navigation — a rail pick,
  a run pick, detail back — writes the URL with `history.pushState` and
  renders from `location.pathname` on load and on `popstate`. Back and
  forward move through views and run picks the way the operator's
  browser history says. Detail back keeps its button behavior and
  history's: both return to where the operator came from.
- **D4 — Real anchors, native behavior.** Run rows and the palette's run
  options render as `<a href="/runs/{run_id}">`. The page's click
  handlers keep painting the same view for a plain click; a click with a
  modifier key (Ctrl/Cmd) or a middle click is never hijacked, so the
  browser opens a new tab natively.
- **D5 — An unknown run says so.** A URL naming a run the API does not
  serve renders a real empty state on the detail page — the pane's own
  crumb (`Runs › <id>`), the heading "Run not found", one line naming
  the missing id, and a link back to Runs. No action buttons, no
  output, no steer, no premise, no options, no activity: the detail
  body and the header's actions fold, and it is never a blank page and
  never the API's refusal string as UI chrome.

## MUST

- **M1 — The exact route table (D1, AC1).** chiefd MUST serve the embedded
  `index.html` on `GET` for exactly the eight canonical view paths
  (`/today`, `/needs`, `/runs`, `/board`, `/timeline`, `/chat`,
  `/console`, `/route`), the three run shapes (`/runs/{run_id}`,
  `/runs/{run_id}/output`, `/runs/{run_id}/events`), and the aliases
  (`/summary`, `/triage`, `/kanban`), query strings tolerated. The page's
  router MUST replace an aliased path with its canonical one on load. The
  table MUST live in one place in `control-plane/cmd/chiefd/web.go`, beside
  the `/static/` table. `/v1/*` and `/static/*` MUST keep their current
  handlers.
- **M2 — No client-side catch-all.** The server MUST NOT answer the page for
  any path outside the table: a typo, a broken link, and an unknown API path
  MUST keep answering 404, and `GET /v1/runs/<unknown>/…` MUST keep answering
  `chief: unknown run` — a typed refusal, never a page (CDT-672 AC3).
- **M3 — The page reads the URL (AC2).** `app.js` MUST read
  `location.pathname` on load and open the view the path names; a run path
  MUST open the run detail with that run selected; a path with no route
  mapping MUST open the page's default view. The URL never answers a blank
  page.
- **M4 — The page owns its history (D3, AC3).** Every navigation — the rail
  pick, the run pick, the detail close — MUST write its path with
  `history.pushState`, and `popstate` MUST re-render the view and the
  selected run the URL names. A render the URL drove MUST write no history
  entry of its own. The router MUST compose paths only: it names no host, so
  the page never leaves the origin that served it (SPEC-047).
- **M5 — One detail page, two focuses (D2).** `/runs/{run_id}/output` and
  `/runs/{run_id}/events` MUST open the one detail page and focus the
  session-output panel and the journal section. The page MUST NOT ship
  sub-tabs, a second document, or a second detail screen.
- **M6 — Real anchors, native behaviour (D4, AC4).** Every run row in every
  view, the palette's run options, and the triage inbox's rows MUST render
  `<a href="/runs/{run_id}">`. A plain click MUST route in place. The page
  MUST NOT `preventDefault` a click that carries a modifier key, a middle
  button, a right button, or any key held — open-in-a-new-tab and the context
  menu stay the browser's. Each row MUST keep the role its surface ships
  with, and the keyboard keys the row carried before it was a link.
- **M7 — The witnesses move with the markup.** A change to a run row's markup
  MUST move the conformance witness rows under
  `control-plane/cmd/chiefd/web/conformance/` and the shipped-markup pins in
  `control-plane/cmd/chiefd/web_test.go` in the same change. Pins move to the
  new shape; none is loosened.
- **M8 — A named absence (D5, AC5).** A route whose run the API does not
  serve MUST render the detail page's "run not found" empty state — the
  pane's own crumb (`Runs › <id>`), the mounted heading, one line naming
  the missing id, and a link back to Runs. It MUST NOT render the detail's
  action buttons, output, steer, premise, options, or activity — no verb
  button exists in the not-found state — and MUST NOT wear the API's
  refusal string as UI chrome.
- **M9 — No new surface (AC6).** The routed page MUST NOT add a `fetch`
  target outside the registered-verb inventory, and the product board's
  `STATE_ORDER` rank MUST stay byte-identical. The routes serve the page
  shell only: the page reads its facts from `/v1/*` as it did before.
- **M10 — No build step, no framework (SPEC-045).** The router MUST stay
  plain JavaScript in `control-plane/cmd/chiefd/web/app.js`, proved against
  the shipped bytes.

## Acceptance criteria

### CDT-717

- **AC1.** The server serves the page on every route. `GET` on each of
  `/today`, `/needs`, `/runs`, `/board`, `/timeline`, `/chat`,
  `/console`, `/route`, `/runs/{run_id}`, `/runs/{run_id}/output`, and
  `/runs/{run_id}/events` answers 200 with the served page (query
  strings tolerated), and so do the aliases `/summary`, `/triage`, and
  `/kanban`. `/v1/*` and `/static/*` keep their current
  handlers, and an unknown path outside the route table answers 404.
  Proved over real HTTP on the loopback handler.
  Verify: bash control-plane/test.sh
- **AC2.** The page opens the view and run the URL names. On load,
  `app.js` reads `location.pathname` through its canonical path — an
  aliased path replaces itself with the canonical one — opens the view
  it names, and for
  `/runs/{run_id}` opens the run detail with that run selected. A path
  with no route mapping opens the page's default view.
  Verify: bash control-plane/test.sh
- **AC3.** Refresh, back, and forward keep the place. Navigation writes
  the path with `history.pushState`; `popstate` re-renders the view and
  the selected run the URL names, so a refresh or a back/forward step
  lands where the operator was.
  Verify: bash control-plane/test.sh
- **AC4.** Run links are real links. The run rows in every view, the
  palette's run options, and the triage inbox's rows render
  `<a href="/runs/{run_id}">`. A click with Ctrl/Cmd or a middle click is
  not preventDefault-ed, so the browser's open-in-new-tab behavior works;
  a plain click navigates in place through the router.
  Verify: bash control-plane/test.sh
- **AC5.** An unknown run reads "run not found". A `/runs/{run_id}`
  route whose run the API does not serve renders the detail page's
  empty state — the pane's crumb `Runs › <id>`, the mounted heading
  "Run not found", one line naming the missing id, a link back to
  Runs, and no verb button.
  Verify: bash control-plane/test.sh
- **AC6.** The API read contract does not grow. Every `fetch` in the
  routed page stays inside the registered-verb inventory
  (`TestTheUIReadsOnlyTheAPI` passes unchanged), and the product board's
  `STATE_ORDER` rank is byte-identical.
  Verify: bash control-plane/test.sh

### CDT-819

- **AC1.** [process] Reproduce before the fix. Before any fix lands, the
  refresh behavior on every path in AC2/AC3 is recorded by the
  deep-links lane's gates against a live chiefd in the pinned browser
  (view + address bar after each refresh), the root cause is named in
  code, and the before/after table is written to
  `/tmp/CDT-819-renders/` for the driver's review before ship. The
  renders are never committed.
- **AC2.** A refresh keeps the view. A reload of each view path —
  `/today`, `/needs`, `/runs`, `/board`, `/timeline`, `/chat`,
  `/console`, `/route`, and the aliases `/summary`, `/triage`,
  `/kanban` (which land on their canonical views) — paints the same
  view it painted before the reload, and the address bar reads the
  same canonical path. No refresh lands on the default view.
  Verify: bash control-plane/cmd/chiefd/web/conformance/deep-links/test.sh
- **AC3.** A refresh keeps the run. A reload of `/runs/{run_id}`,
  `/runs/{run_id}/output`, and `/runs/{run_id}/events` paints the same
  run detail (and the same output/journal focus) it painted before the
  reload, and the address bar reads the same path.
  Verify: bash control-plane/cmd/chiefd/web/conformance/deep-links/test.sh
- **AC4.** Every navigation writes the URL. Each rail click changes the
  address bar to that view's canonical path, and each run pick (row,
  palette, or triage inbox) changes it to that run's path, in the
  pinned browser against a live chiefd.
  Verify: bash control-plane/cmd/chiefd/web/conformance/deep-links/test.sh
- **AC5.** The fix does not regress the router's shipped contract. The
  defect's root cause is fixed in `app.js` without changing the route
  table (M1), the no-catch-all rule (M2), or the anchor contract (M6);
  the conformance witnesses and the shipped-markup pins move only if
  the fix changes the markup. `bash control-plane/test.sh` passes.
  Verify: bash control-plane/test.sh

## Test

- `bash control-plane/test.sh` — the whole control-plane Go suite
  (`go test ./... -count=1`), and the Verify line of every AC in this
  spec. Every AC proof below is a `-run` slice of it.
- **AC1** `go test ./cmd/chiefd/ -count=1 -run TestTheServerServesThePageOnEveryRoute`
  in `control-plane/` — real HTTP on `withUI(c.Handler())`: each route
  answers 200 with the served page (query strings included), `/v1/*` and
  `/static/*` keep their handlers, and every path outside the table answers
  404. Pins `isUIRoute` in `control-plane/cmd/chiefd/web.go`.
- **AC2** `-run TestThePageOpensTheViewAndRunTheURLNames` — the page's view
  table, `viewForPath`'s default, `runForPath`, and the boot's URL open
  (`control-plane/cmd/chiefd/web_test.go`).
- **AC3** `-run TestNavigationWritesTheURLAndHistoryKeepsThePlace` — the one
  `writePath` writer, its guarded `history.pushState`, the three navigation
  call sites, the `popstate` handler, the detail's back rule, and the
  path-only rule (no `location.href`/`replace`/`assign`).
- **AC4** `-run TestRunLinksAreRealAnchors` — `runLink`/`runHref`, every row
  builder, the palette option's `role="option"`, `plainClick`, the nine
  delegated list handlers, the `a.run-link` box rule, the phone's 44 px
  selector list, and the rail witness's anchor clause in
  `control-plane/cmd/chiefd/web/conformance/geometry.js`.
- **AC5** `-run TestAnUnknownRunReadsRunNotFound` — the mounted
  `#detail-notfound-pane` empty state (its crumb, heading, copy, and the
  back link), `showRunNotFound`'s folded actions and body, the
  `showRunFound` restore, `readDetail`'s 404 branch,
  `decodeRunID`, and the ban on the API's refusal string as chrome.
- **AC6** `-run TestTheUIReadsOnlyTheAPI` (the registered-verb inventory,
  unchanged) and `-run TestTheRunsGroupsGiveEveryStateOneBucket` (the
  `STATE_ORDER` rank), plus `-run TestTheRouterAddsNoAPIRead` for the
  router's own clause.
- **Conformance lanes** (outside `test.sh`, SPEC-048/SPEC-049): `bash
  control-plane/cmd/chiefd/web/conformance/check-geometry.sh` measures the
  converted rows' geometry in `chief-conformance:cdt-714`, and `bash
  control-plane/cmd/chiefd/web/conformance/stream/test.sh` boots the real
  page with the stream stubs. Both load the page over `file://`, so they are
  the lane that catches an unguarded history write.

## Validation

- **Go suite (all six ACs).** `bash control-plane/test.sh` exits 0 on
  `feat/CDT-717` at `e1631d73` (2026-12-11): 13 `ok` package lines and no
  `FAIL` line — `control-plane/cmd/chiefd 20.919s`,
  `control-plane/agent 133.596s`, `control-plane/chief 10.218s`,
  `control-plane/killtest 47.716s`, the remaining nine under 1 s each.
  Re-proven on the branch tip that carries the tightened AC3 pin
  (2026-12-11): the same 13 `ok` lines, 0 `FAIL`,
  `control-plane/cmd/chiefd 20.896s`.
- **AC proof names.** `go test ./cmd/chiefd/ -count=1 -v` over the eight
  proofs passes all eight (2026-12-11): `TestTheServerServesThePageOnEveryRoute`,
  `TestThePageOpensTheViewAndRunTheURLNames`,
  `TestNavigationWritesTheURLAndHistoryKeepsThePlace`,
  `TestRunLinksAreRealAnchors`, `TestAnUnknownRunReadsRunNotFound`,
  `TestTheRouterAddsNoAPIRead`, and the unchanged
  `TestTheUIReadsOnlyTheAPI` and `TestTheRunsGroupsGiveEveryStateOneBucket`.
- **Geometry lane (M6/M7).** `bash
  control-plane/cmd/chiefd/web/conformance/check-geometry.sh` prints
  `geometry: PASS — the rail holds at both viewports in both states` — 421
  `PASS` rows, 0 `FAIL` rows (2026-12-11; re-measured on the branch tip the
  same day, same 421/0). Before the history-write guard
  below, the same lane carried 4 `FAIL` rows on
  `detail-time-cell-one-line` (`absent`) where master printed
  `w=64.00 h=24.59` — the row-level signal that a page write aborted the
  detail render.
- **Stream lane.** `bash
  control-plane/cmd/chiefd/web/conformance/stream/test.sh` prints
  `conformance: stream PASS (AC10/AC11/AC12)` and exits 0 (2026-12-11;
  re-run on the branch tip the same day, same verdict), on the router's boot
  ordering (`openFromURL` after the boot's board read).
- **`file://` probe (M4's guard).** The pinned image, run with `--dump-dom`
  over a `file://` page that calls `history.pushState`, prints `threw
  SecurityError: Failed to execute 'pushState' on 'History': A history state
  object with URL 'file:///triage' cannot be created in a document with
  origin 'null'` (2026-12-11). That is the write `writePath` guards, and the
  reason the depth counter advances only after a write lands.
- **AC3 pin mutation check.** Five mutations of `web/app.js`, each run against
  `-run TestNavigationWritesTheURLAndHistoryKeepsThePlace`, each exits
  non-zero (2026-12-11): `pushState`→`replaceState` (`writePath carries no
  history.pushState(`), the `popstate` depth read replaced by `historyDepth =
  0;` (`the popstate handler carries no historyDepth = (history.state &&
  history.state.depth) || 0;`), `gotoView`'s `writePath` deleted (`the rail
  pick writes no path`), `backThroughHistory`'s in-flight guard deleted
  (`carries no if (backInFlight) return true;`), and the depth counter moved
  before the push (`counts a history entry the push never wrote`). The
  `popstate` clause needed the tightening first: the depth-read mutation
  passed the pre-tightening pin, which pinned the word `historyDepth` alone.
- **Static checks.** `gofmt -l .` prints nothing and `go vet ./...` is clean
  in `control-plane/` (2026-12-11).

## Alternatives considered

- **Hash routes (`#/runs/…`).** Rejected: the page would never need
  server support, but the URLs would be second-class — `#/` paths do not
  read as paths, and the operator's copy of a link carries a fragment
  sign that says "not a page".
- **A client-side catch-all (serve `index.html` for any 404).** Rejected:
  it swallows the API's typed refusals and turns every typo and every
  broken link into the page shell. The route table stays exact.
- **Per-route HTML documents.** Rejected: the page is one embedded shell
  with one set of assets; per-route documents would fork the markup the
  conformance checker measures.

## Version History

| Date | Change |
|------|--------|
| 2026-12-11 | SPEC-050 created (CDT-717): the deep-link contract for the Chief UI — chiefd's exact route table over the eight views and the three run shapes, the page's `pushState`/`popstate` router, the two detail focuses, the run rows as real anchors, and the named run-not-found state. Implemented the same day on `feat/CDT-717`; the SPEC-048 rail witness moved `BUTTON` → `A` with the anchors. |
| 2026-12-11 | Release-gate format pass: `## MUST` (M1–M10, from Constraints and D1–D5), `## Test`, `## Validation`, and this table are added, and SPEC-050 gains its `specs/TDD.md` index row. The `popstate` AC3 pin is tightened to the depth read after a mutation check showed the loose pin survived it. |
| 2026-12-11 | Operator render review 1: the canonical paths match the rail labels — `/today`, `/needs`, `/runs`, `/board`, `/timeline`, `/chat`, `/console`, `/route` — with `/summary`, `/triage`, and `/kanban` as `replaceState` aliases and `/board` now meaning the Board. An unknown run renders a real empty state (`#detail-notfound-pane`: crumb, heading, one line, a link back to Runs; no verb button), pinned by `TestAnUnknownRunReadsRunNotFound`. |
