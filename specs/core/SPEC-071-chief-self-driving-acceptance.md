# SPEC-071: Chiefd Self-Driving Acceptance Test — Hard Reboot, Idle Turn, Ghost Slot, Halted Slot, Model Outage, and Finished Run

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-29

**Covers**: `specs/core/SPEC-071-chief-self-driving-acceptance.md` (new); `control-plane/cmd/chiefd/cdt862_acceptance_test.go` (new); `control-plane/test-cdt862-acceptance.sh` (new); `specs/TDD.md` (index row); cross-pointers `specs/core/SPEC-044-chiefd-startup-takeover.md` (`### CDT-859`, `### CDT-860`, `### CDT-838`), `specs/core/SPEC-068-chiefd-superseded-run-recovery.md` (`### CDT-920`, `### CDT-921`); any small `control-plane/` fix allowed by AC5

---

## Overview

This is the exit proof for the Phase 1 hardening milestone (CDT-777
criterion 8): a scripted acceptance lane that starts a temporary chiefd
with its own data dir, port, and temp HOME, and proves chiefd reaches the
right end state by itself for the six cases the operator named — a hard
reboot, an idle turn, a ghost slot, a halted run's slot, a model outage,
and a finished run. No step needs a human or a Claude session.

Scope-time reading of the shipped recovery paths and the hermetic tests:

- **Hard reboot.** `control-plane/killtest/restart_test.go` proves a
  supervisor-class SIGKILL and a restart helper's takeover;
  `control-plane/cmd/chiefd/shim_ride_restart_test.go` proves a quiet
  SIGTERM chiefd restart with the shim riding through. No process test
  SIGKILLs a real temporary chiefd and its shims and restarts it on the
  same data dir.
- **Idle turn.** `control-plane/chief/cdt859_idleturn_test.go`,
  `cdt860_idleladder_test.go`, and `cdt859_finished_test.go` prove the
  finding, the `idle_turn` ladder, and the finished close hermetically.
  No real temporary chiefd run exercises the nudge delivery.
- **Ghost slot.** Parent CDT-777 S3 defines the case: a runner process is
  dead, the run still reads `running`, its slot reads `held`, and stop
  fails with "no live runner process". The shipped recovery is the
  CDT-860 AC4 dead-runner reconciliation (`ScanRunners`): halt `lease_lost`
  on the watch cadence, release the slot in the same transaction, retry
  once through the resume/re-spawn route, and raise one operator question
  when the retry is refused. Hermetic tests in `cdt860_runner_test.go`
  cover the ladder; no process test drives it on a temporary chiefd.
- **Halted run's slot.** `control-plane/chief/slotsweep_test.go` proves the
  sweep releases held slots on halted, failed, completed, and parked runs
  and `TestCDT920SweepClosesAHaltedRunsWaitingSlot` covers the waiting
  row; no process test shows a waiting run admitted behind a halted run's
  freed slot on a temporary chiefd.
- **Model outage.** `control-plane/chief/cdt860_modeloutage_test.go`
  proves `waiting_model`, the read-only probe, resume on answer, and the
  30-minute question with an injected clock; no process test runs a
  temporary chiefd against a fake model server.
- **Finished run.** `cdt859_finished_test.go` and `cdt859_wiring_test.go`
  prove the shipped and banner close paths hermetically and through the
  real adapter in process; no temporary chiefd closes it on its own.

The only time knobs a temporary chiefd exposes today are
`DEVTEAM_STALL_LIMIT` / `DEVTEAM_NO_PROGRESS_LIMIT` (run-budget env);
`DefaultIdleTurnBound` is the `DefaultNoProgressLimit` constant, the
idle second-nudge gap is 10 min, the model probe cadence is 60 s, and the
outage question bound is 30 min. The acceptance lane must reach each
scenario's declared end state within the load-scaled bound, not by fixed
sleeps.

## MUST

