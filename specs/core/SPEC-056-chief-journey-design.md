# SPEC-056: Chief Journey — Operator Journeys, Navigation Model, and Page Mockups

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-17

**Covers**: `specs/core/SPEC-045-web-ui-v2-operator-actions.md` (operator actions, run detail, design pass), `specs/core/SPEC-048-chief-ui-conformance-checker.md` (conformance and geometry lane contract), `specs/core/SPEC-050-chief-ui-deep-links.md` (route paths, in-place back behaviour), `docs/mockups/chief-linear/` (design system, tokens, page precedent), `docs/mockups/chief-linear/ui.css`, `docs/mockups/chief-linear/index.html`, `docs/mockups/chief-ui-canvas/` (historical artboards, unchanged), `docs/mockups/chief-nav-options/` (prior art, unchanged)

---

## Overview

This is the design step of CDT-864. Chief's seven rail pages came from the
canvas artboards, not from the operator's journeys: Runs and Console show the
same runs, a run click opens a full page with no way back, and the Console's
right panel adds nothing. Nothing is built until the operator approves this
design.

Deliverables (design only — no change under `control-plane/`):

1. `docs/mockups/chief-journey/JOURNEY.md` — the four operator journeys step
   by step (answer a question a run cannot settle; start new work; check on a
   running run; review the day), the navigation model (page list, start page
   per journey, every click destination, how to get back), a fate table for
   every current route (`/today`, `/needs`, `/runs`, `/board`, `/timeline`,
   `/chat`, `/console`, `/route`, `/runs/<id>`), and where each open CDT-787
   child lands (CDT-847, CDT-842, CDT-839, CDT-817): folded into a page, or
   dropped.
2. Mockups in `docs/mockups/chief-journey/` — HTML plus rendered PNG, light
   and dark, 1440 × 900 desktop (390 × 844 phone): Needs you (home); Runs in
   list, board, and timeline modes; the run detail panel open over the list
   with tabs overview, output, stages, journal, decisions and actions Answer,
   Stop, Resume, Suspend; Run a ticket (global command bar or dialog); Chat;
   Today; phone-width Needs you and run detail.
3. `docs/mockups/chief-journey/index.html` — links every mockup.

## Design decision

Start from the CDT-864 proposal — Needs you home; one Runs page with list,
board, and timeline modes; Console merged; run detail as an in-place panel;
Chat; Today. Change it only where a journey shows a better path, and state the
reason in JOURNEY.md. Where a choice is real (for example, the run detail as a
right-side panel or a full-width overlay), mock up at most two options and name
the pick; do not ask before mocking up.

Mockup content uses realistic data shaped like the live API, read-only from
`GET http://127.0.0.1:8090/v1/runs`, `/v1/halts`, and one run's `/events`; no
lorem ipsum and no write to chiefd. PNGs are rendered from the committed HTML
through the project's headless Chromium path (the `chief-conformance:cdt-714`
image, or the renderer the chief-linear mockups used) with a committed render
script.

Considered and rejected:

- **Reuse the canvas artboards as the mockups** — the artboards are the problem
  this design replaces; they stay at their pin and are not edited.
- **One PNG per theme from separate HTML files** — duplicates the markup and
  lets the two themes drift; one HTML source per screen, theme chosen by the
  render query, as chief-linear does.
- **A full-page run detail with a back button** — loses the list, filter, view
  mode, and scroll position; the in-place panel over Runs keeps them.

## Acceptance criteria

### CDT-865

- **AC1.** JOURNEY.md documents the four operator journeys step by step —
  answer a question a run cannot settle; start new work; check on a running
  run; review the day — and the navigation model: the page list, which page
  each journey starts on, where every click goes, and how the operator gets
  back. Every departure from the CDT-864 proposal carries its reason.  
  Verify: bash docs/mockups/chief-journey/test-journey-mockups.sh
- **AC2.** JOURNEY.md carries a fate table with one row for every current route
  — `/today`, `/needs`, `/runs`, `/board`, `/timeline`, `/chat`, `/console`,
  `/route`, `/runs/<id>` — and each row's fate is exactly one of: stays, merges
  into another page (naming it), becomes a view mode (naming the page), or
  becomes a panel (naming the page). It also maps each open CDT-787 child
  (CDT-847, CDT-842, CDT-839, CDT-817) to folded into a page (naming it) or
  dropped (with the reason).  
  Verify: bash docs/mockups/chief-journey/test-journey-mockups.sh
- **AC3.** Every page and panel in the model has an HTML source and light and
  dark PNGs at 1440 × 900: Needs you (home); Runs in list, board, and timeline
  modes; the run detail panel open over the list with its five tabs (overview,
  output, stages, journal, decisions) and its actions (Answer, Stop, Resume,
  Suspend); Run a ticket (the global command bar or dialog); Chat; and Today.
  Where a design choice is real, at most two options are mocked up and the
  named pick is stated.  
  Verify: bash docs/mockups/chief-journey/test-journey-mockups.sh
- **AC4.** Phone-width mockups (390 × 844, the chief-linear phone frame) exist
  in light and dark for Needs you and for the run detail, each at 390 px wide.  
  Verify: bash docs/mockups/chief-journey/test-journey-mockups.sh
- **AC5.** A run click opens the run detail in place. JOURNEY.md states that
  the detail opens over the Runs page and that Close, Esc, and the browser's
  Back return to the same list, view mode, filter, and scroll position; the
  run-detail mockup shows the panel open over the Runs list with the list still
  visible, a Close control, and a way back to Runs. No mockup shows a full-page
  run detail that loses the list.  
  Verify: bash docs/mockups/chief-journey/test-journey-mockups.sh
- **AC6.** No two pages show the same runs list. In the route table, `/runs` is
  the only route whose fate is stays as the runs list; `/board` and `/timeline`
  are view modes of Runs; `/console` is merged and no page repeats the list. In
  the mockups, the runs-list region marker appears only on Runs states (list,
  board, timeline, and the run detail open over Runs), never on Needs you,
  Today, Chat, or Run a ticket.  
  Verify: bash docs/mockups/chief-journey/test-journey-mockups.sh
- **AC7.** Every mockup shows where you are — the active rail item and the page
  title — how to get back (where the page is not home), and the actions
  available on that page or panel.  
  Verify: bash docs/mockups/chief-journey/test-journey-mockups.sh
- **AC8.** Every mockup uses the chief-linear design system: it links
  `docs/mockups/chief-linear/ui.css` and every colour literal in the new mockup
  HTML or local CSS is one of the chief-linear token values — no new colours —
  with colour only in the status icons, as in chief-linear. The chief-linear
  and chief-ui-canvas files are unchanged.  
  Verify: bash docs/mockups/chief-journey/test-journey-mockups.sh
- **AC9.** `docs/mockups/chief-journey/index.html` links every mockup HTML page
  and every PNG under the mockup directory (light and dark, desktop and phone),
  and every link resolves to a present file.  
  Verify: bash docs/mockups/chief-journey/test-journey-mockups.sh
- **AC10.** The PNGs are rendered from the committed HTML by a committed render
  script under `docs/mockups/chief-journey/` through the project's headless
  Chromium path — the `chief-conformance:cdt-714` image or the renderer the
  chief-linear mockups used — and by no other renderer; the script honors
  `$TMPDIR` and leaves no render artefact outside the mockup directory.  
  Verify: bash docs/mockups/chief-journey/test-journey-mockups.sh
- **AC11.** Mockup and JOURNEY.md content is realistic and API-shaped: no lorem
  ipsum or placeholder filler, and the data uses the live API's vocabulary
  (ticket id, state, phase, halt reason, host, model, workflow, stage, journal
  row).  
  Verify: bash docs/mockups/chief-journey/test-journey-mockups.sh
- **AC12.** Design only: no file under `control-plane/` is changed and no
  product behavior changes. The diff is limited to
  `docs/mockups/chief-journey/` (mockups, JOURNEY.md, index.html, render and
  verification scripts) and the spec files; no process tracker is staged.
- **AC13.** [process] Render review gate: once the mockups and JOURNEY.md are
  committed on the branch, the run halts with the PNG paths and the JOURNEY.md
  path for driver review and does not release before the driver relays the
  operator's approval or rework as a correction; on rework it changes what the
  correction names, re-renders, and halts again. The run never writes a
  decision-card with `decided_by: operator` or actor `claude-opus-driver`
  itself, and a gate halt ends the turn awaiting a driver correction.
- **AC14.** [process] Release fold: released as one patch with `/release` after
  approval; the mockup PNGs under `docs/mockups/chief-journey/` are allowed in
  the release; the live data behind the mockups was read only through
  `GET /v1/runs`, `GET /v1/halts`, and one run's `/events` on
  http://127.0.0.1:8090 with no write to chiefd, and no run journal, `.db`
  file, or render from anywhere else is committed; no `/epic`, no Linear
  project, ticket, or build child is created (the driver files them after
  approval).

### CDT-867

