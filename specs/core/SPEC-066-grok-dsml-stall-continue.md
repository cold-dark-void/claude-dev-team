# SPEC-066: Broken Tool Chain Stall Detection and Continue After a Completed Turn

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-25

**Covers**: `control-plane/chief/liveness.go` (structured broken-tool-chain reading off `events.jsonl`, never assistant text), `control-plane/chief/idleturn.go` (`ScanIdleTurns`, the immediate broken-chain bound, the end-state guard, the broken-chain observation), `control-plane/chief/recovery.go` / `control-plane/chief/ladders.go` (`RunIdleTurnLadder`, the neutral continue message, the second-broken-turn halt), `control-plane/chief/actions.go` (resume carrying queued corrections, no model-specific prompt sentence), `control-plane/chief/chief.go` (broken-chain bound seam), `control-plane/agent/agent.go` / `control-plane/agent/prompt.go` / `control-plane/agent/runner.go` (continue after a completed turn, idle gate across a halted run, resume prompt closure), `control-plane/hostadapter/capture.go` / `control-plane/hostadapter/adapter.go` (idle reading across control-frame writes, delivery witness), `control-plane/acpwire/acpwire.go` (completed-turn frame reading), `control-plane/chief/cdt885_*_test.go`, `control-plane/agent/cdt885_*_test.go`, and `control-plane/hostadapter/cdt885_capture_test.go` (hermetic proofs); `specs/core/SPEC-044-chiefd-startup-takeover.md` `### CDT-884` (unchanged premise arm), `specs/core/SPEC-057-chiefd-corrections-injection.md`, `specs/core/SPEC-058-chiefd-correction-delivery-idle-adopted-runs.md`, `specs/core/SPEC-059-grok-ask-user-question-park.md`, `specs/core/SPEC-065-premise-turn-begin-window.md` (bounds cited), `specs/TDD.md` (index row).

---

## Overview

A routed Grok session can end a turn with a broken tool chain. The host's
structured `events.jsonl` carries one of two shapes:

- **(a) a tool-less completed turn:** `turn_started` … `turn_ended` with
  `outcome: completed` and no `tool_started`/`tool_completed` in that turn, while
  the run has no end state (no halt card, no open question, not shipped, not
  completed);
- **(b) an orphaned tool call:** a `tool_started` with no `tool_completed` after
  it before the `turn_ended`.

The run's supervisor keeps beating, so the watchdog sees neither a stall nor
no-progress; the driver's stall watcher waits for `TURN-IDLE` (about 10 minutes),
and the run stays `running` silent. A driver continue
(`POST /v1/runs/{id}/corrections`) is the usual unstick, and it has two outcomes
in the live evidence:

1. **Landed, but the closure lied.** CDT-884 session
   `01a2928e-4936-7c00-8b16-850cade1590f`: `turn_ended completed` 09:28:25Z with no
   tool call; the correction at 09:39:49Z started `turn_started` on the same
   session id and the next turn ran real tools, while the journal closed the
   correction `failed` at the five-minute answer bound because Grok never answered
   the prompt's request id.
2. **Never consumed.** CDT-882 wrap session
   `01a2928e-4bbd-7c50-a30d-ac6bbbb07dfe`: `turn_ended completed` 14:25:34Z with no
   tool call; the steer intent at 14:38:26Z (seq 301456) showed on
   `GET /v1/runs/CDT-882/corrections` as `queued`, no `turn_started` followed on
   the same session, and recovery was stop + re-route.

A third shape on 2026-12-25 (S155) repeated the same miss on a halted run
(CDT-915 at plan-approve): its turn ended 10:55:09Z, a correction sent at
11:00:40Z closed `failed` with `no delivery within 5m0s: the queued correction
was never written to the session`, a suspend/resume started a new turn at
11:03:09Z without the queued correction, and the correction only reached the
session later (11:23:36Z).

The recovery directive (2026-12-26, `DRIVER-RULING-885-REWORK-1`) rules out
model-specific logic: detection reads structured host events only and no product
code, prompt, or test names a model's markup or tool names. The ticket's two
layers are kept separate from CDT-884: (1) detect a broken tool chain from
structured host events and raise a stall at once rather than after ten minutes,
send one neutral continue, and halt on a second broken turn; (2) make a
continue/correction after `turn_ended completed` actually start a new turn on the
same session and close the correction `injected` when it does. The host must not
parse a tool call out of assistant text and execute it.

## Design decision

