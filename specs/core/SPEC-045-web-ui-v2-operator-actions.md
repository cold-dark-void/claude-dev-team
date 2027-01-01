# SPEC-045: Web UI v2 — Operator Actions, Run Detail, the Existing-Ticket Route, and the Design Pass

**Status**: ACTIVE
**Category**: core
**Created**: 2026-11-25

**Covers**: `control-plane/chief/chief.go`, `control-plane/chief/api.go`, `control-plane/chief/actions.go` (new), `control-plane/chief/output.go` (new), `control-plane/chief/errors.go`, `control-plane/chief/seams.go`, `control-plane/chief/board.go`, `control-plane/chief/chief_test.go`, `control-plane/chief/api_test.go`, `control-plane/chief/actions_test.go` (new), `control-plane/chief/e2e_test.go`, `control-plane/agent/agent.go`, `control-plane/hostadapter/adapter.go`, `control-plane/hostadapter/capture.go`, `control-plane/hostadapter/launch.go`, `control-plane/acpwire/premise.go`, `control-plane/cmd/chiefd/web/{index.html,app.js,style.css}`, `control-plane/cmd/chiefd/main.go` (usage text), `docs/internal/control-plane/index.md` (CDT-650 AC1 and CDT-652 record amendments), `docs/internal/control-plane/record-ownership.md` (CDT-888 row 16)

---

## Overview

The CDT-600 dogfood run (2026-11-25) found the phase-1 web UI too thin to
operate runs. Four gaps:

- **P1**: the Chief has three routes (defect, idea, epic) and every one
  creates a new ticket record. There is no route for work that already has
  a ticket id: running `/orchestrate CDT-600` required smuggling the command
  into a defect premise, which wrote a duplicate backlog item and mislabeled
  the run `debug`.
- **P2**: the API has only `POST /v1/route` and
  `POST /v1/runs/{id}/corrections`. There is no stop, no resume, no retry —
  a stuck run needed `node-agent stop` from a shell.
- **P3**: the board shows state and phase, but not the premise the run was
  sent, the host it rides, or its session output and journal rows.
- **P4**: the page has no visual hierarchy.

This spec lands the four fixes in one surface. The Chief's closed route set
gains a fourth kind, `ticket`: an existing backlog id routes to
`/orchestrate` (or `/epic` when the id names an epic), writes no new ticket
record, and carries an autopilot token validated by the plugin's own flag
parser. Three operator actions — **stop** (operator halt),
**resume** (same-run continuation through the takeover/resume seam), and
**retry** (a new run carrying the same ticket field) — join the API and the
UI. The run detail view shows the premise, the host, the resolved model, the
lifecycle state, the journal rows, and a live tail of the session output,
read from the host transcript read-only. The page gets the design pass: the
run board is the main view, one status color per state, the run list flat in
urgency order with each run's attempt number on its row and a "Group by ticket"
toggle over the per-ticket grouping, readable at 375 px. (Amended CDT-788:
the board folds a ticket's attempts under their ticket — one row per ticket,
older attempts on Run detail; the toggle is retired — `### CDT-788` AC2.)

The journal stays the one record: no event kind is added, no lifecycle-graph
vertex changes, and every read the UI makes rides `chief.Handler`'s
endpoints — the one interface (CDT-650 AC6).

## Boundaries

- **ADR 0001 (journal engine)** owns the closed event set. Stop journals a
  `run_halted` row with reason `operator_halt` (the existing side-effect
  intent-then-outcome plus the named halt the node agent's stop verb already
  writes); resume journals `run_resumed`; retry starts a *new* run whose
  rows are the ordinary `run_claimed`/`run_started` kinds. This spec adds no
  kind and no payload.
- **control-plane/run** owns the state machine, the named halt states, and
  `RetryBudgets`. This spec does not change a budget, a halt reason, or a
  transition. `failed` stays terminal; `halted:operator_halt` keeps its
  zero budget — the recovery path for a stopped run is retry (a new run),
  not resume.
- **CDT-650 AC1 / CDT-652** own the closed route set and the one-screen
  record. This spec amends both records *explicitly* (M9) — the closed set
  is widened by amendment, never silently.
- **CDT-671** owns the run progress signal. The output tail here is the
  host transcript read raw; it is not a progress signal and carries no
  lifecycle state.
- **CDT-630** owns remote access. Every new endpoint rides the existing
  loopback-only bind; this spec opens no remote path.
- **SPEC-037 (Model map)** owns model resolution. The model preflight read
  and the route resolve through the same `ModelResolver` seam — no second
  copy of the map.
- **SPEC-044 (takeover)** owns the resume seam. The operator resume rides
  `chief.startSupervisedResume` / `hostadapter.Adapter.Resume` — the one
  re-supervision path; no fork of it.

## MUST

- **M1 — The existing-ticket route (kind `ticket`).** The closed route set
  gains a fourth kind: `surfaces` carries a `ticket` entry naming the
  `orchestrate` workflow and the real plugin file
  `skills/orchestrate/SKILL.md`, and `RouteKinds` lists `ticket`. A
  `ticket` route request carries the ticket id (an existing backlog slug)
  and an optional autopilot token. The Chief MUST validate the id against
  the local store — the item file `$MROOT/.claude/backlog/<id>.md` MUST
  exist — and MUST refuse an unknown id with a typed error before any run
  row is written. The route MUST write no ticket record: the ticket seam
  (`TicketCreator`) is not called, and the store gains no row (AC8). The
  run's claim payload names the existing id as the `ticket` and
  `orchestrate` as the `workflow`; when the item's frontmatter carries
  `kind: epic`, the workflow is `epic` (the run rides the epic surface). A
  repeat route of the same id MUST create a further run (a new attempt),
  never a refusal and never a second backlog item (AC8).
- **M2 — Run-id allocation by attempt.** A ticket's first run keeps the
  plain slug as its run id. Each further run for the same ticket id is
  `<slug>-r<N>`, where N is one past the highest attempt the journal
  already carries for that ticket (the journal's `ticket` field is the
  grouping key, so restarts cannot double-allocate). The id MUST satisfy
  the node agent's run-id grammar (`^[A-Za-z0-9][A-Za-z0-9._-]*$`). The
  run's attempt number is derivable from its id (M6).
- **M3 — The autopilot token rides the plugin's own parser.** The legal
  token set is `bare | auto | patch | minor | major | master`, default
  `auto` — the vocabulary of `skills/autopilot/parse-flags.sh`. The Chief
  MUST validate the token through a seam that execs that script (argv, never
  a shell string) and MUST refuse an illegal token with a typed
  exit-64-equivalent error before any run row is written (AC1). The
  composed premise is the command line the run executes:
  `/orchestrate <ID> --autopilot=<token>` (or `/epic <ID> …` for an epic
  id; the `bare` token composes a valueless `--autopilot`). The route
  response carries the composed command and the resolved model and source.
- **M4 — Stop.** `POST /v1/runs/{run}/stop` halts a run to
  `halted:operator_halt` and MUST be valid from `running` (the node agent's
  existing signal path: intent row, stop, outcome row, named halt) and from
  `claimed` (nothing is signalled: the run holds no recorded runner yet, so
  the stop is the journal trail alone). Stop outside those states MUST
  refuse with a distinct typed error the UI renders verbatim. Amended by
  `SPEC-068 ### CDT-920` AC6 (CDT-920): stop is valid from every non-terminal
  state — `running`, `claimed`, `suspended`, and every named halt — and only
  `completed`/`failed` refuse. The action is
  journaled as `run_halted` — no new event kind. `SPEC-068 ### CDT-921` AC2
  additionally requires Stop on a replay-failing run to use the raw recovery
  write and answer `operator_halt` without a successful full replay.
- **M5 — Resume.** `POST /v1/runs/{run}/resume` continues the *same* run
  from `halted:<reason>` through the takeover/resume seam: the Chief
  derives the host from the run's recorded start argv and the session id
  from the run's journaled `agent.session` rows — never from the in-memory
  capture, which a restart loses — and re-supervises through
  `startSupervisedResume` / `Adapter.Resume`. The Chief is the resume
  owner. Resume MUST refuse with a distinct typed error when the run is
  not halted, when the host's matrix cell denies `CapResume`, when the
  journal names no session id to resume by, and when the reason's retry
  budget is spent (the replay's `ErrBudgetExhausted`). Because
  `operator_halt` carries budget 0, a stopped run is not resumable — its
  recovery path is retry (M6); the UI renders the refusal verbatim. The
  node agent's supervision gate — which today resumes only
  `halted:stalled` — MUST accept the operator resume of the run's current
  halt reason under the same machine call (`run.Machine.Resume`), so no
  second resume path and no new event kind exist. `SPEC-077 ### CDT-965`
  AC3 additionally requires `ErrSupersededAttempt` (HTTP 409) for a superseded
  run, naming the newer attempt and journaling the refusal; the existing
  live-sibling refusal remains first.
- **M6 — Retry.** `POST /v1/runs/{run}/retry` starts a NEW run carrying the
  same `ticket` field, the same `workflow`, and the same journaled model,
  at attempt N+1 (M2). Retry MUST be valid from `failed` and from
  `halted:<reason>` and MUST refuse otherwise with a distinct typed error;
  `failed` stays terminal in the lifecycle graph — retry changes no state
  of the old run and adds no event kind. The retried run's premise is its
  journaled premise (the `agent.premise` row); the host derives from the
  old run's start record unless the request names one (matrix-gated as any
  start). The response carries the new run id.
- **M7 — Run detail reads.** `RunStatus` MUST carry what the detail view
  renders: the premise text (folded from the run's journaled
  `agent.premise` rows), the host (folded from the recorded start argv —
  the same fold a correction already rides), the attempt number, and
  whether the run's host supports resume (the matrix's `CapResume` cell —
  the one copy of the verdicts). `GET /v1/runs/{run}/events` MUST serve the
  run's full journal row list. `GET /v1/runs/{run}/output` MUST serve a
  tail of the host transcript, read-only: Claude
  `~/.claude/projects/<dash-encoded-cwd>/<session-id>.jsonl`, Grok
  `~/.grok/sessions/<urlencoded-cwd>/<session-id>/chat_history.jsonl`, omp
  `~/.omp/agent/sessions/<cwd-slug>/<ISO-ts>_<session-id>.jsonl` — the
  layouts the capability matrix's probe records pin. The omp layout is
  amended (2026-11-25, landed probe): the session id is the filename's
  **suffix**, not its stem, so the glob is `*_<session-id>.jsonl` and stays
  `.jsonl`-only because a sibling directory shares the stem. Probe record
  P-OMP-C-A, session `01a1ddda-7a27-760e-bd6c-a123b85f0b5e`
  (`docs/internal/control-plane/host-capability-matrix.md`). The tail MUST
  bound both lines (default 200, at most 1000) and bytes (64 KiB) and MUST
  answer an unreadable or absent transcript with an explicit empty result —
  never an error, never a guessed path. All of these ride `chief.Handler` —
  no second interface.
- **M8 — The model preflight read.** `GET /v1/model?agent=<agent>` serves
  the Model map's resolution (model and source) through the same
  `ModelResolver` seam the route uses, so the route form displays the
  Model map default before routing (AC4). The read is pure — it writes
  nothing.
- **M9 — The records are amended explicitly.**
  `docs/internal/control-plane/index.md` § CDT-650 AC1 is amended to name
  the four-kind closed route set (`defect`, `idea`, `epic`, `ticket`) and
  § CDT-652 is amended to admit the v2 surface (the actions, the run detail
  reads, and the design pass) — each as a dated amendment paragraph that
  cites this spec. The amendment is the widening's provenance; nothing
  else widens the closed set.
- **M10 — Every new endpoint binds loopback only.** The new POST verbs and
  the two new GET verbs are served by the same chiefd process on the same
  loopback port as the existing API; the `loopbackOnly` bind guard is
  unchanged and covers them all (AC6).
- **M11 — The Needs-you triage home (CDT-674).** The home view leads with
  a Needs-you inbox: every non-terminal run, ordered by the board's one
  urgency rank, so halted runs come first. Each row carries the actions
  the gate table (M4/M5/M6) allows for that run, applied to the board row's
  own fields; the Resume choice is present only when the run's
  `resume_supported` cell (M7) is true. The inbox reads no endpoint the
  board does not already read (AC1).
- **M12 — The run-detail page (CDT-674).** Picking a run opens a
  run-detail view that replaces the home view and carries a breadcrumb
  back. The page carries the action buttons (M4/M5/M6), a strip of four
  facts — host, model, workflow, last output — the premise, the journal
  timeline, and the session-output panel with a steer input. The steer
  input posts the corrections verb for the selected run; the last-output
  fact is the CDT-671 progress reading from `GET /v1/checks` (AC2).
- **M13 — Readable session output (CDT-674).** The output panel renders
  the transcript tail (M7) as readable lines per host: the agent's
  messages, a tool call as its name and one short argument, a tool result
  as its status and first line. The per-host readings mirror the
  hostadapter's decoders (SPEC-044 CDT-690): grok `chat_history` records,
  claude-code stream-json records, omp session messages. A record no
  decoder claims renders as plain text; a host outside the closed set
  passes through untouched. The panel keeps a raw toggle that shows the
  bytes the host wrote (AC4).
- **M14 — Themes and phone width (CDT-674).** Both views render in the
  dark theme (default) and the light theme: a token swap on `body`, chosen
  by the header toggle, with the operating system's preference as the
  first reading. The page keeps no theme state on the device — the
  browser-storage ban of AC9 stands. Neither view scrolls horizontally at
  a 390 px viewport (AC3).

## SHOULD

- The UI SHOULD poll the board at its existing cadence and the output tail
  at ~2 s — bounded polling, loopback only, no streaming channel.
- Action buttons SHOULD be hidden for states that cannot take them and
  disabled (not hidden) while the state is merely unsettled; hosts without
  `CapResume` show Retry only — the Resume button is hidden entirely (AC7).
