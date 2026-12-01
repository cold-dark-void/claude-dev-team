<!-- /council stage body — load via SKILL.md router; read only the current stage. -->

**Stage anchor (run once per stage; fresh-shell safe):**

```bash
# Locate the dev-team plugin root (PDH). Optional CLAUDE_PLUGIN_ROOT (force path / FR #48230), else cwd only when it is the dev-team plugin itself (CDT-265), else marketplace clone (slug-free agents/pm.md), else installed cache (rank by /dev-team/<VER>/ segment, not full path; CDT-166). CDT-82: marketplace before same-version cache.
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )
printf 'PDH=%s\n' "$PDH" >&2
```

### Phase 3 — Domain Specialist (CDV-209)

**Status:** Live for `verdict[]`-shape runs at `council_tier: full`. Skipped in
`finding[]` (diff-mode) and at `council_tier: light` (CDT-126).

**When:** After Phase 2, **before** Phase 2.5. Plan key
`phases.3_domain_specialist`: `deferred: false`, `confidence_threshold: 0.75`,
`max_specialists_per_run: 1`, `classifier_prompt` →
`skills/council/prompts/topic-classifier.md`, `specialist_prompt` →
`skills/council/prompts/investigator.md`. Diff-mode plan sets
`skipped: true` with reason `diff-mode (finding[] flavors cover specialist axes)`;
a `light` `verdict[]` plan sets `skipped: true` with reason `council_tier: light`.

**Classify:** one cheap Task per claim (`topic-classifier.md`, `{{CLAIM_TEXT}}`
only) on tool-less `dev-team:council-scribe` with the P2 literal pin
`model: sonnet` (SPEC-042 M2). Output `{topic, confidence, agent}` with
`agent ∈ {devops, ds, qa, pm, null}`.

**Spawn concurrency cap (CDT-573):** this wave (the per-claim classifier Tasks
and the specialist pull) cites `skills/council/spawn-contract.md` — append its
line once after the fleet instruction when `plan.concurrency` is set. Unset: no
line.

**Pull rules (orchestrator):**
- MUST pull when `agent != null` and `confidence >= 0.75` (SPEC-013 topic map:
  deploy→devops, metrics→ds, test→qa, product→pm).
- MUST NOT pull on weak signal (below threshold or `topic: none`).
- Cap **1 specialist per run** — highest confidence among eligible claims.
- Specialist is an additional blind investigator: `subagent_type:
  "dev-team:<agent>"`, same evidence-bundle schema as Phase 2, domain lens via
  `{{FLAVOR_DELTA}}`. MUST NOT read prior council reports. **Model pin (P1):**
  resolve the winning agent through the canonical fence in § Model pins of
  `skills/council/model-map.md`; empty stdout → that agent's Tier-default alias
  (`devops`/`qa` → `sonnet`, `ds`/`pm` → `opus`) — never `""`, never omitted
  (SPEC-042 M2).

**Downstream:** specialist bundles merge into the Phase 2 set before Phase 2.5
(and Phase 4/5). Empty pull is normal — not an error.

*Traceability:* SPEC-013 Phase 3; the Phase 3 dispatch driver in this file.

### Phase 3 — Domain Specialist (CDV-209; before Phase 2.5) *(dispatch driver)*

Conditional pull of one team agent (`devops` / `ds` / `qa` / `pm`) as an
**additional blind investigator** when a claim's topic confidently matches.
Plan fields: `phases.3_domain_specialist` (`deferred: false`,
`confidence_threshold: 0.75`, `max_specialists_per_run: 1`,
`classifier_prompt`, `specialist_prompt`).

**Skip entirely (no classify, no spawn) when:**
- `plan.phases.3_domain_specialist.skipped == true` — set by the engine for
  diff-mode / `finding[]` (the flavor investigators already cover specialist
  axes) and for `council_tier: light`, OR
- `plan.output_shape == "finding[]"`

Record runtime reason for `--why`: `skipped (<plan reason>)` — i.e.
`skipped (diff-mode)` or `skipped (council_tier: light)`.

