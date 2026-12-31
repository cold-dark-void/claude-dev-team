---
name: autopilot
description: |
    Shared autopilot policy — the one operational copy of SPEC-033. Auto-answers
    orchestration gates (scope-confirm / plan-approve / ship-choice) so a workflow
    runs unattended, and halts + escalates to a human on 7 of 8 blocking conditions
    (BC5 instead reroutes to /epic decompose and continues autonomously). Never
    removes a gate; only changes who answers it and records why (append-only
    decision cards). Cited by /orchestrate, /kickoff, /epic; those MUST cite,
    never restate.
user-invocable: false
---

# Autopilot

> **Contract home (SPEC-002 D1 cite-not-copy).** This SKILL is the **one operational
> copy** of the shared autopilot policy. `specs/core/SPEC-033-autopilot-policy.md`
> *defines* the contract; this file *carries* it; `/orchestrate`, `/kickoff`, and
> `/epic` MUST **cite** SPEC-033 / this SKILL
> and MUST NOT restate or fork the checklists, conditions, budget, or schema.

Autopilot is the opt-in mode in which a workflow's human-interactive **gates** — the
points that print a summary and *wait for user input* — are answered by the agent
instead of a human, so the run proceeds unattended. It is a **pure superset**: when
autopilot is inactive (default), every gate stays fully human-interactive with **no
behavior change** (SPEC-033 M1).

## The one framing (SPEC-033)

> Autopilot replaces every "**Wait for user**" with "**auto-answer the gate, unless a
> blocking condition fires**." It **never removes a gate**; it changes **who answers
> it and records why**.

If a blocking condition fires, autopilot **halts and escalates to the human** rather
than guessing (SPEC-033 M6/M7). It never proceeds past a hard block on its own.

## Mode activation (SPEC-033 M1–M2)

- **Opt-in, default off.** Inactive unless requested via the `--autopilot` argument
  or `AUTOPILOT=1` in the environment. Inactive ⇒ gates fully human-interactive.
- **Ship-intent tokens: borrowed release bumps, one land-no-release sentinel,
  and the auto tier (M2 / CDT-195 / SPEC-041 M1).** `--autopilot=<token>` MAY carry any of:
  1. a `/release` bump token (`patch` | `minor` | `major`) — **release** ship intent; or
  2. the non-release ship-intent sentinel `master` — **land-no-release** (squash-land onto
     a new `land/<ticket>` branch with **no** `/release`); or
  3. the auto tier token `auto` — the ship gate decides this item's concrete bump at the
     gate (`skills/autopilot/classify.md`, SPEC-041 M5). Flag-only like `master`; env
     NEVER carries it. Cards record the decided concrete bump — `auto` never appears in
     a `bump` field (SPEC-041 M3).
  For (1), autopilot treats the token as a *reference* to the `/release` vocabulary and
  MUST NOT redefine those bump semantics. For (2), `master` is a **flag-only ship-intent
  sentinel**, not a `/release` version: the decision-card records `bump:"master"`; the CLI
  spelling remains `=master`; and autopilot MUST NOT pass `master` to `/release`. Land git
  target under `master` is a new `land/<ticket>` branch cut at the worktree **baseline**,
  pushed non-force and registered in the release-train queue (SPEC-023) — the default branch
  never moves on this path, because its tip must equal a release tag at every pushed state
  (SPEC-033 M2 / CDT-597). The target is never a hard-coded ref literally named `master`. Env (`AUTOPILOT=1`) enables autopilot only and
  MUST NEVER carry a bump or sentinel — tokens are **flag-only**. Absent a token, autopilot
  MUST NOT auto-release and MUST NOT auto land-no-release; the default ship action is
  bounded by the `ship-choice` checklist below (SPEC-033 M2 — cite, do not fork).

---

## Per-gate answering checklists (SPEC-033 M3–M4) — `/orchestrate` only

The `scope-confirm` / `plan-approve` / `ship-choice` triad describes **`/orchestrate`'s
structure specifically** — the one workflow this triad fully fits. `/kickoff` and
`/epic` are handled per command below (M5); do not force a false 3×3 mapping.

At each gate, evaluate the checklist **in order**; only if **no** blocking condition
(M6) fires, emit the stated default answer.

### `scope-confirm` — default answer: `proceed`
*(orchestrate Step 2, "first escalation gate"; the flow otherwise waits on "Proceed with this scope?")*

