# Chief journey — operator journeys, navigation model, page mockups

Design deliverable for CDT-865 (`specs/core/SPEC-056-chief-journey-design.md`).
Design only: nothing under `control-plane/` changes. Status: **approved by the
operator, 2026-12-17** (AC13, DRIVER-RULING-865-REVIEW-1) — the journeys, the
navigation model, the route fate table, and the CDT-787 mapping are approved,
with two picks changed: the run detail is the **full-width overlay** (option B)
and Run a ticket is the **dialog** (option B). Build children may start.

Terms follow `CONTEXT.md`: Chief, Run, Slot, Steer, Lifecycle graph, Host
adapter, decision-card, halt.

## 1. The page set (the navigation model)

Six surfaces, four of them pages in the rail. The rail drops from seven entries
to four; Board and Timeline become view modes of Runs, Console disappears, and
the two things the operator used Console for (start a run, read a journal)
become a dialog and a tab.

| Surface | Route | Kind | Rail item |
|---------|-------|------|-----------|
| Needs you (home) | `/needs` | page | Needs you |
| Runs | `/runs?view=list` · `/runs?view=board` · `/runs?view=timeline` | page with three view modes | Runs |
| Run detail | `/runs/<id>` (focus: `/runs/<id>/output`, `/runs/<id>/events`) | full-width overlay on Runs | Runs (stays current) |
| Run a ticket | `/runs?run=1` (open state) | dialog on any page | unchanged |
| Chat | `/chat` | page | Chat |
| Today | `/today` | page | Today |

Rail, in order: **Needs you** (with the open-halt count), **Runs** (with the
active-run count), **Chat**, then the `Summary` section with **Today**. The
`Run a ticket` control sits in every page header, and `⌘K` / `Ctrl+K` opens it
from anywhere.

Every page answers the three questions CDT-864 AC5 asks: **where am I** (the
rail item carries `aria-current="page"` and the header prints the page title),
**how do I get back** (the header breadcrumb, the browser Back, and — for the
overlay and the dialog — their Close control and `Esc`), **what can I do here**
(the header actions, and on the overlay the action row).

## 2. The four operator journeys, step by step

### Journey 1 — Answer a question a run cannot settle

Start page: **Needs you** (the home page, and the page Chief opens on a
notification). Data in the mockup: the live `/v1/halts` rows.

1. Chief opens Needs you. The inbox lists the open halts, most urgent first:
   `CDT-854 · plan-approve · BC1` and `CDT-855 · operator_halt`.
2. Click a halt row. Its card opens in the same page, right of the inbox:
   the halt reason (`workflow_halt`, gate `plan-approve`,
   `bc=BC1`, `seq 53292`), the run's state (`suspended`, `slot released`), and
   the answer box.
3. Type the answer, pick the verb (Resume, Rework, Stop), press **Answer**.
   The card is written as a decision-card; the run resumes through the Host
   adapter.
4. The answered halt leaves the inbox, the count drops, and the next halt is
   selected. Nothing moved: the page, the inbox scroll, and the selection are
   the operator's own.
5. To see why the run asked, click **Open run**. The run detail opens as the
   full-width overlay over the dimmed Runs list (Journey 3), carrying the
   breadcrumb `Runs ›` — the
   page it sits over, not a link. **Close**, `Esc`, and the browser's Back all
   return to Needs you, because that is where the click came from.

Ways back: `Esc` closes the answer card's selection (the page never leaves);
the run detail overlay's **Close** (with `Esc` and the browser's Back) returns to
the page the click came from; the rail's Needs you item is always the home
return. On every non-home page the header breadcrumb `‹ Needs you` is the
visible way home, and the browser's Back is its twin.

### Journey 2 — Start new work

Start page: **any page** — this journey has no home of its own, which is why
the entry is a global control.

1. Press `⌘K` (or click **Run a ticket** in the header). The Run a ticket
   dialog opens centred over the page you are on; the page behind stays
   visible, dimmed.
