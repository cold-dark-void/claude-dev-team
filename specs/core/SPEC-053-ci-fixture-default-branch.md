# SPEC-053: CI Fixtures Declare Their Branch — a defaultBranch-proof test pool

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-16

**Covers**: `skills/council/test-deferred-claims.sh`, `skills/release/test-ship-steps.sh`,
every other committed test fixture that runs `git init` under `skills/**` and
`tools/**`, `.github/workflows/smoke.yml` (the bump-class range step), and a new
gate suite `skills/lib/fixture-default-branch-test.sh`; for CDT-845 also
`skills/release/test-bump-class.sh`, `tools/ci-workflow-test.sh`,
`tools/run-all-tests-pool-test.sh` and `tests/lib/run-all-tests-harness.sh`

---

## Overview

CI on master has been red since v2.9.51 (e584395e). Two independent failures,
both introduced by infrastructure changes, not by product code:

**Failure 1 — the macOS lane on the self-hosted runner `cdtci`** (failed jobs
153111483018 and 153131948979, runs 49705043786 and 49711214615):

- `skills/council/test-deferred-claims.sh` — PASS=121 FAIL=9. The fixture repo
  is created with `git init -q "$DREPO"` (no `-b`), so on `cdtci` — a fresh
  user with no `init.defaultBranch` config — the initial branch is not
  `master`. The later `git checkout -q master` fails, the fixture branches
  descend from the wrong base, and `fixture_audit` reads an empty diff as
  VERIFIED where the test wants CONTRADICTED or PARTIALLY_VERIFIED
  (`the branch diff adds neither token (got: 3, want: 0)`).
- `skills/release/test-ship-steps.sh` — PASS=104 FAIL=3. The fixture remote is
  created with `git init -q --bare "$rd"` (no `-b`), so the bare remote's HEAD
  names `main`, which never exists. A clone of it has no `master` branch, and
  `git push -q origin master` fails with
  `error: src refspec master does not match any`.

`skills/council/test.sh` fails through the deferred-claims suite. The same
suites are green on GitHub-hosted macOS (v2.9.50 and earlier), because the
hosted image's git still defaults the initial branch to `master`.

**Failure 2 — the bump-class job on `workflow_dispatch`** (failed job
153112298287, run 49705284905): CDT-844 added `workflow_dispatch` to
`.github/workflows/smoke.yml`, but the range-resolution step only reads
`github.event.before`/`after`, which are empty on a dispatch event. The
fall-through builds `RANGE="^.."` and `check-bump-class.sh` exits 64
(`--range requires BASE..TIP`), cancelling the all-tests job.

### Reproduction (Linux, no Mac needed)

Point `GIT_CONFIG_GLOBAL` at a file that sets `init.defaultBranch = main` and
run the two suites — both reproduce the exact CI failure counts on Linux:

- `skills/council/test-deferred-claims.sh` — PASS=121 FAIL=9 (identical to the
  `cdtci` run, including `got: 3, want: 0`).
- `skills/release/test-ship-steps.sh` — PASS=104 FAIL=3 (identical, including
  both `pathspec 'master'` / `src refspec master` errors).

The root cause is in the repo's own bytes: fixtures assume the host's
`init.defaultBranch` is `master`. The fix belongs in the fixtures, not the
runner — the runner must stay clean so it keeps catching this defect class on
other hosts.

## Proposed solution

1. **Fixtures declare their branch.** Every committed `git init` in a
   test-support script under `skills/**` and `tools/**` — working-tree and
   `--bare` — carries an explicit `-b master` (or `-b main` where a test
   deliberately exercises `main`). This is a mechanical sweep over roughly 90
   sites in roughly 70 files; the only behavior change is the initial branch
   name of disposable fixture repos.
