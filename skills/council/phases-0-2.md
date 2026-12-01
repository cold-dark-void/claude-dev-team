<!-- /council stage body — load via SKILL.md router; read only the current stage. -->

**Stage anchor (run once per stage; fresh-shell safe):**

```bash
# Locate the dev-team plugin root (PDH). Optional CLAUDE_PLUGIN_ROOT (force path / FR #48230), else cwd only when it is the dev-team plugin itself (CDT-265), else marketplace clone (slug-free agents/pm.md), else installed cache (rank by /dev-team/<VER>/ segment, not full path; CDT-166). CDT-82: marketplace before same-version cache.
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )
printf 'PDH=%s\n' "$PDH" >&2
```

## Engine Phases

### Phase 0 — Intake

Parse args → resolve scope → resolve task id (fallback chain above) →
resolve preset (explicit or inferred) → validate `--tier` (CDT-126; absent =
`full`) → validate `--plan` path readable → load `--from-retro` anchor JSON
(missing → exit 2) → fail loud on an empty or unknown `--scope`.

User-flag mutual exclusion is not an engine check. `skills/council/SKILL.md`
Step 0.5 rejects zero or multiple scopes before preflight. The engine takes
one `--scope` value.

The engine never *grades*. `skills/council/SKILL.md` § 1.5.1 does not auto-grade
any scope, including `--diff`. An externally supplied `--council-tier` passes
through as `engine.sh preflight --tier` (§ 1.5.5). This command does not pass
`--grading-reason`. When that flag is absent, the engine synthesizes
`externally supplied tier (no grading_reason given)`. §§ 1.5.2–1.5.4 are the
shared grading procedure for other callers (the ship gate). This command does
not run them on itself. Phase 0 only records the tier and lets it select the
flavor subset and the Phase 3 / Phase 4 skips.

Diff-mode records `spec_grep: true`. The engine does not run spec-grep and
does not read `specs/**/*.md`. Spec-grep is the orchestrator's job (WP 3-01).
Finalize renders `applicable_specs` from the plan only and does not grep.
When the plan omits it, the report says none matched.

No user code runs in Phase 0. No subagents spawn. This phase is pure
validation + input assembly.

### Phase 1 — Claim Extraction

**When it runs:**
- `--session`, transcript-derived scopes: extraction runs over the transcript
  slice and produces a list of load-bearing claims.
- `--plan <path>`: extraction runs over the markdown plan file via
  `skills/council/prompts/plan-extractor.md`. Locators:
  `<plan-file>:<heading-path>:<line>`. (SPEC-013 § Command Shape & Scope; CDV-208.)
- `--diff` (diff-mode): extraction runs over the diff + applicable-specs
  bundle and produces candidate **findings** (not claims-as-assertions) —
  the finding IS the assertion in diff-mode. (SPEC-013 § Engine Architecture.)
- Single pasted claim (`"<claim>"`) and `--from-retro <anchor-id>`: extraction
  is SKIPPED — the claim is already isolated. For from-retro, claim text is
  `resolved_claim` from the anchor file; locator `retro:<anchor-id>`.
  (SPEC-013 § Output Shapes; CDV-212.)

**Output shape (structured records):**

```
claim := {
  claim: string,
  source_locator: string,   // turn id / file:line / file:heading-path:line / anchor id
  claim_type: "factual" | "causal" | "recommendation" | "behavioral"
}
```

For diff-mode the record shape is parallel but records are candidate
findings with `{file, line, description}` — Phase 5 will finalize severity
and confidence.

**Budget:**
- Default claim budget: **10** per run. Configurable per preset (not
  per-invocation in COUNCIL-001 — hardcoded default until COUNCIL-002).
- When the extraction pass produces more than the budget, claims MUST be
  ranked by load-bearing weight (highest-stakes first) and truncated to the
  budget. The report MUST note the cap and list the un-audited claims.
  (SPEC-013 § Output Shapes.)