**A broken tool chain is detected from structured host events only: a tool-less
completed turn on a run with no end state, or a `tool_started` with no
`tool_completed` before `turn_ended`, is a stall at once and raises the existing
`idle_turn` finding; the session receives one neutral continue; a second broken
turn halts the run (`halted:stalled`) with a clear detail and no second nudge.
Delivery stays: a continue/correction after `turn_ended completed` writes a real
`session/prompt` on the same session and closes `injected` on the turn-begin/echo
witness; a halted run's completed-turn correction is written within one
turn-begin window; a resume carries every queued correction in its prompt in
order.**

- **Structured broken-tool-chain reading.** The Grok liveness read inspects the
  final turn's `events.jsonl` sequence (`turn_started` … `turn_ended`) and its
  outcome; it never reads assistant text (`chat_history.jsonl`) and never parses
  a tool call out of a message. A turn is broken when (a) the turn ended
  `completed` with no `tool_started` or `tool_completed` in that turn, or (b) a
  `tool_started` has no `tool_completed` after it before the `turn_ended`. The
  reading carries the broken shape and the turn-end stamp; chiefd never
  synthesizes a `tool_call`/`tool_completed` from text and runs no command from
  it.
- **End-state guard.** Shape (a) raises no stall when the run has a legitimate
  end state: a halt card (`run_halted`, e.g. `halted:workflow_halt`), an open
  question (`operator_ask` park or an open ladder `question` row /
  `needs_operator`), a shipped reading (ship-choice merge card and origin/master
  release), or a completed run (`run_completed` or completion banner).
- **Immediate stall and existing surfaces.** A broken turn raises on the first
  scan at or after the turn-end stamp (no 600 s `DefaultIdleTurnBound` wait, no
  quiet bound beyond the scan tick; the named broken-chain bound is zero by
  default and test-overridable), journals one `repair` row with `target:
  idle_turn` whose observation names the structured broken shape and the
  turn-end stamp, serves `idle_turn: true` on `GET /v1/checks`, and takes the
  idle ladder's neutral continue step. No new event kind, halt reason, or schema
  bump.
- **One neutral continue, then halt.** The first broken turn queues exactly one
  neutral continue correction through the shipped correction path, with the
  exact sentence `"Your last turn ended without finishing a tool call. Continue
  from your last step using the tools."`; the text names no model, markup
  dialect, or tool name, and no stop+re-route is needed. A second broken turn
  after the neutral continue (no healthy intervening turn) halts the run with
  the existing `stalled` halt reason and a clear detail naming the broken tool
  chain and its structured shape; it sends no second nudge. The generic
  non-broken idle-turn ladder (600 s bound, second nudge, operator question) is
  unchanged.
- **Continue after a completed turn.** The idle/correction gate reads a
  completed turn as idle even after a halt's stop control frame, a continue
  prompt write, or a takeover; the written `session/prompt` starts a turn on the
  same session id, and the correction closes `injected` on the session's
  turn-begin witness, user-message echo, or first post-write tool frame, never on
  the five-minute answer bound alone. The prompt is not dropped the way
  CDT-884's first premise was; if CDT-884's second-prompt arm is reused, the
  proof pins it.
- **Halted run and resume (S155).** A correction to a halted run whose turn ended
  is written to the session within one turn-begin window (SPEC-065 bound, 120 s
  default, test-overridable) and is not closed with the 5-minute
  queued-never-written failure. `POST /v1/runs/{id}/resume` with pending
  `agent.steer` intents carries every queued correction's message text in the
  resume prompt, in order, and closes each carried correction `injected` on the
  resume turn's witness without writing a duplicate `session/prompt`.
- **Not this patch.** A host-side guard hook and fire counter for a model's text
  tool calls is a new host-install surface and a follow-up ticket; this patch
  implements the two chiefd layers above. The pinned host probe recordings under
  `control-plane/hostadapter/testdata/` (CDT-854/CDT-882 evidence) stay read-only
  and keep their recorded host frames.

Considered and rejected:

- **Detecting from assistant text (a markup dialect, fenced block, or tool name)
  or naming a particular model's tool in a prompt** — the 2026-12-26 recovery
  directive rules out model-specific logic; structured host events carry the same
  signal with no dialect coupling. (Original AC1 overridden.)
- **Waiting for the 10-minute `DefaultIdleTurnBound`** — the run stays `running`
  silent through the whole bound; the broken chain is a stall at once.
