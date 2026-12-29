#!/usr/bin/env bash
# skills/control-plane/setup.sh — /setup control-plane: one command, three modes
# (CDT-658 T3; SPEC-043 M1/M6/M7/M10/M11/M12, AC1/AC2/AC3/AC6/AC7/AC10/AC11/AC12/AC13;
# SPEC-044 CDT-829 AC3/AC4 and CDT-831 AC1-AC5 for the upgrade path).
#
# SUBPROCESS CLI — never source it. It composes the two modules that own the
# mechanics: skills/control-plane/preflight.sh (SPEC-043 M2, `cp_preflight`) and
# skills/control-plane/units.sh (M3/M4/M5/M9/M12, `cp_install`/`cp_uninstall`).
# This file owns the dispatch, the probe, and the verify table.
#
# Modes (SPEC-043 M1):
#   (bare)       preflight → build → phone channel → install + enable → verify
#                table; the phone channel keeps its setting, resolving
#                $INTERCOM_SID then $CLAUDE_SESSION_ID when present and valid
#                (SPEC-064 AC2)
#   --status     the verify table alone: zero writes, no build, no probe start
#   --uninstall  cp_uninstall (M9) plus the Windows operator steps, and the
#                phone channel's `phone_sid` cleared (SPEC-064 AC2)
#   --phone-sid S / --phone-off
#                set or clear chiefd's phone channel — the `phone_sid` string in
#                $MROOT/.claude/dev-team/config.json, written atomically and
#                key-preserving, restarting chiefd once when it moved
#                (SPEC-064 AC2/AC4); refused with --status and --uninstall
#   --help       usage
#
# Exit (SPEC-043 M7 / AC12, the /doctor scheme with one reserved code):
#   0  the table has PASS/WARN rows only (and for the SKIP rows they imply)
#   2  the table has at least one FAIL row, or a build/install FAIL
#   63 unsupported platform or environment shape (M2(a)-(d), macOS, non-checkout)
#   64 usage error
#
# The table body and footer come from skills/lib/record-status.sh — the same
# home /doctor renders from (SPEC-043 M6 footer: `N pass / N warn / N fail / N skip`).
#
# `controlplane.chiefd.currency` (SPEC-043 CDT-670 AC3) compares the unit's
# main-process start time with the installed binary's mtime: current is PASS,
# a process that predates the binary is FAIL with the exact restart command,
# an unreadable read is WARN. units.sh restarts the unit on a replaced binary
# (CDT-670 AC1), so a fresh install lands PASS. SPEC-044 CDT-831 AC5 adds the
# served-version verdict: a unit that is running (start time readable) and
# answers no version on GET $CP_VERSION_URL inside $CP_HTTP_TIMEOUT is a FAIL.
#
# The probe (SPEC-043 M11 as ruled by the T0 spike, spec § Q1a/Q1b/Q1c):
#   - run id `devteam-setup-probe`, one `node-agent start --command <no-op>`;
#   - the start invocation carries the M2(g) resolved selection as the
#     per-invocation `$DEVTEAM_RUNNER` override on the child (`native` when the
#     node names none) — the agent starts no run on a node with no selection,
#     so an unoverridden probe can never pass on a fresh node (T8 replan D2);
#   - `node-agent stop` is NEVER run against that id: a stop of a live probe
#     lands it in `halted:operator_halt`, which the agent never resumes, so it
#     would poison the fixed id for every later install (spec § Q1b ruling);
#   - the driver branches on the JOURNAL state, read by dist path
#     (`control-plane/dist/journalctl`, never a PATH name — AC11), because
#     `node-agent status` exits 0 even for a run id with no rows (spec § Q1a);
#     a node with no journal database skips the read (the CLI creates a database
#     it is asked to read), so the row is a WARN `no journal` (M1);
#   - a `running` probe is a WARN until its lease expires (last heartbeat +
#     `stall_limit_s`); past the expiry the driver runs exactly one takeover
#     `start` (spec § Q1a, M12);
#   - the probe proves agent + journal + spawn only. The probe command's own
#     exit code is not journaled (spec § Q1c, a control-plane follow-up), so the
#     driver never parses probe-command output.
#
# Never sudo, never su, never pkexec (AC4). units.sh owns that guard and the
# command funnel (`cp_run`) every external command goes through here.
#
# Environment:
#   CP_CHECKOUT_ROOT / CP_BIN_DIR / CP_UNIT_DIR / CP_IMAGE  units.sh knobs
#   DEVTEAM_CP_MROOT / DEVTEAM_CP_WSLCONF / DEVTEAM_CP_NODE_JSON
#   DEVTEAM_CP_IMAGE / DEVTEAM_CP_DOCKER_TIMEOUT            preflight.sh knobs
#   DEVTEAM_RUN_DB / DEVTEAM_MROOT / DEVTEAM_RUNNER         the service's own
#               (DEVTEAM_RUNNER is read by preflight and set on the probe child
#               only — never exported, never written to node.json)
#   CP_PROBE_COMMAND      the no-op the probe spawns (default `true`)
#   CP_HTTP_URL / CP_HTTP_TIMEOUT / CP_HTTP_WAIT            the chiefd API row
#   CP_VERSION_URL  the /v1/version read the currency row shows (default: the
#               CP_HTTP_URL origin + /v1/version)
#   CP_DOCKER_PS_TIMEOUT  the leftover-container probe
#   CP_RIDE_WAIT / CP_RIDE_POLL   the SPEC-044 CDT-829 AC3 bound on the adoption
#               wait after the upgrade restart, and its poll interval (seconds)
#
# The upgrade ride (SPEC-044 CDT-829 AC3/AC4): a run survives a chiefd restart
# on its own shim (control-plane/shim — a process supervisor, not the glossary's
# Deprecation-stub alias). The install snapshots the runs chiefd serves, saves
# the binary it replaces, and lets `controlplane.chiefd.ride` wait inside
# CP_RIDE_WAIT for each of them to ride again. A row that FAILED by then, in any
# other check, triggers `controlplane.chiefd.rollback`: the saved binary is
# restored, chiefd restarts again, and the same wait proves the runs rode that
# restart too.
#
# SPEC-044 CDT-831 hardens that upgrade path (the 2026-12-14 16:27Z incident):
#   AC1 — install mode rebuilds control-plane/dist/journalctl every run, so no
#         verify read runs a reader older than the build it is checking;
#   AC2 — the snapshot also copies the run journal (`cp_probe_db`) before the
#         new chiefd first opens it, and the rollback restores that copy with
#         the saved binary, so a rollback across a journal schema change lands
#         on a journal the restored chiefd can open. A failed copy refuses the
#         rollback (the new binary stays);
#   AC3 — the rollback row PASSes on a real proof: the unit is `active` and
#         GET $CP_VERSION_URL answers a version inside $CP_HTTP_TIMEOUT;
#   AC4 — the ride set holds only runs whose state was active at the snapshot,
#         and an `unreadable` verdict FAILs the ride row;
#   AC5 — `controlplane.chiefd.currency` FAILs when the served version is
#         unreadable on an active unit.
#
# SPEC-044 ### CDT-889 AC3 names every rider: the snapshot enumerates the
# pre-restart active set from the run journal itself (`journalctl list`), a
# snapshot read that fails (journal, board, or per-run state) is recorded and
# FAILs the ride row naming the unreadable read, and each named run reports
# exactly one outcome — `rode through` (PASS), `reloaded` over session/load
# (WARN), `halted: <reason>` (FAIL), `unreadable` (FAIL), `done`. "no run was
# riding" prints only for a readable snapshot with no active run.
#
# Hermetic suite: skills/control-plane/test.sh.

set -euo pipefail

CP_SETUP_DIR=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
CP_SETUP_LIB=$(CDPATH= cd -- "$CP_SETUP_DIR/../lib" && pwd)
# shellcheck source=../lib/portable.sh
. "$CP_SETUP_LIB/portable.sh"
# shellcheck source=../lib/record-status.sh
. "$CP_SETUP_LIB/record-status.sh"
# shellcheck source=preflight.sh
. "$CP_SETUP_DIR/preflight.sh"
# shellcheck source=units.sh
. "$CP_SETUP_DIR/units.sh"

# SPEC-063 ### CDT-908 AC1: this script is also the child chiefd spawns to deploy
# itself, and that child inherits dev-team-chiefd.service's PATH — the service
# PATH, with no login shell behind it. Resolve the toolchain explicitly before
# anything calls a tool by name. A login shell carries these dirs already
# (~/.bashrc), so a manual install sees no change.
cp_extend_path

# The fixed probe run id (SPEC-043 M11). Every branch of the probe flow keys on
# it; a second run id would spawn a second supervised run on the node.
CP_PROBE_RUN_ID='devteam-setup-probe'
CP_PROBE_COMMAND="${CP_PROBE_COMMAND:-true}"
# T0 § Q1a: an expired lease is the only state a re-start may act on, and the
# default tier's stall limit is the 108 s the WARN row quotes.
CP_PROBE_LEASE_LIMIT_DEFAULT=108
CP_HTTP_URL="${CP_HTTP_URL:-http://127.0.0.1:8090/v1/runs}"
# The version verb of the same loopback API (SPEC-043 CDT-678 AC2): the origin
# the API row reads, so one knob moves both.
CP_VERSION_URL="${CP_VERSION_URL:-${CP_HTTP_URL%/v1/*}/v1/version}"
CP_HTTP_TIMEOUT="${CP_HTTP_TIMEOUT:-5}"
CP_HTTP_WAIT="${CP_HTTP_WAIT:-10}"
CP_DOCKER_PS_TIMEOUT="${CP_DOCKER_PS_TIMEOUT:-10}"
# SPEC-044 CDT-829 AC3: the bound on the adoption wait after the upgrade restart.
CP_RIDE_WAIT="${CP_RIDE_WAIT:-90}"
CP_RIDE_POLL="${CP_RIDE_POLL:-2}"
# SPEC-044 CDT-832 AC5: the bound on the served-version read after a restart. It
# rides the window the install already has for post-restart evidence
# ($CP_RIDE_WAIT) and the same poll cadence — the wait is restructured into a
# bounded retry, no bound is widened (the CDT-808 rule).
CP_VERSION_WAIT="${CP_VERSION_WAIT:-$CP_RIDE_WAIT}"
# SPEC-044 CDT-840 AC2: the bounds on the rollback's replay-strength pass — the
# rows it may relocate out of the restored journal, and the seconds the whole
# pass gets. A refused row that outlives both is a FAIL that names itself.
CP_REPLAY_MAX="${CP_REPLAY_MAX:-20}"
CP_REPLAY_WAIT="${CP_REPLAY_WAIT:-$CP_RIDE_WAIT}"

CP_MODE='install'
CP_VERIFY_MODE='install'
CP_VERIFY_STOP=0
# The SPEC-064 CDT-905 phone channel: the setting the install leaves, the
# refusal of an unusable sid, and the flag that tells units.sh the chiefd
# setting moved (the CDT-670 restart must then run for the setting alone).
CP_PHONE_SID=''
CP_PHONE_OFF=0
CP_PHONE_SET=0
CP_PHONE_CHANGED=0
# The read-only reading cp_phone_read fills.
CP_PHONE_FILE=''
CP_PHONE_STATE='off'
CP_PHONE_VALUE=''
CP_PHONE_CAUSE=''
# CP_PHONE_PRESENT is 1 when the key `phone_sid` is in the file whatever its
# value (a null, a number, an empty, an unusable sid — every one of them is a
# key an explicit `--phone-off` clears). CP_PHONE_JSON is 1 when the file is a
# readable, valid JSON object, the only shape a key-preserving write can land
# in; a file that is absent counts as 0 (there is nothing to clear).
CP_PHONE_PRESENT=0
CP_PHONE_JSON=0
# The probe state the rows branch on, filled by cp_state_read.
CP_STATE_STATUS=''
CP_STATE_TERMINAL=0
CP_STATE_ERR=''
CP_STATE_OWNER=''
CP_STATE_TOKEN=''
CP_STATE_HEARTBEAT=''
CP_STATE_LIMIT=''
# cp_probe_start fills these for the hygiene row.
CP_PROBE_START_RC=''
CP_PROBE_START_OUT=''
# The SPEC-044 CDT-829 ride state: the runs riding before the upgrade restart,
# the binary the AC4 rollback restores, and the per-run verdicts.
# CDT-831 adds the journal copy the rollback restores beside that binary
# (CP_RIDE_SAVED_DB) and the flag that refuses the rollback when the copy
# failed (CP_RIDE_DB_UNCOPYABLE), plus the served-version read the currency and
# rollback rows share.
CP_RIDE_IDS=''
# SPEC-044 ### CDT-889 AC3: why the pre-restart snapshot could not be read.
# Empty is a readable read — the only reading "no run was riding" may print on.
CP_RIDE_SNAPSHOT=''
CP_RIDE_BASE=''
CP_RIDE_SCOPES=''
CP_RIDE_SAVED=''
CP_RIDE_SAVED_DB=''
CP_RIDE_DB_UNCOPYABLE=0
# SPEC-044 CDT-832 AC3: the pre-open copy's journal reading (its max events seq
# and its schema version) and the copy taken the moment the new chiefd stopped.
CP_RIDE_PREOPEN_SEQ=''
CP_RIDE_PREOPEN_SCHEMA=''
CP_RIDE_STOP_DB=''
CP_RIDE_VERDICT=''
CP_RIDE_RESTARTED=0
CP_SERVED_VERSION=''
CP_SERVED_COMMIT=''
CP_SERVED_ERR=''
CP_SERVED_WAIT=0

# ---------------------------------------------------------------------------
# Usage and dispatch (SPEC-043 M1)
# ---------------------------------------------------------------------------

cp_usage() {
  cat <<'EOF'
Usage: setup.sh [--status | --uninstall] [--phone-sid S | --phone-off] [-h|--help]
                (bare = install)

  (bare)        preflight, build in the approved image, install the three
                binaries and the chiefd systemd user unit, enable it, print the
                verify table. Active runs ride the restart on their shims
                (SPEC-044 CDT-829 AC3); a failed verify row rolls the previous
                chiefd binary back (AC4). The phone channel keeps its setting,
                resolving $INTERCOM_SID then $CLAUDE_SESSION_ID when present and
                valid (SPEC-064 AC2).
  --status      the verify table only: read-only, no build, no probe start, no
                write of any kind — the phone setting included
  --uninstall   stop, disable, and remove the unit, remove the three binaries,
                reload and reset failed units (Linux side only); clears the
                phone channel's `phone_sid`; the run journal is never touched;
                the Windows-side removal steps are printed for the operator
  --phone-sid S the chiefd phone channel: the Intercom session id chiefd pins
                as --sid on every halt and question page, written as
                `phone_sid` in .claude/dev-team/config.json. An unusable S
                exits 64 and writes nothing. A changed setting restarts chiefd
                once (SPEC-064 AC4).
  --phone-off   clear the phone channel: the `phone_sid` key goes whatever it
                holds (an unusable sid, an empty string, a null, a number), and
                chiefd calls the intercom CLI nothing and records nothing (the
                off default, SPEC-064 AC1)
  -h, --help    this text

A project config this command cannot read (invalid JSON, a non-object, an
unreadable file) is a named refusal: exit 2, nothing written — the writer never
rewrites a file it cannot read, and the verify row keeps naming the cause.

Exit: 0 = PASS/WARN rows only · 2 = any FAIL row · 63 = unsupported platform
(only Linux with a systemd user manager; WSL2 needs [boot] systemd=true) ·
64 = usage error. Never sudo: every write target is under $HOME.
EOF
}

cp_parse_args() {
  local seen='' phone=''
  while [ $# -gt 0 ]; do
    case "$1" in
      --status | --uninstall)
        if [ -n "$seen" ]; then
          printf 'control-plane: %s cannot be combined with %s — one mode per run (SPEC-043 M1)\n' "$seen" "$1" >&2
          return 64
        fi
        seen="$1"
        [ "$1" = '--status' ] && CP_MODE='status'
        [ "$1" = '--uninstall' ] && CP_MODE='uninstall'
        shift
        ;;
      --phone-sid)
        [ $# -ge 2 ] || {
          printf 'control-plane: --phone-sid needs a value (SPEC-064 AC2)\n' >&2
          return 64
        }
        CP_PHONE_SID="$2"
        CP_PHONE_SET=1
        phone='--phone-sid'
        shift 2
        ;;
      --phone-sid=*)
        CP_PHONE_SID="${1#*=}"
        CP_PHONE_SET=1
        phone='--phone-sid'
        shift
        ;;
      --phone-off)
        CP_PHONE_OFF=1
        CP_PHONE_SET=1
        phone='--phone-off'
        shift
        ;;
      -h | --help)
        CP_MODE='help'
        shift
        ;;
      *)
        printf 'control-plane: unknown argument: %s\n' "$1" >&2
        return 64
        ;;
    esac
  done
  [ "$CP_PHONE_SET" -eq 1 ] || return 0
  # The phone flags are install-mode flags: --status writes nothing and
  # --uninstall clears the key itself, so the flags are refused with either,
  # in either order (SPEC-064 AC2).
  if [ "$CP_MODE" = 'status' ] || [ "$CP_MODE" = 'uninstall' ]; then
    printf 'control-plane: %s cannot be combined with %s — the phone flags write, %s does not (SPEC-064 AC2)\n' \
      "$phone" "$seen" "$seen" >&2
    return 64
  fi
  if [ -n "$CP_PHONE_SID" ] && [ "$CP_PHONE_OFF" -eq 1 ]; then
    printf 'control-plane: --phone-sid and --phone-off set and clear the same key — pass one (SPEC-064 AC2)\n' >&2
    return 64
  fi
  if [ "$phone" = '--phone-sid' ] && ! cp_phone_sane_sid "$CP_PHONE_SID"; then
    printf 'control-plane: --phone-sid %s is not a usable intercom session id (letters, digits, dot, dash, underscore; no leading dot; at most 128 chars) — nothing was written (SPEC-064 AC2)\n' \
      "$CP_PHONE_SID" >&2
    return 64
  fi
  return 0
}

# ---------------------------------------------------------------------------
# Small shared helpers
# ---------------------------------------------------------------------------
# Trim and lowercase have one home: cp_pf_trim / cp_pf_lower in preflight.sh
# (sourced above), the same process this driver runs in.

cp_row_guard() {
  # cp_row_guard <id> — rc 1 when the operator answered skip (SPEC-043 M10);
  # the row is recorded as SKIP by this helper.
  if [ "$CP_VERIFY_STOP" -eq 1 ]; then
    record_status "$1" 'controlplane' 'SKIP' 'skipped by the operator (SPEC-043 M10)' '' || return 1
    return 1
  fi
  return 0
}

cp_row_absent() {
  # cp_row_absent <id> <detail> <fixit> — "the service is not there" readings.
  # FAIL after an install (the install promised it); WARN for --status, where an
  # uninstalled node is a supported state — the service is opt-in (SPEC-022 M3).
  local st='FAIL'
  if [ "$CP_VERIFY_MODE" = 'status' ]; then
    st='WARN'
  fi
  record_status "$1" 'controlplane' "$st" "$2" "$3" || return 1
  return 0
}