*(Evaluate in the canonical BC1→BC8 ordinal order, first-match-wins — dropping BCs
that don't apply to this gate — so it agrees with the "8 blocking conditions" section.)*

1. Is the issue text sufficient to fix scope without guessing? → else **BC1** (ambiguity).
2. Does the scope imply any destructive / irreversible operation? → **BC3**.
3. Does assessed complexity fit one ticket, or is it an overflow? → **BC5** reroute (AC4).
4. Is the run within budget? → **BC6**.
5. Am I confident in `proceed`? → else **BC7**.

### `plan-approve` — default answer: `approve`
*(orchestrate Step 6, "second escalation gate"; waits on "Approve this plan?")*

*(Evaluate in the canonical BC1→BC8 ordinal order, first-match-wins — dropping BCs
that don't apply to this gate — so it agrees with the "8 blocking conditions" section.)*

1. Does every plan task carry concrete file paths **and** a verification step, **and** does
   the plan's `process_acs:` line equal the `[process]` tags in the spec's `### <ticket_id>`
   AC subsection (SPEC-033 M14(h) guard 2)? → else **BC1**. When the subsection holds K ≥ 1
   technical ACs, the `plan-approve` card's `rationale` MUST also carry the predicted
   ship-gate budget `m14-predict: acs=<K> budget=<B>` where `B = min(8 + 2·(K−1), 16)`
   (CDT-611) — informational, so a predicted M14 budget strain batches resume decisions into
   one user prompt instead of one per WP BC7 halt. The M14 investigator budget itself scales
   the same way (SPEC-033 M14(j): base 8, +2 per additional technical AC, ceiling 16 — named
   constants in `skills/council/engine.sh`), and an investigator that hits its cap with
   bundles in hand returns them with `"truncated": true`; the judge caps confidence on
   truncated evidence at the missing-verify bar.
2. Does any task perform a destructive / irreversible operation? → **BC3**.
3. Is the projected **counted** (non-excluded, M15) change within the per-PR hard cap
   and the per-file size cap? → **BC4**. The ~1000 LOC soft cap is non-halting discipline
   (SPEC-009); it MUST NOT trip BC4.
4. Does the plan's task graph exceed the single-ticket bound? → **BC5** reroute (AC4).
5. Budget (**BC6**) and confidence (**BC7**).

### `ship-choice` — default answer: `pr`
*(orchestrate Step 11; waits on "Options: 1 Create PR / 2 Show diff / 3 Review manually")*

`pr` (Create PR) is the reviewable, reversible option. A squash-merge (`merge`) MUST
NOT be auto-selected unless `--autopilot=<token>` was supplied with a **non-null**
ship-intent token (`patch` | `minor` | `major` | `master`) — explicit ship intent
(SPEC-033 M4). **Non-null token ⇒ `decision=merge`** (including `master`). Release vs
land-no-release is an **end-state branch on token class**, not a different ship-choice
`decision` — three terminals after a clean ship-choice:

| Terminal | Trigger | End path |
|---|---|---|
| **pr** | `autopilot_bump = null` → `decision=pr` | Create PR; stop (no land) |
| **land-no-release** | `decision=merge` + `bump=master` | N3a → squash → interactive-shape `git commit` on a new `land/<ticket>` branch → non-force `git push` that branch → `train-lib.sh register` (queue-only) → **no** `/release` (no version/tag/CHANGELOG), default branch unmoved → ship-history → Done |
| **release** | `decision=merge` + `bump ∈ {patch, minor, major}` | N3a → squash-stage → `/release <bump>` → ship-history → Done |

Self-answer / ship-choice records only `pr` or `merge` (+ card `bump`); dual land path
lives in `skills/autopilot/end-state.md` (SPEC-033 N3a). The `merge` decision-card value
maps to `/orchestrate`'s separate **"If squash merge requested"** branch (Step 11's later
squash path), **not** a numbered option in the Step-11 menu (which offers only Create PR /
Show diff / Review manually).

*(Evaluate in the canonical BC1→BC8 ordinal order, first-match-wins — dropping BCs
that don't apply to this gate — so it agrees with the "8 blocking conditions" section.)*

1. Did Step-10b spec-alignment pass (else **BC1** — a code/AC mismatch is a now-provably-
   unresolved scope/plan question) **and** did QA reach PASS (**BC2** not already tripped)? → else halt.
2. Is the ship action more irreversible than a PR (direct merge to a protected branch,
   force-push)? → **BC3**. **BC3 is evaluated UNCONDITIONALLY, even when `--autopilot=<token>`
   was supplied** — the token only satisfies "explicit ship intent" for `decision=merge`;
   it **never** exempts BC3. Force-push still BC3. Intentional baseline land under
   `=master` or a release token is authorized only when the N3a mechanical check passes
   (same safety as release land — not a false halt merely because default is protected).
3. Budget (**BC6**) and confidence (**BC7**). BC6 carries its M6 ship-choice carve-out here
   (CDT-610): a breached budget downgrades to a non-blocking warning — card #1 keeps the gate's
   default answer with `blocking_condition = null` and a `budget-warning:` rationale naming the
   breached cap with its measured value and cap — while confidence (**BC7**) is unchanged.

Before accepting the confidence answer, run `bash skills/autopilot/chief-e2e-gate.sh`. A diff
touching `control-plane/cmd/chiefd/web/` without a PASS record for the final HEAD and a clean
tree halts **BC7**, naming the served-page suite. A known-fail register entry naming the
shipped ticket also halts **BC7** until that ticket clears every entry and passes with zero
known-fails. A pass line from that helper is the ship
council's suite evidence; it does not replace the per-AC council pass.

See `skills/autopilot/ship-gate-council.md` for the mandatory per-AC council pass that gates
every clean ship-choice answer (SPEC-033 M14).

See `skills/autopilot/end-state.md` for the dual land end-state sequences (BC3
deterministic push-target check + squash-stage, then **release** via `/release` **or**
**land-no-release** without `/release`), gated behind `--autopilot=<token>` (N3/N3a).

One ordered pipeline: `skills/autopilot/ship-pipeline.md` composes the clean
ship-choice path — Stage 0 classify (`classify.md`, `--autopilot=auto` only,
SPEC-041 M5–M11) → Stage 1 decide (`self-answer.md`) → Stage 2 audit
(`ship-gate-council.md`) → Stage 3 execute (`end-state.md`). Read it instead of
wiring the stages by hand; it cites, it does not fork. Under `auto` the gate
order is fixed: the in-session two-stage classifier (deterministic Surface veto
after the LLM; output `{patch, minor, halt}` — never `major`) runs **before**
the ship-choice stages, and its decided bump — not `auto` — is the
`autopilot_bump` those stages see.

**Grok nest (SPEC-033 M14(l) / CDT-512-C6).** Cite, do not fork. On Grok at
`nest_depth>=1`, Stage 2 defers: `needs-parent-M14`, no BC7, no resume-ship y.
Parent at depth 0 runs M14. `resume-ship` y remains only for real council
disagree (`CONTRADICTED` / `UNVERIFIED` / unaudited AC — CDT-609: an all-pass
run below 80 is a pass-with-note, not a halt). Helper: `skills/autopilot/nest-host.sh`.
There is no resident daemon.

---

## The three-gate scheme fits `/orchestrate` only — `/kickoff` & `/epic` per command (SPEC-033 M5)

`/kickoff` and `/epic` do **not** map one-to-one onto the three gate names. The policy
records, per command, which real checkpoints autopilot answers, which are
**content-bearing** (halt — not self-answerable), and which have **no analog**. Verified
against `skills/kickoff/SKILL.md` and `skills/epic/SKILL.md`:

| Canonical gate | `/orchestrate` | `/kickoff` | `/epic` |
|---|---|---|---|
| `scope-confirm` | Step 2 (first escalation gate) — self-answerable | **No approval-gate analog.** Step 3 "resolve open questions" is the nearest pause but is **content-bearing** (needs answers, not yes/no) → blocking condition (**BC1**), never self-answer | A.5 approval gate, **scope half** (problem + ACs) — evaluated; **and** B.3 per-child handoff confirm, which **is** a repeated scope-confirm (per child, before any work) |
| `plan-approve` | Step 6 (second escalation gate) — self-answerable | **Does not exist.** Step 6 (TL plan) flows straight into Step 7 (TaskCreate); no "approve this plan?" prompt. Adding one is a **new gate** — a design decision **out of scope** here | A.5 approval gate, **plan half** (estimate / agent / depends_on / waves) — evaluated jointly with the scope half; **single atomic verdict** |
| `ship-choice` | Step 11 (ship options) — self-answerable, defaults to PR | **N/A** — `/kickoff` ends at the task graph and never ships | **N/A** at a gate — `/epic` ships only via B.7 seal (M14); it writes no code and spawns no IC; each child's real ship-choice lives **inside its own delegated `/orchestrate` Step 11** |

Notes the policy records:

- **(a) `/orchestrate` is the only workflow the three-gate scheme fully fits.** State
  this outright; do not paper over the gaps with an invented mapping.
- **(b) `/kickoff` has no self-answerable approval gate.** Its Step 3 open-questions
  pause is content-bearing — autopilot cannot answer it without **fabricating
  requirements**, so it is a blocking condition (**BC1** / M8), not a gate autopilot
  proceeds through. Its Step 4b **"GATE 1 (API verification)"** is its own blocking
  condition (**BC8** — M6.8). `/kickoff` has neither a `plan-approve` nor a
  `ship-choice` gate; autopilot MUST NOT synthesize either.
- **(c) `/epic` A.5's verdict is atomic.** The scope half and plan half are separable
  **for evaluation** (autopilot runs both checklists), but the source verdict is atomic:
  **decline = zero writes; approve = both scope and plan persisted.** There is no
  source-legal "approve scope, reject plan" outcome. Under autopilot the single answer
  is `approve` iff **both** halves pass every check; any half's blocking condition halts
  the whole gate. Autopilot also **forfeits** A.5's interactive "user may edit / merge /
  remove children" affordance — it can only approve-as-presented or halt; it MUST NOT
  silently drop or rewrite a proposed child.
- **(d) `/epic` A.6 execution-mode default = `orchestrate`.** A.6 persists a once-chosen
  execution mode (`kickoff` | `orchestrate`) to `state.json`. Under autopilot the default
  MUST be **`orchestrate`**, because `kickoff` mode dead-ends every child at B.5's
  human-only completion attestation (note f) — choosing it would guarantee an immediate
  halt at each child, defeating unattended execution.
- **(e) `/epic` B.3 is a repeated scope-confirm, not a ship-choice.** B.2 takes `head -1`
  of the ready set, so B.3 fires **per child**, and prints the same content shape as
  orchestrate Step 2 (title / problem / ACs / estimate / agent / deps) **before any work
  starts**; answering `y` starts planning and ships nothing. Autopilot answers it with the
  `scope-confirm` checklist. Mapping it to `ship-choice` would make autopilot block at
  **every** child, defeating the point.
- **(f) `/epic` B.5 kickoff-mode completion is a truth attestation — never self-answered.**
  In `kickoff` mode a child is marked `completed` only when the user confirms real
  completion ("never auto on plan file alone"). This is an **attestation of fact**, not an
  approval; autopilot MUST NOT self-answer it under any circumstances (N8). With the A.6
  `orchestrate` default this rarely arises, but the prohibition is absolute.
- **(g) Out of scope:** `/epic` Mode E `--redecompose` confirm is an explicitly
  user-invoked flag; autopilot does not spontaneously redecompose, so it is out of scope
  for this contract.

---

## Blocking conditions — 8, in evaluation order (SPEC-033 M6)

At every gate, **before** emitting the default answer, evaluate these **in this order**
and act on the **first** that matches. Seven are **hard-blocking** (halt + escalate);
**BC5** is the **only non-blocking** condition (self-reroute). This is the complete set —
autopilot MUST NOT invent additional auto-halt conditions.

1. **BC1 — Genuine ambiguity.** A scope/plan question still unresolved *after* an honest
   resolution attempt against the repo, the specs, and project memory. Ambiguity that
   memory or specs *do* answer is **not** a blocker. → **halt**.
2. **BC2 — QA failure past 3 bounces.** A **new autopilot-specific** threshold: when
   SPEC-026's `qa_bounces` for any task reaches **3**, autopilot halts. This counter is
   **separate from and additive to** `/orchestrate`'s pre-existing interactive triggers
   (Step 8 "stuck after 2 genuine attempts", Step 9 "3+ review-round deadloop"); it does
   **not** replace them, and those continue to fire independently (N7). → **halt**.
3. **BC3 — Destructive / irreversible operation.** The gated action would delete/overwrite
   user data, force-push, merge to a protected branch, drop a table, `rm -rf` outside the
   worktree, rewrite shared history, or otherwise be non-trivially reversible. → **halt**.
4. **BC4 — LOC hard-cap / file-size breach.** The projected or actual **counted** change
   (M15) exceeds the per-PR hard cap or the per-file size cap. Default per-PR hard cap is
   **2000 LOC**. Per-file cap is **1000 lines** on any counted file. The ~1000 LOC soft
   cap is **not** a BC4 halt. `--max-loc` (M16) may raise, tighten, or disable these as
   specified. BC4 fires **only** at `plan-approve`. → **halt**.
5. **BC5 — Complexity overflow.** The work meets the AC4 overflow criteria (below). This
   is the **only non-blocking** condition: autopilot MUST NOT halt for a human; it MUST
   **reroute to `/epic`** decompose (recording a `reroute-epic` decision card) and continue
   autonomously. → **reroute**.
6. **BC6 — Run-budget breach.** The run exceeds a budget cap (iteration or wall-clock).
   → **halt**, **except at `ship-choice`**: there the breach downgrades to a **non-blocking
   budget warning** (CDT-610) — the gate's default answer is emitted unchanged (card #1 written
   with `blocking_condition = null`) and card #1's `rationale` MUST carry `budget-warning:`
   naming the breached cap (`iteration` or `wall_clock`) with both the measured value and the
   cap. The cap gates new work; at ship-choice the work is finished and approved (spec-alignment
   passed, QA PASS), so halting abandons finished approved work and forces a manual resume
   (the recorded WP 1-01 friction). At every other gate BC6 stays a hard stop. No new field,
   no new gate value, no ninth BC.
7. **BC7 — Self-uncertainty.** In the gate-answering step itself, autopilot's confidence in
   the default answer is below the threshold (`confidence` < **80**, mirroring the council
   default). An honest "I'm not sure" MUST halt rather than proceed. → **halt**.
8. **BC8 — Unverified external dependency.** The `/kickoff` Step 4b **"GATE 1 (API
   verification)"** analog: an external API parameter, SDK/library flag, model capability,
   endpoint behavior, or config flag that a **confirmed AC depends on** verifies `IGNORED`,
   `DECORATIVE`, or `UNKNOWN`. Source forbids auto-proceeding: *"Do NOT silently design
   around an unproven capability."* This is **distinct from BC1**, not a variant: a
   `DECORATIVE`/`IGNORED` verdict is a **resolved-negative** (the capability was proven
   *not* to work), not unresolved ambiguity — so BC1, whose own text says specs/memory-
   answered ambiguity "is not a blocker," would mis-classify a resolved-negative as
   "resolved → proceed," the exact wrong outcome. The required human decision — drop/rework
   the AC, or proceed explicitly-marked-unverified — is a **product decision** autopilot
   MUST NOT self-answer. Fires only in `/kickoff`'s pre-spec phase (a phase-scoped condition,
   like BC2 which fires only in the IC/QA loop). → **halt**.

