# omp host notes (oh-my-pi)

Host-specific behavior when the dev-team plugin runs under **omp** (oh-my-pi).
Evidence base: omp v18.7.0 on this box. Re-verify when omp changes.

## RPC launch contract (CDT-952)

Probe P-OMP-CDT-952-1 (omp/19.8.14, probed 2026-12-27) recorded the RPC streams
in `control-plane/hostadapter/testdata/omp-rpc-prompt-19.8.14.jsonl` and
`omp-rpc-steer-19.8.14.jsonl`. Together with the omp v18.7.0 evidence base above,
the closed probed range is **18.7.0–19.8.14**. `omp --version` prints
`omp/x.y.z` (for this probe, `omp/19.8.14`). chiefd probes that shape at omp
launch; a version outside the range, an unparseable answer, or a failed probe
still launches and journals one `host_version_unverified` repair row per run.

The RPC route emits no `{"type":"session"}` frame and `ready` names no session
id. chiefd writes `{"id":1,"type":"get_state"}` at launch; the response's
`data.sessionId` is the RPC session-id source. The headless `-p --mode json`
route keeps its `{"type":"session","id":…}` record for resume. The omp session
transcript also contains a `session` record.

Recorded 19.8.14 frame counts:

| First command | `prompt_result` | `session` | `text_delta` | `turn_end` | `agent_end` |
|---|---:|---:|---:|---:|---:|
| `prompt` | 1 | 0 | 1 | 1 | 1 |
| `steer` | 0 | 0 | 1 | 1 | 1 |

Thus the tuple (`prompt_result`/`session`/`text_delta`/`agent_end`) is
`1/0/1/1` for prompt-first and `0/0/1/1` for steer-first. `turn_end` occurs once
in each stream but is intermediate; `agent_end` is the terminal turn-end frame.
A `prompt` command starts the work premise, while a correction remains a
`steer` command. `message_update` / `assistantMessageEvent` / `text_delta`
carries the reply text. On disk, `message` records with
`message.role: "assistant"` carry the visible assistant text.

## Enable the plugin

omp loads the plugin through its built-in Claude plugin loader. The loader is
off until you enable the provider:

```bash
omp config set enabledProviders '["claude-plugins"]'
```

The setting lives in `~/.omp/agent/config.yml` under `enabledProviders`.
Without it, omp silently loads no plugin skills — you only see
`Unknown skill` errors. `/doctor` covers this as `omp.enabled_providers`
(CDT-551).

## Agent name dedup

omp dedupes agents by name, and the plugin agent wins. If an omp bundled
agent shares a name with one of ours, our agent replaces it for omp users.
This is the intended precedence, but it means our roster names are a surface:
never add a roster name that omp also bundles without documenting the
shadowing here.

## Roster overlap check (CDT-549)

Verified bundled task agents for omp v18.7.0 (`omp agents unpack` to a temp
dir, then read the `name:` frontmatter):

- `reviewer`
- `scout`
- `security-reviewer`
- `sonic`
- `task`

No name in this set matches our 13-agent roster, so v18.7.0 has no live
clash. The `debugger` clash was reported on omp because omp has bundled a
read-only debugger role in other versions; the risk stands for any omp build
that ships an agent named `debugger` (or any other roster name). When that
happens, our `debugger` (read-only root-cause investigator, spawned by
`/debug ticket` only) silently replaces omp's tool of the same name.

To re-verify:

```bash
D=$(mktemp -d "${TMPDIR:-/tmp}/omp-agents.XXXXXX") && omp agents unpack --dir="$D" >/dev/null
find "$D" -maxdepth 1 -name '*.md' -exec grep -h '^name:' {} + | sort -u
ls agents/ | sed 's/\.md$//' | sort -u
rm -rf "$D"
```

## Decision: document, do not rename (CDT-549)

Renaming `debugger` (for example to `devteam-debugger`) would remove any
future shadowing, but it is a breaking surface change for a rarely-invoked
internal agent: `/debug ticket`, specs, docs, and memory rows all carry the
name. Decision: keep the name, document the clash, and revisit only if a live
clash appears in a shipped omp version.

## Doctor coverage

- `omp.enabled_providers` — PASS/WARN on `enabledProviders` containing
  `claude-plugins`; the fix line is the `omp config set` command above.
  Print-only; doctor never writes omp config.
- `omp.marketplace` — WARN on a stale omp marketplace copy: the marketplace
  clone's `plugin.json` version is older than the highest installed
  `~/.claude/plugins/cache` copy. Fix: update the marketplace clone.

## Model resolution for subagent spawns (CDT-711)

Evidence: orchestrator probe 2026-11-30, omp 19.3.0. Routing of
model-map fence output lives in `skills/model-map/SKILL.md`
(§ omp host adaptation); the host facts:

- No `model` property on task-spawn `tasks[]` items in the advertised
  schema on omp 19.3.0. This is gated truth, not absolute: a per-call
  `model` exists in the wire shape only when `task.perCallModel` is on
  (operator-gated, default off; project settings can only lower it).
  Ungated, the per-task keys are
  `{name?, agent, task, solutionSpace, ...}`.
- `agents/*.md` frontmatter `model:` is ignored for omp subagent spawns.
  The child `session_init.resolvedModel` falls back to
  `modelRoles.default` from `~/.omp/agent/config.yml` (observed:
  `pm` / `tech-lead` children with frontmatter `model: opus` resolved to
  the session default, `model:null`).
- `task.agentModelOverrides` (record `{agent: model-string}`) is the
  per-agent model seam. User-GLOBAL layer ONLY
  (`~/.omp/agent/config.yml`; `omp config set` has no project scope for
  it, `--scope` is list-only). Preset aliases (`sonnet` / `opus` /
  `fable`) and exact slugs are accepted. Snapshot the pre-existing
  record before first use (`omp config get task.agentModelOverrides`)
  and restore the snapshot at run end; the restore verb for the no
  prior record case is `omp config set task.agentModelOverrides '{}'`.
- `write agent://<id>/model` is NOT the model seam: it takes a
  task-agent kind, not a model string.
- Effort seam: post-spawn `write agent://<id>/effort <token>`; the
  task-spawn `effort` wire property requires `task.enableEffort=true`,
  default off.
- Harness wart: in agent bash, `resolve` is a shell builtin that shadows
  `skills/plugin-dir.sh`'s internal `resolve()`; invoke it as
  `/bin/bash skills/plugin-dir.sh file ...`.
