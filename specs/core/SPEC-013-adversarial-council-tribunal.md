# SPEC-013: Adversarial Council Tribunal

**Status**: ACTIVE
**Category**: core
**Created**: 2026-04-09
**Covers**: `skills/council/SKILL.md` + `skills/council/` (engine skill, user entry, body files), `agents/council-judge.md`, `agents/council-scribe.md` (tool-less internal council role, CDT-380), `agents/finder.md` (Phase 2 investigator body, CDT-230), `skills/review-and-commit/SKILL.md` (diff-mode preset consumer). `/council --blind` is a flag of `skills/council/SKILL.md`. There is no `commands/council --blind.md`.

---

## Overview

`/council` is an on-demand adversarial tribunal that reality-checks Claude's claims with material evidence. It addresses a recurring failure mode where the model produces confident narrative without touching reality — fabricating config failures, green-lighting deploys without correlating logs/metrics with the actual change, or asserting facts about code it never read.

The council is structured as a court: a **Prosecutor** (jaded senior) demands receipts, **Investigators** (paranoid ICs, blind and read-only) collect evidence with real tool calls, a **Devil's Advocate** (yolo IC) argues the claim is true to prevent prosecutor monoculture, a dynamic **Domain Specialist** is pulled per topic (devops/ds/etc.), and a dedicated `council-judge` agent (with an empty tool allowlist, optionally calibrated by `tech-lead`'s project cortex) serves as **Judge** — forbidden from running tools, issuing verdicts only from collected evidence.

Core architecture is an engine skill (`skills/council/`) with thin command wrappers. `/council` is the generic entry. `/review-and-commit` is refactored to call the same engine with a diff-mode preset, eliminating drift between the two adversarial systems. `/council --blind` absorbs the former `/blind-review` multi-team peer-review engine (N unconstrained + M lens reviewers → semantic clustering → confidence-tiered findings) as a first-class scope path — Tier-1 consensus clusters emit directly as council findings with no recursive `/council` reverse-validation call. Integration updates have been applied to SPEC-002, SPEC-009, SPEC-010, and SPEC-012.

The originating brainstorm was a local plan. It is not a package file.

---

## MUST

### Command Shape & Scope
- MUST support `/council "<claim text>"` — audit a single pasted claim
- MUST support `/council --session` — audit a slice of the current session transcript
- MUST support `/council --session --last N` — audit last N turns only
- MUST support `/council --plan <path>` — audit a plan file for unverified assumptions
- MUST support `/council --diff` — audit staged diff (equivalent to `/review-and-commit` invocation path)
- MUST support `/council --from-retro <anchor-id>` — audit a fabrication anchor surfaced by `/retro`
- MUST support `/council --blind` — multi-team blind peer review over a codebase/path (absorbs former `/blind-review`; see Blind-review path)
- MUST treat scope flags as mutually exclusive: exactly one of `"<claim text>"`, `--session`, `--diff`, `--plan`, `--from-retro`, or `--blind` MUST be supplied
- MUST refuse to run with no scope argument and no prior context (must fail loudly, not guess)
- MUST accept optional `/council --workflow` (or `COUNCIL_WORKFLOW=1`) as an execution-path selector orthogonal to tribunal scope flags (`"<claim>"|--session|--diff|--plan|--from-retro`) — does not replace scope exclusivity rules; default remains engine.sh; MUST NOT apply `--workflow` to the `--blind` path (blind uses its own execution path)
- MUST accept optional `/council --concurrency N` (or `COUNCIL_CONCURRENCY`) as a per-run Spawn concurrency cap, orthogonal to scope flags and to `--workflow`. `N` is an integer ≥ 1; there is no upper ceiling. Resolution, fail-closed validation, enumerated waves, and the Task/Workflow contract: Spawn concurrency cap below. `/review-and-commit` and `/orchestrate` council gates MUST pass the flag through; `/orchestrate` MUST NOT apply it to the IC DAG
- MUST accept blind-path parity flags only with `--blind`: `--teams N` (unconstrained reviewer count; default 3), `--lenses L1,L2,...` (lens-differentiated reviewers; default `security,contributor,spec`), `--target <path>` (narrow file scope; default full project)
- MUST NOT accept, document, or implement a `--no-council` flag — the former blind-review reverse-validation self-call is removed (see Blind-review path)

### Spawn concurrency cap *(CDT-573)*

Opt-in per-run cap X on concurrent fleet subagent spawns. Glossary term:
**Spawn concurrency cap**. One number covers every enumerated wave of one run.
Overflow queues in later batches; nothing is dropped.

- MUST resolve X once per run: `--concurrency N` > `COUNCIL_CONCURRENCY` >
  Model map top-level `concurrency` (local > repo > global; SPEC-037). Absent
  everywhere → unbounded. Empty map value → unbounded. Empty-string env → unset
  (not invalid).
- MUST fail closed at preflight on a flag that is non-integer, < 1, or missing
  its argument: exit 64 + usage; zero side effects before any spawn. An invalid
  stored map value: `resolve-model.sh --concurrency` exits 64 + stderr; invokers
  treat 64 as preflight failure, never silent unbounded. No upper ceiling.
- MUST validate the env layer on every path that reaches it, including when
  `--concurrency N` wins *(CDT-574-C3, Option B)*. A set, non-empty
  `COUNCIL_CONCURRENCY` that is not an integer ≥ 1 exits 64 with a stderr
  warning that names the variable; the run is never silent. An empty-string env
  is unset. The Model map stays lazy: it is read only when the flag and the env
  are both unset, so a flag run reads no map layer. Precedence for valid values
  is unchanged: flag > env > map. Mirrors SPEC-039 M37 for `ADVISOR_MODEL`.
- Env name `COUNCIL_CONCURRENCY` is accepted debt (the cap also binds
  `/bug-hunt` and `/debug ticket`). Do not rename in this ticket.
- Unset (unbounded): one wave as today; spawn-fence prose byte-identical;
  no contract line. Report frontmatter is the carve-out: it gains
  `concurrency: unbounded` on both paths (CDV-203: templates own the key; no
  synthetic prepend).
- Set to X: every wave of ≥ 2 intended spawns runs `ceil(W/X)` batches of
  ≤ X; spawn a batch, await all returns, then the next batch; the final batch
  MAY be partial; a wave of ≤ X stays one batch.
- Enumerated waves: council Phase 2, Phase 2.5, Phase 3 specialist, Phase 4
  pair, Phase 5 judge parts; `--blind` path; `/review-and-commit`
  investigators; `/bug-hunt` S1/S2; `/debug ticket` refuters; `/orchestrate`
  council gates only (not the IC DAG). Under `waves[]` (CDT-594) each site
  carries one of two enforcement tiers: wave-plan-enforced (the Phase 2 and
  Phase 2.5 fences, and the two gated council sites) or prose-enforced (the six
  sites that block names).
- `/kickoff` Step 2 finder fan-out is OUT of this ticket (not in the ticket IN
  list; fast-follow if it bites).
- `skills/council/external-reviewer.sh` (`--external`) is OUT of the cap: it
  is a bash CLI subprocess, not a subagent spawn.
- MUST NOT drop a spawn to fit X. Completed spawn count MUST equal intended
  count. Queueing is not a spawn failure: batching MUST NOT set
  `verification_mode: self-verified` or emit
  `self-verified — refuters unavailable`.
- Batch-synchronous queueing preserves investigator blindness if and only if
  a batch never sees sibling-batch output. "Never sequential fan-out" is a
  blindness rule, not a speed rule.
- Task path: when X is set, append this contract line exactly once (grep-
  identical at every site):
  `Spawn contract: at most <N> spawns in flight — spawn a batch, await all returns, then the next batch. Never exceed.`
  Unset: no line; canonical spawn-fence unchanged.
- Workflow path: chunk `parallel()` into batches of ≤ X (same resolved N).
  Task/Workflow batch partitioning MUST match at unbounded and at cap=2
  (`skills/council/test-parity-fixtures.sh`; all three `workflow.js`
  `parallel()` sites).
- Report frontmatter MUST include `concurrency: <N>` or
  `concurrency: unbounded` in the canonical templates (council + `--blind` +
  `/review-and-commit`, all council-engine-backed). `/bug-hunt` stages 1–2
  report and `/debug ticket` report already carry YAML frontmatter and MUST
  carry the same key.
- N concurrent runs of the same Surface MAY total N×X in flight (per-run, not
  machine-wide). Non-normative docs note only.
- `--concurrency` mode on `resolve-model.sh` MUST stay isolated from the
  named-roster model/effort path: a fail-closed 64 MUST NEVER abort
  `resolve-model.sh <agent>`.

**waves[] — the mechanical wave plan** *(CDT-594)*. A cap that lives only in a
prompt sentence is not a cap: the M14 C1 run pre-fired all 28 Phase 2 spawns
against a cap of 4. `waves[]` moves the batch structure from prose into the plan,
where the engine owns it.

- MUST carry the partition as `plan.waves[]`: an array of wave objects
  `{ wave, batch, spawns[] }`. `wave` is one of `phase2`, `phase2.5`, `phase3`,
  `phase4`, `blind`. `batch` is a 1-based contiguous index inside its wave.
  `spawns` is the non-empty slot list of that batch.
- MUST keep every slot an index tuple, never a prompt:
  `{ slot, claim_index, claim_id, flavor, agent, model_pin_source }`. `slot` is
  the 0-based index inside its wave. `claim_index` and `claim_id` are `null` for
  a wave that is not claim-keyed (`phase4`, `blind`). `model_pin_source` is a
  SPEC-042 rule name (`map`, `tier-default`, `p2-literal`), never a resolved
  model string. A slot MUST NOT hold claim text, prompt text, or artifact bytes.
- MUST partition by contiguous slices of the wave's ordered slot list. Cap X
  gives `ceil(W/X)` batches; every batch holds exactly X slots except the last,
  which MAY be partial; `W ≤ X` gives one batch. Slot order is claim-major, then
  `plan.flavors` order. The slice rule equals `chunkedParallel` in
  `skills/lib/chunked-parallel.js`, so the Task and Workflow partitions agree.
- MUST stay deterministic: the same plan and the same claim list emit
  byte-identical `waves[]`. The emitters run no LLM, read no clock, and add no
  ordering the plan does not already carry.
- MUST emit at preflight every wave whose slot set is knowable without LLM
  output: `phase2` when the claim set is known (an M14 split `plan.claims[]`, a
  single pasted claim, or `--from-retro`), `phase4` (2 slots) when Phase 4 runs,
  and `phase3` (one specialist slot, `agent: null` — the classifier names the
  agent at runtime) when Phase 3 runs.
- MUST name the waves that need Phase 1 in `plan.waves_pending`: the array of
  wave names whose slot set is not yet knowable (`phase2` and `phase2.5` for the
  transcript-slice, plan, and diff scopes). A fence for a pending wave MUST call
  the emitter before it spawns. It MUST NOT invent a batching of its own.
- MUST expose one post-Phase-1 emitter:
  `engine.sh waves --plan-file <p> --claims-file <c>`. It reads the cap from
  `plan.concurrency` only, reads the claim records from the JSON-array file (a
  path argument, never inline text), emits the `phase2` and `phase2.5` waves,
  merges them into the plan file (tmp + rename), prints the wave objects on
  stdout, and drops each emitted name from `plan.waves_pending`.
- MUST derive the `phase2.5` wave from the same inputs: one cross-reviewer slot
  per investigator bundle in a claim group of ≥ 3 bundles; a group below 3
  contributes no slots.
- MUST expose the blind wave on the same emitter:
  `engine.sh waves --blind --teams N --lenses L1,L2,...`. The blind path never
  runs preflight, so this form resolves its own cap through
  `skills/model-map/resolve-concurrency.sh` — the one merge helper — and emits
  the `N + M` reviewer slots as one wave.
- MUST fail closed with exit 64 and zero writes on: a missing or unreadable plan
  file, a plan with no `concurrency`, a missing or unreadable claims file, a
  claims file that is not a JSON array, and an empty claims array.
- MUST enforce the plan mechanically at three sites: the Phase 2 investigator
  fence, the Phase 2.5 cross-reviewer fence, and the two gated council sites
  (SPEC-033 M14 ship gate, orchestrated task gate). Each iterates its wave in
  batch order: spawn exactly the slots of batch *k* in one message, await every
  return, then run batch *k*+1. Each MUST NOT count, slice, or enumerate the
  fleet itself, and MUST NOT re-resolve the cap.
- MUST name the six prose-enforced sites, which keep the CDT-573 contract line
  and read no `waves[]`: the Phase 3 classifier + specialist wave, the Phase 4
  pair, the Phase 5 judge-parts wave, the `--blind` teams + lenses wave,
  `/bug-hunt` S1/S2, and the `/debug ticket` refuter wave. Emission is wider than
  enforcement: an emitted wave is authoritative for a site only once that site
  reads it. Follow-up:
  `.claude/backlog/wave-plan-enforcement-for-the-six-prose-enforced-s.md`.
- MUST count Phase 2 at finalize. Compare, per claim group, the intended
  investigator slot count from `plan.waves[]` against the bundles that carry that
  claim. A shortfall with `verification_mode: full` exits 7 and names the claim
  ids on stderr. A shortfall the caller declares through
  `--verification-mode self-verified` (CDV-199) proceeds and writes an Audit
  Trail line starting `phase2-wave-shortfall:`. A plan with no `phase2` wave is
  not checked. No other wave is counted.
- MUST print the plan under `--why`: `why_detail.waves` holds
  `{ wave, batches, spawns }` per wave, and the `--why` summary prints the wave
  and batch counts.
- MUST NOT add a report frontmatter key. `concurrency:` (CDT-573) stays the only
  cap key in the templates.
- MUST degrade on a host with no batch-synchronous fan-out primitive: run the
  batches one after another in plan order. Sequential batches keep blindness — a
  batch never reads sibling-batch output — and never set
  `verification_mode: self-verified`. There is no host-ceiling API: a host that
  runs fewer than X in flight is compliant, and a plan's X is a ceiling, never a
  floor. `docs/host-tool-map.md` carries the per-host note.

### Engine Architecture
- MUST implement core logic as a skill at `skills/council/` (NOT duplicated inline elsewhere)
- MUST expose `skills/council/SKILL.md` as the user-invocable entry over the engine skill (CDT-708: the thin `commands/council.md` wrapper is retired — the SKILL.md is both entry and protocol)
- MUST refactor `skills/review-and-commit/SKILL.md` to call the same engine with a `preset: diff-mode` — MUST NOT maintain a parallel adversarial pipeline
- MUST define flavor presets as files in `skills/council/flavors/<name>.md` — each containing name, system-prompt delta, and tool allowlist
- For every council prompt template under `skills/council/prompts/`, that file's own `## Variables` table is the authoritative declaration of its `{{TEMPLATE_VARIABLE}}` contract; `skills/council/SKILL.md`'s substitution blocks and documented-variables table MUST name exactly the variables declared in each prompt's Variables table — no more (no dead substitutions), no fewer (no unsubstituted placeholders leaking into spawned subagents)
- **Section blocks (WP 1-15).** A prompt template MAY hold a section: a line `{{#NAME}}`, body lines, and a line `{{/NAME}}`, where `NAME` is a variable in that prompt's Variables table. When the value of `NAME` is empty, the renderer MUST remove both marker lines and every line between them. Otherwise it MUST remove only the two marker lines. The Task path and the Workflow path MUST apply the same rule. Only `skills/council/prompts/investigator.md` holds a section.
- MUST NOT register Prosecutor, Devil's Advocate, or Domain Specialist as persistent team agents (no entries in `agents/`, no cortex, no `init-team` bootstrap). Three agent files are carved out of this prohibition, on **separate and non-interchangeable** grounds:
  - **`council-judge` — structural tool-lessness.** The Judge's authority rests on an empty tool allowlist, and no per-invocation allowlist-override mechanism exists. Only a persistent agent file can enforce `tools: ""` structurally. This exception is about what the agent *cannot* do.
  - **`council-scribe` — tool-less internal roles (CDT-380).** Extractor, classifier, prosecutor, advocate, cross-reviewer, and quorum analyst share one memory-less agent with `tools: ""`. It does not read project memory and it does not write files. This is not a team-agent registration of those roles.
  - **`finder` — shared generic investigator body.** The Investigator role body is not council-specific: the same read-only fan-out behavior is spawned by `/council` Phase 2 and by `/bug-hunt` S1/S2. Phase 2.5 is `council-scribe`, not `finder`. `/debug ticket` refuters stay `qa` (SPEC-003). `finder` is not that role. `finder` is a single shared, memory-less, read-only agent file (SPEC-003 § Role split), not a council role registration. This exception is about *reuse across engines*, and it MUST NOT be read as licence to give the Judge or the scribe tools.
- The `finder` carve-out MUST NOT weaken the tribunal invariants that already bind investigators. `finder` MUST stay read-only (`tools: Read, Grep, Glob, Bash, SendMessage` — no `Write`, no `Edit`), MUST stay blind per Phase 2, and MUST NOT gain cortex, memory, `init-team` bootstrap, or a `/adjust-agent` directives surface. Council-specific protocol MUST stay in `skills/council/prompts/`, never in the agent body.

### Output Shapes
- MUST declare two first-class engine output shapes; every preset MUST declare which shape it emits:
  - `verdict[]` — schema: `{claim, verdict, confidence, evidence_blob}` where `verdict` is drawn from `VERIFIED | PARTIALLY_VERIFIED | UNVERIFIED | CONTRADICTED | FABRICATED`
  - `finding[]` — schema: `{file, line, severity, category, description, suggestion, confidence, tool_use_id}` where `severity` is drawn from `critical | warning | nitpick`
- MUST require every `finding` to carry a `tool_use_id` citing the Read/Grep that observed the cited `file:line` — evidence-or-silence applied to findings as to verdicts
- MUST treat confidence as a single 0–100 scale across both shapes; threshold semantics are declared per shape (diff-mode findings filter <80 at emission; verdicts carry confidence for downstream feedback-memory and TaskCompleted gates)
- MUST (CDT-602) self-heal known judge-output shape defects in finalize before render and route unhealable defects to the strike channel — `skills/council/verify-judge-shape.sh`; the SKILL stages stay the operational copy (`skills/council/phases-4-5.md` § Phase 5)
- MUST (CDT-605) audit WP 1-16 token coverage **before the first judge part spawns** — `engine.sh span-audit` over the run's claims and bundles (`skills/council/verify-span-coverage.sh`). For every claim with a `verify` command it checks the four facts the Phase-5 judge rule caps on (three from judge.md — the missing AC quote, the unmatched named token, the elision line — plus the CDT-589 C5 HEAD-admissibility rule, which lives in that lesson rather than in judge.md): the Step-1 quote bundle exists at the claim's source locator; every backtick span, `path:N`, `Case N` and `AC X` token of that quote has a line in an admissible bundle other than the quote bundle; a bundle naming a sha other than the audited HEAD is inadmissible for coverage; an elision line (`...`, `[...]`, `…`) is uncovered work. Exit 8 names the uncovered records (`claim_id`, `ac_id`, `token_class`, `token`) so the orchestrator routes those claims back to re-collection; exit 0 spawns the wave; exit 64 is argv/unusable input. Verify-null claims are out of scope. Fail-closed bias: a false negative costs one re-collection, a false pass costs a capped verdict nobody checks. The audit mirrors the caps above; it MUST NOT edit them, and the SKILL stages stay the operational copy (`skills/council/phases-4-5.md` § Phase 5)
- MUST (CDT-606) run finalize-input assembly through `skills/council/assemble-evidence.sh` (subprocess CLI, verbs `bank`, `ndjson-append`, `blob-copy`, `verdict-check`) — ad-hoc jq/awk assembly of finalize inputs is banned. The script owns the guarantees the hand-rolled path kept breaking: byte-exact `jq -j` blob copy (the `jq -r` trailing-newline class); temp+mv atomic writes — a validation failure never modifies the target; every appended pool line is a JSON object with the required string fields (the bare-strings append class); a write target that resolves to a file being read is refused, exit 64 (the redirect-onto-slurpfile-source class); a truncated investigator final message is accepted only via `--salvage` with documented closing-suffix attempts and a stderr notice. `verdict-check` asserts, before `engine.sh finalize`, that every verdict `evidence_blob` is a byte-exact substring of a bundle `raw_blob` in its own claim pool; exit 1 prints per-claim FAIL records (claim, verdict index, blob index), exit 0 clean; exit 64 argv/unusable input. bash/awk/jq/sed only; the SKILL stages stay the operational copy (`skills/council/phases-4-5.md` § Phase 5)

### Council tiering *(CDT-126)*

Tiering selects **which pipeline runs** for a council invocation — never **whether** a gate
fires. `requires_council` semantics (Integration Hooks / Task-ID Plumbing) are unchanged, and
tier selection MUST run immediately before the gated call, never at TaskCreate time. It applies
to the two *gated* call sites — the orchestrated task gate (`requires_council: true`, claim
scope) and SPEC-033 M14's autopilot ship gate. Of those two, only the ship gate grades
automatically; the task gate takes its tier from the explicit `--council-tier` override and
otherwise runs `full` (see Grading). Manual `/council` invocations at any scope are unaffected
and run `full` unless given that same override.

#### Tier vocabulary

- MUST define exactly three tiers: `council_tier ∈ skip | light | full`
- MUST NOT auto-select `skip` — grading MUST NOT be capable of returning it. `skip` is reachable
  only through an explicit per-run DRI flag
- **The `--council-tier` flag does NOT carry the same legal vocabulary on every surface.**
  `council_tier` has exactly three *logical* values, but `skip` is a **resolution the caller
  performs**, never an instruction the council engine executes — so it is not legal everywhere
  the flag is accepted. The three surfaces MUST be:

  | Surface | Legal values | `skip` behavior |
  |---|---|---|
  | `/orchestrate --council-tier=` | `skip \| light \| full` | short-circuits: **no `/council` invocation, no engine run, no report** |
  | `/council --council-tier=` | `light \| full` **only** | MUST hard-fail loudly at argument parse — `skip` is never legal here |
  | `engine.sh --tier` | `light \| full` (absent → `full`) | MUST refuse and exit non-zero — a `skip` run must never reach preflight |

  A caller wanting `skip` MUST short-circuit **before ever invoking `/council`**, and its own
  orchestrating procedure MUST record the audit trail directly (see Recording the tier). The
  `/council` hard-fail is the earlier, louder rejection point; the engine's refusal is the
  independent backstop if that is ever bypassed. Neither MUST silently coerce `skip` to another
  tier — a coerced `skip` would run a council the DRI explicitly declined
- MUST define `full` as today's pipeline with **no behavioral change**: same phases, same flavor
  sets, same prompts, same investigator and Judge behavior, same stdout summary. A `full` run
  after this section spawns exactly the roles, in exactly the order, that it spawned before it.
  The guarantee is over **behavior**, not over serialized artifacts: report frontmatter and the
  `index.json` row **do** gain the two additive `council_tier` / `grading_reason` keys on
  *every* run including `full`, per Recording the tier below. An ungraded `full` run records
  `council_tier: full` with a `grading_reason` naming it as the default rather than a graded
  result, so a defaulted `full` stays distinguishable from a graded one — the same
  distinguishability the Fail-closed contract requires
