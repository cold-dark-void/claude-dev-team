<!-- /council stage body — load via SKILL.md router; read only the current stage. -->

## Engine overview

The council is a court-shaped audit pipeline. Blind Investigators gather
raw tool-call evidence for claims extracted from the subject (a pasted claim,
a session slice, a diff). A Prosecutor (jaded-senior flavor) and a Devil's
Advocate (yolo-ic flavor) write adversarial briefs over that evidence. A
dedicated `council-judge` agent — with a structurally empty tool allowlist —
issues the final verdicts or findings. The engine writes a report to
`.claude/council/<date>-<slug>[--<task_id>][-<N>].md` (report no-overwrite,
SPEC-013 Phase 6), appends a row to a verdict index at
`.claude/council/index.json` when task-bound. Phase 7 feedback memory
is DEFERRED (CDT-325): the engine does not write lessons.

Two callers share this engine: `/council` (generic, verdict-shape) and
`/review-and-commit` (diff scope, finding-shape, via the diff-mode preset).
The engine is invoked from `skills/council/SKILL.md` and
`skills/review-and-commit/SKILL.md`; it is never invoked from hooks — hooks
read `index.json` only.

`/council --blind` is a **third entry** on the same Surface but a **distinct
execution path** (no tribunal Phases 1–5, no `engine.sh`
preflight/finalize): N unconstrained + M lens reviewers → semantic clustering
→ confidence-tiered findings. See `skills/council/phases-blind.md`
§ Blind-review path.

## Interaction with other components

| Component | Relationship |
|---|---|
| `skills/council/index-writer.sh` | **Sole writer** of `.claude/council/index.json`. The engine shells out to this helper in Phase 6; never opens the index file directly. |
| `skills/orchestrate/task-store.sh` | Writes `.claude/tasks/<task_id>.json` with task metadata (including `requires_council: true`). The engine does NOT write to this file; the orchestrator owns it. Referenced by SPEC-009. |
| `agents/council-judge.md` | The Judge agent invoked in Phase 5. Empty tool allowlist. |
| `agents/council-scribe.md` | Tool-less internal council role (extractor, classifier, prosecutor, advocate, cross-reviewer, quorum analyst). No memory. |
| `skills/review-and-commit/SKILL.md` | Calls this engine with `--preset diff-mode` (or `--diff` with inferred preset). Must not carry a parallel pipeline. |
| `skills/council/SKILL.md` | User-invocable Surface + engine protocol; Steps 0–3 drive tribunal scopes → `engine.sh` + Task/Workflow; `--blind` → Blind-review path (no engine preflight). Phase drivers live in the `phases-*.md` stage files. |
| `skills/council/workflow.js` | Optional Workflow-tool driver (CDV-196); schema-forced agent steps + shared finalize. Not used by `--blind`. |
| `.claude/hooks/task-completed.sh` | **Reads** `.claude/council/index.json` to apply the `requires_council` gate (dual-shape: verdict conf **or** finding conf — SPEC-002). Never calls the engine. Blind-path rows remain gate-ignored (unbound / no qualifying row / both-null); `finding[]` is **not** blanket-ignored. |
| `skills/retro/SKILL.md` | Prints `Consider: /council --from-retro <anchor-id>` as a hint. Does NOT auto-invoke. Persists anchors to `$MROOT/.claude/retro/anchors/<id>.json` after validation (single writer; CDV-212). |
| `skills/council/phases-blind.md` § Blind-review path | Former `/blind-review` lives in that section (CDT-46-C3). The old command file was removed. |

---

## Failure modes

Every failure mode has a distinct exit code and a stderr message contract.
Callers (`skills/council/SKILL.md`, `skills/review-and-commit/SKILL.md`) rely on
exit codes to decide whether to continue.

