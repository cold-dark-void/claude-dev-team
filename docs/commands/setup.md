# /setup

Onboarding dispatcher (SPEC-005). Three behaviorally distinct onboarding flows
plus the local Model map share one Surface — do not merge their protocols.

| Sub | Maps from | What it does |
|-----|-----------|--------------|
| `project` | scaffold-project skill | TDD structure: `AGENTS.md`, `specs/TDD.md`, `.claude/plans/`, settings allowlist |
| `orchestration` | init-orchestration skill | Agent Teams: sandbox, hooks, `auto` posture (Cell D), AGENTS.md team section |
| `team` | former init-team command | Memory bootstrap: SQLite DB, embedding extensions, project-init scan |
| `models` | `write-model.sh` | Local Model map list/set/unset/set-effort/unset-effort/set-concurrency/unset-concurrency (not doctor-gated) |
| `telegram` | `setup-telegram.sh` | Personal Intercom bot: token, pairing, Topics on/off |
| `control-plane` | `skills/control-plane/setup.sh` | Control plane (SPEC-043): preflight, build in the approved image, install the binaries and the chiefd user unit, verify; `--status`, `--uninstall`, `--phone-sid`, `--phone-off` |
| `slack` | inline stub | Prints `Slack ships in v1.1/v2.` and exits 0 |

Prefer this surface. Old slash names (`/init-team`, `/scaffold-project`,
`/init-orchestration`) were removed at v1.1; scaffold and orchestration
protocol lives under `skills/` as permanent skill-delegate backends.

## Usage

```
/setup <project|orchestration|team|models|telegram|control-plane|slack> [flags...]
```

Bare or unknown sub prints usage and **stops with zero side effects** — no default.

### Examples

```
/setup project
/setup orchestration
/setup team
/setup team --refresh
/setup team --migrate-only
/setup team --no-extensions
/setup models
/setup models set ic4 grok-code-fast-1
/setup models unset ic4
/setup models set-effort ic4 high
/setup models unset-effort ic4
/setup models set-concurrency 4
/setup models unset-concurrency
/setup telegram
/setup telegram --start-daemon
/setup slack
```

## Sub: `project`

Greenfield / add-TDD scaffold. Idempotent; asks before overwrite. See
`skills/scaffold-project/SKILL.md` and the [Setup guide](../setup.md).

## Sub: `orchestration`

