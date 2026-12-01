<!-- /council stage body — load via SKILL.md router; read only the current stage. -->

**Stage anchor (run once per stage; fresh-shell safe):**

```bash
# Locate the dev-team plugin root (PDH). Optional CLAUDE_PLUGIN_ROOT (force path / FR #48230), else cwd only when it is the dev-team plugin itself (CDT-265), else marketplace clone (slug-free agents/pm.md), else installed cache (rank by /dev-team/<VER>/ segment, not full path; CDT-166). CDT-82: marketplace before same-version cache.
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )
printf 'PDH=%s\n' "$PDH" >&2
```

### Workflow execution path *(CDV-196)*

Optional second transport for Phases 1–5. **Default remains** the Task-spawn
path documented above plus `engine.sh` preflight/finalize. Workflow activates
only on explicit opt-in.

| Opt-in | Behavior |
|--------|----------|
| neither `--workflow` nor `COUNCIL_WORKFLOW=1` | engine.sh + Task path only (byte-for-byte today) |
| `--workflow` **or** `COUNCIL_WORKFLOW=1` | capability probe → Workflow path if available |
| opt-in + probe fail / Workflow unavailable | stderr `council: Workflow unavailable; falling back to engine.sh` → Task path; **not** a degraded report (`verification_mode: full`) |
| opt-in + `council_tier: light` (CDT-126) | stderr `council: council_tier=light unsupported on the Workflow path; falling back to engine.sh` → Task path. `workflow.js` prints that same line and exits 2 if invoked with `light`. The Workflow path is `full`-only. Never a silent upgrade to `full`. |
| `COUNCIL_WORKFLOW_FORCE_FALLBACK=1` | forces probe fail (test harness) |

**Driver:** `skills/council/workflow.js` (schemas in `workflow-schemas.js`).
Capability probe: `skills/council/workflow-probe.sh`.

**Shared finalize (parity):** Workflow path writes handoff JSON under
`council-wf-*` in TMPDIR, then removes that directory on every exit
(including exit 2). It calls existing:

```
engine.sh finalize --plan-file P --evidence-file E --judge-output J
  [--verification-mode full|self-verified]
  [--cross-review-status …] [--cross-review-rankings …] [--cross-review-scores …]
  [--tokens-file PATH]
```

No dual report/index renderers. Downstream (TaskCompleted, `/retro`) cannot
tell which path produced a run.

**No PYREPAIR on Workflow path:** schema-forced `agent()` output only. Schema
violation → step failure → retry-or-self-verify (CDV-199), never silent repair.
The engine.sh Task path keeps `repair_json_file` / `PYREPAIR` for free-form JSON.

**Judge tool-less:** judgment step uses `agentType: 'dev-team:council-judge'`
(plugin-qualified as installed); empty tools from `agents/council-judge.md`.

**Model pins (SPEC-042):** every `agent()` entry on this path carries an
explicit `model` — P1 roles resolve through the same `resolve-model.sh`
subprocess with the Tier-alias floor, P2 scribe-class sites pin `sonnet`, and a
host-rejected model retries once with the sibling alias (never omitted). The
value MUST equal the Task-path value for the same role and run (parity).
Contract: SPEC-042 M3/M4 — this stage cites it, it does not restate it.

**Single-source prompts/flavors:** `workflow.js` loads `prompts/*` and
`flavors/*` at runtime and substitutes the same `{{VARS}}` as
the Task-path fences (`phases-0-2.md`, `phases-4-5.md`,
`phases-blind.md`, `phases-6-7.md`) / each prompt's `## Variables` table. No
forked bodies.

**CDV-199 degradation:** on unusable `agent()` result, the workflow driver
(orchestrator-equivalent) performs the missing role's work (never grant tools
to a judge persona) and passes `--verification-mode self-verified` to finalize.
Marker string is rendered only by engine finalize — `workflow.js` MUST NOT
retype `self-verified — refuters unavailable`. See § Spawn-failure degradation.

**Args guard (shared with CDV-197):**
`typeof args === 'string' ? JSON.parse(args) : args` — Workflow may deliver
arguments as a JSON-encoded string. Distinct from CDV-197 (`/debug ticket`
promotion); share convention only.

**Token summary (SHOULD, CDV-204):** both paths feed optional per-phase usage
into shared finalize via `--tokens-file` (see Phase 6). Workflow passes
`--tokens-file` only when the caller already has a tokens file. It does not
invent one. Task path is best-effort envelope scrape.
Missing harness fields → omit Tokens block (never invent `0`).