- **AC1.** The rail carries exactly four items in this order: Needs you (open-halt count), Runs (active-run count), Chat, then the Summary section label with Today; no Board, Timeline, or Console rail item exists. The current item alone carries `aria-current="page"`: Needs you on `/needs` and `/`; Runs on `/runs` in list, board, and timeline modes and on `/runs/<id>`; Chat on `/chat`; Today on `/today`. Counts derive from the page's live rows — Needs you is the `needs_operator` count (the same count the inbox prints), Runs is `ticketRows(runs).filter(isActiveRow).length` — and a zero count hides its badge.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-shell.sh
- **AC2.** Every page at `/needs`, `/runs` (all three view modes), `/chat`, and `/today` renders one page header carrying its page title (`Needs you`, `Runs`, `Chat`, `Today`; Runs stays the title in every view mode), the breadcrumb link `‹ Needs you` to `/needs` on every page except Needs you (absent there), and a `Run a ticket` button. The button and `⌘K` / `Ctrl+K` from any page invoke one placeholder hook `openRunTicket()` (with `closeRunTicket()` for Esc/close) that records the open state `body[data-run-ticket="open"]` and builds no dialog — the seam CDT-869 fills; `/runs?run=1` invokes the same hook on load and on popstate.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-shell.sh
- **AC3.** Old routes redirect to their new homes through the page router, with chiefd still serving the page on each old path (HTTP 200): `/` → `/needs`, `/board` → `/runs?view=board`, `/timeline` → `/runs?view=timeline`, `/console` → `/runs`, `/route` → `/runs?run=1`; the existing aliases map `/summary` → `/today`, `/triage` → `/needs`, `/kanban` → `/runs?view=board`. The router replaces the URL with `history.replaceState` and renders the target: `/runs?view=list` (the default), `?view=board`, and `?view=timeline` open the existing Runs list, board, and timeline modes; `/runs?run=1` opens the placeholder Run a ticket hook; an unknown or absent view value resolves to list.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-shell.sh
- **AC4.** Browser Back works after every redirect: a redirect writes no history entry (replaceState, no pushState) and no redirect target redirects again (no loop); popstate re-renders view, Runs view mode, and the Run a ticket open state from `location.pathname` and `location.search`. Pressing Back from a redirect landing or from a page reached after a redirect returns to the preceding history entry — never to the old route — and does not re-run the redirect.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-shell.sh
- **AC5.** Deep links keep working: `/needs`, `/runs`, `/runs?view=list|board|timeline`, `/runs?run=1`, `/chat`, `/today`, `/runs/<id>`, `/runs/<id>/output`, and `/runs/<id>/events` answer 200 with the page and land on that page, view mode, placeholder open state, or run detail. A path outside the route table still answers 404, `/v1/*` and `/static/*` keep their handlers and typed refusals, and the page adds no fetch target outside the existing `/v1` inventory.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-shell.sh
- **AC6.** The Go suite passes with shipped-markup pins and conformance witnesses moved to the new shell markup, none loosened.  
  Verify: bash control-plane/test.sh
- **AC7.** The shell's rail, page headers, breadcrumb, Run a ticket control, redirect targets, and placeholder state use the chief-linear token palette only: no colour literal outside the values in `docs/mockups/chief-linear/ui.css`, colour appears only in status icons, and both light and dark styles are defined for the shell.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-shell.sh
- **AC8.** Each view this ticket changes — `/needs`, `/runs` in list, board, and timeline modes, `/chat`, and `/today` — is rendered in light and dark at 1440 × 900 desktop with the pinned `chief-conformance:cdt-714` image through `/home/devteam/bin/docker` (`DOCKER_HOST=unix:///run/user/2000/docker.sock`), with the PNGs under `/tmp/CDT-867-renders/` and no render in the repo; each light/dark pair differs by `md5sum` and every PNG is checked only by `file`, size, and `md5sum`, never by opening or reading the image.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-shell.sh
- **AC9.** [process] Render review gate: once the implementation and renders are on the branch, the run halts with the PNG paths and light/dark md5 pairs for driver review and does not release before the driver relays the operator's approval or rework as a correction; on correction it changes what the correction names, re-renders, and halts again. A gate halt ends the turn awaiting a driver correction; the run never writes a decision-card with `decided_by: operator` or actor `claude-opus-driver` itself.
- **AC10.** [process] Release fold: after approval, released as one patch with `/release`; no run journal, `.db` file, or render is committed, and no `/epic` or Linear project, ticket, or build child is created.

### CDT-868

- **AC1.** `/runs?view=list|board|timeline` is one page and one Runs view: one page header (`data-page-head="runs"`, title `Runs`, breadcrumb `‹ Needs you`, one `data-runs-modes` List · Board · Timeline switch, one `Run a ticket` verb) over one runs-list region. Activating a mode tab switches the mode in place with no page load or document reload, writes one history entry for `/runs?view=<mode>`, marks the chosen tab `aria-current` and the Runs rail row `aria-current="page"` in every mode; an absent or unknown `?view=` opens list mode.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-runs.sh
- **AC2.** Existing routes redirect and deep links keep working: `/board` → `/runs?view=board`, `/timeline` → `/runs?view=timeline`, `/console` → `/runs`, `/route` → `/runs?run=1`, `/kanban` → `/runs?view=board`, `/summary` → `/today`, `/triage` → `/needs` are served 200 and replaced in place with `history.replaceState` (no history entry, no redirect loop); `/runs`, `/runs?view=list|board|timeline`, `/chat`, `/today`, `/needs`, `/runs/<id>`, `/runs/<id>/output`, and `/runs/<id>/events` answer 200 and land on the named mode, page, or run; a path outside the route table still answers 404 and `/v1/*` and `/static/*` keep their handlers.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-runs.sh
- **AC3.** The filter, the selected row, and the scroll position survive a mode switch and a return to Runs from the rail: one shared runs filter narrows all three modes, one shared selected run is marked selected in list, board, and timeline, and each mode's scroll position is restored when that mode is shown again, including after leaving Runs through the rail and returning. No mode switch or rail return resets the filter, the selection, or the scroll.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-runs.sh
- **AC4.** List mode groups runs under exactly four headings in this order — Needs you, Running, Suspended, Done — and every run in the served payload lands in exactly one heading: the served `needs_operator` reading leads, live running work follows, parked or waiting work (`suspended`, `queued`, `waiting`, `new`) sits under Suspended, and terminal or stopped history (`completed`, `failed`, `stopped`, `halted`) closes. Each ticket appears once — an earlier attempt marked `superseded_by` is not a second row, unless CDT-956 AC2 keeps that live attempt visible under its live band (SPEC-045 `### CDT-956`) — and each row shows the ticket id, the title, the phase, the host, and the age, with its status icon.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-runs.sh
- **AC5.** No other page shows a runs list: the Console page and its duplicate runs list are removed — `/console` redirects to `/runs`, the shell carries no `#console` view, `#ticket-groups` list, or console list renderer — and the runs-list container (`data-region="runs-list"`) exists only on the Runs page, one container across list, board, and timeline modes.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-runs.sh
- **AC6.** Timeline mode shows each run's phases over time: each lane is one ticket/run and is cut into its lifecycle phase segments (Scope, Plan, Build, Tech Lead review, QA, Ship) positioned on the shared time axis from the run's own phase/stage records, labelled with the phase word when it fits and carrying phase, start, and duration in its tooltip; the current phase's segment stays open to now; a run with no phase history keeps one neutral bar and guesses no stages; a retried attempt shows only its own phases; halts and suspensions appear as dashed segments at their journal instants. No lane is a single state-only "running" bar when phase records exist, and the lane set is the same deduped row set, filter, and selection as the list. For CDT-904 live chiefd renders only, until CDT-953 ships, this rule is amended to one outcome bar per overlapping run with no phase label, an hour-aligned window that keeps now inside the grid, and only runs overlapping the window; static mockup fixtures retain the phase-segment contract above.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-runs.sh
- **AC7.** Board mode's "Why it stopped" shows one readable plain-language line for the run: no raw transcript or tool lines (`tool:` or `→` lines) appear in the Why it stopped block; the line is not clipped at the pane width — it wraps or carries the full text in `title`; any session-output excerpt beside it is labelled `Last output` and shows the newest assistant text line, not tool results.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-runs.sh
- **AC8.** Board mode renders the same deduped run set as columns for the shared groups (Needs you, Running, Suspended, Done), one card per ticket with the ticket id, host, title, state reading, and why line, no duplicate or missing card; selecting a card sets the same shared selection that list and timeline show, and the shared filter narrows every column.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-runs.sh
- **AC9.** The Runs page in all three modes and both themes uses the chief-linear token palette only: every colour literal is one of the values in `docs/mockups/chief-linear/ui.css`, no colour literal sits outside it, colour appears only in status icons, and light and dark styles are both defined for list, board, and timeline.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-runs.sh
- **AC10.** Each mode this ticket changes — `/runs?view=list`, `/runs?view=board`, `/runs?view=timeline` — is rendered in light and dark at 1440 × 900 desktop with the pinned `chief-conformance:cdt-714` image through `/home/devteam/bin/docker` (`DOCKER_HOST=unix:///run/user/2000/docker.sock`), with the PNGs under `/tmp/CDT-868-renders/` and no render in the repo; each light/dark pair differs by `md5sum`; every PNG is checked only by `file`, size, and `md5sum`, never by opening or reading the image.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-runs.sh
- **AC11.** The Go suite passes with shipped-markup pins and conformance witnesses moved to the one Runs page and its new markup, none loosened.  
  Verify: bash control-plane/test.sh
- **AC12.** [process] Render review gate: once the implementation and renders are on the branch, the run halts with the PNG paths and light/dark md5 pairs for driver review and does not release before the driver relays the operator's approval or rework as a correction; on correction it changes what the correction names, re-renders, and halts again. A gate halt ends the turn awaiting a driver correction; the run never writes a decision-card with `decided_by: operator` or actor `claude-opus-driver` itself, a card recording a driver correction uses actor `claude-opus-driver` and `decided_by: operator`, a gate autopilot passes stays `decided_by: auto`, and no card uses `decided_by: user`.
- **AC13.** [process] Release fold: after approval, released as one patch with `/release`; no run journal, `.db` file, or render is committed, and no `/epic` or Linear project, ticket, or build child is created.

### CDT-869

