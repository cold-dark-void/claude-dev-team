# SPEC-014: Debug Workflow

**Status**: ACTIVE
**Category**: core
**Created**: 2026-04-25
**See also**: SPEC-029 (reopen detector, multi-surface done gates, concurrent scenario rule); SPEC-028 (DEPRECATED, superseded by this spec's `ticket` mode; archived at `specs/archive/SPEC-028-fix-ticket-workflow.md`.)

**Covers**: `skills/debug/SKILL.md` (CDT-46-C4; thin host merged into the skill, CDT-708), `skills/debug/theme-status.sh` (SPEC-029 gates); `skills/fix-ticket/` (ticket-mode backend); `agents/debugger.md` (root-cause / premise investigation agent, CDT-230)

---

## Overview

Defines the `/debug` skill — the bug-handling equivalent of `/brainstorm`. Owns the full investigation → root-cause → fix → verify cycle autonomously. Enforces phase-gated discipline to prevent shallow diagnosis, premature "done" claims, and tech debt from un-refactored patches. Entry: `/debug [patch|arch|ticket] …`. Default mode is `full`.

**SPEC-029** adds hard gates that were missing in the first ship: same-theme reopen → forced redesign; multi-UI surface matrix before done; interleaved regression for concurrency bugs; theme log + optional outcomes.

**CDT-46-C4 / CDT-52:** the thin host `commands/debug.md` shipped alongside `skills/debug/SKILL.md`; CDT-708 retired it and the user entry is `skills/debug/SKILL.md` itself. User entry for ticket mode is `/debug ticket`. The protocol MUSTs live in this spec. SPEC-028 is superseded and is not authoritative.

---

## MUST

### Entry & Mode Selection

- MUST expose `skills/debug/SKILL.md` as the user-invocable entry (CDT-708: it absorbs the former thin `commands/debug.md` host; the engine helpers stay plugin-dir aware)
- MUST support four first-token modes (case-sensitive exact match on first arg token):
  - `/debug <description>` → mode `full` (default; entire arg string is the description)
  - `/debug patch <description>` → fast path
  - `/debug arch <description>` → design-first
  - `/debug ticket <ticket-id> "<bug/premise>" [flags…]` → premise→implement→adversarial-refuters (this spec's ticket mode)
- MUST parse mode as: if first token is exactly `patch`, `arch`, or `ticket`, that token is the mode and the remainder is mode-specific args; otherwise mode is `full` and the entire argument string is the description
- MUST load AGENTS.md, relevant specs, recent git log, and existing tests for the affected area before beginning any investigation — all before outputting any root cause analysis (`full`/`patch`/`arch` only; `ticket` follows this spec's ticket-mode order)
- MUST read any `.claude/plans/` file for the affected area if one exists
- MUST proceed without error if AGENTS.md does not exist

### `ticket` mode (CDT-46-C4; protocol home is this section)

- MUST accept: `/debug ticket <ticket-id> "<bug/premise>" [--fix "…"] [--agent ic4|ic5] [--lenses a,b] [--worktree <path>] [--concurrency N]`
- `--concurrency N` is the SPEC-013 Spawn concurrency cap. Same resolution (flag > `COUNCIL_CONCURRENCY` > Model map), fail-closed 64, and contract line. MUST NOT fork a second cap protocol.
- Missing ticket-id or premise MUST produce a usage error and MUST NOT spawn agents
- Premise agent is `debugger` (read-only). Named fallback is `ic5`, never `ic4`. The return MUST include `holds` and `evidence`. The prompt MUST require a sibling-occurrence grep. When `holds` is false, write the report with `premise_holds: false` and MUST NOT implement or refute.
- Implementer edits only under the worktree. MUST NOT edit `plugin.json`, `marketplace.json`, or `CHANGELOG.md`. MUST NOT run `git commit`, `git checkout`, `git reset`, or `git add`. MUST fix every sibling the premise listed. The return MUST include `files_changed`, `diff_summary`, and `changelog_md` (a draft bullet only; do not apply it).
- Spawn one `qa` refuter per lens (default `correctness`, `completeness`). The refuter wave is an enumerated wave of the SPEC-013 Spawn concurrency cap (CDT-573): cite SPEC-013; do not fork the cap protocol. A refuter MUST NOT use `git checkout`, `git restore`, or `git reset` to clean a bite-test. Default `holds` to false. On an unusable refuter spawn, the orchestrator (never the implementer) self-verifies and the report MUST contain the exact marker `self-verified — refuters unavailable`. Cite `skills/council/SKILL.md` for that marker. Do not invent a second string. Queueing under the cap is not a spawn failure and MUST NOT emit that marker.
- Report path is `$MROOT/.claude/fix-ticket/<YYYY-MM-DD>-<ticket-id>.md`, then `-2` through `-99` when the file exists. Frontmatter keys: `ticket`, `worktree`, `premise_holds`, `all_hold`, `verification_mode` (`full` or `self-verified`), `created_at`, `concurrency` (`<N>` or `unbounded`). `all_hold` is true only when every lens holds and at least one verdict exists. A self-verified report body MUST include `> **self-verified — refuters unavailable**`.
- Worktree path is `$MROOT/.worktrees/<slug>` via `skills/worktree-lib.sh ensure` unless `--worktree` is set. MUST NOT create a sibling-directory worktree.
- MUST NOT commit, version-bump, open a PR, or run `/release`. Print next-step hints only.
- Every spawn prompt MUST include `Output mode: terse`.
- `full` / `patch` / `arch` gates in this spec and SPEC-029 MUST remain unchanged for non-`ticket` modes
- There is no `commands/fix-ticket.md`. Do not require that file, a docs page for it, or a README listing of `/fix-ticket`. The live entry is `skills/debug/SKILL.md`. Protocol files under `skills/fix-ticket/` stay reachable from that entry.

### Root-cause agent (CDT-230)

- MUST spawn `dev-team:debugger` — not `dev-team:ic5` — for the `ticket`-mode
  premise-investigation phase (`skills/fix-ticket/SKILL.md` Step 3). `full` /
  `patch` / `arch` root-cause phases have no named-roster Agent spawn
  (SPEC-037 M16 site 3) — this MUST does not apply to them.
- `debugger` MUST be read-only (`tools: Read, Grep, Glob, Bash, SendMessage`). Root-cause investigation MUST NOT write; the fix phase is a separate spawn against the implementer agent (`ic4` / `ic5` per `--agent`).
- On host-reject of a `debugger` spawn, the caller MUST retry once against `ic5` — the pre-CDT-230 agent for this phase — and MUST NOT fall back to `ic4`. Model-param host-reject stays SPEC-037 M14 and is independent.
- `debugger` MUST NOT be given a cortex, memory directory, `init-team` bootstrap entry, or `/adjust-agent` directives surface (SPEC-003 § Agent Identity, non-behavioral roster agent).
- `--agent ic4|ic5` MUST keep its existing meaning: it selects the **implementer** for the fix phase only. It MUST NOT select the root-cause agent, and its accepted token set MUST NOT gain `debugger`.
- Refuter spawns in `ticket` mode Step 5 MUST stay on `qa` (SPEC-037 M16.3). CDT-230 moves the premise-investigation phase only; the refuter agent, count, blindness, and report path are unchanged.

### Investigation (all modes)

- MUST state the root cause explicitly in writing before modifying any file; the statement must identify: (1) what specifically fails, (2) why it fails (not just what fails), and (3) the originating layer — not the symptom layer
- MUST NOT edit, create, or delete any file until the root cause statement exists in the session output
- MUST trace the full execution path holistically — not stop at the first grep match
- MUST identify whether the same root cause or pattern exists elsewhere in the codebase
- MUST state the scope decision explicitly in written output before any fix code is written: targeted patch, refactor-first, or `/spec update` handoff

### Spec Alignment Check (`full` mode only)

- MUST read all specs in `specs/` related to the affected area before concluding root cause analysis
- MUST classify the deviation as one of: (a) code bug — spec is correct, (b) spec gap — `/spec update` handoff required, or (c) intentional divergence — document and proceed
- MUST hand off to `/spec update` if classification is (b), outputting: the relevant spec file, the specific requirement missing or contradicted, and a proposed addition
- MUST NOT ask the user to make the spec-vs-bug determination unless classification is genuinely ambiguous after full investigation

### Scope Decision (`full` and `arch` modes)

- MUST trigger the refactor path if the same fix pattern would need to be applied in more than one place
- MUST NOT present the scope decision to the user as a question unless genuinely ambiguous after full investigation

### Test First (all modes)

- MUST write a failing regression test that captures the bug before implementing any fix
- MUST NOT begin the fix until the failing test exists and is confirmed to fail for the right reason
- MUST skip the test phase with an explicit warning if no test suite exists in the project; still require a reproduction scenario document (conditions, trigger steps, expected vs actual) as substitute
- MUST use a two-track fallback for non-reproducible bugs (race conditions, environment-specific, AI behavior): (1) write a reproduction scenario document, (2) write a best-effort characterization test covering adjacent behavior; after fix, emit an explicit verification note documenting manual confirmation

### Fix (all modes)

- MUST implement the fix after the failing test exists
- MUST commit that fix on the § 2.4a branch (skill § 2.7a) in `full` mode only, before later steps treat it as committed. `ticket` mode MUST NOT commit. `patch` and `arch` do not use § 2.7a
- MUST finish `full` mode at the bounded exit (skill § 2.10a): open a PR or squash-merge, then release the worktree. `/refactor` § 2.4 leaves this exit to `/debug` when the worktree was caller-supplied
- MUST keep refactor and fix as separate concerns — if a refactor is required, it is completed and committed before fix code is written
- MUST use separate PRs for refactor and fix when the work is escalated; otherwise separate ordered commits on the **same branch** — refactor commit before fix commit — for easy bisect/revert, achieved by `/refactor inline` reusing `/debug`'s caller-supplied worktree rather than self-creating a second branch (see SPEC-015 § Worktree Isolation)

### Holistic Callsite Check (`full` mode)

- MUST grep for the same root cause pattern in other parts of the codebase after applying the fix
- MUST address or explicitly document any additional instances found before claiming done

### Validation (all modes)

- MUST run the full test suite and confirm all tests pass before claiming done
- MUST confirm the regression test transitions from failing to passing
- MUST emit the self-calibration checklist with each item marked confirmed before any completion language: root cause written ✓, failing test existed before fix ✓, all tests pass ✓, callsite check completed (full mode) ✓
- MUST NOT output any language implying completion ("done", "fixed", "resolved") until the full checklist is confirmed

### Unknown Blockers (all modes)

- MUST surface genuine blockers as exactly one specific question stating precisely what information is missing
- MUST NOT fabricate or guess when blocked
- MUST NOT ask multiple back-and-forth questions when one specific question covers the blocker

### Escalation (`full` and `arch` modes)

- MUST escalate to `/kickoff` when: refactor scope spans multiple subsystems, an
  architectural decision is required, or the fix requires a tech-lead design review —
  **unless the workstream-split check (SPEC-031 § Workstream split; operational copy
  `skills/refactor/SKILL.md` § 2.2a.2) confirms a 2+-way split, in which case MUST route
  to `/epic` instead of `/kickoff` (split outranks a single `/kickoff` bundle — SPEC-031
  § Workstream split precedence).**
- MUST run the workstream-split check **before emitting any escalation handoff**, on the
  `escalate-to-kickoff` (full mode § 2.4) and `arch`-mode (A.3) paths as well as bounded
  paths — the check is never skipped on the escalate/arch paths (SPEC-031 § Workstream
  split: the check runs on every run). A confirmed split routes to `/epic`; no split
  preserves the `/kickoff` handoff unchanged.
- MUST pass investigation findings to `/kickoff` as structured issue text containing: (1) root cause statement, (2) list of affected files/modules, (3) proposed approach, (4) why inline resolution was rejected. The canonical field layout and the shared `WHY INLINE REJECTED` vocabulary are single-sourced in the `/kickoff` accepted-handoff input contract (`skills/kickoff/SKILL.md` § Accepted escalation handoff); `/debug` and `/refactor` MUST emit that vocabulary verbatim so the two producers do not diverge.
- MUST NOT continue modifying files after triggering escalation
- MUST escalate to `/orchestrate` (via `/kickoff`) when scope is large, clear, and requires multiple agents
- MUST NOT escalate directly to `/orchestrate` without `/kickoff` first unless a `.claude/plans/` file for the work already exists
- MUST escalate in `arch` mode regardless of scope — never attempt an inline fix — routing
  to `/kickoff` by default, or to `/epic` when the workstream-split check (SPEC-031
  § Workstream split) confirms a split (arch mode creates no worktree, so the `/epic`
  sub-route's worktree-release step is a no-op; arm/disarm still apply per SPEC-031
  § Armed-marker lifecycle)

---

## SHOULD

- SHOULD note `// regression: SPEC-014 <short description>` in newly written regression tests for traceability
- SHOULD prefer fixing the root layer over patching callers when both are possible
- SHOULD suggest `/refactor` as a follow-up if the fix reveals broader design debt out of scope for the current bug

---

## MUST NOT

- MUST NOT modify any file before the root cause is stated in writing
- MUST NOT claim done before the self-calibration checklist passes
- MUST NOT apply the same fix in multiple places at scope time (§ 2.4) — that is a refactor trigger. A trivial sibling hit after the fix is not a second scope-time refactor
- MUST NOT skip the failing-test phase for reproducible bugs, even apparently trivial ones
- MUST NOT back-and-forth on blockers — one specific question or silence

---

## Test

### T1: Root cause gating
1. Run `/debug` on a bug where the first grep match is not the actual root cause
2. Verify: no file is modified until the root cause statement appears in the session
3. Verify: the root cause statement identifies (a) what fails, (b) why it fails, (c) originating layer — not the symptom

### T2: Multi-site pattern detection
1. Run `/debug` on a bug where the same fix is needed in 3 places
2. Verify: scope decision appears as explicit written output before any fix code
3. Verify: the skill does NOT apply identical fixes independently — chooses a shared abstraction or escalates to `/kickoff` (or `/epic` when the split check confirms a 2+-way split)

### T3: Failing test first
1. Run `/debug` on any reproducible bug
2. Verify: a new failing test exists and is confirmed failing before any fix code is written

### T4: Validation gate
1. Run `/debug` and intentionally leave one test failing
2. Verify: the self-calibration checklist appears and the "all tests pass" item is not confirmed
3. Verify: no "done/fixed/resolved" language appears

### T5: Spec alignment check
1. Run `/debug` on behavior that deviates from an existing spec
2. Verify: the skill reads the relevant spec and classifies as code-bug, spec-gap, or intentional-divergence
3. Verify: if spec-gap, output includes the specific requirement missing and a `/spec update` handoff — does NOT ask the user to decide

### T6: Escalation path
1. Run `/debug` on a bug requiring cross-subsystem refactor
2. Verify: skill escalates to `/kickoff` with structured context (root cause, affected files, proposed approach, why inline rejected)
3. Verify: the split check runs before the handoff is emitted; a confirmed split routes to `/epic`, a non-split routes to `/kickoff` unchanged
4. Verify: no further file modifications after escalation is triggered

### T7: `patch` subcommand fast path
1. Run `/debug patch <description>`
2. Verify: no spec alignment check, no scope triad, no callsite scan. The P.2a escalation gate still runs. Then root cause → failing test → fix → validate

### T8: Unknown blocker
1. Run `/debug` on a bug where a critical runtime value is unknown
2. Verify: exactly one specific question is asked, not multiple back-and-forth exchanges

### T9: No test suite
1. Run `/debug` on a project with no test infrastructure
2. Verify: test phase is skipped with explicit warning
3. Verify: a reproduction scenario document is produced as substitute

### T10: `arch` subcommand
1. Run `/debug arch <description>`
2. Verify: skill writes root cause statement, then escalates — to `/kickoff`, or to `/epic` if the split check confirms a split — does NOT write a failing test, does NOT apply a fix inline

### T11: `ticket` mode entry (CDT-46-C4)
1. Run `/debug ticket` with missing ticket-id or premise
2. Verify: usage error; no agent spawn
3. Run `/debug ticket <id> "<premise>"` with a known holding premise (or mock)
4. Verify: this spec's ticket-mode phases execute (or the skill delegates to `skills/fix-ticket/`); no commit/version mutation
5. Verify: `skills/debug/SKILL.md` exists and is the user entry. There is no host command file for the old name.

### T12: Escalate-path split routes to `/epic`
1. Run `/debug` on a bug whose escalate-to-kickoff approach decomposes into 2+
   independently shippable, non-shared-file, non-sequenced workstreams
2. Verify: the workstream-split check runs before any handoff is emitted
3. Verify: routing goes to `/epic` (not `/kickoff`); a single-workstream escalate still
   routes to `/kickoff` unchanged

### T13: Arch-mode split routes to `/epic`
1. Run `/debug arch` on an approach that confirms a 2+-way split
2. Verify: split check runs before the A.3 handoff; routes to `/epic`; a non-split arch
   run routes to `/kickoff` exactly as before; no worktree is created/released in either
   arch case

### T14: Root-cause agent is `debugger` (CDT-230)
1. Grep `skills/fix-ticket/SKILL.md` Step 3 for the spawned `subagent_type`
2. Verify: the `ticket`-mode premise spawn names `dev-team:debugger`; grep
   `skills/debug/SKILL.md` and confirm it asserts NO named-roster spawn for
   `full` / `patch` / `arch` root-cause phases (no `dev-team:ic5`, no
   `dev-team:debugger` — SPEC-037 M16 site 3)
3. Verify: `agents/debugger.md` declares `tools: Read, Grep, Glob, Bash, SendMessage` — no `Write`, no `Edit`
4. Verify: the documented host-reject fallback for the premise spawn is `ic5`, not `ic4`
5. Verify: `--agent` still accepts exactly `ic4|ic5` and does not accept `debugger`
6. Verify: `.claude/memory/debugger/` is not created and `agents/debugger.md` has no memory-protocol include region

### T15: Refuter wave honors SPEC-013 Spawn concurrency cap (CDT-573)
1. Grep `skills/fix-ticket/SKILL.md` and `skills/debug/SKILL.md` for `--concurrency` and the exact contract line
2. Verify: the refuter wave cites SPEC-013 (no forked cap protocol)
3. Verify: `skills/fix-ticket/templates/report.md` frontmatter includes `concurrency:`
4. Verify: batching does not emit `self-verified — refuters unavailable`

---

## Validation

- `/debug` loads AGENTS.md and relevant specs before touching anything
- Root cause statement identifies what/why/layer before any file is modified
- Scope decision written before any fix code
- Failing test confirmed failing before fix is implemented (reproducible bugs)
- Self-calibration checklist emitted before completion language
- All tests pass before "done" language appears
- Same-pattern detection triggers refactor path (not multi-site patch)
- Spec alignment check runs in `full` mode, skipped in `patch` mode
- Spec-gap classification produces `/spec update` handoff without asking user
- Escalation to `/kickoff` (or `/epic` on a confirmed split) includes structured context (4 required fields)
- `arch` subcommand always escalates (`/kickoff`, or `/epic` on a confirmed split), never fixes inline
- Escalate-path (full) and arch-mode split checks run before the handoff; confirmed split → `/epic`, non-split → `/kickoff` unchanged
- Blockers produce exactly one specific question
- No test suite → warning + reproduction scenario document
- Refactor committed before fix when refactor path chosen
- `skills/debug/SKILL.md` is the user entry; first-token modes include `ticket`
- `/debug ticket` missing args → usage, no spawn; no commit/version on green path
- Ticket mode uses `skills/debug/SKILL.md` and `skills/fix-ticket/`. There is no separate host command for that old name.
- The `ticket`-mode premise spawn names `dev-team:debugger`; `full`/`patch`/`arch` root-cause phases assert no named-roster spawn at all (M16 site 3)
- `debugger` is read-only, memory-less, and falls back to `ic5` on host-reject
- `--agent ic4|ic5` still selects the implementer only and rejects `debugger`
- Ticket-mode refuter wave honors SPEC-013 Spawn concurrency cap; report FM `concurrency:`; T15 (CDT-573)

---

## Acceptance criteria

Format and rules: SPEC-033 M14(g) and M14(h).

### CDT-573

- **AC2.** Cap X set: every enumerated wave of ≥ 2 intended spawns runs ceil(W/X) batches of ≤ X. The `/debug ticket` refuter wave is one enumerated wave and MUST cite SPEC-013 (MUST NOT fork a second cap protocol).
  Verify: bash skills/council/test-concurrency.sh
- **AC7.** Report frontmatter carries `concurrency: <N>` or `concurrency: unbounded` in `skills/fix-ticket/templates/report.md` (no synthetic prepend).
  Verify: bash skills/council/test-template-vars.sh

---

## Version History

| Date | Change |
|------|--------|
| 2026-11-30 | CDT-708 T13 (spec amendments): The user entry is `skills/debug/SKILL.md` (the thin `commands/debug.md` host is retired); test bullets follow (CDT-708). |
| 2026-10-21 | CDT-573: ticket-mode `--concurrency N`; refuter wave cites SPEC-013 Spawn concurrency cap; report FM `concurrency:`; T15. Status stays ACTIVE. |
| 2026-10-02 | CDT-371: spec-gap handoff is `/spec update`, not `/update-spec`. Ticket mode still lives here. There is no `commands/fix-ticket.md`. |
| 2026-10-01 | WP 5-06 (CDT-301, CDT-304): `ticket` mode protocol lives here. SPEC-028 is not authoritative. Status APPROVED → ACTIVE because Validation is not complete. |
| 2026-10-01 | WP 4-09: full mode commits the fix on the § 2.4a branch (§ 2.7a) and ends at a bounded exit (§ 2.10a). `/refactor` § 2.4 still leaves that exit to `/debug` for a caller-supplied worktree. |
| 2026-08-30 | CDT-230: new § Root-cause agent registers `agents/debugger.md` (opus / effort high) as the agent for the `ticket`-mode premise-investigation phase — previously `ic5`, which was carrying three unrelated job shapes. `full`/`patch`/`arch` root-cause phases have no named-roster Agent spawn (SPEC-037 M16 site 3) and are unaffected by this ticket. `debugger` is read-only and memory-less (SPEC-003 non-behavioral roster agent); host-reject falls back to `ic5`, never `ic4`. `--agent ic4\|ic5` keeps its existing implementer-only meaning and does NOT gain a `debugger` token. Step 5 refuters stay on `qa` — unchanged by this ticket. Added T14 + 3 validation checkboxes. Status stays APPROVED. |
| 2026-08-02 | CDT-103: § Fix reworded — bounded refactor+fix are now "separate ordered commits on the **same branch** (refactor before fix)", achieved by `/refactor inline` reusing `/debug`'s caller-supplied worktree rather than self-creating a second branch (see SPEC-015 § Worktree Isolation). Restores the git-bisect ordering the prose already claimed. |
| 2026-08-02 | CDT-101: escalate-to-kickoff (full § 2.4) and `arch` (A.3) paths now run the workstream-split check before emitting the handoff; a confirmed split routes to `/epic` (SPEC-031 § Workstream split, cited not restated). ACs 99/104 + T6/T10 + validation reconciled from `/kickoff`-only to `/kickoff`-or-`/epic`. Added T12/T13. |
| 2026-07-22 | CDT-52 / CDT-46-C6: fold note — SPEC-028 cut to DEPRECATED (retained); ticket-mode protocol home stays SPEC-028 until v1.1; entry remains `/debug ticket` / SPEC-014 host; no full MUST rewrite. |
| 2026-07-22 | CDT-46-C4: Covers + thin `commands/debug.md` host; first-token modes add `ticket` (absorbs `/fix-ticket` entry; SPEC-028 protocol parity; full fold W5 OOS). T11 + validation checkboxes. |
| 2026-07-15 | SPEC-029 DRAFT + skill gates: reopen/redesign force, multi-surface matrix, concurrent scenario, theme log; checklist extended in `skills/debug/SKILL.md`. |
| 2026-06-15 | Editorial hygiene (AUDIT-P3.5b): Status `🚧 NEW`→`APPROVED` (no emoji, matches TDD index). No behavioral change. |
| 2026-04-26 | PM review: rewrote T1/T2/T5/T6, added T9/T10, added 5 missing ACs, resolved OQ-1 (free-form root cause with quality criteria), OQ-2 (grep-based callsite check), OQ-3 (skip+warn when no test suite), OQ-4 (separate PRs if escalated, commits otherwise), OQ-5 (two-track fallback for non-reproducible bugs), switched from --mode flags to subcommands |
| 2026-04-25 | Initial spec created — brainstorm: `.claude/plans/2026-04-25-brainstorm-debug-skill.md` |
