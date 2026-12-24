---
name: control-plane
description: >
  Internal protocol for /setup control-plane — one command that builds,
  installs, enables, and verifies the phase-1 control plane on a Linux node
  (SPEC-043). Engine is skills/control-plane/setup.sh; this file is its prose
  contract: the three modes, the exit-code contract, the probe flow the T0
  spike ruled, the idempotency rule, the linger answer, the WSL2 operator
  steps. Not a user entry; invoke via /setup control-plane.
user-invocable: false
---

# control-plane — setup protocol (backend for `/setup control-plane`)

> **Entry:** `/setup control-plane` (`skills/setup/SKILL.md`, SPEC-043 AC14).
> The engine is `skills/control-plane/setup.sh`. This file states the contract
> the engine implements; it runs nothing.
> Spec: `specs/core/SPEC-043-control-plane-setup.md`. Boundary:
> `docs/adr/0001-journal-engine.md` § "The narrow-interface boundary".

## What one run does

`bash skills/control-plane/setup.sh` (bare) runs four phases, each with its own
banner, and stops at the first failure:

| Phase | Owner | Effect |
|-------|-------|--------|
| `preflight` | `preflight.sh` (`cp_preflight`) | Reads the node: platform, systemd user manager, `/etc/wsl.conf`, checkout, docker, the image pin, the runner selection. Writes nothing (SPEC-043 M2, AC9). |
| `build (journal CLI)` | `setup.sh` (`cp_build_journal`) | Builds `control-plane/dist/journalctl` — the verify tool. It is never an install target, so it is built first: a failure leaves nothing installed. Install mode rebuilds it on every run (SPEC-044 CDT-831 AC1), so no verify read uses a reader older than this build; `--status` builds nothing. |
| `build` | `units.sh` (`cp_build`) | Builds `node-agent`, `chief-shim`, and `chiefd` for the host GOOS/GOARCH inside the approved digest. The chiefd build stamps the identity `GET /v1/version` serves: `-ldflags -X main.version=<control-plane/VERSION> -X main.commit=<short sha>` (`cp_build_stamp`); a checkout with no readable `VERSION` and no git metadata stamps `dev` with no commit and the build still succeeds (SPEC-043 CDT-678 AC1/AC4). Outputs land in `control-plane/dist/` (git-ignored). |
| `install` | `units.sh` (`cp_install`) | Places the three binaries at `%h/.local/bin/` (mode 755), writes the chiefd unit to `%h/.config/systemd/user/` (mode 644), removes a `dev-team-node-agent.service` an earlier install left behind and resets failed units when it does, runs `systemctl --user daemon-reload`, then `enable --now` on the chiefd unit. When it wrote the chiefd binary or the unit file it then runs `systemctl --user restart dev-team-chiefd.service` (SPEC-043 CDT-670 AC1). The node agent ships as a CLI with no unit (SPEC-043 M3/M5); `chief-shim` ships as a binary with no unit — chiefd launches one per run (SPEC-044 CDT-829 AC1). |
| `verify` | `setup.sh` (`cp_verify`) | Prints the SPEC-043 M6 table and exits per the code contract below. |

## Modes and exit codes (SPEC-043 M1/M7, AC12)

| Invocation | Result |
|------------|--------|
| `setup.sh` | The four phases above. |
| `setup.sh --status` | The verify table alone. Zero writes: no build, no install, no probe start, and no journal read on a node with no journal file (the journal CLI creates one on open, M1). Read-only preflight only (M2 (a)-(d), (g)). |
| `setup.sh --uninstall` | Stops and disables the chiefd unit, removes the unit file, the three binaries, and any stale node-agent unit, runs `daemon-reload` then `reset-failed`, clears the `phone_sid` setting (SPEC-064 CDT-905 AC2 — the install owns that key), prints the Windows-side steps, exits 0 (M9). |
| `setup.sh --phone-sid S` | Sets the phone channel: validates `S` against the Intercom sid grammar and writes `phone_sid` atomically into `$MROOT/.claude/dev-team/config.json`, preserving every other key (`linear_sync` among them). An unusable `S` exits 64 and writes nothing (SPEC-064 CDT-905 AC2). |
| `setup.sh --phone-off` | Clears the phone channel — the `phone_sid` key goes whatever it holds (a usable sid, an unusable one, an empty string, a null, a number), key-preserving like the set. |
| `setup.sh --help` | Usage, exit 0. |

