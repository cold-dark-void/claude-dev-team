# SPEC-061: Test-Server Lifecycle and Shim Scope Reclamation — No Leaked Chiefd, Fake-Host, or Loaded Scope

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-21

**Covers**: `control-plane/test.sh`, `control-plane/leak-test.sh` (new), `control-plane/cmd/chiefd/web/test-chief-*.sh`, `control-plane/agent/cdt883_ask_test.go`, `control-plane/chief/cdt883_chain_test.go`, the Go test helpers that start fake hosts via `agent.Native` / `Runner.Start`, `control-plane/shim/launcher.go`, `control-plane/shim/shim.go`, `control-plane/agent/shim.go`, `control-plane/chief/takeover.go` + `control-plane/chief/actions.go` (resume/takeover refusal reporting)

---

## Overview

On 2026-12-20 the driver suspended three runs for model-server maintenance. On
resume, CDT-866 and CDT-884-r2 could not start a runner: systemd refused
`Unit dev-team-shim-CDT-866-320276.scope was already loaded or has a fragment
file.` Old shim scopes were still active although the shim had exited; the
scopes held processes tests had started and never stopped — 61 test chiefd
servers named like `/tmp/chief-needs.XXXX/chiefd -addr 127.0.0.1:<port> -db
/tmp/chief-needs.XXXX/journal.db`, many under
`/tmp/council-cache-*/verify.*/`, spread over 8 run scopes (866:13, 872:3,
872-r2:1, 880:5, 882:6, 883:12, 884:18, 884-r2:3). Most of those runs had
finished. In the CDT-883 scope also 4 fake-host shells from the CDT-883 tests
(`sh -c read a; read b; read c; sed -n '4p' "$CDT883_TEST_TRANSCRIPT" ...`).
The CDT-866 scope had used 19.5 h CPU; box load 34. The driver stopped the 8
scopes by hand.

Cause, confirmed at scope time against the tree:

- **Shell lanes leak chiefd.** All six `control-plane/cmd/chiefd/web/test-chief-*.sh`
  lanes that start a live chiefd (`test-chief-chat-today.sh`,
  `test-chief-needs.sh`, `test-chief-run-detail.sh`, `test-chief-run-ticket.sh`,
  `test-chief-runs.sh`, `test-chief-shell.sh`) install only
  `trap 'rm -rf "$WORK"' EXIT INT TERM` or `trap "rm -rf '$WORK'" EXIT INT TERM`.
  `CHIEFD_PID` is killed and waited only on the success and start failure paths
  inside the served block; a failure, `die`, or signal between the spawn and
  that line leaves the chiefd running, and the trap deletes `$WORK` under it
  while leaving the process alive. The ship-gate council's verify step runs the
  same suite under `/tmp/council-cache-*`, so every council verify adds more.
- **Go tests leak fake hosts.** Fake-host scripts (`sleep 30`, the CDT-883
  `read` scripts in `control-plane/agent/cdt883_ask_test.go` and
  `control-plane/chief/cdt883_chain_test.go`) are started through
  `agent.Native.Start` / `Runner.Start`; tests that fail before reaching
  `Stop` register no `t.Cleanup`, and `nativeProcess.Stop` signals only the
  direct child, so grandchildren (`sleep`, `sh -c read …`) survive an orphaned
  shell. The CDT-883 fake host blocks on `read` while its stdin peer outlives
  the test.
- **A scope outlives its run.** `shim.Launcher.scopeName` is
  `<prefix>-<runID>-<launcher pid>`. A transient scope unloads only when every
  process in its cgroup exits, and the shim's exit kills nothing else in its
  scope; leftover test processes in the run's cgroup hold the scope loaded.
  When the same chiefd re-launches a suspended run (same run id, same pid) it
  reuses the same unit name, systemd refuses the already-loaded unit, and the
  takeover pass re-attempts the same launch on every tick without naming the
  leftover processes.

