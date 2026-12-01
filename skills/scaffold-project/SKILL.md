---
name: scaffold-project
description: >
  Internal protocol for /setup project — TDD project scaffold (AGENTS.md,
  specs/TDD.md, settings allowlist). Not a user entry; invoke via /setup project.
user-invocable: false
---

# Scaffold Project with TDD Workflow (backend for `/setup project`)

> **Entry:** `/setup project`.
> This file is the skill-delegate backend for `skills/setup/SKILL.md` — not a
> primary slash command. The old `/scaffold-project` command was removed at
> v1.1; this protocol body is permanent (v1.1 contract: protocol-retained backends).

This skill sets up a complete project structure for AI agent collaboration using the TDD.md specification workflow.

## When to Use This Skill

- Creating a new project from scratch
- Adding TDD workflow to an existing project
- Setting up AI agent collaboration structure
- Initializing project documentation and planning system

## What Gets Created

```
project/
├── .claude/
│   ├── CLAUDE.md             # Project memory pointer for Claude Code
│   ├── settings.json         # Agent permissions allowlist
│   ├── plans.md              # Master plan index
│   ├── plans/                # Individual plan files
│   │   └── .gitkeep
│   ├── context/              # Task progress tracking
│   │   └── .gitkeep
│   └── memory/
│       ├── memory.db         # Shared agent memory (SQLite mode; if sqlite3)
│       └── <roster-agent>/   # pm, tech-lead, ic5, ic4, devops, qa, ds (rv-w3-32)
├── specs/
│   ├── TDD.md                # Spec index (living behavioral specifications)
│   └── core/                 # Starter specs (SPEC-008 9-section format)
├── CONTEXT.md                # Domain glossary (ubiquitous language; empty Terms ok)
├── AGENTS.md                 # Project-specific rules
├── .gitignore                # Git ignore patterns (if needed)
└── .gitattributes            # linguist-generated for M15 built-in paths
```

## Instructions

### Soft advisory: recommend doctor (never block)

`/setup project` MUST soft-advise only (SPEC-005 / SPEC-022 M6b). Print a
recommendation; do **not** run a hard-gate and do **not** stop scaffold on doctor
FAIL.

```
Recommended: after scaffold, run /doctor (plugin surface dev-team:doctor — not
the Claude Code harness built-in /doctor) to verify install health.
```

### Step 0: Resolve project root (single-root anchor)

