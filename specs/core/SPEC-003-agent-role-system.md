# SPEC-003: Agent Role System

**Status**: ACTIVE
**Category**: core
**Created**: 2026-03-22

**Covers**: `agents/pm.md`, `agents/tech-lead.md`, `agents/ic5.md`, `agents/ic4.md`, `agents/devops.md`, `agents/qa.md`, `agents/ds.md`, `agents/finder.md`, `agents/debugger.md`, `agents/council-judge.md`, `agents/council-scribe.md`, `agents/distiller.md`, `agents/project-init.md`, `agents/advisor.md`, `skills/adjust-agent/SKILL.md`

## Overview

The core concept of the plugin: a FAANG-style team of 7 specialized AI agents with distinct roles, responsibilities, model assignments, and tool access. Each agent has YAML frontmatter (name, description, tools, model), behavioral rules encoded in markdown, and a per-agent memory architecture. Behavioral directives provide persistent standing orders that agents cannot override.

Alongside the 7 behavioral agents the plugin ships **non-behavioral roster agents** — single-purpose agent files invoked by a specific engine, with no per-agent memory, no cortex, and no directives surface. `council-judge`, `distiller`, and `project-init` established that category; `finder` and `debugger` (CDT-230) and `council-scribe` (CDT-380) join it. A third category, **advisory-internal** (SPEC-039 C9), holds `advisor` alone: it has per-agent memory (rows join only via `require-agent.sh --memory`) but no directives surface and no cortex, and it is spawned only by the orchestrator through the SPEC-039 ask.sh seam. The behavioral-7 and non-behavioral-6 counts stay unchanged. The full 14-file roster and its model/effort tier table are below.

## MUST

### Agent Identity
- MUST define exactly 7 behavioral agents: pm, tech-lead, ic5, ic4, devops, qa, ds
- MUST define exactly 6 non-behavioral roster agents: finder, debugger, council-judge, council-scribe, distiller, project-init. A non-behavioral agent MUST NOT have `.claude/memory/<agent>/`, a cortex, an `init-team` bootstrap entry, or a `/adjust-agent` directives surface. It MUST NOT carry the managed-inline memory-protocol include region (§ Memory Architecture). Precedent: `council-judge`.
- MUST require YAML frontmatter with `name`, `description`, `tools`, `model`, and `effort` fields on all 14 agent definitions
- MUST assign the model and effort tier for every roster agent per the Tier table below. This spec is SoT for both columns.
- MUST treat shipped frontmatter `model:` as the **Tier default** and shipped frontmatter `effort:` as the **Effort tier default**. Runtime model routing via the **Model map** is SPEC-037. Per-agent effort is NOT runtime-routable on this host — frontmatter is the only substrate that reaches a namespaced roster spawn (SPEC-037 § Host capability findings F3, F6). SPEC-037 MUST NOT rewrite `agents/*.md`.

### Tier table

| Agent | Model | Effort | Category |
|-------|-------|--------|----------|
| `tech-lead` | opus | high | behavioral |
| `council-judge` | opus | high | non-behavioral |
| `council-scribe` | opus | high | non-behavioral |
| `debugger` | opus | high | non-behavioral |
| `advisor` | opus | high | advisory-internal |
| `ds` | opus | medium | behavioral |
| `pm` | opus | medium | behavioral |
| `ic5` | sonnet | xhigh | behavioral |
| `qa` | sonnet | high | behavioral |
| `finder` | sonnet | high | non-behavioral |
| `devops` | sonnet | medium | behavioral |
| `ic4` | sonnet | medium | behavioral |
| `project-init` | sonnet | low | non-behavioral |
| `distiller` | haiku | low | non-behavioral |

- `effort` values MUST be drawn from the host loader's accepted set: `low`, `medium`, `high`, `xhigh`, `max` (SPEC-037 F5). An omitted `effort:` key inherits the session `effortLevel` (F7) and MUST NOT be relied on as a tier assignment.
- `model:` and `effort:` MUST both be present in the same frontmatter block; they resolve independently (SPEC-037 F8).
- `advisory-internal` (SPEC-039 M33): `advisor` carries per-agent memory — tiered rows written and read only through the `require-agent.sh --memory` path — but has no directives surface and no cortex. Memory tooling (`memory-store`, `/memory distill`, `/doctor`) MUST use `--memory` for advisor rows, and the `/adjust-agent` directives dashboard MUST NOT list `advisor`.