2. Type the ticket. The dialog lists the matching tickets with their state
   (`CDT-866 · Backlog`); `↑`/`↓` move, `↵` accepts.
3. The dialog's form picks the route: workflow (`orchestrate`, `kickoff`,
   `epic`, `debug`), tier, host, model, `--autopilot`. These are the fields the
   Console's command line had, in a form instead of a shell string.
4. Press **Run**. The dialog closes, the page behind stays, and the new run
   appears in the Runs list (and in the Runs count on the rail). Chief routes
   it: a free Slot takes it at once, otherwise it waits and the queue shows the
   wait as waiting.
5. To watch it start, click the toast's **Open run** → the run detail overlay over
   Runs, tab `output`.

Ways back: `Esc` closes the dialog and returns to the page and the caret you had;
the page behind is never re-loaded.

### Journey 3 — Check on a running run

Start page: **Runs** (list mode).

1. Click **Runs** in the rail. The list opens in the last view mode the operator
   used, with its filter and scroll position.
2. Read the groups: Needs you, Running, Suspended, Done. Each row prints the
   ticket id, the title, the phase, the host, and its age.
3. Switch the shape without leaving the page: **List · Board · Timeline** in the
   header. The filter, the selection, and the scroll survive the switch.
4. Click a running row — `CDT-865`. The run detail opens **in place** as the
   full-width overlay centred over the dimmed list; the list stays behind it,
   readable, dimmed, and scroll-anchored.
