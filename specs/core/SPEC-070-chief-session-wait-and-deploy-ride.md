# SPEC-070: Chiefd Session-Id Bound, Handshake Retry Backoff, and Deploy Ride Verdict

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-28

**Covers**: `specs/core/SPEC-070-chief-session-wait-and-deploy-ride.md` (new); `specs/core/SPEC-044-chiefd-startup-takeover.md` (`### CDT-889` AC1/AC3 cross-pointers); `specs/TDD.md` (index row); `control-plane/agent/agent.go`, `control-plane/agent/config.go`, `control-plane/agent/reload.go`, `control-plane/agent/prompt.go`, `control-plane/agent/adopt.go`, `control-plane/agent/cdt957_session_wait_test.go` (new); `control-plane/queue/caps.go`, `control-plane/queue/queue.go`, `control-plane/queue/cdt957_session_wait_test.go` (new); `control-plane/chief/ladders.go`, `control-plane/chief/api.go`, `control-plane/chief/chief.go`, `control-plane/chief/recovery.go`, `control-plane/chief/cdt957_handshake_backoff_test.go` (new), `control-plane/chief/actions_test.go`, `control-plane/chief/cdt860_runner_test.go`, `control-plane/chief/cdt889_reload_test.go`, `control-plane/chief/cdt918_premise_ladder_test.go`; `control-plane/hostadapter/matrix.go`, `control-plane/hostadapter/hostset/hostset.go`; `skills/control-plane/setup.sh`, `skills/control-plane/test.sh`; `docs/commands/setup.md`

---

## Overview

On 2026-12-28 (18:36–19:00Z) CDT-956 failed to start three times
(CDT-956, -r2, -r3), each `halted:handshake_failed` with the detail
`no captured session id within 30s: the host never answered the client
handshake`. Grok did answer, just late under box load (load average 32 on
32 CPUs): for r3 (`~/.grok/logs/unified.jsonl`, pid 4144999) chiefd sent the
handshake at 19:00:04, Grok began `session/new` at 19:00:12.547, its model
catalog was ready at 19:00:12.616, and `session created` / `response_ready`
landed at 19:00:42.779 — past chiefd's fixed 30 s bound.

Three costs came out of that window:

1. `DefaultPremiseSessionWait` (`control-plane/agent/agent.go:103`) is a
   fixed 30 s constant and nothing in `cmd/` sets `Agent.PremiseSessionWait`
   — a fresh Grok `session/new` has no per-host bound.
2. The bound counts from the handshake write past a host that is alive and
   streaming `_x.ai/session/setup` phase notifications, so a slow but working
   host is halted mid-setup.
3. `ScanHandshakes` retries on the next watch tick, straight back into the
   same overload, and the failed start broke the v2.10.53 chiefd self-deploy:
   the ride check counted CDT-956-r2's halt and rolled the deploy back even
   though the new chiefd served 0.9.87 at `6ea1acd5` and passed currency.

Grok and its config are not changed; this is chiefd's bound, retry, and ride
verdict.

## MUST

- The session-id wait for a fresh `session/new` start MUST be per host: Grok
  (`grok`) defaults to 120 s; every other host keeps `DefaultPremiseSessionWait`
  (30 s). The `session/load` reload bound (SPEC-044 `### CDT-889` AC1) MUST
  stay unchanged.
- The per-host bound MUST be overridable from the Model-map layers
  (`$MROOT/.claude/dev-team/models.local.json` > `$MROOT/.claude/dev-team/models.json`
  > `~/.claude/dev-team/models.json`) through the top-level object
  `host_session_wait_s` (host name → integer seconds ≥ 1), read with the same
  layer precedence and keyed-object reader as `host_run_limit`
  (`control-plane/queue/caps.go`). An absent, `null`, or empty entry MUST
  resolve to the host default; an invalid value MUST resolve to the host
  default plus one diagnostic note naming the key and MUST NOT refuse a start.
