# SPEC-028: `/fix-ticket` — Premise → Implement → Adversarial Refute

**Status**: DEPRECATED
**Category**: core
**Created**: 2026-07-14
**Issue**: CDV-197

**Covers**: `/debug ticket` entry via `skills/debug/SKILL.md` (SPEC-014 host; CDT-708 retired the root `commands/` directory — the former `commands/<name>.md` path shape no longer exists); `skills/fix-ticket/` (internal skill-delegate backend; old `/fix-ticket` command removed at v1.1); optional `skills/fix-ticket/workflow.js`

> **Entry Surface (CDT-46-C4 / CDT-52; CDT-708):** user entry is `/debug ticket …` via `skills/debug/SKILL.md`. **This spec is DEPRECATED and superseded by SPEC-014 `ticket` mode.** The MUSTs below are not authoritative. The file is retained. Archival is CDT-294. Do not require `commands/fix-ticket.md`, `docs/commands/fix-ticket.md`, or a README listing of `/fix-ticket`.

---

## Overview

The premise→implement→adversarial-refuters pipeline (originally `/fix-ticket`) productizes a battle-tested p0 workflow. Given a ticket id and a bug premise, the orchestrator verifies the premise still holds (read-only `debugger`; named fallback `ic5`), implements the fix in a SPEC-016 worktree (ic4/ic5), spawns N adversarial qa refuters in parallel, and writes a report under `.claude/fix-ticket/`. The caller owns commit and release — the skill never touches the version triplet or runs git commit.

**Authoritative path:** markdown Task-spawn protocol (historically `skills/fix-ticket/SKILL.md`; after CDT-46-C4, reachable from `/debug ticket` / `skills/debug/`). Optional `workflow.js` is a non-invoked reference asset (args-as-JSON-string guard for CDV-196 Workflow authoring conventions).

**Boundaries & related specs:**
- **SPEC-009 (ticket workflow)** — family member; does not absorb orchestrate lifecycle, task store, or PR automation.
- **SPEC-016 (worktree isolation)** — worktrees via `worktree-lib.sh ensure <slug>` when path not provided. The slug maps each `.` in the ticket id to `-` (`AUDIT-P0.8` → `AUDIT-P0-8`).
- **SPEC-013 (council)** — spawn-failure degradation protocol home is `skills/council/SKILL.md` § Spawn-failure degradation (CDV-199). This spec reuses the exact marker and actor rule; it does not restate a second protocol.
- **CDV-196** — council Workflow re-platform; out of scope. Share Workflow authoring conventions only (args-string guard).
- **SPEC-014 `/debug`** — hosts `ticket` mode entry (CDT-46-C4); non-ticket modes remain investigation discipline for open-ended bugs.

**Out of scope:** council engine reuse / finding[] schema, task store / `requires_council`, Linear status automation, local-agent refuter tier, auto-release / version bump, auto `/review-and-commit`.

---

## MUST

### Surface & invocation

