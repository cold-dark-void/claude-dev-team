# SPEC-060: Control-Plane Test Hermeticity — Bindable Sockets Under a Long TMPDIR and a Causal Shipped-Leg Tick Proof

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-20

**Covers**: every unix-socket test fixture under `control-plane/**` (`control-plane/agent/suspend_test.go`, `control-plane/agent/shim_test.go`, `control-plane/agent/agent_test.go` `TestSuperviseShippedLegWaitsForThePushAndTheCurrentTurnEnd`, `control-plane/shim/cdt874_test.go`, `control-plane/shim/shim_test.go`, `control-plane/chief/*_test.go`, `control-plane/cmd/chiefd/*_test.go`), a shared short-socket-root test helper, and `control-plane/test.sh` (the one Verify command for this spec); plus `control-plane/agent/container.go`, `control-plane/agent/container_test.go`, `control-plane/agent/container_state_test.go`, `control-plane/cmd/chiefd/web/test-chief-design-system.sh`, `control-plane/cmd/chiefd/web/test-chief-shell.sh`, and `control-plane/cmd/chiefd/web/test-shots-lib.sh` (CDT-913)

---

## Overview

`bash control-plane/test.sh` went red on master `884d650e` (CDT-855-r2 ship gate, 2026-12-18) and halted two more ship gates (CDT-854-r2 S84, CDT-883 S97) only under the council's `TMPDIR`, passing when re-run in isolation. The first two root causes were in tests; CDT-919 subsequently proved a suspended-lease cleanup bug in product code:

- **Long-`TMPDIR` socket path.** Test fixtures build unix sockets under `t.TempDir()` / `os.MkdirTemp("", …)`, which resolve under `$TMPDIR`. The council's verify recipe sets `TMPDIR` to a `mktemp -d "$CACHE_DIR/verify.XXXXXX"` directory (`skills/council/prompts/investigator.md` line 105) — 43 bytes on this box (`/tmp/council-cache-ABCDEFGH/verify.ABCDEFGH`). Go's per-test directory appends `/<TestName><rand>/NNN`, so paths reach 110–113 bytes and pass the 108-byte `sockaddr_un` limit; `net.Listen("unix", path)` fails `bind: invalid argument`, the `Serve` error is discarded, and the test's readiness loop dials until its deadline and fails. Failing names: `TestSuspendBlockersReadsTheRunnersBoundary`, `TestSuspendBlockersIsVacuousWithoutAReading`, `TestCdt874ShimIdleStatusTriStateAndWriteClear`, `TestCdt874ShimIdleSurvivesDetachGapAndReattach`.
- **Decoupled shipped-leg tick measurement.** `TestSuperviseShippedLegWaitsForThePushAndTheCurrentTurnEnd` counted poll ticks by wall-clock stamps against `turnedAt := time.Now()` taken after `writeCaptureFrames`. Under load the test goroutine is preempted between the write and `turnedAt`, the closing tick's `PollTick` stamp lands before `turnedAt`, and the test reads 0 ticks (`the shipped close consumed 0 poll tick(s) after the ended turn stood`, `agent_test.go:6871` in the 2026-12-18 report). The tick-count/channel form now on the branch still counts a poll tick that straddles the frame write (evaluated before the write, seam call after the base read), yielding 2 ticks under preemption. The measurement is not causally bound to the frame write.

Reproduced 2026-12-20 on this box (go1.27.5): a 43-byte `TMPDIR` fails the four named tests (`bind: invalid argument`; suspend paths 110 bytes, shim idle paths 113 bytes); the shipped-leg test passes 10/10 isolated and its failing pin is the preemption race.

CDT-891 (2026-12-21) reopens the same four tests: the 2026-12-21 CDT-859 ship-gate failure ran on a branch cut before CDT-866 (`9fe6f391`, `bind: invalid argument` under council `TMPDIR`), and on master a second, real race remains in `shim.server.write`, which clears the idle reading after the stdin write and can wipe the runner's reply frame decoded under CPU load. The four tests also still wait on wall-clock readiness and poll deadlines instead of the events they need.

CDT-913 (2026-12-24) reopens the ship-gate foreign-failure class on the run box (`/home/devteam/bin/docker`, rootless daemon at `unix:///run/user/2000/docker.sock`, `/etc/subuid` `devteam:100000:65536`). Two test-environment dependencies fail on unmodified master (`442dc684`, v2.10.31): (a) the three live container tests (`container_test.go`, `container_state_test.go`) run a session whose prelude drops to the node's numeric host uid with `setpriv`; under rootless Docker container uid 0 is the host node uid (2000) and container uid 2000 is host subuid 102000, so the session cannot write the host-owned bind-mounted paths (`t.TempDir()` owned by host 2000) and the tests fail with the written file absent; (b) `test-chief-design-system.sh`'s AC9 render-set rows read `${TMPDIR}/CDT-890-renders` expecting PNGs left there by CDT-890's earlier capture run, so in the ship-gate council's fresh `TMPDIR` the row fails `absent — the capture runs in test-chief-shell.sh`. Each caught AC UNVERIFIED and halted runs BC7 (CDT-909, S149).

CDT-911 (2026-12-25) reopens `cmd/chiefd`'s shutdown test: `TestChiefdShutdownJournalsNoRunEvent` execs the test binary as a real chiefd child with the host `HOME` inherited, so the child's first `Watch` pass resolves the run token `sonnet` through `$HOME/.grok/config.toml` to the live model server and probes it; when the server answers locked, the pass journals a `repair` row `target: recovery:model_outage`, racing SIGTERM and failing `journal rows went 2 → 3 across the shutdown, want no write` (9/10 runs on the run box). The row is the watch's startup pass, not a shutdown run event; with an isolated empty fixture `HOME` the test passes 20/20 with and without `-race`.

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

### CDT-893

- **AC1.** `TestAcknowledgeWithAnUnwritableRecordAnswersAnError` (`control-plane/chief/cdt888_ack_test.go`) forces the acknowledgment-record write to fail under UID 0 as well as any other UID without `os.Chmod` or restrictive mode bits: the record path `$MROOT/.claude/runs/chief/acknowledged.jsonl` is made a directory (`os.MkdirAll(path, 0o755)`), so `appendJSONL`'s `OpenFile(path, O_CREATE|O_WRONLY|O_APPEND, …)` fails with `EISDIR` for every UID, and a fail-fast probe in the test opens the record path for append and fails the test immediately if that open succeeds under the running UID. No `os.Chmod`, `0o444`, `0o555`, or `0o000` remains in the test.
  Verify: bash control-plane/test.sh

- **AC2.** The unwritable-record test still proves the product behavior: with the record write failing, `POST /v1/runs/{run}/acknowledge` answers an error status (non-2xx; `ErrCantWriteAckRecord` maps to 500), the run's failed correction is served unacknowledged, and the run still reads `needs_operator: true`; product code is unchanged.
  Verify: bash control-plane/test.sh

- **AC3.** `TestAcknowledgeWithAnUnreadableRecordKeepsPaging` (`control-plane/chief/cdt888_ack_test.go`) makes the record unreadable under UID 0 as well as any other UID without `os.Chmod` or restrictive mode bits: the record path is made a directory (`os.MkdirAll(path, 0o755)`), so `os.ReadFile` returns an error for every UID, with a fail-fast probe asserting the read fails under the running UID; the unreadable record leaves the failed correction unacknowledged and the run paging (`needs_operator: true`). Its `os.Chmod(path, 0o000)` and chmod cleanup are removed.
  Verify: bash control-plane/test.sh

- **AC4.** Sweep and audit: every test under `control-plane/**` that relies on chmod or file modes to force a write or read failure is converted to a root-proof path shape, and no `control-plane/**/*_test.go` calls `os.Chmod` to make a write or read fail. The audit from `grep -rnE 'Chmod\(|0o444|0o555|0o000' control-plane/` is dispositioned and listed in the PR body (or the ship report if no PR is opened): `control-plane/chief/cdt888_ack_test.go` (both tests above fixed); `control-plane/chief/output_test.go` `TestOutputTailBoundedAndReadOnly` (its `os.Chmod(grokPath, 0o444)` is removed; the stat comparison already proves the read wrote nothing and the mode is misleading under UID 0); `control-plane/chief/subagents_test.go` (`WriteFile(..., 0o444)` fixture meta, not a failure mechanism, unchanged); `control-plane/shim/proto.go` (product code, out of scope). The diff changes test files under `control-plane/` only: no product code, no CI workflow change, and no skip-when-root branch.
  Verify: bash control-plane/test.sh