cp_json_field() {
  # cp_json_field <key> <json> — the first scalar value stored under "key".
  # jq when present; the awk fallback scans for the key and stops at the first
  # hit, so a nested key of the same name never wins.
  local key="$1" json="${2-}"
  [ -n "$json" ] || return 0
  if command -v jq >/dev/null 2>&1; then
    printf '%s' "$json" | jq -r --arg k "$key" '.[$k] | if . == null then "" else . end' 2>/dev/null \
      || printf ''
    return 0
  fi
  printf '%s' "$json" | awk -v key="$key" '
    {
      pat = "\"" key "\":"
      p = index($0, pat)
      if (p == 0) next
      rest = substr($0, p + length(pat))
      sub(/^[ \t]*/, "", rest)
      if (substr(rest, 1, 1) == "\"") {
        rest = substr(rest, 2)
        q = index(rest, "\"")
        if (q == 0) next
        print substr(rest, 1, q - 1)
      } else {
        e = length(rest) + 1
        c = index(rest, ",")
        if (c > 0 && c < e) e = c
        c = index(rest, "}")
        if (c > 0 && c < e) e = c
        c = index(rest, " ")
        if (c > 0 && c < e) e = c
        v = substr(rest, 1, e - 1)
        gsub(/[ \t\r]/, "", v)
        print v
      }
      exit
    }'
}

cp_json_nested_field() {
  # cp_json_nested_field <parent> <key> <json> — the scalar stored under
  # "<key>" inside the object stored under "<parent>". jq when present; the awk
  # fallback cuts at the parent key and scans the rest of the line for the child
  # key, so a same-named key that sits outside the parent never wins. Empty is
  # "the state carries no such field", never a read failure.
  local parent="$1" key="$2" json="${3-}"
  [ -n "$json" ] || return 0
  if command -v jq >/dev/null 2>&1; then
    printf '%s' "$json" | jq -r --arg p "$parent" --arg k "$key" \
      '.[$p] | if . == null then "" else .[$k] end | if . == null then "" else . end' 2>/dev/null \
      || printf ''
    return 0
  fi
  printf '%s' "$json" | awk -v parent="$parent" -v key="$key" '
    {
      pat = "\"" parent "\":"
      p = index($0, pat)
      if (p == 0) next
      rest = substr($0, p + length(pat))
      sub(/^[ \t]*{/, "", rest)
      pat2 = "\"" key "\":"
      p2 = index(rest, pat2)
      if (p2 == 0) next
      rest = substr(rest, p2 + length(pat2))
      sub(/^[ \t]*/, "", rest)
      if (substr(rest, 1, 1) == "\"") {
        rest = substr(rest, 2)
        q = index(rest, "\"")
        if (q == 0) next
        print substr(rest, 1, q - 1)
      }
      exit
    }'
}

# ---------------------------------------------------------------------------
# The preflight walk (SPEC-043 M2)
# ---------------------------------------------------------------------------

cp_preflight_readonly() {
  # The read-only half of M2 — (a)(b)(c)(d)(g) — for --status. The build gates
  # (e) docker and (f) the image pin are refused by an install only: a status
  # read starts no build. The checks themselves are T1's registered functions,
  # in T1's order.
  CP_PLATFORM=''
  CP_RUNNER=''
  CP_RUNNER_SOURCE=''
  CP_IMAGE=''
  CP_MROOT=''
  cp_pf_platform || return $?
  cp_pf_systemd || return $?
  if [ "$CP_PLATFORM" = 'wsl2' ]; then
    cp_pf_wsl_conf || return $?
  fi
  cp_pf_checkout || return $?
  cp_pf_runner || return $?
  return 0
}

# ---------------------------------------------------------------------------
# The journal CLI and the probe (SPEC-043 M11/M12, AC11/AC13)
# ---------------------------------------------------------------------------

cp_dist_bin() {
  # cp_dist_bin <service> — the ONLY way this driver names a service CLI:
  # control-plane/dist/<name>, never a PATH name (SPEC-043 AC11/M11).
  printf '%s/control-plane/dist/%s\n' "$CP_MROOT" "$1"
}

cp_probe_db() {
  printf '%s\n' "${DEVTEAM_RUN_DB:-$CP_MROOT/.claude/runs/run.db}"
}

cp_probe_pidfile() {
  # The agent writes its pidfile under $MROOT/.claude/runs/agent/, and the
  # service resolves $MROOT as $DEVTEAM_MROOT, else the git parent.
  printf '%s/.claude/runs/agent/%s.pid\n' "${DEVTEAM_MROOT:-$CP_MROOT}" "$CP_PROBE_RUN_ID"
}

cp_build_journal() {
  # journalctl is verify plumbing, never an install target (AC11), so it is not
  # in CP_SERVICES. Install mode builds it on EVERY run (SPEC-044 CDT-831 AC1):
  # a dist CLI that predates this build reads a journal the new chiefd wrote
  # with the old schema, and that false FAIL rolls a healthy upgrade back.
  # The SPEC-043 M12 "present — not rebuilt" skip is gone from install mode;
  # --status builds nothing at all (M1), which is where that skip lives now.
  local root="$CP_MROOT" saved rc=0
  if [ ! -d "$root/control-plane/cmd/journalctl" ]; then
    printf 'control-plane: no control-plane/cmd/journalctl — the journal CLI cannot be built (SPEC-043 AC5).\n' >&2
    return 2
  fi
  saved=$CP_SERVICES
  CP_SERVICES='journalctl'
  if cp_build "$root"; then rc=0; else rc=$?; fi
  CP_SERVICES=$saved
  return "$rc"
}

cp_state_read() {
  # Reads the fixed probe run's state through the journal CLI.
  # rc 0 = state read · rc 1 = the run has no rows · rc 2 = unreadable
  # rc 3 = no journal database at all (the file is absent, so the read is
  # skipped: journalctl.OpenPath creates a database it is only asked to read,
  # and --status MUST NOT write — SPEC-043 M1)
  local bin err db rc=0 val
  CP_STATE_STATUS=''
  CP_STATE_TERMINAL=0
  CP_STATE_ERR=''
  CP_STATE_OWNER=''
  CP_STATE_TOKEN=''
  CP_STATE_HEARTBEAT=''
  CP_STATE_LIMIT=''
  bin=$(cp_dist_bin journalctl)
  if [ ! -x "$bin" ]; then
    CP_STATE_ERR="no journal CLI at $bin"
    return 2
  fi
  db=$(cp_probe_db)
  if [ ! -f "$db" ]; then
    CP_STATE_ERR="no journal database at $db"
    return 3
  fi
  err=$(mktemp "${TMPDIR:-/tmp}/cp-journal-err.XXXXXX") || return 2
  val=''
  if val=$(cp_run "$bin" read --run-id "$CP_PROBE_RUN_ID" --state --db "$db" 2>"$err"); then
    rc=0
  else
    rc=$?
  fi
  if [ "$rc" -ne 0 ]; then
    if grep -qF -e 'no events for run' "$err" 2>/dev/null; then
      rm -f -- "$err"
      return 1
    fi
    CP_STATE_ERR=$(head -n 1 "$err" 2>/dev/null) || CP_STATE_ERR=''
    rm -f -- "$err"
    return 2
  fi
  rm -f -- "$err"
  CP_STATE_STATUS=$(cp_json_field status "$val")
  if [ "$(cp_json_field terminal "$val")" = 'true' ]; then
    CP_STATE_TERMINAL=1
  fi
  CP_STATE_OWNER=$(cp_json_field owner "$val")
  CP_STATE_TOKEN=$(cp_json_field token "$val")
  CP_STATE_HEARTBEAT=$(cp_json_field last_heartbeat_ts "$val")
  CP_STATE_LIMIT=$(cp_json_field stall_limit_s "$val")
  return 0
}

cp_probe_runner() {
  # The M11 override value: the M2(g) resolved selection, `native` when the node
  # names none — the agent's fail-closed read starts no run on a node with no
  # selection, so an unoverridden probe can never pass on a fresh node.
  case "${CP_RUNNER:-}" in
    native | container) printf '%s\n' "$CP_RUNNER" ;;
    *) printf 'native\n' ;;
  esac
}

cp_probe_start() {
  # SPEC-043 M11 (T0 ruling Q1b): `start` only. There is deliberately no
  # `stop --run-id devteam-setup-probe` anywhere in this driver, and there must
  # never be one: it poisons the fixed id (spec § Q1b).
  local bin rc=0 runner
  bin=$(cp_dist_bin node-agent)
  CP_PROBE_START_RC=''
  CP_PROBE_START_OUT=''
  if [ ! -x "$bin" ]; then
    CP_PROBE_START_OUT="no node agent at $bin"
    CP_PROBE_START_RC=127
    return 1
  fi
  runner=$(cp_probe_runner)
  # The assignment lives inside the command substitution's subshell, so
  # $DEVTEAM_RUNNER reaches this child process and nothing else: the driver
  # never exports it and never writes node.json (SPEC-043 M11, AC6, MUST NOT).
  if CP_PROBE_START_OUT=$(
    DEVTEAM_RUNNER="$runner"
    export DEVTEAM_RUNNER
    cp_run "$bin" start \
      --run-id "$CP_PROBE_RUN_ID" --command "$CP_PROBE_COMMAND" --db "$(cp_probe_db)" 2>&1
  ); then
    rc=0
  else
    rc=$?
  fi
  CP_PROBE_START_RC=$rc
  return "$rc"
}

cp_probe_lease_line() {
  # The WARN detail for a running probe: the fixed id is claimed, so the driver
  # waits for the lease (last heartbeat + stall limit) instead of a second
  # start (SPEC-043 M12, spec § Q1a).
  local limit="$CP_STATE_LIMIT" owner="$CP_STATE_OWNER"
  case "$limit" in
    '' | *[!0-9]*) limit=$CP_PROBE_LEASE_LIMIT_DEFAULT ;;
  esac
  printf 'the probe run is already running (lease owner %s token %s, last heartbeat %s): the driver never runs a second start. retry after lease expiry ~%s s (SPEC-043 M12)\n' \
    "${owner:-unknown}" "${CP_STATE_TOKEN:-0}" "${CP_STATE_HEARTBEAT:-unknown}" "$limit"
}

cp_epoch_from_ts() {
  # cp_epoch_from_ts <rfc3339> -> epoch seconds on stdout. GNU date first, then
  # the BSD/macOS form (host portability). rc 1 = this shape cannot be dated.
  # CDT-620 T4: BSD `-j -f FMT INPUT` matches INPUT against FMT literally, so the
  # format must carry the trailing Z only when the input keeps it. The old form
  # stripped the Z from the input and kept it in the format, so every journal
  # timestamp read as undatable on macOS — and an undatable lease is an expired
  # lease (cp_probe_lease_expired), which started a second probe.
  local ts="$1" base fmt
  case "$1" in
    '' | *[!0-9T:.Z+-]*) return 1 ;;
  esac
  if date -u -d "$ts" +%s 2>/dev/null; then
    return 0
  fi
  base="$ts"
  fmt='%Y-%m-%dT%H:%M:%SZ'
  case "$base" in
    *Z)
      base="${base%Z}"
      case "$base" in
        *.*) base="${base%%.*}" ;;
      esac
      base="$base"Z
      ;;
    *[+-][0-9][0-9]:[0-9][0-9])
      base=${base%%[+-][0-9][0-9]:[0-9][0-9]}
      case "$base" in
        *.*) base=${base%%.*} ;;
      esac
      fmt='%Y-%m-%dT%H:%M:%S'
      ;;
    [0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9])
      # Zone-less local wall-clock: the shape cp_unit_start_epoch hands over
      # after dropping systemd's zone token. Dated as UTC, the manager's own
      # reading in the CI lane (TZ=UTC).
      fmt='%Y-%m-%dT%H:%M:%S'
      ;;
    *) return 1 ;;
  esac
  if date -u -j -f "$fmt" "$base" +%s 2>/dev/null; then
    return 0
  fi
  return 1
}

cp_unit_start_epoch() {
  # cp_unit_start_epoch <unit> -> epoch seconds of the unit's main-process start,
  # read from `systemctl --user show -p ExecMainStartTimestamp --value`. rc 1 =
  # unreadable (no systemctl, a failed show, an empty or unparseable answer):
  # CDT-670 AC3 reads that as WARN, never as a FAIL.
  local ts rc=0 base
  if ! command -v systemctl >/dev/null 2>&1; then
    return 1
  fi
  if ts=$(cp_systemctl show "$1" -p ExecMainStartTimestamp --value 2>/dev/null); then rc=0; else rc=$?; fi
  [ "$rc" -eq 0 ] || return 1
  ts=$(cp_pf_trim "$ts")
  # systemd answers a timestamp in wall-clock form ("Thu 2026-11-26 13:00:58
  # EST"), the manager's own timezone; the weekday token carries no information.
  case "$ts" in
    [A-Za-z][A-Za-z][A-Za-z]" "*) ts=${ts#* } ;;
  esac
  case "$ts" in
    [0-9]*) ;;
    *) return 1 ;;
  esac
  if date -u -d "$ts" +%s 2>/dev/null; then
    return 0
  fi
  # The BSD/macOS form takes no zone name, so the trailing zone token (the
  # space-separated abbreviation systemd appends) is dropped — and only that
  # token. Stripping everything after the first space also lost the time-of-day,
  # leaving a bare date cp_epoch_from_ts cannot date, which CDT-670 AC3 reads as
  # the WARN the Linux lane never shows (CDT-285 host-portability class).
  base="$ts"
  case "$base" in
    *.*) base="${base%%.*}" ;;
  esac
  case "$base" in
    *[[:space:]][A-Za-z]*) base="${base% *}" ;;
  esac
  cp_epoch_from_ts "${base/ /T}"
}

cp_file_mtime_epoch() {
  # cp_file_mtime_epoch <path> -> mtime in epoch seconds; rc 1 = unreadable.
  local m
  m=$(stat -c %Y "$1" 2>/dev/null || stat -f %m "$1" 2>/dev/null) || return 1
  case "$m" in
    '' | *[!0-9]*) return 1 ;;
  esac
  printf '%s\n' "$m"
}

cp_probe_lease_expired() {
  # SPEC-043 M12: expired = more than stall_limit_s passed since the last
  # heartbeat. A lease the state read cannot date counts as expired, matching
  # run.Lease.Expired (control-plane/run/lease.go) — an owner that cannot prove
  # liveness never blocks the takeover.
  local hb limit now
  hb=$(cp_epoch_from_ts "${CP_STATE_HEARTBEAT:-}") || return 0
  limit="$CP_STATE_LIMIT"
  case "$limit" in
    '' | *[!0-9]*) limit=$CP_PROBE_LEASE_LIMIT_DEFAULT ;;
  esac
  now=$(date +%s)
  [ $((now - hb)) -gt "$limit" ]
}

# ---------------------------------------------------------------------------
# The phone channel (SPEC-064 ### CDT-905)
# ---------------------------------------------------------------------------
# chiefd's phone channel is the `phone_sid` string in
# $MROOT/.claude/dev-team/config.json — record-ownership.md row 13,
# plugin-owned, `plugin-only`, git-ignored, beside `linear_sync`. This command
# is its only writer; `control-plane/chief` is its reader. An absent key or an
# empty string is OFF: chiefd then calls the intercom CLI nothing and appends
# nothing to the page record (AC1). An explicit verb clears the key whatever it
# holds, and a config that is not a readable JSON object is a named refusal
# that writes nothing. The write is atomic and key-preserving
# (`linear_sync` survives), on skills/lib/portable.sh atomic_write — the
# linear-gate.sh precedent. The sid grammar is the intercom CLI's own rule,
# reached by delegation to ir_sane_sid in skills/intercom/common.sh (no local
# copy of the grammar). A change is applied by the chiefd restart the install
# runs (units.sh, the CDT-670 replace-then-restart rule), so the chiefd that is
# left running reads the new value (AC4).

cp_phone_config() {
  # cp_phone_config — the record root's project config path. Install and
  # --status have CP_MROOT from preflight; --uninstall runs with no preflight,
  # so it resolves the root with preflight's own rule ($DEVTEAM_CP_MROOT, the
  # documented override) and falls back to units.sh's checkout rule.
  local root
  if [ -n "${CP_MROOT:-}" ]; then
    printf '%s/.claude/dev-team/config.json\n' "$CP_MROOT"
    return 0
  fi
  if [ -n "${DEVTEAM_CP_MROOT:-}" ]; then
    printf '%s/.claude/dev-team/config.json\n' "$DEVTEAM_CP_MROOT"
    return 0
  fi
  root=$(cp_checkout_root) || return 1
  printf '%s/.claude/dev-team/config.json\n' "$root"
}

cp_phone_sane_sid() {
  # cp_phone_sane_sid <sid> — the intercom CLI's own grammar, by delegation:
  # ir_sane_sid in skills/intercom/common.sh is the rule that decides where a
  # sid lands in the spool, so the writer asks it (the sourced-subshell pattern
  # of skills/doctor/checks/intercom.sh) rather than mirroring it here. A
  # missing library is a refusal, never a silent pass: an unreadable grammar
  # writes no setting (SPEC-064 AC2).
  local common
  common=$(CDPATH= cd -- "$CP_SETUP_DIR/../intercom" 2>/dev/null && printf '%s\n' "$PWD/common.sh") || common=''
  if [ -z "$common" ] || [ ! -f "$common" ]; then
    printf 'control-plane: skills/intercom/common.sh is absent — the intercom sid grammar is unreadable, no sid is accepted (SPEC-064 AC2)\n' >&2
    return 1
  fi
  # `set +e` in the subshell: this driver runs under `set -e`, and a sourced
  # library's own probes must not abort the read — only ir_sane_sid's verdict
  # is the answer.
  ( set +e
    . "$common" >/dev/null 2>&1
    ir_sane_sid "${1-}" )
}

cp_phone_refuse() {
  # cp_phone_refuse <verb> — the named refusal of a setting this command cannot
  # write: the file's own reading is the cause, and the fix is the file, never a
  # flag. Exit 2 (a phase failed, SPEC-043 AC12) on both install and uninstall.
  printf 'control-plane: %s cannot write the phone setting: %s (SPEC-064 AC2)\n' \
    "$1" "${CP_PHONE_CAUSE:-the project config is unwritable}" >&2
  printf 'fix: repair %s, then re-run %s — the writer never rewrites a file it cannot read\n' \
    "${CP_PHONE_FILE:-the project config}" "$1" >&2
  return 2
}

