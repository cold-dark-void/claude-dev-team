# SPEC-080: Chiefd Handshake Failure Diagnostics, Handshake Retry Ladder, and Host-Restart Boot Recovery

**Status**: DRAFT
**Category**: core
**Created**: 2027-01-01

**Covers**: `specs/core/SPEC-080-chiefd-handshake-diagnostics-retry-ladder-and-host-restart-recovery.md` (new); `specs/TDD.md` (index row); `control-plane/agent/agent.go`, `control-plane/agent/runner.go`, `control-plane/agent/shim.go`, `control-plane/hostadapter/capture.go`, `control-plane/chief/ladders.go`, `control-plane/chief/recovery.go`, `control-plane/chief/actions.go`, `control-plane/chief/chief.go`, `control-plane/run/budget.go`, `control-plane/run/machine.go`, `control-plane/run/raw.go`, `control-plane/journal/replay.go`, `control-plane/journal/state.go`; tests `control-plane/agent/cdt962_handshake_diag_test.go` new, `control-plane/chief/cdt962_handshake_ladder_test.go` new, `control-plane/chief/cdt962_boot_restart_test.go` new, `control-plane/chief/cdt860_runner_test.go`, `control-plane/chief/cdt957_handshake_backoff_test.go`, `control-plane/chief/cdt918_premise_ladder_test.go`, `control-plane/chief/cdt920_superseded_run_test.go`; cross-pointers `specs/core/SPEC-044-chiefd-startup-takeover.md` (`### CDT-860`), `specs/core/SPEC-070-chief-session-wait-and-deploy-ride.md` (`### CDT-957`)

---

## Overview

Two chiefd recovery gaps were observed on 2026-12-30.

**Handshake failure (driver case S188, CDT-961).** 05:17:54Z: CDT-961 got its
slot; the handshake was delivered (3 frames). 05:20:04Z: halted
`handshake_failed` — "no captured session id within 2m0s: the host never
answered the client handshake". 05:21:06Z: the ladder retried once as
CDT-961-r2; that attempt halted the same way at 05:23:12Z; the ladder then
asked the operator and stopped. 05:26Z: the driver retried by hand; CDT-961-r3
got session `01a2c569-f6e7-7891-8c1d-227feab58db1`.

Journal reading of the two failed attempts (`.claude/runs/run.db`, events
605162–605266):

- Attempt 1 (pid 981221) and CDT-961-r2 (pid 1017831): `agent.handshake`
  outcome `{"delivered":true,"frames":3}` at 05:17:54Z and 05:21:06Z; then
  **no `run_progress` row at all** for the full 120 s (the capture's
  `last_output_ts` never moved — zero stdout bytes), no `agent.session` row,
  no exit (the supervision never left through `runnerExit`), no JSON-RPC error
  frame. The halt fired at 05:20:04Z and 05:23:12Z.
- CDT-961-r3 (pid 1066099): stdout bytes landed 11 s after spawn
  (`run_progress` 05:26:25Z) and the session id at 05:26:50Z; premise
  delivered 05:27:51Z.
- Grok Build 1.0.122 memtrace for the two failed pids
  (`~/.grok/memtrace/1798607874-981221.jsonl`, `1798608066-1017831.jsonl`):
  the process was **alive** (30 s samples to the kill), threads flat at
  35 / 34 and allocated memory flat at ~20.5 MB / ~24.6 MB; r3's same sample
  point carried 39→49 threads and 49→130 MB allocated.
- CDT-958, CDT-959 and CDT-960 streamed `run_progress` every minute through the
  same window on the same host: the box was not frozen and other Grok sessions
  answered.
- chiefd journald at the same instants: one Grok stderr line per spawn
  (`ERROR failed to decode None: Invalid params`, present on the successful r3
  too); no other child output.

So the name for the 2026-12-30 cause: a **Grok 1.0.122 startup stall** — the
child was alive but stuck in its own startup (no stdout, no session directory,
flat threads/memory, no exit, no error frame), so `session/new` was never
answered. It is not a slow `session/new` answer under load, and it is not a
chiefd handshake bug; chiefd could not tell it apart from a slow answer
because it recorded nothing about the child between handshake and timeout, and
the ladder gave up after one retry.