**Implementation note:** claim extraction is performed by a Task-tool
subagent. Session/diff use `skills/council/prompts/claim-extractor.md`;
plan scope uses `skills/council/prompts/plan-extractor.md` (path from
`phases.1_claim_extraction.prompt` in the investigation plan). Extractors
are blind — raw transcript/diff/plan text only, never prior narrative or
prior verdicts. **Model pin:** the extractor is a tool-less
`dev-team:council-scribe` spawn and carries the P2 literal pin
`model: sonnet` (SPEC-042 M2 — no resolver call, no map key).

### Phase 1 — Claim Extraction *(dispatch driver)*

Run when `phases.1_claim_extraction.skip` is `false` in the investigation plan
(i.e. for `--session`, `--diff`, and `--plan` scopes). Skip for single pasted
claims and `--from-retro` — extraction is not needed when the claim is already
isolated.

Use the prompt path from `plan.phases.1_claim_extraction.prompt` (session/diff
→ `claim-extractor.md`; plan → `plan-extractor.md`).

**Session / diff** — spawn one Agent subagent:

```
description: "Extract claims from session"
subagent_type: "dev-team:council-scribe"   # tool-less; tools: ""
model: sonnet                              # P2 pin (SPEC-042 M2)
prompt: skills/council/prompts/claim-extractor.md
  with substitutions:
    {{SCOPE_TYPE}}   ← plan.scope
    {{INPUT_TEXT}}   ← raw transcript slice / diff text (artifacts only, no prior narrative);
                       in diff-mode the applicable-specs bundle is prepended/concatenated
                       into INPUT_TEXT so the spec context still reaches the extractor
    {{CLAIM_BUDGET}} ← plan.claim_budget (default 10)
```

**Plan** (`plan.scope == "plan"`) — read the plan file at `plan.scope_arg`, then:

```
description: "Extract claims from plan"
subagent_type: "dev-team:council-scribe"   # tool-less; tools: ""
model: sonnet                              # P2 pin (SPEC-042 M2)
prompt: skills/council/prompts/plan-extractor.md
  with substitutions:
    {{PLAN_PATH}}    ← plan.scope_arg (path as given to --plan)
    {{INPUT_TEXT}}   ← raw plan file contents (Read plan.scope_arg; artifacts only)
    {{CLAIM_BUDGET}} ← plan.claim_budget (default 10)
```

Pass the plan file bytes as `{{INPUT_TEXT}}` with no prepended header.
`plan-extractor.md` starts the prompt body with that text, so a locator
line is a line of the file. A header before the file shifts every line (L-19).

**From-retro / single claim** (`phases.1_claim_extraction.skip == true`) — do
not spawn an extractor.

When `plan.claims` is a non-empty array (M14 per-AC split; SPEC-013 Phase 1
"M14 per-AC split", SPEC-033 M14(g)) — consume it **verbatim**: same order,
same `claim` text, same `source_locator`, one investigation claim per array
element. Do NOT truncate, reorder, merge, reword, or re-extract; do NOT
`slice` to `plan.claim_budget` (preflight already enforced the M14 budget).
Keep the plan's `claim_id` (`c<i>`), `ac_id`, `verify` and `tool_budget` on each claim through
Phase 2–6 so verdicts can join back to ACs by the `[AC-<id>]` tag.

Else (no `plan.claims`, the pre-M14 shape) build the one-element claim list
as before:

```
claim.claim          ← plan.resolved_claim if scope is from-retro, else plan.scope_arg
claim.source_locator ← "retro:<anchor-id>" when scope is from-retro; else "cli:claim"
claim.claim_type     ← "factual"
```

When `plan.scope == "from-retro"`, optionally Read
`$MROOT/.claude/retro/anchors/<plan.scope_arg>.json` for
`evidence_for_fabrication` / `source_jsonl_path` to enrich `{{RAW_ARTIFACTS}}`
in Phase 2 (artifacts only — no prior narrative).