2. **A gate keeps it fixed.** A new discovered suite
   (`skills/lib/fixture-default-branch-test.sh`) does two things:
   - statically asserts that no `git init` without an explicit `-b` exists in
     any `.sh` under `skills/` or `tools/`;
   - reproduces the `cdtci` environment on Linux by exporting
     `GIT_CONFIG_GLOBAL` at a config that sets `init.defaultBranch = main`,
     then running `skills/council/test-deferred-claims.sh` and
     `skills/release/test-ship-steps.sh`, failing if either suite fails.
   `tools/run-all-tests.sh` discovers the suite (its file name matches the
   `test-*.sh` pool pattern), so it runs on every lane, including `cdtci`.
3. **The dispatch range stays valid.** The bump-class step in
   `.github/workflows/smoke.yml` never builds an empty range: when the event
   carries no before/after SHAs (`workflow_dispatch`), it checks a
   single-commit range (`HEAD^..HEAD`) or skips with a `::notice::`. Push and
   pull-request ranges are unchanged. The range-resolution logic may be
   extracted into a small script under `skills/release/` so
   `skills/release/test-bump-class.sh` can drive it directly; either shape is
   acceptable as long as the dispatch path is covered by that suite.

## Acceptance criteria

### CDT-848

- **AC1.** Every committed `git init` in a `.sh` file under `skills/` or
  `tools/` sets the initial branch name explicitly: `git init -b master` (or
  `-b main` where the test deliberately exercises `main`), covering
  working-tree and `--bare` inits. No committed test depends on the host's
  `init.defaultBranch`. The gate's own planted negative-control fixtures in
  `skills/lib/fixture-default-branch-test.sh` are the one allowed exception to
  this rule (DRIVER-RULING-848-SHIP-1): they must stay bare so the matcher and
  the dynamic-half control prove they fire.
  `Verify: bash skills/lib/fixture-default-branch-test.sh`
- **AC2.** The gate suite reproduces the `cdtci` environment on Linux: it
  exports `GIT_CONFIG_GLOBAL` pointing at a config file that sets
  `init.defaultBranch = main`, runs `skills/council/test-deferred-claims.sh`
  and `skills/release/test-ship-steps.sh`, and fails if either suite fails.
  The gate is a discovered suite (`tools/run-all-tests.sh --list` names it),
  so it runs in CI on the ubuntu lane.
  `Verify: bash skills/lib/fixture-default-branch-test.sh`
- **AC3.** The CI bump-class range never degenerates on `workflow_dispatch`:
  when the event carries no before/after SHAs, the workflow checks a valid
  single-commit range (`HEAD^..HEAD`) or skips with a `::notice::`, and
  `check-bump-class.sh` never exits 64 on a dispatch run. Existing push and
  pull-request range behavior is unchanged.
  `Verify: bash skills/release/test-bump-class.sh`
- **AC4.** [process] CI is green: the macOS lane passes on `cdtci` for a push
  to master, and a `workflow_dispatch` run passes with
  `macos_runner=self-hosted` and with `macos_runner=hosted`.
- **AC5.** The runner stays clean: the workflow gains no `git config` step,
  and the fix changes no runner image, runner host state, or global git
  config anywhere — the defect class must stay catchable on other hosts.
  `Verify: bash skills/lib/fixture-default-branch-test.sh`

### CDT-845

- **AC1.** `skills/release/test-ship-steps.sh` pins every scratch bare remote's receive policy with repo-local config (`receive.denyNonFastForwards=true`), asserts the preparatory clone push (`git -C "$CLONE" push -q origin master`) exits 0 and advances the remote's `master` before the non-fast-forward fixture runs, and keeps the existing expectation (`push-release non-fast-forward` exits 1, output names `Run by hand`, no `v0.1.2` tag on the remote). A removed config pin or a failed clone push each fail a named assertion (the bites), so the fixture holds on any host regardless of global or system git config.
  Verify: bash skills/release/test-ship-steps.sh