- **AC1.** The header's Run a ticket button and ⌘K / Ctrl+K open the Run a ticket dialog centred over the current page from every page (`/needs`, `/runs` in all three view modes, `/chat`, `/today`, and the phone header), with the page behind still rendered and dimmed, and with no navigation, page load, or URL change. The dialog is the page's one start-work overlay: `role="dialog"` with `aria-modal="true"` and `aria-label="Run a ticket"`, opening moves focus to the ticket input, and the old command palette (`#palette-backdrop`) and old `/route` page (`#route-view`) no longer paint or intercept ⌘K / Ctrl+K.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-ticket.sh
- **AC2.** NEW — `/runs?run=1` and the removed `/route` route open the dialog: `/route` still answers 200, redirects in place with `history.replaceState` to `/runs?run=1` (no history entry, no redirect loop), and lands on `/runs` with the dialog open; `/runs?run=1` on cold load and on popstate opens Runs in the same view mode, filter, and scroll with the dialog open. Closing a dialog opened through `?run=1` clears `run` from the query with `history.replaceState` (landing on `/runs`, no extra history entry); a dialog opened from another page's header button or ⌘K leaves that page's URL unchanged.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-ticket.sh
- **AC3.** Typing in the dialog's ticket field lists matching tickets from the served data source, case-insensitively on ticket id and title, each row showing the ticket id and its state; ↑/↓ move the highlight with the selected option marked and scrolled into view, ↵ accepts the highlighted ticket into the ticket field, and a no-match query shows one plain-language empty line and accepts no row. Matching tickets and their state come from the served read the page already carries or an added read-only `/v1` read, never a hardcoded list; an empty ticket field submits no route.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-ticket.sh
- **AC4.** The dialog form carries the route fields the Console command line had — workflow (`orchestrate`, `kickoff`, `epic`, `debug`), tier (`light`, `standard`, `full`), host (`grok`, `claude`, `omp`), model (`tier-default`, `opus`, `sonnet`), and autopilot (`patch`, `minor`, `off`, and the existing autopilot token set) — each a single-choice control matching `docs/mockups/chief-journey/run-ticket-dialog.html`, plus the premise preview line composed from the current picks. Run posts the chosen fields as JSON to `POST /v1/route` with `kind` and `ticket_id`, and the chosen workflow, tier, host, model, and autopilot reach the Chief's route request (SCOPE-Q-1 resolves the request shape for `workflow` and `model`).  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-ticket.sh
- **AC5.** After a successful Run the dialog closes, the page behind stays unloaded and unchanged — same view, view mode, filter, selection, and scroll position, with no page reload and no automatic run-detail open — and a toast appears offering `Open run` when the route returned a `run_id`; clicking `Open run` opens the run detail overlay over Runs on its output tab. A route that returns no `run_id` (child tickets written) shows its outcome without an `Open run` link.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-ticket.sh
- **AC6.** Cancel, `Esc`, and a click on the page behind (the dimmed layer outside the dialog) close the dialog and return to the same page and scroll position, with focus restored to the control that opened the dialog; none of the three navigates, reloads, or writes a history entry, and `Esc` closes only the dialog (a run detail or other surface beneath it stays as it was).  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-ticket.sh
- **AC7.** Route results and errors render inside the dialog in a status region (`role="status"` / `aria-live`): a Chief refusal (HTTP 400 or other non-2xx) shows the API's own error text verbatim with its status, keeps the dialog open with the form intact, and shows no toast; a successful route shows the reply's run id or child-ticket outcome, model and model_source, and composed command inside the dialog. The dialog's form, result region, and action row (Run / Cancel) stay fully inside the viewport and are never clipped or hidden behind the rail at 1440 × 900 (folds CDT-839).  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-ticket.sh
- **AC8.** NEW — Each view this ticket changes — the dialog open over `/chat`, the dialog open over `/runs?view=list`, the dialog result state, and the dialog error state — is rendered in light and dark at 1440 × 900 desktop with the pinned `chief-conformance:cdt-714` image through `/home/devteam/bin/docker` (`DOCKER_HOST=unix:///run/user/2000/docker.sock`), with the PNGs under `/tmp/CDT-869-renders/` and no render in the repo; each light/dark pair differs by `md5sum`; every PNG is checked only by `file`, size, `md5sum`, and IHDR dimensions, never by opening or reading the image.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-ticket.sh
- **AC9.** NEW — The old `/route` page and Console command line are replaced, not duplicated: `#route-view` and its standalone page form no longer paint as a view, no route lands on a route-form page, the dialog is the one start-work form, and the existing `/route` redirect plus `/v1/route` endpoint stay the sole route home and route POST; `/route` and `/runs?run=1` remain deep links that answer 200 and open the dialog, and a path outside the route table still answers 404.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-ticket.sh
- **AC10.** NEW — The dialog and its result/toast states use the chief-linear token palette only: every colour literal is one of the values in `docs/mockups/chief-linear/ui.css`, colour appears only in status icons, and both light and dark styles are defined for the dialog, its fields, its result region, and the toast.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-ticket.sh
- **AC11.** The Go suite passes with shipped-markup pins and conformance witnesses moved to the dialog and the new markup, none loosened; `/v1/route` refusal tests and existing route contract tests stay green.  
  Verify: bash control-plane/test.sh
- **AC12.** [process] Render review gate: once the implementation and renders are on the branch, the run halts with the PNG paths and light/dark md5 pairs for driver review and does not release before the driver relays the operator's approval or rework as a correction; on correction it changes what the correction names, re-renders, and halts again. A gate halt ends the turn awaiting a driver correction; the run never writes a decision-card with `decided_by: operator` or actor `claude-opus-driver` itself, a card recording a driver correction uses actor `claude-opus-driver` and `decided_by: operator`, a gate autopilot passes stays `decided_by: auto`, and no card uses `decided_by: user`.
- **AC13.** [process] Release fold: after approval, released as one patch with `/release`; no run journal, `.db` file, or render is committed, and no `/epic` or Linear project, ticket, or build child is created.

### CDT-870

- **AC1.** Run detail is one in-place overlay over the Runs list, never a page of its own. Clicking a run on Runs (list, board, or timeline) opens a single overlay element (`id="detail"`, `role="dialog"`, `aria-modal="true"`, `aria-label="Run detail"`) with a dimmed scrim over the still-rendered Runs page; the list stays scroll-anchored, the Runs header, view mode, filter, and selected row stay in place, the Runs rail row stays `aria-current="page"`, and no full-page run-detail view remains (the `data-view="detail"` page branch is retired; the shipped detail renderer moves into the overlay rather than being copied). The overlay head carries the `Runs ›` page breadcrumb naming the page it sits over (not a link), the run key and title, and a `Close` control labelled `Close`; opening moves focus into the overlay, Tab stays inside it (focus trap), and closing restores focus to the opening control when still present.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-detail.sh
- **AC2.** Close, Esc, and the browser Back return to the same list, view mode, filter, and scroll position, with the opened row still selected. Opening from a click writes exactly one history entry for the run path (`/runs/<id>`, or `/runs/<id>/output` or `/runs/<id>/events` when the opener names a tab) so browser Back closes the overlay and restores the prior entry (the same Runs mode/filter/scroll/selection, or the source page named by AC3); Close and Esc take the same history-back path when the page has a prior in-page entry, and on a cold deep link (no prior entry) they close in place by replacing the run path with `/runs?view=list` via `history.replaceState` — no extra history entry, Runs list mode up, opened row selected. Switching tabs writes no history and changes no URL; Close, Esc, Back, and tab switches never reload the page or reset the Runs state. Run a ticket layered above the overlay closes first on Esc (and the overlay stays).  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-detail.sh
- **AC3.** Every run-opening control — Needs you (`Open run`), Chat run chips, Today ship/decision rows, the Run a ticket toast's `Open run` (output tab), the phone card, and Runs rows/cards/lanes — opens this same overlay over the Runs page. Opening from a non-Runs page lands on Runs in list mode with the overlay open; the source page's selection and scroll are preserved, and Close, Esc, and Back return to the page the click came from (the source entry) rather than to Runs; Today's ship and decision rows open the overlay on the `journal` tab (JOURNEY §3), the toast's `Open run` on the `output` tab, and every other opener on `overview`. Opening from Runs keeps the current Runs view mode, filter, and scroll.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-detail.sh
- **AC4.** The overlay carries one five-tab strip in this order — `overview`, `output`, `stages`, `journal`, `decisions` — marked `data-region="run-detail-tabs"` and exposed as tabs (`role="tablist"` / `role="tab"` with the chosen tab `aria-selected="true"`). Activating a tab switches its panel in place with no navigation, page load, URL change, or history entry; only one tab panel shows at a time; the overlay head, tabs, and action row stay in place across tab switches.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-detail.sh
- **AC5.** Every tab renders from served reads and invents nothing: `overview` shows the run's content (why it stopped, premise, state/facts, steer/answer note, earlier attempts, helpers, options, and the action row) from `GET /v1/runs/{run}`; `output` shows the bounded transcript tail/stream and steer form from `GET /v1/runs/{run}/output` and `/output/stream`; `stages` shows the run's lifecycle phases with their start and duration cut from the run's own journal phase records (same reading as the Runs timeline's phase segments; current phase open to now; no invented stages; explicit empty reading when none); `journal` shows the run's journal rows from `GET /v1/runs/{run}/events`; `decisions` shows the run's decision-cards from the served decisions read (AC6) with gate, decision, decided_by, blocking_condition, rationale, and timestamp, and an explicit empty reading when the run has none. An unknown run renders the existing `Run not found` state inside the overlay; an unreadable read renders its refusal in the overlay status region.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-detail.sh
- **AC6.** chiefd serves the decisions tab's cards read-only at `GET /v1/runs/{run}/decisions` as `{run_id, decisions}`, each card carrying the SPEC-033 fields `ts`, `gate`, `decision`, `decided_by`, `blocking_condition`, `rationale`, and `actor`, filtered to the requested run id from the ticket's decision-card ledger set through the existing `cardLedgerPaths`/`foldLedgerCards` walk (extended, not duplicated); a missing or unreadable ledger or corrupt line answers 200 with an empty list, an unsafe ticket id or unknown run answers the API's typed 4xx, and the read writes no journal row or ledger line.  
  Verify: bash control-plane/test.sh
