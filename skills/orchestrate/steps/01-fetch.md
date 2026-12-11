<!-- /orchestrate phase body. Load via SKILL.md router — current step only. -->

## Step 1: Fetch issue context

Resolve **ticket source** and a `closes:` list (persisted on the plan in Step 6).

### Tracker-plane gate (CDT-646)

Read the project's tracker plane once per run before resolving the source
(SPEC-009 § Linear sync is opt-in). One reader: `skills/backlog/linear-gate.sh`.

```bash
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
GATE=$(bash "$PDH/skills/plugin-dir.sh" file skills/backlog/linear-gate.sh)
LINEAR_SYNC=$(bash "$GATE" status --root "$MROOT")   # off (default) | on
printf 'linear_sync=%s\n' "$LINEAR_SYNC"
```

### The run's title (CDT-763-C3, run-id rule CDT-806 AC2)

Journal the title this step resolved, so every run record on the board carries
its ticket title. Set `RUN_TITLE` inside the fence below to the title the fetch
resolved: the Linear issue's title, the backlog item's H1, or the freeform
title. The intent row names the title; the outcome row closes it. An empty
`RUN_TITLE` journals nothing — the board's fallback reading covers the gap, and
a re-claim may fill an empty title, never overwrite a recorded one.

Two rules make the row land (SPEC-045 ### CDT-806 AC2):

- **The run id is `$AUTOPILOT_RUN_ID`, alone.** The host adapter exports that
  variable into the session. Never build an id from the ticket, the slug, the
  plan file, or the command line. CDT-806's own Step 1 ran this block against an
  invented `orchestrate-CDT-806-…` id, so the read leg found no run and no row
  ever landed; CDT-789 and CDT-805 failed the same way. The fence is a step-1
  block on every tier: `--tier=light` runs steps 0–12, so the fence always runs.
- **The title and the append ride one fence.** Every bash fence is a fresh
  shell, so a variable a previous fence set never reaches this block. The fence
  carries `RUN_TITLE` itself.

Every gap in the block (a missing binary, no run id in the environment, a stale
run id the run does not know, a refused append) prints one line and continues:
the step never fabricates a title and never fails for the journal's sake.

```bash
# Journal the run's ticket title (CDT-763-C3; the run-id rule is CDT-806 AC2):
# intent first, outcome after. The title and the append pair ride this ONE
# fence, and $AUTOPILOT_RUN_ID is the only run id this block reads — never a
# constructed id. Replace the RUN_TITLE value with the title this step resolved.
RUN_TITLE='<the title this fetch resolved>'
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
JCTL="$MROOT/control-plane/dist/journalctl"
if [ -z "${AUTOPILOT_RUN_ID:-}" ] || [ ! -x "$JCTL" ] || ! command -v jq >/dev/null 2>&1 ||
  [ -z "$RUN_TITLE" ] ||
  ! "$JCTL" read --run-id "$AUTOPILOT_RUN_ID" --events >/dev/null 2>&1; then
  # The read finds the run's rows: a run the journal does not know — a stale
  # AUTOPILOT_RUN_ID above them all — has no claim row to hang a title on,
  # and the engine refuses a side effect from that state.
  printf 'run title: not journaled\n'
else
  INTENT=$(jq -cn --arg title "$RUN_TITLE" \
    '{"effect":"ticket.title","intent":{"title":$title}}')
  OUT=$("$JCTL" append --run-id "$AUTOPILOT_RUN_ID" --kind side_effect \
    --payload "$INTENT" --idempotency-key "ticket.title:$AUTOPILOT_RUN_ID" 2>&1)
  RC=$?
  case "$RC" in
    0)
      SEQ=${OUT#ok }
      case "$SEQ" in
        ''|*[!0-9]*)
          printf 'run title: not journaled\n'
          ;;
        *)
          OUTCOME=$(jq -cn --argjson seq "$SEQ" \
            '{"effect":"ticket.title","intent_seq":$seq,"outcome":{"named":true}}')
          if "$JCTL" append --run-id "$AUTOPILOT_RUN_ID" --kind side_effect \
            --payload "$OUTCOME" >/dev/null 2>&1; then
            printf 'run title: journaled at seq %s\n' "$SEQ"
          else
            printf 'run title: not journaled\n'
          fi
          ;;
      esac
      ;;
    1)
      case "$OUT" in
        *"already recorded"*)
          # The key is named: the title this run recorded stands.
          printf 'run title: already journaled\n'
          ;;
        *)
          printf 'run title: not journaled\n'
          ;;
      esac
      ;;
    *)
      printf 'run title: not journaled\n'
      ;;
  esac
fi
```

- `off` (default): the local backlog store at `$MROOT/.claude/backlog/` is the
  ticket source of truth. MUST NOT issue any Linear MCP call in this step — the
  order below starts at **Backlog**. A bare `<ISSUE-ID>` with no local item is
  freeform intake, not a Linear lookup.
- `on`: Linear is a mirror you may read first (order **Linear → Backlog →
  Freeform** below), and every write stays local-first, Linear-sync-second
  through `bash "$GATE" sync --root "$MROOT" -- <bridge>`.
- Print the `linear_sync=<off|on>` line beside the Step 2 source line.

Order:

1. **Linear** — only when `LINEAR_SYNC=on` **and** Linear MCP is available (e.g.
   `get_issue`) and the ID resolves: extract title, description, ACs, priority,
   assignee, status, labels.
   Set `source=linear`. Seed `closes:` with `linear:<ISSUE-ID>`.
2. **Backlog** — else if `.claude/backlog/<ISSUE-ID>.md` exists, or
   `.claude/backlog.md` / item titles match the ID or slug: load Problem/Goal/Notes
   as issue context. Set `source=backlog`. Seed `closes:` with
   `backlog/<slug>.md` (and any additional slugs the user names).
3. **Freeform** — else ask the user to paste title, description, ACs. Set
   `source=freeform`, `closes: []`, and warn: no tracker will be closed at ship.

If `LINEAR_SYNC=on` and Linear **and** a matching backlog item both exist,
dual-write both into `closes:` (close local index at ship; Linear ticket status
per **Linear lifecycle** (`11-ship.md`) — Done only when work is on master /
wrap). With the gate `off`, `closes:` carries backlog entries only.

Print source + closes in the Step 2 summary. Store issue context for all
subsequent agent prompts.

---
