# SPEC-065: Premise Turn-Begin Window — 120 s Default, Configurable Bound, and Never Cancelling a Turn That Began

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-24

**Covers**: `specs/core/SPEC-065-premise-turn-begin-window.md` (new); `specs/core/SPEC-044-chiefd-startup-takeover.md` (CDT-884 AC1/AC2/AC3/AC9 bound text and Notes); `control-plane/agent/agent.go` (`DefaultPremiseTurnBeginWait`, `premiseTurnBeginWait`, `haltPremise`/`closePremiseOnWitness` witness-before-cancel), `control-plane/agent/prompt.go`, `control-plane/agent/config.go` (`premise_turn_begin_wait_s` reader), `control-plane/projectconfig/projectconfig.go` (new — the project-config read shell shared with `chief`), `control-plane/chief/seams.go` (the `phone_sid` reader over that shell), `control-plane/projectconfig/projectconfig_test.go` (new), `control-plane/agent/cdt884_premise_test.go` (bound assertion), `control-plane/agent/cdt909_premise_wait_test.go` (new); `docs/commands/setup.md` (the key), `docs/internal/control-plane/record-ownership.md` (row 13), `specs/TDD.md` (index row).

---

## Overview

Premise delivery halts healthy runs at the 10 s turn-begin bound. On 2026-12-23
four consecutive routes (CDT-904-r3 to -r6) landed `halted:premise_undelivered`
about 10 s after the route with the cause `no model turn began within 10s of
the premise frame write: the host streamed no turn-begin witness`. On r5 and r6
one other run was active and the model server answered a 1-token probe in
0.9 s — it is not only load.

The r5 host timeline (session `01a2a508`) shows the turn did begin: premise
write 22:32:23, MCP init done 22:32:25.8, `turn_started` 22:32:32.8 (about
9.8 s), then `turn_ended cancelled` 22:32:33.1 — chiefd's stop at the 10 s
bound cancelled a turn that had begun. Probe P-GK-PREMISE assumed 2–3 s; with
the 156-tool Linear MCP and the orchestrate skill text the host now needs
7–10 s.

`POST /v1/runs/{id}/resume` on the halted run recovers it (reloads the session
and delivers a continue prompt); `retry` does not, because a fresh session pays
the same start-up cost. This spec raises the window and makes it settable, and
closes the cancel-after-begin race.

## Design decision

- **Default 120 s.** `DefaultPremiseTurnBeginWait` becomes `120 * time.Second`.
  The deadline is `Agent.PremiseTurnBeginWait` when set (positive), else the
  default — the existing `premiseTurnBeginWait()` seam.
- **One bound, one clock (unchanged).** The MCP-init hold and the post-write
  witness wait both count from the renderable tick on one bound (SPEC-044
  ### CDT-884 AC9); only the number moves.
- **Setting home.** `premise_turn_begin_wait_s` — a top-level JSON integer of
  seconds ≥ 1 and within one day — in `$MROOT/.claude/dev-team/config.json`,
  beside `phone_sid` and `linear_sync` (record-ownership row 13, plugin-owned,
  `plugin-only`). The file's read shell — path, record-root seam, read, decode,
  and the causes a config that cannot be read answers — is the one
  `control-plane/projectconfig` helper chief's `phone_sid` reader rides too;
  this key's reader and policy stay in `control-plane/agent`.
  The agent construction chiefd calls (`agent.New`, which already resolves
  `$MROOT/.claude/dev-team/node.json` through `journal.MROOT()`) reads the key
  and sets `Agent.PremiseTurnBeginWait`; chiefd reads nothing else and writes
  nothing back. Absent, `null`, or an empty string resolves to 120 s. An
  unreadable or invalid config (a non-integer, below 1, past the one-day
  ceiling) resolves to 120 s and prints one diagnostic line naming the key; it
  never refuses a start and never halts.
- **Witness before cancel.** The witness is read at the bound decision and
  re-read immediately before the halt's stop is issued. A witness that landed
  at any point before the stop is honored: the pair closes `delivered: true`
  with `turn_begin_ts`, no stop is sent, and no `premise_undelivered` halt is
  written. Once a turn-begin witness has landed the premise-bound path never
  cancels that turn.
- **Halt detail names the bound.** The `premise_undelivered` cause and the
  premise outcome's `turn_begin_wait_s` carry the deadline in force (the
  existing `no model turn began within %s …` template already renders the
  bound it used).