Resolve ONE project root and anchor **every** `.claude/` / `specs/` / `AGENTS.md` / `.gitignore` / `.gitattributes` op on it. All-or-nothing — never mix absolute and relative siblings (that splits the scaffold). Use `--show-toplevel`, **not** `--git-common-dir` (common-dir would resolve a parent worktree's shared root, not the project being created).

```bash
PROJ_ROOT=$(git rev-parse --show-toplevel 2>/dev/null || pwd)
```

If the user provided a project name and you create a new directory, `cd` into it first, then re-resolve `PROJ_ROOT`.

### Step 1: Verify and Prepare

Before creating files, check:
1. Are we in the correct directory? If user provided a project name, create that directory first, then re-resolve `PROJ_ROOT`.
2. Do any files already exist under `$PROJ_ROOT`? If so, ask user how to handle (skip/overwrite/cancel).
3. Is this a git repository? If not, ask if user wants to initialize git.

### Step 2: Create Directory Structure

```bash
PROJ_ROOT=$(git rev-parse --show-toplevel 2>/dev/null || pwd)
mkdir -p "$PROJ_ROOT/.claude/plans" "$PROJ_ROOT/.claude/context" "$PROJ_ROOT/specs" "$PROJ_ROOT/specs/core"
# Roster agents only (rv-w3-32) — never create a non-roster memory dir.
for _agent in pm tech-lead ic5 ic4 devops qa ds; do
  mkdir -p "$PROJ_ROOT/.claude/memory/$_agent"
done
touch "$PROJ_ROOT/.claude/plans/.gitkeep" "$PROJ_ROOT/.claude/context/.gitkeep"
```

If sqlite3 is available, also initialize the memory database:
```bash
PROJ_ROOT=$(git rev-parse --show-toplevel 2>/dev/null || pwd)
MEMDB="$PROJ_ROOT/.claude/memory/memory.db"
if command -v sqlite3 &>/dev/null && [ ! -f "$MEMDB" ]; then
  # Locate the dev-team plugin root (PDH). Optional CLAUDE_PLUGIN_ROOT (force path / FR #48230), else cwd only when it is the dev-team plugin itself (CDT-265), else marketplace clone (slug-free agents/pm.md), else installed cache (rank by /dev-team/<VER>/ segment, not full path; CDT-166). CDT-82: marketplace before same-version cache.
  # lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
  PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )
  SCHEMA=$(bash "$PDH/skills/plugin-dir.sh" file skills/memory-store/schema.sql)
  if [ -f "$SCHEMA" ]; then
    sqlite3 -cmd ".timeout 5000" "$MEMDB" < "$SCHEMA"
  fi
fi
```

### Step 2b: Create .claude/settings.json

Create `$PROJ_ROOT/.claude/settings.json` to enable autonomous agent operation (no permission prompts for common operations):

```json
{
  "permissions": {
    "allow": [
      "Bash(git:*)",
      "Bash(ls:*)",
      "Bash(find:*)",
      "Bash(cat:*)",
      "Bash(echo:*)",
      "Bash(mkdir:*)",
      "Bash(node:*)",
      "Bash(npm:*)",
      "Bash(npx:*)",
      "Bash(pnpm:*)",
      "Bash(yarn:*)",
      "Bash(bun:*)",
      "Bash(python:*)",
      "Bash(python3:*)",
      "Bash(pytest:*)",
      "Bash(cargo:*)",
      "Bash(go:*)",
      "Bash(make:*)",
      "Bash(gh:*)",
      "Bash(_gc=*)",
      "Bash(MROOT=*)",
      "Bash(WTROOT=*)",
      "Bash(AGENT_*)",
      "Bash(cd:*)",
      "Bash(test:*)",
      "Bash([ :*)",
      "Bash(if :*)",
      "Bash(for :*)",
      "Bash({:*)",
      "Bash(head:*)",
      "Bash(tail:*)",
      "Bash(wc:*)",
      "Bash(sort:*)",
      "Bash(grep:*)",
      "Bash(rg:*)",
      "Bash(sed -n:*)",
      "Bash(touch:*)",
      "Bash(cp:*)",
      "Bash(mv:*)",
      "Bash(tree:*)",
      "Bash(stat:*)",
      "Bash(sqlite3:*)",
      "Bash(curl:*)"
    ],
    "defaultMode": "acceptEdits"
  }
}
```

`defaultMode: "acceptEdits"` auto-approves all Read/Write/Edit operations. The Bash allow list covers common dev tools plus agent bootstrap patterns (variable assignments, compound commands, shell control flow). Customize to add/remove commands for your stack.

> **Note**: `curl` is allowed (memory-extension downloads and remote-embedding endpoints need it). This is the curated allowlist for interactive/solo use. `rm` and `wget` are intentionally excluded, so they fall through to the host's default ask — but the list is not "safe": it also allows mutating commands (`mv`, `sed -i`-class edits via `sed -n` reads only, `git:*` including push/reset, `python3`/`node` arbitrary code). Treat the allowlist as a throughput default, not a safety boundary. (Orchestration mode via `/setup orchestration` instead grants the **matrix allow set** — `Bash(*)` + Read/Write/Edit/Glob/Grep/Agent/Task — under `auto` with sandbox + `autoAllowBashIfSandboxed` — shipped winner Cell D. The OS sandbox is the boundary. See `docs/internal/permission-posture-matrix.md`.)

### Step 3: Create .claude/CLAUDE.md

Create `$PROJ_ROOT/.claude/CLAUDE.md` with the project memory pointer so agents use the shared per-agent memory convention (rv-w3-32: roster agents only):

```markdown
# Project Memory

Team agents persist memory per agent under `$MROOT/.claude/memory/<agent>/`.
The roster agents are: `pm`, `tech-lead`, `ic5`, `ic4`, `devops`, `qa`, `ds`.
Do not create memory directories for names outside this roster.

At session start:
1. Resolve the shared root: `_gc=$(git rev-parse --git-common-dir 2>/dev/null) && MROOT=$(cd "$(dirname "$_gc")" && pwd) || MROOT=$(pwd)`
2. Load memory in order: `directives.md` → memory → context. For memory: if `command -v sqlite3` succeeds AND `$MROOT/.claude/memory/memory.db` exists, use SQLite mode (tiered `memories` table, `archived=FALSE`); otherwise read `$MROOT/.claude/memory/<agent>/{cortex,memory,lessons}.md`
3. Context is always a file: `$WTROOT/.claude/memory/<agent>/context.md` (per-worktree, never migrated to the DB)

Write back at end of task.

This file is shared across all git worktrees since they share the same `.git` common directory.
```

Replace nothing — the template above is final.

### Step 4: Create plans.md

Create `$PROJ_ROOT/.claude/plans.md` with this content:

```markdown
# Master Plan Index

**Purpose**: Quick reference for all planning documents and specifications in this project.

**Last Updated**: <TODAY'S DATE>

---

## Active Specifications

### [TDD Specifications](specs/TDD.md)
**Status**: ✅ BASELINE
**Purpose**: Living behavioral specifications that MUST be maintained across all changes
**Specs**: 3 starter specifications (customize as needed)
**Usage**: Read BEFORE making any code changes. Update DURING planning. Verify AFTER implementation.

---

## Active Plans

_No active plans yet. Create your first plan in `.claude/plans/<YYYY-MM-DD>-title.md`_

---

## Completed Plans (Recent)

_Plans completed in the last 2 weeks will appear here_

---

## Archived Plans

_Plans older than 2 weeks. See `plans/archive/` for detailed documentation._

---

## Quick Reference

| When | Action |
|------|--------|
| **Start new task** | 1. Check `AGENTS.md` for project rules<br>2. Read `./specs/TDD.md` for current behaviors<br>3. Check `.claude/plans.md` for existing work<br>4. Create new `<YYYY-MM-DD>-title.md` plan |
| **Before coding** | 1. Read `./specs/TDD.md`<br>2. Draft new specs if adding features<br>3. Get user approval on spec changes |
| **After changes** | 1. Verify affected specs still pass<br>2. Update TDD.md version history<br>3. Mark specs as ✅/❌ |
| **Before commit** | ⚠️ **CRITICAL**: Check and update `specs/` (process plans stay local — never commit) |
| **Task complete** | 1. Verify all specs pass<br>2. Update status in `.claude/plans.md` to [COMPLETED] (local only) |

---

## Notes

- Plans use date-based naming: `YYYY-MM-DD-descriptive-title.md`
- Archive completed plans older than 2 weeks
- Update this index when creating/completing plans
- Plans/backlog under `.claude/` are process trackers — local write-through only; never commit
```

### Step 5: Create TDD.md


Create `$PROJ_ROOT/specs/TDD.md` with starter specifications. The outer fence
below uses four backticks so the inner ``` tree fences stay inside the copied
template (CDT-297 [10 scaffold-fences]):

````markdown
# TDD Specifications - <PROJECT NAME>

**Last Updated**: <TODAY'S DATE>
**Version**: 1.0.0
**Status**: ✅ BASELINE

---

## Purpose

This file contains living behavioral specifications that define how the application MUST behave. These specifications:
- Prevent regressions when adding new features
- Guide AI agents in understanding current functionality
- Serve as acceptance criteria for changes
- Evolve with the project (living documentation)

**Workflow**: Read BEFORE coding → Update DURING planning → Verify AFTER implementation

---

## Spec Index

Each row has a spec file under `specs/` in the SPEC-008 format. Verify each
file with `skills/spec-tooling/check-format.sh`.

| ID | Title | Status | File |
|----|-------|--------|------|
| SPEC-001 | <First Core Behavior> | DRAFT | specs/core/SPEC-001-<kebab-title>.md |
| SPEC-002 | <Second Core Behavior> | DRAFT | specs/core/SPEC-002-<kebab-title>.md |
| SPEC-003 | <State That Must Persist> | DRAFT | specs/core/SPEC-003-<kebab-title>.md |

<!-- Verify status (✅ PASS / ❌ FAIL / ⚠️) is reported by /spec check, not stored here -->

---

## Starter Spec Files

The three starter specs live as separate SPEC-008 files under `specs/core/`
(one per Spec Index row, created in Step 5a) — each verifiable with
`skills/spec-tooling/check-format.sh`.

---

## Cross-Cutting Concerns

### Performance Requirements
- Primary workflow: < 5 seconds
- Interactive operations: < 100ms overhead
- Memory usage: Reasonable for application type
- No resource leaks over extended usage

### Safety & Error Handling
- No crashes under normal operation
- Graceful degradation when errors occur
- User-friendly error messages
- Data integrity maintained

### Compatibility
- Runs on target platform(s)
- Compatible with specified dependencies

---

## Testing Protocol

### Before Implementation
1. Read all existing specs to understand current behavior
2. Draft new specs for planned features
3. Get user approval on new specs

### After Implementation
1. Verify the affected spec files manually
2. Record the result as a validation claim with evidence in each spec
3. Update the Spec Index row and the spec's Version History

### Spec Status Meanings
- ✅ **PASS**: Verified working as specified
- ❌ **FAIL**: Broken, needs immediate fix
- ⚠️ **UNDER REVIEW**: Being modified with user approval
- 🚧 **NEW**: Recently added, needs initial verification
- 🔄 **CHANGED**: User approved breaking change

---

## Version History

### v1.0.0 - <TODAY'S DATE>
- Initial specification baseline
- Added SPEC-001: <First Core Behavior>
- Added SPEC-002: <Second Core Behavior>
- Added SPEC-003: <State That Must Persist>

---

## Instructions for AI Agents

### When Adding Features
1. Read the Spec Index and the affected spec files first to understand what must NOT break
2. Add a new `specs/<category>/SPEC-NNN-<kebab-title>.md` spec file in the SPEC-008 9-section format
3. Add a Spec Index row for the new file
4. Get user approval before implementing
5. Implement the feature
6. Verify both new and existing specs pass
7. Update the new spec's Version History

### When Fixing Bugs
1. Identify which spec file(s) are failing
2. Fix the code to make the spec pass
3. Verify the fix does not break other specs
4. Update the affected spec's Version History

### When Breaking Changes are Required
1. Mark affected spec(s) as ⚠️ UNDER REVIEW
2. Explain to user WHY change must break existing behavior
3. Get explicit approval
4. Update spec with 🔄 CHANGED status
5. Document in version history with justification

---

## Spec Layout

Spec files live under `specs/<category>/` — `core/`, `performance/`, `safety/`,
`compatibility/`, `architecture/` — and `TDD.md` is the lightweight index.
Add category directories as the spec count grows:

```
specs/
├── TDD.md                    # Main index (lightweight)
├── core/
│   ├── SPEC-001-*.md
│   └── SPEC-002-*.md
├── performance/
│   └── SPEC-010-*.md
├── safety/
│   └── SPEC-020-*.md
└── compatibility/
    └── SPEC-030-*.md
```
````

**IMPORTANT**: Replace `<PROJECT NAME>` with actual project name and `<TODAY'S DATE>` with today's date (YYYY-MM-DD format).

### Step 5a: Create the starter spec files (SPEC-008 skeleton)

Create three starter spec files under `$PROJ_ROOT/specs/core/`, one per
Spec Index row, from the canonical 9-section skeleton below (SPEC-008;
drift-gated from `skills/spec-tooling/spec-skeleton.md` — rv-w3-32). For
each file:

- `<PREFIX>-<NNN>` is `SPEC-001`, `SPEC-002`, `SPEC-003`; `<Title>` is the
  Spec Index row's title.
- Render `<STATUS>` as `DRAFT` (new specs start DRAFT) and `<CATEGORY>` as
  `core`.
- `<YYYY-MM-DD>` is today's date (YYYY-MM-DD). The filename is
  `<ID>-<kebab-case-title>.md`.
- Keep the `<…>` content placeholders — the user replaces them with real
  requirements.
- DO NOT copy the `<!-- include: … -->` / `<!-- /include -->` marker lines
  into the produced spec files — they are build-time directives only.

Each generated file MUST pass `skills/spec-tooling/check-format.sh`.

<!-- include: skills/spec-tooling/spec-skeleton.md agent=spec -->
```markdown
# <PREFIX>-<NNN>: <Title>

**Status**: <STATUS>
**Category**: <CATEGORY>
**Created**: <YYYY-MM-DD>

## Overview

<One paragraph: what behavior this spec governs and why it exists.>

## MUST

- MUST <one concrete, testable requirement>

## Test

- <one concrete check verifying a MUST requirement above>

## Validation

- <one validation claim, with its evidence: test run, command output, or linked artifact>

## Version History

| Date | Change |
|------|--------|
| <YYYY-MM-DD> | Initial version |
```
<!-- /include -->

### Step 5b: Create CONTEXT.md (domain glossary)

Create `$PROJ_ROOT/CONTEXT.md` so the project has a committed ubiquitous-language
file agents load during `/brainstorm` and `/kickoff` (see
`skills/domain-glossary/SKILL.md`). Empty Terms table is fine until real names
crystallize.

```markdown
# Domain Glossary

Project ubiquitous language. Prefer these terms in code, specs, tickets, and
agent output. Do not reintroduce avoided aliases.

## Terms

| Term | Definition | Avoid (aliases) |
|------|------------|-----------------|
| | | |

## Decisions

- (none yet)
```

If `$PROJ_ROOT/CONTEXT.md` already exists, skip (do not overwrite).

### Step 6: Create AGENTS.md

Create `$PROJ_ROOT/AGENTS.md` with this template (four-backtick outer fence —
same inner-fence rule as Step 5):

````markdown
# <PROJECT NAME> - Agent Instructions

**Purpose**: Project-specific rules and context that override general Claude Code instructions.

**IMPORTANT**: AI agents MUST read this file before starting any work on this project.

---

## Project Overview

**Description**: [Brief description of what this project does]

**Status**: [Development stage: Prototype, Alpha, Beta, Production]

**Goal**: [Primary goal or purpose of the project]

---

## Technology Stack

**Language**: [Primary language, e.g., Go, TypeScript, Python]

**Framework**: [Main framework if applicable]

**Key Dependencies**:
- [Dependency 1] - [Purpose]
- [Dependency 2] - [Purpose]

**Build System**: [How to build, e.g., go build, npm run build]

**Testing**: [How to run tests, e.g., go test ./..., npm test]

---

## Critical Rules

### DO
- ✅ [Rule 1, e.g., "Use functional components in React"]
- ✅ [Rule 2, e.g., "Always use context.Context for cancellation"]
- ✅ [Rule 3, e.g., "Write thread-safe code with proper locking"]

### DO NOT
- ❌ [Rule 1, e.g., "DO NOT USE PYTHON (this is a Go project)"]
- ❌ [Rule 2, e.g., "Never commit directly to main branch"]
- ❌ [Rule 3, e.g., "Don't add dependencies without discussing first"]

---

## Known Issues

### Issue 1: [Brief Title]
**Problem**: [Description]
**Workaround**: [How to work around it]
**Status**: [Known limitation, planning to fix, etc.]

---

## Architecture Notes

**Project Structure**:
```
project/
├── [directory] - [Purpose]
├── [directory] - [Purpose]
└── [directory] - [Purpose]
```

**Key Files**:
- `[file.ext]` - [What it does]

**Patterns Used**:
- [Pattern 1, e.g., "Repository pattern for data access"]

---

## Development Guidelines

### Code Style
- [Style rule 1]
- [Style rule 2]

### Testing Strategy
- [Testing approach]
- [Coverage goals]

### Performance Considerations
- [Performance concern 1]

---

## Domain language

If `CONTEXT.md` (or `docs/domain/CONTEXT.md`) exists, use its **Term** column as
canonical names. Do not reintroduce listed aliases in code or specs.

## Before Making Changes

1. ✅ Read `./specs/TDD.md` to understand current behavior
2. ✅ Read `CONTEXT.md` if present (domain glossary)
3. ✅ Check `.claude/plans.md` for existing work
4. ✅ Review this file for project-specific constraints
5. ✅ Plan changes and get user approval
6. ✅ Verify specs after implementation

---

## Commit Guidelines

- Write clear, descriptive commit messages
- Include `Co-Authored-By: Claude <model> <noreply@anthropic.com>`
  - **Honest identity** — replace `<model>` with the agent/model actually performing this commit. Do **not** hardcode Claude/Anthropic when the agent is something else (e.g. Grok, Codex, a human). Examples:
    - `Co-Authored-By: Grok <noreply@x.ai>`
    - `Co-Authored-By: Claude <your model's name, as your environment reports it> <noreply@anthropic.com>`
- Always update `specs/` if behavior changes
- Update `.claude/plans.md` / backlog on disk when completing work — **never**
  stage process trackers (`.claude/plans*`, `.claude/backlog*`) into product commits

---

## Adversarial fleet degradation

On rate-limit or any unusable spawn of council/refuter/review investigators
(or prosecutor/advocate/judge): the **orchestrator** self-verifies with real
tools. Report marker (exact): `self-verified — refuters unavailable`.
**Never ship on implementer self-validation.** Council and `/review-and-commit`
implement the report path; workflows (incl. future `/debug ticket`) reuse the
same marker + actor rule.
````

**IMPORTANT**: Tell user to fill in the placeholder sections with actual project details.

### Step 7: Update or Create .gitignore

If `$PROJ_ROOT/.gitignore` doesn't exist, create it with:

```gitignore
# Claude Code — AI agent process state (never commit as product delivery)
.claude/*
.claude/memory/*
# Committable memory seed pack (SPEC-024) ships with the repo
!.claude/memory/
!.claude/memory/seed/
!.claude/memory/seed/**

# Specs are in ./specs/ (NOT in .claude/), committed normally
```

If `$PROJ_ROOT/.gitignore` already exists, ask user if they want to append these patterns.

### Step 7b: Seed .gitattributes (SPEC-033 M15)

`/setup project` MUST seed `$PROJ_ROOT/.gitattributes` with `linguist-generated` markers for the M15 built-in paths (same set as `skills/autopilot/loc-exclude.sh` arm 2 — cite; do not extend). Create the file if absent. If present, append **missing** markers only. Never rewrite existing lines. Never clobber other attributes.

This step is independent of Step 1 skip/overwrite. Always run it. Re-run MUST seed without overwriting `AGENTS.md` or other scaffold files. Do **not** add `*.pb.go` or `*_gen.*` (AC6: project-specific codegen is opt-in attrs).

```bash
PROJ_ROOT=$(git rev-parse --show-toplevel 2>/dev/null || pwd)
ATTR="$PROJ_ROOT/.gitattributes"

# Create if absent. If present, append missing markers only.
touch "$ATTR"
if [ -s "$ATTR" ]; then
  last=$(tail -c 1 "$ATTR" 2>/dev/null || true)
  [ -z "$last" ] || [ "$last" = $'\n' ] || printf '\n' >> "$ATTR"
fi

# M15 built-in lockfile / snap / vendored-prefix globs. One path per line.
# Helper (arm 2) is the mechanical list; this seed marks the same paths
# linguist-generated so arm 1 agrees. Do NOT add *.pb.go / *_gen.* (AC6).
while IFS= read -r path; do
  [ -n "$path" ] || continue
  if awk -v p="$path" '
    $1 ~ /^#/ { next }
    $1 == p {
      for (i = 2; i <= NF; i++)
        if ($i == "linguist-generated" || index($i, "linguist-generated=") == 1)
          found = 1
    }
    END { exit found ? 0 : 1 }
  ' "$ATTR"; then
    continue
  fi
  printf '%s linguist-generated\n' "$path" >> "$ATTR"
done <<'EOF'
package-lock.json
yarn.lock
pnpm-lock.yaml
bun.lock
bun.lockb
Cargo.lock
composer.lock
Gemfile.lock
poetry.lock
Pipfile.lock
uv.lock
flake.lock
go.sum
*.snap
vendor/**
third_party/**
node_modules/**
EOF
```

### Step 8: Summary and Next Steps

After creating all files, output:

```
✅ Project scaffolded successfully!

Created:
  📁 .claude/plans/ - Plan files directory
  📁 .claude/context/ - Progress tracking directory
  📁 .claude/memory/ - Roster agent memory dirs (pm, tech-lead, ic5, ic4, devops, qa, ds) [+ memory.db when sqlite3 is available]
  📄 .claude/settings.json - Agent autonomy settings (acceptEdits + Bash allow list)
  📄 .claude/CLAUDE.md - Project memory pointer
  📄 .claude/plans.md - Master plan index
  📄 specs/TDD.md - Spec index (living behavioral specifications)
  📁 specs/core/ - Starter specs (SPEC-001..003, SPEC-008 format)
  📄 CONTEXT.md - Domain glossary (fill Terms as names crystallize)
  📄 AGENTS.md - Project-specific rules (NEEDS CUSTOMIZATION)
  📄 .gitignore - Git ignore patterns [if created]
  📄 .gitattributes - linguist-generated markers for M15 built-in paths [created/appended]

Next steps:

1. ✏️  Edit AGENTS.md with your project details:
   - Project overview and goals
   - Technology stack
   - Critical rules (DO/DO NOT)
   - Known issues
   - Architecture notes

2. 📋 Customize the starter specs under `specs/core/` and the `specs/TDD.md` index:
   - Replace each starter spec's `<…>` placeholders with real requirements
   - Add new spec files under `specs/<category>/` plus a `specs/TDD.md` index row
   - Update the project name in the `specs/TDD.md` header

3. 🎯 Create your first plan (optional):
   - .claude/plans/<YYYY-MM-DD>-initial-setup.md
   - Add entry to .claude/plans.md

4. 📝 Commit the scaffold (product files only — not process trackers):
   - git add specs/ AGENTS.md CONTEXT.md .gitattributes
   - git commit -m "Initial project scaffold with TDD workflow

Co-Authored-By: Claude <model> <noreply@anthropic.com>"
   # Do NOT git add .claude/plans* or .claude/backlog* (local write-through only)

💡 Tip: AGENTS.md and specs/TDD.md are the two files every session reads first
💡 The 3 starter specs are examples - customize them for your project!
```

When emitting this, replace `<model>` with the agent/model actually performing this commit. Do **not** hardcode Claude/Anthropic when the agent is something else (e.g. Grok, Codex, a human). Examples:
- `Co-Authored-By: Grok <noreply@x.ai>`
- `Co-Authored-By: Claude <your model's name, as your environment reports it> <noreply@anthropic.com>`

## Error Handling

### If files already exist:
1. List which files exist
2. Ask user: "[1] Skip existing files (recommended), [2] Overwrite all, [3] Cancel"
3. Proceed based on choice
4. `.gitattributes` is **not** in that overwrite choice: always append missing M15 markers only (Step 7b). Never clobber other attributes. Re-run MUST NOT overwrite `AGENTS.md` as part of the seed.

### If not in a suitable directory:
1. Ask user: "No project directory detected. Create new directory? [name]"
2. If yes, create directory and change into it
3. Then proceed with scaffold

## Important Notes

- Replace ALL placeholder text (e.g., `<PROJECT NAME>`, `<TODAY'S DATE>`)
- Use today's actual date in YYYY-MM-DD format
- AGENTS.md is a template - user MUST customize it
- The 3 starter specs are examples - they should be replaced with actual project requirements
- Don't overwrite existing files without user confirmation
- If .gitignore exists, append patterns carefully (don't duplicate)
- Seed `.gitattributes` append-missing (create if absent). Never clobber other attributes. Re-run does not overwrite `AGENTS.md`. Do not add `*.pb.go` / `*_gen.*` (AC6)

## Files Created Checklist

Before completing, verify (all under `$PROJ_ROOT`):
- [ ] $PROJ_ROOT/.claude/plans/ directory exists
- [ ] $PROJ_ROOT/.claude/context/ directory exists
- [ ] $PROJ_ROOT/.claude/memory/<roster-agent>/ directories exist (pm, tech-lead, ic5, ic4, devops, qa, ds — rv-w3-32: no non-roster dir)
- [ ] $PROJ_ROOT/.claude/settings.json created with defaultMode and Bash allow list
- [ ] $PROJ_ROOT/.claude/CLAUDE.md created with project memory pointer
- [ ] $PROJ_ROOT/.claude/plans.md created
- [ ] $PROJ_ROOT/specs/ directory exists
- [ ] $PROJ_ROOT/specs/TDD.md created (spec index)
- [ ] $PROJ_ROOT/specs/core/ starter specs created (SPEC-001..003) and each passes skills/spec-tooling/check-format.sh (rv-w3-32)
- [ ] $PROJ_ROOT/CONTEXT.md created (domain glossary template; skip if already present)
- [ ] $PROJ_ROOT/AGENTS.md created
- [ ] $PROJ_ROOT/.gitattributes created or missing M15 linguist-generated markers appended (never clobber other attributes)
- [ ] $PROJ_ROOT/.gitignore created or updated (if needed)
- [ ] .gitkeep files in empty directories
- [ ] All placeholders replaced with actual values
- [ ] User notified to customize AGENTS.md
- [ ] No op mixed relative/cwd paths with `$PROJ_ROOT` (single-root all-or-nothing)
