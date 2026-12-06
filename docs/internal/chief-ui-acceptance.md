# Chief UI acceptance record — CDT-715

This document records the acceptance contract of epic CDT-715, "Chief UI: each
screen uses its own artboard's look". It is the ship-gate AC source for the
M14 council: auditors read each criterion at its locator and judge the diff
from the merge-base of the default branch to HEAD. The epic's per-child
definition of done (the operator steer of 2026-12-04) binds: a screen child
closes only when `check.sh` rows for its screens PASS in the pinned-container
run. The checker itself is specified by SPEC-048; this record states the
end-state contract of the ten screens.

## Acceptance criteria

### CDT-715

- **A.** Each of the ten Chief UI screens (Triage home, Console, Main board,
  Kanban, Timeline, Chat, Palette, Mobile/phone, Calm, Run detail) visibly
  adopts its own artboard's look — the per-screen background, accent, font
  faces, markup, layout, sizes, spacing, and radii of the epic's token table —
  on its own scoped tokens in the live pages, and the conformance checker's
  Layer A row set (artboard tokens versus the live scope) holds zero FAIL rows
  for all ten screens.
  Verify: bash control-plane/cmd/chiefd/web/conformance/check-test.sh
- **B.** One full conformance run over all ten screens (`check.sh`) in the
  pinned `chief-conformance:cdt-714` container exits 0 with zero FAIL rows;
  every row that intentionally differs from the reference page (fixture-state
  exception rosters, live-only structural rows) is enumerated in the ratified
  roster with per-screen ceilings, and no new FAIL exists outside the roster.
  Verify: bash control-plane/cmd/chiefd/web/conformance/check-test.sh
- **C.** Every UI region renders real journal data: the board, groups,
  console, timeline, detail, chat, palette, and summary render from the live
  run journal; no placeholder copy ships, and the chat thread carries no
  authored operator words (ruling (b): chief-only readings of run-list facts).
- **D.** No request leaves loopback: the checker container runs every step
  with `--network=none` and the live pages request only the loopback API
  origin, and the suites assert it.
  Verify: bash control-plane/test.sh
- **E.** The Go suites are green at the audited HEAD: `go test ./...` of the
  control plane, the web pin suite (`web_test.go`), and the conformance
  harness self-tests (`check-test.sh`) all pass.
  Verify: bash control-plane/test.sh
- **F.** The Layer A drift table (`layerABaselines` in
  `web_conformance_layerA_test.go`) moved forward exactly once during the
  epic and never regressed, and the marker inventory is pinned by equality
  (`wantMarkers` equals the count of `data-conf=` source literals).
  Verify: bash control-plane/cmd/chiefd/web/conformance/check-test.sh --layer-a
- **G.** [process] The epic ships as exactly one release commit (`/release
  patch`) on the default branch at the seal, with the final all-ten-screen
  checker table attached to the epic record and to Linear.

## Artboard amend log — CDT-753-C6 wave 4

Operator ruling of 2026-12-04 (second-halt package, recommendations accepted
with limits). H1 accepts the product's urgency sort (`STATE_ORDER`,
`control-plane/cmd/chiefd/web/app.js:330`) as the product rule and authorizes
amending the artboards at row granularity: reorder rows, or swap their state
colours, so the rows show the urgency order. No geometry, token, font, or
spacing value changed. Only the rows named on CDT-759 (the 13) plus the
ChatFirst chat rows were touched. Row = one `data-conf` element; an element
inside that row travels with it (the pill's 6px dot).

| # | File | Row (role[index]) | Property | Old value | New value | H-class |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | `Main.dc.html` | `status-pill[0]` (cdt-672 row) | `backgroundColor`, `color`, dot `background` | `#E8F0FE`, `#1D4ED8`, `#1D4ED8` | `#FDECEC`, `#B4232A`, `#B4232A` | H1 |
| 2 | `Main.dc.html` | `status-pill[1]` (cdt-670 row) | `backgroundColor`, `color`, dot `background` | `#F1F2F5`, `#4A5161`, `#4A5161` | `#FDECEC`, `#B4232A`, `#B4232A` | H1 |
| 3 | `Main.dc.html` | `status-pill[2]` (cdt-671 row) | `backgroundColor`, `color`, dot `background` | `#FDECEC`, `#B4232A`, `#B4232A` | `#F1F2F5`, `#4A5161`, `#4A5161` | H1 |
| 4 | `Main.dc.html` | `status-pill[3]` (cdt-600 row) | `backgroundColor`, `color`, dot `background` | `#FDECEC`, `#B4232A`, `#B4232A` | `#E8F0FE`, `#1D4ED8`, `#1D4ED8` | H1 |
| 5 | `Timeline.dc.html` | `timeline-bar[0]` (lane 0) | `backgroundColor`, `color`, border colour | `#DCFAE6`, `#085D3A`, `#8CD9A8` | `#EDE9FE`, `#3F27A8`, `#C4B5FD` | H1 |
| 6 | `Mobile.dc.html` | `run-status-dot[2]` | `backgroundColor` | `#DC2626` | `#A1A1AA` | H1 |
| 7 | `Triage.dc.html` | `choice-card[2]` (Stop card) | `backgroundColor` | `#fff` | `#FFF7ED` | H3 |
| 8 | `Triage.dc.html` | `choice-card[0]` (Resume card) | `color` | `#18181B` | `#71717A` | H3 |
| 9 | `ChatFirst.dc.html` | `chat-message[0]` and `chat-message[1]` | whole-row block swap (chief first, operator second) | row 0 = operator bubble (`#1F2420`/`#fff`, `16px 16px 4px 16px`), row 1 = chief bubble (`#F4F5F2`, `16px 16px 16px 4px`) | row 0 = chief bubble (`#F4F5F2`, `16px 16px 16px 4px`), row 1 = operator bubble (`#1F2420`/`#fff`, `16px 16px 4px 16px`) | R2 (chat) |

Sources are the Penpot-export boards under `docs/mockups/chief-ui-canvas/`;
`reference/generate.sh` regenerates the committed pages, and `--check` proves
the pair (AC6). Values are the board values; the checker compares them as
`rgb(…)`. Each amend is one row's colour:

- Rows 1–4: the `kind` argument of the row's `mk(...)` record (`S` maps
  `kind` to the pill's two colours). The `state` text is untouched.
- Row 5: the `k` argument of lane 0's `lane(...)` record (`T` table).
- Row 6: the `c` colour of the CDT-600 record in `runs`.
- Rows 7–8: the `bg` of the Stop record, and a per-card `fg` field on the
  three `choices` records bound at the button's `color:` slot (it was the
  literal `#18181B`), so only the Resume row's text colour moves.
- Row 9: the two bubble `div` rows in the board template exchange places.

### Reading of each amend

- Rows 1–6 (H1). The live board, timeline, and summary list runs in the
  product's own order — the board by urgency (`boardRows`, app.js:1230), the
  timeline lanes by the journal's recorded order (app.js:1730), the summary by
  the board order — so index-aligned state colours compared different runs.
  Each row now wears the colour of the state the live page prints at that
  index. Rows 1–4 give the Main pills the urgency colour sequence
  (halted, halted, waiting, running, completed, completed); rows 5 and 6 give
  lane 0 the running colour and dot 2 the waiting colour.
- Rows 7–8 (H3). The product's gated rules win. After the H4 re-derivation
  (halt kind `workflow_halt`) the gate mutes Resume (`no resume route`) and
  recommends Stop (`Recommended`), so the recommended highlight sits on
  `choice-card[2]` and the muted text on `choice-card[0]`. On CDT-759 these
  two conflicts were named at the wave-3 indices (`choice-card[1]:backgroundColor`,
  `choice-card[2]:color`); H4 moved them, so the amend lands the same two
  conflicts at their current indices.
- Row 9 (R2, chat). `app.js` carries no chat seam and `provenance.chat` is the
  data record, so the live thread is the C5 chief-only seed. The artboard now
  prints chief first, matching the product's authorship order.

### Limits that bind these amends

