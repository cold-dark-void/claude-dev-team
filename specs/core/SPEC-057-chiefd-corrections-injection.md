# SPEC-057: Chiefd Correction Injection — A Queued Steer Reaches the Session or Fails With a Reason

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-17

**Covers**: `control-plane/agent/agent.go` (`deliverSteers`, `steerBoundaryOpen`,
`workflowEnd`, `runnerExit`, `completeRun`, `noteFrameID`, `armSteerAnswer`,
`capturedSteerAnswer`), `control-plane/hostadapter/capture.go` (`noteResponseAnswer`,
`ToolBoundary`, `SteerAnswer`), `control-plane/hostadapter/adapter.go` (`Steer`,
`nextSeq`, `seedSeq`), `control-plane/chief/chief.go` (`CorrectionReport`,
`correctionReports`), `control-plane/chief/board.go` (`liveWorkNeeds`),
`control-plane/chief/api.go` (`apiCorrect`, new read-only corrections list route),
`control-plane/agent/prompt.go` (premise frame request id), tests under
`control-plane/agent/` and `control-plane/chief/` (new regression proof).

---

## Overview

On 2026-12-17 the driver sent a correction to CDT-834 at 12:53:11Z while the run was
inside a blocking tool call (opened 12:37:06Z, a QA subagent wait, closed 12:58:58Z).
`POST /v1/runs/CDT-834/corrections` answered `{"state":"queued"}` and chiefd journaled
the `agent.steer` intent at seq 18976. The run then made many more tool calls and turns
through QA, the ship council, `/release`, and the Linear close, and
`run_completed` at 14:30:28Z (`signal: banner`). No `agent.steer` outcome row ever
landed: the correction stayed `queued` for 97 minutes, the Grok session's
`chat_history.jsonl` never carried the tag, and the run completed without it. The
driver could not see the drop: `GET /v1/runs/{id}/corrections` answered 405, and
`GET /v1/runs/CDT-834` reads `corrections[0].state: "queued"` on a completed run.

CDT-828 moved the write to the next tool boundary or turn end and closed the pair on
the host's answer to the frame's own request id. It has no bound on that answer, no
failed close for a refused answer, and no completion guard. The root cause is named
from the reproduction first (operator answer 1): the frame is a duplicate request id
(`id: 1` collides with the in-flight premise `session/prompt` whose id is
`attempt == 1`), the host never answers it, `noteResponseAnswer` ignores a JSON-RPC
error answer, `deliverSteers`'s written branch waits forever, and `workflowEnd`'s
banner leg completes the run without checking pending steers.

## Design decision

**A correction is queued journal-first and reaches one of two closed ends before the
run can complete: `injected` (the host answered the frame's own request id, or the
session stream delivered the correction — `### CDT-888` AC1) or `failed` with a named
reason (write error, host error answer before the witness, no witness and no answer
past the bound, or run ended).**

- The steer frame uses a request id unique across the run's outline — never the
  in-flight premise id (`Adapter.Steer`/`nextSeq` seeded from the premise, or the
  premise frame and steer frame sharing one allocator).
- `noteResponseAnswer` records a JSON-RPC error answer for an armed id as a refused
  correction; `deliverSteers` closes the pair `delivered: false` with the host's
  message.
- An answered-wait bound (named constant, default 5 minutes, test-overridable)
  closes an unanswered written frame `failed` with a named reason.
- `workflowEnd`/`runnerExit`/`completeRun` refuse to journal `run_completed` while an
  `agent.steer` intent has no outcome: they close it `failed` with reason
  `run ended` first. A terminal run never serves a correction `queued`.
- On Grok ACP a correction the session stream witnesses closes `injected` on the
  witness stamp: a live non-replayed `user_message_chunk` carrying the correction's
  `[correction_seq=<seq>]` tag or text, or a non-replayed turn-begin
  (`session_info_update`) frame stamped after the frame write while the pair is open
  (`### CDT-888` AC1). The first terminal signal wins; a late answer or witness is
  inert; replayed frames never witness.
- A failed correction on a live run makes `needs_operator: true` on the read surface
  (`liveWorkNeeds`) only while it is unacknowledged and no progress stamp is strictly
  newer than its failure stamp; progress (output, a new attempt, or a phase change)
  or the operator's acknowledgment in Chief clears that cause (`### CDT-888` AC2),
  and the closed halt-reason vocabulary is not extended.
