# AGENTS.md — claude-dev-team

Project-specific rules for all agents (Claude Code teammates, subagents, and CI).
Read this file at the start of every session before doing any work.

## What This Project Is

A Claude Code plugin (`dev-team`) that provides a FAANG-style AI dev team:
specialized agents (PM, Tech Lead, IC5, IC4, DevOps, QA, DS) with persistent
per-project memory, plus skills for spec management and project scaffolding.

**Key directories:**
```
agents/          # Agent definitions (.md with YAML frontmatter)
skills/          # Skill definitions (subdirs); every user-invocable SKILL.md is a Surface
.claude-plugin/  # Plugin manifest (plugin.json, marketplace.json)
.claude/memory/  # Per-agent persistent memory (not committed)
control-plane/   # Control plane service (CDT-628) — plugin-unowned; see the scoping note below
```

## Release Rules — MUST follow on every commit

Three version surfaces must have matching versions (SPEC-002, CDT-827):
1. `CHANGELOG.md` — add a `### vX.Y.Z` section at the top (newest first)
2. `.claude-plugin/plugin.json` — `"version"` field
3. `package.json` (repo root) — `"version"` field — the DSH bundle manifest;
   `dsh/dsh-test.sh` asserts it equals `plugin.json`

`skills/release/check-version-surfaces.sh` (`/release` Step 4.15) checks all three
and refuses the fold on drift.

`marketplace.json` does **not** carry a per-plugin version — install channels
pin via git refs (`stable` / `master` on `source.ref`). Description sync with
`plugin.json` is still required (docs-drift `manifest-desc`).

`README.md` carries only a pointer to `CHANGELOG.md` — do NOT add version
sections to it.

Versioning ladder (user-ruled 2026-11-21):
- **patch (x.y.Z)** — fixes, rule corrections, test hardening, and internal
  policy amendments. Nothing a user would experience as a new capability; the
  surface stays compatible.
- **minor (x.Y.0)** — a significant, "proud" change worth headlining: a new
  command surface, a new user-visible default, or a capability the team would
  announce. Still compatible with the current major line.
- **major (X.0.0)** — monumental or incompatible: an arc-level rewrite (the
  control-plane arc, CDT-628, is the precedent), a break of install/update
  contracts, or anything that forces migration.
New opt-in flags with unchanged defaults = patch.
Enforced on `master` by `githooks/pre-commit` → `skills/release/check-bump-class.sh` (also `/release` Step 4.11 and CI). The default-branch tip must equal a release tag: `githooks/pre-push` → `skills/release/check-master-tagged.sh` refuses an untagged tip and names `/release-train register <branch>` (CDT-597). The hooks fire only after a one-time `bash skills/release/install-git-hooks.sh` (or `git config core.hooksPath githooks`) — do that once per clone. A new unflagged `skills/<name>/SKILL.md` (a new Surface) on a patch bump MUST NOT commit.

**Pre-release arc scheme (SPEC-010, CDT-633)** — prose note; no gate enforces the arc rule:
- During the Control plane arc (control plane Option C+ (CDT-626)), every release is `2.0.0-pre.N` — `plugin.json` bare, tag and CHANGELOG heading with `v`.
- Do not cut a plain `X.Y.Z` release while the arc is open; the final cut is `v2.0.0`, which fast-forwards `stable`.
- `stable` stays at the last 1.x final release during the arc; arc pre-releases ride `master` (the `dev-team-edge` channel).
- Full flow: `skills/release/SKILL.md` § "Pre-release arc scheme"; enforcement: `skills/release/check-bump-class.sh` (SPEC-010).

**Ship / land (plugin-wide — not personal memory):**
- Never FF-merge epic children onto master so the next worktree can fast-forward. Epic-child work stays on `feat/<ticket>` or the epic integration branch. For epic children, master moves only at epic seal / one `/release` fold (SPEC-033).
- A non-epic `--autopilot=master` is land-no-release (SPEC-033 M2). It squash-lands onto a new
  `land/<ticket>` branch cut at the worktree baseline, pushes non-force, and registers it with
  `/release-train register land/<ticket> --bump patch`; it does not run `/release` and never moves
  the default branch — a `githooks/pre-push` gate refuses an untagged default-branch tip (CDT-597).