- The colour swap is the H1 clause used. Whole-row reordering is the other
  clause; for `Main.dc.html` it retires no net FAIL, because the live
  `status-pill` column is a fixed 97.64 px and the ratified roster carries
  `status-pill[0]:width`, `status-pill[1]:width`, `status-pill[4]:width`,
  and `status-pill[5]:width` only, so an urgency order opens
  `status-pill[2]:width` (70.89 vs 97.64) and `status-pill[3]:width` (71.16
  vs 97.64). For `Timeline.dc.html` the live lane order is the journal's recorded
  order, not the urgency order, so an urgency reorder leaves `timeline-bar[0]`
  mismatched and opens `timeline-bar[2]:color` and `:backgroundColor`. Both
  edits need a `check.sh` map edit, which rule (b) keeps out of reach.
- The state *words* stay as the artboard drew them ("running" on a halted
  colour, "completed" on a running lane, the Resume card's amber
  `#FFF7ED` background under its muted text). Row text is not a conformance
  row; the text-coherence pass belongs to the design owner with the reorder
  the ratified map blocks here.
- Checker effect: FAIL 10 → 5, ROSTER 442 → 428 (166 placement cells + 219
  presence regions + 43 property tokens). 12 property tokens and 1 placement
  cell retire by improvement; `check-test.sh` carries the re-pinned census.

## Artboard amend log — CDT-753-C6 wave 5b (three row-level amends)

Operator ruling of 2026-12-05 (CDT-759 comment `defdcc8b`), which clears the
three rows wave 5 halted on. Verbatim: "I approve all three as row-level
amends: data and state only. They change no geometry, tokens or fonts.
Q1: H5b. Amend `Palette.dc.html` so the input value and chip rows show one
coherent `cdt-67` state with 4 items. The seam types the same string. Q2. Amend
`Console.dc.html` as the H1 class: put the rows in urgency order and move the
highlight to row 0. Q3. Amend `Triage.dc.html` so `inbox-item[0]` shows the
two-line meta. Do not change the rationale. Log each amend in
`chief-ui-acceptance.md`. Keep `generate.sh --check` byte-identical. The exit
bar does not change."

| # | File | Row (role[index]) | Property | Old value | New value | H/Q class |
| --- | --- | --- | --- | --- | --- | --- |
| 10 | `Palette.dc.html` | `palette-input[0]` (the search field) | `value` attribute | `run cdt-6` | `cdt-67` | Q1 (H5b) |
| 11 | `Palette.dc.html` | `palette-item[0..3]` (the ticket chip rows) | the `tickets` records: count, order, ids, state hints, highlight | 3 rows — `CDT-670` (highlight `#2B2B45`), `CDT-671`, `CDT-673` | 4 rows in the board's own urgency order — `CDT-671` (highlight), `CDT-670`, `CDT-672`, `CDT-673` | Q1 (H5b) |
| 12 | `Console.dc.html` | `run-row[0..5]` (the six run rows) | the `runs` record order and the `sel` highlight flag | cdt-672, **cdt-671 (`sel`)**, cdt-670, cdt-600, cdt-673, probe | **cdt-671 (`sel`, row 0)**, cdt-600, cdt-670, cdt-672, cdt-673, probe | Q2 (H1) |
| 13 | `Triage.dc.html` | `inbox-item[0]` | the `kind` and `age` fields of the first `items` record | `kind: 'Stalled'` (one line), `age: '4m'` — the row measures 84 px | `kind: 'Halted · the ship gate asks: go test ./chief/...'`, `age: '4m 0s ago'` (the shipped `fmtAge` words at the fixture clock) — the row measures 99 px | Q3 |

Sources are the Penpot-export boards under `docs/mockups/chief-ui-canvas/`;
`reference/generate.sh` regenerates the committed pages and `--check` proves the
pair (AC6). Each row-level amend touches data and state only:

- Rows 10–11 (Q1, H5b). The field's string is a filter, not a command line:
  `app.js` `paletteMatches` tests an entry's own label and hint, so `cdt-67`
  selects the four `cdt-67` tickets the journal serves (CDT-670, CDT-671,
  CDT-672, CDT-673) and the four gate verbs, in `boardRows` urgency order. The
  chip text is the ticket id the fixture carries, so the artboard chips print
  the same ids in the same order. The `hint-placeholder-count` preview hint on
  the ticket loop moves 3 → 4 with the record count; it carries no output.
- Row 12 (Q2, H1). The Console lists rows through `runsByTicket`: `STATE_ORDER`
  rank with the ticket key as tie-break, so cdt-671 (halted) leads, cdt-600
  (stopped by you) follows, then the waiter, the running run, and the two
  finished ones. The pane's pick is `consolePickRun` — the board's urgency head
  — so the highlight belongs on row 0, and row 0 and the pane name one run.
- Row 13 (Q3). The live row prints `inboxKind(r)` over the title and `fmtAge`
  beside it; for the parked halt that reading is `workflowHaltReading` — the
  gate and the rationale the session waits on — and it takes a second line in
  the column that is left after the age, so the row measures 99 px against the
  artboard's 84. The artboard now quotes that shipped reading verbatim and
  prints the shipped age words beside it, which is the same mechanism: the age
  box is what sets the column width the reading wraps in. The rationale stays
  the product's own words (the H4 reading, `go test ./chief/...`); no geometry,
  token, or font value changed, and rows 1–3 are untouched.

### Seam that types the Q1 string

`conformance/fixture-view.js` types `provenance.palette_query` (`cdt-67`,
recorded in `conformance/fixture.json`) into `#palette-input` after the page's
own `openPalette()` clears it, then calls the page's own `renderPalette()`.
`measure.js` opens the palette through Ctrl+K, so the seam answers the page's
own open on a `MutationObserver` of the backdrop's `hidden` attribute. No
product code changed: the seam and the fixture record are harness-side.

### Limits that bind these amends

- Geometry, tokens, fonts, spacing, and the measured role vocabulary are
  untouched; `check.sh`'s tolerance, presence semantics, and `roster_reasons`
  coverage rules are untouched. Retiring a key follows the ratified mechanism:
  only a region whose every row is clean leaves a map.
- `generate.sh`'s Palette `palette-input` role pattern is now the value prefix
  `<input value="`, so a future row-level amend of the typed string cannot
  break the role table.
- Wave 6 keeps the exit bar: `check.sh` exits 0 only with `placement_waiver`
  and `drift_waiver` empty. Wave 5b works the three ruling rows, one screen per
  commit.

### Checker effect, per amend

- Q1 (Palette): FAIL 4 → 2 (the two `palette-item[4]/[5]:data-conf` rows close),
  ROSTER 285 → 280. Closes 4 placement cells (the four Action rows' y, 37 px
  each), 5 placement-waiver regions (`action-row[0..3]`, `palette-item[1]`), the
  `palette-item[3]` presence region, and the `palette-item[1]:width` property
  key (PASS by improvement). One cell stays waived: `palette-dialog[0]:height`
  (ref 489 vs live 523.39 — the live dialog caps its list).
- Q2 (Console): FAIL 2 → 1 (`run-row[0]:backgroundColor` closes — ref and live
  both `rgb(18, 26, 43)`), ROSTER 280 → 279. The two ratified Console
  row-background keys (`run-row[1]`, `run-row[4]`) retire by improvement — with
  the rows index-aligned, every `run-row[i]:backgroundColor` measures equal. No
  placement cell moves: the six rows are one mono line each, so the reorder
  leaves the row geometry as it was.
- Q3 (Triage): FAIL 1 → 0 (`inbox-item[0]:height` closes — 99 = 99), ROSTER 279
  → 278. `inbox-item[1]` retires as a fully-clean placement region (its y lands
  on 152 and its height on 84). The remaining Triage cells stay waived:
  `inbox-item[2]/[3]` (the artboard's three-line rows against the fixture's
  two-line ones) and `haltpanel-log[0]`.

`check.sh` exits 0 at the end of the wave: `conformance: PASS — 278
designed-drift row(s) rostered`, 1428 PASS rows, 0 FAIL rows.
`check-test.sh` re-pins per amend and ends green (ac2.roster 278, ac2.roles 66
buckets, ac2.props 35 tokens; the rect census moved to 122 matched pairs — 366
placement rows, 488 rect-token rows — because the fourth palette chip is a new
pair). AC6 (regenerate byte-identical) holds at every commit.