cp_phone_read() {
  # cp_phone_read — the read-only reading of the channel. Fills:
  #   CP_PHONE_FILE    the config path ('' when the root is unresolvable)
  #   CP_PHONE_STATE   'configured' | 'off' | 'broken'
  #   CP_PHONE_VALUE   the usable sid ('' for the other arms)
  #   CP_PHONE_CAUSE   the broken reading, named
  #   CP_PHONE_PRESENT 1 when the key `phone_sid` is in the file at all — a
  #                    null, an empty, a number, an unusable sid are all keys an
  #                    explicit clear removes, so presence is read apart from
  #                    the state (SPEC-064 AC2)
  #   CP_PHONE_JSON    1 when the file is a readable, valid JSON object — the
  #                    only shape a key-preserving write can land in
  # It writes and creates nothing (the row is read-only, AC3), and it never
  # consults an env sid or a transcript directory: the file is the setting.
  CP_PHONE_FILE=''
  CP_PHONE_STATE='off'
  CP_PHONE_VALUE=''
  CP_PHONE_CAUSE=''
  CP_PHONE_PRESENT=0
  CP_PHONE_JSON=0
  local path typ val
  path=$(cp_phone_config) || {
    CP_PHONE_STATE='broken'
    CP_PHONE_CAUSE='the record root is unresolvable'
    return 0
  }
  CP_PHONE_FILE="$path"
  if [ ! -e "$path" ]; then
    return 0
  fi
  if [ ! -r "$path" ]; then
    CP_PHONE_STATE='broken'
    CP_PHONE_CAUSE="$path is unreadable"
    return 0
  fi
  if ! command -v jq >/dev/null 2>&1; then
    # No jq: the value is unreadable, never silently off.
    CP_PHONE_STATE='broken'
    CP_PHONE_CAUSE="jq is not on PATH — phone_sid is unreadable in $path"
    return 0
  fi
  if ! jq -e . "$path" >/dev/null 2>&1; then
    CP_PHONE_STATE='broken'
    CP_PHONE_CAUSE="$path is not valid JSON"
    return 0
  fi
  typ=$(jq -r 'if type != "object" then "not-an-object"
               elif has("phone_sid") then (.phone_sid | type) else "absent" end' "$path" 2>/dev/null) || typ=''
  if [ "$typ" != 'not-an-object' ] && [ -n "$typ" ]; then
    CP_PHONE_JSON=1
  fi
  case "$typ" in
    absent)
      return 0
      ;;
    null)
      CP_PHONE_PRESENT=1
      return 0
      ;;
    string)
      CP_PHONE_PRESENT=1
      val=$(jq -r '.phone_sid' "$path" 2>/dev/null) || val=''
      if [ -z "$val" ]; then
        return 0
      fi
      if ! cp_phone_sane_sid "$val"; then
        CP_PHONE_STATE='broken'
        CP_PHONE_CAUSE="phone_sid is not a usable intercom session id: $val"
        return 0
      fi
      CP_PHONE_STATE='configured'
      CP_PHONE_VALUE="$val"
      return 0
      ;;
    not-an-object)
      CP_PHONE_STATE='broken'
      CP_PHONE_CAUSE="$path is not a JSON object"
      return 0
      ;;
    '')
      # The type read itself failed: the setting is unreadable, never off.
      CP_PHONE_STATE='broken'
      CP_PHONE_CAUSE="$path is unreadable (jq answered no type for it)"
      return 0
      ;;
    *)
      CP_PHONE_PRESENT=1
      CP_PHONE_STATE='broken'
      CP_PHONE_CAUSE="phone_sid is a $typ, not a string"
      return 0
      ;;
  esac
}

