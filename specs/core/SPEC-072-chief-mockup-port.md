# SPEC-072: Chief Mockup Port — ui.css Stylesheet, Mockup Markup, Phone Shell, and Render-Review Gate

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-25

**Covers**: `specs/core/SPEC-072-chief-mockup-port.md` (new); `specs/TDD.md`; `docs/mockups/chief-linear/ui.css`; `docs/mockups/chief-journey/needs.html`, `docs/mockups/chief-journey/runs-list.html`, `docs/mockups/chief-journey/runs-board.html`, `docs/mockups/chief-journey/runs-timeline.html`, `docs/mockups/chief-journey/run-detail-overlay.html`, `docs/mockups/chief-journey/run-ticket-dialog.html`, `docs/mockups/chief-journey/chat.html`, `docs/mockups/chief-journey/today.html`, `docs/mockups/chief-journey/phone-needs.html`, `docs/mockups/chief-journey/phone-run-detail.html`, `docs/mockups/chief-journey/JOURNEY.md` (source of truth, read-only); `control-plane/cmd/chiefd/web/style.css`, `control-plane/cmd/chiefd/web/app.js`, `control-plane/cmd/chiefd/web/index.html`, `control-plane/cmd/chiefd/web/css-lint.awk`; `control-plane/cmd/chiefd/web/test-chief-design-system.sh`, `control-plane/cmd/chiefd/web/test-chief-live-data.sh`, `control-plane/cmd/chiefd/web/test-chief-shell.sh`, `control-plane/cmd/chiefd/web/test-chief-runs.sh`, `control-plane/cmd/chiefd/web/test-chief-run-detail.sh`, `control-plane/cmd/chiefd/web/test-chief-run-ticket.sh`, `control-plane/cmd/chiefd/web/test-chief-needs.sh`, `control-plane/cmd/chiefd/web/test-chief-chat-today.sh`, `control-plane/cmd/chiefd/web/test-shots-lib.sh`, `control-plane/cmd/chiefd/web/conformance/mockup-fixture.json`, `control-plane/cmd/chiefd/web/conformance/mockup-stage.sh`, `control-plane/cmd/chiefd/web/conformance/check-mockup-pixels.sh`; `control-plane/cmd/chiefd/web/conformance/geometry.js`, `control-plane/cmd/chiefd/web/conformance/check-geometry.sh`; `control-plane/cmd/chiefd/web_test.go`; `control-plane/test.sh`; `control-plane/chief/output.go`, `control-plane/chief/stream.go`, `control-plane/chief/output_timestamp_test.go`; `control-plane/cmd/chiefd/web/conformance/live/record.sh`, `control-plane/cmd/chiefd/web/conformance/live/make-snapshot.py`, `control-plane/cmd/chiefd/web/conformance/live/snapshot.json`, `control-plane/cmd/chiefd/web/conformance/phone-no-mockup.sh`; `.github/workflows/smoke.yml`

---

## Overview

Chief's live UI does not look like the approved mockups. Earlier rounds patched
the 4,184-line `control-plane/cmd/chiefd/web/style.css` one defect at a time;
on 2026-12-24 the operator rejected the result and rewrote CDT-904 (fresh run
r7) to port the mockups as-is. The approved source of truth is already in the
repo: the ten HTML screens and their light/dark PNGs under
`docs/mockups/chief-journey/`, the 95-line shared `docs/mockups/chief-linear/ui.css`,
and `docs/mockups/chief-journey/JOURNEY.md` sections 1–5 for navigation and
clicks. Chief is `control-plane/cmd/chiefd/web/` (`index.html`, `app.js`,
`style.css`).

The operator's picks are already recorded: run detail is the full-width overlay
(`run-detail-overlay.html`, not `run-detail-panel.html`) and Run a ticket is the
centred dialog (`run-ticket-dialog.html`, not `run-ticket-bar.html`). The
mockups and `ui.css` are not edited.