**Host restart (WSL restarted twice, S191).** 17:18:48Z boot: all four
running runs' recorded runner pids were dead; `lease_lost` halted each with
remaining 1 and the ladder's one retry resumed each, spending the reason's
budget. 17:28:20Z second boot: CDT-961-r3 and CDT-963 halted `lease_lost` with
`retry_remaining: 0` ("retry budget exhausted"); `/resume` was refused
(`ErrResumeSpent`) and the ladder asked the operator; only `/retry` worked and
allocated a new `-rN` attempt.

## Design decisions

- **The cause is named before the fix.** The 2026-12-30 cause is recorded in
  Linear CDT-962 with the journal, memtrace, and journald evidence above: a
  Grok Build 1.0.122 startup stall. It is a host bug; chiefd's fixes are the
  diagnostics, the fast-end readings, and the retry ladder.
- **Every failed handshake attempt records what the child did.** Between the
  handshake write and the halt, chiefd records per attempt the bounded stdout
  tail, the bounded stderr tail (both streams, native and shim runners),
  whether the process exited, its exit status, and whether any output byte
  landed — carried in the halt detail's observed cause and in one `repair` row
  (existing kind) keyed to the attempt. No new event kind, no new halt reason,
  no schema bump, no model-output parsing, no model-specific string matching.
- **A child that exits or answers an error frame ends the wait at once.** The
  exit leg and the capture's session-frame error reading already end the wait
  on the poll tick; the halt detail names the observed cause from one closed
  set: process exited (status), an error frame, no output, or output but no
  session id. The prefix `no captured session id within <bound>: ...` keeps the
  shipped bound wording (SPEC-070 `### CDT-957` AC2/AC4).
- **The handshake ladder retries three times per boot with growing backoff.**
  The per-boot allowance rises from 1 to 3 and the single 60 s backoff becomes
  30 s, 2 min, 5 min measured from the halt row, counted by the retry rows the
  boot already journaled. Each retry is one recovery step row; `Resume` when
  the attempt carries a journaled session, `Retry` (a fresh `-rN` attempt) when
  it does not. `RetryBudgets["handshake_failed"]` rises from 1 to 3 so the
  machine's budget admits the ladder's three resumes; the per-boot count stays
  the ladder's and the operator's question is still the ladder's last step.
- **A host-restart boot does not spend the lease_lost budget.** A boot pass
  that finds every recorded runner PID dead at once (at least one) marks its
  dead-runner halt as a host-restart halt (`host_restart: true`, an optional
  additive key on the existing `run_halted` payload): the halt does not count
  as a prior `lease_lost` halt, so the reason's budget stays 1 for the next
  boot. One host-restart halt per run per boot; a later death in the same boot
  is an ordinary dead-runner halt that spends the budget as shipped. Each
  host-restart halt's ladder retry is the shipped `Resume` on the run's own
  journaled session — no `-rN` attempt.
- **The operator's `/resume` of a `lease_lost` run is never budget-blocked
  when the session is intact.** `Chief.Resume` lifts the spent-budget refusal
  for `halted:lease_lost`; the resume route still refuses a run with no
  journaled `agent.session` row (`ErrNoJournaledSession`).

## MUST

- For every failed handshake attempt, chiefd MUST record the child's bounded
  stdout tail, bounded stderr tail, whether it exited, its exit status, and
  whether any output byte landed, and the `halted:handshake_failed` detail MUST
  name the observed cause: process exited (status), an error frame, no output,
  or output but no session id.
- A child that exits during the handshake or answers the session frame with a
  JSON-RPC error frame MUST halt the run within 1 s of that signal, never at
  the session-id bound.
- The `handshake_failed` ladder MUST grant up to 3 automatic retries per
  chiefd boot with backoff 30 s, 2 min, 5 min measured from the halt row, one
  journaled step row per retry, and MUST ask the operator once the three are
  spent; a session-less attempt's retry MUST start a fresh `-rN` attempt, a
  session-carrying attempt's retry MUST resume that session.
