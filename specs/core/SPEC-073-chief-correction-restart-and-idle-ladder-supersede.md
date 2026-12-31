# SPEC-073: Chiefd Correction Restart After a Halted Turn and Idle-Ladder Supersede Rule

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-30

**Covers**: `specs/core/SPEC-073-chief-correction-restart-and-idle-ladder-supersede.md` (new); `control-plane/chief/attempts.go`, `control-plane/chief/board.go`, `control-plane/chief/boardcache.go`, `control-plane/chief/chief.go`, `control-plane/chief/correction_restart.go`, `control-plane/chief/detail.go`, `control-plane/chief/halts.go`, `control-plane/chief/cdt958_idle_supersede_test.go`, `control-plane/chief/cdt958_restart_test.go`, `control-plane/hostadapter/capture.go`, `control-plane/hostadapter/cdt958_decode_test.go`, `specs/core/SPEC-045-web-ui-v2-operator-actions.md` (`### CDT-956`), `specs/core/SPEC-068-chiefd-superseded-run-recovery.md` (`### CDT-920`, `### CDT-921`), `specs/core/SPEC-060-control-plane-test-hermeticity.md`, `specs/core/SPEC-058-chiefd-correction-delivery-idle-adopted-runs.md`; `specs/TDD.md`

---

## Overview

On 2026-12-29 (CDT-904-r3, friction case S184) a correction sent to a halted
run never reached its session:

1. 22:05:18Z chiefd halted CDT-904-r3 on its own `workflow_halt` card
   (plan-approve, approval-wait). The host turn ended `cancelled` at 22:05:54Z
   with a tool call the harness halted as `user_cancel`.
2. 22:11:14Z the driver sent a correction. chiefd resumed the run, granted the
   slot, and sent `session/prompt` (`agent.steer` request 15). The grok agent
   process (pid 4064412) stayed alive.
3. 22:16:15Z the steer ended `delivered:false`, error
   `no delivery within 5m0s: the queued correction was never written to the
   session`. A resend (request 16) also went nowhere.
4. In the same 22:11:15Z tick the `idle_turn` recovery ladder skipped the run
   with `superseded; attempt CDT-904-r8` — an old duplicate the driver had
   stopped. The CDT-956 carrier rule had not reached the recovery skip.
5. The driver fixed it by hand: `POST /suspend`, then `POST /resume`. A new
   grok agent started on the same session and the queued ruling arrived at
   once.

The two defects compose: a live agent whose host turn was cancelled accepts
no `session/prompt`, and the recovery ladder skipped the live attempt because
a stopped later attempt looked newer.

## Design decisions

- **Restart the runner, never a hand verb.** When a steer is not delivered
  within its deadline and the agent process is still alive, chiefd restarts
  the runner on the same session through the shipped suspend-and-resume path
  and delivers the queued correction. One `repair` row records the restart.
- **Detection is mechanical.** The failure is detected from the steer outcome
  and the session file (a cancelled host turn with the agent process alive),
  never from model output and never from model-specific strings.
- **One restart, then one halt.** At most one automatic restart lands per
  correction episode; a restart that also fails does not loop and surfaces
  one clear operator-facing halt carrying the exact text
  `correction not delivered after runner restart`. No new halt reason or
  event kind is added — the halt rides the closed vocabulary (proposed:
  `halted:stalled` with that detail) and the `repair` kind.
- **Same carrier rule as CDT-956.** The `idle_turn` recovery ladder's skip
  uses the CDT-956 carrier predicate: a later stopped attempt
  (`halted:operator_halt`, `failed`, archived) never supersedes a live run.
  The board's `superseded_by` and the ladder skip read one shared predicate,
  never a second supersede implementation.

## MUST

- A correction whose steer closes undelivered while the agent process is still
  alive MUST cause chiefd to restart the runner once on the same session
  through the suspend-and-resume path and deliver the queued correction,
  journaling one `repair` row; no operator suspend or resume is needed.
- The restart MUST keep the run id, attempt number, and session id unchanged,
  and MUST NOT restart more than once per correction episode.
- A restart that also fails MUST surface exactly one operator-facing halt whose
  text is `correction not delivered after runner restart`; no second restart,
  no second halt or question row, and no new halt reason.
- The `idle_turn` recovery ladder MUST NOT skip a live run because a later
  stopped attempt exists; the skip MUST use the CDT-956 carrier rule shared
  with `GET /v1/runs`.
- Detection MUST come from the steer outcome and the session file, with no
  model-specific strings or model-output parsing.
- Proof MUST be hermetic: fake host, temp journal/root, ephemeral port, temp
  chiefd only; the live `dev-team-chiefd`, its journal, and the real model
  server are never touched.
- No new event kind, halt reason, schema bump, retry-budget row, lifecycle
  vertex, or UI page.

## Acceptance criteria

### CDT-958

- **AC1.** A fake host that accepts no `session/prompt` after a cancelled turn
  gets its correction delivered by chiefd itself: with the agent process still
  alive, a steer that closes undelivered past its deadline causes chiefd to
  restart the runner once on the same session through the suspend-and-resume
  path, re-deliver the queued correction, and journal one `repair` row naming
  the restart; the run id, attempt number, and session id are unchanged, the
  correction closes `injected` (host answer or delivery witness), and no
  hand-written suspend or resume is sent.  
  Verify: bash control-plane/test.sh
