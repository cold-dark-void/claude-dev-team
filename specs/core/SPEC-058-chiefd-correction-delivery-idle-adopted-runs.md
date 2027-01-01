# SPEC-058: Chiefd Correction Delivery to Idle and Adopted Runs

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-18

**Covers**: `control-plane/agent/agent.go` (`deliverSteers`, `steerBoundaryOpen`,
`steerDelivery`, `closeOpenSteers`, `closeSteerFailedReason`),
`control-plane/agent/adopt.go` (`adoptRun`, `attachShim`, `adoptLegFailed`),
`control-plane/agent/shim.go` (`ShimRunner.Adopt`, `shimProcess.Steer`),
`control-plane/shim/` (idle/status reading across reattach, if needed),
`control-plane/hostadapter/capture.go` (`ToolBoundary`, `TurnEndTS`,
`SteerAnswer`, `ArmSteerAnswer`, idle reading), tests under
`control-plane/agent/`, `control-plane/hostadapter/`, and `control-plane/shim/`
(new regression proof).

---

## Overview

On 2026-12-18 a post-deploy check of CDT-855 (v2.9.59, chiefd 0.9.42 @d4d82f17)
failed on CDT-867. The run halted for a render-review gate at 04:50:03Z; its
Grok session's last event was `turn_ended completed` with no subagent running.
At 04:55:11Z `POST /v1/runs/CDT-867/corrections` answered `queued`, chiefd
journaled `run_resumed` then `side_effect agent.steer` intent seq 73164
(`session/prompt`, request id 3). At 04:55:15Z a takeover adopted attempt 1
(lease token 2, new owner). At 04:59:51Z a second correction landed as seq
73176 (request id 4). Ten minutes later both still read `queued`, with no
outcome and no `failed` row; the session never received either prompt; the run
read `running` and not `needs_operator`. A stop at 05:01:06Z closed the run
for the operator.

Reading the shipped code against the read-only CDT-867 journal (seqs 73160–73182)
shows two causes that compose:

1. **Idle session has no boundary to wait for.** `steerBoundaryOpen` opens only
   when a captured tool-boundary stamp or turn-end stamp is at or after the
   intent row's `queuedTS`. On an idle session the last turn ended at 04:50:03Z
   — before both intent stamps (04:55:11Z and 04:59:51Z) — and no further tool
   or turn-end frame ever arrives because nothing prompts the session. The gate
   stays closed forever.
2. **Adoption starts with an empty capture.** After the chiefd restart the new
   `Capture` decodes only the shim gap buffer, which is empty because the
   session emitted nothing while idle; `ToolBoundary` and `TurnEndTS` both read
   `""` (a host that has streamed no frame yet), so the gate is closed on the
   adopted supervision too. The shim stores only the newest in-flight request
   id, not an idle/turn-end reading.
3. **The bounded-failure close never starts for an unwritten frame.** The
   five-minute `SteerAnswerWait` runs only from a frame write stamp recorded in
   `sd.written`; a correction the boundary gate never lets out has no bound and
   no sweeper, so it reads `queued` indefinitely and never turns the run
   `needs_operator`.

## Design decision

**A queued correction to an idle session is written as a new `session/prompt`
at once (next supervision tick), including after a takeover, and any queued
correction that cannot be delivered closes `failed` with a named reason within
a bounded time.**

- The boundary gate gains an **idle** reading: a run whose session has no open
  tool call and whose last stream event is its turn-end frame is idle, and a
  correction queued to an idle session is written on the next tick without
  waiting for a new boundary frame.
- The idle reading survives takeover: the adopted runner (shim reattach) can
  tell chiefd the session is idle (replayed/preserved turn-end reading,
  shim-reported idle state, or an equivalent reading) so corrections queued
  before adoption and after adoption both deliver.
- A queued correction with no delivery past a named bound closes `failed` with
  a named reason; a failed correction on a non-terminal run reads
  `needs_operator: true` while it is unacknowledged and no progress follows
  its failure stamp (CDT-855 AC2; cleared by SPEC-057 `### CDT-888` AC2). No
  new event kind and no new halt reason.