`--phone-sid` and `--phone-off` are install-mode flags: each is refused with
`--status` (which writes nothing) and with `--uninstall`, and the two refuse
each other — all exit 64. A project config this command cannot read (invalid
JSON, an array, an unreadable file) is a **named refusal**, exit 2, that writes
nothing: the writer never rewrites a file it cannot read, and the AC3 row keeps
naming the cause.

| Exit | Meaning |
|------|---------|
| `0` | The table has PASS, WARN, and SKIP rows only. |
| `2` | The table has at least one FAIL row, or a phase failed. |
| `63` | Unsupported node: macOS, no usable systemd user manager, WSL2 with systemd off, or a checkout without `control-plane/go.mod`. Zero side effects. |
| `64` | Usage error, including two modes in one run. |

`--status` on an uninstalled node is WARN-only, never FAIL: the service is
opt-in (SPEC-022 M3 semantics).

## Verify-table rows (SPEC-043 M6)

One row per check, each with a fix-it line on every WARN and FAIL, then the
`N pass / N warn / N fail / N skip` footer. The row renderer is
`skills/lib/record-status.sh` — the same home `/doctor` renders from.

| Row id | Reads |
|--------|-------|
| `controlplane.units.chiefd` | `systemctl --user is-active` and `is-enabled` on `dev-team-chiefd.service` — the only unit phase 1 ships (M5). |
| `controlplane.chiefd.currency` | The unit's `ExecMainStartTimestamp` against the mtime of the installed `%h/.local/bin/chiefd`. Started at or after the binary write → PASS; started before it → FAIL with `systemctl --user restart dev-team-chiefd.service`; an unreadable timestamp or mtime → WARN, never a spurious FAIL (CDT-670 AC3). The detail also names the `version` and `commit` the running chiefd answers on `GET http://127.0.0.1:8090/v1/version` — the identity stamped into the binary that is running (CDT-678 AC2). A version read that fails, answers no `version` field, or has no HTTP client on `PATH` is named in the detail as unreadable, and on a unit that is running (readable start time) it is a **FAIL** (SPEC-044 CDT-831 AC5): that read is the row's own health signal. An unreadable timestamp or mtime stays WARN. `--status` reads the served-version failure as WARN. |
| `controlplane.chiefd.ride` | The runs whose journal state was **active** (`running`/`claimed`) when the snapshot ran, enumerated from the run journal itself (`journalctl list`, SPEC-044 CDT-889 AC3; the board the chiefd served is the fallback) — a terminal run the enumeration also lists is out (SPEC-044 CDT-831 AC4). Each is read after the restart: journal state `running`/`claimed` with the takeover road in its rows → `rode through`; the road is the reload's `agent.continue` pair → `reloaded` (WARN — the journaled session came back over `session/load`, SPEC-044 CDT-889 AC3); the road is a fresh `agent.start` → `fallback: re-spawn (no shim)` (WARN — the run was spawned by a chiefd that had no shims, so the CDT-660 re-spawn carries it, SPEC-044 CDT-829 AC3); a state that halted inside the window → `halted: <reason>` (FAIL, the reason named); a terminal state → it rode out. A run still riding on nothing when `CP_RIDE_WAIT` (default 90 s) expires is a FAIL, and so is a rider whose state or journal cannot be read — `unreadable` is never a PASS (CDT-831 AC4) — and neither is a snapshot read that failed (CDT-889 AC3). With no restart the row is a PASS that says so, "no run was riding" prints only for a readable, empty snapshot, and `--status` SKIPs it. |
| `controlplane.chiefd.rollback` | Present only when an install restarted chiefd and the table has a FAIL row: stop the unit, restore the binary saved before the replace **and the `run.db` copy taken beside it** (SPEC-044 CDT-831 AC2 — the restored chiefd meets the journal schema it wrote; the row names the copy and its bound: rows the new chiefd wrote between the copy and the restore are not in it), restart the unit, and re-run the ride wait. PASS requires the proof (CDT-831 AC3): `systemctl --user is-active` answers `active` **and** `GET /v1/version` answers a version inside `CP_HTTP_TIMEOUT`. A unit that is not active, a version read that fails, a failed publish or restore, or a run left unadopted is a FAIL. A snapshot that could not copy the journal **refuses** the rollback — the new binary stays (CDT-831 AC2). |
| `controlplane.node-agent` | The **installed** `%h/.local/bin/node-agent` answers `status-node` with exit 0 — a binary row: the agent ships no unit, so nothing supervises it (M5/M6). The `control-plane/dist/` build output is not an install: with only that copy present the row is a WARN that names the install path. |
| `controlplane.chiefd.api` | HTTP GET on `http://127.0.0.1:8090/v1/runs`. Loopback only, always. The same API answers `GET /v1/version` with the `version` and `commit` stamped into the running binary (`dev` and an empty commit when the build carried no stamp) — the one source the currency row and the web UI both read (CDT-678 AC1/AC3). |
| `controlplane.probe` | The journal state of run `devteam-setup-probe`. With no journal file the row is a WARN `no journal` and the read is skipped — `journalctl` creates a database it is only asked to read, and `--status` writes nothing (M1). |
| `controlplane.probe.lease` | Present only on the M12 takeover: the lease of a `running` probe is past `last_heartbeat_ts + stall_limit_s`, so the driver ran exactly one takeover `start`. |
| `controlplane.probe.hygiene` | No runner process, no pidfile, no leftover container (AC13). |
| `controlplane.runner` | The resolved runner selection, read-only (AC6). |
| `controlplane.linger` | `loginctl show-user "$USER" -p Linger` (AC10). |
| `controlplane.chiefd.journal` | The `/v1/runs` board names the fixed probe run, so the service serves `$MROOT/.claude/runs/run.db` — the journal the install journaled — and not the `$HOME` store an unstamped unit resolves (M5, CDT-666). |
| `controlplane.chiefd.env` | `systemctl --user show dev-team-chiefd.service -p Environment` carries `DEVTEAM_MROOT` for the checkout and a PATH that resolves the node's host CLI (`node.json` `command`, else the probe command) — the env the unit stamps (M5, CDT-666). |
| `controlplane.chiefd.phone` | The phone channel chiefd pages through (SPEC-064 CDT-905 AC3): the `phone_sid` key of `$MROOT/.claude/dev-team/config.json`, read-only. **Configured** — a usable sid (the Intercom grammar `[A-Za-z0-9._-]+`, no leading dot, no `..`, at most 128 chars) → PASS naming the path. **Off** — the key absent, `null`, or empty (the default) → WARN with a fix-it line naming `--phone-sid`; chiefd makes no page call and appends nothing to the page record. **Broken** — an unreadable file, invalid JSON, a non-string `phone_sid`, or an unusable sid → FAIL naming the cause, so the exit-code contract (AC12) sends the run to 2. `--status` reads it and writes nothing. |
| `controlplane.wsl2.systemd`, `.autostart`, `.idletimeout` | The three WSL2 rows (AC7). `SKIP` off WSL2. |