- **AC7.** The action row renders the four ticket verbs Answer, Stop, Resume, and Suspend in the mockup's order (and retains the shipped Retry as the fifth verb per SCOPE-Q-2); the verbs the run's state, host, and retry budget allow are present and enabled, and disallowed verbs are hidden or shown visibly disabled with at most one short reason line for the remainder — never the same reason sentence repeated once per verb, and none when the state already makes the row clear (`no resume route` when the host lacks the resume route, `no retries left` at a spent budget, `the run's state is not settled yet` only once before the detail read lands, `<verb> is not valid from <state>` otherwise). Enabled verbs post the existing `/v1/runs/{run}/<verb>` endpoints through the shipped gate. Answer moves focus to the overlay's answer/steer note and posts nothing. A refusal renders verbatim in the overlay status region; the overlay stays open, re-reads the run in place, and the Runs list behind keeps its state. This amends CDT-811 AC2: a running run's Resume is rendered disabled with its reason rather than omitted; on a completed run `Stop run` is not enabled.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-detail.sh
- **AC8.** Deep links keep working and no removed route goes dead: `/runs/<id>`, `/runs/<id>/output`, and `/runs/<id>/events` answer 200 and land on Runs in list mode with the overlay open on the `overview`, `output`, and `journal` tabs respectively (cold load and refresh included, with the opened row selected); an unknown run answers 200 with the overlay's `Run not found` state; every old redirect (`/`, `/board`, `/timeline`, `/console`, `/route`, `/summary`, `/triage`, `/kanban`) keeps its CDT-867/868/869 home through `history.replaceState`, and a path outside the route table still answers 404. No route paints a full-page run detail or a second run-detail page.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-detail.sh
- **AC9.** The output tab's scrollbar paints from the theme tokens in both themes (folds CDT-817): the output tab's scrollable surface (the session output pane and the tab's scroll container) defines `::-webkit-scrollbar` track and thumb and `scrollbar-color` from chief-linear tokens for light and dark, so dark mode paints no white or light track and light mode paints no dark track; no scrollbar colour literal sits outside `docs/mockups/chief-linear/ui.css`.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-detail.sh
- **AC10.** The overlay, dimmed scrim, tabs, action row, disabled-verb reason, and output scrollbar use the chief-linear token palette only: every colour literal is one of the values in `docs/mockups/chief-linear/ui.css`, no colour literal sits outside it, colour appears only in status icons, and both light and dark styles are defined for the overlay, its tabs, and its action states.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-detail.sh
- **AC11.** Every view this ticket changes is rendered in light and dark at 1440 × 900 desktop with the pinned `chief-conformance:cdt-714` image through `/home/devteam/bin/docker` (`DOCKER_HOST=unix:///run/user/2000/docker.sock`): the overlay on each of the five tabs (`overview`, `output`, `stages`, `journal`, `decisions`) plus a disabled-verb state showing a disabled verb and its visible reason — 12 PNGs under `/tmp/CDT-870-renders/`, no render in the repo; each light/dark pair differs by `md5sum`; every PNG is checked only by `file`, size, IHDR dimensions, and `md5sum`, never by opening or reading the image.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-run-detail.sh
- **AC12.** The Go suite passes with shipped-markup pins and conformance witnesses moved to the overlay markup, none loosened, and with the existing `/v1/runs` tests, action-gate tests, and route-contract tests green; the new lane `control-plane/cmd/chiefd/web/test-chief-run-detail.sh` is added to `control-plane/test.sh`'s lane list and proves AC1–AC11.  
  Verify: bash control-plane/test.sh
- **AC13.** [process] Render review gate: once the implementation and renders are on the branch, the run halts with the PNG paths and light/dark md5 pairs for driver review and does not release before the driver relays the operator's approval or rework as a correction; on correction it changes what the correction names, re-renders, and halts again. A gate halt ends the turn awaiting a driver correction; the run never writes a decision-card with `decided_by: operator` or actor `claude-opus-driver` itself, a card recording a driver correction uses actor `claude-opus-driver` and `decided_by: operator`, a gate autopilot passes stays `decided_by: auto`, and no card uses `decided_by: user`.
- **AC14.** [process] Release fold: after approval, released as one patch with `/release`; no run journal, `.db` file, or render is committed, and no `/epic` or Linear project, ticket, or build child is created.

### CDT-871

- **AC1.** Needs you lists the open halts, most urgent first: the inbox row set is the served `GET /v1/runs` rows carrying `needs_operator: true` (the same `waitsOnOperator` reading the count uses — no second data source and no copied rule), in the page's one urgency order (`sortRuns`: the Needs you group first, newest journal event first inside it, run id code-point tie-break), and the count in the page header, the rail badge, and the phone badge equals the inbox length. `GET /v1/halts` is not the inbox source (it carries no run state and no open/closed reading).  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-needs.sh
- **AC2.** A halt row opens its card on the same page, right of the inbox, with no navigation, page load, or history entry: the card shows the halt's reason (`halt.reason`), gate (`halt.gate`), blocking condition (`halt.blocking_condition`, served parsed from the `bc=` token of `halt.detail` — an explicit absence reading when the halt carries none), seq (`halt.seq`), and the run's state (`state`, with the suspension/slot-released reading where present); the opened row is marked selected, the inbox scroll does not move, and `Esc` clears the card's selection without leaving the page. `GET /v1/runs` and `GET /v1/runs/{run}` serve `halt.blocking_condition` parsed by the one `workflowHaltQuestionRE` detail reader (extended, not duplicated); an unknown run still answers the typed 404.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-needs.sh
- **AC3.** "What is running" is one summary line on the page — the live counts (running, suspended, done today) derived from the served rows — carrying one link to `/runs?view=list` (`Open Runs`), not a second runs list: the page carries no `data-region="runs-list"` and no run list besides the inbox's halt rows.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-needs.sh
- **AC4.** The card's answer box takes text and a verb (Resume, Rework, Stop), and Answer posts `{"text": "<ruling>", "verb": "resume"|"rework"|"stop"}` to a new chiefd write `POST /v1/runs/{run}/answer`: chiefd refuses an empty or whitespace-only text or a verb outside the closed set with a typed 400, an unknown run with a typed 404, and a run that is not an open halt (`needs_operator` true with a served halt) with a typed 409, writing no card and no journal row on any refusal. On success (202) chiefd journals the answer as the run's correction (`agent.steer` intent row — resuming a parked `workflow_halt` through the shipped correction path), appends one decision-card to the ticket's ledger through the one writer `skills/autopilot/append-card.sh` with `gate` = the halt's gate, `decision` mapped from the verb (`resume` → the gate's clean answer: `proceed` at `scope-confirm`, `approve` at `plan-approve`, `pr` at `ship-choice`; `rework` → `rework`; `stop` → `halt`), `decided_by: operator`, `blocking_condition: null`, `rationale` = the text, and `correction_seq` = the seq of that journaled `agent.steer` intent row (CDT-854 AC1's link law), and applies the verb — resume and rework resume the run, stop lands the stop verb — returning the card's seq and the run's new state. A raw-JSON ledger write stays forbidden; no card is ever written with `decided_by: user`.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-needs.sh
- **AC5.** After a successful answer the halt leaves the inbox, the count drops by one in the page header and both rail/phone badges, and the next halt in urgency order is selected; the page scroll and the inbox scroll do not move, no page reload occurs, and no history entry is written. When the answered halt was the last one the inbox renders its explicit empty reading and the count is 0 with the badges hidden. A refused answer leaves the row, the count, and the selection unchanged and renders the API's typed refusal verbatim in the card's status region.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-needs.sh
- **AC6.** Open run on the card opens the shipped CDT-870 run-detail overlay over Runs through the one `openDetail` seam; Close, `Esc`, and the browser Back return to Needs you with the same selected halt and inbox scroll preserved. No `/runs/<id>` page navigation replaces Needs you.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-needs.sh
- **AC7.** Route and deep-link contract holds: `/needs` answers 200 and lands on Needs you, `/triage` keeps its `history.replaceState` redirect to `/needs` (no history entry, no redirect loop), and no route is removed by this ticket; `/v1/halts` and `/v1/runs` keep their shipped shapes (the answer endpoint is the only added fetch target), `/v1/*` and `/static/*` keep their typed refusals, and a path outside the route table still answers 404.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-needs.sh
- **AC8.** The Needs-you page, its halt rows, its card, and its answer box use the chief-linear token palette only: every colour literal is one of the values in `docs/mockups/chief-linear/ui.css`, no colour literal sits outside it, colour appears only in status icons, and both light and dark styles are defined for the inbox, the card, the answer box, and the "What is running" line.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-needs.sh
- **AC9.** Each view this ticket changes — the inbox with a selected halt, the empty inbox, and the after-answer state — is rendered in light and dark at 1440 × 900 desktop with the pinned `chief-conformance:cdt-714` image through `/home/devteam/bin/docker` (`DOCKER_HOST=unix:///run/user/2000/docker.sock`): 6 PNGs under `/tmp/CDT-871-renders/`, no render in the repo; each light/dark pair differs by `md5sum`; every PNG is checked only by `file`, size, IHDR dimensions, and `md5sum`, never by opening or reading the image.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-needs.sh
- **AC10.** The Go suite passes with shipped-markup pins and conformance witnesses moved to the Needs-you markup, none loosened, and with the `/v1/runs` and `/v1/halts` contract tests green; the new lane `control-plane/cmd/chiefd/web/test-chief-needs.sh` is added to `control-plane/test.sh`'s lane list and proves AC1–AC9.  
  Verify: bash control-plane/test.sh
- **AC11.** [process] Render review gate: once the implementation and renders are on the branch, the run halts with the PNG paths and light/dark md5 pairs for driver review and does not release before the driver relays the operator's approval or rework as a correction; on correction it changes what the correction names, re-renders, and halts again. A gate halt ends the turn awaiting a driver correction; the run never writes a decision-card with `decided_by: operator` or actor `claude-opus-driver` itself, a card recording a driver correction uses actor `claude-opus-driver` and `decided_by: operator`, a gate autopilot passes stays `decided_by: auto`, and no card uses `decided_by: user`.
- **AC12.** [process] Release fold: after approval, released as one patch with `/release`; no run journal, `.db` file, or render is committed, and no `/epic` or Linear project, ticket, or build child is created.

### CDT-872

- **AC1.** Chat keeps its thread (`#thread`), its composer, and inline run chips: every run reference in the thread and in the right-hand context column is a run chip that opens the shipped CDT-870 run detail overlay over Runs through the one `openDetail` seam, with Close, `Esc`, and Back returning to the Chat page with the thread and its scroll position. The right-hand runs rail is gone: `#chat-runs`, its `Runs` head, `#chat-run-list`, and `renderChatRuns` are removed, Chat carries no `data-region="runs-list"` and no per-run list rows, and the right-hand column carries the thread's mentioned-run chips and node facts per `docs/mockups/chief-journey/chat.html`.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-chat-today.sh
- **AC2.** Today (`/today`) is a digest page with no runs list: it renders the day's four counts — halted, resumed, shipped, and suspended — derived from the served journal rows (no hardcoded figure), the decisions answered today with the decision verb, the ships that landed today with their versions, the halts still open, and a `Working now` stanza. The day's decision cards ride the digest read `GET /v1/runs?digest=today` — the only read that carries them; the plain board read stays byte-for-byte what it was and pays no ledger walk, and the Today view takes the gated read on its cadence and on its view switch. Each decision row shows the run id, the card's gate, its decision verb, `decided_by`, and the time, from the served decision-card ledger read; each ship row shows the ticket's shipped version read from the release commit subject on master that names the ticket (the existing master-log reader, extended to return the version token; the row keeps its place with no version cell when none names it) with the ticket id and title, and the release commit's own stamp (`shipped_ts`) as its time — the ship day the record dates, with no day filter invented in the page for a ship the record dates nowhere; each open-halt row shows the run id, the halt reason and gate, and the state reading, from the served `needs_operator` rows. The digest reads one zone, the record's UTC, so the day bucket, the four counts, and every row clock agree with `chief/digest.go`. The page carries no `data-region="runs-list"`, no runs-list container, and no phone runs list (`#summary-runlist` removed); its sections follow `docs/mockups/chief-journey/today.html` — `Needs an answer`, `Decisions answered today`, `Ships that landed`, `Working now`. The staged conformance window records no decision card and no ship, so its Today render is measured on the day's counts from its own lifecycle rows and on the two absence readings named in words; the decision row's words, the ship row's version cell, the day rule, and the served gate are enforced by the Go lane over chief's served fixture.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-chat-today.sh
- **AC3.** Today links into runs: a ship row or a decision row opens that run's CDT-870 run detail overlay over Runs on its `journal` tab (`openDetail(runID, "events")`), with Close, `Esc`, and Back returning to the Today digest and its scroll position; an open-halt row opens Needs you (`/needs`) with that halt selected (its inbox row marked selected and its card open); the header's `Open the halts` control links to `/needs`, and the `Working now` stanza links to `/runs?view=timeline`. No Today row opens a full-page run detail, and no Today row paints a runs list.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-chat-today.sh
- **AC4.** At 390 px wide (`body[data-screen="mobile"]`), the rail becomes one fixed bottom rail on every phone page carrying the rail's same four items in order — Needs you, Runs, Chat, Today — with the current item `aria-current="page"`; the old phone glass menu (`#mobile-nav`, `#mobile-nav-menu`, `.mobile-nav-item`) is removed. The run detail at 390 px is a bottom sheet over the dimmed, still-rendered Runs list (the list and its selected row stay behind, Runs current in the bottom rail) with the same five tabs, action row, and run content, and a visible `‹ Runs` link in the sheet head (an anchor to `/runs`, the phone twin of Close) that closes the sheet and returns to the same Runs list, view mode, filter, scroll position, and selected row, matching Close, `Esc`, and Back.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-chat-today.sh
- **AC5.** At 390 px wide, Needs you renders the phone layout of `docs/mockups/chief-journey/phone-needs.html`: the phone head (`Needs you`, the open-halt count, the node chip), one card per open halt with its run key, age, state, title, reason, gate and blocking condition, and the Answer, Resume, and Stop verbs the halt allows, one "what is running" strip linking to `/runs` (`Runs ›`), the fixed bottom rail above the full-width `Run a ticket` bar, and no desktop inbox column. A phone halt card's Answer, Resume, and Stop route through the shipped Needs-you answer path and the shipped verb path; a phone run link opens the run-detail sheet over Runs.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-chat-today.sh
- **AC6.** Routes and deep links hold: `/chat`, `/today`, `/needs`, and `/runs` (list, board, and timeline modes) answer 200 and land on their page, `/summary` keeps its in-place `history.replaceState` redirect to `/today`, `/needs` and `/triage` keep their home, the old redirects (`/`, `/board`, `/timeline`, `/console`, `/route`, `/kanban`) keep their targets, `/runs/<id>`, `/runs/<id>/output`, and `/runs/<id>/events` still answer 200 and open the overlay on the named tab, `/v1/*` and `/static/*` keep their handlers, and a path outside the route table still answers 404. No route is removed by this ticket and no new route is added.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-chat-today.sh
- **AC7.** The Chat page, the Today page, the phone bottom rail, the phone Needs-you page, and the phone run-detail sheet use the chief-linear token palette only: every colour literal is one of the values in `docs/mockups/chief-linear/ui.css`, no colour literal sits outside it, colour appears only in status icons, and both light and dark styles are defined for each surface.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-chat-today.sh
- **AC8.** Each view this ticket changes — Chat and Today at 1440 × 900 desktop, phone Needs you and phone run detail at 390 × 844 — is rendered in light and dark with the pinned `chief-conformance:cdt-714` image through `/home/devteam/bin/docker` (`DOCKER_HOST=unix:///run/user/2000/docker.sock`): 8 PNGs under `/tmp/CDT-872-renders/`, no render in the repo; each light/dark pair differs by `md5sum`; every PNG is checked only by `file`, size, IHDR dimensions, and `md5sum`, never by opening or reading the image.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-chat-today.sh
- **AC9.** The Go suite passes with shipped-markup pins and conformance witnesses moved to the Chat, Today, and phone markup, none loosened, and with the existing route-contract and `/v1/runs` tests green; the new lane `control-plane/cmd/chiefd/web/test-chief-chat-today.sh` is added to `control-plane/test.sh`'s lane list and proves AC1–AC8; the existing chief lanes stay green.  
  Verify: bash control-plane/test.sh
- **AC10.** Scope is this ticket's surfaces only: Chat drops its runs rail, Today becomes the digest, and phone gets the bottom rail, phone Needs you, and the run-detail sheet; run detail stays the one full-width overlay (`run-detail-overlay.html`) and Run a ticket stays the one dialog (`run-ticket-dialog.html`), with no `run-detail-panel` or `run-ticket-bar` surface built, and no sibling CDT-864 ticket's surface, route, or page is added.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-chat-today.sh
- **AC11.** [process] Render review gate: once the implementation and renders are on the branch, the run halts with the PNG paths and light/dark md5 pairs for driver review and does not release before the driver relays the operator's approval or rework as a correction; on correction it changes what the correction names, re-renders, and halts again. A gate halt ends the turn awaiting a driver correction; the run never writes a decision-card with `decided_by: operator` or actor `claude-opus-driver` itself, a card recording a driver correction uses actor `claude-opus-driver` and `decided_by: operator`, a gate autopilot passes stays `decided_by: auto`, and no card uses `decided_by: user`.
- **AC12.** [process] Release fold: after approval, released as one patch with `/release`; no run journal, `.db` file, or render is committed; renders live under `/tmp/CDT-872-renders/`, never in the repo; and no `/epic` or Linear project, ticket, or build child is created (no sibling CDT-864 ticket is started).

### CDT-890

- **AC1.** `control-plane/cmd/chiefd/web/style.css` defines the design tokens in its token blocks (`:root` light, `body.dark` dark): the type tokens `--t-meta` (11 px/16 px, weight 500), `--t-small` (12 px/16 px, weight 400), `--t-body` (13 px/20 px, weight 400; weight 500 only for emphasis), `--t-title` (15 px/22 px, weight 600), and `--t-display` (20 px/28 px, weight 600); the space tokens `--s-1` 4 px, `--s-2` 8 px, `--s-3` 12 px, `--s-4` 16 px, `--s-6` 24 px, and `--s-8` 32 px; control tokens for the 28 px control, 24 px compact segment/chip, 16 px icon, 48 px page header and brand row, 40 px Runs toolbar, and 36 px list row; radius tokens for 4 px chips and badges, 6 px controls, 8 px cards and panels, and 12 px dialogs and overlays; and the border tokens `--line` (`#ebebee` light, `#222226` dark) and `--line-subtle` (`#e2e2e6` light, `#2c2c31` dark). Every colour token is defined for light and dark with the chief-linear `docs/mockups/chief-linear/ui.css` palette values, status colour appears only in status icons, and one accent token (`#1c1c1f` light, `#ececef` dark) carries the primary action fill and the focus ring; the sheet holds exactly 5 distinct font sizes (11, 12, 13, 15, 20 px), 4 line-heights (16, 20, 22, 28 px), and 3 weights (400, 500, 600), uses a space token for every padding, gap, and margin, 36 px for list rows, `--s-3` (12 px) for card and panel padding, `--s-6` (24 px) for page gutters, and 1 px borders from `--line` or `--line-subtle` only.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-design-system.sh
- **AC2.** A CSS lint in the design-system lane (`control-plane/cmd/chiefd/web/test-chief-design-system.sh`) reads `style.css` and fails when any rule outside the token blocks carries a raw `px`, `rem`, or `em` value other than `0` or a `1px` border width (media-query preludes exempt), when any `font-size`, `line-height`, `padding`, `gap`, `margin`, `height`, or `border-radius` declaration is not a `var(--…)` token (the keywords `0`, `auto`, `none`, `inherit`, and `100%` allowed), when any colour literal sits outside the token blocks, when the token blocks lack a required token or lack a light or dark value, or when the sheet names more than 5 distinct font sizes; its self-test feeds a raw-pixel rule and an off-token sizing rule and observes each failure.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-design-system.sh
- **AC3.** The geometry lane (`control-plane/cmd/chiefd/web/conformance/check-geometry.sh`, extending `conformance/geometry.js` and the desktop frame set to a true 1440 × 900 frame beside the 1280 × 820 frame) measures the staged built DOM on Runs (list), Needs you, Chat, and Today in light and dark at 1440 × 900 and 1280 × 820, emits rows, and exits 1 on any FAIL: the page header and sidebar brand row are each 48 px tall and their bottom edges sit within 0.5 px; every visible header and toolbar child's vertical centre is within 0.5 px of its row centre; every header and toolbar control is 28 px tall (segments and chips 24 px, ±0.5 px); the header title, the toolbar's first control, and the Runs list's first column share one x (±0.5 px); on Needs you, Chat, and Today the header title and the first content column share one x (±0.5 px); and no header or toolbar element has `scrollWidth > clientWidth`. Existing rail, horizontal-scroll, board-row-order, and phone rows stay in place and pass with expected values rebased to this system (36 px list rows, 20 px body line-height, 48 px header); list rows and card headers centre their visible children within 0.5 px and neighbouring text columns share a baseline (±0.5 px); and a geometry self-test proves every new failure row fires on a synthetic violating page (the lane runs this gate and its self-test only with `CHIEF_DS_GEOMETRY=1`, its default off, and the smoke job's `chief-conformance` step runs the gate directly).  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-design-system.sh
- **AC4.** Header and page chrome: on every top-level page (`/needs`, `/runs` in list, board, and timeline modes, `/chat`, `/today`) row 1 is the page title with its count immediately after it in muted `--t-meta` (Needs you: open-halt count; Runs: visible row count of the current state switch and Filter-menu filters; Today: open-halt count when any; Chat: title alone) and, on the right, the 28 px primary `Run a ticket` control with its `⌘K` hint. No breadcrumb renders on a top-level page; a breadcrumb renders only in a drill-down and points to its real parent. Runs alone carries row 2, a 40 px toolbar: the view switch (List / Board / Timeline) and the state switch (All / Active / Done) in one 24 px segmented style, and on the right one 28 px Filter menu trigger whose menu holds host and workflow (and any later run filter); active filters render as 24 px removable chips and removing a chip clears that filter; no select box sits in the header or toolbar. The status line (`date · N runs · node · chiefd up …`), the Needs-you `Now:` strip (counts plus its `Open Runs` link), and the version line leave the header rows and sit in the sidebar footer, left-aligned with the brand text and muted; the sidebar brand row is 48 px and no longer carries the version line. Today keeps `Open the halts` as a secondary 28 px header control and moves its day line to the footer status block; Chat's sub line is a muted `--t-meta` page subline, not a control. No header or toolbar label is cut at 1280 px or wider; below 1280 px toolbars wrap or fold into the Filter menu without cutting labels (only long run titles in rows may truncate).  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-design-system.sh
- **AC5.** Whole app on the system: every existing page and panel (rail, Needs you, Runs list, Runs board, Runs timeline, run detail overlay, Run a ticket dialog, Chat, Today, phone layout) renders with only the design tokens: 4 px-grid spacing, 28 px controls (24 px segments and chips), 16 px icons centred in their boxes, 48 px page header and brand row, 36 px list rows, 12 px card and panel padding, 24 px page gutters, radii 4/6/8/12, and 1 px `--line` / `--line-subtle` borders; no page keeps its own font size, spacing, control height, radius, border, or colour literal; light and dark styles are defined for every surface; labels are not cut in the 390 px phone layout; a computed-DOM token check passes on every named page and panel at 1440 px and 390 px, and the CSS lint passes the whole sheet (the computed-DOM audit runs in the geometry gate, so the lane answers it with `CHIEF_DS_GEOMETRY=1`). When the whole-app pass exceeds one patch, the tokens, lint, geometry gate, and header ship first and the remaining pages are listed in the final report.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-design-system.sh
- **AC6.** Renders for approval: under `/tmp/CDT-890-renders/` (never the repo), rendered with the pinned `chief-conformance:cdt-714` image through `/home/devteam/bin/docker` (`DOCKER_HOST=unix:///run/user/2000/docker.sock`) through the existing capture lane (`CHIEF_SHELL_RENDERS_DIR`, `conformance/stage.sh render`, `test-shots-lib.sh`, `test-chief-shell.sh` render path), the after-set holds every desktop view (Needs you, Runs list, Runs board, Runs timeline, run detail overlay, Run a ticket dialog, Chat, Today; the rail appears in every desktop view) in light and dark at 1440 × 900 and 1280 × 820 and the phone views (Needs you, Runs list, Chat, Today, run detail sheet, Run a ticket dialog) in light and dark at 390 × 844, and the before-set holds the same views rendered from the branch baseline (`git merge-base HEAD master`, `bbedcbf4`; `CHIEF_DS_BASELINE` overrides; absent baseline fails closed). Each PNG is checked only by `file`, byte size, IHDR dimensions, and `md5sum`; every light/dark pair differs by `md5sum`; every after PNG differs from its before counterpart; no PNG is in the repo.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-design-system.sh
- **AC7.** [post-deploy: the driver verifies after release] The live Chief matches the approved renders: the deployed `style.css`, `index.html`, and `app.js` serve the same tokens, header, and geometry approved at the render halt; live Runs, Needs you, Chat, and Today render with no cut label at 1440 px and 1280 px wide and keep the 48 px header, 28 px controls, and aligned columns.
- **AC8.** The Go suite passes with shipped-markup pins and conformance witnesses moved to the redesigned header and token markup, none loosened, and with the existing Chief lanes (`test-chief-shell.sh`, `test-chief-runs.sh`, `test-chief-run-ticket.sh`, `test-chief-run-detail.sh`, `test-chief-needs.sh`, `test-chief-chat-today.sh`) green; the new lane `control-plane/cmd/chiefd/web/test-chief-design-system.sh` is added to `control-plane/test.sh`'s `LANES` list and proves AC1–AC6 and AC9; `conformance/check-geometry.sh` stays wired in the smoke `chief-conformance` job and its measured rows are green.  
  Verify: bash control-plane/test.sh
