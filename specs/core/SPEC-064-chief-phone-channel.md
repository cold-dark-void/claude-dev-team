# SPEC-064: Chiefd Phone Channel — Explicit Intercom Session Setting, Off Default, Setup Row, and One-Time Config-Failure Report

**Status**: DRAFT
**Category**: core
**Created**: 2026-12-23

**Covers**: `specs/core/SPEC-064-chief-phone-channel.md`; `skills/control-plane/setup.sh`, `skills/control-plane/units.sh`, `skills/control-plane/SKILL.md`, `skills/control-plane/test.sh`, `skills/control-plane/test-units.sh`, `docs/commands/setup.md`, `docs/internal/control-plane/record-ownership.md`, `skills/intercom/SKILL.md`; `control-plane/chief/halts.go`, `control-plane/chief/chief.go`, `control-plane/chief/seams.go`, `control-plane/chief/doc.go`, `control-plane/cmd/chiefd/main.go`, `control-plane/chief/cdt905_phone_test.go` new, `control-plane/test.sh`

---

## Overview

Since 2026-12-17 every halt page chiefd sent has failed. The page record
`.claude/runs/chief/notified.jsonl` held 3,054,906 lines and **zero**
`delivered: true` outcomes; each outcome carried:

`chief: intercom.sh failed: exit status 2: intercom: no session id — pass --sid S, or set INTERCOM_SID / CLAUDE_SESSION_ID (no transcript dir found)`

`dev-team-chiefd` runs as a systemd user unit that stamps only `DEVTEAM_MROOT`
and `PATH`. `Chief.SID` is empty, so `intercomPhone.Page` calls
`skills/intercom/intercom.sh send` with no `--sid`; under systemd the CLI finds
no session env and no `~/.claude/transcript/` dir, exits 2, and no page ever
goes out. The endless retry of those failures grew the record to 1.3 GB and
drove chiefd to 4–13 GB of memory (CDT-897 bounds the retry and serves halts
from the read model). The operator has never been paged about a halt.

This spec gives chiefd a defined phone channel: an explicit setting written by
`/setup control-plane` and read by chiefd, an `off` default that makes no page
attempts and records none, a `/setup control-plane` verify row reporting the
channel state, a restart when the setting changes, and a one-time
"phone channel not configured" report for configuration failures instead of a
per-halt retry. The Intercom CLI's own sid resolution for interactive sessions
is unchanged.

## Design decision

- **Setting home and shape.** The phone channel is the `phone_sid` top-level
  string in `$MROOT/.claude/dev-team/config.json` — record-ownership row 13,
  plugin-owned, `plugin-only`, git-ignored — beside `linear_sync`. A usable sid
  matches the Intercom grammar (`[A-Za-z0-9._-]+`, not `.`/`..`, at most 128
  chars; the same rule as `ir_sane_sid` in `skills/intercom/common.sh`). An
  absent key or an empty string means **off**. Row 13's writer column gains the
  setup verb and its reader column gains chiefd; the row stays plugin-owned
  because chiefd reads it through files only (ADR 0001 boundary).
- **Setup writer.** `/setup control-plane` (install mode) owns the write, atomic
  (tmp + rename, preserving every other key such as `linear_sync`):
  `--phone-sid S` sets and validates `phone_sid` (an invalid sid exits 64 and
  writes nothing); `--phone-off` clears it; a bare install resolves
  `INTERCOM_SID`, then `CLAUDE_SESSION_ID`, writing the resolved value, and
  keeps an existing configured value when neither resolves (never from
  `~/.claude/transcript/`). `--status` writes nothing and `--uninstall` clears
  `phone_sid`. The flags are refused with `--status`/`--uninstall` (exit 64).
- **Chiefd reader.** chiefd resolves the channel from the record root's
  `config.json` at startup. Configured: `intercomPhone` passes
  `--sid <phone_sid>` on every page (halt pages and the post-release question
  page), never relying on the CLI's env/transcript resolution. Off: no intercom
  CLI call is made and no page-record line is appended for any halt or question.
  Setting changes are applied by a chiefd restart from the setup install (the
  CDT-670 replace-then-restart rule); a re-run that changes nothing restarts
  nothing.
- **Config-failure report.** A page that fails for a configuration reason — the
  intercom CLI exits 2 naming no session id or an invalid/unusable sid — or a
  setting that is unreadable or malformed at read time is reported once per
  chiefd process on Chief's operator channel (`Report`) with the exact phrase
  `phone channel not configured`, and the scan stops paging per halt: no
  per-halt and no per-tick retry, and no record pair per halt. A malformed
  setting behaves as off for page attempts (0 calls, 0 appends) plus the one
  report.