**Phase 3 and `--external` (CDT-275):** workflow does not run them. If the
caller sets `phase3` or `external`, `workflow.js` prints one stderr line
`council: Phase 3 and --external are the Task path (skills/council/SKILL.md)`
and exits 2 before it writes a handoff. Use `skills/council/SKILL.md` Step 2.5 and the
Task-path stage files. Do not treat a workflow report as having run those
options.

**Callers:** `skills/council/SKILL.md` and `skills/review-and-commit/SKILL.md`
honor the same opt-in + fallback. Diff-mode (`finding[]`) skips Phase 4 on
both paths.

*Traceability:* SPEC-013 Council-on-Workflow execution path (CDV-196).

### Blind-review path (`--blind`, CDT-46-C3)

Absorbs the former `/blind-review` multi-team peer-review engine into
`/council` as a first-class **scope flag**. Distinct execution path: does
**not** run tribunal Phases 1–5, does **not** call `engine.sh`
preflight/finalize, does **not** use Workflow. Clustering + confidence
tiering **is** the council verdict for this path.

**Entry:** `skills/council/SKILL.md` Step 0.5 routes `--blind` here and skips
Steps 1–6 tribunal. Dispatch surface + substitutions live in the B0–B7 driver
below.

**Spawn contract:**
- **Spawn concurrency cap (CDT-573):** when `plan.concurrency` is set, append
  the contract line in `skills/council/spawn-contract.md` once, after the fleet
  instruction, before the per-reviewer prompts. Unset: emit no line; this fence
  is unchanged.
- **N unconstrained** reviewers (`--teams`, default 3); team IDs `U1..UN`;
  prompt `prompts/blind-scribe.md` on `dev-team:council-scribe` (tool-less)
  with the P2 literal pin `model: sonnet` (SPEC-042 M2).
  Bug-hunt still uses `prompts/unconstrained-reviewer.md`.
- **M lens-differentiated** reviewers (`--lenses`, default
  `security,contributor,spec`); team IDs `L-<lens>`; same
  `prompts/blind-scribe.md` with `{{FLAVOR_DELTA}}` = lens-delta paragraph
  (value is **not** a tribunal flavor file — see Lens delta library below).
  Bug-hunt still uses `prompts/lens-reviewer.md`.
- Available lenses: `security`, `contributor`, `spec`, `architecture`, `logic`
- **Single parallel wave** for all N+M reviewers — never sequential fan-out.
  Under a Spawn concurrency cap the wave is batch-synchronous; a batch MUST NOT
  observe sibling-batch output (blindness rule, not a speed rule).
- File list from `--target <path>` when set, else full project tracked files
  under WTROOT (`skills/council/blind-file-list.sh`; not MROOT). Same
  lockfile/vendor excludes on `--target` and on the full tree. Empty list
  fails loud. An untracked target falls through to `find`.
- After collection: namespace findings with team ID; drop malformed (missing
  Category/Severity/Files/Claim/Evidence — no repair)
- Spawn **one** quorum analyst (`prompts/quorum-analyst.md`) over all
  namespaced findings → semantic clusters with tiers. Tool-less
  `dev-team:council-scribe` with the P2 literal pin `model: sonnet`
  (SPEC-042 M2). Every reviewer and the analyst carry an explicit `model`;
  the blind wave never spawns unpinned.

**Confidence tiers:**
| Tier | Condition |
|------|-----------|
| 1 | Cross-cohort (≥1 unconstrained AND ≥1 lens) AND ≥2 distinct teams |
| 2 | Same-cohort consensus (≥2 teams, not cross-cohort) |
| 3 | Single-team minority |

**SEVER Tier-1 self-recursion (mandatory):** Tier-1 consensus clusters emit
**directly as council findings** in the blind-path report. MUST NOT invoke
`/council`, MUST NOT re-enter the tribunal pipeline, MUST NOT reverse-validate
via a nested council run. The former `--no-council` flag is removed — there
is nothing to skip. Tier 2 and Tier 3 appear in the report without a second
pass.

