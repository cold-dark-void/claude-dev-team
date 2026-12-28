# SPEC-069: Mac Mini CI Runner — Fork-PR Workflow Gate, SHA-Pinned Actions, Job-Started Guard, and Operator Settings

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-27

**Covers**: `tools/ci-workflow-test.sh`, `.github/workflows/smoke.yml`, `tools/run-all-tests.sh`, `docs/internal/`, `tools/`; new gate suite tools/ci-runner-guard/test.sh, new guard script tools/ci-runner-guard/job-started.sh, new operator doc docs/internal/ci-runner-security.md

---

## Overview

The repo is public and the Mac mini (`cdtci`) is a persistent, repo-level
self-hosted GitHub Actions runner. `.github/workflows/smoke.yml` routes
`pull_request` runs to `macos-latest` and other runs to the self-hosted labels
(CDT-844, gate rule B10). A `pull_request` run executes the workflow file from
the pull request, so a fork PR can rewrite `runs-on` to `[self-hosted, cdtci]`
or add a new workflow; the YAML guard then does not apply.

Today the only real gate is maintainer approval of fork workflows
(`approval_policy: all_external_contributors`). One careless "Approve and run"
gives the PR shell access on a runner that persists between jobs. The default
`GITHUB_TOKEN` is read-only and Actions cannot approve PRs, but third-party
actions are not SHA-pinned, runner-group limits are unknown to the driver's
token (no org admin), and the runner host carries more than a job needs.

This spec covers the repo-side defenses and the operator checklist:

1. `tools/ci-workflow-test.sh` scans every workflow file under
   `.github/workflows/` and fails when a `pull_request` or
   `pull_request_target` trigger can reach a `self-hosted` label without an
   event guard, or when `pull_request_target` is combined with a checkout of
   the PR head.
2. Every remote `uses:` line in every workflow file pins a full 40-hex SHA.
3. A runner-side job-started hook script ships in the repo
   (`tools/ci-runner-guard/job-started.sh`, installed on the Mac via
   `ACTIONS_RUNNER_HOOK_JOB_STARTED`); it refuses `pull_request` and
   `pull_request_target` jobs and any ref other than `refs/heads/master` or a
   `v*` tag, failing closed on missing env.
4. `docs/internal/ci-runner-security.md` ships the guard install steps and
   lists each operator admin setting with a concrete way to check it. The
   automation changes no org or runner setting.

The existing gate rules G1–G3 and B4–B11 stay in force; the new checks extend
`tools/ci-workflow-test.sh` to all workflow files rather than only `smoke.yml`.

## MUST

- The CI gate `tools/ci-workflow-test.sh` MUST enumerate every `*.yml` and
  `*.yaml` file under `.github/workflows/` and check each one.
- The gate MUST fail when a workflow triggered by `pull_request` or
  `pull_request_target` has a job whose `runs-on` can select a `self-hosted`
  runner and that job's `runs-on` does not carry an event guard for that
  trigger that routes the event to a non-self-hosted runner. The existing
  guarded `macos` expression in `smoke.yml` is the live positive case.
- The gate MUST fail when a workflow triggered by `pull_request_target` has a
  step that checks out the PR head: an `actions/checkout` step whose `ref:`
  names `github.event.pull_request.head.*`, `github.head_ref`, or
  `refs/pull/`, or a `run:` step fetching `refs/pull/`.
- The gate MUST fail when any remote `uses:` line (`owner/repo@ref` or
  `owner/repo/path@ref`) in any workflow file is not pinned to a 40-character
  hex commit SHA. Local `./` actions are exempt. The existing `# vX.Y.Z` tag
  comment shape is retained.
- The gate MUST bite: each rule has a negative-control fixture that produces a
  `FAIL: <rule>:` line, and the live workflows pass every rule.
- A runner-side guard script MUST ship in the repo at
  `tools/ci-runner-guard/job-started.sh`, invoked by the runner's job-started
  hook (`ACTIONS_RUNNER_HOOK_JOB_STARTED`). It MUST exit non-zero when
  `GITHUB_EVENT_NAME` is `pull_request` or `pull_request_target`, or when
  `GITHUB_REF` is neither `refs/heads/master` nor `refs/tags/v*`. It MUST
  fail closed (non-zero) when either variable is missing or empty, and exit 0
  only for an allowed ref on a non-PR event.
- A stubbed-environment test `tools/ci-runner-guard/test.sh` MUST prove the
  guard refuses a fake `pull_request` job and allows a `push` to
  `refs/heads/master`, plus the non-master branch, non-`v` tag, `v*` tag, and
  missing-env cases. Its basename `test.sh` makes it a discovered suite under
  `tools/run-all-tests.sh`.
- `docs/internal/ci-runner-security.md` MUST document the guard install steps
  (absolute path in `ACTIONS_RUNNER_HOOK_JOB_STARTED`, runner restart, expected
  refusal check) and every operator admin setting below, each with a concrete
  how-to-check step:
  - the `cdtci` runner group allows only this repo and Selected workflows
    `cold-dark-void/claude-dev-team/.github/workflows/smoke.yml@refs/heads/master`;
  - the runner runs as a dedicated macOS user with no keychain secrets and no
    SSH keys, preferably ephemeral (`--ephemeral` with a re-register loop);
  - fork pull request approval stays `all_external_contributors`;
  - a maintainer reads the workflow diff before approving a fork PR run.

## MUST NOT

- MUST NOT change runner settings, org settings, or the Mac mini configuration
  from the run; those remain operator actions.
- MUST NOT have the guard source code from the PR checkout or execute
  workspace-controlled files.
- MUST NOT write secrets, credentials, or tokens into the docs, tests, or hook
  output.