5. Move through the tabs: `overview`, `output`, `stages`, `journal`,
   `decisions`. `output` is the session output; `journal` is the run journal
   (the Console's right panel, now a tab); `stages` is the Lifecycle graph's
   phases with their times; `decisions` is the run's decision-cards.
6. Act from the overlay's action row: **Answer**, **Stop**, **Resume**,
   **Suspend**. A verb the host has no route for renders disabled with its
   reason (`no resume route`), never hidden.
7. Close the overlay with **Close**, `Esc`, or the browser's Back. All three
   return to the same list, the same view mode, the same filter, and the same
   scroll position, with the row you opened still selected.

Deep links: `/runs/CDT-865` opens Runs in list mode with this overlay open, so a
pasted link lands on the same screen. `/runs/CDT-865/output` and
`/runs/CDT-865/events` open the overlay on the `output` and `journal` tabs.

### Journey 4 — Review the day

Start page: **Today**.

1. Click **Today** in the rail (`Summary` section). The page is a digest, not a
   list of runs: counts (halted, resumed, shipped, suspended), the decisions
   answered today with the verb chosen, the ships that landed with their
   versions, and the halts still open.
2. Click any digest row to follow it: a ship deep-links to its run's
   `journal` tab (the overlay over Runs), an open halt returns to Needs you.
3. Nothing is actionable here except **Open the halts** (→ Needs you) and
   **Run a ticket** (`⌘K`). Today answers "what happened", not "do this".

Ways back: the breadcrumb `‹ Needs you`, the rail, and the browser's Back.

## 3. Every click destination

Every control the journeys touch, where it goes, and which mockup shows it.

| Page | Control | Destination | Mockup | State kept |
|------|---------|-------------|--------|-----------|
| Needs you | halt row | the halt card in the same page | `needs.html` | inbox scroll |
| Needs you | Answer | decision-card written, next halt selected | `needs.html` | page, filter |
| Needs you | Resume / Suspend / Stop on the halt card | the verb on this run; the card re-reads in place | `needs.html` | page, inbox scroll |
| Needs you | Open run | Runs, list mode, run detail overlay open | `run-detail-overlay.html` | Needs you selection |
| Needs you | Open Runs (the "now" strip) | Runs, list mode | `runs-list.html` | Needs you selection |
| Needs you | Run a ticket (`⌘K`) | the dialog over the same page | `run-ticket-dialog.html` | page |
| Runs | `‹ Needs you` breadcrumb | Needs you, the home page | `runs-list.html` | — |
| Runs | List / Board / Timeline | the same page, another view mode | `runs-list.html` · `runs-board.html` · `runs-timeline.html` | filter, selection, scroll |
| Runs | Filter | the filter popover over the list | `runs-list.html` | list |
| Runs | a run row | the run detail overlay in place | `run-detail-overlay.html` | view mode, filter, scroll |
| Runs | Run a ticket | the dialog over the list | `run-ticket-dialog.html` | view mode, filter, scroll |
| Run detail | `Runs ›` breadcrumb | names the page the overlay sits over; it is not a link | `run-detail-overlay.html` | overlay |
| Run detail | overview / output / stages / journal / decisions | the tab, in place | `run-detail-overlay.html` | overlay, list behind |
| Run detail | Answer / Stop / Resume / Suspend | the verb on this run; the overlay stays and re-reads | `run-detail-overlay.html` | overlay |
| Run detail | Close, `Esc`, browser Back | the same list, view mode, filter, scroll position | `run-detail-overlay.html` | selection |
| Run a ticket | Run | the dialog closes, the run joins the list | `run-ticket-dialog.html` | page behind |
| Run a ticket | Cancel, `Esc`, clicking the page behind | back to the page behind | `run-ticket-dialog.html` | page, scroll |
| Chat | `‹ Needs you` breadcrumb | Needs you, the home page | `chat.html` | — |
| Chat | a run chip in a message | the run detail overlay over Runs | `run-detail-overlay.html` | thread |
| Chat | "Answer them" | Needs you, first halt selected | `needs.html` | thread |
| Chat | Send | the thread grows in place | `chat.html` | thread |
| Chat | Run a ticket (`⌘K`) | the dialog over the thread | `run-ticket-dialog.html` | thread |
| Today | `‹ Needs you` breadcrumb | Needs you, the home page | `today.html` | — |
| Today | a ship row | the run detail overlay over Runs, `journal` tab | `today.html` → `run-detail-overlay.html` | digest scroll |
| Today | a decision row | the run detail overlay over Runs, `journal` tab | `today.html` → `run-detail-overlay.html` | digest scroll |
| Today | an open-halt row | Needs you, that halt selected | `today.html` → `needs.html` | digest |
| Today | Open the halts | Needs you | `needs.html` | digest |
| Today | see the day in Timeline | Runs, timeline mode | `runs-timeline.html` | digest |
| Rail | any item | that page | its own mockup | its own last view mode, filter, scroll |
| Phone | the bottom rail | that page at 390 px | `phone-needs.html` · `phone-run-detail.html` | the phone page |
| Phone | the sheet's `‹ Runs` link (the phone's twin of Close) | the same list, filter, and scroll | `phone-run-detail.html` | the phone page |

## 4. The in-place rule (AC5)

A run click opens the run detail **over the Runs page**, as the full-width
overlay centred over the dimmed list — never as a page of its own. The list
stays behind the overlay, readable, dimmed, and scroll-anchored, and the page
keeps its view mode, filter, and scroll position.
**Close**, `Esc`, and the browser's Back all return
to that same list — the same list, the same view mode,
the same filter, and the same scroll position, with the opened row still
selected. `/runs/<id>` is a deep link into that state, not a route to a second
page. No mockup in this directory shows a full-page run detail that loses the
list.

## 5. Fate table — the nine current routes

Fate vocabulary: `stays`, `merges into <page>`, `view mode of <page>`,
`panel on <page>`.