| Exit | Meaning | Stderr message contract |
|---|---|---|
| 0 | Success | none on stderr |
| 2 | No scope argument supplied | `engine.sh: scope required (--scope claim\|session\|diff\|plan\|from-retro)` (tribunal); `--blind` exclusivity / parity fails print usage from `skills/council/SKILL.md` Step 0.5 |
| 2 | Unknown preflight flag | `engine.sh: unknown preflight flag: <flag>` |
| 2 | `--tier` outside `light\|full` | `engine.sh: invalid --tier value: <v> (want light\|full)`; `skip` gets its own line — `engine.sh: --tier skip is resolved by the caller — the run must not reach preflight`. The caller has already fail-closed to `full` before invoking (SPEC-013 Fail-closed contract), so coercing here would mask a broken caller |
| 2 | Plan path missing / unreadable | `engine.sh: plan file not found or not readable: <path>` (or `--plan requires a path`) |
| 2 | Retro anchor missing / unreadable / invalid | `engine.sh: retro anchor not found: <path>` (or requires anchor-id / missing fabricated_claim_text / not valid JSON) |
| 3 | Reserved | (unused after CDV-212; no deferred scopes remain) |
| 4 | Unknown preset | `engine.sh: unknown preset: <name> — known: generic, diff-mode` |
| 5 | Empty evidence **and** no self-verify path | `engine.sh: Phase 2 produced zero evidence bundles — aborting` (after spawn failure, attempt orchestrator self-verify first — see Spawn-failure degradation; exit 5 only if still empty) |
| 6 | Index write failure | `engine.sh: failed to update .claude/council/index.json` |
| 7 | Judge returned malformed/empty output | `engine.sh: judge output is not valid JSON and repair failed: <detail>` (also covers an empty or refused judge result, which fails JSON repair) |
| 8 | M14 per-AC split fails closed (SPEC-033 M14(g)) | `m14-ac-split: <cause>` (one line, names the case; no plan printed on stdout) |
| 9 | Report no-overwrite candidates exhausted (SPEC-013 Phase 6) | Probe (`cmd_report_path`): `engine.sh: report-path: every candidate up to -99 is taken for slug '<slug>' (report no-overwrite, SPEC-013 Phase 6)`. Finalize: `engine.sh: report no-overwrite: every candidate up to -99 is taken for slug '<slug>' — writing no report (SPEC-013 Phase 6)` (finalize writes no report) |

---

## Deferred / remaining backlog

- **`--from-retro <anchor-id>` scope** — **implemented CDV-212**. Preflight
  loads `$MROOT/.claude/retro/anchors/<id>.json` (exit 2 if missing); Phase 1
  skip; `resolved_claim` in investigation plan. Fixture:
  `skills/council/fixtures/from-retro-anchor.json`. `/retro` is the single
  writer of anchor files after validation.
- **`--plan <path>` scope** — **implemented CDV-208**. Preflight requires a
  readable path (exit 2 if missing); Phase 1 uses `plan-extractor.md`;
  rest of pipeline claim-shape agnostic. Fixture:
  `skills/council/fixtures/plan-scope-sample.md`.
- **Phase 3 dynamic domain specialist** — **implemented CDV-209**. Topic
  classifier + at most one of devops/ds/qa/pm when confidence ≥ 0.75; skip
  weak match and diff-mode; before Phase 2.5. (SPEC-013 Phase 3.)
- **Investigator tool-call caching within a run** — **implemented CDV-211**.
  Preflight creates `${TMPDIR:-/tmp}/council-cache-<run_id>/` (`reads/`,
  `greps/`, `manifest.json`) and emits `cache_dir` + `run_id` in the plan.
  Orchestrator may seed a read-only `{{CACHE_DIR}}`; the investigator must
  not write it (CDT-275). Finalize best-effort `rm -rf`. Empty cache
  is fine — correctness unchanged.
  *(Per-phase token usage reporting — SPEC-013 SHOULD — implemented CDV-204
  via finalize `--tokens-file`; graceful omit when harness has no tokens.)*
- **External investigator slot** — **implemented CDV-207**. Opt-in
  `--external[=codex|gemini]`; helper `external-reviewer.sh` + flavor
  `external.md`; plan.external; graceful skip; additive only.
