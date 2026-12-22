# SPEC-060: Control-Plane Test Hermeticity — Bindable Sockets Under a Long TMPDIR and a Causal Shipped-Leg Tick Proof

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-20

**Covers**: every unix-socket test fixture under `control-plane/**` (`control-plane/agent/suspend_test.go`, `control-plane/agent/shim_test.go`, `control-plane/agent/agent_test.go` `TestSuperviseShippedLegWaitsForThePushAndTheCurrentTurnEnd`, `control-plane/shim/cdt874_test.go`, `control-plane/shim/shim_test.go`, `control-plane/chief/*_test.go`, `control-plane/cmd/chiefd/*_test.go`), a shared short-socket-root test helper, and `control-plane/test.sh` (the one Verify command for this spec)

---

## Overview

`bash control-plane/test.sh` went red on master `884d650e` (CDT-855-r2 ship gate, 2026-12-18) and halted two more ship gates (CDT-854-r2 S84, CDT-883 S97) only under the council's `TMPDIR`, passing when re-run in isolation. Two independent root causes, both in tests, neither in product code:

- **Long-`TMPDIR` socket path.** Test fixtures build unix sockets under `t.TempDir()` / `os.MkdirTemp("", …)`, which resolve under `$TMPDIR`. The council's verify recipe sets `TMPDIR` to a `mktemp -d "$CACHE_DIR/verify.XXXXXX"` directory (`skills/council/prompts/investigator.md` line 105) — 43 bytes on this box (`/tmp/council-cache-ABCDEFGH/verify.ABCDEFGH`). Go's per-test directory appends `/<TestName><rand>/NNN`, so paths reach 110–113 bytes and pass the 108-byte `sockaddr_un` limit; `net.Listen("unix", path)` fails `bind: invalid argument`, the `Serve` error is discarded, and the test's readiness loop dials until its deadline and fails. Failing names: `TestSuspendBlockersReadsTheRunnersBoundary`, `TestSuspendBlockersIsVacuousWithoutAReading`, `TestCdt874ShimIdleStatusTriStateAndWriteClear`, `TestCdt874ShimIdleSurvivesDetachGapAndReattach`.
- **Decoupled shipped-leg tick measurement.** `TestSuperviseShippedLegWaitsForThePushAndTheCurrentTurnEnd` counted poll ticks by wall-clock stamps against `turnedAt := time.Now()` taken after `writeCaptureFrames`. Under load the test goroutine is preempted between the write and `turnedAt`, the closing tick's `PollTick` stamp lands before `turnedAt`, and the test reads 0 ticks (`the shipped close consumed 0 poll tick(s) after the ended turn stood`, `agent_test.go:6871` in the 2026-12-18 report). The tick-count/channel form now on the branch still counts a poll tick that straddles the frame write (evaluated before the write, seam call after the base read), yielding 2 ticks under preemption. The measurement is not causally bound to the frame write.

Reproduced 2026-12-20 on this box (go1.27.5): a 43-byte `TMPDIR` fails the four named tests (`bind: invalid argument`; suspend paths 110 bytes, shim idle paths 113 bytes); the shipped-leg test passes 10/10 isolated and its failing pin is the preemption race.

CDT-891 (2026-12-21) reopens the same four tests: the 2026-12-21 CDT-859 ship-gate failure ran on a branch cut before CDT-866 (`9fe6f391`, `bind: invalid argument` under council `TMPDIR`), and on master a second, real race remains in `shim.server.write`, which clears the idle reading after the stdin write and can wipe the runner's reply frame decoded under CPU load. The four tests also still wait on wall-clock readiness and poll deadlines instead of the events they need.

## Acceptance criteria

### CDT-866

