# Domain Glossary

Project ubiquitous language. Prefer these terms in code, specs, tickets, and
agent output. Do not reintroduce avoided aliases.

## Terms

| Term | Definition | Avoid (aliases) |
|------|------------|-----------------|
| Surface | Any user-invocable command or skill; the unit of the v1 stability contract | command (when skills are included), feature |
| Deprecation stub | A one-cycle command file whose only behavior is printing its replacement, shipped because marketplace auto-latest makes silent removal user-visible breakage | alias, shim |
| STM packet | Short-term `/handoff` artifact: jury-style evidence for days–months session continuity (compact seed after fork/compact `@file`) | summary, status brief, executive handoff |
| Through-line | Ordered believed→tried→killed→decided→open (plus verified facts) without tool dumps | chronological tool narrative |
| Compact seed | File intended as primary context after fork/compact `@file` | inject brief, cold-only dump |
| Spine-mine | Extract through-line events from session JSONL on disk (warm or cold shared engine) | memory rewrite, freeform warm summary |
| State now | Deterministic packet header from tail of event log: optional provenance-constrained `### Where we are`; Product surfaces, Open ship gaps, latest decisions, unkilled hypotheses, opens | freeform Convergence essay |
| Product surfaces | Named primary UX plus unfinished / do-not-treat-as-product; required STM State now field | UI notes, implied surface |
| Open ship gaps | Unshipped product work called out in STM State now (not every open question) | leftover TODOs (as a substitute for the section) |
| Escalation gate | Enforced checkpoint before any implementation-capable skill edits a file, deciding ticket/worktree/PR weight | escalation ladder (as synonym once gate lands) |
| Workstream split | A chosen approach decomposing into 2+ independently shippable ideas, routing to /epic child tickets instead of a single /kickoff ticket | bundled ticket, mega-PR |
| Autopilot mode | Opt-in `--autopilot[=<bump>]` on /orchestrate, /kickoff, /epic: gates self-answered per checklist, decision recorded as a decision-card; halts to human on any blocking condition (SPEC-033) | automagic, unattended mode |
| decision-card | Append-only JSONL record of one gate answer, halt, or reroute; schema frozen in SPEC-033 AC6 | audit entry, log line |
| blocking-condition | One of 8 ordered checks (BC1-BC8) evaluated before a gate answer; 7 halt, BC5 (complexity-overflow) reroutes instead (SPEC-033 AC2) | blocker, guard rail |
| run-budget | Per-run caps — 25 stints / 45 min wall-clock by default — that trip BC6 when exceeded (SPEC-033 AC3) | rate limit, timeout |
| complexity-overflow | LOC/workstream/task-graph/spec/subsystem/wall-clock criteria that non-blockingly reroute a run to /epic decompose (BC5, SPEC-033 AC4) | scope creep, ticket bloat |
| Instruction stack | Ordered CLAUDE.md / AGENTS.md / directives layers hosts inject (user-global → parents → project) | prompt files, rules soup |
| Context audit | Read-only inventory of the instruction stack plus skill-size WARN; writes are a separate approve-then-apply step | doctor alone |
| Approve-then-apply | Explicit user approval before any instruction-stack write; never silent rewrite | auto-fix, silent rewrite |
| Mechanical evidence | Two cited passages plus counts and a date/mtime-vs-tag or spec quote | I-know-best, feels stale |
| Transcript mirror | Live per-session compressed record (`main.md` + channel sidecars) | live log, shadow transcript |
| Meaning channel | User + assistant text; retained spine of the transcript mirror | clean text |
| Channel sidecar | Per-kind cold-storage file referenced from `main.md` via `@ref` | attachment |
| Meaning tail | Bounded sibling file `<store-root>/<sid>.meaning-tail.md`: stripped Meaning-channel turn-blocks, UTF-8 `wc -c` ≤ 32768, produced by `/compact-transcript` for the operator to `@` | Compact seed, STM packet, compact transcript (as a glossary alias for `main.md`) |
| Verbatim original | Cold copy of a Meaning-channel turn body replaced by an on-demand LLM overlay; file `<sid>/verbatim/<turn-id>.txt`; `@ref` from `main.md`. Not a Channel sidecar. | Channel sidecar, Meaning tail, Compact seed, STM packet |
| Model map | Layered per-agent agent→model-string mapping plus optional effort token; precedence local > repo > global > tier | model config, model overrides |
| Tier default | Shipped frontmatter alias (`opus`/`sonnet`/`haiku`) encoding role capability intent; final fallback of the Model map | hardcoded model |
| Inherited effort | Empty `resolve-model.sh --effort` stdout; spawn omits the `effort` param (except light Step 8 `@ic4` omit-path `low`) | default effort, hardcoded effort |
| Non-behavioral roster agent | One of the 6 SPEC-003 internal agents (`finder`, `debugger`, `project-init`, `distiller`, `council-judge`, `council-scribe`): no per-agent memory, cortex, or directives surface; invoked by a specific command, never routed to directly | internal agent, helper agent |
| Blind investigator | Read-only, evidence-only spawned investigator that does not see other investigators' output (SPEC-013); `finder` and `debugger` are the named-roster forms | refuter, skeptic |
| Intercom | A member's personal bot connector to their agent sessions (bot + spool relay + topics) | telegram connector, bot bridge |
| Walkie-talkie | Free-form async relay through the intercom's General topic | free chat, catch-all topic |
| Escalation | No-answer timer pushing a pending session question to the intercom | nudge, reminder |
| Away mode | Intercom-primary mode toggled by `/away` or `/afk`; main UI still mirrors | afk mode, do-not-disturb |
| Advisor | Internal agent on a top-tier model (new `advisor` role in the model map), spawned only by the orchestrator through one seam (`skills/advisor/ask.sh`), resolving critical questions advisory-but-logged; never ships or lands code; orchestrator may disagree but must record why. Opt-in via `--with-advisor[=<model>]` (byte-identical without). Third SPEC-003 roster category (internal + tiered memory, no directives, no cortex) | consultant, expert, second-opinion agent |
| Spawn concurrency cap | Per-run maximum of concurrent subagent spawns in a fleet fan-out; overflow runs in later batch-synchronous waves; unbounded when unset | rate limit, throttle, backpressure |
| Backlog sweep | Active disposition pass over all open backlog items: evidence-based purge, heuristic triage, size-ascending serial walk via /orchestrate | orchestrate-backlog, backlog drain, grooming |
| Disposition | The per-ticket outcome of sweep triage: CLOSE / ASK / ORCHESTRATE / EPIC / DEFER / MERGE | verdict, action |
| Triage size | The sweep's cheap S/M/L heuristic that orders the walk and seeds orchestrate args; authoritative sizing stays in orchestrate Step 2 | complexity score, estimate |
| Purge pre-pass | Phase 0 of a backlog sweep: bulk staleness disposition of every open item before any code-bearing work runs | cleanup, GC |
| Class verify | Advisor stage-2 ruling on a deterministic auth-secrets classifier hit; demotes false positives so the plan-scope council is not paid | LLM re-check, second scan |
| Forward claim | Plan-scope claim describing scheduled, not-yet-written code; unfalsifiable against pre-implementation bytes | prospective claim, future claim |
| Glossary carve-out | Lexical exemption: a keyword inside a hyphenated compound listed in CONTEXT.md Terms does not count as a classifier hit | keyword allowlist, exemption list |
| Control plane | The container service that owns run state, the queue, and host sessions for one project (control plane Option C+, CDT-626) | dashboard, super orchestrator |
| Chief | The single conversational point of contact that routes input and reports | supervisor, god bot, god session |
| Run | One durable execution of a workflow for a ticket, with a position in the lifecycle graph | job, session |
| Host adapter | The per-host driver that starts, resumes, steers, and observes a host session | connector |
| Node | A machine that offers host and model capacity to the control plane; lifecycle graph vertices are lifecycle phases, never nodes | worker |
| Slot | One unit of parallel-turn capacity on a node; one slot is one runner — one process or one container; the queue counts runners. A run waits in the queue for a free slot, and the queue shows the wait as waiting. Distinct from Spawn concurrency cap, which is per run | node capacity, throttling, rate limit |
| Steer | A message delivered to a running session at its next step boundary | interrupt, nudge |
| Lifecycle graph | The declarative graph of lifecycle phases and guarded transitions that a run moves through | workflow diagram, pipeline |
| Node agent | The headless process on a node that starts, stops, reports on, and steers runners for the control plane | daemon, worker |
| Runner | The process or container that hosts one agent session for a run; a native runner or a container runner | executor, sandbox |
| Node capability | A named property that a node advertises, for example `xcode`; a run can require it. Distinct from the host capability matrix, which describes agent CLIs | label, tag |
| Takeover | chiefd's startup re-adoption of an in-flight run: select a run with an expired lease or a stalled state, kill a recorded orphan, and re-spawn through the one takeover path (host adapter Start) on the repeating watch cadence (SPEC-044). Identifier rule: code and journal rows use `takeover`; `adopt` stays the closed repair verb of reconcile | re-adopt, adoption (as a verb) |
| Rail | The Chief UI's persistent left navigation with exactly four items in order — Needs you (open-halt count), Runs (active-run count), Chat, then the Summary section with Today; the current item carries `aria-current="page"` (CDT-867, JOURNEY.md §1) | sidebar, nav bar, seven-item nav (retired) |
| Needs you | Chief's home page at `/needs`: open halts answered in place, one selected at a time; `/` opens it (CDT-867, JOURNEY.md §1) | triage (as page name), inbox, home dashboard |
| Run a ticket | The Chief UI header action (button and `⌘K` / `Ctrl+K`) that opens the dialog for routing a ticket; CDT-867 ships the placeholder hook, CDT-869 fills the dialog (CDT-867, JOURNEY.md §5) | console, route page, command bar |
| Page header | The per-page Chief UI header printing the page title, the `‹ Needs you` breadcrumb on every page except Needs you, and the Run a ticket button (CDT-867) | top bar, toolbar |
| Breadcrumb | The `‹ Needs you` back-link inside the page header; links to `/needs` (CDT-867) | back button, crumb |