- The corrections state is read-only on the read surface: the existing `corrections`
  array on `GET /v1/runs/{id}` and a `GET /v1/runs/{id}/corrections` list route (200,
  same projection, no write). No correction state write rides a GET.
- Proof is a hermetic fake Grok ACP session that sits in a long blocking tool call
  (`tool_call` open, no tool frames until the wait resolves, then several tool calls
  and a completion banner) — never the live chiefd, never the live journal (S49).

Considered and rejected:

- **Rewrite at the next 100 ms tick** — the host still drops a mid-turn prompt; the
  boundary gate stays.
- **Retry on an unanswered frame** — a duplicate-id/refused prompt has no answer to
  retry on; the bounded close plus a unique id is the fix.
- **A new halt reason for a failed correction** — closed vocabulary; the read fold's
  `needs_operator` flag carries the signal, no event kind is added.
- **Unbounded waiting on the frame's answer** — the 97-minute silent queue is the
  defect; the bound plus a failed close is the cure.

## Acceptance criteria

### CDT-855

- **AC1.** A correction queued (`POST /v1/runs/{id}/corrections` → 202
  `{"state":"queued"}` + `agent.steer` intent row) while a fake Grok ACP session is
  inside a long blocking tool call is not injected mid-block; chiefd writes it at the
  first tool-boundary frame stamped at or after the intent row (or the turn end,
  whichever comes first) — the blocking call's tool-completion boundary when it
  returns — using a request id distinct from the in-flight premise frame's id. When
  the host answers that id, chiefd journals `agent.steer` outcome
  `delivered: true, injected: true, at: <boundary/answer stamp>, request_id: <n>` and
  the session echoes the correction text. Proof: the blocking-tool-call test (AC4).  
  Verify: bash control-plane/test.sh
- **AC2.** A correction chiefd cannot inject closes `failed` with a named reason
  within a bounded time, never a silent queue: (a) a write error closes failed with
  the write error; (b) a JSON-RPC error answer to the frame's request id closes failed
  with the host's error message (today it is ignored and the pair stays queued); (c)
  a written frame with no answer past a named bound (default 5 minutes, the test
  injects a short bound through a seam) closes failed with reason naming the bound;
  (d) a correction still queued or with neither answer nor delivery witness when the
  run ends closes failed with reason `run ended` before `run_completed` (AC3). A
  failed correction on a live run makes the run read `needs_operator: true` on
  `GET /v1/runs/{id}` while it is unacknowledged and no progress follows the failure
  (`### CDT-888` AC2); the closed halt-reason vocabulary is not extended.  
  Verify: bash control-plane/test.sh
- **AC3.** A run cannot reach `run_completed` with a correction still open: every
  completion path (`workflowEnd` banner/shipped and `runnerExit`) closes any pending
  or unanswered `agent.steer` intent first — injected if the host answered or the
  session stream witnessed the correction (`### CDT-888` AC1), otherwise an
  `agent.steer` outcome `delivered: false` with error `run ended` — and only then
  journals `run_completed`. The run's read surface (`GET /v1/runs/{id}`) then reads
  `corrections[].state: "failed"` with `error: "run ended"`, and a terminal run never
  reports a correction `queued`.  
  Verify: bash control-plane/test.sh
- **AC4.** A committed hermetic test in `control-plane/` (driven by
  `bash control-plane/test.sh`, never the live chiefd or the live journal) queues a
  correction while a fake Grok ACP session sits in a long blocking tool call (a
  `tool_call` open frame, no tool frames during the wait — the subagent-wait shape of
  `get_command_or_subagent_output` with a long timeout), then lets the session emit
  the tool-completion boundary, run several more tool calls and turns, and print the
  completion banner. The test proves AC1 and AC3: the correction is queued during the
  block, injected at the first post-queue boundary with an outcome row carrying the
  landing stamp and request id, the session echoes the message, and `run_completed`
  never lands ahead of the correction's outcome; a sibling case in the same proof
  leaves the frame unanswered to prove AC2(c)/(d) and the `needs_operator` reading.  
  Verify: bash control-plane/test.sh
- **AC5.** Each correction's state is readable without the journal, read-only: the
  existing `corrections` array on `GET /v1/runs/{id}` (and `GET /v1/runs`) plus
  `GET /v1/runs/{id}/corrections` answering 200 with the same projection (state
  `queued`/`injected`/`failed`, `at`, `queued_ts`, `error`, `n`, `seq`, `message`);
  the GET writes no journal row and no correction state; `POST` stays the only write.
  A terminal run never reports a correction `queued` (AC3).  
  Verify: bash control-plane/test.sh