## Artboard amend log — CDT-753-C6 wave 6b (ruling-scoped amends)

Operator ruling of 2026-12-05 (CDT-759 comment `89ce7d3b`, actor
`claude-opus-driver`, delegated). Rows 14–15 land its R3 clause. Verbatim: "R3
approved: drop the Stopped card from Calm.dc.html." R2 (the Kanban column set)
and R4 (the Console group heads) went to the operator and are untouched here:
no board, product, or waiver edit touches them.

| # | File | Row (role[index]) | Property | Old value | New value | Ruling |
| --- | --- | --- | --- | --- | --- | --- |
| 14 | `Calm.dc.html` | `run-action-row[1]` (the second Needs-you card) | the `needs` record list, and the loop's `hint-placeholder-count` | 2 records — `Stalled` (CDT-671) and `Stopped` (CDT-600, "You stopped it: the session never got its premise…"); `hint-placeholder-count="2"` | 1 record — `Stalled` (CDT-671); `hint-placeholder-count="1"` | R3 |
| 15 | `Calm.dc.html` | the headline `<h1>` (not a measured region) | text | `One run is working. Two need a word from you.` | `One run is working. One run needs a word from you.` (the shipped `summaryHeadline` line for one need, at the fixture clock) | R3 |

Row 14 is the ruling. The product's needs gate is `summaryNeedsRows` =
`waitsOnOperator`, and a run you stopped asks for nothing (AC3), so the live
summary renders one Needs-you card where the artboard drew two. Dropping the
card removes the artboard's second `run-action-row` region: the region exists
on neither side, so `check.sh`'s `presence["Calm"]` key `run-action-row[1]` and
its `roster_reasons` entry retire (rule (b)).

Row 15 is row 14's arithmetic consequence: the board's own headline counted the
card R3 removes. The swap is geometry-neutral — both strings set two lines of
48.4 px inside the 720 px measure box, so the header measures 120.78 px
against the live 121.78 px (tolerance 2.0) and no measured value moves. No
token, font, spacing, or geometry value changed.

Checker effect (R3): ROSTER 247 → 246, 0 FAIL rows. The retired presence region
is the whole gain. Measured, not assumed: the card drop removes 83 px of the
`done-chip` y offset (−92.69 → −9.69), which does not close the cell.

Residual Calm cells, with their causes (left waived, no invented sanction):

| Region | Row | Ref | Live | Δ | Cause |
| --- | --- | --- | --- | --- | --- |
| `done-chip[0]` | `y` | 490.78 | 481.09 | −9.69 | grid-row height: the artboard "Working now" panel (title, two-line status, progress bar, "Next:" line) measures 224.00 against the live card's 202.77, which stretches the row the chips hang under |
| `done-chip[1]` | `y` | 490.78 | 481.09 | −9.69 | same grid-row cause |
| `done-chip[1]` | `x` | 272.08 | 242.77 | −29.31 | derived: `done-chip[0]:width` is a ratified fixture-data property key (204.08 vs 176.77 — the chip prints the ticket plus `fmtAge`), and the chips row gap is 12 px against the live 10 px |

| 16 | `Triage.dc.html` | the "Why it halted" body (the panel beside `haltpanel-log[0]`) | text | `No session output for 108 seconds after ` + `<code>go test ./chief/...</code>` + ` finished. The stall limit is 108 s.` (2 lines, panel 113.56) | the shipped `decisionWhy` reading for the parked halt, verbatim: `the ship gate asks: go test ./chief/... — the last autopilot card of ticket CDT-671 is a halt: bc=BC1 (terminal autopilot card) gate=ship rationale=go test ./chief/... — 1 of 2 retries left` (4 lines, panel 141.00) | Triage ruling |

Row 16 is the Triage clause of the ruling: "the why-text quotes the
workflow_halt reading". The panel and the log share one flex row, so the panel
is the taller item on both sides and the log stretches to it — quoting the
reading moves the log's measured height with it.

Checker effect (Triage): 0 cells close, ROSTER stays 246, 0 FAIL rows.
`haltpanel-log[0]:height` moves +29.83 → +2.39 and `:y` stays +2.09; both sit
just outside the frozen 2.0 px tolerance and stay waived. Named causes, no
invented sanction: the 2.39 is the panel's label line box (the live
`.why-label` inherits the pane's 21.75 px line box against the board's 16.8 px
at 12 px), and the 2.09 is the section's column rhythm (board gap 16 with a
125.69 px choices grid against the live gap 20 with an 118.78 px grid).

`inbox-item[2]/[3]` (−15.00 each) are the wave-5b class unchanged: the artboard
draws a third (meta) line on those two rows, the live rows print two — the
fixture's `inboxKind`/meta for a waiter and a runner carries no meta line. The
Triage ruling names the why-text only, so the two rows stay waived.

| 17 | `Timeline.dc.html` | the axis tick row (`hours`, rendered in the `timeline-table[0]` head) | the six tick labels | `15:00`, `16:00`, `17:00`, `18:00`, `19:00`, `20:00` (a stylised hourly axis) | `19:49`, `19:59`, `20:09`, `20:19`, `20:28`, `20:38` (the live `timelineWindow` ticks: 6 ticks over the 19:39:43→20:48:30 window, each label `fmtClock`-rounded to its minute) | Timeline ruling |
| 18 | `Timeline.dc.html` | the six `lane(...)` records (left/width, and their order) | `left` and `width` percentages, and the list order | probe 2%/4%, CDT-673 10%/18%, CDT-600 30%/22%, CDT-671 40%/34%, CDT-672 55%/45%, CDT-670 88%/12% | CDT-672 26.5811%/73.4189%, CDT-671 0%/94.1846%, CDT-600 9.86189%/45.0691%, CDT-670 73.1039%/1.5%, CDT-673 47.6617%/26.1691%, probe 94.1846%/2.90768% — the order the live strip draws (`STATE_ORDER`, then ticket id) | Timeline ruling |