- **Setup verify row.** `controlplane.chiefd.phone` reports the channel state:
  `configured` (a usable `phone_sid`) is PASS, `off` (absent/empty) is WARN with
  the configure fix line, `broken` (unreadable or invalid JSON, non-string
  `phone_sid`, or an unusable sid) is FAIL. The row is read-only under
  `--status` and participates in the AC12 exit-code contract.

Considered and rejected:

- **Stamping `INTERCOM_SID` into the systemd unit `Environment=`** — chiefd
  would lean on the CLI's env resolution rather than an explicit setting, the
  unit lives outside the project config, and every sid change would rewrite box
  state; operator answer 2 asks for an explicit setting chiefd reads and passes
  as `--sid`.
- **Letting chiefd resolve a sid from `~/.claude/transcript/`** — the current
  behavior; under systemd there is no session transcript and the newest dir is
  not the operator's intended session (operator answer 2 forbids guessing).
- **A new control-plane-owned phone config record under `.claude/runs/chief/`**
  — `/setup control-plane` writes nothing the control plane owns (SPEC-043
  boundary); row 13 already owns the project config.
- **Reporting an unconfigured channel as PASS** — a silent phone channel is a
  WARN-worthy risk: halts never reach the operator.
- **Hot re-reading `config.json` on every watch tick without a restart** — the
  restart-on-change path reuses the CDT-670 rule and the existing
  `CP_RESTARTED_UNIT` ride flow; a per-tick config read would add a second
  change-detection path with no operator benefit.

## MUST

- chiefd MUST resolve its phone channel from the `phone_sid` string in
  `$MROOT/.claude/dev-team/config.json` (record root from `journal.MROOT()`),
  never from `INTERCOM_SID`, `CLAUDE_SESSION_ID`, or a transcript directory.
- A configured channel MUST pass `--sid <phone_sid>` to `skills/intercom/intercom.sh`
  on every page; an unconfigured (off) channel MUST make no intercom CLI call
  and append nothing to `.claude/runs/chief/notified.jsonl`.
- `/setup control-plane` MUST be the only new writer of `phone_sid` (atomic,
  key-preserving) and MUST NOT write any control-plane-owned record; `--status`
  MUST write nothing.
- The verify table MUST carry `controlplane.chiefd.phone` reporting
  `configured` (PASS), `off` (WARN), or `broken` (FAIL), read-only, and inside
  the AC12 exit-code contract.
- A configuration failure MUST produce exactly one `Report` line containing
  `phone channel not configured` per chiefd process and MUST NOT retry pages
  per halt or append a pair per halt.
- `skills/intercom/common.sh` and `skills/intercom/intercom.sh` sid resolution
  MUST stay unchanged for interactive sessions.
- `docs/internal/control-plane/record-ownership.md` row 13 MUST name the setup
  writer and the chiefd reader while keeping the row plugin-owned `plugin-only`.

## Acceptance criteria

### CDT-905

- **AC1.** chiefd resolves its phone channel from the `phone_sid` string in `$MROOT/.claude/dev-team/config.json` (record root from `journal.MROOT()`): a usable sid (`[A-Za-z0-9._-]+`, not `.`/`..`, at most 128 chars) is configured, and an absent or empty key is off. With the channel off, a `ScanHalts` pass over halted runs and a post-release question page make zero intercom CLI calls (`skills/intercom/intercom.sh` is never executed), append zero bytes to `.claude/runs/chief/notified.jsonl` (no intent or outcome pair), and leave `HaltReport.Notified` false; no environment or transcript-directory sid is consulted.
  Verify: bash control-plane/test.sh
- **AC2.** `/setup control-plane` install mode writes the channel setting atomically into `$MROOT/.claude/dev-team/config.json` without clobbering other keys (`linear_sync` survives): `--phone-sid S` validates S against the intercom sid grammar and writes `phone_sid` (an invalid S exits 64 and writes nothing); `--phone-off` clears the key; a bare install writes `INTERCOM_SID`, then `CLAUDE_SESSION_ID`, when present and valid, and keeps an existing `phone_sid` when neither resolves; it never reads `~/.claude/transcript/`. `--status` writes nothing (its file bytes and mtime are unchanged), `--uninstall` clears `phone_sid` without touching the run journal, and `--phone-sid`/`--phone-off` combined with `--status` or `--uninstall` exit 64.
  Verify: bash skills/control-plane/test.sh
- **AC3.** The verify table gains the row `controlplane.chiefd.phone`, reporting the channel state in its detail as `configured` (usable `phone_sid`) = PASS, `off` (key absent or empty) = WARN with a fix line naming `--phone-sid`, or `broken` (config unreadable, invalid JSON, non-string `phone_sid`, or unusable sid) = FAIL naming the cause; the row is read-only under `--status` and participates in the AC12 exit-code contract (a FAIL exits 2, configured/off exit 0).
  Verify: bash skills/control-plane/test.sh