**Report:** written at the path `engine.sh report-path <slug>` returns,
`.claude/council/<YYYY-MM-DD>-<slug>[-<N>].md` under shared MROOT (git
common dir, not the linked worktree); create parent if absent. Contents: scope/target, team manifest, tiered
clusters (claim, evidence, severity, category, team count, source finding
IDs), quorum summary, per-team summaries, dropped-malformed count.
**Output shape:** findings-shaped for presentation; TaskCompleted MUST treat
blind-path runs as **gate-ignored** — prefer unbound reports (no `task_id` /
no qualifying index row). Reason is unbound / no qualifying row / both-null
conf, **not** "the hook ignores `finding[]`" (tribunal `finding[]` rows with
non-null `max_finding_confidence` are dual-shape pass signals per SPEC-002).
Do not write an index row that satisfies `requires_council`.

**Hard fails:** `--teams`/`--lenses`/`--target` without `--blind`; `--blind`
combined with another scope; unknown lens; missing target path; non-positive
`--teams`.

### B0 — Defaults and lens library

```
TEAMS   = N from --teams (default 3)
LENSES  = comma list from --lenses (default security,contributor,spec)
TARGET  = path from --target (default empty = full project)
```

Resolve each lens's `{{FLAVOR_DELTA}}` from the blind-path lens library in
this file's § Lens delta library
(security, contributor, spec, architecture, logic). Unknown lens → hard fail
(Step 0.5).

### B1 — Build file list

```bash
WTROOT=$(git rev-parse --show-toplevel 2>/dev/null || pwd)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
LIST_SH=$(bash "$PDH/skills/plugin-dir.sh" file skills/council/blind-file-list.sh)
# WTROOT file list. MROOT is only the report directory.
# Helper exits non-zero on an empty list; do not swallow that.
if [ -n "$TARGET" ]; then
  FILE_LIST=$(bash "$LIST_SH" "$TARGET") || exit $?
  SCOPE_NOTE="Review files under: $TARGET"
else
  FILE_LIST=$(bash "$LIST_SH") || exit $?
  SCOPE_NOTE="Review the full project (all tracked files listed below)."
fi
# Preload file text for the tool-less scribe. Cap 20 files, 8192 bytes each.
# A missing file is one stderr line, not a crash.
FILE_TEXT=""
_n=0
while IFS= read -r _p || [ -n "${_p:-}" ]; do
  [ -n "$_p" ] || continue
  _n=$((_n + 1))
  if [ "$_n" -gt 20 ]; then
    echo "council: blind file text capped at 20 files" >&2
    break
  fi
  if [ ! -f "$_p" ]; then
    echo "council: skip missing file: $_p" >&2
    continue
  fi
  _chunk=$(head -c 8192 -- "$_p") || {
    echo "council: skip unreadable file: $_p" >&2
    continue
  }
  FILE_TEXT="${FILE_TEXT}===== ${_p} ====="$'\n'"${_chunk}"$'\n'
done <<EOF
$FILE_LIST
EOF
```

Print brief summary:

```
Scope: <full project | $TARGET>
Teams: $TEAMS unconstrained + M lens (<lens names>)
Total reviewers: $((TEAMS + M))
```

### B2 — Parallel reviewer fan-out (single wave)

Spawn all unconstrained and lens reviewers in one message so they run in
parallel and none sees another's output. Every reviewer is a tool-less
`dev-team:council-scribe` and carries the P2 pin `model: sonnet` (SPEC-042
M2 — literal pin, no resolver call, no map key).

**Unconstrained** — for each index `1..TEAMS`:

```
description: "Blind review unconstrained U<N>"
subagent_type: "dev-team:council-scribe"   # tool-less; tools: ""
model: sonnet                              # P2 pin (SPEC-042 M2)
prompt: skills/council/prompts/blind-scribe.md
  with substitutions:
    {{TEAM_ID}}      ← U<N> (U1, U2, …)
    {{LENS_NAME}}    ← none
    {{FLAVOR_DELTA}} ← empty (no lens)
    {{FILE_LIST}}    ← FILE_LIST from B1
    {{PROJECT_ROOT}} ← $WTROOT
    {{SCOPE_NOTE}}   ← SCOPE_NOTE from B1
    {{FILE_TEXT}}    ← FILE_TEXT from B1 (20 files, head -c 8192 each)
    {{DATA_NONCE}}   ← skills/lib/prompt-frame.sh nonce; prompt-frame.sh strip FILE_TEXT and FILE_LIST first
```

**Lens** — for each lens in LENSES:

```
description: "Blind review lens L-<lens>"
subagent_type: "dev-team:council-scribe"   # tool-less; tools: ""
model: sonnet                              # P2 pin (SPEC-042 M2)
prompt: skills/council/prompts/blind-scribe.md
  with substitutions:
    {{TEAM_ID}}      ← L-<lens> (e.g. L-security)
    {{LENS_NAME}}    ← lens name
    {{FLAVOR_DELTA}} ← lens-delta paragraph from SKILL.md lens library
    {{FILE_LIST}}    ← FILE_LIST from B1
    {{PROJECT_ROOT}} ← $WTROOT
    {{SCOPE_NOTE}}   ← SCOPE_NOTE from B1
    {{FILE_TEXT}}    ← FILE_TEXT from B1 (20 files, head -c 8192 each)
    {{DATA_NONCE}}   ← skills/lib/prompt-frame.sh nonce; prompt-frame.sh strip FILE_TEXT and FILE_LIST first
```

All reviewers: `Output mode: terse`. Collect FINDING-NNN blocks + SUMMARY
per team.

### B3 — Namespace and validate findings

Prefix every FINDING-NNN with team ID (`U1-FINDING-001`,
`L-security-FINDING-001`, …). Discard findings missing Category, Severity,
Files, Claim, or Evidence — drop, do not repair. Count dropped.

### B4 — Quorum analyst (clustering)

Spawn ONE quorum analyst — tool-less `dev-team:council-scribe` with the P2 pin
`model: sonnet` (SPEC-042 M2):

```
description: "Blind review quorum analysis"
subagent_type: "dev-team:council-scribe"   # tool-less; tools: ""
model: sonnet                              # P2 pin (SPEC-042 M2)
prompt: skills/council/prompts/quorum-analyst.md
  with substitutions:
    {{ALL_FINDINGS}}         ← namespaced FINDING blocks (=== TEAM <id> === headers)
    {{TEAM_MANIFEST}}        ← team IDs + type (unconstrained|lens)
    {{UNCONSTRAINED_TEAMS}}  ← comma-separated U* IDs
    {{LENS_TEAMS}}           ← comma-separated L-* IDs
    {{TOTAL_TEAMS}}          ← TEAMS + M
    {{DATA_NONCE}}           ← skills/lib/prompt-frame.sh nonce; prompt-frame.sh strip ALL_FINDINGS first
```

Collect CLUSTER-NNN blocks (Tier 1/2/3) + QUORUM-SUMMARY.

### B5 — Emit findings (no recursive council)

**Tier-1 clusters → council findings directly.** Do **not** call `/council`,
do **not** re-enter tribunal Phases 1–5, do **not** reverse-validate via a
second council run. Clustering + tiering is the verdict for this path.

Include Tier 2 and Tier 3 in the report (sorted Tier 1 → 2 → 3) without a
second pass.

### B6 — Write report

```bash
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
ENGINE_SH=$(bash "$PDH/skills/plugin-dir.sh" file skills/council/engine.sh)
SLUG="blind"
[ -n "$TARGET" ] && SLUG="blind-$(basename "$TARGET" | tr -c 'a-zA-Z0-9' '-' | tr -s '-' | sed 's/-$//')"
REPORT_PATH=$("$ENGINE_SH" report-path "$SLUG") \
  || { echo "council error: report path exhausted" >&2; exit 9; }
mkdir -p "$MROOT/.claude/council"
```

`engine.sh report-path` is the single source for the blind-path filename —
it resolves the UTC date and probes `-2`..`-99` for a free same-day
candidate, printing the first one (SPEC-013 Phase 6 "Report no-overwrite";
SPEC-013 § "Council-on-Workflow execution path" report parity). It only
probes: the blind path's own write below is not an exclusive create, so a
second run can still race it. Exits 9 (report path exhausted) when every
candidate up to -99 is taken; do not hand-roll the date/slug formula here.

Report body:

```markdown
# Council Blind Review — <date>

**Scope:** <full project | target path>
**Teams:** U1..UN (unconstrained), L-<lens>, ... (lens)
**Total reviewers:** N
**Output shape:** finding[] (gate-ignored; not a fabrication audit)
**Tier-1 reverse-validation:** none (severed — clusters emit as findings)

---

## Tier 1 — Cross-cohort consensus (≥2 teams, both cohorts)

### CLUSTER-001 — <Severity> — <Category>
**Count:** N/<total> teams | **Teams:** U1, L-security
**Claim:** <claim>
**Evidence:** <evidence>
**Source findings:** U1-FINDING-003, L-security-FINDING-001

...

---

## Tier 2 — Same-cohort consensus (≥2 teams, not cross-cohort)

...

---

## Tier 3 — Minority findings (single team)

...

---

## Quorum Summary

<QUORUM-SUMMARY>

---

## Per-team summaries

### U1
<SUMMARY>

...

---

## Dropped findings

N findings dropped (malformed).
```

Do **not** write an `index.json` row that would satisfy `requires_council`
(findings-shaped / gate-ignored). Unbound report only unless a later ticket
defines a blind index schema with null max_verdict_confidence.

### B7 — Present to user

```
Blind council complete.

Report: <relative path under .claude/council/>

Summary:
  Tier 1 (cross-cohort ≥2 teams): N clusters
  Tier 2 (same-cohort ≥2 teams):  N clusters
  Tier 3 (single team):           N clusters

Top findings:
  [CLUSTER-001] <severity> — <claim> (N/M teams)
  ...
  (showing top 5 Tier 1+2 only)

Tier-1 reverse-validation: none (severed — clusters are findings)
```

### Blind-path rules

1. You do NOT write findings — orchestrate, collect, present.
2. All reviewer teams spawn in a single parallel wave.
3. Quorum analyst sees all findings (not blind).
4. **No second `/council`** on Tier 1 (or any tier).
5. Report always written even if a team returns 0 findings or quorum yields
   no clusters (then raw per-team summaries only).
6. Spawn failure on a reviewer: note team as 0 findings / self-verify that
   slot if critical; continue. Marker if needed:
   `self-verified — refuters unavailable` (orchestrator only).

#### Lens delta library

Inject the matching paragraph as `{{FLAVOR_DELTA}}` in `blind-scribe.md`
(council) and in `lens-reviewer.md` (bug-hunt).

**security**
```
You are reviewing from an attacker's perspective. Your mental model: what
inputs are unvalidated or unescaped? Look for injection risks (SQL, shell,
HTML/XSS, path traversal, template injection), broken authentication or
authorization, insecure deserialization, sensitive data exposure, hardcoded
secrets, race conditions under concurrent access, and places where the system
silently does the wrong thing instead of failing loudly. Trust boundaries
between components matter too. Security is your angle — but you review
EVERYTHING, not just security-adjacent files.
```

**contributor**
```
You just cloned this repo and need to understand and use it. Your mental model:
what is missing from documentation? What is inconsistent between similar
commands or components? What would trip up someone new? Are cross-references
between files correct? Are setup instructions complete? Is error output
helpful? Contributor experience is your angle — but you review EVERYTHING.
```

**spec**
```
You are checking whether the code honours its stated contracts. "Contracts"
means whatever the project uses to describe intended behaviour: formal spec
files, README guarantees, OpenAPI/JSON Schema definitions, docstrings,
inline comments that say "always", "never", "must", or "guaranteed". Your
mental model: find the gap between what is promised and what is delivered.
Flag missing implementations, contradictions between contract documents, and
code behaviour that is undocumented or contradicts the stated contract.
Contract compliance is your angle — but you review EVERYTHING.
```

**architecture**
```
You are evaluating design soundness. Your mental model: are abstractions at
the right level? Are responsibilities correctly separated? Is there tight
coupling that will cause maintenance pain? Are there design patterns that
are applied inconsistently? Architecture is your angle — but you review
EVERYTHING.
```

**logic**
```
You are hunting correctness bugs. Your mental model: off-by-ones, wrong
operator precedence, variables used before assignment, dead code paths,
error handling that swallows failures, race conditions, incorrect assumptions
about data types or ranges. Logic correctness is your angle — but you review
EVERYTHING.
```

*Traceability:* SPEC-013 Blind-review path (CDT-46-C3); Test 22.

### Phase 2.5 — Blind Cross-Review

Anonymized peer-ranking of the Phase 2 evidence bundles by the investigators
themselves, aggregated by Borda count into a consensus quality score per
bundle. This phase is implemented in the council pipeline (driven by the
Phase 2.5 dispatch driver below; its Cross-Review section is rendered into both
`templates/report-verdict.md` and `templates/report-finding.md` — Phase 2.5 is
not shape-gated; the reviewer prompt is `prompts/cross-reviewer.md`).

