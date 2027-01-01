# SPEC-077: Chiefd Boot Recovery Skips Superseded Attempts — Takeover, Deploy Resume, Stalled Retry, and Resume Refusal

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-31

**Covers**: `specs/core/SPEC-077-chiefd-boot-superseded-attempt-skip.md` (new); `control-plane/chief/takeover.go`, `control-plane/chief/actions.go`, `control-plane/chief/attempts.go`, `control-plane/chief/releasewatch.go`, `control-plane/chief/halts.go`, `control-plane/chief/errors.go`, `control-plane/chief/api.go`, `control-plane/chief/recovery.go`, `control-plane/chief/chief.go`, `control-plane/chief/takeover_test.go`, `control-plane/chief/actions_test.go`, `control-plane/chief/halts_test.go`, `control-plane/chief/cdt920_deploy_resume_test.go`, `control-plane/chief/cdt920_superseded_run_test.go`; tests `control-plane/chief/cdt965_takeover_superseded_test.go` new, `control-plane/chief/cdt965_resume_superseded_test.go` new; cross-pointers `specs/core/SPEC-044-chiefd-startup-takeover.md` (`### CDT-660`), `specs/core/SPEC-045-web-ui-v2-operator-actions.md` (M5), `specs/core/SPEC-054-chief-run-suspend-resume.md` (`### CDT-912`), `specs/core/SPEC-068-chiefd-superseded-run-recovery.md` (`### CDT-920`); `specs/TDD.md` index row

---

## Overview

On 2026-12-31 a superseded halted attempt came back on boot:

1. 02:44Z: `CDT-960-r3` halted `stalled` ("correction not delivered after runner restart").
2. The driver called `/retry`, which created `CDT-960-r4`; `CDT-960-r4` completed and shipped v2.10.64.
3. 09:20:41Z: chiefd 0.9.96 (v2.10.65) was deployed with `setup.sh`. At takeover the boot scan
   resumed `CDT-960-r3`: `lease_acquired reason=takeover`, `run_resumed reason=stalled`,
   `slot.grant`, `agent.start attempt 2`, `agent.handshake delivered`; the run then read
   `running`, phase `wrap`. The driver stopped it at once (`/stop`, `operator_halt`).

Same pattern as the earlier boot revival of a superseded `CDT-959` attempt (CDT-963 comments).
A revived superseded attempt takes a slot and can repeat work that already shipped: release
steps, Linear close, a merge.

CDT-920 defined the superseded reading and applied it to the recovery ladders, the deploy
resume, and the live-sibling refusals of `Chief.Resume`/`Chief.Retry`. It did not reach the
one automatic stalled-retry path chiefd runs at boot: the takeover scan's selection set. The
superseded reading is `supersededByAt` (`attempts.go`): a run is superseded when its replayed
state is terminal, or when its ticket's attempt-family winner (`liveWorkFamilyWinner`) is
another attempt — for a `T-rN` run, a later `T-rM` that carries the ticket (completed/shipped,
live, or an unarchived non-operator halt).

The defect sites (baseline `f2906b9f`, chiefd 0.9.98):

- `control-plane/chief/takeover.go` `takeoverSet` (:58–94) and `takeoverSelect` (:125–152):
  the selection set selects every `halted:stalled` run (and every expired-lease `running`/
  `claimed` run) with no attempt-family read; a superseded `T-r3` halted `stalled` is selected
  on the first watch tick of every boot. `TakeoverScan` runs each tick from `Watch`
  (`control-plane/chief/halts.go:352`).
- `control-plane/chief/takeover.go` `takeoverOne` (:345–405), `takeoverResume` (:619–650),
  `takeoverSpawn` (:571–606), `takeoverAdopt` (:478–493): each starts the cleaned run through
  `startSupervised*`; the agent's `resumesHalt` (`control-plane/agent/agent.go:1102–1104`)
  resumes any `halted:stalled` run automatically, `adoptRun` (`control-plane/agent/adopt.go:97–101`)
  does the same, and the admission grant takes a slot. No superseded re-check exists on any road.
