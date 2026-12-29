# SPEC-009: Ticket Workflow

**Status**: ACTIVE
**Category**: core
**Created**: 2026-03-22

**Covers**: `skills/kickoff/SKILL.md`, `skills/orchestrate/SKILL.md`, `skills/orchestrate/steps/00-resolve.md`, `skills/orchestrate/steps/02-scope.md` (auto-size, CDT-210), `skills/orchestrate/steps/{04-kickoff,05-questions,06-design,07-tasks,08-execute,09-review,10-qa,12-wrap}.md` (light path, CDT-207–209), `skills/orchestrate/steps/cross-cutting.md` (LOC change-discipline, CDT-223), `skills/orchestrate/ticket-class.sh` (classifier + Glossary carve-out, CDT-589-C1), `skills/orchestrate/ticket-class-test.sh` (per-AC receipts, CDT-595), `skills/orchestrate/steps/plan-contract.md` (CDT-589-C1 dual-home), `skills/autopilot/parse-flags.sh` (`/orchestrate --tier`, CDT-206; `--max-loc`, CDT-223), `skills/autopilot/loc-exclude.sh` (CDT-223), `skills/scaffold-project/SKILL.md` (`.gitattributes` seed, CDT-223), `skills/brainstorm/SKILL.md`, `skills/status/SKILL.md` (`/status` + `/status standup`, CDT-46-C4), `skills/standup/SKILL.md` (internal skill-delegate backend for `/status standup`), `skills/wrap-ticket/SKILL.md`, `skills/backlog/SKILL.md`, `skills/backlog/{close,reconcile,lock}.sh` and `skills/lib/portable.sh` (§ Backlog write integrity, WP 1-04); `skills/backlog/ticket.sh`, `skills/backlog/linear-gate.sh`, `skills/backlog/add.sh`, `skills/backlog/terminal-status.sh`, and `skills/backlog/linear-sync.md` (§ Linear sync is opt-in + Offline ticket verbs, CDT-646); `skills/kickoff/SKILL.md` § Ticket source gate, `skills/orchestrate/steps/01-fetch.md` § Tracker-plane gate, `skills/status/SKILL.md` § Tracker plane, `skills/standup/SKILL.md`, `skills/epic/run-start.md` Step 0 (§ Linear sync gate binding, CDT-646)

## Overview

The main delivery pipeline from idea to shipped code. Covers Socratic design refinement (brainstorm), parallel PM + Tech Lead kickoff with spec-first planning, end-to-end orchestration with agent dispatch and review loops, status monitoring (standup), ticket wrap-up with learnings extraction, and backlog management for deferred work.

**Backlog posture (CDT-54 / CDT-46-C8; inverted by CDT-646):** the local store —
`.claude/backlog.md` plus `.claude/backlog/<slug>.md` at `$MROOT` — is the **source of truth**
for ticket records. Linear is an **opt-in per-project mirror**, gated by
`linear_sync` (§ Linear sync is opt-in). With the key `off` (the default) a Surface
takes the local path and issues **no** Linear MCP call; with the key `on` every write
lands local **first** and Linear **second**. A Surface never blocks on Linear. Process
trackers under `.claude/` are never committed as product.

## MUST

### Brainstorm
- MUST NOT propose solutions during the questioning phase (questions only)
- MUST NOT skip rounds even if user says "just build it"
- MUST present questions in batches of 3-5 (not all at once)
- MUST wait for user answers before advancing to next round (4 rounds total)
- MUST be opinionated in recommendation (not neutral between design options)
- MUST save results to `.claude/plans/<date>-brainstorm-<slug>.md`
- MUST offer backlog/Linear write-back once the user accepts the synthesis,
  unless `/kickoff` runs immediately in the same session, per
  `skills/backlog/SKILL.md` § Programmatic write-back protocol — accepted
  scope MUST NOT evaporate into a plan file with no tracked-work visibility

### Kickoff
- MUST create or reuse a worktree via `worktree-lib.sh ensure <TICKET-ID>` (SPEC-016 caller-integration form) **after context load and before spawning the PM/Tech Lead/Explorer agents**, capturing `$WT_PATH` — mirroring `/orchestrate`'s Step 3→4 ordering. The slug MUST be the bare `<TICKET-ID>`. Exit-code handling MUST match `/orchestrate` Step 3 (`0` proceed, `1`/`2`/`64` HALT); MUST NOT silently proceed without a worktree
- MUST perform **all** spec creation/commit, plan-file writes, and domain-glossary (CONTEXT.md) write-back inside `$WT_PATH` — on branch `feat/<TICKET-ID>` — never on the invoking session's current branch and never at `$MROOT`. The spec commit MUST target `$WT_PATH/specs` (`git -C "$WT_PATH"`), closing the origin defect where `/kickoff` committed the spec straight to master (CDT-104, CDT-99)
- MUST leave the worktree **in place** as documented resumable state at kickoff exit; MUST NOT call `worktree-lib.sh release`. The kickoff worktree is the planning handoff artifact — a later `/orchestrate <TICKET-ID>` reuses the same-slug tree, or a human resumes from it. This is the deliberate exception to SPEC-031's bounded-exit "never leave a worktree as final state", which is scoped to implementation-capable skills that ship code; `/kickoff` ships spec+plan only
- MUST print `$WT_PATH` and the branch name in the kickoff summary, plus an explicit resume line (e.g. "Resume with `/orchestrate <TICKET-ID>` to implement, or `cd` into the worktree")
- The TaskCreate task graph and `task-store.sh` writes stay `$MROOT`-anchored (`.claude/tasks/…`) — shared cross-worktree bookkeeping by design (SPEC-017), unaffected by the worktree-scoped spec/plan commit
- A ticket spec committed only on `feat/<TICKET-ID>` is not visible to `/spec check` on master until the branch merges — this is the intended trade of worktree isolation, not a regression, and the kickoff summary SHOULD state it once
- MUST spawn three agents in parallel: PM, Tech Lead, Codebase Explorer (no sequential waiting)
- MUST collect all three outputs before proceeding to planning
- MUST include the line `Output mode: terse` in every agent-spawn prompt template (kickoff and orchestrate own the spawn templates) — mirrors SPEC-003 MC-4; `/spec reflect` flags any spawn template missing it
- MUST pause kickoff and present unresolved questions to user if PM found >4 open questions (do not plan against vague ticket)
- MUST escalate if Tech Lead identifies breaking schema change
- MUST write or update spec BEFORE creating task graph (spec-first principle)
- MUST tag each task with recommended agent (ic4 for extending patterns, ic5 for novel work)
- MUST emit plan line `ticket_class: auth-secrets|none` (dual-home classifier with `06-design.md`; not a Tracking key). Match title|body|ACs case-insensitive against: auth, authentication, authorization, oauth, oidc, jwt, session, credential, secret, token, password, api key/api-key/apikey, private key/private-key, pii, ssn, csrf → `auth-secrets`; else `none`; unsure → `auth-secrets`. Scan input is the ticket title, body, and ACs; the plan's own `ticket_class:` section is excluded when a plan file is re-scanned. Dual-home the scope sentence (CDT-589-C2, same words) with `plan-contract.md` § Ticket class, kickoff Step 6, and `06-design.md` Step 6 + Step 6c. MUST NOT extract a shared partial
- MUST apply the Glossary carve-out (CDT-589-C1) in `skills/orchestrate/ticket-class.sh` before the PHRASE-then-WORD scan. Dual-home the clause below (same words, no shared partial) with `skills/orchestrate/steps/plan-contract.md` § Ticket class, `skills/kickoff/SKILL.md` Step 6, and `skills/orchestrate/steps/06-design.md` Step 6c. Canonical clause: Glossary carve-out: before the PHRASE-then-WORD scan, mask every maximal [A-Za-z0-9-] token that lowercases to a hyphenated ## Terms column-1 compound. Mask char is x (length-preserving). Glossary path: first hit $WTROOT/CONTEXT.md → $WTROOT/docs/domain/CONTEXT.md → $MROOT/CONTEXT.md → $MROOT/docs/domain/CONTEXT.md (never the plugin install dir). TICKET_CLASS_GLOSSARY overrides that path; sentinel off disables. A missing or unreadable path is fail-closed (no carve-out).
- MUST parse carve vocabulary (D2) from the `## Terms` table only, column 1 only: split the cell on whitespace; keep tokens that contain `-`; strip markdown wrappers (backticks, `*`, `_`); lowercase with `tr` (not `${v,,}` / `${v^^}`). A hyphenated compound MUST NOT carve the space-separated variant (`Private-key-material` carves `private-key-material`, never `private key`). Non-hyphenated col-1 terms, col 2 (Definition), col 3 (Avoid), `## Decisions` bullets, and prose outside `## Terms` MUST NOT enter the vocabulary.
- MUST exclude from the vocabulary (D4, one predicate) a compound whose every hyphen segment is a classifier keyword. Classifier keywords are the WORD list plus the PHRASE segments `api`, `key`, `private`. The predicate lives in one function; disabling D4 is that one function returning false. Examples excluded: `api-key`, `session-token`, `auth-secret`. `Same-session` stays (the `Same` segment is not a keyword).
- MUST cap the vocabulary at 256 compounds in Terms-table order. Over-cap MUST print one stderr warning `ticket-class: glossary cap 256; using first 256` and use the first 256.
- MUST fail-closed (no carve-out; classifier stdout and exit byte-identical to the no-glossary path; exit 0; no stderr crash) when: no glossary file; empty file; no `## Terms` heading; header+separator only; empty col-1 cell; row not starting with `|`; `TICKET_CLASS_GLOSSARY` names a missing path or a directory; file mode 000; a non-ASCII term (skip that term, keep others). A glossary scan-tool failure (`grep` rc >= 2) MUST skip the carve-out; the unmasked hit stands. When the PHRASE/WORD `grep` itself exits >= 2, MUST emit `auth-secrets` (fail-closed toward a hit).
- MUST emit on stderr, when at least one occurrence was carved, exactly one line `ticket-class: carved <compound>=<n>[ <compound>=<n>…]` (Terms order; only compounds with n>0). Zero carves: no carve line. The cap warning is a separate line. stdout stays `auth-secrets` or `none`; exit stays 0 classified / 64 usage.
- MUST keep the CLI: bash + POSIX only; stdin and `--text TEXT`; exit 0 classified / 64 usage; argv unchanged. MUST stay in the `--portable` subset (no `declare -A`, `local -n`, `mapfile`, `readarray`, `flock`, `timeout`, `gtimeout`, `sha256sum`, `grep -P`, `touch -d`, `-printf`, `${v,,}`, `${v^^}`). Masking MUST use awk. Deterministic. 256 KB input plus a 100-row glossary MUST finish in under 2 s. One parser in `ticket-class.sh`; tests MUST call the CLI.
- MUST emit per-check receipts from `skills/orchestrate/ticket-class-test.sh` (CDT-595): one stdout line `ok AC<n>: <slug>` per passing named check (colon after the AC id, required by the investigator AC-label filter alt-2). A failing check MUST print `FAIL: AC<n>: <slug>: <detail>` on stderr. A legitimate skip (mode-000 under uid 0, SPEC-030 R18) MUST print `skip AC<n>: <slug>` and MUST increment neither PASS nor FAIL; MUST NOT print a `SKIP:` line. `--ac AC<n>` MUST select by exact AC id and print a subset `PASS=<n> FAIL=<m>` (exit 0 iff m=0); bare `--ac`, `--ac AC`, `--ac foo`, `--ac AC0`, a zero-match id, and unknown flags MUST exit 64 with one-line usage on stderr. The last stdout line of a full run MUST remain `PASS=<n> FAIL=<m>`. Count of `^ok ` lines MUST equal that n. `router-static-test.sh` MUST use the same receipt grammar on checks that evidence a classifier AC, with the T-id in the slug. MUST NOT change `ticket-class.sh` stdout, carve-stderr format, argv, or exit codes.
- MUST NOT read a glossary from the plugin install dir (`$CLAUDE_PLUGIN_ROOT`, PDH, marketplace clone, or plugin cache). MUST NOT commit verbatim XYZ-434 / describer ticket text (AC1 fixture is synthetic). MUST NOT change the scan-input sentence (title|body|ACs|plan) — that rewrite is CDT-589-C2.
- MUST NOT invoke `/council` (classifier + `ticket_class:` line only)
- MUST increment SPEC numbers within the relevant category after highest existing number

