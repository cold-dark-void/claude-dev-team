# SPEC-079: Chiefd Idle-Session Correction Delivery, Replacement-Runner Exit Cause, Ghost-Slot Prevention, and Adopted-Runner Handover

**Status**: DRAFT
**Category**: core
**Created**: 2027-01-01

**Covers**: `specs/core/SPEC-079-chiefd-idle-session-correction-restart-exit-and-ghost-slot.md` (new); `control-plane/agent/agent.go`, `control-plane/agent/suspend.go`, `control-plane/agent/adopt.go`, `control-plane/agent/shim.go`, `control-plane/hostadapter/capture.go`, `control-plane/chief/chief.go`, `control-plane/chief/correction_restart.go`, `control-plane/chief/takeover.go`, `control-plane/chief/actions.go`, `control-plane/chief/recovery.go`; tests `control-plane/chief/cdt972_idle_session_test.go` new, `control-plane/chief/cdt972_restart_exit_test.go` new, `control-plane/agent/cdt972_idle_session_test.go` new, `control-plane/agent/cdt972_restart_exit_test.go` new; cross-pointers `specs/core/SPEC-058-chiefd-correction-delivery-idle-adopted-runs.md` (`### CDT-874`), `specs/core/SPEC-076-chiefd-undelivered-correction-delivery-restart-readiness-and-halted-resume.md` (`### CDT-967`), `specs/core/SPEC-054-chief-run-suspend-resume.md` (`### CDT-912`); `specs/TDD.md` index row

---

## Overview