Receive the structured claim list: `[{ claim, source_locator, claim_type }]`
(M14 runs add `claim_id`, `ac_id`, `verify`, `tool_budget`). Plan locators use `file:heading-path:line`.
For diff-mode the records are candidate findings `{ file, line, description }`.

**Spawn failure:** if the extractor spawn fails or returns unusable output →
orchestrator performs extraction with tools; set `degraded=true`. Protocol:
`skills/council/SKILL.md` § Spawn-failure degradation.

### Phase 1.5 — Wave-plan emission (CDT-594) *(dispatch driver)*

Runs **only** when `plan.waves_pending` is a non-empty array — the capped
`session` / `plan` / `diff` scopes, where preflight could not know the claim set
(SPEC-013 § waves[], AC5/AC6). Every other run skips this step entirely: an
unset cap emits no `waves_pending` key, and a known claim set (single pasted
claim, `--from-retro`, M14 split) is already expanded in the plan at preflight.
Skipping it on those runs is required — the emitter would rewrite waves preflight
already emitted.

`waves_pending` names the waves this fence must expand before it spawns:
`phase2` and `phase2.5`. Write the Phase 1 claim list to a JSON-array file, then
call the emitter (path arguments only — claim text never reaches a command line
or stdin as code):

```bash
# PLAN_FILE was written by Step 2 to .claude/council/plan-path. Read it here.
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
PLAN_FILE=""
if [ -f "$MROOT/.claude/council/plan-path" ]; then
  PLAN_FILE=$(head -1 "$MROOT/.claude/council/plan-path")
fi
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
ENGINE_SH=$(bash "$PDH/skills/plugin-dir.sh" file skills/council/engine.sh)
CLAIMS_FILE=$(mktemp "${TMPDIR:-/tmp}/council-claims.XXXXXX.json") \
  || { echo "council error: mktemp failed for CLAIMS_FILE" >&2; exit 1; }
trap 'rm -f -- "$CLAIMS_FILE"' EXIT
# CLAIMS_FILE holds the claim records as a JSON array, in Phase 1 order:
#   [{claim, source_locator, claim_type, claim_id?}, …]
# Write it as DATA (one Write/heredoc, no eval): verbatim order, no truncation.
# Diff-mode writes the candidate findings in the same array shape.
"$ENGINE_SH" waves --plan-file "$PLAN_FILE" --claims-file "$CLAIMS_FILE"
```

The emitter reads the cap from `plan.concurrency` only, merges the `phase2` and
`phase2.5` wave objects into `$PLAN_FILE` through tmp + rename, drops each
emitted name from `waves_pending`, and prints the merged `plan.waves` on stdout.
It is idempotent: a re-run replaces its own wave objects, so a resumed run may
call it again. Phase 2 and Phase 2.5 read the plan file, not stdout.

- **Non-zero exit is a hard stop.** Print the engine's stderr verbatim and stop
  — the run has a cap and no wave plan, which is exactly the C1 incident
  (SPEC-013 AC14). Exit 64 covers a plan with no `concurrency`, a missing or
  unreadable claims file, a claims file that is not a JSON array, and an empty
  claims array: the plan is byte-unchanged. Do NOT fan out unbounded, do NOT
  drop the cap, do NOT self-verify here. A claim set the emitter rejects is a
  Phase 1 output defect: fix the claim file and re-run this step.
- **Zero-slot wave:** the emitter drops from `waves_pending` only the names it
  emitted objects for. A plan whose `plan.flavors` holds fewer than 3 entries
  expands no `phase2.5` wave at all (no claim group reaches the ≥3-bundle bar),
  so `phase2.5` stays listed with no wave objects behind it. That is a complete
  expansion, not a pending wave: Phase 2.5 finds no `phase2.5` objects, runs its
  documented bypass path, and calls nothing further. `phase2` is always emitted
  here — a non-empty claim set yields at least one `phase2` object.

`$CLAIMS_FILE` is removed by the `trap` above; no later step reads it.

### Phase 2 — Parallel Investigation

