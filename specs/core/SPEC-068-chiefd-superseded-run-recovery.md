# SPEC-068: Chiefd Superseded-Run Recovery — Single Live Attempt per Ticket, Halt Slot Release, and Stop from Any Non-Terminal State

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-26

**Covers**: `specs/core/SPEC-068-chiefd-superseded-run-recovery.md` (new); `control-plane/chief/ladders.go`, `control-plane/chief/actions.go`, `control-plane/chief/recovery.go`, `control-plane/chief/releasewatch.go`, `control-plane/chief/chief.go`, `control-plane/chief/slotsweep.go`, `control-plane/chief/suspend.go`, `control-plane/chief/errors.go`, `control-plane/run/machine.go`, `control-plane/run/budget.go`, `control-plane/journal/replay.go`, `control-plane/journal/state.go`, `control-plane/agent/agent.go`, `control-plane/agent/suspend.go`, `control-plane/queue/queue.go`, `control-plane/queue/ledger.go`; tests `control-plane/chief/cdt920_superseded_run_test.go` new, `control-plane/chief/cdt920_deploy_resume_test.go` new, `control-plane/chief/slotsweep_test.go`, `control-plane/agent/cdt920_stop_test.go` new, `control-plane/agent/slot_release_test.go`, `control-plane/queue/slot_release_test.go`, `control-plane/run/run_test.go`; cross-pointers `specs/core/SPEC-044-chiefd-startup-takeover.md` (`### CDT-731`, `### CDT-838`, `### CDT-860`), `specs/core/SPEC-045-web-ui-v2-operator-actions.md` (M4), `specs/core/SPEC-054-chief-run-suspend-resume.md` (`### CDT-912`), `specs/core/SPEC-059-grok-ask-user-question-park.md` (`### CDT-883`), `specs/core/SPEC-067-chief-premise-delivery.md` (`### CDT-918` AC2); `specs/TDD.md` index row

---

## Overview

On 2026-12-26 the v2.10.43 self-deploy revived superseded runs. `CDT-904-r3`
had halted `premise_undelivered` on 2026-12-24 and runs r4–r8 superseded it;
r8 was the live attempt, routed at 12:58Z. At 13:01Z chiefd deployed
v2.10.43 itself and the upgrade suspended r8; at 13:02Z the new CDT-860
ladders resent the undelivered premise to r3 — a new session started on the
same ticket and worktree while r8 was still live. The driver's comment added
the wider reading: the 13:02Z upgrade resume also revived CDT-904-r5
(`premise_undelivered` resend), resumed CDT-904-r8 and CDT-845-r2, and created
CDT-845-r3, which halted `premise_undelivered`. Halted runs CDT-904-r4
(`premise_undelivered`) and CDT-904-r7 (`workflow_halt`) kept held slots,
leaving CDT-845-r2 and CDT-920 in `slot.wait` for about 6 h. CDT-904-r8 read
`running` yet refused stop with "retry budget exhausted: operator_halt budget 0
is spent", and a suspend returned no error while the state stayed `running`.

The causes are structural, not one-off:

- The recovery ladders act on any run a halt filter matches. `newerAttemptActive`
  (`control-plane/chief/ladders.go`) is consulted only by the session-less
  handshake arm and counts only `claimed`/`running` newer runs; `ScanPremiseUndelivered`
  and the first-attempt handshake fresh retry never skip a superseded run.
- Nothing enforces one live run per ticket: a ladder resume, deploy resume,
  `Chief.Resume`, or `Chief.Retry` can make a second live attempt of the same
  ticket.
- `run.Machine.halt` keeps the held slot for `workflow_halt` and `operator_ask`
  (SPEC-044 CDT-731 D8 / CDT-838 AC1), and the sweep skips parked runs, so a
  parked halt can starve the host cap indefinitely.
- `chief.Stop` accepts only `running`, `claimed`, the parked halts, and
  `suspended`; `operator_halt`'s zero retry budget is counted across halts
  (`HaltPriorCount`), so a resumed run with one prior `operator_halt` refuses a
  second stop with `ErrBudgetExhausted`.

This spec defines superseded-run skip for every recovery ladder and every
resume path, the single-live-attempt-per-ticket invariant with its journaled
refusal, slot release on every halt, and stop from any non-terminal state.

## Design decisions

