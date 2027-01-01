# SPEC-054: Chief Run Suspend and Resume — Unload the Runner, Free the Slot, Continue the Same Session

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-15

**Covers**: `control-plane/journal/` (event.go, state.go, replay.go, schema.sql, migrate.go); `control-plane/run/` (machine.go — the suspend intent effect and the suspended state's transitions); `control-plane/agent/agent.go` (suspend delivery at the step boundary, the resume's continue prompt); `control-plane/shim/`; `control-plane/chief/` (api.go, actions.go, errors.go, board.go, detail.go, slotsweep.go, tests); `control-plane/queue/` (the resume's slot wait); `control-plane/lifecycle/` (graph vertex); `control-plane/cmd/chiefd/web/` (Suspend/Resume actions, the suspended state); `docs/adr/0001-journal-engine.md` (closed event-set amendment); `docs/internal/control-plane/host-capability-matrix.md` (blocker-observability limitation note)

---

## Overview

A stop ends the run for good: the recovery path is `retry`, a new run with a
new session, and the run loses its host-session context. The 2026-12-14
upgrade incident made the cost concrete: the S39 upgrade re-spawned the
CDT-830 runner over `session/load` (the CDT-760 route), Grok marked the
in-flight IC4 subagent `cancelled` ("interrupted by process restart") and
cancelled the parent's wait for it — and the run then idled for about 10
hours with chiefd reporting `running / implement` while `run_progress` rows
kept arriving (driver evidence S41, 2026-12-15). Only the Chief UI's
no-progress flag read the truth. A fresh attempt (CDT-832) later restarted
the work with no session continuity.

This spec adds the missing operator verb pair:

- **Suspend** — `POST /v1/runs/{id}/suspend`. The runner ends at the next
  step boundary, the runner and its shim exit, and the slot is released.
  The run enters a new `suspended` state that survives a chiefd restart and
  a host reboot, because it replays from the journal. The worktree, the
  host session directory (`~/.grok/sessions/` and its per-host
  equivalents), the autopilot cards, and the journal row set stay
  untouched.
- **Resume** — `POST /v1/runs/{id}/resume` on a suspended run. It is the
  same attempt, not a retry: the run id, the attempt number, and the
  session id do not change. The new runner loads the recorded session id
  over ACP `session/load` (the CDT-760 route, reused — no second spawn
  path), and chiefd sends the parent one continue prompt that names every
  subagent and background shell the unload ended, so the resumed session
  cannot idle the way CDT-830 did.

Suspend answers the operator need "free the memory and the slot now,
continue the same session tonight or after a reboot". Pause (CDT-833, still
in Backlog) answers "hold the runner in memory". The two share no state:
suspend unloads, pause does not.

## Boundaries

- **ADR 0001 (journal engine)** owns the closed event set. This spec
  amends it explicitly, in the CDT-672 amendment style (M9), not by silent
  widening: one new kind, `run_suspended`; and `run_resumed` admits
  `suspended` as a source state with a no-budget marker in its payload.
  No card column, no card field, no second event taxonomy. The schema
  CHECK list and the store version (`migrate.go`) move with the kind.
- **control-plane/run** owns the state machine and the named halt states.
  This spec adds one state, `suspended`, and no halt reason: AC6's load
  failure reuses `halted:handshake_failed` (CDT-679), whose detail names
  `session/load` since CDT-807. `RetryBudgets` gains no row — suspend
  spends no budget and resume from `suspended` spends none.
- **The CDT-760 resume route is reused, not reinvented.** The resume goes
  through the chief's one resume seam (`startSupervisedResume` over
  `Adapter.Resume`), the host from the run's start record, the session id
  from the journal's `agent.session` rows. The CDT-760 matrix gate
  (`hostadapter.ResumeRoute`) still refuses hosts with no load verdict.
- **CDT-833 (pause) is out of scope.** No `paused` state is added here.
  The suspend verb accepts a `paused` source state when CDT-833 lands;
  this spec pre-authorizes that source state and changes nothing else.