- **AC9.** Scope and navigation boundary: the page model and journeys stay `docs/mockups/chief-journey/JOURNEY.md`'s (no route added or removed, no page renamed; `/`, `/needs`, `/triage`, `/runs` in list/board/timeline modes, `/chat`, `/today`, `/summary`, `/runs/<id>`, `/runs/<id>/output`, and `/runs/<id>/events` keep their homes and targets), and the ticket changes only the visual system (tokens, CSS lint, geometry gate, header layout); no sibling CDT-864 ticket's page or surface is added and no new `/v1` read or write is added. When the whole-app pass exceeds one patch, the migrated pages are proven and the remaining pages are listed in the final report.  
  Verify: bash control-plane/test.sh
- **AC10.** [process] Render review gate: once the implementation and renders are on the branch, the run halts with the PNG paths and light/dark md5 pairs for driver review and does not release before the driver relays the operator's approval or rework as a correction; on correction it changes what the correction names, re-renders, and halts again. A gate halt ends the turn awaiting a driver correction; the run never writes a decision-card with `decided_by: operator` or actor `claude-opus-driver` itself, a card recording a driver correction uses actor `claude-opus-driver` and `decided_by: operator`, a gate autopilot passes stays `decided_by: auto`, and no card uses `decided_by: user`.
- **AC11.** [process] Release fold: after approval, released as one patch with `/release` and a subject ending `(CDT-890)`; no run journal, `.db` file, or render is committed, renders live under `/tmp/CDT-890-renders/`, never in the repo, no file whose name is shell or SQL text is staged, and no `/epic` or Linear project, ticket, or build child is created.