- **Per-invocation preset overrides** — `confidence_filter_threshold` and
  `claim_budget` remain hardcoded per preset unless a later ticket exposes
  CLI overrides.
- **Phase 7 feedback memory** — **DEFERRED (CDT-325)**. The engine does not
  run it. `feedback_memory_enabled` is reserved and has no effect until
  Phase 7 is implemented. Do not write `lessons.md` from finalize.
- **`/council --blind`** — **implemented CDT-46-C3**. Scope flag + parity
  `--teams|--lenses|--target`; council reviewers use tool-less
  `blind-scribe.md` (file text preloaded); `quorum-analyst` clusters;
  bug-hunt keeps `unconstrained-reviewer` and `lens-reviewer`. Tier-1 emit
  as findings (no recursive `/council`); no `--no-council`.
  (SPEC-013 Blind-review path; Test 22.)

---

---

## Traceability: SPEC-013 MUST → section

| SPEC-013 lines | Requirement | Covered in |
|---|---|---|
| 24–36 | Command shape & scope (incl. `--blind` exclusivity + parity) | Invocation Contract → CLI arguments |
| Spawn concurrency cap (CDT-573) | Flag + fail-closed 64, `plan.concurrency`, batching, report FM | `spawn-contract.md` § Cap resolution and carriage; Invariants; Phases 2/2.5 fences (wave-plan-enforced), Phases 3/4/5 fences + `--blind` (prose-enforced); `workflow.js`; `spawn-contract.md` |
| waves[] (CDT-594) | `plan.waves[]` partition, `waves_pending` + the emitter, the two enforcement tiers, blindness under batching, fail-closed emission | `spawn-contract.md` (Cap resolution and carriage, Scope tiers, Wave-plan iteration, emitter); `phases-0-2.md` § Phase 1.5 + § Phase 2, `phases-blind.md` § Phase 2.5 |
| AC8 (contract line) | One grep-identical sentence, appended once per fleet fence when the cap is set, absent when it is not — at both enforcement tiers | Spawn Contract Line (`spawn-contract.md`); cited by every fleet fence |
| Blind-review path / Test 22 | `--blind` fan-out, tiers, Tier-1 sever recursion | Blind-review path (`--blind`) in `phases-blind.md` |
| 33–37 | Engine architecture (skill + thin wrapper, no parallel pipeline) | `reference.md` § Engine overview, Interaction table |
| 40–44 | Output shapes (verdict[]/finding[], tool_use_id, confidence scale) | Invariants, Presets, Phase 5 |
| 46–52 | Phase 1 claim extraction (budget, ranking, skip rules, diff-mode enrichment) | Phase 1 |
| 54–60 | Phase 2 investigation (parallel, blindness, read-only, evidence bundle, ≥2 flavors) | Phase 2 |
| 62–69 | Phase 3 domain specialist | Phase 3 (CDV-209 live) |
| 79–87 | Phase 2.5 blind cross-review (anonymized peer ranking, Borda consensus, WEAK_EVIDENCE, <3-investigator bypass) | Phase 2.5 |
| 89–94 | Phase 4 prosecution + defense (evidence-only, strike rule) | Phase 4 |
| 96–104 | Phase 5 judgment (council-judge agent, taxonomies, strike rule, empty allowlist) | Phase 5 |
| 106–121 | Phase 6 report + verdict index (path, frontmatter, atomic writes, null columns) | Phase 6 |
| 122–130 | Phase 7 feedback memory (verdict[]-only, thresholds, routing, settings keys) | Phase 7 |
| 131–135 | Integration hooks (retro hint, requires_council, no global enable) | Interaction table |
| 136–144 | Task-ID plumbing (fallback chain, command-path only, post-replan clarification) | Task-id resolution |
| 145–157 | Scope exclusions (no writes, no fixes, not automatic, dual-shape gate + claim-scope policy) | Invariants, Phase 6, Phase 7 |

Every MUST in SPEC-013 traces to a section named above. If a future edit to
SPEC-013 adds a MUST without a corresponding section, that is a bug in the
named stage file — update it to cover the MUST.

---

