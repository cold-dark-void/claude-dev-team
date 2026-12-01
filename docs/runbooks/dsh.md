# Runbook: DeepSeek Harness (dsh) host

Run the dev-team plugin under [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness)
(dsh). dsh reads the same Markdown this plugin ships for Claude Code, so the
port is an adapter, not a fork: `package.json`, `cordis.patch.yml` and
`dsh/index.js` at the repo root turn the repo into one dsh **bundle**.

Support is opt-in: nothing here changes the Claude Code or opencode install
paths (`install.sh` and `.claude-plugin/marketplace.json` are untouched).

See also: [Setup & Configuration](../setup.md),
[Host tool map](../host-tool-map.md), [omp host](omp.md).

## How the surfaces map

| dev-team | dsh surface | Notes |
|---|---|---|
| `skills/<name>/SKILL.md` (57) | the `skill` tool, invoked as `/name` | served by the `dev-team` skill provider; `user-invocable: false` (26 of 57) is honoured, so those stay model-only. Every Surface is a user-invocable skill: the 22 slash names (`/afk`, `/audit`, …) are skills, not commands |
| `agents/<role>.md` (14) | runtime skills `dev-team-<role>` | dsh has no per-spawn persona field: load the brief, then paste it into the child prompt |

The adapter registers no slash commands of its own: dsh's skill invocation *is*
the slash surface, so a Surface's `/name` is its skill name. The `/` menu shows
the skill's `description` only — the frontmatter `argument-hint` is not rendered
here, so type your arguments after the name as free text (the skill reads them
as the text trailing the invocation).

Every served body carries a short `<dev-team-host>` preamble: the absolute
plugin root, the `CLAUDE_PLUGIN_ROOT` export line, the tool map, and the model
tier note. It is prepended in memory only — no plugin file is rewritten.

## Enable

1. Install the bundle from a checkout. A path install is recorded as `link:`
   — a symlink inside the profile — so adapter edits take effect on reload; a
   registry or git install is a copy:

   ```
   dsh plugin --profile web add "$(git rev-parse --show-toplevel)" --save-exact
   ```

   `dsh plugin` forwards pnpm arguments into the profile directory
   (`~/.dsh/profiles/<profile>/`), so the path must be absolute. The GUI route
   is the **Plugins** sidebar → install by path.

   Pass the bare path, as above: pnpm records it as `link:` (a symlink inside
   the profile), so `dsh/` edits take effect on reload — the shape a checkout
   wants. The `file:<path>` form records a store copy instead, so every edit
   needs remove-then-add. The rule that makes both safe: Node resolves bare
   specifiers from the **realpath** of the importing file, so a symlinked
   adapter resolves from this repo, where no dsh package is installed. Hence
   `dsh/index.js` imports `node:` builtins only, and the bundle declares no
   runtime `dependencies` — a regression gate in `bash dsh/dsh-test.sh`.
2. Restart dsh only if the install reports `restart-required` — a live
   `applied` result serves the new surfaces to new sessions immediately (the
   skill catalog updates in place).
3. Confirm the bundle is enabled, with the row `dev-team`, in the Plugins
   sidebar (bundle name `claude-dev-team`).

## Verify

1. `dsh plugin --profile web list` prints `claude-dev-team` as a profile
   dependency; the `dev-team` row itself shows in the Plugins sidebar (or the
   plugin manager), with the bundle `enabled`.
2. In a session, the skill catalog lists `advisor`, `council`, `epic`,
   `kickoff`, `memory-store`, … and the `/` menu lists the 22 Surfaces
   (`/afk`, `/audit`, …) among the user-invocable skills.
3. Plugin-root resolution: ask for `/doctor` (read-only). Its `plugin-dir.sh`
   stanza must print the plugin root, not exit 3. If it cannot find the root,
   the script call is missing the export — the correct form is:

   ```
   CLAUDE_PLUGIN_ROOT=/abs/path/to/claude-dev-team bash /abs/path/to/claude-dev-team/skills/plugin-dir.sh root
   ```

4. Memory: run `/setup team` in the project you opened dsh on. Memory lands in
   `<project>/.claude/memory/` (the `$MROOT` of the session's working
   directory). Keep the shell's cwd at the project root — never `cd` into the
   plugin root, or plugin state lands in the plugin.

## Permissions

Many Surfaces write: `backlog`, `autopilot`, `epic`, `wrap-ticket`,
`review-and-commit`, `scaffold-project`. dsh's file sandbox is per preset, so
pick a preset that allows writes in your project before running them; a
read-only session shows up as `bash` denials inside those Surfaces, not as a
plugin bug.

## Model tiers

`agents/*.md` pins Claude tiers (`opus`, `sonnet`, `haiku`) and `model-map`
tabulates them. dsh takes a model id, not a tier. Either pass a real dsh model
id where a workflow asks for a tier, or omit the model and let the child
inherit the session model. `/model-map` still works as a read-only report.