- **A second nudge at the 10-minute gap** — the directive wants one neutral
  continue, then a halt on a second broken turn; never a second nudge.
- **A new halt reason for the broken tool chain** — closed vocabulary; the
  existing `stalled` halt reason carries the halt and the detail names the broken
  chain.
- **Chiefd parses the assistant's printed call and executes the tool** — the host
  must not run a call parsed from text; the neutral prompt asks the model to
  continue with the tools.
- **Reusing the 5-minute `SteerQueueWait` as the halted-run correction bound** —
  S155 shows that leaves the correction `failed` and absent from the resume turn;
  the write belongs within one turn-begin window and the resume prompt carries it.
- **Shipping a host-side guard hook in this patch** — a new host hook install
  surface plus a counter and chiefd reporting; separable and deferred.

## Acceptance criteria

### CDT-885

- **AC1.** A hermetic synthetic event-sequence fixture (temp session tree with
  `events.jsonl` only; no `chat_history.jsonl` assistant text is required or read)
  proves both broken-tool-chain shapes are detected from structured host events
  alone: (a) a turn whose `turn_started` … `turn_ended` sequence has no
  `tool_started` or `tool_completed` and ends `completed`, on a running run with
  no end state, and (b) a turn with a `tool_started` and no `tool_completed` after
  it before its `turn_ended` (any turn outcome). Either raises the stall on the
  first scan at or after the turn-end stamp (no `DefaultIdleTurnBound` 600 s wait
  and no quiet bound beyond the scan tick; the named broken-chain bound defaults
  to zero and is test-overridable), journals one `repair` row with `target:
  idle_turn` whose observation names the structured broken shape and the turn-end
  stamp (no new event kind), serves `idle_turn: true` on `GET /v1/checks`, and is
  not left `running` silent; no `tool_call` or `tool_completed` is synthesized
  from assistant text and no command runs from it. A healthy turn (a completed
  `tool_started`/`tool_completed` pair before `turn_ended`) does not raise the
  broken-tool-chain stall and keeps the 600 s idle bound. All broken-tool-chain
  proofs use synthetic event-sequence fixtures only (no live session evidence).
  Verify: bash control-plane/test.sh
- **AC2.** For the first broken tool-chain turn, the ladder queues exactly one
  neutral continue correction through the shipped correction path; its message is
  exactly `"Your last turn ended without finishing a tool call. Continue from
  your last step using the tools."` (no model, markup, or tool names; no
  stop+re-route). It is not dropped: the frame carrying it starts the session's
  next turn on the same session id, and the correction closes `injected` on the
  turn-begin/echo witness, never `failed` at the five-minute answer bound.
  Verify: bash control-plane/test.sh
- **AC3.** A hermetic fake Grok ACP session that ends a turn `completed` with no
  tool call and then receives a driver continue correction
  (`POST /v1/runs/{id}/corrections` after the turn ended) receives a
  `session/prompt` frame on the same session id; the fake session echoes the
  prompt and begins a new turn (`turn_started` and turn-begin witness) that runs
  a real tool (`tool_call` followed by `tool_completed`); `GET
  /v1/runs/{id}/corrections` leaves `queued` and reads `injected` on the
  turn-begin/echo witness, never `failed` at the five-minute answer bound; no
  stop+re-route is needed. The case covers the CDT-882 wrap shape: completed
  turn, then steer, then a new turn on the same session id.
  Verify: bash control-plane/test.sh
- **AC4.** The continue prompt written after a completed turn is not dropped the
  way CDT-884's first premise was: the frame carrying the continue text is the
  frame that starts the session's next turn on the same session id, and no prompt
  is silently lost; if CDT-884's second-prompt arm is reused, the hermetic proof
  pins that arm. Chiefd never parses or executes a tool call from assistant text.
  Verify: bash control-plane/test.sh
- **AC5.** A correction (`POST /v1/runs/{id}/corrections`) to a halted run whose
  session ended a completed turn (the S155 shape, e.g. `halted:workflow_halt` at
  plan-approve) is written as a `session/prompt` to the same session within one
  turn-begin window (the SPEC-065 bound: `premise_turn_begin_wait_s`, 120 s
  default, test-overridable), the same session starts a new turn, `GET
  /v1/runs/{id}/corrections` reads `injected`, and the correction is not closed
  `failed` with `no delivery within 5m0s: the queued correction was never written
  to the session`.
  Verify: bash control-plane/test.sh