- **M1 — Thin entry.** User entry is `/debug ticket` via the user-invocable skill `skills/debug/SKILL.md` (SPEC-014). Protocol MUST live in a skill reachable from that entry (`skills/debug/` and/or retained fix-ticket protocol files). Removal of a user-invocable skill Surface is the deprecation-stub trigger (CDT-708 R-C amendment of the CDT-46-C4 mechanism: the one-cycle stub-on-removal intent is unchanged; the trigger's path shape is retargeted from the retired root `commands/<name>.md` host file to the skill Surface `skills/<name>/SKILL.md`). `skills/fix-ticket/` is a retained protocol backend (`user-invocable: false`), never a stub candidate.
- **M2 — YAML frontmatter.** Live Surfaces MUST declare `name` and `description` in YAML frontmatter for discovery (stubs included).
- **M3 — Required args.** Invocation is `/debug ticket <ticket-id> "<bug/premise>"` (legacy `/fix-ticket …` equivalent). Missing ticket-id or premise MUST produce a usage error and MUST NOT spawn agents.
- **M4 — Optional flags.** Skill MUST accept: `--fix "<instructions>"`, `--agent ic4|ic5` (default `ic4`), `--lenses a,b` (default `correctness,completeness`), `--worktree <path>`.
- **M5 — Worktree placement.** When the skill creates a worktree, path MUST be under `$MROOT/.worktrees/<slug>` via `skills/worktree-lib.sh ensure` (SPEC-016). Sibling-directory worktrees MUST NOT be created.

### Phase: Verify-premise

- **M6 — Read-only premise.** Orchestrator MUST spawn one read-only `debugger` agent. Named fallback is `ic5`, never `ic4`. An unnamed Explore spawn may omit the model fence.
- **M7 — Premise schema.** Premise return MUST include at least `holds` (boolean) and `evidence` (string). SHOULD include `current_locations`, `scope_notes`, `sibling_occurrences`, `reference_impl`.
- **M8 — Sibling grep.** Premise prompt MUST require a sibling-occurrence grep for the same bug pattern.
- **M9 — Premise-fail hard stop.** When `holds=false`, the skill MUST stop: write a report with `premise_holds: false`, MUST NOT implement or refute, and MUST surface a clear stop message.

### Phase: Implement

- **M10 — Worktree-only edits.** Implementer MUST edit only under the target worktree path.
- **M11 — No version files.** Implementer MUST NOT touch `.claude-plugin/plugin.json`, `.claude-plugin/marketplace.json`, or `CHANGELOG.md`.
- **M12 — No git mutation.** Implementer MUST NOT run `git commit`, `git checkout`, `git reset`, or `git add`. Changes remain uncommitted.
- **M13 — Sibling completeness.** Implementer MUST fix every sibling occurrence listed by premise.
- **M14 — Smallest patch.** Implementer MUST make the smallest change that fully fixes the bug — no scope creep, no new features.
- **M15 — Impl schema.** Implement return MUST include `files_changed`, `diff_summary`, and `changelog_md` (one draft bullet for the caller; skill MUST NOT apply it to CHANGELOG).

### Phase: Adversarial-verify

- **M16 — Parallel refuters.** Orchestrator MUST spawn one qa refuter per lens in parallel (default lenses: `correctness`, `completeness`).
- **M17 — Verdict schema.** Each refuter MUST return at least `lens` and `holds` (boolean); SHOULD include `issues` and `detail`.
- **M18 — No git checkout in refuters.** Refuter prompts MUST forbid `git checkout`, `git restore`, and `git reset` for cleaning bite-tests. Revert MUST use `cp` from backup or explicit sed-reverse of the injection.
- **M19 — Default holds=false.** Refuters MUST default to `holds=false` on any real problem; `holds=true` only when genuinely cannot break the fix. Citations MUST include file:line.

### Spawn-failure degradation (CDV-199 reuse)

- **M20 — Marker.** On unusable refuter spawn (rate-limit, empty, refusal), report MUST include the exact marker string `self-verified — refuters unavailable`.
- **M21 — Actor rule.** Self-verify is always the orchestrator — NEVER the implementer agent. Never ship on implementer self-validation.
- **M22 — Protocol cite.** Skill MUST cite `skills/council/SKILL.md` § Spawn-failure degradation as protocol home — MUST NOT invent a second protocol string.
- **M23 — Partial fleet.** Keep good refuter returns; self-verify only missing lenses; still mark the run degraded (`verification_mode: self-verified`).

### Report & orchestration

- **M24 — Report path.** Orchestrator MUST write `$MROOT/.claude/fix-ticket/<YYYY-MM-DD>-<ticket-id>.md`. When that file already exists, MUST use the same stem with `-2`, then `-3`, through `-99`.
- **M25 — Report frontmatter.** Report MUST include YAML frontmatter keys: `ticket`, `worktree`, `premise_holds`, `all_hold`, `verification_mode` (`full`|`self-verified`), `created_at` (ISO-8601 UTC).
- **M26 — all_hold.** `all_hold` is true only when every lens holds and ≥1 verdict exists.
- **M27 — Degraded banner.** When `verification_mode: self-verified`, report body MUST include banner line: `> **self-verified — refuters unavailable**`
- **M28 — No auto-release.** Skill MUST NOT commit, bump version, open PR, or invoke `/release`. MUST print next-step hints only.
- **M29 — Terse spawns.** Every Task spawn prompt MUST include `Output mode: terse`.

### Workflow reference asset (when shipped)

- **M30 — Args guard.** If `skills/fix-ticket/workflow.js` is present, it MUST guard `typeof args === 'string' ? JSON.parse(args) : args` before use and MUST fail loud when required fields (`ticket`, `worktree`) are missing.

---

## SHOULD

- SHOULD document the args-as-JSON-string guard as a shared Workflow authoring convention (for CDV-196 to cite).
- SHOULD allow bite-test mutations under the backup/sed-reverse rule; default posture remains read-only.
- SHOULD validate shell scripts with `bash -n` and exercise realistic inputs after implement.
- SHOULD draft changelog bullets in house style for the caller to apply at `/release`.
- SHOULD document distinction from `/debug`, `/orchestrate`, `/council`, `/review-and-commit`.

---

## Test

1. **Usage error (M3):** invoke without ticket or premise → usage message, no Task spawns.
2. **Premise-fail stop (M9):** premise returns `holds=false` → report with `premise_holds: false`; no implement/refute spawns; clear stop message.
3. **Full green path (M16–M26):** premise holds → implement → all lenses hold → report `all_hold: true`, `verification_mode: full`, no degraded banner.
4. **Refuter holds=false (M19):** at least one lens fails → `all_hold: false`; issues cite file:line.
5. **Spawn-fail self-verified (M20–M23):** simulate unusable refuter → orchestrator self-verifies; report banner exact `self-verified — refuters unavailable`; `verification_mode: self-verified`.
6. **No-checkout string (M18 / AC10):** `rg -n 'git checkout|git restore|NEVER' skills/fix-ticket/prompts/refute.md` matches.
7. **Worktree path (M5):** without `--worktree`, ensure path is `$MROOT/.worktrees/<slug>`. The slug maps each `.` in the ticket id to `-`.
8. **No version/commit (M11–M12, M28):** implement prompt contains bans on version files and `git commit`; skill does not call `/release`.
9. **Thin entry (historical):** not a requirement. The user entry is `/debug ticket` in `commands/debug.md`. Do not require a separate host command file.
10. **Args guard (M30):** `rg "typeof args === 'string'" skills/fix-ticket/workflow.js` matches; `node --check skills/fix-ticket/workflow.js` passes.
11. **skill-lint (historical):** not a requirement on a removed host command file. Lint `skills/fix-ticket/SKILL.md` only.
12. **Docs index (historical):** not a requirement. Do not require a README listing or a docs page for the removed command.

---

## Validation

- [ ] SPEC reviewed and promoted to ACTIVE
- [ ] AC1–AC10 from CDV-197 plan pass under QA
- [ ] Manual matrix: premise-fail, full green, refute fail, degraded marker
- [ ] skill-lint clean on command + skill
- [ ] No docs-drift requirement for a removed host command
- [ ] No council/engine files modified (CDV-196 boundary)
- [ ] `/release` minor after QA (caller)

---

## Open Questions

- None locked open. OQ1–OQ7 resolved in plan: markdown authoritative + optional workflow.js; bite-tests under revert rule; separate report dir; changelog draft only; premise hard stop; SPEC-028 number; no auto `/review-and-commit`.

---

## Version History

| Date | Change |
|------|--------|
| 2026-11-30 | CDT-708 R-C: M1 retargeted to the skill-Surface regime — the deprecation-stub trigger is the removal of a user-invocable skill Surface (`skills/<name>/SKILL.md`), replacing the retired `commands/<name>.md` host-file shape; Covers and the Entry-Surface note repointed. One-cycle stub-on-removal intent unchanged. || 2026-10-01 | WP 5-06 (CDT-301): superseded by SPEC-014 `ticket` mode. MUSTs here are not authoritative. Stub requirements for `commands/fix-ticket.md` and a README `/fix-ticket` listing are dropped. |
| 2026-10-01 | Premise spawn is `debugger` (named fallback `ic5`). M11 bans `CHANGELOG.md`, not a README version section. |
| 2026-07-22 | CDT-52 / CDT-46-C6 D4: Status ACTIVE→DEPRECATED (file retained — never delete). Folded protocol home remains authoritative for `/debug ticket` pipeline until v1.1 full merge; entry Surface is `/debug ticket` via SPEC-014; Covers added (fix-ticket stubs + debug ticket entry). |
| 2026-07-22 | CDT-46-C4: entry Surface moves to `/debug ticket` (SPEC-014 host). M1/M3 retargeted; command+skill become Deprecation stubs. Full SPEC-028→SPEC-014 fold deferred to W5. |
| 2026-07-14 | Initial ACTIVE — CDV-197 productize p0-fix-workflow as `/fix-ticket` |