- `control-plane/chief/actions.go` `Chief.Resume` (:107–143): refuses only via
  `refuseIfLiveSibling` (`attempts.go:365–373`, `liveSibling` over `claimed`/`running`/
  `suspended` only). A superseded halted or suspended `T-r3` whose `T-r4` is `completed`
  (terminal, not live) passes the check and resumes; `/resume` revives a superseded attempt
  whenever its newer attempt has finished.
- `control-plane/chief/attempts.go` `deploySuspendedSelection` (:311–360): selects among
  `suspended`/`claimed`/`running` attempts only; with `T-r3` suspended and `T-r4` completed the
  only candidate is `T-r3`, so the boot deploy leg resumes a superseded suspended attempt.
- `control-plane/chief/halts.go` `takeoverAnswered` (:143–152): a `halted:stalled` halt is
  answered only when the run's state moved past `halted:stalled`. A superseded stalled run
  left halted by the skip would page the operator through `ScanHalts` on the boot pass.

## Design decisions

- **One superseded reading.** Boot, takeover, deploy resume, `/resume`, and the recovery
  ladders all call the existing `supersededByAt` fold (the board family winner, `attempts.go`).
  No second definition of "superseded" is introduced; the board's `superseded_by` reading,
  the ladder skip, and the boot skip name the same newer attempt.
- **Takeover never acts on a superseded candidate.** The selection drops a superseded
  candidate before any claim, slot grant, resume row, or spawn; the skip is one idempotent
  `repair` row (`stepSuperseded`, outcome `skipped`, episode `superseded:<run>`, target
  `recovery:takeover`) naming the newer attempt, and the pass reports a `Skipped` line with the
  newer attempt named (`GET /v1/checks`). `TakeoverScan` journals the row; `takeoverSet` stays
  a pure read.
- **A skipped superseded stalled halt answers its page.** The skip is the takeover's answer to
  the `halted:stalled` halt, so `takeoverAnswered` also treats a superseded stalled run as
  answered; no page and no notify record pair.
- **`/resume` refuses a superseded attempt by name.** `Chief.Resume` answers a named error
  (`ErrSupersededAttempt`, 409) whose text names the newer attempt and journals one idempotent
  refusal row, unless a live sibling already owns the shipped `ErrLiveAttempt` refusal.
- **The deploy resume skips a superseded suspended attempt** and journals the existing
  `resume-skipped:<run>` row naming the newer attempt, which answers that run for episode
  close.
- **No retry-API change.** `Chief.Retry`, `agent.resumesHalt`, the takeover's closed selection
  states, the lease fence, and the stalled retry budget of 2 are unchanged.

## MUST

- Boot takeover MUST NOT resume, restart, grant a slot to, or spawn a superseded attempt in
  any selected state (`halted:stalled`, expired-lease `running`, expired-lease `claimed`); the
  superseded run keeps its state and carries one idempotent skip `repair` row naming the newer
  attempt.
- A superseded `halted:stalled` halt MUST NOT page the operator; the takeover skip answers it.
- `POST /v1/runs/{run}/resume` (`Chief.Resume`) MUST refuse a superseded attempt with a named
  error naming the newer attempt, write no spawn or slot row, and journal one idempotent
  refusal row.
- The deploy resume MUST skip a superseded suspended attempt and journal `resume-skipped:<run>`
  naming the newer attempt.
- Every skip or refusal MUST use the existing `/attempts.go` superseded reading
  (`supersededByAt` / the board family winner); a terminal run is always superseded.
- The highest attempt with no newer carrying sibling MUST keep its shipped takeover, stalled
  retry, deploy resume, and `/resume` path.
- Proof MUST be hermetic: temp journal, temp root, fake adapter, injected clock; no live
  chiefd, live journal, or model server is touched.
- No new event kind, halt reason, schema bump, retry-budget row, lifecycle-graph vertex, or UI
  work.