**Spawn contract:**
- **Spawn concurrency cap (CDT-573 + CDT-594):** this fence is
  wave-plan-enforced. When `plan.concurrency` is set, append the contract line
  in `skills/council/spawn-contract.md` once, after the fleet instruction, and
  run the wave off `plan.waves[]` (`wave == "phase2.5"`) by § Wave-plan
  iteration in that file: one message per batch, ascending `batch`, every
  return awaited before the next batch. The plan owns the boundaries — this
  fence counts nothing, slices nothing, and re-resolves no cap layer. Each
  slot is claim-keyed (`claim_index` / `claim_id`), so it maps to that claim
  group's cross-reviewer; batches never merge across claim groups any more than
  across waves. This fence calls no emitter: the Phase 1.5 call
  (`skills/council/phases-0-2.md` § Phase 1.5, wave-plan emission) emits `phase2.5`
  together with `phase2`. Two plan gaps are expected and stay prose-governed by
  that same contract line — a claim group the Phase 3 specialist pushes over the
  ≥3-bundle bar contributes cross-reviewers the mechanical emitter never
  carried (spawn them after the last batch, cap in force, invent no batching of
  your own), and a bypassed group (fewer than 3 bundles collected, or every
  ranking rejected) drops its intended slots: that is the documented bypass,
  not a dropped spawn, and finalize counts Phase 2 only. Unset: no `waves` key,
  emit no line; this fence is unchanged.
- Spawn `subagent_type: "dev-team:council-scribe"` (tool-less) with the P2
  literal pin `model: sonnet` — SPEC-042 M2: no resolver call, no map key,
  never an omitted `model`. Do not spawn `finder`, `ic4`, or `ic5`.
- For N investigators, spawn N cross-reviewers in parallel.
- Each reviewer sees every bundle **EXCEPT its own** (self-exclusion) — never
  investigator identities, prior narrative, or prior verdicts. (SPEC-013 § Council tiering.)

**Anonymization:** Bundles are stripped of investigator identity and assigned
random labels (`A`, `B`, `C`, …). The `label → bundle` mapping is shuffled
**independently per reviewer** to defeat position bias. (SPEC-013 § Council tiering.)

**Tool allowlist:** Cross-reviewers MUST NOT run any tools — evaluation is over
the submitted bundles only, never raw artifacts. (SPEC-013 § Council tiering.)

**Aggregation (Borda count):** Each reviewer returns a `RANKING: X > Y > Z`
line; an invalid/missing line is an abstain. Rankings are mapped back to bundle
identities and summed into a Borda consensus score per bundle. The ranked list
(stable-sorted, original submission order as tiebreaker) is passed to **Phase 4
and Phase 5 ordered by Borda consensus rank, not submission order.** (SPEC-013 § Council tiering.)

**WEAK_EVIDENCE:** Bundles in the bottom Borda quartile (score ≤ the
25th-percentile threshold) MUST be flagged `WEAK_EVIDENCE` in the report.
(SPEC-013 § Council tiering.)

**Bypass:** Per claim, not per run (`workflow.js` groups bundles by
`claim_id`). When a claim has fewer than 3 bundles — or every reviewer
response for that claim is rejected — Phase 2.5 is SKIPPED for that claim.
Those bundles pass through in original submission order and the bypass
reason is noted in the report. Other claims are unaffected. (SPEC-013 § Council tiering.)

The Phase 2.5 dispatch driver stores the per-reviewer rankings and consensus scores for
the `{{CROSS_REVIEW_RANKINGS}}` / `{{CROSS_REVIEW_SCORES}}` report variables
(audit trail; SPEC-013 § Council tiering).

*Traceability:* SPEC-013 § Council tiering. Phase 2.5 is live; Phase 3 specialist
bundles (when pulled) join the set before cross-review.

**Dispatch driver (Task path) — Phase 2.5.**

### Phase 2.5 — Blind Cross-Review *(dispatch driver)*

Anonymized cross-ranking of Phase 2 evidence bundles by the investigators
themselves (each reviewing peers, never their own bundle), aggregated by
Borda count to produce a quality-ranked bundle list for Phase 4 and Phase 5.