- A chiefd boot that finds every recorded runner PID dead at once MUST treat
  the dead runners as a host restart: each run resumes on its own journaled
  session, spends none of its `lease_lost` retry budget, and allocates no new
  `-rN` attempt; one host-restart halt per run per boot.
- An operator `/resume` of a `halted:lease_lost` run whose journaled session
  is intact MUST be allowed whatever the remaining retry budget.
- Every reading MUST be structured (exit code, capture readings, pidfile
  probe, stream bytes) with no model-output parsing and no model-specific
  strings.
- No new event kind, halt reason, retry-budget row, schema version bump,
  lifecycle-graph vertex, or Chief UI surface/route/page.
- Proof MUST be hermetic: fake host, fake runner, temp journal/root, injected
  clock, ephemeral port; no live chiefd, journal, or real model server is
  touched.

## Acceptance criteria

### CDT-962

- **AC1.** The `handshake_failed` ladder retries three times per chiefd boot
  with growing backoff before it asks the operator. A run halted
  `handshake_failed` gets up to 3 automatic retries in one boot (per-boot
  allowance 3, not 1), each retry one journaled recovery step row, with backoff
  measured from the halt row growing 30 s, 2 min, 5 min for retries 1, 2, 3; a
  retry resumes the journaled session when the attempt carries an `agent.session`
  row and starts a fresh `-rN` attempt when it does not; after the third retry
  fails the ladder journals the operator question once and stops, and
  `RetryBudgets["handshake_failed"]` admits the three resumes (3). Proof:
  hermetic chief test with a fake host that never answers the handshake and an
  injected clock — no step inside each backoff, one retry row at 30 s, 2 min and
  5 min, one question after the third.  
  Verify: bash control-plane/test.sh
- **AC2.** A child that exits or answers an error frame ends the handshake wait
  at once. With a fake host that exits during the handshake (exit code N), or
  one that answers the session frame with a JSON-RPC error frame, the
  supervision halts `halted:handshake_failed` within 1 s of the signal and never
  waits the 2-min bound; the halt detail names the observed cause — the exit
  status for an exit, the error frame for an error answer.  
  Verify: bash control-plane/test.sh
- **AC3.** A host that fails the handshake twice and answers on the third
  attempt starts the run with no operator action. With a fake host that refuses
  the first two attempts' handshakes and answers the third, the ladder drives
  attempt 1 → retry 1 → retry 2 on its own (two retry rows, no question row),
  the third attempt captures its session id, and the run starts.  
  Verify: bash control-plane/test.sh
- **AC4.** Every failed handshake attempt records what the host process did,
  and the halt detail names the observed cause. For each failed attempt, chiefd
  records the child's bounded stdout tail, bounded stderr tail, whether it
  exited, its exit status, and whether any output byte landed — in the halt
  record through the existing closed event kinds — and the
  `halted:handshake_failed` detail names the observed cause from the closed
  reading set: process exited (status), an error frame, no output, or output
  but no session id. Proof: agent tests with a silent-alive fake host (`no
  output`), an exiting fake host (exit status), and an error-frame fake host;
  readings are structured, no model-output parsing and no model-specific
  strings.  
  Verify: bash control-plane/test.sh
- **AC5.** [process] The cause of the 2026-12-30 failures is written in Linear
  CDT-962 before the fix lands, with the evidence in this spec's Overview and
  Scope notes (child alive with flat threads and memory, zero stdout bytes for
  the full 2-min wait, no session directory, no exit, no error frame; other
  runs streaming in the window); the ship gate reads the same sentence and
  `Done` means named, even though the cause is a Grok bug.
- **AC6.** A chiefd boot that finds every recorded runner dead at once treats
  the deaths as a host restart: each run resumes on its own journaled session
  and spends none of its `lease_lost` retry budget. In a hermetic chief test
  that boots chiefd twice over the same record with every recorded runner PID
  dead, every run resumes on its own session both times — no new `-rN` attempt
  is claimed — and each resume leaves the run's `lease_lost` budget window
  unspent (the next boot's dead-runner halt still carries the reason's
  remaining budget of 1).  
  Verify: bash control-plane/test.sh