- The run board SHOULD list its runs flat in the board's urgency order, one
  row per run with its attempt number beside it, and SHOULD group runs by
  ticket only while the viewer's "Group by ticket" toggle is on (AC5).
  (Amended CDT-788: one row per ticket is the unconditional default —
  `### CDT-788` AC2 — and the toggle is retired.)
- The design pass SHOULD keep one status color per state across the board,
  the detail view, and the lifecycle drawing, and SHOULD keep the page
  readable at 375 px with no horizontal scroll.

## MUST NOT

- MUST NOT add a journal event kind, a halt reason, a retry budget, or a
  lifecycle-graph vertex or edge. Stop, resume, and retry ride the closed
  set as it stands.
- MUST NOT change `failed` or `completed` into non-terminal states, and
  MUST NOT resume a `failed` run (retry is the path).
- MUST NOT write a ticket record from the `ticket` route — the local store
  gains no row from routing an existing id, on any repeat (AC8).
- MUST NOT add an endpoint outside `chief.Handler`, a UI-only endpoint, or
  a private UI state source (AC9).
- MUST NOT expose any endpoint off loopback, and MUST NOT add TLS, tunnel,
  or access-layer code (CDT-630 owns exposure).
- MUST NOT copy the autopilot vocabulary, the host capability verdicts, the
  Model map, or the ticket-store semantics into Go — each stays the
  plugin's own file or CLI, reached through the seams (ADR 0001).
- MUST NOT read the host transcript for anything but the tail the detail
  view serves, and MUST NOT write to it.
- MUST NOT implement the run progress signal — CDT-671 owns it.
- MUST NOT fork the takeover/resume seam: the operator resume rides
  `startSupervisedResume` / `Adapter.Resume`, and the node agent's
  supervision gate is widened in place, not duplicated.

## Test

The gate home is the test suite of `control-plane/chief/` (the route, the
actions, the detail reads, and the e2e seam) plus `control-plane/agent/`
(the claimed-stop and the widened supervision gate) and
`control-plane/cmd/chiefd/` (the served page). The e2e proof rides the C6
seam — a real child process — exactly as the CDT-652 board e2e does: every
step of route → detail → stop → resume/refusal → retry over the HTTP
endpoints the UI drives, never a Go call into the Chief.

The 2026-12-15 incident: the Chief run view read CDT-830's run as Stalled
while the transcript's last line looked current. The truth lived outside the
page: at 21:29Z on 2026-12-14 the chiefd upgrade re-spawned the runner and
loaded the session again, the host cancelled the run's IC4 helper subagent
with error "interrupted by process restart", and no turn ran for about ten
hours. The page shows the helper agents, the restarts, and the stall's
reason and duration — read-only, through chiefd only. The same helper-agent
reading feeds CDT-834 (suspend refuses while a helper runs) and the S41
proposal there.

## Acceptance criteria

### CDT-672

- **AC1.** Existing-ticket route (kind `ticket`). The route form accepts a
  ticket id (an existing backlog slug) and an autopilot token; the legal
  token set is `bare | auto | patch | minor | major | master` (default
  `auto`, the vocabulary of `skills/autopilot/parse-flags.sh`) and the form
  shows all six choices. The Chief starts `/orchestrate <ID>
  --autopilot[=<token>]`, writes no new backlog item, and records the
  workflow as `orchestrate`. An epic ticket id routes `/epic <ID>
  --autopilot[=<token>]`. The route kind `ticket` is added to the closed
  `surfaces` set; the CDT-650 AC1 and CDT-652 records are amended
  explicitly in this ticket (M9), not silently widened. Proof:
  `TestRouteExistingTicketStartsOneRun` (one run, zero new store rows,
  `workflow == "orchestrate"`), `TestRouteExistingEpicRoutesTheEpicPath`,
  `TestRouteRefusesAnIllegalAutopilotToken`,
  `TestRouteRefusesAnUnknownTicketID`, and
  `TestSurfacesStillWorkStandaloneInTheTerminal` with the four-kind set
  (`control-plane/chief/`).  
  Verify: bash control-plane/test.sh
- **AC2.** Operator actions (stop, resume, retry). Stop is an operator halt
  to `halted:operator_halt` from `running` or `claimed`, journaled as
  `run_halted`. Resume is the same-run continuation of a `halted:<reason>`
  run through the takeover/resume seam (`startSupervisedResume` /
  `Adapter.Resume`), the Chief is the resume owner, it is journaled as
  `run_resumed`, and it spends one retry of that reason per
  `RetryBudgets`; the Resume button is gated on the host's `CapResume`
  capability cell — hosts without the capability show Retry only. Retry is
  a NEW run carrying the same ticket field; `failed` stays terminal in the
  lifecycle graph. Every action appends events in the closed journal event
  set — no second event taxonomy. Proof:
  `TestStopHaltsRunningAndClaimedRuns`,
  `TestResumeContinuesTheSameRunThroughTheResumeSeam`, and
  `TestRetryStartsANewRunWithTheSameTicket` (`control-plane/chief/`). Stop is
  valid from every non-terminal state (`SPEC-068 ### CDT-920` AC6; CDT-920).  
  Verify: bash control-plane/test.sh