| Route | Fate | Where it lives now | Why |
|-------|------|--------------------|-----|
| `/today` | stays | Today (rail, `Summary`) | The day digest answers "what happened"; it is not a runs view, so it is not a mode of Runs. |
| `/needs` | stays | Needs you, the home page | Journey 1 starts here; it is the only page that lists open questions. |
| `/runs` | stays | Runs, the one list of runs (list mode is its default) | CDT-864 AC4: one list, one page. `/runs` is the only route whose fate keeps the runs list. |
| `/board` | view mode of Runs | `/runs?view=board` | The columns are the same runs in a second shape; a mode keeps the filter, the selection, and the scroll, a page loses them. |
| `/timeline` | view mode of Runs | `/runs?view=timeline` | Same reason as Board; the timeline is the same runs over time. |
| `/chat` | stays | Chat (rail) | Journey 2's conversation with Chief has no runs-list role; its right-hand runs rail is dropped (AC6). |
| `/console` | merges into Runs | its list is the Runs list; its command line is the Run a ticket panel; its journal is the run detail's `journal` tab | CDT-864 defect 4: Console and Runs showed the same runs. Merging removes the second list and keeps both of Console's jobs. |
| `/route` | panel on any page | the Run a ticket panel (opened from any page; the open state is `/runs?run=1`) | Routing work is an action, not a destination. As a panel it is reachable from every page and closes back to where it was opened. |
| `/runs/<id>` | panel on Runs | the run detail panel, opened in place over the list | CDT-864 defect 2 and 3: the full-page detail lost the list and the way back. The panel keeps both. |

## 6. The open CDT-787 children

| Child | Title | Fate | Reason |
|-------|-------|------|--------|
| CDT-847 | Chief timeline shows each run's stages over time, not one "running" bar | folded into a page: Runs — the `timeline` view mode | The stages are the timeline's content, and the same phase bands appear in the run detail's `stages` tab. The child stays open and its target is the timeline mode. |
| CDT-842 | Board det pane "Why it stopped" shows raw tool lines for a stalled run | folded into a page: Runs — the `board` view mode and the run detail panel's `overview` tab | The reading is one component: the selected card's pane and the panel's overview render the same "why it stopped" text. Fixing the reading fixes both. |
| CDT-839 | Chief /route work view: the footer line starts behind the sidebar | folded into a page: the Run a ticket panel (with the route work view as its result state) | The route form leaves the page set, so the footer that hid under the rail leaves with it; the panel's result state carries the route's answer. The child stays open against the panel. |
| CDT-817 | Chief dark mode: the session output scrollbar track paints white | folded into a page: the run detail panel's `output` tab | The session output lives in the panel's `output` tab, and the mockups paint every surface, including scrollbars, from the chief-linear token set — the fix's target surface is unchanged, only its place. |

No child is dropped: every one names a surface that survives the model.

## 7. Departures from the CDT-864 proposal, and why

The proposal is kept where the journeys agreed with it. Each row below is a
change, with its reason.

| # | Proposal | This model | Reason |
|---|----------|-----------|--------|
| 1 | Needs you stays home: "questions to answer, then what is running" | Needs you stays home, and the "what is running" part is one summary line with a link, not a second list | CDT-864 AC4: no two pages show the same runs list. A count with a link answers "is anything running" without repeating the list. |
| 2 | Runs is the one list; Board and Timeline become view modes | kept | The journeys switch shape mid-task (step 3 of Journey 3), so the switch must keep filter, selection, and scroll. |
| 3 | The Console merges into Runs; its command line becomes a global "Run a ticket" command bar | Console merges; its command line becomes the **Run a ticket dialog** (option B of two mocked), opened by the header button and `⌘K` from any page | Routing needs a form (ticket, workflow, tier, host, model, `--autopilot`) and a result state (CDT-839). A one-line bar cannot carry them, and `/route` needs a home: the dialog. The command bar (option A) is the alternative the operator did not pick; its mockup stays. |
| 4 | Run detail opens in place as a panel over the list, with close and back | kept in place, as the **full-width overlay** centred over the dimmed list (option B of two mocked) | The overlay gives the run detail full width over the dimmed, scroll-anchored list; **Close**, `Esc`, and Back return to the same list, view mode, filter, and scroll position. The right-side panel (option A) is the alternative the operator did not pick; its mockups stay. |
| 5 | Chat is the conversation with Chief | kept as a page; its right-hand runs rail is dropped | AC6: chief-linear's Chat artboard repeated the runs list in a side pane. Chat keeps the thread and inline run chips. |
| 6 | Today is the summary | kept as a digest page; its rows deep-link into the panel | AC6: a digest of ships and decisions is not a runs list, so Today carries no runs-list region. |
| 7 | (silent) | The rail drops from seven items to four, and the page header carries `Run a ticket` plus the view-mode switch | The rail entries existed because the canvas had ten artboards (CDT-864 "Why"). Four items match four journeys. |
| 8 | (silent) | The run detail overlay is openable from Needs you, Chat, and Today as well as Runs, always as the overlay over the Runs list | A deep link must land on one screen; opening a page-shaped detail per source page is the defect this ticket files. |
| 9 | (silent) | Actions the host has no route for render disabled with their reason inside the overlay | The Console hid what it could not do; the overlay answers "why is there no Resume" (`no resume route`). |