- **AC6.** [process] Root cause is found first and named by evidence: reproduce with
  the AC4 hermetic test (a fake Grok session that sits in a long tool call —
  subagent wait — when the
  correction is queued), name in the ship summary why the CDT-828 injection path did
  not fire for 97 minutes (the CDT-834 journal row seq 18976 stays read-only
  evidence; never write the live journal), and record the incident timeline from the
  existing journal read-only. The fix sits in the control-plane service only
  (`control-plane/`), honoring CDT-854's parallel touch of halt and card handling.
- **AC7.** [process] Ship as a patch with `/release` (`control-plane/VERSION` and the
  plugin version triple move together, subject ends `(CDT-855)`). Before `/release`:
  fetch and rebase on `origin/master` (CDT-854 lands in parallel), then re-run
  `control-plane/test.sh` and `skills/control-plane/test.sh`. Do not commit run
  journals, `.db` files, or renders. Decision cards: a card recording a driver-sent
  correction uses actor `claude-opus-driver`, decided_by `operator`; an autopilot gate
  stays `auto`; never `decided_by: user`; the run never writes an operator or
  `claude-opus-driver` card itself. A gate halt (BC7 or another blocking condition)
  ends the turn and waits for a driver correction; no council re-run after a driver
  ruling unless the ruling asks. Post-deploy the driver verifies on live chiefd that
  a correction sent during a subagent wait reads `injected` and appears in the
  session.

### CDT-855-C1

- **AC1.** (epic AC1) A correction queued while a fake Grok ACP session sits in a
  long blocking tool call is not injected mid-block; chiefd writes the steer frame
  at the first tool-boundary frame stamped at/after the intent row, or the turn end,
  whichever comes first, with a request id distinct from the in-flight premise
  frame. When the host answers that id, chiefd journals `agent.steer` outcome
  `delivered: true, injected: true, at: <host answer stamp>, request_id: <n>` with
  `at >= queued_ts`; the session echoes the correction text. `at` is the answer
  stamp; no boundary field is required on injected outcomes. Boundary non-vacuity:
  the open `tool_call` frame predates the queue stamp.  
  Verify: bash control-plane/test.sh
- **AC2.** (epic AC1) The steer frame's JSON-RPC `id` is an integer distinct from
  every other frame id of the run: premise/continue frame ids (`attempt`),
  handshake ids (0/1/2), all prior steer ids, and any in-flight id owed after
  takeover/reattach (counter seeded above them). Uniqueness survives a chiefd
  restart. A test proves premise id != steer id and two steers carry distinct ids.  
  Verify: bash control-plane/test.sh
- **AC3.** (epic AC2b) A JSON-RPC error answer to an armed steer request id closes
  the pair `delivered: false` with `error` carrying the host's `error.message`
  (and `error.code` when present); the correction reads `failed`, never `injected`,
  never stays `queued`. An error answer for an unarmed/unknown id closes nothing.
  `frame.Error` parses as string or object.  
  Verify: bash control-plane/test.sh
- **AC4.** (epic AC2a) A failure writing the steer frame to the child stdin (and
  the existing control-line append failure in `Steer`) closes the pair
  `delivered: false` with the write error; state reads `failed`; no `injected` on
  a bare write.  
  Verify: bash control-plane/test.sh