- **Superseded is a journal reading, not process memory.** A run is superseded
  when its replayed state is terminal (`completed`/`failed`) or the journal
  carries a run of the same ticket with a strictly higher attempt number
  (`attemptOf(ticket, id)`: plain slug = 1, `<slug>-rN` = N), whatever that
  newer attempt's state. A superseded ladder action writes one idempotent
  `repair` step row with outcome `skipped` naming the newer run id — no spawn,
  no steer, no resume, no question.
- **One live attempt per ticket.** A run is live when its state is `claimed`,
  `running`, or `suspended` (a halted attempt is dormant and may coexist). The
  recovery ladders, the deploy resume, `Chief.Resume`, and `Chief.Retry` refuse
  to make a second live run of one ticket; the refusal is a named error and a
  journaled reason naming the live run id. The deploy resume resumes, per
  ticket, only the highest-attempt suspended run.
- **Halt releases the slot; the session may stay alive.** Every reason in
  `journal.HaltReasons` releases a held slot inside the halt transaction; the
  parked `workflow_halt`/`operator_ask` session stays live but its slot is free
  and a resume/answer re-acquires through the admission gate. This amends
  SPEC-044 CDT-731 D8 and CDT-838 AC1–AC4 and SPEC-059 AC1/AC4.
- **Stop is valid from every non-terminal state.** `completed`/`failed` keep
  refusing with `ErrNotStoppable`. A zero-budget halt reason never refuses for
  a spent count: `operator_halt` always lands `retry_remaining: 0`, and the
  replay derivation matches. The halt edge accepts `operator_halt` from every
  halted state.
- **No new event kind, halt reason, schema bump, retry-budget row, or UI
  work.** Every refusal and skip rides the existing `repair` kind and the
  existing named error shape; the `repair` step rows keep `target:
  recovery:<ladder>`.

## MUST

- The premise resend and handshake retry ladders (including the first-attempt
  fresh retry) skip any run that is superseded; a skipped ladder action is
  journaled once, naming the newer run id.
- At most one live run per ticket; a resume, retry, deploy resume, or ladder
  that would make a second live run is refused, with a journaled reason
  naming the live run.
- After an upgrade, the live attempt — the highest attempt of the ticket — is
  the one that resumes; an older suspended attempt is skipped and journaled.
- A suspended run that waits for a slot lands `suspended`, closes its open
  slot wait, and stays suspended behind a waiting admission.
- Every halt releases the run's held slot (including `workflow_halt` and
  `premise_undelivered`); `GET /v1/queue` never shows a held slot on a halted
  run.
- Stop works from every state that is not terminal, including a resumed run
  whose `operator_halt` budget is spent.

## Acceptance criteria

### CDT-920

- **AC1.** A `premise_undelivered` resend or handshake retry ladder step never
  acts on a superseded run. A run is superseded when its replayed state is
  terminal (`completed` or `failed`) or the journal carries another run of the
  same ticket with a strictly higher attempt number (`attemptOf(ticket, id)`:
  plain slug = 1, `<slug>-rN` = N), whatever the newer attempt's state.
  `ScanPremiseUndelivered` and `ScanHandshakes` (including the first-attempt
  fresh-retry arm) skip a superseded run: no `premise_resend` steer or resume,
  no resume, no fresh attempt, and no operator question is spawned or written.
  A halted `premise_undelivered` run that has a newer retry gets no resend; a
  `handshake_failed` first attempt with a newer attempt gets no fresh retry;
  the ticket's highest attempt with no newer run keeps its shipped resend and
  retry path. Proof (hermetic chief tests: temp journal, fake adapter, injected
  clock): r3 halted `premise_undelivered` with r4..r8 present gets zero spawns;
  a first attempt `handshake_failed` with a newer attempt allocates no new
  attempt; the highest `-rN` halted `premise_undelivered` still gets its one
  resend and the highest `handshake_failed` with no newer attempt keeps its
  retry.  
  Verify: bash control-plane/test.sh