- **AC1.** Both root causes are named by evidence and each is pinned by a proof that fails on the pre-fix tree (`884d650e`) and passes after. (a) Socket path length: the `control-plane/**` test fixtures that bind unix sockets under `t.TempDir()` / `os.MkdirTemp("", …)` resolve under `$TMPDIR`; at the council's `TMPDIR` depth (`/tmp/council-cache-XXXXXX/verify.XXXXXX`, 43 bytes) Go's per-test directory pushes the path past the 108-byte `sockaddr_un` limit, `net.Listen("unix", …)` fails `bind: invalid argument`, the `Serve` error is discarded, and the readiness loop dials until its deadline — reproducing `TestSuspendBlockersReadsTheRunnersBoundary`, `TestSuspendBlockersIsVacuousWithoutAReading`, `TestCdt874ShimIdleStatusTriStateAndWriteClear` and `TestCdt874ShimIdleSurvivesDetachGapAndReattach`. (b) Shipped-leg tick measurement: `TestSuperviseShippedLegWaitsForThePushAndTheCurrentTurnEnd`'s tick accounting is decoupled from `writeCaptureFrames`; a poll tick straddling the write, or a preempted test goroutine between the write and the stamp read, counts 0 or 2 ticks (`the shipped close consumed 0 poll tick(s) after the ended turn stood`).
  Verify: bash control-plane/test.sh

- **AC2.** Every unix-socket test fixture under `control-plane/**` binds on a path below the 108-byte `sockaddr_un` limit for any `$TMPDIR` length: the socket directory comes from one shared test helper that resolves a short writable temp root and fails with a named message when none fits. No readiness deadline is raised, no bind or dial is retried, and a `Serve` error is surfaced rather than discarded. Production socket-path code (`shim.SocketPath`, `shim.SocketPathFits`, the `ErrNoScope` refusal) is unchanged. All tests in `control-plane/` pass with `TMPDIR` set to a council-length path.
  Verify: bash control-plane/test.sh

- **AC3.** `TestSuperviseShippedLegWaitsForThePushAndTheCurrentTurnEnd` measures poll ticks causally against the frame write: exactly the poll evaluation that observed the fresh ended turn is counted, no tick evaluated before the write is counted, no wall-clock stamp comparison remains, and no preemption window stands between the write and the base reading. Under load and repeated runs (`-count=N`) it asserts exactly one tick on every run. Its 2 s deadlines are unchanged and no retry masks the assertion.
  Verify: bash control-plane/test.sh

- **AC4.** [process] `bash control-plane/test.sh` exits 0 three times in a row on the devteam box while another test suite runs in parallel, with `TMPDIR` set to a council-length path (`/tmp/council-cache-XXXXXX/verify.XXXXXX`); the same three-run pass holds with the default `TMPDIR`.

- **AC5.** [process] CI stays green: the control-plane job (`go test ./...`, ubuntu lane) passes on the push.

- **AC6.** [process] Shipped as one patch with `/release`; no run journal, `.db`, or render is committed; no new Linear projects or tickets are created, and any follow-up found by the sweep is named in the final report.

### CDT-891

- **AC1.** [process] `bash control-plane/test.sh` exits 0 five times in sequence on the devteam box with `TMPDIR` set to the ship-gate's council-length path (`/tmp/council-cache-XXXXXX/verify.XXXXXX`), with no failure in `TestSuspendBlockersReadsTheRunnersBoundary`, `TestSuspendBlockersIsVacuousWithoutAReading`, `TestCdt874ShimIdleStatusTriStateAndWriteClear`, or `TestCdt874ShimIdleSurvivesDetachGapAndReattach`; each run's exit code is recorded in Validation.

- **AC2.** The shim idle write-clear race is fixed in `control-plane/shim/shim.go` `server.write` / `control-plane/shim/idle.go`: a successful stdin write's clear is ordered before any runner stdout frame emitted in response to that write, so a turn-end frame printed while the write completes is never wiped by the write's clear. Pre-fix, under CPU saturation, the two idle tests fail `status idle = false, want true` at `cdt874_test.go:129,157,173`. A deterministic in-package pin fails on the pre-fix ordering and passes after.
  Verify: bash control-plane/test.sh

- **AC3.** The four tests wait on events, not wall-clock deadlines. In `control-plane/shim/cdt874_test.go`, `cdt874AwaitIdle`'s 5 s status poll is replaced by a single `Status()` read after the event that sets the reading (a decoded frame delivered on the stream or replay, or the write reply that follows the clear), `cdt874AttachRetry` waits on the stream slot's release event, and `readAllWithin` calls in these tests wait for the wanted frame or EOF with no wall-clock bound. In `control-plane/shim/shim_test.go` `startShimConfig` and `control-plane/agent/shim_test.go` `startShimServe`, readiness and cleanup wait on the shim's ready/ended signal and surface `Serve`'s error instead of polling to a 5 s or 10 s deadline. No deadline is raised and no test is skipped, deleted, or marked flaky.
  Verify: bash control-plane/test.sh