## The phone channel (SPEC-064 CDT-905)

The channel is one key: `phone_sid`, a top-level string in
`$MROOT/.claude/dev-team/config.json` (record-ownership row 13, plugin-owned,
`plugin-only`, git-ignored) beside `linear_sync`. **Off is the default** — a
node that never configured it makes no `intercom.sh` call and appends no
intent/outcome pair to `.claude/runs/chief/notified.jsonl`; `HaltReport.Notified`
stays false.

`/setup control-plane` is the key's writer (SPEC-064 AC2): `--phone-sid S` sets
it, `--phone-off` clears it, `--uninstall` clears it, and a **bare install**
resolves `INTERCOM_SID`, then `CLAUDE_SESSION_ID`, when the value is a usable
sid — keeping an existing `phone_sid` when neither resolves. It never reads
`~/.claude/transcript/` (that is the interactive CLI's resolution, row 10, and
CDT-905 leaves it alone). Every write is tmp + rename through
`skills/lib/portable.sh atomic_write` and preserves the other keys; a file that
is not valid JSON is refused, never rewritten.

**Restart on a changed setting (AC4).** When `phone_sid` moves between install
runs, the install restarts `dev-team-chiefd.service` once on the CDT-670
replace-then-restart path — chiefd resolves the channel at startup, so a
setting change needs the restart even when the binary and the unit are
byte-identical. A re-run that changes the setting by nothing restarts nothing.

