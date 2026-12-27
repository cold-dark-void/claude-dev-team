# SPEC-059: Grok Ask-User-Question Park — Operator Answer Injected as the Tool Result on the Same Session

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-19

**Covers**: `control-plane/hostadapter/` (`launch.go`, `capture.go`, ask request decoder/response writer), `control-plane/journal/` (`state.go` closed halt reason), `control-plane/run/` (`machine.go`, `budget.go`), `control-plane/agent/` (ask halt park, correction→ask-answer delivery), `control-plane/chief/` (`HaltReport` question/options projection, Needs-you read, answer/corrections path), `control-plane/hostadapter/testdata/` (pinned probe recording), tests under `control-plane/hostadapter/`, `control-plane/agent/`, `control-plane/chief/` (new regression proof).

---

## Overview

On 2026-12-19 the CDT-871 Grok session `01a28b3a-dd1d-7e63-bc23-e9442a4d01db`
called `ask_user_question` at 2026-12-19T05:58:59Z (`tool_started` → `permission_resolved` allow
→ `tool_call` / `tool_call_update` with `title: "ask_user_question"` and
`rawInput.questions[]` carrying the question text and option labels). The
`grok agent --always-approve stdio` argv auto-allowed the **tool permission**
(`session/request_permission` is not even emitted on that argv — probes
P-GK-ACP-5 and P-GK-ASK-1), but nothing answered the **question**: nobody sits
in the TUI. A halt then cancelled the turn (`turn_ended cancelled`,
`cancellation_category: mid_turn_abort`). The driver's correction stayed
`queued` and never reached `chat_history`; recovery was stop + re-route
(CDT-871-r3).

The run's own tool definition (`tool_definitions.json`) and Grok's ACP stdio
transport expose `ask_user_question` as an agent→client extension request
(`x.ai/ask_user_question`, `AskUserQuestionExtRequest` carrying
`questions[].question` and `options[].label/.description/.preview` plus
`multiSelect`; `AskUserQuestionExtResponse` variants include an accepted-answer
form, `cancelled`, `chat_about_this`, `skip_interview`). The control-plane tree
has no handler for it and no writer that answers it. The exact JSON
serialization is **not yet empirically verified** (probe P-GK-ASK-2 records a
live pair before the implementation pins the decoder and writer). The spec
marks that capability unverified and binds the implementation to the recording,
never to a guess.

This is a different seam from CDT-854 (permission-ask vs turn-cancel on halt)
and from CDT-882 (Claude/omp cancel). The two layers stay separate:

1. `session/request_permission` (may this tool run?) — keep `--always-approve`.
2. `ask_user_question` (what is the answer?) — halt → operator → inject as the
   **tool result** on the same session.

A run that calls the tool must not pick an option itself: auto-picking is the
CDT-854 class of bug (the run writing its own operator ruling).

Short term until this ships: runs still print-and-halt and never call
`ask_user_question`; a frozen ask recovers with stop + re-route and the answer
in `text`.

## Design decision

**An `ask_user_question` tool call parks the session as a Needs-you halt
(`operator_ask`) carrying the question text and option labels, keeps the turn
open, and injects the operator's answer as that tool call's result on the same
session.**

- A new closed halt reason `operator_ask` (retry budget 0, parked like
  `workflow_halt`: session alive, slot held, resumed by the operator's answer,
  never auto-resumed) names the ask halt. The run stays live and uncancelled:
  no `session/cancel` frame and no `mid_turn_abort`.
- The halt payload and Needs-you read carry every question's text and each
  option's label (and description), the tool-call/request binding, the halt
  seq, and the run state.
- The operator answer (Chief Needs-you answer path or
  `POST /v1/runs/{id}/corrections`) is written as the JSON-RPC response to the
  ask request id on the **same session id**, carrying the operator's text or
  chosen option label — this is the tool result the model consumes (the Grok
  tool returns `UserAnswered`). The correction closes `injected`, never
  `queued`/`failed` with a cancelled turn.
- The run never answers an ask itself: no default/accepted frame without an
  operator correction, and no `actor: claude-opus-driver` / `decided_by:
  operator` decision-card written by the run for this ask.
- The ask writer/decoder are pinned to the probe P-GK-ASK-2 recording in
  `control-plane/hostadapter/testdata/`; the exact wire serialization is an
  unverified capability until that recording exists.
- A workflow halt that lands while an ask is parked composes with it: the halt
  row lands, the parked ask is not cancelled (`mid_turn_abort` never induced),
  and the answer still injects on the same session.

