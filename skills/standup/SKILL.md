---
name: standup
description: >
  Internal protocol for /status standup — agent-team task snapshot (TaskList +
  file-store reconcile). Not a user entry; invoke via /status standup.
user-invocable: false
---

# Standup (backend for `/status standup`)

> **Entry:** `/status standup [TICKET-ID]` (also bare `/status` sequence).
> This file is the skill-delegate backend for `skills/status/SKILL.md` — not a
> primary slash command. The old `/standup` command was removed at v1.1; this
> protocol body is permanent (v1.1 contract: protocol-retained backends).

Get an instant status snapshot of active agent team work. Reads the task system and each
agent's working memory to surface blockers, stale work, and next actions — without
interrupting agents mid-task.

## Arguments

- `/status standup` — show all active tasks across all tickets
- `/status standup <TICKET-ID>` — filter to tasks for a specific ticket (e.g. `POC-123`)

---

## Step 0: Resolve project root

```bash
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
WTROOT=$(git rev-parse --show-toplevel 2>/dev/null || pwd)
# Locate the dev-team plugin root (PDH). Optional CLAUDE_PLUGIN_ROOT (force path / FR #48230), else cwd only when it is the dev-team plugin itself (CDT-265), else marketplace clone (slug-free agents/pm.md), else installed cache (rank by /dev-team/<VER>/ segment, not full path; CDT-166). CDT-82: marketplace before same-version cache.
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )
printf 'PDH=%s\n' "$PDH" >&2
```

`dag-lib.sh` ships in the plugin, not the user's repo, so it is resolved through
`bash "$PDH/skills/plugin-dir.sh" file skills/orchestrate/dag-lib.sh`. Each SKILL
bash block runs as a fresh shell, so Step 4 re-emits this stanza.

---

## Step 1: Read task state

**Tracker plane (CDT-646 — SPEC-009 § Linear sync is opt-in):** the open-work set
is the local store. Read backlog items from `$MROOT/.claude/backlog.md` +
`$MROOT/.claude/backlog/` (the `skills/backlog/sweep.sh merge-open` verb with no
`--linear-json` is the offline open set, `IN_PROGRESS` included). MUST NOT issue
a Linear MCP call: standup is a read of local state, in every project, gate
`on` or `off`.

Read both views of task state and reconcile them:

1. Call `TaskList` for the in-session view.
2. Read `.claude/tasks/*.json` for the file-store view (the source of
   truth that survives compaction):
   ```bash
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
   if command -v jq >/dev/null 2>&1; then
     while IFS= read -r f; do
       [ -f "$f" ] || continue
       jq -r '[.task_id, .status, .subject // ""] | @tsv' "$f"
     done < <(find "$MROOT/.claude/tasks" -maxdepth 1 -name '*.json' -type f 2>/dev/null)
   else
     echo "jq not found — install jq (see /doctor deps.jq) for the task table; the TaskList view is still authoritative here."
   fi
   ```

If a TICKET-ID was provided, filter to tasks whose subject contains that ID.
If no tasks are found in either view: print
`No active tasks found. Run /kickoff <TICKET-ID> to create a task graph.`
and stop (the same single wording as Error Handling).

Group tasks by status:
- `pending` — not yet claimed
- `in_progress` — claimed, actively being worked
- `completed` — done
- `blocked` — explicitly marked blocked

When TaskList and the file store disagree on a task's status, prefer
the file store (TaskList can stale out across `/clear` and across
async-spawned agents whose completion never closed the parent's
TaskList row).

---

## Step 2: Read agent context files

For each task with status `in_progress`, read the owning agent's context file
from the **task's** worktree (orchestrate Step 3 creates `.worktrees/<slug>`
with the ticket id embedded in the slug), falling back to the caller's
worktree:

```bash
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
WTROOT=$(git rev-parse --show-toplevel 2>/dev/null || pwd)
# Prefer the ticket's worktree over the caller's tree (slug embeds the ticket id).
TASK_WT=""
if [ -d "$MROOT/.worktrees" ]; then
  TASK_WT=$(find "$MROOT/.worktrees" -mindepth 1 -maxdepth 1 -type d \
    -name "*$(printf '%s' '<TICKET-ID>' | tr '[:upper:]' '[:lower:]')*" 2>/dev/null | head -1)
fi
CTX_ROOT="${TASK_WT:-$WTROOT}"
cat "$CTX_ROOT/.claude/memory/<owner>/context.md" 2>/dev/null
```