**Otherwise — classify every claim:**

For each claim from Phase 1, spawn a cheap classifier Task (parallel OK):

```
description: "Classify claim topic for domain specialist"
subagent_type: "dev-team:council-scribe"   # tool-less; tools: ""
model: sonnet                              # P2 pin (SPEC-042 M2)
prompt: skills/council/prompts/topic-classifier.md
  with substitutions:
    {{CLAIM_TEXT}}  ← claim.claim (verbatim)
    {{DATA_NONCE}}  ← skills/lib/prompt-frame.sh nonce; prompt-frame.sh strip CLAIM_TEXT first
```

Pass nothing else — no prior narrative, no other claims, no evidence bundles.
Classifier returns JSON:
`{topic, confidence, agent}` with `agent ∈ {devops,ds,qa,pm,null}`.

**Eligibility (orchestrator-enforced):**
1. Reject malformed / missing JSON → treat that claim as no-match.
2. Require `agent != null` AND `confidence >= plan.phases.3_domain_specialist.confidence_threshold`
   (default **0.75**). Below threshold → skip (never invent a specialist).
3. Cap **1 specialist per run** (`max_specialists_per_run: 1`): if multiple
   claims qualify, pick the **highest confidence**; ties keep Phase-1 claim
   order. Do not spawn a second agent even if topics differ.

Topic map (SPEC-013):

| Topic signal | Agent |
|---|---|
| deploy / infra / CI / Docker / K8s / rollout | `devops` |
| metrics / stats / ML / data-pipeline / a-b | `ds` |
| test / coverage / regression / fixture | `qa` |
| product / requirements / scope / user-story | `pm` |

If no claim qualifies → record `phase3_specialist_reason =
"skipped (no confident match)"` and pass Phase 2 bundles unchanged to Phase 2.5.

**When one claim qualifies — spawn the specialist:**

P1 pin: run the canonical fence `skills/model-map/spawn-fence.md` with
`agent=<agent>` for the winning agent (one fence for this role — resolve the
agent actually spawned). Non-empty stdout → that `model`; empty → that agent's
SPEC-003 § Tier-default alias (`devops`/`qa` → `sonnet`, `ds`/`pm` → `opus`).
NEVER `""`, NEVER omit. Host-reject: retry once with that Tier alias as the
sibling alias; warn `model-map: host rejected model '<string>' for <agent>;
retrying with sibling alias '<alias>'`.

```
description: "Domain specialist investigation (<agent>) for claim <claim-id>"
subagent_type: "dev-team:<agent>"   # e.g. dev-team:devops — NOT general-purpose
model: <MODEL>                     # P1 pin: fence stdout; empty → Tier alias (`devops`/`qa` → sonnet, `ds`/`pm` → opus)
prompt: skills/council/prompts/investigator.md
  with substitutions:
    {{CLAIM_TEXT}}      ← winning claim.claim (verbatim)
    {{SOURCE_LOCATOR}}  ← winning claim.source_locator
    {{RAW_ARTIFACTS}}   ← same raw artifacts as Phase 2 for that claim
    {{FLAVOR_DELTA}}    ← domain-specialist delta (below), NOT a flavor file
    {{CACHE_DIR}}       ← plan.cache_dir (same per-run cache as Phase 2)
    {{TOOL_BUDGET}}     ← claim.tool_budget, else 5
    {{VERIFY_COMMAND}}  ← claim.verify, else empty
```

`{{FLAVOR_DELTA}}` body (paste verbatim; substitute `<agent>` / `<topic>`):

```
DOMAIN SPECIALIST LENS (<agent>, topic=<topic>)
You are the project's <agent> agent acting as a council investigator for this
domain. Use domain judgment to pick the cheapest falsifying tool calls.
You remain BLIND: raw artifacts + claim only. Do NOT load prior council
reports, prior verdicts, or assistant narrative. Do NOT write files.
Return the same evidence-bundle schema as any investigator.
```