Spec numbering: master already carries SPEC-063 through SPEC-071, including
SPEC-069 CDT-954, SPEC-070 CDT-957 (v2.10.55), and SPEC-071 CDT-862
(v2.10.60). This rebase resolves the SPEC-071 collision by renumbering the
mockup-port spec to SPEC-072. This branch carried a stale
`specs/core/SPEC-064-chief-live-data-polish.md` from the rejected approach and
a branch-only SPEC-066 mockup-port file after master claimed SPEC-066 for
CDT-885. This ticket takes SPEC-072 as the next free number across master and
the branch, removes the stale branch-only SPEC-064 file, and renumbers the
mockup-port spec so the rebase has no index collision.

## Design decision

- **Stylesheet port.** `style.css` is replaced by the content of
  `docs/mockups/chief-linear/ui.css` plus each mockup page's own `<style>`
  block (at most 17 lines each) scoped to that screen; everything else in the
  old `style.css` is deleted. A rule is added only for a live-data state that
  has no mockup, built from `ui.css` tokens only. Target: fewer than 400 lines.
  Both `#light` and `#dark` themes come from the same tokens.
- **Markup port.** `app.js` renders the same element structure and class names
  as each mockup page: the same `aside`/`nav`/`.foot`, the same
  `main > header` with `h1`, tabs, and buttons, and the same row and column
  markup. The mockup HTML is the template, filled with live data. No new
  wrappers or class names.
- **Screen map.** Needs you → `needs.html`. Runs list, board, timeline →
  `runs-list.html`, `runs-board.html`, `runs-timeline.html`. Run detail →
  `run-detail-overlay.html` only. Run a ticket → `run-ticket-dialog.html`
  only; its header button is the mockup's small header button on every page,
  plus ⌘K. Chat → `chat.html`. Today → `today.html`. Phone (390 px) →
  `phone-needs.html` and `phone-run-detail.html`; Runs, Chat, and Today at
  phone width use the same phone shell, header, and row pattern as
  `phone-needs.html`, with no desktop sidebar.
- **States with no mockup.** Loading, empty, error, a long title, and many
  rows use the mockup's own elements. Loading shows a quiet `Loading…` line in
  the list area and never an empty-state sentence. Empty shows one line of
  `t3` text. Long text truncates on one line with an ellipsis and a `title`
  tooltip. No box, card, or explanatory developer text is added.
- **Behaviour stays.** Every API call, route, keyboard shortcut, and action
  Chief has today is kept; only markup and styles change. A mockup element
  Chief has no data for is left out; a Chief action the mockup lacks is placed
  where the mockup puts that screen's actions, styled like the mockup's
  buttons.
- **Tests.** The existing `test-chief-*.sh` lanes move their selectors and
  pins to the ported markup: every behaviour check (routes, clicks, actions,
  keyboard, data shown) stays, and only checks that pin the old look are
  deleted. The old design-system lint is replaced by one check: `style.css`
  uses only colours and sizes from the `ui.css` tokens and is under 400 lines.
  One structure check per screen asserts Chief's rendered DOM has the same
  landmark elements and class names as its mockup HTML (header `h1`, tabs,
  header buttons, row columns).
- **By-eye render gate.** Every screen is rendered from the static data
  snapshot the existing shot lanes use (`test-shots-lib.sh`, image
  `chief-conformance:cdt-714`, no network) at 1440×900, 1280×820, and 390×844
  (phone screens), light and dark, into `/tmp/CDT-904-renders/after/`. Each
  render is compared with its mockup PNG until only data text differs, and
  `MATCH.md` records one line per render. The run halts with the directory
  path for driver review; the driver compares every render and the operator
  approves the look; no ship before both; then one patch `/release`.

## Acceptance criteria

### CDT-904