On 2027-01-01 (chiefd 0.9.98 at `f2906b9f`, CDT-967's release) `CDT-959-r5` was
`halted:workflow_halt` waiting for driver review. Its Grok session was idle:
the last event was `turn_ended` at 06:16:59Z.

1. 06:20:55Z: the driver POSTed a correction. Journal: `run_resumed
   {operator_correction:true}`, slot granted, `agent.steer` intent with
   `session/prompt`.
2. 06:25:55Z: the `agent.steer` outcome closed `delivered:false`, "no delivery
   within 5m0s: the queued correction was never written to the session". The
   session's chat history never got the text, though the turn had ended.
3. 06:25:55Z: restart repair (`agent.suspend`, then `agent.start` attempt 2,
   pid 3573562, handshake delivered).
4. 06:25:58Z: "replacement runner exited at once", exit code 143 (SIGTERM).
   `run_suspended`.
5. 06:26:06Z: `run_resumed {no_budget:true}`, `agent.start` attempt 3. No
   outcome event for that start. The session loaded MCP at 06:26:56Z and got no
   prompt.
6. 06:31:17Z: `run_halted stalled` "correction not delivered after runner
   restart", then `run_resumed stalled` and a slot grant. No `agent.start` for
   more than three minutes: the run read `running` with slot `held` and no
   runner.
7. A second `POST /corrections` at 06:29Z answered
   `agent: run has no live runner process: CDT-959-r5 has no recorded runner
   pid yet`.

The old stint-1 runner (pid 3570290, started 2026-12-31 15:21Z, "adopted
attempt 1") was alive throughout.

Four defects compose: a queued correction to an idle `turn_ended` session is
never written (the idle boundary reading does not open on a turn that ended
before the queue stamp, and CDT-967's working-turn hold is read without a
working turn); the replacement runner is signalled by our own suspend/stop of
the old runner and its exit cause names only the code; a failed spawn leaves an
`agent.start` intent with no outcome; and the restart leaves the run `running`
with a held slot and no runner, with the adopted runner alive beside a new one.

## Design decisions

- **Idle at `turn_ended` opens the correction gate at once.** A session whose
  newest structured reading is `turn_ended` (no open tool call, no running
  subagent, no live turn) accepts a queued correction on the next supervision
  tick even when the turn ended before the correction's queue stamp. The
  idle/working reading comes from the session's own structured signals, the
  same source CDT-967's working-turn read uses. CDT-967's hold applies only
  while a turn is working; it never holds a correction to an idle session.
- **A replacement is never signalled by the old runner's stop.** The previous
  runner's unload completes before the replacement spawns, and the old
  supervision's stop/cleanup addresses only the runner it owned (its own
  pid/socket/pidfile), never the pidfile's current runner. When a replacement
  exits at once, the exit cause names the exit code and the signal source (our
  own stop/restart step), and the run never reads `running` without a runner.
- **Every `agent.start` intent gets an outcome.** Every spawn/resume/restart
  path closes the `agent.start` intent with an outcome (failed with its cause
  when the spawn leg cannot complete) within the handshake timeout; no pending
  `agent.start` intent outlives the bound.
- **No ghost slot.** A run never holds a slot in `running` with no runner: a
  resume that admits a slot and moves the run to `running` either spawns or
  adopts a live supervision, or rolls back to `suspended`/`halted` and releases
  the slot in the same fold. A slot grant for a run that has no live runner is
  released.
- **The adopted runner is ended or reused.** After a chiefd restart an adopted
  runner is either reused by the new supervision (same pid, no new spawn) or
  stopped before the replacement `agent.start` spawns; it is never left alive
  beside a new runner.
- **No model-specific strings.** Fix belongs in chiefd; the readings are
  structured host/session signals only, with no model-output parsing and no
  host- or model-specific string matching.

## MUST

- A correction queued to a halted or running run whose session is idle at
  `turn_ended` (newest structured event is a turn end, no open tool call, no
  running subagent, no live turn) MUST be written as a `session/prompt` on the
  next supervision tick and close `delivered:true` (`injected`) within 10 s of
  its queue stamp, with no restart (`agent.suspend`, `agent.start`, restart
  `repair` row, `run_suspended`, or `halted:stalled`) — even when the turn ended
  before the correction's queue stamp.
- The CDT-967 working-turn hold MUST apply only while the session shows a live
  turn (turn/tool/update/subagent signals); an idle session MUST NOT be held.
- A replacement runner MUST NOT be signalled by our own suspend, stop, or
  cleanup of the previous runner: the previous runner's unload MUST complete
  before the replacement spawns, and a supervision's stop/cleanup MUST address
  only the runner it owned (its own pid, socket, and run files), never the
  pidfile's current runner.
- A replacement runner that exits at once MUST land an exit cause naming the
  exit code and the signal source (our own stop/restart step for a SIGTERM
  exit), and the run MUST NOT read `running` without a live runner.
- Every `agent.start` intent MUST get an outcome within the handshake timeout
  (`startWait` seam); a spawn leg that cannot complete MUST close the intent
  failed with a cause naming the failure, leaving no pending start intent.
- A run MUST NOT hold a slot in `running` with no runner: every `running`
  reading is backed by a live runner process or an adopted supervision, and a
  resume that cannot spawn or adopt rolls back off `running` and releases the
  slot.
- After a chiefd restart an adopted runner MUST be reused (same pid, no new
  spawn) or ended before a replacement spawns; two live runners for one run MUST
  NOT exist at any instant.
- Every reading MUST be structured (session event/update logs, subagent meta
  status, shim idle report, exit code) with no model-output parsing and no
  model-specific strings.
- Proof MUST be hermetic: fake host, fake shim, temp journal/root, injected
  clock, ephemeral port; no live chiefd, live journal, or real model server is
  touched.
- No new event kind, halt reason, schema bump, retry-budget row,
  lifecycle-graph vertex, or Chief UI surface/route/page.

## Acceptance criteria

### CDT-972

- **AC1.** A correction to a halted run whose session is idle at `turn_ended` is
  written at once, with no restart. With a fake host holding a halted or parked
  run whose structured session reading is idle — the newest session event is
  `turn_ended` at or before the correction's queue stamp, no open tool call, no
  running subagent, no live turn — `POST /v1/runs/{id}/corrections`
  (`Chief.Correct`) writes the `session/prompt` frame to the live session and
  the `agent.steer` outcome closes `delivered:true` (`injected`) within 10 s of
  the queue stamp, with no `agent.suspend`, `agent.start`, restart `repair` row,
  `run_suspended`, or `halted:stalled` row for the correction. Positive arm: a
  correction to a session whose turn is working is still held until its
  `turn_ended`/boundary (CDT-967 AC1 retained); the hold applies only while a
  turn is working. Proof (hermetic chief/agent tests, fake host, temp journal,
  injected clock): the idle halted-run delivery, the working-turn hold arm, and
  the no-restart reading.  
  Verify: bash control-plane/test.sh
- **AC2.** A replacement runner that exits at once with SIGTERM (exit code 143)
  names the cause and leaves the run off `running` without a runner. With a fake
  host whose replacement runner exits at once with exit code 143 (SIGTERM)
  during a correction restart, the record that closes the exit (the exit
  `repair` observation, the `run_suspended` detail, or the exit halt detail)
  names the exit code (143) and the signal source — our own suspend/stop of the
  previous runner — and the run does not read `running` with a held slot and no
  live runner; the restart sequence never signals the replacement: the previous
  runner's unload completes before the replacement spawns, and a previous
  supervision's stop/cleanup addresses only the runner it owned (its own
  pid/socket/run files), never the pidfile's current runner. Proof (hermetic
  chief/agent tests, fake host, fake shim): the exit-143 fixture, the detail
  naming code and signal source, and the no-live-runner-in-`running` reading.  
  Verify: bash control-plane/test.sh