- **The Chief UI's reads stay journal-derived** (SPEC-045 AC9): the
  Suspend/Resume buttons and the suspended state ride the one interface.

## Design decisions

- **D1 — Suspended is a state, not a halt.** Halts are retry-budget states
  with a failure reading; suspend is a deliberate park with no failure and
  no budget. `suspended` appears on the board and in the lifecycle graph
  as its own state; it does not appear in `/v1/halts`.
- **D2 — Suspend rides the steer machinery.** The verb journals a
  side-effect intent (`agent.suspend`) inside one fencing-token-checked
  transaction, the supervisor delivers the frame at the step boundary the
  way it delivers a correction, the runner exits cleanly — no
  `run_halted` row — and the supervisor folds the outcome row, the
  `run_suspended` row, and the slot release in one transaction (the
  CDT-838 shape, so a suspended run can never hold a slot).
- **D3 — Resume keeps the attempt.** `run_resumed` from `suspended`
  carries a no-budget marker: the replay admits the edge, spends no retry
  budget, and moves `AttemptTS` to the resume row (the existing
  CDT-719/CDT-731 rule). Suspended time therefore never counts against
  the wallclock cap, and the attempt number — the run id's `-rN` — never
  changes.
- **D4 — Blocker detection at the runner boundary.** The runner knows what
  its session is carrying: a subagent it started without the matching
  stop, a background shell it spawned. Suspend asks the runner at the
  boundary; the refusal names every blocker it observes. A host whose
  boundary state exposes neither a subagent reading nor a background-shell
  reading gets a vacuous check — the S41 evidence (a subagent does not
  survive `session/load`) is the bound of what the check can promise, and
  the matrix records the per-host limitation instead of a probe promise.
- **D5 — The other verbs keep their shape.** Stop is valid from
  `suspended` (an operator may abandon a parked run; the halt folds from
  the suspended state without a session). Retry refuses from `suspended`
  with `ErrNotRetryable` — the verb keeps its `failed`-and-named-halt
  domain unchanged, and a parked run has neither the terminal state nor the
  halt a retry allocates the next attempt from. The way forward from a park
  is Stop → `halted:operator_halt` → Retry, or Resume. Resume from a named
  halt keeps its existing budget semantics unchanged.
- **D6 — A restart leaves a suspended run parked.** Replay derives
  `suspended` from the journal; the startup takeover
  (SPEC-044) treats it as parked and spawns nothing for it, and the
  reconciler repairs nothing on it. Only an explicit resume moves it.

## MUST

- **M1 — Suspend is a state, not a halt (D1, AC1).**
  `POST /v1/runs/{id}/suspend` on a `running` run journals the
  `agent.suspend` intent, ends the runner at the step boundary a correction
  rides, and lands `run_suspended` with the run's slot release in one
  `BEGIN IMMEDIATE` transaction. It writes no `run_halted` row, spends no
  retry budget, and appears in no halt surface. Every other source state
  refuses with a named, typed reason.
- **M2 — The closed event set carries the kind (ADR 0001, AC1).** The events
  `CHECK` list, `journal.AllKinds`, and `journal_meta('schema_version')` move
  together — `2` → `3` — and `control-plane/journal/migrate.go` rebuilds an
  older store's events table at open. `run_resumed` admits `suspended` only
  with its `no_budget` marker. No card column, no card field, no second event
  taxonomy.
- **M3 — Resume keeps the attempt and the session (D3, AC2).** The resume
  rides the one CDT-760 seam (`hostadapter.Adapter.Resume` under
  `startSupervisedResume`), loads the id the journal's `agent.session` rows
  record over ACP `session/load`, spends no budget, and writes no
  `run_claimed` row. `hostadapter.ResumeRoute` still refuses a host with no
  load verdict, and chiefd opens no fresh session of its own.