**Spawn contract:**
- **Spawn concurrency cap (CDT-573 + CDT-594):** this fence is
  wave-plan-enforced. When `plan.concurrency` is set, append the contract line
  in `skills/council/spawn-contract.md` once, after the fleet instruction,
  before the per-spawn prompts, and run the wave off `plan.waves[]`
  (`wave == "phase2"`) by § Wave-plan iteration in that file: one message per
  batch, ascending `batch`, every return awaited before the next batch. The
  plan owns the boundaries — this fence counts nothing, slices nothing,
  enumerates nothing, re-ranks nothing, and re-resolves no cap layer. A capped
  plan with no `phase2` wave means the emitter has not run: run
  § Phase 1.5 below (wave-plan emission) first; never fall back
  to a self-chosen fan-out. A batch observes no sibling-batch output. Unset:
  no `waves` key, emit no line; this fence is unchanged.
- **Model pin (SPEC-037 + SPEC-042):** resolve `finder` first (canonical fence in
  § Model pins of `skills/council/model-map.md`). Named fallback `finder`→`ic5`
  resolves `ic5` (same fence for later spawns of that agent). Empty stdout is
  **not** an omit at council sites: pass the Tier-default alias — `finder`/`ic5`
  → `sonnet`. The unnamed `general-purpose` / `"Explore"` fallbacks pin the
  literal `model: sonnet` (P2). Every investigator spawn in the chain carries an
  explicit `model`; none spawns unpinned (SPEC-042 M1/M2).
- Spawn investigators via the Task tool with
  **`subagent_type: "dev-team:finder"` preferred** (CDT-230 — `finder` is the
  shared read-only fan-out investigator; named `dev-team:*` agents delivered
  final output more reliably than bare `general-purpose` in dogfood, CDT-133).
  Fallback chain on spawn failure/refusal of the named type:
  `dev-team:ic5` → `general-purpose` → `"Explore"` (code-heavy claims may start
  at Explore). Always inject the investigator prompt template + flavor delta;
  never rely on the agent definition's default persona alone.
- **Minimum 2 investigators per claim with distinct flavor presets** (e.g.
  `paranoid-ic` + one other) to defeat monoculture. (SPEC-013 § Council tiering.)
- One task per claim per flavor — investigators MUST spawn in parallel
  within a single message, subject to Task-tool concurrency limits. With a cap
  set, "single message" means one message per batch of `plan.waves[]`, in
  `batch` order (skills/council/spawn-contract.md § Wave-plan iteration) — the
  wave is never pre-fired whole and never serialized one spawn at a time.
- Investigators MUST NOT receive prior assistant narrative, prior verdicts,
  or prior advocate/prosecutor output. They see raw artifacts only.
  (SPEC-013 § Output Shapes.)
- **Forward claim addendum (CDT-589-C4):** in plan scope, a claim whose text
  starts with `[forward] ` gets the body of
  `skills/council/forward-claim-addendum.txt` appended to its artifacts value.
  The predicate and the byte-identity rule live in the § Dispatch driver
  (Phase 2) below and `composeRawArtifacts()` in `workflow.js` (Workflow
  path). This stage does not restate them.
- Completion discipline (all council Task spawns): prompt MUST end with an
  explicit instruction to return the required JSON as the **final message**
  (not only via SendMessage/mailbox). Re-request at most twice on empty output
  before treating as spawn failure (degradation protocol).
- **Verbatim dispatch verification (CDT-602):** when the run is hand-rendered
  (the host has no Workflow path and the orchestrator renders prompts itself
  from `prompts/*.md` + flavors + a vardump), EVERY investigator dispatch
  MUST pass `bash skills/council/verify-verbatim-dispatch.sh --mode
  investigator --template <prompts/X.md> --flavor <flavors/Y.md> --vars
  <vardump-file> --rendered <rendered-prompt>` before the spawn. Exit 0 →
  dispatch. Exit 1 → re-render from the template + vardump from scratch
  (never hand-patch the rendered copy) and re-verify, bounded at two
  re-render attempts; on persistent mismatch record the dispatch failure
  through the spawn-failure/degraded path. Never dispatch an unverified
  render; never edit the template to make a bad render pass. Workflow-path
  runs (rendered by `workflow.js`) are exempt — that render is already
  deterministic code. The render semantics stay single-sourced in
  `workflow.js`; this fence verifies bytes only.