### CDT-910

- **AC1.** The `chief-chat-today` lane passes against the shipped stamp read: `control-plane/cmd/chiefd/web/test-chief-chat-today.sh` AC2 pins the stamp format (`--format=%H%x09%cI%x09%s`) in `masterLogOf` (`control-plane/chief/ship.go`), where CDT-906 moved it, and keeps a pin that `readMasterLog` delegates to `masterLogOf`; the existing `releaseStamp` pin (`journal.FormatTS(t)`) stays. The production read is unchanged (`readMasterLog` → `masterLogOf` → `git log --format=%H%x09%cI%x09%s`), so Today's ship row still shows the release commit's committer stamp (`%cI`) converted to the record's UTC; the stamp read was not lost.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-chat-today.sh
- **AC2.** `bash control-plane/test.sh` exits 0 on master with every lane reporting 0 failures — the Go lane and all seven shell lanes, including `test-chief-chat-today.sh`.  
  Verify: bash control-plane/test.sh
- **AC3.** [process] CI answer recorded on the ticket: `.github/workflows/smoke.yml`'s `control-plane` job runs only `go build ./... && go vet ./... && go test ./...` inside the G-02 image (10-minute timeout) and never runs `control-plane/test.sh` or `test-chief-chat-today.sh`; the ticket then either has that job run `control-plane/test.sh` within the job's timeout with every lane green, or states the concrete reason it cannot fit (the shell lanes need the pinned `chief-conformance:cdt-714` container and Go toolchain, which the G-02 `docker run` step does not provide) with `smoke.yml` unchanged.
- **AC4.** Scope boundary: the only changed file is `control-plane/cmd/chiefd/web/test-chief-chat-today.sh`; `control-plane/chief/ship.go`, `app.js`, `index.html`, `style.css`, and the other chief lanes are unchanged, and no render is produced.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-chat-today.sh
- **AC5.** [process] Release fold: released as one patch with `/release` and a subject ending `(CDT-910)`; no run journal, `.db` file, or render is committed; no `/epic` or Linear project, ticket, or build child is created; a gate autopilot passes stays `decided_by: auto`, a card recording a driver correction uses actor `claude-opus-driver` and `decided_by: operator`, and no card uses `decided_by: user`.