## Design decision

- **Every test cleans up on every exit path.** Each lane that starts a chiefd
  installs one cleanup trap (EXIT, INT, TERM, HUP) that kills the chiefd's
  process group and waits before removing `$WORK`. Each Go test that starts a
  chiefd or fake host registers a `t.Cleanup` that stops the run and kills the
  process group, so grandchildren do not survive; the CDT-883 fake-host scripts
  end on stdin EOF or are force-stopped by that cleanup.
- **The run's scope ends with the run.** When the run's shim exits — runner
  exit, stop, or supervisor teardown — it terminates every process still in its
  own scope cgroup, so the transient scope unloads instead of remaining loaded
  on leftover processes.
- **A loaded same-name scope is a clear refusal, not a silent loop.** Before a
  launch, the launcher reads the scope's own cgroup; if the same-name scope is
  still loaded, it returns a named refusal carrying the unit name and each
  leftover process (pid and argv). The resume error and the takeover report
  line carry that refusal, and the launch is not re-attempted within the same
  call.
- **A committed leak proof runs the suite and scans the residue.**
  `control-plane/leak-test.sh` runs `bash control-plane/test.sh` in its own
  process group, then asserts `pgrep -f 'chief-needs\..*/chiefd'` prints
  nothing and no process from the suite's process group remains; it also drives
  a lane's fail/signal trap path to prove cleanup runs there.

Considered and rejected:

- **A unique nonce in the scope name on every launch** — hides the loaded scope
  instead of reporting which processes are left; the operator still needs the
  report (AC3), and the root fix ends the scope with the run.
- **Killing a leftover same-name scope at launch** — out of scope; a scope left
  over from a finished run is ended by that run's shim exit, and a still-loaded
  scope at start/resume is reported, not silently cleared.
- **Signalling only the direct child on test stop** — leaves `sleep`/`sh`
  grandchildren as orphans that hold the scope's cgroup loaded.
- **Raising a lane deadline, readiness bound, or retrying the suite** — masks
  the leak; the fix is cleanup on every path.

## MUST

- **M1 — Cleanup on every exit path (AC1).** Every test that starts a chiefd
  server or a fake-host process MUST stop it on pass, fail, timeout, and signal;
  the stop MUST kill the process group, not the direct child alone.
- **M2 — No leaked test process (AC2).** After `bash control-plane/test.sh`,
  `pgrep -f 'chief-needs\..*/chiefd'` MUST print nothing and no suite-started
  chiefd, fake-host shell, or grandchild MAY remain.
- **M3 — Scope ends with the run (AC3).** The shim MUST kill every remaining
  process in its own scope cgroup when the run's shim exits, so the transient
  scope unloads with the run.
- **M4 — Loaded-scope refusal (AC3).** A same-name scope still loaded at start
  or resume MUST be refused with a named error carrying the unit and each
  leftover process's pid and argv, surfaced in the resume error and the takeover
  report line, with no same-call re-attempt.