### Halt semantics (SPEC-033 M7–M8)

- On any hard-blocking condition, autopilot MUST: **(a)** stop before taking the gated
  action, **(b)** write a `halt` decision card (below) naming the ordinal blocking
  condition, **(c)** surface the halt to the human via the workflow's escalation path.
  Autopilot MUST NOT proceed past a hard block on its own. Halts MUST be **non-destructive**:
  no partial ship, no merge, no irreversible side effect at or after a halt.
- **Interactive-trigger mapping (M8).** Any point where the underlying workflow would
  interactively "wait for user" for a reason **not** in M6 (Step 8 stuck-after-2, Step 9
  deadloop, scope-creep) MUST also resolve via the closest M6 condition (it cannot wait
  on an absent human) — **halt-and-escalate for the hard-blocking mappings, or reroute
  for the BC5 branch** — recording that ordinal in the card: `stuck` → BC1 (halt);
  `deadloop` → BC1 (halt); scope-creep → **BC5 reroute** if it is an overflow, else BC1
  (halt). `/kickoff`'s own pauses map likewise:
  **Step 3 open-questions** and the **>4-open-questions pause** → BC1 (content-bearing);
  a **breaking-schema-change pause** → BC3 (irreversible-change class). (`/kickoff` Step 4b
  "GATE 1" is **not** an M8 mapping — it is its own first-class **BC8**.)