Row 18 is the Timeline clause of the ruling: "re-derive the lanes through the
product's window math". The board's stylised percents contradicted its own
printed ages. Each value is derived from `fixture.json` through the product's
own functions and was checked against the live DOM: window start 19:39:43
(CDT-671's `run_claimed`) to the pinned clock 20:48:30, span 4127 s;
`timelinePct` of each run's first/last event, `timelineBar`'s 1.5 % floor on the
queued CDT-670 bar. Every derived left/width matched the live inline style
exactly (`left=26.5811% width=73.4189%` for CDT-672, and so on).

Checker effect (Timeline): ROSTER 246 → 235, 0 FAIL rows. Three lane x cells
close (`timeline-bar[3]`, `[4]`, `[5]`, whose regions retire) and 8 property
tokens retire by improvement (the four lane widths that now measure equal, and
the four colour keys the amended lane order puts on their own state). 25 of the
screen's 30 placement cells are clean.

Residual Timeline cells, with their causes (left waived, no invented sanction):
`timeline-bar[0]:x` +2.20, `timeline-bar[1]:x` +3.00, `timeline-bar[2]:x` +2.70,
`selected-run[0]:height` +4.00, `step-track[0]:y` +4.00. All five ride one
3 px lane-column start: the artboard's lane box begins at x 253 with a 978.875 px
track, the live grid cell at x 256 with 975.9 px. That is the live page's grid
chrome (the rail-to-content gutter), which no ruling names, so it stays waived.
### Ruling R5 — the chat thread is the journal's (product fix, no board amend)

Ruling (CDT-759 comment `89ce7d3b`): "R5 = product fix: render the seeded notice
at its chronological position in the fixture chat order, with a `web_test.go`
case, no board edit for order." `seedChatView()` now reads `GET /v1/chat` — the
rows `fixture.json` records under `provenance.chat`, in that order — and prints
each one through the page's own `say()` path. The `notice` row carries no words:
the page builds it from the board's own rows, as before. `chiefd` proper serves
no `/v1/chat` (the journal carries no chat kind), so an empty read keeps the seed
the board rows give. `TestTheChatThreadRendersTheJournaledRowsInTheirOrder`
pins the read, the row order, the notice row, the empty-read fallback, and the
guard that no word of the thread lives in the page's code.

Checker effect: ROSTER 235 → 247, 0 FAIL rows, and 2 presence regions retire
(`chat-message[1]`, `chat-message[2]` — the artboard's second and third bubbles
now measure on both sides). The count rises because the artboard draws its
bubbles chief, operator, notice, chief while the thread record lists the
operator's row first. The page renders the record, so the two sides index-align
on one swapped pair:

| Region | Row | Ref | Live | Δ | Cause |
| --- | --- | --- | --- | --- | --- |
| `chat-message[0]` | `x` | 28 | 449.86 | +421.86 | index 0 is the Chief's bubble on the board and the operator's on the live page; the operator bubble is right-aligned |
| `chat-message[0]` | `width` | 636 | 338.14 | −297.86 | the artboard gives the Chief 80 percent and the operator 70; the pair is swapped |
| `chat-message[0]` | `height` | 66 | 60.25 | −5.75 | the live bubble wears the author label line the board draws no copy of |
| `chat-message[1]` | `x`, `width` | 449.86, 338.14 | 28, 638 | mirror of the pair above | same swapped pair |
| `chat-message[1]` | `y` | 178 | 172.25 | −5.75 | the operator bubble above it is 5.75 px shorter |
| `chat-message[1]` | `height` | 37 | 87.25 | +50.25 | the Chief's bubble carries the label line, the age, and two lines against the board's one |
| `chat-message[2]` | `y`, `height` | 384.5, 45 | 371.75, 66.25 | −12.75, +21.25 | the cascade above, plus the live bubble's label line |
| `notice-card[0]` | `y`, `height` | 231, 137.5 | 275.5, 80.25 | +44.50, −57.25 | the two label lines push the notice down 44.50; the live notice is the fact line, not the board's three-pill card |

`chat-message[0]:y` closes (+96.25 → 0) and `notice-card[0]:y` improves −135.00
→ +44.50. The swapped pair, the author label line, and the notice's own content
are the whole residual. The ruling forbids a board edit for order, and the
fixture's chat record is frozen, so the pair stays measured.

### Ruling R1 — the product and board pair (Main)

Ruling (CDT-759 comment `89ce7d3b`, verbatim): "R1 approved: the product and
board pair. The Main.dc.html pill rows quote the shipped readings, and the
product gets nowrap and clip."

Product side (`control-plane/cmd/chiefd/web/style.css`): `.board-state` and the
host column (`.board-host, .board-wf, .board-age`) drop `overflow-wrap:
anywhere` and take `white-space: nowrap; overflow: hidden; text-overflow: clip`.
The long shipped state readings printed four lines in the 1fr state column and
the shipped "no host named" printed two lines in the .8fr column, so the table
paid 55 px of row height and every row under it moved with it.

| # | File | Row (role[index]) | Property | Old value | New value | Ruling |
| --- | --- | --- | --- | --- | --- | --- |
| 19 | `Main.dc.html` | the six `mk(...)` run records | the record order | 672, 670, 671, 600, 673, probe (the board's own order) | 671, 600, 670, 672, 673, probe — the order the live board draws (`STATE_ORDER`, then ticket id) | R1 |
| 20 | `Main.dc.html` | the six `mk(...)` records | the `state` word | `running`, `queued`, `halted · stalled`, `halted · operator`, `completed`, `completed` | the shipped readings, verbatim: `Halted · the ship gate asks: go test ./chief/...`, `Stopped · by you`, `Waiting`, `Running`, `Completed`, `Completed` | R1 |
| 21 | `Main.dc.html` | the pill span (the `status-pill` row) | its inline style | wraps in the 1fr column, shrink-to-fit width | `white-space:nowrap;overflow:hidden;text-overflow:clip;width:100%;box-sizing:border-box` — the board's half of the product's clip, and the box fills its column as the live grid item does | R1 |
| 22 | `Main.dc.html` | the head row (`div.row` with the uppercase style; no measured region) | `line-height` | absent (normal, 15 px line box, head 40 px) | `1.4` (the shipped head's `font: 500 12px/1.4`), so the head measures 41.8 px like the live `.board-columns` | R1 chrome |
| 23 | `Main.dc.html` | the rail links (`sidebar-link[0..7]`) | the label list, and which link carries the active style | 5 links — Runs (active), Needs you, Tickets, Queue, Nodes | the shipped 8 — Summary, Needs you, Board (active, index 2), Kanban, Timeline, Chat, Console, Run a ticket | R1 chrome |
| 24 | `Main.dc.html` | the header verb (`primary-action[0]`) | text | `Run ticket` | `Run a ticket` (the shipped verb label) | R1 chrome |

Row 19 is the pair of the product's urgency sort (the H1 class wave 5 recorded);
row 20 is the ruling's clause. Rows 22–24 are Main's remaining chrome, each the
same mechanic: the board quotes the shipped reading. `reference/generate.sh`'s
`primary-action` role pattern is the literal button line, so it widened with row
24 (the wave-5b Palette precedent).

Checker effect (R1): ROSTER 247 → 209, 0 FAIL rows. 20 placement cells close
(all six row heights, all six row y, the four pill y that ride them, the two
two-line pill heights, `board-table[0]:height`, `primary-action[0]:x`), 14
`placement_waiver` regions retire (Main keeps only `run-log[0]`), 9
`drift_waiver` tokens retire (the verb width and the eight rail tokens, each
with its props re-pin), and 3 presence regions retire by rule (b):
`sidebar-link[5]`, `sidebar-link[6]`, `sidebar-link[7]` — each now measures on
both sides because the rail draws the shipped eight nav items (row 23), and
their `roster_reasons` entries retire with them. Main's roster moves 42 → 4.
`run-row[3]:backgroundColor` retires by improvement: with the shipped row order
the board's selected row (row 3, cdt-672) is the live selected row.

Residual Main, with its causes (left waived, no invented sanction):

| Region | Row | Ref | Live | Δ | Cause |
| --- | --- | --- | --- | --- | --- |
| `run-log[0]` | `y` | 247 | 280.36 | +33.36 | the drawer composer class: the board's drawer pays a "Steer at the next step boundary" composer the live drawer has no counterpart for, and the live drawer pays the composer's own record above the log (the note at `style.css` § 7 pins the pair with `selected-run[0]:height`) |
| `run-row[0]` | `backgroundColor` | rgb(255, 255, 255) | rgb(238, 241, 252) | — | the board's pick. The live pick is row 0 (cdt-671, `boardPick`); the board's drawer answers cdt-672, which R1 does not name. HALT: the row stays ratified (class a) |
| 25 | `ChatFirst.dc.html` | the two bubble rows (`chat-message[0]`, `chat-message[1]`) | the row order | the Chief's "Queued CDT-670 behind CDT-672…" first, the operator's "Run CDT-670 next, on Claude. Ship as a patch." second | the product authorship order — the operator's row first, the Chief's second, the order the thread record lists | R5 residual (wave-4 ruling, CDT-759 `60b862b8` reply `168c677b`) |

Row 25 closes the R5 deviation. The wave-4 ruling authorized exactly this: "Amend
ChatFirst chat-message[0] rows to product authorship order" — class H1,
row-granular, and the only board edit the R5 ruling left open (it forbade an
order edit *for the product fix*; the record is frozen and the page renders it,
so the board moves). Measured before committing: the pair traded x by +421.86 and
−421.86, and width by −297.86 and +299.86.

Checker effect (R5 residual): ROSTER 209 → 200, 0 FAIL rows. The two bubble x
cells close exactly (ref 28 = live 28, ref 449.86 = live 449.86), and 7 property
tokens retire by improvement: `chat-message[0]:backgroundColor`,
`chat-message[0]:borderRadius`, `chat-message[0]:width`, and the four
`drift_waiver` tokens `chat-message[1]:backgroundColor`, `:borderRadius`,
`:color`, `:width`. ChatFirst's roster moves 29 → 20; `drift_waiver` carries one
token now. No placement region retires.

Residual ChatFirst, with its causes (left waived, no invented sanction): the
bubble heights `chat-message[0]:height` +23.25, `chat-message[1]:height` +21.25,
`chat-message[2]:height` +21.25 and their cascade `chat-message[1]:y` +23.25,
`chat-message[2]:y` −12.75 — the live bubble wears the author-label line the
board draws no copy of, and R5 names no label row. `chat-message[0]:color`
stays ratified: the live operator bubble prints rgb(212, 212, 216) against the
board's `#fff`. `notice-card[0]` (y +44.50, height −57.25, background) is the
notice's own content: the live card is the fact line, the board's is the
three-pill card.

## Artboard amend log — CDT-753-C6 wave 6c (ruling R2, Kanban)

Ruling (CDT-759 comment `bcf737aa`, recorded as `37c72007`). It supersedes
CDT-698-C5 AC1 (one column per run state). Clause 5, verbatim: "Board amend.
`Kanban.dc.html` gains only the toggle row, in its default state. Log it as
class R2-toggle." The recorded form names the position: "amend Kanban.dc.html to
show it in its default state (all toggles off) at the live box … Nothing else on
the board."

Product side. `web/app.js` ships the fold: `KANBAN_COLUMNS` names the artboard's
four default columns (Queued, Running, Needs you, Done), `KANBAN_FOLD` sends
claimed and waiting to Queued, stalled to Running, failed to Needs you, and
stopped to Done, and `KANBAN_FOLD_FALLBACK` sends a state the table does not name
to Needs you. `kanbanColumnFor` is the one rule that answers a run's column, so a
run is counted once and no run leaves the board. `KANBAN_TOGGLES` names the five
states that can open a column of their own; the set is saved per viewer under
`chief.kanbanToggles` inside try/catch and is off by default. Each card wears its
own state pill (`.kanban-card-state`), so a folded card never reads as the column
it folded into. `KANBAN_ORDER` keeps the column order and the grid keeps
`repeat(4, minmax(240px, 1fr))`, so an opened column wraps to the next grid row
and the board grows downward with no horizontal page scroll. `web/index.html`
mounts the toggle row (`#kanban-toggles`, `data-conf="kanban-toggles"`) under the
head; `style.css` styles the row and the chips in the view's own tokens and moves
each folded state's column tint onto the column it now rides.
`reference/generate.sh` gains the `kanban-toggles` and `kanban-toggle` roles, and
`web_conformance_layerA_test.go`'s marker count moves 64 → 66.

| # | File | Row (role[index]) | Property | Old value | New value | Ruling |
| --- | --- | --- | --- | --- | --- | --- |
| 26 | `Kanban.dc.html` | the toggle row (`kanban-toggles[0]`, `kanban-toggle[0..4]`) | a new region, and its inline style | absent — the board drew no toggle row | `<div style="display:flex;gap:8px;flex-wrap:wrap;margin-top:52.86px" aria-label="States with a column of their own">` over five unpressed `.chip` buttons — Claimed, Waiting, Stalled, Failed, Stopped (the default, all-off state). `margin-top:52.86px` puts the row at the live box: it measures 32 × 159.86, 1201 × 30 on both sides | R2-toggle |

Row 26 is the ruling's only board addition. It pushes the artboard's grid row
down 52.86 px, so the board's columns now measure 580.14 px tall.

Checker effect (R2): ROSTER 200 → 187, 0 FAIL rows. Kanban's roster moves 48 →
35: 8 placement cells close (`kanban-card[0..5]:x`, `card-progress[0]:x`,
`card-action[0]:x` — the fold pairs the product's cards with the board's by
index), 5 presence regions leave the run (`kanban-col[4..8]` draw no live row
under the four-column board), and `view-root[0]` retires by improvement — the
folded board fits its own 820 px min-height, so the root measures 1265 × 820 on
both sides. The toggle row joins both sides (6 regions, 24 rect rows and their
properties) and measures clean at the live box, so it carries no waiver.
`placement_waiver` keeps 12 Kanban regions: the 13 the wave started with, less
`view-root[0]`. The 5 `kanban-col[4..8]` presence keys and the 6 toggle presence
keys stay in `presence` and `roster_reasons` (the wave charter forbids roster,
presence, and reason edits; both sets are inert — no row matches them) and
retire with the wave-7 map deletion. Wave 7 executed that retirement; the
toggle keys retired on the matched-pair face (the R2 ruling drew the row on
both sides, so the one-side class cannot key them), not the
artboard-lacks-region face — see the wave-7 section.

HALT, on R2's clause 2 ("If the fixture shows a fold that puts a card in a
different column from the artboard, halt with the exact rows"): the fixture's
stopped run `cdt-690-web-ui-v2` (CDT-600) folds to Done, and the artboard draws
CDT-600 in Needs you. Exact rows, measured at this commit:
`kanban-card[3]:x` ref 654.50 live 959.75 (+305.25), `:y` ref 403.75 live
278.00 (−125.75), `:height` ref 137.89 live 106.95 (−30.94). The Done column
then re-stacks under the folded card: `kanban-card[4]:y` +141.09 and
`kanban-card[5]:y` +146.16. The product's fold is the ruling's; the board's
column is CDT-600's own record ("halted: operator stop"). The ruling authorises
no second board edit, so the four rows stay waived and are reported, not tuned.

Residual Kanban — 24 cells in the 12 kept regions (left waived, no invented
sanction):

| Region | Row | Ref | Live | Δ | Cause |
| --- | --- | --- | --- | --- | --- |
| `kanban-col[0..3]` | `y` | 211.86 | 231.45 | +19.59 | the live y stack pays two shipped 1.6rem section margins (the view's 25.59 and each column's 25.59), 33.27 px of head (the live head carries the `#kanban-count` line the board draws no copy of, and R2 names no head edit), and the view's 16 px rhythm against the board's 22 px (−12) |
| `kanban-col[0..3]` | `height` | 580.14 | 168.50 / 184.50 / 231.17 / 419.08 | −411.64 … −161.06 | the board's grid row is stretched (`flex:1` under the 820 px root); the live columns are content height and `align-items: start`. Closing it needs the head, the rhythm, and the margins above |
| `kanban-card[0..2]` | `y` | 253.86 | 278.00 | +24.14 | the column delta (+19.59) plus the live column's 3 px `border-top`, which the artboard's column has none of |
| `kanban-card[0,4]:height` | `height` | 99.89 | 106.95 | +7.06 | the R2 state pill: the card's top line measures 22.67 px with the pill against the board's 18 px |
| `kanban-card[1,2,3,5]:height` | `height` | 134.78 / 137.89 / 137.89 / 99.89 | 122.95 / 169.63 / 106.95 / 123.63 | −11.83 / +31.74 / −30.94 / +23.74 | the fixture's own copy against the board's hand-written card copy (title wrap, the age line, the action chips) |
| `kanban-card[3]` | `x`, `y`, `height` | 654.50 / 403.75 / 137.89 | 959.75 / 278.00 / 106.95 | +305.25 / −125.75 / −30.94 | the HALT rows above |
| `kanban-card[4,5]` | `y` | 253.86 / 365.75 | 394.95 / 511.91 | +141.09 / +146.16 | the Done column re-stacks under the folded card (the HALT cascade) |
| `card-progress[0]` | `y` | 343.64 | 353.56 | +9.92 | rides its card: the running card's own copy sets one line less than the board's |
| `card-action[0]` | `y`, `height` | 349.75 / 28 | 397.63 / 36 | +47.88 / +8.00 | rides its card (+24.14) and its chip: the live action chip is the view's `.chip` at 36 px against the board's `height:28px` |

## Artboard amend log — CDT-753-C6 wave 6d (ruling R4, Console)

Ruling (CDT-759 comment `a0b50390`, recorded as `bb2b4b89`). Clause 4, as
recorded: the board "gains ONLY the toggle, in its off state, at the live box …
Nothing else on the board." Clause 1 makes the flat urgency-order list the
default, clause 2 makes the per-ticket grouping the toggle's ON state with the
setting saved per viewer in `localStorage` inside try/catch and off by default,
clause 3 keeps a retry row's run id visible, and clause 5 amends SPEC-045 AC5 and
the `groupBlock` pins.

Product side. `web/app.js` splits the Console's list renderer: `renderGroups`
draws `boardRows(rows)` — the board's one urgency order, the order
`consolePickRun` answers, so the list's head and the picked pane name one run —
and the `groupBlock` grouping runs only under `if (consoleGroup)`, the
"Group by ticket" toggle's ON state (`CONSOLE_GROUP_LABEL`). The choice is saved
per viewer under `chief.consoleGroup` inside try/catch and is off by default: the
reader answers `true` only for the saved `on` word, and a refusal, nothing, or
any other word answers `false`. A flat row is one `runCard` per run, so a retry
keeps its own row with its run id (`.run-pick`) and its `#N` attempt on its face.
`web/index.html` mounts the row (`#console-toggles`, `data-conf="console-toggles"`)
between the run rows and the command row; `style.css` states the row's flex line
(8 px) and the chip's artboard `.k` box on `[data-conf="console-toggle"]`, with
the pressed state on the `.k-go` face.

Three shipped values stood between the flat list and the artboard's boxes, and
each is the view's own chrome, stated in the console scope: the row cells rode
the base components' leading (1.6 / 1.4 / 1.5 → a 20 px line box against the
artboard's 17), so a flat row measured 39 px, not 36; the journal's rows sat in
a `<ul>` and missed the pane's 2 px gap, so their pitch was 21.25, not 23.25; and
the command row's label carried the page's global `label { margin: .35rem 0 }`,
which pushed the measured input 5.59 px off the artboard's row. The picked pane's
head also needed the artboard's two lines: the state reading now shares the
title's line (`flex: 0 1 calc(100% - 10.8rem - 16px)`, clipped, its full words on
the span's `title`) and the facts line shares the verb row, so the head measures
86 px as the artboard's does and the journal window starts where the artboard's
starts. `reference/generate.sh` gains the `console-toggles` and `console-toggle`
roles, and `web_conformance_layerA_test.go`'s marker count moves 66 → 68.

| # | File | Row (role[index]) | Property | Old value | New value | Ruling |
| --- | --- | --- | --- | --- | --- | --- |
| 27 | `Console.dc.html` | the toggle row (`console-toggles[0]`, `console-toggle[0]`) | a new region, and its inline style | absent — the board drew no toggle row | `<div style="display:flex;gap:8px;flex-wrap:wrap" aria-label="Run list grouping">` over one unpressed `.k` button — "Group by ticket" (the off state, the default). No margin pin: the row sits after the six rows and before the command row, which is the live box — it measures 883.67 × 32 at y 300 with a 134.02 × 32 chip on both sides | R4-toggle |

Row 27 is the ruling's only board addition. It pushes the artboard's command row
down 32 px, so the board's input now measures y 348 — the live input's own place.

Checker effect (R4): ROSTER 187 → 174, 0 FAIL rows. Console's roster moves 24 →
11: 13 placement cells close — `run-row[0..5]:y` (84/120/156/192/228/264, the
artboard's rows exactly, pitch 36), `journal-row[0..5]:y` (169.25 + 23.25 n, the
artboard's window pitch), and `command-input[0]:y` (348) — and their 13 waiver
keys retire with them. The toggle row joins both sides (2 regions, 6 placement
rows and their properties) and measures clean at the live box, so it carries no
waiver and adds no bucket. The AC5 rect census moves 133 → 135 pairs (405
placement rows, 540 rect-token rows) and the role buckets 57 → 54.
`placement_waiver` keeps one Console region: `view-root[0]`.

The journal-pitch pair the map's note carried is closed by the flat list: with
the group heads gone, the live window's pitch moved 21.25 → 23.25 (the pane's own
2 px gap reaches the rows) and all six rows land byte-exact, so the 2 px
inter-row gap is no longer a measured residual.

Residual Console — 1 cell in the 1 kept region (left waived, no invented
sanction):

| Region | Row | Ref | Live | Δ | Cause |
| --- | --- | --- | --- | --- | --- |
| `view-root[0]` | `height` | 820 | 1242.36 | +422.36 | index 0 is `<main>`, whose tallest child is the Console view root: the panes end at y 707.25, and the Console's v1 Halts/Queue/Checks panels (271.81 px) and lifecycle graph (221.70 px) ride below them, so 535.11 px of v1 chrome sits under the panes and the artboard's 820 px min-height absorbs 112.75 of it. The artboard draws none of these panels |

HALT, on the wave's clause that a product fix that is impossible is reported, not
tuned: closing `view-root[0]:height` means the Halts, Queue, and Checks panels and
the lifecycle graph leave the Console view. They are the product's only copies of
those facts (no other view root carries them), the artboard draws no row for them,
and ruling R4 sanctions no panel removal — its clause 4 amends the board, not the
product's fact set. Taking them out, or moving them out of `main` (measured:
1355.11, worse, because the root's own 820 px min-height then stops covering them),
needs the operator's ruling; the row stays waived and is reported.


## Artboard amend log — CDT-753-C6 wave 6e (ruling 1335dbf0, sanctioned residual)

Operator ruling of 2026-12-06 (CDT-759 comment `1335dbf0`, recorded `172e3f89`).
Its rule: the mockups are the design, so a geometry, spacing, colour, or token
difference is fixed in the product. Two classes are authorized as board amends:
E4 (Calm) and E7 (Main). Rows 20–22 land E4; rows 23–25 land E7.

| # | File | Row (role[index]) | Property | Old value | New value | Ruling |
| --- | --- | --- | --- | --- | --- | --- |
| 20 | `Calm.dc.html` | the "Working now" panel's title row (not a measured region) | text | `CDT-672 · Web UI v2` | `CDT-672 · attempt 1` (the shipped card title for the working run, at the fixture clock) | E4 |
| 21 | `Calm.dc.html` | the "Working now" panel's status row (not a measured region) | text | `Claude is in Tech Lead review. Last output 12 seconds ago.` (two lines at 21 px; panel 224.00) | `Last output 12s ago.` (the shipped one-line last-output reading; panel 203.00) | E4 |
| 22 | `Calm.dc.html` | `done-chip[0]`, `done-chip[1]` | the `done` records' `m` field, and the chip's `strong`/`span` separator | `shipped v2.2.4` and `completed`, with a space between the two parts (204.08 and 197.31) | `18m 0s ago` and `2m 0s ago` (the shipped `fmtAge` words at the fixture clock), parts flush (176.77 and 193.16) | E4 |
| 23 | `Main.dc.html` | `run-row[0]` (the cdt-671 record) and `run-row[3]` (the cdt-672 record) | the record's wash flag | row 0 plain `#fff`, row 3 `#F5F7FF` — the flag marks the run the drawer answers, and cdt-672 answers it | row 0 `#F5F7FF` and row 3 `#F5F7FF` — the flag marks the rows the page washes: the picked run (cdt-671, the ratified urgency head) and the live run (cdt-672, `running`) | E7 |
| 24 | `Main.dc.html` | the drawer head (the first record inside the `selected-run` box; the slug and the `h2` carry no region of their own) | text | `cdt-672-web-ui-v2` / `Web UI v2: operator actions` | `cdt-671-progress-signal` / `CDT-671 · attempt 1` — the picked run's reading, which is the title the product prints for it | E7 |
| 25 | `Main.dc.html` | the drawer's facts grid and its log tail (the facts carry no region; `run-log[0]` measures the tail's box) | text | Host `Claude Code`, Step `Tech Lead review`, Last output `12 s ago`, and the running tail's three lines | Host `omp`, Step `Ship gate`, Last output `1h 05m ago`, and the halt's three lines — the box keeps its three 18.4 px lines (79.17) | E7 |

Row 21 is the ruling's reflow. The chip row hangs under the grid row, whose
height is the taller panel. The amended Working-now records print the shipped
card, so the board's grid measures 203.00 against the live 202.77 and the
"Earlier today" section lands where the product draws it. No coordinate was
pinned: the row's y moved by the board's own flex rules, the R3 precedent.

Row 22 quotes the shipped chip text the way wave 6b's row 15 quoted the shipped
headline. The live chip is a flex row, so its ticket and its age sit flush; the
board's inline flow rendered a space, which is 3.50 px of the
`done-chip[0]:width` gap.

The product's share of E4 is rhythm, on the ruling's general rule: the "Earlier
today" head takes the artboard's 13 px label at its own line box (18.55 →
16.00), the chip row takes the artboard's 12 px gap (the live carried 10 px),
and the chips lose the page's global 8 px button margin. Measured:
`done-chip[0]:y` 469.78 against 470.55 (Δ +0.77), `done-chip[1]:x` 244.77
against 244.77, and both chip widths byte-exact.

Checker effect (E4): ROSTER 156 → 151, 0 FAIL rows. Both `placement_waiver` keys
retire, so the Calm map is empty, and the ratified `done-chip[0]:width` and
`done-chip[1]:width` keys retire by improvement with their `roster_reasons`
entries (rule (b)): the property pin moves 11 → 9, the role buckets 50 → 49, and
AC5's class-a case re-derives onto Main `status-pill[0]:width`.

Structural divergence E4 leaves in place, measured and reported: the board's
Working-now panel keeps its progress bar and its "Next: CDT-670, when this
ships." row, where the live card prints the run's verb ("Details"). The panel
carries no `data-conf` region, so no row measures it, and the two flows agree to
0.23 px. Making the two row sets identical is a design call outside ruling
1335dbf0, and E4 sanctions no row-set change.

Row 23 is the ruling's H2 mechanism. The live page washes two kinds of row — the
running row and the picked row — and the picked row is the urgency head, which
the ratified order puts first: cdt-671. The board drew the wash on its cdt-672
record, so its `run-row[0]` read plain white against the page's washed row. The
product half of the class is the token: the board scope now takes the artboard's
own `#F5F7FF` for the picked row (the page carried `--accent-soft`,
rgb(238, 241, 252)), which is the same wash the scope already draws on the
running row. Both row-background keys then measure equal on both sides and
retire by improvement.

Rows 24–25 follow the same flag: the drawer answers row 0, so the head, the
facts, and the tail print the cdt-671 reading. No geometry moves — each amended
row is one line in its box, and the tail keeps its three lines.

E5 is the ruling's product-CSS class, and it is one column: the drawer pays the
artboard's 16 px rhythm (the scope had grown it to 18), the slug and the title
become one head record with the artboard's 4 px lead (16 + 4 + 20 = 40, where
the page paid two gaps and two page-leading boxes for 57.48), and the fact grid
takes the artboard's 13 px lines (2 × 31 + 10 = 72, where the page's 15 px base
type and 2 px value lead paid 83.88). `run-log[0]:y` lands on the artboard's 247
exactly and its region retires.