cp_phone_set() {
  # cp_phone_set <sid-or-empty> — write phone_sid, atomically and
  # key-preserving; an empty value clears the key. An existing file that is not
  # valid JSON is refused, never rewritten over (the setting is then the AC3
  # row's FAIL, naming the file).
  local path dir value="$1" rc=0
  path=$(cp_phone_config) || {
    printf 'control-plane: the record root is unresolvable — the phone setting is unwritable (SPEC-064)\n' >&2
    return 1
  }
  dir=${path%/*}
  if [ ! -d "$dir" ] && ! mkdir -p -- "$dir"; then
    printf 'control-plane: cannot create %s (SPEC-064)\n' "$dir" >&2
    return 1
  fi
  if [ -f "$path" ] && ! jq -e . "$path" >/dev/null 2>&1; then
    printf 'control-plane: refusing to write %s: not valid JSON (SPEC-064)\n' "$path" >&2
    return 1
  fi
  if [ -f "$path" ]; then
    if [ -n "$value" ]; then
      atomic_write "$path" jq --arg k phone_sid --arg v "$value" '.[$k] = $v' "$path" || rc=$?
    else
      atomic_write "$path" jq --arg k phone_sid 'del(.[$k])' "$path" || rc=$?
    fi
  elif [ -n "$value" ]; then
    atomic_write "$path" jq -n --arg k phone_sid --arg v "$value" '{($k): $v}' || rc=$?
  else
    return 0
  fi
  if [ "$rc" -ne 0 ]; then
    printf 'control-plane: write FAILED: %s (SPEC-064)\n' "$path" >&2
    return 1
  fi
  return 0
}

cp_phone_apply() {
  # cp_phone_apply — the install's write of the channel (SPEC-064 AC2) and the
  # change flag the chiefd restart reads (AC4). An explicit verb wins over the
  # file: `--phone-off` clears the key whatever it holds (a null, an empty, a
  # number, an unusable sid) and `--phone-sid S` writes S over it. A bare
  # install resolves $INTERCOM_SID, then $CLAUDE_SESSION_ID, and keeps the
  # configured value when neither resolves — it rewrites nothing on its own, so
  # a broken setting stands and is named (the AC3 row's cause). A transcript
  # directory is never consulted: the CLI's newest-dir guess is not a setting.
  # An unchanged setting writes nothing and restarts nothing.
  local explicit='' want=''
  cp_phone_read
  if [ "$CP_PHONE_OFF" -eq 1 ]; then
    explicit='--phone-off'
  elif [ -n "$CP_PHONE_SID" ]; then
    explicit='--phone-sid'
    want="$CP_PHONE_SID"
  elif [ -n "${INTERCOM_SID:-}" ] && cp_phone_sane_sid "$INTERCOM_SID"; then
    want="$INTERCOM_SID"
  elif [ -n "${CLAUDE_SESSION_ID:-}" ] && cp_phone_sane_sid "$CLAUDE_SESSION_ID"; then
    want="$CLAUDE_SESSION_ID"
  else
    want="$CP_PHONE_VALUE"
  fi
  # The file's shape decides what a write can touch: no record root at all, or
  # a config that is not a JSON object (invalid JSON, an array, a bare scalar),
  # is a named refusal — the writer never rewrites a file it cannot read, and
  # never claims a clear it cannot confirm. No file is the clean case:
  # --phone-off has nothing to clear, --phone-sid creates it.
  if [ -z "$CP_PHONE_FILE" ] || { [ -e "$CP_PHONE_FILE" ] && [ "$CP_PHONE_JSON" -ne 1 ]; }; then
    if [ -n "$explicit" ]; then
      cp_phone_refuse "$explicit"
      return $?
    fi
  fi
  if [ "$explicit" = '--phone-off' ]; then
    if [ "$CP_PHONE_PRESENT" -eq 0 ]; then
      printf 'phone channel: unchanged (off) — no phone_sid in %s to clear\n' "$CP_PHONE_FILE"
      return 0
    fi
    cp_phone_set '' || return 1
    CP_PHONE_CHANGED=1
    printf 'phone channel: off — phone_sid cleared from %s, chiefd pages nothing (SPEC-064)\n' \
      "$CP_PHONE_FILE"
    return 0
  fi
  if [ "$explicit" = '--phone-sid' ]; then
    if [ "$CP_PHONE_STATE" = 'configured' ] && [ "$want" = "$CP_PHONE_VALUE" ]; then
      printf 'phone channel: unchanged (%s)\n' "$want"
      return 0
    fi
    cp_phone_set "$want" || return 1
    CP_PHONE_CHANGED=1
    printf 'phone channel: phone_sid=%s — chiefd pages that session (SPEC-064)\n' "$want"
    return 0
  fi
  # The bare install.
  if [ "$CP_PHONE_STATE" = 'broken' ]; then
    printf 'phone channel: broken — %s; the install writes nothing. Repair the file, then pass --phone-sid S (SPEC-064)\n' \
      "$CP_PHONE_CAUSE"
    return 0
  fi
  if [ "$want" = "$CP_PHONE_VALUE" ]; then
    printf 'phone channel: unchanged (%s)\n' "${want:-off}"
    return 0
  fi
  cp_phone_set "$want" || return 1
  CP_PHONE_CHANGED=1
  printf 'phone channel: phone_sid=%s — chiefd pages that session (SPEC-064)\n' "$want"
  return 0
}

cp_phone_uninstall() {
  # --uninstall clears the channel and touches nothing else: the run journal is
  # units.sh's rule (SPEC-043 M9), never a config write (SPEC-064 AC2). Any key
  # goes, whatever its value — a null, an empty, a number, an unusable sid —
  # and a config this command cannot read is a named refusal, never a quiet
  # pass over a key it may be leaving behind.
  cp_phone_read
  if [ -z "$CP_PHONE_FILE" ] || { [ -e "$CP_PHONE_FILE" ] && [ "$CP_PHONE_JSON" -ne 1 ]; }; then
    cp_phone_refuse '--uninstall'
    return $?
  fi
  if [ "$CP_PHONE_PRESENT" -eq 0 ]; then
    printf 'phone channel: off — no phone_sid to clear (SPEC-064)\n'
    return 0
  fi
  cp_phone_set '' || return 1
  printf 'phone channel: removed phone_sid from %s (SPEC-064)\n' "$CP_PHONE_FILE"
  return 0
}

# ---------------------------------------------------------------------------
# The verify rows (SPEC-043 M6)
# ---------------------------------------------------------------------------

cp_row_phone() {
  # controlplane.chiefd.phone (SPEC-064 AC3): `configured` PASS, `off` WARN with
  # the configure fix, `broken` FAIL naming the cause. The row reads the
  # setting and writes nothing — under --status too — and it joins the AC12
  # exit-code contract: a FAIL exits 2, configured and off exit 0.
  local id='controlplane.chiefd.phone'
  cp_row_guard "$id" || return 0
  cp_phone_read
  case "$CP_PHONE_STATE" in
    configured)
      record_status "$id" 'controlplane' 'PASS' \
        "configured — phone_sid is set in $CP_PHONE_FILE, and chiefd pins it as --sid on every halt and question page" '' || return 0
      ;;
    off)
      record_status "$id" 'controlplane' 'WARN' \
        "off — no phone_sid in $CP_PHONE_FILE: chiefd calls the intercom CLI nothing and records nothing, so a halt never reaches the operator (SPEC-064 AC1)" \
        'configure it: bash skills/control-plane/setup.sh --phone-sid <intercom-session-id>' || return 0
      ;;
    *)
      record_status "$id" 'controlplane' 'FAIL' \
        "broken — $CP_PHONE_CAUSE: chiefd cannot use the setting, pages nothing, and reports 'phone channel not configured' once (SPEC-064 AC3/AC6)" \
        'fix the setting, then run: bash skills/control-plane/setup.sh --phone-sid <intercom-session-id>' || return 0
      ;;
  esac
  return 0
}

cp_row_unit() {
  # cp_row_unit <service> — the unit is-active row (AC1). Phase 1 ships the
  # chiefd unit only (SPEC-043 M5), so this row has one caller.
  local svc="$1" id="controlplane.units" unit state enabled rc=0
  unit=$(cp_unit_name "$svc")
  id="$id.$svc"
  cp_row_guard "$id" || return 0
  if ! command -v systemctl >/dev/null 2>&1; then
    record_status "$id" 'controlplane' 'WARN' \
      'systemctl is not on PATH — the unit state is unreadable' \
      'Linux with a systemd user manager is the only supported platform (SPEC-043 M2(b))' || return 0
    return 0
  fi
  if state=$(cp_systemctl is-active "$unit" 2>/dev/null); then rc=0; else rc=$?; fi
  state=$(cp_pf_trim "$state")
  # is-enabled exits non-zero for a disabled unit, so the read is guarded: an
  # unguarded assignment would trip errexit on the answer the row expects.
  enabled=$(cp_systemctl is-enabled "$unit" 2>/dev/null) || enabled=''
  enabled=$(cp_pf_trim "${enabled%%$'\n'*}")
  case "$state" in
    active)
      if [ "$enabled" = 'enabled' ]; then
        record_status "$id" 'controlplane' 'PASS' \
          "unit $unit is active and enabled (SPEC-043 M5)" '' || return 0
      else
        record_status "$id" 'controlplane' 'WARN' \
          "unit $unit is active but ${enabled:-not enabled} — it will not return after a reboot" \
          "systemctl --user enable --now $unit" || return 0
      fi
      return 0
      ;;
    activating)
      cp_row_absent "$id" "unit $unit is still activating" "systemctl --user status $unit" || return 0
      return 0
      ;;
  esac
  cp_row_absent "$id" \
    "unit $unit is ${state:-unreadable} (is-active exit $rc)" \
    "systemctl --user status $unit — then run: /setup control-plane" || return 0
  return 0
}

cp_served_version_read() {
  # The GET $CP_VERSION_URL read, bounded by $CP_HTTP_TIMEOUT — the identity
  # stamped into the binary that is running. Fills CP_SERVED_VERSION and
  # CP_SERVED_COMMIT (rc 0), or CP_SERVED_ERR with the reason the read cannot be
  # made (rc 1). SPEC-044 CDT-831 AC5 makes this read a verdict signal on the
  # currency row and the AC3 proof of the rollback row, not decoration.
  local tool='' body='' rc=0
  CP_SERVED_VERSION=''
  CP_SERVED_COMMIT=''
  CP_SERVED_ERR=''
  if command -v curl >/dev/null 2>&1; then
    tool='curl'
  elif command -v wget >/dev/null 2>&1; then
    tool='wget'
  else
    CP_SERVED_ERR='no HTTP client on PATH'
    return 1
  fi
  if [ "$tool" = 'curl' ]; then
    body=$(curl -fsS -m "$CP_HTTP_TIMEOUT" "$CP_VERSION_URL" 2>&1) || rc=$?
  else
    body=$(wget -q -T "$CP_HTTP_TIMEOUT" -t 1 -O - "$CP_VERSION_URL" 2>&1) || rc=$?
  fi
  if [ "$rc" -ne 0 ]; then
    CP_SERVED_ERR=$(printf 'GET %s exit %s' "$CP_VERSION_URL" "$rc")
    return 1
  fi
  CP_SERVED_VERSION=$(cp_json_field version "$body")
  CP_SERVED_COMMIT=$(cp_json_field commit "$body")
  if [ -z "$CP_SERVED_VERSION" ]; then
    CP_SERVED_ERR=$(printf 'GET %s answers no version field' "$CP_VERSION_URL")
    return 1
  fi
  return 0
}

cp_served_version_wait() {
  # The served-version read through the install's post-restart window (SPEC-044
  # CDT-832 AC5): a chiefd that is restarting refuses the connection for a
  # moment, and one read taken in that moment is a verdict the row makes too
  # early — the 2026-12-14 21:26Z incident's false FAIL on
  # controlplane.chiefd.currency. The read is retried until $CP_VERSION_WAIT
  # expires, on $CP_RIDE_POLL, and every attempt keeps its own
  # $CP_HTTP_TIMEOUT budget: the wait is restructured, no bound is widened (the
  # CDT-808 rule). Fills CP_SERVED_WAIT with the seconds spent. rc 0 on the
  # first version; rc 1 with CP_SERVED_ERR naming the failed read and the
  # elapsed wait.
  local started now
  CP_SERVED_WAIT=0
  started=$(date +%s)
  while :; do
    if cp_served_version_read; then
      CP_SERVED_WAIT=$(( $(date +%s) - started ))
      return 0
    fi
    now=$(date +%s)
    if [ $(( now - started )) -ge "$CP_VERSION_WAIT" ]; then
      break
    fi
    sleep "$CP_RIDE_POLL"
  done
  CP_SERVED_WAIT=$(( $(date +%s) - started ))
  CP_SERVED_ERR=$(printf '%s, retried for %ss against the %ss post-restart bound (SPEC-044 CDT-832 AC5)' \
    "$CP_SERVED_ERR" "$CP_SERVED_WAIT" "$CP_VERSION_WAIT")
  return 1
}

cp_served_window_clause() {
  # The bound a failed served-version read ran against (SPEC-044 CDT-832 AC5):
  # the post-restart window with its elapsed wait when this setup run restarted
  # the unit, the single read's own HTTP budget when it did not.
  if [ "$CP_RIDE_RESTARTED" -eq 1 ] && [ -n "$CP_RIDE_SAVED" ]; then
    printf 'answers no version inside the %s s post-restart window (waited %s s)' \
      "$CP_VERSION_WAIT" "$CP_SERVED_WAIT"
    return 0
  fi
  printf 'answers no version on a single GET inside %s s' "$CP_HTTP_TIMEOUT"
}

cp_served_version_clause() {
  # The version clause of the chiefd currency row (SPEC-043 CDT-678 AC2) built
  # from the last cp_served_version_read — call the read first. Every failure
  # path prints the unreadable form.
  if [ -z "$CP_SERVED_ERR" ]; then
    printf 'it serves version %s commit %s (GET %s — SPEC-043 CDT-678 AC2)' \
      "$CP_SERVED_VERSION" "${CP_SERVED_COMMIT:-unstamped}" "$CP_VERSION_URL"
    return 0
  fi
  printf 'the served version is unreadable (%s)' "$CP_SERVED_ERR"
  return 0
}

cp_row_chiefd_currency() {
  # CDT-670 AC3: the running chiefd is the installed chiefd. The unit's
  # main-process start time must not predate the installed binary's mtime — an
  # install that replaced the binary under a live unit leaves a daemon running
  # superseded code (the install restarts it, AC1; this row proves it). An
  # unreadable read is WARN, never a spurious FAIL. CDT-678 AC2 adds the
  # identity the running process serves: the verdict stays the start-vs-mtime
  # rule, the detail names the version and commit. CDT-831 AC5 supersedes
  # CDT-670 AC3's "never fails on a read it cannot make" on the served-version
  # read alone: a unit that is running (readable start time) and answers no
  # version inside $CP_HTTP_TIMEOUT is a FAIL — that read is the row's own
  # health signal, not decoration.
  local id='controlplane.chiefd.currency' unit bin mtime start served served_ok=0
  cp_row_guard "$id" || return 0
  unit=$(cp_unit_name chiefd)
  bin=$(cp_bin_path chiefd)
  if [ ! -f "$bin" ]; then
    cp_row_absent "$id" \
      "no installed chiefd binary at $bin — nothing to compare the running process with (SPEC-043 M3, CDT-670 AC3)" \
      'run: /setup control-plane (it builds and installs the binary)' || return 0
    return 0
  fi
  mtime=$(cp_file_mtime_epoch "$bin") || mtime=''
  start=$(cp_unit_start_epoch "$unit") || start=''
  # SPEC-044 CDT-832 AC5: an upgrade restart gets the bounded read. A saved
  # previous binary is what names an upgrade — a fresh install has none, and its
  # unit start is not a restart.
  if [ "$CP_RIDE_RESTARTED" -eq 1 ] && [ -n "$CP_RIDE_SAVED" ]; then
    # This setup run restarted the unit on top of a previous install: the read
    # rides the post-restart window. One read taken seconds after a restart is
    # the 21:26Z incident's false FAIL — chiefd served seconds later.
    if cp_served_version_wait; then served_ok=1; fi
  elif cp_served_version_read; then served_ok=1; fi
  served=$(cp_served_version_clause)
  if [ -z "$mtime" ] || [ -z "$start" ]; then
    record_status "$id" 'controlplane' 'WARN' \
      "chiefd currency is unreadable (binary mtime ${mtime:-unreadable}, process start ${start:-unreadable}) — the row never fails on a read it cannot make (SPEC-043 CDT-670 AC3); $served" \
      "systemctl --user show $unit -p ExecMainStartTimestamp --value" || return 0
    return 0
  fi
  if [ "$start" -ge "$mtime" ]; then
    if [ "$served_ok" -eq 0 ]; then
      cp_row_absent "$id" \
        "the running chiefd started after the installed binary was written (process start $start, binary mtime $mtime) but $served — an active chiefd that $(cp_served_window_clause) is a FAIL (SPEC-044 CDT-831 AC5, CDT-832 AC5)" \
        "systemctl --user restart $unit — then read: GET $CP_VERSION_URL" || return 0
      return 0
    fi
    record_status "$id" 'controlplane' 'PASS' \
      "the running chiefd started after the installed binary was written (process start $start, binary mtime $mtime — SPEC-043 CDT-670 AC3); $served" '' || return 0
    return 0
  fi
  cp_row_absent "$id" \
    "the running chiefd started before the installed binary was written (process start $start, binary mtime $mtime) — the unit runs a superseded binary; $served" \
    "systemctl --user restart $unit" || return 0
  return 0
}

cp_row_node_agent() {
  # The node agent binary row (SPEC-043 M6, AC1): the INSTALLED binary
  # (%h/.local/bin/node-agent, M3) answers `status-node` with exit 0. Phase 1
  # gives it no unit (M5 — the T8 replan: the verbs are
  # start|stop|status|steer|status-node, so a supervised ExecStart exits at
  # once), so the row invokes the binary by path and never asks systemd about
  # it. control-plane/dist/ is build output, never an install target, so a node
  # that has only that copy is a WARN that names the install path.
  local id='controlplane.node-agent' bin dist out rc=0
  cp_row_guard "$id" || return 0
  bin=$(cp_bin_path node-agent)
  if [ ! -x "$bin" ]; then
    dist=$(cp_dist_bin node-agent)
    if [ -x "$dist" ]; then
      cp_row_absent "$id" \
        "the installed node agent is absent: $bin (the build output $dist is not the install target, SPEC-043 M3/M6)" \
        "run: /setup control-plane (it installs the binary at $bin)" || return 0
      return 0
    fi
    cp_row_absent "$id" \
      "no node agent binary at $bin — nothing to invoke (SPEC-043 M6)" \
      'run: /setup control-plane (it builds and installs the node agent)' || return 0
    return 0
  fi
  if out=$(cp_run "$bin" status-node 2>&1); then rc=0; else rc=$?; fi
  if [ "$rc" -eq 0 ]; then
    record_status "$id" 'controlplane' 'PASS' \
      "node-agent status-node answers 0 (the installed binary, invoked by path, no unit — SPEC-043 M5/M6)" '' || return 0
    return 0
  fi
  cp_row_absent "$id" \
    "node-agent status-node exited $rc: $(cp_pf_trim "${out%%$'\n'*}")" \
    "read the node: $bin status-node — then run: /setup control-plane" || return 0
  return 0
}

cp_row_chiefd_http() {
  # The chiefd API row: an HTTP GET against the /v1 API on loopback
  # (SPEC-043 M6). A fresh unit needs a moment, so the probe retries inside a
  # deadline; --status reads once. Verify never restarts a unit (plan Risk).
  local deadline tool='' body rc=0 tries=1 i=0
  cp_row_guard 'controlplane.chiefd.api' || return 0
  if command -v curl >/dev/null 2>&1; then
    tool='curl'
  elif command -v wget >/dev/null 2>&1; then
    tool='wget'
  else
    record_status 'controlplane.chiefd.api' 'controlplane' 'WARN' \
      "no HTTP client on PATH — $CP_HTTP_URL is unreadable" \
      'install curl (this command never elevates), then re-run' || return 0
    return 0
  fi
  if [ "$CP_VERIFY_MODE" = 'install' ]; then
    tries=$CP_HTTP_WAIT
  fi
  deadline=$(( $(date +%s) + CP_HTTP_WAIT ))
  while [ "$i" -lt "$tries" ]; do
    i=$((i + 1))
    if [ "$tool" = 'curl' ]; then
      if body=$(curl -fsS -m "$CP_HTTP_TIMEOUT" -o /dev/null -w '%{http_code}' "$CP_HTTP_URL" 2>&1); then rc=0; else rc=$?; fi
    else
      if body=$(wget -q -T "$CP_HTTP_TIMEOUT" -t 1 -O /dev/null "$CP_HTTP_URL" 2>&1); then rc=0; else rc=$?; fi
    fi
    if [ "$rc" -eq 0 ]; then
      record_status 'controlplane.chiefd.api' 'controlplane' 'PASS' \
        "chiefd answers on $CP_HTTP_URL (HTTP ${body:-200}) — loopback only (SPEC-043 AC13)" '' || return 0
      return 0
    fi
    if [ "$(date +%s)" -ge "$deadline" ]; then
      break
    fi
    sleep 1
  done
  cp_row_absent 'controlplane.chiefd.api' \
    "chiefd does not answer on $CP_HTTP_URL (exit $rc: $(cp_pf_trim "${body%%$'\n'*}"))" \
    "systemctl --user status $(cp_unit_name chiefd) — then run: /setup control-plane" || return 0
  return 0
}

cp_service_cli() {
  # The host CLI the native runner spawns: node.json's command key when the node
  # names one, else the probe command (the driver's no-op default). A value with
  # whitespace is not a CLI name and falls back the same way.
  local json="${DEVTEAM_CP_NODE_JSON:-$CP_MROOT/.claude/dev-team/node.json}" name=''
  if [ -r "$json" ]; then
    name=$(cp_json_field command "$(cat "$json" 2>/dev/null)")
  fi
  name=$(cp_pf_trim "$name")
  case "$name" in
    '' | *[[:space:]]*) name="$CP_PROBE_COMMAND" ;;
  esac
  printf '%s\n' "$name"
}

cp_row_chiefd_journal() {
  # CDT-666: the board chiefd serves is the project's journal. chiefd opens
  # $DEVTEAM_MROOT/.claude/runs/run.db; an unstamped unit resolves $HOME and
  # serves an empty store beside the project's (the CDT-659 validation shape).
  # The proof is the fixed probe run: the install journaled it into
  # $MROOT/.claude/runs/run.db, so a board that names it is that journal.
  local id='controlplane.chiefd.journal' tool='' body='' rc=0 db
  cp_row_guard "$id" || return 0
  if command -v curl >/dev/null 2>&1; then
    tool='curl'
  elif command -v wget >/dev/null 2>&1; then
    tool='wget'
  else
    record_status "$id" 'controlplane' 'WARN' \
      "no HTTP client on PATH — $CP_HTTP_URL is unreadable" \
      'install curl (this command never elevates), then re-run' || return 0
    return 0
  fi
  db="${DEVTEAM_MROOT:-$CP_MROOT}/.claude/runs/run.db"
  if [ "$tool" = 'curl' ]; then
    if body=$(curl -fsS -m "$CP_HTTP_TIMEOUT" "$CP_HTTP_URL" 2>&1); then rc=0; else rc=$?; fi
  else
    if body=$(wget -q -T "$CP_HTTP_TIMEOUT" -t 1 -O - "$CP_HTTP_URL" 2>&1); then rc=0; else rc=$?; fi
  fi
  if [ "$rc" -ne 0 ]; then
    cp_row_absent "$id" \
      "GET $CP_HTTP_URL failed (exit $rc): $(cp_pf_trim "${body%%$'\n'*}")" \
      "systemctl --user status $(cp_unit_name chiefd) — then run: /setup control-plane" || return 0
    return 0
  fi
  if printf '%s' "$body" | grep -qF -e "\"run_id\":\"$CP_PROBE_RUN_ID\""; then
    record_status "$id" 'controlplane' 'PASS' \
      "the served journal is the project's — GET $CP_HTTP_URL answers the probe run from $db (SPEC-043 M5, CDT-666)" '' || return 0
    return 0
  fi
  cp_row_absent "$id" \
    "GET $CP_HTTP_URL answers no $CP_PROBE_RUN_ID row — chiefd serves a journal that is not $db" \
    "the unit must carry Environment=\"DEVTEAM_MROOT=$CP_MROOT\" and WorkingDirectory=$CP_MROOT — then run: /setup control-plane" || return 0
  return 0
}

cp_row_service_env() {
  # CDT-666: the env the unit stamped. chiefd resolves its journal and its plugin
  # root from $DEVTEAM_MROOT, and the native runner spawns the host CLI by name
  # through the service PATH — the systemd user default misses the user CLI dirs,
  # so an unstamped unit refuses with `executable file not found in $PATH`.
  local id='controlplane.chiefd.env' unit envline='' rc=0 mroot_want pathval='' cli resolved=''
  cp_row_guard "$id" || return 0
  if ! command -v systemctl >/dev/null 2>&1; then
    record_status "$id" 'controlplane' 'WARN' \
      'systemctl is not on PATH — the service env is unreadable' \
      'Linux with a systemd user manager is the only supported platform (SPEC-043 M2(b))' || return 0
    return 0
  fi
  unit=$(cp_unit_name chiefd)
  if envline=$(cp_systemctl show "$unit" -p Environment 2>&1); then rc=0; else rc=$?; fi
  if [ "$rc" -ne 0 ]; then
    cp_row_absent "$id" \
      "systemctl --user show $unit -p Environment failed (exit $rc): $(cp_pf_trim "${envline%%$'\n'*}")" \
      "systemctl --user status $unit — then run: /setup control-plane" || return 0
    return 0
  fi
  envline=$(printf '%s\n' "$envline" | sed -n 's/^Environment=//p' | head -n 1)
  mroot_want="${DEVTEAM_MROOT:-$CP_MROOT}"
  case "$envline" in
    *"DEVTEAM_MROOT=$mroot_want"*) ;;
    *)
      cp_row_absent "$id" \
        "the service env carries no DEVTEAM_MROOT=$mroot_want (Environment=${envline:-empty}) — the journal and the plugin root resolve outside the project" \
        'run: /setup control-plane — the unit stamps WorkingDirectory and Environment="DEVTEAM_MROOT" (SPEC-043 M5, CDT-666)' || return 0
      return 0
      ;;
  esac
  pathval=$(printf '%s' "$envline" | sed -n 's/.*PATH=\([^ ]*\).*/\1/p')
  if [ -z "$pathval" ]; then
    cp_row_absent "$id" \
      'the service env carries no PATH — the runner spawn gets the systemd user default' \
      'run: /setup control-plane — the unit stamps the user CLI dirs that exist (CDT-666)' || return 0
    return 0
  fi
  cli=$(cp_service_cli)
  # The CLI name reaches bash as argv, never as code (AGENTS.md: untrusted input
  # is never code), so the lookup reads the way the service's exec does. The
  # helper interpreter is named by absolute path (cf. skills/intercom/test.sh:142):
  # `env` resolves its utility in the NEW PATH, and the stamped service PATH
  # carries no /bin — on macOS bash lives only there, so a bare
  # `env PATH=… bash` dies 127 before the lookup runs.
  if resolved=$(cp_run env "PATH=$pathval" "${BASH:-/bin/bash}" -c 'command -v -- "$1"' _ "$cli" 2>/dev/null) && [ -n "$resolved" ]; then
    record_status "$id" 'controlplane' 'PASS' \
      "the service env carries DEVTEAM_MROOT and PATH=$pathval — the host CLI $cli resolves at $resolved (SPEC-043 M5, CDT-666)" '' || return 0
    return 0
  fi
  cp_row_absent "$id" \
    "the host CLI $cli does not resolve in the service PATH ($pathval) — the native spawn refuses with: executable file not found in \$PATH" \
    'run: /setup control-plane — it stamps every user CLI dir that exists into the unit PATH (CDT-666)' || return 0
  return 0
}

cp_row_probe() {
  # The probe row: the journal state of the fixed run id, never
  # `node-agent status` rc alone (spec § Q1a — status answers 0 for a run that
  # never existed).
  local rc=0 st
  cp_row_guard 'controlplane.probe' || return 0
  if cp_state_read; then
    rc=0
  else
    rc=$?
  fi
  case "$rc" in
    2)
      cp_row_absent 'controlplane.probe' \
        "the probe state is unreadable: ${CP_STATE_ERR:-the journal CLI failed}" \
        'run: /setup control-plane (it builds control-plane/dist/journalctl)' || return 0
      CP_PROBE_START_RC='unreadable'
      return 0
      ;;
    1 | 3)
      # rc 1: the fixed id has no rows. rc 3: there is no journal database, so
      # the read was skipped — the journal CLI creates a database on open and
      # --status writes nothing (SPEC-043 M1).
      if [ "$CP_VERIFY_MODE" = 'status' ]; then
        if [ "$rc" -eq 3 ]; then
          cp_row_absent 'controlplane.probe' \
            "${CP_STATE_ERR:-no journal database} — a fresh node has no probe to report (--status creates nothing, SPEC-043 M1)" \
            'run: /setup control-plane (the install runs the probe)' || return 0
        else
          cp_row_absent 'controlplane.probe' \
            "no probe run in the journal — the fixed id $CP_PROBE_RUN_ID has no rows" \
            'run: /setup control-plane (the install runs the probe)' || return 0
        fi
        CP_PROBE_START_RC='not-run'
        return 0
      fi
      cp_probe_start || :
      if [ "$CP_PROBE_START_RC" != '0' ]; then
        cp_row_absent 'controlplane.probe' \
          "node-agent start refused (exit ${CP_PROBE_START_RC:-?}): $(cp_pf_trim "${CP_PROBE_START_OUT%%$'\n'*}")" \
          'a terminal id, a live lease, and a halt state each refuse a start — read it: control-plane/dist/journalctl read --run-id --state' \
          || return 0
        record_status 'controlplane.probe.fix' 'controlplane' 'WARN' \
          'never run node-agent stop against the fixed probe id' \
          'a stop lands the id in halted:operator_halt, which the agent never resumes (SPEC-043 M11, spec § Q1b)' || return 0
        return 0
      fi
      # start finished: the trivial command completes inside start (spec § Q1).
      if cp_state_read; then
        rc=0
      else
        rc=$?
      fi
      if [ "$rc" -ne 0 ]; then
        cp_row_absent 'controlplane.probe' \
          "the probe started, but its journal state is unreadable: ${CP_STATE_ERR:-no answer}" \
          'run: /setup control-plane' || return 0
        return 0
      fi
      ;;
  esac
  st="$CP_STATE_STATUS"
  if [ "$st" = 'running' ] && [ "$CP_VERIFY_MODE" = 'install' ] && cp_probe_lease_expired; then
    # SPEC-043 M12, spec § Q1a: the lease is past last heartbeat +
    # stall_limit_s, so its owner is dead and the takeover start is allowed —
    # exactly one, which acquires the lease and closes the pending intent
    # (one run, not two). There is still no `stop` (spec § Q1b).
    record_status 'controlplane.probe.lease' 'controlplane' 'WARN' \
      "the probe lease is dead (owner ${CP_STATE_OWNER:-unknown}, last heartbeat ${CP_STATE_HEARTBEAT:-unreadable}, stall limit ${CP_STATE_LIMIT:-$CP_PROBE_LEASE_LIMIT_DEFAULT} s) — running the takeover start (SPEC-043 M12)" \
      'read it: control-plane/dist/journalctl read --run-id devteam-setup-probe --events' || return 0
    cp_probe_start || :
    if [ "$CP_PROBE_START_RC" = '0' ] && ! cp_state_read; then
      cp_row_absent 'controlplane.probe' \
        "the takeover start ran, but its journal state is unreadable: ${CP_STATE_ERR:-no answer}" \
        'run: /setup control-plane' || return 0
      return 0
    fi
    st="$CP_STATE_STATUS"
  fi
  if [ "$CP_STATE_TERMINAL" -eq 1 ]; then
    if [ "$st" = 'completed' ]; then
      record_status 'controlplane.probe' 'controlplane' 'PASS' \
        "probe run $CP_PROBE_RUN_ID: journal state completed (agent + journal + spawn proven; no second start — SPEC-043 M12)" '' || return 0
      return 0
    fi
    cp_row_absent 'controlplane.probe' \
      "probe run $CP_PROBE_RUN_ID is terminal in state '${st:-unknown}'" \
      'read the run: control-plane/dist/journalctl read --run-id --events' || return 0
    return 0
  fi
  if [ "$st" = 'running' ]; then
    record_status 'controlplane.probe' 'controlplane' 'WARN' \
      "$(cp_probe_lease_line)" \
      "read it: control-plane/dist/journalctl read --run-id $CP_PROBE_RUN_ID --state" || return 0
    CP_PROBE_START_RC='not-started'
    return 0
  fi
  cp_row_absent 'controlplane.probe' \
    "probe run $CP_PROBE_RUN_ID reads journal state '${st:-unknown}', not completed" \
    'read it: control-plane/dist/journalctl read --run-id --state' || return 0
  return 0
}

cp_row_hygiene() {
  # AC13: after `start` returns, no runner process, no pidfile, no container.
  # The completion path reaps the child and removes the pidfile (spec § Q1b).
  local pf pid rc=0 names s1='PASS' s2='PASS' detail=''
  cp_row_guard 'controlplane.probe.hygiene' || return 0
  # The condition is a property of the node, so it is checked after this run
  # started the probe and on the idempotent path (a terminal probe id) alike —
  # SPEC-043 M12 asks the second run for the same verdict as the first.
  if [ "$CP_PROBE_START_RC" != '0' ] && [ "$CP_STATE_TERMINAL" -ne 1 ]; then
    record_status 'controlplane.probe.hygiene' 'controlplane' 'SKIP' \
      'no hygiene check — this run did not start the probe (SPEC-043 AC13)' '' || return 0
    return 0
  fi
  pf=$(cp_probe_pidfile)
  if [ -e "$pf" ]; then
    pid=$(cp_pf_trim "$(head -n 1 "$pf" 2>/dev/null)")
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      s1='FAIL'
      detail="the probe runner is still alive (pid $pid, pidfile $pf)"
    else
      s1='WARN'
      detail="a stale pidfile survived the probe: $pf (pid ${pid:-unreadable} is not live)"
    fi
  fi
  if command -v docker >/dev/null 2>&1; then
    if names=$(portable_with_timeout "$CP_DOCKER_PS_TIMEOUT" docker ps --format '{{.Names}}' 2>/dev/null); then
      rc=0
    else
      rc=$?
    fi
    if [ "$rc" -ne 0 ]; then
      s2='WARN'
      detail="${detail:+$detail; }docker ps answered nothing (exit $rc) — no container check"
    elif printf '%s\n' "$names" | grep -qF -- "$CP_PROBE_RUN_ID" 2>/dev/null; then
      s2='FAIL'
      detail="${detail:+$detail; }a container named for the probe run is still up"
    fi
  fi
  if [ "$s1" = 'PASS' ] && [ "$s2" = 'PASS' ]; then
    record_status 'controlplane.probe.hygiene' 'controlplane' 'PASS' \
      "no leftover runner process, pidfile, or container for $CP_PROBE_RUN_ID (SPEC-043 AC13)" '' || return 0
    return 0
  fi
  if [ "$s1" = 'FAIL' ] || [ "$s2" = 'FAIL' ]; then
    cp_row_absent 'controlplane.probe.hygiene' \
      "$detail" \
      "read it: control-plane/dist/journalctl read --run-id $CP_PROBE_RUN_ID --events" || return 0
    return 0
  fi
  # A hygiene condition that only removes evidence (a stale pidfile, an
  # unreadable docker ps) is WARN: the run is not proven dirty (SPEC-022 M3).
  record_status 'controlplane.probe.hygiene' 'controlplane' 'WARN' \
    "$detail" \
    "read it: control-plane/dist/journalctl read --run-id $CP_PROBE_RUN_ID --events" || return 0
  return 0
}