- **AC6.** `POST /v1/runs/{id}/resume` on a run whose journal holds queued
  `agent.steer` intents (pending, no outcome) carries every queued correction's
  message text in the resume prompt, in order, so the new turn starts with it;
  the fake session receives the correction text in the resume prompt (not a
  serialized wire frame, and no duplicate `session/prompt` for the same
  correction), each carried correction closes `injected` on the resume turn's
  turn-begin/echo witness, and none remains `queued` once the resume turn starts.
  Verify: bash control-plane/test.sh
- **AC7.** A legitimate end state after a tool-less completed turn raises no
  broken-tool-chain stall: fixtures for each end state — a halt card (`run_halted`
  / `halted:workflow_halt`), an open question (`operator_ask` park or an open
  ladder `question` row), a shipped reading (ship-choice merge card and
  origin/master release), and a completed run (`run_completed` / completion
  banner) — journal no broken-chain `repair` row, serve no `idle_turn: true` at
  the broken-chain bound, and queue no neutral continue.
  Verify: bash control-plane/test.sh
- **AC8.** A second broken tool-chain turn after the neutral continue (a further
  broken turn with no healthy intervening turn) halts the run with the existing
  `stalled` halt reason and a clear detail naming the broken tool chain and its
  structured shape; no second nudge is sent (one neutral continue per broken
  chain, never a `second_nudge`). No new halt reason, event kind, or schema bump
  is added.
  Verify: bash control-plane/test.sh
- **AC9.** A guard test walks every non-test Go source file under
  `control-plane/` (excluding `*_test.go` and the pinned `testdata/` probe
  recordings) and inspects the continue prompt text; it fails if either contains
  `DSML`, `run_command`, or `run_terminal_command` (case-insensitive for
  `DSML`). All reworked CDT-885 product code, prompts, and other CDT-885 tests
  carry none of these strings (the guard test is the only place they are named).
  Verify: bash control-plane/test.sh
- **AC10.** CDT-884's premise turn-begin behavior and CDT-883's `operator_ask`
  park stay unchanged: their regression tests pass unchanged; no new event kind,
  no new halt reason, and no schema bump are added; `SteerAnswerWait`,
  `SteerQueueWait`, and `DefaultIdleTurnBound` keep their values; the generic
  non-broken idle-turn ladder (600 s bound, `second_nudge`, `question`) is
  unchanged.
  Verify: bash control-plane/test.sh
- **AC11.** [process] The rework is recorded with a ship-choice card, decision
  `rework`, `decided_by: operator`, actor `claude-opus-driver`, citing
  `DRIVER-RULING-885-REWORK-1`; then Tech Lead review, QA, and the ship gate
  complete, and the change ships as a patch through `/release`.
- **AC12.** [process] Shipped as a patch through `/release`: `control-plane/VERSION`
  bumps where the diff touches `control-plane/`, the plugin version triple
  (`CHANGELOG.md`, `.claude-plugin/plugin.json`, root `package.json`) matches, the
  release commit subject ends `(CDT-885)`, `bash control-plane/test.sh` passes,
  and no run journal, `.db` file, or render is committed. Decision cards record a
  driver-sent correction with actor `claude-opus-driver` and `decided_by:
  operator`; autopilot gates stay `decided_by: auto`; never `decided_by: user`.
- **AC13.** [process] Root cause is named first from evidence in the ship summary
  (a `/release` gate artifact): it reproduces the CDT-882 wrap shape and names why
  the continue after the completed turn stayed `queued` / did not start a turn,
  citing the read-only sessions and never writing the live journal; it records
  the rework ruling `DRIVER-RULING-885-REWORK-1` and states the disposition of
  the Linear follow-ups S112 (neutral prompt wording only; no model-specific
  logic and no parsing/execution), S113 (a host-side guard hook and counter
  deferred to a follow-up ticket), and S155 (AC5/AC6); it names CDT-884's
  second-prompt arm if reused (AC4).
- **AC14.** [process] Live Grok post-deploy check through the `/release` gate:
  on a live Grok run (`grok agent --always-approve stdio`) with installed chiefd,
  after a broken-tool-chain stall (or a fixture that forces one), a driver
  continue produces a `tool_completed` on the next turn on the same session id
  without stop+re-route and `GET /v1/runs/{id}/corrections` reads `injected`; the
  evidence (run id, session id, correction seq, `tool_completed` stamp) is
  attached to Linear CDT-885. The CDT-882 wrap session
  `01a2928e-4bbd-7c50-a30d-ac6bbbb07dfe` and CDT-884 session
  `01a2928e-4936-7c00-8b16-850cade1590f` stay read-only evidence.