- The acceptance lane MUST use a fake host (a fixture executable under
  the test's temp root) and a fake model server (a local HTTP server on
  an ephemeral loopback port) only, inside a temporary chiefd child with
  its own temp data dir, temp MROOT, temp HOME, and ephemeral loopback
  port.
- The lane MUST NOT reboot this box, start/stop/restart the installed
  `dev-team-chiefd` service, open or write the live journal, or call or
  lock the real model server.
- "Hard reboot" MUST mean SIGKILLing the temporary chiefd and its shims
  and starting it again on the same data dir.
- There MUST be one scenario per AC1 case, each asserting the exact end
  state chiefd reaches by itself: continued, completed, or exactly one
  operator question.
- Every wait MUST be bounded by the load-scaled fail bound from CDT-955
  (`testutil.LoadBound` / `testutil.WaitsForWithin`), with no fixed sleep
  and with last readings named on timeout.
- A scenario that fails because chiefd lacks the recovery MUST be fixed
  in this ticket when the fix is small and inside `control-plane/`; a
  larger gap leaves the scenario in the lane marked as a known failure
  naming a new Linear ticket under milestone Phase 1 — Hardening, parent
  CDT-777, and the ship summary says so.
- The Go acceptance tests MUST run in CI's `control-plane` job
  (`go test ./...` in the G-02 image) with no skipped scenario and no
  dependency on a Docker socket, a systemd manager, the live unit, or the
  live journal.
- `bash control-plane/test-cdt862-acceptance.sh` MUST be the documented
  command that runs the same six scenarios against a temporary chiefd on
  the driver's machine.

## MUST NOT

- MUST NOT add a new event kind, halt reason, schema bump, lifecycle
  vertex, UI page, or default bound, and MUST NOT make a model completion
  call from chiefd.
- MUST NOT let a scenario reach its end state through an operator verb
  (stop, resume, retry, correction) sent by the test after its fixture is
  seeded, or through a Claude session.
- MUST NOT delete a scenario or let a known failure pass as green; it is
  a named row in the lane outcome and the ship summary.

## Acceptance criteria

### CDT-862

- **AC1.** Six scripted acceptance scenarios, one Go test function each in
  `control-plane/cmd/chiefd/cdt862_acceptance_test.go` (new), each running
  a temporary chiefd child on its own temp data dir, temp MROOT, temp HOME,
  and ephemeral loopback port, with a fixture fake host and, where named,
  a fake loopback model server: (a) a hard reboot — SIGKILL the temporary
  chiefd and its shims and start again on the same data dir, the in-flight
  run is taken over and completes on the same attempt with no duplicate
  spawn or completion; (b) an idle turn — a running run whose fake host
  session ended a completed turn gets the idle finding and the exact nudge
  correction and continues (a new turn/progress lands), with no halt; (c)
  a ghost slot — a running run whose recorded runner PID is dead and whose
  slot reads `held` is halted `lease_lost` on the watch cadence, its slot
  is released, chiefd attempts its one retry, and with the retry unable to
  start it raises exactly one operator question and stops with no `held`
  row left for the dead run; (d) a halted run's slot — a halted run's
  `held` slot is released by chiefd's sweep with cause `halted:<reason>`
  and a waiting run behind the cap is admitted and continues; (e) a model
  outage — a fake model server that refuses puts the run in `waiting_model`
  with no halt row and no budget spent, and when the fake server answers
  chiefd resumes the run and it continues; (f) a finished run — a run
  whose workflow finished closes `completed` by chiefd's finished-workflow
  check with its slot released and no nudge or question.
  Verify: bash control-plane/test-cdt862-acceptance.sh