- **AC5.** [process] The `control-plane` test step passes as UID 0 in the CI image: run the exact step from `.github/workflows/smoke.yml` — the digest-pinned `golang:1.27-bookworm` image, `docker run --rm -v "$PWD:/src:ro" -w /src/control-plane ... "$IMAGE" sh -c 'apt-get update -qq && apt-get install -y -qq jq && go build ./... && go vet ./... && go test ./...'` — with no `--user`; it exits 0 with every package `ok`, and the command and result are pasted in Validation. Foreign failures in tests this diff does not touch (`TestSuspendBlockers*` in `control-plane/agent`, `TestCdt874ShimIdle*` in `control-plane/shim`, CDT-891) are named and not fixed here.

- **AC6.** [process] Ship as one patch with `/release`; the driver verifies CI is green on the release commit after push. No run journal, `.db`, render, or file whose name is shell or SQL text is committed; no new Linear projects or tickets are created. A decision card that records an answer the driver sent as a correction uses actor `claude-opus-driver`, `decided_by: operator`; a gate autopilot passes by itself stays `decided_by: auto`; never write `decided_by: user`.

### CDT-913

- **AC1.** The three live container tests on the run box are root-caused and fixed at the cause: under the rootless Docker daemon (`unix:///run/user/2000/docker.sock`; `/etc/subuid` `devteam:100000:65536`) container uid 0 is the host node uid 2000 and container uid 2000 is host subuid 102000, so the session prelude's `setpriv --reuid=2000 --regid=2000` cannot write the host-owned bind-mounted paths (`t.TempDir()` owned by host 2000), and `TestContainerStateCrossesTheRWStateMountsLive`, `TestContainerRunnerStartSteersAndStopsLive`, and `TestContainerResumeSurvivesDeathOverTheMountedPathsLive` fail with the written file absent. The container runner resolves the session uid inside the container from the owner of the mounted host path (or an equivalent mapping landing on the host node uid under both rootful and rootless daemons), so a session writes host-owned bind-mounted paths; a deterministic pin fails on the pre-fix tree and passes after, and the three live tests keep their assertions unchanged and pass on the run box. A live test whose precondition is missing skips with a named reason (no docker CLI, daemon unreachable, unmapped session uid), never an opaque timeout.
  Verify: bash control-plane/test.sh

