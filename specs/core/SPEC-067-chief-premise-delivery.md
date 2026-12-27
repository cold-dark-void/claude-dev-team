# SPEC-067: Chiefd Premise Delivery After Session Capture — Durable Route Premise, Named Halt, and Premise Recovery Ladder

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-25

**Covers**: `specs/core/SPEC-067-chief-premise-delivery.md` (new); `control-plane/agent/agent.go`, `control-plane/agent/prompt.go`, `control-plane/agent/adopt.go`, `control-plane/chief/actions.go`, `control-plane/chief/ladders.go`, `control-plane/chief/recovery.go`, `control-plane/chief/chief.go`, `control-plane/chief/detail.go`, `control-plane/journal/replay.go`, `control-plane/run/machine.go`; new tests `control-plane/agent/cdt918_premise_delivery_test.go`, `control-plane/chief/cdt918_premise_ladder_test.go`; `specs/core/SPEC-044-chiefd-startup-takeover.md` (`### CDT-860` AC1/AC9 cross-pointer), `specs/core/SPEC-054-chief-run-suspend-resume.md` (`### CDT-912` AC3 cross-pointer), `specs/TDD.md` (index row)

---

## Overview

A routed run captured its host session and then sat idle: `CDT-917` (first route)
halted `handshake_failed` before any premise intent ("no captured session id
within 30s: the host never answered the client handshake"); the CDT-860
handshake ladder refused its retry (`Chief.Resume` needs a journaled
`agent.session`, which did not exist) and asked the operator; the driver
retried as `CDT-917-r2`, which journaled `agent.start`, `agent.handshake`, and
`agent.session` 01a2af6c-8186-7141-bdff-9a66c3906c8e, reached
`mcp_init_completed`, and then journaled **no** `agent.premise` intent at all —
only heartbeats and `run_progress` — for ten minutes, with no halt. The driver
suspended and resumed it; `agent.continue` named the ticket and the run started
work.

Two defects produced the silent idle session:

1. `Chief.Retry` derives the new attempt's premise from the old run's newest
   `agent.premise` row (`resumeWork`). A run that halted before its premise
   row (a `handshake_failed` first attempt) leaves that empty, and
   `deliverPrompt`'s empty-text early return settles the premise silently: no
   `agent.premise` intent, no `premise_undelivered` halt, and the captured
   session is never spoken to. The composed route command (workflow, ticket,
   and route options such as `--tier`, `--council-tier`, `--autopilot`) is
   not journaled anywhere before the agent writes its premise row.
2. The CDT-860 handshake ladder only knows the session-bearing retry
   (`Chief.Resume`); a `handshake_failed` halt with no captured session id is
   refused (`ErrNoJournaledSession`) and handed to the operator, and the
   recovery ladders have no action for a run whose session is captured with
   no premise turn.

This spec makes the premise durable with the run, makes a captured session
always reach a premise intent or a named `premise_undelivered` halt, adds a
premise-undelivered recovery ladder that resends the premise once before
asking the operator, and lets the handshake ladder retry once by itself when
the first attempt's host process started but no session id was captured.

## Design decisions

- **Durable route premise.** The composed route command is journaled with the
  run on its claim record (`run_claimed` payload gains an optional `premise`
  field, written by the agent's claim from `StartRequest.Premise`; no new event
  kind, no schema bump, no change to the composed text). Retry, takeover
  re-adoption, and the recovery ladder read it as the fallback when no
  `agent.premise` row exists, so every spawn of a routed ticket run carries the
  exact same composed command.
- **Never a silent premise settle.** A run that claims a ticket and whose host
  names a first-turn frame renderer (`PremiseFrame`) but carries no premise
  text closes `agent.premise` `delivered: false` with a cause naming the
  missing premise and halts `premise_undelivered` within the premise bound. A
  start that names no first-turn renderer keeps CDT-665 AC6's ride-on (no row,
  no halt).