- MUST define `light` as **exactly 2 investigators with distinct flavor presets (Phase 2) plus
  the Phase 5 Judge**; Phase 3 (Dynamic Domain Specialist) and Phase 4 (Prosecution & Defense)
  MUST be skipped, and the report MUST record the skip and its reason (`council_tier: light`)
  as a visible audit trail, in the same manner as Phase 2.5's documented bypass note
- MUST select light flavor subsets per preset:

  | Preset | `full` flavors | `light` flavors |
  |---|---|---|
  | `generic` | `paranoid-ic`, `skeptic-ic` | `paranoid-ic`, `skeptic-ic` (unchanged — already exactly 2; `jaded-senior` is prosecutor-only) |
  | `diff-mode` | `logic`, `security`, `compliance`, `quality`, `simplification` | `logic`, `security` |

  Light `diff-mode` keeps the two correctness/safety axes and drops the three polish axes. It is
  reachable only via an explicit `--council-tier=light` on a `--diff` invocation, since no call
  site grades `--diff` automatically (see Grading).

> **Naming note.** Command Shape & Scope MUST NOT "accept, document, or implement a
> `--no-council` flag". `--council-tier=skip` is a single uniform tier vocabulary and does not
> resurrect that forbidden token.

> **`diff-mode` flavor clarification (not a new violation).** Phase 2's "paranoid-ic + at least
> one other" parenthetical is generic-preset-specific; `diff-mode` already carries none of the
> `paranoid-ic` flavor today. The operative requirement — ≥ 2 investigators with distinct
> flavors — is what light `diff-mode` satisfies.

#### `light` rescopes no Phase-2 or Phase-2.5 MUST

`light`'s investigator count of **2** is forced by two existing requirements rather than chosen
freely, and it threads both without amendment:

- Phase 2's "MUST spawn at least 2 investigators per claim with distinct flavor presets
  (paranoid-ic + at least one other) to defeat monoculture" is satisfied **verbatim** at 2. No
  Phase-2 MUST is rescoped and the monoculture defense is not weakened.
- Phase 2.5's per-claim skip rule ("fewer than 3 investigator bundles" in one claim's group, WP 1-15) is **not**
  tripped at 2, so blind cross-review self-skips with no new logic and no new bypass reason.

At 1 investigator a live MUST would have to be rescoped; at 3 Phase 2.5 would fire and spawn a
cross-review round that erases the saving.

**Skipping Phase 4 does require scoping, and that scoping is done in place.** `light` is the
first `verdict[]`-shape run with no Phase 4 — diff-mode's Phase-4 skip existed only in
`engine.sh` preflight and `skills/review-and-commit/SKILL.md`, never in this contract — so three
requirements are scoped at their own homes rather than restated here:

- Phase 4's "MUST spawn exactly one Prosecutor and one Devil's Advocate" now reads *per council
  run **in which Phase 4 runs***, with the run/skip condition stated in the Phase 4 preamble
- Phase 5's "MUST pass the Judge: original claims, evidence bundles, Prosecutor brief, Devil's
  Advocate brief" now makes the two **brief inputs Phase-4-conditional**: at `light` the Judge
  receives claims + evidence bundles only, and the engine MUST NOT synthesize or stub an absent
  brief
- Phase 2.5's bypass destination now reads *the next phase that runs* — Phase 5 when Phase 4 is
  itself skipped — instead of an unconditional "proceed directly to Phase 4"
- Phase 6's report-contents requirement makes the two briefs Phase-4-conditional on the same
  terms, recording the skip and its reason in their place rather than an empty brief section

No other MUST anywhere in this spec changes, and the Phase-4 skip introduces no new violation.

#### `council_tier` is orthogonal to `verification_mode`

- MUST keep `verification_mode` a strict two-value enum (`full | self-verified`) meaning exactly
  what Spawn-failure degradation (CDV-199) defines today
- MUST NOT fold `council_tier` into `verification_mode`, widen that enum with a tier value, or
  derive either field from the other — they answer different questions:

  | Field | Question | Values |
  |---|---|---|
  | `council_tier` | Which roles did the run *intend* to run? | `skip \| light \| full` |
  | `verification_mode` | Did the intended roles *actually* run? | `full \| self-verified` |

  The fields are genuinely orthogonal: a **light run whose Judge spawn fails** is *both* `light`
  **and** `self-verified`. A single widened enum cannot express that state, so widening would be
  a type error — the same conflation SPEC-033 M13 already refuses when it keeps the gate
  `decision` separate from the council `verdict`.

- Consequently a *healthy* `light` run MUST NOT set `verification_mode: self-verified` and MUST
  NOT emit the marker `self-verified — refuters unavailable`; a *degraded* `light` run still MUST
  set both, exactly as a degraded `full` run does. Downstream consumers keying on
  `verification_mode` (SPEC-033 M14(d), both report templates, `workflow.js`) need no change

#### Grading

Grading bands a diff the call site already resolves. It introduces **no new diff-resolution
concept**: the grader is fed the `--numstat` of a diff whose resolution mechanism is already
specified elsewhere.

**Exactly one call site grades automatically.** Tier selection reaches every other site through
the explicit `--council-tier` override, which short-circuits grading entirely. Note the two
override values behave differently: `light`/`full` pass straight through to the engine as the
run's tier, whereas `skip` never reaches `/council` or the engine at all (Tier vocabulary) — it
is resolved by the caller, which records the index row itself with no council run:

| Call site | Tier source | Diff the grader bands |
|---|---|---|
| Autopilot ship gate (SPEC-033 M14(e)) | **automatic grading** | `git diff --numstat $(git merge-base <default> HEAD)..HEAD`, with `<default>` from SPEC-033 N3a's `git symbolic-ref refs/remotes/origin/HEAD` resolution, reused at the same step |
| Orchestrated task gate (`requires_council: true`) | `--council-tier` override only; **`full`** when absent | n/a — this gate runs **claim scope**, not `--diff` |
| Manual `/council` (any scope, including `--diff`) | `--council-tier` override only; **`full`** when absent | n/a — no grading |

Two consequences worth stating so they are not mistaken for oversights:

- The **task gate runs claim scope by product policy, never `--diff`.** Orchestrated
  `requires_council: true` gates audit model-authored claims (`verdict[]`-shape, real Judge
  confidence). `--diff` resolves `preset: diff-mode` (`finding[]`-shape, writes
  `max_finding_confidence` with `max_verdict_confidence: null`). The SPEC-002 TaskCompleted
  hook is dual-shape and **would** accept a qualifying finding-confidence row, but product
  policy forbids `--diff` at the task gate because that gate is a claim audit, not code
  review. Tiering applies on the claim path unchanged, sourced from the override rather than
  grading.
- **Manual `/council --diff` runs `full` unconditionally.** This is the "manual invocations are
  unaffected and run `full`" rule at the top of this section, not a special case: automatic
  grading is scoped to the one gate above. A manual `/council --diff --task-id X` that writes a
  qualifying `max_finding_confidence` **can** satisfy the dual-shape hook (CDT-122); orchestrate
  still instructs claim scope.

Grader inputs are `files` (changed-file count) and `loc` (added + deleted). Bands — **normative
here; SPEC-033 M14(e) cites this table rather than restating it**:

- **clear-low → `light`** — `files ≤ 5` **AND** `loc ≤ 100` **AND** no critical-area signal
- **clear-high → `full`** — `files > 20` **OR** `loc > 600` **OR** any critical-area signal
- **ambiguous middle** — MUST resolve via exactly one haiku-tier triage call returning
  `{tier, reason, risk_signals[]}` with `tier ∈ {light, full}`

The bands are deliberately conservative (narrow `light` band); expect one tuning pass once
`council_tier` telemetry accumulates.

**Critical-area signals** MUST be computed structurally — MUST NOT be a hardcoded literal path
list:

1. **Spec / contract file** — path contains a `specs/` segment, **or** basename matches
   `SPEC-*.md`, **or** the file carries YAML frontmatter with a `status:` key
2. **Executable** — the post-image begins with `#!`, or `git diff --raw` reports mode `100755`
3. **High fan-in** — the changed file's basename is referenced by ≥ 5 other tracked files
   (`git grep -l -F <basename> | wc -l`) — computed per run, never hardcoded
4. **Deletion-heavy executable** — more than 30 deleted lines in a file that matches signal 2 before the content-only relaxation below
5. **Test removal** — net-negative LOC in a file matching `*test*`, `*_test.*`, or `test_*`

Signal 2 from an unchanged mode `100755` does not fire for a content-only edit when the status is not a rename or copy and added+deleted lines are below the clear-low LOC band (CDT-132). Signal 4 still evaluates the executable status from before that relaxation, so a content-only deletion of more than 30 lines stays clear-high. A mode flip, a rename or copy, and a shebang-only signal 2 are not relaxed.

Signal 3 is the only costly probe, so its scope is capped per band. It MUST run in **both** the
clear-low and the ambiguous-middle band:

- **clear-low candidates** — MUST run, capped at **5 files**. The clear-low band is `files ≤ 5`
  by definition, so this costs at most 5 `git grep`s — cheaper than the middle band's cap, which
  this section already accepts as reasonable cost
- **ambiguous-middle candidates** — MUST run, capped at **20 files**
- Exceeding either cap MUST be treated as a critical-area hit (fail-closed)

Running signal 3 at clear-low is **required for the band definitions to mean what they say**:
clear-low is defined as "no critical-area signal", which cannot hold if a critical-area signal
was never evaluated. Skipping the probe there would let a 3-LOC change to a high-fan-in file
grade `light` unprobed — leaving the grader blind to precisely the semantic risk the `files`/`loc`
thresholds cannot see, which is the "rules-only, blind to semantics" outcome this design rejects.

#### Fail-closed contract

- MUST resolve to `full` on **any** grading failure: missing `jq`, git failure, empty or
  unresolvable diff, unresolvable `origin/HEAD`, grader non-zero exit — and, for the triage
  call, invalid JSON, a missing `tier` key, `tier ∉ {light, full}`, timeout, or non-zero exit
- MUST record the failure in the run's `grading_reason` so a fail-closed `full` stays
  distinguishable from a graded `full`

> This deliberately **inverts** SPEC-026 M9's fail-open precedent, and the inversion is
> intentional rather than an inconsistency. M9 fails open because a metrics failure must never
> block real work. Here, failing open would silently *weaken a verification gate* — the opposite
> risk direction, hence the opposite default.

#### Recording the tier

- MUST record `council_tier` and `grading_reason` in the report frontmatter alongside the
  existing `scope` / `preset` / `output_shape` / `created_at` / `verification_mode` keys (Task
  Binding & Verdict Index) — declared in the report templates' own frontmatter block and
  substituted by finalize, never prepended as a second block. This applies to `light` and `full`
  runs; a `skip` produces **no report at all**, so there is no frontmatter to carry
- MUST record `council_tier` and `grading_reason` on the `.claude/council/index.json` row,
  extending the row shape to `{ "report_path", "max_verdict_confidence",
  "max_finding_confidence", "created_at", "council_tier", "grading_reason" }`. `index.json` is
  SPEC-013's file (SPEC-026 M10 forbids other writers), so this row is SPEC-013's to extend —
  one owner, one spec
- The index row is therefore the **only** surface carrying all three tier values. `light`/`full`
  rows are written by `engine.sh` finalize after a real run; a `skip` row is written by the
  short-circuiting caller itself through that **same** one owning writer, with an empty
  `report_path` and null confidences, and a `grading_reason` naming the DRI decision. The
  index-row `council_tier` vocabulary is thus `skip | light | full`, wider than either the
  `/council` or `engine.sh` flag surface — deliberately, because the row must be able to record
  a decision that no council run produced
- MUST NOT extend the `task-store.sh` task record with the tier: that schema is read by the
  SPEC-002 TaskCompleted hook, so extending it would drag SPEC-002 into scope for a field the
  index row already carries at the correct moment — immediately before the gated call
- The autopilot ship gate additionally records the tier on its decision card (SPEC-033 M13 /
  M14(e)); that surface is SPEC-033's, not this spec's

#### Execution-path scope

- The Council-on-Workflow execution path (CDV-196) is **`full`-only**. When `--workflow` /
  `COUNCIL_WORKFLOW=1` is set **and** the resolved tier is `light`, the run MUST fall back to
  `engine.sh` through the **existing** transparent-fallback seam rather than silently upgrading
  the run to `full` or forking tiering behavior into `workflow.js`. This preserves strict output
  parity — a consumer must never be able to tell which path produced a run — without a second
  tiering implementation