### Light-tier automatic extra review round (SPEC-033 M17; CDT-896)

Cite SPEC-033 M17; do not fork it. At Step 9 under `AUTOPILOT_ON` and
`ORCH_TIER=light`, when the Tech Lead's round-2 re-review still returns REQUEST
CHANGES, autopilot grants **one** extra Tech Lead round (round 3) by itself iff
all of M17 (a)–(d) hold: the round-2 blocking count is strictly below round 1's,
every remaining round-2 blocker names a concrete file path and a test file or
command, no round-2 blocker repeats a round-1 blocker (same file + same defect
identity), and no automatic extra round was already granted for this task.
Non-blocking notes are excluded from every check. Otherwise the existing BC1
`plan-approve` halt stands; a round-3 REQUEST CHANGES after a granted round
always halts BC1 (no second extra round). The grant is recorded as exactly one
`plan-approve` card with `decision: rework` (CDT-871), `decided_by: auto`,
`blocking_condition: null`, `actor: orchestrator`, the frozen budget snapshot
copied from the plan-approve freeze (AC9 path 1), a fresh `wall_clock_s`, and a
rationale naming both rounds' blocking counts and the file+test fact; no
operator or user card. Autopilot off and standard/full tiers are **unchanged**
(the 3-round deadloop stays); counted size alone never grants (AC E).
Deterministic evaluator (subprocess CLI, never sourced, no LLM, malformed input
fails closed to halt): `skills/autopilot/rework-budget.sh`. Wiring:
`skills/orchestrate/steps/09-review.md` light branch.

---

## Run-budget defaults (SPEC-033 M9)

A per-run budget with two caps, both env-overridable:

| Cap | Default | Env override | Counts |
|---|---|---|---|
| `iteration_cap` | **25 stints** | `AUTOPILOT_ITERATION_CAP` | one **stint** per agent spawn inside the run: each IC task attempt, each Tech-Lead review round, each QA run, and the PM/TL kickoff spawns |
| `wall_clock_cap` | **45 minutes** (2700 s) | `AUTOPILOT_WALLCLOCK_CAP` | elapsed time from autopilot run start |

Rationale (normative baseline for later tuning): a healthy L-sized ticket runs ~10–15
stints and 10–25 min under parallel agents; the defaults give ~2× headroom before
declaring a runaway. **Scope of a run:** `/orchestrate` = one ticket. `/epic` = the
per-child budget applies to each child's own `/orchestrate` run; the epic-level walker
adds its own decompose iteration budget and MUST NOT let a single child's breach silently
consume the whole epic (each child's BC6 halt is child-scoped). A single shared default
suffices across workflows — `/kickoff` and `/epic` Mode A are short (~2–6 stints) and sit
far under the cap; and because they have *fewer* self-answerable gates (M5), autopilot
tends to **halt earlier** there, lowering budget pressure. The 25-stint / 45-min defaults
stand unchanged for `/kickoff` and `/epic` Mode A. `/orchestrate` MAY auto-tune per
**M9b**. Auto-tune MUST NOT apply to `/kickoff` or `/epic` Mode A. Breaching either cap
trips **BC6**.

### M9a — approval wait is excluded from BC6 (SPEC-033 M9a; user decision 2026-09-28)

Time a live `/orchestrate` autopilot run spends blocked on a human approval — a
refused tool call, a permission prompt, or any other in-run "wait for the user" —
MUST NOT count toward BC6. Before it blocks, the orchestrator writes an
`approval-wait:` halt card through the `self-answer.md` §3f freeze recipe:
`decision=halt`, `decided_by=auto`, `blocking_condition` 1 (3 when the refused
action is destructive, M6.3), `gate` = the last gate this run answered
(`scope-confirm` or `plan-approve`; `scope-confirm` before the first gate; never
`ship-choice`), the current `run_id` and ITER, and a `rationale` starting with
`approval-wait:`; `budget.wall_clock_s` is the **active time up to the wait**
(`skills/orchestrate/steps/cross-cutting.md` § "Approval wait under autopilot"
owns the field set). If that card's `budget-check.sh` call already reports a
breach, the card is a **BC6 halt** instead and no re-mint follows. On the
human's reply, the `00-resolve.md` re-mint fence re-mints
`run_start_epoch = now − resume-state.sh --accumulated` (the M9a synthetic
epoch); `run_id` stays. No wait card follows ship-choice card #1 (BC6 is not
evaluated after it). `/kickoff` and `/epic` Mode A are unchanged. BC6 remains a
hard stop for **active** time: this excludes human wait time only, and a run
that never waits keeps the old measure. No card field, gate value, `type`, or
ninth BC is added.

### M9a.1 — Spawn slot wait is excluded from BC6 (SPEC-033 M9a; CDT-721-C3)

