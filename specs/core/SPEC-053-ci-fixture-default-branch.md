# SPEC-053: CI Fixtures Declare Their Branch — a defaultBranch-proof test pool

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-16

**Covers**: `skills/council/test-deferred-claims.sh`, `skills/release/test-ship-steps.sh`,
every other committed test fixture that runs `git init` under `skills/**` and
`tools/**`, `.github/workflows/smoke.yml` (the bump-class range step), and a new
gate suite `skills/lib/fixture-default-branch-test.sh`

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

## Version History

| Date | Change |
|------|--------|
| 2026-12-16 | CDT-848: scoped — ACs confirmed and rewritten from the filed ticket; the Linux `GIT_CONFIG_GLOBAL` reproduction receipts recorded; the runner-side git-config road rejected per AC5. |
| 2026-12-16 | CDT-848: amended — the AC1 population replaced with the measured count (121 bare-init lines across 74 files of 127 `git init` lines in 78 files; matcher stated in Scope notes) after the Step 6c council flagged the plan's ~90/~70 estimate as understated. |
| 2026-12-16 | CDT-848: amended per DRIVER-RULING-848-SHIP-1 — AC1 records the one carve-out for the gate's own planted negative controls; the gate names the ruling at its self-exclusion; the mutation proof (`skills/lib/fixture-default-branch-mutation-test.sh`) pins the exclusion to one exact path. |