- The bound in force MUST be readable over HTTP: `GET /v1/version` carries
  `session_wait_s` naming each known host's bound in force.
- The wait MUST anchor on host liveness: the clock anchor MUST be the newest
  byte the host wrote to the run's captured stream (the capture's last-output
  stamp, which includes Grok's `_x.ai/session/setup` phase notifications),
  falling back to the handshake write stamp when the host has written nothing.
  A host that writes nothing for the whole bound MUST still halt
  `handshake_failed` at that bound.
- `ScanHandshakes` MUST wait at least 60 s from the halt row's timestamp
  before its one per-boot automatic `handshake_failed` retry, journaling no
  retry row and no operator question inside the backoff. The per-boot
  allowance, the operator question on a second failure, and
  `RetryBudgets["handshake_failed"] = 1` MUST stay unchanged.
- The ride check MUST treat a ride-window `handshake_failed` halt of a run
  that never had a session as a named WARN, not a FAIL: a deploy whose only
  failing row is that halt does not roll back. A ride-window halt of a run
  that had a session stays a FAIL that rolls back as shipped.
- No new event kind, no new halt reason, no schema bump; Grok's own config
  is not changed.

## Acceptance criteria

### CDT-957

- **AC1.** The session-id wait for a fresh `session/new` start is per host:
  Grok (`grok`) defaults to 120 s and every other host keeps
  `DefaultPremiseSessionWait` (30 s); the `session/load` reload bound
  (SPEC-044 `### CDT-889` AC1) is unchanged. The bound applies to both the
  handshake halt and the premise's captured-session-id poll for the run
  (`sessionIDWait`), and the halt detail names the bound in force. Proof: a
  fake Grok ACP host whose `session/new` response lands 45 s after the
  handshake write starts the run successfully — session id captured in
  `agent.session`, premise delivered, no `handshake_failed` halt — on an
  injected clock; the same test fails on the pre-fix 30 s constant.
  Verify: bash control-plane/test.sh
- **AC2.** A host that never answers halts at the bound in force: a fake Grok
  host that writes nothing and never answers `session/new` lands
  `halted:handshake_failed` when the configured bound elapses (not before, not
  after), the detail names that bound, and the slot is released; the same on
  an overridden bound. A non-Grok host halts at the 30 s default.
  Verify: bash control-plane/test.sh
- **AC3.** The per-host bound is overridable from the Model-map layers and
  the bound in force is served over HTTP. The top-level object
  `host_session_wait_s` (host name → integer seconds ≥ 1) is read from the
  layers `$MROOT/.claude/dev-team/models.local.json` >
  `$MROOT/.claude/dev-team/models.json` > `~/.claude/dev-team/models.json` by
  one reader shared by `control-plane/agent` and `control-plane/chief`, with
  the same keyed-object reader as `host_run_limit`; the first layer naming the
  host wins; absent, `null`, or `""` resolves to the host default; an invalid
  value (non-integer, below 1) resolves to the host default with one
  diagnostic note naming `host_session_wait_s` and never refuses a start.
  `GET /v1/version` carries `session_wait_s`, an object naming each known host
  (`claude-code`, `grok`, `omp`, `mini-swe`) and its bound in force: a fixture
  `{"version":1,"host_session_wait_s":{"grok":90}}` answers `grok` 90, an
  absent key answers `grok` 120 and the other hosts 30, and an invalid value
  answers the host default plus the one note.
  Verify: bash control-plane/test.sh
- **AC4.** A live host that keeps writing setup output is not halted: the
  wait's clock anchor is the newest byte the host wrote to the run's captured
  stream (the capture's last-output stamp, which includes Grok's
  `_x.ai/session/setup` phase notifications), falling back to the handshake
  write stamp when the host has written nothing. Proof on the injected clock:
  a fake Grok host that streams setup-phase frames past the bound and answers
  `session/new` before a full bound of silence since its last write starts
  successfully; a host that writes nothing for the whole bound halts at the
  bound (AC2); a host that goes silent for a full bound after its last write
  halts `handshake_failed` at last-write + bound.
  Verify: bash control-plane/test.sh