Time a live `/orchestrate` autopilot run spends blocked on a host **Spawn slot** —
a denied spawn from the host tripwire, a concurrency cap, or slot exhaustion —
MUST NOT count toward BC6. It is the machine-pause sibling of the approval wait
above, so it reuses the M9a bracket instead of inventing a second rule. On the
denial the orchestrator runs `slot-wait.sh begin <TICKET-ID> <RUN_ID>`; after the
retry spawns, `slot-wait.sh end <TICKET-ID> <RUN_ID>` prints `WAIT_DELTA` and the
cumulative `WAITED_S`, and the `cross-cutting.md` fence ("Re-mint after a spawn
slot wait") re-mints `RUN_START_EPOCH += WAIT_DELTA` — the same M9a
synthetic-epoch basis; `RUN_ID` stays.

- **No card at begin or end.** A slot wait is a queue, not an M8 halt, so it writes
  no decision card and MUST NOT reach `backoff-state.sh` — a run that is merely
  queued is not an open blocker. Gate cards carry the cumulative total as
  `budget.waited_s` (additive nullable, `schema_version` stays 1, populated from the
  process-local `AUTOPILOT_WAITED_S` snapshot; M13 owns the schema — cite it).
- **The already-breached rule comes first.** Run the gate recipe's
  `budget-check.sh` call before entering the wait. If it already reports a breach,
  write the BC6 halt card and do **not** bracket: a breached budget is a hard stop,
  not a pause (the M9a rule, mirrored).
- **Fail direction.** Every state-file failure — unwritable, corrupt, missing, a
  run-id mismatch, clock skew — degrades to "the wait counts" (`WAIT_DELTA=0`),
  never to silent exclusion. A lost bracket over-charges toward a false halt; it
  can never under-charge a runaway.
- **Resume re-accumulates active time only.** Cards carry active-only
  `budget.wall_clock_s`, so the Step-0 synthetic epoch drops the waits; a wait left
  open by a dead run is discarded on the run-id mismatch and never credited.

State: `$MROOT/.claude/autopilot/<TICKET-ID>.wait.json` — git-ignored local state
like the back-off timer file, never a decision record. `/kickoff` and `/epic`
Mode A are unchanged. No ninth BC, no new gate value, no card `type`, no cap
flag; `budget-check.sh` is untouched (the epoch it is fed is already
wait-excluded).

Verify: bash skills/autopilot/test-slot-wait.sh

### M9b — `/orchestrate` auto-tune (SPEC-033 AC9 / M9b / CDT-733; M12)

Cite SPEC-033 AC9. Do not fork the table. `budget.tier` is not `--tier` and is not
`council_tier`.

Signals at `plan-approve` (caller-supplied): `tasks`, `projected_loc` (M15
`loc-exclude.sh is-excluded`; `--max-loc=unbound` MUST NOT zero it), `waves` (no
`depends_on` and no wave labels → 1), `estimate` (local ticket `estimate:` frontmatter
> Linear `S|M|L` > `none`; every other Linear value becomes `none`), and `area`
> (`go-control-plane` when a counted plan path matches `control-plane/**/*.go`, else `none`).
> Missing → `0,0,1,none,none`.

The derived tier is L first, then S, else M: L `tasks≥6` OR `loc>1000` OR `waves≥3`
→ 40 / 4500; S `tasks≤3` AND `loc≤300` AND `waves=1` → 10 / 1200; else M → 25 / 2700.
The ticket estimate is a floor, not a ceiling: select `max(derived tier, estimate tier)`
under S<M<L and use that selected tier's caps. `area=go-control-plane` then multiplies
only the selected tier's `wall_clock_cap_s` by measured F=9 (calibration N=37/41/78,
medians 5.9381/10.2252/8.5047, F=ceil(8.5047)=9): S 10800, M 24300, L 40500.
`iteration_cap` is unchanged. Base auto-tune remains capped at 40 stints / 4500 s;
the Go control-plane wall ceiling is 40500 s. Env MAY exceed either ceiling.

Precedence per cap: env (non-empty `AUTOPILOT_ITERATION_CAP` /
`AUTOPILOT_WALLCLOCK_CAP`) > auto-tune > static M. Mixed = one env + one auto.
MUST NOT write those env vars to apply auto-tune. No cap flags. `parse-flags.sh`
stays six-key.

Freeze at `plan-approve` **before** the BC4/5/6 walk. Copy onto later gates including
`ship-choice`, including the complete `signals` object. Resume uses M9a synthetic epoch
**plus** frozen caps from the plan-approve card. Pre-CDT-224 cards → static M unless env.
Mid-run env mutation MUST NOT retune. `reroute-epic` MUST NOT propagate freeze.
`resume-state.sh` MUST NOT seed caps.

Pre-freeze `scope-confirm`: env or static M (S not in force). Kickoff / epic Mode A:
argc=2 only, with no derive and no `AUTOPILOT_BUDGET_META`.

Helper (`budget-check.sh`; extend; no second file):

```
budget-check.sh <iteration> <run_start_epoch>
budget-check.sh <iteration> <run_start_epoch> <iteration_cap> <wall_clock_cap_s>
budget-check.sh derive <tasks> <projected_loc> <waves> <estimate> <area>
```

Argc=2 = current (env or static M). Argc=4 = verbatim freeze; MUST NOT re-read
`AUTOPILOT_*_CAP`. `derive` = raw CDT-733 table; MUST NOT read env or disk. Argc=3
still 64. Check JSON keeps 7 keys. Derive JSON signals are
`{tasks,projected_loc,waves,estimate,area}`.

Writer argc stays 13|14|15|16. Snapshot via process-local `AUTOPILOT_BUDGET_META`
(not `AUTOPILOT_*_CAP`). Unset → nested `tier`/`source`/`signals` null.

---

## Complexity-overflow → `/epic` reroute criteria (SPEC-033 M10–M11)

Complexity **overflow** (the underlying definition BC5 triggers on) is met when **any** of
the following holds at `scope-confirm` or `plan-approve`:

1. Projected total **counted** change (M15) exceeds the per-PR hard cap across the ticket
   (default **> 2000 LOC**; `--max-loc=<n>` uses **n**; `--max-loc=unbound` **disables this
   criterion**). Evaluated at `scope-confirm` only; BC4 owns the `plan-approve`
   counted-LOC overflow (BC4 comes first in M6 order, so M10.1 never reroutes there;
   SPEC-033 M10, WP 1-08 CDT-331); or
2. The work naturally decomposes into **3 or more independently shippable workstreams**
   (distinct PR-able units with no shared change surface); or
3. The plan's task graph would exceed **~8 tasks across multiple parallel waves** (mirrors
   `/epic`'s ">8 children → probably two epics" soft-warn); or
4. The work requires **more than one distinct spec / contract home** (a signal of multiple
   independent concerns); or