cp_row_runner() {
  # AC6: the resolved runner selection, read-only. This row never writes
  # node.json or $DEVTEAM_RUNNER (SPEC-043 MUST NOT).
  cp_row_guard 'controlplane.runner' || return 0
  if [ -z "$CP_RUNNER" ]; then
    record_status 'controlplane.runner' 'controlplane' 'WARN' \
      'the runner selection is unresolved' \
      'set the runner key to native or container in .claude/dev-team/node.json (SPEC-043 M2(g))' || return 0
    return 0
  fi
  record_status 'controlplane.runner' 'controlplane' 'PASS' \
    "runner=$CP_RUNNER (source: $CP_RUNNER_SOURCE) — read-only, never written (SPEC-043 AC6)" '' || return 0
  return 0
}

cp_row_linger() {
  # SPEC-043 M10 / AC10: print the exact enable-linger line and take the
  # operator answer. This command never executes sudo.
  local user val rc=0 out
  cp_row_guard 'controlplane.linger' || return 0
  user=${USER:-}
  if [ -z "$user" ]; then
    user=$(id -un 2>/dev/null) || user=''
  fi
  if ! command -v loginctl >/dev/null 2>&1; then
    record_status 'controlplane.linger' 'controlplane' 'WARN' \
      'loginctl is not available — the linger state is unreadable' \
      'install systemd, then re-run (SPEC-043 M10)' || return 0
    return 0
  fi
  if out=$(loginctl show-user "${user:-current}" -p Linger 2>/dev/null); then rc=0; else rc=$?; fi
  if [ "$rc" -ne 0 ]; then
    record_status 'controlplane.linger' 'controlplane' 'WARN' \
      "loginctl show-user '${user:-current}' -p Linger failed (exit $rc)" \
      "start the systemd user manager, then re-run (SPEC-043 M10)" || return 0
    return 0
  fi
  # T0 § Q2: one `Key=value` line, no leading whitespace.
  val=$(cp_pf_lower "$(cp_pf_trim "$(printf '%s\n' "$out" | sed -n 's/^Linger=//p' | head -n 1)")")
  case "$val" in
    yes | 1 | true)
      record_status 'controlplane.linger' 'controlplane' 'PASS' \
        'linger is on — the user units outlive the login session (SPEC-043 M10)' '' || return 0
      return 0
      ;;
    no | 0 | false)
      record_status 'controlplane.linger' 'controlplane' 'WARN' \
        "linger is off for ${user:-current}: the user units stop when the login session ends" \
        "sudo loginctl enable-linger \"${user:-current}\" (the operator runs this — SPEC-043 M10)" || return 0
      cp_ask_linger || return 0
      return 0
      ;;
  esac
  record_status 'controlplane.linger' 'controlplane' 'WARN' \
    "linger answered '${val:-nothing}' — the state is unreadable" \
    "loginctl show-user \"${user:-current}\" -p Linger" || return 0
  return 0
}

cp_ask_linger() {
  # M10's documented continue/skip answer. A driver with no terminal never
  # blocks: it continues and leaves the row WARN (host portability, AGENTS.md).
  # CP_ASSUME_TTY=1 asks the question on a pipe — the mode hermetic suites and
  # an operator driving the flow through a wrapper use.
  local ans=''
  if [ ! -t 0 ] && [ "${CP_ASSUME_TTY:-0}" != '1' ]; then
    printf 'no terminal for the M10 answer — continuing, the linger row stays WARN\n'
    return 0
  fi
  printf 'answer: [y] continue the verify table, [s] skip the remaining rows: '
  if ! IFS= read -r ans; then
    # A pipe that closes without a final newline still carries the answer.
    [ -n "$ans" ] || ans='s'
  fi
  case "$ans" in
    y | Y | yes | continue)
      printf 'continuing without linger (SPEC-043 M10)\n'
      ;;
    *)
      CP_VERIFY_STOP=1
      printf 'skipping the remaining rows at the operator request (SPEC-043 M10)\n'
      ;;
  esac
  return 0
}

cp_row_wsl_systemd() {
  # AC7(a): verifiable from inside WSL — T1's registered check answers it.
  cp_row_guard 'controlplane.wsl2.systemd' || return 0
  if [ "$CP_PLATFORM" != 'wsl2' ]; then
    record_status 'controlplane.wsl2.systemd' 'controlplane' 'SKIP' \
      'not WSL2 — the Windows auto-start rows do not apply' '' || return 0
    return 0
  fi
  if cp_pf_wsl_conf >/dev/null 2>&1; then
    record_status 'controlplane.wsl2.systemd' 'controlplane' 'PASS' \
      "[boot] systemd=true is set in ${DEVTEAM_CP_WSLCONF:-/etc/wsl.conf} (SPEC-043 AC7(a))" '' || return 0
    return 0
  fi
  cp_row_absent 'controlplane.wsl2.systemd' \
    "[boot] systemd=true is not set in ${DEVTEAM_CP_WSLCONF:-/etc/wsl.conf}" \
    'add [boot] systemd=true to /etc/wsl.conf, then run: wsl.exe --shutdown (from Windows)' || return 0
  return 0
}

cp_row_wsl_autostart() {
  # AC7(b): the Windows Task Scheduler logon task — never verifiable from
  # inside WSL, so it is WARN with the exact operator step (SPEC-043 M8).
  local distro
  cp_row_guard 'controlplane.wsl2.autostart' || return 0
  if [ "$CP_PLATFORM" != 'wsl2' ]; then
    record_status 'controlplane.wsl2.autostart' 'controlplane' 'SKIP' \
      'not WSL2 — the Windows auto-start rows do not apply' '' || return 0
    return 0
  fi
  distro=${WSL_DISTRO_NAME:-<distro-name>}
  record_status 'controlplane.wsl2.autostart' 'controlplane' 'WARN' \
    'the WSL logon task lives on the Windows side and cannot be read from inside WSL — the node will not start WSL at logon until the operator adds it (SPEC-043 M8(b))' \
    "Windows PowerShell: schtasks /Create /TN dev-team-wsl-start /TR \"wsl.exe -d $distro --exec /bin/true\" /SC ONLOGON" || return 0
  return 0
}

cp_row_wsl_idle() {
  # AC7(c): `.wslconfig` idle shutdown. The distro key is primary (vendor-
  # documented everywhere, T0 § Q3); the VM key is Windows 11 only and its -1
  # value is vendor-undocumented.
  cp_row_guard 'controlplane.wsl2.idletimeout' || return 0
  if [ "$CP_PLATFORM" != 'wsl2' ]; then
    record_status 'controlplane.wsl2.idletimeout' 'controlplane' 'SKIP' \
      'not WSL2 — the Windows auto-start rows do not apply' '' || return 0
    return 0
  fi
  record_status 'controlplane.wsl2.idletimeout' 'controlplane' 'WARN' \
    '%UserProfile%\.wslconfig is on the Windows side and cannot be read from inside WSL: an idle distro is shut down, and with it systemd, the user manager, and the node agent (SPEC-043 M8(c))' \
    'Windows, in %UserProfile%\.wslconfig: add [general] instanceIdleTimeout=-1 (the distro timer, -1 disables auto-shutdown); on Windows 11 also [wsl2] vmIdleTimeout=-1 (the -1 value is vendor-undocumented for that key); then run: wsl.exe --shutdown' || return 0
  return 0
}

# ---------------------------------------------------------------------------
# The upgrade ride: runs riding through a chiefd restart (SPEC-044 CDT-829)
# ---------------------------------------------------------------------------
# chiefd supervises a run through the run's shim (control-plane/shim — a
# process supervisor, not the glossary's Deprecation-stub alias). A restart
# therefore costs the run nothing: the new chiefd reconnects to each live shim
# at startup and reattaches as the run's client. This section is the operator's
# half of AC3/AC4: what was riding before the replace must be riding after it,
# inside a bound, and a verify FAIL rolls the binary back.

cp_shim_socket() { # cp_shim_socket <run-id> — the run's shim socket path (AC7 layout)
  printf '%s/.claude/runs/shim/%s/shim.sock\n' "${DEVTEAM_MROOT:-$CP_MROOT}" "$1"
}

cp_ride_journal_ids() {
  # cp_ride_journal_ids — the runs the run journal itself names as active
  # (`running` / `claimed`), read with the enumeration verb of the journal CLI
  # this install built (SPEC-044 ### CDT-889 AC3). One run id per line on stdout.
  # rc 0 is a read set — it may be empty; rc 1 is a read that failed, which the
  # snapshot records as an unreadable snapshot and never folds into an empty set.
  local bin db rc=0 val
  bin=$(cp_dist_bin journalctl)
  if [ ! -x "$bin" ]; then
    return 1
  fi
  db=$(cp_probe_db)
  if [ ! -f "$db" ]; then
    # No journal file yet is a readable empty read, not a failed one: the real
    # CLI opens (creating) the file it is pointed at and prints nothing with
    # exit 0 for a journal with no rows (control-plane/cmd/journalctl —
    # TestListOnAnEmptyJournalIsReadable). A fresh node has no run riding, and
    # the ride row prints "no run was riding" for it (SPEC-044 ### CDT-889 AC3).
    return 0
  fi
  if val=$(cp_run "$bin" list --db "$db" 2>&1); then rc=0; else rc=$?; fi
  if [ "$rc" -ne 0 ]; then
    printf 'control-plane: journalctl list on %s failed (exit %d): %s\n' \
      "$db" "$rc" "$(printf '%s' "$val" | tr '\n' ' ')" >&2
    return 1
  fi
  # One NDJSON row per run: {"run_id":"…","state":"running"}. The active states
  # are the set the snapshot has named since CDT-831 AC4. The read is ERE so the
  # alternation is portable (`-E`), not a GNU-sed BRE extension.
  printf '%s\n' "$val" | sed -nE \
    -e 's/^\{"run_id":"([^"]*)","state":"(running|claimed)".*$/\1/p'
  return 0
}

cp_ride_board_ids() {
  # cp_ride_board_ids — the runs the chiefd board lists whose journal state is
  # active. The fallback enumeration: the board is a served view, so a run the
  # board never showed is missing from it (SPEC-044 ### CDT-889 AC3 names the
  # journal read as the primary one). rc 1 the board read failed · rc 2 the
  # board answered but a run's own state read failed, so the set it names is
  # short of that run — the snapshot records it as an unreadable read, never as
  # a complete one.
  local rc=0 body rid val st stfailed=0
  if ! command -v curl >/dev/null 2>&1; then
    return 1
  fi
  if body=$(curl -fsS -m "$CP_HTTP_TIMEOUT" "$CP_HTTP_URL" 2>&1); then rc=0; else rc=$?; fi
  if [ "$rc" -ne 0 ] || [ -z "$body" ]; then
    return 1
  fi
  for rid in $(printf '%s' "$body" \
    | grep -o -e '"run_id":"[^"]*"' \
    | sed -e 's/^"run_id":"//' -e 's/"$//' | sort -u); do
    # The state read is the journal CLI this run just built (AC1). A run this
    # read cannot name is a per-run read failure the snapshot must record —
    # dropping it silently would let the board claim it named every run it could.
    val=''
    st=''
    if val=$(cp_run_state_json "$rid"); then
      st=$(cp_json_field status "$val")
    else
      stfailed=1
    fi
    case "$st" in
      running | claimed) printf '%s\n' "$rid" ;;
    esac
  done
  if [ "$stfailed" -ne 0 ]; then
    return 2
  fi
  return 0
}

cp_ride_snapshot() {
  # CDT-829 AC3, the pre-replace half: record the runs chiefd serves as riding,
  # the seq each one's journal had reached (the AC3 discriminator reads the rows
  # that land AFTER this moment), and save the binary the AC4 rollback restores.
  # SPEC-044 CDT-831 narrows and hardens that snapshot:
  #   AC4 — a run is riding only when its journal state is active HERE
  #         (`running`/`claimed`); a terminal run the board also lists is out,
  #         and a state this snapshot cannot read names no rider.
  #   AC2 — the run journal (`cp_probe_db`) is copied beside the saved binary
  #         BEFORE the install replaces the binary and restarts the unit, so the
  #         rollback restores a journal the saved chiefd can open. A copy that
  #         fails is recorded and refuses the rollback.
  # SPEC-044 CDT-840 AC4 adds the scope record: each rider's shim scope units are
  # named here, because systemd frees a stopped transient scope and the ride
  # check cannot discover one by listing units after the restart.
  # SPEC-044 ### CDT-889 AC3 makes the set the journal's own: it is enumerated
  # with `journalctl list`, so a run the board never showed is named, and a
  # snapshot read that fails (journal, board, or per-run state) is recorded in
  # CP_RIDE_SNAPSHOT and FAILs the ride row naming the unreadable read. An
  # unreadable read never reads as "nothing riding".
  local bin rid rows seq db u ids brc
  CP_RIDE_IDS=''
  CP_RIDE_SNAPSHOT=''
  CP_RIDE_BASE=''
  CP_RIDE_SCOPES=''
  CP_RIDE_SAVED=''
  CP_RIDE_SAVED_DB=''
  CP_RIDE_DB_UNCOPYABLE=0
  CP_RIDE_PREOPEN_SEQ=''
  CP_RIDE_PREOPEN_SCHEMA=''
  CP_RIDE_STOP_DB=''
  db=$(cp_probe_db)
  if [ -f "$db" ]; then
    # The copy goes first: the new chiefd must never open the journal before the
    # pre-migration bytes are safe (AC2). No journal database at all is a fresh
    # node — there is no schema to restore, so it is not a copy failure.
    if CP_RIDE_SAVED_DB=$(mktemp "${TMPDIR:-/tmp}/dev-team-run-db-previous.XXXXXX") &&
      cp_db_copy "$db" "$CP_RIDE_SAVED_DB"; then
      # SPEC-044 CDT-832 AC3: the copy's own reading is the row-move's bound and
      # the schema the restored binary must open. Unreadable is carried as empty
      # and the rollback chooses the arm that needs no schema claim.
      CP_RIDE_PREOPEN_SEQ=$(cp_db_max_seq "$CP_RIDE_SAVED_DB") || CP_RIDE_PREOPEN_SEQ=''
      CP_RIDE_PREOPEN_SCHEMA=$(cp_db_schema_version "$CP_RIDE_SAVED_DB") ||
        CP_RIDE_PREOPEN_SCHEMA=''
    else
      printf 'control-plane: the run journal %s could not be copied — a failed upgrade cannot roll back (SPEC-044 CDT-831 AC2).\n' "$db" >&2
      if [ -n "$CP_RIDE_SAVED_DB" ]; then
        rm -f -- "$CP_RIDE_SAVED_DB" || true
      fi
      CP_RIDE_SAVED_DB=''
      CP_RIDE_DB_UNCOPYABLE=1
    fi
  fi
  # SPEC-044 ### CDT-889 AC3: the pre-restart set is the journal's own run set.
  # A journal enumeration that cannot be read is recorded as an unreadable
  # snapshot — the row names it and FAILs — and the board read names the runs it
  # can, so no run is dropped on the floor. A readable enumeration with no
  # active run is the one set "no run was riding" may print for.
  ids=''
  if ids=$(cp_ride_journal_ids); then
    :
  else
    CP_RIDE_SNAPSHOT="the run journal's own run set (journalctl list on $db)"
    # The rc is taken without `!`: for a negated pipeline bash reports the
    # negated status in $?, which would read a per-run read failure (2) as 0.
    brc=0
    if ids=$(cp_ride_board_ids); then
      brc=0
    else
      brc=$?
    fi
    case "$brc" in
      0)
        CP_RIDE_SNAPSHOT="$CP_RIDE_SNAPSHOT is unreadable; the chiefd board read named the runs it could"
        ;;
      2)
        CP_RIDE_SNAPSHOT="$CP_RIDE_SNAPSHOT is unreadable; the chiefd board read named the runs it could and a riding run's own state read failed with it, so that run is named by no read at all"
        ;;
      *)
        CP_RIDE_SNAPSHOT="$CP_RIDE_SNAPSHOT is unreadable and the chiefd board read failed with it"
        ids=''
        ;;
    esac
  fi
  for rid in $ids; do
    CP_RIDE_IDS="$CP_RIDE_IDS$rid "
  done
  for rid in $CP_RIDE_IDS; do
    seq=0
    if rows=$(cp_run_events "$rid"); then
      seq=$(printf '%s\n' "$rows" | tail -n 1 \
        | sed -n 's/^{"seq":\([0-9][0-9]*\).*/\1/p')
      case "$seq" in
        '' | *[!0-9]*) seq=0 ;;
      esac
    fi
    CP_RIDE_BASE="$CP_RIDE_BASE$rid $seq
"
  done
  for rid in $CP_RIDE_IDS; do
    # SPEC-044 CDT-840 AC4: name each rider's shim scope units HERE, while they
    # stand. systemd frees a stopped transient scope, so the ride check cannot
    # discover a scope the takeover ended by listing units after the restart —
    # the pre-restart record is the only place that unit name exists. The record
    # is the UNIT NAME alone, read off each line (SPEC-044 CDT-880 AC1): a
    # `list-units` row spliced into the record would later be asked about as if
    # it were a unit, and an active scope would read as ended.
    while IFS= read -r u || [ -n "$u" ]; do
      [ -n "$u" ] || continue
      CP_RIDE_SCOPES="$CP_RIDE_SCOPES$rid $u
"
    done <<UNITS
$(cp_shim_scope_units "$rid")
UNITS
  done
  bin=$(cp_bin_path chiefd) || return 0
  if [ ! -f "$bin" ]; then
    return 0
  fi
  CP_RIDE_SAVED=$(mktemp "${TMPDIR:-/tmp}/dev-team-chiefd-previous.XXXXXX") || return 0
  if ! cp -- "$bin" "$CP_RIDE_SAVED"; then
    printf 'control-plane: the previous chiefd binary could not be saved — a failed upgrade cannot roll back (SPEC-044 CDT-829 AC4).\n' >&2
    rm -f -- "$CP_RIDE_SAVED"
    CP_RIDE_SAVED=''
  fi
  return 0
}