- **AC1.** Stylesheet port and token check: `control-plane/cmd/chiefd/web/style.css` is the content of `docs/mockups/chief-linear/ui.css` plus each mockup page's own `<style>` block (at most 17 lines each) scoped to its screen, and nothing else — no rule from the old `style.css` survives; both `#light` and `#dark` themes come from the same ui.css tokens; every colour and size in the sheet is defined in those ui.css tokens or in the mockup's per-screen style block; and the sheet is under 400 lines. The old design-system lint is replaced by one check enforcing the token-only colour/size rule and the under-400-line cap.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-design-system.sh
- **AC2.** Mockup markup parity: `app.js` renders each screen with the same element structure and class names as its mockup HTML, copied as the template and filled with live data — Needs you (`needs.html`); Runs in `runs-list.html`, `runs-board.html`, and `runs-timeline.html`; run detail as the full-width overlay `run-detail-overlay.html` over the dimmed list (not `run-detail-panel.html`); Run a ticket as the centred dialog `run-ticket-dialog.html` (not `run-ticket-bar.html`); Chat (`chat.html`); Today (`today.html`); phone Needs (`phone-needs.html`); and phone run detail (`phone-run-detail.html`) — with phone-width Runs, Chat, and Today using the `phone-needs.html` shell, header, and row pattern; no invented wrapper or class name; and one structure check per screen compares Chief's rendered DOM with its mockup HTML for the same landmark elements and class names (the desktop `aside`/`nav`/`.foot`, `main > header` with `h1`, tabs, and header buttons, row columns, board columns, timeline lanes, overlay tabs, and dialog form). Phone Chat keeps the chat thread and composer landmarks inside the phone shell instead of substituting run rows.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-design-system.sh
- **AC3.** States with no mockup use the mockup's own elements: loading shows a quiet `Loading…` line in the list area and never an empty-state sentence; empty shows one line of `t3` text; error uses the mockup's own elements; a long title truncates on one line with an ellipsis and a `title` tooltip; many rows keep the mockup's row pattern; no box, card, empty bordered placeholder, or explanatory developer text is added. Board card text wraps unbroken names inside the card; the one-line row-title ellipsis contract stays on list and phone rows.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-live-data.sh
- **AC4.** Behaviour stays: every API call, route, keyboard shortcut, and action Chief has today is kept; where the mockup shows an element Chief has no data for it is left out, and where Chief has an action the mockup lacks it is placed where the mockup puts that screen's actions and styled like the mockup's buttons; the existing Chief lanes (`test-chief-*.sh`) move their selectors and pins to the ported markup, delete only checks that pin the old look, keep every behaviour check (routes, clicks, actions, keyboard, data shown), and all Chief lanes plus the Go web suite pass (`bash control-plane/test.sh` exits 0). Live chiefd renders use one outcome bar per overlapping run with no phase label, an hour-aligned window that keeps now inside, and only overlapping rows; Today decisions are newest-first without status icons and running summaries share folded live rows; phone Chat is the thread with composer padding; output rows are Markdown-free with mockup section spacing; release-watch rows read Completed in board, list, timeline, and detail; dark roots use native dark scrollbars.
  Verify: bash control-plane/test.sh
- **AC5.** Phone at 390 px: no desktop sidebar renders on the phone; every phone screen — Needs you, the run-detail sheet over the dimmed list, and Runs, Chat, and Today in the phone-needs shell, header, and row pattern — paints within its 390 px frame with the document scroll width equal to the client width (no horizontal cut), its leftmost painted content inside the mockup's 16 px gutter, and every control reachable inside the frame and not clipped or covered by the phone bar or rail.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-design-system.sh
- **AC6.** Run a ticket header button: on every page (Needs you, Runs list/board/timeline, Chat, Today) the header's Run a ticket control has the mockup header button's size and position — the `.b.p` token size (26 px high, 10 px side padding, 13 px icon, 6 px gap, 12 px 600-weight label) with its right edge at the mockup header's right inner gutter — and opens the centred dialog; `⌘K` and `Ctrl+K` still open the dialog from anywhere.  
  Verify: bash control-plane/cmd/chiefd/web/test-chief-shell.sh