5. It touches **3 or more independent subsystems** with no common change surface; or
6. The estimated single-run wall-clock would exceed the **effective** `wall_clock_cap`
   even with full parallelism (M9b). Unfrozen `scope-confirm`: compare to **4500 s**
   unless `AUTOPILOT_WALLCLOCK_CAP` is set. `plan-approve` and later: compare to frozen
   `budget.wall_clock_cap_s`. MUST NOT suppress M10.1–5.

**Reroute is non-blocking and reversible (M11).** On overflow, autopilot MUST record a
`reroute-epic` decision card and hand the ticket to `/epic` decompose **autonomously** (no
human halt), because at scope/plan time no code has shipped — the reroute is fully
reversible. **BC5** *references* this overflow condition as its trigger; M10 *defines* what
overflow is. The `/epic` decompose it hands to then runs under **this same** autopilot
contract (its A.5 gate auto-answered per M4/M5).

---

## Counted LOC + `--max-loc` (SPEC-033 AC8 / M15 / M16)

Cite SPEC-033 AC8. Do **not** fork the lockfile list. A gate is never removed.

**M15 — Counted LOC.** BC4 per-PR, BC4 per-file, and M10.1 count only **non-excluded**
paths. Interactive SPEC-009 change-discipline uses this same definition (cite; do not
fork). Exclusion is the **union** of `.gitattributes linguist-generated`, the built-in
lockfile / `*.snap` / vendored-prefix list in SPEC-033 M15, and the SPEC-009 specs/tests
exemption (caller-applied; `loc-exclude.sh` does **not** classify test files).
Project-specific codegen (`*.pb.go`, `*_gen.*`) is **not** built-in — mark those paths
`linguist-generated` to exclude them.

Operational helper (subprocess CLI, never sourced): `skills/autopilot/loc-exclude.sh`.

```
loc-exclude.sh is-excluded <path>
loc-exclude.sh filter
```

Exit `0` = excluded (do not count). Exit `1` = count. Exit `64` = usage. MUST NOT exit
`2`. `filter` reads one repo-relative path per line on stdin and prints
`<path><TAB>0|1` for each (same codes). Arm 1 is one
`git -C <worktree-root> check-attr --stdin` for that batch, against the worktree
that contains the cwd. Missing/malformed `.gitattributes` → arm 1 empty; arms 2+3
still run; MUST NOT halt the orchestrate run. Callers apply M15, then apply M6.4 /
M10.1 to remaining LOC. BC4 stays **judgment-in-context**.

**M16 — `--max-loc=<n|unbound>`.** Flag-only per-run override (no env; N9). Parse via
`parse-flags.sh` (six-key JSON; junk → 64). Consumption: used only when autopilot is
active. Effects on **counted** LOC (cite SPEC-033 M16 table; do not fork):

| `max_loc` | BC4 per-PR | BC4 per-file (1000) | M10.1 |
|---|---|---|---|
| `null` (default) | halt if counted > 2000 | halt if any counted file > 1000 | reroute if counted > 2000 |
| number `n` | halt if counted > **n** | **unchanged** (still 1000) | reroute if counted > **n** |
| `"unbound"` | **does not fire** | **does not fire** | **does not fire** |

`n` MAY tighten (`< 2000`) or raise (`> 2000`). Soft ~1000 stays non-halting. `unbound`
disables BC4 (per-PR **and** per-file) **and** M10.1; it does **not** disable M10.2–6 /
BC6 / BC3 / BC7. Writer argc 13|14|15|16 (M16). Self-answer cards keep `decided_by: auto`.
MUST NOT resume-seed `max_loc` and MUST NOT auto-propagate it on `reroute-epic` (N11).

---

## Decision-card schema (SPEC-033 M13)

Every gate answer, halt, and reroute is recordable as a **decision card**: one append-only
JSONL object per event at:

```
$MROOT/.claude/autopilot/<TICKET-ID>.jsonl
```

Mirroring the SPEC-001 M7 invariant for its own NDJSON ledger, this file is **append-only,
local-only state**: NOT committed to git (`.claude/autopilot/` is git-ignored) and NEVER stored
in `memory.db`.

The schema is **frozen** here (this SKILL fixes the shape). The writer and reader are
`skills/autopilot/append-card.sh` and `skills/autopilot/read-cards.sh`:

```json
{
  "schema_version": 1,
  "type": "autopilot_decision",
  "ts": "2026-08-04T12:00:00Z",
  "run_id": "<autopilot run id>",
  "workflow": "orchestrate | kickoff | epic",
  "ticket_id": "CDT-111-C1",
  "gate": "scope-confirm | plan-approve | ship-choice",
  "decision": "proceed | approve | pr | merge | reroute-epic | halt",
  "decided_by": "auto | user | operator",
  "bump": "patch | minor | major | master | null",
  "confidence": 0,
  "blocking_condition": null,
  "council_tier": null,
  "grading_reason": null,
  "max_loc": null,
  "rationale": "<one-line why>",
  "budget": { "iteration": 0, "iteration_cap": 25, "wall_clock_s": 0, "wall_clock_cap_s": 2700, "tier": null, "source": null, "signals": null, "waited_s": null },
  "actor": "orchestrator",
  "advisor": null,
  "correction_seq": null
}
```

**Field contract:**

- `type` (const `"autopilot_decision"`) **+** `schema_version` are the **stable
  discriminator envelope** a future SPEC-031-family hook keys on. Both MUST be present on
  every card. This is the sole AC6 forward-compat obligation — no SPEC-031 file is touched.
- `gate` records the canonical gate name. Off-triad halt points (e.g. `/kickoff` Step 3/4b,
  `/orchestrate` Step 8/9 via M8, `/epic` A.5) have no gate of their own, so they record the
  **closest** canonical gate name per the M5 mapping table / M8 mapping — e.g. a `/kickoff`
  Step-3 BC1 halt records `gate:"scope-confirm"` (M5 maps kickoff's nearest checkpoint to
  scope-confirm). The enum stays the frozen 3-value set; no fourth value is invented.
- `decision` is the gate's **actual answer** and is deliberately a **distinct field** from
  any council `verdict`. Reusing council-judge's verdict taxonomy
  (`VERIFIED | PARTIALLY_VERIFIED | UNVERIFIED | CONTRADICTED | FABRICATED`) for a gate
  answer would be a type error: a gate answers `proceed` / `approve` / `bump=patch`,
  **not** "verified". The card MAY carry
  council-style fields (`confidence`, `rationale`) but MUST keep `decision` separate so the
  answer is never conflated with a verification verdict (N6).