- **AC2.** Resuming after an upgrade picks the live attempt, not an older one.
  The deploy leg's resume (`resumeDeployRuns`) resumes, per ticket, only the
  live attempt — the highest-attempt suspended run of the ticket; an older
  suspended attempt of the same ticket is skipped and the skip is journaled in
  the release episode naming the live run, never resumed to a second live run.
  The recovery ladders on the new boot skip superseded halted runs, so the
  r3/r8 sequence resolves to r8 alone live: given r3 halted
  `premise_undelivered` and r8 suspended (the live attempt) on one ticket,
  after the upgrade only r8 is resumed and r3 receives no resend. A suspend of
  a run that is running but waiting for a slot (`slot.wait`) lands `suspended`
  in the journal and on every reader (run status, board, detail), closes its
  open slot wait, and no waiting admission resumes it or flips it back to
  `running`. Proof (hermetic chief tests: temp root, fake adapter, injected
  clock): the r3/r8 sequence resumes r8 only, with r3 journaled skipped naming
  r8; two suspended attempts of one ticket resume only the higher and journal
  the older skipped; a suspend of a slot-waiting run reads `suspended` with no
  pending slot wait and stays `suspended` across the next watch tick. The
  episode's close counts a skipped attempt as answered (its skip row is the
  word) and requires a liveness move for every resumed run, including a
  selected attempt resumed outside the deploy's suspended set. A refused deploy
  resume whose run is running or claimed is answered by the run itself: the
  leg journals `resumed:<run>` so the refused condition clears. A suspend row
  that landed after an earlier refused suspend keeps the run in the deploy's
  suspended set; the refusal answers only the suspend attempts before it.  
  Verify: bash control-plane/test.sh
- **AC3.** A ladder action on a superseded run is journaled as skipped, with
  the id of the newer run, and a second live run of one ticket is refused with
  a journaled reason. When any recovery ladder (`premise_undelivered`,
  `handshake_failed`, `lease_lost`, `idle_turn`, `model_outage`, `turn_error`)
  skips a superseded run it writes one idempotent `repair` step row (existing
  `repair` kind, `target: recovery:<ladder>`, outcome `skipped`) whose
  observation names the newer run id — idempotent across ticks and chiefd
  restarts. A run is live when its state is `claimed`, `running`, or
  `suspended` (halted attempts are dormant and may coexist). `Chief.Resume`,
  `Chief.Retry`, the deploy resume, and every ladder refuse to make a second
  live run of one ticket: the refusal is a named error (for the verbs) and a
  journaled reason naming the live run id (the ladder `skipped` row, a
  `repair` reason row for a verb, or the release episode's refused/skipped
  step for the deploy resume); no refusal writes a spawn, claim, or resume
  row. A halted run whose ticket has a live attempt is refused rather than
  resumed; a retry that would allocate a new attempt while another attempt of
  the ticket is live is refused with the same journaled reason; a resume of a
  suspended run is refused when another attempt of the ticket is live. The
  ticket's highest attempt with no live sibling resumes and retries as
  shipped. Proof (hermetic chief tests): a superseded halted run writes one
  skipped repair row naming the newer run, idempotent on re-tick and restart;
  resuming an older halted attempt while a newer attempt is live refuses with
  the named error and journals the live run id; retrying while an attempt is
  live refuses and journals; the highest attempt with no live sibling resumes
  and retries.  
  Verify: bash control-plane/test.sh
- **AC4.** [process] Post-deploy, the driver verifies on the installed chiefd
  through the release gate's live check after the next self-deploy that no
  old `-rN` run revives while a newer attempt exists — the r3/r8 shape
  resolves to one live attempt — that no halted run holds a slot in
  `GET /v1/queue`, that a resumed run whose `operator_halt` budget was spent
  accepts stop, and that a release-watch episode whose deploy completed — or
  whose episode the operator stopped — serves no open question or
  `needs_operator`; the readings (run ids, step rows, slot ledger) are
  attached to Linear CDT-920.
- **AC5.** A halted run never holds a slot: every halt reason in
  `journal.HaltReasons` — including `workflow_halt`, `premise_undelivered`,
  and `operator_ask` — releases the run's held slot inside the halt's own
  transaction (`run.Machine.halt`), with no parked exception. `GET /v1/queue`
  shows no `held` row for any halted run, and the takeover slot sweep
  releases a held slot on any halted run whether parked or not, and closes an
  open `slot.wait` row on a halted run as well as a held slot. A parked halt
  keeps its live session (`workflow_halt`, `operator_ask`) but its slot is
  free; its resume or answer re-enters the admission gate and waits for a slot
  like any resumed run. Both `workflow_halt` and `premise_undelivered` are
  explicitly tested, plus every `HaltReasons` reason and both terminal states:
  the slot reads `released` after each halt transaction, and a second run on
  the capped host is admitted instead of waiting behind the halted run. Proof
  (hermetic machine/queue/chief tests): the per-reason table over
  `journal.HaltReasons` plus `completed`/`failed` in `control-plane/queue`; a
  chief sweep fixture that releases a held slot on a parked `workflow_halt`
  and on `premise_undelivered`; the queue surface shows no held row for halted
  runs. The wait ledger pairs each `slot.wait` intent with its own outcome row
  (the fold sets `OutcomeSeq` on the wait it closes), so a halt or suspend
  after a closed wait closes the newest pending wait and never appends a
  second outcome for an already-closed wait (no `effect seq N already has an
  outcome` replay refusal; no waiting row left on a halted run). Proof: the
  hermetic queue test with two waits and a halt after the first wait closed,
  plus the halted-waiting-run sweep.  
  Verify: bash control-plane/test.sh