### Orchestrate
- MUST tag each omit/standard/full orchestrated task with a static Recommended agent from the map in `agents/tech-lead.md` Task-routing: `Task-class: infra` → devops; measurement/ML work kind → ds; else ic4/ic5/qa. Mixed tickets MUST split; one task MUST NOT be dual-tagged. `infra` wins over the ic4-extend heuristic. `Task-class: test` still → qa. Plugin `skills/metrics/` plumbing is not ds. Kickoff tagging stays ic4-for-extending / ic5-for-novel (unchanged).
- MUST NOT write code directly (orchestrator is observer/navigator only)
- MUST enforce two escalation gates: scope confirmation (Gate 1) and plan approval (Gate 2)
- MUST track task state and only spawn agents for unblocked tasks
- MUST escalate on: agent stuck after 2 attempts, scope creep, ambiguous requirement, breaking change, deadloop (3+ review rounds)
- MUST NOT escalate on: test failures, lint/format, routine implementation decisions, file organization
- MUST enforce LOC caps on **counted** implementation code (SPEC-033 M15 — cite, do not fork): ~1k LOC **soft** cap (non-halting discipline), 2k **hard** cap per PR default, no single counted file >1k lines
- MUST exempt generated code (specs, tests) from LOC caps. MUST keep this exemption **additive** to SPEC-033 M15 (`.gitattributes linguist-generated` ∪ built-in lockfile/`*.snap`/vendored-prefix list). MUST NOT drop the specs/tests exemption. MUST NOT redefine "test file". MUST NOT reuse the SPEC-008 product-source exclude set as the LOC default list
- Interactive change-discipline (`skills/orchestrate/steps/cross-cutting.md` Size limits) MUST use the same M15 exclusion as autopilot BC4 / M10.1
- `/setup project` MUST seed `.gitattributes` with `linguist-generated` markers for the M15 built-in paths (`skills/scaffold-project/SKILL.md`): create if absent; if present, append missing markers only (idempotent; never clobber other attributes). Re-run MUST NOT overwrite `AGENTS.md` or other scaffold files
- MUST separate refactoring from feature work (ship refactor first, feature on top)
- MUST never silently absorb discovered work (create new ticket)
- MUST replan when approach changes materially
- MUST run Step 6c after Step 6b and before Step 7 when plan `ticket_class` is `auth-secrets` (same dual-home classifier as Kickoff; missing line → classify now; unsure → `auth-secrets`). Else print one skip line. Light included. Independent of `--council-tier=skip`
- MUST run the Step 6c class-verify probe (CDT-589-C3, SPEC-039 trigger d) at most once per run on `ticket_class: auth-secrets`, before any `/council` invoke: `not-auth-relevant` at confidence ≥ 80 prints the existing skip line naming `class-verify` and continues to Step 7 with the council NOT run; a demotion writes exactly one decision card (`gate: plan-approve`, `decision: proceed`, `actor: advisor`) and is demotion-only — `none` is never raised to `auth-secrets`; anything else — `auth-relevant` at any confidence, confidence < 80, advisor off/unmapped, probe `refuse`/`cap`, finalize timeout/spawn-fail — fails closed to the council, never a halt, and cap exhaustion on this trigger MUST NOT emit `BC8`; advisor off leaves 6c byte-identical (no probe line, no card)
- MUST apply the Step 6c BC1 mis-fire enforce clear (CDT-589-C5, SPEC-039 M42) ONLY when the human config `ADVISOR_ENFORCE` is set (validated by `gates.sh`; default off/absent) AND the trigger-(a) `bc1-mis-fire` second opinion rules `mis-fire` at confidence ≥ 80 on this `plan-approve` halt: the self-answer §3g enforce fence writes exactly one decision card (`gate: plan-approve`, `decision: proceed`, `decided_by: auto`, `actor: advisor`), no `task_blocked` is emitted, and Step 7 proceeds. Every other outcome — enforce off/absent or junk, `halt-stands`, confidence < 80, timeout, spawn-fail, refuse, cap, a writer reject — fails closed to the BC1 halt. The clear is scoped to this Step 6c BC1 halt only: BC2–BC8, the M23 denylist, the Step 9 task-gate council, and the M14 ship-gate have no clearing path, and no clearing path reaches Step 8 IC spawns outside 6c
- MUST invoke `/council --plan <approved-plan-path>` unbound (no `--task-id`, no `--diff`, no `--preset diff-mode`). After preflight append `security` to `plan.flavors` if absent. `{{FLAVOR_DELTA}}` = `skills/council/flavors/security.md` body. investigator.md schema wins over flavor `finding[]`; skip SAST. MUST NOT add `skills/council/flavors/*`. Honor `light|full` on the `/council` invoke; omit → full
- MUST NOT spawn Step 8 ICs when unstruck CONTRADICTED|FABRICATED conf≥80, or UNVERIFIED conf≥80, or `verification_mode: self-verified` / marker `self-verified — refuters unavailable`, or no usable report. Autopilot: off-triad `plan-approve`; verdict fail → BC1 halt; degraded/total-fail → BC7 conf=0. MUST NOT auto-replan. Interactive: print the report and wait
- MUST continue to Step 7 then 8 when remaining verdicts are VERIFIED|PARTIALLY_VERIFIED or claims are empty. PARTIALLY_VERIFIED: one-line warning; MUST NOT block
- MUST NOT add a user-facing `--security` flag (or any new orchestrate/council flag) for this gate
- MUST track review round count per task (flag deadloop at 3+)
- MUST support an optional `requires_council: true` metadata field on orchestrated tasks (opt-in per task; MUST NOT be required by default on any task)
- When `requires_council: true` is set, the TaskCompleted quality-gate hook MUST block task completion until a `/council` verdict exists for the task's deliverable with confidence at or above the configured threshold (`council.taskgate.min_confidence`, default 80)
- MUST export `CLAUDE_TASK_ID=<task_id>` in the subprocess environment whenever the orchestrator invokes `/council` as part of a task's orchestration steps — ambient task-id transport required by SPEC-013 Phase 6 Task Binding & Verdict Index for correct verdict-to-task binding
- MUST surface the blocked state clearly when the council gate fails — naming the blocked task, the missing-or-below-threshold verdict, and the required minimum confidence
- MUST write per-task metadata to `$MROOT/.claude/tasks/<ISSUE-ID>-<task_id>.json` at TaskCreate time for every orchestrated task (e.g. `CDV-QF-FILTER-1.json`), using a compound key `<ISSUE-ID>-<task_id>` to prevent collisions when a new Claude process reuses integer task IDs; the orchestrator MUST create `.claude/tasks/` if absent. The task-file schema is owned by SPEC-017 (canonical 6-field schema incl `depends_on`) — see SPEC-017 "Task store schema".
- MUST update the `status` field in the compound-key file on every TaskUpdate transition (pending → in_progress → completed | blocked), preserving other fields. Orchestrators MUST pass the same compound key used at `create` to `task-store.sh update-status` (e.g. `CDV-QF-FILTER-1`) — bare integer ids are a non-native edge path; see SPEC-017 invent policy
- MUST NOT delete task store files after completion — they are the source of truth for the TaskCompleted gate and must survive the task being marked done
- MUST use atomic write-to-tmp + rename when updating task store files (prevents the TaskCompleted hook from reading a partial write)
- The TaskCompleted hook MUST support both legacy flat-key (`<task_id>.json`) and compound-key (`*-<task_id>.json`) formats. **Shadow-safe resolution (CDT-167, contract home SPEC-002):** the hook MUST NOT let a flat file with `requires_council: false`/absent/stub suppress a compound match with `requires_council: true`; effective gate = any candidate true. Pure-missing candidates remain silent-pass. (Supersedes the 2026-04-28 "flat-first / mtime-only when flat missing" read order for the council opt-in decision.)
- MUST resolve `$MROOT` with the worktree-aware formula: `_gc=$(git rev-parse --git-common-dir 2>/dev/null) && MROOT=$(cd "$(dirname "$_gc")" && pwd) || MROOT=$(pwd)` — task metadata is shared across worktrees
- MUST resolve ticket source at intake when possible: `linear` (MCP hit), `backlog` (`.claude/backlog/<slug>.md` or index match), or `freeform` (paste)
- MUST record a plan Tracking section with `source`, `ticket_id`, and `closes:` (zero or more `backlog/<slug>.md` and/or `linear:<ID>` entries); many-to-one closes allowed
- MUST close every plan `closes:` backlog item (item file Status + index line via write-through) as part of ship, run from the feature worktree against the one shared store at `$MROOT` (§ Backlog root rule) — local status flip only; MUST NOT stage or commit `.claude/backlog*` into the product delivery commit (CDT-54)
- MUST close local backlog write-through for plan `closes:` backlog entries at ship (item Status + index via `close.sh`); fail-open Linear separately
- **Linear lifecycle (status truth = code location):**
  - **In Progress** when work starts (orchestrate worktree)
  - **In Review** when a PR is opened or ship is PR-stop / not yet on master — MUST NOT mark **Done** while changes exist only on a feature/integration branch
  - **Done** (or team Released) only when work is on **master/main** (successful squash/merge/`/release`) **or** at `/wrap-ticket` after merge (idempotent re-Done safety net)
- MUST attempt Linear **In Review** (not Done) on PR-stop when `closes:` lists `linear:<ID>` or source is linear and MCP is available; fail-open with a warning if MCP is unavailable
- MUST attempt Linear **Done** on master-land ship paths and on wrap-ticket when MCP is available; fail-open with a warning if MCP is unavailable
- MUST NOT block ship on empty `closes:` (freeform); MUST block ship if a non-empty backlog close fails verify on local write-through
- MUST edit local backlog write-through files for close-out in the shared store at `$MROOT` (the parent of `git rev-parse --git-common-dir`; SPEC-002 shared-root), through the `close.sh` default root or an explicit `--root "$MROOT"`. MUST NOT pass a worktree toplevel (`git rev-parse --show-toplevel`, `$WT_PATH`) as the backlog root: a linked worktree has no store, so close skips and verify fails (CDT-351)

#### Orchestrate `--tier` (CDT-206)

Pipeline cost tier for `/orchestrate`. This subsection is the contract home.
`--tier` is independent of SPEC-013 `--council-tier`.

- MUST accept `--tier=light|standard|full` on `/orchestrate` in any argument position
- MUST use the `=` form only (`--tier=<value>`)
- MUST parse `--tier` in `skills/autopilot/parse-flags.sh`
- MUST print JSON key `tier`. MUST NOT reuse key `council_tier` for this flag
- MUST print exactly six JSON keys on success: `enabled`, `bump`, `source`, `council_tier`, `tier`, `max_loc` (CDT-223 adds `max_loc`; `--tier` contract otherwise unchanged)
- MUST set `"tier": null` when `--tier` is absent. MUST NOT coerce omit to `"standard"` or `"full"`
- MUST set `"tier"` to `"light"`, `"standard"`, or `"full"` when the flag is well-formed
- MUST exit 64, write the error to stderr, and print no success JSON when `--tier` is malformed
- MUST NOT start the `/orchestrate` pipeline after that parse failure. Step 0 MUST halt before fetch, worktree, or spawns (`parse-flags.sh || exit 64` in `steps/00-resolve.md`)
- Malformed includes: unknown values (`skip`, `bogus`, `std`, `max`); empty `--tier=`; bare `--tier`; space form `--tier light`; case variants (`LIGHT`, `Full`); any second `--tier` or `--tier=*` token, even when values match
- MUST parse `--tier` independently of `--council-tier`. `--tier=light` MUST NOT set `council_tier`. `--council-tier=light` MUST NOT set `tier`. Both flags MAY appear on one invocation. `--council-tier` vocabulary and errors stay unchanged
- MUST bind `.tier` once in `skills/orchestrate/steps/00-resolve.md` from the same `parse-flags.sh` call as `--council-tier`. MUST carry the resolved value for the run
- MUST NOT add an environment variable for `--tier`
- MUST NOT persist `--tier` in `resume-state.sh`. A resume without `--tier` MUST re-resolve `"tier": null`
- MUST NOT add `commands/orchestrate.md` (skill-only Surface; router-static T7)
- MUST NOT document `--tier` on `/kickoff`. Kickoff MAY parse the token because it shares `parse-flags.sh`. Kickoff MUST ignore a present unused `.tier`. A malformed `--tier` on kickoff MUST still exit 64
- MUST NOT extend `skills/epic/parse-flags.sh`. MUST NOT change `skills/council/engine.sh --tier` vocabulary (`light|full`)
- MUST list `--tier=light|standard|full` in `skills/orchestrate/SKILL.md` and include a per-tier router table. `standard` and `full` rows = current steps 0–12. `light` row = scoper-planner, skip DAG, one IC4, single-pass TL, no council default, wrap-lite. The file MUST stay ≤80 lines
- MUST document `--tier` in `docs/commands/orchestrate.md` Flags table. The row states: pipeline cost tier; `standard`/`full` = current pipeline; `light` step map; no `--tier` auto-sizes at Step 2; explicit `--tier` wins; independent of `--council-tier`
- **Identity (`standard` / `full`).** MUST run today's Step 0–12 sequence, the same step files, the same spawn sites, and the same SPEC-033 gates and gate actors when `--tier=standard` or `--tier=full`. Those two cases have identical behavior. `full` is identical to `standard`
- **Identity (omit).** MUST NOT coerce omit to `"standard"` at parse time (`"tier": null`). Step 2 MUST auto-size when `[ "$ORCH_TIER" = "null" ]` (CDT-210). After the gate, the selected tier is the run's pipeline
- Light-path step branches MUST test exactly `[ "$ORCH_TIER" = "light" ]`. MUST NOT use `!= "null"` or `!= "full"` (that would cut omit and standard)
- MUST NOT change SPEC-033 gate ownership, checklists, or BC halt/escalate. MUST NOT edit SPEC-033

#### Orchestrate `--max-loc` (CDT-223)

DRI per-run LOC-cap override for `/orchestrate` autopilot. **Contract home is SPEC-033 AC8
(M15/M16).** This subsection is the SPEC-009 Surface/docs/parse wiring. Cite SPEC-033; do
not fork the exclusion list, effect table, or card field.

- MUST accept `--max-loc=<n|unbound>` on `/orchestrate` in any argument position (`=` form only)
- MUST parse `--max-loc` in `skills/autopilot/parse-flags.sh` (same call as `--tier`)
- MUST print JSON key `max_loc`. Omit → `null`. `--max-loc=<n>` with `n` matching
  `^[1-9][0-9]*$` → JSON **number**. `--max-loc=unbound` → JSON string `"unbound"`
  (case-sensitive)
- MUST print six JSON keys on success (see `--tier` key list above)
- MUST exit 64, write the error to stderr, and print no success JSON when `--max-loc` is
  malformed (junk, `0`, negative, `UNBOUND`/`off`/`none`/`unlimited`/`inf`, empty `=`,
  bare flag, space form). Step 0 MUST halt before fetch, worktree, or spawns
- Duplicate `--max-loc` MUST last-win (same-value and different-value). MUST NOT 64 a
  duplicate the way `--tier` does
- MUST parse independently of `--autopilot` / `--council-tier` / `--tier`
- MUST bind `.max_loc` once in `skills/orchestrate/steps/00-resolve.md` from that same
  `parse-flags.sh` call
- MUST NOT add an environment variable. MUST NOT persist in `resume-state.sh`. MUST NOT
  auto-propagate on `reroute-epic`
- MUST consume the value only when autopilot is active. Autopilot off: still parse
  (junk → 64); value unused
- MUST NOT document `--max-loc` on `/kickoff`. Kickoff MAY parse the token because it
  shares `parse-flags.sh`. Kickoff MUST ignore a present unused `.max_loc`
- MUST list `--max-loc=<n|unbound>` in `skills/orchestrate/SKILL.md` Arguments (router
  stays ≤80 lines) and in `docs/commands/orchestrate.md` Flags table
- MUST NOT add `commands/orchestrate.md`
- Effects, exclusion, card `max_loc`, and fixtures: SPEC-033 M15/M16 (cite)

#### Orchestrate `--tier` light path (CDT-207 / CDT-208 / CDT-209)

When `[ "$ORCH_TIER" = "light" ]` (explicit `--tier=light` or auto-size S):

- MUST spawn exactly one scoper-planner at Steps 4–6 (confirms ACs and writes a short plan). MUST NOT parallel-spawn PM+TL. MUST NOT spawn a separate TL design pass (CDT-207)
- MUST still surface open questions at Step 5. MUST still fire SPEC-033 `plan-approve` at Step 6. MUST still write the plan artifact with Tracking (CDT-207)
- MUST still run Step 6c when `ticket_class: auth-secrets` (independent of `--council-tier=skip`)
- MUST skip DAG/task-store at Step 7. MUST create one task. MUST spawn exactly one ic4 at low effort at Step 8. That task MUST NOT set `requires_council` (CDT-208)
  - **CDT-229:** `effort: low` is the omit-path default for that spawn. A non-empty Model map effort token for `ic4` wins (SPEC-037 M27).
- MUST run a single-pass TL diff review at Step 9 with max one rework, then APPROVE or escalate. MUST NOT use the 3-round deadloop as the default (CDT-209). Under autopilot, a qualifying round-2 REQUEST CHANGES takes one automatic extra round (SPEC-033 M17 — cited, not restated)
- MUST default to no council spawn on light. MUST skip simplify 9.5. MUST NOT spawn a separate `@qa` — the IC runs tests and pastes output (CDT-209)
- `--council-tier=skip|light|full` MUST override the tier's council default when both flags are given: EFFECTIVE = `COUNCIL_TIER_OVERRIDE` when that value is not the string `"null"`; else if `[ "$ORCH_TIER" = "light" ]` then skip council; else today's behavior (CDT-209)
- MUST skip Step 12b friction/retro on light. MUST still print orchestration complete and suggest `/wrap-ticket` (CDT-209)
- MUST NOT change Steps 3 and 11 (worktree + ship, including M14 ship-gate) (CDT-209)
- MUST keep SPEC-033 gates (`scope-confirm`, `plan-approve`, `ship-choice`) and gate actors (CDT-209)

#### Orchestrate auto-size at scope-confirm (CDT-210)

When `[ "$ORCH_TIER" = "null" ]` (no `--tier`):

- MUST classify S/M/L at the existing Step 2 `scope-confirm` gate from cheap signals (AC count, estimated files touched, bugfix-vs-feature shape, diff-size guess) with NO extra agent spawn
- MUST show proposed tier + one-line rationale in that same gate (not a new gate)
- Mapping MUST be S → light, M → standard, L → full
- Explicit `--tier` MUST skip classification and win
- Autopilot `proceed` MUST use the proposed tier unless overridden. Decision-card MUST record proposed + selected
- Classification failure or missing signals MUST propose `standard`

### Standup / `/status` (CDT-46-C4 entry)
- User entry for the standup snapshot is `/status` (bare) and `/status standup [TICKET-ID]` via `commands/status.md`. There is no `commands/standup.md`.
- bare `/status` MUST render, in order: standup view → metrics rollup (all sections) → worktree list/status (read-only; SPEC-016 `/status worktree`)
- `/status` and all its subs MUST be **read-only** — MUST NOT mutate worktrees, ledgers, DBs, or tasks
- MUST read agent context files from `.claude/memory/<owner>/context.md`
- MUST check file mtime to detect staleness (not updated in 30 minutes)
- MUST check recent git commits (grep for agent name in Co-Authored-By, last 1 hour)
- MUST flag as STALE if: context.md outdated OR no recent commits OR blocked/waiting without SendMessage to Tech Lead
- MUST detect ready-to-claim tasks by checking depends_on list (all completed = READY) — readiness computed per SPEC-017 "/standup — READY computation"
- MUST auto-escalate (surface for engineer, not send automatically) if: task stale without Tech Lead message, 2+ tasks blocked on same dependency, completed task output unconsumed 30+ minutes
- Metrics sub (`/status metrics`) MUST preserve former `/metrics` flag parity: `--json`, `--section all|council|outcomes|worktree` (engine: `skills/metrics/rollup.sh`)