**chiefd's side.** The reader lives in `control-plane/chief`: configured →
`--sid <phone_sid>` on every page (halt pages and the post-release question
page); a configuration failure (the CLI exiting 2 for no session id or an
unusable sid, or an unreadable/malformed setting) → exactly one
`phone channel not configured` report per process, then no further calls, so the
page record keeps at most one record pair (SPEC-062 CDT-897's 60 s cadence stays
for ordinary channel failures).

## The probe flow (SPEC-043 M11 as ruled by the T0 spike)

The probe proves the agent, the journal, and the spawn path. The binding rules,
from spec § Q1a/Q1b/Q1c:

1. Read the state first:
   `control-plane/dist/journalctl read --run-id devteam-setup-probe --state`.
   Every service CLI is called by its `control-plane/dist/` path. Nothing puts
   `journalctl` or `node-agent` on `PATH` (AC11). With no journal file the read
   is skipped and the row is a WARN `no journal` — the journal CLI creates a
   database when it opens a new one, and `--status` writes nothing (M1).
2. Branch on what the journal answers — never on `node-agent status`, which
   exits 0 for a run id with no rows at all:
   - `terminal: true` → skip `start`; report the recorded outcome (the
     idempotent path, M12).
   - no rows → run `DEVTEAM_RUNNER=<resolved> node-agent start --run-id
     devteam-setup-probe --command <no-op>`. The resolved selection rides that
     one child: a node with no selection sends `native`, because the agent
     starts no run on a node that names no runner. The driver never exports
     `$DEVTEAM_RUNNER` and never writes `node.json` (SPEC-043 M11, AC6).
   - `running`, not terminal → WARN row: "retry after lease expiry ~108 s"
     (last heartbeat + `stall_limit_s`). Never a second `start` while the lease
     is live. Past the expiry the owner is dead, so the driver runs exactly one
     takeover `start` and reports it on `controlplane.probe.lease` (M12, spec §
     Q1a); a lease it cannot date counts as expired, matching
     `run.Lease.Expired`.
3. There is **no** `node-agent stop` in the probe flow, and there must never be
   one. A trivial probe command finishes inside `start`, so `stop` always exits
   1; and a `stop` that does land writes `halted:operator_halt`, which the agent
   never resumes — it poisons the fixed id for every later install (spec § Q1b).
4. After `start` returns 0, check hygiene: the pidfile
   `$MROOT/.claude/runs/agent/devteam-setup-probe.pid` is absent and no runner
   process or container remains (AC13).
5. The probe command's own exit code is not journaled (spec § Q1c, a
   control-plane defect owned by a follow-up ticket). Do not compensate by
   parsing probe output.

## The upgrade ride (SPEC-044 CDT-829 AC3/AC4, CDT-831 AC1-AC5)