Considered and rejected:

- **Reuse `workflow_halt` for the ask** — its detail is the decision-card
  sentence (one `workflowHaltQuestionRE` reader) and the Chief answer path
  requires a card gate; an ask has neither card nor gate. A distinct closed
  reason keeps the two halts apart.
- **Auto-pick the recommended option** — the CDT-854 class of bug; the run
  would write its own operator ruling.
- **Cancel the turn and re-route with the answer in the prompt** — that is the
  CDT-871 failure (mid-turn abort, correction stuck `queued`); the ticket
  requires the same session to continue.
- **Write the answer as a plain `session/prompt`** — a prompt is a new turn,
  not the tool result the blocked tool call is waiting for. (If the probe shows
  Grok accepts the answer only as a prompt on the pinned serialization, that is
  a scope finding recorded in the probe, not an assumed path.)

## Acceptance criteria

### CDT-883

- **AC1.** A routed Grok ACP session that calls `ask_user_question` becomes a
  Needs-you halt: chiefd decodes the ask off the pinned probe recording (probe
  P-GK-ASK-2 in `control-plane/hostadapter/testdata/`), journals one
  `run_halted` row with reason `operator_ask` and an ask payload carrying every
  question's text and every option's label, the tool-call/request binding, the
  halt seq, and the run state; the run reads `needs_operator: true` on
  `GET /v1/runs` and `GET /v1/runs/{id}` (with `halt.reason` and `halt.seq`);
  the turn stays open — no `session/cancel` frame is written and `turn_ended
  cancelled` / `mid_turn_abort` is not induced — until the operator answers or
  the operator stops the run. `--always-approve` stays on the Grok argv and
  ordinary tool permissions still auto-allow (CDT-854's halt-stop seam
  unchanged). The `operator_ask` halt releases its slot (`SPEC-068 ### CDT-920`
  AC5; CDT-920); the session and ask stay alive, and the answer's resume
  re-acquires a slot through the admission gate.  
  Verify: bash control-plane/test.sh