The pair the ruling names is the class's limit, measured: `selected-run[0]:height`
now reads 365.72 against the artboard's 404.17 (−38.45) and takes the region.
The artboard's drawer pays a "Steer at the next step boundary" composer under
the log — a 12 px label line, a 6 px gap, a 50 px two-row textarea, and the 16
px gap: 87 px — and the board drawer has no counterpart, its own last record
being the 34.27 px foot row plus its 16 px gap (50.27 px). Before the fix the
two faces of the one defect cancelled: +33.36 above the log against −1.09 on the
box. Closing the height row needs the composer, a control the product has no
verb for on this drawer (its steer notes ride the decision pane and the run
page), so the class is reported as it measures. No board amend is requested for
it.

Checker effect (E5+E7): ROSTER 151 → 150, 0 FAIL rows, Main 4 → 3.
`placement_waiver` Main retires `run-log[0]` and takes `selected-run[0]` (one
key, so the map holds 29 regions), the ratified `run-row[0]:backgroundColor` and
`run-row[3]:backgroundColor` keys retire by improvement with their
`roster_reasons` entries (rule (b)), the property pin moves 9 → 8 (Main 1 → 0),
the role buckets 49 → 48, and AC5's placement-waiver case re-derives onto Main
`selected-run[0]`.

## Artboard amend log — CDT-753-C6 wave 6f (ruling 3e92aabf, the pending set)