If no context file exists for an agent, note: `(no context.md — agent hasn't written progress yet)`.

Also check for recent commits touching the ticket:

```bash
# Commits are authored by the user, not the agent — grep the ticket id
# (Co-Authored-By trailers carry the agent name if you need attribution).
git log --oneline --since="2 hours ago" --grep="<TICKET-ID>" 2>/dev/null | head -5
```

---

## Step 3: Assess staleness

For each `in_progress` task, determine if it looks stale:

**Stale indicators** (any one → flag as STALE):
- context.md was not updated in the last 30 minutes (check file mtime if possible)
- No commits touching the ticket in the last hour (`git log --grep "<TICKET-ID>"` —
  never `--author="<agent-name>"`: the user authors the commits, so an author
  filter would flag every task STALE)
- context.md says "blocked" or "waiting" without a corresponding SendMessage to Tech Lead
- Task has been `in_progress` since before the last completed task finished

Flag stale tasks with `⚠️ STALE` in the output.

**Probably-completed-but-unmarked detection.** Async-spawned agents
finish in their own sandbox session, so their `TaskUpdate(completed)`
never reaches the orchestrator. Their TaskList row stays
`in_progress` indefinitely while the work is actually done. The file
store stays the source of truth (Step 1): a task whose
`.claude/tasks/<id>.json` says `completed` is reported as Completed —
never as `🟡 LIKELY-DONE`. Flag `🟡 LIKELY-DONE` (separate from STALE)
only when ALL of:

- Status is `in_progress` in **both** views AND
- Owner has no live agent process (no recent context.md write, no
  recent ticket commits) AND
- An expected-output marker exists — the agent has commits
  referencing the ticket within the last 2 hours but no activity
  since.

Surface these in a dedicated section — they need an orchestrator
`TaskUpdate(<id>, completed)` to close the loop and unblock dependent
tasks.

---

## Step 4: Identify ready-to-claim tasks

For each `pending` task, compute readiness from the task store:

```bash
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
DAG_LIB=$(bash "$PDH/skills/plugin-dir.sh" file skills/orchestrate/dag-lib.sh)
READY_TASKS=$(bash "$DAG_LIB" ready-set)
```

- A task is **READY** when its `task_id` appears in the output of `dag-lib.sh ready-set`.
- A task is **WAITING** when it is `pending` but NOT in the ready-set.

For each WAITING task, show the dependency chain by reading its task file:

```bash
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
TASK_FILE="$MROOT/.claude/tasks/<task_id>.json"
DEP_IDS=$(jq -r '.depends_on // [] | .[]' "$TASK_FILE" 2>/dev/null)
```

For each `dep_id` in `depends_on` (reuse `$DAG_LIB`, or re-resolve if running
this block fresh):
```bash
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
DAG_LIB=$(bash "$PDH/skills/plugin-dir.sh" file skills/orchestrate/dag-lib.sh)
STATUS=$(bash "$DAG_LIB" status-of "$dep_id")
```
- Show: `WAITING on: <dep_id> (<STATUS>)`
- If the dep's task file is missing: show `WAITING on: <dep_id> (file missing)`

Use the guarded form when reading `.depends_on` (jq may be absent; `TASK_FILE`
is `$MROOT/.claude/tasks/<task_id>.json` from the block above):

```bash
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
TASK_FILE="$MROOT/.claude/tasks/<task_id>.json"
if command -v jq >/dev/null 2>&1; then
  jq -r '.depends_on // [] | .[]' "$TASK_FILE" 2>/dev/null
else
  echo "jq not found — cannot read depends_on for $TASK_FILE"
fi
```

---

## Step 5: Print standup report