Considered and rejected:

- **An env override or systemd unit `Environment=`** — the unit stamps only
  `DEVTEAM_MROOT` and `PATH`; chiefd's existing config for operator settings
  is the project config, and changing a bound by editing a unit is box state
  rather than project state.
- **A Model-map layer key (`models.local.json`)** — the Model map carries
  model, effort, and spawn/run slot caps resolved per spawn; the premise
  window is one chiefd-wide supervision bound, not a model choice.
- **Stopping the child at the bound when a witness may still land** — the
  host answers chiefd's SIGTERM with `turn_ended cancelled`; a begun turn is
  work already in flight, so a witness that arrived before the stop wins over
  the bound.
- **A second wait or a retry of the first prompt past the bound** — the bound
  is one wait on one clock (CDT-884 AC9); a second prompt would re-send a
  premise the session may already be running.

## MUST

- `DefaultPremiseTurnBeginWait` MUST be 120 s; `premiseTurnBeginWait()` MUST
  answer the configured positive `Agent.PremiseTurnBeginWait` when set and the
  default otherwise.
- The agent MUST resolve `premise_turn_begin_wait_s` (positive integer
  seconds, within one day) from `$MROOT/.claude/dev-team/config.json` at
  construction; absent, `null`, or empty MUST resolve to 120 s; an invalid or
  unreadable value MUST resolve to 120 s with one diagnostic note naming the key
  and MUST NOT refuse a start or halt. The project-config read shell MUST be one
  in-tree helper shared with `chief`'s `phone_sid` reader
  (`control-plane/projectconfig`), with each key's validation and policy kept in
  the package that owns the key.