- **AC7.** An operator `/resume` of a `halted:lease_lost` run whose journaled
  session is intact is always allowed, whatever the remaining retry budget; a
  `halted:lease_lost` run with no journaled session keeps the journaled-session
  refusal (`ErrNoJournaledSession`).  
  Verify: bash control-plane/test.sh
- **AC8.** [process] Ship as one patch with `/release`: `bash
  control-plane/test.sh`, `bash tools/spec-lint.sh`, and `bash
  skills/docs-drift/test.sh` pass; `control-plane/VERSION` bumps where the diff
  touches `control-plane/`; the plugin version triple (`CHANGELOG.md`,
  `.claude-plugin/plugin.json`, root `package.json`) matches; the release
  commit subject ends `(CDT-962)`; no run journal, `.db` file, render, or
  shell/SQL-named file is committed; decision cards follow the operator
  answers (a card recording an answer the driver sent as a correction uses
  actor `claude-opus-driver`, `decided_by: operator`; a gate autopilot passes
  by itself stays `decided_by: auto`; never `decided_by: user`).
- **AC9.** Shipped surfaces stay compatible: no new event kind, no new halt
  reason, no new retry-budget row, no schema version bump, no new
  lifecycle-graph vertex, no Chief UI surface/route/page; the closed ladder set
  stays closed and the handshake ladder still ends at its question step; the
  `lease_lost` retry budget stays 1 for an ordinary dead-runner halt; existing
  handshake-wait, recovery-ladder, resume, superseded-run, and takeover tests
  pass unchanged or extend only at the seams this spec amends (the per-boot
  handshake allowance/backoff and the host-restart `lease_lost` budget).  
  Verify: bash control-plane/test.sh
- **AC10.** Spec and docs truth: this spec's `### CDT-962` carries these ACs;
  `specs/TDD.md` registers SPEC-080 with a matching title and status;
  cross-pointers state the amendment without removing a rule —
  `specs/core/SPEC-070-chief-session-wait-and-deploy-ride.md` `### CDT-957`
  AC5 names the 3-retry 30 s / 2 min / 5 min schedule, the per-boot allowance
  of 3, and `RetryBudgets["handshake_failed"] = 3`, and
  `specs/core/SPEC-044-chiefd-startup-takeover.md` `### CDT-860` AC4 names the
  host-restart boot resume and AC5 the amended allowance; `bash
  tools/spec-lint.sh` and `bash skills/docs-drift/test.sh` pass.  
  Verify: bash skills/docs-drift/test.sh

## Scope notes

- **Filed AC map.** Filed AC1 (ladder retries 3 times with backoff, then asks)
  → AC1; filed AC2 (fake host exits during handshake: wait ends within 1 s and
  the halt detail names the exit status) → AC2; filed AC3 (fails twice, then
  answers: starts on the third attempt with no operator action) → AC3; filed
  AC4 (the 2026-12-30 cause is written in the ticket) → AC5. The issue's goal 4
  (clear reason: exited/no output/error frame) is folded into AC2 and AC4;
  "each retry is a journal event" is AC1. The S191 comment's acceptance
  criterion is AC6 and its `/resume` rule is AC7. Added ACs close gaps the
  ticket implies: AC8 (`[process]` patch release and decision-card
  provenance), AC9 (shipped-surface compatibility), AC10 (spec/TDD/cross-pointer
  truth).
- **Named cause (AC5), 2026-12-30.** Grok Build 1.0.122 startup stall on both
  failed attempts: the child process was alive throughout (memtrace samples
  every 30 s for pids 981221 and 1017831), threads and allocated memory stayed
  flat (35/34 threads, ~20.5 MB / ~24.6 MB allocated) where the succeeding r3
  reached 39→49 threads and 49→130 MB allocated, and **no stdout byte landed at
  all** for the full 120 s (no `run_progress` row; r3 landed its first bytes at
  11 s). No Grok session directory was created, no exit was observed, no
  JSON-RPC error frame was read. Other runs (CDT-958, CDT-959, CDT-960)
  streamed progress through the same window on the same host. The failure is a
  host-side startup stall before the ACP loop answered `initialize`/`session/new`
  — not a slow `session/new` answer under load.
