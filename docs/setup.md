# Setup & Configuration Guide

Setup, initialization, and memory configuration for the claude-dev-team plugin.

Primary Surface: **[`/setup`](../docs/commands/setup.md)** — `project` · `orchestration` · `team` · `models` (the `/init-team` command was removed at v1.1; use `/setup`).

---

## Prerequisites

- **Claude Code** — 2.x+
- **`sqlite3`** — for SQLite memory backend (`apt install sqlite3` / `brew install sqlite3`); agents fall back to .md files if unavailable
- **Git** — for worktree-aware memory path resolution
- **Plugin installed**:
  ```bash
  /plugin marketplace add cold-dark-void/claude-dev-team
  /plugin install dev-team
  ```

## Upgrading the plugin (existing projects)

**0.x → 1.0.0:** follow the consumer checklist
[Migrate to v1.0.0](runbooks/migrate-to-v1.md) (doctor, schema v4, re-run
`/setup orchestration`, stub renames before v1.1).

**These features (v0.71–v0.77) need no data migration.** Updating the plugin is enough
for Claude Code marketplace installs; nothing rewrites `memory.db`.

| Step | When |
|------|------|
| Update plugin | Claude Code: marketplace update + reinstall/`/plugin` refresh for `dev-team`. **opencode:** re-run `bash install.sh` so the agent copies and the generated command stubs pick up new `.md` text. |
| Re-run `/setup team` | **Not required** for this arc. Optional if you want cortex reseeded with domain-glossary awareness from a new project-init scan. |
| Re-run `/setup orchestration` | **Not required** — no new hooks were added in v0.71–v0.77. Re-run only if your hooks drifted or you never initialized. |
| Seed `CONTEXT.md` | Optional: add repo-root `CONTEXT.md` (template in `/setup project`, format in `skills/domain-glossary`). Existing projects get it lazily when `/brainstorm` or `/kickoff` first crystallize terms. |
| Install Semgrep / Graphify / CodeQL | Optional host tools only — skip unless you want those paths. |

**How the team discovers new behavior:**

1. **[CHANGELOG](../CHANGELOG.md)** — authoritative per-version list (start at `v0.71.0`)
2. **This setup page** — optional companions + env toggles below
3. **Command docs** under `docs/commands/` — flags (`--grill`, `--compress`, `--impact`)
4. **Onboarding runbook** — domain glossary + Graphify steps for day-one setup

| Env / flag | Default | Effect |
|------------|---------|--------|
| `CODE_SIMPLIFY=0` | on (unset) | Skip orchestrate post-review polish |
| `SECURITY_SCAN=0` | on (unset) | Skip Semgrep/CodeQL pre-pass in review |
| `MEMORY_COMPRESS=1` or `/memory distill --compress` | off | Fact-dense rewrite of raw memories before distill |
| `Output mode: ultra` in agent prompts | `terse` for agent-to-agent | Stronger output compression |
| `/brainstorm --grill` | default batched mode | One-question interview with recommended answers |

### Running from a checkout: `--plugin-dir` semantics

The installed plugin works on its own. You do not need `--plugin-dir` for
normal use.

`--plugin-dir` pins the checkout version for one session:

```bash
claude --plugin-dir /path/to/claude-dev-team
```

When both exist, Claude Code loads the checkout copy and replaces the
installed plugin. The replacement is silent and applies to that session only:

- You do not need to uninstall or disable the installed plugin.
- Only the loaded copy's hooks, commands, and agents run. Nothing loads twice.
- `claude plugin list` still shows the marketplace row as enabled. The list
  reflects your settings, not the session.
- The `--debug` log records the swap. Start with `--debug` and search
  `~/.claude/debug/` for
  `Plugin "dev-team" from --plugin-dir overrides installed version`.
- Other sessions keep using the installed plugin.
- To run the installed copy instead, set `"enabledPlugins":
  {"dev-team@inline": false}` in any settings file.

Precedence compares the manifest name, not the marketplace entry name. The
manifest name is `"name"` in `.claude-plugin/plugin.json`. This repo's
manifest name is `dev-team`. The marketplace entries are `dev-team` and
`dev-team-edge`. Both manifests carry the name `dev-team`, so `--plugin-dir`
on this checkout shadows either install.