- **M4 — A parked run is free and stays parked (D6, AC3, AC5).** The park's
  fold persists the park and frees the run's slot and lease in one
  transaction, so the run holds no slot, the wallclock and iteration caps do
  not advance (the attempt boundary moves to the resume row), the startup
  takeover spawns nothing for it, and the reconciler repairs nothing on it.
  The run files go in the runner leg that follows the fold
  (`agent.unloadParkedRunner` → `removeRunFiles`), once the runner and its
  shim are gone. Only an operator resume moves the run, across a restart as
  across a live process.
- **M5 — The boundary report names what the session loses (D4, AC4).** The
  park asks the runner for its subagents and background shells over the shim
  (`shim.OpBlockers`). A reading that names items refuses with each item's own
  name; `?force=true` parks anyway and records the lost items on the
  `run_suspended` row. A host whose boundary exposes no reading gets the
  vacuous check, and `docs/internal/control-plane/host-capability-matrix.md`
  records the per-host limitation.
- **M6 — A failed load halts, never restarts (AC6).** A refused
  `session/load` lands `halted:handshake_failed` with the detail that names
  `session/load` (the CDT-807 reason). No new halt reason exists.
- **M7 — The resume's continue prompt closes the S41 idle shape (AC8).** On
  every resume that carries its session over `session/load` off an unload —
  the park's, the takeover's, and the operator halt's where the route loads —
  chiefd sends the parent one prompt naming every ended subagent and
  background shell and telling it to continue. A resume route that opens a
  fresh session carries no prompt: the upgrade fallback starts a new session,
  which has nothing to continue, and the gate is `spawn.loadsSession()`.
  Every continue prompt also names the run id, the ticket id, and the
  journaled premise command (`### CDT-912` AC1), and a resume of a run halted
  `premise_undelivered` re-sends that premise as the first prompt instead
  (`### CDT-912` AC2).
- **M8 — The other verbs keep their shape (D5, AC7).** Stop is valid from
  `suspended`, where the named operator halt is the state's one close; Retry
  refuses from `suspended` with `ErrNotRetryable`, keeping its
  `failed`-and-named-halt domain — the way forward from a park is Stop →
  `halted:operator_halt` → Retry, or Resume; resume from a named halt keeps
  its budget semantics unchanged. Stop is valid from every non-terminal state
  and at most one live attempt per ticket is resumed (`SPEC-068 ### CDT-920`
  AC2/AC3/AC6; CDT-920). The Chief UI gates the verbs on state,
  renders `suspended` with its own mark, label, and one status colour, and
  shows a refusal as a distinct UI-visible error. `SPEC-068 ### CDT-921` AC2
  amends the replay assumption for this verb: Suspend and Stop on a
  replay-failing run append their raw state row and close the slot without a
  successful full replay.
- **M9 — One spawn path, one interface (AC2, AC7).** The park and the resume
  reach the runner through the agent's supervision and its shim, never a
  second loop; every UI read of the park stays journal-derived over
  `chief.Handler`.

## Acceptance criteria

### CDT-834

- **AC1.** Suspend a running run at the step boundary.
    `POST /v1/runs/{id}/suspend` on a `running` run journals the suspend
    intent, the runner receives it at the next step boundary (the same
    boundary a correction rides), exits cleanly with its shim, and the
    supervisor journals `run_suspended` and releases the run's slot in
    one transaction. The run state then reads `suspended` on
    `GET /v1/runs/{id}` and the board. Suspend from `claimed`,
    `halted:<reason>`, `completed`, `failed`, or an already-`suspended`
    run refuses with a named, distinct reason. (The `paused` source state
    is pre-authorized for CDT-833 and refuses today with the same named
    reason, because CDT-833 has not landed.) Proof:
    `TestSuspendEndsTheRunnerAtTheBoundaryAndFreesTheSlot`,
    `TestSuspendRefusalsAreNamedAndTyped` (`control-plane/chief/`).  
  Verify: bash control-plane/test.sh
