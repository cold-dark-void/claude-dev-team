---
name: docs-drift
description: |
    Deterministic, LLM-free structural docs-consistency checker (SPEC-010 D1–D10).
    Checks: cmd-index (README ## Commands ↔ user-invocable skills/<name>/SKILL.md),
    agent-roster (AGENTS.md + README ↔ agents/*.md), docs-hub (docs/commands links/orphans),
    manifest-desc (plugin.json description == marketplace plugins[].description),
    skill-ref (every skills/<name>/<file> path in skills, agents,
    AGENTS.md, and spec Covers lines exists), skill-name (SKILL.md frontmatter
    name equals the directory), docs-page-links (relative *.md hrefs in
    docs/commands/*.md resolve on disk).
    Wired by /release as Step 4.9, and also by CI
    (.github/workflows/smoke.yml, job `docs-drift`) on every push/PR to master —
    same invocation, same exit contract. Run manually via:
    bash skills/docs-drift/check-docs-drift.sh [--root DIR]
user-invocable: false
---

# docs-drift

Structural documentation drift gate — sibling of SPEC-021 skill-bash lint
(content of fenced bash) and SPEC-008 check-format (spec structure). This gate
owns index tables, roster tables, page links, and manifest description fields.

Governing spec: `specs/core/SPEC-010-code-review-release.md` (D1–D10).

## Usage

    bash skills/docs-drift/check-docs-drift.sh              # scan git toplevel
    bash skills/docs-drift/check-docs-drift.sh --root DIR   # override root

Exit codes: `0` clean (unwaived=0), `1` unwaived findings, `64` usage error.

Stdout format (one line per unwaived finding):

    <file>: [<check-id>] <message>

Trailing summary always printed:

    N findings, M waived

## Checks

| ID | Rule |
|----|------|
| `cmd-index` | Bidirectional: every README `## Commands` table row `\| \`/name\`` resolves to a user-invocable `skills/<name>/SKILL.md`, and every unflagged `skills/<name>/SKILL.md` is indexed (CDT-708 — the Surface set is the unflagged skills; no `commands/` directory backs a row). A skill that sets `user-invocable: false` is an internal engine: not indexable, and not required in the index. |
| `agent-roster` | AGENTS.md roster table ↔ `agents/*.md` (count+names both ways); every README Agents table row names a real agent; every `agents/*.md` basename appears as `` `<name>` `` in the README Agents section. |
| `docs-hub` | Every `docs/commands/*.md` link in README / `docs/README.md` resolves; every `docs/commands/*.md` file is linked from `docs/README.md` (no orphans); every user-invocable Surface has a `docs/commands/<name>.md` page. The `docs/commands/` path is kept post-CDT-708 (pages document Surfaces, whatever directory the Surface lives in). |
| `manifest-desc` | `.claude-plugin/plugin.json` `description` byte-identical to each `marketplace.json` `plugins[].description`. Version sync is NOT this check (SPEC-002). |
| `skill-ref` | Every literal `skills/<name>/<file>` path (`.md`/`.sh`/`.py`) in `skills/**/*.md` (not `fixtures/`), `agents/*.md`, `AGENTS.md`, and spec `**Covers**` lines or a `## Covers` section — prose or a bash fence — resolves to a real file. Existence-only. A `<!-- drift-ok: skill-ref -->` on the adjacent line waives one historical mention. |
| `skill-name` | `skills/<dir>/SKILL.md` frontmatter `name` equals `<dir>`. |
| `docs-page-links` | Every relative `*.md` link in `docs/commands/*.md` resolves on disk (fragment/query stripped; path only). Out of scope: `http(s)`, `mailto:`, bare `#anchor`, non-`.md`, absolute `/…`. D6 waivers apply. A `# comment` inside a fence does not end a heading section. |

## Waivers

Add `<!-- drift-ok: <check-id> -->` on the offending line or the line immediately
adjacent (above/below). Waived findings are counted in the summary — never silent.

`manifest-desc` is **unwaivable** (JSON cannot carry comments) — fix the string.

## Bite-tests

    bash skills/docs-drift/test.sh

Live inject + `cp` restore only (never `git checkout`). Asserts each check-id
produces exit 1 when drifted, and restores leave git status clean of injects.