Source: [Plugin loading reference, "Name conflicts"](https://code.claude.com/docs/en/plugins/loading.md).

### Optional companion tools (not dependencies)

dev-team does **not** bundle these. Install only if you want them; everything
above works without them.

| Tool | Use with | Notes |
|------|----------|--------|
| **[Graphify](https://github.com/Graphify-Labs/graphify)** (`uv tool install graphifyy`) | Architecture onboarding; optional impact path before review | Local tree-sitter knowledge graph (`/graphify .`). Complements semantic agent memory — structure vs episodes. MIT. If `graphify` is on PATH, `/review-and-commit --impact` may shell out for path queries (see below). |
| **Semgrep** | `/review-and-commit` + council security flavor | Fail-open SAST via `skills/security-scan` |
| **CodeQL** | Same, only when a DB already exists (`CODEQL_DB_PATH`) | Never auto-creates databases |
| Anthropic **code-simplifier** marketplace plugin | Optional alternate polish | Orchestrate already has in-plugin Step 9.5 (`skills/post-approve-polish`) |

---

## `/setup team` — Bootstrap Agent Memory

Run once per project. Reads your codebase, CI, and infra, then writes memory for all 7 agents.

```bash
/setup team
```

What it does:
- Spawns `@project-init` to read `AGENTS.md`, source files, CI config, etc.
- Downloads sqlite-vec + sqlite-lembed extensions and an embedding model (~29MB) for semantic search
- Agents store memory in `.claude/memory/memory.db` (SQLite mode) or `.claude/memory/<agent>/` (.md fallback)
- Applies pending schema migrations (v1 DBs migrate to the current schema — v4) automatically
- Syncs the sandbox network allowlist in `.claude/settings.json` for Agent Teams (not the Bash permission list)

**Doctor hard-gate:** runs plugin **`dev-team:doctor`** first (not the Claude Code
harness built-in `/doctor`). Exit ≤1 continues; exit 2 blocks. Override:
`/setup team --skip-doctor` (prints WARNING, then continues).

Safe to re-run — idempotent, and it does not rewrite cortex: project-init only
scans on first initialization. `--refresh` re-checks extensions, embeddings, and
migration; it does **not** rescan the project or rewrite cortex data. To reseed
cortex from scratch, delete `.claude/memory/memory.db` and re-run `/setup team`.

**Flags:**

| Flag | Effect |
|------|--------|
| `--refresh` | Re-probe embedding mode and re-run migration |
| `--migrate-only` | Only run DB schema migration, skip agent bootstrap |
| `--no-extensions` | Skip sqlite-vec/lembed download; use keyword-only search |
| `--skip-doctor` | Skip the `dev-team:doctor` hard-gate (WARNING required) |

**What gets downloaded (~29MB):**
- `sqlite-vec` — vector search extension
- `sqlite-lembed` — local embedding extension
- `all-MiniLM-L6-v2.gguf` — 384-dim embedding model

If the download fails or `sqlite3` is unavailable, agents fall back to .md files automatically.

---

## `/setup models` — Local Model Map

Read and write the local per-agent model layer (SPEC-037). Bare `/setup models`
lists the 12 mappable agents (`pm`, `tech-lead`, `ic5`, `ic4`, `devops`, `qa`,
`ds`, `council-judge`, `finder`, `debugger`, `advisor`, `council-scribe`) with the winning model
or `Tier default`, plus the winning effort or `inherited`, the spawn concurrency
cap (`concurrency: <N>` or `concurrency: unbounded`), and the local path.

```bash
/setup models                                   # list
/setup models set ic4 grok-code-fast-1          # write local layer
/setup models unset ic4
/setup models set-effort ic4 high
/setup models unset-effort ic4
/setup models set-concurrency 4                 # spawn concurrency cap, local layer
/setup models unset-concurrency
```

`set-concurrency <N>` stores the top-level integer `concurrency` key. `N` must
be an integer ≥ 1; otherwise the command exits 64 and writes nothing.
`unset-concurrency` removes the key (a missing key exits 0). This key is the
stored layer of the Spawn concurrency cap (SPEC-013 § Spawn concurrency cap,
CDT-573): fleet Surfaces resolve `--concurrency N` > `COUNCIL_CONCURRENCY` >
this key. The cap is per-run, not machine-wide — `N` concurrent runs at cap `X`
can total `N×X` spawns in flight.

Writes only `$MROOT/.claude/dev-team/models.local.json` (never the repo or
global layers). Not doctor-gated. Sugar: `/adjust-agent <agent> --model …` /
`--effort …`.

---

## `/setup orchestration` — Enable Agent Teams

Enables multi-agent coordination. Run once per project after `/setup team`.

```bash
/setup orchestration
```

What it does:
- Sets `CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1` in `.claude/settings.json`
- Merges orchestration posture: `defaultMode: "auto"` + matrix allow set
  (`Bash(*)` + Read/Write/Edit/Glob/Grep/Agent/Task) with sandbox enabled +
  `autoAllowBashIfSandboxed` (matrix winner Cell D / CDT-75 — see
  [permission-posture-matrix](internal/permission-posture-matrix.md)). Distinct from
  interactive `/setup project` (`acceptEdits` + curated Bash allowlist).
- Wires a `TaskCompleted` quality-gate hook
- Creates/updates `AGENTS.md` with team coordination rules
- Seeds `.claude/memory/claude/memory.md` with baseline orchestrator rules
- Step 2 detects commit signing (`commit.gpgsign` / `tag.gpgsign`) and offers a sandbox allowlist merge

**Doctor hard-gate:** same as `/setup team` — plugin **`dev-team:doctor`** with
`--gate=orchestration` (not harness `/doctor`); exit ≤1 OK (including
self-remediating FAILs whose fix-it is this sub — CDT-67); exit 2 blocks;
`/setup orchestration --skip-doctor` override with WARNING.

**Not pure zero-intervention (CDT-68):** three writes need explicit user
approval (self-escalation guards): the `settings.json` merge, the
`bash-compress.sh` hook, and the `escalation-gate.sh` hook. The agent batches
all three in one ask up front — see
`skills/init-orchestration/SKILL.md` § Permission batching. Do not remove the
guards to chase zero prompts.

Safe to re-run (idempotent).

---

## `/spec generate` — Legacy Project Baseline

For projects with no `specs/` directory. Run once before your first ticket.

```bash
/setup team
/setup orchestration
/spec generate
```

`/spec generate` will:
- Read every source file and map the public surface by module
- Ask Tech Lead to group modules into 8–15 domain-level feature areas
- Write one `MUST/SHOULD/MUST NOT` spec per domain in `specs/core/`
- Mark all output `Status: INFERRED — requires human review`
- Flag open questions where intent is ambiguous
- Write a `specs/TDD.md` index

After it runs:
1. Review each generated spec — correct misattributed MUSTs, resolve open questions
2. Run `/spec reflect` to verify specs match the code
3. Optionally generate tests:
   ```bash
   /spec tests
   ```
4. Commit:
   ```bash
   git add specs/ tests/
   git commit -m "spec: establish baseline specs and tests from /spec generate + /spec tests"
   ```

> Generated specs describe *what the code does*, not necessarily *what it should do*. Treat them as a hypothesis.

---

## Memory Configuration — `/memory config`

View and set memory distillation settings:

```bash
/memory config list                              # show current values
/memory config set distill_enabled true          # enable distillation
/memory config set distill_mode suggest          # suggest/manual/auto
/memory config set distill_threshold 50          # raw count trigger
/memory config set distill_model haiku           # compression model
```

| Key | Values | Default | Description |
|-----|--------|---------|-------------|
| `distill_enabled` | true / false | false | Master switch |
| `distill_mode` | manual / suggest / auto | suggest | manual: only on explicit run; suggest: prints notice at threshold; auto: runs at ticket close |
| `distill_threshold` | 1–9999 | 50 | Raw memory count before suggest/auto triggers |
| `distill_model` | model name | haiku | LLM for compression (Haiku recommended for cost) |

Run `/memory distill` to compress raw memories into digests. A good time: after wrapping a ticket, or when `--status` shows a high raw count.

---

## Remote Embeddings

To use a remote provider instead of the bundled local model, set these env vars before `/setup team`:

```bash
export EMBEDDING_URL=https://api.openai.com/v1/embeddings
export EMBEDDING_API_KEY=sk-...
export EMBEDDING_MODEL=text-embedding-3-small
/setup team --refresh
```

Any OpenAI-compatible endpoint works (OpenAI, Azure OpenAI, LLMGateway, ollama, etc.). When `EMBEDDING_URL` is set, `/setup team` skips the local extension download entirely.

| Mode | Trigger | Quality |
|------|---------|---------|
| `remote` | `EMBEDDING_URL` env var set | Best (provider-dependent dims) |
| `lembed` | Extensions + GGUF model downloaded | Good (384-dim, all-MiniLM-L6-v2) |
| `fallback` | No extensions available | Keyword search only |

---

## Troubleshooting

### `sqlite3: command not found`

Install via your package manager:
```bash
apt install sqlite3      # Debian/Ubuntu
brew install sqlite3     # macOS
```
Without it, agents fall back to .md files — the plugin still works, just without semantic search.

### Extension download fails

`/setup team` downloads sqlite-vec and sqlite-lembed (~29MB). If on a restricted network:
- Use `/setup team --no-extensions` for keyword-only search
- Or set `EMBEDDING_URL` for remote embeddings (no local extensions needed)

### Schema migration errors

If you see "table already exists" or column errors after upgrading:
- Run `/setup team --refresh` to re-probe and re-migrate
- Or delete `.claude/memory/memory.db` and re-run `/setup team` (loses stored memories)

### Agents not discovering commands

All command/skill `.md` files require YAML frontmatter (`name`, `description`).
Files without frontmatter are invisible to Claude Code's discovery system.
