# Documentation

Everything for the **claude-dev-team** plugin. New here? Start with the
[Onboarding runbook](runbooks/onboarding.md), then come back for command details.

The command index below mirrors the tiered layout in the
[project README Commands](../README.md#commands) section (Core / Advanced /
Internal / Migration-historical). Full per-command pages live under `docs/commands/`
when one exists; skills-backed Surfaces without a page still appear here.

## Guides

| Guide | What's in it |
|-------|--------------|
| [Setup & Configuration](setup.md) | Prerequisites, **upgrading**, **`--plugin-dir` semantics**, optional tools, `/setup`, memory config |
| [Onboarding](runbooks/onboarding.md) | "Just cloned the repo" → agents ready (glossary + optional Graphify) |
| [Telegram Intercom setup](runbooks/setup-telegram.md) | Per-dev BotFather bot, pairing, Topics on/off, host poller |
| [Migrate to v1.0.0](runbooks/migrate-to-v1.md) | 0.x → 1.0.0 consumer checklist (doctor, schema, hooks, stubs) |
| [Idea → Plan](runbooks/idea-to-plan.md) | Rough idea → brainstorm (`--grill`) → spec → plan |
| [Orchestrate](runbooks/orchestrate.md) | Full lifecycle end-to-end with `/orchestrate` |
| [Specs](runbooks/specs.md) | Spec workflow — create, audit, reflect |
| [Memory](runbooks/memory.md) | Memory tiers, distillation, **prose compress**, domain glossary vs DB |
| [Manual operation](runbooks/manual.md) | Driving agents by hand without orchestrators |
| [Scheduled retro](runbooks/scheduled-retro.md) | Opt-in cron for `/retro --all --auto` |
| [oh-my-pi (omp) host](runbooks/omp.md) | Run the plugin under omp — enable, verify, undo, known limits |
| [Transcript mirror](../docs/commands/transcript-mirror.md) | Opt-in Stop + SessionEnd recorder; live compressed session record |

**Internal (maintainer) docs** — evidence and dogfood gates, not user workflow:

| Doc | What's in it |
|-----|--------------|
| [Permission posture matrix](internal/permission-posture-matrix.md) | C8 evidence — `auto` (Cell D) ship default (pin Claude Code 2.1.190) |
| [Handoff STM dogfood](internal/handoff-stm-dogfood.md) | AC-16 ship-gate evidence for the `/handoff` STM packet |
| [omp host notes](internal/omp-host.md) | oh-my-pi hosts — `enabledProviders`, agent-name dedup, roster overlap (CDT-549) |
| [Control plane phase 0 index](internal/control-plane/index.md) | CDT-627 discovery + CDT-632 written decisions — host matrix, credentials, the six decision deliverables, canonical AC list |
| [ADR 0001 — journal engine](adr/0001-journal-engine.md) | SQLite behind a narrow interface; durable-execution engine rejected (CDT-632 AC10) |
| [Control plane phase-1 close-out](internal/control-plane/phase-1-close-out.md) | CDT-651 — the ten CDT-628 children as built: owners, blocked items, the AC10 ruling as built, the carried inputs (CDT-627 residuals + CDT-629) |

**What's new / upgrade path:** [CHANGELOG](../CHANGELOG.md) (newest first) · [Migrate to v1.0.0](runbooks/migrate-to-v1.md) · [Setup → Upgrading](setup.md#upgrading-the-plugin-existing-projects).

## Command reference

> **opencode**: Commands are namespaced under `/dev-team/` (e.g., `/dev-team/handoff`).
> Skill-only Surfaces are likewise prefixed (`/dev-team:orchestrate`) on hosts that
> namespace skills; Claude Code uses the bare name (e.g., `/handoff`).

### Core

First-ticket lifecycle: install → health → plan → execute → review → ship.

| Command | Docs | When to use |
|---------|------|-------------|
| `/setup` | [setup](../docs/commands/setup.md) · [Setup guide](setup.md) | Onboard a project — `project` · `orchestration` · `team` · `models` |
| `/doctor` | [doctor](../docs/commands/doctor.md) | Diagnose install/config health (PASS/WARN/FAIL); read-only default, `--fix` allowlist |
| `/audit` | [audit](../docs/commands/audit.md) | Instruction-stack inventory + skill-size WARN; approve-then-apply |
| `/kickoff` | [kickoff](../docs/commands/kickoff.md) | Parallel PM+TL planning → spec → plan → task graph |
| `/orchestrate` | [orchestrate](../docs/commands/orchestrate.md) · [runbook](runbooks/orchestrate.md) | Full lifecycle: issue → worktree → agents → review → ship/PR |
| `/debug` | [debug](../docs/commands/debug.md) | Phase-gated bug fix (`patch`/`arch`) or ticket pipeline (`ticket`) |
| `/bug-hunt` | [bug-hunt](../docs/commands/bug-hunt.md) | Unknown-defect discovery — discover → refute → plan + proceed-gated materialize → phase handoff emit-only (stages 1–4) |
| `/council` | [council](../docs/commands/council.md) | Adversarial tribunal — reality-check a claim, session slice, or diff |
| `/release` | [release](../docs/commands/release.md) | Bump version (CHANGELOG + plugin JSON), commit, tag, push |
| `/status` | [status](../docs/commands/status.md) | Read-only hub — bare = standup→metrics→worktrees; subs `standup` · `metrics` · `worktree` |
| `/memory` | [memory](../docs/commands/memory.md) · [runbook](runbooks/memory.md) | Unified memory — `config` · `distill` · `export` · `search` · `stats` · `validate` |
| `/spec` | [spec](../docs/commands/spec.md) · [runbook](runbooks/specs.md) | Unified specs — `check` · `create` · `find` · `list` · `update` · `generate` · `tests` · `reflect` |