- **AC2.** `skills/lib/fixture-default-branch-test.sh` stays green and still reruns `skills/council/test-deferred-claims.sh` and `skills/release/test-ship-steps.sh` under `GIT_CONFIG_GLOBAL` with `init.defaultBranch = main`; the deferred-claims diff fixtures remain hermetic (the scratch `DREPO` repo and the `merge-base-range.sh` probe, no fixture diff reads the live checkout's tokens), proving the CDT-848 hermetic fix is retained with no new host dependency.
  Verify: bash skills/lib/fixture-default-branch-test.sh
- **AC3.** The caseP21 byte-identity comparison in `tools/run-all-tests-pool-test.sh` (through the strip helper in `tests/lib/run-all-tests-harness.sh`) removes the macOS bash job-control diagnostic `child setpgid (<pid> to <pid>): Operation not permitted` and CDT-843 `slowest: ` report lines from both sides before comparing, so a `--jobs 2` run no longer flakes when either runner emits it; a bite asserts the helper drops that diagnostic, the keep-dir notice, and `slowest: ` lines while preserving every other line, and the filter is test-side only and leaves runner output untouched.
  Verify: bash tools/run-all-tests-pool-test.sh
- **AC4.** `tools/ci-workflow-test.sh` rule B4 also asserts the `bump-class` job resolves its event range through `bash skills/release/resolve-event-range.sh` and calls `bash skills/release/check-bump-class.sh --range "$RANGE"` only inside a non-empty-range guard (`if [ -n "$RANGE" ]`), with no inline `$PUSH_BEFORE..$PUSH_AFTER` range construction; bites revert the resolver line to an inline event-SHA range and delete the non-empty guard line, each producing `FAIL: B4:`, while every existing G1/G2/G3/B4–B11 rule and bite (including `commit-head`) stays green on the live workflow.
  Verify: bash tools/ci-workflow-test.sh
- **AC5.** [process] One `workflow_dispatch` CI run of the smoke workflow completes with the `bump-class` job green: the resolver prints its `::notice::` for the missing event range and `check-bump-class.sh` never exits 64; the run URL and head SHA are recorded on linear:CDT-845.
- **AC6.** [process] The post-release push-to-master `smoke.yml` run on the `cdtci` runner is green — every `macos` job suite passes (including `skills/release/test-ship-steps.sh`, `skills/council/test-deferred-claims.sh`, `tools/run-all-tests-pool-test.sh`), the job log names runner `cdtci`, and the driver verifies the receipt after the push; the run URL is recorded on linear:CDT-845.
- **AC7.** [process] Shipped as one patch release with `/release`: the version triple and `### vX.Y.Z` CHANGELOG section match, scope is tests, fixtures, the runner bite harness and `tools/ci-workflow-test.sh` only — no product code, no workflow change (CDT-848's workflow fix is kept), no `git config` step in any workflow, and no render review (no UI change).

## Scope notes

- The AC1 sweep is wide but mechanical: add `-b master` to each `git init`.
  Measured population at `feat/CDT-848` (cea2dcce), matcher
  `grep -rEn 'git init' skills tools --include='*.sh'`: 127 `git init` lines
  in 78 files, of which 121 lines across 74 files carry no `-b`. The literal
  matcher misses the `git -C <dir> init` wrapper shape (~46 further sites in
  `skills/plugin-dir-test.sh` and peers); the swept population covering both
  forms is 168 init-bearing lines across 98 modified files (post-sweep diff
  audit). A handful of
  sites deliberately exercise
  `main` (for example `skills/lib/git-safety-test.sh` builds both shapes);
  those keep an explicit `-b main`. The gate accepts any explicit `-b
  <name>`; it rejects only a bare `git init`, and it scans both forms — its
  static half is the enforcement, not the grep matcher.
- The gate's static half scans all `.sh` under `skills/` and `tools/`, not
  only files named `test*.sh` — test-support scripts such as
  `tools/permission-matrix-probe.sh` create fixture repos too. The issue's
  "search `skills/**/test*.sh` and `tools/`" phrasing is read as
  test-support scripts generally.
- The gate's dynamic half re-runs the two previously-red suites a second
  time (once directly, once under `GIT_CONFIG_GLOBAL=main` inside the gate),
  which adds roughly 2–3 minutes to the ubuntu lane. Acceptable: the
  dynamic half is what proves the environment, not just the bytes.
- The two previously-red suites keep their own asserts unchanged; only
  fixture construction changes (`git init -b master`). A fixture that passed
  by accident on `main`-defaulting hosts would surface when the suites run
  under the gate — that is the gate working, and any such case is fixed the
  same way.
- Production (non-test) scripts are out of scope: `push-release.sh` derives
  the pushed branch from the repository's own HEAD symbolically and is
  host-independent; no production `.sh` runs `git init`.
- The `bump-class` failure is independent of the runner: it reproduces on any
  host because the workflow builds `^..` from empty event payloads. The fix
  is in the workflow step, not `check-bump-class.sh` (whose exit-64 usage
  contract stays).
- `git init -b` needs git ≥ 2.28. Every lane that runs these suites (GitHub
  ubuntu/macos images, the `cdtci` Mac mini) ships newer git; no support
  matrix change is needed.
- Ticket-class false positive: the classifier flags `auth-secrets` on this
  ticket only because the quoted test output contains the word "token"
  (`the branch diff adds neither token`). The ticket touches no
  authentication surface; Step 6c should treat the classification as a text
  coincidence.
- CDT-845 status check (2026-12-26): Problems 1 and 2 are already fixed on
  master by CDT-848 (v2.9.54) — the `-b master` sweep, the
  `resolve-event-range.sh` dispatch range, and the `fixture-default-branch-test.sh`
  gate. Evidence: the v2.10.41 (378b06a5) and v2.10.42 (e853ad4e) `macos` jobs
  ran on runner `cdtci` and both `skills/release/test-ship-steps.sh` and
  `skills/council/test-deferred-claims.sh` passed; the green dispatch run
  50057208918 shows the resolver's `::notice::` and a green `bump-class` job.
  CDT-845 therefore covers only the remaining deltas: the scratch-remote
  receive-policy pin and clone-push assert in `test-ship-steps.sh`, the
  caseP21 macOS `child setpgid` flake, the `tools/ci-workflow-test.sh` B4
  dispatch-wiring bite, and fresh receipts.
- caseP21 root cause (v2.10.37 `cdtci` run 51792780176, job 160117790134):
  macOS bash 3.2 emits `child setpgid (<pid> to <pid>): Operation not
  permitted` on stderr nondeterministically when a `set -m` background child
  execs before the parent's `setpgid` (the BSD error is `EPERM`, which bash
  3.2 does not ignore). The pre-CDT-894 runner is a pinned SHA and cannot be
  changed, and which side emits the diagnostic is timing-dependent, so the
  comparison must strip it from both sides; no runner change.
- The workflow is unchanged by CDT-845: `smoke.yml` keeps CDT-848's
  `resolve-event-range.sh` step; the only new enforcement is the
  `tools/ci-workflow-test.sh` rule/bites.

## MUST

- Every fixture `git init` MUST carry an explicit initial branch (`-b
  master`, or `-b main` where deliberate); no fixture MAY rely on the host's
  `init.defaultBranch`.
- The gate suite MUST fail when a `.sh` file under `skills/` or `tools/`
  commits a `git init` without an explicit `-b`.
- The gate suite MUST run both previously-red suites with
  `GIT_CONFIG_GLOBAL` set to a `init.defaultBranch = main` config and MUST
  fail if either suite fails.
- The workflow's bump-class step MUST produce a valid range (or skip with a
  `::notice::`) on every event shape, including `workflow_dispatch`; it MUST
  NOT add a `git config` step or otherwise configure the runner.
