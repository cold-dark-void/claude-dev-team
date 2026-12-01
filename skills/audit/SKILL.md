---
name: audit
description: >
  Context audit of the instruction stack (CLAUDE.md, AGENTS.md, directives)
  plus skill-size WARN. Bare is read-only. Apply is approve-then-apply on
  instruction-stack files only (SPEC-035). Dual-host: Claude + Grok.
argument-hint: "[apply <id|batch> --from-json FILE | --from-session <id>] [--json] [--judgment] [--yes]"
---

# audit

Read-only inventory of the instruction stack and skill-size WARNs.
Approve-then-apply is opt-in and gated on mechanical evidence.

Governing spec: `specs/core/SPEC-035-context-audit.md`.

Size gate: WARN above 30KB (30720 bytes). Above 40KB (40960 bytes) is FAIL
(must-split) unless the skill name is listed in `skills/audit/skill-size-waivers.txt`
(then WARN until a split lands). Apply does not rewrite `skills/**`.
This SKILL.md MUST stay under the cap — put mechanics in `*.sh` / `apply.py`.

## Arguments

Arguments arrive as the text trailing the invocation; treat everything after the
command name as the user's arguments.

| Args | Action |
|------|--------|
| _(none)_ | Read-only inventory + skill-size WARN |
| `--json` | JSON document on stdout |
| `apply <id\|batch> --from-json FILE` | Approve-then-apply; instruction-stack files only |
| `--judgment` | Allow class=judgment in apply |
| `--yes` | Required confirm before a write under `~/.claude` or `~/.grok`. There is no TTY prompt. |
| `--from-session <id>` | Locate via `skills/transcript-parse` only, then inventory |
| `-h` / `--help` | Usage |

## CLI

```
bash skills/audit/audit.sh [inventory] [--json]
bash skills/audit/audit.sh apply <id|batch> --from-json FILE [--judgment] [--yes]
bash skills/audit/audit.sh --from-session <id>
```

`--from-session` calls `skills/transcript-parse/hosts.py` locate only.

## Step 1: Resolve audit.sh and invoke (pass-through flags)

```bash
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )
printf 'PDH=%s\n' "$PDH" >&2
AUDIT_SH=$(bash "$PDH/skills/plugin-dir.sh" file skills/audit/audit.sh)

if [ -z "$AUDIT_SH" ] || [ ! -f "$AUDIT_SH" ]; then
  echo "error: skills/audit/audit.sh not found in the installed plugin" >&2
  exit 1
fi
# The user's arguments arrive as the text trailing this skill's invocation.
# Copy them verbatim into the quoted heredoc body (skill-lint C9): a Bash-tool
# fence is a fresh shell with no positional arguments.
read_args() {
  cat <<'__A__'
<user-arguments>
__A__
}
ARGS=$(read_args)
set -f; set -- $ARGS; set +f
bash "$AUDIT_SH" "$@"
```

## Step 2: Present output

Print the script's stdout as-is. Do not rewrite skill files from this Surface.

## Hard walls

- Bare inventory: zero writes (scratch under `$TMPDIR` only)
- Apply: `CLAUDE.md` / `AGENTS.md` / `directives.md` only
- MUST NOT rewrite `skills/**` or plugin Surface files (those are PRs)
- Extra confirm is `--yes` only. There is no TTY prompt. A write under `~/.claude` or `~/.grok` without `--yes` is refused.
- class `judgment` requires `--judgment`; `plugin-surface` / `handoff` never apply
- Mechanical evidence: two cited passages + counts + (mtime/tag or spec quote)
- Dual-host: Claude + Grok walk-up; Grok also `~/.grok/AGENTS.md` + `~/.claude/CLAUDE.md`
- `--from-session --json`: locate line on stderr; stdout is one JSON document
- Scope: user-global + current project (parents → project). No `--all` repos
- `/doctor` stays install health — pointer only

## Agent steps

1. Resolve `skills/audit/audit.sh` via `plugin-dir.sh`; run with user args.
2. Present inventory (layers, top skills, findings). Do not write.
3. On apply: build finding JSON (evidence, impact, action, confidence, layer, class), then `audit.sh apply`.
4. Never invent apply actions for plugin-surface or handoff (open a PR).