**Per-claim (SPEC-013 Phase 2.5, WP 1-15):** group Phase 2 bundles by the
`claim_id` they carry, in claim order. Run every step below —
anonymization, reviewer spawn, RANKING collection, Borda count — once per
group, against that claim's own bundles and that claim's own text only. A
reviewer for one claim's group never sees another claim's bundles.
Concatenate the ranked groups, in claim order, for the bundle list Phase 4
and Phase 5 receive.

**Bypass check (do this first, per claim group):**

Skip Phase 2.5 for a claim group if either:
- Fewer than 3 investigators participated for that claim (i.e. fewer than 3
  bundles collected for it in Phase 2). Record the bypass reason for that
  claim: `"<claim-id>: bypassed: fewer than 3 bundles (N found)"`.
- Zero valid RANKING lines were collected for that claim's cross-review
  round (every reviewer's response was rejected). Record the bypass reason
  for that claim: `"<claim-id>: bypassed: no valid cross-review rankings
  collected"`.

For a bypassed claim group, proceed to Phase 4 with that group's bundles in
their original submission order; other claim groups are unaffected.

**Anonymization:**

- Assign a random label (`A`, `B`, `C`, …) to each bundle.
- Generate an independent `label → bundle` shuffled mapping for each
  reviewer, so reviewer 1 might see `A=bundle2, B=bundle0, C=bundle1` while
  reviewer 2 sees `A=bundle1, B=bundle2, C=bundle0`. Independent shuffles
  per reviewer defeat position bias.

**Spawn cross-reviewers in parallel:**

For each investigator (N investigators → N cross-reviewers), spawn one
ephemeral Task subagent. Each reviewer sees all bundles EXCEPT their own,
labeled with their personal shuffled mapping. Cross-review is tool-less
(`agents/council-scribe.md`) and carries the P2 pin `model: sonnet`
(SPEC-042 M2 — literal pin, no resolver call, no map key). Do not spawn
`finder`, `ic4`, or `ic5`.

```
description: "Cross-review evidence bundles for claim <claim-id>"
subagent_type: "dev-team:council-scribe"   # tool-less; MUST NOT run tools
model: sonnet                              # P2 pin (SPEC-042 M2)
prompt: skills/council/prompts/cross-reviewer.md
  with substitutions:
    {{CLAIM_TEXT}}    ← claim.claim (verbatim)
    {{BUNDLE_BLOCK}}  ← all bundles EXCEPT this reviewer's own,
                        labeled per this reviewer's shuffled mapping
```

Pass nothing else: do NOT pass investigator identities, prior narrative,
prior verdicts, or anything outside the bundles themselves.

**Collect RANKING lines:**

Each reviewer returns a `RANKING: X > Y > Z` line per the cross-reviewer
output schema. Reject any response missing a valid `RANKING:` line — treat
it as an abstain and exclude that reviewer from the Borda tally.

**Borda count:**

- For each reviewer's ranking over their presented set of `M = N − 1`
  bundles (self-exclusion removes their own): rank-1 vote = `M − 1` points,
  rank-2 = `M − 2` points, …, rank-M = `0` points.
- Map each reviewer's label ranking back to the original bundle identities
  using that reviewer's `label → bundle` mapping.
- Sum Borda points per bundle across all valid reviewers.
- Sort bundles descending by total Borda score.
- **Tiebreaker:** when two bundles share equal total Borda score, preserve
  their original submission order (stable sort — do not break ties
  arbitrarily).

**WEAK_EVIDENCE flagging:**

- Compute the 25th-percentile Borda score across that claim's bundles as the
  threshold.
- Flag a bundle `WEAK_EVIDENCE` only when its score is `≤ threshold` and its
  confidence is below 80.
- Do not flag a bundle at confidence ≥ 80. A set of all-strong bundles must
  not flag the lowest one.

Pass the ranked bundle list (with WEAK_EVIDENCE flags) to Phase 4; store
per-reviewer rankings and scores for `{{CROSS_REVIEW_RANKINGS}}` /
`{{CROSS_REVIEW_SCORES}}`. Assign `$CROSS_REVIEW_STATUS`,
`$CROSS_REVIEW_RANKINGS`, and `$CROSS_REVIEW_SCORES` from that round.
Step 4 passes those three variables to finalize.

**Spawn failure:** if cross-reviewer spawns fail → treat as Phase 2.5
bypass with reason `"cross-review spawns failed"`; set `degraded=true` if
not already. Protocol: `skills/council/SKILL.md` § Spawn-failure degradation.

