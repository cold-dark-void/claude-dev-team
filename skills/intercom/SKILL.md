---
name: intercom
description: >
  Intercom spool protocol (SPEC-038). The intercom CLI verbs (ask/send/read/away),
  the per-session spool layout, the record and heartbeat file formats, the
  tg_api token funnel shared by poller.sh, watch.sh, daemon.sh,
  start-daemon.sh, and setup-telegram.sh, plus the phase-2 compose sidecar.
  Agent-internal protocol skill, not a slash Surface. bash + jq + curl
  only (AC21). Never print the bot token.
user-invocable: false
---

# Intercom

The Intercom is a member's personal bot connector. Sessions write spool
records; the poller relays them to Telegram and back. This document is the
shared contract for sessions, the poller, and the phase-2 daemon. The
governing spec is `specs/core/SPEC-038-intercom-spool-protocol.md`.

Glossary terms: **Intercom**, **Walkie-talkie**, **Escalation**, **Away mode**
(`CONTEXT.md`).

## Call the CLI

`intercom.sh` is a subprocess CLI. Never source it. Source `common.sh` for the
library. Resolve the script through the plugin root:

```bash
# lint-ok: C3 — marketplace */ for-loop + -f guarded (SPEC-021 Q2 residual, CDT-82 PDH)
PDH=$( { [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -f "$CLAUDE_PLUGIN_ROOT/skills/plugin-dir.sh" ] && printf '%s\n' "$CLAUDE_PLUGIN_ROOT"; } || { [ -f skills/plugin-dir.sh ] && [ -f agents/pm.md ] && grep -qF '"name": "dev-team"' .claude-plugin/plugin.json 2>/dev/null && pwd; } || { _pr='${CLAUDE_PLUGIN_ROOT}'; [ "${_pr#\$}" = "$_pr" ] && [ -f "$_pr/skills/plugin-dir.sh" ] && printf '%s\n' "$_pr"; } || { for _mp in "$HOME"/.claude/plugins/marketplaces/*/; do [ -f "${_mp}skills/plugin-dir.sh" ] && [ -f "${_mp}agents/pm.md" ] && grep -qF '"name": "dev-team"' "${_mp}.claude-plugin/plugin.json" 2>/dev/null && printf '%s\n' "${_mp%/}" && break; done; } || find ~/.claude/plugins/cache \( -path '*/dev-team/*/skills/plugin-dir.sh' -o -path '*/dev-team-edge/*/skills/plugin-dir.sh' \) 2>/dev/null | awk -F/ '{ver=""; for(i=1;i<=NF;i++) if(($i=="dev-team"||$i=="dev-team-edge")&&i<NF){ver=$(i+1);break}; if(ver=="") next; m=ver; gsub(/-pre\./,"~pre.",m); p=($0 ~ /\/cache\/cold-dark-void\/dev-team\//)?2:(($0 ~ /\/cache\/cold-dark-void\/dev-team-edge\//)?1:0); print m "\t" p "\t" $0}' | sort -t $'\t' -k1,1V -k2,2n -k3,3 | tail -1 | cut -f3 | xargs -r dirname | xargs -r dirname )
printf 'PDH=%s\n' "$PDH" >&2
INTERCOM=$(bash "$PDH/skills/plugin-dir.sh" file skills/intercom/intercom.sh)
bash "$INTERCOM" ask "Which staging tag is live?"
```

## Verbs and exit codes

- `ask [--sid S] TEXT` — write `pending/<qid>.json`; print the qid. No network.
  The poller escalates unanswered questions (§ Escalation in the spec).
- `send [--sid S] [--summary T] [--no-summary] [--file P] TEXT` — write one
  outbox record; print its path. No network. The poller drains outbox to
  Telegram. Away send length contract: keep the text under `concise_threshold`
  chars or pass an explicit `--summary`; above the threshold without one,
  `send` prints one stderr notice and takes the summary path (exit 0).
  `--no-summary` refuses the downgrade instead (exit 1, no record) and is
  mutually exclusive with `--summary` (usage error, exit 2).
- `read [--sid S] [--ack]` — print `spool/<sid>/inbox/` records in filename
  order: one `qid=<id> kind=<kind>` line per record (`qid` falls back to
  `update_id`) plus the text body. `--ack` moves each printed record to
  `spool/<sid>/consumed/` (original filename preserved) and is idempotent;
  without `--ack` the read is non-destructive. `read --ack` is the only sanctioned
  inbox drain; ad-hoc `mv`/`rm`-style acks bypass `consumed/`
  and leave orphan records — prohibited (CDT-568). No network (CDT-535).