cp_ride_cleanup() {
  # The saved binary and the saved journal are the AC4 rollback's payload; once
  # the verify table has rendered (rolled back or not), they have no further use.
  if [ -n "$CP_RIDE_SAVED" ]; then
    rm -f "$CP_RIDE_SAVED" || return 1
    CP_RIDE_SAVED=''
  fi
  if [ -n "$CP_RIDE_SAVED_DB" ]; then
    rm -f "$CP_RIDE_SAVED_DB" || return 1
    CP_RIDE_SAVED_DB=''
  fi
  if [ -n "$CP_RIDE_STOP_DB" ]; then
    rm -f "$CP_RIDE_STOP_DB" || return 1
    CP_RIDE_STOP_DB=''
  fi
  return 0
}

cp_run_state_json() { # cp_run_state_json <run-id> — the journal state; rc 1 unreadable
  local bin db rc=0 val
  bin=$(cp_dist_bin journalctl)
  if [ ! -x "$bin" ]; then
    return 1
  fi
  db=$(cp_probe_db)
  if [ ! -f "$db" ]; then
    return 1
  fi
  if val=$(cp_run "$bin" read --run-id "$1" --state --db "$db" 2>/dev/null); then rc=0; else rc=$?; fi
  if [ "$rc" -ne 0 ] || [ -z "$val" ]; then
    return 1
  fi
  printf '%s\n' "$val"
  return 0
}

cp_run_events() { # cp_run_events <run-id> — the run's journal rows as NDJSON; rc 1 unreadable
  local bin db rc=0 val
  bin=$(cp_dist_bin journalctl)
  if [ ! -x "$bin" ]; then
    return 1
  fi
  db=$(cp_probe_db)
  if [ ! -f "$db" ]; then
    return 1
  fi
  if val=$(cp_run "$bin" read --run-id "$1" --events --db "$db" 2>/dev/null); then rc=0; else rc=$?; fi
  if [ "$rc" -ne 0 ] || [ -z "$val" ]; then
    return 1
  fi
  printf '%s\n' "$val"
  return 0
}

# cp_run_has_session <run-id> — 0 when any journal row carries agent.session,
# 1 when the readable journal has none, 2 when the journal cannot be read. The
# ride WARN is only for the last-but-one proof: an unreadable journal stays a
# FAIL rather than being guessed sessionless.
cp_run_has_session() {
  local rows
  rows=$(cp_run_events "$1") || return 2
  if printf '%s\n' "$rows" | grep -Eq '"effect"[[:space:]]*:[[:space:]]*"agent\.session"'; then
    return 0
  fi
  return 1
}

# cp_ride_halt_verdict <run-id> <reason> — normalize one halted ride verdict.
# A readable journal with no agent.session row makes handshake_failed the
# sessionless state; an unreadable proof stays an ordinary halt.
cp_ride_halt_verdict() {
  local rid=$1 reason=$2 session_rc
  if [ "$reason" = 'handshake_failed' ]; then
    if cp_run_has_session "$rid"; then
      printf 'halted:%s\n' "$reason" || return 1
      return 0
    else
      session_rc=$?
      if [ "$session_rc" -eq 1 ]; then
        printf 'sessionless_halted:%s\n' "$reason" || return 1
        return 0
      fi
    fi
  fi
  printf 'halted:%s\n' "$reason"
}

# cp_ride_verdict_class <verdict> — the one classification shared by the ride
# row and rollback. `sessionless` is a state of a halted verdict, not a second
# dispatch vocabulary at each caller.
cp_ride_verdict_class() {
  case "$1" in
    sessionless_halted:handshake_failed) printf 'sessionless\n' ;;
    halted:*) printf 'halted\n' ;;
    *) printf '%s\n' "$1" ;;
  esac
}

cp_ride_base() { # cp_ride_base <run-id> — the run's newest journal seq before the restart
  local rid base
  while IFS=' ' read -r rid base || [ -n "$rid" ]; do
    [ "$rid" = "$1" ] || continue
    case "$base" in
      '' | *[!0-9]*) break ;;
    esac
    printf '%s\n' "$base"
    return 0
  done <<BASE
$CP_RIDE_BASE
BASE
  printf '0\n'
  return 0
}

cp_ride_road() {
  # cp_ride_road <ndjson rows> <baseline seq> — the road the restarted chiefd
  # took for one run, read from its rows after the baseline:
  #   adopted   the adoption's stint label `adopted attempt N` (SPEC-044 CDT-829
  #             AC2) — the same runner, the same attempt
  #   fallback  a fresh `agent.start` effect — the CDT-660 re-spawn, attempt N+1
  #   reloaded  the resume's `agent.continue` pair (SPEC-054 AC8): that pair
  #             rides the `session/load` route alone, so its rows are the
  #             journal's evidence that the journaled session was reloaded and
  #             given its continue turn (SPEC-044 ### CDT-889 AC3)
  #   (empty)   the rows name no road yet
  # The newest road row wins: a run whose rows carry both met two chiefd roads.
  local row seq road=''
  while IFS= read -r row || [ -n "$row" ]; do
    [ -n "$row" ] || continue
    seq=$(printf '%s' "$row" | sed -n 's/^{"seq":\([0-9][0-9]*\).*/\1/p')
    [ -n "$seq" ] || continue
    if [ "$seq" -le "$2" ]; then
      continue
    fi
    case "$row" in
      *'"kind":"stint_started"'*'"label":"adopted attempt '*) road='adopted' ;;
      *'"effect":"agent.continue"'*) road='reloaded' ;;
      *'"effect":"agent.start"'*) road='fallback' ;;
    esac
  done <<ROWS
$1
ROWS
  printf '%s\n' "$road"
  return 0
}

cp_run_ride() {
  # cp_run_ride <run-id> — one verdict word for the AC3 wait:
  #   adopted    the restarted chiefd reattached the run through its shim — the
  #              journal's newest road row is the adoption's `adopted attempt N`
  #              stint label, so the turn continued on its own attempt (AC2)
  #   reloaded   the journaled session came back over `session/load` and took
  #              its `agent.continue` turn (SPEC-044 ### CDT-889 AC3)
  #   halted:<r> the ride window ended the run in the named halt reason r — the
  #              `halt.reason` field of the state the journal CLI prints, the
  #              `run_halted` row's reason (AC3 names it)
  #   sessionless_halted:handshake_failed
  #              a halted:handshake_failed with readable journal proof that the
  #              run never had a session; its shared class is `sessionless` (AC6)
  #   fallback   the journal's newest road row is a fresh `agent.start` effect —
  #              the takeover re-spawned the run (AC3's first rollout)
  #   done       the run reached a terminal state — it rode out
  #   unreadable the state or the journal is not readable at all
  #   pending    alive by its rows, no road named yet
  # The journal is the discriminator AC3 names. A shim socket is NOT one: the
  # re-spawned attempt of the first rollout is spawned by the shim-capable
  # chiefd, so its socket binds inside the ride window and a socket reading
  # answers "adopted" for a run whose turn did not continue.
  local val status rows road reason
  if ! val=$(cp_run_state_json "$1"); then
    printf 'unreadable\n'
    return 0
  fi
  status=$(cp_json_field status "$val")
  case "$status" in
    completed | failed)
      printf 'done\n'
      return 0
      ;;
    halted | halted:*)
      # The run rode into a halt inside the ride window: the AC3 outcome names
      # its reason. `journalctl read --state` marshals journal.State, so the
      # status is the bare word `halted` and the reason lives in the nested
      # `halt` object — the `halted:<reason>` suffix is Go-side State.Name()
      # (control-plane/journal/state.go), never a field of this JSON. Both
      # shapes are read; a halt that names no reason says so (SPEC-044 ###
      # CDT-889 AC3).
      reason=${status#halted}
      reason=${reason#:}
      if [ -z "$reason" ]; then
        reason=$(cp_json_nested_field halt reason "$val")
      fi
      reason=${reason:-no reason named}
      cp_ride_halt_verdict "$1" "$reason" || return 1
      return 0
      ;;
    running | claimed) ;;
    *)
      printf 'pending\n'
      return 0
      ;;
  esac
  if ! rows=$(cp_run_events "$1"); then
    printf 'unreadable\n'
    return 0
  fi
  road=$(cp_ride_road "$rows" "$(cp_ride_base "$1")")
  case "$road" in
    adopted | fallback | reloaded) printf '%s\n' "$road" ;;
    *) printf 'pending\n' ;;
  esac
  return 0
}

cp_ride_wait() {
  # The bounded AC3 wait. Fills CP_RIDE_VERDICT with `<id> <verdict>` lines.
  # rc 0 every run settled inside the bound · rc 1 a run was still pending at
  # the deadline (the timeout the row FAILs on).
  local deadline rid v pending
  CP_RIDE_VERDICT=''
  deadline=$(( $(date +%s) + CP_RIDE_WAIT ))
  while :; do
    pending=''
    CP_RIDE_VERDICT=''
    for rid in $CP_RIDE_IDS; do
      v=$(cp_run_ride "$rid")
      CP_RIDE_VERDICT="$CP_RIDE_VERDICT$rid $v
"
      if [ "$v" = 'pending' ]; then
        pending="$pending $rid"
      fi
    done
    if [ -z "$pending" ]; then
      return 0
    fi
    if [ "$(date +%s)" -ge "$deadline" ]; then
      return 1
    fi
    sleep "$CP_RIDE_POLL"
  done
}

cp_ride_takeover_hint() {
  # The operator hint the ride FAIL arms share: the CLI this run built, the road
  # to read in its events, and the restart remediation (SPEC-044 CDT-840 AC1/AC4).
  # One home for the string — the ended-scope arm and the not-riding arm call it
  # so the two details cannot drift. stdout has no trailing newline: a caller
  # splices it into the middle of a fix-it line.
  printf 'read the takeover scan with %s read --run-id <run-id> --events — the road is the `adopted attempt N` stint label or a fresh agent.start row; then run: systemctl --user restart $(cp_unit_name chiefd)' \
    "$(cp_dist_bin journalctl)"
}

cp_row_rides() {
  # controlplane.chiefd.ride — the AC3 row, one line per pre-restart run. The
  # set is the runs that were ACTIVE at the snapshot (SPEC-044 CDT-831 AC4),
  # enumerated from the run journal itself (SPEC-044 ### CDT-889 AC3), and each
  # run reports exactly one outcome: `rode through` (adopted, PASS), `reloaded`
  # (the journaled session came back over session/load, WARN), `halted` (its
  # halt reason named, FAIL), `sessionless_halted:handshake_failed` (class
  # `sessionless`: the run never had a session, WARN not FAIL, AC6),
  # `unreadable` (FAIL), `done` (terminal before the
  # restart landed). A snapshot read that failed FAILs the row naming the
  # unreadable read, and an `unreadable` verdict — a rider whose state or
  # journal cannot be read at all — FAILs it too: neither is ever a PASS, and
  # "no run was riding" prints only for a readable, empty snapshot. A rider whose
  # shim scope ended in the ride window FAILs it too, whatever road its rows
  # name, and the detail names the unit (SPEC-044 CDT-840 AC4).
  local id='controlplane.chiefd.ride' rid v detail='' npend=0 nfall=0 nadopt=0 nunread=0
  local nhalt=0 nreload=0 nsessionless=0 class=''
  local timed_out=0 scopes='' scope_note='' nscope=0 bound_note='' named=''
  cp_row_guard "$id" || return 0
  if [ "$CP_VERIFY_MODE" = 'status' ]; then
    record_status "$id" 'controlplane' 'SKIP' \
      'the ride check belongs to an upgrade install, not to a status read (SPEC-044 CDT-829 AC3)' '' || return 0
    return 0
  fi
  if [ "$CP_RIDE_RESTARTED" -ne 1 ]; then
    record_status "$id" 'controlplane' 'PASS' \
      'the install replaced no chiefd binary — no unit restarted, so no run had to ride (SPEC-044 CDT-829 AC3)' '' || return 0
    return 0
  fi
  if [ -n "$CP_RIDE_SNAPSHOT" ]; then
    # SPEC-044 ### CDT-889 AC3: the snapshot itself is unreadable. The row names
    # the read that failed, names the runs the reads that worked did see, and
    # never prints "no run was riding" from here.
    named=''
    for rid in $CP_RIDE_IDS; do
      named="$named $rid"
    done
    named=$(printf '%s' "${named# }" | sed -e 's/  */ /g' -e 's/ /, /g')
    record_status "$id" 'controlplane' 'FAIL' \
      "the pre-restart snapshot is unreadable — $CP_RIDE_SNAPSHOT — so the runs that were riding cannot be named in full${named:+ (the reads that worked named: $named)} (SPEC-044 CDT-889 AC3)" \
      "read the run set with the CLI this run built: $(cp_dist_bin journalctl) list — it prints one {\"run_id\":…, \"state\":…} row per run in $(cp_probe_db)" || return 0
    return 0
  fi
  if [ -z "$CP_RIDE_IDS" ]; then
    record_status "$id" 'controlplane' 'PASS' \
      'no run was riding before the restart — nothing had to ride through it (SPEC-044 CDT-829 AC3)' '' || return 0
    return 0
  fi
  cp_ride_wait || timed_out=1
  while IFS=' ' read -r rid v || [ -n "$rid" ]; do
    [ -n "$rid" ] || continue
    # SPEC-044 CDT-840 AC4: an ended shim scope is the damage, so the scope
    # reading rides off every rider, not off the not-riding verdict alone — a
    # rider whose road reads `fallback` was re-spawned by the takeover, and its
    # ended scope is the same loss. A rider whose state cannot be read is one
    # too: its verdict stays `unreadable` and owns the row, and the scope
    # evidence — read from systemd, never from the journal — still names the
    # unit. `done` is the exception: the run ended the ride itself, so its
    # scope going is the run's own exit, not the takeover's.
    scopes=''
    case "$v" in
      done) ;;
      *)
        scopes=$(cp_ride_ended_scopes "$rid") || scopes=''
        ;;
    esac
    scope_note=''
    if [ -n "$scopes" ]; then
      nscope=$((nscope + 1))
      # The unit name is the detail this AC accepts beside the run id —
      # `CDT-742-r3: not riding` alone is not it, because it names no damage the
      # operator can read.
      scope_note=" — its shim scope ended ($(printf '%s' "$scopes" |
        tr '\n' ' ' | sed -e 's/[[:space:]]*$//' -e 's/[[:space:]][[:space:]]*/ /g'))"
    fi
    class=$(cp_ride_verdict_class "$v")
    case "$class" in
      adopted)
        nadopt=$((nadopt + 1))
        detail="$detail $rid: adopted through its shim, no new attempt$scope_note;"
        ;;
      fallback)
        nfall=$((nfall + 1))
        detail="$detail $rid: fallback: re-spawn (no shim)$scope_note;"
        ;;
      reloaded)
        nreload=$((nreload + 1))
        detail="$detail $rid: reloaded: its journaled session came back over session/load with its continue turn$scope_note;"
        ;;
      sessionless)
        nsessionless=$((nsessionless + 1))
        detail="$detail $rid: halted: ${v#sessionless_halted:} — run never had a session (no agent.session row)$scope_note;"
        ;;
      halted)
        nhalt=$((nhalt + 1))
        detail="$detail $rid: halted: ${v#halted:}$scope_note;"
        ;;
      done)
        detail="$detail $rid: finished before the restart landed;"
        ;;
      unreadable)
        nunread=$((nunread + 1))
        detail="$detail $rid: state unreadable — no run journal to read$scope_note;"
        ;;
      *)
        npend=$((npend + 1))
        detail="$detail $rid: not riding$scope_note;"
        ;;
    esac
  done <<RID
${CP_RIDE_VERDICT%
}
RID
  detail=${detail# }
  if [ "$nunread" -gt 0 ]; then
    record_status "$id" 'controlplane' 'FAIL' \
      "$nunread of the runs riding before the restart cannot be read at all — an unreadable verdict is never a PASS (SPEC-044 CDT-831 AC4): $detail" \
      "read the journal with the CLI this run built: $(cp_dist_bin journalctl) read --run-id <run-id> --state — a reader older than this build cannot read the journal the new chiefd wrote" || return 0
    return 0
  fi
  if [ "$nhalt" -gt 0 ]; then
    # SPEC-044 ### CDT-889 AC3: a rider the ride window halted is named with its
    # halt reason — `handshake_failed` among them — and the row FAILs.
    record_status "$id" 'controlplane' 'FAIL' \
      "$nhalt of the runs riding before the restart halted inside the ride window — a halted run rides no more (SPEC-044 CDT-889 AC3): $detail" \
      "read the halt with the CLI this run built: $(cp_dist_bin journalctl) read --run-id <run-id> --state; a halted:handshake_failed reload rides the CDT-860 per-boot ladder — chiefd resumes it on its own" || return 0
    return 0
  fi
  if [ "$nscope" -gt 0 ]; then
    bound_note=''
    if [ "$timed_out" -eq 1 ]; then
      # The ended scope wins the verdict, so the timeout is invisible here
      # unless the detail names the bound the wait spent.
      bound_note=" (the ride window spent its $CP_RIDE_WAIT s bound)"
    fi
    record_status "$id" 'controlplane' 'FAIL' \
      "$nscope of the runs riding before the restart lost a shim scope inside the ride window$bound_note — the takeover ended a runner with its scope (SPEC-044 CDT-840 AC4): $detail" \
      "a scope the ride check names as ended is a runner the takeover ended: the adoption path owns that (SPEC-044 CDT-840 AC1); $(cp_ride_takeover_hint)" || return 0
    return 0
  fi
  if [ "$npend" -gt 0 ] || [ "$timed_out" -eq 1 ]; then
    record_status "$id" 'controlplane' 'FAIL' \
      "$npend of the runs riding before the restart are not riding $CP_RIDE_WAIT s after it: $detail (SPEC-044 CDT-829 AC3)" \
      "the shim socket is $(cp_shim_socket '<run-id>'); a scope named as ended inside the ride window is a runner the takeover ended with its scope, and the adoption path owns that (SPEC-044 CDT-840 AC1); $(cp_ride_takeover_hint)" || return 0
    return 0
  fi
  if [ "$nsessionless" -gt 0 ]; then
    # SPEC-070 CDT-957 AC6: a fresh start that never captured a session is a
    # named WARN, not a deploy failure. Session-bearing halts remain in nhalt
    # above and still FAIL; an unreadable journal never reaches this arm.
    record_status "$id" 'controlplane' 'WARN' \
      "$detail — the sessionless handshake halt did not interrupt a host session (SPEC-070 CDT-957 AC6)" \
      'read the run journal with the CLI this run built: read --run-id <run-id> --events; the run never had an agent.session row' || return 0
    return 0
  fi
  if [ "$nfall" -gt 0 ]; then
    record_status "$id" 'controlplane' 'WARN' \
      "$detail — a run spawned by a chiefd without shims cannot be adopted; the CDT-660 re-spawn carries it (SPEC-044 CDT-829 AC3)" \
      'the next chiefd restart adopts these runs: from now on each one rides on its shim' || return 0
    return 0
  fi
  if [ "$nreload" -gt 0 ]; then
    # SPEC-044 ### CDT-889 AC3: the reload arm. No live shim answered, so the
    # takeover reloaded the journaled session over session/load and gave it its
    # continue turn — the work carried on, the turn restarted: WARN.
    record_status "$id" 'controlplane' 'WARN' \
      "$detail — no live shim answered, so the takeover reloaded each journaled session over session/load before any fresh start (SPEC-044 CDT-889 AC3/AC4)" \
      'the run kept its session and its work; the next chiefd restart adopts it on its shim, so the reload is not needed' || return 0
    return 0
  fi
  record_status "$id" 'controlplane' 'PASS' \
    "$nadopt run(s) rode through the restart on their shims: $detail (SPEC-044 CDT-829 AC2/AC3)" '' || return 0
  return 0
}