An upgrade does not wait for an idle moment. A run survives the chiefd restart
because it rides on its own `chief-shim`: a per-run process supervisor (the
containerd-shim shape — this "shim" is a process supervisor, not the glossary's
Deprecation-stub alias) that chiefd launches in its own transient systemd scope,
so the runner and its stdio sit outside the unit's `KillMode=control-group`
cgroup. The restarted chiefd reconnects to each live shim socket and reattaches
as the run's client: no new attempt, no new journal event kind.

The installer's half of that contract:

1. Before the replace, snapshot the runs the **run journal** names as active
   (`journalctl list`, filtered to `running`/`claimed`) — SPEC-044 CDT-889 AC3;
   the board (`GET /v1/runs`) is the fallback enumeration, and a snapshot read
   that fails (journal, board, or a per-run state read) is recorded as an
   **unreadable snapshot** and never folds into an empty set. Copy the installed
   `chiefd` binary and the run journal (`$MROOT/.claude/runs/run.db`) to temp
   files, and stop (SPEC-044 CDT-831 AC2: the copy is taken before the new
   chiefd first opens the journal).
2. Install. `cp_install` reports the unit it restarted through
   `$CP_RESTARTED_UNIT`; an install that wrote nothing restarted nothing.
3. `controlplane.chiefd.ride` waits, bounded by `CP_RIDE_WAIT` (default 90 s,
   polled every `CP_RIDE_POLL`), and names every snapshotted run with exactly
   one outcome: `rode through` (adopted, PASS), `reloaded` (the journaled
   session came back over `session/load` with its `agent.continue`, WARN),
   `halted: <reason>` (FAIL), `unreadable` (FAIL), `done` (terminal before the
   restart landed), `fallback` (WARN). An unreadable snapshot is a FAIL, and
   "no run was riding" prints only for a readable, empty snapshot (CDT-889 AC3).
4. With any FAIL row in the table, `controlplane.chiefd.rollback` restores the
   saved binary and the journal copy, restarts the unit through the same path,
   re-runs the wait, and PASSes only on the proof: the unit is `active` and
   `GET /v1/version` answers a version (SPEC-044 CDT-831 AC3). A snapshot that
   could not copy the journal refuses the rollback.

A run spawned by a chiefd that had no shims has no socket to adopt: the row
reports `fallback: re-spawn (no shim)` as a WARN — the first rollout of the
shimmed chiefd cannot adopt what predates it, and the CDT-660 takeover carries
that run (AC3/AC5). `$DEVTEAM_CHIEF_SHIM=off` opts the runner route out and
restores the pre-change child spawn.

## Idempotency (SPEC-043 M12, AC2)

A second immediate run reaches the same verdict: the unit file is written only
when the bytes differ, `is-enabled`/`is-active` state is unchanged, the
rebuild is silent and error-free, and the journal carries no duplicate probe
run — because the driver reads the journal state and skips `start` on a
terminal id. `--status` re-runs the table with zero writes.

### Restart on replace (SPEC-043 CDT-670 AC1/AC2)

`cp_publish` writes a target only when its bytes differ and reports the outcome
in `CP_PUBLISH_STATE`: `written` (the bytes changed), `mode` (a chmod only),
`same` (nothing written). When it wrote the chiefd binary or the chiefd unit
file, `cp_install` runs `systemctl --user restart dev-team-chiefd.service` after
the `daemon-reload`/`enable --now` block, so the process in charge is the binary
that was just installed. A mode-only chmod is not a write, so it restarts
nothing. An immediate re-run with identical bytes writes nothing and restarts
nothing, and the unit keeps its main PID (AC2).

The restart is the CDT-660 shutdown path (SPEC-044 M8): the SIGTERM journals no
run event, a live lease is left to expire, and the new process's startup
takeover scan re-supervises the in-flight run. It never writes
`halted:operator_halt`. A failed restart is an install FAIL (exit 2) that prints
the command to run.

`controlplane.chiefd.currency` proves the result on the next table: PASS when
the running process started at or after the installed binary's mtime, with a
detail that names the `version` and `commit` that process serves on
`GET http://127.0.0.1:8090/v1/version` (SPEC-043 CDT-678 AC2). Its
detail names the `version` and `commit` that process serves on
`GET http://127.0.0.1:8090/v1/version`, so the table tells you which build is
running, not only that it is current (CDT-678 AC2).