- **Defect sites (baseline `063b2eeb`, v2.10.70):**
  - `control-plane/agent/agent.go` `handshakeHaltCause`: the timeout detail is
    the fixed sentence `no captured session id within <bound>: the host never
    answered the client handshake`; it does not say whether any output landed
    and no stdout/stderr/diagnostics record is written at the halt.
  - `control-plane/agent/runner.go` / `control-plane/agent/shim.go`: the native
    runner drains stderr to the agent's own stream (no bounded per-run stderr
    ring); the shim runner keeps `shimStderrTail` only at exit. Nothing reads a
    stdout/stderr tail or exit status at handshake halt time.
  - `control-plane/chief/ladders.go` `ScanHandshakes`: per-boot allowance
    `DefaultHandshakeRetriesPerBoot = 1`, single `DefaultHandshakeRetryBackoff
    = 60 s`, and the `session.id == "" && !freshRetry` arm sends any session-less
    `-rN` attempt straight to the operator question. This is why CDT-961-r2's
    session-less failure stopped after one retry.
  - `control-plane/run/budget.go` `RetryBudgets["handshake_failed"] = 1`: the
    machine budget admits only one resume, so a 3-retry ladder would be refused
    on the second resume.
  - `control-plane/chief/ladders.go` `haltDeadRunner` / `advanceLeaseLostLadder`
    and `control-plane/run/budget.go` `RetryBudgets["lease_lost"] = 1`: every
    dead-runner halt counts in `HaltPriorCount`, so a second boot's halt carries
    `retry_remaining: 0` and the ladder asks.
  - `control-plane/chief/actions.go` `Resume`: the spent-budget refusal
    (`ErrResumeSpent`) applies to `halted:lease_lost` too, so the operator's
    `/resume` is refused when the budget is spent.
- **Q1 (AC1) — resolved.** `DefaultHandshakeRetriesPerBoot` becomes 3 and
  `RetryBudgets["handshake_failed"]` becomes 3; the per-boot count stays the
  ladder's (journaled with `boot:<boot stamp>` episode keys) and the operator
  question stays the ladder's last step.
- **Q2 (AC6) — resolved.** "A boot that finds every runner dead at once" is the
  boot pass whose probes find at least one recorded runner PID and every one of
  them dead; the halt payload carries the additive optional key `host_restart`
  and `HaltPriorCount` skips such halts, so the budget window stays 1 for the
  next boot. One host-restart halt per run per boot; a later death in the same
  boot is ordinary.
- **Q3 (AC7) — resolved.** `/resume` of a `halted:lease_lost` run whose session
  is intact is allowed whatever the remaining budget; the route's
  `ErrNoJournaledSession` refusal stays for a run with no journaled session.
- **Q4 (AC4) — resolved.** The handshake diagnostics ride the existing `repair`
  kind (one row per failed attempt, structured observation) and the halt
  detail's observed cause; no new event kind, halt reason, or schema bump.
- **Spec id note.** `feat/CDT-973` already commits a `SPEC-080` on its own
  branch; if that lands on master first this spec renumbers to 081 at the
  merge (the shipped convention: file, H1, index row, Version History, and
  cross-references renamed together).
- **Out of scope:** Grok's own startup fix (named in the ticket, not chiefd's
  code); the Chief UI; the `stalled` correction-restart ladder; schema version
  changes; any model-output parsing or model-specific string matching.
- **Live evidence (2026-12-30):** journal events 605162–605266 (CDT-961,
  CDT-961-r2, CDT-961-r3 handshake/session rows), journal events 608081–608328
  (17:18Z first boot, 17:28Z second boot `lease_lost` rows), memtrace files
  `1798607874-981221.jsonl`, `1798608066-1017831.jsonl`, and
  `1798608374-1066099.jsonl`; all read before this spec was written.