- `decided_by` records **who answered this gate**: `auto` when autopilot self-answered per
  its checklist with no blocking condition firing; `user` applies
  only when the human typed the answer in the session
  (the human answered the question that triggered a
  BC1/BC3/BC4/BC6/BC7/BC8 halt, and this card captures their answer); or `operator`
  (**CDT-815**) when the decision arrived as a **chiefd correction from an operator** —
  someone other than the session's own user relayed it through the driver. The three values
  are exhaustive; the writer rejects every other one with exit 64 and appends nothing. Record
  an `operator` answer through `skills/autopilot/append-card.sh` with `actor` verbatim as
  given — a raw-JSON ledger append stays forbidden (one writer, M13). The value is additive:
  `schema_version` stays `1`, `user` stays valid, and no old ledger line is rewritten. It is
  orthogonal to `decision` (the answer itself) and to `actor` (which component *wrote* the
  card) — all three coexist. The M14 ship-gate stamp keys on `decided_by == "auto"` alone, so
  an `operator` card never satisfies the stamp. This matches the SPEC-001 M7 precedent, whose
  `directive-history.jsonl` already uses `decided_by ∈ user | auto` for exactly this
  user-vs-auto provenance.
- `bump` is non-null **only** on a `ship-choice` card. Allowed non-null values are the
  `/release` tokens (`patch` | `minor` | `major`) **or** the land-no-release sentinel
  `master` (M2 / CDT-195). `master` is **not** a release version and MUST NOT be passed to
  `/release`. It MUST NOT introduce a bump value outside that vocabulary.
- `confidence` (0–100) backs **BC7**; a card with `decision:"halt"` and
  `blocking_condition:7` MUST carry `confidence` below the threshold. Threshold default 80
  mirrors the council convention.
- `blocking_condition` is `null` for a clean answer, or the M6 ordinal (**1–8**) for a
  halt/reroute.
- `council_tier` (**CDT-126**) records which council pipeline the M14 ship-gate pass ran —
  `skip | light | full`, the vocabulary SPEC-013's **Council tiering** section owns (this
  SKILL MUST NOT define a second one, N4). `grading_reason` records *why* that tier was
  selected, in one line, under the same redaction obligation as `rationale`. Both are
  non-null **only** on the M14 council card (the second `ship-choice` card, M14(c)) and
  `null` on every other card, card #1 included. Both are **additive and nullable**, so
  `schema_version` stays `1` and pre-CDT-126 cards remain valid (absent key ≡ `null`).
  `skills/autopilot/ship-gate-council.md` §3a/§6 is the procedure that populates them.
- `max_loc` (**CDT-223**) records the `--max-loc` override for the run that wrote the card.
  Values: JSON `null` (omit / no override), JSON number `n` (positive integer), or JSON
  string `"unbound"`. **Additive and nullable**; `schema_version` stays `1`; absent key ≡
  `null`. `read-cards.sh` MUST backfill a missing `max_loc` as explicit `null` in frozen
  key order (immediately after `grading_reason`, before `rationale`). Legal on **every**
  gate (unlike `council_tier`). User provenance of the cap **is** the non-null `max_loc`
  field — `decided_by` stays `auto` on self-answer cards. When `max_loc` is non-null,
  `rationale` MUST mention the override. Every gate answer on a run with a non-null parse
  MUST record the parsed value; a run with omit MUST write `max_loc: null` on every card
  of that run.
- `rationale` is a one-line summary of at most 1000 characters and MUST NOT contain
  secrets, credentials, tokens, keys, or PII. Any evidence quoted from the repo, specs, or
  memory (e.g. the S2 resolution attempt) MUST be **redacted or summarized**, never copied
  verbatim into the card. `grading_reason` has the same 1000-character cap. Longer text is
  a writer error (exit 64), not a truncated card.
- `budget` snapshots the run-budget counters at decision time. Four numeric keys stay.
  **CDT-224 / M9b** adds nested additive-nullable `tier` (`S|M|L|null`), `source`
  (`auto|env|default|mixed|null`), and `signals` (`{tasks,projected_loc,waves,estimate,area}|null`).
  **CDT-721-C3 / M9a.1** adds nested additive-nullable `waited_s` (integer | `null`) —
  the cumulative spawn-slot-wait seconds this run has excluded from BC6 — inserted after
  `signals` in frozen order, populated from the process-local `AUTOPILOT_WAITED_S`
  snapshot (unset ⇒ `null`). `schema_version` stays 1; absent ≡ `null`.
  Top-level key count is 20 since CDT-854 (SPEC-044 adds the nullable
  `correction_seq` key; 19 since CDT-565, which added `advisor`; 18 before it).
  Gate enum stays the frozen 3-value set. `type` stays
  `autopilot_decision`. `schema_version` stays 1. `read-cards.sh` MUST backfill absent
  nested keys as `null`. Pre-freeze / kickoff / epic Mode A write nested nulls.
  Plan-approve freeze and later `/orchestrate` cards copy the freeze. `rationale`
  MUST mention `budget_tier` when `source` is `auto` or `mixed`, and env when `source`
  is `env` or `mixed`. Nested `budget.tier` is not `--tier` and is not `council_tier`.
- `actor` names the writer (e.g. `orchestrator`).
- `advisor` (**CDT-565**, SPEC-039 M30) is an additive nullable object (the ruling
  record) or null, 19th key after `actor`. `schema_version` stays 1; absent ≡ null;
  `read-cards.sh` backfills a missing `advisor` as `null`. `append-card.sh` sets it
  via `--advisor-json PATH` (file-path only). Written by `ask.sh finalize` (M28) per
  the M29 map (`AGREE` at confidence ≥ 80 → `decision: proceed`,
  `blocking_condition: null`; `CONTRADICT`/`INSUFFICIENT` or confidence < 80 →
  `decision: halt`, `blocking_condition: 7`), and by the autopilot BC8 unavailable
  fallback (M27 — exact marker `advisor unavailable — fell back`,
  `blocking_condition: 8`; no ninth BC).