- **AC7.** [process] By-eye render test gate: every screen in AC2 is rendered from the static data snapshot the existing shot lanes use (`test-shots-lib.sh`, image `chief-conformance:cdt-714`, no network) at 1440×900, 1280×820, and 390×844 (phone screens) in light and dark into `/tmp/CDT-904-renders/after/` as `<screen>-<width>-<light|dark>.png`; each mockup-backed render is viewed side by side with its matching mockup PNG and compared for spacing, padding, alignment, font size and weight, control sizes, column widths, icon size, and colours; every difference is fixed and re-rendered until a viewer could not tell from layout alone which image is the mockup (data text may differ; layout may not); phone-runs, phone-chat, and phone-today have no mockup and are `no mockup, eye check only`; `/tmp/CDT-904-renders/after/MATCH.md` records 36 fixture comparisons with their mockup and `matches` or the remaining difference, plus six phone EYE CHECK rows, and no comparison leaves a remaining difference; renders stay under `/tmp` and no PNG is committed. Live renders use the fresh GET snapshot and `MATCH.md` prints its provenance `recorded` value; fixture pixel shares remain at or below 2% on blocked views.
- **AC8.** [process] Driver render-review gate: the run halts with the render directory path `/tmp/CDT-904-renders/after/` for driver review before ship; the driver compares every render with its mockup and the operator approves the look; no ship or release happens before both; after approval the change is released as one patch with `/release`.

## Alternatives considered

- **Patch the old `style.css` one defect at a time** — rejected: earlier rounds did this and the operator rejected the result; the ticket orders a wholesale port.
- **Reinterpret or restyle the mockups with new wrappers and class names** — rejected: the mockups are the approved source of truth; class names and structure are copied as-is.
- **Keep the run-detail panel (`run-detail-panel.html`) or the command bar (`run-ticket-bar.html`)** — rejected: the operator picked the full-width overlay and the centred dialog.
- **Keep the desktop sidebar on the phone** — rejected: the phone mockups have no desktop sidebar; Runs, Chat, and Today at phone width use the `phone-needs.html` shell, header, and row pattern.
- **Keep the old design-system lint alongside the new check** — rejected: the old lint pins the replaced stylesheet; it is replaced by the token/line check and the per-screen structure check.

## MUST

- `control-plane/cmd/chiefd/web/style.css` MUST be the content of `docs/mockups/chief-linear/ui.css` plus the per-screen mockup `<style>` blocks scoped to their screens, MUST use only ui.css token colours and sizes, MUST be under 400 lines, and MUST NOT retain old rules.
- `app.js` MUST render each screen with the mockup HTML's element structure and class names, MUST NOT invent wrappers or class names, and MUST build only the `run-detail-overlay.html` detail variant and the `run-ticket-dialog.html` Run a ticket variant.
- Phone (390 px) MUST show no desktop sidebar; Runs, Chat, and Today at phone width MUST use the `phone-needs.html` shell, header, and row pattern.
- Loading MUST show a quiet `Loading…` line in the list area and never an empty-state sentence; empty MUST show one line of `t3` text; long text MUST truncate on one line with an ellipsis and a `title` tooltip; no box, card, or explanatory developer text may be added for loading, empty, or error states.
- Every API call, route, keyboard shortcut, and action Chief has today MUST be kept; a mockup element Chief has no data for MUST be left out; a Chief action the mockup lacks MUST sit where the mockup puts that screen's actions and MUST be styled like the mockup's buttons.
- The Chief lanes MUST keep every behaviour check and MUST delete only checks that pin the old look; the old design-system lint MUST be replaced by the token-only colour/size and under-400-line check, and one structure check per screen MUST compare Chief's rendered DOM landmark elements and class names with its mockup HTML.
- Every mockup-backed screen MUST be rendered and compared by eye with its mockup PNG at 1440×900, 1280×820, and 390×844 in light and dark; phone-runs, phone-chat, and phone-today MUST be rendered as six `no mockup, eye check only` rows, and `/tmp/CDT-904-renders/after/MATCH.md` MUST record 36 comparisons with no remaining difference plus those six eye-check rows.
- Renders MUST stay under `/tmp` and no PNG or `/tmp` artefact may be committed.
- The run MUST halt with `/tmp/CDT-904-renders/after/` for driver review, MUST NOT ship before driver review and operator approval, and MUST release as one patch with `/release` only after both.

## Test