### Wrap-Ticket
- MUST block wrap if any tasks are in-progress or pending (unless user force-closes)
- MUST extract learnings from agent context files (limit to 3-8 specific bullets). MUST read the context files and the plan from the ticket worktree that `skills/wrap-ticket/resolve-worktree.sh` returns, not from the cwd top level. When the worktree is gone, MUST read `$MROOT` and print a warning (WP 1-06, CDT-278 F20). The plan lookup reads the worktree `.claude/plans/` first, then `$MROOT/.claude/plans/`
- MUST set `TICKET_ID="<TICKET-ID>"` in each wrap-ticket fence that uses `$TICKET_ID`; MUST NOT waive C1 for it (WP 1-06)
- MUST NOT put LLM-written learnings text inside a double-quoted shell literal. The write fence takes the text from a quoted heredoc or a file (WP 1-06, CDT-278 F21)
- MUST append learnings to existing memory (never overwrite)
- MUST warn if any memory file exceeds its SPEC-004 line limit (cortex 100/memory 50/lessons 80/context 60), suggesting consolidation
- MUST check if distillation should auto-trigger based on config and raw memory count
- MUST skip plan update silently if plans.md doesn't exist
- MUST NOT remove worktree if it has uncommitted changes — worktree teardown safety per SPEC-016
- MUST append when writing back to DB memory (SPEC-004 write path). MUST NOT use `INSERT OR REPLACE` for that write.
- MUST preserve SQL escaping for single quotes in DB writes
- MUST idempotently re-close source tracking from the plan `closes:` list (or ticket-id backlog slug fallback) via `skills/backlog/close.sh` — safety net when ship close-out was skipped
- MUST attempt Linear **Done** when MCP is available and a Linear id is known (plan `linear:<ID>`, ticket id, or backlog `linear_id`) — this is the primary terminal for PR-stop tickets left In Review; fail-open if MCP unavailable
- MUST attempt remote `feat/` prune at wrap Step 6.x via `skills/wrap-ticket/prune-remote.sh`. MUST NOT delete protected names (`master`/`main`/`stable`/`develop`/`HEAD`). MUST NOT enumerate `origin/feat/*` (construct names only). Child wrap (`skip_release`) MUST NOT add parent `feat/epic-<parent>`. Remote safety rules (WP 1-06, CDT-278 F22, rv-p0-03; ACs in SPEC-016 `### wp-1-06-branch-deletion-safety`):
  - MUST fetch each allowlisted candidate first: `git fetch origin "+refs/heads/<n>:refs/remotes/origin/<n>"`. `--dry-run` also fetches when `origin` exists.
  - MUST judge safety on the fetched `refs/remotes/origin/<n>` with `skills/lib/git-safety.sh is-merged` (ancestor, `git cherry` with no `+`, or synthetic squash; SPEC-025 M17). MUST NOT judge on `refs/heads/<n>` when `origin` exists.
  - MUST delete with `git push --force-with-lease=refs/heads/<n>:<sha> origin :refs/heads/<n>`, where `<sha>` is the exact SHA that the check evaluated. MUST NOT use a bare `--force`. The lease is allowed on this delete refspec only.
  - A fetch that fails with `couldn't find remote ref` (never pushed) is a silent skip. Only `remote ref does not exist` and `src refspec … does not match` on the push count as already gone.
  - Fail-open: every other fetch or push failure prints one line `remote prune failed: <n>: <err>` (one line per failure, not only the first), deletes nothing more for that name, and wrap continues with exit 0.

### Backlog
- MUST auto-initialize local backlog structure if missing (silently for add/close) — local files are a **mandatory write-through cache**, not optional
- MUST generate slug from title: lowercase, hyphen-joined, stripped punctuation, max ~50 chars
- MUST append -2, -3 etc. on slug collision
- MUST use format: `.claude/backlog.md` (index) + `.claude/backlog/<slug>.md` (items) for local write-through
- MUST track status: PENDING, IN_PROGRESS (claimed, CDT-646), DEFERRED, or a terminal status per § Backlog terminal status classification
- MUST provide offline ticket verbs `create` / `claim` / `close` over the local store only — `skills/backlog/ticket.sh` (CDT-646): a ticket, an epic, and a child (item frontmatter `kind`, plus the SPEC-025 epic fields) are created, claimed, and closed with zero network and zero Linear MCP calls; each verb resolves the root with § Backlog root rule, prints the store path, and exits `0` ok / `1` verb failure / `64` usage. `claim` writes `**Status**: IN_PROGRESS` + a `*Claimed:*` footer and re-tags the index row in place (the row stays under `## Pending`); it is idempotent per owner and refuses a closed item (exit 1). `create` and `close` reuse the existing writers (`skills/backlog/add.sh`, `skills/backlog/close.sh`) — the verb CLI MUST NOT fork a second write path.
- MUST include Problem, Goal, Notes sections in item files
- MUST search case-insensitive for close target (slug or title)
- MUST ask user to clarify if multiple matches on close
- MUST provide a deterministic subprocess CLI `skills/backlog/close.sh` for close + verify (idempotent; no git commit inside the script)
- **Backlog root rule (CDT-351).** `close.sh` (close + verify) and `reconcile.sh` MUST resolve the backlog root as `--root PATH` if set, else `$MROOT` — the parent of `git rev-parse --git-common-dir`, the same root `/backlog add` writes (SPEC-002 shared-root) — else `pwd` outside a git repository. Every linked worktree therefore reads and writes the one shared store. The former default (`git rev-parse --show-toplevel`) is withdrawn.
- **Local store is the source of truth; Linear sync is opt-in (CDT-646; supersedes the CDT-54 Linear-first rule).** Every ticket record lives in the local store, and every Surface writes it **first**. Linear is consulted and updated only when the project key `linear_sync` reads `on` (§ Linear sync is opt-in). With the key `off` — the default — a Surface MUST NOT issue any Linear MCP call: no create, no fetch, no list, no status write, no project lookup. A Surface MUST complete its whole job from the local store in that state, and MUST NOT print a Linear-unavailable notice for a call it never made.
- **One reader of the key (MUST).** `skills/backlog/linear-gate.sh` is the only code that reads `linear_sync` (SPEC-002 D1). Surfaces bind it once per run (kickoff Step 1, orchestrate Step 1, epic Step 0, status) and print one `linear_sync=<off|on>` line. Resolution: `$LINEAR_SYNC` (one run) → `<root>/.claude/dev-team/config.json` (project) → `off`. An absent key, absent file, invalid JSON, a non-boolean token, or no `jq` resolves `off` — the offline path is the fail-closed path. `linear-gate.sh sync -- CMD` runs `CMD` only when the key is `on`; that seam is the only ordered Linear handoff.
- **Ordering on the `on` path (MUST).** Every state transition — claim, close, epic child materialize, ship close-out — writes the local store **first** and the Linear mirror second. `create` is the one-write case: the Surface gathers the Linear id first and the single local write carries it as `linear_id`, so the item is never written twice for the linkage. A Linear failure never rolls back or blocks the local write; the Surface prints one line and continues (the CDT-54 fail-open posture, now on the sync leg only).
- **Every reading Surface MUST keep working with Linear off (MUST).** `/kickoff`, `/orchestrate`, `/status`, and `/epic` each route its Linear call sites through the gate and each has a test receipt that proves the offline path: `skills/backlog/surfaces-gate-test.sh` (`AC4: <surface>-*`).
- **MCP-down fail-open.** When Linear MCP is absent or errors **on the `on` path**, add/list/close MUST degrade to local-only semantics, emit a single one-line notice, and MUST NOT block, retry-loop, or hard-fail the Surface. With the key `off` there is no Linear leg: no notice, no retry, no failure — the local path is the designed path (CDT-646).
- **MUST NOT commit process trackers.** Skills/commands MUST NOT stage or commit `.claude/backlog*`, `.claude/plans*`, `.claude/dev-team/config.json`, or other process state under `.claude/` as product delivery (v1.0 invariant: `.claude` process state never upstream). The ticket store, its index, and the `linear_sync` config remain on disk only.
- **MUST inline self-contained content in Linear descriptions.** `/backlog add` MUST inline the actual problem/goal substance in the Linear description — never a bare pointer to a local-only file path (a worktree-relative path, `.claude/plans/**`, `.claude/backlog/**`). Linear is read by teammates and agents with no access to the authoring checkout's disk. A local path MAY be added as a supplementary cross-reference after the inlined substance, never as a substitute for it (origin: CDT-111 — a Linear issue was created pointing solely at a local `.claude/plans/**` file).
- **MUST provide a non-interactive write-back path (contract home).** `skills/backlog/SKILL.md` § Programmatic write-back protocol is the contract home (SPEC-002 D1) for any skill that needs to write a backlog item without a user turn: content pre-supplied (skipping the interactive ask), dedup guard fixed to suffix (the abort branch is unavailable non-interactively), and MCP mode either Linear-first (default) or a caller-declared `--local-only`. Citing callers MUST NOT reimplement this logic independently. Known callers: `skills/brainstorm/SKILL.md` Step 4c, `skills/refactor/SKILL.md` § 2.2a.5 (`--local-only`, SPEC-031), `commands/retro.md` `--auto` mode (SPEC-012).

#### Backlog terminal status classification (CDT-160)

Shared closed/open classification for local item-file `**Status**` values and for
`--linear-verdicts` state strings consumed by reconcile. Contract home for the
matcher is `skills/backlog/terminal-status.sh` (SPEC-002 D1); `close.sh` and
`reconcile.sh` MUST use that single definition — MUST NOT maintain a second
inline copy.

- **MUST** classify a status string as **closed** (terminal) iff, after
  case-fold to uppercase and trim of leading/trailing whitespace, it **token-matches**
  one of:
  - `COMPLETED`
  - `DONE`
  - `FIXED/CLOSED` | `FIXED-CLOSED` | `FIXED CLOSED`
  - `CLOSED`
  - `CANCELLED` | `CANCELED`
- **Token-match (normative).** The status MUST begin with a terminal token above;
  the token boundary is end-of-string **or** a character that is not
  `[A-Z0-9]` (so trailing noise such as ` (CDT-99)`, ` — note`, or a parenthetical
  is allowed). Unanchored substring match is **forbidden** (e.g. `UNDONE` MUST
  stay open; it must not match `DONE`).
- **MUST** treat the following as **open** (not closed): `PENDING`, `DEFERRED`,
  empty/blank item-file status, and any unrecognized string.
- **Blank verdict is non-terminal (CDT-267).** A **blank state in
  `--linear-verdicts`** — a TSV line with an empty state, a bare slug line with
  no state, or a JSON state of `""` or `null` — MUST be treated as **open**. The
  verdict has no effect: the slug falls through to its local item-file status,
  so a locally open item stays open and reconcile writes nothing for it. The
  former rule "blank verdict = terminal" is withdrawn: it deleted open items when
  a producer wrote an empty state. No in-tree `--linear-verdicts` producer relied
  on it (only the interactive `/backlog reconcile` session writes a verdicts file).
- **Parity (MUST).** For any non-blank status string, `close.sh` (verify +
  re-close idempotency path) and `reconcile.sh` (local prune + verdicts
  classification) MUST return the same closed/open boolean.
- **Write surface (MUST NOT expand).** `close.sh --status` remains
  `COMPLETED|FIXED/CLOSED` only. Classification of `DONE` / `CANCELLED` /
  `CANCELED` / bare `CLOSED` is read-side only (verify, Already-closed, prune) —
  close MUST NOT emit those tokens as the written `**Status**` line.
- **Idempotency (MUST).** When item `**Status**` is already closed per the
  shared matcher, `close.sh` MUST print `Already closed:` and exit 0 without
  rewriting; `close.sh verify` MUST exit 0.

#### Backlog add dedup guard

- MUST NOT write a silent duplicate index row for an existing slug on `/backlog add`. When the
  generated slug already has an index row (or item file), `/backlog add` MUST either (a) append a
  numeric suffix (`-2`, `-3`, …) to create a distinct new slug per the slug-collision rule above,
  or (b) abort with a message naming the pre-existing slug — it MUST NOT append a second row keyed
  to the same slug. This makes duplicate rows for one slug an invariant the index never carries by
  construction, complementing the reconcile collapse step below (which repairs indexes that
  predate this guard).

#### Linear sync is opt-in (CDT-646)

Contract home for the tracker-inversion key. The local store owns ticket records;
Linear is a per-project mirror you turn on.

**The key.**

| Field | Value |
|---|---|
| Key | `linear_sync` |
| File | `$MROOT/.claude/dev-team/config.json` (JSON, sibling of `models.local.json`; git-ignored — process state, never committed) |
| Accepted values | `true` / `false` (JSON), and the string spellings `on`, `off`, `1`, `0` |
| Default | `off` — absent key, absent file, invalid JSON, unknown token, or no `jq` |
| Per-run override | `$LINEAR_SYNC` (same token vocabulary), wins over the file |
| Writer | `skills/backlog/linear-gate.sh set --root PATH on|off` — the only writer of the key; tmp+rename through `skills/lib/portable.sh atomic_write`, refuses a file that is not valid JSON |
| Reader | `skills/backlog/linear-gate.sh` only — one reader for the whole plugin (SPEC-002 D1) |

**The gate CLI** (subprocess-only, bash-only, never sourced, no network):

| Invocation | Behavior | Exit |
|---|---|---|
| `linear-gate.sh status [--root PATH]` | prints `on` or `off` | 0 |
| `linear-gate.sh enabled [--root PATH]` | predicate form | 0 on · 1 off |
| `linear-gate.sh set --root PATH on\|off` | writes the key, prints `linear_sync=<v>: <config path>` | 0 · 1 write refused |
| `linear-gate.sh sync [--root PATH] -- CMD …` | runs `CMD` **only** when `on`; prints one `linear-skip:` line and runs nothing when `off` | `CMD` rc · 0 on the skip · 64 unusable `CMD` |

Root resolution matches § Backlog root rule: `--root`, else `$MROOT`, else `pwd` — one
key per project, shared by every linked worktree.

**Surface bindings.** Each reading Surface binds the value once per run and prints
`linear_sync=<off|on>`:

| Surface | Bind site | Off behavior |
|---|---|---|
| `/kickoff` | `skills/kickoff/SKILL.md` § Ticket source gate | intake reads the backlog store; zero Linear calls |
| `/orchestrate` | `skills/orchestrate/steps/01-fetch.md` § Tracker-plane gate; `11-ship.md` § Linear lifecycle | intake order starts at Backlog; ship prints `linear_sync=off — local tracker close only` |
| `/status` | `commands/status.md` § Tracker plane (+ `skills/standup/SKILL.md` Step 1) | open set from the store; no Linear call in any sub, gate `on` or `off` |
| `/epic` | `skills/epic/run-start.md` Step 0 (+ Modes A/B/E/F) | `state.json` + backlog store only; `linear_project_id` and child `linear_id` stay null |

**Claim stamp.** `close.sh claim` writes `**Status**: IN_PROGRESS[ (<owner>)]` and a
`*Claimed: <date>[ by <owner>]*` footer, and re-tags the index row in place under
`## Pending`. `IN_PROGRESS` is an **open** status: § Backlog terminal status
classification keeps it non-terminal, so sweep, reconcile, and the open-set readers
treat a claimed item as open. The matcher is `skills/backlog/terminal-status.sh
is-claimed` — one copy.

**Item frontmatter `kind`.** `kind: ticket|epic|child` is an optional item field
written by `skills/backlog/add.sh` (`--kind`, plus the SPEC-025 epic fields
`epic_parent` / `child_id` / `depends_on` / `estimate` / `agent`). An item with no
frontmatter keeps its pre-CDT-646 shape. Close and reconcile preserve it.

**Test seam.** `$LINEAR_SYNC_CMD` (space-separated argv) names a caller's Linear
bridge. `skills/backlog/ticket.sh` appends the item's `--linear-id` when present and
hands the command to the gate, so a test can prove both halves of the rule: the
bridge never runs with the gate `off`, and with `on` it runs **after** the local
write (`skills/backlog/ticket-test.sh` AC4/AC5).

#### Linear reconcile (`/backlog reconcile`)

The reconcile subcommand is an **idempotent** repair pass that brings the `.claude/backlog.md`
index into agreement with the `.claude/backlog/<slug>.md` item files (and, when reachable, with
Linear). It is a hygiene operation — it removes dead/duplicate index rows and **prunes** terminal
items, but MUST NOT invent new backlog items. The local write-through is a disposable cache, not
an archive: Linear (when linked) or git/commit history is the durable record for done work, so
reconcile never retains a `## Completed` archive on disk — terminal items are deleted, not moved.