## Acceptance criteria

### CDT-965

- **AC1.** A boot takeover never revives a superseded `halted:stalled` attempt. With a journal
  holding `T-r3` halted `stalled` and `T-r4` completed (the shipped-work shape), the takeover
  pass a booted chiefd runs (`TakeoverScan` over the replay of the whole journal) leaves
  `T-r3` in `halted:stalled`: no `lease_acquired`, `run_resumed`, `agent.start`,
  `agent.resume`, or `stint_started` row is written on `T-r3`, no agent start or resume call
  names `T-r3`, and the queue ledger shows no `held` or `waiting` slot row for it. `T-r3`
  carries one idempotent skip `repair` row (`target: recovery:takeover`, step `superseded`,
  outcome `skipped`, episode `superseded:T-r3`) whose observation names `T-r4`; a second tick
  and a fresh chief over the same journal append no second row. Proof (hermetic chief tests:
  temp journal, fake adapter, injected clock): the r3/r4-completed fixture, re-tick plus
  restart idempotency, and the queue read.  
  Verify: bash control-plane/test.sh
- **AC2.** With `T-r3` halted `stalled` and `T-r4` still live (`running` or `claimed` with an
  expired lease), only `T-r4` is taken over. The boot takeover adopts `T-r4` alone — its
  takeover road lands on `T-r4` (`lease_acquired reason=takeover`, one `agent.start` or
  `agent.resume` intent, one stint row) and `T-r4` is granted a slot — while `T-r3` is skipped
  as in AC1 (stays `halted:stalled`, no slot, one skip row naming `T-r4`). Positive arm: a
  `halted:stalled` run whose ticket has no newer carrying attempt is still taken over as
  shipped (`run_resumed reason=stalled`, spends the stalled retry budget of 2). Proof (hermetic
  chief tests, fake adapter, injected clock): the r3/r4-live fixture and the highest-attempt
  stalled positive arm.  
  Verify: bash control-plane/test.sh
- **AC3.** `/resume` on a superseded attempt is refused with the newer attempt named.
  `Chief.Resume` (and `POST /v1/runs/{run}/resume`) on a superseded run — its replay state
  terminal, or its ticket's attempt-family winner another attempt, whether the run is halted
  or suspended — answers a named error (`ErrSupersededAttempt`, mapped to 409) whose text
  names the newer run id; it writes no lease row, no `run_resumed`, no spawn, and no slot row,
  leaves the run in its previous state, and journals one idempotent refusal `repair` row
  (target `recovery:resume`, observation naming the verb, the run, and the newer run id).
  Where the newer attempt is live, the shipped `ErrLiveAttempt` refusal (already naming it)
  stands and no second refusal row is written. Positive arm: the ticket's highest attempt with
  no newer carrying sibling resumes as shipped; `Chief.Retry` is unchanged (it refuses a live
  sibling exactly as shipped and gains no superseded arm). Proof (hermetic chief tests):
  superseded halted with a completed newer attempt, superseded suspended with a completed
  newer attempt, superseded operator-halt with a newer operator halt, live-newer refusal
  unchanged, highest-attempt resume and retry positive arms.
  Verify: bash control-plane/test.sh
- **AC4.** [process] Post-deploy, the driver runs the release gate's live check on the
  installed chiefd after the next `setup.sh` deploy to verify that no superseded attempt comes
  back: no `T-rN` run with a newer carrying
  attempt receives `lease_acquired`, `run_resumed`, `agent.start`, or a slot grant at boot; a
  superseded `halted:stalled` run stays halted and pages nothing; the readings (run ids, skip
  rows, slot ledger) are attached to Linear CDT-965.