- **AC2.** `control-plane/cmd/chiefd/web/test-chief-design-system.sh`'s AC9 render-set rows fold without depending on renders left in `${TMPDIR}/CDT-890-renders` or `/tmp/CDT-890-renders` by an earlier ticket's capture: run with `TMPDIR` set to a fresh empty directory (the ship-gate council's shape), the lane produces its own after-set and before-set through the sanctioned capture path into a lane-owned directory and its AC9 rows pass with no prior run on disk; the capture loop lives in `control-plane/cmd/chiefd/web/test-shots-lib.sh` and both `test-chief-shell.sh` and `test-chief-design-system.sh` call it rather than copying it; and when the renderer is absent (docker CLI or pinned `chief-conformance:cdt-714` image), the render-set rows SKIP with a reason naming the missing renderer. No PNG is committed.
  Verify: bash control-plane/cmd/chiefd/web/test-chief-design-system.sh

- **AC3.** [process] On the run box in a fresh council-length `TMPDIR`, `bash control-plane/test.sh` exits 0 and `go test ./... -count=1` (in `control-plane/`) exits 0; a skip is allowed only with a named reason, and no assertion is weakened, no test deleted, and no test marked flaky.

- **AC4.** Scope is the uid mapping and the render-set row only: the diff changes `control-plane/agent/container.go` (session uid resolution only — no argv guard or mount change), the container tests (the prelude pin and the deterministic rootless-mapping pin), `control-plane/cmd/chiefd/web/test-chief-design-system.sh`, and the shared capture path in `control-plane/cmd/chiefd/web/test-shots-lib.sh` with `test-chief-shell.sh`'s call sites; no other chief lane, no CI workflow change, no other product behavior change, and the live-test assertions stand unchanged.

- **AC5.** [process] Release fold: shipped as one patch with `/release`; no run journal, `.db` file, render, or file whose name is shell or SQL text is committed; no new Linear projects or tickets; decision-card provenance: a card recording an answer the driver relayed as a correction uses actor `claude-opus-driver` and `decided_by: operator`, a gate autopilot passes stays `decided_by: auto`, and no card uses `decided_by: user`.

### CDT-911

- **AC1.** `TestChiefdShutdownJournalsNoRunEvent` (`control-plane/cmd/chiefd/main_test.go`) is hermetic at the cause: the chiefd child runs with an isolated fixture `HOME` (a fresh directory under the test's temp root, no `.grok/config.toml` or `providers.json`), so its startup `Watch` passes resolve no model server from the host's model config, probe no live model server, and journal no unrelated row. Pre-fix evidence on the run box: with the host `HOME` the first watch pass journals `repair` `target: recovery:model_outage` (`http://studio.4283929.xyz:9236/health: the server is locked — …`), failing `journal rows went 2 → 3` in 9/10 runs; with an empty fixture `HOME` the test passes 20/20 (`-race` included). No retry or longer sleep is added; the test's existing assertions stand unchanged (no new journal row across SIGTERM, no `run_halted` row of any reason, state `running`, lease owner and token unchanged, no page record), and the test is not skipped, deleted, or marked flaky.
  Verify: bash control-plane/test.sh

- **AC2.** `cd control-plane && go test ./cmd/chiefd -run 'TestChiefdShutdownJournalsNoRunEvent$' -count=20` passes 20/20, both with and without `-race`.
  Verify: bash control-plane/test.sh

- **AC3.** Under parallel load, `cd control-plane && go test ./... -p 8 -count=1` exits 0 with `TestChiefdShutdownJournalsNoRunEvent` passing.
  Verify: bash control-plane/test.sh

- **AC4.** [process] `bash control-plane/test.sh` exits 0 (the ship-gate Go lane); no test is skipped without a named reason.

- **AC5.** Scope is this test and the shutdown path it checks only: the diff changes `control-plane/cmd/chiefd/main_test.go` and, only when an event journaled after shutdown is proven in product shutdown code, that shutdown code with the change named in the release note. No UI work, no render, no unrelated test or lane touched; no assertion weakened; no retry or longer sleep added; no test skipped, deleted, or marked flaky.

- **AC6.** [process] Release fold: one patch with `/release`, subject ending `(CDT-911)`; no run journal, `.db` file, render, or file whose name is shell or SQL text is committed; no new Linear projects or tickets; decision-card provenance: a card recording an answer the driver relayed as a correction uses actor `claude-opus-driver` and `decided_by: operator`, a gate autopilot passes stays `decided_by: auto`, and no card uses `decided_by: user`.

### CDT-919

- **AC1.** `TestCDT885ResumeACPCarriesQueuedCorrectionsWithoutDuplicate`
  (`control-plane/chief/cdt885_resume_integration_test.go`) waits for the
  suspended run's unload on the unload event, not a fixed short wall-clock
  poll: the fake host seam (`cdt860Seam`) signals when that run's supervision
  returns — the supervisor stopped the runner and removed the run's
  `.claude/runs/agent/<runID>.pid` record before returning — and the test
  blocks on that signal before it asserts the replayed state is `suspended`
  and the pid record is gone; the fail bound scales with the suite's load and
  names the state and pid-record readings it last saw. No fixed 10 s deadline
  poll remains for the unload. Pre-fix evidence (2026-12-27, worktree base
  `65dd079c`, go1.27.5): under two-CPU contention (`taskset -c 0,1` with 8
  busy loops pinned to CPUs 0,1) the test fails
  `cdt885_resume_integration_test.go:81: run never unloaded: state=suspended ready=true`
  at the fixed 10 s poll — the exact CI failure.
  Verify: bash control-plane/test.sh

- **AC2.** Every other fixed short wall-clock bound on this test's own path
  scales with the suite's load through one shared test helper, or waits on
  its event: `cdt860AwaitPhase`'s phase-line wait, `awaitJournaledSession`,
  `cdt855WaitCorrections`, the 12 s corrections-injected poll, the `StartWait`
  in `cdt860S118Chief`, and the 1 s
  `SteerQueueWait`/`PremiseTurnBeginWait`/`SteerAnswerWait` seam values the
  test pins. A loaded CI container must not close a queued correction
  `failed`, time out a spawn phase, or miss the unload because of a fixed
  1 s/10 s/12 s/20 s bound. Pre-fix contention evidence: at the same two-CPU
  load the test fails `spawn 2 never reached its phase line: "ready 1\n"`
  (`cdt885_resume_integration_test.go:90`, fixed 20 s) and
  `corrections never read n=2 state=queued … State:failed … Error: no delivery within 1s: the queued correction was never written to the …`
  (line 68, the 1 s `SteerQueueWait` seam). No test skipped, deleted, or
  marked flaky; no retry mask.
  Verify: bash control-plane/test.sh

- **AC3.** The test keeps its bite unchanged: one resume prompt frame carries
  both correction texts in order (`first queued correction` before
  `second queued correction`), each correction text occurs exactly once across
  the recorded frames, every carried correction closes `injected` on the
  resume turn's witness, and the resume prompt carries no serialized
  `{"jsonrpc"` wire text. A mutation that drops either queued correction from
  the resume prompt, or emits a duplicate prompt frame for a correction, fails
  the test; the exact mutation and failing output are recorded in Validation.
  No assertion is weakened.
  Verify: bash control-plane/test.sh

- **AC4.** [process] Repeat proof: `cd control-plane && go test -count=20 -run
  '^TestCDT885ResumeACPCarriesQueuedCorrectionsWithoutDuplicate$' ./chief/`
  passes 20/20; the same 20-run command passes 20/20 under two-CPU contention
  (8 busy loops pinned to CPUs 0,1, where the pre-fix test failed 2 of 3 runs);
  and `bash control-plane/test.sh` (Go lane `go test ./... -count=1` at the
  default `-p`) exits 0.

- **AC5.** [process] CI stays green: the `control-plane` job (`go build ./... &&
  go vet ./... && go test ./...` in the G-02 golang image) passes on the push
  with no rerun needed.

- **AC6.** [process] Shipped as one patch with `/release`, subject ending
  `(CDT-919)`; no run journal, `.db` file, render, or file whose name is shell
  or SQL text is committed; no new Linear projects or tickets; decision-card
  provenance: a card recording an answer the driver relayed as a correction
  uses actor `claude-opus-driver` and `decided_by: operator`, a gate autopilot
  passes stays `decided_by: auto`, and no card uses `decided_by: user`.

- **AC7.** Scope is the target test and its helpers plus the proven supervisor
  bug fix and its regression test: the diff touches
  `control-plane/chief/cdt885_resume_integration_test.go`, the required Chief
  test helpers, `control-plane/agent/agent.go`, and
  `control-plane/agent/suspend_test.go`. The driver approved this wider scope
  after the suspended-exit product bug was proven. No assertion weakened; no
  skip, delete, or flaky marker; no UI change, so no render review.

- **AC8.** The supervisor finishes the suspended unload when a journal write
  loses the lease after `SuspendClose`: `runnerExit` removes the run's
  pid/steer files and returns nil when `closeOpenSteers` returns
  `journal.ErrNoLease`; the `supervise` boundary handles the same error from a
  delivery leg by re-reading the suspended state with the original token and
  park position, stopping the runner, removing the files, and returning nil.
  An adopted loop-leg runner is stopped before its error path can detach the
  shim connection. No terminal row or queued-correction close is written; the
  state stays `suspended` and the correction remains pending for resume.
  Verify: bash control-plane/test.sh

- **AC9.** [process] Contention regression proof: with the product fix
  temporarily removed, `TestRunnerExitSuspendedQueuedSteerRemovesRunFiles`
  fails all 20 runs and the existing CDT-885 resume test fails 4 of 20 runs
  under two-CPU contention (8 busy loops pinned to CPUs 0,1), with
  `journal: no lease row` / `run never unloaded: state=suspended ready=true`.
  With the final fix both tests pass 20/20 under the same contention and pass
  the normal count-20 proofs; exact commands and outputs are in Validation.

### CDT-955

- **AC1.** Root cause named with the racing line: the inert-host test
  (`TestSuperviseParkedRunWritesNoCancelFrameForAHostWithNoProvenSeam`,
  `control-plane/agent/cdt882_test.go`) waits only for the `window` marker
  (lines 508-510) and then requires the second tool call's `mutation` marker to
  exist (lines 519-520), while `probedScript` (lines 255-256) creates `window`
  before invoking `run2` (line 245: `send <second>; : > <mutation>`), so under
  load the test goroutine observes `window` before `run2` writes `mutation` and
  fails `cdt882_test.go:520: the inert host's session never ran its second
  call, want the control shape` at ~7 s (2 s init sleep + 5 s window). The test
  waits on the event it asserts instead: the second tool call's `mutation`
  marker landing after the window closed with no cancel, with a fail bound
  scaled for runtime load (the CDT-919 load-bound shape, `/proc/loadavg` and
  `GOMAXPROCS`), no fixed 15 s `waitsFor` deadline remaining on this test's
  path, and no retry mask. All assertions stand unchanged: zero cancel frames,
  zero frames sent to the inert transport, the host pid alive, the park state
  `halted:workflow_halt`; no test skipped, deleted, or marked flaky. Pre-fix
  scope-time evidence (2026-12-28, go1.27.5):
  `cd control-plane && taskset -c 0,1 go test -count=5 -run
  '^TestSuperviseParkedRunWritesNoCancelFrameForAHostWithNoProvenSeam$' ./agent/`
  with eight pinned `yes` loops → 1/5 FAIL at `cdt882_test.go:520` (`7.18s`);
  unloaded `-count=1` passes (`7.08s`). The root cause and the racing lines are
  recorded in the ticket comment.
  Verify: bash control-plane/test.sh

- **AC2.** [process] Repeat + contention proof: `cd control-plane && go test
  -count=50 -run
  '^TestSuperviseParkedRunWritesNoCancelFrameForAHostWithNoProvenSeam$'
  ./agent/` passes 50/50 while a second `go test ./... -count=1` runs in
  parallel in `control-plane/`; the pre-fix failure rate under the same load
  method and the post-fix command output are recorded in the ticket comment and
  Validation; `bash control-plane/test.sh` exits 0.

- **AC3.** Scope and no-behavior-change guard: the allowed helper/doc scope is
  `control-plane/internal/testutil/` (`LoadBound`),
  `control-plane/agent/agent_test.go` (`waitsForWithin`, with `waitsFor`
  calling it on `waitsForDeadline`),
  `control-plane/chief/cdt860_s118_test.go`, and
  `control-plane/agent/cdt882_test.go`, together with this spec and the CDT-955
  plan. `probedScript` remains unchanged. The sibling `probedCancelProof` tests —
  `TestSuperviseParkedRunCancelsTheClaudeCodeTurnOfTheProductionSession` and
  `TestSuperviseParkedRunCancelsTheOmpTurnOfTheProductionSession` — and every
  other test in `control-plane/agent` keep their assertions and pass unchanged.
  No product code changes unless a product bug is proven (a cancel frame
  written, a missed halt state); if proven, fix the product, add a deterministic
  pin, and name the product bug in the release note. Any other flaky test found
  in `control-plane/agent` is listed in a ticket comment, not fixed here. No
  assertion weakened, no test skipped, deleted, or marked flaky, no retry mask,
  and no fixed deadline raised.
  Verify: bash control-plane/test.sh

- **AC4.** [process] CI stays green: the `control-plane` job (`go build ./... &&
  go vet ./... && go test ./...` in the G-02 golang image) passes on the push
  with no rerun.

- **AC5.** [process] Shipped as one patch with `/release`, subject ending
  `(CDT-955)`; no run journal, `.db` file, render, or file whose name is shell
  or SQL text is committed; no new Linear projects or tickets; decision-card
  provenance: a card recording an answer the driver relayed as a correction
  uses actor `claude-opus-driver` and `decided_by: operator`, a gate autopilot
  passes stays `decided_by: auto`, and no card uses `decided_by: user`.

### CDT-851

- **AC1.** Root cause and wait fix in `TestSignalReachesTheRunner`
  (`control-plane/shim/shim_test.go`): the test already gates the signal on the
  runner's `ready` marker (the shell's `TERM` trap is installed before
  `c.Signal(syscall.SIGTERM)` is sent), so the flake is the fixed 5 s
  wall-clock deadline, not a signal-before-handler race. Both fixed 5 s polls in
  this test — the `ready`-marker poll and the `term`-marker poll — use the
  CDT-955 load-scaled fail bound `testutil.LoadBound(5*time.Second)` and
  last-marker diagnostics: CDT-955's `waitsForWithin` helper is hoisted into
  `control-plane/internal/testutil` as `WaitsForWithin` and reused (with
  `control-plane/agent/agent_test.go` `waitsForWithin` delegating to it), so no
  second load-bound or wait helper is written. On timeout the failure names the
  last observed `ready` and `term` marker states and the runner status; no
  fixed 5 s deadline remains in this test; no retry mask, skip, delete, or flaky
  marker.
  Verify: bash control-plane/test.sh

- **AC2.** The test still proves the runner really sees SIGTERM: `term` is
  written only by the runner shell's own `trap 'touch <marker>; exit 0' TERM`
  handler, the test asserts `term` exists only after `c.Signal(syscall.SIGTERM)`
  succeeds, and a missing marker fails with the AC1 diagnostics; the
  trap-installed `ready` gate and every existing assertion stand unchanged. The
  sibling tests in `control-plane/shim` (`TestGapBufferReplaysBeforeLiveOutput`,
  `TestStreamDetachRearmsTheGapAtOnce`,
  `TestStopEndsTheRunnerAndRemovesTheSocket`, and every other) keep their
  assertions and pass unchanged. Product code (`control-plane/shim/*.go`) is
  unchanged unless a product bug is proven; if proven, fix the product, add a
  deterministic pin, and name the product bug in the release note.
  Verify: bash control-plane/test.sh

- **AC3.** [process] Load proof: `cd control-plane && go test -count=20 -run
  '^TestSignalReachesTheRunner$' ./shim/` passes with zero failures while eight
  copies of that command run concurrently (eight-way parallel load, 160 runs
  total); the exact command and pass count are recorded in the ticket comment
  and § Validation; `bash control-plane/test.sh` exits 0.

- **AC4.** Scope: the diff changes `control-plane/shim/shim_test.go`,
  `control-plane/internal/testutil/` (the hoisted `WaitsForWithin` helper only —
  `LoadBound` unchanged), and `control-plane/agent/agent_test.go` (`waitsForWithin`
  delegating to `testutil.WaitsForWithin`, no behavior change), plus this spec
  and the CDT-851 plan. No product code unless a product bug is proven; any
  other flaky test found is listed in a ticket comment, not fixed here.
  Verify: bash control-plane/test.sh

- **AC5.** [process] CI stays green: the `control-plane` job (`go build ./...
  && go vet ./... && go test ./...` in the G-02 golang image) passes on the push
  with no rerun; no test is skipped without a named reason.

- **AC6.** [process] Shipped as one patch with `/release`, subject ending
  `(CDT-851)`; no run journal, `.db` file, render, or file whose name is shell
  or SQL text is committed; no new Linear projects or tickets; decision-card
  provenance: a card recording an answer the driver relayed as a correction
  uses actor `claude-opus-driver` and `decided_by: operator`, a gate autopilot
  passes stays `decided_by: auto`, and no card uses `decided_by: user`.

## Scope notes

- Scope is the named flaky tests plus any other test in `control-plane/` that fails for the same root cause (operator answer 1). No new Linear projects or tickets.
- AC4 carries the long-`TMPDIR` run at the council's length (operator answer 2); the council recipe sets `TMPDIR` to `mktemp -d "$CACHE_DIR/verify.XXXXXX"`, measured 43 bytes here.
- Measured socket-fixture population that binds a unix socket: `agent/suspend_test.go`, `agent/shim_test.go`, `shim/cdt874_test.go`, `shim/shim_test.go`, `chief/cdt874_c5_test.go`, `chief/shim_test.go`, `cmd/chiefd/*_test.go`. The sweep also covers every test whose `DEVTEAM_MROOT` temp root feeds `shim.SocketPath`.
- Non-goals: no production behavior change outside the proven suspended-lease cleanup, no rise of any readiness timeout or deadline, no bind/dial retry mask, no new tickets or projects.
- Follow-ups found at scope time: none.
- CDT-891 scope-time evidence (2026-12-21): the 2026-12-21 CDT-859 ship-gate council ran on `feat/CDT-859` commit `9fe6f391`, whose merge base with master is `faabb856` (v2.10.11) and which does not contain CDT-866 (no `control-plane/internal/testutil/sockroot.go` on `9fe6f391`). Its logs show `t.TempDir()` socket paths under `/tmp/council-cache-XFAUiwx4/verify.*` (`.../TestCdt874ShimIdle.../001/shim.sock`) and `bind: invalid argument` — the long-`TMPDIR` root cause CDT-866 fixed. On master `07f34930` (with CDT-866) one full-suite run under council-length `TMPDIR` exited 0 (430.8 s).
- CDT-891 root cause on master (2026-12-21): under CPU saturation (48 busy loops on 32 cores), the two shim idle tests fail 2/30 runs with `status idle = false, want true` at `cdt874_test.go:129,157,173`. `server.write` calls `s.idle.clear()` after `io.WriteString(s.stdin, data)`; a runner reply frame decoded by the stdout pump while the handler is preempted is wiped by that clear. The two agent tests passed 20/20 under 40 busy loops; their wall-clock wait is `startShimServe`'s 10 s readiness poll.
- CDT-891 AC1 runs the five full-suite runs under the ship-gate's council-length `TMPDIR` so the gate environment is pinned: the pre-CDT-866 tree passes `bash control-plane/test.sh` five times under the default `TMPDIR` yet fails every ship gate.
- CDT-891 non-goals: no skipped, deleted, or flaky-marked tests; no timeout raised. Production changes are the two the work needed, no more: the shim write-clear ordering fix (`shim/shim.go` + `shim/idle.go`, AC2) and the QA-bounce cancellation-leg release in `agent/agent.go` — `Agent.releaseLoopCancel`, so a supervision leg whose cause is the closed context releases the way the loop's own `ctx.Done` case releases (SPEC-044 M8, CDT-829 AC6, CDT-840 AC1). The QA-bounce chief fixture pins (`chief/cdt872_test.go`, `chief/readcost_test.go`) are test-only.
- CDT-891 QA-bounce 1 scope extension (2026-12-22, `4e44b7a0`): the AC1 gate hit a pre-existing flake outside the four tests — `TestRecoveryStartedShimRidesTheUpgrade` (`cmd/chiefd`), rooted in agent supervision: chiefd's SIGTERM closes the supervision context on the same instant the loop's poll tick is ready, the leg woken on the tick meets `context.Canceled` on its first journal write, and that leg's road stopped the runner the restart had just adopted. Fixed by `Agent.releaseLoopCancel`, pinned by `TestACancelledLegReleaseLeavesTheAdoptedRunnerRiding`. The same gate then hit two pre-existing wall-clock fixtures in `control-plane/chief`, pinned to the Chief clock seam the suite already uses. Both classes are in scope by the note above ("any other test in `control-plane/` that fails for the same root cause"); evidence in § Validation.
- CDT-891 follow-ups found at scope time: none.
- CDT-893 scope (operator answers, 2026-12-22): test code only under `control-plane/`; no product-code change, no CI workflow change to run as non-root, and no skip-when-root branch. Release is a patch via `/release`. Foreign ship-gate failures in tests this diff does not touch (`TestSuspendBlockers*` in `control-plane/agent`, `TestCdt874ShimIdle*` in `control-plane/shim`, CDT-891) are named and not fixed here. Never commit journals, `.db` files, renders, or files named after shell commands.
- CDT-893 scope-time evidence (2026-12-22, worktree base `edfcef8b`, go1.27.5, UID 0 via `unshare -r`): `go test ./chief/ -run '^(TestAcknowledgeWithAnUnwritableRecordAnswersAnError|TestAcknowledgeWithAnUnreadableRecordKeepsPaging)$' -count=1 -v` → `TestAcknowledgeWithAnUnwritableRecordAnswersAnError` FAIL `cdt888_ack_test.go:376: the verb answered 202 {"acknowledged":[3],"run_id":"CDT-888-ack-ro"} on a record it cannot write, want an error`; `TestAcknowledgeWithAnUnreadableRecordKeepsPaging` PASS vacuously (root reads through `0o000`, and the record's hardcoded `correction_seq: 1` never matches the fixture's failed seq 3). `TestOutputTailBoundedAndReadOnly` PASSes under UID 0 with its `0o444` chmod.
- CDT-893 audit population (2026-12-22, `grep -rnE 'Chmod\(|0o444|0o555|0o000' control-plane/ --include='*.go'`): test sites `control-plane/chief/cdt888_ack_test.go:367,402` (fixed by AC1/AC3), `control-plane/chief/output_test.go:415` (0o444 read-only fixture; chmod removed by AC4), `control-plane/chief/subagents_test.go:30` (`WriteFile(..., 0o444)` fixture meta, not a failure mechanism, unchanged); product site `control-plane/shim/proto.go:218,244` (out of scope). No `0o555` matches.
- CDT-893 environment note (2026-12-22): the Docker CLI is at `/home/devteam/bin/docker` (not on the default `PATH`; `docker version` reports a rootless server, 29.10.2), so AC5's image run uses that absolute path (or an equivalent PATH entry). `unshare -r` yields UID 0 for the same Go command if the image pull is unavailable, but AC5 names the CI image run.
- CDT-893 follow-ups found at scope time: none.
- CDT-913 spec choice (2026-12-24): the ticket names `SPEC-051` beside this spec;
  the ACs land in SPEC-060 because both failures are gate-environment
  hermeticity (a live test's runtime uid mapping and a lane reading a render
  dir left by an earlier run), not name/cleanup concurrency. SPEC-051's M1–M4
  (unique names, cleanup by name, concurrency proof) stay untouched.
- CDT-913 scope (operator answer): these four tests and their preconditions
  only; CDT-911 owns `TestChiefdShutdownJournalsNoRunEvent`. The uid mapping
  cause is fixed rather than skipped (the run box's rootless daemon is the
  sanctioned runtime, so the runner must write host-owned bind mounts there);
  a skip only covers a genuinely absent precondition and must name it. No
  assertion is weakened; no UI renders for review; never Read a PNG.
- CDT-913 render-set alternative rejected: reading a committed PNG fixture for
  AC9 conflicts with AC5's "no render committed"; the lane renders its own set
  into a lane-owned temp dir, sharing the capture loop in `test-shots-lib.sh`.
- CDT-913 scope-time evidence (2026-12-24, worktree base `87822a0a`, UID 2000,
  go1.27.5, `/home/devteam/bin/docker` against
  `unix:///run/user/2000/docker.sock`, server 29.10.2 rootless):
  `TestContainerStateCrossesTheRWStateMountsLive` fails
  (`crossed state: open /tmp/TestContainerStateCrossesTheRWStateMountsLive…/002/.claude/state-mount-state.txt.crossed: no such file or directory`);
  inside a container the host-owned bind mount shows `uid=0`, and
  `setpriv --reuid=2000 --regid=2000` cannot create a file in a host-owned
  `0700` dir (`Permission denied`), while `SU=$(stat -c %u .)` resolves to
  `0` and writes land owned by host uid 2000; `TMPDIR=$(mktemp -d /tmp/verify.XXXXXX) bash control-plane/cmd/chiefd/web/test-chief-design-system.sh`
  exits 1 (`234 row(s) pass, 1 fail`: `AC9 the render set … after holds the
  after-set absent — the capture runs in …/test-chief-shell.sh`), while the
  operator shell with `/tmp/CDT-890-renders` present passes.
- CDT-913 AC3 scope-time note (2026-12-25): the baseline-difference row has one
  documented unchanged-tree case. When the painted web tree is identical to
  `$BASE` under the `control-plane/cmd/chiefd/web` pathspec (excluding the
  non-painting `test-*.sh` harness and `css-lint.awk`), the row passes with the
  named reason `the web tree is unchanged at $BASE`; this is a named no-op
  comparison with the assertion left enabled. When any painted file differs,
  both lanes use the shared `SHOT_DIFF_SET` affected-frame manifest: every
  declared after/before pair must differ, while frames outside that manifest
  may remain identical. An empty manifest fails closed. Every other render
  assertion remains unchanged.
- CDT-913 follow-ups found at scope time: none.
- CDT-911 spec choice (2026-12-25): the ACs land in SPEC-060 — the failure is
  test-environment non-hermeticity (a child chiefd reading the host model
  config and probing a live model server), this spec already assigns
  `TestChiefdShutdownJournalsNoRunEvent` to CDT-911, and SPEC-044 M8/AC15
  remains the shutdown contract under test without amendment.
- CDT-911 scope (operator answer): this test and the shutdown path it checks
  only; no UI work or renders. The cause is in the test's inherited host
  `HOME`, not in chiefd's shutdown code: the failing row is the watch's
  startup pass, and a probe cancelled mid-flight by SIGTERM journaled no row in
  4/4 runs. If implementation proves an event journaled after shutdown, fix the
  product shutdown code and name it in the release note.
- CDT-911 root cause (2026-12-25): `Watch` runs its passes before waiting on its
  ticker, so the first pass runs immediately at chiefd startup; `ScanModelOutage`
  resolves `sonnet` through `modelServerBase` (`$HOME/.grok/config.toml` on the
  run box maps `sonnet` to `http://studio.4283929.xyz:9236/v1`) and probes
  `<origin>/health`; a locked answer lands `repair` `target: recovery:model_outage`
  while the test's `before` snapshot predates the child, so the startup row is
  read as a shutdown write.
- CDT-911 follow-ups found at scope time: none.
- CDT-919 spec choice (2026-12-27): the ACs land in SPEC-060 (test hermeticity
  under load and the proven suspended-lease cleanup bug) and leave SPEC-066
  `### CDT-885` AC6 as the behavior contract under test without amendment.
- CDT-919 scope (DRIVER-RULING-919-SCOPE-1): retain the drafted event wait and
  load-scaled bounds, and fix the proven product bug in `control-plane/agent`.
  The fixed bounds were load-sensitive; the product root cause is a journal
  write after `SuspendClose` releases the lease, which returns
  `journal.ErrNoLease` before the supervisor removes the pid/steer records.
  The final change covers both `runnerExit` and delivery-leg exits at the
  supervision boundary. No UI work or renders.
- CDT-919 product evidence (2026-12-27, worktree base `65dd079c`, go1.27.5):
  the original fixed 10 s poll failed under two-CPU contention with
  `run never unloaded: state=suspended ready=true`. Instrumentation then proved
  that `SuspendClose` had released the lease while a delivery leg was still
  writing: `deliverPremise` returned `journal: no lease row`, the supervision
  returned that error, and the pid record remained. `runnerExit` has the same
  missing-lease window through `closeOpenSteers`; the final regression covers
  both paths.
- CDT-919 follow-ups found at scope time: none.
- CDT-955 scope (operator answers, 2026-12-28; TL copy-extract rework): the allowed helper/doc scope is `control-plane/internal/testutil/`, `control-plane/agent/agent_test.go`, `control-plane/chief/cdt860_s118_test.go`, and `control-plane/agent/cdt882_test.go`, plus this spec and the external CDT-955 plan. The `cdtTestLoadBound` compatibility alias in `control-plane/chief/cdt860_s118_test.go` keeps untouched Chief fixtures compiling; sibling tests keep their assertions and pass unchanged. Any other flaky test found in `control-plane/agent` is listed in a ticket comment, not fixed here. Release is a patch via `/release`.
- CDT-955 scope-time evidence (2026-12-28, worktree base `104902f8` v2.10.52, go1.27.5): unloaded `cd control-plane && go test -count=1 -run '^TestSuperviseParkedRunWritesNoCancelFrameForAHostWithNoProvenSeam$' ./agent/` → PASS (`7.08s`). Under two-CPU contention (`taskset -c 0,1` with eight pinned `yes` loops) the same test `-count=5` → 1/5 FAIL at `cdt882_test.go:520` with `the inert host's session never ran its second call, want the control shape` (`7.18s`). Root cause: the test waits only on `p["window"]` (`cdt882_test.go:508-510`) then requires `p["mutation"]` (`cdt882_test.go:519-520`), while `probedScript` writes `window` (`cdt882_test.go:255-256`) before `run2` (`cdt882_test.go:245`) creates `mutation`; the CI failure at `7.02s` (2 s init sleep + 5 s window) matches this race. No cancel frame was written and no product state change was missed: no product bug at scope time. No other flaky test in `control-plane/agent` found at scope time.
- CDT-955 follow-ups found at scope time: none.

## MUST

- Every unix-socket fixture under `control-plane/**` MUST bind a path under the 108-byte `sockaddr_un` limit for any `$TMPDIR` length; no fixture may rely on `t.TempDir()`'s path length.
- The shipped-leg tick proof MUST count only the poll evaluation that observed the fresh ended turn and MUST NOT compare wall-clock stamps.
- No fix may raise a readiness timeout or deadline or add a bind/dial retry mask.
- A successful stdin write MUST clear the shim's idle reading before any runner stdout frame emitted in response is decoded; a fresh response frame MUST NOT be overwritten by the write's clear.
- The four CDT-891 tests MUST wait on events (frame delivered, write reply returned, replay delivered, stream slot released, shim ready or ended); no wall-clock readiness or poll deadline MAY be used.
- No CDT-891 fix may raise a timeout or deadline, or skip, delete, or mark flaky any of the four tests.
- No `control-plane/**/*_test.go` file MAY rely on `os.Chmod` or file-mode permission bits to make a write or read fail; failure fixtures MUST use a root-proof path shape (a directory at the record path or equivalent) that fails under UID 0 as well as any other UID.
- The container runner MUST resolve the session uid inside the container from the owner of the mounted host path (or an equivalent mapping landing on the host node uid under rootful and rootless daemons), so a session writes host-owned bind mounts on the rootless run box; the argv guard and mount set stay unchanged.
- A live container test with a missing precondition MUST skip with a named reason; no live-test assertion may be weakened, and no test deleted or marked flaky.
- The design-system lane's AC9 render-set rows MUST NOT depend on a render directory left by an earlier run; the lane MUST render its own set into a lane-owned directory through the shared capture path, or SKIP with the missing renderer named. No PNG MAY be committed.
- When the painted web tree differs from the baseline, both render lanes MUST use the shared `SHOT_DIFF_SET` affected-frame manifest: every declared after/before pair MUST differ, and an empty manifest MUST fail closed. Frames outside the manifest MAY remain byte-identical; the unchanged-tree named pass applies only when the painted tree is identical.
- The `cmd/chiefd` shutdown test's child chiefd MUST run with an isolated fixture `HOME` (no host `.grok` model config), so its startup watch passes make no live model-server probe and journal no unrelated row; the shutdown assertions MUST stay unchanged.
- No CDT-911 fix may add a retry or longer sleep, raise a timeout, skip, delete, or mark flaky the test, or weaken an assertion.
- The CDT-885 resume integration test MUST wait for the suspended run's unload on the unload event (the fake seam's supervision-end signal, or an equivalent event landing after the supervisor stopped the runner and removed the pid record), not a fixed short poll; any residual poll bound MUST scale with the suite's load.
- No fixed short wall-clock bound (1 s, 10 s, 12 s, 20 s) MAY remain on the CDT-885 resume test's path; its phase, queue, answer, and start bounds MUST scale with the suite's load or wait on their event.
- The CDT-885 resume test MUST keep its assertions (one ordered resume prompt carrying both corrections, each text once, each correction `injected`, no serialized wire frame); a mutation dropping or duplicating a queued correction MUST fail it.
- After `SuspendClose` releases the lease, the supervisor MUST finish the suspended unload when a delivery or runner-exit write returns `journal.ErrNoLease`: remove the pid/steer records, return nil, and leave the queued correction pending for resume.
- The CDT-882 inert-host test MUST wait on the event it asserts (the second tool call's `mutation` marker landing after the window closed with no cancel) and MUST NOT read the mutation outcome after only the `window` marker; any residual wait bound MUST scale with runtime load, and no assertion, skip, delete, retry, or flaky marker may weaken it.

## Test

- `TMPDIR=/tmp/council-cache-ABCDEFGH/verify.ABCDEFGH bash control-plane/test.sh` — green with a council-length `TMPDIR`.
- `bash control-plane/test.sh` — green with the default `TMPDIR`.
- `cd control-plane && go test ./agent/ -run TestSuperviseShippedLegWaitsForThePushAndTheCurrentTurnEnd -count=50` — exactly one tick every run.
- `TMPDIR=/tmp/council-cache-ABCDEFGH/verify.ABCDEFGH bash control-plane/test.sh` three times while a second test suite runs in parallel.
- `TMPDIR=/tmp/council-cache-ABCDEFGH/verify.ABCDEFGH bash control-plane/test.sh` five times in sequence, each exit 0.
- `cd control-plane && go test ./shim/ -run 'TestCdt874ShimIdle|TestCdt874IdleReading' -count=30` under CPU saturation (e.g. 48 busy loops) — zero failures.
- `cd control-plane && go test ./agent/ -run 'TestSuspendBlockers' -count=20` under CPU saturation — zero failures.
- Mutation runs: one per group (agent blockers report; shim idle write-clear ordering or turn-end arm), each failing test recorded in Validation.
- `docker run --rm -v "$PWD:/src:ro" -w /src/control-plane ... golang:1.27-bookworm sh -c 'apt-get update -qq && apt-get install -y -qq jq && go build ./... && go vet ./... && go test ./...'` with no `--user` (UID 0) — the CI control-plane step; every package `ok`.
- Under UID 0 (`unshare -r` or the image): `go test ./chief/ -run 'TestAcknowledgeWithAnUnwritableRecordAnswersAnError|TestAcknowledgeWithAnUnreadableRecordKeepsPaging' -count=1 -v` — both pass; pre-fix the unwritable test fails with 202.
- `PATH=/home/devteam/bin:$PATH DOCKER_HOST=unix:///run/user/2000/docker.sock bash control-plane/test.sh` — exit 0 on the run box (rootless Docker), with the three live container tests running (not skipped).
- `cd control-plane && PATH=/home/devteam/bin:$PATH DOCKER_HOST=unix:///run/user/2000/docker.sock go test ./... -count=1` — exit 0.
- `cd control-plane && PATH=/home/devteam/bin:$PATH DOCKER_HOST=unix:///run/user/2000/docker.sock go test ./agent -run 'TestContainer(StateCrossesTheRWStateMountsLive|RunnerStartSteersAndStopsLive|ResumeSurvivesDeathOverTheMountedPathsLive)$' -count=1 -v` — three PASS.
- `d=$(mktemp -d /tmp/verify.XXXXXX) && TMPDIR="$d" bash control-plane/cmd/chiefd/web/test-chief-design-system.sh` — exit 0; the lane renders its own set, no `/tmp/CDT-890-renders` needed.
- `cd control-plane && go test ./cmd/chiefd -run 'TestChiefdShutdownJournalsNoRunEvent$' -count=20` — 20/20 pass, with and without `-race`.
- `cd control-plane && go test ./... -p 8 -count=1` — exit 0 under parallel package load, the named test passing.
- `bash control-plane/test.sh` — exit 0 (the ship-gate Go lane).
- `cd control-plane && go test -count=20 -run '^TestCDT885ResumeACPCarriesQueuedCorrectionsWithoutDuplicate$' ./chief/` — 20/20 pass.
- `for i in $(seq 1 8); do (taskset -c 0,1 yes > /dev/null &); done; taskset -c 0,1 go test -count=20 -run '^TestCDT885ResumeACPCarriesQueuedCorrectionsWithoutDuplicate$' ./chief/` — 20/20 pass under two-CPU contention (pre-fix: 2/3 fail at line 81).
- Mutation runs for the CDT-885 resume test: one dropping a queued correction from the resume prompt and one emitting a duplicate prompt frame each fail the test; exact mutations and failing output recorded in Validation.
- `bash control-plane/test.sh` — exit 0 (Go lane `go test ./... -count=1` at the default `-p`).
- `cd control-plane && go test -count=50 -run '^TestSuperviseParkedRunWritesNoCancelFrameForAHostWithNoProvenSeam$' ./agent/` — 50/50 pass while a second `go test ./... -count=1` runs in parallel in `control-plane/`.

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
- CDT-893 implementation-time (2026-12-22, `feat/CDT-893` at `676b8c93`, worktree base `8cae0e6f`)
  — the AC5 root proof, the exact `.github/workflows/smoke.yml` control-plane step run from the
  worktree root with the rootless Docker CLI at `/home/devteam/bin/docker` (not on the default
  `PATH`) and no `--user`, so the suite runs as UID 0 (the same image answers `id -u` = 0):
  `PATH=/home/devteam/bin:$PATH docker run --rm -v "$PWD:/src:ro" -w /src/control-plane`
  `-e GOCACHE=/tmp/gocache -e GOMODCACHE=/tmp/gomodcache -e GOFLAGS=-buildvcs=false`
  `-e DEVTEAM_RUNNER=native`
  `golang:1.27-bookworm@sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea`
  `sh -c 'apt-get update -qq && apt-get install -y -qq jq && go build ./... && go vet ./... && go test ./...'`
  → **exit 0**; `go build` and `go vet` silent; 16 packages `ok`, zero `FAIL` — agent 149.301s,
  chief 218.941s, shim 319.367s, cmd/chiefd 55.256s, killtest 83.678s, cmd/journalctl 1.511s,
  cmd/node-agent 0.228s, hostadapter 6.072s, hostwire 0.002s, internal/testutil 0.012s,
  journal 3.863s, lifecycle 0.068s, queue 6.241s, reconcile 3.878s, run 4.681s, spool 0.086s.
  Foreign failures AC5 names: **none observed** — `TestSuspendBlockers*` (`agent`) and
  `TestCdt874ShimIdle*` (`shim`) passed in this run (CDT-891's fixes are in the base `edfcef8b`).
- CDT-893 AC1/AC3 focused proof, both UIDs. Under UID 0 in the CI image — `go test ./chief/`
  `-run '^(TestAcknowledgeWithAnUnwritableRecordAnswersAnError|TestAcknowledgeWithAnUnreadableRecordKeepsPaging|TestOutputTailBoundedAndReadOnly)$'`
  `-count=2 -v` → all three PASS on both iterations, `ok … control-plane/chief 0.983s`, exit 0.
  Under the non-root devteam UID (2000, go1.27.5, same `-run` list, `-count=1`) → all three PASS;
  `gofmt -l` clean and `go vet ./chief/` clean. Red before the fix under UID 0 (`unshare -r`,
  go1.27.5): `cdt888_ack_test.go:376: the verb answered 202 {"acknowledged":[3],"run_id":`
  `"CDT-888-ack-ro"} on a record it cannot write, want an error`, with
  `TestAcknowledgeWithAnUnreadableRecordKeepsPaging` PASS (vacuous — root reads the `0o000` file).
  The fix puts a directory at the record path (`os.MkdirAll(path, 0o755)`, so `appendJSONL`'s
  `OpenFile(path, O_CREATE|O_WRONLY|O_APPEND, 0o644)` fails `EISDIR` and `os.ReadFile` fails for
  every UID) behind a fail-fast probe that fails the test at once when the running UID can open the
  path for append or read it; the product assertions stand (non-2xx — 500 through
  `ErrCantWriteAckRecord`, the failed correction served unacknowledged, `needs_operator: true`), and
  the unreadable test gained the unacknowledged-correction assertion its hardcoded
  `correction_seq: 1` line never exercised (the fixture's failed pair is seq 3). No product code, no
  CI workflow change, no skip-when-root branch.
- CDT-893 AC4 audit, re-run after the fix: `grep -rnE 'Chmod\(|0o444|0o555|0o000' control-plane/`
  `--include='*.go'` → `chief/cdt888_ack_test.go:367,370,402,405` fixed by AC1/AC3 (now absent from
  the audit), `chief/output_test.go:415` chmod removed by AC4 (the `statOf` size/mode/mtime
  comparison is the read-only proof; the comment no longer claims a file the owner cannot write),
  `chief/subagents_test.go:30` unchanged (`WriteFile(…, 0o444)` fixture meta, not a failure
  mechanism), `shim/proto.go:218,244` product code (the shim's own socket dir at `0o700` and socket
  file at `0o600`) out of scope. No `0o555` and no `0o000` match remains, and no
  `control-plane/**/*_test.go` forces a read or write failure with a mode bit.
- CDT-913 scope-time evidence (2026-12-24, `87822a0a`, UID 2000, go1.27.5, rootless
  Docker 29.10.2 at `unix:///run/user/2000/docker.sock`):
  `PATH=/home/devteam/bin:$PATH DOCKER_HOST=unix:///run/user/2000/docker.sock go test ./agent -run '^TestContainerStateCrossesTheRWStateMountsLive$' -count=1 -v`
  → FAIL (22.55 s): `cp: cannot stat '/tmp/TestContainerStateCrossesTheRWStateMountsLive…/002/.claude/state-mount-state.txt': No such file or directory`,
  `container_state_test.go:66: crossed state: open …/state-mount-state.txt.crossed: no such file or directory`.
  Probe inside the pinned `debian:trixie-slim` image with a host-2000-owned bind mount:
  the mount's files read `uid=0` inside the container; `setpriv --reuid=2000 --regid=2000` fails
  `cannot create …/d/t: Permission denied` on a host `0700` dir; `SU=$(stat -c %u .)` reads `0`
  and the write it makes lands owned by host uid 2000. `/etc/subuid` and `/etc/subgid` hold
  `devteam:100000:65536`; the daemon reports `name=rootless`.
  `d=$(mktemp -d /tmp/verify.XXXXXX); TMPDIR="$d" bash control-plane/cmd/chiefd/web/test-chief-design-system.sh`
  → exit 1, `234 row(s) pass, 1 fail`: `AC9 the render set /tmp/verify.uwUsgQ/CDT-890-renders/after holds the after-set absent — the capture runs in …/test-chief-shell.sh FAIL`.
- CDT-911 scope-time evidence (2026-12-25, worktree base `80194bbd`, go1.27.5):
  `cd control-plane && go test ./cmd/chiefd -run 'TestChiefdShutdownJournalsNoRunEvent$' -count=10`
  → 9 FAIL (`main_test.go:313: journal rows went 2 → 3 across the shutdown, want no write`);
  the added row is a `repair` row with payload target `recovery:model_outage` and
  detail `http://studio.4283929.xyz:9236/health: the server is locked — …`, written
  by the first `Watch` pass (`/home/devteam/.grok/config.toml` maps
  `[model."sonnet"] base_url = "http://studio.4283929.xyz:9236/v1"`). Same test
  with an empty fixture `HOME` (no `~/.grok/config.toml`): `-count=20` → `ok`
  (1.812 s); `-count=20 -race` → `ok` (23.421 s). Probe cancelled mid-flight: a
  fixture `HOME` pointing `sonnet` at a slow test HTTP server, SIGTERM 50 ms after
  serving → 4/4 runs rows `2 → 2` (no row), so no shutdown-code write.
- CDT-919 adopted-runner hazard proof: before the cleanup-ordering fix, `cd control-plane && go test -count=1 -run '^TestSuperviseSuspendedContinueUnloadsAdoptedRunnerBeforeDetach$' ./agent/` → exit 1 with `the adopted runner was not stopped after its shim detached` and `the adopted runner detached before the parked unload`; after the fix the same command → exit 0 (`agent 0.351s`). The state/token/park check was assessed against same-run resume's live-pid refusal; new shell read loops carry EOF guards; supervisor cleanup waits are bounded.
- CDT-919 red before the final product fix (2026-12-27, product diff temporarily
  reverted and restored): direct `cd control-plane && taskset -c 0,1 go test
  -count=20 -run '^TestRunnerExitSuspendedQueuedSteerRemovesRunFiles$' ./agent/`
  → exit 1, all 20 iterations failed at `suspend_test.go:109` with
  `runnerExit: journal: no lease row for run: CDT-919-SUSPENDED-EXIT`
  (`FAIL ... 3.467s`). Existing CDT-885 `cd control-plane && taskset -c 0,1 go
  test -count=20 -run '^TestCDT885ResumeACPCarriesQueuedCorrectionsWithoutDuplicate$' ./chief/`
  → exit 1, 4/20 iterations failed at `cdt885_resume_integration_test.go:105`
  with `run never unloaded: state=suspended ready=true` (`FAIL ... 148.801s`).
- CDT-919 green after the final product fix: `cd control-plane && go test -count=20 -run '^TestRunnerExitSuspendedQueuedSteerRemovesRunFiles$' ./agent/` → `ok ... 1.638s`, exit 0; the same direct test under `taskset -c 0,1` with eight pinned `yes` loops → `ok ... 3.343s`, exit 0; `cd control-plane && go test -count=20 -run '^TestCDT885ResumeACPCarriesQueuedCorrectionsWithoutDuplicate$' ./chief/` → `ok ... 178.076s`, exit 0; the same CDT-885 test under the same contention → `ok ... 184.697s`, exit 0. The focused three-test command → `agent 0.287s`, `chief 9.181s`, exit 0.
- CDT-919 full suite after the final product fix: `bash control-plane/test.sh` → exit 0 in
  784.34s; Go `agent` 164.855s, `chief` 376.526s, and every shell lane passed.
- CDT-919 mutation proofs on the final tree: dropping the second correction in
  `control-plane/chief/actions.go` and running `cd control-plane && go test
  -count=1 -run '^TestCDT885ResumeACPCarriesQueuedCorrectionsWithoutDuplicate$'
  ./chief/` → exit 1 with `resume corrections never all injected` and the second
  correction's `no delivery within 4s` (`FAIL ... 49.158s`, `DROP_CORRECTION_MUTATION_EXIT=1`); emitting a duplicate
  continue frame in `control-plane/agent/prompt.go` with the same command → exit
  1 with `more than one resume prompt carries both corrections` and two identical
  id=2 prompts (`FAIL ... 9.212s`, `DUPLICATE_FRAME_MUTATION_EXIT=1`). Both mutations were reverted; `git diff --exit-code` on both sites → exit 0.

- CDT-921 integration (2026-12-27, rebased onto `a76e01f5` v2.10.48): `suspendedLeaseLoss` falls back to `m.RawState` when full replay fails; `TestCDT921SuspendedLeaseLossUsesRawState` pins the replay-damaged suspended cleanup; focused CDT-919 tests, CDT-921 run/journal/agent stop-suspend tests, and both 20/20 two-CPU contention proofs pass. Release-state all-suites gate on `6a2f03c9`: `bash tools/run-all-tests.sh --jobs 8` → 227 PASS, 0 FAIL, 0 TIMEOUT, 0 QUARANTINED, 2 SKIP; `control-plane/test.sh` rc 0 (`go test ./... -count=1` all packages ok; shell lanes pass).
- CDT-955 scope-time (2026-12-28, worktree base `104902f8`, go1.27.5): unloaded target `cd control-plane && go test -count=1 -run '^TestSuperviseParkedRunWritesNoCancelFrameForAHostWithNoProvenSeam$' ./agent/` → PASS `7.08s`; under two-CPU contention (`taskset -c 0,1` with eight pinned `yes` loops) `-count=5` → 1/5 FAIL at `cdt882_test.go:520` `the inert host's session never ran its second call, want the control shape` (`7.18s`). The 2 s init sleep + 5 s window matches the CI 7.02 s failure.

- CDT-955 pre-fix parallel-load measurement (base `104902f8`, full tree copy): `cd control-plane && go test -count=50 -run '^TestSuperviseParkedRunWritesNoCancelFrameForAHostWithNoProvenSeam$' ./agent/` while a second `go test ./... -count=1` ran in parallel in `control-plane/` → **1 FAIL / 50 runs = 1/50**, `TARGET_EXIT=1`; parallel full suite exited 0. Output:
  ```text
  --- FAIL: TestSuperviseParkedRunWritesNoCancelFrameForAHostWithNoProvenSeam (7.12s)
      cdt882_test.go:520: the inert host's session never ran its second call, want the control shape
  FAIL
  FAIL	github.com/cold-dark-void/claude-dev-team/control-plane/agent	354.591s
  TARGET_EXIT=1
  ```
- CDT-955 post-fix validation (2026-12-28): contention `cd control-plane && taskset -c 0,1 go test -count=5 -run '^TestSuperviseParkedRunWritesNoCancelFrameForAHostWithNoProvenSeam$' ./agent/` with eight pinned `yes` loops → `ok github.com/cold-dark-void/claude-dev-team/control-plane/agent 36.036s`, `POST_EXTRACTION_CONTENTION_EXIT=0`; parallel `cd control-plane && go test -count=50 -run '^TestSuperviseParkedRunWritesNoCancelFrameForAHostWithNoProvenSeam$' ./agent/` while `go test ./... -count=1` ran in parallel → target `ok github.com/cold-dark-void/claude-dev-team/control-plane/agent 354.447s`, `TARGET_EXIT=0 FULL_SUITE_EXIT=0`.

## Version History

| Date | Change |
|------|--------|
| 2026-12-20 | CDT-866: scoped — ACs confirmed and rewritten from the filed ticket plus the 2026-12-20 evidence; both root causes named (long-`TMPDIR` socket path over the 108-byte `sockaddr_un` limit; decoupled shipped-leg tick measurement); long-`TMPDIR` AC4 added per operator answer 2. |
| 2026-12-21 | CDT-891: scoped — ACs confirmed and rewritten from the filed ticket plus the 2026-12-21 evidence: the 2026-12-21 ship-gate failure was on `9fe6f391` (pre-CDT-866, `bind: invalid argument`); on master the shim idle tests expose a real `server.write` clear-after-write race (`status idle = false, want true`, 2/30 under CPU saturation) and the four tests still carry wall-clock readiness/poll deadlines. AC1 [process] runs the full suite five times under council-length `TMPDIR`; AC2 pins the write-clear ordering fix; AC3 replaces the deadlines with event waits; AC4 requires one mutation proof per group. |
| 2026-12-22 | CDT-893: scoped (light) — CI red since v2.10.16 because the `control-plane` job runs `go test ./...` as UID 0 in the G-02 image and `control-plane/chief/cdt888_ack_test.go:367` blocks the acknowledgment-record write with `os.Chmod(path, 0o444)`, which UID 0 writes through (reproduced under UID 0: `the verb answered 202 {"acknowledged":[3],"run_id":"CDT-888-ack-ro"} on a record it cannot write, want an error`). The companion `TestAcknowledgeWithAnUnreadableRecordKeepsPaging` (`0o000`) passes vacuously under UID 0. New `### CDT-893` AC1–AC6: the two ack tests make the record path a directory (root-proof `EISDIR`) with fail-fast probes and no chmod/mode bits (AC1/AC3); the tests keep the product assertions (error status not 2xx, unacknowledged correction, `needs_operator: true`, no product change) (AC2); the `control-plane/` sweep disposes every chmod/mode site, removes `TestOutputTailBoundedAndReadOnly`'s `0o444` chmod, limits the diff to `control-plane/` test files (AC4); the control-plane step passes as UID 0 in the same G-02 image with no `--user` (AC5, [process]); and one patch ships via `/release` with CI green on the release commit after push (AC6, [process]). |
| 2026-12-24 | CDT-913: scoped (light) — run-box gate failures on unmodified master (`442dc684`): (a) the three live container tests fail because the session prelude's `setpriv --reuid=2000 --regid=2000` lands on host subuid 102000 under the rootless daemon (container uid 0 = host uid 2000), so it cannot write the host-owned bind mounts; (b) `test-chief-design-system.sh` AC9 reads `${TMPDIR}/CDT-890-renders` left by an earlier capture and fails `absent` in a fresh council `TMPDIR`. New `### CDT-913` AC1–AC5: fix the session uid resolution to land on the host node uid under rootful and rootless daemons with a deterministic pin, live assertions unchanged and named-reason skips only (AC1); the design-system lane renders its own set through the shared `test-shots-lib.sh` capture loop into a lane-owned dir, skipping only with a named missing renderer (AC2); `bash control-plane/test.sh` and `go test ./... -count=1` exit 0 on the run box (AC3, [process]); diff scope is the uid mapping, the container tests, the design-system lane, and the shared capture path (AC4); one patch via `/release`, no journal/`.db`/render/SQL-named file committed (AC5, [process]). Spec choice: SPEC-060, not SPEC-051; committed render fixtures rejected. |
| 2026-12-25 | CDT-911: scoped (light) — `TestChiefdShutdownJournalsNoRunEvent` fails on the run box because the exec'd chiefd child inherits the host `HOME`, resolves `sonnet` through `$HOME/.grok/config.toml` to the live model server, and its first `Watch` pass journals `repair` `target: recovery:model_outage` when the server answers locked (9/10 runs `journal rows went 2 → 3`; passes 20/20 with empty fixture `HOME`, `-race` included). New `### CDT-911` AC1–AC6: the child runs with an isolated fixture `HOME` so no host model config read or live probe lands an unrelated row, assertions unchanged and no retry/sleep (AC1); 20 runs with and without `-race` (AC2); `go test ./... -p 8 -count=1` under parallel load (AC3, `Verify: bash control-plane/test.sh`); `bash control-plane/test.sh` exits 0 (AC4, [process]); scope is the test and shutdown path only, product change only if a shutdown event is proven (AC5); one patch via `/release` with no journal/`.db`/render/SQL-named file committed and decision-card provenance (AC6, [process]). Spec choice: SPEC-060; SPEC-044 M8/AC15 stays the contract under test. |
| 2026-12-27 | CDT-919: scoped (light), then widened by DRIVER-RULING-919-SCOPE-1 — the CDT-885 resume test's fixed unload poll and other short bounds were load-sensitive, and contention instrumentation proved a product bug: a journal write after `SuspendClose` returns `journal.ErrNoLease` before pid/steer cleanup. New AC1–AC9 retain the event wait/load scaling and mutation proof, require `runnerExit` plus supervision-boundary missing-lease cleanup with queued corrections preserved, and require direct and CDT-885 red/green count-20 contention proofs plus the full suite. Spec choice: SPEC-060; SPEC-066 `### CDT-885` AC6 stays the behavior contract. |
| 2026-12-27 | CDT-921 integration: rebased onto `a76e01f5` (v2.10.48); `suspendedLeaseLoss` now falls back to `m.RawState` when full replay fails. |
| 2026-12-28 | CDT-955: scoped (light) — `TestSuperviseParkedRunWritesNoCancelFrameForAHostWithNoProvenSeam` fails at `cdt882_test.go:520` under load because the test waits only on the `window` marker (`cdt882_test.go:508-510`) and then requires `mutation` (`cdt882_test.go:519-520`), while `probedScript` creates `window` (`cdt882_test.go:255-256`) before `run2` writes `mutation` (`cdt882_test.go:245`). Reproduced 1/5 under `taskset -c 0,1` + 8 pinned `yes` loops (7.18 s; unloaded 7.08 s PASS); no product bug. New `### CDT-955` AC1–AC5: wait on the mutation event with a load-scaled bound, keep all assertions (AC1); count-50 under competing load 50/50 (AC2, [process]); scope this test and no sibling behavior change (AC3); CI green (AC4, [process]); one patch via `/release` with decision-card provenance (AC5, [process]). |