## Scope notes

- Rework ruling (2026-12-26): the original AC1 (assistant-text DSML detection)
  and original AC4 are overridden by the recovery directive `DRIVER-RULING-885-REWORK-1`.
  No model-specific logic: detection is structured host events only; the neutral
  continue sentence names no model, markup, or tool.
- SCOPE-Q-1 (resolved): S112's "parse printed tool calls and map the printed tool
  name to the real one" is resolved without parsing or model-specific wording —
  the neutral continue asks the model to continue with the tools, and chiefd
  never parses or executes a printed call.
- SCOPE-Q-2 (resolved): S113's host-side guard hook plus a fire counter is a
  separate host-install surface and a follow-up ticket, not this patch. It is
  recorded here rather than silently dropped; the two chiefd layers do not depend
  on it.
- SCOPE-Q-3 (assumed, confirm): the second-broken-turn halt uses the existing
  `stalled` halt reason with a clear detail, keeping the closed halt-reason
  vocabulary unchanged. A broken chain resets after a healthy tool-completed
  turn; `stalled`'s retry budget stays unchanged.
- S155 (filed after the original ACs) is covered by AC5 and AC6: the halted run
  whose turn ended is the same completed-turn continue miss, and the resume
  prompt carries queued corrections so a resume never starts a turn without them.
- The broken-chain stall rides the existing `idle_turn` finding and ladder: one
  `repair` row, the checks flag, and the neutral continue step; no new event
  kind, halt reason, or ladder kind. `idle_turn`'s 600 s bound and its generic
  second nudge and question steps stay for non-broken idle turns.
- The pinned probe recordings under `control-plane/hostadapter/testdata/`
  (CDT-854/CDT-882) keep their recorded host frames, including the host's tool
  title; the AC9 guard scans non-test Go code (excluding `*_test.go` and
  `testdata/`) and the continue prompt.
- The hermetically proven layers are AC1–AC10. AC11–AC14 are process and release
  rules.
- Out of scope: a host-side guard hook install, a parser/executor for printed
  tool calls, changes to CDT-884's premise arm or CDT-883's ask park, model-server
  changes, and any live journal write.

## MUST

- A broken tool chain MUST be detected from structured host events only: a final
  turn whose `turn_started` … `turn_ended` sequence ends `completed` with no
  `tool_started`/`tool_completed` while the run has no end state (no halt card,
  no open question, not shipped, not completed), or a `tool_started` with no
  `tool_completed` after it before the `turn_ended`. It MUST raise the stall on
  the first scan at or after the turn-end stamp (not after 600 s), serve
  `idle_turn: true`, and never stay `running` silent.
- Chiefd MUST NOT read assistant text or parse/execute a tool call out of it: no
  `tool_call`/`tool_completed` is synthesized from text and no command runs from
  it. Product code, prompts, and tests MUST NOT contain model-specific tool or
  markup strings.
- The broken-chain recovery MUST send exactly one neutral continue, the exact
  sentence `"Your last turn ended without finishing a tool call. Continue from
  your last step using the tools."`; a second broken turn MUST halt the run with
  the existing `stalled` reason and a clear detail, and MUST NOT send a second
  nudge.
- A legitimate end state after a tool-less completed turn (halt card, open
  question, shipped reading, completed run) MUST raise no broken-tool-chain
  stall.
- A continue/correction after `turn_ended completed` MUST write a `session/prompt`
  on the same session id that starts a new turn, and `GET
  /v1/runs/{id}/corrections` MUST leave `queued` and read `injected` on the
  turn-begin/echo witness; no five-minute false failure and no stop+re-route.
- The continue prompt MUST NOT be dropped like CDT-884's first premise; the frame
  carrying it MUST start the turn.
- A correction to a halted run whose turn ended MUST be written to the session
  within one turn-begin window (SPEC-065 bound) and MUST NOT close `failed` with
  the queued-never-written 5m0s cause.
- A resume MUST carry every queued correction's message text in its prompt in
  order, close each carried correction `injected` on the resume turn witness, and
  write no duplicate `session/prompt`.
- CDT-884 and CDT-883 MUST stay unchanged; no new event kind, halt reason, or
  schema bump; `SteerAnswerWait`, `SteerQueueWait`, and `DefaultIdleTurnBound`
  keep their values; the generic idle-turn ladder for non-broken turns is
  unchanged.