- MUST operate over both stores: the index (`.claude/backlog.md`) and the per-item files
  (`.claude/backlog/<slug>.md`), **including item files with no corresponding index row**
  (orphans — never dual-written via `add`, or predating this convention). It MUST resolve the
  root with the § Backlog root rule (`--root` if set, else `$MROOT`, else `pwd`), so every
  worktree reconciles the one shared store.

- **Precedence (normative).** For each index entry, the source of truth is determined as follows:
  - **Linear reachable (primary).** When the Linear MCP is reachable AND the index entry has a
    Linear counterpart, Linear issue state is authoritative. An index entry whose Linear issue is
    `Done` / `Cancelled` / `Completed` (or the team's equivalent terminal state) MUST be **pruned**
    — item file deleted, index row dropped.
  - **Linear unreachable, or no Linear counterpart (fallback).** When the Linear MCP is
    unreachable, OR an item has no Linear counterpart, local item-file status is authoritative:
    - Rows whose item file `Status` is **closed** per §"Backlog terminal status
      classification" (including `COMPLETED` / `DONE` / `FIXED-CLOSED` /
      `FIXED/CLOSED` / `CLOSED` / `CANCELLED` / `CANCELED`, case-insensitive,
      token-match) MUST be **pruned** (item file deleted, index row dropped).
    - Index rows with **no** corresponding item file MUST be removed (dead references).
    - Duplicate rows for one slug MUST collapse to a single row (repairs pre-guard indexes; see
      the add dedup guard above).

- **Slug charset validation (normative).** A slug parsed out of an index row (or otherwise used to
  build a path under `.claude/backlog/`) is untrusted input — it is a substring of a file the repo
  (or a synced/imported index) controls. Before a slug is used to construct any path, and therefore
  before any existence check, item-file read, write, or delete, both `reconcile.sh` and `close.sh`
  MUST validate it against `^[A-Za-z0-9_-]+$` — the same charset `skills/worktree-lib.sh`
  `validate_slug()` enforces for worktree slugs. A slug that fails MUST NOT reach the filesystem:
  no `-f` test, no read, no write, no `rm`/`mv`.
  For **reconcile**: its row MUST survive in the index and MUST be reported in the run's
  action list, in the style of the `ORPHAN not pruned` notice. An invalid row is specifically
  **not** a dead reference: reconcile never looked for its item file, so it has no evidence either
  way, and dropping the row would discard a possibly-real item on the strength of data it just
  rejected. This closes a path escape — `../../../../etc/foo` is a syntactically valid index-row
  slug that would otherwise resolve outside `.claude/backlog/` and be passed to `rm`.
  For **close.sh**: the same charset MUST be enforced at every site that builds
  `.claude/backlog/<slug>.md` (direct QUERY basename match, index-link resolution in `find_slugs`,
  verify path, close main path, and `update_index` item-file read). Free-text QUERY used only for
  title/substring search may contain spaces and is not itself a slug — guard the *resolved* slug
  before path use. When no path-safe match exists (including when the only index hit is a traversal
  slug), close/verify MUST fail closed with a non-zero exit and an error naming the rejection (or
  "no backlog item matching"); they MUST NOT open, write, or otherwise touch paths outside
  `.claude/backlog/`.
  The guard belongs only where a slug becomes a path. Index bookkeeping over the raw string
  (duplicate detection, first-seen row text, re-emission) touches no filesystem and stays unguarded.
  Slugs read from `--linear-verdicts` need no guard either — they are lookup keys that can mark an
  already-indexed slug terminal but can never introduce a path — and orphan-scan slugs are derived
  from real directory entries, so they cannot escape by construction.