```
Standup — <TICKET-ID or "all tickets"> — <current time>

─── In Progress ──────────────────────────────────────────────────────
  id:<N>  [ic4]             Task 1 — cache layer (GetAllForFolder)
          Last: "Wrote 3 tests, implementing GetAllForFolder now"
          Commits: feat: POC-123 — add CachedAnalysis struct (14 min ago)
          Status: ✅ on track

  id:<N>  [ic5]             Task 2 — export package (Exporter+impls)
          Last: "Defined Exporter interface, sent to @ic4 and @qa. Writing CSV next."
          Commits: none yet
          Status: ⚠️ STALE — no commits in 45 min, check context

─── Pending (ready to claim) ─────────────────────────────────────────
  id:<N>  [unassigned]  Task 4 — QA acceptance tests
          Note: "Start after IC5 defines interface" — interface defined ✅ READY

─── Pending (blocked) ────────────────────────────────────────────────
  id:<N>  [unassigned]  Task 3 — UI wiring
          Waiting on: Task 1 (in_progress), Task 2 (in_progress)

─── Completed ────────────────────────────────────────────────────────
  id:<N>  [ic4]   Task 0 — spec review    ✓

─── Summary ──────────────────────────────────────────────────────────
  In progress: 2   |   Ready to claim: 1   |   Blocked: 1   |   Done: 1

─── Suggested actions ────────────────────────────────────────────────
  ⚠️  ic5 Task 2 looks stale — check .claude/memory/ic5/context.md or SendMessage to @ic5
  🟡 Task 5 likely-done — orchestrator should TaskUpdate id:5 → completed
  ✅  Task 4 is ready — @qa can claim via TaskUpdate now
  ⏳  Task 3 unblocks when Tasks 1+2 complete — Tech Lead should monitor
```

Omit any section that has no tasks.

---

## Step 5.5: Epic rollup (SPEC-025 / M10)

When any epic under `$MROOT/.claude/epics/` has non-completed children, surface
an epic section sourced from `state.json` via `epic-lib.sh` (not prose). Omit
the entire section when rollup is empty.

```bash
_gc=$(git rev-parse --git-common-dir 2>/dev/null) \
  && MROOT=$(cd "$(dirname "$_gc")" && pwd) \
  || MROOT=$(pwd)
PDH="${PDH:-$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )}"
ROLLUP=""
if [ -n "$PDH" ] && [ "$PDH" != "<PDH>" ]; then
  EPIC_LIB=$(bash "$PDH/skills/plugin-dir.sh" file skills/epic/epic-lib.sh 2>/dev/null || true)
  if [ -n "$EPIC_LIB" ] && [ -f "$EPIC_LIB" ]; then
    ROLLUP=$(bash "$EPIC_LIB" rollup 2>/dev/null || true)
  fi
fi
```

If `$ROLLUP` is non-empty, print:

```
─── Epics ────────────────────────────────────────────────────────────
  <epic_id>  <title>  mode:<execution_mode>
    pending:N  in_progress:N  completed:N  blocked:N  / total:N
    ready: <id>, <id>, …
    waves: Wave 1: … → Wave 2: …
```

Each stdout line from `rollup` is one JSON object — pretty-print with `jq` when
available. Counts and ready set come only from that JSON (`state.json`), never
from free-text memory.

---

## Step 6: Escalation check

After the report, check if any escalation is warranted:

**Recommend escalation to Tech Lead when:**
- Any task is STALE with no recent SendMessage to Tech Lead
- Two or more tasks are blocked waiting on the same dependency
- A completed task's output hasn't been consumed by the downstream task after 30+ min

If escalation is needed, add at the bottom:

```
─── Escalation needed ────────────────────────────────────────────────
  Recommend: SendMessage to @tech-lead — ic5 Task 2 stale, may need unblocking
```

Do NOT send the message automatically — surface it for the engineer to decide.

---

## Error Handling

- **No tasks at all**: `No active tasks found. Run /kickoff <TICKET-ID> to create a task graph.` (the one wording — matches Step 1)
- **TaskList unavailable** (orchestration not initialized): `Agent Teams not initialized. Run /setup orchestration first.`
- **context.md missing for in_progress agent**: note it but don't fail — the agent may not have written it yet
- **Git log unavailable** (not in a git repo): skip commit staleness check, rely on context.md mtime only