- The tier-driven fallback MUST emit its own one-line stderr notice,
  `council: council_tier=light unsupported on the Workflow path; falling back to engine.sh`, and
  MUST NOT reuse CDV-196's availability notice (`council: Workflow unavailable; falling back to
  engine.sh`), which would be **false** here: the Workflow tool *is* available; only the tier is
  unsupported. A distinct string is required rather than forbidden — CDV-196's "never invent a
  parallel string" rule scopes the CDV-199 self-verified degradation marker, not this seam

#### Cross-reference — CDT-122 (resolved)

**CDT-122 is resolved.** The SPEC-002 TaskCompleted hook accepts either confidence shape
(non-null `max_verdict_confidence` **or** null verdict conf + non-null `max_finding_confidence`;
full algorithm deferred to SPEC-002). `finding[]`-shape / diff-mode runs still write
`max_verdict_confidence: null` and a real `max_finding_confidence` — those rows are no longer
structurally ignored. Tiering **neither invents nor reverts** that dual-shape contract:
`light` and `full` diff-mode runs write the same confidence columns as before; only the hook
acceptance rule changed (CDT-122), not tier selection. Product task-gate policy still prefers
claim scope (see Council tiering consequences above).

### Phase 1 — Claim Extraction
- MUST run a claim-extraction pass before investigation when scope is `--session`, `--plan`, or transcript-derived
- MUST enrich diff-mode raw input with the applicable-specs grep output (from diff-mode intake) before claim extraction runs; diff-mode claim extraction extracts candidate findings from the diff, not claims-as-assertions
- MUST produce a structured list of load-bearing assertions with: claim text, source locator (turn ID / file:line), claim type (factual / causal / recommendation)
- MUST skip the extraction pass when scope is a single pasted claim or `--from-retro <anchor-id>` (claim already isolated). An M14 ship-gate claim also skips extraction; preflight splits it into per-AC claims deterministically (M14 per-AC split, below)
- MUST enforce a per-run claim budget (default: 10 claims) to prevent runaway cost. An M14 per-AC split run (below) uses the SPEC-033 M14(j) budget instead
- MUST rank claims by load-bearing weight when the budget is exceeded (highest-stakes first). An M14 per-AC split run MUST NOT rank or drop claims: it fails closed (SPEC-033 M14(g))
- **M14 per-AC split (WP 1-14; SPEC-033 M14(g)).** When the scope is `claim` and the claim meets the SPEC-033 M14(g) trigger, preflight MUST split it into `plan.claims[]` with no LLM step. SPEC-033 M14(g) owns the AC source format, the trigger and the fail-closed cases; this bullet owns the engine side only:
  - The parser is `skills/council/m14-ac-split.sh`. It reads the AC source at `HEAD` and writes nothing.
  - Phase 1 stays skipped (`phases.1_claim_extraction.skip == true`).
  - Each technical AC gives one claim record, in document order, with index `i` from 0: `{ "claim_id": "c<i>", "ac_id": "<id>", "claim": "<text>", "source_locator": "<path>:<line>", "claim_type": "factual", "verify": "<command>" | null, "tool_budget": 8 | 5 }`. `<line>` is the line of the AC bullet.
  - `verify` is the command from the AC's `Verify:` line (SPEC-033 M14(g)), or `null`. `tool_budget` is `8` when `verify` is not `null`, else `5`. The Task path and the Workflow path MUST carry both fields with the claim (WP 1-15).
  - The claim text MUST be exactly: `[AC-<id>] For <ticket_id>, the diff from the merge-base of the origin default branch and HEAD to HEAD satisfies acceptance criterion <id> as written at <path>:<line>. Read the criterion at that locator and judge this criterion only.` It MUST NOT hold AC text.
  - The plan MUST also carry `ac_source` (the path), `process_acs` (the `[process]` AC ids, in document order) and `claim_budget` (the SPEC-033 M14(j) value).
  - For every SPEC-033 M14(g) fail-closed case, preflight MUST exit `8`, MUST print no plan on stdout, and MUST print one stderr line that names the cause.
  - The Task path (`skills/council/SKILL.md`) and the Workflow path (`skills/council/workflow.js`) MUST use `plan.claims[]` verbatim when it is present: the same order, text and locators, with claim id `c<i>` equal to the array index. They MUST NOT truncate, reorder, merge, reword or re-extract the claims. When `plan.claims[]` is absent, both paths keep the one-element claim list.
  - For a claim that does not meet the trigger, the plan JSON MUST NOT change: no new key, the same `claim_budget` (10), and the same investigator prompt with its 5-call budget. The investigator prompt MUST render byte-identical to its form before WP 1-15: `{{TOOL_BUDGET}}` is `5` and the verify section is removed.
- **Forward claim (CDT-589-C4; plan-scope only).** Glossary term: **Forward claim**. When scope is `--plan`, Phase 1 uses `plan-extractor.md`. A claim that asserts work the plan's own task graph schedules MUST be emitted with the literal prefix `[forward] ` on the claim text (left bracket, `forward`, right bracket, space). No schema field: the record stays `{claim, source_locator, claim_type}` (plus `load_weight` as today). Claims about existing state, including present-tense negatives, and claims about files the task graph does not schedule, MUST stay untagged. A plan with no parsable task graph MUST emit no tagged claims. Tagging is extractor judgment; the engine keys only on the prefix. A missed tag is old behavior (fail-closed). MUST NOT add a bash classifier that infers the tag from claim wording. The extractor HARD RULE (every word of the claim is a substring of `INPUT_TEXT`) MUST exempt only that leading prefix — the same class of engine-recognized prefix as M14 `[AC-<id>]`, applied here by the extractor rather than by a split script.

### Phase 2 — Parallel Investigation
- MUST spawn investigators in parallel, one task per claim (up to the claim budget). When a Spawn concurrency cap X is set, this wave uses batch-synchronous batches of ≤ X (Spawn concurrency cap); unset stays one wave
- **Wave-plan enforcement (CDT-594).** With a cap set, this fence is wave-plan-enforced: it takes its batches from `plan.waves[]` entries with `wave == "phase2"`, and calls `engine.sh waves` first when `plan.waves_pending` names `phase2`. It runs the batches in `batch` order — spawn exactly the slots of batch k in one message, await every return, then batch k+1. The fence MUST NOT count, slice, or enumerate the fleet, and MUST NOT re-resolve the cap. Blindness holds: a batch never reads sibling-batch output. The CDT-573 contract line is the degrade path for a host with no batch-synchronous fan-out primitive (Spawn concurrency cap → waves[])
- MUST pass each investigator the raw artifacts (files, logs, diffs, plan text) required for the claim — MUST NOT pass the model's prior narrative or prior verdicts
- MUST forbid investigators from any write operation (read-only tool allowlist: Read, Grep, Glob, Bash for read commands, MCP query tools)
- MUST require each investigator to return an **evidence bundle** containing: tool_use_id, raw tool output blob, file:line citation, reproducible command
- MUST reject evidence bundles that lack a tool_use_id — the engine MUST treat such bundles as "no evidence collected"
- MUST spawn at least 2 investigators per claim with distinct flavor presets (paranoid-ic + at least one other) to defeat monoculture
- **Tool budget and verify run (WP 1-15).** Each investigator gets `claim.tool_budget` tool calls, or 5 when the claim has no `tool_budget`. When `claim.verify` is not `null`, the rendered prompt holds the verify section of `skills/council/prompts/investigator.md`, and the investigator MUST run the command first, as that section states. That run is the only exception to the read-only rule above: it MAY write only under its own `TMPDIR`, under `plan.cache_dir`. The investigator prompt owns the run rules and the bundle shape; this spec does not restate them.
- **Checkboxes are not evidence (WP 1-15).** A spec checkbox line (`- [ ]`, `- [x]`) is checklist syntax, not evidence for or against a claim (SPEC-033 M14(g)). The Phase 4 brief and judge prompts MUST state this rule on every run, and the judge MUST strike a line that rests on checkbox state. The investigator prompt MUST state it in its verify section, so it renders only for a claim with a `verify` command; the non-M14 investigator render stays byte-identical (Phase 1).
- **Finder recipe (WP 1-16).** When `claim.verify` is not `null`, the verify section of the investigator prompt MUST hold the SPEC-033 M14(g) finder recipe (an AC quote anchored on the source locator, the verify run and one AC-label filter, and one bounded grep per named token class, scoped to the Verify test file by default and to a path already read for the claim as a fallback) and the no-elision rule: a `raw_blob` is the complete output of its own `reproducible_command`, with no inserted `...`, `[...]` or `…` line and no text added after the output, except for the verify bundle, whose `raw_blob` is the complete stdout of its own step 2 call. The investigator takes the tokens from its own quote. The claim record and `tool_budget` do not change. A claim with no `verify` command keeps its render (Phase 1).
- **Forward claim addendum (CDT-589-C4).** The investigator prohibition is a named seam, not an `investigator.md` edit and not a new flavor or preset. When scope is `plan` and the claim text starts with `[forward] `, the engine MUST append the body of `skills/council/forward-claim-addendum.txt` to that claim's `{{RAW_ARTIFACTS}}` value (inside the existing artifacts envelope). The addendum states: for a `[forward]` claim, absence of the described code in current bytes is not evidence; do not treat it as contradiction; ground bundles in plan / spec / task-graph / AC-coverage citations. Untagged claims and every non-plan scope MUST render `{{RAW_ARTIFACTS}}` byte-identical to today. `skills/council/prompts/investigator.md` MUST NOT contain the addendum. The Task path (`commands/council.md`) and the Workflow path (`workflow.js`) MUST apply the same predicate. Flavor files stay byte-unchanged (the skeptic-ic absence line still holds for untagged claims).

### Spawn-failure degradation *(CDV-199)*

When a required Task spawn for an investigator, cross-reviewer, prosecutor,
advocate, specialist, or judge fails or returns unusable output (rate-limit,
refusal, empty/malformed return — any unusable spawn, not rate-limit-only):

- MUST have the **orchestrator** (the session driving `/council` or
  `/review-and-commit`) perform that role's work with real tools — MUST NOT
  treat the implementer's self-assertion as verification
- MUST set report frontmatter `verification_mode: self-verified` and include
  the exact marker string `self-verified — refuters unavailable` in the
  report body (via finalize `--verification-mode self-verified`)
- MUST continue finalize when self-verify yields ≥1 usable evidence bundle
  (or equivalent role output for non-investigator phases)
- MUST keep exit 5 when evidence is empty **and** self-verify was not
  attempted or still produced zero bundles
- MUST NOT invent local-agent routing for investigators (deferred; out of
  scope for this degradation path)
- Queueing under a Spawn concurrency cap is not a spawn failure. Batching
  MUST NOT set `verification_mode: self-verified` or emit
  `self-verified — refuters unavailable`
- Self-verified runs still satisfy `requires_council` when a task-bound
  index row is written — the marker is for audit visibility, not a gate block

Default (all spawns succeed): `verification_mode: full` and no banner.

### Phase 3 — Dynamic Domain Specialist *(CDV-209)*

Active. Topic classification via `skills/council/prompts/topic-classifier.md`;
dispatch in `skills/council/SKILL.md`; plan fields from `engine.sh` preflight
(`phases.3_domain_specialist.deferred: false`). Runs after Phase 2 and
**before** Phase 2.5. Diff-mode (`finding[]`) MUST skip Phase 3 (flavor
investigators already cover specialist axes).

- MUST inspect each claim's topic and pull a domain specialist when a match exists:
  - Deploy / infra / CI / Docker / K8s claims → `devops` agent
  - Metrics / statistics / ML / data-pipeline claims → `ds` agent
  - Test / coverage / regression claims → `qa` agent
  - Product / requirements / scope claims → `pm` agent
- MUST NOT pull a specialist when no confident topic match is found
  (confidence threshold ≥ 0.75; weak signal → skip)
- MUST cap at most one specialist spawn per council run. That spawn is one enumerated wave of the Spawn concurrency cap (a wave of 1 is always one batch)
- MUST treat the specialist as an additional investigator (blind to prior narrative, read-only, returns an evidence bundle)
- MUST NOT pull a specialist in diff-mode (`finding[]` / `--diff`)

### Phase 2.5 — Blind Cross-Review *(COUNCIL-002)*
- MUST anonymize evidence bundles before cross-review: strip investigator identity, assign random labels (A, B, C…), and shuffle label order independently per reviewer to defeat position bias
- MUST exclude each investigator from ranking their own bundle (self-exclusion)
- MUST forbid cross-reviewers from running any tools — evaluation is over submitted bundles only, not raw artifacts
- MUST aggregate per-reviewer rankings via Borda count into a consensus quality score per bundle
- MUST pass evidence bundles to Phase 4 (Prosecution & Defense) and Phase 5 (Judgment) ordered by Borda consensus rank, not submission order
- MUST flag bundles in the bottom Borda quartile as `WEAK_EVIDENCE` in the report
- MUST run Phase 2.5 per claim (WP 1-15). Bundles group by the `claim_id` they carry; bundles with no `claim_id` form one group. Each reviewer ranks only the bundles of one group and gets that claim's own text as `{{CLAIM_TEXT}}`. MUST skip Phase 2.5 for a group when fewer than 3 investigator bundles participate in it (minimum for meaningful cross-ranking), and note the bypass reason for that claim in the report. When no group runs Phase 2.5, proceed directly to the next phase that runs — Phase 4 normally, or **Phase 5 when Phase 4 is itself skipped** (`finding[]`-shape presets, or `council_tier: light`). Cross-reviewer spawns are one enumerated wave of the Spawn concurrency cap. A `[forward] ` prefix on claim text MUST survive into `{{CLAIM_TEXT}}` unchanged (CDT-589-C4); grouping stays by `claim_id`
- SHOULD record each reviewer's per-bundle rankings in the report as a visible audit trail

### Phase 4 — Prosecution & Defense

Phase 4 runs for `verdict[]`-shape presets at `council_tier: full`. It is **skipped** for
`finding[]`-shape presets (diff-mode — the flavor investigators already cover both roles' axes;
this skip was previously implementation-only in `engine.sh` preflight and
`skills/review-and-commit/SKILL.md`, and is stated at spec level here) and at `council_tier: light`
(Council tiering). The requirements below govern Phase 4 **whenever it runs**.

- MUST spawn exactly one Prosecutor and one Devil's Advocate per council run in which Phase 4 runs. This pair is one enumerated wave of the Spawn concurrency cap (X=1 → two batches of 1)
- MUST pass both the evidence bundles from investigators, NOT the original claims — the Prosecutor and Devil's Advocate are BLIND to the original claim list and operate on evidence alone; each role groups bundles by the `claim_id` carried inside the bundles, never by a separately supplied claims list (the Judge in Phase 5 still receives the original claims — that seam is unchanged). Forward claim grouping is unchanged: still `claim_id`. `phase4-brief.md` MUST NOT gain Forward claim prose (CDT-589-C4; shared with M14)
- MUST require Prosecutor to produce a brief listing each claim (by the `claim_id` in the bundles), the evidence against it, and a requested verdict
- MUST require Devil's Advocate to produce a brief listing each claim (by the `claim_id` in the bundles), the evidence supporting it, and a requested verdict
- MUST forbid Prosecutor and Devil's Advocate from making factual assertions not backed by an investigator tool_use_id — such lines MUST be struck by the engine

### Phase 5 — Judgment
- MUST route judgment to a dedicated `council-judge` agent defined at `agents/council-judge.md`; the `council-judge` agent MUST declare an empty tool allowlist in its YAML frontmatter. The Judge's authority is the evidence bundle plus its standing behavioral rules. The engine MAY prepend `tech-lead`'s project cortex to the Judge invocation for plausibility calibration, but this is OPTIONAL — the Judge is by-design evidence-only (empty tool allowlist, cannot run a recall/cortex-load path itself), so it MUST function correctly with no cortex injected
- MUST forbid the Judge from running any tool (Read, Grep, Bash, MCP, Write, Edit) — enforced structurally via tool allowlist
- MUST pass the Judge: original claims and evidence bundles **always**; the Prosecutor brief and Devil's Advocate brief **whenever Phase 4 ran**. The two brief inputs are **Phase-4-conditional**: when Phase 4 is skipped (`finding[]`-shape presets, or `council_tier: light`) the Judge receives claims + evidence bundles only, and the report MUST record the absent briefs as part of the Phase-4 skip note. The engine MUST NOT synthesize, stub, or empty-string a brief the run never produced
- MUST require, for `verdict[]`-shape presets, the Judge to produce a per-claim verdict from the fixed taxonomy: `VERIFIED | PARTIALLY_VERIFIED | UNVERIFIED | CONTRADICTED | FABRICATED`
- MUST require, for `finding[]`-shape presets, the Judge to emit findings from the fixed severity taxonomy `critical | warning | nitpick` — the Judge's job in diff-mode is to dedupe, cross-check citations, and strike unsupported findings, not to verdict-ify claims
- MUST require a 0–100 confidence score on each verdict or finding
- MUST require inline raw tool output blobs in the verdict (not paraphrased) — if the blob is missing or does not contain the quoted citation, the verdict line MUST be struck as unsupported
- MUST preserve the empty tool allowlist for the Judge across both output shapes
- **Verify evidence (WP 1-15).** For a claim with a `verify` command, the judge prompt MUST: treat a verify bundle with a non-zero exit, a skip or a timeout as evidence against the claim (the verdict MUST NOT be `VERIFIED` or `PARTIALLY_VERIFIED`); keep the confidence below 80 when no bundle holds the verify run; and not accept a passing run alone as enough (the verdict also needs the finder recipe's own evidence — the AC quote, the Verify output and the token greps). These rules change the evidence the judge weighs. They do not change SPEC-033 M14(b).
- **Finder recipe caps (WP 1-16).** For a claim with a `verify` command, the judge prompt MUST keep the confidence at 79 or lower when no bundle quotes the AC bullet at the claim's source locator, when a token of class backtick span, `path:N`, `Case N` or `AC X` named in that quote has no bundle — other than the Step 1 quote bundle itself — with a line that holds it, or when a bundle holds a `...`, `[...]` or `…` line. A numbered sub-clause named in the quote is advisory evidence only and carries no cap, because no oracle can check a finder-chosen key phrase. That no-cap rule covers the token caps above only; the run-output evidence bar still applies to a sub-clause where a run exists. The WP 1-15 rules above stay unchanged. These caps can only lower a confidence. They do not change SPEC-033 M14(b).
- **Judge bundle cap (2026-10-12).** One judge invocation carries the whole rendered bundle block. When that block exceeds 64,000 bytes, the engine MUST split it into claim-atomic parts and spawn the judge once per part; each part carries only its own claims, bundles, and brief lines, and the verdict/finding and `struck_lines` arrays are concatenated in part order. A `raw_blob` MUST never be cut mid-bundle; a claim whose own bundles exceed the cap gets its own oversized part; a failed part degrades the whole judge (the spawn-failure path). The cap is a fixed constant — no env var, no flag. The judge keeps the empty tool allowlist on every part (a tool-less judge cannot read bundle files; the file-channel variant is structurally unsupported). This changes only the delivery of large bundle sets, not the strike rule or SPEC-033 M14(b). Judge-part spawns are one enumerated wave of the Spawn concurrency cap (CDT-573)
- **Wave-plan enforcement (CDT-594).** With a cap set, this fence is wave-plan-enforced from `plan.waves[]` entries with `wave == "phase2.5"`, emitted by the same `engine.sh waves` call as Phase 2 (Spawn concurrency cap → waves[]): batch k spawns in one message, every return lands, then batch k+1. A group the emitter skipped (below 3 bundles) has no slots and is bypassed as above. The fence MUST NOT count, slice, or enumerate its reviewers, and MUST NOT re-resolve the cap
- **Run-output evidence bar (CDT-537, 2026-10-12).** For a claim with a `verify` command, the investigator bundles MUST quote actual run output — the command, its exit code, and the relevant output lines — for each AC sub-clause of the claim's quote where a run exists. A source assert (a test-file line stating the expected behavior) is a source citation, not run output, and does not satisfy the bar by itself. The judge prompt MUST score confidence on exhibited run output and MUST keep the confidence at 79 or lower when an AC sub-clause is evidenced only by source asserts and no bundle quotes actual run output for it. A strike on an AC sub-clause is a bite-coverage strike: it is recorded in `struck_lines` with the AC id — the existing route to a follow-up ticket. These rules can only lower a confidence. They do not change SPEC-033 M14(b).
- **Forward claim (CDT-589-C4; plan-scope only).** Two layers, both required:
  - **Judge (primary).** `skills/council/prompts/judge.md` and `agents/council-judge.md` MUST agree: a refutation of a `[forward]`-prefixed claim whose sole basis is pre-implementation bytes is inadmissible; the verdict for that claim comes from plan-internal evidence (spec, task graph, AC coverage). A refutation grounded in existing state of a file the plan's task graph does not schedule remains admissible at the judge. The WP 1-15 VERIFY EVIDENCE first-four bullets (byte-identical to `38bc739`) and the M14 VERIFY caps block MUST stay intact.
  - **Finalize guard (deterministic backstop).** After judge-output validation, when `plan.scope == "plan"` and the matched claim text starts with `[forward] ` and the unstruck verdict is `CONTRADICTED` or `FABRICATED`, `engine-finalize.sh` MUST rewrite that verdict to `UNVERIFIED` with confidence capped at 79, and MUST append a named Audit Trail line whose text starts with `forward-claim-guard:`. The guard keys only on those three facts. It MUST NOT re-derive task-graph membership (that was decided at extraction). The rewritten verdict MUST NOT be capable of tripping the Step 6c halt list (never `CONTRADICTED`/`FABRICATED`; `UNVERIFIED` confidence ≤ 79). Both Task and Workflow paths share this finalize. `{{ORIGINAL_CLAIMS}}` MUST carry the prefixed claim text.

### Phase 6 — Report & Persistence
- MUST write a report to `.claude/council/<YYYY-MM-DD>-<slug>[--<task_id>][-<N>].md` (create parent dir if absent). `-<N>` appears only on a collision (report no-overwrite, below)
- MUST include in the report: scope, extracted claims, investigator flavors used, evidence bundles, per-claim verdict or per-finding entry with confidence and raw evidence — plus the Prosecutor brief and Devil's Advocate brief **whenever Phase 4 ran**. Like the Phase 5 Judge inputs, the two briefs are **Phase-4-conditional**: when Phase 4 is skipped (`finding[]`-shape presets, or `council_tier: light`) the report MUST record the skip and its reason in their place, and MUST NOT emit an empty or synthesized brief section
- **Claim labels (WP 1-15).** Each `verdict[]` heading MUST read `### Claim <id>: <claim text>`, and each Extracted Claims item MUST show the claim id and the claim text. Finalize takes the id and the text from, in this order: the verdict's own `claim_id`; the claim in `plan.claims[]` (or else the evidence claim list) whose text equals the verdict's `claim`; the one claim of a single-claim run (`plan.resolved_claim` for `from-retro`, else `plan.scope_arg`). A verdict that matches none is labeled `unmatched`, never `?`. Labels change the report body only: the sidecar `unstruck_verdicts` stays a plain copy of the judge verdicts. **Forward claim (CDT-589-C4):** the text-equality fallback MUST treat `[forward] ` as optional on either side (strip the prefix, then compare). `claim_id`-first matching is unchanged. When the matched claim carries the prefix, the heading MUST show it. `planClaimLine` MUST accept prefixed claim text (strip the prefix before the line search). Every discarded Forward claim refutation MUST appear in the Audit Trail; `finalize-meta.json` `struck_count` and struck lines MUST reflect the guard.
- MUST branch the report template on output shape: `verdict[]` presets emit a verdict summary by taxonomy (session/plan/claim scopes); `finding[]` presets emit a findings summary by severity (diff scope)
- MUST print a summary to stdout with verdict counts by taxonomy (or finding counts by severity for `finding[]`-shape presets) and a path to the full report
- **Phase-2 wave count check (CDT-594).** When the plan carries a `phase2` wave, finalize compares, per claim group, the intended investigator slot count with the bundles that carry that claim. A shortfall with `verification_mode: full` exits 7 and names the claim ids on stderr; a shortfall the caller declares through `--verification-mode self-verified` (CDV-199) proceeds and writes an Audit Trail line starting `phase2-wave-shortfall:`. An equal count writes no line. A plan with no `phase2` wave is not checked, and no wave other than Phase 2 is counted. The check reads the plan only: it adds no report frontmatter key
- MUST resolve the project root with the worktree-aware formula: `_gc=$(git rev-parse --git-common-dir 2>/dev/null) && MROOT=$(cd "$(dirname "$_gc")" && pwd) || MROOT=$(pwd)`
- **Report no-overwrite (WP 1-14).** The engine MUST NOT overwrite an existing report or its `.finalize-meta.json` sidecar. This applies to every scope that resolves its path through `cmd_report_path` (claim, session, diff, plan and from-retro; unbound and task-bound):
  - **Candidates.** The base candidate is `<YYYY-MM-DD>-<slug>[--<task_id>].md`. The next candidates are `…-2.md`, `…-3.md`, and so on up to `…-99.md`. The `-<N>` suffix comes directly before `.md`, after the task suffix. A candidate is free if and only if the report file and its sidecar are both absent.
  - **No collision.** When the base candidate is free, the path MUST be byte-identical to the path before WP 1-14.
  - **Probe.** `engine.sh report-path` and preflight return the first free candidate. The probe reserves nothing. When no candidate up to `-99` is free, the probe (`report-path`, preflight) MUST exit `9` and print no path or plan.
  - **Reserve at write time.** Finalize MUST reserve the path again before it writes. It MUST create the report file and the sidecar with an exclusive create (`O_EXCL`; bash `noclobber`). If one create fails, finalize MUST remove only the placeholder that it created and try the next candidate. Finalize tries `plan.report_path` first. If that path is taken, it probes from the base candidate with the finalize date.
  - **One path everywhere.** When the reserved path is not `plan.report_path`, finalize MUST write the reserved path to `report_path` in the plan file (tmp + rename) and print one stderr notice. The rendered report, the sidecar, the `Council report:` line and the index `report_path` MUST all use the reserved path.
  - **Exhausted.** When no candidate up to `-99` is free, finalize MUST exit `9` and write no report.
  - **Explicit path.** `finalize --report-out PATH` keeps its behavior before WP 1-14: it writes exactly `PATH`, reserves nothing, and can overwrite. The caller that passes `--report-out` owns that risk. `skills/council/SKILL.md` MUST state this.
  - A run that fails after the reservation leaves an empty placeholder. Later runs skip it. This is intended: a placeholder is never overwritten.
- **Finalize-meta sidecar (WP 1-14).** Finalize writes `<report>.finalize-meta.json`. It MUST keep the existing keys and MUST add these keys:
  - `min_verdict_confidence` — the lowest unstruck verdict confidence, floored to an integer (CDT-181), or `null` for `finding[]` runs and for zero unstruck verdicts.
  - `verdict_counts` — `{ "VERIFIED", "PARTIALLY_VERIFIED", "UNVERIFIED", "CONTRADICTED", "FABRICATED" }` counts over unstruck verdicts, or `null` for `finding[]` runs.
  - `verification_mode` — `full` or `self-verified`.
  - `unstruck_verdicts` — `[ { "claim", "verdict", "confidence" } ]`, a plain copy of the unstruck judge verdicts, or `null` for `finding[]` runs.
  - When the plan has `plan.claims[]` with `ac_id`: `ac_source`, `ac_claims` (`[ { "claim_id", "ac_id" } ]`) and `process_acs`, copied from the plan. When the plan has no such claims, these keys are absent.
  - Finalize MUST NOT match verdicts to ACs. SPEC-033 M14(b) owns that rule, and the verdict mapper (SPEC-033 M14(i)) is its only implementation.

#### Task Binding & Verdict Index
- Report templates (`skills/council/templates/report-verdict.md`, `report-finding.md`) MUST carry a single YAML frontmatter block that includes `task_id: "{{TASK_ID}}"` (plus `scope`, `preset`, hard-coded `output_shape`, `created_at`, `verification_mode`, `concurrency`); finalize substitutes `{{…}}` placeholders and MUST NOT prepend a second synthetic frontmatter block. `concurrency` is `<N>` when a Spawn concurrency cap is set, else `unbounded` (CDT-573; CDV-203)
- When a council run is associated with an orchestrated task (resolved via the fallback chain: `--task-id` flag → `CLAUDE_TASK_ID` env var → none), the report MUST include a `task_id` field in its frontmatter/header section and MUST write the report to `.claude/council/<YYYY-MM-DD>-<slug>--<task_id>.md`, or to `…--<task_id>-<N>.md` on a collision (report no-overwrite, Phase 6)
- When no task id is resolved, finalize MUST strip the unbound `task_id` key entirely (not null, not empty string) so the field is absent from the report frontmatter, and the filename MUST NOT carry a `--<task_id>` suffix (the no-overwrite suffix `-<N>` can still follow the slug on a collision)
- The engine MUST maintain a lightweight verdict index at `.claude/council/index.json` — a single JSON document shaped as `{ "<task_id>": [ { "report_path": string, "max_verdict_confidence": int, "max_finding_confidence": int, "created_at": ISO-8601 }, … ], … }`; entries are append-only per task_id (newest first), never mutated in place
- The engine MUST append a new index entry at the end of every task-bound council run, after the report file is written
- The verdict index MUST be the single source of truth queried by the SPEC-002 TaskCompleted hook — the hook MUST NOT scan `.claude/council/*.md` report files directly
- The engine MUST update the index atomically via write-to-tmp + rename (`.claude/council/index.json.tmp` → `.claude/council/index.json`) so a concurrent hook read never observes a partial write
- `finding[]`-shape runs MUST still populate `max_finding_confidence` in the index row but MUST leave `max_verdict_confidence` as `null`; the SPEC-002 TaskCompleted hook accepts **either** shape (verdict conf **or** finding conf) — full dual-shape algorithm deferred to SPEC-002
- **Index confidence normalization (CDT-181):** when computing `max_verdict_confidence` / `max_finding_confidence` from judge output and when accepting those values at the index writer, the engine and `index-writer.sh` MUST treat a JSON **number** as valid input even if non-integer (e.g. `87.5`, `90.7`). They MUST apply mathematical **floor** (toward −∞; jq `floor` / equivalent) to produce an **integer**, then accept only if that integer is in `0..100` inclusive. Stored index values MUST be JSON `int` or JSON `null` only — NEVER a float. Integer inputs `0`/`1`/`50`/`100` and literal `null` MUST pass through unchanged. After floor, values outside `0..100` (e.g. `101.2` → `101`) MUST be rejected with no index row written. Non-numeric values MUST be rejected. Task-bound finalize MUST NOT exit 6 solely because max confidence was a non-integer JSON number whose floor is in `0..100`. Both confidence columns MUST use the same rule. Unbound finalize still MUST NOT write the index.

### Phase 7 — Learning Loop (Feedback Memory)

**Status: DEFERRED (CDT-325).** The engine does not run Phase 7. It does not write lessons. `feedback_memory_enabled` is reserved and has no effect until Phase 7 is implemented. The bullets below are the deferred contract, not current behavior.

- Deferred: scope Phase 7 to `verdict[]`-shape presets only; `finding[]`-shape presets (e.g., diff-mode) must not trigger feedback memory writes — a code bug is not a fabrication
- MUST auto-write a feedback memory when any verdict is `FABRICATED` with confidence ≥ 70
- MUST auto-write a feedback memory when any verdict is `UNVERIFIED` with confidence ≥ 85
- MUST structure each feedback memory with: the false claim, the contradicting evidence, the tool that should have been run before asserting it, a **Why:** line, a **How to apply:** line
- MUST write feedback memories to the plain-Claude lessons file (`$MROOT/.claude/memory/claude/lessons.md`) when the audited subject is a plain Claude session
- MUST route feedback memories for team-agent-authored claims through `/adjust-agent <agent> --apply` (consistent with SPEC-012 routing convention, preserves SPEC-001 conflict detection)
- MUST make the confidence thresholds configurable via `.claude/settings.json` (`council.feedback.fabricated_min`, `council.feedback.unverified_min`)

### Integration Hooks
- MUST add a `/retro` hint: when the retrospective detects a fabrication-pattern anchor, MUST print `Consider: /council --from-retro <anchor-id>` — MUST NOT auto-run council (SPEC-012 update required)
- MUST support an opt-in `requires_council: true` metadata field on orchestrated tasks; when present, the TaskCompleted hook MUST block completion until a council verdict exists with confidence ≥ threshold (SPEC-009 update required)
- MUST NOT enable any integration hook globally — all council invocations MUST be explicit (user-typed or opt-in task metadata)

#### Task-ID Plumbing
- `/council` MUST accept an optional `--task-id <id>` flag to explicitly bind a run to a specific orchestrated task
- The engine MUST resolve the active task id via the fallback chain: `--task-id <id>` flag → `CLAUDE_TASK_ID` environment variable → unbound
- Orchestrated-task council invocations MUST set `CLAUDE_TASK_ID=<id>` in the spawned council subprocess environment so ambient detection works even when the flag is omitted
- `task-completed.sh` MUST look up the completing task's id in `.claude/council/index.json` and apply `council.taskgate.min_confidence` to the dual-shape effective score (non-null `max_verdict_confidence` **or** null-verdict + non-null `max_finding_confidence` across that task's entries) — full algorithm deferred to SPEC-002; this bullet exists only to name the index as the lookup surface
- When `requires_council: true` is declared on a task but no entry exists in `.claude/council/index.json` for that task id, the index miss is the canonical "no verdict exists" signal the SPEC-002 hook MUST fail on
- The engine MUST NOT fall back to filename pattern scanning when the index is missing or unreadable — a missing index is a hard miss, never a soft miss
- The `/council` command task-id fallback chain (`--task-id` flag → `CLAUDE_TASK_ID` env → unbound) applies only to direct command invocations; the SPEC-002 TaskCompleted hook uses its own stdin-based task-id resolution per SPEC-002 hook contract and does NOT participate in this fallback chain — the two paths are independent