- **AC3.** Every `agent.start` intent gets an outcome within the handshake
  timeout. In every spawn/resume/restart path (start, resume, suspended resume,
  takeover resume, correction restart), when the runner process cannot start or
  the spawn leg fails after the intent row lands, the run journals an
  `agent.start` outcome (closed failed with a cause naming the failure) within
  the handshake timeout (existing test-overridable start-wait seam), leaving no
  pending `agent.start` intent; a crash window that left a pending start intent
  is closed with an outcome by the next pass. Proof (hermetic tests, a failing
  fake runner): the failing-start outcome for each path and the no-pending-start
  reading.  
  Verify: bash control-plane/test.sh
- **AC4.** No ghost slot: a run never holds a slot in `running` with no runner.
  Whenever the replayed state reads `running`, either a live runner
  process/adopted supervision for the run exists or the run is moved off
  `running` (`suspended` or a named halt) and its slot released in the same
  fold; no path leaves `running` with a `held` slot and no runner and no
  supervision; a `run_resumed` row (including the stalled auto-resume) with a
  slot grant never persists past the handshake timeout without a live runner.
  Proof (hermetic tests, fake host): a restart whose spawn fails, asserting run
  state, slot ledger, and live-runner reading agree after each watch tick.  
  Verify: bash control-plane/test.sh
- **AC5.** After a chiefd restart an adopted runner is ended or reused, never
  left alive beside a new one. With an adopted live runner (`adopted attempt N`,
  shim reattach) for a run, a restart or resume either reuses that same runner
  (same pid, no new `agent.start` spawn) or ends it (the adopted runner's
  process/shim is stopped) before the replacement `agent.start` spawns; at no
  point do two live runners exist for one run; the adopted supervision's
  release/cleanup never removes or signals the replacement runner's pidfile,
  socket, or steer file. A boot takeover of a parked halt sets `OperatorResume`;
  the real `adoptRun` path therefore journals `run_resumed` and moves that halt
  to `running` before reusing the runner. This resume is the specified
  boot-takeover behavior, including clearing the parked halt; correction
  adoption continues to carry `CorrectionResume`. The `<runID>.files.lock` and
  `<runID>.attempt.lock` files are synchronization records, not live-process
  records; `removeRunFiles` leaves them in place so an active flock is never
  unlinked. Proof (hermetic tests, fake shim and fake adoptable runner): the
  adopted-runner restart fixture, the real-adoptRun parked-halt resume, at most
  one live pid per run across the restart, and the stop-before-spawn ordering.
  Verify: bash control-plane/test.sh
- **AC6.** Structured readings and hermetic proof; no model-specific strings.
  The idle and working-turn readings come only from structured host/session
  signals (session event/update logs, subagent meta status, shim idle report,
  exit code) with no model-output parsing and no host- or model-specific string
  matching; the diff adds no model-specific strings (operator answer); all
  proofs use a fake host, fake shim, temp journal/root, injected clock, and
  ephemeral port, touching no live chiefd, journal, or real model server.  
  Verify: bash control-plane/test.sh
- **AC7.** [process] Post-deploy (driver verifies after release): a correction
  to a halted live run whose session is idle arrives in the session's chat
  history within 30 s, with no restart; the reading and run ids are attached to
  Linear CDT-972.
- **AC8.** [process] Ship as one patch with `/release`: `bash
  control-plane/test.sh`, `bash tools/spec-lint.sh`, and `bash
  skills/docs-drift/test.sh` pass; `control-plane/VERSION` bumps where the diff
  touches `control-plane/`; the plugin version triple (`CHANGELOG.md`,
  `.claude-plugin/plugin.json`, root `package.json`) matches; the release commit
  subject ends `(CDT-972)`; no run journal, `.db` file, render, or shell/SQL-named
  file is committed. Decision cards follow the operator answers (a card
  recording an answer the driver sent as a correction uses actor
  `claude-opus-driver`, `decided_by: operator`; a gate autopilot passes by
  itself stays `decided_by: auto`; never `decided_by: user`).