- **AC5.** (epic AC2c) A written frame with no host answer past a named bound
  (named constant, default 5 minutes; test-overridable seam leaving the production
  default unchanged) closes `delivered: false` with state `failed` and a reason
  naming the bound (tests assert stable substrings: the duration and "no host
  answer"). Clock starts at the frame-write stamp. The close lands within bound +
  one poll interval; no busy loop. An unanswered frame must not delay a later
  queued correction's own first-boundary delivery. A late answer or delivery
  witness after the pair is closed (bound, error, write, witness, or run end)
  changes nothing: no state flip, no second outcome row (`### CDT-888` AC1).  
  Verify: bash control-plane/test.sh
- **AC6.** (epic AC2d, AC3) No terminal row lands while any `agent.steer` intent
  has no outcome. Before `run_completed` on every completion path (`workflowEnd`
  banner and shipped legs, `runnerExit` code-0) and before `run_failed` on failing
  `runnerExit`, close each open steer: `injected` with the answer or delivery
  witness stamp when the capture already holds the host's answer or witness
  (`### CDT-888` AC1), else `delivered: false` with `error: "run ended"`. The
  outcome row's seq precedes the terminal row's seq.
  After completion `GET /v1/runs/{id}` reads `corrections[].state: "failed"` with
  `error: "run ended"`; a terminal run never reads `queued`. The halt-owns-the-close
  rule (SPEC-044 `ErrHaltOwnsTheClose`) is preserved.  
  Verify: bash control-plane/test.sh
- **AC7.** (epic AC2) A running (non-terminal) run with at least one correction in
  state `failed` that is unacknowledged and has no progress stamp strictly after its
  failure stamp reads `needs_operator: true` on `GET /v1/runs/{id}` and
  `GET /v1/runs`, derived from the existing `agent.steer` outcomes. An acknowledged
  or progress-followed failed correction clears that cause (`### CDT-888` AC2). The
  closed halt-reason vocabulary and event kinds are unchanged: no new `run_halted`
  reason, no new event kind. `workflow_halt` reads stay true, `operator_halt` stays
  false, and terminal/superseded/archived rows are unaffected.  
  Verify: bash control-plane/test.sh
- **AC8.** (epic AC4) A committed hermetic Go test under `control-plane/`, run by
  `bash control-plane/test.sh` (`go test ./...`, no new runner): fake Grok ACP
  session does handshake, premise read, `tool_call` open with no tool frames during
  the block, correction queued mid-block, tool-completion boundary, echo of the
  correction text, answer to the steer id, several more tool calls/turns, completion
  banner; proves AC1 and AC6. Sibling cases in the same proof: host error answer
  (AC3), unanswered past a short seam bound (AC5), write failure (AC4), and the
  `needs_operator` reading (AC7). Temp root, ephemeral port; never live
  chiefd/journal; no journals, `.db`, or renders committed.  
  Verify: bash control-plane/test.sh
- **AC9.** (epic AC6) Changes stay inside `control-plane/` only; halt/card
  handling is untouched (parallel CDT-854 owns it). The read-only
  `GET /v1/runs/{id}/corrections` route is out of scope (CDT-855-C2); the existing
  `GET /v1/runs/{id}` corrections array is read-only evidence for AC6/AC7; the
  live journal (CDT-834 seq 18976 onward) is read-only evidence only.
- **AC10.** [process] Root cause first: the blocking-tool-call test (AC8) fails on the
  pre-fix tree for the named causes — steer frame reuses request id 1 colliding
  with the premise frame, JSON-RPC error answers ignored, unbounded written wait,
  and `run_completed` journaled with an open steer intent. The ship summary names
  this evidence; the incident timeline is recorded read-only.

### CDT-888

- **AC1.** A correction the host session receives closes `injected`, never
  `failed`, with no JSON-RPC answer to the steer frame's request id required.
  On Grok ACP the witness is either (a) a live, non-replayed
  `session/update` `user_message_chunk` in the session's own stream carrying
  the correction's `[correction_seq=<seq>]` tag or its message text, or (b) a
  non-replayed turn-begin witness (`session/update` `session_info_update`)
  stamped after the steer frame's write while the pair is open. The first
  witness journals `agent.steer` outcome `delivered: true, injected: true,
  at: <witness stamp>, request_id: <steer frame id>` with no fabricated
  answer. The request-answer close, the answer-wait bound and the run-end
  close read the same witness: a witnessed frame closes `injected` at the
  witness stamp, including at run end; the first terminal signal wins (a host
  error answer landing before the witness closes `failed` with its message);
  a late answer or witness after the close changes nothing; replayed frames
  (`params._meta.isReplay: true`) never witness. A host whose transport names
  no witness keeps its existing closure. A delivered correction with no ACP
  answer to its request id closes `injected` before the bound; an unwitnessed
  frame with no answer still closes `failed` at the bound.
  Proof: `control-plane/hostadapter/cdt888_test.go` — the live
  `user_message_chunk` tag match, replay exclusion for chunk and turn-begin
  frames, turn-begin after arm, error-answer-before-witness failure, and late
  witness/answer inertness; `control-plane/chief/cdt888_delivery_test.go` — a
  hermetic fake Grok ACP session (temp root, ephemeral port, never live
  chiefd/journal) whose correction text and turn-begin reach the session with
  no response to the steer request id: `GET /v1/runs/{id}` and the
  corrections read expose `injected` with the witness stamp and request id
  preserved before the short test bound, a sibling no-witness session closes
  `failed` at the bound, and a witnessed frame closes `injected` at run end.  
  Verify: bash control-plane/test.sh
- **AC2.** A failed correction stops making a live run read
  `needs_operator: true` when the run makes progress after the failure or the
  operator acknowledges the correction in Chief; the correction stays
  `failed`. A failed correction is open only while it is unacknowledged and
  no progress stamp is strictly newer than its failure stamp
  (`CorrectionReport.at`): progress is a `run_progress` output time
  (`last_progress_ts`), a new attempt boundary (`run_started`/`run_resumed`,
  `attempt_ts`), or a phase change — the newest mapped decision-card stamp
  the served `phase` fold accepts. A heartbeat alone never clears the
  reading; a run with no progress reading keeps paging; equal-second stamps
  keep paging; an absent or unparseable stamp never clears. Clearing the
  failed-correction cause leaves independent readings standing: a quiet
  running run still reads `needs_operator: true` on its watchdog reading, and
  `GET /v1/runs`, `GET /v1/runs/{id}`, and `GET /v1/runs/{id}/corrections`
  agree on the correction's state and acknowledgment.
  Proof: `control-plane/chief/cdt888_clear_test.go` — an undelivered
  correction followed by a `run_progress` row clears `needs_operator` on both
  run surfaces while `corrections[].state` stays `failed`; a later attempt
  boundary clears; a newer mapped phase card clears; heartbeat-only,
  no-progress, and equal-stamp runs keep paging; a quiet run keeps its
  reading; `control-plane/chief/cdt888_ack_test.go` — an acknowledged failed
  correction clears the reading while the state stays `failed`.  
  Verify: bash control-plane/test.sh

## Scope notes

- Filed AC1–AC5 are kept as AC1–AC5 (restated testably). AC6 binds operator answers
  1, 2, 4 and 10 (root-cause-first reproduction, read-only live journal, service-only
  scope, CDT-854 parallel touch, no committed artifacts). AC7 binds operator answers
  4, 5, 7, 8, and 9 (rebase-before-release, patch `/release`, cards, gate halt, no
  council re-run, post-deploy check).
- AC5's read-only route is additive: `GET /v1/runs/{id}/corrections` answers 200
  instead of today's 405; the detail array stays the same source (`correctionReports`).
- No new event kind and no new halt reason: the bounded failure and the `run ended`
  close ride the existing `agent.steer` outcome row (`delivered: false`, `error`).
- CDT-888 (`### CDT-888` AC1–AC2) carries the delivery-witness closure and the
  failed-correction clear rule; the ticket's full AC1–AC5 set lives in SPEC-045
  `### CDT-888`, which is the ship-gate AC source. A failed correction's
  failed-correction reading is cleared by progress strictly after its failure stamp
  (output, a new attempt boundary, or a mapped phase-card stamp) or by the operator's
  Acknowledge control (`POST /v1/runs/{run}/acknowledge`, record-ownership row 16);
  the quiet running-run reading is preserved as an independent cause of
  `needs_operator: true`.

## MUST

- A correction queued during a blocking tool call MUST be injected at the first tool
  boundary stamped at or after the intent row, or the turn end, whichever comes first.
- The steer `session/prompt` frame MUST carry a request id distinct from any in-flight
  frame of the run (the premise frame's id is `attempt`; the steer id space MUST NOT
  reuse it).
- A JSON-RPC error answer to the frame's request id MUST close the pair `failed` with
  the host's error message; a bare write MUST NOT close it (`injected` only on the
  host answer or the Grok ACP delivery witness — `### CDT-888` AC1).