- **AC5.** The `handshake_failed` retry ladder does not retry into the same
  overload: `ScanHandshakes` waits out the backoff from the halt row's
  timestamp before each automatic retry (injected clock), journaling no retry
  row and no operator question inside the backoff. `SPEC-080 ### CDT-962` AC1
  amends the schedule to the 3-retry 30 s / 2 min / 5 min backoff, the
  per-boot allowance of 3 (`DefaultHandshakeRetriesPerBoot = 3`), the operator
  question after the third failure, and `RetryBudgets["handshake_failed"] = 3`;
  the per-boot (never lifetime) allowance stays.
  Verify: bash control-plane/test.sh
- **AC6.** A deploy whose only failing row is a ride-window halt of a sessionless
  run does not roll back, and the ride check names it. In the ride verdict, a
  ride-window `halted:handshake_failed` for a run whose journal carries no
  `agent.session` row is a WARN naming the run id, the halt reason, and that
  the run never had a session; when every other verify row passes,
  `controlplane.chiefd.ride` is WARN, `controlplane.chiefd.rollback` does not
  run, the new chiefd stands, and verify exits 0. A ride-window halt of a run
  that had a session (the `session/load` reload bound expiry) stays a FAIL
  that rolls back as today. Proof: hermetic `skills/control-plane/test.sh`
  fixtures for both shapes.
  Verify: bash skills/control-plane/test.sh
- **AC7.** Spec and docs truth: `docs/commands/setup.md` § `control-plane`
  names `host_session_wait_s`, its Model-map layer precedence, and Grok's
  120 s default; `specs/core/SPEC-044-chiefd-startup-takeover.md`
  `### CDT-889` AC1 names the per-host `session/new` start bound (Grok 120 s)
  and points at SPEC-070, and AC3 states the sessionless-halt WARN verdict;
  `specs/TDD.md` registers SPEC-070; `bash skills/docs-drift/test.sh` passes.
  Verify: bash skills/docs-drift/test.sh
- **AC8.** [process] Post-deploy, the driver verifies on the installed chiefd
  after the release that a run routed while the box is busy (load average at
  or above its CPU count) starts and reaches its captured session without a
  `handshake_failed` halt; the reading (run id, bound in force from
  `/v1/version`, captured session id) is recorded in this spec's Validation
  and attached to Linear CDT-957.
- **AC9.** [process] Shipped as one patch release with `/release` on the
  2.10.x plugin line: `bash control-plane/test.sh` and
  `bash skills/control-plane/test.sh` green before the release, the plugin
  version triple and `control-plane/VERSION` bumped above baseline, no run
  journal, `.db` file, render, or shell/SQL-named file committed, and decision
  cards follow the operator answers (driver-relayed correction: actor
  `claude-opus-driver`, `decided_by: operator`; autopilot-passed gate:
  `decided_by: auto`; never `decided_by: user`).

## Scope notes

- Filed criteria 1–5 map to AC1–AC6: criterion 1 → AC1 + AC2 + AC3, criterion
  2 → AC4, criterion 3 → AC5, criterion 4 → AC6, criterion 5 → AC8. AC7 and
  AC9 carry the spec/docs truth and the patch release. AC2, AC4, AC5, AC7 were
  added because the ticket's "What to build" implies them without an AC.
- Setting home resolved: the override lives in the Model-map layers as the
  top-level object `host_session_wait_s` (host-keyed), because the ticket asks
  for "the same layer as `host_run_limit`" and a per-host bound needs host
  keys; the project config (`config.json`, CDT-909's home for the scalar
  `premise_turn_begin_wait_s`) carries no host-keyed map. The shipped Grok
  default is 120 s; every other host keeps 30 s; the `session/load` reload
  bound is untouched.