- `away [on|off|status]` — toggle or read `state/away`; print `away: on` or
  `away: off`. Bare `away` means `status`. `on` also pins `state/away_sid`
  to the resolved session sid and exits 1 (writing no state) when the sid is
  unresolvable. No network.
- `help` — usage on stdout.

Exit codes: `0` success, `1` operational failure (missing tool, bad `--file`,
unwritable state), `2` usage error or unresolved sid. A missing `jq` or `curl`
produces one actionable stderr line, never a stack trace (AC21). TEXT may be
one quoted argument; extra words are joined with single spaces. `--` stops
option parsing.

## Session id (sid)

Resolution order: explicit `--sid`, then `INTERCOM_SID`, then
`CLAUDE_SESSION_ID`, then the newest directory under `~/.claude/transcript/`
(best-effort; `TRANSCRIPT_MIRROR_ROOT` overrides that root for harnesses). No
resolution exits `2` with usage. A sid must match `[A-Za-z0-9._-]+`, must not
be `.` or `..`, and must be at most 128 characters. The sid names the spool
directory, so an unsafe sid is rejected, never mapped.

## State layout

State is box-level only — never inside the repo (AC23).
`INTERCOM_STATE_ROOT` reroutes the root for tests. Default root is
`~/.claude/telegram-router/`.

```
~/.config/telegram/bot_token     token, 0600, owner-only parent (700)
~/.claude/telegram-router/
  config.json                    schema 1; members allowlist keyed by chat id
  topics.json                    sid -> {thread_id, title}; "general" -> thread_id
                                 pairing seeds general when message_thread_id present;
                                 unmapped/inactive thread → single active session,
                                 else default_session + warn (CDT-529)
  state/
    offset                       next getUpdates offset; non-negative integer
    heartbeat                    touched each poller cycle (epoch seconds line)
    poller.lock                  flock target
    seen.tsv                     "update_id<TAB>epoch" dedupe window, prune > 1000
    away                         absent = off; present = on
    away_sid                     away endpoint sid, bare sid (CDT-535, advisory)
    inbox.stamp                  adapter mtime watermark for new inbox files
    inbox-watch.stamp            session monitor watermark (CDT-535; never inbox.stamp)
    last_wake_exit               adapter: last non-{0,75} poller exit that already woke
  spool/<sid>/
    inbox/                       inbound JSON for the session
    outbox/                      outbound JSON the poller drains
    pending/                     <qid>.json pending questions
    answered/                    answered questions (audit)
    consumed/                    inbox records drained by `read --ack` (CDT-535)
```

`common.sh` reads `config.json` but never creates it — `/setup telegram`
(T4) owns setup. Missing `config.json` degrades reads to defaults (for
example `concise_threshold` 1024).

## Inbound routing (poller)

The poller resolves one sid per allowlisted update. First hit wins
(CDT-529 + CDT-535):

1. Plain chat (no `thread_id`) → `away_sid` while away is ON with a sane
   `state/away_sid`, else `default_session`. Never re-route plain chat to
   an orchestrating session.
2. `thread_id` mapped to a sid → that sid **always** (topic-sticky,
   CDT-535): pending presence no longer gates a map hit, so a mapped
   thread with zero unanswered pending still lands in its own sid's
   inbox. The `general` entry still resolves to `default_session`.
3. Away ON + sane `away_sid`: the general topic and unmapped thread ids
   route to `away_sid` (mapped topics are never stolen).
4. Unmapped thread (map lookup empty) → the single active session, else
   `default_session` plus one stderr warn naming the thread id. This
   supersedes the CDT-512-C3 zero-artifacts ignore for unmapped threads;
   the warn fires only for genuinely unmapped threads.

## Away pickup protocol

While away is ON, each session turn runs `intercom read --ack` and
replies via `send`/`ask`. While Away mode is ON, a walker/orchestrate
session runs `intercom read --ack` (a) after every phase boundary,
(b) after every subagent wait completes, and
(c) at each user-visible turn (CDT-568).
A failed drain (nonzero `read --ack` exit) is logged and
never aborts the phase or the subagent flow. After a fork or
compaction, re-arm `skills/intercom/inbox-watch.sh`.

`intercom read --ack` is the only sanctioned inbox drain: it moves each
record to `spool/<sid>/consumed/`. Ad-hoc `mv`/`rm`-style acks bypass
`consumed/` and leave orphan records — prohibited (CDT-568).