Brownfield merge for Agent Teams. Safe re-run (merge, not clobber). Ship posture
is Cell D `auto` + sandbox + matrix allow (CDT-75). **Not pure zero-intervention:**
settings merge + `bash-compress.sh` need one batched explicit approval up front
(CDT-68). Doctor gate uses `--gate=orchestration` so self-remediating FAILs do
not circular-block (CDT-67). See `skills/init-orchestration/SKILL.md` and
[Setup → `/setup orchestration`](../setup.md#setup-orchestration--enable-agent-teams).

## Sub: `team`

Bootstrap all 7 agents' memory for the current project.

| Flag | Effect |
|------|--------|
| `--refresh` | Re-check embedding mode, extensions, and migration; does **not** rescan the project or rewrite cortex |
| `--migrate-only` | Schema migrate without full project-init scan |
| `--no-extensions` | Keyword-only search (skip embedding download) |

Full procedure: [Setup → `/setup team`](../setup.md#setup-team--bootstrap-agent-memory).

## Sub: `models`

Local Model map (SPEC-037). Bare `/setup models` lists the 12 mappable agents
(`pm`, `tech-lead`, `ic5`, `ic4`, `devops`, `qa`, `ds`, `council-judge`,
`finder`, `debugger`, `advisor`, `council-scribe`) with the winning model or `Tier default`, the
winning effort or `inherited`, the spawn concurrency cap, and the local path.
`set` / `unset` / `set-effort` / `unset-effort` /
`set-concurrency` / `unset-concurrency` write only
`$MROOT/.claude/dev-team/models.local.json`. Not doctor-gated. Sugar:
`/adjust-agent <agent> --model <string>` / `--model-unset` /
`--effort <token>` / `--effort-unset`.

The list line is `concurrency: <N>` or `concurrency: unbounded` (SPEC-037 M34).
`set-concurrency <N>` writes the top-level integer `concurrency` key — `N` an
integer ≥ 1, otherwise exit 64 with no write. `unset-concurrency` deletes the
key; a missing key exits 0. Neither verb drops `agents` or `effort`, and
`set` / `set-effort` never drop `concurrency`.

That key is the stored layer of the Spawn concurrency cap
(SPEC-013 § Spawn concurrency cap, CDT-573): a fleet Surface resolves
`--concurrency N` > `COUNCIL_CONCURRENCY` > this key. The cap is
per-run, not machine-wide — `N` concurrent runs at cap `X` can total `N×X`
spawns in flight.

## Sub: `telegram`

Personal Intercom bot (SPEC-038). Delegates to
`skills/intercom/setup-telegram.sh`. Not doctor-gated.
`commands/setup.md` forwards remaining args to that script.

Every developer creates their own bot. Do not reuse a teammate's token.
Do not suggest a shared bot from memory. Never paste the token into chat.
Never print the bot token.
If `~/.config/telegram/bot_token` is mode 600, the script offers reuse.
Pairing long-polls 30s — do not pipe Enter before the operator DMs the bot.

Docker is available iff `ir_docker_available`: docker CLI, compose v2,
and `docker info` (inspect only). When Docker is available and the daemon
is down, setup starts it via `start-daemon.sh` (TTY-less default Y).
When Docker is missing or the operator answers n, setup prints the C1
`watch.sh` block. Missing Docker is not a setup failure.

When compose project `intercom` identity is running, setup prints daemon
mode and does not arm `watch.sh`. Heartbeat may be empty.

`/setup telegram --start-daemon` starts the sidecar on an already-paired
box. The flag is the confirm. Operator steps:
[Telegram Intercom setup](../runbooks/setup-telegram.md).

## Sub: `control-plane`

Control plane (SPEC-043): preflight, build in the approved image, install the
binaries and the chiefd user unit, then the verify table. Delegates to
`skills/control-plane/setup.sh`; `--status` is read-only, `--uninstall` removes
the unit and binaries. Exit codes: `0` clean table, `2` a FAIL row, `63`
unsupported node, `64` usage error.

### The fresh session-id wait (SPEC-070 ### CDT-957)

A fresh `session/new` start waits for its captured session id under the
top-level Model-map object `host_session_wait_s` (host name → integer seconds
≥ 1). The layers are `$MROOT/.claude/dev-team/models.local.json` >
`$MROOT/.claude/dev-team/models.json` > `~/.claude/dev-team/models.json`, with
the first layer naming a host winning. Grok (`grok`) defaults to **120 s**;
`claude-code`, `omp`, and `mini-swe` keep the 30 s default. An absent, `null`,
or empty entry uses that default; an invalid value uses the default with one
diagnostic naming `host_session_wait_s` and never refuses a start. The bounds
in force are served as `session_wait_s` by `GET /v1/version`. A `session/load`
reload keeps its separately sized reload bound.

### The phone channel (SPEC-064 ### CDT-905)

chiefd pages the operator on a halt through the Intercom CLI. The channel is the
`phone_sid` key — a top-level string in `$MROOT/.claude/dev-team/config.json`,
beside `linear_sync`. **Off is the default**: a node that never configured it
makes no page attempt and records nothing, so halts stay on the board only.

```
/setup control-plane --phone-sid <intercom-session-id>   # configure
/setup control-plane --phone-off                         # back to off
```

A bare install resolves `INTERCOM_SID`, then `CLAUDE_SESSION_ID`, and writes the
resolved value; when neither resolves to a usable sid an existing `phone_sid`
stands. The install never guesses from `~/.claude/transcript/` — that resolution
belongs to the interactive Intercom CLI and is unchanged. The write is atomic and
key-preserving (`linear_sync` survives); a sid outside the Intercom grammar — the
CLI's own `ir_sane_sid` rule (letters, digits, dot, dash, underscore — no leading
dot, no `..`, ≤128 chars) — exits 64 and writes nothing, and `--phone-off` clears
the key whatever it holds (an unusable sid, an empty string, a null, a number). A
config this command cannot read (invalid JSON, a non-object, an unreadable file)
is a named refusal that exits 2 and writes nothing. `--phone-sid`/`--phone-off`
are refused with `--status` and `--uninstall` (exit 64); `--uninstall` clears the
key. Changing the setting restarts `dev-team-chiefd.service` once — chiefd reads
the channel at startup — and an unchanged re-run restarts nothing.

The verify row `controlplane.chiefd.phone` reports the channel: **PASS** =
configured; **WARN** = off, with a fix line naming `--phone-sid`; **FAIL** =
broken (unreadable file, invalid JSON, a non-string `phone_sid`, an unusable
sid) naming the cause. When the setting is configured and the Intercom CLI still
refuses it, chiefd prints `phone channel not configured` **once** per process and
stops paging — no per-halt retry, no page-record growth.

### The premise turn-begin window (SPEC-065 ### CDT-909)

The premise's first turn gets one window: the hold on the first prompt while the
host's MCP init runs plus the wait for the host's turn-begin witness past the
write. The setting is the `premise_turn_begin_wait_s` key — a top-level integer of
seconds ≥ 1 in `$MROOT/.claude/dev-team/config.json`, beside `phone_sid`. **120 s
is the default**: a node that never configured it supervises on 120 s, the window
the shipped launch (the Linear MCP plus the orchestrate skill text) needs to begin
its turn.

```json
{ "phone_sid": "ops-session", "premise_turn_begin_wait_s": 45 }
```

No command writes it — it is the operator's edit in the project config, like the
systemd unit. chiefd reads it once at agent construction, writes nothing back, and
prints nothing when the reading is clean. An absent key, a null, an empty string,
and a missing file are the default. A value chiefd cannot use (invalid JSON, a
non-integer, `0`, a negative, a value past the one-day ceiling of `86400`) prints
**one** line naming `premise_turn_begin_wait_s` and supervises on 120 s — a broken
bound refuses no start and halts no run.

Past the window the premise closes `delivered: false` with a cause naming the bound
in force and the run halts `premise_undelivered`; a turn-begin witness that lands
any time before that halt's stop wins, closing the premise delivered and cancelling
nothing. Raising the bound is the fix for a host that starts slowly; `POST
/v1/runs/{id}/resume` recovers a run already halted on it (`retry` pays the same
start-up cost again).

## Sub: `slack`

Zero-write stub. Prints `Slack ships in v1.1/v2.` and exits 0.

## See also

- [Setup & Configuration](../setup.md) — prerequisites, upgrading, memory config
- [Onboarding runbook](../runbooks/onboarding.md)
- [Telegram Intercom setup](../runbooks/setup-telegram.md)