- **AC6.** `chief.Stop` (`POST /v1/runs/{run}/stop`) works from every state
  that is not terminal (`completed` and `failed` still refuse with
  `ErrNotStoppable`): `claimed`, `running`, `suspended`, and every named halt
  — the parked `workflow_halt`/`operator_ask` and the non-parked
  `premise_undelivered`, `handshake_failed`, `stalled`, `lease_lost`,
  `reconcile_failed`, `budget_exhausted`, `operator_halt`. For a run not
  already halted `operator_halt`, the stop lands `halted:operator_halt`, stops
  any live parked session, releases any held slot, and removes the run files;
  a run already halted `operator_halt` answers success without a second row.
  The journal's halt edge accepts `run_halted` with reason `operator_halt`
  from every halted state (amending the one halt-to-halt edge); other halt
  reasons keep their shipped source states. A run halted `operator_halt`
  (budget 0), resumed, running again, and stopped a second time succeeds: a
  zero-budget reason never refuses for a spent count — it always carries
  `retry_remaining: 0`, and the replay derivation matches; nonzero-budget
  reasons keep their spent-budget refusal. Proof (hermetic agent/chief/run
  tests): stop from each non-terminal state lands `halted:operator_halt`;
  stop of `completed`/`failed` still refuses; a halted→resumed→stopped run
  with one prior `operator_halt` lands with `retry_remaining` 0 and a clean
  replay. `new` is in the valid-from set too: a release-watch episode
  (`postrelease:<version>`) carries repair rows and no claim row, so stop
  claims it and lands `halted:operator_halt` (the agent's run-id check accepts
  the episode id shape). A stopped release-watch episode is dismissed: it
  serves no open question or `needs_operator`, the watch skips it on later
  passes without appending rows, and a supersede close tolerates it. A watch
  whose deploy completed never keeps a question open: a refused deploy resume
  clears its condition once the run is running or claimed (the leg journals
  the resumed row and the clearing `unblocked:resume` row); a deploy that
  recorded its spawn still folds its post-deploy half while a block row stands
  and journals its clearing row once the condition answers; a condition that
  re-blocks after a clear appends a new block row for its own question; a
  skipped older suspended attempt answers completion so the episode closes. Proof: stop of a
  `new` release-watch episode with a standing question reads
  `halted:operator_halt`, `needs_operator` false, no question, and a stable
  next scan; a refused resume on a now-running run clears the question and
  closes the episode once the run moves; a skipped older attempt does not
  block the close.  
  Verify: bash control-plane/test.sh
- **AC7.** Shipped surfaces stay compatible outside this ticket's scope: no
  new event kind, no schema bump; `journal.HaltReasons` and `run.RetryBudgets`
  keep their members and values (the zero-budget change affects only the
  spent-refusal arm); the closed recovery-ladder step lists, ceilings, named
  bounds, and question texts stay as shipped; the upgrade's suspend and
  session-load route, the premise text and CDT-909 bound, and the Chief
  UI/API response shapes for unchanged states remain; no UI route, page,
  render, or PNG read is added; existing premise, handshake, takeover,
  suspend/resume, slot, and operator-action proofs pass unchanged or are
  extended only where this spec amends their pinned reading (parked slot
  hold, stop valid-from set, `operator_halt` budget).  
  Verify: bash control-plane/test.sh