## Scope notes

- Filed ACs 1–8 map as: AC1 → AC1, AC2; AC2 → AC3, AC4; AC3 → AC5; AC4 → AC6;
  AC5 → AC7; AC6 → AC8; AC7 → AC14 ([process]); AC8 → AC13 ([process]).
- Added ACs close gaps the deliverables imply: AC9 (index.html linkage), AC10
  (render path), AC11 (content fidelity), AC12 (design-only diff scope).
- AC14 carries the read-only provenance of the live data and the commit
  hygiene (no journal, `.db`, or foreign render committed) with the release
  fold.
- Operator answers 1–12 resolve intake; AC1 and AC3–AC5 bind them. Phone frame
  size is pinned to 390 × 844, matching the chief-linear phone mockups.
- The verification suite `docs/mockups/chief-journey/test-journey-mockups.sh`
  is committed with the mockups (ACs carry its Verify line); it reads the
  committed files only, writes nothing outside `$TMPDIR`, and starts no
  container or network call.
- CDT-870 filed ACs 1–8 map as: AC1 → AC1; AC2 → AC2, AC3; AC3 → AC4–AC6;
  AC4 → AC7; AC5 → AC8; AC6 → AC3; AC7 → AC9; AC8 → AC11. Added ACs close
  gaps the ticket implies: AC2 (history semantics for open/close/back), AC3
  (every run opener including Today's journal tab, the toast's output tab, and
  the phone card), AC6 (read-only decisions read since no `/v1` read serves
  decision cards today), AC10 (token-only light/dark), AC12 (Go pins and lane
  wiring). AC7 amends CDT-811 AC2 and retains Retry per SCOPE-Q-2. AC9 folds
  CDT-817.
- CDT-871 filed ACs 1–6 map as: AC1 → AC1, AC2; AC2 → AC4; AC3 → AC5;
  AC4 → AC3; AC5 → AC6; AC6 → AC9. Added ACs close gaps the ticket implies:
  AC2 (served `halt.blocking_condition`), AC4 (the `POST /v1/runs/{run}/answer`
  contract, decision-card mapping, and correction link), AC5 (count/selection/
  scroll and refusal state), AC7 (route/deep-link), AC8 (token-only light/
  dark), AC10 (Go pins and lane wiring). Scope question SCOPE-Q-1: the chiefd
  write endpoint is new — no `/v1` write answers a halt today; the contract
  pins it.
- CDT-872 filed ACs 1–5 map as: AC1 → AC1; AC2 → AC2; AC3 → AC3; AC4 → AC4,
  AC5; AC5 → AC8. Added ACs close gaps the ticket implies: AC5 (the phone
  Needs-you layout the phone render names), AC6 (route/deep-link contract),
  AC7 (token-only light/dark), AC9 (Go pins and lane wiring), AC10 (Option B
  scope boundary). Operator answers 1–10 bind: option B only (AC10), chief-
  linear tokens (AC7), light/dark renders and bytes-only checks (AC8),
  removed route/deep links (AC6), patch release (AC12), decision-card
  provenance (AC11), no journal/`.db`/render committed (AC12), and the render
  review halt (AC11). Scope answers: SCOPE-Q-1 (Today's digest reads served
  rows, events, decision-card ledgers, and the master-log commit subject for
  the shipped version — no hardcoded figure or version); SCOPE-Q-2 (an
  open-halt row selects that halt and lands on `/needs`, no new route);
  SCOPE-Q-3 (phone layout is the bottom rail, phone Needs you, and the
  run-detail sheet; 8 desktop/phone PNGs); SCOPE-Q-4 (`Verify:` names
  `control-plane/cmd/chiefd/web/test-chief-chat-today.sh` until the lane
  lands).