## Alternatives considered

- **Raise the 2-min session wait again** — rejected: the failed attempts wrote
  zero stdout bytes in 120 s, so a longer wait would have waited on a stalled
  process without naming the cause.
- **Retry the handshake ladder without limit** — rejected: many retries
  straight away retry into the same stall; the per-boot count (3) plus growing
  backoff (30 s, 2 min, 5 min) bounds the loop and the worker.
- **Reset the `lease_lost` budget for every boot unconditionally** — rejected:
  a run crash on a healthy boot would get a fresh budget every time chiefd
  restarts; the host-restart reading is the boot's own evidence (every recorded
  runner dead at once) and the budget window otherwise stays as shipped.
- **Add a new halt reason for a stalled handshake or a host restart** —
  rejected: `handshake_failed` and `lease_lost` already name both readings; a
  new reason would break the closed halt vocabulary and the UI mapping.

## Test

- `control-plane/chief/cdt962_handshake_ladder_test.go` new — AC1, AC3: fake
  host that never answers (injected clock, backoff 30 s / 2 min / 5 min,
  three retry rows, one question, `RetryBudgets` 3) and a host that fails twice
  then answers (third attempt starts, no question).
- `control-plane/agent/cdt962_handshake_diag_test.go` new — AC2, AC4: exit
  during handshake (halt within 1 s, detail names the exit status, bounded
  diagnostics row), error frame (halt within 1 s, detail names the frame),
  silent-alive timeout (detail names `no output`, diagnostics row with empty
  stdout and exit status alive).
- `control-plane/chief/cdt962_boot_restart_test.go` new — AC6, AC7: two booted
  Chiefs over the same record with all recorded runner PIDs dead (each run
  resumes on its own session both times, no `-rN` claimed, budget unspent) and
  `/resume` of a `halted:lease_lost` run with a spent budget and an intact
  session.
- `control-plane/chief/cdt860_runner_test.go`, `control-plane/chief/cdt957_handshake_backoff_test.go`,
  `control-plane/chief/cdt918_premise_ladder_test.go`, `control-plane/chief/cdt920_superseded_run_test.go` —
  updated at the amended seams (per-boot allowance 3, backoff schedule,
  host-restart `lease_lost` budget accounting).
- `bash control-plane/test.sh` — full control-plane suite, including the new
  CDT-962 proofs and the existing handshake-wait, recovery-ladder, resume,
  superseded-run, and takeover tests (AC9).
- `bash tools/spec-lint.sh` and `bash skills/docs-drift/test.sh` — AC10 spec,
  TDD index, and cross-pointer prose.

## Validation

- Scoping evidence (2027-01-01): `.claude/runs/run.db` events 605162–605266 and
  608081–608328, `~/.grok/memtrace/` files for pids 981221, 1017831 and
  1066099, and chiefd journald lines for 2026-12-30 00:17–00:38 local; every
  defect site in Scope notes was read in the worktree at `063b2eeb` (v2.10.70).
- Proof design: hermetic tests over a temp journal and root, fake host, fake
  runner, injected clock; no live chiefd or model server.
- `bash tools/spec-lint.sh` exits 0 (`spec-lint: clean`); `bash
  skills/spec-tooling/check-format.sh` OK on SPEC-080; `bash
  skills/docs-drift/test.sh` passes; `bash skills/orchestrate/ticket-class.sh`
  returns `auth-secrets` on title + ACs.

## Version History

| Date | Change |
|------|--------|
| 2027-01-01 | CDT-962: SPEC-080 Chiefd Handshake Failure Diagnostics, Handshake Retry Ladder, and Host-Restart Boot Recovery registered — index row (Status DRAFT); AC1–AC10 (filed AC1–AC4 and the S191 acceptance criterion mapped; named Grok 1.0.122 startup stall cause recorded; host-restart `lease_lost` budget and `/resume` rule scoped). |