### Role split (CDT-230)
- `ic5` MUST be a pure senior implementer. It MUST NOT be the default agent for cheap parallel fan-out breadth or for causal root-cause depth.
- `finder` MUST be the fan-out investigation role: `/council` Phase 2 investigators and `/bug-hunt` S1/S2 waves. Phase 2.5 cross-reviewers spawn `council-scribe`, not `finder`. Its body MUST stay generic across callers — it MUST NOT encode council-specific or bug-hunt-specific protocol. `/debug ticket` Step 5 refuters stay on `qa` (SPEC-014 § Root-cause agent).
- `council-scribe` MUST be the tool-less internal council role (extractor, classifier, prosecutor, advocate, cross-reviewer, quorum analyst). `tools` MUST be `""`. It MUST NOT read project memory and MUST NOT write files. It has no memory directory.
- `debugger` MUST be the causal root-cause role for `/debug ticket` premise
  investigation. `full` / `patch` / `arch` root-cause phases have no
  named-roster Agent spawn (SPEC-037 M16 site 3) — `debugger` does not apply
  there.
- `finder` and `debugger` MUST be read-only. Tools MUST be exactly `Read, Grep, Glob, Bash, SendMessage` — no `Write`, no `Edit`. Recorded decision (rv-w3-18, 2026-10-03): `SendMessage` stays in that list for the rare engine protocol that directs a message to a named, running teammate, but **delivering findings to the spawner is the final-message hand-back** (spawn-return value, per the AGENTS.md coordination rule — spawned sub-agents have no addressable parent), never a `SendMessage` to "the engine"
- On host-reject of a `finder` or `debugger` spawn, the caller MUST fall back to `ic5` (the pre-CDT-230 agent for all three job shapes), not to `ic4`.

### Role Boundaries
- MUST NOT allow PM to write code or make technical implementation decisions
- MUST NOT allow Tech Lead to implement features (architecture and design only)
- MUST NOT allow IC4 to tackle ambiguous or architecturally significant work alone — MUST escalate to IC5 or Tech Lead
- MUST NOT allow DevOps to modify application business logic
- MUST NOT allow QA to approve releases when blocking bugs exist
- MUST NOT allow DS to ship models without evaluation metrics and baseline comparison
- MUST extract a this-diff copy or a new branch on an existing axis unless the plan carries exactly one canonical waiver. A this-diff copy is the second near-duplicate function, block, or guard this diff introduces (the first copy may be pre-existing or also in-diff). A new branch on an existing axis is another `if`/`elif`/`case`/`switch` arm or parallel guard on a dispatch that already has siblings, instead of the shared shape those siblings imply. Extracted means both sites call one helper that already matches an in-tree pattern (same file or already-used helper) — not a new package, module, or dispatch style. Docs/config-only with no this-diff copy: omit this axis.
- A this-diff copy of a SPEC-002-managed canonical text is **already extracted**, not a waiver case: the canonical text is the one shared source (WP 1-11) and a test pins its byte-identity across sites (`skills/agent-memory/sync-includes-check.sh`, `skills/plugin-dir-test.sh`, SPEC-021 C5). Bootstrap text that cannot load a helper before it locates the plugin — the PDH stanza, the later-fence partial, hook bootstraps, managed include regions — is this class. It carries no `## Copy-extract` line. A copy that is neither a managed canonical text nor carries a canonical waiver still fails this rule.
- Canonical waivers are byte-identical and the same shape as `WHY INLINE REJECTED`: `COPY-ACCEPTED: divergence-expected` (sites MUST differ by product requirement) or `EXTRACT-DEFERRED: pre-existing-dup` (dup existed on merge-base; this diff did not add a copy or arm). Plan field: optional `## Copy-extract` then 0 or 1 of those lines. Not a Tracking key. Plan-level, not per-task. Omit heading and line = default extract. Both lines, extra suffix, synonym, or Simplest/Rejected prose = unknown = not a waiver. Skills cite this enum; they MUST NOT restate a second vocabulary.
- MUST treat a false reason as a fail: `COPY-ACCEPTED` when copies share shape; `EXTRACT-DEFERRED` when this diff added the second copy. Tech Lead Step 9 MUST REQUEST CHANGES unless the copy or arm is extracted or a true canonical waiver.
- MUST NOT allow IC4 to invent a new pattern or abstraction in order to extract — escalate to Tech Lead first. Extracting a this-diff copy into an in-tree helper is matching the codebase, not inventing.