- Mid-turn corrections keep the existing boundary gate: a correction queued
  while a tool call is open is not injected mid-block.

Considered and rejected:

- **Deliver every queued correction on every tick** — the host drops a
  mid-turn `session/prompt` (the S29 recording); the boundary gate stays for a
  busy session and only the idle reading bypasses it.
- **A new halt reason for a failed or undeliverable correction** — closed
  vocabulary; `needs_operator` and the existing `agent.steer` outcome carry it.
- **Retry an unanswered frame** — a fresh frame on the same idle session needs
  a new request id and the answer/error semantics already shipped in SPEC-057.

## Acceptance criteria

### CDT-874

- **AC1.** A correction queued (`POST /v1/runs/{id}/corrections` → `queued` +
  `agent.steer` intent row) to a run whose fake Grok ACP session is idle (the
  stream decoded its `turn_ended` frame and no tool call is open) is written as
  a `session/prompt` frame on the next supervision tick without waiting for a
  new tool-boundary or turn-end frame. When the host answers that frame's
  request id, chiefd journals `agent.steer` outcome `delivered: true,
  injected: true, at: <answer stamp>, request_id: <n>`, the session echoes the
  correction text, and the request id is distinct from the premise/handshake
  and prior steer ids. CDT-972 amendment: when the capture latch is cleared, the
  idle reading comes from the session's structured event/update/subagent records;
  a newest `turn_ended` with no live turn, open tool call, or running subagent
  opens delivery even when the turn ended before the correction's queue stamp.
  Verify: bash control-plane/test.sh
- **AC2.** After a chiefd restart/takeover (shim reattach; `adopted attempt N`),
  an adopted runner whose session was already idle before the adoption delivers
  corrections queued before the adoption (intent persisted in the journal) and
  corrections queued after the adoption, at the first tick and without waiting
  for a post-adoption boundary frame; the idle reading survives reattach, no
  correction is delivered twice, and request ids stay unique across the restart.
  The same structured idle reading applies to a halted or parked adopted run when
  the capture latch was cleared; adoption reuses its live runner rather than
  spawning a replacement.
  Verify: bash control-plane/test.sh
- **AC3.** A queued correction that cannot be delivered reads `failed` with a
  named reason within a bounded time, and a live run with a failed correction
  reads `needs_operator: true` on `GET /v1/runs/{id}` and `GET /v1/runs` while
  it is unacknowledged and no progress stamp is strictly newer than its
  failure stamp (cleared by SPEC-057 `### CDT-888` AC2): (a) an unwritten
  queued correction left undelivered past a named bound (default constant,
  test-overridable seam; production default unchanged) closes `failed` with a
  reason naming the condition; (b) existing refusal, write error, and
  `run ended` closes are preserved; (c) the closed halt-reason vocabulary and
  event kinds are unchanged. A terminal run never reports a correction
  `queued`.  
  Verify: bash control-plane/test.sh
- **AC4.** A committed hermetic Go test under `control-plane/` (run by
  `bash control-plane/test.sh`, temp root, ephemeral port, never the live
  chiefd or journal) covers a halted, idle fake Grok ACP session: a correction
  queued before a takeover adoption and another queued after it are both
  delivered as `session/prompt` and journaled `injected` (or closed `failed`
  within a short test bound when the frame is refused/unanswered), the session
  echoes both texts, and a sibling case proves a correction queued mid-tool-call
  is still not injected mid-block and delivers at the first post-queue
  boundary.  
  Verify: bash control-plane/test.sh
- **AC5.** [process] Root cause is named first from evidence: the ship summary
  (a /release gate artifact) states why neither seq 73164 nor seq 73176 was
  sent (idle session with no boundary to wait for and/or takeover adoption with
  no idle/capture reading), citing the read-only CDT-867 journal (never write
  the live journal). Changes stay inside `control-plane/` only; no new event
  kind or halt reason.