### Advanced

Program / multi-ticket work, session tuning, and quality gates.

| Command | Docs | When to use |
|---------|------|-------------|
| `/epic` | [epic](../docs/commands/epic.md) | Decompose an umbrella into sequenced children for `/kickoff` or `/orchestrate` |
| `/backlog` | [backlog](../docs/commands/backlog.md) | Manage backlog items (the local store is the source of truth; Linear is opt-in per project behind the `linear_sync` gate — `skills/backlog/linear-sync.md`); `sweep` purges + walks the open set |
| `/brainstorm` | [brainstorm](../docs/commands/brainstorm.md) · [Idea→Plan](runbooks/idea-to-plan.md) | Socratic design refinement (`--grill` one-Q + recommended answers) |
| `/craft-loop` | [craft-loop](../docs/commands/craft-loop.md) | Design reviewed loop programs for the host `/loop`/`/goal` |
| `/release-train` | [release-train](../docs/commands/release-train.md) | Multi-branch release queue — register, freeze, land via `/release` |
| `/retro` | [retro](../docs/commands/retro.md) · [scheduled runbook](runbooks/scheduled-retro.md) | Scan past sessions for friction; propose directive adjustments |
| `/handoff` | [handoff](../docs/commands/handoff.md) | STM packet / compact seed (State now → Through-line → appendix); cold print core + path, warm file-only |
| `/compact-transcript` | [compact-transcript](../docs/commands/compact-transcript.md) | Bounded Meaning tail from Transcript mirror for the operator to @; not a Compact seed |
| `/recall` | [recall](../docs/commands/recall.md) | Cross-source search: sessions, memory, specs, plans, git history |
| `/mode` | [mode](../docs/commands/mode.md) | Session modes — `focus` (action+evidence) · `blunt` (tone+confidence); `status` / `off` |
| `/away` | [away](../docs/commands/away.md) | Toggle the Telegram intercom Away mode — intercom becomes the primary channel immediately; main UI still mirrors. Same state as `/afk` |
| `/afk` | [afk](../docs/commands/afk.md) | Alias of `/away` — toggle the Telegram intercom Away mode; intercom becomes the primary channel immediately; main UI still mirrors. Same state as `/away` |
| `/adjust-agent` | [adjust-agent](../docs/commands/adjust-agent.md) | View/manage per-agent standing directives (`--apply` for non-interactive) |
| `/worktree` | [worktree](../docs/commands/worktree.md) | Release a plugin worktree (`release <slug>`); list via `/status worktree` |
| `/ci-watch` | [ci-watch](../docs/commands/ci-watch.md) | Poll PR checks / local tests and spawn a fixer (armed by `/orchestrate`) |
| `/review-and-commit` | [review-and-commit](../docs/commands/review-and-commit.md) | Multi-specialist review with confidence scoring; blocks commit on criticals |
| `/refactor` | [refactor](../docs/commands/refactor.md) | Design-first restructuring with behavior-unchanged verification |
| `/tdd-gate` | [tdd-gate](../docs/commands/tdd-gate.md) | Toggle hook TDD enforcement — blocks Write/Edit without tests (`on`/`off`/`status`) |
| `/wrap-ticket` | [wrap-ticket](../docs/commands/wrap-ticket.md) | Close out: verify tasks, capture learnings, re-close tracker, drop worktree |

### Internal

Agent protocols (`agent-memory`, `memory-store`, `memory-recall`), council/orchestrate
engines, gates (`docs-drift`, `skill-lint`, …), and `tools/` helpers are **not**
user-invoked Surfaces — they run under Core/Advanced commands or CI. Internal agents
`finder`, `debugger`, `project-init`, `distiller`, `council-judge`, and `council-scribe` are
reached only via `/council` and `/bug-hunt`, `/debug ticket`, `/setup team`, `/memory distill`,
and `/council` again for the judge and the scribe.

### Migration (historical)

**W1–W3 deprecation command stubs were deleted in v1.1.0.** Use the live hubs only.
Full checklist: [Migrate to v1.0.0](runbooks/migrate-to-v1.md).
Authoritative old→new table: [CHANGELOG v1.0.0 Migration](../CHANGELOG.md#v100).

| Old command | Use instead |
|-------------|-------------|
| `/init-team` · `/init-orchestration` · `/scaffold-project` | `/setup team` · `/setup orchestration` · `/setup project` |
| `/focus` · `/blunt` | `/mode focus` · `/mode blunt` |
| `/metrics` · `/standup` | `/status metrics` · `/status standup` |
| `/fix-ticket` | `/debug ticket` |
| `/blind-review` | `/council --blind` |
| `/create-spec` · `/update-spec` · `/find-spec` · `/list-specs` · `/check-specs` · `/generate-specs` · `/generate-tests` · `/reflect-specs` | `/spec <sub>` |
| `/memory-config` · `/memory-distill` · `/memory-export` · `/memory-search` · `/memory-stats` · `/validate-memory` | `/memory <sub>` |
| `/incident` · `/demo` · `/local-do` | removed (use `/debug` / `/setup`+`/kickoff` / normal IC flow) |

`/worktree list` and `/worktree status` moved to `/status worktree`; live mutate path is `/worktree release <slug>` only.

## See also

- [Project README](../README.md) — overview, install, agent roster, tiered Commands
- [CHANGELOG](../CHANGELOG.md) — release history + migration table
- `specs/` — the behavioral specs the agents implement against