### Role Responsibilities
- MUST require Tech Lead to produce micro-task decomposition with exact file paths, specific changes, and verification steps
- MUST require IC5 and IC4 to follow TDD gate (RED → GREEN → REFACTOR) for changes that affect runtime behavior — exempt for pure config, docs, and metadata changes
- MUST require QA to have veto power over production releases
- MUST require DevOps to verify blast radius and have rollback plan before production actions
- MUST require IC4 to escalate to IC5/Tech Lead when task scope expands beyond original definition

### Memory Architecture
- MUST provide per-agent memory at `.claude/memory/<agent>/` with dual-mode storage (SQLite or .md fallback) — see SPEC-004 for storage details and line limits
- MUST keep context.md per-worktree (never migrated to SQLite)
- MUST load directives BEFORE memory at session start (directives → memory → context)
- The 7 behavioral agents MUST carry the memory protocol (path resolution / directives-load / tiered read / append-only write / search / line-limits) as a MANAGED-INLINE include region sourced from the canonical `skills/agent-memory/protocol.md` partial (between `<!-- include: skills/agent-memory/protocol.md agent=X -->` / `<!-- /include -->` markers), drift-checked byte-identical against the partial by `skills/agent-memory/sync-includes-check.sh` at `/release`. Agents MUST NOT hand-maintain divergent copies — the block stays inline for portability (D2), single-sourced via the release-time check. See SPEC-004 (write) and SPEC-006 (read) for the protocol contracts.

### Agent-Spawn Templates (MC-4)
- Every agent-spawn prompt template in skills that dispatch agents MUST include the line `Output mode: terse` so spawned agents communicate in agent-to-agent terse mode (`/spec reflect` flags any spawn template missing it).

### Directives (adjust-agent)
- MUST support per-agent directives for exactly the 7 behavioral agents (pm, tech-lead, ic5, ic4, devops, qa, ds) per SPEC-001 — see SPEC-001 for the storage-path, numbered-list, surface-conflicts, holistic-rewrite, and standing-orders contract

### Collaboration
- MUST require IC5/IC4 to hand off to QA with testing notes after implementation
- MUST require DevOps to coordinate with QA for post-deployment smoke tests
- MUST require DS to work with PM to define measurable success criteria before features ship

## SHOULD

- SHOULD use RICE/MoSCoW/impact-effort for PM prioritization
- SHOULD have Tech Lead define interfaces before ICs implement in parallel
- SHOULD have IC5 spawn exploration subagents with max_turns: 15 and implementation subagents with max_turns: 30
- SHOULD have IC4 flag blockers quickly instead of spinning
- SHOULD have QA test failure modes and edge cases actively, not just happy paths
- SHOULD have DS include confidence intervals with point estimates

## Test

- Verify all 14 agent .md files have valid YAML frontmatter with `name`, `description`, `tools`, `model`, `effort`
- Verify every `model:` and `effort:` value matches the Tier table row for that agent
- Verify `finder` and `debugger` carry no memory directory, no cortex, and no memory-protocol include region
- Verify `finder` and `debugger` tools are exactly `Read, Grep, Glob, Bash, SendMessage`
- Verify directives load order: directives → memory → context
- Verify `/adjust-agent` surfaces conflicts and rewrites holistically with sequential numbering
- Verify canonical waiver tokens:
  `rg -n 'COPY-ACCEPTED: divergence-expected|EXTRACT-DEFERRED: pre-existing-dup' agents/ic4.md agents/ic5.md agents/tech-lead.md skills/kickoff/SKILL.md skills/orchestrate/steps/06-design.md skills/orchestrate/steps/09-review.md specs/core/SPEC-003-agent-role-system.md`