- **AC2.** Each scenario asserts its declared end state from chiefd's own
  record — the journal replay and the served API (`/v1/runs`, `/v1/queue`,
  `/v1/checks`) — after the fixture is seeded and with no operator verb
  sent by the test and no Claude session running: the run continues, is
  completed, or raises exactly one operator question (`needs_operator`
  true); no second question is raised; no run is left stuck or halted in a
  state that needs a human; and the slot ledger is right (released for
  halted, dead, and finished runs; admitted for the waiting run).
  Verify: bash control-plane/test-cdt862-acceptance.sh
- **AC3.** Isolation and wait discipline: every scenario uses only a
  short temp MROOT for the shim socket, a temp data dir, a temp HOME for
  the host/model config, an ephemeral loopback port, a fixture fake host
  executable under the temp root, and a local fake model HTTP server;
  the lane never reboots the box, never touches the installed
  `dev-team-chiefd` service or the live journal, and never calls or locks
  the real model server; every wait uses the CDT-955 load-scaled bound
  (`testutil.LoadBound` with `testutil.WaitsForWithin`), no fixed sleep,
  and a timeout names the run/state/slot readings observed.
  Verify: bash control-plane/test-cdt862-acceptance.sh
- **AC4.** CI and live-box command: the Go acceptance tests run in CI's
  `control-plane` job (`go test ./...` in the G-02 image) with every
  scenario executed and none skipped, needing no Docker socket, systemd
  manager, live unit, live journal, or network model; and
  `bash control-plane/test-cdt862-acceptance.sh` (new, using
  `suite-env.sh` + `suite-go-rows.sh`) is the documented command that
  runs the same six scenarios against a temporary chiefd on the driver's
  machine, with its isolation rows proving the temp root is outside the
  live record root and the repository root.
  Verify: bash control-plane/test-cdt862-acceptance.sh
- **AC5.** A scenario that exposes a missing chiefd recovery is fixed in
  this ticket when the fix is small and inside `control-plane/`, pinned
  by a deterministic test and named in the ship summary; when the fix is
  larger, the scenario stays in the lane marked as a known failure naming
  a new Linear ticket filed under milestone Phase 1 — Hardening, parent
  CDT-777, the lane prints a named `KNOWN <ticket>` row and exits 0 only
  when every other row passes, and the ship summary names it. No scenario
  is deleted or silently skipped.
  Verify: bash control-plane/test-cdt862-acceptance.sh
- **AC6.** Shipped surfaces stay unchanged: no new event kind, halt
  reason, schema bump, lifecycle vertex, UI page, model completion call,
  or default bound change; the recovery paths the lane drives are the
  shipped takeover, `idle_turn` ladder, `lease_lost` ladder, slot sweep,
  model-outage ladder, and finished-workflow close; the only product
  changes are the small fixes AC5 allows.
  Verify: bash control-plane/test.sh
- **AC7.** Spec and docs truth: this spec is registered in `specs/TDD.md`
  (Status DRAFT), its Covers names the shipped recovery homes (SPEC-044
  `### CDT-859` / `### CDT-860` / `### CDT-838`, SPEC-068 `### CDT-920` /
  `### CDT-921`), and the Test section names the lane command and the CI
  path; `bash skills/docs-drift/test.sh` and `bash tools/spec-lint.sh`
  pass.
  Verify: bash skills/docs-drift/test.sh
- **AC8.** [process] Post-deploy, the driver verifies the milestone exit
  bar after the release deploys: a full day of routed runs with no nudge,
  retry, or deploy by hand, and only real questions reaching the
  operator; the result is recorded in this spec's Validation as
  post-deploy, not UNVERIFIED.
- **AC9.** [process] Ship as one patch via `/release` with subject ending
  `(CDT-862)`, the three version surfaces in sync (`CHANGELOG.md`,
  `.claude-plugin/plugin.json`, `package.json`); `bash control-plane/test.sh`
  and `bash control-plane/test-cdt862-acceptance.sh` green and the CI
  `control-plane` job green with no rerun; no run journal, `.db` file,
  render, or shell/SQL-named file committed; decision-card provenance:
  a card recording an answer the driver sent as a correction uses actor
  `claude-opus-driver`, `decided_by: operator`; gates autopilot passes
  stay `decided_by: auto`; never `decided_by: user`; no new Linear
  projects or tickets beyond AC5's known-failure follow-up; no driver
  halt.

