# Host tool map

How agent-facing tools map across hosts. Claude Code is the reference
host and is unchanged. Use this map when you run the plugin on another
host (for example omp or Grok) or when you port a workflow.

One rule: when the host lacks a tool, degrade gracefully. Print the
would-be action and continue, or halt per the gate's fail mode. Never
fabricate tool output.

| Tool | Claude Code | omp | dsh (DeepSeek Harness) | Fallback guidance |
|------|-------------|-----|------------------------|-------------------|
| `TaskCreate` / `TaskUpdate` | Native shared task list | `task` / `todo` tools | `team_task_create` / `team_task_update` (shared board, compare-and-set on `expected_revision`); `todo_write` for a local plan | Use the host task or todo tool. If the host has neither, print the task state change and continue. On dsh a claim is a CAS: read the current `revision` first (`team_task_get`), a stale revision changes nothing. |
| `SendMessage` | Peer-to-peer teammate DM and broadcast | Not available | `send_message` (named teammate targets, including `lead`) | Do not assume an addressable orchestrator. Return work as your final output; the spawn caller reads the return value. A successful send does not mean the peer has processed it. |
| `AskUserQuestion` | Interactive prompt | `ask` tool | `ask_user_question` | If the host has no ask path, print the question and halt per the gate's fail mode. Never self-answer a gate. A skipped answer is not permission: continue without it and do not ask again. |
| `CronCreate` | Durable scheduled task | Not available | `schedule_create` / `schedule_edit` (RFC 5545 subset; delivery resumes after downtime, latest missed occurrence only) | Use session-only scheduling or print the would-be cron line. `/ci-watch` documents this degrade (session-only when durable is denied). Create schedules only on explicit user request. |
| Agent teams (`TaskList`, teammates, config) | Native teams | Not available | `spawn_teammate` + `list_agents` + `team_task_list`; `subagent` for one-shot delegation | Spawn via the host subagent mechanism, or run the role inline and mark the result self-verified per the fleet-degradation rule. `inactive` on dsh means "no turn running", not "done" — re-list, never infer completion from it. |
| Batch-synchronous fleet fan-out (council waves under a Spawn concurrency cap) | Spawn a batch, await every return, then spawn the next batch | Not available | Not available — `subagent` / `spawn_teammate` start one child per call, with no batch-await primitive | Run the batches one after another in plan order. See "The Spawn concurrency cap fan-out" below; the canonical copy is `skills/council/spawn-contract.md` § Degrade path. |
| `model` param on a spawn (`Task` / `spawn_subagent`, Workflow `agent()`) | Ignored for a namespaced `dev-team:*` roster spawn — the plugin agent file's frontmatter `model:` sets the model (CDT-641) | Honoured. With no `model`, the spawn inherits the session model | No per-spawn persona field: the role rides as a brief pasted into the child prompt, and a Claude tier name is not a dsh model id. Pass a real dsh model id, or omit and inherit the session model | Pass an explicit model at every covered council/workflow spawn (SPEC-042 M2): a map-resolved role uses its Model map value, and its SPEC-003 § Tier-default alias when the map is empty; a tool-less scribe-class role pins `sonnet`. Never omit at a covered site. On a model-attributed reject, retry once with the sibling alias, never with `model` omitted (SPEC-042 M4). On dsh the tier alias is a Claude name — substitute the dsh model id from the Model map (see the runbook § Model tiers). |

## The model param on a spawn

The pin in the row above bites only where the host honours the param
(SPEC-042).

- Claude Code: a Task-path spawn of a namespaced agent (`dev-team:*`) ignores
  an explicit `model`. The plugin file's frontmatter `model:` decides. So
  passing the Tier-default alias explicitly changes nothing there, and the
  SPEC-042 M7 parity guard holds trivially on this host.
- Grok host: the param is live, and a spawn with no `model` inherits the
  session model. Every covered council/workflow spawn needs the explicit pin.
- dsh: dsh takes a model id, not a tier, and has no per-spawn persona field —
  `agents/*.md` frontmatter `model:` is carried on the served brief as
  informational `claudeModelTier` only. Pass a dsh model id where a workflow
  asks for a tier, or omit it and let the child inherit the session model.

Keep the pin on both hosts. Do not add a host probe for model validity; the
single sibling-alias retry is the whole check (SPEC-042 M4).

## The Spawn concurrency cap fan-out

A capped council run carries its batch plan in `plan.waves[]`. Each wave runs
in `batch` order: spawn the slots of batch k in one message, await every
return, then run batch k+1.

- **No batch-synchronous fan-out primitive.** Run the batches one after
  another in plan order. Keep blindness: a batch never reads a sibling
  batch's output. Set no `verification_mode` and emit no CDV-199 marker.
  Queueing is not a spawn failure. The canonical degrade path is
  `skills/council/spawn-contract.md` § Degrade path — cite it, do not restate
  it.