- **AC9.** Shipped surfaces stay compatible: no new event kind, halt reason,
  schema bump, retry-budget row, lifecycle-graph vertex, or Chief UI
  surface/route/page; the closed halt vocabulary and the existing `agent.steer`
  outcome shape are unchanged; the CDT-958 exact-text contract for the
  `halted:stalled` detail `correction not delivered after runner restart` stays
  unchanged where that halt lands (the exit cause rides the exit `repair`
  observation, the `run_suspended` detail, or the exit halt detail); existing
  idle-delivery, correction-restart, restart-exit, suspend/resume, takeover, and
  superseded-run tests pass unchanged or extend only at the seams this spec
  amends.  
  Verify: bash control-plane/test.sh
- **AC10.** Spec and docs truth: `specs/core/SPEC-079-chiefd-idle-session-correction-restart-exit-and-ghost-slot.md`
  `### CDT-972` carries these ACs; `specs/TDD.md` registers SPEC-079 with a
  matching title and status; cross-pointers state the amendment without removing
  a rule — `specs/core/SPEC-058-chiefd-correction-delivery-idle-adopted-runs.md`
  `### CDT-874` AC1/AC2 names the structured idle reading, and
  `specs/core/SPEC-076-chiefd-undelivered-correction-delivery-restart-readiness-and-halted-resume.md`
  `### CDT-967` AC1–AC3 names the working-turn-only hold and the exit cause
  naming the signal source; `bash tools/spec-lint.sh` and
  `bash skills/docs-drift/test.sh` pass.  
  Verify: bash skills/docs-drift/test.sh

## Scope notes

- Filed AC map: filed AC1 → AC1; filed AC2 → AC2; filed AC3 → AC3; filed AC4 →
  AC7. Added ACs close gaps the ticket implies: AC4 (no ghost slot in
  `running`), AC5 (adopted runner ended or reused, stop-before-spawn ordering),
  AC6 (structured hermetic proof, no model-specific strings), AC8 (`[process]`
  patch release with decision-card provenance), AC9 (shipped-surface
  compatibility), AC10 (spec, TDD index, and cross-pointer truth).
- **Q1 (AC2) — resolved:** "the halt detail names the cause" does not change the
  CDT-958 exact-text contract of the `halted:stalled` detail `correction not
  delivered after runner restart` (SPEC-076 `### CDT-963` AC6). The exit cause
  lands in the exit `repair` observation, the `run_suspended` detail, or the
  exit halt detail when that halt lands; there is no new halt reason.
- **Q2 (AC2) — resolved:** "who sent SIGTERM" is our own stop path — the
  suspend/stop of the previous runner in the restart (exit code 143, signal 15,
  the restart step that signalled it), not OS-actor attribution. The reading is
  structured (exit code, signal, step), with no host/model string matching.
- **Q3 (AC1/AC5) — resolved:** when a halted parked run's correction resumes it
  and the runner was adopted, the correction's resume must reach a live
  supervision (reused adopted runner) or spawn one; it must not move the state
  to `running` and grant a slot with no supervision to deliver it.
- **Q4 (AC3) — resolved:** a pending `agent.start` intent is closed with an
  outcome within the handshake timeout: failed with its cause when the spawn leg
  cannot complete, or completed when a recovery performs that pending spawn;
  the outcome shape is the existing `agent.start` outcome payload.
- **Defect sites (baseline `3ed34e6d`, v2.10.68; incident chiefd 0.9.98 at
  `f2906b9f`):**
  - `control-plane/agent/agent.go` `deliverSteers` / `steerBoundaryOpen` /
    `workingTurn`: the idle leg opens only when the capture's idle latch is
    true; a session whose `turn_ended` landed before the queue stamp and whose
    capture idle reading is false stays closed to the 5m queue bound. The
    working-turn hold (`if workingTurn() { open = false }`) must apply only to a
    live turn, and the idle reading must be the structured current-state
    reading (`turn_ended`, no open tool/subagent).
  - `control-plane/agent/agent.go` `spawn`: the `agent.start` intent is written
    before `runner.Start`; a `runner.Start` or pidfile failure returns without
    an outcome, leaving the pending intent and the admitted slot.
  - `control-plane/agent/suspend.go` `unloadParkedRunner` /
    `control-plane/agent/agent.go` `stopQuiet` and `removeRunFiles`: the old
    supervision's suspend unload acts on run files and a process handle that can
    now name the replacement; an adopted runner's stop/cleanup must address only
    the runner it owned.
  - `control-plane/chief/correction_restart.go` `cdt958ScanOne` /
    `cdt958RestartRunner` / `cdt967ScanExit` / `cdt967ExitCause` /
    `cdt967RunnerExit` / `cdt958FailRestart` / `cdt967HaltExit`: the restart
    sequence does not fence the old supervision's unload, continues to
    `cdt958RestartRunner` after an exit-at-once, and can leave `running` +
    `slot held` with no runner after `run_halted stalled` + auto-resume.
  - `control-plane/chief/takeover.go` `takeoverSet` / `takeoverSelect`: the
    selection excludes parked halted runs, so a halted parked run can hold a
    live adopted runner with no resident supervision; the resuming leg must
    adopt/reuse or stop it.