- **AC2.** An operator answer — via `POST /v1/runs/{id}/corrections` or the
  Chief Needs-you answer path — to a run parked on `operator_ask` is written as
  the answer to the ask request id on the **same session id** (the
  `AskUserQuestionExtResponse`-shaped response frame pinned by probe
  P-GK-ASK-2, carrying the operator's option label or typed text), never a new
  session, never a `session/cancel`, and never a self-chosen option. The host
  accepts the frame, the same session continues its turn with the answer as
  the tool result (`chat_history` contains the answer), the correction closes
  `injected` on `GET /v1/runs/{id}/corrections` and `GET /v1/runs/{id}` (never
  `queued` or `failed` with the turn cancelled), and the halt leaves the open
  set. A Chief answer on an `operator_ask` halt is accepted without requiring
  a decision-card gate.  
  Verify: bash control-plane/test.sh
- **AC3.** The run does not pick an option itself: absent an operator
  correction no accepted-answer frame is written for the ask, no default option
  is selected, and the run writes no decision-card with `actor:
  claude-opus-driver` or `decided_by: operator` for this ask. A decision-card
  that records a driver-sent correction uses actor `claude-opus-driver` and
  `decided_by: operator`; a gate autopilot passes stays `decided_by: auto`;
  no card uses `decided_by: user`.  
  Verify: bash control-plane/test.sh
- **AC4.** A workflow halt that lands while an `ask_user_question` is parked does
  **not** `mid_turn_abort` the parked ask: the halt row lands, no
  `session/cancel` frame is written, the parked ask stays open (session alive,
  request unanswered; the halt releases the slot — `SPEC-068 ### CDT-920` AC5,
  CDT-920), and an operator answer afterwards injects
  the tool result on the same session id and continues it; an operator stop
  closes the run without inducing `mid_turn_abort`.  
  Verify: bash control-plane/test.sh
- **AC5.** A committed hermetic Go test under `control-plane/` (run by
  `bash control-plane/test.sh`, temp root, ephemeral port, fake Grok ACP
  session — never the live chiefd or journal) proves with the pinned probe
  recording: (a) the fake session sends the `ask_user_question` request with a
  question and option labels → chiefd journals `operator_ask` and serves
  `needs_operator: true` with the question text and option labels → an operator
  answer posted as a correction is written as the response frame to the same
  session id, the session echoes/consumes the tool result and continues, and
  the correction reads `injected`; (b) a workflow halt landing during the
  parked ask leaves the ask open with no `session/cancel` / `mid_turn_abort`,
  and the later answer continues the same session.  
  Verify: bash control-plane/test.sh
- **AC6.** [process] Root cause is named first from evidence: the ship summary
  (a `/release` gate artifact) cites the read-only CDT-871 session
  `01a28b3a-dd1d-7e63-bc23-e9442a4d01db` (`ask_user_question` →
  `permission_resolved` allow → `turn_ended cancelled` / `mid_turn_abort` at
  2026-12-19T05:58:59Z) and the `control-plane/hostadapter/launch.go` HostGrok
  comments (P-GK-ACP-5, P-GK-ASK-1), and records probe P-GK-ASK-2's live ask
  request/response frame pair (its gate recording) before the decoder/writer
  rely on that serialization; the unverified capability is marked as such in
  the summary.
- **AC7.** [process] Ship as one patch with `/release`; no run journal, `.db`
  file, or render is committed; post-deploy the driver verifies on a live Grok
  run that a forced `ask_user_question` appears on Needs you with the question
  and option labels and that answering it continues the same session. Decision
  cards: a card recording a driver-sent correction uses actor
  `claude-opus-driver`, `decided_by: operator`; autopilot cards stay `auto`;
  never `decided_by: user`; the run never writes an operator or
  `claude-opus-driver` card itself.

## Scope notes

- Filed ACs map as: AC1 → AC1; AC2 → AC2, AC4; AC3 → AC3; AC4 → AC5; AC5 →
  AC5; AC6 → AC7. Added ACs close gaps the ticket implies: AC4 (workflow halt
  during a parked ask, filed AC5's second case), AC6 (probe-pinned wire
  serialization and root-cause-first evidence), AC7 (release, no-commit
  hygiene, live post-deploy verification, card rules).
- SCOPE-Q-1 resolved: the ask halt carries a new closed halt reason
  `operator_ask` (retry budget 0, parked, slot held, operator-answer resume
  only), not a reuse of `workflow_halt` whose detail/gate shape belongs to the
  decision-card halt. The closed halt vocabulary grows by this one name.
- SCOPE-Q-2 resolved: the Grok ask/response wire shape (`x.ai/ask_user_question`
  request and `AskUserQuestionExtResponse` reply) is **unverified** until probe
  P-GK-ASK-2 records a live pair; the implementation pins its decoder and
  writer to that recording.
- SCOPE-Q-3 resolved: an ask answer offered through the Chief Needs-you card
  rides the correction path and needs no decision-card gate; no gate card is
  invented for an ask.

## MUST

- `operator_ask` is the only new halt reason; it carries retry budget 0, holds
  the slot, and is parked (session alive) until the operator answers or stops.
- The ask payload carries the question text and option labels; no option label
  is truncated or invented, and no option is picked without the operator's
  answer.
- `--always-approve` stays on the Grok launch and resume argv; CDT-854's
  halt-stop seam is unchanged.
- Every proof is hermetic; no journal, `.db`, or render is committed; the
  CDT-871 session is read-only evidence.
- No content from the CDT-871 session or a PNG is read as an image.

## Test

- `bash control-plane/test.sh` — the full control-plane suite, including the
  new CDT-883 regression proof:
  - ask request with options → `operator_ask` halt + `needs_operator: true` +
    question/option labels on the read surface (AC1);
  - operator answer → response frame on the same session id → session
    continues with the tool result → correction `injected` (AC2, AC3);
  - workflow halt during parked ask → no `session/cancel` / `mid_turn_abort`,
    later answer continues the same session (AC4, AC5).

## Validation

- Pre-fix failure: a fake session that emits the ask request has no decoder
  and no writer; the ask stays unanswered and a later halt cancels the turn
  (`turn_ended cancelled` / `mid_turn_abort`), with the correction stuck
  `queued` — the CDT-871 shape.
- The read-only CDT-871 session confirms `ask_user_question` →
  `permission_resolved` allow → `turn_ended cancelled` / `mid_turn_abort` at
  2026-12-19T05:58:59Z.

## Version History

| Date | Change |
|------|--------|
| 2026-12-19 | CDT-883 scoped (light): created SPEC-059 from the CDT-871 Grok session evidence (ask_user_question → allow → turn cancelled/mid_turn_abort), with confirmed ACs under `### CDT-883` and the same-session tool-result injection contract. |