## Council tier grading procedure (shared §§ 1.5.2–1.5.5)

The grading procedure the two gated council sites run — § 1.5.1 of
`skills/council/SKILL.md` explains why the `/council` Surface never runs it on
itself. The section numbers keep the anchors `ship-gate-council.md`
§3a/§3b cites.

### 1.5.2 — Invoke the deterministic grader

A caller grading a diff (currently `ship-gate-council.md` §3a; this
command's own `--diff` scope no longer does — § 1.5.1) resolves its own
diff's `--numstat` / `--raw` text (e.g. `ship-gate-council.md` §3a's
merge-base range — `$NUMSTAT` / `$RAW` below are the caller's own values,
not something the Surface computes), then calls
`skills/council/tier-grade.sh` (located via the same PDH
mechanism as `$ENGINE_SH` in Step 1):

```
tier-grade.sh --numstat <(printf '%s' "$NUMSTAT") [--raw <(printf '%s' "$RAW")]
```

**Exit contract:** the script exits `0` with a JSON object on stdout in
**every** case except a CLI usage error (missing/bad flags), which exits `2`
with no JSON. Internal failures — missing `jq`, git failure, empty or
unresolvable diff, unparseable numstat — do **not** raise a non-zero exit;
they self-report by emitting `tier:"full"`, `band:"fail-closed"`, and a
`grading_reason` starting with `"fail-closed: "` directly in the JSON body.
Treat exit `2` (or no parseable stdout at all — e.g. the script binary
itself failed to run) as a grading failure (§ 1.5.4); otherwise **trust the
JSON's own `tier` field**, including a self-reported `full`.

Output JSON fields this step consumes:

```
tier              "light" | "full" | "middle"
band              "clear-low" | "clear-high" | "middle" | "fail-closed"
files             int — changed-file count
loc               int — added + deleted
grading_reason    short string, e.g. "clear-low (files=3<=5, loc=40<=100, no critical-area signal)"
                  or "fail-closed: jq not found in PATH"
critical_signals  array of {signal, name, file, why} — signals that FIRED
                  (always [] when tier=="middle": a non-empty result would
                  already have routed to "full" upstream of the middle band)
fanin_probed      bool — whether the costly signal-3 fan-in probe ran. It
                  runs in both the clear-low candidate band (cap 5) and the
                  middle band (cap 20) — skipped only when clear-high was
                  already resolved by another signal or by size. Always
                  true when tier=="middle" (that band is only reached via
                  the probe), but the probe is not exclusive to it
```

- `tier == "light"` or `tier == "full"` → grading resolved (deterministically
  or already fail-closed — both self-report via `tier` directly). Record
  `council_tier=<tier>`, `grading_reason=<grading_reason>`. **Stop — do not
  invoke triage.**
- `tier == "middle"` → continue to § 1.5.3 (one triage call).
- `tier` missing, or any other value, or exit `2` / unparseable stdout →
  grading failure → fail closed (§ 1.5.4).

### 1.5.3 — Ambiguous middle: one haiku-tier triage call