## 8. The real choices (mocked twice, pick named)

| Choice | Option A | Option B | Pick |
|--------|----------|----------|------|
| Run detail shape | right-side panel, 520 px, over the list (`run-detail-panel.html`) — the alternative the operator did not pick | full-width overlay centred over the dimmed list (`run-detail-overlay.html`) | **Option B — the full-width overlay over the dimmed list** (`run-detail-overlay.html`). Operator-approved (DRIVER-RULING-865-REVIEW-1): the detail takes the full width over the dimmed, scroll-anchored list, and **Close**, `Esc`, and Back return to the same list, view mode, filter, and scroll position. |
| Start-a-run entry | global command bar over the current page (`run-ticket-bar.html`) — the alternative the operator did not pick | centred dialog with a form (`run-ticket-dialog.html`) | **Option B — the centred dialog** (`run-ticket-dialog.html`). Operator-approved (DRIVER-RULING-865-REVIEW-1): opened by the header **Run a ticket** button and `⌘K` / `Ctrl+K` from any page; the form carries the route fields and the result state at full width. |

Pick: the full-width overlay over the dimmed list (`run-detail-overlay.html`).
Pick: the centred dialog, header button + `⌘K` (`run-ticket-dialog.html`).

Option A — the right-side panel (`run-detail-panel.html`) and the command bar
(`run-ticket-bar.html`) — is the shape the operator did not pick. Its mockups
stay in the set for comparison.

## 9. Mockups

Desktop PNGs are 1440 × 900, light and dark, rendered from these HTML sources
by `render.sh` (`bash docs/mockups/chief-journey/render.sh`); phone PNGs are
390 × 844. Open any HTML with `#light` or `#dark`. `index.html` links all of
them.

| Screen | HTML | PNGs |
|--------|------|------|
| Needs you (home) | `needs.html` | `needs-light.png`, `needs-dark.png` |
| Runs — list mode | `runs-list.html` | `runs-list-light.png`, `runs-list-dark.png` |
| Runs — board mode | `runs-board.html` | `runs-board-light.png`, `runs-board-dark.png` |
| Runs — timeline mode | `runs-timeline.html` | `runs-timeline-light.png`, `runs-timeline-dark.png` |
| Run detail panel over the list (option A — not picked) | `run-detail-panel.html` | `run-detail-panel-light.png`, `run-detail-panel-dark.png` |
| Run detail as a full-width overlay over the dimmed list (the pick) | `run-detail-overlay.html` | `run-detail-overlay-light.png`, `run-detail-overlay-dark.png` |
| Run a ticket — command bar (option A — not picked) | `run-ticket-bar.html` | `run-ticket-bar-light.png`, `run-ticket-bar-dark.png` |
| Run a ticket — dialog (the pick) | `run-ticket-dialog.html` | `run-ticket-dialog-light.png`, `run-ticket-dialog-dark.png` |
| Chat | `chat.html` | `chat-light.png`, `chat-dark.png` |
| Today | `today.html` | `today-light.png`, `today-dark.png` |
| Phone — Needs you | `phone-needs.html` | `phone-needs-light.png`, `phone-needs-dark.png` |
| Phone — run detail | `phone-run-detail.html` | `phone-run-detail-light.png`, `phone-run-detail-dark.png` |

