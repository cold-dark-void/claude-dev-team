---
name: afk
description: Alias of /away — toggle the Telegram intercom Away mode; intercom becomes the primary channel immediately; main UI still mirrors. Same state as /away.
argument-hint: "[on|off|status]"
---

# /afk

Alias of `/away`. Toggles the Telegram intercom Away mode by calling the
intercom CLI (verb `away` — `/afk` delegates). When away is on, the intercom
becomes the primary channel immediately; the main UI still mirrors messages.
`status` shows the current mode without changing it.
The user's arguments arrive as the text that trails the `/dev-team:afk`
invocation, verbatim; a bare invocation means `status`.

While away is ON, the session drains its inbox per the canonical away
pickup protocol: `skills/intercom/SKILL.md` § Away pickup protocol (CDT-568).

```bash
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )
# A Bash-tool fence has no positional arguments: read the user's text through a
# quoted heredoc, then split it with globbing off (skill-lint C9).
read_args() {
  cat <<'__A__'
<user-arguments>
__A__
}
ARGS=$(read_args)
set -f; set -- $ARGS; set +f
if [ $# -eq 0 ]; then set -- status; fi
bash "$PDH/skills/intercom/intercom.sh" away "$@"
```