- `--autopilot=patch|minor|major` on `/orchestrate` that **BC5-reroutes to `/epic`** is **seal-intent**. `/epic` MUST persist that bump as `release_bump` (with `--worktree`) and MUST NOT land each child. Token is not unused.
- A new Surface shipped as a patch tag: fold into the minor, delete the patch tag, retag, force-push. Do not leave the false patch in history. Do not offer TL blockers as a "follow-up patch" when the bump was already wrong.
- If you FF'd and **did not push**: `git reset --hard origin/master`. Leave commits on feature branches.

The commit-message format, single-folded-commit rule, and tag/push sequence are owned by
`skills/release/SKILL.md` (the authoritative `/release` contract) — follow it rather than
hand-crafting a release commit. (The format is intentionally NOT restated here, to keep a
single source of truth; read the skill.)

## Agent Roster

| Agent | Model | Role |
|-------|-------|------|
| `pm` | Opus | Requirements, user stories, acceptance criteria |
| `tech-lead` | Opus | Architecture, design, unblocking ICs |
| `ic5` | Sonnet | Complex implementation, hard bugs, new systems |
| `ic4` | Sonnet | Well-defined tasks, extending patterns, tests |
| `devops` | Sonnet | CI/CD, infrastructure, deployments |
| `qa` | Sonnet | Testing, validation, release gating |
| `ds` | Opus | Data analysis, ML, metrics |
| `finder` | Sonnet | Read-only fan-out investigator (`/council` Phase 2, `/bug-hunt` S1 / S2, `/kickoff` Step 2) |
| `debugger` | Opus | Read-only causal root-cause investigator (`/debug ticket` premise only — `full`/`patch`/`arch` root-cause phases have no named-roster spawn) |
| `project-init` | Sonnet | One-time memory bootstrap (via `/setup team`) |
| `distiller` | Haiku | Memory compression specialist (invoked by `/memory distill` only) |
| `council-judge` | Opus | Tool-less final arbiter for `/council` tribunals (invoked by the council engine only) |
| `council-scribe` | Opus | Tool-less internal council role (extractor, classifier, prosecutor, advocate, cross-reviewer, quorum analyst). No memory. Invoked by the council engine only |
| `advisor` | Opus | Read-only adjudicator with per-agent memory — post-council appeal + BC-diagnosis claims, spawned only by the orchestrator (SPEC-039; opt-in `--with-advisor[=<model>]`) |

The first 7 rows are the behavioral/team agents. The remaining 7 — `finder`,
`debugger`, `project-init`, `distiller`, `council-judge`, `council-scribe`, and
`advisor` — are internal agents, never routed to directly. `finder`,
`debugger`, `project-init`, `distiller`, `council-judge`, and `council-scribe`
are invoked by specific commands and have no per-agent memory, no cortex, and
no `/adjust-agent` directives surface; `advisor` (SPEC-039) is the
orchestrator-only advisor with per-agent memory.

Model and effort tiers for all 14 agents are set in `agents/*.md` frontmatter;
SPEC-003 § Tier table is the source of truth.

## Worktree Protocol

All plugin-managed worktrees MUST be created at `.worktrees/<slug>` inside the project root.

Use the shared CLI script — subprocess only, never sourced. Callers MUST resolve it through `plugin-dir.sh` (install-aware; the script ships in the plugin, not the user's repo) — NOT the cwd-relative `bash skills/worktree-lib.sh` (absent on a real install) and NOT `$MROOT/skills/worktree-lib.sh` (resolves to the user's repo, not the plugin):

```bash
# Locate the dev-team plugin root (PDH). Optional CLAUDE_PLUGIN_ROOT (force path / FR #48230), else cwd only when it is the dev-team plugin itself (CDT-265), else marketplace clone (slug-free agents/pm.md), else installed cache (rank by /dev-team/<VER>/ segment, not full path; CDT-166). CDT-82: marketplace before same-version cache.
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )
WT_LIB=$(bash "$PDH/skills/plugin-dir.sh" file skills/worktree-lib.sh)
```
- Create: `bash "$WT_LIB" ensure <slug>` (prints path on stdout)
- Remove: `bash "$WT_LIB" release <slug>`

