# SPEC-049: Test Container I/O — No Leaked Docker Bind Mounts

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-09

**Covers**: `control-plane/cmd/chiefd/web/conformance/check-geometry.sh`, `control-plane/cmd/chiefd/web/conformance/stage.sh`, `control-plane/cmd/chiefd/web/conformance/stream/test.sh`, `control-plane/cmd/chiefd/web/conformance/stream/live/walk.sh`, `control-plane/cmd/chiefd/web/conformance/probe-docker.sh` (new), `control-plane/cmd/chiefd/web/conformance/lanes-test.sh` (new), `control-plane/cmd/chiefd/web/conformance/stream/README.md`, `skills/spec-tooling/check-container-mounts.sh` (new), `skills/spec-tooling/check-container-mounts-test.sh` (new), `.gitignore`, `.github/workflows/smoke.yml`

---

## Overview

Docker Desktop (WSL backend) keeps one tmpfs mount under
`/mnt/wsl/docker-desktop-bind-mounts/arch/<hash>` for every distinct host
folder a container bind-mounts, and never removes it when the container
exits. On 2026-12-09 the arch distro held 24,857 such mounts and hit
`fs.mount-max`, so every `docker run` failed with "error creating overlay
mount … no space left on device" while the disk had 32 GB free. The
CDT-763 round-7 render halted, and the operator had to restart Docker
Desktop.

The repo's own scripts mint the mounts: each conformance lane creates a
fresh `mktemp -d` staging directory per run (per screen in the geometry
lane) and bind-mounts it. Every run adds at least one arch entry that
never clears until `wsl --shutdown`.

This spec owns the container I/O discipline for every `.sh` script under
`control-plane/` and `skills/`: a container's inputs and outputs flow
through fixed, reused host folders at stable paths — never through a path
that differs between runs — plus the CI lint that keeps it true, the
host-side proof that the leak stopped, and the pre-flight probe that
turns a dead Docker daemon into a halt card instead of a mid-wave
failure.

## Design decisions

- **One fixed folder per tool (AC1 method (a)).** Each lane owns
  `.cache/docker-io/<tool>/` at the repo root (gitignored). `<tool>` is
  the lane's name: `check-geometry`, `stage`, `stream-test`, `walk`. The
  lane creates the folder before its first run, clears it between runs,
  and never deletes and recreates it at a new path.