- Every hermetic scratch bare remote used by a push/rejection fixture MUST
  pin its receive policy with repo-local config (`receive.denyNonFastForwards=true`),
  and a fixture that depends on a preparatory push MUST assert that push's
  exit status; the expectation MUST NOT depend on host or global git config.
- `tools/ci-workflow-test.sh` MUST assert the bump-class job resolves its
  range through `skills/release/resolve-event-range.sh` and guards
  `check-bump-class.sh --range` with a non-empty-range test, biting each
  violation.
- Byte-identity comparisons in the runner bite suites MUST strip the
  nondeterministic macOS bash job-control diagnostic (`child setpgid …
  Operation not permitted`) from both sides before comparing; the runner
  output contract is unchanged.

## Test

- `bash skills/lib/fixture-default-branch-test.sh` — the gate: no bare
  `git init` anywhere in the pool, and both previously-red suites pass under
  `init.defaultBranch = main`.
- `bash skills/release/test-bump-class.sh` — the bump-class suite, extended
  with the dispatch-range case; stays green on the existing cases.
- `bash skills/council/test-deferred-claims.sh` and
  `bash skills/release/test-ship-steps.sh` — green unchanged after the
  fixture sweep.
- `bash tools/run-all-tests.sh --list` — names
  `skills/lib/fixture-default-branch-test.sh` in the discovered pool.