## Alternatives considered

- **Extend the hermetic `chief` fixtures instead of a real temporary
  chiefd.** Rejected: the ticket is the exit proof for the milestone and
  must show the shipped binary and its watch loop recover with no human;
  injected clocks and fake adapters cannot prove the process-level
  SIGKILL, port, data-dir, and CI path.
- **Use the installed `dev-team-chiefd` service and live model server.**
  Rejected by the operator: never reboot the box, never stop/restart the
  installed unit, never call or lock the real model server.
- **Kill and restart a simulated in-process chief.** Rejected: a fake kill
  cannot prove SIGKILL survives the journal, leases, shims, and takeover.
- **Wait out the production 10-minute idle gap, 60 s probe cadence, and
  30-minute outage bound.** Rejected for CI time; each scenario asserts
  the bounded end state with a fixture or a small test seam, and the
  hermetic tests already pin the production-bound transitions.

## Test

- `bash control-plane/test-cdt862-acceptance.sh` — the one Verify command
  for AC1–AC5 and the documented command the driver runs on this machine:
  a temp root under `mktemp -d`, fake host and fake model server, six
  `gorun` selectors over `cmd/chiefd`'s `TestCdt862*` acceptance tests;
  never the live chiefd, live journal, or real model server.
- CI: the `control-plane` job's `go test ./...` in the G-02 image executes
  the same Go tests (including the six scenarios); the job stays green
  with no skipped scenario and no live service dependency.
- `bash control-plane/test.sh` — full Go and shell lanes for regressions
  (AC6).
- `bash skills/docs-drift/test.sh` and `bash tools/spec-lint.sh` — spec
  registration and docs truth (AC7).

## Validation

- Scope-time evidence (2026-12-29, worktree base `304793fd`): shipped
  recovery code paths exist — `ScanRunners` / `advanceLeaseLostLadder`
  (`control-plane/chief/ladders.go`), `RunIdleTurnLadder` (`ladders.go`),
  `sweepSlots` (`slotsweep.go`), `ScanModelOutage` (`modelprobe.go`),
  finished-workflow close (`idleturn.go` + `finish.go`), takeover
  (`takeover.go`), and `Watch` runs them on `DefaultWatchInterval` 5 s
  (`halts.go`); hermetic proofs exist in `cdt859_*`, `cdt860_*`,
  `slotsweep_test.go`, `killtest/restart_test.go`, and `cmd/chiefd`
  restart tests; no process-level acceptance lane exists yet.
- Scope-time ghost-slot reading: parent CDT-777 S3 records a dead runner
  with the run still `running` and slot `held` as the ghost slot; the
  shipped CDT-860 AC4 ladder is its recovery.
- `ticket_class: auth-secrets` — `skills/orchestrate/ticket-class.sh`
  stdout on the ticket title + body + ACs (the word `session` appears in
  AC2's no-Claude-session sentence). No auth surface is added by this
  ticket.
- Post-deploy exit-bar check (AC8): pending driver verification after the
  release; recorded here as post-deploy, not UNVERIFIED.

## Version History

| Date | Change |
|------|--------|
| 2026-12-29 | CDT-862: scoped (light) — confirmed AC1–AC9: six-process acceptance scenarios with exact end states (hard reboot completes after SIGKILL, idle turn continues after the nudge, ghost slot raises one operator question after a refused lease_lost retry, halted run's slot admits the waiter, model outage resumes on answer, finished run completes), isolation and load-bound waits, CI + driver lane command, small-fix/known-failure rule, unchanged shipped surfaces, spec/docs truth, and [process] post-deploy exit bar + patch release. |