Away routing sends walkie-talkie traffic
(plain chat, the general topic, unmapped threads) to `state/away_sid`
(CDT-535): `away on` pins it to the session's sid, `ask`/`send` refresh
it while away is ON only from its owner session (resolved sid ==
`away_sid`) or on a first pin (absent/empty) — a side session passes
`--sid <away_sid>` without flipping ownership (CDT-569), and a stolen
endpoint is recovered only by an explicit `away on`. `away off` keeps
it, and the phone `/away` path never writes it. `skills/intercom/inbox-watch.sh` is the optional
session-driven monitor: run it in the background while away to print the
wake grammar on new inbox records (it stamps `state/inbox-watch.stamp`
and touches no other adapter or poller state).

## File formats

Spool record (inbox/outbox), one JSON object per file:

```json
{"ts": 0, "sid": "main", "dir": "in", "kind": "message",
 "text": "", "from_id": 0, "update_id": 0, "thread_id": 0}
```

`kind` is `message`, `answer`, `escalation`, or `offline`. Outbox records use
`dir: "out"` with optional `summary` and `file`. Inbox filenames are
`<epoch_ms>_<update_id>.json`. CLI-written outbox filenames are
`<epoch_ms>_0_<rand>.json` — the epoch prefix keeps drain order chronological,
`_0` marks a non-Telegram update, and the random suffix keeps same-millisecond
writes unique. Pending question (`pending/<qid>.json`, qid
`q_<epoch>_<rand>`):

```json
{"qid": "q_1791197624_ab12cd", "sid": "main", "text": "",
 "asked_at": 0, "escalated": false, "escalated_at": null,
 "route": {"sid": "main", "thread_id": 555}}
```

`route` records the sid and its mapped `thread_id`. `thread_id` is `null`
when the sid has no mapped topic. The escalation sweep back-fills
`thread_id` after a successful send.

Heartbeat: one line, integer epoch seconds, written by atomically replacing
the file. Readers compute staleness from the file mtime, not the content
(`now - mtime > stale_heartbeat_s`). The CLI never touches it.

`state/away` holds the epoch when written; presence is the signal.
`state/away_sid` (CDT-535) holds the bare away endpoint sid — written by CLI
`away on` and refreshed by `ask`/`send` while away is ON only from its owner
session (CDT-569 owner pin); the phone path never writes it. `seen.tsv`
rows are `update_id<TAB>epoch`; keep at most 1000. All writes are tmp-plus-rename
(`ir_record_tmp` + `ir_record_publish`), never partial in place.

## Outbox delivery contract

The poller is mechanical; `send` decides. The CLI sets `summary` when
`--summary` is given, or when the text exceeds `concise_threshold`
(generated: first paragraph, capped at 280 characters). Above the threshold
without `--summary`, `send` prints one stderr notice,
`intercom: text exceeds concise_threshold=<N>; sent a summary instead of the full text`,
and still takes the summary path (CDT-570). `send --no-summary`
refuses the downgrade: exit 1, one stderr line naming the threshold, no
outbox record. The poller then:

- record with `summary` — `sendMessage(summary)`, then `sendDocument(file)`
  when present, else materialize `text` as a UTF-8 `.md` and upload it.
- record without `summary` — `sendMessage(text)`, then `sendDocument(file)`
  when present.

One outbound message is never chunk-split (AC9). `--file` must exist when
`send` runs; the poller keeps the record if a later upload fails
(at-least-once).

## Token and tg_api

Read the token only from `~/.config/telegram/bot_token` (mode 600). Never put
the token in argv, logs, spool files, or error text (AC4). Make every Telegram
call through the `tg_api METHOD [curl-args...]` funnel in `common.sh`:

- The funnel passes `url = "https://api.telegram.org/bot<TOKEN>/<METHOD>"` to
  curl through a `-K -` stdin config, so the token is never in argv.
- The funnel captures curl stderr, scrubs the token with a literal
  (`ir_scrub_token`), then re-emits it — the request URL can never leak.
- Callers pass their own `--max-time`; the funnel never retries. Do not pass
  `-K` to `tg_api`.

## Host adapter (`watch.sh`)

`watch.sh` is a subprocess CLI. Never source it. One cycle per invocation.
The armed host job is `bash <absolute-plugin>/skills/intercom/watch.sh`
every 30–60 s. `watch.sh` always exits 0. It sources `common.sh` for the
state root only. It never calls `tg_api` and never reads the bot token.

Each cycle:

1. Create `state/inbox.stamp` if missing, then run `poller.sh` once.
2. Discard poller stdout. Keep poller stderr in a temp file. Do not copy
   it to stdout. Delete the temp file.
3. Wake on new allowlisted inbox files (mtime newer than the stamp;
   `from_id` is a `config.json` `members` key). Print one inbound line.