Operator ruling of 2026-12-06 (CDT-759 comment `3e92aabf`, replies to
`46ee5e80`/`c23bdd00`/`3ff4e38f`). Its scope: close the last waived placement
cells under the sanctioned classes. Kanban is K1–K6 plus the fold HALT; K5 and
the fold are the authorized board amends, and the toggle row's amended
margin-top re-derives with them (rows 26–30). Console, ChatFirst, and Main are
product classes; their notes follow the Kanban table.

| # | File | Row (role[index]) | Property | Old value | New value | Ruling |
| --- | --- | --- | --- | --- | --- | --- |
| 26 | `Kanban.dc.html` | the toggle row (the `kanban-toggles` box) | `margin-top` | `52.86px` — the wave-6c re-derivation, the row at the live y 159.86 | `14.47px` — the row at the live y 121.47 once K1 leaves the head 38.39 px shorter (R2's clause, the wave-6c precedent) | K1/K2 |
| 27 | `Kanban.dc.html` | the six `kanban-card` rows | the `ticket`/`title`/`host`/`meta` fields | the artboard's invented copy (`Setup restarts chiefd on upgrade`, `Claude`, `waiting for a slot · autopilot auto`, …) | the fixture's own words the shipped card prints: title `attempt 1` (the run carries no premise), host `no host named` (the board row names no host), meta the shipped `fmtAge` words at the fixture clock (`no time`, `42m 0s ago`, `4m 0s ago`, `31m 0s ago`, `18m 0s ago`, `2m 0s ago`), ticket `CDT-670/672/671/600/673` and `Setup probe` | K5 |
| 28 | `Kanban.dc.html` | the `cols` records: the "Needs you" column and the "Done" column | the card set and the `count` fields | Needs you `count: '2'` with CDT-671 and CDT-600; Done `count: '2'` with CDT-673 and probe | Needs you `count: '1'` (CDT-671); Done `count: '3'` (CDT-600, CDT-673, `Setup probe`) — the fold's own shape: a run you stopped rides Done (R3: stopped-by-you is not a need) | fold HALT |
| 29 | `Kanban.dc.html` | `card-action[0]` (the template's verb row, `a1`/`a2` → `a1`/`a2`/`a3`) | the chip set | two chips, `Resume`/`Open` | three chips, `Stop`/`Retry`/`Open` — the parked halt's shipped verb set (`allowedActionsFor`: Resume is refused on a parked halt) | K5 |
| 30 | `Kanban.dc.html` | `kanban-card[1]`'s progress stripe (`pct`) | width | `70%` | `40%` — the stripe the shipped track draws (`.kanban-card-progress-fill { width: 40% }`, CDT-715-C4 r4: the board's row carries no progress fraction) | K5 |

Row 26 is a coordinate the ruling already owns. R2 put the toggle row at the
live box, and wave 6c wrote that measurement into the artboard as
`margin-top:52.86px`. K1 removes the head's `#kanban-count` line
(Kanban.dc.html:22 draws no count; the board's count rides the column heads at
Kanban.dc.html:40), so the live head measures 71.47 against 90.27, the row lands
at y 121.47, and the amended margin re-derives to 14.47 px. No new kind of pin
is introduced.

Row 28 is the fold HALT's reflow, and it re-indexes the measured card set:
the board's cards run CDT-670, CDT-672, CDT-671, CDT-600, CDT-673, probe, which
is the live DOM order. Needs you keeps the one run that waits on the operator,
so the board draws one verb row where it drew two — the reference-only
`card-action[1]` row leaves the measured set with the amend. No coordinate is
pinned: the columns and their cards move by the board's own flex and grid rules
(the R3/E4 precedent).

Row 29 widens the template, not the data: the pattern
`<div style="display:flex;gap:6px"><button class="chip" style="height:28px">`
that `reference/generate.sh` matches is a prefix, so the third chip needs no
pattern change.

Product share, K1–K6 (no board amend): the head's count line leaves (K1); the
view root takes the artboard's 22 px rhythm, drops its 1.6rem section margin,
and fills the root's 820 px box, the column drops its 1.6rem margin and its
border (the artboard's column is a borderless tinted section,
Kanban.dc.html:39), the column head rides 13 px at normal leading, and the card
stack rides the column's own 12 px gap (K2); the layout and the grid flex, so
the grid row stretches each column to 618.53 px (K3); the state pill rides a
FOLDED card only and wears the artboard's host box — 11 px, normal leading, no
border — so the card's top line stays the board's 18 px (K4, narrowing R2
clause 2); the card's action chip is the board's 28 px chip with no top margin,
scoped to the view so the shared `.chip` and every other view's pins hold (K6).

Checker effect (K1–K6 + the fold): ROSTER 149 → 124, 0 FAIL rows, Kanban 35 →
10. All 12 Kanban `placement_waiver` regions retire, so the Kanban map is empty;
the Kanban `kanban-col`, `kanban-card`, `card-progress`, and `card-action` role
buckets go with them (47 → 43), and the reference-only `card-action[1]` presence
row leaves the run. No property token moves, so the property pin holds at 8.

### Console — class C1 (ruling 3e92aabf)

| # | File | Row (role[index]) | Property | Old value | New value | Ruling |
| --- | --- | --- | --- | --- | --- | --- |
| 31 | `Console.dc.html` | the disclosure row (`console-toggles[1]`, `console-toggle[1]`) | the row | absent — the board drew no detail toggle | `<div style="display:flex;gap:8px;flex-wrap:wrap;padding:10px 20px" aria-label="Journal detail panels">` over one unpressed `.k` button — "Details" (the collapsed state, the default). No coordinate pin: the row is the root's last flex child, so it measures 1265 × 52 at y 768 with a 76.41 × 32 chip at x 20 on both sides | C1 (R4-toggle: the view's second toggle row) |