Every mockup links `../chief-linear/ui.css` and uses only its tokens — no new
colours, colour only in the status icons. `chief-linear/` and `chief-ui-canvas/`
are unchanged.

## 10. Data provenance

All content is the live control plane's own data and vocabulary, read on
2026-12-17 over loopback with GET requests only, no write to chiefd:

- `GET http://127.0.0.1:8090/v1/runs` — 8 runs: `CDT-865` (running, phase
  `implement`, host `grok`, model `tier-default`, workflow `orchestrate`,
  stint 1), `CDT-855-r2` (running, phase `ship`), `CDT-855`
  (`halted:operator_halt`, stint 4, `superseded_by: CDT-855-r2`), `CDT-854`
  (`suspended`, phase `plan`, `suspension.detail: "suspended by the operator"`),
  `CDT-850` (completed; title `CI is red since v2.9.53: CDT-840 tests fail in
  control-plane job and macOS lane`), `CDT-834`, `CDT-846` (completed, phase
  `wrap`), and `devteam-setup-probe` (completed, `runner_type: native`).
- `GET http://127.0.0.1:8090/v1/halts` — 4 halts: `CDT-850`
  (`workflow_halt`, gate `ship-choice`, `bc=BC7`,
  `failed AC(s): AC7=CONTRADICTED; council_tier=full`), `CDT-854`
  (`workflow_halt`, gate `plan-approve`, `bc=BC1`, TL-IC consensus not reached
  after the light-tier single rework), `CDT-855` (`workflow_halt`, gate
  `ship-choice`, `bc=BC7`, `failed AC(s): AC2=UNVERIFIED`), `CDT-855`
  (`operator_halt`, `stopped by the operator (pid 2022310)`, `seq 60206`).
- `GET http://127.0.0.1:8090/v1/runs/CDT-865/events` — 1307 events; the journal
  rows in the mockups use the kinds that endpoint carries (`run_claimed`,
  `run_started`, `side_effect` with `slot.grant` / `agent.start`,
  `stint_started`, `run_progress`, `heartbeat`), plus the halt and suspension
  rows the two reads above record (`run_halted` with `reason`/`gate`/`seq`,
  `run_suspended` with `detail`/`seq`).
- `GET http://127.0.0.1:8090/v1/queue` — Slot grants (`runner`, `model`,
  `grant_key`, `host`, `state: released`), used for the panel's Slot row.

The `stages` tab uses the phases the `phase` field carries
(`plan`, `implement`, `review`, `ship`, `wrap`); the `decisions` tab uses the
decision-card fields of SPEC-033 (`gate`, `decision`, `decided_by`,
`blocking_condition`, `rationale`). No filler text and no invented numbers:
every run id, state, halt reason, host, model, workflow, phase, and journal row
in the mockups came from the reads above. The four ticket ids the Run a ticket
mockups offer (`CDT-847`, `CDT-842`, `CDT-839`, `CDT-817`) are not API rows —
they are the open CDT-787 children, taken from CDT-864 and its tracker
statuses (all four Backlog), and `v2.9.54`–`v2.9.56` are the patch line the
completed runs shipped in.

## 11. Render status

The sanctioned renderer is the pinned `chief-conformance:cdt-714` container
running `chromium --headless --screenshot`
(`docs/internal/chief-ui-acceptance.md` § "Render mechanism (T23)"), and
`render.sh` implements exactly that path: desktop captures at
`--window-size=1440,1043` cropped to 1440 × 900, phone captures at
`--window-size=500,990` cropped to 390 × 844, crops through the shipped netpbm
pass `control-plane/cmd/chiefd/web/conformance/crop-shot.sh`, temp space under
`"${TMPDIR:-/tmp}"`. No other renderer is named by the script.