- **AC4.** For each group, one fixed test fails when the behaviour it guards breaks and passes on the unmutated tree: the agent group (`TestSuspendBlockersReadsTheRunnersBoundary` or `TestSuspendBlockersIsVacuousWithoutAReading`, mutated in `SuspendBlockers`' returned blockers or observed flag) and the shim idle group (`TestCdt874ShimIdleStatusTriStateAndWriteClear` or `TestCdt874ShimIdleSurvivesDetachGapAndReattach`, mutated in the write-clear ordering or the turn-end arm). The exact mutation and failing output are recorded in Validation. All four named tests remain present and enabled.
  Verify: bash control-plane/test.sh

- **AC5.** [process] CI stays green: the control-plane job (`go test ./...`, ubuntu lane) passes on the push.

- **AC6.** [process] Shipped as one patch with `/release`; no run journal, `.db`, or render is committed; no new Linear projects or tickets are created, and any follow-up found by the sweep is named in the final report.

## Scope notes

- Scope is the named flaky tests plus any other test in `control-plane/` that fails for the same root cause (operator answer 1). No new Linear projects or tickets.
- AC4 carries the long-`TMPDIR` run at the council's length (operator answer 2); the council recipe sets `TMPDIR` to `mktemp -d "$CACHE_DIR/verify.XXXXXX"`, measured 43 bytes here.
- Measured socket-fixture population that binds a unix socket: `agent/suspend_test.go`, `agent/shim_test.go`, `shim/cdt874_test.go`, `shim/shim_test.go`, `chief/cdt874_c5_test.go`, `chief/shim_test.go`, `cmd/chiefd/*_test.go`. The sweep also covers every test whose `DEVTEAM_MROOT` temp root feeds `shim.SocketPath`.
- Non-goals: no production behavior change, no rise of any readiness timeout or deadline, no bind/dial retry mask, no new tickets or projects.
- Follow-ups found at scope time: none.
- CDT-891 scope-time evidence (2026-12-21): the 2026-12-21 CDT-859 ship-gate council ran on `feat/CDT-859` commit `9fe6f391`, whose merge base with master is `faabb856` (v2.10.11) and which does not contain CDT-866 (no `control-plane/internal/testutil/sockroot.go` on `9fe6f391`). Its logs show `t.TempDir()` socket paths under `/tmp/council-cache-XFAUiwx4/verify.*` (`.../TestCdt874ShimIdle.../001/shim.sock`) and `bind: invalid argument` — the long-`TMPDIR` root cause CDT-866 fixed. On master `07f34930` (with CDT-866) one full-suite run under council-length `TMPDIR` exited 0 (430.8 s).
- CDT-891 root cause on master (2026-12-21): under CPU saturation (48 busy loops on 32 cores), the two shim idle tests fail 2/30 runs with `status idle = false, want true` at `cdt874_test.go:129,157,173`. `server.write` calls `s.idle.clear()` after `io.WriteString(s.stdin, data)`; a runner reply frame decoded by the stdout pump while the handler is preempted is wiped by that clear. The two agent tests passed 20/20 under 40 busy loops; their wall-clock wait is `startShimServe`'s 10 s readiness poll.
- CDT-891 AC1 runs the five full-suite runs under the ship-gate's council-length `TMPDIR` so the gate environment is pinned: the pre-CDT-866 tree passes `bash control-plane/test.sh` five times under the default `TMPDIR` yet fails every ship gate.
- CDT-891 non-goals: no skipped, deleted, or flaky-marked tests; no timeout raised. Production changes are the two the work needed, no more: the shim write-clear ordering fix (`shim/shim.go` + `shim/idle.go`, AC2) and the QA-bounce cancellation-leg release in `agent/agent.go` — `Agent.releaseLoopCancel`, so a supervision leg whose cause is the closed context releases the way the loop's own `ctx.Done` case releases (SPEC-044 M8, CDT-829 AC6, CDT-840 AC1). The QA-bounce chief fixture pins (`chief/cdt872_test.go`, `chief/readcost_test.go`) are test-only.
- CDT-891 QA-bounce 1 scope extension (2026-12-22, `4e44b7a0`): the AC1 gate hit a pre-existing flake outside the four tests — `TestRecoveryStartedShimRidesTheUpgrade` (`cmd/chiefd`), rooted in agent supervision: chiefd's SIGTERM closes the supervision context on the same instant the loop's poll tick is ready, the leg woken on the tick meets `context.Canceled` on its first journal write, and that leg's road stopped the runner the restart had just adopted. Fixed by `Agent.releaseLoopCancel`, pinned by `TestACancelledLegReleaseLeavesTheAdoptedRunnerRiding`. The same gate then hit two pre-existing wall-clock fixtures in `control-plane/chief`, pinned to the Chief clock seam the suite already uses. Both classes are in scope by the note above ("any other test in `control-plane/` that fails for the same root cause"); evidence in § Validation.
- CDT-891 follow-ups found at scope time: none.

## MUST

- Every unix-socket fixture under `control-plane/**` MUST bind a path under the 108-byte `sockaddr_un` limit for any `$TMPDIR` length; no fixture may rely on `t.TempDir()`'s path length.
- The shipped-leg tick proof MUST count only the poll evaluation that observed the fresh ended turn and MUST NOT compare wall-clock stamps.
- No fix may raise a readiness timeout or deadline or add a bind/dial retry mask.
- A successful stdin write MUST clear the shim's idle reading before any runner stdout frame emitted in response is decoded; a fresh response frame MUST NOT be overwritten by the write's clear.
- The four CDT-891 tests MUST wait on events (frame delivered, write reply returned, replay delivered, stream slot released, shim ready or ended); no wall-clock readiness or poll deadline MAY be used.
- No CDT-891 fix may raise a timeout or deadline, or skip, delete, or mark flaky any of the four tests.

## Test

- `TMPDIR=/tmp/council-cache-ABCDEFGH/verify.ABCDEFGH bash control-plane/test.sh` — green with a council-length `TMPDIR`.
- `bash control-plane/test.sh` — green with the default `TMPDIR`.
- `cd control-plane && go test ./agent/ -run TestSuperviseShippedLegWaitsForThePushAndTheCurrentTurnEnd -count=50` — exactly one tick every run.
- `TMPDIR=/tmp/council-cache-ABCDEFGH/verify.ABCDEFGH bash control-plane/test.sh` three times while a second test suite runs in parallel.
- `TMPDIR=/tmp/council-cache-ABCDEFGH/verify.ABCDEFGH bash control-plane/test.sh` five times in sequence, each exit 0.
- `cd control-plane && go test ./shim/ -run 'TestCdt874ShimIdle|TestCdt874IdleReading' -count=30` under CPU saturation (e.g. 48 busy loops) — zero failures.
- `cd control-plane && go test ./agent/ -run 'TestSuspendBlockers' -count=20` under CPU saturation — zero failures.
- Mutation runs: one per group (agent blockers report; shim idle write-clear ordering or turn-end arm), each failing test recorded in Validation.

## Validation

- Long-`TMPDIR` reproduction: at 43 bytes, `agent` suspend-blocker tests fail after the 10 s readiness deadline (path 110 bytes) and `shim` idle tests fail after the 5 s deadline (path 113 bytes) with `bind: invalid argument`.
- Default-`TMPDIR` isolation: the same tests pass, and the shipped-leg test passes 10/10; its failing pin is the preemption race, not load-free logic.
- No readiness bound, deadline, or stall limit moves; no retry loop is added.
- CDT-891 scope-time (2026-12-21): the 2026-12-21 ship-gate failure was on `9fe6f391` (pre-CDT-866; `bind: invalid argument` under council `TMPDIR`); on master `07f34930` one full-suite run under council-length `TMPDIR` exited 0 (430.8 s); under 48 busy loops the shim idle tests failed 2/30 runs (`status idle = false, want true` at `cdt874_test.go:129,157,173`) and the agent tests passed 20/20 under 40 busy loops.
- CDT-891 implementation-time (2026-12-21, `feat/CDT-891`): the write-clear race is fixed by the
  reading's epoch (`control-plane/shim/idle.go`) — `server.write` marks the epoch before the stdin
  write and `clearAfter(epoch)` skips the clear when a boundary frame decoded inside that window, so
  the write's clear is ordered ahead of the runner's answer. The deterministic pin
  `TestCdt874IdleWriteClearIsOrderedBeforeTheReplyFrame` (`control-plane/shim/cdt874_test.go`) blocks
  the write behind a gated stdin, feeds the turn-end frame through that window, then releases it.
- CDT-891 event waits (AC3): the idle tests read `Status()` once behind the event that sets the
  reading (a frame observed on the stream — the stdout pump feeds the reading before it publishes —
  or a write reply that returned after the clear); `cdt874AttachStdout` waits on the stream slot's
  release channel (`stream.released`, closed by `detach`, `detachIntoGap`, and `closeStreams`);
  `cdt874StreamText` reads a stream until the wanted frame or EOF with no wall-clock bound; and
  `shim/shim_test.go` `startShimConfig` and `agent/shim_test.go` `startShimServe` wait on
  `shim.StartedLog` (Serve's started line) and surface `Serve`'s error, so no 5 s dial loop, 10 s
  status poll, or 10 s cleanup `time.After` remains. No timeout was raised; all four named tests are
  present and enabled.
- CDT-891 TL rework round (2026-12-21, `feat/CDT-891`): that ready-gate, the `Serve` goroutine, and
  the ready-vs-ended wait are one extracted helper — `testutil.ServeShim` + `testutil.StartShimServe`
  (`control-plane/internal/testutil/shimserve.go`, its own pins in `shimserve_test.go`) — called by
  both fixtures, so the shim suite's `close(ready)` and the agent suite's `sync.Once` gate are the
  same code. The result is a closed `Done` plus an `Err` field (never a one-shot send the readiness
  select drains), so a `Serve` that dies before the started line is named at once and the fixture's
  cleanup read answers from the close: the pre-rework shim fixture deadlocked its package to the
  test timeout on exactly that path (`shim_test.go` cleanup `<-ended` after the select had consumed
  the send). `shim.Config`'s stream registry is the unexported `streams map[string]*stream` — its
  element type is unexported, so no package outside `shim` could build one; the shim suite's own
  reattach test is its only reader.
- CDT-891 mutation proofs re-run on the reworked tree (all three, outputs identical to the records
  below, reverted after each): the write-clear ordering (`server.write`'s `clearAfter(epoch)` →
  `clear()`, the `mark` read dropped so the file builds) fails
  `TestCdt874IdleWriteClearIsOrderedBeforeTheReplyFrame` at `cdt874_test.go:376`; the turn-end arm
  deleted from `idleReading.apply` fails the two idle tests at `cdt874_test.go:150` and `:202`;
  `SuspendBlockers` returning `true` for `observed` fails
  `TestSuspendBlockersIsVacuousWithoutAReading` at `suspend_test.go:213`.
- CDT-891 QA-bounce fix (2026-12-21, `feat/CDT-891`) — the AC1 gate's fifth-run failure, root-caused
  and fixed. Five sequential `TMPDIR=/tmp/council-cache-XXXXXXXX/verify.XXXXXX bash
  control-plane/test.sh` runs on `daebef39` exited 0, 0, 0, 1, 0; the red run's one failure was
  `TestRecoveryStartedShimRidesTheUpgrade` (`control-plane/cmd/chiefd/shim_ride_recovery_test.go:186`,
  "the upgrade's shutdown left run RECOV1 on pid N (running false)") and the four named tests passed
  in all five. The same assertion fails on master `07f34930` in a clean clone (2/100 iterations) and
  on `daebef39` (4/140), so it pre-dates CDT-891 and is outside the four tests.
  Root cause, marked with a throwaway probe on the release roads: chiefd's SIGTERM closes the
  supervision context at the same instant the loop's 100 ms poll tick is ready, and `select` splits
  the two — the leg that wakes on the tick meets the closed context on its first journal write, and
  that leg's road called `stopQuiet(runID, proc, 0)`, speaking the shim's stop verb and SIGKILLing
  the runner the upgrade had just adopted. The instrumented failures name
  `road=premise err=context canceled` (2 of 3) and `road=steers err=context canceled` (1 of 3) in
  `agent/agent.go`, beside the first chiefd's correct `road=ctxDone-releaseQuiet`. The leg's road is
  the one SPEC-044 CDT-840 AC1 forbids on an adopted runner and SPEC-044 CDT-829 AC6 forbids on a
  shim-supervised run.
  The fix is one reading — `Agent.releaseLoopCancel` (`control-plane/agent/agent.go`), taken ahead of
  every supervision-leg road that stops the runner (handshake, state-after-heartbeat, heartbeat,
  watchdog, park, premise, continue, steers): a leg whose cause is the cancellation releases the way
  the `ctx.Done` case releases (the shim-supervised run rides, a plain child stops) and the loop
  returns `ctx.Err()`. Deterministic pin `TestACancelledLegReleaseLeavesTheAdoptedRunnerRiding`
  (`control-plane/agent/shim_detach_test.go`): red against the absent road, green with it, and it
  pins the two readings that must stay the leg's own (a live context, and a closed context whose leg
  failed for another cause). Loop proof: 0/300 iterations of the ride test after the fix, against
  3/150 instrumented and 2/100 on master before. No timeout, readiness bound, grace, or stall limit
  moved; no test skipped, deleted, or marked; the three AC4 mutation proofs re-run unchanged on the
  fixed tree (identical output, reverted).
- CDT-891 QA-bounce fix, second class (2026-12-22, `feat/CDT-891`) — the AC1 gate's remaining red
  runs, root-caused and fixed. With the ride test fixed, two sequential council-`TMPDIR` gate runs
  on the fixed tree exited 1, 1 with `cmd/chiefd` green both times (`ok … cmd/chiefd 68.507s`,
  `70.897s`) and `control-plane/chief` red on two different tests: `TestCachedListReadsMatchTheFullFold`
  (run at 23:56Z→00:04Z) and `TestTheDigestReadServesTheDaysDecisionCards` (run at 00:04Z→00:11Z).
  Both files are untouched by this branch (last commit `3f15fbc6`), so both pre-date CDT-891 and are
  in scope by the scope note "any other test in `control-plane/` that fails for the same root cause"
  — a fixture that reads the wall clock where the reading it checks is a clock reading.
  `TestTheDigestReadServesTheDaysDecisionCards`: the day the digest serves is the Chief's clock's UTC
  day (`digestDay`, `control-plane/chief/digest.go`), while the fixture stamped its "today" card
  `time.Now().UTC().Add(-2 * time.Hour)` — in a UTC day's first two hours that stamp names the day
  before, so the digest serves no card. Deterministic inside that window: it failed at 00:06Z (gate),
  at 00:14Z (single test), and in a full `go test ./chief/` at 00:19Z, and passed in the same suite an
  hour earlier (23:5xZ). `TestCachedListReadsMatchTheFullFold`: the cached serve folds
  `quietNow = quietReading(st, c.now())` at the serve and AC6's reference folds at the instant the full
  read finishes, so on the 1 s stall limit `newEngine` pins, a fold that outlasts the bound answers
  `needs_operator` on one side only — rows 0 and 1 (the journal's two active runs) differ in
  `quietNow`/`NeedsOperator` at `readcost_test.go:800`. Reproduced 1/25 at load average 14.8 and 1/30
  at 55.6 with the fixture unpinning the clock; the fix pins it.
  Both fixes are test-side and take the seam the suite already uses (`c.Now = func() time.Time {…}`):
  `digestClock()` (12:00Z on the UTC day the Chief's clock reads) with `dayStamp(now, offset)` stamping
  the cards off that same instant, and `boardClock := time.Now().UTC()` pinned ahead of the two
  parity reads. No deadline, readiness bound, grace, or stall limit moved; no test skipped, deleted,
  or marked. Proof: 0/90 iterations of the parity test under CPU saturation (30 at load 48.7, 60 at
  58.6) against 2/55 before; the digest test green in the window that failed it deterministically; a
  full `go test ./chief/ -count=1` inside the window exits 0 (570 s, 0 failures) where the pre-fix tree
  failed. Mutation proofs for the two pinned readings, reverted after each: `boardRow`'s
  `rs.quietNow = false` fails `TestCachedListReadsMatchTheFullFold` at `readcost_test.go:843`
  ("the quiet running run CDT-7000 reads … want needs_operator before the append"), and
  `fillTodayDigest`'s `digestDay(now.Add(24 * time.Hour))` fails
  `TestTheDigestReadServesTheDaysDecisionCards` ("digest read = …, want the day's one card").
- CDT-891 AC1 five-run gate (2026-12-22, `feat/CDT-891` at this bounce's commit,
  `TMPDIR=/tmp/council-cache-ABCDEFGH/verify.ABCDEFGH`, five sequential `bash control-plane/test.sh`):
  exit codes in order — **0, 0, 0, 0, 0** (runs finished 00:51Z, 00:58Z, 01:06Z, 01:14Z, 01:21Z; every
  `control-plane` package `ok` in each — agent 150–156 s, chief 234–266 s, shim 319 s, cmd/chiefd
  69–71 s). All five runs sit inside the UTC day's first two hours, the window in which
  `TestTheDigestReadServesTheDaysDecisionCards` failed deterministically before its clock pin.
- CDT-891 focused runs under CPU saturation (48 busy loops on 32 cores, load average 49.6):
  `cd control-plane && go test ./shim/ -run 'TestCdt874ShimIdle|TestCdt874IdleReading|TestCdt874IdleWriteClear' -count=30`
  → `ok github.com/cold-dark-void/claude-dev-team/control-plane/shim 122.604s`, exit 0, zero
  failures; `go test ./agent/ -run 'TestSuspendBlockers' -count=20` →
  `ok github.com/cold-dark-void/claude-dev-team/control-plane/agent 91.961s`, exit 0. Unloaded,
  `go test ./shim/ ./agent/` → `ok … shim 319.545s`, `ok … agent 148.459s`, exit 0.
- CDT-891 mutation proof, shim idle group (write-clear ordering restored): `server.write`'s
  `s.idle.clearAfter(epoch)` → `s.idle.clear()`. Failing output (`-count=2`, identical both runs),
  reverted after:
  `--- FAIL: TestCdt874IdleWriteClearIsOrderedBeforeTheReplyFrame (0.00s)`
  `    cdt874_test.go:376: idle after the reply frame and the write's clear = false, want true: the write's clear wiped the runner's answer (SPEC-060 AC2)`
- CDT-891 mutation proof, shim idle group (turn-end arm dropped): the `acpwire.TurnEndFrame` arm
  deleted from `idleReading.apply`. Failing output, reverted after:
  `--- FAIL: TestCdt874ShimIdleStatusTriStateAndWriteClear (2.00s)`
  `    cdt874_test.go:150: status idle = nil, want true`
  `--- FAIL: TestCdt874ShimIdleSurvivesDetachGapAndReattach (2.01s)`
  `    cdt874_test.go:202: status idle = nil, want true`
- CDT-891 mutation proof, agent group (observed flag): `SuspendBlockers` returns `true` for
  `observed` instead of `rep.Observed` (`control-plane/agent/suspend.go`). Failing output, reverted
  after:
  `--- FAIL: TestSuspendBlockersIsVacuousWithoutAReading (2.05s)`
  `    suspend_test.go:213: a live shim with no reader reports a boundary reading it does not have`
- CDT-891 QA-bounce 2 (2026-12-22, `feat/CDT-891`) — the AC1 five-run gate on `346b087f` exited
  0, 1, 1, 0, 0 (runs 02:06Z–02:42Z), each red run failing ONE row of the needs-you lane's served
  block (`AC4 the page's own read lands the title row … 200 / 0`) with the Go lane green in all
  five (`ok` on every package; agent 150 s, chief 232 s, cmd/chiefd 69 s). Root cause is
  environmental, not the branch's production change: the `200` was answered by a foreign chiefd.
  Sixteen orphaned chiefd processes from earlier lane runs — their `$WORK` journals deleted,
  14–18 h old (`/tmp/chief-needs.*`, `/tmp/council-cache-XFAUiwx4/verify.*`) — still listened
  inside the lanes' random port ranges (ports 23001, 23048, 23069, 23071, 23147, 23160, 23260,
  23297, 23408, 23426, 23448, 23560, 23593, 23677, 23739, 23804). A lane whose random pick hit
  one read the impostor's serve — its identically seeded journal answers every served row —
  while the title row landed in the impostor's unlinked journal, so the lane's own db counted 0;
  the title row is the only row that reads the lane's file (`T0`, `T1`, and the no-refusal-wrote
  count read 0 against either serve), which is why exactly one row failed. QA's 5/50-on-branch
  vs 0/50-on-master rate is port luck against the fleet. Deterministic proof, both trees: one
  live chiefd (seeded exactly like the lane's, its mroot item planted) parked on a pinned port
  and the lane's pick pinned to it makes `bash control-plane/cmd/chiefd/web/test-chief-needs.sh`
  fail that row identically on `feat/CDT-891` (296 PASS, 1 FAIL) and on master `07f34930`
  (296 PASS, 1 FAIL) — no production code involved, so `Agent.releaseLoopCancel` is not causal.
  Without a squatter the row does not flake on the branch tip (0/60 reduced-lane runs, 0/30
  seeded mini-replays); two `bind: address already in use` takes in a 40-run replay landed on
  squatted ports 23048 and 23426. The 16 squatters were stopped on the host.
  Fix (test-side, all six served lanes: shell, runs, run-ticket, run-detail, chat-today, needs):
  `chiefd_free_port` + `chiefd_wait_ready` in `control-plane/cmd/chiefd/web/test-shots-lib.sh`.
  The lane's port is probed before the spawn — a connect that succeeds is a live listener's, and
  the walk takes the first refused port (`/dev/tcp`, random start, bounded by the range) — and
  the readiness wait keeps the lanes' own 20 s deadline and adds the law the probe cannot prove
  alone: a URL that answers while the lane's chiefd is gone is a foreign serve; READY stays 0 and
  the lane's serve row fails naming it. No bound moved, no retry mask, no AC row changed. Green
  under the ambush: with a live impostor parked on 23456, the needs lane exited 0 in 8/8 reduced
  runs; the five-run AC1 gate on the fixed tree, council-length `TMPDIR`, with the same impostor
  still parked, exited 0, 0, 0, 0, 0 (04:35Z–05:12Z; all six lanes green; needs lane 367 PASS,
  0 FAIL each); the guard's red path was exercised directly (`READY=0`, `a foreign chiefd holds
  port 23456 — the answers are not the lane's serve`) and its green path with the lane's own
  spawn (`READY=1`). Post-change loops on the fixed tree: reduced needs lane 0/60;
  `go test ./cmd/chiefd/... ./chief/ ./agent/ -count=1` all `ok` (75 s, 282 s, 170 s);
  `TestRecoveryStartedShimRidesTheUpgrade -count=100` `ok` (33 s);
  `TestACancelledLegReleaseLeavesTheAdoptedRunnerRiding -count=50` `ok`; gofmt and `go vet`
  clean on the three packages.

## Version History

| Date | Change |
|------|--------|
| 2026-12-20 | CDT-866: scoped — ACs confirmed and rewritten from the filed ticket plus the 2026-12-20 evidence; both root causes named (long-`TMPDIR` socket path over the 108-byte `sockaddr_un` limit; decoupled shipped-leg tick measurement); long-`TMPDIR` AC4 added per operator answer 2. |
| 2026-12-21 | CDT-891: scoped — ACs confirmed and rewritten from the filed ticket plus the 2026-12-21 evidence: the 2026-12-21 ship-gate failure was on `9fe6f391` (pre-CDT-866, `bind: invalid argument`); on master the shim idle tests expose a real `server.write` clear-after-write race (`status idle = false, want true`, 2/30 under CPU saturation) and the four tests still carry wall-clock readiness/poll deadlines. AC1 [process] runs the full suite five times under council-length `TMPDIR`; AC2 pins the write-clear ordering fix; AC3 replaces the deadlines with event waits; AC4 requires one mutation proof per group. |