- **M5 — The leak proof (AC4).** `control-plane/leak-test.sh` MUST prove M2
  (and M1's failure/signal trap path) and MUST fail red on the pre-fix tree.
- **M6 — Shipping (AC6).** One patch via `/release`; no run journal, `.db`, or
  render committed; no new Linear projects or tickets.

## Acceptance criteria

### CDT-887

- **AC1.** Every test that starts a chiefd server or a fake-host process stops
  it on every exit path — pass, fail, timeout, and signal. Each
  `control-plane/cmd/chiefd/web/test-chief-*.sh` lane that starts a chiefd
  installs one cleanup trap (EXIT, INT, TERM, HUP) that kills the chiefd's
  process group and waits for its exit before removing `$WORK`; each Go test
  that starts a chiefd or fake host (including the CDT-883 scripts in
  `control-plane/agent/cdt883_ask_test.go` and
  `control-plane/chief/cdt883_chain_test.go` and the `sleep 30` fake runners in
  `control-plane/**` tests) registers cleanup that stops the process group, so
  `sleep` and `sh -c read …` grandchildren do not survive. The CDT-883 fake
  host no longer blocks forever on `read`; it ends on stdin EOF or is
  force-stopped by the cleanup.
  Verify: bash control-plane/leak-test.sh
- **AC2.** After a run of `bash control-plane/test.sh`,
  `pgrep -f 'chief-needs\..*/chiefd'` prints nothing, and no process started by
  the suite (a lane chiefd, a Go-test fake-host shell, or a fake-host `sleep`
  grandchild) survives the run. No readiness bound or deadline is raised and no
  retry masks the cleanup.
  Verify: bash control-plane/leak-test.sh
- **AC3.** A run's shim scope ends when the run ends: when the run's shim exits
  (runner exit, stop, or supervisor teardown), it kills every process still in
  its own scope cgroup so the transient scope unloads. A scope with the same
  unit name still loaded at start or resume is refused with a named error that
  carries the unit name and each leftover process's pid and argv; chiefd
  surfaces that refusal in the resume error and the takeover report line and
  does not re-attempt the launch within the same call. Red/green at the
  launcher and chief seams with an injected scope reading: on the pre-fix tree
  the refusal names no leftover process and the scope-leftover kill is absent.
  Verify: bash control-plane/test.sh
- **AC4.** A committed test proves AC2: `control-plane/leak-test.sh` runs
  `bash control-plane/test.sh` in its own process group, then asserts
  `pgrep -f 'chief-needs\..*/chiefd'` prints nothing and no process remains from
  the suite's process group, exiting non-zero on any leftover; it also drives a
  lane's fail/signal trap path and asserts no chiefd survives. Red/green: on
  the pre-fix tree the script fails naming the leaked chiefd and fake-host
  processes.
  Verify: bash control-plane/leak-test.sh
- **AC5.** [process] (post-deploy) On the devteam box, after a full ship-gate
  verify: `pgrep -f 'chief-needs\..*/chiefd'` returns nothing, no
  `dev-team-shim-*` scope of a finished run remains loaded, and a resume after
  a leak starts at once. The driver verifies this after release.
- **AC6.** [process] Shipped as one patch with `/release`; no run journal,
  `.db`, or render is committed; no new Linear projects or tickets are created,
  and any follow-up found at implementation is named in the final report.

## Scope notes

- Item 3 includes both halves — the shim scope ends with the run and a clear
  report of a loaded same-name scope with its leftover processes. Its live part
  ("a resume after a leak starts at once") is post-deploy (AC5, verified by the
  driver after release), not UNVERIFIED.
- Item 2's live check on this box after a full ship-gate verify is also
  post-deploy (AC5); the in-suite proof is AC2/AC4.
- **Pre-ticket residue is not AC5 scope.** The 2026-12-20 readings — 8 run
  scopes holding 61 `chief-needs.*/chiefd` servers and 4 CDT-883 fake-host
  shells, spread over runs 866/872/872-r2/880/882/883/884/884-r2 — are the
  incident this ticket fixes, observed on the pre-fix box. AC5 judges the box
  after this release: a full ship-gate verify on the released tree, then a clean
  `pgrep -f 'chief-needs\..*/chiefd'` and no loaded `dev-team-shim-*` scope of a
  finished run. Residue left by runs that ended before this ticket shipped is
  documented here (Overview, Validation) and was ended by hand; AC5 does not
  chase it and its presence is not an AC5 failure.
- Live tests that use a real systemd scope (`TestLaunchPutsTheRunnerOutsideTheLaunchersCgroup`,
  `control-plane/cmd/chiefd/suspend_restart_test.go`) keep their skip-where-no-scope
  rule; the new seam tests run with an injected scope reading and need no user
  manager.
- Non-goals: no timeout or deadline increase, no retry mask, no new Linear
  projects or tickets.
- Follow-ups found at scope time: none.

## Test

- `bash control-plane/leak-test.sh` — runs `bash control-plane/test.sh`, then
  asserts no `chief-needs.*/chiefd`, fake-host shell, or grandchild remains,
  and exercises a lane's fail/signal trap path.
- `bash control-plane/test.sh` — full control-plane suite green, including the
  new loaded-scope refusal and scope-end kill red/green pins.
- On a host with a user manager: a resumed run whose scope is gone starts at
  once; a same-name scope left loaded gets the named refusal from the launcher
  and chiefd's resume/takeover report.

## Validation

- Scope-time evidence (2026-12-20): the driver's `cgroup.procs` read of the 8
  run scopes listed 61 `chief-needs.*/chiefd` servers and 4 CDT-883 fake-host
  shells still alive after their runs had finished; the CDT-866 scope had used
  19.5 h CPU and box load was 34.
- Scope-time code reading: all six `test-chief-*.sh` lanes carry
  `trap 'rm -rf "$WORK"' EXIT INT TERM` with no process kill;
  `shim.Launcher.scopeName` formats `<prefix>-<runID>-<os.Getpid()>`;
  `shim.Serve`'s exit path (`control-plane/shim/shim.go`) kills nothing outside
  its runner child.
- Implementation-time validation, `feat/CDT-887` (2026-12-21):
  - Red (pre-fix tree at 1981f830 with the new test files): shim pins fail to
    compile (`undefined: scopeSelfCgroup/scopeProcsOf/scopeKillProcess`), the
    chief pin fails to compile (`undefined: shim.ErrScopeLoaded`), the agent
    group-kill pin fails behaviorally (grandchild pid 2722171 outlived
    `Stop`), the leak-test P2 harness names the leaked chiefd (pid 2828701,
    `/tmp/chief-needs.RGvVgF/chiefd -addr 127.0.0.1:24501`) alive after the
    lane's exit with WORK unremoved, and the P3 shape shows `$WORK` deleted
    while the chiefd lived.
  - Green on the branch: `go test ./shim/ ./chief/ ./agent/ -count=1` →
    ok (319.6 s / 192.5 s / 144.7 s); `env -u DOCKER_HOST bash
    control-plane/test.sh` → exit 0 (447 s); `env -u DOCKER_HOST bash
    control-plane/leak-test.sh` on the final tree, after the TL-rework
    commits → exit 0, 433 s: P1 residue scans clean
    (window-scoped pids), P2 fail-path trap, P3 signal path.
  - The P1 residue scan found and pinned one fix on the branch itself:
    `chiefd_spawn_served`'s `CHIEFD_SPAWN_DIR` branch tracked the subshell
    pid, so the needs-lane chiefd escaped every stop (commit f5a5173c).
  - AC5's reading is post-release only (TL round 2): the driver's scan runs
    after a full ship-gate verify on the released tree. The 8 run scopes, 61
    test chiefd servers, and 4 fake-host shells observed 2026-12-20 are
    pre-ticket residue — the scope-time evidence recorded above, stopped by
    hand, outside AC5's scope (see Scope notes).

## Version History

| Date | Change |
|------|--------|
| 2026-12-21 | CDT-887: scoped — ACs confirmed and rewritten from the filed ticket plus the 2026-12-20 incident evidence; item 3 split into the tested scope-end kill + loaded-scope refusal (AC3) and the post-deploy live resume check (AC5); `control-plane/leak-test.sh` named as the item 2/4 proof (AC4). |
| 2026-12-21 | CDT-887 TL round 2: Scope notes and Validation record that the pre-ticket residue (the 8 run scopes / 61 test chiefd servers / 4 fake-host shells of 2026-12-20) is outside AC5, which reads the box after a full ship-gate verify on the released tree. No AC text changed. |