- **AC2.** A stopped later attempt never supersedes a live run in the
  `idle_turn` recovery ladder: with a live running attempt carrying the idle
  finding and a later stopped attempt of the same ticket (`halted:operator_halt`
  or `failed`, archived or not), the ladder still acts on the live attempt
  (nudge, second nudge, or question) and journals no `superseded` skip; the
  skip reads the same CDT-956 carrier rule the board serves as `superseded_by`,
  and a newer live or result-bearing attempt still supersedes.  
  Verify: bash control-plane/test.sh
- **AC3.** A restart that also fails reports one clear halt to the operator:
  at most one automatic restart is attempted per correction episode, and when
  the correction is still undelivered after it, chiefd lands exactly one halt
  whose detail carries the exact text
  `correction not delivered after runner restart` (existing closed halt
  reason, `stalled` proposed; no new reason), the run reads
  `needs_operator: true`, and later watch ticks write no second restart, halt,
  or question row.  
  Verify: bash control-plane/test.sh
- **AC4.** Detection and proof are mechanical and hermetic: chiefd detects the
  failure from the steer outcome and the session file (cancelled host turn,
  agent process alive), with no model-specific strings and no model-output
  parsing; every proof runs against a fake host, temp journal/root, ephemeral
  port, or temp chiefd, and never touches the live `dev-team-chiefd`, the live
  journal, or the real model server.  
  Verify: bash control-plane/test.sh
- **AC5.** Scope and closed vocabulary stay bounded: the diff touches
  `control-plane/` and the spec/index files only; the restart reuses the
  shipped suspend-and-resume path and the `repair` kind, the ladder skip
  reuses the CDT-956 carrier predicate rather than a second supersede
  implementation, and no event kind, halt reason, schema version, retry
  budget, lifecycle vertex, or UI page is added.
- **AC6.** [process] Ship as one patch with `/release` and no driver halt:
  `bash control-plane/test.sh`, `bash tools/spec-lint.sh`, and
  `bash skills/docs-drift/test.sh` pass; `control-plane/VERSION` bumps where
  the diff touches `control-plane/`; the plugin version triple matches; the
  release commit subject ends `(CDT-958)`; no run journal, `.db`, render, or
  file whose name is shell or SQL text is committed. Decision cards: a card
  recording an answer the driver relayed as a correction uses actor
  `claude-opus-driver` and `decided_by: operator`; an autopilot-passed gate
  stays `decided_by: auto`; never write `decided_by: user`.

## Scope notes

- AC1–AC3 confirm and restate the filed acceptance criteria; AC4–AC5 bind the
  operator answers (fake host and temp chiefd, no model-specific strings), and
  AC6 is the release process AC.
- Scope question to settle before implementation: the exact closed halt
  reason that carries `correction not delivered after runner restart` —
  proposed `halted:stalled` with that detail, since `stalled` is the existing
  runner-failure reason and the vocabulary is closed. If a `repair` question
  row is chosen instead, AC3 still requires exactly one operator reading with
  that exact text and no new vocabulary.
- The session-file reading that identifies a cancelled host turn is an
  implementation detail proven by AC4; it must not parse model output.
- SPEC-076 AC1 (CDT-963) supersedes the cancelled-turn + session-file detection
  in AC1 and AC4: detection now keys on `delivered:false` alone, and the
  session-held reading prevents a restart only when the session already holds
  the correction. The cancelled-turn reading is historical context, not a gate.

## Test

- `bash control-plane/test.sh` — full control-plane suite, including the new
  CDT-958 proofs: undelivered-correction restart and delivery with a `repair`
  row (AC1); idle-ladder action with a stopped later attempt (AC2); failed
  restart halt text and idempotency (AC3); detection and fake-host
  hermeticity (AC4).
- `bash tools/spec-lint.sh` and `bash skills/docs-drift/test.sh` — spec,
  TDD index, and cross-pointer prose.

## Validation

- Incident evidence (2026-12-29, CDT-904-r3, S184): halt at 22:05:18Z, host
  turn `cancelled` at 22:05:54Z, correction resumed 22:11:14Z, steer failed
  `delivered:false` `no delivery within 5m0s` at 22:16:15Z, idle ladder skip
  `superseded; attempt CDT-904-r8`, hand suspend/resume recovered the ruling.
- Code audit: `control-plane/chief/attempts.go` `supersededBy`/`higherAttempt`
  still counts a later stopped attempt, and `control-plane/chief/ladders.go`
  calls it from `skipSupersededOrLive`; `control-plane/agent/agent.go`
  `deliverSteers` closes a steer undelivered with no automatic restart leg.
- Proof design: hermetic fake host with a cancelled turn and temp journal,
  injected clock, no live chiefd or model server.

## Version History

| Date | Change |
|------|--------|
| 2026-12-30 | CDT-963 rework: recorded that SPEC-076 AC1 supersedes the cancelled-turn + session-file detection in AC1/AC4; detection is keyed on `delivered:false` alone. |
| 2026-12-30 | CDT-958 scoped (light): created SPEC-073 from the 2026-12-29 CDT-904-r3 incident; AC1–AC3 confirmed and restated (restart runner on same session and journal one `repair` row; idle-ladder supersede rule matches CDT-956; single halt `correction not delivered after runner restart`); AC4–AC5 added for mechanical detection/hermeticity and closed-vocabulary scope; AC6 `[process]` patch release with `/release`. |