- **AC2.** Resume continues the same attempt and the same session.
    `POST /v1/runs/{id}/resume` on a `suspended` run spawns one runner
    through the CDT-760 resume seam that loads the journal's recorded
    session id with ACP `session/load`. The run id, the attempt number,
    and the session id do not change, no retry budget is spent, and no
    new `run_claimed` row is written. The resumed session carries the
    full prior conversation (the load replays the host's own session
    record — probe P-GK-ACP-4 is the recorded wire shape). Proof:
    `TestResumeFromSuspendedLoadsTheSameSession`,
    `TestResumeFromSuspendedSpendsNoBudget` (`control-plane/chief/`).  
  Verify: bash control-plane/test.sh
- **AC3.** A suspended run survives a restart and a reboot. The state
    replays from the journal, so a chiefd restart between suspend and
    resume leaves the run `suspended`, the startup takeover spawns
    nothing for it (D6), and a resume after the restart loads the same
    session id. The test restarts the test unit between suspend and
    resume. Proof: `TestSuspendedRunSurvivesRestartAndResumes`
    (`control-plane/cmd/chiefd/`, the shim-ride-restart shape of
    `shim_ride_restart_test.go`).  
  Verify: bash control-plane/test.sh
- **AC4.** Suspend names what the session would lose. When the runner
    observes, at the boundary, a running subagent or a running background
    shell that `session/load` cannot restore (S41: it cannot), suspend
    refuses with one named reason that lists every blocker — each
    subagent and each background shell by its own name. `?force=true`
    suspends anyway and records the lost items in the `run_suspended`
    row's payload. A host whose boundary exposes no such reading gets a
    vacuous check, and the host-capability matrix records that
    limitation (D4). Proof: `TestSuspendNamesTheSessionBlockers`
    (`control-plane/chief/` — the refusal naming every blocker, and
    `force=true` recording the lost items on the `run_suspended` row),
    `TestSuspendBlockersReadsTheRunnersBoundary` and
    `TestSuspendBlockersIsVacuousWithoutAReading`
    (`control-plane/agent/`, the boundary report itself).  
  Verify: bash control-plane/test.sh
- **AC5.** A suspended run is free. It holds no slot and appears in no
    slot ledger; the wallclock cap and the iteration cap do not advance
    while it is suspended — the attempt boundary moves to the resume row
    (D3), so suspended time never counts. A resume that waits for a free
    slot journals the queue's `slot.wait` intent and shows in
    `/v1/queue` while it waits, then grants and starts when a slot frees.
    Proof: `TestSuspendedRunHoldsNoSlotAndCountsNoWallclock`
    (`control-plane/chief/`),
    `TestResumeFromSuspendedAsksForASlotAndWaits`
    (`control-plane/queue/`).  
  Verify: bash control-plane/test.sh