- Observability resolved: the ticket allows `/v1/version` or `/v1/hosts`;
  there is no `/v1/hosts` today, so the bound in force rides the existing
  `GET /v1/version` as `session_wait_s`.
- Retry backoff resolved: the ticket allows "waits for load to drop (or backs
  off at least 60 s)"; the testable contract is the 60 s floor from the halt
  row's timestamp on the injected clock. A host load-average extension may be
  added but no AC depends on host load.
- Ride verdict resolved: "never had a session" is read from the run's journal
  — no `agent.session` row for the run. The session-bearing reload halt
  fixture in `skills/control-plane/test.sh` (detail "the session/load reload
  expired its bound") stays a FAIL and rollback.
- Out of scope: Grok or its config, `session/load` reload sizing, the
  `DefaultPremiseTurnBeginWait` / `premise_turn_begin_wait_s` window
  (CDT-909), the `premise_undelivered` ladder (CDT-918), new event kinds,
  schema bumps, and any other halt or recovery ladder.

## Test

- `bash control-plane/test.sh` — the new `cdt957_*_test.go` proofs in
  `control-plane/agent`, `control-plane/queue`, and `control-plane/chief`
  (AC1 per-host default and 45 s delayed answer, AC2 never-answers halt at
  the bound, AC3 Model-map override + `/v1/version` bound in force, AC4
  liveness anchor, AC5 60 s ladder backoff).
- `bash skills/control-plane/test.sh` — AC6 ride WARN for a sessionless
  `handshake_failed` halt with no rollback, and the session-bearing rollback
  fixture unchanged.
- `bash skills/docs-drift/test.sh` and `bash tools/spec-lint.sh` — AC7 docs,
  spec registration, and AC grammar.

## Validation

- Incident evidence (2026-12-28, 18:36–19:00Z): CDT-956, -r2, -r3 each
  `halted:handshake_failed` "no captured session id within 30s: the host
  never answered the client handshake"; Grok r3 (pid 4144999,
  `~/.grok/logs/unified.jsonl`): handshake 19:00:04, `session/new` 19:00:12.547,
  model catalog ready 19:00:12.616, `session created` / `response_ready`
  19:00:42.779 — past chiefd's 30 s halt; box load average 32 on 32 CPUs.
- Code audit at scope time (`6ea1acd5`): `DefaultPremiseSessionWait = 30 * time.Second`
  (`control-plane/agent/agent.go:103`); `Agent.PremiseSessionWait` (`:185`) is
  the test seam with no `cmd/` setter; `sessionIDWait` (`control-plane/agent/reload.go:143`)
  returns the reload bound or `premiseSessionWait()`; `handshakeHaltCause`
  (`control-plane/agent/agent.go:2333`) compares `now - hs.since >= wait`
  with no host-byte anchor; `ScanHandshakes` (`control-plane/chief/ladders.go:439`)
  retries on the next tick with no backoff; `cp_row_rides`
  (`skills/control-plane/setup.sh:2137`) FAILs on any `halted:*` and
  `cp_row_rollback` runs on any `N_FAIL > 0`.
- Proof design: hermetic fake Grok ACP hosts over the recorded
  `control-plane/hostadapter/testdata/grok-acp-session-frames.jsonl` shape
  with an injected clock; hermetic setup fixtures for the ride rows; no live
  model, no Grok config change.

## Version History

| Date | Change |
|------|--------|
| 2026-12-28 | CDT-957: scoped (light) — filed criteria confirmed and rewritten as AC1–AC6 (per-host 120 s Grok default with 45 s fake-host start, never-answers halt at the bound, `host_session_wait_s` override with `/v1/version` display, host-byte liveness anchor, 60 s handshake retry backoff, sessionless ride-halt WARN with no rollback); AC7–AC9 added (spec/docs truth, `[process]` post-deploy busy-box route check and patch-release rules). |