Full contract: `specs/core/SPEC-016-worktree-isolation.md`

You MUST NOT run parallel `git worktree` operations. SPEC-016 states that rule.

User-facing management:
- Release: `/worktree release <slug>` (see `skills/worktree/SKILL.md`)
- List/status: `/status worktree` (see `skills/status/SKILL.md`)

Sibling-directory worktrees (`$MROOT/../<project>-<id>`) are forbidden when this lib is in use.

## Persistent Memory Protocol

Each agent has memory stored in SQLite (preferred) or .md files (fallback):

**SQLite mode** (after `/setup team`):
- Single DB at `.claude/memory/memory.db` (shared across worktrees)
- Agents read/write via `sqlite3` CLI
- Semantic search via sqlite-vec embeddings
- No line limits

**Memory tiers** (SQLite mode):
- Tier 0: Raw memories (written by agents during work)
- Tier 1: Digests (LLM-compressed summaries, created by `/memory distill`)
- Tier 2: Core knowledge (promoted from digests, permanent)
- `archived = TRUE`: consumed by distillation, excluded from all queries

**Fallback mode** (no sqlite3 or extensions):
- Per-agent files at `.claude/memory/<agent>/`:
  - `cortex.md` — architecture/domain expertise
  - `memory.md` — working state and recent decisions
  - `lessons.md` — mistakes and project-specific patterns
- Line limits: cortex 100, memory 50, lessons 80

**Always .md** (both modes):
- `context.md` — current task progress (per-worktree, never migrated to DB)
- Line limit: 60 lines

**Path resolution:**
```bash
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
MEMDB="$MROOT/.claude/memory/memory.db"

USE_DB=false
if [ -f "$MEMDB" ] && command -v sqlite3 &>/dev/null; then
  USE_DB=true
fi

# Worktree context (always .md)
WTROOT=$(git rev-parse --show-toplevel 2>/dev/null || pwd)
AGENT_CTX="$WTROOT/.claude/memory/<agent-name>"
```

**Session start — read memory (tiered)** (the executable form is
`skills/agent-memory/protocol.md` § Session start; `memdb.sh load-session`
binds values and sets the busy timeout):
```bash
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
WTROOT=$(git rev-parse --show-toplevel 2>/dev/null || pwd)
MEMDB="$MROOT/.claude/memory/memory.db"
USE_DB=false
if [ -f "$MEMDB" ] && command -v sqlite3 &>/dev/null; then
  USE_DB=true
fi
if [ "$USE_DB" = "true" ]; then
  # Preferred: memdb.sh load-session (binds values; busy timeout 5000).
  # Resolve the plugin root with the PDH stanza in SPEC-002 "Locating
  # plugin-dir.sh itself" (or skills/agent-memory/protocol.md), then:
  #   bash "$MEMDB_SH" load-session "$MEMDB" "<NAME>"
  # Fallback when memdb.sh is unavailable:
  sqlite3 -cmd ".timeout 5000" "$MEMDB" "SELECT type, content FROM memories
    WHERE agent='<NAME>' AND archived=FALSE
    ORDER BY tier DESC, type, updated_at DESC;"
else
  for TYPE in cortex memory lessons; do
    cat "$MROOT/.claude/memory/<NAME>/$TYPE.md" 2>/dev/null
  done
fi
# Context is always .md (per-worktree)
cat "$WTROOT/.claude/memory/<NAME>/context.md" 2>/dev/null
```

Write back at end of task. Context stays per-worktree.

**Memory distillation:** Run `/memory distill` to compress raw memories (tier 0) into
digests (tier 1) and promote high-signal knowledge to core (tier 2). Configure via
`/memory config` (keys: `distill_enabled`, `distill_mode`, `distill_threshold`, `distill_model`).

## Per-Agent Directives

Agents can receive project-specific standing orders via directives files:

**File:** `.claude/memory/<agent>/directives.md`
**Format:** Numbered list, one directive per line
**Applies to:** 7 behavioral agents (pm, tech-lead, ic5, ic4, devops, qa, ds)
**Does NOT apply to:** the non-behavioral roster agents in SPEC-003 (project-init, distiller, finder, debugger, council-judge, council-scribe, advisor)