- Verify IC4 opener: `rg -n 'Follow existing patterns. Propose changes to Tech Lead separately.' agents/ic4.md`
- Verify IC4 Do-NOT: `rg -n 'Invent new patterns or abstractions without Tech Lead approval' agents/ic4.md`
- Verify Step 8/10 stay silent: `rg -n 'COPY-ACCEPTED|EXTRACT-DEFERRED|Copy-extract' skills/orchestrate/steps/08-execute.md skills/orchestrate/steps/10-qa.md` (expect no matches)
- Verify the SPEC-002 canonical-text carve-out is present where the rule is defined and evaluated: `rg -n 'SPEC-002-managed canonical text' specs/core/SPEC-003-agent-role-system.md skills/orchestrate/steps/09-review.md`
- Verify MC-4 on the 8 council tribunal templates (each file must contain the line `Output mode: terse`): `rg -n 'Output mode: terse' skills/council/prompts/investigator.md skills/council/prompts/cross-reviewer.md skills/council/prompts/claim-extractor.md skills/council/prompts/plan-extractor.md skills/council/prompts/phase4-brief.md skills/council/prompts/judge.md skills/council/prompts/tier-triage.md skills/council/prompts/topic-classifier.md`
- A change under this spec MUST NOT add a user-invocable Surface (a new unflagged `skills/<name>/SKILL.md`) except edits to `skills/adjust-agent/SKILL.md`. The roster stays in `agents/`. This is a standing rule, not a ticket diff. (CDT-708: the rule keyed on the commands/ directory before it was retired.)

## Validation

- Each agent .md has `name`, `description`, `tools`, `model`, `effort` in frontmatter
- All 14 Tier table rows match the shipped frontmatter exactly
- `advisor` memory rows join only via `require-agent.sh --memory`; the default 7-name check rejects `advisor` (SPEC-039 M33)
- `finder` / `debugger` are read-only and memory-less
- Role boundaries are enforced in agent behavioral rules
- TDD gate exemption for config/docs is explicit in IC5 and IC4 agent definitions
- Directives file uses sequential numbering after holistic rewrite
- Copy-extract Role Boundaries MUST is present; Test greps match the canonical tokens; the SPEC-002 canonical-text carve-out is present in SPEC-003 and Step 9

## Open Questions

- [x] ~~Is the TDD gate mandatory for config/docs changes?~~ **Resolved: No** — TDD is mandatory for runtime behavior changes only. Pure config, docs, and metadata changes are exempt.
- [x] ~~Should IC4 use Opus instead of Sonnet for better reasoning on edge cases?~~ **Resolved: No — keep Sonnet** (CDT-245). IC4 is the well-defined pattern-matching seat; edge-case reasoning escalates to IC5 or Tech Lead. A model bump would invert the cheap-well-defined vs expensive-ambiguous split that CDT-230 set.

## Version History