## Decisions

- 2026-08-23: Transcript-mirror storage root is global `~/.claude/transcript/<sid>/`, not `$MROOT` — identity is the session, not the repo.
- 2026-08-23: Compact seed MUST NOT extend to `main.md` — that term stays with STM packet / `/handoff`.
- 2026-08-23: Transcript-mirror enablement is hook registration itself (default off; never in default `/setup orchestration`).
- 2026-08-26: Meaning tail is the `/compact-transcript` sibling file. Compact seed stays STM packet / `/handoff`. Do not map Compact seed onto `main.md` or the meaning-tail file.
- 2026-08-26: Verbatim originals live in `<sid>/verbatim/` (optional extra dir). Overlay is on-demand `summarize-transcript` only. Channel sidecar taxonomy stays three kinds.
- 2026-08-26: Model map is layered per-agent routing only. Tiers remain the SoT for role capability intent. Shipped `agents/*.md` defaults stay unchanged.
- 2026-08-26: CDT-227 Model map layers: local `$MROOT/.claude/dev-team/models.local.json` then repo `$MROOT/.claude/dev-team/models.json` then global `~/.claude/dev-team/models.json`. First hit wins. `DEVTEAM_MODEL_*` is ignored.
- 2026-08-26: CDT-228 Model map writers write **only** the local layer (`write-model.sh` / `/setup models` / `/adjust-agent --model`). Repo and global stay hand-edited. `/doctor` `models.map` is WARN-never-FAIL.
- 2026-08-27: CDT-229 Model map sibling `effort` map. Empty resolve stdout is **inherited effort** (omit param), not Tier default.
- 2026-10-21: CDT-573 Spawn concurrency cap is per-run concurrency with batch-synchronous queueing (spawn ≤X, await all, next batch); overflow is queued, never dropped; one number covers all waves.
- 2026-10-21: CDT-573 persisted store is the Model map (top-level `concurrency` key, local > repo > global); precedence flag > env > map; unset = unbounded (opt-in, patch class).
- 2026-10-21: CDT-573 Task-path enforcement is a prompt contract; Workflow-path enforcement is mechanical chunking; both carry the same resolved value.
- 2026-10-22: CDT-582 Backlog sweep is a /backlog subcommand (active sibling of reconcile), a pure composition layer: never edits code, never runs /release, single executor /orchestrate with `--tier=light` as the nit floor; `/debug` stays defect-only.
- 2026-10-22: CDT-582 Sweep journal invalidation boundary is the last release tag (not age); epic children are skipped — the epic owns their walk.
- 2026-10-26: CDT-589 Step 6c gate demotion rides the Advisor seam (Class verify, trigger d) — no new agent role, no new Surface; every new layer fails closed; ship as one minor, default-on.
- 2026-11-15: CDT-632 glossary write-back from control plane Option C+ (CDT-626): eleven confirmed terms. Steer is confirmed unchanged by six CDT-627 probes (Claude Code, Grok, omp — native and container). Slot keeps the phase 0 open question "slot per runner or per model endpoint".
- 2026-11-17: CDT-649 closes the Slot open question per the ruling: one slot is one runner — one process or one container; the queue counts runners, and the per-model-endpoint variant is ruled out as a slot. The per-model endpoint limit is a separate cap (`model_slots` in the Model map) the queue enforces beside the node concurrency setting; overflow waits and shows as waiting. The term "Slot" is not renamed.
- 2026-11-17: CDT-648 writes back the Steer term for the Host adapter: unchanged — "a message delivered to a running session at its next step boundary" (CONTEXT.md § Terms, the Steer row). Held by the six reproduced CDT-627 probes — native Claude Code P-CC-C, Grok ACP, omp RPC; container P-CON-STEER, P-GK-CTR-3c, P-OMP-C-C — and re-confirmed unchanged by the CDT-648 adjudication. The adapter's steer route encodes the correction into the host's control-message frame and the node agent delivers it at the boundary, never mid-turn.
- 2026-12-17: CDT-867 glossary write-back from the approved Chief journey (CDT-865, JOURNEY.md §1/§5): five shell terms — Rail, Needs you, Run a ticket, Page header, Breadcrumb. The seven-item nav is retired: the Rail has four items; the console/route pages redirect to `/runs` homes.