- **AC6.** [process] Ship as a patch with `/release`; post-deploy the driver
  verifies on live chiefd that a correction to a halted, idle run reads
  `injected` and appears in the session. Do not commit run journals, `.db`
  files, or renders. Decision cards: a card recording a driver-sent correction
  uses actor `claude-opus-driver`, decided_by `operator`; autopilot cards stay
  `auto`; never `decided_by: user`; the run never writes an operator or
  `claude-opus-driver` card itself.

## Scope notes

- Filed AC1–AC4 are confirmed and restated testably; AC5 and AC6 bind operator
  answers 1–7.
- Scope question to settle before implementation: the exact idle predicate —
  proposed: turn-end frame decoded and no open tool call (a subagent wait is an
  open tool call, so it stays on the boundary gate). The mechanism by which an
  adopted runner learns the pre-adoption idle state (shim replay/sticky idle
  flag, journaled turn-end reading, or equivalent) is left to implementation
  and proven by AC4; it must not require a new event kind.
- No new event kind, no new halt reason; the close rides the existing
  `agent.steer` outcome row (`delivered: false`, `error`).

## MUST

- A correction queued to an idle session MUST be written as a new
  `session/prompt` at the next supervision tick, never waiting for a boundary
  frame that an idle session will not emit.
- After takeover, an adopted runner MUST deliver corrections queued before and
  after the adoption; the idle reading MUST survive reattach.
- A queued correction that cannot be delivered MUST close `failed` with a named
  reason within a bounded time; a failed correction on a live run MUST make
  `needs_operator: true` while it is unacknowledged and no progress follows
  it, clearing on progress or acknowledgment (SPEC-057 `### CDT-888` AC2);
  the closed halt vocabulary MUST NOT grow.
- A correction queued mid-tool-call MUST still wait for the next tool-boundary
  frame or turn end (no mid-block injection).
- Every proof MUST be hermetic (fake Grok ACP session, temp root, ephemeral
  port). No journal, `.db`, or render is committed; the CDT-867 journal is
  read-only evidence.

## Test

- `bash control-plane/test.sh` — the full control-plane suite, including the
  new CDT-874 regression proof:
  - idle-session delivery: queue after `turn_ended` with no open tool call →
    `session/prompt` written on next tick → `injected` outcome + echo (AC1);
  - takeover: correction queued before adoption and another after adoption on a
    halted, idle fake Grok session → both delivered, no duplicates, ids unique
    (AC2, AC4);
  - bounded failure: unwritten queued correction past a short seam bound →
    `failed` with named reason; live run reads `needs_operator: true` (AC3);
  - mid-tool-call non-regression: correction still waits for the boundary (AC4).
- `bash skills/control-plane/test.sh` — the skill-side suite, post-rebase.

## Validation

- Pre-fix the new proof fails: a correction queued on an idle fake session has
  no boundary stamp at/after its queue stamp and stays `queued` with no outcome;
  the adopted runner's capture holds no idle reading.
- The CDT-867 journal (read-only, seqs 73160–73182) shows both intent rows with
  no outcome and the stop at 05:01:06Z.

## Version History

| Date | Change |
|------|--------|
| 2026-12-20 | Pointer amendment for CDT-888: the failed-correction `needs_operator: true` reading is open only while the correction is unacknowledged and no progress stamp is strictly newer than its failure stamp; progress or the operator's acknowledgment clears it (SPEC-057 `### CDT-888` AC2, full ticket AC set in SPEC-045 `### CDT-888`). |
| 2026-12-18 | CDT-874 scoped (light): created SPEC-058 from the 2026-12-18 post-deploy check of CDT-855 (CDT-867 halted idle session, corrections seq 73164 and 73176 stayed queued across takeover); root-cause hypothesis pinned to the idle boundary gate, the empty post-adoption capture, and the missing bound on unwritten frames. |