## Tool map (dsh column)

`AGENTS.md` § Host Portability: degrade gracefully, never fabricate tool
output. dsh names:

| Claude Code | dsh |
|---|---|
| `TaskCreate` / `TaskList` / `TaskUpdate` / `TaskGet` | `team_task_create` / `team_task_list` / `team_task_update` / `team_task_get` |
| `SendMessage` | `send_message` (peers are addressed by name; teammates must be spawned first) |
| `AskUserQuestion` | `ask_user_question` |
| `CronCreate` | `schedule_create` (durable) |
| `Task(...)` / `subagent_type` | `subagent` (one-shot) / `subagent_fork` (inherits context) |
| Agent teams (`TaskList`, teammates) | `spawn_teammate` + `send_message` + the shared task board |

`githooks/pre-commit` stays a git concern: dsh does not run Claude Code hooks,
so anything a hook did must be run explicitly.

## Versions

The bundle version mirrors `.claude-plugin/plugin.json` (asserted by
`bash dsh/dsh-test.sh`). Release flow stays in `skills/release/SKILL.md`; the
pre-release arc (`2.0.0-pre.N`) applies to the bundle too.

## Undo

```
dsh plugin --profile web remove claude-dev-team
```

Then delete `package.json`, `cordis.patch.yml`, `dsh/` and this file to drop
the layer from the checkout. The Claude Code and opencode paths never read
them.

## Session transcripts

dsh persists one session as concatenated zstd frames:

```
${DSH_HOME:-~/.dsh}/sessions/<projectKey(cwd)>/<session-id>/session.v4.jsonl.zstd
```

The plugin reads that log through the shared seam — read-only, the log is never
repaired. Bare `/handoff` does exactly this when `DSH_SESSION_ID` is set; to see
the two steps yourself:

```bash
SID="${DSH_SESSION_ID:?not running inside a dsh session}"
SRC=$(python3 skills/transcript-parse/hosts.py locate --host dsh \
        --session-id "$SID" --cwd "$(pwd)")
python3 skills/transcript-parse/hosts.py normalize --host dsh \
  --source "$SRC" --cwd "$(pwd)" --session-id "$SID" --mode handoff
```

`--mode handoff` drops tool results (the spine `/handoff` mines); `--mode
scoring` keeps them for `/retro`-style analysis. Both print an absolute
Claude-shaped feed path — the same shape every downstream gate already reads.

Three properties of this host's store are worth knowing before you script
against it:

- The bucket is keyed by the session's **workspace**. `cd` into a subdirectory
  and the log stays in the parent bucket.
- **Subagent sessions are siblings** in that bucket. This host's locate is
  pinned to a named id and has no newest-mtime fallback on purpose — newest
  would mine a teammate's transcript.
- A **live** log ends mid-frame. Decoding yields every complete frame and then
  `zstd` reports a premature end; the adapter keeps that prefix and warns, which
  is why warm discovery works while the session is still running.

`zstd` must be on `PATH` (no Python binding is assumed); without it the adapter
names the dependency and exits non-zero.

## Known limits

- **Hooks.** `.claude/settings.json` hooks and the generated
  `.claude/hooks/*.sh` (sourced from `skills/init-orchestration`) are Claude
  Code fixtures. `/setup project` writes them, dsh ignores them. Transcript
  mirroring and anything hook-driven is inert here.
- **Transcripts.** `transcript-parse` reads dsh session logs (see "Session
  transcripts" above), so warm `/handoff` self-mine works here. `/retro` does
  not: `skills/transcript-parse/discover-host.sh` and
  `skills/retro-gate/parse-args.sh` have no dsh path, so a retrospective on a
  dsh session resolves Claude/Grok or finds nothing — that gap is documented in
  `skills/transcript-parse/SKILL.md`. `transcript-mirror` stays inert (its
  Stop/SessionEnd hooks are Claude Code fixtures).
- **`intercom`** assumes a Telegram bot token plus a docker compose sidecar;
  **`ci-watch`** calls `gh` (unpinned) and durable cron. Both need their own
  credentials and binaries in the dsh shell environment.
- **Control plane.** `control-plane/` is a Go service, container-built, never
  placed on `PATH` by install (see `control-plane/README.md`). It is not part
  of the bundle's `files` list.
- **Binaries.** `git`, `jq`, `python3`, `sqlite3` gate most Surfaces
  (`sqlite3` degrades to per-agent `.md` memory), `shellcheck` for
  review gates, `gh` for GitHub-facing flows. The dsh shell inherits your
  environment, so these are your host's problem, not the plugin's.
- **Embeddings.** `/setup team` downloads ~29 MB of sqlite-vec / sqlite-lembed
  extensions plus a GGUF model into the project. Needs internet and
  `sqlite3` extension loading.