- **AC5.** The boot skip covers every takeover-selected state, gates before acting, and reads
  the one shared superseded fold. A superseded candidate in any closed selection state
  (`halted:stalled`, expired-lease `running`, expired-lease `claimed`) is skipped before any
  claim, slot grant, `run_resumed`, or spawn: no lease row, no slot row, no agent call; the
  skip is reported as a `Skipped` line naming the newer attempt in the takeover report
  (`GET /v1/checks` per-run reading) and journaled once as AC1's row. The decision is the
  shared attempt-family fold (`supersededByAt`: the board family winner over the ticket's
  replayed attempts; a terminal run is always superseded), so boot, takeover, the recovery
  ladders, the deploy resume, and `/resume` name the same superseder: `T-r3` is superseded by
  `T-r4` when `T-r4` is completed, shipped, live, or an unarchived non-operator halt, and
  `T-r3` remains the ticket's carrier (not superseded) when the only higher attempt failed or
  was `operator_halt`-stopped. Proof (hermetic chief tests): one fixture per selected state
  superseded, the report and checks line, and the carrier-versus-failed-higher arm.  
  Verify: bash control-plane/test.sh
- **AC6.** A superseded stalled halt pages nothing and reads resolved to the operator. A
  `halted:stalled` run that is superseded counts as answered by the takeover skip: `ScanHalts`
  sends no page and writes no notify record pair for it, the halt row stays readable, and the
  board row carries no `needs_operator` reading (the existing superseded/resolved fold names
  the newer attempt). A non-superseded `halted:stalled` run whose takeover is refused or
  skipped for another reason still pages as shipped. Proof (hermetic chief tests, fake phone):
  the superseded stalled halt sends zero pages and reads superseded; the unrevived stalled
  halt still pages once.  
  Verify: bash control-plane/test.sh
- **AC7.** The boot deploy resume skips a superseded suspended attempt. The deploy leg's
  resume (`resumeDeployRuns` over `deploySuspendedSelection`) never resumes a suspended
  attempt that is superseded: the lower attempt is skipped, the existing `resume-skipped:<run>`
  step naming the newer attempt is journaled (the row answers that run for episode close), no
  spawn and no slot grant happen, and the highest suspended attempt with no newer carrying
  sibling resumes as shipped. Proof (hermetic chief tests): a suspended `T-r3` with `T-r4`
  completed is skipped with the newer attempt named; the r3/r8 live sequence resumes r8 only.  
  Verify: bash control-plane/test.sh
- **AC8.** Shipped surfaces stay compatible outside this ticket's scope: no new event kind,
  halt reason, schema bump, retry-budget row, lifecycle-graph vertex, or UI route/page/render;
  the takeover selection set's closed states (SPEC-044 `### CDT-660` AC1), the no-double-spawn
  lease fence, the stalled retry budget of 2 and its spent-budget refusal (AC10),
  `agent.resumesHalt`, and `Chief.Retry`'s API and live-sibling refusal stay as shipped;
  existing takeover, resume, halt-scan, and superseded-run tests pass unchanged or extend only
  where this spec amends their pinned reading (superseded candidates skipped, superseded
  stalled halt answered, superseded `/resume` refused).  
  Verify: bash control-plane/test.sh
- **AC9.** Spec and docs truth: `specs/core/SPEC-077-chiefd-boot-superseded-attempt-skip.md`
  `### CDT-965` carries these ACs; `specs/TDD.md` registers SPEC-077 with a matching title and
  status; cross-pointers state the amendment without removing a rule —
  `specs/core/SPEC-044-chiefd-startup-takeover.md` `### CDT-660` AC1 and AC10 name the
  superseded-skip amendment, `specs/core/SPEC-068-chiefd-superseded-run-recovery.md`
  `### CDT-920` names the boot/takeover/deploy/`/resume` extension of the superseded reading,
  `specs/core/SPEC-045-web-ui-v2-operator-actions.md` M5 names the `ErrSupersededAttempt`
  refusal, and `specs/core/SPEC-054-chief-run-suspend-resume.md` `### CDT-912` names the
  superseded suspended refusal; `bash tools/spec-lint.sh` and
  `bash skills/docs-drift/test.sh` pass.  
  Verify: bash skills/docs-drift/test.sh