Spawn **exactly one** Task subagent (never retried, per SPEC-013's "exactly
one haiku-tier triage call"):

```
description: "Council tier triage"
subagent_type: "general-purpose"
model: haiku
prompt: skills/council/prompts/tier-triage.md
  with substitutions:
    {{FILES_CHANGED}}  ← tier-grade.sh output `files`
    {{LOC_CHANGED}}    ← tier-grade.sh output `loc`
    {{GRADING_REASON}} ← tier-grade.sh output `grading_reason`
    {{DIFF_SUMMARY}}   ← the caller's same `--numstat` text fed to
                         tier-grade.sh in § 1.5.2 above (raw, capped at 200
                         lines / 8000 chars; truncate with a "... (N more
                         files)" marker, never silently drop)
```

`critical_signals` and `fanin_probed` are NOT substituted — both are
structurally constant (`[]` / `true`) whenever `tier=="middle"`, so
`tier-triage.md`'s own prompt body states that invariant in prose instead of
passing always-identical values as if they were per-run data.

Parse the response as a single-line JSON object.

### 1.5.4 — Validation + fail-closed contract

Validate before trusting (SPEC-013 § Council tiering, Fail-closed contract —
inverts SPEC-026 M9's fail-open precedent by design: a graded failure here
would silently weaken a verification gate). Every row below is a grading
failure and MUST resolve to `full`:

| Failure | Detected at |
|---|---|
| `tier-grade.sh` exit `2` (usage error), or no parseable stdout at all | § 1.5.2 |
| `tier-grade.sh` stdout JSON missing the `tier` key, or `tier` outside `{"light","full","middle"}` | § 1.5.2 |
| Triage spawn failed, timed out, or returned no output | § 1.5.3 |
| Triage output is not valid single-line JSON | § 1.5.4 |
| Triage output missing the `tier` key | § 1.5.4 |
| `tier` present but `tier ∉ {"light","full"}` (includes `"middle"`, `"skip"`, any other value) | § 1.5.4 |

Note `tier-grade.sh` reporting its own internal failure (`tier:"full"`,
`band:"fail-closed"`) is **not** in this table — that is the grader
correctly fail-closing itself; the caller just passes its `tier`/
`grading_reason` through unchanged (§ 1.5.2). This table is for failures the
*caller* must detect because the grader/triage call could not self-report.

On any row above: set `council_tier="full"` and `grading_reason="fail-closed:
<short cause>"` (e.g. `"fail-closed: tier-grade.sh exit 2"`, `"fail-closed:
triage returned invalid JSON"`, `"fail-closed: triage tier out of range"`).
Do not retry the triage call.

On success: `council_tier=<validated tier>`, `grading_reason=<triage's own
"reason" field, truncated to 200 chars>`. A malformed `reason` or
`risk_signals` on an otherwise-valid `tier` does NOT trigger fail-closed —
those two fields are informational only (see `tier-triage.md` § Validation
rules). `grading_reason` here is still raw, untrusted text: whichever caller
uses this procedure MUST NOT have the interpreting Claude literal-interpolate
it into shell source — a stray `"` / `` ` `` / `$` would already have broken
out of any quoted string by the time a post-assignment sanitizer runs, so
sanitizing after the fact cannot undo that. Load it through a safe channel
instead: write it to a file via the Write tool (a non-shell channel), then
`$(cat -- "$file")` to read it back as data, never as re-parsed shell syntax
— the same pattern this file already uses for `PLAN_FILE` / `EVIDENCE_FILE` /
`JUDGE_FILE`. `ship-gate-council.md` §6 records `grading_reason` on its own
decision card this way, not via the Surface's CLI — see § 1.5.5.


### 1.5.5 — Downstream consumption (not this step's job)

`council_tier` reaches the `/council` Surface's `engine.sh preflight --tier
<value>`
call (Step 2) only via `$COUNCIL_TIER_FLAG` — never via §§ 1.5.2–1.5.4's
grading procedure, which the Surface does not invoke on itself (§ 1.5.1).
The two suppliers of that flag:

- The autopilot ship gate's M14(e) claim-scope grading (**Task 5**) —
  `grading_reason` from that grading is recorded on the M14 decision card by
  `ship-gate-council.md` §6, not passed to `/council`'s CLI (M14(a) permits
  exactly one flag: `--council-tier=<tier>`).
- The task-gate `--council-tier` DRI override plumbing (**Task 6**) — no
  `grading_reason` companion either; the task gate does not grade its own
  claim-scope diff (`skills/orchestrate/SKILL.md` § council gate: "Building a
  second, claim-scope grading path here would duplicate logic Task 3 already
  scoped to `--diff` — not done in this fix").

Because neither supplier ever passes `grading_reason` over the Surface's
CLI, `engine.sh preflight` never receives `--grading-reason` from here —
omitting it is correct, not an oversight: `engine.sh` itself synthesizes a
safe default (`"externally supplied tier (no grading_reason given)"`) when
the flag is absent.

This step defines the contract those tasks wire against; it does not itself
change Step 2–4 behavior.