- **AC4.** When the phone setting changes between install runs, the install restarts `dev-team-chiefd.service` once (even when the binary and unit file are byte-identical), following the CDT-670 replace-then-restart path; a re-run with an unchanged phone setting restarts nothing, and setting the sid on a node with no prior `phone_sid` takes effect in the chiefd the install leaves running.
  Verify: bash skills/control-plane/test-units.sh
- **AC5.** With a configured channel, one halt produces exactly one page: the fake intercom executable (`skills/intercom/intercom.sh` fixture under the record root) is invoked once per halt with argv carrying `--sid` and the configured `phone_sid` verbatim, the page record's outcome line carries `delivered: true`, `HaltReport.Notified` reads true, and later `ScanHalts` passes make zero further calls for that halt; a second halt produces exactly one page of its own. The same configured sid is passed on a post-release question page and never overridden by `INTERCOM_SID` or `CLAUDE_SESSION_ID` set in the environment.
  Verify: bash control-plane/test.sh
- **AC6.** A configuration failure is reported once: when a page call fails with the intercom CLI exiting 2 naming no session id or an invalid/unusable sid, or when the setting is unreadable or malformed at read time, Chief writes exactly one `Report` line containing the exact phrase `phone channel not configured` per chiefd process, and no per-halt retry occurs — across multiple undelivered halts and repeated scans the intercom CLI is called at most once (zero times for a malformed setting) and the page record gains at most one outcome pair, never one pair per halt or one per retry while the condition holds.
  Verify: bash control-plane/test.sh
- **AC7.** The Intercom CLI's own sid resolution is unchanged for interactive sessions: explicit `--sid` > `INTERCOM_SID` > `CLAUDE_SESSION_ID` > newest `~/.claude/transcript/` directory, and `bash skills/intercom/test.sh` passes with no test or expected-output change.
  Verify: bash skills/intercom/test.sh
- **AC8.** Documentation and record ownership stay true: `docs/internal/control-plane/record-ownership.md` row 13 names `/setup control-plane` as a writer of `phone_sid` and `control-plane/chief` as a reader (row keeps owner plugin, rule `plugin-only`); `skills/control-plane/SKILL.md` and `docs/commands/setup.md` document `--phone-sid`, `--phone-off`, the `phone_sid` key, the `controlplane.chiefd.phone` row states, and the off default; `skills/intercom/SKILL.md` keeps the CLI sid contract unchanged; docs-drift passes.
  Verify: bash skills/docs-drift/test.sh
- **AC9.** [process] Post-deploy, the release driver verifies on the live chiefd that `/setup control-plane --status` reports `controlplane.chiefd.phone` as configured (or off when the operator leaves no sid configured), and with a configured sid a real halt produces exactly one delivered page (`delivered: true` in `notified.jsonl`), attaching the readings to Linear CDT-905; the existing `notified.jsonl` and its `notified.jsonl.2026-12-22.bak.gz` copy are not modified by this work.
- **AC10.** [process] Shipped as one patch release with `/release` (plugin version triple and `control-plane/VERSION` bumped above the baseline), with `bash control-plane/test.sh`, `bash skills/control-plane/test.sh`, `bash skills/control-plane/test-units.sh`, and `bash skills/docs-drift/test.sh` green before the release; no journal, `.db`, render, or shell-/SQL-named file staged or committed; decision cards follow the operator answers (driver correction actor `claude-opus-driver`, `decided_by` `operator`; autopilot stays `auto`; never `user`); scope stays this ticket only with no new Linear projects or tickets and follow-ups named in the final report; a ship-gate failure in tests this diff does not touch is named in the halt and not fixed here.

## Scope notes