- **AC10.** [process] Shipped as one patch release with `/release`: `control-plane/VERSION`
  bumps above baseline, the version triple (`CHANGELOG.md`, `.claude-plugin/plugin.json`, root
  `package.json`) matches, `bash control-plane/test.sh` is green before the release, and no run
  journal, `.db` file, or render is staged or committed; decision cards follow the operator
  answers (a card recording an answer the driver sent as a correction uses actor
  `claude-opus-driver`, `decided_by: operator`; autopilot's own gates stay `decided_by: auto`;
  never `decided_by: user`; the run writes neither an operator nor a `claude-opus-driver` card
  itself).

## Scope notes

- Filed AC map: filed AC1 → AC1; filed AC2 → AC2; filed AC3 → AC3; filed AC4 → AC4. Added ACs
  close gaps the ticket implies: AC5 (every selected state, act-time gate, one shared
  superseded fold), AC6 (skipped superseded stalled halt pages nothing), AC7 (boot deploy
  resume skips a superseded suspended attempt), AC8 (shipped-surface compatibility), AC9 (spec
  and docs truth), AC10 (`[process]` patch-release rules).
- Superseded reading (the code's own, CDT-920/CDT-956): `supersededByAt` in
  `control-plane/chief/attempts.go` returns the ticket's family winner over replayed attempts
  (`liveWorkFamilyWinner`); a source equal to the winner is not superseded unless terminal. A
  later attempt carries the ticket when it is `completed`/shipped, live
  (`claimed`/`running`/`suspended`), or an unarchived non-`operator_halt` halt; a later
  `failed` or `operator_halt` attempt does not displace the lower carrier. This spec applies
  that reading at boot rather than inventing a second one.
- Journaled skip: reuse `journalSupersededSkip` (`attempts.go:231–258`) with ladder lane
  `takeover` (target `recovery:takeover`, step `stepSuperseded`, outcome `skipped`, episode
  `superseded:<run>`, key `recovery:takeover:<run>#<episode>#superseded:<newer>`). The lane is
  a recovery record, not a rung: `ladderSteps` gains no member and `recoveryStepDue` is not
  called for it. `TakeoverScan` writes the row; `takeoverSet` stays a pure read.
- Takeover report: a superseded candidate is reported in `TakeoverReport.Skipped` with the
  newer attempt named in `Reason`, so `GET /v1/checks` carries it; this needs no new bucket.
- `/resume` refusal: new sentinel `ErrSupersededAttempt` in `control-plane/chief/errors.go`
  mapped to 409 beside `ErrLiveAttempt` in `control-plane/chief/api.go`; refusal row target
  `recovery:resume`, key `cdt965:superseded:resume:<run>:<newer>`. Order: the shipped
  live-sibling `ErrLiveAttempt` check runs first; the superseded check runs only when no live
  sibling refused, so the live-newer case keeps its shipped error and writes no second row.
  `resumeSuspended` and `Correct`'s halted-resume leg (`chief.go:1993–2008`) are reached
  through `Chief.Resume` or the deploy leg; `Correct` on a halted superseded run is out of
  scope for this ticket (SPEC-076 made it a resume door; no AC here governs `/corrections`).
- Deploy resume: `deploySuspendedSelection` excludes a suspended attempt whose
  `supersededByAt` names a newer attempt and records it in the `skipped` map with that newer
  id, so the existing `skipDeployRun` (`resume-skipped:<run>`) path answers it; no new step
  kind.
- Paging: `takeoverAnswered` (`control-plane/chief/halts.go:143–152`) returns true when a
  `halted:stalled` run is superseded, in addition to its shipped "state moved past
  `halted:stalled`" arm.
- Out of scope: `Chief.Retry` (operator answer: do not change the retry API), `agent.resumesHalt`
  and the agent supervision loop, `POST /corrections`' halted resume leg, recovery ladders
  already skipped by CDT-920 (`ladders.go`, `modelprobe.go`), idle-turn/correction-restart
  selection, the takeover selection set's closed states (SPEC-044 AC1), UI routes/pages/renders.
- Watched interaction: `correction_restart.go:372,389` resumes through `Chief.Resume`; a
  superseded suspended/running attempt whose correction restart resumes it now receives the
  named refusal (`ScanCorrectionRestarts` discards the error per tick). Correction-restart
  selection is not changed here.
- Live evidence (2026-12-31): CDT-960-r3 halted `stalled` 02:44Z with detail "correction not
  delivered after runner restart"; `/retry` created CDT-960-r4, which completed and shipped
  v2.10.64; chiefd 0.9.96 (v2.10.65) deployed 09:20:41Z, boot takeover resumed r3
  (`lease_acquired reason=takeover`, `run_resumed reason=stalled`, `slot.grant`,
  `agent.start attempt 2`, `agent.handshake delivered`), reading `running`/phase `wrap`; the
  driver stopped it (`/stop`, `operator_halt`). Same pattern as the boot revival of the
  superseded CDT-959 attempt in the CDT-963 comments.
- Code audit (baseline `f2906b9f`): every defect site above was read in the worktree before
  this spec was written.

## Test

- `control-plane/chief/cdt965_takeover_superseded_test.go` new — AC1, AC2, AC5, AC6: r3 halted
  stalled with r4 completed (boot skip, skip row, no slot, no agent call, idempotent re-tick and
  restart); r3 halted stalled with r4 running/claimed (r4 adopted only); superseded
  running/claimed candidate skipped before claim and slot; `Skipped` report line and
  `/v1/checks` reading; shared-fold carrier arm; `ScanHalts` pages nothing for a superseded
  stalled halt and still pages for an unrevived one.
- `control-plane/chief/cdt965_resume_superseded_test.go` new — AC3: `/resume` refusal for
  superseded halted and suspended attempts with a completed newer attempt (named error,
  journaled refusal, no spawn/slot, state unchanged); live-newer `ErrLiveAttempt` unchanged;
  highest-attempt resume positive arm; `Chief.Retry` unchanged.
- `control-plane/chief/cdt965_resume_superseded_test.go` — AC7: the deploy leg skips a suspended
  superseded attempt with `resume-skipped:<run>` naming the newer attempt; the r3/r8 sequence
  resumes r8 only.
- `control-plane/chief/takeover_test.go`, `control-plane/chief/actions_test.go`,
  `control-plane/chief/halts_test.go`, `control-plane/chief/cdt920_superseded_run_test.go` —
  AC8: the existing selection, spawn, resume, halt-scan, and superseded-run proofs pass
  unchanged or extend only at the amended seams.
- `bash skills/docs-drift/test.sh` and `bash tools/spec-lint.sh` — AC9 spec, TDD index, and
  cross-pointer prose.

## Validation

- Scoping evidence (2026-12-31): live incident summary as recorded in Linear CDT-965 and the
  CDT-963 comments; baseline `f2906b9f` (chiefd 0.9.98).
- Code audit named the defect sites in Scope notes; every site was read in the worktree at
  `f2906b9f` before this spec was written.
- Proof design: hermetic chief tests over a temp journal, fake adapter, fake phone, and an
  injected clock; no live model or live chiefd.

## Version History

| Date | Change |
|------|--------|
| 2026-12-31 | CDT-965: scoped (light) — new SPEC-077; filed AC1–AC4 confirmed and rewritten as AC1 (boot takeover skips a superseded `halted:stalled` attempt, no slot, no agent start, one idempotent skip row), AC2 (r3/r4-live: only r4 adopted; highest-attempt positive arm), AC3 (`/resume` refuses a superseded attempt with a named error naming the newer attempt; `Chief.Retry` unchanged), AC4 (`[process]` post-deploy driver check); AC5–AC10 added (every selected state gated before claim/slot/spawn with the shared `supersededByAt` fold, superseded stalled halt pages nothing, boot deploy resume skips a superseded suspended attempt, compatibility, spec/docs truth, `[process]` patch-release rules). |