- MUST NOT weaken the existing G1–G3/B4–B11 rules or add a network call to the
  gate tests.

## Test

- `bash tools/ci-workflow-test.sh` exits 0 on the live workflows and its
  fixture bites produce the expected FAIL lines for self-hosted reachability,
  `pull_request_target` head checkout, and unpinned actions.
- `bash tools/ci-runner-guard/test.sh` exits 0 with the stubbed-environment
  cases listed in the ACs.
- `bash tools/run-all-tests.sh --list` lists the new guard suite
  (tools/ci-runner-guard/test.sh) as discovered.
- `bash tools/spec-lint.sh` passes with the new spec and index row.

## Acceptance criteria

### CDT-954

- **AC1.** `tools/ci-workflow-test.sh` scans every workflow file under
  `.github/workflows/` and reports a FAIL when a workflow triggered by
  `pull_request` or `pull_request_target` has a job whose `runs-on` can select
  a `self-hosted` runner without an event guard for that trigger that routes
  the run to a non-self-hosted runner. Fixture bites: a `pull_request`
  workflow with `runs-on: [self-hosted, cdtci]` and a `pull_request_target`
  workflow with the same labels each produce a FAIL naming the rule; the live
  workflows pass.
  Verify: bash tools/ci-workflow-test.sh
- **AC2.** The same gate reports a FAIL when a workflow triggered by
  `pull_request_target` checks out the PR head: an `actions/checkout` step
  whose `ref:` names `github.event.pull_request.head.*`, `github.head_ref`, or
  `refs/pull/`, or a `run:` step fetching `refs/pull/`. A `pull_request_target`
  fixture with a PR-head checkout produces a FAIL naming the rule; the live
  workflows pass.
  Verify: bash tools/ci-workflow-test.sh
- **AC3.** Every remote `uses:` line (`owner/repo@ref` or
  `owner/repo/path@ref`) in every workflow file under `.github/workflows/`
  pins a full 40-character hex commit SHA; local `./` actions are exempt and
  the `# vX.Y.Z` tag comment check stays intact. An unpinned fixture (for
  example `uses: some/action@v1`) produces a FAIL naming the rule; the live
  workflows pass.
  Verify: bash tools/ci-workflow-test.sh
- **AC4.** A runner-side guard script ships in the repo at
  `tools/ci-runner-guard/job-started.sh` and exits non-zero when
  `GITHUB_EVENT_NAME` is `pull_request` or `pull_request_target`, or when
  `GITHUB_REF` is neither `refs/heads/master` nor a `refs/tags/v*` tag; it
  exits 0 only for an allowed ref on a non-PR event and fails closed (non-zero)
  when `GITHUB_EVENT_NAME` or `GITHUB_REF` is missing or empty. A
  stubbed-environment test proves: a fake `pull_request` job is refused, a
  `push` with `refs/heads/master` is allowed, a non-master branch ref is
  refused, a `refs/tags/v*` tag is allowed, a non-`v` tag is refused, and
  missing env is refused; the test is a discovered suite so CI runs it.
  Verify: bash tools/ci-runner-guard/test.sh
- **AC5.** `docs/internal/ci-runner-security.md` ships with the guard install
  steps (absolute path in `ACTIONS_RUNNER_HOOK_JOB_STARTED`, runner restart,
  and the expected refusal on a `pull_request` run) and lists each operator
  admin setting with its expected value and a concrete how-to-check step: (a)
  the `cdtci` runner group allows only this repo and Selected workflows
  `cold-dark-void/claude-dev-team/.github/workflows/smoke.yml@refs/heads/master`;
  (b) the runner runs as a dedicated macOS user with no keychain secrets and
  no SSH keys, preferably ephemeral with a re-register loop; (c) fork pull
  request approval is `all_external_contributors`; (d) a maintainer reads the
  workflow diff before approving any fork PR run. The doc states that
  automation changes no org or runner settings.
- **AC6.** [process] Ship as one patch release via `/release`; after release
  the driver hands the operator the guard install and admin-setting checklist
  from `docs/internal/ci-runner-security.md` and records that the install is
  post-deploy; no runner or org setting is changed by the run.

## Scope notes

- The issue text names `ci.yml`; the repository has only
  `.github/workflows/smoke.yml`. The gate scans every workflow file, so no
  rename is required.
- `GITHUB_EVENT_NAME` and `GITHUB_REF` availability inside
  `ACTIONS_RUNNER_HOOK_JOB_STARTED` is documented by GitHub but not
  empirically verified on the Mac host from this Linux scoping environment.
  The guard fails closed if either is absent. The operator install step checks
  the hook's "Set up runner" log for both variables before relying on it; if
  the hook lacks them, a wrapper must export them before the guard runs.
- The `pull_request_target` head-checkout rule is a static text heuristic; its
  fixture bites prove detection, not runtime behavior.
- Runner-group limits and org settings are unknown to the driver's token (no
  org admin) and are documented for the operator to check, not asserted by
  code.
- SHA pins are checked for shape only (40-hex plus `# vX.Y.Z`); tag-to-SHA
  identity is confirmed at pin time with `git ls-remote --tags`.

## Validation

- `bash tools/ci-workflow-test.sh` passes on the live workflows and its three
  new fixture bites fail as specified (run at implementation).
- `bash tools/ci-runner-guard/test.sh` passes under the stubbed environment
  (run at implementation).
- `bash tools/spec-lint.sh` passes with SPEC-069 and its TDD index row.

## Version History

| Date | Change |
|------|--------|
| 2026-12-27 | CDT-954: SPEC-069 Mac Mini CI Runner — Fork-PR Workflow Gate, SHA-Pinned Actions, Job-Started Guard, and Operator Settings registered — index row (Status DRAFT). |