- Filed criteria 1–4 are confirmed and rewritten as AC1, AC3, AC5, AC6; AC2 and AC4 add the setup writer and its restart-on-change application; AC7–AC8 pin the untouched intercom CLI and docs/record ownership; AC9–AC10 carry the post-deploy driver proofs and patch-release delivery rules.
- Operator answers 1–8 are recorded for delivery: scope is chiefd's phone channel only (intercom's own sid resolution for interactive sessions unchanged); the channel is an explicit setting written by `/setup control-plane` and read by chiefd with off as the default; never guess from transcript dirs in chiefd; the existing `notified.jsonl` and `.bak.gz` are untouched; patch release via `/release`; decision-card actor/decided_by rules; no `ask_user_question`; no PNG reads; foreign ship-gate test failures are named, not fixed.
- Setting home: row 13 of `docs/internal/control-plane/record-ownership.md` (`.claude/dev-team/config.json`, plugin-owned, `plugin-only`) is the only project config; `/setup control-plane` writes no control-plane-owned record (SPEC-043 boundary). The setting is `phone_sid` beside `linear_sync`; atomic write and key preservation follow `skills/lib/portable.sh atomic_write`.
- Off vs broken: off is a deliberate, silent state (WARN in the row, no page attempts, no record appends). Broken is a setting that cannot be used (FAIL in the row; chiefd reports `phone channel not configured` once and pages nothing). A configured sid that the intercom CLI rejects at page time is classified the same as broken for the once-report.
- Runtime application: a setting change is applied by the setup install's chiefd restart (CDT-670 rule, `CP_RESTARTED_UNIT` ride flow); a re-run with no change restarts nothing. No second hot-read path is added.
- Out of scope: `skills/intercom/common.sh`/`intercom.sh` sid resolution, a new verify row for the bot token (doctor owns intercom setup), any change to `notified.jsonl`'s append-only rule (row 15) or the CDT-897 retry bound, the web UI, and any new Linear project or ticket.
- Test lanes: `control-plane/test.sh` picks up new `control-plane/chief/cdt905_*_test.go` Go proofs (`go test ./...`); `skills/control-plane/test.sh` and `skills/control-plane/test-units.sh` extend the hermetic setup fixtures for the row, flags, atomic write, and restart-on-change cases.

## Test

- `bash control-plane/test.sh` — the Go suite runs `control-plane/chief/cdt905_phone_test.go` (AC1 off/no-call/no-append, AC5 configured `--sid` one page per halt and release question, AC6 once-report and no per-halt retry) with an injected record root and a fake `skills/intercom/intercom.sh` fixture that records argv.
- `bash skills/control-plane/test.sh` — AC2/AC3 cases on the hermetic setup driver: `--phone-sid`, `--phone-off`, bare env resolution, invalid sid exit 64, key preservation, `--status` zero-write, `--uninstall` clear, and the `controlplane.chiefd.phone` configured/off/broken row statuses and exit codes.
- `bash skills/control-plane/test-units.sh` — AC4 restart-on-change and no-restart-on-unchanged-rerun cases on the fake manager.
- `bash skills/intercom/test.sh` — AC7 unchanged intercom sid-resolution suite.
- `bash skills/docs-drift/test.sh` — AC8 docs and record-ownership prose.

## Validation

- Scoping evidence (2026-12-23): the issue's incident readings — `notified.jsonl` 3,054,906 lines, 0 `delivered: true`, every failure `intercom: no session id — pass --sid S, or set INTERCOM_SID / CLAUDE_SESSION_ID (no transcript dir found)`; `dev-team-chiefd` unit carries only `DEVTEAM_MROOT` and `PATH`; `Chief.SID` is empty (`control-plane/chief/chief.go:140-143`), `intercomPhone.Page` calls `skills/intercom/intercom.sh send` without `--sid` (`control-plane/chief/seams.go:535-548`), and `ir_resolve_sid` (`skills/intercom/common.sh:180-215`) finds no transcript dir under systemd.
- Code audit (baseline `40c11d1d`): `Chief.New` builds `&intercomPhone{root, sid: c.SID}` (`chief.go:628-630`) with no config read; `ScanHalts` (`halts.go:208-290`) calls `c.phone.Page` per due halt and appends intent/outcome pairs; `pageReleaseQuestion` (`releasewatch.go:644-683`) calls the same seam; `/setup control-plane` (`skills/control-plane/setup.sh`) has no config write and no phone row; record-ownership row 13 names `skills/backlog/linear-gate.sh set` as the only writer and `linear-gate.sh` as the only reader.
- Proof design: Go proofs run on a temp record root (honoring `$TMPDIR`) with a fake plugin manifest and a fake `skills/intercom/intercom.sh` that records argv and exits 0 or 2; `INTERCOM_SID`/`CLAUDE_SESSION_ID` are set to noise values to prove `--sid` comes from the config. Shell proofs reuse the hermetic `tests/lib/hermetic.sh` scratch root and fake systemctl.

## Version History

| Date | Change |
|------|--------|
| 2026-12-23 | CDT-905: scoped (light) — filed AC1–AC4 confirmed and rewritten as AC1 (explicit `phone_sid` setting, off default, no calls/appends), AC3 (`controlplane.chiefd.phone` row configured/off/broken), AC5 (one halt, one delivered `--sid` page), AC6 (one-time `phone channel not configured` report, no per-halt retry); AC2 (`/setup control-plane` writer and flags), AC4 (restart on setting change), AC7 (intercom CLI sid resolution unchanged), AC8 (docs and record-ownership row 13), AC9–AC10 [process] (post-deploy driver proof and patch-release rules) added. |