### Scope Exclusions
- MUST NOT grant write access to any council role (Prosecutor, Investigator, Devil's Advocate, Domain Specialist, Judge)
- MUST NOT propose fixes in the verdict report — council is a pure auditor
- MUST NOT audit the user's claims — only model-authored output
- MUST NOT run council automatically on every session, commit, or retro
- MUST NOT replace `/retro` or `/orchestrate` — council composes with them
- MUST NOT register council members in `init-team` bootstrap
- MUST NOT persist investigator state between runs (ephemeral only, no cortex)
- The TaskCompleted council gate is **dual-shape** per SPEC-002 (accepts non-null `max_verdict_confidence` **or** null-verdict + non-null `max_finding_confidence`). Product orchestrated-task gate policy still uses **claim** scope (`verdict[]` / `generic`) by default — not because finding conf is unusable, but because that gate is a claim audit. Blind-path runs remain gate-ignored (prefer unbound / no qualifying index row; both-null conf fails)
- MUST NOT invoke `/council` (or any second council engine run) from inside a `--blind` run for reverse validation of its own clusters — the reverse-validation seam is removed (CDT-46-C3)
- MUST NOT apply the Spawn concurrency cap to `/kickoff` Step 2 finder fan-out (out of this ticket)
- MUST NOT apply the Spawn concurrency cap to `skills/council/external-reviewer.sh` (`--external`): bash CLI subprocess, not a subagent spawn
- **Forward claim is plan-scope only (CDT-589-C4).** MUST NOT apply the tag, the RAW_ARTIFACTS addendum, the judge Forward claim rule as a change of verdict taxonomy, or the finalize guard, on: diff-mode, the orchestrate Step 8/9 per-task council (task gate), M14 ship-gate, transcript-slice scope, `--from-retro`, `--blind`. `m14-ac-split.sh` claims MUST never carry `[forward] `; the per-AC split path fails closed as today. Untagged claims on a plan-scope run stay fully refutable. A `--workflow` plan-scope run MUST carry the same guard and tagging semantics as the Task path.


### Blind-review path (`--blind`) *(CDT-46-C3)*

Absorbs the former `/blind-review` multi-team peer-review engine into `/council` as a first-class **scope flag** (not an orthogonal path selector like `--workflow`). The blind path is a distinct execution path: it does **not** run tribunal Phases 1–5 (claim extraction → investigation → prosecution → judgment). Clustering + confidence tiering **is** the council verdict for this path.

- MUST implement the `--blind` execution path inside `skills/council/` (engine skill) — MUST NOT maintain a parallel blind-review pipeline outside the council skill after absorption
- MUST expose `skills/council/SKILL.md` as the user entry for `/council --blind` (with parity flags). There is no separate stub file (CDT-708: the former `commands/council.md` entry is retired).
- MUST spawn **N unconstrained** reviewer agents + **M lens-differentiated** reviewer agents as one enumerated wave of the Spawn concurrency cap (unset = one parallel wave; cap X = batch-synchronous batches of ≤ X). A batch MUST NOT observe sibling-batch output. "Never sequential fan-out" is a blindness rule, not a speed rule.
  - N from `--teams` (default 3); team IDs `U1..UN`
  - M from `--lenses` (default `security,contributor,spec`); team IDs `L-<lens>`; available lenses: `security`, `contributor`, `spec`, `architecture`, `logic`
  - Reviewer file list from `--target <path>` when set, else full project tracked files (excluding lockfiles/generated assets)
- MUST namespace each finding with its team ID, discard malformed findings (missing Category/Severity/Files/Claim/Evidence — drop, do not repair), then run a **quorum analyst** that clusters findings by **semantic similarity**
- MUST assign confidence tiers to clusters:
  - **Tier 1** — cross-cohort (at least one unconstrained AND at least one lens team) AND ≥2 distinct teams (highest confidence)
  - **Tier 2** — same-cohort consensus (≥2 distinct teams, not cross-cohort)
  - **Tier 3** — single-team minority findings
- MUST emit **Tier-1 consensus clusters directly as council findings** in the blind-path report — the clustering + tiering step **is** the verdict; MUST NOT call `/council` (or re-enter the tribunal pipeline) on Tier-1 clusters for reverse validation
- MUST include Tier 2 and Tier 3 clusters in the report (sorted Tier 1 → 2 → 3) without escalating them through a second council pass
- MUST write the blind-path report at the path that `engine.sh report-path <slug>` returns, `.claude/council/<YYYY-MM-DD>-<slug>[-<N>].md` (shared MROOT, the git common dir, not the linked worktree; create parent if absent; never overwrite an existing report — Phase 6 report no-overwrite) with: scope/target, team manifest, tiered clusters (claim, evidence, severity, category, team count, source finding IDs), quorum summary, per-team summaries, and count of dropped malformed findings
- MUST treat blind-path output as **gate-ignored** for TaskCompleted purposes: blind runs prefer unbound reports (no `task_id` / no qualifying index row for the completing task). A skip-style row with both confidences null still fails the dual-shape gate if bound; blind review is multi-perspective code review, not a fabrication audit
- MUST fail loudly (exit non-zero with usage) when `--teams` / `--lenses` / `--target` are supplied without `--blind`, or when `--blind` is combined with another scope flag
- When `--blind` adds or reuses prompt templates under `skills/council/prompts/`, each template's `## Variables` table remains the authoritative `{{TEMPLATE_VARIABLE}}` contract (Engine Architecture MUST) — prefer reusing existing investigator/lens variable names over inventing a parallel set


### Council-on-Workflow execution path *(CDV-196)*

Optional Workflow-tool execution path for the tribunal. **Strict output parity**
with the default `engine.sh` + Task path: same verdict/finding schemas, same
`.claude/council/index.json` rows, same report files/naming. Judge stays tool-less
on both paths. Transparent fallback when Workflow unavailable. Reuse CDV-199
degradation marker — never invent a second string. Distinct from CDV-197
(`/debug ticket` workflow promotion; former `/fix-ticket`) — share authoring conventions only
(args-as-JSON-string guard).

- MUST keep `skills/council/engine.sh` as the canonical default execution path — the Workflow path activates only on explicit opt-in (`/council --workflow` flag or `COUNCIL_WORKFLOW=1` environment variable); with neither set, behavior is byte-for-byte today's engine.sh path
- MUST detect Workflow availability before relying on it (capability probe or attempt-and-fallback): when the Workflow tool is unavailable (free plan, or a Claude Code version below the Workflow minimum), the run MUST fall back transparently to engine.sh with a one-line stderr notice — never a hard failure, never a degraded report
- MUST preserve strict output parity with engine.sh: identical `verdict[]`/`finding[]` JSON schemas and taxonomies, identical `.claude/council/index.json` writes (same row shape, append-only, atomic tmp+rename), and identical report shape and naming at `.claude/council/<YYYY-MM-DD>-<slug>[--<task_id>][-<N>].md`, with the same report no-overwrite reservation (shared finalize, Phase 6) — downstream consumers (the SPEC-002 TaskCompleted gate, `/retro`) MUST NOT be able to tell which path produced a run
- MUST keep the Judge tool-less on the Workflow path: the judgment step MUST use agentType `council-judge` (plugin-qualified as installed, e.g. `dev-team:council-judge`) with an empty tool allowlist (Phase 5 invariant unchanged) — schema-forced output changes the transport, not the evidence-only design
- MUST use `agent()` schema-forced structured output for the investigator, Prosecutor, Devil's Advocate, and Judge steps; the Workflow path MUST NOT port the engine.sh JSON-repair layers forward — a schema violation on this path is a step failure, not a repair candidate
- MUST pin an explicit model on every Workflow spawn (CDT-641; SPEC-042 M2/M3). Every `agent()` entry the five `safeAgent` sites produce (Extract, Investigate, Cross-review, Phase4, Judge) carries a `model`: a mappable role (`dev-team:finder`, `dev-team:council-judge`, and — as of CDT-654 — `dev-team:council-scribe`) resolves through `skills/model-map/resolve-model.sh` as a subprocess and passes its floor alias when the resolve prints empty or fails; the scribe floor is the SPEC-042 M2 P2 policy value (`sonnet`), deliberately below its opus/high Tier row, and the Task-path P2 literal sites keep that literal pin. The Workflow-path model value MUST equal the Task-path value for the same role and run: strict parity extends to the model each role is spawned on, not only to the artifacts. On a model-attributed spawn failure the site retries once with the sibling alias and MUST NOT omit `model` (SPEC-042 M4; § Spawn-failure degradation is unchanged). MUST NOT pass `effort` from `workflow.js` (SPEC-037 F1; SPEC-042 M8), and MUST NOT fork a second Model map fence into the driver — the same resolver subprocess and alias policy only (SPEC-042 single-source rule)
- MUST handle investigator/refuter spawn failures on the Workflow path with the same explicit self-verified-marker degradation as Spawn-failure degradation (CDV-199): pass `engine.sh finalize --verification-mode self-verified` so the report carries the exact marker `self-verified — refuters unavailable` — never silent role omission; never invent a parallel degradation string
- MUST single-source prompt and flavor bodies: the Workflow path reads the same `skills/council/prompts/*` and `skills/council/flavors/*` assets as the Task path, honoring each prompt's `## Variables` table contract — MUST NOT fork or inline-duplicate prompt content between the two paths
- MUST share Workflow authoring conventions with CDV-197 / fix-ticket workflow (adjacent, distinct): notably the args-may-arrive-as-JSON-string guard (`typeof args === 'string' ? JSON.parse(args) : args`)
- MUST implement the Workflow driver at `skills/council/workflow.js` and hand off plan + evidence + judge JSON files to **existing** `engine.sh finalize` (shared finalize — no dual report renderers). The three `parallel()` sites (investigation, cross-review, prosecutor/advocate) MUST honor the same resolved Spawn concurrency cap as the Task path (chunk helper; Spawn concurrency cap)
- MUST document opt-in + fallback in `skills/council/SKILL.md`; `/review-and-commit` MUST honor the same opt-in (`--workflow` or `COUNCIL_WORKFLOW=1`) and cite the council dual-path protocol (no parallel pipeline)


---

## SHOULD

- SHOULD rank claims in extraction phase by load-bearing weight (high-stakes claims audited first when budget is tight)
- SHOULD cache investigator tool calls within a single council run to avoid redundant file reads across claims (CDV-211: preflight creates `${TMPDIR:-/tmp}/council-cache-<run_id>/` with `reads/` + `greps/` keyed by sha256; plan emits `cache_dir` + `run_id`; investigator.md cache-first protocol via `{{CACHE_DIR}}`; optional orchestrator seed from claim locators; finalize best-effort rm; empty cache is correctness-neutral)
- SHOULD report per-phase token usage in the summary to make cost visible (CDV-204: finalize `--tokens-file` with phase→int map; optional report frontmatter `tokens_total` / `tokens_by_phase`; graceful omit when harness has no tokens — never invent `0` as measured usage; does not alter `index.json` schema)
- SHOULD support `--why` flag to print the flavor presets used and the reasoning behind domain specialist selection
- SHOULD support an optional `--external[=codex|gemini]` investigator slot that shells out to an installed external CLI (detection order: codex then gemini; first available wins) as **one additive** investigator, normalizes CLI stdout into the engine `evidence_bundle` / `finding[]` shape via `skills/council/external-reviewer.sh`, and **gracefully skips** (one-line stderr notice; continue with internal investigators only) when no CLI is present or invoke fails — MUST NOT hard-fail solely for an external miss; MUST keep ≥1 internal investigator (never replace the full internal set) (CDV-207)
- SHOULD surface struck verdict lines (evidence-less claims by Judge/Prosecutor/Advocate) in the report as a visible audit trail, not silently dropped
- SHOULD print a concise stdout summary by default and reserve the full report for the file

---

## Test

### Test 1 — Single claim audit with fabrication
1. Paste a known-false claim: `/council "the retry logic in skills/retro/SKILL.md uses exponential backoff with jitter"`
2. Observe: investigators spawn, read `skills/retro/SKILL.md`, return evidence bundles
3. Verify: Judge verdict is `FABRICATED` with confidence ≥ 70
4. Verify: report written to `.claude/council/<date>-*.md`
5. Verify: Phase 7 is DEFERRED (CDT-325). A normal run must NOT write lessons.md. `feedback_memory_enabled` is reserved and has no effect until Phase 7 is implemented.
6. Verify: raw file content appears inline in the report, not paraphrased

### Test 2 — Blind investigator guarantee
1. Invoke `/council --session --last 20` after a session where the model made a shaky claim
2. Inspect the spawned investigator task prompts (via task output)
3. Verify: investigator prompts contain raw artifacts (file contents, logs) but NOT prior narrative claims or assistant turn text
4. Verify: investigator tool_use_ids match the tool calls recorded in the evidence bundles

### Test 3 — Judge cannot run tools
1. Inspect the Judge invocation in the council engine
2. Verify: Judge's tool allowlist is empty of Read, Grep, Bash, Write, Edit, MCP query tools
3. Attempt to run council with a Judge that tries to call a tool (via test harness)
4. Verify: the attempt is blocked and the verdict is marked invalid

### Test 4 — Evidence-or-silence enforcement
1. Run a council where the Judge paraphrases a tool output instead of including the raw blob
2. Verify: the paraphrased verdict line is struck from the report
3. Verify: the struck line is visible in the report's audit trail (not silently dropped)

### Test 5 — `/review-and-commit` engine share
1. Run `/review-and-commit` on a staged diff after SPEC-013 implementation
2. Verify: it dispatches to the council engine with `preset: diff-mode`
3. Verify: the 5 original specialists (Logic, Security, Compliance, Quality, Simplification) are loaded as flavor presets from `skills/council/flavors/`
4. Verify: the verdict schema matches `/council` output (same taxonomy, same confidence score format)

### Test 6 — `/retro` integration hint
1. Run a session containing a fabricated claim, then `/retro`
2. Verify: `/retro` detects the fabrication anchor and prints `Consider: /council --from-retro <anchor-id>`
3. Verify: `/retro` does NOT auto-invoke `/council`

### Test 7 — Budget enforcement
1. Run `/council --session` on a large session with 50+ extractable claims
2. Verify: only the top N (default 10) claims are investigated
3. Verify: the report notes the budget cap and lists the un-audited claims

### Test 8 — Domain specialist selection (CDV-209)
1. Run `/council "the k8s rollout is healthy"`
2. Verify: topic classifier maps claim to deploy/devops with confidence ≥ 0.75
3. Verify: the `devops` agent is pulled as a domain specialist (blind investigator bundle)
4. Run `/council "the a/b test shows statistical significance at p<0.05"`
5. Verify: the `ds` agent is pulled
6. Run `/council "users love the new onboarding flow"` (no topic match)
7. Verify: no domain specialist is pulled, only default investigators
8. Run `/council --diff` (or any finding[] preset): Verify Phase 3 is skipped
9. Static: `engine.sh preflight` → `.phases["3_domain_specialist"].deferred == false`

### Test 9 — Task-bound council gate
1. Declare an orchestrated task with metadata `requires_council: true` and capture its id as `$TID`
2. Run `/council --task-id $TID --session --last 10` against a session containing a verifiable claim
3. Verify: report file is written to `.claude/council/<date>-<slug>--$TID.md` (task-id suffix present)
4. Verify: report frontmatter includes a `task_id: $TID` line
5. Verify: `.claude/council/index.json` exists and contains a `"$TID"` key whose newest entry points to the report written in step 3 with a populated `max_verdict_confidence`
6. Verify: `.claude/council/index.json` was written via tmp+rename (no partial-read window — `index.json.tmp` is absent post-run)
7. Set `council.taskgate.min_confidence` below the run's `max_verdict_confidence`, invoke `task-completed.sh` with `CLAUDE_TASK_ID=$TID`, verify exit code 0
8. Set `council.taskgate.min_confidence` above the run's `max_verdict_confidence`, invoke `task-completed.sh` with `CLAUDE_TASK_ID=$TID`, verify exit code 2 and stderr naming the blocked task id
9. Invoke `task-completed.sh` with `CLAUDE_TASK_ID=unknown-task`, verify the index-miss path fails with a clear "no verdict exists" stderr message
10. Run `/council --diff` (findings shape) bound to a separate task id; verify the index row has `max_verdict_confidence: null` and non-null `max_finding_confidence`. With finding conf ≥ `council.taskgate.min_confidence`, `task-completed.sh` exits 0; with finding conf below threshold, exit 2. (Product orchestrated-task gate still scopes to claim/`verdict[]` by policy — orthogonal to dual-shape acceptance.)
11. Unset `--task-id` and rerun with `CLAUDE_TASK_ID=$TID` exported — verify the env fallback produces the same task-bound report path and index entry as step 3
12. Run plain `/council "<claim>"` with no flag and no env var — verify the report filename has no `--<task_id>` suffix and the index is not updated

### Test 10 — Blind Cross-Review ordering
1. Run `/council` with ≥ 3 investigators on a session containing a contested claim
2. Verify: cross-review prompts contain anonymized bundle labels (A/B/C) with no investigator identity present
3. Verify: each cross-reviewer's prompt omits their own bundle
4. Verify: label ordering differs between at least two reviewers' prompts (position-bias mitigation)
5. Verify: when bundles have unequal evidence quality, the Borda-ranked order in the report differs from submission order
6. Verify: Phase 4 Prosecution brief references bundles in Borda-ranked order
7. Run with exactly 2 investigators — verify Phase 2.5 is skipped and the report notes the bypass reason
8. Verify: any bundle in the bottom Borda quartile is labelled `WEAK_EVIDENCE` in the report

### Test 11 — Spawn-failure self-verified mode
1. Static: `skills/council/SKILL.md` documents spawn-failure degradation with marker `self-verified — refuters unavailable`
2. Run `engine.sh finalize` with fixtures and `--verification-mode self-verified` — report body contains the marker and frontmatter has `verification_mode: "self-verified"`
3. Run finalize without the flag (or with `full`) — report has no marker banner and `verification_mode: "full"`
4. Empty evidence still exits 5 when no self-verify path supplied usable bundles


### Test 12 — Council-on-Workflow opt-in default
1. With neither `--workflow` nor `COUNCIL_WORKFLOW=1` set, run `/council "<claim>"`
2. Verify the Workflow tool is never invoked and behavior matches today's engine.sh path

### Test 13 — Council-on-Workflow output parity
1. With opt-in set on a Workflow-capable install, run the same fixture claim set through both paths
2. Diff the verdict JSON, the `.claude/council/index.json` rows, and the report bodies (modulo timestamps/slug)
3. Verify no consumer-visible differences (strict parity)

### Test 14 — Council-on-Workflow transparent fallback
1. With opt-in set but Workflow unavailable (free plan, pre-Workflow CC, or `COUNCIL_WORKFLOW_FORCE_FALLBACK=1`)
2. Verify the run falls back to engine.sh with stderr notice `council: Workflow unavailable; falling back to engine.sh`
3. Verify successful non-degraded report (`verification_mode: full`) — no hard failure solely for missing Workflow

### Test 15 — Council-on-Workflow judge tool-less
1. Inspect `skills/council/workflow.js` judgment step
2. Verify it uses agentType `council-judge` (plugin-qualified) and `agents/council-judge.md` still has `tools: ""`
3. Verify a tool-call attempt by the Judge is blocked (Test 3 invariant holds on this path)

### Test 16 — Council-on-Workflow resume
1. Kill a Workflow-path tribunal mid-run and resume it
2. Verify the run continues from the last completed Workflow phase (not full restart from claim extraction)
3. Verify final artifacts still pass Test 13 parity (manual QA if CI cannot kill/resume)

### Test 17 — Council-on-Workflow spawn-failure degradation
1. Simulate an investigator/refuter spawn failure on the Workflow path
2. Verify the report and frontmatter carry exact marker `self-verified — refuters unavailable` via finalize `--verification-mode self-verified`
3. Verify no silent role omission; actor is the workflow driver/orchestrator, never implementer-of-subject

### Test 18 — Council-on-Workflow single-source prompts + args guard
1. Grep `skills/council/workflow.js` — verify it loads `prompts/*` and `flavors/*` at runtime with no forked prompt bodies
2. Verify args-as-JSON-string guard (`typeof args === 'string'`) is present
3. Verify marker string `self-verified — refuters unavailable` is NOT present in workflow.js (only via finalize flag)

### Test 19 — Council-on-Workflow no repair layers + token summary
1. Grep workflow.js for `PYREPAIR` / `repair_json` — expect zero hits
2. When Workflow budget API / Task envelope tokens are available, verify per-run (ideally per-phase) token usage appears in stdout summary via finalize `--tokens-file` (`Tokens:` block; optional FM `tokens_total` / `tokens_by_phase`)
3. When tokens file is missing, `source: unavailable`, or all null/≤0 — omit Tokens block and FM keys (exit 0; never invent `0` as real); partial phases print known rows under `Tokens (partial):`

### Test 20 — Plan-file scope (`--plan <path>`, CDV-208)
1. Static: `bash skills/council/engine.sh preflight --scope plan --scope-arg /nonexistent.md` exits **2** (not 3) with stderr naming the path
2. Static: preflight `--scope plan --scope-arg skills/council/fixtures/plan-scope-sample.md` exits **0**; JSON has `scope=plan`, `preset=generic`, `phases.1_claim_extraction.skip=false`, `phases.1_claim_extraction.prompt` ending in `plan-extractor.md`
3. Static: `skills/council/prompts/plan-extractor.md` exists; documents locator format `file:heading-path:line` and claim schema `{claim, source_locator, claim_type}`
4. Static: fixture `skills/council/fixtures/plan-scope-sample.md` contains one true claim (SQLite memory path) and one fabricated claim (Rust council crate)
5. Live (optional): `/council --plan skills/council/fixtures/plan-scope-sample.md` extracts ≥1 claim; investigators produce bundles; pipeline completes with verdicts

### Test 21 — From-retro scope (`--from-retro <anchor-id>`, CDV-212)
1. Static: preflight `--scope from-retro --scope-arg missing-id` exits **2** with stderr naming missing anchor path under `$MROOT/.claude/retro/anchors/`
2. Static: stage fixture `skills/council/fixtures/from-retro-anchor.json` to `$MROOT/.claude/retro/anchors/<anchor_id>.json`; preflight exits **0**; JSON has `scope=from-retro`, `preset=generic`, `phases.1_claim_extraction.skip=true`, `resolved_claim` matching fixture `fabricated_claim_text`, `scope_arg` = anchor id
3. Static: `/retro` single-writer contract — `skills/retro/SKILL.md` persists anchors after validation; subagent emits JSON only
4. Live (optional): `/council --from-retro <id>` skips Phase 1 and runs Phase 2–5 against the isolated claim

### Test 22 — Blind-review scope (`--blind`, CDT-46-C3)
1. Static: `skills/council/SKILL.md` documents `--blind` as a scope flag mutually exclusive with `"<claim>"|--session|--diff|--plan|--from-retro`, with parity flags `--teams|--lenses|--target`; no `--no-council` flag appears in council or blind-review surfaces
2. Static: `skills/council/SKILL.md` documents `/council --blind`. There is no separate stub file.
3. Static: SPEC-013 Blind-review path requires Tier-1 clusters emit as findings with **no** recursive `/council` invocation; grep of the `--blind` engine path shows zero self-calls to `/council` or a second tribunal pipeline for reverse validation
4. Static: combining `--blind` with another scope flag, or supplying `--teams`/`--lenses`/`--target` without `--blind`, fails loudly
5. Live (optional): `/council --blind --teams 2 --lenses security --target skills/council/` spawns unconstrained + lens reviewers in one wave, produces a tiered report under `.claude/council/`, and does not spawn a nested tribunal run

### Test 23 — Report no-overwrite (WP 1-14)
1. Hermetic temp `MROOT` (a temp git repo) and `TMPDIR`. No wall-time dependency: the test reads the date that the engine used from the first path and does not compare with a separate `date` call.
2. Run two same-day unbound claim finalizes with the same slug. Assert two reports and two sidecars: the base path and the `-2` path. Assert that the bytes of the first report and sidecar stay the same (checksum before and after).
3. Pre-create only a sidecar at the base path. Assert that the probe skips the base path.
4. Assert that `plan.report_path` (after finalize), the `Council report:` line, the report on disk and the index `report_path` (task-bound case) agree.
5. Run finalize with `--report-out PATH` twice. Assert that it writes exactly `PATH` both times and never adds `-<N>`.

### Test 24 — M14 per-AC split (WP 1-14)
1. Fixture spec in a temp git repo, committed at `HEAD`. Assert one claim per technical AC in document order, the exact claim template, `source_locator` `<path>:<line>`, `process_acs`, and Phase 1 skip.
2. Assert exit `8` and no stdout for each SPEC-033 M14(g) fail-closed case, including an uncommitted AC source.
3. Assert that `plan.claims[]` is not truncated by the Task-path or Workflow-path consumer (static check of `skills/council/SKILL.md` and `skills/council/workflow.js`).

### Test 25 — Non-M14 claim plan unchanged (WP 1-14)
1. Run preflight for a claim that does not meet the M14 trigger. Assert that the plan JSON, without `run_id` and `cache_dir`, equals the committed golden fixture, that `claim_budget` is 10 and that `plan.claims` is absent.
2. Assert that `skills/council/prompts/investigator.md` still sets a hard budget of 5 tool calls.

### Test 26 — Spawn concurrency cap (CDT-573)
1. Unset cap: one wave; no contract line; report frontmatter `concurrency: unbounded`; spawn-fence prose byte-identical. Flag `--concurrency 2`: `ceil(W/2)` batches of ≤ 2; completed count equals intended; CDV-199 marker absent.
2. Precedence: flag beats env beats Model map (local > repo > global). Empty-string env is unset. Invalid flag (non-integer / < 1 / missing arg) → exit 64, no spawn. Invalid stored map value → `resolve-model.sh --concurrency` exits 64; named-roster `resolve-model.sh <agent>` still exits 0.
3. Templates carry `concurrency:`; no synthetic prepend. Contract line grep-identical at every Task-path site when set, absent when unset.
4. `test-parity-fixtures.sh`: identical batch partitioning on Task vs Workflow at unbounded and cap=2; all three `workflow.js` `parallel()` sites.
5. Kickoff Step 2 finder fan-out and `external-reviewer.sh` are not in the enumerated-wave list.

### Test 27 — Forward claim (CDT-589-C4)

Deterministic, engine-side, never LLM-live. The fixture matrix is `skills/council/test-forward-claim.sh` (AC7 Verify). `skills/council/test-finalize-claim-ids.sh` (cases 1–5) shares the finalize path and re-exhibits the matrix per AC, and `skills/council/test-plan-locator.sh` holds the prefix-tolerant locator and the addendum byte-identity.

1. Tagged claim, judge `CONTRADICTED` on absence in a scheduled file, `scope=plan` → unstruck verdict is not `CONTRADICTED`/`FABRICATED`; guard line `forward-claim-guard:` in the Audit Trail; rewritten `UNVERIFIED` confidence ≤ 79.
2. Same claim text untagged → old `CONTRADICTED` path fires (no guard line).
3. Same claim text as an M14 ship-gate claim (`scope=claim`, `[AC-…]` prefix, no `[forward] `) → finalize unchanged vs today's M14 fixture.
4. Tagged claim + `CONTRADICTED` still hits the prefix-only guard (backstop is over-inclusive vs unscheduled-file evidence; the judge rule is the primary admissible-refutation layer). Audit Trail names the discarded line.
5. XYZ-434-shaped replay: tagged claims cannot leave finalize as `CONTRADICTED`/`FABRICATED` or `UNVERIFIED` ≥ 80.
6. Untagged plan-scope `{{RAW_ARTIFACTS}}` render is byte-identical to today; tagged plan-scope render is that value plus the addendum file; `investigator.md` does not contain the addendum.
7. `planClaimLine` and finalize text-equality accept prefixed claim text. Report headings show `[forward] `.

### Test 28 — waves[] mechanical cap (CDT-594)

Deterministic, engine-side, never LLM-live. `skills/council/test-waves.sh` owns the emitter, slot, partition, blind-form, and finalize count cases. `skills/council/test-concurrency.sh` owns the plan-key presence, the unset byte-identity, the fence iteration text, the single-carrier rule, the prose-enforced set, and the host-portability notes. `skills/council/test-parity-fixtures.sh` owns Task-vs-Workflow partition parity.

1. Unset cap: no `waves` key, plan byte-identical to the CDT-573 shape. Cap 2 on a 5-slot wave: 3 objects of sizes 2, 2, 1.
2. Slot audit: every slot is `{slot, claim_index, claim_id, flavor, agent, model_pin_source}`; no slot value holds claim or prompt text; `model_pin_source` is a rule name, never a model string.
3. Preflight coverage: M14 14 claims × 2 flavors at cap 4 → 7 batches of 4 in `claim_id` order; single-claim scope → `ceil(flavors/X)` batches; Phase 4 → one 2-slot wave, and X=1 → two batches of 1; skipped phase → no wave object; Phase 1-dependent scope → `waves_pending` names `phase2` and `phase2.5`.
4. Emitter: same plan + claims → byte-identical stdout; plan file gains `waves` and loses the emitted `waves_pending` names; the seven fail-closed inputs exit 64 with the plan byte-unchanged.
5. Blind form: `--teams 3 --lenses security,contributor,spec` is a 6-slot wave — two batches (4, 2) at cap 4, three batches of 2 at cap 2, one batch when X ≥ 6 — with the cap resolved through `resolve-concurrency.sh` only.
6. Finalize count check: intended 4, bundles 3, `full` → exit 7 naming the claim ids; the same shortfall with `--verification-mode self-verified` → report written plus an Audit Trail line starting `phase2-wave-shortfall:`; intended 4, bundles 4 → no line; a plan with no `phase2` wave → no check.
7. Parity: the emitted `phase2` partition equals the `chunkedParallel` partition at unbounded and at cap 2; `workflow.js` keeps the chunk helper and gains no `waves[]` consumer.

---

## Validation

- `skills/council/` skill exists with engine protocol documented
- `skills/council/SKILL.md` is the user-invocable entry over the engine (CDT-708: the thin `commands/council.md` wrapper is deleted with the rest of `commands/`)
- `skills/review-and-commit/SKILL.md` refactored to call the engine with `preset: diff-mode` (SPEC-010 updated via `/spec update`)
- `skills/council/flavors/` directory contains: paranoid-ic, jaded-senior, yolo-ic, plus the 5 review-and-commit specialists
- `agents/council-judge.md` exists with `tools: ""` and judges evidence-only (no self-loaded cortex/memory; any `tech-lead` cortex calibration is optional engine-prepended context, not a required load path); engine invokes `council-judge` (not `tech-lead`) for Phase 5
- Verdict taxonomy enforced structurally (not free-form)
- Feedback memory auto-write verified on `FABRICATED ≥70` and `UNVERIFIED ≥85`
- `.claude/council/` directory added to `.gitignore` conventions
- SPEC-012 updated with `/retro` → `/council` integration hint
- SPEC-009 updated with `requires_council: true` TaskCompleted gate flag
- SPEC-010 updated to reflect `/review-and-commit` delegation to council engine
- Settings keys `council.feedback.fabricated_min` and `council.feedback.unverified_min` documented in `/memory config` or equivalent
- `.claude/council/index.json` exists after any task-bound run and is written atomically (tmp + rename)
- `task_id` field appears in report frontmatter and `--<task_id>` suffix appears in filename when a run is task-bound
- `CLAUDE_TASK_ID` env var fallback produces the same binding as the `--task-id` flag
- TaskCompleted gate queries `index.json` only (no filename scans) and applies the dual-shape confidence rule (SPEC-002 / CDT-122)
- Index confidence normalization (CDT-181): non-int JSON number max conf floors to int 0–100; index stores int|null only; task-bound finalize does not exit 6 solely for non-int conf; automated test covers float max conf
- `skills/council/prompts/cross-reviewer.md` exists; council.md Phase 2.5 block describes N cross-reviewers spawned with per-reviewer shuffled labels, self-exclusion, Borda-ranked bundle output to Phase 4 and Phase 5, bottom-quartile WEAK_EVIDENCE flagging, and bypass recorded when < 3 investigators
- Spawn-failure degradation: `engine.sh finalize --verification-mode self-verified` writes marker `self-verified — refuters unavailable` + frontmatter `verification_mode`; default/full omits banner; protocol in SKILL.md + commands
- `--why` (CDV-206): preflight with `--why` emits `why: true` + `why_detail` (`preset`, `flavors`, `phase3_specialist`, `claim_budget`, `preset_source`); without flag `why` is not true and no debug section; `commands/council.md` Step 5 prints short labeled block after summary; no verdict impact, no raw prompt dumps
- Phase 3 domain specialist (CDV-209): `phases.3_domain_specialist.deferred==false`; `topic-classifier.md` present; council.md classifies → pull devops/ds/qa/pm at conf ≥ 0.75, cap 1/run, skip weak match + diff-mode; before Phase 2.5; `why_detail.phase3_specialist` runtime strings; Test 8
- Token usage (CDV-204): finalize `--tokens-file` prints `Tokens:` (or `Tokens (partial):`) when usable; omits when missing/unavailable/zeros; optional FM `tokens_total`/`tokens_by_phase`; `commands/council.md` best-effort collect + pass-through; index.json unchanged
- Plan scope (CDV-208): `--plan <path>` preflight path-check exit 2 / live exit 0; `plan-extractor.md` + fixture; Test 20
- From-retro scope (CDV-212): anchor files at `$MROOT/.claude/retro/anchors/<id>.json`; missing → exit 2; present → Phase 1 skip + `resolved_claim`; exit 3 deferred removed; Test 21
- Council tiering (CDT-126): `council_tier ∈ skip|light|full` with `skip` never auto-selected (DRI flag only) and **per-surface** legal vocabularies stated explicitly — `/orchestrate` accepts all three (`skip` short-circuits: no `/council`, no engine run, no report), `/council` and `engine.sh` accept only `light|full` and MUST hard-fail on `skip` rather than coerce it, and the `index.json` row is the one surface carrying all three (a `skip` row written by the short-circuiting caller through the same owning writer, empty `report_path`, null confidences); `light` = exactly 2 distinct-flavor investigators + Phase 5 Judge, Phase 3/Phase 4 skipped; Phase 4 spawn MUST scoped to runs in which Phase 4 runs, Phase 5 brief inputs and Phase 6 report briefs Phase-4-conditional (no synthesized/stubbed briefs), Phase 2.5 bypass targets the next phase that runs; `full` behaviorally unchanged (same phases/flavors/prompts/stdout — *not* byte-identical artifacts: frontmatter + index rows gain the two additive keys on every run, ungraded `full` recording a default `grading_reason`); `verification_mode` still a two-value enum (not folded); bands + 5 structural critical-area signals with the fan-in probe running in both the clear-low (cap 5) and middle (cap 20) bands; grading fails closed to `full` with the failure in `grading_reason`; `council_tier`/`grading_reason` in report frontmatter and `index.json` rows; Workflow path `full`-only via existing fallback seam
- Blind-review scope (CDT-46-C3): `/council --blind` as mutually exclusive scope; parity `--teams|--lenses|--target`; N unconstrained + M lens parallel fan-out → semantic clustering → Tier 1/2/3; Tier-1 emit as findings with **no** recursive `/council`; `--no-council` removed; `/council --blind` is a flag of `commands/council.md` (no stub file); Test 22
- Test 1–11 pass against the implementation
- Proposed extension 'Council-on-Workflow execution path' implemented and promoted (CDV-196; Tests 12–19)
- Test 12–19 (Council-on-Workflow) pass against the implementation
- Test 20 (plan scope) pass against the implementation
- Test 21 (from-retro scope) pass against the implementation
- Test 22 (blind-review scope) pass against the implementation
- Report no-overwrite (WP 1-14): report + sidecar never overwritten via `cmd_report_path`; `-<N>` only on collision; finalize reserves atomically; `--report-out` exact; Test 23
- M14 per-AC split (WP 1-14): `m14-ac-split.sh`; `plan.claims[]` consumed verbatim on both paths; exit 8 fail-closed; non-M14 plan unchanged; Tests 24–25
- Spawn concurrency cap (CDT-573): opt-in `--concurrency N` / `COUNCIL_CONCURRENCY` / Model map `concurrency`; unbounded default; batch-synchronous waves; queueing is not CDV-199; report FM `concurrency:`; Test 26
- Forward claim (CDT-589-C4): plan-scope `[forward] ` prefix; RAW_ARTIFACTS addendum; judge rule + finalize guard; Test 27
- waves[] mechanical cap (CDT-594): `plan.waves[]` + `plan.waves_pending` on the plan; `engine.sh waves` post-Phase-1 and blind emitters; wave-plan enforcement at the Phase 2 / Phase 2.5 fences and the two gated council sites; six prose-enforced sites named with a follow-up record; Phase-2-only finalize count check; no new report frontmatter key; Test 28

---

## Acceptance criteria

Format and rules: SPEC-033 M14(g) and M14(h).

### CDT-573

- **AC1.** Default (flag unset, env unset or empty-string, map key absent or empty): one wave as today; no contract line; spawn-fence prose byte-identical. Report frontmatter is the carve-out: it gains `concurrency: unbounded` on both Task and Workflow paths.
  Verify: bash skills/council/test-concurrency.sh
- **AC2.** Cap X set: every enumerated wave of ≥ 2 intended spawns runs ceil(W/X) batches of ≤ X; spawn a batch, await all returns, then the next batch; final batch MAY be partial; a wave of ≤ X stays one batch. Enumerated waves: council Phase 2, Phase 2.5, Phase 3 specialist, Phase 4 pair, Phase 5 judge parts; --blind path; /review-and-commit investigators; /bug-hunt S1/S2; /debug ticket refuters; /orchestrate council gates only (not the IC DAG). /kickoff Step 2 finder fan-out is out of this ticket.
  Verify: bash skills/council/test-parity-fixtures.sh
- **AC3.** Nothing drops. Completed spawn count equals intended count. Batching MUST NOT emit `self-verified — refuters unavailable` or set `verification_mode: self-verified`.
  Verify: bash skills/council/test-concurrency.sh
- **AC4.** Resolution: flag > COUNCIL_CONCURRENCY > Model map local > repo > global. Absent everywhere = unbounded. Empty map value = unbounded. Empty-string env = unset (not invalid).
  Verify: bash skills/model-map/concurrency-test.sh
- **AC5.** Flag with non-integer, < 1, or missing arg → exit 64 + usage at preflight, zero side effects before any spawn. Invalid stored map value → `resolve-model.sh --concurrency` exits 64 + stderr; invokers treat 64 as preflight failure, never silent unbounded. No upper ceiling. Named-roster `resolve-model.sh <agent>` MUST still exit 0 when the stored cap is invalid.
  Verify: bash skills/council/test-concurrency.sh
- **AC6.** Model map: top-level integer `concurrency`; `write-model.sh set-concurrency` / `unset-concurrency` write the LOCAL layer only; `/setup models` grammar grows both; `list` shows the cap; a layer with the new key still resolves `agents` (forward-compat; extra top-level keys ignored).
  Verify: bash skills/model-map/write-model-test.sh
- **AC7.** Report frontmatter carries `concurrency: <N>` or `concurrency: unbounded` in the canonical templates (no synthetic prepend). MUST: council + --blind + /review-and-commit. /bug-hunt stages 1–2 report and /debug ticket report already have YAML frontmatter and MUST carry the same key.
  Verify: bash skills/council/test-template-vars.sh
- **AC8.** Prompt contract line, grep-identical at every site, appended once when set: `Spawn contract: at most <N> spawns in flight — spawn a batch, await all returns, then the next batch. Never exceed.` Unset: no line; canonical spawn-fence unchanged.
  Verify: bash skills/council/test-concurrency.sh
- **AC9.** Task/Workflow parity: `skills/council/test-parity-fixtures.sh` asserts identical batch partitioning on the Task contract path vs `workflow.js` chunking at unbounded and at cap=2, covering all three `workflow.js` `parallel()` sites (investigation, cross-review, prosecutor/advocate).
  Verify: bash skills/council/test-parity-fixtures.sh
- **AC10.** CHANGELOG.md has a `### v1.27.21` section; `.claude-plugin/plugin.json` `"version"` is `1.27.21`; the diff adds no `commands/*.md`; docs note that N concurrent runs can total N×X in flight (per-run, not machine-wide).
  Verify: bash skills/council/test-concurrency.sh
- **AC11.** [process] QA MUST NOT hard-FAIL a Task-path run on observed in-flight spawn counts. Task-path evidence is the contract line, static tests, and observed wave notes.
- **AC12.** `/doctor` check `models.map` validates the `concurrency` key and is WARN-never-FAIL (never FAIL, never silent skip of a present bad value).
  Verify: bash skills/doctor/test.sh

### CDT-589-C4

- **AC1.** Plan-scope claim extraction tags a claim that asserts work the plan's own task graph schedules as a Forward claim: the claim text starts with the literal prefix `[forward] ` (left bracket, `forward`, right bracket, space). No schema field; the record stays `{claim, source_locator, claim_type}`. A plan with no parsable task graph emits no tagged claims. Tagging is extractor judgment; the engine keys on the prefix; a missed tag is old behavior (fail-closed). No bash classifier.
  Verify: bash skills/council/test-plan-locator.sh
- **AC2.** Claims about existing state, including present-tense negatives, and claims about files the task graph does not schedule, stay untagged and fully refutable.
  Verify: bash skills/council/test-plan-locator.sh
- **AC3.** Investigators MUST NOT treat absence of the described code in current bytes as contradiction for a `[forward]` claim. The prohibition is a named seam: `skills/council/forward-claim-addendum.txt` appended to per-claim `{{RAW_ARTIFACTS}}` when `scope==plan` and the claim text starts with `[forward] `. It is not present in `investigator.md` and is not present in any untagged-claim rendered prompt. Untagged runs render byte-identical to today. No new flavor file, no new preset.
  Verify: bash skills/council/test-non-m14-plan.sh
- **AC4.** The prefix survives Phase 2.5 `{{CLAIM_TEXT}}`, Phase 4 grouping (still by `claim_id`), and Phase 5 `{{ORIGINAL_CLAIMS}}`. Finalize claim-label matching is `claim_id` first, then text-equality with `[forward] ` optional on either side. `planClaimLine` accepts prefixed text.
  Verify: bash skills/council/test-plan-locator.sh
- **AC5.** Judge rule: a refutation of a `[forward]` claim whose sole basis is pre-implementation bytes is inadmissible; the verdict comes from plan-internal evidence. Engine guard: in `scope==plan`, a final `CONTRADICTED` or `FABRICATED` on a `[forward]`-prefixed claim is rewritten to `UNVERIFIED` at confidence ≤ 79 and named in the Audit Trail with a line starting `forward-claim-guard:`. The re-emitted verdict MUST NOT trip the Step 6c halt list. The guard keys only on prefix + `scope==plan` + those two taxonomy terms; it does not re-derive task-graph membership.
  Verify: bash skills/council/test-finalize-claim-ids.sh
- **AC6.** The rule is plan-scope only. Diff-mode, the orchestrate Step 8/9 per-task council (task gate), M14 ship-gate, transcript-slice scope, `--from-retro`, and `--blind` do not gain the tag, the addendum, or the guard. `m14-ac-split.sh` claims never carry `[forward] `; the per-AC split path fails closed as today. Task path and `--workflow` path share the same semantics.
  Verify: bash skills/council/test-non-m14-plan.sh
- **AC7.** Fixture matrix (engine-side, never LLM-live): (a) tagged claim refuted on absence in a scheduled file → not `CONTRADICTED`, guard fires, named in Audit Trail; (b) same claim untagged → old `CONTRADICTED` path fires; (c) same text as an M14 ship-gate claim → unchanged; (d) tagged claim + `CONTRADICTED` still hits the prefix-only guard (backstop over-inclusive; judge is the admissible-refutation layer); (e) XYZ-434-shaped replay → no blocking verdict (`CONTRADICTED`/`FABRICATED` or `UNVERIFIED` ≥ 80) on tagged claims.
  Verify: bash skills/council/test-forward-claim.sh
- **AC8.** The council report shows the tag on claim headings. Every discarded refutation is named in the Audit Trail. `finalize-meta.json` `struck_count` and struck lines reflect the guard.
  Verify: bash skills/council/test-finalize-claim-ids.sh
- **AC9.** No new council phase, spawn, or claim-budget consumption. `check-template-vars.sh`, `test-verify-prompts.sh`, and `test-prompt-checkbox-rule.sh` pass. `investigator.md` is not edited (it carries neither the `[forward] ` tag nor the addendum body).
  Verify: bash skills/council/test-verify-prompts.sh
- **AC10.** This spec states the Forward claim rule under Phase 1, Phase 2, Phase 2.5, Phase 5, Phase 6, and Scope Exclusions. Mechanical prefix keying is intentional: a missed tag is old behavior (fail-closed); no one builds a bash classifier. SPEC-033 points at the Step 6c halt list's post-finalize timing. CONTEXT.md write-back of the term is an epic-level obligation, not this ticket's diff.
  Verify: bash skills/council/test-plan-locator.sh

### CDT-594

- **AC1.** When the Spawn concurrency cap is set, `engine.sh preflight` emits `plan.waves[]`: an array of wave objects `{wave, batch, spawns[]}` with `wave ∈ phase2 | phase2.5 | phase3 | phase4 | blind`, `batch` a 1-based contiguous index inside its wave, and `spawns` a non-empty slot list. An unset cap emits no `waves` key, and the plan stays byte-identical to the CDT-573 shape.
  Verify: bash skills/council/test-concurrency.sh
- **AC2.** A slot is an index tuple and nothing else: `{slot, claim_index, claim_id, flavor, agent, model_pin_source}`. `slot` is the 0-based index inside its wave. `claim_index` and `claim_id` are `null` on `phase4` and `blind` slots. `model_pin_source ∈ map | tier-default | p2-literal` is a SPEC-042 rule name, never a resolved model string. No slot carries claim text, prompt text, or artifact bytes.
  Verify: bash skills/council/test-waves.sh
- **AC3.** Partition: a wave of W slots at cap X emits `ceil(W/X)` objects; every batch holds exactly X slots except the last, which MAY be partial; `W ≤ X` emits one object; batches are contiguous slices of the slot list in claim-major, then `plan.flavors`, order, and the slot total equals the intended spawn count. The emitters are deterministic: the same plan file plus the same claims file emit byte-identical `waves[]`, with no LLM call and no clock read.
  Verify: bash skills/council/test-waves.sh
- **AC4.** Preflight emits every wave it can know without an LLM: `phase2` when the claim set is known (non-empty M14 `plan.claims[]`, a single pasted claim, or `--from-retro`), `phase4` with exactly 2 slots when Phase 4 runs, and `phase3` with one specialist slot at `agent: null` when Phase 3 runs. A skipped phase emits no wave object for it.
  Verify: bash skills/council/test-waves.sh
- **AC5.** A scope whose claims come from Phase 1 (transcript-slice, plan, diff) carries `plan.waves_pending: ["phase2","phase2.5"]` and no slot for those waves at preflight. A fence for a pending wave calls the emitter before it spawns and invents no batching of its own.
  Verify: bash skills/council/test-waves.sh
- **AC6.** `engine.sh waves --plan-file <p> --claims-file <c>` reads the cap from `plan.concurrency` only, reads claim records from the JSON-array path argument, emits `phase2` (claims × `plan.flavors`) and `phase2.5`, merges them into the plan file through tmp + rename, prints the wave objects on stdout, and drops each emitted name from `plan.waves_pending`. It resolves no cap layer of its own.
  Verify: bash skills/council/test-waves.sh
- **AC7.** The emitter fails closed with exit 64, stderr, and a byte-unchanged plan file on: a missing plan file, an unreadable plan file, a plan with no `concurrency`, a missing claims file, an unreadable claims file, a claims file that is not a JSON array, and an empty claims array.
  Verify: bash skills/council/test-waves.sh
- **AC8.** The `phase2.5` wave comes from the same inputs: a claim group of ≥ 3 investigator bundles contributes one cross-reviewer slot per bundle, a group below 3 contributes none, and the wave total is the sum over qualifying groups.
  Verify: bash skills/council/test-waves.sh
- **AC9.** `engine.sh waves --blind --teams N --lenses L1,L2,...` emits the `N + M` reviewer slots (`U1..UN`, `L-<lens>`) as one wave, taking its cap from `skills/model-map/resolve-concurrency.sh` — the one merge helper — and preflight stays off the blind path.
  Verify: bash skills/council/test-waves.sh
- **AC10.** An M14 split plan of 14 claims × 2 flavors at cap 4 emits 7 `phase2` objects of exactly 4 slots each, in `plan.claims[]` order, with `claim_id` set on every slot. That is the C1 incident fixture (28 Phase 2 spawns pre-fired against cap 4).
  Verify: bash skills/council/test-waves.sh
- **AC11.** The Phase 2 investigator fence and the Phase 2.5 cross-reviewer fence iterate their wave in batch order: spawn exactly the slots of batch k in one message, await every return, then run batch k+1. Neither fence counts, slices, or enumerates the fleet itself, and neither re-resolves the cap. A batch never reads sibling-batch output.
  Verify: bash skills/council/test-concurrency.sh
- **AC12.** The two gated council sites — `skills/autopilot/ship-gate-council.md` and `skills/orchestrate/steps/08-execute.md` — state wave-plan enforcement for the council run each drives, keep the `--concurrency` pass-through byte-unchanged, and re-derive nothing. The `Spawn @<agent>` IC DAG fence carries no cap flag, no batching instruction, and no contract line.
  Verify: bash skills/orchestrate/router-static-test.sh
- **AC13.** One carrier: every site reads the partition from `plan.waves[]` and the cap from `plan.concurrency`. No site re-reads `--concurrency`, `COUNCIL_CONCURRENCY`, or a Model map layer. The CDT-573 contract line keeps its single copy in `skills/council/spawn-contract.md` and stays grep-identical at every fence.
  Verify: bash skills/council/test-concurrency.sh
- **AC14.** The six prose-enforced sites are named here, keep the contract line, and read no `waves[]`: the Phase 3 classifier + specialist wave, the Phase 4 pair, the Phase 5 judge-parts wave, the `--blind` teams + lenses wave, `/bug-hunt` S1/S2, and the `/debug ticket` refuter wave. `skills/council/spawn-contract.md` § Scope states the enforcement tier of every site and names the follow-up record `wave-plan-enforcement-for-the-six-prose-enforced-s`.
  Verify: bash skills/council/test-concurrency.sh
- **AC15.** [process] The Workflow path keeps `chunkedParallel` in `skills/council/workflow.js` and gains no `waves[]` consumer. Task/Workflow partition parity is asserted transitively, not by one fixture over the emitted `phase2` plan. `skills/council/test-waves.sh` pins the `waves_partition` slice rule in `skills/council/engine-waves.sh` and pins that `workflow.js` reads no `waves[]`. `skills/lib/chunked-parallel-test.sh` pins the `ceil(W/n)` rule in the shared helper. `skills/council/test-parity-fixtures.sh` asserts, at unbounded and at cap 2, that the partition the JS path observes equals the Task-contract model at all three `parallel()` sites.
- **AC16.** [process] QA MUST NOT hard-FAIL a wave-plan-enforced Task-path run on an observed in-flight spawn count. The gate evidence is the emitted `waves[]`, the batch-synchronous fence text, and the static suites named in this subsection.
- **AC17.** [process] The suites named on the `Verify:` lines in this subsection, plus the repo suite runner, run green on the branch, and the new suite is discovered by the runner rather than quarantined.
- **AC18.** Finalize runs the Phase-2-only count check: with a `phase2` wave present it compares, per claim group, the intended investigator slot count against the bundles that carry that claim. A shortfall with `verification_mode: full` exits 7 and names the claim ids on stderr. A shortfall the caller declares through `--verification-mode self-verified` proceeds and writes an Audit Trail line starting `phase2-wave-shortfall:`. An equal count writes no line. A plan with no `phase2` wave is not checked, and no wave other than Phase 2 is counted. The report templates gain no frontmatter key.
  Verify: bash skills/council/test-waves.sh

### CDT-607

- **A.** The per-host note under the Spawn concurrency cap fan-out records mechanical host-ceiling enforcement on this host: `~/.grok/hooks/spawn-tripwire.json` wires a `PreToolUse` gate on `spawn_subagent` (matcher) plus `SubagentStart`/`SubagentStop` counters, and `~/.claude/hooks/spawn-tripwire.sh` implements them — a flock-guarded per-host ledger at `~/.grok/hooks/.spawn-count` (one `epoch|sessionId|subagentType` line per in-flight spawn), deny at 4 in flight (env-overridable), 6-hour TTL self-heal pruned under the lock on every read, and fail-open on every error path (empty stdin, missing state, corrupt lines, jq unreachable) so the tripwire can never block a spawn because it is broken. The "no host-ceiling API" statement stays true for the plugin contract and names the tripwire as the host-side backstop, with the config half (`subagents.max_concurrent` + `limit_behavior = "queue"`) cited as already active. The note also records the liveness prune: on every read taken under the lock the script drops a row whose parent session transcript under `$SPAWN_TRIPWIRE_SESSIONS_DIR` (`<enc-cwd>/<sessionId>/events.jsonl`, with the session-directory mtime as the fallback) is absent or quiet past `SPAWN_TRIPWIRE_IDLE_SECONDS` (default 1800 s), keeps the row when liveness is unknown, runs one probe per distinct `sessionId`, and leaves the 6-hour TTL as the backstop.
  Verify: bash skills/docs-drift/test.sh
- **B.** [process] The tripwire self-heals and self-tests: the script's `self-test` mode exercises deny-on-5th, the TTL prune boundary, the fail-open matrix, and real-ledger isolation (it never writes the real ledger) against a state-dir override, and exits nonzero on any failure; the docs bullet names both host paths, the cap, fail-open, and the TTL so a future host can re-derive the wiring from the map alone.

### CDT-721-C2

- **A.** The CDT-607 per-host note gains the liveness prune: on every read taken under the lock, `~/.claude/hooks/spawn-tripwire.sh` drops a ledger row whose parent session is dead, not only one past the TTL. The liveness source is the host session transcript `SPAWN_TRIPWIRE_SESSIONS_DIR/<urlencoded-cwd>/<sessionId>/events.jsonl` (root default `~/.grok/sessions`), judged by its mtime, with the session-dir mtime as the fallback when the transcript is absent. A session is dead when its directory is absent, or when its transcript is quiet past `SPAWN_TRIPWIRE_IDLE_SECONDS` (default 1800). One directory probe runs per distinct `sessionId`, never per row, and the 6-hour TTL stays the backstop. This is the cure for the Chief-routed leak: those sessions never fire `SubagentStop`, so their rows sat at the cap and denied every spawn on the host for hours.
  Verify: bash skills/docs-drift/test.sh
- **B.** [process] The prune is fail-keep, never fail-deny. An unreadable sessions root, a failed probe, an unreadable mtime, a future-dated transcript, a non-numeric idle bound, or an empty `sessionId` is liveness-unknown, and the row is kept. Every prune-path error exits the gate in silence (exit 0), so the prune cannot itself produce a deny; a kept row degrades to CDT-607 behavior and dies at the TTL. The deny path is unchanged: `jq` present, a healthy read, and a count at the cap.
- **C.** [process] The suite is the hook's `self-test` mode (`bash ~/.claude/hooks/spawn-tripwire.sh self-test`), because the deliverable is host machinery and not a repo file (CDT-607 scope). It gains: the dead-row prune on a gate read with the live sibling row surviving inside the TTL window, every row of one dead `sessionId` dropped, the session-dir-mtime fallback, the idle-bound knob honored, 4 dead rows at the cap as a silent allow (the leak reproduction), and a missing sessions root as keep-with-the-cap-enforced. Every case runs against an isolated sessions root, and the real ledger stays hashed before and after. The bash/coreutils/flock/jq/sed-only rule is unchanged.

### CDT-741

- **A.** The tripwire captures what the host really sends on `SubagentStop`. When a capture marker (`$STATE_DIR/.spawn-capture`) exists, every `SubagentStop` run appends its raw stdin JSON as one line to `$STATE_DIR/.spawn-count.stop-events.log` (append-only, size-capped), and no capture write can change the release, the gate decision, or the exit code; the marker's absence is the default. Static scope facts this scoping pass verified without a live event: the host doc states `SubagentStop` "fires once, in the subagent" and carries `subagentType`; a live observation (2026-12-11) showed a `SubagentStart` row keyed by the PARENT session id (`1797029361|01a26744-…|dev-team-edge:tech-lead`) while its subagent ran; and the CDT-731 council run left 16 `general-purpose` rows for one live parent while `gate` answered `deny: 16 in flight >= 4` — so `stop` never matched the rows' key. Whether `SubagentStop` fires at all for these subagents, and whether its `sessionId` names the parent or the child, is NOT statically provable: the implementation MUST record one real payload here before it lands the keying rule of AC-B, or keep the conservative hook-release shape and let AC-C release the rows.
  Implementation status (2026-12-11, LIVE): the switch is landed and `self-test`
  covers on/off and the size cap. The capture ran on this host (marker
  `~/.grok/hooks/.spawn-capture`, log `~/.grok/hooks/.spawn-count.stop-events.log`,
  3 real events) and answers both open questions. `SubagentStop` fires for spawned
  subagents. Its `sessionId` names the SUBAGENT's own session id, never the
  parent's — that is the CDT-731 root cause: the release never matched a
  parent-keyed row. Payload field set, with snake_case duplicates of most keys:
  `hookEventName` (raw spelling `subagent_stop`), `sessionId`/`session_id`,
  `subagentId` (equal to `sessionId`, unique per subagent), `subagentType`, `cwd`,
  `workspaceRoot`, `timestamp`, `transcriptPath`, `promptId`, `permissionMode`,
  `phase`, `stopHookActive`, `lastAssistantMessage`. One logged line, summarized:
  `{"hookEventName":"subagent_stop","sessionId":"01a2676f-…","subagentId":"01a2676f-…","subagentType":"general-purpose","phase":"gate","stopHookActive":false,"timestamp":"2026-12-11T23:28:04Z",…}`.
  The marker stays in place after the capture; removal is a wrap decision.
- **B.** `stop` releases exactly the rows its event identifies — never a sibling's row. The payload's own fields decide: a stop event that names the parent session id AND a `subagentType` releases one row of that (session, type) pair, oldest first — spawns and stops are 1:1 per subagent, so one row per event keeps the count exact regardless of finish order; a stop event whose ids match no row is a silent no-op; the Chief's release path (CDT-721-C1: `stop` called with the parent session id and no `subagentType`) still drops every row of that session. If AC-A's live payload names the finished subagent uniquely (a child session id or subagent id), `start` records that id as a fourth ledger field and `stop` matches the exact row instead of the type-FIFO rule.
  Implementation status (2026-12-11, LIVE): landed and live-verified. The captured
  payload names the subagent (`sessionId` = its own session id, `subagentId` equal
  to it), so the exact-row match on the fourth field is the production release
  path: `start` records the field from the `SubagentStart` payload and the stop
  event releases exactly its own row. The (session, type) pair rule stays as the
  fallback for a payload with no id and for rows written before the field existed,
  and an id that names no row falls back to it. Under the live payload that
  fallback cannot match a parent-keyed row — the event's `sessionId` is the
  child's id, not the parent's — so for a row written before the fourth field
  existed the stop is a conservative no-op, and the row leaves on the next
  registry prune (AC-C) or at the TTL. A typeless `stop` (the Chief's path) and `--release-all` keep the
  release-all form; the mode-less event dispatch also accepts the raw host
  spellings `subagent_start`, `subagent_stop`, `pre_tool_use`.
- **C.** The gate's read releases finished subagents of a LIVE parent, per subagent and not per parent: under the same lock, the read consults the host's per-subagent registry `$SPAWN_TRIPWIRE_SESSIONS_DIR/<urlencoded-parent-cwd>/<parentSessionId>/subagents/<subagentId>/meta.json` (observed on this host: one file per spawn with `subagent_id`, `parent_session_id`, `child_session_id`, `subagent_type`, `status`, `completed_at` — written by the host, no hook involvement) and drops rows beyond the registry's count of still-running subagents of that row's (session, type) pair, so a subagent with a terminal `status` stops consuming a slot whether or not its `SubagentStop` ever fired or matched. Fail-keep is unchanged (CDT-721-C2 B): a registry that is absent, unreadable, schema-drifted, or mid-spawn (no entry yet for a just-started subagent) keeps the row; the CDT-721-C2 parent-deadness prune and the 6-hour TTL stay as the backstops; a prune error never produces a deny.
  Implementation status (2026-12-11, LIVE): landed and live-verified — see the
  registry proof in AC-D. The drop needs a positive registry fact (that many
  terminal entries of the same (session, type) pair), which is the fail-keep form
  of "keep the still-running count".
- **D.** [process] The suite is the hook's `self-test` mode (`bash ~/.claude/hooks/spawn-tripwire.sh self-test`), because the deliverable is host machinery and not a repo file (CDT-607 scope). It gains: five sequential start/stop cycles under one parent leaving at most one live row at every read (the issue's 5-subagent shape, simulated — the suite never spawns real subagents and never writes the real ledger), the type-FIFO one-row-per-stop rule, the live-parent registry prune (a finished subagent of a live parent releases; a running one keeps its row), the capture on/off switch, and the unchanged Chief release path. The one-time live proof — one real spawned subagent whose finish releases its row by the next gate read, recorded together with the AC-A payload — runs on this host during implementation and lands in this subsection; it is not a repeatable suite. The host-tool-map note (docs/host-tool-map.md § Spawn concurrency cap) and this subsection state the registry path, the stop decision table, and the capture switch, so a future host re-derives the wiring from the map alone.
  Live proof (2026-12-11, implementation pass): the live ledger held two rows of
  the parent `01a26744-e78a-7b72-a68e-5f5a244c7758` — `dev-team-edge:tech-lead`
  (finished) and `dev-team-edge:ic4` (running) — and the host registry recorded
  `completed` for the first, `running` for the second, with the parent
  transcript 10 minutes old (AC-C). The next gate read released the finished row,
  kept the running row, and denied nothing; repeated reads left the count at 1.
  Hook-release proof, same host and parent (AC-A/AC-B): `SubagentStart` rows
  carried the fourth field mid-flight
  (`1797031669|01a26744-…|general-purpose|01a2676f-…`), and each of 3 sequential
  probe subagents released exactly its own row on its `subagent_stop` event,
  leaving the ledger empty every time; the 3 payloads are the capture log. The
  `self-test` suite (44 cases, 0 failures) stays the repeatable half.

### CDT-602

- **A.** Finalize self-heals known judge-output shape defects before render through `skills/council/verify-judge-shape.sh`, wired into the finalize chain after `normalize_judge_shape`: S1 duplicate top-level `"verdicts"` keys keep the LAST key's content (the CDT-614 c4 class — a string-aware brace walk that fails closed, exit 7, when the structure is ambiguous); S2 a stray-headed `evidence_blob` is rebuilt as the longest line-boundary suffix that is a byte-exact substring of EXACTLY ONE bundle (zero or multiple matches leave the record untouched for the existing CDT-574 strike rule); S3 a dropped `[AC-<id>] ` claim prefix is re-attached from the plan's claim text (unmatched free-text claims are left alone). Unhealable defects route to the strike channel (`--strikes-file`, merged into the audit-trail strikes append-only), and every BASE finalize golden stays byte-identical through the wiring.
  Verify: bash skills/council/test-verify-judge-shape.sh
- **B.** Hand-rendered dispatches verify before spawning: every investigator/judge prompt rendered by hand is byte-compared against a re-render from the template+flavor+vardump by `skills/council/verify-verbatim-dispatch.sh` (exit 0 dispatch / 1 mismatch at a byte offset with context / 2 usage), matching `workflow.js loadPrompt` semantics single-sourced there; a mismatch means re-render from scratch — bounded at 2 attempts, then the degraded path. Workflow-path runs are exempt (the render is already deterministic code). The three CDT-614 defect classes (doubled verdicts key, stray blob head, dropped claim prefix) each carry a named fixture.
  Verify: bash skills/council/test-verify-verbatim-dispatch.sh
- **C.** [process] The two verifiers are bash/awk/jq/sed only (no interpreter invocation in deliverable code), both suites auto-discover (`bash tools/run-all-tests.sh` exits 0 — 207 suites green with them), the dispatch mandate lands in the operational copy (`skills/council/phases-0-2.md` § Phase 2 + `skills/council/phases-4-5.md` § Phase 5) and the M14 section cross-references both scripts, and the release lands as a patch fold (`### v2.1.18` + the version pair) whose notes state the self-heal + verify contract. The Phase 2.5/3/4 dispatch renders stay unverified (recorded scope exclusion).

### CDT-605

- **A.** The strict CDT-537 token-coverage audit runs **before the first judge part spawns**, not after the wave: `engine.sh span-audit --claims C --bundles B [--head SHA]` over the run's claims and bundles, backed by `skills/council/verify-span-coverage.sh`. For every claim carrying a `verify` command it checks the four facts mechanically — the Step-1 quote bundle exists at the claim's source locator; every backtick span, `path:N`, `Case N` and `AC X` token of that quote has a line in an admissible bundle other than the quote bundle (the `/`-or-`.` path-part guard keeps `host:12` and `v2:1` from counting as locators); a bundle naming a sha unrelated to the audited HEAD is inadmissible for coverage (the CDT-589 C5 rule); an elision line (`...`, `[...]`, `…`) is uncovered work. Exit 0 spawns the wave; exit 8 names the uncovered records (`claim_id`, `ac_id`, `token_class`, `token`) so the orchestrator routes those claims back to re-collection — the retrofit cycle that cost C5 three waves and C1 regate three waves is bounded to one re-collection per claim; exit 64 is argv/unusable input. The false-covered trap is closed: a token-extraction failure exits 64, never a bare "covered". Verify-null claims are out of scope, and the audit MUST NOT edit the judge caps (the SKILL stages stay the operational copy).
  Verify: bash skills/council/test-verify-span-coverage.sh
- **B.** The audit is wired into BOTH run paths: the Workflow path calls `runEngine('span-audit',…)` after the Phase-4 briefs and before the judge parts and propagates a non-zero engine exit fail-closed (bundle data is LLM-produced — the Workflow-path exemption of CDT-602's prompt verifier does NOT apply here); the hand-run path's Phase-5 fence orders `m14-check` FIRST (case-11 HEAD rationale), then `span-audit`, and refuses to spawn judges on rc 8.
  Verify: bash skills/council/test-workflow-static.sh
- **C.** [process] The verifier is bash/awk/jq/sed only (no interpreter invocation in deliverable code), the suite's four `SPAN_CHECK_*` bite checks each falsify their own cap (a seam switched off makes its own fixture pass), the golden suite auto-discovers (`bash tools/run-all-tests.sh` exits 0 — 208 suites green with it), the audit rides BOTH operational copies (`skills/council/phases-4-5.md` § Phase 5 fence + the M14 cross-ref in `phases-6-7.md`), SPEC-013 § Output Shapes gains the MUST bullet, and the release lands as a patch fold (`### v2.1.19` + the version pair) whose notes state the pre-judge audit contract and the bounded re-collection it buys.

### CDT-606

- **A.** `skills/council/assemble-evidence.sh` is the canonical finalize-input assembly CLI (subprocess only, bash/awk/jq/sed). `bank --output F --claim cN --out F [--salvage]` extracts the LAST full-line strict JSON object from a subagent output (`.output`), validates the investigator shape (`evidence_bundles[]` with `tool_use_id`/`raw_blob`/`reproducible_command`/`file_line` strings), sets `claim_id`, writes atomically; a truncated final message is recoverable only through `--salvage` (documented closing-suffix attempts, stderr notice), never silently. `ndjson-append --pool F --bundles F --claim cN` appends one validated JSON-object line per bundle — a non-conforming line refuses the WHOLE append and the pool stays byte-identical (the bare-strings append class, 68 records). `blob-copy --bundles F --claim cN --judge F --out F [--claim-text S]` selects the verdict's first `evidence_blob` that is a byte-exact substring of a raw_blob in the claim's pool (jq string index; byte-exact `jq -j` write — the `jq -r` trailing-newline class) and emits the verdict record atomically. Every verb: temp+mv writes; a validation failure never modifies the target; a write target resolving to a file being read exits 64 (the redirect-onto-slurpfile-source class); no `--argfile` (jq 1.8.2 removal). Exit classes: 0 ok · 1 validation failure · 64 argv/unusable.
  Verify: bash skills/council/test-assemble-evidence.sh
- **B.** The pre-finalize assertion is a verb, not a step the orchestrator writes: `verdict-check --bundles F --judge F [--judge F ...]` fails (exit 1) with one `FAIL claim=<id> verdict=<i> blob=<j>` line per non-substring blob and passes (exit 0) when every verdict `evidence_blob` is a byte-exact substring of a `raw_blob` in its own claim's pool — the splice class (a blob assembled from two bundles, the C5 c0/c6/c13 record) fails per-claim before finalize, never as a post-hoc engine strike surprise. The mandate is operational in BOTH gate runbooks: `skills/council/phases-4-5.md` § Phase 5 (assembly mandate + verb contract + verdict-check ordering before `engine.sh finalize`) and `skills/autopilot/ship-gate-council.md` § 4 (the same mandate at the ship gate); ad-hoc jq/awk assembly of finalize inputs is banned at both. The Workflow path assembles inside `workflow.js` (deterministic code) and is exempt; the mandate governs hand-run assembly (recorded scope).
  Verify: bash skills/council/test-assemble-evidence.sh

### CDT-818

- **AC1.** Plan-scope claim extraction classifies every claim as current-state (asserts code as it exists now) or target-state (asserts code as the plan's own scheduled work leaves it). The classification reuses the Forward-claim seam: a target-state claim IS the `[forward] `-prefixed claim. No second tag vocabulary, no schema field, no bash classifier; a missed classification is old fail-closed behavior (the claim audits fully against current bytes at plan-approve). The extractor prompt states the classification; the `forward-claim-addendum.txt` seam and its render rules are unchanged in shape.
  Verify: bash skills/council/test-deferred-claims.sh
- **AC2.** At plan-approve, a target-state claim is not audited against pre-fix code: finalize records it as DEFERRED, naming the ship-gate check that will verify it in the report and the Audit Trail. This replaces the forward-claim guard's cap-79 `UNVERIFIED` rewrite (the fail-open dead end — nothing re-audited the claim later). DEFERRED never trips the Step 6c BC1 halt list and never blocks plan-approve. The `.finalize-meta.json` sidecar carries the deferred set as `deferred_claims[]` (`claim_id`, claim text, ship-gate check) so the ship gate can consume it. The judge's frozen taxonomy is untouched — DEFERRED is a finalize-layer value in plan scope only.
  Verify: bash skills/council/test-deferred-claims.sh
- **AC3.** At the ship gate, every DEFERRED claim recorded at plan-approve is audited against the implemented diff (the branch's diff against the merge-base of the origin default branch and HEAD). A DEFERRED claim whose audit verdict is not VERIFIED — PARTIALLY_VERIFIED included — blocks ship exactly as a CONTRADICTED claim does today: `decision: halt`, `blocking_condition: 7`, `confidence: 0` through `skills/autopilot/ship-gate-verdict.sh`. The strict rule is the ticket's AC3 letter; no softening.
  Verify: bash skills/council/test-deferred-claims.sh
- **AC4.** A current-state claim that is CONTRADICTED still halts at plan-approve, unchanged. The S22 pre-ruling stays the escape hatch for a target-state claim whose classification was missed and which the plan gate CONTRADICTED on pre-fix bytes: the driver records the plan-approve card (approve, actor `claude-opus-driver`, decided_by `operator`, rationale "S22 pre-ruling in the ticket") and the ship gate audits that claim too — not VERIFIED blocks ship under AC3's rule. Card rules stay as ruled: a driver-sent correction carries actor `claude-opus-driver` / decided_by `operator`; an autopilot-passed gate stays decided_by `auto`; never `user`; no card ever carries decision `halt` (S23) — a ship approval is decision `merge`.
  Verify: bash skills/council/test-deferred-claims.sh
- **AC5.** Fixture matrix (engine-side, never LLM-live): a fixture plan with one current-state and one target-state claim — (a) the plan gate passes the target-state claim as DEFERRED and does not halt; (b) the plan gate still halts on a CONTRADICTED current-state claim; (c) the ship gate passes the DEFERRED claim when the diff makes it true; (d) the ship gate fails it (halt, blocking_condition 7) when the diff does not make it true. The CDT-589-C4 guard fixtures that pinned the cap-79 `UNVERIFIED` rewrite are updated to the DEFERRED contract.
  Verify: bash skills/council/test-deferred-claims.sh
- **AC6.** Scope: DEFERRED exists only in plan scope (the plan-approve council) and the ship-gate deferred-claim audit. Diff mode, the orchestrate per-task council (task gate), `m14-ac-split.sh` claims, transcript-slice scope, `--from-retro`, and `--blind` gain neither the verdict value nor the deferred-claim audit. The change lives only in `skills/council/` and `skills/autopilot/`; the judge's verdict taxonomy stays frozen.
- **AC7.** No new council phase, spawn, or claim-budget consumption. `test-forward-claim.sh`, `test-finalize-claim-ids.sh`, and `test-non-m14-plan.sh` pass after their guard-fixture updates, and the new suite auto-discovers (`bash tools/run-all-tests.sh` exits 0).
  Verify: bash skills/council/test-deferred-claims.sh
- **AC8.** Release lands as a patch fold only: `CHANGELOG.md` gains the new `### v…` section at the top and `.claude-plugin/plugin.json` `"version"` matches it; the release commit subject ends with `(CDT-818)`.

### CDT-917

- **AC1.** At plan-approve, `skills/council/prompts/plan-extractor.md` tags every claim that states what the code will do after the plan as a Forward claim (`[forward] ` prefix). A claim taken from the plan's own goal, fix, or acceptance text — the plan title line or a line under a goal/fix/plan/task-graph/acceptance heading — is forward by default, whether or not the plan carries a `Task Map` / `T1..Tn` graph; light-tier scoper plans with `## Plan` bullets or numbered fix steps are covered. A claim about existing code the plan relies on (assumption / current-state text) stays untagged. The `[forward] ` seam, addendum, and render rules are unchanged in shape; no second tag vocabulary and no schema field.
  Verify: bash skills/council/test-plan-forward-default.sh
- **AC2.** At plan-approve, finalize's safety net reclassifies an untagged unstruck `CONTRADICTED` claim as a Forward claim (verdict `DEFERRED`, `[forward] `-prefixed claim text, one `deferred_claims[]` entry, one `forward-claim-guard:` Audit Trail line) when both: (a) the claim's source_locator line is in the plan's goal/fix/acceptance text (title line or a goal/fix/plan/task-graph/acceptance heading); and (b) the judge's evidence quotes current bytes of a file the plan's own goal/fix/acceptance text names as a changed file (or a line that appears verbatim in the ticket Problem / plan before-state text supplied to the gate). The reclassified claim is a `[forward] ` claim and does not count toward the Step 6c BC1 halt list. A `CONTRADICTED` claim that fails (a) or (b) stands and still counts toward BC1. The judge's five-term taxonomy stays frozen; no second tag vocabulary.
  Verify: bash skills/council/test-plan-forward-default.sh
- **AC3.** Replay fixture (engine-side, never LLM-live): the CDT-915 and CDT-916 plan-approve reports (sanitized copies in `skills/council/fixtures/plan-forward-default/`; `.claude/council/` itself is never committed) replayed through the gate logic yield no BC1 halt, and claims c0 and c7 (CDT-915) and c3 (CDT-916) are carried as forward claims (`[forward] `-prefixed, `DEFERRED`, in `deferred_claims[]`, excluded from the BC1 halt count).
  Verify: bash skills/council/test-plan-forward-default.sh
- **AC4.** A real plan defect — an untagged `CONTRADICTED` claim about existing code the plan relies on (a file/section the plan does not set out to change), which is false — still halts at plan-approve (BC1: unstruck `CONTRADICTED` at confidence ≥ 80).
  Verify: bash skills/council/test-plan-forward-default.sh
- **AC5.** The ship gate stays strict: every forward claim recorded at plan-approve (tagged or safety-net reclassified) is re-audited against the implemented diff; a forward claim whose diff audit is not `VERIFIED` (`PARTIALLY_VERIFIED` included) halts as today (`decision: halt`, `blocking_condition: 7`, `confidence: 0`, `bump: null` through `skills/autopilot/ship-gate-verdict.sh`). Ship-gate verdict rules are otherwise unchanged.
  Verify: bash skills/council/test-plan-forward-default.sh
- **AC6.** Scope and suite: changes live in `skills/council/` (extractor prompt, finalize safety net, replay/gate helper), `skills/orchestrate/steps/06-design.md` (Step 6c BC1 counting wording), and this spec; no new council phase, spawn, or claim-budget consumer; `DEFERRED` stays a finalize-layer value in plan scope only. `test-forward-claim.sh`, `test-deferred-claims.sh`, `test-plan-locator.sh` (updated for the forward-by-default rule), the new suite, and `bash tools/run-all-tests.sh` exit 0.
  Verify: bash skills/council/test-plan-forward-default.sh
- **AC7.** Release lands as a patch fold: `CHANGELOG.md` gains the new `### v…` section at the top and `.claude-plugin/plugin.json` `"version"` (matching `package.json`) matches it; the release commit subject ends with `(CDT-917)`.

### CDT-852

- **A.** Case 3 HEAD admissibility in `skills/council/verify-span-coverage.sh` accepts a hex token only when the character immediately before it and the character immediately after it on the raw_blob line are each neither an ASCII letter nor an ASCII digit (line start and line end count as boundaries), matched case-insensitively. Token lengths stay 7 and 40 hex characters. A bundle whose raw_blob quotes prose containing the word `succeeded` (all-hex run `cceeded` embedded in a word) is admissible: no `cceeded` token is extracted and the all-covered fixture with that bundle exits 0.
  Verify: bash skills/council/test-verify-span-coverage.sh
- **B.** Delimited 7-character and 40-character hex tokens are still checked against the audited HEAD: a bundle naming a wrong 7-hex sha, a wrong 40-hex sha, or a boundary-delimited 7-hex sha in prose (e.g. `fixed in 44d7b1d`) is inadmissible — exit 8, a `span-audit: case 3:` stderr line naming the sha, and a HEAD record in the uncovered JSON. A bundle naming the audited HEAD (full sha, or a 7-hex prefix of the audited `--head`) passes.
  Verify: bash skills/council/test-verify-span-coverage.sh
- **C.** Scope and regression: the change touches case 3 only in `skills/council/verify-span-coverage.sh` and adds the fixtures to `skills/council/test-verify-span-coverage.sh`; cases 1, 2 and 4 are unchanged, and the existing stale-HEAD fixture and `SPAN_CHECK_HEAD` bite check still behave as before.
  Verify: bash skills/council/test-verify-span-coverage.sh
- **D.** Release lands as a patch fold: `CHANGELOG.md` gains a new `### v…` section at the top, `.claude-plugin/plugin.json` `"version"` matches `package.json` and the heading, and the release commit subject ends with `(CDT-852)`.

---

## Version History

| Date | Change |
|------|--------|
| 2026-12-25 | CDT-917 scoped (light): at plan-approve the security council still halted on target-state claims that missed the `[forward] ` tag because the extractor's tagging rule required a parsable `Task Map`/`T1..Tn` graph, which light-tier scoper plans do not carry (CDT-915 c0/c7, CDT-916 c3). `### CDT-917` ACs: the extractor tags every post-fix behaviour claim forward by default, including claims from the plan's own goal/fix/acceptance text (AC1); a finalize safety net reclassifies an untagged CONTRADICTED claim as forward when its source is the plan's forward text and the judge quotes current bytes of a plan-changed file or ticket Problem/before-state text, excluding it from the Step 6c BC1 halt list (AC2); replay of the CDT-915 and CDT-916 plan reports yields no BC1 halt with c0/c7/c3 carried as forward claims (AC3); a real plan defect about existing code still halts (AC4); the ship gate stays strict and re-audits every forward claim against the diff (AC5); scope/suite carry-through (AC6); patch release fold (AC7). Status stays ACTIVE. |
| 2026-12-13 | CDT-818 scoped (light): at plan-approve the council audited the plan's target-state claims ("board.go carries shippedNow into the state word") against pre-fix code, so a CONTRADICTED verdict was expected by construction and halted the run (CDT-807: five claims after 3.75 h; CDT-812: three claims ~7 h, each needing a manual operator override). The forward-claim guard's cap-79 `UNVERIFIED` rewrite was a fail-open dead end — nothing re-audited the claim later, and a missed `[forward] ` tag stayed fail-closed straight into the Step 6c BC1 halt list. `### CDT-818` ACs: the extractor classifies claims current-state vs target-state via the existing `[forward] ` seam (AC1), finalize records a target-state claim DEFERRED with its ship-gate check instead of the cap-79 rewrite (AC2), the ship gate audits every DEFERRED claim against the implemented diff and blocks ship unless it is VERIFIED — PARTIALLY_VERIFIED included (AC3, orchestrator-bound strict), current-state CONTRADICTED still halts at plan-approve with the S22 pre-ruling as the missed-classification escape hatch (AC4), plus the fixture matrix (AC5), scope exclusions (AC6), suite carry-through (AC7), and a patch-only release fold (AC8). The judge's frozen taxonomy is untouched — DEFERRED is a finalize-layer value in plan scope only. Status stays ACTIVE. |
| 2026-12-11 | CDT-741 AC-A closed on live data: the capture switch recorded 3 real `SubagentStop` payloads (`~/.grok/hooks/.spawn-count.stop-events.log`). The event fires for spawned subagents and names the subagent, not the parent — `sessionId` is the subagent's own session id (the CDT-731 root cause: the release never matched a parent-keyed row), `subagentId` equals it, `subagentType` is present, the raw event name is `subagent_stop`, and most keys carry snake_case duplicates. `stop` therefore releases through the exact-row match on the ledger's 4th field (live: 3 sequential probes, each leaving 0 residual rows), with the (session, type) pair rule as the fallback for a payload with no id. The mode-less event dispatch now accepts the raw `subagent_start`/`subagent_stop`/`pre_tool_use` spellings. AC-A, AC-B and AC-C are live-verified; `self-test` is 44 cases, 0 failures. The capture marker stays in place — removal is a wrap decision. |
| 2026-12-11 | CDT-741 implemented (host machinery, `~/.claude/hooks/spawn-tripwire.sh`): the capture switch (AC-A, marker `$STATE_DIR/.spawn-capture` → size-capped `.spawn-count.stop-events.log`, decision-neutral), the stop decision table (AC-B: type-FIFO one row per stop, exact-row match when the payload id matches the new optional 4th ledger field, release-all kept for a typeless stop, `--release-all` to force it), and the per-subagent registry prune (AC-C: one scan per distinct parent, a pair keeps its rows minus the registry's terminal entries of that `(session, type)`, fail-keep on an absent/empty/unparsable/schema-drifted registry). Live proof recorded in `### CDT-741`: a finished `dev-team-edge:tech-lead` subagent of a live parent released its row on the next gate read; the running `ic4` row stayed. The live `SubagentStop` payload capture is PENDING (the marker ships unset; the orchestrator sets it), so the exact-row keying rule stays provisional. The suite is `self-test` (43 cases, hermetic). `docs/host-tool-map.md` § Spawn concurrency cap states the registry path, the stop table, and the capture switch. Status stays ACTIVE. |
| 2026-12-11 | CDT-741 scoped (light): the CDT-721-C2 liveness prune keyed rows on the PARENT session, so the finished subagents of a live parent never left the ledger — a CDT-731 council run pinned 16 `general-purpose` rows at the cap (deny at `16 in flight >= 4`). The scoping pass confirmed from host state that `SubagentStart` keys rows by the parent session id (live row observed 2026-12-11), that `SubagentStop` "fires once, in the subagent" per the host doc so its payload cannot be matched to a parent-keyed row statically, and that the host already records a per-subagent registry (`<sessions-root>/<enc-cwd>/<parentSessionId>/subagents/<subagentId>/meta.json`, `status`/`completed_at`). `### CDT-741` ACs: a `SubagentStop` capture switch (AC-A), a stop decision table that releases exactly the identified row (AC-B), a per-subagent registry liveness prune for live parents (AC-C), and the self-test suite plus a one-time live proof (AC-D). Deliverable stays host machinery (`~/.claude/hooks/spawn-tripwire.sh`); the CDT-721-C1 Chief release path is unchanged. Status stays ACTIVE. |
| 2026-12-02 | CDT-721-C2: **Tripwire liveness prune.** The CDT-607 per-host tripwire now prunes on every locked read, not only at the TTL: it drops a ledger row whose parent session is dead. Liveness = the host session transcript mtime under `SPAWN_TRIPWIRE_SESSIONS_DIR` (default `~/.grok/sessions`), with the session-dir mtime as the fallback; dead = the session dir is absent, or the transcript is quiet past `SPAWN_TRIPWIRE_IDLE_SECONDS` (default 1800); one probe per distinct `sessionId`. Unknown liveness keeps the row and every prune-path error exits the gate in silence, so the prune never produces a deny — the 6-hour TTL stays the backstop. Cures the Chief-routed leak (no `SubagentStop`, phantom rows pinned at the cap). The deliverable is host machinery (`~/.claude/hooks/spawn-tripwire.sh`); the suite is the hook's `self-test` mode. `### CDT-721-C2` ACs. Status stays ACTIVE. |
| 2026-11-30 | CDT-708 T13 (spec amendments): Engine-architecture rules, the `--blind` entry, the M14/report-out/Phase-3 dispatch cites and the Validation list now name `skills/council/SKILL.md` as the user entry (the thin `commands/council.md` wrapper is retired); Test 1's planted claim reads the retro skill. |
| 2026-11-29 | CDT-606: **Canonical evidence assembly.** Output Shapes gains one MUST: finalize-input assembly runs through `skills/council/assemble-evidence.sh` (verbs `bank`, `ndjson-append`, `blob-copy`, `verdict-check`; bash/awk/jq/sed) — ad-hoc jq/awk assembly is banned at the hand-run path and the ship gate. The script owns byte-exact `jq -j` blob copy, temp+mv atomic writes, append lines validated as required-field objects, the read-file write-target refusal (64), and `--salvage` for truncated investigator messages. `verdict-check` asserts blob-substring admissibility per claim BEFORE finalize. Operational copy: `skills/council/phases-4-5.md` § Phase 5 + `skills/autopilot/ship-gate-council.md` § 4. Status stays ACTIVE. |
| 2026-11-23 | CDT-605: **Pre-judge-wave span audit.** Output Shapes gains one MUST: the WP 1-16 token-coverage caps are audited mechanically **before the first judge part spawns**, not after a judge wave is billed. `engine.sh span-audit --claims C --bundles B [--head SHA]` (core: `skills/council/verify-span-coverage.sh`, bash/awk/jq/sed) checks, per claim with a `verify` command, the Step-1 quote bundle, coverage of every backtick span / `path:N` / `Case N` / `AC X` token outside that quote bundle, HEAD admissibility (the CDT-589 C5 stale-HEAD rule), and elision lines. Exit 0 covered; exit 8 with `span-audit: case N: <cause>` on stderr and the uncovered records on stdout for per-claim re-collection; exit 64 argv/unusable input. Hooks: the Phase 5 hand-run fence (`skills/council/phases-4-5.md` § Phase 5) and the same call in `workflow.js` before the judge parts, both fail closed (no judge spawn). Mirrors the WP 1-16 caps; edits none of them. Operational copy: `phases-4-5.md` § Phase 5, cross-referenced from `phases-6-7.md` § M14 per-AC split. Status stays ACTIVE. |
| 2026-11-23 | CDT-602: **Judge-shape self-heal + verbatim dispatch verification.** Output Shapes gains one MUST: finalize self-heals known judge-output defects (duplicate top-level keys kept LAST, stray-headed `evidence_blob` rebuilt as the longest line-boundary suffix of exactly one bundle, dropped `[AC-<id>]` prefixes re-attached from the plan) via `skills/council/verify-judge-shape.sh`, with unhealable defects routed to the strike channel (merged into the audit-trail strikes, append-only). Hand-rendered runs MUST verify every investigator/judge dispatch with `skills/council/verify-verbatim-dispatch.sh` before spawning (bounded re-render, then the degraded path); Workflow-path renders are exempt. Operational copy: `skills/council/phases-0-2.md` § Phase 2, `phases-4-5.md` § Phase 5, `phases-6-7.md` § M14 per-AC split. Status stays ACTIVE. |
| 2026-11-19 | CDT-594: **Spawn concurrency cap** moves from a prompt contract to data. `plan.waves[]` (wave objects `{wave, batch, spawns[]}`; index-tuple slots `{slot, claim_index, claim_id, flavor, agent, model_pin_source}`, never prompt text) carries the batch partition; contiguous-slice arithmetic matches `chunked-parallel.js`. Preflight emits every LLM-free wave (M14 `plan.claims[]`, single claim, `--from-retro`, the Phase 4 pair, the Phase 3 specialist stub) and names the Phase-1-dependent waves in `plan.waves_pending`; the new `engine.sh waves --plan-file --claims-file` emitter fills `phase2` + `phase2.5` after Phase 1 (exit 64 fail-closed, plan merge through tmp + rename, deterministic) and the `--blind` form resolves through `resolve-concurrency.sh`. Wave-plan enforcement lands on the Phase 2 and Phase 2.5 fences and the two gated council sites; the six remaining sites are recorded as prose-enforced with the follow-up record `wave-plan-enforcement-for-the-six-prose-enforced-s`. Finalize gains the Phase-2-only count check (exit 7 on an undeclared shortfall, Audit Trail `phase2-wave-shortfall:` on a declared one). Unset cap: no `waves` key, byte-identical plan and fences. No new report frontmatter key; the CDT-573 contract line survives as the host degrade path (no host-ceiling API exists). Test 28. `### CDT-594` ACs. Status stays ACTIVE. |
| 2026-11-18 | CDT-641 (SPEC-042): **Council-on-Workflow execution path** gains the model-pin invariant. Every `agent()` entry the five `safeAgent` sites produce carries an explicit `model` — map-resolve for `dev-team:finder` / `dev-team:council-judge` with the SPEC-003 § Tier-default alias on an empty or failed resolve, literal `sonnet` for the tool-less `dev-team:council-scribe` — and the Workflow-path value equals the Task-path value for the same role and run, so strict parity now covers the model each role is spawned on. A model-attributed failure retries once with the sibling alias and never omits `model`; § Spawn-failure degradation (CDV-199) is unchanged. `workflow.js` stays `effort`-free (SPEC-037 F1) and MUST NOT fork a second Model map fence. Status stays ACTIVE. |
| 2026-10-27 | CDT-589-C4: **Forward claim** (plan-scope only). Phase 1 extractor may prefix `[forward] ` on claims that assert work the plan's task graph schedules (no schema field; substring HARD RULE exempts only that prefix; tagging is LLM judgment; missed tag = old behavior = fail-closed; no bash classifier). Phase 2 engine appends `forward-claim-addendum.txt` to per-claim `{{RAW_ARTIFACTS}}` when the prefix is present — `investigator.md` and flavor files stay byte-unchanged. Prefix survives Phase 2.5/4/5. Phase 5 judge rule + `engine-finalize.sh` guard: `scope==plan` + prefix + `CONTRADICTED`/`FABRICATED` → rewrite `UNVERIFIED` ≤79, Audit Trail line `forward-claim-guard:`. Guard does not re-derive task-graph membership. Scope exclusion: diff-mode, Step 8/9 task gate, M14 ship-gate, transcript-slice, `--from-retro`, `--blind`. Test 27. `### CDT-589-C4` ACs. CONTEXT.md write-back is epic-level, not this diff. Status stays ACTIVE. |
| 2026-10-22 | CDT-574-C3: **Spawn concurrency cap** — new MUST on the env layer. When `--concurrency N` wins, an ambient `COUNCIL_CONCURRENCY` is still validated: a set, non-empty, non-cap value exits 64 with a stderr warning that names the variable (Option B; SPEC-039 M37 precedent for `ADVISOR_MODEL`). An empty-string env stays unset. The Model map stays lazy — read only when the flag and the env are both unset — so AC4/AC5 precedence for valid values is unchanged and the AC5 shield cases (`5` shielding a junk map) stay green. Only a junk env now fails. AC4/AC5 prose is not amended. `resolve-concurrency.sh` keeps the single merge; `engine-preflight.sh` stays a thin `--flag` wrapper. Status stays ACTIVE. |
| 2026-10-22 | CDT-574-C1: AC2 verify binding. The `### CDT-573` AC2 `Verify:` line names `skills/council/test-parity-fixtures.sh`. That suite proves the ceil(W/X) batch math (waves of ≤ X, partial tail) and Task-contract versus Workflow `parallel()` partition parity at unbounded and cap=2. `skills/council/test-concurrency.sh` tests spawn fences, the contract line, and report frontmatter; it cannot falsify AC2's arithmetic claim, so it stays on AC1, AC3, AC5, AC8 and AC10. AC2 prose is unchanged — only the binding moved. SPEC-033 M14(g) allows one command per `Verify:` line, so the binding names one suite. Status stays ACTIVE. |
| 2026-10-21 | CDT-573: **Spawn concurrency cap** — opt-in per-run cap X (`--concurrency N` > `COUNCIL_CONCURRENCY` > Model map `concurrency`); unbounded default; batch-synchronous waves; queueing is not CDV-199; Task contract line + Workflow `parallel()` chunk; report FM `concurrency:`; kickoff Step 2 finder fan-out and `external-reviewer.sh` out of cap; Test 26; `### CDT-573` ACs. Status stays ACTIVE. |
| 2026-10-12 | CDT-537 (cdt-537-m14-evidence-bar): run-output evidence bar. Investigator bundles MUST quote actual run output (command + exit code + relevant output lines) for each AC sub-clause where a run exists; the judge scores confidence on exhibited run output and caps at 79 a sub-clause evidenced only by source asserts; a bite-coverage strike on an AC routes a follow-up ticket through the existing struck-lines audit trail (Phase 5 "Run-output evidence bar"). Prompts: `investigator.md`, `judge.md`. These rules can only lower a confidence; SPEC-033 M14(b) is unchanged. Status stays ACTIVE. |
| 2026-10-12 | council-judge-file-delivery (CDT-536): supported judge input channel for large bundle sets. A tool-less judge cannot Read bundle part files, so the file-channel variant is structurally unsupported; instead the engine splits a bundle block over 64,000 bytes into claim-atomic parts and spawns the judge once per part (briefs filtered per part, arrays concatenated; a failed part degrades the whole judge). Fixed constant `JUDGE_BUNDLE_CAP_BYTES = 64000` — no env var, no flag. Implemented on the Workflow path (`workflow.js` `partitionJudgeParts`) and documented for the Task path (`commands/council.md` Phase 5). Phase 5 "Judge bundle cap" MUST added. The empty tool allowlist is unchanged. Status stays ACTIVE. |
| 2026-10-12 | judge-diff-hunk-bullet-stale: the WP 1-15 pass-alone judge rule no longer cites the finder's retired "cited test lines and diff hunk" step; the verdict needs the WP 1-16 finder recipe's own evidence — the AC quote, the Verify output and the token greps (Phase 5 "Verify evidence"). Operational copy: `skills/council/prompts/judge.md`. No cap or taxonomy change. Status stays ACTIVE. |
| 2026-10-02 | CDT-314 / CDT-423: `/council --blind` is a flag of `commands/council.md`. There is no stub file. `finder` is shared with `/council` Phase 2 and `/bug-hunt` only. `/debug ticket` refuters stay `qa` (SPEC-003). The 2026-08-30 row's `/debug ticket` share is history, not the contract. |
| 2026-10-01 | CDT-325: Phase 7 feedback memory is DEFERRED. The engine does not run it. `feedback_memory_enabled` is reserved and has no effect until Phase 7 is implemented. CDT-330: generic Phase 2 flavors are `paranoid-ic` and `skeptic-ic` (`jaded-senior` stays prosecutor-only). CDT-380: tool-less council roles spawn `council-scribe`. Status stays ACTIVE. |
| 2026-10-01 | CDT-317: the task gate is verdict-aware. An index row may include `max_verified_confidence` (max confidence over unstruck `VERIFIED` and `PARTIALLY_VERIFIED` only) and `worst_verdict` (worst unstruck verdict; null for `finding[]`). SPEC-033 M14 ship-gate still refuses `max_verdict_confidence`. |
| 2026-09-28 | WP 1-16: **Phase 2** — the investigator verify section holds the SPEC-033 M14(g) finder recipe (anchored AC quote, verify run plus AC-label filter bundle, one grep per token class, bounded and scoped) and the no-elision `raw_blob` rule (the verify bundle is exempt from raw_blob-equals-a-rerun-of-reproducible_command, since its raw_blob is the wrapped Step 2 call's complete stdout, not a bare re-run of the claim's verify command); the investigator takes the tokens from its own quote; the claim record, `tool_budget` (8 or 5) and the render of a claim with no `verify` command are unchanged. **Phase 5** — judge caps at 79 or lower for a missing AC quote, an unmatched named token (backtick span, `path:N`, `Case N` or `AC X`; matched outside the Step 1 quote bundle) or an elision line; a numbered sub-clause is advisory only and carries no cap; the WP 1-15 rules and SPEC-033 M14(b) are unchanged. No engine strike. Status stays ACTIVE. |
| 2026-09-27 | WP 1-15: **Engine Architecture** — prompt section blocks `{{#NAME}}` … `{{/NAME}}` (removed with their body when `NAME` is empty; same rule on both paths). **Phase 1** — each M14 claim record gains `verify` (the AC's `Verify:` command or `null`, SPEC-033 M14(g)) and `tool_budget` (8 with a command, else 5); claim text and `[AC-<id>]` prefix unchanged; the non-M14 investigator render stays byte-identical. **Phase 2** — `claim.tool_budget` calls; a claim with a command runs it first, as the investigator verify section states; that run is the only write exception, under its own `TMPDIR`; checkbox lines are not evidence. **Phase 2.5** — per-claim cross-review with the claim's own text; per-claim bypass below 3 bundles (was: `workflow.js` passed `claims[0]` for every claim). **Phase 5** — judge verify rules (a failing, skipped or timed-out run is evidence against; no verify bundle keeps confidence below 80; a pass alone is not enough); SPEC-033 M14(b) unchanged. **Phase 6** — report labels `### Claim <id>: <claim text>` from the verdict, the plan claims or the single-claim plan text, `unmatched` when none; the sidecar is unchanged. Status stays ACTIVE. |
| 2026-09-26 | WP 1-14: **Phase 1** — M14 per-AC split: an M14 ship-gate claim (SPEC-033 M14(g) trigger) is split in preflight into `plan.claims[]` by `skills/council/m14-ac-split.sh`, one claim per technical AC, fixed claim template with the `[AC-<id>]` tag, `ac_source` / `process_acs` / M14(j) `claim_budget` on the plan, exit `8` fail-closed; Task and Workflow paths consume `plan.claims[]` verbatim; non-M14 claim plans unchanged (claim budget 10, 5-call investigator). **Phase 6** — report no-overwrite in every `cmd_report_path` scope: candidates `<date>-<slug>[--<task_id>].md` then `-2` … `-99`; free = report and sidecar both absent; probe at preflight / `report-path`, atomic exclusive-create reservation of report + sidecar at finalize, plan file `report_path` rewritten on a race so plan / report / `Council report:` / index agree; exit `9` when exhausted; `--report-out` keeps its exact, overwriting behavior. Finalize-meta sidecar gains `min_verdict_confidence`, `verdict_counts`, `verification_mode`, `unstruck_verdicts` and (M14 runs) `ac_source` / `ac_claims` / `process_acs`; it never matches verdicts to ACs (SPEC-033 M14(b)/(i)). Blind path resolves its path through `engine.sh report-path` (its date becomes UTC, which matches the `report-path` contract). Tests 23–25. Status stays ACTIVE. |
| 2026-08-30 | CDT-230: Investigator removed from the "no entries in `agents/`" MUST NOT and carved out as `agents/finder.md`. The two carve-outs are recorded as **separate clauses on separate grounds** — `council-judge` for structural tool-lessness (what it cannot do), `finder` for a generic investigator body shared across `/council`, `/bug-hunt`, and `/debug ticket` (reuse across engines). `finder` has real read-only tools; the Judge still has none, and the `finder` clause MUST NOT be read as licence to give the Judge tools. Added a follow-on MUST holding the tribunal invariants (read-only, blind, no cortex/memory/directives, council protocol stays in `skills/council/prompts/`). Phase 2 / 2.5 spawn `finder` in place of `ic5`; host-reject falls back to `ic5` (SPEC-003 § Role split). Status stays ACTIVE. |
| 2026-08-08 | CDT-181: Phase 6 Task Binding — index confidence normalization. `max_verdict_confidence` / `max_finding_confidence` accept JSON numbers in [0,100] including non-integers; MUST floor to int before store; stored shape remains int\|null only (never float). Reject non-numeric and OOB-after-floor. Task-bound finalize MUST NOT exit 6 solely for non-int conf. Defense-in-depth: engine max computation + index-writer. Validation checkbox added. Status stays ACTIVE. |
| 2026-08-07 | CDT-183: Align TaskCompleted gate contract with dual-shape CDT-122 (SPEC-002 SoT + live hook). Council tiering: task gate claim scope is **policy**, not structural impossibility of finding conf; drop "can never accept / deadlock forever". CDT-122 cross-ref marked **resolved**. Phase 6 / Task-ID Plumbing: hook accepts either confidence shape (algorithm deferred to SPEC-002). Scope Exclusions: remove "MUST NOT gate on finding[]" / verdict[]-only; dual-shape + claim policy + blind still gate-ignored. Blind-path: gate-ignored via unbound / no qualifying index row (not "same as ignoring finding[]"). Validation checkbox updated. Historical Version History rows left intact. Status stays ACTIVE. |
| 2026-08-05 | CDT-126: added **Council tiering** — `council_tier ∈ skip \| light \| full` selected immediately before a gated call at the two gated sites (task gate, SPEC-033 M14 ship gate); `skip` never auto-selected (explicit DRI `--council-tier=` flag only, and not the forbidden `--no-council` token). The flag's legal vocabulary is stated **per surface** rather than as one flat list, because it genuinely differs: `/orchestrate --council-tier=` takes `skip\|light\|full` and resolves `skip` by short-circuiting (no `/council` invocation, no engine run, no report); `/council --council-tier=` and `engine.sh --tier` take **only** `light\|full` and MUST hard-fail loudly on `skip` rather than coerce it — a coerced `skip` would run a council the DRI explicitly declined. `skip` is a resolution the *caller* performs, never an instruction the engine executes. The `index.json` row is the single surface carrying all three values, since a `skip` row (empty `report_path`, null confidences, `grading_reason` naming the DRI decision) is written by the short-circuiting caller through that same one owning writer; `full` is **behaviorally** unchanged — same phases, flavor sets, prompts, investigator/Judge behavior and stdout — but deliberately **not** byte-identical in its serialized artifacts, since report frontmatter and the `index.json` row gain the two additive `council_tier`/`grading_reason` keys on *every* run including `full` (an ungraded `full` records a `grading_reason` naming it as the default, keeping a defaulted `full` distinguishable from a graded one); `light` = exactly 2 distinct-flavor investigators + Phase 5 Judge with Phase 3 and Phase 4 skipped — 2 satisfies Phase 2's ≥2-distinct-flavor MUST verbatim and stays under Phase 2.5's <3 skip trigger, so **no** Phase-2/2.5 MUST is rescoped; light flavor subsets per preset (`generic` unchanged; `diff-mode` → `logic`+`security`). Skipping Phase 4 **did** require scoping — done in place, not restated: Phase 4's "exactly one Prosecutor and one Devil's Advocate" is now scoped to runs in which Phase 4 runs (with a preamble stating the `finding[]`-shape and `light` skips — the diff-mode skip was previously implementation-only in `engine.sh` preflight + `review-and-commit/SKILL.md` and is now contract-level, a free drift cleanup); Phase 5's Judge inputs make the Prosecutor/Devil's-Advocate **briefs Phase-4-conditional** (at `light` the Judge gets claims + bundles only; synthesizing or stubbing an absent brief is forbidden); Phase 6's report-contents requirement makes the same two briefs conditional (skip + reason recorded in their place, never an empty brief section); Phase 2.5's bypass now proceeds to *the next phase that runs* — Phase 5 when Phase 4 is itself skipped — instead of an unconditional "directly to Phase 4". `council_tier` declared **orthogonal** to `verification_mode`, which stays a strict two-value enum (a degraded light run is both `light` and `self-verified` — a widened enum could not express it, and SPEC-033 M14(d) therefore needs no change); **automatic** grading is scoped to exactly one call site — the M14 autopilot ship gate (merge-base diff); the orchestrated task gate runs **claim scope** (not `--diff`, which is `finding[]`-shape and would deadlock `requires_council` forever on a null `max_verdict_confidence`) and takes its tier from the explicit `--council-tier` override, defaulting to `full`; manual `/council` at any scope, `--diff` included, runs `full` unless given that override. Grading bands (`files`/`loc` clear-low → light, clear-high → full, ambiguous middle → one triage call) plus 5 structural critical-area signals (no literal path list), with the costly fan-in probe (signal 3) MUST-run in **both** the clear-low band (cap 5 files — the band is `files ≤ 5` by definition) and the ambiguous-middle band (cap 20), since clear-low's own "no critical-area signal" clause cannot hold if the signal was never evaluated; fail-closed to `full` on every grading failure with the reason recorded, deliberately inverting SPEC-026 M9's fail-open precedent; `council_tier` + `grading_reason` added to report frontmatter and the `index.json` row (SPEC-013's file per SPEC-026 M10 — `task-store.sh` deliberately not extended); Council-on-Workflow path is `full`-only via the existing transparent-fallback seam, under its own distinct stderr notice (`council_tier=light unsupported on the Workflow path`) — reusing CDV-196's "Workflow unavailable" string would be false, since the tool is available and only the tier is unsupported; cross-reference recording that **CDT-122 is neither fixed nor worsened** by tiering. Status stays ACTIVE. |
| 2026-07-22 | CDT-53 reflect: cross-ref `/debug ticket` (former `/fix-ticket`). Status stays ACTIVE. |
| 2026-07-21 | CDT-46-C3 (SPEC-013): `/council --blind` scope absorbs former `/blind-review` engine — N unconstrained + M lens-differentiated reviewers (parallel), semantic clustering, confidence tiers (Tier 1 cross-cohort ≥2 / Tier 2 same-cohort ≥2 / Tier 3 single-team); Tier-1 consensus clusters emit directly as council findings (reverse-validation self-call removed; no `--no-council`); parity flags `--teams|--lenses|--target`; scope mutually exclusive with `"<claim>"|--session|--diff|--plan|--from-retro`; `--workflow` does not apply; Covers adds `commands/blind-review.md` DEPRECATED stub; Test 22. Status stays ACTIVE. |
| 2026-07-14 | CDV-209: Phase 3 dynamic domain specialist live — topic-classifier.md; engine `3_domain_specialist.deferred=false` (skip finding[]/diff-mode); classify → at most one of devops/ds/qa/pm when confidence ≥ 0.75; before Phase 2.5; why_detail runtime specialist strings; Test 8 active. |
| 2026-07-14 | CDV-196: Council-on-Workflow execution path promoted from DRAFT to active MUSTs — opt-in `--workflow`/`COUNCIL_WORKFLOW=1`, capability probe + transparent fallback, `skills/council/workflow.js` schema-forced agent() steps, shared `engine.sh finalize`, no PYREPAIR on Workflow path, CDV-199 marker via finalize flag only, single-source prompts/flavors, args-as-JSON-string guard (shared with CDV-197). Tests 12–19. |
| 2026-07-14 | CDV-199: Spawn-failure degradation MUST — on unusable investigator/specialist/prosecutor/advocate/judge Task spawn, orchestrator self-verifies with tools; finalize `--verification-mode self-verified` surfaces exact marker `self-verified — refuters unavailable` in report body + frontmatter; exit 5 only when evidence still empty after self-verify path; no local-agent investigator routing. Test 11 + validation checkbox. |
| 2026-07-14 | CDV-203: Report templates own YAML frontmatter (`task_id: "{{TASK_ID}}"` + scope/preset/output_shape/created_at/verification_mode); finalize substitutes template FM as single source (no dual prepend) and strips empty `task_id` when unbound so the key is absent — not null, not `""`. |
| 2026-07-14 | CDV-204: Per-phase token usage reporting (SHOULD) — finalize optional `--tokens-file` (phase→int map + source); stdout `Tokens:` / `Tokens (partial):` block; optional report FM `tokens_total` / `tokens_by_phase`; graceful omit when missing/unavailable/zeros (never invent measured `0`); Task path best-effort envelope scrape in `commands/council.md`; does not alter `index.json`. Test 19 aligned. |
| 2026-07-14 | CDV-211: Investigator tool-call caching within a run (SHOULD) — preflight creates `${TMPDIR:-/tmp}/council-cache-<run_id>/` (`reads/`, `greps/`, `manifest.json`), emits `cache_dir` + `run_id` on plan; investigator.md cache-first via `{{CACHE_DIR}}`; optional orchestrator seed from claim locators; finalize best-effort rm; empty cache correctness-neutral. |
| 2026-07-14 | CDV-212: `/council --from-retro <anchor-id>` live — preflight loads `$MROOT/.claude/retro/anchors/<id>.json` (exit 2 if missing); preset `generic`; Phase 1 skip; `resolved_claim` in investigation plan; `/retro` single-writer after validation; exit 3 deferred residual removed. Test 21. |
| 2026-07-14 | CDV-208: `/council --plan <path>` live — preflight requires readable path (exit 2 if missing, not exit 3); preset `generic`; Phase 1 via `skills/council/prompts/plan-extractor.md` with locator `file:heading-path:line`; fixture `skills/council/fixtures/plan-scope-sample.md`; `--from-retro` remains deferred exit 3 until CDV-212. Test 20. |
| 2026-06-15 | Judge cortex-inheritance reconciled to reality (AUDIT-P4.4): no cortex/memory injection is implemented in `commands/council.md` Phase-5 spawn or `engine.sh`, and the evidence-only Judge (`tools: ""`) cannot run a recall/cortex-load path itself. Relaxed the Phase-5 cortex MUST (line 97) from "MUST inherit `tech-lead`'s cortex/memory/directives load path" to OPTIONAL engine-prepended calibration the Judge MUST function without; updated the Overview line and the validation checkbox accordingly so neither asserts an unimplemented load path. The Judge's authority is the evidence bundle plus its standing behavioral rules. Aligned `agents/council-judge.md` (removed the impossible "Read SPEC-013" checklist step and the false "cortex injected by the council engine" assertion) and trimmed duplicated reasoning in `skills/council/prompts/judge.md`. No engine/spawn behavior change — docs now match the shipped evidence-only design. |
| 2026-06-15 | Editorial hygiene (AUDIT-P3.5b): Status `✅ ACTIVE`→`ACTIVE` (no emoji); reordered Version-History rows ascending by date (two stray 2026-04-09 rows were sitting after 04-26/04-28). Row content preserved verbatim. No behavioral change. |
| 2026-06-14 | v0.35.0 (AUDIT-P1-4C-1): merged the Phase-4 `prompts/prosecutor.md` + `prompts/advocate.md` templates into one role-parameterized `prompts/phase4-brief.md` (vars: `{{ROLE}}`, `{{ROLE_BIAS}}`, `{{EVIDENCE_FIELD}}`, `{{EVIDENCE_BUNDLES}}`, `{{FLAVOR_DELTA}}`). Made the Phase-4 claim-blindness invariant explicit (line 91): both roles are BLIND to the original claim list and group evidence by the `claim_id` carried inside the bundles — fixes the v0.34.0-class literal leak where the prompt bodies declared/used `{{ORIGINAL_CLAIMS}}` that council.md never substituted, leaking the literal placeholder into the spawned subagent. Judge (Phase 5) still receives original claims — unchanged. Brief output schema (`evidence_against`/`evidence_for` + `struck_lines`) preserved byte-for-byte. |
| 2026-06-14 | v0.34.0 (AUDIT-P1-4A): added Engine Architecture MUST naming each `skills/council/prompts/*` file's own `## Variables` table as the authoritative `{{TEMPLATE_VARIABLE}}` contract, with `commands/council.md` substitution blocks and `skills/council/SKILL.md`'s documented-variables table required to name exactly those variables — no dead substitutions, no unsubstituted placeholders leaking into spawned subagents. Fixes the 3-way contract disagreement (council.md named 3 variables absent from the prompt bodies). Contract MUST only; verdict/finding/evidence schema and taxonomy unchanged. |
| 2026-04-29 | Added Phase 2.5 — Blind Cross-Review (COUNCIL-002): anonymized peer-review round between Phase 2 and Phase 4, Borda-count aggregation of investigator rankings, self-exclusion, position-bias mitigation via per-reviewer label shuffling, WEAK_EVIDENCE flagging for bottom-quartile bundles, bypass when fewer than 3 investigators. Inspired by Karpathy's llm-council anonymized peer-review pattern. Added Test 10. Purely additive — no existing phase behavior changes. |
| 2026-04-28 | Phase 3 deferral formalised: added blockquote deferral notice to Phase 3 section marking COUNCIL-002 as the delivery milestone; status promoted to ACTIVE; closes spec-code compliance gap flagged in v0.25.2 plugin review. |
| 2026-04-26 | Clarified "no entries in agents/" MUST NOT: scoped to Prosecutor/Investigator/DA/Specialist only; `council-judge` is explicitly excluded because its empty-tool-allowlist invariant requires a persistent agent file. |
| 2026-04-09 | Path drift fix: corrected engine path from `skills/dev-team:council/` to `skills/council/` (the `dev-team:` prefix is invocation-time namespace, not filesystem); corrected refactor target from `commands/review-and-commit.md` to `skills/review-and-commit/SKILL.md` (review-and-commit is skill-only, no command shim exists). No behavioral change. |
| 2026-04-09 | Judge agent split: Phase 5 now routes judgment to a dedicated `council-judge` agent at `agents/council-judge.md` (inherits `tech-lead`'s cortex/memory/directives load path, declares empty tool allowlist in frontmatter) instead of reusing the `tech-lead` agent directly — no per-invocation tool-allowlist override mechanism exists, so the empty allowlist invariant is enforced structurally via a distinct agent file. Overview and validation checkbox updated accordingly. |
| 2026-04-09 | Task-ID path separation (post-Task-1 spike): clarified in Task-ID Plumbing that the `/council` command fallback chain (`--task-id` → `CLAUDE_TASK_ID` → unbound) governs direct command invocations only; the SPEC-002 TaskCompleted hook resolves its task id from stdin JSON (primary) per the verified Claude Code contract and does NOT share this fallback chain. Prevents the hook IC from reusing command-side plumbing. No change to the command path itself. |
| 2026-04-09 | Initial spec created from brainstorm `.claude/plans/2026-04-09-brainstorm-council.md` |
| 2026-04-09 | Taxonomy resolution: added Output Shapes section declaring `verdict[]` and `finding[]` as first-class engine outputs; Phase 1 enriches diff-mode input with applicable-specs bundle; Phase 5 Judge emits the shape declared by the preset (empty tool allowlist unchanged); Phase 6 report template branches on shape; Phase 7 feedback memory scoped to `verdict[]` only; findings require `tool_use_id` citations; confidence unified as 0–100 with per-shape thresholds. |
| 2026-04-09 | Task binding closure: Phase 6 adds a verdict index at `.claude/council/index.json` (atomic tmp+rename writes) as the single source of truth for the SPEC-002 TaskCompleted gate; reports gain a `task_id` frontmatter field and `--<task_id>` filename suffix when task-bound; `/council` accepts `--task-id` with a `CLAUDE_TASK_ID` env fallback; the gate is scoped to `verdict[]`-shape rows only (findings-shape runs excluded); Test 9 and validation checkboxes added for the new plumbing. |