| Date | Change |
|------|--------|
| 2026-11-30 | CDT-708 T13 (spec amendments): Covers re-keyed; the standing no-new-Surface rule keys on a new unflagged `skills/<name>/SKILL.md` (the `commands/` directory is retired). |
| 2026-10-18 | CDT-562 (SPEC-039 C9): added the third roster category **advisory-internal** with `advisor` (opus/high, per-agent memory via `require-agent.sh --memory`, no directives/cortex). Tier table 13→14 rows, agent definitions 13→14. Behavioral-7 and non-behavioral-6 counts unchanged. Status stays ACTIVE. |
| 2026-10-13 | spec-003-bootstrap-copy-reason: a this-diff copy of a SPEC-002-managed canonical text (byte-identity test-pinned — the include-drift check (python until the CDT-615 bash port), plugin-dir-test.sh, C5) is already extracted, not a waiver case; bootstrap text that cannot load a helper before it locates the plugin (PDH stanza, later-fence partial, hook bootstraps, managed includes) carries no `## Copy-extract` line. Codifies WP 1-11, accepted outside the written rule until now. Step 9 evaluator cites the carve-out. Status stays ACTIVE. |
| 2026-10-03 | WP 8-B (rv-w3-18 + CDT-299): recorded the `finder`/`debugger` SendMessage decision (final-message hand-back; SendMessage only for a named running teammate). Behavioral agents gained the managed glossary + hand-back block; behavioral `tools:` order unified; ic5/ic4 commit rule defers to the orchestrator's fold; ic4 merge line dropped; tech-lead alternatives reconciled with the Technical Spec format; council-judge `suggestion` carve-out. |
| 2026-10-02 | CDT-391 / CDT-413: Covers names the full roster, including council-judge, council-scribe, distiller, and project-init. The commands-directory check is a standing rule, not a ticket `git diff`. |
| 2026-10-01 | BH-C013: MC-4 Test grep covers the 8 council tribunal templates under `skills/council/prompts/`. Status stays ACTIVE. |
| 2026-10-01 | CDT-380: `council-scribe` joins the non-behavioral roster (opus/high, `tools: ""`, no memory). Count is 6 non-behavioral / 13 files. `finder` is Phase 2 only; Phase 2.5 is `council-scribe`. Status stays ACTIVE. |
| 2026-09-08 | CDT-245: close IC4 Opus OQ — keep Sonnet (`ic4` stays sonnet/medium). Edge-case reasoning escalates; no frontmatter change. Status stays ACTIVE. |
| 2026-09-08 | Copy-extract IC rule: Role Boundaries MUST — extract this-diff copy / new-axis branch unless one canonical waiver (`COPY-ACCEPTED: divergence-expected` or `EXTRACT-DEFERRED: pre-existing-dup`); unknown ≠ waiver; false reason fails; IC4 MUST NOT invent a pattern to extract. Test greps + Step 9 TL REQUEST CHANGES. Status stays ACTIVE. |
| 2026-08-30 | CDT-230: role split + full tier table. Added `finder` (fan-out investigation) and `debugger` (causal root-cause) as **non-behavioral roster agents** — memory-less, directive-less, read-only, precedent `council-judge`; the behavioral count stays exactly 7. `ic5` narrowed to pure senior implementation. Replaced the flat "Opus for tech-lead, ic5, qa, ds; Sonnet for pm, ic4, devops" tier MUST with a 12-row model+effort Tier table (`ic5` opus→sonnet/xhigh, `qa` opus→sonnet/high, `pm` sonnet→opus/medium, `ds` opus/medium). Added `effort` as a required frontmatter field — frontmatter is the only substrate that reaches a namespaced roster spawn (SPEC-037 F3/F6/F8). Host-reject fallback for `finder`/`debugger` is `ic5`. Status stays ACTIVE. |
| 2026-08-26 | CDT-222: shipped `model:` is the **Tier default**; runtime **Model map** is SPEC-037. Roster unchanged. |
| 2026-07-22 | CDT-52 / CDT-46-C6: human-reviewed promote INFERRED→ACTIVE; evidence: Linear CDT-52 ship comment + /spec check exit-0. |
| 2026-07-22 | CDT-53 reflect: spawn-template audit names `/spec reflect` (was `/reflect-specs`). Status stays ACTIVE. |
| 2026-06-15 | Editorial de-duplication (AUDIT-P3.5b): trimmed the Directives subsection to a pointer at SPEC-001 (was restating SPEC-001's storage-path/numbered-list/surface-conflicts/holistic-rewrite/standing-orders contract verbatim); added SPEC-001 cross-reference. No behavioral change. |
| 2026-06-13 | Added MC-4 MUST: every agent-spawn prompt template MUST include `Output mode: terse`. Added managed-inline include MUST: the 7 agents carry the memory protocol as a drift-checked include region (skills/agent-memory/protocol.md) and MUST NOT hand-maintain divergent copies (AUDIT-P1-1). |
| 2026-03-23 | Resolved TDD gate exemption. Removed duplicate line limits (now in SPEC-004 only). Clarified directive renumbering on rewrite. |
| 2026-03-22 | Initial spec generated by /generate-specs |
## Cross-references

- SPEC-001: Per-Agent Directives — owns the directives contract (storage path, numbered list, conflict surfacing, holistic rewrite, standing orders)
- SPEC-002: Plugin infrastructure — owns the canonical bootstrap texts (PDH stanza, later-fence partial, hook bootstraps, managed includes) whose byte-identical, test-pinned copies count as extracted (WP 1-11)
- SPEC-004: Memory Storage — dual-mode storage implementation, file line limits
- SPEC-005: Team Bootstrap — project-init writes cortex.md for all 7 agents
- SPEC-006: Memory Retrieval — tiered loading at session start
- SPEC-007: Memory Distillation — tier compression changes what agents see at session start
- SPEC-037: Per-agent Model map — local file + resolver may override the Agent `model` param at `/orchestrate` spawn; does not rewrite frontmatter