- Every proof MUST be hermetic (synthetic event-sequence fixture session, temp
  root, ephemeral port); no journal, `.db`, or render is committed; the live
  sessions are read-only evidence.

## Test

- `bash control-plane/test.sh` — the Go suite including the reworked CDT-885
  proofs:
  - Structured broken-chain detection: synthetic event-sequence fixtures for
    shape (a) tool-less completed turn and shape (b) orphaned `tool_started`
    raise the immediate finding, serve `idle_turn: true`, take one neutral
    continue, and synthesize no tool call; a healthy completed tool pair keeps
    the 600 s bound (AC1, AC2).
  - End-state guard: halt card, open question, shipped reading, and completed
    run after a tool-less turn raise no broken-chain stall (AC7).
  - Second broken turn: a second broken turn after the neutral continue halts
    `halted:stalled` with a clear detail and sends no second nudge (AC8).
  - Continue after completed turn: a fake Grok ACP session that ended a turn
    completed receives the driver correction as `session/prompt`, echoes it,
    starts a new turn and runs a real tool; GET corrections reads `injected`
    (AC3, AC4).
  - Halted run correction: a halted run with a completed-turn session receives a
    correction within one turn-begin window, starts a turn, and closes
    `injected`, never the 5m0s queued-never-written cause (AC5).
  - Resume prompt: a resume with queued corrections carries every correction
    text in the resume prompt, closes each carried correction `injected` on the
    turn witness, and writes no duplicate prompt (AC6).
  - Guard: non-test `control-plane/` Go source and the continue prompt carry no
    model-specific strings (AC9).
  - Shipped surfaces: CDT-884 premise and CDT-883 ask regression tests pass
    unchanged; no new event kind, halt reason, schema bump, or bound change; the
    generic idle-turn ladder is unchanged (AC10).

## Validation

- Scoping evidence (2026-12-25, read-only): CDT-882 session
  `01a2928e-4bbd-7c50-a30d-ac6bbbb07dfe` `turn_ended completed` 14:25:34Z with no
  tool call (tool call printed as text), steer intent seq 301456 at 14:38:26Z with
  no outcome and no `turn_started` before the stop at 14:39:06Z; CDT-884 session
  `01a2928e-4936-7c00-8b16-850cade1590f` `turn_ended completed` 09:28:25Z with no
  tool call, continue at 09:39:49Z starting `turn_started` turn 1 on the same
  session id and running real tools.
- S155 evidence (2026-12-25, read-only): CDT-915 `halted:workflow_halt` at
  plan-approve, last turn ended 10:55:09Z, correction sent 11:00:40Z closed
  `failed` `no delivery within 5m0s: the queued correction was never written to
  the session`, resume turn started 11:03:09Z without the correction, operator
  card at 11:23:36Z.
- Pre-fix failure: a broken-tool-chain fixture waits for the 600 s idle bound; the
  completed-turn continue stays `queued`/fails at 5m or never starts a turn; the
  halted-run correction closes with the 5m0s cause; the resume prompt lacks the
  queued correction text.

## Version History

| Date | Change |
|------|--------|
| 2026-12-26 | CDT-885 rework (`DRIVER-RULING-885-REWORK-1`): rewrote the spec to structured host-event broken-tool-chain detection (no model-specific logic): shape (a) tool-less completed turn on a run with no end state, shape (b) orphaned `tool_started` before `turn_ended`; stall at once; one neutral continue then a `halted:stalled` halt on a second broken turn; added the guard, end-state, second-broken-turn, and synthetic-fixture ACs (AC1, AC7–AC9); kept the delivery work (AC3–AC6) and CDT-884/CDT-883 unchanged (AC10); confirmed AC1–AC14 under `### CDT-885` (`[process]`: AC11–AC14). |
| 2026-12-25 | CDT-885 scoped (light): created SPEC-066 from the CDT-882 wrap and CDT-884 evidence and the S155 halted-run correction miss; confirmed AC1–AC9 under `### CDT-885` (DSML short-bound stall without DSML execution, continue after completed turn starts a new turn and closes `injected`, prompt wording names the real tool, halted-run correction within one turn-begin window, resume carries queued corrections, CDT-884/CDT-883 unchanged, `[process]` live check / root-cause / patch release), with the S112 tension resolved against a DSML executor and the S113 Grok hook deferred to a follow-up. |
