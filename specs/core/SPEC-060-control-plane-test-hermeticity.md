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

## Scope notes

- Scope is the named flaky tests plus any other test in `control-plane/` that fails for the same root cause (operator answer 1). No new Linear projects or tickets.
- AC4 carries the long-`TMPDIR` run at the council's length (operator answer 2); the council recipe sets `TMPDIR` to `mktemp -d "$CACHE_DIR/verify.XXXXXX"`, measured 43 bytes here.
- Measured socket-fixture population that binds a unix socket: `agent/suspend_test.go`, `agent/shim_test.go`, `shim/cdt874_test.go`, `shim/shim_test.go`, `chief/cdt874_c5_test.go`, `chief/shim_test.go`, `cmd/chiefd/*_test.go`. The sweep also covers every test whose `DEVTEAM_MROOT` temp root feeds `shim.SocketPath`.
- Non-goals: no production behavior change, no rise of any readiness timeout or deadline, no bind/dial retry mask, no new tickets or projects.
- Follow-ups found at scope time: none.

## MUST

- Every unix-socket fixture under `control-plane/**` MUST bind a path under the 108-byte `sockaddr_un` limit for any `$TMPDIR` length; no fixture may rely on `t.TempDir()`'s path length.
- The shipped-leg tick proof MUST count only the poll evaluation that observed the fresh ended turn and MUST NOT compare wall-clock stamps.
- No fix may raise a readiness timeout or deadline or add a bind/dial retry mask.

## Test

- `TMPDIR=/tmp/council-cache-ABCDEFGH/verify.ABCDEFGH bash control-plane/test.sh` — green with a council-length `TMPDIR`.
- `bash control-plane/test.sh` — green with the default `TMPDIR`.
- `cd control-plane && go test ./agent/ -run TestSuperviseShippedLegWaitsForThePushAndTheCurrentTurnEnd -count=50` — exactly one tick every run.
- `TMPDIR=/tmp/council-cache-ABCDEFGH/verify.ABCDEFGH bash control-plane/test.sh` three times while a second test suite runs in parallel.

## Validation

- Long-`TMPDIR` reproduction: at 43 bytes, `agent` suspend-blocker tests fail after the 10 s readiness deadline (path 110 bytes) and `shim` idle tests fail after the 5 s deadline (path 113 bytes) with `bind: invalid argument`.
- Default-`TMPDIR` isolation: the same tests pass, and the shipped-leg test passes 10/10; its failing pin is the preemption race, not load-free logic.
- No readiness bound, deadline, or stall limit moves; no retry loop is added.

## Version History

| Date | Change |
|------|--------|
| 2026-12-20 | CDT-866: scoped — ACs confirmed and rewritten from the filed ticket plus the 2026-12-20 evidence; both root causes named (long-`TMPDIR` socket path over the 108-byte `sockaddr_un` limit; decoupled shipped-leg tick measurement); long-`TMPDIR` AC4 added per operator answer 2. |