cp_unit_active_state() {
  # cp_unit_active_state <unit> — the `systemctl --user is-active` answer on
  # stdout; rc 0 only for `active`. The SPEC-044 CDT-831 AC3 proof reads it.
  local state='' rc=0
  if ! command -v systemctl >/dev/null 2>&1; then
    printf 'unreadable (no systemctl on PATH)\n'
    return 1
  fi
  if state=$(cp_systemctl is-active "$1" 2>/dev/null); then rc=0; else rc=$?; fi
  state=$(cp_pf_trim "${state%%$'\n'*}")
  printf '%s\n' "${state:-unreadable}"
  if [ "$rc" -eq 0 ] && [ "$state" = 'active' ]; then
    return 0
  fi
  return 1
}

cp_shim_scope_units() {
  # cp_shim_scope_units <run-id> — the shim scope units this node's shims created
  # for one run: `dev-team-shim-<run-id>-<pid>.scope` (control-plane/shim names
  # the unit after the launcher's pid). One unit NAME per line. `list-units`
  # ignores `-p UNIT --value` on systemd 262 and prints the whole row
  # (`<unit> loaded active running [systemd-run] <path> serve`), so each row is
  # read for its first field ALONE: a state or description token handed to
  # `is-active` answers non-active, and an active scope gets reported as ended
  # (SPEC-044 CDT-880 AC1). rc 1 when systemd cannot be asked at all; an empty
  # list is a real answer — the run rode no shim on this node
  # (SPEC-044 CDT-840 AC4).
  local out='' rc=0
  if ! command -v systemctl >/dev/null 2>&1; then
    return 1
  fi
  if out=$(cp_systemctl list-units --all --full --no-legend --plain \
      "dev-team-shim-$1-*" 2>/dev/null); then rc=0; else rc=$?; fi
  # A pattern that matches nothing is an empty list and exit 0; a manager that
  # cannot be reached answers above 1, and only that is "no answer".
  if [ "$rc" -gt 1 ]; then
    return 1
  fi
  # awk's default field split reads the first field of a row that starts with
  # whitespace too; a `sed 's/[[:space:]].*//'` cut leaves that whitespace on the
  # front and the unit name reaches `is-active` malformed. NF drops the blank
  # rows a plain listing carries.
  printf '%s\n' "$out" | awk 'NF {print $1}'
  return 0
}

cp_ride_recorded_scopes() {
  # cp_ride_recorded_scopes <run-id> — the run's shim scope units as the
  # pre-restart snapshot recorded them (SPEC-044 CDT-840 AC4). One unit per
  # line; an empty answer means the snapshot named no scope for the run.
  local rid u
  while IFS=' ' read -r rid u || [ -n "$rid" ]; do
    [ "$rid" = "$1" ] || continue
    [ -n "$u" ] || continue
    printf '%s\n' "$u"
  done <<RECORDED
$CP_RIDE_SCOPES
RECORDED
  return 0
}

cp_ride_ended_scopes() {
  # cp_ride_ended_scopes <run-id> — the run's shim scope units that are NOT
  # standing. A transient scope is the runner's home: an ended scope is a runner
  # that is gone with it, which is the damage the ride row must name
  # (SPEC-044 CDT-840 AC1/AC4). The unit set is the pre-restart snapshot first,
  # because systemd FREES a stopped transient scope and a post-restart
  # `list-units` answers nothing for it — the snapshot's name plus `is-active`
  # (a freed unit reads inactive) is the only way that end can be named. The
  # post-restart listing stays as the fallback for a ride check whose snapshot
  # recorded nothing, and it also catches a scope the run gained inside the
  # window. Both sets carry UNIT NAMES only (SPEC-044 CDT-880 AC1): the set is
  # read line by line and `is-active` is asked about a name alone, so no state or
  # description token of a `list-units` row is ever guessed at. `active`,
  # `activating` and `reloading` stand; a unit is named ended only when
  # `is-active` answers another state, which includes how a freed, absent unit
  # reads. stdout one unit per line, empty when every scope stands; rc 1 when
  # systemd cannot be asked, which the caller reads as no scope evidence.
  local recorded='' listed='' u state='' ended='' seen=' '
  if ! command -v systemctl >/dev/null 2>&1; then
    return 1
  fi
  recorded=$(cp_ride_recorded_scopes "$1")
  listed=$(cp_shim_scope_units "$1") || return 1
  while IFS= read -r u || [ -n "$u" ]; do
    [ -n "$u" ] || continue
    case "$seen" in
      *" $u "*) continue ;;
    esac
    seen="$seen$u "
    state=$(cp_systemctl is-active "$u" 2>/dev/null) || :
    state=$(cp_pf_trim "${state%%$'\n'*}")
    case "$state" in
      active | activating | running | reloading) ;;
      *) ended="$ended$u
" ;;
    esac
  done <<UNITS
$recorded
$listed
UNITS
  [ -n "$ended" ] || return 0
  printf '%s' "$ended"
  return 0
}

cp_db_path_safe() {
  # cp_db_path_safe <path> — rc 0 when the path can be spoken inside a SQL string
  # literal. A quote would end the literal, so a path that carries one is refused
  # (untrusted input never becomes code, AGENTS.md § Code Conventions).
  case "$1" in
    *\'*)
      printf 'the journal path %s carries a quote, so it cannot be named in SQL\n' "$1" >&2
      return 1
      ;;
  esac
  return 0
}

cp_db_schema_version() {
  # cp_db_schema_version <db> — the journal's schema_version (journal_meta), the
  # number that decides which copy a rollback can restore (SPEC-044 CDT-831 AC2,
  # CDT-832 AC3). stdout the version; rc 1 when sqlite3, the file, the table, or
  # the value is unavailable — unreadable is never read as compatible.
  local v=''
  if ! command -v sqlite3 >/dev/null 2>&1; then
    return 1
  fi
  if [ ! -f "$1" ]; then
    return 1
  fi
  v=$(sqlite3 -cmd '.timeout 5000' "file:$1?mode=ro" \
    "select value from journal_meta where key = 'schema_version'" 2>/dev/null) || return 1
  case "$v" in
    '' | *[!0-9]*) return 1 ;;
  esac
  printf '%s\n' "$v"
}

cp_db_max_seq() {
  # cp_db_max_seq <db> — the highest events seq the journal carries, 0 when it
  # carries no row. The row-move's bound (SPEC-044 CDT-832 AC3): every row past
  # it belongs to the chiefd being rolled back and must survive the restore.
  # stdout the number; rc 1 when the journal cannot be read.
  local v=''
  if ! command -v sqlite3 >/dev/null 2>&1; then
    return 1
  fi
  if [ ! -f "$1" ]; then
    return 1
  fi
  v=$(sqlite3 -cmd '.timeout 5000' "file:$1?mode=ro" \
    "select coalesce(max(seq), 0) from events" 2>/dev/null) || return 1
  case "$v" in
    '' | *[!0-9]*) return 1 ;;
  esac
  printf '%s\n' "$v"
}

cp_db_copy() {
  # cp_db_copy <src> <dst> — a copy of a journal database that carries its
  # committed rows. sqlite3's .backup folds the write-ahead log into one file and
  # stays consistent against a live writer, which is the state the pre-open copy
  # is taken in. With no sqlite3 the database trio is copied, a shape that is
  # only consistent with the writer stopped (the rollback stops the unit first).
  local src="$1" dst="$2"
  if [ ! -f "$src" ]; then
    return 1
  fi
  if command -v sqlite3 >/dev/null 2>&1; then
    cp_db_path_safe "$dst" || return 1
    sqlite3 -cmd '.timeout 5000' "$src" ".backup '$dst'" 2>/dev/null && [ -s "$dst" ] && return 0
  fi
  cp -- "$src" "$dst" || return 1
  [ -f "$src-wal" ] && cp -- "$src-wal" "$dst-wal"
  [ -f "$src-shm" ] && cp -- "$src-shm" "$dst-shm"
  return 0
}

cp_db_events_columns() { # cp_db_events_columns <db> — the events column names,
  # comma-joined; rc 1 when the journal or its events table cannot be read.
  local v=''
  v=$(sqlite3 -cmd '.timeout 5000' "file:$1?mode=ro" \
    "select group_concat(name, ',') from pragma_table_info('events')" 2>/dev/null) || return 1
  case "$v" in
    '' | *[!A-Za-z0-9_,]*) return 1 ;;
  esac
  printf '%s\n' "$v"
}

cp_db_move_refuse() {
  # cp_db_move_refuse <reason> — a row move refuses. The reason goes to stdout
  # (the caller captures it into the rollback row, which runs it through a command
  # substitution, so a global set here would not survive) and to stderr (the
  # transcript). rc 1 always.
  printf '%s\n' "$1"
  printf '%s\n' "$1" >&2
  return 1
}

cp_db_move_rows() {
  # cp_db_move_rows <dst> <src> <since> — move every events row past seq <since>
  # from <src> into <dst> on the columns both journals share: SPEC-044 CDT-832
  # AC3's row-down-migration, the arm a rollback takes when the chiefd being
  # rolled back raised the schema, so the restored binary opens the copy AND the
  # copy carries its rows. stdout the moved count on success, the refusal reason
  # on rc 1 — a row that cannot be moved refuses the rollback.
  #
  # The insert is a plain `insert`: the shipped journal carries the unique index
  # idx_events_idem on idempotency_key (control-plane/journal/schema.sql) plus
  # CHECK constraints, so `insert or ignore` would skip a colliding row in silence
  # while the restore row claimed a zero bound over a row that is absent (the
  # CDT-742 shape). -bail aborts the move on the first refused row, and the landed
  # count is checked against the source count, so an undercount trips the refusal
  # arm whatever the cause.
  local dst="$1" src="$2" since="$3" cols='' shared='' c want='' out='' landed=''
  cp_db_path_safe "$dst" || return 1
  cp_db_path_safe "$src" || return 1
  case "$since" in
    '' | *[!0-9]*)
      cp_db_move_refuse "the row-move bound $since is not a seq number"
      return 1
      ;;
  esac
  if ! command -v sqlite3 >/dev/null 2>&1; then
    cp_db_move_refuse 'no sqlite3 on PATH to move the rows'
    return 1
  fi
  cols=$(cp_db_events_columns "$dst") || {
    cp_db_move_refuse "the events columns of $dst cannot be read"
    return 1
  }
  shared=$(cp_db_events_columns "$src") || {
    cp_db_move_refuse "the events columns of $src cannot be read"
    return 1
  }
  # The intersection, in the destination's column order.
  local keep=''
  for c in $(printf '%s' "$cols" | tr ',' ' '); do
    case ",$shared," in
      *",$c,"*) keep="$keep$c," ;;
    esac
  done
  cols=${keep%,}
  [ -n "$cols" ] || {
    cp_db_move_refuse 'the two journals share no events column'
    return 1
  }
  # The count the move owes the destination, read from the source before the move.
  want=$(sqlite3 -cmd '.timeout 5000' "file:$src?mode=ro" \
    "select count(*) from events where seq > $since" 2>/dev/null) || {
    cp_db_move_refuse "the rows past seq $since in $src cannot be counted"
    return 1
  }
  case "$want" in
    '' | *[!0-9]*)
      cp_db_move_refuse "the row count of $src is not a number: $want"
      return 1
      ;;
  esac
  out=$(sqlite3 -bail -cmd '.timeout 5000' "$dst" \
    "attach database '$src' as mv;
     insert into main.events ($cols) select $cols from mv.events where seq > $since;
     select changes();
     detach database mv;" 2>&1) || {
    cp_db_move_refuse "the row move failed: $out"
    return 1
  }
  landed=$(printf '%s\n' "$out" | sed -n 1p)
  case "$landed" in
    '' | *[!0-9]*)
      cp_db_move_refuse "the row move answered no count: $out"
      return 1
      ;;
  esac
  if [ "$landed" -lt "$want" ]; then
    cp_db_move_refuse "the move landed $landed of the $want row(s) past seq $since — $dst refused $((want - landed)) of them (its unique index idx_events_idem on idempotency_key, or a CHECK constraint)"
    return 1
  fi
  printf '%s\n' "$landed"
}

cp_journal_restore_clause() {
  # cp_journal_restore_clause <copy-path> <arm> <moved> — the restore sentence of
  # the rollback row (SPEC-044 CDT-832 AC3). <arm> is `stop` (the copy taken the
  # moment the new chiefd stopped, the shape the restored binary opens because it
  # wrote the schema) or `moved` (the pre-open copy, with the rows the discarded
  # chiefd wrote moved into it). Both arms state the bound as zero: a rollback
  # drops no row.
  case "$2" in
    stop)
      printf 'the run journal is the copy taken the moment the new chiefd stopped (%s) — every row written through that moment is in it, including the rows the discarded chiefd wrote: no row is absent from the restored journal, the bound is zero (SPEC-044 CDT-832 AC3/AC4)' "$1"
      ;;
    moved)
      printf 'the run journal copy (%s) is restored with it and the %s row(s) the discarded chiefd wrote after that copy were moved into it — every row written through the stop moment is in it, including the discarded chiefd'"'"'s takeover rows: no row is absent from the restored journal, the bound is zero (SPEC-044 CDT-832 AC3/AC4)' "$1" "$3"
      ;;
    *)
      printf 'the run journal copy (%s) is restored with it (SPEC-044 CDT-831 AC2)' "$1"
      ;;
  esac
}

cp_replay_sidecar() {
  # cp_replay_sidecar <db> — the file beside a restored journal that carries the
  # rows the restored binary refuses to replay (SPEC-044 CDT-840 AC2). It is the
  # second half of the restored record: the main journal plus this file.
  printf '%s.replay-refused.ndjson\n' "$1"
}

cp_journal_replay_refusal() {
  # cp_journal_replay_refusal — the replay-strength read of the restore
  # (SPEC-044 CDT-840 AC2). The restore proves the restored binary OPENS the
  # journal (CDT-832 AC3's schema strength); a row its replay does not
  # understand — a newer build's effect inside a state it does not know — is a
  # row it refuses while serving: chiefd folds a run's rows on every read, so
  # the read fails and names the row (`journal: replay seq 139681
  # (side_effect): ...`) while the unit stays active. GET $CP_HTTP_URL and answer
  # the first refused seq. stdout the seq; rc 1 when nothing is refused, no HTTP
  # client exists, or the read cannot be made — an unreadable API is answered by
  # the AC3 serving proof the caller already made, never by this read.
  local body='' rc=0 seq=''
  if command -v curl >/dev/null 2>&1; then
    # -sS, never -f: a refusal body IS the answer this read is after, and curl
    # exits 22 on the 5xx chiefd answers with one.
    body=$(curl -sS -m "$CP_HTTP_TIMEOUT" "$CP_HTTP_URL" 2>&1) || rc=$?
  elif command -v wget >/dev/null 2>&1; then
    body=$(wget -q -T "$CP_HTTP_TIMEOUT" -t 1 -O - "$CP_HTTP_URL" 2>&1) || rc=$?
  else
    return 1
  fi
  seq=$(printf '%s' "$body" | grep -o 'journal: replay seq [0-9][0-9]*' |
    sed -n '1s/.*seq //p')
  [ -n "$seq" ] || {
    # Only a read that failed is worth a line: a clean run read is the answer the
    # caller's loop is after.
    if [ "$rc" -ne 0 ]; then
      printf 'the run read failed (exit %s): %s\n' "$rc" \
        "$(printf '%s' "$body" | tr '\n' ' ' | cut -c1-200)" >&2
    fi
    return 1
  }
  printf '%s\n' "$seq"
  return 0
}

cp_journal_relocate_row() {
  # cp_journal_relocate_row <db> <seq> <sidecar> — SPEC-044 CDT-840 AC2's move.
  # One events row the restored binary refuses travels VERBATIM from the journal
  # into the sidecar beside it: the sidecar line carries its seq, ts, run_id,
  # kind, payload, and idempotency key exactly as the journal held them. The row
  # is never edited and never dropped, and the journal keeps its guard: the
  # shipped journal enforces append-only with the events_no_delete trigger
  # (journal/schema.sql), which the open path does NOT re-create, so the move
  # reads that trigger's own stored DDL, drops it for the delete, and re-applies
  # it in the same transaction. A trigger this driver does not recognise refuses
  # the move (the row stays). stdout the relocated seq; rc 1 with the reason.
  local db="$1" seq="$2" sidecar="$3" line='' trig='' out=''
  case "$seq" in
    '' | *[!0-9]*)
      printf 'the refused seq %s is not a journal seq number\n' "$seq"
      return 1
      ;;
  esac
  cp_db_path_safe "$db" || return 1
  case "$sidecar" in
    *\'*)
      printf 'the sidecar path %s carries a quote, so it cannot be named in SQL\n' "$sidecar" >&2
      return 1
      ;;
  esac
  if ! command -v sqlite3 >/dev/null 2>&1; then
    printf 'no sqlite3 on PATH to relocate the refused row\n'
    return 1
  fi
  # The row, verbatim, as one JSON line. payload_json travels as JSON when it is
  # JSON and as its exact text when it is not, so the line is never a rewrite.
  line=$(sqlite3 -cmd '.timeout 5000' "file:$db?mode=ro" \
    "select json_object('seq', seq, 'ts', ts, 'run_id', run_id, 'kind', kind,
       'payload', case when json_valid(payload_json) then json(payload_json)
                       else payload_json end,
       'idempotency_key', idempotency_key)
     from events where seq = $seq" 2>/dev/null) || {
    printf 'the refused row seq %s cannot be read from %s\n' "$seq" "$db"
    return 1
  }
  case "$line" in
    '' | 'null')
      printf '%s carries no events row at seq %s\n' "$db" "$seq"
      return 1
      ;;
  esac
  # The sidecar write comes FIRST: a move that dies after it leaves the row in
  # the journal and an extra copy in the sidecar. The reverse order is a dropped
  # row, which this AC forbids.
  if ! printf '%s\n' "$line" >>"$sidecar"; then
    printf 'the sidecar %s is not writable, so the refused row stays in the journal\n' "$sidecar"
    return 1
  fi
  trig=$(sqlite3 -cmd '.timeout 5000' "file:$db?mode=ro" \
    "select coalesce(sql, '') from sqlite_master
     where type = 'trigger' and name = 'events_no_delete'" 2>/dev/null) || trig=''
  case "$(printf '%s' "$trig" | tr '[:lower:]' '[:upper:]' | tr -s '[:space:]' ' ')" in
    'CREATE TRIGGER EVENTS_NO_DELETE BEFORE DELETE ON EVENTS'*) : ;;
    '') trig='' ;;
    *)
      printf 'the events_no_delete trigger of %s carries DDL this driver does not recognise, so seq %s is not moved\n' "$db" "$seq"
      return 1
      ;;
  esac
  # One transaction: the drop, the delete, and the re-applied guard commit
  # together, so a move that dies part-way never leaves the journal guardless.
  out=$(sqlite3 -bail -cmd '.timeout 5000' "$db" \
    "begin immediate;
     drop trigger if exists events_no_delete;
     delete from events where seq = $seq;
     $trig;
     select count(*) from events where seq = $seq;
     commit;" 2>&1) || {
    printf 'the row move failed: %s\n' "$(printf '%s' "$out" | tr '\n' ' ')"
    return 1
  }
  if [ "$(printf '%s\n' "$out" | tail -n 1)" != '0' ]; then
    printf 'seq %s is still in %s after the move\n' "$seq" "$db"
    return 1
  fi
  printf '%s\n' "$seq"
}