**Tool allowlist (read-only):**
`Read`, `Grep`, `Glob`, `Bash` for read commands only, MCP query tools.
No Write, Edit, MultiEdit, no Bash mutating commands. (SPEC-013 § Council tiering.)
This allowlist is injected into the Task prompt by the investigator prompt
template; Task-tool spawns do not have per-invocation tool allowlists,
so enforcement is prompt-level + strike-rule at evidence-bundle validation.

**Evidence bundle schema (required return shape):**

```
evidence_bundle := {
  tool_use_id: string,            // MANDATORY
  raw_blob: string,                // raw tool output, NOT paraphrased
  file_line: string,               // "path/to/file:42" or equivalent locator
  reproducible_command: string     // e.g. "grep -n 'foo' path/to/file"
}
```

**Validation (strike rule):** The orchestrator runs
`skills/bug-hunt/strike-bundle.sh` on each investigator bundle. Strike the
bundle when `reproducible_command` is missing, `file_line` is missing,
`raw_blob` is empty or paraphrased, or a re-run of `reproducible_command`
does not match `raw_blob`. The one M14 Verify bundle whose
`reproducible_command` equals the claim `VERIFY_COMMAND` is exempt from that
byte compare (`strike-bundle.sh --exempt-rerun`): its `raw_blob` is the
wrapper output, not a bare re-run. `tool_use_id` is a stable per-call label the
investigator assigns (`read_1`). A missing host-emitted id is not a strike
and does not by itself set `verification_mode` to `self-verified`. A kept
bundle whose re-run matches leaves `verification_mode: full` when the spawn
succeeded. `engine.sh` still strikes an empty or whitespace-only
`tool_use_id` when it packages a bundle (CDT-178). Absent, `null`, empty, or
whitespace-only `tool_use_id` counts as missing for that packaging (after
strip). Engine-generated strike reasons APPEND to pre-existing `struck_lines`
(never replace). Strike-and-continue (exit 0); do not invent host ids; do not
exit 7 for a missing host id. The engine MUST NOT accept a bundle that
paraphrases a tool output instead of inlining the raw blob. (SPEC-013 § Council tiering.)

**Intra-run tool-call cache (CDV-211; SPEC-013 SHOULD):** preflight creates
`${TMPDIR:-/tmp}/council-cache-<run_id>/` with `reads/`, `greps/`, and
`manifest.json`, and emits `cache_dir` + `run_id` on the investigation plan.
The orchestrator may pre-seed `reads/` from claim source_locators.
Investigators receive `{{CACHE_DIR}}` as a read-only path. They must not
mkdir, write, or run sha256sum, and must not invent a tool_use_id for
bytes another agent wrote (CDT-275). Finalize best-effort removes the
dir. Empty/missing cache does not change correctness.

**External investigator slot (CDV-207; SPEC-013 SHOULD):** opt-in via
`--external` / `--external=codex|gemini` on `/council` and
`/review-and-commit`. Preflight always emits `external` on the plan:
`{requested:false}` when off; when on, runs
`skills/council/external-reviewer.sh detect` (order: codex → gemini, or
pinned tool) and sets `status: available|skipped`, `tool`, `helper`,
`flavor: skills/council/flavors/external.md`. **Additive only** — never
removes an internal flavor; ≥1 internal investigator always remains.
Missing CLI / invoke failure → one-line stderr skip, continue with
internal investigators; never hard-fail solely for an external miss.
Orchestrator runs `external-reviewer.sh run` once in Phase 2 (or
review-and-commit Phase 1 specialists) and merges the normalized
`evidence_bundle` / `findings[]` (`tool_use_id` form
`external:<tool>:<hash>`). CLI parse isolation lives only in the helper.