- `bash control-plane/cmd/chiefd/web/test-chief-design-system.sh` — AC1, AC2, AC5: the replaced token/size lint and under-400-line check; one rendered-DOM-vs-mockup structure check per screen; the 390 px phone shell checks (no desktop sidebar, no horizontal cut, content in the gutter, controls reachable).
- `bash control-plane/cmd/chiefd/web/test-chief-live-data.sh` — AC3: loading, empty, error, long-title, and many-row states use the mockup elements with no placeholder box or developer text; offline snapshot render checks stay byte-only.
- `bash control-plane/cmd/chiefd/web/test-chief-shell.sh` — AC6: the Run a ticket header control's size and right-edge position on every page, the dialog open seam, and the updated shell pins.
- `bash control-plane/cmd/chiefd/web/test-chief-runs.sh`, `bash control-plane/cmd/chiefd/web/test-chief-run-detail.sh`, `bash control-plane/cmd/chiefd/web/test-chief-run-ticket.sh`, `bash control-plane/cmd/chiefd/web/test-chief-needs.sh`, `bash control-plane/cmd/chiefd/web/test-chief-chat-today.sh` — AC4: behaviour checks on the ported markup (routes, clicks, actions, keyboard, data shown), with old-look pins replaced and no behaviour check removed.
- `bash control-plane/test.sh` — AC4: the Go web suite and every Chief lane exit 0.
- `bash docs/mockups/chief-journey/test-journey-mockups.sh` — the mockups and `ui.css` remain unedited and pass their own gate.
- `bash control-plane/cmd/chiefd/web/conformance/check-mockup-pixels.sh` — AC7: 36 fixture comparisons are <= 2% plus 6 EYE CHECK rows (`no mockup, eye check only`) for phone-runs/chat/today, the marked fixture section preserves the live MATCH.md record, and the phone notes keep rail/bar/fab outside the pixel compare.

## Validation

- Source of truth at baseline: ten mockup HTML screens and their light/dark PNGs under `docs/mockups/chief-journey/`; `docs/mockups/chief-linear/ui.css` is 95 lines; `docs/mockups/chief-journey/JOURNEY.md` sections 1–5 name the routes and clicks.
- Old sheet: `control-plane/cmd/chiefd/web/style.css` is 4,438 lines at branch HEAD and is replaced wholesale; the new sheet's under-400-line and token-only rules are the new lint's proof.
- Lanes: the five Chief screen lanes and the design-system, shell, and live-data lanes currently pin old class names and CSS; AC4 requires retargeted selectors/pins and retained behaviour rows, and `bash control-plane/test.sh` proves the suite.
- Numbering: SPEC-072 is free across master (SPEC-063 through SPEC-071, including SPEC-069 CDT-954, SPEC-070 CDT-957, and SPEC-071 CDT-862) and the branch; the branch-only `specs/core/SPEC-064-chief-live-data-polish.md` is removed in this commit so SPEC-064 stays master's `chief-phone-channel` spec; the branch-only SPEC-066 mockup-port path is renamed to SPEC-072 so master's SPEC-066 CDT-885, SPEC-070 CDT-957, and SPEC-071 CDT-862 rows stay untouched; `tools/spec-lint.sh` must report no finding for SPEC-072 or `specs/TDD.md`.
- No PNG, render, journal, `.db`, or `/tmp` file is committed; renders and `MATCH.md` live under `/tmp/CDT-904-renders/after/` for driver review.

## Version History

| Date | Change |
|------|--------|
| 2026-12-29 | CDT-904: renamed the mockup-port spec from SPEC-071 to SPEC-072 after master's v2.10.60 registered SPEC-071 for CDT-862; updated its TDD index row and preserved master's rows. |
| 2026-12-28 | CDT-904: renumbered the branch mockup-port spec from SPEC-066 to SPEC-070 after the rebase onto master's SPEC-066 CDT-885 spec; added its TDD index row and preserved master's row. |
| 2026-12-25 | CDT-904: scoped for fresh run r7 — mockup-port spec created (originally numbered SPEC-070, later renumbered SPEC-071 and SPEC-072 as master claimed those numbers): port `docs/mockups/chief-journey` mockups as-is with `docs/mockups/chief-linear/ui.css` replacing the old `style.css`, mockup markup/class names, phone shell, no-mockup states, behaviour retention, token/line check, per-screen structure check, by-eye render gate, and driver/operator approval before one patch `/release`. AC1–AC6 technical, AC7–AC8 [process]. Removes the branch-only `specs/core/SPEC-064-chief-live-data-polish.md` to avoid collision with master's SPEC-064 `chief-phone-channel`. |