**Blindness + tools:** same as Phase 2 — read-only tools only; no prior
council reports; evidence-or-silence. Team-agent tool allowlists may be
broader than investigator flavors — the prompt still forbids Write/Edit and
mutating Bash; strike violations at bundle validation.

**Collect:** merge specialist evidence bundles into the Phase 2 set for the
winning claim (tag `investigator: "specialist:<agent>"` for audit). Pass the
full set to Phase 2.5 (specialist counts toward the ≥3-investigator bar).

**Spawn failure:** if classifier or specialist spawn fails → skip Phase 3
pull; keep Phase 2 bundles; set `degraded=true` only if specialist was
required mid-flight and self-verify cannot recover a bundle. Protocol:
`skills/council/SKILL.md` § Spawn-failure degradation.

**`--why` runtime string** (overwrite preflight stub when printing Step 5):
- pulled: `"<agent> (topic=<topic> conf=<confidence>)"` e.g. `devops (topic=deploy conf=0.91)`
- no match: `"skipped (no confident match)"`
- diff-mode: `"skipped (diff-mode)"`
- light tier: `"skipped (council_tier: light)"`
- classifier error / all rejected: `"skipped (classifier unusable)"`

### Phase 4 — Prosecution & Defense

**Applies to `verdict[]`-shape runs at `council_tier: full`.** Phase 4 is
**skipped** on two independent conditions, and the plan JSON emits
`4_prosecution_defense: {skipped: true, reason: <why>}` in either case:

| Condition | `reason` |
|---|---|
| `finding[]`-shape preset (diff-mode) — specialist findings route directly to the Judge | `finding[]-shape preset` |
| `council_tier: light` (CDT-126) | `council_tier: light` |
| both (a `light` diff-mode run) | `finding[]-shape preset; council_tier: light` |

See `skills/review-and-commit/SKILL.md` ("Phase 4 — skipped in diff-mode").
When Phase 4 is skipped there is no brief: Phase 5's Judge inputs and Phase 6's
report sections are Phase-4-conditional (below), and the engine never
synthesizes, stubs, or empty-strings a brief the run did not produce.

**Spawn contract (verdict[]-shape):**
- **Spawn concurrency cap (CDT-573):** when `plan.concurrency` is set, append
  the contract line in `skills/council/spawn-contract.md` once, after the fleet
  instruction. Unset: emit no line; this fence is unchanged.
- Spawn exactly **one** Prosecutor (flavor: `jaded-senior`) and exactly
  **one** Devil's Advocate (flavor: `yolo-ic`) per council run, in parallel.
  (SPEC-013 § Council tiering.) Spawn `subagent_type: "dev-team:council-scribe"`
  (`tools: ""`) with the P2 literal pin `model: sonnet` (SPEC-042 M2 — no
  resolver call, no map key). Do not spawn `ic5`.
- **Model knob consumer (SPEC-042 M5 / SPEC-033 M14(m)).** That `model: sonnet`
  is the **default**, not a constant. If `COUNCIL_PHASE4_MODEL` is set and
  ∈ {sonnet, opus}, pass that value at **both** brief dispatches — resolve it
  once, before the wave, so the pair never splits across models. The M14 gate
  recipe (`skills/autopilot/ship-gate-council.md` §3b) is the **only writer** of
  that variable; this stage reads it and MUST NOT set it. Any other value is
  ignored with one stderr warning and the `sonnet` default (the recipe
  implements the grammar; do not re-validate it here). A direct `/council` run
  outside that recipe never sets the variable, so its Phase-4 pin stays
  `sonnet`. The escalation is the sanctioned path (SPEC-042 M5 / SPEC-033 M14(m))
  and leaves the SPEC-042 M2 P2 grammar intact: `sonnet` and `opus` are the only
  values this site can carry.
- Both roles are **BLIND to the original claims.** They receive **ONLY the
  evidence bundles** — not the original claim list, not the prior narrative,
  not each other's output. Each role reconstructs the set of claims under
  audit from the `claim_id` carried inside each bundle; it is never handed a
  separate claims list. Prosecution and defense operate on evidence alone.
  (SPEC-013 § Council tiering.)