- **One bound, unchanged.** The premise turn-begin bound stays
  `DefaultPremiseTurnBeginWait` (120 s) with the `premise_turn_begin_wait_s`
  key from SPEC-065 ### CDT-909; the premise text and its composition
  (SPEC-046/SPEC-045) are unchanged.
- **Premise recovery ladder.** CDT-860's closed ladder set gains the
  `premise_undelivered` ladder (steps: one automatic premise resend, then the
  operator question; ceiling 2), acting on a `running` run past the bound in
  force whose session is captured with no premise turn and on a run halted
  `premise_undelivered`. A running run's resend rides the shipped
  correction/steer path addressed to the captured session; a halted run's
  resend rides the shipped `premise_undelivered` resume path carrying the
  premise (SPEC-054 ### CDT-912). No invented premise text: when no premise is
  journaled the ladder asks the operator naming the missing premise. One
  automatic resend per episode, idempotent across ticks and chiefd restarts,
  then one question (`needs_operator: true`) and stop.
- **First-attempt handshake retry.** On a `handshake_failed` halt for a
  ticket's first attempt (plain ticket slug) whose journal carries a started
  host process (`agent.start` outcome with a `pid`) but no `agent.session`
  row, the per-boot handshake ladder retries once by itself through a fresh
  attempt (the retry verb's start path, carrying the durable route premise)
  instead of the session-requiring resume. The per-boot allowance of 1 stands;
  a second failure on the retry attempt, a run with no started host process,
  and an allowance already spent raise one operator question naming retry as
  the action. A session-bearing `handshake_failed` halt keeps the shipped
  resume retry.

## MUST

- After `agent.session` is captured, a run either journals an `agent.premise`
  intent carrying the exact work premise no later than the premise turn-begin
  bound, or closes the premise and lands `halted:premise_undelivered` with a
  cause naming why.
- The composed route premise MUST be durable on the run's claim record before
  any premise frame is attempted; retry, takeover re-adoption, and the ladder
  MUST carry that exact text. No start or retry of a ticket route passes an
  empty premise to the adapter while the route composed one.
- A ticket-claiming run whose host names a first-turn frame renderer and whose
  start carries no premise text MUST NOT settle silently: it closes
  `agent.premise` `delivered: false` with the missing-premise cause and halts
  `premise_undelivered` within the bound.
- The `premise_undelivered` recovery ladder MUST resend the premise once by
  itself, then ask the operator once; it MUST NOT resend a second time without
  durable progress newer than the step's stamp, MUST NOT invent premise text,
  and MUST NOT act on a run whose premise closed `delivered: true`, a run with
  no captured session id, a halted run of another reason, or a suspended,
  parked, or terminal run.
- A `handshake_failed` halt on a first attempt with no session id and a
  started host process MUST get one automatic fresh retry per boot carrying
  the route premise, and the operator question MUST name retry as the action
  whenever the automatic retry is unavailable or spent.
- No new event kind, no new halt reason, no schema bump, no new retry budget;
  CDT-909's premise turn-begin window and key, the premise text, the other
  CDT-860 ladders, and the Chief UI stay unchanged.

## Acceptance criteria

### CDT-918

- **AC1.** A routed run never sits with a captured session and no premise
  record. Once the host's session id is captured (`agent.session`), chiefd
  journals an `agent.premise` intent carrying the run's exact work premise no
  later than the premise turn-begin bound (`DefaultPremiseTurnBeginWait` =
  120 s, `premise_turn_begin_wait_s`, SPEC-065 ### CDT-909 — unchanged), or
  closes the premise and lands `halted:premise_undelivered` with a cause
  naming why. The composed route premise is durable with the run before the
  premise frame is attempted: the run's `run_claimed` record carries an
  optional `premise` field (no new event kind, no schema bump), and retry,
  takeover re-adoption, and the recovery ladder read it as the fallback when
  no `agent.premise` row exists, so all of them carry the exact same composed
  command (workflow, ticket, and options such as `--tier`,
  `--council-tier`, `--autopilot`). A run that claims a ticket and whose host
  names a first-turn frame renderer (`PremiseFrame`) but carries no premise
  text does not settle silently: it closes `agent.premise` `delivered: false`
  with a cause naming the missing premise and lands `halted:premise_undelivered`
  within the bound, while a start that names no first-turn renderer keeps
  CDT-665 AC6's ride-on (no premise row, no halt). Proof on a fake Grok ACP
  host that reaches `mcp_init_completed` and waits (injected clock): (a) after
  session capture the `agent.premise` intent with the exact composed premise
  lands within the bound and the fake host receives it as a prompt; (b) a host
  that never begins a turn lands `halted:premise_undelivered` at the bound
  with the cause naming the bound; (c) retrying a first attempt halted
  `handshake_failed` with no `agent.session` row starts the new attempt with
  the same composed premise and delivers it; (d) a ticket run with a
  first-turn frame renderer and no premise text closes `delivered: false` and
  halts `premise_undelivered` naming the missing premise.
  Verify: bash control-plane/test.sh
- **AC2.** The recovery ladder resends an undelivered premise once by itself
  before asking the operator. On the watch cadence, a `premise_undelivered`
  ladder (added to CDT-860's closed ladder set with a named ceiling and named
  bounds; `repair` step rows, `repair` kind, no new event kind, no new halt
  reason, no new retry budget) acts on two readings: (a) a `running` run past
  the premise turn-begin bound in force whose session id is captured and which
  has no premise turn (no closed `agent.premise` close `delivered: true` —
  witness or write-side — and no turn-begin witness after the capture), and
  (b) a run `halted:premise_undelivered`. In both cases it sends the exact
  journaled premise once by itself — through the shipped correction/steer path
  addressed to the captured session for a running run, and through the shipped
  `premise_undelivered` resume path carrying the premise for a halted run —
  journals one `repair` step row naming the ladder and step, idempotent per
  episode (run, attempt, captured session stamp) across ticks and chiefd
  restarts, and then raises one operator question (`repair` row, served
  `needs_operator: true`) and stops when the premise turn still has not begun
  after the bound or the resend is refused; no second automatic resend without
  durable progress newer than the step's stamp; never an invented premise text
  (no journaled premise asks the operator naming the missing premise). Negative
  arms: a run whose premise closed `delivered: true`, a run with no captured
  session id, a halted run of another reason, a suspended, parked, or terminal
  run, and a host that names no turn-begin witness keep the shipped behavior
  and receive no resend. Every premise-ladder action also skips a superseded
  run — a newer `-rN` of the same ticket exists or the run is terminal —
  journaling one `skipped` step row naming the newer run (`SPEC-068 ### CDT-920`
  AC1/AC3; CDT-920).
  Verify: bash control-plane/test.sh
- **AC3.** A `handshake_failed` halt on a ticket's first attempt with no
  session id is not left to the operator without a retry path. When the run
  journaled a started host process (`agent.start` outcome carries a `pid`) but
  never captured a session id, the CDT-860 per-boot handshake ladder retries
  the ticket once by itself through a fresh attempt (the retry verb's start
  path, the new attempt carrying the same composed premise as AC1), journaling
  one `repair` retry step row, instead of the session-requiring resume that
  refused with `ErrNoJournaledSession`. The per-boot allowance of 1 and a
  fresh boot's allowance stand; the automatic fresh retry applies to a first
  attempt only (the plain ticket slug), so a second failure on the retry
  attempt, a run with no started host process, or an allowance already spent
  lands one operator question (`needs_operator: true`, `repair` step row)
  whose text names retry as the action; a retry that starts a newer attempt
  which is running raises no question for the old halt. A `handshake_failed`
  halt whose journal carries an `agent.session` row keeps the shipped resume
  retry. Proof (hermetic chief tests: temp root, fake adapter, injected
  clock): a first attempt halted `handshake_failed` with a spawn pid and no
  session lands one retry step row and one new attempt started with the exact
  composed premise; a re-tick and a chiefd restart in the same boot write no
  second retry and no question while the new attempt is running; a
  non-first-attempt run, a spawn-without-pid run, and a spent allowance land
  the question naming retry; a session-bearing halt still resumes once.
  Verify: bash control-plane/test.sh
- **AC4.** Shipped surfaces stay compatible and unchanged outside this ticket's
  scope: no new event kind, no new halt reason, no schema bump, no new retry
  budget (`RetryBudgets` unchanged); CDT-909's `DefaultPremiseTurnBeginWait`
  (120 s), the `premise_turn_begin_wait_s` reader, `premiseTurnBeginWait()`,
  and the composed premise text are unchanged; CDT-884's witness and write-side
  closure, CDT-665's re-delivery rule, and CDT-860's other ladders
  (`idle_turn`, `lease_lost`, `model_outage`, `turn_error`) and every other
  halt keep their shipped paths; no UI route, page, render, or PNG read is
  added; the existing premise, handshake, takeover, suspend/resume, and
  recovery-ladder proofs pass unchanged or are extended only where this spec
  amends their pinned reading.
  Verify: bash control-plane/test.sh
- **AC5.** Spec and docs truth: `specs/core/SPEC-067-chief-premise-delivery.md`
  `### CDT-918` carries these ACs; `specs/TDD.md` registers SPEC-067 with a
  matching title and status; `specs/core/SPEC-044-chiefd-startup-takeover.md`
  `### CDT-860` AC1 names the `premise_undelivered` ladder among the closed
  ladder kinds and cross-points `SPEC-067 ### CDT-918` with the `### CDT-860`
  AC9 note pointing at it (no CDT-860 AC rule removed);
  `specs/core/SPEC-054-chief-run-suspend-resume.md` `### CDT-912` AC3's
  start-and-retry note points at `SPEC-067 ### CDT-918`; `bash
  skills/docs-drift/test.sh` passes.
  Verify: bash skills/docs-drift/test.sh
- **AC6.** [process] Post-deploy, the driver verifies on the installed chiefd
  through the release gate's live check that a routed run and a retry after a
  `handshake_failed` first attempt with no session id journal `agent.premise`
  with their composed premise after session capture and deliver it, and that a
  run with a captured session and no premise turn is recovered by the ladder's
  one automatic premise resend; the readings (run ids, premise text, step
  rows) are attached to Linear CDT-918.
- **AC7.** [process] Shipped as one patch release with `/release`:
  `control-plane/VERSION` bumps above baseline, the version triple
  (`CHANGELOG.md`, `.claude-plugin/plugin.json`, root `package.json`) matches,
  `bash control-plane/test.sh` is green before the release, and no run
  journal, `.db` file, or render is staged or committed; decision cards follow
  the operator answers (a card recording an answer the driver sent as a
  correction uses actor `claude-opus-driver`, `decided_by: operator`;
  autopilot's own gates stay `decided_by: auto`; never `decided_by: user`; the
  run writes neither an operator nor a `claude-opus-driver` card itself).

## Scope notes

- Filed AC map: filed AC1 → AC1; filed AC2 → AC2; filed AC3 → AC3. Added ACs
  close gaps the ticket implies: AC4 (shipped-surface compatibility, no new
  event kind/halt reason/schema/retry budget), AC5 (spec and docs truth),
  AC6–AC7 (`[process]` post-deploy driver check and patch-release rules).
- Root cause recorded (CDT-917 / CDT-917-r2, S157, 2026-12-25, chiefd 0.9.77):
  `Chief.Retry` reads the new attempt's premise from the old run's newest
  `agent.premise` row; the first attempt halted `handshake_failed` before that
  row existed, so the retry carried an empty premise, and `deliverPrompt`'s
  empty-text early return settled it silently (no `agent.premise` intent, no
  halt) — the ten-minute idle session at `mcp_init_completed`.
  `ScanHandshakes` retries via `Chief.Resume`, which refused with
  `ErrNoJournaledSession` because no `agent.session` row existed.
- Durable route premise home (resolved in this scope): the composed command
  rides the run's `run_claimed` payload as an optional `premise` field written
  by the agent's claim from `StartRequest.Premise` (no new event kind, no
  schema bump). The premise text and its composition rules are unchanged.
- Handshake retry (resolved in this scope): a fresh attempt once per boot,
  first attempt only, when the spawn outcome carries a `pid`; session-bearing
  halts keep the shipped resume retry; the question names retry when the
  automatic retry is unavailable or spent.
- Ladder mechanism (resolved in this scope): running-run resend rides the
  shipped correction/steer path addressed to the captured session; halted-run
  resend rides the shipped `premise_undelivered` resume path (SPEC-054 ###
  CDT-912); no invented premise text; one automatic resend per episode then
  one operator question.
- Out of scope: changing the premise text or its composition, CDT-909's
  premise turn-begin window and key, a new event kind or halt reason, new
  retry budgets, UI routes/pages, renders or PNG reads.

## Test

- `bash control-plane/test.sh` — new `control-plane/agent/cdt918_premise_delivery_test.go`
  on the pinned P-GK-PREMISE fake Grok ACP host with an injected clock (AC1:
  intent after session capture, no-turn halt at the bound, retry carrying the
  route premise, empty-premise guard) and new
  `control-plane/chief/cdt918_premise_ladder_test.go` (AC2 ladder resend,
  question, idempotency and negative arms; AC3 handshake fresh retry,
  first-attempt bound, question wording).
- `bash skills/docs-drift/test.sh` — AC5 spec, TDD index, and cross-pointer
  prose.

## Validation

- Scoping evidence (S157, 2026-12-25, chiefd 0.9.77 @80194bbd): CDT-917
  halted `handshake_failed` with "no captured session id within 30s: the host
  never answered the client handshake", ladder refused retry with "the run
  journals no host session id"; CDT-917-r2 journaled `agent.start`,
  `agent.handshake`, `agent.session` 01a2af6c-8186-7141-bdff-9a66c3906c8e,
  reached `mcp_init_completed` at 22:57:55Z, and journaled no `agent.premise`
  intent for ten minutes; driver suspended/resumed; `agent.continue` started
  work on CDT-917.
- Code audit (baseline `256fa511`): `Chief.Retry` (`control-plane/chief/actions.go`)
  reads the premise from `resumeWork` → newest `agent.premise` row;
  `deliverPrompt` (`control-plane/agent/prompt.go`) returns settled on an empty
  prompt text; `ScanHandshakes` (`control-plane/chief/ladders.go`) retries via
  `Chief.Resume`, which refuses with `ErrNoJournaledSession` when no
  `agent.session` row exists; `run_claimed` carries ticket, workflow, and model
  only (`control-plane/journal/replay.go`); the closed ladder set
  (`control-plane/chief/recovery.go`) has no premise ladder.
- Proof design: hermetic fake Grok ACP host over the pinned P-GK-PREMISE
  capture with an injected clock; chief ladder tests over a temp root and the
  fake adapter; no live model.

## Version History

| Date | Change |
|------|--------|
| 2026-12-25 | CDT-918: scoped (light) — new SPEC-067; filed AC1–AC3 confirmed and rewritten as AC1 (premise send after session capture, durable route premise, empty-premise halt), AC2 (premise recovery ladder: one resend then question), AC3 (`handshake_failed` first-attempt fresh retry or question naming retry); AC4–AC5 added (shipped surfaces unchanged, spec/docs truth); AC6–AC7 added (`[process]` post-deploy check and patch-release rules). |