Directives load BEFORE memory (load order: directives → memory → context).
They are framed as "standing orders" that the agent must not override — analogous to
Asimov's laws. If a user instruction during a session conflicts with a directive,
the agent flags the conflict rather than silently ignoring the directive.

Manage directives with `/adjust-agent`:
- `/adjust-agent` — dashboard (all agents + directive counts)
- `/adjust-agent <agent>` — view directives for one agent
- `/adjust-agent <agent> <prompt>` — conversational adjustment with conflict detection

Directives files are local (not committed to git).

## Team Coordination (Agent Teams)

When working as a native Agent Team teammate:
- Check `~/.claude/teams/<team-name>/config.json` to discover other teammates
- Use `TaskList` to find available work; prefer lowest-ID tasks first
- Claim tasks with `TaskUpdate` (set `owner` to your agent name) before starting
- Mark tasks `completed` via `TaskUpdate` when done, then check `TaskList` again
- Communicate with teammates via `SendMessage` (DM) or broadcast sparingly
- `SendMessage` is for **peer-to-peer** DMs only. Spawned sub-agents have NO addressable parent — there is no agent named `main` or `orchestrator`. Return work to the orchestrator as your final message; the orchestrator reads it from your spawn-return value, not from an inbound SendMessage.
- Do NOT edit files another teammate is actively working on
- Single delivery: your final message (spawn-return value) is the one delivery of your result. When idle with nothing new, send nothing — never re-deliver or re-state work the orchestrator already received.

### Terse Communication

When spawning agents via `/orchestrate`, `/kickoff`, or manually, include an
output-mode line in the task prompt:

| Prompt line | Effect |
|-------------|--------|
| (omit) | **normal** — full sentences OK for human-facing work |
| `Output mode: terse` | **terse** — decisions, code, blockers only (default for agent-to-agent) |
| `Output mode: ultra` | **ultra** — fragments; max compression; still keep code/commands/errors exact |

Agents produce the same quality work; only communication verbosity changes.
Override per-agent via `/adjust-agent <agent> "Disable terse mode"` or
`"Default to Output mode: ultra"`.

**Memory prose compress (optional):** when distilling or writing tier-0 notes,
prefer fact-dense bullets over narrative — same substance, fewer tokens
(`skills/memory-compress` protocol; used by `/memory distill` when invited).

## Host Portability

Agents may reference host-only tools (`TaskCreate`, `TaskUpdate`,
`SendMessage`, `AskUserQuestion`, `CronCreate`, agent teams). When the
host lacks a tool, degrade gracefully: print the would-be action and
continue, or halt per the gate's fail mode. Never fabricate tool
output. Per-host fallbacks: `docs/host-tool-map.md`.

## Domain Glossary (CONTEXT.md)

When `$MROOT/CONTEXT.md` or `$MROOT/docs/domain/CONTEXT.md` exists, it is the
project's **ubiquitous language** (committed glossary — not agent memory).

- Load it before naming types, tickets, specs, or plan subjects
- Prefer **Term** names; do not reintroduce listed **Avoid** aliases
- Write-back only with user-confirmed terms via `/brainstorm` or `/kickoff`
  (`skills/domain-glossary/SKILL.md`)

Absent file is fine until the first real term crystallizes.

## Code Conventions

- Agent `.md` files require YAML frontmatter: `name`, `description`, `tools`, `model`
  - **Keep `tools:` in these source files** — Claude Code needs it for per-agent tool
    scoping (e.g. `council-judge` uses `tools: ""` to stay tool-less per SPEC-013).
    opencode requires `tools:` to be an object and hard-errors on the string form, so
    `install.sh` strips the `tools:` line when generating the opencode copies. Do NOT
    remove `tools:` here to satisfy opencode — fix it in the install transform instead.