- **The mounted path is run-stable.** The lane mounts the fixed root
  itself — never a per-run subdirectory. A per-run mounted path would
  mint one new arch entry per run and reproduce the leak one level up.
  Per-run isolation lives below the mounted path: staging lands in
  stable subdirectories (per screen, per viewport) that the lane clears
  at the start of each run. The spike (Task 1) measures whether a second
  mount of a fixed subpath of the same root (`walk.sh`'s `out/`) costs a
  second arch entry or is covered by the parent's entry; the lane keeps
  the two-mount shape only if the entry is fixed-path (one-time) — the
  count is recorded on the ticket either way.
- **Why not `docker create` + `docker cp` for everything (AC1 method
  (b)).** The lanes stage whole trees that chromium reads over
  `file://`, and `walk.sh` runs a four-binary lane inside one container
  against a real chiefd. cp-transport would duplicate every staging step
  and complicate the inner script for no leak benefit once the folder is
  fixed. It stays available for a future lane whose staging is one file.
- **Why not a named volume (AC1 method (c)).** A volume lives in Docker's
  own disk, needs lifecycle management, and is not inspectable with
  plain `ls` next to the code. Nothing here needs it.
- **Same-lane runs are serial.** The clear-between-runs step assumes no
  second run of the same lane is in flight (SPEC-048 M9's live-container
  precedent). Different lanes use different folders, so lanes run
  concurrently safely.
- **The probe fails closed and halts loudly (AC4).** `probe-docker.sh`
  runs `docker run --rm --network=none chief-conformance:cdt-714 true`
  before any wave of container runs. The image is locally present and
  already pinned (AC5) — the probe never pulls and mounts nothing. On
  failure the lane halts non-zero, carries the docker error text, and
  names the operator action: "restart Docker Desktop / wsl --shutdown,
  then rerun". Inside an autopilot run the halt is one halt card through
  `skills/autopilot/append-card.sh` — the ONE existing writer
  (SPEC-033 M13; the mechanism the CDT-763 round-7 render used for the
  docker ENOSPC, and the mechanism CDT-777's recovery ladder consumes).
  A bare run (CI, a human in a terminal) has no card plane; it still
  halts with the same text on stderr and never ends its turn with a
  question.
- **The lint is static and fail-closed (AC2).** Pure bash/grep/awk — no
  Docker. It reads every `.sh` under `control-plane/` and `skills/`,
  joins multi-line commands split with `\`, and fails when a
  `docker run`/`docker create` mounts `-v` a path that is, or is derived
  from, a variable assigned by `mktemp` — including variables assigned
  from another mktemp-derived variable and suffix paths like
  `$VAR/out`, including when the mount source is a producer script's
  stdout whose script mints a mktemp path. It also fails when a scope
  script runs an image other than the two sanctioned ones
  (`chief-conformance:cdt-714`, and the digest-pinned G-02 build image
  `build.sh`/`units.sh` already pin), so AC5 holds statically. It also
  fails any scope script that references
  `docker-desktop-bind-mounts` — no script added by this ticket cleans
  the pre-existing arch-side backlog (AC7).

## MUST

- **M1 — Fixed-folder transport (AC1).** Every `docker run`/`docker
  create` in a `.sh` under `control-plane/` or `skills/` mounts only
  paths that satisfy one of: (a) a fixed, reused host folder at a
  stable path under the repo (default `.cache/docker-io/<tool>/`,
  gitignored, cleared between runs, never deleted and recreated at a
  new path); (b) `docker create` + `docker cp` in/out + `docker rm`;
  (c) a named volume. A path whose value originates from `mktemp` —
  directly, through a variable chain, or through a caller mounting a
  producer script's output — MUST NOT be mounted, directly or
  indirectly. The lane records its chosen method per script on the
  ticket.
- **M2 — Run-stable mounted path.** The mounted host path MUST NOT
  change between runs of the same lane. Per-run state lives below the
  mounted path. The lane MUST clear its fixed folder between runs and
  MUST NOT delete the folder itself.
- **M3 — The static lint (AC2).** `skills/spec-tooling/check-container-mounts.sh`
  exists, runs in the smoke workflow's `chief-conformance` job, and
  fails non-zero on any violation of M1's mount rule inside the
  `.sh` files under `control-plane/` and `skills/`, including commands
  joined with `\` across lines. It MUST be pure bash/grep/awk — no
  Docker, no runtime beyond the repo's own.
- **M4 — The pre-flight probe (AC4).** Every lane that runs containers
  runs `probe-docker.sh` (`docker run --rm --network=none
  chief-conformance:cdt-714 true`) before its first container run and
  before each later wave. On probe failure the lane halts non-zero,
  carries the docker error text, and names the operator action
  ("restart Docker Desktop / wsl --shutdown, then rerun"). Inside an
  autopilot run the halt is one halt card written through
  `skills/autopilot/append-card.sh` — no second card writer. The lane
  MUST NOT end its turn with a question in text. The probe rides the
  lanes named in Covers (`check-geometry.sh`, `stage.sh`,
  `stream/test.sh`, `stream/live/walk.sh`);
  `control-plane/build.sh` and `skills/control-plane/units.sh` are the
  image-build path, are outside M4's scope, and keep their own G-02
  docker-presence checks.
- **M5 — The image stays pinned (AC5).** The probe and every changed
  script keep `chief-conformance:cdt-714` and its current build path
  (the smoke job builds it in-job from the committed Dockerfile per
  SPEC-048 M5 ruling R4). No new image, no `docker pull`.
- **M6 — Behavior unchanged (AC6).** The lanes produce the same
  PASS/FAIL outputs and artifacts as before: the geometry lane's rows,
  the stream test's verdicts, the walk's witnesses. The fix is
  transport-only. No test expectation, threshold, or roster change
  rides this ticket. `lanes-test.sh` runs the three lanes in sequence
  under one exit code and is the single Verify entry for AC6.
- **M7 — SPEC amendments ride the same change.** SPEC-048 M4's
  mount-source sentence and M9, and SPEC-047 AC12/M11's pinned
  invocation, are amended to name the fixed folder — the spec text and
  the code land in one change.

## SHOULD

- A lane SHOULD stage its per-screen trees into stable subdirectories of
  the fixed folder (named after the screen and viewport), so repeated
  runs overwrite the same paths instead of accumulating.
- The lint SHOULD print the file, the line, and the offending variable
  chain on a finding, so a red CI names the fix.
- `probe-docker.sh` SHOULD be one shared helper the lanes source or
  exec, not three copies of the same probe.

## MUST NOT

- A script under `control-plane/` or `skills/` MUST NOT bind-mount a
  path whose value originates from `mktemp` (or any run-unique path),
  whether the mount appears in the same script or in a caller.
- The pinned image, its digest-pinned Dockerfile base, and the chromium
  version gate MUST NOT change (SPEC-048 M4 stands). No new image, no
  image pull.
- No script added by this ticket MUST attempt to clean the ~21,659
  pre-existing arch-side entries; they clear on the next WSL restart
  (AC7).
- The lint MUST NOT need Docker, jq, or any runtime the repo does not
  already use in CI.

## Acceptance criteria

### CDT-785

- **AC1.** No temp-path bind mounts, direct or indirect. No script under
  `control-plane/` or `skills/` causes a container to bind-mount a path
  whose value originates from `mktemp` (or any path that differs
  between runs), whether the mount appears in the same script or in a
  caller (a producer script's staged output mounted by its caller
  counts). Every container input/output flows through one of:
  (a) one fixed, reused host folder per tool at a stable path on the
  repo's own disk (gitignored; default `.cache/docker-io/<tool>/` at
  the repo root), cleared between runs, never deleted and recreated at
  a new path; (b) `docker create` + `docker cp` in/out + `docker rm`;
  or (c) a named volume. The builder picks the method per script and
  records the choice on the ticket.
  Verify: bash skills/spec-tooling/check-container-mounts-test.sh
- **AC2.** A lint step in the existing smoke (or docs-drift) CI job
  fails when any `docker run`/`docker create` line in a `.sh` file
  under `control-plane/` or `skills/` mounts `-v` a path that is, or is
  derived from, a variable assigned by `mktemp` (including multi-line
  commands joined with `\` and suffix paths like `$VAR/out`; variables
  assigned from another mktemp-derived variable count as derived). Pure
  bash/grep — no Docker needed.
  Verify: bash skills/spec-tooling/check-container-mounts-test.sh
- **AC3.** [process] Proof of no leak (operator-run, host-specific). On
  the Docker Desktop/WSL host: run the full conformance render twice
  (all screens, both themes). Before run 1, between runs, and after
  run 2, count tmpfs entries under `/mnt/wsl/docker-desktop-bind-mounts/arch/`
  in `/proc/mounts`. The measurement counter is the set of registered
  host-path hashes attributable to the fixed folders (the T8 hash-set
  attribution method), not the raw registry count — the raw count is
  unmeasurable while other lane runners are live on the host.
  Preconditions: no other containers during the measurement window;
  fixed folders pre-created before run 1. Expected:
  growth over run 1 ≤ number of fixed folders; growth over run 2 = 0.
  Record the three counts on the ticket. Runs on the affected host, not
  CI.
- **AC4.** Docker failures halt with a card. Before each render wave, a
  pre-flight probe `docker run --rm --network=none chief-conformance:cdt-714
  true` runs (a locally present, already-pinned image — never pulls, no
  bind mounts). If the probe fails, the run halts and emits a halt card
  through `skills/autopilot/append-card.sh` — the ONE existing writer
  (SPEC-033 M13) — containing the docker error text and the named
  operator action ("restart Docker Desktop / wsl --shutdown, then
  rerun"). The run must not end its turn with a question in text.
  Verify: bash control-plane/cmd/chiefd/web/conformance/probe-test.sh
- **AC5.** No new images, no image pulls. The probe and all changed
  scripts keep the existing pinned image `chief-conformance:cdt-714`
  and its current build path.
  Verify: bash skills/spec-tooling/check-container-mounts-test.sh
- **AC6.** Behavior unchanged. The refactored lanes produce the same
  PASS/FAIL outputs and artifacts as before (geometry lane rows, stream
  test verdicts, walk witnesses). The fix is transport-only; no test
  expectation, threshold, or roster change rides this ticket.
  Verify: bash control-plane/cmd/chiefd/web/conformance/lanes-test.sh
- **AC7.** Out-of-scope leftovers stay out. The ~21,659 existing
  arch-side entries are not touched; they clear on the next WSL
  restart. No script added by this ticket attempts to clean them — the
  lint fails any scope script that references
  `docker-desktop-bind-mounts` (there is no sanctioned cleanup path).
  The arch-path rule exempts the lint and its own suite — a checker
  must name the path it forbids — so the "any scope script" letter
  applies to the product and lane scripts.
  Verify: bash skills/spec-tooling/check-container-mounts-test.sh

## Test

- `skills/spec-tooling/check-container-mounts-test.sh` — the lint's own
  suite: positive fixtures (mktemp direct, mktemp-derived chain, `\`-
  joined mount, `$VAR/out` suffix, cross-script producer mount), negative
  fixtures (fixed folder, `$PWD`, the G-02 build mount), and the
  image-allowlist rule.
- `control-plane/cmd/chiefd/web/conformance/probe-test.sh` — a fake
  `docker` on PATH (the `skills/control-plane/test.sh` FAKE_BIN
  pattern): a failing probe halts the lane non-zero with the docker
  error text and the operator action; an autopilot card context writes
  exactly one card through `append-card.sh`; a passing probe costs one
  container run and mounts nothing.
- `control-plane/cmd/chiefd/web/conformance/lanes-test.sh` — runs the
  geometry lane, the stream test, and the walk in sequence and exits
  non-zero on the first failure (the operator's one-command replay, and
  AC6's Verify entry).
- The lanes' existing suites stand: `check-geometry.sh` (CI
  `chief-conformance` job), `stream/test.sh`, `stream/live/walk.sh`
  (operator).

## Validation

- The lint runs clean over the whole tree at the changed tip (AC1/AC5
  static proof).
- The probe test suite passes with a fake docker (AC4's halt-and-card
  path without a real daemon).
- The lanes' outputs are byte-comparable to the pre-change run for one
  local replay of the geometry lane and the stream test (AC6 transport-
  only evidence; the walk lane needs a real host run).
- The AC3 double-render proof records the three arch-entry counts on
  the ticket (operator-run; the numbers are host-specific and are not
  asserted in CI).

## Alternatives considered

- **`docker create` + `docker cp` everywhere** — rejected as the default:
  every lane stages a tree, so each run pays two copies and the inner
  scripts grow copy orchestration; the fixed folder is one `mkdir` and
  one `rm -rf` of contents. Kept as an allowed method (AC1 (b)) for a
  future single-file lane.
- **Named volume per lane** — rejected: the state would leave the repo's
  own disk, volume lifecycle (`docker volume rm`) is one more thing the
  operator owns, and CI's ephemeral runners would create and orphan
  volumes every run.
- **Mount a per-run subdirectory of the fixed root** — rejected: the
  mounted host path itself would differ per run, minting one arch entry
  per run — the same leak one level up. Only the run-stable root (and
  walk's fixed `out/` subpath) may be mounted.
- **A periodic cleanup daemon for the arch distro** — rejected: it
  treats the symptom inside Docker Desktop's own namespace, needs host
  tooling the repo's lanes cannot assume, and AC7 rules the existing
  backlog out of scope; `wsl --shutdown` clears it.
- **Keep mktemp but `docker cp` the tree in** — rejected for the lanes:
  `file://` loads and the walk's four binaries all read the tree
  repeatedly during the run; cp-transport adds a copy per run for no
  additional guarantee once the folder is fixed.

## Version History

| Date | Change |
|------|--------|
| 2026-12-09 | CDT-785: SPEC-049 registered — fixed-folder container I/O for the conformance lanes, the static mount lint, the pre-flight probe, and the halt-card path (DRAFT). |