- **Orphan item files (normative).** A file under `.claude/backlog/` with no index row at all MUST
  be classified by its own `Status`:
  - Terminal status → pruned (deleted), same as a completed indexed row.
  - Open or unrecognized status → left untouched on disk and reported (e.g. `ORPHAN not pruned`).
    MUST NOT be deleted (would silently discard un-shipped work with no other record) and MUST NOT
    be auto-added to the index (would be inventing a new item) — resolution is a human decision
    (`/backlog add` to track it properly, or delete it manually if it's stale).

- **Idempotency (MUST).** A second consecutive `/backlog reconcile` run over an already-reconciled
  store MUST produce zero changes (no row removals, no item-file deletions, no diff) other than
  re-reporting any still-unresolved open orphans (a notice, not a state change). Reconcile MUST be
  safe to run repeatedly. A row rejected by slug charset validation re-reports its skip notice on
  every run for the same reason: like an unresolved open orphan it is a notice, not a state change,
  and does not violate this MUST — the store cannot converge until a human repairs the row.

- **Linear path is best-effort (MUST).** The Linear query is best-effort: any MCP failure
  (absent, unauthenticated, timeout, or per-issue error) MUST degrade the affected entries to the
  local item-file fallback above, emit a single one-line notice, and continue — it MUST NOT block,
  retry-loop, or fail the reconcile pass on Linear unavailability. This mirrors SPEC-025 M5's
  degradation posture (Linear preferred when reachable; local write-through always; one-line notice
  on MCP fail). A reconcile run therefore always terminates with a consistent local index even when
  Linear is wholly unavailable. Bash engines MUST retain the `--linear-verdicts` bridge (session
  builds verdicts via MCP; scripts never call MCP).

- Reconcile is a superset-safe complement to the ship-time / wrap-ticket close-out MUSTs above:
  those close specific items named by a plan `closes:` list; reconcile sweeps the whole index for
  drift (dead rows, stale `PENDING` rows for items Linear has since closed, duplicates). It does
  not replace them.

#### Backlog write integrity (WP 1-04)

Contract home for the backlog lock, the line-preserving reconcile and the
atomic-write rule. `skills/backlog/lock.sh` implements the lock.
`skills/lib/portable.sh` defines exactly one function, `atomic_write`; its
only other content is `set -u` and a subprocess entry point that calls
`atomic_write`.

- **Shared lock (MUST).** `close.sh` in close mode and `reconcile.sh` in apply
  mode MUST hold one shared lock for the whole read-decide-write: from the first
  read that a write decision uses to the last write. The lock is the directory
  `<root>/.claude/backlog.lock/`, created with `mkdir` (atomic on every POSIX
  filesystem). `close.sh verify` and `reconcile.sh --dry-run` write nothing and
  MUST NOT take the lock.
  - The holder MUST write the file `stamp` in the lock directory. It holds one
    line, `<epoch-seconds> <ISO-8601-UTC> <owner>` (the SPEC-016 `.wt-lock`
    format plus an owner id).
  - The stamp write MUST be exclusive (noclobber): it MUST fail when a stamp
    already exists, never overwrite one (CDT-637 — a plain `>` lets a
    descheduled first acquirer overwrite the reclaimer's stamp, so both
    believe they hold the lock). The holder MUST check that the stamp write
    succeeds. When it fails, the holder MUST retry the acquire loop a bounded
    number of times; if it still fails, the holder MUST remove the lock
    directory only when it is empty (an empty-dir guard — never a stamped
    one) and exit `1`.
  - Staleness is decided by age only. A lock is stale when its stamp epoch is
    `BACKLOG_LOCK_TTL_SECONDS` (default 60) or more seconds old. A missing or
    unparseable stamp that is still missing or unparseable after a 1 s re-read
    is stale. Staleness MUST NOT depend on a PID liveness check: PIDs are not
    reliable across WSL and container boundaries.
  - A process that finds a fresh lock MUST wait at most
    `BACKLOG_LOCK_WAIT_SECONDS` (default 30). When the wait ends, it MUST exit
    `1` with the lock path on stderr and MUST NOT change any file.
  - A process MUST fail fast (exit `1`, lock path on stderr, no file changes)
    only when a failed `mkdir` finds no lock directory and `<root>/.claude` is
    not writable. It MUST treat any other failed `mkdir` as contention.
  - When a lock is released or reclaimed between the checks, the process MUST
    retry within the same `BACKLOG_LOCK_WAIT_SECONDS` budget.
  - A process that finds a stale lock MUST reclaim it (rename it aside, remove
    it, then retry `mkdir`). It MUST NOT assume ownership without a successful
    `mkdir`.
  - Documented residual: two processes can reclaim one stale lock at the same
    time. When a third process acquires the lock in the hand-back window, two
    holders can overlap. The worst case is one lost index update. Each file
    write stays atomic (`atomic_write`), and the item file keeps its terminal
    status, and the next `/backlog reconcile` or re-close repairs the index;
    `close.sh verify` checks the item file only.
  - The holder MUST release the lock on every exit path, through a trap on
    `EXIT`, `INT` and `TERM`. It MUST remove the lock only while the stamp still
    holds its own owner id.
  - The critical section MUST stay well under the TTL. `/backlog add` does not
    take the lock yet (follow-up).
- **Verdict JSON (MUST).** `reconcile.sh` MUST parse a JSON verdicts file with
  `jq`, never with a regular expression. The result MUST NOT depend on key
  order. Format detection: when the first non-blank character of the verdicts
  file is `{` or `[`, the file is JSON; any other file is TSV. Accepted JSON
  shapes: a flat object `{"<slug>":"<state>",...}`, or an array of objects. In
  an array object, `slug` wins over `id` and `state` wins over `status`; a key
  with a `null` value counts as absent. For JSON input only: malformed JSON, another
  top-level type, a non-object array element, an element with no string slug, or
  a state that is not a string or `null` MUST give exit `1` with no file changes.
  When `jq` is absent, reconcile MUST refuse a JSON verdicts file (exit `1`, no
  writes). A TSV verdicts file does not need `jq`.
- **Line-preserving reconcile (MUST).** Reconcile MUST drop only the index rows
  it decides to remove: terminal (pruned), dead-reference and duplicate rows.
  Every other line — headings, prose, blank lines, nested content and kept rows —
  MUST stay byte-identical and in its original position; a missing final
  newline is added when the index is rewritten. Reconcile MUST NOT add,
  move, re-order or re-tag lines. When it drops no row, it MUST NOT rewrite the
  index. This supersedes the earlier "rebuild the index" behavior.
- **Close index update (MUST).** After `close.sh` closes or re-closes a slug, the
  index MUST hold exactly one `## Completed` header and exactly one row for that
  slug, including when `## Completed` is the last line (with or without a
  trailing newline) and when an old row for the slug directly follows the
  header. The update MUST NOT use awk `getline`. awk MUST receive user values
  (`--note`, `--ticket`, `--sha`, row text, slug) through `ENVIRON`, never `-v`,
  so escapes (`\t`, `\n`, `\\`) and `&`, `/` stay byte-for-byte.
- **Item title (MUST).** Every `close.sh` site that reads an item title MUST use
  the first `^# ` line after the YAML frontmatter, never `head -n 1`.
- **Atomic in-directory writes (MUST).** Every file rewrite by `close.sh` and
  `reconcile.sh`, and every `skills/release-train/train-lib.sh` rewrite of
  `queue.json` (SPEC-023 M1), `plugin.json` and `marketplace.json`, MUST go
  through `atomic_write <dest> <cmd> [args...]` in `skills/lib/portable.sh`.
  The Python in-place writers in `train-lib.sh` (the `renumber` CHANGELOG
  headings, `resolve-tdd-index`, `resolve-vh` and `resolve-changelog --out`)
  are out of scope for WP 1-04. They are a known follow-up. `atomic_write`
  MUST meet these rules:
  - The temp file MUST be created in the destination directory, named
    `.<basename>.tmp.XXXXXX`. A temp name MUST NOT match `*.md`.
  - The temp file MUST take the prior mode of the destination (`stat -c %a`,
    else `stat -f %Lp`); a new destination takes `0666` masked by the umask.
  - The rename MUST stay in the destination directory, so it is atomic and never
    crosses a filesystem.
  - When the producer command fails, `atomic_write` MUST remove the temp file,
    leave the destination unchanged and return non-zero.
  - Writing a temp file under `${TMPDIR:-/tmp}` and then moving it into the
    repository is forbidden for these scripts.
- **Empty arrays (MUST).** `close.sh`, `reconcile.sh`, `lock.sh` and
  `portable.sh` MUST NOT expand a possibly-empty array without a guard
  (`${a[@]+"${a[@]}"}`): bash 4.0-4.3 fails on it under `set -u`.

## SHOULD

- SHOULD detect deferred/follow-up items from wrap-ticket learnings and offer to add backlog entries
- SHOULD update Linear issue status at phase transitions in orchestrate (if Linear available)
- SHOULD suggest specific actions in standup (e.g., "ic5 Task 2 looks stale — check context or SendMessage")
- SHOULD group standup output by status: in_progress, pending/ready, pending/blocked, completed
- SHOULD adjust brainstorm complexity assessment based on user answers
- SHOULD add a `--council-tier` row to the `docs/commands/orchestrate.md` Flags table (CDT-206 docs backfill; `--tier` row is MUST above)

## Test

- Verify brainstorm enforces 4-round questioning (no shortcuts)
- Verify kickoff spawns 3 agents in parallel and collects all outputs
- Verify kickoff pauses on >4 open questions from PM
- Verify orchestrate enforces LOC caps on **counted** implementation code only (SPEC-033 M15)
- Verify orchestrate exempts generated code (specs, tests) from LOC caps **and** excludes
  M15 built-in lockfiles/`*.snap`/vendored prefixes plus `.gitattributes linguist-generated`
- Verify a 1400-line lockfile or `*.snap` does **not** trip the per-file cap; a 1400-line
  hand-written implementation file does
- Verify `/setup project` seeds `.gitattributes` `linguist-generated` for M15 built-in
  paths (create or append-missing; re-run does not clobber `AGENTS.md`)
- Verify standup detects stale tasks (mtime > 30min)
- Verify wrap-ticket blocks on in-progress tasks
- Verify `bash skills/wrap-ticket/prune-remote-test.sh` (allowlist accept/reject; bare-remote fixtures: FF ancestor and squash would-delete and live delete; unique `+` leftover; remote ahead of a merged local branch kept; stale tracking ref; lease refused when the remote moves; fetch and push failure classification; one `remote prune failed:` line per failure; SKILL 6.x `plugin-dir.sh file skills/wrap-ticket/prune-remote.sh`; naive `--delete || true` pair gone; no bare `--force`) (WP 1-06)
- Verify `bash skills/wrap-ticket/wrap-ticket-test.sh` (learnings root, `TICKET_ID` literals, step order, learnings payload safety, `CHILD_WT` defaults, exact worktree match, legacy delete keeps an unmerged branch) (WP 1-06)
- Verify backlog slug generation handles collisions
- Verify `close.sh` closes item + moves index line; verify is idempotent; verify gate fails while PENDING
- Verify `close.sh verify` exits 0 for item Status DONE / CANCELLED / CANCELED / FIXED/CLOSED (with optional trailing noise); exits non-zero for PENDING / DEFERRED / UNDONE
- Verify re-close of an already-DONE (or CANCELLED) item prints `Already closed:` and does not rewrite Status
- Verify `close.sh --status` rejects values other than COMPLETED|FIXED/CLOSED (write surface unchanged)
- Verify shared matcher unit cases: each AC2 terminal token closed; UNDONE and other substring false-positives open
- Verify orchestrate plan includes Tracking/closes and ship DoD runs close on feature worktree
- Verify `/backlog add` for an existing slug never writes a second row keyed to that slug (suffixes `-2`/`-3` or aborts with a message)
- Verify `/backlog reconcile` prunes (deletes item file + drops index row) rows whose item file is closed per shared terminal classification (COMPLETED/DONE/FIXED-CLOSED/CANCELLED/…), removes index rows with no item file (dead refs), and collapses duplicate rows for one slug
- Verify `/backlog reconcile` prunes an item when the Linear issue is Done/Cancelled/Completed and the MCP is reachable (Linear-SoT precedence)
- Verify `/backlog reconcile` degrades to the local item-file fallback with a one-line notice (no block, no fail) when the Linear MCP is unreachable
- Verify `/backlog reconcile` prunes a closed-status orphan item file (no index row) and leaves an open/unrecognized-status orphan untouched and reported, never inventing an index row for it
- Verify a second consecutive `/backlog reconcile` produces zero changes (idempotency)
- Verify `/backlog reconcile` performs no filesystem operation for an index row whose slug is not `^[A-Za-z0-9_-]+$` (e.g. a `../`-traversal slug): no existence check, no read, no delete inside or outside `.claude/backlog/`; the row survives in the index, the skip is reported, and the run still exits 0
- Verify `close.sh` (close + verify) performs no filesystem operation for a traversal-shaped or otherwise non-`^[A-Za-z0-9_-]+$` resolved slug (e.g. index row `backlog/../../../canary/pwned.md` matched by title): no path construction that escapes `.claude/backlog/`; canary outside backlog untouched; non-zero exit / clear error; valid sibling slug still closes and verifies
- Verify brainstorm offers backlog/Linear write-back after synthesis is confirmed (unless `/kickoff` runs immediately), and that a filed item's Linear description contains inlined synthesis text, not only a local plan-file path
- Verify the Programmatic write-back protocol's non-interactive callers (refactor auto-chain, retro `--auto`) never hit an interactive ask and never silently write a duplicate slug row on collision (suffix, not abort)
- Verify `parse-flags.sh` omit → `"tier": null`; `--tier=light|standard|full` → matching string; 6-key JSON (`enabled`, `bump`, `source`, `council_tier`, `tier`, `max_loc`)
- Verify `parse-flags.sh` omit → `"max_loc": null`; `--max-loc=4000` → JSON number `4000`; `--max-loc=unbound` → JSON string `"unbound"`; independent of `--tier`/`--council-tier`/`--autopilot`
- Verify malformed `--max-loc` exits 64 with stderr and no success JSON: junk, `0`, negative, `UNBOUND`/`off`/`none`/`unlimited`/`inf`, empty `--max-loc=`, bare `--max-loc`, space form
- Verify duplicate `--max-loc` last-wins (same-value and different-value); env `MAX_LOC` / `AUTOPILOT_MAX_LOC` ignored
- Verify `read-cards.sh` backfills absent `max_loc` as JSON `null`
- Verify `--tier` is independent of `--council-tier` and `--autopilot` on one invocation (`--tier=light` does not set `council_tier`; reverse also holds)
- Verify malformed `--tier` exits 64 with stderr and no success JSON: unknown (`skip`, `bogus`, `std`, `max`), empty `--tier=`, bare `--tier`, space form `--tier light`, case (`LIGHT`, `Full`), duplicate `--tier` / `--tier=*` even when values match
- Verify `--tier=<value>` is accepted in any argv position mixed with `--autopilot` / `--council-tier` / `--resume-ship`
- Verify `bash skills/autopilot/test.sh` passes
- Verify `skills/orchestrate/SKILL.md` lists `--tier=light|standard|full`, includes a per-tier table (`standard`/`full` = steps 0–12; `light` = scoper-planner, skip DAG, one IC4, single-pass TL, no council default, wrap-lite), and stays ≤80 lines
- Verify `bash skills/orchestrate/router-static-test.sh` passes; T7 still requires commands/orchestrate.md to be absent; T6 MUST NOT needle bare `--tier`; T10 allows `[ "$ORCH_TIER" = "light" ]` only in 02-scope / 04–10 / 12-wrap and forbids `!=`; T11 else-branch still has PM+TL, DAG, QA spawn, 3-round deadloop
- Verify `docs/commands/orchestrate.md` Flags table documents `--tier` with `standard`/`full` = current pipeline, `light` step map, no `--tier` auto-size at Step 2, independent of `--council-tier`
- Verify Step 0 binds `.tier` from the same `parse-flags.sh` call and a parse 64 halt occurs before fetch/worktree/spawns
- Verify `skills/kickoff/SKILL.md` does not document `--tier`; kickoff still runs when `.tier` is present and unused
- Verify light path: 04 scoper-planner; 07 skip DAG; 08 one `@ic4`; 09 single-pass; 10 no `@qa` spawn; 12 skip 12b (`router-static-test.sh` T12)
- Verify Step 2 auto-size when `[ "$ORCH_TIER" = "null" ]`: S → light, M → standard, L → full; classify-fail → standard; explicit `--tier` skips classify
- Verify Step 6c (CDT-244): `06-design.md` has `Step 6c`, `/council --plan`, `flavors/security.md`; kickoff SKILL has the token list and MUST NOT invoke `/council --plan`; orchestrate SKILL / `00-resolve.md` / `parse-flags.sh` have no `--security` (`router-static-test.sh` T14)
- Verify Glossary carve-out (CDT-589-C1): `bash skills/orchestrate/ticket-class-test.sh` (existing 8 cases plus carve-out cases; hermetic via `TICKET_CLASS_GLOSSARY`; no Linear fetch)
- Verify `bash skills/orchestrate/router-static-test.sh` T25 stays green and the four-home carve-out clause is present (T14 token list unchanged)
- Verify `skills/council/SKILL.md` Phase 2: caller MAY append flavor names to `plan.flavors` after preflight; investigator.md output schema always wins over a flavor’s `output_shape_constraint` (`router-static-test.sh` T15)
- Verify `close.sh` and `reconcile.sh` default to the `$MROOT` store when run from a linked worktree (real `git worktree add` fixture): close and verify exit 0, act on the MROOT store and create no `.claude/backlog*` in the worktree (CDT-351)
- Verify the backlog lock: a held fresh lock makes close/reconcile wait, then exit 1 naming the lock path with no file changes; a stale stamp is reclaimed; every exit path (success, error, INT, TERM) removes the lock; verify and `--dry-run` take no lock
- Verify a blank verdict (empty TSV state, bare slug, JSON `""`) prunes nothing, and malformed verdict JSON exits 1 with no writes
- Verify reconcile keeps every non-dropped index line byte-identical, except that a missing final newline is added when the index is rewritten, and a second run reports no changes
- Verify `atomic_write` keeps the prior mode (GNU and shimmed BSD `stat`), leaves no temp file after success or producer failure, and creates the temp file in the destination directory

## Validation

- Brainstorm output saved to `.claude/plans/<date>-brainstorm-<slug>.md`
- Kickoff produces spec + task graph
- Kickoff creates/reuses a worktree (bare `<TICKET-ID>` slug) before the PM/TL spawn and commits spec/plan/CONTEXT.md inside `$WT_PATH` on `feat/<TICKET-ID>` — never on master/current branch
- Kickoff leaves the worktree in place (no `release`) and prints `$WT_PATH` + branch + resume line
- Orchestrate creates PR within counted LOC caps (M15 exclusion; specs/tests still exempt)
- `--max-loc` parse: omit → JSON `max_loc` null; `n`/`unbound` accepted; malformed → exit 64 before pipeline start (`bash skills/autopilot/test.sh`)
- `docs/commands/orchestrate.md` Flags table documents `--max-loc=<n|unbound>`
- Orchestrate router lists `--max-loc=<n|unbound>`; SKILL.md ≤80 lines
- Standup correctly identifies READY vs WAITING tasks
- Wrap-ticket extracts 3-8 specific learnings
- Ship closes backlog write-through; Linear In Review on PR-stop / Done on master-land; wrap Done safety net; no staging `.claude/backlog*` into product commits
- `/backlog reconcile` is idempotent (second run is a no-op) and degrades cleanly with Linear absent
- `/backlog add` on an existing slug produces no silent duplicate index row
- `bash skills/backlog/test.sh` passes
- `bash skills/backlog/reconcile-test.sh` and `bash skills/release-train/test.sh` pass (WP 1-04 lock, root, verdict and atomic-write cases)
- Brainstorm Step 4c offers backlog/Linear write-back; a filed Linear description is self-contained (no bare local-file pointer)
- `/orchestrate --tier` parse: omit → JSON `tier` null; `light|standard|full` accepted; malformed → exit 64 before pipeline start (`bash skills/autopilot/test.sh`)
- `--tier` identity: `standard`/`full` run today's Step 0–12; omit auto-sizes at Step 2; `light` runs the light path; SPEC-033 gates unchanged
- Orchestrate router lists `--tier` + per-tier table (light = scoper-planner / skip DAG / one IC4 / single-pass TL / no council default / wrap-lite); SKILL.md ≤80 lines; no `commands/orchestrate.md` (`bash skills/orchestrate/router-static-test.sh`)
- `docs/commands/orchestrate.md` Flags table documents `--tier` (pipeline cost tier; auto-size; independent of `--council-tier`)
- Glossary carve-out (CDT-589-C1): `bash skills/orchestrate/ticket-class-test.sh` and `bash skills/orchestrate/router-static-test.sh` exit 0; four-home clause present; no plugin-dir glossary source
- Per-AC receipts (CDT-595): `bash skills/orchestrate/ticket-class-test.sh --ac AC7` exits 0 and prints `ok AC7:` lines; full run last stdout line is `PASS=<n> FAIL=<m>`

## Open Questions

- [x] ~~Should orchestrate's LOC caps apply to generated code?~~ **Resolved: No** — caps apply to hand-written implementation only. Generated code (specs, tests) is exempt.
- [ ] Is the 30-minute staleness threshold for standup appropriate for all project sizes?
- [x] ~~Should wrap-ticket automatically close the Linear issue, or just suggest it?~~ **Resolved: attempt Done when MCP available (fail-open); checklist remains for manual verify. Backlog close is automatic via close.sh.**
- [x] ~~Done at PR-open?~~ **No — Linear In Review until master; Done at master-land or wrap (post-merge).**
- [ ] Should kickoff auto-invoke brainstorm when ticket text is <50 words (too vague)?

## Version History

| Date | Change |
|------|--------|
| 2026-12-29 | CDT-821: scoped (light) — receipts AC7 bare-lane `rc=1` under `tools/run-all-tests.sh --jobs 8` (CDT-812 release run 49058937921): root cause to be named from a loaded reproduction or the AC7 diagnostic; `router-static-test.sh` T17 fails under `LC_ALL=C` because `extract_fence` matches the em-dash heading with a single-byte `.` wildcard (`could not extract both fences by heading`, PASS=39 FAIL=1; reproduced at scope time). New `### CDT-821` AC1–AC8: root cause fixed with no timeout raised and no retry (AC1); AC7 bare-lane captures stdout/stderr and names the failing suite, rc and assertion on rc != 0 (AC2); T17 locale-invariant and green in both `LC_ALL=C` and a UTF-8 locale (AC3); dual-locale test case (AC4); diff scope limited to `skills/orchestrate/*-test.sh`, `tests/lib/fence.sh`, spec and plan (AC5); 20+ loaded-run proof and runner exit 0 (AC6, [process]); CI all-tests lane green with no rerun (AC7, [process]); one patch via `/release` (AC8, [process]). |
| 2026-11-30 | CDT-708 T13 (spec amendments): Covers path keys re-keyed (`skills/status/SKILL.md`, `skills/council/SKILL.md`); the standup-entry rule names the skill (CDT-708). |
| 2026-11-17 | CDT-646: Tracker inversion. The local store is the ticket source of truth; Linear becomes an opt-in per-project mirror behind the `linear_sync` key (§ Linear sync is opt-in; one reader `skills/backlog/linear-gate.sh`; default `off` = zero Linear MCP calls, `on` = local write first, sync second). Offline ticket verbs `skills/backlog/ticket.sh` (create / claim / close) over the local store; `close.sh claim` + the open `IN_PROGRESS` status; item frontmatter `kind`. Reading Surfaces (`/kickoff`, `/orchestrate`, `/status`, `/epic`) bind the gate. Supersedes the CDT-54 Linear-first bullet. `### CDT-646` ACs. |
| 2026-10-31 | CDT-589-C5: Step 6c BC1 mis-fire enforce clear (SPEC-039 M42) — opt-in `ADVISOR_ENFORCE` (human config, default off/absent, junk → off + one stderr line) clears a `bc1-mis-fire` `mis-fire` ruling at confidence ≥ 80 on this `plan-approve` halt: one auto/advisor card, no `task_blocked`, Step 7 proceeds; every other outcome fails closed to the halt; scope is the 6c BC1 halt only. 6c MUST bullet. |
| 2026-10-31 | CDT-589-C3: Step 6c class-verify demotion (SPEC-039 trigger d) — at most one advisor probe per run on `ticket_class: auth-secrets` before any `/council` invoke; `not-auth-relevant` at confidence ≥ 80 prints the skip line (class-verify named) and skips the council; one demotion card (`gate: plan-approve`, proceed, advisor); fail-closed to the council otherwise, never BC8; advisor off byte-identical. 6c MUST + `06-design.md` § Step 6c class-verify. `### CDT-589-C3` ACs in SPEC-039. |
| 2026-10-30 | CDT-589-C2: Classifier scan scope is ticket text only — title, body, ACs; "plan text" removed from every input list and the plan's own `ticket_class:` section excluded on re-scan. Same scope sentence in plan-contract § Ticket class, kickoff Step 6, `06-design.md` Step 6 + 6c, and the § classifier MUST. Scan-scope fixtures + `AC15` blocks in `ticket-class-test.sh` (behavior) and `router-static-test.sh` (prose, T35; harness count 35→38). Classifier CLI unchanged. `### CDT-589-C2` ACs. |
| 2026-10-28 | CDT-595: Per-AC run receipts on `ticket-class-test.sh` / `router-static-test.sh`. Colon form `ok AC<n>: <slug>` (investigator alt-2). `--ac AC<n>` exact-id filter. C1 Verify lines repointed to `--ac AC<n>` (AC12: router-static). `### CDT-595` ACs. Classifier CLI unchanged. |
| 2026-10-26 | CDT-589-C1: Glossary carve-out in `ticket-class.sh` before the PHRASE-then-WORD scan. Hyphenated `## Terms` col-1 compounds (D2) mask equal `[A-Za-z0-9-]` tokens with `x`. Source D1 four-path; `TICKET_CLASS_GLOSSARY` override; sentinel `off`; fail-closed. Dual-home clause (no shared partial) with plan-contract, kickoff Step 6, 06-design Step 6c. D4 anti-gaming floor (one predicate). Cap 256. Scan-input sentence (title\|body\|ACs\|plan) unchanged — C2. `### CDT-589-C1` ACs. |
| 2026-10-23 | CDT-584: `### CDT-584` ACs for the lock-test SIGINT/SIGTERM load flake. INT/TERM cases must parent-signal a child holder (no in-process `kill -INT $$`). rc 130/143, marker `OK`, no lock dir; must pass when the suite inherited SIGINT ignored. |
| 2026-10-02 | CDT-371: the TaskCompleted council gate is implemented in SPEC-002. The cross-spec follow-up is closed. |
| 2026-10-01 | WP 5-06 (CDT-318): memory write-back MUST append (SPEC-004). `INSERT OR REPLACE` is not the write path. |

| 2026-09-28 | WP 1-06 (`wp-1-06-branch-deletion-safety`; CDT-278 `[06 F20]` `[06 F21]` `[06 F22]`, rv-w1-04, rv-p0-03). Wrap-Ticket remote prune MUST (was "fail-open one line; MUST NOT … use `--force`"): fetch each candidate into `refs/remotes/origin/<n>`, judge safety on that ref with `git-safety.sh is-merged`, delete with `--force-with-lease=refs/heads/<n>:<sha>` on the checked SHA (bare `--force` stays forbidden), classify "already gone" only by `remote ref does not exist` / `src refspec … does not match`, and print one `remote prune failed:` line per failure. Learnings come from the ticket worktree (`resolve-worktree.sh`), with a MROOT fallback and warning; fences set `TICKET_ID` literally; learnings text never sits in a double-quoted shell literal. The ACs live in SPEC-016 `### wp-1-06-branch-deletion-safety`. |
| 2026-09-26 | WP 1-04 Step 10b alignment. § Shared lock: fail fast (exit 1, lock path on stderr) only when a failed `mkdir` finds no lock directory and `<root>/.claude` is not writable; a lock released or reclaimed between the checks is retried within the same wait budget; the holder MUST check the stamp write, else remove the lock directory and exit 1; documented residual — a double reclaim plus a third acquirer can overlap two holders (worst case one lost index update; each write stays atomic, and the item file keeps its terminal status, and the next `/backlog reconcile` or re-close repairs the index; `close.sh verify` checks the item file only). § Verdict JSON: first non-blank `{` or `[` means JSON, else TSV; the top-level-type exit applies to JSON only (AC I). Line-preserving reconcile adds a missing final newline on rewrite. The atomic-write MUST and AC L cover only the `train-lib.sh` rewrites of `queue.json`, `plugin.json` and `marketplace.json` (matches SPEC-023 M1); the Python in-place writers (`renumber` CHANGELOG, `resolve-tdd-index`, `resolve-vh`, `resolve-changelog --out`) are a known follow-up. "rebuilt index" → "index". AC N and the § Backlog write integrity intro now say `skills/lib/portable.sh` defines exactly one function, `atomic_write`; its only other content is `set -u` and a subprocess entry point that calls `atomic_write` (matches the shipped file). |
| 2026-09-26 | WP 1-04 (`wp-1-04-backlog-integrity`; CDT-351, CDT-267 `[09 T-reconcile]`, CDT-282 `[09 F2b]`, local W1-07, W2-40): **Backlog root rule** — close/verify/reconcile default root is `$MROOT` (git-common-dir parent), `--root` overrides, `pwd` outside git; show-toplevel default withdrawn; ship close-out passes `$MROOT`, never a worktree toplevel. **Blank verdict is non-terminal** (TSV empty state, bare slug, JSON `""`/`null`); the "blank = terminal" short-circuit is withdrawn — producer grep found no in-tree `--linear-verdicts` producer that relied on it. New § Backlog write integrity: shared `mkdir` lock `<root>/.claude/backlog.lock/` with an epoch stamp (TTL 60 s, wait 30 s, both env-overridable; no PID check), `jq` verdict parse (`slug` > `id`, `state` > `status`, malformed → exit 1), line-preserving reconcile (fixes `[09 F1]`; WP 1-05 ticks it), one-header/one-row close without `getline` (fixes `[09 F2]`; WP 1-05 ticks it), frontmatter-aware title, `ENVIRON` not `-v`, `atomic_write` in `skills/lib/portable.sh` (in-directory temp, prior mode kept), empty-array guards. New `## Acceptance criteria` section holds this WP's ACs. |
| 2026-09-08 | CDT-244: Step 6c security council on `ticket_class: auth-secrets` after plan-approve / 6b, before Step 7. Dual-home classifier (kickoff Step 6 + `06-design.md`). `/council --plan` unbound + append `security` flavor. Block Step 8 on CONTRADICTED/FABRICATED/UNVERIFIED ≥80, self-verified, or no report. No `--security` flag. |
| 2026-09-08 | CDT-242: Orchestrate static Recommended-agent map (`Task-class: infra` → devops; measurement/ML work kind → ds; else ic4/ic5/qa). Cite `agents/tech-lead.md` Task-routing. Kickoff "ic4 for extending / ic5 for novel" MUST unchanged. Light path still exactly one ic4. |
| 2026-08-27 | CDT-223: counted-LOC exclusion (cite SPEC-033 M15) for interactive change-discipline and autopilot BC4/M10.1; keep specs/tests exemption additive. `/orchestrate --max-loc=<n\|unbound>` parse in `parse-flags.sh` (sixth JSON key; flag-only; last-wins; junk→64). Scaffold seeds `.gitattributes`. Contract home for effects/exclusion/card = SPEC-033 AC8. |
| 2026-08-27 | CDT-229: light Step 8 `@ic4` `effort: low` is the omit-path default; a non-empty Model map effort token wins (SPEC-037 M27). Original "at low effort" sentence kept. |
| 2026-08-21 | CDT-157: wrap Step 6.x prunes remote `feat/*` when allowlisted and ancestor-or-cherry-safe; leftover notice otherwise; fail-open; no `origin/feat/*` scan. `worktree-lib.sh` stays local-release only. |
| 2026-08-21 | CDT-207–210 (epic CDT-205): light-path MUSTs (scoper-planner; skip DAG + one IC4; single-pass TL / no council default / QA-fold / wrap-lite; `--council-tier` override) and auto-size at Step 2 scope-confirm (S→light / M→standard / L→full; explicit `--tier` wins; classify-fail → standard). Branch test is exactly `[ "$ORCH_TIER" = "light" ]`. MUST NOT edit SPEC-033. |
| 2026-08-21 | CDT-206: `/orchestrate --tier=light\|standard\|full` pipeline cost tier. Parse in `skills/autopilot/parse-flags.sh` (JSON key `tier`, five-key stdout, omit → null, no env, no resume persist, duplicate/`=`-only hard-fail 64). Independent of `--council-tier`. Identity: omit/`standard`/`full` = today's Step 0–12 and SPEC-033 gate actors; `light` records only in this child (spawn cuts later). Skill-only Surface (no `commands/orchestrate.md`). MUST NOT edit SPEC-033. |
| 2026-08-09 | CDT-192: close.sh path-building slugs are untrusted. The same `^[A-Za-z0-9_-]+$` charset (mirroring CDT-175 / `worktree-lib.sh` `validate_slug()`) MUST be enforced at every site that builds `.claude/backlog/<slug>.md` (find_slugs direct match, index-link resolve, verify, close, update_index). When the only resolved hit is traversal-shaped or otherwise invalid, close/verify fail closed non-zero with no filesystem ops outside the backlog dir — a canary outside backlog stays untouched. Free-text title QUERY remains allowed when it does not resolve to a path-escape slug. |
| 2026-08-07 | CDT-167: TaskCompleted flat/compound meta resolution is shadow-safe (any-true gate; bare stub MUST NOT shadow compound `requires_council: true`). Orchestrate MUST keep compound keys on update-status; invent policy owned by SPEC-017. |
| 2026-08-07 | CDT-175: index-row slugs are untrusted. Reconcile MUST validate `^[A-Za-z0-9_-]+$` (mirroring `worktree-lib.sh` `validate_slug()`) before a slug becomes a path, so a `backlog/../../..` row can never reach the existence check or `rm`. Invalid rows are skipped and reported — never pruned, and never dropped as dead refs (reconcile never looked for the file, so it has no evidence). The recurring skip notice is idempotency-safe under the open-orphan precedent. `--linear-verdicts` slugs (lookup-only) and orphan-scan slugs (directory-derived) need no guard. |
| 2026-08-07 | Linear lifecycle: In Progress → In Review (PR-stop / off-master) → Done only on master-land or `/wrap-ticket` post-merge. PR-open MUST NOT set Done. |
| 2026-08-07 | CDT-160: shared backlog terminal-status classification. One matcher (`skills/backlog/terminal-status.sh`) used by `close.sh` + `reconcile.sh`; token set COMPLETED/DONE/FIXED{/, -, space}CLOSED/CLOSED/CANCELLED|CANCELED; token-match (not unanchored substring); write surface `--status COMPLETED|FIXED/CLOSED` unchanged; DONE/CANCELLED parity for verify + Already-closed + prune. |
| 2026-08-03 | Backlog write-back consolidation. Added `skills/backlog/SKILL.md` § Programmatic write-back protocol as the SPEC-002 D1 contract home for non-interactive backlog writes (content pre-supply, dedup fixed to suffix, caller-declared Linear-first/`--local-only`), replacing two independent forks (`skills/refactor/SKILL.md` § 2.2a.5's bespoke inline mkdir/printf/awk, and `commands/retro.md` `--auto` mode's ambiguous direct invocation). Added brainstorm Step 4c (offer backlog/Linear write-back on accepted synthesis) and a MUST that Linear descriptions inline actual substance, never a bare local-only file path — origin: CDT-111, a Linear issue created pointing solely at a local `.claude/plans/**` file unreadable without that checkout. |
| 2026-08-02 | CDT-105: kickoff worktree isolation + resumable-state exit. `/kickoff` now `ensure`s a worktree (bare `<TICKET-ID>` slug) after context load, before the PM/TL spawn, and commits its spec/plan/CONTEXT.md inside `$WT_PATH` on `feat/<TICKET-ID>` — never on master. Fixes the origin defect (standalone `/kickoff` committing straight to master: CDT-104 a049044, CDT-99 0fdf420). Worktree left in place (no `release`) as a documented resumable handoff — the deliberate exception to SPEC-031's implementation-capable-scoped bounded-exit rule. Task graph stays `$MROOT`-anchored. Spec-visibility-until-merge is the intended trade, stated in the summary. SPEC-016 owns the caller-integration form; this spec owns the lifecycle/exit contract. |
| 2026-07-28 | Reconcile now PRUNES terminal items (deletes item file + drops index row) instead of moving them to `## Completed` — local write-through is a disposable cache, Linear/git history is the durable record. Added orphan-file scan (item files with no index row): terminal-status orphans pruned, open/unrecognized-status orphans reported and left untouched (never auto-indexed, never silently deleted). Fixes CDT-54's local backlog never actually shrinking despite Linear being SoT. |
| 2026-07-22 | CDT-46-C4: standup user entry moves to `/status` / `/status standup`; bare `/status` sequences standup→metrics→worktree views (read-only). Covers add `commands/status.md`; metrics flag parity under `/status metrics`. |
| 2026-07-22 | CDT-54 / CDT-46-C8: Linear-first add/list/close when MCP up + mandatory local write-through; MCP-down fail-open; process trackers never committed; ship closes local+Linear without staging backlog into product commits; retain `--linear-verdicts` bridge |
| 2026-07-22 | CDT-54 TL review: Overview Linear-first + write-through; reconcile root = local on-disk write-through (not "committed trackers"); SPEC-025 cross-ref aligned to M4/M5 |
| 2026-07-22 | CDT-53 reflect: spawn-template audit names `/spec reflect` (was `/reflect-specs`). Status stays ACTIVE. |
| 2026-07-22 | CDT-52 / CDT-46-C6: human-reviewed promote INFERRED→ACTIVE; evidence: Linear CDT-52 ship comment + /spec check exit-0. |
| 2026-07-21 | reconcile subcommand + Linear-SoT precedence + add dedup guard defined (CDT-46-C2). Added `/backlog reconcile` (idempotent index↔item-file repair; Linear-reachable = source of truth for terminal states, local item-file status authoritative on fallback; dead-ref removal; duplicate collapse; best-effort Linear per SPEC-025 M5) and a `/backlog add` dedup guard (no silent duplicate rows for an existing slug). Spec-only; implementation and tests follow. |
| 2026-07-14 | Cross-ref SPEC-028 (`/fix-ticket`); no behavioral change to orchestrate/kickoff/wrap-ticket. |
| 2026-07-14 | Tracking close-out DoD: plan `closes:`, ship-time backlog/Linear close via `close.sh`, wrap-ticket idempotent re-close; worktree `--root` for committed tracker files. |
| 2026-06-15 | Editorial de-duplication (AUDIT-P3.5b): replaced the stale 5-field task-store schema literal (no `depends_on`) with a pointer to SPEC-017's canonical 6-field schema; pointed standup READY-computation and wrap-ticket uncommitted-worktree MUSTs at their owners (SPEC-017 / SPEC-016). No behavioral change. |
| 2026-06-13 | Mirrored SPEC-003 MC-4: Kickoff/Orchestrate spawn templates MUST include `Output mode: terse`. Fixed the memory-file warn threshold — was "exceeds 150 lines", now "exceeds its SPEC-004 line limit (cortex 100/memory 50/lessons 80/context 60)", reconciling the conflict with SPEC-004:29 (AUDIT-P1-1). |
| 2026-04-28 | Changed task store key from raw integer to compound `<ISSUE-ID>-<task_id>` (e.g. `CDV-QF-FILTER-1.json`) — `TaskCreate` integers reset to 1 for each new Claude process, causing cross-run collisions via upsert. Hook updated to fall back to `*-<task_id>.json` glob (most-recently-modified) when flat-key file not found. |
| 2026-04-09 | Added per-task metadata storage contract: orchestrator MUST write/update `.claude/tasks/<task_id>.json` at TaskCreate and on every TaskUpdate (atomic write, never deleted), with `requires_council` field read by the SPEC-002 TaskCompleted hook. `$MROOT` resolved worktree-aware so task store is shared across worktrees. |
| 2026-04-09 | Added opt-in `requires_council: true` task metadata + council gate MUSTs in Orchestrate section, per SPEC-013. Gate is per-task opt-in; default min confidence 80 via `council.taskgate.min_confidence`. |
| 2026-04-09 | Added `CLAUDE_TASK_ID` export MUST in Orchestrate section — orchestrator propagates task id to spawned `/council` subprocesses via env var, per SPEC-013 Phase 6 verdict-to-task binding contract. |
| 2026-03-23 | Resolved LOC cap exemption for generated code. Clarified escalation: "pause and present to user." Split LOC caps into separate implementation and generated code requirements. |
| 2026-03-22 | Initial spec generated by /generate-specs |
## Cross-references

- SPEC-003: Agent Role System — orchestrate spawns agents by role
- SPEC-008: Spec Management — kickoff creates specs; orchestrate enforces spec-first
- SPEC-010: Code Review & Release — orchestrate triggers review before PR
- SPEC-007: Memory Distillation — wrap-ticket checks distillation threshold
- SPEC-004: Memory Storage — wrap-ticket writes learnings through storage layer
- SPEC-013: Adversarial Council Tribunal — `requires_council: true` task metadata gates TaskCompleted on a council verdict; `--council-tier` / `engine.sh --tier` vocabulary is independent of `/orchestrate --tier`
- SPEC-033: Autopilot Policy — `/orchestrate --tier` MUST NOT change gate ownership, checklists, or BC halt/escalate; this spec MUST NOT edit SPEC-033
- SPEC-002: Plugin Infrastructure — owns the TaskCompleted hook script. The council gate is implemented there. No open cross-spec follow-up.
- SPEC-028: `/fix-ticket` premise→implement→adversarial-refuters — ticket-workflow family member; does not absorb orchestrate lifecycle, task store, or PR automation
- SPEC-025: Epic Umbrella Decomposition — M4/M5: Linear preferred when MCP up; mandatory local write-through always; local `<EPIC-ID>-C<n>` IDs remain canonical orchestration keys; MCP-down fail-open with one-line notice. `/backlog reconcile` mirrors that posture; reconcile MUST keep the local write-through index consistent with the item files those epics write
- SPEC-016: Worktree Isolation — holds the WP 1-06 ACs for wrap-ticket, `prune-remote.sh` and `worktree-lib.sh` (`### wp-1-06-branch-deletion-safety`); owns the wrap-ticket worktree matcher and the `release` branch guard

## Acceptance criteria

Format and rules: SPEC-033 M14(g) and M14(h). Each ticket that ships through M14 has one
`### <ticket_id>` subsection below.

### wp-1-04-backlog-integrity

- **A.** `close.sh` (close and verify) and `reconcile.sh` resolve the backlog root as `--root` if set, else the parent of `git rev-parse --git-common-dir` (MROOT), else `pwd` outside git. A test in a real `git init` + `git worktree add` fixture runs close and verify from the linked worktree the way `skills/orchestrate/steps/11-ship.md` calls them: both exit 0, act on the MROOT store and create no `.claude/backlog*` in the worktree. The same test fails against the old show-toplevel default.
- **B.** No caller or doc passes a worktree toplevel as the backlog root: `skills/backlog/SKILL.md`, `skills/orchestrate/steps/11-ship.md`, `docs/commands/orchestrate.md`, this spec and the `close.sh`/`reconcile.sh` header comments state the MROOT rule. A static test fails when a `close.sh` or `reconcile.sh` call site passes `$WT_PATH` or a `show-toplevel` value as `--root`.
- **C.** `close.sh` in close mode and `reconcile.sh` in apply mode take one shared `mkdir` lock, `<root>/.claude/backlog.lock/` with an epoch `stamp` file, over the whole read-decide-write. `close.sh verify` and `reconcile.sh --dry-run` take no lock. Tests prove that success, error exit, INT and TERM each leave no lock directory.
- **D.** When a fresh lock is held, close and reconcile wait at most `BACKLOG_LOCK_WAIT_SECONDS` (default 30), then exit non-zero with the lock path on stderr and no file changes. A lock whose stamp is `BACKLOG_LOCK_TTL_SECONDS` (default 60) or more old, or whose stamp stays missing or unparseable, is reclaimed. No PID check decides staleness. Tests cover a held lock, a stale lock, and a close that waits on a held lock and completes after its release.
- **E.** After close and re-close, the index holds exactly one `## Completed` header and exactly one row per slug. Tests cover `## Completed` as the last line with and without a trailing newline, and a re-close when the old row directly follows `## Completed` (this case fails against the `getline` code).
- **F.** The title for a new index row and for title search is the first `^# ` line after the YAML frontmatter, at all three `close.sh` title sites. An item with frontmatter never gets the title `---`.
- **G.** `--note`, `--ticket` and `--sha` values that hold `\t`, `\n`, `\\`, `&` and `/` appear byte-for-byte in the item file and the index row. awk receives these values through `ENVIRON`, never `-v`.
- **H.** A blank verdict (a TSV line with an empty state, a bare slug line, or a JSON `""` state) is non-terminal: it prunes nothing, and a locally open item stays open with no file written. This spec and `skills/backlog/SKILL.md` state the rule and cite CDT-267.
- **I.** `reconcile.sh` parses a JSON verdicts file with `jq` only. A verdicts file whose first non-blank character is `{` or `[` is JSON; any other file is TSV. The result does not depend on key order, `slug` wins over `id`, and `state` wins over `status`. For JSON input, malformed JSON, a wrong shape, or a missing `jq` gives exit 1 with no file changes.
- **J.** `close.sh`, `reconcile.sh`, `skills/backlog/lock.sh` and `skills/lib/portable.sh` expand no possibly-empty array without a guard. A static test fails on any unguarded `[@]` expansion in these files.
- **K.** Reconcile is line-preserving: it drops only terminal, dead-reference and duplicate rows, and every other line (headings, prose, blank lines, kept rows) stays byte-identical and in place, except that a missing final newline is added when the index is rewritten. When it drops nothing, it does not rewrite the index. A second run reports no changes.
- **L.** Every file rewrite in `close.sh` and `reconcile.sh`, and every `skills/release-train/train-lib.sh` rewrite of `queue.json`, `plugin.json` and `marketplace.json`, creates its temp file in the destination directory, then renames it. No temp file remains after a success or after a failed producer, and no temp name matches `*.md`. The Python in-place writers in `train-lib.sh` are out of scope (known follow-up).
- **M.** A rewritten file keeps its prior mode. The mode read uses `stat -c %a`, else `stat -f %Lp`. Tests cover both branches; the BSD branch runs through a `stat` shim on `PATH`.
- **N.** All sites in AC L call the one `atomic_write` function in `skills/lib/portable.sh`, which defines exactly one function, `atomic_write`; its only other content is `set -u` and a subprocess entry point that calls `atomic_write`. A grep test fails on any `mktemp` + `mv` rewrite left in the three scripts.
- **O.** SPEC-023 M1 states that the queue temp file is created in the destination directory, then renamed.
- **P.** The "Completed count" wording in `skills/backlog/SKILL.md` matches reconcile pruning: it counts rows closed since the last reconcile, and the count is 0 after a clean reconcile.
- **Q.** [process] The new and changed test suites pass: `bash skills/backlog/test.sh`, `bash skills/backlog/reconcile-test.sh`, `bash skills/release-train/test.sh` and the new `bash skills/backlog/lock-test.sh` and `bash skills/lib/portable-test.sh`.
- **R.** [process] The test runner `bash tools/run-all-tests.sh` exits 0.
- **S.** [process] Every `/release` gate passes.

### CDT-589-C1

- **AC1.** Fixture glossary (one `Same-session` row in col 1) plus synthetic fixture ticket text `pin stays shared Same-session via preferences` piped to `bash skills/orchestrate/ticket-class.sh` prints `none` and exits 0. The same text with `TICKET_CLASS_GLOSSARY=off` prints `auth-secrets`. Fixture text is committed under `skills/orchestrate/fixtures/`; no Linear fetch. Verbatim XYZ-434/describer text is not in the repo.
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC1
- **AC2.** Carve is per-occurrence, not per-document. With the fixture glossary: `Same-session token theft` → `auth-secrets`; `the session in Same-session` → `auth-secrets`; `Same-session` → `none`.
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC2
- **AC3.** Token equality, not substring. `Same-session.` / `Same-session,` / line-bounded `Same-session` are carved. `same-sessions` is unchanged (`none`). `auth-same-session` → `auth-secrets`. `Same-SESSION` is carved (case-insensitive).
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC3
- **AC4.** Masking creates no new hit. `authSame-session` classifies `auth-secrets` before and after (hyphen-bounded `session`; empirical 2026-10-26 — PM "none" was false). `authSame-sessionx` classifies `none` before and after. Existing negative controls (`author`, `tokenizer`, `rename the public helper`) stay `none`. Length-preserving alnum fill (mask char `x`) is normative — a non-alnum filler would turn `authSame-sessionx` into an `auth` hit.
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC4
- **AC5.** Carve applies to the phrase regex and the word regex. Fixture row `Private-key-material`: `private-key-material rotation` → `none`; `rotate the private key` (space form) → `auth-secrets`. A hyphenated compound never carves the space variant.
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC5
- **AC6.** Carves nothing from non-hyphenated col-1 terms, col 2 (Definition), col 3 (Avoid), `## Decisions` bullets, or prose outside `## Terms`. `Same-session` only in Avoid or a Decisions bullet → `auth-secrets`.
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC6
- **AC7.** Fail-closed, output byte-identical to today (no carve-out, exit 0, no stderr crash) on: no glossary file; empty file; no `## Terms` heading; header+separator only; empty col 1 row; row not starting with `|`; `TICKET_CLASS_GLOSSARY` missing path or directory; file mode 000 (skip under uid 0, SPEC-030 R18); non-ASCII terms (skip that term). Scan-tool failure (`grep` rc>=2) → no carve-out, hit stands. Fail-closed always points toward `auth-secrets` when the PHRASE/WORD scan itself errors.
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC7
- **AC8.** True positives preserved with the fixture glossary: `session cookie theft`, `rotate the API key`, `private-key rotation`, `auth`, bare `token`, `Add authentication to the session`, plugin-repo compounds (`non-auth`, `re-session`) → `auth-secrets`.
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC8
- **AC9.** First-hit only: `$WTROOT/CONTEXT.md` → `$WTROOT/docs/domain/CONTEXT.md` → `$MROOT/CONTEXT.md` → `$MROOT/docs/domain/CONTEXT.md`. Plugin install dir is never a source. WTROOT beats MROOT; `docs/domain` only when the root file is absent.
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC9
- **AC10.** Env var `TICKET_CLASS_GLOSSARY` overrides the glossary path; sentinel `off` forces no-glossary; a nonexistent path is AC7 fail-closed. Documented in `plan-contract.md` § Ticket class.
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC10
- **AC11.** At least one carved occurrence → exactly one stderr line `ticket-class: carved <compound>=<n>[ <compound>=<n>…]`. Zero carves → no carve line. stdout and exit codes unchanged.
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC11
- **AC12.** SPEC-009 § classifier MUST, `plan-contract.md` § Ticket class, `steps/06-design.md` Step 6c, and kickoff Step 6 carry the Glossary carve-out clause in the same words (dual-home, no shared partial). Kickoff T14 token list is unchanged.
  Verify: bash skills/orchestrate/router-static-test.sh --ac AC12
- **AC13.** bash + POSIX only; no LLM, network, or new dep; stdin/`--text` forms; exit 0/64; argv unchanged. Stays in the `--portable` subset: no `declare -A`, `local -n`, `mapfile`, `readarray`, `flock`, `timeout`, `gtimeout`, `sha256sum`, `grep -P`, `touch -d`, `-printf`, `${v,,}`, `${v^^}`. Deterministic. 256 KB input + 100-row glossary finishes in under 2 s.
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC13
- **AC14.** All carve-out cases live in `ticket-class-test.sh` (fixtures under `skills/orchestrate/fixtures/`, hermetic, no live repo glossary). Existing 8 cases stay green. `router-static-test.sh` T25 stays green.
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC14
- **AC15.** [process] No tag and no `/release` on this child — the epic fold carries the minor. No new `commands/*.md`, no new agent, no shared-partial extraction. Work stays on `feat/CDT-589-C1` and is never FF-merged to master. `bash tools/spec-lint.sh` and `bash tools/run-all-tests.sh` exit 0.
### CDT-589-C2

- **AC1.** `plan-contract.md` § Ticket class scan input is the ticket title, body, and ACs; the old input list ("title, body, ACs, and plan text") is gone; the plan's own `ticket_class:` section is excluded when a plan file is re-scanned. Run-output exhibit: the `scan-scope prose:` counts line of the `router-static-test.sh --ac AC15` run plus receipt `T35 old-input-list-gone`.
  Verify: bash skills/orchestrate/router-static-test.sh --ac AC15
- **AC2.** Kickoff Step 6, `06-design.md` Step 6 and Step 6c, and the § classifier MUST above carry the same scope sentence in the same words (dual-home, no shared partial). `06-design.md` holds it twice. Run-output exhibit: receipt `T35 scan-scope-clause` with the per-home occurrence counts.
  Verify: bash skills/orchestrate/router-static-test.sh --ac AC15
- **AC3.** Self-match is gone: fixture `skills/orchestrate/fixtures/scan-scope/plan-selfmatch.md` holds `ticket_class: auth-secrets` and a note with auth/session words, while its re-scan input (the plan with the `## Ticket class` section dropped) carries neither; three passes over that input each print `none` and agree (receipt `selfmatch-scan-input-none`). The old full-plan input self-matches `auth-secrets` — kept as a red canary (receipt `selfmatch-full-text-hazard`).
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC15
- **AC4.** Narrowing loses no true positive: `skills/orchestrate/fixtures/scan-scope/plan-ws-token.md` (renewal token in an AC) and `plan-bot-token-mounts.md` (bot token plus a :ro mount) classify `auth-secrets` from ticket text alone on three identical passes (receipts `ws-token-scan-input-hit`, `bot-token-mounts-scan-input-hit`).
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC15
- **AC5.** Unsure still fails closed: the emission line stays in `plan-contract.md` (run-output exhibit `fail-closed emission:` naming `ticket_class: auth-secrets`), and the classifier-side fail-closed branch stays pinned by the AC7 `scan-tool-failure` receipt.
  Verify: bash skills/orchestrate/router-static-test.sh --ac AC15
- **AC6.** Regression evidence recorded on CDT-590: the five historical `auth-secrets` plans (XYZ-56, XYZ-434, CDT-566, CDT-567, CDT-568) re-classify `auth-secrets` from ticket text with byte-identical repeat passes, and the CDT-502-C4 spec-file case classifies `none` from ticket text while the whole SPEC-030 file self-matches `auth-secrets`. The committed scan-scope fixtures mirror that set; the `--ac AC15` run output names each fixture result.
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC15
- **AC7.** No behavior change when there is no glossary (independent of C1): the re-scan input classifies identically with the C1 fixture glossary, which carves nothing here, and with `TICKET_CLASS_GLOSSARY=off` (receipts `scan-scope-glossary-parity`, `scan-scope-off-parity`); `ticket-class.sh` is untouched by this child.
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC15
- **AC8.** [process] No tag and no `/release` on this child — the epic fold carries the minor. No new `commands/*.md`, no new agent, no shared-partial extraction. Work stays on `feat/CDT-590`; `bash tools/spec-lint.sh`, `bash skills/orchestrate/ticket-class-receipts-test.sh` and `bash tools/run-all-tests.sh` exit 0.
### CDT-595

- **AC1.** `ticket-class-test.sh` prints one stdout line `ok AC<n>: <slug>` per passing named check. The colon after the AC id is required. The investigator AC-label filter (skills/council/prompts/investigator.md, default `<AC_LABEL>` for AC id X, X substituted as `AC<n>`) alt-2 `(^|[^A-Za-z0-9_])AC<n>[0-9]*[:(]` matches the colon form and misses the bare-space form `ok AC<n> <slug>`. Every check carries the AC id it evidences. The pre-existing 8 base cases carry AC14. Count of `^ok ` lines equals the final-line `PASS=<n>`.
  Verify: bash skills/orchestrate/ticket-class-test.sh --ac AC1
- **AC2.** A red run is a direct run exhibit: the receipts suite's `--ac AC2` Verify run echoes the nested red invocation — the `AC_RECEIPT_FORCE_FAIL=base-auth` hook on `ticket-class-test.sh --ac AC14` — with a `CMD exit=1` line, and prints `nested rc=1`, `nested aggregate: PASS=7 FAIL=1`, and the planted stderr shape `FAIL: AC14: base-auth: planted` (receipts `fail-hook-exit-nonzero`, `fail-hook-stderr-shape`, `fail-hook-ok-suppressed`, `fail-hook-aggregate`, `labeled-failure`; outer final line `PASS=5 FAIL=0`). The nested red run is attributable to the planted AC id and exits non-zero; the green outer run's final line is `PASS=5 FAIL=0`.
  Verify: bash skills/orchestrate/ticket-class-receipts-test.sh --ac AC2
- **AC3.** The subset run and its arms are direct run exhibits. The receipts suite's Verify run echoes the AC7 subset invocation (`ticket-class-test.sh --ac AC7`) as a `CMD:` line with `CMD exit=0`, printing receipts `subset-ac7-exit-0`, `subset-ac7-only`, `subset-ac7-receipts`, `subset-ac7-aggregate`, `subset-ac7-count-equals-pass`. The red arm replays the `AC_RECEIPT_FORCE_FAIL=empty-file` hook on the same subset with `CMD exit=1` and receipts `subset-fail-exit-nonzero`, `subset-fail-aggregate`, `subset-fail-attributed`, exhibiting the planted stderr shape `FAIL: AC7: empty-file: planted`. The subset aggregate is asserted by template and green instance: lines `aggregate template: PASS=<n> FAIL=<m>` and `aggregate instance: PASS=2 FAIL=0`. Invalid selections are receipt-covered — `usage-bare-ac`, `usage-ac-letters`, `usage-ac-foo`, `usage-ac-zero`, `usage-zero-match`, `usage-unknown-flag`, `usage-leftover` — and the router side carries `router-usage-zero-match`, `router-usage-bare-ac`, plus the AC12 subset arm echoed as a `CMD:` line with `CMD exit=0` and receipts `router-subset-ac12-exit-0`, `router-subset-ac12-receipts`. Every subset run of the receipts suite is witnessed by its echoed `CMD:` line and `CMD exit=` code; the invalid-selection usage checks are receipt-covered.
  Verify: bash skills/orchestrate/ticket-class-receipts-test.sh --ac AC3
- **AC4.** Named receipts cover the C1 strike list. AC7: `scan-tool-failure`, `mode-000`, `no-file`, `empty-file`, `no-terms`, `header-only`, `empty-col1`, `non-pipe-row`, `missing-path`, `directory-path`, `non-ascii-term`. AC9: the four precedence branches `wtroot-beats-mroot`, `mroot-beats-mdoc`, `docs-domain-fallback`, `plugin-never`. AC11: `carve-line-present`, `zero-carve-silence`, `stdout-exit-unchanged`. AC13: `portability-grep`, `determinism`, `perf-2s`. AC14: existing-8 plus the router-static cross-ref. `ticket-class-test.sh --ac <id>` exits 0 for every technical AC of `### CDT-589-C1` (AC1–AC11, AC13, AC14). `router-static-test.sh --ac AC12` exits 0. The per-id filter loop echoes each run's `CMD:` line and its `CMD exit=` code beside the `filter-ac<n>` receipt, making every per-id run a direct exhibit.
  Verify: bash skills/orchestrate/ticket-class-receipts-test.sh --ac AC4
- **AC5.** The AC13 perf case times the 256 KB / 100-row run and embeds elapsed integer seconds in the receipt `ok AC13: perf-2s <n>s` (the `SECONDS` builtin; the timing path uses no bash-4 construct, so the suite stays in the `--portable` lane). `bad` if elapsed >= 2. The perf case runs only under `--ac AC13`. Both scopes are run exhibits: the receipts suite's `--ac AC5` run shows the bare full run printing zero `perf-2s` lines (receipt `perf-absent-in-full-run`) and the `--ac AC13` run printing the timed receipt (receipt `perf-present-under-ac13`). The timed run echoes its fixture counts — a line `perf-fixture: glossary term rows=100 ticket bytes=<n>` naming the 100-row glossary and the >= 256 KB ticket inputs (receipt `perf-fixture-counts-echoed`).
  Verify: bash skills/orchestrate/ticket-class-receipts-test.sh --ac AC5
- **AC6.** A legitimate skip (mode-000 under uid 0, SPEC-030 R18) prints `skip AC7: mode-000 uid0` and increments neither PASS nor FAIL. The suite MUST NOT print a `SKIP:` line (judge.md treats `SKIP:` as evidence against). On non-root the skip line is absent and the mode-000 check runs. The uid-0 arm is exhibited on this box under `fakeroot` (receipt `uid0-skip-arm-exhibited`, whose absence receipt is `uid0-skip-arm-no-fakeroot`).
  Verify: bash skills/orchestrate/ticket-class-receipts-test.sh --ac AC6
- **AC7.** Consumer compat, labeled against the C1 HEAD `faa0249`: the last stdout line of a full `ticket-class-test.sh` run is `PASS=<n> FAIL=<m>` (receipts `consumer-full-run-green`, `consumer-aggregate-last-line`). Exit codes 0 (green) and 64 (usage, receipt `usage-ac99-preserved`) are unchanged. The suite's portable lane passes its bare runner-form runs (receipt `portable-lane-exit-0`: `ticket-class-test.sh` and `router-static-test.sh` green as run by `tools/run-all-tests.sh`; the repo-wide lane green is carried by the CI surface, not this gate). `ticket-class.sh` is byte-identical to the C1 HEAD (receipts `c1head-label-exhibit` fixing `faa0249` as C1 HEAD, `classifier-untouched-c1head`). Suite-only change: every `faa0249..eafe265` path is a suite, spec, or shared test lib (receipt `suite-only-vs-c1head`; the span ends at the CDT-595 fold commit `eafe265`, not HEAD — later epic children own their own diff scopes).
  Verify: bash skills/orchestrate/ticket-class-receipts-test.sh --ac AC7
- **AC8.** Captured full-suite stdout, filtered by the investigator BSD-safe AC-label regex (extracted from `skills/council/prompts/investigator.md`, X substituted as `AC<n>`), returns >=1 receipt per technical AC of `### CDT-589-C1` (AC1–AC11, AC13, AC14). Receipt slugs hold no character that breaks the regex boundary class `[^A-Za-z0-9_]`. A committed spike check proves colon-form match and space-form miss before any label format is locked. The commit order is a run exhibit: receipt `spike-precedes-spec` asserts the spike commit is an ancestor of the spec commit that locks the label format, and echoes both commit hashes and subjects plus the spike's parent.
  Verify: bash skills/orchestrate/ticket-class-receipts-test.sh --ac AC8
- **AC9.** Each technical AC of `### CDT-589-C1` (AC1–AC11, AC13, AC14) holds its `Verify:` continuation (receipts `verify-ac1` through `verify-ac14`), each line grammar-legal under the gate rule (receipt `m14g-verify-charset`; exhibit line `m14g exhibit: 14 Verify lines checked, illegal=0`). Criterion text is untouched: the C1 section, with its `  Verify:` continuations removed, is byte-equal to `faa0249` (receipts `c1-criterion-text-untouched`, `c1-raw-section-diff-clean`; exhibit `raw-diff exhibit: rc=0, head_lines=17 base_lines=17`). The `tools/spec-lint.sh` findings-set is unchanged vs the stack base — the sorted finding lines are byte-equal to an archive run (receipt `speclint-findings-set-equal`; exhibit `findings-set head_cksum=` / `base_cksum=` with `equal=yes`; the two pre-existing findings stay open as follow-up debt), and the compare predicate is echoed verbatim from the suite source beside the two sorted lists (exhibit `findings-set compare rule (this suite, verbatim):`). The pair is rerun under matched conditions: head and `faa0249` are each linted in their own extracted working directory, and the log echoes both commands, working directories, exit codes, and checksums (receipt `speclint-archive-pair-equal`; exhibits `mirror head CMD:`, `mirror base CMD:`, `mirror head_cksum=` / `base_cksum=` with `equal=yes`).
  Verify: bash skills/orchestrate/ticket-class-receipts-test.sh --ac AC9
- **AC10.** [process] No new deps. No new Surface. Work stays on `feat/CDT-595` stacked on `feat/CDT-589-C1` and is never FF-merged to master. No edits to `ship-gate-council.md`, `investigator.md`, `judge.md`, or the verdict mapper.
- **AC11.** [process] Gate re-run is Definition of Done after ship: re-run the C1 ship-gate at tier full; every technical AC of `### CDT-589-C1` scores >= 80; no BC7. This is not a pre-ship mechanical gate.

### CDT-584

- **AC1.** The SIGINT case in `skills/backlog/lock-test.sh` starts a child holder, waits until the marker is `OK`, then sends INT from the parent and `wait`s. `wait` rc is 130 (`lock.sh` INT trap `exit 130`). Marker is exactly `OK` (no `UNREACHABLE`). Lock dir is gone. The child does not run further statements after the parent sends INT. The case passes when this suite inherited SIGINT ignored (background job, no job control — the `--jobs 8` pool wrapper).
  Verify: bash skills/backlog/lock-test.sh
- **AC2.** The SIGTERM case uses the same parent-signals-child shape. `wait` rc is 143 (`lock.sh` TERM trap `exit 143`). Marker is exactly `OK`. Lock dir is gone.
  Verify: bash skills/backlog/lock-test.sh
- **AC3.** `lock-test.sh` contains no in-process `kill -INT $$` or `kill -TERM $$`. `lock.sh` INT/TERM trap bodies stay `backlog_lock_release; exit 130` and `exit 143`. The no-dir-left asserts stay. Deleting the rc or marker assert is not a fix.
  Verify: bash skills/backlog/lock-test.sh
- **AC4.** [process] `bash tools/run-all-tests.sh --jobs 8` exits 0. `skills/backlog/lock-test.sh` is not a FAIL.

### CDT-586

- **AC1.** Section 7 signal delivery must not depend on GNU coreutils. This
  subsection supersedes the `env --default-signal` mechanism in CDT-584
  AC1/AC2 with a probed mechanism; the rc/marker/no-dir contract of CDT-584
  AC1/AC2 is unchanged.
  `skills/backlog/lock-test.sh` probes `env --default-signal` support
  exactly once, before section 7, by running a harmless command under
  `env --default-signal=INT --default-signal=TERM` and reading its exit status.
  The probe result selects the section-7 mechanism; the `signal_case` call
  sites MUST NOT re-probe. A test hook (e.g.
  `BACKLOG_LOCK_TEST_FORCE_ENV_UNSUPPORTED=1`) forces the unsupported branch
  on any host, so the fallback path is exercisable deterministically.
  Verify: bash skills/backlog/lock-test.sh
- **AC2.** When the probe says supported, section 7 keeps the CDT-584 child
  shape (`env --default-signal=INT --default-signal=TERM bash -c …`) and
  asserts the identical contract: `wait` rc is 130 for INT and 143 for TERM,
  the marker is exactly `OK`, and no lock dir is left. Deleting or weakening
  any of those asserts is not a fix.
  Verify: bash skills/backlog/lock-test.sh
- **AC3.** When the probe says unsupported, section 7 starts the holder
  through a portable construct that resets the child's INT/TERM dispositions
  to default (job-control subshell or another bash-only mechanism; no
  GNU-only flags) and asserts the identical contract from AC2.
  Verify: bash skills/backlog/lock-test.sh
- **AC4.** No silent pass: only when the probe says unsupported AND the
  portable fallback cannot produce a child whose marker appears (the signal
  is undeliverable) does section 7 print one explicit SKIP line naming the
  platform (from `uname -s`), count no FAIL, still assert no lock dir was
  left (the safety assertion), and let the suite continue to section 8 with
  exit 0. A child that starts but never writes the marker while the signal
  path is expected to work (probe supported, or the fallback claimed a
  deliverable holder) stays a FAIL, never a skip.
  Verify: bash skills/backlog/lock-test.sh
- **AC5.** [process] On this Linux host `bash tools/run-all-tests.sh --jobs 8`
  exits 0 with `lock-test.sh` green, and
  `BACKLOG_LOCK_TEST_FORCE_ENV_UNSUPPORTED=1 bash skills/backlog/lock-test.sh`
  exits 0 — section 7 passes under the portable fallback or takes the AC4
  SKIP path, and section 8 onward is unaffected.

### CDT-646

- **AC1.** `skills/backlog/ticket.sh` creates, claims, and closes a **ticket**, an **epic**, and a
  **child** over the local store only: no network client, no Linear MCP call, no committed file. Each
  verb prints the store path and exits 0 (ok) / 1 (verb failure) / 64 (usage). The epic and child
  records carry `kind: epic` / `kind: child` frontmatter, and the child carries `epic_parent`,
  `child_id`, `depends_on`, `estimate`, `agent`. A plain ticket keeps the frontmatter-free item shape,
  byte-identical to the pre-CDT-646 `add.sh` output.
  Verify: bash skills/backlog/ticket-test.sh
- **AC2.** `close.sh claim <slug-or-title> [--owner NAME]` writes `**Status**: IN_PROGRESS`, the
  `*Claimed:*` footer, and an `[IN_PROGRESS]` index tag with the row left under `## Pending`; it is
  idempotent for the same owner, stamps a new owner on re-claim, and exits 1 for a closed item.
  `IN_PROGRESS` is open: `terminal-status.sh is-closed` returns 1 for it, so sweep, reconcile, and the
  open-set readers keep the item, and `is-claimed` matches `IN_PROGRESS (owner)` and not `IN_PROGRESSX`.
  Verify: bash skills/backlog/ticket-test.sh
- **AC3.** `skills/backlog/linear-gate.sh` is the one reader of `linear_sync`: default `off` with no
  config; `set` writes `.claude/dev-team/config.json` through `atomic_write` (path printed, sibling
  keys kept, invalid JSON refused with exit 1); a linked worktree with no `--root` reads the shared
  `$MROOT` config; `$LINEAR_SYNC` overrides the file; `junk`, `""`, an absent key, and invalid JSON all
  read `off`; usage exits 64.
  Verify: bash skills/backlog/linear-gate-test.sh
- **AC4.** Linear ordering is provable: with the gate `off` the `$LINEAR_SYNC_CMD` bridge never runs
  for any verb and each verb prints the one `linear-skip:` line; with the gate `on` the bridge runs
  once per verb, after the local write it follows (the stub asserts the item file exists at call time),
  and its exit code passes through.
  Verify: bash skills/backlog/ticket-test.sh
- **AC5.** Each reading Surface — `/kickoff`, `/orchestrate`, `/status`, `/epic` — carries the gate
  binding and the offline rule in its own text, and completes a real operation offline in a fixture
  project with no config file: kickoff intake writes and claims a ticket; orchestrate ship close-out
  closes and `verify` passes; the `/status` open-set read returns the local open items (claimed item
  included, closed item excluded) from `sweep.sh merge-open` with no `--linear-json`; `/epic` init +
  add-child + `show` write and read `state.json` with `linear_project_id` and child `linear_id` null.
  `/status` and its standup backend carry zero Linear MCP call sites.
  Verify: bash skills/backlog/surfaces-gate-test.sh
- **AC6.** The posture is written down in one place per reader: this spec (§ Linear sync is opt-in +
  the Backlog MUST bullets), `skills/backlog/SKILL.md`, `docs/commands/backlog.md`, `AGENTS.md`
  (§ What NOT To Do — process trackers), and `docs/internal/control-plane/record-ownership.md` row 4
  (writer, owner, conflict rule for the plane-owned ticket records). The "never stage trackers into
  delivery commits" rule stays in force in all five and names the config file beside the store.
  Verify: bash skills/backlog/surfaces-gate-test.sh
- **AC7.** [process] The pre-existing backlog suites stay green (`test.sh`, `reconcile-test.sh`,
  `sweep-test.sh`, `lock-test.sh`, `fold-sweep-test.sh`, `add-lock-test.sh`),
  `bash tools/run-all-tests.sh --jobs 8` exits 0, and `bash skills/release/test-bump-class.sh` is green.
  No plugin version pair, manifest, `agents/`, or `control-plane/` file changes on this child; the epic
  fold carries the version.

### CDT-821

- **AC1.** Root cause named and fixed: the AC7 bare-lane `rc=1` under `tools/run-all-tests.sh --jobs 8` is reproduced or diagnosed — a loaded local reproduction recording the failing suite, assertion and stderr, or, when 20+ loaded runs never fail, the AC2 diagnostic — and its root cause is recorded in the ticket comment; the fix lives in `skills/orchestrate/*-test.sh` or the shared fence extraction (`tests/lib/fence.sh`) and removes the load/locale-dependent failure with no timeout raised, no retry, and no assertion weakened. `bash skills/orchestrate/ticket-class-test.sh`, `bash skills/orchestrate/router-static-test.sh`, and `bash skills/orchestrate/ticket-class-receipts-test.sh --ac AC7` exit 0 (`ok AC7: portable-lane-exit-0`) standalone and under `--jobs 8` load.
  Verify: bash skills/orchestrate/ticket-class-receipts-test.sh --ac AC7
- **AC2.** AC7 bare-lane diagnostics (in place whether or not the flake reproduces locally): in `skills/orchestrate/ticket-class-receipts-test.sh` AC7, each nested lane run captures stdout and stderr to a temporary log instead of `>/dev/null 2>&1`; on a non-zero rc the `bad portable-lane-exit-0` detail names the failing suite, its exit code, and the captured failing assertion / stderr lines; an rc-0 run prints only the existing `lane bare runs: ...` line. A planted non-zero lane run proves the failure detail.
  Verify: bash skills/orchestrate/ticket-class-receipts-test.sh --ac AC7
- **AC3.** `router-static-test.sh` T17 extracts the `Cycle pre-gate — write fence` and `Cycle pre-gate — check fence` bodies locale-independently: the em dash `—` heading is matched literally or through the shared `tests/lib/fence.sh` extractor, never a single-byte `.` wildcard over the multi-byte character. `LC_ALL=C bash skills/orchestrate/router-static-test.sh` and the same suite under a UTF-8 locale (`en_US.UTF-8` or `C.UTF-8`) both exit 0 with `PASS=<n> FAIL=0` and no `could not extract both fences by heading`; T17's assertions stand unchanged.
  Verify: bash skills/orchestrate/router-static-test.sh
- **AC4.** Dual-locale test: `router-static-test.sh` adds a test case that runs the T17 fence extraction (or T17 itself, without recursion) under both `LC_ALL=C` and a UTF-8 locale (`en_US.UTF-8` or `C.UTF-8`; named-reason skip only when no UTF-8 locale exists on the host), fails if either locale fails the extraction/T17, and is part of the suite's exit status.
  Verify: bash skills/orchestrate/router-static-test.sh
- **AC5.** Scope guard: the diff touches only `skills/orchestrate/*-test.sh`, `tests/lib/fence.sh` (only if the shared extractor needs the locale fix), this spec, and the plan. No product behaviour change (`skills/orchestrate/*.sh` outside tests, `agents/`, `skills/*/SKILL.md` untouched); no timeout value raised; no retry, sleep-padding, or quarantine; no assertion deleted or weakened; no new dependency; portable-lane bash 3.2 / BSD-safe constructs only.
- **AC6.** [process] Load proof: on this Linux host 20+ loaded runs of the receipts AC7 bare-lane path pass — the lane suites and the receipts suite run under `bash tools/run-all-tests.sh --jobs 8` or an equivalent concurrent CPU-load harness — and `bash tools/run-all-tests.sh --jobs 8` exits 0 with no FAIL and no quarantine entry for the receipts suite; commands and outputs are recorded in Validation.
- **AC7.** [process] CI stays green: the `all-tests` linux lane (`bash tools/run-all-tests.sh --jobs 8`) passes on the pushed `feat/CDT-821` with no rerun, with `ticket-class-receipts-test.sh` green at `AC7 portable-lane-exit-0`.
- **AC8.** [process] Shipped as one patch via `/release`, subject ending `(CDT-821)`; `CHANGELOG.md`, `.claude-plugin/plugin.json`, and `package.json` carry the same version; no run journal, `.db`, render, or shell/SQL-named file committed; no new Linear projects or tickets; decision-card provenance (driver-relayed correction: actor `claude-opus-driver`, `decided_by: operator`; autopilot-passed gate: `decided_by: auto`; never `decided_by: user`).