- **AC6.** A failed load halts, never restarts. If `session/load` fails
    on a resume from `suspended`, the run goes to
    `halted:handshake_failed` with a halt detail that names
    `session/load` (the CDT-760 AC3 shape, CDT-807's detail). chiefd
    never opens a fresh session on its own: the only ways forward are
    another operator resume of the same session or an operator retry.
    Proof: `TestResumeFromSuspendedLoadFailureHaltsWithoutAFreshSession`
    (`control-plane/chief/`).  
  Verify: bash control-plane/test.sh
- **AC7.** The Chief UI carries the actions and the state. A `running`
    (and later, paused) row shows a Suspend action; a `suspended` row
    shows a Resume action and keeps Stop; the suspended state renders
    with its own icon and label, one status color per state (the
    SPEC-045 design pass). Action buttons gate on state, and a refusal
    renders as a distinct, UI-visible error (the SPEC-045 AC7 pattern).
    Proof: `TestSuspendAndResumeButtonsGateOnState`,
    `TestTheSuspendedStateRendersWithIconAndLabel`
    (`control-plane/cmd/chiefd/`).  
  Verify: bash control-plane/test.sh
- **AC8.** The resume's continue prompt. After every resume
    through `session/load` that follows an unload — a suspend resume,
    a takeover resume, an upgrade fallback — chiefd sends the parent one
    prompt that names every subagent and background shell the unload
    ended and tells the parent to continue, so the CDT-830 S41 idle
    shape (a loaded session with no turn for ~10 hours) cannot recur.
    The test ends a runner while a subagent runs and checks the resumed
    parent receives that turn. Proof:
    `TestResumePromptsTheParentWithTheEndedSubagents`
    (`control-plane/agent/`).  
  Verify: bash control-plane/test.sh
- **AC9.** [process] Post-deploy driver verification. After release, the
    driver suspends a live run, waits 30 minutes, and resumes it; the
    session id and the attempt number are the same on both sides of the
    wait. The driver records the evidence on the ticket.

### CDT-912

- **AC1.** The continue prompt names the run, the ticket, and the premise.
  Every continue prompt chiefd sends after a `session/load` resume — operator
  Resume of a halted or suspended run and the takeover resume — opens by
  naming the run id, the ticket id when the run claims one, and the exact
  journaled premise command (`agent.premise`, e.g.
  `/orchestrate CDT-911 --tier=light …`) when the journal records one, while
  keeping the unload frame and the ended subagent/background-shell list (AC8). A run with no
  ticket names the run id and premise and invents no ticket id; a run whose
  journal records no premise names the run id and ticket without an empty
  premise phrase. Proof: the prompt-text tests over both chief resume paths
  (`TestTheResumeOfAHaltedRunCarriesTheContinuePrompt`,
  `TestTheTakeoverResumeCarriesTheContinuePrompt`, `control-plane/chief/`)
  extended to assert the run id, ticket id, and premise command on the prompt
  text, plus a ticketless and a no-premise case.  
  Verify: bash control-plane/test.sh
- **AC2.** Resuming a run halted `premise_undelivered` re-sends the premise as
  the first prompt. On `POST /v1/runs/{id}/resume` of a run halted
  `premise_undelivered` that journals a session id and a premise, chiefd
  sends the exact journaled premise (operator text included) as the loaded
  session's first turn and sends no continue prompt; the resumed attempt
  journals a new `agent.premise` pair that closes `delivered: true` on the
  host's turn-begin witness, and the run continues on its own ticket. In the
  fake-host test the fake host records every prompt it receives as the
  session history: after the resume the history holds the premise as the
  first prompt of the resumed session and holds no continue prompt. Proof: a
  new `control-plane/chief/cdt912_resume_test.go` (the resume request carries
  `Premise` equal to the journaled text and an empty `ContinuePrompt`) and a
  new `control-plane/agent/cdt912_premise_resume_test.go` on the pinned
  P-GK-PREMISE fake Grok ACP host (the frame the child reads is the premise,
  one `agent.premise` pair closes on the witness, no `agent.continue` pair
  lands).  
  Verify: bash control-plane/test.sh
- **AC3.** Scope boundary and unchanged shipped surfaces: the diff changes only
  the continue prompt text and the resume path for `premise_undelivered`
  (plus tests and spec); CDT-909's premise wait (`DefaultPremiseTurnBeginWait`,
  `premiseTurnBeginWait`, `premise_turn_begin_wait_s`) and the start and retry
  paths are unchanged; the durable claim premise and fresh handshake retry are
  cross-pointed to `SPEC-067 ### CDT-918` (CDT-918); a resume of a run whose
  premise was delivered still
  sends the continue prompt and not the premise; a `premise_undelivered` run
  with no journaled session still refuses with `ErrNoJournaledSession` as
  shipped; no new event kind, no new halt reason, no UI route or page change,
  no render produced, and no PNG read. At most one live attempt per ticket,
  the upgrade resume's live-attempt selection, and the slot-wait suspend
  reading are `SPEC-068 ### CDT-920` AC2/AC3 (CDT-920).
  `SPEC-077 ### CDT-965` AC3 additionally refuses a superseded suspended run
  with `ErrSupersededAttempt` (409), naming the newer attempt; the premise and
  session rules above remain unchanged. CDT-972 amendment: a halted parked
  resume/takeover reuses its adopted live runner or stops it before a replacement
  spawn, with the operator/correction resume flags carried through adoption and
  no prompt or UI surface change.
  Verify: bash control-plane/test.sh
