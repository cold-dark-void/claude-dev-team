# SPEC-051: Live Container Tests — Unique Names, Guaranteed Cleanup, Concurrency-Proofed

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-11

**Covers**: `control-plane/agent/container_test.go`, `control-plane/agent/container_state_test.go`, `control-plane/concurrency-test.sh` (new)

---

## Overview

The ship-gate council (M14) verifies every claim with
`bash control-plane/test.sh`. Four live tests in `control-plane/agent` —
`TestContainerStateCrossesTheRWStateMountsLive`,
`TestContainerRunnerStartSteersAndStopsLive`,
`TestContainerSessionNeverSeesTheDockerSocketLive`,
`TestContainerResumeSurvivesDeathOverTheMountedPathsLive` — start real
containers under fixed names: `devteam-run-live-state`, `-steer`, `-resume`,
and `-socket` (minted through `containerName()`, container.go). When two
suite runs overlap — two M14 worktrees, or a gate run beside a local run —
the second run dies on `docker: Conflict. The container name is already in
use`. One non-zero verify marks the claim UNVERIFIED and the run halts BC7,
even when the diff never touches `control-plane/agent`.

Observed cost: CDT-790 left 4 of 6 ACs UNVERIFIED and CDT-717 round 2 left
all 6 ACs UNVERIFIED with 11 of 12 investigator runs exited 1 from these
tests; both halts needed an operator override, about one hour each.

The failure mode has two parts:

1. **Fixed names.** Two processes cannot both own
   `devteam-run-live-steer`. The name conflict fails the test before any
   assertion runs.
2. **Leak on failure.** `docker run --rm` removes a container only when the
   container exits. `TestContainerRunnerStartSteersAndStopsLive` runs a
   session that never exits on its own and stops it late in the test body —
   a mid-test fatal leaves a running, named container behind, which then
   collides with the next suite run. The other live tests defer a stop, but
   none of them remove-by-name in a cleanup hook, so a timeout inside
   `go test` (which kills the test binary) leaks every container it started.

The state mounts are not part of the problem: `liveContainer` mounts a
per-test `t.TempDir()` state folder, already unique per process. This spec
records that finding so no implementer hunts for a second fixed path.

## Design decisions

- **Unique per-process container names.** Each live test mints its
  container name with a suffix unique to the test process (the process id),
  still inside the `devteam-run-` namespace the plan guard validates. Two
  concurrent suite instances then own disjoint names and cannot collide.
  The names stay deterministic and greppable, so an operator can still find
  a leaked test container.
- **Cleanup by name, registered before the first start.** Each live test
  registers a cleanup that runs `docker rm -f <name>` for every container
  it started. `t.Cleanup` runs on pass, fail, and panic paths, so a failed
  assertion removes the container. A killed test binary cannot run cleanup —
  that residue is covered by the unique names: it cannot collide with the
  next run, and the next run no longer depends on the previous run's
  hygiene. `--rm` stays; it still handles the normal-exit path.
- **The proof is a script, not a full duplicate suite.**
  `control-plane/concurrency-test.sh` starts two suite instances at once —
  two `control-plane/test.sh` processes, the shape two M14 worktrees
  produce — and requires both to exit 0, then requires no
  `devteam-run-live-` container in `docker ps -a`. The script skips cleanly
  where Docker is unavailable, like the live tests themselves (the G-02 CI
  lane has no socket).
- **Why not narrow the M14 verify recipe to the packages the diff touches
  (the issue's second remedy).** Rejected. The whole-suite exit status is
  the verify contract the gate reads (CDT-656); narrowing it weakens the
  evidence every claim rests on, and it leaves the suite colliding for any
  concurrent user outside the gate. The test-side fix is the root cause and
  satisfies all three acceptance criteria on its own.

## MUST

- **M1 — Unique per-process container names (D1, AC1).** Each of the four
  live tests MUST mint its container name with a suffix unique to the test
  process, inside the `devteam-run-` namespace, and MUST keep skipping where
  Docker is unavailable. Two concurrent suite runs MUST NOT contend for one
  name.
- **M2 — Cleanup by name, before the first start (D2, AC2).** Each live test
  MUST register a cleanup that removes by name every container it starts,
  before its first start. The invocation keeps `--rm` for the normal-exit
  path.
- **M3 — The proof script (D3, AC1, AC2).**
  `control-plane/concurrency-test.sh` MUST run two
  `control-plane/test.sh` processes at once, require both exits 0, and
  require no `devteam-run-live-` container in `docker ps -a`. It MUST skip
  (exit 77) where Docker is unreachable.
- **M4 — The verify recipe stays whole-suite (D4, AC3).**
  `control-plane/test.sh` MUST NOT narrow to the packages the diff touches;
  the fix lands on the test side.

## Acceptance criteria

### CDT-810

- **AC1.** Two `bash control-plane/test.sh` runs at the same time both exit
  0. The four live tests name their containers with a suffix unique to the
  test process, inside the `devteam-run-` namespace, so two suite
  instances never contend for one name. The tests keep skipping where
  Docker is unavailable, and the proof script skips the same way.
  Verify: bash control-plane/concurrency-test.sh
- **AC2.** Every live test registers removal of every container it starts
  before its first start, and the removal runs when the test fails. After
  the proof run, `docker ps -a` carries no `devteam-run-live-` container.
  Verify: bash control-plane/concurrency-test.sh
- **AC3.** [process] The M14 verify recipe over a diff outside
  `control-plane/agent` completes with exit 0 while another suite instance
  runs, so live-test contention can no longer turn a clean diff UNVERIFIED
  and halt BC7.

## Test

`control-plane/concurrency-test.sh` is the proof for all three ACs: it
runs the suite twice concurrently, requires both exits 0, and requires no
`devteam-run-live-` leftover. The hermetic half of `control-plane/agent`
stays green unchanged; the live tests keep skipping without Docker.

## Validation

- **AC1, AC2 — concurrency proof.**
  `bash control-plane/concurrency-test.sh` exits 0 on `feat/CDT-810`
  (2026-12-11, Docker present): `PASS: two concurrent
  control-plane/test.sh runs exited 0; no devteam-run-live- container left`,
  137 s wall clock, with `docker ps -a` holding zero `devteam-run-live-`
  names before and after.
- **AC3 — whole-suite verify stays green.** `bash control-plane/test.sh`
  exits 0 on `feat/CDT-810` (2026-12-11): 13 `ok` package lines and no
  `FAIL` line — `control-plane/agent 114.326s`,
  `control-plane/killtest 47.683s`, `control-plane/cmd/chiefd 20.949s`.
- **The proof detects the collision it claims to fix.** With the process-id
  suffix removed from the live-test name (fixed `live-<suffix>0` names), two
  concurrent `go test ./agent/ -count=1 -run
  '^TestContainerRunnerStartSteersAndStopsLive$'` runs split 0/1: the second
  died on `docker: Error response from daemon: Conflict. The container name
  "/devteam-run-live-steer0" is already in use`, and its registered cleanup
  removed the container — `docker ps -a` held zero `devteam-run-live-` names
  afterwards (2026-12-11).

## Version History

| Date | Change |
|------|--------|
| 2026-12-11 | DRAFT. Root cause confirmed against `control-plane/agent/container_test.go` and `container_state_test.go` (CDT-656 evidence re-verified). |
| 2026-12-11 | Release-gate format pass: `## MUST` (M1–M4, from Design decisions), `## Validation`, and this table are added, and SPEC-051 gains its `specs/TDD.md` index row. AC3 keeps its `[process]` tag and drops its Verify line per M14(g). |