- CDT-890 filed ACs 1–6 map as: AC1 → AC1, AC2; AC2 → AC3; AC3 → AC4;
  AC4 → AC5; AC5 → AC6, AC10; AC6 → AC7. Added ACs close gaps the ticket
  implies: AC2 (the CSS lint split out with its self-test), AC8 (Go pins,
  existing Chief lanes, lane wiring, and the smoke geometry job), AC9
  (scope and navigation boundary), AC10 (render review gate), AC11 (release
  fold). Operator answers 1–10 bind: this ticket only, no new Linear
  project or ticket (AC9, AC11), patch release with `/release` (AC11),
  decision-card provenance (AC10), no journal/`.db`/render/shell-or-SQL
  file committed (AC11), renders under `/tmp/CDT-890-renders/` through the
  existing lane for every AC6 view before and after, light and dark, 1440
  and 1280 plus phone (AC6), halt with PNG paths for driver review before
  ship and operator approval after the driver (AC10), post-deploy AC7
  verified by the driver, and the whole-app fallback (AC5, AC9: tokens,
  lint, geometry gate, and header ship first, remaining pages named in the
  final report). Scope answers: SCOPE-Q-1 (`--line-subtle` is not in
  ui.css; define it with ui.css `--line2` values `#e2e2e6` light /
  `#2c2c31` dark, keep `--line` at ui.css `--line` values); SCOPE-Q-2
  (per-page title count: Needs you open-halt count, Runs visible row count
  under the active state and Filter-menu filters, Today open-halt count
  when any and `Open the halts` a plain 28 px link, Chat title alone);
  SCOPE-Q-3 (status line, `Now:` strip with `Open Runs`, and version line
  sit in the sidebar footer, left-aligned and muted; Today day line joins
  the status block; Chat sub line is a muted `--t-meta` page subline; phone
  keeps its running strip); SCOPE-Q-4 (Filter menu holds host and workflow
  and any later run filter; state switch stays a separate 24 px segmented
  control; active filters are 24 px removable chips clearing the filter; no
  selects); SCOPE-Q-5 (shared-x holds on Runs title/toolbar first
  control/list first column and on Needs you/Chat/Today title/first content
  column; Today's centered wrap becomes a `--s-6` left gutter); SCOPE-Q-6
  (geometry measures Runs list, Needs you, Chat, Today, light and dark,
  1440 × 900 and 1280 × 820 via a true 1440 frame plus the 1280 frame;
  existing rows rebased, none removed; phone stays 390); SCOPE-Q-7 (render
  set: desktop 8 views at 1440 × 900 and 1280 × 820, phone 6 views at
  390 × 844, before set from baseline `bbedcbf4` / `CHIEF_DS_BASELINE`,
  fail closed; bytes-only checks); SCOPE-Q-8 (lint exempts token blocks,
  media-query preludes, `0`, `1px` borders, and the keywords
  `0`/`auto`/`none`/`inherit`/`100%`; the Verify path names
  `control-plane/cmd/chiefd/web/test-chief-design-system.sh` until the lane
  lands, so `tools/spec-lint.sh` emits its M14(g) path WARN until then).
- CDT-910 filed ACs 1–3 map as: AC1 → AC1; AC2 → AC2; AC3 → AC3 ([process]),
  with AC4 (scope boundary: the lane file only) added to carry operator
  answer 1 and AC5 (release fold, [process]) closing the patch fold. Scope
  fact for AC3, observed 2026-12-24 on master: `.github/workflows/smoke.yml`
  has one `control-plane` job (10-minute timeout) that runs only
  `go build ./... && go vet ./... && go test ./...` inside the G-02 golang
  image and never runs `control-plane/test.sh` or any chief shell lane, which
  is why CI stayed green while the lane failed. Scope fact for AC1: the
  stamp format `--format=%H%x09%cI%x09%s` was not lost — CDT-906 moved it
  from `readMasterLog` into `masterLogOf`; `readMasterLog` calls
  `c.masterLogOf(ctx, root, ref)`, so the pin moves to that delegation plus
  `masterLogOf`'s format and no Go change is needed.

## MUST

- The deliverables MUST be exactly: `docs/mockups/chief-journey/JOURNEY.md`,
  the mockup HTML and PNG files under `docs/mockups/chief-journey/`, a render
  script under `docs/mockups/chief-journey/` (`render.sh`), and
  `docs/mockups/chief-journey/index.html`.
- JOURNEY.md MUST hold the four journeys step by step, the navigation model,
  the nine-route fate table with the fate vocabulary `stays` / `merges into
  <page>` / `view mode of <page>` / `panel on <page>`, and the CDT-787 child
  mapping; every departure from the CDT-864 proposal MUST carry its reason.
- Every mockup HTML MUST carry `data-mockup="<name>"`, mark the active rail item
  with `aria-current="page"`, show the page title, show a visible way back when
  the page is not home, and show its available actions. The run-detail mockup
  MUST be the panel open over the Runs list (the list still visible) with tabs
  overview, output, stages, journal, decisions and actions Answer, Stop, Resume,
  Suspend, and a Close control.
- The runs list region MUST carry `data-region="runs-list"` on Runs mockups
  only (the three Runs view modes and the run detail open over Runs); Needs
  you, Today, Chat, and Run a ticket MUST NOT carry it. No mockup may show the
  runs list on a second page.
- Every mockup HTML MUST link `../chief-linear/ui.css`; additional local CSS
  MUST use `var(--...)` chief-linear tokens only. Every colour literal in the
  new HTML/CSS MUST be a value present in `docs/mockups/chief-linear/ui.css`,
  and colour appears in status icons only. The chief-linear and chief-ui-canvas
  files MUST NOT be edited.
- Mockup data MUST be realistic and shaped like the live API (ticket id, state,
  phase, halt reason, host, model, workflow, stage, journal row); no lorem
  ipsum. Live reads MUST be GET-only on `/v1/runs`, `/v1/halts`, and one run's
  `/events`; never write to chiefd.
- PNGs MUST be rendered from the committed HTML through the project's headless
  Chromium path (`chief-conformance:cdt-714` or the chief-linear renderer) by
  the committed render script; desktop PNGs MUST be exactly 1440 × 900 and
  phone PNGs exactly 390 × 844; each screen MUST have a light and a dark PNG.
  Temp files MUST use `"${TMPDIR:-/tmp}"` or `mktemp`.
- `index.html` MUST link every mockup HTML and PNG in the directory.
- No file under `control-plane/` may change, and no process tracker may be
  staged.

## Test

- bash docs/mockups/chief-journey/test-journey-mockups.sh — the deterministic
  check for AC1–AC11: JOURNEY.md carries the four journeys, the navigation
  model, all nine route rows with legal fates, and the four CDT-787 child ids;
  every required mockup HTML and light/dark PNG exists; desktop PNGs are
  1440 × 900 and phone PNGs are 390 × 844 (PNG IHDR read without an image
  tool); each HTML links ../chief-linear/ui.css, carries
  `data-mockup`, an active rail marker, a title, a back affordance, and its
  actions; only Runs mockups carry `data-region="runs-list"`; every colour
  literal is in the token set parsed from ui.css; index.html links every mockup
  file; the render script names the sanctioned renderer; and no lorem ipsum or
  filler token appears.
- `bash control-plane/cmd/chiefd/web/test-chief-run-detail.sh` — the
  deterministic check for `### CDT-870` AC1–AC11: overlay markup, tabs, action
  row, history/back deep links, served decisions read, scrollbar tokens,
  token-only CSS, and the 12-PNG render set.
- `bash control-plane/cmd/chiefd/web/test-chief-chat-today.sh` — the
  deterministic check for `### CDT-872` AC1–AC10: Chat thread/inline chips and
  no runs rail, Today digest counts/sections/link targets and no runs list,
  phone bottom rail and run-detail sheet with `‹ Runs`, routes and deep links,
  token-only CSS, and the 8-PNG desktop/phone render set.
- `bash control-plane/cmd/chiefd/web/test-chief-design-system.sh` — the
  deterministic check for `### CDT-890` AC1–AC6 and AC9: the token blocks and
  the 5-font-size count, the CSS lint and its self-test, the geometry gate at
  1440 × 900 and 1280 × 820 in light and dark with its self-test, the header
  and footer rules, exact token-only computed DOM on every page and panel,
  and the before/after PNG set under `/tmp/CDT-890-renders/` (bytes only).
- `bash tools/spec-lint.sh` — spec format, TDD index, Covers paths, and the
  M14(g) AC grammar for `### CDT-865`.
- `bash tools/run-all-tests.sh` — the new suite is discovered and the repo
  suite pool stays green.

## Validation

- The PNG dimension check reads the IHDR chunk directly (od + awk), so an
  off-size or missing PNG fails without an image tool or a container.
- The colour check parses the token values from `docs/mockups/chief-linear/ui.css`
  at run time; a colour literal the design system does not own fails.
- The route-table check names every current route itself and fails on any
  missing row or fate outside the four accepted forms; the runs-list marker
  check fails when a non-Runs mockup carries `data-region="runs-list"`.
- The visual review and operator approval are human gates (AC13), not machine
  evidence; the suite proves structure and tokens only.
- The design-system lane's CSS-lint self-test and geometry self-test prove
  each new failure row fires on a synthetic violation; PNG readings check
  bytes only (`file`, size, IHDR, `md5sum`) and never open an image; the
  post-deploy live match (AC7) is the driver's check after release.

## Version History

| Date | Change |
|------|--------|
| 2026-12-17 | CDT-865: SPEC-056 Chief Journey — Operator Journeys, Navigation Model, and Page Mockups registered — index row (Status DRAFT). Scoped from CDT-864 (CDT-865): confirmed filed ACs 1–8, added AC9–AC12 (index linkage, render path, content fidelity, design-only scope), with read-only provenance and commit hygiene carried on AC14; phone frame pinned 390 × 844. Created as SPEC-056 on master baseline; renumber at the rebase if a concurrent branch owns SPEC-056. |
| 2026-12-17 | CDT-867: Chief shell ACs added under ### CDT-867 (four-item rail, page header with breadcrumb and Run a ticket placeholder hook, old-route redirects and deep links, Back/no-loop, token-only light/dark renders, render review gate and patch release). |
| 2026-12-18 | CDT-868: Chief Runs view-mode ACs added under ### CDT-868 (one /runs page with in-place List/Board/Timeline switch, redirects and deep links, shared filter/selection/scroll state, Needs you/Running/Suspended/Done grouping with attempt dedupe, Console removal, timeline phase segments, board one-line why stopped, token-only light/dark renders, render review gate, patch release). |
| 2026-12-18 | CDT-869: Chief Run a ticket dialog ACs added under ### CDT-869 (header/⌘K open from every page, /runs?run=1 and /route redirect open state, ticket search listbox with ↑/↓/↵, workflow/tier/host/model/autopilot form posting /v1/route, close-and-toast on success, Cancel/Esc/backdrop return with focus and scroll, in-dialog result and error states clear of the rail, light/dark renders of dialog over two pages plus result and error, old /route page and Console command line removal, token-only light/dark, Go suite, render review gate, patch release). |
| 2026-12-18 | CDT-870: Chief run-detail overlay ACs added under ### CDT-870 (run detail as one modal overlay over the dimmed, scroll-anchored Runs list; Close/Esc/Back return to the same list, view mode, filter, scroll, and selected row with one history entry and cold deep-link replaceState; Needs you/Chat/Today/toast/phone open the same overlay over Runs and return to the source page; five tabs overview/output/stages/journal/decisions switching in place with no history write; served read-only GET /v1/runs/{run}/decisions; action row Answer/Stop/Resume/Suspend plus retained Retry always visible, disabled with visible reason; `/runs/<id>` deep links into the overlay on overview/output/journal; dark/light output scrollbar tokens folding CDT-817; chief-linear token-only light/dark; 12 desktop renders; Go suite and lane wiring; render review gate; patch release). |
| 2026-12-18 | CDT-871: Chief Needs you ACs added under ### CDT-871 (open-halt inbox from the served `needs_operator` rows in the one urgency order; halt card in place with reason/gate/blocking condition/seq/state; one "What is running" line with a link to Runs; new `POST /v1/runs/{run}/answer` taking text plus Resume/Rework/Stop verb, writing the decision-card through `append-card.sh` with correction link and applying the verb; halt leaves the inbox, count drops, next selected, scroll unmoved; Open run opens the CDT-870 overlay and Close returns; `/needs`/`/triage` deep links; token-only light/dark; 6 desktop renders; Go suite and lane wiring; render review gate; patch release). |
| 2026-12-19 | CDT-872: Chief Chat, Today, and phone ACs added under ### CDT-872 (Chat keeps the thread and inline run chips, drops the right-hand runs rail, and chips open the CDT-870 overlay over Runs; Today becomes the digest of day counts, decisions with their verb, ships with versions from the master-log commit subject, open halts, and Working now, with no runs list; ship/decision rows open the journal-tab overlay and open-halt rows open Needs you with that halt selected; 390 px bottom rail on every phone page and a run-detail sheet with `‹ Runs` returning to the same list; phone Needs-you layout; routes and deep links; token-only light/dark; 8 desktop/phone renders; Go suite and lane wiring; render review gate; patch release). |
| 2026-12-21 | CDT-890: Chief design system ACs added under ### CDT-890 (one type scale of 5 sizes, 4 px space grid, one 28 px control height with 24 px compact segments/chips, 48 px page header and brand row, 36 px list rows, 12 px card padding, 24 px page gutters, 1 px `--line`/`--line-subtle` borders, shared x on header/toolbar/list, Runs 40 px toolbar with view and state segmented switches plus one Filter menu holding host and workflow with 24 px removable chips, status/Now/version block in the sidebar footer; CSS token lint with self-test; geometry gate at 1440 × 900 and 1280 × 820 light/dark with self-test; whole-app token pass; before/after renders under `/tmp/CDT-890-renders/` with halt for driver review; post-deploy live match verified by driver; Go pins and lane wiring; scope/navigation boundary; render review gate; patch release). |
| 2026-12-24 | CDT-910: Master-red test-pin fix ACs added under ### CDT-910 (chief-chat-today AC2 pin updated to the shipped stamp read — `masterLogOf`'s `--format=%H%x09%cI%x09%s` plus `readMasterLog`'s delegation, production read unchanged; `control-plane/test.sh` green; CI coverage checked and either added within the smoke `control-plane` job's 10-minute timeout or recorded with its concrete reason; scope limited to the lane file; patch release with `/release`). |
| 2026-12-28 | CDT-956: Amended ### CDT-868 AC4 to record the live superseded-attempt exception from SPEC-045 ### CDT-956 AC2; no other journey rule changed. |