- **AC8.** Spec and docs truth: `specs/core/SPEC-068-chiefd-superseded-run-recovery.md`
  `### CDT-920` carries these ACs; `specs/TDD.md` registers SPEC-068 with a
  matching title and status; cross-pointers state the amendment without
  removing a rule — `specs/core/SPEC-067-chief-premise-delivery.md`
  `### CDT-918` AC2 names the superseded-skip amendment,
  `specs/core/SPEC-044-chiefd-startup-takeover.md` `### CDT-860` AC1/AC9 and
  `### CDT-731` AC3/AC7 and `### CDT-838` AC1–AC4 name the ladder, slot, and
  stop amendments, `specs/core/SPEC-054-chief-run-suspend-resume.md`
  `### CDT-912` and M8 name the resume-selection and stop amendments,
  `specs/core/SPEC-059-grok-ask-user-question-park.md` `### CDT-883` AC1/AC4
  name the slot-release amendment,
  `specs/core/SPEC-045-web-ui-v2-operator-actions.md` M4 names the stop
  valid-from amendment, and
  `specs/core/SPEC-063-chief-post-release-watch.md` `### CDT-861` AC8 names
  the stopped-episode and completed-deploy question-clearing amendment;
  `bash tools/spec-lint.sh` and `bash skills/docs-drift/test.sh` pass.  
  Verify: bash skills/docs-drift/test.sh
- **AC9.** [process] Shipped as one patch release with `/release`:
  `control-plane/VERSION` bumps above baseline, the version triple
  (`CHANGELOG.md`, `.claude-plugin/plugin.json`, root `package.json`) matches,
  `bash control-plane/test.sh` is green before the release, and no run
  journal, `.db` file, or render is staged or committed; decision cards follow
  the operator answers (a card recording an answer the driver sent as a
  correction uses actor `claude-opus-driver`, `decided_by: operator`;
  autopilot's own gates stay `decided_by: auto`; never `decided_by: user`; the
  run writes neither an operator nor a `claude-opus-driver` card itself).

## Scope notes

- Filed AC map: filed AC1 → AC1; filed AC2 → AC2; filed AC3 → AC3; filed AC4
  → AC4; filed AC5 → AC5; filed AC6 → AC6. Added ACs close gaps the ticket
  implies: AC7 (shipped-surface compatibility), AC8 (spec and docs truth),
  AC9 (`[process]` patch-release rules). Expected-behaviour bullets "at most
  one non-terminal run per ticket" and "a second one is refused, with a reason
  in the journal" are AC2/AC3: a run is live when `claimed`, `running`, or
  `suspended`; halted attempts are dormant and may coexist.
- Live evidence (2026-12-26): CDT-904-r3 halted `premise_undelivered` 12-24,
  superseded by r4–r8; r8 routed 12:58Z, suspended 13:01Z by v2.10.43 self-deploy,
  in `slot.wait`; 13:02Z ladders resent r3 with a new session on the same
  ticket/worktree; CDT-904-r5 revived, CDT-904-r8 and CDT-845-r2 resumed,
  CDT-845-r3 created and halted `premise_undelivered`; CDT-904-r4
  (`premise_undelivered`) and CDT-904-r7 (`workflow_halt`) held slots, leaving
  CDT-845-r2 and CDT-920 waiting about 6 h; CDT-904-r8 refused stop with
  "retry budget exhausted: operator_halt budget 0 is spent"; suspend returned
  no error while state stayed `running`.
- Code audit (baseline `6400208f`): `newerAttemptActive` in
  `control-plane/chief/ladders.go` counts only `claimed`/`running` newer runs
  and is used by the session-less handshake arm only; `ScanPremiseUndelivered`
  ignores newer attempts; `ScanHandshakes`' fresh-retry arm ignores newer
  attempts; `run.Machine.halt` skips `releaseSlot` for `ReasonWorkflowHalt`
  and `ReasonOperatorAsk`; `sweepReleasesState` skips parked halts;
  `chief.Stop` refuses all non-parked halts; `HaltPriorCount` counts
  `operator_halt` across halts while `RetryBudgets["operator_halt"] == 0`, so
  the second stop's `remaining = 0 - prior < 0` refuses; `admit`
  (`control-plane/agent/agent.go`) checks `IsTerminal` and `StatusHalted` but
  not `IsSuspended`, and `SuspendClose` releases only held rows, not an open
  slot wait.
- Open item for implementation: reproduce the live "suspend returns no error
  but state stays `running`" reading with a slot-waiting run; AC2's slot-wait
  clause names the required observable (suspended, open wait closed, no
  admission flips it back). The suspected path is the `admit` loop and the
  suspend/admission race, not the `SuspendClose` fold.