cp_row_rollback() {
  # CDT-829 AC4: the verify table failed after the upgrade restart. Restore the
  # binary saved before the replace and, SPEC-044 CDT-831 AC2, the run journal
  # copy taken beside it, so the restored chiefd meets the schema it wrote.
  # Restart chiefd through the same CDT-670 AC1 path and prove the unit is
  # serving again before the row says PASS (CDT-831 AC3: `is-active` answers
  # `active` AND GET $CP_VERSION_URL answers a version inside $CP_HTTP_TIMEOUT —
  # the ride wait alone is never a PASS). A snapshot that could not copy the
  # journal refuses the rollback: the new binary stays (AC2).
  local id='controlplane.chiefd.rollback' bin unit db restore='' proof
  local active_state='' active_rc=0 served_ok=0 served=''
  local rid v class='' ride_verdict='' npend=0 nunread=0 nhalt=0
  local journal_src='' arm='' moved='' stop_schema='' move_out=''
  local replay_sidecar='' replay_moves=0 replay_seqs='' replay_note=''
  local replay_deadline=0 refusal='' rseq=''
  if [ "$CP_VERIFY_MODE" != 'install' ] || [ "$CP_RIDE_RESTARTED" -ne 1 ] || [ -z "$CP_RIDE_SAVED" ]; then
    return 0
  fi
  count_statuses
  if [ "$N_FAIL" -eq 0 ]; then
    return 0
  fi
  cp_banner 'rollback (SPEC-044 CDT-829 AC4)'
  bin=$(cp_bin_path chiefd) || return 0
  unit=$(cp_unit_name chiefd)
  db=$(cp_probe_db)
  if [ "$CP_RIDE_DB_UNCOPYABLE" -eq 1 ]; then
    record_status "$id" 'controlplane' 'FAIL' \
      "the upgrade snapshot could not copy the run journal ($db), so the rollback is REFUSED and the new chiefd binary stays — restoring the previous binary onto a journal the new chiefd migrated leaves the unit unable to start (SPEC-044 CDT-831 AC2)" \
      "read the journal by hand: $(cp_dist_bin journalctl) read --run-id <run-id> --state --db $db — then run: systemctl --user restart $unit" || return 0
    return 0
  fi
  if [ -n "$CP_RIDE_SAVED_DB" ]; then
    # Stop before the restore: a running chiefd holds the journal open and the
    # restore replaces the whole file (the copy is the pre-migration journal).
    cp_systemctl stop "$unit" || \
      printf 'control-plane: systemctl --user stop %s failed — the rollback continues with the journal restore (SPEC-044 CDT-831 AC2).\n' "$unit" >&2
    # SPEC-044 CDT-832 AC3: the journal at this moment carries every row the
    # discarded chiefd ever wrote. Copy it now — a copy that cannot be taken
    # leaves no way to prove the bound, so it refuses the rollback.
    if CP_RIDE_STOP_DB=$(mktemp "${TMPDIR:-/tmp}/dev-team-run-db-stopped.XXXXXX") &&
      cp_db_copy "$db" "$CP_RIDE_STOP_DB"; then
      # The arm is decided by schema, not by preference. The stop copy is the
      # journal the restored binary is sure to open only when it carries the
      # schema the pre-open copy carries; a schema bump by the discarded chiefd
      # sends the rollback down the row-move arm, which restores the pre-open
      # copy and moves the newer rows into it (AC3/AC4). A journal whose schema
      # this driver cannot read at all (not a sqlite database) keeps the
      # CDT-831 AC2 restore — there are no rows to prove a bound about.
      stop_schema=$(cp_db_schema_version "$CP_RIDE_STOP_DB") || stop_schema=''
      if [ -z "$stop_schema" ] || [ -z "$CP_RIDE_PREOPEN_SCHEMA" ]; then
        journal_src="$CP_RIDE_SAVED_DB"
      elif [ "$stop_schema" = "$CP_RIDE_PREOPEN_SCHEMA" ]; then
        journal_src="$CP_RIDE_STOP_DB"
        arm='stop'
      elif move_out=$(cp_db_move_rows "$CP_RIDE_SAVED_DB" "$CP_RIDE_STOP_DB" "${CP_RIDE_PREOPEN_SEQ:-0}"); then
        journal_src="$CP_RIDE_SAVED_DB"
        arm='moved'
        moved="$move_out"
      else
        record_status "$id" 'controlplane' 'FAIL' \
          "the rollback is REFUSED and the new chiefd binary stays: the discarded chiefd left the journal at schema ${stop_schema:-unreadable} and the rows it wrote after the pre-open copy ($CP_RIDE_SAVED_DB, schema ${CP_RIDE_PREOPEN_SCHEMA:-unreadable}) could not be moved into that copy — ${move_out:-the rows cannot be read}; restoring the previous binary onto a copy that is missing a row would drop it, and a restore never claims a zero bound over an absent row (SPEC-044 CDT-832 AC3)" \
          "move them by hand, then restore $CP_RIDE_SAVED_DB over $db and run: systemctl --user restart $unit — sqlite3 $CP_RIDE_SAVED_DB \"attach database '$CP_RIDE_STOP_DB' as mv; insert into events select * from mv.events where seq > ${CP_RIDE_PREOPEN_SEQ:-0}\"" || return 0
        return 0
      fi
    else
      record_status "$id" 'controlplane' 'FAIL' \
        "the rollback is REFUSED and the new chiefd binary stays: the journal $db could not be copied at the stop moment, so no restore can prove that every row the discarded chiefd wrote survives (SPEC-044 CDT-832 AC3)" \
        "copy the journal by hand: sqlite3 $db \".backup '$db.stopped'\", then restore $CP_RIDE_SAVED_DB onto a copy of it and run: systemctl --user restart $unit" || return 0
      return 0
    fi
  fi
  if ! cp_publish "$CP_RIDE_SAVED" "$bin" "$CP_BIN_MODE"; then
    record_status "$id" 'controlplane' 'FAIL' \
      "the rollback could not restore the previous chiefd binary to $bin (SPEC-044 CDT-829 AC4)" \
      "restore it by hand from $CP_RIDE_SAVED, then run: systemctl --user restart $unit" || return 0
    return 0
  fi
  if [ -n "$journal_src" ]; then
    # The discarded chiefd's write-ahead log and shared-memory file belong to the
    # journal being replaced; left beside the restored file they replay its frames.
    if cp -- "$journal_src" "$db" && rm -f -- "$db-wal" "$db-shm"; then
      restore=$(cp_journal_restore_clause "$journal_src" "$arm" "$moved")
    else
      record_status "$id" 'controlplane' 'FAIL' \
        "the rollback restored $bin but could not put the run journal copy back at $db — the previous chiefd would meet the migrated journal, so the copy is at $journal_src for a hand restore (SPEC-044 CDT-831 AC2, CDT-832 AC3)" \
        "cp $journal_src $db, then run: systemctl --user restart $unit" || return 0
      return 0
    fi
  fi
  if ! cp_systemctl restart "$unit"; then
    record_status "$id" 'controlplane' 'FAIL' \
      "the rollback restored $bin and $unit did not restart (SPEC-044 CDT-829 AC4)" \
      "systemctl --user restart $unit" || return 0
    return 0
  fi
  # AC3 (CDT-831): the proof the PASS rests on. Both readings name themselves in
  # every FAIL detail, so a crash-looping or start-limit-hit unit cannot hide.
  if active_state=$(cp_unit_active_state "$unit"); then active_rc=0; else active_rc=$?; fi
  if cp_served_version_wait; then served_ok=1; fi
  served=$(cp_served_version_clause)
  proof="$served, unit $unit is-active: $active_state"
  if [ "$active_rc" -ne 0 ] || [ "$served_ok" -eq 0 ]; then
    record_status "$id" 'controlplane' 'FAIL' \
      "the rollback restored the previous chiefd binary${restore:+ and the journal copy} and restarted $unit, but chiefd is not serving: $proof (SPEC-044 CDT-831 AC3)" \
      "systemctl --user status $unit — then read: GET $CP_VERSION_URL" || return 0
    return 0
  fi
  # SPEC-044 CDT-840 AC2: replay strength, the guarantee the schema-strength
  # restore never made. The restored binary opens the journal and still refuses
  # to REPLAY a row it does not understand — a newer build's effect inside a
  # state it does not know — and every run read fails on it: the 2026-12-15
  # rollback lost GET /v1/runs and GET /v1/checks to one slot.release row while
  # the unit sat active. Relocate each refused row into the sidecar beside the
  # journal, verbatim, and restart, until the run read is clean. The pass is
  # bounded by $CP_REPLAY_MAX moves inside $CP_REPLAY_WAIT s; a refusal that
  # outlives both is a FAIL that names the seq and the file.
  if [ -n "$journal_src" ]; then
    replay_sidecar=$(cp_replay_sidecar "$db")
    replay_deadline=$(( $(date +%s) + CP_REPLAY_WAIT ))
    while refusal=$(cp_journal_replay_refusal); do
      rseq="$refusal"
      if [ "$replay_moves" -ge "$CP_REPLAY_MAX" ] ||
        [ "$(date +%s)" -ge "$replay_deadline" ]; then
        record_status "$id" 'controlplane' 'FAIL' \
          "the rollback restored $bin and the journal copy, and the restored chiefd still refuses to replay seq $rseq — the replay pass spent its bound of $CP_REPLAY_MAX move(s) in $CP_REPLAY_WAIT s, so the ${replay_moves} row(s) it moved are in $replay_sidecar and this one stays in $db, where it keeps failing every run read (SPEC-044 CDT-840 AC2)" \
          "read it: sqlite3 $db \"select seq, kind, payload_json from events where seq = $rseq\" — append it to $replay_sidecar, delete it from $db, then run: systemctl --user restart $unit" || return 0
        return 0
      fi
      if ! rseq=$(cp_journal_relocate_row "$db" "$rseq" "$replay_sidecar"); then
        record_status "$id" 'controlplane' 'FAIL' \
          "the rollback restored $bin and the journal copy, and the row the restored chiefd refuses to replay (seq $refusal) could not be relocated — $rseq; the row stays in $db and every run read keeps failing on it (SPEC-044 CDT-840 AC2)" \
          "move it by hand: append seq $refusal to $replay_sidecar with its kind and payload intact, delete it from $db, then run: systemctl --user restart $unit" || return 0
        return 0
      fi
      replay_moves=$((replay_moves + 1))
      replay_seqs="$replay_seqs $rseq"
      if ! cp_systemctl restart "$unit"; then
        record_status "$id" 'controlplane' 'FAIL' \
          "the rollback relocated the refused row seq $rseq into $replay_sidecar and $unit did not restart (SPEC-044 CDT-840 AC2)" \
          "systemctl --user restart $unit" || return 0
        return 0
      fi
      if ! cp_served_version_wait; then
        record_status "$id" 'controlplane' 'FAIL' \
          "the rollback relocated the refused row seq $rseq into $replay_sidecar and chiefd is not serving after the restart: $(cp_served_version_clause) (SPEC-044 CDT-831 AC3, CDT-840 AC2)" \
          "systemctl --user status $unit — then read: GET $CP_VERSION_URL" || return 0
        return 0
      fi
    done
    if [ "$replay_moves" -gt 0 ]; then
      replay_note=" and the $replay_moves row(s) the restored chiefd refuses to replay (seq${replay_seqs}) were relocated into $replay_sidecar with seq, kind, and payload intact — the restored record is the journal plus that file, no row is dropped (SPEC-044 CDT-840 AC2)"
    fi
  fi
  cp_ride_wait
  while IFS=' ' read -r rid v || [ -n "$rid" ]; do
    [ -n "$rid" ] || continue
    class=$(cp_ride_verdict_class "$v")
    case "$class" in
      pending) npend=$((npend + 1)) ;;
      unreadable) nunread=$((nunread + 1)) ;;
      sessionless) ;;
      halted) nhalt=$((nhalt + 1)) ;;
    esac
  done <<RV
${CP_RIDE_VERDICT%
}
RV
  ride_verdict=${CP_RIDE_VERDICT//$'\n'/ }
  ride_verdict=${ride_verdict//sessionless_halted:/halted:}
  if [ "$npend" -gt 0 ]; then
    record_status "$id" 'controlplane' 'FAIL' \
      "the rollback restarted $unit and a run is still not riding: $ride_verdict (SPEC-044 CDT-829 AC4)" \
      "read the takeover scan: $(cp_dist_bin journalctl) read --run-id <run-id> --events; the live runs need a chiefd that adopts them" || return 0
    return 0
  fi
  if [ "$nunread" -gt 0 ]; then
    record_status "$id" 'controlplane' 'FAIL' \
      "the rollback restarted $unit and $nunread of the riding runs cannot be read at all — an unreadable verdict is never a PASS: $ride_verdict (SPEC-044 CDT-831 AC4)" \
      "read the journal with the CLI this run built: $(cp_dist_bin journalctl) read --run-id <run-id> --state" || return 0
    return 0
  fi
  if [ "$nhalt" -gt 0 ]; then
    # SPEC-044 ### CDT-889 AC3: a rider the rollback's own ride window halted is
    # named with its halt reason, and the rollback row never PASSes over it —
    # "the runs rode through the rollback too" is false for a halted run.
    record_status "$id" 'controlplane' 'FAIL' \
      "the rollback restarted $unit and $nhalt of the riding runs halted inside its ride window — a halted run rides no more, so the rollback did not carry them through (SPEC-044 CDT-889 AC3): $ride_verdict" \
      "read the halt with the CLI this run built: $(cp_dist_bin journalctl) read --run-id <run-id> --state; a halted:handshake_failed reload rides the CDT-860 per-boot ladder — chiefd resumes it on its own" || return 0
    return 0
  fi
  record_status "$id" 'controlplane' 'PASS' \
    "the previous chiefd binary is restored$restore$replay_note, $unit restarted, and the runs rode through the rollback too: $ride_verdict (proof: $proof — SPEC-044 CDT-829 AC4, CDT-831 AC2/AC3)" '' || return 0
  return 0
}

# ---------------------------------------------------------------------------
# The verify walk, render, and exit (SPEC-043 M6/M7)
# ---------------------------------------------------------------------------

cp_verify() {
  CP_VERIFY_MODE="$1"
  reset_status
  cp_banner verify
  cp_row_unit chiefd
  cp_row_chiefd_currency
  # SPEC-044 CDT-829 AC3: every run that rode into the restart rides out of it.
  cp_row_rides
  cp_row_node_agent
  cp_row_chiefd_http
  cp_row_probe
  cp_row_hygiene
  cp_row_runner
  cp_row_linger
  # The service-env rows sit after the M10 answer, so the documented skip
  # answer SKIPs them like every later row (SPEC-043 M10).
  cp_row_chiefd_journal
  cp_row_service_env
  # SPEC-064 AC3: the phone channel's state, read-only, after the M10 answer so
  # the documented skip answer SKIPs it like every later row.
  cp_row_phone
  cp_row_wsl_systemd
  cp_row_wsl_autostart
  cp_row_wsl_idle
  # SPEC-044 CDT-829 AC4: a FAIL in the rows above rolls the binary back. It is
  # the last row so every verdict is in before the rollback decides.
  cp_row_rollback
  cp_render_table
  status_exit_code || return $?
  return 0
}

cp_render_table() {
  printf 'dev-team /setup control-plane — verify (mode=%s, platform=%s, checkout=%s)\n' \
    "$CP_VERIFY_MODE" "${CP_PLATFORM:-unknown}" "${CP_MROOT:-unknown}"
  printf -- '----------------------------------------------------------------\n'
  render_status_rows || return 1
  printf -- '----------------------------------------------------------------\n'
  status_footer || return 1
  return 0
}

# ---------------------------------------------------------------------------
# The three modes (SPEC-043 M1)
# ---------------------------------------------------------------------------

cp_mode_install() {
  cp_banner preflight
  cp_preflight || return $?
  # One checkout for every phase: the build, the units, and the probe all use
  # the root preflight validated.
  CP_CHECKOUT_ROOT="$CP_MROOT"
  export CP_CHECKOUT_ROOT
  # journalctl is verify plumbing, so it is not an install target (AC11). It is
  # built first, on every install (SPEC-044 CDT-831 AC1): a checkout that cannot
  # build it stops with nothing installed (SPEC-043 AC9 "no partial state"), and
  # every verify read below uses this build, never an older dist copy.
  cp_banner 'build (journal CLI)'
  cp_build_journal || return 2
  # SPEC-064 AC2/AC4: the phone channel's setting is written before the unit
  # restarts, so the chiefd this install leaves running pages the session the
  # setting names. A refused write stops the install with nothing half-set
  # (SPEC-043 AC9 'no partial state').
  cp_banner 'phone channel'
  cp_phone_apply || return 2
  # SPEC-044 CDT-829 AC3/AC4 + CDT-831 AC2: record the runs chiefd serves as
  # riding, save the binary to restore, and copy the run journal — all before
  # cp_install replaces the binary and restarts the unit (units.sh sets
  # CP_RESTARTED_UNIT when it does), so the new chiefd never opens a journal the
  # rollback cannot put back.
  cp_ride_snapshot
  local irc=0
  cp_install || irc=$?
  if [ "$irc" -ne 0 ]; then
    cp_ride_cleanup
    return "$irc"
  fi
  if [ -n "$CP_RESTARTED_UNIT" ]; then
    CP_RIDE_RESTARTED=1
  fi
  local vrc=0
  cp_verify install || vrc=$?
  cp_ride_cleanup
  return $vrc
}

cp_mode_status() {
  cp_banner preflight
  cp_preflight_readonly || return $?
  CP_CHECKOUT_ROOT="$CP_MROOT"
  export CP_CHECKOUT_ROOT
  cp_verify status
}

main() {
  cp_parse_args "$@" || return $?
  if [ "$CP_MODE" = 'help' ]; then
    cp_usage
    return 0
  fi
  # AC4 first: an elevated shell is a refusal before anything is read or written.
  cp_sudo_guard || return 2
  if [ "$CP_MODE" = 'uninstall' ]; then
    cp_uninstall || return $?
    # SPEC-064 AC2: the channel's setting goes with the service. The run journal
    # is untouched (SPEC-043 M9) — this is the project config, never a
    # control-plane record.
    cp_phone_uninstall || return $?
    return 0
  fi
  if [ "$CP_MODE" = 'status' ]; then
    cp_mode_status || return $?
    return 0
  fi
  cp_mode_install || return $?
  return 0
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@" || exit $?
fi