4. Wake on a poller exit other than 0 or 75 only when that code differs
   from `state/last_wake_exit`. Print one failure line. A 0 or 75 cycle
   deletes the latch.
5. Touch the stamp.

Wake lines (token-free; no inbound body):

```
intercom: inbound sid=<sid>[,<sid>...] path=<abs-inbox> [<abs-inbox>...]
intercom: poller exit <n>
```

Unique sids are lexicographic. Each `path` is `$IR_STATE/spool/<sid>/inbox`
in the same order. When both fire, print inbound then failure. Idle paired
cycles write zero bytes on stdout.

`/setup telegram` prints a host-aware arming block. Docker is available
iff `ir_docker_available`: `command -v docker`, `docker compose version`,
`docker info` (inspect only). The checks never pull, never run, and never
print the bot token. First miss names `docker CLI`, `compose v2`, or
`engine`.

- Not available: print the C1 `watch.sh` block plus one token-free line
  that names the miss. Missing Docker is not a setup failure.
- Available and identity running (compose project `intercom`, service
  `daemon`, label `dev-team.intercom=daemon`): still invoke
  `start-daemon.sh` (CDT-567: `up -d --build --force-recreate`; its 75
  lock refuse is skipped while identity runs). Then print daemon mode. Do not
  arm `watch.sh`. No Y prompt on this path. Heartbeat MAY be empty or stale.
  Doctor liveness still uses `ir_daemon_running` (fresh heartbeat AND compose).
- Available and identity down: prompt to start. TTY-less default Y
  (empty, `Y`/`y`/`yes`, EOF) invokes `start-daemon.sh`. Answer `n`/`N`/`no`
  keeps C1. TTY-less Y is the pull approval for the CDT-509 alpine digest
  pin.

`--start-daemon` is for an already-paired box. The flag is the confirm.
`skills/setup/SKILL.md` forwards remaining args to `setup-telegram.sh`.
Never print the bot token. Re-run keep-existing prints the current mode.

## Phase-2 daemon

`daemon.sh` is the resident getUpdates loop. Compose `command` runs it
inside the sidecar. Each iteration invokes one-shot `poller.sh`.
`poller.sh` and `watch.sh` stay one-shot. The host does not gain a
crontab or a bare-metal poller loop.

Compose identity is locked: compose project `intercom`, service `daemon`,
label `dev-team.intercom=daemon`. No inbound ports. Runtime `user:` is
`${INTERCOM_UID}:${INTERCOM_GID}` (host ids; never uid 0) so the
container can read the mode-600 token. Token mount is `:ro`. State is a
rw bind of `~/.claude/telegram-router/`.

The image pin lives in `skills/intercom/Dockerfile`: Docker Official
Image `docker.io/library/alpine` by digest (no `:latest`). Packages:
`bash jq curl util-linux ca-certificates`. BusyBox `flock` is not used.
The runbook presents the digest, source, default-root vs required
non-root. Operator approval is required before any `docker pull`.
Hermetic suites never `docker pull` or `docker run` a real image.

`start-daemon.sh` is a subprocess CLI. Never source it. It starts the
shipped compose sidecar with the host uid:gid (never uid 0). Token mount
is `:ro`. Command: `docker compose -p intercom up -d --build
--force-recreate` (CDT-567: every start recreates the same project/service —
never a second getUpdates consumer). The `poller.lock` 75 refuse applies
only when identity is down; while identity runs, the holder is the daemon
being replaced. After `up` returns 0, setup prints daemon mode even if the
heartbeat is empty.

`probe.sh` is the operator pre-deploy gate. It must pass every SPEC-038
§ Verified-vs-assumed behavior before a live operator start. Suites never
invoke it. `start-daemon.sh` and `/setup telegram` MUST NOT invoke it.
Probe is operator-only. It is not a setup gate. Stop the daemon before
probe (a second getUpdates consumer returns 409). First start is
`/setup telegram`, not a manual compose block as the only path. Digest
pin stays here and in `docs/runbooks/setup-telegram.md`.

## Hermetic testing

Point `INTERCOM_STATE_ROOT` at `mktemp -d` and shim `curl` on `PATH`; the
suites run with no network. `common.sh` is sourceable; `intercom.sh`,
`poller.sh`, `watch.sh`, `daemon.sh`, and `start-daemon.sh` refuse to be
sourced. Temp paths use `mktemp` or `${TMPDIR:-/tmp}`. Probe the live API
only with `probe.sh` (operator-only pre-deploy gate; never a setup gate;
never inside suites). Suites never `docker pull` or `docker run`.