- A written frame with no answer MUST close `failed` within the named bound (default
  5 minutes, test-overridable); the bound MUST NOT be a busy loop and MUST NOT extend
  the queue wait.
- A run MUST NOT journal `run_completed` while an `agent.steer` intent has no outcome;
  every pending or unanswered correction MUST close first (`injected` or `failed` with
  reason `run ended`).
- `GET /v1/runs/{id}` and `GET /v1/runs/{id}/corrections` MUST be read-only and MUST
  report each correction's closed state; a terminal run MUST NOT serve `queued`.
- A failed correction on a live run MUST make `needs_operator: true` while it is
  unacknowledged and no progress stamp is strictly newer than its failure stamp, and
  MUST clear that cause on progress or operator acknowledgment (`### CDT-888` AC2);
  the closed halt vocabulary MUST NOT grow.
- Every proof MUST be hermetic: a fake Grok ACP session, temp root, ephemeral port —
  never the live MROOT, never :8090 (S49). No journal, `.db`, or render is committed.
- The live journal (CDT-834 seq 18976 onward) MUST be read-only evidence only.

## Test

- `bash control-plane/test.sh` — the full control-plane suite; the new regression
  proof runs inside it:
  - blocking-tool-call correction test: queue mid-block → queued; boundary on tool
    completion → injected + outcome row + session echo; completion banner after
    several tool calls → no queued correction at `run_completed` (AC1, AC3, AC4);
  - unanswered/refused frame test: host error answer and past-bound wait close
    `failed` with a named reason, `needs_operator` reads true (AC2);
  - completion-close test (AC3) and read-surface test (`GET /v1/runs/{id}` and
    `GET /v1/runs/{id}/corrections` 200, no write, terminal never `queued`) (AC5);
  - unique request-id proof: the steer frame id differs from the premise frame id.
  - CDT-888 proofs in the same `bash control-plane/test.sh` lane: delivered
    correction with no ACP answer closing `injected` on the witness; undelivered
    correction followed by progress clearing `needs_operator`; acknowledged failed
    correction clearing; run-end close reading the witness (AC1, AC2).