- **Known limit: no host-ceiling API.** A host exposes no count of the spawns
  it runs in flight, so the plugin cannot read a host maximum. `waves[]` fixes
  over-dispatch in the plan; it does not fix host queueing. A host that runs
  fewer than X spawns in flight is compliant, and a plan's X is a ceiling,
  never a floor. QA MUST NOT hard-fail a wave-plan-enforced run on an observed
  in-flight spawn count (SPEC-013 `### CDT-594` AC16).
- **Mechanical enforcement on the Grok host: the spawn tripwire (CDT-607).**
  The ceiling is enforced outside the plugin by two host files:
  `~/.grok/hooks/spawn-tripwire.json` runs
  `~/.claude/hooks/spawn-tripwire.sh` as a `PreToolUse` gate on
  `spawn_subagent`, fed by `SubagentStart` and `SubagentStop`. The gate keeps
  a per-host ledger of in-flight subagents, shared across sessions, and denies
  a spawn at 4 in flight (default cap; `SPAWN_TRIPWIRE_MAX` overrides it). It
  fails open: a broken, corrupt, or jq-less tripwire never blocks a spawn. An
  entry older than the 6h TTL is pruned on the next read, so a wedged
  subagent self-heals and releases its slot. The liveness prune (CDT-721-C2)
  runs on the same locked read: it drops a row whose parent session dir is
  absent, or whose transcript
  `$SPAWN_TRIPWIRE_SESSIONS_DIR/<enc-cwd>/<sessionId>/events.jsonl` (root
  default `~/.grok/sessions`, session-dir mtime as the fallback) is quiet past
  `SPAWN_TRIPWIRE_IDLE_SECONDS` (default 1800 s) — the cure for Chief-routed
  sessions, which never fire `SubagentStop`. Unknown liveness keeps the row
  (fail-keep), one probe runs per distinct `sessionId`, and the 6h TTL stays
  the backstop.
  The ledger row is `<start_epoch>|<sessionId>|<subagentType>[|<subagentId>]`,
  keyed by the parent session id; the 4th field is written when the
  `SubagentStart` payload names the subagent, and it does (CDT-741, captured on
  this host). The `SubagentStop` payload names the subagent, not the parent:
  `sessionId` is the subagent's own session id, `subagentId` equals it,
  `subagentType` carries the type, and the raw event name is `subagent_stop`. So
  the release path (CDT-741) matches the exact row whose 4th field equals the
  payload id; a `stop` with no matching id falls back to the oldest row of that
  `(sessionId, subagentType)` pair. A `stop` with a session id and no type, the
  Chief's path, releases every row of that session, and `--release-all` forces
  that form. A payload that names no row is a no-op. The same locked read consults the host's
  per-subagent registry
  `$SPAWN_TRIPWIRE_SESSIONS_DIR/<enc-cwd>/<sessionId>/subagents/<subagentId>/meta.json`
  (fields `subagent_type`, `status`) and drops rows of a live parent past the
  count of terminal entries of that `(session, type)` pair, so a finished
  subagent releases its slot even when no `SubagentStop` matched. The registry
  is an observed host contract, not a documented one: an absent, empty,
  unparsable, or schema-drifted registry drops nothing (fail-keep), and one scan
  runs per distinct parent. Create `$STATE_DIR/.spawn-capture` to log each raw
  `SubagentStop` payload as one line in
  `$STATE_DIR/.spawn-count.stop-events.log`; the log is size-capped by
  `SPAWN_TRIPWIRE_CAPTURE_BYTES` (default 64 KB) and capture never changes a
  decision; the captured payload field set is recorded in SPEC-013
  § `### CDT-741` AC-A. `SPAWN_TRIPWIRE_STATE_DIR` overrides the state dir, and
  `bash ~/.claude/hooks/spawn-tripwire.sh self-test` runs the suite in private
  state dirs.
  The plugin reads nothing from the ledger — the deny reason
  reaches the model only, and `waves[]` stays the plan-side fix. The config
  half runs beside it: `[subagents]` in `~/.grok/config.toml` sets
  `max_concurrent = 3` with `limit_behavior = "queue"`. The floor: bash 4 or
  later for `local -A`, and GNU `date` (`date -r <file>`) for the mtime
  probe — this Linux host only, so a future port must re-derive it.
- **dsh: no host-side enforcement.** dsh runs no Claude Code hooks, so the
  Grok tripwire has no dsh counterpart; `waves[]` is the only ceiling in play
  and the plan-side rule is the whole contract on this host.

SPEC-013 § Spawn concurrency cap owns the normative text for these points.
This map carries the per-host note only.

## Scope

- The map covers tools that gate flows and orchestrators call by name.
- The `model` spawn param is in scope for the same reason: the council
  model-pin fence (SPEC-042) depends on how each host treats it.
- The batch-synchronous fan-out is in scope for the same reason: the Spawn
  concurrency cap (SPEC-013) depends on how each host runs a batch of spawns.
- Host-specific setup lives in the host runbook: [oh-my-pi (omp)](runbooks/omp.md),
  [DeepSeek Harness (dsh)](runbooks/dsh.md) — the dsh runbook also covers where
  that host keeps its session log, which `skills/transcript-parse` reads.
- Claude Code needs no fallback; every tool above is native there.