### Phase 2 — Parallel Investigation *(dispatch driver)*

For each claim from Phase 1 (or the single pasted / from-retro claim), spawn at
least 2 investigator Task subagents in parallel with distinct flavor presets.
Minimum: `paranoid-ic` flavor + at least one other (generic preset:
`skeptic-ic`) to prevent monoculture. Use `plan.flavors` to determine which
flavors to spawn. `jaded-senior` is the prosecutor flavor, not a Phase 2
investigator.
A caller MAY append flavor names to `plan.flavors` after preflight; investigator.md output schema always wins over a flavor’s `output_shape_constraint`.

**Optional cache seed (CDV-211):** before spawning investigators, when
`plan.cache_dir` is set, the orchestrator may pre-seed a read-only cache
from claim `source_locator`s. Investigators must not mkdir, write, or hash
that cache. For each unique path-like locator (strip
`:line` / `:heading-path:line` suffixes when present; skip non-file locators
like turn ids / `retro:…`):

```bash
# PLAN_FILE was written by Step 2 to .claude/council/plan-path. Read it here.
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
PLAN_FILE=""
if [ -f "$MROOT/.claude/council/plan-path" ]; then
  PLAN_FILE=$(head -1 "$MROOT/.claude/council/plan-path")
fi
CACHE_DIR=$(jq -r '.cache_dir // empty' "$PLAN_FILE")
# for each unique file path P that exists and is readable:
key=$(printf '%s' "$P" | sha256sum | awk '{print $1}')
mkdir -p "$CACHE_DIR/reads"
# only write on miss — do not overwrite peer-written entries mid-run
[ -s "$CACHE_DIR/reads/$key.txt" ] || cat -- "$P" > "$CACHE_DIR/reads/$key.txt" 2>/dev/null || true
```
Empty/missing seed is fine — correctness unchanged. Do not seed narrative.