- `bash skills/control-plane/test.sh` — the skill-side suite, post-rebase.

## Validation

- The blocking-tool-call proof fails on the pre-fix tree: the steer id matches the
  premise id, the frame is never answered, no outcome lands, and
  `run_completed` lands with the correction `queued`.
- The incident evidence is read-only: `run.db` (mode=ro) shows seq 18976 intent at
  12:53:11Z, the tool call open 12:37:06Z closed 12:58:58Z, and `run_completed` at
  14:30:28Z with no outcome row; `GET /v1/runs/CDT-834` reads `state: queued`;
  `GET /v1/runs/CDT-834/corrections` answers 405.
- Boundary-gate non-vacuity: during the block the open tool frame predates the queue
  stamp, so the gate is closed until the completion frame — the test exercises the
  wait, not an instant inject.
- CDT-888 witness closure and clear proof: `control-plane/hostadapter/cdt888_test.go`
  pins the live non-replay `user_message_chunk` tag match and the turn-begin witness;
  `control-plane/chief/cdt888_delivery_test.go` closes a fake Grok session's
  correction `injected` with no response to the steer request id; and
  `control-plane/chief/cdt888_clear_test.go` / `cdt888_ack_test.go` prove the
  progress, attempt, phase, and acknowledgment clears and the membership table.

## Version History

| Date | Change |
|------|--------|
| 2026-12-20 | **`### CDT-888` ACs added; CDT-855 AC2–AC3, CDT-855-C1 AC5–AC7, Design decision, and MUST amended explicitly:** a correction the session receives closes `injected` on a Grok ACP delivery witness — live non-replayed `user_message_chunk` carrying `[correction_seq=<seq>]` or the correction text, or non-replayed turn-begin after the write — with no JSON-RPC answer required; replayed frames never witness, first terminal signal wins, late answer/witness inert, and the request-answer bound and run-end close read the witness (AC1). A failed correction pages only while unacknowledged and with no progress stamp strictly newer than its failure stamp; progress (output, a new attempt boundary, or a mapped phase-card stamp) or the operator's acknowledgment clears that cause while the correction stays `failed` (AC2). Open question and quiet-reading preserved; full ticket AC1–AC5 live in SPEC-045 `### CDT-888` (ship-gate AC source). |
| 2026-12-18 | CDT-855: renumbered from SPEC-056 at the CDT-855 seal (master owns SPEC-056, Chief Journey Design, CDT-865). File name, title, TDD index row, and every code/test/doc citation moved to SPEC-057. |
| 2026-12-17 | CDT-855 scoped (light): created SPEC-056 with AC1–AC7 from the 2026-12-17 chiefd 0.9.38 incident (CDT-834 steer queued 97 minutes, dropped at `run_completed`); root-cause hypothesis pinned to request-id reuse, ignored error answers, unbounded written wait, and the unguarded banner completion leg. |
| 2026-12-17 | CDT-855-C1 kickoff (light, parent depth-0 PM+TL): confirmed write-path ACs into `### CDT-855-C1` — id uniqueness widened to handshake/continue/reattach ids and restart, late-answer inertness, non-starvation of later corrections, terminal close extended to `run_failed`, `needs_operator` scoped to running runs, root-cause-first `[process]` AC added. |