- **AC4.** Spec and docs truth: `SPEC-054` M7 names the run id, ticket id, and
  premise naming on every continue prompt and the premise re-send on a
  `premise_undelivered` resume, `### CDT-912` carries these ACs, and
  `bash skills/docs-drift/test.sh` passes.  
  Verify: bash skills/docs-drift/test.sh
- **AC5.** [process] Post-deploy driver verification: after release, the driver
  resumes on the live chiefd a run halted `premise_undelivered` via
  `POST /v1/runs/{id}/resume` and verifies the loaded session received its own
  ticket's premise and works its own ticket (the session history holds the
  premise; no other ticket was acted on), attaching the run id, ticket id,
  premise text, and reading to Linear CDT-912.
- **AC6.** [process] Release fold: released as one patch with `/release` and a
  subject ending `(CDT-912)`; no run journal, `.db` file, render, or file whose
  name is shell or SQL text is committed; no `/epic` or Linear project, ticket,
  or build child is created; a gate autopilot passes stays `decided_by: auto`,
  a card recording a driver correction uses actor `claude-opus-driver` and
  `decided_by: operator`, and no card uses `decided_by: user`.

## Test

- `control-plane/journal/replay_test.go` — the replay half of M1/M2: the park
  folds from `run_suspended` alone, the resumed edge admits `suspended` only
  with the `no_budget` marker and spends nothing, and the parked run takes
  only the operator close (AC1, AC2, AC5).
- `control-plane/journal/migrate_test.go` — the store bump: a version-2 store
  gains the `run_suspended` CHECK at open and restamps `schema_version` 3
  (M2).
- `control-plane/run/run_test.go` — the machine: `SuspendClose` folds the
  intent outcome, the state row, and the slot release in one transaction,
  refuses outside `running`, and `ResumeSuspended` spends no budget and writes
  no claim row (AC1, AC2, AC5).
- `control-plane/chief/suspend_test.go` — the verb: the boundary park and the
  freed slot, the named typed refusals, and the blocker refusal that names
  every item beside the `force=true` park that records them (AC1, AC4).
- `control-plane/chief/resume_suspended_test.go` — the resume over the one
  CDT-760 seam: the same session loaded, no budget spent, no row without a
  journaled session, and the load failure that halts without opening a fresh
  session (AC2, AC6).
- `control-plane/chief/slotsweep_test.go` — a parked run counts no slot on its
  host, counts no wallclock, and the sweep releases a slot a park left behind
  (AC5).
- `control-plane/agent/suspend_test.go` — the runner side: the boundary
  unload with its shim and no halt row, the boundary report and its vacuous
  answer, the park's resume as the run's next spawn, the continue prompt that
  names the ended items, and Stop on a parked run (AC1, AC2, AC4, AC7, AC8).
- `control-plane/shim/shim_test.go` — `OpBlockers` on the socket: the reported
  items, and `observed: false` with no reader (AC4, M5).
- `control-plane/queue/resume_test.go` — the resumed run as a fresh requester:
  the park frees the slot, the cap refuses the grant, and the wait is the
  journaled `slot.wait` row the queue surface carries (AC5).
- `control-plane/cmd/chiefd/suspend_restart_test.go` — AC3's process proof: a
  real shim and a real chiefd, the park over the API, the SIGTERM restart, the
  watched window in which the restarted unit spawns nothing for the park, and
  the resume whose child's own frame log names `session/load` with the
  recorded id and the `session/prompt` that follows (AC2, AC3, AC8).
- `control-plane/cmd/chiefd/web_test.go` — the served-page pins: the verb gate
  table, the button order that keeps Stop last on every surface, and the
  suspended state's mark, label, and single colour (AC7).