Spawn pattern (one Agent per claim per flavor). Same fence for later `finder`
spawns of this agent. Named fallback `finder`→`ic5`: re-run the `ic5`
fence (empty stdout → `sonnet`, ic5's Tier alias). Unnamed /
`general-purpose` / Explore: pin `model: sonnet` (P2 — SPEC-042 M2). Every
fallback spawn carries an explicit pin: the chain never falls back to an
unpinned spawn.

Before spawning @finder:
<!-- include: skills/model-map/spawn-fence.md agent=finder -->
```bash
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )
RESOLVE=$(bash "$PDH/skills/plugin-dir.sh" file skills/model-map/resolve-model.sh)
MODEL=$(bash "$RESOLVE" "finder")
printf '%s\n' "$MODEL"
EFFORT=$(bash "$RESOLVE" --effort "finder")
printf '%s\n' "$EFFORT"
```
<!-- /include -->
Bash stdout = model string.
If MODEL is non-empty: pass it as the Agent model param.
If MODEL is empty: pass `sonnet` — `finder`'s SPEC-003 § Tier-default alias (P1 floor). NEVER omit `model` at a council site; MUST NOT pass `""`.
Then `resolve-model.sh --effort` (same agent). Non-empty EFFORT → pass as Agent/Workflow `effort` param; empty → omit (MUST NOT pass `""`).
Surface resolver stderr to the user. Do not swallow.
If spawn fails attributed to the model param (invalid/unknown/unsupported model): retry once with the sibling alias `sonnet` (the alias chosen at pin time — never derived from the rejected string, never an omitted `model`); warn `model-map: host rejected model '<string>' for finder; retrying with sibling alias 'sonnet'`.
If spawn fails attributed to the `effort` param (invalid/unknown/unsupported effort): retry once omitting effort; warn `model-map: host rejected effort '<token>' for finder; retrying with inherited effort`.
Model host-reject stays independent. Ambiguous failure: do not guess; do not combinatorial-retry both params.
Other spawn failures MUST NOT be retried as a model or effort fallback.

```
description: "Investigate claim <N> (<flavor>)"
subagent_type: "dev-team:finder"   # prefer named; fallback ic5 → general-purpose → Explore
model: <MODEL>                     # P1 pin: fence stdout; empty → `sonnet`. Fallbacks: ic5 → its fence value (empty → `sonnet`); general-purpose / Explore → `sonnet`
prompt: skills/council/prompts/investigator.md
  with substitutions:
    {{CLAIM_TEXT}}     ← claim.claim (verbatim)
    {{SOURCE_LOCATOR}} ← claim.source_locator
    {{RAW_ARTIFACTS}}  ← raw files / logs / diff / anchor evidence (artifacts only),
                         plus the forward-claim addendum when the claim is tagged (below)
    {{FLAVOR_DELTA}}   ← contents of skills/council/flavors/<flavor>.md body
    {{CACHE_DIR}}      ← plan.cache_dir (per-run council-cache under TMPDIR)
    {{TOOL_BUDGET}}    ← claim.tool_budget, else 5
    {{VERIFY_COMMAND}} ← claim.verify, else empty
    # tool allowlist is fixed in the investigator prompt body (not substituted)
```

**Forward claim addendum (CDT-589-C4; SPEC-013 Phase 2).** This is the Task-path
contract for the seam the Workflow path implements in `composeRawArtifacts()`
(`skills/council/workflow.js`). Same predicate, one addendum body. Before the
spawn, when `plan.scope` is `plan` **and** `claim.claim` starts with the literal
10-character prefix `[forward] ` (left bracket, `forward`, right bracket, space):
append the body of `skills/council/forward-claim-addendum.txt` to that claim's
`RAW_ARTIFACTS` value, on its own line after the artifacts (addendum only when
there are no artifacts). Read the file; do not retype it. For an untagged claim,
or any other scope (`claim`, `session`, `diff`, `from-retro`, `blind`, M14
ship-gate), render `RAW_ARTIFACTS` unchanged — byte-identical to today. Never
put the addendum in `investigator.md`, in a flavor file, or in a new preset.
`CLAIM_TEXT` keeps the prefix verbatim.

Section blocks: SPEC-013 Engine Architecture; remove `{{#VERIFY_COMMAND}}`…`{{/VERIFY_COMMAND}}` when empty, else remove the marker lines only.

**Blindness invariant:** do NOT pass prior assistant narrative, prior
verdicts, or prior advocate/prosecutor output to any investigator. Raw
artifacts only. Cache is shared across investigators of this run only.

Collect evidence bundles. Required schema per bundle:
```
{ tool_use_id, raw_blob, file_line, reproducible_command }
```

Bundles missing `tool_use_id` are treated as "no evidence collected" for
that claim. Do not discard them yet — pass the full set to Phase 4 and let
the engine finalize strike accounting.

**Spawn failure:** if any investigator spawn fails or returns unusable
output → orchestrator self-verifies that claim/flavor with tools; keep
usable peer bundles; set `degraded=true`. If all spawns fail and
self-verify yields ≥1 bundle, continue. Protocol:
`skills/council/SKILL.md` § Spawn-failure degradation.

**External investigator slot (CDV-207; optional, additive):**

When `plan.external.requested == true`, after internal investigator spawns
(never instead of them — ≥1 internal flavor always remains):

1. If `plan.external.status != "available"` (no CLI / detect skip): print
   one-line notice from `plan.external.reason` (or
   `external-reviewer: skip — no CLI`) and continue with internal bundles
   only. **Never** hard-fail solely for an external miss.
2. If available, invoke the helper (one slot per run, not per claim×flavor):

```bash
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
EXT_SH=$(bash "$PDH/skills/plugin-dir.sh" file skills/council/external-reviewer.sh)
# ARTIFACTS_FILE holds the raw claim or diff text for this run. Write it
# before the helper. Removed on exit.
ARTIFACTS_FILE=$(mktemp "${TMPDIR:-/tmp}/council-artifacts.XXXXXX") \
  || { echo "council: mktemp failed for ARTIFACTS_FILE — skipping external"; ARTIFACTS_FILE=""; }
EXT_OUT=$(mktemp "${TMPDIR:-/tmp}/council-ext.XXXXXX.json") \
  || { echo "council: mktemp failed for external slot — skipping"; EXT_OUT=""; }
if [ -n "$EXT_OUT" ] && [ -n "$ARTIFACTS_FILE" ] && [ -x "$EXT_SH" ]; then
  # PLAN_FILE was written by Step 2 to .claude/council/plan-path. Read it here.
  _gc=$(git rev-parse --git-common-dir 2>/dev/null) \
    && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
    || MROOT=$(pwd)
  PLAN_FILE=""
  if [ -f "$MROOT/.claude/council/plan-path" ]; then
    PLAN_FILE=$(head -1 "$MROOT/.claude/council/plan-path")
  fi
  _ext_tool=$(jq -r '.external.tool // "auto"' "$PLAN_FILE")
  _ext_shape=$(jq -r '.output_shape' "$PLAN_FILE")
  bash "$EXT_SH" run \
    --tool "$_ext_tool" \
    --claim "<primary claim text or diff summary>" \
    --artifacts-file "$ARTIFACTS_FILE" \
    --output-shape "$_ext_shape" \
    --out "$EXT_OUT" || true
  # Merge from EXT_OUT before the rm: if status==ok and evidence_bundle
  # present, append to Phase 2 set tagged investigator: "external:<tool>".
  # findings[] (diff-mode) merge into candidate findings.
  # status skipped|error → notice only; continue.
fi
[ -n "${EXT_OUT:-}" ] && rm -f -- "$EXT_OUT"
[ -n "${ARTIFACTS_FILE:-}" ] && rm -f -- "$ARTIFACTS_FILE"
```

Detection order inside the helper: `codex` then `gemini` (first wins), or
the pinned tool from `--external=codex|gemini`. Flavor constraints live in
`skills/council/flavors/external.md`. Adapter isolation: CLI stdout parse
lives only in `external-reviewer.sh` (normalize → evidence_bundle/finding).

### Spawn-failure degradation

**Trigger:** any required Task spawn for Phase 1 (extractor), Phase 2
(investigators), Phase 2.5 (cross-reviewers), Phase 4 (prosecutor/advocate),
Phase 5 (judge), or diff-mode specialists fails or returns unusable output
(rate-limit, refusal, empty/malformed — any unusable spawn).

**Action:** the **orchestrator** (session driving `/council` or
`/review-and-commit`) performs that role's work with real tools. Exception:
do not grant tools to a spawned judge agent — if the judge cannot spawn,
the orchestrator emits judge JSON itself (still tool-backed evidence only).

**Actor rule (AC4):** self-verify is always the orchestrator — never the
implementer of the code under audit. Never ship on implementer self-validation.

**Partial fleet (AC5):** if some spawns succeed and others fail, keep usable
returns; self-verify only the missing roles; still mark the run degraded.

**Finalize:** when any role was self-verified, pass
`--verification-mode self-verified` to `engine.sh finalize`. Default (all
spawns OK) is `full` / omit the flag.

**Marker (exact string):** `self-verified — refuters unavailable` — rendered
in the report Summary banner and `verification_mode` frontmatter when
degraded. Full runs have no banner.

**Exit 5:** still applies when evidence is empty **and** no self-verify path
produced usable bundles. Self-verify that yields ≥1 bundle continues finalize.

*Traceability:* SPEC-013 Spawn-failure degradation (CDV-199). Single protocol
home — the Task-path phase drivers (this file, `phases-4-5.md`,
`phases-blind.md`, `phases-6-7.md`) and `skills/review-and-commit/SKILL.md`
cite this section; do not restate a second protocol.