- The MCP-init hold and the post-write witness wait MUST stay one bound on one
  clock (SPEC-044 ### CDT-884 AC9).
- A turn-begin witness that lands before the premise-bound stop MUST be
  honored: `agent.premise` closes `delivered: true` with `turn_begin_ts`, no
  stop is sent for the premise bound, and no `premise_undelivered` halt is
  written. No premise-bound path may cancel a turn whose witness landed.
- The `premise_undelivered` halt detail and the premise outcome's
  `turn_begin_wait_s` MUST name the deadline actually used.
- No new event kind and no new halt reason: `agent.premise` and
  `premise_undelivered` remain the records; `SteerAnswerWait`,
  `SteerQueueWait`, and every other halt or recovery ladder stay unchanged.
- `docs/commands/setup.md` MUST name `premise_turn_begin_wait_s`; record-ownership
  row 13 MUST name its single reader; SPEC-044 `### CDT-884` AC9 MUST state the
  120 s default and point at this spec.

## Acceptance criteria

### CDT-909

- **AC1.** The premise turn-begin deadline defaults to 120 s and is configurable: `DefaultPremiseTurnBeginWait` is `120 * time.Second`; `premiseTurnBeginWait()` answers `Agent.PremiseTurnBeginWait` when it is positive and the default otherwise; agent construction resolves the top-level integer `premise_turn_begin_wait_s` (seconds ≥ 1) from `$MROOT/.claude/dev-team/config.json` and sets the bound from it; the key absent, `null`, or empty resolves to 120 s; an unreadable config or invalid value (non-integer, below 1, past the one-day ceiling of `86400`) resolves to 120 s and prints one diagnostic line naming `premise_turn_begin_wait_s` without refusing a start or halting. In the proof, a fixture config naming `premise_turn_begin_wait_s: 45` yields a 45 s bound, `86400` yields a 24 h bound, an absent key yields 120 s, and `premise_turn_begin_wait_s: "fast"` and `86401` each yield 120 s plus the one note.  
  Verify: bash control-plane/test.sh
- **AC2.** A healthy slow start is not halted: a fake host whose first turn-begin witness lands 30 s after the premise frame write (within the 120 s default deadline, injected clock) closes `agent.premise` `delivered: true` with the witness's `turn_begin_ts`, writes no `delivered: false` outcome and no `premise_undelivered` halt, and the run keeps running; the same holds on a configured bound for a witness landing after 10 s and before that bound.  
  Verify: bash control-plane/test.sh
- **AC3.** A host that never begins a turn still halts at the deadline: a fake host that emits no turn-begin witness closes `agent.premise` `delivered: false` with `no_turn_begin: true` and `turn_begin_wait_s` equal to the deadline, and the run lands `halted:premise_undelivered` at that deadline (not before, not after) with the slot released; the same on a configured short bound.  
  Verify: bash control-plane/test.sh
- **AC4.** The halt detail names the deadline it used: the `premise_undelivered` halt detail (and the no-turn cause surfaced on `/v1/checks`) carries the deadline in force (`no model turn began within <bound> of the premise frame write …`), by its own value for the 120 s default and for an overridden bound, and the premise outcome's `turn_begin_wait_s` matches it; no halt detail names 10 s when the bound is 120 s.  
  Verify: bash control-plane/test.sh
- **AC5.** A witness that lands before the cancel is honored and a begun turn is never cancelled: a fake host whose turn-begin witness lands after the tick that read the capture and before the halt's stop is issued closes `agent.premise` `delivered: true` with `turn_begin_ts`, sends no stop or cancel to the child, writes no `premise_undelivered` halt, and the run continues; and once a turn-begin witness landed, the premise-bound path sends no stop for the rest of the run (no cancelled turn after begin).  
  Verify: bash control-plane/test.sh
- **AC6.** One bound on one clock and shipped surfaces unchanged: the MCP-init hold and the post-write witness wait still count from the same renderable-tick clock and spend one bound (`TestTheMCPInitGateAndTheWitnessWaitShareOneBound` passes unchanged); hosts that name no turn-begin decoder keep the write-side closure (CDT-884 AC8); no new event kind and no new halt reason; `SteerAnswerWait`, `SteerQueueWait`, and every other halt or recovery ladder are unchanged.  
  Verify: bash control-plane/test.sh
- **AC7.** Spec and docs name the new bound and key: `specs/core/SPEC-044-chiefd-startup-takeover.md` `### CDT-884` AC9 states the 120 s production default and points at `SPEC-065 ### CDT-909`; `docs/commands/setup.md` § `control-plane` names `premise_turn_begin_wait_s` in `$MROOT/.claude/dev-team/config.json` beside `phone_sid`; `docs/internal/control-plane/record-ownership.md` row 13 names the key's single reader; `bash skills/docs-drift/test.sh` passes.  
  Verify: bash skills/docs-drift/test.sh
- **AC8.** [process] Post-deploy, the release driver verifies on the live chiefd that the next routed fresh run starts and reaches its turn without a `premise_undelivered` halt, and attaches the reading (run id, `turn_begin_ts`, bound in force) to Linear CDT-909.
- **AC9.** [process] Shipped as one patch release with `/release` (plugin version triple and `control-plane/VERSION` bumped above baseline) with `bash control-plane/test.sh` green before the release; a ship-gate failure in a test this diff does not touch (chief-chat-today AC2 on master, CDT-910) is named as foreign in the halt and not fixed here; no run journal, `.db` file, or render staged or committed; decision cards follow the operator answers (driver correction actor `claude-opus-driver` with `decided_by: operator`; autopilot's own gates `decided_by: auto`; never `user`).

## Scope notes

- Filed criteria 1–5 map to AC1–AC5; AC6–AC9 add the shipped-surface guard, the
  spec/docs truth, the post-deploy driver check, and the patch-release rules.
- Scope is the premise turn-begin window in `control-plane/agent`
  (`DefaultPremiseTurnBeginWait`, `premiseTurnBeginWait`) and how chiefd sets
  it; no other halt or recovery ladder changes.
- Setting home is `$MROOT/.claude/dev-team/config.json` — chiefd's existing
  config, read at startup through the record root (record-ownership row 13,
  beside `phone_sid` and `linear_sync`); the setup doc names the key the way
  it names `phone_sid`.
- Workaround recorded, not changed: `POST /v1/runs/{id}/resume` on a
  `premise_undelivered` run reloads the session and delivers a continue
  prompt; `retry` still pays the same start-up cost.
- Outcome and checks naming stay as CDT-884 shipped them: `agent.premise`
  outcome `delivered: false` with `no_turn_begin: true`, `turn_begin_wait_s`,
  and the `premise_undelivered` halt with the named cause.
- Out of scope: other agent waits (`SteerAnswerWait`, `SteerQueueWait`,
  `PremiseSessionWait`), the recovery ladder, retry/resume semantics, a live
  model probe, and the chief-chat-today AC2 failure (CDT-910, foreign).

## Test

- `bash control-plane/test.sh` — the Go suite picks up
  `control-plane/agent/cdt909_premise_wait_test.go` (AC1 config lookup and
  default, AC2 30 s delayed witness, AC3 never-begins halt, AC4 named bound,
  AC5 witness-before-cancel) and the updated bound assertion in
  `control-plane/agent/cdt884_premise_test.go`; AC6 rides the existing
  one-bound, fail-open, and shipped-surface tests.
- `bash skills/docs-drift/test.sh` — AC7 docs, spec, and record-ownership
  prose.

## Validation

- Scoping evidence (2026-12-23): CDT-904-r3, -r4, -r5, and -r6 halted
  `premise_undelivered` about 10 s after the route; r5 host timeline (session
  `01a2a508`) premise write 22:32:23, MCP init done 22:32:25.8, `turn_started`
  22:32:32.8, `turn_ended cancelled` 22:32:33.1; one other run active and the
  model server answered a 1-token probe in 0.9 s.
- Code audit (baseline `a6136646`): `DefaultPremiseTurnBeginWait = 10 * time.Second`
  (`control-plane/agent/agent.go:115`), `premiseTurnBeginWait()` at
  `agent.go:3400`, the sole setter `Agent.PremiseTurnBeginWait` with no chiefd
  config reader; `closePremiseOnWitness` (`prompt.go`) checks the witness and
  the bound in one read, and `supervise` reaches `haltPremise` (which calls
  `stopQuiet`) from `pd.undelivered` with no second witness read before the
  stop.
- Proof design: hermetic fake Grok ACP host over the pinned P-GK-PREMISE
  capture with an injected clock; no live model.

## Version History

| Date | Change |
|------|--------|
| 2026-12-24 | CDT-909 round-1 rework (SPEC-003 copy-extract): the project-config read shell moves to the one shared `control-plane/projectconfig` helper that `chief`'s `phone_sid` reader rides too (path, record-root seam, read, decode, causes), each key keeps its own reader and policy; `premise_turn_begin_wait_s` gains the one-day ceiling (`86400` s) so an absurd value takes the invalid-value note instead of wrapping the bound; the witness-delivered close is one helper (`witnessDelivered`) called from all three witness sites; `agent.New` is one construction path. No AC rule removed. |
| 2026-12-24 | CDT-909: scoped (light) — filed criteria 1–5 confirmed and rewritten as AC1–AC5 (120 s default and `premise_turn_begin_wait_s` config key, 30 s delayed witness not halted, never-begins halt at the deadline, halt detail names the bound, witness-before-cancel honored); AC6–AC9 added (one bound/one clock and unchanged shipped surfaces, spec/docs truth, `[process]` post-deploy driver check and patch-release rules). SPEC-044 `### CDT-884` bound text updated to the 120 s default. |