**Output contract:**
- Prosecutor produces a brief: each claim → evidence against → requested
  verdict.
- Advocate produces a brief: each claim → evidence supporting → requested
  verdict.
- Both roles MUST NOT assert a fact unbacked by an investigator
  `tool_use_id`. Any such line MUST be struck by the engine before Phase 5.
  (SPEC-013 § Council tiering.)

The single role-parameterized prompt template `prompts/phase4-brief.md`
encodes these constraints; the engine spawns it twice (as Prosecutor and as
Devil's Advocate).

### Phase 4 — Prosecution and Defense *(dispatch driver)*

Run **iff** `plan.phases.4_prosecution_defense.skipped` is absent/false. The
engine sets `{skipped: true, reason: <why>}` on two independent conditions:
`finding[]`-shape (diff-mode — specialist findings route straight to the
Judge; see `skills/review-and-commit/SKILL.md`) and `council_tier: light`
When skipped, produce **no** brief — Phase 5 and the report record
the absence (below); never write one from the bundles to fill the gap. That
substitution is reserved for a *spawn failure* in a run where Phase 4 was
supposed to run.

Otherwise spawn exactly one Prosecutor and one Devil's Advocate in parallel.
Both are tool-less `dev-team:council-scribe` briefs and carry the P2 pin
`model: sonnet` (SPEC-042 M2 — literal pin, no resolver call, no map key;
maintainer ruling 2026-11-18).

**Phase-4 model knob — consumer clause (SPEC-042 M5 / SPEC-033 M14(m)).** The
`model: sonnet` pin at both dispatches below is the **default**, not a constant.
If `COUNCIL_PHASE4_MODEL` is set and ∈ {sonnet, opus}, use that value for both
briefs — the same value at both dispatch sites, resolved once before the wave.
The M14 gate recipe (`skills/autopilot/ship-gate-council.md` §3b) is the **only
writer** of that variable; this stage only reads it. Any other value is ignored
with one stderr warning and the `sonnet` default (SPEC-042 M5 owns the grammar;
the recipe implements it — do not re-validate it here). A direct `/council` run
outside that recipe never sets the variable, so its Phase-4 pin stays `sonnet`.
The knob is the sanctioned escalation path; it does not relax the SPEC-042 M2
grammar — `opus` and `sonnet` are the only two values it can carry.

```
# Phase-4 model pin (SPEC-042 M2 P2 default; SPEC-042 M5 knob consumer):
# if COUNCIL_PHASE4_MODEL is set and in {sonnet, opus}, pass that value to both
# briefs below. The M14 gate recipe (skills/autopilot/ship-gate-council.md §3b)
# is the only writer; any other value is ignored with one stderr warning and the
# sonnet default.
Prosecutor:
  description: "Prosecute claims against evidence"
  subagent_type: "dev-team:council-scribe"   # tool-less; tools: ""
  model: sonnet                              # P2 pin (SPEC-042 M2) default; COUNCIL_PHASE4_MODEL consumer (SPEC-042 M5)
  prompt: skills/council/prompts/phase4-brief.md
    with substitutions:
      {{ROLE}}             ← "Prosecutor"
      {{ROLE_BIAS}}        ← "You prosecute. Your default prior is the claim is
                             FALSE until the bundles overwhelmingly prove
                             otherwise. Be brutal: strike anything vague,
                             paraphrased, or that merely 'sounds right'. Demand
                             receipts."
      {{EVIDENCE_FIELD}}   ← "evidence_against"
      {{EVIDENCE_BUNDLES}} ← Borda-ranked evidence bundles from Phase 2.5
                             (or Phase 2 if Phase 2.5 was bypassed) — raw,
                             no narrative
      {{FLAVOR_DELTA}}     ← contents of skills/council/flavors/jaded-senior.md body

Devil's Advocate:
  description: "Defend claims with evidence"
  subagent_type: "dev-team:council-scribe"   # tool-less; tools: ""
  model: sonnet                              # P2 pin (SPEC-042 M2) default; COUNCIL_PHASE4_MODEL consumer (SPEC-042 M5)
  prompt: skills/council/prompts/phase4-brief.md
    with substitutions:
      {{ROLE}}             ← "Devil's Advocate"
      {{ROLE_BIAS}}        ← "You defend, to prevent prosecutor monoculture.
                             Your bias is FOR the claim: look for any defensible
                             reading of the bundles that supports it, leaning
                             VERIFIED or PARTIALLY_VERIFIED. But concede when the
                             bundles truly contradict the claim — a dishonest
                             advocate is worse than no advocate."
      {{EVIDENCE_FIELD}}   ← "evidence_for"
      {{EVIDENCE_BUNDLES}} ← Borda-ranked evidence bundles from Phase 2.5
                             (or Phase 2 if Phase 2.5 was bypassed) — raw,
                             no narrative
      {{FLAVOR_DELTA}}     ← contents of skills/council/flavors/yolo-ic.md body
```

Both roles receive evidence bundles only — not the original claims, not each
other's output, not prior narrative. They are BLIND to the original claim
list and reconstruct the claims under audit from the `claim_id` carried inside
each bundle.

Collect: prosecutor brief, advocate brief.

**Spawn failure:** if prosecutor and/or advocate spawn fails → orchestrator
writes the missing brief(s) from evidence bundles with tools; set
`degraded=true`. Protocol: `skills/council/SKILL.md` § Spawn-failure degradation.

### Phase 5 — Judgment

**Agent:** `agents/council-judge.md`. Structurally
forbidden from running tools via `tools: ""` in YAML frontmatter. (SPEC-013 § Council tiering.) **Model pin (P1):** resolve `council-judge` first (canonical
fence in § Model pins of `skills/council/model-map.md`); empty stdout → `opus`
(the Tier-default alias) — never `""`, never omitted. Every judge part of a
bundle-cap split carries that same pinned value (SPEC-042 M1). Mapping its
model MUST NOT add tools.

**Span audit preflight (CDT-605).** Before the FIRST judge part spawns, run the
strict CDT-537 span audit over the run's claims and bundles:

```bash
# lint-ok: C3,C8 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH); C8(d) on this wrapper is a bash-verified false positive ({ opens a brace group inside the $( … ) in the default)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
ENGINE_SH=$(bash "$PDH/skills/plugin-dir.sh" file skills/council/engine.sh)
STDERR_FILE=$(mktemp)
UNCOVERED=$(bash "$ENGINE_SH" span-audit --claims "<claims.json>" \
  --bundles "<bundles.json>" --head "$(git rev-parse HEAD)" 2>"$STDERR_FILE")
rc=$?
STDERR=$(cat -- "$STDERR_FILE")
rm -f -- "$STDERR_FILE"
```

`<claims.json>` is the Phase 1 claims array as emitted (the audit reads
`claim_id`, `ac_id`, `source_locator`, `verify`) and `<bundles.json>` is the
evidence-bundle array (the audit reads `tool_use_id`, `claim_id`, `file_line`,
`raw_blob`). Only claims with `verify != null` are audited. Run
`engine.sh m14-check` first: its case 11 gate is what proves the worktree
matches the audited HEAD, which is where the audit reads the quote text.

- `rc` 0 → every audited token has bundle coverage; spawn the judge wave.
- `rc` 8 → do NOT spawn a judge. `$STDERR`'s first line is
  `span-audit: case N: …` and `$UNCOVERED` is the JSON array of uncovered
  records (`claim_id`, `ac_id`, `token_class`, `token`). Route those claims
  back to Phase 2 re-collection — the judge caps each at ≤79 on the same
  missing coverage (SPEC-013 § Output Shapes), so a wave now buys a capped
  verdict nobody checks. Re-run the audit after re-collection.
- `rc` 64 → argv misuse or unusable input; fix the inputs, never a claim.

`engine.sh span-audit` is the one implementation (it wraps
`skills/council/verify-span-coverage.sh`); the Workflow path calls the same
subcommand before its judge parts (`workflow.js`). Never re-derive the checks
here.

**Engine passes to the Judge** (plan key `phases.5_judgment.inputs` is the
authoritative per-run list):

**Finalize-input assembly mandate (CDT-606).** Finalize-input assembly —
banking investigator outputs, appending the kept-bundle pool, reshaping
judge verdicts, and the pre-finalize blob check — MUST run through
`skills/council/assemble-evidence.sh` (subprocess CLI, never `source`):
`bank --output F --claim cN --out F [--salvage]`, `ndjson-append --pool F
--bundles F --claim cN`, `blob-copy --bundles F --claim cN --judge F --out F`,
`verdict-check --bundles F --judge F ...`. Ad-hoc jq/awk assembly of these
files is banned — the script carries the guarantees the hand-rolled path kept
breaking: byte-exact `jq -j` blob copy, temp+mv atomic writes, append lines
validated as objects with the required fields, a write target that resolves
to a file being read refused (exit 64), and a truncated investigator message
recovered only through `--salvage` with a stderr notice. Run `verdict-check`
after the judge wave and before `engine.sh finalize`; exit 1 names the
per-claim FAIL lines (claim, verdict, blob index) — re-shape from the judge
output, never hand-edit a blob.
1. Original claims (the list from Phase 1, not narrative summaries) — **always**
2. Evidence bundles (all bundles from Phase 2 + optional Phase 3 specialist) — **always**
3. Prosecutor brief (post-strike) — **only when Phase 4 ran**
4. Devil's Advocate brief (post-strike) — **only when Phase 4 ran**
5. Output shape flag (`verdict[]` or `finding[]`, from the active preset)

Items 3–4 are Phase-4-conditional. When Phase 4 was skipped the plan drops
them from `inputs` and sets `briefs_omitted: true` plus
`briefs_omitted_reason`; the Judge receives claims + bundles only. Passing an
empty, placeholder, or reconstructed brief in their place is forbidden.

**Judge bundle cap (2026-10-12).** One judge invocation carries the whole
rendered bundle block. When that block exceeds 64,000 bytes
(`JUDGE_BUNDLE_CAP_BYTES = 64000`, a fixed constant in `workflow.js` — no
env var, no flag), the engine splits it into claim-atomic parts and spawns
the judge once per part. Each part carries only its own claims, bundles,
and brief lines; the verdict/finding and `struck_lines` arrays are
concatenated in part order. A `raw_blob` is never cut mid-bundle; a claim
whose own bundles exceed the cap gets its own oversized part. Any failed
part degrades the whole judge (the spawn-failure path above) — a partially
judged set never reaches finalize. The judge stays tool-less: it judges
prompt content only (SPEC-013 Phase 5).

**Spawn concurrency cap (CDT-573):** the judge-parts wave is an enumerated
fleet wave. When `plan.concurrency` is set, append the contract line in
`skills/council/spawn-contract.md` once, after the fleet instruction that
spawns the parts. Unset: no line; the parts fan out as one wave.

**Verbatim dispatch verification (CDT-602):** when the run is hand-rendered
(the host has no Workflow path and the orchestrator renders prompts itself
from `prompts/*.md` + a vardump), EVERY judge dispatch — each part of a
bundle-cap split is its own dispatch — MUST pass
`bash skills/council/verify-verbatim-dispatch.sh --mode judge --template
<prompts/X.md> --vars <vardump-file> --rendered <rendered-prompt>` before
the spawn. Exit 0 → dispatch. Exit 1 → re-render from the template + vardump
from scratch (never hand-patch the rendered copy) and re-verify, bounded at
two re-render attempts; on persistent mismatch record the dispatch failure
through the spawn-failure/degraded path. Never dispatch an unverified
render; never edit the template to make a bad render pass. Workflow-path
runs (rendered by `workflow.js`) are exempt — that render is already
deterministic code. The render semantics stay single-sourced in `workflow.js`;
this fence verifies bytes only.

**Engine expects from the Judge:**

The verdict / finding / evidence schema below is the operational copy; the
canonical schema is normatively defined in
`specs/core/SPEC-013-adversarial-council-tribunal.md`.

For `verdict[]`-shape runs, a list of records:

```
verdict := {
  claim: string,                                             // original claim text
  verdict: "VERIFIED" | "PARTIALLY_VERIFIED" | "UNVERIFIED"
         | "CONTRADICTED" | "FABRICATED",
  confidence: integer 0..100,
  evidence_blob: string                                      // raw inline blob
         // MUST be a verbatim substring of exactly ONE bundle's raw_blob;
         // MUST NOT be a concatenation, join, or splice of two
         // or more bundles — the engine strikes the verdict (CDT-574)
}
```

For `finding[]`-shape runs (diff-mode), a list of records:

```
finding := {
  file: string,
  line: integer,
  severity: "critical" | "warning" | "nitpick",
  category: string,                                          // from specialist flavor
  description: string,
  suggestion: string,
  confidence: integer 0..100,
  tool_use_id: string                                        // MANDATORY
}
```

The fixed taxonomies above are enforced by the engine: any verdict with a
value outside the five-term set MUST be rejected and struck; any finding
with a severity outside the three-term set MUST be struck. (SPEC-013 § Council tiering.)

**Strike rule (engine-enforced after Judge returns):**
- Any verdict or finding line missing an inline raw evidence blob MUST be
  struck. (SPEC-013 § Council tiering.)
- Any line whose quoted citation does not appear verbatim in the provided
  raw blob MUST be struck.
- Any line missing a `tool_use_id` (for findings) MUST be struck. (SPEC-013 § Output Shapes.) Absent, `null`, empty, or whitespace-only `tool_use_id` counts as
  missing (after strip). Engine-generated strike reasons APPEND to pre-existing
  `struck_lines` (never replace). Strike-and-continue (exit 0); do not invent
  IDs; do not exit 7 for missing tid.
- Any line making a factual assertion not traceable to any evidence bundle
  MUST be struck.
- Struck lines MUST be preserved in an "audit trail" section of the report,
  never silently dropped. (SPEC-013 § Council tiering; treated as hard AC.)

The Judge reasoning is documented in `agents/council-judge.md` and the
`prompts/judge.md` template. This SKILL only documents what the engine
passes to and expects from the Judge — not how it decides.

**Dispatch driver (Task path) — Phase 5.**

### Phase 5 — Judgment *(dispatch driver)*

Spawn the council judge via the Task tool using the agent definition at
`agents/council-judge.md`. That file declares `tools: ""` — the empty tool
allowlist is structurally enforced; the judge cannot call any tool. Mapping
its model MUST NOT add tools. Same fence for later `council-judge` spawns
of this agent.

Before spawning @council-judge:
<!-- include: skills/model-map/spawn-fence.md agent=council-judge -->
```bash
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )
RESOLVE=$(bash "$PDH/skills/plugin-dir.sh" file skills/model-map/resolve-model.sh)
MODEL=$(bash "$RESOLVE" "council-judge")
printf '%s\n' "$MODEL"
EFFORT=$(bash "$RESOLVE" --effort "council-judge")
printf '%s\n' "$EFFORT"
```
<!-- /include -->
Bash stdout = model string.
If MODEL is non-empty: pass it as the Agent model param.
If MODEL is empty: pass `opus` — `council-judge`'s SPEC-003 § Tier-default alias (P1 floor). NEVER omit `model` at a council site; MUST NOT pass `""`.
Then `resolve-model.sh --effort` (same agent). Non-empty EFFORT → pass as Agent/Workflow `effort` param; empty → omit (MUST NOT pass `""`).
Surface resolver stderr to the user. Do not swallow.
If spawn fails attributed to the model param (invalid/unknown/unsupported model): retry once with the sibling alias `opus` (the alias chosen at pin time — never derived from the rejected string, never an omitted `model`); warn `model-map: host rejected model '<string>' for council-judge; retrying with sibling alias 'opus'`.
If spawn fails attributed to the `effort` param (invalid/unknown/unsupported effort): retry once omitting effort; warn `model-map: host rejected effort '<token>' for council-judge; retrying with inherited effort`.
Model host-reject stays independent. Ambiguous failure: do not guess; do not combinatorial-retry both params.
Other spawn failures MUST NOT be retried as a model or effort fallback.

```
description: "Judge claims from evidence"
subagent_type: "dev-team:council-judge"
model: <MODEL>                     # P1 pin: fence stdout; empty → `opus` (Tier alias)
prompt: skills/council/prompts/judge.md
  with substitutions:
    {{ORIGINAL_CLAIMS}}   ← original claim list from Phase 1 (verbatim records)
    {{EVIDENCE_BUNDLES}}  ← Borda-ranked evidence bundles from Phase 2.5
                           (or Phase 2 if Phase 2.5 was bypassed)
    {{PROSECUTOR_BRIEF}}  ← prosecutor brief (post Phase 4) when Phase 4 ran; else the
                            literal marker "NOT RUN — Phase 4 skipped (reason: <plan
                            .phases.4_prosecution_defense.reason>)"
    {{ADVOCATE_BRIEF}}    ← advocate brief (post Phase 4) when Phase 4 ran; else the same
                            "NOT RUN — Phase 4 skipped (reason: …)" marker
    {{OUTPUT_SHAPE}}      ← plan.output_shape ("verdict[]" or "finding[]")
```

Claims and evidence bundles reach the Judge on **every** run; the two briefs
are Phase-4-conditional (SPEC-013 Phase 5). An absent brief is marked `NOT
RUN`, never empty-stringed, stubbed, or reconstructed — `plan.phases
.5_judgment.inputs` lists what this run actually carries.

**Large bundle sets (judge fan-out, 2026-10-12).** A single judge prompt
holds the whole bundle block. When that block exceeds 64,000 bytes
(`JUDGE_BUNDLE_CAP_BYTES = 64000` in `workflow.js`), split the judge spawn
into claim-atomic parts:

1. Render the bundle block to a temp file and measure it with `wc -c`.
2. At or under the cap: spawn one judge as above. Done.
3. Over the cap: partition the claims, in document order, into groups whose
   bundles stay under the cap. Keep each claim's bundles together — never
   cut a `raw_blob`. A claim whose own bundles exceed the cap gets its own
   part.
4. Spawn the judge once per part. Each part gets: the part's claims only in
   `{{ORIGINAL_CLAIMS}}`, the part's bundles in `{{EVIDENCE_BUNDLES}}`, the
   brief lines whose `claim_id` is in the part, and the same
   `{{OUTPUT_SHAPE}}`. Every part spawn carries the same pinned `model` as the
   single-judge spawn above — the P1 value resolves once per role (SPEC-042 M1);
   a part never spawns unpinned and never with `model` omitted.
5. Merge the parts: `concat` the `verdicts`/`findings` arrays and the
   `struck_lines` arrays, in part order. If any spawn fails, treat the whole
   judge as failed (degraded path below) — never finalize a partially
   judged set.

The Workflow path (`workflow.js`) implements the same rule with
`partitionJudgeParts` and the same constant. The judge stays tool-less:
parts are judged from prompt content only (SPEC-013).

Receive the judge's verdict list or finding list.

**Spawn failure:** if judge spawn fails → orchestrator emits judge JSON from
evidence + briefs (do not grant tools to a spawned judge agent); set
`degraded=true`. Protocol: `skills/council/SKILL.md` § Spawn-failure degradation.

Expected schemas (canonical taxonomy/schema is normatively defined in SPEC-013; this is a quick reference):

```
verdict[]  → [{ claim, verdict, confidence, evidence_blob }]
  verdict values: VERIFIED | PARTIALLY_VERIFIED | UNVERIFIED | CONTRADICTED | FABRICATED

finding[]  → [{ file, line, severity, category, description, suggestion, confidence, tool_use_id }]
  severity values: critical | warning | nitpick
```