- **All** `SKILL.md` files require YAML frontmatter: `name`, `description` — without it they won't appear in Claude Code's discovery/suggestion system
- `skills/<name>/SKILL.md` — every Surface: a user-invocable skill (no `user-invocable: false` line) is a slash command on every host; a flagged skill is an agent-internal protocol needing supporting assets (scripts, schemas) not directly user-invoked (e.g. `memory-store`, `memory-recall`)
- The frontmatter flag is the only Surface switch — there is no separate command directory (CDT-708)
- Plugin JSON files must always be valid JSON — check before commit
  (`python3 -m json.tool <file>` or `jq . <file>`); the release skill verifies
  the pair at `/release` Step 4 and CI runs `install-test.sh`
- No build step — this is a pure markdown/JSON plugin. Scoping (CDT-628-C1): "no build step" applies to the plugin surfaces only (`agents/`, `skills/`, `.claude-plugin/`). The `control-plane/` service directory is the exception: compiled, containerised plugin-unowned product with its own version (`control-plane/VERSION` — never `.claude-plugin/plugin.json`) and git-ignored build outputs. Its plugin↔service boundary is owned by `docs/adr/0001-journal-engine.md` § "The narrow-interface boundary" — files + CLI calls only — and is cited here, never restated.
- Agents may invoke `sqlite3` for memory operations (`Bash(sqlite3:*)` is in the curated allowlist `/setup project` emits for interactive use; `/setup team`, via `project-init`, seeds only `Bash(sqlite3:*)` and `Bash(git:*)` when no sandbox is present, and syncs the sandbox network allowlist)
- Untrusted input never becomes code. Pass paths and JSONL as argv or environment variables. SQL that carries user or LLM text uses `?` via `bash skills/lib/sqlq.sh`. Check `--agent` with the roster regex `^(pm|tech-lead|ic5|ic4|devops|qa|ds)$` (`skills/lib/require-agent.sh`) before it reaches SQL; memory tooling that handles advisor rows calls it as `require-agent.sh --memory` to admit `advisor` (SPEC-039 M33). A numeric config value must be an integer before it is interpolated.
- Temp paths in skill/command executable bash blocks MUST use `"${TMPDIR:-/tmp}/…"`
  or plain `mktemp` / `mktemp -d` (honors `$TMPDIR`). MUST NOT hard-code bare
  `/tmp/…` for writable files. Intentional OS mounts (e.g. bwrap `--tmpfs /tmp`
  in SPEC-019) are exempt.

## Adversarial fleet degradation

On rate-limit or any unusable spawn of council/refuter/review investigators
(or prosecutor/advocate/judge): the **orchestrator** self-verifies with real
tools. Report marker (exact): `self-verified — refuters unavailable`.
**Never ship on implementer self-validation.** Council and `/review-and-commit`
implement the report path (`--verification-mode self-verified`); other
workflows (incl. `/debug ticket`) reuse the same marker + actor
rule — do not invent a second string.

## What NOT to Do

- Do not commit `.claude/settings.local.json` or `.claude/context/`
- Do not commit process trackers as product delivery. The plane-owned ticket
  records — `.claude/backlog.md` (index) + `.claude/backlog/<slug>.md` (items:
  tickets, epics, children), all at `$MROOT` — the plans (`.claude/plans*`), the
  sweep journal, and the `linear_sync` config (`.claude/dev-team/config.json`)
  are all process state. Owner: **plugin**. Conflict rule (closed set):
  **single-writer-lease** — see
  `docs/internal/control-plane/record-ownership.md` row 4; the control plane owns
  no ticket record there (row 12, the run journal, is its only owned record) and
  reaches these files through the CLI only. The local store is the ticket source
  of truth; Linear is an opt-in per-project mirror (`linear_sync`, SPEC-009), so
  Linear is never a writer of these records. Create, claim, and close tickets
  offline with `skills/backlog/ticket.sh`; a Linear sync runs second, and only
  when the key is on. From any worktree, write to the one shared store at
  `$MROOT` (SPEC-009 § Backlog root rule); the store stays on disk —
  never stage trackers into delivery commits.
- Do not modify plugin.json version without also updating CHANGELOG.md (use `/release`)
- Do not add agents without updating the README agent roster table
- Do not create new files unless clearly necessary
- Do not land a lesson only in `.claude/memory/claude/lessons.md` when the
  failure is a plugin skill/command/gate defect — patch the plugin (CDT-111)
- Do not FF-merge epic children onto master (see Release Rules — Ship / land)