- `control-plane/chief/cdt912_resume_test.go` — the resume's premise readings: the
  `premise_undelivered` resume carries the exact journaled premise and no continue
  prompt (past the no-turn record and past the bare `delivered: false` the bounded
  session-id settle leaves), the no-premise fallback, the no-session refusal, and
  the prompt's run/ticket/premise lead on the halted, parked, ticketless, and
  no-premise run (CDT-912 AC1, AC2, AC3).
- `control-plane/agent/cdt912_premise_resume_test.go` — the resumed attempt on the
  pinned probe P-GK-PREMISE host: its `agent.premise` pair closes `delivered: true`
  on the turn-begin witness, the resumed session's own history holds the premise as
  its one prompt, and no `agent.continue` pair lands (CDT-912 AC2).
- `control-plane/hostadapter/hostadapter_test.go`
  `TestTheResumeCarriesThePremiseOrThePromptNeverBoth` — the seam: the premise
  reaches `agent.StartRequest` with no prompt on the `session/load` route, the
  prompt reaches it with no premise, and a headless route that loads no session
  carries neither (CDT-912 AC1, AC2; AC8's gate).

## Validation

- **AC1, AC2, AC4, AC5, AC6, AC7, AC8 — the Go lane.**
  `bash control-plane/test.sh` exits 0 on `feat/CDT-834` (2026-12-15): 14 `ok`
  package lines, no `FAIL` line — `control-plane/agent 165s`,
  `control-plane/shim 277s`, `control-plane/killtest 81s`,
  `control-plane/cmd/chiefd 53s`. The named proofs above pass in the same run.
- **The named proofs, run alone.** `go test` over `journal`, `run`, `chief`,
  `agent`, `shim`, `queue`, and `cmd/chiefd` with the AC `Proof:` names
  (2026-12-15): 30 `--- PASS`, 0 `--- FAIL`.
- **AC3 — the restart.** `TestSuspendedRunSurvivesRestartAndResumes` passes in
  12.5 s (2026-12-15): the park's row lands, the runner and its shim end at
  the boundary, the restarted chiefd reads the run back as `suspended` and
  spawns nothing for it in the watched window, and the resume loads
  `sess-park-1` on the run's one attempt.
- **AC4 is vacuous on every host today.** The shim seam is live and tested,
  and no host wires a per-host reader into it, so a real park reports
  `observed: false` and proceeds; the limitation is recorded in
  `docs/internal/control-plane/host-capability-matrix.md` § "Blocker
  observability at the runner boundary" (M5, D4). A per-host reader is
  follow-up work, outside this ticket.
- **AC9 — [process] open.** The post-deploy driver check (suspend a live run,
  wait 30 minutes, resume, compare the session id and the attempt number) runs
  after release and records its evidence on the ticket.
- **CDT-912 AC1, AC2, AC3 — the Go lane.** `bash control-plane/test.sh` exits 0
  on `feat/CDT-912` (2026-12-24): 17 `ok` package lines, no `FAIL` line. The
  `### CDT-912` proofs pass in the same run, including both undelivered-close
  shapes of the resume (the no-turn record and the bare `delivered: false` the
  bounded session-id settle leaves) and the adapter seam's premise/prompt pin.
- **CDT-912 AC4 — the docs gate.** `bash skills/docs-drift/test.sh` reports 155
  passed, 0 failed, `VERIFY exit=0` (2026-12-24), and `bash tools/spec-lint.sh`
  names no finding on this spec.
- **The spec gate.** `bash tools/spec-lint.sh` reports 0 findings on this
  branch after this section's amendment (2026-12-15), the state
  `skills/orchestrate/ticket-class-receipts-test.sh` AC9 compares.

## Alternatives considered

- **Model suspend as a named halt state (`halted:operator_suspend`).**
  Rejected. A halt carries a retry budget and a failure reading, appears
  in `/v1/halts`, and a resume from it spends budget — none of that fits a
  deliberate park. The separate `suspended` state keeps the halt
  vocabulary honest and keeps suspend off the halt ledger.
- **Suspend by killing the runner immediately (no boundary wait).**
  Rejected. A mid-turn kill is what the S41 incident did; the boundary
  wait is what makes the parked state clean and the blocker check (AC4)
  possible at all. `force=true` exists for the operator who wants the
  loss to be recorded instead of avoided.
- **Fresh session with a premise replay instead of `session/load`.**
  Rejected for suspend/resume — it is exactly the retry semantics this
  ticket exists to escape. The CDT-760 fallback (new session, first
  prompt resumes the workflow from on-disk state) stays where CDT-760 put
  it: a host with no load verdict is refused by the matrix gate.

## Version History

| Date | Change |
|------|--------|
| 2026-12-24 | CDT-912 implemented (Tech Lead round: F1–F3). Every continue prompt opens by naming the run id, the ticket id when the run claims one, and the exact journaled premise command (AC1); the resume of a run halted `premise_undelivered` carries that premise with no continue prompt, and the resumed attempt re-delivers past any `delivered: false` close — the no-turn record and the bare close the bounded session-id settle leaves alike (AC2); the adapter seam drops the continue prompt when the resume carries a premise, and a `premise_undelivered` run with no journaled session keeps refusing (AC3). `## Test` names the three proof files. No AC rule removed. |
| 2026-12-24 | CDT-912: scoped (light) — `### CDT-912` AC1–AC6 added: every continue prompt names the run id, the ticket id, and the journaled premise command; resuming a run halted `premise_undelivered` re-sends the full journaled premise as the first prompt instead of the continue prompt; AC3 scope boundary and unchanged premise wait (CDT-909); AC4 spec/docs truth; AC5 `[process]` post-deploy driver check; AC6 `[process]` patch release and commit hygiene. M7 amended with the pointer. No AC rule removed. |
| 2026-12-17 | CDT-834 TL review (doc-only, three wording fixes; no AC text, no code change). D5/M8: dropped the "Retry is valid from `suspended`" claim — the shipped verb refuses from `suspended` with `ErrNotRetryable` (`chief.Retry` keeps its `failed`-and-named-halt domain), and the way forward from a park is Stop → `halted:operator_halt` → Retry, or Resume. M4 (F2): the park's fold persists the park and frees the slot and lease; run-file removal is the runner leg after the fold (`agent.unloadParkedRunner` → `removeRunFiles`). M7 (F3): the continue prompt rides the `session/load` routes only — the park's, the takeover's, and the operator halt's where the route loads; the upgrade fallback's fresh-session route carries none, gated by `spawn.loadsSession()`. The UI gate and its `web_test` proofs already matched the text and are unchanged. |
| 2026-12-15 | CDT-834 QA bounce (qa_bounces=1): the spec carries the three required sections SPEC-008 asks `skills/spec-tooling/check-format.sh` for and this file never had — `## MUST` (M1–M9, the normative reading of D1–D6 and AC1–AC8), `## Test` (the landed proof files, package by package, with what each pins), and `## Validation` (the dated evidence per AC, the AC4 vacuous-check state, and the open AC9 driver check). Content is derived from what the spec already says; no AC text changed. `bash tools/spec-lint.sh` goes to 0 findings. |
| 2026-12-15 | CDT-834 implemented: the AC4 and AC5 `Proof:` lines name the tests as they landed — AC4 names `TestSuspendNamesTheSessionBlockers` (its body carries both the named refusal and the `force=true` record of the lost items) plus the boundary report's own proofs `TestSuspendBlockersReadsTheRunnersBoundary` and `TestSuspendBlockersIsVacuousWithoutAReading` (`control-plane/agent/`); AC5 names `TestResumeFromSuspendedAsksForASlotAndWaits` (`control-plane/queue/`). The spec is synced to the code; no test was renamed. |
| 2026-12-15 | DRAFT. Scoped light (CDT-834): suspend/resume verbs, the `suspended` state, the `run_suspended` kind, the continue prompt (AC8) from driver evidence S41, and the post-deploy driver check (AC9). |