## Linger: the documented continue/skip answer (SPEC-043 M10, AC10)

When `loginctl show-user "$USER" -p Linger` answers `no`, the row prints the
exact command the operator must run — the driver never executes it:

```
sudo loginctl enable-linger "$USER"
```

Then, on an interactive run, the driver asks once:

- `y` (or `yes`, `continue`) — continue. The table finishes, the linger row
  stays WARN, and the exit code is unaffected (linger is WARN-level: the units
  work until the session ends).
- anything else (`s`, `n`, EOF) — skip. The driver records every remaining row
  as `SKIP` and exits per the table as recorded.
- No terminal (a pipe, a CI run) — the driver does not block: it continues and
  leaves the row WARN. Set `CP_ASSUME_TTY=1` to ask the question on a pipe.

Re-run `--status` after you enable linger: the row reads PASS.

## WSL2 operator steps (SPEC-043 M8, AC7)

Only row (a) is verifiable from inside the distro. Rows (b) and (c) live on the
Windows side, so they stay WARN until you confirm them out of band:

- (a) `/etc/wsl.conf` carries `[boot] systemd=true`.
- (b) Task Scheduler logon task, from an elevated PowerShell:
  `schtasks /Create /TN dev-team-wsl-start /TR "wsl.exe -d <distro> --exec /bin/true" /SC ONLOGON`
- (c) `%UserProfile%\.wslconfig` — add `[general] instanceIdleTimeout=-1` (the
  distro idle timer; `-1` disables auto-shutdown; documented on every supported
  Windows version). On Windows 11 only, `[wsl2] vmIdleTimeout=-1` names the VM
  timer; its `-1` value is vendor-undocumented. Then run `wsl.exe --shutdown`.

Post-reboot proof is CDT-659 scope. This command never attempts it.

## Hard boundaries (SPEC-043 MUST NOT)

- Never `sudo`, `su`, or `pkexec` — directly or through a script. `units.sh`
  funnels every command through `cp_run`, which refuses those tokens, and
  refuses to run in an elevated shell.
- The only container image is the approved digest (SPEC-043 M2(f)); any other
  reference aborts preflight before any pull.
- Never write `.claude/dev-team/node.json`, `$DEVTEAM_RUNNER`, or any record the
  control plane owns.
- Never touch the run journal beyond the probe rows and the probe read.
  `--uninstall` leaves the journal in place and readable.
- Never widen the chiefd bind beyond `127.0.0.1:8090`.
- Never place `node-agent` or `journalctl` on `PATH`, alias them, or rename them.
- Never write a systemd user unit for the node agent (SPEC-043 M5): its verbs
  are `start`, `stop`, `status`, `steer`, `status-node`, so a supervised
  `ExecStart` exits at once and `Restart=on-failure` restart-loops. Both modes
  stop, disable, and remove a `dev-team-node-agent.service` an earlier install
  left behind. The daemon verb that restores supervision is a control-plane
  follow-up ticket.

## Files and tests

| File | Role |
|------|------|
| `skills/control-plane/setup.sh` | The engine: dispatch, probe, verify table. |
| `skills/control-plane/preflight.sh` | SPEC-043 M2 (a)-(g), fail-closed. |
| `skills/control-plane/units.sh` | M3/M4/M5/M9/M12: units, build, install, uninstall. |
| `skills/lib/record-status.sh` | The shared record-and-render pair (also used by `/doctor`). |
| `skills/control-plane/test.sh` | Hermetic end-to-end suite (fakes for docker, systemctl, loginctl, and both service CLIs). |

```bash
bash skills/control-plane/test.sh
bash skills/control-plane/test-preflight.sh
bash skills/control-plane/test-units.sh
bash skills/skill-lint/check-skill-bash.sh skills/control-plane/setup.sh skills/lib/record-status.sh
```