- `bash skills/lib/fixture-default-branch-mutation-test.sh` — the mutation
  proof: one branch-less repo creation planted in a fresh `skills/` file of a
  mirror clone fails the gate (red arm), the unmutated mirror passes (green
  arm). Proves the gate's self-exclusion stays one exact path
  (DRIVER-RULING-848-SHIP-1 condition 3).
- `bash skills/release/test-ship-steps.sh` — the scratch remote's repo-local
  receive policy is pinned, the clone push is asserted, and the
  non-fast-forward expectation holds.
- `bash tools/run-all-tests-pool-test.sh` — caseP21's byte-identity compare
  strips the bash setpgid diagnostic and CDT-843 slowest lines from both sides; a bite holds the strip.
- `bash tools/ci-workflow-test.sh` — rule B4 asserts the resolver and the
  non-empty-range guard, with a bite for each violation; the live workflow
  and every existing bite stay green.

## Validation

- Both failures reproduce on Linux before the fix:
  `GIT_CONFIG_GLOBAL=<main-config file> bash skills/council/test-deferred-claims.sh`
  → PASS=121 FAIL=9 (the `cdtci` counts exactly), and the same env over
  `skills/release/test-ship-steps.sh` → PASS=104 FAIL=3 with the
  `src refspec master` errors. The gate's dynamic half is that reproduction,
  committed.
- The bump-class exit-64 path is reachable today with an empty range
  (`check-bump-class.sh --range '^..'` exits 64); after AC3 the dispatch
  event never supplies one.
- The Mac runner keeps no `init.defaultBranch` config; AC4's green `cdtci`
  run is the receipt that the fixtures, not the host, carry the branch.
- The caseP21 diagnostic was observed verbatim in the v2.10.37 `cdtci` log
  (`/Users/cdtci/.../tools/run-all-tests-pool.sh: child setpgid (51341 to
  51341): Operation not permitted`); the pool-test bite proves the strip
  removes it and CDT-843 `slowest: ` lines from both sides without touching other output lines.

## Version History

| Date | Change |
|------|--------|
| 2026-12-26 | CDT-845 scoped (light): `### CDT-845` AC1–AC7 confirm Problems 1–2 landed in CDT-848 and cover the remaining deltas — scratch-remote `receive.denyNonFastForwards=true` pin plus clone-push assert in `test-ship-steps.sh`, the caseP21 macOS `child setpgid` compare filter, the `tools/ci-workflow-test.sh` B4 resolver/guard rule and bites, and fresh `workflow_dispatch` plus post-release `cdtci` `macos` receipts. MUST/Test/Covers/Validation extended; no workflow change, no product code. |
| 2026-12-16 | CDT-848: scoped — ACs confirmed and rewritten from the filed ticket; the Linux `GIT_CONFIG_GLOBAL` reproduction receipts recorded; the runner-side git-config road rejected per AC5. |
| 2026-12-16 | CDT-848: amended — the AC1 population replaced with the measured count (121 bare-init lines across 74 files of 127 `git init` lines in 78 files; matcher stated in Scope notes) after the Step 6c council flagged the plan's ~90/~70 estimate as understated. |
| 2026-12-16 | CDT-848: amended per DRIVER-RULING-848-SHIP-1 — AC1 records the one carve-out for the gate's own planted negative controls; the gate names the ruling at its self-exclusion; the mutation proof (`skills/lib/fixture-default-branch-mutation-test.sh`) pins the exclusion to one exact path. |