- **Out of scope:** `Chief.Retry` API, retry budgets, halt-reason vocabulary,
  event kinds, schema, lifecycle graph, Chief UI routes/pages/renders, model
  output parsing.
- **Live evidence (2027-01-01):** CDT-959-r5 journal timeline above; old
  stint-1 runner pid 3570290 alive throughout; second `POST /corrections` at
  06:29Z answered `agent: run has no live runner process: CDT-959-r5 has no
  recorded runner pid yet`.
- Code audit (baseline `3ed34e6d`): every defect site above was read in the
  worktree before this spec was written.

## Test

- `control-plane/chief/cdt972_idle_session_test.go` new — AC1: idle
  `turn_ended` session on a halted/parked run delivers the correction `injected`
  within 10 s with no restart; working-turn hold arm; no `agent.suspend`,
  `agent.start`, restart `repair`, `run_suspended`, or `halted:stalled` row.
- `control-plane/agent/cdt972_idle_session_test.go` new — AC1, AC6: the
  structured idle/working-turn readings; no model-output parsing; no
  model-specific strings.
- `control-plane/chief/cdt972_restart_exit_test.go` new — AC2, AC3, AC4, AC5:
  replacement exits 143 with the cause naming code and signal source and the run
  off `running` without a runner; every `agent.start` intent gets an outcome
  within the handshake timeout; no `running` + `held` slot with no runner; the
  adopted runner ended or reused before a replacement spawns, at most one live
  pid.
- `control-plane/agent/cdt972_restart_exit_test.go` new — AC2, AC3, AC4, AC5:
  the supervision stop/cleanup addresses only its own runner; `spawn` closes the
  `agent.start` intent failed on a `runner.Start`/pidfile failure; adopted
  runner stop-before-spawn; the real `adoptRun` parked-halt fixture proves the
  AC5 resume and per-run attempt-lock isolation.
- `bash control-plane/test.sh` — full control-plane suite, including the new
  CDT-972 proofs and the existing idle-delivery, correction-restart,
  restart-exit, suspend/resume, takeover, and superseded-run tests (AC9).
- `bash tools/spec-lint.sh` and `bash skills/docs-drift/test.sh` — AC10 spec,
  TDD index, and cross-pointer prose.

## Validation

- Scoping evidence (2027-01-01): CDT-959-r5 incident timeline as recorded in
  Linear CDT-972; baseline `3ed34e6d` (v2.10.68), incident chiefd 0.9.98 at
  `f2906b9f`.
- Code audit named the defect sites in Scope notes; every site was read in the
  worktree at `3ed34e6d` before this spec was written.
- Proof design: hermetic tests over a temp journal and root, fake host, fake
  shim, and an injected clock; no live chiefd or model server.

## Version History

| Date | Change |
|------|--------|
| 2027-01-01 | CDT-972: SPEC-079 Chiefd Idle-Session Correction Delivery, Replacement-Runner Exit Cause, Ghost-Slot Prevention, and Adopted-Runner Handover renumbered from SPEC-078 after master's v2.10.69 (e9fe0b93) claimed SPEC-078 for CDT-959; index row, file, H1, and cross-references renamed. |
| 2027-01-01 | CDT-972: scoped (light) — new SPEC-079; filed AC1–AC4 confirmed and rewritten as AC1 (idle `turn_ended` session delivers the correction under 10 s with no restart; working-turn hold only while a turn works), AC2 (replacement exits 143: exit cause names code and signal source; run not `running` without a runner), AC3 (every `agent.start` intent gets an outcome within the handshake timeout), AC7 (`[process]` post-deploy driver check); AC4–AC6 and AC8–AC10 added (no ghost slot; adopted runner ended or reused; structured hermetic proof with no model-specific strings; `[process]` patch release with decision-card provenance; shipped-surface compatibility; spec/TDD/cross-pointer truth). |