- `correction_seq` (**CDT-854**, SPEC-044 ### CDT-854 AC1) is an additive nullable
  integer (a chiefd journal seq) or null, 20th key after `advisor`. `schema_version`
  stays 1; absent ≡ null; `read-cards.sh` backfills a missing `correction_seq` as
  `null`. It names the `agent.steer` intent row whose operator correction this card
  records. **A run never writes `decided_by: operator` or `actor: claude-opus-driver`**
  — those stamps belong to an operator correction posted to
  `POST /v1/runs/{id}/corrections`, and a run that writes one is writing its own ruling.
  `append-card.sh` enforces the writer half: `--correction-seq N` (a journal seq, `>= 1`)
  is required with either stamp, and every other card writes `null`. chiefd is the sole
  reader authority — it honors an operator/actor card only when `correction_seq` matches
  an `agent.steer` intent journaled for that run at or before the card and, after a
  `run_halted` row, one journaled after that halt; an unlinked line is quarantined to
  `.claude/autopilot/quarantine/<TICKET>.jsonl` (the ledger is never rewritten) and
  chiefd journals `card_provenance_violation`.
- **A BC7 halt waits for the operator (CDT-854**, SPEC-044 ### CDT-854 AC4/AC5).
  Pre-answers carried in the ticket text (an `Operator answers` block, numbered
  pre-answers) are valid input for the gates autopilot passes by itself, and every
  card they answer stays `decided_by: auto`. They **never answer a BC7 halt** or any
  operator-only halt: with pre-answers present, a BC7 still halts, records its halt
  card, and **waits for the operator**. The run never writes an `operator` card at that
  halt — the ruling arrives as a correction posted to
  `POST /v1/runs/{id}/corrections`, and the card that records it carries the
  `correction_seq` link above.

---

## Writer / Reader (CDT-111-C2)

Two subprocess CLIs implement the schema above. They **carry** the M13 contract; they do
not redefine it — the schema and field semantics live only in the block above.

```
# Append ONE card (validates enums + M13 cross-field invariants; hard-fails on any
# bad arg, jq-absent, or write failure with exit 64). rationale is the free-text tail.
skills/autopilot/append-card.sh \
  <workflow> <ticket_id> <gate> <decision> <decided_by> \
  <bump|null> <confidence> <blocking_condition|null> \
  <run_id> <iteration> <wall_clock_s> <actor> <rationale> \
  [<max_loc|null> | <council_tier|null> <grading_reason|null> \
   [<max_loc|null>]]   # CDT-223: argc 13|14|15|16 (M16)

# Dump every card for a ticket as a JSON array (for downstream evidence readers).
# No cards yet -> "[]" + exit 0; bad args / jq-absent -> exit 64.
skills/autopilot/read-cards.sh <ticket_id>
```

Contract notes (writer):
- `run_id` is **caller-supplied and required** — never writer-derived (S3 is the caller's job).
- `schema_version` (const `1`), `type` (const `autopilot_decision`), and `ts`
  (`date -u +%Y-%m-%dT%H:%M:%SZ`) are writer-derived and MUST NOT be passed in.
- `iteration_cap` / `wall_clock_cap_s` are resolved from `AUTOPILOT_BUDGET_META` when
  set (verbatim freeze / mixed snapshot; M9b). Else from `AUTOPILOT_ITERATION_CAP` /
  `AUTOPILOT_WALLCLOCK_CAP` (defaults 25 / 2700). Nested `tier`/`source`/`signals`
  are null when META is unset. MUST NOT write `AUTOPILOT_*_CAP` to apply auto-tune.
  Nested `waited_s` comes from the process-local `AUTOPILOT_WAITED_S` snapshot
  (CDT-721-C3) and is independent of META: unset/empty ⇒ `null`, set ⇒ pattern-checked
  non-negative integer. MUST NOT export it.
- Enforced M13 invariants: `decided_by` is one of `auto | user | operator` (CDT-815); `bump` non-null **only**
  when `gate=ship-choice`; `confidence` < 80 **required** when `blocking_condition=7`; `council_tier`/`grading_reason` non-null **only**
  when `gate=ship-choice` (CDT-126 — deliberately weaker than M13's prose rule, which scopes
  them to the M14 card alone; see `ship-gate-council.md` §6 for why the writer cannot tell
  the two ship-choice cards apart). `rationale` and `grading_reason` reject newlines/control
  chars, and each field over 1000 characters (semantic secret-scrubbing remains the
  caller's obligation, M13).
- Reader-side (CDT-126 / CDT-223 / CDT-224 / CDT-721-C3): `read-cards.sh` backfills absent
  `council_tier` / `grading_reason` and absent `max_loc` as explicit `null`s in frozen
  key order (M13 absent ≡ null; `max_loc` immediately after `grading_reason`). It also
  backfills absent nested `budget.tier` / `budget.source` / `budget.signals` /
  `budget.waited_s` as `null`.
  It re-checks the ship-choice invariant, exiting 64 on a ledger that violates it.
- Path `$MROOT/.claude/autopilot/<ticket_id>.jsonl`. The writer builds one JSON line and
  appends it with a single `printf`. There is no flock. PIPE_BUF atomicity applies to
  pipes, not to a regular-file append, so do not cite it as the guarantee here.

## Watchdog back-off state (CDT-617)

`skills/autopilot/backoff-state.sh` is a third subprocess CLI over the same ledger. It
answers one question for a watchdog (the `/orchestrate` CI-watch cron, SPEC-017): *is
this ticket sitting on an open hard blocker, and if so, when is the next fire due?* An
open blocker is the LAST card of `<ticket_id>.jsonl` carrying `decision:"halt"` with
`blocking_condition` in 1-4, 6-8. BC5 (`reroute-epic`) is a reroute, not a block, so it
never backs off (M6/M7).

```
backoff-state.sh check  <ticket_id>   # -> {"blocked","bc","attempts","delay_s","next_fire_ts"}, exit 0
backoff-state.sh record <ticket_id> <BC>   # ramp the delay for that blocking condition
backoff-state.sh reset  <ticket_id>   # green run: clear the back-off
```

State lives at `$MROOT/.claude/autopilot/<ticket_id>.backoff.json` (git-ignored local
state like the ledger; the file is a back-off timer, not a decision record — M13 owns
decisions). The delay starts at 1800 s and doubles per identical blocking condition,
bounded by `AUTOPILOT_BACKOFF_MAX_S` (default 86400) and by the halt card's
`budget.wall_clock_cap_s`. `AUTOPILOT_BACKOFF_BASE_S` and
`AUTOPILOT_BACKOFF_MAX_ATTEMPTS` (default 8, after which doubling stops) tune it. A `0`
base or max disables the wait entirely; a card cap above the env max never raises the
env max. `record` called after the halt resolved no-ops and clears the stale state — a
stale timer never seeds the next halt of the same blocking condition. Card
parsing is delegated to `read-cards.sh`; a missing, empty, unparseable ledger, and a
missing or corrupt state file, all read as "not blocked" with exit 0 — a watchdog that
cannot read the journal keeps its normal cadence and never invents a blocker. This
script introduces no ninth blocking condition, no card field, and no gate value.

Verify: bash skills/autopilot/test-backoff-state.sh