- Driver evidence (2026-12-26 23:10Z, v2.10.44 self-deploy at 22:50Z, chiefd
  @da3a0d9f): (1) the deploy created CDT-920-r4 (attempt 1, full premise) while
  CDT-920-r3 was live on the same worktree (AC1); (2) `postrelease:v2.10.44`
  sat in state `new` with `needs_operator`, its deploy refused the resumes of
  CDT-845-r2 and CDT-904-r8 with `agent: admission grant: journal: replay seq 0
  (side_effect): journal: replay is inconsistent: effect seq 579593 already has
  an outcome`, and stop answered "run is not stoppable: run is new" with no
  API to dismiss it (AC6); (3) CDT-904-r8 refused stop with "retry budget
  exhausted: operator_halt budget 0 is spent (halt 2)" (AC6); (4) CDT-904-r5
  was `halted:operator_halt` but still had a `waiting` slot row, and
  CDT-845-r2 waited although only 2 of 3 grok slots were held (AC5). Items 1
  and 3 are covered by the shipped v2.10.45 code and tests; item 4 is fixed
  by pairing wait outcome rows with their wait intents in the queue ledger;
  item 2 is closed by admitting `new` to stop (claim + halt), accepting the
  `postrelease:<version>` run-id shape in the agent, suppressing the question
  on a stopped episode, and clearing a refused resume once its run runs.
- Out of scope: UI routes/pages/renders, the premise text and CDT-909 bound,
  new event kinds or halt reasons, schema bumps, retry-budget rows, and
  changing the suspend/session-load matrix.

## Test

- `control-plane/chief/cdt920_superseded_run_test.go` new — AC1 and AC3:
  superseded premise-ladder and handshake-ladder skips, skipped `repair` row
  with the newer run id and idempotency, single-live-attempt refusals for
  `Resume`/`Retry`, and the highest-attempt positive arms.
- `control-plane/chief/cdt920_deploy_resume_test.go` new — AC2: the r3/r8
  upgrade sequence, deploy resume selecting the highest suspended attempt,
  older-suspended skip journaled, and suspend of a slot-waiting run.
- `control-plane/chief/cdt920_release_watch_test.go` new — AC6: stop of a
  `new` release-watch episode clears its question and the watch skips it; a
  refused deploy resume clears once the run runs and the episode closes; a
  skipped older suspended attempt does not block the close.
- `control-plane/queue/slot_release_test.go`,
  `control-plane/agent/slot_release_test.go`,
  `control-plane/chief/slotsweep_test.go` — AC5: per-reason halt release
  including `workflow_halt` and `premise_undelivered`, sweep releases parked
  halted slots, queue surface shows no held row for a halted run.
- `control-plane/agent/cdt920_stop_test.go` new, `control-plane/run/run_test.go`,
  `control-plane/chief/actions_test.go` — AC6: stop from every non-terminal
  state, `operator_halt` zero-budget re-stop, replay derivation, terminal
  refusals unchanged.
- `bash skills/docs-drift/test.sh` and `bash tools/spec-lint.sh` — AC8 spec,
  TDD index, and cross-pointer prose.

## Validation

- Scoping evidence (2026-12-26): live incident summary and driver comment as
  recorded in the ticket Overview; baseline `6400208f` (v2.10.43).
- Code audit named the defect sites in Scope notes; every site was read in
  the worktree at `6400208f` before this spec was written.
- Proof design: hermetic chief tests over a temp journal and fake adapter
  with an injected clock; hermetic machine/queue/agent tests for slot release
  and stop; no live model or live chiefd.

## Version History

| Date | Change |
|------|--------|
| 2026-12-26 | CDT-920: scoped (light) — new SPEC-068; filed AC1–AC6 confirmed and rewritten as AC1 (superseded ladder skip), AC2 (upgrade resume picks the live attempt; slot-wait suspend honored), AC3 (skipped ladder row naming the newer run; single live attempt per ticket), AC5 (every halt releases its slot, `workflow_halt` and `premise_undelivered` included), AC6 (stop from any non-terminal state; `operator_halt` zero-budget re-stop); AC4 is `[process]` post-deploy; AC7–AC9 added (compatibility, spec/docs truth, patch-release rules). |
| 2026-12-26 | CDT-920: driver evidence (v2.10.44 self-deploy, 23:10Z) — AC2 (skipped attempt answers completion; refused resume on a running run clears), AC4 (release-watch question reading), AC5 (wait ledger pairs each outcome with its wait intent), AC6 (`new` admitted to stop for `postrelease:<version>` episodes, stopped episode serves no question and is skipped, completed deploy never keeps a question open), AC8 (SPEC-063 cross-pointer), Scope notes, and Test list updated; rework shipped in v2.10.46. |
