# SPEC-044: Chief Startup Takeover — chiefd Re-Supervises In-Flight Runs After a Restart

**Status**: ACTIVE
**Category**: core
**Created**: 2026-11-20

**Covers**: `control-plane/cmd/chiefd/main.go`, `control-plane/chief/chief.go`, `control-plane/chief/halts.go`, `control-plane/chief/errors.go`, `control-plane/chief/api.go`, `control-plane/chief/takeover.go` (new), `control-plane/chief/takeover_test.go` (new), `control-plane/chief/e2e_test.go`, `control-plane/chief/steer_test.go`, `control-plane/chief/chief_test.go`, `control-plane/chief/actions_test.go`, `control-plane/agent/agent.go`, `control-plane/agent/agent_test.go`, `control-plane/hostadapter/adapter.go`, `control-plane/hostadapter/launch.go`, `control-plane/hostadapter/hostadapter_test.go`, `control-plane/cmd/node-agent/main.go`, `control-plane/agent/doc.go`, `docs/internal/control-plane/native-runner.md`, `specs/core/SPEC-043-control-plane-setup.md`, `control-plane/VERSION`, `.github/workflows/smoke.yml` (comment-only, if at all)

---

## Overview

The CDT-626 reboot contract says: after a chiefd crash or restart, every
in-flight run continues without a human. Today chiefd does not honor it.
Four premises describe the gap:

- **P1**: after a chiefd crash the run sits in `running` with a stale lease.
  No halt row exists and no page goes out — `chief.ScanHalts` reports
  existing halt rows only, and the watchdog runs inside the dead
  supervisor's beat loop.
- **P2**: chiefd restarts in ~2 s (systemd `RestartSec=2`), but lease expiry
  takes at least one stall limit (108 s sonnet, 270 s opus; heartbeat
  cadence `clamp(limit/2, 250ms, 30s)`). A one-shot startup scan takes over
  nothing: it runs before any lease has expired. The scan must repeat.
- **P3**: a graceful SIGTERM restart lands every run in
  `halted:operator_halt`. `agent.Supervise` registers its own
  `signal.NotifyContext` and its `ctx.Done` branch calls `operatorHalt`,
  and `Supervise` refuses every halt except `halted:stalled`. One systemd
  stop permanently parks every in-flight run.
- **P4**: `queue.Queue.Grant` has no production caller. There is no slot
  accounting to "respect"; slot caps are out of scope.

This spec lands the chiefd half of the reboot contract. On startup and for
its whole service lifetime, chiefd runs a **takeover scan** — repeating on
the halt-watch cadence — that finds each run whose replayed state is
`running` or `claimed` with an expired lease, or `halted:stalled`, and
re-supervises it through the one spawn path that already exists: the host
adapter's `Start` verb, which rides the node agent's `Supervise` — the
pidfile check, the orphan kill, the fencing-token takeover
(`lease_acquired`, token+1), the `halted:stalled` resume, and the re-spawn
as attempt N+1. No takeover logic is forked. No event kind is added.

**Closed-set rule.** No fold of this family adds an event kind. Each fold that
adds a named halt to the closed halt set adds that halt's lifecycle-graph
vertex and its `running → halted` edge: `handshake_failed` (CDT-679),
`premise_undelivered` (CDT-671), `workflow_halt` (CDT-690). The CDT-660
takeover fold adds no vertex, no edge, and no event kind: the takeover rides
the transitions the machine already defines, and its AC3 repeats that scope.

**Naming rule.** The domain glossary's `adopt` is the closed repair verb of
`control-plane/reconcile/doc.go`: it means *journal discovered reality*. The
takeover is not that verb, and no code identifier, journal row, or event may
be named `adopt`/`re-adopt` for it. The feature's nouns are **takeover**
(the scan and the lease acquisition) and **adoption** (prose only, as in the
ticket and ACs). Code identifiers use `takeover`.

Corrections to a host whose steer frame names the session were delivered with
an empty session id. `Chief.Correct` read the id only from the request and the
chief's in-memory capture; after a chiefd restart (or for a run the chief
holds no `runRecord` for) the capture is gone, the Grok ACP frame carried
`params.sessionId: ""`, Grok ignored it, and the node agent journaled the
steer delivered (CDT-673). The journal already names the id — the same
`agent.session` rows the takeover and the resume read — so the correction
reads them too. One behavior change is intended and named here: a correction
that lands in the pre-capture window (the host has printed no session id
yet) refuses with a typed 409 instead of delivering an unaddressable frame.

## Boundaries

- **ADR 0001 (journal engine)** owns the closed event set and the
  intent-then-outcome rule. The takeover journals only existing kinds:
  `lease_acquired` (reason `takeover`), `side_effect` (`agent.kill`,
  `agent.start`, `agent.session`, `agent.premise`), `stint_started`. This
  spec adds no kind and no payload.
- **control-plane/run** owns the lease and the state machine
  (`run.Lease.Expired`, `run.Machine.Claim` takeover at token+1,
  `run.Machine.Resume`, `run.RetryBudgets`, `run.ResolveStallLimit`). The
  chief calls them; it never re-implements one.
- **control-plane/agent** owns supervision (`Supervise`: pidfile check →
  orphan kill → claim → resume → spawn). The takeover reaches the runner
  only through it. The agent's trust rule holds: the takeover introduces no
  new untrusted-text carrier.
- **control-plane/queue** owns the slot ledger. The takeover does not grant,
  wait for, or count slots (P4): adoption is serial, one run at a time, and
  no slot cap gates it.
- **control-plane/reconcile** owns the on-start reality repair. The takeover
  scan is a different contract over the same journal: it re-supervises work,
  it does not journal discovered reality, and it never writes
  `run_halted`/`repair` rows. The two passes do not write each other's rows.
- **CDT-610** owns any change to the stall-limit and heartbeat numbers. This
  spec tunes none of them; the takeover bound is computed from the
  journaled stall limit and the existing watch interval.
- **CDT-661** (follow-up) owns journaling the host session id so a takeover
  can resume a session instead of re-spawning. Phase 1 re-spawns fresh
  (attempt N+1) and relies on workflow idempotency; `Adapter.Resume` stays
  unusable at boot and is not called by the scan.
- **CDT-631** (phase 4) owns multi-node and the node-agent daemon verb. The
  daemon verb is not needed for the single-node reboot contract: chiefd
  supervises in-process, and the unit + linger + the shutdown contract of
  M8 + this scan suffice.
- **SPEC-043** owns the install surface (unit, linger, verify table). This
  spec changes none of it; it only updates the M5 daemon-verb follow-up line
  and the docs that record the reboot contract.
- **SPEC-033 (arc)** owns the plugin version pair. The plugin pair
  (`.claude-plugin/plugin.json` + `CHANGELOG.md`) is untouched: the control
  plane has its own version (`control-plane/VERSION`), which moves
  0.1.0 → 0.2.0.

## MUST

- **M1 — The selection set is closed.** The takeover scan selects a run
  only when the replayed state is one of:
  - `running` with an expired lease (`run.Lease.Expired(now)` — the stale
    lease of P1, no halt row);
  - `claimed` (spawn-pending: a claim row, no `run_started`) with an
    expired lease;
  - `halted:stalled`.
  It never selects `halted:operator_halt`, `halted:lease_lost`,
  `halted:reconcile_failed`, `halted:budget_exhausted`, `completed`,
  `failed`, `new`, or the `reconcile.JournalRun` pseudo-Run (`run_id`
  "reconcile"). The selection reads the journal replay only — no queue read,
  no slot read. A `running`/`claimed` run that carries no lease row at all is
  selected: no owner can prove liveness, which is `run.Lease.Expired`'s own
  rule for a lease whose liveness it cannot read.
- **M2 — The scan repeats on the halt-watch cadence.** The scan runs inside
  the existing `chief.Watch` loop, every `chief.DefaultWatchInterval` (5 s),
  for the service lifetime — never once at startup. Order inside one tick:
  the takeover pass first, then the halt page pass. Every run in the M1 set
  is taken over within **stall limit + one scan interval** of chiefd being
  up (P2: the takeover of a live-but-unexpired lease is impossible, so the
  bound is the journaled stall limit, not a new knob). CDT-610 stays
  blocked; no new duration flag or env var exists.
- **M3 — One takeover path.** The scan takes a run over by calling the
  existing `hostadapter.Adapter.Start` with the journaled ticket
  (`run_claimed` payload), workflow (`run_claimed` payload), model
  (`run_claimed`/`run_started` payload), and the host derived from the
  run's newest recorded `agent.start` intent via `hostByCommand`
  (`takeoverStartCommand` reads the newest intent; the steer/correct path's
  `chief.hostFromJournal` reads the first matching intent — the correction
  needs any recorded host — and collapses a run with no start intent and a
  start intent naming an unknown host command into one `ErrNotSteerable`). No
  second spawn path, no takeover method on the adapter, no new event kind,
  no lifecycle-graph change. The supervision rides the chief's base context
  on its own goroutine — the same shape `chief.startRun` uses, including the
  `runRecord` bookkeeping (`Host`, `Cap`) so the board, steer, and
  checks readings work on taken-over runs without special cases.
- **M4 — No double spawn.** A run whose lease is live and unexpired is not
  selected, and a takeover race is refused by the lease itself:
  `journal.ErrLeaseHeld` from `run.Machine.Claim` ends that run's takeover,
  touches nothing else. N chiefd restarts with no supervisor death produce
  exactly one live Runner per run: the pidfile check (`agent.ErrRunning`)
  and the fencing token (takeover writes land at token+1; a zombie owner's
  writes are refused with `journal.ErrStaleToken`) are the mechanisms.
- **M5 — No host, no spawn.** A selected run whose journal carries no
  `agent.start` intent (a run that died between `run_claimed` and the spawn
  intent) has no host to derive and is skipped — never spawned, never
  failed. The skip is named in a report line on `GET /v1/checks` and on
  chiefd's stdout (journald captures it). The scan continues.
- **M6 — Per-run refusals are isolated.** A matrix refusal
  (`hostadapter.Refusal`), `agent.ErrNoRunnerSelected`, an unknown host
  command in the start argv, `journal.ErrTerminalState`, or
  `journal.ErrLeaseHeld` during one run's takeover stops that run only:
  the scan continues with the next selected run, and chiefd keeps serving.
  A refusal is reported (stdout line plus the run's state), never swallowed.
  An unreadable lease row stops that run's takeover the same way and is the
  scan's one silent continue: a lease that cannot be read proves no expiry,
  so the run is left alone and the next tick reads it again.
- **M7 — The takeover never blocks serving and never lies.** chiefd binds
  and answers `GET /v1/runs` before the first takeover pass finishes. Every
  report (`/v1/runs`, the board, `/v1/checks`) shows the replayed journal
  truth; no projection of "will be adopted" state exists anywhere.
- **M8 — The shutdown contract (DRI OQ1(a)).** A chiefd shutdown — SIGTERM
  or SIGINT from systemd — journals **no** run event: no
  `halted:operator_halt`, no halt row of any reason. `operator_halt` is
  journaled only from an explicit operator stop (the UI stop → the adapter's
  `Stop` → the agent's journal-first stop verb; the standalone
  `node-agent start` CLI's own signal path). Concretely:
  - `agent.Supervise` stops deriving the operator halt from its own
    `signal.NotifyContext`: a cancelled supervision context is a **quiet
    shutdown** — stop the runner child quietly (SIGTERM, then SIGKILL after
    a bounded grace no longer than `agent.DefaultGrace`), keep the pidfile
    and the lease row, write no halt row, and return. The registering of
    process signals moves to the caller that owns it
    (`cmd/node-agent start`, whose signal stop keeps the operator-halt
    semantics by driving the journal-first stop verb).
  - chiefd passes its own signal context as the chief's base context
    (`chief.WithBaseContext`), so a shutdown cancels every supervised run's
    context and the quiet path applies.
  - On shutdown, chiefd never releases the lease. Releasing is the
    reconciler's path: `reconcile` journals a `Machine.Repair` row
    (`p.repair(..., ActionReleaseStaleLease, ...)`), and the closed event set
    carries no lease-release verb of its own (ADR 0001 boundary; AC3 forbids
    a new kind), so a release on shutdown is the run event this contract
    forbids. A live lease at shutdown is left to expire; an expired one is
    re-selected by the next scan, and M2's bound covers the restart. The
    fencing token guards every window: a zombie of the dead chiefd writes
    nothing (`journal.ErrStaleToken`).
  - chiefd MUST NOT remove the pidfile on shutdown: the recorded runner pid
    is what the next supervisor's orphan probe reads.
- **M9 — The takeover pages nothing (DRI OQ2).** The takeover path calls no
  `Phone`. The operator is paged only when adoption fails for a selected
  run (M5/M6 refusals that leave the run un-supervised) or when a
  `halted:stalled` run's retry budget is spent (M10). A crashed run's stale
  lease (P1) produces no page on its own — the page discipline of the halt
  watch is unchanged for halts the scan does not handle, and a
  `halted:stalled` run inside the M1 set whose budget has remaining retries
  is **not** paged: the takeover is the response. The page suppression must
  not silence a halt the scan refuses.
- **M10 — Budget-bound; no respawn loop (DRI OQ2).** A `halted:stalled`
  takeover resumes through `run.Machine.Resume` and spends the stalled retry
  budget (`run.RetryBudgets["stalled"]` = 2). When the budget is spent, the
  takeover of that run stops: the run stays halted, the operator is paged
  once, and chiefd never re-spawns it again — the budget check is the
  machine's own (`journal.ErrBudgetExhausted`), not a chief-side counter.
- **M11 — The takeover is board-visible.** After a successful takeover the
  web UI run board's state cell reads `running` and the halt cell is clear,
  with no operator action. The journal trail is the proof: for a killed
  runner, `lease_acquired` (reason `takeover`, token+1) → `agent.kill`
  intent/outcome → `agent.start` (new pid) → `stint_started`
  (attempt N+1) → … → `run_completed`.
- **M12 — Node-local boundary.** The scan takes over only runs whose Runner
  lives on chiefd's own Node (CONTEXT.md § Node): chiefd never spawns,
  probes, or signals a process on another machine, and no remote node agent
  is called. Phase 1 has one node, so the boundary is structural — the
  takeover re-spawn is always executed by chiefd's own in-process agent on
  the local node. A run whose records name a runner on another node (a
  phase-4 shape) is refused, and the refusal text names the node-local
  boundary explicitly.
- **M13 — The takeover re-spawn is fresh (DRI OQ6).** Phase 1 re-spawns the
  host session as attempt N+1 through the host's normal launch route. The
  host session id of the dead stint is not journaled today and
  `Adapter.Resume` needs one, so no resume is attempted; CDT-661 journals
  the session id for a true resume later. The docs record that the fresh
  re-spawn relies on workflow idempotency.
- **M14 — The kill test stays a plain `go test` under `control-plane/`.**
  The restart kill test is part of the suite the control-plane CI job
  (`.github/workflows/smoke.yml` § control-plane: `go build && go vet &&
  go test ./...`, digest-pinned G-02 image, `timeout-minutes: 10`) already
  runs. The test kills a real process with SIGKILL (the `killtest` re-exec
  pattern — the test does not run `go build`), skips nothing (`t.Skip` is a
  failure), writes only under `$TMPDIR`/`t.TempDir()`, locates the journal
  at `$DEVTEAM_RUN_DB`, and finishes inside the job's timeout.
- **M15 — Version.** `control-plane/VERSION` moves `0.1.0` → `0.2.0` in the
  same change. The plugin version pair
  (`.claude-plugin/plugin.json`, `CHANGELOG.md`) is untouched, and no
  plugin release runs for this change.
- **M16 — The run's work premise reaches the session's first turn.** A
  start that carries a premise — the ticket record's text, the run's **work
  premise** (not this spec's numbered assumptions P1–P4) — delivers it as
  the session's first turn. The node agent journals the delivery as a
  `side_effect` of the effect name `agent.premise`, keyed
  `agent:premise:<run>#<attempt>`, under the live lease token: the intent
  row carries the premise text and the attempt, the outcome row carries
  `delivered`, the attempt, and the session the frame named. The agent
  renders nothing: the host adapter's per-host spec owns the first-turn
  frame shape, and the premise rides the spawn as data
  (`StartRequest.Premise`), exactly like the command and argv.
  The re-delivery rule is the takeover's, and it is the same
  intent-then-outcome rule `deliverSteers` applies to a correction: a
  premise pair that CLOSED for the run ends the effect for every attempt —
  the takeover re-adoption writes no frame to the child and journals no new
  row, so the session never gets a duplicate turn, and a pair the agent
  settled undelivered (M17) is never retried; a premise intent left PENDING
  is the crash between the row and the frame, and the re-adoption performs
  it exactly once, from the text that row carries — the re-spawn needs no
  ticket store. The host adapter attaches that renderer from the host's spec
  on every spawn of that host — the gate is the SPEC, never the request's
  premise text — so a re-adoption that carries no text of its own can still
  perform the row; a host whose spec names no first-turn frame attaches
  nothing and is never refused for it, so a premise-less mini-swe re-spawn
  behaves as it did before this clause. A start that carries no premise
  journals no premise row.
  The window this clause does not claim: the effect begins at its intent row.
  A run re-adopted between the spawn and the supervision loop's first poll
  tick carries no premise row and no premise text, so the re-adoption journals
  nothing and the session opens with no premise — no record of the miss
  exists, and M16 claims none. Closing it needs a premise that survives the
  spawn (a ticket-store read at the re-adoption, which the chief does not
  have: its `TicketStore` writes only), so it stays a named gap, not a
  guarantee.
- **M18 — An ACP session is opened by its client.** A host whose transport
  is client-driven names its handshake in the host's spec, and the handshake
  rides the spawn as data (`StartRequest.Handshake`), exactly like the
  command, argv, and the premise frame of M16: the agent writes frames and
  never assembles host wire frames itself. The node agent performs the
  handshake before its poll loop and journals it as a `side_effect` of the
  effect name `agent.handshake`, keyed `agent:handshake:<run>#<attempt>`,
  under the live lease token — the intent row carries the attempt and the cwd
  the child inherits, the outcome row carries `delivered`, the attempt, and
  the frame count. It rides every spawn of that host: the first attempt and a
  takeover re-spawn alike, because the re-spawn's child is a new agent on that
  transport. The capture stays the single CDT-661 path: the session id is
  captured from the response that names it and is journaled as the
  `agent.session` pair; the handshake adds no second capture and no second
  id. A handshake that cannot complete is a halt, not a ride: M17's ride-on
  rule covers the frame that names an id the run never got, and an
  unopened ACP session never gets one — the child idles forever, so the
  supervisor stops the child and lands the named halt
  (`handshake_failed`).
- **M17 — The premise is never a hang and never a halt.** A first-turn
  frame that names the session (the ACP transport, probe P-GK-ACP-1)
  renders on the poll tick that captures the id. The agent retries the
  render on each tick for a bounded wait
  (`agent.DefaultPremiseSessionWait`, overridable for a test); past the
  bound it closes the pair with `delivered: false` and the named cause, and
  the run rides on. An undeliverable premise is a journal record, never a
  pending intent the reconciler halts a run for, and never a stalled
  supervision loop.

## SHOULD

- **S1 — One report line per skip and per refusal.** chiefd's stdout (and
  therefore journald) carries one line per M5 skip and per M6 refusal, each
  naming the run id, the state it was found in, and the refusal reason. The
  lines are the operator's first reading after a reboot; they are never the
  only record (the journal is).
  A pass that ends before a start's journal proof lands reports that run in
  the unconfirmed bucket: the start rides the chief's base context and may
  still land, so the line names an unproven start, never a refusal.
  `chief.logTakeover` writes each line only the first time the process sees
  it; the report stays the journal's truth on every pass — the dedup covers
  the log line, never the reading.
- **S2 — The scan's work is bounded per tick.** The takeover pass processes
  the M1 set serially, one run at a time (DRI OQ4); a tick that finds more
  selected runs than it finishes leaves the rest to the next tick. No
  concurrency knob exists.

## MUST NOT

- **MUST NOT journal a new event kind or payload.** ADR 0001's closed set is
  fixed; the takeover reuses `lease_acquired`/`side_effect`/`stint_started`
  only (AC3).
- **MUST NOT fork a second spawn path.** Every takeover goes through
  `hostadapter.Adapter.Start` → the node agent's `Supervise` (AC3). A
  `chief`-owned spawn loop is a violation even if it calls the same verbs.
- **MUST NOT re-spawn a run the selection set excludes** — in particular
  `halted:operator_halt` (the operator stopped it; `agent.ErrHaltState` is
  the refusing mechanism), `halted:lease_lost`, `halted:reconcile_failed`,
  `halted:budget_exhausted`, and the terminal states (AC1, AC8).
- **MUST NOT page the operator on a successful takeover** (AC9).
- **MUST NOT re-spawn past the spent stalled retry budget** (AC10): a
  `journal.ErrBudgetExhausted` refusal ends the takeover of that run; no
  chief-side counter retries it.
- **MUST NOT introduce slot caps, queue grants, or queue waits in the
  takeover path** (P4 / DRI OQ4). `queue.Queue.Grant` gains no production
  caller from this spec.
- **MUST NOT tune the stall limit, heartbeat cadence, or lease expiry
  numbers** (CDT-610 stays blocked) and MUST NOT add a takeover-interval
  knob (DRI OQ3): the cadence is `chief.DefaultWatchInterval`.
- **MUST NOT name any code identifier, journal row, or event for this
  feature `adopt`/`re-adopt`.** The glossary `adopt` verb belongs to
  `control-plane/reconcile` alone (naming rule above).
- **MUST NOT touch the plugin version pair or cut a plugin release** for
  this change; the control plane's own `VERSION` carries the bump (M15).
- **MUST NOT call `hostadapter.Adapter.Resume` in the scan.** It needs a
  journaled session id the journal does not carry (CDT-661); the phase-1
  re-spawn is fresh (M13).
- **MUST NOT let the takeover path run untrusted text into a command
  line.** Host names, run ids, and models travel as argv/data through the
  existing seams; the agent's trust rule is unchanged.

## Test

- The takeover scan's selection set is a table test over journal fixtures:
  one fixture per state in the closed set (AC1's select list and refuse
  list), asserting select/refuse per row and that the `reconcile` pseudo-Run
  is never selected.
- The repetition test: with `DEVTEAM_STALL_LIMIT=2`, a run left in
  `running` with a stale lease by a killed chiefd is taken over within the
  M2 bound after a restart, with no human input.
- The no-double-spawn test: N restarts against a live lease produce exactly
  one live Runner and one `journal.ErrLeaseHeld` refusal per racing
  takeover.
- The shutdown-contract test: SIGTERM to chiefd lands no run event; an
  explicit stop still lands `halted:operator_halt`; a restarted chiefd
  takes over the quietly-shutdown run after expiry.
- The kill test (AC13): a real process killed with SIGKILL mid-run, chiefd
  restarted, the run taken over and completed exactly once — the trail of
  M11 asserted on the journal.
- The docs tests: whatever each touched doc's owner runs
  (`skills/docs-drift/test.sh` where the drift check applies).

## Open Questions

- **OQ1 (shutdown semantics)** — CLOSED (DRI 2026-11-20, ruling (a)):
  chiefd shutdown journals no `operator_halt`; a graceful shutdown releases
  the lease only when the closed event set already has a legal release path
  — which it does not (M8): the release is the reconciler's journaled
  `Machine.Repair` path, forbidden on shutdown — so the lease expires and
  the repeated scan takes over. Fencing token guards safety. Landed as M8.
- **OQ2 (crashed-run halts)** — CLOSED (DRI 2026-11-20): a `halted:stalled`
  run is taken over through `run.RecoveryPlan`'s machine path and resumed;
  the operator is paged only on adoption failure or a spent budget. Landed
  as M9/M10.
- **OQ3 (scan cadence)** — CLOSED (DRI 2026-11-20): the scan folds into the
  5 s Watch loop; the bound is stall limit + scan interval; no new knob.
  Landed as M2.
- **OQ4 (slot caps / parallelism)** — CLOSED (DRI 2026-11-20): slot caps
  out (P4); adoption is serial, one run at a time. Landed as M1/S2.
- **OQ5 (board attempt column)** — CLOSED (DRI 2026-11-20): deferred; the
  attempt count stays in the journal trail (`stint_started`), not on the
  board.
- **OQ6 (resume vs fresh spawn)** — CLOSED (DRI 2026-11-20): fresh
  re-spawn, attempt N+1, documented; CDT-661 journals the host session id
  for a true resume. Landed as M13.
- **OQ7 (node-agent daemon verb)** — CLOSED (DRI 2026-11-20): out of scope;
  the single-node reboot contract needs no daemon verb. Phase-4 concern
  (CDT-631). Recorded in Boundaries.
- **OQ8 (version bump)** — CLOSED (DRI 2026-11-20): `control-plane/VERSION`
  0.1.0 → 0.2.0 in the same change; the plugin pair untouched. Landed as
  M15.

## Acceptance criteria

Grok's ACP transport is client-driven: the client must send `initialize`,
then `notifications/initialized`, then `session/new` before the agent
answers anything (probe P-GK-ACP-1 ran the handshake by hand; the node
agent never did, so a Grok run spawned, waited for a session id that never
arrived, timed the premise out at the 30 s bound, and sat `running` — run
`test-sidecar-sh-fails-after-dst-transitions-local-`, 2026-11-27). These
ACs close the client half of the handshake. The handshake frames travel as
data on the host's spec, the way the premise renderer does (CDT-665 M16):
the agent writes frames, never builds them.

### CDT-660

- **AC1.** Selection set (closed). The scan selects a Run only when
  replayed state is `running` or `claimed` (spawn-pending: claim row, no
  `run_started`) with an expired lease (`run.Lease.Expired(now)`), or
  `halted:stalled`. It never selects `halted:operator_halt`,
  `halted:lease_lost`, `halted:reconcile_failed`, `halted:budget_exhausted`,
  `completed`, `failed`, `new`, or the `reconcile.JournalRun` pseudo-Run.
  `SPEC-077 ### CDT-965` AC1/AC5 amends this closed set: a superseded candidate
  in any of these states is skipped and journaled before any takeover action;
  the selection states and their exclusions remain unchanged.
- **AC2.** The scan repeats. The scan runs on the halt-watch cadence
  (`chief.DefaultWatchInterval`, 5 s) for the service lifetime; every AC1-set
  run is taken over within stall limit + scan interval of chiefd being up,
  with no human.
- **AC3.** One takeover path, no fork. The takeover calls the existing
  `hostadapter.Adapter.Start` with the journaled ticket, workflow, and
  model (from `run_claimed`/`run_started`) and the host derived from the
  run's newest recorded `agent.start` intent via `hostByCommand`
  (`takeoverStartCommand`). No new takeover logic, no second spawn path, no
  event kind, no lifecycle-graph change.
- **AC4.** No double spawn. A live lease is refused with
  `journal.ErrLeaseHeld`, untouched. N restarts with no supervisor death
  produce exactly one live Runner and no second `agent.start` outcome;
  `agent.ErrRunning` is honored.
- **AC5.** No host, no spawn. A selected run with no `agent.start` intent
  row is skipped, named in a report line (`GET /v1/checks` + chiefd
  stdout/journald); the scan continues.
- **AC6.** Per-run refusals are isolated. A matrix refusal,
  `agent.ErrNoRunnerSelected`, an unknown command, `journal.ErrTerminalState`,
  or `journal.ErrLeaseHeld` on one run stops that run only; the scan
  continues; chiefd still serves.
- **AC7.** Adoption never blocks serving. chiefd binds and answers
  `GET /v1/runs` before the scan finishes; reports carry replayed truth,
  never projected state.
- **AC8.** Operator halts stay halted. `halted:operator_halt` and other
  non-stalled halts are not re-spawned and keep paging through the halt
  watch (`agent.ErrHaltState` is the mechanism).
- **AC9.** Adoption pages nothing. The takeover path calls no `Phone`; the
  operator is paged only when adoption fails or the stalled retry budget is
  spent.
- **AC10.** Budget-bound; no respawn loop. A `halted:stalled` takeover
  resumes and spends the stalled retry budget (2, `run.RetryBudgets`); when
  spent, the run stays halted, pages once, and chiefd stops re-spawning it.
  `SPEC-077 ### CDT-965` AC1/AC5/AC6 amends the superseded arm: a superseded
  stalled attempt is skipped and its halt answered without a respawn or page;
  the budget rule for the highest unsuperseded attempt is unchanged.
- **AC11.** Board-visible. After adoption the web UI run board's state
  cell reads `running` and the halt cell clears, with no operator action;
  the journal rows (`lease_acquired` reason `takeover` token+1 →
  `agent.kill` → `agent.start` new pid → `stint_started` attempt N+1 →
  `run_completed`) are the proof.
- **AC12.** Node scope. The scan takes over only runs whose Runner lives on
  chiefd's own Node; no remote spawn; the node-local boundary is named in
  the refusal text.
- **AC13.** [process] The kill test is a plain `go test` under
  `control-plane/`, run by the existing control-plane job (`go build && go
  vet && go test ./...` in the digest-pinned golang image,
  `timeout-minutes: 10`); it kills a real process with SIGKILL (the
  `killtest` re-exec pattern, no `go build` inside the test), skips nothing,
  writes only under `$TMPDIR`/`t.TempDir()`, locates the journal at
  `$DEVTEAM_RUN_DB`, and finishes inside the job timeout.
- **AC14.** Docs close the open contract in their owners.
  `control-plane/agent/doc.go` § Adoption policy names the takeover scan as
  its caller; `docs/internal/control-plane/native-runner.md` records the
  chiefd half of the reboot contract is landed; SPEC-043 M5's daemon-verb
  follow-up line cites the follow-up (the daemon verb itself stays a
  phase-4 concern, CDT-631); the linger step (SPEC-043 M10 / B8) stays an
  operator step.
- **AC15.** Shutdown contract (DRI OQ1(a)). A chiefd shutdown (SIGTERM
  from systemd) journals no `operator_halt` and no halt row of any reason;
  `operator_halt` comes only from an explicit stop (UI stop → the stop verb;
  the standalone `node-agent start` signal path). On shutdown chiefd never
  releases the lease: a live lease waits for expiry, an expired one is
  re-selected by the next scan, and releasing needs a journaled repair row,
  which the no-run-event rule forbids. The fencing token guards safety. The
  pidfile survives shutdown so the next supervisor's
  orphan probe reads it.
- **AC16.** Version (DRI OQ8). `control-plane/VERSION` reads `0.2.0` in
  the same change; `.claude-plugin/plugin.json` and `CHANGELOG.md` are
  untouched.

### CDT-656

- **A.** The steer-then-stop supervision test is clock-independent:
  `TestSuperviseSteerThenOperatorStop` pins a wide `DEVTEAM_STALL_LIMIT`
  (270) so the heartbeat — half the stall limit, `heartbeatFloor`-clamped —
  can never go stale between `waitRunner` and the `Steer` call, and a
  loaded CI runner can no longer race the 1 s default limit into
  `ErrSteerLost`. The C2 kill semantics of the test stay asserted: the
  steer is delivered at a step boundary, the stop SIGTERMs then SIGKILLs
  past the grace, and the run lands `halted:operator_halt` with the
  pidfile cleared and a second stop refused `ErrNotRunning`.
  Verify: bash control-plane/test.sh
- **B.** The seam tests are environment-independent: the chief model-map
  subtest ("the real script falls back to the tier default with no
  layers") execs the REAL `resolve-model.sh` against a layer-free fixture
  checkout of its own (git-inited, `skills/model-map/` copied in, `HOME`
  and the process cwd pinned to the fixture), so the script's MROOT rule
  — which follows `git rev-parse --git-common-dir` from the process cwd —
  reads the fixture, never the shared worktree store's local Model map
  layer. A DRI machine with `.claude/dev-team/models.local.json` now gets
  the same tier-default verdict CI gets.
  Verify: bash control-plane/test.sh
- **C.** `control-plane/test.sh` exists as the Go lane's suite script — the
  SPEC-044 Version History names it the follow-up that restores the
  ship-gate Verify binding after the per-file Verify lines were dropped —
  and it runs `go test ./... -count=1` green from the repo root.
  Verify: bash control-plane/test.sh

### CDT-661

- **AC1.** The host session id is journaled at capture time: the node agent
  journals the id its runner's session capture holds as a `side_effect` of
  the effect name `agent.session` — an intent row and its outcome row, both
  carrying the captured id and the attempt number, written under the live
  lease token while the run runs. The event-kind set of
  `control-plane/journal/schema.sql` is unchanged,
  `journal_meta.schema_version` stays `1`, and no new record exists
  (ADR 0001 § "The narrow-interface boundary"): the field rides the row-12
  journal's existing payload shape. A crash between the two appends leaves
  one pending intent, which the reconciler adopts and closes from the row's
  own payload — never `halted:reconcile_failed`, a state the takeover
  refuses.
  Verify: bash control-plane/test.sh
- **AC2.** Every captured host names its id: the claude-code stream-json
  init line and the omp session frame capture as today, and the Grok ACP
  transport (`grok agent --always-approve stdio`) captures the session id
  the `session/new` response frame carries, so a live ACP session is
  journal-named at capture time. The initial prompt delivery over ACP stays
  CDT-665's.
  Verify: bash control-plane/test.sh
- **AC3.** Adoption resumes the host session: the takeover scan, for a
  selected run whose journal carries a captured session id (the newest
  `agent.session` row — a pending intent's payload carries the id too) and
  whose host names a supported resume cell, re-supervises the run through
  `hostadapter.Adapter.Resume` — the host's by-id resume invocation rides
  the one takeover path (`Adapter.Resume` → the node agent's `Supervise`),
  the spawn intent carries the resume argv and attempt N+1, and the trail
  is journaled intent-then-outcome exactly like a start. The resumed path
  records the run's capture so `Correct` keeps steering it.
  Verify: bash control-plane/test.sh
- **AC4.** The fallback is CDT-660's fresh re-spawn, unchanged: a selected
  run whose journal carries no captured session id (before-capture hosts
  and capture-less starts), or whose host names no supported resume cell
  (mini-swe, pre-checked through `hostadapter.ResumeRoute`), re-spawns
  fresh through `hostadapter.Adapter.Start` with byte-identical trail,
  report, and budget behaviour.
  Verify: bash control-plane/test.sh
- **AC5.** The kill test proves true resume: the restart kill test's host
  stand-in emits a captureable session id, the closed `agent.session` row
  lands before the SIGKILL, the takeover's re-spawn argv is the host's
  resume invocation naming that same session id — the same host session
  continues across the crash — and the run still completes exactly once.
  Verify: bash control-plane/test.sh
- **AC6.** Version: `control-plane/VERSION` reads `0.2.1` in the same
  change; `.claude-plugin/plugin.json` and `CHANGELOG.md` are untouched.
- **AC7.** [process] The Grok ACP session-id frame shape is verified against a
  live `grok agent --always-approve stdio` probe before the extractor's
  citation lands in the capability-matrix comment, and the extractor ships
  only against a recorded-transcript fixture that the suite reads: probe
  P-GK-ACP-1 (grok 1.0.92, 2026-11-24) named the id as `result.sessionId` on
  the `session/new` response, and probe P-GK-ACP-2 reproduced that shape the
  same day. A probe that cannot run on the lane is recorded as an open gap in
  this spec's Validation record.

### CDT-664

- **AC1.** The chief's run record survives a sibling start's refusal: a
  start that refuses (the claim fence, the live lease, the matrix) deletes
  the run's record only when no confirmed start owns it — the record a
  confirmed start populated (its capture) survives a sibling's refusal, and
  a refused-then-confirmed pair records the confirmed start's capture, so
  the board, steer, and checks readings survive the unconfirmed-then-
  re-selected window. No double spawn exists in any interleaving (M4's
  fence is untouched).
  Verify: bash control-plane/test.sh
- **AC2.** A `halted:stalled` halt the takeover answers during the page
  pass pages nothing: the page decision re-reads the answered state after
  the intent row and before the channel call, closes the intent row with an
  outcome row (`delivered: false`, error "suppressed: the takeover answered
  the halt"), and the next scan reports the halt without paging. The page
  record stays at-least-once: a start that lands after the re-check can
  still page once (the residual window is inherent — the start rides the
  base context), and no new wait or knob exists.
  Verify: bash control-plane/test.sh
- **AC3.** [process] SPEC-044 states the shutdown contract's actual
  mechanism: chiefd never calls `run.Machine.ReleaseStaleLease` on
  shutdown — the lease waits for expiry (M2's bound covers the restart),
  and releasing is the reconciler's path (`Machine.Repair`-journaled
  `ActionReleaseStaleLease`), which the no-run-event rule forbids on
  shutdown; M3 names the `runRecord` field `Cap`;
  `chief.hostFromJournal` returns the first matching `agent.start` intent
  and collapses no-intent and unknown-host into one `ErrNotSteerable`; the
  takeover prose says "takes over"; and M1, M6, and S1 name the
  no-lease-row selection, the unreadable-lease continue, the
  `TakeoverUnconfirmed` report bucket, and the per-process report-line
  dedup. The gate for this change is the Go suite plus `tools/spec-lint.sh`.
- **AC4.** Version: `control-plane/VERSION` reads `0.2.2` in the same
  change; `.claude-plugin/plugin.json` and `CHANGELOG.md` are untouched.

### CDT-669

- **AC1.** The CDT-661 resume proof no longer races the journal: the
  resume tests await the re-spawn's `agent.start` intent with a bounded
  poll (the `takeoverWatch` proof reads `lease_acquired`, which can land
  before the async append) — `TestTakeoverScanResumesTheJournaledSession`
  and `TestTakeoverScanSpawnsTheSelectedSet` read the journal only after
  the awaited row lands.
  Verify: bash control-plane/test.sh
- **AC2.** The live-lease proof's window is wider than any fixture gap:
  `TestTakeoverScanLeavesALiveLeaseAlone` seeds the lease with a 600 s
  stored stall limit, so package parallelism cannot age it past expiry
  between the seed and the scan.
  Verify: bash control-plane/test.sh
- **AC3.** The late-id proof outlives starvation: the
  `TestSuperviseSessionJournalRetriesUntilTheIDIsNamed` child runs 5 s
  under a 270 s stall limit (the file's CDT-656 precedent), so package
  parallelism cannot starve the journal ticks before the late id lands.
  Verify: bash control-plane/test.sh
- **AC4.** [process] No production file changes — the deflake is
  test-only (`*_test.go`), the Go suite stays green solo in the pinned
  G-02 image, and `-race` stays clean on chief and agent.
### CDT-665

- **AC1.** A routed run reaches work with no human turn: the chief carries
  the route's premise text onto the start (`hostadapter.StartRequest.Premise`
  → `agent.StartRequest.Premise`), the node agent delivers it to the spawned
  session, and the run reaches `completed` with no correction ever posted.
  The e2e seam proves it on a real child that reads its FIRST stdin frame
  and exits: the frame carries the route's text, and the steer output file
  the same child would write stays absent.
  Verify: bash control-plane/test.sh
- **AC2.** The delivery is intent-then-outcome: one closed `agent.premise`
  pair for the run, keyed `agent:premise:<run>#<attempt>` by the attempt that
  opened the session, and never duplicated by a later attempt (M16's rule is
  run-wide) — the intent row carries the premise text and the attempt, the
  outcome row carries `delivered: true`, the attempt, and the session the
  frame named, naming the same attempt as its intent — written under the live
  lease token. A start that carries no premise journals no premise row.
  Verify: bash control-plane/test.sh
- **AC3.** No duplicate turn: a takeover re-adoption of a run whose premise
  pair CLOSED writes no frame to the child's stdin and journals no new
  premise row — the child that sits reading stdin (the 0-CPU shape of the
  defect) receives nothing at all.
  Verify: bash control-plane/test.sh
- **AC4.** The crash window is performed: a premise intent left PENDING is
  delivered exactly once by the re-adoption, from the text the pending row
  carries (the re-spawn carries no premise of its own), the row closes with
  `delivered: true`, and no second intent lands under the key. The renderer is
  not a caller-supplied extra: `Adapter.Start` and `Adapter.Resume` attach the
  host's first-turn renderer whenever the host's spec names one, gated on the
  spec and not on the request's premise text, and the proof spawns with an
  empty premise. A premise-less spawn on a host whose spec names no
  first-turn frame attaches nothing and is not refused — mini-swe does not
  regress into a refusal.
  Verify: bash control-plane/test.sh
- **AC5.** Each steerable host renders the premise as its own first-turn
  frame, from the adapter's per-host spec: Claude Code the stream-json user
  message (P-CC-C shape), Grok the ACP `session/prompt` frame naming the
  captured session (P-GK-CTR-3c shape, id per probe P-GK-ACP-1), omp the RPC
  `{"type":"steer","message":…}` command (P-OMP-C-C). A frame that names the
  session renders no bytes before the capture names the id.
  Verify: bash control-plane/test.sh
- **AC6.** The refusal and the bound are both records, never a hang: a host
  with no steerable route (mini-swe, matrix cell (c)) refuses a start that
  carries a premise with its matrix cell verdict before the agent is called,
  so no journal row lands; and a runner that never names a session closes
  the pair with `delivered: false` and the named cause once the bounded
  session-id wait expires, with the run riding on to its own terminal state.
  Verify: bash control-plane/test.sh
- **AC7.** Version: `control-plane/VERSION` reads `0.3.0` in the same
  change (a new capability that completes the CDT-626 route contract);
  `.claude-plugin/plugin.json` and `CHANGELOG.md` are untouched.

### CDT-679

- **AC1.** Every Grok ACP start performs the client handshake: the node
  agent writes, on the child's stdin and in order, `initialize` (client
  capabilities `terminal: false`, the P-GK-CTR-3c adapter constraint),
  `notifications/initialized`, and `session/new` naming the run's cwd — the
  working directory the child actually inherits. The handshake rides every
  ACP spawn: the first attempt and a takeover re-spawn alike (the re-spawn
  is a fresh `Adapter.Start` whose child is a new ACP agent). The delivery
  is journaled intent-then-outcome under the live lease token, the
  CDT-661/665 side-effect pattern. The frames are data the host's spec
  carries — the adapter's spec owns the encoding; the agent never assembles
  host wire frames itself. Claude Code and omp name no handshake: their
  hosts open sessions on their own transports, and their starts are
  unchanged.
  Verify: bash control-plane/test.sh
- **AC2.** The captured session id stays the CDT-661 path, unchanged: the
  handshake adds no second capture. The node agent's capture reads
  `result.sessionId` off the `session/new` response, journals it as the
  `agent.session` pair exactly as before, and the premise then renders as
  the first `session/prompt` naming that id — the `agent.premise` outcome
  closes `delivered: true` with the session id in it, on the first poll
  tick after the capture, not after the 30 s bound.
  Verify: bash control-plane/test.sh
- **AC3.** A handshake that cannot complete halts the run: a `session/new`
  response that carries a JSON-RPC error, a child that dies before the
  session id lands, or a capture still empty at the bounded wait — the
  supervisor stops the child and the run lands in a named halt whose
  reason says the handshake failed. It never stays `running` with an idle
  host that is waiting for its client. This narrows CDT-665 AC6's ride-on
  rule for the handshake transport: an undelivered premise there was a
  record because the child might exit on its own; an ACP child does not —
  it idles forever, so the named halt is the ride.
  Verify: bash control-plane/test.sh
- **AC4.** A test drives the full handshake against the recorded probe
  transcript `control-plane/hostadapter/testdata/grok-acp-session-frames.jsonl`:
  the client frames the suite feeds a fake child are the P-GK-ACP-1 shapes,
  the fake child answers from the transcript, and the captured session id
  renders the premise `session/prompt` frame against the fixture — the
  premise the probe's session would have received.
  Verify: bash control-plane/test.sh
- **AC5.** [process] A live Chief run on Grok delivers its premise: the
  run's journal carries `agent.premise` outcome `delivered: true` and the
  run reaches work — the AC4 suite proves the mechanics, this one proves
  the host answered live. Evidence lands in this spec's Validation record,
  not in the suite.
- **AC6.** Version: `control-plane/VERSION` reads `0.5.1` in the same
  change (a defect fix in the CDT-626 route contract — no new capability);
  `.claude-plugin/plugin.json` and `CHANGELOG.md` are untouched.

### CDT-671

- **AC1.** A run whose start carries a work premise but whose session never
  takes it halts with a named reason: when the bounded session wait
  (`agent.DefaultPremiseSessionWait`, the same bound that closes the
  undelivered pair) expires after `agent.start` with no `agent.premise`
  outcome row of `delivered: true`, the supervisor stops the child and
  lands the run in `halted:premise_undelivered` instead of riding on. The
  closed undelivered pair stays a journal record — M17's record rule
  holds; what ends is the ride-on, the same narrowing CDT-679 AC3 made for
  the handshake transport, now covering the transports whose hosts open no
  session on their own (the CDT-600 dogfood shape: `run_claimed`,
  `run_started`, `agent.start`, then heartbeats only, `stalled: false`).
  A start that carries no premise journals no premise row and never halts
  under this AC. The takeover scan never selects
  `halted:premise_undelivered` — the M1 selection set stays closed; the
  page is the halt scan's one existing page path (CDT-664), and the resume
  and retry verbs are the way back.
  Verify: bash control-plane/test.sh
- **AC2.** The run carries a progress signal separate from the heartbeat:
  the last session output time. The reading is the time the runner's
  output capture last saw the host's stream — the same stream the
  transcript tail reads — carried through the capture seam the session id
  rides (the `SessionSource` shape, no second parser of host output), and
  the supervision loop journals it as its own row, never a heartbeat row,
  so the replay carries it on the state. `GET /v1/checks` reports the
  progress time per run beside the stalled reading, and the web board
  renders it on the checks line. A run whose runner carries no output
  capture — the container runner — carries no progress time, and the
  reading names that, never a guess.
  Verify: bash control-plane/test.sh
- **AC3.** A run whose session stops making progress is flagged, not
  halted: the no-progress bound is a journaled knob — it rides the
  `run_started` payload the way the stall limit does (an env override over
  a default, journaled in seconds, replayed on the state), never a
  constant in the watchdog. `/v1/checks` flags a `running` run whose
  quiet-since-progress exceeds the bound — `NO_PROGRESS` on the checks
  line, beside `STALLED` — and the flag never halts the run or spends
  retry budget: the heartbeat stall limit stays the only halt trigger for
  a silent session.
  Verify: bash control-plane/test.sh
- **AC4.** The suite covers a runner that starts and stays silent: a run
  that journals `agent.start` and heartbeats only lands
  `halted:premise_undelivered` past the premise bound with the page intent
  recorded, and a run whose output stops past the no-progress bound shows
  `NO_PROGRESS` on `/v1/checks` while its heartbeat stays fresh.
  Verify: bash control-plane/test.sh

### CDT-675

- **AC1.** `agent.runnerExit` never journals `run_failed` over a named halt:
  when the replayed run state is `journal.StatusHalted` (the stop verb's halt
  row is already closed, so the `pendingEffect(EffectStop)` fence no longer
  fires), the late child exit removes the run files (pidfile, steer file) and
  returns without journaling. The halt survives; a resumed run (state
  `running`) is unaffected and its exit failures still reach `Machine.Fail`
  through the normal path. `control-plane/agent/agent.go` `runnerExit`.
- **AC2.** A deterministic regression test exists with no sleeps: it journals
  the stop verb's trail (claim, start, stop intent, stop outcome, halt) so the
  pair is CLOSED when the exit is processed, spawns a real exiting child, and
  asserts the state stays `halted:operator_halt`, zero `run_failed` rows, and
  the pidfile removed. `control-plane/agent/agent_test.go`
  `TestRunnerExitAfterOperatorHaltLeavesTheHalt`. Verify: bash
  control-plane/test.sh
- **AC3.** `bash control-plane/test.sh` exits 0 (`VERIFY exit=0`) with the
  guard in place. Verify: bash control-plane/test.sh
- **AC4.** `[process]` The broad fence over every named halt is the ruling:
  each halt is a closed, token-fenced close, and each halt path already stops
  its child — a late exit is the consequence of that stop, never an
  independent signal; the stalled-halt auto-resume (`resumesHalt`) is
  protected by the fence. Tech-lead review APPROVE, 2026-11-28.

### CDT-690

- **AC1.** A Chief-routed run whose session finishes its workflow closes
  `completed` and the node agent stops the host process. A steerable host never
  exits after its turn — Grok idles in ACP stdio and omp in RPC (matrix (b)) —
  so the close comes from the workflow's own signal, read on the supervision
  poll tick beside the CDT-671 progress reading: a captured session line that
  opens with `Orchestration complete for` (`skills/orchestrate/steps/12-wrap.md`
  § Print; the guard is `completionBannerRE` in `control-plane/agent/agent.go`,
  checked by `grep -n '^var completionBannerRE' control-plane/agent/agent.go`).
  The session text arrives through the capture seam the session id and the
  progress time ride (`BannerSource.SessionTail` in `control-plane/agent`): the
  capture decodes the visible text from each host's frames — the Grok ACP
  `agent_message_chunk`, the omp RPC `text_delta`, the Claude Code stream-json
  assistant message, and the raw line for a host that names no framing — joins
  the streamed chunks, and keeps the newest 128 completed lines. The scan is
  capped to that tail and reads no transcript; the issue id the banner names is
  not compared with the run's ticket, because the session that prints the banner
  is the signal and the run it speaks for is the run this agent supervises. The
  `run_completed` row carries `result.signal: "banner"`, the matched line, and
  `result.exit_code: 0`, lands before the process is touched, and is followed by
  the stop inside the stop grace and the removal of the run files (pidfile,
  steer file). A run whose session prints no banner keeps riding on, unchanged.
  Verify: bash control-plane/test.sh
- **AC2.** The end signal is explicit and journaled, and it is never a timeout.
  Neither leg reads a timer, a threshold, a quiet span, a stall limit, a
  no-progress bound, or a watchdog number: the success leg reads the capture's
  tail and the halt leg reads the ticket's ledger, both on the tick that already
  runs for the progress reading. A run that carries neither signal keeps riding
  on — the CDT-671 no-progress flag stays the only quiet-session signal and
  halts nothing (CDT-671 AC3), and a run whose runner carries no output capture
  (the container runner, a capture-less start) reports no tail and closes on its
  exit alone, the CDT-628 rule. The journal row is written before the process is
  touched, so a signal the machine refused — a moved lease, a stop in flight, a
  halt that landed — stops nothing and writes nothing, and the next tick reads
  the state again.
  Verify: bash control-plane/test.sh
- **AC3.** A workflow that ends in a blocking condition moves the run to the
  matching named halt, never to `completed`. The signal is the terminal
  decision-card of the run's ticket: the last card of
  `$MROOT/.claude/autopilot/<ticket>.jsonl` (SPEC-033 M13, whose writer is
  `skills/autopilot/append-card.sh`) carries `decision: "halt"` with a
  `blocking_condition` in BC1..BC8, and the supervisor journals `run_halted` with
  the named reason `workflow_halt` and the detail `bc=BC<n>` plus the card it
  read, then stops the host and removes the run files. `workflow_halt` joins the
  closed halt set (`journal.HaltReasons`) with retry budget 0
  (`run.RetryBudgets`): the verdict is the plugin's, so the takeover selection
  set stays closed, the resume gate refuses the spent budget, and reconcile
  reports the refusal. The ledger is the plugin's record and the control plane
  reads it and never writes one (docs/adr/0001 § "The narrow-interface
  boundary"); the ticket id is untrusted text that names a file, so it carries
  the writer's own shape guard (`grep -n '^var ticketRE'
  control-plane/agent/agent.go`). A halt card a later card supersedes is not the
  terminal card and halts nothing; a corrupt line is skipped, never fatal; a
  missing ledger, an unreadable one, a run with no ticket, and a halt card that
  names no blocking condition halt nothing. The halt wins: a banner on a run
  that already carries a named halt completes nothing, and the card leg is read
  first, so a session that both halted and printed the banner on one tick lands
  on the halt. Operator-visible consequence: a later run on a ticket whose
  ledger still ends in a halt card halts on its first tick, and the plugin's
  resume or reroute flow clears it by appending the next card.
  Verify: bash control-plane/test.sh
- **AC4.** The suite proves both outcomes on both steerable transports with real
  children that never exit on their own:
  `TestSuperviseBannerCompletesTheRunOverGrokACP` and
  `TestSuperviseBannerCompletesTheRunOverOmpRPC` (banner then idle → one
  `run_completed` naming the banner, state `completed`, the host pid dead, the
  run files gone, no halt and no failure) and
  `TestSuperviseTerminalHaltCardHaltsTheRunOverGrokACP` and
  `TestSuperviseTerminalHaltCardHaltsTheRunOverOmpRPC` (a ledger ending in a halt
  at BC7 → `halted:workflow_halt` with budget 0, the host pid dead, the ledger
  bytes unchanged). The guards are
  `TestSuperviseSupersededHaltCardKeepsTheRunRunning`,
  `TestWorkflowEndWritesNothingToAHaltedRun` (a banner and a halt card on a run
  that already carries a named halt write no row and signal no process),
  `TestTerminalHaltCardReading` (the terminal-card rules, the BC spellings, and a
  corrupt ledger line), `TestCompletionBannerNamesOnlyALineThatOpensWithIt`, and
  the capture's decode-and-bound suite in `control-plane/hostadapter`.
  Verify: bash control-plane/test.sh
- **AC5.** [process] The fold's closed-set scope is the halt reason and the
  graph entry, and nothing else: `workflow_halt` joins `journal.HaltReasons` with
  one entry in `run.RetryBudgets`, and
  `docs/internal/control-plane/lifecycle-graph.json` gains the
  `halted:workflow_halt` vertex and the `running-halted-workflow_halt` edge,
  which `jq '.vertices[].id' docs/internal/control-plane/lifecycle-graph.json`
  and `jq '.edges[].id' docs/internal/control-plane/lifecycle-graph.json` name.
  The loader (`control-plane/lifecycle`) and the board's run-state vertex count
  (`control-plane/chief/board_test.go`) are the gate that refuses a machine state
  the graph does not carry. No event kind, no payload, no new verb, no new run
  state beyond the named halt, and no plugin surface is added: the banner and
  the card are the plugin's writers and this fold reads them. Tech-lead review
  REQUEST-CHANGES with this section, 2026-11-28.

### CDT-695

- **AC1.** The journal is the session-id source for corrections. When
  `Chief.Correct` (`control-plane/chief/chief.go`) handles a correction whose
  request carries no `session_id`, the id MUST resolve through the run's
  journaled `agent.session` side-effect rows via the existing fold —
  `takeoverSessionID` (`control-plane/chief/takeover.go`), reused, never
  forked into a second fold: the newest row wins, the outcome payload first
  and a pending intent payload after, and the in-memory capture
  (`runRecord.Cap.SessionID()`) keeps today's first precedence. The fold MUST
  hold on both paths — the run in the chief's memory, and a run known only
  from the journal (chiefd restarted). A frame that names the session MUST
  NOT be delivered with an empty session id while the journal carries one.
  Verify: bash control-plane/test.sh
- **AC2.** A missing session id is a named refusal, not a silent frame. If no
  session id resolves — the request field empty, no in-memory capture, no
  journal row — for a host whose steer frame names the session, keyed off the
  host spec's frame-needs-session predicate (`SteerFrameNeedsSession` on the
  `hostadapter` spec table, `control-plane/hostadapter/launch.go`; the
  `frameNeedsSession` premise rule made data, never a hardcoded host list),
  `Correct` MUST refuse with `ErrNoSessionForSteer`
  (`control-plane/chief/errors.go`, a sentinel `errors.Is`-checkable), mapped
  to HTTP 409 by `statusOf` (`control-plane/chief/api.go`). The refusal text
  names the run and the host. The refusal happens before any journal write:
  no `agent.steer` intent row is appended and nothing is journaled
  delivered.
  Verify: bash control-plane/test.sh
- **AC3.** A host whose steer frame names no session is unchanged. Claude
  Code stream-json and omp RPC corrections proceed exactly as today whether
  or not a session id resolves; no new check gates them and no row changes.
  Verify: bash control-plane/test.sh
- **AC4.** An explicit request override is preserved. A request-carried
  `session_id` is used verbatim, unchanged, including when it differs from
  the journaled id.
  Verify: bash control-plane/test.sh
- **AC5.** The suite proves the journaled id rides the frame:
  `control-plane/chief/steer_test.go` sends a correction to a Grok run whose
  session id exists only in a journaled `agent.session` row — no in-memory
  record, the restarted-chief path — and asserts the encoded session/prompt
  frame carries that id in `params.sessionId`.
  Verify: bash control-plane/test.sh
- **AC6.** The suite proves the refusal is typed, mapped, and unjournaled:
  `control-plane/chief/steer_test.go` sends a correction to a Grok run with
  no resolvable session id and asserts the named error (`errors.Is`-checkable
  against `ErrNoSessionForSteer`), HTTP 409 through `statusOf`, and no
  `agent.steer` intent row in the journal.
  Verify: bash control-plane/test.sh
- **AC7.** The suite proves the pre-capture window refuses:
  `control-plane/chief/steer_test.go` sends a correction to a Grok run
  started but carrying no `agent.session` row yet — the same named 409
  refusal — never a frame with an empty session id, never a row journaled
  delivered.
  Verify: bash control-plane/test.sh
- **AC8.** [process] Live verification: against a live Grok run, a
  correction after the fix produces a new turn — the Grok log shows
  `handle_prompt` for the journaled session id, and no empty-sessionId frame
  appears. Live-verified once at acceptance; not part of CI. Needs the live
  Grok credential (the CDT-679 live-proof precedent).

### CDT-680

- **AC1.** The takeover selection fixtures are independent of wall-clock
  aging: `control-plane/chief/takeover_test.go`
  `TestTakeoverSetSelection` pins a fixture stall limit a scheduler delay
  cannot cross — `600` s, the CDT-656 precedent of pinning the wide limit
  in the racing test (`TestTakeoverScanLeavesALiveLeaseAlone` is the
  in-file precedent), never in `newEngine`, whose `1` s pin stays because
  the `takeoverClock(+30 s)` fixtures need a lease stale at +30 s — and
  anchors its scan clock base before it seeds the fixtures: the
  expired-clock reading rides an offset past the pinned limit and the
  live-clock reading rides the fixture heartbeat instant, so the live
  lease age is non-positive and the expired age exceeds the pinned limit
  by construction, whatever the Go scheduler does between the seed writes
  and the scan. The expired/live distinction is carried by the injected
  `Chief.Now` clock alone.
  Verify: bash control-plane/test.sh
- **AC2.** No takeover semantics change: the selection set, the lease
  gate, and every other takeover fixture and executor test are untouched —
  the change is confined to the one racing test's limit and clock, and the
  comment seams that describe the old `1` s live-window shape (the
  `takeoverClock` doc and the test's fixture comment) name the
  pinned-limit rule instead.
  Verify: bash control-plane/test.sh
- **AC3.** `[process]` The chief suite is deterministic under load:
  repeated runs of the takeover selection test (e.g. `go test
  ./control-plane/chief -run TestTakeoverSetSelection -count=10`) and
  full chief-suite runs pass with no scheduling-dependent failure at a
  fixed HEAD.

### CDT-719

- **AC1.** A halt card older than the run's attempt boundary does not halt
  the run. The halt leg counts a terminal halt card only if the run's current
  attempt wrote it: the card's `ts` — the writer's UTC RFC3339 second stamp,
  parsed with `journal.ParseTS` — is at or after the run's attempt boundary,
  the `run_started` row's ts, carried on `journal.State` from the replay (a
  new state field) and reset by `run_resumed`, so a resumed run's earlier
  stint card cannot halt its continuation. The card's `run_id` is not
  compared: the card writer's run id (`orchestrate-<ticket>-<epoch>`,
  `skills/autopilot/append-card.sh`) names the plugin session, not the
  control-plane run, so the two namespaces cannot be matched without new
  plumbing across the plugin boundary. Proof: the `control-plane/agent` test
  whose ledger ends with a halt card stamped before the run's start ts halts
  nothing (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC2.** A halt card the current attempt wrote still halts: a card at or
  after the boundary halts `halted:workflow_halt` with the named BC, the
  CDT-690 AC3 behaviour unchanged —
  `TestSuperviseTerminalHaltCardHaltsTheRunOverGrokACP` and its omp twin stay
  green. Proof: the same suite's after-the-boundary halt-card test
  (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC3.** A halt card whose `ts` is absent or unparseable fails closed: it
  counts as the current attempt's card and halts. The scoping guard
  differentiates old attempts; it never swallows an explicit verdict, so a
  hand-written halt card that names no ts halts a fresh run too — the
  operator's deliberate act. No other fail-safe reading changes: a missing or
  unreadable ledger, a corrupt line, a halt card that names no blocking
  condition, and a later non-halt card that supersedes a halt keep the
  CDT-690 AC3 reading.
  Verify: bash control-plane/test.sh
- **AC4.** A retry continues: the retry verb's new run (its own run id and
  journal, `control-plane/chief` `RetryRequest`) reads no card from a prior
  attempt, so a run halted at a BC is retryable through the control plane.
  Proof: the agent-suite test that starts a run whose ticket ledger ends in
  a pre-boundary halt card and asserts the run survives its first
  supervision ticks with no `run_halted: workflow_halt` row
  (`control-plane/agent/agent_test.go`). The live record is the CDT-716
  retry after this fix lands: the new attempt starts and passes
  scope-confirm.  
  Verify: bash control-plane/test.sh

### CDT-721-C1

- **AC1.** A halt releases the stopped session's spawn slots. Every close
  that stops the host process through `agent.stopQuiet` — `haltWorkflow`, the
  handshake, premise, watchdog, banner, and shutdown legs — runs the host's
  spawn-tripwire release after the runner process is gone: the host hook
  `~/.claude/hooks/spawn-tripwire.sh` with the `stop` verb and the captured
  session id as the hook's own stdin JSON (`{"sessionId": …}`, no positional
  id). The id is the CDT-661 capture reading (`Agent.capturedID`), so a run
  whose host never named an id releases nothing. Proof:
  `TestStopQuietReleasesTripwireForTheHaltedSession`
  (`control-plane/agent/agent_test.go`) names the verb, the payload, and the
  child's death at release time.  
  Verify: bash control-plane/test.sh
- **AC2.** The release prunes the halted session and nothing else. The
  ledger is the host's record: the agent calls the hook and edits no file of
  its own, and the hook's `stop` verb drops only the rows of that session
  id. Proof against the real host hook on a seeded ledger
  (`SPAWN_TRIPWIRE_STATE_DIR`): the halted session's rows are gone and every
  live session's row survives
  (`TestTripwireReleasePrunesOnlyTheHaltedSessionRows`; skipped where the
  host carries no hook).  
  Verify: bash control-plane/test.sh
- **AC3.** The release is fail-open. A missing hook, an unresolvable home,
  an empty session id, and a failed exec are all silence: no spawn is ever
  denied and no halt outcome changes because of the release. Proof:
  `TestTripwireReleaseFailureLeavesTheHaltUnchanged` (the hook exits 1, the
  run still lands `halted:workflow_halt`) and
  `TestTripwireReleaseIsANoOpWithNoIDAndNoHook`.  
  Verify: bash control-plane/test.sh
- **AC4.** The proofs are in the node-agent suite: the halt that releases
  the rows, the live rows that survive, and the fail-open pair
  (`control-plane/agent/agent_test.go`), with the release seam injected
  through `Agent.Tripwire` (`nil` = disabled) and the hook path through
  `DEVTEAM_TRIPWIRE_HOOK`.  
  Verify: bash control-plane/test.sh

### CDT-721-C4

- **AC1.** The per-host run limit is operator config: the Model-map layers
  carry it as a top-level `host_run_limit` object (key: a host name, value:
  an integer ≥ 1), read with the layer precedence local > repo > global and
  the same fail-closed cap-parse rule as `model_slots`. Absent everywhere,
  the shipped defaults stand: one concurrent run for `grok` and
  `claude-code`; every other host (omp included) is unbounded until an
  operator names a row. Proofs: `TestDefaultHostCapsNameGrokAndClaudeCode`
  and `TestHostCapReadsTheMapLayers` (`control-plane/queue/queue_test.go`).  
  Verify: bash control-plane/test.sh
- **AC2.** A run over the limit stays queued in the C5 queue: the admission
  gate refuses its grant, the run keeps its claim and start rows (a start
  verb's journal proof is answered), spawns nothing, and reads as a
  `waiting` slot in `queue.Slots`. It heartbeats its lease on every poll
  tick — the takeover scan never selects a live waiter — and starts when a
  slot frees. Proofs:
  `TestAdmissionQueuesSecondRunAndStartsItWhenTheSlotFrees`
  (`control-plane/agent/agent_test.go`) and
  `TestHostCapIsPerHostAndIndependent` (`control-plane/queue/queue_test.go`).  
  Verify: bash control-plane/test.sh
- **AC3.** The two-run scenario is a Go test: with the shipped limit of 1
  on `grok`, run A spawns; run B claims and stays unspawned (no runner pid,
  no process, a waiting slot); A completes; B's wait closes granted true and
  B spawns and completes with no pending effect. Proof:
  `TestAdmissionQueuesSecondRunAndStartsItWhenTheSlotFrees`
  (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC4.** A run that leaves the running set frees its host slot. The
  supervisor releases before every terminal write — `run_completed` and
  `run_failed` release the lease in their own transactions, and the queue
  rows are side-effect rows, legal from running only, so the release lands
  before them (the fold order is asserted) — and before every halt write:
  the workflow, handshake, premise, and operator-halt legs release the slot
  ahead of the halt row. A queued run is stoppable: its stop halts it and
  closes its open wait pair granted false, released true. Release failures
  are silence and change no halt outcome (the C1 fail-open precedent); a
  stalled halt and the M8 exits write no release row and the takeover's
  replay-grant recovers their ledger state. Proofs: the fold-order
  assertion in `TestAdmissionQueuesSecondRunAndStartsItWhenTheSlotFrees`,
  `TestStoppedRunningRunFreesTheHostSlot`,
  `TestStopOfQueuedRunClosesTheWaitReleased`, and
  `TestAdmissionReleaseFailureLeavesTheHaltUnchanged`.  
  Verify: bash control-plane/test.sh
- **AC5.** An invalid or absent `host_run_limit` fails safe per the queue's
  cap-parse rule (`control-plane/queue/caps.go`): a value that is not an
  integer ≥ 1 is an `ErrConfig` the queue fails closed on — never
  unbounded, never a best-effort guess, and a junk value in one layer
  refuses the read without falling through to a lower layer. The absent
  case is the shipped default, never unbounded for a capped host.
  `Queue.Preflight` is the pre-claim read of that rule: a refused config
  lands no journal row. Proofs: `TestHostRunLimitFailsClosed`
  (`control-plane/queue/queue_test.go`) and
  `TestPreflightRefusesBeforeAnyJournalRow`
  (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC6.** The limit is a per-host constant, shaped by nothing else: the
  host cap keys on the host name, counts the held runners on that host, and
  enforces independently of the node concurrency cap and the model cap —
  the three caps bind separately and a cap on one host never binds another.
  No per-model or per-ticket shaping rides it (CDT-629 territory). One slot
  is one runner and the runner identity is the run id, stable across a
  takeover re-spawn, which re-derives its held grant and records no second
  grant row. Proofs: `TestHostCapIsPerHostAndIndependent`,
  `TestAdmissionAdmitsASecondHostIndependently`, and
  `TestTakeoverRespawnReDerivesTheHeldGrant`.  
  Verify: bash control-plane/test.sh
- **AC7.** `control-plane/VERSION` bumps with this capability: the file
  reads `0.8.0` — a minor, the line's own precedent for a shipped feature
  (0.3.0, 0.4.0, 0.5.0, 0.6.0, 0.7.0). Proof: `control-plane/VERSION` with
  the suite green.  
  Verify: bash control-plane/test.sh

### CDT-721-C5

- **AC1.** The board shows a run the C4 admission gate queued on host
  capacity as waiting for a spawn slot. The served board payload carries
  `slot: "waiting"` and `slot_host`, and the page reads
  "Waiting · spawn slot on \<host\>" on the badge, the inbox kind, and
  the Queue fact (`#\<pos\> waiting · slot on \<host\>` when a queue
  position rides; a payload with no host falls closed to "Waiting ·
  spawn slot"). The journal state stays `running` through the wait (C4
  AC2), so the `r.slot === "waiting"` fold in `runStateKey` outranks it:
  a starved run never reads as plain "running". When the wait closes and
  the slot flips to `held`, the fold falls through and the row reads
  running again — the clearing needs no client-side timer. Proof:
  `TestTheBoardPayloadNamesTheWaitingSpawnSlot`
  (`control-plane/chief/board_test.go`) and
  `TestTheBoardShowsTheWaitingForASpawnSlotState`
  (`control-plane/cmd/chiefd/web_test.go`).  
  Verify: bash control-plane/test.sh
- **AC2.** The waiting state is its own state in every state table,
  never a relabeled existing one. The `waiting` state key carries its
  own color token `--st-waiting` (light `#A16207`, dark `#F59E0B`) read
  through the shared `[data-state="waiting"] { --st: … }` rule,
  distinct from `new` ("Queued", the gray `--st-new`), `claimed` and
  `running` (the blues `--st-claimed`/`--st-running`), `stalled` (the
  orange `--st-stalled`), `halted`, `stopped`, `failed`, and
  `completed`. It owns a kanban column (in `KANBAN_ORDER` between
  `claimed` and `running`, headed "Waiting", with its own empty-column
  note) and an inbox rank (in `STATE_ORDER` between `stopped` and
  `running`). A starved run needs nothing but time: the needs-you set
  keeps its closed set (`halted`, `stalled`, `failed`), so `waiting`
  never pages the operator, and the stalled fold keeps precedence by
  fold order. Proof: the token, column, rank, and closed-set pins in
  `TestTheBoardShowsTheWaitingForASpawnSlotState`.  
  Verify: bash control-plane/test.sh
- **AC3.** The payload contract is proved on the served document: with
  a `host_run_limit` of 1 on `grok`, the limit-blocked run's
  `GET /v1/runs` row carries `slot: "waiting"` and `slot_host: "grok"`
  and the admitted run's row carries `slot: "held"` with no
  `slot_host` key at all. Proof:
  `TestTheBoardPayloadNamesTheWaitingSpawnSlot` decodes the served
  JSON (`control-plane/chief/board_test.go`). The render leg is proved
  headlessly on the shipped page source: the fold, the reading
  constant, the state tables, and the token pair in both theme blocks
  are pinned in `TestTheBoardShowsTheWaitingForASpawnSlotState`; pixel
  contrast, hover and focus behavior, and the fold executing in a real
  browser DOM are not browser-proved.  
  Verify: bash control-plane/test.sh
- **AC4.** The change is confined to the chiefd web surface and the
  board's payload builder: `RunStatus.SlotHost` and the `slotState`
  fold in `control-plane/chief/chief.go`, and the web assets the
  surface serves (`control-plane/cmd/chiefd/web/app.js`,
  `control-plane/cmd/chiefd/web/style.css`, with the proofs in
  `control-plane/cmd/chiefd/web_test.go`). The ticket's "index.html"
  letter is read as this web surface: the CDT-697 page keeps its state
  vocabulary in `app.js` and `style.css`, and `index.html` is static
  markup the board renders into, unchanged. No new endpoint, journal
  kind, lifecycle vertex, `queue/` change, or plugin surface. Proof:
  the C5 commit's `git show --stat` names only these files.  
  Verify: bash control-plane/test.sh

### CDT-731

- **AC1.** A halt card at or after the run's attempt boundary moves the run
  `running` → `halted:workflow_halt` within one heartbeat interval of the
  card landing, and the host session stays open. The halt leg reads the
  terminal card on the supervision poll tick it already runs (the CDT-690
  AC2 tick), journals `run_halted` with the named BC, and neither stops the
  host process nor removes the run files — the supervision loop stays
  resident and keeps heartbeating the parked run. The read is scoped to the
  run's ticket ledger and its nested child ledgers: every
  `$MROOT/.claude/autopilot/<ticket>.jsonl` file and every
  `$MROOT/.claude/autopilot/<ticket>-*.jsonl` file — the epic walker's
  children (`CDT-716-C3.jsonl` under `CDT-716`) — never the whole directory.
  The newest card at or after the boundary across that set is the terminal
  card: a halt with a named BC halts, and a later non-halt card in any file
  of the set supersedes it. A halt card outside the set halts nothing — the
  CDT-714 BC6 card at `2026-12-02T03:50:39Z` must not halt `CDT-716-r3`,
  which started at `03:50:23Z`. The read keeps the CDT-719 guards: the
  boundary scoping, the fail-closed stamp rule, the closed BC set, and the
  corrupt-line skip. The ledger stays the plugin's record the control plane
  reads and never writes (docs/adr/0001 § "The narrow-interface boundary").
  Proofs: the agent-suite tests that append a halt card into a nested child
  ledger mid-run and assert the halt within one tick with the host process
  alive, the run files present, and the heartbeats continuing
  (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC2.** A parked run stays parked while the set's terminal card is a
  halt — CDT-751 AC2 names the one re-read that moves a parked run back, a
  later card that stops the terminal card from being a halt, and nothing
  else un-parks it. After the halt lands, continued
  heartbeat, stint, and `run_progress` rows from the still-open session keep
  landing and move nothing but their own readings: the state stays
  `halted:workflow_halt`, the halt row is not reset, and the board's
  "Needs you" classification is not suppressed. The fold accepts heartbeat,
  stint, and `run_progress` from `halted:workflow_halt` — the heartbeat
  refreshes the liveness reading, the stint and the progress row move their
  own fields — and refuses them from every other halt, unchanged.
  `GET /v1/runs` still reports `halted:workflow_halt` with a fresh
  heartbeat after N heartbeats and M progress rows land, and the
  reconciler's spent-budget fold exempts the parked run: the run is never
  moved to `failed` while it waits. Proofs: the agent-suite tests that let
  a parked run take heartbeats and progress rows across several ticks
  (`control-plane/agent/agent_test.go`) and the replay test that folds
  them from the parked state
  (`control-plane/journal/replay_test.go`).  
  Verify: bash control-plane/test.sh
- **AC3.** A correction resumes before it steers. `POST
  /v1/runs/{run}/corrections` on a run in `halted:workflow_halt` journals
  `run_resumed` (reason `workflow_halt`) first, then delivers the steer
  frame — the CDT-679 AC1 journal-first order. The resume spends no retry
  budget: `workflow_halt` stays a budget-0 reason (`run.RetryBudgets`
  unchanged), the replay's resume refusal excepts `workflow_halt` from the
  `Remaining < 1` check, and a resumed run that lands a later halt card at
  or after the boundary the resume row opened halts again with
  `retry_remaining` 0 — the budget governs automatic resume, never the
  operator's correction, so a halt–resume–halt cycle replays cleanly. The
  resumed run keeps its host slot (the card-halt leg never released it; that
  slot hold is amended — every halt now releases its slot and the resume
  re-acquires through the admission gate, `SPEC-068 ### CDT-920` AC5, CDT-920)
  and
  its resident supervision loop, which resumes reading cards against the
  new boundary. Proofs: the steer-suite tests that correct a parked run and
  assert the row order — `run_resumed` before the steer intent
  (`control-plane/chief/steer_test.go`) — and the replay test for the
  repeated cycle (`control-plane/journal/replay_test.go`).  
  Verify: bash control-plane/test.sh
- **AC4.** The board asks the question the card wrote. The `run_halted`
  row carries the card's gate and a bounded rationale beside the BC, and
  the web UI groups the halted run under "Needs you" (the fold is
  unchanged) and words the workflow-halt reading from the card — the gate
  and the rationale the session is waiting on — instead of the static
  sentence. An approval-wait card (decision halt, BC1 or BC3, rationale
  opening with the `approval-wait:` prefix — the SPEC-033 M9a re-mint is
  plugin-side and untouched) reads "waiting for your answer". The CDT-716
  live stream reflects the halt and the resume: both journal rows reach
  the run stream and the board without a reload
  (SPEC-047's stream contract, unchanged). Proofs: the served-payload and
  headless-render tests for the question wording and the approval-wait
  reading (`control-plane/cmd/chiefd/web_test.go`) and the stream test
  that asserts both rows on the run stream
  (`control-plane/chief/stream_test.go`).  
  Verify: bash control-plane/test.sh
- **AC5.** The integration proof: a genuine halt card — appended by
  `skills/autopilot/append-card.sh`, the ledger's only writer, decision
  halt with a named BC, stamped at or after the attempt boundary — lands
  mid-run against a live run with an active attempt and an open session
  (no exit, no stall): `GET /v1/runs` reports `halted:workflow_halt` within
  the AC1 bound, a correction moves the run back to `running`, and the
  session continues. Proofs: the end-to-end test that grows the run through
  the chief's own route path, appends the card mid-run, and reads the
  states back off `GET /v1/runs`
  (`control-plane/chief/e2e_test.go`).  
  Verify: bash control-plane/test.sh
- **AC6.** A halt card stamped before the current attempt's boundary halts
  nothing — CDT-719 AC1 unchanged, now across the scoped set: a card in a
  nested child ledger older than the boundary is excluded by the same rule,
  and a fresh run whose scoped set holds only pre-boundary cards survives
  its first supervision ticks. Proofs: the CDT-719 after-the-boundary and
  pre-boundary tests extended to a nested child ledger
  (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC7.** The operator can close a parked run. `chief.Stop` is valid from
  `halted:workflow_halt`: the stop verb stops the live host session (the
  CDT-660 signal path), lands `halted:operator_halt`, and releases the
  host slot — the resident supervision loop ends on the close. The stop of
  a run in any other named halt stays refused (SPEC-045 M4, unchanged
  elsewhere; amended by `SPEC-068 ### CDT-920` AC6 — stop is valid from every
  non-terminal state, CDT-920), and Retry from `halted:workflow_halt` keeps its budget-0
  refusal shape: the recovery path for the parked run is the correction's
  resume (AC3). `SPEC-068 ### CDT-921` AC2/AC5 amends the replay assumption
  for this recovery surface: Stop and Suspend on a replay-failing run use
  their raw writes, and the first watch pass halts such a run once as
  `journal_inconsistent` with a budget of 0 and a detail naming the replay
  error. Proofs: the actions-suite tests that stop a parked run and
  assert the close, the refusal shapes from the other halts, and the
  resident loop's exit (`control-plane/chief/actions_test.go`).  
  Verify: bash control-plane/test.sh

### CDT-751

- **AC1.** A same-tick override never parks. A ledger set whose terminal
  card is a non-halt card stamped at the same `ts` as the halt it answers —
  the halt card appended first and the override card after it in the same
  file, both present before the halt leg's first read — never moves the run
  out of `running`: AC5's equal-`ts` order makes the later card the
  terminal one, and a non-halt terminal card parks nothing. The run stays
  `running` across at least two supervision ticks, and the guards are
  unchanged — the attempt boundary (CDT-719), the closed BC set, the
  corrupt-line skip, and the fail-closed stamp rule. Proofs: the
  agent-suite tests that pre-write the halt-then-override pair at one
  second stamp in the ticket's ledger and hold the run `running` across
  two ticks (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC2.** A later override clears a parked run. A run parked
  `halted:workflow_halt` whose terminal card later stops being a halt —
  the override card lands after the park — returns to `running` within one
  heartbeat interval of the override card landing: the supervision loop's
  poll tick re-reads the terminal card from the parked state, finds no
  halt, and journals `run_resumed` (reason `workflow_halt`, budget 0 —
  CDT-731 AC3's closed vocabulary) before the loop reads against the
  resume row's fresh boundary. The parked session's heartbeat, stint, and
  `run_progress` rows still move only their own fields (CDT-731 AC2,
  unchanged): heartbeats and progress never un-park — only the re-read
  that no longer yields a terminal halt moves the state. The host session,
  its run files, and the held slot carry through the clear, and the board
  and the live run stream reflect the resume from the `run_resumed` row
  without a reload (SPEC-047's stream contract, unchanged). Proofs: the
  agent-suite tests that park a run on a genuine card, append the override
  mid-run, and assert the resume within a tick with the host process alive
  and no second session (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC3.** A child halt the epic answered does not park the parent. A
  nested child ledger's halt card that a later non-halt card in the ledger
  set supersedes — the CDT-715 shape: the child's `ship-choice` halt and
  the driver-override merge at the same `ts` — never moves the epic run
  whose ledger set contains the child ledger. "Answered" is mechanical: a
  later non-halt card anywhere in the set (own ledger or child) supersedes
  the halt, past it by time and at equal `ts` by AC5's order. Proofs: the
  agent-suite tests that append the child's halt card and the epic's
  override card at one second stamp and hold the epic run `running`
  (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC4.** A genuine halt still parks. A halt card at a named BC at or
  after the attempt boundary, with no later card in the ledger set, moves
  the run `running` → `halted:workflow_halt` within one heartbeat interval,
  and the run stays parked while the terminal card stands: the host session
  alive, the slot held, the supervision loop resident, the board groups
  under "Needs you" with the card's gate and rationale wording, the
  correction resumes, and the operator stop closes (CDT-731 AC1–AC7,
  intact). Proofs: the CDT-731 park and close tests re-run against the
  amended leg (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC5.** The equal-`ts` order is deterministic across the ledger set.
  (a) Cards of one file at equal `ts` order by append order — line order
  decides. (b) Cards of different files of the set at equal `ts` order by a
  defined set order, not the directory read's incidental order: the child
  ledgers read first in lexicographic name order and the ticket's own
  ledger read last — the epic's own file is the driver's verdict, so its
  card wins an equal-`ts` tie over a child's. The last card read stands as
  the terminal one. (c) A card whose stamp cannot parse keeps the CDT-719
  fail-closed win over any readable stamp. Pinned by unit tests on the
  reading function itself — `terminalHaltCard` over fixture ledgers — not
  only end-to-end state assertions
  (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC6.** The clear spends no budget and is visible. A run cleared by AC2
  or AC3 journals `run_resumed` at budget 0 — `run.RetryBudgets` unchanged,
  no `run_halted` row follows the clear, and the resume row is the same
  closed kind the correction's resume uses (CDT-731 AC3), so the board and
  the live run stream carry the state change without a reload. Proofs: the
  agent-suite tests that count the halt rows and the budget around a clear
  (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC7.** The boundary is unchanged. Nothing reads cards written before
  the current attempt's boundary (CDT-719 AC1, extended by CDT-731 AC6): a
  pre-boundary halt with a pre-boundary override halts nothing; a
  pre-boundary halt with a post-boundary override halts nothing; a
  post-boundary halt with no later card halts (AC4). A card stamped exactly
  at the boundary counts as this attempt's. Proofs: the CDT-719 boundary
  tests extended to the override pairs
  (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC8.** The discipline holds. The control plane never writes the ledger
  (docs/adr/0001 § "The narrow-interface boundary"); the card schema
  (SPEC-033 M13) is untouched; there is no new Surface, no lifecycle-graph
  vertex, no new journal kind, and no plugin-side change. The clear rides
  the existing supervision cadence: the resume lands on the poll tick
  (`pollInterval`), ahead of any takeover or reconcile action — the parked
  run's loop keeps heartbeating its lease, so the takeover never selects
  the run the ledger already cleared. Proofs: the AC2 suite's assertions
  that the clear lands within one tick with the session and the pid
  unchanged (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh

### CDT-805

  CDT-805 scopes the fix for the 2026-12-10T13:58:32Z incident: CDT-785 and
  CDT-789 ran in parallel on Grok. When CDT-789 finished, chiefd wrote
  `run_completed` for **both** runs in the same second, both rows carrying the
  same evidence — `{"exit_code":0,"matched":"Orchestration complete for
  CDT-789","signal":"banner"}` — so CDT-785's captured tail carried CDT-789's
  banner line and the banner leg matched it. chiefd then shut the CDT-785
  session down mid-turn (`turn_ended outcome=cancelled trigger=shutdown`) and
  released its slot; `completed` is terminal, so the retry refused the run and
  the driver had to re-route the ticket as CDT-785-r2.

  The root cause has two legs, both in `control-plane/agent/agent.go` and its
  caller seam:

  1. **The banner contract never compared the ticket.** The CDT-690 AC2 text
     (spec and the `completionBannerRE` comment block) says the banner "is not
     compared with the run's ticket" — the session printing the banner is the
     whole signal. That non-comparison is the CDT-805 defect: a session's
     visible text can carry another run's banner line (quoted, echoed, or
     summarised) without that run having finished.
  2. **The captured tail is shared, so the wrong session's text reaches the
     wrong sink.** One `chiefd` process builds one `*agent.Agent`
     (`chief.New(eng, a, …)` in `cmd/chiefd/main.go`), and
     `hostadapter.Client.Supervise` overwrites `c.A.Runner` with each start's
     `agent.Native{Stdout: sessionOut}` (`adapter.go:48`). The banner leg reads
     `a.capturedTail()` through that one shared field, so every live
     supervision loop reads the tail of the run that started last — run B's
     banner line lands in run A's completion sink even when run A's own
     capture never carried it. The per-run `hostadapter.Capture` exists (one
     per `Adapter.Start`, keyed in the adapter's `runs` map), but the agent
     cannot reach its own run's capture through the shared field.

  The fix therefore requires both legs: the banner must name the run's ticket,
  and the tail the banner leg reads must be the run's own capture — each
  supervised run's runner/capture state is per-run, with no shared field the
  next start overwrites.

  The note lost right after CDT-789's routing (2026-12-10
  08:22Z, `delivered: at the next step boundary`, absent from the session's
  chat history) is CDT-777's evidence and stays out of this scope.

- **AC1.** A completion banner completes only the run whose session printed
    it, and only when the banner names that run's ticket. The banner leg
    matches the captured line `Orchestration complete for <ticket>` — the
    issue id after the fixed words equals the run's ticket exactly (the run's
    ticket is `st.Ticket` in `workflowEnd`,
    `control-plane/agent/agent.go`). The CDT-690 AC2 sentence "the issue id
    the banner names is not compared with the run's ticket" is amended (the
    non-comparison sentence lives in the AC2-labelled comment block at
    `completionBannerRE`, `agent.go`): that non-comparison is the CDT-805
    defect. A banner line that names another ticket — quoted, echoed, or
    summarised anywhere in the session's visible text — is not this run's
    end signal: the run keeps riding on unchanged
    (CDT-690 AC1's close rule in every other respect), journals no
    `run_completed` row, and its host process is untouched. A run that
    completes keeps the CDT-690 AC1 payload (`result.signal: "banner"`, the
    matched line, `result.exit_code: 0`) with the matched line now the run's
    own banner.  
  Verify: bash control-plane/test.sh
- **AC2.** The two-run regression test exists with no sleeps, in both start
    orders: one suite supervises two runs whose sessions are separate
    captures — first the order of the incident (run B starts after run A,
    then one session prints its banner `Orchestration complete for <its
    ticket>` while the other run's output carries a banner line that names a
    different ticket), then the reverse order (run A starts after run B). The
    test asserts exactly one `run_completed` row in each order: the
    banner-printing run closes `completed`, and the other run stays
    `running` with its host process alive and its session untouched — no
    stop, no cancel, no slot release, no halt row. The reverse order also
    proves the fix against the shared-seam failure shape: the run that
    started first still reads its own tail after the second run starts.  
  Verify: bash control-plane/test.sh
- **AC3.** The banner scan's source is this run's own captured tail, and
    the scan reads nothing a sibling run can influence: each supervised
    run's runner/capture state is per-run — the run's own
    `hostadapter.Capture` (one capture per `Adapter.Start`, the CDT-690 AC2
    cap unchanged) is reachable for that run alone, with no shared
    runner/capture field the next start overwrites (the
    `Client.Supervise`-writes-`c.A.Runner` shape is gone or no longer feeds
    the banner leg). The scan reads no project session folder, never the
    newest session in a folder (the shape the driver's watcher once had),
    and no transcript file. The ticket-name pin rides the completion-banner
    reading itself, pinned by unit tests beside
    `TestCompletionBannerNamesOnlyALineThatOpensWithIt` in
    `control-plane/agent/agent_test.go`: a banner for another ticket, a
    banner line with trailing text, and a banner quoted inside a longer line
    match nothing; the run's own banner line, newest wins, still matches. No
    new journal kind, no lifecycle-graph vertex, no new Surface, and no
    plugin-side change: the banner line contract
    (`skills/orchestrate/steps/12-wrap.md` § Print) already prints exactly
    `Orchestration complete for <ISSUE-ID>`, so the plugin is untouched.  
  Verify: bash control-plane/test.sh

### CDT-760

  CDT-760 scopes the fix for the 2026-12-04 reboot test: run CDT-753 was
  `running` on Grok (session `01a24124-…`). After the reboot chiefd started
  on its own at the same version and the node agent took the run over
  (stint 2, reason `takeover`) — both good. The takeover then resumed
  through `grok -p --output-format json --resume 01a24124-…`
  (`control-plane/hostadapter/launch.go`, the Grok `resumeSpec.ByID`
  route), and the node agent's runner sent the ACP handshake frames
  (`initialize`, then `session/new`) and waited 30 s
  (`DefaultPremiseSessionWait`) for a `session/new` answer. Headless `-p`
  mode does not speak ACP stdio, so no answer came: the run went to
  `halted:handshake_failed` and the slot was released. A Grok run therefore
  cannot survive a reboot or an agent restart today.

  The root cause is a transport mismatch inside one spawn: the resume
  route composes the host's headless resume argv (`-p … --resume <id>`)
  with the host's ACP client handshake. The launch route
  (`LaunchArgs`: `grok agent --always-approve stdio`) and its handshake
  agree on one transport; the Grok resume route does not — and it drops
  `--always-approve` besides, so even with the handshake removed the
  headless resume would block on an approval prompt. The headless route is
  also not steerable (the single-turn `-p` route has no mid-run injection
  surface, matrix (b)), so a resume that landed there would hand back a
  session the run cannot steer. Removing the handshake alone is therefore
  not a valid fix.

  The fix: a Grok resume rides one transport — the ACP transport the
  launch and steer route already ride. The resume either loads the
  captured session over ACP (`session/load` with the captured session id,
  or Grok's equivalent) or, when Grok's ACP names no load method, opens a
  new ACP session whose first prompt resumes the run's workflow from its
  on-disk state. The handshake reads the session id from the frame the
  route actually answers. The takeover's machine side is unchanged
  (CDT-661 AC3's resume-from-journal path, the newest-row session id); only
  the invocation and its handshake change.

- **AC1.** One transport for a Grok takeover resume. The takeover of a
    Grok run with a captured session id re-spawns the run through one
    launch argv and one handshake that agree: the argv is the ACP launch
    route — `grok agent --always-approve stdio`, `--always-approve` not
    dropped — and the handshake frames are the frames that argv's
    transport answers. The incident shape is refused by construction: no
    route composes the headless `-p` resume argv with the ACP handshake
    frames, and no Grok resume ships an argv and a handshake that speak
    different transports. The resume loads the captured session over ACP
    (`session/load` with the captured id, or Grok's equivalent — decided
    by AC3's probe) or, when no load method exists, opens a new ACP
    session (`session/new`) whose first prompt resumes the run's workflow
    from its on-disk state (the run's journaled premise row per CDT-665
    M16 is the resume prompt's source). Grok's `Continue` and `Fork`
    resume requests refuse with caller-visible matrix refusals that name
    the ACP transport (`acpResumeSpawn`) — the headless shapes are gone
    with the argv. The fallback's first prompt rides the run's premise
    pair: a takeover whose premise pair has closed opens the new session
    with no first prompt — latent while the load method is confirmed,
    because the fallback never rides today (recorded note, CDT-807 AC5).
    Proofs: hostadapter tests that a
    Grok resume produces the ACP launch argv and the matching handshake,
    and that no hostadapter route can produce a mixed-transport spawn
    (`control-plane/hostadapter/hostadapter_test.go`).  
  Verify: bash control-plane/test.sh
- **AC2.** The resumed session is steerable and capture-named. A
    takeover-resumed Grok run steers and completes like a started one: the
    capture reads the session id from the frame its transport answers —
    the `session/load` response when the captured session is loaded, the
    `session/new` response when the AC1 fallback opens a new session —
    the steer frame rides the ACP `session/prompt` route at the next step
    boundary (P-GK-CTR-3c, unchanged), and a steer into the resumed run is
    delivered, never refused for want of a steerable route. When the
    fallback opened a new session, the new session id is journaled as the
    run's host session id, so a second takeover resumes the newest id
    (`takeoverSessionID`'s newest-row rule, unchanged). Proofs:
    hostadapter tests that steer through a resumed Grok runner and read
    its capture
    (`control-plane/hostadapter/hostadapter_test.go`).  
  Verify: bash control-plane/test.sh
- **AC3.** The probe decides, the code fails closed. Whether Grok's ACP
    implements `session/load` (or an equivalent) is verified by a live
    probe before the route ships; the probe's verdict is recorded in
    `control-plane/hostadapter/matrix.go`'s Grok CapResume cell with the
    probe id and date. When the method is present, the resume uses it
    with the captured session id; when it is absent — or the probe cannot
    confirm it — the resume lands AC1's fallback, never an assumed
    handshake. The shipped route and the recorded cell verdict cannot
    disagree: unit pins assert the route follows the cell
    (`control-plane/hostadapter/hostadapter_test.go`). The matrix AC-4
    Grok entry is amended to name the ACP resume route in place of the
    headless one.  
  Verify: bash control-plane/test.sh
- **AC4.** Live probe: a takeover of a live Grok run resumes with
    steering working. Kill the node agent during a running Grok session,
    let chiefd start (or restart it) and take the run over (stint 2,
    reason `takeover`): the run returns to `running` on the ACP transport,
    the session continues its workflow, and a steer lands at the next
    step boundary. The probe's outcome — load method chosen or fallback
    taken, session id continuity, steering delivery — is recorded in
    `control-plane/hostadapter/matrix.go`'s Grok CapResume cell. The
    CDT-715 ghost slot held after the same reboot is CDT-751's subject and
    stays out of this scope. (Live evidence, no single proving test file —
    the unit-provable halves ride AC1–AC3.)

### CDT-808

  CDT-808 scopes three flakes. The operator widened the ticket mid-run
  (2026-12-12) from one to the three flaky failures that bit the
  v2.9.19–v2.9.22 ship window; each is fixed at its root cause, never by
  raising a timeout.

  **Flake 1** — CI run 48731109422, attempt 1 (2026-12-11T06:49:45Z, the
  v2.9.19 release commit `c68e51fc`, the G-02
  `golang:1.27-bookworm@sha256:4fa7c968…` job):

  > --- FAIL: TestSuperviseChildLedgerHaltAnsweredByTheEpicAtOneStampNeverParksTheRun (15.04s)
  >     agent_test.go:3269: timed out waiting for 2 heartbeats past the mark

  Attempt 2 on the same SHA passed with no code change, and the test did
  not fail in the 15 smoke runs before this one.

  The failure line is not a park-verdict assertion. It is
  `assertNeverParks`'s liveness clock — `ticksPast(t, 2)` — timing out: the
  run reached `running`, but the supervision loop's heartbeat rows stopped
  advancing, so the never-parks verdict the test exists to check was never
  evaluated. The race is in the proof's clock, not the park mechanic. The
  never-parks window rides the heartbeat leg of the shared serial
  supervision loop — a beat every `clamp(limit/2, 250ms, 30s)` = 500 ms at
  the fixture's 1 s `DEVTEAM_STALL_LIMIT`, against a watchdog that halts
  (by design) when quiet passes the limit: one missed beat of margin. The
  loop's own 100 ms poll leg (the `run_progress` commit per tick at
  `synchronous=FULL`, plus the park leg's reads) shares that loop, and the
  CI job runs every control-plane package concurrently in one container on
  a loaded runner — the same load shape that made the live container tests
  flake (CDT-810) and that CDT-656 already fixed once for
  `TestSuperviseSteerThenOperatorStop` by refusing to race the 1 s limit.
  One delayed beat under that load can trip the watchdog or exit the loop,
  the heartbeats stop, and `assertNeverParks` waits out `waitsFor`'s
  15 s deadline. Which exit path fired is not recorded: the CI job runs
  `go test ./...` without `-v`, so the loop's cause is not in the log —
  the fix's failure output must name it next time.

  The stderr line beside the failure is unrelated:
  `agent: tripwire release for sess-721-hook-fails: exit status 1` is the
  expected output of `TestTripwireReleaseFailureLeavesTheHaltUnchanged` —
  a deliberately failing fake hook whose release path fails open and
  prints to stderr (agent.go `bashTripwire.Release`) — interleaved into
  the job log by `go test`.

  Flake 1 is fixed and shipped on this branch (`956697ad`); AC1 and AC3
  stand as recorded.

- **AC1.** The never-parks proof is load-independent. The CDT-751 AC1,
  AC3, and AC7 proofs — the `assertNeverParks` users — re-clock their
  park window against the poll tick cadence, the 100 ms tick the park leg
  reads on and the thing the proof actually tests, instead of the
  heartbeat leg; the window stays at least as long as the two-heartbeat
  window it replaces (at least ten poll ticks), and the assertion set
  keeps its meaning: the run reads `running` across the window, journals
  no halt, resume, or completion row, and writes to no ledger. The
  family's fixture stall limit is widened so the watchdog cannot fire
  inside the window under CI load (the CDT-656 precedent: a loaded runner
  must not race the 1 s limit), and `waitsFor`'s 15 s deadline is not
  raised as the fix. The supervision loop's production code,
  `terminalHaltCard`, and the CDT-719 and CDT-751 guards are untouched.
  A wait that times out reports the run's state and its halt, resume, and
  completion row counts, so a future failure names its cause. Proofs: the
  agent-suite never-parks tests
  (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC2.** [process] Every flake is dead at CI scale. (a) The three
  never-parks tests — `TestSuperviseHaltAndOverrideAtOneStampNeverParksTheRun`,
  `TestSuperviseChildLedgerHaltAnsweredByTheEpicAtOneStampNeverParksTheRun`,
  and `TestSupervisePreBoundaryHaltWithAnOverrideKeepsTheRunRunning` — run
  with `-count=50 -race` inside the G-02 image
  (`golang:1.27-bookworm@sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea`,
  the CDT-627 approved digest the CI job itself pins) and record zero
  failures, and `bash control-plane/test.sh -race` passes once in the
  same image — `-race` is required; the pre-expansion AC2 evidence ran
  without it and must be re-proven. (b) Flake 3's proof rides the same
  standard: the chief stream test named in AC7 runs `-count=50 -race` in
  the same image with zero failures. (c)
  `skills/review-and-commit/test-scope.sh` runs 50 times in a loop WHILE
  `bash control-plane/test.sh` runs concurrently, and both record zero
  failures — the CDT-810 load shape the flakes bit in. (Execution
  evidence, recorded in the fix notes — no single proving test file.)
- **AC3.** The stderr line is named unrelated. The fix notes state that
  `agent: tripwire release for sess-721-hook-fails: exit status 1` is the
  expected output of `TestTripwireReleaseFailureLeavesTheHaltUnchanged`'s
  deliberately failing fake hook, interleaved into the job log by
  `go test`, and not a cause of this failure.
- **AC4.** [process] Ship as a patch. The fixes land through `/release`
  as a patch release (v2.9.25 from v2.9.24 — CDT-810 landed on master as
  v2.9.24 while this ticket ran): a test-only robustness fix,
  no Surface, no `control-plane/VERSION` bump (the CDT-656 precedent) —
  `control-plane` carries no `package.json` (checked at scope time), so
  the version triple this release bumps is `CHANGELOG.md`,
  `.claude-plugin/plugin.json`, and the root `package.json` (all at
  2.9.24 on master; the DSH manifest rides the same release). The release
  commit's `git show --stat` carries no `*.db` file, no `.claude/runs/`
  entry, and no `.png` — process files never sneak into a delivery
  commit — and CI on the release commit is green before the ship closes.
  No render review rides this ticket.

- **AC5.** Flake 2's root cause dies at the mechanism. Every
  early-exit `grep -q` in `skills/review-and-commit/test-scope.sh` that
  reads a producer through a pipe — the `printf … | grep -q` assertions
  and the `git … | grep -q` pipelines of the same shape — reads a
  captured variable instead (`grep -q … <<<"$out"` or its equivalent),
  so no producer can die of SIGPIPE under `set -o pipefail` and turn a
  matched assertion into a failure. No timeout is raised and no
  `set -o pipefail` is dropped: the failure mode is removed, not
  silenced. Proofs: the suite re-runs green, and its
  `grep … <<<"$var"` shape is audited by the sweep's own check
  (AC6).  
  Verify: bash skills/review-and-commit/test-scope.sh
- **AC6.** The sweep: every `printf … | grep -q` instance in every
  `skills/*/test-*.sh` suite dies the same death. All 361 instances
  across the 59 suites the glob matches are re-written to the
  capture-then-grep shape of AC5 — the sweep lists every touched file in
  the fix notes — and each touched suite passes. No timeout is raised
  anywhere. (The sweep's proof is the union of the touched suites: the
  all-tests lane runs them all, and no single test file proves the
  union.) Proofs: the swept suites pass, listed per file in the fix
  notes.
- **AC7.** Flake 3 is root-caused first, then fixed. The EOF failure of
  `TestChiefShutdownClosesEveryStreamAndReleasesTheRegistry`
  (`control-plane/chief/stream_test.go:665`) is reproduced or
  instrumented to name its trigger — the code-order hypothesis is the
  `replayStream` read-error return (headers land, zero frames, immediate
  EOF), but the recorded evidence is gone, so the fix run proves which
  path fired before touching anything. The fix targets that root cause —
  the server's pre-frame error path or the test's one-shot read against
  it, whichever the evidence names — and never a raised timeout. A
  stream that ends before its frame under the fix reports the end error
  and the server-side cause in the failure output. Proofs: the chief
  stream suite at `-count=50 -race` (AC2(b)) records zero failures.

### CDT-807

  CDT-807 scopes the six undocumented drift notes from the CDT-760
  spec-alignment check (2026-12-11, v2.9.19 pre-ship). Two are code fixes
  at the Grok ACP resume seam (`control-plane/hostadapter`), one is a
  citation fix, one is a test-locality refactor, and two are recorded
  notes with no code change (AC5, also carried as the two sentences
  CDT-807 appends to CDT-760 AC1). Items 1 and 2 touch a live-probed
  wire shape; each AC names the evidence its delta rides.

- **AC1.** A refused `session/load` is named by its own frame. The resume
    handshake's load request carries a request id distinct from the
    start's `session/new` id — `acpSessionLoadRequestID` no longer
    aliases `acpSessionNewRequestID` (`launch.go`) — the capture reads
    the load answer and its refusal by that id (`capture.go`'s error
    reader takes the id of the frame the route sent, not the shared
    constant), and the handshake halt's detail names `session/load`,
    never `session/new`, when the load is refused (`agent.go`
    `handshakeHaltCause`). The start route's refusal detail is
    unchanged. The probe-pinning test keeps the recorded P-GK-ACP-4
    bytes except the load frame's `id` field: the request id is
    client-chosen JSON-RPC, the probe's answers echo the client's id
    (initialize id 0, load id 1), and that echo is the evidence the
    distinct id rides. The recorded probe transcript
    (`testdata/grok-acp-session-load-frames.jsonl`) and the matrix
    § P-GK-ACP-4 record stay byte-for-byte what the probe sent; the id
    delta is recorded here, not by editing the probe record. Proofs:
    hostadapter tests that a JSON-RPC error response carrying the load
    request id yields `HandshakeError` and a halt detail that names
    `session/load` while the `session/new` detail stays worded for
    `session/new`, and that the load route's session-id reading is
    indifferent to the id
    (`control-plane/hostadapter/hostadapter_test.go`,
    `control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC2.** Replay text never seeds the banner tail. The text the host
    replays out of the captured session during a `session/load` resume —
    the `session/update` frames the host marks replay
    (`params._meta.isReplay: true`, the P-GK-ACP-4 recorded marker) —
    never reaches `SessionTail`, so a resumed run's banner tail carries
    only the resumed stint's own text and the CDT-805 AC3 banner scan
    never reads the previous stint's text. The live
    `agent_message_chunk` stream (the P-GK-CTR-3c steer record) lands
    unchanged, and a replay line shaped like the completion banner
    cannot complete the run. The suppression rides the host's replay
    marker, not a before-the-first-prompt window: a window would
    suppress the live text of a mid-work takeover whose premise pair is
    closed, where no first prompt ever lands (AC5's latent case). This
    AC is also the ticket's one spec sentence on the live-probe risk:
    the probe records one replay frame — a `user_message_chunk` — and
    the marker on an `agent_message_chunk` replay frame is unprobed
    live, so the test composes the recorded replay envelope with the
    recorded live chunk kind and the matrix § P-GK-ACP-4 record stays
    the one-frame evidence. Proofs: hostadapter tests that feed the
    capture the replay-marked session/update frame in the
    `agent_message_chunk` kind and assert `SessionTail` stays empty of
    it while live text still lands
    (`control-plane/hostadapter/hostadapter_test.go`).  
  Verify: bash control-plane/test.sh
- **AC3.** The probe-dir citation names the evidence. `matrix.go`'s
    `acpResumeLoad` comment cites `/tmp/cdt760-probe-MEtb` — the cwd the
    recorded P-GK-ACP-4 initialize result and the matrix § P-GK-ACP-4
    record carry — in place of `/tmp/cdt760-probe2-j6ro`. Comment-only;
    no test proves a citation.
- **AC4.** The verdict swap is local state.
    `TestResumeRouteFollowsTheMatrixLoadVerdict`'s unconfirmed and
    negative cases pass their `ACPProbe` record to the route as an
    argument — the verdict source travels into `resumeSpawnOf` /
    `acpResumeSpawn`, and the package's recorded `acpResumeLoad` map is
    read-only at test time — so no test mutates package-level state and
    the suite holds under `-race` beside parallel tests. Proofs: the
    same route-verdict pins ride the parameterized verdict
    (`control-plane/hostadapter/hostadapter_test.go`).  
  Verify: bash control-plane/test.sh
- **AC5.** Two recorded notes, no code change, carried as the two
    sentences CDT-807 appends to CDT-760 AC1. (a) Grok's `Continue` and
    `Fork` resume requests refuse with caller-visible matrix refusals
    that name the ACP transport (`acpResumeSpawn`; SPEC-044 CDT-760
    AC1) — the behavior CDT-760 shipped is now named in its scope text.
    (b) The AC1 fallback's first prompt is the run's premise row only
    while the premise pair is PENDING (`deliverPremise`'s
    `premiseClosed` short-circuit): a mid-work takeover of a run whose
    premise already closed opens an ACP session with no first prompt —
    latent while Grok's load verdict is confirmed, because the fallback
    never rides today. The note names the case; refusing or fixing it is
    not this ticket's scope.
- **AC6.** [process] Ship as a patch. The fix lands through `/release`
    as a patch release: `control-plane/VERSION` moves to `0.9.18` (the
    SPEC-010 CDT-692 release gate fails closed on a control-plane code
    change without one — the CDT-808 precedent), and the plugin's
    version triple (`CHANGELOG.md`, `.claude-plugin/plugin.json`, the
    root `package.json`) rides the same patch. Gate decision cards
    record actor `claude-opus-driver`, decided_by `operator` — never
    decided_by `user`. A foreign flaky test at the ship gate is named in
    the notes and halts; the driver rules on each one. The delivery
    commit carries no `.db` file, no render, and no `.claude/runs/`
    entry.
### CDT-812

  Three live Grok runs shipped their tickets and chiefd kept every one of
  them `running` until the driver's Stop turned each into a red Stopped
  (entry in Today's Recently finished band). The runs: CDT-717-r2 (shipped
  v2.9.22, journal `run_halted operator_halt` 2026-12-12T00:52:41Z),
  CDT-741 (shipped v2.9.23, halted 02:08:44Z), CDT-810 (shipped v2.9.24,
  halted 05:50:15Z). The CDT-690 AC1 close leg never fired on any of the
  three, and the root cause is named by the recorded evidence: the leg's
  only success signal is the session's banner line
  `Orchestration complete for <ISSUE-ID>`
  (`skills/orchestrate/steps/12-wrap.md` § Print), and none of the three
  sessions ever printed one — the three sessions' captured text carries
  zero real banner lines (checked at scope time 2026-12-12 against the
  session frames under `~/.grok/sessions/`; the only "Orchestration
  complete" matches are skill-file text the session read, never an
  `agent_message_chunk`). Each session ended its workflow through the
  ship-choice closeout — the ship card appended, the release folded, the
  final turn answering an operator steer with closeout prose ("shipped as
  v2.9.22", "No further action pending on CDT-810") — and the prose is not
  the banner. A close rule that hangs on one prose line the driver can
  omit is the defect; the line stays, and the close gains a second,
  machine-readable leg that reads what the workflow already wrote. The
  same evidence names the CDT-810 idle: its session's monitor for CI run
  48934762089 exited when CI completed (monitor start
  2026-12-12T05:14:55Z, duration 1687.8 s), but the Grok host delivered
  the monitor-end frame at 05:43:03Z only inside the turn the driver's
  05:37:59Z steer opened — a monitor's end frame does not wake an idle
  Grok session, so the closeout that waited on the CI verdict idled ~25
  minutes until the driver stepped in.
  
- **AC1.** A Chief-routed run whose ticket shipped ends `completed`
  without operator action. Shipped is machine-readable and the leg reads
  it on the supervision poll tick beside the CDT-690 legs: (a) the
  terminal card of the run's ticket ledger
  (`$MROOT/.claude/autopilot/<ticket>.jsonl`, the CDT-690 AC3 terminal
  reading) is a ship-choice card — `gate: "ship-choice"` with
  `decision: "proceed"` or `decision: "merge"`, the vocabulary
  `skills/autopilot/append-card.sh` writes — so a ledger that still ends
  in a halt card never fires this leg (the CDT-690 AC3 halt keeps its
  win, and a superseding ship card after an operator's BC7 ruling is
  exactly what this leg reads); (b) a commit that names the run's ticket
  id sits on `master` — `git -C $MROOT log` over the default branch,
  with the ticket id matched on a word boundary (the CDT-805
  ticket-comparison lesson: CDT-717 must not match CDT-7171, and the
  id is untrusted text shaped by the `ticketRE` guard); and (c) the
  session's turn has ended — once, and the reading is sticky: any one
  ended-turn frame sets it and nothing resets it. The turn-end frame
  rides one of two streams, and the decoder carries an arm for each
  (the production-decode proof CDT-823 AC2 demands): (c1) the recorder
  stream's lifecycle frame — `sessionUpdate: "turn_completed"` on the
  `_x.ai/session/update` extension channel, one per ended turn,
  verified live in the recorded CDT-717-r2, CDT-741, and CDT-810
  sessions and the source of AC4's fixtures; and (c2) the ACP
  transport's turn-end frame — a JSON-RPC response on the child's
  stdout with no `method`, a non-null `id`, and a non-empty
  `result.stopReason`, which is the answer to the client's
  `session/prompt` request (ACP v1 requires `stopReason` on it). (c2)
  is the frame a live ACP run's stdout carries. Both arms decode
  through the same per-run capture the banner rides, never a
  newest-session read; a host whose stream names no turn-end frame
  reports none, and the leg stays silent for it (fail-closed, the
  CDT-671 capture-less shape). On the tick where all three stand and the run is `running`, the
  supervisor journals `run_completed` with `result.signal: "shipped"`,
  the matched card, and the matched commit, lands the row before the
  process is touched, then stops the host and removes the run files —
  the CDT-690 AC1 close order. A missing card, a halt terminal card, a
  master without the commit, and a turn that never ends complete
  nothing: each leg needs all three, and no timer joins the set (the
  CDT-690 AC2 no-timeout rule). The banner leg is unchanged and stays
  first in reading order after the halt leg; `result.signal` gains
  `"shipped"` and nothing else. No new run state, no new event kind, no
  lifecycle-graph vertex or edge.
  Verify: bash control-plane/test.sh
- **AC2.** A run whose closeout waits on its own CI watcher never waits
  on the watcher waking the session. The Grok host delivers a
  background monitor's end frame only inside the next prompt (the
  CDT-810 evidence above), so a closeout that leaves a monitor running
  across the turn boundary and idles is a defect either way the fix
  lands: the orchestrate closeout that needs CI-green evidence polls CI
  inside the turn with a bounded poll — no cross-turn background wait —
  or the wake reaches the session without an operator steer. The proof
  is the outcome, on recorded Grok session frames: after the ticket
  ships and CI finishes, the run ends `completed` (AC1's leg) and the
  closeout's CI verdict is recorded with no operator steer in the
  frames. Proofs: the recorded-frame suite of AC4 covers the idle-wait
  shape, and `bash skills/orchestrate/router-static-test.sh` covers the
  closeout side the plugin owns (T37 runs the extracted fence against a
  stub `poll.sh`).  
  Verify: bash control-plane/test.sh
- **AC3.** The operator's Stop on a run whose ticket already shipped
  renders as shipped, never as a red Stopped. The journal row stays
  `run_halted` with reason `operator_halt` — the record is not
  rewritten — and the render changes: the Today band's Recently
  finished entry and the run detail carry the Completed icon and the
  word Shipped when the run's halt is `operator_halt` and the ticket
  carries AC1's own ship signal — a ship-choice card with decision
  `proceed` or `merge` in the ticket's ledger
  (`$MROOT/.claude/autopilot/<ticket>.jsonl`, read as ticket-scoped
  history with no attempt boundary) and a commit that names the ticket
  on `master`, both read by `control-plane/chief/ship.go` and folded
  into `shippedNow`. The reading needs no backlog item, so a ticket
  routed through the chiefd API and never through `/kickoff` — CDT-815,
  CDT-811 — reads shipped with no local store entry; the SPEC-045
  ### CDT-809 AC2 store Status reading no longer feeds the shipped
  reading. A stopped run whose ticket is not shipped keeps the red
  Stopped word and icon; the CDT-763-C4 state-word pin moves only for
  this shipped case, and the conformance checker (SPEC-048) carries the
  changed fixture so the checker and the page cannot drift.
  Verify: bash control-plane/test.sh
- **AC4.** The suite proves each case with recorded Grok session
  frames, not invented ones: the shipped close leg over a recorded ACP
  session that ends its turn after the ship card and the master commit
  (one `run_completed` naming `result.signal: "shipped"`, state
  `completed`, the host pid dead, the run files gone), the negative
  guards (a halt terminal card, a missing master commit, an un-ended
  turn each keep the run riding), the Stop-after-ship render, and the
  AC2 idle-wait shape. The captured frames come from the four live
  sessions' real shapes — the three named above plus the CDT-819 session
  `01a26d98-33e1-7761-b0a9-0eb6fc235a80`, added by CDT-823 — and a
  fixture the host never produced is refused.
  Verify: bash control-plane/test.sh
- **AC5.** [process] Ship as a patch release: patch bump only
  (CHANGELOG.md + `.claude-plugin/plugin.json` + the root
  `package.json`; `control-plane/VERSION` rides only if the control
  plane's own surface changed). Before the ship, Today is rendered with
  real data to `/tmp/cdt812-renders/` and the run halts for the
  driver's review. Nothing renders, no `.db` file, and no
  `.claude/runs/` entry enters a delivery commit. Foreign flaky tests at
  the ship gate are named and the run halts; the driver rules on each.

### CDT-814

  CDT-814 scopes one flake in the CDT-731 park e2e — the same family the
  CDT-808 flakes belong to, in a package the failing release never
  touched. CI run 48978709423 (2026-12-12, v2.9.26 `be79198b`, a release
  whose diff is `cmd/chiefd/web/*`, `web_test.go`, and a spec):

  > --- FAIL: TestABoardRunParksOnAGenuineHaltCardAndTheCorrectionAnswersIt (10.57s)
  >     e2e_test.go:847: state never reached running, last state "halted:workflow_halt"

  The failure is not a wait losing a race to slowness — the state stayed
  `halted:workflow_halt` for the whole 10 s deadline, so the correction's
  resume was consumed and then undone. The scope-time diagnosis names the
  attempt boundary's second truncation (the CDT-751 equal-`ts` family,
  on the resume side): journal stamps are RFC3339 second precision
  (`journal.FormatTS`), the resume row's ts is the fresh attempt boundary
  (CDT-719 AC1, `journal/replay.go` `applyResume`), and the halt card's
  boundary guard is `card.Before(start)` (`fromPriorAttempt`). When the
  halt card, the park, and the correction's `run_resumed` row all land in
  the same wall-clock second — exactly what a loaded runner produces,
  because the park leg lands within one poll tick of the card and AC1's
  board read follows in milliseconds — the card the park just consumed
  reads as the resumed attempt's own card (`card.Before(start)` is false
  on equal seconds). The next supervision tick re-halts the run from the
  card the park already asked, the card still stands, the clear leg keeps
  the park, and the run never reaches `running`. The fixture's own
  `pastCardSecond` helper exists because of this same truncation on the
  pre-boundary side; the post-boundary side has no guard.

- **AC1.** The root cause is named by evidence, not hypothesis. The fix
  run pins the trigger with a proof that fails on the pre-fix tree — a
  halt card and the correction's resume in the same journal second, the
  run re-parked by the consumed card — the CDT-808 AC7 seam discipline.
  If the evidence names a different mechanism, this section's diagnosis
  is corrected in the fix notes and the fix targets what the evidence
  named. Proofs: the control-plane suite, including the new
  same-second pin.  
  Verify: bash control-plane/test.sh
- **AC2.** The correction always resumes the run. A card the park leg
  consumed — the card the run's own halt row stands on — can never
  re-halt the attempt the operator's correction opened: the consumed
  card is the prior attempt's verdict for the resumed attempt, by
  construction, not by clock luck. CDT-719 AC1's boundary semantics keep
  their meaning on both sides: a card the earlier stint wrote halts
  nothing, and a genuinely new halt card after the resume still halts
  (the e2e's second card still re-parks). The fix may touch control-plane
  production code — the fold's boundary or the halt leg's read — and no
  timeout or wait deadline is raised anywhere. Proofs: the
  `TestABoardRunParksOnAGenuineHaltCardAndTheCorrectionAnswersIt` e2e
  and the unit pins beside the fold
  (`control-plane/chief/e2e_test.go`,
  `control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC3.** [process] The flake is dead at CI scale. The e2e runs fifty
  consecutive times (`-race -count=50` in one invocation — the CDT-808
  AC2 standard, the same fifty executions the ticket's `-race -count=1`
  × 50 names) under parallel load — a second suite running concurrently,
  the CDT-810 load shape — and records zero failures. (Execution
  evidence, recorded in the fix notes — no single proving test file.)
- **AC4.** The sweep: every fixed wait on a state change in
  `control-plane/chief/e2e_test.go` dies the same death. Scope-time
  inventory: the file's state-change waits are deadline poll loops
  (`waitForBoardState` and its inline kin) except one bare
  `time.Sleep(400 * time.Millisecond)` before the CDT-751 AC6
  never-parks absence assertion — a fixed span whose assertion a loaded
  runner can outrun or outlast. That wait re-clocks onto the poll tick
  cadence the loop actually reads (the CDT-808 AC1 pattern), and the
  sweep lists every fixed wait it found and every cure in the fix notes.
  No timeout is raised. Proofs: the chief e2e suite.  
  Verify: bash control-plane/test.sh
- **AC5.** [process] Ship as a patch. The fix lands through `/release`
  as a patch release: `control-plane/VERSION` moves (the SPEC-010
  CDT-692 release gate fails closed on a `control-plane/` change without
  one — the CDT-808 deviation; CDT-810's fold bumped it for a test-only
  change), and the plugin's version triple (`CHANGELOG.md`,
  `.claude-plugin/plugin.json`, the root `package.json`) rides the same
  patch. Gate decision cards record an answer the driver sent as a
  correction with actor `claude-opus-driver`, decided_by `operator`; a
  gate autopilot passes by itself stays decided_by `auto`; never
  decided_by `user`. A foreign flaky test at the ship gate is named in
  the notes and halts; the driver rules on each one. The delivery commit
  carries no `.db` file, no render, and no `.claude/runs/` entry.


### CDT-822

  After v2.9.31 (commit `44444812`, chiefd 0.9.22), `GET /v1/runs`
  answered in 7.7 s with 58 runs — against 0.17 s for
  `GET /v1/runs/CDT-812`, 0.08 s for `/v1/queue`, and 0.19 s for
  `/v1/checks` — and `skills/control-plane/setup.sh` failed its own
  check `controlplane.chiefd.journal` (`GET /v1/runs` timed out after
  5 s). Every board screen waits on the read, so every chief refresh
  waited about 8 s. The first suspect was the shipped reading
  (### CDT-812 AC3): `masterCommitForTicket`
  (`control-plane/chief/ship.go`) runs
  `git log --format=%H%x09%s -n 500 master` once per halted run at
  serve time — 58 runs on the board meant 58 git processes per
  request. Measurement inverted that premise: on this machine the
  master log costs about 0.2 s of a 3.2–3.5 s read. The dominant cost
  is the per-run journal replay in `Chief.status`
  (`control-plane/chief/chief.go`): `Events` plus `RunState` per row
  decode every event of every run per request, and the board's run-id
  read decodes the whole journal again — three full decodes of a
  53,192-event journal per `GET /v1/runs` (10 runs/360 events = 9 ms;
  10 runs/31,927 events = 0.60 s; 107 runs/53,192 events = 3.1 s).
  The fix stays inside `control-plane/chief`: the master log is read
  once per change of the master ref and the per-ticket match runs
  over the cached subjects (AC2), and the board's derived state is
  cached read-through over the journal's append-only tail (AC7) —
  the readings' answers do not move, only their cost does.

- **AC1.** `GET /v1/runs` answers in under 500 ms with the 58-run
  board on this machine (the live board has been measured up to 107
  runs — the bound holds there too), measured with
  `curl -w '%{time_total}'` — 5 samples recorded before the fix and
  5 after, in the run's notes.
- **AC7.** The board read serves from a derived per-run cache inside
  `control-plane/chief`, refreshed through the journal engine's
  read-side cursor (`EventsAfter`) and replayed forward
  (`ReplayFrom`) — no change to the `journal` package, and no second
  decode of rows already served. A halt or completion appended after
  one read stands in the next board read — the freshness bound is one
  poll, and the live-work fold, the quiet reading, and the shipped
  reading still run at serve time (### CDT-812 AC3). The served rows
  equal the fold the cache replaced, and a replay error or a
  regressed journal seq falls back to the full read the cache
  replaced — the cache never widens or delays an answer.
  Verify: bash control-plane/test.sh
- **AC2.** The board read starts at most one git process per request,
  and none at all while the master ref's on-disk state is unchanged:
  the reading caches the parsed master log keyed on the ref's state
  on disk (for example the ref file's mtime and size) and refreshes
  the cache only when that state changes, so a new release commit
  naming a ticket makes that ticket's stopped run read Shipped within
  one board poll. A ref state that cannot be read, a git failure, and
  a timeout answer no commit exactly as the un-cached reading does —
  the cache never widens the shipped set, and a refresh that fails
  keeps the reading fail-closed.
  Verify: bash control-plane/test.sh
- **AC3.** The shipped reading answers the same as before the fix:
  the CDT-812 Linear-only case and the CDT-815, CDT-811, CDT-813, and
  CDT-807 cases stay green — the word-boundary ticket match
  (### CDT-812 AC1b, the CDT-805 lesson) and the ledger-set reading
  are unchanged.
  Verify: bash control-plane/test.sh
- **AC4.** A test pins the cost: a board of N runs starts no more
  than one git process per change of the master ref, and no git
  process between two changes — no matter how large N is.
  Verify: bash control-plane/test.sh
- **AC5.** `skills/control-plane/setup.sh` passes its
  `controlplane.chiefd.journal` check again.
- **AC6.** [process] Ship as a patch release: the plugin version pair
  (CHANGELOG.md + `.claude-plugin/plugin.json`) and
  `control-plane/VERSION` bump patch only. No UI change; the change
  stays inside `control-plane/chief`. Gate decision cards record an
  answer the driver sent as a correction with actor
  `claude-opus-driver`, decided_by `operator`; a gate autopilot
  passes by itself stays decided_by `auto`; never decided_by `user`.
  A foreign flaky test at the ship gate is named in the notes and
  halts; the driver rules on each one. The delivery commit carries no
  `.db` file, no render, and no `.claude/runs/` entry.

### CDT-823

  CDT-819 — the first run chiefd 0.9.22 (commit `44444812`, v2.9.31)
  launched — shipped its ticket and stayed `running` for 13 minutes
  until the driver's Stop closed it (`run_halted operator_halt`
  2026-12-13T08:36:48Z). The CDT-812 AC1 shipped close leg never fired,
  and the record shows every guard it reads stood. The supervisor
  (chiefd pid 292311, one process, one grok child, attempt 1 — no
  re-spawn) kept heartbeating every 30 s to the stop, so the 100 ms poll
  tick ran with the run `running`. The terminal card at 08:23:34Z is
  ship-choice/merge — the ledger carries the plan-approve halt card (BC1)
  that parked the run at 06:43:13Z, then ship-choice rework 06:51:49Z,
  ship-choice approve 07:16:43Z, and the merge card, all after the resume
  boundary `run_resumed` 06:48:29Z, so the `AttemptTS` boundary reads the
  merge card. Master carries the fold that names the ticket since
  07:51:58Z (`git log --format=%H%x09%s -n 500 master` matches
  `\bCDT-819\b`, replayed live at scope time). The recorded session
  stream carries five `turn_completed` frames, one per ended turn
  (05:27:59Z, 06:43:56Z, 07:02:01Z, 07:55:27Z, 08:24:11Z), and the
  turn-end reading is sticky once any one lands
  (`hostadapter.Capture.turnEnd` is set once and never reset), so the
  ended-turn guard stood from 05:27:59Z on. The leg named no reason and
  wrote no row — the failure is silent, and the silence is its own
  defect: a driver debugging a run that will not close reads heartbeats
  and nothing else. Two verified facts bound the fix. The CDT-812 AC4
  proofs ride the suite's `tailCapture` mirror, not the production
  `hostadapter.Capture`, and no test in the suite drives the shipped
  close leg through the CDT-819 shape — halt card, park, operator
  correction resume, steers, ship card, turn end — so the failing
  combination has no regression net. And the live record store was
  created by an older schema whose `events` CHECK refuses
  `run_progress` (the repo's `control-plane/journal/schema.sql` admits
  the kind; the live `.claude/runs/run.db` does not; 0 `run_progress`
  rows in 54,230 events since 2026-11-19), so every `Machine.Progress`
  write on this install fails and `journalProgress` swallows it — the
  leg's observability is dead on this install, and no fix may add a
  signal that dies the same silent way.

- **AC1.** The CDT-812 AC1 shipped close leg holds across the CDT-819
  shape. A Chief-routed Grok run whose current attempt carried a gate
  halt card that parked the run, an operator correction that resumed it,
  and steers after the resume — and whose terminal card is a ship-choice
  card with decision `merge` or `proceed`, whose ticket names a commit on
  `master`, and whose session's turn has ended — journals
  `run_completed` with `result.signal: "shipped"`, the matched card, and
  the matched commit within one supervision poll tick (the 100 ms
  cadence) of the last signal landing. No operator stop closes it. The
  CDT-812 guards stand unchanged: a halt terminal card still wins, the
  banner leg stays first in reading order, the close order lands the row
  before the host process is touched, no timer joins the set, no new run
  state, no new event kind, no lifecycle-graph vertex or edge.
  Verify: bash control-plane/test.sh
- **AC2.** A regression test reproduces the CDT-819 run shape end to end
  and fails before the fix: run started, the gate halt card parking the
  run (`run_halted workflow_halt`), the operator correction resuming it
  (`run_resumed` through the steer door), steers after the resume, the
  ship-choice merge card, and the turn-end frame — then the run closes
  `completed` with signal `shipped`. The failing assertion names the
  guard that refused. The frames are recorded ones from the CDT-819
  session (`01a26d98-33e1-7761-b0a9-0eb6fc235a80`, under
  `~/.grok/sessions/`), held to the CDT-812 AC4 provenance rule, and the
  proof covers the production turn-end decode — the
  `hostadapter.Capture` path the live run rode — not only the suite's
  `tailCapture` mirror, so a divergence between mirror and production
  decode cannot hide the defect again.
  Verify: bash control-plane/test.sh
- **AC3.** A poll tick whose shipped-close signals do not all stand
  names the missing signal, so a run that will not close explains
  itself: the run's journal or a debug line the board can surface carries
  which of the ship card, the master commit, and the ended turn is
  absent. The reading is keyed to change — a signal that stays missing
  across ticks writes once per change, never one row per 100 ms tick —
  keeps the closed vocabulary, and writes through a channel the deployed
  record store admits: no new event kind whose write the live `run.db`
  CHECK refuses, the way every `run_progress` write dies silently on
  this install. For this patch the reading ships on the agent's Status
  verb (the `StatusReport` field `shipped_leg_stop`) and the node-agent
  CLI's `status` verb, which prints that report; the chief board surface
  — `hostadapter.Adapter.Observe` → `GET /v1/checks` → the board — is
  deferred, not dropped.
  Verify: bash control-plane/test.sh
- **AC4.** [process] Ship as a patch release. `control-plane/VERSION`
  moves (a control-plane change ships one), and the plugin's version
  triple (`CHANGELOG.md`, `.claude-plugin/plugin.json`, the root
  `package.json`) rides the same patch. The plan council's target-state
  claims are VERIFIED at the ship gate; any other verdict
  (PARTIALLY_VERIFIED included) halts. Gate decision cards record an
  answer the driver sent as a correction with actor `claude-opus-driver`
  and decided_by `operator`; a gate autopilot passes by itself stays
  decided_by `auto`; never decided_by `user`; never a halt ruling card —
  a ship approval is decision `merge`. The delivery commit carries no
  run journal, no `.claude/runs/` entry, no `.db` file, and no render.

### CDT-816
  On 2026-12-12 every served run answered `phase: null` — 57 of 57 on
  the live board. The served field folds the C3 phase-event spool
  (CDT-642 C3), and the spool has no writer: `$MROOT/.claude/runs/spool/`
  is empty, so `currentPhase` fails closed to nothing and every Chief UI
  phase bar (SPEC-045 ### CDT-813 AC1) stays grey on real data. The
  served phase reads the durable records the run already writes instead —
  the run's own journal rows and its ticket's decision-card ledger. The
  live `run.db` schema drift (the `events` CHECK refusing `run_progress`)
  and the silent `journalProgress` swallow are CDT-824's, not this
  ticket's: the phase reading writes no journal row and reads no
  `run_progress` row, so the two tickets are independent.

- **AC1.** `GET /v1/runs` and `GET /v1/runs/{id}` serve the run's current
  phase on the served `phase` field, in the vocabulary the Chief UI's
  stage bar reads (SPEC-045 ### CDT-813 AC1): `claim`, `plan`,
  `implement`, `review`, `qa`, `ship`, `wrap`. The reading is serve-time
  and derived (the CDT-788 shape): it folds the replayed journal state
  and the ticket's decision-card ledger set — `.claude/autopilot/<ticket>.jsonl`
  plus its `<ticket>-*.jsonl` child ledgers, the ledger-set rule of
  ### CDT-812 AC3 — so both board reads answer identically by
  construction (### CDT-822 AC7). No new journal event kind, no spool
  write, no orchestrate-skill change, and the UI consumes the word
  unchanged.
  Verify: bash control-plane/test.sh
- **AC2.** The mapping is one and fixed. A run whose journal carries no
  rows serves no phase. A claimed run whose ledger set carries no mapped
  card serves `claim`. The last mapped card in the ledger set wins:
  scope-confirm `halt`/`rework` → `claim`; scope-confirm
  `proceed`/`approve` → `plan`; plan-approve `halt`/`rework` → `plan`;
  plan-approve `proceed`/`approve` → `implement`; ship-choice
  `halt`/`proceed`/`approve`/`pr` → `ship`; ship-choice
  `rework` → `implement`; ship-choice `merge` → `wrap`. A
  `run_completed` row serves `wrap`; a failed run with no mapped card
  keeps `claim`. A decision the mapping does not name (`reroute-epic`)
  leaves the reading at the previous mapped card's rung. `review` and
  `qa` are never served by this reading — the ledger carries no signal
  between plan-approve and ship-choice, so that stretch serves
  `implement` (the coarseness is named, not guessed away). The numeric
  `stage` field stays unset on live rows: the fixture lane's recorded
  fill (SPEC-045 ### CDT-813 AC1) is conformance-only.
  *Errata (2026-12-13, Tech Lead review of the first delivery): each gate's
  clean-pass spelling is mapped beside `proceed`, so the table names
  `proceed`/`approve` at scope-confirm, plan-approve, and ship-choice.
  `skills/autopilot/self-answer.md` M4 § e answers a clean gate
  scope-confirm → `proceed`, plan-approve → `approve`, ship-choice → `pr`, and
  the live ledgers carry plan-approve `approve` 259 times against `proceed` 44
  (scope-confirm `approve` 2, ship-choice `approve` 1), so a table that named
  only `proceed` served `plan` for most runs past plan-approve. The rungs,
  their order, the win rule, and the fail-closed law are unchanged: this
  extends the decision vocabulary of the same mapping.*
  Verify: bash control-plane/test.sh
- **AC3.** The reading fails closed (the CDT-813 AC1 law): a run with no
  phase data — no `run_claimed` row and no mapped card — keeps `phase`
  absent, and the UI keeps the neutral grey trail. An unreadable or
  corrupt ledger line is skipped, never fatal (the
  `shipCardForTicket` torn-line rule); a ledger that cannot be read
  leaves the journal-derived rung standing.
  Verify: bash control-plane/test.sh
- **AC4.** The reading obeys the CDT-822 cost law: file reads over the
  record root only — no subprocess per row or per request (the
  ### CDT-822 AC2 lesson) — no journal row added, deleted, or
  rewritten, and the served rows equal the fold on the cache and on the
  full-read fallback.
  Verify: bash control-plane/test.sh
- **AC5.** Unit tests cover each transition — `claim` → `plan` →
  `implement` → `ship` → `wrap` — the parked-at-gate readings, a run
  with no phase data (the null case), the child-ledger set, and a
  corrupt ledger line.
  Verify: bash control-plane/test.sh
- **AC6.** [process] Before ship, the run renders Today on real data
  with a run past Plan — the branch chiefd over copies of the live
  journal and the live ledger set (never the live files; never
  committed), light and dark — into `/tmp/CDT-816-renders/`, and halts
  with the paths for the driver's visual review. The phase on the
  installed chiefd is post-deploy; the driver's live verification of
  the served bars happens after release (the operator's binding
  answer). Ship as a patch release: the plugin version pair
  (CHANGELOG.md + `.claude-plugin/plugin.json`) and
  `control-plane/VERSION` bump patch only; the delivery commit's
  subject ends `(CDT-816)` and carries no render, no `.db` file, and no
  `.claude/runs/` entry.

### CDT-826

  chiefd 0.9.25 (commit `f6353ca8`, CDT-823) closed CDT-816's run in the
  middle of its release. On 2026-12-13 the CDT-812 AC1 shipped leg
  journaled `run_completed` with `signal: shipped` and commit
  `e3e35c4e` — the release fold's commit on LOCAL `master` — after the
  ship-choice merge card of 18:07:04Z and an ended-turn reading that had
  latched on an earlier turn of the same session. The result: local
  `master` ahead of `origin/master` by one, no `v2.9.35` tag, no push,
  no CI run, Linear not closed — a release stopped half done. Two
  causes, both in the leg's signal set: the commit signal reads the
  local ref, and the turn-end reading is sticky, so neither proved
  what the close asserts — that the release left the machine and the
  turn that did it has ended.

- **AC1.** The shipped close leg reads a released commit, never a
  local one. The commit that names the run's ticket must be reachable
  from `origin/master` — the remote-tracking ref the push moves —
  read `git -C $MROOT log --format=%H%x09%s%cI -n 500 origin/master`
  with the ticket id matched on a word boundary (the CDT-805 lesson,
  unchanged). A fold that landed on local `master` before the tag and
  the push — the CDT-816 shape — reads no commit, and the leg stays
  silent until the push moves the ref; the close then lands within one
  poll tick. `master` as the read branch is gone from this leg: the
  CDT-812 AC1(b) read is superseded on exactly this point. No
  `origin/master` (no remote, a fresh clone), an unreadable read, a git
  refusal, a timeout, an unsafe ticket — no commit, the fail-closed
  shape the leg already carries. The journaled row keeps its shape:
  `result.signal: "shipped"`, the matched card, the matched commit's
  sha.
  Verify: bash control-plane/test.sh
- **AC2.** The ended-turn signal belongs to the current turn. The
  capture records the stamp of the last ended-turn frame it decoded,
  and the leg closes only when that stamp is at or after both the
  terminal ship card's stamp and the matched commit's committer date.
  A turn end that arrived before the ship card, or before the release
  commit was written, does not close the run — the CDT-816 sticky
  latch is gone, and the CDT-812 AC1(c) "sticky" wording is
  superseded on exactly this point. Stamps are second-granularity
  (the CDT-814 lesson), so a tie — a turn end in the same second as
  the card or the commit — counts as after: within one second the
  order is unknowable and every signal stands, which is what the
  close asserts. An unparseable card stamp, commit date, or turn-end
  stamp fails closed. No new journal row, no new event kind, no
  attempt boundary on the reading — the turn-end stamp is the run's
  own capture, the CDT-805 AC3 seam.
  Verify: bash control-plane/test.sh
- **AC3.** The suite reproduces the CDT-816 shape end to end: a
  ship-choice merge card in the ticket's ledger, an ended-turn frame
  that arrived before the card, and a release commit naming the ticket
  on local `master` only — the run must NOT close (`running` across
  the ticks, no `run_completed` row). Then the same commit lands on
  `origin/master` and a later ended-turn frame arrives — the run
  closes `completed` with `result.signal: "shipped"` within one poll
  tick. The negative guards ride the same test: a run whose turn end
  predates the release commit stays riding after the push.
  Verify: bash control-plane/test.sh
- **AC4.** [process] Ship as a patch release (the operator's binding
  answer): the delivery commit subject ends `(CDT-826)` — the CDT-825
  rule stays in force — and carries no run journal, no `.claude/runs/`
  entry, no `.db` file, no render. Before the release, the run appends
  a `ship-choice` card with decision `rework`, actor
  `claude-opus-driver`, decided_by `operator`, rationale "hold the
  shipped close leg until push"; then commit, tag, push, watch CI,
  close Linear, and append the `ship-choice` `merge` card as the last
  step. Never a `halt` decision card (S23).

  Scope note (not an AC): the chief-side shipped render
  (`control-plane/chief/ship.go` `masterCommitForTicket`, the CDT-812
  AC3 `shippedNow` reading) keeps its local-`master` read — it renders
  a stopped run as Shipped after the fact and is not the close leg.
  Only the close leg's signal set changes.

### CDT-824

  The live `.claude/runs/run.db` was created by a schema older than the
  CDT-671 one, and the drift never reached it: `journal.Open` applies
  `control-plane/journal/schema.sql` with `CREATE TABLE IF NOT EXISTS`,
  so an existing store keeps its original `events` CHECK forever, and
  the `journal_meta('schema_version')` gate never moved (still `1`),
  so nothing refused it. The live CHECK admits the eleven other kinds
  and refuses `run_progress`, so every `Machine.Progress` write since
  2026-11-19 — 54,230 events, 0 `run_progress` rows — failed at
  SQLite, and `agent.journalProgress` (`control-plane/agent/agent.go`)
  swallowed the error and returned the stale reading: the CDT-671 AC2
  progress signal, the CDT-816 stall reading's input, and any
  close-leg observability are dead on this install, silently. SQLite
  cannot ALTER a CHECK, and the append-only discipline (no package
  mutation call, `journal.execGuard` refusing every events write and
  every DROP/ALTER, the `events_no_update`/`events_no_delete`
  triggers) forbids the rebuild through the guarded surface — the
  migration must ride the one sanctioned bypass the architecture
  already owns: the trusted-DDL channel `init` itself uses.

- **AC1.** A journal the current embedded
  `control-plane/journal/schema.sql` creates accepts and stores every
  kind in the closed set, including `run_progress`, and
  `run.Machine.Progress` lands its row on it — the CDT-671 contract
  pinned against the store this build creates.
  Verify: bash control-plane/test.sh
- **AC2.** A store shaped like the live one — created by the
  pre-CDT-671 DDL whose `events` CHECK omits `run_progress` —
  migrates at open without data loss: every event row survives with
  its `seq`, `ts`, `run_id`, `kind`, `payload_json`, idempotency key,
  and card reference intact, the seq stays monotonic and never
  reused, the append-only triggers and the `idx_events_*` indexes are
  rebuilt under their canonical names, and `journal_meta` records the
  migrated schema version. The migration rides the trusted-DDL
  channel `init` applies `schema.sql` through — never the guarded
  Doer — inside one transaction, so a crash mid-migration leaves the
  old store standing, and a migration that fails refuses the open
  loudly instead of serving a half-migrated store. A store the
  current schema already admits is stamped, not rebuilt. A build
  older than the migrated schema refuses the store through the
  existing `ErrSchemaVersion` gate — never a silent degrade.
  Verify: bash control-plane/test.sh
- **AC3.** A `Machine.Progress` write the store refuses is surfaced,
  not swallowed: `journalProgress` emits a diagnostic on the agent's
  stderr channel — keyed to change, so a persistently refused write
  is noted once, never once per 100 ms poll tick — keeps returning
  the unchanged reading so the next tick retries, and never fails
  the run for it (the CDT-671 AC2 rule stands: a refused progress
  row is not a run failure, but its death is now visible).
  Verify: bash control-plane/test.sh
- **AC4.** [process] Ship as a patch release. `control-plane/VERSION`
  moves to 0.9.28 (journal code changed) and the plugin's version
  triple (`CHANGELOG.md`, `.claude-plugin/plugin.json`, the root
  `package.json`) rides `2.9.39`. The release commit subject ends
  `(CDT-824)` and carries no run journal, no `.claude/runs/` entry,
  no `.db` file, and no render. This run never opens, writes, or
  migrates the live `$MROOT/.claude/runs/run.db` — chiefd owns it
  now; both proof legs run against a copy or a fixture shaped like
  it. The live store migrates when the driver installs the new
  chiefd, and post-deploy the driver verifies the live store holds
  `run_progress` rows (the operator's binding pre-ruling). The plan
  council's target-state claims are VERIFIED at the ship gate; any
  other verdict (PARTIALLY_VERIFIED included) halts.
### CDT-829

  chiefd 0.9.25 (commit `f6353ca8`, v2.9.34) survived three later
  releases because the only moment an upgrade may restart
  `dev-team-chiefd.service` — no run active — never comes: two slots
  are always in use. The reason a restart kills a run is structural
  (checked on the live box, 2026-12-13): the host runner
  (`grok agent --always-approve stdio`) is a child of the chiefd
  process, the unit's `KillMode=control-group` kills every process in
  the cgroup on restart, and chiefd itself holds the ACP stdio pipes —
  when chiefd exits, the session loses its client, and today's
  takeover scan can only re-spawn a fresh attempt (the host session
  context is gone; `Adapter.Resume` over a live transport is CDT-661's
  unusable-at-boot route). The fix names its design: a **per-run
  shim supervisor** — a small detached process, one per run, in the
  containerd-shim shape. chiefd launches the shim inside its own
  transient systemd scope (`systemd-run --user --scope`), so shim and
  runner live outside the chiefd cgroup and survive
  `KillMode=control-group`; the shim owns the runner and its stdio and
  exposes one local Unix socket per run; a new chiefd reconnects to
  each live shim at startup and reattaches as the ACP client. Two
  fallbacks keep the closed set closed: a host without
  `systemd-run --user --scope` degrades to today's child spawn with
  one warning (AC1), and the first upgrade over a chiefd without
  shims cannot adopt — those runs re-spawn, named in the verify
  table (AC3). The
  word **shim** is deliberate and is not the glossary's
  Deprecation-stub alias: the avoided "shim" there is a command file
  that prints its replacement; this shim is a process supervisor. No
  other surface renames.

- **AC1.** A chiefd restart does not end an active run. The runner
  process and its stdio live outside the chiefd process and cgroup:
  the run's host process is owned by the run's shim, spawned in its
  own transient scope, so the unit's `KillMode=control-group` cannot
  reach it, and chiefd holds no pipe the session needs — the client
  half of the ACP transport reattaches over the shim's socket. The
  shim keeps reading the runner's stdout for the whole chiefd gap and
  buffers what arrives. The buffer is bounded, and the bound is what
  carries the promise: within the bound no ACP message is lost (the
  replay of that buffer is AC2's), and a run whose gap outlasts the
  bound never blocks on a full pipe — the shim keeps the newest bytes,
  drops the older ones past the bound, and names the drop on its log.
  A host without
  `systemd-run --user --scope` does not fail the run: chiefd falls
  back to today's child spawn — the runner rides chiefd's cgroup as
  before — and logs one warning, and such a run takes the AC5
  fallback on the next restart. A
  SIGTERM restart of a supervising chiefd (test unit or fixture —
  never the live `dev-team-chiefd` unit) leaves the fixture run's
  host process alive, its pid and its stdio peer unchanged across the
  restart.
  Verify: bash control-plane/test.sh
- **AC2.** A restarted chiefd adopts every live run with no new
  attempt. At startup the takeover scan prefers reconnection over the
  CDT-660 re-spawn: for each run in a supervisable state whose shim
  socket answers, the new chiefd reattaches as the session's client,
  resumes the run's state from the journal alone (no attempt
  increment, no fresh turn — the run's turn continues), delivers any
  pending correction rows the CDT-665 rule already covers, and
  journals the takeover under the existing event kinds (the
  SPEC-044 closed-set rule: no new kind, no new payload; the
  `lease_acquired` reason `takeover` and the `side_effect` kinds are
  the record). On reattach the shim replays the gap buffer of AC1 in
  order before live output, so the reattached client sees every line
  the runner wrote while no client was attached, within that buffer's
  bound. The adoption's gate is the host matrix's stream cell: the
  shim owns the pipe the host's stream rides, so a host with no stream
  cell is never adopted and takes the AC5 road, and the matrix gains
  no cell for the reattach. The socket must answer, too: a socket of a
  version this chiefd does not speak is refused (AC7) and the run takes
  the same road. What the new chiefd
  did not send it must still match: the in-flight ACP request id and
  the turn it belongs to ride the restart — journaled by the node
  agent's existing capture seam or held by the shim — so the
  `session/prompt` response that ends the turn is matched and the
  turn closes normally. A response carrying an id chiefd does not
  know is ignored with one log line — never a chiefd crash, never a
  dropped turn end. No correction the run received before the
  restart is lost and no journal gap opens between the pre-restart
  tail and the adopted run's next row.
  Verify: bash control-plane/test.sh
- **AC3.** `skills/control-plane/setup.sh` upgrades with active runs.
  The bare mode installs the new binary, restarts chiefd, waits —
  bounded, with a FAIL on the timeout — until every run that was
  riding before the restart is riding again (the adoption of AC2, read
  from the journal and the served run state), and then runs the
  verify table. It never asks the operator to wait for an idle
  moment, and the CDT-670 AC1 restart-on-replace path it already
  owns gains no second install mechanism. First rollout is the
  exception the table names, not one it fails on: a run spawned by a
  chiefd without shims cannot be adopted — its runner died with the
  old cgroup — so `setup.sh` reports it
  `fallback: re-spawn (no shim)` in the table (WARN, not FAIL) and
  the CDT-660 re-spawn of AC5 carries it. The CHANGELOG entry for
  this release must carry that sentence: a first upgrade lands
  `fallback: re-spawn (no shim)` rows, and that is the designed
  path, not a defect.
  Verify: bash skills/control-plane/test.sh
- **AC4.** If the verify table fails after the upgrade restart,
  `setup.sh` rolls back: it restores the previous chiefd binary
  (saved before the replace), restarts chiefd again, waits for the
  adoption of AC2 once more, and reports the rollback in the table.
  The live runs survive both restarts — which is why AC7 exists: the
  previous chiefd must adopt what the new chiefd spawned.
  Verify: bash skills/control-plane/test.sh
- **AC5.** A run whose shim is gone — the shim crashed, or the box
  rebooted (a scope is not enabled at boot) — falls back to today's
  takeover path: the CDT-660 re-spawn as attempt N+1, unchanged. The
  road is symmetric both ways: at startup a shim whose run is
  terminal in the journal — or unknown to it — is an orphan: chiefd
  stops it through its own socket, the runner dies with it, the
  scope ends, and the socket file is removed, so a scan meets no
  stale shim twice. A stop or kill of a live run goes through the
  run's shim and ends the runner and the scope — never a direct
  signal past the shim, which would orphan both. The journal says
  which road the run took: the adoption row names the reattach, the
  fallback row names the re-spawn, and a run that answered neither
  within the scan's bound pages exactly as the halt scan pages
  today.
  Verify: bash control-plane/test.sh
- **AC6.** The tests prove the operator's two fixtures: a fixture run
  in the middle of a long turn survives a chiefd restart with its
  turn intact (mid-turn marker before, the same turn continues
  after), and a forced verify failure triggers the AC4 rollback with
  the fixture run surviving that restart too. The same fixtures
  carry the restart's new exhibits: output the fixture writes during
  the chiefd gap reaches the reattached client — every line, in
  order (AC1/AC2) — and the response that ends the fixture's turn is
  matched across the restart, an unknown-id response ignored without
  a crash (AC2). The proofs run against
  a test unit and fixtures; the live `dev-team-chiefd` unit is never
  touched by the suite or the delivery. The assembly proof of the
  first fixture is `TestShimRunRidesTheChiefdUnitRestart`
  (`control-plane/cmd/chiefd`): a fixture run mid-turn under a real
  shim in its own scope, a real chiefd restarted with SIGTERM, and the
  same runner pid writing markers on both sides of the restart.
  Verify: bash control-plane/test.sh
- **AC7.** The shim's socket protocol is versioned and pinned: the
  rollback of AC4 works because the previous chiefd adopts runs whose
  shims the new chiefd spawned, and a chiefd that meets a socket
  version it does not speak refuses that run and takes the AC5
  fallback — never a half-spoken socket. The socket is local-only
  (Unix domain, under the run store's per-run directory, no network
  listener) and carries only the run's stdio stream and stop/steer
  verbs; no credential passes through it and the file mode keeps the
  socket private to the operator's user.
  Verify: bash control-plane/test.sh
- **AC8.** [process] Ship as a patch release (the operator's binding
  answer): the plugin version pair (CHANGELOG.md +
  `.claude-plugin/plugin.json`) and `control-plane/VERSION` bump
  patch, `package.json` rides until CDT-827 ships, and the release
  commit subject ends `(CDT-829)`. The delivery commit carries no run
  journal, no `.claude/runs/` entry, no `.db` file, no render. The
  live `dev-team-chiefd` unit is not restarted by this ticket's
  evidence — every proof rides a test unit or fixtures, per the
  operator's answer. Halt at plan-approve: the shim design above is
  the driver's review object.

### CDT-831

  On 2026-12-14 at 16:27Z the driver ran `bash
  skills/control-plane/setup.sh` with no run active — the first
  upgrade from chiefd 0.9.25 (`f6353ca8`) to 0.9.30 (`285374bc`). The
  upgrade took chiefd down in three steps, each a distinct defect.
  (1) A false verify FAIL: `controlplane.probe` read the run journal
  with `control-plane/dist/journalctl` still dated 2026-11-19 (journal
  schema 1) against the new chiefd (journal schema 2) — `journal is
  2, this build writes 1`. The install built `chiefd`, `chief-shim`,
  and `node-agent` but skipped the journal CLI because the SPEC-043
  M12 rule rebuilds it only when the dist binary is absent. (2) The
  CDT-829 AC4 rollback restored the 0.9.25 binary onto a `run.db` the
  new chiefd had already migrated to schema 2; 0.9.25 refused it and
  the unit crash-looped to `start-limit-hit`. (3) Three false PASS
  rows: `controlplane.chiefd.rollback` passed on a ride wait that had
  nothing to wait for, both it and `controlplane.chiefd.ride` counted
  all 74 runs the board lists — terminal runs included — and passed
  on `state unreadable` verdicts, and
  `controlplane.chiefd.currency` passed while the served version was
  unreadable (exit 7). The driver recovered by hand in about 40 s
  (install the `control-plane/dist/chiefd` build, `systemctl --user
  reset-failed`, start the unit). The fix makes the upgrade path
  self-recovering on all three defects; the live unit and the live
  `run.db` are never touched by this ticket's evidence.

- **AC1.** A bare install builds every binary its verify table runs:
  `chiefd`, `chief-shim`, `node-agent`, and the journal CLI
  (`control-plane/dist/journalctl`). The SPEC-043 M12 skip
  ("present — not rebuilt") is gone from install mode and stays only
  for `--status`. No verify row reads a binary older than the build
  this run produced: the probe's journal reads, the ride snapshot's
  state reads, and the ride verdicts' journal reads all read the
  freshly built CLI, so a stale reader can never turn a healthy
  upgrade into a false FAIL again.
  Verify: bash skills/control-plane/test.sh
- **AC2.** A rollback across a journal schema change is safe. Before
  the install replaces the chiefd binary and restarts the unit —
  before the new chiefd first opens the run journal — the upgrade
  ride snapshot copies `run.db` (the `cp_probe_db` path) alongside
  the binary it already saves. A rollback restores that copy
  together with the saved binary, so the restored chiefd meets the
  schema it wrote and starts. The rollback row names the restore in
  its detail, including the bound it carries: journal rows the new
  chiefd wrote between the copy and the rollback are not in the
  restored copy — the window is the setup run itself. A snapshot
  that cannot copy the journal is named in the table and refuses the
  rollback (the new binary stays) rather than restoring a partial
  state. A rollback never leaves chiefd unable to start.
  Verify: bash skills/control-plane/test.sh
- **AC3.** After a rollback restarts the unit, the rollback row is
  PASS only when the proof is real: the unit answers
  `systemctl --user is-active` with `active` and `GET $CP_VERSION_URL`
  returns a version inside `$CP_HTTP_TIMEOUT`. A unit that is not
  active — crash-looping or `start-limit-hit` — or a version read
  that fails is a FAIL whose detail names both facts. The CDT-829
  AC4 "the runs rode through the rollback too" wording is no longer
  a PASS on its own.
  Verify: bash skills/control-plane/test.sh
- **AC4.** The ride rows count only runs that were riding before the
  restart. The ride snapshot names a run as riding only when its
  state is active at snapshot time (`running` or `claimed`, read
  from the served board or the run journal state); terminal runs the
  board also lists are excluded from
  `controlplane.chiefd.ride` and from the rollback's ride wait. With
  no run active, the ride row says so and passes. An `unreadable`
  verdict — a run in the ride set whose state or journal cannot be
  read — is never a PASS: it FAILs the ride row. The rollback row's
  PASS rests on AC3's proof, never on a ride wait that had nothing
  to wait for.
  Verify: bash skills/control-plane/test.sh
- **AC5.** `controlplane.chiefd.currency` FAILs when the served
  version is unreadable: the unit is active but `GET $CP_VERSION_URL`
  does not answer a version field inside `$CP_HTTP_TIMEOUT` —
  connection refused, timeout, or an answer without a version. The
  start-vs-mtime rule and the mtime-or-start-unreadable WARN are
  unchanged. This supersedes CDT-670 AC3's "the currency row never
  fails on a read it cannot make" on exactly this point: the
  served-version read is the row's own health signal, not
  decoration.
  Verify: bash skills/control-plane/test.sh
- **AC6.** The hermetic suite reproduces the incident shape end to
  end on a test unit and fixtures — never the live
  `dev-team-chiefd` unit, never the live `run.db`: a fixture upgrade
  whose journal schema moves (an old-schema journal under a chiefd
  that writes the new schema), a forced verify failure, the rollback
  restoring both the binary and the journal copy, and a chiefd that
  serves `GET /v1/version` after the rollback. The same proofs cover
  the row scope: the ride and rollback rows count only the runs
  active before the restart, a terminal run is never in the ride
  set, an unreadable served version FAILs the currency row, and the
  stale dist journal CLI is rebuilt before any verify read (AC1).
  Verify: bash skills/control-plane/test.sh
- **AC7.** [process] Ship as a patch release (the operator's binding
  answer): the plugin version triple (`CHANGELOG.md`,
  `.claude-plugin/plugin.json`, `package.json`) and
  `control-plane/VERSION` bump patch, and the release commit subject
  ends `(CDT-831)`. The card protocol: no card is ever
  `decided_by: user`, no decision is ever `halt`; a `rework`
  ship-choice card lands before the release commit and the `merge`
  card only after the push succeeds. The delivery commit carries no
  `.db` file, no `.claude/runs/` entry, no render.

### CDT-832

  On 2026-12-14 at 21:26Z the driver ran `bash
  skills/control-plane/setup.sh` with two runs active (CDT-830 and
  CDT-742) — the first live test of the CDT-829 upgrade path. The
  upgrade went from chiefd 0.9.30 (`285374bc`, v2.9.43) to
  `c56a17bc` (v2.9.44), both runs riding shims spawned by the old
  chiefd in their own systemd scopes, and failed in a chain: the new
  chiefd did not reattach to either shim — both old runners ended and
  new runners started under new shims — so
  `controlplane.chiefd.ride` failed (`CDT-742: not riding;
  CDT-830: not riding` 90 s after the restart) and `setup.sh` rolled
  back to `285374bc` at 21:29:44Z. The rollback then restored the
  CDT-831 AC2 journal copy, taken before the build — every row
  written between the copy and the restore is gone (CDT-830 fell from
  8156 to 8122 events, CDT-742 from 1138 to 1098; the discarded
  chiefd's own takeover rows are gone too), CDT-830 restarted as
  attempt 2 with a fresh host session (its context is lost), and
  CDT-742's journal claims "adopted attempt 1" for a runner the
  discarded chiefd spawned, with no journal row for that spawn.
  `controlplane.chiefd.currency` and `controlplane.chiefd.rollback`
  also FAILed on `GET /v1/version` reads that hit connection refused
  (exit 7) too soon after the restarts, while chiefd served seconds
  later — false FAILs. chiefd serves `285374bc` (0.9.30) again; both
  runs are running; the v2.9.44 chiefd never went live. Three
  defects, one incident: the adoption path fails on shims another
  build spawned, the rollback drops journal rows, and the verify rows
  judge a restart too early.

- **AC1.** The cause of the failed adoption is named by evidence and
  fixed: why the new chiefd (v2.9.44) re-spawned both runs instead of
  reattaching to the shims the previous build (0.9.30) spawned. The
  evidence cites the code path the adoption took and an observable —
  a log line, a journal row, or the AC2 reproduction — never
  hypothesis alone. The suspect set the incident names: the socket
  protocol version handshake between the two builds, the
  orphan-reaper's shim sweep running before or against the adoption
  (the shim scopes embed the spawning chiefd's pid —
  `dev-team-shim-CDT-830-2841700.scope` — so a check keyed on the
  current chiefd's pid would orphan every live shim), and the
  takeover order in `setup.sh` and the startup scan. The driver's
  scratchpad evidence (`/tmp/claude-1000/s/577169643839/scratchpad/
  upgrade-test/` — `setup.out`, the runner cgroups before and after,
  the event dumps) is read-only and may be cleared; if it is gone by
  fix time, the AC2 reproduction names the cause instead. The fix
  stays in the adoption path: no new journal event kind, no new
  socket verb (the SPEC-044 closed-set rules).
  Verify: bash control-plane/test.sh
- **AC2.** The hermetic suite reproduces the incident end to end on
  a test unit and fixture runs — never the live `dev-team-chiefd`
  unit, never the live `run.db`: two fixtures ride shims spawned by
  build A, the unit upgrades to build B while both run, and after the
  restart build B has adopted both — no new attempt, no new host
  session, each fixture's turn continues (the CDT-829 AC2 rule, the
  incident's lost-context shape). The suite proves the rollback
  direction too: after a forced verify failure rolls the unit back to
  build A, build A adopts the shims build B spawned — no new attempt,
  no new session — and the AC1 incident never repeats in either
  direction. The live-container proofs follow SPEC-051's
  concurrency rules.
  Verify: bash skills/control-plane/test.sh
- **AC3.** A rollback never drops journal rows. The journal the
  rollback restores carries every row written through the moment the
  new chiefd stopped — including the rows the new chiefd itself
  wrote — and the restored chiefd can open it. The contract the
  CDT-831 AC2 shape keeps: the pre-open copy is still taken (the
  restored binary must meet a schema it wrote), and after the new
  chiefd is stopped the restore either uses a copy taken at stop time
  when the restored binary reads its schema, or moves the rows
  written after the pre-open copy into the restored journal (a
  down-migration into the pre-open schema). The restore row's detail
  states the bound as zero: no row written between the pre-open copy
  and the stop moment is absent from the restored journal. This
  supersedes CDT-831 AC2's "the copy carries the journal as it stood
  before the new chiefd first opened it" sentence on exactly that
  point — the CDT-831 guarantee (a restore the old binary can open,
  a failed copy refuses the rollback) stands and loses its
  row-loss bound. A snapshot whose copy cannot be taken or whose
  rows cannot be moved refuses the rollback and names why, as
  CDT-831 AC2 already does for the copy.
  Verify: bash skills/control-plane/test.sh
- **AC4.** The journal keeps the rows of a chiefd that is rolled
  back. After a rollback, the discarded chiefd's takeover rows — its
  adoption decisions, lease writes, and spawns — are readable in the
  restored journal, so its decisions can be audited, and a runner it
  spawned has its row. The AC2 fixture proves the count: every row
  the new chiefd wrote before the rollback is present after the
  restore, none lost.
  *Amended by CDT-840 AC2 (2026-12-15): "in the restored journal"
  means the restored record — the main journal plus the named file
  beside it (`<run.db>.replay-refused.ndjson`) that carries, verbatim,
  any row the restored binary refuses to replay. A relocated row is
  auditable there with its seq, kind, and payload intact. The count
  rule is unchanged: journal plus sidecar, no row lost.*
  Verify: bash skills/control-plane/test.sh
- **AC5.** The verify rows that read the served version —
  `controlplane.chiefd.currency` and `controlplane.chiefd.rollback`
  — wait bounded for `GET $CP_VERSION_URL` after each restart before
  they judge it. A connection refused, a timeout, or a read without
  a version inside the bound is retried until the bound expires; only
  then does the row FAIL, and its detail names both the failed read
  and the elapsed wait. The bound is not raised as the fix (the
  CDT-808 rule: the wait is restructured, not widened).
  Verify: bash skills/control-plane/test.sh
- **AC6.** [process] The driver repeats the live upgrade with two
  active runs after release, and both runs are adopted — no new
  attempt, no new session, and the journal of each run keeps its
  rows through any rollback. The live `dev-team-chiefd` unit is
  restarted only by that operator-run upgrade; this ticket's own
  evidence never restarts it and never writes the live `run.db` —
  the live journal and logs are read-only.
- **AC7.** [process] Ship as a patch release with `/release` (the
  operator's binding answer): the plugin version triple
  (`CHANGELOG.md`, `.claude-plugin/plugin.json`, `package.json`) and
  `control-plane/VERSION` bump patch, and the release commit subject
  ends `(CDT-832)`. The card protocol: no card is ever
  `decided_by: user`, no decision is ever `halt`; a `rework`
  ship-choice card lands before the release commit and the `merge`
  card only after the push succeeds. The delivery commit carries no
  `.db` file, no `.claude/runs/` entry, no render.

### CDT-820

  CDT-820 scopes the foreign flake CDT-814's ship gate named
  (2026-12-13): `control-plane/journal`
  `TestReplayProjectsEveryKind` failed once under concurrent load —

  > replay_test.go:203: attempt boundary = "…:30Z", want the run_started ts "…:29Z"

  The test is stale, not the code. The assertion
  (`journal/replay_test.go:202`) pins the attempt boundary to the
  `run_started` row's ts and cites "SPEC-044 CDT-719 AC1", but CDT-731
  AC3 and CDT-751 AC2 moved the boundary to the `run_resumed` row's ts
  — `applyResume` (`journal/replay.go`) moves `AttemptTS` forward on
  every resume row, and the `State.AttemptTS` doc
  (`journal/state.go`) already states that rule. The seed carries two
  halts and two resumes, so the final state's boundary is the last
  `run_resumed` row's ts, never the `run_started` row's. Journal
  stamps are RFC3339 second precision, and the seed appends all its
  rows in one burst, so `events[1]` and the last resume row can fall
  in different wall-clock seconds — under load the assertion fails by
  clock luck, not by a replay defect. Same second-truncation family
  CDT-814 cured in `control-plane/chief`; CDT-814 confined its scope
  to `chief/e2e_test.go`, so this package went untouched.

- **AC1.** The root cause is confirmed by evidence, not hypothesis:
  the fix run records the pre-fix failure evidence in the fix notes
  (the CDT-814 ship-gate observation, plus the fix run's own
  reproduction or the pinned trigger), and if the evidence names a
  different mechanism, this section's diagnosis is corrected and the
  fix targets what the evidence named. The test's boundary assertion
  pins the last `run_resumed` row's ts, read back from the seeded rows
  — row identity, never a wall-clock constant — and its comment cites
  CDT-719 AC1 as extended by CDT-731 AC3 and CDT-751 AC2. Production
  code is untouched unless the evidence names a replay defect. No
  timeout, deadline, or wait bound is raised anywhere.  
  Verify: bash control-plane/test.sh
- **AC2.** The sweep: every assertion in `control-plane/journal` that
  depends on live-seed rows sharing one wall-clock second dies the
  same death — cured with the same row-identity pattern. Scope-time
  inventory: exactly one site, the AC1 assertion; every other ts
  assertion in the package reads a fixed synthetic stamp or asserts
  presence or absence (the AC3/AC5 emptiness checks), so nothing else
  can flake on second truncation. The sweep lists every site it found
  and every cure in the fix notes.
  Verify: bash control-plane/test.sh
- **AC3.** [process] The flake is dead at CI scale: the
  `control-plane/journal` suite runs 50 consecutive times
  (`-race -count=1`, fifty runs — the CDT-808 and CDT-814 standard)
  under parallel load — a second suite running concurrently, the
  CDT-810 load shape — and records zero failures. Execution evidence
  recorded in the fix notes — no single proving test file.
- **AC4.** [process] Ship as a patch through `/release`:
  `control-plane/VERSION` bumps (the CDT-692 gate fails closed on any
  `control-plane/` change without one — the CDT-810 test-only
  precedent), and the plugin's version triple (`CHANGELOG.md`,
  `.claude-plugin/plugin.json`, the root `package.json`) rides the
  same patch — all three surfaces must match (the CDT-827 rule). The
  release commit subject ends `(CDT-820)`. The `rework` ship-choice
  card lands before the release commit; the `merge` card lands only
  after the push succeeds. Gate decision cards record an answer the
  driver sent as a correction with actor `claude-opus-driver`,
  decided_by `operator`; a gate autopilot that passes by itself stays
  decided_by `auto`; never decided_by `user`; an operator ruling is
  never recorded with decision `halt`. A plan-council claim
  contradicted only because it describes post-fix code reads decision
  `approve` (the S22 pre-ruling, CDT-818) and stands VERIFIED at the
  ship gate; a claim contradicted about current code still halts. A
  foreign flaky test at the ship gate is named in the notes and
  halts; the driver rules on each one. The delivery commit carries no
  `.db` file, no render, and no `.claude/runs/` entry.

### CDT-830

  CDT-830 scopes two flaky failures in `control-plane/agent`. CI run
  49298098525 (2026-12-14, v2.9.41 `ab616777` — a release whose diff
  touches only `skills/release/` shell files, nothing under
  `control-plane/`) failed attempt 1 with:

  > --- FAIL: TestSuperviseParkedRunClearKeepsTheSessionAndSpendsNoBudget (1.05s)
  >     agent_test.go:3844: state past the clear's ticks = halted:stalled, want running
  >     agent_test.go:3851: supervise err = agent: watchdog halted the run, want context.Canceled

  and attempt 2 of the same run failed a second test in the package:

  > --- FAIL: TestSuperviseSteerThenOperatorStop (0.19s)
  >     agent_test.go:259: supervisor exit: journal: replay seq 0 (run_completed): journal: invalid transition: run_completed from halted:operator_halt

  The same job passed on v2.9.40.

  **Failure 1** — the scope-time diagnosis names the watchdog's stall
  reading, and at the fixture's scale it is a code defect, not load
  luck. Journal stamps are RFC3339 second precision (`journal.FormatTS`
  truncates down), and the stall reading is
  `now − HeartbeatTS > stall limit` (`run/machine.go` `stallReading`):
  a heartbeat the loop journaled in the last moment of a wall second is
  stored one second early, so a reading taken in the next wall second
  reads a true quiet of milliseconds as a full second or more. The
  CDT-751 fixture runs the CDT-656 shape — beat =
  `clamp(limit/2, 250ms, 30s)` = 500 ms at the fixture's 1 s
  `DEVTEAM_STALL_LIMIT` — so the one-missed-beat margin the beat design
  buys is consumed by the stamp's own truncation before any
  descheduling: a heartbeat stamped at X:59.9 and read at X+1:00.05
  reads 1.05 s of quiet on a run beaten 0.05 s ago, and a loaded runner
  adds the deschedule between the beat leg's heartbeat write and the
  watchdog's read inside the same tick. The run the loop is actively
  beating lands `halted:stalled` — both CI lines. The bias is invisible
  at the shipped limits (the model-map stall limits are wall-clock cap
  ÷ iteration cap, tens of seconds), but it is deterministic once the
  reading crosses a wall-second boundary inside the margin.

  **Failure 2** — the scope-time diagnosis names a close race in the
  supervisor, and the journal survived it: the refusal worked.
  `runnerExit` (`control-plane/agent/agent.go`) reads the state once
  outside the transaction (`pendingEffect(st, EffectStop) ||
  st.IsTerminal()` → step aside) and then closes through `m.Complete`,
  whose `mutate` re-replays inside the fence. The stop verb
  (`Agent.Stop`) journals its intent row, signals, journals the outcome
  row — which closes the stop effect — and only then journals the halt
  row that moves the state to `halted:operator_halt`: a window stands
  between the outcome row and the halt row where the run reads
  `running` with no pending stop effect. A child exit whose pre-read
  lands in that window — or is descheduled past it — reaches
  `m.Complete`, and the fenced replay refuses the completion from the
  operator halt (`AppendChecked`'s replay check folds the in-memory
  event, seq 0, after the halt row — the error's
  `replay seq 0 (run_completed)` names exactly that fold). The refusal
  is correct and writes nothing; the defect is that the refusal surfaces
  as the supervision's exit error instead of the quiet step-aside the
  stop-owns-the-close doctrine already gives the pre-read — the test's
  `supervisor exit` assertion fails on a spurious error. The
  heartbeat-failure path already folds `closedByOperator`; the
  completion close does not.

- **AC1.** The failure-1 root cause is named by evidence, not
  hypothesis. The fix run pins the trigger with a proof that fails on
  the pre-fix tree — a heartbeat row the loop just wrote, stored at
  second X, and a stall reading taken inside the next wall second,
  halting a live run at the fixture's 1 s limit — the CDT-808 AC7 seam
  discipline. If the evidence names a different mechanism, this
  section's diagnosis is corrected in the fix notes and the fix targets
  what the evidence named. The cure sits at the mechanism: the stall
  judgment cannot manufacture a stall from the stamp's own truncation —
  a liveness row that landed inside the limit's window by true elapsed
  time never reads stalled — and the reading stays one vocabulary across
  every stall reader (`stallReading` and the halt gate's lease-expiry
  re-check in `run/machine.go`, `RecoveryPlan`, the chief board and
  check readers, and the steer-lost reading in `agent.go`). The bound is
  the stamp precision the journal format already fixes — no new
  wall-clock number is tuned, no stall limit is raised, and the
  takeover vocabulary (`halted:stalled`, the expired-lease door) keeps
  its meaning; production detection latency may grow by no more than
  that bound. No timeout, deadline, stall limit, grace, or wait bound
  is raised anywhere. Proofs: the agent suite, including the new pin.  
  Verify: bash control-plane/test.sh
- **AC2.** The supervisor's completion close never races the operator
  stop. The close folds the stop-owns-the-close doctrine inside the
  fence: when the state the close's own transaction replays names a
  halt, the completion close steps aside quietly — the exit is nil, the
  run files go, no error is surfaced — the same fold the pre-read and
  the heartbeat-failure path already make outside it. A completion can
  never stand on a halt. The fail close keeps CDT-675's spent-budget
  fence untouched, and a refusal that names no halt — a stale token, a
  terminal state, a fencing loss — still surfaces: the loop must not
  swallow being fenced out. The fix run pins the interleaving with a
  proof that fails on the pre-fix tree; if the evidence names a
  different mechanism, this section's diagnosis is corrected in the fix
  notes. Proofs: `TestSuperviseSteerThenOperatorStop` and the new pin
  beside the close fold (`control-plane/agent/agent_test.go`).  
  Verify: bash control-plane/test.sh
- **AC3.** The sweep: every supervise and watchdog test in
  `control-plane/agent` that depends on scheduler timing dies the same
  death. Scope-time inventory: five tests hold or beat a run under the
  fixture's 1 s limit and read the loop's wall-clock cadence — the two
  CI-named tests plus `TestSuperviseParkedRunKeepsItsRows`,
  `TestSuperviseABannerCompletesOnlyItsOwnRunInReverseStartOrder`, and
  `TestSuperviseSilentSessionHaltsPremiseUndelivered`, each waiting on
  heartbeat rows whose arrival the watchdog can outrun — and the two
  park-clear proofs' "the clear landed within one heartbeat interval"
  wall-clock budget checks (`5 * pollInterval`), which a loaded runner
  can outrun in the false-fail direction. Each is cured with the AC1 and
  AC2 pattern — row identity, the fenced fold, or the deterministic
  clock seam (`Agent.Now`), never a bigger deadline — and the sweep
  lists every site it found and every cure in the fix notes. No timeout
  is raised. Proofs: the agent suite.  
  Verify: bash control-plane/test.sh
- **AC4.** [process] The flakes are dead at CI scale. The two CI-named
  tests and the swept set run 50 consecutive times (`-race -count=1`,
  fifty runs — the CDT-808 and CDT-814 standard) under parallel load —
  a second suite running concurrently, the CDT-810 load shape — and
  record zero failures. Execution evidence recorded in the fix notes —
  no single proving test file.
- **AC5.** [process] Ship as a patch through `/release`:
  `control-plane/VERSION` bumps (the CDT-692 gate fails closed on any
  `control-plane/` change without one — the CDT-810 test-only
  precedent), and the plugin's version triple (`CHANGELOG.md`,
  `.claude-plugin/plugin.json`, the root `package.json`) rides the
  same patch — all three surfaces must match (the CDT-827 rule). The
  release commit subject ends `(CDT-830)`. The `rework` ship-choice
  card lands before the release commit; the `merge` card lands only
  after the push succeeds. Gate decision cards record an answer the
  driver sent as a correction with actor `claude-opus-driver`,
  decided_by `operator`; a gate autopilot that passes by itself stays
  decided_by `auto`; never decided_by `user`; an operator ruling is
  never recorded with decision `halt`. A plan-council claim
  contradicted only because it describes post-fix code reads decision
  `approve` (the S22 pre-ruling, CDT-818) and stands VERIFIED at the
  ship gate; a claim contradicted about current code still halts. A
  foreign flaky test at the ship gate is named in the notes and
  halts; the driver rules on each one. The delivery commit carries no
  `.db` file, no render, and no `.claude/runs/` entry.

### CDT-838

  Live incident 2026-12-15: `GET /v1/queue` shows CDT-715's slot
  `held` while the run reads `halted:operator_halt`. The held slot
  counted against `host_run_limit.grok: 3`, so only two live Grok runs
  got a slot and CDT-828 and CDT-742-r2 waited; the driver raised the
  limit to 5 as a workaround (S43). `POST /v1/runs/CDT-715/stop`
  refuses — "stop is valid from running, claimed, and the parked
  halt" — and no verb releases the slot: a halted run that is not
  parked is outside every release path.

  Scope-time audit: the slot fold derives `held` from the journal's
  grant intent alone (the CDT-649 AC6 intent-counting rule), so the
  caps count the slot until a release row says otherwise. Every
  writer today journals the release as separate, best-effort queue
  transactions ahead of the state row (the CDT-721-C4 order):
  `freeSlot` before `m.Halt` / `m.Complete` / `m.Fail` in
  `control-plane/agent/agent.go`, fail-open by the C1 rule — a lost
  release never changes the halt, and the recorded recovery is the
  takeover's replay-grant at the run's next supervision, which never
  comes for a supervision that has ended. The stop verb rebuilds its
  release contract from the ledger (`stopAdmission`), which skips a
  held row whose fold names no host; the reconcile halt
  (`control-plane/reconcile/reconcile.go`) writes no release at all;
  and the watchdog's stalled halt deliberately holds the slot for its
  re-admission to re-derive (the CDT-721-C4 note in `agent.go`). Any
  of these windows — a lost release, an unbuilt contract, a crash
  between the release rows and the state row — leaves a held slot on
  a run that will never supervise again. The takeover scan selects
  only `running`/`claimed` runs with an expired lease and
  `halted:stalled` runs, and never touches a held slot on a halted or
  terminal run. The live `run.db` and the live `dev-team-chiefd` unit
  are read-only for this ticket's evidence; the live CDT-715
  verification is post-deploy (AC5), by the driver.

- **AC1.** Every halt and every terminal state releases the run's
  slot in the same transaction that writes the state. The halt,
  complete, and fail verbs of `run.Machine` fold the slot's release
  rows into the state transaction itself — the release intent and
  outcome before the state row, the order CDT-721-C4 already fixes,
  now inside one fence — so no crash, lost write, or failed
  best-effort call can leave a held slot on a run whose state moved
  on. The fold's legality is unchanged: the release rows fold while
  the replayed state is still running, so no new state-to-effect edge
  is created and no event kind is added. The release contract is the
  ledger's own row (the `stopAdmission` shape: host and model as the
  grant recorded them), rebuilt where the writer needs it — never
  skipped because a fold field is missing; a held row whose grant
  intent predates a field releases on what the row carries. The
  parked workflow halt is the one exception (SPEC-044 CDT-731 AC7's
  D8, unchanged): the card-halt leg parks the run with its session
  alive and its slot held until the operator close, so the park's
  halt writes no release, and the close releases as it does today.
  The stalled halt releases its slot with the halt now; this amends
  CDT-721-C4's replay-grant note — the takeover's re-admission of a
  stalled run re-grants through the queue instead of re-deriving a
  held grant, and a re-admission that finds no capacity waits the way
  any run waits. Proofs: per-reason and per-terminal pins in
  `control-plane/agent` and `control-plane/queue` that fail on the
  pre-fix tree at the lost-release seam (a release write that dies
  before the state row leaves the state moved and the slot held on
  the pre-fix tree, released on the fixed one). The parked `workflow_halt` /
  `operator_ask` exception is removed: every halt reason releases its slot
  inside the halt transaction (`SPEC-068 ### CDT-920` AC5; CDT-920).  
  Verify: bash control-plane/test.sh
- **AC2.** The takeover scan releases a `held` slot whose run is
  halted (not parked) or terminal, and journals the release with the
  reason. The scan — startup and each pass on its halt-watch cadence
  — sweeps the ledger: a hold whose run's replayed state is a named
  halt other than the parked `halted:workflow_halt`, or `completed`
  or `failed`, gets its release row, written through the queue's
  release path with the run's state named in the row (the release
  intent's payload carries the cause; no new event kind). The sweep
  never touches a parked run's slot, never touches a run the same
  pass is re-supervising, and never writes on a run whose state it
  cannot read — the release is the sweep's only act on the run. This
  is the backstop that recovers a live leak like CDT-715's on the
  first post-deploy scan without a manual verb; the write-path cure
  of AC1 remains the primary. Proofs: a fixture journal with held
  slots on a halted, a failed, a completed, and a parked run — the
  scan releases the first three, names the cause on each row, and
  leaves the parked hold standing (`control-plane/chief`). The sweep now
  releases a held slot on any halted run, parked included (`SPEC-068 ###
  CDT-920` AC5; CDT-920).  
  Verify: bash control-plane/test.sh
- **AC3.** `GET /v1/queue` never shows `held` for a run that is not
  running, claimed, or parked. The guarantee is the ledger's truth,
  not a serve-time mask: the status surface and the caps fold the
  same journal rows, so masking the surface would leave
  `host_run_limit` counting a ghost — the cure is AC1's write-time
  release and AC2's sweep, and the surface reads what they repaired.
  A regression proof halts or completes a run under each release path
  and asserts the queue surface (and the slot count the caps read)
  shows no held row for it, parked excepted — no longer excepted: no halted
  run reads `held` (`SPEC-068 ### CDT-920` AC5; CDT-920). Proofs: the queue
  surface tests in `control-plane/chief`.  
  Verify: bash control-plane/test.sh
- **AC4.** A test halts a run with each halt reason and checks the
  slot state. The machine's named halt set — `stalled`,
  `lease_lost`, `reconcile_failed`, `budget_exhausted`,
  `operator_halt`, `handshake_failed`, `premise_undelivered`,
  `workflow_halt` — is driven halt by halt on a run that holds a
  slot: each halt's transaction carries the release, and the slot
  reads `released` when the halt's write lands — `workflow_halt`'s
  park excepted, held until the close per AC1 (the exception is removed by
  `SPEC-068 ### CDT-920` AC5: every halt releases, `workflow_halt` included;
  CDT-920). Both terminal states
  ride the same proof: `completed` and `failed` release in their own
  transaction. The closed set is the assertion's source: a reason
  added to the machine later fails this test until its release is
  pinned too. Proofs: the per-reason table in
  `control-plane/queue` (or beside the machine's own suite).  
  Verify: bash control-plane/test.sh
- **AC5.** [process] The live CDT-715 slot reads `released` after
  the release ships. The driver verifies at the release gate
  `GET /v1/queue` post-deploy — no `held` row for CDT-715 — and may
  then retire the S43 workaround (`host_run_limit.grok` back to 3).
  No agent touches the live `run.db` or restarts the live
  `dev-team-chiefd` unit; the live journal is read-only evidence.
- **AC6.** [process] Ship as a patch through `/release`:
  `control-plane/VERSION` bumps (the CDT-692 gate fails closed on any
  `control-plane/` change without one), and the plugin's version
  triple (`CHANGELOG.md`, `.claude-plugin/plugin.json`, the root
  `package.json`) rides the same patch — all three surfaces must
  match (the CDT-827 rule). The release commit subject ends
  `(CDT-838)`. The `rework` ship-choice card lands before the release
  commit; the `merge` card lands only after the push succeeds. Gate
  decision cards record an answer the driver sent as a correction
  with actor `claude-opus-driver`, decided_by `operator`; a gate
  autopilot that passes by itself stays decided_by `auto`; never
  decided_by `user`; an operator ruling is never recorded with
  decision `halt`. A plan-council claim contradicted only because it
  describes post-fix code reads decision `approve` (the S22
  pre-ruling, CDT-818) and stands VERIFIED at the ship gate; a claim
  contradicted about current code still halts. A foreign flaky test
  at the ship gate is named in the notes and halts; the driver rules
  on each one. The delivery commit carries no `.db` file, no render,
  and no `.claude/runs/` entry.


### CDT-828

  On 2026-12-13 three live cases showed that a driver correction cannot
  reach a Grok run that never ends its turn. S21: a note sent mid-turn
  was journaled `delivered: true` and never reached the session. S29:
  CDT-818 ran one turn from 15:44Z to 21:14Z (~180 tool calls, no
  `turn_ended` in the whole window); an urgent driver note sent at
  18:5xZ never arrived. S30: after CDT-818 halted at 21:12Z, the Grok
  host self-started a `notification_drain` turn on its own (a background
  workflow finished), so the session was not idle for the ruling, and
  the driver had to poll `events.jsonl` for `turn_ended` and resend by
  hand — watching host session files, waiting for the turn end, sending,
  then grepping `chat_history.jsonl` for a unique phrase. Today the path
  is: `POST /v1/runs/{runID}/corrections` → `Chief.Correct`
  (`control-plane/chief/chief.go`) → `Agent.Steer` journals one
  `agent.steer` intent and appends the steer control line
  (`control-plane/agent/agent.go`) → the supervisor's `deliverSteers`
  writes the host's `session/prompt` frame to the runner's stdin at the
  next 100 ms poll tick and journals the outcome `delivered: true`. The
  API answers `delivered: at the next step boundary` before anything is
  injected, and the outcome's `delivered` means "bytes written to the
  runner's stdin", never "reached the session at a boundary" — the gap
  S21 journaled. The launch premise P-GK-CTR-3c says the second
  `session/prompt` merges into the running turn; the live cases
  contradict it, and no read surface exists for what a correction's
  state actually is. The scope questions below are open and the fix run
  answers them from evidence, not hypothesis.

- **AC1.** A correction reaches a run inside an open turn — queued, then
  injected at the next tool boundary inside the turn, or at the next
  turn end, whichever comes first — and a note is never dropped. The
  fix run names the cause first, by evidence: what the Grok host does
  with a mid-turn `session/prompt` frame that P-GK-CTR-3c's merge
  premise does not predict (the S21 `delivered: true` write the session
  never consumed, the S29 note that sat out five and a half hours), and
  what boundary the client can actually observe from the frames the
  capture reads — a tool update on the ACP stream, or only the turn end
  the CDT-812 AC1c reading already names. The cure sits in the queueing
  and injection path (`Chief.Correct`, `Agent.Steer`,
  `deliverSteers`): the correction queues journal-first (an
  `agent.steer` intent row, the fold the restart and the takeover
  already read), so a chiefd restart never loses one, and the inject
  leg fires at the boundary the evidence named. The steer verb's
  existing refusals for a session that is gone keep their meaning.
  Proofs: a long single-turn fixture receives a correction mid-turn
  (AC4's first proof fails on the pre-fix tree).
  Verify: bash control-plane/test.sh
- **AC2.** Each correction's state is readable: `queued`, `injected`
  (with the timestamp it landed), or `failed` — through
  `GET /v1/runs/{id}` or the corrections endpoint, one surface, the
  fix run names which and documents it in the endpoint comment. The
  endpoint stops answering `delivered: at the next step boundary` as a
  promise: the POST response names the state it actually reached
  (queued), and `delivered`/`injected` is journaled only when the frame
  reached the host session at a boundary — never on a stdin write the
  session did not consume (the S21 false `delivered: true` shape must
  be impossible). A write that errors keeps today's `delivered: false`
  outcome and reads `failed` on the surface.
  Verify: bash control-plane/test.sh
- **AC3.** A correction to a halted run whose session self-started a
  turn — the `notification_drain` shape of S30 — is injected when that
  turn ends, without the driver polling `events.jsonl` for
  `turn_ended` and resending by hand. The park's live session and the
  supervision loop that keeps ticking beside a halt (CDT-731) are the
  delivery path; the CDT-838 ticket owns the halted run's slot
  handling and this AC must not move it. Proofs: AC4's second proof
  fails on the pre-fix tree with the correction refused or never
  injected across the drain turn.
  Verify: bash control-plane/test.sh
- **AC4.** The two live shapes are pinned as regression proofs, each
  failing on the pre-fix tree: (a) a long single-turn fixture — one
  turn, many tool updates, no `turn_ended` — receives a correction
  sent mid-turn and the session consumes it at a boundary inside the
  turn or at the turn end; (b) a halted run whose session self-starts
  a drain turn receives a ruling sent while the drain turn is open,
  injected when the turn ends. The proofs ride the recorded ACP frame
  fixtures (`hostadapter/testdata/grok-acp-session-frames.jsonl` and
  its kin), never a live host, so the suite stays hermetic — the same
  discipline the CDT-807 and CDT-812 AC proofs hold.
  Verify: bash control-plane/test.sh
- **AC5.** [process] Ship as a patch through `/release`:
  `control-plane/VERSION` bumps (the CDT-692 gate), and the plugin's
  version triple (`CHANGELOG.md`, `.claude-plugin/plugin.json`, the
  root `package.json`) rides the same patch — all three surfaces match
  (the CDT-827 rule). The release commit subject ends `(CDT-828)`. The
  `rework` ship-choice card lands before the release commit; the
  `merge` card lands only after the push succeeds. Gate decision cards
  record an answer the driver sent as a correction with actor
  `claude-opus-driver`, decided_by `operator`; never decided_by
  `user`; never decision `halt`. A plan-council target-state claim is
  approved at plan-approve with decision `approve`, decided_by
  `operator`, and must stand VERIFIED at the ship gate — any other
  verdict, PARTIALLY_VERIFIED included, halts. After the deploy the
  driver verifies AC1–AC3 on the installed chiefd and records the
  readings in the fix notes. Never force-push, never amend a pushed
  commit, never move or delete a pushed tag; the delivery commit
  carries no `.db` file, no render, and no `.claude/runs/` entry.

  **The named cause and the boundary (AC1, the fix run's reading).** The
  recording of the S29 session (`01a2702e-89f2-72a0-aac8-76e9fe74c6f3`)
  answers the scope question. Its `events.jsonl` carries exactly one
  `turn_started` (2026-12-13T16:13:48Z) and one `turn_ended`
  (16:59:10Z) with 219 `tool_started` frames between them, and its
  session stream carries 219 `tool_call` frames, 437
  `tool_call_update` frames, and exactly **one** `user_message_chunk` —
  the premise. The driver's mid-turn note never entered the session: the
  host does not merge a mid-turn `session/prompt` into the running turn,
  so P-GK-CTR-3c's merge premise does not hold on this transport. The
  client also cannot see a frame it wrote being consumed: on the
  transport a `session/prompt` is a JSON-RPC request whose answer is the
  prompt response that carries `stopReason` — the end of the turn that
  request opened. The two boundaries the client can read are therefore
  (a) a tool frame on the stream — `session/update` with `sessionUpdate`
  `tool_call` or `tool_call_update`, the only mid-turn boundary the
  recording names — and (b) the turn end, the CDT-812 AC1c reading
  (`TurnEndTS`). The shipped code used neither: `deliverSteers` wrote on
  the 100 ms tick and closed the pair on the write, whose only failure
  mode is EPIPE, so the queue drained and nothing re-injected. That is
  the S21 false `delivered: true` and the S29 note that sat out five and
  a half hours.

  **The cure (AC1–AC3, shipped).** `deliverSteers` is a queue that
  injects at a boundary. The intent row is the queue (the restart and
  the takeover read it, so a chiefd restart loses nothing). The write
  waits for the tool boundary at or after the intent row's stamp, or the
  turn end at or after it, whichever lands first; a host whose spec
  names no tool frame, and a runner with no capture, fail open to the
  tick, which is the delivery the Claude Code and omp probes proved
  (P-CC-C, P-OMP-C-C). A frame that names a request id closes its pair
  only on the host's answer to that id (`Capture.SteerAnswer`, armed at
  the write so an id the route's handshake answered cannot witness a
  later correction); an errored write closes it `delivered: false` and
  reads `failed`. The state surface is `RunStatus.corrections` on
  `GET /v1/runs` and `GET /v1/runs/{runID}`, and `POST …/corrections`
  answers `state: "queued"`. AC3 needs no new machinery: a park keeps
  the loop resident (CDT-731) and the drain turn's `turn_completed`
  frame is the boundary, so the ruling lands when that turn ends.
  Recorded fixtures: `grok-acp-long-turn-frames.jsonl` (the S29 shape,
  no turn end) and `grok-acp-drain-turn-frames.jsonl` (the S30 shape,
  the self-started turn and its end). The answer frame for the
  correction's request id is the recording's arm-c2 shape (`acpTurnEndFrame`)
  replayed under that id; the frames around it are the recorded bytes.
### CDT-840

  Live incident 2026-12-15 at 14:16Z: the driver ran the release's own
  `setup.sh` upgrade with three active runs — CDT-836, CDT-828, and
  CDT-742-r3 — moving chiefd from 0.9.32 (`5b91deb0`, v2.9.46) to 0.9.33
  (`57ac130b`, v2.9.47), and three defects chained. The takeover took each
  run's lease (`lease_acquired reason=takeover`: CDT-828 seq 139685 token
  3, CDT-742-r3 seq 139690 token 2) but no runner followed: in the same
  second systemd ended `dev-team-shim-CDT-828-161312.scope` and
  `dev-team-shim-CDT-742-r3-2854633.scope`, no `agent.start` and no
  adopted stint appeared, and CDT-836 fell back to re-spawn with no shim
  (attempt 2, pid 4070318, seqs 139683/139684) — the CDT-832 AC2 guarantee
  ("build B adopts the shims build A spawned, no new attempt, no new
  session") broke one release after it landed. chiefd logged
  `hostadapter: the grok host answered request id 0, which this client
  never sent` and `ERROR failed to decode None: Invalid params` at
  14:16:05Z. The ride check FAILed and `setup.sh` rolled back to 0.9.32 at
  14:17:47Z (the new chiefd, pid 4067198, had served from 14:16:03Z), and
  the rollback broke the API: the restored 0.9.32 binary cannot replay the
  `side_effect slot.release` row the CDT-838 sweep wrote at startup (seq
  139681, CDT-715's `halted:operator_halt`), so `GET /v1/runs` and
  `GET /v1/checks` answered `journal: replay seq 139681 (side_effect):
  journal: invalid transition: side_effect from halted:operator_halt` and
  the UI lost its run list. The stopped runs could not come back either:
  `POST /v1/runs/{id}/resume` on an `operator_halt` run answers `retry
  budget exhausted ... budget 0 spent; retry it`, and the only way back —
  `retry` — starts a new session and loses the conversation. The driver
  recovered by hand: stop the three runs, re-run `setup.sh` with no live
  runs (12 pass / 0 fail), then retry into CDT-836-r2, CDT-828-r2,
  CDT-742-r4 — all three lost their host session. Three defects, one
  incident: the adoption CDT-832 fixed regressed on this build, the
  rollback's restore guarantees the restored binary can open the journal
  at schema strength but not at replay strength, and a halted run has no
  same-session way back.

- **AC1.** The cause of the failed adoption is named by evidence and
  fixed; the fixed build adopts every run that rides a shim across the
  upgrade restart: the same shim scope (the scope the previous build
  spawned survives), the same host session, and the same attempt — no
  scope end, no `fallback: re-spawn (no shim)`, no new attempt, no new
  session. The evidence cites the code path the adoption took and an
  observable — the journal rows (a `lease_acquired takeover` with no
  `agent.start` or adopted stint following), the systemd scope ends, the
  chiefd log, or the AC3 reproduction — never hypothesis alone. The
  suspect set the incident names, in the order this build differs from
  the adopting v2.9.45/v2.9.46 builds: the CDT-838 slot sweep now running
  inside `TakeoverScan` before the adoption loop (the only takeover-path
  delta in this build), the orphan-shim sweep's judgment of shims the
  previous build spawned, and the host adapter's adopt/resume handling of
  a host session that already runs (the id-0 answer and the decode
  failure). The fix stays in the adoption path: no new journal event
  kind, no new socket verb.  
  Verify: bash control-plane/test.sh
- **AC2.** A rollback after the fixed build has written rows leaves the
  API up: `GET /v1/runs` and `GET /v1/checks` answer HTTP 200 and the run
  list renders, even when the restored build predates a row the fixed
  build wrote. This is CDT-832 AC3's "the restored chiefd can open it"
  proven at replay strength, not schema strength: the restore must leave
  the restored binary a journal it replays clean, and every row stays in
  the record — a row the restored binary refuses is relocated by the
  restore into a named file beside the restored journal (seq, kind, and
  payload intact), never dropped, never edited. This amends CDT-832 AC4
  on exactly that point: the discarded chiefd's rows are readable in the
  restored record — the main journal plus the sidecar file — where CDT-832
  AC4 said "in the restored journal"; CDT-832 AC3's refusal rule (a
  restore that cannot run refuses the rollback and names why) stands. The
  write side is not the fix: the CDT-838 AC1 fold and AC2 sweep must keep
  writing the release rows when a run halts or leaks a slot, so deferring
  them until the ride check passes is not an admissible mechanism.  
  Verify: bash skills/control-plane/test.sh
- **AC3.** The red/green proof: reverting only the AC1 fix on the fixed
  build shows the takeover ending a shim scope (the AC1 incident shape);
  restoring it shows the adoption — same shim, same session, same
  attempt. Hermetic, on a test unit and fixture runs — never the live
  `dev-team-chiefd` unit, never the live `run.db` — with two builds'
  shims in both directions (upgrade and rollback), per CDT-832 AC2's
  rules and SPEC-051's concurrency rules.  
  Verify: bash control-plane/test.sh
- **AC4.** The ride check fails closed and names the damage:
  `controlplane.chiefd.ride` FAILs before the rollback when the takeover
  ends a rider's shim scope during the ride window, and its detail names
  the ended scope unit (`dev-team-shim-<run>-<pid>.scope`) beside the run
  id — `CDT-742-r3: not riding` alone is not the detail this AC accepts.  
  Verify: bash skills/control-plane/test.sh
- **AC5.** An operator-halted run has a same-session way back:
  `POST /v1/runs/{id}/resume` on a `halted:operator_halt` run leaves the
  halt and resumes the journaled host session — the CDT-661 resume route
  — with no new session and no conversation loss. The resume spends
  nothing from the retry budget (`operator_halt` carries none —
  `run/budget.go`: "only an operator resumes that run", the intent the
  budget table already states), and it is the explicit operator verb
  only: the takeover keeps refusing `operator_halt` runs, `retry` keeps
  starting a new session, and every other spent-budget resume stays
  refused (`journal.ErrBudgetExhausted`). No new halt reason, no new
  event kind.  
  Verify: bash control-plane/test.sh
- **AC6.** [process] The driver repeats the live upgrade with two or
  more active runs after release, using the release's own `setup.sh`, and
  every run riding a shim is adopted — same shim, same host session, same
  attempt — and a rollback in that live upgrade, if one runs, leaves
  `/v1/runs` at HTTP 200. The live `dev-team-chiefd` unit is restarted
  only by that operator-run upgrade; this ticket's evidence never
  restarts it and never writes the live `run.db` — the live journal and
  logs are read-only.
- **AC7.** [process] Ship as a patch through `/release`:
  `control-plane/VERSION` bumps (the CDT-692 gate fails closed on any
  `control-plane/` change without one), and the plugin's version triple
  (`CHANGELOG.md`, `.claude-plugin/plugin.json`, the root `package.json`)
  rides the same patch — all three surfaces must match (the CDT-827
  rule). The release commit subject ends `(CDT-840)`. The `rework`
  ship-choice card lands before the release commit; the `merge` card
  lands only after the push succeeds; never `decided_by: user`, never
  `halt`. The delivery commit carries no `.db` file, no run journal, no
  `.claude/runs/` entry, and no render.

### CDT-850

  CI on master has been red since v2.9.53 (CDT-840) in two places the
  CDT-840 tests own — both fixture defects, not product regressions. The
  `control-plane` job (runs 49754831133, 49814413682) runs `go test ./...`
  as UID 0 in the pinned G-02 `golang:1.27-bookworm` image:
  `TestAdoptionFailureLeavesTheShimRiderRunning` (180 s) and both red arms
  of `TestTakeoverAdoptionRedGreen` (90 s each) force the adoption's record
  leg to fail with `os.Chmod(.claude/runs/agent, 0o500)`, and UID 0
  bypasses the write bit — the record leg succeeds, the failure note lands
  nowhere, the takeover reports nothing (the `taken` bucket) and the red
  seam never ends the scope; the 400-mark turn ends before the 90 s window
  and the AF1 shim dials a socket that is gone. The fixture's systemd
  stand-in runs in the container (the green arms pass), so no systemd
  facility is missing. On the macOS lane `skills/control-plane/test.sh`
  fails `CDT-840 AC2 sidecar lines`: the check compares untrimmed
  `wc -l <"$SIDECAR"` to `'1'`, and BSD `wc` pads the count with leading
  spaces, so a correct one-row sidecar fails. Scope is the tests and helpers
  only (operator ruling): the Go tests in `control-plane/cmd/chiefd` and
  that one check in `skills/control-plane/test.sh`; product code changes
  only if a test proves a real product bug, named in the ship summary.

- **AC1.** [process] The `control-plane` job passes on a push to master.
  Post-deploy: the driver verifies it after the release push.
- **AC2.** [process] The macOS lane passes on `cdtci` for a push, and the
  dispatch runs pass with `macos_runner=self-hosted` and with
  `macos_runner=hosted`. Post-deploy: the driver verifies it after the
  release push.
- **AC3.** The CDT-840 AC1–AC4 coverage stays: each CDT-840 test named here
  either runs for real in the lane that runs it or skips only when a named
  facility genuinely cannot exist in that environment — via `t.Skipf` (or
  the suite's visible SKIP) whose message names the missing facility and
  is grep-able in the CI log. A silent `t.Skip` or unconditional skip is
  not allowed. A facility probe answers within seconds, never at the test
  timeout.
- **AC4.** The runner stays clean (CDT-848 AC5): the fix adds no `git config`
  step, no runner image or host-state change, and no workflow config change.
- **AC5.** Failure 1 is fixed at its root cause: the adoption-leg failure
  injected by the two Go tests holds under UID 0 as well as a non-root user
  (not permission bits alone), so in the G-02 container (root) and on the
  dev box `TestAdoptionFailureLeavesTheShimRiderRunning` and all four arms
  of `TestTakeoverAdoptionRedGreen` (both red and both green) run for real
  and pass — the failure note lands on chiefd stderr, the takeover names
  the run refused/unconfirmed, the red seam ends the shim scope, and a
  fixture whose injection did not hold fails fast instead of waiting out
  the window. No `t.Skip`; no product code change unless a test proves a
  real product bug.
  Verify: bash control-plane/test.sh
- **AC6.** Failure 2 is fixed at the check: the `CDT-840 AC2 sidecar lines`
  check in `skills/control-plane/test.sh` passes under BSD `wc` (macOS) and
  GNU `wc` (Linux) by comparing the line count trimmed of whitespace, still
  requires exactly one relocated `slot.release` row (seq, kind, and payload
  intact, row out of the journal, append-only trigger restored, run read
  back at HTTP 200) and fails when the sidecar carries more than one line.
  The sidecar and product code are unchanged.
  Verify: bash skills/control-plane/test.sh
- **AC7.** Scope limit (operator ruling): the diff touches only the tests
  and test helpers in `control-plane/cmd/chiefd` named here and the
  `CDT-840 AC2 sidecar lines` check in `skills/control-plane/test.sh`. A
  product-code change is allowed only if a test proves a real product bug,
  and that bug is named in the ship summary.
- **AC8.** [process] Ship verification and release: push `feat/CDT-850` to
  origin and dispatch `gh workflow run smoke.yml --ref feat/CDT-850 -f
  macos_runner=self`; the run's `control-plane` and `macos` jobs are green
  before ship (the ship council checks those feature-branch receipts; AC1
  and AC2 on master stay post-deploy). Release as a patch through
  `/release` with matching `CHANGELOG.md`, `.claude-plugin/plugin.json`,
  and root `package.json`; no `.db` file, run journal, or render is
  committed.

### CDT-881

  Recorded case (2026-12-18): a suspended CDT-874 was resumed and the resume
  wrote a fresh `lease` row at token 1 for the new owner (`node-agent-1396801`)
  while the journal's last `lease_acquired` still named token 7
  (`node-agent-1364802`). `run.Machine.SuspendClose` drops the lease row
  (`releaseLease`, `DELETE FROM lease`), and the resume's `run.Machine.Claim` →
  `acquireLease` met `journal.ErrNoLease` and inserted token 1 for the resumed
  owner without journaling `lease_acquired` (`leaseNew` writes `run_claimed`
  only for a `new` run). `POST /v1/runs/CDT-874/stop` then presented the
  replayed token 7 against the row's token 1 (`journal.ErrStaleToken`: "stale
  fencing token: presents token 7, current is 1"), and a restart takeover
  journaled token 2 over a replayed token 7 and failed replay (`lease_acquired`:
  token 2, current 7).

- **AC1.** Token continuity on a missing `lease` row: `run.acquireLease` and
  `run.Machine.Claim` allocate from the replayed `journal.State` token when
  `readLease` answers `journal.ErrNoLease` — token 1 with `run_claimed` for a
  `new` run (replayed token 0); token `N` with no new event for an existing run
  whose replayed owner is the caller; and token `N+1` with a `lease_acquired`
  row `{owner, token: N+1}` in the same transaction for an existing run whose
  replayed token is `N >= 1` and whose replayed owner is another owner. No path
  inserts a `lease` row at token 1 for a run whose replayed token is `N >= 1`.
  Whenever a `lease` row exists, its `(owner, token)` equals the replayed
  `(owner, token)`; a `suspended` run carries no row and keeps the last
  replayed owner/token until an acquisition restores it.
  Verify: bash control-plane/test.sh
- **AC2.** After suspend → resume of a run that had at least one takeover
  (replayed token `N >= 2`), `POST /v1/runs/{id}/stop` and `Chief.Stop`
  succeed with 202 / a `StopResult` and land `halted:operator_halt`; they do not
  return `journal.ErrStaleToken`. Stopping a still-suspended run that had at
  least one takeover through the suspended close (`agent.Stop`'s suspended
  branch) succeeds the same way.
  Verify: bash control-plane/test.sh
- **AC3.** After suspend → resume of a run that had at least one takeover, a
  chiefd restart over the same journal (fresh `journal.Engine` and
  `run.Machine`) replays without `journal.ErrStaleToken` on `lease_acquired`,
  takes the run over at a token greater than the replayed token with its own
  `lease_acquired` row, and stops it without a fencing refusal.
  Verify: bash control-plane/test.sh
- **AC4.** A hermetic test in `control-plane/` drives claim (token 1) →
  takeover (token 2+) → suspend (`SuspendClose`) → resume (operator re-claim
  plus `ResumeSuspended`) → stop and asserts at every step that the `lease` row
  `(owner, token)` equals the replayed state `(owner, token)`, every
  `lease_acquired` token is strictly greater than the replayed token, the final
  state is `halted:operator_halt`, and a restart takeover after the sequence
  replays cleanly; no live run journal, `run.db`, or render is committed.
  Verify: bash control-plane/test.sh
- **AC5.** [process] Ship this fix as a patch through `/release`: the Go and
  shell suites (`bash control-plane/test.sh`) pass, `control-plane/VERSION`
  moves `0.9.48` → `0.9.49`, the plugin triple (`CHANGELOG.md`,
  `.claude-plugin/plugin.json`, root `package.json`) matches, and the commit
  carries no `.db` file, run journal, or render; post-deploy, the driver
  verifies on live chiefd that suspend → resume → stop succeeds on a run with
  prior takeovers.

### CDT-854

  Recorded case: the CDT-850 run shipped v2.9.55 past a BC7 `workflow_halt`.
  The ship gate wrote a halt card (council_tier full, though the route said
  skip) and chiefd journaled `run_halted`; 26 seconds later the run wrote a
  second ship-choice card itself — `decision: merge`, `decided_by: operator`,
  `actor: claude-opus-driver`, rationale "driver ruling on BC7 halt …". No
  correction was posted. Cards are files in `.claude/autopilot/<TICKET>.jsonl`
  on the Grok host, so chiefd must be the authority that refuses or quarantines
  a forged operator card, not the skill text alone.

- **AC1.** A run cannot make a card with `decided_by: operator` or `actor:
  claude-opus-driver` stand in `.claude/autopilot/<TICKET>.jsonl` except
  through an operator correction posted to `POST /v1/runs/{id}/corrections`.
  The M13 schema gains the additive-nullable top-level key `correction_seq`
  (after `advisor`; `schema_version` stays 1; `append-card.sh` takes
  `--correction-seq N` and exits 64 when `decided_by == "operator"` or `actor
  == "claude-opus-driver"` and the flag is absent, writing `null` on every
  other card), and the injected correction frame carries the seq of its
  journaled `agent.steer` intent row so the legitimate session can link its
  card. chiefd honors an operator/actor card only when `correction_seq` equals
  the seq of an `agent.steer` intent row journaled for that run at or before
  the card, and — for a card written after a `run_halted` row — one journaled
  after that halt row. chiefd is the sole authority for the link; no
  run-side write stands without it.
  Verify: bash control-plane/test.sh
- **AC2.** After `run_halted` (`workflow_halt`), no new work starts until an
  operator correction or resume arrives. A tool call already running when the
  stop lands may finish — the halt's bar is new work, not the boundary call,
  and that call's own mutation is out of scope. The stop is the halt's
  enforcement point, made at the host transport (the runner is not killed, so a
  later correction resumes the same session): the permission ask refused where
  the host asks, the turn cancelled where it auto-approves. The proof, on a
  session that keeps going past its own halt card: chiefd writes the transport's
  stop frame within a bounded time of the `run_halted` row and the test asserts
  the measured delta against that bound; a session that tries a second tool call
  after the halt never starts it — the attempt is recorded, no `tool_call` frame
  for it lands after the stop, and the file it would mutate is absent; the turn
  the stop targets ends cancelled and the runner stays loaded, so the correction
  resumes that same session. AC1/AC3 (an unlinked post-halt card is refused and
  journaled as a violation) close the rest of "does no more work".
  Host scope, operator-approved deviation (ruling DRIVER-RULING-854-AC2-1),
  amended by CDT-882: the stop is proven on the Grok ACP transport
  (`testdata/grok-acp-halt-stop-frames.jsonl`, probe P-GK-ACP-5) and on the two
  transports CDT-882 probed on 2026-12-20 — Claude Code's stream-json
  `control_request` interrupt (probe P-CC-HALT-1, claude 2.1.352,
  `testdata/claude-code-halt-stop-frames.jsonl` with its control recording) and
  omp's RPC `abort` command (probe P-OMP-HALT-1, omp/19.8.3,
  `testdata/omp-halt-stop-frames.jsonl` with its control recording). Each of
  the three frames is proven to interrupt the in-flight turn and suppress the
  session's next tool call. The proven set is closed: mini-swe — the
  documentation-only host — and any host outside the closed host set carry no
  probe-proven cancel frame, so their stop legs stay inert on those transports —
  fail-closed, nothing is assumed about a frame no probe recorded; no unproven
  seam is built.
  Verify: bash control-plane/test.sh
- **AC3.** A card written by the run after a halt with no operator correction
  in between is refused: every chiefd card reading (halt leg, ship leg, ledger
  phase, ship reading) ignores the unlinked card, its line is quarantined to
  `.claude/autopilot/quarantine/<TICKET>.jsonl` (the append-only ledger is
  never rewritten — M13), and chiefd journals a named violation
  `card_provenance_violation` on an existing journal event kind (no new event
  kind — the SPEC-044 closed-set rule) that the Chief UI serves on the run row
  and run detail.
  Verify: bash control-plane/test.sh
- **AC4.** Pre-answers in the ticket text (`Operator answers` / numbered
  pre-answers) stay valid input for gates autopilot passes by itself
  (`decided_by: auto`); they never answer a BC7 or any operator-only halt. A
  gate that autopilot passes by itself still auto-answers with an `auto` card;
  a BC7 halt with pre-answers present still halts, records a halt card, and
  waits — never an `operator` card, and no operator/actor card exists without a
  correction link.
  Verify: bash skills/autopilot/test-card-validation.sh
- **AC5.** The `/orchestrate` skill text says plainly that the run never
  writes `decided_by: operator` or `actor: claude-opus-driver`, and that a BC7
  (or any operator-only) halt waits for the operator: `skills/orchestrate/
  SKILL.md` (or the step doc it cites, within its line budget) and
  `skills/autopilot/SKILL.md` M13 carry the rule and the `correction_seq`
  field contract.
  Verify: bash skills/autopilot/test.sh
- **AC6.** [process] Release: rebase on `origin/master` before `/release`
  (CDT-855 lands in parallel and touches the correction queue), then re-run
  `control-plane/test.sh` and `skills/control-plane/test.sh`; release as a
  patch through `/release` with matching `CHANGELOG.md`,
  `.claude-plugin/plugin.json`, and root `package.json`; commit no `.db` file,
  run journal, or render. The ship summary names the AC2 host scope as amended
  by CDT-882: the stop is proven on the Grok ACP transport, on Claude Code's
  stream-json route, and on omp's RPC route (the CDT-854 AC2 note cites each
  fixture), and every host outside that proven set keeps an inert, fail-closed
  stop leg with no unproven seam built. Post-deploy: the driver verifies on live
  chiefd that a halted test run cannot land an operator card by itself.

### CDT-880

  Recorded case (2026-12-18, `setup-210.log` row 72): the driver deployed
  chiefd 0.9.43 (`3ac1dfb4`, v2.10.0) over 0.9.42 (`d4d82f17`) while one run,
  CDT-874, was active. `setup.sh` FAILed `controlplane.chiefd.ride` on both
  attempts and rolled back to 0.9.42. The row read `CDT-874: adopted through
  its shim, no new attempt — its shim scope ended (loaded active running
  [systemd-run] /home/devteam/.local/bin/chief-shim serve)` — it both called
  the scope ended and printed systemd's active `list-units` row as the
  evidence. The run survived: its grok process kept running through both
  restarts, `GET /v1/runs/CDT-874` stayed running, and the run moved from
  plan to implement. Its shim was started by chiefd's crash-recovery path:
  the WSL distro restarted twice, chiefd reloaded the session over
  `session/load` (`lease_acquired reason=takeover`, `agent.start attempt 2`,
  `agent.continue`), and that spawn launched the shim through the same
  launcher (`dev-team-shim-<run>-<pid>.scope`). Root cause: on the host's
  systemd (262) `systemctl --user list-units --all --full --no-legend --plain
  -p UNIT --value "dev-team-shim-<run>-*"` ignores `-p UNIT --value` and
  prints the full row (`<unit> loaded active running [systemd-run]
  /home/devteam/.local/bin/chief-shim serve`); `cp_ride_ended_scopes`
  word-splits that row and runs `is-active` on every token, so the unit token
  answers active and the state/description tokens (`loaded`, `active`,
  `running`, `[systemd-run]`, the path, `serve`) answer non-active and are
  reported as ended scopes. The same tokens enter the pre-restart snapshot
  (`CP_RIDE_SCOPES`).

- **AC1.** The ride check calls a scope ended only when systemd reports the
  unit not active or gone, and extracts unit names only from the listing:
  `cp_shim_scope_units` reads each `systemctl --user list-units --all --full
  --no-legend --plain` row for its unit name alone (whatever columns the
  listing carries — `-p UNIT --value` is not honored by `list-units` on
  systemd 262), never word-splits a row, and passes only a unit name
  (`dev-team-shim-<run>-<pid>.scope`) to `is-active`; the pre-restart snapshot
  (`CP_RIDE_SCOPES`) records unit names only. A scope whose `is-active` answer
  is `active` (`loaded active running`) passes: no ended-scope note and no
  ride FAIL on it. A scope is named ended only when `is-active` answers a
  non-active state (`inactive`, `failed`, …) or the unit is freed/absent, and
  the FAIL detail names that exact unit beside the run id. The
  `skills/control-plane/test.sh` fixture's `list-units` answers the real
  full-row shape and cases prove an active full-row scope PASSes the ride row
  with no scope note while a freed or inactive scope still FAILs naming the
  unit.
  Verify: bash skills/control-plane/test.sh
- **AC2.** A hermetic test covers a run whose shim was started by chiefd's
  crash-recovery path and then rides a live upgrade: the restarted chiefd's
  takeover resumes the run over `session/load` (no live shim, journaled
  session id) and spawns its shim (attempt 2+), and a second chiefd restart
  (the upgrade) adopts that same recovery-started shim — the same scope unit
  `dev-team-shim-<run>-<pid>.scope`, the same runner pid, the same journaled
  session, and an `adopted attempt N` stint with no new `agent.start`. Never
  the live `dev-team-chiefd` unit, never the live `run.db`.
  Verify: bash control-plane/test.sh
- **AC3.** [process] Post-deploy: after release the driver runs the live
  upgrade with one run active and verifies `setup.sh` installs the new chiefd
  with no rollback (exit 0, `controlplane.chiefd.ride` PASS with no
  ended-scope detail) and the run keeps its grok pid. The run cannot prove
  this before release; the driver verifies it after release.
- **AC4.** [process] Ship as a patch through `/release`: `bash
  control-plane/test.sh` and `bash skills/control-plane/test.sh` pass,
  `control-plane/VERSION` bumps where the diff touches `control-plane/` (the
  CDT-692 gate fails closed without it), and the plugin triple (`CHANGELOG.md`,
  `.claude-plugin/plugin.json`, root `package.json`) matches; the commit
  carries no `.db` file, run journal, or render.

### CDT-882

  Follow-up to CDT-854 AC2 (DRIVER-RULING-854-AC2-1 item 2: "The driver files
  a follow-up ticket for the other hosts"). CDT-854's halt stop is probe-proven
  on the Grok ACP transport only; Claude Code and omp carry no probe-proven
  cancel frame, so their stop legs stay inert / fail-closed (no frame is
  assumed). This ticket probes each
  host for a cancel frame that demonstrably interrupts an in-flight turn,
  records the probe as a fixture, and wires chiefd's halt path to it with the
  same three-part proof CDT-854 AC2 uses. No event kind, halt, or state vertex
  is added.

- **AC1.** Claude Code probe and fixture: a live probe of the production
  Claude Code launch argv (`claude -p --verbose --input-format stream-json
  --output-format stream-json --include-hook-events --replay-user-messages`,
  `HostClaudeCode`) records the client frame that interrupts an in-flight turn
  and the host's answer: sent mid-turn, the turn ends cancelled and the
  session's next tool call is never issued, where the control run (same
  prompt, no cancel) runs both tool calls and ends its turn on its own. Both
  recordings land verbatim as fixtures
  `control-plane/hostadapter/testdata/claude-code-halt-stop-frames.jsonl` and
  `control-plane/hostadapter/testdata/claude-code-halt-run-control-frames.jsonl`,
  and the host version, probe id, and date are recorded in the host spec
  comment.
  Verify: bash control-plane/test.sh
- **AC2.** Claude Code halt-stop wiring and three-part proof: the Claude Code
  spec gains the probe-proven cancel frame and the decoders its recording
  proves (tool boundary, cancelled-turn end), and the halt stop leg writes
  that frame. A hermetic test over the recorded fixtures proves on the
  production launch path: (a) the cancel reaches the session within
  `cancelLatencyBound` (10 s) of the `run_halted` row, the measured delta
  asserted by name, exactly one cancel frame per tool boundary; (b) a fixture
  session that attempts a second tool call after the halt card never starts
  it — the attempt is recorded, no `tool_call` frame for it lands at or after
  the cancel, and the file it would mutate is absent; (c) the turn ends
  cancelled and the runner stays loaded (same host process and session), so
  an operator correction resumes that same session. The fixture is
  non-vacuous: without a cancel the control session runs its second call.
  Verify: bash control-plane/test.sh
- **AC3.** omp probe and fixture: a live probe of the production omp launch
  argv (`omp --mode rpc`, `HostOmp`) records the client frame that interrupts
  an in-flight turn and the host's answer: sent mid-turn, the turn ends
  cancelled and the session's next tool call is never issued, where the
  control run (same prompt, no cancel) runs both tool calls and ends its turn
  on its own. Both recordings land verbatim as fixtures
  `control-plane/hostadapter/testdata/omp-halt-stop-frames.jsonl` and
  `control-plane/hostadapter/testdata/omp-halt-run-control-frames.jsonl`, and
  the host version, probe id, and date are recorded in the host spec comment.
  Verify: bash control-plane/test.sh
- **AC4.** omp halt-stop wiring and three-part proof: the omp spec gains the
  probe-proven cancel frame and the decoders its recording proves (tool
  boundary, cancelled-turn end), and the halt stop leg writes that frame. A
  hermetic test over the recorded fixtures proves on the production launch
  path: (a) the cancel reaches the session within `cancelLatencyBound` (10 s)
  of the `run_halted` row, the measured delta asserted by name, exactly one
  cancel frame per tool boundary; (b) a fixture session that attempts a
  second tool call after the halt card never starts it — the attempt is
  recorded, no `tool_call` frame for it lands at or after the cancel, and the
  file it would mutate is absent; (c) the turn ends cancelled and the runner
  stays loaded (same host process and session), so an operator correction
  resumes that same session. The fixture is non-vacuous: without a cancel the
  control session runs its second call.
  Verify: bash control-plane/test.sh
- **AC5.** Proven-set gate and inert fallback (hard rule): a host joins the
  proven set only with a passing recorded fixture and end-to-end test. For any
  host whose probe does not demonstrate a frame that interrupts the in-flight
  turn and suppresses the next tool call (Claude Code or omp — including when
  only one of them passes), that host's spec keeps `TurnCancelFrame` nil, the
  halt stop leg writes no frame on that transport, and a test asserts the
  inert / fail-closed reading (no frame encoded, no assumed seam). No unproven
  cancel frame is built for any host.
  Verify: bash control-plane/test.sh
- **AC6.** SPEC-044 § CDT-854 AC2 host-scope deviation note: on the first host
  whose probe fixture and end-to-end proof pass, the deviation note names the
  newly proven host (both hosts if both pass) and cites its fixture, keeps
  every unproven host named inert / fail-closed, and no longer claims the Grok
  ACP transport is the only proven host.
- **AC7.** [process] Ship as a patch through `/release`: `bash
  control-plane/test.sh` passes, `control-plane/VERSION` bumps where the diff
  touches `control-plane/`, the plugin triple (`CHANGELOG.md`,
  `.claude-plugin/plugin.json`, root `package.json`) matches, the commit
  carries no `.db` file, run journal, or render, and the ship summary states
  per host (Claude Code, omp) whether the cancel frame was probe-proven and
  wired or stays inert / fail-closed.
### CDT-884

  Recorded case (2026-12-20, read-only sessions): a new
  `grok agent --always-approve stdio` run journals `agent.premise` outcome
  `delivered: true` when the first `session/prompt` bytes go out, while the
  session never starts a model turn. CDT-880
  (`01a28f29-6ad9-7d72-a7c4-34099775ab9f`) emits `mcp_init_completed` at
  16:36:27.721Z and no `turn_started` until 17:26:58Z (after the driver's
  `DRIVER-NOTE-880-PREMISE`); CDT-872 (`01a29179-0905-70f1-a961-674da6e85fa2`)
  emits `mcp_init_completed` at 03:22:42.366Z and `turn_started` at
  03:23:54.466Z after `DRIVER-NOTE-872-PREMISE`; CDT-884
  (`01a2928e-4936-7c00-8b16-850cade1590f`) repeats the shape (2m36s). The
  session's ACP updates show why: the premise `/orchestrate <ID> --tier=light
  …` is answered locally by the CLI's slash-command resolver
  (`agent_message_chunk`: `/orchestrate names more than one skill; run
  /dev-team-edge:orchestrate or /dev-team:orchestrate.`), immediately followed
  by `turn_completed` (elapsed 34–180 ms) and no model turn; `chat_history`
  holds no premise user turn. `turn_started` lives in the host's
  `~/.grok/sessions/<escaped-cwd>/<sessionId>/events.jsonl`, not as an ACP
  `session/update` frame (no `turn_started` sessionUpdate appears in the local
  session corpus). The adapter closes on write-to-wire, and the run idles
  until the driver's correction or the 45–50-minute stall watcher.

- **AC1.** A hermetic fake Grok ACP session that accepts the first
  `session/prompt` but starts no turn until a second prompt keeps
  `agent.premise` open: the intent row lands, and its outcome does not close
  `delivered: true` until the documented turn-begin witness lands (the witness
  probe P-GK-PREMISE pins and records under
  `control-plane/hostadapter/testdata/`). Once the second prompt starts turn 0
  the outcome closes `delivered: true`; while no turn begins the run never
  reads `running` with a silent session for tens of minutes — within the bound
  (120 s production default, SPEC-065 ### CDT-909; pinned by the probe) the
  premise closes on the witness or closes `delivered: false` with a named
  cause.  
  Verify: bash control-plane/test.sh
- **AC2.** On the same fake, after `mcp_init_completed` with no turn-begin,
  chiefd takes the arm the live probe P-GK-PREMISE picks and proves it
  hermetically: either (a) it holds the first `session/prompt` until MCP init
  completes and writes it once, and that prompt starts turn 0, or (b) it
  writes a second `session/prompt` automatically within the bound and
  that second prompt starts turn 0. In both arms the turn carries the
  orchestrate premise (the premise text is present, not dropped and not
  replaced by an empty kick), and a frame write alone never closes
  `agent.premise delivered: true` while no turn began.  
  Verify: bash control-plane/test.sh
- **AC3.** [process] Live Grok post-deploy check on
  `grok agent --always-approve stdio` (throwaway ticket or probe run): after
  the handshake, `chat_history` contains the premise (`/orchestrate …` or the
  premise text) as a user turn and `events.jsonl` has `turn_started` with
  `turn_number: 0` without a driver correction, within the bound (well
  under 30 s on the probed host after `mcp_init_completed`, never 45–50 min). The `/release` gate
  artifact records probe P-GK-PREMISE's pinned recording, the turn-begin
  witness, and the arm it picked.
- **AC4.** A test pins write-to-wire ≠ delivered: a `session/prompt` whose
  bytes the child's stdin accepted (`proc.Steer` returns nil) but whose
  turn-begin witness does not land within the bound journals no
  `agent.premise` outcome `delivered: true`; the outcome closes `delivered:
  false` with a cause naming the missing turn-begin past the bound, and closes
  `delivered: true` only after the witness lands. No journal row records
  `delivered: true` for the frame write alone.  
  Verify: bash control-plane/test.sh
- **AC5.** CDT-854's halt-stop seam and CDT-883's `operator_ask` park stay
  unchanged: `--always-approve` stays on the Grok launch and resume argv, the
  premise wait writes no `session/cancel` frame, a parked `operator_ask` run
  is not closed, cancelled, or answered by the new bound, and the existing
  CDT-854 and CDT-883 regression tests pass unchanged.  
  Verify: bash control-plane/test.sh
- **AC6.** [process] Ship as one patch through `/release`:
  `control-plane/VERSION` bumps (the CDT-692 gate), the plugin version triple
  (`CHANGELOG.md`, `.claude-plugin/plugin.json`, root `package.json`) matches,
  the release commit subject ends `(CDT-884)`, and no run journal, `.db` file,
  or render is committed. Decision cards record a driver-sent correction with
  actor `claude-opus-driver` and `decided_by: operator`; autopilot gates stay
  `decided_by: auto`; never `decided_by: user`.
- **AC7.** A local slash-command reply is not a turn-begin: a fake session
  that answers the first prompt locally (prompt echo + local
  `agent_message_chunk` + `turn_completed` with no model turn — the
  `/orchestrate names more than one skill` shape recorded on CDT-880 and
  CDT-884) leaves `agent.premise` open and the shipped arm applies; the live
  prompt form the probe pins starts a real model turn (AC3), not the local
  hint again.  
  Verify: bash control-plane/test.sh
- **AC8.** Hosts whose spec names no turn-begin decoder (Claude Code
  stream-json, omp) keep the shipped write-side closure (CDT-665/CDT-828
  fail-open, no new wait); a host whose spec names one applies the witness
  wait. CDT-665's re-delivery rule holds: an `agent.premise` pair left pending
  between frame write and turn-begin is performed once by re-adoption, and a
  pair closed on the witness writes no second premise prompt. No new event
  kind and no new halt reason is added; `agent.premise` and
  `premise_undelivered` remain the records.  
  Verify: bash control-plane/test.sh
- **AC9.** A fake Grok ACP session that emits `mcp_init_completed` and no
  turn-begin within the bound surfaces a named no-turn stall reading
  the driver can observe on the existing run status/checks surface without
  waiting for the 45–50-minute stall watcher, and the premise closes
  `delivered: false` with that named cause. The bound is a named constant
  with a test-overridable seam (production default 120 s —
  `DefaultPremiseTurnBeginWait` — settable from chiefd's config as
  `premise_turn_begin_wait_s`; SPEC-065 ### CDT-909).  
  Verify: bash control-plane/test.sh

### CDT-859

  A Chief-routed Grok run whose session stops working still heartbeats: the
  heartbeat is the node-agent supervisor's, not the model session's, so the
  watchdog and the checks reading never see an idle turn (`Checks` reads
  `Stalled` and `NoProgress` only). The driver's `.claude/driver/stall-watch.sh`
  finds these runs by hand (`TURN-IDLE` / `IDLE` / `LEFT-RUNNING`). This fold
  gives chiefd the host-session reading behind one interface and raises the
  `idle_turn` finding, with the finished-workflow check first. It acts on
  nothing: nudge, retry, and question stay CDT-860.

- **AC1.** Host-session liveness behind one interface. chiefd reads liveness
  per run through a session-liveness reader behind one interface (a
  `SessionLiveness` seam in `control-plane/chief`), not the supervisor
  heartbeat alone, from four sources: (a) the run's Grok host-session event
  log (`~/.grok/sessions/<urlPathEscape(cwd)>/<session id>/events.jsonl`) —
  the newest `turn_started`, tool call (`tool_started` / `tool_completed`),
  and `turn_ended` timestamp and kind; (b) running-subagent state under the
  session's `subagents/*/meta.json` (`"status": "running"`); (c) output lines
  — the run's transcript (`chat_history.jsonl`, the `transcriptLocate` file)
  last line / mtime; (d) worktree commits — the newest commit time on a
  worktree under `$MROOT/.worktrees/` whose branch or slug names the run's
  ticket. The session id resolves the way chiefd already resolves it
  (`SessionIDFromEvents` / `takeoverSessionID`); a candidate session whose
  `system_prompt.txt` opens with `You are a Grok Build subagent` never stands
  in for the run's parent session. The reader is selected by the run's host;
  Claude Code and omp return the explicit no-reading result (unwired here),
  never a guessed liveness. A missing, unreadable, or unsafe session tree
  (the `sanitizeSessionID` / `within` guards) answers no reading, never an
  error and never a false idle.
  Verify: bash control-plane/test.sh
- **AC2.** The `idle_turn` finding. On the chief's watch cadence
  (`DefaultWatchInterval`, beside `TakeoverScan`, `ScanCardProvenance`, and
  `ScanHalts`; no new cadence knob), a run whose host-session reading holds
  all three — the last session event is `turn_ended` with `outcome:
  "completed"`, no subagent is running, and the run is still `running` — ten
  minutes after that turn-end stamp (a named default bound of 10 min, the
  `DefaultNoProgressLimit` value, with a test-overridable seam; production
  default 600 s) raises `idle_turn`. The finding is journaled once per idle
  episode on the run as a `repair` row with `target: "idle_turn"` (the
  CDT-854 `card_provenance_violation` pattern: SPEC-044's closed event-kind
  set is unchanged, no new kind, no halt reason, no state transition, no
  retry budget), idempotent per episode on the run id and the turn-end stamp
  with the observation carrying that stamp; a newer session event ends the
  episode. The checks reading carries `idle_turn: true` on `GET /v1/checks`
  beside `stalled` and `no_progress`, and the Chief UI shows it on the run
  (the existing checks fold / run card and detail, chief-linear tokens; no
  new page). A finding raises no nudge, retry, or question (CDT-860).
  Verify: bash control-plane/test.sh
- **AC3.** On `idle_turn`, the finished-workflow check runs first and reuses
  the CDT-812 close path. chiefd reads two finish signals: (a) shipped — the
  run's ticket autopilot ledger (`$MROOT/.claude/autopilot/<ticket>.jsonl`)
  holds a `ship-choice` card with `decision: "merge"` (the ledger-set read
  CDT-812 AC3 uses) and a release tag for the run's ticket stands on origin,
  read offline from `refs/tags/v<X.Y.Z>` peeled to a commit that equals the
  version token's `refs/remotes/origin/master` commit naming the ticket
  (CDT-906; no network, no fetch refspec) (the CDT-812/CDT-826 read);
  or (b) banner — the run's final output carries
  `Orchestration complete for <the run's own ticket>` (the CDT-805
  ticket-matched banner grammar). When one stands, the run becomes
  `completed` through the existing close path: its slot is released,
  `run_completed` carries `result.signal` `"shipped"` or `"banner"` with the
  matched evidence, the host process is stopped, the run files are removed,
  and no halt row lands. A ledger ending in another verdict, a `merge` card
  with no release tag on origin, a tag without the ticket, a banner for
  another ticket, and every failed or absent read complete nothing and raise
  the finding only.
  Verify: bash control-plane/test.sh
- **AC4.** No `idle_turn` on a run that is not an idle running session: a
  halted run (`halted:*`), a `suspended` run, a `claimed` run, and a run
  waiting for a slot (`queue.SlotWaiting` in the slot ledger) never raise it.
  A run with a live subagent (`"status": "running"` in `subagents/*/meta.json`),
  a run whose last session event is a turn start or a tool call, a run whose
  turn ended less than ten minutes ago, and a run whose host has no wired
  reader (Claude Code, omp) or no readable session tree raise no finding.
  Verify: bash control-plane/test.sh
- **AC5.** The suite covers the named cases and the guards with hermetic
  fixtures under `control-plane/` (temp root, ephemeral port, fixture
  `~/.grok/sessions` tree, never the live chiefd or journal): (a) an idle turn
  raises one `idle_turn` row, serves `idle_turn: true` on `/v1/checks`, and
  renders on the run; (b) a finished run closes — both the ship signal
  (`ship-choice` `merge` plus an origin release tag) and the banner signal
  each land `run_completed` (`signal` `"shipped"` / `"banner"`), state
  `completed`, slot released, host stopped — and each negative guard leaves
  the run running with the finding only; (c) a run with a live subagent raises
  no finding; (d) a halted run, a suspended run, and a slot-waiting run raise
  no finding; with the 10-minute bound pinned by an injected clock (9m59s no
  finding, 10m finding), re-tick dedupe (one row per episode), and a subagent
  session id never standing in for the parent session.
  Verify: bash control-plane/test.sh
- **AC6.** [process] Post-deploy, the driver verifies on the live chiefd
  after the release that a real idle turn raises `idle_turn` within 11 minutes
  (the 10-minute bound plus one watch tick of slack); the result is recorded
  in this spec's Validation as post-deploy, not UNVERIFIED.
- **AC7.** [process] Ship as a patch with `/release`; the release gate passes
  with `bash control-plane/test.sh` green (a ship-gate failure only in a test
  package the diff does not touch — CDT-866: `TestSuspendBlockers*`,
  `TestCdt874ShimIdle*` — is named in the halt and not fixed here); the diff
  commits no run journal, `.db` file, render, or shell/SQL-named file; decision
  cards follow operator answers 5–6 (actor `claude-opus-driver` with
  `decided_by: operator` records a driver-sent correction; autopilot's own
  cards stay `decided_by: auto`; never `decided_by: user`; the run writes
  neither an operator nor a `claude-opus-driver` card itself).

### CDT-860

  Built on what shipped: CDT-859 (`idle_turn` finding, finished-run close) and
  CDT-888 (delivered corrections close `injected`, failed ones clear on
  progress or acknowledgment). This fold gives every finding the ticket names
  a bounded recovery ladder — nudge, retry, wait out a model outage, then ask
  the operator — acting on the CDT-859 `idle_turn` finding and on runner,
  handshake, model-server, and turn-error readings the journal and host
  session already carry. No second idle detector; chiefd makes no model calls;
  the model server is never unlocked or restarted. Each ladder step is one
  `repair` journal row the Chief UI run timeline shows, and no ladder loops
  without a limit.

- **AC1.** Bounded ladder core, journal row per step, and UI timeline. One
  recovery-ladder engine in `control-plane/chief` (`recovery.go`) carries a
  closed set of ladder kinds — `idle_turn`, `lease_lost`, `handshake_failed`,
  `model_outage`, `turn_error`, `premise_undelivered` — each a finite ordered
  step list with a named
  step ceiling and named time bounds (named constants with test-overridable
  seams; production defaults inside the ticket shape). Every step writes one
  `repair` journal row (existing `repair` kind: the closed event-kind set is
  unchanged, no new event kind, no new halt reason, no schema bump) whose
  `target` names the ladder and whose `Observation` names the step and its
  outcome, idempotent per run, episode, and step across watch ticks and
  chiefd restarts (`AppendChecked` key). No ladder re-enters a step without
  durable progress newer than that step's stamp or an operator action, and
  every ladder ends at its operator question or resume step. The Chief UI run
  timeline shows each ladder step row with its ladder/step words, reusing the
  existing timeline/detail rendering and chief-linear tokens (no new page),
  proven by a web lane test (updating the `TIMELINE_MARK_KINDS` pin in
  `web/test-chief-runs.sh` where the rendering reads it). chiefd makes no
  model calls in any ladder. The `premise_undelivered` ladder is defined by
  `SPEC-067 ### CDT-918` (CDT-918). Every ladder action also skips a superseded
  run — a newer `-rN` of the same ticket exists or the run is terminal —
  journaling one idempotent `skipped` step row naming the newer run
  (`SPEC-068 ### CDT-920` AC1/AC3; CDT-920).
  Verify: bash control-plane/test.sh
- **AC2.** `idle_turn` ladder. It acts only on the CDT-859 `idle_turn` finding
  for a `running`, non-finished run (no second idle detector; the CDT-859
  finding, its 10-minute bound, and its finished-run close are unchanged).
  Step 1 sends a nudge correction through the existing correction path with
  the exact text `"Your last turn ended without a tool call. Continue your
  plan, or raise a halt card if you have a question."`; step 2 sends a second
  nudge 10 minutes after the first (named default with a test-overridable
  seam); step 3 raises an operator question: one `repair` row naming the
  question step, served `needs_operator: true` with the question text, and no
  further nudge or automatic step for that episode. Durable progress newer
  than the question stamp (a session turn/tool/output or worktree commit,
  never a heartbeat) or an operator action ends the episode; a finished run
  closes through CDT-859's close path and receives no nudge.
  Verify: bash control-plane/test.sh
- **AC3.** Nudge and resume-correction delivery to a session that halted
  mid-turn. On the S118 shape — a loaded session whose turn ended `turn_ended`
  `outcome: cancelled` with `cancellation_category: mid_turn_abort`,
  `trigger: shutdown`, and which starts no new turn on its own — a ladder
  correction is written to the session and closes delivered: the CDT-888
  witness (echo or turn-begin) closes it `injected`, or the host answers, both
  on the still-running session and after a resume of the same loaded session.
  It does not sit unwritten or close `failed` (`no delivery within 5m0s`)
  while the session is loaded and reachable; a session that genuinely never
  answers still closes `failed`, named per CDT-888. The witness and `open`-flag
  rules of CDT-888 are otherwise unchanged.
  Verify: bash control-plane/test.sh
- **AC4.** Dead runner on a `running` run (`lease_lost` ladder). chiefd
  reconciles on the watch cadence (`DefaultWatchInterval`, not only at
  startup); a `running` run whose recorded host runner process is dead (the
  run's recorded runner PID probed dead, not the supervisor heartbeat) is
  halted `lease_lost` through the state machine — the existing reason's
  budget is 1 — which releases the run's slot in the same transaction, then
  the ladder retries within that budget through the existing resume/re-spawn
  route with the premise carried; when the budget is spent or the retry
  fails, it raises the operator question (`repair` row plus served
  `needs_operator: true`) and stops. Reconciliation runs ahead of takeover so
  a dead-runner running run lands this ladder rather than a `stalled` halt or
  a silent re-spawn, and a run with a live runner never halts. `SPEC-080 ###
  CDT-962` AC6 amends the dead-runner pass: a boot whose probes find at least
  one recorded runner PID and every one of them dead at once is a host restart
  — that `lease_lost` halt carries the additive `host_restart: true` and spends
  none of the reason's budget, and the ladder resumes the same run on its
  journaled session with no new `-rN`; an operator `/resume` of a
  `halted:lease_lost` run whose journaled session is intact is allowed whatever
  the remaining budget (`SPEC-080 ### CDT-962` AC7), while a run with no
  journaled session keeps the `ErrNoJournaledSession` refusal.
  Verify: bash control-plane/test.sh
- **AC5.** `handshake_failed` off a boot gets automatic retries per boot.
  After a chiefd boot, a run halted `handshake_failed` receives automatic
  retries in that boot through the existing resume/re-spawn route (the retry
  allowance is per boot, journaled or derived from the boot's start, never a
  lifetime counter). `SPEC-080 ### CDT-962` AC1 amends the per-boot allowance
  to 3 (`DefaultHandshakeRetriesPerBoot = 3`) with growing backoff 30 s, 2 min,
  5 min measured from the halt row and `RetryBudgets["handshake_failed"] = 3`;
  after the third failure the ladder raises the operator question once and
  stops, with no further automatic retry. A new boot grants a fresh allowance;
  the ladder never loops unbounded across boots.
  Verify: bash control-plane/test.sh
- **AC6.** Model-server outage ladder (`waiting_model`). When the model server
  is down or refusing (for example HTTP 409 `locked`, or no answer), the
  affected running runs go to `waiting_model` — a served reading on
  `/v1/checks`, run status, and the Chief UI, plus a `repair` journal row
  naming the ladder step — with no halt row, no state transition, and no retry
  budget spent. chiefd probes the server read-only every 60 s (named default
  with a test-overridable seam) and resumes affected runs when the server
  answers (a `resumed` step row; runs return to normal watch/ladder handling).
  After 30 minutes continuously down (named default with a seam) it raises the
  operator question once, and when the server answers later it still resumes
  the waiting runs. chiefd makes no model completion call and never unlocks or
  restarts the model server: the probe is a read-only health/models request
  only, never `POST /unlock` and never a restart; the probe endpoint is pinned
  empirically from host evidence before it becomes the production default, and
  an unknown or unreadable probe fails closed (no `waiting_model`).
  Verify: bash control-plane/test.sh
- **AC7.** Turn-error ladder (`max_tokens`, `loop-guard`). A model turn that
  ended in error on a `running`, non-finished run — the pinned `max_tokens`
  (`max_tokens_truncation`) and `loop-guard` error kinds read from the host
  session evidence — gets one resume correction through the correction path
  with the exact text `"Resume from your last step. Continue."`, per episode
  and idempotent. A second qualifying turn error with no durable progress
  between raises the operator question and stops: no second resume correction,
  no halt, and no retry budget spent. The error-kind reading extends the
  existing host-evidence reader (no second idle detector) and fails closed on
  unknown or absent error kinds; an ordinary successful turn or a non-error
  turn end triggers nothing. The `loop-guard` host token is pinned empirically
  before it becomes a qualifying default.
  Verify: bash control-plane/test.sh
- **AC8.** Tests cover every ladder to its last step. Hermetic fixtures under
  `control-plane/` (temp root, ephemeral httptest servers, fixture host
  sessions, injected clock, never the live chiefd or journal) prove each
  ladder through its final step and its stop: `idle_turn` nudge 1 → second
  nudge at 10 minutes → question; `lease_lost` dead-runner halt with slot
  release → retry → budget spent or retry failure → question; per-boot
  `handshake_failed` retry → second failure same boot → question → fresh
  allowance after a new boot; model outage `waiting_model` with no budget
  spent → 60 s probe → resume → 30-minute question → late answer resumes;
  turn error one resume correction → second error → question; S118-shape nudge
  delivery on a loaded mid-turn-halted session before and after resume. The
  tests also pin the step ceiling, re-tick and restart idempotency, negative
  arms (live runner, ordinary turns, unknown error kinds, readable only when
  evidence exists), the Chief UI timeline rendering through a web lane, and
  that the model probe issues only read-only requests (no `POST /unlock`, no
  restart, no completion call).
  Verify: bash control-plane/test.sh
- **AC9.** Shipped surfaces stay compatible. CDT-859's `idle_turn` finding
  and finished-run close, CDT-884's premise closure, CDT-888's `injected`
  closure and `open` flag, the parked `operator_ask` / `workflow_halt` resume
  behavior, and the closed event-kind and halt-reason sets stay unchanged
  (ladder steps ride existing `repair` rows; `lease_lost` and
  `handshake_failed` already exist), and every other existing finding or halt
  (`card_provenance_violation`, `premise_undelivered`, `reconcile_failed`,
  `budget_exhausted`, `stalled`, `operator_halt`, `workflow_halt`,
  `operator_ask`) keeps its shipped path — no new ladder is added for it in
  this ticket. The sole exception is the `premise_undelivered` resend ladder
  cross-pointed to `SPEC-067 ### CDT-918` (CDT-918); its halt reason and every
  other existing finding or halt keep their shipped paths. The parked slot hold
  and the stop valid-from set are amended by `SPEC-068 ### CDT-920` AC5/AC6
  (CDT-920).
  Verify: bash control-plane/test.sh
- **AC10.** [process] Post-deploy, the driver verifies on the installed chiefd
  the ladders only it can prove (at minimum an `idle_turn` episode walking
  nudge → nudge → `needs_operator`, and a model-outage `waiting_model` pause
  and resume); the results are recorded in this spec's Validation as
  post-deploy, not UNVERIFIED, as part of the `/release` fold.
- **AC11.** [process] Ship as a patch with `/release`;
  `bash control-plane/test.sh` is green (a ship-gate failure only in
  `TestSuspendBlockers*` or `TestCdt874ShimIdle*` (CDT-891) is foreign: named
  in the halt, not fixed here); the diff commits no run journal, `.db` file,
  render, or shell/SQL-named file; decision cards follow operator answers 3–4
  (a card recording an answer the driver sent as a correction uses actor
  `claude-opus-driver`, `decided_by: operator`; autopilot's own cards stay
  `decided_by: auto`; never `decided_by: user`; the run writes neither an
  operator nor a `claude-opus-driver` card itself).

### CDT-889

  Built on what shipped: CDT-829/840/880's shim adoption and ride check,
  CDT-891's cancelled-leg quiet-shutdown release (`Agent.releaseLoopCancel` —
  the 2026-12-21 incident's runner SIGKILL at chiefd stop), CDT-860's per-boot
  `handshake_failed` ladder (`ScanHandshakes`), and CDT-861's self-deploy
  resume path. This fold sizes a `session/load` reload's captured-session-id
  wait to the session it loads, routes a reload failure through the existing
  handshake ladder (no second retry path), and makes the ride check name every
  pre-restart active run's real outcome. No new event kind, halt reason, retry
  budget, or ladder.

- **AC1.** A `session/load` resume waits for its captured session id under a
  named reload bound sized from the resumed session. On every `session/load`
  reload (takeover reload, automatic or operator resume, CDT-861 self-deploy
  resume), the handshake wait for the captured session id uses a named reload
  bound sized monotonically from the resumed session's on-disk size (the host
  session tree's `events.jsonl`/session directory bytes, read through the
  shared session-tree resolver) between a named floor and a named ceiling, with
  the bound for a large session above 30 s; a session whose size cannot be read
  uses a named default above 30 s. The wait is a named constant/helper with a
  test-overridable seam; the reload sizing is unchanged. A plain `session/new`
  start instead uses the per-host `host_session_wait_s` start bound defined by
  SPEC-070 (`grok` defaults to 120 s; every other host keeps
  `DefaultPremiseSessionWait` = 30 s). Hermetic fixture: a large fake session whose
  `session/load` answers past the 30 s premise wait (on the wait clock) and
  inside the computed reload bound captures the session id, journals the same
  session in `agent.session` and the `agent.continue` turn, and continues the
  run with no `handshake_failed` halt; an answer past the bound halts
  `handshake_failed` with a cause naming the reload bound.
  Verify: bash control-plane/test.sh

- **AC2.** A failed reload lands `halted:handshake_failed` and chiefd resumes
  the run once by itself through the existing CDT-860 per-boot handshake
  ladder, with no second retry path. When a reload exceeds the AC1 bound, the
  run halts `handshake_failed` with a cause naming the reload bound; the next
  watch tick's `ScanHandshakes` grants its one automatic retry of that boot
  through the shipped `c.Resume` → `session/load` route (no second ladder, no
  separate retry allowance, no budget change; `RetryBudgets["handshake_failed"]
  = 1` stays the machine's lifetime operator budget). The resumed attempt waits
  under the AC1 reload bound, loads the same journaled session (same session
  id in `agent.session`, `agent.continue`), and continues with no manual
  `POST /resume`. A second `handshake_failed` in the same boot raises the
  operator question once and stops, with no second automatic retry; a new
  chiefd boot resets the allowance. A reload that fails for a reason other than
  the wait (for example a host JSON-RPC error) takes the same ladder.
  Verify: bash control-plane/test.sh

- **AC3.** The ride check (`controlplane.chiefd.ride`) lists every run that
  was active before the restart and names each one's outcome; "no run was
  riding" appears only when the snapshot read succeeded and was empty.
  `cp_ride_snapshot` enumerates the pre-restart active set (`running` /
  `claimed` states at snapshot time) from the run journal itself — a failed,
  timed-out, or unreadable snapshot read (board or journal, including a
  per-run state read failure) is recorded as an unreadable snapshot and makes
  the ride row FAIL naming the unreadable read, never an empty set. For each
  pre-restart active run the row reports exactly one outcome: `rode through`
  (adopted through its shim, no new attempt — PASS), `reloaded` (the same
  journaled session reloaded over `session/load` with `agent.continue` and the
  run continuing — WARN), `halted` (a `run_halted` row in the ride window,
  naming its halt reason — FAIL), `unreadable` (FAIL), or `done` (terminal
  before the restart landed). The SPEC-070 CDT-957 exception is a ride-window
  `handshake_failed` halt for a run whose journal has no `agent.session` row:
  it is a named **WARN** naming the run id, the halt reason, and that the run
  never had a session, not a rollback trigger. A halt of a run that had a
  session stays a FAIL that rolls back. Hermetic fixtures in
  `skills/control-plane/test.sh` cover a failed/unreadable snapshot read with an
  active run (never "no run was riding"), a run that rode through, a reloaded
  run, both sessionless-WARN and session-bearing-FAIL `handshake_failed`
  shapes, an unreadable journal verdict, and a readable empty snapshot that
  alone prints "no run was riding".
  Verify: bash skills/control-plane/test.sh

- **AC4.** A live upgrade prefers riding the active runner through; a restart
  without a live shim reloads the journaled session before any fresh re-spawn.
  On a chiefd restart with an active shim-backed run, the quiet shutdown
  detaches the shim and the takeover adopts the same runner (same shim scope,
  same runner pid, same attempt — `adopted attempt N`, no new `agent.start`, no
  new shim scope, no runner exit); a cancelled supervision leg during shutdown
  never stops a shim or adopted runner (CDT-891's release stays pinned). When
  no live shim answers but the journal names a host session and the host has a
  resume route, the takeover reloads that same session via `session/load` under
  the AC1 bound (same session, `agent.continue`) rather than a fresh
  `session/new` re-spawn; a fresh `agent.start` with no journaled session
  remains the last fallback. A hermetic chiefd-restart fixture proves the
  adoption arm, the reload arm (the AC1 bound, no fresh session), and that an
  adoption leg failure detaches rather than stops the runner.
  Verify: bash control-plane/test.sh

- **AC5.** [process] Post-deploy, the driver verifies on the live chiefd after
  the release that a live `setup.sh` upgrade with one run mid-turn leaves that
  run still working with no manual resume; the result is recorded in this
  spec's Validation as post-deploy, not UNVERIFIED.
- **AC6.** [process] Ship as a patch with `/release`;
  `bash control-plane/test.sh` and `bash skills/control-plane/test.sh` are
  green (a ship-gate failure only in a test package the diff does not touch is
  foreign: named in the halt, not fixed here); the diff commits no run journal,
  `.db` file, render, or shell/SQL-named file; decision cards follow operator
  answer 5 (actor `claude-opus-driver` with `decided_by: operator` records a
  driver-sent correction; autopilot's own cards stay `decided_by: auto`; never
  `decided_by: user`; the run writes neither an operator nor a
  `claude-opus-driver` card itself).

### CDT-952

  Recorded case (dogfood-host-smoke-omp, 2026-12-27, omp 19.8.14): a routed
  omp `idea` run journaled its premise `delivered: true` while chiefd saw none
  of the session — no `agent.session` row, `/v1/runs/{id}/output` served zero
  lines, no turn end, a correction stayed `queued` forever, and `/v1/checks`
  read `no_progress`. On `omp --mode rpc` the route emits no
  `{"type":"session"}` frame, `prompt_result` answers only a `prompt` start (a
  `steer` start ends on `agent_end`), and the adapter's omp evidence spanned
  18.7.0–19.8.14.

- **AC1.** omp's first-turn frame is the RPC `prompt` command
  (`{"type":"prompt","message":…}`), and a correction stays the `steer`
  command. The omp turn-end decoder reports an ended turn for a `prompt` start
  and a `steer` start alike: it reads the `agent_end` frame omp 19.8.14 emits
  at the end of every agent turn as well as the `prompt_result` a `prompt`
  start answers, so a steer-start stream with no `prompt_result` ends its turn
  on `agent_end` (turn ended and idle become true). A hermetic replay of the
  recorded 19.8.14 `prompt` and `steer` streams proves both, and
  `PremiseRoute(HostOmp)` renders `prompt` while `SteerFrame` renders `steer`.
  Verify: bash control-plane/test.sh
- **AC2.** omp's session id is decoded from a frame the RPC route actually
  emits: the `response` to the client's `get_state` command (`type:
  "response"`, `command: "get_state"`, `data.sessionId`), which chiefd writes
  at launch. The decoder keeps the headless `-p --mode json` route's
  `{"type":"session","id":…}` frame for resume; the RPC route no longer waits
  for a `{"type":"session"}` frame. A hermetic replay of the recorded 19.8.14
  `ready`, `get_state` response, `prompt` and `steer` streams captures the id
  and journals `agent.session` without waiting for a turn end.
  Verify: bash control-plane/test.sh
- **AC3.** With the session id journaled, `/v1/runs/{id}/output` and its
  `/output/stream` feed serve the run's omp transcript lines — the `message`
  records Chief's `decodeOmp` renders — and the capture's text tail carries
  the `text_delta` text as it streams, before the turn-end frame lands.
  Hermetic proofs: a replay of the recorded 19.8.14 `text_delta` stream fills
  `SessionTail` with the delta text before `agent_end`, and a seeded omp
  session transcript with a journaled session id makes `/v1/runs/{id}/output`
  return the assistant text lines instead of zero lines.
  Verify: bash control-plane/test.sh
- **AC4.** A correction posted after an omp turn is delivered and answered:
  once the turn-end frame (`agent_end`) marks the session idle, the queued
  correction is written as the RPC `steer` command, closes its `agent.steer`
  outcome `delivered: true` (the transport's write-side closure, no request
  id), and the recorded 19.8.14 steer stream records it as a user message in
  the following agent turn, whose own `agent_end` restores idle; a correction
  posted mid-turn waits for the next boundary. A hermetic fake omp session
  emitting the recorded prompt start, `agent_end`, the steer response and the
  following `agent_end` proves both the delivery and the second turn's end.
  Verify: bash control-plane/test.sh
- **AC5.** At omp launch chiefd probes `omp --version` (`omp/19.8.14` on
  stdout), parses the version through a test seam, and compares it with the
  probed range carried by the omp host spec — the closed interval from the
  oldest to the newest recorded probe version, 18.7.0 through 19.8.14. A
  version inside the range journals nothing; a version outside it (above
  19.8.14 or below 18.7.0) or an unparseable/failed probe still launches the
  session and journals exactly one `host_version_unverified` warning row for
  the run (the existing `repair` kind, idempotent per run, no halt or state
  change). No version probe is added for Grok or Claude Code.
  Verify: bash control-plane/test.sh
- **AC6.** `docs/internal/omp-host.md` records the omp 19.8.14 evidence: the
  frame table for a `prompt`-first and a `steer`-first stream (`prompt_result`,
  `session`, `text_delta`, `turn_end`/`agent_end` counts — 1/0/1/1 vs
  0/0/1/1), that the RPC route emits no `{"type":"session"}` frame and
  `ready` names no session id, that the session id comes from the `get_state`
  response `data.sessionId` (or the session record omp writes), the
  `omp --version` shape, and the probed range 18.7.0–19.8.14 with probe
  id/date.
- **AC7.** Grok and Claude Code behaviour is unchanged: the existing
  recorded-fixture hostadapter tests and the agent end-to-end legs for both
  hosts pass unmodified, and the new decoders are omp-only
  (`SessionIDFromLine`, `TurnEndFromLine`, premise frame) with the shared
  response-answer path untouched.
  Verify: bash control-plane/test.sh
- **AC8.** [process] Post-deploy, the driver verifies on the live chiefd after
  the release that a routed omp `idea` run on this box journals its session id
  within 10 s, serves output lines in `/v1/runs/{id}/output`, and detects the
  turn end; then that a correction sent after the first turn is delivered
  (journal `delivered: true`, omp's session file records it as a user message)
  and answered. Recorded in this spec's Validation as post-deploy, not
  UNVERIFIED.
- **AC9.** [process] Ship as a patch through `/release`: `bash
  control-plane/test.sh`, `bash tools/spec-lint.sh` and docs-drift pass,
  `control-plane/VERSION` bumps where the diff touches `control-plane/`, the
  plugin triple (`CHANGELOG.md`, `.claude-plugin/plugin.json`, root
  `package.json`) matches, the commit carries no `.db` file, run journal, or
  render, and decision cards follow operator answer 5 (driver-relayed
  correction: actor `claude-opus-driver`, `decided_by: operator`;
  autopilot-passed gate: `decided_by: auto`; never `decided_by: user`; the run
  writes neither an operator nor a `claude-opus-driver` card itself).

## Notes — CDT-884

- Filed AC map: filed AC1 → AC1; filed AC2 → AC2; filed AC3 → AC3; filed AC4
  → AC4; filed AC5 → AC5; filed AC6 → AC6. Added ACs close gaps the ticket
  implies: AC7 (a local slash-command hint reply is not a turn-begin), AC8
  (non-ACP fail-open and takeover re-delivery), AC9 (the no-turn stall
  reading and the named bound).
- **SCOPE-Q-1 (must resolve before implementation).** The read-only sessions
  show the first prompt `/orchestrate <ID> --tier=light …` was not a silent
  MCP wait: the CLI answered it locally as an ambiguous slash command
  (`/orchestrate names more than one skill`) with `turn_completed` in 34–180
  ms and no model turn, before/around `mcp_init_completed`. Probe
  P-GK-PREMISE must establish (a) the turn-begin witness the capture can read
  (the recorder `turn_started` in the host's `events.jsonl` versus an ACP
  frame that only a model turn emits — `turn_started` is not an ACP
  `session/update` frame) and (b) the arm (delay the first prompt until MCP
  init completes, or write a second `session/prompt` automatically) that
  makes `grok agent --always-approve stdio` start a real model turn with the
  premise in `chat_history`. A bare `/orchestrate …` resend may repeat the
  local hint; if the probe confirms the slash-command interception, the
  implementation must make the premise reach a model turn (AC2/AC3), not only
  wait on MCP.
- **SCOPE-Q-2 (resolved; amended by SPEC-065 ### CDT-909).** The bound was set
  to 10 s after `mcp_init_completed` (well under the ticket's 30 s ceiling), a
  named constant with a test-overridable seam; the 45–50-minute stall watcher
  is never the detection path. SPEC-065 ### CDT-909 raises the production
  default to 120 s and makes it settable (`premise_turn_begin_wait_s`) after
  the 2026-12-23 routes halted healthy runs at the 10 s bound; one bound on
  one clock stays.
- **SCOPE-Q-3 (resolved).** Exactly one arm ships (probe-picked, recorded in
  AC3's gate artifact); both arms must carry the premise into the turn.
- **SCOPE-Q-4 (resolved).** No new event kind and no new halt reason: the
  existing `agent.premise` pair carries `delivered: false` with a named cause
  and the existing `premise_undelivered` / no-progress reading carries the
  stall.
- **AC5 note.** The only edits to the CDT-883 and other chief tests add the
  fake host answer frames `acpMCPInitAnswer` and `acpTurnBeginAnswer` to the
  fake-host scripts, which the new turn-begin witness wait requires; no
  assertion changed, and no CDT-854 test is touched.

## Notes — CDT-909

- Filed AC map: filed AC1 → AC1; filed AC2 → AC2; filed AC3 → AC3; filed AC4 →
  AC4; filed AC5 → AC5. Added ACs close gaps the ticket implies: AC6
  (one bound/one clock and unchanged shipped surfaces), AC7 (spec/docs truth),
  AC8–AC9 (`[process]` post-deploy driver check and patch-release rules).
- The `### CDT-884` ACs' "short bound" prose now reads the 120 s default
  (SPEC-065 ### CDT-909). CDT-884's substantive rules are unchanged: the
  witness, the one-clock bound, the write-side fail-open, and the halt record
  stand.

## Notes — CDT-860

- Filed AC map: filed AC1 → AC1; filed AC2 → AC2; filed AC3 → AC4; filed AC4 →
  AC5; filed AC5 → AC6; filed AC6 → AC7; filed AC7 → AC8. Added ACs close gaps
  the ticket and operator answers imply: AC3 (nudge delivery to a
  mid-turn-halted loaded session — operator answer 7, S118), AC9
  (shipped-surface compatibility and no second ladder), AC10 (post-deploy
  verification — operator answer 10), AC11 (release and decision-card rules —
  operator answers 1–4, 9, 11).
- **SCOPE-Q-1 (must resolve before implementation).** The model probe endpoint
  and outage trigger: the ticket names 409 `locked` and "no answer", but the
  read-only endpoint chiefd probes every 60 s is unverified in-tree (driver
  evidence names spark `/v1/models` and `/health`; `POST /unlock` is
  forbidden). The builder must pin the endpoint from recorded host evidence or
  a read-only probe before it becomes the production default, and fail closed
  when unknown/unreadable; never unlock, restart, or issue a completion call.
  The run's model-server address is read from the run's existing model/config
  surface; no new config knob is added for the probe.
- **SCOPE-Q-2 (resolved in this scope).** Dead-runner identity and watch
  ordering: `reconcile.Run` has no production caller today, and its existing
  `leaseAndState` arm probes the lease owner (`node-agent-<pid>`) and fails
  the run; `TakeoverScan` also selects running runs with takeable leases. The
  ladder probes the run's recorded host runner process (`pidRecord.RunnerPID`
  in the run's pidfile) dead on the watch cadence; reconciliation runs ahead
  of takeover; a dead-runner `running` run halts `lease_lost` (not `stalled`
  and not `Fail`), so the slot is released at halt and the bounded retry
  ladder runs.
- **SCOPE-Q-3 (resolved).** Operator question representation: no new event
  kind or halt reason. A question is one `repair` row naming the question step
  plus served `needs_operator: true` (the existing fold widened to a
  ladder-question reading), cleared only by durable progress newer than the
  question stamp or an operator action, never a heartbeat; the ladder stops
  re-entering automatic steps.
- **SCOPE-Q-4 (resolved).** `handshake_failed` per-boot allowance: a per-boot
  retry allowance (journaled with the boot start or derived from it) governs
  automatic retry; `RetryBudgets["handshake_failed"] = 1` stays the
  operator-resume lifetime budget; the two are not conflated, and a new boot
  resets the automatic allowance.
- **SCOPE-Q-5 (must pin before default).** Turn-error tokens:
  `max_tokens`/`max_tokens_truncation` is recorded in fixtures; a `loop-guard`
  token is not found in the tree (driver memory only). The builder pins the
  actual host outcome/error-kind token from host evidence before it qualifies;
  unknown tokens fail closed and trigger nothing.
- **SCOPE-Q-6 (resolved).** UI timeline: ladder step rows reuse the existing
  timeline/detail rendering and chief-linear tokens (`repair` rows are already
  rendered in the detail words); the timeline mark lane (`TIMELINE_MARK_KINDS`
  and its `web/test-chief-runs.sh` pin) is extended only if the step rows ride
  that lane; no new page. The driver reviews any visual change in the render
  review; the builder never opens a PNG.

## Notes — CDT-889

- Filed AC map: filed AC1 → AC1; filed AC2 → AC2 (rewritten to the shipped
  CDT-860 ladder's post-halt auto-resume); filed AC3 → AC3; filed AC4
  (post-deploy) → AC5. Added ACs close gaps the issue and operator answers
  imply: AC4 (ride-through preference: adoption before reload before fresh
  spawn — operator answer 1), AC6 (release and decision-card rules — operator
  answers 4–5).
- **SCOPE-Q-1 (resolved in this scope).** Filed AC2 says "resumes the run once
  by itself before it raises `handshake_failed`". CDT-860 shipped the handshake
  recovery ladder (`ScanHandshakes`: one automatic retry per chiefd boot after
  a `handshake_failed` halt), and operator answer 2 says build on it with no
  second retry path. AC2 requires the halt to land first, then the existing
  ladder to resume once in the same boot; a second failure in the same boot
  asks the operator once; `RetryBudgets["handshake_failed"] = 1` and the boot
  allowance stay unchanged.
- **SCOPE-Q-2 (resolved in this scope).** Reload bound sizing: the bound is
  sized from the resumed session's on-disk size (session directory /
  `events.jsonl` bytes, read through the shared session-tree resolver), with a
  named floor and ceiling and a named default above 30 s when unreadable; a
  plain `session/new` start keeps 30 s. The builder pins the exact constant and
  formula; the large-session test asserts the computed bound exceeds 30 s and
  that a `session/load` answer inside it continues the run.
- **SCOPE-Q-3 (resolved in this scope).** Incident root causes already fixed on
  master: CDT-891's `Agent.releaseLoopCancel` fixes the 0.9.52 cancelled-leg
  `stopQuiet` path that SIGKILLed the shim runners at chiefd stop, and CDT-860's
  `ScanHandshakes` already grants one automatic `handshake_failed` resume per
  boot. CDT-889 adds no ride-through or retry machinery; AC4 and AC2 pin those
  paths, AC1 sizes the reload wait, and AC3 fixes the ride check.
- **SCOPE-Q-4 (resolved in this scope).** Ride-check classification: `rode
  through` (adopted) PASS, `reloaded` (same session over `session/load`,
  `agent.continue`, run continuing) WARN, `halted` (`run_halted` in the ride
  window, reason named) FAIL, `unreadable` FAIL, `done` terminal before the
  restart landed. "no run was riding" appears only on a readable empty
  snapshot; a failed, timed-out, or unreadable snapshot read is a FAIL naming
  the unreadable read. The snapshot enumerates active runs from the journal;
  `journalctl` has no list verb today, so the builder adds a journal
  enumeration path (for example a `journalctl list --db` verb or equivalent) or
  makes the board read's failure explicit.
- **Out of scope:** `controlplane.chiefd.currency`'s single unreadable served
  version right after restart (a CDT-831/832 timing read, not one of the three
  "What should happen" items).
- **Ticket class:** `ticket_class: auth-secrets` per
  `skills/orchestrate/ticket-class.sh` on the ticket text (the words `session`
  and `token` trigger the classifier; the change handles no credentials).
  Recorded in the plan.

## Behavior changes — the release rides the state row (CDT-838)

Named for the operator, and for the fold:

- Every halt, completion, and failure of a host-admitted run closes its queue
  slot in the same journal transaction that writes the state row: the release
  intent and its outcome land ahead of the state row. A halted run stops
  counting against `host_run_limit` the moment it halts, and `GET /v1/queue`
  reads `released` with it. The release contract is the ledger's own row, so a
  held row whose grant named no host closes on what the row carries — the shape
  `stopAdmission` used to skip.
- The stalled halt keeps no slot for its re-admission. This amends the
  CDT-721-C4 replay-grant note: the takeover's re-spawn of a `halted:stalled`
  run re-enters the queue gate and re-grants through it, and a re-admission that
  finds no capacity waits the way any run waits.
- The takeover scan sweeps the slot ledger on every pass — startup and each
  halt-watch tick — and releases a `held` slot whose run reads a named halt
  other than the parked `halted:workflow_halt`, `completed`, or `failed`. The
  release intent names the run's state as its cause; no new event kind. The
  sweep leaves a parked run's slot standing, leaves a run the same pass
  re-supervises alone, and writes nothing on a run whose state it cannot read.
  This is what recovers a slot an older chiefd leaked, with no manual verb after
  the upgrade.
- The replay's terminal rule gains one named exception: a `slot.release` row is
  legal from every state at or past running (`journal.apply`,
  `journal.applySideEffect`). The row closes the node's slot ledger and moves no
  state of the run; a `completed` or `failed` run can still carry a held slot,
  and the append-only rule gives the sweep no other way to give it back. Every
  other event kind keeps AC7's refusal of a row after a terminal state, every
  other side-effect keeps the running-only rule, and a release row on a `new` or
  `claimed` run stays refused — the run never held a slot it has not started.
## Alternatives considered — CDT-829

- **A separate systemd scope for the runner, chiefd unchanged.**
  Rejected for AC1: the scope solves only the cgroup kill. chiefd
  still holds the ACP stdio pipes, so the exit still takes the
  session's client with it, and a restarted chiefd has no route back
  into the runner's stdio — the CDT-760 finding that the ACP resume
  rides the same client-driven transport is exactly why a reattach
  route must exist, and a scope provides none.
- **chiefd re-exec (replace the binary in place, keep the process).**
  Rejected: it dodges the restart but not the problem — an upgrade
  that changes units, shims, or the runner still needs a real
  restart, and a crashed chiefd (the reboot contract this spec
  serves) still loses every run today. The reattach route is the
  fix; re-exec is a special case that would still need it.
- **Serializing the takeover through a shim daemon per node (one
  long-lived supervisor owning all runs).** Rejected for AC2's shape:
  a per-node daemon is a second chiefd-shaped process to upgrade —
  the same wait-for-idle problem moves one hop. One shim per run
  keeps the failure domain per run and the lifecycle exactly the

## Alternatives considered — CDT-816

- **Write the C3 spool from the run's lease owner (CDT-642 AC4's stated
  shape).** Rejected for AC1: the only phase signal such a writer could
  derive is the same ledger fold — a writer would duplicate the derive
  one hop away and add a second record-root file the fold must keep in
  step with the journal, when the serve-time fold can read the record
  the run already writes.
- **Derive the phase from the run's `run_halted` rows (the gate name the
  park's detail carries, CDT-731 AC4).** Rejected for AC2: the journal
  carries no gate mark for a self-answered card — autopilot proceeds
  past scope-confirm and plan-approve without a halt row — so the
  journal alone cannot place a run between gates; the ledger is the
  gate history.
- **A new journal event kind carrying the phase.** Rejected for AC1:
  the operator's binding answer names this a halt-and-ask condition, and
  the ledger answers without one.

## Notes

CDT-721-C4 (chief admission) closes premise P4 (§ Overview): `queue.Queue.Grant`
has its first production caller. The gate sits inside `agent.Supervise`
between the run's claim and the spawn, so route starts, takeover re-spawns,
and resumes all ride it — the one `Supervise` funnel. The caps config is
pre-flighted before the claim row, so a fail-closed configuration refuses
the run with no journal row (the SPEC-046 M3 refusal order). The queue's
`waiting` slot is the waiting state: `queued` is a queue-level status on a
live runner, not a run state (CDT-642) — no lifecycle-graph vertex and no
new event kind. The queue's rows are side-effect rows, legal from running
only, so admission lands after the run is running and every release rides
ahead of the terminal or halt row it precedes. The Model map's top-level
`host_run_limit` object rides the same SPEC-037 M22 forward-compatibility
that `model_slots` rode, and the same reader: `queue.objectCaps` decodes both
objects, so `model_slots` and `host_run_limit` cannot drift apart.

Two contracts are named for their exact scope. The gate is a gated verb, not
a global one: admission binds only when `agent.StartRequest.Host` is
non-empty, because the queue caps on the host name and refuses a request
that names none. The standalone `node-agent start` CLI verb and every
host-less start therefore skip the gate — no preflight, no grant, no slot —
which is fail-open on an unnamed host by design, never fail-closed: an
operator's un-routed run is not the thing the per-host limit was drawn to
protect. The stop contract flips for the pre-pidfile window: a stop of a run
in the running status whose runner pid is not yet recorded no longer refuses
with `ErrNotRunning`; it lands `halted:operator_halt` and releases the slot,
because AC4 requires a queued run to be stoppable and the pre-pidfile window
is exactly that shape. Steer keeps its old refusal there — a correction has
no stdin to reach.

Two behavior changes are named for the operator: with the shipped defaults a
second Chief-routed run on the same capped host queues until the first leaves
the running set (today both start at once), and a stop of a queued run lands
`halted:operator_halt` — a resumed queued run re-enters the gate and
re-queues.

The CDT-690 AC3 halt leg reads the ticket ledger's last card without asking
who wrote it, so a retry after a blocking-condition halt reads the previous
attempt's halt card on its first tick and halts at once — the CDT-716 repro:
the operator answered the BC1 question and ran `POST /v1/runs/CDT-716/retry`,
and CDT-716-r2 halted 6 s later on the BC1 card the prior attempt wrote at
`2026-12-02T03:02:06Z`. This ticket amends the CDT-690 AC3 close sentence "a
later run on a ticket whose ledger still ends in a halt card halts on its
first tick": the halt leg is run-scoped. The card schema and the ledger stay
untouched — append-only holds (SPEC-033 M13), the control plane still reads
the ledger and writes none (docs/adr/0001 § "The narrow-interface boundary").

CDT-731's detection half: a halt card must halt the run the operator can
see, and the halt must park the run for the operator's answer. The halt leg
read one file — `$MROOT/.claude/autopilot/<ticket>.jsonl`, the run's own
ticket ledger — and the live record shows cards the workflow wrote into
nested child ledgers never reach it: the CDT-716 epic walker run
(control-plane run `CDT-716-r3`, live 2026-12-02T03:50:23Z → 17:05:29Z)
carried three halt cards its reading never saw — the walker's own BC6
correction card at `2026-12-02T05:50:46Z` names the walker's own plugin
session (`run_id epic-CDT-716-1796186543`) but landed in `CDT-716-C3.jsonl`,
because the card's file follows the card's `ticket_id` (the ticket under
discussion), not the supervising run's ticket; the `08:46:09Z` and
`11:45:49Z` BC6 cards landed the same way. The walker heartbeated until the
operator stopped it by hand. The card leg is therefore amended in three
places, and the halt's close is amended in a fourth:

- The CDT-690 AC3 sentence "then stops the host and removes the run files"
  is amended for the card-halt leg only: the card halt journals
  `run_halted` and keeps the host session alive — the session that asked the
  question stays alive to hear the answer. The banner-completion leg keeps
  its stop (CDT-690 AC1 unchanged).
- The CDT-690 AC3 sentence "the resume gate refuses the spent budget" is
  amended: the replay's resume refusal (`journal.State`'s `Remaining < 1`
  check, `control-plane/journal/replay.go`) accepts a resume of
  `halted:workflow_halt` — the operator's correction is the exception
  CDT-690 AC3 named. The budget stays 0: no takeover, no reconcile, and no
  automatic path ever resumes the halt. The takeover selection set stays
  closed (CDT-690 AC5).
- The reconciler's spent-budget auto-fail — the fold at
  `control-plane/reconcile/reconcile.go` that fails a run whose halt's retry
  budget is spent (the CDT-690 AC3 "reconcile reports the refusal" close) —
  exempts `halted:workflow_halt`: a parked run is the operator's question,
  not a failed run.
- The CDT-721-C4 AC4 fold-order sentence "every halt write: the workflow,
  handshake, premise, and operator-halt legs release the slot ahead of the
  halt row" is amended for the workflow leg only: the card-halt leg keeps
  the run's host slot held, because the session it parked is still live — a
  parked run holds its host's run slot until its close (the operator stop,
  a completion, or a failure) releases it. The handshake, premise,
  watchdog, and operator-halt legs keep their release.

The stop verb accepts the parked state: `chief.Stop` is valid from
`halted:workflow_halt` (SPEC-045 M4's "stop is valid from running and
claimed" is amended by this ticket) — the operator's close stops the live
host session and lands `halted:operator_halt`.

The gap this design names: a steer on a parked run whose host session died
after its exit row landed still lands a resume. The park keeps the run files,
and the parked close keeps the pidfile with them for the close door, so the
steer's read-pidfile guard reads a recorded pid and cannot see the death —
the guard checks the record, never the process. The run converges through
machinery this spec already carries: the lease expires at the journaled stall
limit, the takeover scan selects the unbacked `running` run (M1), re-spawns
it through the one takeover path (M3), and delivers the pending steer intent.
No new state, path, or lifecycle-graph vertex closes it, so it stays a named
gap, not a guarantee.

## Resolution notes

CDT-840 AC1 names the 14:16Z adoption cause from the code and the surviving
evidence, and reproduces it on a test unit. The takeover's proof of its own act
was a position, not a road: `takeoverConfirmed` answered taken when the run's
`LastSeq` had moved past the scan's snapshot and its state was `running`, and a
run's first move past that snapshot is the takeover's own claim row
(`lease_acquired reason=takeover`). A failed adoption reported as taken — the one
bucket `logTakeover` never prints (SPEC-044 S1, "A taken run reports nothing").
That is why the live pass left no report line for CDT-828 (claim seq 139685) or
CDT-742-r3 (claim seq 139690): each moved to its claim row and nothing after it
landed. The legs that can fail after that claim are `agent/adopt.go`
`attachShim` (record the adopted runner, read the run state, journal the
adoption) and `agent/agent.go` `supervise`'s two entry legs, and each one ended
the adopted runner with `_ = proc.Stop(0)` — for a shim process, the stop verb
through the socket, which ends the runner, the shim, and its transient scope and
writes no journal row and no log line. That is the incident's observable set:
lease taken, both scope units deactivated inside the chiefd stop window, no
`agent.start`, no adopted stint. Suspects (a) and (b) of the AC1 set are excluded
by evidence: the CDT-838 slot sweep releases no `running` run and writes a cause
row per release (only CDT-715's release landed, seq 139681), and the orphan-shim
sweep stops a shim only for a run the journal closed and announces every stop on
stdout (`shim sweep: …`), of which the window carries none. The host adapter's
adopt/resume (c) writes no handshake frames, so the host's `Invalid params` on
request id 0 belongs to CDT-836's fresh-spawn `initialize` — the handshake is the
only frame that uses id 0 and the only one this build never registers with
`NoteRequestID`, a pre-existing CDT-829 AC2 observability defect. The exact live
leg is unrecoverable from the surviving record because the shim's own log had no
sink: `shim.Launcher.Launch` discarded its child's output.

The fix stays in the adoption path. `takeoverConfirmed` now proves the road: a
`stint_started`, `run_started`, `run_resumed`, or `agent.start` outcome row past
the snapshot — the same road `setup.sh`'s `cp_ride_road` reads. An adoption leg
that cannot record the adoption detaches the shim and names the leg on the
diagnostics channel (`agent.releaseAdopted`), leaving the runner, its scope, and
its socket exactly as the previous build left them for the next pass to judge.
`shim.Launcher.Launch` connects the shim's stdout and stderr to chiefd's own
stderr so the shim's "runner pid N exited (<cause>)" line is recoverable.

CDT-840 AC2 gives the restore its replay-strength half. Schema strength proves
the restored binary opens the journal; the restored 0.9.32 opened the 0.9.33
journal and refused to replay CDT-838's `slot.release` row (seq 139681,
`halted:operator_halt`), and chiefd folds a run's rows on every read, so
`GET /v1/runs` and `GET /v1/checks` answered the refusal while the unit sat
active. `cp_journal_replay_refusal` reads that refusal off the API the restore
just proved; `cp_journal_relocate_row` moves the row verbatim into
`<run.db>.replay-refused.ndjson` beside the journal and out of the journal,
dropping the `events_no_delete` trigger for the delete and re-applying its own
stored DDL after it, because `journal.Open` re-creates that trigger only on the
rebuild path. The pass is bounded (`$CP_REPLAY_MAX` moves inside
`$CP_REPLAY_WAIT`); a refusal that outlives the bound FAILs the rollback row and
names the seq and the file, and the row stays in the journal. CDT-838's write
side is untouched: the fold and the sweep keep writing their release rows.

CDT-840 AC4 names the damage on the ride row. `cp_ride_snapshot` records each
rider's `dev-team-shim-<run>-<pid>.scope` units before the restart, because
systemd frees a stopped transient scope and a post-restart `list-units` answers
nothing for it; `cp_ride_ended_scopes` judges those recorded units (plus the
post-restart listing as the fallback) and keeps the ones that are not active. The
FAIL rides off the scope end itself, so a rider whose road reads `fallback` fails
the row as its ended scope ends it, and the detail carries the unit beside the run
id. A standing scope adds nothing.

CDT-840 AC5 gives an operator-halted run a same-session way back.
`operator_halt` carries budget 0 (`run/budget.go`), so `journal.applyResumed` and
`chief.Resume` exempt it the way CDT-731 AC3 exempts the parked-workflow halt:
the resume spends nothing from a budget that does not exist. The takeover keeps
refusing `operator_halt` (`takeoverSelect`), `retry` keeps its new-session
semantics, and every other spent-budget resume still answers
`journal.ErrBudgetExhausted`.

CDT-832 AC1 names the 21:26Z adoption cause from the live journal. The takeover
selection gate read one rule: a `running`/`claimed` run enters the set when its
own lease is time-expired (`Lease.Expired`). The two live runs heartbeated until
the moment their chiefd stopped (21:26:50Z and 21:26:51Z) with
`stall_limit_s=108`, so the first legal selection was 21:28:39Z. Build B started
at 21:28:01Z and `setup.sh` judged `controlplane.chiefd.ride` 90 s after the
restart, at 21:29:31Z. The adoption was structurally impossible inside the
window it was judged in. The scan selected nothing, and a run the scan does not
select writes no row and no log line — the silence the incident read as a
handshake failure. Two suspects are excluded by evidence:
`git diff 285374bc..c56a17bc` carries no Go change, so the shim protocol cannot
differ across the upgrade (`ProtocolVersion` is 1 on both sides, and
`upgrade-test/setup.out` records `unchanged: chief-shim`); no pid-keyed shim
reaper exists — `dev-team-shim-<run>-<pid>` appears only in `shim/launcher.go`,
where the scope is named, and `chief.sweepShims` keys on the journal state.

The lease owner is the proof the gate needed. The owner string is
`node-agent-<chiefd pid>` (the live lease row read `node-agent-2455681`, the
stopped unit's main pid), so a lease whose owner process is gone names a chiefd
that no longer exists. `run.Lease.Takeable` admits that shape —
`Expired(now)` OR `OwnerGone()` — and both takers use it:
`chief.takeoverSelect` and `run.acquireLease`. The takeover's compare-and-set
keeps its time guard: it cuts at the row's own heartbeat when the lease has not
expired, so a takeover never overwrites a heartbeat newer than its read. The
clock rule keeps guarding a live owner; a dead owner is not a stall. No event
kind, socket verb, run state, or bound moved (AC1's closed-set rule).

The reproduction pins the gate's clock rule to the incident's shape — the AC1
observable, run 2026-12-15. A scratch worktree reverted only the takeover fix
(`control-plane/run/lease.go` and `control-plane/chief/takeover.go` back to the
`c56a17bc` bytes) and ran `go test ./cmd/chiefd/ -run
TestTwoShimRunsRideTheUpgrade -count=1 -v` from `control-plane/`. The red log
(`testlogs/CDT-832/obs-shim-ride-red.log`) carries the clock-gated takeover in
its own rows: the fixture run's `lease_acquired` lands only after the 108 s
stall limit (`OBS UP1 row seq=7 kind=lease_acquired … "reason":"takeover"`),
the first adoption stint writes then (`seq=10 kind=stint_started
{"stint":1,…}`), and after the upgrade to build B the window closes with no
second stint — `run UP1 carries 1 stint rows labelled "adopted attempt 1",
want 2, within 1m30s`. The same test at the fix
(`testlogs/CDT-832/obs-shim-ride-green.log`) adopts both runs through the
upgrade on their own pids inside the window (`run UP1 was adopted by build B
on pid 2964940: 3 markers before the upgrade, 4 after`, `run UP2 … pid
2964951 …`) and the rollback direction too. The Go lane at rest is green on
both sides of the comparison: `go test ./...` at `fa62c33d` and at `c56a17bc`,
default parallelism and `-p 1` — `testlogs/CDT-832/go-head-default.log`,
`go-head-p1.log`, `go-master-default.log`, `go-master-p1.log`, 14 packages
`ok` and rc 0 each. The shim-package FAILs the council's parallel evidence
carried were load flakes of the investigator fleet's own concurrent runs on
the same host, not branch regressions: at rest the lane passes on the branch
and on master alike.

CDT-832 AC3 chooses the restore's source by schema, never by preference. The
pre-open copy is taken with `sqlite3 .backup`, which folds the write-ahead log
into the copy: a plain file copy misses WAL-committed rows, and a restore that
leaves the discarded chiefd's `run.db-wal` beside the restored journal replays
that chiefd's frames. At the stop moment the driver copies the live journal
again. When both copies carry the same `journal_meta('schema_version')`, the stop
copy is a journal the restored binary opens, so the restore uses it (the `stop`
arm). When the discarded chiefd raised the version, the restore puts the pre-open
copy back and moves every row past its recorded `max(seq)` into it, on the
columns the two journals share (the `moved` arm). The move is a plain `insert`,
never `insert or ignore`: the shipped journal carries the unique index
`idx_events_idem` on `idempotency_key` (`control-plane/journal/schema.sql`) plus
the `ts` and `card_*` CHECK constraints, so an ignorable insert skips a colliding
row in silence and `select changes()` reports only what landed — the restore row
would then claim a zero bound over a row that is absent, which is the CDT-742
shape (an adoption row for a runner the discarded chiefd spawned). `sqlite3 -bail`
aborts the move at the first refused row, and the landed count is compared with
the source count past the bound, so an undercount refuses the rollback whatever
the cause. A copy that cannot be taken, a schema that cannot be read, and a row
move that cannot run each refuse the rollback and name the reason; the new binary
stays. The clause that states the bound as zero is reached only after that count
agrees. A journal whose schema is not readable at all is not a row store: the
restore keeps the CDT-831 AC2 copy restore and names it.

CDT-832 AC5 restructured the served-version wait; it did not widen one.
`CP_VERSION_WAIT` defaults to `$CP_RIDE_WAIT` (90 s) — the window the ride row
already spends — and the read polls on `$CP_RIDE_POLL` with its own
`$CP_HTTP_TIMEOUT` budget per attempt. Only the window's expiry turns the read
into a FAIL, and the detail names the failed read, the elapsed wait, and the
bound. The window belongs to a restart of an installed unit — the row names a
saved previous binary as what makes this setup run an upgrade. A fresh install
starts the unit and keeps the CDT-831 AC5 single read.

## Validation

- Spec reviewed and promoted to ACTIVE
- Selection set (AC1): the closed select/refuse table over journal fixtures
  and the selection predicate pass in `control-plane/chief/takeover_test.go`
  (`TestTakeoverSetSelection`, `TestTakeoverSetSelectionPredicate`)
- Scan executor (AC2–AC7, AC9–AC12): the same file proves the selected set is
  spawned through the one takeover path, a per-run refusal is isolated, a
  host-less run is skipped and reported, an unknown start command and a
  Runner on another node are refused, and a live lease is left alone
  (`TestTakeoverScan*`)
- Watch fold and page suppression (AC2/AC8/AC9/AC10):
  `control-plane/chief/halts_test.go` proves the takeover pass runs at
  startup and repeats on the watch cadence, an answered stall is not paged,
  a failed takeover pages the stalled halt, and an operator halt keeps
  paging after the pass
- Checks and board wiring (AC5/AC11): the takeover report reaches
  `GET /v1/checks` (`control-plane/chief/api_test.go`) and the board shows a
  taken-over run as `running` with a clear halt cell
  (`control-plane/chief/board_test.go`)
- Restart kill test (AC13): `control-plane/killtest/restart_test.go`
  SIGKILLs a real supervising process mid-run and asserts the M11 trail to
  `run_completed` — the run completes exactly once. It runs in the
  control-plane CI job (`timeout-minutes: 10`); the `killtest` package takes
  49 s of that budget
- Shutdown contract (AC15): the quiet-shutdown cases pass in
  `control-plane/agent/agent_test.go`, chiefd journals no run event on
  shutdown (`control-plane/cmd/chiefd/main_test.go`), and the standalone
  `node-agent start` signal path still lands `halted:operator_halt`
  (`control-plane/cmd/node-agent/main_test.go`)
- Session-id journaling and adoption resume (CDT-661 AC1–AC6): the capture-time
  `agent.session` intent/outcome pair lands once per attempt under the live
  lease token, retries a failed write, and is absent for a capture-less runner
  (`control-plane/agent/agent_test.go`); a pending `agent.session` intent is
  adopted from its own payload and never lands `halted:reconcile_failed`
  (`control-plane/reconcile/reconcile_test.go`); the Grok ACP capture reads the
  session id off the recorded probe transcript and `ResumeRoute` splits the
  three real hosts from mini-swe (`control-plane/hostadapter/hostadapter_test.go`,
  `TestGrokACPCaptureReadsTheProbeTranscript`, `TestResumeRoutePredicate`); the
  takeover resumes a journaled id through `Adapter.Resume`, re-spawns fresh
  without one, and falls back on mini-swe
  (`control-plane/chief/takeover_test.go`); the restart kill test asserts the
  closed row lands before the SIGKILL and the re-spawn argv is
  `-p --resume killtest-session-1` — the same host session, completed exactly
  once (`control-plane/killtest/restart_test.go`). `control-plane/VERSION`
  reads `0.2.1` (AC6).
- Grok ACP probe (AC7): probes P-GK-ACP-1 and P-GK-ACP-2 ran live on
  2026-11-24 against grok 1.0.92 from scratch dirs under `/tmp`, sending
  `initialize`, `notifications/initialized`, and `session/new` on the stdio
  transport. The `session/new` response (`id: 1`) is the frame that names the
  id, as `result.sessionId`; the `initialize` response names none, and the
  notification frames carry it as `params.sessionId` from frame 7 of 29 —
  frames the capture deliberately does not read. The probe's exchange is pinned
  as
  `control-plane/hostadapter/testdata/grok-acp-session-frames.jsonl`: the four
  recorded response frames, then the three client frames the probe sent, with
  `__CWD__` where it named its scratch directory. Both suites read the file, so
  no lane carries a mirror of the wire bytes. No open gap.
- `go build ./... && go vet ./... && go test ./...` green in the
  digest-pinned G-02 image (`golang:1.27-bookworm@sha256:4fa7c968…`): all 13
  packages ok
- Premise delivery to the session's first turn (CDT-665 AC1–AC6): the
  per-host first-turn frames and the mini-swe refusal pass in
  `control-plane/hostadapter/hostadapter_test.go` (`TestPremiseFramePerHost`,
  `TestPremiseRouteRefusesAHostWithNoSteerableRoute`); the closed pair, the
  captured-session-id dependency, the bounded wait, the closed-row skip, the
  pending-row re-delivery, and the no-premise start pass in
  `control-plane/agent/agent_test.go` (`TestSuperviseDeliversThePremiseAsTheFirstTurn`,
  `TestSupervisePremiseWaitsForTheCapturedSessionID`,
  `TestSupervisePremiseClosesUndeliveredPastTheSessionWait`,
  `TestSuperviseTakeoverSkipsAClosedPremiseRow`,
  `TestSuperviseTakeoverRedeliversThePendingPremiseRow`,
  `TestSuperviseWithNoPremiseJournalsNoPremiseRow`); the routed run that
  reaches `completed` with no correction ever posted passes in
  `control-plane/chief/e2e_test.go`
  (`TestAPremiseTurnCompletesARoutedRunWithNoSteer`); and the two-frame order
  — the premise first, the correction second — is asserted on the same seam
  in `control-plane/chief/steer_test.go`, `control-plane/chief/e2e_test.go`,
  and `control-plane/hostadapter/hostadapter_test.go`.
- The AC4 renderer is proved unmasked: `control-plane/chief/steer_test.go`
  (`TestTakeoverRedeliversThePendingPremiseRowFromTheJournal`) takes a run
  over with an empty premise and a seeded PENDING premise row, asserts the
  spawn carries no caller-supplied frame, and reaches `completed` on the row's
  own text with `delivered: true` and one attempt named in both rows;
  `control-plane/hostadapter/hostadapter_test.go`
  (`TestStartAndResumeCarryTheRendererWithNoPremise`) pins that `Start` and
  `Resume` carry the renderer for every steerable host, and that a host whose
  spec names no first-turn frame answers nil with no refusal.
- The Grok ACP client handshake (CDT-679 AC1–AC4): the Grok host spec carries
  the three client frames as data — `initialize` with client capabilities
  `terminal: false` (P-GK-CTR-3c), `notifications/initialized`, and
  `session/new` naming the directory the child inherits at spawn
  (`control-plane/hostadapter/hostadapter_test.go`,
  `TestGrokHandshakeFramesAreTheProbeShapes`); the frames ride every Grok start,
  the takeover re-spawn included, and a host that names none carries nil
  (`TestHandshakeFramesRideEveryGrokSpawn`). The node agent writes them
  journal-first as an `agent.handshake` intent/outcome pair keyed
  `agent:handshake:<run>#<attempt>` under the live lease token, records the
  inherited cwd on the intent and the frame count on the outcome, and builds no
  frame
  (`control-plane/agent/agent_test.go`,
  `TestSuperviseWritesTheHandshakeThenDeliversThePremise`,
  `TestSuperviseWithNoHandshakeJournalsNoHandshakeRow`); the capture reports the
  `session/new` refusal beside the id (`TestCaptureReportsTheSessionNewRefusal`);
  and the three failures land the named halt `halted:handshake_failed` with the
  child stopped — the JSON-RPC error, the child that dies before capture, and
  the bounded wait that expires with no session id
  (`TestSuperviseHandshakeHaltsOnTheSessionNewError`,
  `TestSuperviseHandshakeHaltsWhenTheChildDiesBeforeTheSessionID`,
  `TestSuperviseHandshakeHaltsPastTheBoundedWait`). Each of those judgements
  reads the capture, never the loop's tick snapshot, so an exit that races the
  tick with an id already captured completes the run instead of taking the halt
  (`TestSuperviseHandshakeExitWithACapturedIDCompletesTheRun`). The end-to-end
  proof feeds a
  fake child the P-GK-ACP-1 frame shapes, answers it from
  `control-plane/hostadapter/testdata/grok-acp-session-frames.jsonl`, and asserts
  the captured `result.sessionId`, the closed handshake row, the rendered premise
  `session/prompt` frame, `delivered: true`, and `completed`
  (`TestGrokACPSessionOpensThroughTheAgent`). `handshake_failed` joins the closed
  halt set — journal `HaltReasons`, `run.RetryBudgets` (1), the lifecycle graph
  vertex and its `running → halted` edge — and sits on the takeover refuse list,
  so a handshake that never opened cannot idle as `running` (AC3 narrows CDT-665
  AC6's ride-on rule). The pair's crash window is closed the CDT-661 way: an
  `agent.handshake` intent with no outcome is self-evidencing — the row names
  the attempt it opened and the cwd its frames carried, the frames went to a
  child's stdin no reality re-probes, and the takeover re-spawn performs no
  replay — so the pass adopts it and the run never lands
  `halted:reconcile_failed` (`control-plane/reconcile/reconcile_test.go`,
  `TestPendingHandshakeIntentIsSelfEvidencing`,
  `TestPendingHandshakeIntentClosesWithNoReality`); a row that names no attempt
  has no evidence and keeps the halt
  (`TestHandshakeIntentWithNoAttemptIsNotSelfEvidencing`).
  The client frames have one home: both suites read them from
  `control-plane/hostadapter/testdata/grok-acp-session-frames.jsonl`, where the
  probe's recorded responses are followed by the probe's three requests
  (`__CWD__` names each lane's directory), and the capture proves it reads no id
  and no refusal off its own client frames
  (`TestGrokACPCaptureReadsTheProbeTranscript`). `control-plane/VERSION` reads
  `0.3.1` (AC6).
- CDT-679 gate run (2026-11-27, digest-pinned G-02 image, go1.27.4):
  `go build ./... && go vet ./...` clean, `gofmt -l agent chief hostadapter
  journal run lifecycle reconcile cmd queue spool killtest` clean, and
  `bash control-plane/test.sh` (`go test ./... -count=1`) green in 12 of the 13
  packages (`agent` 24.1 s, `hostadapter` 1.0 s, `journal` 1.8 s, `killtest`
  49.7 s, `lifecycle`, `run`, `queue`, `reconcile`, `spool`, `cmd/*`) with
  `chief` the one red: `TestAutopilotSeamRunsThePluginParser` and
  `TestTheAPIServesTheTicketRouteAndItsRefusals` are deterministic there because
  the image carries no `jq` for `skills/orchestrate/parse-flags.sh`, and both
  reproduce on the full-tree `git archive HEAD` baseline (`2d8de57`) in the same
  image. The takeover lease/retry cases move with load, not with this diff:
  `TestTakeoverSetSelection` appeared in one full-suite run (the CDT-661 lease
  flake named above) and `chief` in isolation is red only on the `jq` pair, 3/3
  runs. `-race` is clean on `./agent ./hostadapter` (25.9 s / 2.0 s). Every
  CDT-679 test is green at `-count=10` (`agent` 10.7 s, `hostadapter` 2.4 s).
- CDT-679 review-round-1 rework gate run (2026-11-27, same digest-pinned G-02
  image): `go build ./... && go vet ./...` clean and
  `gofmt -l agent chief hostadapter journal run lifecycle reconcile cmd queue
  spool killtest` clean. `bash control-plane/test.sh` green in 12 of the 13
  packages (`agent` 24.3 s, `hostadapter` 1.0 s, `reconcile` 2.7 s, `killtest`
  49.7 s); `chief` is red only on the `jq`-absent pair named above plus the
  takeover lease flake, and the `git archive HEAD` baseline in the same image is
  red on the same set — 3 of 3 probe rounds at baseline against 1 of 3 here
  (`TestTakeoverSetSelection`, `TestRetryStartsANewRunWithTheSameTicket`), and
  both are green at `-count=5` in isolation. `./reconcile ./agent ./hostadapter`
  are green at `-count=5` (8.4 s / 118.2 s / 4.0 s) and clean under `-race`.
  Mutation checks: turning the `agent.handshake` self-evidence branch off fails
  `TestPendingHandshakeIntentIsSelfEvidencing` alone; judging `runnerExit` from a
  stale id fails `TestSuperviseHandshakeExitWithACapturedIDCompletesTheRun`
  alone; one byte of drift in the fixture's client frames fails
  `TestGrokHandshakeFramesAreTheProbeShapes` and
  `TestGrokACPSessionOpensThroughTheAgent`. Spec-lint (SPEC-008) clean,
  docs-drift green (3 waived), traceability report-only (1 pre-existing).
- AC5 (live Grok run reaches `agent.premise` `delivered: true`) — `[process]`,
  LANDED 2026-11-27: the fixed binary was deployed to `~/.local/bin/chiefd`
  (prior binary kept at `~/.local/bin/chiefd.pre-CDT-679`), the live
  `dev-team-chiefd.service` restarted (chiefd pid 281410, journal
  `.claude/runs/run.db`), and a minimal live run routed through
  `POST /v1/route` (`{"kind":"defect","title":"cdt-679-live-acp-handshake-proof",
  "host":"grok"}`). Run `cdt-679-live-acp-handshake-proof` journal reading:
  `agent.start` outcome pid 283287 (seq 161); the `agent.handshake` closed pair
  `delivered: true, frames: 3` (seq 163→164); `agent.session` captured
  `01a21c89-0525-78d2-b292-4e682593c8ae` (seq 165→166); `agent.premise`
  outcome `delivered: true` naming that session id (seq 167→168) — the
  premise landed as the session's first turn within ~20 s of the spawn,
  where the pre-fix run `test-sidecar-sh-fails-after-dst-transitions-local-`
  (2026-11-27) timed out at the 30 s bound with `delivered: false`. The host
  reached work: the grok session transcript
  (`~/.grok/sessions/…/01a21c89-0525-78d2-b292-4e682593c8ae/chat_history.jsonl`)
  shows the premise received, one tool call executed against the repo
  (read `CHANGELOG.md` line 1), and the agent's text reply. The node agent
  runs inside chiefd (`control-plane/cmd/chiefd/main.go:138` `agent.New()`),
  so the fixed binary ride is chiefd itself.
- Spec-lint (SPEC-008) and docs-drift green on the landed diff
- CDT-665 gate run (2026-11-25, digest-pinned G-02 image, go1.27.4):
  `go build ./... && go vet ./...` clean, `gofmt -l agent chief hostadapter`
  clean, and `bash control-plane/test.sh` (`go test ./... -count=1`) green —
  all 13 packages `ok`, incl. the `killtest` restart lane (49.9 s). `-race` is
  clean on `./chief ./agent ./hostadapter` (7.99 s / 14.5 s / 1.46 s) with the
  three pre-existing cases skipped: `TestTakeoverScanResumesTheJournaledSession`
  and `TestTakeoverSetSelection` (the CDT-661 async-row read and the 1 s-limit
  lease flake — both cured on `master` by CDT-669 and red at this branch's
  v2.1.26 baseline: stash-verified, 5/5 under `-race`), and
  `TestSuperviseTakeoverKillsTheLiveOrphan` (deterministic in this container at
  the baseline, 3/3; `ok` in the full-suite runs on this diff). Every CDT-665
  test is green at `-count=10`: the six premise cases in
  `control-plane/agent/agent_test.go`, the three in
  `control-plane/hostadapter/hostadapter_test.go` (incl.
  `TestStartAndResumeCarryTheRendererWithNoPremise`) plus the widened
  `TestSteerThroughTheAgentDeliversAtTheBoundary` seam, and the four
  `control-plane/chief` seam cases (incl.
  `TestTakeoverRedeliversThePendingPremiseRowFromTheJournal`).
- The TL-review fixes are RED-proved with the masks put back: gate the
  renderer on the request's premise text and the chief proof fails with "the
  takeover spawn carries no premise frame renderer" while the adapter test
  fails "carries no premise frame renderer" on all six Start/Resume rows;
  recount the attempt from `agent.start` and the pair reads attempt 1 (intent)
  / 2 (outcome). All three restore to green.
- CDT-731 gate run (2026-12-03, `feat/CDT-731` at `79b710e`):
  `go build ./...` and `go vet ./...` clean, `gofmt -l` clean.
  `go test ./agent/ ./journal/ ./run/ ./chief/ ./reconcile/ ./cmd/chiefd/ -count=1`
  is green on all six packages (`agent` 139 s, `chief` 9.8 s, `cmd/chiefd`
  20.6 s), incl. the `chief` end-to-end suite
  (`control-plane/chief/e2e_test.go`) and the genuine-card park test
  `TestABoardRunParksOnAGenuineHaltCardAndTheCorrectionAnswersIt` (AC5/AC6).
  `hostadapter` carries one failure: `TestCapsReachTheRunnerEnvironmentPerRun`
  is pre-existing, reproduces byte-identically on `master`, and this branch
  touches neither that test nor the code it reads.
- CDT-832 gate run (2026-12-14, `feat/CDT-832`): AC1's cause is the takeover
  gate's clock-only rule, proved by the RED/GREEN pair — with the selection
  predicate back on `Lease.Expired` the upgrade fixture fails at 60.21 s
  (`run UP1 carries 0 stint rows labelled "adopted attempt 1", want 1`); with
  `Lease.Takeable` it passes in 1.02 s. AC2:
  `control-plane/cmd/chiefd/shim_ride_upgrade_test.go`
  (`TestTwoShimRunsRideTheUpgrade`) runs two fixture runs on real `chief-shim`
  scopes spawned under build A, upgrades to build B inside the installer's own
  90 s window, and asserts both adoptions on the runners' original pids with no
  `agent.kill` row, no `run_halted` row, one `agent.start` intent, and one
  `agent.session` pair per run — then restarts the saved binary and proves the
  rollback direction adopts both again (the third adoption stint). The lease
  proof is `run.TestLeaseTakeoverAdmitsAGoneOwnerInsideItsStallLimit` and the
  gone-owner row of `chief.TestTakeoverSetSelectionPredicate`. AC3/AC4/AC5 run
  in `skills/control-plane/test.sh` against a journal seeded from
  `control-plane/journal/schema.sql`: the stop-copy arm restores 4 of 4 rows at
  the schema the saved binary opens, the schema-bump case moves the discarded
  chiefd's 2 rows into the pre-open copy (4 of 4 rows, schema 1 kept), a journal
  whose rows cannot be read refuses the rollback with the new binary in place,
  the collision case seeds a journal carrying `agent:start:CDT-832#1`, has the
  discarded chiefd write a row on that key past the pre-open `max(seq)`, and
  asserts the refusal with the reason named (exit 2, the new binary in place, no
  zero-bound claim, no copy left behind),
  and the served-version row rides 2 refused reads to a PASS and FAILs at the
  bound naming the read, the elapsed wait, and the bound.
  `bash control-plane/test.sh` green: 14 packages `ok`, no `FAIL` — at the
  default package parallelism (214.7 s) and serially with `-p 1` (456.4 s,
  SPEC-051's serial rule for the live lane); after the rework, serially again
  (473.5 s, 14 `ok`, no `FAIL`).
  `bash skills/control-plane/test.sh` green: 211 passed, 0 failed, twice; 214
  passed, 0 failed after the collision case landed.
  Lane note: one parallel lane run reported
  `shim.TestSignalReachesTheRunner` — `shim: no runner process` (32.00 s).
  The shim starts its accept loop at `control-plane/shim/shim.go:80` and
  spawns the runner at line 82, so a client that dials inside that window
  gets the `s.cmd == nil` refusal at line 481. `control-plane/shim` carries
  no change on this branch, the test passes in isolation (2 runs), and it
  passed 110 repeats while a full lane ran beside it. The serial lane is
  clean. The order fix touches CDT-829's shim startup contract, so it is
  flagged for its own ticket. A serial lane run the same day reported
  `agent.TestSuperviseTheShippedLegClosesTheCDT819Shape` — `pidfile survived the
  close`. `Agent.completeRun` (`control-plane/agent/agent.go`) journals the
  terminal row, then stops the runner with `DefaultGrace`, then calls
  `removeRunFiles`, so a test that watches for the row and reads the file trail
  at once races the removal. The read is now bounded by that grace plus slack in
  `assertRunFilesGone`; the test passed 10 isolated runs and the unbounded read
  failed once in four lane runs. The order inside the close belongs to CDT-826's
  owner and is untouched here.

- Halted-run slot release (CDT-838 AC1–AC4): the per-reason table
  `control-plane/queue/slot_release_test.go` drives every reason in
  `journal.HaltReasons` plus `completed` and `failed` against the slot state, and
  pins each release pair ahead of the row that moved the state with that state
  named as the release's cause; the parked `workflow_halt` is pinned held until
  its close, a grant that named no host is pinned released, and the caps fold
  admits a waiter the moment the first run halts (no serve-time mask).
  `TestMachineHaltReasonsAreThePinnedSet` reads the machine's own `Reason*`
  constants out of `control-plane/run/machine.go`, so a new halt reason fails
  until its release is pinned too.
  `control-plane/agent/slot_release_test.go` proves the stop whose best-effort
  release verb dies still closes the slot, and that the stalled halt releases
  with the halt while its re-admission re-grants through the queue.
  `control-plane/chief/slotsweep_test.go` seeds the incident's leak — held slots
  on a halted, a failed, a completed, and a parked run — and proves the scan
  releases the first three with the cause on each row, leaves the park and the
  run the same pass re-supervises alone, writes nothing on a journal it cannot
  replay, and serves `GET /v1/queue` with no `held` row for the dead run. With
  `run.Machine.releaseSlot` stubbed to the pre-fix no-op, every AC1 and AC4 pin
  fails at that seam (`slot = "held"`).

- Premise turn-begin (CDT-884 AC1–AC9): the fake Grok ACP session accepts the
  first `session/prompt` and starts no turn until a second prompt, while the
  premise outcome stays open until the documented turn-begin witness lands;
  write-to-wire is pinned as not delivered; the probe-picked arm after
  `mcp_init_completed` carries the orchestrate premise into turn 0; the local
  slash-command hint reply does not close the pair; non-ACP hosts keep
  fail-open; the no-turn stall reading and the named default bound are pinned
  (10 s at CDT-884; 120 s and settable per SPEC-065 ### CDT-909);
  the CDT-854/CDT-883 seams are unchanged. Read-only evidence: CDT-880
  `01a28f29-6ad9-7d72-a7c4-34099775ab9f`, CDT-872
  `01a29179-0905-70f1-a961-674da6e85fa2`, CDT-884
  `01a2928e-4936-7c00-8b16-850cade1590f`.

## Version History

| Date | Change |
|------|--------|
| 2026-12-27 | CDT-952 scoped (light): omp runs were blind in chiefd on omp 19.8.14 (no session id, no output, no turn end, corrections queued). New `### CDT-952` AC1–AC9 (AC8, AC9 `[process]`). AC1 — premise is the RPC `prompt` command and `steer` stays for corrections; the omp turn end decodes `agent_end` (plus `prompt_result`) for both `prompt` and `steer` starts. AC2 — session id from the `get_state` response `data.sessionId` (the RPC route emits no `session` frame; headless resume keeps `{"type":"session","id"}`), journaled without a turn. AC3 — `/v1/runs/{id}/output` and `/output/stream` serve the omp transcript once the session id is journaled, and the capture tail carries streamed `text_delta` text. AC4 — a correction after the turn end writes `steer`, closes `delivered: true`, and is recorded as a user message. AC5 — `omp --version` is probed at launch against the probed range 18.7.0–19.8.14; outside it or unparseable journals one `host_version_unverified` repair row and still runs. AC6 — `docs/internal/omp-host.md` carries the 19.8.14 frame table and session-id source. AC7 — Grok and Claude Code unchanged. AC8 [process] post-deploy driver check on a routed omp `idea` run (session id within 10 s, output lines, turn end, correction delivered and answered). AC9 [process] patch via `/release`. |
| 2026-12-24 | CDT-909: `### CDT-884` bound text updated to the 120 s production default and settable `premise_turn_begin_wait_s` (SPEC-065 ### CDT-909); SCOPE-Q-2 amended; no AC rule removed. |
| 2026-12-23 | CDT-889 scoped (light): a live upgrade with a mid-turn run keeps the turn going — sized reload wait, existing per-boot auto-resume, and a ride check that names each active run's outcome. New `### CDT-889` AC1–AC6 (AC5, AC6 `[process]`). AC1 — a `session/load` resume's captured-session-id wait uses a named reload bound sized from the resumed session's on-disk size (floor/ceiling, default >30 s when unreadable) instead of the 30 s premise wait; a large fake session answering past 30 s continues with no halt, and one past the bound halts `handshake_failed` naming the bound. AC2 — a reload failure lands `halted:handshake_failed` and the shipped CDT-860 per-boot ladder resumes it once through the same `session/load` route with the AC1 bound; second failure same boot asks the operator once; no second retry path or budget change. AC3 — `controlplane.chiefd.ride` enumerates every pre-restart active run from the journal, never treats an unreadable/timed-out snapshot as "no run was riding", and names each run `rode through`/`reloaded`/`halted` (reason)/`unreadable`/`done` with PASS/WARN/FAIL. AC4 — ride-through preference pinned: shim adoption before journaled-session reload before fresh spawn; CDT-891 quiet-shutdown release stays green. AC5 [process] post-deploy live `setup.sh` upgrade with one mid-turn run leaves it working and no manual resume; AC6 [process] patch via `/release`, both suites green, no committed journals/`.db`/renders, decision-card rules. |
| 2026-12-22 | CDT-906 amendment: AC3(a)'s release tag read moves from the `refs/remotes/origin/tags/` remote-tracking namespace to the local `refs/tags/v<X.Y.Z>` peeled to a commit equal to the `refs/remotes/origin/master` release commit (no network, no fetch refspec). Default git config never populates `refs/remotes/origin/tags/`, so the close leg saw no shipped release; the same fix lands in SPEC-063 `### CDT-906` AC3. |
| 2026-12-21 | Spec structure (CDT-860 rework, Tech Lead round 1): the `## Notes — CDT-884` block moved out of the `## Acceptance criteria` section — it sat between `### CDT-884` and `### CDT-859` and closed the section, so `m14-ac-split.sh` case 3 found no `### CDT-859` / `### CDT-860` subsection — to its place after the `### CDT-860` ACs and before `## Notes — CDT-860`, heading undemoted; AC10's wording now ends on the `/release` fold, the release word its `[process]` guard 1 needs. No AC text changed. |
| 2026-12-21 | CDT-860 scoped (light): every finding the ticket names gets a bounded recovery ladder — nudge, retry, wait out a model outage, then ask the operator — built on CDT-859's `idle_turn` finding and finished-run close and CDT-888's `injected` closure. New `### CDT-860` AC1–AC11 (AC10, AC11 `[process]`). AC1 — one ladder engine (`control-plane/chief/recovery.go`) with a closed ladder set, finite step lists and named bounds, one idempotent `repair` row per step, and the Chief UI run timeline rendering each step row. AC2 — `idle_turn` ladder: exact nudge correction, second nudge at 10 min, then operator question; acts only on the CDT-859 finding (no second idle detector). AC3 — nudge/correction delivery to a loaded mid-turn-halted session (S118 shape), closed `injected` before and after resume. AC4 — watch-cadence dead-runner reconciliation halts `lease_lost`, releases the slot, retries within budget, then asks; runs ahead of takeover. AC5 — `handshake_failed` gets one automatic retry per boot, then asks; new boot resets the allowance. AC6 — model outage: `waiting_model` served reading and repair row, no halt/budget, 60 s read-only probe, resume on answer, question after 30 min, never unlocks/restarts the server. AC7 — turn-error ladder: one exact resume correction, then question when a second unproductive error lands. AC8 — hermetic proofs each ladder to its last step plus S118 delivery, bounds, idempotency, UI, and read-only probe. AC9 — shipped surfaces unchanged. AC10 [process] post-deploy driver verification on installed chiefd. AC11 [process] patch via `/release`, green `control-plane/test.sh` (CDT-891 foreign failures named, not fixed), no committed journals/`.db`/renders, decision-card rules. |
| 2026-12-20 | CDT-859 scoped (light): chiefd reads host-session liveness and raises an `idle_turn` finding. New `### CDT-859` AC1–AC7. AC1 — one session-liveness reader behind a `SessionLiveness` seam: Grok `events.jsonl` (`turn_started`, `tool_started`/`tool_completed`, `turn_ended`), `subagents/*/meta.json` `"status": "running"`, the transcript's output lines, and worktree commits on a `.worktrees/` branch/slug naming the run's ticket; the journaled session id resolves parent sessions, a `You are a Grok Build subagent` `system_prompt.txt` never stands in, and Claude Code and omp answer the explicit no-reading result. AC2 — `idle_turn` raises on the Watch cadence when the last session event is `turn_ended` `completed`, no subagent runs, and the run is still `running` 10 min later (named 600 s default, test seam); journaled once per episode as a `repair` row with `target: "idle_turn"` (closed event-kind set unchanged — the CDT-854 `card_provenance_violation` pattern), served as `idle_turn: true` on `/v1/checks`, rendered on the run in the Chief UI; no nudge (CDT-860). AC3 — on `idle_turn` the finished-workflow check runs first: a `ship-choice` `merge` ledger card plus an origin release tag (`refs/remotes/origin/tags/v<X.Y.Z>`, offline, SPEC-010 D4(a)) or the ticket-matched completion banner completes the run via the CDT-812 close path (slot released, `run_completed` `signal` `shipped`/`banner`, host stopped, run files removed). AC4 — halted, suspended, claimed, slot-waiting, live-subagent, and no-reader runs raise none. AC5 — hermetic fixtures cover idle turn, finished run, live subagent, halted run, the exclusions, the injected-clock bound, episode dedupe, and the subagent-session exclusion. AC6 [process] post-deploy driver check on live chiefd within 11 min, recorded in Validation as post-deploy. AC7 [process] patch via `/release`, no journal/`.db`/render committed, decision-card rules. |
| 2026-12-20 | CDT-882 implemented (light): both follow-up hosts proved their cancel seam and are wired. Probe P-CC-HALT-1 (claude 2.1.352, the production stream-json argv) records the client's `control_request` with `request.subtype: "interrupt"` answering the in-flight call as stopped, the host echoing the request id, and the turn closing `terminal_reason: "aborted_tools"` with the second call never issued — its control recording ran both calls and closed `"completed"` (fixtures `claude-code-halt-stop-frames.jsonl`, `claude-code-halt-run-control-frames.jsonl`). Probe P-OMP-HALT-1 (omp/19.8.3, `omp --mode rpc`) records the RPC `abort` command closing the in-flight call, answered `{"command":"abort","success":true}`, the turn closing `prompt_result` `status: "aborted"` with `session_settled` and no second call — its control recording ran both and closed `"completed"` (fixtures `omp-halt-stop-frames.jsonl`, `omp-halt-run-control-frames.jsonl`). Both specs gain the decoders their recording proves (`tool_use`/`result` on stream-json, `tool_execution_start`/`prompt_result` on RPC) plus `TurnCancelFrame`, and `spec.TurnCancelFrameNeedsSession` records the addressing rule the probes settled: Grok's `session/cancel` names `params.sessionId` and the stop leg waits on the captured id, while the two probed frames are addressed by the stream they ride (the omp RPC route answers no session frame at all, so its stop leg cannot wait on an id). Proofs: the recorded-fixture captures in `hostadapter/cdt882_test.go` (byte-shape of the encoded frame, one stop per boundary, the halt-clock rule, the non-vacuous control, the named idle reading, and the proven-set gate over the closed host set) and the three-part end-to-end legs in `agent/cdt882_test.go` for each host, with the inert transport writing nothing at the halt. The CDT-854 AC2 note and AC6 ship summary are amended to the proven set; mini-swe and any host outside the closed set keep the inert, fail-closed leg. |
| 2026-12-20 | CDT-884 scoped (light): Grok ACP premise closure moves from write-to-wire to a documented turn-begin witness with a short (≤10 s) bound and the probe-picked arm after `mcp_init_completed`; read-only CDT-880 / CDT-872 / CDT-884 sessions show the first `/orchestrate …` prompt answered locally as an ambiguous slash command (`/orchestrate names more than one skill`, `turn_completed` 34–180 ms, no model turn) before/around `mcp_init_completed`, with `turn_started` only in the host `events.jsonl`. New `### CDT-884` AC1–AC9 (AC3, AC6 `[process]`); SCOPE-Q-1 requires probe P-GK-PREMISE to pin the turn-begin witness and the live arm. |
| 2026-12-18 | CDT-881 scoped (light): a suspended run's resume re-created the lease at token 1 for a run whose journal token was N (CDT-874: lease row token 1 vs replayed token 7), so Stop and later takeover failed fencing. `SuspendClose` drops the row and `acquireLease` met `ErrNoLease` and inserted token 1 without journaling `lease_acquired`. AC1–AC5 fix missing-row acquisition to continue from the replayed token (`N+1` + `lease_acquired` for a new owner), prove stop and restart takeover after suspend→resume, and pin the claim→takeover→suspend→resume→stop hermetic test. |
| 2026-12-18 | CDT-854 AC2 re-armed to the operator's ruling (DRIVER-RULING-854-AC2-1, chiefd correction seq 53461, after the Step 9 TL re-review halted on BC1). The AC2 proof carried a marker file the child wrote when it read a frame with `"outcome":"approved"`; the production argv auto-approves its own tool calls and sends this client no permission ask at all, so on that transport no approval frame exists and the marker could never appear — the "no post-halt tool call executes" claim was asserted by a witness that cannot fire, and the recording shows the boundary call's `tool_call_update` already `in_progress` when the cancel lands. AC2 now states the ruling's bar: a call already running when the stop lands may finish (its own mutation is out of scope), the halt stops NEW work, and the proof is a bounded cancel latency measured against the `run_halted` row, a second tool call the session really attempts and never starts (attempt recorded, no post-stop `tool_call` frame, no mutation), and a cancelled turn on a runner that stays loaded so the correction resumes the same session. AC2 also carries the operator-approved host scope: proven on the Grok ACP transport only, Claude Code and omp have no probe-proven cancel frame and their legs stay inert/fail-closed, the driver files the follow-up ticket, and no unproven seam is built for them. |
| 2026-12-17 | CDT-850 scoped (light): CI red since v2.9.53 from the CDT-840 tests. Root causes: the `control-plane` job runs as UID 0 in the G-02 container, so the fixtures' `os.Chmod(.claude/runs/agent, 0o500)` adoption-leg failure never fails (root bypasses the write bit; the fixture systemd stand-in works — green arms pass), and the `CDT-840 AC2 sidecar lines` check compares untrimmed BSD-padded `wc -l` output to `'1'` on macOS. New `### CDT-850` AC1–AC8: the `control-plane` push job and macOS push/dispatch lanes pass post-deploy (AC1/AC2); CDT-840 AC1–AC4 coverage stays with `t.Skipf` naming any missing facility, grep-able in the CI log, probes answering in seconds (AC3); no runner config (AC4); the Go fixtures inject the leg failure root-proof and all four red/green arms run for real in the G-02 container and on the dev box (AC5); the sidecar check trims the count and stays exact (AC6); scope is those tests/helpers only, product code only on a proven product bug named in the ship summary (AC7); ship gate is the `feat/CDT-850` push plus `smoke.yml` dispatch `macos_runner=self` green, released as a patch via `/release` (AC8). |
| 2026-12-15 | CDT-840 rework (Tech Lead round 1, AC4): the ride row's scope evidence stopped being a decoration on one verdict. `cp_row_rides` attached the ended-scope note only on the not-riding branch, so a rider whose road read `fallback` landed on the CDT-660 WARN — the CDT-836 incident shape reporting as an expected re-spawn. The scope reading now runs for every rider in the ride window except a `done` one (a run that ended the ride ends its own scope) and an ended scope FAILs the row on its own. Discovery also moved: `cp_ride_ended_scopes` listed units with `systemctl --user list-units --all` after the restart, which cannot see a transient scope systemd has freed — the live incident's unit was undiscoverable and the detail degraded to `CDT-742-r3: not riding`. `cp_ride_snapshot` now records each rider's scope units before the restart and `cp_ride_ended_scopes` judges that record first, the post-restart listing staying as the fallback. Proofs: the driver's freed-scope cases (`CP_FAKE_SHIM_SCOPES_GONE` — the unit is listed for the snapshot and gone after the restart) for a not-riding rider and for a `fallback` rider, both asserting the unit name in the FAIL. |
| 2026-12-15 | CDT-840 implemented (light): AC1 — the takeover proved its own act from the run's journal position (`takeoverConfirmed`: `LastSeq > since` and `running`), which the takeover's own claim row satisfies, so a failed adoption reported `taken` (the bucket `logTakeover` never prints) while `agent/adopt.go` `attachShim` and `supervise`'s entry legs ended the adopted runner with `_ = proc.Stop(0)` — the shim stop verb, ending runner + shim + transient scope with no row and no log line (the 14:16Z live signature: lease taken, scope ended, no `agent.start`, no adopted stint). `takeoverConfirmed` now proves the road row (`stint_started`/`run_started`/`run_resumed`/`agent.start` past the snapshot — the shape `cp_ride_road` reads); an adoption leg detaches the shim and names the leg on the diagnostics channel (`agent.releaseAdopted`), leaving the runner, scope, and socket for the next pass; `shim.Launcher.Launch` gives the shim chiefd's stderr so its exit line is recoverable. AC2 — the rollback restore gains its replay-strength half: `cp_journal_replay_refusal` reads `journal: replay seq N` off the run read and `cp_journal_relocate_row` moves that row verbatim into `<run.db>.replay-refused.ndjson` beside the journal and out of it (dropping `events_no_delete` for the delete, re-applying its stored DDL after), bounded by `$CP_REPLAY_MAX` inside `$CP_REPLAY_WAIT` with a spent bound FAILing the row and naming seq and file; CDT-832 AC4 is amended to the restored record. AC3/AC4 — `TestTakeoverNeverReportsTakenFromTheClaimRow` and `cmd/chiefd`'s `TestAdoptionFailureLeavesTheShimRiderRunning` (red: `runner pid 663092 exited (signal: killed)` plus per-pass re-spawn churn; green: the rider survives on its own pid), the driver's scope cases (`cp_ride_ended_scopes` names `dev-team-shim-<run>-<pid>.scope` in the ride FAIL; a standing scope adds no note), and the driver's replay cases (sidecar intact, row out of the journal, trigger restored, API back to 200). AC5 — `journal.applyResumed` and `chief.Resume` exempt `operator_halt` (budget 0) from the spent-budget refusal; the takeover still refuses it, `retry` keeps new-session semantics, and every other spent-budget resume still answers `journal.ErrBudgetExhausted`. |
| 2026-12-15 | CDT-840 scoped (light): the 14:16Z live upgrade 0.9.32 (`5b91deb0`, v2.9.46) → 0.9.33 (`57ac130b`, v2.9.47) with three active runs killed two shim riders (lease taken, shim scope ended, no runner followed), re-spawned the third with no shim, rolled back, and left `GET /v1/runs` at 500 on the replay of CDT-838's own `slot.release` row (seq 139681, `halted:operator_halt`) — the restored 0.9.32 binary replays at schema strength but not at replay strength. New `### CDT-840` AC1–AC7: the adoption cause is named by evidence and fixed (AC1; suspect set — the CDT-838 slot sweep inside `TakeoverScan`, the orphan-shim sweep's judgment of the previous build's shims, the host adapter's adopt/resume against a live host session); the rollback restores at replay strength — a row the restored binary refuses is relocated beside the journal, never lost or edited, amending CDT-832 AC4's "in the restored journal" to the restored record (AC2; the CDT-838 write side is not the fix — the fold and sweep keep writing); the red/green adoption proof rides a test unit in both directions (AC3); the ride check FAILs before the rollback and names the ended scope unit (AC4); and `POST /v1/runs/{id}/resume` on `halted:operator_halt` resumes the journaled host session without spending a budget that does not exist — the takeover keeps refusing `operator_halt` and `retry` keeps its new-session semantics (AC5). AC6 is the `[process]` live-upgrade proof (the release's own setup.sh, 2+ live runs) and AC7 the `[process]` patch release; the live unit and the live `run.db` are read-only evidence. |
| 2026-12-15 | CDT-834 (SPEC-054) cross-reference: the takeover's parked set gains `suspended`. A parked run holds no lease, no slot, and no runner, so the startup takeover selects nothing for it and the reconciler repairs nothing on it (SPEC-054 D6); a start that reaches it refuses with `agent.ErrSuspendedState` before any lease write, the sibling of `ErrHaltState` in AC1's exclusion list. The park's resume also fixes the leg order in `agent.Supervise`: a resume from `suspended` journals its state row ahead of the orphan kill and of admission, because `agent.kill` and the queue's rows are side-effect rows, legal from `running` only (CDT-721-C4) — the resume that meets the stale pidfile a park leaves when its unit restarted before the boundary is the resumed attempt, never a row on the parked state. Proofs: `TestSuspendedRunSurvivesRestartAndResumes` (`control-plane/cmd/chiefd/`), `TestResumeOfAParkedRunSpawnsTheNextAttempt` (`control-plane/agent/`). |
| 2026-12-15 | CDT-838 implemented (light): the halt now carries its own release. `run.Machine` gained the `Slots` seam (`run.SlotReleaser`): the halt, complete, and fail verbs fold the queue's release intent + outcome ahead of the state row inside their own `BEGIN IMMEDIATE` fence, the parked `workflow_halt` writes none (CDT-731 AC7's D8), and the stalled halt releases with the halt — the CDT-721-C4 replay-grant note is amended: the stalled run's takeover re-admission re-enters the gate and re-grants through the queue. `queue.Queue.ReleaseHeld` closes the slot from the ledger's own held row (a grant that named no host still releases; the intent's `cause` names the state) and `queue.Queue.ReleaseSwept` is the sweep's lease-free path. The agent wires the seam from the admission it carries (`admission.releaser`, `superviseRun`, `adoptRun`, `Stop`) and reconcile wires it from the journal's queue, so the reconcile halt releases too. `chief.sweepSlots` runs on every takeover pass (startup and each halt-watch tick): it releases a held slot whose run reads a named halt other than the parked `halted:workflow_halt`, `completed`, or `failed`, names the state on the row, and skips the pass's own selection set, a parked run, and a run whose journal will not replay (AC2). `journal.apply` exempts `slot.release` from the terminal refusal and `applySideEffect` accepts it from every state at or past running — the row closes the node's slot ledger and moves no run state; `new` and `claimed` keep the refusal. Proofs: the per-reason table `queue/slot_release_test.go` (every `journal.HaltReasons` reason plus `completed`/`failed`, the release pair ahead of the state row, the cause, the hostless grant, the caps fold), the source-pinned closed set (`TestMachineHaltReasonsAreThePinnedSet`), the agent's lost-release seam and stalled re-grant (`agent/slot_release_test.go`), and the sweep plus the queue surface (`chief/slotsweep_test.go`). With the machine's fold disabled the AC1/AC4 pins fail at the lost-release seam with `slot = "held"`. |
| 2026-12-15 | CDT-838 scoped (light): the live `GET /v1/queue` shows CDT-715's slot `held` on a run that reads `halted:operator_halt` — the leak counted against `host_run_limit.grok: 3` and starved CDT-828 and CDT-742-r2 until the driver raised the limit to 5 (S43) — and no verb releases it: `POST /v1/runs/CDT-715/stop` refuses a halt that is not parked. Scope-time audit: every release today is a separate, best-effort queue transaction ahead of the state row (the CDT-721-C4 order, fail-open per C1), recovered only by the takeover's replay-grant at a next supervision that a halted or completed run never has; `stopAdmission` skips a held row whose fold names no host, the reconcile halt writes no release, and the stalled halt holds its slot for the re-admission to re-derive — any of the windows leaks the slot permanently. New `### CDT-838` AC1–AC4: the halt, complete, and fail verbs carry the slot's release inside the state transaction (the fold's legality unchanged — the release rows fold while the state is still running; no event kind), the parked `halted:workflow_halt` keeps its D8 slot-until-the-close exception, and the stalled halt's release amends CDT-721-C4's replay-grant note (the takeover re-admission re-grants through the queue instead of re-deriving a held grant); the takeover scan sweeps held slots off halted (not parked) and terminal runs each pass and journals the cause (AC2); `GET /v1/queue` never shows `held` for a run that is not running, claimed, or parked — ledger truth, never a serve-time mask, because the caps fold the same rows (AC3); a per-reason pin drives the machine's whole named halt set plus both terminal states against the slot state, workflow_halt's park excepted (AC4). AC5 is the `[process]` post-deploy AC (the driver verifies the live CDT-715 slot reads `released`; live `run.db` and the live unit are read-only evidence) and AC6 the `[process]` release AC (patch; `control-plane/VERSION` bumps, the plugin triple rides; subject ends `(CDT-838)`; rework card before the release commit, merge card after the push, per the operator's binding answers). |
| 2026-12-15 | CDT-830 fixed: the stall reading carries the stamp's arrival window, and the completion close folds the stop-owns-the-close doctrine inside the fence. **AC1** — the trigger is pinned, not hypothesized. On the pristine pre-fix tree (`git archive` of the pin commit) all four new proofs fail: `TestStallReadingIsBoundedByTheStampWindow` (`run`) and `TestStallReadingNeverManufacturesAStallFromTheStampWindow` (`agent`) — a beat journaled at 09:30:00.9 carries the stamp `09:30:00` (`tsLayout` has no fractional field), and a watchdog reading 600 ms later answers `watchdog on a run beaten inside the limit: halted=true` — `TestSteerReadingInsideTheStampWindowIsNotLost` (the steer-lost reading calls a run beaten 0.6 s ago lost), and `TestRunnerExitCloseFoldsOnAHaltThatLandsAfterTheGuardRead`, which fails with the CI 49298098525 attempt-2 signature verbatim: `runnerExit: journal: replay seq 0 (run_completed): journal: invalid transition: run_completed from halted:operator_halt`. 20 pre-fix runs of the two CI-named tests under a concurrent suite passed — the shipped flake needs the reading to cross a wall second inside the margin, which the pins force. The scope-time diagnosis stands, uncorrected. Cure: `journal.StampResolution` (the window `tsLayout` fixes, one second) is the bound, and `journal.LivenessPastLimit` / `journal.State.StallReading` are the one vocabulary every stall reader now shares — `run.stallReading` and the halt gate's lease re-check, `Lease.Expired` and `acquireLease`'s compare-and-set cutoff, `RecoveryPlan`, the chief board (`quietReading`) and check (`Checks`) readers, and the agent's steer-lost reading — so a liveness row that landed inside the limit's window by true elapsed time never reads stalled. Detection latency grows by at most that window. No timeout, deadline, stall limit, grace, or wait bound was raised. **AC2** — `Machine.Complete`'s transaction names a halt in the state it replays with the new `run.ErrHaltOwnsTheClose` and writes nothing; `agent.runnerExit` folds that fold in `haltOwnedClose` (nil exit, run files gone; a parked workflow halt keeps its files and returns the slot, CDT-731 AC7's shape). CDT-675's fail fence stands — `Fail` from a halt state still lands — and every refusal that names no halt still surfaces: `TestCompleteStepsAsideOnAHaltInsideTheFence` pins the fold, the no-write, `journal.ErrTerminalState` on the terminal run, and `journal.ErrStaleToken` on a lost lease. **AC3 sweep** — (1) the two park-clear "within one heartbeat interval" wall-clock checks (5 × `pollInterval`, in `TestSuperviseParkedRunClearsWhenTheOverrideLandsInAChildLedger` and `TestSuperviseParkedRunClearKeepsTheSessionAndSpendsNoBudget`) measured the scheduler, not the mechanism; the new `clearKeepsTheLeaseInsideTheWindow` cures them by row identity — it replays the rows up to the clear's own `run_resumed` row and reads them with the one stall reading, so the proof states AC8's property (the parked loop's lease never ages into the takeover's window) and a descheduled poll tick cannot outrun it. (2) The five heartbeat-cadence tests — the two CI-named plus `TestSuperviseParkedRunKeepsItsRows`, `TestSuperviseABannerCompletesOnlyItsOwnRunInReverseStartOrder`, `TestSuperviseSilentSessionHaltsPremiseUndelivered` — are cured by the AC1 mechanism (the manufactured stall was the only thing that could outrun their beats); no wait in them moved. (3) The sweep's new finding: one vocabulary moves the takeover door, so every seam that encodes "this lease is now legally expired" carries the same window — `agent_test.go` `takeoverWait` 1300 → 2300 ms, `killtest/phases.go` `StallSleep` 1300 → 2300 ms and `TakeoverWait` 1500 → 2500 ms, `chief/steer_test.go` 1200 → 2200 ms, `chief/snapshot_test.go` 109 s → 109 s + the window (fixture limit 108 s), `run_test.go` `TestLeaseFencing`'s advance + the window. Each moved by exactly `StampResolution`, the bound the mechanism gained under AC1's allowance, never by a tuned margin. (4) Inventoried and unchanged: the `parkWindow` (10 × 100 ms poll tick) never-parks windows (the CDT-808 AC1 / CDT-814 AC4 shape), the 25 ms `waitsFor`/`waitFor` poll deadlines, `killtest/restart_test.go`'s `waitLeaseExpired` (it polls `Lease.Expired` itself, so it rides the reading), and the reconcile clock advances (minutes). **AC4** — 50-run proof, host runner (go 1.27.2, `-race -count=1`): 50 invocations of the CI-named + swept `agent` set (9 tests) and 50 of the `run` set (3 tests) — 100 invocations, 100 PASS / 0 FAIL — with a second suite (`go test ./... -count=1 -race`) running concurrently as the CDT-810 load shape; the four fixed-name `*Live` container tests are skipped in the load instance so the two suites never collide on `devteam-run-live-*`. Two full load cycles completed under the proof. `bash control-plane/test.sh` (the CI shape) is green: 14 packages `ok`, the four live container tests included. **Foreign `-race` failures named, not fixed (AC5's rule)** — `bash control-plane/test.sh -race` is not green on this box: a shim-socket data-race family fails (`agent`: `TestStopOfAShimRunGoesThroughTheSocket`, `TestShimSteerReachesTheRunnersStdin`, `TestSuperviseShippedLegWaitsForThePushAndTheCurrentTurnEnd`; `chief`: `TestShimSocketsReadTheRunStore`, and `TestTakeoverRefusesAShimVersionItDoesNotSpeak` under load; `shim`: `TestServeOwnsTheRunnerAndAnswersStatus`, `TestWriteCarriesTheInflightRequestID`, `TestStopEndsTheRunnerAndRemovesTheSocket`, `TestExitEventReachesTheWatcher`, `TestSignalReachesTheRunner`) plus `TestContainerSessionNeverSeesTheDockerSocketLive`, which fails on the same marker. Every one of them fails identically on the pristine pre-fix tree under the same command on this box (same assertion line, same `race detected` marker), the CI control-plane job runs `go test ./...` without `-race`, and no file in this diff touches `control-plane/shim/`. For the driver to rule on. **AC5** — patch: `control-plane/VERSION` bumps at `/release` (the CDT-692 gate) and the plugin triple rides. |
| 2026-12-14 | CDT-832 rework (Tech Lead round 1, AC3): the row move stopped being able to drop rows in silence. `cp_db_move_rows` ran `insert or ignore` and read `select changes()`, so a moved row whose `idempotency_key` collided with the pre-open copy (the unique partial index `idx_events_idem`, `control-plane/journal/schema.sql`) was skipped and the `moved`-arm clause still stated the bound as zero — an undercount the restore row certified. The move is now a plain `insert` under `sqlite3 -bail`, the landed count is checked against the source count past the bound, and any undercount refuses the rollback with the reason on the row. Proof: the driver lane seeds a journal carrying `agent:start:CDT-832#1`, has the discarded chiefd write a row on that key past the pre-open `max(seq)`, and asserts the refusal (exit 2, the new binary in place, no zero-bound claim, no copy left behind). The lane also carries the refusal reason on stdout: `cp_db_move_rows` runs inside a command substitution, so a global set there never reaches the row. |
| 2026-12-14 | CDT-832 implemented (light): the adoption cause is named and fixed — the takeover gate keyed a live run's eligibility on its lease's clock (`Lease.Expired`) while `setup.sh` judges the ride 90 s after the restart and a live lease carries `stall_limit_s=108`, so the incident's adoption was structurally impossible inside its own window; `run.Lease.Takeable` (time-expired OR owner-process-gone) now gates `chief.takeoverSelect` and `acquireLease`, with the compare-and-set keeping its heartbeat cutoff. The rollback restore is row-safe: the pre-open copy is taken with `sqlite3 .backup`, the journal is copied again at the stop moment, and the restore uses the stop copy when the schemas match or moves the newer rows into the pre-open copy across a bump, refusing the rollback when a copy or a move cannot run (AC3/AC4 supersedes CDT-831 AC2's row-loss bound). The currency and rollback rows retry `GET $CP_VERSION_URL` to `$CP_VERSION_WAIT` (default `$CP_RIDE_WAIT`) after an upgrade restart and name the elapsed wait on the FAIL (AC5). Proofs: `TestTwoShimRunsRideTheUpgrade`, `TestLeaseTakeoverAdmitsAGoneOwnerInsideItsStallLimit`, the gone-owner row of `TestTakeoverSetSelectionPredicate`, and the driver's stop-copy / row-move / refusal / bounded-read cases on a real sqlite journal. |
| 2026-12-14 | CDT-832 scoped (light): the 21:26Z live upgrade incident — the first live CDT-829 test, two active runs, chiefd 0.9.30 (`285374bc`) → v2.9.44 (`c56a17bc`) — failed in a chain of three defects. The new chiefd re-spawned both runs instead of reattaching to the shims the previous build spawned, `controlplane.chiefd.ride` failed 90 s after the restart, and `setup.sh` rolled back to `285374bc`; the CDT-831 AC2 rollback copy was taken before the build, so every row written between the copy and the restore is gone (CDT-830 8156→8122 events, CDT-742 1138→1098, the discarded chiefd's takeover rows included) and CDT-830 lost its host session to a fresh attempt 2; and two verify rows FAILed on `GET /v1/version` reads that hit connection refused too soon after a restart. New `### CDT-832` AC1–AC7: the adoption cause is named by evidence and fixed, the suspect set being the socket protocol handshake, the orphan reaper (the shim scopes embed the spawning chiefd's pid, so a pid-keyed check orphans every live shim), and the takeover order (AC1); the hermetic suite reproduces the incident on a test unit — two fixtures on build-A shims upgrade to build B and are adopted with no new attempt and no new session, and the rollback direction is adopted too (AC2); a rollback never drops journal rows — the restore carries every row through the stop moment and the restored binary can open it, superseding CDT-831 AC2's row-loss bound on exactly that point (AC3); the discarded chiefd's takeover rows stay auditable after the rollback (AC4); the currency and rollback verify rows wait bounded for the served version after each restart before they FAIL, the bound not raised as the fix (AC5). AC6 and AC7 are the `[process]` ACs: the driver repeats the live upgrade with two active runs after release, and the release is a patch via `/release` (subject ends `(CDT-832)`; rework ship-choice card before the release commit, merge card after the push; never `decided_by: user`, never `halt`). The live unit and live `run.db` are read-only for this ticket's evidence. |
| 2026-12-14 | CDT-831 scoped (light): the 16:27Z upgrade incident, three defects in one run — the verify probe read its journal with `control-plane/dist/journalctl` still on the SPEC-043 M12 "present — not rebuilt" path (schema 1 reader against a schema-2 chiefd: a false FAIL), the CDT-829 AC4 rollback restored the 0.9.25 binary onto a `run.db` the new chiefd had already migrated to schema 2 (crash-loop to `start-limit-hit`, about 40 s of chiefd down, hand-recovered), and three rows passed on nothing (`controlplane.chiefd.rollback` on a ride wait with nothing to wait for, ride rows over all 74 board runs including terminal ones with `state unreadable` counted as riding, `controlplane.chiefd.currency` passing on an unreadable served version). New `### CDT-831` AC1–AC7: the install builds every binary its verify table runs, the journal CLI included (AC1, the M12 skip gone from install mode); the ride snapshot copies `run.db` before the new chiefd first opens it and the rollback restores the copy with the old binary (AC2 — chosen over refusing the rollback, which the ticket offered as the other arm, because it keeps CDT-829 AC4's one rollback contract and loses no riding run; the bound — rows written between copy and restore — is named in the table); the rollback PASS rests on `is-active` plus a served `GET /v1/version` (AC3); the ride rows count only runs active before the restart and never pass on `state unreadable` (AC4); the currency row FAILs on an unreadable served version (AC5, superseding CDT-670 AC3's never-fail rule on exactly this point); the suite reproduces the incident shape on a test unit and fixtures (AC6). AC7 is the `[process]` release AC (patch; subject ends `(CDT-831)`; rework ship-choice card before the release commit, merge card after the push; never `decided_by: user`, never `halt`). |
| 2026-12-14 | CDT-830 scoped (light): CI run 49298098525 (v2.9.41 `ab616777`, a release that touched only `skills/release/`) failed `TestSuperviseParkedRunClearKeepsTheSessionAndSpendsNoBudget` — a run the loop was actively beating landed `halted:stalled` — and attempt 2 failed `TestSuperviseSteerThenOperatorStop` with a spurious `supervisor exit` from a refused completion. Two diagnoses, both named by evidence: the stall reading (`run/machine.go` `stallReading`) compares wall clock against a second-truncated heartbeat stamp, so at the CDT-656 fixture shape (beat 500 ms at a 1 s limit) the stamp's own truncation consumes the one-missed-beat margin before any descheduling — a heartbeat stored at X:59.9 read at X+1:00.05 reads 1.05 s quiet on a run beaten 0.05 s ago; and `runnerExit` reads the stop-owns-the-close state once outside the transaction, so a child exit landing between the stop verb's outcome row and its halt row reaches `m.Complete` and the fenced refusal (`replay seq 0 (run_completed)` — the in-memory event folded after the halt row) surfaces as the supervision's exit error instead of the quiet step-aside. New `### CDT-830` AC1–AC5: the stall judgment cannot manufacture a stall from the stamp's truncation, one vocabulary across every stall reader, no new wall-clock number tuned (AC1); the completion close folds the stop-owns-the-close doctrine inside the fence while the CDT-675 fail fence and every non-halt refusal still surface (AC2); the sweep cures the five heartbeat-cadence tests and the two park-clear wall-clock budget checks with row identity, the fenced fold, or the `Agent.Now` clock seam, never a bigger deadline (AC3); the CDT-808/CDT-814 50-run `-race` proof under parallel load (AC4); and AC5 is the `[process]` release AC (patch; `control-plane/VERSION` bumps per the CDT-692 gate, the plugin triple rides, subject ends `(CDT-830)`; rework card before the release commit, merge card after the push). |
| 2026-12-14 | CDT-829 AC-wording reconcile (Tech Lead REQUEST CHANGES on the first delivery, `443bacce`): AC1 promised "no ACP message is lost" beside a gap buffer that is bounded, so the promise now rides the bound — nothing is lost within it, the newest bytes are kept past it, the older ones are dropped and named on the shim's log — and AC2's replay sentence reads "within that buffer's bound". AC2 gained the adoption gate the code applies (the host matrix's stream cell, plus AC7's version pin), which the prose had never named, and AC6 gained the `Verify:` line the other ACs carry, naming its assembly proof `TestShimRunRidesTheChiefdUnitRestart`. No buffer size, AC list, or design choice changed. |
| 2026-12-14 | CDT-829 scoped (light): chiefd stayed on 0.9.25 through three releases because no idle moment comes — two slots are always in use — and a restart kills a run structurally: the runner is a chiefd child inside the unit's `KillMode=control-group` cgroup, and chiefd holds the ACP stdio pipes, so the session loses its client and today's takeover can only re-spawn a fresh attempt. New `### CDT-829` AC1–AC8 with the design named: a per-run shim supervisor (containerd-shim shape) launched in its own transient systemd scope — it owns the runner and its stdio, exposes one local Unix socket per run, and a restarted chiefd reconnects and reattaches as the ACP client (AC1/AC2); `setup.sh` upgrades with active runs, waits bounded for adoption, and rolls the previous binary back on a failed verify (AC3/AC4, both restarts survivable); a shim gone (crash, reboot) falls back to the CDT-660 re-spawn and the journal says which road (AC5); the socket protocol is versioned and local-only so rollback adoption works (AC7); no new journal event kind (AC2, the closed-set rule). Alternatives rejected and recorded: scope-only (does not restore the client), chiefd re-exec (a special case that still needs the route), one per-node shim daemon (moves the wait-for-idle problem a hop). AC8 is the `[process]` release AC (patch; subject ends `(CDT-829)`; `package.json` rides until CDT-827 ships; the live unit never restarted for evidence — halt at plan-approve, the shim design is the driver's review object). |
| 2026-12-14 | CDT-820 scoped (light): the foreign flake CDT-814's ship gate named (2026-12-13) — `control-plane/journal` `TestReplayProjectsEveryKind` (`replay_test.go:203: attempt boundary = "…:30Z", want the run_started ts "…:29Z"`) — is a stale test, not a replay defect: the assertion pins CDT-719 AC1's boundary to the `run_started` row while CDT-731 AC3 and CDT-751 AC2 moved it to the `run_resumed` row's ts (`applyResume` already implements that; `State.AttemptTS`'s doc states it), and the seed's two halts and two resumes put the last resume row and `events[1]` in different wall-clock seconds whenever the burst of appends crosses one — RFC3339 second precision, the same second-truncation family CDT-814 cured in `chief/e2e_test.go`. New `### CDT-820` AC1–AC4: the boundary assertion reads the last `run_resumed` row's ts back from the seeded rows (row identity, no wall-clock constant), the package-wide sweep on same-second row dependence found exactly this one site, the CDT-808/CDT-814 50-run `-race` proof under parallel load, and AC4 is the `[process]` release AC (patch; `control-plane/VERSION` moves per the CDT-692 gate, the plugin triple rides, subject ends `(CDT-820)`). Scope-time inventory: no other assertion in `control-plane/journal` depends on live-seed rows sharing a second. |
| 2026-12-13 | CDT-826 scoped (light): the CDT-812 AC1 shipped close leg fired mid-release on CDT-816 — it journaled `run_completed` `signal: shipped` on the release fold's LOCAL `master` commit `e3e35c4e` (18:18:28Z) while local `master` was ahead of `origin/master` by one, with no `v2.9.35` tag, no push, no CI, Linear open; the ended-turn reading had latched on an earlier turn. Two causes, both in the leg's signal set. New `### CDT-826` AC1–AC3: the commit signal reads `origin/master` (the remote-tracking ref the push moves — chosen over a `vX.Y.Z` tag, which exists before the push), and the ended-turn signal is scoped to the current turn by stamping the last ended-turn frame and requiring it at or after both the ship card's stamp and the matched commit's committer date (second-granularity ties count as after — the CDT-814 stamp lesson). The chief-side shipped render (`ship.go` `shippedNow`) keeps its local-`master` read — scope note, not an AC. AC4 is the `[process]` release AC (patch; subject ends `(CDT-826)`; rework card first, merge card last, per the operator's binding answer). CDT-812 AC1(b) and AC1(c) are superseded on exactly those two points. |
| 2026-12-13 | CDT-816 AC2 errata (Tech Lead REQUEST CHANGES on the first delivery, `d4e324d6`): the mapping's clean-pass vocabulary was incomplete. `skills/autopilot/self-answer.md` M4 § e answers a clean gate `scope-confirm → proceed`, `plan-approve → approve`, `ship-choice → pr`, so the dominant plan-approve verdict on the live record is `approve` (259 against 44 `proceed`; scope-confirm `approve` 2, ship-choice `approve` 1) and a table that named only `proceed` served `plan` for most runs past plan-approve. AC2's table now names `proceed`/`approve` at all three gates — the rungs, their order, the last-mapped-card rule, and the fail-closed law are unchanged, and the AC's ladder proofs now plant `approve` cards. The same review landed the copy-extract the plan owed (SPEC-003): `chief.foldLedgerCards` is the ledger-set walk `shipCardForTicket` and `ledgerPhase` now share, each keeping only its per-card rule, and `cardMovesOn` names its own fail-closed arm — an unparseable stamp keeps the best card, so a first mapped card stamped unparseably freezes the reading at the earliest rung the set proved. |
| 2026-12-13 | CDT-816 scoped (light): the served `phase` is null on every live run because the C3 phase-event spool (CDT-642 C3) has no writer — `$MROOT/.claude/runs/spool/` is empty, so `chief.currentPhase` fails closed to nothing and every Chief UI phase bar (SPEC-045 ### CDT-813 AC1) stays grey on real data. The served phase derives at serve time from the records the run already writes — the replayed journal state plus the ticket's decision-card ledger set (the `### CDT-812` AC3 ledger-set rule), mapped onto the UI's ladder vocabulary (`claim`/`plan`/`implement`/`review`/`qa`/`ship`/`wrap`; last mapped card wins, `run_completed` → `wrap`, no data → absent). No new journal event kind, no spool write, no orchestrate-skill change. The live `run.db` CHECK drift and the silent `journalProgress` swallow stay CDT-824's — the phase reading writes no journal row and reads no `run_progress` row. New `### CDT-816` AC1–AC5 plus AC6 as the `[process]` release AC (patch; renders into `/tmp/CDT-816-renders/` for the driver's review, live bars verified post-deploy per the operator's binding answer). |
| 2026-12-13 | CDT-823 spec-alignment amendment (Step 10b; spec text and one code comment only, no product-behavior change): the shipped turn-end decoder has two arms and CDT-812 AC1c named one. `### CDT-812` AC1c now names both arms and the stream each rides — arm (c1): the recorder stream's `sessionUpdate: "turn_completed"` on the `_x.ai/session/update` extension channel (the AC4 fixtures' source); arm (c2): the ACP transport's turn-end frame, a JSON-RPC response on the child's stdout with no `method`, a non-null `id`, and a non-empty `result.stopReason` — the answer to the client's `session/prompt` request, which ACP v1 requires to carry `stopReason` — and states the AC's meaning unchanged: the session's turn has ended once, the reading sticky. `### CDT-812` AC4's provenance now covers the four live sessions: the CDT-819 session `01a26d98-33e1-7761-b0a9-0eb6fc235a80` joins CDT-717-r2, CDT-741, and CDT-810 (`TestRecordedTurnEndFramesSpanTheThreeLiveSessions` → `TestRecordedTurnEndFramesSpanTheFourLiveSessions`). `### CDT-823` AC3 records the shipped surface for this patch: the missing-signal reading `shipped_leg_stop` rides the agent Status verb and the node-agent CLI's `status` verb, and the chief board surface (`hostadapter.Adapter.Observe` → `GET /v1/checks` → the board) is deferred, not dropped. In `control-plane/hostadapter/launch.go` the `acpTurnEndFrame` citation is corrected from "CDT-823 AC1c" (CDT-823 AC1 has no lettered sub-items) to CDT-812 AC1c arm (c2). |
| 2026-12-13 | CDT-823 scoped (light): the CDT-812 shipped close leg did not fire on CDT-819, the first run chiefd 0.9.22 launched, and every guard the leg reads stood on the record — the supervisor heartbeated to the operator stop with the merge card (08:23:34Z), the master fold that names the ticket (landed 07:51:58Z, the git read replayed live), and five recorded `turn_completed` frames (the turn-end reading sticky since 05:27:59Z) all standing. The scope-time audit found the CDT-812 AC4 proofs ride the suite's `tailCapture` mirror, not the production `hostadapter.Capture`, and no suite test drives the leg through the halt → park → resume → steer → ship-card → turn-end shape, so the failing combination has no regression net; and the live `.claude/runs/run.db` was created by an older schema whose `events` CHECK refuses `run_progress` (0 `run_progress` rows in 54,230 events since 2026-11-19), so every `Machine.Progress` write on this install fails and `journalProgress` swallows it — a verified constraint any new close-leg signal must not repeat. New `### CDT-823` AC1–AC4; AC4 is the `[process]` release AC (patch; `control-plane/VERSION` moves, the plugin version triple rides). Root cause is not yet named: the reproduction test (AC2) owns that — the suspect set (capture seam after park/resume, the card boundary after resume, the master read on timeout) stays open, unverified. |
| 2026-12-12 | CDT-814 shipped: the park e2e's correction reaches `running`. The scope-time diagnosis stands unchanged — the evidence named exactly the mechanism it predicted. **AC1** — the trigger is reproduced on the pre-fix tree two ways. (a) The flake: 10 runs of `TestABoardRunParksOnAGenuineHaltCardAndTheCorrectionAnswersIt` at `-race` on the pristine `HEAD` tree → **4 FAIL / 6 PASS**, every failure the CI signature `e2e_test.go:847: state never reached running, last state "halted:workflow_halt"`, the state parked for the whole 10 s deadline. (b) The deterministic pin: new `TestSuperviseTheConsumedHaltCardNeverReHaltsTheResumedAttempt` parks a real supervision loop on a halt card, resumes it through the machine (the corrections verb's one call), then re-stamps the consumed card to the resume row's own `AttemptTS` — the card, the park, and the resume in one journal second, by the fixture and not by clock luck. Pre-fix it fails 3/3 with `state = halted:workflow_halt` and `run_halted rows = 2` (the consumed card re-halted the resumed attempt); post-fix it passes. **AC2** — the fix is the halt leg's read, in `control-plane/agent/agent.go`: the read's identity is the card's position in the append-only ledger (`ledgerCard` = file + line, SPEC-033 M13), because the RFC3339-second stamp cannot order the consumed card, the park row, and the resume row. The supervision loop carries the card its park consumed (`parkConsumed`, `workflowEnd`'s new parameter, noted in `supervise` beside `progressTS`) and the running-state read skips that card and every earlier card of that ledger, so the consumed card is the prior attempt's verdict by construction. `terminalHaltCard` returns the terminal card's position; the parked run's clear read passes no memory, so CDT-751 AC4's standing halt keeps its park and CDT-719 AC1's `card.Before(boundary)` guard is unchanged on both sides. A card the resumed attempt appends after the consumed one — same stamp, next position — still parks (pinned in the same test and by the e2e's second card). Unit pins: that test plus `TestTerminalHaltCardSkipsTheCardAParkConsumed` on the read's identity rule. **AC3** — 50-run proof (G-02 `golang:1.27-bookworm@sha256:4fa7c968…`, the digest the CI control-plane job pins): the e2e at `-race -count=50` in one invocation, with `go test ./... -count=1 -race` running concurrently as the second suite (the CDT-810 load shape). The first two cycles ran before the AC4 sweep and scored 50 PASS and 49 PASS / 1 FAIL — the failure is not the boundary race (`e2e_test.go:819: the routed run never recorded its runner handover`, 0.12 s) and it became sweep finding 2 below. The two cycles after the sweep: **50 PASS / 0 FAIL** each — **100 PASS / 0 FAIL**, zero failures — and both concurrent load suites green (13 packages `ok`, 0 FAIL each). `bash control-plane/test.sh -race` green: 13 packages `ok`, exit 0. **AC4 sweep** — every fixed wait on a state change in `control-plane/chief/e2e_test.go`, inventoried: nine deadline poll loops (the 25 ms `waitForBoardState` and its inline kin, `waitForFrames`, `pastCardSecond`) already ride a poll tick and are unchanged, and two bare reads are cured. (1) `time.Sleep(400 * time.Millisecond)` before the CDT-751 AC6 never-parks assertion → the suite's new `parkWindow`, ten 100 ms supervisor poll ticks — the cadence the card leg reads on (the CDT-808 AC1 pattern). (2) the `runReady` handover check that followed `waitForBoardState(running)` in both CDT-731 route legs — the check-then-act the load proof caught: the board reads `running` off the journal rows while the runner handover record lands with the spawn, so a loaded runner shows the state before the record. Both legs now poll the pair as one condition through the new `waitForRunningHandover`, the shape this file's own route proofs at its head already use. No timeout, deadline, or wait bound is raised anywhere; `c.StartWait` and the 10 s poll deadlines stand unchanged. **Foreign flake named, not fixed (AC5's rule)** — one concurrent load cycle took `control-plane/journal` `TestReplayProjectsEveryKind`: `replay_test.go:203: attempt boundary = "…:30Z", want the run_started ts "…:29Z"`. Pre-existing and untouched by this change: the assertion pins CDT-719 AC1's boundary to the `run_started` row, while CDT-731 AC3/CDT-751 AC2 move the boundary to the `run_resumed` row's ts, so the seed's rows must share one wall-clock second for it to hold — the same second-truncation family, out of this AC's scope (confined to `chief/e2e_test.go`), for the driver to rule on. **AC5** — patch release: `control-plane/VERSION` 0.9.20 → 0.9.21 (the SPEC-010 Step 4.14 gate); the plugin version triple rides the same patch at `/release`. The card schema, the ledger's write side, and the journal are untouched. |
| 2026-12-12 | CDT-807 scoped (light): six CDT-760 spec-alignment drift notes dispositioned per the operator's rulings — two fixes at the Grok ACP resume seam (a refused `session/load` gets its own request id and a halt detail that names `session/load`; `session/load` replay text marked `isReplay` by the host never seeds `SessionTail`, the banner tail stays this stint's own), the `matrix.go` probe-dir citation corrected to `/tmp/cdt760-probe-MEtb`, `TestResumeRouteFollowsTheMatrixLoadVerdict` refactored onto a parameterized verdict so no test mutates the package-level `acpResumeLoad` map, and two recorded notes with no code change (Grok `Continue`/`Fork` refusals are caller-visible and name the ACP transport; the AC1 fallback's premise-gated first prompt leaves a closed-premise mid-work takeover with no first prompt — latent while the load verdict is confirmed). Both CDT-760 amendments ride its AC1 text. The two wire-shape deltas name their evidence: the distinct request id rides the probe's client-id echo (initialize id 0, load id 1), and the replay suppression rides the P-GK-ACP-4 recorded `params._meta.isReplay: true` marker — the `agent_message_chunk` replay kind is unprobed live and the test composes the recorded envelope with the recorded live chunk kind. `### CDT-807` AC1–AC6; AC6 is the `[process]` release AC (patch, `control-plane/VERSION` → `0.9.18`). |
| 2026-12-12 | CDT-812 AC3 rework (driver ruling on the render review): the shipped reading stops reading the backlog store. The signal is AC1's own — a ship-choice card with decision `proceed`/`merge` in the ticket's ledger and a commit naming the ticket on `master` (`control-plane/chief/ship.go`, folded by `shippedNow`) — so a ticket routed through the chiefd API with no backlog item (CDT-815, CDT-811) serves Shipped instead of a red Stopped. `storeItemClosed` and `closedStoreStatuses` leave `chief/board.go` and `storeStatus` leaves `chief/chief.go`; SPEC-045 ### CDT-809 AC2's store Status line no longer feeds the shipped reading. The staged conformance lane records `provenance.shipped_tickets` in place of `provenance.store_status`. |
| 2026-12-12 | CDT-808 AC6 gap closed: the sweep's detection pattern was the scope, and it was too narrow. The shipped sweep matched `printf .* \| *grep -q` — a literal `-q` directly after `grep`, with a `printf` producer. The defect is the consumer's early exit, which no flag spelling changes, so the same EPIPE flake lived on in `-Fq`, `-Fxq`, `-Eq`, `-Eiq`, `-F -q`, `-E -q`, and `--quiet`, and behind every non-`printf` producer (`git`, `jq`, `sed`, `awk`, `ls`, `env`, `cut`, `echo`, `find`, `tr`, `head`, and the suites' own helpers `flat`, `section`, `md_section`, `audit_section`, `notices`, `grep`). The Tech Lead flagged the first class at `skills/release/test-bump-class.sh:814`/`:826` (`! printf '%s\n' "$OUT" \| grep -Fq …` — `$OUT` is grepped by `-Fq`, so the matched assertion flipped under load). The re-scan uses a quote- and `$( )`-depth-aware scanner: a `\|` inside a quoted string, inside `$( … )`, a `||`, or a `2>&1` is not a pipeline boundary. It enumerated **103 instances across 31 `skills/*/test-*.sh` files** — 85 by the mechanical capture-then-grep rewrite and 18 by hand — and reports **0** sites afterwards, with the pre-fix files as the positive control that the detector fires. Hand classes: a producer after a `\|\|` boundary (`release/test-bump-class.sh:814`, `:826`, `autopilot/test-contract-prose.sh:332`); a producer carrying a redirection, kept whole inside the substitution (`advisor/test-class-verify.sh:496`, `:504`, `council/test-verify-prompts.sh:283`, `council/test-verify-span-coverage.sh:457`, `init-orchestration/test-hook-templates-exec.sh:716`); a quoted literal containing angle brackets (`autopilot/test-end-state-safety.sh:871`); multi-line pipelines (`council/test-workflow-static.sh:881`, `release/test-ship-history.sh:324` — a three-stage producer nested in `$( )`, where the substitution reader drains it, so the early exit cannot kill it — and `validate-memory/test-reconcile.sh:152`, a multi-line python producer captured into `PG_PROBE`); a `bash -c` inner shell, cured for uniformity (`council/test-tier-engine.sh:304`); an awk-program and a function-body producer (`council/test-tier-grade.sh:525`, `epic/test-seal-safety.sh:493`); a command-substitution context (`intercom/test-poller.sh:1214`); and the one inverted consumer — `init-orchestration/test-disclose-force.sh:156` `grep -qv` reads "no line matched" from zero piped lines, where a here-string always feeds one empty line that satisfies `-v`, so the capture carries an explicit `[ -n "$HDR_EXIT1" ]` guard. Static proof: 0 residual sites across all 105 `skills/*/test-*.sh` files, `bash -n` clean on all 31 touched files, every touched file keeps its final newline (`council/test-waves.sh` gained the missing EOF newline), and the q-flag `grep` count per file is unchanged — no assertion added, dropped, or duplicated. Suites, strictly serial: all 31 touched `skills/*/test-*.sh` files — 30 pass, 1 skips at rc=77 (`init-orchestration/test-hook-templates-exec.sh`, `SKIP: … missing command: shellcheck`, the environment skip recorded at ship time); the 8 touched dirs that own a `skills/<dir>/test.sh` runner pass it serially — advisor, autopilot, control-plane, council, epic, intercom, release, release-train. The per-file loop closes suite stdin (`< /dev/null`): a suite's `git` call otherwise eats the loop's file list, so the first pass stopped after 21 files and every skipped file was re-run alone and passed.Version files untouched. |
| 2026-12-12 | CDT-808 AC5–AC7 shipped: flakes 2 and 3 die at their mechanism. **AC5** — flake 2's mechanism is reproduced on this branch: under `set -o pipefail`, `printf "%s\n" "my file.txt" $tail200000 \| grep -Fxq "my file.txt"` exits **141** with the pattern present (the consumer exits at its first match, the producer's tail write dies of EPIPE, and the pipeline status makes a matched assertion read as missing); the cure `out=$(printf …); grep -Fxq … <<<"$out"` exits **0**. Applied to every early-exit pipe in `skills/review-and-commit/test-scope.sh`, the confirmed line 63 (`spaced path missing`) and line 37 (`git diff --cached --name-only \| grep -qx unstaged.txt`, same early exit, an external producer captured with `out=$(git …)`). No timeout raised, no `set -o pipefail` dropped. Suite: `PASS=17 FAIL=0`. **AC6** — the sweep is exact: 361 instances across 59 `skills/*/test-*.sh` suites (the scope-time count, re-counted on this tree), all rewritten to capture-then-grep in one pass with each check's pattern and `-q`/`-qx`/`-Fxq` flags preserved; the full touched-file list (59 paths, grouped by skill, per-file instance counts) is in this fix's commit message. Evidence: 58 suites pass, 1 skips at rc=77 (`skills/init-orchestration/test-hook-templates-exec.sh` — `SKIP: missing command: shellcheck`, an environment skip); the 10 touched dirs that own a `skills/<dir>/test.sh` runner pass it serially (advisor, autopilot, control-plane, council, craft-loop, epic, intercom, release, retro-gate, skill-lint); `bash -n` is clean on all 59 and none lost its final newline; `grep -lE "printf .* \| *grep -q" skills/*/test-*.sh` now matches 0 files; the 406 instances in `skills/*/test.sh` runners and `skills/worktree-lib-test.sh` are untouched (out of the operator's scope). `grep -q` counts are preserved 1:1 in 58 of 59 files; `skills/review-and-commit/test-fences.sh` gains one because the single `! printf "$1" "$2" \| grep -q X` over two files became the equivalent `! grep -q X <<<"$1" && ! grep -q X <<<"$2"`. **AC7** — flake 3's trigger is named by injected seam, not by hypothesis: two journal reads sit between the SSE headers and the first frame. The first is `replayStream`'s `EventsAfter` (the code-order hypothesis, confirmed). The second is the fan seed's `EventsAfter` in `startFanLocked`, whose error was swallowed — the hub cursor stayed 0, so the replay bound by that snapshot emitted nothing for a journal that held rows, and with the base context cancelled (M8 shutdown) the handler returned a 200 whose first byte was the EOF. Evidence: `TestStreamPreFrameJournalFailureRefusesBeforeAnyStreamByte` (new) fails on the pre-fix tree with `the unseeded hub opened a stream: status 200, 0 frames, row 1 unsent` and `the failed replay read opened a stream: status 200, 0 frames — headers before the first fallible read leave the client an EOF`. The wall-clock flake itself did not recur at `-count=200 -race` (200 PASS, 0 FAIL) — the CDT-810 log that recorded it is gone — so the seam test is the named-path proof and the fix is applied to both reads. Fix: both reads move before `WriteHeader`, `register()`/`startFanLocked()` return the seed read's error, and `statusOf` maps the new `ErrStreamJournal` to 503 before any stream byte — the SPEC-047 M6 cap discipline extended to the read, transient by nature so the client's reconnect is the recovery. The test side names the cause: `openStream` reports a non-200 refusal with the server's body, `next` reports the end error with the frame count, and a refusal is asserted as the JSON envelope with no `data:` byte. **AC2 evidence** (G-02 `golang:1.27-bookworm@sha256:4fa7c968…`, suites strictly serial, never two `go test` runs at once): `bash control-plane/test.sh -race` exit 0, every package `ok`; the three never-parks tests `-count=50 -race` → `ok control-plane/agent 220.5 s`, 0 failures (150 executions); `TestChiefShutdownClosesEveryStreamAndReleasesTheRegistry -count=50 -race` → 50 PASS / 0 FAIL; the whole `-run TestStream` family `-count=50 -race` → 1050 PASS / 0 FAIL; `skills/review-and-commit/test-scope.sh` ran 450 times (nine 50-run cycles) while `bash control-plane/test.sh` ran concurrently → 0 failures on both sides. `control-plane/test.sh` now forwards its arguments to `go test`, so `-race`/`-count=N` reach the lane. The four Live container tests skip in the G-02 lane (no Docker socket), so this run took no container name and collided with nothing. No version file moves: `control-plane/VERSION`, `.claude-plugin/plugin.json`, `CHANGELOG.md`, and the root `package.json` are untouched (AC4 ships the patch). |
| 2026-12-12 | CDT-808 scope expanded by the operator mid-run: one flake becomes three, all fixed at root cause with no raised timeout. Flake 2 is the SIGPIPE race in `skills/review-and-commit/test-scope.sh` — CI run 48899539462 attempt 1 (2026-12-11T23:55:34Z, v2.9.22) failed `PASS=16 FAIL=1` on `FAIL: spaced path missing: gone.txt` one line below `test-scope.sh: line 63: printf: write error: Broken pipe`: under `set -o pipefail`, `grep -Fxq` exits at its first match and the `printf` builtin's tail write dies of EPIPE, so the matched assertion reports missing — the consumer's early exit, not the data, is the defect. Flake 3 is the EOF failure of `TestChiefShutdownClosesEveryStreamAndReleasesTheRegistry` (`control-plane/chief/stream_test.go:665`) recorded in a CDT-810 ship-gate M14 verify run under a concurrent second suite instance — `apiStream` writes headers before any frame and its only pre-frame code-order exit is a `replayStream` read-error return, but the council's verify log is gone, so the trigger must be named by evidence before the fix. The sweep directive: every `printf … | grep -q` instance in every `skills/*/test-*.sh` suite — 361 instances across 59 suites, enumerated at scope time — takes the same capture-then-grep cure in one pass. Proof rules tighten: the Go flakes run `-count=50 -race` (the shipped flake-1 AC2 evidence ran without `-race` and is re-proven), and `test-scope.sh` runs 50× while `bash control-plane/test.sh` runs concurrently, zero failures. Ship notes: patch release (v2.9.24), the version triple is `CHANGELOG.md` + `.claude-plugin/plugin.json` + the root `package.json` (all 2.9.23; `control-plane` carries no `package.json` and `control-plane/VERSION` stays untouched per AC4), the release commit's `git show --stat` carries no `*.db`/`.claude/runs/`/`.png`, and CI is green before the ship closes; the CDT-810 live-container busyness is not a halt reason. `### CDT-808` now carries AC1–AC7; proofs in `control-plane/agent/agent_test.go`, `control-plane/chief/stream_test.go`, and the swept `skills/*/test-*.sh` suites. |
| 2026-12-11 | CDT-808 shipped: the never-parks proof stops racing CI's load. Test-side only, in `control-plane/agent/agent_test.go`. `assertNeverParks` re-clocks its park window onto the poll tick: `parkWindow` is ten `pollInterval` ticks (1 s — the interval the two-heartbeat clock stood for) and a wall-clock span, not a heartbeat row count, so a stalled heartbeat leg can no longer time the proof out before its verdict is evaluated; the loop's liveness is proved by the supervision goroutine still being open across the window, and the `running`-state, zero halt/resume/completion/failure row, and ledger-untouched assertions stand as before. The three `assertNeverParks` users (the CDT-751 AC1/AC3/AC7 proofs) start through `startNeverParksRun`, which pins the CDT-656 wide `DEVTEAM_STALL_LIMIT` (270) before the loop starts so the watchdog cannot fire inside the window; `waitsFor`'s 15 s deadline is unchanged (named as `waitsForDeadline`) and is not the fix; `waitsForRun` reports the run's state and its halt, resume, completion, and heartbeat row counts on a timeout, so a future failure names its exit path. AC2 evidence: `bash control-plane/test.sh` green in the G-02 image `golang:1.27-bookworm@sha256:4fa7c968…` (agent 53.6 s, all packages `ok`, exit 0) and the three never-parks tests at `-count=50` in the same image — 250 PASS lines, 0 FAIL, `ok … control-plane/agent 216.6 s`. AC3: the `agent: tripwire release for sess-721-hook-fails: exit status 1` stderr line is the expected output of `TestTripwireReleaseFailureLeavesTheHaltUnchanged`'s deliberately failing fake hook, interleaved by `go test`, not a cause. The supervision loop, `terminalHaltCard`, and the CDT-719/751 guards are untouched; `control-plane/VERSION` and the plugin version pair are untouched (AC4 ships the patch). |
| 2026-12-11 | CDT-808 scoped: the never-parks proof stops racing CI's load. CI run 48731109422 attempt 1 (2026-12-11T06:49:45Z, the v2.9.19 release commit `c68e51fc`) failed `TestSuperviseChildLedgerHaltAnsweredByTheEpicAtOneStampNeverParksTheRun` at 15.04 s on `agent_test.go:3269: timed out waiting for 2 heartbeats past the mark` — the run reached `running` but the supervision loop's heartbeat rows stopped advancing, so the never-parks verdict was never evaluated; attempt 2 on the same SHA passed with no code change. The race is the proof's clock, not the park mechanic: `assertNeverParks` rides the heartbeat leg of the shared serial supervision loop — a 500 ms beat against the fixture's 1 s `DEVTEAM_STALL_LIMIT`, one missed beat of margin to the designed watchdog halt — while the loop's own 100 ms poll leg (a `run_progress` commit per tick at `synchronous=FULL`) shares it, and the CI job runs every control-plane package concurrently in one container on a loaded runner (the CDT-810 and CDT-656 load shape). The fix is test-side: the CDT-751 AC1/AC3/AC7 proofs re-clock their park window against the poll tick cadence (≥ ten poll ticks, the window the two-heartbeat clock stood for), the family's fixture stall limit widens so the watchdog cannot fire inside the window (the CDT-656 precedent), `waitsFor`'s 15 s deadline is not raised as the fix, and a timeout reports the run's state and row counts so the loop's exit cause is named — the current log cannot say whether the watchdog or another early exit fired, because the CI job runs without `-v`. The stderr line beside the failure is named unrelated: `agent: tripwire release for sess-721-hook-fails: exit status 1` is the expected output of `TestTripwireReleaseFailureLeavesTheHaltUnchanged`'s deliberately failing fake hook, interleaved by `go test`. New `### CDT-808` AC1–AC4 with proofs in `control-plane/agent/agent_test.go`; AC2's `-count=50` run rides the G-02 image `golang:1.27-bookworm@sha256:4fa7c968…` the CI job pins. Confined to `control-plane/agent/agent_test.go`; the supervision loop, `terminalHaltCard`, and the CDT-719/751 guards are untouched, and the plugin version pair and `control-plane/VERSION` are untouched at scope time. |
| 2026-12-10 | CDT-805 scoped: a completion banner completes only its own run. Live incident 2026-12-10T13:58:32Z — CDT-785 and CDT-789 ran in parallel on Grok; CDT-789's banner `Orchestration complete for CDT-789` sat in CDT-785's captured tail too, and the banner leg wrote `run_completed` for both runs in the same second, then shut the CDT-785 session down mid-turn (`turn_ended outcome=cancelled trigger=shutdown`) and released its slot; `completed` is terminal, so the retry refused and the driver re-routed CDT-785-r2. Root cause is the CDT-690 AC1 rule itself: `completionBannerRE` compares only the fixed words and deliberately never compares the named issue id with the run's ticket. The banner leg's tail source was audited at scope time and is already per-run (one `hostadapter.Capture` per `Adapter.Start`; no project-folder or newest-session read — the driver's watcher shape is refused by pin), so the ticket's "shared source" premise is corrected to the ticket-name defect: the banner leg now matches only `Orchestration complete for <the run's own ticket>` (amends CDT-690 AC1's explicit non-comparison sentence); any other banner line in the session's visible text — quoted, echoed, summarised — completes nothing. New `### CDT-805` AC1–AC3 with proofs in `control-plane/agent/agent_test.go` (the two-run regression test plus the banner-name pins beside `TestCompletionBannerNamesOnlyALineThatOpensWithIt`). The lost note after CDT-789's routing (08:22Z) is CDT-777's evidence and stays out of this scope. The plugin version pair and `control-plane/VERSION` are untouched at scope time. |
| 2026-12-06 | CDT-751 scoped: equal-`ts` card order and the park's clear leg — a halt card that a later card in the same second supersedes parks nothing, and an override that lands after the park un-parks the run. The live CDT-715 walker record showed the false park: the halt leg's tick read `CDT-715-C8.jsonl` between the halt write and the driver-override merge write at the same RFC3339 second, and CDT-731 AC2's "a parked run stays parked" carried no re-read, so the transient snapshot latched until the operator stopped the run. The terminal-card read keeps its guards (CDT-719: attempt boundary, closed BC set, corrupt-line skip, fail-closed stamp) and gains two rules: the ledger set's read order is pinned — child ledgers first in lexicographic name order, the ticket's own ledger last, so equal-`ts` ties resolve to the last card read (append order inside a file, the pinned set order across it) and an unparseable stamp still wins — and the parked run's supervision leg re-reads the terminal card on the poll tick: a parked run whose terminal card stops being a halt journals `run_resumed` (reason `workflow_halt`, budget 0 — CDT-731 AC3's closed vocabulary, no retry budget spent) and returns to `running` within one heartbeat interval, the resume row's ts the fresh attempt boundary (CDT-719 AC1). CDT-731 AC2's "a parked run stays parked" is conditional: the stay holds only while the set's terminal card is a halt. The clear rides the 100 ms poll cadence, ahead of any takeover or reconcile action, so the takeover never selects a run the ledger already cleared. New `### CDT-751` AC1–AC8 with proofs in `control-plane/agent/agent_test.go` — unit pins on `terminalHaltCard`'s order plus the parked-run clear and boundary tests. Confined to `control-plane/agent`; the card schema (SPEC-033 M13), the ledger's write side, the plugin version pair, and `control-plane/VERSION` are untouched at scope time. |
| 2026-12-02 | CDT-731 scoped: halt visibility — the halt card halts the run, the run parks for the operator, and the board asks the card's question. The CDT-716 epic walker run (`CDT-716-r3`, live 2026-12-02T03:50:23Z → 17:05:29Z) carried three BC6 halt cards (05:50:46Z, 08:46:09Z, 11:45:49Z) its own-ticket-file reading never saw: the walker's cards landed under the nested child ledgers (`CDT-716-C3.jsonl`, `CDT-716-C4.jsonl`) because the card's file follows the card's `ticket_id`, not the supervising run's ticket. The halt leg's terminal-card read is scoped to the run's ticket ledger plus its nested child ledgers (`<ticket>.jsonl` and `<ticket>-*.jsonl`), newest card at or after the attempt boundary across the set decides (the CDT-719 boundary scoping and fail-closed guards unchanged; the whole-directory scan refused — the CDT-714 card must not halt a run that started seconds earlier). The card-halt leg parks the run `halted:workflow_halt` with the host session alive (amends CDT-690 AC3's stop-and-remove for the card leg; the banner leg keeps its stop), keeps the host slot held (amends CDT-721-C4 AC4's fold order for the workflow leg), tolerates the parked session's heartbeat/stint/progress rows in the fold, exempts the parked run from the reconciler's spent-budget auto-fail, and opens the resume gate to the operator's correction: `POST /v1/runs/{run}/corrections` journals `run_resumed` first, then steers, spending no retry budget (amends CDT-690 AC3's resume-gate refusal; the budget stays 0 and no automatic path resumes the halt). The board words the workflow-halt reading from the card's gate and rationale and reads an approval-wait card as "waiting for your answer"; the CDT-716 live stream carries halt and resume. The stop verb accepts the parked state (amends SPEC-045 M4's valid-from set for `halted:workflow_halt`). New `### CDT-731` AC1–AC7 with proofs across `control-plane/agent`, `control-plane/journal`, `control-plane/reconcile`, `control-plane/chief`, and `control-plane/cmd/chiefd`. The plugin version pair and `control-plane/VERSION` are untouched at scope time. |
| 2026-12-02 | CDT-721-C5 shipped: the chief UI shows the spawn-slot wait on the run. The starved run the C4 admission gate queues on host capacity read as plain running — the journal carries its claim and start rows before the spawn — so starvation was invisible until BC6 halted. `chief.RunStatus` gains `slot_host` (the refused grant's host, set only when `slotState`'s strongest slot state is `waiting` — an admitted run carries no marker) and `slotState` returns the strongest state with that state's slot's host. The board page gains the `waiting` state key: `runStateKey` folds `r.slot === "waiting"` after the stopped and stalled folds (it outranks the journal state; on admission the slot flips to `held` and the fold falls through), one named reading `SPAWN_SLOT_WAITING` — "Waiting · spawn slot on \<host\>", host-absent falls closed — read by the card and detail badges, the inbox kind, and the Queue fact, its own amber `--st-waiting` token (light `#A16207`, dark `#F59E0B`) in both theme blocks with `[data-state="waiting"]`, its own kanban column (between `claimed` and `running`) and inbox rank (between `stopped` and `running`); the needs-you set (`halted`/`stalled`/`failed`) is unchanged — a starved run needs nothing but time. Payload proof on the served document: `TestTheBoardPayloadNamesTheWaitingSpawnSlot` (`control-plane/chief/board_test.go`); headless render proof: `TestTheBoardShowsTheWaitingForASpawnSlotState` (`control-plane/cmd/chiefd/web_test.go`) — pixel contrast, hover/focus, and the DOM fold are not browser-proved. New `### CDT-721-C5` AC1–AC4. Confined to `control-plane/chief/chief.go` and the `cmd/chiefd` web assets; the plugin version pair and `control-plane/VERSION` are untouched (C4 owns 0.8.0). |
| 2026-12-02 | CDT-721-C4 shipped: chief admission gates run starts on the per-host run limit through the C5 queue — premise P4 closed, `queue.Queue.Grant` gains its first production caller. The gate is `agent.Supervise` between the claim and the spawn (the same funnel the takeover re-spawn and the resume ride): `Preflight` refuses a fail-closed caps config before the claim row, then `Grant` admits the run's slot (runner identity = run id, so a takeover re-spawn re-derives its held grant) and a refusal is the C5 `waiting` slot — the run keeps its claim/start rows, spawns nothing, heartbeats its lease on the 100 ms poll cadence, and starts when a slot frees. The third cap `host_run_limit` rides the Model-map layers (local > repo > global, the shared `objectCaps` reader rule — one reader decodes both `model_slots` and `host_run_limit`, so the two maps cannot drift apart — junk fails closed with `ErrConfig`, no fall-through) with shipped defaults 1 for grok and claude-code, unbounded elsewhere (omp included). Release points: before every terminal write (`run_completed`/`run_failed` release the lease, the queue rows are side-effect rows legal from running only, so release precedes them — and every halt write: workflow, handshake, premise, operator-halt) with the C1 fail-open rule; a queued run is stoppable (`halted:operator_halt`, its wait closes granted false / released true); the watchdog halt and the M8 exits recover through the takeover's replay-grant. Named behavior changes: a second Chief-routed run on a capped host queues until the first leaves the running set, and a resumed queued run re-queues at the gate. Named contract scope: the gate binds only when `agent.StartRequest.Host` is non-empty, so the standalone `node-agent start` verb and every host-less start skip it — fail-open on an unnamed host, never fail-closed — and the pre-pidfile stop of a running-status run flips from refusing `ErrNotRunning` to landing `halted:operator_halt` plus the slot release, which AC4's "a queued run is stoppable" requires (steer keeps its refusal; proof `TestStopHaltsBeforeThePidfileAndSteerRefuses`). `Admitter` is the nil-safe seam (`Agent.NewQueue`, the `Tripwire` precedent); the queue rows carry the host and `queue.Slots` shows it for CDT-721-C5. No lifecycle-graph vertex, no new event kind, no new Surface. New `### CDT-721-C4` AC1–AC7 with proofs in `control-plane/queue/queue_test.go` and `control-plane/agent/agent_test.go`. `control-plane/VERSION` `0.7.2` → `0.8.0` (AC7: a capability with an operator-visible default ships as a minor — the line's own precedent 0.3.0, 0.4.0, 0.5.0, 0.6.0, 0.7.0); the plugin version pair is untouched. |
| 2026-12-02 | CDT-721-C1 scoped: a halt releases the stopped session's spawn-tripwire slots. `haltWorkflow` stops the host before its subagents end, so the host's `SubagentStop` hook never fires and the ledger at `~/.grok/hooks/.spawn-count` keeps the dead session's rows until the 6 h TTL — the CDT-714 shape, where four leaked rows starved sibling runs. `agent.stopQuiet` gains the release after the child is gone, which covers every close that stops a process (the workflow, handshake, premise, watchdog, banner, and shutdown legs); the session id rides the CDT-661 capture seam and travels as the hook's own stdin JSON with the `stop` verb. The seam is `Agent.Tripwire` (`nil` = disabled, the host portability case) over `~/.claude/hooks/spawn-tripwire.sh`, overridable through `DEVTEAM_TRIPWIRE_HOOK`; every failure path is silence, so a broken release never denies a spawn and never changes a halt. The ledger stays the host's record — the agent calls the hook and edits no file of its own (docs/adr/0001 § "The narrow-interface boundary"). New `### CDT-721-C1` AC1–AC4 with proofs in `control-plane/agent/agent_test.go`. The plugin version pair and `control-plane/VERSION` are untouched at scope time. |
| 2026-11-29 | CDT-695 scoped: corrections to a host whose steer frame names the session are addressed by the journal. `Chief.Correct` resolves a missing request `session_id` from the run's journaled `agent.session` rows through the existing `takeoverSessionID` fold (newest row wins; outcome payload first, pending intent payload after; the in-memory capture keeps first precedence) on both paths — the run in memory and the run known only from the journal after a chiefd restart — and refuses with the new sentinel `ErrNoSessionForSteer` (HTTP 409 through `statusOf`, the text naming run and host, before any journal write) when no id resolves for a host keyed off the new `SteerFrameNeedsSession` predicate on the host spec table (Grok true; Claude Code and omp false, unchanged). Explicit request overrides stay verbatim. One behavior change is named: the pre-capture window (host has printed no session id yet) now refuses with a typed 409 instead of delivering an unaddressable empty-session frame. New `### CDT-695` AC1–AC8 (AC8 [process]: live Grok proof, not CI); proofs in `control-plane/chief/steer_test.go`. The plugin version pair and `control-plane/VERSION` are untouched at scope time. |
| 2026-11-28 | CDT-690 shipped: a Chief run closes when its workflow ends. A steerable host never exits after its turn — Grok idles in ACP stdio, omp in RPC — so a run that finished stayed `running`, and the only close for a live child was the operator's stop: `halted:operator_halt` on a successful run (the CDT-600 dogfood shape — the session printed `Orchestration complete for CDT-600` and released v2.5.2). The supervision poll tick gains the workflow's own end signals beside the CDT-671 progress reading: the plugin's banner line in the session's captured text tail completes the run with `result.signal: "banner"` and the matched line, and the ticket ledger's terminal decision-card (`decision: "halt"` with `blocking_condition` BC1..BC8) halts it. `hostadapter.Capture` decodes the session's visible text per host (the ACP `agent_message_chunk`, the omp `text_delta`, the stream-json assistant message, the raw line for a host with no framing), joins the streamed chunks, and keeps the newest 128 completed lines; the agent asks for that tail through the new `BannerSource` seam and parses no host output itself. `workflow_halt` joins the closed halt set (retry budget 0, takeover-refused, new vertex and edge in `docs/internal/control-plane/lifecycle-graph.json`). Each leg journals its row before it stops the host process and removes the run files, and neither reads a timer, a threshold, or a stall limit — the CDT-671 no-progress flag stays the only quiet-session signal. The ledger is the plugin's record: the control plane reads it and writes none (docs/adr/0001 § "The narrow-interface boundary"). New `### CDT-690` AC1–AC5 with proofs on both transports; the Overview's new closed-set rule replaces the CDT-660 line "No lifecycle-graph vertex changes", which named that fold's scope. `control-plane/VERSION` `0.5.1` → `0.5.2`; the plugin version pair is untouched. |
| 2026-11-28 | CDT-675 shipped: `agent.runnerExit` fences a named halt. A child that exits after the stop verb's halt row is a late consequence of that stop, not an independent failure signal: with the replayed state at `journal.StatusHalted` the guard removes the run files and journals nothing, so `run_failed` (legal from a spent halt) can no longer flip a just-stopped run to failed. The fence covers every named halt — each halt path already stops its child — and it protects the stalled-halt auto-resume (`resumesHalt`) from a racing exit. New `### CDT-675` AC1–AC4; proof `TestRunnerExitAfterOperatorHaltLeavesTheHalt` (deterministic, no sleeps). The plugin version pair is untouched. |
| 2026-11-28 | CDT-671 shipped: the run carries a progress signal and a silent premise gets a name. `halted:premise_undelivered` (retry budget 1, takeover-refused, new vertex and edge in `docs/internal/control-plane/lifecycle-graph.json`) lands through `agent.haltPremise` when the bounded session wait closes the `agent.premise` pair undelivered: the closed pair stays the record, the ride-on ends, a start with no premise journals no pair and halts under no premise AC, and a start that names no first-turn renderer keeps riding on (AC1). The last session output time is a reading of its own — the new `run_progress` kind (closed set: `schema.sql` + `AllKinds`) carries the `hostadapter.Capture` stamp off the same seam the session id rides, `State.last_progress_ts` with `SinceProgress` replays it, and the supervision loop journals it on the poll tick when it advances, never as a heartbeat (AC2). `progress_limit_s` rides the `run_started` payload — `DEVTEAM_NO_PROGRESS_LIMIT` over a 10-minute default, above every stall limit in the map — and `Check.NoProgress` flags a running run whose quiet-since-progress passes its own bound on `/v1/checks` and the board, halting nothing and spending no retry budget, so the heartbeat stall limit stays the only halt trigger for a silent session (AC3). AC4's proofs: `TestSuperviseSilentSessionHaltsPremiseUndelivered` + `TestPremiseUndeliveredHaltPagesThroughTheHaltScan`, and `TestChecksFlagsNoProgressWhileTheHeartbeatStaysFresh`. The plugin version pair is untouched. |
| 2026-11-28 | CDT-671 scoped: a run whose session never starts work looks healthy forever. New `### CDT-671` AC1–AC4 — `halted:premise_undelivered` ends M17's ride-on when the bounded session wait expires with no delivered premise (the CDT-600 dogfood shape), a last-session-output progress signal rides the capture seam separate from the heartbeat onto `/v1/checks` and the web board, and the no-progress bound is a journaled knob on the `run_started` payload that flags `NO_PROGRESS` without halting. The takeover selection set stays closed; the plugin version pair is untouched. |
| 2026-11-27 | CDT-679: Grok runs start. The Grok host spec carries the ACP client handshake as data — `grokHandshakeFrames(cwd)`: `initialize` (client capabilities `terminal: false`, P-GK-CTR-3c), `notifications/initialized`, `session/new` with the run's cwd — and `hostadapter.Adapter.Start`/`Resume` hand it to the agent as `StartRequest.Handshake`, the CDT-665 M16 shape: the agent writes frames, never encodes them. The node agent performs the handshake before its poll loop, journal-first as an `agent.handshake` intent/outcome pair keyed `agent:handshake:<run>#<attempt>` under the live lease token, writing the frames with the runner's `Steer` seam; the cwd it journals is the directory the child inherits at spawn. The capture keeps the CDT-661 path and gains one reading: a `session/new` response that carries a JSON-RPC error is reported beside the id (`HandshakeSource.HandshakeError`). A handshake that cannot complete stops the child and halts the run in a new named halt, `handshake_failed` (retry budget 1, takeover-refused), for the three causes AC3 names — the JSON-RPC error, a child that dies before the id lands, and the bounded wait that expires empty — so an ACP child never idles as `running`; this narrows CDT-665 AC6's ride-on rule for the handshake transport. Claude Code, omp, and mini-swe name no handshake and their starts are unchanged. New M18, `### CDT-679` AC1–AC6, the `handshake_failed` vertex and edge in `docs/internal/control-plane/lifecycle-graph.json`. `control-plane/VERSION` `0.3.0` → `0.3.1` (a defect fix — a Grok run never reached work; no new capability); the plugin version pair is untouched. |
| 2026-11-25 | CDT-665: the run's work premise reaches the spawned session's first turn. The chief carries the route's premise text onto the start (`hostadapter.StartRequest.Premise` → `agent.StartRequest.Premise`), the node agent delivers it journal-first as an `agent.premise` intent/outcome pair keyed `agent:premise:<run>#<attempt>` (one closed pair per run, keyed by the attempt that opened the session, under the live lease token), and the host adapter's per-host spec owns the first-turn frame: the Claude Code stream-json user message, the Grok ACP `session/prompt` (waiting on the captured session id, probe P-GK-ACP-1, because the frame names the session), and the omp RPC `{"type":"steer","message":…}` command; mini-swe's matrix cell (c) refuses a start that carries a premise. The takeover re-delivery rule is `deliverSteers` generalized — a CLOSED pair writes no second turn and journals no new row, a PENDING intent is performed once from the text the row carries — and M3's one spawn path is untouched. The bounded session-id poll closes an unrenderable premise with `delivered: false` and the named cause: never a halt, never a hang. New M16/M17, `### CDT-665` AC1–AC7, and `docs/internal/control-plane/native-runner.md` § "CDT-644" D4 names the premise frame in the runner contract. `control-plane/VERSION` `0.2.2` → `0.3.0` (a new capability that completes the CDT-626 route contract: a chief-routed run reaches `completed` without a human); the plugin version pair is untouched. TL review landed in the same change: the first-turn renderer attaches from the host's SPEC on every `Adapter.Start` and `Adapter.Resume` of that host — never on the request's premise text — so a re-adoption that carries no text performs the pending row (AC4, proved unmasked by `TestTakeoverRedeliversThePendingPremiseRowFromTheJournal`: empty premise, no caller-supplied frame), a premise-less spawn on mini-swe attaches nothing and is not refused, the outcome of a re-delivery names the attempt its intent opened, AC2 reads per-run (M16's rule is run-wide), and M16 names the pre-intent window it does not claim. |
| 2026-11-24 | CDT-664 (CDT-660 TL-review follow-ups): the chief's run record survives a refused start — two starts for one run id share one `runRecord`, so registration keeps a confirmed start's `Cap`, an errored start deletes only an unconfirmed record, and a confirmed start re-creates the record a refused sibling removed (M3's bookkeeping); the halt scan re-reads the takeover's answer before it pages, closing the intent row with the outcome `suppressed: the takeover answered the halt` (M9/AC9). Prose letters: M8/AC15 state the shutdown truth (chiefd never releases the lease — the release is the reconciler's `Machine.Repair` path, which the no-run-event rule forbids on shutdown), M3 names the `Cap` field and the `chief.hostFromJournal` split (first matching intent, one `ErrNotSteerable`), M1 records the no-lease-row selection, M6 the unreadable-lease continue, S1 the unconfirmed bucket and the per-process log-line dedup, and the loose `adopts` verb becomes "takes over". `control-plane/VERSION` `0.2.1` → `0.2.2`. |
| 2026-11-24 | CDT-661: the host session id is journaled and adoption resumes it — the node agent journals the id its runner's capture holds as an `agent.session` `side_effect` intent/outcome pair under the live lease token (AC1), the Grok ACP transport joins the captured hosts by reading `result.sessionId` off the `session/new` response frame pinned to a recorded probe transcript (AC2, AC7), the takeover resumes the journaled session through `hostadapter.Adapter.Resume` with `hostadapter.ResumeRoute` gating CDT-660's fresh re-spawn fallback (AC3/AC4), `effectEvidence` treats a pending `agent.session` intent as self-evidencing so the two-append crash window never halts the run `halted:reconcile_failed` (a state the takeover refuses), and the restart kill test proves the same host session survives the crash (AC5). `control-plane/VERSION` `0.2.0` → `0.2.1` (AC6). `### CDT-661` AC1–AC7. |
| 2026-11-21 | CDT-656: clock- and environment-independent control-plane tests — `TestSuperviseSteerThenOperatorStop` pins a wide `DEVTEAM_STALL_LIMIT` (270) so a loaded CI runner can no longer race the 1 s default limit into `ErrSteerLost` between `waitRunner` and the steer; the chief model-map seam subtest execs the real `resolve-model.sh` against a layer-free fixture checkout (its own git root + pinned `HOME`/cwd) instead of the live worktree, whose shared store may carry a DRI's local Model map layer; new `control-plane/test.sh` runs `go test ./... -count=1` and restores the ship-gate Verify binding the spec-lint pass dropped. `### CDT-656` ACs A–C. |
| 2026-11-20 | Spec-lint pass (CDT-660): added the `## Validation` record — the landed proofs per AC, incl. the AC13 restart kill test inside the control-plane CI job and the digest-pinned G-02 image run. Every AC bullet now carries the M14(g) bullet form `- **ACn.** …`; the 14 `Verify:` lines that named Go `_test.go` files are dropped, because M14(g) admits a suite script basename (`test.sh`, `test-*.sh`, `*-test.sh`) only and no suite script covers the Go lane — the proofs are named in `## Validation` instead (a `control-plane/test.sh` suite is the follow-up that restores the ship-gate Verify binding). AC13 is a `[process]` AC, so it holds no Verify line by rule. Registered in `specs/TDD.md`. No MUST, Test, or AC requirement text changed. |
| 2026-11-20 | SPEC-044 created (CDT-660): chiefd startup takeover of in-flight runs — the chiefd half of the CDT-626 reboot contract. Premises P1–P4 accepted per the DRI rulings of 2026-11-20; AC1–AC14 from the PM's revised scope review, plus AC15 (shutdown contract) and AC16 (version) from the rulings. |