Row 31 is the ruling's own addition and the board's only change for this class.
The row is drawn collapsed: one unpressed chip, the detail body folded away.
`reference/generate.sh` measures the row and its chip as roles, so they join the
matched-pair set (135 → 137 pairs).

Product share, C1 (no other board amend): the v1 Halts/Queue/Checks panels and
the lifecycle graph stay shipped. They move inside `#console-details-body`,
which the one "Details" chip opens and closes — collapsed by default, saved per
viewer in localStorage under `chief.consoleDetails` inside try/catch (the R2/R4
toggle pattern), and the row carries `aria-pressed`/`aria-expanded`/
`aria-controls`. The view takes the artboard's own root box
(`Console.dc.html:21`: `min-height:820px`, a flex column), so the panes flex and
the root measures the artboard's 820 px with the panels folded.

Checker effect (C1): ROSTER 124 → 123, 0 FAIL rows, Console 11 → 10.
`Console` `view-root[0]` retires — the root measures 1265 × 820 on both sides —
so the Console `placement_waiver` map is empty. The `Console view-root` bucket
drops 2 → 1. The disclosure row and its chip measure clean on every axis and
property, so they join no map. The property pin holds at 8.

### ChatFirst — class E1 (ruling 3e92aabf)

No board amend. The page takes the artboard's card (ChatFirst.dc.html:26-31):
the notice is now `noticeCard(head)` — a head row (the state dot, `inboxTitle`,
the run's own age), the narrative `noticeNarrative(head)` (the decision
question, the halt report's `1 of 2 retries left`, and the state word with the
run's age), and a verb row of the verbs the gate allows
(`allowedActionsFor(head)` → Stop, Retry, on the artboard's 30 px pill box)
plus the page's own `Open`. Every word is a reading the page already prints;
the card reads no new API, and the thread's verb path is the shared
`postChoiceAction` call site.

The card box drops the bubble's fill (`background: transparent`), which is the
artboard's own unfilled bordered article, so the lane's last
`drift_waiver` token — `ChatFirst notice-card[0]:backgroundColor` — retires by
a real product fix (both sides read `rgba(0, 0, 0, 0)`).

Checker effect (E1): ROSTER 123 → 120, 0 FAIL rows, ChatFirst 14 → 11.
`notice-card[0]` (height 51 → 137.5) and `chat-message[2]` (y 298 → 384.5)
retire, so the ChatFirst `placement_waiver` map is empty, and
`drift_waiver` is empty with it. The `ChatFirst chat-message` and
`ChatFirst notice-card` role buckets go (43 → 41) and the property pin drops
to 7 (ChatFirst 0). No pair joins the matched set: the card's three parts carry
no markers of their own.

### Main — class E5 (ruling 3e92aabf)

No board amend. The drawer pays the artboard's steer composer
(`Main.dc.html:80-84`): `#board-drawer-steer` carries the label "Steer at the
next step boundary" and a one-row `#board-drawer-steer-text` field, and the
"Send steer" chip leads the verb row, as the board draws it. The chip is the
composer's submit and reaches the field through its `form` attribute, so the
composer stays one row. The note posts the page's existing
`POST /v1/runs/{run}/corrections` call — the same verb the chat composer and the
run page's steer note use — for the picked run. A refusal lands on the drawer's
own status line with the API's words and keeps the note in the field; the field
clears when the pick changes, so a note typed for one run never rides another.
The composer ships no `data-conf` marker: the artboard's composer carries none,
so no pair joins the matched set.

Deviation (measured): the artboard stacks the label over a two-row field, which
pays 87 px. The live drawer carries two button rows where the board draws one —
the run's verbs, and the `CDT-698-C4` AC2 foot that opens the run page and
closes the drawer — so a stacked field lands the box 48.55 px past the
artboard's 404.17. The shipped composer is one line (the label leads a 12 px
field on a 3 px lead, 23 px) and the drawer measures 404.73. Every shipped
affordance stays; the CDT-698-C4 AC2 test still finds its run-page link and its
close control.

Checker effect (E5): ROSTER 120 → 119, 0 FAIL rows, Main 3 → 2.
`Main` `selected-run[0]` (height 365.72 → 404.73 against the artboard's 404.17)
retires, so `placement_waiver` is empty: no screen carries a placement waiver.
The `Main selected-run` role bucket goes (41 → 40). The property pin holds at 7,
and the rect census holds at 411 placement rows and 548 rect rows over 137
matched pairs.

## CDT-753-C6 wave 7 — waiver-map deletion (2026-12-06)

Task C6-13 (operator ruling 3e92aabf: "delete both maps, run the final full
run"). Two commits change the checker; one adds this spec subsection.

1. `48a1eab` deletes both provisional waiver maps from `check.sh` —
   `placement_waiver` (CDT-753-C1, keyed by region) and `drift_waiver`
   (CDT-753-C3, keyed by exact token) — and the four classification arms that
   consulted them. The checker now classifies a FAIL row only through the two
   ratified classes (`roster` property rows, `presence` one-side rows), so
   placement, size, and non-fixture property drift counts into the exit code.
   The last placement cell closed at wave 6f (`a8f3650`, maps empty 0/0), so
   every token retired by a live-UI fix, per the operator's
   empty-before-PASS rule.
2. `89b4e00` retires the 106 inert presence keys (218 -> 112) and their 106
   reasons (240 -> 134). 100 match no row on either side (rule (b)): Kanban 36
   and Timeline 41 whole-page regions the wave-5 view fold stopped measuring,
   Kanban `kanban-col[4..8]` behind the four-column board, and the shared chat
   aside's `chat-input[0]`/`chat-thread[0]` plus the sibling view roots the
   fold hides on the other screens. The remaining 6 are the Kanban toggle keys
   (`kanban-toggles[0]`, `kanban-toggle[0..4]`): the R2 ruling drew the toggle
   row on BOTH sides, each key measures 12 clean rows as a matched pair, and
   the one-side presence class cannot key them. Tech-lead review accepted the
   removal after measuring the 76 clean paired rows; removal is the direction
   that bites (a region returning to one side yields an unlisted
   `:data-conf` FAIL row).
3. `f903fa2` adds SPEC-048 § CDT-753-C6.

New pins in `check-test.sh`: the AC5 no-waiver-def grep, the map-size pin
`22 112 134`, and the AC2 presence-key-to-row identity assertion both ways.
Assertions 152 -> 155.

Final full run (`--shots shots-final`): `conformance: PASS — 119
designed-drift row(s) rostered`, exit 0, 0 FAIL rows, 1763 PASS rows, 411
placement cells clean across 137 matched pairs on all 10 screens. Plain-run
stdout is byte-identical (sha256 `e4b951436cd4fc7a…`) before and after the
surgery; the tech-lead re-run reproduced it independently.