- **AC3.** Run detail view. Selecting a run shows the premise text sent to
  the host, the host (Claude / Grok / omp), the resolved model (the Model
  map), the current lifecycle graph state, the full journal event list, and
  a live tail of the session output. Run state derives from the journal
  only; the output tail reads the host transcript read-only (Grok
  `~/.grok/sessions/<cwd>/<id>/chat_history.jsonl`; Claude
  `~/.claude/projects/<cwd>/<id>.jsonl`; omp per the matrix's probe record)
  with a last-N-lines bound and a byte cap. The tail refreshes by bounded
  polling (~2 s), loopback only. The progress signal itself stays in
  CDT-671. Proof: `TestRunDetailCarriesPremiseHostModelState`,
  `TestRunEventsServeTheClosedKinds`, and
  `TestOutputTailBoundedAndReadOnly` (`control-plane/chief/`).  
  Verify: bash control-plane/test.sh
- **AC4.** Host picker. The route form shows the host the run will use
  (Claude / Grok / omp) with the Model map default preselected and
  displayed. Proof: `TestModelPreflightServesTheMapDefault`
  (`control-plane/chief/`) and `TestTheUIRidesTheAPISPort`
  (`control-plane/cmd/chiefd/`).  
  Verify: bash control-plane/test.sh
- **AC5.** Design pass. The run board is the main view; one status color
  per state (`claimed`, `running`, `halted:<reason>`, `completed`,
  `failed`); run detail opens on select; the page is readable at 375 px
  with no horizontal scroll; static files via `go:embed` with no build
  step. The run list is flat rows in the board's urgency order — the
  artboard's shape — and a run that carries an attempt (`-rN`) keeps its own
  row, its run id, and its attempt number visible; rows are never merged.
  The per-ticket grouping is the "Group by ticket" toggle's ON state: one
  toggle per viewer, saved in `localStorage` inside try/catch, off by
  default (ruling R4, CDT-759 comment `a0b50390`, recorded `bb2b4b89`; it
  amends this criterion's grouping clause). Proof:
  `TestTheBoardGroupsRunsByTicketWithAttempts`,
  `TestTheConsoleListIsFlatRowsByDefault`,
  `TestAFlatConsoleRowKeepsItsRunIDAndAttempt`, and
  `TestTheConsoleGroupToggleIsSavedAndOffByDefault`
  (`control-plane/cmd/chiefd/`), with
  `TestTheUIRidesTheAPISPort` unchanged. Amended by CDT-788 (`### CDT-788`
  AC2): the board folds a ticket's attempts under their ticket — one row
  per ticket, older attempts on Run detail under "Earlier attempts" — so
  the per-attempt flat rows and the "Group by ticket" toggle are
  superseded.  
  Verify: bash control-plane/test.sh
- **AC6.** Loopback containment. Every new endpoint binds loopback only;
  CDT-672 does not open remote access (CDT-630 owns exposure). Proof:
  `TestNonLoopbackBindIsRefused` and `TestRunRefusesANonLoopbackAddr`
  unchanged, plus `TestNewEndpointsServeOnTheLoopbackHandler`
  (`control-plane/cmd/chiefd/`, `control-plane/chief/`).  
  Verify: bash control-plane/test.sh
- **AC7.** State consistency of actions. Stop / Resume / Retry are refused
  with distinct, UI-rendered errors on states where they are not valid:
  stop outside `running`/`claimed`; resume outside `halted:<reason>`;
  resume where the reason's retry budget is spent. Action buttons are
  disabled or hidden for states that cannot take them, and hidden entirely
  on hosts lacking `CapResume` (Retry-only hosts). Proof:
  `TestActionRefusalsAreDistinctAndTyped` (`control-plane/chief/`) and
  `TestActionButtonsGateOnStateAndCapability`
  (`control-plane/cmd/chiefd/`).  
  Verify: bash control-plane/test.sh
- **AC8.** Duplicate prevention. Routing an existing ticket id never
  creates a second backlog item, including on repeat routes of the same
  id. Two routes for one ticket create two runs (distinct attempts) and
  still exactly one ticket. Proof: `TestRepeatRoutesNeverWriteTheStore`
  (`control-plane/chief/`).  
  Verify: bash control-plane/test.sh
- **AC9.** Single read source. All UI reads derive from the journal/API
  (the one interface in `api.go`); the UI adds no private state source.
  Proof: `TestTheUIReadsOnlyTheAPI` (`control-plane/cmd/chiefd/`).  
  Verify: bash control-plane/test.sh

### CDT-674

- **AC1.** Triage home. The home page lists halted runs first, and each
  row carries the action choices its state allows; Resume is offered only
  when the host has `CapResume` (the run row's `resume_supported` cell).
  Proof: `TestTheHomeLeadsWithTheNeedsYouInbox`
  (`control-plane/cmd/chiefd/`).  
  Verify: bash control-plane/test.sh
- **AC2.** The run-detail page. Clicking a run opens the run-detail view:
  breadcrumb back, action buttons, the four-facts strip (host, model,
  workflow, last output), premise and journal, and the session-output
  panel with a steer input riding the corrections verb. Proof:
  `TestPickingARunOpensTheRunDetailPage` (`control-plane/cmd/chiefd/`).  
  Verify: bash control-plane/test.sh
- **AC3.** Themes and width. Both views render in the dark and light
  themes, and at 390 px with no horizontal scroll. Proof:
  `TestThePagesCarryTheDarkAndLightThemes` plus the narrow-viewport pins
  of `TestTheBoardGroupsRunsByTicketWithAttempts`
  (`control-plane/cmd/chiefd/`).  
  Verify: bash control-plane/test.sh
- **AC4.** Readable session output. The panel shows readable lines per
  host — agent messages, tool calls (name and short argument), tool
  results (status and first line) — never raw host JSON in readable mode,
  and keeps a raw toggle. Proof:
  `TestTheSessionOutputRendersReadableLinesPerHost`
  (`control-plane/cmd/chiefd/`).  
  Verify: bash control-plane/test.sh
- **AC5.** No API regression. Every CDT-672 proof (route vocabulary,
  action gating, Advanced section, API-only reads, build identity) passes
  unchanged. Proof: the full `control-plane/cmd/chiefd/` suite.  
  Verify: bash control-plane/test.sh

### CDT-676

- **AC1.** The output-tail poll stays bounded. The shipped `app.js` carries
  `const OUTPUT_POLL_MS = <n>;` with 1500 ≤ n ≤ 2500 — a range check on the
  ~2 s bound, not a brittle exact value — and the detail pane's
  `setInterval` consumes the constant (a raw millisecond literal at the
  timer leaves the bound unpinned). Proof:
  `TestTheOutputTailPollStaysBoundedAroundTwoSeconds`
  (`control-plane/cmd/chiefd/`).  
  Verify: bash control-plane/test.sh
### CDT-697

- **AC1.** Home is the two-pane triage and nothing else: the inbox list
  left (~360–420 px), the decision pane right, per
  `docs/mockups/chief-ui-canvas/Triage.dc.html` (board 10). The route form,
  the Halts/Queue/Checks panels, the chat, and the lifecycle graph leave
  the home view (behind "Run a ticket", the palette, or a separate view).
  Proof: `TestTheHomeIsTheTwoPaneTriage` — the shipped `index.html` mounts
  the inbox and the decision pane inside the home section, `style.css`
  carries the `flex: 1 1 360px` + `max-width: 420px` inbox pair, and
  `route-form`, `halts`, `queue`, `checks`, `chat`, and `lifecycle` ship
  outside the home section.
  Verify: bash control-plane/test.sh
- **AC2.** The decision pane shows a plain-language headline question,
  three choice cards (a label, a one-line effect, a tag; one marked
  "Recommended"), a "Why it halted" block, the output tail, and a steer
  note. Not small buttons. Proof: `TestTheDecisionPaneIsChoiceCards` — the
  choice-card markup and the `repeat(3, minmax(0, 1fr))` grid ship in the
  page, the recommended choice carries the "Recommended" tag, and the cards
  read the same gated actions as the detail header (the `resume_supported`
  cell gates Resume).
  Verify: bash control-plane/test.sh
- **AC3.** The run detail matches `docs/mockups/chief-ui-canvas/RunDetail.dc.html`
  (board 06): header actions, a facts strip, the timeline (Journal), and
  the output with its steer bar. Proof: `TestTheRunDetailMatchesTheArtboard`
  — the breadcrumb, the header action group, the four-fact
  `repeat(4, minmax(0, 1fr))` strip, the journal event rows, and the dark
  session-output panel with the steer form ship in the detail view.
  Verify: bash control-plane/test.sh
- **AC4.** The visual language comes from the canvas: light-first,
  white/orange accent, Inter. `docs/mockups/cdt-672/design.css` is dropped
  as a reference — it conflicts. Proof: `TestTheVisualLanguageIsTheCanvas`
  — `style.css` defaults to the light canvas with no theme class, carries
  the Inter and JetBrains Mono stacks, the orange accent tokens (`#C2410C`,
  `#EA580C`, `#FFF7ED`, `#FFEDD5`, `#9A3412`), and the dark output token
  (`#0C0C0E`); no web asset references `design.css`.
  Verify: bash control-plane/test.sh
- **AC5.** A run that waits on the operator never shows as plain "running":
  it appears in Needs-you with the reason. This absorbs CDT-694 (the
  BC-halt card, the needs-you reading, the detail reasoning, and the
  go-back-to-running transition are delivered here; CDT-694 closes with
  this ticket). Proof: `TestANeedsYouRunNeverShowsPlainRunning` — a stalled
  run (the `stalled`/`no_progress` checks reading) folds into the Needs-you
  inbox with its reason, the tally names the stalled state, and the detail
  badge reads the stalled reading, never bare `running`.
  Verify: bash control-plane/test.sh
- **AC6.** Proof without a browser: the Go tests pin the structure (the
  two-pane grid, the card markup, the home sections absent) and the token
  values (AC1–AC5). Plus one operator check: the operator opens
  `localhost:8090` and confirms it against the artboards before Done. The
  council claim set names "home matches the Triage artboard" as its own
  claim. Proof: the AC1–AC5 suites are the browser-free proof; the operator
  check is recorded in the ship evidence.
  Verify: bash control-plane/test.sh
- **AC7.** Byte-pin honesty (the ticket constraint): every CDT-672/CDT-674
  byte-pin that survives the redesign is updated in place, never weakened
  silently. The board-grouping, action-gate, autopilot-vocabulary,
  Advanced-section, API-only, build-identity, and poll-bound proofs keep
  their assertions; the home-layout, theme-default, and inbox-row proofs
  move to the artboard shapes AC1–AC5 name.
  Verify: bash control-plane/test.sh

### CDT-788

- **AC1.** The server computes the live-work rules once. `GET /v1/runs`
  serves every derived flag rules R1–R4 need on each row: `superseded_by`
  — the run id of the newest attempt of the row's ticket when this row is
  not that attempt (R1); `resolved_by` — the run id of the completed
  attempt that resolved this halted attempt (R2); `archived` — true when
  the run's state is halted and its newest journal event is older than
  7 days (R4); and `needs_operator` — whether the run still pages the
  operator after R1–R4 (R3, R5) — which a `failed` run never carries, a
  failed run being terminal history (Step-5 ruling). `### CDT-888` AC3
  extends the reading with an unacknowledged failed correction not
  followed by progress and clears it on progress or acknowledgment. The page folds these
  fields; the
  `waitsOnOperator` rule in `control-plane/cmd/chiefd/web/app.js` stops
  being an independent client rule, and its CDT-763-F2 stopped-inclusion
  (ruling L2.2/T5.6) is reversed. No journal row is added, deleted, or
  rewritten: every flag derives from the replayed journal at serve time and
  the event set stays closed (ADR 0001). Proof: the served-JSON tests
  decode the four fields per rule (`control-plane/chief/board_test.go`).  
  Verify: bash control-plane/test.sh
- **AC2.** One row per ticket (R1). Every list view — Active and All, on
  Runs, Board, Timeline, and Console — shows one row per ticket: the
  newest attempt (the plain slug is attempt 1, `<slug>-rN` attempt N; the
  highest N is the newest) carries the ticket's state, counts, and place.
  Older attempts appear only on the newest attempt's Run detail, under
  "Earlier attempts", each with its final state and its own detail link.
  This supersedes the CDT-753-C6 AC5 default (each attempt keeps its own
  row, "rows are never merged") and retires the "Group by ticket" toggle,
  whose grouping is now unconditional. Proof: the board and web tests fold
  a multi-attempt ticket to one row and list the earlier attempts on the
  detail (`control-plane/chief/board_test.go`,
  `control-plane/cmd/chiefd/web_test.go`).  
  Verify: bash control-plane/test.sh
- **AC3.** A shipped ticket clears its halts (R2). A halted attempt whose
  ticket carries a later completed attempt (`run_completed`) is resolved:
  it leaves "Needs you" and every count, and `resolved_by` names the run
  that completed. The resolution is derived — the halted row keeps its
  state and its halt payload in the journal. Proof: the fold test with a
  ticket of six halted attempts and one later completed attempt
  (`control-plane/chief/board_test.go`).  
  Verify: bash control-plane/test.sh
- **AC4.** "Stopped by you" is history (R3). A run whose halt reason is
  `operator_halt` never appears in "Needs you" or any needs-you count,
  whatever its position in the ticket's attempt chain; its Done-side home
  keeps the reading the board already gives terminal history. This
  reverses the CDT-763-F2 stopped-inclusion. Proof: the served-payload and
  web tests (`control-plane/chief/board_test.go`,
  `control-plane/cmd/chiefd/web_test.go`).  
  Verify: bash control-plane/test.sh
- **AC5.** Idle halts archive (R4). A run in a halted state whose newest
  journal event is older than 7 days at serve time is `archived`: hidden
  from every default view and every count, visible under All and on Run
  detail. The 7-day clock reads the journal's own timestamps, never
  wall-clock assumptions in the page. Proof: the fold test with an
  injected clock (`control-plane/chief/board_test.go`).  
  Verify: bash control-plane/test.sh
- **AC6.** Default views show live work (R5). Runs, Board, and Console
  default to the Active filter: running and queued runs, plus the runs
  that still need the operator after R1–R4 — stalled runs, and halted
  runs that are not `operator_halt`, not resolved by R2, and not archived —
  and running runs carrying an unacknowledged failed correction with no
  progress strictly after its failure (`### CDT-888` AC2–AC3).
  `failed` is terminal, not a halt: it is never Active and never pages the
  operator (Step-5 ruling on R5's closed membership). All shows every
  ticket's newest-attempt history, newest first, including resolved,
  archived, and failed rows. (Amended 2026-12-12 by CDT-813 AC2: the
  Timeline leaves this set. The window is that view's only run picker, so
  the Active filter never narrows its lanes and a run that finished
  inside the window draws its lane whatever its state.) Proof: the
  served-payload and web tests for the default filter and the All view
  (`control-plane/cmd/chiefd/web_test.go`).  
  Verify: bash control-plane/test.sh
- **AC7.** The live journal reads clean, proved on its two clocks. A committed
  read-only snapshot derived from the live run database — a testdata copy taken
  from `.claude/runs/run.db` on 2026-12-10, never the live path — serves
  through the shipped board and answers the premise: that journal reads 29 of
  its 34 runs in "Needs you" today, with every halted ticket already shipped.
  The observable is the copy's content, not its location: the live database is
  read once to derive the snapshot and is never a test input. A frozen journal
  has no single clock that shows a clean inbox with live running work — R4's
  7-day bound falls days after the newest event, and each running row passes
  its own stall bound minutes after it — so the AC names the two clocks the
  copy can prove:
  - at the archive clock (the first serve instant past R4's 7 days for every
    halt that asks for a decision), the halted history reads Needs you 0: no
    halted row carries `needs_operator`, and the Board's "Needs you" card
    carries no halted row;
  - at the live clock (the snapshot's newest event), the inbox is exactly the
    two unshipped handshake halts — CDT-751 and CDT-753-r6, the halts whose
    tickets carry no completed attempt — so the fold answers 2, not 29, and
    every halt the operator chose is history;
  - past the live clock the copy's running rows go quiet: the stall bound
    (108 s) is long spent, so the board flags them as the watchdog reading
    requires. A live chiefd reads the same rule on a live journal.
  The staged render lane differs at one point, recorded in the fixture's own
  provenance (`control-plane/cmd/chiefd/web/conformance/fixture.json`,
  `provenance.checks_flags`): it serves `stalled: false` and
  `no_progress: false`, because a recorded window carries no clock-derived
  watchdog reading. The archive-clock render therefore shows the running rows
  as live work, and the Go test records the stall reading a live chiefd takes
  there. Proof: `control-plane/chief/snapshot_test.go` — one harness test per
  claim above — and the live-snapshot render sets for the driver's review (all
  touched screens, light and dark, one set per clock).  
  Verify: bash control-plane/test.sh
- **AC8.** [process] The ship gate holds and the driver's evidence exists:
  `bash control-plane/test.sh` passes, the retargeted
  `check-geometry.sh` passes, and the fixture conformance and
  live-snapshot renders (light and dark) are produced for review. The
  demoted `check.sh` stays demoted.

### CDT-789

- **AC1.** Titles. The Chief names real work: the title column carries the
  ticket's title, the state words name what the run actually waits on, the
  ages read the operator's ladder, and the rail names the build that serves
  it. The issue's own premise is the CDT-763-C3 fallback chain: a run whose
  journal carries no `ticket.title` row falls back to the premise — and a
  ticket route's premise is its composed command, so live rows read
  `/orchestrate CDT-714 --autopilot=patch` as a title. Every run with a
  ticket shows the ticket's title on every surface that names a run. chiefd records the title at route time: it
  extends the SPEC-046 M8 store read it already performs — the item whose
  slug or whose frontmatter `linear_id` matches the route's id — journals
  the item's H1 as the run's title, and the item read stays local: chiefd
  gains no Linear dependency and makes no network read (M8 unchanged). The
  local item is the Linear-mirrored record when the mirror is on. Runs
  whose journal carries no title backfill once: the fold that serves an
  untitled run with a resolvable title appends one `ticket.title` row under
  the row kind's idempotency key — first non-empty title wins (the
  CDT-763-C3 re-claim rule), the journal stays append-only, and no row is
  rewritten (ADR 0001). A run whose id resolves to no titled item shows the
  ticket key alone. The composed command never renders as a title anywhere:
  the `r.title || r.premise` subject chain loses the command premise, and a
  title that never resolves leaves the row reading the key alone.
  Proof: a Go route test — the run's served row carries the store item's H1
  before the workflow's own Step-1 row lands; a fold test — the backfill
  appends once and is idempotent on a second serve; a web test — no composed
  command renders as a subject.  
  Verify: bash control-plane/test.sh
- **AC2.** Ages. One ladder words every age the page prints about a run —
  the row cells, the inbox rows, the notice card, the detail facts: under
  1 hour "42m"; under 24 hours "5h"; under 14 days "8d"; 14 days and older,
  the date "Nov 25". A sub-minute age reads "0m". The zero-padded compound
  ("1h 05m") and the seconds form retire from run ages. An age cell never
  wraps.
  Proof: a web test pins the ladder's four rungs and the `nowrap` on every
  age cell.  
  Verify: bash control-plane/test.sh
- **AC3.** State words and icons. One mapping table serves every screen
  that prints a state — no screen words a state on its own. A workflow halt,
  where the run asks a question, reads "Needs a decision" and wears the
  orange needs icon. "Stalled" (amber) names only a run with no session
  progress — the watchdog's stalled flag, the progress reading's
  `no_progress` flag, or the `stalled` halt. "Stopped" (red ✕) names only
  the operator's halt. A handshake failure reads "Could not start" with its
  own icon — never the generic halted words. No state code
  (`halted:workflow_halt` and friends) reaches a screen. This supersedes the
  CDT-763-C4 ruling D1 forms where they conflict (the halted-equals-"Stalled"
  entry), so the conformance fixtures, the roster text, and every byte-pin
  that carries the old words update in the same change. The needs and the
  could-not-start marks are new icons in the page's icon language — the
  chief-linear source carries five, neither of these — at the 14×14
  geometry, one state colour each, and the state text beside them stays
  grey.
  Proof: a web test pins the table's words and icons per state, and the
  fixtures' updated text rows pass the checker.  
  Verify: bash control-plane/test.sh
- **AC4.** Version. The rail's brand row names the running build from
  `GET /v1/version` — the chiefd version and the plugin's version — never a
  fixture constant and never a hard-coded string. The endpoint serves both
  values; the page's own identity keeps its build-stamp law (CDT-678 AC3),
  and a failed read renders nothing (the honest-blank law unchanged).
  Proof: an API test — the version payload carries both fields; a web test —
  the rail renders the served values and the fixture lane carries no
  hard-coded version where the rail reads.  
  Verify: bash control-plane/test.sh
- **AC5.** Layout. The key column truncates with an ellipsis and never
  overlaps the title: the key and the subject each sit in a cell of their
  own (`min-width: 0`, `text-overflow: ellipsis`), on every row, card, and
  pane that prints both. A run the journal gives no ticket reads "probe"
  (the setup probe's run) or "ad hoc" (a new-work route's run); the slug
  reaches the page in its two labeled places — Run detail's "Run id" prop
  and the Console's run column — unchanged.
  Proof: a web test pins the truncated cells and the ticketless readings.  
  Verify: bash control-plane/test.sh
- **AC6.** Proof lanes. The driver's evidence covers both lanes — the
  fixture lane and the journal-snapshot lane — light and dark, for every
  screen the change touches, and the shots show the AC1–AC5 readings on real
  words. The in-tree proof lane is synthetic-only: the harness test
  (`control-plane/chief/snapshot_test.go`) replays the synthetic journal
  fixture (`control-plane/chief/testdata/synthetic-journal.jsonl`) —
  hand-written rows on invented run ids, carrying the shapes the lane proves
  (titled and ticketless runs, the workflow halt, the handshake halt, the
  operator's halt, a quiet running row, the terminal rows) — and reads nothing
  outside the repo tree. No copy of the node's run journal lands in the tree,
  in any form, text included (the driver's standing notice; a `.db` copy is
  also banned by the journal ignore rule), so the lane lands with this change
  as the synthetic fixture, never as a re-derived journal copy. The live-data
  review renders for the driver's shot set come from a read-only snapshot kept
  OUTSIDE the repo — the orchestrator's scratchpad — and those renders are
  never committed.
  Proof: the driver's shot set for both lanes, light and dark, exists in the
  ship evidence; the snapshot harness test over the synthetic fixture passes
  (`control-plane/chief/snapshot_test.go` restored).  
  Verify: bash control-plane/test.sh

### CDT-806

- **AC1.** The route accepts the request's title. A ticket route whose store
  read names no title — no local item and no `linear_id` match (the SPEC-046
  M8 passthrough), or an item with no H1 — journals the route request's own
  title under the run's `ticket.title` key. The route-time writer is the
  first non-empty of the store H1 and the request title: a titled store item
  stands (first title wins; the CDT-763-C3 re-claim rule unchanged), a route
  that carries neither journals nothing, and the key-alone reading stays.
  The web route form shows its title input on the ticket route as optional,
  posts it with the request, and an epic route applies none of it (the
  SPEC-046 M4 refusal unchanged).
  Proof: a Go route test — a Linear-only id routed with a title journals it
  under `ticket.title:<run>`; routed without one journals nothing; a
  store-titled id ignores the request title. A web test pins the optional
  title on the ticket route form.  
  Verify: bash control-plane/test.sh
- **AC2.** The workflow's title fence fires on every fetch. The Step-1 fence
  (CDT-763-C3) journals the title the fetch resolved — the Linear issue's
  title when the tracker plane carries the ticket, the backlog item's H1,
  or the freeform title — under the run's own id, first title wins. The
  live failure this ticket records is a run-id defect, not a fence defect:
  the CDT-806 run's Step 1 executed the block against an invented run id
  (`orchestrate-CDT-806-…`) instead of the `AUTOPILOT_RUN_ID` the host
  adapter exports into the session, so the read leg found no run and no row
  ever landed — CDT-789 and CDT-805 failed the same way. The fence's step
  text and block pin the run id to the environment variable alone (never a
  constructed id) and carry the title and the append in one fence — each
  bash fence is a fresh shell, so a variable set in a previous fence never
  reaches the block.
  Proof: the fence e2e (`control-plane/chief/title_e2e_test.go`) pins the
  env-sourced run id and the one-fence shape; the changed step text carries
  the rule.  
  Verify: bash control-plane/test.sh
- **AC3.** Existing untitled runs gain their title, or the key once. Every
  run that exists when this release lands and carries no `ticket.title` row
  is backfilled from the same tracker read when one is available: the
  plugin mirrors each untitled run's ticket into the local store as the
  `linear_id` + H1 record the M8 read resolves — the record's status
  matching the tracker's state — and the fold's backfill (CDT-789 AC1)
  serves it, live or terminal, with chiefd gaining no Linear dependency and
  making no network read (M8 unchanged). A run whose ticket resolves to no
  title anywhere shows the ticket key exactly once: no surface prints the
  key twice on one row — the board row's subject cell is empty where the
  subject would repeat the key.
  Proof: a fold/backfill test over an untitled run whose ticket a mirrored
  store item names; a web test pins the single-key row; the live snapshot
  lane (AC4) shows the backfilled runs titled.  
  Verify: bash control-plane/test.sh
- **AC4.** [process] The driver reviews the live lane. The screenshots the driver
  reviews come from a read-only live-journal snapshot kept outside the repo
  (the CDT-789 AC6 law; never committed): every run routed after this
  release shows its Linear title, and the pre-release runs show their
  backfilled titles or the single-key reading — light and dark, every
  screen the change touches. The in-tree lane stays synthetic-only
  (`control-plane/chief/snapshot_test.go`).
  Proof: the driver's shot set in the ship evidence.

### CDT-790

- **AC1.** One sort rule, one shared function. Every screen that draws runs
  — Today, Needs you, Runs, Board's columns, Timeline's rows, Console —
  orders them through one shared sort function in the page's script: group
  order Needs you, Running, Queued, Done (the CDT-788 R5 membership rule
  decides the group), and inside a group the rows sort by their most recent
  journal event, newest first, with the run id breaking equal stamps. The
  state-word rank inside a group (RUNS_ROW_ORDER's stopped-before-stalled
  reading, the board column's own order) retires — the CDT-763-C4 ruling D1
  ordering it encoded is superseded where the two conflict. No screen keeps
  a second sort implementation. The conformance fixtures and roster text that
  byte-pin the superseded orderings and prose (SPEC-048's gates) re-pin in the
  same change; the checker stays green with zero FAIL rows.
  Proof: a web test renders one payload through every screen and pins the
  identical order; a unit test pins the group order and the
  newest-first-within-group rule over a synthetic journal with known
  stamps.  
  Verify: bash control-plane/test.sh
- **AC2.** Today shows the live work and the last five finished, capped.
  The Today view shows at most the five most recent Needs-you items, every
  running and queued run, and the last five finished runs, each section
  carrying a "Show all" link that opens the Runs view on that group's
  filter (needs-you, running, done). A section with no more rows than its
  cap shows no link. The two-row earlier-window stand-in
  (SUMMARY_EARLIER_ROWS) retires.
  Proof: a web test over a payload with more than five Needs-you and more
  than five finished runs — the view truncates to five newest each and the
  link navigates to the filtered Runs view.  
  Verify: bash control-plane/test.sh
- **AC3.** Halt cards carry one short reason line. A run card that names a
  halt prints one short reason line — the state word and its cause from the
  CDT-789 AC3 mapping table (e.g. "Needs a decision", "Stopped", "Could not
  start") plus the halt's own named reason, one line, no wrap-into-paragraph.
  The long prose readings ("You stopped this run. Nothing resumes it…") move
  to Run detail, which keeps the prose and the recovery guidance; no card on
  Today, Needs you, Runs, or Board prints the paragraph.
  Proof: a web test pins the one-line reason on each halt card and the
  prose's presence on Run detail and absence from the cards.  
  Verify: bash control-plane/test.sh
- **AC4.** Timeline defaults to the last 24 hours. The timeline view draws
  only runs whose events fall inside its window; the default window is the
  last 24 hours, with "7 days" and "All" toggles beside it. A run whose
  newest event sits outside the window is not drawn. The toggle choice
  stays for the session.
  Proof: a web test over a synthetic journal with runs at 2 h, 3 d, and
  30 d — the default view draws the 2 h run only; the toggles redraw.  
  Verify: bash control-plane/test.sh
- **AC5.** Console defaults to live work only. The Console shows running,
  queued, and needs-you runs by default; terminal history stays on the
  other screens. The status bar's "chiefd up" reading derives from the
  served `started_unix_ms` (the CDT-763-C8 law, unchanged) and prints the
  real uptime of the serving process.
  Proof: a web test pins the Console's live-only default over a mixed
  payload and the uptime's derivation from the served start time.  
  Verify: bash control-plane/test.sh
- **AC6.** [process] The driver reviews the shots from both lanes, light
  and dark. The evidence covers the synthetic fixture lane (in-tree,
  `control-plane/chief/snapshot_test.go`) and the live-journal snapshot
  lane kept outside the repo (the CDT-789 AC6 law; never committed) for
  every screen this change touches, showing the AC1–AC5 readings on real
  words.
  Proof: the driver's shot set in the ship evidence.

### CDT-809

- **AC1.** A retried run keeps its ticket title. A retry journals the new
  attempt's title under its own `ticket.title` row, copied from the ticket's
  newest titled attempt, and the copy is the first title the new run
  carries — a store re-read on the retry path does not displace it (the
  CDT-789 AC1 title chain reads it unchanged). This amends the CDT-806 AC1
  precedence on the retry path only: the store H1 does not outrank the copy
  there. Resume needs no copy — it continues the same run under the same
  id, so the run's title rows are already its own. An old attempt the
  journal leaves untitled backfills from its ticket's newest titled attempt
  (the CDT-789 AC1 backfill's source widens; the CDT-806 AC3 store read
  stays the fallback when the ticket carries no titled attempt). The live
  evidence this records: `CDT-717-r2` showed the bare key while its first
  attempt carried "Chief deep links".
  Proof: a chief action test — a retry over a titled attempt journals the
  copied title under the `-rN` run id and the store read does not displace
  it; a fold test backfills an untitled attempt from its ticket's newest
  titled attempt when the store names nothing.  
  Verify: bash control-plane/test.sh
- **AC2.** A shipped ticket leaves Needs you. A halted run whose ticket's
  local store item reads closed — its `**Status**` line marks COMPLETED or
  FIXED/CLOSED — is Done-side history at serve time: `needs_operator`
  false, the same fold-out the resolved and archived halts ride (CDT-788
  R2/R4; the status line is the CDT-806 AC3 status mirror). chiefd reads
  the store's status line and gains no Linear dependency and no network
  read (the narrow-interface boundary). The R2 reading is unchanged — a
  later `run_completed` attempt still resolves the halts it follows — and
  a store item that is absent or unreadable fails toward the halt staying
  where the journal puts it. The live evidence this records: CDT-751 and
  CDT-753 shipped days before, yet their handshake-failure halts kept
  "Could not start" cards in Needs you.
  Amendment (SPEC-044 ### CDT-812 AC3, driver ruling 2026-12-12): the
  shipped reading is no longer this store Status line. chiefd derives it
  from the ticket's ship-choice card and the master commit that names the
  ticket, so a ticket routed through the chiefd API with no backlog item
  reads shipped. This AC's needs-operator outcome stands; its source moved.
  Proof: a fold test — a halted run whose ticket carries the ship card and
  the master commit leaves needs-operator while a halt whose ticket
  carries one signal only leaves the halt untouched.
  Verify: bash control-plane/test.sh
- **AC3.** A gate decision recommends Answer. A run parked on a
  `workflow_halt` at a gate offers Answer as its recommended action: a note
  field that posts a correction through the run's corrections verb — the
  correction that resumes the run, the path the takeover already rides.
  Resume stays refused on the parked halt (the workflow_halt budget is 0,
  CDT-731 AC7), Retry and Stop stay as secondary actions, and a halt whose
  reason is not the workflow halt keeps today's recommendation. The
  decision pane's headline question names Answer, and the pre-selected verb
  (the acts row's chosen card) follows the recommendation. The conformance
  fixtures and roster text that byte-pin the superseded wording and marks
  (SPEC-048's gates) re-pin in the same change; the checker stays green
  with zero FAIL rows.
  Proof: a web test — a workflow-halt row's decision pane marks Answer
  Recommended with its note field and posts the note as a correction;
  a unit test pins the question wording; the fixture lane re-pins.  
  Verify: bash control-plane/test.sh
- **AC4.** Board Active does not claim nothing finished. In Active mode the
  board's Done column is hidden — Active is live work only (the CDT-788 R5
  membership), so its Done column carries no "0 · No run has finished"
  emptiness while Today lists finished runs. All keeps the Done column and
  its history; the other columns and their fold rules are unchanged.
  Proof: a web test — Active renders no Done column and no Done emptiness
  while All renders the column with its finished cards.  
  Verify: bash control-plane/test.sh
- **AC5.** [process] The driver reviews the shots from both lanes, light
  and dark. The evidence covers the synthetic fixture lane (in-tree,
  `control-plane/chief/snapshot_test.go`) and the live-journal snapshot
  lane kept outside the repo (the CDT-789 AC6 law; never committed) for
  every screen this change touches, showing the AC1–AC4 readings on real
  words — the retried run titled, the shipped tickets out of Needs you,
  the gate decision recommending Answer, and Active without the Done
  column.
  Proof: the driver's shot set in the ship evidence.

### CDT-811

- **AC1.** Retry at zero budget never reads live. A run whose halt has
  spent its retries — `retry_remaining` 0 — never offers an enabled Retry
  on any surface: the budget check rides the one gate (the ACTIONS fold
  `allowedActionsFor` and the detail header's `gateActions` read the same
  verdict), so the detail header's Retry button renders disabled with
  "no retries left" as its tooltip, the decision pane's Retry card wears
  the disabled "no retries left" tag it already words, and the summary
  cards and the Needs-you row never make Retry the primary. This amends
  CDT-809 AC3 on the parked gate halt: Retry stays visible as the
  secondary card there but reads disabled at the halt's 0-of-0 budget,
  while Answer stays the recommendation and Stop stays live. The live
  evidence this records: the CDT-809 driver's render review found Run
  detail offering Retry on a run with 0 of 0 retries left.
  Proof: a web test — a halted run whose halt carries `retry_remaining`
  0 renders the disabled Retry with its reason in the detail header and
  the decision pane, and no surface names Retry as a primary; a halted
  run with retries left keeps the live Retry.
  Verify: bash control-plane/test.sh
- **AC2.** A running run's detail never offers Resume. The
  visible-disabled Resume reading (the CDT-731 visible-only reading
  `renderDetailResume` carries) stays the halted pane's answer — it never
  paints a live run: a run the journal calls running shows Stop as the
  detail header's only and primary action, with no Resume button beside
  it, and a claimed run reads the same way. The live evidence this
  records: the CDT-809 driver's render review found Resume as the
  primary action on a Running run's detail.
  Proof: a web test — a running run's detail header carries Stop and no
  Resume button, and the visible-disabled Resume reading fires only for
  the halted and stalled states.
  Verify: bash control-plane/test.sh
- **AC3.** The Needs-you pane heading is a short readable line. For a run
  parked at a gate, the pane's heading names the ticket's title and the
  gate (for example "Chief deep links · the Ship gate asks a question")
  and never prints the gate's internal question string; the full
  rationale — including the approval-wait card's answer-remainder, the
  CDT-731 AC4/D7 reading — stays in the Why-it-halted body. The other
  states' headings keep their shipped readings.
  Proof: a web test — a gate halt's pane heading carries the ticket
  title and the gate name and not the rationale string, while the
  Why-it-halted body carries the rationale; a unit test pins the
  wording.
  Verify: bash control-plane/test.sh
- **AC4.** No header on any screen ends with a bare separator. Every
  header line composes its facts through the one joiner that drops empty
  facts (`factLine`), so the Timeline header — the day, the run count,
  and the node line — never ends with " ·" when its last fact is empty.
  A unit test covers an empty trailing item.
  Proof: a web test — the Timeline header reading with an empty
  connection line carries no trailing separator, and a unit test pins
  the empty-trailing-item fold.
  Verify: bash control-plane/test.sh
- **AC5.** The conformance checker stays green with zero FAIL rows. The
  fixture conformance and the byte-pins that pin the wording and marks
  the ACs above change (the decision pane's question words, the pane's
  Retry tag on the parked halt) re-pin in the same change
  (SPEC-048's gates).
  Proof: `check-geometry.sh` passes on the committed tree with zero FAIL
  rows, and the Go lane's byte-pins hold.
  Verify: bash control-plane/cmd/chiefd/web/conformance/lanes-test.sh
- **AC6.** [process] The driver reviews the renders before ship. Before
  the ship gate, the run renders Today, Needs you, Runs, Run detail (one
  running run, and one halted run with 0 retries left), and Timeline on
  real data into `/tmp/cdt811-renders/` (never committed — the repo is
  public; the CDT-789 AC6 law) and halts with the paths for the driver's
  visual review. A fix these shots show needing a layout change halts
  and asks instead (the operator's binding answer: these fixes remove
  wrong controls and text, they do not change the layout).
  Proof: the driver's shot set in the ship evidence.

### CDT-813

- **AC1.** The stage bar fills from the run's own phase trail. The six
  segments read the phase the run's payload serves (`phase`, the board's
  fold of the spool's phase events) — not the conformance-only numeric
  stage the bar lit before this change. The mapping is fixed and one: the
  ladder's `claim`, `plan`, `implement`, `review`, `qa`, and `ship` light
  Scope, Plan, Build, Tech Lead review, QA, and Ship in order, and a run
  in `wrap` reads past the bar's last segment (all six lit). Segments the
  run has passed wear their lit state and the current phase wears the
  current mark. The fill has one order and three readings (amended
  2026-12-12 at Step 10b, Tech Lead endorsed): the served `phase` word
  first; then, for a row that serves no phase word and carries the
  conformance fixture's recorded numeric `stage`, that recorded fill —
  the fixture lane's runs are the ones the spool wrote no phase for, and
  the fixture's artboard stage is that lane's only fill (ruling T5.10),
  so it stays as the bar's fail-closed display when no phase word is
  served; and a row that names neither keeps the neutral grey trail
  (ruling G2). A live run with no phase data is that last row: it keeps
  the neutral grey trail. A live run never reads the numeric fill — every
  phase the ladder names is a rung, and a phase word this mapping does
  not name fills nothing. (Amended 2026-12-12, the operator's ruling on
  the AC6 render review, accepted as split: chiefd serves no phase at all
  on a live run today. `GET /v1/runs/CDT-812` answers `phase: null` and
  `stage: null`, and that run's journal carries no phase event. Serving
  the phase is CDT-816's, not this AC's; the UI consumes the word once
  chiefd serves it. The bar's reader and its four proofs are unchanged —
  until CDT-816 lands, every live run keeps the neutral grey trail and
  the fixture lane keeps its recorded fill.)
  The live evidence this records: the CDT-811 render review found both
  live runs' six bars grey 46 minutes in, one past Build and QA.
  Proof: a web test — a run whose payload names a mid-ladder phase
  lights its passed segments and marks the current one; a run in
  `wrap` lights all six; a run with no phase and no recorded stage keeps
  the neutral trail; a run with no phase word and the fixture lane's
  recorded numeric stage keeps that fill.
  Verify: bash control-plane/test.sh
- **AC2.** Timeline at "24 h" shows every run that was active at any time
  in the last 24 hours, finished runs included. The window is the
  Timeline's only run picker: the lanes stop applying the board's row
  filter (the Active default) on top of it, so a run whose newest journal
  event sits inside the window draws its lane whatever its state — the
  CDT-811 render review found five runs finished 2 to 11 hours earlier
  missing at "24 h" while Today's "Recently finished" named them. The
  header count stays the rows it draws (the CDT-811 AC4 joiner
  unchanged), and the "7 days" and "All" windows keep the same law.
  Proof: a web test — the Timeline at "24 h" draws lanes for finished
  runs whose newest event is inside the window, and the header count
  names every lane it draws.
  Verify: bash control-plane/test.sh
- **AC3.** Run detail for a gate halt answers where the Today card asks. A
  run parked at a gate shows Answer as the detail header's primary
  action — the button focuses the run's steer box (the corrections verb
  the page already carries), the same recommendation the Today card
  leads (CDT-809 AC3) — with Resume keeping its visible-disabled
  reading and Stop live behind it. The CDT-811 AC2 law holds unchanged:
  a running run's detail never paints Resume, and every non-gate state's
  header keeps its shipped actions.
  Proof: a web test — a gate-halt run's detail header leads with Answer
  and the button focuses the steer box; Resume renders disabled; Stop
  stays enabled; a running run's header never paints either.
  Verify: bash control-plane/test.sh
- **AC4.** A shortened "Why it stopped" line cuts at a word boundary. The
  card's one-line reason never ends mid-word: the clip that bounds
  `SHORT_REASON_CHARS` walks back to the last whole word and ends with
  an ellipsis, and the run's full rationale stays one click away — the
  detail pane's Why block prints it whole (the CDT-811 AC3 body). The
  live evidence this records: the CDT-811 render review found the line
  cut mid-word at "…Timeline; DOM/p.".
  Proof: a web test — a gate rationale longer than the bound renders a
  line that ends at a word boundary with an ellipsis and never splits a
  word; a unit test pins the fold and the longer-than-the-bound word's
  fall-back.
  Verify: bash control-plane/test.sh
- **AC5.** The conformance checker stays green with zero FAIL rows. The
  fixture conformance and the byte-pins that pin the wording and marks
  the ACs above change (the stage bar's lit trail, the Timeline's lane
  set, the detail header's Answer primary, the reason line's boundary
  fold) re-pin in the same change (SPEC-048's gates).
  Proof: `check-geometry.sh` passes on the committed tree with zero FAIL
  rows, and the Go lane's byte-pins hold.
  Verify: bash control-plane/cmd/chiefd/web/conformance/lanes-test.sh
- **AC6.** [process] The driver reviews the renders before ship. Before
  the ship gate, the run renders Today, Timeline (24 h), and Run detail
  for a gate-halt run on real data into `/tmp/cdt813-renders/` (never
  committed — the repo is public; the CDT-789 AC6 law; renders, `.db`
  files, and `.claude/runs` never stage) and halts with the paths for
  the driver's visual review. A fix these shots show needing a layout
  change halts and asks instead (the operator's binding answer: the
  phase bars, Timeline rows, and the Answer action already exist in the
  design).
  Proof: the driver's shot set in the ship evidence.

### CDT-742

- **AC1.** A ticket route carries operator text. `POST /v1/route` with
  kind `ticket` accepts an optional free-text `text` field. A value that
  is non-empty after trimming composes the run's premise as the composed
  command of M3 (the SPEC-046 M2 option order unchanged) followed by one
  space and the trimmed text — for example
  `/dev-team:orchestrate CDT-731 --autopilot=patch ignore wall clock` —
  and the route response echoes that composed premise as `command`. The
  composition applies whatever surface the id resolves to (`/orchestrate`,
  or `/epic` for an epic id). An absent, empty, or whitespace-only `text`
  composes today's exact command byte-for-byte. The plugin gains nothing:
  no new flag, no parser key — the orchestrate surface owns the reading of
  trailing operator text, as it does from a terminal. This amends M3's
  composition wording explicitly: the operator text rides after the pinned
  option order, and CDT-789 AC1's "the premise is its composed command"
  reading extends to the composed command plus the operator text.
  Proof: the composition and byte-exact regression tests
  (`control-plane/chief/chief_test.go`).  
  Verify: bash control-plane/test.sh
- **AC2.** The text is stored with the run, and a retry sends it again.
  The premise the run is sent — command and text together — rides the
  run's existing `agent.premise` row: no new journal event kind, no
  `StartPayload` change, and the resume and takeover machinery see it
  unchanged (they ride the same row). `POST /v1/runs/{run}/retry` starts
  the next attempt with the same premise read from the old run's journal
  — the retry path's existing premise read; the retry request body cannot
  override it. Proof: the retry-fidelity test
  (`control-plane/chief/actions_test.go`).  
  Verify: bash control-plane/test.sh
- **AC3.** The UI shows the field and the text. The route form gains an
  optional operator-text field on the ticket route; the composed-command
  preview includes it when present; the run detail shows the text the run
  was sent — its premise, journal-derived, with no private UI state
  source. Proof: the web test for the field, the preview, and the detail
  read (`control-plane/cmd/chiefd/web_test.go`).  
  Verify: bash control-plane/test.sh
- **AC4.** Tests cover the three behaviours. The Go lane asserts: a route
  with text composes command plus text; a route without text composes
  byte-for-byte today's command; a retry of a run whose premise carries
  text starts the next attempt with the same text. Proof: the CDT-742
  tests in `control-plane/chief/chief_test.go`,
  `control-plane/chief/actions_test.go`, and
  `control-plane/cmd/chiefd/web_test.go`.  
  Verify: bash control-plane/test.sh
- **AC5.** [process] The driver reviews the renders before ship. Before
  the ship gate, the run renders the route form field and the run detail
  text in light and dark into a temp directory (never committed — the
  CDT-789 AC6 law: renders never stage) and halts with the paths for the
  driver's visual review. A fix the shots show needing a layout change
  halts and asks instead.
  Proof: the driver's shot set in the ship evidence.

### CDT-836

- **AC1.** The run detail view lists the session's helper agents. One row
  per helper the host session's `subagents/*/meta.json` rows carry: the
  type (`subagent_type`), the description, the state (`running`,
  `completed`, `cancelled`, `failed`), the start time, the end time, and
  the `error` text when one is set. chiefd serves the reading — a new
  `GET /v1/runs/{run}/subagents`, bound to the run's journaled host session
  id and read through the host session-tree seams the output tail already
  uses (the grok session tree is the layout this change pins; a host whose
  session tree carries no `subagents/` rows answers an explicit empty
  result with its reason, never an error) — and the page never reads the
  session directory itself. A status word the state set does not name
  renders as that raw word (fail-closed). The observed status census is
  the state set's evidence: 14675 completed, 161 cancelled, 86 failed,
  6 running across the host's recorded sessions (2026-12-15).
  The list reads in the operator's order, not the host's (the driver's
  render review, 2026-12-15): the helpers the host cancelled and the
  helpers that failed lead, one row each, and the finished helpers fold
  into one counted row per type — "finder x27 completed" — that opens on
  a click or the keyboard. A type with one finished helper has nothing to
  count: it draws a plain row. The fold head carries one chevron marker,
  centred on its own text line — right when closed, down when open — and
  no second glyph beside the state icon. A row's time pair is the start's
  clock time and the helper's length, "21:05Z · 7 min"; the pair names no
  length the host did not close, and a state word outside the set keeps
  its own row so the fold never hides a word the page cannot name.
  Proof: a Go unit test over a fixture session tree — every row's fields,
  the absent-tree empty result with its reason, and an unknown status
  word's fail-closed render — and a web test that draws the rows from the
  served document only, pins the ended-first order, the counted fold with
  its count and expander, the head's single marker element on the text
  line, the one-finished-helper plain row, and the clock-and-length pair.
  Verify: bash control-plane/test.sh
- **AC2.** A cancelled or failed helper shows with an icon and a label.
  While the run has not continued since that helper ended — the run's last
  session output (the checks row's `last_progress_ts`) is not after the
  helper's end time — the view says so in one line, for example
  "IC4 cancelled 10 h ago (interrupted by process restart). The run has
  not continued since." The line carries the helper's type, its state, the
  age of its end, and its own `error` text; the transcript's lines carry
  no timestamps of their own, so the last output time is the not-continued
  measure. A run whose last output is after the helper's end shows the
  icon and the label without the sentence. The helper's own error text
  rides its row, muted, after the description — never as a leading line of
  its own, which reads as the heading of the rows under it (the driver's
  render review, 2026-12-15).
  Proof: a web test — a cancelled helper with a last output before the
  helper's end renders the icon, the label, and the one line with the
  error text and the not-continued sentence; a last output after the end
  renders the icon and the label only; the error text prints inside the
  row, after the description.
  The rendered one line comes from a fixture whose run takes no turn after
  the cancel, because a live run that continued cannot show it; committed
  fixtures stay synthetic.
  Verify: bash control-plane/test.sh
- **AC3.** The transcript pane shows a marker row at each runner re-spawn,
  takeover, and session reload, with the time and the cause from the
  journal (for example "Runner restarted by chiefd upgrade, session
  reloaded"). The rows are the run's own journal evidence: a fresh
  `agent.start` attempt or an `adopted attempt N` stint names a re-spawn,
  a halted-then-resumed road names the takeover, and a new `agent.session`
  session id on the same attempt names a session reload. Each marker row
  carries its time and the cause the payload names; a road the mapping
  does not name keeps the row's kind word (fail-closed). The marker prints
  in the transcript, not only in the rail (the driver's render review,
  2026-12-15): the pane anchors each marker at the transcript line the
  journal's own time reaches, and a host whose records carry no time
  anchors it at the head of the bounded tail, where the row's own clock
  names the point. A road's cause is the journal's named words — the start
  intent's `reason`, the lease row of the same instant, the stint label of
  the same instant. The command line a start intent carries is never a
  cause: it names what the runner ran, not why the run restarted, and it
  reaches no marker row and no tooltip. One marker per line: a rail row
  clips its cause to one line and carries the whole reading on the row's
  tooltip.
  Proof: a web test over a synthetic journal — one marker row per
  re-spawn, takeover, and reload, each with its time and cause, and an
  unmapped road's kind-word fall-back; the same fold pins its causes to
  the journal's words and refuses the command line; the transcript pane
  draws the marker rows and the rail titles each row its whole reading.
  Verify: bash control-plane/test.sh
- **AC4.** The Stalled badge shows its reason and duration: "No session
  output for 10 h 2 min (limit 10 min). Last output 21:29Z." The data is
  the checks reading (`no_progress`, `last_progress_ts`) plus the run's
  `progress_limit_s`, which the checks row serves from the run's
  `run_started` state — the field joins the `Check` row so the page needs
  no second fetch. A run with no progress time never claims the reading,
  and the badge keeps the CDT-697 isStalled fold (absorbing CDT-694) as
  the only trigger. The Board carries the same line on the card it opens
  for the run — the det pane's Status row — and the board row titles it
  (the driver's render review, 2026-12-15).
  Proof: a web test — a stalled run's badge carries the duration, the
  limit, and the last output time, the Board's card prints the same line,
  and a run with no progress time never renders the line.
  Verify: bash control-plane/test.sh
- **AC5.** The conformance checker stays green with zero FAIL rows. The
  byte-pins that pin the copy and marks the ACs above add (the helper
  rows, the not-continued line, the restart markers, the stalled reason
  line) re-pin in the same change (SPEC-048's gates).
  Proof: `check-geometry.sh` passes on the committed tree with zero FAIL
  rows, and the Go lane's byte-pins hold.
  Verify: bash control-plane/cmd/chiefd/web/conformance/lanes-test.sh
- **AC6.** [process] The driver reviews the live render before ship. The
  run renders Run detail for CDT-830's run of 2026-12-14/15 — the
  cancelled IC4 helper `01a2766c-0762-7331-96c2-26577895b362` — against
  the live chiefd into `/tmp/CDT-836-renders/` and halts with the PNG
  paths for driver review before the ship gate. Committed fixtures stay
  synthetic; renders, session files, journals, `.claude/runs`, and `.db`
  files never stage (the repo is public; the CDT-789 AC6 law). The live
  case carries the restart marker and the not-continued line when its
  journal names the road; when the live run's journal at render time
  carries no restart row, that part is post-deploy: the driver verifies
  after the release.
  Proof: the driver's shot set in the ship evidence.

  Execution rules the driver set for this run (binding): a patch release
  through `/release`, the release commit subject ending `(CDT-836)`; ship
  cards ride the autopilot ledger — a correction the driver answered is a
  decision card with actor `claude-opus-driver` and `decided_by: operator`,
  a gate autopilot passes by itself stays `decided_by: auto`, and nothing
  writes `decided_by: user`; a `rework` ship-choice card lands before the
  release commit and a `merge` card only after the push; never a `halt`.

### CDT-888

- **AC1.** A correction the host session receives closes `injected`, never
  `failed`, with no JSON-RPC answer to the steer frame's request id required.
  On Grok ACP the witness is either (a) a live, non-replayed
  `session/update` `user_message_chunk` in the session's own stream carrying
  the correction's `[correction_seq=<seq>]` tag or its message text, or (b) a
  non-replayed turn-begin witness (`session/update` `session_info_update`)
  stamped after the steer frame's write while the pair is open. The first
  witness journals `agent.steer` outcome `delivered: true, injected: true,
  at: <witness stamp>, request_id: <steer frame id>` with no fabricated
  answer. The request-answer close, the answer-wait bound and the run-end
  close read the same witness: a witnessed frame closes `injected` at the
  witness stamp, including at run end; the first terminal signal wins (a host
  error answer landing before the witness closes `failed` with its message);
  a late answer or witness after the close changes nothing; replayed frames
  (`params._meta.isReplay: true`) never witness. A host whose transport names
  no witness keeps its existing closure. A delivered correction with no ACP
  answer to its request id closes `injected` before the bound; an unwitnessed
  frame with no answer still closes `failed` at the bound.
  Proof: `control-plane/hostadapter/cdt888_test.go` — the live
  `user_message_chunk` tag match, replay exclusion for chunk and turn-begin
  frames, turn-begin after arm, error-answer-before-witness failure, and late
  witness/answer inertness; `control-plane/chief/cdt888_delivery_test.go` — a
  hermetic fake Grok ACP session (temp root, ephemeral port, never live
  chiefd/journal) whose correction text and turn-begin reach the session with
  no response to the steer request id: `GET /v1/runs/{id}` and the
  corrections read expose `injected` with the witness stamp and request id
  preserved before the short test bound, a sibling no-witness session closes
  `failed` at the bound, and a witnessed frame closes `injected` at run end.  
  Verify: bash control-plane/test.sh
- **AC2.** A failed correction stops making a live run read
  `needs_operator: true` when the run makes progress after the failure or the
  operator acknowledges the correction in Chief; the correction stays
  `failed`. A failed correction is open only while it is unacknowledged and
  no progress stamp is strictly newer than its failure stamp
  (`CorrectionReport.at`): progress is a `run_progress` output time
  (`last_progress_ts`), a new attempt boundary (`run_started`/`run_resumed`,
  `attempt_ts`), or a phase change — the newest mapped decision-card stamp
  the served `phase` fold accepts. A heartbeat alone never clears the
  reading; a run with no progress reading keeps paging; equal-second stamps
  keep paging; an absent or unparseable stamp never clears. Clearing the
  failed-correction cause leaves independent readings standing: a quiet
  running run still reads `needs_operator: true` on its watchdog reading, and
  `GET /v1/runs`, `GET /v1/runs/{id}`, and `GET /v1/runs/{id}/corrections`
  agree on the correction's state and acknowledgment.
  Proof: `control-plane/chief/cdt888_clear_test.go` — an undelivered
  correction followed by a `run_progress` row clears `needs_operator` on both
  run surfaces while `corrections[].state` stays `failed`; a later attempt
  boundary clears; a newer mapped phase card clears; heartbeat-only,
  no-progress, and equal-stamp runs keep paging; a quiet run keeps its
  reading; `control-plane/chief/cdt888_ack_test.go` — an acknowledged failed
  correction clears the reading while the state stays `failed`.  
  Verify: bash control-plane/test.sh
- **AC3.** Chief's served `needs_operator` reading — the one flag the Needs
  you page and the Today digest count from — is true for a non-terminal run
  only when one of these stands: an open halt that is not `operator_halt` and
  is not shipped, resolved, superseded, or archived; a quiet or stalled
  running run (the existing watchdog/no-progress reading); or a failed
  correction that is unacknowledged and has no progress stamp strictly after
  its failure stamp (AC2). An open question (`operator_ask`) counts through
  the open-halt arm. An acknowledged or progress-followed failed correction
  never counts; terminal runs (`completed`, `failed`) never count; the
  existing R1–R5 rules (supersession, completion resolution, seven-day halt
  archive, `operator_halt` as history) are unchanged. `GET /v1/runs`,
  `GET /v1/runs/{id}`, Needs you, and Today read the same served
  `needs_operator` and no page-side rule re-derives the set; a run dropped by
  a cleared failed correction leaves Needs you and Today, and a run with an
  open failed correction counts once in both.
  Proof: `control-plane/chief/cdt888_clear_test.go` — the membership table
  (open halt pages; `operator_halt`, superseded, resolved, archived,
  completed, and failed do not; quiet running pages; fresh unacknowledged
  failed correction pages; acknowledged or progress-followed failed
  correction does not; cleared failed correction on a quiet run pages;
  `operator_ask` pages); `control-plane/cmd/chiefd/web_test.go` — Needs you
  and Today render and count from `r.needs_operator === true`, dropping a
  cleared failed correction and showing a fresh one, with the Today count
  equal to the served Needs-you set.  
  Verify: bash control-plane/test.sh
- **AC4.** The operator can acknowledge a failed correction in Chief,
  durably and idempotently. `POST /v1/runs/{run}/acknowledge` takes no
  required body, acknowledges every currently failed unacknowledged
  correction of the run, and answers 202 with the acknowledged `seq` list; an
  unknown run answers the typed 404 (`ErrUnknownRun`); a run with no
  unacknowledged failed correction answers 202 with an empty list and writes
  nothing. Each acknowledged correction appends one JSON line
  `{"run_id":"<id>","correction_seq":<seq>,"ts":"<UTC>"}` to the
  control-plane-owned append-only record
  `$MROOT/.claude/runs/chief/acknowledged.jsonl` (`O_APPEND`, one write per
  line, torn last line tolerated; record-ownership row 16,
  `control-plane-only` / `append-only-merge`). Acknowledgment is additive on
  the read surface: `CorrectionReport` carries `acknowledged: true` while
  `state` stays `failed`. A repeat acknowledge writes no duplicate line and
  changes no state; a later failed correction on the same run reads
  unacknowledged and pages again; a record-write failure answers an error
  and leaves the correction unacknowledged; an unreadable or corrupt record
  fails toward paging. Run detail and Needs you rows render a small
  Acknowledge control in the current Chief style when the run carries an
  unacknowledged failed correction; the control posts the verb and refreshes
  the board, and stops rendering once the served correction reads
  acknowledged or cleared.
  Proof: `control-plane/chief/cdt888_ack_test.go` — the 202 payloads, 404,
  empty no-op, the one-line append, repeat idempotence, the additive
  `acknowledged` flag on `GET /v1/runs`, `GET /v1/runs/{id}`, and
  `GET /v1/runs/{id}/corrections` with state `failed`, the cleared
  `needs_operator` reading, re-paging for a later failed correction,
  torn-line tolerance, and unreadable-record fail-toward-paging;
  `control-plane/cmd/chiefd/web_test.go` — the served Run detail and
  Needs-you-row Acknowledge control, its POST wiring and refresh, and its
  absence when no unacknowledged failed correction stands.  
  Verify: bash control-plane/test.sh
- **AC5.** [process] Ship as a patch with `/release`; post-deploy the driver
  verifies on live chiefd that a real Grok correction whose text reaches the
  session closes `injected` with no `session/prompt` answer, and that the
  Acknowledge control on Run detail and Needs you clears a stale
  failed-correction reading in the live UI (no render review is required for
  the control). `bash control-plane/test.sh` and
  `bash skills/control-plane/test.sh` pass; `control-plane/VERSION` bumps
  where the diff touches `control-plane/` (CDT-692 gate); the plugin version
  triple (`CHANGELOG.md`, `.claude-plugin/plugin.json`, root `package.json`)
  matches; the release commit subject ends `(CDT-888)`; no run journal,
  `.db`, render, or file whose name is shell or SQL text is committed.
  Decision cards: a card recording an answer the driver sent as a correction
  uses actor `claude-opus-driver`, `decided_by: operator`; auto-passed gates
  stay `decided_by: auto`; never `user`; the run writes no operator or
  `claude-opus-driver` card itself; a gate halt ends the turn and waits for
  the driver. Record the live checks as post-deploy evidence, not UNVERIFIED.

### CDT-956

- **AC1.** A live attempt is never hidden behind a stopped one. `GET /v1/runs`
  serves `superseded_by` as the ticket's carrying attempt (R1 amended): the
  newest attempt of the ticket that is live — `claimed`, `running`,
  `suspended`, or a halted attempt the operator did not choose (any
  `halted:<reason>` other than `operator_halt`, not archived) — or ended with a
  result (`completed`, or the shipped `operator_halt` stop); when no attempt
  qualifies, the newest attempt by the existing R1 order (attempt number, then
  newest journal event, then run id). Every other attempt of the ticket names
  that carrier in `superseded_by`; the carrier carries none. A newer
  `operator_halt` or `failed` attempt therefore never supersedes a live or
  completed older attempt, and `needs_operator` keeps its reading with the
  carrier not subtracted. Proof: a test journal with `CDT-904-r3` `running` and
  `r4`..`r8` `halted:operator_halt` serves `r3` with no `superseded_by` and
  `r4`..`r8` naming `r3` (fails before the fix); an older `halted:stalled`
  attempt with a newer `operator_halt` serves the stalled attempt as carrier;
  an older `halted:workflow_halt` attempt with a newer `failed` attempt serves
  the workflow halt as carrier; a later `completed` attempt still carries its
  ticket (the existing six-halt fold unchanged); no journal row is rewritten.  
  Verify: bash control-plane/test.sh
- **AC2.** Chief's page never hides a live run as superseded: `ticketRows`
  keeps a row carrying `superseded_by` when the row is live — `running`,
  `claimed`, `suspended`, or `halted` waiting for an answer (a halt the
  operator did not choose, not archived). A `running` row with `superseded_by`
  set therefore still appears under Running on Runs (list, board, timeline),
  counts in the active-run count and the running tallies of Today ("Working
  now", working count) and the phone views ("Now: N running"), and is listed
  with its carrier's earlier attempts. Proof:
  `control-plane/cmd/chiefd/web_test.go` — a served row set with a `running`
  row carrying `superseded_by` plus its carrier keeps the running row in the
  page's folded row set, the Running band claims it, and the counts include it;
  `control-plane/cmd/chiefd/web/test-chief-runs.sh` updated pin.  
  Verify: bash control-plane/test.sh
- **AC3.** Read-model copy parity and honest pins. The staged fold
  (`control-plane/cmd/chiefd/web/conformance/fixture-view.js`) restates the
  AC1 carrier rule and `fixture.json`'s `provenance.live_work_note` names it;
  the expectations that encoded the newest-attempt-supersedes rule are updated
  in place, never weakened (`control-plane/chief/board_test.go` failed/stopped
  carrier cases, `control-plane/cmd/chiefd/web_test.go`'s `oneRowPerTicket`
  pattern, `TestTheStagedFoldMirrorsTheGoLiveWorkConstants` literals and the
  folded-row model, `control-plane/cmd/chiefd/web/test-chief-runs.sh`'s ticket
  fold pin); the CDT-788 R2/R4/R5 readings and the snapshot lane
  (`control-plane/chief/snapshot_test.go`) keep their readings and no journal
  row is added, deleted, or rewritten.  
  Verify: bash control-plane/test.sh
- **AC4.** [process] Post-deploy driver check: after the patch release deploys
  and the live chiefd runs it, the driver opens Chief and confirms `CDT-904-r3`
  (or any run live at that moment) shows under Running on Runs (list, board,
  timeline), Today, and the phone views, and `GET /v1/runs` serves no
  `superseded_by` on that running run; record the evidence in Linear CDT-956.
- **AC5.** [process] Ship as a patch with `/release`: `bash
  control-plane/test.sh`, `bash tools/spec-lint.sh`, and `bash
  skills/docs-drift/test.sh` pass; `control-plane/VERSION` bumps where the diff
  touches `control-plane/` (CDT-692 gate); the plugin version triple
  (`CHANGELOG.md`, `.claude-plugin/plugin.json`, root `package.json`) matches;
  the release commit subject ends `(CDT-956)`; no run journal, `.db`, render,
  or file whose name is shell or SQL text is committed. Decision cards: a card
  recording an answer the driver sent as a correction uses actor
  `claude-opus-driver`, `decided_by: operator`; an autopilot-passed gate stays
  `decided_by: auto`; never `decided_by: user`.

## Alternatives considered

- **Fix only the page.** Rejected for CDT-956: the server would keep serving
  `superseded_by: <stopped run>` on the ticket's live run, so every other
  reader of the payload (the rail count, the detail doc, the staged lane)
  would still read the wrong carrier; the operator ruled the fold is fixed
  server-side with the page rule as a safety net.
- **Never set `superseded_by` on any live row server-side.** Rejected for
  CDT-956: a later `completed`/`shipped` attempt must still carry the ticket
  (R1), and leaving a live row's `superseded_by` unset would put two carrier
  rows in the payload; the page keeps the live row visible instead (AC2).

- **Print the lifecycle's vertex ids on the bar instead of mapping them.**
  Rejected for CDT-813 AC1: the six words are the artboard's fixed chrome
  (Timeline.html:78-90), so swapping them for the spool's internal
  `claim`/`implement` ids trades the operator's words for the machine's.
  The one fixed mapping — `claim`→Scope through `review`→Tech Lead review —
  fills the artboard's own words from the journal, and `wrap` reads past
  the bar rather than inventing a seventh segment (which would be a layout
  change the operator's ruling forbids without a halt).
- **Keep the board's Active filter on the Timeline and add a finished
  group.** Rejected for CDT-813 AC2: the window is already the view's one
  picker, and a second picker (the state filter) is exactly what dropped
  the finished runs. One picker keeps the header count honest with no
  third lane group to word.
- **Drop the cut tail of the reason line without an ellipsis.** Rejected
  for CDT-813 AC4: the ellipsis is the reader's signal that text
  continues — without it a cut line reads as a complete sentence, and the
  operator never learns the rationale continues on the detail pane.
- **Move Answer into the decision pane only and leave the detail header
  without it.** Rejected for CDT-813 AC3: the Today card already
  recommends Answer for the same state (CDT-809 AC3), so the two screens
  disagreeing is the defect — the header button is the detail pane's
  primary action riding the verb the cards already word, not a new verb.
- **Hide Retry at zero budget instead of disabling it.** Rejected for
  CDT-811 AC1: CDT-809 AC3 keeps Retry visible as the parked halt's
  secondary card, so the disabled card with its "no retries left" tag
  keeps the pane's shape while the button the budget refuses can never be
  pressed — hiding it would silently rewrite CDT-809 AC3's pane.
- **Hide the Resume button on a live run too.** Rejected for CDT-811 AC2:
  the visible-disabled reading is the CDT-731 visible-only answer the
  halted pane keeps; restricting it to the halted and stalled states
  removes it from the live states it never had a reason to paint, without
  a second visibility rule for the pane's own states.
- **Shorten the pane heading to the gate name alone.** Rejected for
  CDT-811 AC3: the key line already carries the ticket key, so the
  heading's job is the readable sentence — the title plus the gate — and
  the operator scans the pane without reading the gate's internal
  question twice (the CDT-790 AC3 short-reason law, applied to the pane).
- **Hide the Done column in Active mode instead of wording it.** Rejected
  for CDT-809 AC4: Active is live work only (CDT-788 R5), so its Done
  column carries no Active reading to word — hiding it says the same thing
  without a sentence the operator must read.
- **Keep Retry as the recommended action on a parked gate halt.** Rejected:
  the workflow_halt budget is 0 (CDT-731 AC7), so Resume refuses there by
  contract and Retry starts a fresh attempt that drops the parked work;
  Answer — the correction the takeover itself uses — is the recovery path
  that respects the budget.
- **Let the operator resume a `halted:operator_halt` run.** Rejected: the
  C2 budget contract gives `operator_halt` budget 0 by design — an operator
  resume that bypassed it would fork the budget rule or widen
  `RetryBudgets`, and the recovery path (retry, a fresh attempt) preserves
  the same work without touching the contract.
- **Hard-code the autopilot vocabulary in Go.** Rejected: it duplicates
  `skills/autopilot/parse-flags.sh` and drifts when the plugin's token set
  changes; the seam costs one exec per route.
- **Serve the output tail from the in-memory capture.** Rejected: the
  capture is lost on a chiefd restart, which is exactly when an operator
  needs the detail view; the journaled `agent.session` rows and the host's
  transcript on disk are the durable source.
- **Journal a `run_retried` event on the old run.** Rejected: the closed
  event set needs no new kind — the new run's own claim row is the record,
  and the old run's terminal state stays untouched.
- **Let the browser read the host transcript directly.** Rejected: it
  breaks the one-API rule (AC9) and would need a file-serving endpoint
  outside `chief.Handler`'s fold discipline; the chief's bounded tail keeps
  the read server-side, capped, and journaled-source-only.

## Validation

Proof plan — each row names the test that lands the AC's evidence
(`control-plane/test.sh` runs the whole Go lane; the record below is filled
with landed proof as the work merges):

- AC1/AC8: `control-plane/chief/chief_test.go` — the `ticket` route starts
  one run per route with zero store rows, refuses an illegal autopilot
  token and an unknown id before any row, and repeat routes allocate
  `<slug>-rN` attempt ids
- AC2/AC7: `control-plane/chief/actions_test.go` — stop from `running` and
  `claimed`, resume through the resume seam with the spent-budget refusal,
  retry from `failed`/`halted` with the same ticket field, and the typed
  refusal set
- AC3: `control-plane/chief/output_test.go` — the detail fields, the
  journal row list, and the per-host bounded transcript tail
- AC4/AC5/AC6/AC9: `control-plane/cmd/chiefd/main_test.go` — the served
  page's board markup, the model preflight, the loopback bind, and the
  `/v1`-only fetch contract
- The supervision-gate widening for the operator resume is proved in
  `control-plane/agent/agent_test.go`
- CDT-674 AC1–AC4: `control-plane/cmd/chiefd/web_test.go` — the shipped
  bytes of the Needs-you inbox, the run-detail view swap, the per-host
  transcript decoder and raw toggle, and the theme token swap
- CDT-676 AC1: `control-plane/cmd/chiefd/web_test.go` — the shipped
  `OUTPUT_POLL_MS` const inside its 1500..2500 ms range and the
  `setInterval` that consumes it
- CDT-697 AC1–AC7: `control-plane/cmd/chiefd/web_test.go` — the two-pane
  triage home, the decision choice cards, the artboard RunDetail, the canvas
  tokens, the needs-you stalled fold, and the updated CDT-672/674 pins
- CDT-788 AC1–AC7: `control-plane/chief/board_test.go` — the R1–R4 fold with
  the injected 7-day clock; `control-plane/chief/snapshot_test.go` — the AC7
  two-clock proof over the committed live snapshot; and
  `control-plane/cmd/chiefd/web_test.go` — the served page's flags, the retired
  toggle, and the staged fold's byte-pins on the Go authority
- CDT-789 AC1–AC6: `control-plane/chief/board_test.go` and
  `control-plane/chief/title_e2e_test.go` — the route-time title, the
  backfill fold, and the served subject chain;
  `control-plane/cmd/chiefd/web_test.go` — the age ladder, the state-word
  table, the served version pair, and the layout cells;
  `control-plane/chief/snapshot_test.go` — the restored snapshot lane both
  proof sets read
- CDT-809 AC1: `control-plane/chief/actions_test.go` — the retry's copied
  title under the `-rN` id — and `control-plane/chief/board_test.go` — the
  newest-titled-attempt backfill
- CDT-809 AC2: `control-plane/chief/board_test.go` — the closed-status fold
  that moves a shipped ticket's halt out of needs-operator
- CDT-809 AC3/AC4: `control-plane/cmd/chiefd/web_test.go` — the Answer
  recommendation and note post on the parked gate halt, the question
  wording, and Active's hidden Done column
- CDT-811 AC1–AC4: `control-plane/cmd/chiefd/web_test.go` — the spent retry
  budget on the one gate (the detail header's visible-disabled Retry with its
  reason, the card's tag, and no Retry primary on any surface), the
  halted-only visible Resume reading, the gate-halt pane heading that names the
  ticket and the gate with the rationale in the body, and the header joiner's
  empty trailing item. AC5: `check-geometry.sh` passes on the committed tree
  with zero FAIL rows
- CDT-813 AC1–AC4: `control-plane/cmd/chiefd/web_test.go` — the stage bar read
  from the served phase (the ladder's six rungs on the bar's six words, `wrap`
  past the last segment, the neutral trail with no phase), the window as the
  Timeline's only run picker (finished runs draw lanes at "24 h", the head
  counts the lanes it draws, "7 days" and "All" keep the law), the gate halt's
  detail header leading with Answer over the disabled Resume and live Stop with
  the live run painting neither verb, that header's fill on Answer alone (the
  visible-disabled Resume wears the secondary class, a live run paints no fill,
  a stall keeps its filled Resume), and the reason line cut at the last whole
  word with the rationale whole on the Why block. AC5: `check-geometry.sh`
  passes on the committed tree with zero FAIL rows — the Timeline lane set
  re-pins from 3 lanes to the 6 the window draws
- CDT-888 AC1: `control-plane/hostadapter/cdt888_test.go` and
  `control-plane/chief/cdt888_delivery_test.go` — live `user_message_chunk`
  tag witness, turn-begin witness after the write, replay exclusion,
  error-before-witness failure, late witness/answer inertness, delivered
  correction with no ACP answer closing `injected` before the bound, and the
  run-end `injected` close
- CDT-888 AC2–AC4: `control-plane/chief/cdt888_clear_test.go` — progress,
  attempt-boundary, and mapped phase-card clear; heartbeat-only, no-progress,
  and equal-stamp paging; quiet-reading preservation; the membership table.
  `control-plane/chief/cdt888_ack_test.go` — the acknowledge verb, 404,
  one-line record append, additive `acknowledged` flag, idempotence,
  re-paging, torn-line tolerance, and fail-toward-paging.
  `control-plane/cmd/chiefd/web_test.go` — Needs you/Today counting from the
  served flag and the Acknowledge control on Run detail and Needs you rows
- CDT-888 AC5: `bash control-plane/test.sh` and
  `bash skills/control-plane/test.sh` green at the patch release; the live
  Grok correction close and the live Acknowledge UI check are post-deploy
- CDT-956 AC1–AC3: `control-plane/chief/board_test.go` and
  `control-plane/chief/cdt956_carrier_test.go` — the carrier fold (`r3`
  running with `r4`..`r8` `operator_halt`; stalled/workflow-halt carrier over a
  newer stopped/failed attempt; completed carrier unchanged) and the updated
  board expectations; `control-plane/cmd/chiefd/web_test.go` and
  `control-plane/cmd/chiefd/web/test-chief-runs.sh` — the page's live-row
  safety net, the Running band and count membership, the staged fold mirror,
  and the updated pins. AC4–AC5: the post-deploy live check and the patch
  release are process evidence

## Version History

| Date | Change |
|------|--------|
| 2026-12-28 | **`### CDT-956` ACs added:** a live attempt is never hidden behind a stopped one — `GET /v1/runs`'s `superseded_by` names the ticket's newest live (claimed/running/suspended, or a halt the operator did not choose) or result-bearing (completed/shipped) attempt, falling back to the newest attempt when none qualifies, so a newer `operator_halt`/`failed` attempt never supersedes a live or completed older attempt (AC1); the page's `ticketRows` keeps a live row even when `superseded_by` is set, so a running run stays under Running on Runs (list, board, timeline), Today, and the phone views and counts (AC2); the staged fold mirror and existing pinned expectations update in place (AC3); the post-deploy driver check (AC4, [process]) and the patch-release rules (AC5, [process]). |
| 2026-12-20 | **`### CDT-888` ACs added:** a correction the host session receives closes `injected` on a Grok ACP delivery witness (a live non-replayed `user_message_chunk` carrying `[correction_seq=<seq>]` or the correction text, or a non-replayed turn-begin frame after the write) with no JSON-RPC answer required (AC1); a failed correction stops making a live run read `needs_operator: true` once progress lands strictly after the failure stamp or the operator acknowledges it (AC2); served `needs_operator` — the one flag Needs you and Today count from — pages only for an open non-`operator_halt` halt (including `operator_ask`), a quiet running run, or an unacknowledged, progress-unfollowed failed correction (AC3); the operator's Acknowledge control posts `POST /v1/runs/{run}/acknowledge`, appends to the control-plane-owned `acknowledged.jsonl` (record-ownership row 16), and sets an additive `acknowledged: true` on the correction report while its state stays `failed` (AC4); and the patch ships with `/release` with the live Grok close and live Acknowledge UI check recorded post-deploy (AC5, [process]). `### CDT-788` AC1 and AC6 amended explicitly with the failed-correction reading and its clear rule. The correction-closure and clear-rule subset is also carried by SPEC-057 `### CDT-888` AC1–AC2; SPEC-057 `### CDT-855` AC2–AC3, `### CDT-855-C1` AC5–AC7, and SPEC-058 `### CDT-874` AC3 are amended explicitly to point at it. |
| 2026-12-15 | **`### CDT-836` AC1 amended again (driver render review, DRIVER-RULING-836-RENDER-2, on the 16-PNG set):** the counted fold's head carries one chevron marker as an element — an `.helper-fold-marker` box centred on the head's own text line, right when closed and down when open — and no second glyph; the head sheds the page-wide `details` card chrome and the `+`/`-` pseudo-glyph that drew a chevron over a stray mark. A type with one finished helper draws a plain row, not a fold. Proved by the DOM metrics the ruling names (one marker per head, zero "×" text nodes, marker centre within 2 px of the row-text centre, the x1 plain row) in the stream lane and the render witness. No AC moved; the M14 split grammar is unchanged. |
| 2026-12-15 | **`### CDT-836` AC1–AC4 amended (driver render review, DRIVER-RULING-836-RENDER, on the six-PNG set):** AC1's row shape is the operator's order — the cancelled and failed helpers lead, one row each, and the finished helpers fold into one counted row per type ("finder x27 completed") that opens on a click or the keyboard; a row's time pair is the start's clock time and the helper's length ("21:05Z · 7 min"). AC2's helper error text rides its row, muted, after the description, and the rendered not-continued line comes from a fixture whose run takes no turn after the cancel. AC3 gains the transcript's own marker row at the restart point, pins a road's cause to the journal's named words (the command line a start intent carries is never a cause; a road with no named cause keeps its kind word), and keeps a rail marker to one line with the whole reading on the row's tooltip. AC4 carries the stalled reading on the Board's card as well as the run-detail badge. No AC moved; the M14 split grammar is unchanged. |
| 2026-12-15 | **`### CDT-836` ACs added:** the Chief explains a Stalled run — the run detail view lists the session's helper agents with their type, description, state, start and end times, and error text, read through a new `GET /v1/runs/{run}/subagents` and never from the session directory directly (AC1), a cancelled or failed helper wears an icon and a label with a one-line "the run has not continued since" reading while the run's last output sits before the helper's end (AC2), the transcript pane marks each runner re-spawn, takeover, and session reload with its time and the journal's cause (AC3), the Stalled badge carries its reason and duration from the checks reading plus the run's `progress_limit_s` on the `Check` row (AC4), the conformance byte-pins re-pin with zero FAIL rows (AC5), and the driver reviews the live CDT-830 render into `/tmp/CDT-836-renders/` before ship (AC6, [process]). |
| 2026-12-15 | CDT-834 (SPEC-054) cross-reference: the action set gains the park. `POST /v1/runs/{id}/suspend` (with `?force=true`) ends a `running` run's runner at its step boundary and frees its slot; `suspended` is a new state, not a halt, so it rides the Queued band and column and never appears in `/v1/halts`. The UI law is unchanged: `ACTIONS` admits `suspend` from `running`, keeps `stop` admitted from `suspended` (SPEC-054 D5), `CHOICES` places the park ahead of the destructive verb so Stop stays the gate's last admitted verb on every surface (the one order `TestTheGateVerbsRideOneOrderOnEverySurface` pins from the served DOM), and the park never takes a card's primary slot, so it draws bordered. The state renders with its own mark and label, one status colour (`--st-claimed`). Proofs: `TestSuspendAndResumeButtonsGateOnState`, `TestTheSuspendedStateRendersWithIconAndLabel` (`control-plane/cmd/chiefd/`). |
| 2026-12-14 | **`### CDT-742` ACs added:** the ticket route takes free operator text — an optional `text` field on `POST /v1/route` with kind `ticket` composes after the command of M3 (`/dev-team:orchestrate CDT-731 --autopilot=patch ignore wall clock`), the premise row keeps it, a retry sends it again, the route form shows the field, and the run detail shows the text; the driver reviews the light/dark renders before ship ([process]). |
| 2026-12-12 | **`### CDT-813` AC1 amended (operator ruling on the AC6 render review, accepted as split):** chiefd serves no phase word, so the bar has nothing to fill from. The operator confirmed it for a live run — `GET /v1/runs/CDT-812` answers `phase: null` and `stage: null`, and that run's journal carries no phase event — so AC1 names CDT-816 as the owner of serving the phase. The UI keeps the reader it ships: it fills from the served word once chiefd serves it, and until then the live path keeps the neutral grey trail and the fixture lane keeps its recorded fill (the Step 10b row below). The web test is unchanged. AC3's rejected render was a style defect, not a spec change: Answer is the gate halt's only filled verb and Resume wears the secondary class, which is what AC3 already asks. |
| 2026-12-12 | **`### CDT-788` AC6 amended (CDT-813 Step 10b, spec-internal drift):** the Active-default view set is Runs, Board, and Console — the Timeline leaves it. CDT-813 AC2 made the window that view's only run picker, so the Active filter no longer narrows the Timeline's lanes and the AC's list of Active-default views named a view the shipped page no longer filters. No code change: the CDT-813 diff is the source of the new behavior. |
| 2026-12-12 | **`### CDT-813` AC1 amended (Step 10b, Tech Lead endorsed):** the bar's fill order is named in full. The served `phase` word fills first; a row that serves no phase word and carries the conformance fixture's recorded numeric `stage` keeps that recorded fill as the bar's fail-closed display (the fixture lane's only fill, ruling T5.10); a row that names neither — every live run with no phase data — keeps the neutral grey trail (ruling G2). The live path never reaches the numeric fill: the spool's ladder names a phase for the runs it serves. Code and the web test are unchanged; the AC now names what both already do. |
| 2026-12-12 | **`### CDT-813` ACs added:** the Chief reads the live run's own trail — the stage bar fills from the run's journaled phase (the ladder's vertices mapped onto the artboard's six words, grey where no phase is journaled, AC1), Timeline at "24 h" keeps every run active in the window with the window as its only run picker and the header count naming every lane (AC2), Run detail leads a gate halt with Answer — the Today card's own recommendation — over the disabled Resume (AC3), a shortened "Why it stopped" line cuts at a word boundary with the full rationale one click away (AC4), the conformance fixtures re-pin with zero FAIL rows (AC5), and the driver reviews the three-screen render set on real data before ship (AC6, [process]). |
| 2026-12-12 | **`### CDT-811` ACs added:** the Chief shows only the actions and text that fit the run's state — a spent retry budget never renders a live Retry anywhere (the gate refuses it at `retry_remaining` 0, amending CDT-809 AC3's parked-halt pane to a disabled-but-visible Retry, AC1), a running run's detail shows Stop as its primary and never the visible-disabled Resume reading (AC2), the Needs-you pane's gate-halt heading names the ticket and the gate instead of the gate's internal question string (AC3), no header line ends with a bare separator when its last fact is empty (AC4), the conformance fixtures re-pin with zero FAIL rows (AC5), and the driver reviews the five-screen render set on real data before ship (AC6, [process]). |
| 2026-12-11 | **`### CDT-809` ACs added:** the Chief on real data — a retried run keeps its ticket title (the copy from the ticket's newest titled attempt outranks a store re-read on the retry path only; untitled old attempts backfill from the newest titled attempt, AC1), a shipped ticket leaves Needs you (a halt whose local store item reads closed joins the R2 resolution reading, AC2), a gate decision recommends Answer (the note field that posts a correction, with Retry and Stop secondary, AC3), Board Active hides its Done column instead of claiming nothing finished (AC4), and the driver reviews the shots from the fixture and live-snapshot lanes, light and dark (AC5, [process]). |
| 2026-12-11 | **`### CDT-790` ACs added:** one sort rule and a lighter layout — one shared sort function orders every screen (group order Needs you, Running, Queued, Done; newest event first inside a group, superseding the RUNS_ROW_ORDER state rank), Today caps at five Needs-you items plus all live work plus the last five finished with "Show all" links into the filtered Runs view, halt cards carry one short reason line with the long prose moved to Run detail, the timeline defaults to the last 24 hours with "7 days" and "All" toggles, the Console defaults to live work only with the real chiefd uptime, and the driver's evidence covers the fixture and live-snapshot lanes, light and dark. |
| 2026-12-10 | **`### CDT-806` ACs added:** the Chief shows the Linear title for every ticket run — the route journals the request's title when the store read names none (AC1), the Step-1 title fence pins its run id to the `AUTOPILOT_RUN_ID` environment variable and one fence (AC2; the live root cause is the CDT-806 run's Step 1 journaling against an invented `orchestrate-CDT-806-…` id instead of the env run id), every existing untitled run backfills from the same tracker read through the local-store `linear_id` + H1 mirror and no surface prints the ticket key twice on one row (AC3), and the driver's evidence rides the outside-the-repo live-journal snapshot lane (AC4, the CDT-789 AC6 law). |
| 2026-12-10 | **`### CDT-789` ACs added:** the Chief names real work — the title column carries the ticket's title (recorded at route time from the local store item, backfilled once for old runs, the command line dead as a title), the ages read the operator's ladder ("42m" / "5h" / "8d" / "Nov 25", never wrapping), one mapping table words every state ("Needs a decision" for the workflow halt with its orange needs icon, "Stalled" only for no session progress, "Stopped" only for the operator's halt, "Could not start" for the handshake failure — superseding the CDT-763-C4 ruling D1 forms where they conflict), the rail names the served chiefd and plugin version from `/v1/version`, the key column truncates without overlap and ticketless runs read "probe" or "ad hoc", and the driver's evidence covers the fixture and live-journal snapshot lanes, light and dark — with the snapshot lane restored after the CDT-788 proof file never landed. |
| 2026-12-10 | **`### CDT-788` AC7 amended (Step 10b DIFFERS):** the single-clock observable ("Needs you = 0 with the one running run live, no Needs-you card") has no clock on the frozen snapshot in the Go lane — R4's archive bound is `2026-12-14T11:12:20Z`, each running row passes its 108 s stall bound minutes after its last heartbeat (`2026-12-10T03:32:52Z`, `2026-12-10T03:32:41Z`), and the copy carries two running runs, not one. AC7 now names the two clocks the copy proves: the archive clock (the halted history reads Needs you 0) and the live clock (the inbox is exactly the two unshipped handshake halts, CDT-751 and CDT-753-r6), plus the running rows' quiet reading past the live clock. It records the staged render lane's one difference — `fixture.json` `provenance.checks_flags` serves `stalled: false` and `no_progress: false`, so the archive-clock render keeps the running rows as live work where the Go test records the stall reading. Proof: `control-plane/chief/snapshot_test.go`. |
| 2026-12-09 | **Step-5 rulings applied to `### CDT-788` (none halts, SPEC-033 BC1):** Q1 — R2 completion scope is `run_completed` only; a later `run_failed` does not resolve the ticket's halted attempts. Q2 — R5 Active membership is the rule's closed set (running, queued, halted that still needs the operator): `failed` is terminal and drops out of Active and Needs you (AC1, AC6 amended); stalled and unresolved non-`operator_halt` halts stay Active. Q3 — R1 is unconditional, so the CDT-753-C6 "Group by ticket" toggle retires (AC2, unchanged). Q4 — the AC7 proof fixture is a committed read-only testdata snapshot derived from the 2026-12-10 live journal, never the live `.claude/runs/run.db` path; the observable (Needs you = 0, one running run live, no Needs-you board card) is unchanged (AC7 amended). |
| 2026-12-09 | **`### CDT-788` ACs added; CDT-672 AC5, the Overview sentence, and the grouping SHOULD bullet amended explicitly:** the board shows only live work — chiefd computes R1–R4 server-side on `GET /v1/runs` (`superseded_by`, `resolved_by`, `archived`, `needs_operator`), one row per ticket on every list (the newest `-rN` attempt; older attempts on Run detail under "Earlier attempts"; the "Group by ticket" toggle retired), a shipped ticket clears its older halted attempts, an `operator_halt` is Done-side history and never "Needs you" (reversing the CDT-763-F2 ruling L2.2/T5.6 inclusion), a halt idle for 7 days archives, and Runs/Board/Timeline/Console default to the Active filter with All as history. No journal row is added, deleted, or rewritten — every rule derives from the replayed journal at serve time. |
| 2026-12-06 | **AC5 amended (CDT-753-C6, ruling R4 — CDT-759 comment `a0b50390`, recorded `bb2b4b89`):** the run list's default is the artboard's flat rows in the board's urgency order, each run keeping its own row, run id, and attempt number; the per-ticket grouping becomes the "Group by ticket" toggle's ON state — one toggle per viewer, saved in `localStorage` inside try/catch, off by default. The Overview and the grouping SHOULD bullet carry the same wording, and the AC5 proof set gains the three Console tests. |
| 2026-11-29 | Format-only repair (CDT-698 seal): Version History re-sorted newest-first; the prose intros above the first AC bullets of `### CDT-674` and `### CDT-676` are removed — the lines the `[history]` and m14-ac-split case 5 checks flag. The removed prose lives in the 2026-11-28 and 2026-11-29 rows below. |
| 2026-11-29 | **### CDT-697 AC added:** the operator's six visual-conformance lines become the contract — two-pane triage home, decision choice cards, artboard RunDetail, canvas tokens (light-first, orange accent, Inter), needs-you never plain running (absorbs CDT-694), Go byte-pins + one operator check; AC7 pins byte-pin honesty. |
| 2026-11-29 | **### CDT-676 AC added:** the output-tail poll's ~2 s bound gains its static proof — `OUTPUT_POLL_MS` stays in the 1500..2500 ms range and the detail pane's `setInterval` consumes the constant (CDT-672 TL review P3 b). |
| 2026-11-28 | **M11–M14 added (CDT-674):** the web UI v2 design pass — the Needs-you triage home (halted first, per-run allowed actions gated on `resume_supported`), the run-detail page (view swap with breadcrumb, four-facts strip, steer input on the corrections verb), the readable per-host session output mirroring the hostadapter decoders with a raw toggle, and the dark/light token swap with the 390 px single column. No new endpoint: every new surface rides the CDT-672 API. |
| 2026-11-27 | **M1 amended (CDT-677, SPEC-046 M8):** the local-store validation is narrowed. "The item file `$MROOT/.claude/backlog/<id>.md` MUST exist — and MUST refuse an unknown id with a typed error before any run row" now applies only to an id that fails the run-id grammar of M2. A grammar-valid id with no local backlog item passes through: the route composes `/orchestrate <ID>`, writes no store row, and the session fetches the tracker item itself, so chiefd gains no Linear dependency. A local item whose frontmatter carries `linear_id: <ID>` equal to the requested id resolves to that item, keeping the `kind: epic` switch. Amended explicitly per M9, not silently widened; SPEC-046 M8 is the source of the new behavior. |
| 2026-11-25 | SPEC-045 created (CDT-672): web UI v2 — the existing-ticket route (kind `ticket`), the stop/resume/retry operator actions, the run detail reads (premise, host, events, bounded output tail), and the design pass. The CDT-650 AC1 and CDT-652 records are amended explicitly by the ticket. |
| 2026-11-25 | M7 omp transcript layout corrected to the landed probe: `~/.omp/agent/sessions/<cwd-slug>/<ISO-ts>_<session-id>.jsonl` — the session id is the filename suffix, so the glob is `*_<session-id>.jsonl`, `.jsonl`-only (a sibling directory shares the stem). Record P-OMP-C-A, session `01a1ddda-7a27-760e-bd6c-a123b85f0b5e`. |
